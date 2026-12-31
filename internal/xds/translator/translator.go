// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	protobuf "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	extensionTypes "github.com/envoyproxy/gateway/internal/extension/types"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/traces/phase"
	"github.com/envoyproxy/gateway/internal/utils"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

const (
	AuthorityHeaderKey = ":authority"
	// The dummy cluster name for TCP/UDP listeners that have no routes
	emptyClusterName = "EmptyCluster"
)

// The dummy cluster for TCP/UDP listeners that have no routes
var emptyRouteCluster = &clusterv3.Cluster{
	Name:                 emptyClusterName,
	ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
}

var tracer = otel.Tracer("envoy-gateway/xds/translator")

// countIRHTTPRoutes returns the total number of IR routes across all the HTTP
// listeners. This is not the number of HTTPRoute resources: the Gateway API
// translator expands each rule into its own IR route and folds GRPCRoutes into the
// same listeners, hence the distinct ir- prefix on the attribute key.
//
// Nil listeners are skipped: instrumentation must not be the first thing to panic on
// a malformed IR, otherwise it moves the failure ahead of the phase that reports it.
func countIRHTTPRoutes(listeners []*ir.HTTPListener) int {
	var routes int
	for _, l := range listeners {
		if l == nil {
			continue
		}
		routes += len(l.Routes)
	}
	return routes
}

// xdsResourceCountAttrs reports how many resources of each type the table holds. The
// same set of keys is always emitted, so the counts of two builds are comparable.
func xdsResourceCountAttrs(tCtx *types.ResourceVersionTable) []attribute.KeyValue {
	countedTypes := []struct {
		key     string
		xdsType resourcev3.Type
	}{
		{"listeners", resourcev3.ListenerType},
		{"route-configurations", resourcev3.RouteType},
		{"clusters", resourcev3.ClusterType},
		{"endpoints", resourcev3.EndpointType},
		{"secrets", resourcev3.SecretType},
	}

	attrs := make([]attribute.KeyValue, 0, len(countedTypes)+1)
	for _, ct := range countedTypes {
		attrs = append(attrs, attribute.Int("xds-resources."+ct.key+".count", len(tCtx.XdsResources[ct.xdsType])))
	}

	// Counted over the whole table so that resource types not listed above, for
	// example those injected by an extension server, are still reflected.
	var total int
	for _, resources := range tCtx.XdsResources {
		total += len(resources)
	}

	return append(attrs, attribute.Int("xds-resources.total.count", total))
}

// ExtensionHookStats accumulates extension server hook call counts and durations
// across a single Translate() call. Reset at the start of every Translate() call.
type ExtensionHookStats struct {
	RouteCallCount    int64
	RouteDuration     time.Duration
	VHostCallCount    int64
	VHostDuration     time.Duration
	ListenerCallCount int64
	ListenerDuration  time.Duration
}

// Translator translates the xDS IR into xDS resources.
type Translator struct {
	// ControllerNamespace is the namespace of the Gateway API controller
	ControllerNamespace string

	// ProxyInfraName and ProxyInfraNamespace identify the data plane the xDS IR is translated for.
	ProxyInfraName      string
	ProxyInfraNamespace string

	// DNSDomain is the DNS domain used by k8s services. Defaults to "cluster.local".
	DNSDomain string

	// GlobalRateLimit holds the global rate limit settings
	// required during xds translation.
	GlobalRateLimit *GlobalRateLimitSettings

	// ExtensionManager holds the config for interacting with extensions when generating xDS
	// resources. Only required during xds translation.
	ExtensionManager *extensionTypes.Manager

	// FilterOrder holds the custom order of the HTTP filters
	FilterOrder []egv1a1.FilterPosition

	// RuntimeFlag holds the feature flags for the translator.
	RuntimeFlags *egv1a1.RuntimeFlags

	Logger logging.Logger

	// backendIndex resolves BackendClusterRef.Name against the current Translate() call's
	// xdsIR.BackendClusters registry. Rebuilt at the start of every Translate() call.
	backendIndex backendClusterIndex

	// extensionIndex resolves UnstructuredRef.Name against the current Translate() call's
	// xdsIR.ExtensionResources registry. Rebuilt at the start of every Translate() call.
	extensionIndex extensionResourceIndex

	// caIndex resolves TLSCACertificate.Digest against the current Translate() call's
	// xdsIR.CACertificates registry. Rebuilt at the start of every Translate() call.
	caIndex caCertificateIndex

	// clientCertIndex resolves name-only client certificates against the current Translate()
	// call's xdsIR.ClientCertificates registry. Rebuilt at the start of every Translate() call.
	clientCertIndex clientCertificateIndex

	// listenerDrainType is the drain type of the TCP listeners. Rebuilt at the start of every
	// Translate() call.
	listenerDrainType listenerv3.Listener_DrainType

	// ExtensionStats accumulates extension hook call counts and durations across a
	// single Translate() call. Written by processExtension* functions in extension.go;
	// read after Translate() returns to emit span attributes.
	ExtensionStats ExtensionHookStats
}

func (t *Translator) xdsNameSchemeV2() bool {
	if t.RuntimeFlags == nil {
		return false
	}
	return apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.XDSNameSchemeV2)
}

// clusterHTTP1Settings returns the http1 settings to seed into backend clusters.
// When ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly is enabled, returns nil —
// CTP http1 fields apply to the client connection only and must not configure backend
// HTTP/1 protocol settings. Remove this method when that runtime flag is removed.
// Listener-only fields (HTTP10, IgnoredUpgradeTypes, DisableSafeMaxConnectionDuration)
// are stripped unconditionally. A non-nil return value acts as a sentinel that forces
// explicit HTTP/1 protocol selection on the cluster.
// nil is returned when s is nil, when the runtime flag applies HTTP/1 settings to
// clients only, or when only listener-only fields are set (preserving legacy behavior
// where those fields did not affect upstream protocol selection).
func (t *Translator) clusterHTTP1Settings(s *ir.HTTP1Settings) *ir.HTTP1Settings {
	if s == nil {
		return nil
	}
	if t.RuntimeFlags != nil && apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly) {
		return nil
	}
	// Strip listener-only fields; keep only cluster-relevant ones.
	stripped := ir.HTTP1Settings{
		EnableTrailers:     s.EnableTrailers,
		PreserveHeaderCase: s.PreserveHeaderCase,
	}
	// Only return a non-nil sentinel when at least one cluster-relevant field is
	// set. If the CTP block contained only listener-only fields (e.g. ignoredUpgradeTypes,
	// disableSafeMaxConnectionDuration) or explicitly-false trailer/case values,
	// returning nil preserves the pre-flag behavior where those configurations did
	// not affect upstream protocol selection.
	if !stripped.EnableTrailers && !stripped.PreserveHeaderCase && s.HTTP10 == nil {
		return nil
	}
	return &stripped
}

type GlobalRateLimitSettings struct {
	// ServiceURL is the URL of the global
	// rate limit service.
	ServiceURL string

	// Timeout specifies the timeout period for the proxy to access the ratelimit server
	// If not set, timeout is 20000000(20ms).
	Timeout time.Duration

	// FailClosed is a switch used to control the flow of traffic
	// when the response from the ratelimit server cannot be obtained.
	FailClosed bool
}

