// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/utils"
)

func sendError(ctx context.Context, errChan chan<- error, err error) {
	select {
	case <-ctx.Done():
	case errChan <- err:
	}
}

// updateStatusFromSubscriptions starts workers that write gateway API object status updates to the Kubernetes API server.
func (r *gatewayAPIReconciler) updateStatusFromSubscriptions(ctx context.Context, extensionManagerEnabled bool) *sync.WaitGroup {
	var workers sync.WaitGroup

	// GatewayClass object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.GatewayClassStatusMessageName},
			r.subscriptions.gatewayClassStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.GatewayClassStatus], _ chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}

				r.statusUpdater.Send(ctx, Update{
					NamespacedName: update.Key,
					Resource:       new(gwapiv1.GatewayClass),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						gc, ok := obj.(*gwapiv1.GatewayClass)
						if !ok {
							panic(fmt.Sprintf("unsupported object type %T", obj))
						}
						valCopy := update.Value.DeepCopy()
						setLastTransitionTimeInConditions(valCopy.Conditions, metav1.Now())
						gcCopy := &gwapiv1.GatewayClass{
							TypeMeta:   gc.TypeMeta,
							ObjectMeta: gc.ObjectMeta,
							Spec:       gc.Spec,
							Status:     *valCopy,
						}
						return gcCopy
					}),
				})
			},
		)
		r.log.Info("gatewayclass status subscriber shutting down")
	})

	// Gateway object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.GatewayStatusMessageName},
			r.subscriptions.gatewayStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.GatewayStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				r.gatewayStatusMu.Lock()
				defer r.gatewayStatusMu.Unlock()
				// Get gateway object
				gtw := new(gwapiv1.Gateway)
				if err := r.client.Get(ctx, update.Key, gtw); err != nil {
					r.log.Error(err, "gateway not found", "namespace", gtw.Namespace, "name", gtw.Name)
					sendError(ctx, errChan, err)
					return
				}
				translatedStatus := update.Value
				if r.resources != nil {
					if latest, ok := r.resources.GatewayStatuses.Load(update.Key); ok && latest != nil {
						translatedStatus = latest
					}
				}
				// Set the updated Status and call the status update
				gtw.Status = *translatedStatus.DeepCopy()
				r.updateStatusForGateway(ctx, gtw)
			},
		)
		r.log.Info("gateway status subscriber shutting down")
	})

	// HTTPRoute object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.HTTPRouteStatusMessageName},
			r.subscriptions.httpRouteStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.HTTPRouteStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(gwapiv1.HTTPRoute),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						h, ok := obj.(*gwapiv1.HTTPRoute)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForRouteStatus(&valCopy.RouteStatus, metav1.Now())
						hCopy := &gwapiv1.HTTPRoute{
							TypeMeta:   h.TypeMeta,
							ObjectMeta: h.ObjectMeta,
							Spec:       h.Spec,
							Status: gwapiv1.HTTPRouteStatus{
								RouteStatus: gwapiv1.RouteStatus{
									Parents: mergeRouteParentStatus(h.Namespace, r.classController, h.Status.Parents, valCopy.Parents, h.Spec.ParentRefs),
								},
							},
						}
						return hCopy
					}),
				})
			},
		)
		r.log.Info("httpRoute status subscriber shutting down")
	})

	// GRPCRoute object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.GRPCRouteStatusMessageName},
			r.subscriptions.grpcRouteStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.GRPCRouteStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(gwapiv1.GRPCRoute),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						g, ok := obj.(*gwapiv1.GRPCRoute)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForRouteStatus(&valCopy.RouteStatus, metav1.Now())
						gCopy := &gwapiv1.GRPCRoute{
							TypeMeta:   g.TypeMeta,
							ObjectMeta: g.ObjectMeta,
							Spec:       g.Spec,
							Status: gwapiv1.GRPCRouteStatus{
								RouteStatus: gwapiv1.RouteStatus{
									Parents: mergeRouteParentStatus(g.Namespace, r.classController, g.Status.Parents, valCopy.Parents, g.Spec.ParentRefs),
								},
							},
						}
						return gCopy
					}),
				})
			},
		)
		r.log.Info("grpcRoute status subscriber shutting down")
	})

	// TLSRoute object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.TLSRouteStatusMessageName},
			r.subscriptions.tlsRouteStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.TLSRouteStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(gwapiv1.TLSRoute),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*gwapiv1.TLSRoute)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForRouteStatus(&valCopy.RouteStatus, metav1.Now())
						tCopy := &gwapiv1.TLSRoute{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.TLSRouteStatus{
								RouteStatus: gwapiv1.RouteStatus{
									Parents: mergeRouteParentStatus(t.Namespace, r.classController, t.Status.Parents, valCopy.Parents, t.Spec.ParentRefs),
								},
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("tlsRoute status subscriber shutting down")
	})

	// TCPRoute object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.TCPRouteStatusMessageName},
			r.subscriptions.tcpRouteStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.TCPRouteStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(gwapiv1.TCPRoute),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*gwapiv1.TCPRoute)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForRouteStatus(&valCopy.RouteStatus, metav1.Now())
						tCopy := &gwapiv1.TCPRoute{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.TCPRouteStatus{
								RouteStatus: gwapiv1.RouteStatus{
									Parents: mergeRouteParentStatus(t.Namespace, r.classController, t.Status.Parents, valCopy.Parents, t.Spec.ParentRefs),
								},
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("tcpRoute status subscriber shutting down")
	})

	// UDPRoute object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.UDPRouteStatusMessageName},
			r.subscriptions.udpRouteStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.UDPRouteStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(gwapiv1.UDPRoute),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						u, ok := obj.(*gwapiv1.UDPRoute)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForRouteStatus(&valCopy.RouteStatus, metav1.Now())
						uCopy := &gwapiv1.UDPRoute{
							TypeMeta:   u.TypeMeta,
							ObjectMeta: u.ObjectMeta,
							Spec:       u.Spec,
							Status: gwapiv1.UDPRouteStatus{
								RouteStatus: gwapiv1.RouteStatus{
									Parents: mergeRouteParentStatus(u.Namespace, r.classController, u.Status.Parents, valCopy.Parents, u.Spec.ParentRefs),
								},
							},
						}
						return uCopy
					}),
				})
			},
		)
		r.log.Info("udpRoute status subscriber shutting down")
	})

	// ListenerSet object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.ListenerSetStatusMessageName},
			r.subscriptions.listenerSetStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.ListenerSetStatus], errChan chan error) {
				if update.Delete {
					return
				}
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: update.Key,
					Resource:       new(gwapiv1.ListenerSet),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						xls, ok := obj.(*gwapiv1.ListenerSet)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						statusCopy := update.Value.DeepCopy()
						setLastTransitionTimeInConditions(statusCopy.Conditions, metav1.Now())
						for i := range statusCopy.Listeners {
							setLastTransitionTimeInConditions(statusCopy.Listeners[i].Conditions, metav1.Now())
						}
						return &gwapiv1.ListenerSet{
							TypeMeta:   xls.TypeMeta,
							ObjectMeta: xls.ObjectMeta,
							Spec:       xls.Spec,
							Status:     *statusCopy,
						}
					}),
				})
			},
		)
		r.log.Info("listenerSet status subscriber shutting down")
	})

	// EnvoyPatchPolicy object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.EnvoyPatchPolicyStatusMessageName},
			r.subscriptions.envoyPatchPolicyStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.PolicyStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(egv1a1.EnvoyPatchPolicy),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*egv1a1.EnvoyPatchPolicy)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForPolicyStatus(valCopy, metav1.Now())
						tCopy := &egv1a1.EnvoyPatchPolicy{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.PolicyStatus{
								Ancestors: mergePolicyAncestorStatus(t.Namespace, r.classController, t.Status.Ancestors, valCopy.Ancestors),
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("envoyPatchPolicy status subscriber shutting down")
	})

	// ClientTrafficPolicy object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.ClientTrafficPolicyStatusMessageName},
			r.subscriptions.clientTrafficPolicyStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.PolicyStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(egv1a1.ClientTrafficPolicy),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*egv1a1.ClientTrafficPolicy)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForPolicyStatus(valCopy, metav1.Now())
						tCopy := &egv1a1.ClientTrafficPolicy{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.PolicyStatus{
								Ancestors: mergePolicyAncestorStatus(t.Namespace, r.classController, t.Status.Ancestors, valCopy.Ancestors),
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("clientTrafficPolicy status subscriber shutting down")
	})

	// BackendTrafficPolicy object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.BackendTrafficPolicyStatusMessageName},
			r.subscriptions.backendTrafficPolicyStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.PolicyStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(egv1a1.BackendTrafficPolicy),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*egv1a1.BackendTrafficPolicy)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForPolicyStatus(valCopy, metav1.Now())
						tCopy := &egv1a1.BackendTrafficPolicy{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.PolicyStatus{
								Ancestors: mergePolicyAncestorStatus(t.Namespace, r.classController, t.Status.Ancestors, valCopy.Ancestors),
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("backendTrafficPolicy status subscriber shutting down")
	})

	// SecurityPolicy object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.SecurityPolicyStatusMessageName},
			r.subscriptions.securityPolicyStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.PolicyStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(egv1a1.SecurityPolicy),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*egv1a1.SecurityPolicy)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForPolicyStatus(valCopy, metav1.Now())
						tCopy := &egv1a1.SecurityPolicy{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.PolicyStatus{
								Ancestors: mergePolicyAncestorStatus(t.Namespace, r.classController, t.Status.Ancestors, valCopy.Ancestors),
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("securityPolicy status subscriber shutting down")
	})

	// BackendTLSPolicy object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{
				Runner:  string(egv1a1.LogComponentProviderRunner),
				Message: message.BackendTLSPolicyStatusMessageName,
			},
			r.subscriptions.backendTLSPolicyStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.PolicyStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(gwapiv1.BackendTLSPolicy),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*gwapiv1.BackendTLSPolicy)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForPolicyStatus(valCopy, metav1.Now())
						tCopy := &gwapiv1.BackendTLSPolicy{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.PolicyStatus{
								Ancestors: mergePolicyAncestorStatus(t.Namespace, r.classController, t.Status.Ancestors, valCopy.Ancestors),
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("backendTlsPolicy status subscriber shutting down")
	})

	// EnvoyExtensionPolicy object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.EnvoyExtensionPolicyStatusMessageName},
			r.subscriptions.envoyExtensionPolicyStatuses,
			func(update message.Update[types.NamespacedName, *gwapiv1.PolicyStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(egv1a1.EnvoyExtensionPolicy),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*egv1a1.EnvoyExtensionPolicy)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForPolicyStatus(valCopy, metav1.Now())
						tCopy := &egv1a1.EnvoyExtensionPolicy{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: gwapiv1.PolicyStatus{
								Ancestors: mergePolicyAncestorStatus(t.Namespace, r.classController, t.Status.Ancestors, valCopy.Ancestors),
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("envoyExtensionPolicy status subscriber shutting down")
	})

	// Backend object status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.BackendStatusMessageName},
			r.subscriptions.backendStatuses,
			func(update message.Update[types.NamespacedName, *egv1a1.BackendStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(egv1a1.Backend),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*egv1a1.Backend)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditions(valCopy.Conditions, metav1.Now())
						tCopy := &egv1a1.Backend{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status:     *valCopy,
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("backend status subscriber shutting down")
	})

	if extensionManagerEnabled {
		// ExtensionServerPolicy object status updater
		workers.Go(func() {
			message.HandleSubscription(r.log,
				message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.ExtensionServerPoliciesStatusMessageName},
				r.subscriptions.extensionPolicyStatuses,
				func(update message.Update[message.NamespacedNameAndGVK, *gwapiv1.PolicyStatus], errChan chan error) {
					// skip delete updates.
					if update.Delete {
						return
					}
					key := update.Key
					val := update.Value
					obj := unstructured.Unstructured{}
					obj.SetGroupVersionKind(key.GroupVersionKind)

					r.statusUpdater.Send(ctx, Update{
						NamespacedName: key.NamespacedName,
						Resource:       &obj,
						Mutator: MutatorFunc(func(obj client.Object) client.Object {
							t, ok := obj.(*unstructured.Unstructured)
							if !ok {
								err := fmt.Errorf("unsupported object type %T", obj)
								sendError(ctx, errChan, err)
								panic(err)
							}
							valCopy := val.DeepCopy()
							setLastTransitionTimeInConditionsForPolicyStatus(valCopy, metav1.Now())
							valCopy.Ancestors = mergePolicyAncestorStatus(t.GetNamespace(), r.classController, unstructuredPolicyAncestors(t), valCopy.Ancestors)
							objMap := make(map[string]interface{}, len(t.Object))
							for k, v := range t.Object {
								if k != "status" {
									objMap[k] = v
								}
							}
							objMap["status"] = *valCopy
							tCopy := &unstructured.Unstructured{Object: objMap}
							return tCopy
						}),
					})
				},
			)
			r.log.Info("extensionServerPolicies status subscriber shutting down")
		})
	}

	// EnvoyProxy status updater
	workers.Go(func() {
		message.HandleSubscription(r.log,
			message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.EnvoyProxyStatusMessageName},
			r.subscriptions.envoyProxyStatuses,
			func(update message.Update[types.NamespacedName, *egv1a1.EnvoyProxyStatus], errChan chan error) {
				// skip delete updates.
				if update.Delete {
					return
				}
				key := update.Key
				val := update.Value
				r.statusUpdater.Send(ctx, Update{
					NamespacedName: key,
					Resource:       new(egv1a1.EnvoyProxy),
					Mutator: MutatorFunc(func(obj client.Object) client.Object {
						t, ok := obj.(*egv1a1.EnvoyProxy)
						if !ok {
							err := fmt.Errorf("unsupported object type %T", obj)
							sendError(ctx, errChan, err)
							panic(err)
						}
						valCopy := val.DeepCopy()
						setLastTransitionTimeInConditionsForEnvoyProxyStatus(valCopy, metav1.Now())
						tCopy := &egv1a1.EnvoyProxy{
							TypeMeta:   t.TypeMeta,
							ObjectMeta: t.ObjectMeta,
							Spec:       t.Spec,
							Status: egv1a1.EnvoyProxyStatus{
								Ancestors: valCopy.Ancestors,
							},
						}
						return tCopy
					}),
				})
			},
		)
		r.log.Info("envoyProxy status subscriber shutting down")
	})

	if r.subscriptions.xdsNACKs != nil {
		// xDS NACK gateway status updater: both Store (NACK recorded) and Delete (NACK cleared on ACK)
		// refresh the affected Gateway status(es).
		workers.Go(func() {
			message.HandleSubscription(r.log,
				message.Metadata{Runner: string(egv1a1.LogComponentProviderRunner), Message: message.XDSNACKsMessageName},
				r.subscriptions.xdsNACKs,
				func(update message.Update[string, *message.XdsNACK], errChan chan error) {
					r.handleXdsNACKUpdate(ctx, update.Key, errChan)
				},
			)
			r.log.Info("xdsNACK status subscriber shutting down")
		})
	}

	return &workers
}

