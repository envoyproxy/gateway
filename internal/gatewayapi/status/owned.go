// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package status

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

// OwnedGatewayConditionTypes are the Gateway condition types Envoy Gateway is responsible for.
// Conditions of any other type are written by other controllers, and Envoy Gateway MUST NOT
// remove, change or reorder them.
// See: https://gateway-api.sigs.k8s.io/reference/spec/#gatewaystatus
var OwnedGatewayConditionTypes = sets.New(
	// Gateway API condition types.
	string(gwapiv1.GatewayConditionAccepted),
	string(gwapiv1.GatewayConditionProgrammed),
	string(gwapiv1.GatewayConditionResolvedRefs),
	string(gwapiv1.GatewayConditionAddressesAssigned),
	string(gwapiv1.GatewayConditionInsecureFrontendValidationMode),
	// Envoy Gateway condition types: none yet. Add any new Envoy Gateway
	// Gateway condition type here, otherwise it is kept as a foreign condition.
)

// OwnedListenerConditionTypes are the Listener condition types Envoy Gateway is responsible for.
// Conditions of any other type are written by other controllers, and Envoy Gateway MUST NOT
// remove, change or reorder them.
// See: https://gateway-api.sigs.k8s.io/reference/spec/#listenerstatus
var OwnedListenerConditionTypes = sets.New(
	// Gateway API condition types.
	string(gwapiv1.ListenerConditionAccepted),
	string(gwapiv1.ListenerConditionProgrammed),
	string(gwapiv1.ListenerConditionResolvedRefs),
	string(gwapiv1.ListenerConditionConflicted),
	string(gwapiv1.ListenerConditionOverlappingTLSConfig),
	// Envoy Gateway condition types: none yet. Add any new Envoy Gateway
	// Listener condition type here, otherwise it is kept as a foreign condition.
)

// OwnedGatewayClassConditionTypes are the GatewayClass condition types Envoy Gateway is responsible for.
// Conditions of any other type are written by other controllers, and Envoy Gateway MUST NOT
// remove, change or reorder them.
// See: https://gateway-api.sigs.k8s.io/reference/spec/#gatewayclassstatus
var OwnedGatewayClassConditionTypes = sets.New(
	// Gateway API condition types.
	string(gwapiv1.GatewayClassConditionStatusAccepted),
	string(gwapiv1.GatewayClassConditionStatusSupportedVersion),
	// Envoy Gateway condition types: none yet. Add any new Envoy Gateway
	// GatewayClass condition type here, otherwise it is kept as a foreign condition.
)

// OwnedRouteConditionTypes are the condition types of a route parent status entry
// Envoy Gateway is responsible for. Conditions of any other type are written by other
// controllers, and Envoy Gateway MUST NOT remove, change or reorder them.
// See: https://gateway-api.sigs.k8s.io/reference/spec/#routeparentstatus
var OwnedRouteConditionTypes = sets.New(
	// Gateway API condition types.
	string(gwapiv1.RouteConditionAccepted),
	string(gwapiv1.RouteConditionResolvedRefs),
	string(gwapiv1.RouteConditionPartiallyInvalid),
	// Envoy Gateway condition types. Add any new Envoy Gateway route
	// condition type here, otherwise it is kept as a foreign condition.
	string(RouteConditionRouteRulesOverlap),
	string(RouteConditionBackendPriorityIneffective),
	string(RouteConditionBackendsAvailable),
	string(routeConditionAggregated),
)

// OwnedPolicyConditionTypes are the condition types of a policy ancestor status entry
// Envoy Gateway is responsible for. Conditions of any other type are written by other
// controllers, and Envoy Gateway MUST NOT remove, change or reorder them.
// See: https://gateway-api.sigs.k8s.io/reference/spec/#policyancestorstatus
var OwnedPolicyConditionTypes = sets.New(
	// Gateway API condition types.
	string(gwapiv1.PolicyConditionAccepted),
	string(gwapiv1.BackendTLSPolicyConditionResolvedRefs),
	// Envoy Gateway condition types. Add any new Envoy Gateway policy
	// condition type here, otherwise it is kept as a foreign condition.
	string(egv1a1.PolicyConditionProgrammed),
	string(egv1a1.PolicyConditionAggregated),
	string(egv1a1.PolicyConditionOverridden),
	string(egv1a1.PolicyConditionMerged),
	string(egv1a1.PolicyConditionWarning),
)

// OwnedListenerSetConditionTypes are the ListenerSet condition types Envoy Gateway is responsible for.
// Conditions of any other type are written by other controllers, and Envoy Gateway MUST NOT
// remove, change or reorder them.
// The conditions of the ListenerSet listeners use OwnedListenerConditionTypes, as they are
// computed the same way as the Gateway listeners.
// See: https://gateway-api.sigs.k8s.io/reference/spec/#listenersetstatus
var OwnedListenerSetConditionTypes = sets.New(
	// Gateway API condition types.
	string(gwapiv1.ListenerSetConditionAccepted),
	string(gwapiv1.ListenerSetConditionProgrammed),
	// Envoy Gateway condition types: none yet. Add any new Envoy Gateway
	// ListenerSet condition type here, otherwise it is kept as a foreign condition.
)

// MergeGatewayClassStatus merges the status of the latest GatewayClass object with the computed one.
// Everything but the conditions is owned by Envoy Gateway and taken from the computed status.
// The conditions owned by Envoy Gateway are taken from the computed status,
// and the foreign ones are kept from the latest object as is.
func MergeGatewayClassStatus(old, new *gwapiv1.GatewayClassStatus) gwapiv1.GatewayClassStatus {
	merged := *new.DeepCopy()
	merged.Conditions = MergeOwnedConditions(old.Conditions, new.Conditions, OwnedGatewayClassConditionTypes)
	// GatewayClass conditions are omitted when empty and read back as nil from the API server,
	// so use nil to not consider the status changed.
	if len(merged.Conditions) == 0 {
		merged.Conditions = nil
	}
	return merged
}