// Translate translates the XDS IR into xDS resources.
// The ctx is only used to record tracing spans for the expensive phases of the
// translation, it does not cancel an in-flight translation.
func (t *Translator) Translate(ctx context.Context, xdsIR *ir.Xds) (*types.ResourceVersionTable, error) {
	if xdsIR == nil {
		return nil, errors.New("ir is nil")
	}

	// Record what this translation is about to chew through on the enclosing span, so
	// that a slow build can be told apart from a build of a bigger input. This covers
	// the whole input, including the phases below that are too cheap to get a span.
	irHTTPRoutes := 0
	if span := trace.SpanFromContext(ctx); span.IsRecording() {
		irHTTPRoutes = countIRHTTPRoutes(xdsIR.HTTP)
		span.SetAttributes(
			attribute.Int("http-listeners.count", len(xdsIR.HTTP)),
			attribute.Int("ir-http-routes.count", irHTTPRoutes),
			attribute.Int("tcp-listeners.count", len(xdsIR.TCP)),
			attribute.Int("udp-listeners.count", len(xdsIR.UDP)),
			attribute.Int("backend-clusters.count", len(xdsIR.BackendClusters)),
			attribute.Int("envoy-patch-policies.count", len(xdsIR.EnvoyPatchPolicies)),
			attribute.Int("extension-server-policies.count", len(xdsIR.ExtensionServerPolicies)),
		)
	}

	// Each phase ends its own span; the deferred call closes and marks the phase that
	// was in flight when a phase panics, so the failing phase stays in the trace.
	phases := phase.NewTracker(ctx, tracer)
	defer phases.EndInFlight()

	t.backendIndex = newBackendClusterIndex(xdsIR)
	t.extensionIndex = newExtensionResourceIndex(xdsIR)
	t.caIndex = newCACertificateIndex(xdsIR)
	t.clientCertIndex = newClientCertificateIndex(xdsIR)
	t.listenerDrainType = buildListenerDrainType(xdsIR.DrainStrategy)
	t.ExtensionStats = ExtensionHookStats{}

	tCtx := new(types.ResourceVersionTable)
	// The fast path doesn't run the Endpoints hook, and the hook names no target,
	// so keep no contexts while it is registered.
	if apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.EndpointFastPath) && !t.hasEndpointsHook() {
		tCtx.EndpointContexts = make(types.EndpointContexts)
	}
	tCtx.EnableClusterIndex()

	// xDS translation is done in a best-effort manner, so we collect all errors
	// and return them at the end.
	//
	// Reasoning: The validation in the CRD validation and API Gateway API
	// translator should already catch most errors, there are just few rare cases
	// where xDS translation can fail, for example, failed to call an extension
	// hook or failed to patch an EnvoyPatchPolicy. In those cases, we don't want
	// to fail the entire xDS translation to panic users, but instead, we want
	// to collect all errors and reflect them in the status of the CRDs.
	var errs error

	if err := t.processHTTPReadyListenerXdsTranslation(tCtx, xdsIR.ReadyListener); err != nil {
		errs = errors.Join(errs, err)
	}

	phases.Start("XdsTranslator.processHTTPListenerXdsTranslation",
		attribute.Int("http-listeners.count", len(xdsIR.HTTP)),
		attribute.Int("ir-http-routes.count", irHTTPRoutes),
	)
	if err := t.processHTTPListenerXdsTranslation(
		tCtx, xdsIR.HTTP, xdsIR.AccessLog, xdsIR.Tracing, xdsIR.Metrics, xdsIR.HealthCheckLog); err != nil {
		errs = errors.Join(errs, err)
	}
	phases.SetAttributes(
		attribute.Int64("extension.hook.route_call_count", t.ExtensionStats.RouteCallCount),
		attribute.Float64("extension.hook.route_duration_ms", float64(t.ExtensionStats.RouteDuration.Microseconds())/1000.0),
		attribute.Int64("extension.hook.vhost_call_count", t.ExtensionStats.VHostCallCount),
		attribute.Float64("extension.hook.vhost_duration_ms", float64(t.ExtensionStats.VHostDuration.Microseconds())/1000.0),
	)
	phases.End()

	// The TCP and UDP listeners get no phase span: they are cheap next to the HTTP
	// listeners on a large cluster. Their input sizes are on the enclosing span, so a
	// cluster where that assumption does not hold is still visible.
	if err := t.processTCPListenerXdsTranslation(tCtx, xdsIR.TCP, xdsIR.AccessLog, xdsIR.Metrics, xdsIR.HealthCheckLog); err != nil {
		errs = errors.Join(errs, err)
	}

	if err := t.processUDPListenerXdsTranslation(tCtx, xdsIR.UDP, xdsIR.AccessLog, xdsIR.Metrics, xdsIR.HealthCheckLog); err != nil {
		errs = errors.Join(errs, err)
	}

	// This span stays at zero duration when no extension server is loaded, which is
	// itself the answer to "are the extension hooks in play?". The hook runs once per
	// generated xDS listener, which is what drives its duration, not the IR listeners.
	phases.Start("XdsTranslator.notifyExtensionServerAboutListeners",
		attribute.Int("xds-resources.listeners.count", len(tCtx.XdsResources[resourcev3.ListenerType])),
	)
	if err := t.notifyExtensionServerAboutListeners(tCtx, xdsIR); err != nil {
		errs = errors.Join(errs, err)
	}
	phases.SetAttributes(
		attribute.Int64("extension.hook.listener_call_count", t.ExtensionStats.ListenerCallCount),
		attribute.Float64("extension.hook.listener_duration_ms", float64(t.ExtensionStats.ListenerDuration.Microseconds())/1000.0),
	)
	phases.End()

	phases.Start("XdsTranslator.processMergedBackendClusters",
		attribute.Int("backend-clusters.count", len(xdsIR.BackendClusters)),
	)
	if err := t.processMergedBackendClusters(tCtx, xdsIR); err != nil {
		errs = errors.Join(errs, err)
	}
	phases.End()

	if err := patchExtensionBackendResources(tCtx, xdsIR.ExtensionBackends); err != nil {
		errs = errors.Join(errs, err)
	}

	if err := processClusterForAccessLog(tCtx, xdsIR.AccessLog, xdsIR.Metrics, xdsIR.HealthCheckLog); err != nil {
		errs = errors.Join(errs, err)
	}

	if err := processSDSClusters(tCtx, xdsIR); err != nil {
		errs = errors.Join(errs, err)
	}

	if err := processClusterForTracing(tCtx, xdsIR.Tracing, xdsIR.Metrics, xdsIR.HealthCheckLog); err != nil {
		errs = errors.Join(errs, err)
	}

	if err := processServiceCluster(tCtx, xdsIR); err != nil {
		errs = errors.Join(errs, err)
	}

	// Patch global resources that are shared across listeners and routes.
	// - the envoy client certificate
	// - the OIDC HMAC secret
	// - the rate limit server cluster
	if err := t.patchGlobalResources(tCtx, xdsIR); err != nil {
		errs = errors.Join(errs, err)
	}

	// Resource construction is complete. Patches and extension hooks can rename
	// clusters in place, so subsequent lookups must use the resource slices.
	tCtx.DisableClusterIndex()

	if err := processJSONPatches(ctx, tCtx, xdsIR.EnvoyPatchPolicies); err != nil {
		// Since JSONPatch error is user-triggered, we don't fail the entire xDS translation so that the remaining
		// valid xDS resources can be sent to the proxy.
		t.Logger.Error(err, "Failed to process JSON patches")
	}

	// Check if an extension want to modify the generated xDS resources
	// If no extension exists (or it doesn't subscribe to this hook) then this is a quick no-op
	phases.Start("XdsTranslator.processExtensionPostTranslationHook",
		attribute.Int("extension-server-policies.count", len(xdsIR.ExtensionServerPolicies)),
	)
	err := processExtensionPostTranslationHook(tCtx, t.ExtensionManager, xdsIR.ExtensionServerPolicies, t.extensionIndex)
	phases.End()
	if err != nil {
		// If the extension server returns an error, and the extension server is not configured to fail open,
		// then propagate the error
		if !(*t.ExtensionManager).FailOpen() {
			errs = errors.Join(errs, err)
		} else {
			t.Logger.Error(err, "Extension Manager PostTranslation failure")
		}
	}

	// Repair system_ca_certificates before validation so the restored canonical secret
	// passes ValidateAll and the snapshot remains publishable.
	// EnvoyPatchPolicy tampering is caught earlier per-policy inside processJSONPatches.
	if err := t.ensureSystemTrustStoreSecret(tCtx); err != nil {
		errs = errors.Join(errs, err)
	}

	// Validate all the xds resources in the table before returning
	// This is necessary to catch any misconfigurations that might have been missed during translation
	//
	// ValidateAll walks every field of every generated resource, so its cost grows with
	// the size of the snapshot rather than with the size of the input IR.
	phases.Start("XdsTranslator.validateAllXdsResources", xdsResourceCountAttrs(tCtx)...)
	if err := tCtx.ValidateAll(); err != nil {
		errs = errors.Join(errs, err)
	}
	phases.End()

	// For the endpoint fast path: drop the clusters that patches target, so fast
	// updates won't overwrite them.
	dropPatchTargetedEndpointContexts(tCtx, xdsIR.EnvoyPatchPolicies)
	return tCtx, errs
}

// ensureSystemTrustStoreSecret detects and repairs any tampering with system_ca_certificates
// by a post-translation extension hook. If tampering is detected the secret is restored to
// the canonical form and a warning is logged. Returns an error only if re-emission fails —
// in that case the snapshot would have clusters referencing a missing secret, so the caller
// should propagate the error to block publishing.
func (t *Translator) ensureSystemTrustStoreSecret(tCtx *types.ResourceVersionTable) error {
	err := validateSystemTrustStoreSecret(tCtx)
	if err == nil {
		return nil
	}
	t.Logger.Info("system trust store secret was tampered with by extension; restoring", "reason", err.Error())
	// Remove all existing copies (handles modified and duplicate cases).
	if tCtx.XdsResources != nil {
		secrets := tCtx.XdsResources[resourcev3.SecretType]
		filtered := secrets[:0]
		for _, r := range secrets {
			if s, ok := r.(*tlsv3.Secret); ok && s.Name == SystemTrustStoreSecretName {
				continue
			}
			filtered = append(filtered, r)
		}
		tCtx.XdsResources[resourcev3.SecretType] = filtered
	}
	// Re-emit the canonical secret.
	tCtx.SystemTrustStore = false // reset so emitSystemTrustStoreSecret re-emits
	if emitErr := emitSystemTrustStoreSecret(tCtx, SystemTrustStoreSecretName); emitErr != nil {
		return fmt.Errorf("failed to restore system trust store secret after tampering: %w", emitErr)
	}
	return nil
}

func findIRListenersByXDSListener(xdsIR *ir.Xds, listener *listenerv3.Listener) []ir.Listener {
	ret := []ir.Listener{}

	addr := listener.Address.GetSocketAddress()
	if addr == nil {
		return ret
	}
	for _, l := range xdsIR.HTTP {
		if l.GetAddress() == addr.GetAddress() && l.GetPort() == addr.GetPortValue() {
			ret = append(ret, l)
		}
	}
	for _, l := range xdsIR.TCP {
		if l.GetAddress() == addr.GetAddress() && l.GetPort() == addr.GetPortValue() {
			ret = append(ret, l)
		}
	}
	for _, l := range xdsIR.UDP {
		if l.GetAddress() == addr.GetAddress() && l.GetPort() == addr.GetPortValue() {
			ret = append(ret, l)
		}
	}
	return ret
}

