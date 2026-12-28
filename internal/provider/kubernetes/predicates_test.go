// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/proxy"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/provider/kubernetes/test"
)

// TestGatewayClassHasMatchingController tests the hasMatchingController
// predicate function.
func TestGatewayClassHasMatchingController(t *testing.T) {
	testCases := []struct {
		name   string
		gc     *gwapiv1.GatewayClass
		client client.Client
		expect bool
	}{
		{
			name:   "matching controller name",
			gc:     test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
			expect: true,
		},
		{
			name:   "non-matching controller name",
			gc:     test.GetGatewayClass("test-gc", "not.configured/controller", nil),
			expect: false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController: egv1a1.GatewayControllerName,
		log:             logger,
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res := r.hasMatchingController(tc.gc)
			require.Equal(t, tc.expect, res)
		})
	}
}

func TestUnstructuredCommonPredicates(t *testing.T) {
	base := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "example.com/v1",
		"kind":       "ExtensionResource",
		"metadata": map[string]any{
			"name":      "resource",
			"namespace": "default",
		},
	}}

	testCases := []struct {
		name   string
		mutate func(*unstructured.Unstructured)
		expect bool
	}{
		{
			name: "generation changed",
			mutate: func(obj *unstructured.Unstructured) {
				obj.SetGeneration(1)
			},
			expect: true,
		},
		{
			name: "labels changed",
			mutate: func(obj *unstructured.Unstructured) {
				obj.SetLabels(map[string]string{"environment": "test"})
			},
			expect: true,
		},
		{
			name: "annotations changed",
			mutate: func(obj *unstructured.Unstructured) {
				obj.SetAnnotations(map[string]string{"example.com/config": "updated"})
			},
			expect: true,
		},
		{
			name: "status changed only",
			mutate: func(obj *unstructured.Unstructured) {
				obj.Object["status"] = map[string]any{"state": "ready"}
			},
			expect: false,
		},
	}

	predicates := commonPredicates[*unstructured.Unstructured]()
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			updated := base.DeepCopy()
			tc.mutate(updated)

			matched := false
			for _, p := range predicates {
				matched = matched || p.Update(event.TypedUpdateEvent[*unstructured.Unstructured]{
					ObjectOld: base,
					ObjectNew: updated,
				})
			}
			require.Equal(t, tc.expect, matched)
		})
	}
}

// TestGatewayClassHasMatchingNamespaceLabels tests the hasMatchingNamespaceLabels
// predicate function.
func TestGatewayClassHasMatchingNamespaceLabels(t *testing.T) {
	matchExpressions := func(key string, operator metav1.LabelSelectorOperator, values []string) []metav1.LabelSelectorRequirement {
		return []metav1.LabelSelectorRequirement{{
			Key:      key,
			Operator: operator,
			Values:   values,
		}}
	}
	ns := "namespace-1"
	testCases := []struct {
		name            string
		labels          map[string]string
		namespaceLabels string
		expect          bool
	}{
		{
			name:            "matching one label when namespace has one label",
			labels:          map[string]string{"label-1": ""},
			namespaceLabels: "label-1",
			expect:          true,
		},
		{
			name:            "matching one label when namespace has two labels",
			labels:          map[string]string{"label-1": ""},
			namespaceLabels: "label-2",
			expect:          false,
		},
		{
			name:            "namespace has less labels than the specified labels",
			labels:          map[string]string{"label-1": "", "label-2": ""},
			namespaceLabels: "label-1",
			expect:          true,
		},
	}

	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	for _, tc := range testCases {
		r := gatewayAPIReconciler{
			classController: egv1a1.GatewayControllerName,
			namespaceLabel:  &metav1.LabelSelector{MatchExpressions: matchExpressions(tc.namespaceLabels, metav1.LabelSelectorOpExists, []string{})},
			log:             logger,
			client: fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(&corev1.Namespace{
					TypeMeta: metav1.TypeMeta{
						Kind:       "Namespace",
						APIVersion: "v1",
					},
					ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: tc.labels},
				}).
				Build(),
		}
		t.Run(tc.name, func(t *testing.T) {
			sampleServiceBackendRef := test.GetServiceBackendRef(types.NamespacedName{Name: "service"}, 80)
			res := r.hasMatchingNamespaceLabels(
				test.GetHTTPRoute(types.NamespacedName{
					Namespace: ns,
					Name:      "httproute-test",
				}, "scheduled-status-test", sampleServiceBackendRef, ""))
			require.Equal(t, tc.expect, res)
		})
	}
}

func TestHasMatchingNamespaceLabelsControllerNamespaceBypass(t *testing.T) {
	controllerNamespace := "envoy-gateway-system"
	namespaceSelector := &metav1.LabelSelector{
		MatchLabels: map[string]string{"gateway": "enabled"},
	}

	r := gatewayAPIReconciler{
		namespace:      controllerNamespace,
		namespaceLabel: namespaceSelector,
		log:            logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client: fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: controllerNamespace},
			}).
			Build(),
	}

	gateway := test.GetGateway(types.NamespacedName{
		Namespace: controllerNamespace,
		Name:      "gateway",
	}, "gatewayclass", 80)
	require.False(t, r.hasMatchingNamespaceLabels(gateway))

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: controllerNamespace,
			Name:      "envoy-default-gateway",
		},
	}
	require.True(t, r.hasMatchingNamespaceLabels(svc))
}

// TestValidateGatewayForReconcile tests the validateGatewayForReconcile
// predicate function.
func TestValidateGatewayForReconcile(t *testing.T) {
	testCases := []struct {
		name    string
		configs []client.Object
		gateway *gwapiv1.Gateway
		expect  bool
	}{
		{
			name:    "references class with matching controller name",
			configs: []client.Object{test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil)},
			gateway: test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
			expect:  true,
		},
		{
			name:    "references class with non-matching controller name",
			configs: []client.Object{test.GetGatewayClass("test-gc", "not.configured/controller", nil)},
			gateway: test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
			expect:  false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController: egv1a1.GatewayControllerName,
		log:             logger,
	}

	for _, tc := range testCases {
		r.client = fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(tc.configs...).Build()
		t.Run(tc.name, func(t *testing.T) {
			res := r.validateGatewayForReconcile(tc.gateway)
			require.Equal(t, tc.expect, res)
		})
	}
}

func TestControlledGatewayPredicate(t *testing.T) {
	const (
		controlledClass      = "controlled"
		otherControlledClass = "other-controlled"
		foreignClass         = "foreign"
		otherForeignClass    = "other-foreign"
	)

	r := gatewayAPIReconciler{
		classController: egv1a1.GatewayControllerName,
		log:             logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client: fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(
			test.GetGatewayClass(controlledClass, egv1a1.GatewayControllerName, nil),
			test.GetGatewayClass(otherControlledClass, egv1a1.GatewayControllerName, nil),
			test.GetGatewayClass(foreignClass, "example.com/foreign", nil),
			test.GetGatewayClass(otherForeignClass, "example.com/foreign", nil),
		).Build(),
	}
	p := r.controlledGatewayPredicate()

	gateway := func(class string) *gwapiv1.Gateway {
		return test.GetGateway(types.NamespacedName{Namespace: "default", Name: "gw"}, class, 8080)
	}

	// An update must be seen when either the old or the new class is controlled by
	// this controller, otherwise a Gateway moved away from it is never cleaned up.
	updateCases := []struct {
		name     string
		oldClass string
		newClass string
		expect   bool
	}{
		{name: "stays on a controlled class", oldClass: controlledClass, newClass: controlledClass, expect: true},
		{name: "moves between controlled classes", oldClass: controlledClass, newClass: otherControlledClass, expect: true},
		{name: "moves from a foreign class to a controlled class", oldClass: foreignClass, newClass: controlledClass, expect: true},
		{name: "moves from a controlled class to a foreign class", oldClass: controlledClass, newClass: foreignClass, expect: true},
		{name: "moves from a controlled class to a missing class", oldClass: controlledClass, newClass: "missing", expect: true},
		{name: "stays on a foreign class", oldClass: foreignClass, newClass: foreignClass, expect: false},
		{name: "moves between foreign classes", oldClass: foreignClass, newClass: otherForeignClass, expect: false},
	}
	for _, tc := range updateCases {
		t.Run("update "+tc.name, func(t *testing.T) {
			got := p.Update(event.TypedUpdateEvent[*gwapiv1.Gateway]{
				ObjectOld: gateway(tc.oldClass),
				ObjectNew: gateway(tc.newClass),
			})
			require.Equal(t, tc.expect, got)
		})
	}

	// The other event types only carry one object, which must belong to this controller.
	for _, tc := range []struct {
		class  string
		expect bool
	}{
		{class: controlledClass, expect: true},
		{class: foreignClass, expect: false},
	} {
		t.Run("single-object events for class "+tc.class, func(t *testing.T) {
			require.Equal(t, tc.expect, p.Create(event.TypedCreateEvent[*gwapiv1.Gateway]{Object: gateway(tc.class)}))
			require.Equal(t, tc.expect, p.Delete(event.TypedDeleteEvent[*gwapiv1.Gateway]{Object: gateway(tc.class)}))
			require.Equal(t, tc.expect, p.Generic(event.TypedGenericEvent[*gwapiv1.Gateway]{Object: gateway(tc.class)}))
		})
	}
}

func TestFindOwningGateway(t *testing.T) {
	controllerName := gwapiv1.GatewayController("example.com/foo")
	otherControllerName := gwapiv1.GatewayController("example.com/bar")

	testCases := []struct {
		name    string
		configs []client.Object
		labels  map[string]string
		expect  *gwapiv1.Gateway
	}{
		{
			name: "returns Gateway when it belongs to this controller",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", controllerName, nil),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "test-gw"}, "test-gc", 8080),
			},
			labels: map[string]string{
				gatewayapi.OwningGatewayNameLabel:      "test-gw",
				gatewayapi.OwningGatewayNamespaceLabel: "default",
			},
			expect: test.GetGateway(types.NamespacedName{Namespace: "default", Name: "test-gw"}, "test-gc", 8080),
		},
		{
			name: "returns nil when Gateway belongs to different controller",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", otherControllerName, nil),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "test-gw"}, "test-gc", 8080),
			},
			labels: map[string]string{
				gatewayapi.OwningGatewayNameLabel:      "test-gw",
				gatewayapi.OwningGatewayNamespaceLabel: "default",
			},
			expect: nil,
		},
		{
			name:    "returns nil when Gateway name label is missing",
			configs: []client.Object{},
			labels: map[string]string{
				gatewayapi.OwningGatewayNamespaceLabel: "default",
			},
			expect: nil,
		},
		{
			name:    "returns nil when Gateway namespace label is missing",
			configs: []client.Object{},
			labels: map[string]string{
				gatewayapi.OwningGatewayNameLabel: "test-gw",
			},
			expect: nil,
		},
		{
			name:    "returns nil when Gateway does not exist",
			configs: []client.Object{},
			labels: map[string]string{
				gatewayapi.OwningGatewayNameLabel:      "non-existent",
				gatewayapi.OwningGatewayNamespaceLabel: "default",
			},
			expect: nil,
		},
	}

	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController: controllerName,
		log:             logger,
	}

	for _, tc := range testCases {
		r.client = fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(tc.configs...).Build()
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			res := r.findOwningGateway(ctx, tc.labels)
			if tc.expect == nil {
				require.Nil(t, res)
			} else {
				require.NotNil(t, res)
				require.Equal(t, tc.expect.Name, res.Name)
				require.Equal(t, tc.expect.Namespace, res.Namespace)
			}
		})
	}
}

func TestEnvoyServiceForGatewayIncludesControllerNamespace(t *testing.T) {
	ctx := context.Background()
	gatewayNamespace := "watched"
	controllerNamespace := "envoy-gateway-system"
	gatewayClassName := "gc-name"
	namespaceSelector := &metav1.LabelSelector{
		MatchLabels: map[string]string{"gateway": "enabled"},
	}
	gtw := test.GetGateway(types.NamespacedName{
		Namespace: gatewayNamespace,
		Name:      "gateway",
	}, gatewayClassName, 80)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: controllerNamespace,
			Name:      "envoy-default-gateway",
			Labels:    gatewayapi.OwnerLabels(gtw, false),
		},
	}

	baseClient := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(
			&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name:   gatewayNamespace,
					Labels: namespaceSelector.MatchLabels,
				},
			},
			&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{Name: controllerNamespace},
			},
			svc,
		).
		Build()
	r := &gatewayAPIReconciler{
		namespace:       controllerNamespace,
		classController: gwapiv1.GatewayController(egv1a1.GatewayControllerName),
		mergeGateways:   sets.New[string](),
	}

	r.client = newNamespaceSelectorClient(baseClient, namespaceSelector, "")
	got, err := r.envoyServiceForGateway(ctx, gtw)
	require.NoError(t, err)
	require.Nil(t, got)

	r.client = newNamespaceSelectorClient(baseClient, namespaceSelector, controllerNamespace)
	got, err = r.envoyServiceForGateway(ctx, gtw)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, svc.Name, got.Name)
	require.Equal(t, controllerNamespace, got.Namespace)
}

