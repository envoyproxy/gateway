// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
)

func TestRateLimitSecretRefs(t *testing.T) {
	ep := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "ep"},
		Spec: egv1a1.EnvoyProxySpec{
			RateLimit: &egv1a1.EnvoyProxyRateLimit{
				RateLimit: egv1a1.RateLimit{
					Backend: egv1a1.RateLimitDatabaseBackend{
						Type: egv1a1.RedisBackendType,
						Redis: &egv1a1.RateLimitRedisSettings{
							URLRef: &egv1a1.RedisURLSource{SecretKeyRef: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: "redis-url"},
								Key:                  "url",
							}},
							TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{
								Name:      "redis-tls",
								Namespace: new(gwapiv1.Namespace("envoy-gateway-system")),
							}},
						},
					},
				},
			},
		},
	}
	require.Equal(t, []types.NamespacedName{
		{Namespace: "team-a", Name: "redis-url"},
		{Namespace: "envoy-gateway-system", Name: "redis-tls"},
	}, rateLimitSecretRefs(ep))
	require.Empty(t, rateLimitSecretRefs(&egv1a1.EnvoyProxy{}))
}

func TestUpdateRateLimitReadyCondition(t *testing.T) {
	const ns = "envoy-gateway-system"
	gwNN := types.NamespacedName{Namespace: "team-a", Name: "gw"}
	id := scope.Gateway(gwNN)
	name := id.ResourceName()
	result := scope.ProvisioningResult{Namespace: ns, Name: name, CredentialVersion: "cred", CertificateVersion: "cert"}

	readyDeployment := func() *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Generation: 2},
			Spec: appsv1.DeploymentSpec{
				Replicas: new(int32(1)),
				Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
					scope.AnnotationCredentialVersion:  "cred",
					scope.AnnotationCertificateVersion: "cert",
				}}},
			},
			Status: appsv1.DeploymentStatus{ObservedGeneration: 2, Replicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1},
		}
	}
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
	endpoints := func(ready bool) *discoveryv1.EndpointSlice {
		return &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name + "-abc", Labels: map[string]string{discoveryv1.LabelServiceName: name}},
			Endpoints:  []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.1"}, Conditions: discoveryv1.EndpointConditions{Ready: new(ready)}}},
		}
	}

	cases := []struct {
		name       string
		translated *metav1.Condition
		result     *scope.ProvisioningResult
		objects    []client.Object
		wantStatus metav1.ConditionStatus
		wantReason string
	}{
		{
			name:       "no dedicated rate limit service",
			translated: nil,
			result:     &result,
		},
		{
			name:       "not observed yet",
			translated: &metav1.Condition{Status: metav1.ConditionUnknown, Reason: scope.ReasonPendingObservation},
			wantStatus: metav1.ConditionUnknown,
			wantReason: scope.ReasonPendingObservation,
		},
		{
			name:       "invalid credentials from translation win",
			translated: &metav1.Condition{Status: metav1.ConditionFalse, Reason: scope.ReasonInvalidCredentials},
			result:     &scope.ProvisioningResult{Reason: scope.ReasonProvisioningFailed},
			wantStatus: metav1.ConditionFalse,
			wantReason: scope.ReasonInvalidCredentials,
		},
		{
			name:       "certificate unavailable wins over provisioning failure",
			translated: &metav1.Condition{Status: metav1.ConditionFalse, Reason: scope.ReasonCertificateUnavailable},
			result:     &scope.ProvisioningResult{Reason: scope.ReasonProvisioningFailed},
			wantStatus: metav1.ConditionFalse,
			wantReason: scope.ReasonCertificateUnavailable,
		},
		{
			name:       "provisioning failure",
			translated: &metav1.Condition{Status: metav1.ConditionUnknown, Reason: scope.ReasonPendingObservation},
			result:     &scope.ProvisioningResult{Reason: scope.ReasonProvisioningFailed, Message: "forbidden"},
			wantStatus: metav1.ConditionFalse,
			wantReason: scope.ReasonProvisioningFailed,
		},
		{
			name:       "deployment missing",
			translated: &metav1.Condition{Status: metav1.ConditionUnknown, Reason: scope.ReasonPendingObservation},
			result:     &result,
			wantStatus: metav1.ConditionFalse,
			wantReason: scope.ReasonProvisioning,
		},
		{
			name:       "outdated pod template",
			translated: &metav1.Condition{Status: metav1.ConditionUnknown, Reason: scope.ReasonPendingObservation},
			result:     &scope.ProvisioningResult{Namespace: ns, Name: name, CredentialVersion: "new", CertificateVersion: "cert"},
			objects:    []client.Object{readyDeployment(), service, endpoints(true)},
			wantStatus: metav1.ConditionFalse,
			wantReason: scope.ReasonRollingOut,
		},
		{
			name:       "no ready endpoints",
			translated: &metav1.Condition{Status: metav1.ConditionUnknown, Reason: scope.ReasonPendingObservation},
			result:     &result,
			objects:    []client.Object{readyDeployment(), service, endpoints(false)},
			wantStatus: metav1.ConditionFalse,
			wantReason: scope.ReasonNoReadyEndpoints,
		},
		{
			name:       "ready",
			translated: &metav1.Condition{Status: metav1.ConditionUnknown, Reason: scope.ReasonPendingObservation},
			result:     &result,
			objects:    []client.Object{readyDeployment(), service, endpoints(true)},
			wantStatus: metav1.ConditionTrue,
			wantReason: scope.ReasonReady,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := scope.NewProvisioningStore()
			if tc.result != nil {
				store.Store(gwNN, tc.result)
			}
			r := &gatewayAPIReconciler{
				client:                fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(tc.objects...).Build(),
				rateLimitProvisioning: store,
			}
			gw := &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: gwNN.Namespace, Name: gwNN.Name}}
			if tc.translated != nil {
				c := *tc.translated
				c.Type = scope.ConditionRateLimitReady
				gw.Status.Conditions = []metav1.Condition{c}
			}
			r.updateRateLimitReadyCondition(t.Context(), gw)
			got := meta.FindStatusCondition(gw.Status.Conditions, scope.ConditionRateLimitReady)
			if tc.translated == nil {
				require.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			require.Equal(t, tc.wantStatus, got.Status)
			require.Equal(t, tc.wantReason, got.Reason)
		})
	}
}

func TestRateLimitRolloutStatus(t *testing.T) {
	res := scope.ProvisioningResult{CredentialVersion: "a", CertificateVersion: "b"}
	d := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "rls", Generation: 1},
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(2)),
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
				scope.AnnotationCredentialVersion:  "a",
				scope.AnnotationCertificateVersion: "b",
			}}},
		},
		Status: appsv1.DeploymentStatus{ObservedGeneration: 1, Replicas: 3, UpdatedReplicas: 2, AvailableReplicas: 2},
	}
	// An old replica is still around.
	reason, _, done := rateLimitRolloutStatus(d, &res)
	require.False(t, done)
	require.Equal(t, scope.ReasonRollingOut, reason)

	d.Status.Conditions = []appsv1.DeploymentCondition{{
		Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded",
	}}
	reason, _, done = rateLimitRolloutStatus(d, &res)
	require.False(t, done)
	require.Equal(t, scope.ReasonRolloutFailed, reason)

	d.Status.Conditions = nil
	d.Status.Replicas = 2
	_, _, done = rateLimitRolloutStatus(d, &res)
	require.True(t, done)
}
