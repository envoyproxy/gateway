// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/provider/kubernetes/test"
)

func TestProcessBackendRefsKubernetesServiceBackend(t *testing.T) {
	const ns = "default"
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "svc-1", Namespace: ns},
	}
	backend := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{Name: "backend-svc", Namespace: ns},
		Spec: egv1a1.BackendSpec{
			Type: new(egv1a1.BackendTypeKubernetesService),
			KubernetesService: &egv1a1.KubernetesServiceReference{
				Name: gwapiv1.ObjectName(service.Name),
				Port: 8080,
			},
		},
	}
	matchingEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-svc-1"}, service.Name, false)
	otherEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-other"}, "other", false)

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(service, backend, matchingEndpointSlice, otherEndpointSlice).
		WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
		Build()

	r := &gatewayAPIReconciler{
		log:              logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client:           fakeClient,
		backendCRDExists: true,
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				ExtensionAPIs: &egv1a1.ExtensionAPISettings{EnableBackend: true},
			},
		},
	}

	resourceMappings := newResourceMapping()
	resourceMappings.insertBackendRef(gwapiv1.BackendObjectReference{
		Group:     new(gwapiv1.Group(egv1a1.GroupName)),
		Kind:      new(gwapiv1.Kind(egv1a1.KindBackend)),
		Name:      gwapiv1.ObjectName(backend.Name),
		Namespace: gatewayapi.NamespacePtr(ns),
	})

	gwcResource := resource.NewResources()
	require.NoError(t, r.processBackendRefs(t.Context(), gwcResource, resourceMappings))

	require.Len(t, gwcResource.Backends, 1)
	require.Len(t, gwcResource.Services, 1)
	require.Equal(t, service.Name, gwcResource.Services[0].Name)
	require.Len(t, gwcResource.EndpointSlices, 1)
	require.Equal(t, matchingEndpointSlice.Name, gwcResource.EndpointSlices[0].Name)
}

func TestProcessBackendRefsResolvesSharedServiceOnce(t *testing.T) {
	const ns, backends = "default", 5
	service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc-1", Namespace: ns}}
	var serviceGets, sliceLists int
	builder := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(service, test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-svc-1"}, service.Name, false)).
		WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*corev1.Service); ok {
					serviceGets++
				}
				return c.Get(ctx, key, obj, opts...)
			},
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				if _, ok := list.(*discoveryv1.EndpointSliceList); ok {
					sliceLists++
				}
				return c.List(ctx, list, opts...)
			},
		})
	refs := make([]gwapiv1.BackendObjectReference, 0, 1+backends)
	refs = append(refs, gwapiv1.BackendObjectReference{Name: gwapiv1.ObjectName(service.Name), Namespace: gatewayapi.NamespacePtr(ns)})
	for i := range backends {
		name := fmt.Sprintf("backend-%d", i)
		builder.WithObjects(
			&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}},
			&egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
				Spec: egv1a1.BackendSpec{
					Type:              new(egv1a1.BackendTypeKubernetesService),
					KubernetesService: &egv1a1.KubernetesServiceReference{Name: gwapiv1.ObjectName(service.Name), Port: 8080},
					TLS: &egv1a1.BackendTLSSettings{
						CACertificateRefs: []gwapiv1.LocalObjectReference{{Kind: resource.KindConfigMap, Name: gwapiv1.ObjectName(name)}},
					},
				},
			})
		refs = append(refs, gwapiv1.BackendObjectReference{
			Group:     new(gwapiv1.Group(egv1a1.GroupName)),
			Kind:      new(gwapiv1.Kind(egv1a1.KindBackend)),
			Name:      gwapiv1.ObjectName(name),
			Namespace: gatewayapi.NamespacePtr(ns),
		})
	}
	r := newGatewayAPIReconciler(logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo))
	r.client = builder.Build()

	// Each GatewayClass snapshot resolves the Service again, but only once.
	for snapshot := 1; snapshot <= 2; snapshot++ {
		resourceMappings := newResourceMapping()
		for _, ref := range refs {
			resourceMappings.insertBackendRef(ref)
		}
		gwcResource := resource.NewResources()
		require.NoError(t, r.processBackendRefs(t.Context(), gwcResource, resourceMappings))

		require.Equal(t, snapshot, serviceGets)
		require.Equal(t, snapshot, sliceLists)
		require.Len(t, gwcResource.Backends, backends)
		require.Len(t, gwcResource.ConfigMaps, backends, "each Backend's own TLS settings are still processed")
		require.Len(t, gwcResource.Services, 1)
		require.Len(t, gwcResource.EndpointSlices, 1)
	}
}

