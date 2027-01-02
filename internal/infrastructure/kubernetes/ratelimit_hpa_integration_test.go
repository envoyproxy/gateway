//go:build integration

// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	applyappsv1 "k8s.io/client-go/applyconfigurations/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
)

func TestRateLimitHPAReplicaHandoff(t *testing.T) {
	env := &envtest.Environment{}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	cli, err := client.NewWithWatch(cfg, client.Options{Scheme: envoygateway.GetScheme()})
	require.NoError(t, err)

	for _, tc := range []struct {
		name               string
		initialReplicas    *int32
		scaleDuringHandoff bool
		wantHPAReplicas    int32
		wantHandoffs       int
	}{
		{name: "migrate", initialReplicas: new(int32(4)), wantHPAReplicas: 4, wantHandoffs: 1},
		{name: "concurrent-scale", initialReplicas: new(int32(4)), scaleDuringHandoff: true, wantHPAReplicas: 5, wantHandoffs: 1},
		{name: "fresh", wantHPAReplicas: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: tc.name}}
			require.NoError(t, cli.Create(ctx, ns))
			key := client.ObjectKey{Namespace: ns.Name, Name: ratelimit.InfraName}

			scale := func(replicas int32) {
				deployment := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}}
				scaler := cli.SubResource("scale")
				scale := &autoscalingv1.Scale{}
				require.NoError(t, scaler.Get(ctx, deployment, scale))
				scale.Spec.Replicas = replicas
				require.NoError(t, scaler.Update(ctx, deployment, client.WithSubResourceBody(scale), client.FieldOwner("horizontal-pod-autoscaler")))
			}

			handoffs := 0
			infra := newTestInfraWithClient(t, interceptor.NewClient(cli, interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if err := c.Get(ctx, key, obj, opts...); err != nil {
						return err
					}
					// Mirror the provider cache, which strips managed fields.
					obj.SetManagedFields(nil)
					return nil
				},
				Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
					handoffs++
					options := (&client.ApplyOptions{}).ApplyOptions(opts)
					require.Equal(t, rateLimitReplicasFieldManager, options.FieldManager)
					require.Nil(t, options.Force)
					if tc.scaleDuringHandoff && handoffs == 1 {
						scale(5)
						err := c.Apply(ctx, obj, opts...)
						require.True(t, apierrors.IsConflict(err), "expected scale write to conflict with stale handoff, got %v", err)
						return err
					}
					return c.Apply(ctx, obj, opts...)
				},
			}))
			infra.apiReader = cli
			infra.ControllerNamespace = ns.Name
			provider := apihelpers.GetEnvoyGatewayKubeProvider(apihelpers.GetEnvoyGatewayProvider(infra.EnvoyGateway))
			reconcile := func() {
				r := ratelimit.NewResourceRender(ns.Name, infra.EnvoyGateway, nil)
				require.NoError(t, infra.createOrUpdateDeployment(ctx, r))
			}
			read := func(replicas int32, gatewayOwnsReplicas bool) *appsv1.Deployment {
				deployment := &appsv1.Deployment{}
				require.NoError(t, cli.Get(ctx, key, deployment))
				require.NotNil(t, deployment.Spec.Replicas)
				require.Equal(t, replicas, *deployment.Spec.Replicas)
				owned, err := applyappsv1.ExtractDeployment(deployment, envoyGatewayFieldManager)
				require.NoError(t, err)
				require.NotNil(t, owned.Spec)
				require.Equal(t, gatewayOwnsReplicas, owned.Spec.Replicas != nil)
				return deployment
			}

			if tc.initialReplicas != nil {
				provider.RateLimitDeployment.Replicas = tc.initialReplicas
				reconcile()
				read(*tc.initialReplicas, true)
			}

			provider.RateLimitHpa = &egv1a1.KubernetesHorizontalPodAutoscalerSpec{MaxReplicas: new(int32(10))}
			reconcile()
			deployment := read(tc.wantHPAReplicas, false)
			if tc.name == "migrate" {
				owned, err := applyappsv1.ExtractDeployment(deployment, rateLimitReplicasFieldManager)
				require.NoError(t, err)
				require.Equal(t, applyappsv1.Deployment(key.Name, key.Namespace).
					WithSpec(applyappsv1.DeploymentSpec().WithReplicas(tc.wantHPAReplicas)), owned)
			}
			reconcile()
			read(tc.wantHPAReplicas, false)

			scale(6)
			reconcile()
			deployment = read(6, false)
			owned, err := applyappsv1.ExtractDeployment(deployment, rateLimitReplicasFieldManager)
			require.NoError(t, err)
			require.Nil(t, owned.Spec)
			require.Equal(t, tc.wantHandoffs, handoffs)

			provider.RateLimitHpa = nil
			provider.RateLimitDeployment.Replicas = new(int32(3))
			reconcile()
			read(3, true)
			require.Equal(t, tc.wantHandoffs, handoffs)
		})
	}
}
