// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestValidateBackendRefExtensionFilter(t *testing.T) {
	extRef := &gwapiv1.LocalObjectReference{
		Group: gwapiv1.Group(egv1a1.GroupVersion.Group),
		Kind:  egv1a1.KindHTTPRouteFilter,
		Name:  "test-filter",
	}

	tests := []struct {
		name      string
		spec      egv1a1.HTTPRouteFilterSpec
		wantError string
	}{
		{
			name: "directResponse rejected on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				DirectResponse: &egv1a1.HTTPDirectResponseFilter{
					StatusCode: new(200),
				},
			},
			wantError: "directResponse HTTPRouteFilter is not supported within BackendRef",
		},
		{
			name: "matches rejected on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				Matches: []egv1a1.HTTPRouteMatchFilter{{}},
			},
			wantError: "matches HTTPRouteFilter is not supported within BackendRef",
		},
		{
			name: "urlRewrite path rejected on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				URLRewrite: &egv1a1.HTTPURLRewriteFilter{
					Path: &egv1a1.HTTPPathModifier{
						Type: egv1a1.RegexHTTPPathModifier,
					},
				},
			},
			wantError: "urlRewrite HTTPRouteFilter is not supported within BackendRef",
		},
		{
			name: "urlRewrite hostname rejected on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				URLRewrite: &egv1a1.HTTPURLRewriteFilter{
					Hostname: &egv1a1.HTTPHostnameModifier{
						Type: egv1a1.BackendHTTPHostnameModifier,
					},
				},
			},
			wantError: "urlRewrite HTTPRouteFilter is not supported within BackendRef",
		},
		{
			name: "urlRewrite appendXForwardedHost rejected on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				URLRewrite: &egv1a1.HTTPURLRewriteFilter{
					AppendXForwardedHost: new(false),
				},
			},
			wantError: "urlRewrite HTTPRouteFilter is not supported within BackendRef",
		},
		{
			name: "requestMirror rejected on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				RequestMirror: &egv1a1.HTTPRequestMirrorFilter{},
			},
			wantError: "requestMirror HTTPRouteFilter is not supported within BackendRef",
		},
		{
			name: "backendPriority allowed on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				BackendPriority: new(int32(1)),
			},
		},
		{
			name: "credentialInjection allowed on backendRef",
			spec: egv1a1.HTTPRouteFilterSpec{
				CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
					Header: new("Authorization"),
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resources := &resource.Resources{
				HTTPRouteFilters: []*egv1a1.HTTPRouteFilter{
					{
						ObjectMeta: metav1.ObjectMeta{
							Name:      "test-filter",
							Namespace: "default",
						},
						Spec: tc.spec,
					},
				},
			}
			err := validateBackendRefExtensionFilter(resources, "default", extRef)
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Equal(t, tc.wantError, err.Error())
				require.Equal(t, status.RouteReasonUnsupportedRefValue, err.Reason())
			}
		})
	}
}

