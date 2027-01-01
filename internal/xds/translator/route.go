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
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	previoushost "github.com/envoyproxy/go-control-plane/envoy/extensions/retry/host/previous_hosts/v3"
	previouspriority "github.com/envoyproxy/go-control-plane/envoy/extensions/retry/priority/previous_priorities/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	"github.com/envoyproxy/gateway/internal/xds/utils/fractionalpercent"
)

const (
	retryDefaultRetryOn             = "connect-failure,refused-stream,unavailable,cancelled,retriable-status-codes"
	retryDefaultRetriableStatusCode = 503
	retryDefaultNumRetries          = 2

	websocketUpgradeType = "websocket"

	ConnectProtocol = "CONNECT"
)

// Allow websocket upgrades for HTTP 1.1
// Reference: https://developer.mozilla.org/en-US/docs/Web/HTTP/Protocol_upgrade_mechanism
var defaultUpgradeConfig = []*routev3.RouteAction_UpgradeConfig{
	{
		UpgradeType: websocketUpgradeType,
	},
}

func buildXdsRoute(httpRoute *ir.HTTPRoute, httpListener *ir.HTTPListener, backendIndex backendClusterIndex, geoIPHeaders []string, downstreamHTTP3Enabled bool) (*routev3.Route, error) {
	connectMatch := httpRoute.Traffic.HasConnectUpgrade()
	router := &routev3.Route{
		Name:     httpRoute.Name,
		Match:    buildXdsRouteMatch(connectMatch, httpRoute.PathMatch, httpRoute.HeaderMatches, httpRoute.QueryParamMatches, httpRoute.CookieMatches),
		Metadata: buildXdsMetadata(httpRoute.Metadata),
	}
	patchExtensionBackendMetadata(router, httpRoute)

	if len(httpRoute.AddRequestHeaders) > 0 {
		router.RequestHeadersToAdd = buildXdsAddedHeaders(httpRoute.AddRequestHeaders)
	}
	if len(httpRoute.RemoveRequestHeaders) > 0 {
		router.RequestHeadersToRemove = httpRoute.RemoveRequestHeaders
	}
	router.RequestHeadersToRemove = append(router.RequestHeadersToRemove, geoIPHeaders...)

	if len(httpRoute.AddResponseHeaders) > 0 {
		router.ResponseHeadersToAdd = buildXdsAddedHeaders(httpRoute.AddResponseHeaders)
	}
	if len(httpRoute.RemoveResponseHeaders) > 0 {
		router.ResponseHeadersToRemove = httpRoute.RemoveResponseHeaders
	}

	switch {
	case httpRoute.DirectResponse != nil:
		router.Action = &routev3.Route_DirectResponse{DirectResponse: buildXdsDirectResponseAction(httpRoute.DirectResponse)}
	case httpRoute.Redirect != nil:
		router.Action = &routev3.Route_Redirect{Redirect: buildXdsRedirectAction(httpRoute)}
		// Prepended so that response headers configured by the user take precedence.
		router.ResponseHeadersToAdd = append(buildXdsRedirectResponseHeaders(httpRoute.Redirect), router.ResponseHeadersToAdd...)
	case httpRoute.URLRewrite != nil:
		routeAction := buildXdsURLRewriteAction(httpRoute, httpRoute.URLRewrite, httpRoute.PathMatch, backendIndex)
		routeAction.IdleTimeout = idleTimeout(httpRoute, httpListener)
		if httpRoute.Mirrors != nil {
			routeAction.RequestMirrorPolicies = buildXdsRequestMirrorPolicies(httpRoute.Mirrors)
		}

		if !httpRoute.IsHTTP2 {
			routeAction.UpgradeConfigs = buildUpgradeConfig(httpRoute.Traffic)
		}

		router.Action = &routev3.Route_Route{Route: routeAction}
	default:
		routeAction := buildXdsRouteAction(httpRoute, backendIndex)
		routeAction.IdleTimeout = idleTimeout(httpRoute, httpListener)

		if httpRoute.Mirrors != nil {
			routeAction.RequestMirrorPolicies = buildXdsRequestMirrorPolicies(httpRoute.Mirrors)
		}
		if !httpRoute.IsHTTP2 {
			routeAction.UpgradeConfigs = buildUpgradeConfig(httpRoute.Traffic)
		}
		router.Action = &routev3.Route_Route{Route: routeAction}
	}

	// Hash Policy
	if router.GetRoute() != nil {
		router.GetRoute().HashPolicy = buildHashPolicy(httpRoute)

		// When a route splits traffic across multiple weighted backendRefs and uses a
		// ConsistentHash load balancer, enable use_hash_policy so Envoy selects the weighted
		// cluster deterministically from the request's hash policy instead of at random.
		// Without this, the consistent hash only pins endpoint selection within a cluster,
		// while the choice among the weighted backends stays random per request, so a client
		// is not pinned to a single backend across the split.
		if wc := router.GetRoute().GetWeightedClusters(); wc != nil && len(router.GetRoute().GetHashPolicy()) > 0 {
			wc.RandomValueSpecifier = &routev3.WeightedCluster_UseHashPolicy{
				UseHashPolicy: wrapperspb.Bool(true),
			}
		}
	}

	// Timeouts
	if router.GetRoute() != nil {
		rt := getEffectiveRequestTimeout(httpRoute)
		if rt != nil {
			router.GetRoute().Timeout = durationpb.New(rt.Duration)
		}

		// Check if MaxStreamDuration is configured
		if httpRoute.Traffic != nil &&
			httpRoute.Traffic.Timeout != nil &&
			httpRoute.Traffic.Timeout.HTTP != nil {
			if httpRoute.Traffic.Timeout.HTTP.MaxStreamDuration != nil {
				maxStreamDuration := &routev3.RouteAction_MaxStreamDuration{
					MaxStreamDuration: durationpb.New(httpRoute.Traffic.Timeout.HTTP.MaxStreamDuration.Duration),
				}
				router.GetRoute().MaxStreamDuration = maxStreamDuration
			}
		}
	}

	// Retries
	if router.GetRoute() != nil &&
		httpRoute.GetRetry() != nil {
		if rp, err := buildRetryPolicy(httpRoute); err == nil {
			router.GetRoute().RetryPolicy = rp
		} else {
			return nil, err
		}
	}

	// Telemetry
	if httpRoute.Traffic != nil && httpRoute.Traffic.Telemetry != nil {
		if tracingCfg, err := buildRouteTracing(httpRoute); err == nil {
			router.Tracing = tracingCfg
		} else {
			return nil, err
		}
	}

	// Metrics
	router.StatPrefix = ptr.Deref(httpRoute.StatName, "")

	// Request body buffer limit
	if httpRoute.Traffic != nil && httpRoute.Traffic.RequestBodyBufferLimit != nil {
		router.RequestBodyBufferLimit = wrapperspb.UInt64(*httpRoute.Traffic.RequestBodyBufferLimit)
	}

	// Add per route filter configs to the route, if needed.
	if err := patchRouteWithPerRouteConfig(router, httpRoute, httpListener); err != nil {
		return nil, err
	}
	if err := patchRouteWithAlternateProtocolsCache(router, httpRoute, backendIndex); err != nil {
		return nil, err
	}
	// A route proxying over upstream HTTP/3 strips the backend's alt-svc in the header mutation filter.
	if routeUsesUpstreamHTTP3(httpRoute, backendIndex) {
		if err := patchRouteWithUpstreamHTTP3AltSvc(router, httpListener, downstreamHTTP3Enabled); err != nil {
			return nil, err
		}
	}

	return router, nil
}

