// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/config"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/roundtripper"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"

	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/test/utils/prometheus"
)

func prometheusVectorHasSamples(v model.Value) bool {
	if v == nil || v.Type() != model.ValVector {
		return false
	}

	return len(v.(model.Vector)) > 0
}

func init() {
	ConformanceTests = append(ConformanceTests,
		RateLimitCIDRMatchTest,
		RateLimitCIDRInvertMatchAlwaysEnforce,
		RateLimitCIDRInvertAlwaysExemptTest,
		RateLimitHeaderMatchTest,
		RateLimitMethodMatchTest,
		RateLimitPathMatchTest,
		GlobalRateLimitHeaderInvertMatchTest,
		RateLimitHeadersDisabled,
		RateLimitDisableRetryAfterHeaderTest,
		RateLimitBasedJwtClaims,
		RateLimitMultipleListenersTest,
		RateLimitHeadersAndCIDRMatchTest,
		UsageRateLimitTest,
		RateLimitGlobalSharedCidrMatchTest,
		RateLimitGlobalSharedGatewayHeaderMatch,
		RateLimitGlobalMerge,
		RateLimitGlobalShadowModeTest,
		RateLimitQueryParametersTest,
		RateLimitGlobalSharedWithCost,
		RateLimitDistinctOverridesTest,
		RateLimitDistinctOverridesMethodTest,
		RateLimitDistinctOverridesPathTest,
	)
}

var RateLimitCIDRMatchTest = suite.ConformanceTest{
	ShortName:   "RateLimitCIDRMatch",
	Description: "Limit all requests that match CIDR",
	Manifests:   []string{"testdata/ratelimit-cidr-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("block all ips", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "cidr-ratelimit", Namespace: ns}
			gwNN := types.NamespacedName{Name: "ratelimit-cidr-match", Namespace: ns}
			gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)

			BackendTrafficPolicyMustBeAccepted(t, suite.Client,
				types.NamespacedName{Name: "ratelimit-all-ips", Namespace: ns},
				suite.ControllerName, gwapiv1.ParentReference{
					Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
					Kind:      gatewayapi.KindPtr(resource.KindGateway),
					Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
					Name:      gwapiv1.ObjectName(gwNN.Name),
				})
			WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/cidr-match",
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests, and expect 429 at the end
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request: http.Request{
					Path: "/cidr-match",
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			})
			// make sure that metric worked as expected.
			if err := wait.PollUntilContextTimeout(t.Context(), 3*time.Second, time.Minute, true, func(_ context.Context) (done bool, err error) {
				v, err := prometheus.QueryPrometheus(suite.Client, `ratelimit_service_rate_limit_over_limit{key2="masked_remote_address_0_0_0_0/0"}`)
				if err != nil {
					tlog.Logf(t, "failed to query prometheus: %v", err)
					return false, err
				}
				if prometheusVectorHasSamples(v) {
					tlog.Logf(t, "got expected value: %v", v)
					return true, nil
				}
				return false, nil
			}); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}
		})

		t.Run("merge listener should be blocked", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "cidr-ratelimit", Namespace: ns}
			gwNN := types.NamespacedName{Name: "ratelimit-gateway", Namespace: ns}
			gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)

			BackendTrafficPolicyMustBeAccepted(t, suite.Client,
				types.NamespacedName{Name: "ratelimit-all-ips", Namespace: ns},
				suite.ControllerName, gwapiv1.ParentReference{
					Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
					Kind:      gatewayapi.KindPtr(resource.KindGateway),
					Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
					Name:      gwapiv1.ObjectName(gwNN.Name),
				})
			// The route has no sectionName, so it (and the policy targeting it) attaches to both
			// listeners on this Gateway.
			WaitForRateLimitDomainsToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http-1"), RateLimitListenerDomain(gwNN, "http-2"))

			// ratelimit-gateway serves for both app1.example.com and app2.example.com, and the CIDR rule should apply to both hostnames,
			// requests to both hostnames should be rate limited, and we should see the header in responses.
			for _, host := range []string{"app1.example.com", "app2.example.com"} {
				MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
					Request: http.Request{
						Path: "/cidr-match",
						Host: host,
					},
					Response: http.Response{
						StatusCodes: []int{429},
						Headers: map[string]string{
							"X-Ratelimit-Limit": "3, 3;w=3600",
						},
					},
					Namespace: ns,
				})
			}
		})
	},
}

var RateLimitCIDRInvertMatchAlwaysEnforce = suite.ConformanceTest{
	ShortName:   "RateLimitCIDRInvertMatchAlwaysEnforce",
	Description: "Rate limit all IPs except a defined CIDR (invert match)",
	Manifests:   []string{"testdata/ratelimit-cidr-invert-match-always-enforce.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("rate limit all IPs except CIDR", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "cidr-invert-ratelimit", Namespace: ns}
			gwNN := types.NamespacedName{Name: "ratelimit-cidr-invert-match-always-enforce", Namespace: ns}
			gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)
			WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/ratelimit-cidr-invert-match-always-enforce",
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "2, 2;w=3600"
			// Limit is 2/hour. With invert: true, client IP is not in 192.0.2.0/24 (TEST-NET-1), so the rule applies. Expect 2 OK then 429.
			// keep sending requests till get 200 first, that will cost one 200
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectOkResp)

			// fire the rest of the requests
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the first two requests: %v", err)
			}

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/ratelimit-cidr-invert-match-always-enforce",
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}
			expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (third) request: %v", err)
			}
			// key2 comes from the sanitized stat segment: ":" and IPv4 "." become "_", while "/" is preserved.
			// make sure that metric worked as expected.
			tlog.Logf(t, "checking ratelimit_service stats")
			if err := wait.PollUntilContextTimeout(t.Context(), 3*time.Second, time.Minute, true, func(_ context.Context) (done bool, err error) {
				v, err := prometheus.QueryPrometheus(suite.Client, `ratelimit_service_rate_limit_over_limit{key2="masked_remote_address_invert_192_0_2_0/24"}`)
				if err != nil {
					tlog.Logf(t, "failed to query prometheus: %v", err)
					return false, err
				}
				if prometheusVectorHasSamples(v) {
					tlog.Logf(t, "got expected value: %v", v)
					return true, nil
				}
				return false, nil
			}); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (third) request: %v", err)
			}
		})
	},
}

var RateLimitCIDRInvertAlwaysExemptTest = suite.ConformanceTest{
	ShortName:   "RateLimitCIDRInvertAlwaysExempt",
	Description: "With invert and exempt CIDR 0.0.0.0/0, all clients are exempt so we never see rate limit",
	Manifests:   []string{"testdata/ratelimit-cidr-invert-always-exempt.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("never rate limited when exempt range is all IPv4", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "cidr-invert-always-exempt", Namespace: ns}
			gwNN := types.NamespacedName{Name: "ratelimit-cidr-invert-always-exempt", Namespace: ns}
			gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)
			WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/never-limited",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// Exempt CIDR is 0.0.0.0/0 (all IPv4). With invert: true, the rule applies when client IP is *not* in that range.
			// Every IPv4 client is in 0.0.0.0/0, so the rule never applies — we should never get 429.
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "expected all requests to succeed (no rate limit): %v", err)
			}
		})
	},
}

