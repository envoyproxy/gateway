// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/wait"
	discoveryfake "k8s.io/client-go/discovery/fake"
	clientgotesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/proxy"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/provider/kubernetes/test"
	"github.com/envoyproxy/gateway/internal/utils"
)

func TestAddGatewayClassFinalizer(t *testing.T) {
	testCases := []struct {
		name   string
		gc     *gwapiv1.GatewayClass
		expect []string
	}{
		{
			name: "gatewayclass with no finalizers",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-gc",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: egv1a1.GatewayControllerName,
				},
			},
			expect: []string{gatewayClassFinalizer},
		},
		{
			name: "gatewayclass with a different finalizer",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-gc",
					Finalizers: []string{"fooFinalizer"},
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: egv1a1.GatewayControllerName,
				},
			},
			expect: []string{"fooFinalizer", gatewayClassFinalizer},
		},
		{
			name: "gatewayclass with existing gatewayclass finalizer",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-gc",
					Finalizers: []string{gatewayClassFinalizer},
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: egv1a1.GatewayControllerName,
				},
			},
			expect: []string{gatewayClassFinalizer},
		},
	}

	// Create the reconciler.
	r := new(gatewayAPIReconciler)
	ctx := context.Background()

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r.client = fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(tc.gc).Build()
			err := r.addFinalizer(ctx, tc.gc)
			require.NoError(t, err)
			key := types.NamespacedName{Name: tc.gc.Name}
			err = r.client.Get(ctx, key, tc.gc)
			require.NoError(t, err)
			require.Equal(t, tc.expect, tc.gc.Finalizers)
		})
	}
}

func TestIsCustomBackendResource(t *testing.T) {
	testCases := []struct {
		name           string
		extBackendGVKs []schema.GroupVersionKind
		group          *gwapiv1.Group
		kind           string
		expected       bool
	}{
		{
			name:           "no extension backend GVKs configured",
			extBackendGVKs: []schema.GroupVersionKind{},
			group:          new(gwapiv1.Group("storage.example.io")),
			kind:           "S3Backend",
			expected:       false,
		},
		{
			name: "matching group and kind",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
				{Group: "compute.example.io", Version: "v1alpha1", Kind: "LambdaBackend"},
			},
			group:    new(gwapiv1.Group("storage.example.io")),
			kind:     "S3Backend",
			expected: true,
		},
		{
			name: "matching kind but different group",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
			},
			group:    new(gwapiv1.Group("compute.example.io")),
			kind:     "S3Backend",
			expected: false,
		},
		{
			name: "matching group but different kind",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
			},
			group:    new(gwapiv1.Group("storage.example.io")),
			kind:     "LambdaBackend",
			expected: false,
		},
		{
			name: "nil group with empty string group in GVK",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "", Version: "v1", Kind: "Service"},
			},
			group:    nil,
			kind:     "Service",
			expected: true,
		},
		{
			name: "nil group with non-empty group in GVK",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
			},
			group:    nil,
			kind:     "S3Backend",
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := &gatewayAPIReconciler{
				extBackendGVKs: tc.extBackendGVKs,
			}
			result := r.isCustomBackendResource(tc.group, tc.kind)
			require.Equal(t, tc.expected, result)
		})
	}
}

func TestProcessBackendRefsWithCustomBackends(t *testing.T) {
	ctx := context.Background()

	// Create test custom backend resources
	s3Backend := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "storage.example.io/v1alpha1",
			"kind":       "S3Backend",
			"metadata": map[string]interface{}{
				"name":      "s3-backend",
				"namespace": "default",
			},
			"spec": map[string]interface{}{
				"bucket": "my-s3-bucket",
				"region": "us-west-2",
			},
		},
	}

	lambdaBackend := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "compute.example.io/v1alpha1",
			"kind":       "LambdaBackend",
			"metadata": map[string]interface{}{
				"name":      "lambda-backend",
				"namespace": "default",
			},
			"spec": map[string]interface{}{
				"functionName": "my-function",
				"region":       "us-west-2",
			},
		},
	}

	customService := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "custom.example.io/v1",
			"kind":       "Service",
			"metadata": map[string]interface{}{
				"name":      "custom-service",
				"namespace": "default",
			},
		},
	}

	testCases := []struct {
		name                    string
		extBackendGVKs          []schema.GroupVersionKind
		backendRefs             []gwapiv1.BackendObjectReference
		existingExtFilters      map[utils.NamespacedNameWithGroupKind]unstructured.Unstructured
		expectedExtFiltersCount int
		expectedNamespaces      []string
	}{
		{
			name: "process custom S3 backend",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
			},
			backendRefs: []gwapiv1.BackendObjectReference{
				{
					Group:     new(gwapiv1.Group("storage.example.io")),
					Kind:      new(gwapiv1.Kind("S3Backend")),
					Name:      "s3-backend",
					Namespace: new(gwapiv1.Namespace("default")),
				},
			},
			existingExtFilters: map[utils.NamespacedNameWithGroupKind]unstructured.Unstructured{
				{
					NamespacedName: types.NamespacedName{Namespace: "default", Name: "s3-backend"},
					GroupKind:      schema.GroupKind{Group: "storage.example.io", Kind: "S3Backend"},
				}: *s3Backend,
			},
			expectedExtFiltersCount: 1,
			expectedNamespaces:      []string{"default"},
		},
		{
			name: "process multiple custom backends",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
				{Group: "compute.example.io", Version: "v1alpha1", Kind: "LambdaBackend"},
			},
			backendRefs: []gwapiv1.BackendObjectReference{
				{
					Group:     new(gwapiv1.Group("storage.example.io")),
					Kind:      new(gwapiv1.Kind("S3Backend")),
					Name:      "s3-backend",
					Namespace: new(gwapiv1.Namespace("default")),
				},
				{
					Group:     new(gwapiv1.Group("compute.example.io")),
					Kind:      new(gwapiv1.Kind("LambdaBackend")),
					Name:      "lambda-backend",
					Namespace: new(gwapiv1.Namespace("default")),
				},
			},
			existingExtFilters: map[utils.NamespacedNameWithGroupKind]unstructured.Unstructured{
				{
					NamespacedName: types.NamespacedName{Namespace: "default", Name: "s3-backend"},
					GroupKind:      schema.GroupKind{Group: "storage.example.io", Kind: "S3Backend"},
				}: *s3Backend,
				{
					NamespacedName: types.NamespacedName{Namespace: "default", Name: "lambda-backend"},
					GroupKind:      schema.GroupKind{Group: "compute.example.io", Kind: "LambdaBackend"},
				}: *lambdaBackend,
			},
			expectedExtFiltersCount: 2,
			expectedNamespaces:      []string{"default"},
		},
		{
			name: "process custom backend whose kind collides with a built-in kind",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "custom.example.io", Version: "v1", Kind: "Service"},
			},
			backendRefs: []gwapiv1.BackendObjectReference{
				{
					Group:     new(gwapiv1.Group("custom.example.io")),
					Kind:      new(gwapiv1.Kind("Service")),
					Name:      "custom-service",
					Namespace: new(gwapiv1.Namespace("default")),
				},
			},
			existingExtFilters: map[utils.NamespacedNameWithGroupKind]unstructured.Unstructured{
				{
					NamespacedName: types.NamespacedName{Namespace: "default", Name: "custom-service"},
					GroupKind:      schema.GroupKind{Group: "custom.example.io", Kind: "Service"},
				}: *customService,
			},
			expectedExtFiltersCount: 1,
			expectedNamespaces:      []string{"default"},
		},
		{
			name: "skip non-custom backends",
			extBackendGVKs: []schema.GroupVersionKind{
				{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
			},
			backendRefs: []gwapiv1.BackendObjectReference{
				{
					// Standard Service backend - should be skipped
					Kind:      new(gwapiv1.Kind("Service")),
					Name:      "my-service",
					Namespace: new(gwapiv1.Namespace("default")),
				},
			},
			existingExtFilters:      map[utils.NamespacedNameWithGroupKind]unstructured.Unstructured{},
			expectedExtFiltersCount: 0,
			expectedNamespaces:      []string{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Create fake client
			fakeClient := fakeclient.NewClientBuilder().Build()

			// Create reconciler with test configuration
			r := &gatewayAPIReconciler{
				extBackendGVKs: tc.extBackendGVKs,
				log:            logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				client:         fakeClient,
			}

			// Create resource mappings
			resourceMappings := &resourceMappings{
				allAssociatedBackendRefs:                make(map[utils.NamespacedNameWithGroupKind]gwapiv1.BackendObjectReference),
				allAssociatedNamespaces:                 sets.New[string](),
				allAssociatedBackendRefExtensionFilters: sets.New[utils.NamespacedNameWithGroupKind](),
				extensionRefFilters:                     tc.existingExtFilters,
			}

			// Add backend refs to the mapping
			for _, backendRef := range tc.backendRefs {
				resourceMappings.insertBackendRef(backendRef)
			}

			// Create empty resource tree
			gwcResource := &resource.Resources{
				ExtensionRefFilters: []unstructured.Unstructured{},
			}

			// Call the function under test
			require.NoError(t, r.processBackendRefs(ctx, gwcResource, resourceMappings))
			// Compare the results
			require.Len(t, gwcResource.ExtensionRefFilters, tc.expectedExtFiltersCount)

			for _, expectedNS := range tc.expectedNamespaces {
				require.True(t, resourceMappings.allAssociatedNamespaces.Has(expectedNS))
			}
		})
	}
}

func TestProcessBackendRefsUsesEndpointSliceIndex(t *testing.T) {
	const ns = "default"
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "backend",
			Namespace: ns,
		},
	}
	matchingEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-backend"}, service.Name, false)
	otherEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-other"}, "other", false)

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(service, matchingEndpointSlice, otherEndpointSlice).
		WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
		Build()

	r := &gatewayAPIReconciler{
		log:    logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client: fakeClient,
	}

	resourceMappings := newResourceMapping()
	resourceMappings.insertBackendRef(gwapiv1.BackendObjectReference{
		Name:      gwapiv1.ObjectName(service.Name),
		Namespace: gatewayapi.NamespacePtr(ns),
	})

	gwcResource := resource.NewResources()
	require.NoError(t, r.processBackendRefs(t.Context(), gwcResource, resourceMappings))

	require.Len(t, gwcResource.Services, 1)
	require.Equal(t, service.Name, gwcResource.Services[0].Name)
	require.Len(t, gwcResource.EndpointSlices, 1)
	require.Equal(t, matchingEndpointSlice.Name, gwcResource.EndpointSlices[0].Name)
}

func TestProcessBackendRefsEndpointSliceIndexDisabled(t *testing.T) {
	const ns = "default"
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "backend",
			Namespace: ns,
		},
	}
	matchingEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-backend"}, service.Name, false)
	otherEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Namespace: ns, Name: "es-other"}, "other", false)

	// Do not register EndpointSlice field indexes here. This verifies the disabled
	// runtime flag path falls back to label selection instead of using MatchingFields.
	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(service, matchingEndpointSlice, otherEndpointSlice).
		Build()

	r := &gatewayAPIReconciler{
		log:    logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client: fakeClient,
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				RuntimeFlags: &egv1a1.RuntimeFlags{
					Disabled: []egv1a1.RuntimeFlag{egv1a1.EndpointSliceIndex},
				},
			},
		},
	}

	resourceMappings := newResourceMapping()
	resourceMappings.insertBackendRef(gwapiv1.BackendObjectReference{
		Name:      gwapiv1.ObjectName(service.Name),
		Namespace: gatewayapi.NamespacePtr(ns),
	})

	gwcResource := resource.NewResources()
	require.NoError(t, r.processBackendRefs(t.Context(), gwcResource, resourceMappings))

	require.Len(t, gwcResource.Services, 1)
	require.Equal(t, service.Name, gwcResource.Services[0].Name)
	require.Len(t, gwcResource.EndpointSlices, 1)
	require.Equal(t, matchingEndpointSlice.Name, gwcResource.EndpointSlices[0].Name)
}

func TestProcessRateLimitService(t *testing.T) {
	const ns = "envoy-gateway-system"
	rateLimitService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      rateLimitServiceName,
			Namespace: ns,
		},
	}
	matchingEndpointSlice := test.GetEndpointSlice(
		types.NamespacedName{Namespace: ns, Name: "envoy-ratelimit-abcde"}, rateLimitServiceName, false)
	otherEndpointSlice := test.GetEndpointSlice(
		types.NamespacedName{Namespace: ns, Name: "es-other"}, "other", false)

	testCases := []struct {
		name           string
		envoyGateway   *egv1a1.EnvoyGateway
		objects        []client.Object
		expectNotFound bool
		expectSvc      bool
		expectEPS      bool
	}{
		{
			name:         "global rate limit disabled",
			envoyGateway: &egv1a1.EnvoyGateway{},
			objects:      []client.Object{rateLimitService, matchingEndpointSlice, otherEndpointSlice},
			expectSvc:    false,
			expectEPS:    false,
		},
		{
			// Mirrors processEnvoyTLSSecret: a Get error (including NotFound) is
			// returned to the caller, which logs it and continues rather than
			// failing the reconcile - this Service may not exist yet at startup.
			name:           "global rate limit enabled but service not found",
			envoyGateway:   &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RateLimit: &egv1a1.RateLimit{}}},
			objects:        nil,
			expectNotFound: true,
			expectSvc:      false,
			expectEPS:      false,
		},
		{
			name:         "global rate limit enabled and service discovered",
			envoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RateLimit: &egv1a1.RateLimit{}}},
			objects:      []client.Object{rateLimitService, matchingEndpointSlice, otherEndpointSlice},
			expectSvc:    true,
			expectEPS:    true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			fakeClient := fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(tc.objects...).
				WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
				Build()

			r := &gatewayAPIReconciler{
				log:          logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				client:       fakeClient,
				namespace:    ns,
				envoyGateway: tc.envoyGateway,
			}

			gwcResource := resource.NewResources()
			err := r.processRateLimitService(t.Context(), gwcResource, newResourceMapping())
			if tc.expectNotFound {
				require.Error(t, err)
				require.True(t, kerrors.IsNotFound(err))
			} else {
				require.NoError(t, err)
			}

			if tc.expectSvc {
				require.Len(t, gwcResource.Services, 1)
				require.Equal(t, rateLimitServiceName, gwcResource.Services[0].Name)
			} else {
				require.Empty(t, gwcResource.Services)
			}

			if tc.expectEPS {
				require.Len(t, gwcResource.EndpointSlices, 1)
				require.Equal(t, matchingEndpointSlice.Name, gwcResource.EndpointSlices[0].Name)
			} else {
				require.Empty(t, gwcResource.EndpointSlices)
			}
		})
	}
}

