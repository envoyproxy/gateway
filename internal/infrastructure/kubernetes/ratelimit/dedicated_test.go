// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ratelimit

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/common"
	"github.com/envoyproxy/gateway/internal/ir"
)

const (
	testControllerNamespace = "envoy-gateway-system"
	testDNSDomain           = "cluster.local"
)

func dedicatedTestInfra(namespace string) *ir.RateLimitInfra {
	return &ir.RateLimitInfra{
		GatewayNamespace: "team-a",
		GatewayName:      "gw",
		Namespace:        namespace,
		Config: &egv1a1.RateLimit{
			Backend: egv1a1.RateLimitDatabaseBackend{
				Type: egv1a1.RedisBackendType,
				Redis: &egv1a1.RateLimitRedisSettings{
					URL: new("redis.team-a.svc:6379"),
				},
			},
		},
	}
}

func envValue(t *testing.T, d *appsv1.Deployment, name string) *corev1.EnvVar {
	t.Helper()
	for ci := range d.Spec.Template.Spec.Containers {
		env := d.Spec.Template.Spec.Containers[ci].Env
		for i := range env {
			if env[i].Name == name {
				return &env[i]
			}
		}
	}
	return nil
}

func TestDedicatedRender(t *testing.T) {
	id := scope.GatewayIdentity(types.NamespacedName{Namespace: "team-a", Name: "gw"})

	cases := []struct {
		caseName string
		infra    func() *ir.RateLimitInfra
		eg       *egv1a1.EnvoyGateway
		uid      types.UID
		template DedicatedTemplate
	}{
		{
			// Default mode: the pod reads the Redis URL Secret directly in the controller namespace.
			caseName: "default-mode-url-ref",
			infra: func() *ir.RateLimitInfra {
				rl := dedicatedTestInfra(testControllerNamespace)
				rl.Config.Backend.Redis = &egv1a1.RateLimitRedisSettings{
					URLRef: &egv1a1.RedisURLSource{SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: "team-a-redis"},
						Key:                  "url",
					}},
				}
				rl.Config.Timeout = new(gwapiv1.Duration("50ms"))
				rl.Credentials = []*ir.RateLimitCredential{{
					Purpose:         ir.RateLimitCredentialRedisURL,
					SecretNamespace: testControllerNamespace,
					SecretName:      "team-a-redis",
					Keys:            []string{"url"},
					State:           ir.RateLimitCredentialValid,
				}}
				return rl
			},
			template: DedicatedTemplate{
				RedisURL:           &SecretMount{SecretName: "team-a-redis", Keys: []string{"url"}, Version: "cred-v1"},
				CertificateVersion: "cert-v1",
			},
		},
		{
			// Gateway namespace mode with a literal Redis URL, workload settings and owner references.
			caseName: "gateway-namespace-mode-url",
			infra: func() *ir.RateLimitInfra {
				rl := dedicatedTestInfra("team-a")
				rl.OwnerReference = &ir.ResourceMetadata{Kind: "Gateway", Name: "gw"}
				rl.Deployment = &egv1a1.KubernetesDeploymentSpec{
					Name:     new("ignored"),
					Replicas: new(int32(3)),
				}
				rl.HPA = &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
					Name:        new("ignored"),
					MinReplicas: new(int32(2)),
					MaxReplicas: new(int32(5)),
				}
				rl.PDB = &egv1a1.KubernetesPodDisruptionBudgetSpec{
					Name:         new("ignored"),
					MinAvailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
				}
				return rl
			},
			uid:      "gateway-uid",
			template: DedicatedTemplate{CertificateVersion: "cert-v1"},
		},
		{
			// Redis TLS client certificate read directly from the RLS namespace.
			caseName: "redis-tls-direct",
			infra: func() *ir.RateLimitInfra {
				rl := dedicatedTestInfra("team-a")
				rl.Config.Backend.Redis.TLS = &egv1a1.RedisTLSSettings{
					CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-client"},
				}
				rl.Config.Telemetry = &egv1a1.RateLimitTelemetry{
					Metrics: &egv1a1.RateLimitMetrics{Prometheus: &egv1a1.RateLimitMetricsPrometheusProvider{Disable: true}},
					Tracing: &egv1a1.RateLimitTracing{
						SamplingRate: new(uint32(50)),
						Provider:     &egv1a1.RateLimitTracingProvider{URL: "otel-collector.monitoring.svc:4318"},
					},
				}
				rl.Credentials = []*ir.RateLimitCredential{{
					Purpose:         ir.RateLimitCredentialRedisTLS,
					SecretNamespace: "team-a",
					SecretName:      "redis-client",
					Keys:            []string{"tls.crt", "tls.key"},
					State:           ir.RateLimitCredentialValid,
				}}
				return rl
			},
			template: DedicatedTemplate{
				RedisTLS:           &SecretMount{SecretName: "redis-client", Keys: []string{"tls.crt", "tls.key"}, Version: "cred-v1"},
				CertificateVersion: "cert-v1",
			},
		},
		{
			// A Redis TLS client certificate without a usable Secret: new pods wait for a key that
			// never exists.
			caseName: "redis-tls-unavailable",
			infra: func() *ir.RateLimitInfra {
				rl := dedicatedTestInfra("team-a")
				rl.Config.Backend.Redis.TLS = &egv1a1.RedisTLSSettings{
					CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-client"},
				}
				rl.Credentials = []*ir.RateLimitCredential{{
					Purpose:         ir.RateLimitCredentialRedisTLS,
					SecretNamespace: "team-a",
					SecretName:      "redis-client",
					Keys:            []string{"tls.crt", "tls.key"},
					State:           ir.RateLimitCredentialInvalid,
				}}
				return rl
			},
			template: DedicatedTemplate{CertificateVersion: "cert-v1"},
		},
		{
			// The image and pull secrets are inherited from the shared RLS settings, without
			// EnvoyGateway.rateLimit; other settings and the shared patch are not.
			caseName: "inherit-image-settings",
			infra:    func() *ir.RateLimitInfra { return dedicatedTestInfra(testControllerNamespace) },
			eg: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				Provider: &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						RateLimitDeployment: &egv1a1.KubernetesDeploymentSpec{
							Replicas:  new(int32(7)),
							Container: &egv1a1.KubernetesContainerSpec{Image: new("registry.example.com/ratelimit:v1")},
							Pod: &egv1a1.KubernetesPodSpec{
								ImagePullSecrets: []corev1.LocalObjectReference{{Name: "regcred"}},
								NodeSelector:     map[string]string{"not": "inherited"},
							},
							Patch: &egv1a1.KubernetesPatchSpec{
								Type: new(egv1a1.StrategicMerge),
								Value: apiextensionsv1.JSON{
									Raw: []byte(`{"spec":{"template":{"spec":{"containers":[{"name":"envoy-ratelimit","imagePullPolicy":"Always"}]}}}}`),
								},
							},
						},
					},
				},
			}},
		},
		{
			// The patch is ignored when the EnvoyProxyPatch runtime flag is disabled.
			caseName: "patch-disabled",
			infra: func() *ir.RateLimitInfra {
				rl := dedicatedTestInfra(testControllerNamespace)
				rl.Deployment = &egv1a1.KubernetesDeploymentSpec{
					Container: &egv1a1.KubernetesContainerSpec{Image: new("custom/ratelimit:v2")},
					Patch: &egv1a1.KubernetesPatchSpec{
						Type:  new(egv1a1.StrategicMerge),
						Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":{"hostNetwork":true}}}}`)},
					},
				}
				return rl
			},
			eg: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				RuntimeFlags: &egv1a1.RuntimeFlags{Disabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}},
			}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			eg := tc.eg
			if eg == nil {
				eg = &egv1a1.EnvoyGateway{}
			}
			rl := tc.infra()
			r := NewDedicatedResourceRender(&DedicatedOptions{
				Infra:               rl,
				EnvoyGateway:        eg,
				ControllerNamespace: testControllerNamespace,
				DNSDomain:           testDNSDomain,
				GatewayUID:          tc.uid,
				Template:            tc.template,
			})

			require.Equal(t, id.ResourceName(), r.Name())
			require.Equal(t, rl.Namespace, r.Namespace())

			var wantOwners []metav1.OwnerReference
			if rl.OwnerReference != nil {
				wantOwners = []metav1.OwnerReference{{
					APIVersion: "gateway.networking.k8s.io/v1",
					Kind:       "Gateway",
					Name:       "gw",
					UID:        tc.uid,
				}}
			}

			deploy, err := r.Deployment()
			require.NoError(t, err)
			requireObject(t, deploy, fmt.Sprintf("testdata/dedicated/%s/deployment.yaml", tc.caseName))
			require.Equal(t, id.ResourceName(), deploy.Name)
			require.Equal(t, rl.Namespace, deploy.Namespace)
			require.Equal(t, id.Labels(), deploy.Labels)
			require.Equal(t, id.Labels(), deploy.Spec.Selector.MatchLabels)
			for k, v := range id.Labels() {
				require.Equal(t, v, deploy.Spec.Template.Labels[k])
			}
			require.Equal(t, wantOwners, deploy.OwnerReferences)
			require.Equal(t, id.ResourceName(), deploy.Spec.Template.Spec.ServiceAccountName)
			require.Equal(t, id.CacheKeyPrefix(), envValue(t, deploy, CacheKeyPrefixEnvVar).Value)
			require.Equal(t, "envoy-gateway.envoy-gateway-system.svc.cluster.local:18001",
				envValue(t, deploy, ConfigGrpcXdsServerURLEnvVar).Value)
			require.Equal(t, id.NodeID(), envValue(t, deploy, ConfigGrpcXdsNodeIDEnvVar).Value)
			require.Equal(t, id.ServiceFQDN(rl.Namespace, testDNSDomain), envValue(t, deploy, GRPCClientTLSSANEnvVar).Value)
			require.Equal(t, "/certs/ca.crt", envValue(t, deploy, GRPCClientTLSCACertEnvVar).Value)
			for _, v := range deploy.Spec.Template.Spec.Volumes {
				if v.Secret != nil {
					require.NotEqual(t, "envoy-rate-limit", v.Secret.SecretName)
				}
				if v.ConfigMap != nil {
					require.NotEqual(t, "statsd-exporter-config", v.ConfigMap.Name)
				}
			}

			svc, err := r.Service()
			require.NoError(t, err)
			requireObject(t, svc, fmt.Sprintf("testdata/dedicated/%s/service.yaml", tc.caseName))
			require.Equal(t, id.Labels(), svc.Spec.Selector)
			require.Equal(t, wantOwners, svc.OwnerReferences)

			sa, err := r.ServiceAccount()
			require.NoError(t, err)
			requireObject(t, sa, fmt.Sprintf("testdata/dedicated/%s/serviceaccount.yaml", tc.caseName))
			require.Equal(t, wantOwners, sa.OwnerReferences)

			cm, err := r.ConfigMap("")
			require.NoError(t, err)
			if cm != nil {
				requireObject(t, cm, fmt.Sprintf("testdata/dedicated/%s/configmap.yaml", tc.caseName))
				require.Equal(t, id.StatsdConfigMapName(), cm.Name)
				require.Equal(t, wantOwners, cm.OwnerReferences)
			}

			hpa, err := r.HorizontalPodAutoscaler()
			require.NoError(t, err)
			if hpa != nil {
				requireObject(t, hpa, fmt.Sprintf("testdata/dedicated/%s/hpa.yaml", tc.caseName))
				require.Equal(t, id.ResourceName(), hpa.Name)
				require.Equal(t, id.ResourceName(), hpa.Spec.ScaleTargetRef.Name)
				require.Equal(t, wantOwners, hpa.OwnerReferences)
				require.Nil(t, deploy.Spec.Replicas)
			}

			pdb, err := r.PodDisruptionBudget()
			require.NoError(t, err)
			if pdb != nil {
				requireObject(t, pdb, fmt.Sprintf("testdata/dedicated/%s/pdb.yaml", tc.caseName))
				require.Equal(t, id.ResourceName(), pdb.Name)
				require.Equal(t, id.Labels(), pdb.Spec.Selector.MatchLabels)
				require.Equal(t, wantOwners, pdb.OwnerReferences)
			}

			ds, err := r.DaemonSet()
			require.NoError(t, err)
			require.Nil(t, ds)
		})
	}
}

