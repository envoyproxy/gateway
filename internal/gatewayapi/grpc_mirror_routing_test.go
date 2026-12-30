// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"os"
	"testing"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/logging"
	xdstranslator "github.com/envoyproxy/gateway/internal/xds/translator"
)

func TestGRPCMirrorRoutingClusters(t *testing.T) {
	input, err := os.ReadFile("testdata/listener-routing-mirror.yaml")
	require.NoError(t, err)
	base, err := os.ReadFile("testdata/base/base.yaml")
	require.NoError(t, err)
	const plain = "grpcroute/default/grpc/rule/0-mirror-0"
	for _, tc := range []struct {
		name            string
		gateway, pinned egv1a1.RoutingType
		explicitParents bool
		service, dns    string
	}{
		{"service-rule", egv1a1.EndpointRoutingType, egv1a1.ServiceRoutingType, false, plain + "/routing/service", plain},
		{"endpoint-rule", egv1a1.ServiceRoutingType, egv1a1.EndpointRoutingType, false, plain, plain + "/routing/endpoint"},
		{"explicit-listener-parents", egv1a1.EndpointRoutingType, egv1a1.ServiceRoutingType, true, plain + "/routing/service", plain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resources := &resource.Resources{}
			mustUnmarshal(t, base, resources)
			mustUnmarshal(t, input, resources)
			resources.HTTPRoutes = nil
			route := resources.GRPCRoutes[0]
			rule := &route.Spec.Rules[0]
			rule.Filters = rule.Filters[:1] // RequestMirror without the fixture's FQDN host rewrite.
			rule.Name = new(gwapiv1.SectionName("pinned"))
			rule.Matches = []gwapiv1.GRPCRouteMatch{{Method: &gwapiv1.GRPCMethodMatch{Service: new("echo.Echo"), Method: new("First")}}}
			inherited := rule.DeepCopy()
			inherited.Name = nil
			inherited.Matches[0].Method.Method = new("Second")
			route.Spec.Rules = append(route.Spec.Rules, *inherited)

			listenerPolicy := resources.BackendTrafficPolicies[0]
			gatewayPolicy := listenerPolicy.DeepCopy()
			gatewayPolicy.Name = "gateway-routing"
			gatewayPolicy.Spec.TargetRefs[0].SectionName = nil
			gatewayPolicy.Spec.RoutingType = &tc.gateway
			rulePolicy := gatewayPolicy.DeepCopy()
			rulePolicy.Name = "rule-routing"
			rulePolicy.Spec.TargetRefs[0].Kind = resource.KindGRPCRoute
			rulePolicy.Spec.TargetRefs[0].Name = gwapiv1.ObjectName(route.Name)
			rulePolicy.Spec.TargetRefs[0].SectionName = rule.Name
			rulePolicy.Spec.RoutingType = &tc.pinned
			resources.BackendTrafficPolicies = []*egv1a1.BackendTrafficPolicy{gatewayPolicy, rulePolicy}
			if tc.explicitParents {
				resources.BackendTrafficPolicies = append(resources.BackendTrafficPolicies, listenerPolicy)
				route.Spec.ParentRefs[0].SectionName = new(gwapiv1.SectionName("endpoint"))
				route.Spec.ParentRefs = append(route.Spec.ParentRefs, gwapiv1.ParentReference{Name: "gateway", SectionName: new(gwapiv1.SectionName("service"))})
			} else {
				resources.Gateways[0].Spec.Listeners = resources.Gateways[0].Spec.Listeners[:1]
			}

			tr := &Translator{
				GatewayControllerName: egv1a1.GatewayControllerName,
				GatewayClassName:      "envoy-gateway-class",
				ControllerNamespace:   "envoy-gateway-system",
				Logger:                logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
			}
			result, err := tr.Translate(t.Context(), resources)
			require.NoError(t, err)
			xds := xdstranslator.Translator{Logger: tr.Logger}
			table, err := xds.Translate(t.Context(), result.XdsIR["default/gateway"])
			require.NoError(t, err)

			// Check the emitted RDS references, not just the presence of two CDS entries.
			wantPinned, wantInherited := tc.service, tc.dns
			if tc.gateway == egv1a1.ServiceRoutingType {
				wantPinned, wantInherited = tc.dns, tc.service
			}
			configs := table.XdsResources[resourcev3.RouteType]
			require.Len(t, configs, len(resources.Gateways[0].Spec.Listeners))
			for _, cfg := range configs {
				rc := cfg.(*routev3.RouteConfiguration)
				want := map[string]string{"/echo.Echo/First": wantPinned, "/echo.Echo/Second": wantInherited}
				if tc.explicitParents && rc.GetName() == "default/gateway/service" {
					want["/echo.Echo/Second"] = tc.service
				}
				got := map[string]string{}
				for _, vh := range rc.GetVirtualHosts() {
					for _, r := range vh.GetRoutes() {
						mirrors := r.GetRoute().GetRequestMirrorPolicies()
						require.Len(t, mirrors, 1)
						got[r.GetMatch().GetPath()] = mirrors[0].GetCluster()
					}
				}
				assert.Equal(t, want, got, rc.GetName())
			}

			dns := table.FindCluster(tc.dns)
			require.NotNil(t, dns, tc.dns)
			assert.Equal(t, "envoy.cluster.dns", dns.GetClusterType().GetName())
			checkMirrorHost := func(cla *endpointv3.ClusterLoadAssignment, host string) {
				t.Helper()
				require.Len(t, cla.GetEndpoints(), 1)
				require.Len(t, cla.GetEndpoints()[0].GetLbEndpoints(), 1)
				assert.Equal(t, host, cla.GetEndpoints()[0].GetLbEndpoints()[0].GetEndpoint().GetAddress().GetSocketAddress().GetAddress())
			}
			service := table.FindCluster(tc.service)
			require.NotNil(t, service, tc.service)
			assert.Equal(t, clusterv3.Cluster_EDS, service.GetType())
			checkMirrorHost(dns.GetLoadAssignment(), "mirror.example.com")
			var assignment *endpointv3.ClusterLoadAssignment
			for _, res := range table.XdsResources[resourcev3.EndpointType] {
				cla := res.(*endpointv3.ClusterLoadAssignment)
				if cla.GetClusterName() == service.GetEdsClusterConfig().GetServiceName() {
					assignment = cla
					break
				}
			}
			checkMirrorHost(assignment, "10.96.0.2")
		})
	}
}
