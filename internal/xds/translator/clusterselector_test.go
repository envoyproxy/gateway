// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/envoyproxy/gateway/internal/ir"
	xdstypes "github.com/envoyproxy/gateway/internal/xds/types"
)

func selectorClusterName(namespace, route string, backend int) string {
	return fmt.Sprintf("httproute/%s/%s/rule/0/backend/%d", namespace, route, backend)
}

func selectorTestCluster(name string, withTimeout bool) *clusterv3.Cluster {
	cluster := &clusterv3.Cluster{
		Name:                 name,
		ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
	}
	if withTimeout {
		cluster.ConnectTimeout = durationpb.New(5 * time.Second)
	}
	return cluster
}

// selectorTestRoute builds a generated route referencing the given clusters
// through weighted clusters. When metadataRoute is non-empty the route
// carries structured xDS metadata for that route identity instead of relying
// on its name.
func selectorTestRoute(name, metadataNamespace, metadataRoute string, clusters ...string) *routev3.Route {
	weighted := &routev3.WeightedCluster{}
	for _, clusterName := range clusters {
		weighted.Clusters = append(weighted.Clusters, &routev3.WeightedCluster_ClusterWeight{Name: clusterName})
	}
	r := &routev3.Route{
		Name:  name,
		Match: &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
		Action: &routev3.Route_Route{Route: &routev3.RouteAction{
			ClusterSpecifier: &routev3.RouteAction_WeightedClusters{WeightedClusters: weighted},
		}},
	}
	if metadataRoute != "" {
		r.Metadata = buildXdsMetadata(&ir.ResourceMetadata{Kind: "HTTPRoute", Namespace: metadataNamespace, Name: metadataRoute})
	}
	return r
}

// selectorTestRouteSingle builds a generated route with a single-cluster
// action plus optional request mirror destinations.
func selectorTestRouteSingle(name, metadataNamespace, metadataRoute, cluster string, mirrors ...string) *routev3.Route {
	action := &routev3.RouteAction{
		ClusterSpecifier: &routev3.RouteAction_Cluster{Cluster: cluster},
	}
	for _, mirror := range mirrors {
		action.RequestMirrorPolicies = append(action.RequestMirrorPolicies, &routev3.RouteAction_RequestMirrorPolicy{Cluster: mirror})
	}
	r := &routev3.Route{
		Name:   name,
		Match:  &routev3.RouteMatch{PathSpecifier: &routev3.RouteMatch_Prefix{Prefix: "/"}},
		Action: &routev3.Route_Route{Route: action},
	}
	if metadataRoute != "" {
		r.Metadata = buildXdsMetadata(&ir.ResourceMetadata{Kind: "HTTPRoute", Namespace: metadataNamespace, Name: metadataRoute})
	}
	return r
}

func selectorTestTable(t *testing.T, clusters []*clusterv3.Cluster, routes ...*routev3.Route) *xdstypes.ResourceVersionTable {
	t.Helper()
	table := new(xdstypes.ResourceVersionTable)
	for _, cluster := range clusters {
		require.NoError(t, table.AddXdsResource(resourcev3.ClusterType, cluster))
	}
	if len(routes) > 0 {
		require.NoError(t, table.AddXdsResource(resourcev3.RouteType, &routev3.RouteConfiguration{
			Name:         "listener-httproute",
			VirtualHosts: []*routev3.VirtualHost{{Name: "vh", Domains: []string{"example.com"}, Routes: routes}},
		}))
	}
	return table
}

func connectTimeoutTemplate() *ir.JSONPatchConfig {
	return &ir.JSONPatchConfig{
		Type: resourcev3.ClusterType,
		Operation: ir.JSONPatchOperation{
			Op:    ir.JSONPatchOpReplace,
			Path:  new("/connect_timeout"),
			Value: &apiextensionsv1.JSON{Raw: []byte(`"30s"`)},
		},
	}
}

func expandedNames(t testing.TB, patches []*ir.JSONPatchConfig) []string {
	t.Helper()
	names := make([]string, 0, len(patches))
	for _, p := range patches {
		require.Equal(t, resourcev3.ClusterType, p.Type)
		names = append(names, p.Name)
	}
	return names
}

