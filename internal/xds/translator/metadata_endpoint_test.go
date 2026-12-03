// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/envoyproxy/gateway/internal/ir"
)

func TestBuildXdsEndpointMetadata(t *testing.T) {
	base := &corev3.Metadata{
		FilterMetadata: map[string]*structpb.Struct{
			"envoy.transport_socket_match": {
				Fields: map[string]*structpb.Value{"name": structpb.NewStringValue("backend-tls")},
			},
		},
	}
	ds := &ir.DestinationSetting{
		Endpoints: []*ir.DestinationEndpoint{
			{Host: "10.0.0.1", Port: 8080, Zone: new("zone-a"), Pod: &ir.PodMetadata{Name: "backend-a", Namespace: "default"}},
			{Host: "10.0.0.2", Port: 8080, Zone: new("zone-b"), Pod: &ir.PodMetadata{Name: "backend-b", Namespace: "default"}},
			{Host: "10.0.0.3", Port: 8080, Zone: new("zone-a")},
		},
	}
	wantPods := map[string]string{"10.0.0.1": "backend-a", "10.0.0.2": "backend-b", "10.0.0.3": ""}

	testCases := []struct {
		name  string
		build func() []*endpointv3.LocalityLbEndpoints
	}{
		{
			name: "weighted",
			build: func() []*endpointv3.LocalityLbEndpoints {
				return []*endpointv3.LocalityLbEndpoints{buildWeightedLocalities(base, ds, nil)}
			},
		},
		{
			name: "zonal",
			build: func() []*endpointv3.LocalityLbEndpoints {
				return buildZonalLocalities(base, ds, nil)
			},
		},
		{
			name: "weighted zonal",
			build: func() []*endpointv3.LocalityLbEndpoints {
				return buildWeightedZonalLocalities(base, ds, nil, []ir.WeightedZoneConfig{{Zone: "zone-a", Weight: 2}})
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			seen := 0
			for _, locality := range tc.build() {
				for _, lbEndpoint := range locality.LbEndpoints {
					seen++
					host := lbEndpoint.GetEndpoint().GetAddress().GetSocketAddress().GetAddress()
					md := lbEndpoint.GetMetadata().GetFilterMetadata()
					require.Equal(t, "backend-tls", md["envoy.transport_socket_match"].GetFields()["name"].GetStringValue())

					pod := md[envoyGatewayXdsMetadataNamespace].GetFields()[envoyGatewayMetadataKeyPod].GetStructValue()
					if wantPods[host] == "" {
						require.Nil(t, pod)
						continue
					}
					require.Equal(t, wantPods[host], pod.GetFields()[envoyGatewayXdsMetadataKeyName].GetStringValue())
					require.Equal(t, "default", pod.GetFields()[envoyGatewayXdsMetadataKeyNamespace].GetStringValue())
				}
			}
			require.Equal(t, len(ds.Endpoints), seen)
			// The metadata shared by the endpoints of a destination must stay untouched.
			require.NotContains(t, base.FilterMetadata, envoyGatewayXdsMetadataNamespace)
		})
	}

	t.Run("no base metadata", func(t *testing.T) {
		require.Nil(t, buildXdsEndpointMetadata(nil, ds.Endpoints[2]))
		md := buildXdsEndpointMetadata(nil, ds.Endpoints[0])
		pod := md.GetFilterMetadata()[envoyGatewayXdsMetadataNamespace].GetFields()[envoyGatewayMetadataKeyPod].GetStructValue()
		require.Equal(t, "backend-a", pod.GetFields()[envoyGatewayXdsMetadataKeyName].GetStringValue())
	})
}
