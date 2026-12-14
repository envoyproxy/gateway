// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	tlog "sigs.k8s.io/gateway-api/conformance/utils/tlog"

	"github.com/envoyproxy/gateway/test/utils/prometheus"
)

func init() {
	ConformanceTests = append(ConformanceTests, DynamicResolverTargetProtectionTest)
}

// dfpCacheMetric is the Prometheus metric Envoy increments when the resolved-address filter
// drops a DNS result. Envoy encodes the cache name into the metric name rather than a label.
// A non-zero value confirms the filter is active — not just that Envoy returned a 503 for
// some other reason.
const dfpCacheMetric = `envoy_dns_cache_envoy_gateway_dfp_cache_v4_preferred_30000ms_default_dns_address_filter_out`

// DynamicResolverTargetProtectionTest verifies that DynamicResolver backends block requests
// resolving to loopback or cloud IMDS addresses via the DynamicResolverProtection runtime flag.
var DynamicResolverTargetProtectionTest = suite.ConformanceTest{
	ShortName:   "DynamicResolverTargetProtection",
	Description: "DynamicResolver backends block requests resolving to loopback or IMDS addresses",
	Manifests: []string{
		"testdata/httproute-with-dynamic-resolver-backend.yaml",
	},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ConformanceInfraNamespace}
		routeNN := types.NamespacedName{Name: "httproute-with-dynamic-resolver-backend", Namespace: ConformanceInfraNamespace}
		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
		BackendMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "backend-dynamic-resolver", Namespace: ConformanceInfraNamespace})

		// Literal loopback addresses in the Host header are blocked by the RBAC filter (403).
		t.Run("literal sensitive destinations blocked by RBAC", func(t *testing.T) {
			for _, tc := range []struct {
				desc string
				host string
			}{
				{"loopback 127.0.0.1", "127.0.0.1"},
				{"loopback localhost", "localhost"},
			} {
				t.Run(tc.desc, func(t *testing.T) {
					http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
						Request: http.Request{
							Host: tc.host,
							Path: "/",
						},
						Response: http.Response{
							StatusCodes: []int{403},
						},
						Namespace: ConformanceInfraNamespace,
					})
				})
			}
		})

		// Hostnames that resolve to a blocked IP via DNS are caught by the resolved-address filter (503).
		// nip.io encodes the target IP in the hostname, so the literal host looks innocuous but
		// the DNS answer lands in a blocked range.
		t.Run("DNS-resolved sensitive destinations blocked by resolved-address filter", func(t *testing.T) {
			for _, tc := range []struct {
				desc string
				host string
			}{
				{"loopback via nip.io 127.0.0.1", "127.0.0.1.nip.io"},
				{"loopback via nip.io 127.0.0.2", "127.0.0.2.nip.io"},
				{"IMDS 169.254.169.254", "169.254.169.254"},
				{"IMDS via nip.io 169.254.169.254", "169.254.169.254.nip.io"},
			} {
				t.Run(tc.desc, func(t *testing.T) {
					http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
						Request: http.Request{
							Host: tc.host,
							Path: "/",
						},
						Response: http.Response{
							StatusCodes: []int{503},
						},
						Namespace: ConformanceInfraNamespace,
					})
				})
			}

			// Confirm the 503s are caused by the resolved-address filter, not a generic upstream
			// failure, by checking that Envoy's dns_address_filter_out counter has incremented.
			if err := wait.PollUntilContextTimeout(context.TODO(), 3*time.Second, time.Minute, true, func(_ context.Context) (bool, error) {
				v, err := prometheus.QueryPrometheus(suite.Client, dfpCacheMetric)
				if err != nil {
					tlog.Logf(t, "failed to query prometheus: %v", err)
					return false, nil
				}
				if v == nil {
					return false, nil
				}
				switch val := v.(type) {
				case model.Vector:
					if len(val) > 0 && val[0].Value > 0 {
						tlog.Logf(t, "dns_address_filter_out: %v", val[0].Value)
						return true, nil
					}
				case *model.Scalar:
					if val.Value > 0 {
						tlog.Logf(t, "dns_address_filter_out: %v", val.Value)
						return true, nil
					}
				}
				return false, nil
			}); err != nil {
				t.Errorf("dns_address_filter_out counter did not increment: %v", err)
			}
		})

		// Same protections apply when the destination is supplied via a host-rewrite header.
		t.Run("host-rewrite header sensitive destinations blocked", func(t *testing.T) {
			routeHRNN := types.NamespacedName{Name: "httproute-with-dynamic-resolver-backend-host-rewrite-default-dns-cache", Namespace: ConformanceInfraNamespace}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeHRNN)

			// Without the filter, 127.0.0.1.nip.io resolves to 127.0.0.1 and Envoy would forward
			// to the admin API at :19000, returning 200. A 503 here proves the filter dropped the
			// resolved address before the connection was attempted.
			for _, tc := range []struct {
				desc   string
				header string
				code   int
			}{
				{"loopback 127.0.0.1 via rewrite header", "127.0.0.1", 403},
				{"nip.io admin API access blocked", "127.0.0.1.nip.io:19000", 503},
				{"nip.io 127.0.0.1 via rewrite header", "127.0.0.1.nip.io", 503},
				{"nip.io IMDS via rewrite header", "169.254.169.254.nip.io", 503},
			} {
				t.Run(tc.desc, func(t *testing.T) {
					http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
						Request: http.Request{
							Host: "non-existent-host",
							Path: "/host-rewrite-default-dns-cache",
							Headers: map[string]string{
								"x-dynamic-host-header-1": tc.header,
							},
						},
						Response: http.Response{
							StatusCodes: []int{tc.code},
						},
						Namespace: ConformanceInfraNamespace,
					})
				})
			}
		})
	},
}
