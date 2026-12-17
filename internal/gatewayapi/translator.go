// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/deprecation"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/traces/phase"
	"github.com/envoyproxy/gateway/internal/utils"
	"github.com/envoyproxy/gateway/internal/validation"
	"github.com/envoyproxy/gateway/internal/wasm"
)

const (
	GroupMultiClusterService = "multicluster.x-k8s.io"
	// OwningGatewayNamespaceLabel is the owner reference label used for managed infra.
	// The value should be the namespace of the accepted Envoy Gateway.
	OwningGatewayNamespaceLabel = "gateway.envoyproxy.io/owning-gateway-namespace"

	OwningGatewayClassLabel = "gateway.envoyproxy.io/owning-gatewayclass"
	// OwningGatewayNameLabel is the owner reference label used for managed infra.
	// The value should be the name of the accepted Envoy Gateway.
	OwningGatewayNameLabel = "gateway.envoyproxy.io/owning-gateway-name"

	GatewayNameLabel = "gateway.networking.k8s.io/gateway-name"

	// minEphemeralPort is the first port in the ephemeral port range.
	minEphemeralPort = 1024
	// wellKnownPortShift is the constant added to the well known port (1-1023)
	// to convert it into an ephemeral port.
	wellKnownPortShift = 10000
)

var tracer = otel.Tracer("envoy-gateway/gateway-api/translator")

// inputSizeAttrs reports the size of the resource tree a translation is about to
// process, so that a slow translation can be attributed to a bigger input instead
// of being correlated against other signals by hand.
//
// These are the counts of the resources as they arrive. Counts derived during the
// translation, for example the gateways that were accepted or the routes that are
// relevant to them, use distinct keys so that the two are never conflated.
func inputSizeAttrs(resources *resource.Resources) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.Int("gateways.count", len(resources.Gateways)),
		attribute.Int("listener-sets.count", len(resources.ListenerSets)),
		attribute.Int("http-routes.count", len(resources.HTTPRoutes)),
		attribute.Int("grpc-routes.count", len(resources.GRPCRoutes)),
		attribute.Int("tls-routes.count", len(resources.TLSRoutes)),
		attribute.Int("tcp-routes.count", len(resources.TCPRoutes)),
		attribute.Int("udp-routes.count", len(resources.UDPRoutes)),
		attribute.Int("backends.count", len(resources.Backends)),
		attribute.Int("services.count", len(resources.Services)),
		attribute.Int("endpoint-slices.count", len(resources.EndpointSlices)),
		attribute.Int("client-traffic-policies.count", len(resources.ClientTrafficPolicies)),
		attribute.Int("backend-traffic-policies.count", len(resources.BackendTrafficPolicies)),
		attribute.Int("security-policies.count", len(resources.SecurityPolicies)),
		attribute.Int("backend-tls-policies.count", len(resources.BackendTLSPolicies)),
		attribute.Int("envoy-extension-policies.count", len(resources.EnvoyExtensionPolicies)),
		attribute.Int("extension-server-policies.count", len(resources.ExtensionServerPolicies)),
		attribute.Int("envoy-patch-policies.count", len(resources.EnvoyPatchPolicies)),
	}
}

var _ TranslatorManager = (*Translator)(nil)

type TranslatorManager interface {
	Translate(ctx context.Context, resources *resource.Resources) (*TranslateResult, error)
	GetRelevantGateways(resources *resource.Resources) (acceptedGateways, failedGateways []*GatewayContext)

	RoutesTranslator
	ListenersTranslator
	AddressesTranslator
	FiltersTranslator
}

// MergeBackendsConfig is the resolved MergeBackends config. A nil *MergeBackendsConfig means
// disabled; any non-nil value means enabled, mirroring egv1a1.MergeBackendsConfig's own
// mere-presence-enables convention.
type MergeBackendsConfig struct {
	Selector *metav1.LabelSelector
}

