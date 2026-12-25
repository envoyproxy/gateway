// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/utils/test"
)

const (
	// RedisAuthEnvVar is the redis auth.
	RedisAuthEnvVar = "REDIS_AUTH"
)

var ownerReferenceUID = map[string]types.UID{
	ResourceKindService:        "test-owner-reference-uid-for-service",
	ResourceKindDeployment:     "test-owner-reference-uid-for-deployment",
	ResourceKindServiceAccount: "test-owner-reference-uid-for-service-account",
}

func TestRateLimitLabelSelector(t *testing.T) {
	cases := []struct {
		name     string
		expected []string
	}{
		{
			name: "rateLimit-labelSelector",
			expected: []string{
				"app.kubernetes.io/name=envoy-ratelimit",
				"app.kubernetes.io/component=ratelimit",
				"app.kubernetes.io/managed-by=envoy-gateway",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LabelSelector()
			require.ElementsMatch(t, tc.expected, got)
		})
	}
}

func TestRateLimitLabels(t *testing.T) {
	cases := []struct {
		name     string
		expected map[string]string
	}{
		{
			name: "rateLimit-labels",
			expected: map[string]string{
				"app.kubernetes.io/name":       InfraName,
				"app.kubernetes.io/component":  "ratelimit",
				"app.kubernetes.io/managed-by": "envoy-gateway",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rateLimitLabels()
			require.Equal(t, tc.expected, got)
		})
	}
}

func TestServiceAccount(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	cases := []struct {
		caseName string
		sa       *egv1a1.KubernetesServiceAccountSpec
	}{
		{
			caseName: "default",
		},
		{
			caseName: "with-annotations",
			sa: &egv1a1.KubernetesServiceAccountSpec{
				Annotations: map[string]string{
					"iam.gke.io/gcp-service-account": "ratelimit@my-project.iam.gserviceaccount.com",
				},
			},
		},
		{
			caseName: "custom-name",
			sa: &egv1a1.KubernetesServiceAccountSpec{
				Name: new("custom-ratelimit"),
				Annotations: map[string]string{
					"eks.amazonaws.com/role-arn": "arn:aws:iam::111122223333:role/ratelimit",
				},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			cfg.EnvoyGateway.RateLimit = &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			}
			cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
				Type: egv1a1.ProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
					EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
						RateLimitServiceAccount: tc.sa,
					},
				},
			}
			r := NewResourceRender(cfg.ControllerNamespace, cfg.EnvoyGateway, ownerReferenceUID)

			sa, err := r.ServiceAccount()
			require.NoError(t, err)
			requireObject[corev1.ServiceAccount](t, sa, fmt.Sprintf("testdata/serviceaccount/%s.yaml", tc.caseName))

			// The deployment must run under the same service account.
			dp, err := r.Deployment()
			require.NoError(t, err)
			require.Equal(t, sa.Name, dp.Spec.Template.Spec.ServiceAccountName)
		})
	}
}

