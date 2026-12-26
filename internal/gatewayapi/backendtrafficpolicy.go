// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	perr "github.com/pkg/errors"
	corev1 "k8s.io/api/core/v1"
	apiresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/deprecation"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils"
	"github.com/envoyproxy/gateway/internal/utils/ratelimit"
	"github.com/envoyproxy/gateway/internal/utils/regex"
	egv1a1validation "github.com/envoyproxy/gateway/internal/validation"
)

const (
	MaxConsistentHashTableSize = 5000011 // https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto#config-cluster-v3-cluster-maglevlbconfig
	// ResponseBodyConfigMapKey is the key used in ConfigMaps to store custom response body data
	ResponseBodyConfigMapKey = "response.body"

	backendTargetingDisabledMessage = "Backend targeting in BackendTrafficPolicy requires mergeBackends to be enabled on the EnvoyProxy for this Gateway"
)

// BTPRoutingTypeIndex holds RoutingType values from BackendTrafficPolicies, keyed by attachment
// scope. This avoids an O(BTPs) lookup for every iteration of processDestination.
type BTPRoutingTypeIndex struct {
	*policyIndex[*egv1a1.RoutingType]
}

// newBTPRoutingTypeIndex allocates a BTPRoutingTypeIndex.
func newBTPRoutingTypeIndex() *BTPRoutingTypeIndex {
	return &BTPRoutingTypeIndex{policyIndex: newPolicyIndex[*egv1a1.RoutingType]()}
}

// LookupBTPRoutingType resolves the RoutingType for a specific route rule and
// gateway/listener/listenerSet combination by checking the index in priority order: routeRule >
// route > listener/listenerSet > gateway, honoring MergeType. Returns nil if no matching BTP
// RoutingType is found, or if the index is nil.
func (idx *BTPRoutingTypeIndex) LookupBTPRoutingType(
	routeKind gwapiv1.Kind,
	routeNN types.NamespacedName,
	gatewayNN types.NamespacedName,
	listenerName *gwapiv1.SectionName,
	listenerSetNN *types.NamespacedName,
	routeRuleName *gwapiv1.SectionName,
) *egv1a1.RoutingType {
	if idx == nil {
		return nil
	}
	routingType, _ := idx.Lookup(routeKind, routeNN, gatewayNN, listenerName, listenerSetNN, routeRuleName)
	return routingType
}

// LookupGatewayBTRoutingType resolves the RoutingType pinned directly at gatewayNN, ignoring any
// listener/listenerSet/route/route-rule level override. Returns nil if no matching BTP RoutingType
// is found, or if the index is nil.
func (idx *BTPRoutingTypeIndex) LookupGatewayBTRoutingType(gatewayNN types.NamespacedName) *egv1a1.RoutingType {
	if idx == nil {
		return nil
	}
	routingType, _ := idx.LookupExact(gatewayScope(gatewayNN))
	return routingType
}

// btpSpecHasClusterScopedFields reports whether spec sets any backend-cluster-scoped (CDS) field —
// either directly inside its embedded ClusterSettings, or via a sibling field on the spec that also
// affects the generated Cluster resource.
func btpSpecHasClusterScopedFields(spec *egv1a1.BackendTrafficPolicySpec) bool {
	if spec == nil {
		return false
	}
	return spec.LoadBalancer != nil ||
		spec.ProxyProtocol != nil ||
		spec.HealthCheck != nil ||
		spec.CircuitBreaker != nil ||
		spec.Timeout != nil ||
		spec.TCPKeepalive != nil ||
		spec.Connection != nil ||
		spec.HTTP2 != nil ||
		spec.HTTP3 != nil ||
		spec.DNS != nil ||
		spec.AdmissionControl != nil ||
		spec.UseClientProtocol != nil ||
		spec.HTTP1 != nil
}

// BTPClusterSettingsIndex holds, per route-rule/route/listener target, whether a
// BackendTrafficPolicy sets a cluster-scoped field, or has MergeType unset.
type BTPClusterSettingsIndex struct {
	*policyIndex[bool]
}

// newBTPClusterSettingsIndex allocates a BTPClusterSettingsIndex.
func newBTPClusterSettingsIndex() *BTPClusterSettingsIndex {
	return &BTPClusterSettingsIndex{policyIndex: newPolicyIndex[bool]()}
}

// HasClusterSettingsBelowGateway reports whether a route-rule, route, listener, or ListenerSet-level
// BackendTrafficPolicy contributes backend-cluster-scoped settings for the given target, or
// targets it with MergeType unset. A gateway-level setting is never the answer here: it applies
// uniformly to every route sharing a merged cluster, so it can't cause a divergence -
// BuildBTPIndexes never writes a gateway-scope entry into this index at all, so Lookup's walk to
// gatewayScope is a guaranteed miss, not just a value this method happens to ignore.
func (idx *BTPClusterSettingsIndex) HasClusterSettingsBelowGateway(
	routeKind gwapiv1.Kind,
	routeNN types.NamespacedName,
	gatewayNN types.NamespacedName,
	listenerName *gwapiv1.SectionName,
	listenerSetNN *types.NamespacedName,
	routeRuleName *gwapiv1.SectionName,
) bool {
	if idx == nil {
		return false
	}
	hasClusterSettings, replacesParent := idx.Lookup(routeKind, routeNN, gatewayNN, listenerName, listenerSetNN, routeRuleName)
	// replacesParent catches what hasClusterSettings alone would miss: a rule's own BTP with
	// MergeType nil and no cluster-scoped field (false) still resolves to its own empty settings,
	// not the gateway's - diverging from a sibling rule that has no BTP and does inherit the
	// gateway's.
	return hasClusterSettings || replacesParent
}

// BTPIndexes groups the two pre-computed BackendTrafficPolicy indexes BuildBTPIndexes builds together
// in one pass over btps, plus the policies it left out of them because they are rejected.
type BTPIndexes struct {
	RoutingType      *BTPRoutingTypeIndex
	ClusterSettings  *BTPClusterSettingsIndex
	RejectedPolicies map[types.NamespacedName]backendPolicyRejection
}

// BuildBTPIndexes builds BTPIndexes, resolving each BackendTrafficPolicy's targets at most once.
func BuildBTPIndexes(
	btps []*egv1a1.BackendTrafficPolicy,
	routes []client.Object,
	gateways []*GatewayContext,
	listenerSets []*gwapiv1.ListenerSet,
	referenceGrants []*gwapiv1b1.ReferenceGrant,
	namespaceLookup func(string) *corev1.Namespace,
	mergeBackendsEnabled bool,
) *BTPIndexes {
	routingTypeIdx := newBTPRoutingTypeIndex()
	clusterSettingsIdx := newBTPClusterSettingsIndex()

	allTargets := make([]client.Object, 0, len(routes)+len(gateways)+len(listenerSets))
	allTargets = append(allTargets, routes...)
	for _, gw := range gateways {
		allTargets = append(allTargets, gw)
	}
	for _, ls := range listenerSets {
		allTargets = append(allTargets, ls)
	}

	rejected := make(map[types.NamespacedName]backendPolicyRejection)
	for _, btp := range btps {
		if r := classifyBackendPolicy(btp); r != rejectionNone {
			rejected[utils.NamespacedName(btp)] = r
			continue
		}

		hasRoutingType := btp.Spec.RoutingType != nil
		hasClusterScoped := btpSpecHasClusterScopedFields(&btp.Spec)

		// Unlike ClusterSettings, RoutingType can never be skipped here: every
		// accepted BTP must claim its target's first-write-wins slot, even one that sets nothing
		// at all, so a younger conflicting policy can't silently win, and so a route/rule-level
		// policy with MergeType unset can still pin its scope to nil instead of inheriting.
		refs := resolvePolicyTargets(
			btp.Spec.PolicyTargetReferences,
			allTargets,
			referenceGrants,
			egv1a1.GroupName,
			egv1a1.KindBackendTrafficPolicy,
			btp.Namespace,
			namespaceLookup,
		)

		for _, ref := range refs {
			kind := string(ref.Kind)
			nn := types.NamespacedName{Namespace: string(ref.Namespace), Name: string(ref.Name)}

			switch {
			case kind == resource.KindGateway && ref.SectionName != nil:
				routingTypeIdx.setGatewayListenerLevel(nn, *ref.SectionName, btp.Spec.RoutingType, hasRoutingType)
			case kind == resource.KindGateway:
				routingTypeIdx.setGatewayLevel(nn, btp.Spec.RoutingType)
			case kind == resource.KindListenerSet && ref.SectionName != nil:
				routingTypeIdx.setListenerSetListenerLevel(nn, *ref.SectionName, btp.Spec.RoutingType, hasRoutingType)
			case kind == resource.KindListenerSet:
				routingTypeIdx.setListenerSetLevel(nn, btp.Spec.RoutingType, hasRoutingType)
			case ref.SectionName != nil:
				routingTypeIdx.setRouteRuleLevel(nn, kind, *ref.SectionName, btp.Spec.RoutingType, btp.Spec.MergeType)
			default:
				routingTypeIdx.setRouteLevel(nn, kind, btp.Spec.RoutingType, btp.Spec.MergeType)
			}

			// ClusterSettings only informs merge-eligibility, so it's moot when no
			// accepted gateway can enable merging; RoutingType (above) applies regardless.
			if mergeBackendsEnabled {
				switch {
				case kind == resource.KindGateway && ref.SectionName != nil:
					clusterSettingsIdx.setGatewayListenerLevel(nn, *ref.SectionName, hasClusterScoped, true)
				case kind == resource.KindGateway:
					// Gateway-level settings apply uniformly to every route sharing a merged
					// cluster, so they don't disqualify merging - no entry needed.
				case kind == resource.KindListenerSet && ref.SectionName != nil:
					clusterSettingsIdx.setListenerSetListenerLevel(nn, *ref.SectionName, hasClusterScoped, true)
				case kind == resource.KindListenerSet:
					clusterSettingsIdx.setListenerSetLevel(nn, hasClusterScoped, true)
				case ref.SectionName != nil:
					clusterSettingsIdx.setRouteRuleLevel(nn, kind, *ref.SectionName, hasClusterScoped, btp.Spec.MergeType)
				default:
					clusterSettingsIdx.setRouteLevel(nn, kind, hasClusterScoped, btp.Spec.MergeType)
				}
			}
		}
	}

	return &BTPIndexes{
		RoutingType:      routingTypeIdx,
		ClusterSettings:  clusterSettingsIdx,
		RejectedPolicies: rejected,
	}
}

func (t *Translator) ProcessBackendTrafficPolicies(
	resources *resource.Resources,
	gateways []*GatewayContext,
	routes []RouteContext,
	xdsIR resource.XdsIRMap,
) []*egv1a1.BackendTrafficPolicy {
	// BackendTrafficPolicies are already sorted by the provider layer
	backendTrafficPolicies := slices.DeleteFunc(slices.Clone(resources.BackendTrafficPolicies), func(policy *egv1a1.BackendTrafficPolicy) bool {
		_, rejected := t.BTPRejectedPolicies[utils.NamespacedName(policy)]
		return rejected
	})

	routeMapSize := len(routes)
	gatewayMapSize := len(gateways)
	policyMapSize := len(backendTrafficPolicies)
	listenerSetMapSize := len(resources.ListenerSets)

	res := make([]*egv1a1.BackendTrafficPolicy, 0, policyMapSize)

	// First build a map out of the routes and gateways for faster lookup since users might have thousands of routes or more.
	routeMap := make(map[policyTargetRouteKey]*policyRouteTargetContext, routeMapSize)
	for _, route := range routes {
		key := policyTargetRouteKey{
			Kind:      string(route.GetRouteType()),
			Name:      route.GetName(),
			Namespace: route.GetNamespace(),
		}
		routeMap[key] = &policyRouteTargetContext{RouteContext: route}
	}

	gatewayMap := make(map[types.NamespacedName]*policyGatewayTargetContext, gatewayMapSize)
	for _, gw := range gateways {
		key := utils.NamespacedName(gw)
		gatewayMap[key] = &policyGatewayTargetContext{GatewayContext: gw}
	}

	listenerSetMap := make(map[types.NamespacedName]*policyListenerSetTargetContext, listenerSetMapSize)
	for _, ls := range resources.ListenerSets {
		key := utils.NamespacedName(ls)
		listenerSetMap[key] = &policyListenerSetTargetContext{ListenerSet: ls}
	}

	// Map of attached Policy to Gateway. It is used to merge policies process.
	gatewayPolicyMap := make(map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy, gatewayMapSize)

	// Map of attached Policy to ListenerSet. It is used for merge policy processing.
	listenerSetPolicyMap := make(map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy, listenerSetMapSize)

	// Map of attached Policy to backend identity (Service/ServiceImport/Backend). Used for
	// conflict detection when resolving Policies targeting Backends.
	backendPolicyMap := make(map[backendPolicyKey]*egv1a1.BackendTrafficPolicy, policyMapSize)

	// overrides records child scopes whose policies displace policies attached
	// to their parent scopes.
	overrides := newPolicyScopeGraph()

	// merged records Route scopes whose policies were merged into policies
	// attached to their parent scopes.
	merged := newPolicyScopeGraph()

	handledPolicies := make(map[types.NamespacedName]*egv1a1.BackendTrafficPolicy, policyMapSize)

	// Translate
	// 1. First translate Policies targeting RouteRules
	// 2. Next translate Policies targeting xRoutes
	// 3. Then translate Policies targeting ListenerSet Listeners
	// 4. Then translate Policies targeting ListenerSets
	// 5. Then translate Policies targeting Gateway Listeners
	// 6. Finally, the policies targeting Gateways

	// Build gateway policy maps, which are needed when processing the policies targeting xRoutes.
	t.buildGatewayPolicyMap(backendTrafficPolicies, gateways, gatewayMap, gatewayPolicyMap, resources.ReferenceGrants)
	// Build ListenerSet policy maps, which are needed when processing the policies targeting xRoutes.
	t.buildListenerSetBackendTrafficPolicyMap(backendTrafficPolicies, listenerSetMap, listenerSetPolicyMap, resources)
	var mergeCache backendTrafficPolicyMergeCache

	// Resolve once, then reuse these targets during route policy application.
	// Count targets rather than policies because selectors can match many routes.
	targetsByPolicy := make([][]policyTargetReferenceWithSectionName, policyMapSize)
	httpRouteTargets := 0
	for i, policy := range backendTrafficPolicies {
		targetsByPolicy[i] = resolvePolicyTargets(policy.Spec.PolicyTargetReferences, routes,
			resources.ReferenceGrants, egv1a1.GroupName, egv1a1.KindBackendTrafficPolicy, policy.Namespace, t.GetNamespace)
		for _, target := range targetsByPolicy[i] {
			if target.Kind != resource.KindHTTPRoute && target.Kind != resource.KindGRPCRoute {
				continue
			}
			key := policyTargetRouteKey{
				Kind:      string(target.Kind),
				Namespace: string(target.Namespace),
				Name:      string(target.Name),
			}
			if routeMap[key] != nil {
				httpRouteTargets++
			}
		}
	}
	var httpRouteIndex backendTrafficPolicyHTTPRouteIndex
	// Amortize index construction over a larger target set, even when each
	// source route produces only one generated match and scanning is cheaper.
	const minHTTPRouteIndexTargets = 128
	if httpRouteTargets >= minHTTPRouteIndexTargets {
		httpRouteIndex = make(backendTrafficPolicyHTTPRouteIndex)
	}

	// Process the policies targeting RouteRules
	for i, currPolicy := range backendTrafficPolicies {
		policyName := utils.NamespacedName(currPolicy)
		// Only resolve TargetRefs from targetRefs field since TargetSelectors can't specify sectionName.
		targetRefs := resolvePolicyTargetsFromReferences(currPolicy.Spec.PolicyTargetReferences, currPolicy.Namespace)
		for _, currTarget := range targetRefs {
			if isRouteRule(currTarget) {
				policy, found := handledPolicies[policyName]
				if !found {
					policy = backendTrafficPolicies[i]
					handledPolicies[policyName] = policy
					res = append(res, policy)
				}

				t.processBackendTrafficPolicyForRoute(xdsIR, httpRouteIndex, &mergeCache,
					routeMap, listenerSetMap, gatewayPolicyMap, listenerSetPolicyMap, overrides, merged, policy, currTarget)
			}
		}
	}

	// Process the policies targeting Routes
	for i, currPolicy := range backendTrafficPolicies {
		policyName := utils.NamespacedName(currPolicy)
		for _, currTarget := range targetsByPolicy[i] {
			if isRoute(currTarget) {
				policy, found := handledPolicies[policyName]
				if !found {
					policy = backendTrafficPolicies[i]
					handledPolicies[policyName] = policy
					res = append(res, policy)
				}

				t.processBackendTrafficPolicyForRoute(xdsIR, httpRouteIndex, &mergeCache,
					routeMap, listenerSetMap, gatewayPolicyMap, listenerSetPolicyMap, overrides, merged, policy, currTarget)
			}
		}
	}

	// Only run the ListenerSet-specific translation when at least one ListenerSet exists.
	// When none are present, no policy can successfully attach to a ListenerSet (the target resolves to
	// nil and processing returns early), so these loops would be pure overhead.
	if len(resources.ListenerSets) > 0 {
		// Process the policies targeting ListenerSet Listeners
		for i, currPolicy := range backendTrafficPolicies {
			policyName := utils.NamespacedName(currPolicy)
			// Only resolve TargetRefs from targetRefs field since TargetSelectors can't specify sectionName.
			targetRefs := resolvePolicyTargetsFromReferences(currPolicy.Spec.PolicyTargetReferences, currPolicy.Namespace)
			for _, currTarget := range targetRefs {
				if isListenerSetListener(currTarget) {
					policy, found := handledPolicies[policyName]
					if !found {
						policy = backendTrafficPolicies[i]
						handledPolicies[policyName] = policy
						res = append(res, policy)
					}
					t.processBackendTrafficPolicyForListenerSet(xdsIR,
						gatewayMap, listenerSetMap, overrides, merged, policy, currTarget)
				}
			}
		}

		// Process the policies targeting ListenerSets
		for i, currPolicy := range backendTrafficPolicies {
			policyName := utils.NamespacedName(currPolicy)
			targetRefs := resolvePolicyTargets(
				currPolicy.Spec.PolicyTargetReferences,
				resources.ListenerSets,
				resources.ReferenceGrants,
				egv1a1.GroupName,
				egv1a1.KindBackendTrafficPolicy,
				currPolicy.Namespace,
				t.GetNamespace,
			)
			for _, currTarget := range targetRefs {
				if isListenerSet(currTarget) {
					policy, found := handledPolicies[policyName]
					if !found {
						policy = backendTrafficPolicies[i]
						handledPolicies[policyName] = policy
						res = append(res, policy)
					}
					t.processBackendTrafficPolicyForListenerSet(xdsIR,
						gatewayMap, listenerSetMap, overrides, merged, policy, currTarget)
				}
			}
		}
	}

	// Process the policies targeting Gateway Listeners
	for i, currPolicy := range backendTrafficPolicies {
		policyName := utils.NamespacedName(currPolicy)
		// Only resolve TargetRefs from targetRefs field since TargetSelectors can't specify sectionName.
		targetRefs := resolvePolicyTargetsFromReferences(currPolicy.Spec.PolicyTargetReferences, currPolicy.Namespace)
		for _, currTarget := range targetRefs {
			if isListener(currTarget) {
				policy, found := handledPolicies[policyName]
				if !found {
					policy = backendTrafficPolicies[i]
					handledPolicies[policyName] = policy
					res = append(res, policy)
				}
				t.processBackendTrafficPolicyForGateway(xdsIR,
					gatewayMap, overrides, merged, policy, currTarget)
			}
		}
	}

	// Process the policies targeting Gateways
	for i, currPolicy := range backendTrafficPolicies {
		policyName := utils.NamespacedName(currPolicy)
		targetRefs := resolvePolicyTargets(
			currPolicy.Spec.PolicyTargetReferences,
			gateways,
			resources.ReferenceGrants,
			egv1a1.GroupName,
			egv1a1.KindBackendTrafficPolicy,
			currPolicy.Namespace,
			t.GetNamespace)
		for _, currTarget := range targetRefs {
			if isGateway(currTarget) {
				policy, found := handledPolicies[policyName]
				if !found {
					policy = backendTrafficPolicies[i]
					handledPolicies[policyName] = policy
					res = append(res, policy)
				}
				t.processBackendTrafficPolicyForGateway(xdsIR,
					gatewayMap, overrides, merged, policy, currTarget)
			}
		}
	}

	// Process the policies targeting Backends (Service/ServiceImport/Backend)
	for i, currPolicy := range backendTrafficPolicies {
		policyName := utils.NamespacedName(currPolicy)
		// Same-namespace only - backend targeting does not support cross-namespace ReferenceGrants.
		targetRefs := resolvePolicyTargetsFromReferences(currPolicy.Spec.PolicyTargetReferences, currPolicy.Namespace)
		applied := sets.New[types.NamespacedName]()
		notMergedTargets := make(map[types.NamespacedName][]string)
		for _, currTarget := range targetRefs {
			if isBackendGroupKind(targetRefGroupKind(currTarget)) {
				policy, found := handledPolicies[policyName]
				if !found {
					policy = backendTrafficPolicies[i]
					handledPolicies[policyName] = policy
					res = append(res, policy)
				}
				targetApplied, targetNotMerged := t.processBackendTrafficPolicyForBackend(xdsIR, gateways, gatewayPolicyMap, policy, currTarget, backendPolicyMap)
				applied = applied.Union(targetApplied)
				for _, gwNN := range targetNotMerged {
					notMergedTargets[gwNN] = append(notMergedTargets[gwNN], fmt.Sprintf("%s %s", currTarget.Kind, currTarget.Name))
				}
			}
		}
		if len(notMergedTargets) > 0 {
			t.setNotMergedStatusForBackendTargets(handledPolicies[policyName], gateways, notMergedTargets, applied)
		}
	}

	for _, policy := range resources.BackendTrafficPolicies {
		if reason, ok := t.BTPRejectedPolicies[utils.NamespacedName(policy)]; ok {
			t.reportRejectedBackendPolicy(xdsIR, gateways, resources, policy, reason)
			res = append(res, policy)
		}
	}

	for _, policy := range res {
		// Truncate Ancestor list of longer than 16
		if len(policy.Status.Ancestors) > 16 {
			status.TruncatePolicyAncestors(&policy.Status, t.GatewayControllerName, policy.Generation)
		}
	}
	return res
}