func buildUpgradeConfig(trafficFeatures *ir.TrafficFeatures) []*routev3.RouteAction_UpgradeConfig {
	if trafficFeatures == nil {
		return defaultUpgradeConfig
	}

	if len(trafficFeatures.HTTPUpgrade) == 0 {
		// If requestBuffer is configured, return nil to disable HTTP upgrades.
		// Buffering is not compatible with upgrades because the buffer filter waits
		// for the entire request body before processing, which can cause the client
		// to time out.
		if trafficFeatures.RequestBuffer != nil {
			return nil
		}
		return defaultUpgradeConfig
	}

	upgradeConfigs := make([]*routev3.RouteAction_UpgradeConfig, 0, len(trafficFeatures.HTTPUpgrade))
	for _, protocol := range trafficFeatures.HTTPUpgrade {
		cfg := &routev3.RouteAction_UpgradeConfig{
			UpgradeType: protocol.Type,
		}
		if protocol.Type == ConnectProtocol && protocol.Connect != nil && protocol.Connect.Terminate {
			cfg.ConnectConfig = &routev3.RouteAction_UpgradeConfig_ConnectConfig{}
		}
		upgradeConfigs = append(upgradeConfigs, cfg)
	}

	return upgradeConfigs
}

func buildXdsRouteMatch(connectMatch bool, pathMatch *ir.StringMatch, headerMatches, queryParamMatches, cookieMatches []*ir.StringMatch) *routev3.RouteMatch {
	var outMatch *routev3.RouteMatch
	if connectMatch {
		outMatch = &routev3.RouteMatch{
			PathSpecifier: &routev3.RouteMatch_ConnectMatcher_{
				ConnectMatcher: &routev3.RouteMatch_ConnectMatcher{},
			},
		}
	} else {
		outMatch = buildPathMatch(pathMatch)
	}

	// Header matches
	for _, headerMatch := range headerMatches {
		stringMatcher := buildXdsStringMatcher(headerMatch)

		headerMatcher := &routev3.HeaderMatcher{
			Name: headerMatch.Name,
			HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
				StringMatch: stringMatcher,
			},
		}
		outMatch.Headers = append(outMatch.Headers, headerMatcher)
	}

	// Query param matches
	for _, queryParamMatch := range queryParamMatches {
		stringMatcher := buildXdsStringMatcher(queryParamMatch)

		queryParamMatcher := &routev3.QueryParameterMatcher{
			Name: queryParamMatch.Name,
			QueryParameterMatchSpecifier: &routev3.QueryParameterMatcher_StringMatch{
				StringMatch: stringMatcher,
			},
		}
		outMatch.QueryParameters = append(outMatch.QueryParameters, queryParamMatcher)
	}

	for _, cookieMatch := range cookieMatches {
		stringMatcher := buildXdsStringMatcher(cookieMatch)

		cookieMatcher := &routev3.CookieMatcher{
			Name:        cookieMatch.Name,
			StringMatch: stringMatcher,
			InvertMatch: ptr.Deref(cookieMatch.Invert, false),
		}
		outMatch.Cookies = append(outMatch.Cookies, cookieMatcher)
	}

	return outMatch
}