// Translator translates Gateway API resources to IRs and computes status
// for Gateway API resources.
type Translator struct {
	// TranslatorContext holds pre-indexed resource maps for efficient lookup resources
	// during translation operations.
	*TranslatorContext

	// GatewayControllerName is the name of the Gateway API controller
	GatewayControllerName string

	// GatewayClassName is the name of the GatewayClass
	// to process Gateways for.
	GatewayClassName gwapiv1.ObjectName

	// GlobalRateLimitEnabled is true when global
	// ratelimiting has been configured by the admin.
	GlobalRateLimitEnabled bool

	// RateLimitClusterSettings holds the settings of the rate limit service cluster,
	// as configured on EnvoyGateway.RateLimit.ServiceSettings. The CRD schema defaults are
	// expected to be applied already, see config.ApplyEnvoyGatewaySchemaDefaults.
	RateLimitClusterSettings *egv1a1.ClusterSettings

	// EndpointRoutingDisabled can be set to true to use
	// the Service Cluster IP for routing to the backend
	// instead.
	EndpointRoutingDisabled bool

	// MergeGateways is true when all Gateway Listeners
	// should be merged under the parent GatewayClass.
	MergeGateways bool

	// MergeBackends is the resolved MergeBackends config, set via ResolveMergeBackendsConfig.
	MergeBackends *MergeBackendsConfig

	// PerResourceSystemCASecret restores the old behavior of emitting one SDS secret per
	// BackendTLSPolicy or Backend resource using WellKnownCACertificates: System, instead of
	// sharing a single system_ca_certificates secret. Disabled by default (shared secret used).
	PerResourceSystemCASecret bool

	// PermissiveTelemetryReferenceGrant allows a cross-namespace EnvoyProxy Telemetry (accessLog/
	// tracing/metrics) backendRef to be used even when no ReferenceGrant permits it, logging a
	// warning instead of rejecting the Gateway. Disabled by default (the reference is rejected).
	PermissiveTelemetryReferenceGrant bool

	// GatewayNamespaceMode is true if controller uses gateway namespace mode for infra deployments.
	GatewayNamespaceMode bool

	// EnvoyPatchPolicyEnabled when the EnvoyPatchPolicy
	// feature is enabled.
	EnvoyPatchPolicyEnabled bool

	// EnvoyProxyPatchDisabled disables applying the Kubernetes resource `patch`
	// fields configured on EnvoyProxy's Kubernetes provider settings.
	EnvoyProxyPatchDisabled bool

	// CTPHTTP1ClientScopeOnly is true when the ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly
	// runtime flag is enabled. When true, CTP http1 fields (enableTrailers, preserveHeaderCase, http10)
	// apply to client connections only and no longer seed backend HTTP/1 protocol settings.
	CTPHTTP1ClientScopeOnly bool

	// OIDCTokenCookieChunkingDisabled stops the OIDC filter from splitting a token
	// too large for one cookie across several cookies.
	OIDCTokenCookieChunkingDisabled bool

	// LuaEnvoyExtensionPolicyDisabled when the Lua EnvoyExtensionPolicy feature is disabled.
	LuaEnvoyExtensionPolicyDisabled bool

	// BackendEnabled when the Backend feature is enabled.
	BackendEnabled bool

	// ExtensionBackendsEnabled allows EnvoyExtensionPolicy HTTP callout backend bindings.
	ExtensionBackendsEnabled bool

	// SDSSecretRefEnabled is true if EnvoyProxy can reference SDS secrets using the sds-ref type Secret.
	// This could be enabled by Envoy Gateway configuration.
	SDSSecretRefEnabled bool

	// ExtensionGroupKinds stores the group/kind for all resources
	// introduced by an Extension so that the translator can
	// store referenced resources in the IR for later use.
	ExtensionGroupKinds []schema.GroupKind

	// ExtensionBackendGroupKinds stores the group/kind of the resources an Extension registers as
	// custom backends (ExtensionManager.BackendResources). Only these are dispatched to the
	// extension as backendRefs: ExtensionGroupKinds also includes ExtensionManager.Resources,
	// which may name a built-in backend kind for use as an extensionRef filter.
	ExtensionBackendGroupKinds []schema.GroupKind

	// ExtensionSecretGroupKinds stores the group/kind for resources registered in
	// ExtensionManager.SecretResources. A listener's tls.certificateRefs may
	// reference these kinds.
	ExtensionSecretGroupKinds []schema.GroupKind

	// ControllerNamespace is the namespace that Envoy Gateway controller runs in.
	ControllerNamespace string

	// WasmCache is the cache for Wasm modules.
	WasmCache wasm.Cache

	// BootstrapValidator validates EnvoyProxy bootstrap configuration.
	BootstrapValidator BootstrapValidator

	// RunningOnHost indicates whether Envoy Gateway is running locally on the host machine.
	RunningOnHost bool

	// InfraRemotelyManaged indicates whether the Envoy fleet is managed in the Remote infrastructure provider.
	InfraRemotelyManaged bool

	// oidcDiscoveryCache is the cache for OIDC configurations discovered from issuer's well-known URL.
	oidcDiscoveryCache *oidcDiscoveryCache

	// envoyProxyWarnings collects the Warning condition of each EnvoyProxy ancestor, so it is written once.
	envoyProxyWarnings []*envoyProxyWarnings

	// Logger is the logger used by the translator.
	Logger logging.Logger
}

// BootstrapValidator validates the bootstrap configuration of an EnvoyProxy.
type BootstrapValidator interface {
	Validate(*egv1a1.ProxyBootstrap) error
}

type TranslateResult struct {
	resource.Resources
	XdsIR   resource.XdsIRMap   `json:"xdsIR" yaml:"xdsIR"`
	InfraIR resource.InfraIRMap `json:"infraIR" yaml:"infraIR"`
}

func newTranslateResult(
	gc *gwapiv1.GatewayClass,
	envoyProxyForGC *egv1a1.EnvoyProxy,
	gateways []*GatewayContext,
	httpRoutes []*HTTPRouteContext,
	grpcRoutes []*GRPCRouteContext,
	tlsRoutes []*TLSRouteContext,
	tcpRoutes []*TCPRouteContext,
	udpRoutes []*UDPRouteContext,
	clientTrafficPolicies []*egv1a1.ClientTrafficPolicy,
	backendTrafficPolicies []*egv1a1.BackendTrafficPolicy,
	securityPolicies []*egv1a1.SecurityPolicy,
	backendTLSPolicies []*gwapiv1.BackendTLSPolicy,
	envoyExtensionPolicies []*egv1a1.EnvoyExtensionPolicy,
	envoyPatchPolicies []*egv1a1.EnvoyPatchPolicy,
	extPolicies []unstructured.Unstructured,
	backends []*egv1a1.Backend,
	listenerSets []*gwapiv1.ListenerSet,
	xdsIR resource.XdsIRMap, infraIR resource.InfraIRMap,
) *TranslateResult {
	translateResult := &TranslateResult{
		XdsIR:   xdsIR,
		InfraIR: infraIR,
	}

	translateResult.GatewayClass = gc
	if gc != nil {
		// this won't happen in real world, just a safety check to make sure the testdata won't be a mess.
		translateResult.EnvoyProxyForGatewayClass = envoyProxyForGC
	}
	epProxiesSet := sets.New[types.NamespacedName]()
	if n := len(gateways); n > 0 {
		translateResult.Gateways = make([]*gwapiv1.Gateway, n)
		for i, gateway := range gateways {
			translateResult.Gateways[i] = gateway.Gateway
			// If the EnvoyProxy is from the Gateway itself, add it to the result so that the status can be updated in the provider layer.
			// If it's inherited from GatewayClass, it should be handled in EnvoyProxyForGatewayClass(L164).
			if gateway.envoyProxyFromGateway && gateway.gatewayEnvoyProxy != nil {
				epKey := utils.NamespacedName(gateway.gatewayEnvoyProxy)
				if !epProxiesSet.Has(epKey) {
					translateResult.EnvoyProxiesForGateways = append(translateResult.EnvoyProxiesForGateways, gateway.gatewayEnvoyProxy)
					epProxiesSet.Insert(epKey)
				}
			}
		}
	}

	if n := len(httpRoutes); n > 0 {
		translateResult.HTTPRoutes = make([]*gwapiv1.HTTPRoute, n)
		for i, httpRoute := range httpRoutes {
			translateResult.HTTPRoutes[i] = httpRoute.HTTPRoute
		}
	}

	if n := len(grpcRoutes); n > 0 {
		translateResult.GRPCRoutes = make([]*gwapiv1.GRPCRoute, n)
		for i, grpcRoute := range grpcRoutes {
			translateResult.GRPCRoutes[i] = grpcRoute.GRPCRoute
		}
	}

	if n := len(tlsRoutes); n > 0 {
		translateResult.TLSRoutes = make([]*gwapiv1.TLSRoute, n)
		for i, tlsRoute := range tlsRoutes {
			translateResult.TLSRoutes[i] = tlsRoute.TLSRoute
		}
	}

	if n := len(tcpRoutes); n > 0 {
		translateResult.TCPRoutes = make([]*gwapiv1.TCPRoute, n)
		for i, tcpRoute := range tcpRoutes {
			translateResult.TCPRoutes[i] = tcpRoute.TCPRoute
		}
	}

	if n := len(udpRoutes); n > 0 {
		translateResult.UDPRoutes = make([]*gwapiv1.UDPRoute, n)
		for i, udpRoute := range udpRoutes {
			translateResult.UDPRoutes[i] = udpRoute.UDPRoute
		}
	}

	if len(clientTrafficPolicies) > 0 {
		translateResult.ClientTrafficPolicies = clientTrafficPolicies
	}
	if len(backendTrafficPolicies) > 0 {
		translateResult.BackendTrafficPolicies = backendTrafficPolicies
	}
	if len(securityPolicies) > 0 {
		translateResult.SecurityPolicies = securityPolicies
	}
	if len(backendTLSPolicies) > 0 {
		translateResult.BackendTLSPolicies = backendTLSPolicies
	}
	if len(envoyExtensionPolicies) > 0 {
		translateResult.EnvoyExtensionPolicies = envoyExtensionPolicies
	}
	if len(envoyPatchPolicies) > 0 {
		translateResult.EnvoyPatchPolicies = envoyPatchPolicies
	}
	if len(extPolicies) > 0 {
		translateResult.ExtensionServerPolicies = extPolicies
	}
	if len(backends) > 0 {
		translateResult.Backends = backends
	}
	if len(listenerSets) > 0 {
		translateResult.ListenerSets = listenerSets
	}

	return translateResult
}