func TestExpandRouteClusterSelector(t *testing.T) {
	routeA := types.NamespacedName{Namespace: "default", Name: "route-a"}
	routeB := types.NamespacedName{Namespace: "default", Name: "route-b"}

	clusters := []*clusterv3.Cluster{
		selectorTestCluster(selectorClusterName("default", "route-a", 0), true),
		selectorTestCluster(selectorClusterName("default", "route-a", 1), true),
		selectorTestCluster(selectorClusterName("default", "route-b", 0), true),
		selectorTestCluster("service/default/shared-backend/8080", true),
		selectorTestCluster("infra-cluster", true),
	}
	routes := []*routev3.Route{
		selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "default", "route-a",
			selectorClusterName("default", "route-a", 0), selectorClusterName("default", "route-a", 1), "service/default/shared-backend/8080"),
		selectorTestRoute("httproute/default/route-b/rule/0/match/0/example.com", "", "",
			selectorClusterName("default", "route-b", 0), "service/default/shared-backend/8080"),
	}
	table := selectorTestTable(t, clusters, routes...)

	t.Run("matches one route and skips the shared cluster", func(t *testing.T) {
		patches, err := expandRouteClusterSelector(table, &routeClusterSelector{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		})
		require.NoError(t, err)
		require.Equal(t, []string{
			selectorClusterName("default", "route-a", 0),
			selectorClusterName("default", "route-a", 1),
		}, expandedNames(t, patches))
	})

	t.Run("matches multiple routes", func(t *testing.T) {
		patches, err := expandRouteClusterSelector(table, &routeClusterSelector{
			Routes: []types.NamespacedName{routeA, routeB},
			Patch:  connectTimeoutTemplate(),
		})
		require.NoError(t, err)
		// The shared cluster is referenced only by selected routes here.
		require.Equal(t, []string{
			selectorClusterName("default", "route-a", 0),
			selectorClusterName("default", "route-a", 1),
			selectorClusterName("default", "route-b", 0),
			"service/default/shared-backend/8080",
		}, expandedNames(t, patches))
	})

	t.Run("no matching route is a no-op", func(t *testing.T) {
		patches, err := expandRouteClusterSelector(table, &routeClusterSelector{
			Routes: []types.NamespacedName{{Namespace: "other", Name: "missing"}},
			Patch:  connectTimeoutTemplate(),
		})
		require.NoError(t, err)
		require.Empty(t, patches)
	})

	t.Run("duplicate route references are deduplicated", func(t *testing.T) {
		patches, err := expandRouteClusterSelector(table, &routeClusterSelector{
			Routes: []types.NamespacedName{routeA, routeA},
			Patch:  connectTimeoutTemplate(),
		})
		require.NoError(t, err)
		require.Len(t, expandedNames(t, patches), 2)
	})

	t.Run("duplicate cluster references are deduplicated", func(t *testing.T) {
		cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		dupTable := selectorTestTable(t, []*clusterv3.Cluster{cluster},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name, cluster.Name))
		patches, err := expandRouteClusterSelector(dupTable, &routeClusterSelector{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		})
		require.NoError(t, err)
		require.Equal(t, []string{cluster.Name}, expandedNames(t, patches))
	})

	t.Run("non-cluster patch type is rejected", func(t *testing.T) {
		bad := connectTimeoutTemplate()
		bad.Type = resourcev3.RouteType
		_, err := expandRouteClusterSelector(table, &routeClusterSelector{Routes: []types.NamespacedName{routeA}, Patch: bad})
		require.Error(t, err)
	})

	t.Run("missing patch is rejected", func(t *testing.T) {
		_, err := expandRouteClusterSelector(table, &routeClusterSelector{Routes: []types.NamespacedName{routeA}})
		require.Error(t, err)
	})

	t.Run("whole-resource add patch is rejected", func(t *testing.T) {
		wholeResource := connectTimeoutTemplate()
		wholeResource.Operation = ir.JSONPatchOperation{
			Op:    ir.JSONPatchOpAdd,
			Value: &apiextensionsv1.JSON{Raw: []byte(`{"name":"whatever"}`)},
		}
		_, err := expandRouteClusterSelector(table, &routeClusterSelector{Routes: []types.NamespacedName{routeA}, Patch: wholeResource})
		require.ErrorContains(t, err, "cannot add a complete resource")
	})
}