// gatewayReferencesBackend reports whether any BackendCluster or inline DestinationSetting in x
// identifies the same backend as key, across merged clusters and every route kind's backendRefs.
func gatewayReferencesBackend(x *ir.Xds, key backendPolicyKey) bool {
	for _, bc := range x.BackendClusters {
		if backendPolicyKeyFromMetadata(bc.Metadata) == key {
			return true
		}
	}
	for _, http := range x.HTTP {
		for _, route := range http.Routes {
			if route.Destination == nil {
				continue
			}
			for _, ds := range route.Destination.Settings {
				if backendPolicyKeyFromMetadata(ds.Metadata) == key {
					return true
				}
			}
		}
	}
	for _, tcpListener := range x.TCP {
		for _, tcpRoute := range tcpListener.Routes {
			if tcpRoute.Destination == nil {
				continue
			}
			for _, ds := range tcpRoute.Destination.Settings {
				if backendPolicyKeyFromMetadata(ds.Metadata) == key {
					return true
				}
			}
		}
	}
	for _, udpListener := range x.UDP {
		if udpListener.Route == nil || udpListener.Route.Destination == nil {
			continue
		}
		for _, ds := range udpListener.Route.Destination.Settings {
			if backendPolicyKeyFromMetadata(ds.Metadata) == key {
				return true
			}
		}
	}
	return false
}

// processBackendTrafficPolicyForBackend resolves policy's target (already confirmed to be a
// Service/ServiceImport/Backend by isBackendGroupKind) against backendPolicyMap for conflict
// detection, then applies it to the Traffic (and, for an HTTP/GRPC cluster, UseClientProtocol) of
// every matching merged BackendCluster. A gateway with mergeBackends disabled only gets a Disabled
// ancestor if it actually references the backend; otherwise it's skipped entirely. It returns the
// gateways the policy was applied on for this target and the gateways that reference the backend
// without a merged cluster for it, so the caller can report the latter once every target of the
// policy has been processed; a backend no gateway references gets no status.
func (t *Translator) processBackendTrafficPolicyForBackend(
	xdsIR resource.XdsIRMap,
	gateways []*GatewayContext,
	gatewayPolicyMap map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy,
	policy *egv1a1.BackendTrafficPolicy,
	target policyTargetReferenceWithSectionName,
	backendPolicyMap map[backendPolicyKey]*egv1a1.BackendTrafficPolicy,
) (applied sets.Set[types.NamespacedName], notMerged []types.NamespacedName) {
	key := backendPolicyKeyFromTarget(target)

	ancestorRefs := make([]*gwapiv1.ParentReference, 0, len(gateways))
	for _, gw := range gateways {
		if x, ok := xdsIR[t.getIRKey(gw.Gateway)]; !ok || !gatewayReferencesBackend(x, key) {
			continue
		}
		ref := getAncestorRefForPolicy(utils.NamespacedName(gw), nil)
		ancestorRefs = append(ancestorRefs, &ref)
	}

	if winner, ok := backendPolicyMap[key]; ok && utils.NamespacedName(winner) != utils.NamespacedName(policy) {
		status.SetResolveErrorForPolicyAncestors(&policy.Status, ancestorRefs, t.GatewayControllerName, policy.Generation,
			&status.PolicyResolveError{
				Reason:  gwapiv1.PolicyReasonConflicted,
				Message: fmt.Sprintf("Unable to target %s %s, another BackendTrafficPolicy has already attached to it", string(target.Kind), string(target.Name)),
			})
		return nil, nil
	}
	backendPolicyMap[key] = policy

	matchedGWs := make(sets.Set[types.NamespacedName])
	mergedGWs := make(map[types.NamespacedName]*egv1a1.BackendTrafficPolicy)
	for _, gw := range gateways {
		x, ok := xdsIR[t.getIRKey(gw.Gateway)]
		if !ok {
			continue
		}
		gwNN := utils.NamespacedName(gw)

		if !t.isMergeBackendsEnabledForGateway(gw) {
			if !gatewayReferencesBackend(x, key) {
				continue
			}
			ref := getAncestorRefForPolicy(gwNN, nil)
			status.SetResolveErrorForPolicyAncestor(&policy.Status, &ref, t.GatewayControllerName, policy.Generation,
				&status.PolicyResolveError{
					Reason:  egv1a1.PolicyReasonDisabled,
					Message: backendTargetingDisabledMessage,
				})
			continue
		}

		var gwPolicy *egv1a1.BackendTrafficPolicy
		if p, ok := gatewayPolicyMap[NamespacedNameWithSection{NamespacedName: gwNN}]; ok {
			gwPolicy = p
		}
		h3Warnings := http3Warnings{}
		hasMergedCluster := false
		for _, bc := range x.BackendClusters {
			if backendPolicyKeyFromMetadata(bc.Metadata) != key {
				continue
			}
			hasMergedCluster = true
			mergedPolicy, _, err := t.mergeBackendTrafficPolicy(policy, gwPolicy)
			if err != nil {
				ref := getAncestorRefForPolicy(gwNN, nil)
				status.SetResolveErrorForPolicyAncestor(&policy.Status, &ref, t.GatewayControllerName, policy.Generation,
					&status.PolicyResolveError{Reason: egv1a1.PolicyReasonInvalid, Message: fmt.Sprintf("error merging policies: %v", err)})
				continue
			}
			// A route-scoped field failing on gwPolicy must not block this cluster-scoped result.
			cf, err := t.buildClusterTrafficFeatures(mergedPolicy)
			if err != nil || cf == nil {
				if err != nil {
					ref := getAncestorRefForPolicy(gwNN, nil)
					status.SetTranslationErrorForPolicyAncestor(&policy.Status, &ref, t.GatewayControllerName, policy.Generation,
						status.Error2ConditionMsg(err))
				}
				continue
			}
			// Reuse the gateway-BTP path's protocol subsetting to keep HTTP-only fields off UDP/TCP clusters.
			warnings := applyGatewayPolicyToMergedCluster(bc, cf, mergedPolicy.Spec.UseClientProtocol)
			h3Warnings.addMergedCluster(bc, warnings)

			matchedGWs.Insert(gwNN)
			if gwPolicy != nil {
				mergedGWs[gwNN] = gwPolicy
			}
		}
		if msg := h3Warnings.message(); msg != "" {
			ref := getAncestorRefForPolicy(gwNN, nil)
			status.SetWarningForPolicyAncestor(&policy.Status, &ref, t.GatewayControllerName,
				status.PolicyReasonUnsupportedHTTP3Backend, msg, policy.Generation)
		}

		if !hasMergedCluster && gatewayReferencesBackend(x, key) {
			notMerged = append(notMerged, gwNN)
		}
	}

	matchedRefs := make([]*gwapiv1.ParentReference, 0, matchedGWs.Len())
	for gwNN := range matchedGWs {
		ref := getAncestorRefForPolicy(gwNN, nil)
		matchedRefs = append(matchedRefs, &ref)
	}

	status.SetAcceptedForPolicyAncestors(&policy.Status, matchedRefs, t.GatewayControllerName, policy.Generation)
	if policy.Spec.MergeType != nil {
		for gwNN, gwPolicy := range mergedGWs {
			ancestorRef := getAncestorRefForPolicy(gwNN, nil)
			status.SetConditionForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName,
				egv1a1.PolicyConditionMerged, metav1.ConditionTrue, egv1a1.PolicyReasonMerged,
				status.MergedConditionMessage(gwPolicy), policy.Generation)
		}
	}

	if deprecatedFields := deprecation.BackendTrafficPolicy(policy); len(deprecatedFields) > 0 {
		status.SetDeprecatedFieldsWarningForPolicyAncestors(&policy.Status, ancestorRefs, t.GatewayControllerName, policy.Generation, deprecatedFields)
	}
	if err := validateHealthCheckPayloads(policy.Spec.HealthCheck); err != nil {
		for _, ancestorRef := range ancestorRefs {
			status.SetWarningForPolicyAncestor(&policy.Status, ancestorRef, t.GatewayControllerName,
				status.PolicyReasonUnsupportedField, healthCheckIgnoredPrefix+err.Error(), policy.Generation)
		}
	}
	return matchedGWs, notMerged
}

func (t *Translator) setNotMergedStatusForBackendTargets(
	policy *egv1a1.BackendTrafficPolicy,
	gateways []*GatewayContext,
	notMergedTargets map[types.NamespacedName][]string,
	applied sets.Set[types.NamespacedName],
) {
	for _, gw := range gateways {
		gwNN := utils.NamespacedName(gw)
		targets, ok := notMergedTargets[gwNN]
		if !ok {
			continue
		}
		ref := getAncestorRefForPolicy(gwNN, nil)
		message := "The following targets were not merged into a cluster on this Gateway, so the policy was not applied to them: " + strings.Join(targets, ", ")
		if applied.Has(gwNN) {
			status.SetWarningForPolicyAncestor(&policy.Status, &ref, t.GatewayControllerName, egv1a1.PolicyReasonNotMerged, message, policy.Generation)
		} else {
			status.SetNotMergedForPolicyAncestor(&policy.Status, &ref, t.GatewayControllerName, policy.Generation, message)
		}
	}
}

// backendPolicyRejection is why a backend policy is rejected; rejectionNone means valid or not a backend policy.
type backendPolicyRejection int

const (
	// rejectionNone: a valid backend policy (backend targetRef/targetRefs only), or not a backend policy at all.
	rejectionNone backendPolicyRejection = iota
	// rejectionSelector: a targetSelectors entry names a backend kind, which backend targeting does not support.
	rejectionSelector
	// rejectionMixed: a backend target is combined with a non-backend target in the same policy.
	rejectionMixed
)

// allPolicyTargetRefs resolves targetRef and targetRefs together; GetTargetRefs drops targetRefs when the singular targetRef is set.
func allPolicyTargetRefs(policy *egv1a1.BackendTrafficPolicy) []policyTargetReferenceWithSectionName {
	raw := make([]gwapiv1.LocalPolicyTargetReferenceWithSectionName, 0, len(policy.Spec.TargetRefs)+1)
	if policy.Spec.TargetRef != nil {
		raw = append(raw, *policy.Spec.TargetRef)
	}
	raw = append(raw, policy.Spec.TargetRefs...)

	var empty gwapiv1.LocalPolicyTargetReferenceWithSectionName
	refs := make([]policyTargetReferenceWithSectionName, 0, len(raw))
	for _, v := range raw {
		if v == empty {
			continue
		}
		refs = append(refs, policyTargetReferenceWithSectionName{
			Group:       v.Group,
			Kind:        v.Kind,
			Name:        v.Name,
			Namespace:   gwapiv1.Namespace(policy.Namespace),
			SectionName: v.SectionName,
		})
	}
	return refs
}

// classifyBackendPolicy gates backend policies by target group+kind (refs) and kind (selectors) only, so it is safe before route translation.
func classifyBackendPolicy(policy *egv1a1.BackendTrafficPolicy) backendPolicyRejection {
	var hasBackendRef, hasBackendSelector, hasOther bool
	for _, ref := range allPolicyTargetRefs(policy) {
		if isBackendGroupKind(targetRefGroupKind(ref)) {
			hasBackendRef = true
		} else {
			hasOther = true
		}
	}
	for _, sel := range policy.Spec.TargetSelectors {
		if _, ok := backendGroupForKind(sel.Kind); ok {
			hasBackendSelector = true
		} else {
			hasOther = true
		}
	}
	switch {
	case !hasBackendRef && !hasBackendSelector:
		return rejectionNone
	case hasBackendSelector:
		return rejectionSelector
	case hasOther:
		return rejectionMixed
	default:
		return rejectionNone
	}
}

// backendTargets returns every Service, ServiceImport and Backend the policy targets, by reference
// or by selector.
func (t *Translator) backendTargets(resources *resource.Resources, policy *egv1a1.BackendTrafficPolicy) []policyTargetReferenceWithSectionName {
	var targets []policyTargetReferenceWithSectionName
	for _, ref := range allPolicyTargetRefs(policy) {
		if isBackendGroupKind(targetRefGroupKind(ref)) {
			targets = append(targets, ref)
		}
	}
	for _, match := range t.backendSelectorMatches(resources, policy) {
		targets = append(targets, match.policyTargetReferenceWithSectionName)
	}
	return targets
}

// reportRejectedBackendPolicy marks the policy Invalid on each gateway using a backend target; nothing is applied.
func (t *Translator) reportRejectedBackendPolicy(xdsIR resource.XdsIRMap, gateways []*GatewayContext, resources *resource.Resources, policy *egv1a1.BackendTrafficPolicy, reason backendPolicyRejection) {
	message := backendRejectionMessage(reason)
	for _, target := range t.backendTargets(resources, policy) {
		key := backendPolicyKeyFromTarget(target)
		for _, gw := range gateways {
			if x, ok := xdsIR[t.getIRKey(gw.Gateway)]; !ok || !gatewayReferencesBackend(x, key) {
				continue
			}
			ref := getAncestorRefForPolicy(utils.NamespacedName(gw), nil)
			resolveErr := &status.PolicyResolveError{Reason: egv1a1.PolicyReasonInvalid, Message: message}
			if !t.isMergeBackendsEnabledForGateway(gw) {
				resolveErr = &status.PolicyResolveError{Reason: egv1a1.PolicyReasonDisabled, Message: backendTargetingDisabledMessage}
			}
			status.SetResolveErrorForPolicyAncestor(&policy.Status, &ref, t.GatewayControllerName, policy.Generation, resolveErr)
		}
	}
}

func backendRejectionMessage(reason backendPolicyRejection) string {
	switch reason {
	case rejectionSelector:
		return "targetSelectors is not supported for Service, ServiceImport, or Backend kinds; use targetRef or targetRefs instead"
	case rejectionMixed:
		return "Service, ServiceImport, and Backend targets cannot be combined with other target kinds in the same BackendTrafficPolicy"
	}
	return ""
}

