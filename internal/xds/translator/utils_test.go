// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"testing"
	"time"

	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

func TestDetermineIPFamily(t *testing.T) {
	tests := []struct {
		name     string
		settings []*ir.DestinationSetting
		want     *egv1a1.IPFamily
	}{
		{
			name:     "nil settings should return nil",
			settings: nil,
			want:     nil,
		},
		{
			name:     "empty settings should return nil",
			settings: []*ir.DestinationSetting{},
			want:     nil,
		},
		{
			name: "single IPv4 setting",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.IPv4)},
			},
			want: new(egv1a1.IPv4),
		},
		{
			name: "single IPv6 setting",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.IPv6)},
			},
			want: new(egv1a1.IPv6),
		},
		{
			name: "single DualStack setting",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.DualStack)},
			},
			want: new(egv1a1.DualStack),
		},
		{
			name: "mixed IPv4 and IPv6 should return DualStack",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.IPv4)},
				{IPFamily: new(egv1a1.IPv6)},
			},
			want: new(egv1a1.DualStack),
		},
		{
			name: "DualStack with IPv4 should return DualStack",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.DualStack)},
				{IPFamily: new(egv1a1.IPv4)},
			},
			want: new(egv1a1.DualStack),
		},
		{
			name: "DualStack with IPv6 should return DualStack",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.DualStack)},
				{IPFamily: new(egv1a1.IPv6)},
			},
			want: new(egv1a1.DualStack),
		},
		{
			name: "mixed with nil IPFamily should be ignored",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.IPv4)},
				{IPFamily: nil},
				{IPFamily: new(egv1a1.IPv6)},
			},
			want: new(egv1a1.DualStack),
		},
		{
			name: "multiple IPv4 settings should return IPv4",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.IPv4)},
				{IPFamily: new(egv1a1.IPv4)},
			},
			want: new(egv1a1.IPv4),
		},
		{
			name: "multiple IPv6 settings should return IPv6",
			settings: []*ir.DestinationSetting{
				{IPFamily: new(egv1a1.IPv6)},
				{IPFamily: new(egv1a1.IPv6)},
			},
			want: new(egv1a1.IPv6),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := determineIPFamily(tt.settings)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAddClusterFromURLWithTraffic(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	traffic := &ir.TrafficFeatures{
		ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
			Timeout: &ir.Timeout{
				TCP: &ir.TCPTimeout{
					ConnectTimeout: &metav1.Duration{Duration: 2 * time.Second},
				},
			},
		},
	}

	err := addClusterFromURL("https://example.com/jwks.json", traffic, tCtx)
	require.NoError(t, err)

	cluster := findXdsCluster(tCtx, "example_com_443")
	require.NotNil(t, cluster)
	require.Equal(t, durationpb.New(2*time.Second), cluster.ConnectTimeout)
}

// TestAddClusterFromURLVerifiesServerName checks that an https URL cluster requires the
// server certificate to carry the URL host as a SAN, not just chain to the system trust store.
func TestAddClusterFromURLVerifiesServerName(t *testing.T) {
	testCases := []struct {
		name        string
		url         string
		clusterName string
		host        string
		sanType     tlsv3.SubjectAltNameMatcher_SanType
	}{
		{
			name:        "hostname",
			url:         "https://oauth.example.com/jwks.json",
			clusterName: "oauth_example_com_443",
			host:        "oauth.example.com",
			sanType:     tlsv3.SubjectAltNameMatcher_DNS,
		},
		{
			name:        "ipv4 literal",
			url:         "https://192.168.1.250:8443/jwks.json",
			clusterName: "192_168_1_250_8443",
			host:        "192.168.1.250",
			sanType:     tlsv3.SubjectAltNameMatcher_IP_ADDRESS,
		},
		{
			name:        "ipv6 literal",
			url:         "https://[2001:db8::1]/jwks.json",
			clusterName: "2001:db8::1_443",
			host:        "2001:db8::1",
			sanType:     tlsv3.SubjectAltNameMatcher_IP_ADDRESS,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tCtx := &types.ResourceVersionTable{}
			require.NoError(t, addClusterFromURL(tc.url, nil, tCtx))

			cluster := findXdsCluster(tCtx, tc.clusterName)
			require.NotNil(t, cluster)

			tlsCtx := &tlsv3.UpstreamTlsContext{}
			require.NoError(t, cluster.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))
			require.Equal(t, tc.host, tlsCtx.GetSni())

			validation := tlsCtx.GetCommonTlsContext().GetValidationContext()
			require.NotNil(t, validation.GetTrustedCa())
			require.Len(t, validation.GetMatchTypedSubjectAltNames(), 1)
			san := validation.GetMatchTypedSubjectAltNames()[0]
			require.Equal(t, tc.sanType, san.GetSanType())
			require.Equal(t, tc.host, san.GetMatcher().GetExact())
		})
	}

	t.Run("http has no transport socket", func(t *testing.T) {
		tCtx := &types.ResourceVersionTable{}
		require.NoError(t, addClusterFromURL("http://plain.example.com/jwks.json", nil, tCtx))

		cluster := findXdsCluster(tCtx, "plain_example_com_80")
		require.NotNil(t, cluster)
		require.Nil(t, cluster.GetTransportSocket())
	})
}
