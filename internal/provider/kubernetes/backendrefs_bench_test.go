// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/logging"
)

// benchCacheClient mimics the manager's informer cache: an indexed lookup followed by a deep
// copy of each match. The fake client is not used because its own overhead would dominate.
type benchCacheClient struct {
	client.Client
	services map[string]*corev1.Service
	backends map[string]*egv1a1.Backend
	// slices is keyed by Service name.
	slices map[string][]*discoveryv1.EndpointSlice
}

func (c *benchCacheClient) Get(_ context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	switch o := obj.(type) {
	case *corev1.Service:
		c.services[key.Name].DeepCopyInto(o)
	case *egv1a1.Backend:
		c.backends[key.Name].DeepCopyInto(o)
	default:
		return fmt.Errorf("unexpected object %T", obj)
	}
	return nil
}

func (c *benchCacheClient) List(_ context.Context, list client.ObjectList, opts ...client.ListOption) error {
	slices, ok := list.(*discoveryv1.EndpointSliceList)
	if !ok {
		return fmt.Errorf("unexpected list %T", list)
	}
	listOpts := (&client.ListOptions{}).ApplyOptions(opts)
	service, ok := listOpts.FieldSelector.RequiresExactMatch(serviceEndpointSliceIndex)
	if !ok {
		return fmt.Errorf("expected a lookup by %s", serviceEndpointSliceIndex)
	}
	for _, slice := range c.slices[service] {
		slices.Items = append(slices.Items, *slice.DeepCopy())
	}
	return nil
}

// BenchmarkProcessBackendRefs processes KubernetesService Backends spread evenly over Services,
// from all Backends sharing one Service to each having its own.
func BenchmarkProcessBackendRefs(b *testing.B) {
	const (
		ns                = "default"
		endpointsPerSlice = 100
	)
	for _, tc := range []struct{ backends, services, slicesPerService int }{
		{backends: 20, services: 1, slicesPerService: 1},
		{backends: 20, services: 1, slicesPerService: 10},
		{backends: 100, services: 20, slicesPerService: 10},
		{backends: 20, services: 20, slicesPerService: 1},
		{backends: 20, services: 20, slicesPerService: 10},
		{backends: 100, services: 100, slicesPerService: 10},
	} {
		b.Run(fmt.Sprintf("backends-%d-services-%d-slices-%d", tc.backends, tc.services, tc.slicesPerService), func(b *testing.B) {
			c := &benchCacheClient{
				services: map[string]*corev1.Service{},
				backends: map[string]*egv1a1.Backend{},
				slices:   map[string][]*discoveryv1.EndpointSlice{},
			}
			for i := range tc.services {
				svc := fmt.Sprintf("svc-%d", i)
				c.services[svc] = &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: svc}}
				for j := range tc.slicesPerService {
					slice := &discoveryv1.EndpointSlice{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: ns,
							Name:      fmt.Sprintf("%s-%d", svc, j),
							Labels:    map[string]string{discoveryv1.LabelServiceName: svc},
						},
						AddressType: discoveryv1.AddressTypeIPv4,
					}
					for k := range endpointsPerSlice {
						slice.Endpoints = append(slice.Endpoints, discoveryv1.Endpoint{
							Addresses:  []string{fmt.Sprintf("10.%d.%d.%d", i, j, k)},
							Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
						})
					}
					c.slices[svc] = append(c.slices[svc], slice)
				}
			}
			refs := make([]gwapiv1.BackendObjectReference, 0, tc.backends)
			for i := range tc.backends {
				name := fmt.Sprintf("backend-%d", i)
				c.backends[name] = &egv1a1.Backend{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
					Spec: egv1a1.BackendSpec{
						Type: new(egv1a1.BackendTypeKubernetesService),
						KubernetesService: &egv1a1.KubernetesServiceReference{
							Name: gwapiv1.ObjectName(fmt.Sprintf("svc-%d", i%tc.services)),
							Port: 8080,
						},
					},
				}
				refs = append(refs, gwapiv1.BackendObjectReference{
					Group:     new(gwapiv1.Group(egv1a1.GroupName)),
					Kind:      new(gwapiv1.Kind(egv1a1.KindBackend)),
					Name:      gwapiv1.ObjectName(name),
					Namespace: gatewayapi.NamespacePtr(ns),
				})
			}
			r := newGatewayAPIReconciler(logging.DefaultLogger(nil, egv1a1.LogLevelError))
			r.client = c

			b.ReportAllocs()
			for b.Loop() {
				resourceMappings := newResourceMapping()
				for _, ref := range refs {
					resourceMappings.insertBackendRef(ref)
				}
				gwcResource := resource.NewResources()
				if err := r.processBackendRefs(b.Context(), gwcResource, resourceMappings); err != nil {
					b.Fatal(err)
				}
				if len(gwcResource.Backends) != tc.backends || len(gwcResource.Services) != tc.services ||
					len(gwcResource.EndpointSlices) != tc.services*tc.slicesPerService {
					b.Fatalf("unexpected resources: %d Backends, %d Services, %d EndpointSlices",
						len(gwcResource.Backends), len(gwcResource.Services), len(gwcResource.EndpointSlices))
				}
			}
		})
	}
}