func TestValidateServiceAccountName(t *testing.T) {
	const ns = "envoy-gateway-system"
	existingSA := func(name string, labels map[string]string) *corev1.ServiceAccount {
		return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: labels}}
	}
	cases := []struct {
		name     string
		saName   *string
		existing *corev1.ServiceAccount
		wantErr  bool
	}{
		{name: "default", saName: nil},
		{name: "custom, not yet created", saName: new("custom-ratelimit")},
		{name: "custom, already managed for ratelimit", saName: new("custom-ratelimit"), existing: existingSA("custom-ratelimit", rateLimitLabels())},
		{name: "custom, created by the user", saName: new("custom-ratelimit"), existing: existingSA("custom-ratelimit", nil), wantErr: true},
		{name: "custom, owned by a proxy", saName: new("envoy-default-eg-1234"), existing: existingSA("envoy-default-eg-1234", map[string]string{
			"app.kubernetes.io/name":       "envoy",
			"app.kubernetes.io/component":  "proxy",
			"app.kubernetes.io/managed-by": "envoy-gateway",
		}), wantErr: true},
		{name: "invalid name", saName: new("Ratelimit_SA"), wantErr: true},
		{name: "controller service account", saName: new("envoy-gateway"), wantErr: true},
		{name: "certgen service account", saName: new("eg-gateway-helm-certgen"), wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			builder := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme())
			if tc.existing != nil {
				builder = builder.WithObjects(tc.existing)
			}
			eg := &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
								RateLimitServiceAccount: &egv1a1.KubernetesServiceAccountSpec{Name: tc.saName},
							},
						},
					},
				},
			}
			err := ValidateServiceAccountName(context.Background(), builder.Build(), eg, ns, "envoy-gateway", "eg-gateway-helm")
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestService(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	cases := []struct {
		caseName  string
		rateLimit *egv1a1.RateLimit
	}{
		{
			caseName: "default",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
		},
		{
			caseName: "no-prometheus",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
				Telemetry: &egv1a1.RateLimitTelemetry{
					Metrics: &egv1a1.RateLimitMetrics{
						Prometheus: &egv1a1.RateLimitMetricsPrometheusProvider{
							Disable: true,
						},
					},
				},
			},
		},
	}

	for _, tc := range cases {
		cfg.EnvoyGateway.RateLimit = tc.rateLimit
		r := NewResourceRender(cfg.ControllerNamespace, cfg.EnvoyGateway, ownerReferenceUID)

		svc, err := r.Service()
		require.NoError(t, err)
		requireObject[corev1.Service](t, svc, fmt.Sprintf("testdata/services/envoy-ratelimit-service-%s.yaml", tc.caseName))
	}
}