func TestDedicatedInitContainers(t *testing.T) {
	rl := dedicatedTestInfra(testControllerNamespace)
	initContainers := []corev1.Container{{
		Name:    "prepare",
		Image:   "busybox:1.37",
		Command: []string{"true"},
	}}
	rl.Deployment = &egv1a1.KubernetesDeploymentSpec{InitContainers: initContainers}

	eg := &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
		RuntimeFlags: &egv1a1.RuntimeFlags{Disabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}},
	}}
	d, err := NewDedicatedResourceRender(&DedicatedOptions{Infra: rl, EnvoyGateway: eg}).Deployment()
	require.NoError(t, err)
	require.Equal(t, initContainers, d.Spec.Template.Spec.InitContainers)
}

func TestDedicatedControllerResources(t *testing.T) {
	newOptions := func() DedicatedOptions {
		return DedicatedOptions{
			Infra:               dedicatedTestInfra(testControllerNamespace),
			ControllerNamespace: testControllerNamespace,
			ControllerResources: common.ControllerResources{Name: "envoy-gateway", FullName: "eg"},
		}
	}
	t.Run("init container with patching disabled", func(t *testing.T) {
		opts := newOptions()
		opts.EnvoyGateway = &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
			RuntimeFlags: &egv1a1.RuntimeFlags{Disabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}},
		}}
		opts.Infra.Deployment = &egv1a1.KubernetesDeploymentSpec{InitContainers: []corev1.Container{{
			Name: "prepare",
			Env: []corev1.EnvVar{{
				Name: "SETTING",
				ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: opts.ControllerResources.Name},
					Key:                  "setting",
				}},
			}},
		}}}
		_, err := NewDedicatedResourceRender(&opts).Deployment()
		require.ErrorContains(t, err, "reserved for the Envoy Gateway controller")

		opts.Infra.Namespace = opts.Infra.GatewayNamespace
		_, err = NewDedicatedResourceRender(&opts).Deployment()
		require.NoError(t, err)
	})
	t.Run("patched service account", func(t *testing.T) {
		opts := newOptions()
		opts.Infra.Deployment = &egv1a1.KubernetesDeploymentSpec{Patch: &egv1a1.KubernetesPatchSpec{
			Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":{"serviceAccountName":"eg-certgen"}}}}`)},
		}}
		_, err := NewDedicatedResourceRender(&opts).Deployment()
		require.ErrorContains(t, err, "reserved for the Envoy Gateway controller")
	})
}