// TestValidateConfigMapForReconcile tests the validateConfigMapForReconcile
// predicate function.
func TestValidateConfigMapForReconcile(t *testing.T) {
	testCases := []struct {
		name string
		// btlsCRDAbsent simulates a cluster whose Gateway API CRD bundle doesn't
		// include BackendTLSPolicy, e.g. OpenShift's Ingress-Operator-managed set.
		btlsCRDAbsent bool
		configs       []client.Object
		configMap     client.Object
		expect        bool
	}{
		{
			name: "references Gateway spec.tls frontend default CA config map",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				getGatewayWithTLS("test-gc", frontendCATLSConfig(gwapiv1.ObjectReference{
					Kind: resource.KindConfigMap,
					Name: "ca-cm",
				})),
			},
			configMap: test.GetConfigMap(types.NamespacedName{Namespace: "default", Name: "ca-cm"}, nil, nil),
			expect:    true,
		},
		{
			name: "references Gateway spec.tls frontend per-port CA config map",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				getGatewayWithTLS("test-gc", perPortFrontendCATLSConfig(gwapiv1.ObjectReference{
					Kind: resource.KindConfigMap,
					Name: "ca-cm",
				})),
			},
			configMap: test.GetConfigMap(types.NamespacedName{Namespace: "default", Name: "ca-cm"}, nil, nil),
			expect:    true,
		},
		{
			name: "references Gateway spec.tls frontend CA config map of unmanaged gateway class",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", "not.configured/controller", nil),
				getGatewayWithTLS("test-gc", frontendCATLSConfig(gwapiv1.ObjectReference{
					Kind: resource.KindConfigMap,
					Name: "ca-cm",
				})),
			},
			configMap: test.GetConfigMap(types.NamespacedName{Namespace: "default", Name: "ca-cm"}, nil, nil),
			expect:    false,
		},
		{
			name: "references Backend TLS config map",
			configs: []client.Object{
				&egv1a1.Backend{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "static-backend",
						Namespace: "default",
					},
					Spec: egv1a1.BackendSpec{
						TLS: &egv1a1.BackendTLSSettings{
							CACertificateRefs: []gwapiv1.LocalObjectReference{
								{
									Kind: gwapiv1.Kind(resource.KindConfigMap),
									Name: gwapiv1.ObjectName("backend-ca"),
								},
							},
						},
					},
				},
			},
			configMap: test.GetConfigMap(types.NamespacedName{Namespace: "default", Name: "backend-ca"}, make(map[string]string), make(map[string]string)),
			expect:    true,
		},
		{
			name: "references EnvoyExtensionPolicy Lua config map",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
				&egv1a1.EnvoyExtensionPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "lua-cm",
						Namespace: "test",
					},
					Spec: egv1a1.EnvoyExtensionPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								{
									LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
										Kind: "Gateway",
										Name: "scheduled-status-test",
									},
								},
							},
						},
						Lua: []egv1a1.Lua{
							{
								Type: egv1a1.LuaValueTypeValueRef,
								ValueRef: &gwapiv1.LocalObjectReference{
									Kind:  gwapiv1.Kind("ConfigMap"),
									Name:  gwapiv1.ObjectName("lua"),
									Group: gwapiv1.Group("v1"),
								},
							},
						},
					},
				},
			},
			configMap: test.GetConfigMap(types.NamespacedName{Name: "lua", Namespace: "test"}, make(map[string]string), make(map[string]string)),
			expect:    true,
		},
		{
			name: "does not reference EnvoyExtensionPolicy Lua config map",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
				&egv1a1.EnvoyExtensionPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "lua-cm",
						Namespace: "test",
					},
					Spec: egv1a1.EnvoyExtensionPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								{
									LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
										Kind: "Gateway",
										Name: "scheduled-status-test",
									},
								},
							},
						},
						Lua: []egv1a1.Lua{
							{
								Type: egv1a1.LuaValueTypeValueRef,
								ValueRef: &gwapiv1.LocalObjectReference{
									Kind:  gwapiv1.Kind("ConfigMap"),
									Name:  gwapiv1.ObjectName("lua"),
									Group: gwapiv1.Group("v1"),
								},
							},
						},
					},
				},
			},
			configMap: test.GetConfigMap(types.NamespacedName{Name: "not-lua", Namespace: "test"}, make(map[string]string), make(map[string]string)),
			expect:    false,
		},
		{
			name: "references SecurityPolicy Ext Auth context extensions config map",
			configs: []client.Object{
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "ext-auth",
						Namespace: "test",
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
											Name: "context-extensions-cm",
										},
										Key: "foo",
									},
								},
							},
						},
					},
				},
			},
			configMap: test.GetConfigMap(types.NamespacedName{Name: "context-extensions-cm", Namespace: "test"}, nil, nil),
			expect:    true,
		},
		{
			name: "references BackendTLSPolicy CA config map",
			configs: []client.Object{
				&gwapiv1.BackendTLSPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "btls",
						Namespace: "default",
					},
					Spec: gwapiv1.BackendTLSPolicySpec{
						Validation: gwapiv1.BackendTLSPolicyValidation{
							CACertificateRefs: []gwapiv1.LocalObjectReference{
								{
									Kind: gwapiv1.Kind(resource.KindConfigMap),
									Name: gwapiv1.ObjectName("btls-ca"),
								},
							},
						},
					},
				},
			},
			configMap: test.GetConfigMap(types.NamespacedName{Namespace: "default", Name: "btls-ca"}, make(map[string]string), make(map[string]string)),
			expect:    true,
		},
		{
			name:          "references BackendTLSPolicy CA config map but BackendTLSPolicy CRD is absent",
			btlsCRDAbsent: true,
			configs: []client.Object{
				&gwapiv1.BackendTLSPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "btls",
						Namespace: "default",
					},
					Spec: gwapiv1.BackendTLSPolicySpec{
						Validation: gwapiv1.BackendTLSPolicyValidation{
							CACertificateRefs: []gwapiv1.LocalObjectReference{
								{
									Kind: gwapiv1.Kind(resource.KindConfigMap),
									Name: gwapiv1.ObjectName("btls-ca"),
								},
							},
						},
					},
				},
			},
			configMap: test.GetConfigMap(types.NamespacedName{Namespace: "default", Name: "btls-ca"}, make(map[string]string), make(map[string]string)),
			expect:    false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController:  egv1a1.GatewayControllerName,
		log:              logger,
		backendCRDExists: true,
		spCRDExists:      true,
		eepCRDExists:     true,
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				ExtensionAPIs: &egv1a1.ExtensionAPISettings{
					EnableBackend: true,
				},
			},
		},
	}

	for _, tc := range testCases {
		r.btlsCRDExists = !tc.btlsCRDAbsent
		r.client = fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(tc.configs...).
			WithIndex(&gwapiv1.Gateway{}, configMapGatewayIndex, configMapGatewayIndexFunc).
			WithIndex(&gwapiv1.BackendTLSPolicy{}, configMapBtlsIndex, configMapBtlsIndexFunc).
			WithIndex(&egv1a1.Backend{}, configMapBackendIndex, configMapBackendIndexFunc).
			WithIndex(&egv1a1.EnvoyExtensionPolicy{}, configMapEepIndex, configMapEepIndexFunc).
			WithIndex(&egv1a1.SecurityPolicy{}, configMapSecurityPolicyIndex, configMapSecurityPolicyIndexFunc).
			Build()
		t.Run(tc.name, func(t *testing.T) {
			res := r.validateConfigMapForReconcile(tc.configMap)
			require.Equal(t, tc.expect, res)
		})
	}
}

// TestValidateBackendTrafficPolicyForReconcileWithRedirectResponseOverride tests the validateBackendTrafficPolicyForReconcile
// predicate function with a redirect response override.
func TestValidateBackendTrafficPolicyForReconcileWithRedirectResponseOverride(t *testing.T) {
	btpWithRedirect := &egv1a1.BackendTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "response-override",
			Namespace: "envoy-gateway-system",
		},
		Spec: egv1a1.BackendTrafficPolicySpec{
			ResponseOverride: []*egv1a1.ResponseOverride{
				{
					Match: egv1a1.CustomResponseMatch{
						StatusCodes: []egv1a1.StatusCodeMatch{
							{
								Type: &[]egv1a1.StatusCodeValueType{egv1a1.StatusCodeValueTypeRange}[0],
								Range: &egv1a1.StatusCodeRange{
									Start: 500,
									End:   511,
								},
							},
						},
					},
					// Using redirect instead of response causes ro.Response to be nil
					Redirect: &egv1a1.CustomRedirect{
						Hostname:   &[]gwapiv1.PreciseHostname{"custom-errors.example.com"}[0],
						StatusCode: &[]int{302}[0],
						Scheme:     &[]string{"https"}[0],
					},
				},
			},
		},
	}
	result := configMapBtpIndexFunc(btpWithRedirect)
	require.Empty(t, result)
}

// TestValidateSecretForReconcile tests the validateSecretForReconcile
// predicate function.
// getGatewayWithTLS returns a Gateway in the default namespace with the given spec.tls.
func getGatewayWithTLS(gwclass string, tls *gwapiv1.GatewayTLSConfig) *gwapiv1.Gateway {
	gw := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "gateway-tls"}, gwclass, 8443)
	gw.Spec.TLS = tls
	return gw
}

func frontendCATLSConfig(refs ...gwapiv1.ObjectReference) *gwapiv1.GatewayTLSConfig {
	return &gwapiv1.GatewayTLSConfig{
		Frontend: &gwapiv1.FrontendTLSConfig{
			Default: gwapiv1.TLSConfig{
				Validation: &gwapiv1.FrontendTLSValidation{
					CACertificateRefs: refs,
				},
			},
		},
	}
}

func perPortFrontendCATLSConfig(refs ...gwapiv1.ObjectReference) *gwapiv1.GatewayTLSConfig {
	return &gwapiv1.GatewayTLSConfig{
		Frontend: &gwapiv1.FrontendTLSConfig{
			PerPort: []gwapiv1.TLSPortConfig{
				{
					Port: 8443,
					TLS: gwapiv1.TLSConfig{
						Validation: &gwapiv1.FrontendTLSValidation{
							CACertificateRefs: refs,
						},
					},
				},
			},
		},
	}
}