// mergeRouteParentStatus merges the old and new RouteParentStatus.
// This is needed because the RouteParentStatus doesn't support strategic merge patch yet.
// specParentRefs is the route's current spec.ParentRefs, used to tell an old or new parent
// status that simply wasn't part of this reconciliation batch (keep it) apart from one whose
// parentRef has been removed from the route entirely (drop it, it's stale). The latter also
// covers new status computed for a parentRef that was removed from spec before this merge ran.
// Only entries owned by controllerName are ever dropped; entries written by other controllers
// are left for those controllers to manage.
func mergeRouteParentStatus(ns string, controllerName gwapiv1.GatewayController, old, new []gwapiv1.RouteParentStatus, specParentRefs []gwapiv1.ParentReference) []gwapiv1.RouteParentStatus {
	// Allocating with worst-case capacity to avoid reallocation.
	merged := make([]gwapiv1.RouteParentStatus, 0, len(old)+len(new))

	// An entry is identified by its parentRef and controllerName: other controllers (e.g. policy controllers)
	// may write their own entries for the same parentRef.
	//
	// Range over old status parentRefs in order:
	// 1. The entry exists in the new status: append the new one to the final status, once.
	//    Further old duplicates of it are dropped.
	// 2. The entry doesn't exist in the new status and it's not our controller: keep it,
	//    the other controller is responsible for its own entries.
	// 3. The entry doesn't exist in the new status but its parentRef is still present in the route's
	//    spec.ParentRefs: keep it. This is important for routes with multiple parent
	//    references - not all parents are updated in each reconciliation.
	// 4. The entry doesn't exist in the new status and its parentRef is no longer present in the
	//    route's spec.ParentRefs: drop it, it's a stale status left over from a removed parentRef.
	used := make([]bool, len(new))
	for _, oldP := range old {
		found := -1
		for newI, newP := range new {
			if isRouteParentStatusEqual(ns, &oldP, &newP) {
				found = newI
				break
			}
		}
		if found >= 0 {
			if !used[found] {
				used[found] = true
				merged = append(merged, new[found])
				// The incoming status may have been computed before a concurrent spec update
				// removed this parentRef, so drop it again if it's no longer referenced.
				if oldP.ControllerName == controllerName && !isReferencedBySpec(ns, oldP.ParentRef, specParentRefs) {
					merged = merged[:len(merged)-1]
				}
			}
			continue
		}

		if oldP.ControllerName != controllerName {
			merged = append(merged, oldP)
			continue
		}

		if isReferencedBySpec(ns, oldP.ParentRef, specParentRefs) {
			merged = append(merged, oldP)
		}
	}

	// Range over new status parentRefs and make sure every parentRef exists in the final status. If not, append it,
	// unless the parentRef is no longer present in the route's spec.ParentRefs. This can happen when the computed
	// status was produced before a concurrent spec update removed the parentRef; without this check that stale
	// entry would leak back into the merged status.
	for _, newP := range new {
		found := false
		for _, mergedP := range merged {
			if isRouteParentStatusEqual(ns, &newP, &mergedP) {
				found = true
				break
			}
		}

		if found {
			continue
		}

		for _, specRef := range specParentRefs {
			if gatewayapi.IsParentRefEqual(newP.ParentRef, specRef, ns) {
				merged = append(merged, newP)
				break
			}
		}
	}
	return merged
}

