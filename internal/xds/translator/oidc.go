// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	oauth2v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/oauth2/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"github.com/golang/protobuf/ptypes/wrappers"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

// cookiePathPattern mirrors the constraint the Envoy oauth2 proto puts on
// CookieConfig.path. It is stricter than what a URL path allows - "," and ";"
// for example are legal RFC 3986 sub-delims but are rejected here.
var cookiePathPattern = regexp.MustCompile(`^$|^/[^\x00-\x1f\x7f ",;<>\\]*$`)

// hostCookiePrefix is the RFC 6265bis cookie name prefix a browser only accepts
// on a cookie that is set with Path=/ and without a Domain attribute.
const hostCookiePrefix = "__Host-"

func init() {
	registerHTTPFilter(&oidc{})
}

type oidc struct{}

var _ httpFilter = &oidc{}

// patchHCM builds and appends the oauth2 Filters to the HTTP Connection Manager
// if applicable, and it does not already exist.
func (*oidc) patchHCM(mgr *hcmv3.HttpConnectionManager, irListener *ir.HTTPListener) error {
	if mgr == nil {
		return errors.New("hcm is nil")
	}

	if irListener == nil {
		return errors.New("ir listener is nil")
	}

	if hcmContainsFilter(mgr, string(egv1a1.EnvoyFilterOAuth2)) {
		return nil
	}

	for _, route := range irListener.Routes {
		if !routeContainsOIDC(route) {
			continue
		}

		filter, err := buildHCMOAuth2Filter()
		if err != nil {
			return err
		}
		mgr.HttpFilters = append(mgr.HttpFilters, filter)
		return nil
	}

	return nil
}

// buildHCMOAuth2Filter returns the listener-level OAuth2 HTTP filter.
func buildHCMOAuth2Filter() (*hcmv3.HttpFilter, error) {
	oauth2Proto := &oauth2v3.OAuth2{}
	OAuth2Any, err := proto.ToAnyWithValidation(oauth2Proto)
	if err != nil {
		return nil, err
	}

	return &hcmv3.HttpFilter{
		Name: string(egv1a1.EnvoyFilterOAuth2),
		ConfigType: &hcmv3.HttpFilter_TypedConfig{
			TypedConfig: OAuth2Any,
		},
	}, nil
}

