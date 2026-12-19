// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"maps"
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/envoyproxy/gateway/internal/endpoint"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/types"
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

func TestEndpointPodMetadataRefresh(t *testing.T) {
	key := ir.ServiceKey{Kind: "Service", Namespace: "default", Name: "backend"}
	backend := endpoint.NewBackendEndpoints(key, []*discoveryv1.EndpointSlice{{
		ObjectMeta:  metav1.ObjectMeta{Namespace: key.Namespace},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Name: new("http"), Port: new(int32(8080))}},
		Endpoints: []discoveryv1.Endpoint{{
			Addresses: []string{"10.0.0.2"},
			TargetRef: &corev1.ObjectReference{Kind: "Pod", Name: "backend-b"},
		}},
	}})
	backend.Revision = 2
	contexts := types.EndpointContexts{}
	for name, enabled := range map[string]bool{"enabled": true, "disabled": false} {
		contexts[name] = &types.LoadAssignmentArgs{Settings: []*ir.DestinationSetting{{
			Endpoints:      []*ir.DestinationEndpoint{{Host: "10.0.0.1", Port: 8080}},
			EndpointSource: &ir.EndpointSource{Service: key, PortName: "http", Protocol: "TCP", Revision: 1, IncludePodMetadata: enabled},
		}}}
	}
	updated, assignments, err := ApplyEndpointUpdates(contexts, maps.Keys(contexts), map[ir.ServiceKey]*endpoint.BackendEndpoints{key: backend})
	require.NoError(t, err)
	require.Len(t, assignments, 2)
	for name, assignment := range assignments {
		lb := assignment.Endpoints[0].LbEndpoints[0]
		require.Equal(t, "10.0.0.2", lb.GetEndpoint().GetAddress().GetSocketAddress().GetAddress())
		pod := lb.GetMetadata().GetFilterMetadata()[envoyGatewayXdsMetadataNamespace].GetFields()[envoyGatewayMetadataKeyPod].GetStructValue()
		if name == "enabled" {
			require.Equal(t, "backend-b", pod.GetFields()[envoyGatewayXdsMetadataKeyName].GetStringValue())
		} else {
			require.Nil(t, pod)
		}
		require.Equal(t, name == "enabled", updated[name].Settings[0].EndpointSource.IncludePodMetadata)
	}
	// A full translation that changes the opt-in must not replay the old metadata.
	contexts["enabled"].Settings[0].EndpointSource.IncludePodMetadata = false
	contexts["disabled"].Settings[0].EndpointSource.IncludePodMetadata = true
	_, replacements, err := ReplayPublishedEndpoints(contexts, updated)
	require.NoError(t, err)
	require.Empty(t, replacements)
}
