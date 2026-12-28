// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"testing"
	"time"

	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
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

func TestCreateExtServiceXDSClusterNoSettings(t *testing.T) {
	rd := &ir.RouteDestination{Name: "securitypolicy/default/policy-1/extauth/0"}
	err := createExtServiceXDSCluster(rd, &ir.TrafficFeatures{}, &types.ResourceVersionTable{})
	require.EqualError(t, err, "external service destination securitypolicy/default/policy-1/extauth/0 has no settings")
}

// Golden files compare protojson, which sorts map keys, so they can't catch this.
func TestPerRouteFilterConfigDeterministic(t *testing.T) {
	code := "function envoy_on_request(handle) end"
	tests := []struct {
		name       string
		filter     httpFilter
		filterName string
		irRoute    *ir.HTTPRoute
	}{
		{
			name:       "lua filter context",
			filter:     &lua{},
			filterName: luaFilterName(0),
			irRoute: &ir.HTTPRoute{
				EnvoyExtensions: &ir.EnvoyExtensionFeatures{
					Luas: []ir.Lua{{
						Name:          "lua",
						Code:          &code,
						FilterContext: &apiextensionsv1.JSON{Raw: []byte(`{"a":"1","b":"2","c":"3"}`)},
					}},
				},
			},
		},
		{
			name:       "ext auth context extensions",
			filter:     &extAuth{},
			filterName: extAuthFilterName(&ir.ExtAuth{Name: "ext-auth"}),
			irRoute: &ir.HTTPRoute{
				Security: &ir.SecurityFeatures{
					ExtAuth: &ir.ExtAuth{
						Name: "ext-auth",
						ContextExtensions: []*ir.ContextExtention{
							{Name: "a", Value: ir.PrivateBytes("1")},
							{Name: "b", Value: ir.PrivateBytes("2")},
							{Name: "c", Value: ir.PrivateBytes("3")},
						},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want []byte
			for i := range 100 {
				route := &routev3.Route{}
				require.NoError(t, tt.filter.patchRoute(route, tt.irRoute, nil))
				got := route.TypedPerFilterConfig[tt.filterName].GetValue()
				require.NotEmpty(t, got)
				if i == 0 {
					want = got
				}
				require.Equal(t, want, got)
			}
		})
	}
}
