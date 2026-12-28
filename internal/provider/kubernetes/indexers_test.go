// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestEndpointSliceIndexFuncs(t *testing.T) {
	testCases := []struct {
		name                  string
		labels                map[string]string
		expectedService       []string
		expectedServiceImport []string
	}{
		{
			name: "service endpointslice",
			labels: map[string]string{
				discoveryv1.LabelServiceName: "backend",
			},
			expectedService: []string{"backend"},
		},
		{
			name: "serviceimport endpointslice",
			labels: map[string]string{
				mcsapiv1a1.LabelServiceName: "imported-backend",
			},
			expectedServiceImport: []string{"imported-backend"},
		},
		{
			name: "unlabeled endpointslice",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			endpointSlice := &discoveryv1.EndpointSlice{
				ObjectMeta: metav1.ObjectMeta{
					Labels: tc.labels,
				},
			}

			require.Equal(t, tc.expectedService, serviceEndpointSliceIndexFunc(endpointSlice))
			require.Equal(t, tc.expectedServiceImport, serviceImportEndpointSliceIndexFunc(endpointSlice))
		})
	}
}

func TestBackendGRPCRouteIndexFunc(t *testing.T) {
	testCases := []struct {
		name     string
		route    *gwapiv1.GRPCRoute
		expected []string
	}{
		{
			name: "no filters, single backend",
			route: &gwapiv1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "grpcroute-1",
					Namespace: "default",
				},
				Spec: gwapiv1.GRPCRouteSpec{
					Rules: []gwapiv1.GRPCRouteRule{
						{
							BackendRefs: []gwapiv1.GRPCBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "service-1",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
						},
					},
				},
			},
			expected: []string{"default/service-1"},
		},
		{
			name: "request mirror filter includes mirror backendRef",
			route: &gwapiv1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "grpcroute-mirror",
					Namespace: "default",
				},
				Spec: gwapiv1.GRPCRouteSpec{
					Rules: []gwapiv1.GRPCRouteRule{
						{
							BackendRefs: []gwapiv1.GRPCBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "service-1",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
							Filters: []gwapiv1.GRPCRouteFilter{
								{
									Type: gwapiv1.GRPCRouteFilterRequestMirror,
									RequestMirror: &gwapiv1.HTTPRequestMirrorFilter{
										BackendRef: gwapiv1.BackendObjectReference{
											Kind: new(gwapiv1.Kind("Service")),
											Name: "mirror-service",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
						},
					},
				},
			},
			expected: []string{"default/service-1", "default/mirror-service"},
		},
		{
			name: "mirror filter with cross-namespace backendRef",
			route: &gwapiv1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "grpcroute-cross-ns",
					Namespace: "default",
				},
				Spec: gwapiv1.GRPCRouteSpec{
					Rules: []gwapiv1.GRPCRouteRule{
						{
							BackendRefs: []gwapiv1.GRPCBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "service-1",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
							Filters: []gwapiv1.GRPCRouteFilter{
								{
									Type: gwapiv1.GRPCRouteFilterRequestMirror,
									RequestMirror: &gwapiv1.HTTPRequestMirrorFilter{
										BackendRef: gwapiv1.BackendObjectReference{
											Kind:      new(gwapiv1.Kind("Service")),
											Namespace: new(gwapiv1.Namespace("other-ns")),
											Name:      "mirror-service",
											Port:      new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
						},
					},
				},
			},
			expected: []string{"default/service-1", "other-ns/mirror-service"},
		},
		{
			name: "multiple mirror filters in same rule",
			route: &gwapiv1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "grpcroute-multi-mirror",
					Namespace: "default",
				},
				Spec: gwapiv1.GRPCRouteSpec{
					Rules: []gwapiv1.GRPCRouteRule{
						{
							BackendRefs: []gwapiv1.GRPCBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "service-1",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
							Filters: []gwapiv1.GRPCRouteFilter{
								{
									Type: gwapiv1.GRPCRouteFilterRequestMirror,
									RequestMirror: &gwapiv1.HTTPRequestMirrorFilter{
										BackendRef: gwapiv1.BackendObjectReference{
											Kind: new(gwapiv1.Kind("Service")),
											Name: "mirror-1",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
								{
									Type: gwapiv1.GRPCRouteFilterRequestMirror,
									RequestMirror: &gwapiv1.HTTPRequestMirrorFilter{
										BackendRef: gwapiv1.BackendObjectReference{
											Kind: new(gwapiv1.Kind("Service")),
											Name: "mirror-2",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
						},
					},
				},
			},
			expected: []string{"default/service-1", "default/mirror-1", "default/mirror-2"},
		},
		{
			name: "non-mirror filter is ignored",
			route: &gwapiv1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "grpcroute-header-filter",
					Namespace: "default",
				},
				Spec: gwapiv1.GRPCRouteSpec{
					Rules: []gwapiv1.GRPCRouteRule{
						{
							BackendRefs: []gwapiv1.GRPCBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "service-1",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
							Filters: []gwapiv1.GRPCRouteFilter{
								{
									Type: gwapiv1.GRPCRouteFilterRequestHeaderModifier,
									RequestHeaderModifier: &gwapiv1.HTTPHeaderFilter{
										Set: []gwapiv1.HTTPHeader{
											{Name: "x-custom", Value: "value"},
										},
									},
								},
							},
						},
					},
				},
			},
			expected: []string{"default/service-1"},
		},
		{
			name: "backend with Backend kind is indexed",
			route: &gwapiv1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "grpcroute-backend-kind",
					Namespace: "default",
				},
				Spec: gwapiv1.GRPCRouteSpec{
					Rules: []gwapiv1.GRPCRouteRule{
						{
							BackendRefs: []gwapiv1.GRPCBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Kind: new(gwapiv1.Kind(egv1a1.KindBackend)),
											Name: "backend-1",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
						},
					},
				},
			},
			expected: []string{"default/backend-1"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := backendGRPCRouteIndexFunc(tc.route)
			require.ElementsMatch(t, tc.expected, result)
		})
	}
}

func TestHTTPRouteFilterIndexFuncs(t *testing.T) {
	egFilter := &gwapiv1.LocalObjectReference{
		Group: gwapiv1.Group(egv1a1.GroupName),
		Kind:  gwapiv1.Kind(egv1a1.KindHTTPRouteFilter),
		Name:  "eg-filter",
	}
	// An extension resource with the same kind in another group must not be indexed.
	extFilter := &gwapiv1.LocalObjectReference{
		Group: "custom.example.io",
		Kind:  gwapiv1.Kind(egv1a1.KindHTTPRouteFilter),
		Name:  "ext-filter",
	}

	httpRoute := &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "httproute-1",
			Namespace: "default",
		},
		Spec: gwapiv1.HTTPRouteSpec{
			Rules: []gwapiv1.HTTPRouteRule{
				{
					Filters: []gwapiv1.HTTPRouteFilter{
						{Type: gwapiv1.HTTPRouteFilterExtensionRef, ExtensionRef: egFilter},
						{Type: gwapiv1.HTTPRouteFilterExtensionRef, ExtensionRef: extFilter},
					},
					BackendRefs: []gwapiv1.HTTPBackendRef{
						{
							Filters: []gwapiv1.HTTPRouteFilter{
								{Type: gwapiv1.HTTPRouteFilterExtensionRef, ExtensionRef: extFilter},
							},
						},
					},
				},
			},
		},
	}
	require.ElementsMatch(t, []string{"default/eg-filter"}, httpRouteFilterHTTPRouteIndexFunc(httpRoute))

	grpcRoute := &gwapiv1.GRPCRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "grpcroute-1",
			Namespace: "default",
		},
		Spec: gwapiv1.GRPCRouteSpec{
			Rules: []gwapiv1.GRPCRouteRule{
				{
					Filters: []gwapiv1.GRPCRouteFilter{
						{Type: gwapiv1.GRPCRouteFilterExtensionRef, ExtensionRef: egFilter},
						{Type: gwapiv1.GRPCRouteFilterExtensionRef, ExtensionRef: extFilter},
					},
				},
			},
		},
	}
	require.ElementsMatch(t, []string{"default/eg-filter"}, httpRouteFilterGRPCRouteIndexFunc(grpcRoute))
}