// backendSelectorMatches returns the Services, ServiceImports and Backends matched by the policy's
// backend-kind targetSelectors.
func (t *Translator) backendSelectorMatches(resources *resource.Resources, policy *egv1a1.BackendTrafficPolicy) []targetRefWithTimestamp {
	var backendSelectors []egv1a1.TargetSelector
	for _, sel := range policy.Spec.TargetSelectors {
		if group, ok := backendGroupForKind(sel.Kind); ok {
			sel.Group = new(gwapiv1.Group(group))
			backendSelectors = append(backendSelectors, sel)
		}
	}

	svcMatches := resolvePolicyTargetsFromSelectors(
		backendSelectors, resources.Services, resources.ReferenceGrants,
		egv1a1.GroupName, egv1a1.KindBackendTrafficPolicy, policy.Namespace, t.GetNamespace)
	siMatches := resolvePolicyTargetsFromSelectors(
		backendSelectors, resources.ServiceImports, resources.ReferenceGrants,
		egv1a1.GroupName, egv1a1.KindBackendTrafficPolicy, policy.Namespace, t.GetNamespace)
	beMatches := resolvePolicyTargetsFromSelectors(
		backendSelectors, resources.Backends, resources.ReferenceGrants,
		egv1a1.GroupName, egv1a1.KindBackendTrafficPolicy, policy.Namespace, t.GetNamespace)

	matched := make([]targetRefWithTimestamp, 0, len(svcMatches)+len(siMatches)+len(beMatches))
	matched = append(matched, svcMatches...)
	matched = append(matched, siMatches...)
	matched = append(matched, beMatches...)
	return matched
}

func (t *Translator) buildGatewayPolicyMap(
	backendTrafficPolicies []*egv1a1.BackendTrafficPolicy,
	gateways []*GatewayContext,
	gatewayMap map[types.NamespacedName]*policyGatewayTargetContext,
	gatewayPolicyMap map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy,
	referenceGrants []*gwapiv1b1.ReferenceGrant,
) {
	for _, currPolicy := range backendTrafficPolicies {
		targetRefs := resolvePolicyTargets(
			currPolicy.Spec.PolicyTargetReferences,
			gateways,
			referenceGrants,
			egv1a1.GroupName,
			egv1a1.KindBackendTrafficPolicy,
			currPolicy.Namespace,
			t.GetNamespace)
		for _, currTarget := range targetRefs {
			if currTarget.Kind == resource.KindGateway {
				// Check if the gateway exists
				key := types.NamespacedName{
					Name:      string(currTarget.Name),
					Namespace: string(currTarget.Namespace),
				}
				gateway, ok := gatewayMap[key]
				if !ok {
					continue
				}

				// Check if the specified listener exists when sectionName is set
				if currTarget.SectionName != nil {
					if err := validateGatewayListenerSectionName(
						*currTarget.SectionName,
						key,
						gatewayDirectListeners(gateway.GatewayContext),
					); err != nil {
						continue
					}
				}

				mapKey := NamespacedNameWithSection{
					NamespacedName: key,
					SectionName:    ptr.Deref(currTarget.SectionName, ""),
				}
				if _, ok := gatewayPolicyMap[mapKey]; ok {
					continue
				}
				gatewayPolicyMap[mapKey] = currPolicy
			}
		}
	}
}

// buildListenerSetBackendTrafficPolicyMap populates listenerSetPolicyMap with the
// first BackendTrafficPolicy attached to each (ListenerSet, sectionName) pair.
// Subsequent conflicting attachments are reported elsewhere; this map is the
// source of truth used by the merge step to find the closest parent policy
// for routes attached via a ListenerSet.
func (t *Translator) buildListenerSetBackendTrafficPolicyMap(
	backendTrafficPolicies []*egv1a1.BackendTrafficPolicy,
	listenerSetMap map[types.NamespacedName]*policyListenerSetTargetContext,
	listenerSetPolicyMap map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy,
	resources *resource.Resources,
) {
	for _, currPolicy := range backendTrafficPolicies {
		targetRefs := resolvePolicyTargets(
			currPolicy.Spec.PolicyTargetReferences,
			resources.ListenerSets,
			resources.ReferenceGrants,
			egv1a1.GroupName,
			egv1a1.KindBackendTrafficPolicy,
			currPolicy.Namespace,
			t.GetNamespace)
		for _, currTarget := range targetRefs {
			if currTarget.Kind != resource.KindListenerSet {
				continue
			}

			key := types.NamespacedName{
				Name:      string(currTarget.Name),
				Namespace: string(currTarget.Namespace),
			}
			ls, ok := listenerSetMap[key]
			if !ok {
				continue
			}

			if currTarget.SectionName != nil {
				if err := validateListenerSetListenerSectionName(
					*currTarget.SectionName,
					key,
					ls.Spec.Listeners,
				); err != nil {
					continue
				}
			}

			mapKey := NamespacedNameWithSection{
				NamespacedName: key,
				SectionName:    ptr.Deref(currTarget.SectionName, ""),
			}
			if _, ok := listenerSetPolicyMap[mapKey]; ok {
				continue
			}
			listenerSetPolicyMap[mapKey] = currPolicy
		}
	}
}

func (t *Translator) processBackendTrafficPolicyForRoute(
	xdsIR resource.XdsIRMap,
	httpRouteIndex backendTrafficPolicyHTTPRouteIndex,
	mergeCache *backendTrafficPolicyMergeCache,
	routeMap map[policyTargetRouteKey]*policyRouteTargetContext,
	listenerSetMap map[types.NamespacedName]*policyListenerSetTargetContext,
	gatewayPolicyMap map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy,
	listenerSetPolicyMap map[NamespacedNameWithSection]*egv1a1.BackendTrafficPolicy,
	overrides policyScopeGraph,
	merged policyScopeGraph,
	policy *egv1a1.BackendTrafficPolicy,
	currTarget policyTargetReferenceWithSectionName,
) {
	var (
		targetedRoute RouteContext
		resolveErr    *status.PolicyResolveError
	)

	targetedRoute, resolveErr = resolveBackendTrafficPolicyRouteTargetRef(currTarget, routeMap)
	// Skip if the route is not found
	// It's not necessarily an error because the BackendTrafficPolicy may be
	// reconciled by multiple controllers. And the other controller may
	// have the target route.
	if targetedRoute == nil {
		return
	}

	// Collect the route's parent refs for policy status and merge handling.
	// At the same time, record this Route scope under each parent attachment
	// scope whose policy it can override.
	parentRefs := GetManagedParentReferences(targetedRoute)
	ancestorRefs := make([]*gwapiv1.ParentReference, 0, len(parentRefs))
	// parentRefCtxs holds parent gateway/listener contexts for using in policy merge logic.
	parentRefCtxs := make([]*RouteParentContext, 0, len(parentRefs))
	routeNN := utils.NamespacedName(targetedRoute)
	routeAsChildScope := routeScope(routeNN, string(targetedRoute.GetRouteType()))
	for _, p := range parentRefs {
		parentNamespace := targetedRoute.GetNamespace()
		if p.Namespace != nil {
			parentNamespace = string(*p.Namespace)
		}
		parentNN := types.NamespacedName{Namespace: parentNamespace, Name: string(p.Name)}

		if p.Kind == nil || *p.Kind == resource.KindGateway {
			// Record the Route under the Gateway scope it attaches to:
			// Gateway listener when sectionName is set, otherwise Gateway.
			if p.SectionName != nil {
				overrides.Add(gatewayListenerScope(parentNN, *p.SectionName), routeAsChildScope)
			} else {
				overrides.Add(gatewayScope(parentNN), routeAsChildScope)
			}

			// Do need a section name since the policy is targeting to a route.
			ancestorRef := getAncestorRefForPolicy(parentNN, p.SectionName)
			ancestorRefs = append(ancestorRefs, &ancestorRef)
			if parentRefCtx := targetedRoute.GetRouteParentContext(p); parentRefCtx != nil {
				parentRefCtxs = append(parentRefCtxs, parentRefCtx)
			}
		} else if *p.Kind == resource.KindListenerSet {
			// The Route attaches through a ListenerSet. Resolve the ListenerSet
			// so its parent Gateway can be registered as structural containment;
			// the Route relationship itself is recorded under the ListenerSet
			// scope below.
			lsCtx, ok := listenerSetMap[parentNN]
			if !ok {
				continue
			}

			parentGwNN := types.NamespacedName{
				Name:      string(lsCtx.Spec.ParentRef.Name),
				Namespace: NamespaceDerefOr(lsCtx.Spec.ParentRef.Namespace, lsCtx.Namespace),
			}
			overrides.RegisterListenerSet(parentNN, parentGwNN)

			// Record at the most-specific LS scope.
			if p.SectionName != nil {
				overrides.Add(listenerSetListenerScope(parentNN, *p.SectionName), routeAsChildScope)
			} else {
				overrides.Add(listenerSetScope(parentNN), routeAsChildScope)
			}

			// ListenerSet-attached Route policies report status against the
			// ListenerSet itself.
			ancestorRef := getAncestorRefForListenerSetPolicy(parentNN, p.SectionName)
			ancestorRefs = append(ancestorRefs, &ancestorRef)
			if parentRefCtx := targetedRoute.GetRouteParentContext(p); parentRefCtx != nil {
				parentRefCtxs = append(parentRefCtxs, parentRefCtx)
			}
		}
	}

	// Set conditions for resolve error, then skip current xroute
	if resolveErr != nil {
		status.SetResolveErrorForPolicyAncestors(&policy.Status,
			ancestorRefs,
			t.GatewayControllerName,
			policy.Generation,
			resolveErr,
		)
		// The policy is still admitted, so report its deprecated fields too.
		if deprecatedFields := deprecation.BackendTrafficPolicy(policy); len(deprecatedFields) > 0 {
			status.SetDeprecatedFieldsWarningForPolicyAncestors(&policy.Status, ancestorRefs, t.GatewayControllerName, policy.Generation, deprecatedFields)
		}
		return
	}

	// Protocol-specific validation: some BTP fields are HTTP-only and have no
	// effect when targeting TCP/TLS/UDP routes or a GRPCRoute. Emit a warning so
	// the user is informed, but continue translation — other fields (e.g. routingType)
	// are still valid and must be applied.
	if err := validateBackendTrafficPolicyForRoute(policy, string(targetedRoute.GetRouteType())); err != nil {
		for _, ancestorRef := range ancestorRefs {
			status.SetWarningForPolicyAncestor(&policy.Status,
				ancestorRef,
				t.GatewayControllerName,
				status.PolicyReasonUnsupportedField,
				err.Error(),
				policy.Generation,
			)
		}
		// do NOT return — translation continues so other fields remain effective
	}

	if policy.Spec.MergeType == nil {
		h3WarningsByListener, buildErr := t.translateBackendTrafficPolicyForRoute(policy, targetedRoute, currTarget, xdsIR, httpRouteIndex, nil)
		// Set each listener's warnings on the ancestor of the parentRef. A parentRef naming a whole Gateway or ListenerSet
		// reaches several listeners; their repeated warnings merge into one message on that ancestor in SetWarningForPolicyAncestor.
		for _, parent := range parentRefCtxs {
			for _, listener := range parent.listeners {
				status.SetWarningForPolicyAncestor(&policy.Status, new(parent.PolicyAncestorRef()), t.GatewayControllerName,
					status.PolicyReasonUnsupportedHTTP3Backend, h3WarningsByListener[irListenerName(listener)].message(), policy.Generation)
			}
		}
		// Set conditions for translation error if it got any
		if buildErr != nil {
			status.SetTranslationErrorForPolicyAncestors(&policy.Status,
				ancestorRefs,
				t.GatewayControllerName,
				policy.Generation,
				status.Error2ConditionMsg(buildErr),
			)
		}
	} else {
		// A single target on one listener cannot reuse a merge. Selectors may
		// resolve to multiple targets, so keep the cache for those policies.
		if len(policy.Spec.TargetRefs) <= 1 && len(policy.Spec.TargetSelectors) == 0 &&
			len(parentRefCtxs) == 1 && len(parentRefCtxs[0].listeners) == 1 {
			mergeCache = nil
		}
		// Merge with the closest policy in the Route's attachment hierarchy.
		// Gateway listeners check the Gateway listener policy first, then the
		// Gateway policy. ListenerSet listeners check the ListenerSet listener
		// policy, then the ListenerSet policy, then the parent Gateway policy;
		// they intentionally skip Gateway listener policies because those are
		// sibling scopes.
		h3WarningsByListener := map[string]http3Warnings{}
		listenerErrs := map[string]error{}
		for _, parent := range parentRefCtxs {
			// The listeners can merge with different parent policies, and fail on some of them
			// only, so collect their results and report them once for the parentRef.
			errMsgs, mergedWith := sets.New[string](), sets.New[string]()
			for _, listener := range parent.listeners {
				gwNN := utils.NamespacedName(listener.gateway.Gateway)
				var (
					parentPolicy *egv1a1.BackendTrafficPolicy
					parentScope  policyScope
				)

				if listener.isFromListenerSet() {
					lsNN := types.NamespacedName{
						Name:      listener.listenerSet.Name,
						Namespace: listener.listenerSet.Namespace,
					}
					lsListenerKey := NamespacedNameWithSection{NamespacedName: lsNN, SectionName: listener.Name}
					lsKey := NamespacedNameWithSection{NamespacedName: lsNN}
					gwKey := NamespacedNameWithSection{NamespacedName: gwNN}

					if p, ok := listenerSetPolicyMap[lsListenerKey]; ok {
						parentPolicy, parentScope = p, listenerSetListenerScope(lsNN, listener.Name)
					} else if p, ok := listenerSetPolicyMap[lsKey]; ok {
						parentPolicy, parentScope = p, listenerSetScope(lsNN)
					} else if p, ok := gatewayPolicyMap[gwKey]; ok {
						parentPolicy, parentScope = p, gatewayScope(gwNN)
					}
				} else {
					listenerMapKey := NamespacedNameWithSection{NamespacedName: gwNN, SectionName: listener.Name}
					gwMapKey := NamespacedNameWithSection{NamespacedName: gwNN}
					if p, ok := gatewayPolicyMap[listenerMapKey]; ok {
						parentPolicy, parentScope = p, gatewayListenerScope(gwNN, listener.Name)
					} else if p, ok := gatewayPolicyMap[gwMapKey]; ok {
						parentPolicy, parentScope = p, gatewayScope(gwNN)
					}
				}

				if parentPolicy == nil {
					// not found, fall back to the current policy
					name := irListenerName(listener)
					h3Warnings, applied := h3WarningsByListener[name]
					// a listener may occur multiple times in the parentRefCtxs, so we only need to translate once per listener
					if !applied {
						h3WarningsByListener, err := t.translateBackendTrafficPolicyForRoute(policy, targetedRoute, currTarget, xdsIR, httpRouteIndex, listener)
						h3Warnings = h3WarningsByListener[name]
						h3WarningsByListener[name], listenerErrs[name] = h3Warnings, err
					}

					// If a policy failed to build, report it on this parentRef's ancestor;
					// the error is cached so every parent reaching the listener reports it.
					if ownBuildErr := listenerErrs[name]; ownBuildErr != nil {
						errMsgs.Insert(status.Error2ConditionMsg(ownBuildErr))
					}

					// Report the listener's HTTP/3 warnings (disabled, or a setting ignored) on the parentRef's
					// ancestor;
					// the warnings are cached so every parent reaching the listener reports them.
					status.SetWarningForPolicyAncestor(&policy.Status, new(parent.PolicyAncestorRef()), t.GatewayControllerName,
						status.PolicyReasonUnsupportedHTTP3Backend, h3Warnings.message(), policy.Generation)
					continue
				}

				// merge with parent policy
				h3Warnings, applied := h3WarningsByListener[irListenerName(listener)]
				if !applied {
					var err error
					h3Warnings, err = t.translateBackendTrafficPolicyForRouteWithMerge(
						policy, parentPolicy, currTarget, listener, targetedRoute, xdsIR, httpRouteIndex, mergeCache,
					)
					if err != nil {
						errMsgs.Insert(status.Error2ConditionMsg(err))
						continue
					}
					h3WarningsByListener[irListenerName(listener)] = h3Warnings
				}
				status.SetWarningForPolicyAncestor(&policy.Status, new(parent.PolicyAncestorRef()), t.GatewayControllerName,
					status.PolicyReasonUnsupportedHTTP3Backend, h3Warnings.message(), policy.Generation)

				// Record the merged route under the parent scope so the parent's
				// status can list the routes that were merged into it.
				merged.Add(parentScope, routeAsChildScope)
				mergedWith.Insert(utils.NamespacedName(parentPolicy).String())
			}

			status.SetMergeResultForPolicyAncestor(&policy.Status, new(parent.PolicyAncestorRef()), t.GatewayControllerName, policy.Generation, errMsgs, mergedWith)
		}
	}

	// Set Accepted condition if it is unset
	status.SetAcceptedForPolicyAncestors(&policy.Status, ancestorRefs, t.GatewayControllerName, policy.Generation)

	// Check for deprecated fields and set warning if any are found
	if deprecatedFields := deprecation.BackendTrafficPolicy(policy); len(deprecatedFields) > 0 {
		status.SetDeprecatedFieldsWarningForPolicyAncestors(&policy.Status, ancestorRefs, t.GatewayControllerName, policy.Generation, deprecatedFields)
	}
	if err := validateHealthCheckPayloads(policy.Spec.HealthCheck); err != nil {
		for _, ancestorRef := range ancestorRefs {
			status.SetWarningForPolicyAncestor(&policy.Status, ancestorRef, t.GatewayControllerName,
				status.PolicyReasonUnsupportedField, healthCheckIgnoredPrefix+err.Error(), policy.Generation)
		}
	}

	// Check if this policy is overridden by other policies targeting at route rule levels
	// If policy target is route rule, we can skip the check
	if currTarget.SectionName != nil {
		return
	}

	key := policyTargetRouteKey{
		Kind:      string(currTarget.Kind),
		Name:      string(currTarget.Name),
		Namespace: string(currTarget.Namespace),
	}
	overriddenTargetsMessage := getOverriddenTargetsMessageForRoute(routeMap[key], currTarget.SectionName)
	if overriddenTargetsMessage != "" {
		status.SetConditionForPolicyAncestors(&policy.Status,
			ancestorRefs,
			t.GatewayControllerName,
			egv1a1.PolicyConditionOverridden,
			metav1.ConditionTrue,
			egv1a1.PolicyReasonOverridden,
			"This policy is being overridden by other backendTrafficPolicy for "+overriddenTargetsMessage,
			policy.Generation,
		)
	}
}