func TestValidateSecretForReconcile(t *testing.T) {
	mtlsEnabledEnvoyProxyConfig := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "default",
			Name:      "mtls-settings",
		},
		Spec: egv1a1.EnvoyProxySpec{
			BackendTLS: &egv1a1.BackendTLSConfig{
				ClientCertificateRef: &gwapiv1.SecretObjectReference{
					Kind: gatewayapi.KindPtr("Secret"),
					Name: "client-tls-certificate",
				},
				TLSSettings: egv1a1.TLSSettings{},
			},
		},
	}
	testCases := []struct {
		name    string
		configs []client.Object
		secret  *corev1.Secret
		expect  bool
	}{
		{
			name: "backend references TLS secret",
			configs: []client.Object{
				&egv1a1.Backend{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "secure-backend",
					},
					Spec: egv1a1.BackendSpec{
						TLS: &egv1a1.BackendTLSSettings{
							CACertificateRefs: []gwapiv1.LocalObjectReference{
								{
									Kind: gwapiv1.Kind(resource.KindSecret),
									Name: gwapiv1.ObjectName("backend-ca-secret"),
								},
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "backend-ca-secret"}),
			expect: true,
		},
		{
			name: "envoy proxy references a secret",
			configs: []client.Object{
				test.GetGatewayClass("test-secret-ref", egv1a1.GatewayControllerName, &test.GroupKindNamespacedName{
					Group:     gwapiv1.Group(mtlsEnabledEnvoyProxyConfig.GroupVersionKind().Group),
					Kind:      gwapiv1.Kind(mtlsEnabledEnvoyProxyConfig.Kind),
					Namespace: gwapiv1.Namespace(mtlsEnabledEnvoyProxyConfig.Namespace),
					Name:      gwapiv1.ObjectName(mtlsEnabledEnvoyProxyConfig.Name),
				}),
				test.GetSecret(types.NamespacedName{Namespace: mtlsEnabledEnvoyProxyConfig.Namespace, Name: "client-tls-certificate"}),
				mtlsEnabledEnvoyProxyConfig,
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: mtlsEnabledEnvoyProxyConfig.Namespace, Name: "client-tls-certificate"}),
			expect: true,
		},
		{
			name: "references valid gateway",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetSecureGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", test.GroupKindNamespacedName{
					Kind: resource.KindSecret,
					Name: "secret",
				}),
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: true,
		},
		{
			name: "references invalid gateway",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", "not.configured/controller", nil),
				test.GetSecureGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", test.GroupKindNamespacedName{
					Kind: resource.KindSecret,
					Name: "secret",
				}),
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: false,
		},
		{
			name: "references gateway spec.tls backend client certificate",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				getGatewayWithTLS("test-gc", &gwapiv1.GatewayTLSConfig{
					Backend: &gwapiv1.GatewayBackendTLS{
						ClientCertificateRef: &gwapiv1.SecretObjectReference{
							Name: "client-cert",
						},
					},
				}),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "client-cert"}),
			expect: true,
		},
		{
			name: "references gateway spec.tls backend client certificate of unmanaged gateway class",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", "not.configured/controller", nil),
				getGatewayWithTLS("test-gc", &gwapiv1.GatewayTLSConfig{
					Backend: &gwapiv1.GatewayBackendTLS{
						ClientCertificateRef: &gwapiv1.SecretObjectReference{
							Name: "client-cert",
						},
					},
				}),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "client-cert"}),
			expect: false,
		},
		{
			name: "references gateway spec.tls frontend default CA certificate",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				getGatewayWithTLS("test-gc", frontendCATLSConfig(gwapiv1.ObjectReference{
					Kind: resource.KindSecret,
					Name: "ca-secret",
				})),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "ca-secret"}),
			expect: true,
		},
		{
			name: "references gateway spec.tls frontend per-port CA certificate",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				getGatewayWithTLS("test-gc", perPortFrontendCATLSConfig(gwapiv1.ObjectReference{
					Kind: resource.KindSecret,
					Name: "ca-secret",
				})),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "ca-secret"}),
			expect: true,
		},
		{
			name: "references SecurityPolicy OIDC",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "oidc",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						OIDC: &egv1a1.OIDC{
							Provider: egv1a1.OIDCProvider{
								Issuer:                "https://accounts.google.com",
								AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
								TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
							},
							ClientID: new("client-id"),
							ClientSecret: gwapiv1.SecretObjectReference{
								Name: "secret",
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: true,
		},
		{
			name: "references SecurityPolicy APIKey Auth",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "apikey-auth",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						APIKeyAuth: &egv1a1.APIKeyAuth{
							CredentialRefs: []gwapiv1.SecretObjectReference{
								{
									Name: "secret",
								},
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: true,
		},
		{
			name: "references SecurityPolicy Basic Auth",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "basic-auth",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						BasicAuth: &egv1a1.BasicAuth{
							Users: gwapiv1.SecretObjectReference{
								Name: "secret",
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: true,
		},
		{
			name: "references SecurityPolicy Ext Auth context extensions",
			configs: []client.Object{
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ext-auth",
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
											Name: "secret",
										},
										Key: "foo",
									},
								},
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: true,
		},
		{
			name: "secret is not referenced by any EG CRs",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: false,
		},
		{
			name: "references EnvoyExtensionPolicy Wasm OCI Image",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Name: "scheduled-status-test"}, "test-gc", 8080),
				&egv1a1.EnvoyExtensionPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "wasm-oci",
					},
					Spec: egv1a1.EnvoyExtensionPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								{
									LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
										Kind: "Gateway",
										Name: "scheduled-status-test",
									},
								},
							},
						},
						Wasm: []egv1a1.Wasm{
							{
								Name:   new("wasm-filter"),
								RootID: new("my_root_id"),
								Code: &egv1a1.WasmCodeSource{
									Type: egv1a1.ImageWasmCodeSourceType,
									Image: &egv1a1.ImageWasmCodeSource{
										URL: "https://example.com/testwasm:v1.0.0",
										PullSecretRef: &gwapiv1.SecretObjectReference{
											Name: "secret",
										},
									},
								},
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Name: "secret"}),
			expect: true,
		},
		{
			name: "backend client tls secret",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				&egv1a1.Backend{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "backend",
						Namespace: "default",
					},
					Spec: egv1a1.BackendSpec{
						Endpoints: []egv1a1.BackendEndpoint{{
							IP: &egv1a1.IPEndpoint{Address: "1.1.1.1", Port: 80},
						}},
						TLS: &egv1a1.BackendTLSSettings{
							BackendTLSConfig: &egv1a1.BackendTLSConfig{
								ClientCertificateRef: &gwapiv1.SecretObjectReference{
									Name: "secret",
								},
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "secret"}),
			expect: true,
		},
		{
			name: "backend ca certificate secret",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				&egv1a1.Backend{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "backend",
						Namespace: "default",
					},
					Spec: egv1a1.BackendSpec{
						Endpoints: []egv1a1.BackendEndpoint{{
							IP: &egv1a1.IPEndpoint{Address: "1.1.1.1", Port: 80},
						}},
						TLS: &egv1a1.BackendTLSSettings{
							CACertificateRefs: []gwapiv1.LocalObjectReference{{
								Kind: resource.KindSecret,
								Name: "secret",
							}},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "secret"}),
			expect: true,
		},
		{
			name: "references HTTPRouteFilter credential injection secret",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				&egv1a1.HTTPRouteFilter{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "credential-injection",
					},
					Spec: egv1a1.HTTPRouteFilterSpec{
						CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
							Credential: egv1a1.InjectedCredential{
								ValueRef: gwapiv1.SecretObjectReference{
									Name: "secret",
								},
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "secret"}),
			expect: true,
		},
		{
			name: "secret not referenced by any HTTPRouteFilter",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				&egv1a1.HTTPRouteFilter{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "credential-injection",
					},
					Spec: egv1a1.HTTPRouteFilterSpec{
						CredentialInjection: &egv1a1.HTTPCredentialInjectionFilter{
							Credential: egv1a1.InjectedCredential{
								ValueRef: gwapiv1.SecretObjectReference{
									Name: "secret",
								},
							},
						},
					},
				},
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "unrelated-secret"}),
			expect: false,
		},
		{
			name: "references ListenerSet TLS certificate",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "parent-gw"}, "test-gc", 8080),
				func() *gwapiv1.ListenerSet {
					ls := test.GetListenerSet(
						types.NamespacedName{Namespace: "default", Name: "tls-ls"},
						types.NamespacedName{Namespace: "default", Name: "parent-gw"},
						443,
					)
					secretKind := gwapiv1.Kind(resource.KindSecret)
					mode := gwapiv1.TLSModeTerminate
					ls.Spec.Listeners[0].Protocol = gwapiv1.HTTPSProtocolType
					ls.Spec.Listeners[0].TLS = &gwapiv1.ListenerTLSConfig{
						Mode: &mode,
						CertificateRefs: []gwapiv1.SecretObjectReference{{
							Kind: &secretKind,
							Name: "ls-tls-secret",
						}},
					}
					return ls
				}(),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "ls-tls-secret"}),
			expect: true,
		},
		{
			name: "ListenerSet exists but secret is unrelated",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "parent-gw"}, "test-gc", 8080),
				func() *gwapiv1.ListenerSet {
					ls := test.GetListenerSet(
						types.NamespacedName{Namespace: "default", Name: "tls-ls"},
						types.NamespacedName{Namespace: "default", Name: "parent-gw"},
						443,
					)
					secretKind := gwapiv1.Kind(resource.KindSecret)
					mode := gwapiv1.TLSModeTerminate
					ls.Spec.Listeners[0].Protocol = gwapiv1.HTTPSProtocolType
					ls.Spec.Listeners[0].TLS = &gwapiv1.ListenerTLSConfig{
						Mode: &mode,
						CertificateRefs: []gwapiv1.SecretObjectReference{{
							Kind: &secretKind,
							Name: "ls-tls-secret",
						}},
					}
					return ls
				}(),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "unrelated-secret"}),
			expect: false,
		},
		{
			name: "ListenerSet references secret but parent gateway has invalid controller",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", "not.configured/controller", nil),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "parent-gw"}, "test-gc", 8080),
				func() *gwapiv1.ListenerSet {
					ls := test.GetListenerSet(
						types.NamespacedName{Namespace: "default", Name: "tls-ls"},
						types.NamespacedName{Namespace: "default", Name: "parent-gw"},
						443,
					)
					secretKind := gwapiv1.Kind(resource.KindSecret)
					mode := gwapiv1.TLSModeTerminate
					ls.Spec.Listeners[0].Protocol = gwapiv1.HTTPSProtocolType
					ls.Spec.Listeners[0].TLS = &gwapiv1.ListenerTLSConfig{
						Mode: &mode,
						CertificateRefs: []gwapiv1.SecretObjectReference{{
							Kind: &secretKind,
							Name: "ls-tls-secret",
						}},
					}
					return ls
				}(),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "ls-tls-secret"}),
			expect: false,
		},
		{
			// One unmanaged parent must not hide another ListenerSet whose parent is managed.
			name: "mixed ListenerSet parents: one invalid controller, one managed",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGatewayClass("other-gc", "not.configured/controller", nil),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "good-gw"}, "test-gc", 8080),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "bad-gw"}, "other-gc", 8080),
				func() *gwapiv1.ListenerSet {
					ls := test.GetListenerSet(
						types.NamespacedName{Namespace: "default", Name: "bad-ls"},
						types.NamespacedName{Namespace: "default", Name: "bad-gw"},
						443,
					)
					secretKind := gwapiv1.Kind(resource.KindSecret)
					mode := gwapiv1.TLSModeTerminate
					ls.Spec.Listeners[0].Protocol = gwapiv1.HTTPSProtocolType
					ls.Spec.Listeners[0].TLS = &gwapiv1.ListenerTLSConfig{
						Mode: &mode,
						CertificateRefs: []gwapiv1.SecretObjectReference{{
							Kind: &secretKind,
							Name: "shared-ls-tls",
						}},
					}
					return ls
				}(),
				func() *gwapiv1.ListenerSet {
					ls := test.GetListenerSet(
						types.NamespacedName{Namespace: "default", Name: "good-ls"},
						types.NamespacedName{Namespace: "default", Name: "good-gw"},
						443,
					)
					secretKind := gwapiv1.Kind(resource.KindSecret)
					mode := gwapiv1.TLSModeTerminate
					ls.Spec.Listeners[0].Protocol = gwapiv1.HTTPSProtocolType
					ls.Spec.Listeners[0].TLS = &gwapiv1.ListenerTLSConfig{
						Mode: &mode,
						CertificateRefs: []gwapiv1.SecretObjectReference{{
							Kind: &secretKind,
							Name: "shared-ls-tls",
						}},
					}
					return ls
				}(),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "shared-ls-tls"}),
			expect: true,
		},
		{
			name: "mixed Gateways referencing secret: one invalid controller, one managed",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGatewayClass("other-gc", "not.configured/controller", nil),
				func() *gwapiv1.Gateway {
					gw := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "bad-gw"}, "other-gc", 443)
					secretKind := gwapiv1.Kind(resource.KindSecret)
					mode := gwapiv1.TLSModeTerminate
					gw.Spec.Listeners[0].Protocol = gwapiv1.HTTPSProtocolType
					gw.Spec.Listeners[0].TLS = &gwapiv1.ListenerTLSConfig{
						Mode: &mode,
						CertificateRefs: []gwapiv1.SecretObjectReference{{
							Kind: &secretKind,
							Name: "shared-gw-tls",
						}},
					}
					return gw
				}(),
				func() *gwapiv1.Gateway {
					gw := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "good-gw"}, "test-gc", 443)
					secretKind := gwapiv1.Kind(resource.KindSecret)
					mode := gwapiv1.TLSModeTerminate
					gw.Spec.Listeners[0].Protocol = gwapiv1.HTTPSProtocolType
					gw.Spec.Listeners[0].TLS = &gwapiv1.ListenerTLSConfig{
						Mode: &mode,
						CertificateRefs: []gwapiv1.SecretObjectReference{{
							Kind: &secretKind,
							Name: "shared-gw-tls",
						}},
					}
					return gw
				}(),
			},
			secret: test.GetSecret(types.NamespacedName{Namespace: "default", Name: "shared-gw-tls"}),
			expect: true,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController:      egv1a1.GatewayControllerName,
		log:                  logger,
		backendCRDExists:     true,
		spCRDExists:          true,
		epCRDExists:          true,
		eepCRDExists:         true,
		hrfCRDExists:         true,
		listenerSetCRDExists: true,
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				ExtensionAPIs: &egv1a1.ExtensionAPISettings{
					EnableBackend: true,
				},
			},
		},
	}

	for _, tc := range testCases {
		r.client = fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(tc.configs...).
			WithIndex(&gwapiv1.Gateway{}, secretGatewayIndex, secretGatewayIndexFunc).
			WithIndex(&gwapiv1.ListenerSet{}, secretListenerSetIndex, secretListenerSetIndexFunc).
			WithIndex(&egv1a1.SecurityPolicy{}, secretSecurityPolicyIndex, secretSecurityPolicyIndexFunc).
			WithIndex(&egv1a1.EnvoyProxy{}, secretEnvoyProxyIndex, secretEnvoyProxyIndexFunc).
			WithIndex(&egv1a1.EnvoyExtensionPolicy{}, secretEnvoyExtensionPolicyIndex, secretEnvoyExtensionPolicyIndexFunc).
			WithIndex(&egv1a1.Backend{}, secretBackendIndex, secretBackendIndexFunc).
			WithIndex(&egv1a1.HTTPRouteFilter{}, secretHTTPRouteFilterIndex, secretRouteFilterIndexFunc).
			Build()
		t.Run(tc.name, func(t *testing.T) {
			res := r.validateSecretForReconcile(tc.secret)
			require.Equal(t, tc.expect, res)
		})
	}
}