func oauth2Config(securityFeatures *ir.SecurityFeatures) (*oauth2v3.OAuth2PerRoute, error) {
	var (
		tokenEndpointCluster string
		err                  error
	)

	oidc := securityFeatures.OIDC

	if oidc.Provider.Destination != nil && len(oidc.Provider.Destination.Settings) > 0 {
		tokenEndpointCluster = oidc.Provider.Destination.Name
	} else {
		var cluster *urlCluster
		if cluster, err = url2Cluster(oidc.Provider.TokenEndpoint); err != nil {
			return nil, err
		}
		if cluster.endpointType == EndpointTypeStatic {
			return nil, fmt.Errorf(
				"static IP cluster is not allowed: %s",
				oidc.Provider.TokenEndpoint)
		}
		tokenEndpointCluster = cluster.name
	}

	tokenEndpointTimeout := durationpb.New(defaultExtServiceRequestTimeout)
	requestTimeoutConfigured := oidc.Provider.Traffic != nil &&
		oidc.Provider.Traffic.Timeout != nil &&
		oidc.Provider.Traffic.Timeout.HTTP != nil &&
		oidc.Provider.Traffic.Timeout.HTTP.RequestTimeout != nil
	if requestTimeoutConfigured {
		tokenEndpointTimeout = durationpb.New(oidc.Provider.Traffic.Timeout.HTTP.RequestTimeout.Duration)
	}

	// Envoy OAuth2 filter deletes the HTTP authorization header by default, which surprises users.

	// If the user wants to forward the oauth2 access token to the upstream service,
	// we should not preserve the original authorization header.
	preserveAuthorizationHeader := !oidc.ForwardAccessToken
	oauth2 := &oauth2v3.OAuth2PerRoute{
		Config: &oauth2v3.OAuth2Config{
			StatPrefix: oidc.Name,
			TokenEndpoint: &corev3.HttpUri{
				Uri: oidc.Provider.TokenEndpoint,
				HttpUpstreamType: &corev3.HttpUri_Cluster{
					Cluster: tokenEndpointCluster,
				},
				Timeout: tokenEndpointTimeout,
			},
			AuthorizationEndpoint: oidc.Provider.AuthorizationEndpoint,
			RedirectUri:           oidc.RedirectURL,
			CookieConfigs:         buildCookieConfigs(oidc),
			RedirectPathMatcher: &matcherv3.PathMatcher{
				Rule: &matcherv3.PathMatcher_Path{
					Path: &matcherv3.StringMatcher{
						MatchPattern: &matcherv3.StringMatcher_Exact{
							Exact: oidc.RedirectPath,
						},
					},
				},
			},
			SignoutPath: &matcherv3.PathMatcher{
				Rule: &matcherv3.PathMatcher_Path{
					Path: &matcherv3.StringMatcher{
						MatchPattern: &matcherv3.StringMatcher_Exact{
							Exact: oidc.LogoutPath,
						},
					},
				},
			},
			UseRefreshToken:    &wrappers.BoolValue{Value: oidc.RefreshToken},
			ForwardBearerToken: oidc.ForwardAccessToken,
			Credentials: &oauth2v3.OAuth2Credentials{
				ClientId: oidc.ClientID,
				TokenSecret: &tlsv3.SdsSecretConfig{
					Name:      oauth2ClientSecretName(oidc),
					SdsConfig: makeConfigSource(),
				},
				TokenFormation: &oauth2v3.OAuth2Credentials_HmacSecret{
					HmacSecret: &tlsv3.SdsSecretConfig{
						Name:      oauth2HMACSecretName(oidc),
						SdsConfig: makeConfigSource(),
					},
				},
				CookieNames: buildCookieNames(oidc),
			},
			// every OIDC provider supports basic auth
			AuthType:   oauth2v3.OAuth2Config_BASIC_AUTH,
			AuthScopes: oidc.Scopes,
			Resources:  oidc.Resources,

			PreserveAuthorizationHeader: preserveAuthorizationHeader,
			DisableTokenEncryption:      oidc.DisableTokenEncryption,
		},
	}

	if oidc.DefaultTokenTTL != nil {
		oauth2.Config.DefaultExpiresIn = durationpb.New(oidc.DefaultTokenTTL.Duration)
	}

	if oidc.DefaultRefreshTokenTTL != nil {
		oauth2.Config.DefaultRefreshTokenExpiresIn = durationpb.New(oidc.DefaultRefreshTokenTTL.Duration)
	}

	if oidc.CookieDomain != nil {
		oauth2.Config.Credentials.CookieDomain = *oidc.CookieDomain
	}

	// Set the retry policy if it exists.
	if oidc.Provider.Traffic != nil && oidc.Provider.Traffic.Retry != nil {
		var rp *corev3.RetryPolicy
		if rp, err = buildNonRouteRetryPolicy(oidc.Provider.Traffic.Retry); err != nil {
			return nil, err
		}
		oauth2.Config.RetryPolicy = rp
	}

	if oidc.PassThroughAuthHeader {
		oauth2.Config.PassThroughMatcher = buildHeaderMatchers(securityFeatures.JWT)
	}

	if oidc.DenyRedirect != nil {
		oauth2.Config.DenyRedirectMatcher = buildDenyRedirectMatcher(oidc)
	}

	if oidc.Provider.EndSessionEndpoint != nil {
		oauth2.Config.EndSessionEndpoint = *oidc.Provider.EndSessionEndpoint
	}

	if plr := oidc.PostLogoutRedirect; plr != nil {
		switch {
		case plr.URI != nil:
			oauth2.Config.PostLogoutRedirectUri = &oauth2v3.PostLogoutRedirectUri{
				Config: &oauth2v3.PostLogoutRedirectUri_Uri{Uri: *plr.URI},
			}
		case ptr.Deref(plr.Disabled, false):
			oauth2.Config.PostLogoutRedirectUri = &oauth2v3.PostLogoutRedirectUri{
				Config: &oauth2v3.PostLogoutRedirectUri_Disabled{Disabled: true},
			}
		}
	}

	if oidc.CSRFTokenTTL != nil {
		oauth2.Config.CsrfTokenExpiresIn = durationpb.New(oidc.CSRFTokenTTL.Duration)
	}

	if oidc.CodeVerifierTTL != nil {
		oauth2.Config.CodeVerifierTokenExpiresIn = durationpb.New(oidc.CodeVerifierTTL.Duration)
	}

	if oidc.TokenCookieChunking {
		oauth2.Config.TokenCookieChunking = &oauth2v3.TokenCookieChunking{}
	}

	if oidc.ForwardIDTokenHeader != nil {
		oauth2.Config.ForwardIdToken = &oauth2v3.OAuth2TokenForwarding{
			Header: *oidc.ForwardIDTokenHeader,
		}
		// When the ID token is forwarded on the Authorization header, Envoy sets
		// that header from the validated ID token, so the inbound Authorization
		// header must not be preserved.
		if strings.EqualFold(*oidc.ForwardIDTokenHeader, "Authorization") {
			oauth2.Config.PreserveAuthorizationHeader = false
		}
	}

	return oauth2, nil
}