func TestGatewayTLSIndexFuncs(t *testing.T) {
	testCases := []struct {
		name                       string
		tls                        *gwapiv1.GatewayTLSConfig
		expectedSecrets            []string
		expectedConfigMaps         []string
		expectedClusterTrustBundle []string
	}{
		{
			name:            "no spec.tls",
			expectedSecrets: []string{"default/listener-cert"},
		},
		{
			name: "backend client certificate",
			tls: &gwapiv1.GatewayTLSConfig{
				Backend: &gwapiv1.GatewayBackendTLS{
					ClientCertificateRef: &gwapiv1.SecretObjectReference{
						Name: "client-cert",
					},
				},
			},
			expectedSecrets: []string{"default/listener-cert", "default/client-cert"},
		},
		{
			name: "backend client certificate in another namespace",
			tls: &gwapiv1.GatewayTLSConfig{
				Backend: &gwapiv1.GatewayBackendTLS{
					ClientCertificateRef: &gwapiv1.SecretObjectReference{
						Name:      "client-cert",
						Namespace: new(gwapiv1.Namespace("certs")),
					},
				},
			},
			expectedSecrets: []string{"default/listener-cert", "certs/client-cert"},
		},
		{
			name: "frontend default and per-port CA certificates",
			tls: &gwapiv1.GatewayTLSConfig{
				Frontend: &gwapiv1.FrontendTLSConfig{
					Default: gwapiv1.TLSConfig{
						Validation: &gwapiv1.FrontendTLSValidation{
							CACertificateRefs: []gwapiv1.ObjectReference{
								{Kind: "Secret", Name: "default-ca-secret"},
								{Kind: "ConfigMap", Name: "default-ca-cm"},
								{Group: "certificates.k8s.io", Kind: "ClusterTrustBundle", Name: "default-ctb"},
								{Group: "example.com", Kind: "Secret", Name: "not-core"},
							},
						},
					},
					PerPort: []gwapiv1.TLSPortConfig{
						{
							Port: 8443,
							TLS: gwapiv1.TLSConfig{
								Validation: &gwapiv1.FrontendTLSValidation{
									CACertificateRefs: []gwapiv1.ObjectReference{
										{Kind: "Secret", Name: "port-ca-secret", Namespace: new(gwapiv1.Namespace("certs"))},
										{Kind: "ConfigMap", Name: "port-ca-cm"},
									},
								},
							},
						},
						{
							Port: 9443,
						},
					},
				},
			},
			expectedSecrets:            []string{"default/listener-cert", "default/default-ca-secret", "certs/port-ca-secret"},
			expectedConfigMaps:         []string{"default/default-ca-cm", "default/port-ca-cm"},
			expectedClusterTrustBundle: []string{"default-ctb"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			gateway := &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "gateway",
					Namespace: "default",
				},
				Spec: gwapiv1.GatewaySpec{
					Listeners: []gwapiv1.Listener{
						{
							Name:     "https",
							Port:     443,
							Protocol: gwapiv1.HTTPSProtocolType,
							TLS: &gwapiv1.ListenerTLSConfig{
								Mode: new(gwapiv1.TLSModeTerminate),
								CertificateRefs: []gwapiv1.SecretObjectReference{
									{
										Kind: new(gwapiv1.Kind("Secret")),
										Name: "listener-cert",
									},
								},
							},
						},
					},
					TLS: tc.tls,
				},
			}

			require.Equal(t, tc.expectedSecrets, secretGatewayIndexFunc(gateway))
			require.Equal(t, tc.expectedConfigMaps, configMapGatewayIndexFunc(gateway))
			require.Equal(t, tc.expectedClusterTrustBundle, clusterTrustBundleGatewayIndexFunc(gateway))
		})
	}
}