func buildPathMatch(pathMatch *ir.StringMatch) *routev3.RouteMatch {
	outMatch := &routev3.RouteMatch{}

	// Add a prefix match to '/' if no matches are specified
	if pathMatch == nil {
		// Setup default path specifier. It may be overwritten by :host:.
		outMatch.PathSpecifier = &routev3.RouteMatch_Prefix{
			Prefix: "/",
		}
	} else {
		// Path match
		//nolint:gocritic
		if pathMatch.Exact != nil {
			outMatch.PathSpecifier = &routev3.RouteMatch_Path{
				Path: *pathMatch.Exact,
			}
		} else if pathMatch.Prefix != nil {
			if *pathMatch.Prefix == "/" {
				outMatch.PathSpecifier = &routev3.RouteMatch_Prefix{
					Prefix: "/",
				}
			} else {
				// Remove trailing /
				trimmedPrefix := strings.TrimSuffix(*pathMatch.Prefix, "/")
				outMatch.PathSpecifier = &routev3.RouteMatch_PathSeparatedPrefix{
					PathSeparatedPrefix: trimmedPrefix,
				}
			}
		} else if pathMatch.SafeRegex != nil {
			outMatch.PathSpecifier = &routev3.RouteMatch_SafeRegex{
				SafeRegex: &matcherv3.RegexMatcher{
					Regex: *pathMatch.SafeRegex,
				},
			}
		}
	}

	return outMatch
}

func buildXdsStringMatcher(irMatch *ir.StringMatch) *matcherv3.StringMatcher {
	stringMatcher := new(matcherv3.StringMatcher)

	//nolint:gocritic
	if irMatch.Exact != nil {
		stringMatcher = &matcherv3.StringMatcher{
			MatchPattern: &matcherv3.StringMatcher_Exact{
				Exact: *irMatch.Exact,
			},
		}
	} else if irMatch.Prefix != nil {
		stringMatcher = &matcherv3.StringMatcher{
			MatchPattern: &matcherv3.StringMatcher_Prefix{
				Prefix: *irMatch.Prefix,
			},
		}
	} else if irMatch.Suffix != nil {
		stringMatcher = &matcherv3.StringMatcher{
			MatchPattern: &matcherv3.StringMatcher_Suffix{
				Suffix: *irMatch.Suffix,
			},
		}
	} else if irMatch.SafeRegex != nil {
		stringMatcher = &matcherv3.StringMatcher{
			MatchPattern: &matcherv3.StringMatcher_SafeRegex{
				SafeRegex: &matcherv3.RegexMatcher{
					Regex: *irMatch.SafeRegex,
				},
			},
		}
	}

	return stringMatcher
}

func buildXdsRouteAction(route *ir.HTTPRoute, backendIndex backendClusterIndex) *routev3.RouteAction {
	backendClusters := resolveBackendClusters(route.Destination, backendIndex)

	clusterCount := len(backendClusters)
	if len(route.Destination.Settings) > 0 {
		clusterCount++
	}

	// Weighted routing is needed whenever there's more than one cluster to route between.
	if route.NeedsClusterPerSetting() || clusterCount > 1 {
		return buildXdsWeightedRouteAction(route.Destination, backendIndex)
	}

	// Defaults to the destination's own name; a single backend cluster overrides it.
	clusterName := route.Destination.Name
	if len(backendClusters) == 1 {
		clusterName = backendClusters[0].Name
	}
	return &routev3.RouteAction{
		ClusterSpecifier: &routev3.RouteAction_Cluster{
			Cluster: clusterName,
		},
	}
}

func buildXdsWeightedRouteAction(destination *ir.RouteDestination, backendIndex backendClusterIndex) *routev3.RouteAction {
	weightedClusters := make([]*routev3.WeightedCluster_ClusterWeight, 0)

	backendWeights := destination.ToBackendWeights()
	if backendWeights.UnavailableWeight() > 0 {
		invalidCluster := &routev3.WeightedCluster_ClusterWeight{
			Name:   "invalid-backend-cluster",
			Weight: &wrapperspb.UInt32Value{Value: backendWeights.UnavailableWeight()},
		}
		weightedClusters = append(weightedClusters, invalidCluster)
	}

	// Each Setting gets its own weighted entry, using its own Weight.
	for _, destinationSetting := range destination.Settings {
		if len(destinationSetting.Endpoints) > 0 ||
			destinationSetting.IsDynamicResolver || // Dynamic resolver has no endpoints
			destinationSetting.IsCustomBackend {
			validCluster := &routev3.WeightedCluster_ClusterWeight{
				Name:   destinationSetting.Name,
				Weight: &wrapperspb.UInt32Value{Value: *destinationSetting.Weight},
			}
			applyWeightedClusterFilters(validCluster, destinationSetting.Filters)
			weightedClusters = append(weightedClusters, validCluster)
		}
	}

	// Each backend cluster gets its own weighted entry, using its own per-route
	// BackendClusterRef.Weight (a BackendCluster's own Setting.Weight is always nil).
	for _, ref := range destination.BackendClusterRefs {
		bc, ok := backendIndex[ref.Name]
		if !ok || ref.Weight == nil {
			continue
		}
		// No applyWeightedClusterFilters here: a merged backend never carries per-backendRef
		// filters — shouldMergeBackend (gatewayapi) excludes any backendRef with filters, so a
		// shared cluster can't have route-specific filters to apply.
		validCluster := &routev3.WeightedCluster_ClusterWeight{
			Name:   bc.Name,
			Weight: &wrapperspb.UInt32Value{Value: *ref.Weight},
		}
		weightedClusters = append(weightedClusters, validCluster)
	}

	// According to the Gateway API:
	// 500 status code should be returned for invalid HTTPBackendRef
	// 503 status code should be returned for Services without ready endpoints
	// Reference: https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#httprouterule
	clusterNotFoundResponseCode := routev3.RouteAction_INTERNAL_SERVER_ERROR
	// Envoy can't handle mixed 500 and 503 responses, so we use 503 when both invalid and empty
	if backendWeights.NoEndpoints > 0 {
		clusterNotFoundResponseCode = routev3.RouteAction_SERVICE_UNAVAILABLE
	}
	return &routev3.RouteAction{
		// Intentionally route to a non-existent cluster and return a 503 error when it is not found
		ClusterNotFoundResponseCode: clusterNotFoundResponseCode,
		ClusterSpecifier: &routev3.RouteAction_WeightedClusters{
			WeightedClusters: &routev3.WeightedCluster{
				Clusters: weightedClusters,
			},
		},
	}
}

