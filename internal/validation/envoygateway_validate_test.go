// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package validation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
)

var (
	TLSSecretKind       = gwapiv1.Kind("Secret")
	TLSUnrecognizedKind = gwapiv1.Kind("Unrecognized")
)

func TestValidateEnvoyGateway(t *testing.T) {
	eg := apihelpers.DefaultEnvoyGateway()

	testCases := []struct {
		name   string
		eg     *egv1a1.EnvoyGateway
		expect bool
	}{
		{
			name:   "default",
			eg:     eg,
			expect: true,
		},
		{
			name:   "unspecified envoy gateway",
			eg:     nil,
			expect: false,
		},
		{
			name: "unspecified gateway",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
				},
			},
			expect: false,
		},
		{
			name: "unspecified provider",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
				},
			},
			expect: false,
		},
		{
			name: "empty gateway controllerName",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  &egv1a1.Gateway{ControllerName: ""},
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
				},
			},
			expect: false,
		},
		{
			name: "nil custom provider",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type:   egv1a1.ProviderTypeCustom,
						Custom: nil,
					},
				},
			},
			expect: false,
		},
		{
			name: "empty custom provider",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type:   egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{},
					},
				},
			},
			expect: false,
		},
		{
			name: "custom provider with file resource provider and host infra provider",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: egv1a1.ResourceProviderTypeFile,
								File: &egv1a1.EnvoyGatewayFileResourceProvider{
									Paths: []string{"foo", "bar"},
								},
							},
							Infrastructure: &egv1a1.EnvoyGatewayInfrastructureProvider{
								Type: egv1a1.InfrastructureProviderTypeHost,
								Host: &egv1a1.EnvoyGatewayHostInfrastructureProvider{},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "custom provider with file provider and k8s infra provider",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: egv1a1.ResourceProviderTypeFile,
								File: &egv1a1.EnvoyGatewayFileResourceProvider{
									Paths: []string{"foo", "bar"},
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "custom provider with unsupported resource provider",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: "foobar",
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "custom provider with file provider but no file struct",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: egv1a1.ResourceProviderTypeFile,
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "custom provider with file provider and host infra provider but no host struct",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: egv1a1.ResourceProviderTypeFile,
								File: &egv1a1.EnvoyGatewayFileResourceProvider{
									Paths: []string{"a", "b"},
								},
							},
							Infrastructure: &egv1a1.EnvoyGatewayInfrastructureProvider{
								Type: egv1a1.InfrastructureProviderTypeHost,
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "custom provider with file provider and unsupported infra provider",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: egv1a1.ResourceProviderTypeFile,
								File: &egv1a1.EnvoyGatewayFileResourceProvider{
									Paths: []string{"a", "b"},
								},
							},
							Infrastructure: &egv1a1.EnvoyGatewayInfrastructureProvider{
								Type: "foobar",
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "custom provider with file provider and host infra provider but no paths assign in resource",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeCustom,
						Custom: &egv1a1.EnvoyGatewayCustomProvider{
							Resource: egv1a1.EnvoyGatewayResourceProvider{
								Type: egv1a1.ResourceProviderTypeFile,
								File: &egv1a1.EnvoyGatewayFileResourceProvider{},
							},
							Infrastructure: &egv1a1.EnvoyGatewayInfrastructureProvider{
								Type: egv1a1.InfrastructureProviderTypeHost,
								Host: &egv1a1.EnvoyGatewayHostInfrastructureProvider{},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "empty ratelimit",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:   apihelpers.DefaultGateway(),
					Provider:  apihelpers.DefaultEnvoyGatewayProvider(),
					RateLimit: &egv1a1.RateLimit{},
				},
			},
			expect: false,
		},
		{
			name: "empty ratelimit redis setting",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					RateLimit: &egv1a1.RateLimit{
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type:  egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "unknown ratelimit redis url format",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					RateLimit: &egv1a1.RateLimit{
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type: egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{
								URL: new(":foo"),
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "happy ratelimit redis settings",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					RateLimit: &egv1a1.RateLimit{
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type: egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{
								URL: new("localhost:6376"),
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "happy ratelimit redis sentinel settings",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					RateLimit: &egv1a1.RateLimit{
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type: egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{
								URL: new("primary_.-,node-0:26379,node-1:26379"),
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "happy ratelimit redis cluster settings",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					RateLimit: &egv1a1.RateLimit{
						Backend: egv1a1.RateLimitDatabaseBackend{
							Type: egv1a1.RedisBackendType,
							Redis: &egv1a1.RateLimitRedisSettings{
								URL: new("node-0:6376,node-1:6376,node-2:6376"),
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "happy extension settings",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Pre: []egv1a1.XDSTranslatorHook{},
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSHTTPListener,
									egv1a1.XDSTranslation,
									egv1a1.XDSRoute,
									egv1a1.XDSVirtualHost,
								},
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.extension",
							Port: 80,
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "extension certificate resources with the Secret hook",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						SecretResources: []egv1a1.GroupVersionKind{
							{
								Group:   "cert.example.io",
								Version: "v1alpha1",
								Kind:    "ExampleCertificate",
							},
						},
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSSecret,
								},
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.extension",
							Port: 80,
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "extension certificate resources without the Secret hook",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						SecretResources: []egv1a1.GroupVersionKind{
							{
								Group:   "cert.example.io",
								Version: "v1alpha1",
								Kind:    "ExampleCertificate",
							},
						},
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSHTTPListener,
								},
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.extension",
							Port: 80,
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "happy extension settings tls",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Pre: []egv1a1.XDSTranslatorHook{},
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSHTTPListener,
									egv1a1.XDSTranslation,
									egv1a1.XDSRoute,
									egv1a1.XDSVirtualHost,
								},
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.extension",
							Port: 443,
							TLS: &egv1a1.ExtensionTLS{
								CertificateRef: gwapiv1.SecretObjectReference{
									Kind: &TLSSecretKind,
									Name: gwapiv1.ObjectName("certificate"),
								},
								ClientCertificateRef: &gwapiv1.SecretObjectReference{
									Kind: &TLSSecretKind,
									Name: gwapiv1.ObjectName("client-certificate"),
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "happy extension settings no resources",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Pre: []egv1a1.XDSTranslatorHook{},
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSHTTPListener,
									egv1a1.XDSTranslation,
									egv1a1.XDSRoute,
									egv1a1.XDSVirtualHost,
								},
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.extension",
							Port: 443,
							TLS: &egv1a1.ExtensionTLS{
								CertificateRef: gwapiv1.SecretObjectReference{
									Kind: &TLSSecretKind,
									Name: gwapiv1.ObjectName("certificate"),
								},
								ClientCertificateRef: &gwapiv1.SecretObjectReference{
									Kind: &TLSSecretKind,
									Name: gwapiv1.ObjectName("client-certificate"),
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "unknown TLS certificateRef in extension settings",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Pre: []egv1a1.XDSTranslatorHook{},
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSHTTPListener,
									egv1a1.XDSTranslation,
									egv1a1.XDSRoute,
									egv1a1.XDSVirtualHost,
								},
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.extension",
							Port: 8080,
							TLS: &egv1a1.ExtensionTLS{
								CertificateRef: gwapiv1.SecretObjectReference{
									Kind: &TLSUnrecognizedKind,
									Name: gwapiv1.ObjectName("certificate"),
								},
								ClientCertificateRef: &gwapiv1.SecretObjectReference{
									Kind: &TLSSecretKind,
									Name: gwapiv1.ObjectName("client-certificate"),
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "empty service in extension settings",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Pre: []egv1a1.XDSTranslatorHook{},
								Post: []egv1a1.XDSTranslatorHook{
									egv1a1.XDSHTTPListener,
									egv1a1.XDSTranslation,
									egv1a1.XDSRoute,
									egv1a1.XDSVirtualHost,
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "empty hooks in extension settings",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.extension",
							Port: 8080,
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "valid gateway logging level info",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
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
			name: "valid gateway logging level warn",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Logging: &egv1a1.EnvoyGatewayLogging{
						Level: map[egv1a1.EnvoyGatewayLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentGatewayDefault: egv1a1.LogLevelWarn,
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "valid gateway logging level error",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Logging: &egv1a1.EnvoyGatewayLogging{
						Level: map[egv1a1.EnvoyGatewayLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentGatewayDefault: egv1a1.LogLevelError,
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "valid gateway logging level debug",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Logging: &egv1a1.EnvoyGatewayLogging{
						Level: map[egv1a1.EnvoyGatewayLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentGatewayDefault: egv1a1.LogLevelDebug,
							egv1a1.LogComponentProviderRunner: egv1a1.LogLevelDebug,
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "invalid gateway logging level",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Logging: &egv1a1.EnvoyGatewayLogging{
						Level: map[egv1a1.EnvoyGatewayLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentGatewayDefault: "inffo",
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "valid gateway metrics sink",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Telemetry: &egv1a1.EnvoyGatewayTelemetry{
						Metrics: &egv1a1.EnvoyGatewayMetrics{
							Sinks: []egv1a1.EnvoyGatewayMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.EnvoyGatewayOpenTelemetrySink{
										Host:     "x.x.x.x",
										Port:     4317,
										Protocol: "grpc",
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
			name: "invalid gateway metrics sink",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Telemetry: &egv1a1.EnvoyGatewayTelemetry{
						Metrics: &egv1a1.EnvoyGatewayMetrics{
							Sinks: []egv1a1.EnvoyGatewayMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "valid gateway traces sink",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Telemetry: &egv1a1.EnvoyGatewayTelemetry{
						Traces: &egv1a1.EnvoyGatewayTraces{
							Sink: egv1a1.EnvoyGatewayTraceSink{
								Type: egv1a1.TraceSinkTypeOpenTelemetry,
								OpenTelemetry: &egv1a1.EnvoyGatewayOpenTelemetrySink{
									Host:     "otel-collector.monitoring.svc.cluster.local",
									Protocol: "grpc",
									Port:     4317,
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "invalid gateway traces sink",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					Telemetry: &egv1a1.EnvoyGatewayTelemetry{
						Traces: &egv1a1.EnvoyGatewayTraces{
							Sink: egv1a1.EnvoyGatewayTraceSink{
								Type: egv1a1.TraceSinkTypeOpenTelemetry,
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "invalid gateway watch mode",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Watch: &egv1a1.KubernetesWatchMode{
									Type: "foobar",
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "happy namespaces must be set when watch mode is Namespaces",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Watch: &egv1a1.KubernetesWatchMode{
									Type:       egv1a1.KubernetesWatchModeTypeNamespaces,
									Namespaces: []string{"foo"},
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "fail namespaces is not be set when watch mode is Namespaces",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Watch: &egv1a1.KubernetesWatchMode{
									Type:              egv1a1.KubernetesWatchModeTypeNamespaces,
									NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"foo": ""}},
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "happy namespaceSelector must be set when watch mode is NamespaceSelector",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Watch: &egv1a1.KubernetesWatchMode{
									Type:              egv1a1.KubernetesWatchModeTypeNamespaceSelector,
									NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"foo": ""}},
								},
							},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "fail namespaceSelector is not be set when watch mode is NamespaceSelector",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway: apihelpers.DefaultGateway(),
					Provider: &egv1a1.EnvoyGatewayProvider{
						Type: egv1a1.ProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
							EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
								Watch: &egv1a1.KubernetesWatchMode{
									Type: egv1a1.KubernetesWatchModeTypeNamespaceSelector,
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "no extension server target set",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Service: &egv1a1.ExtensionService{
							Port: 8080,
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "both host and path targets are set for extension server",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Service: &egv1a1.ExtensionService{
							BackendEndpoint: egv1a1.BackendEndpoint{
								FQDN: &egv1a1.FQDNEndpoint{
									Hostname: "foo.example.com",
									Port:     8080,
								},
								Unix: &egv1a1.UnixSocket{
									Path: "/some/path",
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "multiple backend targets are set for extension server",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Service: &egv1a1.ExtensionService{
							BackendEndpoint: egv1a1.BackendEndpoint{
								FQDN: &egv1a1.FQDNEndpoint{
									Hostname: "foo.example.com",
									Port:     8080,
								},
								IP: &egv1a1.IPEndpoint{
									Address: "10.9.8.7",
									Port:    8080,
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "both host and path targets are set for extension server",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Resources: []egv1a1.GroupVersionKind{
							{
								Group:   "foo.example.io",
								Version: "v1alpha1",
								Kind:    "Foo",
							},
						},
						Service: &egv1a1.ExtensionService{
							Host: "foo.example.com",
							Port: 8080,
							BackendEndpoint: egv1a1.BackendEndpoint{
								FQDN: &egv1a1.FQDNEndpoint{
									Hostname: "foo.example.com",
									Port:     8080,
								},
							},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "both extensionManager and extensionManagers set",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManager: &egv1a1.ExtensionManager{
						Hooks: &egv1a1.ExtensionHooks{
							XDSTranslator: &egv1a1.XDSTranslatorHooks{
								Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute},
							},
						},
						Service: &egv1a1.ExtensionService{Host: "foo.extension", Port: 80},
					},
					ExtensionManagers: []egv1a1.ExtensionManager{
						{
							Name: "ext1",
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "bar.extension", Port: 80},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "extensionManagers explicitly empty",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:           apihelpers.DefaultGateway(),
					Provider:          apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManagers: []egv1a1.ExtensionManager{},
				},
			},
			expect: false,
		},
		{
			name: "extensionManagers with duplicate names",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManagers: []egv1a1.ExtensionManager{
						{
							Name: "ext1",
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "foo.extension", Port: 80},
						},
						{
							Name: "ext1",
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "bar.extension", Port: 80},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "extensionManagers registering the same secret kind",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManagers: []egv1a1.ExtensionManager{
						{
							Name:            "ext1",
							SecretResources: []egv1a1.GroupVersionKind{{Group: "example.io", Version: "v1alpha1", Kind: "ExampleCertificate"}},
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSSecret},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "foo.extension", Port: 80},
						},
						{
							Name: "ext2",
							// A different version is still the same group and kind.
							SecretResources: []egv1a1.GroupVersionKind{{Group: "example.io", Version: "v1", Kind: "ExampleCertificate"}},
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSSecret},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "bar.extension", Port: 80},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "extensionManagers registering different secret kinds",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManagers: []egv1a1.ExtensionManager{
						{
							Name:            "ext1",
							SecretResources: []egv1a1.GroupVersionKind{{Group: "example.io", Version: "v1alpha1", Kind: "ExampleCertificate"}},
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSSecret},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "foo.extension", Port: 80},
						},
						{
							Name:            "ext2",
							SecretResources: []egv1a1.GroupVersionKind{{Group: "other.example.io", Version: "v1alpha1", Kind: "ExampleCertificate"}},
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSSecret},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "bar.extension", Port: 80},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "extensionManagers with missing name",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManagers: []egv1a1.ExtensionManager{
						{
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "foo.extension", Port: 80},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "extensionManagers with invalid individual extension manager",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManagers: []egv1a1.ExtensionManager{
						{
							Name: "good-ext",
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "good.extension", Port: 80},
						},
						{
							Name: "bad-ext",
							// Missing hooks → should fail individual validation
							Service: &egv1a1.ExtensionService{Host: "bad.extension", Port: 80},
						},
					},
				},
			},
			expect: false,
		},
		{
			name: "valid extensionManagers plural config",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					ExtensionManagers: []egv1a1.ExtensionManager{
						{
							Name: "ai-gateway",
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute, egv1a1.XDSTranslation},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "ai-gw.extension", Port: 80},
						},
						{
							Name: "observability",
							Hooks: &egv1a1.ExtensionHooks{
								XDSTranslator: &egv1a1.XDSTranslatorHooks{
									Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSHTTPListener},
								},
							},
							Service: &egv1a1.ExtensionService{Host: "obs.extension", Port: 80},
						},
					},
				},
			},
			expect: true,
		},
		{
			name: "invalid EnvoyProxy in EnvoyGateway",
			eg: &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
					Gateway:  apihelpers.DefaultGateway(),
					Provider: apihelpers.DefaultEnvoyGatewayProvider(),
					EnvoyProxy: &egv1a1.EnvoyProxySpec{
						Provider: &egv1a1.EnvoyProxyProvider{
							// Invalid provider type
							Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
								EnvoyService: &egv1a1.KubernetesServiceSpec{
									Type: apihelpers.GetKubernetesServiceType(egv1a1.ServiceTypeLoadBalancer),
								},
							},
						},
					},
				},
			},
			expect: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEnvoyGateway(tc.eg)
			if !tc.expect {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestEnvoyGateway(t *testing.T) {
	envoyGateway := apihelpers.DefaultEnvoyGateway()
	assert.NotNil(t, envoyGateway.Provider)
	assert.NotNil(t, envoyGateway.Gateway)
	assert.NotNil(t, envoyGateway.Logging)
	apihelpers.SetEnvoyGatewayDefaults(envoyGateway)
	assert.Equal(t, envoyGateway.Logging, apihelpers.DefaultEnvoyGatewayLogging())

	logging := apihelpers.DefaultEnvoyGatewayLogging()
	assert.NotNil(t, logging)
	assert.Equal(t, egv1a1.LogLevelInfo, logging.Level[egv1a1.LogComponentGatewayDefault])

	gatewayLogging := &egv1a1.EnvoyGatewayLogging{
		Level: logging.Level,
	}
	apihelpers.SetEnvoyGatewayLoggingDefaults(gatewayLogging)
	assert.NotNil(t, gatewayLogging)
	assert.Equal(t, egv1a1.LogLevelInfo, gatewayLogging.Level[egv1a1.LogComponentGatewayDefault])
}

func TestValidateEnvoyGatewayXDSServer(t *testing.T) {
	t.Run("valid no overrides", func(t *testing.T) {
		require.NoError(t, validateEnvoyGatewayXDSServer(nil))
	})

	t.Run("valid overrides", func(t *testing.T) {
		age := gwapiv1.Duration("30m")
		grace := gwapiv1.Duration("1m")
		x := &egv1a1.XDSServer{MaxConnectionAge: &age, MaxConnectionAgeGrace: &grace}
		require.NoError(t, validateEnvoyGatewayXDSServer(x))
	})

	t.Run("invalid duration", func(t *testing.T) {
		age := gwapiv1.Duration("bad")
		x := &egv1a1.XDSServer{MaxConnectionAge: &age}
		require.Error(t, validateEnvoyGatewayXDSServer(x))
	})

	t.Run("non positive", func(t *testing.T) {
		age := gwapiv1.Duration("0s")
		x := &egv1a1.XDSServer{MaxConnectionAgeGrace: &age}
		require.Error(t, validateEnvoyGatewayXDSServer(x))
	})

	t.Run("valid maxReceiveMessageSize", func(t *testing.T) {
		size := resource.MustParse("100Mi")
		x := &egv1a1.XDSServer{MaxReceiveMessageSize: &size}
		require.NoError(t, validateEnvoyGatewayXDSServer(x))
	})

	t.Run("invalid zero maxReceiveMessageSize", func(t *testing.T) {
		size := resource.MustParse("0")
		x := &egv1a1.XDSServer{MaxReceiveMessageSize: &size}
		require.Error(t, validateEnvoyGatewayXDSServer(x))
	})
}

func TestValidateEnvoyGatewayDebounce(t *testing.T) {
	duration := func(s string) *gwapiv1.Duration {
		d := gwapiv1.Duration(s)
		return &d
	}

	t.Run("valid no overrides", func(t *testing.T) {
		require.NoError(t, validateEnvoyGatewayDebounce(nil))
		require.NoError(t, validateEnvoyGatewayDebounce(&egv1a1.Debounce{}))
	})

	t.Run("valid overrides", func(t *testing.T) {
		d := &egv1a1.Debounce{After: duration("100ms"), Max: duration("10s")}
		require.NoError(t, validateEnvoyGatewayDebounce(d))
	})

	t.Run("valid equal after and max", func(t *testing.T) {
		d := &egv1a1.Debounce{After: duration("1s"), Max: duration("1s")}
		require.NoError(t, validateEnvoyGatewayDebounce(d))
	})

	t.Run("invalid after duration", func(t *testing.T) {
		d := &egv1a1.Debounce{After: duration("bad")}
		require.Error(t, validateEnvoyGatewayDebounce(d))
	})

	t.Run("invalid max duration", func(t *testing.T) {
		d := &egv1a1.Debounce{Max: duration("bad")}
		require.Error(t, validateEnvoyGatewayDebounce(d))
	})

	t.Run("non positive after", func(t *testing.T) {
		d := &egv1a1.Debounce{After: duration("0s")}
		require.Error(t, validateEnvoyGatewayDebounce(d))
	})

	t.Run("non positive max", func(t *testing.T) {
		d := &egv1a1.Debounce{Max: duration("-1s")}
		require.Error(t, validateEnvoyGatewayDebounce(d))
	})

	t.Run("max shorter than after", func(t *testing.T) {
		d := &egv1a1.Debounce{After: duration("5s"), Max: duration("1s")}
		require.ErrorContains(t, validateEnvoyGatewayDebounce(d), "must be greater than or equal to")
	})

	t.Run("max shorter than defaulted after", func(t *testing.T) {
		// After falls back to its 100ms default, so a 10ms max is invalid.
		d := &egv1a1.Debounce{Max: duration("10ms")}
		require.Error(t, validateEnvoyGatewayDebounce(d))
	})
}

func TestDefaultEnvoyGatewayLoggingLevel(t *testing.T) {
	type args struct {
		component string
		level     egv1a1.LogLevel
	}
	tests := []struct {
		name string
		args args
		want egv1a1.LogLevel
	}{
		{
			name: "test default info level for empty level",
			args: args{component: "", level: ""},
			want: egv1a1.LogLevelInfo,
		},
		{
			name: "test default info level for empty level",
			args: args{component: string(egv1a1.LogComponentGatewayDefault), level: ""},
			want: egv1a1.LogLevelInfo,
		},
		{
			name: "test default info level for info level",
			args: args{component: string(egv1a1.LogComponentGatewayDefault), level: egv1a1.LogLevelInfo},
			want: egv1a1.LogLevelInfo,
		},
		{
			name: "test default error level for error level",
			args: args{component: string(egv1a1.LogComponentGatewayDefault), level: egv1a1.LogLevelError},
			want: egv1a1.LogLevelError,
		},
		{
			name: "test gateway-api error level for error level",
			args: args{component: string(egv1a1.LogComponentGatewayAPIRunner), level: egv1a1.LogLevelError},
			want: egv1a1.LogLevelError,
		},
		{
			name: "test gateway-api info level for info level",
			args: args{component: string(egv1a1.LogComponentGatewayAPIRunner), level: egv1a1.LogLevelInfo},
			want: egv1a1.LogLevelInfo,
		},
		{
			name: "test default gateway-api warn level for info level",
			args: args{component: string(egv1a1.LogComponentGatewayAPIRunner), level: ""},
			want: egv1a1.LogLevelInfo,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logging := &egv1a1.EnvoyGatewayLogging{}
			if got := apihelpers.DefaultEnvoyGatewayLoggingLevel(logging, tt.args.level); got != tt.want {
				t.Errorf("defaultLevel() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEnvoyGatewayProvider(t *testing.T) {
	envoyGateway := &egv1a1.EnvoyGateway{
		TypeMeta:         metav1.TypeMeta{},
		EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{Provider: apihelpers.DefaultEnvoyGatewayProvider()},
	}
	assert.NotNil(t, envoyGateway.Provider)

	envoyGatewayProvider := apihelpers.GetEnvoyGatewayProvider(envoyGateway)
	assert.NotNil(t, envoyGatewayProvider.Kubernetes)
	assert.Equal(t, envoyGateway.Provider, envoyGatewayProvider)

	envoyGatewayProvider.Kubernetes = apihelpers.DefaultEnvoyGatewayKubeProvider()
	assert.Equal(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment, apihelpers.DefaultKubernetesDeployment(egv1a1.DefaultRateLimitImage))

	envoyGatewayProvider.Kubernetes = &egv1a1.EnvoyGatewayKubernetesProvider{}
	assert.Nil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment)

	envoyGatewayProvider.Kubernetes = &egv1a1.EnvoyGatewayKubernetesProvider{
		EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
			RateLimitDeployment: &egv1a1.KubernetesDeploymentSpec{
				Replicas:  nil,
				Pod:       nil,
				Container: nil,
			},
		},
	}
	assert.Nil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Replicas)
	assert.Nil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Pod)
	assert.Nil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container)
	envoyGatewayKubeProvider := apihelpers.GetEnvoyGatewayKubeProvider(envoyGatewayProvider)

	envoyGatewayProvider.Kubernetes = &egv1a1.EnvoyGatewayKubernetesProvider{
		EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
			RateLimitDeployment: &egv1a1.KubernetesDeploymentSpec{
				Pod: nil,
				Container: &egv1a1.KubernetesContainerSpec{
					Resources:       nil,
					SecurityContext: nil,
					Image:           nil,
				},
			},
		},
	}
	assert.Nil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container.Resources)
	apihelpers.GetEnvoyGatewayKubeProvider(envoyGatewayProvider)

	assert.NotNil(t, envoyGatewayProvider.Kubernetes)
	assert.Equal(t, envoyGatewayProvider.Kubernetes, envoyGatewayKubeProvider)

	assert.NotNil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment)
	assert.Equal(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment, apihelpers.DefaultKubernetesDeployment(egv1a1.DefaultRateLimitImage))
	assert.NotNil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Pod)
	assert.Equal(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Pod, apihelpers.DefaultKubernetesPod())
	assert.NotNil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container)
	assert.Equal(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container, apihelpers.DefaultKubernetesContainer(egv1a1.DefaultRateLimitImage))
	assert.NotNil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container.Resources)
	assert.Equal(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container.Resources, apihelpers.DefaultResourceRequirements())
	assert.NotNil(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container.Image)
	assert.Equal(t, envoyGatewayProvider.Kubernetes.RateLimitDeployment.Container.Image, apihelpers.DefaultKubernetesContainerImage(egv1a1.DefaultRateLimitImage))
}

func TestEnvoyGatewayAdmin(t *testing.T) {
	// default envoygateway config admin should not be nil
	eg := apihelpers.DefaultEnvoyGateway()
	assert.NotNil(t, eg.Admin)

	// get default admin config from envoygateway
	// values should be set in default
	egAdmin := apihelpers.GetEnvoyGatewayAdmin(eg)
	assert.NotNil(t, egAdmin)
	assert.Equal(t, egv1a1.GatewayAdminPort, egAdmin.Address.Port)
	assert.Equal(t, egv1a1.GatewayAdminHost, egAdmin.Address.Host)
	assert.False(t, egAdmin.EnableDumpConfig)
	assert.False(t, egAdmin.EnablePprof)

	// override the admin config
	// values should be updated
	eg.Admin = &egv1a1.EnvoyGatewayAdmin{
		Address: &egv1a1.EnvoyGatewayAdminAddress{
			Host: "0.0.0.0",
			Port: 19010,
		},
		EnableDumpConfig: true,
		EnablePprof:      true,
	}

	assert.Equal(t, 19010, apihelpers.GetEnvoyGatewayAdmin(eg).Address.Port)
	assert.Equal(t, "0.0.0.0", apihelpers.GetEnvoyGatewayAdmin(eg).Address.Host)
	assert.True(t, apihelpers.GetEnvoyGatewayAdmin(eg).EnableDumpConfig)
	assert.True(t, apihelpers.GetEnvoyGatewayAdmin(eg).EnablePprof)

	// set eg defaults when admin is nil
	// the admin should not be nil
	eg.Admin = nil
	apihelpers.SetEnvoyGatewayDefaults(eg)
	assert.NotNil(t, eg.Admin)
	assert.Equal(t, egv1a1.GatewayAdminPort, eg.Admin.Address.Port)
	assert.Equal(t, egv1a1.GatewayAdminHost, eg.Admin.Address.Host)
	assert.False(t, eg.Admin.EnableDumpConfig)
	assert.False(t, eg.Admin.EnablePprof)
}

func TestEnvoyGatewayTelemetry(t *testing.T) {
	// default envoygateway config telemetry should not be nil
	eg := apihelpers.DefaultEnvoyGateway()
	assert.NotNil(t, eg.Telemetry)

	// get default telemetry config from envoygateway
	// values should be set in default
	egTelemetry := apihelpers.GetEnvoyGatewayTelemetry(eg)
	assert.NotNil(t, egTelemetry)
	assert.NotNil(t, egTelemetry.Metrics)
	assert.False(t, egTelemetry.Metrics.Prometheus.Disable)
	assert.Nil(t, egTelemetry.Metrics.Sinks)

	// override the telemetry config
	// values should be updated
	eg.Telemetry.Metrics = &egv1a1.EnvoyGatewayMetrics{
		Prometheus: &egv1a1.EnvoyGatewayPrometheusProvider{
			Disable: true,
		},
		Sinks: []egv1a1.EnvoyGatewayMetricSink{
			{
				Type: egv1a1.MetricSinkTypeOpenTelemetry,
				OpenTelemetry: &egv1a1.EnvoyGatewayOpenTelemetrySink{
					Host:     "otel-collector.monitoring.svc.cluster.local",
					Protocol: "grpc",
					Port:     4317,
				},
			}, {
				Type: egv1a1.MetricSinkTypeOpenTelemetry,
				OpenTelemetry: &egv1a1.EnvoyGatewayOpenTelemetrySink{
					Host:     "otel-collector.monitoring.svc.cluster.local",
					Protocol: "http",
					Port:     4318,
				},
			},
		},
	}

	assert.True(t, apihelpers.GetEnvoyGatewayTelemetry(eg).Metrics.Prometheus.Disable)
	assert.Len(t, apihelpers.GetEnvoyGatewayTelemetry(eg).Metrics.Sinks, 2)
	assert.Equal(t, egv1a1.MetricSinkTypeOpenTelemetry, apihelpers.GetEnvoyGatewayTelemetry(eg).Metrics.Sinks[0].Type)

	// set eg defaults when telemetry is nil
	// the telemetry should not be nil
	eg.Telemetry = nil
	apihelpers.SetEnvoyGatewayDefaults(eg)
	assert.NotNil(t, eg.Telemetry)
	assert.NotNil(t, eg.Telemetry.Metrics)
	assert.False(t, eg.Telemetry.Metrics.Prometheus.Disable)
	assert.Nil(t, eg.Telemetry.Metrics.Sinks)
}

func TestGetExtensionManagers(t *testing.T) {
	t.Run("both nil returns nil", func(t *testing.T) {
		spec := egv1a1.EnvoyGatewaySpec{}
		assert.Nil(t, apihelpers.GetExtensionManagers(&spec))
	})

	t.Run("only singular set returns it as slice", func(t *testing.T) {
		ext := egv1a1.ExtensionManager{Name: "ext1"}
		spec := egv1a1.EnvoyGatewaySpec{
			ExtensionManager: &ext,
		}
		result := apihelpers.GetExtensionManagers(&spec)
		require.Len(t, result, 1)
		assert.Equal(t, "ext1", result[0].Name)
	})

	t.Run("only plural set returns plural", func(t *testing.T) {
		spec := egv1a1.EnvoyGatewaySpec{
			ExtensionManagers: []egv1a1.ExtensionManager{
				{Name: "ext1"},
				{Name: "ext2"},
			},
		}
		result := apihelpers.GetExtensionManagers(&spec)
		require.Len(t, result, 2)
		assert.Equal(t, "ext1", result[0].Name)
		assert.Equal(t, "ext2", result[1].Name)
	})

	t.Run("both set returns plural (plural takes precedence)", func(t *testing.T) {
		ext := egv1a1.ExtensionManager{Name: "singular"}
		spec := egv1a1.EnvoyGatewaySpec{
			ExtensionManager: &ext,
			ExtensionManagers: []egv1a1.ExtensionManager{
				{Name: "plural1"},
				{Name: "plural2"},
			},
		}
		result := apihelpers.GetExtensionManagers(&spec)
		require.Len(t, result, 2)
		assert.Equal(t, "plural1", result[0].Name)
		assert.Equal(t, "plural2", result[1].Name)
	})
}

func TestValidateExtensionBackendResources(t *testing.T) {
	testCases := []struct {
		name    string
		gvk     egv1a1.GroupVersionKind
		wantErr string
	}{
		{
			name: "custom kind",
			gvk:  egv1a1.GroupVersionKind{Group: "storage.example.io", Version: "v1", Kind: "S3Backend"},
		},
		{
			name: "custom Service kind in a non-core group",
			gvk:  egv1a1.GroupVersionKind{Group: "custom.example.io", Version: "v1", Kind: "Service"},
		},
		{
			name:    "core Service",
			gvk:     egv1a1.GroupVersionKind{Group: "", Version: "v1", Kind: "Service"},
			wantErr: "extension backendResources must not include the built-in backend kind Service",
		},
		{
			name:    "ServiceImport",
			gvk:     egv1a1.GroupVersionKind{Group: "multicluster.x-k8s.io", Version: "v1alpha1", Kind: "ServiceImport"},
			wantErr: "extension backendResources must not include the built-in backend kind ServiceImport.multicluster.x-k8s.io",
		},
		{
			name:    "Envoy Gateway Backend",
			gvk:     egv1a1.GroupVersionKind{Group: egv1a1.GroupName, Version: "v1alpha1", Kind: egv1a1.KindBackend},
			wantErr: "extension backendResources must not include the built-in backend kind Backend.gateway.envoyproxy.io",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			em := &egv1a1.ExtensionManager{
				BackendResources: []egv1a1.GroupVersionKind{tc.gvk},
				Hooks: &egv1a1.ExtensionHooks{
					XDSTranslator: &egv1a1.XDSTranslatorHooks{Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute}},
				},
				Service: &egv1a1.ExtensionService{BackendEndpoint: egv1a1.BackendEndpoint{
					FQDN: &egv1a1.FQDNEndpoint{Hostname: "extension.default.svc", Port: 8080},
				}},
			}
			err := validateEnvoyGatewayExtensionManager(em)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tc.wantErr)
		})
	}
}

func TestLuaDisabled(t *testing.T) {
	testCases := []struct {
		name     string
		ext      *egv1a1.ExtensionAPISettings
		expected bool
	}{
		{
			name:     "nil ExtensionAPISettings",
			ext:      nil,
			expected: true,
		},
		{
			name:     "neither set - defaults to disabled",
			ext:      &egv1a1.ExtensionAPISettings{},
			expected: true,
		},
		{
			name:     "enableLua true",
			ext:      &egv1a1.ExtensionAPISettings{EnableLua: true},
			expected: false,
		},
		{
			name:     "disableLua true",
			ext:      &egv1a1.ExtensionAPISettings{DisableLua: new(true)},
			expected: true,
		},
		{
			name:     "disableLua false (explicit enable via deprecated field)",
			ext:      &egv1a1.ExtensionAPISettings{DisableLua: new(false)},
			expected: false,
		},
		{
			name:     "enableLua takes precedence over disableLua",
			ext:      &egv1a1.ExtensionAPISettings{EnableLua: true, DisableLua: new(true)},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, apihelpers.LuaDisabled(tc.ext))
		})
	}
}

func TestValidateEnvoyGatewayRateLimitURLRef(t *testing.T) {
	redisBackend := func(redis *egv1a1.RateLimitRedisSettings) *egv1a1.RateLimit {
		return &egv1a1.RateLimit{
			Backend: egv1a1.RateLimitDatabaseBackend{
				Type:  egv1a1.RedisBackendType,
				Redis: redis,
			},
		}
	}
	cases := []struct {
		name      string
		rateLimit *egv1a1.RateLimit
		expectErr bool
	}{
		{
			name:      "nil redis settings",
			rateLimit: redisBackend(nil),
			expectErr: true,
		},
		{
			name:      "url only",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{URL: new("redis.redis.svc:6379")}),
			expectErr: false,
		},
		{
			name: "urlRef only",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{
				URLRef: &egv1a1.RedisURLSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: "redis-conn"},
						Key:                  "REDIS_ENDPOINT",
					},
				},
			}),
			expectErr: false,
		},
		{
			name: "both url and urlRef set",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{
				URL: new("redis.redis.svc:6379"),
				URLRef: &egv1a1.RedisURLSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: "redis-conn"},
						Key:                  "REDIS_ENDPOINT",
					},
				},
			}),
			expectErr: true,
		},
		{
			name:      "neither url nor urlRef",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{}),
			expectErr: true,
		},
		{
			name: "urlRef missing key",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{
				URLRef: &egv1a1.RedisURLSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: "redis-conn"},
					},
				},
			}),
			expectErr: true,
		},
		{
			name: "urlRef missing name",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{
				URLRef: &egv1a1.RedisURLSource{
					SecretKeyRef: &corev1.SecretKeySelector{Key: "REDIS_ENDPOINT"},
				},
			}),
			expectErr: true,
		},
		{
			name: "urlRef optional true",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{
				URLRef: &egv1a1.RedisURLSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: "redis-conn"},
						Key:                  "REDIS_ENDPOINT",
						Optional:             new(true),
					},
				},
			}),
			expectErr: true,
		},
		{
			name: "urlRef optional false",
			rateLimit: redisBackend(&egv1a1.RateLimitRedisSettings{
				URLRef: &egv1a1.RedisURLSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: "redis-conn"},
						Key:                  "REDIS_ENDPOINT",
						Optional:             new(false),
					},
				},
			}),
			expectErr: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRateLimitWithoutEnv(tc.rateLimit)
			if tc.expectErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateRedisURL(t *testing.T) {
	valid := []string{
		"redis.redis.svc:6379",
		"a.redis.svc:6379,b.redis.svc:6379",
		"10.182.0.4:6379",
		"10.0.0.1:6379,10.0.0.2:6379,10.0.0.3:6379",
		"[::1]:6379",
		"[2001:db8::1]:6379,[2001:db8::2]:6379",
		"redis://10.182.0.4:6379",
		"mymaster,10.0.0.1:26379,10.0.0.2:26379",
		"primary_.-,node-0:26379,node-1:26379",
	}
	for _, u := range valid {
		require.NoError(t, ValidateRedisURL(u), u)
	}

	require.ErrorContains(t, ValidateRedisURL(""), "ratelimit redis url is empty")
	for _, u := range []string{
		":foo", ":6379", "::1:6379", "10.0.0.1:6379,:6379",
		"10.0.0.1:65536", "10.0.0.1:0", "10.0.0.1:abc", "[::1]:99999",
	} {
		require.ErrorContains(t, ValidateRedisURL(u), "unknown ratelimit redis url format", u)
	}
}