func TestProcessGatewaysListsExtensionResourcesOnce(t *testing.T) {
	const ns = "default"
	extFilterGVK := schema.GroupVersionKind{Group: "gateway.example.io", Version: "v1alpha1", Kind: "CustomFilter"}
	extBackendGVK := schema.GroupVersionKind{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"}

	gc := test.GetGatewayClass("test", egv1a1.GatewayControllerName, nil)
	gw1 := test.GetGateway(types.NamespacedName{Namespace: ns, Name: "gw-1"}, gc.Name, 80)
	gw2 := test.GetGateway(types.NamespacedName{Namespace: ns, Name: "gw-2"}, gc.Name, 80)

	newExtResource := func(gvk schema.GroupVersionKind, name string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		u.SetName(name)
		u.SetNamespace(ns)
		return u
	}

	сalls := map[string]int{}
	countingLists := interceptor.Funcs{
		List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if uList, ok := list.(*unstructured.UnstructuredList); ok {
				сalls[strings.TrimSuffix(uList.GroupVersionKind().Kind, "List")]++
			}
			return cli.List(ctx, list, opts...)
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(newTestScheme(extFilterGVK, extBackendGVK)).
		WithObjects(gc, gw1, gw2,
			newExtResource(extFilterGVK, "custom-filter"),
			newExtResource(extBackendGVK, "s3-backend")).
		WithIndex(&gwapiv1.Gateway{}, classGatewayIndex, gatewayIndexFunc).
		WithIndex(&gwapiv1.HTTPRoute{}, gatewayHTTPRouteIndex, gatewayHTTPRouteIndexFunc).
		WithInterceptorFuncs(countingLists).
		Build()

	r := &gatewayAPIReconciler{
		log:            logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client:         fakeClient,
		extGVKs:        []schema.GroupVersionKind{extFilterGVK},
		extBackendGVKs: []schema.GroupVersionKind{extBackendGVK},
	}

	resourceTree := resource.NewResources()
	resourceMap := newResourceMapping()
	require.NoError(t, r.processGateways(t.Context(), gc, resourceTree, resourceMap))

	require.Len(t, resourceTree.Gateways, 2)
	require.Equal(t, 1, сalls[extFilterGVK.Kind])  // called only once
	require.Equal(t, 1, сalls[extBackendGVK.Kind]) // called only once
	require.Len(t, resourceMap.extensionRefFilters, 2)
}

func TestRemoveGatewayClassFinalizer(t *testing.T) {
	testCases := []struct {
		name   string
		gc     *gwapiv1.GatewayClass
		expect []string
	}{
		{
			name: "gatewayclass with no finalizers",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-gc",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: egv1a1.GatewayControllerName,
				},
			},
			expect: nil,
		},
		{
			name: "gatewayclass with a different finalizer",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-gc",
					Finalizers: []string{"fooFinalizer"},
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: egv1a1.GatewayControllerName,
				},
			},
			expect: []string{"fooFinalizer"},
		},
		{
			name: "gatewayclass with existing gatewayclass finalizer",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-gc",
					Finalizers: []string{gatewayClassFinalizer},
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: egv1a1.GatewayControllerName,
				},
			},
			expect: nil,
		},
	}

	// Create the reconciler.
	r := new(gatewayAPIReconciler)
	ctx := context.Background()

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r.client = fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(tc.gc).Build()
			err := r.removeFinalizer(ctx, tc.gc)
			require.NoError(t, err)
			key := types.NamespacedName{Name: tc.gc.Name}
			err = r.client.Get(ctx, key, tc.gc)
			require.NoError(t, err)
			require.Equal(t, tc.expect, tc.gc.Finalizers)
		})
	}
}

func TestProcessGatewayClassParamsRef(t *testing.T) {
	gcCtrlName := gwapiv1.GatewayController(egv1a1.GatewayControllerName)

	testCases := []struct {
		name                 string
		gc                   *gwapiv1.GatewayClass
		ep                   *egv1a1.EnvoyProxy
		gatewayNamespaceMode bool
		expected             bool
		expectedError        string
	}{
		{
			name: "valid envoyproxy reference",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: gcCtrlName,
					ParametersRef: &gwapiv1.ParametersReference{
						Group:     gwapiv1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1.Kind(egv1a1.KindEnvoyProxy),
						Name:      "test",
						Namespace: gatewayapi.NamespacePtr(config.DefaultNamespace),
					},
				},
			},
			ep: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: config.DefaultNamespace,
					Name:      "test",
				},
			},
			expected: true,
		},
		{
			name: "envoyproxy kind does not exist",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: gcCtrlName,
					ParametersRef: &gwapiv1.ParametersReference{
						Group:     gwapiv1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1.Kind(egv1a1.KindEnvoyProxy),
						Name:      "test",
						Namespace: gatewayapi.NamespacePtr(config.DefaultNamespace),
					},
				},
			},
			expected: false,
		},
		{
			name: "referenced envoyproxy does not exist",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: gcCtrlName,
					ParametersRef: &gwapiv1.ParametersReference{
						Group:     gwapiv1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1.Kind(egv1a1.KindEnvoyProxy),
						Name:      "non-exist",
						Namespace: gatewayapi.NamespacePtr(config.DefaultNamespace),
					},
				},
			},
			ep: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: config.DefaultNamespace,
					Name:      "test",
				},
			},
			expected: false,
		},
		{
			name: "invalid gatewayclass parameters ref",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: gcCtrlName,
					ParametersRef: &gwapiv1.ParametersReference{
						Group:     gwapiv1.Group("UnSupportedGroup"),
						Kind:      gwapiv1.Kind("UnSupportedKind"),
						Name:      "test",
						Namespace: gatewayapi.NamespacePtr(config.DefaultNamespace),
					},
				},
			},
			ep: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: config.DefaultNamespace,
					Name:      "test",
				},
			},
			expected: false,
		},
		{
			name: "incompatible configuration: merged gateways with gateway namespace mode",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-merged-gw",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: gcCtrlName,
					ParametersRef: &gwapiv1.ParametersReference{
						Group:     gwapiv1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1.Kind(egv1a1.KindEnvoyProxy),
						Name:      "test-merge-gw",
						Namespace: gatewayapi.NamespacePtr(config.DefaultNamespace),
					},
				},
			},
			ep: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: config.DefaultNamespace,
					Name:      "test-merge-gw",
				},
				Spec: egv1a1.EnvoyProxySpec{
					MergeGateways: new(true),
				},
			},
			gatewayNamespaceMode: true,
			expected:             false,
			expectedError:        "using Merged Gateways with Gateway Namespace Mode is not supported",
		},
		{
			name: "valid merged gateways enabled configuration",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-merge-gw",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: gcCtrlName,
					ParametersRef: &gwapiv1.ParametersReference{
						Group:     gwapiv1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1.Kind(egv1a1.KindEnvoyProxy),
						Name:      "test-merge-gw",
						Namespace: gatewayapi.NamespacePtr(config.DefaultNamespace),
					},
				},
			},
			ep: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: config.DefaultNamespace,
					Name:      "test-merge-gw",
				},
				Spec: egv1a1.EnvoyProxySpec{
					MergeGateways: new(true),
				},
			},
			gatewayNamespaceMode: false,
			expected:             true,
		},
		{
			name: "valid gateway namespace mode enabled configuration",
			gc: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
				},
				Spec: gwapiv1.GatewayClassSpec{
					ControllerName: gcCtrlName,
					ParametersRef: &gwapiv1.ParametersReference{
						Group:     gwapiv1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1.Kind(egv1a1.KindEnvoyProxy),
						Name:      "test",
						Namespace: gatewayapi.NamespacePtr(config.DefaultNamespace),
					},
				},
			},
			ep: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: config.DefaultNamespace,
					Name:      "test",
				},
			},
			gatewayNamespaceMode: true,
			expected:             true,
		},
	}

	for i := range testCases {
		tc := testCases[i]

		// Create the reconciler.
		logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

		r := &gatewayAPIReconciler{
			log:                  logger,
			classController:      gcCtrlName,
			namespace:            config.DefaultNamespace,
			gatewayNamespaceMode: tc.gatewayNamespaceMode,
		}

		// Run the test cases.
		t.Run(tc.name, func(t *testing.T) {
			if tc.ep != nil {
				r.client = fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithObjects(tc.ep).
					Build()
			} else {
				r.client = fakeclient.NewClientBuilder().
					Build()
			}

			// Process the test case gatewayclasses.
			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()
			err := r.processGatewayClassParamsRef(context.Background(), tc.gc, resourceMap, resourceTree)
			if tc.expected {
				require.NoError(t, err)
				// Ensure the resource tree and map are as expected.
				require.Equal(t, tc.ep, resourceTree.EnvoyProxyForGatewayClass)
			} else {
				require.Error(t, err)
				if tc.expectedError != "" {
					require.Contains(t, err.Error(), tc.expectedError)
				}
			}
		})
	}
}

// TestProcessEnvoyProxyTelemetryReferenceGrant covers GHSA-w8pq-w3vf-3w7r: a cross-namespace
// Telemetry backendRef must have its permitting ReferenceGrant discovered and added to the
// resourceTree by the provider layer, otherwise the Gateway API translation layer's
// ReferenceGrant check (internal/gatewayapi/listener.go) always rejects the reference - even
// when a valid ReferenceGrant exists.
func TestProcessEnvoyProxyTelemetryReferenceGrant(t *testing.T) {
	const (
		epNS  = "envoy-gateway-system"
		svcNS = "backend-ns"
	)

	newEnvoyProxy := func(refNamespace *gwapiv1.Namespace) *egv1a1.EnvoyProxy {
		return &egv1a1.EnvoyProxy{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: epNS,
				Name:      "test",
			},
			Spec: egv1a1.EnvoyProxySpec{
				Telemetry: &egv1a1.ProxyTelemetry{
					AccessLog: &egv1a1.ProxyAccessLog{
						Settings: []egv1a1.ProxyAccessLogSetting{
							{
								Sinks: []egv1a1.ProxyAccessLogSink{
									{
										Type: egv1a1.ProxyAccessLogSinkTypeALS,
										ALS: &egv1a1.ALSEnvoyProxyAccessLog{
											BackendCluster: egv1a1.BackendCluster{
												BackendRefs: []egv1a1.BackendRef{
													{
														BackendObjectReference: gwapiv1.BackendObjectReference{
															Kind:      gatewayapi.KindPtr(resource.KindService),
															Name:      "als-backend",
															Namespace: refNamespace,
														},
													},
												},
											},
											Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
										},
									},
								},
							},
						},
					},
				},
			},
		}
	}

	referenceGrant := &gwapiv1b1.ReferenceGrant{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: svcNS,
			Name:      "allow-envoyproxy",
		},
		Spec: gwapiv1b1.ReferenceGrantSpec{
			From: []gwapiv1b1.ReferenceGrantFrom{
				{
					Group:     gwapiv1b1.Group(egv1a1.GroupVersion.Group),
					Kind:      gwapiv1b1.Kind(egv1a1.KindEnvoyProxy),
					Namespace: gwapiv1b1.Namespace(epNS),
				},
			},
			To: []gwapiv1b1.ReferenceGrantTo{
				{
					Kind: gwapiv1b1.Kind(resource.KindService),
				},
			},
		},
	}

	testCases := []struct {
		name                 string
		ep                   *egv1a1.EnvoyProxy
		referenceGrant       *gwapiv1b1.ReferenceGrant
		permissive           bool
		expectReferenceGrant bool
	}{
		{
			name:                 "cross-namespace backendRef with permitting ReferenceGrant",
			ep:                   newEnvoyProxy(gatewayapi.NamespacePtr(svcNS)),
			referenceGrant:       referenceGrant,
			expectReferenceGrant: true,
		},
		{
			name:                 "cross-namespace backendRef without a ReferenceGrant",
			ep:                   newEnvoyProxy(gatewayapi.NamespacePtr(svcNS)),
			expectReferenceGrant: false,
		},
		{
			name:                 "same-namespace backendRef needs no ReferenceGrant",
			ep:                   newEnvoyProxy(gatewayapi.NamespacePtr(epNS)),
			expectReferenceGrant: false,
		},
		{
			// GHSA-w8pq-w3vf-3w7r follow-up: when PermissiveTelemetryReferenceGrant is enabled, the
			// translation layer authorizes the cross-namespace reference regardless of a matching
			// ReferenceGrant, so the provider layer skips the ReferenceGrant lookup entirely and just
			// registers the backendRef directly, same as before ReferenceGrants were enforced here.
			name:                 "cross-namespace backendRef without a ReferenceGrant, permissive flag enabled",
			ep:                   newEnvoyProxy(gatewayapi.NamespacePtr(svcNS)),
			permissive:           true,
			expectReferenceGrant: false,
		},
	}

	for i := range testCases {
		tc := testCases[i]
		t.Run(tc.name, func(t *testing.T) {
			builder := fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithIndex(&gwapiv1b1.ReferenceGrant{}, refGrantFromNamespaceToKindIndex, getReferenceGrantIndexerFunc)
			if tc.referenceGrant != nil {
				builder = builder.WithObjects(tc.referenceGrant)
			}

			r := &gatewayAPIReconciler{
				log:    logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				client: builder.Build(),
			}
			flags := &egv1a1.RuntimeFlags{
				Disabled: []egv1a1.RuntimeFlag{egv1a1.PermissiveTelemetryReferenceGrant},
			}
			if tc.permissive {
				flags = &egv1a1.RuntimeFlags{
					Enabled: []egv1a1.RuntimeFlag{egv1a1.PermissiveTelemetryReferenceGrant},
				}
			}
			r.envoyGateway = &egv1a1.EnvoyGateway{
				EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RuntimeFlags: flags},
			}

			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()
			require.NoError(t, r.processEnvoyProxy(context.Background(), tc.ep, nil, resourceMap, resourceTree))

			if tc.expectReferenceGrant {
				require.Contains(t, resourceTree.ReferenceGrants, tc.referenceGrant)
			} else {
				require.Empty(t, resourceTree.ReferenceGrants)
			}

			// The backend should be tracked for fetching regardless of the ReferenceGrant outcome -
			// the translation layer, not resource collection, is responsible for the final authorization decision.
			require.Len(t, resourceMap.allAssociatedBackendRefs, 1)
		})
	}
}

// TestProcessEnvoyProxyTelemetryReferenceGrantMerged verifies that when a Gateway-level EnvoyProxy
// is merged over the GatewayClass-level EnvoyProxy, the ReferenceGrant for inherited Telemetry
// backendRefs is discovered using the merged proxy's namespace - the same identity the translation
// layer authorizes against - so a valid grant from the Gateway's namespace isn't missed.
func TestProcessEnvoyProxyTelemetryReferenceGrantMerged(t *testing.T) {
	const (
		adminNS  = "admin"
		tenantNS = "tenant"
		svcNS    = "monitoring"
	)

	classProxy := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{Namespace: adminNS, Name: "class"},
		Spec: egv1a1.EnvoyProxySpec{
			Telemetry: &egv1a1.ProxyTelemetry{
				Tracing: &egv1a1.ProxyTracing{
					Provider: egv1a1.TracingProvider{
						Type: egv1a1.TracingProviderTypeOpenTelemetry,
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{{
								BackendObjectReference: gwapiv1.BackendObjectReference{
									Kind:      gatewayapi.KindPtr(resource.KindService),
									Name:      "otel",
									Namespace: gatewayapi.NamespacePtr(svcNS),
									Port:      new(gwapiv1.PortNumber(4317)),
								},
							}},
						},
					},
				},
			},
		},
	}
	gatewayProxy := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{Namespace: tenantNS, Name: "gateway"},
		Spec: egv1a1.EnvoyProxySpec{
			MergeType:   new(egv1a1.JSONMerge),
			Concurrency: new(int32(2)),
		},
	}
	newGrant := func(fromNS string) *gwapiv1b1.ReferenceGrant {
		return &gwapiv1b1.ReferenceGrant{
			ObjectMeta: metav1.ObjectMeta{Namespace: svcNS, Name: "allow-" + fromNS},
			Spec: gwapiv1b1.ReferenceGrantSpec{
				From: []gwapiv1b1.ReferenceGrantFrom{{
					Group:     gwapiv1b1.Group(egv1a1.GroupVersion.Group),
					Kind:      gwapiv1b1.Kind(egv1a1.KindEnvoyProxy),
					Namespace: gwapiv1b1.Namespace(fromNS),
				}},
				To: []gwapiv1b1.ReferenceGrantTo{{Kind: gwapiv1b1.Kind(resource.KindService)}},
			},
		}
	}
	adminGrant, tenantGrant := newGrant(adminNS), newGrant(tenantNS)

	r := &gatewayAPIReconciler{
		log: logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client: fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithIndex(&gwapiv1b1.ReferenceGrant{}, refGrantFromNamespaceToKindIndex, getReferenceGrantIndexerFunc).
			WithObjects(adminGrant, tenantGrant).
			Build(),
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RuntimeFlags: &egv1a1.RuntimeFlags{
				Disabled: []egv1a1.RuntimeFlag{egv1a1.PermissiveTelemetryReferenceGrant},
			}},
		},
	}

	resourceTree := resource.NewResources()
	resourceMap := newResourceMapping()
	require.NoError(t, r.processEnvoyProxy(context.Background(), classProxy, nil, resourceMap, resourceTree))
	require.NoError(t, r.processEnvoyProxy(context.Background(), gatewayProxy, classProxy, resourceMap, resourceTree))

	require.ElementsMatch(t, []*gwapiv1b1.ReferenceGrant{adminGrant, tenantGrant}, resourceTree.ReferenceGrants)
}

