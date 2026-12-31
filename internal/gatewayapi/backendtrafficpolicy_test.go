// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	gwapiresource "github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestInt64ToUint32(t *testing.T) {
	type testCase struct {
		Name    string
		In      int64
		Out     uint32
		Success bool
	}

	testCases := []testCase{
		{
			Name:    "valid",
			In:      1024,
			Out:     1024,
			Success: true,
		},
		{
			Name:    "invalid-underflow",
			In:      -1,
			Out:     0,
			Success: false,
		},
		{
			Name:    "invalid-overflow",
			In:      math.MaxUint32 + 1,
			Out:     0,
			Success: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			out, success := int64ToUint32(tc.In)
			require.Equal(t, tc.Out, out)
			require.Equal(t, tc.Success, success)
		})
	}
}

func TestMakeIrStatusSet(t *testing.T) {
	tests := []struct {
		name string
		in   []egv1a1.HTTPStatus
		want []ir.HTTPStatus
	}{
		{
			name: "no duplicates",
			in:   []egv1a1.HTTPStatus{200, 404},
			want: []ir.HTTPStatus{200, 404},
		},
		{
			name: "with duplicates",
			in:   []egv1a1.HTTPStatus{200, 404, 200},
			want: []ir.HTTPStatus{200, 404},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := makeIrStatusSet(tt.in); !slices.Equal(got, tt.want) {
				t.Errorf("makeIrStatusSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMakeIrTriggerSet(t *testing.T) {
	tests := []struct {
		name string
		in   []egv1a1.TriggerEnum
		want []ir.TriggerEnum
	}{
		{
			name: "no duplicates",
			in:   []egv1a1.TriggerEnum{"5xx", "reset"},
			want: []ir.TriggerEnum{"5xx", "reset"},
		},
		{
			name: "with duplicates",
			in:   []egv1a1.TriggerEnum{"5xx", "reset", "5xx"},
			want: []ir.TriggerEnum{"5xx", "reset"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := makeIrTriggerSet(tt.in); !slices.Equal(got, tt.want) {
				t.Errorf("makeIrTriggerSet() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_translateRateLimitCost(t *testing.T) {
	for _, tc := range []struct {
		name string
		cost *egv1a1.RateLimitCostSpecifier
		exp  *ir.RateLimitCost
	}{
		{
			name: "number",
			cost: &egv1a1.RateLimitCostSpecifier{Number: new(uint64(1))},
			exp:  &ir.RateLimitCost{Number: new(uint64(1))},
		},
		{
			name: "metadata",
			cost: &egv1a1.RateLimitCostSpecifier{Metadata: &egv1a1.RateLimitCostMetadata{Namespace: "something.com", Key: "name"}},
			exp:  &ir.RateLimitCost{Format: new(`%DYNAMIC_METADATA(something.com:name)%`)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			act := translateRateLimitCost(tc.cost)
			require.Equal(t, tc.exp, act)
		})
	}
}

func TestBuildHTTPProtocolUpgradeConfig(t *testing.T) {
	cases := []struct {
		name     string
		cfgs     []*egv1a1.ProtocolUpgradeConfig
		expected []ir.HTTPUpgradeConfig
	}{
		{
			name:     "empty",
			cfgs:     nil,
			expected: nil,
		},
		{
			name: "spdy",
			cfgs: []*egv1a1.ProtocolUpgradeConfig{
				{
					Type: "spdy/3.1",
				},
			},
			expected: []ir.HTTPUpgradeConfig{
				{Type: "spdy/3.1"},
			},
		},
		{
			name: "websockets-spdy",
			cfgs: []*egv1a1.ProtocolUpgradeConfig{
				{
					Type: "websockets",
				},
				{
					Type: "spdy/3.1",
				},
			},
			expected: []ir.HTTPUpgradeConfig{
				{Type: "websockets"},
				{Type: "spdy/3.1"},
			},
		},
		{
			name: "spdy-websockets",
			cfgs: []*egv1a1.ProtocolUpgradeConfig{
				{
					Type: "spdy/3.1",
				},
				{
					Type: "websockets",
				},
			},
			expected: []ir.HTTPUpgradeConfig{
				{Type: "spdy/3.1"},
				{Type: "websockets"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildHTTPProtocolUpgradeConfig(tc.cfgs)
			require.Equal(t, tc.expected, got)
		})
	}
}

func TestBuildTrafficFeaturesRejectsRequestBufferWithHTTPUpgrade(t *testing.T) {
	t.Run("same policy", func(t *testing.T) {
		tr := &Translator{}
		policy := &egv1a1.BackendTrafficPolicy{
			Spec: egv1a1.BackendTrafficPolicySpec{
				RequestBuffer: &egv1a1.RequestBuffer{
					Limit: resource.MustParse("1Mi"),
				},
				HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
					{Type: "websocket"},
				},
			},
		}

		tf, err := tr.buildTrafficFeatures(policy, nil)
		require.ErrorContains(t, err, "RequestBuffer: requestBuffer with mode BufferAndLimit cannot be used together with httpUpgrade")
		require.NotNil(t, tf)
	})

	t.Run("merged policy", func(t *testing.T) {
		tr := &Translator{}
		parentPolicy := &egv1a1.BackendTrafficPolicy{
			Spec: egv1a1.BackendTrafficPolicySpec{
				RequestBuffer: &egv1a1.RequestBuffer{
					Limit: resource.MustParse("1Mi"),
				},
			},
		}
		routePolicy := &egv1a1.BackendTrafficPolicy{
			Spec: egv1a1.BackendTrafficPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
					{Type: "CONNECT"},
				},
			},
		}

		mergedPolicy, owners, err := tr.mergeBackendTrafficPolicy(routePolicy, parentPolicy)
		require.NoError(t, err)

		tf, err := tr.buildTrafficFeatures(mergedPolicy, owners)
		require.ErrorContains(t, err, "RequestBuffer: requestBuffer with mode BufferAndLimit cannot be used together with httpUpgrade")
		require.NotNil(t, tf)
	})
}

func TestBuildTrafficFeaturesRequestBufferMode(t *testing.T) {
	t.Run("mode LimitOnly is allowed with httpUpgrade", func(t *testing.T) {
		tr := &Translator{}
		policy := &egv1a1.BackendTrafficPolicy{
			Spec: egv1a1.BackendTrafficPolicySpec{
				RequestBuffer: &egv1a1.RequestBuffer{
					Limit: resource.MustParse("1Mi"),
					Mode:  new(egv1a1.RequestBufferModeLimitOnly),
				},
				HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
					{Type: "websocket"},
				},
			},
		}

		tf, err := tr.buildTrafficFeatures(policy, nil)
		require.NoError(t, err)
		require.NotNil(t, tf)
		// LimitOnly must not enable the Buffer filter, only the route-level body buffer limit.
		require.Nil(t, tf.RequestBuffer)
		require.Equal(t, new(uint64(1024*1024)), tf.RequestBodyBufferLimit)
	})

	t.Run("mode BufferAndLimit only sets the buffer filter", func(t *testing.T) {
		tr := &Translator{}
		policy := &egv1a1.BackendTrafficPolicy{
			Spec: egv1a1.BackendTrafficPolicySpec{
				RequestBuffer: &egv1a1.RequestBuffer{
					Limit: resource.MustParse("1Mi"),
					Mode:  new(egv1a1.RequestBufferModeBufferAndLimit),
				},
			},
		}

		tf, err := tr.buildTrafficFeatures(policy, nil)
		require.NoError(t, err)
		require.NotNil(t, tf)
		require.NotNil(t, tf.RequestBuffer)
		require.Nil(t, tf.RequestBodyBufferLimit)
	})

	t.Run("an unset mode defaults to BufferAndLimit", func(t *testing.T) {
		tr := &Translator{}
		policy := &egv1a1.BackendTrafficPolicy{
			Spec: egv1a1.BackendTrafficPolicySpec{
				RequestBuffer: &egv1a1.RequestBuffer{
					Limit: resource.MustParse("1Mi"),
				},
			},
		}

		tf, err := tr.buildTrafficFeatures(policy, nil)
		require.NoError(t, err)
		require.NotNil(t, tf)
		require.NotNil(t, tf.RequestBuffer)
		require.Nil(t, tf.RequestBodyBufferLimit)
	})

	t.Run("mode LimitOnly is not bound by the buffer filter uint32 ceiling", func(t *testing.T) {
		tr := &Translator{}
		policy := &egv1a1.BackendTrafficPolicy{
			Spec: egv1a1.BackendTrafficPolicySpec{
				RequestBuffer: &egv1a1.RequestBuffer{
					// Rejected under BufferAndLimit, but the route-level limit is a uint64.
					Limit: resource.MustParse("5000Mi"),
					Mode:  new(egv1a1.RequestBufferModeLimitOnly),
				},
			},
		}

		tf, err := tr.buildTrafficFeatures(policy, nil)
		require.NoError(t, err)
		require.NotNil(t, tf)
		require.Equal(t, new(uint64(5000*1024*1024)), tf.RequestBodyBufferLimit)
	})

	t.Run("an omitted limit is rejected in both modes", func(t *testing.T) {
		for _, mode := range []*egv1a1.RequestBufferMode{
			nil,
			new(egv1a1.RequestBufferModeBufferAndLimit),
			new(egv1a1.RequestBufferModeLimitOnly),
		} {
			tr := &Translator{}
			policy := &egv1a1.BackendTrafficPolicy{
				Spec: egv1a1.BackendTrafficPolicySpec{
					// Limit is optional in the schema, so it can reach the translator as a zero Quantity.
					RequestBuffer: &egv1a1.RequestBuffer{Mode: mode},
				},
			}

			tf, err := tr.buildTrafficFeatures(policy, nil)
			require.ErrorContains(t, err, "limit value 0 is out of range, must be greater than 0")
			require.NotNil(t, tf)
			require.Nil(t, tf.RequestBuffer)
			require.Nil(t, tf.RequestBodyBufferLimit)
		}
	})
}

func TestBuildPassiveHealthCheck(t *testing.T) {
	cases := []struct {
		name     string
		policy   egv1a1.HealthCheck
		expected *ir.OutlierDetection
	}{
		{
			name: "nil passive health check",
			policy: egv1a1.HealthCheck{
				Passive: nil,
			},
			expected: nil,
		},
		{
			name: "basic passive health check",
			policy: egv1a1.HealthCheck{
				Passive: &egv1a1.PassiveHealthCheck{
					Interval:             new(gwapiv1.Duration("10s")),
					BaseEjectionTime:     new(gwapiv1.Duration("30s")),
					MaxEjectionPercent:   new(int32(10)),
					Consecutive5xxErrors: new(uint32(5)),
				},
			},
			expected: &ir.OutlierDetection{
				Interval:             ir.MetaV1DurationPtr(10 * time.Second),
				BaseEjectionTime:     ir.MetaV1DurationPtr(30 * time.Second),
				MaxEjectionPercent:   new(uint32(10)),
				Consecutive5xxErrors: new(uint32(5)),
			},
		},
		{
			name: "passive health check with failure percentage threshold",
			policy: egv1a1.HealthCheck{
				Passive: &egv1a1.PassiveHealthCheck{
					Interval:                   new(gwapiv1.Duration("10s")),
					BaseEjectionTime:           new(gwapiv1.Duration("30s")),
					MaxEjectionPercent:         new(int32(10)),
					Consecutive5xxErrors:       new(uint32(5)),
					FailurePercentageThreshold: new(uint32(90)),
				},
			},
			expected: &ir.OutlierDetection{
				Interval:                   ir.MetaV1DurationPtr(10 * time.Second),
				BaseEjectionTime:           ir.MetaV1DurationPtr(30 * time.Second),
				MaxEjectionPercent:         new(uint32(10)),
				Consecutive5xxErrors:       new(uint32(5)),
				FailurePercentageThreshold: new(uint32(90)),
			},
		},
		{
			name: "passive health check with all fields",
			policy: egv1a1.HealthCheck{
				Passive: &egv1a1.PassiveHealthCheck{
					SplitExternalLocalOriginErrors: new(true),
					Interval:                       new(gwapiv1.Duration("10s")),
					ConsecutiveLocalOriginFailures: new(uint32(3)),
					ConsecutiveGatewayErrors:       new(uint32(2)),
					Consecutive5xxErrors:           new(uint32(5)),
					BaseEjectionTime:               new(gwapiv1.Duration("30s")),
					MaxEjectionPercent:             new(int32(10)),
					FailurePercentageThreshold:     new(uint32(85)),
					AlwaysEjectOneEndpoint:         new(true),
				},
			},
			expected: &ir.OutlierDetection{
				SplitExternalLocalOriginErrors: new(true),
				Interval:                       ir.MetaV1DurationPtr(10 * time.Second),
				ConsecutiveLocalOriginFailures: new(uint32(3)),
				ConsecutiveGatewayErrors:       new(uint32(2)),
				Consecutive5xxErrors:           new(uint32(5)),
				BaseEjectionTime:               ir.MetaV1DurationPtr(30 * time.Second),
				MaxEjectionPercent:             new(uint32(10)),
				FailurePercentageThreshold:     new(uint32(85)),
				AlwaysEjectOneEndpoint:         new(true),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildPassiveHealthCheck(tc.policy)
			require.Equal(t, tc.expected, got)
		})
	}
}

func TestBuildCompression(t *testing.T) {
	cases := []struct {
		name        string
		compression []*egv1a1.Compression
		compressor  []*egv1a1.Compression
		expected    []*ir.Compression
		expectErr   bool
	}{
		{
			name:        "nil compression",
			compression: nil,
			compressor:  nil,
			expected:    nil,
		},
		{
			name: "compression without minContentLength",
			compression: []*egv1a1.Compression{
				{
					Type: egv1a1.GzipCompressorType,
					Gzip: &egv1a1.GzipCompressor{},
				},
			},
			expected: []*ir.Compression{
				{
					Type:             egv1a1.GzipCompressorType,
					ChooseFirst:      true,
					MinContentLength: nil,
				},
			},
		},
		{
			name: "compression with minContentLength",
			compression: []*egv1a1.Compression{
				{
					Type:             egv1a1.GzipCompressorType,
					Gzip:             &egv1a1.GzipCompressor{},
					MinContentLength: new(resource.MustParse("100")),
				},
			},
			expected: []*ir.Compression{
				{
					Type:             egv1a1.GzipCompressorType,
					ChooseFirst:      true,
					MinContentLength: new(uint32(100)),
				},
			},
		},
		{
			name: "compressor with minContentLength",
			compressor: []*egv1a1.Compression{
				{
					Type:             egv1a1.BrotliCompressorType,
					Brotli:           &egv1a1.BrotliCompressor{},
					MinContentLength: new(resource.MustParse("200")),
				},
			},
			expected: []*ir.Compression{
				{
					Type:             egv1a1.BrotliCompressorType,
					ChooseFirst:      true,
					MinContentLength: new(uint32(200)),
				},
			},
		},
		{
			name: "multiple compressors with different minContentLength",
			compressor: []*egv1a1.Compression{
				{
					Type:             egv1a1.BrotliCompressorType,
					Brotli:           &egv1a1.BrotliCompressor{},
					MinContentLength: new(resource.MustParse("50")),
				},
				{
					Type:             egv1a1.GzipCompressorType,
					Gzip:             &egv1a1.GzipCompressor{},
					MinContentLength: new(resource.MustParse("100")),
				},
			},
			expected: []*ir.Compression{
				{
					Type:             egv1a1.BrotliCompressorType,
					ChooseFirst:      true,
					MinContentLength: new(uint32(50)),
				},
				{
					Type:             egv1a1.GzipCompressorType,
					ChooseFirst:      false,
					MinContentLength: new(uint32(100)),
				},
			},
		},
		{
			name: "compressor takes priority over compression",
			compression: []*egv1a1.Compression{
				{
					Type:             egv1a1.GzipCompressorType,
					Gzip:             &egv1a1.GzipCompressor{},
					MinContentLength: new(resource.MustParse("100")),
				},
			},
			compressor: []*egv1a1.Compression{
				{
					Type:             egv1a1.BrotliCompressorType,
					Brotli:           &egv1a1.BrotliCompressor{},
					MinContentLength: new(resource.MustParse("200")),
				},
			},
			expected: []*ir.Compression{
				{
					Type:             egv1a1.BrotliCompressorType,
					ChooseFirst:      true,
					MinContentLength: new(uint32(200)),
				},
			},
		},
		{
			name: "compressor with custom settings",
			compressor: []*egv1a1.Compression{
				{
					Type: egv1a1.GzipCompressorType,
					Gzip: &egv1a1.GzipCompressor{
						CompressionLevel: new(uint32(9)),
					},
				},
			},
			expected: []*ir.Compression{
				{
					Type:        egv1a1.GzipCompressorType,
					ChooseFirst: true,
					Gzip: &egv1a1.GzipCompressor{
						CompressionLevel: new(uint32(9)),
					},
				},
			},
		},
		{
			name: "only the first compressor of each type is used",
			compressor: []*egv1a1.Compression{
				{
					Type: egv1a1.GzipCompressorType,
					Gzip: &egv1a1.GzipCompressor{
						CompressionLevel: new(uint32(1)),
					},
				},
				{
					Type:   egv1a1.BrotliCompressorType,
					Brotli: &egv1a1.BrotliCompressor{},
				},
				{
					Type: egv1a1.GzipCompressorType,
					Gzip: &egv1a1.GzipCompressor{
						CompressionLevel: new(uint32(9)),
					},
				},
			},
			expected: []*ir.Compression{
				{
					Type:        egv1a1.GzipCompressorType,
					ChooseFirst: true,
					Gzip: &egv1a1.GzipCompressor{
						CompressionLevel: new(uint32(1)),
					},
				},
				{
					Type: egv1a1.BrotliCompressorType,
				},
			},
		},
		{
			name: "only the first compression of each type is used",
			compression: []*egv1a1.Compression{
				{
					Type:             egv1a1.ZstdCompressorType,
					MinContentLength: new(resource.MustParse("100")),
				},
				{
					Type:             egv1a1.ZstdCompressorType,
					MinContentLength: new(resource.MustParse("200")),
				},
			},
			expected: []*ir.Compression{
				{
					Type:             egv1a1.ZstdCompressorType,
					ChooseFirst:      true,
					MinContentLength: new(uint32(100)),
				},
			},
		},
		{
			name: "compression settings of other compressor types are ignored",
			compression: []*egv1a1.Compression{
				{
					Type: egv1a1.GzipCompressorType,
					Brotli: &egv1a1.BrotliCompressor{
						Quality: new(uint32(11)),
					},
				},
			},
			expected: []*ir.Compression{
				{
					Type:        egv1a1.GzipCompressorType,
					ChooseFirst: true,
				},
			},
		},
		{
			name: "minContentLength at the uint32 boundary is kept",
			compressor: []*egv1a1.Compression{
				{
					Type:             egv1a1.GzipCompressorType,
					Gzip:             &egv1a1.GzipCompressor{},
					MinContentLength: new(resource.MustParse("4294967295")),
				},
			},
			expected: []*ir.Compression{
				{
					Type:             egv1a1.GzipCompressorType,
					ChooseFirst:      true,
					MinContentLength: new(uint32(math.MaxUint32)),
				},
			},
		},
		{
			name: "minContentLength above uint32 is rejected instead of truncated",
			compressor: []*egv1a1.Compression{
				{
					Type:             egv1a1.GzipCompressorType,
					Gzip:             &egv1a1.GzipCompressor{},
					MinContentLength: new(resource.MustParse("4Gi")),
				},
			},
			expectErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildCompression(tc.compression, tc.compressor)
			if tc.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.expected, got)
		})
	}

	t.Run("compressor settings are copied", func(t *testing.T) {
		compressor := []*egv1a1.Compression{
			{
				Type: egv1a1.ZstdCompressorType,
				Zstd: &egv1a1.ZstdCompressor{
					CompressionLevel: new(uint32(3)),
				},
			},
		}
		got, err := buildCompression(nil, compressor)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.NotSame(t, compressor[0].Zstd, got[0].Zstd)
		require.NotSame(t, compressor[0].Zstd.CompressionLevel, got[0].Zstd.CompressionLevel)
	})
}

func TestBuildRateLimitRuleQueryParams(t *testing.T) {
	testCases := []struct {
		name        string
		rule        egv1a1.RateLimitRule
		expected    *ir.RateLimitRule
		expectError bool
		errorMsg    string
	}{
		{
			name: "valid query parameters",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchExact),
								Name:  "user",
								Value: new("alice"),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: []*ir.QueryParamMatch{
					{
						StringMatch: ir.StringMatch{
							Name:   "user",
							Exact:  new("alice"),
							Invert: nil,
						},
					},
				},
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				Shared:        nil,
			},
			expectError: false,
		},
		{
			name: "query parameters with empty name",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Name: "",
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected:    nil,
			expectError: true,
			errorMsg:    "name is required when QueryParamMatch is specified",
		},
		{
			name: "query parameters with headers",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						Headers: []egv1a1.HeaderMatch{
							{
								Name:  "x-user-id",
								Type:  new(egv1a1.HeaderMatchExact),
								Value: new("alice"),
							},
						},
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchExact),
								Name:  "user",
								Value: new("alice"),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: []*ir.QueryParamMatch{
					{
						StringMatch: ir.StringMatch{
							Name:   "user",
							Exact:  new("alice"),
							Invert: nil,
						},
					},
				},
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{
					{
						Name:   "x-user-id",
						Exact:  new("alice"),
						Invert: nil,
					},
				},
				MethodMatches: []*ir.StringMatch{},
				Shared:        nil,
			},
			expectError: false,
		},
		{
			name: "query parameters with sourceCIDR",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						SourceCIDR: &egv1a1.SourceMatch{
							Type:  new(egv1a1.SourceMatchDistinct),
							Value: "192.168.1.0/24",
						},
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchExact),
								Name:  "user",
								Value: new("alice"),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: []*ir.QueryParamMatch{
					{
						StringMatch: ir.StringMatch{
							Name:   "user",
							Exact:  new("alice"),
							Invert: nil,
						},
					},
				},
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				CIDRMatch: &ir.CIDRMatch{
					CIDR:     "192.168.1.0/24",
					MaskLen:  24,
					Distinct: true,
				},
				Shared: nil,
			},
			expectError: false,
		},
		{
			name: "sourceCIDR with Invert - rate limit all IPs except CIDR",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						SourceCIDR: &egv1a1.SourceMatch{
							Value:  "192.168.0.0/24",
							Invert: new(true),
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 5,
					Unit:     egv1a1.RateLimitUnitSecond,
				},
			},
			expected: &ir.RateLimitRule{
				Limit: ir.RateLimitValue{
					Requests: 5,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitSecond),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				CIDRMatch: &ir.CIDRMatch{
					CIDR:    "192.168.0.0/24",
					MaskLen: 24,
					Invert:  true,
					IsIPv6:  false,
				},
				Shared: nil,
			},
			expectError: false,
		},
		{
			name: "query parameters with RegularExpression",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchRegularExpression),
								Name:  "user",
								Value: new("alice.*"),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: []*ir.QueryParamMatch{
					{
						StringMatch: ir.StringMatch{
							Name:      "user",
							SafeRegex: new("alice.*"),
							Invert:    nil,
						},
					},
				},
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				Shared:        nil,
			},
			expectError: false,
		},
		{
			name: "query parameters with Distinct",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type: new(egv1a1.QueryParamMatchDistinct),
								Name: "user",
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: []*ir.QueryParamMatch{
					{
						StringMatch: ir.StringMatch{
							Name:     "user",
							Distinct: true,
						},
					},
				},
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				Shared:        nil,
			},
			expectError: false,
		},
		{
			name: "query parameters with Invert",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:   new(egv1a1.QueryParamMatchExact),
								Name:   "user",
								Value:  new("alice"),
								Invert: new(true),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: []*ir.QueryParamMatch{
					{
						StringMatch: ir.StringMatch{
							Name:   "user",
							Exact:  new("alice"),
							Invert: new(true),
						},
					},
				},
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				Shared:        nil,
			},
			expectError: false,
		},
		{
			name: "query parameters with invalid regex",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchRegularExpression),
								Name:  "user",
								Value: new("[invalid"),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected:    nil,
			expectError: true,
			errorMsg:    "regex",
		},
		{
			name: "query parameters Distinct with Invert (should error)",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:   new(egv1a1.QueryParamMatchDistinct),
								Name:   "user",
								Invert: new(true),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected:    nil,
			expectError: true,
			errorMsg:    "Invert is not applicable for distinct query parameter match type",
		},
		{
			name: "query parameters with missing value for Exact",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchExact),
								Name:  "user",
								Value: new(""),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected:    nil,
			expectError: true,
			errorMsg:    "value is required for Exact query parameter match",
		},
		{
			name: "query parameters with missing value for RegularExpression",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchRegularExpression),
								Name:  "user",
								Value: new(""),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected:    nil,
			expectError: true,
			errorMsg:    "value is required for RegularExpression query parameter match",
		},
		{
			name: "query parameters with multiple query params",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: []egv1a1.RateLimitSelectCondition{
					{
						QueryParams: []egv1a1.QueryParamMatch{
							{
								Type:  new(egv1a1.QueryParamMatchExact),
								Name:  "user",
								Value: new("alice"),
							},
							{
								Type:  new(egv1a1.QueryParamMatchExact),
								Name:  "role",
								Value: new("admin"),
							},
						},
					},
				},
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: []*ir.QueryParamMatch{
					{
						StringMatch: ir.StringMatch{
							Name:   "user",
							Exact:  new("alice"),
							Invert: nil,
						},
					},
					{
						StringMatch: ir.StringMatch{
							Name:   "role",
							Exact:  new("admin"),
							Invert: nil,
						},
					},
				},
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				Shared:        nil,
			},
			expectError: false,
		},
		{
			name: "query parameters with no client selectors",
			rule: egv1a1.RateLimitRule{
				ClientSelectors: nil,
				Limit: egv1a1.RateLimitValue{
					Requests: 10,
					Unit:     egv1a1.RateLimitUnitHour,
				},
			},
			expected: &ir.RateLimitRule{
				QueryParamMatches: nil,
				Limit: ir.RateLimitValue{
					Requests: 10,
					Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitHour),
				},
				HeaderMatches: []*ir.StringMatch{},
				MethodMatches: []*ir.StringMatch{},
				Shared:        nil,
			},
			expectError: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildRateLimitRule(&tc.rule)
			if tc.expectError {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.errorMsg)
				require.Nil(t, got)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.expected, got)
			}
		})
	}
}

