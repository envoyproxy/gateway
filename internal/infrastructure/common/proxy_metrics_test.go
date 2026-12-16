// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/test"
	"github.com/envoyproxy/gateway/internal/xds/bootstrap"
)

// TestResolvedMetricSinksConversion verifies that resolved metric sinks from IR
// are correctly converted to bootstrap format, including TLS configuration.
func TestResolvedMetricSinksConversion(t *testing.T) {
	sni := "otel-collector.example.com"

	testCases := []struct {
		name     string
		irSinks  []ir.ResolvedMetricSink
		expected []bootstrap.MetricSink
	}{
		{
			name:     "no sinks",
			irSinks:  nil,
			expected: []bootstrap.MetricSink{},
		},
		{
			name: "skip sink with no endpoints",
			irSinks: []ir.ResolvedMetricSink{
				{
					Destination: ir.RouteDestination{
						Name:     "metrics_otel_0",
						Settings: []*ir.DestinationSetting{{}},
					},
				},
			},
			expected: []bootstrap.MetricSink{},
		},
		{
			name: "sink without TLS",
			irSinks: []ir.ResolvedMetricSink{
				{
					Destination: ir.RouteDestination{
						Name: "metrics_otel_0",
						Settings: []*ir.DestinationSetting{
							{
								Endpoints: []*ir.DestinationEndpoint{
									{Host: "otel-collector.example.com", Port: 4317},
								},
							},
						},
					},
				},
			},
			expected: []bootstrap.MetricSink{
				{
					Address: "otel-collector.example.com",
					Port:    4317,
				},
			},
		},
		{
			name: "sink with TLS and SNI",
			irSinks: []ir.ResolvedMetricSink{
				{
					Destination: ir.RouteDestination{
						Name: "metrics_otel_0",
						Settings: []*ir.DestinationSetting{
							{
								Endpoints: []*ir.DestinationEndpoint{
									{Host: "otel-collector.example.com", Port: 443},
								},
								TLS: &ir.TLSUpstreamConfig{
									SNI: &sni,
								},
							},
						},
					},
					Authority: "otel-collector.example.com",
				},
			},
			expected: []bootstrap.MetricSink{
				{
					Address:   "otel-collector.example.com",
					Port:      443,
					Authority: "otel-collector.example.com",
					TLS: &bootstrap.MetricSinkTLS{
						SNI: sni,
					},
				},
			},
		},
		{
			name: "sink with TLS and custom CA",
			irSinks: []ir.ResolvedMetricSink{
				{
					Destination: ir.RouteDestination{
						Name: "metrics_otel_0",
						Settings: []*ir.DestinationSetting{
							{
								Endpoints: []*ir.DestinationEndpoint{
									{Host: "otel-collector.example.com", Port: 443},
								},
								TLS: &ir.TLSUpstreamConfig{
									SNI: &sni,
									CACertificate: &ir.TLSCACertificate{
										Name:        "custom-ca",
										Certificate: test.TestCACertificate,
									},
								},
							},
						},
					},
					Authority: "otel-collector.example.com",
				},
			},
			expected: []bootstrap.MetricSink{
				{
					Address:   "otel-collector.example.com",
					Port:      443,
					Authority: "otel-collector.example.com",
					TLS: &bootstrap.MetricSinkTLS{
						SNI:           sni,
						CACertificate: test.TestCACertificate,
					},
				},
			},
		},
		{
			name: "sink with headers and deltas",
			irSinks: []ir.ResolvedMetricSink{
				{
					Destination: ir.RouteDestination{
						Name: "metrics_otel_0",
						Settings: []*ir.DestinationSetting{
							{
								Endpoints: []*ir.DestinationEndpoint{
									{Host: "otel-collector.example.com", Port: 4317},
								},
							},
						},
					},
					Headers: []gwapiv1.HTTPHeader{
						{Name: "Authorization", Value: "Bearer token"},
					},
					ReportCountersAsDeltas:   true,
					ReportHistogramsAsDeltas: true,
				},
			},
			expected: []bootstrap.MetricSink{
				{
					Address:                  "otel-collector.example.com",
					Port:                     4317,
					ReportCountersAsDeltas:   true,
					ReportHistogramsAsDeltas: true,
					Headers: []gwapiv1.HTTPHeader{
						{Name: "Authorization", Value: "Bearer token"},
					},
				},
			},
		},
		{
			name: "sink with prefix",
			irSinks: []ir.ResolvedMetricSink{
				{
					Destination: ir.RouteDestination{
						Name: "metrics_otel_0",
						Settings: []*ir.DestinationSetting{
							{
								Endpoints: []*ir.DestinationEndpoint{
									{Host: "otel-collector.example.com", Port: 4317},
								},
							},
						},
					},
					Prefix: "envoy",
				},
			},
			expected: []bootstrap.MetricSink{
				{
					Address: "otel-collector.example.com",
					Port:    4317,
					Prefix:  "envoy",
				},
			},
		},
		{
			name: "sink with resources",
			irSinks: []ir.ResolvedMetricSink{
				{
					Destination: ir.RouteDestination{
						Name: "metrics_otel_0",
						Settings: []*ir.DestinationSetting{
							{
								Endpoints: []*ir.DestinationEndpoint{
									{Host: "otel-collector.example.com", Port: 4317},
								},
							},
						},
					},
					ResourceAttributes: map[string]string{
						"service.name":           "test-service",
						"deployment.environment": "test",
					},
				},
			},
			expected: []bootstrap.MetricSink{
				{
					Address: "otel-collector.example.com",
					Port:    4317,
					ResourceAttributes: map[string]string{
						"service.name":           "test-service",
						"deployment.environment": "test",
					},
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual := ConvertResolvedMetricSinks(tc.irSinks)
			require.Equal(t, tc.expected, actual)
		})
	}
}

// TestRejectedMetricSinkNotExported verifies that a metrics backendRef rejected by the
// translation layer (e.g. a cross-namespace reference without a ReferenceGrant), and therefore
// absent from ResolvedMetricSinks, is not reconstructed from the EnvoyProxy config at bootstrap
// rendering time.
func TestRejectedMetricSinkNotExported(t *testing.T) {
	infra := &ir.ProxyInfra{
		Name:      "test",
		Namespace: "tenant",
		Config: &egv1a1.EnvoyProxy{
			ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: "test"},
			Spec: egv1a1.EnvoyProxySpec{
				Telemetry: &egv1a1.ProxyTelemetry{
					Metrics: &egv1a1.ProxyMetrics{
						Sinks: []egv1a1.ProxyMetricSink{{
							Type: egv1a1.MetricSinkTypeOpenTelemetry,
							OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name:      "otel",
											Namespace: new(gwapiv1.Namespace("monitoring")),
											Port:      new(gwapiv1.PortNumber(4317)),
										},
									}},
								},
							},
						}},
					},
				},
			},
		},
		// Rejected by translation, so nothing was resolved.
		ResolvedMetricSinks: nil,
	}

	opts := &bootstrap.RenderBootstrapConfigOptions{
		ProxyMetrics:        infra.Config.Spec.Telemetry.Metrics,
		ResolvedMetricSinks: ConvertResolvedMetricSinks(infra.ResolvedMetricSinks),
	}
	args, err := BuildProxyArgs(infra, nil, opts, "node", false)
	require.NoError(t, err)

	joined := strings.Join(args, "\n")
	require.NotContains(t, joined, "otel.monitoring")
	require.NotContains(t, joined, "envoy.stat_sinks.open_telemetry")
}