// Translate translates the Gateway API resources into the xDS IR and the infra IR.
// The ctx is only used to record tracing spans for the phases of the translation,
// it does not cancel an in-flight translation.
func (t *Translator) Translate(ctx context.Context, resources *resource.Resources) (*TranslateResult, error) {
	var errs error

	// Record what this translation is about to chew through on the enclosing span, so
	// that a slow translation can be told apart from a translation of a bigger input.
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		span.SetAttributes(inputSizeAttrs(resources)...)
	}

	// Each phase ends its own span; the deferred call closes and marks the phase that
	// was in flight when a phase panics, so the failing phase stays in the trace.
	phases := phase.NewTracker(ctx, tracer)
	defer phases.EndInFlight()

	// The input resource tree is shared with the watchable coalesce goroutine, which
	// walks it with reflect.DeepEqual. The translator mutates resource Status in place
	// while computing status updates, which races with that walk. Work on a copy whose
	// status-bearing objects are shallow-copied with only their Status fields deep-copied,
	// isolating those mutations without the memory cost of a full DeepCopy.
	resources = resources.StatusDeepCopy()

	// Preprocessing to improve get resources operations performance.
	translatorContext := &TranslatorContext{}
	translatorContext.SetNamespaces(resources.Namespaces)
	translatorContext.SetServices(resources.Services)
	translatorContext.SetServiceImports(resources.ServiceImports)
	translatorContext.SetBackends(resources.Backends)
	translatorContext.SetSecrets(resources.Secrets)
	translatorContext.SetConfigMaps(resources.ConfigMaps)
	translatorContext.SetClusterTrustBundles(resources.ClusterTrustBundles)
	translatorContext.SetEndpointSlicesForBackend(resources.EndpointSlices)
	translatorContext.SetBackendEndpoints(resources.BackendEndpoints)
	translatorContext.BackendTLSPolicyIndex = BuildBackendTLSPolicyIndex(resources.BackendTLSPolicies)
	translatorContext.ExtensionRefIndex = BuildExtensionRefIndex(resources.ExtensionRefFilters)

	t.TranslatorContext = translatorContext

	// Get Gateways belonging to our GatewayClass.
	acceptedGateways, failedGateways := t.GetRelevantGateways(resources)

	// Gateways are already sorted by the provider layer

	// Build IR maps.
	xdsIR, infraIR := t.InitIRs(acceptedGateways, failedGateways)

	// Build pre-computed BTP indexes for O(1) lookups in processDestination.
	phases.Start("GatewayApiTranslator.BuildPolicyIndexes",
		attribute.Int("backend-traffic-policies.count", len(resources.BackendTrafficPolicies)),
		attribute.Int("client-traffic-policies.count", len(resources.ClientTrafficPolicies)),
	)
	btpIndexes := BuildBTPIndexes(
		resources.BackendTrafficPolicies,
		routesToObjects(resources),
		acceptedGateways,
		resources.ListenerSets,
		resources.ReferenceGrants,
		t.GetNamespace,
		t.anyGatewayHasMergeBackendsEnabled(acceptedGateways),
	)
	t.BTPRoutingTypeIndex = btpIndexes.RoutingType
	t.BTPClusterSettingsIndex = btpIndexes.ClusterSettings
	t.BTPRejectedPolicies = btpIndexes.RejectedPolicies

	// Pre-compute which gateways/listeners have a ClientTrafficPolicy-sourced
	// cluster-affecting override, for O(1) lookup during route processing.
	t.CTPClusterSettingsIndex = BuildCTPClusterSettingsIndex(
		resources.ClientTrafficPolicies,
		acceptedGateways,
		resources.ListenerSets,
		resources.ReferenceGrants,
		t.GetNamespace,
		t.anyGatewayHasMergeBackendsEnabled(acceptedGateways),
		t.CTPHTTP1ClientScopeOnly,
	)
	phases.End()

	// Process ListenerSets and attach them to the relevant Gateways
	t.ProcessListenerSets(resources.ListenerSets, acceptedGateways)

	t.ProcessGatewayTLS(acceptedGateways, resources)

	// Process all Listeners for all relevant Gateways.
	phases.Start("GatewayApiTranslator.ProcessListeners",
		attribute.Int("accepted-gateways.count", len(acceptedGateways)),
		attribute.Int("listener-sets.count", len(resources.ListenerSets)),
	)
	t.ProcessListeners(acceptedGateways, xdsIR, infraIR, resources)
	phases.End()

	// Compute ListenerSet status based on listener processing results
	// This should be done after ProcessListeners because ListenerSet status depends on listener processing results
	t.ProcessListenerSetStatus(resources.ListenerSets, acceptedGateways)

	// Process EnvoyPatchPolicies
	envoyPatchPolicies := t.ProcessEnvoyPatchPolicies(resources.EnvoyPatchPolicies, xdsIR)

	// Process all Addresses for all relevant Gateways.
	t.ProcessAddresses(acceptedGateways, xdsIR, infraIR)

	// process all Backends
	backends := t.ProcessBackends(resources.Backends, resources.BackendTLSPolicies)

	// Process all relevant HTTPRoutes.
	phases.Start("GatewayApiTranslator.ProcessHTTPRoutes",
		attribute.Int("http-routes.count", len(resources.HTTPRoutes)),
	)
	httpRoutes := t.ProcessHTTPRoutes(resources.HTTPRoutes, acceptedGateways, resources, xdsIR)
	phases.End()

	// Process all relevant GRPCRoutes.
	phases.Start("GatewayApiTranslator.ProcessGRPCRoutes",
		attribute.Int("grpc-routes.count", len(resources.GRPCRoutes)),
	)
	grpcRoutes := t.ProcessGRPCRoutes(resources.GRPCRoutes, acceptedGateways, resources, xdsIR)
	phases.End()

	// Process all relevant TLSRoutes, TCPRoutes and UDPRoutes. These get no phase span:
	// they are cheap next to the HTTP and GRPC routes on a large cluster.
	tlsRoutes := t.ProcessTLSRoutes(resources.TLSRoutes, acceptedGateways, resources, xdsIR)
	tcpRoutes := t.ProcessTCPRoutes(resources.TCPRoutes, acceptedGateways, resources, xdsIR)
	udpRoutes := t.ProcessUDPRoutes(resources.UDPRoutes, acceptedGateways, resources, xdsIR)

	// Process ClientTrafficPolicies
	phases.Start("GatewayApiTranslator.ProcessClientTrafficPolicies",
		attribute.Int("client-traffic-policies.count", len(resources.ClientTrafficPolicies)),
		attribute.Int("accepted-gateways.count", len(acceptedGateways)),
	)
	clientTrafficPolicies := t.ProcessClientTrafficPolicies(resources, acceptedGateways, xdsIR, infraIR)
	phases.End()

	routes := make([]RouteContext, len(httpRoutes)+len(grpcRoutes)+len(tlsRoutes)+len(tcpRoutes)+len(udpRoutes))
	offset := 0
	for i := range httpRoutes {
		routes[offset+i] = httpRoutes[i]
	}
	offset += len(httpRoutes)
	for i := range grpcRoutes {
		routes[offset+i] = grpcRoutes[i]
	}
	offset += len(grpcRoutes)
	for i := range tlsRoutes {
		routes[offset+i] = tlsRoutes[i]
	}
	offset += len(tlsRoutes)
	for i := range tcpRoutes {
		routes[offset+i] = tcpRoutes[i]
	}
	offset += len(tcpRoutes)
	for i := range udpRoutes {
		routes[offset+i] = udpRoutes[i]
	}

	// Process BackendTrafficPolicies
	phases.Start("GatewayApiTranslator.ProcessBackendTrafficPolicies",
		attribute.Int("backend-traffic-policies.count", len(resources.BackendTrafficPolicies)),
		attribute.Int("relevant-routes.count", len(routes)),
	)
	backendTrafficPolicies := t.ProcessBackendTrafficPolicies(resources, acceptedGateways, routes, xdsIR)
	phases.End()

	// Check for overlapping route matches across all listeners. This must run
	// after BackendTrafficPolicies are applied because a CONNECT upgrade
	// replaces a route's path matcher with Envoy's CONNECT matcher, which
	// changes which routes can overlap.
	// These count the routes that are relevant to our Gateways, which is what the
	// phase actually walks, not the routes in the input, hence the distinct keys.
	phases.Start("GatewayApiTranslator.checkRouteOverlaps",
		attribute.Int("relevant-http-routes.count", len(httpRoutes)),
		attribute.Int("relevant-grpc-routes.count", len(grpcRoutes)),
	)
	t.checkRouteOverlaps(httpRoutes, grpcRoutes, xdsIR)
	phases.End()

	// Runs after BackendTrafficPolicies too, since their load balancer settings can split a
	// rule into one cluster per backendRef.
	t.checkIneffectiveBackendPriority(httpRoutes, grpcRoutes, xdsIR)

	// Process SecurityPolicies
	phases.Start("GatewayApiTranslator.ProcessSecurityPolicies",
		attribute.Int("security-policies.count", len(resources.SecurityPolicies)),
		attribute.Int("relevant-routes.count", len(routes)),
	)
	securityPolicies := t.ProcessSecurityPolicies(
		resources.SecurityPolicies, acceptedGateways, routes, resources, xdsIR)
	phases.End()

	// Process EnvoyExtensionPolicies
	phases.Start("GatewayApiTranslator.ProcessEnvoyExtensionPolicies",
		attribute.Int("envoy-extension-policies.count", len(resources.EnvoyExtensionPolicies)),
		attribute.Int("relevant-routes.count", len(routes)),
	)
	envoyExtensionPolicies := t.ProcessEnvoyExtensionPolicies(
		resources.EnvoyExtensionPolicies, acceptedGateways, routes, resources, xdsIR)
	phases.End()

	extServerPolicies, err := t.ProcessExtensionServerPolicies(
		resources.ExtensionServerPolicies, acceptedGateways, routes, resources, xdsIR)
	if err != nil {
		errs = errors.Join(errs, err)
	}

	// Process global resources that are not tied to a specific listener or route
	if err := t.ProcessGlobalResources(resources, xdsIR, acceptedGateways); err != nil {
		errs = errors.Join(errs, err)
	}

	// Update status of Backend TLS Policies after translating all resources
	t.ProcessBackendTLSPolicyStatus(resources.BackendTLSPolicies)

	// Sort xdsIR based on the Gateway API spec
	sortXdsIRMap(xdsIR)

	// Set custom filter order if EnvoyProxy is set
	// The custom filter order will be applied when generating the HTTP filter chain.
	for _, gateway := range acceptedGateways {
		if gateway.envoyProxy != nil {
			irKey := t.getIRKey(gateway.Gateway)
			xdsIR[irKey].FilterOrder = gateway.envoyProxy.Spec.FilterOrder
		}
	}

	// Add both accepted and failed gateways to the result because we need to update the status of all gateways.
	allGateways := make([]*GatewayContext, 0, len(acceptedGateways)+len(failedGateways))
	allGateways = append(allGateways, acceptedGateways...)
	allGateways = append(allGateways, failedGateways...)

	return newTranslateResult(resources.GatewayClass,
		resources.EnvoyProxyForGatewayClass,
		allGateways, httpRoutes, grpcRoutes, tlsRoutes,
		tcpRoutes, udpRoutes, clientTrafficPolicies, backendTrafficPolicies,
		securityPolicies, resources.BackendTLSPolicies, envoyExtensionPolicies,
		envoyPatchPolicies, extServerPolicies, backends, resources.ListenerSets, xdsIR, infraIR), errs
}

