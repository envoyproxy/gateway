// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/xds/bootstrap"
)

func TestGetIREndpointsFromEndpointSlicePodIdentity(t *testing.T) {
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

			for _, ep := range getIREndpointsFromEndpointSlice(endpointSlice, "http", corev1.ProtocolTCP, false) {
				require.Nil(t, ep.Pod)
			}
			endpoints := getIREndpointsFromEndpointSlice(endpointSlice, "http", corev1.ProtocolTCP, true)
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

func TestEndpointPodMetadataOptIn(t *testing.T) {
	for _, tc := range []struct {
		config  string
		enabled bool
	}{
		{`{}`, false},
		{`{"xds":{"metadata":{"endpoint":{}}}}`, false},
		{`{"xds":{"metadata":{"endpoint":{"pod":{}}}}}`, true},
	} {
		var proxy egv1a1.EnvoyProxy
		require.NoError(t, json.Unmarshal([]byte(tc.config), &proxy.Spec))
		require.Equal(t, tc.enabled, endpointPodMetadataEnabled(&proxy))
	}
}

func TestTranslateEndpointPodMetadata(t *testing.T) {
	input, err := os.ReadFile("testdata/envoyproxy-endpoint-routing-for-gateway.in.yaml")
	require.NoError(t, err)
	base, err := os.ReadFile("testdata/base/base.yaml")
	require.NoError(t, err)
	var baseResources resource.Resources
	mustUnmarshal(t, base, &baseResources)

	for _, tc := range []struct {
		name        string
		proxyConfig string
		wantHost    string
		wantPod     *ir.PodMetadata
	}{
		{"disabled", `{"routingType":"Endpoint"}`, "10.0.0.1", nil},
		{"enabled", `{"routingType":"Endpoint","xds":{"metadata":{"endpoint":{"pod":{}}}}}`, "10.0.0.1", &ir.PodMetadata{Name: "backend-a", Namespace: "default"}},
		{"service routing", `{"routingType":"Service","xds":{"metadata":{"endpoint":{"pod":{}}}}}`, "10.0.0.2", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resources resource.Resources
			mustUnmarshal(t, input, &resources)
			resources.Secrets = baseResources.Secrets
			mustUnmarshal(t, []byte(tc.proxyConfig), &resources.EnvoyProxiesForGateways[0].Spec)
			resources.Namespaces = []*corev1.Namespace{
				{ObjectMeta: metav1.ObjectMeta{Name: "default"}},
				{ObjectMeta: metav1.ObjectMeta{Name: "envoy-gateway"}},
			}
			resources.Services = []*corev1.Service{{
				ObjectMeta: metav1.ObjectMeta{Name: "service-1", Namespace: "default"},
				Spec: corev1.ServiceSpec{
					ClusterIP: "10.0.0.2",
					Ports:     []corev1.ServicePort{{Name: "http", Port: 8080, Protocol: corev1.ProtocolTCP}},
				},
			}}
			resources.EndpointSlices = []*discoveryv1.EndpointSlice{{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "default",
					Labels:    map[string]string{discoveryv1.LabelServiceName: "service-1"},
				},
				AddressType: discoveryv1.AddressTypeIPv4,
				Ports:       []discoveryv1.EndpointPort{{Name: new("http"), Port: new(int32(8080)), Protocol: new(corev1.ProtocolTCP)}},
				Endpoints: []discoveryv1.Endpoint{{
					Addresses: []string{"10.0.0.1"},
					TargetRef: &corev1.ObjectReference{Kind: "Pod", Name: "backend-a"},
				}},
			}}
			translator := &Translator{
				BootstrapValidator:    bootstrap.Validator{},
				GatewayControllerName: egv1a1.GatewayControllerName,
				GatewayClassName:      "envoy-gateway-class",
				ControllerNamespace:   "envoy-gateway-system",
				Logger:                logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
			}

			result, err := translator.Translate(t.Context(), &resources)
			require.NoError(t, err)
			xds := result.XdsIR["envoy-gateway/gateway-1"]
			require.NotNil(t, xds)
			require.Len(t, xds.HTTP, 1)
			require.Len(t, xds.HTTP[0].Routes, 1)
			destination := xds.HTTP[0].Routes[0].Destination
			require.NotNil(t, destination)
			require.Len(t, destination.Settings, 1)
			require.Len(t, destination.Settings[0].Endpoints, 1)
			endpoint := destination.Settings[0].Endpoints[0]
			require.Equal(t, tc.wantHost, endpoint.Host)
			require.Equal(t, tc.wantPod, endpoint.Pod)
		})
	}
}