func TestBTPRoutingTypeIndex(t *testing.T) {
	serviceRouting := egv1a1.ServiceRoutingType
	endpointRouting := egv1a1.EndpointRoutingType

	defaultHTTPRoute := &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "default",
			Name:      "route-1",
		},
	}
	defaultGateway := &GatewayContext{
		Gateway: &gwapiv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "default",
				Name:      "gateway-1",
			},
		},
	}
	defaultListenerSet := &gwapiv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "default",
			Name:      "listenerset-1",
		},
	}

	routeNN := types.NamespacedName{Namespace: "default", Name: "route-1"}
	gatewayNN := types.NamespacedName{Namespace: "default", Name: "gateway-1"}
	listenerSetNN := types.NamespacedName{Namespace: "default", Name: "listenerset-1"}

	tests := []struct {
		name            string
		btps            []*egv1a1.BackendTrafficPolicy
		routes          []client.Object
		gateways        []*GatewayContext
		listenerSets    []*gwapiv1.ListenerSet
		referenceGrants []*gwapiv1b1.ReferenceGrant
		routeKind       gwapiv1.Kind
		routeNN         types.NamespacedName
		gatewayNN       types.NamespacedName
		listenerName    *gwapiv1.SectionName
		listenerSetNN   *types.NamespacedName
		routeRuleName   *gwapiv1.SectionName
		expected        *egv1a1.RoutingType
	}{
		{
			name:      "no BTPs",
			btps:      nil,
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  nil,
		},
		{
			name: "BTP targeting route has priority over gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
		{
			name: "BTP targeting gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
		{
			name: "BTP targeting listener (sectionName) has priority over gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listener",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:       []client.Object{defaultHTTPRoute},
			gateways:     []*GatewayContext{defaultGateway},
			routeKind:    "HTTPRoute",
			routeNN:      routeNN,
			gatewayNN:    gatewayNN,
			listenerName: new(gwapiv1.SectionName("http")),
			expected:     &serviceRouting,
		},
		{
			name: "BTP with mismatched listener sectionName falls back to gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listener",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("https")),
							},
						},
						RoutingType: &endpointRouting,
					},
				},
			},
			routes:       []client.Object{defaultHTTPRoute},
			gateways:     []*GatewayContext{defaultGateway},
			routeKind:    "HTTPRoute",
			routeNN:      routeNN,
			gatewayNN:    gatewayNN,
			listenerName: new(gwapiv1.SectionName("http")),
			expected:     &serviceRouting,
		},
		{
			name: "BTP targeting ListenerSet listener has priority over ListenerSet and Gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listenerset",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listenerset-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listenerset-listener",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listenerset-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			listenerName:  new(gwapiv1.SectionName("http")),
			listenerSetNN: &listenerSetNN,
			expected:      &serviceRouting,
		},
		{
			name: "BTP targeting ListenerSet with nil RoutingType falls through to Gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listenerset",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listenerset-1"),
								},
							},
						},
						RoutingType: nil,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			listenerName:  new(gwapiv1.SectionName("http")),
			listenerSetNN: &listenerSetNN,
			expected:      &serviceRouting,
		},
		{
			name: "BTP targeting Gateway listener does not match ListenerSet-attached route",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway-listener",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			listenerName:  new(gwapiv1.SectionName("http")),
			listenerSetNN: &listenerSetNN,
			expected:      &serviceRouting,
		},
		{
			name: "route-rule BTP with nil RoutingType and nil MergeType pins to nil on a ListenerSet-attached route, does not fall through to ListenerSet listener",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listenerset-listener",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listenerset-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						RoutingType: &serviceRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route-rule-no-routing",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: new(gwapiv1.SectionName("rule-0")),
							},
						},
						RoutingType: nil,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			listenerName:  new(gwapiv1.SectionName("http")),
			listenerSetNN: &listenerSetNN,
			routeRuleName: new(gwapiv1.SectionName("rule-0")),
			expected:      nil,
		},
		{
			name: "BTP with nil RoutingType and nil MergeType pins to nil, does not inherit from gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route-no-routing",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: nil,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  nil,
		},
		{
			name: "BTP with nil RoutingType but MergeType set still inherits from gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route-no-routing",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: nil,
						MergeType:   new(egv1a1.StrategicMerge),
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
		{
			name: "oldest accepted route-rule BTP with no RoutingType blocks a younger conflicting one, does not fall through to gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-gateway"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-rule-oldest-accepted"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: new(gwapiv1.SectionName("rule-1")),
							},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-rule-younger-conflicting"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: new(gwapiv1.SectionName("rule-1")),
							},
						},
						RoutingType: &endpointRouting,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			routeRuleName: new(gwapiv1.SectionName("rule-1")),
			expected:      nil,
		},
		{
			name: "oldest accepted route BTP with no RoutingType blocks a younger conflicting one, does not fall through to gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-gateway"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route-oldest-accepted"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route-younger-conflicting"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
			},
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  nil,
		},
		{
			name: "oldest accepted listener BTP with no RoutingType blocks a younger conflicting one, falls through to gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-gateway"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-listener-oldest-accepted"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-listener-younger-conflicting"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						RoutingType: &endpointRouting,
					},
				},
			},
			gateways:     []*GatewayContext{defaultGateway},
			routeKind:    "HTTPRoute",
			routeNN:      types.NamespacedName{Namespace: "default", Name: "route-1"},
			gatewayNN:    gatewayNN,
			listenerName: new(gwapiv1.SectionName("http")),
			expected:     &endpointRouting,
		},
		{
			name: "oldest accepted gateway BTP with no RoutingType blocks a younger conflicting one",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-gateway-oldest-accepted"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-gateway-younger-conflicting"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
			},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  nil,
		},
		{
			name: "BTP in different namespace does not match",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "other-namespace",
						Name:      "btp-route",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  nil,
		},
		{
			name: "BTP using targetRefs instead of targetRef",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-multiple-targets",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								{
									LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
										Group: gwapiv1.Group("gateway.networking.k8s.io"),
										Kind:  gwapiv1.Kind("HTTPRoute"),
										Name:  gwapiv1.ObjectName("route-1"),
									},
								},
								{
									LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
										Group: gwapiv1.Group("gateway.networking.k8s.io"),
										Kind:  gwapiv1.Kind("HTTPRoute"),
										Name:  gwapiv1.ObjectName("route-2"),
									},
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:    []client.Object{defaultHTTPRoute},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
		{
			name: "full priority chain: route > listener > gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listener",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:       []client.Object{defaultHTTPRoute},
			gateways:     []*GatewayContext{defaultGateway},
			routeKind:    "HTTPRoute",
			routeNN:      routeNN,
			gatewayNN:    gatewayNN,
			listenerName: new(gwapiv1.SectionName("http")),
			expected:     &serviceRouting,
		},
		{
			name: "route-rule BTP has highest priority over route-level",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route-rule",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: new(gwapiv1.SectionName("rule-0")),
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			routeRuleName: new(gwapiv1.SectionName("rule-0")),
			expected:      &serviceRouting,
		},
		{
			name: "route-rule BTP with mismatched sectionName falls back to route",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route-rule",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: new(gwapiv1.SectionName("rule-1")),
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			routeRuleName: new(gwapiv1.SectionName("rule-0")),
			expected:      &serviceRouting,
		},
		{
			name: "route-rule BTP with nil routeRuleName does not match at rule level",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route-rule",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: new(gwapiv1.SectionName("rule-0")),
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			routeRuleName: nil,
			expected:      nil,
		},
		{
			name: "BTP with targetSelector matching route labels",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-selector",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetSelectors: []egv1a1.TargetSelector{
								{
									Kind:        gwapiv1.Kind("HTTPRoute"),
									MatchLabels: map[string]string{"app": "web"},
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes: []client.Object{
				&gwapiv1.HTTPRoute{
					TypeMeta: metav1.TypeMeta{Kind: "HTTPRoute", APIVersion: "gateway.networking.k8s.io/v1"},
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "route-1",
						Labels:    map[string]string{"app": "web"},
					},
				},
			},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
		{
			name: "BTP with targetSelector matching gateway labels",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-selector",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetSelectors: []egv1a1.TargetSelector{
								{
									Kind:        gwapiv1.Kind("Gateway"),
									MatchLabels: map[string]string{"env": "prod"},
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes: []client.Object{defaultHTTPRoute},
			gateways: []*GatewayContext{
				{
					Gateway: &gwapiv1.Gateway{
						TypeMeta: metav1.TypeMeta{Kind: "Gateway", APIVersion: "gateway.networking.k8s.io/v1"},
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "default",
							Name:      "gateway-1",
							Labels:    map[string]string{"env": "prod"},
						},
					},
				},
			},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
		{
			name: "BTP with targetSelector not matching labels returns nil",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-selector",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetSelectors: []egv1a1.TargetSelector{
								{
									Kind:        gwapiv1.Kind("HTTPRoute"),
									MatchLabels: map[string]string{"app": "web"},
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes: []client.Object{
				&gwapiv1.HTTPRoute{
					TypeMeta: metav1.TypeMeta{Kind: "HTTPRoute", APIVersion: "gateway.networking.k8s.io/v1"},
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "route-1",
						Labels:    map[string]string{"app": "api"},
					},
				},
			},
			gateways:  []*GatewayContext{defaultGateway},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  nil,
		},
		{
			name: "explicit route targetRef takes priority over targetSelector gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-selector-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetSelectors: []egv1a1.TargetSelector{
								{
									Kind:        gwapiv1.Kind("Gateway"),
									MatchLabels: map[string]string{"env": "prod"},
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes: []client.Object{defaultHTTPRoute},
			gateways: []*GatewayContext{
				{
					Gateway: &gwapiv1.Gateway{
						TypeMeta: metav1.TypeMeta{Kind: "Gateway", APIVersion: "gateway.networking.k8s.io/v1"},
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "default",
							Name:      "gateway-1",
							Labels:    map[string]string{"env": "prod"},
						},
					},
				},
			},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
		{
			name: "full priority chain: routeRule > route > listener > gateway",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-gateway",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-listener",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						RoutingType: &endpointRouting,
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "btp-route-rule",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: new(gwapiv1.SectionName("rule-0")),
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes:        []client.Object{defaultHTTPRoute},
			gateways:      []*GatewayContext{defaultGateway},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     gatewayNN,
			listenerName:  new(gwapiv1.SectionName("http")),
			routeRuleName: new(gwapiv1.SectionName("rule-0")),
			expected:      &serviceRouting,
		},
		{
			name: "BTP with targetSelector matching route in different namespace (cross-namespace)",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "policy-ns",
						Name:      "btp-selector",
					},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetSelectors: []egv1a1.TargetSelector{
								{
									Kind: gwapiv1.Kind("HTTPRoute"),
									Namespaces: &egv1a1.TargetSelectorNamespaces{
										From: egv1a1.TargetNamespaceFromAll,
									},
									MatchLabels: map[string]string{"app": "web"},
								},
							},
						},
						RoutingType: &serviceRouting,
					},
				},
			},
			routes: []client.Object{
				&gwapiv1.HTTPRoute{
					TypeMeta: metav1.TypeMeta{Kind: "HTTPRoute", APIVersion: "gateway.networking.k8s.io/v1"},
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "route-ns",
						Name:      "route-1",
						Labels:    map[string]string{"app": "web"},
					},
				},
			},
			gateways: []*GatewayContext{defaultGateway},
			referenceGrants: []*gwapiv1b1.ReferenceGrant{
				{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "route-ns",
						Name:      "grant-btp",
					},
					Spec: gwapiv1b1.ReferenceGrantSpec{
						From: []gwapiv1b1.ReferenceGrantFrom{
							{
								Group:     gwapiv1b1.Group(egv1a1.GroupVersion.Group),
								Kind:      gwapiv1b1.Kind(egv1a1.KindBackendTrafficPolicy),
								Namespace: gwapiv1b1.Namespace("policy-ns"),
							},
						},
						To: []gwapiv1b1.ReferenceGrantTo{
							{
								Group: gwapiv1b1.Group(gwapiv1.GroupName),
								Kind:  gwapiv1b1.Kind("HTTPRoute"),
							},
						},
					},
				},
			},
			routeKind: "HTTPRoute",
			routeNN:   types.NamespacedName{Namespace: "route-ns", Name: "route-1"},
			gatewayNN: gatewayNN,
			expected:  &serviceRouting,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := BuildBTPIndexes(tt.btps, tt.routes, tt.gateways, tt.listenerSets, tt.referenceGrants, nil, false)
			got := idx.RoutingType.LookupBTPRoutingType(tt.routeKind, tt.routeNN, tt.gatewayNN, tt.listenerName, tt.listenerSetNN, tt.routeRuleName)
			require.Equal(t, tt.expected, got)
		})
	}
}