func TestExpandRouteClusterSelectorSingleClusterAndMirror(t *testing.T) {
	routeA := types.NamespacedName{Namespace: "default", Name: "route-a"}
	primary := selectorClusterName("default", "route-a", 0)
	mirrorOnly := "httproute/default/route-a/rule/0/mirror/0"
	sharedMirror := "service/default/shared-mirror/8080"

	table := selectorTestTable(t, []*clusterv3.Cluster{
		selectorTestCluster(primary, true),
		selectorTestCluster(mirrorOnly, true),
		selectorTestCluster(sharedMirror, true),
		selectorTestCluster(selectorClusterName("default", "route-b", 0), true),
	},
		selectorTestRouteSingle("httproute/default/route-a/rule/0/match/0/example.com", "default", "route-a", primary, mirrorOnly, sharedMirror),
		selectorTestRouteSingle("httproute/default/route-b/rule/0/match/0/example.com", "", "", selectorClusterName("default", "route-b", 0), sharedMirror),
	)

	patches, err := expandRouteClusterSelector(table, &routeClusterSelector{
		Routes: []types.NamespacedName{routeA},
		Patch:  connectTimeoutTemplate(),
	})
	require.NoError(t, err)
	// The mirror cluster referenced by the unselected route-b is shared, so
	// it is skipped along with route-b's own primary cluster.
	require.Equal(t, []string{primary, mirrorOnly}, expandedNames(t, patches))
}

func TestExpandRouteClusterSelectorMixedHTTPAndGRPCRoutes(t *testing.T) {
	routeA := types.NamespacedName{Namespace: "default", Name: "route-a"}
	httpOnly := selectorClusterName("default", "route-a", 0)
	shared := "service/default/shared-svc/8080/grpc"
	grpcOnly := "service/default/grpc-only/8080/grpc"

	httpRoute := selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "default", "route-a", httpOnly, shared)
	grpcRoute := selectorTestRoute("grpcroute/default/route-b/rule/0/match/0/example.com", "", "", shared, grpcOnly)
	grpcRoute.Metadata = buildXdsMetadata(&ir.ResourceMetadata{Kind: "GRPCRoute", Namespace: "default", Name: "route-b"})

	table := selectorTestTable(t, []*clusterv3.Cluster{
		selectorTestCluster(httpOnly, true),
		selectorTestCluster(shared, true),
		selectorTestCluster(grpcOnly, true),
	}, httpRoute, grpcRoute)

	patches, err := expandRouteClusterSelector(table, &routeClusterSelector{
		Routes: []types.NamespacedName{routeA},
		Patch:  connectTimeoutTemplate(),
	})
	require.NoError(t, err)
	// The GRPCRoute is not selectable, so the merged cluster it shares with
	// the selected HTTPRoute must be skipped, and its own cluster never matches.
	require.Equal(t, []string{httpOnly}, expandedNames(t, patches))
}