var RateLimitMethodMatchTest = suite.ConformanceTest{
	ShortName:   "RateLimitMethodMatch",
	Description: "Limit all requests that match method",
	Manifests:   []string{"testdata/ratelimit-method-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "method-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-method-match", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-method-match", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("matched method can got limited", func(t *testing.T) {
			ratelimitHeader := make(map[string]string)

			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:   "/get",
					Method: "POST",
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"
			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests, and expect 429 at the end
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request: http.Request{
					Path:   "/get",
					Method: "POST",
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			})

			// Since POST method already consumed the rate limit quota,
			// DELETE request should be immediately rate limited (both methods share the same counter).
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request: http.Request{
					Path:   "/get",
					Method: "DELETE",
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			})
		})

		t.Run("not matched method cannot got limited", func(t *testing.T) {
			// it does not require any rate limit header, since this request never be rate limited.
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/get",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// send exactly 4 requests, and still expect 200

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})
	},
}

var RateLimitPathMatchTest = suite.ConformanceTest{
	ShortName:   "RateLimitPathMatch",
	Description: "Limit all requests that match path",
	Manifests:   []string{"testdata/ratelimit-path-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "path-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-path-match", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-path-match", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("matched path can got limited", func(t *testing.T) {
			ratelimitHeader := make(map[string]string)

			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/get/specific-path",
				},
				Response: http.Response{
					StatusCode: 200,
					Headers:    ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/get/specific-path",
				},
				Response: http.Response{
					StatusCode: 429,
				},
				Namespace: ns,
			}
			expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")

			// should just send exactly 4 requests, and expect 429

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}

			// Subpath should be rate limited due to prefix matching.
			expectLimitResp = http.ExpectedResponse{
				Request: http.Request{
					Path: "/get/specific-path/subpath",
				},
				Response: http.Response{
					StatusCode: 429,
				},
				Namespace: ns,
			}
			expectLimitReq = http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}

			// Different path (contains the path prefix) should not be rate limited.
			expectOkResp = http.ExpectedResponse{
				Request: http.Request{
					Path: "/get/specific-path2",
				},
				Response: http.Response{
					StatusCode: 200,
				},
				Namespace: ns,
			}
			expectOkReq = http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}
		})

		t.Run("exact path ignores query string", func(t *testing.T) {
			expectOkResp := http.ExpectedResponse{
				Request:   http.Request{Path: "/get/exact-path?foo=bar"},
				Response:  http.Response{StatusCode: 200},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			expectLimitResp := http.ExpectedResponse{
				Request:   http.Request{Path: "/get/exact-path?foo=bar"},
				Response:  http.Response{StatusCode: 429},
				Namespace: ns,
			}
			expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}

			// The plain path shares the same limit bucket, so it is limited too.
			expectLimitResp = http.ExpectedResponse{
				Request:   http.Request{Path: "/get/exact-path"},
				Response:  http.Response{StatusCode: 429},
				Namespace: ns,
			}
			expectLimitReq = http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the plain path: %v", err)
			}
		})

		t.Run("not matched path cannot got limited", func(t *testing.T) {
			// it does not require any rate limit header, since this request never be rate limited.
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/get/no-specific-path",
				},
				Response: http.Response{
					StatusCode: 200,
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// send exactly 4 requests, and still expect 200

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})
	},
}

