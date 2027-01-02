// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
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

// TestProcessBackendRefsAddsRemoteEndpointSlices verifies that, once remote
// cluster discovery is enabled, every Service backendRef is merged with
// same-named remote-cluster endpoints with no per-Service opt-in required.
func TestProcessBackendRefsAddsRemoteEndpointSlices(t *testing.T) {
	expected := []string{"local-svc-1", "us-east/remote-svc-1"}
	const ns = "default"
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "svc-1", Namespace: ns},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "dummy", Port: 8000}}},
	}
	localEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "local-svc-1"}, service.Name, false)
	remoteEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "remote-svc-1"}, service.Name, false)

	localClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(service, localEndpointSlice).
		WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
		Build()
	remoteClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(service.DeepCopy(), remoteEndpointSlice).
		Build()
	remoteClusters := newTestRemoteClusterManager(t)
	addTestRemoteCluster(remoteClusters, "us-east", remoteClient)
	// A failed slice read must not discard the healthy local and remote endpoints.
	addTestRemoteCluster(remoteClusters, "unavailable", failingListReader{Reader: remoteClient})

	r := &gatewayAPIReconciler{
		log:            logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client:         localClient,
		remoteClusters: remoteClusters,
	}
	resourceMappings := newResourceMapping()
	resourceMappings.insertBackendRef(gwapiv1.BackendObjectReference{
		Name:      gwapiv1.ObjectName(service.Name),
		Namespace: gatewayapi.NamespacePtr(ns),
	})

	gwcResource := resource.NewResources()
	require.NoError(t, r.processBackendRefs(t.Context(), gwcResource, resourceMappings))
	names := make([]string, 0, len(gwcResource.EndpointSlices))
	for _, slice := range gwcResource.EndpointSlices {
		names = append(names, slice.Name)
	}
	require.ElementsMatch(t, expected, names)
	require.Len(t, gwcResource.Services, 1)
	require.Equal(t, "true", gwcResource.Services[0].Labels[resource.RemoteClusterLabel])
}

func TestProcessBackendRefsRemoteServiceAccessDenied(t *testing.T) {
	svc := testRemoteService("ai", "llama", 8000)
	denied := fakeclient.NewClientBuilder().
		WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return apierrors.NewForbidden(corev1.Resource("services"), svc.Name, nil)
			},
		}).Build()
	healthy := fakeclient.NewClientBuilder().WithObjects(svc, testSlice("llama-east", svc.Name)).Build()
	m := newTestRemoteClusterManager(t)
	addTestRemoteCluster(m, "east", healthy)
	addTestRemoteCluster(m, "west", denied)
	r := &gatewayAPIReconciler{log: m.log, client: denied, remoteClusters: m}
	refs := newResourceMapping()
	refs.insertBackendRef(gwapiv1.BackendObjectReference{Name: "llama", Namespace: gatewayapi.NamespacePtr(svc.Namespace)})
	res := resource.NewResources()
	require.NoError(t, r.processBackendRefs(t.Context(), res, refs))
	require.Empty(t, res.Services, "only a local NotFound permits a remote-only Service")
	require.Empty(t, res.EndpointSlices)
}

func TestProcessBackendRefsRemoteOnlyService(t *testing.T) {
	const ns = "default"
	remoteService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "svc-1", Namespace: ns},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "dummy", Port: 8080, Protocol: corev1.ProtocolTCP}}},
	}
	remoteEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "remote-svc-1"}, "svc-1", false)

	// The Service does not exist in the local cluster.
	localClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
		Build()
	remoteClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(remoteService, remoteEndpointSlice).
		Build()
	remoteClusters := newTestRemoteClusterManager(t)
	addTestRemoteCluster(remoteClusters, "us-east", remoteClient)

	r := &gatewayAPIReconciler{
		log:            logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client:         localClient,
		remoteClusters: remoteClusters,
	}
	resourceMappings := newResourceMapping()
	resourceMappings.insertBackendRef(gwapiv1.BackendObjectReference{
		Name:      "svc-1",
		Namespace: gatewayapi.NamespacePtr(ns),
	})

	gwcResource := resource.NewResources()
	require.NoError(t, r.processBackendRefs(t.Context(), gwcResource, resourceMappings))
	require.Len(t, gwcResource.Services, 1)
	require.Equal(t, "svc-1", gwcResource.Services[0].Name)
	require.Equal(t, "true", gwcResource.Services[0].Labels[resource.RemoteClusterLabel])
	require.Equal(t, int32(8080), gwcResource.Services[0].Spec.Ports[0].Port)
	require.Len(t, gwcResource.EndpointSlices, 1)
	require.Equal(t, "us-east/remote-svc-1", gwcResource.EndpointSlices[0].Name)
}