func TestProcessEnvoyProxyDefaultSpec(t *testing.T) {
	defaultSpec := &egv1a1.EnvoyProxySpec{
		Telemetry: &egv1a1.ProxyTelemetry{
			AccessLog: &egv1a1.ProxyAccessLog{
				Settings: []egv1a1.ProxyAccessLogSetting{{
					Sinks: []egv1a1.ProxyAccessLogSink{{
						Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
						OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{{
									BackendObjectReference: gwapiv1.BackendObjectReference{
										Name:      "backend",
										Namespace: gatewayapi.NamespacePtr("default"),
										Port:      new(gwapiv1.PortNumber(4317)),
									},
								}},
							},
						},
					}},
				}},
			},
		},
	}

	testCases := []struct {
		name            string
		defaultSpec     *egv1a1.EnvoyProxySpec
		classProxy      *egv1a1.EnvoyProxy
		wantBackendRefs []string
	}{
		{
			name:            "default spec without a GatewayClass EnvoyProxy",
			defaultSpec:     defaultSpec,
			wantBackendRefs: []string{"default/backend"},
		},
		{
			// processEnvoyProxy resolves the merged config of the GatewayClass EnvoyProxy.
			name:        "default spec with a GatewayClass EnvoyProxy",
			defaultSpec: defaultSpec,
			classProxy:  &egv1a1.EnvoyProxy{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "class"}},
		},
		{
			name: "no default spec",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := &gatewayAPIReconciler{
				log:          logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				client:       fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).Build(),
				envoyGateway: &egv1a1.EnvoyGateway{},
			}

			resourceTree := resource.NewResources()
			resourceTree.EnvoyProxyDefaultSpec = tc.defaultSpec
			resourceTree.EnvoyProxyForGatewayClass = tc.classProxy
			resourceMap := newResourceMapping()
			require.NoError(t, r.processEnvoyProxyDefaultSpec(context.Background(), resourceMap, resourceTree))

			got := make([]string, 0, len(resourceMap.allAssociatedBackendRefs))
			for _, ref := range resourceMap.allAssociatedBackendRefs {
				got = append(got, fmt.Sprintf("%s/%s", gatewayapi.NamespaceDerefOr(ref.Namespace, ""), ref.Name))
			}
			require.ElementsMatch(t, tc.wantBackendRefs, got)
		})
	}
}

func TestProcessEnvoyExtensionPolicyObjectRefs(t *testing.T) {
	testCases := []struct {
		name                 string
		envoyExtensionPolicy *egv1a1.EnvoyExtensionPolicy
		backend              *egv1a1.Backend
		configMap            *corev1.ConfigMap
		secret               *corev1.Secret
		clusterTrustBundle   *certificatesv1.ClusterTrustBundle
		referenceGrant       *gwapiv1b1.ReferenceGrant
		shouldBeAdded        bool
	}{
		{
			name: "valid wasm configmap ca cert ref",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/test.wasm",
									TLS: &egv1a1.WasmCodeSourceTLSConfig{
										CACertificateRef: gwapiv1.SecretObjectReference{
											Kind: new(gwapiv1.Kind(resource.KindConfigMap)),
											Name: "ca-cert",
										},
									},
								},
							},
						},
					},
				},
			},
			configMap: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "ca-cert",
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid wasm secret ca cert ref",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/test.wasm",
									TLS: &egv1a1.WasmCodeSourceTLSConfig{
										CACertificateRef: gwapiv1.SecretObjectReference{
											Kind: new(gwapiv1.Kind(resource.KindSecret)),
											Name: "ca-cert",
										},
									},
								},
							},
						},
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "ca-cert",
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid envoy extension policy with proper ref grant to backend",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Namespace: gatewayapi.NamespacePtr("ns-2"),
											Name:      "test-backend",
											Kind:      gatewayapi.KindPtr(resource.KindBackend),
											Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-1"),
							Kind:      gwapiv1.Kind(resource.KindEnvoyExtensionPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid envoy extension policy with wrong from kind in ref grant to backend",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Namespace: gatewayapi.NamespacePtr("ns-2"),
											Name:      "test-backend",
											Kind:      gatewayapi.KindPtr(resource.KindBackend),
											Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-1"),
							Kind:      gwapiv1.Kind(resource.KindHTTPRoute),
							Group:     gwapiv1.Group(gwapiv1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: false,
		},
		{
			name: "valid wasm http with ClusterTrustBundle ca cert ref",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/test.wasm",
									TLS: &egv1a1.WasmCodeSourceTLSConfig{
										CACertificateRef: gwapiv1.SecretObjectReference{
											Kind: new(gwapiv1.Kind(resource.KindClusterTrustBundle)),
											Name: "ca-ctb",
										},
									},
								},
							},
						},
					},
				},
			},
			clusterTrustBundle: &certificatesv1.ClusterTrustBundle{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ca-ctb",
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid wasm image with ClusterTrustBundle ca cert ref",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.ImageWasmCodeSourceType,
								Image: &egv1a1.ImageWasmCodeSource{
									URL: "oci://example.com/test.wasm:v1.0.0",
									TLS: &egv1a1.WasmCodeSourceTLSConfig{
										CACertificateRef: gwapiv1.SecretObjectReference{
											Kind: new(gwapiv1.Kind(resource.KindClusterTrustBundle)),
											Name: "ca-ctb-image",
										},
									},
								},
							},
						},
					},
				},
			},
			clusterTrustBundle: &certificatesv1.ClusterTrustBundle{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ca-ctb-image",
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid wasm image with Secret ca cert ref (default kind)",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.ImageWasmCodeSourceType,
								Image: &egv1a1.ImageWasmCodeSource{
									URL: "oci://example.com/test.wasm:v1.0.0",
									TLS: &egv1a1.WasmCodeSourceTLSConfig{
										CACertificateRef: gwapiv1.SecretObjectReference{
											// Kind is nil, should default to Secret
											Name: "ca-secret-default",
										},
									},
								},
							},
						},
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "ca-secret-default",
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "wasm with multiple sources (HTTP with ConfigMap, Image with ClusterTrustBundle)",
			envoyExtensionPolicy: &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/test1.wasm",
									TLS: &egv1a1.WasmCodeSourceTLSConfig{
										CACertificateRef: gwapiv1.SecretObjectReference{
											Kind: new(gwapiv1.Kind(resource.KindConfigMap)),
											Name: "ca-cm-multi",
										},
									},
								},
							},
						},
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.ImageWasmCodeSourceType,
								Image: &egv1a1.ImageWasmCodeSource{
									URL: "oci://example.com/test2.wasm:v1.0.0",
									TLS: &egv1a1.WasmCodeSourceTLSConfig{
										CACertificateRef: gwapiv1.SecretObjectReference{
											Kind: new(gwapiv1.Kind(resource.KindClusterTrustBundle)),
											Name: "ca-ctb-multi",
										},
									},
								},
							},
						},
					},
				},
			},
			configMap: &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "ca-cm-multi",
				},
			},
			clusterTrustBundle: &certificatesv1.ClusterTrustBundle{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ca-ctb-multi",
				},
			},
			shouldBeAdded: true,
		},
	}

	for i := range testCases {
		tc := testCases[i]
		// Run the test cases.
		t.Run(tc.name, func(t *testing.T) {
			// Add objects referenced by test cases.
			var objs []client.Object
			if tc.envoyExtensionPolicy != nil {
				objs = append(objs, tc.envoyExtensionPolicy)
			}
			if tc.backend != nil {
				objs = append(objs, tc.backend)
			}
			if tc.configMap != nil {
				objs = append(objs, tc.configMap)
			}
			if tc.secret != nil {
				objs = append(objs, tc.secret)
			}
			if tc.referenceGrant != nil {
				objs = append(objs, tc.referenceGrant)
			}
			if tc.clusterTrustBundle != nil {
				objs = append(objs, tc.clusterTrustBundle)
			}
			r := setupReferenceGrantReconciler(objs)

			ctx := context.Background()
			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()

			// need to add the policy to resourceTree for processEnvoyExtensionPolicyObjectRefs to find it
			if tc.envoyExtensionPolicy != nil {
				resourceTree.EnvoyExtensionPolicies = append(resourceTree.EnvoyExtensionPolicies, tc.envoyExtensionPolicy)
			}

			err := r.processEnvoyExtensionPolicyObjectRefs(ctx, resourceTree, resourceMap)
			require.NoError(t, err)

			if tc.shouldBeAdded {
				if tc.referenceGrant != nil {
					require.Contains(t, resourceTree.ReferenceGrants, tc.referenceGrant)
				}
				if tc.configMap != nil {
					require.Contains(t, resourceTree.ConfigMaps, tc.configMap)
				}
				if tc.secret != nil {
					require.Contains(t, resourceTree.Secrets, tc.secret)
				}
				if tc.clusterTrustBundle != nil {
					require.Contains(t, resourceTree.ClusterTrustBundles, tc.clusterTrustBundle)
				}
			} else if tc.referenceGrant != nil {
				require.NotContains(t, resourceTree.ReferenceGrants, tc.referenceGrant)
			}
		})
	}
}

func TestProcessSecurityPolicyObjectRefs(t *testing.T) {
	testCases := []struct {
		name           string
		securityPolicy *egv1a1.SecurityPolicy
		backend        *egv1a1.Backend
		referenceGrant *gwapiv1b1.ReferenceGrant
		shouldBeAdded  bool
	}{
		{
			name: "valid security policy with remote jwks proper ref grant to backend",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								RemoteJWKS: &egv1a1.RemoteJWKS{
									BackendCluster: egv1a1.BackendCluster{
										BackendRefs: []egv1a1.BackendRef{
											{
												BackendObjectReference: gwapiv1.BackendObjectReference{
													Namespace: gatewayapi.NamespacePtr("ns-2"),
													Name:      "test-backend",
													Kind:      gatewayapi.KindPtr(resource.KindBackend),
													Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-1"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid security policy with remote jwks wrong namespace ref grant to backend",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								RemoteJWKS: &egv1a1.RemoteJWKS{
									BackendCluster: egv1a1.BackendCluster{
										BackendRefs: []egv1a1.BackendRef{
											{
												BackendObjectReference: gwapiv1.BackendObjectReference{
													Namespace: gatewayapi.NamespacePtr("ns-2"),
													Name:      "test-backend",
													Kind:      gatewayapi.KindPtr(resource.KindBackend),
													Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-invalid"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: false,
		},
		{
			name: "valid security policy with extAuth grpc proper ref grant to backend",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Namespace: gatewayapi.NamespacePtr("ns-2"),
											Name:      "test-backend",
											Kind:      gatewayapi.KindPtr(resource.KindBackend),
											Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-1"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid security policy with extAuth grpc proper ref grant to backend (deprecated field)",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRef: &gwapiv1.BackendObjectReference{
									Namespace: gatewayapi.NamespacePtr("ns-2"),
									Name:      "test-backend",
									Kind:      gatewayapi.KindPtr(resource.KindBackend),
									Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-1"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid security policy with extAuth grpc wrong namespace ref grant to backend",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Namespace: gatewayapi.NamespacePtr("ns-2"),
											Name:      "test-backend",
											Kind:      gatewayapi.KindPtr(resource.KindBackend),
											Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-invalid"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: false,
		},
		{
			name: "valid security policy with extAuth http proper ref grant to backend",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Namespace: gatewayapi.NamespacePtr("ns-2"),
											Name:      "test-backend",
											Kind:      gatewayapi.KindPtr(resource.KindBackend),
											Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-1"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid security policy with extAuth http proper ref grant to backend (deprecated field)",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRef: &gwapiv1.BackendObjectReference{
									Namespace: gatewayapi.NamespacePtr("ns-2"),
									Name:      "test-backend",
									Kind:      gatewayapi.KindPtr(resource.KindBackend),
									Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-1"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: true,
		},
		{
			name: "valid security policy with extAuth http wrong namespace ref grant to backend",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-1",
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Namespace: gatewayapi.NamespacePtr("ns-2"),
											Name:      "test-backend",
											Kind:      gatewayapi.KindPtr(resource.KindBackend),
											Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
										},
									},
								},
							},
						},
					},
				},
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-backend",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "ns-2",
					Name:      "test-grant",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Namespace: gwapiv1.Namespace("ns-invalid"),
							Kind:      gwapiv1.Kind(resource.KindSecurityPolicy),
							Group:     gwapiv1.Group(egv1a1.GroupName),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Name:  gatewayapi.ObjectNamePtr("test-backend"),
							Kind:  gwapiv1.Kind(resource.KindBackend),
							Group: gwapiv1.Group(egv1a1.GroupName),
						},
					},
				},
			},
			shouldBeAdded: false,
		},
	}

	for i := range testCases {
		tc := testCases[i]
		// Run the test cases.
		t.Run(tc.name, func(t *testing.T) {
			// Add objects referenced by test cases.
			objs := []client.Object{tc.securityPolicy, tc.backend, tc.referenceGrant}
			r := setupReferenceGrantReconciler(objs)

			ctx := context.Background()
			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()

			err := r.processSecurityPolicies(ctx, resourceTree, resourceMap)
			require.NoError(t, err)
			if tc.shouldBeAdded {
				require.Contains(t, resourceTree.ReferenceGrants, tc.referenceGrant)
			} else {
				require.NotContains(t, resourceTree.ReferenceGrants, tc.referenceGrant)
			}
		})
	}
}

func TestProcessSecurityPolicyObjectKeyRefs(t *testing.T) {
	ns := "default"
	secret := test.GetSecret(types.NamespacedName{Namespace: ns, Name: "fake-secret"})
	cm := test.GetConfigMap(types.NamespacedName{Namespace: ns, Name: "fake-cm"}, nil, nil)

	testCases := []struct {
		name                   string
		securityPolicy         *egv1a1.SecurityPolicy
		secretShouldBeAdded    bool
		configmapShouldBeAdded bool
	}{
		{
			name: "ContextExtension value with ConfigMap",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						ContextExtensions: []*egv1a1.ContextExtension{
							{
								Name: "foo",
								Type: egv1a1.ContextExtensionValueTypeValueRef,
								ValueRef: &egv1a1.LocalObjectKeyReference{
									LocalObjectReference: gwapiv1.LocalObjectReference{
										Kind: resource.KindConfigMap,
										Name: "fake-cm",
									},
									Key: "foo",
								},
							},
						},
					},
				},
			},
			configmapShouldBeAdded: true,
		},
		{
			name: "ContextExtension value with Secret",
			securityPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "test-policy",
				},
				Spec: egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						ContextExtensions: []*egv1a1.ContextExtension{
							{
								Name: "foo",
								Type: egv1a1.ContextExtensionValueTypeValueRef,
								ValueRef: &egv1a1.LocalObjectKeyReference{
									LocalObjectReference: gwapiv1.LocalObjectReference{
										Kind: resource.KindSecret,
										Name: "fake-secret",
									},
									Key: "foo",
								},
							},
						},
					},
				},
			},
			secretShouldBeAdded: true,
		},
	}

	for i := range testCases {
		tc := testCases[i]
		// Run the test cases.
		t.Run(tc.name, func(t *testing.T) {
			// Add objects referenced by test cases.
			objs := []client.Object{tc.securityPolicy, secret, cm}
			logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

			r := newGatewayAPIReconciler(logger)
			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(objs...).
				Build()

			resourceTree := resource.NewResources()
			resourceTree.SecurityPolicies = append(resourceTree.SecurityPolicies, tc.securityPolicy)
			resourceMap := newResourceMapping()

			require.NoError(t, r.processSecurityPolicyObjectRefs(t.Context(), resourceTree, resourceMap))

			if tc.secretShouldBeAdded {
				require.Contains(t, resourceTree.Secrets, secret)
			} else {
				require.NotContains(t, resourceTree.Secrets, secret)
			}

			if tc.configmapShouldBeAdded {
				require.Contains(t, resourceTree.ConfigMaps, cm)
			} else {
				require.NotContains(t, resourceTree.ConfigMaps, cm)
			}
		})
	}
}