func TestValidateRedisURLForType(t *testing.T) {
	single := egv1a1.RateLimitRedisTypeSingle
	cluster := egv1a1.RateLimitRedisTypeCluster
	sentinel := egv1a1.RateLimitRedisTypeSentinel
	unknown := egv1a1.RateLimitRedisType("Replicated")

	cases := []struct {
		name      string
		url       string
		redisType *egv1a1.RateLimitRedisType
		errMsg    string
	}{
		{name: "no type keeps loose check", url: "mymaster,sentinel.redis.svc:26379"},
		{name: "no type empty url", url: "", errMsg: "ratelimit redis url is empty"},
		{name: "single hostname", url: "redis.redis.svc:6379", redisType: &single},
		{name: "single ipv4", url: "10.0.0.1:6379", redisType: &single},
		{name: "single ipv6", url: "[fd00::1]:6379", redisType: &single},
		{name: "single missing port", url: "redis.redis.svc", redisType: &single, errMsg: "expected host:port"},
		{name: "single port out of range", url: "10.0.0.1:70000", redisType: &single, errMsg: "port must be between"},
		{name: "single non-numeric port", url: "10.0.0.1:redis", redisType: &single, errMsg: "port must be between"},
		{name: "single empty host", url: ":6379", redisType: &single, errMsg: "host is empty"},
		{name: "single with two hosts", url: "10.0.0.1:6379,10.0.0.2:6379", redisType: &single, errMsg: "must be a single host:port"},
		{name: "single empty url", url: "", redisType: &single, errMsg: "ratelimit redis url is empty"},
		{name: "cluster one node", url: "10.0.0.1:6379", redisType: &cluster},
		{name: "cluster several nodes", url: "10.0.0.1:6379,10.0.0.2:6379", redisType: &cluster},
		{name: "space after comma", url: "10.0.0.1:6379, 10.0.0.2:6379", redisType: &cluster, errMsg: "must not contain whitespace"},
		{name: "trailing newline", url: "10.0.0.1:6379\n", redisType: &single, errMsg: "must not contain whitespace"},
		{name: "sentinel space after master name", url: "mymaster, 10.0.0.1:26379", redisType: &sentinel, errMsg: "must not contain whitespace"},
		{name: "cluster entry missing port", url: "10.0.0.1:6379,10.0.0.2", redisType: &cluster, errMsg: "expected host:port"},
		{name: "cluster trailing comma", url: "10.0.0.1:6379,", redisType: &cluster, errMsg: "expected host:port"},
		{name: "sentinel", url: "mymaster,10.0.0.1:26379,10.0.0.2:26379", redisType: &sentinel},
		{name: "sentinel master name only", url: "mymaster", redisType: &sentinel, errMsg: "followed by at least one sentinel"},
		{name: "sentinel missing master name", url: "10.0.0.1:26379,10.0.0.2:26379", redisType: &sentinel, errMsg: "must start with the master name"},
		{name: "sentinel empty master name", url: ",10.0.0.1:26379", redisType: &sentinel, errMsg: "must start with the master name"},
		{name: "sentinel address missing port", url: "mymaster,10.0.0.1", redisType: &sentinel, errMsg: "expected host:port"},
		{name: "single redis URI with credentials", url: "redis://default:secret@redis.redis.svc:6379/0", redisType: &single}, // nolint:gosec // test fixture, not a real password
		{name: "cluster redis URIs", url: "redis://:secret@10.0.0.1:6379,redis://:secret@10.0.0.2:6379", redisType: &cluster},
		{name: "sentinel redis URI", url: "mymaster,redis://:secret@10.0.0.1:26379", redisType: &sentinel},
		{name: "redis URI missing port", url: "redis://:secret@redis.redis.svc", redisType: &single, errMsg: "expected host:port"},
		{name: "redis URI parse error", url: "redis://:secret@redis.redis.svc:6379/%zz", redisType: &single, errMsg: "invalid redis:// URI"},
		{name: "unknown type", url: "10.0.0.1:6379", redisType: &unknown, errMsg: "unsupported ratelimit redis type"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateRedisURLForType(tc.url, tc.redisType)
			if tc.errMsg == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.errMsg)
			}
		})
	}
}

