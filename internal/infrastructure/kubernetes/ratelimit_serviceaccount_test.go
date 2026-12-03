// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
	"github.com/envoyproxy/gateway/internal/message"
	testutil "github.com/envoyproxy/gateway/internal/utils/test"
)

func TestCreateOrUpdateRateLimitServiceAccount(t *testing.T) {
	rl := &egv1a1.RateLimit{
		Backend: egv1a1.RateLimitDatabaseBackend{
			Type: egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{
				URL: new("redis.redis.svc:6379"),
			},
		},
	}

	testCases := []struct {
		name    string
		ns      string
		current *corev1.ServiceAccount
		want    *corev1.ServiceAccount
	}{
		{
			name: "create-ratelimit-sa",
			ns:   "envoy-gateway-system",
			want: &corev1.ServiceAccount{
				TypeMeta: metav1.TypeMeta{
					Kind:       "ServiceAccount",
					APIVersion: "v1",
				},
				AutomountServiceAccountToken: new(false),
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "envoy-gateway-system",
					Name:      ratelimit.InfraName,
					Labels: map[string]string{
						"app.kubernetes.io/name":       "envoy-ratelimit",
						"app.kubernetes.io/component":  "ratelimit",
						"app.kubernetes.io/managed-by": "envoy-gateway",
					},
					OwnerReferences: []metav1.OwnerReference{
						{
							Kind:       ratelimit.ResourceKindServiceAccount,
							APIVersion: "v1",
							Name:       "envoy-gateway",
							UID:        "foo.bar",
						},
					},
				},
			},
		},
		{
			name: "ratelimit-sa-exists",
			ns:   "envoy-gateway-system",
			want: &corev1.ServiceAccount{
				TypeMeta: metav1.TypeMeta{
					Kind:       "ServiceAccount",
					APIVersion: "v1",
				},
				AutomountServiceAccountToken: new(false),
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "envoy-gateway-system",
					Name:      ratelimit.InfraName,
					Labels: map[string]string{
						"app.kubernetes.io/name":       "envoy-ratelimit",
						"app.kubernetes.io/component":  "ratelimit",
						"app.kubernetes.io/managed-by": "envoy-gateway",
					},
					OwnerReferences: []metav1.OwnerReference{
						{
							Kind:       ratelimit.ResourceKindServiceAccount,
							APIVersion: "v1",
							Name:       "envoy-gateway",
							UID:        "foo.bar",
						},
					},
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var cli client.Client
			if tc.current != nil {
				cli = fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithObjects(tc.current).
					WithInterceptorFuncs(interceptorFunc).
					Build()
			} else {
				cli = fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithInterceptorFuncs(interceptorFunc).
					Build()
			}

			cfg, err := config.New(os.Stdout, os.Stderr)
			require.NoError(t, err)
			cfg.ControllerNamespace = tc.ns

			errorNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
			kube := NewInfra(cli, cfg, errorNotifier)
			kube.EnvoyGateway.RateLimit = rl

			ownerReferenceUID := map[string]types.UID{
				ratelimit.ResourceKindServiceAccount: "foo.bar",
			}
			r := ratelimit.NewResourceRender(kube.ControllerNamespace, kube.EnvoyGateway, ownerReferenceUID)

			err = kube.createOrUpdateServiceAccount(context.Background(), r)
			require.NoError(t, err)

			actual := &corev1.ServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: kube.ControllerNamespace,
					Name:      ratelimit.InfraName,
				},
			}
			require.NoError(t, kube.Client.Get(context.Background(), client.ObjectKeyFromObject(actual), actual))

			testutil.CmpResources(t, tc.want, actual)
		})
	}
}

func TestDeleteRateLimitServiceAccount(t *testing.T) {
	rl := &egv1a1.RateLimit{
		Backend: egv1a1.RateLimitDatabaseBackend{
			Type: egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{
				URL: new("redis.redis.svc:6379"),
			},
		},
	}

	testCases := []struct {
		name string
	}{
		{
			name: "delete ratelimit service account",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kube := newTestInfra(t)

			kube.EnvoyGateway.RateLimit = rl

			r := ratelimit.NewResourceRender(kube.ControllerNamespace, kube.EnvoyGateway, nil)
			err := kube.createOrUpdateServiceAccount(context.Background(), r)
			require.NoError(t, err)

			err = kube.deleteServiceAccount(context.Background(), r)
			require.NoError(t, err)
		})
	}
}