func TestProcessServiceClusterForGatewayClass(t *testing.T) {
	gcName := "merged-gc"
	nsName := "envoy-gateway-system"
	testCases := []struct {
		name            string
		gatewayClass    *gwapiv1.GatewayClass
		envoyProxy      *egv1a1.EnvoyProxy
		expectedSvcName string
		serviceCluster  []client.Object
	}{
		{
			name: "when merged gateways and no hardcoded svc name is used",
			gatewayClass: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: gcName,
				},
			},
			envoyProxy:      nil,
			expectedSvcName: proxy.ExpectedResourceHashedName(gcName),
			serviceCluster: []client.Object{
				&corev1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Name:      proxy.ExpectedResourceHashedName(gcName),
						Namespace: nsName,
					},
				},
			},
		},
		{
			name: "when merged gateways and a hardcoded svc name is used",
			gatewayClass: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: gcName,
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name: gcName,
				},
				Spec: egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Name: new("merged-gc-svc"),
							},
						},
					},
				},
			},
			expectedSvcName: "merged-gc-svc",
			serviceCluster: []client.Object{
				&corev1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "merged-gc-svc",
						Namespace: nsName,
					},
				},
			},
		},
		{
			name: "non-existent proxy service",
			gatewayClass: &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{
					Name: gcName,
				},
			},
			envoyProxy:      nil,
			expectedSvcName: proxy.ExpectedResourceHashedName(gcName),
			serviceCluster:  nil,
		},
	}

	for i := range testCases {
		tc := testCases[i]
		// Run the test cases.
		t.Run(tc.name, func(t *testing.T) {
			logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)
			resourceMap := newResourceMapping()

			r := newGatewayAPIReconciler(logger)
			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(tc.serviceCluster...).
				Build()
			r.namespace = "envoy-gateway-system"

			r.processServiceClusterForGatewayClass(context.Background(), tc.envoyProxy, tc.gatewayClass, resourceMap)

			expectedRef := gwapiv1.BackendObjectReference{
				Kind:      new(gwapiv1.Kind(resource.KindService)),
				Namespace: gatewayapi.NamespacePtr(r.namespace),
				Name:      gwapiv1.ObjectName(tc.expectedSvcName),
			}
			key := backendRefKey(&expectedRef)
			if tc.serviceCluster != nil {
				require.Contains(t, resourceMap.allAssociatedBackendRefs, key)
				require.Equal(t, expectedRef, resourceMap.allAssociatedBackendRefs[key])
			} else {
				require.NotContains(t, resourceMap.allAssociatedBackendRefs, key)
			}
		})
	}
}

func TestProcessServiceClusterForGateway(t *testing.T) {
	testCases := []struct {
		name                   string
		gateway                *gwapiv1.Gateway
		envoyProxy             *egv1a1.EnvoyProxy
		gatewayClassEnvoyProxy *egv1a1.EnvoyProxy
		gatewayNamespacedMode  bool
		expectedSvcName        string
		expectedSvcNamespace   string
		serviceCluster         []client.Object
	}{
		{
			name: "no gateway namespaced mode with no hardcoded service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "my-gateway",
					Namespace: "app-namespace",
				},
			},
			envoyProxy:            nil,
			gatewayNamespacedMode: false,
			expectedSvcName:       "",
			expectedSvcNamespace:  "",
		},
		{
			name: "no gateway namespaced mode with hardcoded service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "my-gateway",
					Namespace: "app-namespace",
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name: "my-gateway",
				},
				Spec: egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Name: new("my-gateway-svc"),
							},
						},
					},
				},
			},
			gatewayNamespacedMode: false,
			expectedSvcName:       "my-gateway-svc",
			expectedSvcNamespace:  "",
		},
		{
			name: "gateway namespaced mode with no hardcoded service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "my-gateway",
					Namespace: "app-namespace",
				},
			},
			envoyProxy:            nil,
			gatewayNamespacedMode: true,
			expectedSvcName:       "my-gateway",
			expectedSvcNamespace:  "app-namespace",
			serviceCluster: []client.Object{
				&corev1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "my-gateway",
						Namespace: "app-namespace",
					},
				},
			},
		},
		{
			name: "gateway namespaced mode with hardcoded service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "my-gateway",
					Namespace: "app-namespace",
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name: "my-gateway",
				},
				Spec: egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Name: new("my-gateway-svc"),
							},
						},
					},
				},
			},
			gatewayNamespacedMode: true,
			expectedSvcName:       "my-gateway-svc",
			expectedSvcNamespace:  "app-namespace",
			serviceCluster: []client.Object{
				&corev1.Service{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "my-gateway-svc",
						Namespace: "app-namespace",
					},
				},
			},
		},
		{
			name: "no gateway namespaced mode with no hardcoded service name attached gatewayclass",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "my-gateway",
					Namespace: "app-namespace",
				},
			},
			envoyProxy: nil,
			gatewayClassEnvoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name: "my-gateway",
				},
				Spec: egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Name: new("my-gateway-svc"),
							},
						},
					},
				},
			},
			gatewayNamespacedMode: false,
			expectedSvcName:       "my-gateway-svc",
			expectedSvcNamespace:  "",
		},
	}

	for i := range testCases {
		tc := testCases[i]
		// Run the test cases.
		t.Run(tc.name, func(t *testing.T) {
			logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)
			resourceMap := newResourceMapping()

			r := newGatewayAPIReconciler(logger)
			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(tc.serviceCluster...).
				Build()
			r.namespace = "envoy-gateway-system"
			r.gatewayNamespaceMode = tc.gatewayNamespacedMode

			if tc.expectedSvcNamespace == "" {
				tc.expectedSvcNamespace = r.namespace
			}

			if tc.expectedSvcName == "" {
				tc.expectedSvcName = proxy.ExpectedResourceHashedName(utils.NamespacedName(tc.gateway).String())
			}

			if tc.envoyProxy == nil && tc.gatewayClassEnvoyProxy != nil {
				tc.envoyProxy = tc.gatewayClassEnvoyProxy
			}

			r.processServiceClusterForGateway(context.Background(), tc.envoyProxy, tc.gateway, resourceMap)

			expectedRef := gwapiv1.BackendObjectReference{
				Kind:      new(gwapiv1.Kind(resource.KindService)),
				Namespace: gatewayapi.NamespacePtr(tc.expectedSvcNamespace),
				Name:      gwapiv1.ObjectName(tc.expectedSvcName),
			}
			key := backendRefKey(&expectedRef)
			if tc.serviceCluster != nil {
				require.Contains(t, resourceMap.allAssociatedBackendRefs, key)
				require.Equal(t, expectedRef, resourceMap.allAssociatedBackendRefs[key])
			} else {
				require.NotContains(t, resourceMap.allAssociatedBackendRefs, key)
			}
		})
	}
}

func newGatewayAPIReconciler(logger logging.Logger) *gatewayAPIReconciler {
	return &gatewayAPIReconciler{
		log:                  logger,
		classController:      "some-gateway-class",
		backendCRDExists:     true,
		clusterTrustBundleGV: certificatesv1.SchemeGroupVersion,
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				ExtensionAPIs: &egv1a1.ExtensionAPISettings{
					EnableBackend: true,
				},
			},
		},
	}
}

func TestProcessBackendRefDeduplicatesLogicalBackend(t *testing.T) {
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)
	r := newGatewayAPIReconciler(logger)
	resourceTree := resource.NewResources()
	resourceMap := newResourceMapping()

	backendRef := gwapiv1.BackendObjectReference{
		Namespace: gatewayapi.NamespacePtr("default"),
		Name:      "svc",
	}

	require.NoError(t, r.processBackendRef(t.Context(), resourceMap, resourceTree, resource.KindHTTPRoute, "default", "route-a", backendRef))
	require.NoError(t, r.processBackendRef(t.Context(), resourceMap, resourceTree, resource.KindHTTPRoute, "default", "route-b", backendRef))

	require.Len(t, resourceMap.allAssociatedBackendRefs, 1)
}

func TestProcessBackendRefs(t *testing.T) {
	ns := "default"
	ctb := test.GetClusterTrustBundle("fake-ctb")
	secret := test.GetSecret(types.NamespacedName{Namespace: ns, Name: "fake-secret"})
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns,
			Name:      "fake-cm",
		},
		Data: map[string]string{
			"ca.crt": "fake-ca-cert",
		},
	}

	testCases := []struct {
		name                   string
		backend                *egv1a1.Backend
		ctpShouldBeAdded       bool
		secretShouldBeAdded    bool
		configmapShouldBeAdded bool
	}{
		{
			name: "DynamicResolver with ClusterTrustBundle",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "test-backend",
				},
				Spec: egv1a1.BackendSpec{
					Type: new(egv1a1.BackendTypeDynamicResolver),
					TLS: &egv1a1.BackendTLSSettings{
						CACertificateRefs: []gwapiv1.LocalObjectReference{
							{
								Kind: gwapiv1.Kind("ClusterTrustBundle"),
								Name: gwapiv1.ObjectName("fake-ctb"),
							},
						},
					},
				},
			},
			ctpShouldBeAdded: true,
		},
		{
			name: "DynamicResolver with ConfigMap",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "test-backend",
				},
				Spec: egv1a1.BackendSpec{
					Type: new(egv1a1.BackendTypeDynamicResolver),
					TLS: &egv1a1.BackendTLSSettings{
						CACertificateRefs: []gwapiv1.LocalObjectReference{
							{
								Kind: gwapiv1.Kind("ConfigMap"),
								Name: gwapiv1.ObjectName("fake-cm"),
							},
						},
					},
				},
			},
			configmapShouldBeAdded: true,
		},
		{
			name: "DynamicResolver with Secret",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "test-backend",
				},
				Spec: egv1a1.BackendSpec{
					Type: new(egv1a1.BackendTypeDynamicResolver),
					TLS: &egv1a1.BackendTLSSettings{
						CACertificateRefs: []gwapiv1.LocalObjectReference{
							{
								Kind: gwapiv1.Kind("Secret"),
								Name: gwapiv1.ObjectName("fake-secret"),
							},
						},
					},
				},
			},
			secretShouldBeAdded: true,
		},
	}

	for i := range testCases {
		tc := testCases[i]
		// Run the test cases.
		t.Run(tc.name, func(t *testing.T) {
			// Add objects referenced by test cases.
			objs := []client.Object{tc.backend, ctb, secret, cm}
			logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

			r := newGatewayAPIReconciler(logger)
			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(objs...).
				Build()

			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()
			backend := tc.backend
			resourceMap.insertBackendRef(gwapiv1.BackendObjectReference{
				Kind:      gatewayapi.KindPtr(resource.KindBackend),
				Namespace: gatewayapi.NamespacePtr(backend.Namespace),
				Name:      gwapiv1.ObjectName(backend.Name),
			})

			require.NoError(t, r.processBackendRefs(t.Context(), resourceTree, resourceMap))
			if tc.ctpShouldBeAdded {
				require.Contains(t, resourceTree.ClusterTrustBundles, ctb)
			} else {
				require.NotContains(t, resourceTree.ClusterTrustBundles, ctb)
			}

			if tc.secretShouldBeAdded {
				require.Contains(t, resourceTree.Secrets, secret)
			} else {
				require.NotContains(t, resourceTree.Secrets, secret)
			}

			if tc.configmapShouldBeAdded {
				require.Contains(t, resourceTree.ConfigMaps, cm)
			} else {
				require.NotContains(t, resourceTree.ConfigMaps, cm)
			}
		})
	}
}

func TestProcessListenerSets(t *testing.T) {
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)
	scheme := envoygateway.GetScheme()

	testCases := []struct {
		name             string
		xls              *gwapiv1.ListenerSet
		secret           *corev1.Secret
		referenceGrant   *gwapiv1b1.ReferenceGrant
		gatewayNamespace string
		expectXLSCount   int
		expectSecretRef  bool
		expectRefGrant   bool
	}{
		{
			name: "matching gateway with TLS secret and XLS in same namespace",
			xls: &gwapiv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-xls",
					Namespace: "default",
				},
				Spec: gwapiv1.ListenerSetSpec{
					ParentRef: gwapiv1.ParentGatewayReference{
						Name:      gwapiv1.ObjectName("test-gateway"),
						Namespace: new(gwapiv1.Namespace("default")),
					},
					Listeners: []gwapiv1.ListenerEntry{
						{
							Name:     gwapiv1.SectionName("http"),
							Protocol: gwapiv1.ProtocolType("HTTPS"),
							Port:     gwapiv1.PortNumber(8080),
							TLS: &gwapiv1.ListenerTLSConfig{
								Mode: new(gwapiv1.TLSModeTerminate),
								CertificateRefs: []gwapiv1.SecretObjectReference{{
									Name: gwapiv1.ObjectName("listener-cert"),
								}},
							},
						},
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "listener-cert",
					Namespace: "default",
				},
			},
			gatewayNamespace: "default",
			expectXLSCount:   1,
			expectSecretRef:  true,
		},

		{
			name: "matching gateway with TLS secret and XLS in different namespace",
			xls: &gwapiv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-xls",
					Namespace: "xls",
				},
				Spec: gwapiv1.ListenerSetSpec{
					ParentRef: gwapiv1.ParentGatewayReference{
						Name:      gwapiv1.ObjectName("test-gateway"),
						Namespace: new(gwapiv1.Namespace("gateway")),
					},
					Listeners: []gwapiv1.ListenerEntry{
						{
							Name:     gwapiv1.SectionName("http"),
							Protocol: gwapiv1.ProtocolType("HTTPS"),
							Port:     gwapiv1.PortNumber(8080),
							TLS: &gwapiv1.ListenerTLSConfig{
								Mode: new(gwapiv1.TLSModeTerminate),
								CertificateRefs: []gwapiv1.SecretObjectReference{{
									Name:      gwapiv1.ObjectName("listener-cert"),
									Namespace: new(gwapiv1.Namespace("xls")),
								}},
							},
						},
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "listener-cert",
					Namespace: "xls",
				},
			},
			gatewayNamespace: "gateway",
			expectXLSCount:   1,
			expectSecretRef:  true,
		},

		{
			name: "matching gateway with TLS secret and XLS all in different namespaces with valid ReferenceGrant",
			xls: &gwapiv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-xls",
					Namespace: "xls",
				},
				Spec: gwapiv1.ListenerSetSpec{
					ParentRef: gwapiv1.ParentGatewayReference{
						Name:      gwapiv1.ObjectName("test-gateway"),
						Namespace: new(gwapiv1.Namespace("gateway")),
					},
					Listeners: []gwapiv1.ListenerEntry{
						{
							Name:     gwapiv1.SectionName("https"),
							Protocol: gwapiv1.ProtocolType("HTTPS"),
							Port:     gwapiv1.PortNumber(8443),
							TLS: &gwapiv1.ListenerTLSConfig{
								Mode: new(gwapiv1.TLSModeTerminate),
								CertificateRefs: []gwapiv1.SecretObjectReference{{
									Name:      gwapiv1.ObjectName("listener-cert"),
									Namespace: new(gwapiv1.Namespace("secret")),
								}},
							},
						},
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "listener-cert",
					Namespace: "secret",
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway-to-secret",
					Namespace: "secret",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Group:     gwapiv1.Group(gwapiv1.GroupName),
							Kind:      gwapiv1.Kind(resource.KindListenerSet),
							Namespace: gwapiv1.Namespace("xls"),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Group: gwapiv1.Group(""),
							Kind:  gwapiv1.Kind(resource.KindSecret),
						},
					},
				},
			},
			gatewayNamespace: "gateway",
			expectXLSCount:   1,
			expectSecretRef:  true,
		},

		{
			name: "matching gateway with extension secret ref in different namespace with valid ReferenceGrant",
			xls: &gwapiv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-xls",
					Namespace: "xls",
				},
				Spec: gwapiv1.ListenerSetSpec{
					ParentRef: gwapiv1.ParentGatewayReference{
						Name:      gwapiv1.ObjectName("test-gateway"),
						Namespace: new(gwapiv1.Namespace("gateway")),
					},
					Listeners: []gwapiv1.ListenerEntry{
						{
							Name:     gwapiv1.SectionName("https"),
							Protocol: gwapiv1.ProtocolType("HTTPS"),
							Port:     gwapiv1.PortNumber(8443),
							TLS: &gwapiv1.ListenerTLSConfig{
								Mode: new(gwapiv1.TLSModeTerminate),
								CertificateRefs: []gwapiv1.SecretObjectReference{{
									Group:     gatewayapi.GroupPtr("example.io"),
									Kind:      gatewayapi.KindPtr("ExampleCertificate"),
									Name:      gwapiv1.ObjectName("listener-cert"),
									Namespace: new(gwapiv1.Namespace("secret")),
								}},
							},
						},
					},
				},
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "listenerset-to-cert",
					Namespace: "secret",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Group:     gwapiv1.Group(gwapiv1.GroupName),
							Kind:      gwapiv1.Kind(resource.KindListenerSet),
							Namespace: gwapiv1.Namespace("xls"),
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Group: gwapiv1.Group("example.io"),
							Kind:  gwapiv1.Kind("ExampleCertificate"),
						},
					},
				},
			},
			gatewayNamespace: "gateway",
			expectXLSCount:   1,
			expectRefGrant:   true,
		},

		{
			name: "matching gateway with TLS secret and XLS all in different namespaces",
			xls: &gwapiv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-xls",
					Namespace: "xls",
				},
				Spec: gwapiv1.ListenerSetSpec{
					ParentRef: gwapiv1.ParentGatewayReference{
						Name:      gwapiv1.ObjectName("test-gateway"),
						Namespace: new(gwapiv1.Namespace("gateway")),
					},
					Listeners: []gwapiv1.ListenerEntry{
						{
							Name:     gwapiv1.SectionName("https"),
							Protocol: gwapiv1.ProtocolType("HTTPS"),
							Port:     gwapiv1.PortNumber(8443),
							TLS: &gwapiv1.ListenerTLSConfig{
								Mode: new(gwapiv1.TLSModeTerminate),
								CertificateRefs: []gwapiv1.SecretObjectReference{{
									Name:      gwapiv1.ObjectName("listener-cert"),
									Namespace: new(gwapiv1.Namespace("secret")),
								}},
							},
						},
					},
				},
			},
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "listener-cert",
					Namespace: "secret",
				},
			},
			gatewayNamespace: "gateway",
			expectXLSCount:   1,
			expectSecretRef:  false,
		},

		{
			name: "non-matching gateway",
			xls: &gwapiv1.ListenerSet{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-xls",
					Namespace: "default",
				},
				Spec: gwapiv1.ListenerSetSpec{
					ParentRef: gwapiv1.ParentGatewayReference{
						Name:      gwapiv1.ObjectName("other-gateway"),
						Namespace: new(gwapiv1.Namespace("default")),
					},
					Listeners: []gwapiv1.ListenerEntry{
						{
							Name:     gwapiv1.SectionName("http"),
							Protocol: gwapiv1.ProtocolType("HTTPS"),
							Port:     gwapiv1.PortNumber(8080),
							TLS: &gwapiv1.ListenerTLSConfig{
								Mode: new(gwapiv1.TLSModeTerminate),
								CertificateRefs: []gwapiv1.SecretObjectReference{{
									Name: gwapiv1.ObjectName("listener-cert"),
								}},
							},
						},
					},
				},
			},
			gatewayNamespace: "default",
			expectXLSCount:   0,
			expectSecretRef:  false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var objs []client.Object
			objs = append(objs, tc.xls)
			if tc.secret != nil {
				objs = append(objs, tc.secret)
			}
			if tc.referenceGrant != nil {
				objs = append(objs, tc.referenceGrant)
			}
			fakeClient := fakeclient.NewClientBuilder().
				WithScheme(scheme).
				WithObjects(objs...).
				WithIndex(&gwapiv1.ListenerSet{}, gatewayListenerSetIndex, gatewayListenerSetIndexFunc).
				WithIndex(&gwapiv1b1.ReferenceGrant{}, refGrantFromNamespaceToKindIndex, getReferenceGrantIndexerFunc).
				Build()

			r := &gatewayAPIReconciler{
				client:        fakeClient,
				log:           logger,
				extSecretGVKs: []schema.GroupVersionKind{{Group: "example.io", Version: "v1alpha1", Kind: "ExampleCertificate"}},
			}

			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()
			gatewayNamespaceName := tc.gatewayNamespace + "/test-gateway"
			err := r.processListenerSets(
				context.Background(),
				gatewayNamespaceName,
				resourceMap,
				resourceTree)
			require.NoError(t, err)

			require.Len(t, resourceTree.ListenerSets, tc.expectXLSCount)
			if tc.expectSecretRef {
				require.Contains(t, resourceTree.Secrets, tc.secret)
			}
			if tc.expectRefGrant {
				require.Len(t, resourceTree.ReferenceGrants, 1)
				require.Equal(t, tc.referenceGrant.Name, resourceTree.ReferenceGrants[0].Name)
			}
		})
	}
}