func TestValidateEnvoyGatewayRateLimitRedisType(t *testing.T) {
	rateLimit := func(redis *egv1a1.RateLimitRedisSettings) *egv1a1.RateLimit {
		return &egv1a1.RateLimit{
			Backend: egv1a1.RateLimitDatabaseBackend{Type: egv1a1.RedisBackendType, Redis: redis},
		}
	}
	urlRef := &egv1a1.RedisURLSource{
		SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: "redis-conn"},
			Key:                  "REDIS_ENDPOINT",
		},
	}

	require.NoError(t, validateRateLimitWithoutEnv(rateLimit(&egv1a1.RateLimitRedisSettings{
		URL:  new("mymaster,10.0.0.1:26379"),
		Type: new(egv1a1.RateLimitRedisTypeSentinel),
	})))
	require.ErrorContains(t, validateRateLimitWithoutEnv(rateLimit(&egv1a1.RateLimitRedisSettings{
		URL:  new("redis.redis.svc"),
		Type: new(egv1a1.RateLimitRedisTypeCluster),
	})), "expected host:port")
	require.NoError(t, validateRateLimitWithoutEnv(rateLimit(&egv1a1.RateLimitRedisSettings{
		URLRef: urlRef,
		Type:   new(egv1a1.RateLimitRedisTypeCluster),
	})))
	require.ErrorContains(t, validateRateLimitWithoutEnv(rateLimit(&egv1a1.RateLimitRedisSettings{
		URLRef: urlRef,
		Type:   new(egv1a1.RateLimitRedisType("Replicated")),
	})), "unsupported ratelimit redis type")
}

