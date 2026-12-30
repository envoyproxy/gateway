// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/endpoint"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestBackendPriorityIneffectiveWithRoutingName(t *testing.T) {
	for _, tc := range []struct {
		namespace, name string
	}{
		{namespace: "default", name: "routing"},
		{namespace: "routing", name: "route"},
	} {
		for _, suffix := range []string{"", "/routing/service", "/routing/endpoint"} {
			t.Run(tc.namespace+"/"+tc.name+"/rule/0"+suffix, func(t *testing.T) {
				parent := gwapiv1.ParentReference{Name: "gateway"}
				metadata := metav1.ObjectMeta{Namespace: tc.namespace, Name: tc.name}
				httpRoute := &HTTPRouteContext{HTTPRoute: &gwapiv1.HTTPRoute{ObjectMeta: metadata}}
				grpcRoute := &GRPCRouteContext{GRPCRoute: &gwapiv1.GRPCRoute{ObjectMeta: metadata}}
				httpRoute.Spec.ParentRefs = []gwapiv1.ParentReference{parent}
				grpcRoute.Spec.ParentRefs = []gwapiv1.ParentReference{parent}
				listener := &ListenerContext{
					Listener: &gwapiv1.Listener{Name: "listener"},
					gateway: &GatewayContext{Gateway: &gwapiv1.Gateway{
						ObjectMeta: metav1.ObjectMeta{Namespace: tc.namespace, Name: "gateway"},
					}},
				}
				irListener := &ir.HTTPListener{CoreListenerDetails: ir.CoreListenerDetails{Name: irListenerName(listener)}}
				for _, route := range []RouteContext{httpRoute, grpcRoute} {
					GetRouteParentContext(route, parent, egv1a1.GatewayControllerName).SetListeners(listener)
					irListener.Routes = append(irListener.Routes, &ir.HTTPRoute{
						Metadata: &ir.ResourceMetadata{Kind: string(route.GetRouteType()), Namespace: tc.namespace, Name: tc.name},
						Destination: &ir.RouteDestination{
							Name: irRouteDestinationName(route, 0) + suffix,
							// The FQDN and IP destinations must use different clusters, so priority is ineffective.
							Settings: []*ir.DestinationSetting{
								{AddressType: new(ir.FQDN), Endpoints: []*ir.DestinationEndpoint{{Host: "backend.example.com", Port: 80}}},
								{AddressType: new(ir.IP), Endpoints: []*ir.DestinationEndpoint{{Host: "10.0.0.1", Port: 80}}, Priority: new(uint32(1))},
							},
						},
					})
				}

				translator := &Translator{}
				translator.checkIneffectiveBackendPriority([]*HTTPRouteContext{httpRoute}, []*GRPCRouteContext{grpcRoute},
					resource.XdsIRMap{"gateway": {HTTP: []*ir.HTTPListener{irListener}}})
				for _, route := range []RouteContext{httpRoute, grpcRoute} {
					condition := meta.FindStatusCondition(route.GetRouteStatus().Parents[0].Conditions, string(status.RouteConditionBackendPriorityIneffective))
					if assert.NotNil(t, condition, "%s should report ineffective priority", route.GetRouteType()) {
						assert.Equal(t, metav1.ConditionTrue, condition.Status)
						assert.Contains(t, condition.Message, "rule 0")
					}
				}
			})
		}
	}
}

func TestRequestMirrorAcceptanceAcrossRoutingGroups(t *testing.T) {
	input, err := os.ReadFile("testdata/listener-routing-mirror.yaml")
	require.NoError(t, err)
	base, err := os.ReadFile("testdata/base/base.yaml")
	require.NoError(t, err)
	for _, kind := range []string{"HTTPRoute", "GRPCRoute"} {
		for _, scenario := range []string{"mixed", "all-rejected", "single-group"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				resources := &resource.Resources{}
				mustUnmarshal(t, base, resources)
				mustUnmarshal(t, input, resources)
				if kind == "HTTPRoute" {
					resources.GRPCRoutes = nil
				} else {
					resources.HTTPRoutes = nil
				}
				switch scenario {
				case "all-rejected":
					// Both routing groups now resolve the mirror to an IP.
					resources.EndpointSlices[1].AddressType = discoveryv1.AddressTypeIPv4
					resources.EndpointSlices[1].Endpoints[0].Addresses = []string{"10.0.0.2"}
				case "single-group":
					resources.Gateways[0].Spec.Listeners = resources.Gateways[0].Spec.Listeners[1:]
				}
				translator := &Translator{
					GatewayControllerName: egv1a1.GatewayControllerName,
					GatewayClassName:      "envoy-gateway-class",
					ControllerNamespace:   "envoy-gateway-system",
					Logger:                logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				}
				result, err := translator.Translate(context.Background(), resources)
				require.NoError(t, err)
				var parents []gwapiv1.RouteParentStatus
				if kind == "HTTPRoute" {
					require.Len(t, result.HTTPRoutes, 1)
					parents = result.HTTPRoutes[0].Status.Parents
				} else {
					require.Len(t, result.GRPCRoutes, 1)
					parents = result.GRPCRoutes[0].Status.Parents
				}
				require.Len(t, parents, 1)
				conditions := parents[0].Conditions
				accepted := meta.FindStatusCondition(conditions, string(gwapiv1.RouteConditionAccepted))
				require.NotNil(t, accepted)
				partial := meta.FindStatusCondition(conditions, string(gwapiv1.RouteConditionPartiallyInvalid))

				xds := result.XdsIR["default/gateway"]
				require.NotNil(t, xds)
				service := xds.GetHTTPListener("default/gateway/service")
				require.NotNil(t, service)
				endpoint := xds.GetHTTPListener("default/gateway/endpoint")
				if scenario == "mixed" {
					assert.Equal(t, metav1.ConditionTrue, accepted.Status)
					require.NotNil(t, endpoint)
					if assert.Len(t, endpoint.Routes, 1) {
						route := endpoint.Routes[0]
						assert.Nil(t, route.DirectResponse)
						assert.NotNil(t, route.Destination)
						require.Len(t, route.Mirrors, 1)
						assert.Equal(t, new("mirror.example.com"), route.Mirrors[0].HostRewrite)
					}
					if assert.NotNil(t, partial) {
						assert.Equal(t, metav1.ConditionTrue, partial.Status)
						assert.Contains(t, partial.Message, "Rejected Rule(s) [0] on one or more listeners")
						assert.Contains(t, partial.Message, "must resolve to an FQDN endpoint")
					}
				} else {
					assert.Equal(t, metav1.ConditionFalse, accepted.Status)
					assert.Equal(t, string(gwapiv1.RouteReasonUnsupportedValue), accepted.Reason)
					assert.Contains(t, accepted.Message, "must resolve to an FQDN endpoint")
					assert.Nil(t, partial)
				}

				// A rejected translation must not forward traffic. HTTP installs its existing
				// error response, and gRPC skips fanout entirely if the parent is rejected.
				for _, listener := range []*ir.HTTPListener{service, endpoint} {
					if listener == nil || (listener == endpoint && scenario == "mixed") {
						continue
					}
					if kind == "GRPCRoute" && scenario != "mixed" {
						assert.Empty(t, listener.Routes)
					} else if assert.Len(t, listener.Routes, 1) {
						assert.Nil(t, listener.Routes[0].Destination)
						require.NotNil(t, listener.Routes[0].DirectResponse)
						assert.Equal(t, new(uint32(500)), listener.Routes[0].DirectResponse.StatusCode)
					}
				}
			})
		}
	}
}