var RateLimitDistinctOverridesTest = suite.ConformanceTest{
	ShortName:   "RateLimitDistinctOverrides",
	Description: "Distinct default quota with per-value overrides on the same identity key",
	Manifests:   []string{"testdata/ratelimit-distinct-overrides.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "distinct-overrides-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-distinct-overrides", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})

		t.Run("unnamed identity uses the Distinct default", func(t *testing.T) {
			other := map[string]string{"x-user-id": "other"}
			expectOK := http.ExpectedResponse{
				Request: http.Request{Path: "/get", Headers: other},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     map[string]string{"X-Ratelimit-Limit": "3, 3;w=3600"},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/get", Headers: other},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})

		t.Run("override client-a does not share the Distinct default bucket", func(t *testing.T) {
			// Default bucket is already exhausted by "other". If overrides were OR-ed or
			// shared that bucket, client-a would already be 429.
			overrideA := map[string]string{"x-user-id": "client-a"}
			expectOK := http.ExpectedResponse{
				Request: http.Request{Path: "/get", Headers: overrideA},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     map[string]string{"X-Ratelimit-Limit": "5, 5;w=3600"},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/get", Headers: overrideA},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})

		t.Run("override client-c uses the lower limit", func(t *testing.T) {
			clientC := map[string]string{"x-user-id": "client-c"}
			expectOK := http.ExpectedResponse{
				Request: http.Request{Path: "/get", Headers: clientC},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     map[string]string{"X-Ratelimit-Limit": "1, 1;w=3600"},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/get", Headers: clientC},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})

		t.Run("missing Distinct header is not rate limited", func(t *testing.T) {
			expectOK := http.ExpectedResponse{
				Request:   http.Request{Path: "/get"},
				Response:  http.Response{StatusCodes: []int{200}},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, http.MakeRequest(t, &expectOK, gwAddr, "HTTP", "http"), expectOK); err != nil {
				t.Errorf("requests without x-user-id should skip the Distinct action: %v", err)
			}
		})
	},
}

var RateLimitDistinctOverridesMethodTest = suite.ConformanceTest{
	ShortName:   "RateLimitDistinctOverridesMethod",
	Description: "Distinct overrides ANDed with method: POST is limited, GET is not",
	Manifests:   []string{"testdata/ratelimit-distinct-overrides-method.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "distinct-overrides-method-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-distinct-overrides-method", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})

		t.Run("GET is not rate limited", func(t *testing.T) {
			other := map[string]string{"x-user-id": "other"}
			expectOK := http.ExpectedResponse{
				Request:   http.Request{Path: "/get", Method: "GET", Headers: other},
				Response:  http.Response{StatusCodes: []int{200}},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, http.MakeRequest(t, &expectOK, gwAddr, "HTTP", "http"), expectOK); err != nil {
				t.Errorf("GET should skip the POST-only Distinct override rule: %v", err)
			}
		})

		t.Run("POST unnamed identity uses the Distinct default", func(t *testing.T) {
			other := map[string]string{"x-user-id": "other"}
			expectOK := http.ExpectedResponse{
				Request: http.Request{Path: "/get", Method: "POST", Headers: other},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     map[string]string{"X-Ratelimit-Limit": "3, 3;w=3600"},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/get", Method: "POST", Headers: other},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})

		t.Run("POST override client-a does not share the Distinct default bucket", func(t *testing.T) {
			// Default POST bucket is already exhausted by "other". If the
			// override suffix was not cloned, client-a would be unlimited
			// (limit on Distinct, leftover method descriptor) or already 429.
			overrideA := map[string]string{"x-user-id": "client-a"}
			expectOK := http.ExpectedResponse{
				Request: http.Request{Path: "/get", Method: "POST", Headers: overrideA},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     map[string]string{"X-Ratelimit-Limit": "5, 5;w=3600"},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/get", Method: "POST", Headers: overrideA},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})
	},
}

var RateLimitDistinctOverridesPathTest = suite.ConformanceTest{
	ShortName:   "RateLimitDistinctOverridesPath",
	Description: "Distinct overrides ANDed with path: only the matched prefix is limited",
	Manifests:   []string{"testdata/ratelimit-distinct-overrides-path.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "distinct-overrides-path-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-distinct-overrides-path", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})

		t.Run("unmatched path is not rate limited", func(t *testing.T) {
			other := map[string]string{"x-user-id": "other"}
			expectOK := http.ExpectedResponse{
				Request:   http.Request{Path: "/get/free", Headers: other},
				Response:  http.Response{StatusCodes: []int{200}},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, http.MakeRequest(t, &expectOK, gwAddr, "HTTP", "http"), expectOK); err != nil {
				t.Errorf("path outside /get/limited should skip the Distinct override rule: %v", err)
			}
		})

		t.Run("matched path unnamed identity uses the Distinct default", func(t *testing.T) {
			other := map[string]string{"x-user-id": "other"}
			expectOK := http.ExpectedResponse{
				Request: http.Request{Path: "/get/limited", Headers: other},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     map[string]string{"X-Ratelimit-Limit": "3, 3;w=3600"},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/get/limited", Headers: other},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})

		t.Run("matched path override client-a does not share the Distinct default bucket", func(t *testing.T) {
			overrideA := map[string]string{"x-user-id": "client-a"}
			expectOK := http.ExpectedResponse{
				Request: http.Request{Path: "/get/limited", Headers: overrideA},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     map[string]string{"X-Ratelimit-Limit": "5, 5;w=3600"},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOK)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/get/limited", Headers: overrideA},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})
	},
}

var RateLimitHeaderMatchTest = suite.ConformanceTest{
	ShortName:   "RateLimitHeaderMatch",
	Description: "Limit all requests that match headers",
	Manifests:   []string{"testdata/ratelimit-header-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "header-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-header-match", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		// TODO: this seems not right,
		// BTP targets to HTTPRoute instead of Gateway,
		// need to confirm with the implementation.
		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-anded-headers", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("all matched headers can got limited", func(t *testing.T) {
			requestHeaders := map[string]string{
				"x-user-id":  "one",
				"x-user-org": "acme",
			}

			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests, and expect 429 for the last one
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			})
		})

		t.Run("only one matched header cannot got limited", func(t *testing.T) {
			requestHeaders := map[string]string{
				"x-user-id": "one",
			}

			// it does not require any rate limit header, since this request never be rate limited.
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")
			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})
	},
}

var GlobalRateLimitHeaderInvertMatchTest = suite.ConformanceTest{
	ShortName:   "GlobalRateLimitHeaderInvertMatch",
	Description: "Limit all requests that match distinct headers except for which invert is set to true",
	Manifests:   []string{"testdata/ratelimit-header-invert-match-global.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "header-ratelimit-invert", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-header-invert-match-global", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-anded-headers-with-invert", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("all matched headers got limited", func(t *testing.T) {
			requestHeaders := map[string]string{
				"x-user-name": "username",
			}

			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}
			expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")

			// should just send exactly 4 requests, and expect 429

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}
		})

		t.Run("if header matched with invert will not get limited", func(t *testing.T) {
			requestHeaders := map[string]string{
				"x-user-name": "admin",
			}

			// it does not require any rate limit header, since this request never be rate limited.
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// send exactly 4 requests, and still expect 200

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})
	},
}

var RateLimitHeadersDisabled = suite.ConformanceTest{
	ShortName:   "RateLimitHeadersDisabled",
	Description: "Disable rate limit headers",
	Manifests:   []string{"testdata/ratelimit-headers-disabled.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "ratelimit-headers-disabled", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-headers-disabled", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-headers-disabled-btp", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("all matched headers can get limited", func(t *testing.T) {
			requestHeaders := map[string]string{
				"x-user-id":  "one",
				"x-user-org": "acme",
			}

			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			// expectOkResp.Response.Headers["X-Ratelimit-Limit"] is not defined because we disabled it.
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}
			expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")

			// should just send exactly 4 requests, and expect 429

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}
		})

		t.Run("only one matched header cannot got limited", func(t *testing.T) {
			requestHeaders := map[string]string{
				"x-user-id": "one",
			}

			// it does not require any rate limit header, since this request never be rate limited.
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// send exactly 4 requests, and still expect 200

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})
	},
}

var RateLimitDisableRetryAfterHeaderTest = suite.ConformanceTest{
	ShortName:   "RateLimitDisableRetryAfterHeader",
	Description: "Omit Retry-After header on rate-limited 429 responses when disabled",
	Manifests:   []string{"testdata/ratelimit-disable-retry-after-header.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "ratelimit-disable-retry-after-header", Namespace: ns}
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-disable-retry-after-header-btp", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})

		requestHeaders := map[string]string{
			"x-user-id": "retry-after-global",
		}

		expectOkResp := http.ExpectedResponse{
			Request: http.Request{
				Path:    "/retry-after-global",
				Headers: requestHeaders,
			},
			Response: http.Response{
				StatusCodes:   []int{200},
				AbsentHeaders: []string{RetryAfterHeaderName},
			},
			Namespace: ns,
		}
		expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

		expectLimitResp := http.ExpectedResponse{
			Request: http.Request{
				Path:    "/retry-after-global",
				Headers: requestHeaders,
			},
			Response: http.Response{
				StatusCodes:   []int{429},
				AbsentHeaders: []string{RetryAfterHeaderName},
			},
			Namespace: ns,
		}
		expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")

		// should just send exactly 4 requests, and expect 429 without a Retry-After header on the last one

		// keep sending requests till get 200 first, that will cost one 200
		MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

		// fire the rest of the requests
		if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
			t.Errorf("failed to get expected response for the first three requests: %v", err)
		}
		if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
			t.Errorf("failed to get expected response for the last (fourth) request: %v", err)
		}
	},
}

var RateLimitBasedJwtClaims = suite.ConformanceTest{
	ShortName:   "RateLimitBasedJwtClaims",
	Description: "Limit based jwt claims",
	Manifests:   []string{"testdata/ratelimit-based-jwt-claims.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("ratelimit based on jwt claims", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			routeNN := types.NamespacedName{Name: "http-ratelimit-based-jwt-claims", Namespace: ns}
			gwNN := types.NamespacedName{Name: "ratelimit-based-jwt-claims", Namespace: ns}
			gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)

			BackendTrafficPolicyMustBeAccepted(t, suite.Client,
				types.NamespacedName{Name: "ratelimit-specific-user", Namespace: ns},
				suite.ControllerName, gwapiv1.ParentReference{
					Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
					Kind:      gatewayapi.KindPtr(resource.KindGateway),
					Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
					Name:      gwapiv1.ObjectName(gwNN.Name),
				})
			WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

			preCount, err := OverLimitCount(suite)
			require.NoError(t, err)

			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/foo",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/foo",
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}

			// Just to construct the request that carries a jwt token that can be limited
			ratelimitHeader := make(map[string]string)
			TokenHeader := make(map[string]string)
			jwtOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/foo",
					Headers: TokenHeader,
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Path: "/foo",
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			jwtOkResp.Request.Headers["Authorization"] = "Bearer " + "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwibmFtZSI6IkpvaG4gRG9lIiwiYWRtaW4iOnRydWUsImlhdCI6MTUxNjIzOTAyMn0.NHVaYe26MbtOYhSKkoKYdFVomg4i8ZJd8_-RU8VNbftc4TSMb4bXP3l3YlNWACwyXPGffz5aXHc6lty1Y2t4SWRqGteragsVdZufDn5BlnJl9pdR_kdVFUsra2rWKEofkZeIC4yWytE58sMIihvo9H1ScmmVwBcQP6XETqYd0aSHp1gOa9RdUPDvoXQ5oqygTqVtxaDr6wUFKrKItgBMzWIdNZ6y7O9E0DhEPTbE9rfBo6KTFsHAZnMg4k68CDp2woYIaXbmYTWcvbzIuHO7_37GT79XdIwkm95QJ7hYC9RiwrV7mesbY4PAahERJawntho0my942XheVLmGwLMBkQ"
			jwtOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"

			// Just to construct the request that carries a jwt token that can not be limited
			difTokenHeader := make(map[string]string)
			difJwtOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/foo",
					Headers: difTokenHeader,
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			difJwtOkResp.Request.Headers["Authorization"] = "Bearer " + "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIiwibmFtZSI6IlRvbSIsImFkbWluIjp0cnVlLCJpYXQiOjE1MTYyMzkwMjJ9.kyzDDSo7XpweSPU1lxoI9IHzhTBrRNlnmcW9lmCbloZELShg-8isBx4AFoM4unXZTHpS_Y24y0gmd4nDQxgUE-CgjVSnGCb0Xhy3WO1gm9iChoKDyyQ3kHp98EmKxTyxKG2X9GyKcDFNBDjH12OBD7TcJUaBEvLf6Jw1SG2A7FakUPWeK04DQ916-ROylzI6qKyaZ0OpfYIbijvyAQxlQRxxs2XHlAkLdJhfVcUqJBwsFTbwHYARC-WNgd2_etAk1GWdwwZ_NoTmRzZAMryrYJpHY9KPlbnZ93Ye3o9h2viBQ_XRb7JBkWnAGYO4_KswpJWE_7ROUVj8iOJo2jfY6w"

			difJwtReq := http.MakeRequest(t, &difJwtOkResp, gwAddr, "HTTP", "http")

			// make sure the gateway is available
			OkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/bar",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			// keep sending requests till get 200 first to make sure the gateway is available
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &OkResp)

			// should just send exactly 4 requests, and expect 429

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &jwtOkResp)

			// fire the rest of requests
			jwtReq := http.MakeRequest(t, &jwtOkResp, gwAddr, "HTTP", "http")
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, jwtReq, jwtOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response at third request: %v", err)
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, jwtReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response at the fourth request: %v", err)
			}

			// Carrying different jwt claims will not be limited
			if err := GotExactExpectedResponseExceptErrors(t, 4, suite.RoundTripper, difJwtReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the request with a different jwt: %v", err)
			}

			// make sure the request with no token is rejected
			noTokenResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/foo",
				},
				Response: http.Response{
					StatusCodes: []int{401},
				},
				Namespace: ns,
			}
			noTokenReq := http.MakeRequest(t, &noTokenResp, gwAddr, "HTTP", "http")
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, noTokenReq, noTokenResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response: %v", err)
			}

			// There're multiple ratelimit replicas in gateway namespace mode.

			err = wait.PollUntilContextTimeout(t.Context(), time.Second, 1*time.Minute, true, func(_ context.Context) (bool, error) {
				curCount, err := OverLimitCount(suite)
				if err != nil {
					return false, err
				}
				if curCount <= preCount {
					tlog.Logf(t, "current over limit count %d is not greater than previous count %d, retrying...", curCount, preCount)
					return false, nil
				}
				return curCount > preCount, nil
			})
			require.NoError(t, err)
		})
	},
}

