// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/roundtripper"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/pkg/features"
)

func init() {
	ConformanceTests = append(ConformanceTests,
		DynamicResolverBackendTest,
		DynamicResolverBackendWithTLSTest,
		DynamicResolverBackendWithClusterTrustBundleTest)
}

var DynamicResolverBackendTest = suite.ConformanceTest{
	ShortName:   "DynamicResolverBackend",
	Description: "Routes with a backend ref to a dynamic resolver backend",
	Manifests: []string{
		"testdata/httproute-with-dynamic-resolver-backend.yaml",
	},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ConformanceInfraNamespace}
		routeNN := types.NamespacedName{Name: "httproute-with-dynamic-resolver-backend", Namespace: ConformanceInfraNamespace}
		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
		BackendMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "backend-dynamic-resolver", Namespace: ConformanceInfraNamespace})

		t.Run("route to service foo", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "test-service-foo.gateway-conformance-infra.svc.cluster.local",
					Path: "/",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("route to service bar", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "test-service-bar.gateway-conformance-infra.svc.cluster.local",
					Path: "/",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("route to service with h2c app protocol", func(t *testing.T) {
			routeNN := types.NamespacedName{Name: "httproute-with-dynamic-resolver-backend-with-app-protocol", Namespace: ConformanceInfraNamespace}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
			BackendMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "backend-dynamic-resolver-with-app-protocol", Namespace: ConformanceInfraNamespace})

			// test-service-foo fronts the echo server's HTTP/1.1 port, so the h2c
			// request the Backend forces ends in an upstream protocol error.
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
				Request: http.Request{
					Host: "test-service-foo.gateway-conformance-infra.svc.cluster.local",
					Path: "/status",
				},
				Response: http.Response{
					StatusCodes: []int{502},
				},
			})

			// test-service-h2c fronts the echo server's h2c port, which rejects anything but HTTP/2.
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, http.ExpectedResponse{
				Request: http.Request{
					Host: "test-service-h2c.gateway-conformance-infra.svc.cluster.local",
					Path: "/status",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ConformanceInfraNamespace,
			})
		})
		t.Run("route to loopback address should be blocked", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "127.0.0.1",
					Path: "/",
				},
				Response: http.Response{
					StatusCodes: []int{403},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("host rewrite to header with default dns cache", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "non-existent-host",
					Path: "/host-rewrite-default-dns-cache",
					Headers: map[string]string{
						"x-dynamic-host-header-1": "test-service-foo.gateway-conformance-infra.svc.cluster.local",
					},
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Host: "test-service-foo.gateway-conformance-infra.svc.cluster.local",
						Path: "/host-rewrite-default-dns-cache",
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("host rewrite to header with custom dns cache", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "non-existent-host",
					Path: "/host-rewrite-custom-dns-cache",
					Headers: map[string]string{
						"x-dynamic-host-header-2": "test-service-bar.gateway-conformance-infra.svc.cluster.local",
					},
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Host: "test-service-bar.gateway-conformance-infra.svc.cluster.local",
						Path: "/host-rewrite-custom-dns-cache",
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("host rewrite to literal name", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "non-existent-host",
					Path: "/host-rewrite-literal-name",
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Host: "test-service-foo.gateway-conformance-infra.svc.cluster.local",
						Path: "/host-rewrite-literal-name",
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("host rewrite to loopback address at a specific port should be blocked", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "non-existent-host",
					Path: "/host-rewrite-default-dns-cache",
					Headers: map[string]string{
						"x-dynamic-host-header-1": "127.0.0.1:19002",
					},
				},
				Response: http.Response{
					StatusCodes: []int{403},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("host rewrite to loopback address at the default port should be blocked", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "non-existent-host",
					Path: "/host-rewrite-custom-dns-cache",
					Headers: map[string]string{
						"x-dynamic-host-header-2": "localhost",
					},
				},
				Response: http.Response{
					StatusCodes: []int{403},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("host rewrite to forbidden hosts should be blocked", func(t *testing.T) {
			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "non-existent-host",
					Path: "/host-rewrite-custom-dns-cache",
					Headers: map[string]string{
						"x-dynamic-host-header-2": "forbidden.com",
					},
				},
				Response: http.Response{
					StatusCodes: []int{403},
				},
				Namespace: ConformanceInfraNamespace,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		for _, target := range []struct {
			name   string
			path   string
			header string
		}{
			{name: "authority", path: "/"},
			{name: "default DNS cache rewrite", path: "/host-rewrite-default-dns-cache", header: "x-dynamic-host-header-1"},
			{name: "custom DNS cache rewrite", path: "/host-rewrite-custom-dns-cache", header: "x-dynamic-host-header-2"},
		} {
			t.Run(target.name, func(t *testing.T) {
				for _, host := range []string{
					"LOCALHOST",
					"localhost.",
					"localhost.:19000",
					"LoCaLhOsT.:19000",
					"probe.localhost",
					"probe.localhost.",
					"probe.localhost:19000",
					"probe.localhost.:19000",
					"nested.probe.LoCaLhOsT.:19000",
				} {
					t.Run(host, func(t *testing.T) {
						request := http.Request{Host: host, Path: target.path}
						if target.header != "" {
							request.Host = "non-existent-host"
							request.Headers = map[string]string{target.header: host}
						}
						expectedResponse := http.ExpectedResponse{
							Request:   request,
							Response:  http.Response{StatusCodes: []int{403}},
							Namespace: ConformanceInfraNamespace,
						}
						http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
					})
				}
			})
		}
		t.Run("host rewrite header sent twice with loopback value should be blocked", func(t *testing.T) {
			reqURL := url.URL{
				Scheme: "http",
				Host:   http.CalculateHost(t, gwAddr, "http"),
				Path:   "/host-rewrite-default-dns-cache",
			}
			req := roundtripper.Request{
				T:      t,
				URL:    reqURL,
				Host:   "non-existent-host",
				Method: "GET",
				Headers: map[string][]string{
					"x-dynamic-host-header-1": {"127.0.0.1:19000", "127.0.0.1:19000"},
				},
			}
			require.Eventually(t, func() bool {
				_, cRes, err := suite.RoundTripper.CaptureRoundTrip(req)
				if err != nil {
					return false
				}
				return cRes.StatusCode == 403
			}, suite.TimeoutConfig.MaxTimeToConsistency, time.Second)
		})
		t.Run("host rewrite header sent twice with localhost value should be blocked", func(t *testing.T) {
			reqURL := url.URL{
				Scheme: "http",
				Host:   http.CalculateHost(t, gwAddr, "http"),
				Path:   "/host-rewrite-default-dns-cache",
			}
			req := roundtripper.Request{
				T:      t,
				URL:    reqURL,
				Host:   "non-existent-host",
				Method: "GET",
				Headers: map[string][]string{
					"x-dynamic-host-header-1": {"localhost", "localhost"},
				},
			}
			require.Eventually(t, func() bool {
				_, cRes, err := suite.RoundTripper.CaptureRoundTrip(req)
				if err != nil {
					return false
				}
				return cRes.StatusCode == 403
			}, suite.TimeoutConfig.MaxTimeToConsistency, time.Second)
		})
	},
}

var DynamicResolverBackendWithTLSTest = suite.ConformanceTest{
	ShortName:   "DynamicResolverBackendWithTLS",
	Description: "Routes with a backend ref to a dynamic resolver backend",
	Manifests: []string{
		"testdata/httproute-with-dynamic-resolver-backend-with-tls.yaml",
		"testdata/httproute-with-dynamic-resolver-backend-with-tls-system-ca.yaml",
	},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		gwNN := types.NamespacedName{Name: "same-namespace", Namespace: ns}
		t.Run("TLS", func(t *testing.T) {
			routeNN := types.NamespacedName{Name: "httproute-with-dynamic-resolver-backend-tls", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
			BackendMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "backend-dynamic-resolver-tls", Namespace: ns})

			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "backend-dynamic-resolver-tls.gateway-conformance-infra.svc.cluster.local:443",
					Path: "/with-tls",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
		t.Run("SystemCA", func(t *testing.T) {
			routeNN := types.NamespacedName{Name: "httproute-with-dynamic-resolver-backend-tls-system-trust-store", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
			BackendMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "backend-dynamic-resolver-tls-system-trust-store", Namespace: ns})

			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "gateway.envoyproxy.io:443",
					Path: "/with-tls-system-trust-store",
				},
				ExpectedRequest: &http.ExpectedRequest{
					Request: http.Request{
						Host: "",
					},
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
			}
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
	},
}

var DynamicResolverBackendWithClusterTrustBundleTest = suite.ConformanceTest{
	ShortName:   "DynamicResolverBackendWithClusterTrustBundle",
	Description: "Routes with a backend ref to a dynamic resolver backend",
	Manifests: []string{
		"testdata/httproute-with-dynamic-resolver-backend-with-tls.yaml",
		"testdata/httproute-with-dynamic-resolver-backend-with-clustertrustbundle.yaml",
	},
	Features: []features.FeatureName{
		ClusterTrustBundleFeature,
	},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		gwNN := types.NamespacedName{Name: AllNamespacesGateway, Namespace: ns}
		t.Run("ClusterTrustBundle", func(t *testing.T) {
			routeNN := types.NamespacedName{Name: "httproute-clustertrustbundle", Namespace: ns}
			gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
			BackendMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "backend-clustertrustbundle", Namespace: ns})

			expectedResponse := http.ExpectedResponse{
				Request: http.Request{
					Host: "backend-dynamic-resolver-tls.gateway-conformance-infra.svc.cluster.local:443",
					Path: "/with-clustertrustbundle",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			}

			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedResponse)
		})
	},
}