func TestRequestMirrorRuleRouting(t *testing.T) {
	input, err := os.ReadFile("testdata/listener-routing-mirror.yaml")
	require.NoError(t, err)
	base, err := os.ReadFile("testdata/base/base.yaml")
	require.NoError(t, err)

	for _, kind := range []gwapiv1.Kind{resource.KindHTTPRoute, resource.KindGRPCRoute} {
		for _, scenario := range []string{"pinned", "pinned-second-rule", "inherited"} {
			t.Run(string(kind)+"/"+scenario, func(t *testing.T) {
				resources := &resource.Resources{}
				mustUnmarshal(t, base, resources)
				mustUnmarshal(t, input, resources)
				ruleName := new(gwapiv1.SectionName("mirrored"))
				var routeName string
				var ruleIdx int
				if kind == resource.KindHTTPRoute {
					resources.GRPCRoutes = nil
					route := resources.HTTPRoutes[0]
					routeName = route.Name
					route.Spec.Rules[0].Name = ruleName
					if scenario == "pinned-second-rule" {
						first := gwapiv1.HTTPRouteRule{
							Matches:     []gwapiv1.HTTPRouteMatch{{Path: &gwapiv1.HTTPPathMatch{Value: new("/other")}}},
							BackendRefs: route.Spec.Rules[0].BackendRefs,
						}
						route.Spec.Rules = append([]gwapiv1.HTTPRouteRule{first}, route.Spec.Rules...)
						ruleIdx = 1
					}
				} else {
					resources.HTTPRoutes = nil
					route := resources.GRPCRoutes[0]
					routeName = route.Name
					route.Spec.Rules[0].Name = ruleName
					if scenario == "pinned-second-rule" {
						first := gwapiv1.GRPCRouteRule{
							Matches:     []gwapiv1.GRPCRouteMatch{{Method: &gwapiv1.GRPCMethodMatch{Service: new("other.Service")}}},
							BackendRefs: route.Spec.Rules[0].BackendRefs,
						}
						route.Spec.Rules = append([]gwapiv1.GRPCRouteRule{first}, route.Spec.Rules...)
						ruleIdx = 1
					}
				}

				if scenario == "inherited" {
					// The Service listener resolves the mirror to an IP; don't require an FQDN host rewrite here.
					resources.HTTPRouteFilters[0].Spec.RequestMirror = nil
				} else {
					resources.BackendTrafficPolicies = append(resources.BackendTrafficPolicies, &egv1a1.BackendTrafficPolicy{
						ObjectMeta: metav1.ObjectMeta{Name: "rule-routing", Namespace: "default"},
						Spec: egv1a1.BackendTrafficPolicySpec{
							PolicyTargetReferences: egv1a1.PolicyTargetReferences{
								TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
									LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
										Group: gwapiv1.GroupName,
										Kind:  kind,
										Name:  gwapiv1.ObjectName(routeName),
									},
									SectionName: ruleName,
								}},
							},
							RoutingType: new(egv1a1.EndpointRoutingType),
						},
					})
				}

				translator := &Translator{
					GatewayControllerName: egv1a1.GatewayControllerName,
					GatewayClassName:      "envoy-gateway-class",
					ControllerNamespace:   "envoy-gateway-system",
					Logger:                logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
				}
				result, err := translator.Translate(t.Context(), resources)
				require.NoError(t, err)
				var parents []gwapiv1.RouteParentStatus
				prefix := "httproute/default/http"
				mirrorIdx := ruleIdx
				if kind == resource.KindHTTPRoute {
					parents = result.HTTPRoutes[0].Status.Parents
				} else {
					parents = result.GRPCRoutes[0].Status.Parents
					prefix = "grpcroute/default/grpc"
					mirrorIdx = 0 // Preserve the legacy gRPC mirror name even for later rules.
				}
				require.Len(t, parents, 1)
				conditions := parents[0].Conditions
				assert.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionAccepted)), "%v", conditions)
				assert.Nil(t, meta.FindStatusCondition(conditions, string(gwapiv1.RouteConditionPartiallyInvalid)))

				xds := result.XdsIR["default/gateway"]
				require.NotNil(t, xds)
				for _, listenerName := range []string{"endpoint", "service"} {
					t.Run(listenerName, func(t *testing.T) {
						listener := xds.GetHTTPListener("default/gateway/" + listenerName)
						require.NotNil(t, listener)
						var mirrored *ir.HTTPRoute
						for _, route := range listener.Routes {
							if route.Metadata.SectionName == string(*ruleName) {
								mirrored = route
								break
							}
						}
						require.NotNil(t, mirrored)
						require.Nil(t, mirrored.DirectResponse)
						require.NotNil(t, mirrored.Destination)
						require.Len(t, mirrored.Mirrors, 1)
						mirror := mirrored.Mirrors[0]
						suffix, primaryHost, mirrorHost := "", "10.0.0.1", "mirror.example.com"
						if scenario == "inherited" && listenerName == "service" {
							suffix, primaryHost, mirrorHost = "/routing/service", "10.96.0.1", "10.96.0.2"
						}
						if scenario != "inherited" {
							assert.Equal(t, new(mirrorHost), mirror.HostRewrite)
						}
						assert.Equal(t, fmt.Sprintf("%s/rule/%d%s", prefix, ruleIdx, suffix), mirrored.Destination.Name)
						assert.Equal(t, fmt.Sprintf("%s/rule/%d-mirror-0%s", prefix, mirrorIdx, suffix), mirror.Destination.Name)
						for _, dest := range []*ir.RouteDestination{mirrored.Destination, mirror.Destination} {
							require.Len(t, dest.Settings, 1)
							require.Len(t, dest.Settings[0].Endpoints, 1)
						}
						assert.Equal(t, primaryHost, mirrored.Destination.Settings[0].Endpoints[0].Host)
						assert.Equal(t, mirrorHost, mirror.Destination.Settings[0].Endpoints[0].Host)
					})
				}
			})
		}
	}
}

