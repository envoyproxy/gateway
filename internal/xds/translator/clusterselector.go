// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/ir"
	xdstypes "github.com/envoyproxy/gateway/internal/xds/types"
)

// routeClusterSelector is an internal proof-of-concept type for scoped
// EnvoyPatchPolicy cluster selection (see issue #10985). It is not part of
// the EnvoyPatchPolicy API and no CRD or /api change is proposed here. The
// selector names HTTPRoutes whose generated backend clusters should receive
// one common patch. How such a selector would be expressed by users, and how
// it would reach the translator, is an open API design question.
type routeClusterSelector struct {
	// Routes are the HTTPRoutes whose backend clusters are selected,
	// identified by namespace and name.
	Routes []types.NamespacedName
	// Patch is the template patch applied to every matched cluster. Its
	// Type must be the cluster type; its Name is ignored because expansion
	// sets the exact generated cluster name on each produced patch.
	Patch *ir.JSONPatchConfig
}

// patchKey identifies a patch for deduplication of adjacent identical
// operations on one resource, across selectors and against identical
// exact-name patches already present on a policy. Pointer
// presence is part of the key: an unset field and a field pointing at an
// empty string are different operations (for example, remove with
// from: "" is invalid while remove without from is fine), so they must
// never deduplicate against each other.
type patchKey struct {
	typ         string
	name        string
	op          ir.JSONPatchOp
	path        string
	hasPath     bool
	jsonPath    string
	hasJSONPath bool
	from        string
	hasFrom     bool
	value       string
	hasValue    bool
}

func patchKeyFor(p *ir.JSONPatchConfig) patchKey {
	key := patchKey{typ: p.Type, name: p.Name, op: p.Operation.Op}
	if p.Operation.Path != nil {
		key.path = *p.Operation.Path
		key.hasPath = true
	}
	if p.Operation.JSONPath != nil {
		key.jsonPath = *p.Operation.JSONPath
		key.hasJSONPath = true
	}
	if p.Operation.From != nil {
		key.from = *p.Operation.From
		key.hasFrom = true
	}
	if p.Operation.Value != nil {
		key.value = string(p.Operation.Value.Raw)
		key.hasValue = true
	}
	return key
}

// patchResourceKey identifies the xDS resource a patch targets.
type patchResourceKey struct {
	typ  string
	name string
}

func patchResourceKeyFor(p *ir.JSONPatchConfig) patchResourceKey {
	return patchResourceKey{typ: p.Type, name: p.Name}
}

// A lookup name identifies a cluster only until a patch can change its name
// or create another cluster. JSONPath targets are resolved at application
// time, so we conservatively treat dynamic writes as barriers too.
func mayChangeClusterIdentity(p *ir.JSONPatchConfig) bool {
	op := &p.Operation
	if p.Type != resourcev3.ClusterType || op.Op == ir.JSONPatchOpTest {
		return false
	}
	return op.IsPathNilOrEmpty() || op.JSONPath != nil || *op.Path == "/name" ||
		(op.Op == ir.JSONPatchOpMove && op.From != nil && (*op.From == "" || *op.From == "/name"))
}

