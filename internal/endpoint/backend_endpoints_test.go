// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package endpoint

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"

	"github.com/envoyproxy/gateway/internal/ir"
)

func TestBackendEndpointsEqual(t *testing.T) {
	backend := ir.ServiceKey{Kind: "Service", Namespace: "default", Name: "orders"}
	other := ir.ServiceKey{Kind: "Service", Namespace: "default", Name: "payments"}
	v1 := &BackendEndpoints{Backend: backend, Revision: 1}

	require.True(t, v1.Equal(&BackendEndpoints{Backend: backend, Revision: 1}))
	require.False(t, v1.Equal(&BackendEndpoints{Backend: backend, Revision: 2}))
	require.False(t, v1.Equal(&BackendEndpoints{Backend: other, Revision: 1}))
	require.False(t, v1.Equal(nil))
	require.True(t, (*BackendEndpoints)(nil).Equal(nil))
}

func TestAddressTypeForPort(t *testing.T) {
	ip := &discoveryv1.EndpointSlice{
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Name: new("http"), Port: new(int32(8080))}},
		Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.1"}}},
	}
	dns := ip.DeepCopy()
	dns.AddressType = discoveryv1.AddressTypeFQDN
	dns.Ports[0].Name = new("other")
	dns.Endpoints[0].Addresses = []string{"backend.example.com"}
	udp := dns.DeepCopy()
	udp.Ports[0].Name = new("http")
	udp.Ports[0].Protocol = new(corev1.ProtocolUDP)
	empty := dns.DeepCopy()
	empty.Ports[0].Name = new("http")
	empty.Endpoints[0].Addresses = nil
	noPort := dns.DeepCopy()
	noPort.Ports[0] = discoveryv1.EndpointPort{Name: new("http")}
	slices := []*discoveryv1.EndpointSlice{ip, dns, udp, empty, noPort}
	check := func(name string, protocol corev1.Protocol, want *ir.DestinationAddressType, count int) {
		t.Helper()
		eps, kind := FromSlices(slices, name, protocol)
		require.Len(t, eps, count)
		require.Equal(t, want, kind)
		fast, fastKind, _ := NewBackendEndpoints(ir.ServiceKey{}, slices).ForPort(name, protocol)
		require.Equal(t, eps, fast)
		require.Equal(t, kind, fastKind)
	}
	check("http", corev1.ProtocolTCP, new(ir.IP), 1)
	check("http", corev1.ProtocolUDP, new(ir.FQDN), 1)
	check("other", corev1.ProtocolTCP, new(ir.FQDN), 1)
	check("missing", corev1.ProtocolTCP, nil, 0)
	dns.Ports[0].Name = new("http")
	check("http", corev1.ProtocolTCP, new(ir.MIXED), 2)
}