func TestNotReadyListenerIgnoredInRoutingGroups(t *testing.T) {
	input, err := os.ReadFile("testdata/listener-routing-mirror.yaml")
	require.NoError(t, err)
	base, err := os.ReadFile("testdata/base/base.yaml")
	require.NoError(t, err)

	newTranslator := func() *Translator {
		return &Translator{
			GatewayControllerName: egv1a1.GatewayControllerName,
			GatewayClassName:      "envoy-gateway-class",
			ControllerNamespace:   "envoy-gateway-system",
			Logger:                logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		}
	}
	loadMirrorResources := func(t *testing.T) *resource.Resources {
		t.Helper()
		resources := &resource.Resources{}
		mustUnmarshal(t, base, resources)
		mustUnmarshal(t, input, resources)
		return resources
	}
	makeNotReadyTLS := func(listener *gwapiv1.Listener, protocol gwapiv1.ProtocolType, port gwapiv1.PortNumber) {
		listener.Protocol = protocol
		listener.Port = port
		listener.TLS = &gwapiv1.ListenerTLSConfig{
			Mode: new(gwapiv1.TLSModeTerminate),
			CertificateRefs: []gwapiv1.SecretObjectReference{{
				Name: "missing-cert",
			}},
		}
	}
	assertListenerReadiness := func(t *testing.T, gw *gwapiv1.Gateway, name gwapiv1.SectionName, wantReady bool, wantAttached int32) {
		t.Helper()
		for i := range gw.Status.Listeners {
			ls := &gw.Status.Listeners[i]
			if ls.Name != name {
				continue
			}
			programmed := meta.FindStatusCondition(ls.Conditions, string(gwapiv1.ListenerConditionProgrammed))
			require.NotNil(t, programmed, "listener %s missing Programmed condition", name)
			if wantReady {
				assert.Equal(t, metav1.ConditionTrue, programmed.Status, "listener %s should be ready", name)
			} else {
				assert.Equal(t, metav1.ConditionFalse, programmed.Status, "listener %s should not be ready", name)
			}
			assert.Equal(t, wantAttached, ls.AttachedRoutes, "listener %s attached routes", name)
			return
		}
		t.Fatalf("listener %s not found in gateway status", name)
	}

	t.Run("HTTPRoute/not-ready-endpoint-listener-no-backends-available", func(t *testing.T) {
		resources := loadMirrorResources(t)
		resources.GRPCRoutes = nil
		resources.HTTPRoutes[0].Spec.Rules[0].Filters = nil
		// Remove EndpointSlices so Endpoint routing would report BackendsAvailable=False,
		// while Service routing uses ClusterIP and remains healthy.
		resources.EndpointSlices = nil
		makeNotReadyTLS(&resources.Gateways[0].Spec.Listeners[0], gwapiv1.HTTPSProtocolType, 8443)

		result, err := newTranslator().Translate(t.Context(), resources)
		require.NoError(t, err)
		require.Len(t, result.Gateways, 1)
		assertListenerReadiness(t, result.Gateways[0], "endpoint", false, 1)
		assertListenerReadiness(t, result.Gateways[0], "service", true, 1)

		require.Len(t, result.HTTPRoutes, 1)
		require.Len(t, result.HTTPRoutes[0].Status.Parents, 1)
		conditions := result.HTTPRoutes[0].Status.Parents[0].Conditions
		assert.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionAccepted)), "%v", conditions)
		assert.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionResolvedRefs)), "%v", conditions)
		assert.Nil(t, meta.FindStatusCondition(conditions, string(status.RouteConditionBackendsAvailable)))

		xds := result.XdsIR["default/gateway"]
		require.NotNil(t, xds)
		assert.Nil(t, xds.GetHTTPListener("default/gateway/endpoint"))
		service := xds.GetHTTPListener("default/gateway/service")
		require.NotNil(t, service)
		require.Len(t, service.Routes, 1)
		require.NotNil(t, service.Routes[0].Destination)
		require.Len(t, service.Routes[0].Destination.Settings, 1)
		require.Len(t, service.Routes[0].Destination.Settings[0].Endpoints, 1)
		assert.Equal(t, "10.96.0.1", service.Routes[0].Destination.Settings[0].Endpoints[0].Host)
	})

	for _, kind := range []gwapiv1.Kind{resource.KindHTTPRoute, resource.KindGRPCRoute} {
		t.Run(string(kind)+"/not-ready-endpoint-listener-does-not-hide-rejection", func(t *testing.T) {
			resources := loadMirrorResources(t)
			if kind == resource.KindHTTPRoute {
				resources.GRPCRoutes = nil
			} else {
				resources.HTTPRoutes = nil
			}
			// Ready listener uses Service routing (rejects FQDN mirror host rewrite);
			// not-ready listener uses Endpoint routing (would accept it).
			makeNotReadyTLS(&resources.Gateways[0].Spec.Listeners[0], gwapiv1.HTTPSProtocolType, 8443)

			result, err := newTranslator().Translate(t.Context(), resources)
			require.NoError(t, err)
			require.Len(t, result.Gateways, 1)
			wantAttached := int32(1)
			if kind == resource.KindGRPCRoute {
				// Rejected GRPCRoutes skip listener fanout entirely.
				wantAttached = 0
			}
			assertListenerReadiness(t, result.Gateways[0], "endpoint", false, wantAttached)
			assertListenerReadiness(t, result.Gateways[0], "service", true, wantAttached)

			var parents []gwapiv1.RouteParentStatus
			if kind == resource.KindHTTPRoute {
				require.Len(t, result.HTTPRoutes, 1)
				parents = result.HTTPRoutes[0].Status.Parents
			} else {
				require.Len(t, result.GRPCRoutes, 1)
				parents = result.GRPCRoutes[0].Status.Parents
			}
			require.Len(t, parents, 1)
			conditions := parents[0].Conditions
			accepted := meta.FindStatusCondition(conditions, string(gwapiv1.RouteConditionAccepted))
			require.NotNil(t, accepted)
			assert.Equal(t, metav1.ConditionFalse, accepted.Status)
			assert.Equal(t, string(gwapiv1.RouteReasonUnsupportedValue), accepted.Reason)
			assert.Contains(t, accepted.Message, "must resolve to an FQDN endpoint")
			assert.Nil(t, meta.FindStatusCondition(conditions, string(gwapiv1.RouteConditionPartiallyInvalid)))

			xds := result.XdsIR["default/gateway"]
			require.NotNil(t, xds)
			assert.Nil(t, xds.GetHTTPListener("default/gateway/endpoint"))
			service := xds.GetHTTPListener("default/gateway/service")
			require.NotNil(t, service)
			if kind == resource.KindGRPCRoute {
				assert.Empty(t, service.Routes)
			} else if assert.Len(t, service.Routes, 1) {
				assert.Nil(t, service.Routes[0].Destination)
				require.NotNil(t, service.Routes[0].DirectResponse)
				assert.Equal(t, new(uint32(500)), service.Routes[0].DirectResponse.StatusCode)
			}
		})

		t.Run(string(kind)+"/not-ready-service-listener-does-not-pollute-acceptance", func(t *testing.T) {
			resources := loadMirrorResources(t)
			if kind == resource.KindHTTPRoute {
				resources.GRPCRoutes = nil
			} else {
				resources.HTTPRoutes = nil
			}
			// Ready listener uses Endpoint routing (accepts FQDN mirror host rewrite);
			// not-ready listener uses Service routing (would reject it).
			makeNotReadyTLS(&resources.Gateways[0].Spec.Listeners[1], gwapiv1.HTTPSProtocolType, 8443)

			result, err := newTranslator().Translate(t.Context(), resources)
			require.NoError(t, err)
			require.Len(t, result.Gateways, 1)
			assertListenerReadiness(t, result.Gateways[0], "endpoint", true, 1)
			assertListenerReadiness(t, result.Gateways[0], "service", false, 1)

			var parents []gwapiv1.RouteParentStatus
			if kind == resource.KindHTTPRoute {
				require.Len(t, result.HTTPRoutes, 1)
				parents = result.HTTPRoutes[0].Status.Parents
			} else {
				require.Len(t, result.GRPCRoutes, 1)
				parents = result.GRPCRoutes[0].Status.Parents
			}
			require.Len(t, parents, 1)
			conditions := parents[0].Conditions
			assert.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionAccepted)), "%v", conditions)
			assert.Nil(t, meta.FindStatusCondition(conditions, string(gwapiv1.RouteConditionPartiallyInvalid)))

			xds := result.XdsIR["default/gateway"]
			require.NotNil(t, xds)
			assert.Nil(t, xds.GetHTTPListener("default/gateway/service"))
			ep := xds.GetHTTPListener("default/gateway/endpoint")
			require.NotNil(t, ep)
			require.Len(t, ep.Routes, 1)
			assert.Nil(t, ep.Routes[0].DirectResponse)
			assert.NotNil(t, ep.Routes[0].Destination)
			require.Len(t, ep.Routes[0].Mirrors, 1)
			assert.Equal(t, new("mirror.example.com"), ep.Routes[0].Mirrors[0].HostRewrite)
		})
	}

	t.Run("TCPRoute/not-ready-endpoint-listener-no-backends-available", func(t *testing.T) {
		resources := loadMirrorResources(t)
		resources.HTTPRoutes = nil
		resources.GRPCRoutes = nil
		resources.EndpointSlices = nil
		makeNotReadyTLS(&resources.Gateways[0].Spec.Listeners[0], gwapiv1.TLSProtocolType, 8443)
		resources.Gateways[0].Spec.Listeners[1].Protocol = gwapiv1.TCPProtocolType
		resources.TCPRoutes = []*gwapiv1.TCPRoute{{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "tcp"},
			Spec: gwapiv1.TCPRouteSpec{
				CommonRouteSpec: gwapiv1.CommonRouteSpec{
					ParentRefs: []gwapiv1.ParentReference{{Name: "gateway"}},
				},
				Rules: []gwapiv1.TCPRouteRule{{
					BackendRefs: []gwapiv1.BackendRef{{
						BackendObjectReference: gwapiv1.BackendObjectReference{
							Name: "upstream",
							Port: new(gwapiv1.PortNumber(8080)),
						},
					}},
				}},
			},
		}}

		result, err := newTranslator().Translate(t.Context(), resources)
		require.NoError(t, err)
		require.Len(t, result.Gateways, 1)
		assertListenerReadiness(t, result.Gateways[0], "endpoint", false, 1)
		assertListenerReadiness(t, result.Gateways[0], "service", true, 1)

		require.Len(t, result.TCPRoutes, 1)
		require.Len(t, result.TCPRoutes[0].Status.Parents, 1)
		conditions := result.TCPRoutes[0].Status.Parents[0].Conditions
		assert.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionAccepted)), "%v", conditions)
		assert.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionResolvedRefs)), "%v", conditions)
		assert.Nil(t, meta.FindStatusCondition(conditions, string(status.RouteConditionBackendsAvailable)))

		xds := result.XdsIR["default/gateway"]
		require.NotNil(t, xds)
		assert.Nil(t, xds.GetTCPListener("default/gateway/endpoint"))
		service := xds.GetTCPListener("default/gateway/service")
		require.NotNil(t, service)
		require.Len(t, service.Routes, 1)
		require.NotNil(t, service.Routes[0].Destination)
		require.Len(t, service.Routes[0].Destination.Settings, 1)
		require.Len(t, service.Routes[0].Destination.Settings[0].Endpoints, 1)
		assert.Equal(t, "10.96.0.1", service.Routes[0].Destination.Settings[0].Endpoints[0].Host)
	})

	t.Run("HTTPRoute/all-listeners-not-ready-still-validates-parent-refs", func(t *testing.T) {
		resources := loadMirrorResources(t)
		resources.GRPCRoutes = nil
		resources.HTTPRoutes[0].Spec.Rules[0].Filters = nil
		resources.HTTPRoutes[0].Spec.Rules[0].BackendRefs[0].Name = "missing-backend"
		makeNotReadyTLS(&resources.Gateways[0].Spec.Listeners[0], gwapiv1.HTTPSProtocolType, 8443)
		makeNotReadyTLS(&resources.Gateways[0].Spec.Listeners[1], gwapiv1.HTTPSProtocolType, 8444)

		result, err := newTranslator().Translate(t.Context(), resources)
		require.NoError(t, err)
		require.Len(t, result.Gateways, 1)
		assertListenerReadiness(t, result.Gateways[0], "endpoint", false, 1)
		assertListenerReadiness(t, result.Gateways[0], "service", false, 1)

		require.Len(t, result.HTTPRoutes, 1)
		require.Len(t, result.HTTPRoutes[0].Status.Parents, 1)
		conditions := result.HTTPRoutes[0].Status.Parents[0].Conditions
		assert.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionAccepted)), "%v", conditions)
		resolved := meta.FindStatusCondition(conditions, string(gwapiv1.RouteConditionResolvedRefs))
		require.NotNil(t, resolved)
		assert.Equal(t, metav1.ConditionFalse, resolved.Status)
		assert.Equal(t, string(gwapiv1.RouteReasonBackendNotFound), resolved.Reason)

		xds := result.XdsIR["default/gateway"]
		require.NotNil(t, xds)
		assert.Empty(t, xds.HTTP)
	})
}