// TestValidateEndpointSliceForReconcile tests the validateEndpointSliceForReconcile
// predicate function.
func TestValidateEndpointSliceForReconcile(t *testing.T) {
	sampleGatewayClass := test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil)
	sampleGateway := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "scheduled-status-test"}, "test-gc", 8080)
	sampleServiceBackendRef := test.GetServiceBackendRef(types.NamespacedName{Name: "service"}, 80)
	sampleServiceImportBackendRef := test.GetServiceImportBackendRef(types.NamespacedName{Name: "imported-service"}, 80)
	// MCS implementations such as Cilium ClusterMesh label a ServiceImport's
	// EndpointSlices with both the derived Service and the ServiceImport name.
	dualLabelledEndpointSlice := test.GetEndpointSlice(types.NamespacedName{Name: "endpointslice"}, "derived-service", false)
	dualLabelledEndpointSlice.Labels[mcsapiv1a1.LabelServiceName] = "imported-service"

	testCases := []struct {
		name          string
		configs       []client.Object
		endpointSlice client.Object
		namespace     string
		envoyGateway  *egv1a1.EnvoyGateway
		expect        bool
	}{
		{
			name: "route service but no routes exist",
			configs: []client.Object{
				sampleGatewayClass,
				sampleGateway,
			},
			endpointSlice: test.GetEndpointSlice(types.NamespacedName{Name: "endpointslice"}, "service", false),
			expect:        false,
		},
		{
			name: "http route service routes exist, but endpointslice is associated with another service",
			configs: []client.Object{
				sampleGatewayClass,
				sampleGateway,
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", sampleServiceBackendRef, ""),
			},
			endpointSlice: test.GetEndpointSlice(types.NamespacedName{Name: "endpointslice"}, "other-service", false),
			expect:        false,
		},
		{
			name: "http route service routes exist",
			configs: []client.Object{
				sampleGatewayClass,
				sampleGateway,
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", sampleServiceBackendRef, ""),
			},
			endpointSlice: test.GetEndpointSlice(types.NamespacedName{Name: "endpointslice"}, "service", false),
			expect:        true,
		},
		{
			name: "http route serviceimport routes exist",
			configs: []client.Object{
				sampleGatewayClass,
				sampleGateway,
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", sampleServiceImportBackendRef, ""),
			},
			endpointSlice: test.GetEndpointSlice(types.NamespacedName{Name: "endpointslice"}, "imported-service", true),
			expect:        true,
		},
		{
			name: "endpointslice labelled with both names, route references the Service",
			configs: []client.Object{
				sampleGatewayClass,
				sampleGateway,
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", test.GetServiceBackendRef(types.NamespacedName{Name: "derived-service"}, 80), ""),
			},
			endpointSlice: dualLabelledEndpointSlice,
			expect:        true,
		},
		{
			name: "endpointslice labelled with both names, route references the ServiceImport",
			configs: []client.Object{
				sampleGatewayClass,
				sampleGateway,
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", sampleServiceImportBackendRef, ""),
			},
			endpointSlice: dualLabelledEndpointSlice,
			expect:        true,
		},
		{
			name: "mirrored backend route exists",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				&gwapiv1.HTTPRoute{
					ObjectMeta: metav1.ObjectMeta{
						Name: "httproute-test",
					},
					Spec: gwapiv1.HTTPRouteSpec{
						CommonRouteSpec: gwapiv1.CommonRouteSpec{
							ParentRefs: []gwapiv1.ParentReference{
								{Name: gwapiv1.ObjectName("scheduled-status-test")},
							},
						},
						Rules: []gwapiv1.HTTPRouteRule{
							{
								BackendRefs: []gwapiv1.HTTPBackendRef{
									{
										BackendRef: gwapiv1.BackendRef{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: gwapiv1.ObjectName("service"),
												Port: new(gwapiv1.PortNumber(80)),
											},
										},
									},
								},
								Filters: []gwapiv1.HTTPRouteFilter{
									{
										Type: gwapiv1.HTTPRouteFilterRequestMirror,
										RequestMirror: &gwapiv1.HTTPRequestMirrorFilter{
											BackendRef: gwapiv1.BackendObjectReference{
												Name: "mirror-service",
												Port: new(gwapiv1.PortNumber(80)),
											},
										},
									},
								},
							},
						},
					},
				},
			},
			endpointSlice: test.GetEndpointSlice(types.NamespacedName{Name: "endpointslice"}, "mirror-service", false),
			expect:        true,
		},
		{
			name:         "rate limit service endpointslice with global rate limit enabled",
			namespace:    "envoy-gateway-system",
			envoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RateLimit: &egv1a1.RateLimit{}}},
			endpointSlice: test.GetEndpointSlice(
				types.NamespacedName{Namespace: "envoy-gateway-system", Name: "envoy-ratelimit-abcde"}, rateLimitServiceName, false),
			expect: true,
		},
		{
			name:      "rate limit service endpointslice but global rate limit disabled",
			namespace: "envoy-gateway-system",
			endpointSlice: test.GetEndpointSlice(
				types.NamespacedName{Namespace: "envoy-gateway-system", Name: "envoy-ratelimit-abcde"}, rateLimitServiceName, false),
			expect: false,
		},
		{
			name:         "endpointslice for an unrelated service named envoy-ratelimit in another namespace",
			namespace:    "envoy-gateway-system",
			envoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RateLimit: &egv1a1.RateLimit{}}},
			endpointSlice: test.GetEndpointSlice(
				types.NamespacedName{Namespace: "other-namespace", Name: "envoy-ratelimit-abcde"}, rateLimitServiceName, false),
			expect: false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController: egv1a1.GatewayControllerName,
		log:             logger,
	}

	for _, tc := range testCases {
		r.namespace = tc.namespace
		r.envoyGateway = tc.envoyGateway
		r.client = fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(tc.configs...).
			WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
			WithIndex(&gwapiv1.GRPCRoute{}, backendGRPCRouteIndex, backendGRPCRouteIndexFunc).
			WithIndex(&gwapiv1.TLSRoute{}, backendTLSRouteIndex, backendTLSRouteIndexFunc).
			WithIndex(&gwapiv1.TCPRoute{}, backendTCPRouteIndex, backendTCPRouteIndexFunc).
			WithIndex(&gwapiv1.UDPRoute{}, backendUDPRouteIndex, backendUDPRouteIndexFunc).
			Build()
		t.Run(tc.name, func(t *testing.T) {
			res := r.validateEndpointSliceForReconcile(tc.endpointSlice)
			require.Equal(t, tc.expect, res)
		})
	}
}

// TestEndpointSliceBackendPredicate tests that moving an EndpointSlice between
// backends is reconciled if either the old or the new backend is referenced.
func TestEndpointSliceBackendPredicate(t *testing.T) {
	r := gatewayAPIReconciler{
		classController: egv1a1.GatewayControllerName,
		log:             logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		client: fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetGateway(types.NamespacedName{Namespace: "default", Name: "scheduled-status-test"}, "test-gc", 8080),
				test.GetHTTPRoute(types.NamespacedName{Name: "service-route"}, "scheduled-status-test",
					test.GetServiceBackendRef(types.NamespacedName{Name: "service"}, 80), ""),
				test.GetHTTPRoute(types.NamespacedName{Name: "service-import-route"}, "scheduled-status-test",
					test.GetServiceImportBackendRef(types.NamespacedName{Name: "imported-service"}, 80), ""),
			).
			WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
			Build(),
	}
	p := r.endpointSliceBackendPredicate()

	slice := func(labels map[string]string) *discoveryv1.EndpointSlice {
		return &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{Name: "endpointslice", Labels: labels},
		}
	}
	referenced := slice(map[string]string{discoveryv1.LabelServiceName: "service"})
	referencedImport := slice(map[string]string{mcsapiv1a1.LabelServiceName: "imported-service"})
	unreferenced := slice(map[string]string{discoveryv1.LabelServiceName: "other-service"})
	unreferencedImport := slice(map[string]string{mcsapiv1a1.LabelServiceName: "other-imported-service"})
	detached := slice(nil)

	updateCases := []struct {
		name     string
		oldSlice *discoveryv1.EndpointSlice
		newSlice *discoveryv1.EndpointSlice
		expect   bool
	}{
		{name: "stays on a referenced service", oldSlice: referenced, newSlice: referenced, expect: true},
		{name: "moved to a referenced service", oldSlice: unreferenced, newSlice: referenced, expect: true},
		{name: "moved away from a referenced service", oldSlice: referenced, newSlice: unreferenced, expect: true},
		{name: "detached from a referenced service", oldSlice: referenced, newSlice: detached, expect: true},
		{name: "moved away from a referenced service import", oldSlice: referencedImport, newSlice: unreferencedImport, expect: true},
		{name: "detached from a referenced service import", oldSlice: referencedImport, newSlice: detached, expect: true},
		{name: "stays on an unreferenced service", oldSlice: unreferenced, newSlice: unreferenced, expect: false},
		{name: "detached from an unreferenced service", oldSlice: unreferenced, newSlice: detached, expect: false},
	}
	for _, tc := range updateCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expect, p.Update(event.TypedUpdateEvent[*discoveryv1.EndpointSlice]{
				ObjectOld: tc.oldSlice,
				ObjectNew: tc.newSlice,
			}))
		})
	}

	t.Run("create and delete", func(t *testing.T) {
		require.True(t, p.Create(event.TypedCreateEvent[*discoveryv1.EndpointSlice]{Object: referenced}))
		require.False(t, p.Create(event.TypedCreateEvent[*discoveryv1.EndpointSlice]{Object: unreferenced}))
		require.True(t, p.Delete(event.TypedDeleteEvent[*discoveryv1.EndpointSlice]{Object: referenced}))
		require.False(t, p.Delete(event.TypedDeleteEvent[*discoveryv1.EndpointSlice]{Object: unreferenced}))
	})
}

// TestValidateServiceForReconcile tests the validateServiceForReconcile
// predicate function.
func TestValidateServiceImportForReconcile(t *testing.T) {
	backendRef := test.GetServiceImportBackendRef(types.NamespacedName{Name: "resolver"}, 8080)
	policy := &egv1a1.EnvoyExtensionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "extension", Namespace: "default"},
		Spec: egv1a1.EnvoyExtensionPolicySpec{Backends: []egv1a1.ExtensionBackend{
			{Name: "resolver", BackendRef: backendRef},
		}},
	}
	remotePolicy := policy.DeepCopy()
	remotePolicy.Spec.Backends[0].BackendRef.Namespace = new(gwapiv1.Namespace("other"))
	route := test.GetHTTPRoute(types.NamespacedName{Name: "app", Namespace: "default"}, "gateway", backendRef, "")
	securityPolicy := &egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "ext-auth", Namespace: "default"},
		Spec: egv1a1.SecurityPolicySpec{ExtAuth: &egv1a1.ExtAuth{
			GRPC: &egv1a1.GRPCExtAuthService{BackendCluster: egv1a1.BackendCluster{
				BackendRefs: []egv1a1.BackendRef{{BackendObjectReference: backendRef}},
			}},
		}},
	}

	testCases := []struct {
		name         string
		namespace    string
		configs      []client.Object
		eepCRDExists bool
		spCRDExists  bool
		expect       bool
	}{
		{
			name: "extension backend in the policy namespace", namespace: "default",
			configs: []client.Object{policy}, eepCRDExists: true, expect: true,
		},
		{
			name: "extension backend in another namespace", namespace: "other",
			configs: []client.Object{remotePolicy}, eepCRDExists: true, expect: true,
		},
		{
			name: "same name in an unrelated namespace", namespace: "other",
			configs: []client.Object{policy}, eepCRDExists: true,
		},
		{
			name: "extension policy CRD absent", namespace: "default",
			configs: []client.Object{policy},
		},
		{
			name: "route backend without an extension policy", namespace: "default",
			configs: []client.Object{route}, expect: true,
		},
		{
			name: "security policy ExtAuth backend", namespace: "default",
			configs: []client.Object{securityPolicy}, spCRDExists: true, expect: true,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := gatewayAPIReconciler{
				log:          logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				eepCRDExists: tc.eepCRDExists,
				spCRDExists:  tc.spCRDExists,
				client: fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithObjects(tc.configs...).
					WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
					WithIndex(&egv1a1.EnvoyExtensionPolicy{}, backendEnvoyExtensionPolicyIndex, backendEnvoyExtensionPolicyIndexFunc).
					WithIndex(&egv1a1.SecurityPolicy{}, backendSecurityPolicyIndex, backendSecurityPolicyIndexFunc).
					Build(),
			}
			serviceImport := &mcsapiv1a1.ServiceImport{
				ObjectMeta: metav1.ObjectMeta{Name: "resolver", Namespace: tc.namespace},
			}
			require.Equal(t, tc.expect, r.validateServiceImportForReconcile(serviceImport))
		})
	}
}

func TestValidateBackendForReconcileEnvoyProxyTelemetry(t *testing.T) {
	backendRefs := func(name string) egv1a1.BackendCluster {
		return egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{{
			BackendObjectReference: gwapiv1.BackendObjectReference{
				Group: new(gwapiv1.Group(egv1a1.GroupName)),
				Kind:  new(gwapiv1.Kind(egv1a1.KindBackend)),
				Name:  gwapiv1.ObjectName(name),
				Port:  new(gwapiv1.PortNumber(4317)),
			},
		}}}
	}
	envoyProxy := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{Name: "telemetry", Namespace: "default"},
		Spec: egv1a1.EnvoyProxySpec{
			Telemetry: &egv1a1.ProxyTelemetry{
				AccessLog: &egv1a1.ProxyAccessLog{
					Settings: []egv1a1.ProxyAccessLogSetting{{
						Sinks: []egv1a1.ProxyAccessLogSink{{
							Type:          egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
							OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{BackendCluster: backendRefs("accesslog-collector")},
						}},
					}},
				},
				Metrics: &egv1a1.ProxyMetrics{
					Sinks: []egv1a1.ProxyMetricSink{{
						Type:          egv1a1.MetricSinkTypeOpenTelemetry,
						OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{BackendCluster: backendRefs("metrics-collector")},
					}},
				},
				Tracing: &egv1a1.ProxyTracing{
					Provider: egv1a1.TracingProvider{
						Type:           egv1a1.TracingProviderTypeOpenTelemetry,
						BackendCluster: backendRefs("tracing-collector"),
					},
				},
			},
		},
	}

	r := gatewayAPIReconciler{
		log:         logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		epCRDExists: true,
		client: fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(envoyProxy).
			WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
			WithIndex(&egv1a1.EnvoyProxy{}, backendEnvoyProxyTelemetryIndex, backendEnvoyProxyTelemetryIndexFunc).
			Build(),
	}

	for _, name := range []string{"accesslog-collector", "metrics-collector", "tracing-collector"} {
		t.Run(name, func(t *testing.T) {
			backend := &egv1a1.Backend{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}}
			require.True(t, r.validateBackendForReconcile(backend))
		})
	}
}