// notifyExtensionServerAboutListeners calls the extension server about all the translated listeners.
func (t *Translator) notifyExtensionServerAboutListeners(
	tCtx *types.ResourceVersionTable,
	xdsIR *ir.Xds,
) error {
	// Return quickly if there is no extension manager or the Listener hook is not being used.
	if t.ExtensionManager == nil {
		return nil
	}
	if postHookClient, err := (*t.ExtensionManager).GetPostXDSHookClient(egv1a1.XDSHTTPListener); postHookClient == nil && err == nil {
		return nil
	}

	var errs error
	for _, l := range tCtx.XdsResources[resourcev3.ListenerType] {
		listener := l.(*listenerv3.Listener)
		policies := []*ir.UnstructuredRef{}
		alreadyIncludedPolicies := sets.New[utils.NamespacedNameWithGroupKind]()
		for _, irListener := range findIRListenersByXDSListener(xdsIR, listener) {
			for _, pol := range irListener.GetExtensionRefs() {
				obj := resolveUnstructuredRef(pol, t.extensionIndex)
				key := utils.GetNamespacedNameWithGroupKind(obj)
				if !alreadyIncludedPolicies.Has(key) {
					policies = append(policies, pol)
					alreadyIncludedPolicies.Insert(key)
				}
			}
		}
		err := processExtensionPostListenerHook(tCtx, listener, policies, t.ExtensionManager, t.extensionIndex, &t.ExtensionStats)
		if err != nil {
			// If the extension server returns an error, and the extension server is not configured to fail open,
			// then propagate the error
			if !(*t.ExtensionManager).FailOpen() {
				errs = errors.Join(errs, err)
			} else {
				t.Logger.Error(err, "Extension Manager PostListener failure")
			}
		}
	}
	return errs
}

func (t *Translator) processHTTPReadyListenerXdsTranslation(tCtx *types.ResourceVersionTable, ready *ir.ReadyListener) error {
	// If there is no ready listener, return early.
	// TODO: update all testcases to use the new ReadyListener field
	if ready == nil {
		return nil
	}
	l, err := buildReadyListener(ready)
	if err != nil {
		return err
	}
	err = tCtx.AddXdsResource(resourcev3.ListenerType, l)
	if err != nil {
		return err
	}
	return nil
}

type listenerKey struct {
	Address string
	Port    uint32
}