// applyWeightedClusterFilters applies a DestinationSetting's filters to its WeightedCluster_ClusterWeight entry.
func applyWeightedClusterFilters(validCluster *routev3.WeightedCluster_ClusterWeight, filters *ir.DestinationFilters) {
	if filters == nil {
		return
	}

	if len(filters.AddRequestHeaders) > 0 {
		validCluster.RequestHeadersToAdd = append(validCluster.RequestHeadersToAdd, buildXdsAddedHeaders(filters.AddRequestHeaders)...)
	}

	if len(filters.RemoveRequestHeaders) > 0 {
		validCluster.RequestHeadersToRemove = append(validCluster.RequestHeadersToRemove, filters.RemoveRequestHeaders...)
	}

	if len(filters.AddResponseHeaders) > 0 {
		validCluster.ResponseHeadersToAdd = append(validCluster.ResponseHeadersToAdd, buildXdsAddedHeaders(filters.AddResponseHeaders)...)
	}

	if len(filters.RemoveResponseHeaders) > 0 {
		validCluster.ResponseHeadersToRemove = append(validCluster.ResponseHeadersToRemove, filters.RemoveResponseHeaders...)
	}

	if filters.URLRewrite != nil &&
		filters.URLRewrite.Host != nil &&
		filters.URLRewrite.Host.Name != nil {
		validCluster.HostRewriteSpecifier = &routev3.WeightedCluster_ClusterWeight_HostRewriteLiteral{
			HostRewriteLiteral: *filters.URLRewrite.Host.Name,
		}
	}
}

func getEffectiveRequestTimeout(httpRoute *ir.HTTPRoute) *metav1.Duration {
	// gateway-api timeout takes precedence
	if httpRoute.Timeout != nil {
		return httpRoute.Timeout
	}

	if httpRoute.Traffic != nil &&
		httpRoute.Traffic.Timeout != nil &&
		httpRoute.Traffic.Timeout.HTTP != nil &&
		httpRoute.Traffic.Timeout.HTTP.RequestTimeout != nil {
		return httpRoute.Traffic.Timeout.HTTP.RequestTimeout
	}

	return nil
}

func idleTimeout(httpRoute *ir.HTTPRoute, httpListener *ir.HTTPListener) *durationpb.Duration {
	// When a user-configured stream idle timeout exists at the route level (Configured via BackendTrafficPolicy), use it
	if httpRoute != nil &&
		httpRoute.Traffic != nil &&
		httpRoute.Traffic.Timeout != nil &&
		httpRoute.Traffic.Timeout.HTTP != nil &&
		httpRoute.Traffic.Timeout.HTTP.StreamIdleTimeout != nil {
		return durationpb.New(httpRoute.Traffic.Timeout.HTTP.StreamIdleTimeout.Duration)
	}

	// When a user-configured stream idle timeout exists at the listener level (Configured via ClientTrafficPolicy),
	// don't override it at the route level with the HTTPRoute's request timeout.
	if httpListener != nil &&
		httpListener.Timeout != nil &&
		httpListener.Timeout.HTTP != nil &&
		httpListener.Timeout.HTTP.StreamIdleTimeout != nil {
		return nil
	}

	// Fallback to the HTTPRoute's request timeout when no user-configured stream idle timeout exists at both the route
	// and listener levels. This is to avoid stream timeout before request timeout.
	requestTimeout := getEffectiveRequestTimeout(httpRoute)
	idleTimeout := time.Hour // Default to 1 hour
	if requestTimeout != nil {
		// Ensure the idle timeout is not less than the request timeout
		if idleTimeout < requestTimeout.Duration {
			idleTimeout = requestTimeout.Duration
		}
		// Disable idle timeout when request timeout is disabled
		if requestTimeout.Duration == 0 {
			idleTimeout = 0
		}
		return durationpb.New(idleTimeout)
	}
	return nil
}