func isRouteParentStatusEqual(ns string, a, b *gwapiv1.RouteParentStatus) bool {
	return a.ControllerName == b.ControllerName && gatewayapi.IsParentRefEqual(a.ParentRef, b.ParentRef, ns)
}

// mergePolicyAncestorStatus merges the ancestors of the latest policy object with the computed ones.
// An entry is identified by its ancestorRef and controllerName, and entries written by other controllers
// MUST NOT be updated. The computed ancestors are complete for our controller, so stale entries of ours are removed.
// Entries of other controllers are never removed to fit in the CRD limit; ours are truncated instead.
func mergePolicyAncestorStatus(ns string, controllerName gwapiv1.GatewayController, old, new []gwapiv1.PolicyAncestorStatus) []gwapiv1.PolicyAncestorStatus {
	// The CRD allows at most status.MaxPolicyAncestors entries, and entries of other controllers MUST NOT be removed.
	// So if the merged list would exceed it, the new ancestors are truncated to the remaining slots first,
	// and the Aggregated condition is set on the last one of them.
	// See: https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#policystatus
	new = truncateOwnPolicyAncestors(controllerName, old, new)

	// Allocating with worst-case capacity to avoid reallocation.
	merged := make([]gwapiv1.PolicyAncestorStatus, 0, len(old)+len(new))
	used := make([]bool, len(new))
	// Range over old ancestors in order:
	//  1. The entry exists in the new status: append the new one to the final status, once.
	//     Further old duplicates of it are dropped.
	//  2. The entry doesn't exist in the new status and it's not our controller: append it to the final status.
	//  3. The entry doesn't exist in the new status, and it is our controller: drop it.
	//
	// Then append the new entries that weren't found in the old status.
	for _, oldA := range old {
		found := -1
		for newI, newA := range new {
			if isPolicyAncestorStatusEqual(ns, &oldA, &newA) {
				found = newI
				break
			}
		}
		switch {
		case found >= 0:
			if !used[found] {
				used[found] = true
				merged = append(merged, new[found])
			}
		case oldA.ControllerName != controllerName:
			merged = append(merged, oldA)
		}
	}

	for newI, newA := range new {
		if !used[newI] {
			merged = append(merged, newA)
		}
	}
	return merged
}