func (t *Translator) processHTTPListenerXdsTranslation(
	tCtx *types.ResourceVersionTable,
	httpListeners []*ir.HTTPListener,
	accessLog *ir.AccessLog,
	tracing *ir.Tracing,
	metrics *ir.Metrics,
	healthCheckLog *ir.ProxyHealthCheckLog,
) error {
	// The XDS translation is done in a best-effort manner, so we collect all
	// errors and return them at the end.
	var (
		http3EnabledListeners = make(map[listenerKey]struct{}) // Set to track HTTP3 enablement by listener address and port
		errs                  error
	)

	// HTTP3 is enabled for a xDS listener if one of the HTTPListeners on the same address + port combination has HTTP3 enabled.
	for _, httpListener := range httpListeners {
		// If HTTP3 is enabled, we need to track it for the listener
		if httpListener.HTTP3 != nil {
			http3EnabledListeners[listenerKey{Address: httpListener.Address, Port: httpListener.Port}] = struct{}{}
		}
	}

	var unresolvedListeners []*ir.HTTPListener
	for _, httpListener := range httpListeners {
		// Resolve extension-provided certificates once, before anything is built. A listener whose
		// certificates are all extension-resolved and none resolved has nothing to serve, so it is
		// closed below rather than emitted without a certificate, which Envoy would reject along with
		// every other filter chain sharing its port. Listeners without extension certificates are
		// never affected here.
		certResolutions, resolveErr := t.resolveExtensionCertificates(httpListener.TLS)
		if resolveErr != nil {
			errs = errors.Join(errs, resolveErr)
			continue
		}
		if allExtensionCertificatesUnresolved(httpListener.TLS, certResolutions) {
			unresolvedListeners = append(unresolvedListeners, httpListener)
			continue
		}

		var (
			http3Enabled                       bool
			tcpXDSListener                     *listenerv3.Listener // TCP Listener for HTTP1/HTTP2 traffic
			quicXDSListener                    *listenerv3.Listener // UDP(QUIC) Listener for HTTP3 traffic
			xdsListenerOnSameAddressPortExists bool                 // Whether a listener already exists on the same address + port combination
			tlsEnabled                         bool                 // Whether TLS is enabled for the listener
			routeCfgName                       string
			xdsRouteCfg                        *routev3.RouteConfiguration // The route config is used by both the TCP and QUIC listeners
			addHCM                             bool                        // Whether to add an HCM(HTTP Connection Manager filter) to the listener's TCP filter chain
			err                                error
		)

		_, http3Enabled = http3EnabledListeners[listenerKey{Address: httpListener.Address, Port: httpListener.Port}]

		// Search for an existing TCP listener on the same address + port combination.
		// Right now, the address is always 0.0.0.0/::, and we need to revisit the logic in the method if we want to support
		// listeners on specific addresses.
		tcpXDSListener = findXdsListenerByHostPort(tCtx, httpListener.Address, httpListener.Port, corev3.SocketAddress_TCP)
		quicXDSListener = findXdsListenerByHostPort(tCtx, httpListener.Address, httpListener.Port, corev3.SocketAddress_UDP)

		xdsListenerOnSameAddressPortExists = tcpXDSListener != nil //nolint:govet // nilness false positive: tcpXDSListener is reassigned each iteration by findXdsListenerByHostPort
		tlsEnabled = httpListener.TLS != nil

		switch {
		// If no existing listener exists, create a new one.
		case !xdsListenerOnSameAddressPortExists:
			// Create a new UDP(QUIC) listener for HTTP3 traffic if HTTP3 is enabled
			if http3Enabled {
				if quicXDSListener, err = t.buildXdsQuicListener(
					&httpListener.CoreListenerDetails,
					httpListener.IPFamily,
					accessLog,
				); err != nil {
					errs = errors.Join(errs, err)
					continue
				}

				if err = tCtx.AddXdsResource(resourcev3.ListenerType, quicXDSListener); err != nil {
					errs = errors.Join(errs, err)
					continue
				}
			}

			// Create a new TCP listener for HTTP1/HTTP2 traffic.
			if tcpXDSListener, err = t.buildXdsTCPListener(
				&httpListener.CoreListenerDetails,
				httpListener.TCPKeepalive,
				httpListener.Connection,
				httpListener.Timeout,
				accessLog,
			); err != nil {
				errs = errors.Join(errs, err)
				continue
			}

			if err = tCtx.AddXdsResource(resourcev3.ListenerType, tcpXDSListener); err != nil {
				errs = errors.Join(errs, err)
				continue
			}

			// We need to add an HCM to the newly created listener.
			addHCM = true
		case xdsListenerOnSameAddressPortExists && !tlsEnabled:
			// If a xds listener exists, and Gateway HTTP Listener does not enable TLS,
			// we use the listener's default TCP filter chain because we can not
			// differentiate the HTTP traffic at the TCP filter chain level using SNI.
			//
			// A HCM(HTTP Connection Manager filter) is added to the listener's
			// default filter chain if it has not yet been added.
			//
			// The HCM is configured with a RouteConfiguration, which is used to
			// route HTTP traffic to the correct virtual host for all the domains
			// specified in the Gateway HTTP Listener's routes.
			addHCM = !hasHCMInDefaultFilterChain(tcpXDSListener)
		case xdsListenerOnSameAddressPortExists && tlsEnabled:
			// If an existing xds listener exists, and Gateway HTTP Listener enables
			// TLS, we need to create an HCM.
			//
			// In this case, a new filter chain is created and added to the listener,
			// and the HCM is added to the new filter chain.
			// The newly created filter chain is configured with a filter chain
			// match to match the server names(SNI) based on the listener's hostnames.
			addHCM = true
		}

		if addHCM {
			if err = t.addHCMToXDSListener(tcpXDSListener, httpListener, accessLog, tracing, false, httpListener.Connection, certResolutions); err != nil {
				errs = errors.Join(errs, err)
				continue
			}
			if http3Enabled {
				if err = t.addHCMToXDSListener(quicXDSListener, httpListener, accessLog, tracing, true, httpListener.Connection, certResolutions); err != nil {
					errs = errors.Join(errs, err)
					continue
				}
			}
		} else {
			// When the DefaultFilterChain is shared by multiple Gateway HTTP
			// Listeners, we need to add the HTTP filters associated with the
			// HTTPListener to the HCM if they have not yet been added.
			if err = t.addHTTPFiltersToHCM(tcpXDSListener.DefaultFilterChain, httpListener, accessLog); err != nil {
				errs = errors.Join(errs, err)
				continue
			}
			if http3Enabled {
				if err = t.addHTTPFiltersToHCM(quicXDSListener.DefaultFilterChain, httpListener, accessLog); err != nil {
					errs = errors.Join(errs, err)
					continue
				}
			}
		}

		// Add the secrets referenced by the listener's TLS configuration to the
		// resource version table.
		// 1:1 between IR TLSListenerConfig and xDS Secret
		if httpListener.TLS != nil {
			for c := range httpListener.TLS.Certificates {
				secret := buildXdsTLSCertSecret(&httpListener.TLS.Certificates[c])
				if secret != nil {
					if err = tCtx.AddXdsResource(resourcev3.SecretType, secret); err != nil {
						errs = errors.Join(errs, err)
					}
				}
			}

			if httpListener.TLS.CACertificate != nil {
				caSecret := buildXdsTLSCaCertSecret(httpListener.TLS.CACertificate, httpListener.TLS.Crl)
				if caSecret != nil {
					if err = tCtx.AddXdsResource(resourcev3.SecretType, caSecret); err != nil {
						errs = errors.Join(errs, err)
					}
				}
			}
		}

		// add http route client certs
		for _, route := range httpListener.Routes {
			if route.Destination != nil {
				if err = processClientCertificates(tCtx, route.Destination.Settings, t.clientCertIndex); err != nil {
					errs = errors.Join(errs, err)
				}
			}
		}

		// For backward compatibility, we first try to get the route config name from the xDS listener.
		// This is because the legacy rout config name is named after the first ir listener name on the same port(which is not ideal),
		// and the current ir Listener has a different name.
		//
		// For example, the route config name is named after the ir Listener name "default/eg/http1", but the current
		// ir Listener is "default/eg/http2".
		//
		// This only applies to non-TLS listeners, which share the default filter chain. A TLS listener
		// has its own filter chain whose HCM always references the route config named after the listener.
		if !tlsEnabled {
			routeCfgName = findXdsHTTPRouteConfigName(tcpXDSListener)
		}
		// If the route config name is not found, we use the current ir Listener name as the route config name to create a new route config.
		if routeCfgName == "" {
			routeCfgName = routeConfigName(httpListener, t.xdsNameSchemeV2())
		}

		// Create a route config if we have not found one yet
		xdsRouteCfg = findXdsRouteConfig(tCtx, routeCfgName)
		if xdsRouteCfg == nil {
			xdsRouteCfg = &routev3.RouteConfiguration{
				IgnorePortInHostMatching: true,
				Name:                     routeCfgName,
			}

			if err = tCtx.AddXdsResource(resourcev3.RouteType, xdsRouteCfg); err != nil {
				errs = errors.Join(errs, err)
			}
		}

		// Generate xDS virtual hosts and routes for the given HTTPListener,
		// and add them to the xDS route config.
		if err = t.addRouteToRouteConfig(tCtx, xdsRouteCfg, httpListener, metrics, healthCheckLog, http3Enabled); err != nil {
			errs = errors.Join(errs, err)
		}

		// Add all the other needed resources referenced by this filter to the
		// resource version table.
		if err = patchResources(tCtx, httpListener.Routes); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	// Close the listeners none of whose extension certificates resolved. This runs after the other
	// listeners are built, so it joins the xDS listener they share a port with. HTTP/3 is not
	// closed this way, as a QUIC filter chain cannot be built without a certificate.
	for _, httpListener := range unresolvedListeners {
		t.Logger.Info("closing listener: none of its extension certificates resolved",
			"listener", httpListener.Name)
		if err := t.addClosedFilterChains(tCtx, &httpListener.CoreListenerDetails, httpListener.TCPKeepalive,
			httpListener.Connection, httpListener.Timeout, httpListener.ProxyProtocol, accessLog,
			[]closedFilterChain{{name: httpListener.Name, snis: httpListener.Hostnames}}); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

// processMergedBackendClusters builds the Envoy Cluster and client-cert secrets for each distinct
// merged backend cluster in xdsIR.BackendClusters.
func (t *Translator) processMergedBackendClusters(tCtx *types.ResourceVersionTable, xdsIR *ir.Xds) error {
	var errs error
	for _, bc := range xdsIR.BackendClusters {
		ea := &ExtraArgs{
			metrics:           xdsIR.Metrics,
			ipFamily:          determineIPFamily([]*ir.DestinationSetting{bc.Setting}),
			statName:          bc.StatName,
			extensionMgr:      t.ExtensionManager,
			logger:            t.Logger,
			traffic:           bc.Traffic,
			useClientProtocol: bc.UseClientProtocol,
			healthCheckLog:    xdsIR.HealthCheckLog,
		}
		if err := processXdsCluster(tCtx, bc.Name, []*ir.DestinationSetting{bc.Setting}, &BackendClusterTranslator{}, ea, bc.Metadata, t.caIndex); err != nil {
			errs = errors.Join(errs, err)
		}
		if err := processClientCertificates(tCtx, []*ir.DestinationSetting{bc.Setting}, t.clientCertIndex); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

const (
	// DefaultMaxDirectResponseBodySize is 4KB
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route.proto.html#max_direct_response_body_size_bytes
	DefaultMaxDirectResponseBodySize = 4 * 1024

	DefaultCRDMaxSize = 1024 * 1024 // 1MB
)

// addRouteToRouteConfig generates xDS virtual hosts and routes for the given HTTPListener,
// and adds them to the provided xDS route config.
func (t *Translator) addRouteToRouteConfig(
	tCtx *types.ResourceVersionTable,
	xdsRouteCfg *routev3.RouteConfiguration,
	httpListener *ir.HTTPListener,
	metrics *ir.Metrics,
	healthCheckLog *ir.ProxyHealthCheckLog,
	downstreamHTTP3Enabled bool,
) error {
	var (
		vHosts    = map[string]*routev3.VirtualHost{} // store virtual hosts by domain
		vHostList []*routev3.VirtualHost              // keep track of order by using a list as well as the map
		errs      error                               // the accumulated errors
		err       error

		// vHostExtRefs maps each newly-created vHost to the IR extension refs from the listener
		// that owns it, so PostVirtualHostModifyHook can be called after routes are fully
		// populated while still carrying the correct per-listener policy context.
		vHostExtRefs = map[*routev3.VirtualHost][]*ir.UnstructuredRef{}

		maxDirectResponseBodySize uint32 = DefaultMaxDirectResponseBodySize
	)

	// Compute listener-wide GeoIP header removals once for all routes.
	geoIPHeaders := geoIPHeadersToRemove(httpListener)

	// Check if an extension is loaded that wants to modify xDS Routes after they have been generated
	for _, httpRoute := range httpListener.Routes {
		// 1:1 between IR HTTPRoute Hostname and xDS VirtualHost.
		vHost := vHosts[httpRoute.Hostname]
		if vHost == nil {
			// Remove dots from the hostname before appending it to the virtualHost name
			// since dots are special chars used in stats tag extraction in Envoy
			underscoredHostname := strings.ReplaceAll(httpRoute.Hostname, ".", "_")
			// Allocate virtual host for this httpRoute.
			vHost = &routev3.VirtualHost{
				Name:     virtualHostName(httpListener, underscoredHostname, t.xdsNameSchemeV2()),
				Domains:  []string{httpRoute.Hostname},
				Metadata: buildXdsMetadata(httpListener.Metadata),
			}
			if metrics != nil && metrics.EnableVirtualHostStats {
				vHost.VirtualClusters = []*routev3.VirtualCluster{
					{
						Name: underscoredHostname,
						Headers: []*routev3.HeaderMatcher{
							{
								Name: AuthorityHeaderKey,
								HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
									StringMatch: &matcherv3.StringMatcher{
										MatchPattern: &matcherv3.StringMatcher_Prefix{
											Prefix: httpRoute.Hostname,
										},
									},
								},
							},
						},
					},
				}
			}
			vHosts[httpRoute.Hostname] = vHost
			vHostList = append(vHostList, vHost)

			// Resolve the listener's extension refs now (while we have listener context),
			// but defer the hook call until after routes are fully populated.
			vHostExtRefs[vHost] = httpListener.ExtensionRefs
		}

		if dr := httpRoute.DirectResponse; dr != nil {
			target := uint32(len(dr.Body))
			maxDirectResponseBodySize = max(target, maxDirectResponseBodySize)
		}

		var xdsRoute *routev3.Route
		// 1:1 between IR HTTPRoute and xDS config.route.v3.Route
		xdsRoute, err = buildXdsRoute(httpRoute, httpListener, t.backendIndex, geoIPHeaders, downstreamHTTP3Enabled)
		if err != nil {
			// skip this route if failed to build xds route
			errs = errors.Join(errs, err)
			continue
		}

		// Check if an extension want to modify the route we just generated
		// If no extension exists (or it doesn't subscribe to this hook) then this is a quick no-op.
		err = processExtensionPostRouteHook(xdsRoute, vHost, httpRoute, t.ExtensionManager, t.extensionIndex, &t.ExtensionStats)
		if err != nil {
			// If the extension server returns an error, and the extension server is not configured to fail open,
			// then propagate the error
			if !(*t.ExtensionManager).FailOpen() {
				errs = errors.Join(errs, err)
			} else {
				t.Logger.Error(err, "Extension Manager PostRoute failure")
			}
		}

		// A route proxying over upstream HTTP/3 adds this header in its header mutation filter
		// instead, after the alternate protocols cache filter has run, so the cache never
		// records the gateway's own alt-svc as the backend's.
		if downstreamHTTP3Enabled && !routeUsesUpstreamHTTP3(httpRoute, t.backendIndex) {
			advertisedPort := httpListener.ExternalPort
			if httpListener.HTTP3 != nil && httpListener.HTTP3.AdvertisedPort != nil {
				advertisedPort = *httpListener.HTTP3.AdvertisedPort
			}
			http3AltSvcHeader := buildHTTP3AltSvcHeader(advertisedPort)
			if xdsRoute.ResponseHeadersToAdd == nil {
				xdsRoute.ResponseHeadersToAdd = make([]*corev3.HeaderValueOption, 0)
			}
			xdsRoute.ResponseHeadersToAdd = append(xdsRoute.ResponseHeadersToAdd, http3AltSvcHeader)
		}
		vHost.Routes = append(vHost.Routes, xdsRoute)

		if httpRoute.Destination != nil {
			shared, zeroWeight := sharedSettings(httpRoute.Destination)
			// A zero-weight setting takes no traffic, so it must not change the DNS family of the traffic clusters.
			trafficIPFamily := determineIPFamily(shared)
			ea := &ExtraArgs{
				metrics:           metrics,
				http1Settings:     t.clusterHTTP1Settings(httpListener.HTTP1),
				ipFamily:          trafficIPFamily,
				statName:          httpRoute.Destination.StatName,
				extensionMgr:      t.ExtensionManager,
				logger:            t.Logger,
				healthCheckLog:    healthCheckLog,
				filterDFPTargets:  apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverProtection),
				filterDFPInternal: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverInternalProtection),
			}

			if httpRoute.Traffic != nil && httpRoute.Traffic.HTTP2 != nil {
				ea.http2Settings = httpRoute.Traffic.HTTP2
			}

			var err error
			if needsRouteCluster(httpRoute.Destination) {
				// In these cases we create a cluster per setting
				//
				// * ZoneAware routing is enabled
				// * There are filters in the destination settings
				// * There are multiple Address Type of destination settings(IP, FQDN, UDC, etc.)
				// * There are invalid/empty settings in the destination settings
				// * The rule also has a merged BackendClusterRef, whose weighted route action
				//   entry always names each Settings entry individually (buildXdsWeightedRouteAction)
				// * A setting has weight 0: only that setting gets its own cluster (see sharedSettings)
				ownClusterSettings := httpRoute.Destination.Settings
				if !httpRoute.NeedsClusterPerSetting() && len(httpRoute.Destination.BackendClusterRefs) == 0 {
					ownClusterSettings = zeroWeight
					ea.unstructuredRefs = clusterExtensionResources(httpRoute.ExtensionRefs,
						httpRoute.Destination.Settings, shared, t.extensionIndex)
					err = processXdsCluster(
						tCtx,
						httpRoute.Destination.Name,
						shared,
						&HTTPRouteTranslator{httpRoute},
						ea,
						httpRoute.Destination.Metadata,
						t.caIndex,
					)
					if err != nil {
						errs = errors.Join(errs, err)
					}
				}
				for _, setting := range ownClusterSettings {
					tSettings := []*ir.DestinationSetting{setting}
					ea.ipFamily = trafficIPFamily
					if slices.Contains(zeroWeight, setting) {
						ea.ipFamily = setting.IPFamily
					}
					ea.unstructuredRefs = clusterExtensionResources(httpRoute.ExtensionRefs,
						httpRoute.Destination.Settings, tSettings, t.extensionIndex)
					err = processXdsCluster(
						tCtx,
						setting.Name,
						tSettings,
						&HTTPRouteTranslator{httpRoute},
						ea,
						httpRoute.Destination.Metadata,
						t.caIndex)
					if err != nil {
						errs = errors.Join(errs, err)
					}
				}
			}
		}

		if httpRoute.Mirrors != nil {
			for _, mrr := range httpRoute.Mirrors {
				if mrr.Destination != nil {
					if err = addXdsCluster(tCtx, &xdsClusterArgs{
						name:         mrr.Destination.Name,
						settings:     mrr.Destination.Settings,
						tSocket:      nil,
						endpointType: buildEndpointType(mrr.Destination.Settings),
						metrics:      metrics,
						metadata:     mrr.Destination.Metadata,
						isRoute:      true,
						caIndex:      t.caIndex,
					}); err != nil {
						errs = errors.Join(errs, err)
					}
				}
			}
		}
	}

	xdsRouteCfg.VirtualHosts = append(xdsRouteCfg.VirtualHosts, vHostList...)

	// Call the vhost hook after all routes have been appended, so the extension server sees
	// a fully-populated VirtualHost. Iterate vHostList to preserve creation order.
	for _, vHost := range vHostList {
		refs := vHostExtRefs[vHost]
		extResources := make([]*unstructured.Unstructured, 0, len(refs))
		seen := make(map[*unstructured.Unstructured]struct{}, len(refs))
		for _, ref := range refs {
			obj := resolveUnstructuredRef(ref, t.extensionIndex)
			if _, dup := seen[obj]; !dup {
				seen[obj] = struct{}{}
				extResources = append(extResources, obj)
			}
		}
		if hookErr := processExtensionPostVHostHook(vHost, extResources, t.ExtensionManager, &t.ExtensionStats); hookErr != nil {
			if !(*t.ExtensionManager).FailOpen() {
				errs = errors.Join(errs, hookErr)
			} else {
				t.Logger.Error(hookErr, "Extension Manager PostVHost failure")
			}
		}
	}
	if maxDirectResponseBodySize > DefaultMaxDirectResponseBodySize {
		// this's fine for most of the case, because EG read the body from ConfigMap/Secret,
		// which usually has a size limit less than 1MB.

		if maxDirectResponseBodySize > DefaultCRDMaxSize {
			xdsRouteCfg.MaxDirectResponseBodySizeBytes = wrapperspb.UInt32(maxDirectResponseBodySize)
		} else {
			xdsRouteCfg.MaxDirectResponseBodySizeBytes = wrapperspb.UInt32(DefaultCRDMaxSize)
		}
	}

	return errs
}

func virtualHostName(httpListener *ir.HTTPListener, underscoredHostname string, xdsNameSchemeV2 bool) string {
	if xdsNameSchemeV2 {
		return underscoredHostname
	}
	return fmt.Sprintf("%s/%s", httpListener.Name, underscoredHostname)
}

func (t *Translator) addHTTPFiltersToHCM(filterChain *listenerv3.FilterChain, httpListener *ir.HTTPListener, accesslog *ir.AccessLog) error {
	var (
		hcm *hcmv3.HttpConnectionManager
		err error
	)

	if hcm, err = findHCMinFilterChain(filterChain); err != nil {
		return err // should not happen
	}

	// Add http filters to the HCM if they have not yet been added.
	if err = t.patchHCMWithFilters(hcm, httpListener, accesslog); err != nil {
		return err
	}
	return replaceHCMInFilterChain(hcm, filterChain)
}

func replaceHCMInFilterChain(hcm *hcmv3.HttpConnectionManager, filterChain *listenerv3.FilterChain) error {
	var err error
	for i, filter := range filterChain.Filters {
		if filter.Name == wellknown.HTTPConnectionManager {
			var mgrAny *anypb.Any
			if mgrAny, err = proto.ToAnyWithValidation(hcm); err != nil {
				return err
			}

			filterChain.Filters[i] = &listenerv3.Filter{
				Name: wellknown.HTTPConnectionManager,
				ConfigType: &listenerv3.Filter_TypedConfig{
					TypedConfig: mgrAny,
				},
			}
		}
	}
	return nil
}

func findHCMinFilterChain(filterChain *listenerv3.FilterChain) (*hcmv3.HttpConnectionManager, error) {
	for _, filter := range filterChain.Filters {
		if filter.Name == wellknown.HTTPConnectionManager {
			hcm := &hcmv3.HttpConnectionManager{}
			if err := anypb.UnmarshalTo(filter.GetTypedConfig(), hcm, protobuf.UnmarshalOptions{}); err != nil {
				return nil, err
			}
			return hcm, nil
		}
	}
	return nil, errors.New("http connection manager not found")
}

func buildHTTP3AltSvcHeader(port uint32) *corev3.HeaderValueOption {
	return &corev3.HeaderValueOption{
		Append: &wrapperspb.BoolValue{Value: true},
		Header: &corev3.HeaderValue{
			Key:   "alt-svc",
			Value: strings.Join([]string{fmt.Sprintf(`%s=":%d"; ma=86400`, "h3", port)}, ", "),
		},
	}
}

func (t *Translator) processTCPListenerXdsTranslation(
	tCtx *types.ResourceVersionTable,
	tcpListeners []*ir.TCPListener,
	accesslog *ir.AccessLog,
	metrics *ir.Metrics,
	healthCheckLog *ir.ProxyHealthCheckLog,
) error {
	// The XDS translation is done in a best-effort manner, so we collect all
	// errors and return them at the end.
	var errs, err error

	var unresolvedListeners []*ir.TCPListener
	for _, tcpListener := range tcpListeners {
		// Resolve extension-provided certificates; close the listener below if none resolved.
		certResolutions, resolveErr := t.resolveExtensionCertificates(tcpListener.TLS)
		if resolveErr != nil {
			errs = errors.Join(errs, resolveErr)
			continue
		}
		if allExtensionCertificatesUnresolved(tcpListener.TLS, certResolutions) {
			unresolvedListeners = append(unresolvedListeners, tcpListener)
			continue
		}

		// Search for an existing listener, if it does not exist, create one.
		xdsListener := findXdsListenerByHostPort(tCtx, tcpListener.Address, tcpListener.Port, corev3.SocketAddress_TCP)
		if xdsListener == nil {
			if xdsListener, err = t.buildXdsTCPListener(
				&tcpListener.CoreListenerDetails,
				tcpListener.TCPKeepalive,
				tcpListener.Connection,
				tcpListener.Timeout,
				accesslog,
			); err != nil {
				// skip this listener if failed to build xds listener
				errs = errors.Join(errs, err)
				continue
			}

			if err := tCtx.AddXdsResource(resourcev3.ListenerType, xdsListener); err != nil {
				// skip this listener if failed to add xds listener to the
				errs = errors.Join(errs, err)
				continue
			}
		}

		// Add the proxy protocol filter if needed
		// TODO: should make sure all listeners that will be translated into same xDS listener have
		// same proxy protocol configuration, otherwise listeners with proxy protocol disabled will
		// never accept connection, because listeners with proxy protocol enabled have configured
		// proxy protocol listener filter for xDS listener, all connection must have ProxyProtocol header.
		patchProxyProtocolFilter(xdsListener, tcpListener.ProxyProtocol)

		for _, route := range tcpListener.Routes {
			// The listener routes to one cluster; each zero-weight setting gets a cluster of its own, kept
			// warm for a canary rollout (see sharedSettings).
			shared, zero := sharedSettings(route.Destination)
			if len(shared) > 0 || len(route.Destination.BackendClusterRefs) == 0 {
				if err := processXdsCluster(tCtx,
					route.Destination.Name,
					shared,
					&TCPRouteTranslator{route},
					&ExtraArgs{metrics: metrics, healthCheckLog: healthCheckLog, filterDFPTargets: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverProtection), filterDFPInternal: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverInternalProtection)},
					route.Destination.Metadata,
					t.caIndex); err != nil {
					errs = errors.Join(errs, err)
				}
			}
			for _, setting := range zero {
				if err := processXdsCluster(tCtx,
					setting.Name,
					[]*ir.DestinationSetting{setting},
					&TCPRouteTranslator{route},
					&ExtraArgs{metrics: metrics, healthCheckLog: healthCheckLog, filterDFPTargets: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverProtection), filterDFPInternal: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverInternalProtection)},
					route.Destination.Metadata,
					t.caIndex); err != nil {
					errs = errors.Join(errs, err)
				}
			}
			if route.TLS != nil && route.TLS.Terminate != nil {
				// add tls route client certs
				for _, cert := range route.TLS.Terminate.ClientCertificates {
					secret := buildXdsTLSCertSecret(&cert)
					if secret != nil {
						if err := tCtx.AddXdsResource(resourcev3.SecretType, secret); err != nil {
							errs = errors.Join(errs, err)
						}
					}
				}

				for _, s := range route.TLS.Terminate.Certificates {
					secret := buildXdsTLSCertSecret(&s)
					if secret != nil {
						if err := tCtx.AddXdsResource(resourcev3.SecretType, secret); err != nil {
							errs = errors.Join(errs, err)
						}
					}
				}
				if route.TLS.Terminate.CACertificate != nil {
					caSecret := buildXdsTLSCaCertSecret(route.TLS.Terminate.CACertificate, route.TLS.Terminate.Crl)
					if caSecret != nil {
						if err := tCtx.AddXdsResource(resourcev3.SecretType, caSecret); err != nil {
							errs = errors.Join(errs, err)
						}
					}
				}
			} else if route.Destination != nil {
				// TCPRoute with BackendTLSPolicy
				// add tcp route client certs
				if err = processClientCertificates(tCtx, route.Destination.Settings, t.clientCertIndex); err != nil {
					errs = errors.Join(errs, err)
				}
			}
			if err := t.addXdsTCPFilterChain(
				xdsListener,
				tcpListener,
				route,
				singleClusterDestinationName(route.Destination),
				accesslog,
				certResolutions,
			); err != nil {
				errs = errors.Join(errs, err)
			}
		}

		// If there are no routes, add a route without a destination to the listener to create a filter chain
		// This is needed because Envoy requires a filter chain to be present in the listener, otherwise it will reject the listener and report a warning
		if len(tcpListener.Routes) == 0 {
			// The EmptyCluster itself is shared by every listener that needs a placeholder.
			if findXdsCluster(tCtx, emptyClusterName) == nil {
				if err := tCtx.AddXdsResource(resourcev3.ClusterType, emptyRouteCluster); err != nil {
					errs = errors.Join(errs, err)
				}
			}

			// Name the placeholder after its listener so the chains stay distinguishable in
			// config dumps when several listeners share one xDS listener.
			emptyRoute := &ir.TCPRoute{
				Name: tcpListener.Name + "/no-routes",
				Destination: &ir.RouteDestination{
					Name: emptyClusterName,
				},
			}
			if err := t.addXdsTCPFilterChain(
				xdsListener,
				tcpListener,
				emptyRoute,
				emptyClusterName,
				accesslog,
				certResolutions,
			); err != nil {
				errs = errors.Join(errs, err)
			}
		}
	}

	// Close the listeners none of whose extension certificates resolved, after the other listeners
	// are built. Each route gets a closed filter chain matching the server names its own filter
	// chain would have matched.
	for _, tcpListener := range unresolvedListeners {
		t.Logger.Info("closing listener: none of its extension certificates resolved",
			"listener", tcpListener.Name)
		chains := make([]closedFilterChain, 0, len(tcpListener.Routes))
		for _, route := range tcpListener.Routes {
			snis := tcpListener.Hostnames
			if route.TLS != nil && route.TLS.TLSInspectorConfig != nil && len(route.TLS.TLSInspectorConfig.SNIs) > 0 {
				snis = route.TLS.TLSInspectorConfig.SNIs
			}
			chains = append(chains, closedFilterChain{name: route.Name, snis: snis})
		}
		if len(chains) == 0 {
			chains = append(chains, closedFilterChain{name: tcpListener.Name, snis: tcpListener.Hostnames})
		}
		if err := t.addClosedFilterChains(tCtx, &tcpListener.CoreListenerDetails, tcpListener.TCPKeepalive,
			tcpListener.Connection, tcpListener.Timeout, tcpListener.ProxyProtocol, accesslog, chains); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

func (t *Translator) processUDPListenerXdsTranslation(
	tCtx *types.ResourceVersionTable,
	udpListeners []*ir.UDPListener,
	accesslog *ir.AccessLog,
	metrics *ir.Metrics,
	healthCheckLog *ir.ProxyHealthCheckLog,
) error {
	// The XDS translation is done in a best-effort manner, so we collect all
	// errors and return them at the end.
	var errs error

	for _, udpListener := range udpListeners {
		// There won't be multiple UDP listeners on the same port since it's already been checked at the gateway api
		// translator
		if udpListener.Route != nil {
			// The listener routes to one cluster; each zero-weight setting gets a cluster of its own, kept
			// warm for a canary rollout (see sharedSettings).
			shared, zero := sharedSettings(udpListener.Route.Destination)
			if len(shared) > 0 || len(udpListener.Route.Destination.BackendClusterRefs) == 0 {
				if err := processXdsCluster(tCtx,
					udpListener.Route.Destination.Name,
					shared,
					&UDPRouteTranslator{udpListener.Route},
					&ExtraArgs{metrics: metrics, healthCheckLog: healthCheckLog, filterDFPTargets: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverProtection), filterDFPInternal: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverInternalProtection)},
					udpListener.Route.Destination.Metadata,
					t.caIndex); err != nil {
					errs = errors.Join(errs, err)
				}
			}
			for _, setting := range zero {
				if err := processXdsCluster(tCtx,
					setting.Name,
					[]*ir.DestinationSetting{setting},
					&UDPRouteTranslator{udpListener.Route},
					&ExtraArgs{metrics: metrics, healthCheckLog: healthCheckLog, filterDFPTargets: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverProtection), filterDFPInternal: apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverInternalProtection)},
					udpListener.Route.Destination.Metadata,
					t.caIndex); err != nil {
					errs = errors.Join(errs, err)
				}
			}
		} else {
			udpListener.Route = &ir.UDPRoute{
				Name: emptyClusterName,
				Destination: &ir.RouteDestination{
					Name: emptyClusterName,
				},
			}

			// Add empty cluster for UDP listener which have no Route, when empty cluster is not found.
			if findXdsCluster(tCtx, emptyClusterName) == nil {
				if err := tCtx.AddXdsResource(resourcev3.ClusterType, emptyRouteCluster); err != nil {
					errs = errors.Join(errs, err)
				}
			}
		}

		xdsListener, err := buildXdsUDPListener(
			singleClusterDestinationName(udpListener.Route.Destination),
			udpListener,
			accesslog,
			t.xdsNameSchemeV2(),
		)
		if err != nil {
			// skip this listener if failed to build xds listener
			errs = errors.Join(errs, err)
			continue
		}
		if err := tCtx.AddXdsResource(resourcev3.ListenerType, xdsListener); err != nil {
			// skip this listener if failed to add xds listener to the resource version table
			errs = errors.Join(errs, err)
			continue
		}
	}
	return errs
}