func setupReferenceGrantReconciler(objs []client.Object) *gatewayAPIReconciler {
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := &gatewayAPIReconciler{
		log:                  logger,
		classController:      "some-gateway-class",
		clusterTrustBundleGV: certificatesv1.SchemeGroupVersion,
	}

	r.client = fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(objs...).
		WithIndex(&gwapiv1b1.ReferenceGrant{}, refGrantFromNamespaceToKindIndex, getReferenceGrantIndexerFunc).
		Build()
	return r
}

func TestProcessExtensionSecretRef(t *testing.T) {
	certGVK := schema.GroupVersionKind{Group: "example.io", Version: "v1alpha1", Kind: "ExampleCertificate"}
	certRef := func(namespace string) gwapiv1.SecretObjectReference {
		ref := gwapiv1.SecretObjectReference{
			Group: gatewayapi.GroupPtr(certGVK.Group),
			Kind:  gatewayapi.KindPtr(certGVK.Kind),
			Name:  "app-cert",
		}
		if namespace != "" {
			ref.Namespace = gatewayapi.NamespacePtr(namespace)
		}
		return ref
	}
	refGrant := func(fromKind string) *gwapiv1b1.ReferenceGrant {
		return &gwapiv1b1.ReferenceGrant{
			ObjectMeta: metav1.ObjectMeta{Namespace: "certs", Name: "allow-certs"},
			Spec: gwapiv1b1.ReferenceGrantSpec{
				From: []gwapiv1b1.ReferenceGrantFrom{{
					Group:     gwapiv1.GroupName,
					Kind:      gwapiv1.Kind(fromKind),
					Namespace: "gateway",
				}},
				To: []gwapiv1b1.ReferenceGrantTo{{
					Group: gwapiv1.Group(certGVK.Group),
					Kind:  gwapiv1.Kind(certGVK.Kind),
				}},
			},
		}
	}

	testCases := []struct {
		name      string
		ref       gwapiv1.SecretObjectReference
		grant     *gwapiv1b1.ReferenceGrant
		wantGrant bool
		wantErr   bool
	}{
		{
			name:      "cross-namespace ref adds the matching grant",
			ref:       certRef("certs"),
			grant:     refGrant(resource.KindGateway),
			wantGrant: true,
		},
		{
			name:    "cross-namespace ref without a grant is an error",
			ref:     certRef("certs"),
			grant:   refGrant(resource.KindListenerSet),
			wantErr: true,
		},
		{
			name:  "same-namespace ref needs no grant",
			ref:   certRef(""),
			grant: refGrant(resource.KindGateway),
		},
		{
			name: "unregistered kind is ignored",
			ref: gwapiv1.SecretObjectReference{
				Group:     gatewayapi.GroupPtr("other.example.io"),
				Kind:      gatewayapi.KindPtr(certGVK.Kind),
				Namespace: gatewayapi.NamespacePtr("certs"),
				Name:      "app-cert",
			},
			grant: refGrant(resource.KindGateway),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := setupReferenceGrantReconciler([]client.Object{tc.grant})
			r.extSecretGVKs = []schema.GroupVersionKind{certGVK}

			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()
			err := r.processExtensionSecretRef(t.Context(), resourceMap, resourceTree,
				resource.KindGateway, "gateway", "gw", tc.ref)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tc.wantGrant {
				require.Len(t, resourceTree.ReferenceGrants, 1)
				require.Equal(t, tc.grant.Name, resourceTree.ReferenceGrants[0].Name)
			} else {
				require.Empty(t, resourceTree.ReferenceGrants)
			}
		})
	}
}

func TestProcessPolicyTargetReferenceGrants(t *testing.T) {
	const (
		policyNS      = "policy"
		gatewayNS     = "gateway"
		listenerSetNS = "listener-set"
		routeNS       = "route"
		otherNS       = "other"
	)

	refGrant := func(name, namespace, fromKind, fromNamespace, toGroup, toKind string) *gwapiv1b1.ReferenceGrant {
		return &gwapiv1b1.ReferenceGrant{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
			},
			Spec: gwapiv1b1.ReferenceGrantSpec{
				From: []gwapiv1b1.ReferenceGrantFrom{
					{
						Group:     gwapiv1b1.Group(egv1a1.GroupVersion.Group),
						Kind:      gwapiv1b1.Kind(fromKind),
						Namespace: gwapiv1b1.Namespace(fromNamespace),
					},
				},
				To: []gwapiv1b1.ReferenceGrantTo{
					{
						Group: gwapiv1b1.Group(toGroup),
						Kind:  gwapiv1b1.Kind(toKind),
					},
				},
			},
		}
	}

	resourceTreeWithTargets := func() *resource.Resources {
		resourceTree := resource.NewResources()
		resourceTree.Gateways = append(resourceTree.Gateways,
			test.GetGateway(types.NamespacedName{Namespace: gatewayNS, Name: "gateway"}, "gc", 80))
		resourceTree.ListenerSets = append(resourceTree.ListenerSets,
			test.GetListenerSet(
				types.NamespacedName{Namespace: listenerSetNS, Name: "listener-set"},
				types.NamespacedName{Namespace: gatewayNS, Name: "gateway"},
				80))
		resourceTree.HTTPRoutes = append(resourceTree.HTTPRoutes,
			test.GetHTTPRoute(
				types.NamespacedName{Namespace: routeNS, Name: "route"},
				"gateway",
				test.GetServiceBackendRef(types.NamespacedName{Name: "svc"}, 80),
				""))
		return resourceTree
	}

	testCases := []struct {
		name              string
		mutateTree        func(*resource.Resources)
		referenceGrants   []client.Object
		existingGrantName string
		expectedNames     sets.Set[string]
	}{
		{
			name: "BackendTrafficPolicy includes gateway, ListenerSet, and route target grants",
			mutateTree: func(resourceTree *resource.Resources) {
				resourceTree.BackendTrafficPolicies = append(resourceTree.BackendTrafficPolicies, &egv1a1.BackendTrafficPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: policyNS, Name: "btp"},
				})
			},
			referenceGrants: []client.Object{
				refGrant("btp-gateway", gatewayNS, resource.KindBackendTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway),
				refGrant("btp-listenerset", listenerSetNS, resource.KindBackendTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindListenerSet),
				refGrant("btp-route", routeNS, resource.KindBackendTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindHTTPRoute),
			},
			expectedNames: sets.New("btp-gateway", "btp-listenerset", "btp-route"),
		},
		{
			name: "ClientTrafficPolicy includes gateway and ListenerSet target grants",
			mutateTree: func(resourceTree *resource.Resources) {
				resourceTree.ClientTrafficPolicies = append(resourceTree.ClientTrafficPolicies, &egv1a1.ClientTrafficPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: policyNS, Name: "ctp"},
				})
			},
			referenceGrants: []client.Object{
				refGrant("ctp-gateway", gatewayNS, resource.KindClientTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway),
				refGrant("ctp-listenerset", listenerSetNS, resource.KindClientTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindListenerSet),
				refGrant("ctp-route", routeNS, resource.KindClientTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindHTTPRoute),
			},
			expectedNames: sets.New("ctp-gateway", "ctp-listenerset"),
		},
		{
			name: "EnvoyExtensionPolicy includes gateway, ListenerSet, and route target grants",
			mutateTree: func(resourceTree *resource.Resources) {
				resourceTree.EnvoyExtensionPolicies = append(resourceTree.EnvoyExtensionPolicies, &egv1a1.EnvoyExtensionPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: policyNS, Name: "eep"},
				})
			},
			referenceGrants: []client.Object{
				refGrant("eep-gateway", gatewayNS, resource.KindEnvoyExtensionPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway),
				refGrant("eep-listenerset", listenerSetNS, resource.KindEnvoyExtensionPolicy, policyNS, gwapiv1.GroupName, resource.KindListenerSet),
				refGrant("eep-route", routeNS, resource.KindEnvoyExtensionPolicy, policyNS, gwapiv1.GroupName, resource.KindHTTPRoute),
			},
			expectedNames: sets.New("eep-gateway", "eep-listenerset", "eep-route"),
		},
		{
			name: "SecurityPolicy includes gateway, ListenerSet, and supported route target grants",
			mutateTree: func(resourceTree *resource.Resources) {
				resourceTree.SecurityPolicies = append(resourceTree.SecurityPolicies, &egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: policyNS, Name: "sp"},
				})
			},
			referenceGrants: []client.Object{
				refGrant("sp-gateway", gatewayNS, resource.KindSecurityPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway),
				refGrant("sp-listenerset", listenerSetNS, resource.KindSecurityPolicy, policyNS, gwapiv1.GroupName, resource.KindListenerSet),
				refGrant("sp-http-route", routeNS, resource.KindSecurityPolicy, policyNS, gwapiv1.GroupName, resource.KindHTTPRoute),
				refGrant("sp-grpc-route", routeNS, resource.KindSecurityPolicy, policyNS, gwapiv1.GroupName, resource.KindGRPCRoute),
				refGrant("sp-tcp-route", routeNS, resource.KindSecurityPolicy, policyNS, gwapiv1.GroupName, resource.KindTCPRoute),
				refGrant("sp-tls-route", routeNS, resource.KindSecurityPolicy, policyNS, gwapiv1.GroupName, resource.KindTLSRoute),
			},
			expectedNames: sets.New("sp-gateway", "sp-listenerset", "sp-http-route", "sp-grpc-route", "sp-tcp-route", "sp-tls-route"),
		},
		{
			name: "ExtensionServerPolicy includes gateway, ListenerSet, and route target grants",
			mutateTree: func(resourceTree *resource.Resources) {
				policy := unstructured.Unstructured{}
				policy.SetAPIVersion("foo.example.io/v1alpha1")
				policy.SetKind("Bar")
				policy.SetNamespace(policyNS)
				policy.SetName("bar")
				resourceTree.ExtensionServerPolicies = append(resourceTree.ExtensionServerPolicies, policy)
			},
			referenceGrants: func() []client.Object {
				extGrant := func(name, namespace, fromGroup, fromKind, toKind string) *gwapiv1b1.ReferenceGrant {
					rg := refGrant(name, namespace, fromKind, policyNS, gwapiv1.GroupName, toKind)
					rg.Spec.From[0].Group = gwapiv1b1.Group(fromGroup)
					return rg
				}
				return []client.Object{
					extGrant("bar-gateway", gatewayNS, "foo.example.io", "Bar", resource.KindGateway),
					extGrant("bar-listenerset", listenerSetNS, "foo.example.io", "Bar", resource.KindListenerSet),
					extGrant("bar-route", routeNS, "foo.example.io", "Bar", resource.KindHTTPRoute),
					extGrant("bar-tcp-route", routeNS, "foo.example.io", "Bar", resource.KindTCPRoute),
					extGrant("bar-wrong-group", gatewayNS, "other.example.io", "Bar", resource.KindGateway),
					extGrant("bar-wrong-kind", gatewayNS, "foo.example.io", "Baz", resource.KindGateway),
				}
			}(),
			expectedNames: sets.New("bar-gateway", "bar-listenerset", "bar-route"),
		},
		{
			name: "ignores non matching grants",
			mutateTree: func(resourceTree *resource.Resources) {
				resourceTree.BackendTrafficPolicies = append(resourceTree.BackendTrafficPolicies, &egv1a1.BackendTrafficPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: policyNS, Name: "btp"},
				})
			},
			referenceGrants: []client.Object{
				refGrant("wrong-from-kind", gatewayNS, resource.KindClientTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway),
				refGrant("wrong-from-namespace", gatewayNS, resource.KindBackendTrafficPolicy, otherNS, gwapiv1.GroupName, resource.KindGateway),
				func() *gwapiv1b1.ReferenceGrant {
					rg := refGrant("wrong-from-group", gatewayNS, resource.KindBackendTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway)
					rg.Spec.From[0].Group = gwapiv1b1.Group(gwapiv1.GroupName)
					return rg
				}(),
				refGrant("wrong-to-group", gatewayNS, resource.KindBackendTrafficPolicy, policyNS, corev1.GroupName, resource.KindGateway),
				refGrant("outside-target-namespaces", otherNS, resource.KindBackendTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway),
			},
			expectedNames: sets.New[string](),
		},
		{
			name: "deduplicates grants already collected",
			mutateTree: func(resourceTree *resource.Resources) {
				resourceTree.BackendTrafficPolicies = append(resourceTree.BackendTrafficPolicies, &egv1a1.BackendTrafficPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: policyNS, Name: "btp"},
				})
			},
			referenceGrants: []client.Object{
				refGrant("btp-gateway", gatewayNS, resource.KindBackendTrafficPolicy, policyNS, gwapiv1.GroupName, resource.KindGateway),
			},
			existingGrantName: "btp-gateway",
			expectedNames:     sets.New("btp-gateway"),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resourceTree := resourceTreeWithTargets()
			tc.mutateTree(resourceTree)
			resourceMap := newResourceMapping()

			if tc.existingGrantName != "" {
				for _, obj := range tc.referenceGrants {
					refGrant := obj.(*gwapiv1b1.ReferenceGrant)
					if refGrant.Name != tc.existingGrantName {
						continue
					}
					resourceTree.ReferenceGrants = append(resourceTree.ReferenceGrants, refGrant)
					resourceMap.allAssociatedReferenceGrants.Insert(utils.NamespacedName(refGrant).String())
				}
			}

			r := setupReferenceGrantReconciler(tc.referenceGrants)
			require.NoError(t, r.processPolicyTargetReferenceGrants(t.Context(), resourceTree, resourceMap))

			actualNames := sets.New[string]()
			for _, refGrant := range resourceTree.ReferenceGrants {
				actualNames.Insert(refGrant.Name)
			}
			require.Equal(t, tc.expectedNames, actualNames)
			require.Len(t, resourceTree.ReferenceGrants, tc.expectedNames.Len())
		})
	}
}