func TestValidateBackendForReconcileDefaultEnvoyProxyTelemetry(t *testing.T) {
	backendRef := func(namespace *gwapiv1.Namespace, name string) egv1a1.BackendCluster {
		return egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{{
			BackendObjectReference: gwapiv1.BackendObjectReference{
				Name:      gwapiv1.ObjectName(name),
				Namespace: namespace,
				Port:      new(gwapiv1.PortNumber(4317)),
			},
		}}}
	}
	// The default spec isn't an EnvoyProxy in the cluster, so the EnvoyProxy index doesn't cover it.
	defaultSpec := &egv1a1.EnvoyProxySpec{
		Telemetry: &egv1a1.ProxyTelemetry{
			AccessLog: &egv1a1.ProxyAccessLog{
				Settings: []egv1a1.ProxyAccessLogSetting{{
					Sinks: []egv1a1.ProxyAccessLogSink{{
						Type:          egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
						OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{BackendCluster: backendRef(gatewayapi.NamespacePtr("monitoring"), "accesslog-collector")},
					}},
				}},
			},
			Metrics: &egv1a1.ProxyMetrics{
				Sinks: []egv1a1.ProxyMetricSink{{
					Type:          egv1a1.MetricSinkTypeOpenTelemetry,
					OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{BackendCluster: backendRef(gatewayapi.NamespacePtr("monitoring"), "metrics-collector")},
				}},
			},
			// A backendRef without a namespace resolves to the namespace of the EnvoyProxy
			// it's merged into.
			Tracing: &egv1a1.ProxyTracing{
				Provider: egv1a1.TracingProvider{
					Type:           egv1a1.TracingProviderTypeOpenTelemetry,
					BackendCluster: backendRef(nil, "tracing-collector"),
				},
			},
		},
	}

	testCases := []struct {
		name        string
		defaultSpec *egv1a1.EnvoyProxySpec
		svc         types.NamespacedName
		expect      bool
	}{
		{
			name:        "access log backendRef",
			defaultSpec: defaultSpec,
			svc:         types.NamespacedName{Namespace: "monitoring", Name: "accesslog-collector"},
			expect:      true,
		},
		{
			name:        "metrics backendRef",
			defaultSpec: defaultSpec,
			svc:         types.NamespacedName{Namespace: "monitoring", Name: "metrics-collector"},
			expect:      true,
		},
		{
			name:        "backendRef in another namespace",
			defaultSpec: defaultSpec,
			svc:         types.NamespacedName{Namespace: "default", Name: "accesslog-collector"},
			expect:      false,
		},
		{
			name:        "backendRef without a namespace",
			defaultSpec: defaultSpec,
			svc:         types.NamespacedName{Namespace: "tenant", Name: "tracing-collector"},
			expect:      true,
		},
		{
			name:        "unreferenced backend",
			defaultSpec: defaultSpec,
			svc:         types.NamespacedName{Namespace: "monitoring", Name: "other"},
			expect:      false,
		},
		{
			name:   "no default spec",
			svc:    types.NamespacedName{Namespace: "monitoring", Name: "accesslog-collector"},
			expect: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := gatewayAPIReconciler{
				log:         logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				epCRDExists: true,
				envoyGateway: &egv1a1.EnvoyGateway{
					EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{EnvoyProxy: tc.defaultSpec},
				},
				client: fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
					WithIndex(&egv1a1.EnvoyProxy{}, backendEnvoyProxyTelemetryIndex, backendEnvoyProxyTelemetryIndexFunc).
					Build(),
			}

			backend := &egv1a1.Backend{ObjectMeta: metav1.ObjectMeta{Namespace: tc.svc.Namespace, Name: tc.svc.Name}}
			require.Equal(t, tc.expect, r.validateBackendForReconcile(backend))
		})
	}
}

func TestValidateServiceForReconcile(t *testing.T) {
	sampleGateway := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "scheduled-status-test"}, "test-gc", 8080)
	mergeGatewaysConfig := test.GetEnvoyProxy(types.NamespacedName{Namespace: "default", Name: "merge-gateways-config"}, true)
	telemetryEnabledGatewaysConfig := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "default",
			Name:      "telemetry",
		},
		Spec: egv1a1.EnvoyProxySpec{
			Telemetry: &egv1a1.ProxyTelemetry{
				AccessLog: &egv1a1.ProxyAccessLog{
					Settings: []egv1a1.ProxyAccessLogSetting{
						{
							Sinks: []egv1a1.ProxyAccessLogSink{
								{
									Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name:      "otel-collector",
														Namespace: new(gwapiv1.Namespace("default")),
														Port:      new(gwapiv1.PortNumber(4317)),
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
				Metrics: &egv1a1.ProxyMetrics{
					Sinks: []egv1a1.ProxyMetricSink{
						{
							Type: egv1a1.MetricSinkTypeOpenTelemetry,
							OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name:      "otel-collector",
												Namespace: new(gwapiv1.Namespace("default")),
												Port:      new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
							},
						},
					},
				},
				Tracing: &egv1a1.ProxyTracing{
					Provider: egv1a1.TracingProvider{
						Type: egv1a1.TracingProviderTypeOpenTelemetry,
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{
								{
									BackendObjectReference: gwapiv1.BackendObjectReference{
										Name:      "otel-collector",
										Namespace: new(gwapiv1.Namespace("default")),
										Port:      new(gwapiv1.PortNumber(4317)),
									},
								},
							},
						},
					},
				},
			},
		},
	}
	sampleServiceBackendRef := test.GetServiceBackendRef(types.NamespacedName{Name: "service"}, 80)

	testCases := []struct {
		name string
		// grpcRouteCRDAbsent and tlsRouteCRDAbsent simulate a cluster whose Gateway API
		// CRD bundle doesn't include GRPCRoute or TLSRoute, e.g. GKE's managed
		// gateway-api-crds addon.
		grpcRouteCRDAbsent bool
		tlsRouteCRDAbsent  bool
		configs            []client.Object
		service            client.Object
		namespace          string
		envoyGateway       *egv1a1.EnvoyGateway
		expect             bool
	}{
		{
			name: "gateway service but deployment or daemonset does not exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, map[string]string{
				gatewayapi.OwningGatewayNameLabel:      "scheduled-status-test",
				gatewayapi.OwningGatewayNamespaceLabel: "default",
			}, nil),
			expect: false,
		},
		{
			name: "gateway service deployment also exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetGatewayDeployment(types.NamespacedName{Name: proxy.ExpectedResourceHashedName("default/scheduled-status-test")}, nil),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, map[string]string{
				gatewayapi.OwningGatewayNameLabel:      "scheduled-status-test",
				gatewayapi.OwningGatewayNamespaceLabel: "default",
			}, nil),
			// Note that in case when a envoyObjects exists, the Service is just processed for Gateway status
			// updates and not reconciled further.
			expect: false,
		},
		{
			name: "gateway service daemonset also exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetGatewayDaemonSet(types.NamespacedName{Name: proxy.ExpectedResourceHashedName("default/scheduled-status-test")}, nil),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, map[string]string{
				gatewayapi.OwningGatewayNameLabel:      "scheduled-status-test",
				gatewayapi.OwningGatewayNamespaceLabel: "default",
			}, nil),
			// Note that in case when a envoyObjects exists, the Service is just processed for Gateway status
			// updates and not reconciled further.
			expect: false,
		},
		{
			name: "route service but no routes exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  false,
		},
		{
			name: "http route service routes exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", sampleServiceBackendRef, ""),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  true,
		},
		{
			// The service should still be reconciled if the Route object references an invalid parent.
			// This takes care of a case where the Route objects' parent reference is updated  - from valid to invalid.
			// in which case we'll have to reconcile the bad config, and remove listeners accordingly.
			name: "route service routes exist but with non-existing gateway reference",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", sampleServiceBackendRef, ""),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  true,
		},
		{
			name: "grpc route service routes exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetGRPCRoute(types.NamespacedName{Name: "grpcroute-test"}, "scheduled-status-test", types.NamespacedName{Name: "service"}, 80),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  true,
		},
		{
			name:               "grpc route service routes exist but GRPCRoute CRD is absent",
			grpcRouteCRDAbsent: true,
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetGRPCRoute(types.NamespacedName{Name: "grpcroute-test"}, "scheduled-status-test", types.NamespacedName{Name: "service"}, 80),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  false,
		},
		{
			name: "tls route service routes exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetTLSRoute(types.NamespacedName{Name: "tlsroute-test"}, "scheduled-status-test",
					types.NamespacedName{Name: "service"}, 443),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  true,
		},
		{
			name:              "tls route service routes exist but TLSRoute CRD is absent",
			tlsRouteCRDAbsent: true,
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetTLSRoute(types.NamespacedName{Name: "tlsroute-test"}, "scheduled-status-test",
					types.NamespacedName{Name: "service"}, 443),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  false,
		},
		{
			name: "udp route service routes exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetUDPRoute(types.NamespacedName{Name: "udproute-test"}, "scheduled-status-test",
					types.NamespacedName{Name: "service"}, 80),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  true,
		},
		{
			name: "tcp route service routes exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetTCPRoute(types.NamespacedName{Name: "tcproute-test"}, "scheduled-status-test",
					types.NamespacedName{Name: "service"}, 80),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by EnvoyProxy updated",
			configs: []client.Object{
				test.GetGatewayClass("test-mg", egv1a1.GatewayControllerName, &test.GroupKindNamespacedName{
					Group:     gwapiv1.Group(telemetryEnabledGatewaysConfig.GroupVersionKind().Group),
					Kind:      gwapiv1.Kind(telemetryEnabledGatewaysConfig.Kind),
					Namespace: gwapiv1.Namespace(telemetryEnabledGatewaysConfig.Namespace),
					Name:      gwapiv1.ObjectName(telemetryEnabledGatewaysConfig.Name),
				}),
				telemetryEnabledGatewaysConfig,
			},
			service: test.GetService(types.NamespacedName{Name: "otel-collector", Namespace: "default"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by EnvoyProxy unrelated",
			configs: []client.Object{
				test.GetGatewayClass("test-mg", egv1a1.GatewayControllerName, &test.GroupKindNamespacedName{
					Group:     gwapiv1.Group(telemetryEnabledGatewaysConfig.GroupVersionKind().Group),
					Kind:      gwapiv1.Kind(telemetryEnabledGatewaysConfig.Kind),
					Namespace: gwapiv1.Namespace(telemetryEnabledGatewaysConfig.Namespace),
					Name:      gwapiv1.ObjectName(telemetryEnabledGatewaysConfig.Name),
				}),
				telemetryEnabledGatewaysConfig,
			},
			service: test.GetService(types.NamespacedName{Name: "otel-collector-unrelated", Namespace: "default"}, nil, nil),
			expect:  false,
		},
		{
			name: "service referenced by SecurityPolicy ExtAuth HTTP service",
			configs: []client.Object{
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ext-auth-http",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						ExtAuth: &egv1a1.ExtAuth{
							HTTP: &egv1a1.HTTPExtAuthService{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-auth-http-service",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			service: test.GetService(types.NamespacedName{Name: "ext-auth-http-service"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by SecurityPolicy ExtAuth GRPC service",
			configs: []client.Object{
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ext-auth-http",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						ExtAuth: &egv1a1.ExtAuth{
							GRPC: &egv1a1.GRPCExtAuthService{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-auth-grpc-service",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			service: test.GetService(types.NamespacedName{Name: "ext-auth-grpc-service"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by SecurityPolicy OIDC provider",
			configs: []client.Object{
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "oidc",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						OIDC: &egv1a1.OIDC{
							Provider: egv1a1.OIDCProvider{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name:      "oidc-provider-service",
												Namespace: new(gwapiv1.Namespace("idp")),
											},
										},
									},
								},
								Issuer: "https://idp.example.com",
							},
						},
					},
				},
			},
			service: test.GetService(types.NamespacedName{Name: "oidc-provider-service", Namespace: "idp"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by the second backendRef of a SecurityPolicy ExtAuth HTTP service",
			configs: []client.Object{
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ext-auth-http-multi",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						ExtAuth: &egv1a1.ExtAuth{
							HTTP: &egv1a1.HTTPExtAuthService{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-auth-http-service-a",
											},
										},
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-auth-http-service-b",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			service: test.GetService(types.NamespacedName{Name: "ext-auth-http-service-b"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by the second backendRef of a SecurityPolicy ExtAuth GRPC service",
			configs: []client.Object{
				&egv1a1.SecurityPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ext-auth-grpc-multi",
					},
					Spec: egv1a1.SecurityPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						ExtAuth: &egv1a1.ExtAuth{
							GRPC: &egv1a1.GRPCExtAuthService{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-auth-grpc-service-a",
											},
										},
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-auth-grpc-service-b",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			service: test.GetService(types.NamespacedName{Name: "ext-auth-grpc-service-b"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by EnvoyExtensionPolicy ExtPrc GRPC service",
			configs: []client.Object{
				&egv1a1.EnvoyExtensionPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ext-proc",
					},
					Spec: egv1a1.EnvoyExtensionPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						ExtProc: []egv1a1.ExtProc{
							{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-proc-service",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			service: test.GetService(types.NamespacedName{Name: "ext-proc-service"}, nil, nil),
			expect:  true,
		},
		{
			name: "service referenced by EnvoyExtensionPolicy ExtPrc GRPC service unrelated",
			configs: []client.Object{
				&egv1a1.EnvoyExtensionPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "ext-proc",
					},
					Spec: egv1a1.EnvoyExtensionPolicySpec{
						PolicyTargetReferences: egv1a1.PolicyTargetReferences{
							TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Kind: "Gateway",
									Name: "scheduled-status-test",
								},
							},
						},
						ExtProc: []egv1a1.ExtProc{
							{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "ext-proc-service",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			service: test.GetService(types.NamespacedName{Name: "ext-proc-service-unrelated"}, nil, nil),
			expect:  false,
		},
		{
			name: "update status of all gateways under gatewayclass when MergeGateways enabled",
			configs: []client.Object{
				test.GetGatewayClass("test-mg", egv1a1.GatewayControllerName, &test.GroupKindNamespacedName{
					Group:     gwapiv1.Group(mergeGatewaysConfig.GroupVersionKind().Group),
					Kind:      gwapiv1.Kind(mergeGatewaysConfig.Kind),
					Namespace: gwapiv1.Namespace(mergeGatewaysConfig.Namespace),
					Name:      gwapiv1.ObjectName(mergeGatewaysConfig.Name),
				}),
				mergeGatewaysConfig,
				test.GetGateway(types.NamespacedName{Name: "merged-gateway-1", Namespace: "default"}, "test-mg", 8081),
				test.GetGateway(types.NamespacedName{Name: "merged-gateway-2", Namespace: "default"}, "test-mg", 8082),
				test.GetGateway(types.NamespacedName{Name: "merged-gateway-3", Namespace: "default"}, "test-mg", 8083),
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, map[string]string{
				gatewayapi.OwningGatewayClassLabel: "test-mg",
			}, nil),
			expect: false,
		},
		{
			name: "no gateways found under gatewayclass when MergeGateways enabled",
			configs: []client.Object{
				test.GetGatewayClass("test-mg", egv1a1.GatewayControllerName, &test.GroupKindNamespacedName{
					Group:     gwapiv1.Group(mergeGatewaysConfig.GroupVersionKind().Group),
					Kind:      gwapiv1.Kind(mergeGatewaysConfig.Kind),
					Namespace: gwapiv1.Namespace(mergeGatewaysConfig.Namespace),
					Name:      gwapiv1.ObjectName(mergeGatewaysConfig.Name),
				}),
				mergeGatewaysConfig,
			},
			service: test.GetService(types.NamespacedName{Name: "service"}, map[string]string{
				gatewayapi.OwningGatewayClassLabel: "test-mg",
			}, nil),
			expect: false,
		},
		{
			name:         "rate limit service in controller namespace with global rate limit enabled",
			namespace:    "envoy-gateway-system",
			envoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RateLimit: &egv1a1.RateLimit{}}},
			service:      test.GetService(types.NamespacedName{Namespace: "envoy-gateway-system", Name: rateLimitServiceName}, nil, nil),
			expect:       true,
		},
		{
			name:      "rate limit service in controller namespace but global rate limit disabled",
			namespace: "envoy-gateway-system",
			service:   test.GetService(types.NamespacedName{Namespace: "envoy-gateway-system", Name: rateLimitServiceName}, nil, nil),
			expect:    false,
		},
		{
			name:         "unrelated service named envoy-ratelimit in a different namespace",
			namespace:    "envoy-gateway-system",
			envoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{RateLimit: &egv1a1.RateLimit{}}},
			service:      test.GetService(types.NamespacedName{Namespace: "other-namespace", Name: rateLimitServiceName}, nil, nil),
			expect:       false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController:   egv1a1.GatewayControllerName,
		log:               logger,
		mergeGateways:     sets.New("test-mg"),
		resources:         &message.ProviderResources{},
		tcpRouteCRDExists: true,
		udpRouteCRDExists: true,
		spCRDExists:       true,
		eepCRDExists:      true,
		epCRDExists:       true,
	}

	for _, tc := range testCases {
		r.grpcRouteCRDExists = !tc.grpcRouteCRDAbsent
		r.tlsRouteCRDExists = !tc.tlsRouteCRDAbsent
		r.namespace = tc.namespace
		r.envoyGateway = tc.envoyGateway
		r.client = fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(tc.configs...).
			WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
			WithIndex(&gwapiv1.GRPCRoute{}, backendGRPCRouteIndex, backendGRPCRouteIndexFunc).
			WithIndex(&gwapiv1.TLSRoute{}, backendTLSRouteIndex, backendTLSRouteIndexFunc).
			WithIndex(&gwapiv1.TCPRoute{}, backendTCPRouteIndex, backendTCPRouteIndexFunc).
			WithIndex(&gwapiv1.UDPRoute{}, backendUDPRouteIndex, backendUDPRouteIndexFunc).
			WithIndex(&egv1a1.SecurityPolicy{}, backendSecurityPolicyIndex, backendSecurityPolicyIndexFunc).
			WithIndex(&egv1a1.EnvoyExtensionPolicy{}, backendEnvoyExtensionPolicyIndex, backendEnvoyExtensionPolicyIndexFunc).
			WithIndex(&egv1a1.EnvoyProxy{}, backendEnvoyProxyTelemetryIndex, backendEnvoyProxyTelemetryIndexFunc).
			Build()
		t.Run(tc.name, func(t *testing.T) {
			res := r.validateServiceForReconcile(tc.service)
			require.Equal(t, tc.expect, res)
		})
	}
}

