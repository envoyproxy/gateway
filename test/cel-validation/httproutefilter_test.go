// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build celvalidation

package celvalidation

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestHTTPRouteFilter(t *testing.T) {
	ctx := context.Background()
	authServerURL := "https://oauth.example.com/oauth2/token"
	ftpServerURL := "ftp://oauth.example.com/oauth2/token"
	baseHTTPRouteFilter := egv1a1.HTTPRouteFilter{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "hrf",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.HTTPRouteFilterSpec{},
	}

	cases := []struct {
		desc         string
		mutate       func(httproutefilter *egv1a1.HTTPRouteFilter)
		mutateStatus func(httproutefilter *egv1a1.HTTPRouteFilter)
		wantErrors   []string
	}{
		{
			desc: "valid regex redirect",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.Redirect = &egv1a1.HTTPRedirectFilter{Path: egv1a1.HTTPPathModifier{
					Type:              egv1a1.RegexHTTPPathModifier,
					ReplaceRegexMatch: &egv1a1.ReplaceRegexMatch{Pattern: `^/blogs/([0-9]+)$`, Substitution: `/post-\1`},
				}}
			},
		},
		{
			desc: "redirect conflicts with rewrite",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.Redirect = &egv1a1.HTTPRedirectFilter{Path: egv1a1.HTTPPathModifier{
					Type:              egv1a1.RegexHTTPPathModifier,
					ReplaceRegexMatch: &egv1a1.ReplaceRegexMatch{Pattern: "old", Substitution: "new"},
				}}
				hrf.Spec.URLRewrite = &egv1a1.HTTPURLRewriteFilter{}
			},
			wantErrors: []string{"redirect cannot be combined with urlRewrite or directResponse"},
		},
		{
			desc: "redirect conflicts with direct response",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.Redirect = &egv1a1.HTTPRedirectFilter{Path: egv1a1.HTTPPathModifier{
					Type:              egv1a1.RegexHTTPPathModifier,
					ReplaceRegexMatch: &egv1a1.ReplaceRegexMatch{Pattern: "old", Substitution: "new"},
				}}
				hrf.Spec.DirectResponse = &egv1a1.HTTPDirectResponseFilter{}
			},
			wantErrors: []string{"redirect cannot be combined with urlRewrite or directResponse"},
		},
		{
			desc: "redirect missing regex settings",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.Redirect = &egv1a1.HTTPRedirectFilter{Path: egv1a1.HTTPPathModifier{Type: egv1a1.RegexHTTPPathModifier}}
			},
			wantErrors: []string{"If HTTPPathModifier type is ReplaceRegexMatch, replaceRegexMatch field needs to be set."},
		},
		{
			desc: "redirect empty substitution",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.Redirect = &egv1a1.HTTPRedirectFilter{Path: egv1a1.HTTPPathModifier{
					Type:              egv1a1.RegexHTTPPathModifier,
					ReplaceRegexMatch: &egv1a1.ReplaceRegexMatch{Pattern: "old"},
				}}
			},
			wantErrors: []string{"redirect substitution must not be empty"},
		},
		{
			desc: "Valid RegexHTTPPathModifier",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Path: &egv1a1.HTTPPathModifier{
							Type: egv1a1.RegexHTTPPathModifier,
							ReplaceRegexMatch: &egv1a1.ReplaceRegexMatch{
								Pattern:      "foo",
								Substitution: "bar",
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid RegexHTTPPathModifier missing settings",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Path: &egv1a1.HTTPPathModifier{
							Type: egv1a1.RegexHTTPPathModifier,
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.path: Invalid value:",
				": If HTTPPathModifier type is ReplaceRegexMatch, replaceRegexMatch field needs to be set.",
			},
		},
		{
			desc: "invalid RegexHTTPPathModifier missing pattern and substitution",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Path: &egv1a1.HTTPPathModifier{
							Type: egv1a1.RegexHTTPPathModifier,
							ReplaceRegexMatch: &egv1a1.ReplaceRegexMatch{
								Pattern:      "",
								Substitution: "",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.path.replaceRegexMatch.pattern: Invalid value: \"\": spec.urlRewrite.path.replaceRegexMatch.pattern in body should be at least 1 chars long",
			},
		},
		{
			desc: "Valid Header",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type:   egv1a1.HeaderHTTPHostnameModifier,
							Header: new("foo"),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Valid SetFromBackend",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type: egv1a1.BackendHTTPHostnameModifier,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Valid PathRegex",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type: egv1a1.PathRegexHTTPHostnameModifier,
							PathRegex: &egv1a1.HostnamePathRegexRewrite{
								Pattern:      "^/node/([0-9]+)/api.*",
								Substitution: "backend-\\1.service.namespace.svc.cluster.local",
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid PathRegex substitution with control characters",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type: egv1a1.PathRegexHTTPHostnameModifier,
							PathRegex: &egv1a1.HostnamePathRegexRewrite{
								Pattern:      "^/node/([0-9]+)/api.*",
								Substitution: "backend-\\1.service\r\n.local",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname.pathRegex.substitution in body should match '^[^\\r\\n\\x00]*$'",
			},
		},
		{
			desc: "Valid appendXForwardedHost false",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type:   egv1a1.HeaderHTTPHostnameModifier,
							Header: new("foo"),
						},
						AppendXForwardedHost: new(false),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Valid appendXForwardedHost true",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type:   egv1a1.HeaderHTTPHostnameModifier,
							Header: new("foo"),
						},
						AppendXForwardedHost: new(true),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid Header missing settings",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type: egv1a1.HeaderHTTPHostnameModifier,
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname: Invalid value:",
				": header must be specified for Header type",
			},
		},
		{
			desc: "invalid SetFromBackend type",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type:   egv1a1.BackendHTTPHostnameModifier,
							Header: new("foo"),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname: Invalid value:",
				": header must be nil if the type is not Header",
			},
		},
		{
			desc: "invalid PathRegex missing settings",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type: egv1a1.PathRegexHTTPHostnameModifier,
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname: Invalid value:",
				": pathRegex must be specified for PathRegex type",
			},
		},
		{
			desc: "invalid PathRegex with header",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type:   egv1a1.PathRegexHTTPHostnameModifier,
							Header: new("foo"),
							PathRegex: &egv1a1.HostnamePathRegexRewrite{
								Pattern:      "^/node/([0-9]+)/api.*",
								Substitution: "backend-\\1.service.namespace.svc.cluster.local",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname: Invalid value:",
				": header must be nil if the type is not Header",
			},
		},
		{
			desc: "invalid Header with pathRegex",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type:   egv1a1.HeaderHTTPHostnameModifier,
							Header: new("foo"),
							PathRegex: &egv1a1.HostnamePathRegexRewrite{
								Pattern:      "^/node/([0-9]+)/api.*",
								Substitution: "backend-\\1.service.namespace.svc.cluster.local",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname: Invalid value:",
				": pathRegex must be nil if the type is not PathRegex",
			},
		},
		{
			desc: "invalid Backend with pathRegex",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type: egv1a1.BackendHTTPHostnameModifier,
							PathRegex: &egv1a1.HostnamePathRegexRewrite{
								Pattern:      "^/node/([0-9]+)/api.*",
								Substitution: "backend-\\1.service.namespace.svc.cluster.local",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname: Invalid value:",
				": pathRegex must be nil if the type is not PathRegex",
			},
		},
		{
			desc: "invalid PathRegex missing pattern and substitution",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					URLRewrite: &egv1a1.HTTPURLRewriteFilter{
						Hostname: &egv1a1.HTTPHostnameModifier{
							Type: egv1a1.PathRegexHTTPHostnameModifier,
							PathRegex: &egv1a1.HostnamePathRegexRewrite{
								Pattern:      "",
								Substitution: "",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.urlRewrite.hostname.pathRegex.pattern: Invalid value: \"\": spec.urlRewrite.hostname.pathRegex.pattern in body should be at least 1 chars long",
			},
		},
		{
			desc: "Valid DirectResponse with header add",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					DirectResponse: &egv1a1.HTTPDirectResponseFilter{
						StatusCode: new(200),
						Header: &gwapiv1.HTTPHeaderFilter{
							Add: []gwapiv1.HTTPHeader{
								{Name: "X-Custom-Header", Value: "value"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Valid DirectResponse with header set",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					DirectResponse: &egv1a1.HTTPDirectResponseFilter{
						StatusCode: new(200),
						Header: &gwapiv1.HTTPHeaderFilter{
							Set: []gwapiv1.HTTPHeader{
								{Name: "X-Custom-Header", Value: "value"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Invalid DirectResponse with header remove",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					DirectResponse: &egv1a1.HTTPDirectResponseFilter{
						StatusCode: new(200),
						Header: &gwapiv1.HTTPHeaderFilter{
							Remove: []string{"X-Header-To-Remove"},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.directResponse.header: Invalid value:",
				": header.remove is not supported for DirectResponse",
			},
		},
		{
			desc: "Valid BackendPriority with highest priority",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					BackendPriority: new(int32(0)),
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Valid BackendPriority with max value",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					BackendPriority: new(int32(128)),
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Invalid BackendPriority exceeding max value",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					BackendPriority: new(int32(129)),
				}
			},
			wantErrors: []string{
				"spec.backendPriority: Invalid value: 129:",
				"should be less than or equal to 128",
			},
		},
		{
			desc: "valid RequestMirror with Literal",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					RequestMirror: &egv1a1.HTTPRequestMirrorFilter{
						Hostname: &egv1a1.RequestMirrorHostnameModifier{
							Type:    egv1a1.RequestMirrorHostnameModifierLiteral,
							Literal: new(gwapiv1.PreciseHostname("mirror.example.internal")),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid RequestMirror with Backend",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					RequestMirror: &egv1a1.HTTPRequestMirrorFilter{
						Hostname: &egv1a1.RequestMirrorHostnameModifier{
							Type: egv1a1.RequestMirrorHostnameModifierBackend,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid RequestMirror Literal missing literal field",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					RequestMirror: &egv1a1.HTTPRequestMirrorFilter{
						Hostname: &egv1a1.RequestMirrorHostnameModifier{
							Type: egv1a1.RequestMirrorHostnameModifierLiteral,
						},
					},
				}
			},
			wantErrors: []string{
				"spec.requestMirror.hostname: Invalid value:",
				": literal must be specified for Literal type",
			},
		},
		{
			desc: "invalid RequestMirror Backend with literal set",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					RequestMirror: &egv1a1.HTTPRequestMirrorFilter{
						Hostname: &egv1a1.RequestMirrorHostnameModifier{
							Type:    egv1a1.RequestMirrorHostnameModifierBackend,
							Literal: new(gwapiv1.PreciseHostname("mirror.example.internal")),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.requestMirror.hostname: Invalid value:",
				": literal must be nil if the type is not Literal",
			},
		},
		{
			desc: "invalid RequestMirror Literal with spaces",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					RequestMirror: &egv1a1.HTTPRequestMirrorFilter{
						Hostname: &egv1a1.RequestMirrorHostnameModifier{
							Type:    egv1a1.RequestMirrorHostnameModifierLiteral,
							Literal: new(gwapiv1.PreciseHostname("invalid hostname")),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.requestMirror.hostname.literal: Invalid value:",
			},
		},
		{
			desc: "valid credentialInjection with valueRef",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Header: new("x-credential"),
						Credential: egv1a1.InjectedCredential{
							ValueRef: &gwapiv1.SecretObjectReference{Name: "credential"},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid credentialInjection with oauth2",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Credential: egv1a1.InjectedCredential{
							OAuth2: &egv1a1.InjectedOAuth2Credential{
								TokenEndpoint: authServerURL,
								ClientID:      "client-1",
								ClientSecret:  gwapiv1.SecretObjectReference{Name: "client-secret"},
								Scopes:        []string{"read"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid credentialInjection with oauth2 backendRefs",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Credential: egv1a1.InjectedCredential{
							OAuth2: &egv1a1.InjectedOAuth2Credential{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "idp",
												Port: new(gwapiv1.PortNumber(443)),
											},
										},
									},
								},
								TokenEndpoint: authServerURL,
								ClientID:      "client-1",
								ClientSecret:  gwapiv1.SecretObjectReference{Name: "client-secret"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid credentialInjection with oauth2 backendRef",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Credential: egv1a1.InjectedCredential{
							OAuth2: &egv1a1.InjectedOAuth2Credential{
								BackendCluster: egv1a1.BackendCluster{
									BackendRef: &gwapiv1.BackendObjectReference{
										Name: "idp",
										Port: new(gwapiv1.PortNumber(443)),
									},
								},
								TokenEndpoint: authServerURL,
								ClientID:      "client-1",
								ClientSecret:  gwapiv1.SecretObjectReference{Name: "client-secret"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"BackendRefs must be used, backendRef is not supported.",
			},
		},
		{
			desc: "invalid credentialInjection with both valueRef and oauth2",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Credential: egv1a1.InjectedCredential{
							ValueRef: &gwapiv1.SecretObjectReference{Name: "credential"},
							OAuth2: &egv1a1.InjectedOAuth2Credential{
								TokenEndpoint: authServerURL,
								ClientID:      "client-1",
								ClientSecret:  gwapiv1.SecretObjectReference{Name: "client-secret"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.credentialInjection.credential: Invalid value:",
				"exactly one of valueRef or oauth2 must be set",
			},
		},
		{
			desc: "invalid credentialInjection with neither valueRef nor oauth2",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Credential: egv1a1.InjectedCredential{},
					},
				}
			},
			wantErrors: []string{
				"exactly one of valueRef or oauth2 must be set",
			},
		},
		{
			desc: "invalid credentialInjection with header and oauth2",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Header: new("x-credential"),
						Credential: egv1a1.InjectedCredential{
							OAuth2: &egv1a1.InjectedOAuth2Credential{
								TokenEndpoint: authServerURL,
								ClientID:      "client-1",
								ClientSecret:  gwapiv1.SecretObjectReference{Name: "client-secret"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"header cannot be set when credential.oauth2 is set",
			},
		},
		{
			desc: "invalid credentialInjection oauth2 tokenEndpoint with ftp scheme",
			mutate: func(httproutefilter *egv1a1.HTTPRouteFilter) {
				httproutefilter.Spec = egv1a1.HTTPRouteFilterSpec{
					CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
						Credential: egv1a1.InjectedCredential{
							OAuth2: &egv1a1.InjectedOAuth2Credential{
								TokenEndpoint: ftpServerURL,
								ClientID:      "client-1",
								ClientSecret:  gwapiv1.SecretObjectReference{Name: "client-secret"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.credentialInjection.credential.oauth2.tokenEndpoint: Invalid value:",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			httpRouteFilter := baseHTTPRouteFilter.DeepCopy()
			httpRouteFilter.Name = fmt.Sprintf("hrf-%v", time.Now().UnixNano())

			if tc.mutate != nil {
				tc.mutate(httpRouteFilter)
			}
			err := c.Create(ctx, httpRouteFilter)

			if tc.mutateStatus != nil {
				tc.mutateStatus(httpRouteFilter)
				err = c.Status().Update(ctx, httpRouteFilter)
			}

			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating HTTPRouteFilter; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating HTTPRouteFilter; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}

func TestHTTPRouteFilterGRPCJSONTranscoder(t *testing.T) {
	ctx := context.Background()
	baseHTTPRouteFilter := egv1a1.HTTPRouteFilter{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "hrf",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.HTTPRouteFilterSpec{},
	}

	transcoder := func(ref gwapiv1.LocalObjectReference) *egv1a1.GRPCJSONTranscoder {
		return &egv1a1.GRPCJSONTranscoder{
			ProtoDescriptor: egv1a1.ProtoDescriptor{ValueRef: ref},
			Services:        []string{"grpcecho.GrpcEcho"},
		}
	}

	cases := []struct {
		desc       string
		mutate     func(hrf *egv1a1.HTTPRouteFilter)
		wantErrors []string
	}{
		{
			desc: "core ConfigMap is accepted",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Kind: "ConfigMap",
					Name: "descriptor",
				})
			},
			wantErrors: []string{},
		},
		{
			desc: "explicit empty group is accepted",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Group: "",
					Kind:  "ConfigMap",
					Name:  "descriptor",
				})
			},
			wantErrors: []string{},
		},
		{
			desc: "non-core group is rejected",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Group: "apps",
					Kind:  "ConfigMap",
					Name:  "descriptor",
				})
			},
			wantErrors: []string{"valueRef must refer to a core ConfigMap"},
		},
		{
			desc: "non-ConfigMap kind is rejected",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Kind: "Secret",
					Name: "descriptor",
				})
			},
			wantErrors: []string{"valueRef must refer to a core ConfigMap"},
		},
		{
			desc: "body sizes are accepted",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Kind: "ConfigMap",
					Name: "descriptor",
				})
				hrf.Spec.GRPCJSONTranscoder.BodySize = &egv1a1.GRPCJSONTranscoderBodySize{
					MaxRequest:  new(resource.MustParse("1Mi")),
					MaxResponse: new(resource.MustParse("64Mi")),
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "zero request body size is rejected",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Kind: "ConfigMap",
					Name: "descriptor",
				})
				hrf.Spec.GRPCJSONTranscoder.BodySize = &egv1a1.GRPCJSONTranscoderBodySize{
					MaxRequest: new(resource.MustParse("0")),
				}
			},
			wantErrors: []string{"spec.grpcJSONTranscoder.bodySize.maxRequest in body should match '^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$'"},
		},
		{
			desc: "negative response body size is rejected",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Kind: "ConfigMap",
					Name: "descriptor",
				})
				hrf.Spec.GRPCJSONTranscoder.BodySize = &egv1a1.GRPCJSONTranscoderBodySize{
					MaxResponse: new(resource.MustParse("-1Mi")),
				}
			},
			wantErrors: []string{"spec.grpcJSONTranscoder.bodySize.maxResponse in body should match '^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$'"},
		},
		{
			desc: "SSE stream format is accepted",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Kind: "ConfigMap",
					Name: "descriptor",
				})
				hrf.Spec.GRPCJSONTranscoder.PrintOptions = &egv1a1.JSONPrintOptions{
					StreamFormat: new(egv1a1.JSONStreamFormatSSE),
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "unknown stream format is rejected",
			mutate: func(hrf *egv1a1.HTTPRouteFilter) {
				hrf.Spec.GRPCJSONTranscoder = transcoder(gwapiv1.LocalObjectReference{
					Kind: "ConfigMap",
					Name: "descriptor",
				})
				hrf.Spec.GRPCJSONTranscoder.PrintOptions = &egv1a1.JSONPrintOptions{
					StreamFormat: new(egv1a1.JSONStreamFormat("JSONLines")),
				}
			},
			wantErrors: []string{`spec.grpcJSONTranscoder.printOptions.streamFormat: Unsupported value: "JSONLines": supported values: "Array", "NewlineDelimited", "SSE"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			hrf := baseHTTPRouteFilter.DeepCopy()
			hrf.Name = fmt.Sprintf("hrf-%v", time.Now().UnixNano())

			tc.mutate(hrf)
			err := c.Create(ctx, hrf)

			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating HTTPRouteFilter; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating HTTPRouteFilter; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}