func TestIsTransientError(t *testing.T) {
	serverTimeoutErr := kerrors.NewServerTimeout(
		schema.GroupResource{Group: "core", Resource: "pods"}, "list", 10)
	timeoutErr := kerrors.NewTimeoutError("request timeout", 1)
	wrappedTooManyRequestsErr := fmt.Errorf("wrapping: %w", kerrors.NewTooManyRequests("too many requests", 1))
	serviceUnavailableErr := kerrors.NewServiceUnavailable("service unavailable")
	badRequestErr := kerrors.NewBadRequest("bad request")

	// new test errors for context
	canceledErr := context.Canceled
	deadlineExceededErr := context.DeadlineExceeded
	wrappedCanceledErr := fmt.Errorf("wrapped: %w", context.Canceled)
	wrappedDeadlineExceededErr := fmt.Errorf("wrapped: %w", context.DeadlineExceeded)

	// Transport errors client-go returns when the API server is unreachable.
	connRefusedErr := &url.Error{Op: "Put", URL: "https://10.96.0.1:443", Err: &net.OpError{
		Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED},
	}}
	connResetErr := &url.Error{Op: "Put", URL: "https://10.96.0.1:443", Err: &net.OpError{
		Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET},
	}}
	eofErr := &url.Error{Op: "Put", URL: "https://10.96.0.1:443", Err: io.EOF}
	clientTimeoutErr := &url.Error{Op: "Put", URL: "https://10.96.0.1:443", Err: &net.DNSError{IsTimeout: true}}
	otherNetErr := &url.Error{Op: "Put", URL: "https://10.96.0.1:443", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}

	testCases := []struct {
		name     string
		err      error
		expected bool
	}{
		{"ServerTimeout", serverTimeoutErr, true},
		{"Timeout", timeoutErr, true},
		{"TooManyRequests", wrappedTooManyRequestsErr, true},
		{"ServiceUnavailable", serviceUnavailableErr, true},
		{"BadRequest", badRequestErr, false},
		{"NilError", nil, false},
		{"ContextCanceled", canceledErr, true},
		{"ContextDeadlineExceeded", deadlineExceededErr, true},
		{"WrappedContextCanceled", wrappedCanceledErr, true},
		{"WrappedContextDeadlineExceeded", wrappedDeadlineExceededErr, true},
		{"ConnectionRefused", connRefusedErr, true},
		{"ConnectionReset", connResetErr, true},
		{"UnexpectedEOF", eofErr, true},
		{"ClientTimeout", clientTimeoutErr, true},
		{"NoSuchHost", otherNetErr, false},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual := isTransientError(tc.err)
			require.Equal(t, tc.expected, actual)
		})
	}
}

// TestProcessListenerSetsDoesNotTrackRouteslessSelectorMatchedNamespace verifies that
// processListenerSets does NOT track a namespace in allAssociatedNamespaces merely because its
// labels satisfy a listener's allowedRoutes.namespaces.selector. Only namespaces containing an
// indexed candidate Route (or another tracked resource) need tracking: the route processors
// already add those namespaces regardless of selector matching, and re-fetch them fresh on every
// reconcile, so a namespace with nothing in it has no effect on translation either way. Broadly
// materializing every selector match would force a cluster-wide Namespace list per listener on
// every reconcile and needlessly expand the translated snapshot.
func TestProcessListenerSetsDoesNotTrackRouteslessSelectorMatchedNamespace(t *testing.T) {
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)
	scheme := envoygateway.GetScheme()

	fromSelector := gwapiv1.NamespacesFromSelector
	xls := &gwapiv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-xls",
			Namespace: "default",
		},
		Spec: gwapiv1.ListenerSetSpec{
			ParentRef: gwapiv1.ParentGatewayReference{
				Name:      gwapiv1.ObjectName("test-gateway"),
				Namespace: new(gwapiv1.Namespace("default")),
			},
			Listeners: []gwapiv1.ListenerEntry{
				{
					Name:     gwapiv1.SectionName("http"),
					Protocol: gwapiv1.ProtocolType("HTTP"),
					Port:     gwapiv1.PortNumber(8080),
					AllowedRoutes: &gwapiv1.AllowedRoutes{
						Namespaces: &gwapiv1.RouteNamespaces{
							From:     &fromSelector,
							Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}},
						},
					},
				},
			},
		},
	}
	// This namespace has no route, secret, or any other resource in it. Its labels match the
	// ListenerSet listener's allowedRoutes selector, but that alone must not cause it to be tracked.
	matchingEmptyNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "matching-empty",
			Labels: map[string]string{"env": "prod"},
		},
	}

	fakeClient := fakeclient.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(xls, matchingEmptyNS).
		WithIndex(&gwapiv1.ListenerSet{}, gatewayListenerSetIndex, gatewayListenerSetIndexFunc).
		Build()

	r := &gatewayAPIReconciler{
		client: fakeClient,
		log:    logger,
	}

	resourceTree := resource.NewResources()
	resourceMap := newResourceMapping()
	err := r.processListenerSets(context.Background(), "default/test-gateway", resourceMap, resourceTree)
	require.NoError(t, err)

	require.False(t, resourceMap.allAssociatedNamespaces.Has("matching-empty"),
		"a namespace matched only by allowedRoutes.namespaces.selector, with no candidate route or other resource, must not be tracked")
}

func TestProcessCTPCrlRefs(t *testing.T) {
	ns := "default"
	crlSecret := test.GetSecret(types.NamespacedName{Namespace: ns, Name: "crl-secret"})
	crlConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns,
			Name:      "crl-configmap",
		},
		Data: map[string]string{
			"ca.crl": "fake-crl-data",
		},
	}
	crlClusterTrustBundle := test.GetClusterTrustBundle("crl-ctb")

	testCases := []struct {
		name                   string
		clientTrafficPolicy    *egv1a1.ClientTrafficPolicy
		objects                []client.Object
		secretShouldBeAdded    bool
		configmapShouldBeAdded bool
		ctbShouldBeAdded       bool
	}{
		{
			name: "ClientTrafficPolicy with CRL Secret reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						Crl: &egv1a1.CrlContext{
							Refs: []gwapiv1.SecretObjectReference{
								{
									Kind: new(gwapiv1.Kind(resource.KindSecret)),
									Name: gwapiv1.ObjectName("crl-secret"),
								},
							},
						},
					},
				}),
			objects:             []client.Object{crlSecret},
			secretShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with CRL ConfigMap reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						Crl: &egv1a1.CrlContext{
							Refs: []gwapiv1.SecretObjectReference{
								{
									Kind: new(gwapiv1.Kind(resource.KindConfigMap)),
									Name: gwapiv1.ObjectName("crl-configmap"),
								},
							},
						},
					},
				}),
			objects:                []client.Object{crlConfigMap},
			configmapShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with CRL ClusterTrustBundle reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						Crl: &egv1a1.CrlContext{
							Refs: []gwapiv1.SecretObjectReference{
								{
									Kind: new(gwapiv1.Kind(resource.KindClusterTrustBundle)),
									Name: gwapiv1.ObjectName("crl-ctb"),
								},
							},
						},
					},
				}),
			objects:          []client.Object{crlClusterTrustBundle},
			ctbShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with multiple CRL references",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						Crl: &egv1a1.CrlContext{
							Refs: []gwapiv1.SecretObjectReference{
								{
									Kind: new(gwapiv1.Kind(resource.KindSecret)),
									Name: gwapiv1.ObjectName("crl-secret"),
								},
								{
									Kind: new(gwapiv1.Kind(resource.KindConfigMap)),
									Name: gwapiv1.ObjectName("crl-configmap"),
								},
							},
						},
					},
				}),
			objects:                []client.Object{crlSecret, crlConfigMap},
			secretShouldBeAdded:    true,
			configmapShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with default CRL Secret reference (no Kind specified)",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						Crl: &egv1a1.CrlContext{
							Refs: []gwapiv1.SecretObjectReference{
								{
									Name: gwapiv1.ObjectName("crl-secret"),
								},
							},
						},
					},
				}),
			objects:             []client.Object{crlSecret},
			secretShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy without CRL",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{},
				}),
			objects: []client.Object{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

			r := &gatewayAPIReconciler{
				log:                  logger,
				classController:      "some-gateway-class",
				clusterTrustBundleGV: certificatesv1.SchemeGroupVersion,
			}

			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(tc.objects...).
				Build()

			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()
			resourceTree.ClientTrafficPolicies = append(resourceTree.ClientTrafficPolicies, tc.clientTrafficPolicy)

			ctx := context.Background()
			err := r.processCTPCrlRefs(ctx, resourceTree, resourceMap)
			require.NoError(t, err)

			if tc.secretShouldBeAdded {
				require.Contains(t, resourceTree.Secrets, crlSecret)
			} else {
				require.NotContains(t, resourceTree.Secrets, crlSecret)
			}

			if tc.configmapShouldBeAdded {
				require.Contains(t, resourceTree.ConfigMaps, crlConfigMap)
			} else {
				require.NotContains(t, resourceTree.ConfigMaps, crlConfigMap)
			}

			if tc.ctbShouldBeAdded {
				require.Contains(t, resourceTree.ClusterTrustBundles, crlClusterTrustBundle)
			} else {
				require.NotContains(t, resourceTree.ClusterTrustBundles, crlClusterTrustBundle)
			}
		})
	}
}

func TestProcessCTPCACertificateRefs(t *testing.T) {
	ns := "default"
	caSecret := test.GetSecret(types.NamespacedName{Namespace: ns, Name: "ca-secret"})
	caConfigMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns,
			Name:      "ca-configmap",
		},
		Data: map[string]string{
			"ca.crt": "fake-ca-cert",
		},
	}
	caClusterTrustBundle := test.GetClusterTrustBundle("ca-ctb")

	testCases := []struct {
		name                   string
		clientTrafficPolicy    *egv1a1.ClientTrafficPolicy
		objects                []client.Object
		secretShouldBeAdded    bool
		configmapShouldBeAdded bool
		ctbShouldBeAdded       bool
	}{
		{
			name: "ClientTrafficPolicy with CA Secret reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						CACertificateRefs: []gwapiv1.SecretObjectReference{
							{
								Kind: new(gwapiv1.Kind(resource.KindSecret)),
								Name: gwapiv1.ObjectName("ca-secret"),
							},
						},
					},
				}),
			objects:             []client.Object{caSecret},
			secretShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with CA ConfigMap reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						CACertificateRefs: []gwapiv1.SecretObjectReference{
							{
								Kind: new(gwapiv1.Kind(resource.KindConfigMap)),
								Name: gwapiv1.ObjectName("ca-configmap"),
							},
						},
					},
				}),
			objects:                []client.Object{caConfigMap},
			configmapShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with CA ClusterTrustBundle reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						CACertificateRefs: []gwapiv1.SecretObjectReference{
							{
								Kind: new(gwapiv1.Kind(resource.KindClusterTrustBundle)),
								Name: gwapiv1.ObjectName("ca-ctb"),
							},
						},
					},
				}),
			objects:          []client.Object{caClusterTrustBundle},
			ctbShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with multiple CA references",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						CACertificateRefs: []gwapiv1.SecretObjectReference{
							{
								Kind: new(gwapiv1.Kind(resource.KindSecret)),
								Name: gwapiv1.ObjectName("ca-secret"),
							},
							{
								Kind: new(gwapiv1.Kind(resource.KindConfigMap)),
								Name: gwapiv1.ObjectName("ca-configmap"),
							},
						},
					},
				}),
			objects:                []client.Object{caSecret, caConfigMap},
			secretShouldBeAdded:    true,
			configmapShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy with default CA Secret reference (no Kind specified)",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						CACertificateRefs: []gwapiv1.SecretObjectReference{
							{
								Name: gwapiv1.ObjectName("ca-secret"),
							},
						},
					},
				}),
			objects:             []client.Object{caSecret},
			secretShouldBeAdded: true,
		},
		{
			name: "ClientTrafficPolicy without CA certificates",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{},
				}),
			objects: []client.Object{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

			r := &gatewayAPIReconciler{
				log:                  logger,
				classController:      "some-gateway-class",
				clusterTrustBundleGV: certificatesv1.SchemeGroupVersion,
			}

			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(tc.objects...).
				Build()

			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()
			resourceTree.ClientTrafficPolicies = append(resourceTree.ClientTrafficPolicies, tc.clientTrafficPolicy)

			ctx := context.Background()
			err := r.processCTPCACertificateRefs(ctx, resourceTree, resourceMap)
			require.NoError(t, err)

			if tc.secretShouldBeAdded {
				require.Contains(t, resourceTree.Secrets, caSecret)
			} else {
				require.NotContains(t, resourceTree.Secrets, caSecret)
			}

			if tc.configmapShouldBeAdded {
				require.Contains(t, resourceTree.ConfigMaps, caConfigMap)
			} else {
				require.NotContains(t, resourceTree.ConfigMaps, caConfigMap)
			}

			if tc.ctbShouldBeAdded {
				require.Contains(t, resourceTree.ClusterTrustBundles, caClusterTrustBundle)
			} else {
				require.NotContains(t, resourceTree.ClusterTrustBundles, caClusterTrustBundle)
			}
		})
	}
}

