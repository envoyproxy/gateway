// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
)

func TestNodeDetailsAddressStore(t *testing.T) {
	store := newProviderStore()
	testCases := []struct {
		name              string
		nodeObject        *corev1.Node
		expectedAddresses status.NodeAddresses
	}{
		{
			name: "No node addresses",
			nodeObject: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node1"},
				Status:     corev1.NodeStatus{Addresses: []corev1.NodeAddress{{}}},
			},
			expectedAddresses: status.NodeAddresses{},
		},
		{
			name: "only external address",
			nodeObject: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node1"},
				Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
					Address: "1.1.1.1",
					Type:    corev1.NodeExternalIP,
				}}},
			},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"1.1.1.1"},
			},
		},
		{
			name: "only internal address",
			nodeObject: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node1"},
				Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
					Address: "1.1.1.1",
					Type:    corev1.NodeInternalIP,
				}}},
			},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"1.1.1.1"},
			},
		},
		{
			name: "prefer external address",
			nodeObject: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node1"},
				Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{
					{
						Address: "1.1.1.1",
						Type:    corev1.NodeExternalIP,
					},
					{
						Address: "2.2.2.2",
						Type:    corev1.NodeInternalIP,
					},
				}},
			},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"1.1.1.1"},
			},
		},
		{
			name: "all external addresses",
			nodeObject: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node1"},
				Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
					Address: "1.1.1.1",
					Type:    corev1.NodeExternalIP,
				}, {
					Address: "2606:4700:4700::1111",
					Type:    corev1.NodeExternalIP,
				}}},
			},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"1.1.1.1"},
				IPv6: []string{"2606:4700:4700::1111"},
			},
		},
		{
			name: "all internal addresses",
			nodeObject: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node1"},
				Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
					Address: "1.1.1.1",
					Type:    corev1.NodeInternalIP,
				}, {
					Address: "2606:4700:4700::1111",
					Type:    corev1.NodeInternalIP,
				}}},
			},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"1.1.1.1"},
				IPv6: []string{"2606:4700:4700::1111"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			store.addNode(tc.nodeObject)
			assert.Equal(t, tc.expectedAddresses, store.listNodeAddresses())
			store.removeNode(tc.nodeObject)
		})
	}
}

func TestListNodeAddressesForNodes(t *testing.T) {
	store := newProviderStore()
	store.addNode(&corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node1"},
		Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
			Address: "1.1.1.1",
			Type:    corev1.NodeExternalIP,
		}}},
	})
	store.addNode(&corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node2"},
		Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
			Address: "2.2.2.2",
			Type:    corev1.NodeExternalIP,
		}}},
	})
	store.addNode(&corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node3"},
		Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
			Address: "3.3.3.3",
			Type:    corev1.NodeExternalIP,
		}}},
	})

	testCases := []struct {
		name              string
		nodeNames         []string
		expectedAddresses status.NodeAddresses
	}{
		{
			name:              "empty node list returns empty addresses",
			nodeNames:         []string{},
			expectedAddresses: status.NodeAddresses{},
		},
		{
			name:              "unknown node name is ignored",
			nodeNames:         []string{"node-unknown"},
			expectedAddresses: status.NodeAddresses{},
		},
		{
			name:      "single node returns only that node's address",
			nodeNames: []string{"node1"},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"1.1.1.1"},
			},
		},
		{
			name:      "subset of nodes returns only matching addresses",
			nodeNames: []string{"node1", "node3"},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"1.1.1.1", "3.3.3.3"},
			},
		},
		{
			name:      "mix of known and unknown nodes ignores unknown",
			nodeNames: []string{"node2", "node-missing"},
			expectedAddresses: status.NodeAddresses{
				IPv4: []string{"2.2.2.2"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expectedAddresses, store.listNodeAddressesForNodes(tc.nodeNames))
		})
	}
}

func TestRace(t *testing.T) {
	s := newProviderStore()

	go func() {
		for {
			select {
			case <-t.Context().Done():
				return
			default:
				s.addNode(&corev1.Node{
					ObjectMeta: metav1.ObjectMeta{Name: "node1"},
					Status:     corev1.NodeStatus{Addresses: []corev1.NodeAddress{{}}},
				})
			}
		}
	}()

	got := s.listNodeAddresses()
	require.Empty(t, got)
}

func TestAddNodeReportsAddressChanges(t *testing.T) {
	store := newProviderStore()
	withIP := func(ip string) *corev1.Node {
		return &corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: "node1"},
			Status: corev1.NodeStatus{Addresses: []corev1.NodeAddress{{
				Address: ip,
				Type:    corev1.NodeInternalIP,
			}}},
		}
	}

	require.True(t, store.addNode(withIP("1.1.1.1")), "first add must report a change")
	require.False(t, store.addNode(withIP("1.1.1.1")), "unchanged addresses must not report a change")
	require.True(t, store.addNode(withIP("1.1.1.2")), "changed addresses must report a change")
	require.True(t, store.removeNode(withIP("1.1.1.2")), "removing a stored node must report a change")
	require.False(t, store.removeNode(withIP("1.1.1.2")), "removing a missing node must not report a change")
}