// GetRelevantGateways returns GatewayContexts, containing a copy of the original
// Gateway with the Listener statuses reset.
func (t *Translator) GetRelevantGateways(resources *resource.Resources) (
	acceptedGateways, failedGateways []*GatewayContext,
) {
	envoyproxyMap := make(map[types.NamespacedName]*egv1a1.EnvoyProxy, len(resources.EnvoyProxiesForGateways)+1)
	envoyproxyValidationErrorMap := make(map[types.NamespacedName]error, len(resources.EnvoyProxiesForGateways))
	// Invalid fields don't reject the EnvoyProxy; they are unset and reported as a warning.
	envoyproxyInvalidFieldsMap := make(map[types.NamespacedName][]validation.InvalidField, len(resources.EnvoyProxiesForGateways))

	for _, ep := range resources.EnvoyProxiesForGateways {
		key := utils.NamespacedName(ep)
		envoyproxyMap[key] = ep
		invalidFields, err := t.validateEnvoyProxy(ep)
		if err != nil {
			envoyproxyValidationErrorMap[key] = err
		}
		if len(invalidFields) > 0 {
			envoyproxyInvalidFieldsMap[key] = invalidFields
		}
	}

	// if EnvoyProxy not found, provider layer set GC status to not accepted.
	// if EnvoyProxy found but invalid, set GC status to not accepted,
	// otherwise set GC status to accepted.
	if ep := resources.EnvoyProxyForGatewayClass; ep != nil {
		var ancestor *gwapiv1.ParentReference
		// TODO: remove this nil check after we update all the testdata.
		if resources.GatewayClass != nil {
			ancestor = &gwapiv1.ParentReference{
				Group: GroupPtr(gwapiv1.GroupName),
				Kind:  KindPtr(resource.KindGatewayClass),
				Name:  gwapiv1.ObjectName(resources.GatewayClass.Name),
			}
		}

		invalidFields, err := t.validateEnvoyProxy(ep)
		if err != nil {
			envoyproxyValidationErrorMap[utils.NamespacedName(ep)] = err
			t.Logger.Error(err, "Skipping GatewayClass because EnvoyProxy is invalid",
				"gatewayclass", t.GatewayClassName,
				"envoyproxy", ep.Name, "namespace", ep.Namespace)
			status.SetGatewayClassAccepted(resources.GatewayClass,
				false, string(gwapiv1.GatewayClassReasonInvalidParameters),
				fmt.Sprintf("%s: %v", status.MsgGatewayClassInvalidParams, err))

			status.UpdateEnvoyProxyStatusAccepted(ep, ancestor,
				egv1a1.EnvoyProxyReasonInvalidParameters, err.Error())
			// The EnvoyProxy is not applied at all, so no warning about it applies either.
			status.SetEnvoyProxyWarnings(ep, ancestor)
		} else {
			// TODO: remove this nil check after we update all the testdata.
			if resources.GatewayClass != nil {
				status.SetGatewayClassAccepted(
					resources.GatewayClass,
					true,
					string(gwapiv1.GatewayClassReasonAccepted),
					status.MsgValidGatewayClass)
			}

			key := utils.NamespacedName(ep)
			envoyproxyMap[key] = ep
			// we didn't append to envoyproxyValidatioErrorMap because it's valid.

			status.UpdateEnvoyProxyStatusAccepted(ep, ancestor,
				egv1a1.EnvoyProxyReasonAccepted, "EnvoyProxy has been accepted.")
			if len(invalidFields) > 0 {
				t.Logger.Info("Ignoring invalid EnvoyProxy fields",
					"envoyproxy", ep.Name, "namespace", ep.Namespace, "error", errors.Join(fieldErrors(invalidFields)...).Error())
			}
			t.setEnvoyProxyWarnings(ep, ancestor, invalidFields)
		}
	}

	for _, gateway := range resources.Gateways {
		if gateway == nil {
			// Should not happen
			panic("received nil gateway")
		}

		logKeysAndValues := []any{
			"namespace", gateway.Namespace, "name", gateway.Name,
		}
		if gateway.Spec.GatewayClassName != t.GatewayClassName {
			t.Logger.Info("Skipping Gateway because GatewayClassName doesn't match", logKeysAndValues...)
			continue
		}

		gCtx := &GatewayContext{
			Gateway: gateway,
		}
		if err := gCtx.attachEnvoyProxy(resources, envoyproxyMap); err != nil {
			t.Logger.Error(err, "Error attaching EnvoyProxy", logKeysAndValues...)
			// TODO - Add error to envoy proxy status message.
		} else if gCtx.envoyProxy != nil {
			// Debug logging to inspect the final merged EnvoyProxy configuration
			if logV := t.Logger.V(1); logV.Enabled() {
				spec, _ := json.Marshal(gCtx.envoyProxy.Spec)
				logV.Info("Merged EnvoyProxy configuration", append([]any{"merged_config", string(spec)}, logKeysAndValues...)...)
			}
		}

		if IsMergeGatewaysEnabled(resources) && t.isMergeBackendsEnabledForGateway(gCtx) {
			failedGateways = append(failedGateways, gCtx)
			status.UpdateGatewayStatusNotAccepted(gCtx.Gateway, gwapiv1.GatewayReasonInvalidParameters,
				"mergeGateways and mergeBackends cannot both be enabled")
			continue
		}

		// Gateways that are not accepted by the controller because they reference an invalid EnvoyProxy.
		if status.GatewayNotAccepted(gCtx.Gateway) {
			failedGateways = append(failedGateways, gCtx)
			t.Logger.Info("EnvoyProxy for Gateway not found ", logKeysAndValues...)
			continue
		}

		var ancestor *gwapiv1.ParentReference
		if gCtx.envoyProxyFromGateway {
			// didn't need to update EnvoyProxy status if it's inherited
			//  from GatewayClass/EnvoyGateway.
			ancestor = &gwapiv1.ParentReference{
				Group:     GroupPtr(gwapiv1.GroupName),
				Kind:      KindPtr(resource.KindGateway),
				Name:      gwapiv1.ObjectName(gateway.Name),
				Namespace: NamespacePtr(gateway.Namespace),
			}
		}

		if ep := gCtx.envoyProxy; ep != nil {
			key := utils.NamespacedName(ep)
			if err, exits := envoyproxyValidationErrorMap[key]; exits {
				failedGateways = append(failedGateways, gCtx)
				t.Logger.Info("EnvoyProxy for Gateway invalid", logKeysAndValues...)
				status.UpdateGatewayStatusNotAccepted(gCtx.Gateway, gwapiv1.GatewayReasonInvalidParameters,
					fmt.Sprintf("%s: %v", "Invalid parametersRef:", err.Error()))

				if gCtx.envoyProxyFromGateway {
					status.UpdateEnvoyProxyStatusAccepted(gCtx.gatewayEnvoyProxy, ancestor,
						egv1a1.EnvoyProxyReasonInvalidParameters, err.Error())
					// The EnvoyProxy is not applied at all, so no warning about it applies either.
					status.SetEnvoyProxyWarnings(gCtx.gatewayEnvoyProxy, ancestor)
				}
				continue
			}

			// The status is set on the EnvoyProxy as provided by the user rather than on the
			// merged and sanitized one, which is only used for translation.
			if gwEP := gCtx.gatewayEnvoyProxy; gCtx.envoyProxyFromGateway {
				status.UpdateEnvoyProxyStatusAccepted(gwEP, ancestor,
					egv1a1.EnvoyProxyReasonAccepted, "EnvoyProxy has been accepted.")
				invalidFields := envoyproxyInvalidFieldsMap[utils.NamespacedName(gwEP)]
				if len(invalidFields) > 0 {
					t.Logger.Info("Ignoring invalid EnvoyProxy fields", append(logKeysAndValues,
						"error", errors.Join(fieldErrors(invalidFields)...).Error())...)
				}
				t.setEnvoyProxyWarnings(gwEP, ancestor, invalidFields,
					status.UnsupportedFieldsWarning(gatewayUnsupportedFieldsUsedInEnvoyProxy(gwEP, resources.EnvoyProxyForGatewayClass)))
			}
		}

		if addrType := unsupportedAddressType(gateway); addrType != nil {
			failedGateways = append(failedGateways, gCtx)
			t.Logger.Info("Gateway has unsupported address type", logKeysAndValues...)
			status.UpdateGatewayStatusNotAccepted(gCtx.Gateway, gwapiv1.GatewayReasonUnsupportedAddress,
				fmt.Sprintf("Gateway has an address with an unsupported type: %s", *addrType))
			continue
		}

		// we cannot do this early, otherwise there's an error when updating status.
		gCtx.ResetListeners()
		acceptedGateways = append(acceptedGateways, gCtx)
	}
	return acceptedGateways, failedGateways
}