func TestProcessJSONPatchesWithClusterSelectors(t *testing.T) {
	routeA := types.NamespacedName{Namespace: "default", Name: "route-a"}

	newPolicy := func(patches ...*ir.JSONPatchConfig) []*ir.EnvoyPatchPolicy {
		return []*ir.EnvoyPatchPolicy{{
			EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{Name: "policy", Namespace: "default", Status: &gwapiv1.PolicyStatus{}},
			JSONPatches:            patches,
		}}
	}
	timeoutOf := func(t *testing.T, table *xdstypes.ResourceVersionTable, name string) time.Duration {
		t.Helper()
		cluster := table.FindCluster(name)
		require.NotNil(t, cluster, name)
		if cluster.ConnectTimeout == nil {
			return 0
		}
		return cluster.ConnectTimeout.AsDuration()
	}

	t.Run("selector patches only selected route clusters and exact-name patches still apply", func(t *testing.T) {
		selected := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		unselected := selectorTestCluster(selectorClusterName("default", "route-b", 0), true)
		infra := selectorTestCluster("infra-cluster", true)
		table := selectorTestTable(t,
			[]*clusterv3.Cluster{selected, unselected, infra},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", selected.Name),
			selectorTestRoute("httproute/default/route-b/rule/0/match/0/example.com", "", "", unselected.Name),
		)
		exact := connectTimeoutTemplate()
		exact.Name = infra.Name

		err := processJSONPatchesWithClusterSelectors(t.Context(), table, newPolicy(exact), []*routeClusterSelector{{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		}})
		require.NoError(t, err)
		require.Equal(t, 30*time.Second, timeoutOf(t, table, selected.Name))
		require.Equal(t, 5*time.Second, timeoutOf(t, table, unselected.Name))
		require.Equal(t, 30*time.Second, timeoutOf(t, table, infra.Name))
	})

	t.Run("shared cluster with an unselected route is skipped", func(t *testing.T) {
		shared := selectorTestCluster("service/default/shared-backend/8080", true)
		table := selectorTestTable(t,
			[]*clusterv3.Cluster{shared},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", shared.Name),
			selectorTestRoute("httproute/default/route-b/rule/0/match/0/example.com", "", "", shared.Name),
		)
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, newPolicy(), []*routeClusterSelector{{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		}})
		require.NoError(t, err)
		require.Equal(t, 5*time.Second, timeoutOf(t, table, shared.Name))
	})

	t.Run("no match is a no-op", func(t *testing.T) {
		cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, newPolicy(), []*routeClusterSelector{{
			Routes: []types.NamespacedName{{Namespace: "other", Name: "missing"}},
			Patch:  connectTimeoutTemplate(),
		}})
		require.NoError(t, err)
		require.Equal(t, 5*time.Second, timeoutOf(t, table, cluster.Name))
	})

	t.Run("partial patch failure still applies the remaining clusters", func(t *testing.T) {
		// The failing cluster sorts first, so the good cluster being patched
		// proves processing continued after the failure.
		good := selectorTestCluster(selectorClusterName("default", "route-a", 1), true)
		bad := selectorTestCluster(selectorClusterName("default", "route-a", 0), false)
		table := selectorTestTable(t, []*clusterv3.Cluster{good, bad},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", good.Name, bad.Name))
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, newPolicy(), []*routeClusterSelector{{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		}})
		require.Error(t, err)
		require.Equal(t, 30*time.Second, timeoutOf(t, table, good.Name))
		require.Zero(t, timeoutOf(t, table, bad.Name))
	})

	t.Run("infrastructure cluster is untouched by a selector alone", func(t *testing.T) {
		selected := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		infra := selectorTestCluster("infra-cluster", true)
		table := selectorTestTable(t,
			[]*clusterv3.Cluster{selected, infra},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", selected.Name),
		)
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, newPolicy(), []*routeClusterSelector{{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		}})
		require.NoError(t, err)
		require.Equal(t, 30*time.Second, timeoutOf(t, table, selected.Name))
		require.Equal(t, 5*time.Second, timeoutOf(t, table, infra.Name))
	})

	t.Run("identical selectors are deduplicated", func(t *testing.T) {
		cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))
		// A remove only succeeds once; applying the same expanded patch
		// twice would fail the second time.
		removeTemplate := &ir.JSONPatchConfig{
			Type: resourcev3.ClusterType,
			Operation: ir.JSONPatchOperation{
				Op:   ir.JSONPatchOpRemove,
				Path: new("/connect_timeout"),
			},
		}
		sel := &routeClusterSelector{Routes: []types.NamespacedName{routeA}, Patch: removeTemplate}
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, newPolicy(), []*routeClusterSelector{sel, sel})
		require.NoError(t, err)
		require.Zero(t, timeoutOf(t, table, cluster.Name))
	})

	t.Run("nil policy does not prevent a valid selector", func(t *testing.T) {
		cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))
		policies := append([]*ir.EnvoyPatchPolicy{nil}, newPolicy()...)
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, policies, []*routeClusterSelector{{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		}})
		require.Error(t, err)
		require.Equal(t, 30*time.Second, timeoutOf(t, table, cluster.Name))
	})

	t.Run("selector without any policy is reported", func(t *testing.T) {
		cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, nil, []*routeClusterSelector{{
			Routes: []types.NamespacedName{routeA},
			Patch:  connectTimeoutTemplate(),
		}})
		require.Error(t, err)
		require.Equal(t, 5*time.Second, timeoutOf(t, table, cluster.Name))
	})

	t.Run("invalid selector does not prevent a valid selector", func(t *testing.T) {
		cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
		table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
			selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))
		badPatch := connectTimeoutTemplate()
		badPatch.Type = resourcev3.RouteType
		err := processJSONPatchesWithClusterSelectors(t.Context(), table, newPolicy(), []*routeClusterSelector{
			{Routes: []types.NamespacedName{routeA}, Patch: badPatch},
			{Routes: []types.NamespacedName{routeA}, Patch: connectTimeoutTemplate()},
		})
		require.Error(t, err)
		require.Equal(t, 30*time.Second, timeoutOf(t, table, cluster.Name))
	})
}

