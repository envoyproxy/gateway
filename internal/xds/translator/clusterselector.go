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

// processJSONPatchesWithClusterSelectors expands each selector into
// exact-name cluster patches and then runs the existing patch application
// step. It is a proof of concept for design discussion: Translate does not
// call it yet, because there is no agreed API surface to populate selectors
// from. Expansion errors are joined with patch application errors, and a
// failing selector does not prevent the remaining selectors or exact-name
// patches from being applied.
func processJSONPatchesWithClusterSelectors(ctx context.Context, tCtx *xdstypes.ResourceVersionTable, policies []*ir.EnvoyPatchPolicy, selectors []*routeClusterSelector) error {
	var errs error
	expandedPolicies := make([]*ir.EnvoyPatchPolicy, 0, len(policies))
	for _, policy := range policies {
		expanded := *policy
		expanded.JSONPatches = append([]*ir.JSONPatchConfig{}, policy.JSONPatches...)
		expandedPolicies = append(expandedPolicies, &expanded)
	}
	for _, sel := range selectors {
		patches, err := expandRouteClusterSelector(tCtx, sel)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if len(expandedPolicies) == 0 {
			continue
		}
		// Selectors conceptually belong to a single policy, but the PoC
		// carries no policy binding yet, so expanded patches are attached
		// to the first policy. Status attribution for selector errors is
		// one of the open design questions.
		expandedPolicies[0].JSONPatches = append(expandedPolicies[0].JSONPatches, patches...)
	}
	if err := processJSONPatches(ctx, tCtx, expandedPolicies); err != nil {
		errs = errors.Join(errs, err)
	}
	return errs
}

// expandRouteClusterSelector resolves a selector to one exact-name cluster
// patch per matched generated backend cluster. A cluster matches only when
// every HTTPRoute referencing it is selected, so clusters shared with an
// unselected route are skipped, as are clusters no selected route references
// (infrastructure clusters and clusters of routes outside the selection).
// Zero matches is a no-op in this prototype. The returned patches are
// deduplicated and sorted by cluster name for deterministic output.
func expandRouteClusterSelector(tCtx *xdstypes.ResourceVersionTable, sel *routeClusterSelector) ([]*ir.JSONPatchConfig, error) {
	if sel == nil || sel.Patch == nil {
		return nil, fmt.Errorf("cluster selector patch is required")
	}
	if sel.Patch.Type != resourcev3.ClusterType {
		return nil, fmt.Errorf("cluster selector patch type %q is not supported, only %q is", sel.Patch.Type, resourcev3.ClusterType)
	}
	if len(sel.Routes) == 0 || tCtx == nil {
		return nil, nil
	}

	selected := make(map[types.NamespacedName]struct{}, len(sel.Routes))
	for _, route := range sel.Routes {
		selected[route] = struct{}{}
	}

	existing := make(map[string]struct{})
	for _, resource := range tCtx.XdsResources[resourcev3.ClusterType] {
		if cluster, ok := resource.(*clusterv3.Cluster); ok {
			existing[cluster.Name] = struct{}{}
		}
	}

	clusterRoutes := collectRouteClusterRefs(tCtx)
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

// collectRouteClusterRefs inverts the generated route configurations into a
// map from cluster name to the set of HTTPRoutes referencing that cluster.
// Both single-cluster and weighted-cluster route actions are considered, as
// are mirror destinations. Identity of a route comes from its xDS metadata
// when present and falls back to the generated route name prefix.
func collectRouteClusterRefs(tCtx *xdstypes.ResourceVersionTable) map[string]map[types.NamespacedName]struct{} {
	refs := make(map[string]map[types.NamespacedName]struct{})
	if tCtx == nil {
		return refs
	}
	addRef := func(clusterName string, route types.NamespacedName) {
		if clusterName == "" {
			return
		}
		routes, ok := refs[clusterName]
		if !ok {
			routes = make(map[types.NamespacedName]struct{})
			refs[clusterName] = routes
		}
		routes[route] = struct{}{}
	}

	for _, resource := range tCtx.XdsResources[resourcev3.RouteType] {
		routeConfig, ok := resource.(*routev3.RouteConfiguration)
		if !ok {
			continue
		}
		for _, vh := range routeConfig.VirtualHosts {
			for _, r := range vh.Routes {
				route, ok := routeIdentity(r)
				if !ok {
					continue
				}
				for _, clusterName := range routeClusterNames(r) {
					addRef(clusterName, route)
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
			for _, weighted := range spec.WeightedClusters.Clusters {
				names = append(names, weighted.Name)
			}
		}
	}
	for _, mirror := range action.GetRequestMirrorPolicies() {
		names = append(names, mirror.GetCluster())
	}
	return names
}

// routeIdentity extracts the HTTPRoute namespace and name for a generated
// route. The structured filter metadata written by buildXdsMetadata is
// preferred because generated route names are an internal encoding detail.
// The name prefix fallback covers routes without metadata.
func routeIdentity(r *routev3.Route) (types.NamespacedName, bool) {
	if md := r.GetMetadata(); md != nil {
		if fm := md.GetFilterMetadata()[envoyGatewayXdsMetadataNamespace]; fm != nil {
			if resources := fm.GetFields()[envoyGatewayMetadataKeyResources]; resources != nil {
				if list := resources.GetListValue(); list != nil && len(list.GetValues()) > 0 {
					fields := list.GetValues()[0].GetStructValue().GetFields()
					kind := fields[envoyGatewayXdsMetadataKeyKind].GetStringValue()
					name := fields[envoyGatewayXdsMetadataKeyName].GetStringValue()
					namespace := fields[envoyGatewayXdsMetadataKeyNamespace].GetStringValue()
					if name != "" && namespace != "" && (kind == "" || kind == "HTTPRoute") {
						return types.NamespacedName{Namespace: namespace, Name: name}, true
					}
				}
			}
		}
	}

	// Generated HTTPRoute route names look like
	// httproute/<namespace>/<name>/rule/<index>/match/<index>/<host>.
	parts := strings.Split(r.GetName(), "/")
	if len(parts) >= 3 && parts[0] == "httproute" && parts[1] != "" && parts[2] != "" {
		return types.NamespacedName{Namespace: parts[1], Name: parts[2]}, true
	}
	return types.NamespacedName{}, false
}