func TestAppProtocolToIRAppProtocol(t *testing.T) {
	tests := []struct {
		name            string
		appProtocol     string
		defaultProtocol ir.AppProtocol
		want            ir.AppProtocol
		wantForceHTTP1  bool
	}{
		{
			name:            "h2c service convention",
			appProtocol:     "kubernetes.io/h2c",
			defaultProtocol: ir.HTTP,
			want:            ir.HTTP2,
		},
		{
			name:            "h2c backend convention",
			appProtocol:     "gateway.envoyproxy.io/h2c",
			defaultProtocol: ir.HTTP,
			want:            ir.HTTP2,
		},
		{
			name:            "ws service convention",
			appProtocol:     "kubernetes.io/ws",
			defaultProtocol: ir.HTTP,
			want:            ir.HTTP,
			wantForceHTTP1:  true,
		},
		{
			name:            "wss service convention",
			appProtocol:     "kubernetes.io/wss",
			defaultProtocol: ir.HTTP,
			want:            ir.HTTP,
			wantForceHTTP1:  true,
		},
		{
			name:            "ws backend convention",
			appProtocol:     "gateway.envoyproxy.io/ws",
			defaultProtocol: ir.HTTP,
			want:            ir.HTTP,
			wantForceHTTP1:  true,
		},
		{
			name:            "wss backend convention",
			appProtocol:     "gateway.envoyproxy.io/wss",
			defaultProtocol: ir.HTTP,
			want:            ir.HTTP,
			wantForceHTTP1:  true,
		},
		{
			name:            "grpc",
			appProtocol:     "grpc",
			defaultProtocol: ir.HTTP,
			want:            ir.GRPC,
		},
		{
			name:            "unknown",
			appProtocol:     "example.com/custom",
			defaultProtocol: ir.HTTP,
			want:            ir.HTTP,
		},
		{
			// appProtocol must not refine the protocol of non-HTTP (L4) routes.
			name:            "h2c ignored on non-HTTP route",
			appProtocol:     "kubernetes.io/h2c",
			defaultProtocol: ir.TCP,
			want:            ir.TCP,
		},
		{
			name:            "grpc ignored on non-HTTP route",
			appProtocol:     "grpc",
			defaultProtocol: ir.TCP,
			want:            ir.TCP,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			protocol := resolveBackendProtocol(tt.appProtocol, tt.defaultProtocol)
			require.Equal(t, tt.want, protocol)
			ap := tt.appProtocol
			require.Equal(t, tt.wantForceHTTP1, shouldForceHTTP1Upstream(protocol, &ap))
		})
	}
}

func TestGetIREndpointsFromEndpointSlices(t *testing.T) {
	tests := []struct {
		name              string
		endpointSlices    []*discoveryv1.EndpointSlice
		portName          string
		portProtocol      corev1.Protocol
		expectedEndpoints []*ir.DestinationEndpoint
		expectedAddrType  ir.DestinationAddressType
	}{
		{
			name: "All IP endpoints",
			endpointSlices: []*discoveryv1.EndpointSlice{
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice1"},
					AddressType: discoveryv1.AddressTypeIPv4,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"192.0.2.1"}},
						{Addresses: []string{"192.0.2.2"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice2"},
					AddressType: discoveryv1.AddressTypeIPv6,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"2001:db8::1"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
			},
			portName:     "http",
			portProtocol: corev1.ProtocolTCP,
			expectedEndpoints: []*ir.DestinationEndpoint{
				{Host: "192.0.2.1", Port: 80, Draining: false},
				{Host: "192.0.2.2", Port: 80, Draining: false},
				{Host: "2001:db8::1", Port: 80, Draining: false},
			},
			expectedAddrType: ir.IP,
		},
		{
			name: "Mixed IP and FQDN endpoints",
			endpointSlices: []*discoveryv1.EndpointSlice{
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice1"},
					AddressType: discoveryv1.AddressTypeIPv4,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"192.0.2.1"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice2"},
					AddressType: discoveryv1.AddressTypeFQDN,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"example.com"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
			},
			portName:     "http",
			portProtocol: corev1.ProtocolTCP,
			expectedEndpoints: []*ir.DestinationEndpoint{
				{Host: "192.0.2.1", Port: 80, Draining: false},
				{Host: "example.com", Port: 80, Draining: false},
			},
			expectedAddrType: ir.MIXED,
		},
		{
			name: "Dual-stack IP endpoints",
			endpointSlices: []*discoveryv1.EndpointSlice{
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice1-ipv4"},
					AddressType: discoveryv1.AddressTypeIPv4,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"192.0.2.1"}},
						{Addresses: []string{"192.0.2.2"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice2-ipv6"},
					AddressType: discoveryv1.AddressTypeIPv6,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"2001:db8::1"}},
						{Addresses: []string{"2001:db8::2"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
			},
			portName:     "http",
			portProtocol: corev1.ProtocolTCP,
			expectedEndpoints: []*ir.DestinationEndpoint{
				{Host: "192.0.2.1", Port: 80, Draining: false},
				{Host: "192.0.2.2", Port: 80, Draining: false},
				{Host: "2001:db8::1", Port: 80, Draining: false},
				{Host: "2001:db8::2", Port: 80, Draining: false},
			},
			expectedAddrType: ir.IP,
		},
		{
			name: "Dual-stack with FQDN",
			endpointSlices: []*discoveryv1.EndpointSlice{
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice1-ipv4"},
					AddressType: discoveryv1.AddressTypeIPv4,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"192.0.2.1"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice2-ipv6"},
					AddressType: discoveryv1.AddressTypeIPv6,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"2001:db8::1"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice3-fqdn"},
					AddressType: discoveryv1.AddressTypeFQDN,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"example.com"}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
			},
			portName:     "http",
			portProtocol: corev1.ProtocolTCP,
			expectedEndpoints: []*ir.DestinationEndpoint{
				{Host: "192.0.2.1", Port: 80, Draining: false},
				{Host: "2001:db8::1", Port: 80, Draining: false},
				{Host: "example.com", Port: 80, Draining: false},
			},
			expectedAddrType: ir.MIXED,
		},
		{
			name: "Keep non-serving or terminating as draining",
			endpointSlices: []*discoveryv1.EndpointSlice{
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice1"},
					AddressType: discoveryv1.AddressTypeIPv4,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"192.0.2.1"}, Conditions: discoveryv1.EndpointConditions{
							Ready: new(false), Serving: new(true), Terminating: new(true),
						}},
						{Addresses: []string{"192.0.2.2"}, Conditions: discoveryv1.EndpointConditions{
							Ready: new(false), Serving: new(false), Terminating: new(true),
						}},
						{Addresses: []string{"192.0.2.3"}, Conditions: discoveryv1.EndpointConditions{
							Ready: new(false),
						}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
			},
			portName:     "http",
			portProtocol: corev1.ProtocolTCP,
			expectedEndpoints: []*ir.DestinationEndpoint{
				{Host: "192.0.2.1", Port: 80, Draining: true},
				{Host: "192.0.2.2", Port: 80, Draining: true},
				{Host: "192.0.2.3", Port: 80, Draining: true},
			},
			expectedAddrType: ir.IP,
		},
		{
			name: "Keep not-serving but ready endpoints and drain terminating ones",
			endpointSlices: []*discoveryv1.EndpointSlice{
				{
					ObjectMeta:  metav1.ObjectMeta{Name: "slice1"},
					AddressType: discoveryv1.AddressTypeIPv4,
					Endpoints: []discoveryv1.Endpoint{
						{Addresses: []string{"192.0.2.1"}, Conditions: discoveryv1.EndpointConditions{
							Ready: new(true), Serving: new(false), Terminating: new(false),
						}},
						{Addresses: []string{"192.0.2.2"}, Conditions: discoveryv1.EndpointConditions{
							Ready: new(true), Serving: new(true), Terminating: new(true),
						}},
					},
					Ports: []discoveryv1.EndpointPort{
						{Name: new("http"), Port: new(int32(80)), Protocol: new(corev1.ProtocolTCP)},
					},
				},
			},
			portName:     "http",
			portProtocol: corev1.ProtocolTCP,
			expectedEndpoints: []*ir.DestinationEndpoint{
				{Host: "192.0.2.1", Port: 80, Draining: false},
				{Host: "192.0.2.2", Port: 80, Draining: true},
			},
			expectedAddrType: ir.IP,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoints, addrType := endpoint.FromSlices(tt.endpointSlices, tt.portName, tt.portProtocol)

			fmt.Printf("Test case: %s\n", tt.name)
			fmt.Printf("Number of endpoints: %d\n", len(endpoints))
			fmt.Printf("Address type: %v\n", *addrType)

			fmt.Println("Actual endpoints:")
			for i, endpoint := range endpoints {
				fmt.Printf("  Endpoint %d:\n", i+1)
				fmt.Printf("    Address: %s\n", endpoint.Host)
				fmt.Printf("    Port: %d\n", endpoint.Port)
				fmt.Printf("    Draining: %t\n", endpoint.Draining)

			}

			fmt.Println()
			require.Equal(t, tt.expectedEndpoints, endpoints)
			require.Equal(t, tt.expectedAddrType, *addrType)
		})
	}
}