func TestProcessJSONPatchesWithClusterSelectorsMalformedDoesNotSuppressValid(t *testing.T) {
	routeA := types.NamespacedName{Namespace: "default", Name: "route-a"}
	cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), true)
	table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
		selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))

	empty := ""
	malformed := &ir.JSONPatchConfig{
		Type: resourcev3.ClusterType,
		Operation: ir.JSONPatchOperation{
			Op:   ir.JSONPatchOpRemove,
			Path: new("/connect_timeout"),
			From: &empty,
		},
	}
	valid := &ir.JSONPatchConfig{
		Type: resourcev3.ClusterType,
		Operation: ir.JSONPatchOperation{
			Op:   ir.JSONPatchOpRemove,
			Path: new("/connect_timeout"),
		},
	}

	policies := []*ir.EnvoyPatchPolicy{{
		EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{Name: "policy", Namespace: "default", Status: &gwapiv1.PolicyStatus{}},
	}}
	err := processJSONPatchesWithClusterSelectors(t.Context(), table, policies, []*routeClusterSelector{
		{Routes: []types.NamespacedName{routeA}, Patch: malformed},
		{Routes: []types.NamespacedName{routeA}, Patch: valid},
	})
	// The malformed remove is rejected during patch validation, but it must
	// not deduplicate against the valid remove that follows it.
	require.Error(t, err)
	require.Nil(t, cluster.ConnectTimeout, "valid selector patch should have removed connect_timeout")
}

// A selector patch that failed earlier must not suppress an identical patch
// that becomes valid after another selector changed the cluster in between.
func TestProcessJSONPatchesWithClusterSelectorsKeepsPatchAfterInterveningChange(t *testing.T) {
	routeA := types.NamespacedName{Namespace: "default", Name: "route-a"}
	cluster := selectorTestCluster(selectorClusterName("default", "route-a", 0), false)
	table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
		selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))

	add := &ir.JSONPatchConfig{
		Type: resourcev3.ClusterType,
		Operation: ir.JSONPatchOperation{
			Op:    ir.JSONPatchOpAdd,
			Path:  new("/connect_timeout"),
			Value: &apiextensionsv1.JSON{Raw: []byte(`"5s"`)},
		},
	}
	policies := []*ir.EnvoyPatchPolicy{{
		EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{Name: "policy", Namespace: "default", Status: &gwapiv1.PolicyStatus{}},
	}}
	err := processJSONPatchesWithClusterSelectors(t.Context(), table, policies, []*routeClusterSelector{
		{Routes: []types.NamespacedName{routeA}, Patch: connectTimeoutTemplate()},
		{Routes: []types.NamespacedName{routeA}, Patch: add},
		{Routes: []types.NamespacedName{routeA}, Patch: connectTimeoutTemplate()},
	})
	// The first replace fails because connect_timeout is not set yet. The
	// add then sets it, so the final replace is valid and must run.
	require.Error(t, err)
	patched := table.FindCluster(cluster.Name)
	require.NotNil(t, patched)
	require.NotNil(t, patched.ConnectTimeout)
	require.Equal(t, 30*time.Second, patched.ConnectTimeout.AsDuration())
}