// truncateOwnPolicyAncestors truncates the new ancestors of our controller
// to the slots left by the entries of other controllers in the old ancestors.
func truncateOwnPolicyAncestors(controllerName gwapiv1.GatewayController, old, new []gwapiv1.PolicyAncestorStatus) []gwapiv1.PolicyAncestorStatus {
	others := 0
	for _, a := range old {
		if a.ControllerName != controllerName {
			others++
		}
	}
	limit := status.MaxPolicyAncestors - others
	if len(new) <= limit {
		return new
	}

	// The generation that produced the new ancestors, not the one of the latest object,
	// which may have been updated since the status was computed.
	var generation int64
	for _, a := range new {
		for _, c := range a.Conditions {
			generation = max(generation, c.ObservedGeneration)
		}
	}
	policyStatus := gwapiv1.PolicyStatus{Ancestors: new}
	status.TruncatePolicyAncestorsWithLimit(&policyStatus, string(controllerName), generation, limit)
	// The Aggregated condition is added after LastTransitionTime has been set for the new ancestors.
	if limit > 0 {
		last := &policyStatus.Ancestors[limit-1]
		if c := meta.FindStatusCondition(last.Conditions, string(egv1a1.PolicyConditionAggregated)); c != nil && c.LastTransitionTime.IsZero() {
			c.LastTransitionTime = metav1.Now()
		}
	}
	return policyStatus.Ancestors
}