// shouldOmitRedirectPort reports whether the redirect port can be left out of the redirect
// action because it is the default port of the configured scheme. Without a configured
// hostname, Envoy would then reuse the port in the request's Host header, so the port is kept
// and removed from the Location header by buildXdsRedirectResponseHeaders instead.
func shouldOmitRedirectPort(redirection *ir.Redirect) bool {
	if redirection.Port == nil || redirection.Scheme == nil || redirection.Hostname == nil {
		return false
	}
	switch strings.ToLower(*redirection.Scheme) {
	case "http":
		return *redirection.Port == 80
	case "https":
		return *redirection.Port == 443
	default:
		return false
	}
}

func buildXdsRedirectAction(httpRoute *ir.HTTPRoute) *routev3.RedirectAction {
	var (
		redirection = httpRoute.Redirect
		routeAction = &routev3.RedirectAction{}
	)

	if redirection.Scheme != nil {
		routeAction.SchemeRewriteSpecifier = &routev3.RedirectAction_SchemeRedirect{
			SchemeRedirect: *redirection.Scheme,
		}
	}
	if redirection.Path != nil {
		if regex := redirection.Path.RegexMatchReplace; regex != nil {
			routeAction.PathRewriteSpecifier = &routev3.RedirectAction_RegexRewrite{
				RegexRewrite: &matcherv3.RegexMatchAndSubstitute{
					Pattern:      &matcherv3.RegexMatcher{Regex: regex.Pattern},
					Substitution: regex.Substitution,
				},
			}
		} else if redirection.Path.FullReplace != nil {
			routeAction.PathRewriteSpecifier = &routev3.RedirectAction_PathRedirect{
				PathRedirect: *redirection.Path.FullReplace,
			}
		} else if redirection.Path.PrefixMatchReplace != nil {
			if useRegexRewriteForPrefixMatchReplace(httpRoute.PathMatch, *redirection.Path.PrefixMatchReplace) {
				routeAction.PathRewriteSpecifier = &routev3.RedirectAction_RegexRewrite{
					RegexRewrite: prefix2RegexRewrite(*httpRoute.PathMatch.Prefix),
				}
			} else {
				routeAction.PathRewriteSpecifier = &routev3.RedirectAction_PrefixRewrite{
					PrefixRewrite: *redirection.Path.PrefixMatchReplace,
				}
			}
		}
	}
	if redirection.Hostname != nil {
		routeAction.HostRedirect = *redirection.Hostname
	}
	if redirection.Port != nil && !shouldOmitRedirectPort(redirection) {
		routeAction.PortRedirect = *redirection.Port
	}
	if redirection.StatusCode != nil {
		switch *redirection.StatusCode {
		case 302:
			routeAction.ResponseCode = routev3.RedirectAction_FOUND
		case 303:
			routeAction.ResponseCode = routev3.RedirectAction_SEE_OTHER
		case 307:
			routeAction.ResponseCode = routev3.RedirectAction_TEMPORARY_REDIRECT
		case 308:
			routeAction.ResponseCode = routev3.RedirectAction_PERMANENT_REDIRECT
		default:
			// Envoy will use 301 as the default if the field is not configured
		}
	}

	return routeAction
}

// The Location header is left unchanged if it doesn't match the regex in these expressions.
const (
	// stripLocationHTTPPort removes port 80 from the Location header if its scheme is http.
	stripLocationHTTPPort = `%CEL(re.extract(response.headers['location'], ` +
		`R'^(http://)(\[[^]]*\]|[^/:]+):80(/.*)$', R'\1\2\3'))%`
	// stripLocationHTTPSPort removes port 443 from the Location header if its scheme is https.
	stripLocationHTTPSPort = `%CEL(re.extract(response.headers['location'], ` +
		`R'^(https://)(\[[^]]*\]|[^/:]+):443(/.*)$', R'\1\2\3'))%`
)

// buildXdsRedirectResponseHeaders returns the response headers to add to a redirect response.
// Envoy always adds the port of the redirect action to the Location header, so they remove it
// where the Gateway API spec says it SHOULD NOT be added: port 80 for http and port 443 for https.
// Without a configured scheme, the request's scheme is used, which is only known at runtime.
func buildXdsRedirectResponseHeaders(redirection *ir.Redirect) []*corev3.HeaderValueOption {
	if redirection.Port == nil || shouldOmitRedirectPort(redirection) {
		return nil
	}

	var location string
	scheme := strings.ToLower(ptr.Deref(redirection.Scheme, ""))
	switch {
	case *redirection.Port == 80 && scheme != "https":
		location = stripLocationHTTPPort
	case *redirection.Port == 443 && scheme != "http":
		location = stripLocationHTTPSPort
	default:
		return nil
	}

	return []*corev3.HeaderValueOption{{
		Header: &corev3.HeaderValue{
			Key:   "location",
			Value: location,
		},
		AppendAction: corev3.HeaderValueOption_OVERWRITE_IF_EXISTS,
	}}
}

// useRegexRewriteForPrefixMatchReplace checks if the regex rewrite should be used for prefix match replace
// due to the issue with Envoy not handling the case of "//" when the replace string is "/".
// See: https://github.com/envoyproxy/envoy/issues/26055
func useRegexRewriteForPrefixMatchReplace(pathMatch *ir.StringMatch, prefixMatchReplace string) bool {
	return pathMatch != nil &&
		pathMatch.Prefix != nil &&
		(prefixMatchReplace == "" || prefixMatchReplace == "/")
}