func TestBtpSpecHasClusterScopedFields(t *testing.T) {
	circuitBreakerSet := &egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}}
	useClientProtocolTrue := true

	tests := []struct {
		name string
		spec *egv1a1.BackendTrafficPolicySpec
		want bool
	}{
		{
			name: "nil spec",
			spec: nil,
			want: false,
		},
		{
			name: "empty spec has no cluster-scoped settings",
			spec: &egv1a1.BackendTrafficPolicySpec{},
			want: false,
		},
		{
			name: "ClusterSettings field set",
			spec: &egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: *circuitBreakerSet}},
			want: true,
		},
		{
			name: "UseClientProtocol set, no ClusterSettings field",
			spec: &egv1a1.BackendTrafficPolicySpec{UseClientProtocol: &useClientProtocolTrue},
			want: true,
		},
		{
			name: "AdmissionControl set, no ClusterSettings field",
			spec: &egv1a1.BackendTrafficPolicySpec{AdmissionControl: &egv1a1.AdmissionControl{}},
			want: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, btpSpecHasClusterScopedFields(tc.spec))
		})
	}
}

func TestBuildBTPClusterSettingsIndexCrossNamespace(t *testing.T) {
	circuitBreaker := &egv1a1.CircuitBreaker{}

	btps := []*egv1a1.BackendTrafficPolicy{
		{
			ObjectMeta: metav1.ObjectMeta{Namespace: "policy-ns", Name: "btp-selector"},
			Spec: egv1a1.BackendTrafficPolicySpec{
				PolicyTargetReferences: egv1a1.PolicyTargetReferences{
					TargetSelectors: []egv1a1.TargetSelector{
						{
							Kind:        gwapiv1.Kind("HTTPRoute"),
							Namespaces:  &egv1a1.TargetSelectorNamespaces{From: egv1a1.TargetNamespaceFromAll},
							MatchLabels: map[string]string{"app": "web"},
						},
					},
				},
				BackendSettings: egv1a1.BackendSettings{
					ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: circuitBreaker},
				},
			},
		},
	}
	routes := []client.Object{
		&gwapiv1.HTTPRoute{
			TypeMeta:   metav1.TypeMeta{Kind: "HTTPRoute", APIVersion: "gateway.networking.k8s.io/v1"},
			ObjectMeta: metav1.ObjectMeta{Namespace: "route-ns", Name: "route-1", Labels: map[string]string{"app": "web"}},
		},
	}
	referenceGrants := []*gwapiv1b1.ReferenceGrant{
		{
			ObjectMeta: metav1.ObjectMeta{Namespace: "route-ns", Name: "grant-btp"},
			Spec: gwapiv1b1.ReferenceGrantSpec{
				From: []gwapiv1b1.ReferenceGrantFrom{
					{
						Group:     gwapiv1b1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1b1.Kind(egv1a1.KindBackendTrafficPolicy),
						Namespace: gwapiv1b1.Namespace("policy-ns"),
					},
				},
				To: []gwapiv1b1.ReferenceGrantTo{
					{Group: gwapiv1b1.Group(gwapiv1.GroupName), Kind: gwapiv1b1.Kind("HTTPRoute")},
				},
			},
		},
	}

	idx := BuildBTPIndexes(btps, routes, nil, nil, referenceGrants, nil, true)

	got := idx.ClusterSettings.HasClusterSettingsBelowGateway(
		"HTTPRoute",
		types.NamespacedName{Namespace: "route-ns", Name: "route-1"},
		types.NamespacedName{},
		nil,
		nil,
		nil,
	)
	require.True(t, got)
}

