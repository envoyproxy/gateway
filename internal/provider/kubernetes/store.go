// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"net"
	"slices"
	"sync"

	corev1 "k8s.io/api/core/v1"

	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
)

type nodeDetails struct {
	name      string
	addresses status.NodeAddresses
}

// kubernetesProviderStore holds cached information for the kubernetes provider.
type kubernetesProviderStore struct {
	// nodes holds information required for updating Gateway status with the Node
	// addresses, in case the Gateway is exposed on every Node of the cluster, using
	// Service of type NodePort.
	nodes map[string]nodeDetails
	mu    sync.Mutex
}

func newProviderStore() *kubernetesProviderStore {
	return &kubernetesProviderStore{
		nodes: make(map[string]nodeDetails),
	}
}

// addNode stores the node's addresses and reports whether they changed.
func (p *kubernetesProviderStore) addNode(n *corev1.Node) bool {
	details := nodeDetails{name: n.Name}

	var internalIPs, externalIPs status.NodeAddresses
	for _, addr := range n.Status.Addresses {
		var addrs *status.NodeAddresses
		switch addr.Type {
		case corev1.NodeExternalIP:
			addrs = &externalIPs
		case corev1.NodeInternalIP:
			addrs = &internalIPs
		default:
			continue
		}
		if net.ParseIP(addr.Address).To4() != nil {
			addrs.IPv4 = append(addrs.IPv4, addr.Address)
		} else {
			addrs.IPv6 = append(addrs.IPv6, addr.Address)
		}
	}

	// In certain scenarios (like in local KinD clusters), the Node
	// externalIP is not provided, in that case we default back
	// to the internalIP of the Node.
	if len(externalIPs.IPv4) > 0 || len(externalIPs.IPv6) > 0 {
		details.addresses = externalIPs
	} else if len(internalIPs.IPv4) > 0 || len(internalIPs.IPv6) > 0 {
		details.addresses = internalIPs
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	prev, existed := p.nodes[n.Name]
	p.nodes[n.Name] = details
	return !existed || !addressesEqual(prev.addresses, details.addresses)
}

// addressesEqual reports whether two node address sets hold the same IPs.
func addressesEqual(a, b status.NodeAddresses) bool {
	return slices.Equal(a.IPv4, b.IPv4) && slices.Equal(a.IPv6, b.IPv6)
}

// removeNode forgets the node and reports whether it was stored.
func (p *kubernetesProviderStore) removeNode(n *corev1.Node) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, existed := p.nodes[n.Name]
	delete(p.nodes, n.Name)
	return existed
}

func (p *kubernetesProviderStore) listNodeAddresses() status.NodeAddresses {
	p.mu.Lock()
	defer p.mu.Unlock()
	addrs := status.NodeAddresses{}
	for _, n := range p.nodes {
		addrs.IPv4 = append(addrs.IPv4, n.addresses.IPv4...)
		addrs.IPv6 = append(addrs.IPv6, n.addresses.IPv6...)
	}
	return addrs
}

func (p *kubernetesProviderStore) listNodeAddressesForNodes(nodeNames []string) status.NodeAddresses {
	p.mu.Lock()
	defer p.mu.Unlock()
	addrs := status.NodeAddresses{}
	for _, name := range nodeNames {
		if n, ok := p.nodes[name]; ok {
			addrs.IPv4 = append(addrs.IPv4, n.addresses.IPv4...)
			addrs.IPv6 = append(addrs.IPv6, n.addresses.IPv6...)
		}
	}
	return addrs
}