// Lookup names can refer to the same cluster on either side of a selector.
func TestProcessJSONPatchesWithClusterSelectorsAcrossRenames(t *testing.T) {
	replace := func(typ, name, path, value string) *ir.JSONPatchConfig {
		return &ir.JSONPatchConfig{
			Type: typ,
			Name: name,
			Operation: ir.JSONPatchOperation{
				Op:    ir.JSONPatchOpReplace,
				Path:  &path,
				Value: &apiextensionsv1.JSON{Raw: []byte(fmt.Sprintf("%q", value))},
			},
		}
	}
	policy := func(patches ...*ir.JSONPatchConfig) *ir.EnvoyPatchPolicy {
		return &ir.EnvoyPatchPolicy{
			EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{Status: &gwapiv1.PolicyStatus{}},
			JSONPatches:            patches,
		}
	}
	rename := replace(resourcev3.ClusterType, "A", "/name", "B")
	restore := replace(resourcev3.ClusterType, "B", "/name", "A")
	retarget := replace(resourcev3.RouteType, "listener-httproute", "/virtual_hosts/0/routes/0/route/cluster", "B")
	timeout := replace(resourcev3.ClusterType, "B", "/connect_timeout", "30s")
	for _, tc := range []struct {
		name     string
		policies []*ir.EnvoyPatchPolicy
	}{
		{"exact renames before selector", []*ir.EnvoyPatchPolicy{policy(rename, timeout, restore, retarget)}},
		{"exact renames after selector", []*ir.EnvoyPatchPolicy{policy(retarget), policy(timeout, restore, rename)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := selectorTestTable(t, []*clusterv3.Cluster{selectorTestCluster("A", true)},
				selectorTestRouteSingle("route", "default", "route-a", "A"))
			err := processJSONPatchesWithClusterSelectors(t.Context(), table, tc.policies, []*routeClusterSelector{{
				Routes: []types.NamespacedName{{Namespace: "default", Name: "route-a"}},
				Patch:  rename,
			}})
			require.NoError(t, err)
			routeConfig := table.XdsResources[resourcev3.RouteType][0].(*routev3.RouteConfiguration)
			target := routeConfig.VirtualHosts[0].Routes[0].GetRoute().GetCluster()
			require.Equal(t, "B", target)
			cluster := table.FindCluster(target)
			require.NotNil(t, cluster)
			require.Equal(t, 30*time.Second, cluster.GetConnectTimeout().AsDuration())
		})
	}
}

// A selector patch identical to an exact-name patch that runs directly
// before or after it on the same cluster is applied only once.
func TestProcessJSONPatchesWithClusterSelectorsDeduplicatesAgainstExactName(t *testing.T) {
	routeA := types.NamespacedName{Namespace: "default", Name: "route-a"}
	clusterName := selectorClusterName("default", "route-a", 0)
	remove := func(name string) *ir.JSONPatchConfig {
		return &ir.JSONPatchConfig{
			Type: resourcev3.ClusterType,
			Name: name,
			Operation: ir.JSONPatchOperation{
				Op:   ir.JSONPatchOpRemove,
				Path: new("/connect_timeout"),
			},
		}
	}
	policy := func(name string, patches ...*ir.JSONPatchConfig) *ir.EnvoyPatchPolicy {
		return &ir.EnvoyPatchPolicy{
			EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{Name: name, Namespace: "default", Status: &gwapiv1.PolicyStatus{}},
			JSONPatches:            patches,
		}
	}

	testCases := []struct {
		name     string
		policies []*ir.EnvoyPatchPolicy
	}{
		{
			name:     "exact-name patch in the first policy",
			policies: []*ir.EnvoyPatchPolicy{policy("first", remove(clusterName))},
		},
		{
			name:     "exact-name patch in a later policy",
			policies: []*ir.EnvoyPatchPolicy{policy("first"), policy("second", remove(clusterName))},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cluster := selectorTestCluster(clusterName, true)
			table := selectorTestTable(t, []*clusterv3.Cluster{cluster},
				selectorTestRoute("httproute/default/route-a/rule/0/match/0/example.com", "", "", cluster.Name))
			// A remove only succeeds once; applying it twice would fail.
			err := processJSONPatchesWithClusterSelectors(t.Context(), table, tc.policies, []*routeClusterSelector{
				{Routes: []types.NamespacedName{routeA}, Patch: remove("")},
			})
			require.NoError(t, err)
			patched := table.FindCluster(cluster.Name)
			require.NotNil(t, patched)
			require.Nil(t, patched.ConnectTimeout)
		})
	}
}