// setEnvoyProxyWarnings sets the Warning condition on the ancestor status of ep, combining
// every reason the EnvoyProxy is warned about, including any extra warnings that only apply where
// it is referenced, or removes it when there is none.
func (t *Translator) setEnvoyProxyWarnings(ep *egv1a1.EnvoyProxy, ancestor *gwapiv1.ParentReference,
	invalidFields []validation.InvalidField, extra ...*status.EnvoyProxyWarning,
) {
	pre := []*status.EnvoyProxyWarning{status.DeprecatedFieldsWarning(deprecatedFieldsUsedInEnvoyProxy(ep))}
	if t.EnvoyProxyPatchDisabled {
		pre = append(pre, status.PatchDisabledWarning(disabledPatchFieldsUsedInEnvoyProxy(ep)))
	}
	status.SetEnvoyProxyWarnings(ep, ancestor, envoyProxyWarningList(pre, invalidFields, extra)...)
	t.recordEnvoyProxyWarnings(ep, ancestor, pre, invalidFields, extra)
}

// envoyProxyWarningList assembles the warnings of an EnvoyProxy: the invalid fields in the middle, so
// the fields a later phase adds extend that list rather than repeat its heading.
func envoyProxyWarningList(pre []*status.EnvoyProxyWarning, invalidFields []validation.InvalidField,
	post []*status.EnvoyProxyWarning,
) []*status.EnvoyProxyWarning {
	warnings := make([]*status.EnvoyProxyWarning, 0, len(pre)+1+len(post))
	warnings = append(warnings, pre...)
	warnings = append(warnings, status.InvalidFieldsWarning(invalidFields))
	warnings = append(warnings, post...)
	return warnings
}