func (t *Translator) processBackendTrafficPolicyForListenerSet(
	xdsIR resource.XdsIRMap,
	gatewayMap map[types.NamespacedName]*policyGatewayTargetContext,
	listenerSetMap map[types.NamespacedName]*policyListenerSetTargetContext,
	overrides policyScopeGraph,
	merged policyScopeGraph,
	policy *egv1a1.BackendTrafficPolicy,
	currTarget policyTargetReferenceWithSectionName,
) {
	var (
		targeted   *gwapiv1.ListenerSet
		resolveErr *status.PolicyResolveError
	)

	targeted, resolveErr = resolveBackendTrafficPolicyListenerSetTargetRef(currTarget, listenerSetMap)
	// Skip if the ListenerSet is not found. It may be reconciled by another controller.
	if targeted == nil {
		return
	}

	parentGatewayNN := types.NamespacedName{
		Name:      string(targeted.Spec.ParentRef.Name),
		Namespace: NamespaceDerefOr(targeted.Spec.ParentRef.Namespace, targeted.Namespace),
	}
	gateway, ok := gatewayMap[parentGatewayNN]
	// The ListenerSet may exist while its parent Gateway is not in the accepted
	// Gateway set for this translation run.
	if !ok {
		return
	}

	// Use the ListenerSet itself as the policy ancestor (not the parent Gateway).
	listenerSetNN := utils.NamespacedName(targeted)
	ancestorRef := getAncestorRefForListenerSetPolicy(listenerSetNN, currTarget.SectionName)

	// Set conditions for resolve error, then skip current ListenerSet
	if resolveErr != nil {
		status.SetResolveErrorForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			policy.Generation,
			resolveErr,
		)
		// The policy is still admitted, so report its deprecated fields too.
		if deprecatedFields := deprecation.BackendTrafficPolicy(policy); len(deprecatedFields) > 0 {
			status.SetDeprecatedFieldsWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName, policy.Generation, deprecatedFields)
		}
		return
	}

	// Record the ListenerSet policy under the scope it attaches to. Listener
	// policies are children of the ListenerSet scope; ListenerSet-wide policies
	// are children of the parent Gateway scope.
	if currTarget.SectionName != nil {
		overrides.RegisterListenerSet(listenerSetNN, parentGatewayNN)
		overrides.Add(listenerSetScope(listenerSetNN), listenerSetListenerScope(listenerSetNN, *currTarget.SectionName))
	} else {
		overrides.Add(gatewayScope(parentGatewayNN), listenerSetScope(listenerSetNN))
	}

	h3Warnings, err := t.translateBackendTrafficPolicyForListenerSet(policy, gateway.GatewayContext, targeted, currTarget, xdsIR)
	if err != nil {
		status.SetTranslationErrorForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			policy.Generation,
			status.Error2ConditionMsg(err),
		)
	}
	status.SetWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName,
		status.PolicyReasonUnsupportedHTTP3Backend, h3Warnings.message(), policy.Generation)

	// Set Accepted condition if it is unset
	status.SetAcceptedForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName, policy.Generation)

	// Determine this policy's own scope so we can look up routes merged into it
	// and child scopes overriding it.
	var lsParentScope policyScope
	if currTarget.SectionName == nil {
		lsParentScope = listenerSetScope(listenerSetNN)
	} else {
		lsParentScope = listenerSetListenerScope(listenerSetNN, *currTarget.SectionName)
	}

	mergedScopes := merged.GetDirectChildren(lsParentScope)
	mergedMessage := formatPolicyScopes(mergedScopes)
	// Merged routes are excluded from the override message so a route doesn't
	// appear in both sections.
	overriddenMessage := formatPolicyScopes(overrides.GetWithDescendants(lsParentScope).Difference(mergedScopes))
	if mergedMessage != "" {
		status.SetConditionForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			egv1a1.PolicyConditionMerged,
			metav1.ConditionTrue,
			egv1a1.PolicyReasonMerged,
			"This policy is being merged by other backendTrafficPolicies for "+mergedMessage,
			policy.Generation,
		)
	}
	if overriddenMessage != "" {
		status.SetConditionForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			egv1a1.PolicyConditionOverridden,
			metav1.ConditionTrue,
			egv1a1.PolicyReasonOverridden,
			"This policy is being overridden by other backendTrafficPolicies for "+overriddenMessage,
			policy.Generation,
		)
	}

	// Check for deprecated fields and set warning if any are found
	if deprecatedFields := deprecation.BackendTrafficPolicy(policy); len(deprecatedFields) > 0 {
		status.SetDeprecatedFieldsWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName, policy.Generation, deprecatedFields)
	}
	if err := validateHealthCheckPayloads(policy.Spec.HealthCheck); err != nil {
		status.SetWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName,
			status.PolicyReasonUnsupportedField, healthCheckIgnoredPrefix+err.Error(), policy.Generation)
	}
}

func (t *Translator) processBackendTrafficPolicyForGateway(
	xdsIR resource.XdsIRMap,
	gatewayMap map[types.NamespacedName]*policyGatewayTargetContext,
	overrides policyScopeGraph,
	merged policyScopeGraph,
	policy *egv1a1.BackendTrafficPolicy,
	currTarget policyTargetReferenceWithSectionName,
) {
	var (
		targetedGateway *GatewayContext
		resolveErr      *status.PolicyResolveError
	)

	// Negative statuses have already been assigned so it's safe to skip
	targetedGateway, resolveErr = resolveBackendTrafficPolicyGatewayTargetRef(currTarget, gatewayMap)
	if targetedGateway == nil {
		return
	}

	// Find its ancestor reference by resolved gateway, even with resolve error
	gatewayNN := utils.NamespacedName(targetedGateway)
	ancestorRef := getAncestorRefForPolicy(gatewayNN, currTarget.SectionName)

	// Set conditions for resolve error, then skip current gateway
	if resolveErr != nil {
		status.SetResolveErrorForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			policy.Generation,
			resolveErr,
		)
		// The policy is still admitted, so report its deprecated fields too.
		if deprecatedFields := deprecation.BackendTrafficPolicy(policy); len(deprecatedFields) > 0 {
			status.SetDeprecatedFieldsWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName, policy.Generation, deprecatedFields)
		}
		return
	}

	// Record this policy as an override of the parent Gateway scope when the
	// target is a Gateway listener (sectionName set).
	if currTarget.SectionName != nil {
		overrides.Add(gatewayScope(gatewayNN), gatewayListenerScope(gatewayNN, *currTarget.SectionName))
	}

	// Set conditions for translation error if it got any
	h3Warnings, err := t.translateBackendTrafficPolicyForGateway(policy, targetedGateway, currTarget, xdsIR)
	if err != nil {
		status.SetTranslationErrorForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			policy.Generation,
			status.Error2ConditionMsg(err),
		)
	}
	status.SetWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName,
		status.PolicyReasonUnsupportedHTTP3Backend, h3Warnings.message(), policy.Generation)

	// Set Accepted condition if it is unset
	status.SetAcceptedForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName, policy.Generation)

	// Check for deprecated fields and set warning if any are found
	if deprecatedFields := deprecation.BackendTrafficPolicy(policy); len(deprecatedFields) > 0 {
		status.SetDeprecatedFieldsWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName, policy.Generation, deprecatedFields)
	}
	if err := validateHealthCheckPayloads(policy.Spec.HealthCheck); err != nil {
		status.SetWarningForPolicyAncestor(&policy.Status, &ancestorRef, t.GatewayControllerName,
			status.PolicyReasonUnsupportedField, healthCheckIgnoredPrefix+err.Error(), policy.Generation)
	}

	// Determine this policy's own scope so we can look up merged and overriding
	// child scopes from the relation maps.
	var parentScope policyScope
	if currTarget.SectionName == nil {
		parentScope = gatewayScope(gatewayNN)
	} else {
		parentScope = gatewayListenerScope(gatewayNN, *currTarget.SectionName)
	}

	mergedScopes := merged.GetDirectChildren(parentScope)
	mergedMessage := formatPolicyScopes(mergedScopes)
	// Merged routes are excluded from the override message so a route doesn't
	// appear in both sections.
	overriddenMessage := formatPolicyScopes(overrides.GetWithDescendants(parentScope).Difference(mergedScopes))

	if mergedMessage != "" {
		status.SetConditionForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			egv1a1.PolicyConditionMerged,
			metav1.ConditionTrue,
			egv1a1.PolicyReasonMerged,
			"This policy is being merged by other backendTrafficPolicies for "+mergedMessage,
			policy.Generation,
		)
	}
	if overriddenMessage != "" {
		status.SetConditionForPolicyAncestor(&policy.Status,
			&ancestorRef,
			t.GatewayControllerName,
			egv1a1.PolicyConditionOverridden,
			metav1.ConditionTrue,
			egv1a1.PolicyReasonOverridden,
			"This policy is being overridden by other backendTrafficPolicies for "+overriddenMessage,
			policy.Generation,
		)
	}
}

func resolveBackendTrafficPolicyGatewayTargetRef(
	target policyTargetReferenceWithSectionName,
	gateways map[types.NamespacedName]*policyGatewayTargetContext,
) (*GatewayContext, *status.PolicyResolveError) {
	// Check if the gateway exists
	key := types.NamespacedName{
		Name:      string(target.Name),
		Namespace: string(target.Namespace),
	}
	gateway, ok := gateways[key]

	// Gateway not found
	if !ok {
		return nil, nil
	}

	// If sectionName is set, make sure it's valid
	if target.SectionName != nil {
		if err := validateGatewayListenerSectionName(
			*target.SectionName,
			key,
			gatewayDirectListeners(gateway.GatewayContext),
		); err != nil {
			return gateway.GatewayContext, err
		}
	}

	if target.SectionName == nil {
		// Check if another policy targeting the same Gateway exists
		if gateway.attached {
			message := fmt.Sprintf("Unable to target Gateway %s, another BackendTrafficPolicy has already attached to it",
				string(target.Name))

			return gateway.GatewayContext, &status.PolicyResolveError{
				Reason:  gwapiv1.PolicyReasonConflicted,
				Message: message,
			}
		}

		// Set context and save
		gateway.attached = true
	} else {
		listenerName := string(*target.SectionName)
		if gateway.attachedToListeners != nil && gateway.attachedToListeners.Has(listenerName) {
			message := fmt.Sprintf("Unable to target Listener %s/%s, another BackendTrafficPolicy has already attached to it",
				key, listenerName)

			return gateway.GatewayContext, &status.PolicyResolveError{
				Reason:  gwapiv1.PolicyReasonConflicted,
				Message: message,
			}
		}
		if gateway.attachedToListeners == nil {
			gateway.attachedToListeners = make(sets.Set[string])
		}
		gateway.attachedToListeners.Insert(listenerName)
	}

	gateways[key] = gateway

	return gateway.GatewayContext, nil
}

func resolveBackendTrafficPolicyListenerSetTargetRef(
	target policyTargetReferenceWithSectionName,
	listenerSets map[types.NamespacedName]*policyListenerSetTargetContext,
) (*gwapiv1.ListenerSet, *status.PolicyResolveError) {
	// Find the ListenerSet
	key := types.NamespacedName{
		Name:      string(target.Name),
		Namespace: string(target.Namespace),
	}
	ls, ok := listenerSets[key]
	// ListenerSet not found
	// It's not an error if the ListenerSet is not found because the BackendTrafficPolicy
	// may be reconciled by multiple controllers, and the ListenerSet may not be managed
	// by this controller.
	if !ok {
		return nil, nil
	}

	// If sectionName is set, make sure its valid
	if target.SectionName != nil {
		if err := validateListenerSetListenerSectionName(
			*target.SectionName,
			key,
			ls.Spec.Listeners,
		); err != nil {
			return ls.ListenerSet, err
		}
	}

	if target.SectionName == nil {
		// Check if another policy targeting the same ListenerSet exists
		if ls.attached {
			message := fmt.Sprintf("Unable to target ListenerSet %s, another BackendTrafficPolicy has already attached to it",
				string(target.Name))

			return ls.ListenerSet, &status.PolicyResolveError{
				Reason:  gwapiv1.PolicyReasonConflicted,
				Message: message,
			}
		}
		ls.attached = true
	} else {
		listenerName := string(*target.SectionName)
		if ls.attachedToListeners != nil && ls.attachedToListeners.Has(listenerName) {
			message := fmt.Sprintf("Unable to target Listener %s/%s, another BackendTrafficPolicy has already attached to it",
				string(target.Name), listenerName)

			return ls.ListenerSet, &status.PolicyResolveError{
				Reason:  gwapiv1.PolicyReasonConflicted,
				Message: message,
			}
		}
		if ls.attachedToListeners == nil {
			ls.attachedToListeners = make(sets.Set[string])
		}
		ls.attachedToListeners.Insert(listenerName)
	}

	listenerSets[key] = ls

	return ls.ListenerSet, nil
}

func resolveBackendTrafficPolicyRouteTargetRef(
	target policyTargetReferenceWithSectionName,
	routes map[policyTargetRouteKey]*policyRouteTargetContext,
) (RouteContext, *status.PolicyResolveError) {
	// Check if the route exists
	key := policyTargetRouteKey{
		Kind:      string(target.Kind),
		Name:      string(target.Name),
		Namespace: string(target.Namespace),
	}

	route, ok := routes[key]
	// Route not found
	if !ok {
		return nil, nil
	}

	// If sectionName is set, make sure it's valid
	if target.SectionName != nil {
		if err := validateRouteRuleSectionName(*target.SectionName, key, route); err != nil {
			return route.RouteContext, err
		}
	}

	if target.SectionName == nil {
		// Check if another policy targeting the same xRoute exists
		if route.attached {
			message := fmt.Sprintf("Unable to target %s %s, another BackendTrafficPolicy has already attached to it",
				string(target.Kind), string(target.Name))

			return route.RouteContext, &status.PolicyResolveError{
				Reason:  gwapiv1.PolicyReasonConflicted,
				Message: message,
			}
		}
		route.attached = true
	} else {
		routeRuleName := string(*target.SectionName)
		if route.attachedToRouteRules != nil && route.attachedToRouteRules.Has(routeRuleName) {
			message := fmt.Sprintf("Unable to target RouteRule %s/%s, another BackendTrafficPolicy has already attached to it",
				string(target.Name), routeRuleName)

			return route.RouteContext, &status.PolicyResolveError{
				Reason:  gwapiv1.PolicyReasonConflicted,
				Message: message,
			}
		}
		if route.attachedToRouteRules == nil {
			route.attachedToRouteRules = make(sets.Set[string])
		}
		route.attachedToRouteRules.Insert(routeRuleName)
	}

	routes[key] = route

	return route.RouteContext, nil
}

// translateBackendTrafficPolicyForRoute applies the policy's own traffic features to the
// route, on every listener it attaches to or only on policyTargetListener when given, and
// returns the HTTP/3 warnings raised per listener, keyed by IR listener name.
func (t *Translator) translateBackendTrafficPolicyForRoute(
	policy *egv1a1.BackendTrafficPolicy,
	route RouteContext,
	target policyTargetReferenceWithSectionName,
	xdsIR resource.XdsIRMap,
	httpRouteIndex backendTrafficPolicyHTTPRouteIndex,
	policyTargetListener *ListenerContext,
) (map[string]http3Warnings, error) {
	h3Warnings := map[string]http3Warnings{}
	tf, errs := t.buildTrafficFeatures(policy, nil)
	if tf == nil {
		// should not happen
		return h3Warnings, nil
	}

	var targetListenerName string
	if policyTargetListener != nil {
		targetListenerName = irListenerName(policyTargetListener)
	}

	// Apply IR to all relevant routes
	for key, x := range xdsIR {
		// if policyTargetListener is not nil, only apply within its parent Gateway
		if policyTargetListener != nil && key != t.getIRKey(policyTargetListener.gateway.Gateway) {
			// Skip if not the gateway wanted
			continue
		}
		t.applyTrafficFeatureToRoute(route, tf, errs, policy, target, x, httpRouteIndex, targetListenerName, h3Warnings)
	}

	return h3Warnings, errs
}

// Reuse consecutive merges of the same policy pair within one policy pass.
// A single entry avoids a map and retaining every merged policy until the pass ends.
type backendTrafficPolicyMergeCache struct {
	key    [2]*egv1a1.BackendTrafficPolicy
	policy *egv1a1.BackendTrafficPolicy
	owners *backendTrafficPolicyOwners
	err    error
}

