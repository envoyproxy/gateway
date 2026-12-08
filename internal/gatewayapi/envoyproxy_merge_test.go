// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestMergeEnvoyProxyConfigs(t *testing.T) {
	testCases := []struct {
		name              string
		defaultSpec       *egv1a1.EnvoyProxySpec
		gatewayClassProxy *egv1a1.EnvoyProxy
		gatewayProxy      *egv1a1.EnvoyProxy
		expectedSpec      *egv1a1.EnvoyProxySpec
		expectError       bool
	}{
		{
			name:         "no configs provided",
			expectedSpec: nil,
		},
		{
			name: "only default spec",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
			},
		},
		{
			name: "replace mode - gatewayclass overrides default",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(8)),
			},
		},
		{
			name: "replace mode - gateway overrides all",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
				},
			},
			gatewayProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(16)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(16)),
			},
		},
		{
			name: "gateway mergeType controls gateway-over-gatewayclass step",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
				},
			},
			gatewayProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					MergeType:   new(egv1a1.StrategicMerge),
					Concurrency: new(int32(16)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				MergeType:   new(egv1a1.StrategicMerge),
				Concurrency: new(int32(16)),
			},
		},
		{
			name: "gateway nil mergeType - step1 Replace discards gatewayclass fields",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
					Logging: egv1a1.ProxyLogging{
						Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
						},
					},
				},
			},
			gatewayProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(16)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(16)),
			},
		},
		{
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(8)),
			},
		},
		{
			name: "gateway StrategicMerge - merges gateway+gatewayclass and defaults",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
					Logging: egv1a1.ProxyLogging{
						Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
						},
					},
				},
			},
			gatewayProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					MergeType:   new(egv1a1.StrategicMerge),
					Concurrency: new(int32(16)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				MergeType:   new(egv1a1.StrategicMerge),
				Concurrency: new(int32(16)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
			},
		},
		{
			name: "gateway StrategicMerge propagates to defaults merge - preserves default-only fields",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
				},
			},
			gatewayProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					MergeType:   new(egv1a1.StrategicMerge),
					Concurrency: new(int32(16)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				MergeType:   new(egv1a1.StrategicMerge),
				Concurrency: new(int32(16)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
			},
		},
		{
			name: "gatewayclass StrategicMerge - merges result with defaults",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					MergeType: new(egv1a1.StrategicMerge),
					Logging: egv1a1.ProxyLogging{
						Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
							egv1a1.LogComponentAdmin: egv1a1.LogLevelDebug,
						},
					},
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				MergeType:   new(egv1a1.StrategicMerge),
				Concurrency: new(int32(4)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
						egv1a1.LogComponentAdmin:   egv1a1.LogLevelDebug,
					},
				},
			},
		},
		{
			name: "defaultSpec mergeType has no effect on merge strategy",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				MergeType:   new(egv1a1.StrategicMerge),
				Concurrency: new(int32(4)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Concurrency: new(int32(8)),
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(8)),
			},
		},
		{
			name: "StrategicMerge with backendRefs",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				MergeType:   new(egv1a1.StrategicMerge),
				Concurrency: new(int32(4)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: &egv1a1.ProxyTracing{
						Provider: egv1a1.TracingProvider{
							BackendRefs: []egv1a1.BackendRef{
								{
									Group: new(gwapiv1.Group("gateway.envoyproxy.io")),
									Name:  gwapiv1.ObjectName("otel-collector1"),
								},
							},
						},
					},
				},
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					MergeType:   new(egv1a1.StrategicMerge),
					Concurrency: new(int32(8)),
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								ServiceName: new("fake-service-name"),
								BackendRefs: []egv1a1.BackendRef{
									{
										Kind: new(gwapiv1.Kind("Backend")),
										Name: gwapiv1.ObjectName("otel-collector"),
									},
								},
							},
						},
					},
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(8)),
				MergeType:   new(egv1a1.StrategicMerge),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: &egv1a1.ProxyTracing{
						Provider: egv1a1.TracingProvider{
							ServiceName: new("fake-service-name"),
							BackendRefs: []egv1a1.BackendRef{
								{
									Kind: new(gwapiv1.Kind("Backend")),
									Name: gwapiv1.ObjectName("otel-collector"),
								},
							},
						},
					},
				},
			},
		},
		{
			name: "JSONMerge with backendRefs",
			defaultSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(4)),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: &egv1a1.ProxyTracing{
						Provider: egv1a1.TracingProvider{
							BackendRefs: []egv1a1.BackendRef{
								{
									Group: new(gwapiv1.Group("gateway.envoyproxy.io")),
									Name:  gwapiv1.ObjectName("otel-collector1"),
								},
							},
						},
					},
				},
			},
			gatewayClassProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					MergeType:   new(egv1a1.JSONMerge),
					Concurrency: new(int32(8)),
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								ServiceName: new("fake-service-name"),
								BackendRefs: []egv1a1.BackendRef{
									{
										Kind: new(gwapiv1.Kind("Backend")),
										Name: gwapiv1.ObjectName("otel-collector"),
									},
								},
							},
						},
					},
				},
			},
			expectedSpec: &egv1a1.EnvoyProxySpec{
				Concurrency: new(int32(8)),
				MergeType:   new(egv1a1.JSONMerge),
				Logging: egv1a1.ProxyLogging{
					Level: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
						egv1a1.LogComponentDefault: egv1a1.LogLevelInfo,
					},
				},
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: &egv1a1.ProxyTracing{
						Provider: egv1a1.TracingProvider{
							ServiceName: new("fake-service-name"),
							BackendRefs: []egv1a1.BackendRef{
								{
									Kind: new(gwapiv1.Kind("Backend")),
									Name: gwapiv1.ObjectName("otel-collector"),
								},
							},
						},
					},
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := MergeEnvoyProxyConfigs(tc.defaultSpec, tc.gatewayClassProxy, tc.gatewayProxy)

			if tc.expectError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)

			if tc.expectedSpec == nil {
				require.Nil(t, result)
				return
			}

			diff := cmp.Diff(result.Spec, *tc.expectedSpec)
			require.Empty(t, diff)
		})
	}
}