// buildCookieNames returns the names of the OAuth2 cookies: the suffix-derived
// defaults, with the user's cookieNames overrides applied.
func buildCookieNames(oidc *ir.OIDC) *oauth2v3.OAuth2Credentials_CookieNames {
	cookieNames := &oauth2v3.OAuth2Credentials_CookieNames{
		BearerToken:  fmt.Sprintf("AccessToken-%s", oidc.CookieSuffix),
		OauthHmac:    fmt.Sprintf("OauthHMAC-%s", oidc.CookieSuffix),
		OauthExpires: fmt.Sprintf("OauthExpires-%s", oidc.CookieSuffix),
		IdToken:      fmt.Sprintf("IdToken-%s", oidc.CookieSuffix),
		RefreshToken: fmt.Sprintf("RefreshToken-%s", oidc.CookieSuffix),
		OauthNonce:   fmt.Sprintf("OauthNonce-%s", oidc.CookieSuffix),
		CodeVerifier: fmt.Sprintf("CodeVerifier-%s", oidc.CookieSuffix),
	}
	applyCookieNameOverrides(cookieNames, oidc.CookieNameOverrides)
	return cookieNames
}

func applyCookieNameOverrides(cookieNames *oauth2v3.OAuth2Credentials_CookieNames, overrides *egv1a1.OIDCCookieNames) {
	if cookieNames == nil || overrides == nil {
		return
	}
	if overrides.AccessToken != nil {
		cookieNames.BearerToken = *overrides.AccessToken
	}
	if overrides.OAuthHMAC != nil {
		cookieNames.OauthHmac = *overrides.OAuthHMAC
	}
	if overrides.OAuthExpires != nil {
		cookieNames.OauthExpires = *overrides.OAuthExpires
	}
	if overrides.IDToken != nil {
		cookieNames.IdToken = *overrides.IDToken
	}
	if overrides.RefreshToken != nil {
		cookieNames.RefreshToken = *overrides.RefreshToken
	}
	if overrides.OAuthNonce != nil {
		cookieNames.OauthNonce = *overrides.OAuthNonce
	}
	if overrides.CodeVerifier != nil {
		cookieNames.CodeVerifier = *overrides.CodeVerifier
	}
}

func buildSameSite(config *egv1a1.OIDCCookieConfig) oauth2v3.CookieConfig_SameSite {
	samesite := egv1a1.SameSite(*config.SameSite)

	switch samesite {
	case egv1a1.SameSiteStrict:
		return oauth2v3.CookieConfig_STRICT
	case egv1a1.SameSiteLax:
		return oauth2v3.CookieConfig_LAX
	case egv1a1.SameSiteNone:
		return oauth2v3.CookieConfig_NONE
	default:
		// should not reach here
		return oauth2v3.CookieConfig_DISABLED
	}
}

// flowCookiePath returns the path an OAuth2 flow cookie (the nonce or the PKCE
// code verifier) is set with. The redirect path scoping gives way when the
// cookie name carries the __Host- prefix: a browser drops such a cookie unless
// it is set with Path=/, so no other path can work for it.
func flowCookiePath(redirectPath, name string) string {
	if strings.HasPrefix(name, hostCookiePrefix) {
		return "/"
	}
	return redirectPath
}