func TestValidateRedisURLForTypeHidesPassword(t *testing.T) {
	single := egv1a1.RateLimitRedisTypeSingle
	for _, u := range []string{
		"redis://:secret@redis.redis.svc",
		"redis://:secret@redis.redis.svc:6379/%zz",
		"redis://:secret@redis.redis.svc:99999",
		"REDIS://:secret@redis.redis.svc:6379",
		"user:secret@redis.redis.svc:6379",
		"redis://user:secret@redis.redis.svc:6379,redis://user:secret@redis.redis.svc",
	} {
		err := ValidateRedisURLForType(u, &single)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "secret")
	}
	cluster := egv1a1.RateLimitRedisTypeCluster
	sentinel := egv1a1.RateLimitRedisTypeSentinel
	for u, rt := range map[string]*egv1a1.RateLimitRedisType{
		"10.0.0.1:6379,user:secret@10.0.0.2:6379":       &cluster,
		"10.0.0.1:6379,REDIS://:secret@10.0.0.2:6379":   &cluster,
		"redis://:secret@10.0.0.1:26379,10.0.0.2:26379": &sentinel,
		"mymaster,redis://:secret@10.0.0.1":             &sentinel,
	} {
		err := ValidateRedisURLForType(u, rt)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "secret")
	}
}