// TestValidateObjectForReconcile tests the validateObjectForReconcile
// predicate function.
func TestValidateObjectForReconcile(t *testing.T) {
	sampleGateway := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "scheduled-status-test"}, "test-gc", 8080)
	mergeGatewaysConfig := test.GetEnvoyProxy(types.NamespacedName{Namespace: "default", Name: "merge-gateways-config"}, true)

	testCases := []struct {
		name         string
		configs      []client.Object
		envoyObjects []client.Object
		expect       bool
	}{
		{
			// No config should lead to a reconciliation of a Deployment or DaemonSet object. The main
			// purpose of the watcher is just for updating Gateway object statuses.
			name: "gateway deployment or daemonset also exist",
			configs: []client.Object{
				test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil),
				sampleGateway,
				test.GetService(types.NamespacedName{Name: "envoyObjects"}, map[string]string{
					gatewayapi.OwningGatewayNameLabel:      "scheduled-status-test",
					gatewayapi.OwningGatewayNamespaceLabel: "default",
				}, nil),
			},
			envoyObjects: []client.Object{
				test.GetGatewayDeployment(types.NamespacedName{Name: "deployment"}, map[string]string{
					gatewayapi.OwningGatewayNameLabel:      "scheduled-status-test",
					gatewayapi.OwningGatewayNamespaceLabel: "default",
				}), test.GetGatewayDaemonSet(types.NamespacedName{Name: "daemonset"}, map[string]string{
					gatewayapi.OwningGatewayNameLabel:      "scheduled-status-test",
					gatewayapi.OwningGatewayNamespaceLabel: "default",
				}),
			},
			expect: false,
		},
		{
			name: "update status of all gateways under gatewayclass when MergeGateways enabled",
			configs: []client.Object{
				test.GetGatewayClass("test-mg", egv1a1.GatewayControllerName, &test.GroupKindNamespacedName{
					Group:     gwapiv1.Group(mergeGatewaysConfig.GroupVersionKind().Group),
					Kind:      gwapiv1.Kind(mergeGatewaysConfig.Kind),
					Namespace: gwapiv1.Namespace(mergeGatewaysConfig.Namespace),
					Name:      gwapiv1.ObjectName(mergeGatewaysConfig.Name),
				}),
				mergeGatewaysConfig,
			},
			envoyObjects: []client.Object{
				test.GetGatewayDeployment(types.NamespacedName{Name: "deployment"}, map[string]string{
					gatewayapi.OwningGatewayClassLabel: "test-mg",
				}),
				test.GetGatewayDaemonSet(types.NamespacedName{Name: "daemonset"}, map[string]string{
					gatewayapi.OwningGatewayClassLabel: "test-mg",
				}),
			},
			expect: false,
		},
		{
			name: "no gateways found under gatewayclass when MergeGateways enabled",
			configs: []client.Object{
				test.GetGatewayClass("test-mg", egv1a1.GatewayControllerName, &test.GroupKindNamespacedName{
					Group:     gwapiv1.Group(mergeGatewaysConfig.GroupVersionKind().Group),
					Kind:      gwapiv1.Kind(mergeGatewaysConfig.Kind),
					Namespace: gwapiv1.Namespace(mergeGatewaysConfig.Namespace),
					Name:      gwapiv1.ObjectName(mergeGatewaysConfig.Name),
				}),
				mergeGatewaysConfig,
				test.GetGateway(types.NamespacedName{Name: "merged-gateway-1", Namespace: "default"}, "test-mg", 8081),
				test.GetGateway(types.NamespacedName{Name: "merged-gateway-2", Namespace: "default"}, "test-mg", 8082),
				test.GetGateway(types.NamespacedName{Name: "merged-gateway-3", Namespace: "default"}, "test-mg", 8083),
			},
			envoyObjects: []client.Object{
				test.GetGatewayDeployment(types.NamespacedName{Name: "deployment"}, map[string]string{
					gatewayapi.OwningGatewayClassLabel: "test-mg",
				}),
				test.GetGatewayDaemonSet(types.NamespacedName{Name: "daemonset"}, map[string]string{
					gatewayapi.OwningGatewayClassLabel: "test-mg",
				}),
			},
			expect: false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController: egv1a1.GatewayControllerName,
		log:             logger,
		mergeGateways:   sets.New("test-mg"),
		resources:       &message.ProviderResources{},
	}

	for _, tc := range testCases {
		r.client = fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(tc.configs...).Build()
		t.Run(tc.name, func(t *testing.T) {
			for _, obj := range tc.envoyObjects {
				res := r.validateObjectForReconcile(obj)
				require.Equal(t, tc.expect, res)
			}
		})
	}
}

func TestCheckObjectNamespaceLabels(t *testing.T) {
	matchExpressions := func(key string, operator metav1.LabelSelectorOperator, values []string) []metav1.LabelSelectorRequirement {
		return []metav1.LabelSelectorRequirement{{
			Key:      key,
			Operator: operator,
			Values:   values,
		}}
	}
	testCases := []struct {
		name            string
		object          client.Object
		reconcileLabels string
		ns              *corev1.Namespace
		expect          bool
		expectErr       bool
	}{
		{
			name: "matching labels of namespace of the object is a subset of namespaceLabels",
			object: test.GetHTTPRoute(
				types.NamespacedName{
					Name:      "foo-route",
					Namespace: "foo",
				},
				"eg",
				test.GetServiceBackendRef(types.NamespacedName{
					Name:      "foo-svc",
					Namespace: "foo",
				}, 8080),
				""),
			ns: &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "foo",
					Labels: map[string]string{
						"label-1": "",
					},
				},
			},
			reconcileLabels: "label-1",
			expect:          true,
		},
		{
			name: "non-matching labels of namespace of the object is a subset of namespaceLabels",
			object: test.GetHTTPRoute(
				types.NamespacedName{
					Name:      "bar-route",
					Namespace: "bar",
				},
				"eg",
				test.GetServiceBackendRef(types.NamespacedName{
					Name:      "bar-svc",
					Namespace: "bar",
				}, 8080),
				""),
			ns: &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "bar",
					Labels: map[string]string{
						"label-2": "",
					},
				},
			},
			reconcileLabels: "label-1",
			expect:          false,
		},
		{
			name: "cluster-scoped resources are not filtered",
			object: &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "foo-1",
					Labels: map[string]string{
						"label-1": "",
					},
				},
			},
			ns: &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: "bar-1",
					Labels: map[string]string{
						"label-1": "",
					},
				},
			},
			reconcileLabels: "label-1",
			expect:          true,
		},
		{
			name: "namespace not found returns false without error",
			object: test.GetHTTPRoute(
				types.NamespacedName{
					Name:      "orphan-route",
					Namespace: "non-existent-ns",
				},
				"eg",
				test.GetServiceBackendRef(types.NamespacedName{
					Name:      "orphan-svc",
					Namespace: "non-existent-ns",
				}, 8080),
				""),
			ns:              nil, // namespace doesn't exist
			reconcileLabels: "label-1",
			expect:          false,
			expectErr:       false,
		},
	}

	for _, tc := range testCases {
		builder := fakeclient.NewClientBuilder()
		if tc.ns != nil {
			builder = builder.WithObjects(tc.ns)
		}
		c := builder.Build()
		namespaceLabel := &metav1.LabelSelector{MatchExpressions: matchExpressions(tc.reconcileLabels, metav1.LabelSelectorOpExists, []string{})}
		ok, err := checkObjectNamespaceLabels(context.Background(), c, namespaceLabel, tc.object)
		if tc.expectErr {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		require.Equal(t, tc.expect, ok)
	}
}