func prefix2RegexRewrite(prefix string) *matcherv3.RegexMatchAndSubstitute {
	return &matcherv3.RegexMatchAndSubstitute{
		Pattern: &matcherv3.RegexMatcher{
			// Escape prefix for regex metacharacters
			// https://github.com/envoyproxy/gateway/issues/6857
			Regex: "^" + regexp.QuoteMeta(prefix) + `\/*`,
		},
		Substitution: "/",
	}
}

func buildXdsURLRewriteAction(route *ir.HTTPRoute, urlRewrite *ir.URLRewrite, pathMatch *ir.StringMatch, backendIndex backendClusterIndex) *routev3.RouteAction {
	routeAction := buildXdsRouteAction(route, backendIndex)

	if urlRewrite.Path != nil {
		switch {
		case urlRewrite.Path.FullReplace != nil:
			routeAction.RegexRewrite = &matcherv3.RegexMatchAndSubstitute{
				Pattern: &matcherv3.RegexMatcher{
					Regex: "^/.*$",
				},
				Substitution: *urlRewrite.Path.FullReplace,
			}
		case urlRewrite.Path.PrefixMatchReplace != nil:
			// Circumvent the case of "//" when the replace string is "/"
			// An empty replace string does not seem to solve the issue so we are using
			// a regex match and replace instead
			// Remove this workaround once https://github.com/envoyproxy/envoy/issues/26055 is fixed
			if useRegexRewriteForPrefixMatchReplace(pathMatch, *urlRewrite.Path.PrefixMatchReplace) {
				routeAction.RegexRewrite = prefix2RegexRewrite(*pathMatch.Prefix)
			} else {
				// remove trailing / to fix #3989
				// when the pathMath.Prefix has suffix / but EG has removed it,
				// and the urlRewrite.Path.PrefixMatchReplace suffix with / the upstream will get unwanted /
				routeAction.PrefixRewrite = strings.TrimSuffix(*urlRewrite.Path.PrefixMatchReplace, "/")
			}
		case urlRewrite.Path.RegexMatchReplace != nil:
			routeAction.RegexRewrite = &matcherv3.RegexMatchAndSubstitute{
				Pattern: &matcherv3.RegexMatcher{
					Regex: urlRewrite.Path.RegexMatchReplace.Pattern,
				},
				Substitution: urlRewrite.Path.RegexMatchReplace.Substitution,
			}
		}
	}

	if urlRewrite.Host != nil {
		switch {
		case urlRewrite.Host.Name != nil:
			routeAction.HostRewriteSpecifier = &routev3.RouteAction_HostRewriteLiteral{
				HostRewriteLiteral: *urlRewrite.Host.Name,
			}
		case urlRewrite.Host.Header != nil:
			routeAction.HostRewriteSpecifier = &routev3.RouteAction_HostRewriteHeader{
				HostRewriteHeader: *urlRewrite.Host.Header,
			}
		case urlRewrite.Host.Backend != nil && !route.IsDynamicResolverRoute():
			// Auto Host rewrite is only supported for non-dynamic resolver routes.
			routeAction.HostRewriteSpecifier = &routev3.RouteAction_AutoHostRewrite{
				AutoHostRewrite: wrapperspb.Bool(true),
			}
		case urlRewrite.Host.PathRegex != nil:
			routeAction.HostRewriteSpecifier = &routev3.RouteAction_HostRewritePathRegex{
				HostRewritePathRegex: &matcherv3.RegexMatchAndSubstitute{
					Pattern: &matcherv3.RegexMatcher{
						Regex: urlRewrite.Host.PathRegex.Pattern,
					},
					Substitution: urlRewrite.Host.PathRegex.Substitution,
				},
			}
		}

		if urlRewrite.AppendXForwardedHost == nil || *urlRewrite.AppendXForwardedHost {
			routeAction.AppendXForwardedHost = true
		}
	}

	return routeAction
}

func buildXdsDirectResponseAction(res *ir.CustomResponse) *routev3.DirectResponseAction {
	routeAction := &routev3.DirectResponseAction{}
	if res.StatusCode != nil {
		routeAction.Status = *res.StatusCode
	}

	if len(res.Body) > 0 {
		routeAction.BodyFormat = &corev3.SubstitutionFormatString{
			Format: &corev3.SubstitutionFormatString_TextFormatSource{
				TextFormatSource: &corev3.DataSource{
					Specifier: &corev3.DataSource_InlineBytes{
						InlineBytes: res.Body,
					},
				},
			},
		}
	}

	return routeAction
}

func buildXdsRequestMirrorPolicies(mirrorPolicies []*ir.MirrorPolicy) []*routev3.RouteAction_RequestMirrorPolicy {
	var xdsMirrorPolicies []*routev3.RouteAction_RequestMirrorPolicy

	for _, policy := range mirrorPolicies {
		if mp := mirrorPercentByPolicy(policy); mp != nil && policy.Destination != nil {
			rmp := &routev3.RouteAction_RequestMirrorPolicy{
				Cluster:         policy.Destination.Name,
				RuntimeFraction: mp,
			}
			if policy.HostRewrite != nil && *policy.HostRewrite != "" {
				rmp.HostRewriteLiteral = *policy.HostRewrite
			} else {
				// We don't need to append the shadow host suffix as the mirror policy already uses a different cluster which is enough to distinguish the mirrored traffic
				rmp.DisableShadowHostSuffixAppend = true
			}
			xdsMirrorPolicies = append(xdsMirrorPolicies, rmp)
		}
	}

	return xdsMirrorPolicies
}