func TestBTPClusterSettingsIndex(t *testing.T) {
	httpRoute := &gwapiv1.HTTPRoute{
		TypeMeta:   metav1.TypeMeta{Kind: "HTTPRoute", APIVersion: "gateway.networking.k8s.io/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "route-1"},
	}
	routeNN := types.NamespacedName{Namespace: "default", Name: "route-1"}
	ruleName := gwapiv1.SectionName("rule-1")
	ruleAName := gwapiv1.SectionName("rule-a")
	ruleBName := gwapiv1.SectionName("rule-b")

	defaultListenerSet := &gwapiv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "listenerset-1"},
	}
	listenerSetNN := types.NamespacedName{Namespace: "default", Name: "listenerset-1"}
	otherListenerSet := &gwapiv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "listenerset-2"},
	}
	lsListenerName := gwapiv1.SectionName("ls-http")

	tests := []struct {
		name          string
		btps          []*egv1a1.BackendTrafficPolicy
		routes        []client.Object
		gateways      []*GatewayContext
		listenerSets  []*gwapiv1.ListenerSet
		routeKind     gwapiv1.Kind
		routeNN       types.NamespacedName
		gatewayNN     types.NamespacedName
		listenerName  *gwapiv1.SectionName
		listenerSetNN *types.NamespacedName
		routeRuleName *gwapiv1.SectionName
		expected      bool
	}{
		{
			name: "rule-targeted BTP with MergeType unset disqualifies merging",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-no-mergetype"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: &ruleName,
							},
						},
					},
				},
			},
			routes:        []client.Object{httpRoute},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			routeRuleName: &ruleName,
			expected:      true,
		},
		{
			name: "rule-targeted BTP with MergeType set does not disqualify merging",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-with-mergetype"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: &ruleName,
							},
						},
						MergeType: new(egv1a1.StrategicMerge),
					},
				},
			},
			routes:        []client.Object{httpRoute},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			routeRuleName: &ruleName,
			expected:      false,
		},
		{
			name: "route-targeted BTP with MergeType unset disqualifies merging",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route-no-mergetype"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
					},
				},
			},
			routes:    []client.Object{httpRoute},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			expected:  true,
		},
		{
			name: "route-targeted BTP with MergeType set does not disqualify merging",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route-with-mergetype"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						MergeType: new(egv1a1.StrategicMerge),
					},
				},
			},
			routes:    []client.Object{httpRoute},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			expected:  false,
		},
		{
			name: "Gateway-targeted BTP with MergeType nil does not disqualify merging",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-gateway"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
					},
				},
			},
			gateways:  []*GatewayContext{{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gateway-1"}}}},
			routeKind: "HTTPRoute",
			routeNN:   types.NamespacedName{Namespace: "default", Name: "route-1"},
			gatewayNN: types.NamespacedName{Namespace: "default", Name: "gateway-1"},
			expected:  false,
		},
		{
			name: "rule-level presence shields route-level: rule-a has its own policy",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-rule-a"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: &ruleAName,
							},
						},
						MergeType: new(egv1a1.StrategicMerge),
					},
				},
			},
			routes:        []client.Object{httpRoute},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			routeRuleName: &ruleAName,
			expected:      false,
		},
		{
			name: "rule-level presence shields route-level: rule-b has none, route-level still applies",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-rule-a"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: &ruleAName,
							},
						},
						MergeType: new(egv1a1.StrategicMerge),
					},
				},
			},
			routes:        []client.Object{httpRoute},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			routeRuleName: &ruleBName,
			expected:      true,
		},
		{
			name: "oldest accepted route-rule BTP with MergeType set and no cluster-scoped field blocks a younger conflicting one that sets one",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-rule-oldest-accepted"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: &ruleName,
							},
						},
						MergeType: new(egv1a1.StrategicMerge),
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-rule-younger-conflicting"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
								SectionName: &ruleName,
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
			},
			routes:        []client.Object{httpRoute},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			routeRuleName: &ruleName,
			expected:      false,
		},
		{
			name: "oldest accepted route BTP with MergeType set and no cluster-scoped field blocks a younger conflicting one that sets one",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route-oldest-accepted"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						MergeType: new(egv1a1.StrategicMerge),
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-route-younger-conflicting"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("route-1"),
								},
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
			},
			routes:    []client.Object{httpRoute},
			routeKind: "HTTPRoute",
			routeNN:   routeNN,
			expected:  false,
		},
		{
			name: "oldest accepted listener BTP with no cluster-scoped field blocks a younger conflicting one",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-oldest-accepted"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-younger-conflicting"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
								SectionName: new(gwapiv1.SectionName("http")),
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
			},
			gateways:     []*GatewayContext{{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gateway-1"}}}},
			routeKind:    "HTTPRoute",
			routeNN:      types.NamespacedName{Namespace: "default", Name: "route-1"},
			gatewayNN:    types.NamespacedName{Namespace: "default", Name: "gateway-1"},
			listenerName: new(gwapiv1.SectionName("http")),
			expected:     false,
		},
		{
			name: "bare ListenerSet-targeted BTP with cluster-scoped field disqualifies merging",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-listenerset"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listenerset-1"),
								},
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
			},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     types.NamespacedName{Namespace: "default", Name: "gateway-1"},
			listenerName:  &lsListenerName,
			listenerSetNN: &listenerSetNN,
			expected:      true,
		},
		{
			name: "ListenerSet-listener-targeted BTP with cluster-scoped field disqualifies merging for that specific listener",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-listenerset-listener"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listenerset-1"),
								},
								SectionName: &lsListenerName,
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
			},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     types.NamespacedName{Namespace: "default", Name: "gateway-1"},
			listenerName:  &lsListenerName,
			listenerSetNN: &listenerSetNN,
			expected:      true,
		},
		{
			name: "bare ListenerSet-targeted BTP on a different ListenerSet does not disqualify merging",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-other-listenerset"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listenerset-2"),
								},
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
			},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet, otherListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     types.NamespacedName{Namespace: "default", Name: "gateway-1"},
			listenerName:  &lsListenerName,
			listenerSetNN: &listenerSetNN,
			expected:      false,
		},
		{
			name: "listenerSetNN set with no ListenerSet-level BTP falls through to bare Gateway scope",
			btps: []*egv1a1.BackendTrafficPolicy{
				{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-gateway-for-ls-fallthrough"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("gateway-1"),
								},
							},
						},
						BackendSettings: egv1a1.BackendSettings{
							ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}},
						},
					},
				},
			},
			listenerSets:  []*gwapiv1.ListenerSet{defaultListenerSet},
			routeKind:     "HTTPRoute",
			routeNN:       routeNN,
			gatewayNN:     types.NamespacedName{Namespace: "default", Name: "gateway-1"},
			listenerName:  &lsListenerName,
			listenerSetNN: &listenerSetNN,
			expected:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := BuildBTPIndexes(tt.btps, tt.routes, tt.gateways, tt.listenerSets, nil, nil, true)
			got := idx.ClusterSettings.HasClusterSettingsBelowGateway(tt.routeKind, tt.routeNN, tt.gatewayNN, tt.listenerName, tt.listenerSetNN, tt.routeRuleName)
			require.Equal(t, tt.expected, got)
		})
	}
}

// TestBtpSpecHasClusterScopedFieldsExhaustive locks in today's field-by-field classification for
// btpSpecHasClusterScopedFields, so a new field must be explicitly classified here too.
func TestBtpSpecHasClusterScopedFieldsExhaustive(t *testing.T) {
	expected := map[string]bool{
		"LoadBalancer":      true,
		"Retry":             false,
		"ProxyProtocol":     true,
		"TCPKeepalive":      true,
		"HealthCheck":       true,
		"CircuitBreaker":    true,
		"Timeout":           true,
		"Connection":        true,
		"DNS":               true,
		"HTTP2":             true,
		"HTTP3":             true,
		"MergeType":         false,
		"RateLimit":         false,
		"BandwidthLimit":    false,
		"FaultInjection":    false,
		"AdmissionControl":  true,
		"UseClientProtocol": true,
		"HTTP1":             true,
		"Compression":       false,
		"Compressor":        false,
		"ResponseOverride":  false,
		"HTTPUpgrade":       false,
		"RequestBuffer":     false,
		"Telemetry":         false,
		"RoutingType":       false,
	}

	actualFields := structFieldNames(reflect.TypeOf(egv1a1.BackendTrafficPolicySpec{}), map[string]bool{"PolicyTargetReferences": true})

	for _, name := range actualFields {
		want, ok := expected[name]
		if !ok {
			t.Fatalf("BackendTrafficPolicySpec field %q has no entry in this test's classification map - "+
				"decide whether it must disqualify MergeBackends cluster deduplication (see "+
				"btpSpecHasClusterScopedFields) and add it here", name)
		}
		t.Run(name, func(t *testing.T) {
			spec := structWithFieldSet[egv1a1.BackendTrafficPolicySpec](name)
			require.Equal(t, want, btpSpecHasClusterScopedFields(spec),
				"btpSpecHasClusterScopedFields's behavior for field %q doesn't match this test's classification map", name)
		})
	}

	for name := range expected {
		if !slices.Contains(actualFields, name) {
			t.Errorf("classification map has stale entry %q - field no longer exists on BackendTrafficPolicySpec", name)
		}
	}
}