func TestMatchLabelsAndExpressions(t *testing.T) {
	matchLabels := map[string]string{"foo": "bar"}
	matchExpressions := func(operator metav1.LabelSelectorOperator, values []string) []metav1.LabelSelectorRequirement {
		return []metav1.LabelSelectorRequirement{{
			Key:      "baz",
			Operator: operator,
			Values:   values,
		}}
	}

	tests := []struct {
		ls        *metav1.LabelSelector
		objLabels map[string]string
		want      bool
	}{
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels},
			objLabels: map[string]string{"foo": "bar"},
			want:      true,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpIn, []string{"norf"})},
			objLabels: map[string]string{"foo": "bar", "baz": "norf"},
			want:      true,
		},
		{
			ls:        &metav1.LabelSelector{MatchExpressions: matchExpressions(metav1.LabelSelectorOpIn, []string{"norf"})},
			objLabels: map[string]string{"baz": "norf"},
			want:      true,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpIn, []string{"norf", "qux"})},
			objLabels: map[string]string{"foo": "bar", "baz": "norf"},
			want:      true,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpIn, []string{"norf", "qux"})},
			objLabels: map[string]string{"foo": "bar"},
			want:      false,
		},
		{
			ls:        &metav1.LabelSelector{MatchExpressions: matchExpressions(metav1.LabelSelectorOpNotIn, []string{"norf", "qux"})},
			objLabels: map[string]string{},
			want:      true,
		},
		{
			ls:        &metav1.LabelSelector{MatchExpressions: matchExpressions(metav1.LabelSelectorOpNotIn, []string{"norf", "qux"})},
			objLabels: map[string]string{"baz": "norf"},
			want:      false,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpNotIn, []string{"norf", "qux"})},
			objLabels: map[string]string{"foo": "bar"},
			want:      true,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpNotIn, []string{"norf", "qux"})},
			objLabels: map[string]string{"foo": "bar", "baz": "norf"},
			want:      false,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpExists, []string{})},
			objLabels: map[string]string{"foo": "bar"},
			want:      false,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpExists, []string{})},
			objLabels: map[string]string{"foo": "bar", "baz": "1111"},
			want:      true,
		},
		{
			ls:        &metav1.LabelSelector{MatchLabels: matchLabels, MatchExpressions: matchExpressions(metav1.LabelSelectorOpDoesNotExist, []string{})},
			objLabels: map[string]string{"foo": "bar", "baz": "1111"},
			want:      false,
		},
		{
			ls:        &metav1.LabelSelector{MatchExpressions: matchExpressions(metav1.LabelSelectorOpDoesNotExist, []string{})},
			objLabels: map[string]string{"baz": "1111"},
			want:      false,
		},
		{
			ls:        &metav1.LabelSelector{MatchExpressions: matchExpressions(metav1.LabelSelectorOpDoesNotExist, []string{})},
			objLabels: map[string]string{"bazz": "1111"},
			want:      true,
		},
	}

	for i, tc := range tests {
		t.Run(fmt.Sprintf("test-%d", i), func(t *testing.T) {
			if got := matchLabelsAndExpressions(tc.ls, tc.objLabels); got != tc.want {
				t.Errorf("ExtractMatchedSelectorInfo() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestValidateHTTPRouteFilerForReconcile tests the vlidateHTTPRouteFilerForReconcile
// predicate function.
func TestValidateHTTPRouteFilerForReconcile(t *testing.T) {
	sampleGWC := test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil)
	sampleGateway := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "scheduled-status-test"}, "test-gc", 8080)
	sampleService := test.GetService(types.NamespacedName{Name: "service"}, nil, nil)
	sampleServiceBackendRef := test.GetServiceBackendRef(types.NamespacedName{Name: "service"}, 80)
	sampleHTTPRouteFilter := test.GetHTTPRouteFilter(types.NamespacedName{Name: "httproutefilter"})
	// A route that references the filter only from a backendRef, with no rule-level filters.
	backendRefFilterRoute := test.GetHTTPRoute(types.NamespacedName{Name: "httproute-backendref-filter"}, "scheduled-status-test", sampleServiceBackendRef, "")
	backendRefFilterRoute.Spec.Rules[0].BackendRefs[0].Filters = []gwapiv1.HTTPRouteFilter{
		{
			Type: gwapiv1.HTTPRouteFilterExtensionRef,
			ExtensionRef: &gwapiv1.LocalObjectReference{
				Group: egv1a1.GroupName,
				Kind:  egv1a1.KindHTTPRouteFilter,
				Name:  "httproutefilter",
			},
		},
	}

	testCases := []struct {
		name string
		// grpcRouteCRDAbsent simulates a cluster whose Gateway API CRD bundle doesn't
		// include GRPCRoute, e.g. GKE's managed gateway-api-crds addon.
		grpcRouteCRDAbsent bool
		configs            []client.Object
		httpRouteFilter    client.Object
		expect             bool
	}{
		{
			name: "httproutefilter but not referenced by route",
			configs: []client.Object{
				sampleGWC,
				sampleGateway,
				sampleService,
				sampleHTTPRouteFilter,
			},
			httpRouteFilter: sampleHTTPRouteFilter,
			expect:          false,
		},
		{
			name: "httproutefitler referenced by route",
			configs: []client.Object{
				sampleGWC,
				sampleGateway,
				sampleService,
				sampleHTTPRouteFilter,
				test.GetHTTPRoute(types.NamespacedName{Name: "httproute-test"}, "scheduled-status-test", sampleServiceBackendRef, "httproutefilter"),
			},
			httpRouteFilter: sampleHTTPRouteFilter,
			expect:          true,
		},
		{
			name: "httproutefilter referenced only by a backendRef of route",
			configs: []client.Object{
				sampleGWC,
				sampleGateway,
				sampleService,
				sampleHTTPRouteFilter,
				backendRefFilterRoute,
			},
			httpRouteFilter: sampleHTTPRouteFilter,
			expect:          true,
		},
		{
			name: "httproutefilter referenced by grpcroute",
			configs: []client.Object{
				sampleGWC,
				sampleGateway,
				sampleService,
				sampleHTTPRouteFilter,
				test.GetGRPCRouteWithHTTPRouteFilter(types.NamespacedName{Name: "grpcroute-test"}, "scheduled-status-test", types.NamespacedName{Name: "service"}, 80, "httproutefilter"),
			},
			httpRouteFilter: sampleHTTPRouteFilter,
			expect:          true,
		},
		{
			name:               "httproutefilter referenced by grpcroute but GRPCRoute CRD is absent",
			grpcRouteCRDAbsent: true,
			configs: []client.Object{
				sampleGWC,
				sampleGateway,
				sampleService,
				sampleHTTPRouteFilter,
				test.GetGRPCRouteWithHTTPRouteFilter(types.NamespacedName{Name: "grpcroute-test"}, "scheduled-status-test", types.NamespacedName{Name: "service"}, 80, "httproutefilter"),
			},
			httpRouteFilter: sampleHTTPRouteFilter,
			expect:          false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController: egv1a1.GatewayControllerName,
		log:             logger,
	}

	for _, tc := range testCases {
		r.grpcRouteCRDExists = !tc.grpcRouteCRDAbsent
		r.client = fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(tc.configs...).
			WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
			WithIndex(&gwapiv1.HTTPRoute{}, httpRouteFilterHTTPRouteIndex, httpRouteFilterHTTPRouteIndexFunc).
			WithIndex(&gwapiv1.GRPCRoute{}, httpRouteFilterGRPCRouteIndex, httpRouteFilterGRPCRouteIndexFunc).
			Build()
		t.Run(tc.name, func(t *testing.T) {
			res := r.validateHTTPRouteFilterForReconcile(tc.httpRouteFilter)
			require.Equal(t, tc.expect, res)
		})
	}
}

func TestValidateClusterTrustBundleForReconcile(t *testing.T) {
	gc := test.GetGatewayClass("test-gc", egv1a1.GatewayControllerName, nil)
	gtw := test.GetGateway(types.NamespacedName{Namespace: "default", Name: "scheduled-status-test"}, "test-gc", 8080)
	ctb := test.GetClusterTrustBundle("fake-ctb")
	backend := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "backend-dynamic-resolver-clustertrustbundle",
			Namespace: "default",
		},
		Spec: egv1a1.BackendSpec{
			Type: new(egv1a1.BackendTypeDynamicResolver),
			TLS: &egv1a1.BackendTLSSettings{
				CACertificateRefs: []gwapiv1.LocalObjectReference{
					{
						Kind: gwapiv1.Kind("ClusterTrustBundle"),
						Name: gwapiv1.ObjectName(ctb.Name),
					},
				},
			},
		},
	}
	btp := &gwapiv1.BackendTLSPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "backend-tls-policy-dynamic-resolver-clustertrustbundle",
			Namespace: "default",
		},
		Spec: gwapiv1.BackendTLSPolicySpec{
			Validation: gwapiv1.BackendTLSPolicyValidation{
				CACertificateRefs: []gwapiv1.LocalObjectReference{
					{
						Kind: gwapiv1.Kind("ClusterTrustBundle"),
						Name: gwapiv1.ObjectName(ctb.Name),
					},
				},
			},
		},
	}
	ctp := test.GetClientTrafficPolicy(
		types.NamespacedName{Name: "fake-ctp", Namespace: "default"},
		&egv1a1.ClientTLSSettings{
			ClientValidation: &egv1a1.ClientValidationContext{
				CACertificateRefs: []gwapiv1.SecretObjectReference{
					{
						Kind: new(gwapiv1.Kind("ClusterTrustBundle")),
						Name: gwapiv1.ObjectName(ctb.Name),
					},
				},
			},
		})

	testCases := []struct {
		name string
		// btlsCRDAbsent simulates a cluster whose Gateway API CRD bundle doesn't
		// include BackendTLSPolicy, e.g. OpenShift's Ingress-Operator-managed set.
		btlsCRDAbsent bool
		configs       []client.Object
		ctb           *certificatesv1.ClusterTrustBundle
		expect        bool
	}{
		{
			name: "referenced by Backend",
			configs: []client.Object{
				gc,
				gtw,
				backend,
			},
			ctb:    ctb,
			expect: true,
		},
		{
			name: "referenced by BackendTLSPolicy",
			configs: []client.Object{
				gc,
				gtw,
				btp,
			},
			ctb:    ctb,
			expect: true,
		},
		{
			name:          "referenced by BackendTLSPolicy but BackendTLSPolicy CRD is absent",
			btlsCRDAbsent: true,
			configs: []client.Object{
				gc,
				gtw,
				btp,
			},
			ctb:    ctb,
			expect: false,
		},
		{
			name: "referenced by ClientTrafficPolicy",
			configs: []client.Object{
				gc,
				gtw,
				ctp,
			},
			ctb:    ctb,
			expect: true,
		},
		{
			name: "referenced by Gateway spec.tls frontend",
			configs: []client.Object{
				gc,
				getGatewayWithTLS(gc.Name, frontendCATLSConfig(gwapiv1.ObjectReference{
					Group: "certificates.k8s.io",
					Kind:  resource.KindClusterTrustBundle,
					Name:  gwapiv1.ObjectName(ctb.Name),
				})),
			},
			ctb:    ctb,
			expect: true,
		},
		{
			name: "ClusterTrustBundle not referenced",
			configs: []client.Object{
				gc,
				gtw,
			},
			ctb:    ctb,
			expect: false,
		},
	}

	// Create the reconciler.
	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)

	r := gatewayAPIReconciler{
		classController:  egv1a1.GatewayControllerName,
		log:              logger,
		backendCRDExists: true,
		btlsCRDExists:    true,
		ctpCRDExists:     true,
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				ExtensionAPIs: &egv1a1.ExtensionAPISettings{
					EnableBackend: true,
				},
			},
		},
	}

	for _, tc := range testCases {
		r.btlsCRDExists = !tc.btlsCRDAbsent
		r.client = fakeclient.NewClientBuilder().
			WithScheme(envoygateway.GetScheme()).
			WithObjects(tc.configs...).
			WithIndex(&gwapiv1.Gateway{}, clusterTrustBundleGatewayIndex, clusterTrustBundleGatewayIndexFunc).
			WithIndex(&egv1a1.Backend{}, clusterTrustBundleBackendIndex, clusterTrustBundleBackendIndexFunc).
			WithIndex(&gwapiv1.BackendTLSPolicy{}, clusterTrustBundleBtlsIndex, clusterTrustBundleBtlsIndexFunc).
			WithIndex(&egv1a1.ClientTrafficPolicy{}, clusterTrustBundleCtpIndex, clusterTrustBundleCtpIndexFunc).
			Build()
		t.Run(tc.name, func(t *testing.T) {
			res := r.validateClusterTrustBundleForReconcile(tc.ctb)
			require.Equal(t, tc.expect, res)
		})
	}
}