// buildSelectorBenchState builds a table with totalRoutes routes and
// backendsPerRoute generated backend clusters per route. It returns the
// table, the generated cluster names per route, and logs the candidate and
// matched cluster counts for the given selection sizes when called from a
// benchmark.
func buildSelectorBenchState(tb testing.TB, totalRoutes, backendsPerRoute int) (*xdstypes.ResourceVersionTable, []types.NamespacedName, [][]string) {
	tb.Helper()
	table := new(xdstypes.ResourceVersionTable)
	var routes []types.NamespacedName
	perRoute := make([][]string, 0, totalRoutes)
	var httpRoutes []*routev3.Route
	for i := 0; i < totalRoutes; i++ {
		routeName := fmt.Sprintf("route-%03d", i)
		key := types.NamespacedName{Namespace: "bench", Name: routeName}
		routes = append(routes, key)
		var names []string
		for j := 0; j < backendsPerRoute; j++ {
			name := selectorClusterName("bench", routeName, j)
			names = append(names, name)
			require.NoError(tb, table.AddXdsResource(resourcev3.ClusterType, selectorTestCluster(name, true)))
		}
		perRoute = append(perRoute, names)
		httpRoutes = append(httpRoutes, selectorTestRoute(fmt.Sprintf("httproute/bench/%s/rule/0/match/0/example.com", routeName), "bench", routeName, names...))
	}
	require.NoError(tb, table.AddXdsResource(resourcev3.RouteType, &routev3.RouteConfiguration{
		Name:         "listener-httproute",
		VirtualHosts: []*routev3.VirtualHost{{Name: "vh", Domains: []string{"example.com"}, Routes: httpRoutes}},
	}))
	return table, routes, perRoute
}

func matchedNames(perRoute [][]string, selected []types.NamespacedName, routes []types.NamespacedName) []string {
	selectedSet := make(map[types.NamespacedName]struct{}, len(selected))
	for _, r := range selected {
		selectedSet[r] = struct{}{}
	}
	var names []string
	for i, key := range routes {
		if _, ok := selectedSet[key]; ok {
			names = append(names, perRoute[i]...)
		}
	}
	sort.Strings(names)
	return names
}

// expandFullScanBaseline is a deliberately naive full-scan expansion used
// only as the benchmark baseline. It derives the route for a cluster by
// parsing its generated name, then rescans every route for each candidate
// cluster to check for sharing with an unselected route. It produces the
// same results as expandRouteClusterSelector for the default generated
// cluster naming used in these benchmarks.
func expandFullScanBaseline(tCtx *xdstypes.ResourceVersionTable, sel *routeClusterSelector) []*ir.JSONPatchConfig {
	selected := make(map[routeRefKey]struct{}, len(sel.Routes))
	for _, r := range sel.Routes {
		selected[httpRouteKey(r)] = struct{}{}
	}
	var names []string
	for _, resource := range tCtx.XdsResources[resourcev3.ClusterType] {
		cluster, ok := resource.(*clusterv3.Cluster)
		if !ok {
			continue
		}
		parts := strings.Split(cluster.Name, "/")
		if len(parts) < 3 || parts[0] != "httproute" {
			continue
		}
		key := httpRouteKey(types.NamespacedName{Namespace: parts[1], Name: parts[2]})
		if _, ok := selected[key]; !ok {
			continue
		}
		shared := false
		for _, rr := range tCtx.XdsResources[resourcev3.RouteType] {
			rc, ok := rr.(*routev3.RouteConfiguration)
			if !ok {
				continue
			}
			for _, vh := range rc.VirtualHosts {
				for _, route := range vh.Routes {
					other := routeConsumerIdentity(route)
					if _, isSelected := selected[other]; isSelected {
						continue
					}
					for _, cn := range routeClusterNames(route) {
						if cn == cluster.Name {
							shared = true
						}
					}
				}
			}
		}
		if !shared {
			names = append(names, cluster.Name)
		}
	}
	sort.Strings(names)
	patches := make([]*ir.JSONPatchConfig, 0, len(names))
	for _, name := range names {
		patches = append(patches, &ir.JSONPatchConfig{Type: resourcev3.ClusterType, Name: name, Operation: sel.Patch.Operation})
	}
	return patches
}

type selectorBenchCase struct {
	name             string
	totalRoutes      int
	backendsPerRoute int
	selectedRoutes   int
}

var selectorBenchCases = []selectorBenchCase{
	{name: "100Sparse", totalRoutes: 100, backendsPerRoute: 1, selectedRoutes: 1},
	{name: "100Dense", totalRoutes: 100, backendsPerRoute: 1, selectedRoutes: 50},
	{name: "1000Sparse", totalRoutes: 100, backendsPerRoute: 10, selectedRoutes: 1},
	{name: "1000Dense", totalRoutes: 100, backendsPerRoute: 10, selectedRoutes: 50},
}

var selectorBenchSink any