func TestProcessClientTrafficPolicies(t *testing.T) {
	ns := "default"
	caSecret := test.GetSecret(types.NamespacedName{Namespace: ns, Name: "ca-secret"})
	crlSecret := test.GetSecret(types.NamespacedName{Namespace: ns, Name: "crl-secret"})

	testCases := []struct {
		name                   string
		clientTrafficPolicy    *egv1a1.ClientTrafficPolicy
		objects                []client.Object
		caSecretShouldBeAdded  bool
		crlSecretShouldBeAdded bool
		expectedPoliciesInTree int
		errorExpected          bool
	}{
		{
			name: "ClientTrafficPolicy with both CA and CRL references",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						CACertificateRefs: []gwapiv1.SecretObjectReference{
							{
								Kind: new(gwapiv1.Kind(resource.KindSecret)),
								Name: gwapiv1.ObjectName("ca-secret"),
							},
						},
						Crl: &egv1a1.CrlContext{
							Refs: []gwapiv1.SecretObjectReference{
								{
									Kind: new(gwapiv1.Kind(resource.KindSecret)),
									Name: gwapiv1.ObjectName("crl-secret"),
								},
							},
						},
					},
				}),
			objects:                []client.Object{caSecret, crlSecret},
			caSecretShouldBeAdded:  true,
			crlSecretShouldBeAdded: true,
			expectedPoliciesInTree: 1,
			errorExpected:          false,
		},
		{
			name: "ClientTrafficPolicy with only CA reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						CACertificateRefs: []gwapiv1.SecretObjectReference{
							{
								Kind: new(gwapiv1.Kind(resource.KindSecret)),
								Name: gwapiv1.ObjectName("ca-secret"),
							},
						},
					},
				}),
			objects:                []client.Object{caSecret},
			caSecretShouldBeAdded:  true,
			crlSecretShouldBeAdded: false,
			expectedPoliciesInTree: 1,
			errorExpected:          false,
		},
		{
			name: "ClientTrafficPolicy with only CRL reference",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{
					ClientValidation: &egv1a1.ClientValidationContext{
						Crl: &egv1a1.CrlContext{
							Refs: []gwapiv1.SecretObjectReference{
								{
									Kind: new(gwapiv1.Kind(resource.KindSecret)),
									Name: gwapiv1.ObjectName("crl-secret"),
								},
							},
						},
					},
				}),
			objects:                []client.Object{crlSecret},
			caSecretShouldBeAdded:  false,
			crlSecretShouldBeAdded: true,
			expectedPoliciesInTree: 1,
			errorExpected:          false,
		},
		{
			name: "ClientTrafficPolicy without any references",
			clientTrafficPolicy: test.GetClientTrafficPolicy(
				types.NamespacedName{Name: "test-ctp", Namespace: ns},
				&egv1a1.ClientTLSSettings{}),
			objects:                []client.Object{},
			caSecretShouldBeAdded:  false,
			crlSecretShouldBeAdded: false,
			expectedPoliciesInTree: 1,
			errorExpected:          false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

			r := &gatewayAPIReconciler{
				log:                  logger,
				classController:      "some-gateway-class",
				clusterTrustBundleGV: certificatesv1.SchemeGroupVersion,
			}

			r.client = fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(tc.objects...).
				WithObjects(tc.clientTrafficPolicy).
				Build()

			resourceTree := resource.NewResources()
			resourceMap := newResourceMapping()

			ctx := context.Background()
			err := r.processClientTrafficPolicies(ctx, resourceTree, resourceMap)

			if tc.errorExpected {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Len(t, resourceTree.ClientTrafficPolicies, tc.expectedPoliciesInTree)

				if tc.caSecretShouldBeAdded {
					require.Contains(t, resourceTree.Secrets, caSecret)
				} else {
					require.NotContains(t, resourceTree.Secrets, caSecret)
				}

				if tc.crlSecretShouldBeAdded {
					require.Contains(t, resourceTree.Secrets, crlSecret)
				} else {
					require.NotContains(t, resourceTree.Secrets, crlSecret)
				}
			}
		})
	}
}

func TestCRDExistsWithClient(t *testing.T) {
	ctx := context.Background()
	r := &gatewayAPIReconciler{}

	backoff := wait.Backoff{Duration: 5 * time.Millisecond, Factor: 1.0, Steps: 2}

	t.Run("present kind", func(t *testing.T) {
		disco := &discoveryfake.FakeDiscovery{Fake: &clientgotesting.Fake{}}
		disco.Resources = []*metav1.APIResourceList{
			{
				GroupVersion: egv1a1.GroupVersion.String(),
				APIResources: []metav1.APIResource{{Kind: resource.KindSecurityPolicy}},
			},
		}

		exists, err := r.crdExistsWithClient(ctx, disco, resource.KindSecurityPolicy, egv1a1.GroupVersion.String(), backoff)
		require.NoError(t, err)
		require.True(t, exists)
	})

	t.Run("group missing treated as absent", func(t *testing.T) {
		disco := &discoveryfake.FakeDiscovery{Fake: &clientgotesting.Fake{}}

		exists, err := r.crdExistsWithClient(ctx, disco, resource.KindSecurityPolicy, "missing.io/v1", backoff)
		require.NoError(t, err)
		require.False(t, exists)
	})

	t.Run("kind missing in group", func(t *testing.T) {
		disco := &discoveryfake.FakeDiscovery{Fake: &clientgotesting.Fake{}}
		disco.Resources = []*metav1.APIResourceList{
			{
				GroupVersion: egv1a1.GroupVersion.String(),
				APIResources: []metav1.APIResource{{Kind: "Other"}},
			},
		}

		exists, err := r.crdExistsWithClient(ctx, disco, resource.KindSecurityPolicy, egv1a1.GroupVersion.String(), backoff)
		require.NoError(t, err)
		require.False(t, exists)
	})

	t.Run("fatal discovery error fails fast", func(t *testing.T) {
		expectedErr := context.DeadlineExceeded
		disco := &discoveryfake.FakeDiscovery{Fake: &clientgotesting.Fake{}}
		disco.Resources = []*metav1.APIResourceList{
			{
				GroupVersion: egv1a1.GroupVersion.String(),
				APIResources: []metav1.APIResource{{Kind: resource.KindSecurityPolicy}},
			},
		}
		disco.PrependReactor("get", "resource", func(_ clientgotesting.Action) (bool, runtime.Object, error) {
			return true, nil, expectedErr
		})

		exists, err := r.crdExistsWithClient(ctx, disco, resource.KindSecurityPolicy, egv1a1.GroupVersion.String(), backoff)
		require.ErrorIs(t, err, expectedErr)
		require.False(t, exists)
	})

	t.Run("retry transient errors until success", func(t *testing.T) {
		disco := &discoveryfake.FakeDiscovery{Fake: &clientgotesting.Fake{}}
		disco.Resources = []*metav1.APIResourceList{
			{
				GroupVersion: egv1a1.GroupVersion.String(),
				APIResources: []metav1.APIResource{{Kind: resource.KindSecurityPolicy}},
			},
		}

		attempts := 0
		disco.PrependReactor("get", "resource", func(_ clientgotesting.Action) (bool, runtime.Object, error) {
			attempts++
			if attempts == 1 {
				return true, nil, kerrors.NewTooManyRequests("retry", 0)
			}
			return false, nil, nil
		})

		exists, err := r.crdExistsWithClient(ctx, disco, resource.KindSecurityPolicy, egv1a1.GroupVersion.String(), backoff)
		require.NoError(t, err)
		require.True(t, exists)
	})
}

// TestProcessPoliciesSkipDeepCopyOnList covers listing with client.UnsafeDisableDeepCopy: the
// listed item then shares its nested Spec/Status memory with the informer cache, so processing
// must leave the cached object untouched. The List interceptor below stands in for the informer
// cache, filling the list with apimeta.SetList exactly as controller-runtime's CacheReader.List
// does when the option is set.
func TestProcessPoliciesSkipDeepCopyOnList(t *testing.T) {
	const ns = "default"

	targetRefs := func() []gwapiv1.LocalPolicyTargetReferenceWithSectionName {
		return []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
			{
				LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
					Group: gwapiv1.Group(gwapiv1.GroupName),
					Kind:  gwapiv1.Kind(resource.KindGateway),
					Name:  gwapiv1.ObjectName("gw-1"),
				},
			},
		}
	}
	ancestorStatus := func() gwapiv1.PolicyStatus {
		return gwapiv1.PolicyStatus{
			Ancestors: []gwapiv1.PolicyAncestorStatus{
				{
					AncestorRef:    gwapiv1.ParentReference{Name: gwapiv1.ObjectName("gw-1")},
					ControllerName: gwapiv1.GatewayController("test-controller"),
				},
			},
		}
	}

	type testCase struct {
		name         string
		newCached    func() client.Object
		newList      func() client.ObjectList
		process      func(r *gatewayAPIReconciler, ctx context.Context, tree *resource.Resources, rm *resourceMappings) error
		treeEntries  func(tree *resource.Resources) []client.Object
		wantGVK      schema.GroupVersionKind
		mutateNested func(item client.Object)
		statusOf     func(obj client.Object) gwapiv1.PolicyStatus
	}

	cases := []testCase{
		{
			name: "EnvoyPatchPolicy",
			newCached: func() client.Object {
				return &egv1a1.EnvoyPatchPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "policy-1"},
					Spec: egv1a1.EnvoyPatchPolicySpec{
						Type: egv1a1.JSONPatchEnvoyPatchType,
						TargetRef: gwapiv1.LocalPolicyTargetReference{
							Group: gwapiv1.Group(gwapiv1.GroupName),
							Kind:  gwapiv1.Kind(resource.KindGateway),
							Name:  gwapiv1.ObjectName("gw-1"),
						},
						JSONPatches: []egv1a1.EnvoyJSONPatchConfig{
							{
								Type:      egv1a1.ClusterEnvoyResourceType,
								Name:      "cluster-1",
								Operation: egv1a1.JSONPatchOperation{Op: "add"},
							},
						},
					},
					Status: ancestorStatus(),
				}
			},
			newList: func() client.ObjectList { return &egv1a1.EnvoyPatchPolicyList{} },
			process: func(r *gatewayAPIReconciler, ctx context.Context, tree *resource.Resources, rm *resourceMappings) error {
				return r.processEnvoyPatchPolicies(ctx, tree, rm)
			},
			treeEntries: func(tree *resource.Resources) []client.Object {
				out := make([]client.Object, len(tree.EnvoyPatchPolicies))
				for i, p := range tree.EnvoyPatchPolicies {
					out[i] = p
				}
				return out
			},
			wantGVK: egv1a1.GroupVersion.WithKind(egv1a1.KindEnvoyPatchPolicy),
			mutateNested: func(item client.Object) {
				item.(*egv1a1.EnvoyPatchPolicy).Spec.JSONPatches[0].Name = "mutated"
			},
			statusOf: func(obj client.Object) gwapiv1.PolicyStatus {
				return obj.(*egv1a1.EnvoyPatchPolicy).Status
			},
		},
		{
			name: "ClientTrafficPolicy",
			newCached: func() client.Object {
				return &egv1a1.ClientTrafficPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "policy-1"},
					Spec: egv1a1.ClientTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{TargetRefs: targetRefs()},
					},
					Status: ancestorStatus(),
				}
			},
			newList: func() client.ObjectList { return &egv1a1.ClientTrafficPolicyList{} },
			process: func(r *gatewayAPIReconciler, ctx context.Context, tree *resource.Resources, rm *resourceMappings) error {
				return r.processClientTrafficPolicies(ctx, tree, rm)
			},
			treeEntries: func(tree *resource.Resources) []client.Object {
				out := make([]client.Object, len(tree.ClientTrafficPolicies))
				for i, p := range tree.ClientTrafficPolicies {
					out[i] = p
				}
				return out
			},
			wantGVK: egv1a1.GroupVersion.WithKind(egv1a1.KindClientTrafficPolicy),
			mutateNested: func(item client.Object) {
				item.(*egv1a1.ClientTrafficPolicy).Spec.TargetRefs[0].Name = "mutated"
			},
			statusOf: func(obj client.Object) gwapiv1.PolicyStatus {
				return obj.(*egv1a1.ClientTrafficPolicy).Status
			},
		},
		{
			name: "BackendTrafficPolicy",
			newCached: func() client.Object {
				return &egv1a1.BackendTrafficPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "policy-1"},
					Spec: egv1a1.BackendTrafficPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{TargetRefs: targetRefs()},
					},
					Status: ancestorStatus(),
				}
			},
			newList: func() client.ObjectList { return &egv1a1.BackendTrafficPolicyList{} },
			process: func(r *gatewayAPIReconciler, ctx context.Context, tree *resource.Resources, rm *resourceMappings) error {
				return r.processBackendTrafficPolicies(ctx, tree, rm)
			},
			treeEntries: func(tree *resource.Resources) []client.Object {
				out := make([]client.Object, len(tree.BackendTrafficPolicies))
				for i, p := range tree.BackendTrafficPolicies {
					out[i] = p
				}
				return out
			},
			wantGVK: egv1a1.GroupVersion.WithKind(egv1a1.KindBackendTrafficPolicy),
			mutateNested: func(item client.Object) {
				item.(*egv1a1.BackendTrafficPolicy).Spec.TargetRefs[0].Name = "mutated"
			},
			statusOf: func(obj client.Object) gwapiv1.PolicyStatus {
				return obj.(*egv1a1.BackendTrafficPolicy).Status
			},
		},
		{
			name: "SecurityPolicy",
			newCached: func() client.Object {
				return &egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "policy-1"},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{TargetRefs: targetRefs()},
					},
					Status: ancestorStatus(),
				}
			},
			newList: func() client.ObjectList { return &egv1a1.SecurityPolicyList{} },
			process: func(r *gatewayAPIReconciler, ctx context.Context, tree *resource.Resources, rm *resourceMappings) error {
				return r.processSecurityPolicies(ctx, tree, rm)
			},
			treeEntries: func(tree *resource.Resources) []client.Object {
				out := make([]client.Object, len(tree.SecurityPolicies))
				for i, p := range tree.SecurityPolicies {
					out[i] = p
				}
				return out
			},
			wantGVK: egv1a1.GroupVersion.WithKind(egv1a1.KindSecurityPolicy),
			mutateNested: func(item client.Object) {
				item.(*egv1a1.SecurityPolicy).Spec.TargetRefs[0].Name = "mutated"
			},
			statusOf: func(obj client.Object) gwapiv1.PolicyStatus {
				return obj.(*egv1a1.SecurityPolicy).Status
			},
		},
		{
			name: "BackendTLSPolicy",
			newCached: func() client.Object {
				return &gwapiv1.BackendTLSPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "policy-1"},
					Spec: gwapiv1.BackendTLSPolicySpec{
						TargetRefs: targetRefs(),
					},
					Status: ancestorStatus(),
				}
			},
			newList: func() client.ObjectList { return &gwapiv1.BackendTLSPolicyList{} },
			process: func(r *gatewayAPIReconciler, ctx context.Context, tree *resource.Resources, rm *resourceMappings) error {
				return r.processBackendTLSPolicies(ctx, tree, rm)
			},
			treeEntries: func(tree *resource.Resources) []client.Object {
				out := make([]client.Object, len(tree.BackendTLSPolicies))
				for i, p := range tree.BackendTLSPolicies {
					out[i] = p
				}
				return out
			},
			wantGVK: schema.GroupVersionKind{
				Group:   gwapiv1.GroupVersion.Group,
				Version: gwapiv1.GroupVersion.Version,
				Kind:    resource.KindBackendTLSPolicy,
			},
			mutateNested: func(item client.Object) {
				item.(*gwapiv1.BackendTLSPolicy).Spec.TargetRefs[0].Name = "mutated"
			},
			statusOf: func(obj client.Object) gwapiv1.PolicyStatus {
				return obj.(*gwapiv1.BackendTLSPolicy).Status
			},
		},
		{
			name: "EnvoyExtensionPolicy",
			newCached: func() client.Object {
				return &egv1a1.EnvoyExtensionPolicy{
					ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "policy-1"},
					Spec: egv1a1.EnvoyExtensionPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{TargetRefs: targetRefs()},
					},
					Status: ancestorStatus(),
				}
			},
			newList: func() client.ObjectList { return &egv1a1.EnvoyExtensionPolicyList{} },
			process: func(r *gatewayAPIReconciler, ctx context.Context, tree *resource.Resources, rm *resourceMappings) error {
				return r.processEnvoyExtensionPolicies(ctx, tree, rm)
			},
			treeEntries: func(tree *resource.Resources) []client.Object {
				out := make([]client.Object, len(tree.EnvoyExtensionPolicies))
				for i, p := range tree.EnvoyExtensionPolicies {
					out[i] = p
				}
				return out
			},
			wantGVK: egv1a1.GroupVersion.WithKind(egv1a1.KindEnvoyExtensionPolicy),
			mutateNested: func(item client.Object) {
				item.(*egv1a1.EnvoyExtensionPolicy).Spec.TargetRefs[0].Name = "mutated"
			},
			statusOf: func(obj client.Object) gwapiv1.PolicyStatus {
				return obj.(*egv1a1.EnvoyExtensionPolicy).Status
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("reconcile leaves cached policy unchanged", func(t *testing.T) {
				// TypeMeta stays unset: real typed cache objects have it cleared.
				cached := tc.newCached()
				snapshot := cached.DeepCopyObject().(client.Object)

				sawUnsafeDisableDeepCopy := false
				fakeClient := fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithInterceptorFuncs(interceptor.Funcs{
						List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
							if reflect.TypeOf(list) != reflect.TypeOf(tc.newList()) {
								return cli.List(ctx, list, opts...)
							}
							listOpts := (&client.ListOptions{}).ApplyOptions(opts)
							if listOpts.UnsafeDisableDeepCopy == nil || !*listOpts.UnsafeDisableDeepCopy {
								return fmt.Errorf("expected List for %T to use client.UnsafeDisableDeepCopy", list)
							}
							sawUnsafeDisableDeepCopy = true
							// SetList copies the cached struct by value into list.Items.
							return apimeta.SetList(list, []runtime.Object{cached})
						},
					}).
					Build()

				r := &gatewayAPIReconciler{
					log:    logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
					client: fakeClient,
				}
				tree := resource.NewResources()
				rm := newResourceMapping()

				require.NoError(t, tc.process(r, t.Context(), tree, rm))
				require.True(t, sawUnsafeDisableDeepCopy, "List interceptor for %T was never invoked", tc.newList())

				// Reconcile sorts before storing, still inside the List->Store window.
				tree.Sort()

				entries := tc.treeEntries(tree)
				require.Len(t, entries, 1)
				require.Equal(t, tc.wantGVK, entries[0].GetObjectKind().GroupVersionKind())
				require.Equal(t, gwapiv1.PolicyStatus{}, tc.statusOf(entries[0]))

				require.Equal(t, snapshot, cached,
					"reconciling must not mutate the cached policy's nested Spec/Status")

				// Negative control: a nested write must reach the cached object, proving the
				// fixture really shares memory.
				tc.mutateNested(entries[0])
				require.NotEqual(t, snapshot, cached,
					"nested write on the listed item was not observed on the cached object; the test fixture does not share memory like the real informer cache")
			})

			t.Run("list error is wrapped", func(t *testing.T) {
				listErr := errors.New("boom")
				fakeClient := fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithInterceptorFuncs(interceptor.Funcs{
						List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
							if reflect.TypeOf(list) != reflect.TypeOf(tc.newList()) {
								return cli.List(ctx, list, opts...)
							}
							return listErr
						},
					}).
					Build()

				r := &gatewayAPIReconciler{
					log:    logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
					client: fakeClient,
				}

				err := tc.process(r, t.Context(), resource.NewResources(), newResourceMapping())
				require.Error(t, err)
				require.ErrorIs(t, err, listErr)
			})
		})
	}
}