func processServiceCluster(tCtx *types.ResourceVersionTable, xdsIR *ir.Xds) error {
	if xdsIR == nil || xdsIR.GlobalResources == nil {
		return nil
	}

	svcCluster := xdsIR.GlobalResources.ProxyServiceCluster
	if svcCluster != nil {
		if err := addXdsCluster(tCtx, &xdsClusterArgs{
			name:         svcCluster.Name,
			settings:     svcCluster.Settings,
			endpointType: EndpointTypeStatic,
			loadBalancer: &ir.LoadBalancer{
				LeastRequest: &ir.LeastRequest{},
				PreferLocal: &ir.PreferLocalZone{
					MinEndpointsThreshold: new(uint64(1)),
				},
			},
			metadata: svcCluster.Metadata,
		}); err != nil {
			return err
		}
	}
	return nil
}

// closedFilterChain is a filter chain that closes the connections matching its server names.
type closedFilterChain struct {
	name string
	snis []string
}

// addClosedFilterChains adds closed filter chains for a listener none of whose extension
// certificates resolved, to the xDS listener for its address and port, building that listener if
// needed. Each chain matches the listener's server names, so its connections are closed rather than
// handled by another filter chain on the same port, such as one with a wildcard hostname. A chain
// does not terminate TLS, as there is no certificate, and proxies to the empty cluster.
func (t *Translator) addClosedFilterChains(
	tCtx *types.ResourceVersionTable,
	listener *ir.CoreListenerDetails,
	keepalive *ir.TCPKeepalive,
	connection *ir.ClientConnection,
	timeout *ir.ClientTimeout,
	proxyProtocol *ir.ProxyProtocolSettings,
	accessLog *ir.AccessLog,
	chains []closedFilterChain,
) error {
	xdsListener := findXdsListenerByHostPort(tCtx, listener.Address, listener.Port, corev3.SocketAddress_TCP)
	if xdsListener == nil {
		var err error
		if xdsListener, err = t.buildXdsTCPListener(listener, keepalive, connection, timeout, accessLog); err != nil {
			return err
		}
		if err = tCtx.AddXdsResource(resourcev3.ListenerType, xdsListener); err != nil {
			return err
		}
	}
	patchProxyProtocolFilter(xdsListener, proxyProtocol)

	if findXdsCluster(tCtx, emptyClusterName) == nil {
		if err := tCtx.AddXdsResource(resourcev3.ClusterType, emptyRouteCluster); err != nil {
			return err
		}
	}
	statPrefix := fmt.Sprintf("unresolved-certificate-%d", xdsListener.GetAddress().GetSocketAddress().GetPortValue())
	for _, chain := range chains {
		filterChain, err := buildTCPFilterChain(&ir.TCPRoute{Name: chain.name + "/unresolved-certificate"},
			emptyClusterName, statPrefix, accessLog, timeout, nil, false, false)
		if err != nil {
			return err
		}
		if err := addServerNamesMatch(xdsListener, filterChain, chain.snis, nil); err != nil {
			return err
		}
		xdsListener.FilterChains = append(xdsListener.FilterChains, filterChain)
	}
	return nil
}

