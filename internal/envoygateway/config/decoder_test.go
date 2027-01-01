// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package config

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
)

var inPath = "./testdata/decoder/in/"

func TestDecode(t *testing.T) {
	testCases := []struct {
		in     string
		out    *egv1a1.EnvoyGateway
		expect bool
	}{
		{
			in: inPath + "kube-provider.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-controller-name.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
				},
			},
			expect: true,
		},
		{
			in: inPath + "provider-with-gateway.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
				},
			},
			expect: true,
		},
		{
			in: inPath + "provider-mixing-gateway.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-mixing-provider.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
				},
			},
			expect: true,
		},
		{
			in: inPath + "provider-mixing-gateway.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Gateway:  apihelpers.DefaultGateway(),
				},
			},
			expect: false,
		},
		{
			in: inPath + "gateway-mixing-provider.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Gateway:  apihelpers.DefaultGateway(),
				},
			},
			expect: false,
		},
		{
			in: inPath + "gateway-ratelimit.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
								RateLimitDeployment: &egv1a1.KubernetesDeploymentSpec{
									Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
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
										Image:     new("envoyproxy/ratelimit:latest"),
										Resources: apihelpers.DefaultResourceRequirements(),
										SecurityContext: &corev1.SecurityContext{
											RunAsUser:                new(int64(2000)),
											AllowPrivilegeEscalation: new(false),
										},
									},
									Pod: &egv1a1.KubernetesPodSpec{
										Annotations: map[string]string{
											"key1": "val1",
											"key2": "val2",
										},
										SecurityContext: &corev1.PodSecurityContext{
											RunAsUser:           new(int64(1000)),
											RunAsGroup:          new(int64(3000)),
											FSGroup:             new(int64(2000)),
											FSGroupChangePolicy: func(s corev1.PodFSGroupChangePolicy) *corev1.PodFSGroupChangePolicy { return &s }(corev1.FSGroupChangeOnRootMismatch),
										},
									},
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimit{
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type: egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{
								URL: new("localhost:6379"),
								TLS: &egv1a1.RedisTLSSettings{
									CertificateRef: &gwapiv1.SecretObjectReference{
										Name: "ratelimit-cert",
									},
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-ratelimit-serviceaccount.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
								RateLimitServiceAccount: &egv1a1.KubernetesServiceAccountSpec{
									Name: new("ratelimit-workload-identity"),
									Annotations: map[string]string{
										"iam.gke.io/gcp-service-account": "ratelimit@my-project.iam.gserviceaccount.com",
									},
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimit{
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type: egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{
								URL: new("localhost:6379"),
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-global-ratelimit.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Gateway:  apihelpers.DefaultGateway(),
					RateLimit: &egv1a1.RateLimit{
						Timeout:    new(gwapiv1.Duration("10ms")),
						FailClosed: true,
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type: egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{
								URL: new("localhost:6379"),
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-logging.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
					},
					Gateway: apihelpers.DefaultGateway(),
					Logging: &egv1a1.EnvoyGatewayLogging{
						Level: map[egv1a1.EnvoyGatewayLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentGatewayDefault: egv1a1.LogLevelInfo,
						},
					},
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-ns-watch.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Watch: &egv1a1.KubernetesWatchMode{
									Type: egv1a1.KubernetesWatchModeTypeNamespaces,
									Namespaces: []string{
										"ns-a",
										"ns-b",
									},
								},
							},
						},
					},
					Gateway: apihelpers.DefaultGateway(),
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-nsselector-watch.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Watch: &egv1a1.KubernetesWatchMode{
									Type: egv1a1.KubernetesWatchModeTypeNamespaceSelector,
									NamespaceSelector: &metav1.LabelSelector{
										MatchLabels: map[string]string{"label-a": "foo"},
										MatchExpressions: []metav1.LabelSelectorRequirement{
											{
												Key:      "tier",
												Operator: metav1.LabelSelectorOpIn,
												Values:   []string{"cache"},
											},
											{
												Key:      "environment",
												Operator: metav1.LabelSelectorOpNotIn,
												Values:   []string{"dev"},
											},
										},
									},
								},
							},
						},
					},
					Gateway: apihelpers.DefaultGateway(),
				},
			},
			expect: true,
		},
		{
			in:     inPath + "invalid-gateway-logging.yaml",
			expect: false,
		},
		{
			in:     inPath + "no-api-version.yaml",
			expect: false,
		},
		{
			in:     inPath + "no-kind.yaml",
			expect: false,
		},
		{
			in:     "/non/existent/config.yaml",
			expect: false,
		},
		{
			in:     inPath + "invalid-gateway-group.yaml",
			expect: false,
		},
		{
			in:     inPath + "invalid-gateway-kind.yaml",
			expect: false,
		},
		{
			in:     inPath + "invalid-gateway-version.yaml",
			expect: false,
		},
		{
			in: inPath + "gateway-leaderelection.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								LeaderElection: &egv1a1.LeaderElection{
									Disable:       new(true),
									LeaseDuration: new(gwapiv1.Duration("1s")),
									RenewDeadline: new(gwapiv1.Duration("2s")),
									RetryPeriod:   new(gwapiv1.Duration("3s")),
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-k8s-client-ratelimit.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Client: &egv1a1.KubernetesClient{
									RateLimit: &egv1a1.KubernetesClientRateLimit{
										QPS:   new(int32(500)),
										Burst: new(int32(1000)),
									},
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			in: inPath + "gateway-disable-envoy-proxy-patch.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					RuntimeFlags: &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}},
				},
			},
			expect: true,
		},
		{
			in: inPath + "standalone-extension-server.yaml",
			out: &egv1a1.EnvoyGateway{
				TypeMeta: metav1.TypeMeta{
					Kind:       egv1a1.KindEnvoyGateway,
					APIVersion: egv1a1.GroupVersion.String(),
				},
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: egv1a1.ResourceProviderTypeFile,
								File: &egv1a1.EnvoyGatewayFileResourceProvider{
									Paths: []string{
										"/tmp/envoy-gateway-test",
									},
								},
							},
							Infrastructure: &egv1a1.EnvoyGatewayInfrastructureProvider{
								Type: egv1a1.InfrastructureProviderTypeHost,
								Host: &egv1a1.EnvoyGatewayHostInfrastructureProvider{},
							},
						},
					},
					Logging: apihelpers.DefaultEnvoyGatewayLogging(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "gateway.example.io",
								Version: "v1alpha1",
								Kind:    "CustomRouteFilterResource",
							},
						},
						BackendResources: []egv1a1.GroupVersionKind{
							{
								Group:   "storage.example.io",
								Version: "v1",
								Kind:    "S3Bucket",
							},
						},
						PolicyResources: []egv1a1.GroupVersionKind{
							{
								Group:   "gateway.example.io",
								Version: "v1alpha1",
								Kind:    "ExampleExtPolicy",
							},
						},
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSHTTPListener,
									egv1a1.XDSRoute,
									egv1a1.XDSVirtualHost,
									egv1a1.XDSCluster,
									egv1a1.XDSTranslation,
								},
							},
						},
						Service: &egv1a1.ExtensionService{
							BackendEndpoint: egv1a1.BackendEndpoint{
								FQDN: &egv1a1.FQDNEndpoint{
									Hostname: "127.0.0.1",
									Port:     5005,
								},
							},
						},
					},
					ExtensionAPIs: &egv1a1.ExtensionAPISettings{
						EnableBackend:          true,
						EnableEnvoyPatchPolicy: false,
					},
					RuntimeFlags: &egv1a1.RuntimeFlags{
						Enabled: []egv1a1.RuntimeFlag{
							"XDSNameSchemeV2",
						},
						Disabled: []egv1a1.RuntimeFlag{
							"EndpointSliceIndex",
						},
					},
				},
			},
			expect: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.in, func(t *testing.T) {
			eg, err := Decode(tc.in)
			if tc.expect {
				require.NoError(t, err)
				require.Equal(t, tc.out, eg)
			} else {
				require.True(t, !reflect.DeepEqual(tc.out, eg) || err != nil)
			}
		})
	}
}