func TestBuildRouteMatchCombinations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		ruleMatches   []gwapiv1.HTTPRouteMatch
		filterMatches []egv1a1.HTTPRouteMatchFilter
		expected      []routeMatchCombination
	}{
		{
			name:     "no rule or filter matches",
			expected: nil,
		},
		{
			name: "filter matches only",
			filterMatches: []egv1a1.HTTPRouteMatchFilter{
				{Cookies: []egv1a1.HTTPCookieMatch{{Name: "a", Value: "1"}}},
				{Cookies: []egv1a1.HTTPCookieMatch{{Name: "b", Value: "2"}}},
			},
			expected: []routeMatchCombination{
				{
					cookies: []egv1a1.HTTPCookieMatch{{Name: "a", Value: "1"}},
				},
				{
					cookies: []egv1a1.HTTPCookieMatch{{Name: "b", Value: "2"}},
				},
			},
		},
		{
			name: "rule matches only",
			ruleMatches: []gwapiv1.HTTPRouteMatch{
				{Path: &gwapiv1.HTTPPathMatch{Value: new("/foo")}},
				{Path: &gwapiv1.HTTPPathMatch{Value: new("/bar")}},
			},
			expected: []routeMatchCombination{
				{HTTPRouteMatch: gwapiv1.HTTPRouteMatch{Path: &gwapiv1.HTTPPathMatch{Value: new("/foo")}}},
				{HTTPRouteMatch: gwapiv1.HTTPRouteMatch{Path: &gwapiv1.HTTPPathMatch{Value: new("/bar")}}},
			},
		},
		{
			name: "rule and filter matches",
			ruleMatches: []gwapiv1.HTTPRouteMatch{
				{Path: &gwapiv1.HTTPPathMatch{Value: new("/foo")}},
				{
					Path: &gwapiv1.HTTPPathMatch{Value: new("/bar")},
					Headers: []gwapiv1.HTTPHeaderMatch{
						{Name: "a", Value: "1"},
						{Name: "b", Value: "2"},
						{Name: "c", Value: "3"},
					},
				},
			},
			filterMatches: []egv1a1.HTTPRouteMatchFilter{
				{Cookies: []egv1a1.HTTPCookieMatch{{Name: "a", Value: "1"}}},
				{Cookies: []egv1a1.HTTPCookieMatch{{Name: "b", Value: "2"}, {Name: "c", Value: "3"}}},
			},
			expected: []routeMatchCombination{
				{
					HTTPRouteMatch: gwapiv1.HTTPRouteMatch{Path: &gwapiv1.HTTPPathMatch{Value: new("/foo")}},
					cookies:        []egv1a1.HTTPCookieMatch{{Name: "a", Value: "1"}},
				},
				{
					HTTPRouteMatch: gwapiv1.HTTPRouteMatch{Path: &gwapiv1.HTTPPathMatch{Value: new("/foo")}},
					cookies:        []egv1a1.HTTPCookieMatch{{Name: "b", Value: "2"}, {Name: "c", Value: "3"}},
				},
				{
					HTTPRouteMatch: gwapiv1.HTTPRouteMatch{
						Path: &gwapiv1.HTTPPathMatch{Value: new("/bar")},
						Headers: []gwapiv1.HTTPHeaderMatch{
							{Name: "a", Value: "1"},
							{Name: "b", Value: "2"},
							{Name: "c", Value: "3"},
						},
					},
					cookies: []egv1a1.HTTPCookieMatch{{Name: "a", Value: "1"}},
				},
				{
					HTTPRouteMatch: gwapiv1.HTTPRouteMatch{
						Path: &gwapiv1.HTTPPathMatch{Value: new("/bar")},
						Headers: []gwapiv1.HTTPHeaderMatch{
							{Name: "a", Value: "1"},
							{Name: "b", Value: "2"},
							{Name: "c", Value: "3"},
						},
					},
					cookies: []egv1a1.HTTPCookieMatch{{Name: "b", Value: "2"}, {Name: "c", Value: "3"}},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			combos := buildRouteMatchCombinations(tt.ruleMatches, tt.filterMatches)
			require.Equal(t, tt.expected, combos)
		})
	}
}