// mirrorPercentByPolicy computes the mirror percent to be used based on ir.MirrorPolicy.
func mirrorPercentByPolicy(mirror *ir.MirrorPolicy) *corev3.RuntimeFractionalPercent {
	switch {
	case mirror.Percentage != nil:
		if p := *mirror.Percentage; p > 0 {
			return &corev3.RuntimeFractionalPercent{
				DefaultValue: fractionalpercent.FromFloat32(p),
			}
		}
		// If zero percent is provided explicitly, we should not mirror.
		return nil
	default:
		// Default to 100 percent if percent is not given.
		return &corev3.RuntimeFractionalPercent{
			DefaultValue: fractionalpercent.FromIn32(100),
		}
	}
}

func buildXdsAddedHeaders(headersToAdd []ir.AddHeader) []*corev3.HeaderValueOption {
	headerValueOptions := make([]*corev3.HeaderValueOption, 0, len(headersToAdd))

	for _, header := range headersToAdd {
		var appendAction corev3.HeaderValueOption_HeaderAppendAction

		switch {
		case header.AddIfAbsent:
			appendAction = corev3.HeaderValueOption_ADD_IF_ABSENT
		case header.Append:
			appendAction = corev3.HeaderValueOption_APPEND_IF_EXISTS_OR_ADD
		default:
			appendAction = corev3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD
		}
		// Allow empty headers to be set, but don't add the config to do so unless necessary
		if len(header.Value) == 0 {
			headerValueOptions = append(headerValueOptions, &corev3.HeaderValueOption{
				Header: &corev3.HeaderValue{
					Key: header.Name,
				},
				AppendAction:   appendAction,
				KeepEmptyValue: true,
			})
		} else {
			for _, val := range header.Value {
				headerValueOptions = append(headerValueOptions, &corev3.HeaderValueOption{
					Header: &corev3.HeaderValue{
						Key:   header.Name,
						Value: val,
					},
					AppendAction:   appendAction,
					KeepEmptyValue: val == "",
				})
			}
		}
	}

	return headerValueOptions
}

func buildHashPolicy(httpRoute *ir.HTTPRoute) []*routev3.RouteAction_HashPolicy {
	// Return early
	if httpRoute == nil ||
		httpRoute.Traffic == nil ||
		httpRoute.Traffic.LoadBalancer == nil ||
		httpRoute.Traffic.LoadBalancer.ConsistentHash == nil {
		return nil
	}

	return buildConsistentHashPolicy(httpRoute.Traffic.LoadBalancer.ConsistentHash)
}

func buildConsistentHashPolicy(ch *ir.ConsistentHash) []*routev3.RouteAction_HashPolicy {
	if ch == nil {
		return nil
	}

	switch {
	case ch.Headers != nil:
		hps := make([]*routev3.RouteAction_HashPolicy, 0, len(ch.Headers))
		for _, h := range ch.Headers {
			hp := &routev3.RouteAction_HashPolicy{
				PolicySpecifier: &routev3.RouteAction_HashPolicy_Header_{
					Header: &routev3.RouteAction_HashPolicy_Header{
						HeaderName: h.Name,
					},
				},
			}
			hps = append(hps, hp)
		}
		return hps
	case ch.Cookie != nil:
		hashPolicy := &routev3.RouteAction_HashPolicy{
			PolicySpecifier: &routev3.RouteAction_HashPolicy_Cookie_{
				Cookie: &routev3.RouteAction_HashPolicy_Cookie{
					Name: ch.Cookie.Name,
				},
			},
		}
		if ch.Cookie.TTL != nil {
			d, err := time.ParseDuration(string(*ch.Cookie.TTL))
			if err != nil {
				return nil
			}
			hashPolicy.GetCookie().Ttl = durationpb.New(d)
		}
		if ch.Cookie.Attributes != nil {
			attributes := make([]*routev3.RouteAction_HashPolicy_CookieAttribute, 0, len(ch.Cookie.Attributes))
			for name, value := range ch.Cookie.Attributes {
				attributes = append(attributes, &routev3.RouteAction_HashPolicy_CookieAttribute{
					Name:  name,
					Value: value,
				})
			}
			hashPolicy.GetCookie().Attributes = attributes
		}
		return []*routev3.RouteAction_HashPolicy{hashPolicy}
	case ch.SourceIP != nil:
		if !*ch.SourceIP {
			return nil
		}
		hashPolicy := &routev3.RouteAction_HashPolicy{
			PolicySpecifier: &routev3.RouteAction_HashPolicy_ConnectionProperties_{
				ConnectionProperties: &routev3.RouteAction_HashPolicy_ConnectionProperties{
					SourceIp: true,
				},
			},
		}
		return []*routev3.RouteAction_HashPolicy{hashPolicy}
	case ch.QueryParams != nil:
		hps := make([]*routev3.RouteAction_HashPolicy, 0, len(ch.QueryParams))
		for _, q := range ch.QueryParams {
			if q == nil {
				continue
			}
			hp := &routev3.RouteAction_HashPolicy{
				PolicySpecifier: &routev3.RouteAction_HashPolicy_QueryParameter_{
					QueryParameter: &routev3.RouteAction_HashPolicy_QueryParameter{
						Name: q.Name,
					},
				},
			}
			hps = append(hps, hp)
		}
		return hps
	default:
		return nil
	}
}