func (t *Translator) translateBackendTrafficPolicyForRouteWithMerge(
	policy, parentPolicy *egv1a1.BackendTrafficPolicy,
	target policyTargetReferenceWithSectionName,
	policyTargetListener *ListenerContext, route RouteContext,
	xdsIR resource.XdsIRMap,
	httpRouteIndex backendTrafficPolicyHTTPRouteIndex,
	mergeCache *backendTrafficPolicyMergeCache,
) (http3Warnings, error) {
	var (
		mergedPolicy *egv1a1.BackendTrafficPolicy
		owners       *backendTrafficPolicyOwners
		err          error
	)
	if mergeCache == nil {
		mergedPolicy, owners, err = t.mergeBackendTrafficPolicy(policy, parentPolicy)
	} else {
		key := [2]*egv1a1.BackendTrafficPolicy{policy, parentPolicy}
		if mergeCache.key != key {
			mergedPolicy, owners, err = t.mergeBackendTrafficPolicy(policy, parentPolicy)
			*mergeCache = backendTrafficPolicyMergeCache{key: key, policy: mergedPolicy, owners: owners, err: err}
		}
		mergedPolicy, owners, err = mergeCache.policy, mergeCache.owners, mergeCache.err
	}
	if err != nil {
		return nil, fmt.Errorf("error merging policies: %w", err)
	}

	// Build traffic features from the merged policy
	tf, buildErr := t.buildTrafficFeatures(mergedPolicy, owners)
	if tf == nil {
		// should not happen
		return nil, nil
	}

	// Since GlobalRateLimit merge relies on IR auto-generated key: (<policy-ns>/<policy-name>/rule/<rule-index>)
	// We can't simply merge the BTP's using utils.Merge() we need to specifically merge the GlobalRateLimit.Rules using IR fields.
	// Since ir.TrafficFeatures is not a built-in Kubernetes API object with defined merging strategies and it does not support a deep merge (for lists/maps).

	// Handle rate limit merging cases:
	// 1. Both policies have rate limits - merge them
	// 2. Only gateway policy has rate limits - preserve gateway policy's rule names
	// 3. Only route policy has rate limits - use route policy's rule names (default behavior)
	if policy.Spec.RateLimit != nil && parentPolicy.Spec.RateLimit != nil {
		tfGW, _ := t.buildTrafficFeatures(parentPolicy, nil)
		tfRoute, _ := t.buildTrafficFeatures(policy, nil)

		if tfGW != nil && tfRoute != nil &&
			tfGW.RateLimit != nil && tfRoute.RateLimit != nil {

			mergedRL, err := utils.Merge(tfGW.RateLimit, tfRoute.RateLimit, *policy.Spec.MergeType)
			if err != nil {
				return nil, fmt.Errorf("error merging rate limits: %w", err)
			}
			// Replace the rate limit in the merged features if successful
			tf.RateLimit = mergedRL
		}
	} else if policy.Spec.RateLimit == nil && parentPolicy.Spec.RateLimit != nil {
		// Case 2: Only gateway policy has rate limits - preserve gateway policy's rule names
		tfGW, _ := t.buildTrafficFeatures(parentPolicy, nil)
		if tfGW != nil && tfGW.RateLimit != nil {
			// Use the gateway policy's rate limit with its original rule names
			tf.RateLimit = tfGW.RateLimit
		}
	}
	// Case 3: Only route policy has rate limits or neither has rate limits - use default behavior (tf already built from merged policy)

	x, ok := xdsIR[t.getIRKey(policyTargetListener.gateway.Gateway)]
	if !ok {
		// should not happen.
		return nil, nil
	}
	h3Warnings := map[string]http3Warnings{}
	t.applyTrafficFeatureToRoute(route, tf, buildErr, mergedPolicy, target, x, httpRouteIndex, irListenerName(policyTargetListener), h3Warnings)

	return h3Warnings[irListenerName(policyTargetListener)], buildErr
}

// The index lives for one policy pass. A listener's first lookup uses the
// existing scan; only repeated lookups pay the cost of building an index.
type backendTrafficPolicyHTTPRouteIndex map[*ir.HTTPListener]map[policyTargetRouteKey][]*ir.HTTPRoute

func (idx backendTrafficPolicyHTTPRouteIndex) routesFor(listener *ir.HTTPListener, route RouteContext) []*ir.HTTPRoute {
	if idx == nil {
		return listener.Routes
	}
	routes, ok := idx[listener]
	if !ok {
		idx[listener] = nil
		return listener.Routes
	}
	if routes == nil {
		routes = make(map[policyTargetRouteKey][]*ir.HTTPRoute)
		for _, r := range listener.Routes {
			if r.Metadata == nil {
				continue
			}
			key := policyTargetRouteKey{
				Kind:      r.Metadata.Kind,
				Namespace: r.Metadata.Namespace,
				Name:      r.Metadata.Name,
			}
			routes[key] = append(routes[key], r)
		}
		idx[listener] = routes
	}
	return routes[policyTargetRouteKey{
		Kind:      string(route.GetRouteType()),
		Namespace: route.GetNamespace(),
		Name:      route.GetName(),
	}]
}

// applyTrafficFeatureToRoute applies tf to the route's IR entries in x. A non-nil buildErr
// means the policy could not be built, so matching HTTP routes get a 500 direct response
// instead. Routes that have to drop HTTP/3 are recorded in warnings.
func (t *Translator) applyTrafficFeatureToRoute(route RouteContext,
	tf *ir.TrafficFeatures, buildErr error,
	policy *egv1a1.BackendTrafficPolicy,
	target policyTargetReferenceWithSectionName,
	x *ir.Xds,
	httpRouteIndex backendTrafficPolicyHTTPRouteIndex,
	policyTargetListenerName string,
	h3Warnings map[string]http3Warnings,
) {
	routeStatName := ""
	if tf.Telemetry != nil && tf.Telemetry.Metrics != nil {
		routeStatName = ptr.Deref(tf.Telemetry.Metrics.RouteStatName, "")
	}

	prefix := irRoutePrefix(route)
	for _, tcp := range x.TCP {
		// if listenerName is not nil, only apply to the specific listener
		if policyTargetListenerName != "" && policyTargetListenerName != tcp.Name {
			// Skip if not the listener wanted
			continue
		}
		for _, r := range tcp.Routes {
			// If specified the sectionName in policy target, must match route rule from ir route metadata.
			if target.SectionName != nil && string(*target.SectionName) != r.Destination.Metadata.SectionName {
				continue
			}
			if strings.HasPrefix(r.Destination.Name, prefix) {
				// only set attributes which weren't already set by a more
				// specific policy
				setIfNil(&r.LoadBalancer, tf.LoadBalancer)
				setIfNil(&r.ProxyProtocol, tf.ProxyProtocol)
				setIfNil(&r.HealthCheck, nonUDPHealthCheck(tf.HealthCheck))
				setIfNil(&r.CircuitBreaker, tf.CircuitBreaker)
				setIfNil(&r.TCPKeepalive, tf.TCPKeepalive)
				setIfNil(&r.Timeout, tf.Timeout)
				setIfNil(&r.BackendConnection, tf.BackendConnection)
				setIfNil(&r.DNS, tf.DNS)
				setIfNil(&r.StatName, buildRouteStatName(routeStatName, r.Metadata))
				appendTrafficPolicyMetadata(r.Metadata, policy)
			}
		}
	}

	for _, udp := range x.UDP {
		// if listenerName is not nil, only apply to the specific listener
		if policyTargetListenerName != "" && policyTargetListenerName != udp.Name {
			// Skip if not the listener wanted
			continue
		}
		if udp.Route != nil {
			r := udp.Route
			// If specified the sectionName in policy target, must match route rule from ir route metadata.
			if target.SectionName != nil && string(*target.SectionName) != r.Destination.Metadata.SectionName {
				continue
			}
			if strings.HasPrefix(r.Destination.Name, prefix) {
				// only set attributes which weren't already set by a more
				// specific policy
				setIfNil(&r.LoadBalancer, tf.LoadBalancer)
				setIfNil(&r.HealthCheck, udpHealthCheck(tf.HealthCheck))
				setIfNil(&r.DNS, tf.DNS)
				setIfNil(&r.CircuitBreaker, tf.CircuitBreaker.UDPOnly())
			}
		}
	}

	routesWithDirectResponse := sets.New[string]()
	for _, http := range x.HTTP {
		// if listenerName is not nil, only apply to the specific listener
		if policyTargetListenerName != "" && policyTargetListenerName != http.Name {
			// Skip if not the listener wanted
			continue
		}
		perListener := h3Warnings[http.Name]
		if perListener == nil {
			perListener = http3Warnings{}
			h3Warnings[http.Name] = perListener
		}
		for _, r := range httpRouteIndex.routesFor(http, route) {
			// If specified the sectionName in policy target, must match route rule from ir route metadata.
			if target.SectionName != nil && string(*target.SectionName) != r.Metadata.SectionName {
				continue
			}
			// Apply if there is a match
			if strings.HasPrefix(r.Name, prefix) {
				// If any of the features are already set, it means that a more specific
				// policy (targeting xRoute rule) has already set it, so we skip it.
				if r.Traffic != nil || r.UseClientProtocol != nil {
					continue
				}

				r.StatName = buildRouteStatName(routeStatName, r.Metadata)
				if buildErr != nil {
					// Return a 500 direct response
					r.DirectResponse = &ir.CustomResponse{
						StatusCode: new(uint32(500)),
					}
					routesWithDirectResponse.Insert(r.Name)
					continue
				}

				r.Traffic = tf.DeepCopy()
				if r.Traffic != nil {
					r.Traffic.HealthCheck = nonUDPHealthCheck(r.Traffic.HealthCheck)
				}

				if r.Traffic != nil && r.Traffic.LoadBalancer != nil &&
					r.Traffic.LoadBalancer.BackendUtilization != nil &&
					!ptr.Deref(r.Traffic.LoadBalancer.BackendUtilization.KeepResponseHeaders, false) {
					headersToRemove := []string{"endpoint-load-metrics", "endpoint-load-metrics-bin"}
					for _, h := range headersToRemove {
						found := false
						for _, existing := range r.RemoveResponseHeaders {
							if existing == h {
								found = true
								break
							}
						}
						if !found {
							r.RemoveResponseHeaders = append(r.RemoveResponseHeaders, h)
						}
					}
				}

				if localTo, err := buildBackendSettingsTimeout(&policy.Spec.BackendSettings); err == nil {
					r.Traffic.Timeout = localTo
				}

				if policy.Spec.UseClientProtocol != nil {
					r.UseClientProtocol = policy.Spec.UseClientProtocol
				}
				applyRouteHTTP3(r, perListener)
				appendTrafficPolicyMetadata(r.Metadata, policy)
			}
		}
	}
	if len(routesWithDirectResponse) > 0 {
		t.Logger.Info("setting 500 direct response in routes due to errors in BackendTrafficPolicy",
			"policy", utils.NamespacedName(policy),
			"routes", sets.List(routesWithDirectResponse),
			"error", buildErr,
		)
	}
}

// mergeBackendTrafficPolicy merges route policy into gateway policy, returning the merged
// policy and the per-field owners used to resolve references against the contributing
// policy's namespace.
func (t *Translator) mergeBackendTrafficPolicy(routePolicy, gwPolicy *egv1a1.BackendTrafficPolicy) (*egv1a1.BackendTrafficPolicy, *backendTrafficPolicyOwners, error) {
	if routePolicy.Spec.MergeType == nil || gwPolicy == nil {
		return routePolicy, nil, nil
	}

	mergedPolicy, err := utils.Merge(gwPolicy, routePolicy, *routePolicy.Spec.MergeType)
	if err != nil {
		return nil, nil, err
	}
	return mergedPolicy, buildBackendTrafficPolicyOwners(routePolicy, gwPolicy), nil
}

// buildClusterTrafficFeatures builds the cluster-scoped subset so a route-scoped field error can't block it.
func (t *Translator) buildClusterTrafficFeatures(policy *egv1a1.BackendTrafficPolicy) (*ir.ClusterTrafficFeatures, error) {
	var (
		lb        *ir.LoadBalancer
		pp        *ir.ProxyProtocol
		hc        *ir.HealthCheck
		ac        *ir.AdmissionControl
		cb        *ir.CircuitBreaker
		to        *ir.Timeout
		ka        *ir.TCPKeepalive
		bc        *ir.BackendConnection
		ds        *ir.DNS
		h1        *ir.HTTP1Settings
		h2        *ir.HTTP2Settings
		err, errs error
	)

	if lb, err = buildLoadBalancer(&policy.Spec.BackendSettings); err != nil {
		err = perr.WithMessage(err, "LoadBalancer")
		errs = errors.Join(errs, err)
	}
	pp = buildProxyProtocol(&policy.Spec.BackendSettings)
	// An invalid payload only drops the active check here; the callers report it as a warning.
	hc, _ = buildHealthCheck(&policy.Spec.BackendSettings)
	if cb, err = buildCircuitBreaker(&policy.Spec.BackendSettings); err != nil {
		err = perr.WithMessage(err, "CircuitBreaker")
		errs = errors.Join(errs, err)
	}
	if policy.Spec.AdmissionControl != nil {
		ac = t.buildAdmissionControl(policy)
	}
	if ka, err = buildTCPKeepAlive(&policy.Spec.BackendSettings); err != nil {
		err = perr.WithMessage(err, "TCPKeepalive")
		errs = errors.Join(errs, err)
	}

	if to, err = buildBackendSettingsTimeout(&policy.Spec.BackendSettings); err != nil {
		err = perr.WithMessage(err, "Timeout")
		errs = errors.Join(errs, err)
	}

	if bc, err = buildBackendConnection(&policy.Spec.BackendSettings); err != nil {
		err = perr.WithMessage(err, "BackendConnection")
		errs = errors.Join(errs, err)
	}

	if h2, err = buildIRHTTP2Settings(policy.Spec.HTTP2); err != nil {
		err = perr.WithMessage(err, "HTTP2")
		errs = errors.Join(errs, err)
	}

	ds = translateDNS(&policy.Spec.BackendSettings, utils.NamespacedName(policy).String())

	h1 = translateBackendHTTP1Settings(policy.Spec.HTTP1)

	return &ir.ClusterTrafficFeatures{
		LoadBalancer:      lb,
		ProxyProtocol:     pp,
		HealthCheck:       hc,
		AdmissionControl:  ac,
		CircuitBreaker:    cb,
		Timeout:           to,
		TCPKeepalive:      ka,
		BackendConnection: bc,
		HTTP1:             h1,
		HTTP2:             h2,
		HTTP3:             buildIRBackendHTTP3Settings(policy.Spec.HTTP3),
		DNS:               ds,
	}, errs
}

// buildTrafficFeatures builds IR traffic features from a BackendTrafficPolicy. owners is
// the per-field owners for a merged policy, or nil to resolve references against the
// policy's own namespace.
func (t *Translator) buildTrafficFeatures(policy *egv1a1.BackendTrafficPolicy, owners *backendTrafficPolicyOwners) (*ir.TrafficFeatures, error) {
	cf, errs := t.buildClusterTrafficFeatures(policy)

	var (
		rl          *ir.RateLimit
		bl          *ir.BandwidthLimit
		fi          *ir.FaultInjection
		rt          *ir.Retry
		ro          *ir.ResponseOverride
		rb          *ir.RequestBuffer
		rbbl        *uint64
		cp          []*ir.Compression
		httpUpgrade []ir.HTTPUpgradeConfig
		err         error
	)

	if policy.Spec.RateLimit != nil {
		if rl, err = t.buildRateLimit(policy); err != nil {
			err = perr.WithMessage(err, "RateLimit")
			errs = errors.Join(errs, err)
		}
	}
	if policy.Spec.BandwidthLimit != nil {
		if bl, err = buildBandwidthLimit(policy.Spec.BandwidthLimit); err != nil {
			err = perr.WithMessage(err, "BandwidthLimit")
			errs = errors.Join(errs, err)
		}
	}
	if policy.Spec.FaultInjection != nil {
		fi = t.buildFaultInjection(policy)
	}

	if rt, err = buildRetry(policy.Spec.Retry); err != nil {
		err = perr.WithMessage(err, "Retry")
		errs = errors.Join(errs, err)
	}

	if ro, err = t.buildResponseOverride(policy, owners); err != nil {
		err = perr.WithMessage(err, "ResponseOverride")
		errs = errors.Join(errs, err)
	}

	if rb, rbbl, err = buildRequestBuffer(policy.Spec.RequestBuffer); err != nil {
		err = perr.WithMessage(err, "RequestBuffer")
		errs = errors.Join(errs, err)
	}

	if err = validateTelemetry(policy.Spec.Telemetry); err != nil {
		err = perr.WithMessage(err, "Telemetry")
		errs = errors.Join(errs, err)
	}

	if cp, err = buildCompression(policy.Spec.Compression, policy.Spec.Compressor); err != nil {
		err = perr.WithMessage(err, "Compression")
		errs = errors.Join(errs, err)
	}
	httpUpgrade = buildHTTPProtocolUpgradeConfig(policy.Spec.HTTPUpgrade)
	if rb != nil && len(httpUpgrade) > 0 {
		err = errors.New("requestBuffer with mode BufferAndLimit cannot be used together with httpUpgrade")
		err = perr.WithMessage(err, "RequestBuffer")
		errs = errors.Join(errs, err)
	}

	return &ir.TrafficFeatures{
		ClusterTrafficFeatures: *cf,
		RateLimit:              rl,
		BandwidthLimit:         bl,
		FaultInjection:         fi,
		Retry:                  rt,
		ResponseOverride:       ro,
		Compression:            cp,
		HTTPUpgrade:            httpUpgrade,
		Telemetry:              buildBackendTelemetry(policy.Spec.Telemetry),
		RequestBuffer:          rb,
		RequestBodyBufferLimit: rbbl,
	}, errs
}

func buildBackendTelemetry(telemetry *egv1a1.BackendTelemetry) *ir.BackendTelemetry {
	if telemetry == nil {
		return nil
	}
	return &ir.BackendTelemetry{
		Tracing: buildBackendTracing(telemetry.Tracing),
		Metrics: buildBackendMetrics(telemetry.Metrics),
	}
}

func buildBackendTracing(tracing *egv1a1.Tracing) *ir.BackendTracing {
	if tracing == nil {
		return nil
	}
	return &ir.BackendTracing{
		SamplingFraction:        tracing.SamplingFraction,
		ClientSamplingFraction:  tracing.ClientSamplingFraction,
		OverallSamplingFraction: tracing.OverallSamplingFraction,
		CustomTags:              ir.CustomTagMapToSlice(tracing.CustomTags),
		Tags:                    ir.MapToSlice(tracing.Tags),
		SpanName:                tracing.SpanName,
	}
}

func buildBackendMetrics(metrics *egv1a1.BackendMetrics) *ir.BackendMetrics {
	if metrics == nil {
		return nil
	}
	return &ir.BackendMetrics{
		RouteStatName: metrics.RouteStatName,
	}
}

func (t *Translator) translateBackendTrafficPolicyForGateway(
	policy *egv1a1.BackendTrafficPolicy,
	gtwCtx *GatewayContext,
	target policyTargetReferenceWithSectionName,
	xdsIR resource.XdsIRMap,
) (http3Warnings, error) {
	return t.translateBackendTrafficPolicyForListeners(
		policy,
		gtwCtx,
		gatewayPolicyTargetListeners(gtwCtx, target),
		target.SectionName == nil,
		xdsIR,
	)
}

func (t *Translator) translateBackendTrafficPolicyForListenerSet(
	policy *egv1a1.BackendTrafficPolicy,
	gtwCtx *GatewayContext,
	listenerSet *gwapiv1.ListenerSet,
	target policyTargetReferenceWithSectionName,
	xdsIR resource.XdsIRMap,
) (http3Warnings, error) {
	return t.translateBackendTrafficPolicyForListeners(
		policy,
		gtwCtx,
		listenerSetPolicyTargetListeners(gtwCtx, listenerSet, target),
		false,
		xdsIR,
	)
}