func TestProcessHTTPFiltersAfterDirectResponse(t *testing.T) {
	translator := &Translator{
		Logger: logging.DefaultLogger(nil, egv1a1.LogLevelError),
	}
	route := &HTTPRouteContext{
		HTTPRoute: &gwapiv1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-route",
				Namespace: "default",
			},
		},
	}
	resources := &resource.Resources{
		HTTPRouteFilters: []*egv1a1.HTTPRouteFilter{
			{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "direct-resp",
					Namespace: "default",
				},
				Spec: egv1a1.HTTPRouteFilterSpec{
					DirectResponse: &egv1a1.HTTPDirectResponseFilter{
						StatusCode: new(200),
					},
				},
			},
		},
	}
	directRespFilter := gwapiv1.HTTPRouteFilter{
		Type: gwapiv1.HTTPRouteFilterExtensionRef,
		ExtensionRef: &gwapiv1.LocalObjectReference{
			Group: gwapiv1.Group(egv1a1.GroupVersion.Group),
			Kind:  egv1a1.KindHTTPRouteFilter,
			Name:  "direct-resp",
		},
	}
	respHeaderFilter := gwapiv1.HTTPRouteFilter{
		Type: gwapiv1.HTTPRouteFilterResponseHeaderModifier,
		ResponseHeaderModifier: &gwapiv1.HTTPHeaderFilter{
			Set: []gwapiv1.HTTPHeader{{Name: "X-After-Direct", Value: "yes"}},
		},
	}
	redirectFilter := gwapiv1.HTTPRouteFilter{
		Type: gwapiv1.HTTPRouteFilterRequestRedirect,
		RequestRedirect: &gwapiv1.HTTPRequestRedirectFilter{
			StatusCode: new(301),
		},
	}

	t.Run("response header modifier after user DirectResponse is applied", func(t *testing.T) {
		ctx, errs := translator.ProcessHTTPFilters(nil, route, []gwapiv1.HTTPRouteFilter{
			directRespFilter,
			respHeaderFilter,
		}, 0, resources, resource.XdsIRMap{})
		require.Empty(t, errs)
		require.NotNil(t, ctx.DirectResponse)
		require.Equal(t, uint32(200), *ctx.DirectResponse.StatusCode)
		require.Len(t, ctx.AddResponseHeaders, 1)
		require.Equal(t, "X-After-Direct", ctx.AddResponseHeaders[0].Name)
	})

	t.Run("invalid filter after user DirectResponse is reported", func(t *testing.T) {
		ctx, errs := translator.ProcessHTTPFilters(nil, route, []gwapiv1.HTTPRouteFilter{
			directRespFilter,
			{
				Type: gwapiv1.HTTPRouteFilterExtensionRef,
				ExtensionRef: &gwapiv1.LocalObjectReference{
					Group: gwapiv1.Group(egv1a1.GroupVersion.Group),
					Kind:  egv1a1.KindHTTPRouteFilter,
					Name:  "missing-filter",
				},
			},
		}, 0, resources, resource.XdsIRMap{})
		require.NotEmpty(t, errs)
		require.NotNil(t, ctx.DirectResponse)
		require.Equal(t, uint32(500), *ctx.DirectResponse.StatusCode)
	})

	t.Run("filters after error-induced DirectResponse are still skipped", func(t *testing.T) {
		ctx, errs := translator.ProcessHTTPFilters(nil, route, []gwapiv1.HTTPRouteFilter{
			{
				Type: gwapiv1.HTTPRouteFilterExtensionRef,
				ExtensionRef: &gwapiv1.LocalObjectReference{
					Group: gwapiv1.Group(egv1a1.GroupVersion.Group),
					Kind:  egv1a1.KindHTTPRouteFilter,
					Name:  "missing-filter",
				},
			},
			respHeaderFilter,
		}, 0, resources, resource.XdsIRMap{})
		require.NotEmpty(t, errs)
		require.NotNil(t, ctx.DirectResponse)
		require.Equal(t, uint32(500), *ctx.DirectResponse.StatusCode)
		require.Empty(t, ctx.AddResponseHeaders)
	})

	t.Run("DirectResponse and RequestRedirect conflict regardless of order", func(t *testing.T) {
		for _, filters := range [][]gwapiv1.HTTPRouteFilter{
			{directRespFilter, redirectFilter},
			{redirectFilter, directRespFilter},
		} {
			ctx, errs := translator.ProcessHTTPFilters(nil, route, filters, 0, resources, resource.XdsIRMap{})
			require.Len(t, errs, 1)
			require.Equal(t, redirectDirectResponseConflictMsg, errs[0].Error())
			require.Equal(t, gwapiv1.RouteReasonIncompatibleFilters, errs[0].Reason())
			require.Nil(t, ctx.DirectResponse)
			require.Nil(t, ctx.RedirectResponse)
		}
	})

	t.Run("duplicate DirectResponse filters are rejected without overwriting the first", func(t *testing.T) {
		secondResources := &resource.Resources{
			HTTPRouteFilters: append(resources.HTTPRouteFilters, &egv1a1.HTTPRouteFilter{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "direct-resp-403",
					Namespace: "default",
				},
				Spec: egv1a1.HTTPRouteFilterSpec{
					DirectResponse: &egv1a1.HTTPDirectResponseFilter{
						StatusCode: new(403),
						Header: &gwapiv1.HTTPHeaderFilter{
							Set: []gwapiv1.HTTPHeader{{Name: "X-First", Value: "403"}},
						},
					},
				},
			}),
		}
		firstFilter := gwapiv1.HTTPRouteFilter{
			Type: gwapiv1.HTTPRouteFilterExtensionRef,
			ExtensionRef: &gwapiv1.LocalObjectReference{
				Group: gwapiv1.Group(egv1a1.GroupVersion.Group),
				Kind:  egv1a1.KindHTTPRouteFilter,
				Name:  "direct-resp-403",
			},
		}

		ctx, errs := translator.ProcessHTTPFilters(nil, route, []gwapiv1.HTTPRouteFilter{
			firstFilter,
			directRespFilter,
		}, 0, secondResources, resource.XdsIRMap{})
		require.Len(t, errs, 1)
		require.Equal(t, multipleDirectResponsesMsg, errs[0].Error())
		require.Equal(t, gwapiv1.RouteReasonUnsupportedValue, errs[0].Reason())
		require.NotNil(t, ctx.DirectResponse)
		require.Equal(t, uint32(403), *ctx.DirectResponse.StatusCode)
		require.Len(t, ctx.AddResponseHeaders, 1)

		grpcCtx, grpcErrs := translator.ProcessGRPCFilters(nil, route, []gwapiv1.GRPCRouteFilter{
			{
				Type:         gwapiv1.GRPCRouteFilterExtensionRef,
				ExtensionRef: firstFilter.ExtensionRef,
			},
			{
				Type:         gwapiv1.GRPCRouteFilterExtensionRef,
				ExtensionRef: directRespFilter.ExtensionRef,
			},
		}, secondResources, resource.XdsIRMap{})
		require.Len(t, grpcErrs, 1)
		require.Equal(t, multipleDirectResponsesMsg, grpcErrs[0].Error())
		require.NotNil(t, grpcCtx.DirectResponse)
		require.Equal(t, uint32(403), *grpcCtx.DirectResponse.StatusCode)
	})
}