func TestValidateDestinationSettings(t *testing.T) {
	svcKind := gwapiv1.Kind(resource.KindService)
	hostname := "www.gateway-test.com"

	tests := []struct {
		name                    string
		ds                      *ir.DestinationSetting
		endpointRoutingDisabled bool
		kind                    *gwapiv1.Kind
		wantErr                 bool
		wantReason              gwapiv1.RouteConditionReason
	}{
		{
			name: "normal service allowed with ClusterIP routing",
			ds: &ir.DestinationSetting{
				Name:      "normal",
				Endpoints: []*ir.DestinationEndpoint{{Host: "10.0.0.1"}},
			},
			endpointRoutingDisabled: true,
			kind:                    &svcKind,
			wantErr:                 false,
		},
		{
			name: "normal service allowed with hostname",
			ds: &ir.DestinationSetting{
				Name:      "normal with hostname",
				Endpoints: []*ir.DestinationEndpoint{{Hostname: &hostname, Host: "10.0.0.1"}},
			},
			endpointRoutingDisabled: true,
			kind:                    &svcKind,
			wantErr:                 false,
		},
		{
			name: "mixed address type rejected when EndpointSlice routing",
			ds: &ir.DestinationSetting{
				Name:        "mixed",
				Endpoints:   []*ir.DestinationEndpoint{{Host: "10.0.0.1"}},
				AddressType: new(ir.MIXED),
			},
			endpointRoutingDisabled: false,
			kind:                    &svcKind,
			wantErr:                 true,
			wantReason:              status.RouteReasonUnsupportedAddressType,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDestinationSettings(tt.ds, tt.endpointRoutingDisabled, tt.kind)
			if tt.wantErr {
				require.Error(t, err)
				require.Equal(t, tt.wantReason, err.Reason())
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestIsServiceHeadless(t *testing.T) {
	tests := []struct {
		name    string
		service *corev1.Service
		want    bool
	}{
		{
			name: "headless service with ClusterIP None",
			service: &corev1.Service{
				Spec: corev1.ServiceSpec{
					ClusterIP: "None",
				},
			},
			want: true,
		},
		{
			name: "normal service with ClusterIP",
			service: &corev1.Service{
				Spec: corev1.ServiceSpec{
					ClusterIP: "10.0.0.1",
				},
			},
			want: false,
		},
		{
			name: "dual-stack headless service",
			service: &corev1.Service{
				Spec: corev1.ServiceSpec{
					ClusterIP:  "None",
					ClusterIPs: []string{"None", "None"},
				},
			},
			want: true,
		},
		{
			name: "dual-stack service with valid IPs",
			service: &corev1.Service{
				Spec: corev1.ServiceSpec{
					ClusterIP:  "10.0.0.1",
					ClusterIPs: []string{"10.0.0.1", "2001:db8::1"},
				},
			},
			want: false,
		},
		{
			name:    "nil service",
			service: nil,
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isServiceHeadless(tt.service)
			require.Equal(t, tt.want, got)
		})
	}
}

// TestBackendClusterKeyConstruction covers the key-building logic now inlined in processBackendRef
// (newBackendClusterKey + backendClusterKeyForGateway). Eligibility itself is covered separately and
// exhaustively by TestShouldMergeBackend.
func TestBackendClusterKeyConstruction(t *testing.T) {
	serviceBackendRef := gwapiv1.BackendObjectReference{Name: "service-1", Port: PortNumPtr(8080)}
	tr := &Translator{}

	t.Run("resolves to the backend's own identity", func(t *testing.T) {
		key := newBackendClusterKey(serviceBackendRef, "default")
		require.Equal(t, "Service", key.Kind)
		require.Equal(t, "service-1", key.Name)
	})

	t.Run("never collides across gateways", func(t *testing.T) {
		gwCtx1 := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "envoy-gateway", Name: "gateway-1"}}}
		gwCtx2 := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "envoy-gateway", Name: "gateway-2"}}}

		baseKey := newBackendClusterKey(serviceBackendRef, "default")
		key1 := tr.backendClusterKeyForGateway(&baseKey, gwCtx1, ir.HTTP)
		key2 := tr.backendClusterKeyForGateway(&baseKey, gwCtx2, ir.HTTP)

		require.NotEqual(t, key1, key2, "the same backend under two different gateways must not collide in BackendClusterMap")
	})

	t.Run("HTTPRoute and GRPCRoute targeting the same backend never collide", func(t *testing.T) {
		gwCtx := &GatewayContext{Gateway: &gwapiv1.Gateway{}}
		baseKey := newBackendClusterKey(serviceBackendRef, "default")
		key1 := tr.backendClusterKeyForGateway(&baseKey, gwCtx, ir.HTTP)
		key2 := tr.backendClusterKeyForGateway(&baseKey, gwCtx, ir.GRPC)

		require.NotEqual(t, key1, key2, "an HTTPRoute and a GRPCRoute targeting the same backend must not share a BackendClusterKey")
	})
}

func TestShouldMergeBackend(t *testing.T) {
	gwNN := types.NamespacedName{Namespace: "envoy-gateway", Name: "gateway-1"}
	gwCtx := &GatewayContext{Gateway: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: gwNN.Namespace, Name: gwNN.Name}}}
	serviceRT := egv1a1.ServiceRoutingType
	endpointRT := egv1a1.EndpointRoutingType
	dynamicResolverType := egv1a1.BackendTypeDynamicResolver

	serviceBackendRef := gwapiv1.BackendObjectReference{Name: "service-1"}
	dynamicResolverBackendRef := gwapiv1.BackendObjectReference{
		Group: GroupPtr(egv1a1.GroupName),
		Kind:  KindPtr(egv1a1.KindBackend),
		Name:  "be-dynamic",
	}
	dynamicResolverBackend := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{Name: "be-dynamic", Namespace: "default"},
		Spec:       egv1a1.BackendSpec{Type: &dynamicResolverType},
	}

	tests := []struct {
		name              string
		mergeEnabled      bool
		mergeSelector     *metav1.LabelSelector
		gatewayEnvoyProxy *egv1a1.EnvoyProxy
		gatewayBaselineRT *egv1a1.RoutingType
		effectiveRT       *egv1a1.RoutingType
		mergeIncompatible bool
		backendRef        gwapiv1.BackendObjectReference
		backend           *egv1a1.Backend
		service           *corev1.Service
		serviceImport     *mcsapiv1a1.ServiceImport
		filters           *ir.DestinationFilters
		want              bool
	}{
		{
			name:         "disabled globally never merges",
			mergeEnabled: false,
			backendRef:   serviceBackendRef,
			want:         false,
		},
		{
			name:         "disabled globally, but Gateway-level EnvoyProxy enables it",
			mergeEnabled: false,
			gatewayEnvoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{MergeBackends: &egv1a1.MergeBackendsConfig{}},
			},
			backendRef: serviceBackendRef,
			want:       true,
		},
		{
			name:         "enabled, no routing type anywhere: baseline == effective (both Endpoint)",
			mergeEnabled: true,
			backendRef:   serviceBackendRef,
			want:         true,
		},
		{
			name:              "enabled, uniform gateway-level routing type: baseline == effective",
			mergeEnabled:      true,
			gatewayBaselineRT: &serviceRT,
			effectiveRT:       &serviceRT,
			backendRef:        serviceBackendRef,
			want:              true,
		},
		{
			name:              "enabled, route-rule overrides routing type away from gateway baseline: diverges",
			mergeEnabled:      true,
			gatewayBaselineRT: &endpointRT,
			effectiveRT:       &serviceRT,
			backendRef:        serviceBackendRef,
			want:              false,
		},
		{
			name:              "enabled, uniform routing but marked merge-incompatible (route-level cluster settings, session persistence, ConsistentHash, or fallback): excluded",
			mergeEnabled:      true,
			mergeIncompatible: true,
			backendRef:        serviceBackendRef,
			want:              false,
		},
		{
			name:         "dynamic resolver backend never merges even when otherwise eligible",
			mergeEnabled: true,
			backendRef:   dynamicResolverBackendRef,
			backend:      dynamicResolverBackend,
			want:         false,
		},
		{
			name:         "CredentialInjection-filtered backendRef never merges even when otherwise eligible",
			mergeEnabled: true,
			backendRef:   serviceBackendRef,
			filters:      &ir.DestinationFilters{CredentialInjection: &ir.CredentialInjection{}},
			want:         false,
		},
		{
			name:         "any other per-backendRef filter (e.g. header modification) never merges either",
			mergeEnabled: true,
			backendRef:   serviceBackendRef,
			filters:      &ir.DestinationFilters{AddRequestHeaders: []ir.AddHeader{{Name: "x-foo", Value: []string{"bar"}}}},
			want:         false,
		},
		{
			name:         "nil default-level selector: matches everything",
			mergeEnabled: true,
			backendRef:   serviceBackendRef,
			want:         true,
		},
		{
			name:          "default-level selector matches the Service's labels: merges",
			mergeEnabled:  true,
			mergeSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "dedup"}},
			backendRef:    serviceBackendRef,
			service: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "service-1", Namespace: "default", Labels: map[string]string{"tier": "dedup"}},
			},
			want: true,
		},
		{
			name:          "default-level selector does not match the Service's labels: excluded",
			mergeEnabled:  true,
			mergeSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "dedup"}},
			backendRef:    serviceBackendRef,
			service: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "service-1", Namespace: "default", Labels: map[string]string{"tier": "other"}},
			},
			want: false,
		},
		{
			name:          "selector configured but target Service not found: excluded (fail-closed)",
			mergeEnabled:  true,
			mergeSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "dedup"}},
			backendRef:    serviceBackendRef,
			want:          false,
		},
		{
			name:         "selector fails to parse (In operator with no values): excluded (fail-closed)",
			mergeEnabled: true,
			mergeSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: nil},
			}},
			backendRef: serviceBackendRef,
			service: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "service-1", Namespace: "default", Labels: map[string]string{"tier": "dedup"}},
			},
			want: false,
		},
		{
			name:          "selector matches a Backend CR's labels, not just Service",
			mergeEnabled:  true,
			mergeSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "dedup"}},
			backendRef:    dynamicResolverBackendRef,
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "be-dynamic", Namespace: "default", Labels: map[string]string{"tier": "dedup"}},
				// deliberately NOT a dynamic-resolver type here, so isMergeableBackendKind doesn't
				// exclude it first and this case actually exercises the selector path; reuse
				// dynamicResolverBackendRef only for its Kind=Backend, with a plain Spec.
				Spec: egv1a1.BackendSpec{},
			},
			want: true,
		},
		{
			name:          "selector matches a ServiceImport's labels",
			mergeEnabled:  true,
			mergeSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "dedup"}},
			backendRef: gwapiv1.BackendObjectReference{
				Group: GroupPtr(mcsapiv1a1.GroupName),
				Kind:  KindPtr(resource.KindServiceImport),
				Name:  "service-import-1",
			},
			serviceImport: &mcsapiv1a1.ServiceImport{
				ObjectMeta: metav1.ObjectMeta{Name: "service-import-1", Namespace: "default", Labels: map[string]string{"tier": "dedup"}},
			},
			want: true,
		},
		{
			name:          "Gateway-level EnvoyProxy selector overrides the default-level selector entirely",
			mergeEnabled:  true,
			mergeSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "dedup"}},
			gatewayEnvoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{MergeBackends: &egv1a1.MergeBackendsConfig{
					Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"tier": "other"}},
				}},
			},
			backendRef: serviceBackendRef,
			service: &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "service-1", Namespace: "default", Labels: map[string]string{"tier": "dedup"}},
			},
			want: false, // matches the DEFAULT-level selector's labels, not the Gateway-level override's — must be excluded, proving the override, not the default, was actually applied
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backendMap := map[types.NamespacedName]*egv1a1.Backend{}
			if tc.backend != nil {
				backendMap[types.NamespacedName{Namespace: tc.backend.Namespace, Name: tc.backend.Name}] = tc.backend
			}
			serviceMap := map[types.NamespacedName]*corev1.Service{}
			if tc.service != nil {
				serviceMap[types.NamespacedName{Namespace: tc.service.Namespace, Name: tc.service.Name}] = tc.service
			}
			serviceImportMap := map[types.NamespacedName]*mcsapiv1a1.ServiceImport{}
			if tc.serviceImport != nil {
				serviceImportMap[types.NamespacedName{Namespace: tc.serviceImport.Namespace, Name: tc.serviceImport.Name}] = tc.serviceImport
			}
			var mergeBackends *MergeBackendsConfig
			if tc.mergeEnabled {
				mergeBackends = &MergeBackendsConfig{Selector: tc.mergeSelector}
			}
			tr := &Translator{
				MergeBackends: mergeBackends,
				TranslatorContext: &TranslatorContext{
					BackendMap:       backendMap,
					ServiceMap:       serviceMap,
					ServiceImportMap: serviceImportMap,
					BTPRoutingTypeIndex: func() *BTPRoutingTypeIndex {
						idx := newBTPRoutingTypeIndex()
						idx.setGatewayLevel(gwNN, tc.gatewayBaselineRT)
						return idx
					}(),
				},
			}
			testGwCtx := gwCtx
			if tc.gatewayEnvoyProxy != nil {
				testGwCtx = &GatewayContext{Gateway: gwCtx.Gateway, envoyProxy: tc.gatewayEnvoyProxy}
			}
			got := tr.shouldMergeBackend(testGwCtx, tc.effectiveRT, tc.mergeIncompatible, tc.backendRef, "default", &ir.DestinationSetting{Filters: tc.filters})
			require.Equal(t, tc.want, got)
		})
	}
}

