// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
)

const (
	gatewayClassFinalizer = gwapiv1.GatewayClassFinalizerGatewaysExist
)

// cachedConfigMapKeys defines the keys to keep in ConfigMap data cache
var cachedConfigMapKeys = map[string]bool{
	gatewayapi.JWKSConfigMapKey:            true,
	gatewayapi.LuaConfigMapKey:             true,
	gatewayapi.ResponseBodyConfigMapKey:    true,
	gatewayapi.CACertKey:                   true,
	gatewayapi.CRLKey:                      true,
	gatewayapi.ProtoDescriptorConfigMapKey: true,
}

type ObjectKindNamespacedName struct {
	group     string
	kind      string
	namespace string
	name      string
}

// referenceGrantFromGroup returns the API group of a resource kind that Envoy Gateway processes as
// the source of a cross-namespace reference. Kinds that aren't defined by Gateway API are Envoy
// Gateway's own.
func referenceGrantFromGroup(kind string) string {
	switch kind {
	case resource.KindGateway,
		resource.KindListenerSet,
		resource.KindHTTPRoute,
		resource.KindGRPCRoute,
		resource.KindTLSRoute,
		resource.KindTCPRoute,
		resource.KindUDPRoute,
		resource.KindBackendTLSPolicy:
		return gwapiv1.GroupName
	default:
		return egv1a1.GroupName
	}
}

// validateParentRefs validates the provided routeParentReferences, returning the
// referenced Gateways managed by Envoy Gateway. The only supported parentRef
// is a Gateway.
func validateParentRefs(ctx context.Context, client client.Client, namespace string,
	gatewayClassController gwapiv1.GatewayController,
	routeParentReferences []gwapiv1.ParentReference,
) ([]gwapiv1.Gateway, error) {
	var gateways []gwapiv1.Gateway
	for i := range routeParentReferences {
		ref := routeParentReferences[i]
		if ref.Kind != nil && *ref.Kind != "Gateway" {
			return nil, fmt.Errorf("invalid Kind %q", *ref.Kind)
		}
		if ref.Group != nil && *ref.Group != gwapiv1.GroupName {
			return nil, fmt.Errorf("invalid Group %q", *ref.Group)
		}

		// Ensure the referenced Gateway exists, using the route's namespace unless
		// specified by the parentRef.
		ns := namespace
		if ref.Namespace != nil {
			ns = string(*ref.Namespace)
		}
		gwKey := types.NamespacedName{
			Namespace: ns,
			Name:      string(ref.Name),
		}

		gw := new(gwapiv1.Gateway)
		if err := client.Get(ctx, gwKey, gw); err != nil {
			return nil, fmt.Errorf("failed to get gateway %s/%s: %w", gwKey.Namespace, gwKey.Name, err)
		}

		gcKey := types.NamespacedName{Name: string(gw.Spec.GatewayClassName)}
		gc := new(gwapiv1.GatewayClass)
		if err := client.Get(ctx, gcKey, gc); err != nil {
			return nil, fmt.Errorf("failed to get gatewayclass %s: %w", gcKey.Name, err)
		}
		if gc.Spec.ControllerName == gatewayClassController {
			gateways = append(gateways, *gw)
		}
	}

	return gateways, nil
}

type controlledClasses struct {
	// matchedClasses holds all GatewayClass objects with matching controllerName.
	matchedClasses []*gwapiv1.GatewayClass
}

func (cc *controlledClasses) addMatch(gc *gwapiv1.GatewayClass) {
	cc.matchedClasses = append(cc.matchedClasses, gc)
}

func (cc *controlledClasses) removeMatch(gc *gwapiv1.GatewayClass) {
	// First remove gc from matchedClasses.
	for i, matchedGC := range cc.matchedClasses {
		if matchedGC.Name == gc.Name {
			cc.matchedClasses[i] = cc.matchedClasses[len(cc.matchedClasses)-1]
			cc.matchedClasses = cc.matchedClasses[:len(cc.matchedClasses)-1]
			break
		}
	}
}

// terminatesTLS returns true if the provided gateway contains a listener configured
// for TLS termination.
func terminatesTLS(listener *gwapiv1.Listener) bool {
	if listener.TLS != nil &&
		(listener.Protocol == gwapiv1.HTTPSProtocolType ||
			listener.Protocol == gwapiv1.TLSProtocolType) &&
		listener.TLS.Mode != nil &&
		*listener.TLS.Mode == gwapiv1.TLSModeTerminate {
		return true
	}
	return false
}

func isListenerEntryTerminatesTLS(listenerEntry *gwapiv1.ListenerEntry) bool {
	if listenerEntry.TLS != nil &&
		(listenerEntry.Protocol == gwapiv1.HTTPSProtocolType ||
			listenerEntry.Protocol == gwapiv1.TLSProtocolType) &&
		listenerEntry.TLS.Mode != nil &&
		*listenerEntry.TLS.Mode == gwapiv1.TLSModeTerminate {
		return true
	}
	return false
}

// refsSecret returns true if ref refers to a Secret.
func refsSecret(ref *gwapiv1.SecretObjectReference) bool {
	return (ref.Group == nil || *ref.Group == corev1.GroupName) &&
		(ref.Kind == nil || *ref.Kind == resource.KindSecret)
}