// unstructuredPolicyAncestors returns the status.ancestors of an extension server policy.
// It returns nil if the object has no status or the status isn't a PolicyStatus.
func unstructuredPolicyAncestors(obj *unstructured.Unstructured) []gwapiv1.PolicyAncestorStatus {
	s, found, err := unstructured.NestedMap(obj.Object, "status")
	if err != nil || !found {
		return nil
	}
	var policyStatus gwapiv1.PolicyStatus
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(s, &policyStatus); err != nil {
		return nil
	}
	return policyStatus.Ancestors
}

func isPolicyAncestorStatusEqual(ns string, a, b *gwapiv1.PolicyAncestorStatus) bool {
	return a.ControllerName == b.ControllerName && gatewayapi.IsParentRefEqual(a.AncestorRef, b.AncestorRef, ns)
}

// isReferencedBySpec returns true if ref is equal to any of the route's spec.ParentRefs.
func isReferencedBySpec(ns string, ref gwapiv1.ParentReference, specParentRefs []gwapiv1.ParentReference) bool {
	for _, specRef := range specParentRefs {
		if gatewayapi.IsParentRefEqual(ref, specRef, ns) {
			return true
		}
	}
	return false
}

func (r *gatewayAPIReconciler) updateStatusForGateway(ctx context.Context, gtw *gwapiv1.Gateway) {
	r.enqueueGatewayStatusUpdate(ctx, gtw, false)
}