// TestApplyGatewayPolicyToMergedClusterExhaustive locks in which cluster-scoped feature a merged
// BackendCluster keeps per upstream protocol, so a newly added ClusterTrafficFeatures field has to
// be classified here - and in applyGatewayPolicyToMergedCluster - rather than silently reaching the
// cluster a udp_proxy or tcp_proxy routes to.
//
// The UDP and TCP expectations mirror ir.UDPRoute and ir.TCPRoute as a whole-Gateway
// BackendTrafficPolicy populates them, which is what the same policy produces for that protocol
// without MergeBackends.
func TestApplyGatewayPolicyToMergedClusterExhaustive(t *testing.T) {
	expected := map[ir.AppProtocol]map[string]bool{
		ir.UDP: {
			"LoadBalancer":      true,
			"ProxyProtocol":     false,
			"HealthCheck":       false,
			"AdmissionControl":  false,
			"CircuitBreaker":    true,
			"Timeout":           false,
			"TCPKeepalive":      false,
			"BackendConnection": false,
			"HTTP2":             false,
			"HTTP3":             false,
			"HTTP1":             false,
			"DNS":               true,
		},
		ir.TCP: {
			"LoadBalancer":      true,
			"ProxyProtocol":     true,
			"HealthCheck":       true,
			"AdmissionControl":  false,
			"CircuitBreaker":    true,
			"Timeout":           true,
			"TCPKeepalive":      true,
			"BackendConnection": true,
			"HTTP2":             false,
			"HTTP3":             false,
			"HTTP1":             false,
			"DNS":               true,
		},
		ir.HTTP: {
			"LoadBalancer":      true,
			"ProxyProtocol":     true,
			"HealthCheck":       true,
			"AdmissionControl":  true,
			"CircuitBreaker":    true,
			"Timeout":           true,
			"TCPKeepalive":      true,
			"BackendConnection": true,
			"HTTP2":             true,
			"HTTP3":             true,
			"HTTP1":             true,
			"DNS":               true,
		},
	}

	actualFields := structFieldNames(reflect.TypeOf(ir.ClusterTrafficFeatures{}), nil)

	for protocol, byField := range expected {
		for _, name := range actualFields {
			want, ok := byField[name]
			if !ok {
				t.Fatalf("ClusterTrafficFeatures field %q has no entry for protocol %s in this test's "+
					"classification map - decide whether a merged %s cluster may carry it (see "+
					"applyGatewayPolicyToMergedCluster) and add it here", name, protocol, protocol)
			}
			t.Run(string(protocol)+"/"+name, func(t *testing.T) {
				bc := mergedClusterForProtocol(protocol)
				features := structWithFieldSet[ir.ClusterTrafficFeatures](name)
				// An empty CircuitBreaker is nilled by UDPOnly(), so populate MaxConnections when
				// testing that field - matching what a Gateway-targeted policy actually sets.
				if name == "CircuitBreaker" {
					features.CircuitBreaker.MaxConnections = new(uint32(1024))
				}
				applyGatewayPolicyToMergedCluster(bc, features, nil)
				require.NotNil(t, bc.Traffic)
				kept := !reflect.ValueOf(bc.Traffic).Elem().FieldByName(name).IsNil()
				require.Equal(t, want, kept,
					"applyGatewayPolicyToMergedCluster's behavior for field %q on a %s cluster doesn't "+
						"match this test's classification map", name, protocol)
			})
		}

		for name := range byField {
			if !slices.Contains(actualFields, name) {
				t.Errorf("classification map for protocol %s has stale entry %q - field no longer exists "+
					"on ClusterTrafficFeatures", protocol, name)
			}
		}
	}
}

// TestApplyGatewayPolicyToMergedClusterUseClientProtocol checks UseClientProtocol, which rides
// alongside the traffic features on the BackendCluster rather than inside them: only an
// HTTP-family cluster may carry it, since it reaches a cluster solely through ir.HTTPRoute.
func TestApplyGatewayPolicyToMergedClusterUseClientProtocol(t *testing.T) {
	tests := []struct {
		protocol ir.AppProtocol
		want     *bool
	}{
		{protocol: ir.UDP, want: nil},
		{protocol: ir.TCP, want: nil},
		{protocol: ir.HTTP, want: new(true)},
		{protocol: ir.GRPC, want: new(true)},
	}
	for _, test := range tests {
		t.Run(string(test.protocol), func(t *testing.T) {
			bc := mergedClusterForProtocol(test.protocol)
			// Pre-set it, so a protocol that must not carry it is seen to clear it rather than
			// merely leave it alone.
			bc.UseClientProtocol = new(true)
			applyGatewayPolicyToMergedCluster(bc, &ir.ClusterTrafficFeatures{}, new(true))
			require.Equal(t, test.want, bc.UseClientProtocol)
		})
	}
}

func TestIsBackendGroupKind(t *testing.T) {
	tests := []struct {
		name string
		gk   schema.GroupKind
		want bool
	}{
		{
			name: "core Service",
			gk:   schema.GroupKind{Group: "", Kind: gwapiresource.KindService},
			want: true,
		},
		{
			name: "Service in the Gateway API group is not a backend",
			gk:   schema.GroupKind{Group: gwapiv1.GroupName, Kind: gwapiresource.KindService},
			want: false,
		},
		{
			name: "ServiceImport in the multicluster group",
			gk:   schema.GroupKind{Group: GroupMultiClusterService, Kind: gwapiresource.KindServiceImport},
			want: true,
		},
		{
			name: "ServiceImport in the core group is not a backend",
			gk:   schema.GroupKind{Group: "", Kind: gwapiresource.KindServiceImport},
			want: false,
		},
		{
			name: "Backend in the Envoy Gateway group",
			gk:   schema.GroupKind{Group: egv1a1.GroupName, Kind: gwapiresource.KindBackend},
			want: true,
		},
		{
			name: "Backend without a group is not a backend",
			gk:   schema.GroupKind{Group: "", Kind: gwapiresource.KindBackend},
			want: false,
		},
		{
			name: "Gateway",
			gk:   schema.GroupKind{Group: gwapiv1.GroupName, Kind: gwapiresource.KindGateway},
			want: false,
		},
		{
			name: "HTTPRoute",
			gk:   schema.GroupKind{Group: gwapiv1.GroupName, Kind: gwapiresource.KindHTTPRoute},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isBackendGroupKind(tc.gk))
		})
	}
}

func TestBackendGroupForKind(t *testing.T) {
	tests := []struct {
		name      string
		kind      gwapiv1.Kind
		wantGroup string
		wantOK    bool
	}{
		{
			name:      "Service",
			kind:      gwapiresource.KindService,
			wantGroup: "",
			wantOK:    true,
		},
		{
			name:      "ServiceImport",
			kind:      gwapiresource.KindServiceImport,
			wantGroup: GroupMultiClusterService,
			wantOK:    true,
		},
		{
			name:      "Backend",
			kind:      gwapiresource.KindBackend,
			wantGroup: egv1a1.GroupName,
			wantOK:    true,
		},
		{
			name:   "HTTPRoute is not a backend",
			kind:   gwapiresource.KindHTTPRoute,
			wantOK: false,
		},
		{
			name:   "Gateway is not a backend",
			kind:   gwapiresource.KindGateway,
			wantOK: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			group, ok := backendGroupForKind(tc.kind)
			require.Equal(t, tc.wantOK, ok)
			require.Equal(t, tc.wantGroup, group)
		})
	}
}

// TestApplyGatewayPolicyToMergedClusterDropsRouteScopedTimeout checks that the route-scoped timeout
// members, which are never read from a cluster, stay off a merged cluster whatever its protocol.
func TestApplyGatewayPolicyToMergedClusterDropsRouteScopedTimeout(t *testing.T) {
	cf := &ir.ClusterTrafficFeatures{
		Timeout: &ir.Timeout{HTTP: &ir.HTTPTimeout{
			ClusterHTTPTimeout: ir.ClusterHTTPTimeout{
				ConnectionIdleTimeout: new(metav1.Duration{Duration: 16 * time.Second}),
			},
			RequestTimeout: new(metav1.Duration{Duration: 18 * time.Second}),
		}},
	}

	for _, protocol := range []ir.AppProtocol{ir.TCP, ir.HTTP} {
		t.Run(string(protocol), func(t *testing.T) {
			bc := mergedClusterForProtocol(protocol)
			applyGatewayPolicyToMergedCluster(bc, cf, nil)
			require.NotNil(t, bc.Traffic.Timeout.HTTP)
			require.Equal(t, 16*time.Second, bc.Traffic.Timeout.HTTP.ConnectionIdleTimeout.Duration)
			require.Nil(t, bc.Traffic.Timeout.HTTP.RequestTimeout)
		})
	}
}

// mergedClusterForProtocol builds a minimal merged BackendCluster serving protocol.
// mergedClusterForProtocol builds a cluster that can carry every field a merged cluster of
// that protocol may honor; TLS is set because HTTP/3 is dropped from a plaintext backend.
func mergedClusterForProtocol(protocol ir.AppProtocol) *ir.BackendCluster {
	return &ir.BackendCluster{
		Name:    "bc-1",
		Setting: &ir.DestinationSetting{Protocol: protocol, TLS: &ir.TLSUpstreamConfig{}},
	}
}

// TestValidateBackendHTTP3 checks that a route is judged on its route-scoped settings only:
// merged refs are the cluster's business and unresolvable backendRefs never dial.
func TestApplyRouteHTTP3(t *testing.T) {
	http3 := func() *ir.TrafficFeatures {
		return &ir.TrafficFeatures{ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
			HTTP3: &ir.BackendHTTP3Settings{Mode: string(egv1a1.BackendHTTP3ModeAuto)},
		}}
	}
	metadata := &ir.ResourceMetadata{Kind: "HTTPRoute", Name: "route", Namespace: "default"}
	tlsSetting := &ir.DestinationSetting{Protocol: ir.HTTP, TLS: &ir.TLSUpstreamConfig{}}
	plainSetting := &ir.DestinationSetting{Protocol: ir.HTTP}

	tests := []struct {
		name         string
		route        *ir.HTTPRoute
		wantDropped  bool
		wantWarnings int
	}{
		{
			name:  "no http3 on the route",
			route: &ir.HTTPRoute{Metadata: metadata, Destination: &ir.RouteDestination{Settings: []*ir.DestinationSetting{plainSetting}}},
		},
		{
			name:  "redirect route has no destination",
			route: &ir.HTTPRoute{Metadata: metadata, Traffic: http3()},
		},
		{
			name:  "tls settings keep http3",
			route: &ir.HTTPRoute{Metadata: metadata, Traffic: http3(), Destination: &ir.RouteDestination{Settings: []*ir.DestinationSetting{tlsSetting}}},
		},
		{
			name:         "plaintext setting drops http3 with a warning",
			route:        &ir.HTTPRoute{Metadata: metadata, Traffic: http3(), Destination: &ir.RouteDestination{Settings: []*ir.DestinationSetting{tlsSetting, plainSetting}}},
			wantDropped:  true,
			wantWarnings: 1,
		},
		{
			name: "merged refs are not the route's to judge",
			route: &ir.HTTPRoute{Metadata: metadata, Traffic: http3(), Destination: &ir.RouteDestination{BackendClusterRefs: []*ir.BackendClusterRef{
				{Name: "service/default/plain/8080/http"},
			}}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			warnings := http3Warnings{}
			applyRouteHTTP3(tc.route, warnings)
			dropped := tc.route.Traffic != nil && tc.route.Traffic.HTTP3 == nil
			require.Equal(t, tc.wantDropped, dropped)
			require.Len(t, warnings, tc.wantWarnings)
		})
	}
}

func TestHTTP3WarningsMessage(t *testing.T) {
	w := http3Warnings{}
	require.Empty(t, w.message())

	route := func(name, rule string) *ir.HTTPRoute {
		return &ir.HTTPRoute{
			Name:     "httproute/default/" + name + "/rule/" + rule + "/match/0/*",
			Metadata: &ir.ResourceMetadata{Kind: "HTTPRoute", Namespace: "default", Name: name, SectionName: rule},
		}
	}
	w.addMergedCluster(&ir.BackendCluster{Name: "service/default/svc-2/8080/http"}, []string{"reason b"})
	w.addRoute(http3Warning{disabled: true, reason: "reason a"}, route("route-2", "0"))
	w.addRoute(http3Warning{disabled: true, reason: "reason a"}, route("route-1", "0"))
	// A second rule of the same HTTPRoute is listed once.
	w.addRoute(http3Warning{disabled: true, reason: "reason a"}, route("route-1", "1"))
	w.addRoute(http3Warning{reason: "reason c"}, route("route-3", "0"))
	require.Equal(t,
		"HTTP/3 is disabled because reason a, for these routes: [default/route-1 default/route-2]; "+
			"HTTP/3 is disabled because reason b, for these backends: [service/default/svc-2/8080/http]; "+
			"HTTP/3 ignores a setting because reason c, for these routes: [default/route-3]",
		w.message())
}