// processJSONPatchesWithClusterSelectors expands each selector into
// exact-name cluster patches and then runs the existing patch application
// step. It is a proof of concept for design discussion: Translate does not
// call it yet, because there is no agreed API surface to populate selectors
// from. Expansion errors are joined with patch application errors, and a
// failing selector does not prevent the remaining selectors or exact-name
// patches from being applied.
//
// An expanded patch is dropped as a duplicate only when it is identical
// (same target, operation and value) to the operation that runs directly
// before or after it on the same resource, whether that neighbour comes from
// another selector or from an existing exact-name patch. This matters for
// non-idempotent operations such as add and remove. An identical operation
// separated by any other operation on that resource is kept, because the
// intervening operation may have changed the resource: replace, add, replace
// is three operations, not two. Patches that may change cluster identity
// are always kept and interrupt name-based deduplication.
func processJSONPatchesWithClusterSelectors(ctx context.Context, tCtx *xdstypes.ResourceVersionTable, policies []*ir.EnvoyPatchPolicy, selectors []*routeClusterSelector) error {
	var errs error
	expandedPolicies := make([]*ir.EnvoyPatchPolicy, 0, len(policies))
	for i, policy := range policies {
		if policy == nil {
			errs = errors.Join(errs, fmt.Errorf("policy %d is nil", i))
			continue
		}
		// Shallow copy: the Status pointer stays shared with the
		// original policy, matching how processJSONPatches writes
		// status through it.
		expanded := *policy
		expanded.JSONPatches = append([]*ir.JSONPatchConfig{}, policy.JSONPatches...)
		expandedPolicies = append(expandedPolicies, &expanded)
	}
	// Build the route-to-cluster index once for all selectors, instead of
	// once per selector.
	clusterRoutes := collectRouteClusterRefs(tCtx)
	existing := existingClusterNames(tCtx)

	// Expanded patches are attached to the first policy, so they run after
	// its exact-name patches and before those of the following policies.
	// last tracks, per resource, the operation queued most recently in that
	// order.
	last := make(map[patchResourceKey]patchKey)
	if len(expandedPolicies) > 0 {
		for _, p := range expandedPolicies[0].JSONPatches {
			if p == nil {
				continue
			}
			if mayChangeClusterIdentity(p) {
				clear(last)
				continue
			}
			last[patchResourceKeyFor(p)] = patchKeyFor(p)
		}
	}
	// tail holds, per resource, the last expanded patch queued for it.
	tail := make(map[patchResourceKey]*ir.JSONPatchConfig)
	for i, sel := range selectors {
		patches, err := expandRouteClusterSelectorWithIndex(sel, clusterRoutes, existing)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("selector %d: %w", i, err))
			continue
		}
		if len(patches) == 0 {
			continue
		}
		if len(expandedPolicies) == 0 {
			errs = errors.Join(errs, fmt.Errorf("selector %d matched %d clusters but there is no policy to attach the patches to", i, len(patches)))
			continue
		}
		// Selectors conceptually belong to a single policy, but the PoC
		// carries no policy binding yet, so expanded patches are attached
		// to the first policy. Status attribution for selector errors is
		// one of the open design questions.
		for _, p := range patches {
			if mayChangeClusterIdentity(p) {
				clear(last)
				clear(tail)
			} else {
				resource, key := patchResourceKeyFor(p), patchKeyFor(p)
				if prev, ok := last[resource]; ok && prev == key {
					continue
				}
				last[resource] = key
				tail[resource] = p
			}
			expandedPolicies[0].JSONPatches = append(expandedPolicies[0].JSONPatches, p)
		}
	}
	dropPatchesRepeatedByLaterPolicies(expandedPolicies, tail)
	if err := processJSONPatches(ctx, tCtx, expandedPolicies); err != nil {
		errs = errors.Join(errs, err)
	}
	return errs
}

// dropPatchesRepeatedByLaterPolicies removes an expanded patch from the first
// policy when the next operation on the same resource, in one of the
// following policies, is an identical exact-name patch. The exact-name patch
// is the one kept, so existing exact-name behaviour does not change.
func dropPatchesRepeatedByLaterPolicies(policies []*ir.EnvoyPatchPolicy, tail map[patchResourceKey]*ir.JSONPatchConfig) {
	if len(policies) < 2 || len(tail) == 0 {
		return
	}
	// next is the first operation on each resource in the following
	// policies. A possible change of cluster identity ends the scan.
	next := make(map[patchResourceKey]patchKey)
scan:
	for _, policy := range policies[1:] {
		for _, p := range policy.JSONPatches {
			if p == nil {
				continue
			}
			if mayChangeClusterIdentity(p) {
				break scan
			}
			resource := patchResourceKeyFor(p)
			if _, ok := next[resource]; !ok {
				next[resource] = patchKeyFor(p)
			}
		}
	}
	repeated := make(map[*ir.JSONPatchConfig]struct{})
	for resource, p := range tail {
		if key, ok := next[resource]; ok && key == patchKeyFor(p) {
			repeated[p] = struct{}{}
		}
	}
	if len(repeated) == 0 {
		return
	}
	kept := make([]*ir.JSONPatchConfig, 0, len(policies[0].JSONPatches)-len(repeated))
	for _, p := range policies[0].JSONPatches {
		if _, ok := repeated[p]; !ok {
			kept = append(kept, p)
		}
	}
	policies[0].JSONPatches = kept
}

