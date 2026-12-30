// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package endpoint

import (
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/utils/ptr"

	"github.com/envoyproxy/gateway/internal/ir"
)

// FromSlices is the shared full/fast endpoint conversion. Callers supply slices
// in provider order; nil ports cannot identify a usable endpoint.
func FromSlices(slices []*discoveryv1.EndpointSlice, name string, protocol corev1.Protocol) ([]*ir.DestinationEndpoint, *ir.DestinationAddressType) {
	var capacity int
	for _, slice := range slices {
		capacity += len(slice.Endpoints)
	}
	endpoints := make([]*ir.DestinationEndpoint, 0, capacity)
	for _, slice := range slices {
		endpoints = append(endpoints, FromSlice(slice, name, protocol)...)
	}
	if len(endpoints) == 0 {
		endpoints = nil
	}
	return endpoints, addressType(slices, name, protocol)
}

func FromSlice(slice *discoveryv1.EndpointSlice, name string, protocol corev1.Protocol) []*ir.DestinationEndpoint {
	var endpoints []*ir.DestinationEndpoint
	for _, endpoint := range slice.Endpoints {
		for _, port := range slice.Ports {
			if !matchesPort(port, name, protocol) {
				continue
			}
			// Drain the endpoint if it is not ready or is terminating; unknown Ready (nil) means ready, see https://pkg.go.dev/k8s.io/api/discovery/v1#EndpointConditions
			// Serving is not read: with publishNotReadyAddresses a not-ready pod is ready and must get traffic.
			conditions := endpoint.Conditions
			draining := !ptr.Deref(conditions.Ready, true) || ptr.Deref(conditions.Terminating, false)
			for _, address := range endpoint.Addresses {
				endpoints = append(endpoints, ir.NewDestEndpoint(nil, address, uint32(*port.Port), draining, endpoint.Zone))
			}
		}
	}
	return endpoints
}

func portName(port discoveryv1.EndpointPort) string {
	if port.Name == nil {
		return ""
	}
	return *port.Name
}

func portProtocol(port discoveryv1.EndpointPort) corev1.Protocol {
	if port.Protocol == nil {
		return corev1.ProtocolTCP
	}
	return *port.Protocol
}

func matchesPort(port discoveryv1.EndpointPort, name string, protocol corev1.Protocol) bool {
	return port.Port != nil && portName(port) == name && portProtocol(port) == protocol
}

func contributesEndpoints(slice *discoveryv1.EndpointSlice, name string, protocol corev1.Protocol) bool {
	for _, port := range slice.Ports {
		if matchesPort(port, name, protocol) {
			for i := range slice.Endpoints {
				if len(slice.Endpoints[i].Addresses) > 0 {
					return true
				}
			}
			return false
		}
	}
	return false
}

// Only slices contributing endpoints to this port determine the cluster type
// (EDS for IP, DNS for FQDN). Mixing both on the same port is invalid.
func addressType(slices []*discoveryv1.EndpointSlice, name string, protocol corev1.Protocol) *ir.DestinationAddressType {
	var addressType *ir.DestinationAddressType
	for _, slice := range slices {
		if !contributesEndpoints(slice, name, protocol) {
			continue
		}
		kind := ir.IP
		if slice.AddressType == discoveryv1.AddressTypeFQDN {
			kind = ir.FQDN
		}
		if addressType == nil {
			addressType = new(kind)
		} else if *addressType != kind {
			addressType = new(ir.MIXED)
		}
	}
	return addressType
}
