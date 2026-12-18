// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"math"
	"testing"
	"time"

	grpcaccesslog "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/grpc/v3"
	otelaccesslog "github.com/envoyproxy/go-control-plane/envoy/extensions/access_loggers/open_telemetry/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestBuildXdsAccessLogGRPCBuffer(t *testing.T) {
	tests := []struct {
		name              string
		bufferFlush       *metav1.Duration
		bufferSizeBytes   *uint32
		wantFlushInterval *durationpb.Duration
		wantSizeBytes     *wrapperspb.UInt32Value
		wantErr           string
	}{
		{
			name: "default unset",
		},
		{
			name:            "only bufferSizeBytes",
			bufferSizeBytes: new(uint32(65536)),
			wantSizeBytes:   wrapperspb.UInt32(65536),
		},
		{
			name:              "only bufferFlushInterval",
			bufferFlush:       &metav1.Duration{Duration: 5 * time.Second},
			wantFlushInterval: durationpb.New(5 * time.Second),
		},
		{
			name:              "both set",
			bufferFlush:       &metav1.Duration{Duration: 250 * time.Millisecond},
			bufferSizeBytes:   new(uint32(1 << 20)),
			wantFlushInterval: durationpb.New(250 * time.Millisecond),
			wantSizeBytes:     wrapperspb.UInt32(1 << 20),
		},
		{
			name:            "minimum valid size",
			bufferSizeBytes: new(uint32(1)),
			wantSizeBytes:   wrapperspb.UInt32(1),
		},
		{
			name:            "maximum valid size",
			bufferSizeBytes: new(uint32(math.MaxUint32)),
			wantSizeBytes:   wrapperspb.UInt32(math.MaxUint32),
		},
		{
			name:        "zero flush interval",
			bufferFlush: &metav1.Duration{Duration: 0},
			wantErr:     "access log buffer flush interval must be greater than 0",
		},
		{
			name:        "negative flush interval",
			bufferFlush: &metav1.Duration{Duration: -time.Second},
			wantErr:     "access log buffer flush interval must be greater than 0",
		},
		{
			name:            "zero size",
			bufferSizeBytes: new(uint32(0)),
			wantErr:         "access log buffer size must be greater than 0",
		},
	}

	for _, tc := range tests {
		t.Run("ALS/"+tc.name, func(t *testing.T) {
			al := &ir.AccessLog{
				ALS: []*ir.ALSAccessLog{
					{
						LogName:             "test-als",
						Type:                egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
						Destination:         ir.RouteDestination{Name: "accesslog-als"},
						BufferFlushInterval: tc.bufferFlush,
						BufferSizeBytes:     tc.bufferSizeBytes,
					},
				},
			}

			accessLogs, err := buildXdsAccessLog(al, ir.ProxyAccessLogTypeRoute)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, accessLogs, 1)

			cfg := &grpcaccesslog.HttpGrpcAccessLogConfig{}
			require.NoError(t, accessLogs[0].GetTypedConfig().UnmarshalTo(cfg))
			require.Equal(t, tc.wantFlushInterval, cfg.GetCommonConfig().GetBufferFlushInterval())
			require.Equal(t, tc.wantSizeBytes, cfg.GetCommonConfig().GetBufferSizeBytes())
		})

		t.Run("OpenTelemetry/"+tc.name, func(t *testing.T) {
			al := &ir.AccessLog{
				OpenTelemetry: []*ir.OpenTelemetryAccessLog{
					{
						Destination:         ir.RouteDestination{Name: "accesslog-otel"},
						BufferFlushInterval: tc.bufferFlush,
						BufferSizeBytes:     tc.bufferSizeBytes,
					},
				},
			}

			accessLogs, err := buildXdsAccessLog(al, ir.ProxyAccessLogTypeRoute)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, accessLogs, 1)

			cfg := &otelaccesslog.OpenTelemetryAccessLogConfig{}
			require.NoError(t, accessLogs[0].GetTypedConfig().UnmarshalTo(cfg))
			require.Equal(t, tc.wantFlushInterval, cfg.GetCommonConfig().GetBufferFlushInterval())
			require.Equal(t, tc.wantSizeBytes, cfg.GetCommonConfig().GetBufferSizeBytes())
		})
	}
}