// existingClusterNames returns the set of cluster names present in the
// resource table.
func existingClusterNames(tCtx *xdstypes.ResourceVersionTable) map[string]struct{} {
	existing := make(map[string]struct{})
	if tCtx == nil {
		return existing
	}
	for _, resource := range tCtx.XdsResources[resourcev3.ClusterType] {
		if cluster, ok := resource.(*clusterv3.Cluster); ok && cluster != nil {
			existing[cluster.Name] = struct{}{}
		}
	}
	return existing
}

// expandRouteClusterSelector resolves a selector to one exact-name cluster
// patch per matched generated backend cluster, building the route index
// for this single selector.
func expandRouteClusterSelector(tCtx *xdstypes.ResourceVersionTable, sel *routeClusterSelector) ([]*ir.JSONPatchConfig, error) {
	return expandRouteClusterSelectorWithIndex(sel, collectRouteClusterRefs(tCtx), existingClusterNames(tCtx))
}

// expandRouteClusterSelectorWithIndex is expandRouteClusterSelector over a
// pre-built index. A cluster matches only when every consumer referencing
// it is a selected HTTPRoute, so clusters shared with an unselected or
// unidentifiable route are skipped, as are clusters no selected route
// references (infrastructure clusters and clusters of routes outside the
// selection). Zero matches is a no-op in this prototype. The returned
// patches are sorted by cluster name for deterministic output; each
// cluster appears at most once because the index is keyed by cluster name.
func expandRouteClusterSelectorWithIndex(sel *routeClusterSelector, clusterRoutes map[string]map[routeRefKey]struct{}, existing map[string]struct{}) ([]*ir.JSONPatchConfig, error) {
	if sel == nil {
		return nil, fmt.Errorf("cluster selector is required")
	}
	if sel.Patch == nil {
		return nil, fmt.Errorf("cluster selector patch is required")
	}
	if sel.Patch.Type != resourcev3.ClusterType {
		return nil, fmt.Errorf("cluster selector patch type %q is not supported, only %q is", sel.Patch.Type, resourcev3.ClusterType)
	}
	if sel.Patch.Operation.Op == ir.JSONPatchOpAdd && sel.Patch.Operation.IsPathNilOrEmpty() && sel.Patch.Operation.IsJSONPathNilOrEmpty() {
		return nil, fmt.Errorf("cluster selector patch cannot add a complete resource")
	}
	if len(sel.Routes) == 0 {
		return nil, nil
	}

	selected := make(map[routeRefKey]struct{}, len(sel.Routes))
	for _, route := range sel.Routes {
		if route == (types.NamespacedName{}) {
			continue
		}
		selected[httpRouteKey(route)] = struct{}{}
	}

	names := make([]string, 0)
	for clusterName, routes := range clusterRoutes {
		if _, ok := existing[clusterName]; !ok {
			continue
		}
		matched, shared := false, false
		for route := range routes {
			if _, ok := selected[route]; ok {
				matched = true
			} else {
				shared = true
				break
			}
		}
		if matched && !shared {
			names = append(names, clusterName)
		}
	}
	sort.Strings(names)

	patches := make([]*ir.JSONPatchConfig, 0, len(names))
	for _, name := range names {
		patches = append(patches, &ir.JSONPatchConfig{
			Type:      resourcev3.ClusterType,
			Name:      name,
			Operation: sel.Patch.Operation,
		})
	}
	return patches, nil
}

// routeRefKey identifies a consumer of a generated cluster: an HTTPRoute
// for selectable routes, or another route kind (or an unknown consumer) for
// consumers that can only block selection of a shared cluster. The zero key
// is the unknown consumer bucket and is never selected.
type routeRefKey struct {
	kind      string
	namespace string
	name      string
}

func httpRouteKey(route types.NamespacedName) routeRefKey {
	return routeRefKey{kind: "HTTPRoute", namespace: route.Namespace, name: route.Name}
}