func TestDedicatedInheritedImageSettings(t *testing.T) {
	eg := &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
		Provider: &egv1a1.EnvoyGatewayProvider{
			Type: egv1a1.ProviderTypeKubernetes,
			Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
				RateLimitDeployment: &egv1a1.KubernetesDeploymentSpec{
					Container: &egv1a1.KubernetesContainerSpec{Image: new("registry.example.com/ratelimit:v1")},
					Pod:       &egv1a1.KubernetesPodSpec{ImagePullSecrets: []corev1.LocalObjectReference{{Name: "regcred"}}},
				},
			},
		},
	}}

	t.Run("overridden by the Gateway", func(t *testing.T) {
		rl := dedicatedTestInfra(testControllerNamespace)
		rl.Deployment = &egv1a1.KubernetesDeploymentSpec{
			Container: &egv1a1.KubernetesContainerSpec{Image: new("team-a/ratelimit:v2")},
			Pod:       &egv1a1.KubernetesPodSpec{ImagePullSecrets: []corev1.LocalObjectReference{{Name: "team-a-cred"}}},
		}
		d, err := NewDedicatedResourceRender(&DedicatedOptions{Infra: rl, EnvoyGateway: eg}).Deployment()
		require.NoError(t, err)
		require.Equal(t, "team-a/ratelimit:v2", d.Spec.Template.Spec.Containers[0].Image)
		require.Equal(t, []corev1.LocalObjectReference{{Name: "team-a-cred"}}, d.Spec.Template.Spec.ImagePullSecrets)
		require.Equal(t, corev1.PullIfNotPresent, d.Spec.Template.Spec.Containers[0].ImagePullPolicy)
	})

	t.Run("compiled default without shared settings", func(t *testing.T) {
		d, err := NewDedicatedResourceRender(&DedicatedOptions{
			Infra:        dedicatedTestInfra(testControllerNamespace),
			EnvoyGateway: &egv1a1.EnvoyGateway{},
		}).Deployment()
		require.NoError(t, err)
		require.Equal(t, egv1a1.DefaultRateLimitImage, d.Spec.Template.Spec.Containers[0].Image)
		require.Empty(t, d.Spec.Template.Spec.ImagePullSecrets)
	})

	t.Run("repository override uses the built-in tag", func(t *testing.T) {
		rl := dedicatedTestInfra(testControllerNamespace)
		rl.Deployment = &egv1a1.KubernetesDeploymentSpec{
			Container: &egv1a1.KubernetesContainerSpec{ImageRepository: new("mirror.example.com:5000/ratelimit")},
		}
		d, err := NewDedicatedResourceRender(&DedicatedOptions{Infra: rl, EnvoyGateway: eg}).Deployment()
		require.NoError(t, err)
		require.Equal(t, "mirror.example.com:5000/ratelimit:master", d.Spec.Template.Spec.Containers[0].Image)
	})
}

