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

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	tlsutils "sigs.k8s.io/gateway-api/conformance/utils/tls"
)

func init() {
	ConformanceTests = append(ConformanceTests, GatewayMissingTLSSecretTest)
}

// GatewayMissingTLSSecretTest covers https://github.com/envoyproxy/gateway/issues/11122: the Secret
// may be created by a sidecar in the Envoy pod, so the pod can't wait for it.
var GatewayMissingTLSSecretTest = suite.ConformanceTest{
	ShortName:   "GatewayMissingTLSSecret",
	Description: "Envoy should run while the only listener waits for its TLS Secret, and only the Service should wait for a valid listener",
	Manifests:   []string{"testdata/gateway-missing-tls-secret.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		const (
			ns   = "gateway-conformance-infra"
			name = "missing-tls-secret"
			host = "missing-tls-secret.example.com"
		)
		nn := types.NamespacedName{Name: name, Namespace: ns}

		listServices := func(ctx context.Context) ([]corev1.Service, error) {
			svcs := &corev1.ServiceList{}
			err := suite.Client.List(ctx, svcs,
				client.InNamespace(GetGatewayResourceNamespace()),
				client.MatchingLabels{
					"gateway.envoyproxy.io/owning-gateway-name":      name,
					"gateway.envoyproxy.io/owning-gateway-namespace": ns,
				})
			return svcs.Items, err
		}
		listenerMustBeInvalid := func(t *testing.T) {
			kubernetes.GatewayListenerMustHaveConditions(t, suite.Client, suite.TimeoutConfig, nn, "https", []metav1.Condition{
				{
					Type:   string(gwapiv1.ListenerConditionResolvedRefs),
					Status: metav1.ConditionFalse,
					Reason: string(gwapiv1.ListenerReasonInvalidCertificateRef),
				},
				{
					Type:   string(gwapiv1.ListenerConditionProgrammed),
					Status: metav1.ConditionFalse,
					Reason: string(gwapiv1.ListenerReasonInvalid),
				},
			})
		}

		// The Secret doesn't exist: Envoy runs, but has no Service.
		listenerMustBeInvalid(t)
		WaitForGatewayPodsReady(t, suite.Client, nn)
		svcs, err := listServices(t.Context())
		require.NoError(t, err)
		require.Empty(t, svcs)
		kubernetes.GatewayMustHaveCondition(t, suite.Client, suite.TimeoutConfig, nn, metav1.Condition{
			Type:   string(gwapiv1.GatewayConditionProgrammed),
			Status: metav1.ConditionFalse,
			Reason: string(gwapiv1.GatewayReasonAddressNotAssigned),
		})

		// The Secret is created: the Service is created and traffic flows.
		secret := kubernetes.MustCreateSelfSignedCertSecret(t, ns, name, []string{host})
		require.NoError(t, suite.Client.Create(t.Context(), secret))
		t.Cleanup(func() {
			// t.Context() is already canceled here.
			require.NoError(t, client.IgnoreNotFound(suite.Client.Delete(context.Background(), secret)))
		})

		gwAddr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName,
			kubernetes.NewGatewayRef(nn), &gwapiv1.HTTPRoute{}, false, nn)
		tlsutils.MakeTLSRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig,
			gwAddr, secret.Data[corev1.TLSCertKey], nil, nil, host, http.ExpectedResponse{
				Request: http.Request{
					Host: host,
					Path: "/missing-tls-secret",
				},
				Response: http.Response{
					StatusCodes: []int{200},
				},
				Namespace: ns,
			})
		svcs, err = listServices(t.Context())
		require.NoError(t, err)
		require.Len(t, svcs, 1)

		// The Secret is deleted: the Service is kept, so the Gateway doesn't lose its address.
		require.NoError(t, suite.Client.Delete(t.Context(), secret))
		listenerMustBeInvalid(t)
		require.Never(t, func() bool {
			current, err := listServices(t.Context())
			if err != nil {
				t.Logf("failed to list services: %v", err)
				return false
			}
			return len(current) != 1 || current[0].UID != svcs[0].UID
		}, 5*time.Second, time.Second, "the Service should be kept")
	},
}