func TestConfigmap(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	cfg.EnvoyGateway.RateLimit = &egv1a1.RateLimit{
		Backend: egv1a1.RateLimitDatabaseBackend{
			Type: egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{
				URL: new("redis.redis.svc:6379"),
			},
		},
	}
	r := NewResourceRender(cfg.ControllerNamespace, cfg.EnvoyGateway, ownerReferenceUID)
	cm, err := r.ConfigMap("")
	require.NoError(t, err)
	requireObject[corev1.ConfigMap](t, cm, "testdata/envoy-ratelimit-configmap.yaml")

	// The rate limit service emits response times in milliseconds. Verify that
	// the rendered mapping converts them to seconds before histogram observation.
	var mapping struct {
		Mappings []struct {
			Match string  `json:"match"`
			Scale float64 `json:"scale"`
		} `json:"mappings"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(cm.Data["conf.yaml"]), &mapping))
	for _, metric := range mapping.Mappings {
		if metric.Match == "ratelimit_server.*.response_time" {
			require.InDelta(t, 0.002, 2*metric.Scale, 0.000001,
				"a 2ms response time must be observed as 0.002 seconds")
			return
		}
	}
	t.Fatal("response time mapping not found")
}

func TestPDB(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cases := []struct {
		caseName  string
		rateLimit *egv1a1.RateLimit
		pdb       *egv1a1.KubernetesPodDisruptionBudgetSpec
	}{
		{
			caseName: "default",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{},
		},
		{
			caseName: "custom",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 10},
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"spec\":{\"maxUnavailable\": 11}}"),
					},
				},
			},
		},
		{
			caseName: "with-name",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				Name: new("custom-pdb-name"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			cfg.EnvoyGateway.RateLimit = tc.rateLimit

			cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
				Type: egv1a1.ProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
					EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
						RateLimitPDB: tc.pdb,
					},
				},
			}
			r := NewResourceRender(cfg.ControllerNamespace, cfg.EnvoyGateway, ownerReferenceUID)
			pdb, err := r.PodDisruptionBudget()
			require.NoError(t, err)

			requireObject[policyv1.PodDisruptionBudget](t, pdb, fmt.Sprintf("testdata/pdb/%s.yaml", tc.caseName))
		})
	}
}

func TestDeployment(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	rateLimit := &egv1a1.RateLimit{
		Backend: egv1a1.RateLimitDatabaseBackend{
			Type: egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{
				URL: new("redis.redis.svc:6379"),
			},
		},
	}
	cases := []struct {
		caseName  string
		rateLimit *egv1a1.RateLimit
		deploy    *egv1a1.KubernetesDeploymentSpec
		hpa       *egv1a1.KubernetesHorizontalPodAutoscalerSpec
	}{
		{
			caseName:  "default",
			rateLimit: rateLimit,
			deploy:    apihelpers.GetEnvoyGatewayKubeProvider(apihelpers.GetEnvoyGatewayProvider(cfg.EnvoyGateway)).RateLimitDeployment,
		},
		{
			caseName: "disable-prometheus",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
				Telemetry: &egv1a1.RateLimitTelemetry{
					Metrics: &egv1a1.RateLimitMetrics{
						Prometheus: &egv1a1.RateLimitMetricsPrometheusProvider{
							Disable: true,
						},
					},
				},
			},
			deploy: apihelpers.GetEnvoyGatewayKubeProvider(apihelpers.GetEnvoyGatewayProvider(cfg.EnvoyGateway)).RateLimitDeployment,
		},
		{
			caseName:  "patch-deployment",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte(`{"spec":{"template":{"spec":{"hostNetwork":true,"dnsPolicy":"ClusterFirstWithHostNet"}}}}`),
					},
				},
			},
		},
		{
			caseName:  "patch-deployment-containers",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte(`{
    "spec": {
        "template": {
            "spec": {
                "containers": [
                    {
                        "name": "envoy-ratelimit",
                        "imagePullPolicy": "Always",
                        "env": [
                            {
                                "name": "REDIS_TYPE",
                                "value": "sentinel"
                            }
                        ]
                    }
                ]
            }
        }
    }
}`),
					},
				},
			},
		},
		{
			caseName:  "custom",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Image: new("custom-image"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName:  "extension-env",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  "env_a",
							Value: "env_a_value",
						},
						{
							Name:  "env_b",
							Value: "env_b_value",
						},
					},
					Image: new("custom-image"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName:  "default-env",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env:   nil,
					Image: new("custom-image"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName:  "override-env",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  UseStatsdEnvVar,
							Value: "true",
						},
					},
					Image: new("custom-image"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "redis-tls-settings",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
						TLS: &egv1a1.RedisTLSSettings{
							CertificateRef: &gwapiv1.SecretObjectReference{
								Name: "ratelimit-cert",
							},
						},
					},
				},
			},
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  RedisAuthEnvVar,
							Value: "redis_auth_password",
						},
						{
							Name:  UseStatsdEnvVar,
							Value: "true",
						},
					},
					Image: new("custom-image"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "redis-url-secret-ref",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URLRef: &egv1a1.RedisURLSource{
							SecretKeyRef: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: "ratelimit-redis-redisstd"},
								Key:                  "REDIS_ENDPOINT",
							},
						},
					},
				},
			},
			deploy: apihelpers.GetEnvoyGatewayKubeProvider(apihelpers.GetEnvoyGatewayProvider(cfg.EnvoyGateway)).RateLimitDeployment,
		},
		{
			caseName: "redis-type-cluster",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL:  new("10.0.0.1:6379,10.0.0.2:6379"),
						Type: new(egv1a1.RateLimitRedisTypeCluster),
					},
				},
			},
			deploy: apihelpers.GetEnvoyGatewayKubeProvider(apihelpers.GetEnvoyGatewayProvider(cfg.EnvoyGateway)).RateLimitDeployment,
		},
		{
			caseName: "tolerations",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
						TLS: &egv1a1.RedisTLSSettings{
							CertificateRef: &gwapiv1.SecretObjectReference{
								Name: "ratelimit-cert",
							},
						},
					},
				},
			},
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
					Tolerations: []corev1.Toleration{
						{
							Key:      "node-type",
							Operator: corev1.TolerationOpExists,
							Effect:   corev1.TaintEffectNoSchedule,
							Value:    "router",
						},
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  RedisAuthEnvVar,
							Value: "redis_auth_password",
						},
						{
							Name:  UseStatsdEnvVar,
							Value: "true",
						},
					},
					Image: new("custom-image"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "volumes",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
						TLS: &egv1a1.RedisTLSSettings{
							CertificateRef: &gwapiv1.SecretObjectReference{
								Name: "ratelimit-cert-origin",
							},
						},
					},
				},
			},
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
					Tolerations: []corev1.Toleration{
						{
							Key:      "node-type",
							Operator: corev1.TolerationOpExists,
							Effect:   corev1.TaintEffectNoSchedule,
							Value:    "router",
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "certs",
							VolumeSource: corev1.VolumeSource{
								Secret: &corev1.SecretVolumeSource{
									SecretName:  "custom-cert",
									DefaultMode: new(int32(420)),
								},
							},
						},
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  RedisAuthEnvVar,
							Value: "redis_auth_password",
						},
						{
							Name:  UseStatsdEnvVar,
							Value: "true",
						},
					},
					Image: new("custom-image"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
					VolumeMounts: []corev1.VolumeMount{},
				},
			},
		},
		{
			caseName:  "with-node-selector",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					NodeSelector: map[string]string{
						"key1": "value1",
						"key2": "value2",
					},
				},
			},
		},
		{
			caseName:  "with-topology-spread-constraints",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
						{
							MaxSkew:           1,
							TopologyKey:       "kubernetes.io/hostname",
							WhenUnsatisfiable: corev1.DoNotSchedule,
							LabelSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"app": "foo"},
							},
							MatchLabelKeys: []string{"pod-template-hash"},
						},
					},
				},
			},
		},
		{
			// priorityClassName from rateLimitDeployment.pod must be rendered onto the
			// rate limit pod spec, matching the proxy deployment behavior.
			caseName:  "with-priority-class-name",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					PriorityClassName: new("high-priority"),
				},
			},
		},
		{
			caseName: "enable-tracing",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
				Telemetry: &egv1a1.RateLimitTelemetry{
					Tracing: &egv1a1.RateLimitTracing{
						Provider: &egv1a1.RateLimitTracingProvider{
							URL: "http://trace-collector.envoy-gateway-system.svc.cluster.local:4318",
						},
					},
				},
			},
		},
		{
			caseName: "enable-tracing-custom",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
				Telemetry: &egv1a1.RateLimitTelemetry{
					Tracing: &egv1a1.RateLimitTracing{
						SamplingRate: new(uint32(55)),
						Provider: &egv1a1.RateLimitTracingProvider{
							URL: "trace-collector.envoy-gateway-system.svc.cluster.local:4317",
						},
					},
				},
			},
		},
		{
			caseName: "merge-labels",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					Labels: map[string]string{
						"app.kubernetes.io/name":       InfraName,
						"app.kubernetes.io/component":  "ratelimit",
						"app.kubernetes.io/managed-by": "envoy-gateway",
						"key1":                         "value1",
						"key2":                         "value2",
					},
				},
			},
		},
		{
			caseName: "merge-annotations",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/path":   "/metrics",
						"prometheus.io/port":   strconv.Itoa(PrometheusPort),
						"prometheus.io/scrape": "true",
						"key1":                 "value1",
						"key2":                 "value2",
					},
				},
			},
		},
		{
			// The replicas field must not be rendered when an HPA is configured, so that
			// Envoy Gateway doesn't own spec.replicas and revert the replica count
			// computed by the HPA.
			caseName:  "with-hpa",
			rateLimit: rateLimit,
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
			},
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MinReplicas: new(int32(3)),
				MaxReplicas: new(int32(10)),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			cfg.EnvoyGateway.RateLimit = tc.rateLimit

			cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
				Type: egv1a1.ProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
					EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
						RateLimitDeployment: tc.deploy,
						RateLimitHpa:        tc.hpa,
					},
				},
			}
			r := NewResourceRender(cfg.ControllerNamespace, cfg.EnvoyGateway, ownerReferenceUID)
			dp, err := r.Deployment()
			require.NoError(t, err)
			requireObject[appsv1.Deployment](t, dp, fmt.Sprintf("testdata/deployments/%s.yaml", tc.caseName))
		})
	}
}

func TestHorizontalPodAutoscaler(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cases := []struct {
		caseName            string
		rateLimit           *egv1a1.RateLimit
		rateLimitHpa        *egv1a1.KubernetesHorizontalPodAutoscalerSpec
		rateLimitDeployment *egv1a1.KubernetesDeploymentSpec
	}{
		{
			caseName: "default",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			rateLimitHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{},
		},
		{
			caseName: "custom",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			rateLimitHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MinReplicas: new(int32(5)),
				MaxReplicas: new(int32(10)),
				Metrics: []autoscalingv2.MetricSpec{
					{
						Resource: &autoscalingv2.ResourceMetricSource{
							Name: corev1.ResourceCPU,
							Target: autoscalingv2.MetricTarget{
								Type:               autoscalingv2.UtilizationMetricType,
								AverageUtilization: new(int32(60)),
							},
						},
						Type: autoscalingv2.ResourceMetricSourceType,
					},
					{
						Resource: &autoscalingv2.ResourceMetricSource{
							Name: corev1.ResourceMemory,
							Target: autoscalingv2.MetricTarget{
								Type:               autoscalingv2.UtilizationMetricType,
								AverageUtilization: new(int32(70)),
							},
						},
						Type: autoscalingv2.ResourceMetricSourceType,
					},
				},
			},
		},
		{
			caseName: "with-deployment-name",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			rateLimitHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{},
			rateLimitDeployment: &egv1a1.KubernetesDeploymentSpec{
				Name: new("foo"),
			},
		},
		{
			caseName: "with-name",
			rateLimit: &egv1a1.RateLimit{
				Backend: egv1a1.RateLimitDatabaseBackend{
					Type: egv1a1.RedisBackendType,
					Redis: &egv1a1.RateLimitRedisSettings{
						URL: new("redis.redis.svc:6379"),
					},
				},
			},
			rateLimitHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				Name: new("custom-hpa-name"),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			cfg.EnvoyGateway.RateLimit = tc.rateLimit

			cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
				Type: egv1a1.ProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
					EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
						RateLimitHpa:        tc.rateLimitHpa,
						RateLimitDeployment: tc.rateLimitDeployment,
					},
				},
			}
			r := NewResourceRender(cfg.ControllerNamespace, cfg.EnvoyGateway, ownerReferenceUID)
			hpa, err := r.HorizontalPodAutoscaler()
			require.NoError(t, err)

			requireObject[autoscalingv2.HorizontalPodAutoscaler](t, hpa, fmt.Sprintf("testdata/hpa/%s.yaml", tc.caseName))
		})
	}
}

func loadObject[T any](filename string) (*T, error) {
	obj := new(T)
	data, err := os.ReadFile(filename)
	if err != nil {
		return obj, err
	}

	_ = yaml.Unmarshal(data, obj)
	return obj, nil
}

func requireObject[ObjectT any](t *testing.T, got *ObjectT, filename string) {
	if test.OverrideTestData() {
		cmYAML, err := yaml.Marshal(got)
		require.NoError(t, err)
		// nolint:gosec
		err = os.WriteFile(filename, cmYAML, 0o644)
		require.NoError(t, err)
		return
	}

	expected, err := loadObject[ObjectT](filename)
	require.NoError(t, err)
	require.Equal(t, expected, got)
}

func TestGetServiceURL(t *testing.T) {
	got := GetServiceURL("envoy-gateway-system", "example-cluster.local")
	require.Equal(t, "grpc://envoy-ratelimit.envoy-gateway-system.svc.example-cluster.local:8081", got)
}

func TestValidateRedisURLRef(t *testing.T) {
	const ns = "envoy-gateway-system"

	urlRefGW := func(name, key string) *egv1a1.EnvoyGateway {
		return &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				RateLimit: &egv1a1.RateLimit{
					Backend: egv1a1.RateLimitDatabaseBackend{
						Type: egv1a1.RedisBackendType,
						Redis: &egv1a1.RateLimitRedisSettings{
							URLRef: &egv1a1.RedisURLSource{
								SecretKeyRef: &corev1.SecretKeySelector{
									LocalObjectReference: corev1.LocalObjectReference{Name: name},
									Key:                  key,
								},
							},
						},
					},
				},
			},
		}
	}

	cases := []struct {
		name       string
		secretData map[string][]byte
		refName    string
		refKey     string
		expectErr  bool
	}{
		{name: "secret and key present", secretData: map[string][]byte{"REDIS_ENDPOINT": []byte("redis.redis.svc:6379")}, refName: "redis-conn", refKey: "REDIS_ENDPOINT", expectErr: false},
		{name: "comma-delimited value", secretData: map[string][]byte{"REDIS_ENDPOINT": []byte("a.redis.svc:6379,b.redis.svc:6379")}, refName: "redis-conn", refKey: "REDIS_ENDPOINT", expectErr: false},
		// Non-blocking: the Secret/key may be provisioned after the config; the kubelet resolves it.
		{name: "secret not yet created", secretData: map[string][]byte{"REDIS_ENDPOINT": []byte("redis.redis.svc:6379")}, refName: "absent", refKey: "REDIS_ENDPOINT", expectErr: false},
		{name: "key not yet present", secretData: map[string][]byte{"REDIS_ENDPOINT": []byte("redis.redis.svc:6379")}, refName: "redis-conn", refKey: "WRONG_KEY", expectErr: false},
		// Blocking: a present-but-invalid value is a misconfiguration, caught before rollout.
		{name: "empty value", secretData: map[string][]byte{"REDIS_ENDPOINT": []byte("")}, refName: "redis-conn", refKey: "REDIS_ENDPOINT", expectErr: true},
		{name: "malformed value", secretData: map[string][]byte{"REDIS_ENDPOINT": []byte(":foo")}, refName: "redis-conn", refKey: "REDIS_ENDPOINT", expectErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			existing := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "redis-conn", Namespace: ns},
				Data:       tc.secretData,
			}
			c := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
			err := Validate(context.Background(), c, urlRefGW(tc.refName, tc.refKey), ns)
			if tc.expectErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateRedisSettings(t *testing.T) {
	const ns = "envoy-gateway-system"

	redisGW := func(redis *egv1a1.RateLimitRedisSettings) *egv1a1.EnvoyGateway {
		return &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				RateLimit: &egv1a1.RateLimit{
					Backend: egv1a1.RateLimitDatabaseBackend{
						Type:  egv1a1.RedisBackendType,
						Redis: redis,
					},
				},
			},
		}
	}

	t.Run("nil redis settings", func(t *testing.T) {
		c := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).Build()
		require.NoError(t, Validate(context.Background(), c, redisGW(nil), ns))
	})

	t.Run("urlRef secret get error", func(t *testing.T) {
		c := fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return errors.New("api server unavailable")
				},
			}).
			Build()
		err := Validate(context.Background(), c, redisGW(&egv1a1.RateLimitRedisSettings{
			URLRef: &egv1a1.RedisURLSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: "redis-conn"},
					Key:                  "REDIS_ENDPOINT",
				},
			},
		}), ns)
		require.ErrorContains(t, err, "failed to get Secret")
	})

	t.Run("tls certificateRef", func(t *testing.T) {
		certSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "redis-cert", Namespace: ns},
			Type:       corev1.SecretTypeTLS,
			Data:       map[string][]byte{"tls.crt": []byte("cert"), "tls.key": []byte("key")},
		}
		c := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(certSecret).Build()
		require.NoError(t, Validate(context.Background(), c, redisGW(&egv1a1.RateLimitRedisSettings{
			URL: new("redis.redis.svc:6379"),
			TLS: &egv1a1.RedisTLSSettings{
				CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-cert"},
			},
		}), ns))
	})
}
