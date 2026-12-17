// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"context"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"

	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	ekubernetes "github.com/envoyproxy/gateway/internal/kubernetes"
)

func init() {
	ConformanceTests = append(ConformanceTests, DedicatedRateLimitTest)
}

// DedicatedRateLimitTest verifies that a Gateway whose EnvoyProxy sets spec.rateLimit is rate
// limited by its own dedicated rate limit service, and that its rules are not served by the
// shared rate limit service.
var DedicatedRateLimitTest = suite.ConformanceTest{
	ShortName:   "DedicatedRateLimit",
	Description: "A Gateway with a dedicated rate limit service is rate limited by it",
	Manifests:   []string{"testdata/dedicated-ratelimit.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ns := "gateway-conformance-infra"
		routeNN := types.NamespacedName{Name: "dedicated-ratelimit", Namespace: ns}
		gwNN := types.NamespacedName{Name: "dedicated-ratelimit", Namespace: ns}
		gwAddr := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), routeNN)
		WaitForGatewayPodsReady(t, suite.Client, gwNN)

		BackendTrafficPolicyMustBeAccepted(t, suite.Client,
			types.NamespacedName{Name: "dedicated-ratelimit", Namespace: ns},
			suite.ControllerName, gwapiv1.ParentReference{
				Group:     gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:      gatewayapi.KindPtr(resource.KindGateway),
				Namespace: gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:      gwapiv1.ObjectName(gwNN.Name),
			})

		t.Run("RateLimitCredentialsValid", func(t *testing.T) {
			if err := wait.PollUntilContextTimeout(t.Context(), time.Second, suite.TimeoutConfig.MaxTimeToConsistency, true, func(ctx context.Context) (bool, error) {
				gw := new(gwapiv1.Gateway)
				if err := suite.Client.Get(ctx, gwNN, gw); err != nil {
					return false, nil
				}
				cond := meta.FindStatusCondition(gw.Status.Conditions, string(scope.ConditionRateLimitCredentialsValid))
				if cond == nil {
					return false, nil
				}
				tlog.Logf(t, "RateLimitCredentialsValid: %s %s: %s", cond.Status, cond.Reason, cond.Message)
				return cond.Status == metav1.ConditionTrue, nil
			}); err != nil {
				tlog.Fatalf(t, "Gateway %s never reported RateLimitCredentialsValid=True: %v", gwNN, err)
			}
		})

		domain := RateLimitListenerDomain(gwNN, "http")
		WaitForDedicatedRateLimitDomainsToBeLoaded(t, suite, gwNN, domain)

		t.Run("rate limited by the dedicated service", func(t *testing.T) {
			headers := map[string]string{"x-user-id": "dedicated"}
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/dedicated-ratelimit", Headers: headers},
				Response:  http.Response{StatusCodes: []int{200}},
				Namespace: ns,
			})
			MakeRequestAndExpectEventuallyConsistentResponseExceptErrors(t, suite.RoundTripper, &suite.TimeoutConfig, gwAddr, &http.ExpectedResponse{
				Request:   http.Request{Path: "/dedicated-ratelimit", Headers: headers},
				Response:  http.Response{StatusCodes: []int{429}},
				Namespace: ns,
			})
		})

		t.Run("rules are not served by the shared service", func(t *testing.T) {
			cli, err := ekubernetes.NewForRestConfig(suite.RestConfig)
			if err != nil {
				tlog.Fatalf(t, "failed to build client: %v", err)
			}
			pods, err := cli.PodsForSelector("envoy-gateway-system", "app.kubernetes.io/name=envoy-ratelimit")
			if err != nil || len(pods.Items) == 0 {
				t.Skipf("no shared rate limit service pods: %v", err)
			}
			for i := range pods.Items {
				cfg, err := dumpRateLimitConfigForPod(t, suite, pods.Items[i].Name)
				if err != nil {
					tlog.Fatalf(t, "failed to fetch shared ratelimit config: %v", err)
				}
				if strings.Contains(cfg, domain) {
					tlog.Fatalf(t, "shared rate limit service pod %s serves the domain %s of a Gateway with a dedicated rate limit service", pods.Items[i].Name, domain)
				}
			}
		})
	},
}