// findXdsListenerByHostPort finds a xds listener with the same address, port and protocol, and returns nil if there is no match.
func findXdsListenerByHostPort(tCtx *types.ResourceVersionTable, address string, port uint32,
	protocol corev3.SocketAddress_Protocol,
) *listenerv3.Listener {
	if tCtx == nil || tCtx.XdsResources == nil || tCtx.XdsResources[resourcev3.ListenerType] == nil {
		return nil
	}

	for _, r := range tCtx.XdsResources[resourcev3.ListenerType] {
		listener := r.(*listenerv3.Listener)
		addr := listener.GetAddress()
		if addr.GetSocketAddress().GetPortValue() == port && addr.GetSocketAddress().Address == address && addr.
			GetSocketAddress().Protocol == protocol {
			return listener
		}
	}

	return nil
}

// findXdsListener finds a xds listener with the same name and returns nil if there is no match.
func findXdsListener(tCtx *types.ResourceVersionTable, name string) *listenerv3.Listener {
	if tCtx == nil || tCtx.XdsResources == nil || tCtx.XdsResources[resourcev3.ListenerType] == nil {
		return nil
	}

	for _, r := range tCtx.XdsResources[resourcev3.ListenerType] {
		listener, ok := r.(*listenerv3.Listener)
		if ok && listener.Name == name {
			return listener
		}
	}

	return nil
}