// envoyProxyWarnings is the Warning condition computed for one EnvoyProxy ancestor, together with
// the fields a later phase found to be ignored.
type envoyProxyWarnings struct {
	ep       *egv1a1.EnvoyProxy
	ancestor *gwapiv1.ParentReference
	// pre and post are the warnings around the invalid fields, in the order they are set.
	pre  []*status.EnvoyProxyWarning
	post []*status.EnvoyProxyWarning
	// invalid are the EnvoyProxy fields validation ignored.
	invalid []validation.InvalidField
	// ignored are the fields listener processing ignored, which are not set yet.
	ignored []validation.InvalidField
}

// recordEnvoyProxyWarnings remembers the warnings set on ep for ancestor, so
// flushEnvoyProxyWarnings can write the same warnings plus the fields found later in one go.
func (t *Translator) recordEnvoyProxyWarnings(ep *egv1a1.EnvoyProxy, ancestor *gwapiv1.ParentReference,
	pre []*status.EnvoyProxyWarning, invalid []validation.InvalidField, post []*status.EnvoyProxyWarning,
) {
	if ep == nil || ancestor == nil {
		return
	}
	if w := t.findEnvoyProxyWarnings(ep, ancestor); w != nil {
		w.pre, w.invalid, w.post = pre, invalid, post
		return
	}
	t.envoyProxyWarnings = append(t.envoyProxyWarnings, &envoyProxyWarnings{
		ep:       ep,
		ancestor: ancestor,
		pre:      pre,
		invalid:  invalid,
		post:     post,
	})
}

// recordIgnoredFields records fields that listener processing ignored on ep for ancestor.
func (t *Translator) recordIgnoredFields(ep *egv1a1.EnvoyProxy, ancestor *gwapiv1.ParentReference,
	fields ...validation.InvalidField,
) {
	if ep == nil || ancestor == nil || len(fields) == 0 {
		return
	}
	w := t.findEnvoyProxyWarnings(ep, ancestor)
	if w == nil {
		// no earlier phase warned about this EnvoyProxy, so nothing was written for it yet.
		w = &envoyProxyWarnings{ep: ep, ancestor: ancestor}
		t.envoyProxyWarnings = append(t.envoyProxyWarnings, w)
	}
	// Gateways sharing an EnvoyProxy report the same field, so keep it once.
	w.ignored = appendUniqueFields(w.ignored, fields...)
}