// TestApplyGatewayPolicyToMergedClusterHTTP3 checks that a merged cluster only keeps HTTP3
// when its backend can actually use it, and reports why otherwise.
func TestApplyGatewayPolicyToMergedClusterHTTP3(t *testing.T) {
	tf := &ir.TrafficFeatures{
		ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
			HTTP3: &ir.BackendHTTP3Settings{Mode: string(egv1a1.BackendHTTP3ModeAuto)},
		},
	}

	tests := []struct {
		name        string
		setting     *ir.DestinationSetting
		wantHTTP3   bool
		wantReasons int
	}{
		{
			name:      "tls http backend keeps http3",
			setting:   &ir.DestinationSetting{Protocol: ir.HTTP, TLS: &ir.TLSUpstreamConfig{}},
			wantHTTP3: true,
		},
		{
			name:        "plaintext http backend drops http3",
			setting:     &ir.DestinationSetting{Protocol: ir.HTTP},
			wantReasons: 1,
		},
		{
			name:        "http2 backend drops http3",
			setting:     &ir.DestinationSetting{Protocol: ir.HTTP2, TLS: &ir.TLSUpstreamConfig{}},
			wantReasons: 1,
		},
		{
			// A TCP cluster never carries HTTP-only settings, so nothing is dropped or reported.
			name:    "tcp backend never carries http3",
			setting: &ir.DestinationSetting{Protocol: ir.TCP},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bc := &ir.BackendCluster{Name: "bc-1", Setting: tc.setting}
			reasons := applyGatewayPolicyToMergedCluster(bc, &tf.ClusterTrafficFeatures, nil)
			require.Len(t, reasons, tc.wantReasons)
			require.NotNil(t, bc.Traffic)
			require.Equal(t, tc.wantHTTP3, bc.Traffic.HTTP3 != nil)
		})
	}
}

func TestBackendPolicyKeyFromTarget(t *testing.T) {
	target := policyTargetReferenceWithSectionName{
		Kind:      gwapiv1.Kind(gwapiresource.KindService),
		Name:      gwapiv1.ObjectName("svc-1"),
		Namespace: gwapiv1.Namespace("default"),
	}
	want := backendPolicyKey{Kind: "Service", Namespace: "default", Name: "svc-1"}
	require.Equal(t, want, backendPolicyKeyFromTarget(target))
}

func TestBackendPolicyKeyFromMetadata(t *testing.T) {
	md := &ir.ResourceMetadata{Kind: "Service", Namespace: "default", Name: "svc-1", SectionName: "8080"}
	want := backendPolicyKey{Kind: "Service", Namespace: "default", Name: "svc-1"}
	require.Equal(t, want, backendPolicyKeyFromMetadata(md))
	require.Equal(t, backendPolicyKey{}, backendPolicyKeyFromMetadata(nil))
}

func TestGatewayReferencesBackend(t *testing.T) {
	key := backendPolicyKey{Kind: "Service", Namespace: "default", Name: "svc-1"}
	otherMD := &ir.ResourceMetadata{Kind: "Service", Namespace: "default", Name: "svc-2"}
	matchMD := &ir.ResourceMetadata{Kind: "Service", Namespace: "default", Name: "svc-1"}

	tests := []struct {
		name string
		x    *ir.Xds
		want bool
	}{
		{name: "empty", x: &ir.Xds{}, want: false},
		{
			name: "matches BackendClusters",
			x:    &ir.Xds{BackendClusters: []*ir.BackendCluster{{Metadata: otherMD}, {Metadata: matchMD}}},
			want: true,
		},
		{
			name: "matches HTTP destination setting",
			x: &ir.Xds{HTTP: []*ir.HTTPListener{{Routes: []*ir.HTTPRoute{
				{Destination: &ir.RouteDestination{Settings: []*ir.DestinationSetting{{Metadata: otherMD}, {Metadata: matchMD}}}},
			}}}},
			want: true,
		},
		{
			name: "matches TCP destination setting",
			x: &ir.Xds{TCP: []*ir.TCPListener{{Routes: []*ir.TCPRoute{
				{Destination: &ir.RouteDestination{Settings: []*ir.DestinationSetting{{Metadata: matchMD}}}},
			}}}},
			want: true,
		},
		{
			name: "matches UDP destination setting",
			x: &ir.Xds{UDP: []*ir.UDPListener{{Route: &ir.UDPRoute{
				Destination: &ir.RouteDestination{Settings: []*ir.DestinationSetting{{Metadata: matchMD}}},
			}}}},
			want: true,
		},
		{
			name: "no match anywhere",
			x: &ir.Xds{
				BackendClusters: []*ir.BackendCluster{{Metadata: otherMD}},
				HTTP: []*ir.HTTPListener{{Routes: []*ir.HTTPRoute{
					{Destination: &ir.RouteDestination{Settings: []*ir.DestinationSetting{{Metadata: otherMD}}}},
				}}},
			},
			want: false,
		},
		{
			name: "nil destinations and routes are skipped, not matched",
			x: &ir.Xds{
				HTTP: []*ir.HTTPListener{{Routes: []*ir.HTTPRoute{{Destination: nil}}}},
				TCP:  []*ir.TCPListener{{Routes: []*ir.TCPRoute{{Destination: nil}}}},
				UDP:  []*ir.UDPListener{{Route: nil}, {Route: &ir.UDPRoute{Destination: nil}}},
			},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, gatewayReferencesBackend(tc.x, key))
		})
	}
}

func newBackendTargetPolicy() *egv1a1.BackendTrafficPolicy {
	return &egv1a1.BackendTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-1"},
		Spec: egv1a1.BackendTrafficPolicySpec{
			PolicyTargetReferences: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					{LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
						Group: gwapiv1.Group(""), Kind: gwapiv1.Kind("Service"), Name: gwapiv1.ObjectName("svc-1"),
					}},
				},
			},
			MergeType: new(egv1a1.StrategicMerge),
			BackendSettings: egv1a1.BackendSettings{
				ClusterSettings: egv1a1.ClusterSettings{
					CircuitBreaker: &egv1a1.CircuitBreaker{MaxConnections: new(int64(100))},
				},
			},
		},
	}
}

func TestProcessBackendTrafficPolicyForBackendEdgeCases(t *testing.T) {
	// Every case targets Service/default/svc-1, whether the policy uses TargetRef or
	// TargetRefs - the resolved target passed to processBackendTrafficPolicyForBackend is the
	// same either way.
	target := policyTargetReferenceWithSectionName{Group: gwapiv1.Group(""), Kind: gwapiv1.Kind("Service"), Name: gwapiv1.ObjectName("svc-1"), Namespace: gwapiv1.Namespace("default")}
	matchMD := &ir.ResourceMetadata{Kind: "Service", Namespace: "default", Name: "svc-1"}
	singleSetting := []*ir.DestinationSetting{{Metadata: matchMD}}

	requireEmpty := func(t *testing.T, policy *egv1a1.BackendTrafficPolicy, _ *ir.Xds) {
		require.Empty(t, policy.Status.Ancestors)
	}

	tests := []struct {
		name             string
		x                *ir.Xds // nil means the gateway has no xdsIR entry at all
		policy           *egv1a1.BackendTrafficPolicy
		gatewayPolicyMap map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy // nil means none
		check            func(t *testing.T, policy *egv1a1.BackendTrafficPolicy, x *ir.Xds)
	}{
		{
			name:   "gateway with no xdsIR entry is skipped",
			policy: newBackendTargetPolicy(),
			check:  requireEmpty,
		},
		{
			name:   "HTTP destination nil is skipped, not matched",
			x:      &ir.Xds{HTTP: []*ir.HTTPListener{{Routes: []*ir.HTTPRoute{{Destination: nil}}}}},
			policy: newBackendTargetPolicy(),
			check:  requireEmpty,
		},
		{
			name:   "TCP destination nil is skipped, not matched",
			x:      &ir.Xds{TCP: []*ir.TCPListener{{Routes: []*ir.TCPRoute{{Destination: nil}}}}},
			policy: newBackendTargetPolicy(),
			check:  requireEmpty,
		},
		{
			name:   "UDP listener with no route is skipped, not matched",
			x:      &ir.Xds{UDP: []*ir.UDPListener{{Route: nil}}},
			policy: newBackendTargetPolicy(),
			check:  requireEmpty,
		},
		{
			name:   "UDP destination nil is skipped, not matched",
			x:      &ir.Xds{UDP: []*ir.UDPListener{{Route: &ir.UDPRoute{Destination: nil}}}},
			policy: newBackendTargetPolicy(),
			check:  requireEmpty,
		},
		{
			name: "deprecated singular targetRef still reports a DeprecatedField warning",
			x:    &ir.Xds{HTTP: []*ir.HTTPListener{{Routes: []*ir.HTTPRoute{{Destination: &ir.RouteDestination{Settings: singleSetting}}}}}},
			policy: &egv1a1.BackendTrafficPolicy{
				ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-1"},
				Spec: egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group(""), Kind: gwapiv1.Kind("Service"), Name: gwapiv1.ObjectName("svc-1"),
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							CircuitBreaker: &egv1a1.CircuitBreaker{MaxConnections: new(int64(100))},
						},
					},
				},
			},
			check: func(t *testing.T, policy *egv1a1.BackendTrafficPolicy, _ *ir.Xds) {
				require.Len(t, policy.Status.Ancestors, 1)
				var sawWarning bool
				for _, cond := range policy.Status.Ancestors[0].Conditions {
					if cond.Type == string(egv1a1.PolicyConditionWarning) && cond.Reason == string(egv1a1.PolicyReasonDeprecatedField) {
						sawWarning = true
					}
				}
				require.True(t, sawWarning, "expected a DeprecatedField warning for using the deprecated singular targetRef")
			},
		},
		{
			// gwPolicy's RateLimit is route-scoped and broken; this policy's own CircuitBreaker is
			// cluster-scoped and valid, so it must still apply despite the merge's combined error.
			name:   "gwPolicy's broken RateLimit doesn't block this policy's cluster-scoped CircuitBreaker",
			x:      &ir.Xds{BackendClusters: []*ir.BackendCluster{mergedClusterForProtocol(ir.HTTP)}},
			policy: newBackendTargetPolicy(),
			gatewayPolicyMap: map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy{
				{NamespacedName: types.NamespacedName{Namespace: "default", Name: "gw-1"}}: {
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw-btp"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						RateLimit: &egv1a1.RateLimitSpec{Type: new(egv1a1.LocalRateLimitType)},
					},
				},
			},
			check: func(t *testing.T, _ *egv1a1.BackendTrafficPolicy, x *ir.Xds) {
				bc := x.BackendClusters[0]
				require.NotNil(t, bc.Traffic)
				require.NotNil(t, bc.Traffic.CircuitBreaker)
				require.Equal(t, uint32(100), *bc.Traffic.CircuitBreaker.MaxConnections)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{GatewayControllerName: "test-controller", MergeBackends: &MergeBackendsConfig{}}
			gw := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw-1"}}}
			xdsIR := gwapiresource.XdsIRMap{}
			if tc.x != nil {
				xdsIR[tr.getIRKey(gw.Gateway)] = tc.x
				matchMD := &ir.ResourceMetadata{Kind: "Service", Namespace: "default", Name: "svc-1"}
				for _, bc := range tc.x.BackendClusters {
					if bc.Metadata == nil {
						bc.Metadata = matchMD
					}
				}
			}

			gatewayPolicyMap := tc.gatewayPolicyMap
			if gatewayPolicyMap == nil {
				gatewayPolicyMap = map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy{}
			}

			require.NotPanics(t, func() {
				tr.processBackendTrafficPolicyForBackend(xdsIR, []*GatewayContext{gw},
					gatewayPolicyMap, tc.policy, target,
					map[backendPolicyKey]*egv1a1.BackendTrafficPolicy{})
			})
			tc.check(t, tc.policy, tc.x)
		})
	}
}

func TestProcessBackendTrafficPolicyForBackendUseClientProtocol(t *testing.T) {
	matchMD := &ir.ResourceMetadata{Kind: "Service", Namespace: "default", Name: "svc-1"}
	target := policyTargetReferenceWithSectionName{Group: gwapiv1.Group(""), Kind: gwapiv1.Kind("Service"), Name: gwapiv1.ObjectName("svc-1"), Namespace: gwapiv1.Namespace("default")}

	newPolicy := func() *egv1a1.BackendTrafficPolicy {
		return &egv1a1.BackendTrafficPolicy{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-1"},
			Spec: egv1a1.BackendTrafficPolicySpec{
				PolicyTargetReferences: egv1a1.PolicyTargetReferences{
					TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
						{LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
							Group: gwapiv1.Group(""), Kind: gwapiv1.Kind("Service"), Name: gwapiv1.ObjectName("svc-1"),
						}},
					},
				},
				MergeType:         new(egv1a1.StrategicMerge),
				UseClientProtocol: new(true),
			},
		}
	}

	tests := []struct {
		protocol ir.AppProtocol
		want     *bool
	}{
		{
			protocol: ir.HTTP,
			want:     new(true),
		},
		{
			protocol: ir.GRPC,
			want:     new(true),
		},
		{
			protocol: ir.UDP,
			want:     nil,
		},
		{
			protocol: ir.TCP,
			want:     nil,
		},
	}

	for _, test := range tests {
		t.Run(string(test.protocol), func(t *testing.T) {
			bc := mergedClusterForProtocol(test.protocol)
			bc.Metadata = matchMD

			tr := &Translator{GatewayControllerName: "test-controller", MergeBackends: &MergeBackendsConfig{}}
			gw := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw-1"}}}
			xdsIR := gwapiresource.XdsIRMap{}
			xdsIR[tr.getIRKey(gw.Gateway)] = &ir.Xds{BackendClusters: []*ir.BackendCluster{bc}}

			policy := newPolicy()
			tr.processBackendTrafficPolicyForBackend(xdsIR, []*GatewayContext{gw},
				map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy{}, policy, target,
				map[backendPolicyKey]*egv1a1.BackendTrafficPolicy{})

			require.Equal(t, test.want, bc.UseClientProtocol)
		})
	}
}