// buildCookieConfigs builds the attributes Envoy sets on the OAuth2 cookies.
func buildCookieConfigs(oidc *ir.OIDC) *oauth2v3.CookieConfigs {
	// The nonce (CSRF) and PKCE code verifier cookies only carry state for an
	// in-flight authorization flow, and Envoy only reads them back when it
	// validates the callback from the authorization server. Scoping them to the
	// redirect path keeps them off every other request: a flow that is started
	// but never completed - a parallel request from a logged out browser, a user
	// navigating away from the provider's login page - leaves its cookies behind
	// until they expire, and at the default path "/" those orphans are sent on
	// every request until then.
	// A path Envoy refuses to accept on a cookie would fail xDS validation and take
	// the whole route down with it, so fall back to leaving the path unset - Envoy
	// then defaults it to "/", which is the behavior we had before scoping.
	redirectPath := oidc.RedirectPath
	if !cookiePathPattern.MatchString(redirectPath) {
		redirectPath = ""
	}

	cookieNames := buildCookieNames(oidc)
	cookieConfigs := &oauth2v3.CookieConfigs{
		OauthNonceCookieConfig:   &oauth2v3.CookieConfig{Path: flowCookiePath(redirectPath, cookieNames.OauthNonce)},
		CodeVerifierCookieConfig: &oauth2v3.CookieConfig{Path: flowCookiePath(redirectPath, cookieNames.CodeVerifier)},
	}

	// Apply the user-defined SameSite policy to each cookie if it has been configured.
	if oidc.CookieConfig != nil && oidc.CookieConfig.SameSite != nil {
		sameSite := buildSameSite(oidc.CookieConfig)
		cookieConfigs.BearerTokenCookieConfig = &oauth2v3.CookieConfig{SameSite: sameSite}
		cookieConfigs.OauthHmacCookieConfig = &oauth2v3.CookieConfig{SameSite: sameSite}
		cookieConfigs.OauthExpiresCookieConfig = &oauth2v3.CookieConfig{SameSite: sameSite}
		cookieConfigs.IdTokenCookieConfig = &oauth2v3.CookieConfig{SameSite: sameSite}
		cookieConfigs.RefreshTokenCookieConfig = &oauth2v3.CookieConfig{SameSite: sameSite}
		cookieConfigs.OauthNonceCookieConfig.SameSite = sameSite
		cookieConfigs.CodeVerifierCookieConfig.SameSite = sameSite
	}

	return cookieConfigs
}

func buildDenyRedirectMatcher(oidc *ir.OIDC) []*routev3.HeaderMatcher {
	denyRedirectPathMatchers := make([]*routev3.HeaderMatcher, 0, len(oidc.DenyRedirect.Headers))

	for _, m := range oidc.DenyRedirect.Headers {
		var stringMatcher *matcherv3.StringMatcher

		if m.Type == nil { // if no type is specified, default to exact match on value
			stringMatcher = &matcherv3.StringMatcher{
				MatchPattern: &matcherv3.StringMatcher_Exact{Exact: m.Value},
			}
		} else { // if type is specified, use it
			switch *m.Type {
			case egv1a1.StringMatchExact:
				stringMatcher = &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Exact{Exact: m.Value},
				}
			case egv1a1.StringMatchPrefix:
				stringMatcher = &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Prefix{Prefix: m.Value},
				}
			case egv1a1.StringMatchSuffix:
				stringMatcher = &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Suffix{Suffix: m.Value},
				}
			case egv1a1.StringMatchRegularExpression:
				stringMatcher = &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_SafeRegex{
						SafeRegex: &matcherv3.RegexMatcher{Regex: m.Value},
					},
				}
			}
		}

		denyRedirectPathMatchers = append(denyRedirectPathMatchers, &routev3.HeaderMatcher{
			Name: m.Name,
			HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
				StringMatch: stringMatcher,
			},
		})
	}

	return denyRedirectPathMatchers
}