func (r *gatewayAPIReconciler) enqueueGatewayStatusUpdate(ctx context.Context, gtw *gwapiv1.Gateway, requireTranslatedStatus bool) {
	// nil check for unit tests.
	if r.statusUpdater == nil {
		return
	}

	// Pre-fetch the backing Envoy workload, Service, and node addresses before queueing
	// the mutation so they are available even if GatewayStatuses transitions to Accepted
	// before the queued mutator executes.
	envoyObj, err := r.envoyObjectForGateway(ctx, gtw)
	if err != nil {
		r.log.Info("failed to get Deployment for gateway",
			"namespace", gtw.Namespace, "name", gtw.Name)
	}

	svc, err := r.envoyServiceForGateway(ctx, gtw)
	if err != nil {
		r.log.Info("failed to get Service for gateway",
			"namespace", gtw.Namespace, "name", gtw.Name)
	}

	var nodeAddrs status.NodeAddresses
	if r.store != nil {
		nodeAddrs = r.nodeAddressesForGateway(ctx, gtw, svc)
	}
	isInfraRemote := r.envoyGateway != nil && apihelpers.IsInfraManagedRemotely(r.envoyGateway.Provider)

	key := utils.NamespacedName(gtw)
	fallbackStatus := gtw.Status.DeepCopy()
	fallbackGeneration := gtw.Generation

	// publish status
	r.statusUpdater.Send(ctx, Update{
		NamespacedName: key,
		Resource:       new(gwapiv1.Gateway),
		Mutator: MutatorFunc(func(obj client.Object) client.Object {
			g, ok := obj.(*gwapiv1.Gateway)
			if !ok {
				panic(fmt.Sprintf("unsupported object type %T", obj))
			}

			baseStatus := fallbackStatus.DeepCopy()
			if r.resources != nil {
				if latest, ok := r.resources.GatewayStatuses.Load(key); ok && latest != nil {
					baseStatus = latest.DeepCopy()
				} else if requireTranslatedStatus {
					// Gateway was removed from GatewayStatuses before this NACK refresh ran;
					// return the live object unchanged so a stale status is never written.
					return g.DeepCopy()
				}
			}

			observedGen := gatewayStatusObservedGeneration(baseStatus, fallbackGeneration)
			computed := &gwapiv1.Gateway{
				TypeMeta:   g.TypeMeta,
				ObjectMeta: g.ObjectMeta,
				Spec:       g.Spec,
				Status:     *baseStatus,
			}
			computed.Generation = observedGen

			if status.GatewayAccepted(computed) {
				// Not already explicitly rejected (e.g. invalid EnvoyProxy/address) earlier in translation,
				// so derive Accepted from the per-listener Accepted conditions the translator already set.
				// TODO (huabing): this is tricky and confusing for later readers, we should remove this and set the accepted condition
				// to true in the Gateway API translator
				status.UpdateGatewayStatusAccepted(computed)
				// update address field and programmed condition
				status.UpdateGatewayStatusProgrammedCondition(computed, svc, envoyObj, nodeAddrs, isInfraRemote)
			}

			// Apply the NACK overlay serially inside the mutator so concurrent updates from
			// gatewayStatuses and xdsNACKs cannot overwrite a newer GatewayStatuses or XdsNACKs state.
			if status.GatewayAccepted(computed) && r.resources != nil {
				if nack, ok := r.resources.XdsNACKs.Load(r.irKeyForGateway(computed)); ok && nack != nil {
					status.UpdateGatewayStatusXdsNACKCondition(computed, nack.Message)
				}
			}

			now := metav1.Now()
			setLastTransitionTimeInConditions(computed.Status.Conditions, now)
			for i := range computed.Status.Listeners {
				setLastTransitionTimeInConditions(computed.Status.Listeners[i].Conditions, now)
			}

			return &gwapiv1.Gateway{
				TypeMeta:   g.TypeMeta,
				ObjectMeta: g.ObjectMeta,
				Spec:       g.Spec,
				Status:     status.MergeGatewayStatus(&g.Status, &computed.Status),
			}
		}),
	})
}