func appendUniqueFields(to []validation.InvalidField, fields ...validation.InvalidField) []validation.InvalidField {
	for _, field := range fields {
		if !slices.ContainsFunc(to, func(f validation.InvalidField) bool { return f.Error() == field.Error() }) {
			to = append(to, field)
		}
	}
	return to
}

func (t *Translator) findEnvoyProxyWarnings(ep *egv1a1.EnvoyProxy, ancestor *gwapiv1.ParentReference) *envoyProxyWarnings {
	for _, w := range t.envoyProxyWarnings {
		if w.ep == ep && sameAncestorRef(w.ancestor, ancestor) {
			return w
		}
	}
	return nil
}

// flushEnvoyProxyWarnings sets the Warning condition of each EnvoyProxy ancestor once, including
// the fields listener processing ignored, and logs the ignored fields of each EnvoyProxy once.
func (t *Translator) flushEnvoyProxyWarnings() {
	// a shared EnvoyProxy has an entry per ancestor, so log it once with the fields of all of them.
	var proxies []*egv1a1.EnvoyProxy
	ignored := map[*egv1a1.EnvoyProxy][]validation.InvalidField{}
	for _, w := range t.envoyProxyWarnings {
		if len(w.ignored) == 0 {
			continue
		}
		invalid := slices.Concat(w.invalid, w.ignored)
		status.SetEnvoyProxyWarnings(w.ep, w.ancestor, envoyProxyWarningList(w.pre, invalid, w.post)...)
		if _, ok := ignored[w.ep]; !ok {
			proxies = append(proxies, w.ep)
		}
		ignored[w.ep] = appendUniqueFields(ignored[w.ep], w.ignored...)
	}
	for _, ep := range proxies {
		t.Logger.Info("Ignoring invalid telemetry configuration in the referenced EnvoyProxy",
			"envoyproxy", ep.Name, "namespace", ep.Namespace,
			"error", errors.Join(fieldErrors(ignored[ep])...).Error())
	}
	t.envoyProxyWarnings = nil
}

// sameAncestorRef reports whether a and b identify the same ancestor.
func sameAncestorRef(a, b *gwapiv1.ParentReference) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptr.Deref(a.Group, "") == ptr.Deref(b.Group, "") &&
		ptr.Deref(a.Kind, "") == ptr.Deref(b.Kind, "") &&
		ptr.Deref(a.Namespace, "") == ptr.Deref(b.Namespace, "") &&
		a.Name == b.Name
}

// gatewayUnsupportedFieldsUsedInEnvoyProxy returns the fields set on the given EnvoyProxy that
// only take effect on an EnvoyProxy referenced by a GatewayClass, so callers can surface that
// they were ignored on an EnvoyProxy referenced by a Gateway. It returns nothing when the
// GatewayClass references the same EnvoyProxy, because the fields do take effect there.
func gatewayUnsupportedFieldsUsedInEnvoyProxy(ep, classEP *egv1a1.EnvoyProxy) []string {
	if classEP != nil && utils.NamespacedName(classEP) == utils.NamespacedName(ep) {
		return nil
	}
	var fields []string
	// MergeGateways is only read from the GatewayClass's EnvoyProxy, see IsMergeGatewaysEnabled.
	if ep.Spec.MergeGateways != nil {
		fields = append(fields, "spec.mergeGateways")
	}
	return fields
}

// validateEnvoyProxy returns the fields of ep that are invalid but can be unset, and an error
// if ep is unusable as a whole.
func (t *Translator) validateEnvoyProxy(ep *egv1a1.EnvoyProxy) ([]validation.InvalidField, error) {
	invalidFields, err := validation.ValidateEnvoyProxyFields(ep)
	if err != nil {
		return invalidFields, err
	}

	if err := t.BootstrapValidator.Validate(ep.Spec.Bootstrap); err != nil {
		return invalidFields, err
	}

	return invalidFields, nil
}

func fieldErrors(fields []validation.InvalidField) []error {
	errs := make([]error, 0, len(fields))
	for _, f := range fields {
		errs = append(errs, f)
	}
	return errs
}

func deprecatedFieldsUsedInEnvoyProxy(ep *egv1a1.EnvoyProxy) map[string]status.DeprecatedField {
	deprecatedFields := make(map[string]status.DeprecatedField)
	deprecation.AddDeprecatedEnvoyProxySpecFields(deprecatedFields, "spec", &ep.Spec, false)
	return deprecatedFields
}

// disabledPatchFieldsUsedInEnvoyProxy returns the Kubernetes resource `patch`
// fields configured on the given EnvoyProxy's Kubernetes provider settings, so
// callers can surface which ones were ignored when patching is disabled.
func disabledPatchFieldsUsedInEnvoyProxy(ep *egv1a1.EnvoyProxy) []string {
	var fields []string
	if ep.Spec.Provider == nil || ep.Spec.Provider.Kubernetes == nil {
		return fields
	}

	kube := ep.Spec.Provider.Kubernetes
	if kube.EnvoyDeployment != nil && kube.EnvoyDeployment.Patch != nil {
		fields = append(fields, "spec.provider.kubernetes.envoyDeployment.patch")
	}
	if kube.EnvoyDaemonSet != nil && kube.EnvoyDaemonSet.Patch != nil {
		fields = append(fields, "spec.provider.kubernetes.envoyDaemonSet.patch")
	}
	if kube.EnvoyService != nil && kube.EnvoyService.Patch != nil {
		fields = append(fields, "spec.provider.kubernetes.envoyService.patch")
	}
	if kube.EnvoyHpa != nil && kube.EnvoyHpa.Patch != nil {
		fields = append(fields, "spec.provider.kubernetes.envoyHpa.patch")
	}
	if kube.EnvoyPDB != nil && kube.EnvoyPDB.Patch != nil {
		fields = append(fields, "spec.provider.kubernetes.envoyPDB.patch")
	}

	return fields
}