// validateBackendRef validates that ref is a reference to a local Service.
// TODO: Add support for:
//   - Validating weights.
//   - Validating ports.
//   - Referencing HTTPRoutes.
func validateBackendRef(ref *gwapiv1.BackendRef) error {
	switch {
	case ref == nil:
		return nil
	case gatewayapi.GroupDerefOr(ref.Group, corev1.GroupName) != corev1.GroupName && gatewayapi.GroupDerefOr(ref.Group, corev1.GroupName) != mcsapiv1a1.GroupName && gatewayapi.GroupDerefOr(ref.Group, corev1.GroupName) != egv1a1.GroupName:
		return fmt.Errorf("invalid group; must be nil, empty string %q or %q", mcsapiv1a1.GroupName, egv1a1.GroupName)
	case gatewayapi.KindDerefOr(ref.Kind, resource.KindService) != resource.KindService && gatewayapi.KindDerefOr(ref.Kind, resource.KindService) != resource.KindServiceImport && gatewayapi.KindDerefOr(ref.Kind, resource.KindService) != egv1a1.KindBackend:
		return fmt.Errorf("invalid kind %q; must be %q, %q or %q",
			*ref.Kind, resource.KindService, resource.KindServiceImport, egv1a1.KindBackend)
	}

	return nil
}

// refsEnvoyProxy returns true if the provided GatewayClass references an EnvoyProxy.
func refsEnvoyProxy(gc *gwapiv1.GatewayClass) bool {
	if gc == nil {
		return false
	}

	return gc.Spec.ParametersRef != nil &&
		string(gc.Spec.ParametersRef.Group) == egv1a1.GroupVersion.Group &&
		gc.Spec.ParametersRef.Kind == egv1a1.KindEnvoyProxy &&
		len(gc.Spec.ParametersRef.Name) > 0
}

// classAccepted returns true if the provided GatewayClass is accepted.
func classAccepted(gc *gwapiv1.GatewayClass) bool {
	if gc == nil {
		return false
	}

	for _, cond := range gc.Status.Conditions {
		if cond.Type == string(gwapiv1.GatewayClassConditionStatusAccepted) &&
			cond.Status == metav1.ConditionTrue {
			return true
		}
	}

	return false
}

// expectedAndFirstFallbackFilter filters a data map to only keep expected keys plus the first key for fallback.
func expectedAndFirstFallbackFilter[T any](data map[string]T, expectedKeys map[string]bool) map[string]T {
	filtered := make(map[string]T, min(len(expectedKeys)+1, len(data)))
	firstFallbackKey := "" // to track lexicographically first key for fallback
	for k := range data {
		if expectedKeys[k] {
			filtered[k] = data[k]
		}
		if firstFallbackKey == "" || k < firstFallbackKey {
			firstFallbackKey = k
		}
	}
	filtered[firstFallbackKey] = data[firstFallbackKey]
	return filtered
}

// transformConfigMapData filters ConfigMap data to only keep needed keys to reduce memory usage.
func transformConfigMapData(obj interface{}) (interface{}, error) {
	cm, ok := obj.(*corev1.ConfigMap)
	if !ok || len(cm.Data) <= 1 {
		return obj, nil
	}

	cm.Data = expectedAndFirstFallbackFilter(cm.Data, cachedConfigMapKeys)
	return cm, nil
}

// transformNode replaces a Node with a slim copy that keeps only the fields
// the provider reads, to reduce memory usage on large clusters:
//   - metadata.name, used as the cache key and store key
//   - status.addresses, used to compute NodePort Gateway addresses
//   - the topology.kubernetes.io/zone label, used by the topology injector
//
// UID, resourceVersion, generation and the creation/deletion timestamps are
// kept as well because informers and predicates rely on them.
// Everything else, such as other labels, annotations, spec and
// status.images, is dropped.
func transformNode(obj interface{}) (interface{}, error) {
	node, ok := obj.(*corev1.Node)
	if !ok {
		return obj, nil
	}

	slim := &corev1.Node{
		TypeMeta: node.TypeMeta,
		ObjectMeta: metav1.ObjectMeta{
			Name:              node.Name,
			UID:               node.UID,
			ResourceVersion:   node.ResourceVersion,
			Generation:        node.Generation,
			CreationTimestamp: node.CreationTimestamp,
			DeletionTimestamp: node.DeletionTimestamp,
		},
		Status: corev1.NodeStatus{
			Addresses: node.Status.Addresses,
		},
	}
	if zone, ok := node.Labels[corev1.LabelTopologyZone]; ok {
		slim.Labels = map[string]string{corev1.LabelTopologyZone: zone}
	}

	return slim, nil
}

// composeTransforms chains multiple transform functions together.
func composeTransforms(transforms ...toolscache.TransformFunc) toolscache.TransformFunc {
	return func(obj interface{}) (interface{}, error) {
		var err error
		for _, transform := range transforms {
			if transform == nil {
				continue
			}
			obj, err = transform(obj)
			if err != nil {
				return nil, err
			}
		}
		return obj, nil
	}
}
