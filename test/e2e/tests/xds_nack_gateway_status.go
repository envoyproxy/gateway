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

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	httputils "sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func init() {
	ConformanceTests = append(ConformanceTests, XDSNACKGatewayStatusTest)
}

var XDSNACKGatewayStatusTest = suite.ConformanceTest{
	ShortName:   "XDSNACKGatewayStatus",
	Description: "Propagate Envoy ADS NACKs to Gateway Programmed=False status and recover on valid ACK",
	Manifests:   []string{"testdata/xds-nack-gateway-status.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ctx := t.Context()
		ns := ConformanceInfraNamespace
		gwNN := types.NamespacedName{Name: "xds-nack-gtw", Namespace: ns}
		epNN := types.NamespacedName{Name: "xds-nack-proxy", Namespace: ns}
		routeNN := types.NamespacedName{Name: "xds-nack-route", Namespace: ns}

		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName, kubernetes.NewGatewayRef(gwNN), &gwapiv1.HTTPRoute{}, false, routeNN)
		kubernetes.GatewayMustHaveLatestConditions(t, suite.Client, suite.TimeoutConfig, gwNN)
		kubernetes.GatewayMustHaveCondition(t, suite.Client, suite.TimeoutConfig, gwNN, metav1.Condition{
			Type:   string(gwapiv1.GatewayConditionProgrammed),
			Status: metav1.ConditionTrue,
			Reason: string(gwapiv1.GatewayReasonProgrammed),
		})

		expectedOK := httputils.ExpectedResponse{
			Request:   httputils.Request{Path: "/xds-nack"},
			Response:  httputils.Response{StatusCodes: []int{200}},
			Namespace: ns,
		}
		httputils.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedOK)

		t.Run("Faulty EnvoyProxy config triggers NACK and sets Programmed=False", func(t *testing.T) {
			require.NoError(t, updateEnvoyProxyJSONAccessLog(t, ctx, suite, epNN, map[string]string{
				"status":                 "%RESPONSE_CODE%",
				"invalid_stream_op_nack": "%UPSTREAM_STATUS%",
			}))

			require.NoError(t, wait.PollUntilContextTimeout(ctx, time.Second, suite.TimeoutConfig.MaxTimeToConsistency, true, func(ctx context.Context) (bool, error) {
				gtw := &gwapiv1.Gateway{}
				if err := suite.Client.Get(ctx, gwNN, gtw); err != nil {
					return false, err
				}
				for _, cond := range gtw.Status.Conditions {
					if cond.Type == string(gwapiv1.GatewayConditionProgrammed) {
						if cond.Status == metav1.ConditionFalse &&
							cond.Reason == string(gwapiv1.GatewayReasonInvalid) &&
							strings.Contains(cond.Message, "UPSTREAM_STATUS") {
							return true, nil
						}
						tlog.Logf(t, "waiting for Gateway Programmed=False/Invalid, current: status=%s reason=%s msg=%s",
							cond.Status, cond.Reason, cond.Message)
					}
				}
				return false, nil
			}))

			// Existing Envoy pod keeps serving traffic with its last known good config.
			httputils.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, gwAddr, expectedOK)
		})

		t.Run("Valid EnvoyProxy update clears NACK and restores Programmed=True", func(t *testing.T) {
			require.NoError(t, updateEnvoyProxyJSONAccessLog(t, ctx, suite, epNN, map[string]string{
				"status": "%RESPONSE_CODE%",
			}))

			kubernetes.GatewayMustHaveCondition(t, suite.Client, suite.TimeoutConfig, gwNN, metav1.Condition{
				Type:   string(gwapiv1.GatewayConditionProgrammed),
				Status: metav1.ConditionTrue,
				Reason: string(gwapiv1.GatewayReasonProgrammed),
			})
		})
	},
}

func updateEnvoyProxyJSONAccessLog(t *testing.T, ctx context.Context, suite *suite.ConformanceTestSuite, epNN types.NamespacedName, jsonFormat map[string]string) error {
	t.Helper()
	return wait.PollUntilContextTimeout(ctx, time.Second, suite.TimeoutConfig.MaxTimeToConsistency, true, func(ctx context.Context) (bool, error) {
		ep := &egv1a1.EnvoyProxy{}
		if err := suite.Client.Get(ctx, epNN, ep); err != nil {
			return false, err
		}
		ep.Spec.Telemetry.AccessLog.Settings[0].Format.JSON = jsonFormat
		if err := suite.Client.Update(ctx, ep); err != nil {
			tlog.Logf(t, "retrying EnvoyProxy update after conflict/error: %v", err)
			return false, nil
		}
		return true, nil
	})
}