func TestIsMergeableBackendKind(t *testing.T) {
	dynamicResolverType := egv1a1.BackendTypeDynamicResolver
	tests := []struct {
		name                string
		backendRef          gwapiv1.BackendObjectReference
		backend             *egv1a1.Backend
		extensionGroupKinds []schema.GroupKind
		want                bool
	}{
		{
			name:       "service is mergeable",
			backendRef: gwapiv1.BackendObjectReference{Name: "service-1"},
			want:       true,
		},
		{
			name: "backend CR is mergeable",
			backendRef: gwapiv1.BackendObjectReference{
				Group: GroupPtr(egv1a1.GroupName),
				Kind:  KindPtr(egv1a1.KindBackend),
				Name:  "be-1",
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "be-1", Namespace: "default"},
			},
			want: true,
		},
		{
			name: "dynamic resolver backend is never mergeable",
			backendRef: gwapiv1.BackendObjectReference{
				Group: GroupPtr(egv1a1.GroupName),
				Kind:  KindPtr(egv1a1.KindBackend),
				Name:  "be-dynamic",
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "be-dynamic", Namespace: "default"},
				Spec:       egv1a1.BackendSpec{Type: &dynamicResolverType},
			},
			want: false,
		},
		{
			name: "custom backend is never mergeable",
			backendRef: gwapiv1.BackendObjectReference{
				Group: GroupPtr("example.io"),
				Kind:  KindPtr("Foo"),
				Name:  "custom-1",
			},
			extensionGroupKinds: []schema.GroupKind{{Group: "example.io", Kind: "Foo"}},
			want:                false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{ExtensionBackendGroupKinds: tc.extensionGroupKinds}
			backendMap := map[types.NamespacedName]*egv1a1.Backend{}
			if tc.backend != nil {
				backendMap[types.NamespacedName{Namespace: tc.backend.Namespace, Name: tc.backend.Name}] = tc.backend
			}
			tr.TranslatorContext = &TranslatorContext{BackendMap: backendMap}
			require.Equal(t, tc.want, tr.isMergeableBackendKind(tc.backendRef, "default"))
		})
	}
}

func TestIsFallbackBackend(t *testing.T) {
	fallbackTrue := true
	tests := []struct {
		name       string
		backendRef gwapiv1.BackendObjectReference
		backend    *egv1a1.Backend
		want       bool
	}{
		{
			name:       "service backendRef is never a fallback backend",
			backendRef: gwapiv1.BackendObjectReference{Name: "service-1"},
			want:       false,
		},
		{
			name: "backend CR with Fallback true",
			backendRef: gwapiv1.BackendObjectReference{
				Group: GroupPtr(egv1a1.GroupName),
				Kind:  KindPtr(egv1a1.KindBackend),
				Name:  "be-fallback",
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "be-fallback", Namespace: "default"},
				Spec:       egv1a1.BackendSpec{Fallback: &fallbackTrue},
			},
			want: true,
		},
		{
			name: "backend CR without Fallback set",
			backendRef: gwapiv1.BackendObjectReference{
				Group: GroupPtr(egv1a1.GroupName),
				Kind:  KindPtr(egv1a1.KindBackend),
				Name:  "be-plain",
			},
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Name: "be-plain", Namespace: "default"},
			},
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			backendMap := map[types.NamespacedName]*egv1a1.Backend{}
			if tc.backend != nil {
				backendMap[types.NamespacedName{Namespace: tc.backend.Namespace, Name: tc.backend.Name}] = tc.backend
			}
			tr := &Translator{TranslatorContext: &TranslatorContext{BackendMap: backendMap}}
			got := tr.isFallbackBackend(tc.backendRef, "default")
			require.Equal(t, tc.want, got)
		})
	}
}

