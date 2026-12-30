// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package traces

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.4.0"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/cmd/version"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestTracesRunner_New(t *testing.T) {
	cfg := &config.Server{
		Logger: logging.DefaultLogger(nil, egv1a1.LogLevelInfo),
		EnvoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				Telemetry: &egv1a1.EnvoyGatewayTelemetry{
					Traces: &egv1a1.EnvoyGatewayTraces{},
				},
			},
		},
	}

	runner := New(cfg)
	require.NotNil(t, runner)
	require.Equal(t, cfg, runner.cfg)
	require.Nil(t, runner.tp)
}

func TestTracesRunner_Close(t *testing.T) {
	tests := []struct {
		name    string
		runner  *Runner
		wantErr bool
	}{
		{
			name: "close with nil tracer provider",
			runner: &Runner{
				cfg: &config.Server{
					Logger: logging.DefaultLogger(nil, egv1a1.LogLevelInfo),
				},
				tp: nil,
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.runner.Close()
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestNewResource(t *testing.T) {
	v := version.Get()
	defaults := map[attribute.Key]string{
		semconv.ServiceNameKey:    "envoy-gateway",
		semconv.ServiceVersionKey: v.EnvoyGatewayVersion,
		gitCommitIDKey:            v.GitCommitID,
	}

	tests := []struct {
		name          string
		serviceName   string
		resourceAttrs string
		want          map[attribute.Key]string
	}{
		{
			name: "defaults",
		},
		{
			name:        "OTEL_SERVICE_NAME overrides the default service name",
			serviceName: "my-gateway",
			want:        map[attribute.Key]string{semconv.ServiceNameKey: "my-gateway"},
		},
		{
			name:          "OTEL_RESOURCE_ATTRIBUTES overrides defaults and adds attributes",
			resourceAttrs: "service.name=my-gateway,service.version=1.2.3,service.namespace=edge",
			want: map[attribute.Key]string{
				semconv.ServiceNameKey:      "my-gateway",
				semconv.ServiceVersionKey:   "1.2.3",
				semconv.ServiceNamespaceKey: "edge",
			},
		},
		{
			name:          "OTEL_SERVICE_NAME wins over OTEL_RESOURCE_ATTRIBUTES",
			serviceName:   "my-gateway",
			resourceAttrs: "service.name=other",
			want:          map[attribute.Key]string{semconv.ServiceNameKey: "my-gateway"},
		},
		{
			name:          "malformed attribute is skipped",
			resourceAttrs: "malformed,service.namespace=edge",
			want:          map[attribute.Key]string{semconv.ServiceNamespaceKey: "edge"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OTEL_SERVICE_NAME", tt.serviceName)
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", tt.resourceAttrs)

			res, err := newResource(t.Context())
			require.NoError(t, err)

			got := map[attribute.Key]string{}
			for _, kv := range res.Attributes() {
				got[kv.Key] = kv.Value.Emit()
			}
			want := maps.Clone(defaults)
			maps.Copy(want, tt.want)
			require.Equal(t, want, got)
		})
	}
}