var RateLimitMultipleListenersTest = suite.ConformanceTest{
	ShortName:   "RateLimitMultipleListeners",
	Description: "Limit requests on multiple listeners",
	Manifests:   []string{"testdata/ratelimit-multiple-listeners.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "multiple-listeners", Namespace: ns}
		gwNN := types.NamespacedName{Name: "eg-multiple-listeners", Namespace: ns}
		gwHost := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-all-ips", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		// The route has no sectionName, so it (and the policy targeting it) attaches to both
		// listeners on this Gateway.
		WaitForRateLimitDomainsToBeLoaded(t, suite,
			RateLimitListenerDomain(gwNN, "http-80"),
			RateLimitListenerDomain(gwNN, "http-8080"))

		for _, port := range []string{"80", "8080"} {
			t.Run(port, func(t *testing.T) {
				gwAddr := net.JoinHostPort(gwHost, port)

				ratelimitHeader := make(map[string]string)
				expectOkResp := http.ExpectedResponse{
					Request: http.Request{
						Path: "/multiple-listeners",
					},
					Response: http.Response{
						StatusCodes: []int{200},
						Headers:     ratelimitHeader,
					},
					Namespace: ns,
				}
				expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"
				expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

				expectLimitResp := http.ExpectedResponse{
					Request: http.Request{
						Path: "/multiple-listeners",
					},
					Response: http.Response{
						StatusCodes: []int{429},
					},
					Namespace: ns,
				}
				expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")

				// should just send exactly 4 requests, and expect 429

				// keep sending requests till get 200 first, that will cost one 200
				MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

				// fire the rest of requests
				if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
					tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
				}
				if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
					tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
				}
			})
		}
	},
}