func buildHeaderMatchers(jwt *ir.JWT) []*routev3.HeaderMatcher {
	// Bypass OIDC if a header that will be handled by JWT is passed.
	passThroughMatchers := make([]*routev3.HeaderMatcher, 0, len(jwt.Providers))

	for _, provider := range jwt.Providers {
		if provider.ExtractFrom == nil {
			// If extractFrom is not specified, it adds "Authorization: Bearer ..." as a default
			stringMatcher := matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Prefix{Prefix: "Bearer "}}
			headerMatcher := routev3.HeaderMatcher{
				Name:                 "Authorization",
				HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{StringMatch: &stringMatcher},
			}
			passThroughMatchers = append(passThroughMatchers, &headerMatcher)
		} else {
			// Any matching header will be bypassed (JWT effectively OR's them).
			for _, extractHeader := range provider.ExtractFrom.Headers {
				if extractHeader.ValuePrefix == nil {
					headerMatcher := routev3.HeaderMatcher{Name: extractHeader.Name}
					passThroughMatchers = append(passThroughMatchers, &headerMatcher)
				} else {
					stringMatcher := matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Prefix{Prefix: *extractHeader.ValuePrefix}}
					headerMatcher := routev3.HeaderMatcher{
						Name:                 extractHeader.Name,
						HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{StringMatch: &stringMatcher},
					}
					passThroughMatchers = append(passThroughMatchers, &headerMatcher)
				}
			}
		}
	}

	return passThroughMatchers
}

func buildNonRouteRetryPolicy(rr *ir.Retry) (*corev3.RetryPolicy, error) {
	rp := &corev3.RetryPolicy{
		RetryOn: retryDefaultRetryOn,
	}

	// These two fields in the RetryPolicy are just for route-level retries, they are not used for non-route retries.
	// retry.PerRetry.Timeout
	// retry.RetryOn.HTTPStatusCodes

	if rr.PerRetry != nil && rr.PerRetry.BackOff != nil {
		rp.RetryBackOff = &corev3.BackoffStrategy{
			BaseInterval: durationpb.New(rr.PerRetry.BackOff.BaseInterval.Duration),
			MaxInterval:  durationpb.New(rr.PerRetry.BackOff.MaxInterval.Duration),
		}
	}

	if rr.NumRetries != nil {
		rp.NumRetries = &wrappers.UInt32Value{
			Value: *rr.NumRetries,
		}
	}

	if rr.RetryOn != nil {
		if len(rr.RetryOn.Triggers) > 0 {
			if ro, err := buildRetryOn(rr.RetryOn.Triggers); err == nil {
				rp.RetryOn = ro
			} else {
				return nil, err
			}
		}
	}
	return rp, nil
}

// routeContainsOIDC returns true if OIDC exists for the provided route.
func routeContainsOIDC(irRoute *ir.HTTPRoute) bool {
	if irRoute != nil &&
		irRoute.Security != nil &&
		irRoute.Security.OIDC != nil {
		return true
	}
	return false
}

func (*oidc) patchResources(tCtx *types.ResourceVersionTable,
	routes []*ir.HTTPRoute,
) error {
	if err := createOAuthServerClusters(tCtx, routes); err != nil {
		return err
	}
	if err := createOAuth2Secrets(tCtx, routes); err != nil {
		return err
	}
	return nil
}

// createOAuthServerClusters creates clusters for the OAuth2 server.
func createOAuthServerClusters(tCtx *types.ResourceVersionTable,
	routes []*ir.HTTPRoute,
) error {
	if tCtx == nil || tCtx.XdsResources == nil {
		return errors.New("xds resource table is nil")
	}

	var errs error
	for _, route := range routes {
		if !routeContainsOIDC(route) {
			continue
		}

		oidc := route.Security.OIDC

		// If the OIDC provider has a destination, use it.
		if oidc.Provider.Destination != nil && len(oidc.Provider.Destination.Settings) > 0 {
			if err := createExtServiceXDSCluster(
				oidc.Provider.Destination, oidc.Provider.Traffic, tCtx); err != nil {
				errs = errors.Join(errs, err)
			}
			if err := processClientCertificates(tCtx, oidc.Provider.Destination.Settings, nil); err != nil {
				errs = errors.Join(errs, err)
			}
		} else {
			// Create a cluster with the token endpoint url.
			if err := createOAuth2TokenEndpointCluster(tCtx, oidc); err != nil {
				errs = errors.Join(errs, err)
			}
		}
	}

	return errs
}