func (t *Translator) translateBackendTrafficPolicyForListeners(
	policy *egv1a1.BackendTrafficPolicy,
	gtwCtx *GatewayContext,
	targetListeners []*ListenerContext,
	applyToBackendClusters bool,
	xdsIR resource.XdsIRMap,
) (http3Warnings, error) {
	tf, buildErr := t.buildTrafficFeatures(policy, nil)
	if tf == nil {
		// should not happen
		return nil, buildErr
	}

	routeStatName := ""
	if tf.Telemetry != nil && tf.Telemetry.Metrics != nil {
		routeStatName = ptr.Deref(tf.Telemetry.Metrics.RouteStatName, "")
	}

	h3Warnings := http3Warnings{}

	irKey := t.getIRKey(gtwCtx.Gateway)
	// Should exist since we've validated this
	x := xdsIR[irKey]

	listenerNames := sets.New[string]()
	for _, listener := range targetListeners {
		listenerNames.Insert(irListenerName(listener))
	}

	for _, tcp := range x.TCP {
		if !listenerNames.Has(tcp.Name) {
			continue
		}

		for _, r := range tcp.Routes {
			// only set attributes which weren't already set by a more
			// specific policy
			setIfNil(&r.LoadBalancer, tf.LoadBalancer)
			setIfNil(&r.ProxyProtocol, tf.ProxyProtocol)
			setIfNil(&r.HealthCheck, nonUDPHealthCheck(tf.HealthCheck))
			setIfNil(&r.CircuitBreaker, tf.CircuitBreaker)
			setIfNil(&r.TCPKeepalive, tf.TCPKeepalive)
			setIfNil(&r.Timeout, tf.Timeout)
			setIfNil(&r.BackendConnection, tf.BackendConnection)
			setIfNil(&r.DNS, tf.DNS)
			setIfNil(&r.StatName, buildRouteStatName(routeStatName, r.Metadata))
			appendTrafficPolicyMetadata(r.Metadata, policy)
		}
	}

	for _, udp := range x.UDP {
		if !listenerNames.Has(udp.Name) {
			continue
		}

		if udp.Route == nil {
			continue
		}

		route := udp.Route

		// only set attributes which weren't already set by a more
		// specific policy
		setIfNil(&route.LoadBalancer, tf.LoadBalancer)
		setIfNil(&route.HealthCheck, udpHealthCheck(tf.HealthCheck))
		setIfNil(&route.DNS, tf.DNS)
		setIfNil(&route.CircuitBreaker, tf.CircuitBreaker.UDPOnly())
	}

	routesWithDirectResponse := sets.New[string]()
	for _, http := range x.HTTP {
		if !listenerNames.Has(http.Name) {
			continue
		}

		// A Policy targeting the most specific scope(xRoute) wins over a policy
		// targeting a lesser specific scope(Gateway/ListenerSet).
		for _, r := range http.Routes {
			// If any of the features are already set, it means that a more specific
			// policy (targeting xRoute rule, xRoute, listener) has already set it, so we skip it.
			if r.Traffic != nil || r.UseClientProtocol != nil {
				continue
			}

			setIfNil(&r.StatName, buildRouteStatName(routeStatName, r.Metadata))
			if buildErr != nil {
				// Return a 500 direct response
				r.DirectResponse = &ir.CustomResponse{
					StatusCode: new(uint32(500)),
				}
				routesWithDirectResponse.Insert(r.Name)
				continue
			}

			r.Traffic = tf.DeepCopy()
			r.Traffic.HealthCheck = nonUDPHealthCheck(r.Traffic.HealthCheck)
			if localTo, err := buildBackendSettingsTimeout(&policy.Spec.BackendSettings); err == nil {
				r.Traffic.Timeout = localTo
			}

			if policy.Spec.UseClientProtocol != nil {
				r.UseClientProtocol = policy.Spec.UseClientProtocol
			}
			applyRouteHTTP3(r, h3Warnings)

			appendTrafficPolicyMetadata(r.Metadata, policy)
		}
	}
	if len(routesWithDirectResponse) > 0 {
		t.Logger.Info("setting 500 direct response in routes due to errors in BackendTrafficPolicy",
			"policy", utils.NamespacedName(policy),
			"routes", sets.List(routesWithDirectResponse),
			"error", buildErr,
		)
	}

	// Gateway-level Traffic is the only level safe to apply to a merged cluster: a route/rule-level
	// BackendTrafficPolicy that would conflict is already excluded from merging via
	// hasClusterSettingsBelowGateway, so it never reaches x.BackendClusters here. What each cluster
	// takes from it still depends on the protocol it serves.
	// Gate on the cluster-scoped subset's own error, not buildErr - a route-scoped field failure shouldn't block it.
	if applyToBackendClusters {
		if _, clusterErrs := t.buildClusterTrafficFeatures(policy); clusterErrs == nil {
			for _, bc := range x.BackendClusters {
				warnings := applyGatewayPolicyToMergedCluster(bc, &tf.ClusterTrafficFeatures, policy.Spec.UseClientProtocol)
				h3Warnings.addMergedCluster(bc, warnings)
			}
		}
	}

	return h3Warnings, buildErr
}

// http3ALPNIgnoredReason is reported when HTTP/3 stays on but the cluster drops the
// configured backendTLS alpnProtocols, see ir.HTTP3IgnoresALPN.
const http3ALPNIgnoredReason = "backendTLS alpnProtocols cannot be offered over QUIC, so the cluster " +
	"offers none and its TCP connections negotiate h2 or http/1.1"

// http3Warnings gathers everything one policy has to warn about for HTTP/3, so that the
// policy gets a single Warning condition.
type http3Warnings map[http3Warning]sets.Set[string]

// http3Warning is one thing to warn about. It applies to HTTPRoutes, or to merged backend
// clusters when backends is set.
type http3Warning struct {
	// disabled is set when HTTP/3 is left off for the reason, for example a plaintext
	// backend. Otherwise HTTP/3 stays on and the reason names a setting the cluster
	// cannot apply over QUIC, for example a backendTLS alpnProtocols list.
	disabled bool
	backends bool
	reason   string
}

func (w http3Warnings) add(key http3Warning, name string) {
	if w[key] == nil {
		w[key] = sets.New[string]()
	}
	w[key].Insert(name)
}

// addRoute lists the HTTPRoute an IR route was built from, so that a route with many rules
// and matches is listed once. An IR route without that metadata is skipped, as the route
// overlap check does.
func (w http3Warnings) addRoute(key http3Warning, r *ir.HTTPRoute) {
	if r.Metadata == nil {
		return
	}
	w.add(key, types.NamespacedName{Namespace: r.Metadata.Namespace, Name: r.Metadata.Name}.String())
}

// addMergedCluster records why bc lost HTTP/3, or the ALPN list HTTP/3 ignores on it.
func (w http3Warnings) addMergedCluster(bc *ir.BackendCluster, dropped []string) {
	for _, reason := range dropped {
		w.add(http3Warning{disabled: true, backends: true, reason: reason}, bc.Name)
	}
	if len(dropped) == 0 && bc.Traffic != nil && bc.Traffic.HTTP3 != nil &&
		ir.HTTP3IgnoresALPN([]*ir.DestinationSetting{bc.Setting}) {
		w.add(http3Warning{backends: true, reason: http3ALPNIgnoredReason}, bc.Name)
	}
}

// message renders the warnings as one condition message, disabled first and routes before
// backends, or "" when there are none.
func (w http3Warnings) message() string {
	keys := make([]http3Warning, 0, len(w))
	for key := range w {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b http3Warning) int {
		if a.disabled != b.disabled {
			if a.disabled {
				return -1
			}
			return 1
		}
		if a.backends != b.backends {
			if a.backends {
				return 1
			}
			return -1
		}
		return strings.Compare(a.reason, b.reason)
	})
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		verb, noun := "ignores a setting", "routes"
		if key.disabled {
			verb = "is disabled"
		}
		if key.backends {
			noun = "backends"
		}
		parts = append(parts, fmt.Sprintf("HTTP/3 %s because %s, for these %s: %s",
			verb, key.reason, noun, formatNameList(sets.List(w[key]))))
	}
	return strings.Join(parts, "; ")
}

// applyRouteHTTP3 drops HTTP/3 from the route when its route-scoped cluster cannot use it and
// records why, or records the ALPN list the cluster ignores when HTTP/3 stays on.
func applyRouteHTTP3(r *ir.HTTPRoute, warnings http3Warnings) {
	if r.Traffic == nil || r.Traffic.HTTP3 == nil || r.Destination == nil {
		return
	}
	reasons := ir.HTTP3Incompatibilities(r.Destination.Settings, ptr.Deref(r.UseClientProtocol, false), r.Traffic.ProxyProtocol != nil)
	if len(reasons) > 0 {
		r.Traffic.HTTP3 = nil
		for _, reason := range reasons {
			warnings.addRoute(http3Warning{disabled: true, reason: reason}, r)
		}
		return
	}
	if ir.HTTP3IgnoresALPN(r.Destination.Settings) {
		warnings.addRoute(http3Warning{reason: http3ALPNIgnoredReason}, r)
	}
}

// applyGatewayPolicyToMergedCluster stores on bc the subset of a whole-Gateway
// BackendTrafficPolicy's cluster-scoped settings that a merged cluster serving bc's protocol can
// actually honor. It returns the reasons HTTP/3 had to be dropped from bc, if any, for the
// caller to report as a Warning; a merged cluster is shared, so this is judged per cluster
// rather than per route.
//
// Without MergeBackends a TCP/UDP backend's cluster is built from ir.TCPRoute / ir.UDPRoute, which
// carry a deliberately narrower feature set than an HTTP route's - ir.UDPRoute, for instance, only
// has LoadBalancer, the UDP subset of HealthCheck, DNS and the UDP subset of CircuitBreaker.
// Deduplicating clusters must not change that, so the subsets below mirror exactly what the TCP
// and UDP loops in translateBackendTrafficPolicyForListeners set on their routes; keep them in
// sync with those loops.
func applyGatewayPolicyToMergedCluster(bc *ir.BackendCluster, cf *ir.ClusterTrafficFeatures, useClientProtocol *bool) (http3Warnings []string) {
	if bc == nil || cf == nil {
		return nil
	}

	// UseClientProtocol only ever reaches a cluster through ir.HTTPRoute, so a tcp_proxy or
	// udp_proxy cluster must not pick it up either. Only the HTTP branch below restores it.
	bc.UseClientProtocol = nil

	switch bc.Protocol() {
	case ir.UDP:
		bc.Traffic = &ir.ClusterTrafficFeatures{
			LoadBalancer:   cf.LoadBalancer.DeepCopy(),
			HealthCheck:    udpHealthCheck(cf.HealthCheck),
			DNS:            cf.DNS.DeepCopy(),
			CircuitBreaker: cf.CircuitBreaker.UDPOnly(),
		}
	case ir.TCP:
		bc.Traffic = &ir.ClusterTrafficFeatures{
			LoadBalancer:   cf.LoadBalancer.DeepCopy(),
			ProxyProtocol:  cf.ProxyProtocol.DeepCopy(),
			HealthCheck:    nonUDPHealthCheck(cf.HealthCheck),
			CircuitBreaker: cf.CircuitBreaker.DeepCopy(),
			TCPKeepalive:   cf.TCPKeepalive.DeepCopy(),
			// Drop the route-scoped timeout members, exactly as TCPRouteTranslator does when it
			// builds the same cluster from an ir.TCPRoute.
			Timeout:           cf.Timeout.ClusterOnly().AsTimeout(),
			BackendConnection: cf.BackendConnection.DeepCopy(),
			DNS:               cf.DNS.DeepCopy(),
		}
	default:
		bc.Traffic = cf.DeepCopy()
		bc.Traffic.HealthCheck = nonUDPHealthCheck(bc.Traffic.HealthCheck)
		// Drop the route-scoped timeout members: they are never read from a cluster, and a
		// merged cluster must not advertise settings it cannot honor.
		bc.Traffic.Timeout = cf.Timeout.ClusterOnly().AsTimeout()
		bc.UseClientProtocol = useClientProtocol
		// Drop HTTP/3 from the cluster if any of its backends cannot use it, and report why so the
		// caller can add a Warning condition to the Gateway.
		if bc.Traffic.HTTP3 != nil {
			reasons := ir.HTTP3Incompatibilities([]*ir.DestinationSetting{bc.Setting},
				ptr.Deref(useClientProtocol, false), bc.Traffic.ProxyProtocol != nil)
			if len(reasons) > 0 {
				bc.Traffic.HTTP3 = nil
				return reasons
			}
		}
	}
	return nil
}

// translateBackendHTTP1Settings converts BTP BackendHTTP1Settings to the IR representation.
func translateBackendHTTP1Settings(s *egv1a1.BackendHTTP1Settings) *ir.HTTP1Settings {
	if s == nil {
		return nil
	}
	return &ir.HTTP1Settings{
		EnableTrailers:     ptr.Deref(s.EnableTrailers, false),
		PreserveHeaderCase: ptr.Deref(s.PreserveHeaderCase, false),
	}
}

// appendTrafficPolicyMetadata records the policy on the route once. A policy with mergeType is
// applied once per listener of each parentRef, so a route whose parentRefs reach the same
// listener twice is applied twice.
func appendTrafficPolicyMetadata(md *ir.ResourceMetadata, policy *egv1a1.BackendTrafficPolicy) {
	if md == nil || policy == nil {
		return
	}
	for _, p := range md.Policies {
		if p != nil && p.Kind == egv1a1.KindBackendTrafficPolicy &&
			p.Name == policy.Name && p.Namespace == policy.Namespace {
			return
		}
	}
	md.Policies = append(md.Policies, &ir.PolicyMetadata{
		Kind:      egv1a1.KindBackendTrafficPolicy,
		Name:      policy.Name,
		Namespace: policy.Namespace,
	})
}

func (t *Translator) buildRateLimit(policy *egv1a1.BackendTrafficPolicy) (*ir.RateLimit, error) {
	// For backward compatibility, process the deprecated Type field if specified.
	if policy.Spec.RateLimit.Type != nil {
		switch *policy.Spec.RateLimit.Type {
		case egv1a1.GlobalRateLimitType:
			return t.buildGlobalRateLimit(policy)
		case egv1a1.LocalRateLimitType:
			return t.buildLocalRateLimit(policy)
		}
		return nil, fmt.Errorf("invalid rateLimit type: %s", *policy.Spec.RateLimit.Type)
	}

	return t.buildBothRateLimit(policy)
}

func (t *Translator) buildLocalRateLimit(policy *egv1a1.BackendTrafficPolicy) (*ir.RateLimit, error) {
	if policy.Spec.RateLimit.Local == nil {
		return nil, fmt.Errorf("local configuration empty for rateLimit")
	}

	local := policy.Spec.RateLimit.Local

	// Envoy local rateLimit requires a default limit to be set for a route.
	// EG uses the first rule without clientSelectors as the default route-level
	// limit. If no such rule is found, EG uses a default limit of uint32 max.
	var defaultLimit *ir.RateLimitValue
	var defaultXRateLimitOption *egv1a1.XRateLimitHeadersOption
	for _, rule := range local.Rules {
		if len(rule.ClientSelectors) == 0 {
			if defaultLimit != nil {
				return nil, fmt.Errorf("local rateLimit can not have more than one rule without clientSelectors")
			}
			defaultLimit = &ir.RateLimitValue{
				Requests: rule.Limit.Requests,
				Unit:     ir.RateLimitUnit(rule.Limit.Unit),
			}
			// Capture the xRateLimit setting for the default bucket
			defaultXRateLimitOption = rule.XRateLimitHeaders
		}
	}
	// If no rule without clientSelectors is found, use uint32 max as the default
	// limit, which effectively make the default limit unlimited.
	if defaultLimit == nil {
		defaultLimit = &ir.RateLimitValue{
			Requests: math.MaxUint32,
			Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitSecond),
		}
	}

	// Validate that the rule limit unit is a multiple of the default limit unit.
	// This is required by Envoy local rateLimit implementation.
	// see https://github.com/envoyproxy/envoy/blob/6d9a6e995f472526de2b75233abca69aa00021ed/source/extensions/filters/common/local_ratelimit/local_ratelimit_impl.cc#L49
	defaultLimitUnit := ratelimit.UnitToSeconds(egv1a1.RateLimitUnit(defaultLimit.Unit))
	for _, rule := range local.Rules {
		ruleLimitUint := ratelimit.UnitToSeconds(rule.Limit.Unit)
		if defaultLimitUnit == 0 || ruleLimitUint%defaultLimitUnit != 0 {
			return nil, fmt.Errorf("local rateLimit rule limit unit must be a multiple of the default limit unit")
		}
	}

	var err error
	var irRule *ir.RateLimitRule
	irRules := make([]*ir.RateLimitRule, 0)
	for i, rule := range local.Rules {
		// We don't process the rule without clientSelectors here because it's
		// previously used as the default route-level limit.
		if len(rule.ClientSelectors) == 0 {
			continue
		}

		irRule, err = buildRateLimitRule(&rule)
		if err != nil {
			return nil, err
		}
		// Set the Name field as <policy-ns>/<policy-name>/rule/<rule-index>
		irRule.Name = irRuleName(policy.Namespace, policy.Name, i)
		irRules = append(irRules, irRule)
	}

	rateLimit := &ir.RateLimit{
		Local: &ir.LocalRateLimit{
			Default:                 *defaultLimit,
			Rules:                   irRules,
			DefaultXRateLimitOption: defaultXRateLimitOption,
		},
	}

	return rateLimit, nil
}

func (t *Translator) buildGlobalRateLimit(policy *egv1a1.BackendTrafficPolicy) (*ir.RateLimit, error) {
	if policy.Spec.RateLimit.Global == nil {
		return nil, fmt.Errorf("global configuration empty for rateLimit")
	}
	if !t.GlobalRateLimitEnabled {
		return nil, fmt.Errorf("enable Ratelimit in the EnvoyGateway config to configure global rateLimit")
	}

	global := policy.Spec.RateLimit.Global
	rateLimit := &ir.RateLimit{
		Global: &ir.GlobalRateLimit{
			Rules: make([]*ir.RateLimitRule, len(global.Rules)),
		},
	}

	irRules := rateLimit.Global.Rules
	var err error
	for i, rule := range global.Rules {
		irRules[i], err = buildRateLimitRule(&rule)
		if err != nil {
			return nil, err
		}
		// Set the Name field as <policy-ns>/<policy-name>/rule/<rule-index>
		irRules[i].Name = irRuleName(policy.Namespace, policy.Name, i)
	}

	return rateLimit, nil
}