func BenchmarkEnvoyPatchPolicySelectorExpansion(b *testing.B) {
	for _, tc := range selectorBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			table, routes, perRoute := buildSelectorBenchState(b, tc.totalRoutes, tc.backendsPerRoute)
			selected := routes[:tc.selectedRoutes]
			sel := &routeClusterSelector{Routes: selected, Patch: connectTimeoutTemplate()}
			expect := matchedNames(perRoute, selected, routes)
			got, err := expandRouteClusterSelector(table, sel)
			require.NoError(b, err)
			require.Equal(b, expect, expandedNames(b, got))
			b.Logf("candidates=%d matched=%d", tc.totalRoutes*tc.backendsPerRoute, len(expect))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				patches, err := expandRouteClusterSelector(table, sel)
				if err != nil {
					b.Fatal(err)
				}
				selectorBenchSink = patches
			}
		})
	}
}

func BenchmarkEnvoyPatchPolicySelectorIndexBuild(b *testing.B) {
	for _, tc := range selectorBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			table, _, _ := buildSelectorBenchState(b, tc.totalRoutes, tc.backendsPerRoute)
			b.Logf("candidates=%d", tc.totalRoutes*tc.backendsPerRoute)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				selectorBenchSink = collectRouteClusterRefs(table)
			}
		})
	}
}

func BenchmarkEnvoyPatchPolicyFullScan(b *testing.B) {
	for _, tc := range selectorBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			table, routes, perRoute := buildSelectorBenchState(b, tc.totalRoutes, tc.backendsPerRoute)
			selected := routes[:tc.selectedRoutes]
			sel := &routeClusterSelector{Routes: selected, Patch: connectTimeoutTemplate()}
			expect := matchedNames(perRoute, selected, routes)
			require.Equal(b, expect, expandedNames(b, expandFullScanBaseline(table, sel)))
			b.Logf("candidates=%d matched=%d", tc.totalRoutes*tc.backendsPerRoute, len(expect))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				selectorBenchSink = expandFullScanBaseline(table, sel)
			}
		})
	}
}

func exactNameBenchPolicy(names []string) []*ir.EnvoyPatchPolicy {
	patches := make([]*ir.JSONPatchConfig, 0, len(names))
	for _, name := range names {
		patch := connectTimeoutTemplate()
		patch.Name = name
		patches = append(patches, patch)
	}
	return []*ir.EnvoyPatchPolicy{{
		EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{Name: "policy", Namespace: "bench", Status: &gwapiv1.PolicyStatus{}},
		JSONPatches:            patches,
	}}
}

func BenchmarkEnvoyPatchPolicyExactNameEndToEnd(b *testing.B) {
	for _, tc := range selectorBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			_, routes, perRoute := buildSelectorBenchState(b, tc.totalRoutes, tc.backendsPerRoute)
			selected := routes[:tc.selectedRoutes]
			names := matchedNames(perRoute, selected, routes)
			b.Logf("candidates=%d matched=%d", tc.totalRoutes*tc.backendsPerRoute, len(names))
			b.ReportAllocs()
			b.StopTimer()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				table, _, _ := buildSelectorBenchState(b, tc.totalRoutes, tc.backendsPerRoute)
				policies := exactNameBenchPolicy(names)
				b.StartTimer()
				err := processJSONPatches(b.Context(), table, policies)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkEnvoyPatchPolicySelectorEndToEnd(b *testing.B) {
	for _, tc := range selectorBenchCases {
		b.Run(tc.name, func(b *testing.B) {
			_, routes, perRoute := buildSelectorBenchState(b, tc.totalRoutes, tc.backendsPerRoute)
			selected := routes[:tc.selectedRoutes]
			names := matchedNames(perRoute, selected, routes)
			b.Logf("candidates=%d matched=%d", tc.totalRoutes*tc.backendsPerRoute, len(names))
			b.ReportAllocs()
			b.StopTimer()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				table, _, _ := buildSelectorBenchState(b, tc.totalRoutes, tc.backendsPerRoute)
				policies := exactNameBenchPolicy(nil)
				selectors := []*routeClusterSelector{{
					Routes: append([]types.NamespacedName(nil), selected...),
					Patch:  connectTimeoutTemplate(),
				}}
				b.StartTimer()
				err := processJSONPatchesWithClusterSelectors(b.Context(), table, policies, selectors)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
