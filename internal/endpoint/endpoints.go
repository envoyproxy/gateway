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
func FromSlices(slices []*discoveryv1.EndpointSlice, name string, protocol corev1.Protocol, includePodMetadata bool) ([]*ir.DestinationEndpoint, *ir.DestinationAddressType) {
	var capacity int
	for _, slice := range slices {
		capacity += len(slice.Endpoints)
	}
	endpoints := make([]*ir.DestinationEndpoint, 0, capacity)
	for _, slice := range slices {
		endpoints = append(endpoints, FromSlice(slice, name, protocol, includePodMetadata)...)
	}
	if len(endpoints) == 0 {
		endpoints = nil
	}
	return endpoints, addressType(slices)
}

func FromSlice(slice *discoveryv1.EndpointSlice, name string, protocol corev1.Protocol, includePodMetadata bool) []*ir.DestinationEndpoint {
	var endpoints []*ir.DestinationEndpoint
	for _, endpoint := range slice.Endpoints {
		for _, port := range slice.Ports {
			if portName(port) != name || portProtocol(port) != protocol || port.Port == nil {
				continue
			}
			// Drain the endpoint if it is not ready or is terminating; unknown Ready (nil) means ready, see https://pkg.go.dev/k8s.io/api/discovery/v1#EndpointConditions
			// Serving is not read: with publishNotReadyAddresses a not-ready pod is ready and must get traffic.
			conditions := endpoint.Conditions
			draining := !ptr.Deref(conditions.Ready, true) || ptr.Deref(conditions.Terminating, false)
			for _, address := range endpoint.Addresses {
				ep := ir.NewDestEndpoint(nil, address, uint32(*port.Port), draining, endpoint.Zone)
				if includePodMetadata {
					ep.Pod = endpointPodIdentity(slice, &endpoint)
				}
				endpoints = append(endpoints, ep)
			}
		}
	}
	return endpoints
}

// endpointPodIdentity returns the name and namespace of the Pod backing an endpoint.
// Only a core Pod reference in the EndpointSlice's own namespace is used, so FQDN
// endpoints, non-Pod targets and cross-namespace references yield no identity.
func endpointPodIdentity(endpointSlice *discoveryv1.EndpointSlice, endpoint *discoveryv1.Endpoint) *ir.PodMetadata {
	ref := endpoint.TargetRef
	if ref == nil || ref.Kind != "Pod" || ref.Name == "" || endpointSlice.Namespace == "" {
		return nil
	}
	if endpointSlice.AddressType != discoveryv1.AddressTypeIPv4 && endpointSlice.AddressType != discoveryv1.AddressTypeIPv6 {
		return nil
	}
	if ref.APIVersion != "" && ref.APIVersion != "v1" {
		return nil
	}
	if ref.Namespace != "" && ref.Namespace != endpointSlice.Namespace {
		return nil
	}
	return &ir.PodMetadata{Name: ref.Name, Namespace: endpointSlice.Namespace}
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

// addressType returns IP or FQDN when every slice has that type, MIXED when they
// differ, and nil when there are no slices. It decides the cluster type (EDS for
// IP, DNS for FQDN), and MIXED makes the backend invalid.
func addressType(slices []*discoveryv1.EndpointSlice) *ir.DestinationAddressType {
	var addressType *ir.DestinationAddressType
	for _, slice := range slices {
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