// TestTranslateBackendTrafficPolicyForListenersClusterErrorIsolation is the whole-Gateway counterpart to TestProcessBackendTrafficPolicyForBackendEdgeCases' RateLimit case.
func TestTranslateBackendTrafficPolicyForListenersClusterErrorIsolation(t *testing.T) {
	policy := &egv1a1.BackendTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw-btp"},
		Spec: egv1a1.BackendTrafficPolicySpec{
			RateLimit: &egv1a1.RateLimitSpec{Type: new(egv1a1.LocalRateLimitType)},
			BackendSettings: egv1a1.BackendSettings{
				ClusterSettings: egv1a1.ClusterSettings{
					CircuitBreaker: &egv1a1.CircuitBreaker{MaxConnections: new(int64(100))},
				},
			},
		},
	}

	bc := mergedClusterForProtocol(ir.HTTP)

	tr := &Translator{GatewayControllerName: "test-controller"}
	gw := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw-1"}}}
	xdsIR := gwapiresource.XdsIRMap{}
	xdsIR[tr.getIRKey(gw.Gateway)] = &ir.Xds{BackendClusters: []*ir.BackendCluster{bc}}

	_, errs := tr.translateBackendTrafficPolicyForListeners(policy, gw, nil, true, xdsIR)

	require.Error(t, errs, "the broken RateLimit must still surface as a translation error")
	require.NotNil(t, bc.Traffic)
	require.NotNil(t, bc.Traffic.CircuitBreaker)
	require.Equal(t, uint32(100), *bc.Traffic.CircuitBreaker.MaxConnections)
}

func TestSetNotMergedStatusForBackendTargets(t *testing.T) {
	gw1 := types.NamespacedName{Namespace: "default", Name: "gw-1"}
	gw2 := types.NamespacedName{Namespace: "default", Name: "gw-2"}

	tests := []struct {
		name             string
		notMergedTargets map[types.NamespacedName][]string
		applied          sets.Set[types.NamespacedName]
		want             map[string][]string
	}{
		{
			name: "unmerged and not applied on the gateway is not accepted",
			notMergedTargets: map[types.NamespacedName][]string{
				gw1: {"Service svc-1"},
			},
			applied: sets.New[types.NamespacedName](),
			want: map[string][]string{
				"gw-1": {"Accepted/False/NotMerged"},
			},
		},
		{
			name: "unmerged but applied through another target only warns",
			notMergedTargets: map[types.NamespacedName][]string{
				gw1: {"Service svc-1"},
			},
			applied: sets.New(gw1),
			want: map[string][]string{
				"gw-1": {"Warning/True/NotMerged"},
			},
		},
		{
			name: "gateway without unmerged targets is untouched",
			notMergedTargets: map[types.NamespacedName][]string{
				gw1: {"Service svc-1", "Service svc-2"},
			},
			applied: sets.New(gw2),
			want: map[string][]string{
				"gw-1": {"Accepted/False/NotMerged"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{GatewayControllerName: "test-controller"}
			gateways := []*GatewayContext{
				{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: gw1.Namespace, Name: gw1.Name}}},
				{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: gw2.Namespace, Name: gw2.Name}}},
			}
			policy := &egv1a1.BackendTrafficPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-1"}}

			tr.setNotMergedStatusForBackendTargets(policy, gateways, tc.notMergedTargets, tc.applied)

			got := map[string][]string{}
			for _, ancestor := range policy.Status.Ancestors {
				for _, c := range ancestor.Conditions {
					got[string(ancestor.AncestorRef.Name)] = append(got[string(ancestor.AncestorRef.Name)], c.Type+"/"+string(c.Status)+"/"+c.Reason)
				}
			}
			require.Equal(t, tc.want, got)
		})
	}
}

func TestClassifyBackendPolicy(t *testing.T) {
	ref := func(group, kind string) gwapiv1.LocalPolicyTargetReferenceWithSectionName {
		return gwapiv1.LocalPolicyTargetReferenceWithSectionName{
			LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
				Group: gwapiv1.Group(group),
				Kind:  gwapiv1.Kind(kind),
				Name:  "target",
			},
		}
	}
	coreServiceSelector := egv1a1.TargetSelector{Group: new(gwapiv1.Group("")), Kind: gwapiv1.Kind("Service")}
	defaultServiceSelector := egv1a1.TargetSelector{Kind: gwapiv1.Kind("Service")}
	routeSelector := egv1a1.TargetSelector{Kind: gwapiv1.Kind("HTTPRoute")}

	tests := []struct {
		name string
		refs egv1a1.PolicyTargetReferences
		want backendPolicyRejection
	}{
		{
			name: "backend refs only is valid",
			refs: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("", "Service"),
					ref("gateway.envoyproxy.io", "Backend"),
				},
			},
			want: rejectionNone,
		},
		{
			name: "non-backend refs only is not a backend policy",
			refs: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("gateway.networking.k8s.io", "HTTPRoute"),
				},
			},
			want: rejectionNone,
		},
		{
			name: "route ref plus default-group Service selector is a selector rejection",
			refs: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("gateway.networking.k8s.io", "HTTPRoute"),
				},
				TargetSelectors: []egv1a1.TargetSelector{defaultServiceSelector},
			},
			want: rejectionSelector,
		},
		{
			name: "backend ref plus non-backend ref is mixed",
			refs: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("", "Service"),
					ref("gateway.networking.k8s.io", "HTTPRoute"),
				},
			},
			want: rejectionMixed,
		},
		{
			name: "backend ref plus route selector is mixed",
			refs: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("", "Service"),
				},
				TargetSelectors: []egv1a1.TargetSelector{routeSelector},
			},
			want: rejectionMixed,
		},
		{
			name: "backend selector only is selector rejection",
			refs: egv1a1.PolicyTargetReferences{
				TargetSelectors: []egv1a1.TargetSelector{coreServiceSelector},
			},
			want: rejectionSelector,
		},
		{
			name: "backend ref plus backend selector is selector rejection",
			refs: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("", "Service"),
				},
				TargetSelectors: []egv1a1.TargetSelector{coreServiceSelector},
			},
			want: rejectionSelector,
		},
		{
			name: "singular route targetRef plus backend targetRefs is mixed",
			refs: egv1a1.PolicyTargetReferences{
				TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
						Group: gwapiv1.Group("gateway.networking.k8s.io"),
						Kind:  gwapiv1.Kind("HTTPRoute"),
						Name:  "target",
					},
				},
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("", "Service"),
				},
			},
			want: rejectionMixed,
		},
		{
			name: "singular backend targetRef plus route targetRefs is mixed",
			refs: egv1a1.PolicyTargetReferences{
				TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
						Group: gwapiv1.Group(""),
						Kind:  gwapiv1.Kind("Service"),
						Name:  "target",
					},
				},
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("gateway.networking.k8s.io", "HTTPRoute"),
				},
			},
			want: rejectionMixed,
		},
		{
			name: "deprecated singular backend targetRef plus route selector is mixed",
			refs: egv1a1.PolicyTargetReferences{
				TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
						Group: gwapiv1.Group(""),
						Kind:  gwapiv1.Kind("Service"),
						Name:  "target",
					},
				},
				TargetSelectors: []egv1a1.TargetSelector{routeSelector},
			},
			want: rejectionMixed,
		},
		{
			name: "backend selector takes precedence over mixing",
			refs: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					ref("gateway.networking.k8s.io", "HTTPRoute"),
				},
				TargetSelectors: []egv1a1.TargetSelector{coreServiceSelector},
			},
			want: rejectionSelector,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			policy := &egv1a1.BackendTrafficPolicy{
				ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-1"},
				Spec:       egv1a1.BackendTrafficPolicySpec{PolicyTargetReferences: tc.refs},
			}
			require.Equal(t, tc.want, classifyBackendPolicy(policy))
		})
	}
}

func TestReportRejectedBackendPolicy(t *testing.T) {
	matchingService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "svc-1",
			Namespace: "default",
			Labels:    map[string]string{"pick": "me"},
		},
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"},
	}
	matchMD := &ir.ResourceMetadata{Kind: "Service", Namespace: "default", Name: "svc-1"}

	selectorPolicy := &egv1a1.BackendTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-selector"},
		Spec: egv1a1.BackendTrafficPolicySpec{
			PolicyTargetReferences: egv1a1.PolicyTargetReferences{
				TargetSelectors: []egv1a1.TargetSelector{
					{Kind: gwapiv1.Kind("Service"), MatchLabels: map[string]string{"pick": "me"}},
				},
			},
			MergeType: new(egv1a1.StrategicMerge),
		},
	}
	refPolicy := &egv1a1.BackendTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "btp-ref"},
		Spec: egv1a1.BackendTrafficPolicySpec{
			PolicyTargetReferences: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
					{
						LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
							Group: gwapiv1.Group(""),
							Kind:  gwapiv1.Kind("Service"),
							Name:  gwapiv1.ObjectName("svc-1"),
						},
					},
				},
			},
			MergeType: new(egv1a1.StrategicMerge),
		},
	}

	tests := []struct {
		name          string
		policy        *egv1a1.BackendTrafficPolicy
		reason        backendPolicyRejection
		mergeBackends *MergeBackendsConfig
		wantReason    string
		message       string
	}{
		{
			name:          "selector rejection reports on the gateway using the matched backend",
			policy:        selectorPolicy,
			reason:        rejectionSelector,
			mergeBackends: &MergeBackendsConfig{},
			wantReason:    string(gwapiv1.PolicyReasonInvalid),
			message:       "targetSelectors is not supported for Service, ServiceImport, or Backend kinds; use targetRef or targetRefs instead",
		},
		{
			name:          "mixed rejection reports on the gateway using the backend ref",
			policy:        refPolicy,
			reason:        rejectionMixed,
			mergeBackends: &MergeBackendsConfig{},
			wantReason:    string(gwapiv1.PolicyReasonInvalid),
			message:       "Service, ServiceImport, and Backend targets cannot be combined with other target kinds in the same BackendTrafficPolicy",
		},
		{
			name:       "selector rejection reports Disabled when mergeBackends is off",
			policy:     selectorPolicy,
			reason:     rejectionSelector,
			wantReason: string(egv1a1.PolicyReasonDisabled),
			message:    backendTargetingDisabledMessage,
		},
		{
			name:       "mixed rejection reports Disabled when mergeBackends is off",
			policy:     refPolicy,
			reason:     rejectionMixed,
			wantReason: string(egv1a1.PolicyReasonDisabled),
			message:    backendTargetingDisabledMessage,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{GatewayControllerName: "test-controller", MergeBackends: tc.mergeBackends, TranslatorContext: &TranslatorContext{}}
			tc.policy.Status = gwapiv1.PolicyStatus{}
			gwReferencing := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw-referencing"}}}
			gwUnrelated := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw-unrelated"}}}

			xdsIR := gwapiresource.XdsIRMap{}
			xdsIR[tr.getIRKey(gwReferencing.Gateway)] = &ir.Xds{BackendClusters: []*ir.BackendCluster{{Metadata: matchMD}}}
			xdsIR[tr.getIRKey(gwUnrelated.Gateway)] = &ir.Xds{}

			resources := &gwapiresource.Resources{Services: []*corev1.Service{matchingService}}

			tr.reportRejectedBackendPolicy(xdsIR, []*GatewayContext{gwReferencing, gwUnrelated}, resources, tc.policy, tc.reason)

			require.Len(t, tc.policy.Status.Ancestors, 1)
			ancestor := tc.policy.Status.Ancestors[0]
			require.Equal(t, "gw-referencing", string(ancestor.AncestorRef.Name))
			require.Len(t, ancestor.Conditions, 1)
			require.Equal(t, tc.wantReason, ancestor.Conditions[0].Reason)
			require.Equal(t, tc.message, ancestor.Conditions[0].Message)
		})
	}
}