func gatewayStatusObservedGeneration(st *gwapiv1.GatewayStatus, fallback int64) int64 {
	var gen int64
	for i := range st.Conditions {
		gen = max(gen, st.Conditions[i].ObservedGeneration)
	}
	for i := range st.Listeners {
		for j := range st.Listeners[i].Conditions {
			gen = max(gen, st.Listeners[i].Conditions[j].ObservedGeneration)
		}
	}
	if gen > 0 {
		return gen
	}
	return fallback
}

// irKeyForGateway returns the xDS IR key corresponding to gtw, accounting for mergeGateways mode.
func (r *gatewayAPIReconciler) irKeyForGateway(gtw *gwapiv1.Gateway) string {
	if r.isGatewayClassMerged(string(gtw.Spec.GatewayClassName)) {
		return string(gtw.Spec.GatewayClassName)
	}
	return fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name)
}

// handleXdsNACKUpdate refreshes the status of the Gateway(s) backed by irKey when an xDS NACK
// is recorded or cleared. In standard mode irKey is "<namespace>/<name>"; in mergeGateways mode
// irKey is the GatewayClass name.
func (r *gatewayAPIReconciler) handleXdsNACKUpdate(ctx context.Context, irKey string, errChan chan error) {
	refreshGateway := func(gwKey types.NamespacedName) {
		r.gatewayStatusMu.Lock()
		defer r.gatewayStatusMu.Unlock()

		var existing *gwapiv1.GatewayStatus
		if r.resources != nil {
			var ok bool
			existing, ok = r.resources.GatewayStatuses.Load(gwKey)
			if !ok || existing == nil {
				return
			}
		}

		gtw := new(gwapiv1.Gateway)
		if err := r.client.Get(ctx, gwKey, gtw); err != nil {
			if kerrors.IsNotFound(err) {
				return
			}
			r.log.Error(err, "failed to get gateway for xDS NACK update", "namespace", gwKey.Namespace, "name", gwKey.Name)
			sendError(ctx, errChan, err)
			return
		}
		if existing != nil {
			gtw.Status = *existing.DeepCopy()
		}
		r.enqueueGatewayStatusUpdate(ctx, gtw, true)
	}

	if namespace, name, ok := strings.Cut(irKey, "/"); ok {
		refreshGateway(types.NamespacedName{Namespace: namespace, Name: name})
		return
	}

	gateways := new(gwapiv1.GatewayList)
	if err := r.client.List(ctx, gateways, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(classGatewayIndex, irKey),
	}); err != nil {
		r.log.Error(err, "failed to list gateways for merged GatewayClass xDS NACK update", "gatewayClass", irKey)
		sendError(ctx, errChan, err)
		return
	}
	for i := range gateways.Items {
		refreshGateway(utils.NamespacedName(&gateways.Items[i]))
	}
}