// validateRateLimitWithoutEnv validates rate limit settings the way ValidateEnvoyGateway
// does for a config with no rate limit container env.
func validateRateLimitWithoutEnv(rl *egv1a1.RateLimit) error {
	eg := &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RateLimit: rl}}
	redisType, err := EffectiveRedisType(eg)
	if err != nil {
		return err
	}
	return validateEnvoyGatewayRateLimit(rl, redisType)
}

func TestValidateEnvoyGatewayRateLimitRedisTypeEnvOverride(t *testing.T) {
	rateLimit := func(url string, redisType *egv1a1.RateLimitRedisType) *egv1a1.RateLimit {
		return &egv1a1.RateLimit{
			Backend: egv1a1.RateLimitDatabaseBackend{
				Type:  egv1a1.RedisBackendType,
				Redis: &egv1a1.RateLimitRedisSettings{URL: new(url), Type: redisType},
			},
		}
	}
	envValue := func(v string) []corev1.EnvVar { return []corev1.EnvVar{{Name: "REDIS_TYPE", Value: v}} }
	sentinelURL := "mymaster,sentinel.redis.svc:26379"

	cases := []struct {
		name      string
		rateLimit *egv1a1.RateLimit
		env       []corev1.EnvVar
		errMsg    string
	}{
		{
			name:      "env override is the type checked",
			rateLimit: rateLimit(sentinelURL, new(egv1a1.RateLimitRedisTypeCluster)),
			env:       envValue("sentinel"),
		},
		{
			name:      "env override can reject a URL the type field allows",
			rateLimit: rateLimit("10.0.0.1:6379,10.0.0.2:6379", new(egv1a1.RateLimitRedisTypeCluster)),
			env:       envValue("SINGLE"),
			errMsg:    "must be a single host:port",
		},
		{
			name:      "without the override the type field is checked",
			rateLimit: rateLimit(sentinelURL, new(egv1a1.RateLimitRedisTypeCluster)),
			errMsg:    "expected host:port",
		},
		{
			name:      "unknown env value is rejected",
			rateLimit: rateLimit(sentinelURL, new(egv1a1.RateLimitRedisTypeCluster)),
			env:       envValue("clustered"),
			errMsg:    "unsupported REDIS_TYPE \"clustered\"",
		},
		{
			name:      "env value from a reference falls back to the loose check",
			rateLimit: rateLimit(sentinelURL, new(egv1a1.RateLimitRedisTypeCluster)),
			env: []corev1.EnvVar{{Name: "REDIS_TYPE", ValueFrom: &corev1.EnvVarSource{
				ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: "redis"},
					Key:                  "type",
				},
			}}},
		},
		{
			// Existing configs that only set the env var keep the loose check.
			name:      "env override without the type field keeps the loose check",
			rateLimit: rateLimit("redis.redis.svc", nil),
			env:       envValue("cluster"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eg := &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				RateLimit: tc.rateLimit,
				Provider: &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							RateLimitDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{Env: tc.env},
							},
						},
					},
				},
			}}
			redisType, err := EffectiveRedisType(eg)
			if err == nil {
				err = validateEnvoyGatewayRateLimit(eg.RateLimit, redisType)
			}
			if tc.errMsg == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.errMsg)
			}
		})
	}
}