// collectRouteClusterRefs inverts the generated route configurations into a
// map from cluster name to the set of consumers referencing that cluster.
// Both single-cluster and weighted-cluster route actions are considered, as
// are mirror destinations. Identity of a consumer comes from its xDS
// metadata when present and falls back to the generated route name prefix.
// Consumers that are not selectable HTTPRoutes, including GRPCRoutes and
// routes whose identity cannot be recovered, are retained on purpose: they
// are never selected, so any cluster they reference is treated as shared.
func collectRouteClusterRefs(tCtx *xdstypes.ResourceVersionTable) map[string]map[routeRefKey]struct{} {
	refs := make(map[string]map[routeRefKey]struct{})
	if tCtx == nil {
		return refs
	}
	addRef := func(clusterName string, route routeRefKey) {
		if clusterName == "" {
			return
		}
		routes, ok := refs[clusterName]
		if !ok {
			routes = make(map[routeRefKey]struct{})
			refs[clusterName] = routes
		}
		routes[route] = struct{}{}
	}

	for _, resource := range tCtx.XdsResources[resourcev3.RouteType] {
		routeConfig, ok := resource.(*routev3.RouteConfiguration)
		if !ok {
			continue
		}
		for _, vh := range routeConfig.GetVirtualHosts() {
			for _, r := range vh.GetRoutes() {
				consumer := routeConsumerIdentity(r)
				for _, clusterName := range routeClusterNames(r) {
					addRef(clusterName, consumer)
				}
			}
		}
	}
	return refs
}

// routeClusterNames returns every cluster name a generated route can send
// traffic to: the single route action cluster, each weighted cluster, and
// each request mirror destination cluster.
func routeClusterNames(r *routev3.Route) []string {
	action := r.GetRoute()
	if action == nil {
		return nil
	}
	var names []string
	switch spec := action.ClusterSpecifier.(type) {
	case *routev3.RouteAction_Cluster:
		names = append(names, spec.Cluster)
	case *routev3.RouteAction_WeightedClusters:
		if spec.WeightedClusters != nil {
			for _, weighted := range spec.WeightedClusters.GetClusters() {
				names = append(names, weighted.GetName())
			}
		}
	}
	for _, mirror := range action.GetRequestMirrorPolicies() {
		names = append(names, mirror.GetCluster())
	}
	return names
}

// routeConsumerIdentity extracts the kind, namespace, and name of the route
// consuming a generated route. The structured filter metadata written by
// buildXdsMetadata is preferred because generated route names are an
// internal encoding detail. The name prefix fallback covers routes without
// metadata. Routes whose identity cannot be recovered return the zero key,
// which callers must retain as an unselectable consumer: dropping it could
// hide sharing with a route the selector did not intend to patch.
func routeConsumerIdentity(r *routev3.Route) routeRefKey {
	if md := r.GetMetadata(); md != nil {
		if fm := md.GetFilterMetadata()[envoyGatewayXdsMetadataNamespace]; fm != nil {
			if resources := fm.GetFields()[envoyGatewayMetadataKeyResources]; resources != nil {
				if list := resources.GetListValue(); list != nil && len(list.GetValues()) > 0 {
					fields := list.GetValues()[0].GetStructValue().GetFields()
					kind := fields[envoyGatewayXdsMetadataKeyKind].GetStringValue()
					name := fields[envoyGatewayXdsMetadataKeyName].GetStringValue()
					namespace := fields[envoyGatewayXdsMetadataKeyNamespace].GetStringValue()
					if name != "" && namespace != "" {
						if kind == "" {
							kind = "HTTPRoute"
						}
						return routeRefKey{kind: kind, namespace: namespace, name: name}
					}
				}
			}
		}
	}

	// Generated route names look like
	// httproute/<namespace>/<name>/rule/<index>/match/<index>/<host>, with
	// the kind prefix lowercased from the route kind.
	parts := strings.Split(r.GetName(), "/")
	if len(parts) >= 3 && parts[1] != "" && parts[2] != "" {
		switch parts[0] {
		case "httproute":
			return routeRefKey{kind: "HTTPRoute", namespace: parts[1], name: parts[2]}
		case "grpcroute":
			return routeRefKey{kind: "GRPCRoute", namespace: parts[1], name: parts[2]}
		case "tlsroute":
			return routeRefKey{kind: "TLSRoute", namespace: parts[1], name: parts[2]}
		case "tcproute":
			return routeRefKey{kind: "TCPRoute", namespace: parts[1], name: parts[2]}
		case "udproute":
			return routeRefKey{kind: "UDPRoute", namespace: parts[1], name: parts[2]}
		}
	}
	return routeRefKey{}
}