func TestProcessBackendRefsRetriesSharedServiceAfterFailure(t *testing.T) {
	const ns = "default"
	for _, failedRead := range []string{"Service", "EndpointSlices"} {
		t.Run(failedRead, func(t *testing.T) {
			service := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "svc-1", Namespace: ns}}
			backend := &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "backend-svc", Namespace: ns},
				Spec: egv1a1.BackendSpec{
					Type:              new(egv1a1.BackendTypeKubernetesService),
					KubernetesService: &egv1a1.KubernetesServiceReference{Name: gwapiv1.ObjectName(service.Name), Port: 8080},
				},
			}
			// Only the first read fails, with an error that is not transient.
			failed := false
			failOnce := func(matches bool) error {
				if !matches || failed {
					return nil
				}
				failed = true
				return apierrors.NewForbidden(corev1.Resource("test"), service.Name, nil)
			}
			r := newGatewayAPIReconciler(logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo))
			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(service, backend, test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-svc-1"}, service.Name, false)).
				WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
				WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						_, isService := obj.(*corev1.Service)
						if err := failOnce(isService && failedRead == "Service"); err != nil {
							return err
						}
						return c.Get(ctx, key, obj, opts...)
					},
					List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
						_, isSlices := list.(*discoveryv1.EndpointSliceList)
						if err := failOnce(isSlices && failedRead == "EndpointSlices"); err != nil {
							return err
						}
						return c.List(ctx, list, opts...)
					},
				}).Build()

			resourceMappings := newResourceMapping()
			resourceMappings.insertBackendRef(gwapiv1.BackendObjectReference{
				Name: gwapiv1.ObjectName(service.Name), Namespace: gatewayapi.NamespacePtr(ns),
			})
			resourceMappings.insertBackendRef(gwapiv1.BackendObjectReference{
				Group: new(gwapiv1.Group(egv1a1.GroupName)), Kind: new(gwapiv1.Kind(egv1a1.KindBackend)),
				Name: gwapiv1.ObjectName(backend.Name), Namespace: gatewayapi.NamespacePtr(ns),
			})
			gwcResource := resource.NewResources()
			require.NoError(t, r.processBackendRefs(t.Context(), gwcResource, resourceMappings))
			require.True(t, failed)
			require.Len(t, gwcResource.Services, 1)
			require.Len(t, gwcResource.EndpointSlices, 1)
		})
	}
}

func TestServiceBackendIndexFunc(t *testing.T) {
	kubernetesServiceType := new(egv1a1.BackendTypeKubernetesService)
	endpointsType := new(egv1a1.BackendTypeEndpoints)

	tests := []struct {
		name     string
		backend  *egv1a1.Backend
		expected []string
	}{
		{
			name: "KubernetesService Backend is indexed by its Service",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "b", Namespace: "default"},
				Spec: egv1a1.BackendSpec{
					Type:              kubernetesServiceType,
					KubernetesService: &egv1a1.KubernetesServiceReference{Name: "svc-1", Port: 8080},
				},
			},
			expected: []string{"default/svc-1"},
		},
		{
			name: "Endpoints Backend is not indexed",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "b", Namespace: "default"},
				Spec:       egv1a1.BackendSpec{Type: endpointsType},
			},
		},
		{
			name: "KubernetesService Backend without kubernetesService is not indexed",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "b", Namespace: "default"},
				Spec:       egv1a1.BackendSpec{Type: kubernetesServiceType},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, serviceBackendIndexFunc(tc.backend))
		})
	}
}