func buildRetryPolicy(route *ir.HTTPRoute) (*routev3.RetryPolicy, error) {
	rr := route.GetRetry()
	anyCfg, err := proto.ToAnyWithValidation(&previoushost.PreviousHostsPredicate{})
	if err != nil {
		return nil, err
	}
	rp := &routev3.RetryPolicy{
		RetryOn:              retryDefaultRetryOn,
		RetriableStatusCodes: []uint32{retryDefaultRetriableStatusCode},
		NumRetries:           &wrapperspb.UInt32Value{Value: retryDefaultNumRetries},
		RetryHostPredicate: []*routev3.RetryPolicy_RetryHostPredicate{
			{
				Name: "envoy.retry_host_predicates.previous_hosts",
				ConfigType: &routev3.RetryPolicy_RetryHostPredicate_TypedConfig{
					TypedConfig: anyCfg,
				},
			},
		},
		HostSelectionRetryMaxAttempts: 5,
	}

	if rr.NumRetries != nil {
		rp.NumRetries = &wrapperspb.UInt32Value{Value: *rr.NumRetries}
	}

	if rr.NumAttemptsPerPriority != nil && *rr.NumAttemptsPerPriority > 0 {
		anyCfgPriority, err := proto.ToAnyWithValidation(&previouspriority.PreviousPrioritiesConfig{
			UpdateFrequency: *rr.NumAttemptsPerPriority,
		})
		if err != nil {
			return nil, err
		}
		rp.RetryPriority = &routev3.RetryPolicy_RetryPriority{
			Name: "envoy.retry_priorities.previous_priorities",
			ConfigType: &routev3.RetryPolicy_RetryPriority_TypedConfig{
				TypedConfig: anyCfgPriority,
			},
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

		rp.RetriableStatusCodes = buildRetryStatusCodes(rr.RetryOn.HTTPStatusCodes)
	}

	if rr.PerRetry != nil {
		if rr.PerRetry.Timeout != nil {
			rp.PerTryTimeout = durationpb.New(rr.PerRetry.Timeout.Duration)
		}

		if rr.PerRetry.BackOff != nil {
			bbo := false
			rbo := &routev3.RetryPolicy_RetryBackOff{}
			if rr.PerRetry.BackOff.BaseInterval != nil {
				rbo.BaseInterval = durationpb.New(rr.PerRetry.BackOff.BaseInterval.Duration)
				bbo = true
			}

			if rr.PerRetry.BackOff.MaxInterval != nil {
				rbo.MaxInterval = durationpb.New(rr.PerRetry.BackOff.MaxInterval.Duration)
				bbo = true
			}

			if bbo {
				rp.RetryBackOff = rbo
			}
		}
	}
	return rp, nil
}

func buildRouteTracing(httpRoute *ir.HTTPRoute) (*routev3.Tracing, error) {
	if httpRoute == nil || httpRoute.Traffic == nil ||
		httpRoute.Traffic.Telemetry == nil ||
		httpRoute.Traffic.Telemetry.Tracing == nil {
		return nil, nil
	}

	tracing := httpRoute.Traffic.Telemetry.Tracing
	tags, err := buildTracingTags(tracing.CustomTags, tracing.Tags)
	if err != nil {
		return nil, fmt.Errorf("failed to build route tracing tags:%w", err)
	}

	op, upstreamOp := buildTracingOperation(tracing.SpanName)

	return &routev3.Tracing{
		ClientSampling:    fractionalpercent.FromFractionOrZero(tracing.ClientSamplingFraction),
		RandomSampling:    fractionalpercent.FromFraction(tracing.SamplingFraction),
		OverallSampling:   fractionalpercent.FromFraction(tracing.OverallSamplingFraction),
		CustomTags:        tags,
		Operation:         op,
		UpstreamOperation: upstreamOp,
	}, nil
}

func buildRetryStatusCodes(codes []ir.HTTPStatus) []uint32 {
	ret := make([]uint32, len(codes))
	for i, c := range codes {
		ret[i] = uint32(c)
	}
	return ret
}

// buildRetryOn concatenates triggers to a comma-delimited string.
// An error is returned if a trigger is not in the list of supported values (not likely, due to prior validations).
func buildRetryOn(triggers []ir.TriggerEnum) (string, error) {
	if len(triggers) == 0 {
		return "", nil
	}

	lookup := map[ir.TriggerEnum]string{
		ir.Error5XX:             "5xx",
		ir.GatewayError:         "gateway-error",
		ir.Reset:                "reset",
		ir.ResetBeforeRequest:   "reset-before-request",
		ir.ConnectFailure:       "connect-failure",
		ir.Retriable4XX:         "retriable-4xx",
		ir.RefusedStream:        "refused-stream",
		ir.RetriableStatusCodes: "retriable-status-codes",
		ir.Cancelled:            "cancelled",
		ir.DeadlineExceeded:     "deadline-exceeded",
		ir.Internal:             "internal",
		ir.ResourceExhausted:    "resource-exhausted",
		ir.Unavailable:          "unavailable",
	}

	var b strings.Builder

	if t, found := lookup[triggers[0]]; found {
		b.WriteString(t)
	} else {
		return "", errors.New("unsupported RetryOn trigger")
	}

	for _, v := range triggers[1:] {
		if t, found := lookup[v]; found {
			b.WriteString(",")
			b.WriteString(t)
		} else {
			return "", errors.New("unsupported RetryOn trigger")
		}
	}

	return b.String(), nil
}