var RateLimitHeadersAndCIDRMatchTest = suite.ConformanceTest{
	ShortName:   "RateLimitHeadersAndCIDRMatch",
	Description: "Limit requests on rule that has both headers and cidr matches",
	Manifests:   []string{"testdata/ratelimit-headers-and-cidr-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "header-and-cidr-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-headers-and-cidr-match", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-headers-and-cidr", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("all matched both headers and cidr can got limited", func(t *testing.T) {
			if IPFamily == "ipv6" {
				t.Skip("Skipping test as IP_FAMILY is IPv6")
			}

			requestHeaders := map[string]string{
				"x-user-id":  "one",
				"x-user-org": "acme",
			}

			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}
			expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr, "HTTP", "http")

			// should just send exactly 4 requests, and expect 429

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}
		})

		t.Run("only partly matched headers cannot got limited", func(t *testing.T) {
			requestHeaders := map[string]string{
				"x-user-id": "one",
			}

			// it does not require any rate limit header, since this request never be rate limited.
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/get",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// send exactly 4 requests, and still expect 200

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})

		t.Run("only matched cidr cannot got limited", func(t *testing.T) {
			// it does not require any rate limit header, since this request never be rate limited.
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/get",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// send exactly 4 requests, and still expect 200

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})
	},
}

var UsageRateLimitTest = suite.ConformanceTest{
	ShortName:   "UsageRateLimit",
	Description: "Perform usage-based rate limit based on response content",
	Manifests:   []string{"testdata/ext-proc-service.yaml", "testdata/ratelimit-usage-ratelimit.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "usage-rate-limit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-usage-ratelimit", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "usage-rate-limit", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})

		// The policy's Accepted status above only confirms EG finished translating it, not that
		// the (separately-updated) ratelimit service has received and applied its descriptor
		// config yet. Wait for that explicitly before sending any test traffic, rather than
		// discovering it as a flaky first request.
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		// Waiting for the extproc service to be ready.
		ancestorRef := gwapiv1.ParentReference{
			Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
			Kind:      gatewayapi.KindPtr(resource.KindGateway),
			Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
			Name:      gwapiv1.ObjectName(gwNN.Name),
		}
		EnvoyExtensionPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "usage-rate-limit", Namespace: ns}, suite.ControllerName, ancestorRef)
		podReady := corev1.PodCondition{Type: corev1.PodReady, Status: corev1.ConditionTrue}
		// Wait for the grpc ext auth service pod to be ready
		WaitForPods(t, suite.Client, ns, map[string]string{"app": "grpc-ext-proc"}, corev1.PodRunning, &podReady)

		requestHeaders := map[string]string{"x-user-id": "one"}

		ratelimitHeader := make(map[string]string)
		expectOkResp := http.ExpectedResponse{
			Request: http.Request{
				Path:    "/get",
				Headers: requestHeaders,
			},
			Response:  http.Response{StatusCodes: []int{200}, Headers: ratelimitHeader},
			Namespace: ns,
		}
		expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "21, 21;w=3600"
		expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

		expectLimitResp := http.ExpectedResponse{
			Request: http.Request{
				Path:    "/get",
				Headers: requestHeaders,
			},
			Response: http.Response{
				StatusCodes: []int{429},
			},
			Namespace: ns,
		}
		// Keep sending requests till get 200 first, that will cost 10 usage.
		MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

		// The next two request will be fine as the limit is set to 21.
		if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
			tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
			t.FailNow()
		}
		// At this point, the budget must be zero (21 -> 11 -> 1 -> 0). The per-response cost
		// (from ext-proc metadata) is charged asynchronously via ApplyOnStreamDone, i.e. after
		// the response has already been sent to the client, so the counter update from one of
		// the previous requests may not have landed yet by the time we fire the next one. Retry
		// (an extra 200 here would just push the budget further negative) instead of asserting
		// the 429 on the very first attempt.
		MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectLimitResp)
	},
}

var RateLimitGlobalSharedCidrMatchTest = suite.ConformanceTest{
	ShortName:   "RateLimitGlobalSharedCidrMatch",
	Description: "Limit all requests that match CIDR across multiple routes with a shared rate limit",
	Manifests:   []string{"testdata/ratelimit-global-shared-cidr-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("block all ips with shared rate limit across routes with different paths", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			route1NN := types.NamespacedName{Name: "cidr-ratelimit-1", Namespace: ns}
			route2NN := types.NamespacedName{Name: "cidr-ratelimit-2", Namespace: ns}
			gwNN := types.NamespacedName{Name: "ratelimit-global-shared-cidr-match", Namespace: ns}

			// Get gateway address for the first route
			gwAddr1 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route1NN)

			// Get gateway address for the second route
			gwAddr2 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route2NN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)

			BackendTrafficPolicyMustBeAccepted(t, suite.Client,
				types.NamespacedName{Name: "ratelimit-all-ips", Namespace: ns},
				suite.ControllerName, gwapiv1.ParentReference{
					Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
					Kind:      gatewayapi.KindPtr(resource.KindGateway),
					Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
					Name:      gwapiv1.ObjectName(gwNN.Name),
				})
			// This policy's rule is shared, so the two target routes collapse onto one domain
			// keyed by the policy itself, rather than by listener.
			WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitSharedDomain(types.NamespacedName{Name: "ratelimit-all-ips", Namespace: ns}))

			ratelimitHeader := make(map[string]string)
			expectOkRespFoo := http.ExpectedResponse{
				Request: http.Request{
					Path: "/foo", // First route path
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkRespFoo.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"

			expectOkRespBar := http.ExpectedResponse{
				Request: http.Request{
					Path: "/bar", // Second route path
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkRespBar.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/bar", // Path for testing the limit on the second route
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}
			// Ensure the first route is available
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &expectOkRespFoo)

			// Send 1 more request to the first route with /foo path (total: 2 requests)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &expectOkRespFoo)

			// Send a request to the second route with /bar path (total: 3 requests)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &expectOkRespBar)

			// At this point, 3 requests have been sent in total (2 to /foo, 1 to /bar)
			// Since the rate limit is shared and set to 3, the next request should be rate limited
			// even though it's going to a different path
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr2, &expectLimitResp)
		})
	},
}