// TestHasNamespaceSelectorListener tests that a namespace label change is
// enqueued for every way a namespace selector decides attachment, including a
// Gateway's allowedListeners selector for ListenerSets (#10709).
func TestHasNamespaceSelectorListener(t *testing.T) {
	selector := gwapiv1.NamespacesFromSelector
	same := gwapiv1.NamespacesFromSame
	gateway := func(spec gwapiv1.GatewaySpec) *gwapiv1.Gateway {
		return &gwapiv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
			Spec:       spec,
		}
	}
	listener := func(from *gwapiv1.FromNamespaces) gwapiv1.Listener {
		l := gwapiv1.Listener{Name: "http", Port: 80, Protocol: gwapiv1.HTTPProtocolType}
		if from != nil {
			l.AllowedRoutes = &gwapiv1.AllowedRoutes{Namespaces: &gwapiv1.RouteNamespaces{From: from}}
		}
		return l
	}

	testCases := []struct {
		name   string
		config client.Object
		expect bool
	}{
		{
			name:   "no namespace selector",
			config: gateway(gwapiv1.GatewaySpec{Listeners: []gwapiv1.Listener{listener(nil)}}),
			expect: false,
		},
		{
			name:   "allowedRoutes selector on a Gateway listener",
			config: gateway(gwapiv1.GatewaySpec{Listeners: []gwapiv1.Listener{listener(&selector)}}),
			expect: true,
		},
		{
			name: "allowedListeners selector on a Gateway",
			config: gateway(gwapiv1.GatewaySpec{
				Listeners: []gwapiv1.Listener{listener(nil)},
				AllowedListeners: &gwapiv1.AllowedListeners{
					Namespaces: &gwapiv1.ListenerNamespaces{
						From:     &selector,
						Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"gateway-access": "true"}},
					},
				},
			}),
			expect: true,
		},
		{
			name: "allowedListeners from the same namespace",
			config: gateway(gwapiv1.GatewaySpec{
				Listeners:        []gwapiv1.Listener{listener(nil)},
				AllowedListeners: &gwapiv1.AllowedListeners{Namespaces: &gwapiv1.ListenerNamespaces{From: &same}},
			}),
			expect: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := gatewayAPIReconciler{
				classController: egv1a1.GatewayControllerName,
				log:             logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				client: fakeclient.NewClientBuilder().
					WithScheme(envoygateway.GetScheme()).
					WithObjects(tc.config).
					Build(),
			}
			require.Equal(t, tc.expect, r.hasNamespaceSelectorListener(context.Background()))
		})
	}
}

// TestHasNamespaceSelectorPolicy tests that a namespace label change is enqueued
// for every policy kind whose targetSelectors can select targets by namespace labels.
func TestHasNamespaceSelectorPolicy(t *testing.T) {
	meta := metav1.ObjectMeta{Name: "policy", Namespace: "default"}
	refs := func(namespaces ...*egv1a1.TargetSelectorNamespaces) egv1a1.PolicyTargetReferences {
		var out egv1a1.PolicyTargetReferences
		for _, ns := range namespaces {
			out.TargetSelectors = append(out.TargetSelectors, egv1a1.TargetSelector{
				Kind:        resource.KindGateway,
				MatchLabels: map[string]string{"app": "demo"},
				Namespaces:  ns,
			})
		}
		return out
	}
	bySelector := &egv1a1.TargetSelectorNamespaces{
		From:     egv1a1.TargetNamespaceFromSelector,
		Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "preview"}},
	}
	fromAll := &egv1a1.TargetSelectorNamespaces{From: egv1a1.TargetNamespaceFromAll}
	fromSame := &egv1a1.TargetSelectorNamespaces{From: egv1a1.TargetNamespaceFromSame}

	extGVK := schema.GroupVersionKind{Group: "gateway.example.io", Version: "v1alpha1", Kind: "ExampleExtPolicy"}
	extPolicy := func(spec map[string]any) *unstructured.Unstructured {
		u := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
		u.SetGroupVersionKind(extGVK)
		u.SetName(meta.Name)
		u.SetNamespace(meta.Namespace)
		return u
	}

	testCases := []struct {
		name    string
		config  client.Object
		noCRDs  bool
		listErr error
		expect  bool
	}{
		{
			name: "no policies",
		},
		{
			name: "targetRefs only",
			config: &egv1a1.BackendTrafficPolicy{ObjectMeta: meta, Spec: egv1a1.BackendTrafficPolicySpec{
				PolicyTargetReferences: egv1a1.PolicyTargetReferences{
					TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
						LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{Kind: resource.KindGateway, Name: "gw"},
					}},
				},
			}},
		},
		{
			name: "targetSelectors that do not depend on namespace labels",
			config: &egv1a1.BackendTrafficPolicy{ObjectMeta: meta, Spec: egv1a1.BackendTrafficPolicySpec{
				PolicyTargetReferences: refs(nil, fromSame, fromAll),
			}},
		},
		{
			name: "BackendTrafficPolicy with a namespace selector",
			config: &egv1a1.BackendTrafficPolicy{ObjectMeta: meta, Spec: egv1a1.BackendTrafficPolicySpec{
				PolicyTargetReferences: refs(bySelector),
			}},
			expect: true,
		},
		{
			name: "namespace selector that is not the first targetSelector",
			config: &egv1a1.BackendTrafficPolicy{ObjectMeta: meta, Spec: egv1a1.BackendTrafficPolicySpec{
				PolicyTargetReferences: refs(nil, fromAll, bySelector),
			}},
			expect: true,
		},
		{
			name: "ClientTrafficPolicy with a namespace selector",
			config: &egv1a1.ClientTrafficPolicy{ObjectMeta: meta, Spec: egv1a1.ClientTrafficPolicySpec{
				PolicyTargetReferences: refs(bySelector),
			}},
			expect: true,
		},
		{
			name: "SecurityPolicy with a namespace selector",
			config: &egv1a1.SecurityPolicy{ObjectMeta: meta, Spec: egv1a1.SecurityPolicySpec{
				PolicyTargetReferences: refs(bySelector),
			}},
			expect: true,
		},
		{
			name: "EnvoyExtensionPolicy with a namespace selector",
			config: &egv1a1.EnvoyExtensionPolicy{ObjectMeta: meta, Spec: egv1a1.EnvoyExtensionPolicySpec{
				PolicyTargetReferences: refs(bySelector),
			}},
			expect: true,
		},
		{
			name: "extension server policy with a namespace selector",
			config: extPolicy(map[string]any{"targetSelectors": []any{map[string]any{
				"kind": resource.KindGateway,
				"namespaces": map[string]any{
					"from":     "Selector",
					"selector": map[string]any{"matchLabels": map[string]any{"tier": "preview"}},
				},
			}}}),
			expect: true,
		},
		{
			name: "extension server policy without a namespace selector",
			config: extPolicy(map[string]any{"targetSelectors": []any{
				map[string]any{"kind": resource.KindGateway},
				map[string]any{"kind": resource.KindGateway, "namespaces": map[string]any{"from": "All"}},
			}}),
		},
		{
			name:   "extension server policy with malformed targetSelectors",
			config: extPolicy(map[string]any{"targetSelectors": "invalid"}),
		},
		{
			name:    "policies can not be listed",
			listErr: errors.New("list failed"),
			expect:  true,
		},
		{
			name:    "policy CRDs are not installed",
			noCRDs:  true,
			listErr: errors.New("list failed"),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			require.NoError(t, egv1a1.AddToScheme(scheme))
			scheme.AddKnownTypeWithName(extGVK, &unstructured.Unstructured{})
			scheme.AddKnownTypeWithName(extGVK.GroupVersion().WithKind(extGVK.Kind+"List"), &unstructured.UnstructuredList{})

			extObj := &unstructured.Unstructured{}
			extObj.SetGroupVersionKind(extGVK)
			builder := fakeclient.NewClientBuilder().WithScheme(scheme)
			for _, obj := range []client.Object{
				&egv1a1.ClientTrafficPolicy{},
				&egv1a1.BackendTrafficPolicy{},
				&egv1a1.SecurityPolicy{},
				&egv1a1.EnvoyExtensionPolicy{},
				extObj,
			} {
				builder = builder.WithIndex(obj, namespaceSelectorPolicyIndex, namespaceSelectorPolicyIndexFunc)
			}
			if tc.config != nil {
				builder = builder.WithObjects(tc.config)
			}
			if tc.listErr != nil {
				builder = builder.WithInterceptorFuncs(interceptor.Funcs{
					List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
						return tc.listErr
					},
				})
			}

			r := gatewayAPIReconciler{
				log:          logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				client:       builder.Build(),
				ctpCRDExists: !tc.noCRDs,
				btpCRDExists: !tc.noCRDs,
				spCRDExists:  !tc.noCRDs,
				eepCRDExists: !tc.noCRDs,
			}
			if !tc.noCRDs {
				r.extServerPolicies = []schema.GroupVersionKind{extGVK}
			}
			require.Equal(t, tc.expect, r.hasNamespaceSelectorPolicy(t.Context()))
		})
	}
}

// TestRouteBackendEventsForReconcile tests that changes to a backend and its
// EndpointSlices are reconciled for every route kind that can reference it.
func TestRouteBackendEventsForReconcile(t *testing.T) {
	backendName := types.NamespacedName{Namespace: "default", Name: "backend"}
	serviceRef := test.GetServiceBackendRef(backendName, 80)
	serviceImportRef := test.GetServiceImportBackendRef(backendName, 80)

	routeMeta := metav1.ObjectMeta{Namespace: "default", Name: "route"}
	routes := []struct {
		kind string
		new  func(ref gwapiv1.BackendObjectReference) client.Object
	}{
		{
			kind: resource.KindHTTPRoute,
			new: func(ref gwapiv1.BackendObjectReference) client.Object {
				return &gwapiv1.HTTPRoute{ObjectMeta: routeMeta, Spec: gwapiv1.HTTPRouteSpec{Rules: []gwapiv1.HTTPRouteRule{
					{BackendRefs: []gwapiv1.HTTPBackendRef{{BackendRef: gwapiv1.BackendRef{BackendObjectReference: ref}}}},
				}}}
			},
		},
		{
			kind: resource.KindGRPCRoute,
			new: func(ref gwapiv1.BackendObjectReference) client.Object {
				return &gwapiv1.GRPCRoute{ObjectMeta: routeMeta, Spec: gwapiv1.GRPCRouteSpec{Rules: []gwapiv1.GRPCRouteRule{
					{BackendRefs: []gwapiv1.GRPCBackendRef{{BackendRef: gwapiv1.BackendRef{BackendObjectReference: ref}}}},
				}}}
			},
		},
		{
			kind: resource.KindTLSRoute,
			new: func(ref gwapiv1.BackendObjectReference) client.Object {
				return &gwapiv1.TLSRoute{ObjectMeta: routeMeta, Spec: gwapiv1.TLSRouteSpec{Rules: []gwapiv1.TLSRouteRule{
					{BackendRefs: []gwapiv1.BackendRef{{BackendObjectReference: ref}}},
				}}}
			},
		},
		{
			kind: resource.KindTCPRoute,
			new: func(ref gwapiv1.BackendObjectReference) client.Object {
				return &gwapiv1.TCPRoute{ObjectMeta: routeMeta, Spec: gwapiv1.TCPRouteSpec{Rules: []gwapiv1.TCPRouteRule{
					{BackendRefs: []gwapiv1.BackendRef{{BackendObjectReference: ref}}},
				}}}
			},
		},
		{
			kind: resource.KindUDPRoute,
			new: func(ref gwapiv1.BackendObjectReference) client.Object {
				return &gwapiv1.UDPRoute{ObjectMeta: routeMeta, Spec: gwapiv1.UDPRouteSpec{Rules: []gwapiv1.UDPRouteRule{
					{BackendRefs: []gwapiv1.BackendRef{{BackendObjectReference: ref}}},
				}}}
			},
		},
	}

	newReconciler := func(route client.Object) *gatewayAPIReconciler {
		return &gatewayAPIReconciler{
			classController:    egv1a1.GatewayControllerName,
			log:                logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
			grpcRouteCRDExists: true,
			tlsRouteCRDExists:  true,
			tcpRouteCRDExists:  true,
			udpRouteCRDExists:  true,
			client: fakeclient.NewClientBuilder().
				WithScheme(envoygateway.GetScheme()).
				WithObjects(route).
				WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
				WithIndex(&gwapiv1.GRPCRoute{}, backendGRPCRouteIndex, backendGRPCRouteIndexFunc).
				WithIndex(&gwapiv1.TLSRoute{}, backendTLSRouteIndex, backendTLSRouteIndexFunc).
				WithIndex(&gwapiv1.TCPRoute{}, backendTCPRouteIndex, backendTCPRouteIndexFunc).
				WithIndex(&gwapiv1.UDPRoute{}, backendUDPRouteIndex, backendUDPRouteIndexFunc).
				Build(),
		}
	}

	for _, route := range routes {
		t.Run(route.kind+" with Service", func(t *testing.T) {
			r := newReconciler(route.new(serviceRef))
			require.True(t, r.validateEndpointSliceForReconcile(
				test.GetEndpointSlice(types.NamespacedName{Namespace: "default", Name: "slice"}, backendName.Name, false)))
		})

		t.Run(route.kind+" with ServiceImport", func(t *testing.T) {
			r := newReconciler(route.new(serviceImportRef))
			for name, expect := range map[string]bool{backendName.Name: true, "other": false} {
				require.Equal(t, expect, r.validateServiceImportForReconcile(&mcsapiv1a1.ServiceImport{
					ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: name},
				}), "ServiceImport %s", name)
				require.Equal(t, expect, r.validateEndpointSliceForReconcile(
					test.GetEndpointSlice(types.NamespacedName{Namespace: "default", Name: "slice"}, name, true)),
					"EndpointSlice of ServiceImport %s", name)
			}
		})
	}
}