func TestReconcileTransientErrorPreservesGatewayClassStatuses(t *testing.T) {
	acceptedStatus := func(generation int64) *gwapiv1.GatewayClassStatus {
		return &gwapiv1.GatewayClassStatus{Conditions: []metav1.Condition{{
			Type:               string(gwapiv1.GatewayClassConditionStatusAccepted),
			Status:             metav1.ConditionTrue,
			Reason:             string(gwapiv1.GatewayClassReasonAccepted),
			ObservedGeneration: generation,
		}}}
	}

	transientErr := kerrors.NewServiceUnavailable("apiserver temporarily unavailable")
	gcAKey := types.NamespacedName{Name: "gc-a"}
	gcBKey := types.NamespacedName{Name: "gc-b"}
	gcDeletedKey := types.NamespacedName{Name: "gc-deleted"}
	oldSnapshotTime := time.Unix(1_700_000_000, 0).UTC()

	t.Run("transient error during reconcileGatewayClass keeps unprocessed GatewayClass statuses", func(t *testing.T) {
		gcA := &gwapiv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: gcAKey.Name, Generation: 3},
			Spec:       gwapiv1.GatewayClassSpec{ControllerName: egv1a1.GatewayControllerName},
		}
		gcB := &gwapiv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: gcBKey.Name, Generation: 3},
			Spec:       gwapiv1.GatewayClassSpec{ControllerName: egv1a1.GatewayControllerName},
		}

		failGatewayList := true
		gatewayListCalls := 0
		fakeClient := fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(gcA, gcB).
			WithIndex(&gwapiv1.Gateway{}, classGatewayIndex, gatewayIndexFunc).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, ok := list.(*gwapiv1.GatewayList); ok {
						gatewayListCalls++
						if failGatewayList {
							return transientErr
						}
					}
					return cli.List(ctx, list, opts...)
				},
			}).
			Build()

		r := &gatewayAPIReconciler{
			client:          fakeClient,
			log:             logging.DefaultLogger(io.Discard, egv1a1.LogLevelError),
			classController: egv1a1.GatewayControllerName,
			resources:       new(message.ProviderResources),
			mergeGateways:   sets.New[string](),
		}
		oldSnapshot := &resource.ControllerResourcesContext{
			Resources: &resource.ControllerResources{},
			StoredAt:  oldSnapshotTime,
		}
		r.resources.GatewayAPIResources.Store(string(egv1a1.GatewayControllerName), oldSnapshot)
		r.resources.GatewayClassStatuses.Store(gcAKey, acceptedStatus(2))
		r.resources.GatewayClassStatuses.Store(gcBKey, acceptedStatus(2))
		r.resources.GatewayClassStatuses.Store(gcDeletedKey, acceptedStatus(1))

		// First pass stores the visited class's generation-3 status, then fails transiently
		// in processGateways before the second class is visited. The prior resource snapshot
		// stays retained and no tracked GatewayClass status is evicted on an aborted pass.
		_, err := r.Reconcile(t.Context(), reconcile.Request{})
		require.ErrorIs(t, err, transientErr)
		require.Equal(t, 1, gatewayListCalls)

		gotA, okA := r.resources.GatewayClassStatuses.Load(gcAKey)
		require.True(t, okA)
		gotB, okB := r.resources.GatewayClassStatuses.Load(gcBKey)
		require.True(t, okB)
		require.ElementsMatch(t, []int64{2, 3}, []int64{
			gotA.Conditions[0].ObservedGeneration,
			gotB.Conditions[0].ObservedGeneration,
		})

		_, okDeleted := r.resources.GatewayClassStatuses.Load(gcDeletedKey)
		require.True(t, okDeleted)

		gotSnapshot, okSnapshot := r.resources.GatewayAPIResources.Load(string(egv1a1.GatewayControllerName))
		require.True(t, okSnapshot)
		require.Equal(t, oldSnapshotTime, gotSnapshot.StoredAt)
		require.Empty(t, *gotSnapshot.Resources)

		// Once the transient fault clears, reconciliation updates both classes, replaces the
		// snapshot, and evicts only the deleted class.
		failGatewayList = false
		_, err = r.Reconcile(t.Context(), reconcile.Request{})
		require.NoError(t, err)

		gotA, okA = r.resources.GatewayClassStatuses.Load(gcAKey)
		require.True(t, okA)
		require.Equal(t, int64(3), gotA.Conditions[0].ObservedGeneration)
		gotB, okB = r.resources.GatewayClassStatuses.Load(gcBKey)
		require.True(t, okB)
		require.Equal(t, int64(3), gotB.Conditions[0].ObservedGeneration)
		_, okDeleted = r.resources.GatewayClassStatuses.Load(gcDeletedKey)
		require.False(t, okDeleted)
		gotSnapshot, okSnapshot = r.resources.GatewayAPIResources.Load(string(egv1a1.GatewayControllerName))
		require.True(t, okSnapshot)
		require.True(t, gotSnapshot.StoredAt.After(oldSnapshotTime))
		require.Len(t, *gotSnapshot.Resources, 2)
	})

	t.Run("transient error before storing first GatewayClass status keeps all statuses", func(t *testing.T) {
		proxyNS := gwapiv1.Namespace("default")
		paramsRef := func(name string) *gwapiv1.ParametersReference {
			return &gwapiv1.ParametersReference{
				Group:     egv1a1.GroupName,
				Kind:      egv1a1.KindEnvoyProxy,
				Name:      name,
				Namespace: &proxyNS,
			}
		}
		gcA := &gwapiv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: gcAKey.Name, Generation: 2},
			Spec: gwapiv1.GatewayClassSpec{
				ControllerName: egv1a1.GatewayControllerName,
				ParametersRef:  paramsRef("ep-a"),
			},
		}
		gcB := &gwapiv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: gcBKey.Name, Generation: 2},
			Spec: gwapiv1.GatewayClassSpec{
				ControllerName: egv1a1.GatewayControllerName,
				ParametersRef:  paramsRef("ep-b"),
			},
		}

		fakeClient := fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(gcA, gcB).
			WithIndex(&gwapiv1.Gateway{}, classGatewayIndex, gatewayIndexFunc).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*egv1a1.EnvoyProxy); ok {
						return transientErr
					}
					return cli.Get(ctx, key, obj, opts...)
				},
			}).
			Build()

		r := &gatewayAPIReconciler{
			client:          fakeClient,
			log:             logging.DefaultLogger(io.Discard, egv1a1.LogLevelError),
			classController: egv1a1.GatewayControllerName,
			resources:       new(message.ProviderResources),
			mergeGateways:   sets.New[string](),
		}
		oldSnapshot := &resource.ControllerResourcesContext{
			Resources: &resource.ControllerResources{},
			StoredAt:  oldSnapshotTime,
		}
		r.resources.GatewayAPIResources.Store(string(egv1a1.GatewayControllerName), oldSnapshot)
		r.resources.GatewayClassStatuses.Store(gcAKey, acceptedStatus(2))
		r.resources.GatewayClassStatuses.Store(gcBKey, acceptedStatus(2))
		r.resources.GatewayClassStatuses.Store(gcDeletedKey, acceptedStatus(1))

		_, err := r.Reconcile(t.Context(), reconcile.Request{})
		require.ErrorIs(t, err, transientErr)

		gotA, okA := r.resources.GatewayClassStatuses.Load(gcAKey)
		require.True(t, okA)
		require.Equal(t, int64(2), gotA.Conditions[0].ObservedGeneration)

		gotB, okB := r.resources.GatewayClassStatuses.Load(gcBKey)
		require.True(t, okB)
		require.Equal(t, int64(2), gotB.Conditions[0].ObservedGeneration)

		_, okDeleted := r.resources.GatewayClassStatuses.Load(gcDeletedKey)
		require.True(t, okDeleted)

		gotSnapshot, okSnapshot := r.resources.GatewayAPIResources.Load(string(egv1a1.GatewayControllerName))
		require.True(t, okSnapshot)
		require.Equal(t, oldSnapshotTime, gotSnapshot.StoredAt)
		require.Empty(t, *gotSnapshot.Resources)
	})

	t.Run("transient error during loadBackendEndpoints preserves GatewayClass statuses and snapshot", func(t *testing.T) {
		gcA := &gwapiv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: gcAKey.Name, Generation: 2},
			Spec:       gwapiv1.GatewayClassSpec{ControllerName: egv1a1.GatewayControllerName},
		}
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}}
		gw := &gwapiv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gw"},
			Spec: gwapiv1.GatewaySpec{
				GatewayClassName: gwapiv1.ObjectName(gcAKey.Name),
				Listeners: []gwapiv1.Listener{{
					Name:     "http",
					Port:     80,
					Protocol: gwapiv1.HTTPProtocolType,
				}},
			},
		}
		svc := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "orders", UID: "service-one"},
			Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "http", Port: 80, Protocol: corev1.ProtocolTCP}}},
		}
		slice := &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "default",
				Name:      "orders-1",
				Labels:    map[string]string{discoveryv1.LabelServiceName: "orders"},
			},
			AddressType: discoveryv1.AddressTypeIPv4,
			Ports:       []discoveryv1.EndpointPort{{Name: new("http"), Protocol: new(corev1.ProtocolTCP), Port: new(int32(8080))}},
			Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.1"}}},
		}
		svcNN := types.NamespacedName{Namespace: svc.Namespace, Name: svc.Name}
		route := test.GetHTTPRoute(svcNN, gw.Name, test.GetServiceBackendRef(svcNN, 80), "")

		failEndpointSliceList := true
		endpointSliceListCalls := 0
		fakeClient := fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(gcA, ns, gw, svc, slice, route).
			WithIndex(&gwapiv1.Gateway{}, classGatewayIndex, gatewayIndexFunc).
			WithIndex(&gwapiv1.HTTPRoute{}, gatewayHTTPRouteIndex, gatewayHTTPRouteIndexFunc).
			WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, cli client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, ok := list.(*discoveryv1.EndpointSliceList); ok {
						endpointSliceListCalls++
						if failEndpointSliceList {
							return transientErr
						}
					}
					return cli.List(ctx, list, opts...)
				},
			}).
			Build()

		r := &gatewayAPIReconciler{
			client:          fakeClient,
			log:             logging.DefaultLogger(io.Discard, egv1a1.LogLevelError),
			classController: egv1a1.GatewayControllerName,
			resources:       new(message.ProviderResources),
			mergeGateways:   sets.New[string](),
			envoyGateway: &egv1a1.EnvoyGateway{RuntimeFlags: &egv1a1.RuntimeFlags{
				Enabled:  []egv1a1.RuntimeFlag{egv1a1.EndpointFastPath},
				Disabled: []egv1a1.RuntimeFlag{egv1a1.EndpointSliceIndex},
			}},
		}
		oldSnapshot := &resource.ControllerResourcesContext{
			Resources: &resource.ControllerResources{},
			StoredAt:  oldSnapshotTime,
		}
		r.resources.GatewayAPIResources.Store(string(egv1a1.GatewayControllerName), oldSnapshot)
		r.resources.GatewayClassStatuses.Store(gcAKey, acceptedStatus(1))
		r.resources.GatewayClassStatuses.Store(gcDeletedKey, acceptedStatus(1))

		// First pass finishes reconcileGatewayClass for gc-a (storing generation 2) and then
		// fails in loadBackendEndpoints. Neither gc-deleted nor the prior snapshot may be dropped.
		_, err := r.Reconcile(t.Context(), reconcile.Request{})
		require.ErrorIs(t, err, transientErr)
		require.Equal(t, 1, endpointSliceListCalls)

		gotA, okA := r.resources.GatewayClassStatuses.Load(gcAKey)
		require.True(t, okA)
		require.Equal(t, int64(2), gotA.Conditions[0].ObservedGeneration)

		_, okDeleted := r.resources.GatewayClassStatuses.Load(gcDeletedKey)
		require.True(t, okDeleted)

		gotSnapshot, okSnapshot := r.resources.GatewayAPIResources.Load(string(egv1a1.GatewayControllerName))
		require.True(t, okSnapshot)
		require.Equal(t, oldSnapshotTime, gotSnapshot.StoredAt)
		require.Empty(t, *gotSnapshot.Resources)

		// Once EndpointSlice listing recovers, reconciliation publishes a new snapshot and
		// evicts only the deleted class.
		failEndpointSliceList = false
		_, err = r.Reconcile(t.Context(), reconcile.Request{})
		require.NoError(t, err)
		require.Equal(t, 2, endpointSliceListCalls)

		gotA, okA = r.resources.GatewayClassStatuses.Load(gcAKey)
		require.True(t, okA)
		require.Equal(t, int64(2), gotA.Conditions[0].ObservedGeneration)

		_, okDeleted = r.resources.GatewayClassStatuses.Load(gcDeletedKey)
		require.False(t, okDeleted)

		gotSnapshot, okSnapshot = r.resources.GatewayAPIResources.Load(string(egv1a1.GatewayControllerName))
		require.True(t, okSnapshot)
		require.True(t, gotSnapshot.StoredAt.After(oldSnapshotTime))
		require.Len(t, *gotSnapshot.Resources, 1)
	})

	t.Run("no managed GatewayClasses deletes stale statuses", func(t *testing.T) {
		fakeClient := fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			Build()

		r := &gatewayAPIReconciler{
			client:          fakeClient,
			log:             logging.DefaultLogger(io.Discard, egv1a1.LogLevelError),
			classController: egv1a1.GatewayControllerName,
			resources:       new(message.ProviderResources),
			mergeGateways:   sets.New[string](),
		}
		r.resources.GatewayClassStatuses.Store(gcDeletedKey, acceptedStatus(1))

		_, err := r.Reconcile(t.Context(), reconcile.Request{})
		require.NoError(t, err)

		_, okDeleted := r.resources.GatewayClassStatuses.Load(gcDeletedKey)
		require.False(t, okDeleted)
	})
}