// nodeAddressesForGateway returns the node addresses to use for the gateway status.
// For NodePort services with externalTrafficPolicy: Local, only nodes with a Ready
// endpoint are returned; otherwise all cluster node addresses are returned.
func (r *gatewayAPIReconciler) nodeAddressesForGateway(ctx context.Context, gtw *gwapiv1.Gateway, svc *corev1.Service) status.NodeAddresses {
	if svc != nil && svc.Spec.Type == corev1.ServiceTypeNodePort &&
		svc.Spec.ExternalTrafficPolicy == corev1.ServiceExternalTrafficPolicyTypeLocal {
		nodeNames, err := r.envoyEndpointNodeNamesForService(ctx, svc)
		if err != nil {
			r.log.Info("failed to list EndpointSlices for gateway node filtering",
				"namespace", gtw.Namespace, "name", gtw.Name, "error", err)
			return r.store.listNodeAddresses()
		}
		return r.store.listNodeAddressesForNodes(nodeNames)
	}
	return r.store.listNodeAddresses()
}

// envoyEndpointNodeNamesForService returns the names of nodes that have a Ready
// endpoint in the EndpointSlices for the given service.
func (r *gatewayAPIReconciler) envoyEndpointNodeNamesForService(ctx context.Context, svc *corev1.Service) ([]string, error) {
	epSlices := &discoveryv1.EndpointSliceList{}
	if err := r.client.List(ctx, epSlices, &client.ListOptions{
		Namespace:     svc.Namespace,
		LabelSelector: labels.SelectorFromSet(labels.Set{discoveryv1.LabelServiceName: svc.Name}),
	}); err != nil {
		return nil, err
	}
	seen := sets.New[string]()
	for i := range epSlices.Items {
		for j := range epSlices.Items[i].Endpoints {
			ep := &epSlices.Items[i].Endpoints[j]
			if ep.NodeName != nil && *ep.NodeName != "" &&
				(ep.Conditions.Ready == nil || *ep.Conditions.Ready) {
				seen.Insert(*ep.NodeName)
			}
		}
	}
	return sets.List(seen), nil
}

// setLastTransitionTimeInConditions sets LastTransitionTime to the given time for all conditions in a slice
func setLastTransitionTimeInConditions(conditions []metav1.Condition, now metav1.Time) {
	for i := range conditions {
		conditions[i].LastTransitionTime = now
	}
}

// setLastTransitionTimeInConditionsForPolicyStatus sets LastTransitionTime for Policy status conditions
func setLastTransitionTimeInConditionsForPolicyStatus(status *gwapiv1.PolicyStatus, now metav1.Time) {
	for i := range status.Ancestors {
		setLastTransitionTimeInConditions(status.Ancestors[i].Conditions, now)
	}
}

func setLastTransitionTimeInConditionsForEnvoyProxyStatus(status *egv1a1.EnvoyProxyStatus, now metav1.Time) {
	for i := range status.Ancestors {
		setLastTransitionTimeInConditions(status.Ancestors[i].Conditions, now)
	}
}

// setLastTransitionTimeInConditionsForRouteStatus sets LastTransitionTime for Route status conditions
func setLastTransitionTimeInConditionsForRouteStatus(status *gwapiv1.RouteStatus, now metav1.Time) {
	for i := range status.Parents {
		setLastTransitionTimeInConditions(status.Parents[i].Conditions, now)
	}
}