// createOAuth2TokenEndpointClusters creates token endpoint clusters from the
// provided routes, if needed.
func createOAuth2TokenEndpointCluster(tCtx *types.ResourceVersionTable,
	oidc *ir.OIDC,
) error {
	var (
		cluster *urlCluster
		ds      *ir.DestinationSetting
		tSocket *corev3.TransportSocket
		err     error
	)

	if cluster, err = url2Cluster(oidc.Provider.TokenEndpoint); err != nil {
		return err
	}

	// EG does not support static IP clusters for token endpoint clusters.
	// This validation could be removed since it's already validated in the
	// Gateway API translator.
	if cluster.endpointType == EndpointTypeStatic {
		return fmt.Errorf(
			"static IP cluster is not allowed: %s",
			oidc.Provider.TokenEndpoint)
	}

	ds = &ir.DestinationSetting{
		Weight: new(uint32(1)),
		Endpoints: []*ir.DestinationEndpoint{
			ir.NewDestEndpoint(nil, cluster.hostname, cluster.port, false, nil),
		},
		Name: destinationSettingName(cluster.name),
		// TODO: tracked with issue #6861
		Metadata: nil,
	}

	clusterArgs := &xdsClusterArgs{
		name:         cluster.name,
		settings:     []*ir.DestinationSetting{ds},
		tSocket:      tSocket,
		endpointType: cluster.endpointType,
		metadata:     ds.Metadata,
	}
	if cluster.tls {
		if tSocket, err = buildXdsUpstreamTLSSocket(cluster.hostname); err != nil {
			return err
		}
		clusterArgs.tSocket = tSocket
	}

	// Apply traffic features if they exist.
	applyTraffic(clusterArgs, oidc.Provider.Traffic.ClusterFeatures())

	return addXdsCluster(tCtx, clusterArgs)
}

// createOAuth2Secrets creates OAuth2 client and HMAC secrets from the provided
// routes, if needed.
func createOAuth2Secrets(tCtx *types.ResourceVersionTable, routes []*ir.HTTPRoute) error {
	var errs error

	for _, route := range routes {
		if !routeContainsOIDC(route) {
			continue
		}

		// a separate secret is created for each route, even they share the same
		// oauth2 client ID and secret.
		clientSecret := buildOAuth2ClientSecret(route.Security.OIDC)
		if err := addXdsSecret(tCtx, clientSecret); err != nil {
			errs = errors.Join(errs, err)
		}

		if err := addXdsSecret(tCtx, buildOAuth2HMACSecret(route.Security.OIDC)); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

func buildOAuth2ClientSecret(oidc *ir.OIDC) *tlsv3.Secret {
	clientSecret := &tlsv3.Secret{
		Name: oauth2ClientSecretName(oidc),
		Type: &tlsv3.Secret_GenericSecret{
			GenericSecret: &tlsv3.GenericSecret{
				Secret: &corev3.DataSource{
					Specifier: &corev3.DataSource_InlineBytes{
						InlineBytes: oidc.ClientSecret,
					},
				},
			},
		},
	}

	return clientSecret
}

func buildOAuth2HMACSecret(oidc *ir.OIDC) *tlsv3.Secret {
	hmacSecret := &tlsv3.Secret{
		Name: oauth2HMACSecretName(oidc),
		Type: &tlsv3.Secret_GenericSecret{
			GenericSecret: &tlsv3.GenericSecret{
				Secret: &corev3.DataSource{
					Specifier: &corev3.DataSource_InlineBytes{
						InlineBytes: oidc.HMACSecret,
					},
				},
			},
		},
	}

	return hmacSecret
}

func oauth2ClientSecretName(oidc *ir.OIDC) string {
	return fmt.Sprintf("oauth2/client_secret/%s", oidc.Name)
}

func oauth2HMACSecretName(oidc *ir.OIDC) string {
	return fmt.Sprintf("oauth2/hmac_secret/%s", oidc.Name)
}

// patchRoute patches the provided route with the oauth2 config if applicable.
// Note: this method enables the corresponding oauth2 filter for the provided route.
func (*oidc) patchRoute(route *routev3.Route, irRoute *ir.HTTPRoute, _ *ir.HTTPListener) error {
	if route == nil {
		return errors.New("xds route is nil")
	}
	if irRoute == nil {
		return errors.New("ir route is nil")
	}
	if irRoute.Security == nil || irRoute.Security.OIDC == nil {
		return nil
	}
	oauth2Proto, err := oauth2Config(irRoute.Security)
	if err != nil {
		return err
	}
	if route.TypedPerFilterConfig == nil {
		route.TypedPerFilterConfig = make(map[string]*anypb.Any)
	}

	oauth2Any, err := proto.ToAnyWithValidation(oauth2Proto)
	if err != nil {
		return err
	}

	route.TypedPerFilterConfig[string(egv1a1.EnvoyFilterOAuth2)] = oauth2Any
	return nil
}