var RateLimitGlobalSharedGatewayHeaderMatch = suite.ConformanceTest{
	ShortName:   "RateLimitGlobalSharedGatewayHeaderMatch",
	Description: "Limit all requests with matching headers across multiple routes with a shared rate limit",
	Manifests:   []string{"testdata/ratelimit-global-shared-gateway-header-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("rate limit requests with shared header limit across routes with different paths", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			route1NN := types.NamespacedName{Name: "header-ratelimit-1", Namespace: ns}
			route2NN := types.NamespacedName{Name: "header-ratelimit-2", Namespace: ns}
			gwNN := types.NamespacedName{Name: "ratelimit-global-shared-gateway-header-match", Namespace: ns}

			// Get gateway address for the first route
			gwAddr1 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route1NN)

			// Get gateway address for the second route
			gwAddr2 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route2NN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)

			BackendTrafficPolicyMustBeAccepted(t, suite.Client,
				types.NamespacedName{Name: "ratelimit-header-match-gateway", Namespace: ns},
				suite.ControllerName, gwapiv1.ParentReference{
					Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
					Kind:      gatewayapi.KindPtr(resource.KindGateway),
					Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
					Name:      gwapiv1.ObjectName(gwNN.Name),
				})
			// This policy's rule is shared, so both target routes collapse onto one domain keyed
			// by the policy itself, rather than by listener.
			WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitSharedDomain(types.NamespacedName{Name: "ratelimit-header-match-gateway", Namespace: ns}))

			// Define headers that will trigger the rate limit
			requestHeaders := map[string]string{
				"x-user-id": "one",
			}

			ratelimitHeader := make(map[string]string)
			expectOkResp1 := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/foo", // First route path
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp1.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"

			expectOkResp2 := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/bar", // Second route path
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp2.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/bar", // Path for testing the limit on the second route
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}

			// Create requests for the first route (path: /foo)
			expectOkReq1 := http.MakeRequest(t, &expectOkResp1, gwAddr1, "HTTP", "http")

			// Create requests for the second route (path: /bar)
			expectOkReq2 := http.MakeRequest(t, &expectOkResp2, gwAddr2, "HTTP", "http")
			expectLimitReq2 := http.MakeRequest(t, &expectLimitResp, gwAddr2, "HTTP", "http")

			// Ensure the first route is available
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &expectOkResp1)

			// Send 1 more request to the first route with /foo path (total: 2 requests)
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectOkReq1, expectOkResp1); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the request to first route (/foo): %v", err)
			}

			// Send a request to the second route with /bar path (total: 3 requests)
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectOkReq2, expectOkResp2); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the request to second route (/bar): %v", err)
			}

			// At this point, 3 requests have been sent in total (2 to /foo, 1 to /bar)
			// Since the rate limit is shared and set to 3, the next request should be rate limited
			// even though it's going to a different path
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq2, expectLimitResp); err != nil {
				tlog.Fatalf(t, "failed to get expected rate limit response for the second request to /bar: %v", err)
			}

			// Make sure that metric worked as expected.
			if err := wait.PollUntilContextTimeout(context.TODO(), 3*time.Second, time.Minute, true, func(_ context.Context) (done bool, err error) {
				v, err := prometheus.QueryPrometheus(suite.Client, `ratelimit_service_rate_limit_over_limit{key2="header_x-user-id_one"}`)
				if err != nil {
					tlog.Logf(t, "failed to query prometheus: %v", err)
					return false, err
				}
				if v != nil {
					tlog.Logf(t, "got expected value: %v", v)
					return true, nil
				}
				return false, nil
			}); err != nil {
				tlog.Fatalf(t, "failed to get expected metric for rate limit: %v", err)
			}
		})
	},
}