func TestMergeEnvoyProxyConfigsTelemetryBackendRefNamespace(t *testing.T) {
	ref := func(name string, ns *gwapiv1.Namespace) egv1a1.BackendRef {
		return egv1a1.BackendRef{BackendObjectReference: gwapiv1.BackendObjectReference{
			Name:      gwapiv1.ObjectName(name),
			Namespace: ns,
			Port:      new(gwapiv1.PortNumber(4317)),
		}}
	}
	nsOf := func(r egv1a1.BackendRef) string {
		if r.Namespace == nil {
			return "<nil>"
		}
		return string(*r.Namespace)
	}

	for _, mergeType := range []egv1a1.MergeType{egv1a1.StrategicMerge, egv1a1.JSONMerge} {
		t.Run(string(mergeType), func(t *testing.T) {
			gatewayClassProxy := &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{Namespace: "envoy-gateway-system", Name: "class-ep"},
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{{
								Sinks: []egv1a1.ProxyAccessLogSink{
									{
										Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
										OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
											BackendCluster: egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{
												ref("otel-collector", nil),
												ref("otel-collector", new(gwapiv1.Namespace("monitoring"))),
											}},
										},
									},
									{
										Type: egv1a1.ProxyAccessLogSinkTypeALS,
										ALS: &egv1a1.ALSEnvoyProxyAccessLog{
											BackendCluster: egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{ref("als", nil)}},
											Type:           egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
										},
									},
								},
							}},
						},
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{{
								Type: egv1a1.MetricSinkTypeOpenTelemetry,
								OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
									BackendCluster: egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{ref("otel-collector", nil)}},
								},
							}},
						},
					},
				},
			}
			gatewayProxy := &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: "gw-ep"},
				Spec: egv1a1.EnvoyProxySpec{
					MergeType: new(mergeType),
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type:           egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{ref("tracing", nil)}},
							},
						},
					},
				},
			}
			gatewayClassProxyBefore := gatewayClassProxy.DeepCopy()

			merged, err := MergeEnvoyProxyConfigs(nil, gatewayClassProxy, gatewayProxy)
			require.NoError(t, err)

			require.Equal(t, "tenant-a", merged.Namespace)
			require.Equal(t, "gw-ep", merged.Name)

			telemetry := merged.Spec.Telemetry
			otelRefs := telemetry.AccessLog.Settings[0].Sinks[0].OpenTelemetry.BackendRefs
			require.Equal(t, "envoy-gateway-system", nsOf(otelRefs[0]))
			require.Equal(t, "monitoring", nsOf(otelRefs[1]))
			require.Equal(t, "envoy-gateway-system", nsOf(telemetry.AccessLog.Settings[0].Sinks[1].ALS.BackendRefs[0]))
			require.Equal(t, "envoy-gateway-system", nsOf(telemetry.Metrics.Sinks[0].OpenTelemetry.BackendRefs[0]))
			require.Equal(t, "tenant-a", nsOf(telemetry.Tracing.Provider.BackendRefs[0]))

			require.Empty(t, cmp.Diff(gatewayClassProxyBefore, gatewayClassProxy), "input EnvoyProxy must not be mutated")
		})
	}
}