func TestBuildFaultInjectionAbortResponseHeaders(t *testing.T) {
	policy := &egv1a1.BackendTrafficPolicy{
		Spec: egv1a1.BackendTrafficPolicySpec{
			FaultInjection: &egv1a1.FaultInjection{
				Abort: &egv1a1.FaultInjectionAbort{
					HTTPStatus: new(int32(503)),
					ResponseHeaders: &egv1a1.FaultInjectionAbortResponseHeaders{
						Set: []gwapiv1.HTTPHeader{
							{Name: "Retry-After", Value: "30"},
							{Name: "retry-after", Value: "60"},
						},
						Add: []gwapiv1.HTTPHeader{
							{Name: "X-Fault-Reason", Value: "injected-unavailability"},
							{Name: "x-fault-reason", Value: "ignored"},
							{Name: "retry-after", Value: "45"},
						},
					},
				},
			},
		},
	}

	got := (&Translator{}).buildFaultInjection(policy)

	require.Equal(t, &ir.FaultInjection{
		Abort: &ir.FaultInjectionAbort{
			HTTPStatus: new(int32(503)),
			ResponseHeaders: []ir.AddHeader{
				{Name: "Retry-After", Value: []string{"30"}},
				{Name: "X-Fault-Reason", Value: []string{"injected-unavailability"}, Append: true},
				{Name: "retry-after", Value: []string{"45"}, Append: true},
			},
		},
	}, got)
}

func TestBuildTrafficFeaturesValidatesFaultAbortResponseHeaders(t *testing.T) {
	invalid := []gwapiv1.HTTPHeader{{Name: "X-Fault-Reason", Value: "unavailable\n"}}
	tests := []struct {
		name       string
		grpcStatus *int32
		headers    egv1a1.FaultInjectionAbortResponseHeaders
		wantErr    string
	}{
		{
			name:    "invalid value in set",
			headers: egv1a1.FaultInjectionAbortResponseHeaders{Set: invalid},
			wantErr: `FaultInjection: abort response header "X-Fault-Reason" has an invalid value`,
		},
		{
			name:    "invalid value in add",
			headers: egv1a1.FaultInjectionAbortResponseHeaders{Add: invalid},
			wantErr: `FaultInjection: abort response header "X-Fault-Reason" has an invalid value`,
		},
		{
			name: "host in set",
			headers: egv1a1.FaultInjectionAbortResponseHeaders{
				Set: []gwapiv1.HTTPHeader{{Name: "Host", Value: "example.invalid"}},
			},
			wantErr: `FaultInjection: abort response header "Host" cannot be modified`,
		},
		{
			name: "mixed-case host in add",
			headers: egv1a1.FaultInjectionAbortResponseHeaders{
				Add: []gwapiv1.HTTPHeader{{Name: "hOsT", Value: "example.invalid"}},
			},
			wantErr: `FaultInjection: abort response header "hOsT" cannot be modified`,
		},
		{
			name:       "grpc-status in set with explicit zero grpcStatus",
			grpcStatus: new(int32(0)),
			headers: egv1a1.FaultInjectionAbortResponseHeaders{
				Set: []gwapiv1.HTTPHeader{{Name: "grpc-status", Value: "0"}},
			},
			wantErr: "FaultInjection: grpcStatus cannot be combined with a grpc-status response header",
		},
		{
			name:       "mixed-case grpc-status in add with grpcStatus",
			grpcStatus: new(int32(14)),
			headers: egv1a1.FaultInjectionAbortResponseHeaders{
				Add: []gwapiv1.HTTPHeader{{Name: "Grpc-Status", Value: "14"}},
			},
			wantErr: "FaultInjection: grpcStatus cannot be combined with a grpc-status response header",
		},
		{
			name: "grpc-status without grpcStatus",
			headers: egv1a1.FaultInjectionAbortResponseHeaders{
				Set: []gwapiv1.HTTPHeader{{Name: "grpc-status", Value: "14"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := &egv1a1.BackendTrafficPolicy{}
			policy.Spec.FaultInjection = &egv1a1.FaultInjection{
				Abort: &egv1a1.FaultInjectionAbort{
					HTTPStatus:      new(int32(503)),
					GrpcStatus:      tt.grpcStatus,
					ResponseHeaders: &tt.headers,
				},
			}

			got, err := (&Translator{}).buildTrafficFeatures(policy, nil)

			if tt.wantErr == "" {
				require.NoError(t, err)
				require.Equal(t, []ir.AddHeader{{Name: "grpc-status", Value: []string{"14"}}}, got.FaultInjection.Abort.ResponseHeaders)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, got.FaultInjection)
		})
	}
}

func TestBuildTrafficFeaturesFaultAbortResponseHeaderLimit(t *testing.T) {
	buildHeaders := func(prefix string, count int) []gwapiv1.HTTPHeader {
		headers := make([]gwapiv1.HTTPHeader, 0, count)
		for i := range count {
			headers = append(headers, gwapiv1.HTTPHeader{
				Name:  gwapiv1.HTTPHeaderName(fmt.Sprintf("X-%s-%d", prefix, i)),
				Value: "test",
			})
		}
		return headers
	}
	for _, tt := range []struct {
		name     string
		addCount int
		wantErr  string
	}{
		{name: "at limit", addCount: 5},
		{
			name:     "above limit",
			addCount: 6,
			wantErr:  "FaultInjection: at most 10 abort response header entries are allowed across set and add, got 11",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			policy := &egv1a1.BackendTrafficPolicy{}
			policy.Spec.FaultInjection = &egv1a1.FaultInjection{
				Abort: &egv1a1.FaultInjectionAbort{
					HTTPStatus: new(int32(503)),
					ResponseHeaders: &egv1a1.FaultInjectionAbortResponseHeaders{
						Set: buildHeaders("Set", 5),
						Add: buildHeaders("Add", tt.addCount),
					},
				},
			}

			got, err := (&Translator{}).buildTrafficFeatures(policy, nil)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Nil(t, got.FaultInjection)
				return
			}
			require.NoError(t, err)
			require.Len(t, got.FaultInjection.Abort.ResponseHeaders, 10)
		})
	}
}

func TestValidateBackendTrafficPolicyForRoute(t *testing.T) {
	tests := []struct {
		name        string
		routeKind   string
		spec        egv1a1.BackendTrafficPolicySpec
		wantErr     bool
		errContains string
	}{
		// GRPCRoute: http1 is rejected, everything else is allowed
		{
			name:        "GRPCRoute with http1 is rejected",
			routeKind:   gwapiresource.KindGRPCRoute,
			spec:        egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{HTTP1: &egv1a1.BackendHTTP1Settings{}}}},
			wantErr:     true,
			errContains: "HTTP/1",
		},
		{
			name:      "GRPCRoute with http2 is allowed",
			routeKind: gwapiresource.KindGRPCRoute,
			spec:      egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{HTTP2: &egv1a1.HTTP2Settings{}}}},
			wantErr:   false,
		},
		// HTTPRoute: http1 is allowed
		{
			name:      "HTTPRoute with http1 is allowed",
			routeKind: gwapiresource.KindHTTPRoute,
			spec:      egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{HTTP1: &egv1a1.BackendHTTP1Settings{}}}},
			wantErr:   false,
		},
		// TCPRoute: http1 is rejected
		{
			name:        "TCPRoute with http1 is rejected",
			routeKind:   gwapiresource.KindTCPRoute,
			spec:        egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{HTTP1: &egv1a1.BackendHTTP1Settings{}}}},
			wantErr:     true,
			errContains: "HTTP/1",
		},
		{
			name:      "TCPRoute without http1 is allowed",
			routeKind: gwapiresource.KindTCPRoute,
			spec:      egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{CircuitBreaker: &egv1a1.CircuitBreaker{}}}},
			wantErr:   false,
		},
		// TLSRoute: http1 is rejected
		{
			name:        "TLSRoute with http1 is rejected",
			routeKind:   gwapiresource.KindTLSRoute,
			spec:        egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{HTTP1: &egv1a1.BackendHTTP1Settings{}}}},
			wantErr:     true,
			errContains: "HTTP/1",
		},
		// UDPRoute: http1 is rejected
		{
			name:        "UDPRoute with http1 is rejected",
			routeKind:   gwapiresource.KindUDPRoute,
			spec:        egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{HTTP1: &egv1a1.BackendHTTP1Settings{}}}},
			wantErr:     true,
			errContains: "HTTP/1",
		},
		{
			name:      "UDPRoute without http1 is allowed",
			routeKind: gwapiresource.KindUDPRoute,
			spec:      egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{LoadBalancer: &egv1a1.LoadBalancer{}}}},
			wantErr:   false,
		},
		{
			name:      "UDPRoute with UDP health checker is allowed",
			routeKind: gwapiresource.KindUDPRoute,
			spec: egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{HealthCheck: &egv1a1.HealthCheck{
				Active: &egv1a1.ActiveHealthCheck{Type: egv1a1.ActiveHealthCheckerTypeUDP},
			}}},
			wantErr: false,
		},
		{
			name:      "TCPRoute with UDP health checker is warned",
			routeKind: gwapiresource.KindTCPRoute,
			spec: egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{HealthCheck: &egv1a1.HealthCheck{
				Active: &egv1a1.ActiveHealthCheck{Type: egv1a1.ActiveHealthCheckerTypeUDP},
			}}},
			wantErr:     true,
			errContains: "only works with a UDPRoute",
		},
		{
			name:      "HTTPRoute with UDP health checker is warned",
			routeKind: gwapiresource.KindHTTPRoute,
			spec: egv1a1.BackendTrafficPolicySpec{BackendSettings: egv1a1.BackendSettings{HealthCheck: &egv1a1.HealthCheck{
				Active: &egv1a1.ActiveHealthCheck{Type: egv1a1.ActiveHealthCheckerTypeUDP},
			}}},
			wantErr:     true,
			errContains: "only works with a UDPRoute",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			policy := &egv1a1.BackendTrafficPolicy{Spec: tc.spec}
			err := validateBackendTrafficPolicyForRoute(policy, tc.routeKind)
			if tc.wantErr {
				require.Error(t, err)
				if tc.errContains != "" {
					require.Contains(t, err.Error(), tc.errContains)
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateHealthCheckPayloads(t *testing.T) {
	udpCheck := func(send, receive egv1a1.ActiveHealthCheckPayload) *egv1a1.HealthCheck {
		return &egv1a1.HealthCheck{Active: &egv1a1.ActiveHealthCheck{
			Type: egv1a1.ActiveHealthCheckerTypeUDP,
			UDP:  &egv1a1.UDPActiveHealthChecker{Send: send, Receive: receive},
		}}
	}
	httpCheck := func(expected egv1a1.ActiveHealthCheckPayload) *egv1a1.HealthCheck {
		return &egv1a1.HealthCheck{Active: &egv1a1.ActiveHealthCheck{
			Type: egv1a1.ActiveHealthCheckerTypeHTTP,
			HTTP: &egv1a1.HTTPActiveHealthChecker{Path: "/", ExpectedResponse: &expected},
		}}
	}
	sized := func(n int) egv1a1.ActiveHealthCheckPayload {
		return egv1a1.ActiveHealthCheckPayload{Type: egv1a1.ActiveHealthCheckPayloadTypeBinary, Binary: make([]byte, n)}
	}
	text := func(s string) egv1a1.ActiveHealthCheckPayload {
		return egv1a1.ActiveHealthCheckPayload{Type: egv1a1.ActiveHealthCheckPayloadTypeText, Text: new(s)}
	}
	// Text is measured in bytes: 21,836 three-byte characters are 65,508 bytes.
	overLimitText := text(strings.Repeat("€", 21836))
	tcpSend, tcpReceive := sized(100000), sized(100000)

	cases := []struct {
		name    string
		hc      *egv1a1.HealthCheck
		wantErr []string
	}{
		{name: "no health check", hc: nil},
		{name: "no active health check", hc: &egv1a1.HealthCheck{}},
		{name: "TCP checker has no limit", hc: &egv1a1.HealthCheck{Active: &egv1a1.ActiveHealthCheck{
			Type: egv1a1.ActiveHealthCheckerTypeTCP,
			TCP:  &egv1a1.TCPActiveHealthChecker{Send: &tcpSend, Receive: &tcpReceive},
		}}},
		{name: "UDP payloads at the limit", hc: udpCheck(sized(maxUDPHealthCheckPayloadSize), sized(maxUDPHealthCheckPayloadSize))},
		{name: "UDP send over the limit", hc: udpCheck(sized(maxUDPHealthCheckPayloadSize+1), sized(1)), wantErr: []string{"UDP health check send payload is 65508 bytes"}},
		{name: "UDP both over the limit", hc: udpCheck(sized(maxUDPHealthCheckPayloadSize+1), overLimitText), wantErr: []string{"send payload", "receive payload is 65508 bytes"}},
		{name: "UDP empty text payload", hc: udpCheck(text(""), sized(1)), wantErr: []string{"UDP health check send payload is empty"}},
		{name: "UDP empty binary payload", hc: udpCheck(sized(1), sized(0)), wantErr: []string{"UDP health check receive payload is empty"}},
		{name: "HTTP expected response at the limit", hc: httpCheck(sized(maxHTTPHealthCheckExpectedResponseSize))},
		{name: "HTTP expected response over the limit", hc: httpCheck(sized(maxHTTPHealthCheckExpectedResponseSize + 1)), wantErr: []string{"HTTP health check expected response payload is 1025 bytes"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateHealthCheckPayloads(tc.hc)
			if len(tc.wantErr) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, want := range tc.wantErr {
				require.ErrorContains(t, err, want)
			}
		})
	}
}