var RateLimitGlobalMerge = suite.ConformanceTest{
	ShortName:   "RateLimitGlobalMerge",
	Description: "Limit requests with matching headers across multiple routes, verifying both shared and unshared rate limit behaviors",
	Manifests:   []string{"testdata/ratelimit-global-shared-and-unshared-header-match.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		route1NN := types.NamespacedName{Name: "header-ratelimit-1", Namespace: ns}
		route2NN := types.NamespacedName{Name: "header-ratelimit-2", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-global-merge", Namespace: ns}

		gwAddr1 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route1NN)
		gwAddr2 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route2NN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-headers-route-policy", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		// Two policies contribute here: ratelimit-headers-route-policy (route-targeted) has one
		// shared rule (its own domain) and one non-shared rule (the listener domain);
		// ratelimit-headers-gateway-policy (gateway-targeted) merges in two more shared rules
		// (its own domain) and one non-shared rule (the same listener domain). Wait for all three
		// resulting domains before any subtest sends traffic.
		//
		// Both policies' non-shared rules land on the same listener domain
		// (this Gateway's own "http-8080"), so pin that wait to one of this test's own
		// httproutes to disambiguate which of the two policies' config has loaded.
		WaitForRateLimitDomainsToBeLoaded(t, suite,
			RateLimitSharedDomain(types.NamespacedName{Name: "ratelimit-headers-route-policy", Namespace: ns}),
			RateLimitListenerDomain(gwNN, "http-8080")+"httproute/gateway-conformance-infra/header-ratelimit-1",
			RateLimitSharedDomain(types.NamespacedName{Name: "ratelimit-headers-gateway-policy", Namespace: ns}),
		)

		t.Run("shared_route_policy_x-user-id=one", func(t *testing.T) {
			headers := map[string]string{"x-user-id": "one"}

			expectOk1 := http.ExpectedResponse{Request: http.Request{Path: "/bar", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			expectOk2 := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			expectLimit := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{429}}, Namespace: ns}

			require.Eventually(t, func() bool {
				_, cRes, err := suite.RoundTripper.CaptureRoundTrip(http.MakeRequest(t, &expectOk1, gwAddr2, "HTTP", "http"))
				if err != nil {
					return false
				}
				vals := cRes.Headers["X-Ratelimit-Limit"]
				return len(vals) > 0 && vals[0] == "3, 3;w=3600"
			}, suite.TimeoutConfig.MaxTimeToConsistency, suite.TimeoutConfig.RequestTimeout, "rate limit header not yet present")

			for _, expect := range []http.ExpectedResponse{expectOk1, expectOk2} {
				if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &expect, gwAddr2, "HTTP", "http"), expect); err != nil {
					tlog.Fatalf(t, "expected 200 response: %v", err)
				}
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &expectLimit, gwAddr1, "HTTP", "http"), expectLimit); err != nil {
				tlog.Fatalf(t, "expected 429 response: %v", err)
			}
		})

		t.Run("unshared_route_policy_x-user-id=two", func(t *testing.T) {
			headers := map[string]string{"x-user-id": "two"}

			okFoo := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			limitFoo := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{429}}, Namespace: ns}
			okBar := http.ExpectedResponse{Request: http.Request{Path: "/bar", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			limitBar := http.ExpectedResponse{Request: http.Request{Path: "/bar", Headers: headers}, Response: http.Response{StatusCodes: []int{429}}, Namespace: ns}

			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &okFoo)

			for i := range 2 {
				if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &okFoo, gwAddr1, "HTTP", "http"), okFoo); err != nil {
					tlog.Fatalf(t, "foo request #%d failed: %v", i+1, err)
				}
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &limitFoo, gwAddr1, "HTTP", "http"), limitFoo); err != nil {
				tlog.Fatalf(t, "expected 429 on 4th foo: %v", err)
			}

			for i := 0; i < 3; i++ {
				if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &okBar, gwAddr2, "HTTP", "http"), okBar); err != nil {
					tlog.Fatalf(t, "bar request #%d failed: %v", i+1, err)
				}
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &limitBar, gwAddr2, "HTTP", "http"), limitBar); err != nil {
				tlog.Fatalf(t, "expected 429 on 4th bar: %v", err)
			}
		})

		t.Run("shared_gateway_policy_x-user-id=three", func(t *testing.T) {
			headers := map[string]string{"x-user-id": "three"}

			ok1 := http.ExpectedResponse{Request: http.Request{Path: "/bar", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			ok2 := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			limit := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{429}}, Namespace: ns}

			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr2, &ok1)

			for _, expect := range []http.ExpectedResponse{ok1, ok2} {
				if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &expect, gwAddr2, "HTTP", "http"), expect); err != nil {
					tlog.Fatalf(t, "expected 200 response: %v", err)
				}
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &limit, gwAddr1, "HTTP", "http"), limit); err != nil {
				tlog.Fatalf(t, "expected 429 response: %v", err)
			}
		})

		t.Run("unshared_gateway_policy__x-user-id=four", func(t *testing.T) {
			headers := map[string]string{"x-user-id": "four"}

			okFoo := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			limitFoo := http.ExpectedResponse{Request: http.Request{Path: "/foo", Headers: headers}, Response: http.Response{StatusCodes: []int{429}}, Namespace: ns}
			okBar := http.ExpectedResponse{Request: http.Request{Path: "/bar", Headers: headers}, Response: http.Response{StatusCodes: []int{200}}, Namespace: ns}
			limitBar := http.ExpectedResponse{Request: http.Request{Path: "/bar", Headers: headers}, Response: http.Response{StatusCodes: []int{429}}, Namespace: ns}

			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &okFoo)

			for i := range 2 {
				if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &okFoo, gwAddr1, "HTTP", "http"), okFoo); err != nil {
					tlog.Fatalf(t, "foo request #%d failed: %v", i+1, err)
				}
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &limitFoo, gwAddr1, "HTTP", "http"), limitFoo); err != nil {
				tlog.Fatalf(t, "expected 429 on 4th foo: %v", err)
			}

			for i := range 3 {
				if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &okBar, gwAddr2, "HTTP", "http"), okBar); err != nil {
					tlog.Fatalf(t, "bar request #%d failed: %v", i+1, err)
				}
			}
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, http.MakeRequest(t, &limitBar, gwAddr2, "HTTP", "http"), limitBar); err != nil {
				tlog.Fatalf(t, "expected 429 on 4th bar: %v", err)
			}
		})

		t.Run("shared_no_client_selectors", func(t *testing.T) {
			// This test verifies that the gateway-level rate limit rule without clientSelectors
			// applies to all requests that don't match more specific rules.
			// The limit is set to 100 requests per hour (shared across all routes).
			// We verify that requests without any headers are subject to this limit.

			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/bar",
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "100, 100;w=3600"
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr1, "HTTP", "http")

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/bar",
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}
			expectLimitReq := http.MakeRequest(t, &expectLimitResp, gwAddr1, "HTTP", "http")

			// Wait for the rate limit configuration to be ready
			// This ensures the gateway is properly configured before we start counting requests
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &expectOkResp)

			// Probe current remaining count (retry on network errors)
			// Since other tests sharing the same gateway may have consumed some tokens,
			// we need to check the remaining tokens dynamically instead of assuming a fresh bucket.
			var remainingHeaders []string
			require.Eventually(t, func() bool {
				cReq, cRes, err := suite.RoundTripper.CaptureRoundTrip(expectOkReq)
				if err != nil {
					tlog.Logf(t, "failed to capture round trip due to network error: %v, retrying...", err)
					return false // retry on network errors
				}
				if http.CompareRoundTrip(t, &expectOkReq, cReq, cRes, expectOkResp) != nil {
					tlog.Logf(t, "response does not match expected: %v, retrying...", http.CompareRoundTrip(t, &expectOkReq, cReq, cRes, expectOkResp))
					return false // retry if response does not match expected
				}
				remainingHeaders = cRes.Headers["X-Ratelimit-Remaining"]
				if len(remainingHeaders) == 0 {
					tlog.Logf(t, "X-Ratelimit-Remaining header not found, retrying...")
					return false // retry if XDS config is not yet propagated
				}
				return true
			}, suite.TimeoutConfig.MaxTimeToConsistency, suite.TimeoutConfig.RequestTimeout, "probe remaining tokens")

			require.NotEmpty(t, remainingHeaders)
			remaining, err := strconv.Atoi(remainingHeaders[0])
			require.NoError(t, err)

			// Consume the remaining tokens
			if remaining > 0 {
				if err := GotExactExpectedResponseExceptErrors(t, remaining, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
					tlog.Fatalf(t, "failed to exhaust remaining %d requests: %v", remaining, err)
				}
			}

			// The next request should be rate limited
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, expectLimitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "expected 429 after exhaustion: %v", err)
			}
		})
	},
}

var RateLimitGlobalShadowModeTest = suite.ConformanceTest{
	ShortName:   "RateLimitGlobalShadowModeTest",
	Description: "Limit requests with shadow mode enabled, verifying that requests are not actually limited",
	Manifests:   []string{"testdata/ratelimit-global-shadow-mode.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		shadowRouteNN := types.NamespacedName{Name: "shadow-mode-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-global-shadow-mode", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), shadowRouteNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "shadow-mode-ratelimit", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("matched with shadow mode can't got limited", func(t *testing.T) {
			ratelimitHeader := make(map[string]string)

			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path:   "/shadow",
					Method: "GET",
				},
				Response: http.Response{
					StatusCode: 200,
					Headers:    ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// In shadow mode, requests are never blocked even when exceeding the rate limit.
			// The rate limit is set to 3 requests per window, but we send 5 total requests.
			// Shadow mode ensures all requests return 200 (never 429)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the next 2 requests (total: 3 requests, reaching the limit)
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the first three requests: %v", err)
			}

			// send 2 more requests that exceed the limit, but still expect 200 (not 429) due to shadow mode
			if err := GotExactExpectedResponseExceptErrors(t, 2, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected response for requests exceeding the limit: %v", err)
			}
		})
	},
}