func TestRateLimitServiceAccountCustomName(t *testing.T) {
	const ns = "envoy-gateway-system"
	oldSA := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns,
			Name:      ratelimit.InfraName,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "envoy-ratelimit",
				"app.kubernetes.io/component":  "ratelimit",
				"app.kubernetes.io/managed-by": "envoy-gateway",
			},
		},
	}
	cli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(oldSA).
		WithInterceptorFuncs(interceptorFunc).
		Build()

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.ControllerNamespace = ns
	errorNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
	kube := NewInfra(cli, cfg, errorNotifier)
	kube.EnvoyGateway.RateLimit = &egv1a1.RateLimit{
		Backend: egv1a1.RateLimitDatabaseBackend{
			Type:  egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{URL: new("redis.redis.svc:6379")},
		},
	}
	kube.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeKubernetes,
		Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
			EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
				RateLimitServiceAccount: &egv1a1.KubernetesServiceAccountSpec{
					Name:        new("custom-ratelimit"),
					Annotations: map[string]string{"iam.gke.io/gcp-service-account": "ratelimit@my-project.iam.gserviceaccount.com"},
				},
			},
		},
	}
	ctx := context.Background()
	r := ratelimit.NewResourceRender(ns, kube.EnvoyGateway, nil)

	// Applying under the new name keeps the old envoy-ratelimit service account
	// until the prune that runs after the workload update.
	require.NoError(t, kube.createOrUpdateServiceAccount(ctx, r))
	got := &corev1.ServiceAccount{}
	require.NoError(t, cli.Get(ctx, types.NamespacedName{Namespace: ns, Name: "custom-ratelimit"}, got))
	require.Equal(t, "ratelimit@my-project.iam.gserviceaccount.com", got.Annotations["iam.gke.io/gcp-service-account"])
	require.NoError(t, cli.Get(ctx, types.NamespacedName{Namespace: ns, Name: ratelimit.InfraName}, &corev1.ServiceAccount{}))

	kube.pruneServiceAccounts(ctx, r)
	err = cli.Get(ctx, types.NamespacedName{Namespace: ns, Name: ratelimit.InfraName}, &corev1.ServiceAccount{})
	require.True(t, kerrors.IsNotFound(err), "old service account should be deleted, got %v", err)

	// Deleting the infra removes the custom-named service account.
	require.NoError(t, kube.deleteServiceAccount(ctx, r))
	err = cli.Get(ctx, types.NamespacedName{Namespace: ns, Name: "custom-ratelimit"}, &corev1.ServiceAccount{})
	require.True(t, kerrors.IsNotFound(err), "custom service account should be deleted, got %v", err)
}

func TestRateLimitServiceAccountKeptWhenDeploymentUpdateFails(t *testing.T) {
	const ns = "envoy-gateway-system"
	oldSA := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns,
			Name:      ratelimit.InfraName,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "envoy-ratelimit",
				"app.kubernetes.io/component":  "ratelimit",
				"app.kubernetes.io/managed-by": "envoy-gateway",
			},
		},
	}
	// The new service account applies, but the Deployment update that moves to it fails.
	cli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(oldSA).
		WithInterceptorFuncs(interceptor.Funcs{Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if _, ok := obj.(*appsv1.Deployment); ok {
				return errors.New("admission webhook denied the request")
			}
			return interceptorFunc.Patch(ctx, c, obj, patch, opts...)
		}}).
		Build()

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.ControllerNamespace = ns
	errorNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
	kube := NewInfra(cli, cfg, errorNotifier)
	kube.EnvoyGateway.RateLimit = &egv1a1.RateLimit{
		Backend: egv1a1.RateLimitDatabaseBackend{
			Type:  egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{URL: new("redis.redis.svc:6379")},
		},
	}
	kube.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeKubernetes,
		Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
			EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
				RateLimitServiceAccount: &egv1a1.KubernetesServiceAccountSpec{Name: new("custom-ratelimit")},
			},
		},
	}
	ctx := context.Background()
	r := ratelimit.NewResourceRender(ns, kube.EnvoyGateway, nil)

	require.ErrorContains(t, kube.createOrUpdate(ctx, r), "failed to create or update deployment")
	require.NoError(t, cli.Get(ctx, types.NamespacedName{Namespace: ns, Name: "custom-ratelimit"}, &corev1.ServiceAccount{}))
	require.NoError(t, cli.Get(ctx, types.NamespacedName{Namespace: ns, Name: ratelimit.InfraName}, &corev1.ServiceAccount{}),
		"the old service account must survive until the deployment has moved off it")
}
