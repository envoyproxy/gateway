// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package metrics

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	api "go.opentelemetry.io/otel/metric"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestMetricServer(t *testing.T) {
	cfg := &config.Server{
		EnvoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{},
		},
		Logger: logging.NewLogger(os.Stdout, apihelpers.DefaultEnvoyGatewayLogging()),
	}

	runner := New(cfg)
	err := runner.Start(context.Background())
	require.NoError(t, err)

	// Clean up
	err = runner.Close()
	require.NoError(t, err)
}

func TestMetricsCardinalityLimit(t *testing.T) {
	const observed = 2500

	tests := []struct {
		name         string
		metrics      *egv1a1.EnvoyGatewayMetrics
		wantSeries   int
		wantOverflow bool
	}{
		{
			name:         "unspecified defaults to 2000",
			wantSeries:   2000,
			wantOverflow: true,
		},
		{
			name:         "limit below the number of series",
			metrics:      &egv1a1.EnvoyGatewayMetrics{CardinalityLimit: new(int32(100))},
			wantSeries:   100,
			wantOverflow: true,
		},
		{
			name:       "limit above the number of series",
			metrics:    &egv1a1.EnvoyGatewayMetrics{CardinalityLimit: new(int32(5000))},
			wantSeries: observed,
		},
		{
			name:       "zero disables the limit",
			metrics:    &egv1a1.EnvoyGatewayMetrics{CardinalityLimit: new(int32(0))},
			wantSeries: observed,
		},
	}

	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eg := &egv1a1.EnvoyGateway{}
			if tc.metrics != nil {
				eg.Telemetry = &egv1a1.EnvoyGatewayTelemetry{Metrics: tc.metrics}
			}
			runner := New(&config.Server{
				EnvoyGateway: eg,
				Logger:       logging.NewLogger(os.Stdout, apihelpers.DefaultEnvoyGatewayLogging()),
			})

			opts, err := runner.newOptions()
			require.NoError(t, err)
			_, err = runner.registerForHandler(&opts)
			require.NoError(t, err)

			// All cases export to the same Prometheus registry.
			name := fmt.Sprintf("cardinality_limit_test_%d", i)
			meter := otel.GetMeterProvider().Meter("envoy-gateway-test")
			gauge, err := meter.Float64ObservableGauge(name)
			require.NoError(t, err)
			_, err = meter.RegisterCallback(func(_ context.Context, o api.Observer) error {
				for n := range observed {
					o.ObserveFloat64(gauge, 1, api.WithAttributes(attribute.Int("n", n)))
				}
				return nil
			}, gauge)
			require.NoError(t, err)

			families, err := opts.pullOptions.gatherer.Gather()
			require.NoError(t, err)

			series, overflow := 0, false
			for _, family := range families {
				if family.GetName() != name {
					continue
				}
				series = len(family.GetMetric())
				for _, m := range family.GetMetric() {
					for _, l := range m.GetLabel() {
						if l.GetName() == "otel_metric_overflow" && l.GetValue() == "true" {
							overflow = true
						}
					}
				}
			}
			require.Equal(t, tc.wantSeries, series)
			require.Equal(t, tc.wantOverflow, overflow)
		})
	}
}
