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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestFromSlicePodIdentity(t *testing.T) {
	testCases := []struct {
		name        string
		addressType discoveryv1.AddressType
		targetRef   *corev1.ObjectReference
		wantPod     string
	}{
		{
			name:        "pod reference",
			addressType: discoveryv1.AddressTypeIPv4,
			targetRef:   &corev1.ObjectReference{APIVersion: "v1", Kind: "Pod", Namespace: "default", Name: "backend-a"},
			wantPod:     "backend-a",
		},
		{
			name:        "pod reference without namespace",
			addressType: discoveryv1.AddressTypeIPv6,
			targetRef:   &corev1.ObjectReference{Kind: "Pod", Name: "backend-a"},
			wantPod:     "backend-a",
		},
		{
			name:        "no reference",
			addressType: discoveryv1.AddressTypeIPv4,
		},
		{
			name:        "non-pod reference",
			addressType: discoveryv1.AddressTypeIPv4,
			targetRef:   &corev1.ObjectReference{Kind: "Node", Name: "backend-a"},
		},
		{
			name:        "reference to another namespace",
			addressType: discoveryv1.AddressTypeIPv4,
			targetRef:   &corev1.ObjectReference{Kind: "Pod", Namespace: "other", Name: "backend-a"},
		},
		{
			name:        "non-core api version",
			addressType: discoveryv1.AddressTypeIPv4,
			targetRef:   &corev1.ObjectReference{APIVersion: "example.io/v1", Kind: "Pod", Name: "backend-a"},
		},
		{
			name:        "reference without name",
			addressType: discoveryv1.AddressTypeIPv4,
			targetRef:   &corev1.ObjectReference{Kind: "Pod"},
		},
		{
			name:        "fqdn endpoint",
			addressType: discoveryv1.AddressTypeFQDN,
			targetRef:   &corev1.ObjectReference{Kind: "Pod", Name: "backend-a"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			endpointSlice := &discoveryv1.EndpointSlice{
				ObjectMeta:  metav1.ObjectMeta{Namespace: "default"},
				AddressType: tc.addressType,
				Ports: []discoveryv1.EndpointPort{{
					Name:     new("http"),
					Protocol: new(corev1.ProtocolTCP),
					Port:     new(int32(8080)),
				}},
				Endpoints: []discoveryv1.Endpoint{{
					Addresses: []string{"10.0.0.1", "10.0.0.2"},
					TargetRef: tc.targetRef,
				}},
			}

			for _, ep := range FromSlice(endpointSlice, "http", corev1.ProtocolTCP, false) {
				require.Nil(t, ep.Pod)
			}
			endpoints := FromSlice(endpointSlice, "http", corev1.ProtocolTCP, true)
			require.Len(t, endpoints, 2)
			for _, ep := range endpoints {
				if tc.wantPod == "" {
					require.Nil(t, ep.Pod)
				} else {
					require.NotNil(t, ep.Pod)
					require.Equal(t, tc.wantPod, ep.Pod.Name)
					require.Equal(t, "default", ep.Pod.Namespace)
				}
			}
		})
	}
}