// MergeListenerSetStatus merges the status of the latest ListenerSet object with the computed one.
// Everything but the conditions is owned by Envoy Gateway and taken from the computed status.
// The ListenerSet and listener conditions owned by Envoy Gateway are taken from the computed status,
// and the foreign ones are kept from the latest object as is.
// Listeners are matched by name, and the status of a listener that is not computed is removed.
func MergeListenerSetStatus(old, new *gwapiv1.ListenerSetStatus) gwapiv1.ListenerSetStatus {
	merged := *new.DeepCopy()
	merged.Conditions = MergeOwnedConditions(old.Conditions, new.Conditions, OwnedListenerSetConditionTypes)
	// ListenerSet conditions are omitted when empty and read back as nil from the API server,
	// so use nil to not consider the status changed. Listener conditions are required, so
	// they are kept as an empty list.
	if len(merged.Conditions) == 0 {
		merged.Conditions = nil
	}
	for i := range merged.Listeners {
		var oldConditions []metav1.Condition
		for j := range old.Listeners {
			if old.Listeners[j].Name == merged.Listeners[i].Name {
				oldConditions = old.Listeners[j].Conditions
				break
			}
		}
		merged.Listeners[i].Conditions = MergeOwnedConditions(oldConditions, new.Listeners[i].Conditions, OwnedListenerConditionTypes)
	}
	return merged
}

// MergeRouteParentStatusEntry merges an entry of the latest route object with the computed entry
// for the same parentRef and controllerName.
// Everything but the conditions is owned by Envoy Gateway and taken from the computed entry.
// The conditions owned by Envoy Gateway are taken from the computed entry,
// and the foreign ones are kept from the latest entry as is.
func MergeRouteParentStatusEntry(old, new *gwapiv1.RouteParentStatus) gwapiv1.RouteParentStatus {
	merged := *new.DeepCopy()
	merged.Conditions = MergeOwnedConditions(old.Conditions, new.Conditions, OwnedRouteConditionTypes)
	return merged
}

// MergePolicyAncestorStatusEntry merges an entry of the latest policy object with the computed entry
// for the same ancestorRef and controllerName.
// Everything but the conditions is owned by Envoy Gateway and taken from the computed entry.
// The conditions owned by Envoy Gateway are taken from the computed entry,
// and the foreign ones are kept from the latest entry as is.
func MergePolicyAncestorStatusEntry(old, new *gwapiv1.PolicyAncestorStatus) gwapiv1.PolicyAncestorStatus {
	merged := *new.DeepCopy()
	merged.Conditions = MergeOwnedConditions(old.Conditions, new.Conditions, OwnedPolicyConditionTypes)
	return merged
}

// MergeGatewayStatus merges the status of the latest Gateway object with the computed one.
// Everything but the conditions is owned by Envoy Gateway and taken from the computed status.
// The Gateway and Listener conditions owned by Envoy Gateway are taken from the computed status,
// and the foreign ones are kept from the latest object as is.
// Listeners are matched by name, and the status of a Listener that is not computed is removed.
func MergeGatewayStatus(old, new *gwapiv1.GatewayStatus) gwapiv1.GatewayStatus {
	merged := *new.DeepCopy()
	merged.Conditions = MergeOwnedConditions(old.Conditions, new.Conditions, OwnedGatewayConditionTypes)
	// Gateway conditions are omitted when empty and read back as nil from the API server,
	// so use nil to not consider the status changed. Listener conditions are required, so
	// they are kept as an empty list.
	if len(merged.Conditions) == 0 {
		merged.Conditions = nil
	}
	for i := range merged.Listeners {
		var oldConditions []metav1.Condition
		for j := range old.Listeners {
			if old.Listeners[j].Name == merged.Listeners[i].Name {
				oldConditions = old.Listeners[j].Conditions
				break
			}
		}
		merged.Listeners[i].Conditions = MergeOwnedConditions(oldConditions, new.Listeners[i].Conditions, OwnedListenerConditionTypes)
	}
	return merged
}

// MergeOwnedConditions merges the conditions of the latest object with the computed ones.
// Only the computed conditions of an owned type are used, and the old conditions of an owned type
// are replaced by them, or removed if they are not computed anymore.
// Owned conditions that retain their Status keep their previous LastTransitionTime.
// The old conditions of a foreign type are kept as is and in place.
// The computed conditions that are not in the old ones are appended.
func MergeOwnedConditions(old, new []metav1.Condition, owned sets.Set[string]) []metav1.Condition {
	// The computed status may come from the cached object, which can hold foreign conditions,
	// so the foreign conditions are always taken from the latest object.
	computed := make([]metav1.Condition, 0, len(new))
	for _, c := range new {
		if owned.Has(c.Type) {
			computed = append(computed, c)
		}
	}

	merged := make([]metav1.Condition, 0, len(old)+len(computed))
	used := make([]bool, len(computed))
	for _, oldC := range old {
		if !owned.Has(oldC.Type) {
			merged = append(merged, oldC)
			continue
		}
		for i, c := range computed {
			if !used[i] && c.Type == oldC.Type {
				used[i] = true
				if c.Status == oldC.Status && !oldC.LastTransitionTime.IsZero() {
					c.LastTransitionTime = oldC.LastTransitionTime
				}
				merged = append(merged, c)
				break
			}
		}
	}
	for i, c := range computed {
		if !used[i] {
			merged = append(merged, c)
		}
	}
	return merged
}