func (t *Translator) buildBothRateLimit(policy *egv1a1.BackendTrafficPolicy) (*ir.RateLimit, error) {
	var (
		localRateLimit  *ir.RateLimit
		globalRateLimit *ir.RateLimit
		err             error
	)

	if policy.Spec.RateLimit.Local != nil {
		localRateLimit, err = t.buildLocalRateLimit(policy)
		if err != nil {
			return nil, err
		}
	}
	if policy.Spec.RateLimit.Global != nil {
		globalRateLimit, err = t.buildGlobalRateLimit(policy)
		if err != nil {
			return nil, err
		}
	}
	rl := &ir.RateLimit{}
	if localRateLimit != nil && localRateLimit.Local != nil {
		rl.Local = localRateLimit.Local
	}
	if globalRateLimit != nil && globalRateLimit.Global != nil {
		rl.Global = globalRateLimit.Global
	}
	return rl, nil
}

func buildRateLimitRule(rule *egv1a1.RateLimitRule) (*ir.RateLimitRule, error) {
	irRule := &ir.RateLimitRule{
		Limit: ir.RateLimitValue{
			Requests: rule.Limit.Requests,
			Unit:     ir.RateLimitUnit(rule.Limit.Unit),
		},
		HeaderMatches:    make([]*ir.StringMatch, 0),
		MethodMatches:    make([]*ir.StringMatch, 0),
		Shared:           rule.Shared,
		ShadowMode:       rule.ShadowMode,
		XRateLimitOption: rule.XRateLimitHeaders,
	}

	if md := rule.Limit.FromMetadata; md != nil {
		irRule.Limit.FromMetadata = &ir.RateLimitValueMetadata{
			Namespace: md.Namespace,
			Key:       md.Key,
		}
	}

	for _, match := range rule.ClientSelectors {
		if len(match.Headers) == 0 && len(match.Methods) == 0 &&
			match.Path == nil && match.SourceCIDR == nil && len(match.QueryParams) == 0 {
			return nil, fmt.Errorf(
				"unable to translate rateLimit. At least one of the" +
					" header or method or path or sourceCIDR or queryParameters must be specified")
		}
		for _, header := range match.Headers {
			switch {
			case header.Type == nil && header.Value != nil:
				fallthrough
			case *header.Type == egv1a1.HeaderMatchExact && header.Value != nil:
				m := &ir.StringMatch{
					Name:   header.Name,
					Exact:  header.Value,
					Invert: header.Invert,
				}
				irRule.HeaderMatches = append(irRule.HeaderMatches, m)
			case *header.Type == egv1a1.HeaderMatchRegularExpression && header.Value != nil:
				if err := regex.Validate(*header.Value); err != nil {
					return nil, err
				}
				m := &ir.StringMatch{
					Name:      header.Name,
					SafeRegex: header.Value,
					Invert:    header.Invert,
				}
				irRule.HeaderMatches = append(irRule.HeaderMatches, m)
			case *header.Type == egv1a1.HeaderMatchDistinct && header.Value == nil:
				if header.Invert != nil && *header.Invert {
					return nil, fmt.Errorf("unable to translate rateLimit." +
						"Invert is not applicable for distinct header match type")
				}
				m := &ir.StringMatch{
					Name:     header.Name,
					Distinct: true,
				}
				irRule.HeaderMatches = append(irRule.HeaderMatches, m)
			default:
				return nil, fmt.Errorf(
					"unable to translate rateLimit. Either the header." +
						"Type is not valid or the header is missing a value")
			}
		}

		for _, method := range match.Methods {
			irRule.MethodMatches = append(irRule.MethodMatches, &ir.StringMatch{
				Exact:  new(string(method.Value)),
				Invert: method.Invert,
			})
		}

		if match.Path != nil {
			switch ptr.Deref(match.Path.Type, gwapiv1.PathMatchPathPrefix) {
			case gwapiv1.PathMatchPathPrefix:
				if match.Path.Value == "/" {
					irRule.PathMatch = &ir.StringMatch{
						Prefix: new(match.Path.Value),
						Invert: match.Path.Invert,
					}
				} else {
					// envoy ratelimit HeaderMatcher doesn't support PathSeparatedPrefix like route matching,
					// so we use regex to achieve the same path-separated prefix behavior.
					irRule.PathMatch = &ir.StringMatch{
						SafeRegex: new(regex.PathSeparatedPrefixRegex(match.Path.Value)),
						Invert:    match.Path.Invert,
					}
				}
			case gwapiv1.PathMatchExact:
				// The rate limit HeaderMatcher runs on :path, which includes the query string,
				// so a plain exact match would miss "/path?x=y". Use a regex that ignores it,
				// like the route-level Exact match does.
				irRule.PathMatch = &ir.StringMatch{
					SafeRegex: new(regex.PathExactRegex(match.Path.Value)),
					Invert:    match.Path.Invert,
				}
			case gwapiv1.PathMatchRegularExpression:
				if err := regex.Validate(match.Path.Value); err != nil {
					return nil, err
				}
				irRule.PathMatch = &ir.StringMatch{
					SafeRegex: new(match.Path.Value),
					Invert:    match.Path.Invert,
				}
			default:
				return nil, fmt.Errorf("unable to translate rateLimit: invalid path type.")
			}
		}

		if match.SourceCIDR != nil {
			distinct := false
			if match.SourceCIDR.Type != nil && *match.SourceCIDR.Type == egv1a1.SourceMatchDistinct {
				distinct = true
			}
			invert := false
			if match.SourceCIDR.Invert != nil {
				invert = *match.SourceCIDR.Invert
			}

			cidrMatch, err := parseCIDR(match.SourceCIDR.Value)
			if err != nil {
				return nil, fmt.Errorf("unable to translate rateLimit: %w", err)
			}
			cidrMatch.Distinct = distinct
			cidrMatch.Invert = invert
			irRule.CIDRMatch = cidrMatch
		}

		for _, queryParam := range match.QueryParams {
			// Validate QueryParamMatch
			if queryParam.Name == "" {
				return nil, fmt.Errorf("name is required when QueryParamMatch is specified")
			}

			var stringMatch ir.StringMatch

			// Default to Exact match if Type is not specified
			matchType := egv1a1.QueryParamMatchExact
			if queryParam.Type != nil {
				matchType = *queryParam.Type
			}

			switch matchType {
			case egv1a1.QueryParamMatchExact:
				if queryParam.Value == nil || *queryParam.Value == "" {
					return nil, fmt.Errorf("value is required for Exact query parameter match")
				}
				stringMatch = ir.StringMatch{
					Name:   queryParam.Name,
					Exact:  queryParam.Value,
					Invert: queryParam.Invert,
				}
			case egv1a1.QueryParamMatchRegularExpression:
				if queryParam.Value == nil || *queryParam.Value == "" {
					return nil, fmt.Errorf("value is required for RegularExpression query parameter match")
				}
				if err := regex.Validate(*queryParam.Value); err != nil {
					return nil, err
				}
				stringMatch = ir.StringMatch{
					Name:      queryParam.Name,
					SafeRegex: queryParam.Value,
					Invert:    queryParam.Invert,
				}
			case egv1a1.QueryParamMatchDistinct:
				if queryParam.Invert != nil && *queryParam.Invert {
					return nil, fmt.Errorf("unable to translate rateLimit." +
						"Invert is not applicable for distinct query parameter match type")
				}
				if queryParam.Value != nil {
					return nil, fmt.Errorf("unable to translate rateLimit." +
						"Value is not applicable for distinct query parameter match type")
				}
				stringMatch = ir.StringMatch{
					Name:     queryParam.Name,
					Distinct: true,
				}
			default:
				return nil, fmt.Errorf("invalid query parameter match type: %s", matchType)
			}

			m := &ir.QueryParamMatch{
				StringMatch: stringMatch,
			}
			irRule.QueryParamMatches = append(irRule.QueryParamMatches, m)
		}
	}

	if cost := rule.Cost; cost != nil {
		if cost.Request != nil {
			irRule.RequestCost = translateRateLimitCost(cost.Request)
		}
		if ptr.Deref(cost.RefundOnResponse, false) && cost.Request != nil {
			irRule.ResponseCost = translateRateLimitCost(cost.Request)
			irRule.ResponseCost.Negative = true
		} else if cost.Response != nil {
			irRule.ResponseCost = translateRateLimitCost(cost.Response)
		}
	}

	if len(rule.Overrides) > 0 {
		if err := validateRateLimitOverrides(rule); err != nil {
			return nil, fmt.Errorf("unable to translate rateLimit: %w", err)
		}
		irRule.Overrides = make([]ir.RateLimitOverride, len(rule.Overrides))
		for i, override := range rule.Overrides {
			irRule.Overrides[i] = ir.RateLimitOverride{
				Value: override.Value,
				Limit: ir.RateLimitValue{
					Requests: override.Limit.Requests,
					Unit:     ir.RateLimitUnit(override.Limit.Unit),
				},
			}
		}
	}
	return irRule, nil
}

// validateRateLimitOverrides enforces one Distinct identity, no extra AND'd
// identities, no fromMetadata, and unique non-wildcard values. Method and path
// matches are allowed; their descriptor suffix is cloned under each override.
func validateRateLimitOverrides(rule *egv1a1.RateLimitRule) error {
	if rule.Limit.FromMetadata != nil {
		return fmt.Errorf("overrides and limit.fromMetadata are mutually exclusive")
	}
	if err := validateDistinctOnlyIdentity(rule); err != nil {
		return err
	}

	seen := sets.New[string]()
	for i, override := range rule.Overrides {
		if override.Value == "" {
			return fmt.Errorf("overrides[%d].value must be non-empty", i)
		}
		if override.Value == "*" {
			return fmt.Errorf("overrides[%d].value must not be '*'", i)
		}
		if seen.Has(override.Value) {
			return fmt.Errorf("override values must be unique: %q is duplicated", override.Value)
		}
		seen.Insert(override.Value)
		if override.Limit.FromMetadata != nil {
			return fmt.Errorf("overrides[%d].limit.fromMetadata is not supported", i)
		}
		if rule.ClientSelectors[0].SourceCIDR != nil && net.ParseIP(override.Value) == nil {
			return fmt.Errorf("overrides[%d].value %q must be an IP address when the Distinct identity is sourceCIDR", i, override.Value)
		}
	}
	return nil
}

// validateDistinctOnlyIdentity requires exactly one clientSelector with a single
// Distinct header, Distinct query parameter, or Distinct CIDR. Method and path
// matches may be combined; extra headers, query params, or a second identity may not.
func validateDistinctOnlyIdentity(rule *egv1a1.RateLimitRule) error {
	if len(rule.ClientSelectors) != 1 {
		return fmt.Errorf("overrides requires exactly one clientSelector with a single Distinct identity")
	}

	sel := rule.ClientSelectors[0]

	identities := 0
	if len(sel.Headers) > 0 {
		if len(sel.Headers) != 1 {
			return fmt.Errorf("overrides requires exactly one Distinct header match")
		}
		header := sel.Headers[0]
		if header.Type == nil || *header.Type != egv1a1.HeaderMatchDistinct {
			return fmt.Errorf("overrides requires a Distinct header, query parameter, or CIDR identity")
		}
		identities++
	}
	if len(sel.QueryParams) > 0 {
		if len(sel.QueryParams) != 1 {
			return fmt.Errorf("overrides requires exactly one Distinct query parameter match")
		}
		query := sel.QueryParams[0]
		if query.Type == nil || *query.Type != egv1a1.QueryParamMatchDistinct {
			return fmt.Errorf("overrides requires a Distinct header, query parameter, or CIDR identity")
		}
		identities++
	}
	if sel.SourceCIDR != nil {
		if sel.SourceCIDR.Type == nil || *sel.SourceCIDR.Type != egv1a1.SourceMatchDistinct {
			return fmt.Errorf("overrides requires a Distinct header, query parameter, or CIDR identity")
		}
		identities++
	}
	if identities != 1 {
		return fmt.Errorf("overrides requires exactly one Distinct identity (header, query parameter, or CIDR)")
	}
	return nil
}

func translateRateLimitCost(cost *egv1a1.RateLimitCostSpecifier) *ir.RateLimitCost {
	ret := &ir.RateLimitCost{}
	if cost.Number != nil {
		ret.Number = cost.Number
	}
	if cost.Metadata != nil {
		ret.Format = new(fmt.Sprintf("%%DYNAMIC_METADATA(%s:%s)%%",
			cost.Metadata.Namespace, cost.Metadata.Key))
	}
	return ret
}

func int64ToUint32(in int64) (uint32, bool) {
	if in >= 0 && in <= math.MaxUint32 {
		return uint32(in), true
	}
	return 0, false
}

func buildBandwidthLimit(bandwidth *egv1a1.BandwidthLimitSpec) (*ir.BandwidthLimit, error) {
	if bandwidth == nil {
		return nil, nil
	}

	bl := &ir.BandwidthLimit{}

	if bandwidth.Request != nil {
		bytes, ok := bandwidth.Request.Limit.Value.AsInt64()
		if !ok {
			return nil, fmt.Errorf("request limit value must be convertible to an int64")
		}
		if bytes < 0 {
			return nil, fmt.Errorf("request limit value must be positive")
		}
		kibps, err := bandwidthToKibps(uint64(bytes), bandwidth.Request.Limit.Unit)
		if err != nil {
			return nil, fmt.Errorf("request: %w", err)
		}
		bl.Request = &ir.BandwidthLimitConfig{
			LimitKibps: kibps,
		}
	}
	if bandwidth.Response != nil {
		bytes, ok := bandwidth.Response.Limit.Value.AsInt64()
		if !ok {
			return nil, fmt.Errorf("response limit value must be convertible to an int64")
		}
		if bytes < 0 {
			return nil, fmt.Errorf("response limit value must be positive")
		}
		kibps, err := bandwidthToKibps(uint64(bytes), bandwidth.Response.Limit.Unit)
		if err != nil {
			return nil, fmt.Errorf("response: %w", err)
		}
		bl.Response = &ir.BandwidthLimitConfig{
			LimitKibps: kibps,
		}

		if bandwidth.Response.ResponseTrailers != nil {
			bl.Response.ResponseTrailers = &ir.BandwidthLimitResponseTrailers{
				Prefix: bandwidth.Response.ResponseTrailers.Prefix,
			}
		}
	}
	return bl, nil
}

// bandwidthToKibps converts bytes-per-unit to kibibytes-per-second (KiB/s).
// Returns an error if the result is below Envoy's minimum of 1 KiB/s.
func bandwidthToKibps(limit uint64, unit egv1a1.BandwidthLimitUnit) (uint64, error) {
	var secondsPerUnit uint64
	switch unit {
	case egv1a1.BandwidthLimitUnitMinute:
		secondsPerUnit = 60
	case egv1a1.BandwidthLimitUnitHour:
		secondsPerUnit = 3600
	default: // Second
		secondsPerUnit = 1
	}
	kibps := limit / (secondsPerUnit * 1024)
	if kibps == 0 {
		return 0, fmt.Errorf("bandwidth limit of %d bytes per %s is below the minimum of 1 KiB/s", limit, unit)
	}
	return kibps, nil
}

func (t *Translator) buildFaultInjection(policy *egv1a1.BackendTrafficPolicy) *ir.FaultInjection {
	var (
		fi  *ir.FaultInjection
		d   time.Duration
		err error
	)
	if policy.Spec.FaultInjection != nil {
		fi = &ir.FaultInjection{}

		if policy.Spec.FaultInjection.Delay != nil {
			if policy.Spec.FaultInjection.Delay.FixedDelay != nil {
				d, err = time.ParseDuration(string(*policy.Spec.FaultInjection.Delay.FixedDelay))
				if err != nil {
					return nil
				}
			}
			fi.Delay = &ir.FaultInjectionDelay{
				Percentage: policy.Spec.FaultInjection.Delay.Percentage,
				FixedDelay: ir.MetaV1DurationPtr(d),
			}
		}
		if policy.Spec.FaultInjection.Abort != nil {
			fi.Abort = &ir.FaultInjectionAbort{
				Percentage: policy.Spec.FaultInjection.Abort.Percentage,
			}

			if policy.Spec.FaultInjection.Abort.GrpcStatus != nil {
				fi.Abort.GrpcStatus = new(uint32(*policy.Spec.FaultInjection.Abort.GrpcStatus))
			}
			if policy.Spec.FaultInjection.Abort.HTTPStatus != nil {
				fi.Abort.HTTPStatus = policy.Spec.FaultInjection.Abort.HTTPStatus
			}
		}
	}
	return fi
}

func (t *Translator) buildAdmissionControl(policy *egv1a1.BackendTrafficPolicy) *ir.AdmissionControl {
	if policy.Spec.AdmissionControl == nil {
		return nil
	}

	ac := &ir.AdmissionControl{
		MinSuccessRate:      policy.Spec.AdmissionControl.MinSuccessRate,
		RejectionAggression: policy.Spec.AdmissionControl.RejectionAggression,
		MinRequestRate:      policy.Spec.AdmissionControl.MinRequestRate,
		MaxRejectionPercent: policy.Spec.AdmissionControl.MaxRejectionPercent,
	}

	if policy.Spec.AdmissionControl.SamplingWindow != nil {
		if d, err := time.ParseDuration(string(*policy.Spec.AdmissionControl.SamplingWindow)); err == nil {
			ac.SamplingWindow = &metav1.Duration{Duration: d}
		}
	}

	if policy.Spec.AdmissionControl.SuccessCriteria != nil {
		ac.SuccessCriteria = &ir.AdmissionControlSuccessCriteria{}

		if policy.Spec.AdmissionControl.SuccessCriteria.HTTP != nil {
			httpStatuses := make([]int32, len(policy.Spec.AdmissionControl.SuccessCriteria.HTTP.StatusCodes))
			for i, s := range policy.Spec.AdmissionControl.SuccessCriteria.HTTP.StatusCodes {
				httpStatuses[i] = int32(s)
			}
			ac.SuccessCriteria.HTTP = &ir.HTTPSuccessCriteria{
				StatusCodes: httpStatuses,
			}
		}

		if policy.Spec.AdmissionControl.SuccessCriteria.GRPC != nil {
			grpcStatuses := make([]string, len(policy.Spec.AdmissionControl.SuccessCriteria.GRPC.StatusCodes))
			for i, s := range policy.Spec.AdmissionControl.SuccessCriteria.GRPC.StatusCodes {
				grpcStatuses[i] = string(s)
			}
			ac.SuccessCriteria.GRPC = &ir.GRPCSuccessCriteria{
				StatusCodes: grpcStatuses,
			}
		}
	}

	return ac
}

