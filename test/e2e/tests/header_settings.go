// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"testing"

	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"

	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
)

func init() {
	ConformanceTests = append(ConformanceTests, HeaderSettingsTest)
}

var HeaderSettingsTest = suite.ConformanceTest{
	ShortName:   "HeaderSettings",
	Description: "Modify headers before regular processing",
	Manifests:   []string{"testdata/header-settings.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("Early header modifications should apply", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "http-with-early-headers", Namespace: ns}
			gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

			ancestorRef := gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			}
			ClientTrafficPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "early-header-modifier-ctp", Namespace: ns}, suite.ControllerName, ancestorRef)

			expected := http.ExpectedResponse{
				Request: http.Request{
					Path: "/early-header",
					Headers: map[string]string{
						"early-added-header":         "client",
						"early-set-header":           "client",
						"early-removed-header":       "client",
						"early-removed-regex-header": "client",
					},
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Path: "/early-header",
						Headers: map[string]string{
							"early-added-header":         "client,early,late", // client, early and late are all added to header
							"early-set-header":           "early,late",        // early set overwrites client value
							"early-removed-header":       "late",              // removed by early, so only late value exists
							"early-removed-regex-header": "late",              // removed by early, so only late value exists
						},
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)
		})

		t.Run("Late header modifications should apply", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "http-with-late-headers", Namespace: ns}
			gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

			ancestorRef := gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			}
			ClientTrafficPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "early-header-modifier-ctp", Namespace: ns}, suite.ControllerName, ancestorRef)

			expected := http.ExpectedResponse{
				Request: http.Request{
					Path: "/late-header",
				},
				BackendSetResponseHeaders: map[string]string{
					"late-added-header":           "backend",
					"late-set-header":             "backend",
					"late-removed-header":         "backend",
					"late-removed-regex-header":   "backend",
					"late-add-if-absent-existing": "backend",
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers: map[string]string{
						"late-added-header":           "backend,filter,late",
						"late-set-header":             "late",
						"late-add-if-absent-header":   "late-default",   // added because header was absent
						"late-add-if-absent-existing": "backend,filter", // NOT overwritten because header already existed
					},
					AbsentHeaders: []string{
						"late-removed-header",
						"late-removed-regex-header",
					},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)
		})

		t.Run("Late request header modifications should apply after the HTTP filters", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "http-with-late-request-headers", Namespace: ns}
			gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

			ancestorRef := gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			}
			ClientTrafficPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "early-header-modifier-ctp", Namespace: ns}, suite.ControllerName, ancestorRef)
			EnvoyExtensionPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "late-request-headers-lua", Namespace: ns}, suite.ControllerName, ancestorRef)

			expected := http.ExpectedResponse{
				Request: http.Request{
					Path: "/late-request-header",
					Headers: map[string]string{
						"late-request-set-header":     "client",
						"late-request-removed-header": "client",
					},
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Path: "/late-request-header",
						Headers: map[string]string{
							"late-request-set-header": "late,route", // late set overwrites client value, route filter is applied after it
							"lua-seen-header":         "client",     // the Lua filter still sees the header removed by late
						},
					},
					AbsentHeaders: []string{
						"late-request-removed-header",
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)
		})

		t.Run("Ordered early header mutations should apply in list order", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "http-with-ordered-headers", Namespace: ns}
			gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

			ancestorRef := gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			}
			ClientTrafficPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "early-header-modifier-ctp", Namespace: ns}, suite.ControllerName, ancestorRef)

			expected := http.ExpectedResponse{
				Request: http.Request{
					Path: "/ordered-header",
					Headers: map[string]string{
						"x-ordered-header":   "client",
						"x-ordered-recreate": "client",
					},
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Path: "/ordered-header",
						Headers: map[string]string{
							// mutations run in order: Overwrite client value to "1", then Append "2".
							"x-ordered-header": "1,2",
							// mutations run in order: Remove the client value, then Append a fresh
							// one. Because the write uses Append (not Overwrite), the result is only
							// "recreated" if the remove ran first; otherwise it would be
							// "client,recreated". This proves the ordered execution.
							"x-ordered-recreate": "recreated",
						},
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)
		})

		t.Run("Multi value header modifications should apply", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "http-with-multi-value-headers", Namespace: ns}
			gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

			// This testcase verifies that comma-separated values in header modifications work correctly.
			expected := http.ExpectedResponse{
				Request: http.Request{
					Path: "/multi-value-header",
					Headers: map[string]string{
						"custom-request-header": "foo",
					},
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Path: "/multi-value-header",
						Headers: map[string]string{
							// Add operation: "bar,baz" is appended to client's "foo" value
							"custom-request-header": "foo,bar,baz",
						},
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers: map[string]string{
						"Cache-Control":          "private,no-store",
						"custom-response-header": "one,two",
					},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expected)
		})
	},
}