// findXdsRouteConfig finds a xds route with the name and returns nil if there is no match.
func findXdsRouteConfig(tCtx *types.ResourceVersionTable, name string) *routev3.RouteConfiguration {
	if tCtx == nil || tCtx.XdsResources == nil || tCtx.XdsResources[resourcev3.RouteType] == nil {
		return nil
	}

	for _, r := range tCtx.XdsResources[resourcev3.RouteType] {
		route, ok := r.(*routev3.RouteConfiguration)
		if ok && route.Name == name {
			return route
		}
	}

	return nil
}

// findXdsCluster finds a xds cluster with the same name, and returns nil if there is no match.
func findXdsCluster(tCtx *types.ResourceVersionTable, name string) *clusterv3.Cluster {
	if tCtx == nil {
		return nil
	}
	return tCtx.FindCluster(name)
}

// findXdsEndpoint finds a xds endpoint with the same cluster name, and returns nil if there is no match.
func findXdsEndpoint(tCtx *types.ResourceVersionTable, name string) *endpointv3.ClusterLoadAssignment {
	if tCtx == nil || tCtx.XdsResources == nil || tCtx.XdsResources[resourcev3.EndpointType] == nil {
		return nil
	}

	for _, r := range tCtx.XdsResources[resourcev3.EndpointType] {
		endpoint, ok := r.(*endpointv3.ClusterLoadAssignment)
		if ok && endpoint.ClusterName == name {
			return endpoint
		}
	}

	return nil
}

// processXdsCluster processes xds cluster with args per route.
func processXdsCluster(tCtx *types.ResourceVersionTable,
	name string,
	settings []*ir.DestinationSetting,
	route clusterArgs,
	extras *ExtraArgs,
	metadata *ir.ResourceMetadata,
	caIndex caCertificateIndex,
) error {
	args := route.asClusterArgs(name, settings, extras, metadata)
	args.caIndex = caIndex
	return addXdsCluster(tCtx, args)
}

// findXdsSecret finds a xds secret with the same name, and returns nil if there is no match.
func findXdsSecret(tCtx *types.ResourceVersionTable, name string) *tlsv3.Secret {
	if tCtx == nil || tCtx.XdsResources == nil || tCtx.XdsResources[resourcev3.SecretType] == nil {
		return nil
	}

	for _, r := range tCtx.XdsResources[resourcev3.SecretType] {
		secret, ok := r.(*tlsv3.Secret)
		if ok && secret.Name == name {
			return secret
		}
	}

	return nil
}

// addXdsSecret adds a xds secret with args.
// If the secret already exists, it skips adding the secret and returns nil
func addXdsSecret(tCtx *types.ResourceVersionTable, secret *tlsv3.Secret) error {
	// Return early if secret with the same name exists
	if c := findXdsSecret(tCtx, secret.Name); c != nil {
		return nil
	}

	if err := tCtx.AddXdsResource(resourcev3.SecretType, secret); err != nil {
		return err
	}
	return nil
}