func makeIrStatusSet(in []egv1a1.HTTPStatus) []ir.HTTPStatus {
	statusSet := sets.NewInt()
	for _, r := range in {
		statusSet.Insert(int(r))
	}
	irStatuses := make([]ir.HTTPStatus, 0, statusSet.Len())

	for _, r := range statusSet.List() {
		irStatuses = append(irStatuses, ir.HTTPStatus(r))
	}
	return irStatuses
}

func makeIrTriggerSet(in []egv1a1.TriggerEnum) []ir.TriggerEnum {
	triggerSet := sets.New[string]()
	for _, r := range in {
		triggerSet.Insert(string(r))
	}
	irTriggers := make([]ir.TriggerEnum, 0, triggerSet.Len())

	for _, r := range sets.List(triggerSet) {
		irTriggers = append(irTriggers, ir.TriggerEnum(r))
	}
	return irTriggers
}

// buildRequestBuffer translates the request buffer spec into its IR representation. Depending on the
// configured mode it returns either the full request buffering settings, which are translated into the
// Envoy Buffer filter, or a plain request body buffer limit, which is translated into the route-level
// request body buffer limit.
func buildRequestBuffer(spec *egv1a1.RequestBuffer) (*ir.RequestBuffer, *uint64, error) {
	if spec == nil {
		return nil, nil, nil
	}

	maxBytes, ok := spec.Limit.AsInt64()
	if !ok {
		return nil, nil, fmt.Errorf("limit must be convertible to an int64")
	}

	// Limit is optional in the schema, so an omitted limit reaches us as a zero Quantity. A zero limit
	// would reject every buffered request with a 413, so treat it as invalid rather than propagating it.
	if maxBytes <= 0 {
		return nil, nil, fmt.Errorf("limit value %s is out of range, must be greater than 0", spec.Limit.String())
	}

	if ptr.Deref(spec.Mode, egv1a1.RequestBufferModeBufferAndLimit) == egv1a1.RequestBufferModeLimitOnly {
		// The route-level request body buffer limit is a uint64, so it is not capped at MaxUint32 like
		// the Buffer filter is. Anything above MaxInt64 is already rejected by the AsInt64 check above.
		return nil, new(uint64(maxBytes)), nil
	}

	// The Envoy Buffer filter's max_request_bytes is a uint32.
	if maxBytes > math.MaxUint32 {
		return nil, nil, fmt.Errorf("limit value %s is out of range, must be between 1 and %d",
			spec.Limit.String(), math.MaxUint32)
	}

	return &ir.RequestBuffer{
		Limit: spec.Limit,
	}, nil, nil
}

func (t *Translator) buildResponseOverride(policy *egv1a1.BackendTrafficPolicy, owners *backendTrafficPolicyOwners) (*ir.ResponseOverride, error) {
	if len(policy.Spec.ResponseOverride) == 0 {
		return nil, nil
	}

	// Resolve body ValueRefs against the owner's namespace, falling back to the policy's own.
	responseOverrideNs := policy.Namespace
	if owners != nil && owners.responseOverride != nil {
		responseOverrideNs = owners.responseOverride.Namespace
	}

	rules := make([]ir.ResponseOverrideRule, 0, len(policy.Spec.ResponseOverride))
	for index, ro := range policy.Spec.ResponseOverride {
		match := ir.CustomResponseMatch{
			StatusCodes: make([]ir.StatusCodeMatch, 0, len(ro.Match.StatusCodes)),
		}

		for _, code := range ro.Match.StatusCodes {
			if code.Type != nil && *code.Type == egv1a1.StatusCodeValueTypeRange {
				match.StatusCodes = append(match.StatusCodes, ir.StatusCodeMatch{
					Range: &ir.StatusCodeRange{
						Start: code.Range.Start,
						End:   code.Range.End,
					},
				})
			} else {
				match.StatusCodes = append(match.StatusCodes, ir.StatusCodeMatch{
					Value: code.Value,
				})
			}
		}

		for _, h := range ro.Match.RequestHeaders {
			match.RequestHeaders = append(match.RequestHeaders, *irStringMatch(string(h.Name), h.Value))
		}

		for _, h := range ro.Match.ResponseHeaders {
			match.ResponseHeaders = append(match.ResponseHeaders, *irStringMatch(string(h.Name), h.Value))
		}

		if ro.Redirect != nil {
			redirect := &ir.Redirect{
				Scheme: ro.Redirect.Scheme,
			}
			if ro.Redirect.Path != nil {
				redirect.Path = &ir.HTTPPathModifier{
					FullReplace:        ro.Redirect.Path.ReplaceFullPath,
					PrefixMatchReplace: ro.Redirect.Path.ReplacePrefixMatch,
				}
			}
			if ro.Redirect.Hostname != nil {
				redirect.Hostname = new(string(*ro.Redirect.Hostname))
			}
			if ro.Redirect.Port != nil {
				redirect.Port = new(uint32(*ro.Redirect.Port))
			}
			if ro.Redirect.StatusCode != nil {
				redirect.StatusCode = new(int32(*ro.Redirect.StatusCode))
			}

			rules = append(rules, ir.ResponseOverrideRule{
				Name:     defaultResponseOverrideRuleName(policy, index),
				Match:    match,
				Redirect: redirect,
				Source:   sourceFromAPI(ro.Source),
			})
		} else {
			response := &ir.CustomResponse{
				ContentType: ro.Response.ContentType,
			}

			if ro.Response.StatusCode != nil {
				response.StatusCode = new(uint32(*ro.Response.StatusCode))
			}

			var err error
			response.Body, err = t.getCustomResponseBody(ro.Response.Body, responseOverrideNs)
			if err != nil {
				return nil, err
			}

			rhm := ro.Response.Header
			if rhm != nil {
				for h := range rhm.Add {
					response.AddResponseHeaders = append(response.AddResponseHeaders, ir.AddHeader{
						Name:   string(rhm.Add[h].Name),
						Append: true,
						Value:  []string{rhm.Add[h].Value},
					})
				}
				for h := range rhm.Set {
					response.AddResponseHeaders = append(response.AddResponseHeaders, ir.AddHeader{
						Name:   string(rhm.Set[h].Name),
						Append: false,
						Value:  []string{rhm.Set[h].Value},
					})
				}
			}

			rules = append(rules, ir.ResponseOverrideRule{
				Name:     defaultResponseOverrideRuleName(policy, index),
				Match:    match,
				Response: response,
				Source:   sourceFromAPI(ro.Source),
			})
		}
	}
	return &ir.ResponseOverride{
		Name:  irConfigName(policy),
		Rules: rules,
	}, nil
}

func (t *Translator) getCustomResponseBody(
	body *egv1a1.CustomResponseBody,
	policyNs string,
) ([]byte, error) {
	if body == nil {
		return nil, nil
	}

	if body.Type != nil && *body.Type == egv1a1.ResponseValueTypeValueRef {
		cm := t.GetConfigMap(policyNs, string(body.ValueRef.Name))
		if cm != nil {
			b, dataOk := cm.Data[ResponseBodyConfigMapKey]
			switch {
			case dataOk:
				data := []byte(b)
				return data, nil
			case len(cm.Data) > 0: // Fallback to the first key if response.body is not found
				for _, value := range cm.Data {
					data := []byte(value)
					return data, nil
				}
			case len(cm.BinaryData) > 0:
				for _, binData := range cm.BinaryData {
					return binData, nil
				}
			default:
				return nil, fmt.Errorf("can't find the key %s in the referenced configmap %s/%s", ResponseBodyConfigMapKey, policyNs, body.ValueRef.Name)
			}
		} else {
			return nil, fmt.Errorf("can't find the referenced configmap %s/%s", policyNs, body.ValueRef.Name)
		}
	} else if body.Inline != nil {
		inlineValue := []byte(*body.Inline)
		return inlineValue, nil
	}

	return nil, nil
}

// backendTrafficPolicyOwners records which policy (route or parent) contributed each
// merged field that references other objects, so references resolve against the owner's
// namespace. Mirrors the field-owner pattern used for SecurityPolicy.
type backendTrafficPolicyOwners struct {
	responseOverride *egv1a1.BackendTrafficPolicy
}

// buildBackendTrafficPolicyOwners picks the owner of each merged field: the route policy
// when it sets the field, otherwise the parent.
func buildBackendTrafficPolicyOwners(route, parent *egv1a1.BackendTrafficPolicy) *backendTrafficPolicyOwners {
	responseOverrideOwner := parent
	if len(route.Spec.ResponseOverride) > 0 {
		responseOverrideOwner = route
	}
	return &backendTrafficPolicyOwners{
		responseOverride: responseOverrideOwner,
	}
}

func sourceFromAPI(s *egv1a1.ResponseOverrideSource) egv1a1.ResponseOverrideSource {
	if s == nil {
		return ""
	}
	return *s
}

func defaultResponseOverrideRuleName(policy *egv1a1.BackendTrafficPolicy, index int) string {
	return fmt.Sprintf(
		"%s/responseoverride/rule/%s",
		irConfigName(policy),
		strconv.Itoa(index))
}

func buildCompression(compression, compressor []*egv1a1.Compression) ([]*ir.Compression, error) {
	// Handle the Compressor field first (higher priority)
	if len(compressor) > 0 {
		result := make([]*ir.Compression, 0, len(compressor))
		types := sets.New[egv1a1.CompressorType]()
		for i, c := range compressor {
			// Duplicate types are rejected by the API, but stored or file-provided policies
			// may still contain them, so only the first compressor of each type is used.
			if types.Has(c.Type) {
				continue
			}
			types.Insert(c.Type)

			// Only add compression if the corresponding compressor not null
			if (c.Type == egv1a1.GzipCompressorType && c.Gzip != nil) ||
				(c.Type == egv1a1.BrotliCompressorType && c.Brotli != nil) ||
				(c.Type == egv1a1.ZstdCompressorType && c.Zstd != nil) {
				irCompression := ir.Compression{
					Type:        c.Type,
					ChooseFirst: i == 0, // only the first compressor is marked as ChooseFirst
				}
				setCompressorSettings(&irCompression, c)
				minContentLength, err := minContentLengthToUint32(c.MinContentLength)
				if err != nil {
					return nil, err
				}
				irCompression.MinContentLength = minContentLength
				result = append(result, &irCompression)
			}
		}
		return result, nil
	}

	// Fallback to the deprecated Compression field
	if compression == nil {
		return nil, nil
	}
	result := make([]*ir.Compression, 0, len(compression))
	types := sets.New[egv1a1.CompressorType]()
	for i, c := range compression {
		if types.Has(c.Type) {
			continue
		}
		types.Insert(c.Type)

		irCompression := ir.Compression{
			Type:        c.Type,
			ChooseFirst: i == 0, // only the first compressor is marked as ChooseFirst
		}
		setCompressorSettings(&irCompression, c)
		minContentLength, err := minContentLengthToUint32(c.MinContentLength)
		if err != nil {
			return nil, err
		}
		irCompression.MinContentLength = minContentLength
		result = append(result, &irCompression)
	}

	return result, nil
}

// minContentLengthToUint32 converts the CRD quantity to the uint32 Envoy expects.
// It rejects out-of-range values.
func minContentLengthToUint32(q *apiresource.Quantity) (*uint32, error) {
	if q == nil {
		return nil, nil
	}
	v, ok := q.AsInt64()
	if !ok {
		return nil, fmt.Errorf("invalid minContentLength value %s", q.String())
	}
	ui32, ok := int64ToUint32(v)
	if !ok {
		return nil, fmt.Errorf("invalid minContentLength value %d", v)
	}
	return &ui32, nil
}

// setCompressorSettings copies the settings of the compressor library matching the compressor
// type into the IR. Empty settings are left unset so that the Envoy defaults apply.
func setCompressorSettings(irCompression *ir.Compression, c *egv1a1.Compression) {
	switch c.Type {
	case egv1a1.GzipCompressorType:
		if c.Gzip != nil && *c.Gzip != (egv1a1.GzipCompressor{}) {
			irCompression.Gzip = c.Gzip.DeepCopy()
		}
	case egv1a1.BrotliCompressorType:
		if c.Brotli != nil && *c.Brotli != (egv1a1.BrotliCompressor{}) {
			irCompression.Brotli = c.Brotli.DeepCopy()
		}
	case egv1a1.ZstdCompressorType:
		if c.Zstd != nil && *c.Zstd != (egv1a1.ZstdCompressor{}) {
			irCompression.Zstd = c.Zstd.DeepCopy()
		}
	}
}

func buildHTTPProtocolUpgradeConfig(cfgs []*egv1a1.ProtocolUpgradeConfig) []ir.HTTPUpgradeConfig {
	if len(cfgs) == 0 {
		return nil
	}

	result := make([]ir.HTTPUpgradeConfig, 0, len(cfgs))
	for _, cfg := range cfgs {
		upgrade := ir.HTTPUpgradeConfig{
			Type: cfg.Type,
		}
		if cfg.Connect != nil {
			upgrade.Connect = &ir.ConnectConfig{
				Terminate: ptr.Deref(cfg.Connect.Terminate, false),
			}
		}
		result = append(result, upgrade)
	}

	return result
}

func validateTelemetry(telemetry *egv1a1.BackendTelemetry) error {
	if telemetry == nil {
		return nil
	}

	if telemetry.Metrics != nil && ptr.Deref(telemetry.Metrics.RouteStatName, "") != "" {
		return egv1a1validation.ValidateRouteStatName(*telemetry.Metrics.RouteStatName)
	}

	return nil
}

func buildRouteStatName(routeStatName string, metadata *ir.ResourceMetadata) *string {
	if routeStatName == "" || metadata == nil {
		return nil
	}

	statName := strings.ReplaceAll(routeStatName, egv1a1.StatFormatterRouteName, metadata.Name)
	statName = strings.ReplaceAll(statName, egv1a1.StatFormatterRouteNamespace, metadata.Namespace)
	statName = strings.ReplaceAll(statName, egv1a1.StatFormatterRouteKind, metadata.Kind)

	if metadata.SectionName == "" {
		statName = strings.ReplaceAll(statName, egv1a1.StatFormatterRouteRuleName, "-")
	} else {
		statName = strings.ReplaceAll(statName, egv1a1.StatFormatterRouteRuleName, metadata.SectionName)
	}

	return &statName
}

// udpHealthCheck returns the part of hc that a UDP cluster can use. Only the UDP active checker
// is kept, so existing policies with other checkers, which never reached UDPRoute before, don't
// start probing UDP backends. Passive checks are dropped since udp_proxy only reports outlier
// results for tunneled sessions. The panic threshold applies, as udp_proxy uses the cluster's LB.
func udpHealthCheck(hc *ir.HealthCheck) *ir.HealthCheck {
	if hc == nil {
		return nil
	}
	out := &ir.HealthCheck{PanicThreshold: hc.PanicThreshold}
	if hc.Active != nil && hc.Active.UDP != nil {
		out.Active = hc.Active.DeepCopy()
	}
	if out.Active == nil && out.PanicThreshold == nil {
		return nil
	}
	return out
}

// nonUDPHealthCheck returns the part of hc that an HTTP, gRPC, TCP or TLS cluster can use: the
// UDP active checker only applies to UDPRoute, so it's dropped here.
func nonUDPHealthCheck(hc *ir.HealthCheck) *ir.HealthCheck {
	if hc == nil || hc.Active == nil || hc.Active.UDP == nil {
		return hc.DeepCopy()
	}
	out := hc.DeepCopy()
	out.Active = nil
	if out.Passive == nil && out.PanicThreshold == nil {
		return nil
	}
	return out
}

// validateBackendTrafficPolicyForRoute returns an error when the policy carries
// settings that are silently ignored for the given route kind:
//
//   - GRPCRoute: http1 is meaningless (gRPC always uses HTTP/2).
//   - TCPRoute, TLSRoute, UDPRoute: go through the TCP/UDP path; http1 has no effect.
//   - UDPRoute: only the UDP active health checker applies, and passive checks have no effect.
//   - Other routes: the UDP active health checker has no effect.
func validateBackendTrafficPolicyForRoute(p *egv1a1.BackendTrafficPolicy, routeKind string) error {
	var msgs []string
	switch routeKind {
	case resource.KindGRPCRoute:
		if p.Spec.HTTP1 != nil {
			msgs = append(msgs, "HTTP/1 settings have no effect when targeting a GRPCRoute (gRPC always uses HTTP/2)")
		}
	case resource.KindTCPRoute, resource.KindTLSRoute, resource.KindUDPRoute:
		if p.Spec.HTTP1 != nil {
			msgs = append(msgs, fmt.Sprintf("HTTP/1 settings have no effect when targeting a %s", routeKind))
		}
	}

	if hc := p.Spec.HealthCheck; hc != nil {
		isUDP := routeKind == resource.KindUDPRoute
		if isUDP && hc.Active != nil && hc.Active.Type != egv1a1.ActiveHealthCheckerTypeUDP {
			msgs = append(msgs, fmt.Sprintf("only the UDP active health checker works with a UDPRoute, so the %s health checker is ignored", hc.Active.Type))
		}
		if !isUDP && hc.Active != nil && hc.Active.Type == egv1a1.ActiveHealthCheckerTypeUDP {
			msgs = append(msgs, fmt.Sprintf("the UDP active health checker only works with a UDPRoute, so it is ignored for a %s", routeKind))
		}
		// udp_proxy only reports outlier detection results for tunneled sessions, which EG doesn't configure.
		if isUDP && hc.Passive != nil {
			msgs = append(msgs, "passive health checks have no effect when targeting a UDPRoute")
		}
	}

	if len(msgs) == 0 {
		return nil
	}
	return errors.New(strings.Join(msgs, "; "))
}