// fakeIndexManager records the indexed kinds and rejects duplicate or uninstalled ones, like the manager's cache.
type fakeIndexManager struct {
	manager.Manager
	missing schema.GroupVersionKind
	indexed []schema.GroupVersionKind
}

func (m *fakeIndexManager) GetFieldIndexer() client.FieldIndexer { return m }

func (m *fakeIndexManager) IndexField(_ context.Context, obj client.Object, field string, _ client.IndexerFunc) error {
	gvk := obj.GetObjectKind().GroupVersionKind()
	if gvk == m.missing {
		return &meta.NoKindMatchError{GroupKind: gvk.GroupKind(), SearchedVersions: []string{gvk.Version}}
	}
	if slices.Contains(m.indexed, gvk) {
		return fmt.Errorf("indexer conflict: %s", field)
	}
	m.indexed = append(m.indexed, gvk)
	return nil
}

func TestAddExtServerPolicyIndexers(t *testing.T) {
	installed := schema.GroupVersionKind{Group: "gateway.example.io", Version: "v1alpha1", Kind: "Installed"}
	missing := schema.GroupVersionKind{Group: "gateway.example.io", Version: "v1alpha1", Kind: "Missing"}

	mgr := &fakeIndexManager{missing: missing}
	r := &gatewayAPIReconciler{
		log:               logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		extServerPolicies: []schema.GroupVersionKind{missing, installed, installed},
	}
	require.NoError(t, r.addExtServerPolicyIndexers(t.Context(), mgr))
	require.Equal(t, []schema.GroupVersionKind{installed}, mgr.indexed)
}