func TestProcessBackendRefsRemoteServiceMarker(t *testing.T) {
	const ns = "ai"
	local := testRemoteService(ns, "llama", 8000)
	local.Spec.ClusterIP = "10.96.0.10"
	local.Labels = map[string]string{"app": "llama", resource.RemoteClusterLabel: "true"}
	remote := testRemoteService(ns, "llama", 8000)
	remoteClient := fakeclient.NewClientBuilder().WithObjects(remote).Build()
	r := &gatewayAPIReconciler{
		log: logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client: fakeclient.NewClientBuilder().WithObjects(local).
			WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).Build(),
	}
	snapshot := func() *corev1.Service {
		t.Helper()
		rm := newResourceMapping()
		rm.insertBackendRef(gwapiv1.BackendObjectReference{Name: "llama", Namespace: gatewayapi.NamespacePtr(ns)})
		res := resource.NewResources()
		require.NoError(t, r.processBackendRefs(t.Context(), res, rm))
		require.Len(t, res.Services, 1)
		require.Empty(t, res.EndpointSlices)
		svc := res.Services[0]
		require.Equal(t, local.Spec.ClusterIP, svc.Spec.ClusterIP)
		require.Equal(t, "llama", svc.Labels["app"])
		return svc
	}
	// A local label cannot force endpoint routing, even with discovery enabled.
	require.NotContains(t, snapshot().Labels, resource.RemoteClusterLabel)
	r.remoteClusters = newTestRemoteClusterManager(t)
	require.NotContains(t, snapshot().Labels, resource.RemoteClusterLabel)
	addTestRemoteCluster(r.remoteClusters, "east", remoteClient)
	require.Equal(t, "true", snapshot().Labels[resource.RemoteClusterLabel])
	require.NoError(t, remoteClient.Delete(t.Context(), remote))
	require.NotContains(t, snapshot().Labels, resource.RemoteClusterLabel)
}

func TestKubernetesServiceBackendRemoteDiscovery(t *testing.T) {
	backend := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{Name: "inference", Namespace: "ai"},
		Spec: egv1a1.BackendSpec{
			Type:              new(egv1a1.BackendTypeKubernetesService),
			KubernetesService: &egv1a1.KubernetesServiceReference{Name: "llama", Port: 8000},
		},
	}
	for _, tc := range []struct {
		name          string
		local, direct bool
		wantSlices    int
	}{
		{"remote only", false, false, 1},
		{"local and remote", true, false, 2},
		{"also referenced directly", true, true, 2},
		{"remote only also referenced directly", false, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestRemoteClusterManager(t)
			svc := testRemoteService("ai", "llama", 8000)
			addTestRemoteCluster(m, "east", fakeclient.NewClientBuilder().WithObjects(svc, testSlice("remote", "llama")).Build())
			local := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).
				WithObjects(backend, testSlice("local", "llama")).
				WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc)
			if tc.local {
				local.WithObjects(svc)
			}
			r := newGatewayAPIReconciler(m.log)
			r.client, r.remoteClusters = local.Build(), m
			rm := newResourceMapping()
			rm.insertBackendRef(gwapiv1.BackendObjectReference{
				Group: new(gwapiv1.Group(egv1a1.GroupName)), Kind: new(gwapiv1.Kind(egv1a1.KindBackend)),
				Name: "inference", Namespace: gatewayapi.NamespacePtr("ai"),
			})
			if tc.direct {
				rm.insertBackendRef(gwapiv1.BackendObjectReference{Name: "llama", Namespace: gatewayapi.NamespacePtr("ai")})
			}
			res := resource.NewResources()
			require.NoError(t, r.processBackendRefs(t.Context(), res, rm))
			require.Len(t, res.Backends, 1)
			require.Len(t, res.Services, 1)
			require.Equal(t, "true", res.Services[0].Labels[resource.RemoteClusterLabel])
			require.Len(t, res.EndpointSlices, tc.wantSlices)
			require.Equal(t, "east/remote", res.EndpointSlices[tc.wantSlices-1].Name)
			require.Contains(t, m.referencedServices, client.ObjectKeyFromObject(svc))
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