var RateLimitQueryParametersTest = suite.ConformanceTest{
	ShortName:   "RateLimitQueryParameters",
	Description: "Limit all requests that match query parameters",
	Manifests:   []string{"testdata/ratelimit-query-parameters.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "query-parameters-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "ratelimit-query-parameters", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "ratelimit-query-parameters", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})
		WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitListenerDomain(gwNN, "http"))

		t.Run("all matched query parameters can got limited", func(t *testing.T) {
			ratelimitHeader := make(map[string]string)
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/get?user=alice",
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			expectOkResp.Response.Headers["X-Ratelimit-Limit"] = "3, 3;w=3600"
			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)
			// keep sending requests till get 429.
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request: http.Request{
					Path: "/get?user=alice",
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			})
			// make sure that metric worked as expected.
			if err := wait.PollUntilContextTimeout(context.TODO(), 3*time.Second, time.Minute, true, func(_ context.Context) (done bool, err error) {
				v, err := prometheus.QueryPrometheus(suite.Client, `ratelimit_service_rate_limit_over_limit{key2="user"}`)
				if err != nil {
					tlog.Logf(t, "failed to query prometheus: %v", err)
					return false, err
				}
				if v != nil {
					tlog.Logf(t, "got expected value: %v", v)
					return true, nil
				}
				return false, nil
			}); err != nil {
				tlog.Fatalf(t, "failed to get expected response for the last (fourth) request: %v", err)
			}
		})

		t.Run("different query parameter values should not be limited", func(t *testing.T) {
			expectOkResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/get?name=bob",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			expectOkReq := http.MakeRequest(t, &expectOkResp, gwAddr, "HTTP", "http")

			// keep sending requests till get 200 first, that will cost one 200
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &expectOkResp)

			// fire the rest of the requests
			if err := GotExactExpectedResponseExceptErrors(t, 3, suite.RoundTripper, expectOkReq, expectOkResp); err != nil {
				tlog.Fatalf(t, "failed to get expected responses for the request: %v", err)
			}
		})
	},
}

var RateLimitGlobalSharedWithCost = suite.ConformanceTest{
	ShortName:   "RateLimitGlobalSharedWithCost",
	Description: "Shared global rate limit with a fixed request cost applies the cost multiplier across multiple routes",
	Manifests:   []string{"testdata/ratelimit-global-shared-gateway-cost.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		t.Run("shared rate limit with cost=2 across routes", func(t *testing.T) {
			ns := "gateway-conformance-infra"
			route1NN := types.NamespacedName{Name: "cost-ratelimit-1", Namespace: ns}
			route2NN := types.NamespacedName{Name: "cost-ratelimit-2", Namespace: ns}
			gwNN := types.NamespacedName{Name: "eg-shared-cost-ratelimit", Namespace: ns}

			gwAddr1 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route1NN)
			gwAddr2 := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), route2NN)
			WaitForGatewayPodsReady(t, suite.Client, gwNN)

			BackendTrafficPolicyMustBeAccepted(t, suite.Client,
				types.NamespacedName{Name: "ratelimit-shared-gateway-cost", Namespace: ns},
				suite.ControllerName, gwapiv1.ParentReference{
					Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
					Kind:      gatewayapi.KindPtr(resource.KindGateway),
					Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
					Name:      gwapiv1.ObjectName(gwNN.Name),
				})
			// This policy's rule is shared, so both target routes collapse onto one domain keyed
			// by the policy itself, rather than by listener.
			WaitForRateLimitDomainToBeLoaded(t, suite, RateLimitSharedDomain(types.NamespacedName{Name: "ratelimit-shared-gateway-cost", Namespace: ns}))

			requestHeaders := map[string]string{"x-user-id": "cost-test"}

			ratelimitHeader := make(map[string]string)
			expectOkResp1 := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/foo",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
					Headers:     ratelimitHeader,
				},
				Namespace: ns,
			}
			// limit=4, cost=2, so X-Ratelimit-Limit reflects the bucket size of 4
			expectOkResp1.Response.Headers["X-Ratelimit-Limit"] = "4, 4;w=3600"

			expectOkResp2 := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/bar",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			expectLimitResp := http.ExpectedResponse{
				Request: http.Request{
					Path:    "/bar",
					Headers: requestHeaders,
				},
				Response: http.Response{
					StatusCodes: []int{429},
				},
				Namespace: ns,
			}

			req2 := http.MakeRequest(t, &expectOkResp2, gwAddr2, "HTTP", "http")
			limitReq := http.MakeRequest(t, &expectLimitResp, gwAddr2, "HTTP", "http")

			// Wait for the rate limit config to be ready and consume the first token (costs 2 of 4)
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &expectOkResp1)

			// Second request to /bar (costs 2 more, total 4 consumed — bucket exhausted)
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, req2, expectOkResp2); err != nil {
				tlog.Fatalf(t, "failed to get expected response for second request to /bar: %v", err)
			}

			// Third request must be rate limited: shared bucket is exhausted across both routes
			if err := GotExactExpectedResponseExceptErrors(t, 1, suite.RoundTripper, limitReq, expectLimitResp); err != nil {
				tlog.Fatalf(t, "expected 429 after cost exhausted shared bucket across routes: %v", err)
			}

			// Requests without the matching header are not affected
			expectNoMatchResp := http.ExpectedResponse{
				Request: http.Request{
					Path: "/foo",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr1, &expectNoMatchResp)
		})
	},
}

// MakeRequestAndExpectEventuallyConsistentResponseExceptErrors is like the gateway-api
// MakeRequestAndExpectEventuallyConsistentResponse but retries on network errors (e.g. from
// CaptureRoundTrip). Use it when the gateway or route may not be ready yet so transient
// failures should not fail the test.
//
// We use a 1s poll interval (not RequestTimeout) so we get many attempts within
// MaxTimeToConsistency, matching gateway-api's AwaitConvergence which only delays 1s on failure.
func MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t *testing.T, r roundtripper.RoundTripper, timeout *config.TimeoutConfig, gwAddr string, expectedResponse *http.ExpectedResponse) {
	req := http.MakeRequest(t, expectedResponse, gwAddr, "HTTP", "http")
	require.Eventually(t, func() bool {
		cReq, cRes, err := r.CaptureRoundTrip(req)
		if err != nil {
			tlog.Logf(t, "failed to capture round trip due to network error: %v, retrying...", err)
			return false // retry on network/transport error
		}
		return http.CompareRoundTrip(t, &req, cReq, cRes, *expectedResponse) == nil
	}, timeout.MaxTimeToConsistency, time.Second)
}

// GotExactExpectedResponseExceptErrors requires exactly n round trips that match the expected response.
// It only counts responses that match; network errors are retried so that transient
// failures do not cause the count to fall short. The test runner's timeout bounds the loop.
//
//nolint:gocritic
func GotExactExpectedResponseExceptErrors(t *testing.T, n int, r roundtripper.RoundTripper, req roundtripper.Request, resp http.ExpectedResponse) error {
	var successCount int
	for successCount < n {
		cReq, cRes, err := r.CaptureRoundTrip(req)
		if err != nil {
			// Network or transport error; don't count, retry
			tlog.Logf(t, "failed to capture round trip due to network error: %v, not counting the round trip", err)
			continue
		}
		if err = http.CompareRoundTrip(t, &req, cReq, cRes, resp); err != nil {
			return err
		}
		successCount++
	}
	return nil
}