// addXdsCluster adds a xds cluster with args.
// If the cluster already exists, it skips adding the cluster and returns nil.
func addXdsCluster(tCtx *types.ResourceVersionTable, args *xdsClusterArgs) error {
	// Return early if cluster with the same name exists.
	// All the current callers can all safely assume the xdsClusterArgs is the same for the clusters with the same name.
	// If this assumption changes, the callers should call findXdsCluster first to check if the cluster already exists
	// before calling addXdsCluster.
	if c := findXdsCluster(tCtx, args.name); c != nil {
		return nil
	}

	result, err := buildXdsCluster(args)
	if err != nil {
		return err
	}
	xdsCluster := result.cluster
	lb := ptr.Deref(args.loadBalancer, ir.LoadBalancer{})
	assignmentArgs := &types.LoadAssignmentArgs{
		Settings: args.settings, HealthCheck: args.healthCheck,
		PreferLocal: lb.PreferLocal, WeightedZones: lb.WeightedZones,
	}
	xdsEndpoints := buildXdsClusterLoadAssignment(args.name, assignmentArgs)
	for _, ds := range args.settings {
		shouldValidateTLS := ds.TLS != nil && !ds.TLS.InsecureSkipVerify
		if shouldValidateTLS {
			if ds.TLS.UseSystemTrustStore {
				// Ensure the system CA secret exists under the name already set in the IR.
				// When dedup is on this is SystemTrustStoreSecretName (shared); when off
				// it is a per-policy name and each cluster gets its own idempotent copy.
				if err := emitSystemTrustStoreSecret(tCtx, ds.TLS.CACertificate.Name); err != nil {
					return err
				}
			} else {
				// Create an SDS secret for the CA certificate — inline bytes or filesystem ref.
				secret := buildXdsUpstreamTLSCASecret(ds.TLS, args.caIndex)
				if secret != nil {
					if err := tCtx.AddXdsResource(resourcev3.SecretType, secret); err != nil {
						return err
					}
				}
			}
		}
	}
	// Use EDS for static endpoints
	switch args.endpointType {
	case EndpointTypeStatic:
		// Only process the PostEndpoints hook for EDS endpoints
		// DNS endpoints can be modified by the PostCluster hook if needed
		if err := processExtensionPostEndpointsHook(xdsEndpoints, args.extensionMgr); err != nil {
			if args.extensionMgr != nil && !(*args.extensionMgr).FailOpen() {
				return err
			} else {
				args.logger.Error(err, "Extension Manager PostEndpoints failure")
			}
		}
		if err := tCtx.AddXdsResource(resourcev3.EndpointType, xdsEndpoints); err != nil {
			return err
		}
	case EndpointTypeDNS:
		xdsCluster.LoadAssignment = xdsEndpoints
	case EndpointTypeDynamicResolver:
		// Dynamic resolver has no endpoints
		// This assignment is not necessary, but it is added for clarity.
		xdsCluster.LoadAssignment = nil
	case EndpointTypeNone:
		// Custom backend has no endpoints. Envoy treats an unset load assignment on a STATIC cluster
		// as empty, so the cluster is valid with no hosts if the extension leaves it as is. Leaving it
		// unset also means an extension that turns the cluster into e.g. ORIGINAL_DST, which must not
		// have a load assignment, does not need to clear it.
		xdsCluster.LoadAssignment = nil
	}

	if err := processExtensionPostClusterHook(xdsCluster, args.unstructuredRefs, args.extensionMgr); err != nil {
		// If the extension server returns an error, and the extension server is not configured to fail open,
		// then propagate the error
		if args.extensionMgr != nil && !(*args.extensionMgr).FailOpen() {
			return err
		} else {
			args.logger.Error(err, "Extension Manager PostCluster failure")
		}
	}

	if err := tCtx.AddXdsResource(resourcev3.ClusterType, xdsCluster); err != nil {
		return err
	}
	// For the endpoint fast path: record what is needed to rebuild this cluster's
	// endpoints later without full translation.
	captureEndpointContext(tCtx, args, assignmentArgs)

	// Add the secrets used in the cluster filters. (Currently only used for Credential Injector filter)
	for _, secret := range result.secrets {
		if err := tCtx.AddXdsResource(resourcev3.SecretType, secret); err != nil {
			return err
		}
	}
	return nil
}

const (
	DefaultEndpointType EndpointType = iota
	Static
	EDS
)

func buildXdsUpstreamTLSCASecret(tlsConfig *ir.TLSUpstreamConfig, idx caCertificateIndex) *tlsv3.Secret {
	// For SDS based CA certificate, the secret will be generated by SDS server, so we can skip adding the secret here
	if tlsConfig.CACertificate.SDS != nil {
		return nil
	}

	return &tlsv3.Secret{
		Name: tlsConfig.CACertificate.Name,
		Type: &tlsv3.Secret_ValidationContext{
			ValidationContext: &tlsv3.CertificateValidationContext{
				TrustedCa: &corev3.DataSource{
					Specifier: &corev3.DataSource_InlineBytes{InlineBytes: resolveCACertificate(tlsConfig.CACertificate, idx)},
				},
			},
		},
	}
}

func buildValidationContext(tlsConfig *ir.TLSUpstreamConfig) (*tlsv3.CommonTlsContext_CombinedValidationContext, bool) {
	// CACertificate.Name already holds the correct secret name set during gatewayapi→IR translation.
	secretName := tlsConfig.CACertificate.Name

	validationContext := &tlsv3.CommonTlsContext_CombinedCertificateValidationContext{
		ValidationContextSdsSecretConfig: &tlsv3.SdsSecretConfig{
			Name:      secretName,
			SdsConfig: makeConfigSource(),
		},
		DefaultValidationContext: &tlsv3.CertificateValidationContext{},
	}
	if tlsConfig.CACertificate.SDS != nil {
		// CA certificate is served by an external SDS server; use its config.
		sds := tlsConfig.CACertificate.SDS
		clusterName := sdsClusterNameFromURL(sds.GetURL())
		validationContext.ValidationContextSdsSecretConfig = sdsSecretConfig(sds.SecretName, clusterName)
	}
	hasSANValidations := false

	// 3. If SubjectAltNames are specified, Hostname can be used for certificate selection
	//    but MUST NOT be used for authentication. If you want to use the value
	//    of the Hostname field for authentication, you MUST add it to the SubjectAltNames list.
	if tlsConfig.SNI != nil && len(tlsConfig.SubjectAltNames) == 0 {
		validationContext.DefaultValidationContext.MatchTypedSubjectAltNames = []*tlsv3.SubjectAltNameMatcher{
			{
				SanType: tlsv3.SubjectAltNameMatcher_DNS,
				Matcher: &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Exact{
						Exact: *tlsConfig.SNI,
					},
				},
			},
		}
		hasSANValidations = true
	}
	for _, san := range tlsConfig.SubjectAltNames {
		var sanType tlsv3.SubjectAltNameMatcher_SanType
		var value string

		// Exactly one of san.Hostname or san.URI is guaranteed to be set
		if san.Hostname != nil {
			sanType = tlsv3.SubjectAltNameMatcher_DNS
			value = *san.Hostname
		} else if san.URI != nil {
			sanType = tlsv3.SubjectAltNameMatcher_URI
			value = *san.URI
		}
		validationContext.DefaultValidationContext.MatchTypedSubjectAltNames = append(
			validationContext.DefaultValidationContext.MatchTypedSubjectAltNames,
			&tlsv3.SubjectAltNameMatcher{
				SanType: sanType,
				Matcher: &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Exact{
						Exact: value,
					},
				},
			},
		)
		hasSANValidations = true
	}

	return &tlsv3.CommonTlsContext_CombinedValidationContext{
		CombinedValidationContext: validationContext,
	}, hasSANValidations
}

func buildXdsUpstreamTLSSocketWthCert(tlsConfig *ir.TLSUpstreamConfig, requiresAutoSNI bool, endpointType EndpointType) (*corev3.TransportSocket, error) {
	tlsCtx := &tlsv3.UpstreamTlsContext{
		CommonTlsContext: &tlsv3.CommonTlsContext{
			TlsCertificateSdsSecretConfigs: nil,
			ValidationContextType:          nil,
		},
	}

	if !tlsConfig.InsecureSkipVerify {
		ctx, hasSANValidations := buildValidationContext(tlsConfig)
		tlsCtx.CommonTlsContext.ValidationContextType = ctx

		// Auto SNI SAN validation is only be enabled in the following cases:
		// 1. there aren't any other SAN validations
		// 2. InsecureSkipVerify is disabled
		// 3. SNI is configured (literal or auto)
		// 4. Endpoint is not a dynamic resolver, which uses a different strategy for Auto SAN validation
		// See here: https://www.envoyproxy.io/docs/envoy/latest/start/quick-start/securing#validate-an-endpoint-s-certificates-when-connecting
		// Also, only enable validation if InsecureSkipVerify id disabled
		if !hasSANValidations && (tlsConfig.SNI != nil || requiresAutoSNI || tlsConfig.AutoSNIFromEndpointHostname) && endpointType != EndpointTypeDynamicResolver {
			tlsCtx.AutoSniSanValidation = true
		}
	}

	if tlsConfig.SNI != nil {
		tlsCtx.Sni = *tlsConfig.SNI
	}

	if tlsConfig.AutoSNIFromEndpointHostname {
		tlsCtx.AutoHostSni = true
	}

	tlsParams := buildTLSParams(&tlsConfig.TLSConfig)
	if tlsParams != nil {
		tlsCtx.CommonTlsContext.TlsParams = tlsParams
	}

	if tlsConfig.ALPNProtocols != nil {
		tlsCtx.CommonTlsContext.AlpnProtocols = tlsConfig.ALPNProtocols
	}

	for _, clientCert := range tlsConfig.ClientCertificates {
		if sds := clientCert.SDS; sds != nil {
			clusterName := sdsClusterNameFromURL(sds.GetURL())
			sds := sdsSecretConfig(sds.SecretName, clusterName)
			tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs, sds)
			continue
		}
		tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs,
			&tlsv3.SdsSecretConfig{
				Name:      clientCert.Name,
				SdsConfig: makeConfigSource(),
			})
	}

	tlsCtxAny, err := proto.ToAnyWithValidation(tlsCtx)
	if err != nil {
		return nil, err
	}

	return &corev3.TransportSocket{
		Name: wellknown.TransportSocketTLS,
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: tlsCtxAny,
		},
	}, nil
}

// processClientCertificates adds the xDS secret for each client certificate in settings. idx
// resolves name-only references; it is nil on the policy backend paths (ext auth, JWKS, OIDC,
// extension backends), whose certificates always carry their own bytes.
func processClientCertificates(tCtx *types.ResourceVersionTable, settings []*ir.DestinationSetting, idx clientCertificateIndex) error {
	var errs error
	for _, st := range settings {
		if st.TLS != nil {
			for i := range st.TLS.ClientCertificates {
				secret := buildXdsTLSCertSecret(resolveClientCertificate(&st.TLS.ClientCertificates[i], idx))
				if secret != nil {
					if err := addXdsSecret(tCtx, secret); err != nil {
						errs = errors.Join(errs, err)
					}
				}
			}
		}
	}
	return errs
}
