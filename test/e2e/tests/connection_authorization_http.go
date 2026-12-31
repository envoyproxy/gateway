// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"context"
	"crypto/tls"
	"net/http"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	httputils "sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	tlsutils "sigs.k8s.io/gateway-api/conformance/utils/tls"

	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/test/e2e/utils"
)

func init() {
	ConformanceTests = append(ConformanceTests, ConnectionAuthorizationHTTPTest)
}

var ConnectionAuthorizationHTTPTest = suite.ConformanceTest{
	ShortName:   "ConnectionAuthorizationHTTP",
	Description: "Connection authorization on an HTTPS listener refuses connections over both TCP and QUIC",
	Manifests:   []string{"testdata/connection-authorization-http.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := ConformanceInfraNamespace
		routeNN := types.NamespacedName{Name: "connection-authz-route", Namespace: ns}
		gwNN := types.NamespacedName{Name: "connection-authz-gtw", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName,
			kubernetes.NewGatewayRef(gwNN), routeNN)

		gatewayRef := gwapiv1.ParentReference{
			Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
			Kind:      gatewayapi.KindPtr(resource.KindGateway),
			Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
			Name:      gwapiv1.ObjectName(gwNN.Name),
		}
		ClientTrafficPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "connection-authz-http3", Namespace: ns},
			suite.ControllerName, gatewayRef)
		barRef := gatewayRef
		barRef.SectionName = new(gwapiv1.SectionName("https-bar"))
		SecurityPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: "connection-authz-bar", Namespace: ns},
			suite.ControllerName, barRef)

		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		serverCertificate, _, _, err := GetTLSSecret(suite.Client, types.NamespacedName{Name: "foo-com-tls", Namespace: ns})
		if err != nil {
			t.Fatalf("unexpected error finding TLS secret: %v", err)
		}
		expected := httputils.ExpectedResponse{
			Request:   httputils.Request{Host: "foo.example.com", Path: "/"},
			Response:  httputils.Response{StatusCodes: []int{200}},
			Namespace: ns,
		}

		// The listener without a rule proves the Gateway serves both TCP and
		// QUIC, so the failures below come from the rule.
		t.Run("listener without a rule serves TCP", func(t *testing.T) {
			tlsutils.MakeTLSRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig,
				gwAddr, serverCertificate, nil, nil, "foo.example.com", expected)
		})

		t.Run("listener without a rule serves QUIC", func(t *testing.T) {
			quicRoundTripper := &utils.QuicRoundTripper{Debug: suite.Debug, TimeoutConfig: suite.TimeoutConfig}
			tlsutils.MakeTLSRequestAndExpectEventuallyConsistentResponse(t, quicRoundTripper, suite.TimeoutConfig,
				gwAddr, serverCertificate, nil, nil, "foo.example.com", expected)
		})

		t.Run("listener with a deny rule refuses TCP", func(t *testing.T) {
			testTLSRouteConnectionBlocked(t, gwAddr, "bar.example.com")
		})

		t.Run("listener with a deny rule refuses QUIC", func(t *testing.T) {
			// Try a few times, so a single lost packet can't pass as a refusal
			// and a connection that does get through fails the test.
			for range 3 {
				if err := http3Get(gwAddr, "bar.example.com"); err == nil {
					t.Fatal("expected the QUIC connection to bar.example.com to be refused, but the request succeeded")
				} else {
					t.Logf("QUIC connection refused as expected: %v", err)
				}
			}
		})
	},
}

// http3Get sends one HTTP/3 request to the Gateway with the given SNI and Host.
func http3Get(gwAddr, host string) error {
	transport := &http3.Transport{
		TLSClientConfig: &tls.Config{
			ServerName:         host,
			InsecureSkipVerify: true, //nolint:gosec
			NextProtos:         []string{"h3"},
		},
	}
	defer transport.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+gwAddr+"/", nil)
	if err != nil {
		return err
	}
	req.Host = host
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}