// InitIRs checks if mergeGateways is enabled in EnvoyProxy config and initializes XdsIR and InfraIR maps with adequate keys.
func (t *Translator) InitIRs(acceptedGateways, failedGateways []*GatewayContext) (map[string]*ir.Xds, map[string]*ir.Infra) {
	xdsIR := make(resource.XdsIRMap)
	infraIR := make(resource.InfraIRMap)

	for _, gateway := range acceptedGateways {
		irKey, gwXdsIR, gwInfraIR := t.buildIR(gateway)
		// save the IR references in the map before the translation starts
		xdsIR[irKey] = gwXdsIR
		infraIR[irKey] = gwInfraIR
	}

	// we need to build IRs for failed gateways to avoid delete event to Infra IR,
	// which will cause the deletion of infra resources managed by the failed gateways.
	for _, gtw := range failedGateways {
		irKey, gwXdsIR, gwInfraIR := t.buildIR(gtw)
		// Carry the EnvoyProxy config so the xDS server keeps authorizing the
		// custom service account of workloads surviving a failed translation;
		// ProcessListeners only populates it for accepted gateways.
		if t.GatewayNamespaceMode {
			gwInfraIR.Proxy.Config = gtw.envoyProxy
		}
		// save the IR references in the map before the translation starts
		xdsIR[irKey] = gwXdsIR
		infraIR[irKey] = gwInfraIR
	}

	return xdsIR, infraIR
}

func (t *Translator) buildIR(gateway *GatewayContext) (string, *ir.Xds, *ir.Infra) {
	gwXdsIR := &ir.Xds{}
	gwInfraIR := ir.NewInfra()
	labels := infrastructureLabels(gateway.Gateway)
	annotations := infrastructureAnnotations(gateway.Gateway)
	gwInfraIR.Proxy.GetProxyMetadata().Annotations = annotations

	irKey := t.IRKey(types.NamespacedName{Namespace: gateway.Namespace, Name: gateway.Name})
	if t.MergeGateways {
		maps.Copy(labels, GatewayClassOwnerLabel(string(t.GatewayClassName)))
		gwInfraIR.Proxy.GetProxyMetadata().Labels = labels
	} else {
		maps.Copy(labels, GatewayOwnerLabels(gateway.Namespace, gateway.Name))
		gwInfraIR.Proxy.GetProxyMetadata().Labels = labels
	}

	gwInfraIR.Proxy.Name = irKey
	gwInfraIR.Proxy.Namespace = t.ControllerNamespace
	gwInfraIR.Proxy.GetProxyMetadata().OwnerReference = &ir.ResourceMetadata{
		Kind: resource.KindGatewayClass,
		Name: string(t.GatewayClassName),
	}
	if t.GatewayNamespaceMode {
		gwInfraIR.Proxy.Name = gateway.Name
		gwInfraIR.Proxy.Namespace = gateway.Namespace
		gwInfraIR.Proxy.GetProxyMetadata().OwnerReference = &ir.ResourceMetadata{
			Kind: resource.KindGateway,
			Name: gateway.Name,
		}
	}

	return irKey, gwXdsIR, gwInfraIR
}

// routesToObjects collects all route types from Resources into a single []client.Object slice.
func routesToObjects(resources *resource.Resources) []client.Object {
	out := make([]client.Object, 0,
		len(resources.HTTPRoutes)+len(resources.GRPCRoutes)+
			len(resources.TLSRoutes)+len(resources.TCPRoutes)+len(resources.UDPRoutes))
	for _, r := range resources.HTTPRoutes {
		out = append(out, r)
	}
	for _, r := range resources.GRPCRoutes {
		out = append(out, r)
	}
	for _, r := range resources.TLSRoutes {
		out = append(out, r)
	}
	for _, r := range resources.TCPRoutes {
		out = append(out, r)
	}
	for _, r := range resources.UDPRoutes {
		out = append(out, r)
	}
	return out
}

// IsServiceRouting determines if Service ClusterIP routing should be used.
// It follows the priority hierarchy:
//  1. Translator.EndpointRoutingDisabled (for tests) - if true, always use Service routing
//  2. BTP RoutingType - per-route/gateway override
//  3. EnvoyProxy RoutingType - cluster-wide setting
//  4. Default: Endpoint routing
func (t *Translator) IsServiceRouting(envoyProxy *egv1a1.EnvoyProxy, btpRoutingType *egv1a1.RoutingType) bool {
	if t.EndpointRoutingDisabled {
		return true
	}

	// BTP RoutingType has priority over EnvoyProxy
	if btpRoutingType != nil {
		switch *btpRoutingType {
		case egv1a1.ServiceRoutingType:
			return true
		case egv1a1.EndpointRoutingType:
			return false
		}
	}

	// Fall back to EnvoyProxy RoutingType
	if envoyProxy != nil && envoyProxy.Spec.RoutingType != nil && *envoyProxy.Spec.RoutingType == egv1a1.ServiceRoutingType {
		return true
	}
	return false
}

func unsupportedAddressType(gateway *gwapiv1.Gateway) *gwapiv1.AddressType {
	for _, addr := range gateway.Spec.Addresses {
		if addr.Type != nil &&
			*addr.Type != gwapiv1.IPAddressType &&
			*addr.Type != gwapiv1.HostnameAddressType {
			return addr.Type
		}
	}
	return nil
}

func infrastructureAnnotations(gtw *gwapiv1.Gateway) map[string]string {
	if gtw.Spec.Infrastructure != nil && len(gtw.Spec.Infrastructure.Annotations) > 0 {
		res := make(map[string]string)
		for k, v := range gtw.Spec.Infrastructure.Annotations {
			res[string(k)] = string(v)
		}
		return res
	}
	return nil
}

func infrastructureLabels(gtw *gwapiv1.Gateway) map[string]string {
	res := make(map[string]string)
	if gtw.Spec.Infrastructure != nil {
		for k, v := range gtw.Spec.Infrastructure.Labels {
			res[string(k)] = string(v)
		}
	}
	return res
}

// XdsIR and InfraIR map keys by default are {GatewayNamespace}/{GatewayName}, but if mergeGateways is set, they are merged under {GatewayClassName} key.
func (t *Translator) getIRKey(gateway *gwapiv1.Gateway) string {
	return t.IRKey(types.NamespacedName{
		Namespace: gateway.Namespace,
		Name:      gateway.Name,
	})
}

func (t *Translator) IRKey(gatewayNN types.NamespacedName) string {
	if t.MergeGateways {
		return string(t.GatewayClassName)
	}
	return irStringKey(gatewayNN.Namespace, gatewayNN.Name)
}
