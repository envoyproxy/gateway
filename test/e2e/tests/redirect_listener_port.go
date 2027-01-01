// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"

	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
)

func init() {
	ConformanceTests = append(ConformanceTests, RedirectListenerPortTest)
}

// RedirectListenerPortTest tests that the redirect port is derived from the redirect scheme
// or the listener, and not from the request's Host header, when the redirect doesn't set a
// hostname and port. It's only added to the Location header if it isn't the scheme's default.
var RedirectListenerPortTest = suite.ConformanceTest{
	ShortName:   "RedirectListenerPort",
	Description: "Redirects without a hostname and port should not reuse the port in the Host header",
	Manifests:   []string{"testdata/redirect-listener-port.yaml"},

	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "redirect-listener-port", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

		ancestorRef := gwapiv1.ParentReference{
			Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
			Kind:      gatewayapi.KindPtr(resource.KindGateway),
			Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
			Name:      gwapiv1.ObjectName(gwNN.Name),
		}
		ClientTrafficPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "redirect-listener-port-ctp", Namespace: ns}, suite.ControllerName, ancestorRef)

		testCases := []struct {
			name             string
			host             string
			path             string
			forwardedProto   string
			expectedLocation string
		}{
			{
				name:             "listener port",
				host:             "example.com",
				path:             "/redirect-listener-port/path",
				expectedLocation: "http://example.com/new",
			},
			{
				name:             "host with a different port",
				host:             "example.com:8080",
				path:             "/redirect-listener-port/path",
				expectedLocation: "http://example.com/new",
			},
			{
				name:             "TLS offload",
				host:             "example.com",
				path:             "/redirect-listener-port/path",
				forwardedProto:   "https",
				expectedLocation: "https://example.com:80/new",
			},
			{
				name:             "TLS offload and host with a different port",
				host:             "example.com:8443",
				path:             "/redirect-listener-port/path",
				forwardedProto:   "https",
				expectedLocation: "https://example.com:80/new",
			},
			{
				name:             "TLS offload and host with the listener port",
				host:             "example.com:80",
				path:             "/redirect-listener-port/path",
				forwardedProto:   "https",
				expectedLocation: "https://example.com:80/new",
			},
			{
				name:             "https redirect and host with a different port",
				host:             "example.com:8080",
				path:             "/redirect-listener-port/https",
				expectedLocation: "https://example.com/new",
			},
			{
				name:             "https redirect to port 80",
				host:             "example.com:8080",
				path:             "/redirect-listener-port/https-80",
				expectedLocation: "https://example.com:80/new",
			},
			{
				name:             "http redirect to port 443",
				host:             "example.com:8080",
				path:             "/redirect-listener-port/http-443",
				expectedLocation: "http://example.com:443/new",
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				var headers map[string]string
				if tc.forwardedProto != "" {
					headers = map[string]string{"X-Forwarded-Proto": tc.forwardedProto}
				}
				expected := http.ExpectedResponse{
					Request: http.Request{
						Host:             tc.host,
						Path:             tc.path,
						Headers:          headers,
						UnfollowRedirect: true,
					},
					Namespace: ns,
				}
				req := http.MakeRequest(t, &expected, gwAddr, "HTTP", "http")

				// Compare the raw Location header, as ExpectedResponse.RedirectRequest doesn't
				// distinguish between a missing port and the scheme's default port.
				http.AwaitConvergence(t, suite.TimeoutConfig, func(_ time.Duration) bool {
					_, cRes, err := suite.RoundTripper.CaptureRoundTrip(req)
					if err != nil {
						tlog.Logf(t, "request failed, not ready yet: %v", err)
						return false
					}
					location := cRes.Headers["Location"]
					if cRes.StatusCode != 302 || len(location) != 1 || location[0] != tc.expectedLocation {
						tlog.Logf(t, "expected status 302 and Location %q, got status %d and Location %q", tc.expectedLocation, cRes.StatusCode, location)
						return false
					}
					return true
				})
			})
		}
	},
}