func TestDedicatedOwnedSecret(t *testing.T) {
	// Default mode: no owner, like the other RLS resources.
	r := NewDedicatedResourceRender(&DedicatedOptions{Infra: dedicatedTestInfra(testControllerNamespace)})
	s := r.OwnedSecret("x", map[string][]byte{"k": []byte("v")})
	require.Empty(t, s.OwnerReferences)
	require.Equal(t, r.Identity().Labels(), s.Labels)
	require.Equal(t, testControllerNamespace, s.Namespace)
	require.Equal(t, map[string][]byte{"k": []byte("v")}, s.Data)

	// Gateway namespace mode: owned by the Gateway, like the other RLS resources.
	infra := dedicatedTestInfra("team-a")
	infra.OwnerReference = &ir.ResourceMetadata{Kind: "Gateway", Name: "gw"}
	r = NewDedicatedResourceRender(&DedicatedOptions{Infra: infra, GatewayUID: "gateway-uid"})
	s = r.OwnedSecret("x", nil)
	require.Equal(t, []metav1.OwnerReference{{
		APIVersion: "gateway.networking.k8s.io/v1",
		Kind:       "Gateway",
		Name:       "gw",
		UID:        "gateway-uid",
	}}, s.OwnerReferences)
	require.Equal(t, "team-a", s.Namespace)
}