func TestMergeIncompatibleForWeightedRule(t *testing.T) {
	fallbackTrue := true
	fallbackBackend := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{Name: "be-fallback", Namespace: "default"},
		Spec:       egv1a1.BackendSpec{Fallback: &fallbackTrue},
	}
	fallbackRef := gwapiv1.BackendObjectReference{
		Group: GroupPtr(egv1a1.GroupName),
		Kind:  KindPtr(egv1a1.KindBackend),
		Name:  "be-fallback",
	}
	serviceRef1 := gwapiv1.BackendObjectReference{Name: "service-1"}
	serviceRef2 := gwapiv1.BackendObjectReference{Name: "service-2"}

	route := &HTTPRouteContext{HTTPRoute: &gwapiv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "route-1"}}}

	tests := []struct {
		name              string
		backendRefs       []gwapiv1.BackendObjectReference
		sessionPersistent bool
		backendPriority   bool
		want              bool
	}{
		{
			name:        "single fallback backendRef is compatible",
			backendRefs: []gwapiv1.BackendObjectReference{fallbackRef},
			want:        false,
		},
		{
			name:            "single backendRef with a backendPriority filter",
			backendRefs:     []gwapiv1.BackendObjectReference{serviceRef1},
			backendPriority: true,
			want:            true,
		},
		{
			name:            "multiple backendRefs with a backendPriority filter",
			backendRefs:     []gwapiv1.BackendObjectReference{serviceRef1, serviceRef2},
			backendPriority: true,
			want:            true,
		},
		{
			name:              "multiple backendRefs with session persistence",
			backendRefs:       []gwapiv1.BackendObjectReference{serviceRef1, serviceRef2},
			sessionPersistent: true,
			want:              true,
		},
		{
			name:        "multiple backendRefs with a fallback backend",
			backendRefs: []gwapiv1.BackendObjectReference{serviceRef1, fallbackRef},
			want:        true,
		},
		{
			name:        "multiple plain backendRefs, no incompatibility",
			backendRefs: []gwapiv1.BackendObjectReference{serviceRef1, serviceRef2},
			want:        false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{TranslatorContext: &TranslatorContext{
				BackendMap: map[types.NamespacedName]*egv1a1.Backend{{Namespace: "default", Name: "be-fallback"}: fallbackBackend},
			}}
			got := tr.mergeIncompatibleForWeightedRule(route, tc.backendRefs, tc.sessionPersistent, tc.backendPriority)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestGetOrCreateBackendCluster(t *testing.T) {
	key := BackendClusterKey{Kind: "Service", Namespace: "default", Name: "service-1", Port: 8080}
	ds1 := &ir.DestinationSetting{Name: "ds-1"}
	ds2 := &ir.DestinationSetting{Name: "ds-2"}

	t.Run("cache miss creates and registers into gwIR.BackendClusters", func(t *testing.T) {
		tr := &Translator{TranslatorContext: &TranslatorContext{BackendClusterMap: map[BackendClusterKey]*ir.BackendCluster{}}}
		gwIR := &ir.Xds{}
		bc := tr.getOrCreateBackendCluster(gwIR, &key, ds1)
		require.Len(t, gwIR.BackendClusters, 1)
		require.Same(t, bc, gwIR.BackendClusters[0])
		require.Equal(t, "service/default/service-1/8080", bc.Name)
		require.Equal(t, bc.Name, bc.Setting.Name, "the shared Setting's Name must match the BackendCluster's own, not whichever route-scoped ds.Name it was built from")
	})

	t.Run("cache hit returns the existing cluster without replacing its setting", func(t *testing.T) {
		tr := &Translator{TranslatorContext: &TranslatorContext{BackendClusterMap: map[BackendClusterKey]*ir.BackendCluster{}}}
		gwIR := &ir.Xds{}
		first := tr.getOrCreateBackendCluster(gwIR, &key, ds1)
		second := tr.getOrCreateBackendCluster(gwIR, &key, ds2)
		require.Same(t, first, second)
		require.Equal(t, first.Name, second.Setting.Name)
		require.Len(t, gwIR.BackendClusters, 1)
	})
}

func TestTranslateSessionPersistenceDefaultName(t *testing.T) {
	httpRoute := func(ns, name string) RouteContext {
		return &HTTPRouteContext{HTTPRoute: &gwapiv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}}
	}
	grpcRoute := func(ns, name string) RouteContext {
		return &GRPCRouteContext{GRPCRoute: &gwapiv1.GRPCRoute{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}}
	}
	cookieName := func(t *testing.T, route RouteContext, ruleIdx int) string {
		t.Helper()
		sp, err := translateSessionPersistence(&gwapiv1.SessionPersistence{}, route, ruleIdx)
		require.Nil(t, err)
		require.NotNil(t, sp.Cookie)
		return sp.Cookie.Name
	}

	t.Run("readable prefix with hash suffix", func(t *testing.T) {
		require.Regexp(t, `^httproute-default-route-1-rule-0-[0-9a-f]{8}$`, cookieName(t, httpRoute("default", "route-1"), 0))
	})

	t.Run("deterministic", func(t *testing.T) {
		require.Equal(t, "grpcroute-default-route-1-rule-0-5f436ad0", cookieName(t, grpcRoute("default", "route-1"), 0))
	})

	t.Run("namespace/name pairs that flatten identically do not collide", func(t *testing.T) {
		require.NotEqual(t, cookieName(t, httpRoute("a-b", "c"), 0), cookieName(t, httpRoute("a", "b-c"), 0))
		require.NotEqual(t, cookieName(t, grpcRoute("a-b", "c"), 0), cookieName(t, grpcRoute("a", "b-c"), 0))
	})

	t.Run("distinct per rule and route kind", func(t *testing.T) {
		require.NotEqual(t, cookieName(t, httpRoute("default", "route-1"), 0), cookieName(t, httpRoute("default", "route-1"), 1))
		require.NotEqual(t, cookieName(t, httpRoute("default", "route-1"), 0), cookieName(t, grpcRoute("default", "route-1"), 0))
	})

	t.Run("explicit cookie name is used verbatim", func(t *testing.T) {
		name := gwapiv1.CookieName("my-session")
		sp, err := translateSessionPersistence(&gwapiv1.SessionPersistence{Cookie: &gwapiv1.CookieConfig{Name: &name}}, httpRoute("default", "route-1"), 0)
		require.Nil(t, err)
		require.Equal(t, "my-session", sp.Cookie.Name)
	})

	t.Run("empty explicit cookie name is rejected", func(t *testing.T) {
		name := gwapiv1.CookieName("")
		sp, err := translateSessionPersistence(&gwapiv1.SessionPersistence{Cookie: &gwapiv1.CookieConfig{Name: &name}}, httpRoute("default", "route-1"), 0)
		require.Nil(t, sp)
		require.NotNil(t, err)
		require.Equal(t, gwapiv1.RouteReasonUnsupportedValue, err.Reason())
	})

	t.Run("empty header name is rejected", func(t *testing.T) {
		sp, err := translateSessionPersistence(&gwapiv1.SessionPersistence{
			Type:   new(gwapiv1.HeaderBasedSessionPersistence),
			Header: &gwapiv1.HeaderConfig{Name: gwapiv1.HeaderName("")},
		}, httpRoute("default", "route-1"), 0)
		require.Nil(t, sp)
		require.NotNil(t, err)
		require.Equal(t, gwapiv1.RouteReasonUnsupportedValue, err.Reason())
	})

	t.Run("explicit header name is used verbatim", func(t *testing.T) {
		sp, err := translateSessionPersistence(&gwapiv1.SessionPersistence{
			Type:   new(gwapiv1.HeaderBasedSessionPersistence),
			Header: &gwapiv1.HeaderConfig{Name: gwapiv1.HeaderName("x-session")},
		}, httpRoute("default", "route-1"), 0)
		require.Nil(t, err)
		require.Equal(t, "x-session", sp.Header.Name)
	})

	t.Run("cookie path override is rejected", func(t *testing.T) {
		path := new("/foo")
		sp, err := translateSessionPersistence(&gwapiv1.SessionPersistence{
			Cookie: &gwapiv1.CookieConfig{Name: new(gwapiv1.CookieName("my-session")), Path: path},
		}, httpRoute("default", "route-1"), 0)
		require.Nil(t, sp)
		require.NotNil(t, err)
		require.Equal(t, gwapiv1.RouteReasonUnsupportedValue, err.Reason())
	})

	t.Run("default cookie path is accepted", func(t *testing.T) {
		sp, err := translateSessionPersistence(&gwapiv1.SessionPersistence{
			Cookie: &gwapiv1.CookieConfig{Name: new(gwapiv1.CookieName("my-session")), Path: new("/")},
		}, httpRoute("default", "route-1"), 0)
		require.Nil(t, err)
		require.Equal(t, "my-session", sp.Cookie.Name)
	})
}
