// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"fmt"
	"testing"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"

	"github.com/envoyproxy/gateway/internal/ir"
)

// zeroWeightTestSetting renders the i-th destination setting of route-dest.
func zeroWeightTestSetting(i, weight int, priority string) string {
	return fmt.Sprintf(`
      - name: route-dest/backend/%d
        weight: %d%s
        endpoints:
        - host: "10.0.0.%d"
          port: 8080`, i, weight, priority, i+1)
}

// translateZeroWeightRoute translates one HTTP route with the given destination settings, and
// returns the names of its clusters and the clusters (with weights) its route action uses.
func translateZeroWeightRoute(t *testing.T, settings ...string) (clusters map[string]bool, routed map[string]uint32) {
	t.Helper()
	in := `
http:
- name: listener
  address: "::"
  port: 10080
  hostnames: ["*"]
  routes:
  - name: route
    hostname: "*"
    destination:
      name: route-dest
      settings:`
	for _, s := range settings {
		in += s
	}
	x := &ir.Xds{}
	require.NoError(t, yaml.Unmarshal([]byte(in), x, yaml.DisallowUnknownFields))

	tCtx, err := (&Translator{ControllerNamespace: "envoy-gateway-system"}).Translate(t.Context(), x)
	require.NoError(t, err)

	clusters = map[string]bool{}
	for _, r := range tCtx.XdsResources[resourcev3.ClusterType] {
		clusters[r.(*clusterv3.Cluster).Name] = true
	}
	routed = map[string]uint32{}
	action := tCtx.XdsResources[resourcev3.RouteType][0].(*routev3.RouteConfiguration).VirtualHosts[0].Routes[0].GetRoute()
	if wc := action.GetWeightedClusters(); wc != nil {
		for _, c := range wc.Clusters {
			routed[c.Name] = c.Weight.GetValue()
		}
	} else {
		routed[action.GetCluster()] = 0
	}
	return clusters, routed
}

// Raising a zero weight must not move traffic to a cluster that did not exist before the raise,
// or the canary cold-starts exactly when it first gets traffic.
func TestZeroWeightRampKeepsTrafficClusters(t *testing.T) {
	before, _ := translateZeroWeightRoute(t, zeroWeightTestSetting(0, 100, ""), zeroWeightTestSetting(1, 0, ""))
	_, after := translateZeroWeightRoute(t, zeroWeightTestSetting(0, 90, ""), zeroWeightTestSetting(1, 10, ""))
	for name := range after {
		require.True(t, before[name], "cluster %q gets traffic at 90/10 but did not exist at 100/0 (clusters: %v)", name, before)
	}
}

// A zero-weight canary must not split nonzero priority backends into separate weighted clusters:
// priority failover only works between the localities of one cluster.
func TestZeroWeightKeepsPriorityBackendsInOneCluster(t *testing.T) {
	_, routed := translateZeroWeightRoute(t,
		zeroWeightTestSetting(0, 50, "\n        priority: 0"),
		zeroWeightTestSetting(1, 50, "\n        priority: 1"),
		zeroWeightTestSetting(2, 0, ""))
	require.Equal(t, map[string]uint32{"route-dest": 100, "route-dest/backend/2": 0}, routed)
}

// A zero-weight IPv6 Service must not make the traffic-bearing FQDN cluster resolve IPv6 only.
func TestZeroWeightSettingDoesNotSetTrafficIPFamily(t *testing.T) {
	in := `
http:
- name: listener
  address: "::"
  port: 10080
  hostnames: ["*"]
  routes:
  - name: route
    hostname: "*"
    destination:
      name: route-dest
      settings:
      - name: route-dest/backend/0
        weight: 100
        addressType: FQDN
        endpoints:
        - host: "backend.example.com"
          port: 8080
      - name: route-dest/backend/1
        weight: 0
        addressType: IP
        ipFamily: IPv6
        endpoints:
        - host: "2001:db8::1"
          port: 8080`
	x := &ir.Xds{}
	require.NoError(t, yaml.Unmarshal([]byte(in), x, yaml.DisallowUnknownFields))
	tCtx, err := (&Translator{ControllerNamespace: "envoy-gateway-system"}).Translate(t.Context(), x)
	require.NoError(t, err)

	found := false
	for _, r := range tCtx.XdsResources[resourcev3.ClusterType] {
		if c := r.(*clusterv3.Cluster); c.Name == "route-dest" {
			found = true
			require.NotEqual(t, clusterv3.Cluster_V6_ONLY, c.DnsLookupFamily)
		}
	}
	require.True(t, found, "cluster route-dest not found")
}
