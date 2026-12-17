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
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1a2 "sigs.k8s.io/gateway-api/apis/v1alpha2"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils"
)

const (
	TCPProtocol = "TCP"
	UDPProtocol = "UDP"

	L4Protocol = "L4"
	L7Protocol = "L7"

	// CACertKey is the key used in ConfigMaps and Secrets to store CA certificate data
	CACertKey  = "ca.crt"
	TLSCertKey = "tls.crt"
	// CRLKey is the key used in ConfigMaps and Secrets to store certificate revocation list data
	CRLKey = "ca.crl"
)

type NamespacedNameWithSection struct {
	types.NamespacedName
	gwapiv1.SectionName
}

type protocolPort struct {
	protocol gwapiv1.ProtocolType
	port     int32
}

func GroupPtr(name string) *gwapiv1.Group {
	group := gwapiv1.Group(name)
	return &group
}

func KindPtr(name string) *gwapiv1.Kind {
	kind := gwapiv1.Kind(name)
	return &kind
}

func NamespacePtr(name string) *gwapiv1.Namespace {
	namespace := gwapiv1.Namespace(name)
	return &namespace
}

func FromNamespacesPtr(fromNamespaces gwapiv1.FromNamespaces) *gwapiv1.FromNamespaces {
	return &fromNamespaces
}

func SectionNamePtr(name string) *gwapiv1.SectionName {
	sectionName := gwapiv1.SectionName(name)
	return &sectionName
}

func PortNumPtr(val int32) *gwapiv1.PortNumber {
	portNum := val
	return &portNum
}

func ObjectNamePtr(val string) *gwapiv1.ObjectName {
	objectName := gwapiv1.ObjectName(val)
	return &objectName
}

var (
	PathMatchTypeDerefOr       = ptr.Deref[gwapiv1.PathMatchType]
	GRPCMethodMatchTypeDerefOr = ptr.Deref[gwapiv1.GRPCMethodMatchType]
	HeaderMatchTypeDerefOr     = ptr.Deref[gwapiv1.HeaderMatchType]
	GRPCHeaderMatchTypeDerefOr = ptr.Deref[gwapiv1.GRPCHeaderMatchType]
	QueryParamMatchTypeDerefOr = ptr.Deref[gwapiv1.QueryParamMatchType]
)

// NamespaceDerefOr returns the dereferenced value of the provided Namespace in string
func NamespaceDerefOr(namespace *gwapiv1.Namespace, defaultNamespace string) string {
	if namespace != nil && *namespace != "" {
		return string(*namespace)
	}
	return defaultNamespace
}

func GroupDerefOr(group *gwapiv1.Group, defaultGroup string) string {
	if group != nil && *group != "" {
		return string(*group)
	}
	return defaultGroup
}

func KindDerefOr(kind *gwapiv1.Kind, defaultKind string) string {
	if kind != nil && *kind != "" {
		return string(*kind)
	}
	return defaultKind
}

// IsRefToGateway returns whether the provided parent ref is a reference
// to a Gateway with the given namespace/name, irrespective of whether a
// section/listener name has been specified (i.e. a parent ref to a listener
// on the specified gateway will return "true").
func IsRefToGateway(routeNamespace gwapiv1.Namespace, parentRef gwapiv1.ParentReference, gateway types.NamespacedName) bool {
	if parentRef.Group != nil && string(*parentRef.Group) != gwapiv1.GroupName {
		return false
	}

	if parentRef.Kind != nil && string(*parentRef.Kind) != resource.KindGateway {
		return false
	}

	ns := routeNamespace
	if parentRef.Namespace != nil {
		ns = *parentRef.Namespace
	}

	if string(ns) != gateway.Namespace {
		return false
	}

	return string(parentRef.Name) == gateway.Name
}

// GetReferencedListeners returns whether a given parent ref references a Gateway or ListenerSet
// in the given list, and if so, a list of the Listeners within that Gateway or ListenerSet that
// are included by the parent ref (either one specific Listener, or all Listeners
// in the Gateway or ListenerSet, depending on whether section name is specified or not).
func GetReferencedListeners(routeNamespace gwapiv1.Namespace, parentRef gwapiv1.ParentReference, gateways []*GatewayContext) (bool, []*ListenerContext) {
	var referencedListeners []*ListenerContext

	// The parentRef is an ListenerSet
	if isRefToListenerSet(parentRef) {
		ns := routeNamespace
		if parentRef.Namespace != nil {
			ns = *parentRef.Namespace
		}
		var matchedListenerSet bool
		for _, gateway := range gateways {
			for _, listener := range gateway.listeners {
				if !listener.isFromListenerSet() {
					continue
				}
				if listener.listenerSet.Namespace != string(ns) ||
					listener.listenerSet.Name != string(parentRef.Name) {
					continue
				}
				matchedListenerSet = true
				if (parentRef.SectionName == nil || *parentRef.SectionName == listener.Name) &&
					(parentRef.Port == nil || *parentRef.Port == listener.Port) {
					referencedListeners = append(referencedListeners, listener)
				}
			}
		}
		return matchedListenerSet, referencedListeners
	}

	// The parentRef is a Gateway
	for _, gateway := range gateways {
		if IsRefToGateway(routeNamespace, parentRef, utils.NamespacedName(gateway)) {
			for _, listener := range gateway.listeners {
				if listener.isFromListenerSet() {
					continue
				}
				// The parentRef may be to the entire Gateway, or to a specific listener.
				if (parentRef.SectionName == nil || *parentRef.SectionName == listener.Name) && (parentRef.Port == nil || *parentRef.Port == listener.Port) {
					referencedListeners = append(referencedListeners, listener)
				}
			}
			return true, referencedListeners
		}
	}

	return false, referencedListeners
}

func isRefToListenerSet(parentRef gwapiv1.ParentReference) bool {
	if parentRef.Kind != nil && string(*parentRef.Kind) == resource.KindListenerSet &&
		parentRef.Group != nil && string(*parentRef.Group) == gwapiv1.GroupVersion.Group {
		return true
	}
	return false
}

// IsHTTPRouteFilterRef returns true if the extensionRef refers to Envoy Gateway
// HTTPRouteFilter. Both group and kind must match, since an extension may register
// a resource with the same kind in a different group.
func IsHTTPRouteFilterRef(ref *gwapiv1.LocalObjectReference) bool {
	return ref != nil &&
		string(ref.Group) == egv1a1.GroupName &&
		string(ref.Kind) == egv1a1.KindHTTPRouteFilter
}

// ValidateHTTPRouteFilter validates the provided filter within HTTPRoute.
func ValidateHTTPRouteFilter(filter *gwapiv1.HTTPRouteFilter, extGKs ...schema.GroupKind) error {
	switch {
	case filter == nil:
		return errors.New("filter is nil")
	case filter.Type == gwapiv1.HTTPRouteFilterRequestMirror ||
		filter.Type == gwapiv1.HTTPRouteFilterURLRewrite ||
		filter.Type == gwapiv1.HTTPRouteFilterRequestRedirect ||
		filter.Type == gwapiv1.HTTPRouteFilterRequestHeaderModifier ||
		filter.Type == gwapiv1.HTTPRouteFilterResponseHeaderModifier ||
		filter.Type == gwapiv1.HTTPRouteFilterCORS:
		return nil
	case filter.Type == gwapiv1.HTTPRouteFilterExtensionRef:
		switch {
		case filter.ExtensionRef == nil:
			return errors.New("extensionRef field must be specified for an extended filter")
		case IsHTTPRouteFilterRef(filter.ExtensionRef):
			return nil
		default:
			for _, gk := range extGKs {
				if filter.ExtensionRef.Group == gwapiv1.Group(gk.Group) &&
					filter.ExtensionRef.Kind == gwapiv1.Kind(gk.Kind) {
					return nil
				}
			}
			return fmt.Errorf("unknown kind %s/%s", string(filter.ExtensionRef.Group), string(filter.ExtensionRef.Kind))
		}
	default:
		return fmt.Errorf("unsupported filter type %v", filter.Type)
	}
}

// ValidateGRPCRouteFilter validates the provided filter within GRPCRoute.
func ValidateGRPCRouteFilter(filter *gwapiv1.GRPCRouteFilter, extGKs ...schema.GroupKind) error {
	switch {
	case filter == nil:
		return errors.New("filter is nil")
	case filter.Type == gwapiv1.GRPCRouteFilterRequestMirror ||
		filter.Type == gwapiv1.GRPCRouteFilterRequestHeaderModifier ||
		filter.Type == gwapiv1.GRPCRouteFilterResponseHeaderModifier:
		return nil
	case filter.Type == gwapiv1.GRPCRouteFilterExtensionRef:
		switch {
		case filter.ExtensionRef == nil:
			return errors.New("extensionRef field must be specified for an extended filter")
		case IsHTTPRouteFilterRef(filter.ExtensionRef):
			return nil
		default:
			for _, gk := range extGKs {
				if filter.ExtensionRef.Group == gwapiv1.Group(gk.Group) &&
					filter.ExtensionRef.Kind == gwapiv1.Kind(gk.Kind) {
					return nil
				}
			}
			return fmt.Errorf("unknown kind %s/%s", string(filter.ExtensionRef.Group), string(filter.ExtensionRef.Kind))
		}
	default:
		return fmt.Errorf("unsupported filter type %v", filter.Type)
	}
}

// GatewayOwnerLabels returns the Gateway Owner labels using
// the provided namespace and name as the values.
func GatewayOwnerLabels(namespace, name string) map[string]string {
	return map[string]string{
		OwningGatewayNamespaceLabel: namespace,
		OwningGatewayNameLabel:      name,
	}
}

// GatewayClassOwnerLabel returns the GatewayCLass Owner label using
// the provided name as the value.
func GatewayClassOwnerLabel(name string) map[string]string {
	return map[string]string{OwningGatewayClassLabel: name}
}

// OwnerLabels returns the owner labels based on the mergeGateways setting
func OwnerLabels(gateway *gwapiv1.Gateway, mergeGateways bool) map[string]string {
	if mergeGateways {
		return GatewayClassOwnerLabel(string(gateway.Spec.GatewayClassName))
	}

	return GatewayOwnerLabels(gateway.Namespace, gateway.Name)
}

// computeHosts returns a list of intersecting listener hostnames and route hostnames
// that don't intersect with other listener hostnames.
func computeHosts(routeHostnames []string, listenerContext *ListenerContext) []string {
	return sets.List(sets.KeySet(computeHostsWithRouteHostname(routeHostnames, listenerContext)))
}

// computeHostsWithRouteHostname returns the same hosts as computeHosts, each mapped to
// the route hostname that produced it. When several route hostnames intersect the
// listener as the same host, the most specific one is kept (see hostnameSpecificity),
// since Gateway API resolves precedence between routes by their own hostnames rather
// than by the intersected host. The value is empty when the route has no hostnames and
// inherits the listener's.
func computeHostsWithRouteHostname(routeHostnames []string, listenerContext *ListenerContext) map[string]string {
	var listenerHostnameVal string
	if listenerContext != nil && listenerContext.Hostname != nil {
		listenerHostnameVal = string(*listenerContext.Hostname)
	}

	// No route hostnames specified: use the listener hostname if specified,
	// or else match all hostnames.
	if len(routeHostnames) == 0 {
		if len(listenerHostnameVal) > 0 {
			return map[string]string{listenerHostnameVal: ""}
		}

		return map[string]string{"*": ""}
	}

	hostnamesSet := map[string]string{}
	insert := func(host, routeHostname string) {
		if cur, ok := hostnamesSet[host]; !ok || hostnameSpecificity(routeHostname) > hostnameSpecificity(cur) {
			hostnamesSet[host] = routeHostname
		}
	}

	// Find intersecting hostnames
	for i := range routeHostnames {
		routeHostname := routeHostnames[i]

		// TODO ensure routeHostname is a valid hostname

		switch {
		// No listener hostname: use the route hostname.
		case len(listenerHostnameVal) == 0:
			insert(routeHostname, routeHostname)

		// Listener hostname matches the route hostname: use it.
		case listenerHostnameVal == routeHostname:
			insert(routeHostname, routeHostname)

		// Both listener and route hostnames are wildcards. If one pattern contains
		// the other, their intersection is the more specific hostname.
		// Examples:
		// - listener "*.example.com" and route "*.com" intersect as "*.example.com"
		// - listener "*.com" and route "*.example.com" intersect as "*.example.com"

		case strings.HasPrefix(listenerHostnameVal, "*") && strings.HasPrefix(routeHostname, "*"):
			// the route hostname must be more wildcard than the listener hostname to match
			// e.g. listener hostname *.example.com would match route hostname *.com.
			// use regex to check this
			if wildcardHostnameMatchesHostname(routeHostname, listenerHostnameVal) {
				insert(listenerHostnameVal, routeHostname)
			}

			if wildcardHostnameMatchesHostname(listenerHostnameVal, routeHostname) {
				insert(routeHostname, routeHostname)
			}

		// Listener has a wildcard hostname: check if the route hostname matches.
		case strings.HasPrefix(listenerHostnameVal, "*"):
			if wildcardHostnameMatchesHostname(listenerHostnameVal, routeHostname) {
				insert(routeHostname, routeHostname)
			}

		// Route has a wildcard hostname: check if the listener hostname matches.
		case strings.HasPrefix(routeHostname, "*"):
			if wildcardHostnameMatchesHostname(routeHostname, listenerHostnameVal) {
				insert(listenerHostnameVal, routeHostname)
			}
		}
	}

	// Filter out route hostnames that intersect with other listener hostnames
	var listeners []*ListenerContext
	if listenerContext != nil && listenerContext.gateway != nil {
		listeners = listenerContext.gateway.listeners
	}

	for _, listener := range listeners {
		if listenerContext == listener {
			continue
		}
		if listener.hostnameConflictLoser {
			continue
		}
		// A listener that will not be programmed cannot own a hostname. Letting it delete
		// one would strip the route from the valid listener and leave it attached to
		// nothing. The condition is read directly rather than through
		// isSpecValidForConflictChecks, which short-circuits on specValid and so misses a
		// listener that validated cleanly and was only conflicted afterwards - duplicate
		// hostnames with no winner being the case that leaves no flag behind.
		if hasInvalidCondition(listener) || listener.protocolConflicted {
			continue
		}
		if listenerContext != nil && listenerContext.Port != listener.Port {
			continue
		}
		if listener.Hostname == nil {
			continue
		}
		siblingHostname := string(*listener.Hostname)

		// A sibling listener owns a hostname when it matches that hostname at least as
		// specifically as this listener does. Deleting the sibling's own hostname as a
		// literal string only landed when the set happened to hold that same string, so
		// a concrete route hostname under a nested wildcard sibling was never removed.
		//
		// Equal specificity means an identical hostname, where the winner is picked by
		// the hostnameConflictLoser guard above: only the loser reaches this loop with
		// the winner as its sibling, so the two can never delete each other's hosts.
		for h := range hostnamesSet {
			if hostnameMatches(siblingHostname, h) &&
				hostnameSpecificity(siblingHostname) >= hostnameSpecificity(listenerHostnameVal) {
				delete(hostnamesSet, h)
			}
		}
	}

	return hostnamesSet
}

// routeIntersectsListener reports whether the route hostnames intersect the listener's
// own hostname. This decides route acceptance and attachment, so unlike computeHosts it
// ignores sibling listeners: a route whose hostnames are all owned by a more specific
// sibling is still accepted by and attached to the listener it references, it just has
// no hosts to program there.
func routeIntersectsListener(routeHostnames []string, listener *ListenerContext) bool {
	// Without a gateway, computeHosts has no sibling listeners to filter against.
	return len(computeHosts(routeHostnames, &ListenerContext{Listener: listener.Listener})) > 0
}

// hostnameMatches reports whether listenerHostname matches hostname, treating a
// leading "*" in listenerHostname as a wildcard. Identical strings match:
// wildcardHostnameMatchesHostname deliberately returns false when both sides are the
// same wildcard, so that case is handled here rather than there.
func hostnameMatches(listenerHostname, hostname string) bool {
	if listenerHostname == hostname {
		return true
	}
	if strings.HasPrefix(listenerHostname, "*") {
		return wildcardHostnameMatchesHostname(listenerHostname, hostname)
	}
	return false
}

// hostnameSpecificity ranks how narrowly a listener hostname matches. An exact
// hostname is more specific than any wildcard; between two wildcards the longer
// suffix wins, so "*.dev.example.com" outranks "*.example.com"; and an empty
// hostname, which matches everything, is less specific than either.
func hostnameSpecificity(hostname string) int {
	// An empty listener hostname matches every hostname, making it the least specific
	// listener there is. It has no "*" prefix, so without this it would fall through
	// to the exact-hostname branch and rank as the most specific instead.
	if hostname == "" {
		return -1
	}
	if !strings.HasPrefix(hostname, "*") {
		return math.MaxInt
	}
	return len(strings.TrimPrefix(hostname, "*"))
}

// wildcardHostnameMatchesHostname returns true if wildcardHostname matches hostname.
// ref: https://github.com/kubernetes-sigs/gateway-api/pull/1173, this's different with RFC-2818
// e.g. *.com matches *.example.com, *.example.com matches foo.example.com
func wildcardHostnameMatchesHostname(wildcardHostname, hostname string) bool {
	// Strip the leading "*" from wildcardHostname
	wildcardSuffix := strings.TrimPrefix(wildcardHostname, "*")

	// If hostname is not a wildcard, check if it matches the pattern
	if !strings.HasPrefix(hostname, "*") {
		// hostname must end with the wildcard suffix
		if !strings.HasSuffix(hostname, wildcardSuffix) {
			return false
		}
		// The part before the suffix should be non-empty (there's a label matching the wildcard)
		wildcardMatch := strings.TrimSuffix(hostname, wildcardSuffix)
		return len(wildcardMatch) > 0
	}

	// Both are wildcards - strip the leading "*" from hostname too
	hostnameSuffix := strings.TrimPrefix(hostname, "*")

	// Check if the hostname suffix ends with the wildcard suffix
	// This means wildcardHostname is a broader pattern
	if !strings.HasSuffix(hostnameSuffix, wildcardSuffix) {
		return false
	}

	// Get the remaining part after removing the wildcard suffix from hostname
	remaining := strings.TrimSuffix(hostnameSuffix, wildcardSuffix)

	// The remaining part should have content (can't be identical patterns)
	// and should start with "." to be a valid subdomain
	return len(remaining) > 0 && strings.HasPrefix(remaining, ".")
}

func containsPort(ports []*protocolPort, port *protocolPort) bool {
	for _, protocolPort := range ports {
		curProtocol, curLevel := layer4Protocol(protocolPort)
		myProtocol, myLevel := layer4Protocol(port)
		if protocolPort.port == port.port && (curProtocol == myProtocol && curLevel == myLevel) {
			return true
		}
	}
	return false
}

// layer4Protocol returns listener L4 protocol and listen protocol level
func layer4Protocol(protocolPort *protocolPort) (string, string) {
	switch protocolPort.protocol {
	case gwapiv1.HTTPProtocolType, gwapiv1.HTTPSProtocolType, gwapiv1.TLSProtocolType:
		return TCPProtocol, L7Protocol
	case gwapiv1.TCPProtocolType:
		return TCPProtocol, L4Protocol
	default:
		return UDPProtocol, L4Protocol
	}
}

type crossNamespaceFrom struct {
	group     string
	kind      string
	namespace string
}

type crossNamespaceTo struct {
	group     string
	kind      string
	namespace string
	name      string
}

func irStringKey(gatewayNs, gatewayName string) string {
	return fmt.Sprintf("%s/%s", gatewayNs, gatewayName)
}

// extractGatewayNameFromListener extracts the gateway name from an IR listener name.
// The listener name format can be:
// - Gateway: "namespace/gateway/listener"
// - ListenerSet: "namespace/gateway/xls-ns/xls-name/listener"
// Returns "namespace/gateway/" in both cases.
func extractGatewayNameFromListener(listenerName string) string {
	parts := strings.Split(listenerName, "/")
	if len(parts) >= 2 {
		return fmt.Sprintf("%s/%s/", parts[0], parts[1])
	}
	// should never happen
	return listenerName
}

func extractListenerSetPrefixFromListener(listenerName string) string {
	parts := strings.Split(listenerName, "/")
	if len(parts) >= 4 {
		// Trailing slash is intentional: prevents a ListenerSet name from falsely
		// matching another whose name shares the same string prefix (e.g. "ext" matching "ext-b")
		// when used as a prefix in strings.Index comparisons.
		return fmt.Sprintf("%s/%s/%s/%s/", parts[0], parts[1], parts[2], parts[3])
	}
	// should never happen
	return listenerName
}

func irListenerName(listener *ListenerContext) string {
	if listener.isFromListenerSet() {
		return fmt.Sprintf("%s/%s/%s/%s/%s", listener.gateway.Namespace, listener.gateway.Name, listener.listenerSet.Namespace, listener.listenerSet.Name, listener.Name)
	}
	return fmt.Sprintf("%s/%s/%s", listener.gateway.Namespace, listener.gateway.Name, listener.Name)
}

func gatewayDirectListeners(gtwCtx *GatewayContext) []*ListenerContext {
	listeners := make([]*ListenerContext, 0, len(gtwCtx.listeners))
	for _, listener := range gtwCtx.listeners {
		if listener.isFromListenerSet() {
			continue
		}
		listeners = append(listeners, listener)
	}
	return listeners
}

func gatewayPolicyTargetListeners(
	gtwCtx *GatewayContext,
	target policyTargetReferenceWithSectionName,
) []*ListenerContext {
	listeners := make([]*ListenerContext, 0, len(gtwCtx.listeners))
	for _, listener := range gtwCtx.listeners {
		if target.SectionName != nil {
			if listener.isFromListenerSet() || listener.Name != *target.SectionName {
				continue
			}
		}
		listeners = append(listeners, listener)
	}
	return listeners
}

func listenerSetPolicyTargetListeners(
	gtwCtx *GatewayContext,
	listenerSet *gwapiv1.ListenerSet,
	target policyTargetReferenceWithSectionName,
) []*ListenerContext {
	listeners := make([]*ListenerContext, 0, len(gtwCtx.listeners))
	for _, listener := range gtwCtx.listeners {
		if !listener.isFromListenerSet() {
			continue
		}
		if listener.listenerSet.Namespace != listenerSet.Namespace || listener.listenerSet.Name != listenerSet.Name {
			continue
		}
		if target.SectionName != nil && listener.Name != *target.SectionName {
			continue
		}
		listeners = append(listeners, listener)
	}
	return listeners
}

func irListenerPortName(proto ir.ProtocolType, port int32) string {
	return strings.ToLower(fmt.Sprintf("%s-%d", proto, port))
}

func irRoutePrefix(route RouteContext) string {
	// add a "/" at the end of the prefix to prevent mismatching routes with the
	// same prefix. For example, route prefix "/foo/" should not match a route "/foobar".
	return fmt.Sprintf("%s/%s/%s/", strings.ToLower(string(route.GetRouteType())), route.GetNamespace(), route.GetName())
}

func irRouteName(route RouteContext, ruleIdx, matchIdx int) string {
	return fmt.Sprintf("%srule/%d/match/%d", irRoutePrefix(route), ruleIdx, matchIdx)
}

func irTCPRouteName(route RouteContext) string {
	return fmt.Sprintf("%s/%s/%s", strings.ToLower(string(route.GetRouteType())), route.GetNamespace(), route.GetName())
}

func irUDPRouteName(route RouteContext) string {
	return irTCPRouteName(route)
}

func irRouteDestinationName(route RouteContext, ruleIdx int) string {
	return fmt.Sprintf("%srule/%d", irRoutePrefix(route), ruleIdx)
}

func irDestinationSettingName(destName string, backendIdx int) string {
	return fmt.Sprintf("%s/backend/%d", destName, backendIdx)
}

// irBackendClusterName names a BackendCluster shared across routes that reference the same
// backend.
func irBackendClusterName(key *BackendClusterKey) string {
	base := fmt.Sprintf("%s/%s/%s/%d", strings.ToLower(key.Kind), key.Namespace, key.Name, key.Port)
	if key.Protocol == "" {
		return base
	}
	return base + "/" + strings.ToLower(string(key.Protocol))
}

// irBackendClusterStatName names a BackendCluster's stats after its backend, in the same
// <namespace>/<name> format that %BACKEND_REFS% uses, so stat names stay the same when
// merging is turned on. The kind is left out: a Service and a Backend with the
// same name in one namespace is rare and isn't worth longer stat names. A new operator can
// add it if needed.
func irBackendClusterStatName(key *BackendClusterKey) string {
	return fmt.Sprintf("%s/%s", key.Namespace, key.Name)
}

func irExtensionResourceName(key *ExtensionResourceKey) string {
	if key.Group == "" {
		return fmt.Sprintf("%s/%s/%s", strings.ToLower(key.Kind), key.Namespace, key.Name)
	}
	return fmt.Sprintf("%s/%s/%s/%s", strings.ToLower(key.Group), strings.ToLower(key.Kind), key.Namespace, key.Name)
}

func irRuleName(policyNamespace, policyName string, ruleIndex int) string {
	return fmt.Sprintf("%s/%s/rule/%d", policyNamespace, policyName, ruleIndex)
}

// irTLSConfigs produces a defaulted IR TLSConfig
func (t *Translator) irTLSConfigs(config *ListenerTLSConfig, gwIR *ir.Xds, gatewayCtx *GatewayContext) *ir.TLSConfig {
	if len(config.secrets) == 0 && config.frontendTLSValidation == nil {
		return nil
	}

	tlsListenerConfigs := &ir.TLSConfig{
		Certificates: make([]ir.TLSCertificate, len(config.secrets)),
	}
	for i, secret := range config.secrets {
		if secret.extensionSecret != nil {
			tlsListenerConfigs.Certificates[i] = t.getTLSCertificateFromExtensionRef(secret.extensionSecret, gwIR, gatewayCtx)
			continue
		}
		tlsListenerConfigs.Certificates[i] = t.getTLSCertificateFromSecret(secret.kubernetesSecret)
	}

	if config.frontendTLSValidation != nil && config.frontendTLSValidation.ValidateError == nil {
		tlsListenerConfigs.CACertificate = config.frontendTLSValidation.TLSCACertificate
		tlsListenerConfigs.ClientValidationEnabled = true
		convertClientValidationModeType(config.frontendTLSValidation.Mode, tlsListenerConfigs)
		// TODO: setTLSClientValidationContext when Gateway API support.
	}

	return tlsListenerConfigs
}

func convertClientValidationModeType(mode egv1a1.ClientValidationModeType, irTLSConfig *ir.TLSConfig) {
	switch mode {
	case egv1a1.ClientValidationRequest:
		irTLSConfig.RequireClientCertificate = false
		irTLSConfig.AcceptUntrusted = true
	case egv1a1.ClientValidationRequireAny:
		irTLSConfig.RequireClientCertificate = true
		irTLSConfig.AcceptUntrusted = true
	case egv1a1.ClientValidationVerifyIfGiven:
		irTLSConfig.RequireClientCertificate = false
		irTLSConfig.AcceptUntrusted = false
	case egv1a1.ClientValidationRequireAndVerify:
		irTLSConfig.RequireClientCertificate = true
		irTLSConfig.AcceptUntrusted = false
	default:
		irTLSConfig.RequireClientCertificate = true
		irTLSConfig.AcceptUntrusted = false
	}
}

func isValidClientCertificateRef(tlsSecret *corev1.Secret) bool {
	return tlsSecret.Data[corev1.TLSCertKey] != nil && tlsSecret.Data[corev1.TLSPrivateKeyKey] != nil
}

func (t *Translator) getTLSCertificateFromSecret(tlsSecret *corev1.Secret) ir.TLSCertificate {
	if tlsSecret.Type == egv1a1.SDSSecretType {
		sdsConfig, downgraded, _ := ir.NewSDSConfig(tlsSecret)
		if downgraded {
			t.Logger.Sugar().Warn("SDS reference secret has no tlsSettings for an https URL, falling back to http",
				"secret", types.NamespacedName{Namespace: tlsSecret.Namespace, Name: tlsSecret.Name},
			)
		}
		return ir.TLSCertificate{Name: irTLSListenerConfigName(tlsSecret), SDS: sdsConfig}
	}

	cert := ir.TLSCertificate{
		Name:        irTLSListenerConfigName(tlsSecret),
		Certificate: tlsSecret.Data[corev1.TLSCertKey],
		PrivateKey:  tlsSecret.Data[corev1.TLSPrivateKeyKey],
	}

	ocspStaple, ok := tlsSecret.Data[egv1a1.TLSOCSPKey]
	if ok && len(ocspStaple) > 0 {
		cert.OCSPStaple = ocspStaple
	}
	return cert
}

// getTLSCertificateFromExtensionRef builds the IR certificate for a listener certificate
// resolved from an extension-registered kind. No key material is carried: how Envoy obtains
// the certificate is decided by the extension server via the Secret hook.
func (t *Translator) getTLSCertificateFromExtensionRef(obj *unstructured.Unstructured, gwIR *ir.Xds, gatewayCtx *GatewayContext) ir.TLSCertificate {
	return ir.TLSCertificate{
		Name:         irTLSExtensionCertificateName(obj),
		ExtensionRef: t.getOrCreateExtensionResource(gwIR, gatewayCtx, obj),
	}
}

// irTLSExtensionCertificateName is the IR-level identifier for an extension-resolved
// certificate. It is scoped by group and kind as well as namespace and name, so two
// providers may use the same resource name without colliding. This is not the xDS secret
// name -- that is chosen by the extension server.
func irTLSExtensionCertificateName(obj *unstructured.Unstructured) string {
	gvk := obj.GroupVersionKind()
	return fmt.Sprintf("%s/%s/%s/%s", gvk.Group, gvk.Kind, obj.GetNamespace(), obj.GetName())
}

// irTLSConfigsForTCPListener creates an IR TLSConfig with defaults appropriate
// for TCP/TLS routes, e.g. disabling ALPN
func (t *Translator) irTLSConfigsForTCPListener(config *ListenerTLSConfig, gwIR *ir.Xds, gatewayCtx *GatewayContext) *ir.TLSConfig {
	tlsListenerConfigs := t.irTLSConfigs(config, gwIR, gatewayCtx)

	// Envoy Gateway disables ALPN by default for non-HTTPS listeners
	// by setting an empty slice instead of a nil slice
	if tlsListenerConfigs != nil {
		tlsListenerConfigs.ALPNProtocols = []string{}
	}

	return tlsListenerConfigs
}

func irTLSListenerConfigName(secret *corev1.Secret) string {
	return fmt.Sprintf("%s/%s", secret.Namespace, secret.Name)
}

func irGatewayTLSCACertName(gtw *gwapiv1.Gateway, suffix string) string {
	return fmt.Sprintf("gateway/%s/%s/%s/%s", gtw.Namespace, gtw.Name, suffix, CACertKey)
}

func frontendValidationMode(mode gwapiv1.FrontendValidationModeType) egv1a1.ClientValidationModeType {
	switch mode {
	case gwapiv1.AllowValidOnly:
		return egv1a1.ClientValidationRequireAndVerify
	case gwapiv1.AllowInsecureFallback:
		return egv1a1.ClientValidationRequest
	default:
		return egv1a1.ClientValidationRequireAndVerify
	}
}

func irTLSCACertName(namespace, name string) string {
	return fmt.Sprintf("%s/%s/%s", namespace, name, CACertKey)
}

func irTLSCrlName(namespace, name string) string {
	return fmt.Sprintf("%s/%s/%s", namespace, name, CRLKey)
}

func IsMergeGatewaysEnabled(resources *resource.Resources) bool {
	// Check GatewayClass-level EnvoyProxy first (higher priority)
	if resources.EnvoyProxyForGatewayClass != nil &&
		resources.EnvoyProxyForGatewayClass.Spec.MergeGateways != nil {
		return *resources.EnvoyProxyForGatewayClass.Spec.MergeGateways
	}

	// Fall back to default EnvoyProxySpec from EnvoyGateway configuration
	if resources.EnvoyProxyDefaultSpec != nil &&
		resources.EnvoyProxyDefaultSpec.MergeGateways != nil {
		return *resources.EnvoyProxyDefaultSpec.MergeGateways
	}

	return false
}

// ResolveMergeBackendsConfig resolves MergeBackends config, preferring the GatewayClass-level
// EnvoyProxy over the global default. Returns nil when MergeBackends is unset in both.
func ResolveMergeBackendsConfig(resources *resource.Resources) *MergeBackendsConfig {
	if resources.EnvoyProxyForGatewayClass != nil &&
		resources.EnvoyProxyForGatewayClass.Spec.MergeBackends != nil {
		cfg := resources.EnvoyProxyForGatewayClass.Spec.MergeBackends
		return &MergeBackendsConfig{Selector: cfg.Selector}
	}

	// Fall back to default EnvoyProxySpec from EnvoyGateway configuration
	if resources.EnvoyProxyDefaultSpec != nil &&
		resources.EnvoyProxyDefaultSpec.MergeBackends != nil {
		cfg := resources.EnvoyProxyDefaultSpec.MergeBackends
		return &MergeBackendsConfig{Selector: cfg.Selector}
	}

	return nil
}

func protocolSliceToStringSlice(protocols []gwapiv1.ProtocolType) []string {
	protocolStrings := make([]string, 0, len(protocols))
	for _, protocol := range protocols {
		protocolStrings = append(protocolStrings, string(protocol))
	}
	return protocolStrings
}

// getAncestorRefForPolicy returns Gateway as an ancestor reference for policy.
func getAncestorRefForPolicy(gatewayNN types.NamespacedName, sectionName *gwapiv1a2.SectionName) gwapiv1.ParentReference {
	return gwapiv1.ParentReference{
		Group:       GroupPtr(gwapiv1.GroupName),
		Kind:        KindPtr(resource.KindGateway),
		Namespace:   NamespacePtr(gatewayNN.Namespace),
		Name:        gwapiv1.ObjectName(gatewayNN.Name),
		SectionName: sectionName,
	}
}

// getAncestorRefForListenerSetPolicy returns a ListenerSet as an ancestor reference for policy.
// Used when a policy directly targets a ListenerSet, since the ListenerSet is the relevant
// ancestor at which acceptance status meaningfully differs.
func getAncestorRefForListenerSetPolicy(lsNN types.NamespacedName, sectionName *gwapiv1a2.SectionName) gwapiv1.ParentReference {
	return gwapiv1.ParentReference{
		Group:       GroupPtr(gwapiv1.GroupName),
		Kind:        KindPtr(resource.KindListenerSet),
		Namespace:   NamespacePtr(lsNN.Namespace),
		Name:        gwapiv1.ObjectName(lsNN.Name),
		SectionName: sectionName,
	}
}

// getAncestorRefForGatewayClassPolicy returns a GatewayClass as an ancestor reference for policy.
// Used when a policy directly targets a GatewayClass, which is only meaningful when the Gateways
// under that class are merged into a single xDS IR.
func getAncestorRefForGatewayClassPolicy(name gwapiv1.ObjectName, sectionName *gwapiv1a2.SectionName) gwapiv1.ParentReference {
	return gwapiv1.ParentReference{
		Group:       GroupPtr(gwapiv1.GroupName),
		Kind:        KindPtr(resource.KindGatewayClass),
		Name:        name,
		SectionName: sectionName,
	}
}

type policyTargetRouteKey struct {
	Kind      string
	Namespace string
	Name      string
}

// backendPolicyKey identifies a backend-targeted BackendTrafficPolicy's target, for conflict
// detection.
type backendPolicyKey struct {
	Kind      string
	Namespace string
	Name      string
}

func backendPolicyKeyFromTarget(target policyTargetReferenceWithSectionName) backendPolicyKey {
	return backendPolicyKey{
		Kind:      string(target.Kind),
		Namespace: string(target.Namespace),
		Name:      string(target.Name),
	}
}

// backendPolicyKeyFromMetadata builds the same key from a BackendCluster's Metadata, so it can be
// matched against the map backendPolicyKeyFromTarget populates. Returns the zero key for nil.
func backendPolicyKeyFromMetadata(md *ir.ResourceMetadata) backendPolicyKey {
	if md == nil {
		return backendPolicyKey{}
	}
	return backendPolicyKey{Kind: md.Kind, Namespace: md.Namespace, Name: md.Name}
}

type policyRouteTargetContext struct {
	RouteContext
	attached             bool
	attachedToRouteRules sets.Set[string]
}

type policyListenerSetTargetContext struct {
	*gwapiv1.ListenerSet
	attached            bool
	attachedToListeners sets.Set[string]
}

type policyGatewayTargetContext struct {
	*GatewayContext
	attached            bool
	attachedToListeners sets.Set[string]
}

type policyScopeKind string

const (
	policyScopeKindGateway             policyScopeKind = "Gateway"
	policyScopeKindGatewayListener     policyScopeKind = "GatewayListener"
	policyScopeKindListenerSet         policyScopeKind = "ListenerSet"
	policyScopeKindListenerSetListener policyScopeKind = "ListenerSetListener"
	policyScopeKindRoute               policyScopeKind = "Route"
	policyScopeKindRouteRule           policyScopeKind = "RouteRule"
)

// routeKindTag is a compact tag for the route kind a Route/RouteRule scope carries, keeping
// policyScope small enough to pass by value (a plain string field here would push the struct
// past gocritic's hugeParam threshold). Different route kinds are distinct CRDs and can share a
// NamespacedName, so this must be part of the scope's identity.
type routeKindTag uint8

const (
	routeKindTagNone routeKindTag = iota
	routeKindTagHTTPRoute
	routeKindTagGRPCRoute
	routeKindTagTLSRoute
	routeKindTagTCPRoute
	routeKindTagUDPRoute
)

// routeKindTagFor maps a route's GVK Kind string to its compact tag.
func routeKindTagFor(kind string) routeKindTag {
	switch kind {
	case resource.KindHTTPRoute:
		return routeKindTagHTTPRoute
	case resource.KindGRPCRoute:
		return routeKindTagGRPCRoute
	case resource.KindTLSRoute:
		return routeKindTagTLSRoute
	case resource.KindTCPRoute:
		return routeKindTagTCPRoute
	case resource.KindUDPRoute:
		return routeKindTagUDPRoute
	}
	return routeKindTagNone
}

// policyScope identifies a policy attachment point.
type policyScope struct {
	Kind           policyScopeKind
	NamespacedName types.NamespacedName
	SectionName    gwapiv1.SectionName
	RouteKind      routeKindTag
}

// resourceScope returns the whole-resource scope corresponding to this scope.
//   - GatewayListener     -> Gateway
//   - ListenerSetListener -> ListenerSet
//   - RouteRule           -> Route
//
// Whole-resource kinds return themselves.
func (s policyScope) resourceScope() policyScope {
	switch s.Kind {
	case policyScopeKindGatewayListener:
		return policyScope{Kind: policyScopeKindGateway, NamespacedName: s.NamespacedName}
	case policyScopeKindListenerSetListener:
		return policyScope{Kind: policyScopeKindListenerSet, NamespacedName: s.NamespacedName}
	case policyScopeKindRouteRule:
		return policyScope{Kind: policyScopeKindRoute, NamespacedName: s.NamespacedName, RouteKind: s.RouteKind}
	}
	return s
}

func gatewayScope(nn types.NamespacedName) policyScope {
	return policyScope{Kind: policyScopeKindGateway, NamespacedName: nn}
}

func gatewayListenerScope(nn types.NamespacedName, section gwapiv1.SectionName) policyScope {
	return policyScope{Kind: policyScopeKindGatewayListener, NamespacedName: nn, SectionName: section}
}

func listenerSetScope(nn types.NamespacedName) policyScope {
	return policyScope{Kind: policyScopeKindListenerSet, NamespacedName: nn}
}

func listenerSetListenerScope(nn types.NamespacedName, section gwapiv1.SectionName) policyScope {
	return policyScope{Kind: policyScopeKindListenerSetListener, NamespacedName: nn, SectionName: section}
}

func routeScope(nn types.NamespacedName, routeKind string) policyScope {
	return policyScope{Kind: policyScopeKindRoute, NamespacedName: nn, RouteKind: routeKindTagFor(routeKind)}
}

func routeRuleScope(nn types.NamespacedName, routeKind string, section gwapiv1.SectionName) policyScope {
	return policyScope{Kind: policyScopeKindRouteRule, NamespacedName: nn, RouteKind: routeKindTagFor(routeKind), SectionName: section}
}

// policyScopeGraph records policy scope relationships used for both override
// and merge status calculations.
//
// The graph keeps two separate views:
//   - childrenByParent records policy relationship edges, such as a Route
//     policy overriding or merging into a Gateway listener policy.
//   - containmentIndex records structural containment between scopes, such as
//     GatewayListener under Gateway or ListenerSet under Gateway. It lets
//     resource-level lookups find policies attached to more specific scopes
//     without treating containment as a policy relationship.
type policyScopeGraph struct {
	// childrenByParent maps a parent policy scope to the directly related child
	// scopes recorded under it.
	childrenByParent map[policyScope]sets.Set[policyScope]

	// containmentIndex maps a resource scope to structurally contained scopes.
	// It is an index for traversal only; entries here do not mean a child policy
	// overrides or merges into the resource policy.
	containmentIndex map[policyScope]sets.Set[policyScope]
}

func newPolicyScopeGraph() policyScopeGraph {
	return policyScopeGraph{
		childrenByParent: map[policyScope]sets.Set[policyScope]{},
		containmentIndex: map[policyScope]sets.Set[policyScope]{},
	}
}

// Add records a parent -> child edge.
//
// If parent is a section/rule scope, index it under its whole-resource scope so
// resource-level lookups can reach relationships attached to more specific
// scopes. For example:
//   - GatewayListener -> Gateway
//   - ListenerSetListener -> ListenerSet
//   - RouteRule -> Route
func (g policyScopeGraph) Add(parent, child policyScope) {
	if g.childrenByParent[parent] == nil {
		g.childrenByParent[parent] = sets.New[policyScope]()
	}
	g.childrenByParent[parent].Insert(child)

	switch parent.Kind {
	case policyScopeKindGatewayListener,
		policyScopeKindListenerSetListener,
		policyScopeKindRouteRule:
		g.indexContainment(parent.resourceScope(), parent)
	}
}

// RegisterListenerSet records ListenerSet containment under its parent Gateway.
// This cross-kind relationship cannot be derived from a ListenerSet scope alone,
// so callers provide the parent Gateway explicitly.
func (g policyScopeGraph) RegisterListenerSet(lsNN, gwNN types.NamespacedName) {
	g.indexContainment(gatewayScope(gwNN), listenerSetScope(lsNN))
}

// indexContainment records a structural containment edge used only for
// descendant traversal.
func (g policyScopeGraph) indexContainment(containingScope, containedScope policyScope) {
	if g.containmentIndex[containingScope] == nil {
		g.containmentIndex[containingScope] = sets.New[policyScope]()
	}
	g.containmentIndex[containingScope].Insert(containedScope)
}

// GetDirectChildren returns scopes recorded directly under parent. No traversal.
func (g policyScopeGraph) GetDirectChildren(parent policyScope) sets.Set[policyScope] {
	result := sets.New[policyScope]()
	if items, ok := g.childrenByParent[parent]; ok {
		result.Insert(items.UnsortedList()...)
	}
	return result
}

// GetWithDescendants returns the scopes directly related to parent, plus scopes
// related to structurally contained descendants of parent.
//
//   - Resource-level kind (Gateway / ListenerSet / Route): walks every scope under
//     containmentIndex[parent]; for nested containers (Gateway containing
//     ListenerSet), descends one more level into the LS's own containmentIndex.
//   - Section-level kind (GatewayListener / ListenerSetListener): includes Route
//     entries recorded on the Resource-level, because a Resource-level Route attachment applies through each listener.
func (g policyScopeGraph) GetWithDescendants(parent policyScope) sets.Set[policyScope] {
	result := g.GetDirectChildren(parent)

	switch parent.Kind {
	case policyScopeKindGateway, policyScopeKindListenerSet, policyScopeKindRoute:
		// Resource-level scope: walk descendants.
		for desc := range g.containmentIndex[parent] {
			for child := range g.childrenByParent[desc] {
				result.Insert(child)
			}
			// Nested container (e.g. ListenerSet under Gateway): descend into
			// the nested container's own containment index to gather
			// listener-level entries beneath it.
			if desc.Kind == policyScopeKindListenerSet {
				for sub := range g.containmentIndex[desc] {
					for child := range g.childrenByParent[sub] {
						result.Insert(child)
					}
				}
			}
		}
	case policyScopeKindGatewayListener, policyScopeKindListenerSetListener:
		// Section-level scope: inherit Route entries from the Resource-level.
		for child := range g.childrenByParent[parent.resourceScope()] {
			if child.Kind == policyScopeKindRoute {
				result.Insert(child)
			}
		}
	}
	return result
}

// maxNamesListed bounds the names a condition message lists per kind. A policy over a large
// fleet would otherwise push the message past the condition size limit, where truncation
// cuts the tail; the first names are enough to point at what to fix.
const maxNamesListed = 20

// formatPolicyScopes builds a status message describing a set of scopes,
// grouping entries by kind.
//
// Output: "these gateway listeners: [...] and these listener sets: [...] and
// these listener set listeners: [...] and these routes: [...] and these route rules: [...]".
//
// Returns "" when scopes is empty.
func formatPolicyScopes(scopes sets.Set[policyScope]) string {
	if scopes.Len() == 0 {
		return ""
	}

	byKind := map[policyScopeKind][]string{}
	for sc := range scopes {
		entry := sc.NamespacedName.String()
		if sc.SectionName != "" {
			entry = fmt.Sprintf("%s/%s", entry, sc.SectionName)
		}
		byKind[sc.Kind] = append(byKind[sc.Kind], entry)
	}
	for k := range byKind {
		sort.Strings(byKind[k])
	}

	order := []struct {
		Kind  policyScopeKind
		Label string
	}{
		{policyScopeKindGatewayListener, "these gateway listeners"},
		{policyScopeKindListenerSet, "these listenersets"},
		{policyScopeKindListenerSetListener, "these listenerset listeners"},
		{policyScopeKindRoute, "these routes"},
		{policyScopeKindRouteRule, "these route rules"},
	}

	parts := make([]string, 0, len(order))
	for _, o := range order {
		if list, ok := byKind[o.Kind]; ok {
			parts = append(parts, fmt.Sprintf("%s: %s", o.Label, formatNameList(list)))
		}
	}
	return strings.Join(parts, " and ")
}

// formatNameList renders a sorted name list the way formatPolicyScopes always has, as
// "[a b c]", keeping the first maxNamesListed names and counting the rest.
func formatNameList(names []string) string {
	if len(names) <= maxNamesListed {
		return fmt.Sprintf("%v", names)
	}
	return fmt.Sprintf("%v and %d more", names[:maxNamesListed], len(names)-maxNamesListed)
}

// listenersWithSameHTTPPort returns a list of the names of all other HTTP listeners
// that would share the same filter chain as the provided listener when translated
// to XDS
func listenersWithSameHTTPPort(xdsIR *ir.Xds, listener *ir.HTTPListener) []string {
	// if TLS is enabled, the listener would have its own filterChain in Envoy, so
	// no conflicts are possible
	if listener.TLS != nil {
		return nil
	}
	res := []string{}
	for _, http := range xdsIR.HTTP {
		if http == listener {
			continue
		}
		// Non-TLS listeners can be distinguished by their ports
		if http.Port == listener.Port {
			res = append(res, http.Name)
		}
	}
	return res
}

func parseCIDR(cidr string) (*ir.CIDRMatch, error) {
	ip, ipn, err := net.ParseCIDR(cidr)
	if err != nil {
		return nil, err
	}

	mask, _ := ipn.Mask.Size()
	return &ir.CIDRMatch{
		CIDR:    ipn.String(),
		MaskLen: uint32(mask),
		IsIPv6:  ip.To4() == nil,
	}, nil
}

func irConfigName(policy client.Object) string {
	return fmt.Sprintf(
		"%s/%s",
		strings.ToLower(policy.GetObjectKind().GroupVersionKind().Kind),
		utils.NamespacedName(policy).String())
}

type targetRefWithTimestamp struct {
	policyTargetReferenceWithSectionName
	CreationTimestamp metav1.Time
}

// policyTargetReferenceWithSectionName extends the Gateway API's LocalPolicyTargetReference to include a Namespace field.
// This is necessary because policies may reference targets in other namespaces.
type policyTargetReferenceWithSectionName struct {
	// Group is the group of the target resource.
	// +required
	Group gwapiv1.Group `json:"group"`

	// Kind is kind of the target resource.
	// +required
	Kind gwapiv1.Kind `json:"kind"`

	// Name is the name of the target resource.
	// +required
	Name gwapiv1.ObjectName `json:"name"`

	// Namespace is the namespace of the target resource. When unspecified, it is assumed to be in the same namespace as the policy.
	Namespace gwapiv1.Namespace `json:"namespace"`

	// SectionName is the name of a section within the target resource. When
	// unspecified, this targetRef targets the entire resource. In the following
	// resources, SectionName is interpreted as the following:
	//
	// * Gateway: Listener name
	// * HTTPRoute: HTTPRouteRule name
	// * Service: Port name
	//
	// If a SectionName is specified, but does not exist on the targeted object,
	// the Policy must fail to attach, and the policy implementation should record
	// a `ResolvedRefs` or similar Condition in the Policy's status.
	//
	// +optional
	SectionName *gwapiv1.SectionName `json:"sectionName,omitempty"`
}

func isRouteRule(target policyTargetReferenceWithSectionName) bool {
	// If the target is not a gateway, gatewayclass, or listenerset and the section name is not nil, then it's a route rule.
	return target.Kind != resource.KindGateway && target.Kind != resource.KindGatewayClass && target.Kind != resource.KindListenerSet && target.SectionName != nil
}

func isRoute(target policyTargetReferenceWithSectionName) bool {
	// If the target is not a gateway, gatewayclass, or listenerset and the section name is nil, then it's a route.
	return target.Kind != resource.KindGateway && target.Kind != resource.KindGatewayClass && target.Kind != resource.KindListenerSet && target.SectionName == nil
}

func isGateway(target policyTargetReferenceWithSectionName) bool {
	// If the target is a gateway and the section name is nil, then it's a gateway.
	return target.Kind == resource.KindGateway && target.SectionName == nil
}

func isListener(target policyTargetReferenceWithSectionName) bool {
	// If the target is a gateway and the section name is not nil, then it's a listener.
	return target.Kind == resource.KindGateway && target.SectionName != nil
}

// backendGroupKinds are the group and kind pairs a BackendTrafficPolicy can target as a backend.
var backendGroupKinds = []schema.GroupKind{
	{Group: "", Kind: resource.KindService},
	{Group: GroupMultiClusterService, Kind: resource.KindServiceImport},
	{Group: egv1a1.GroupName, Kind: resource.KindBackend},
}

// isBackendGroupKind reports whether gk is a Service, ServiceImport, or Backend, i.e. a backend, not a
// Gateway/ListenerSet/xRoute or an unrelated resource.
func isBackendGroupKind(gk schema.GroupKind) bool {
	return slices.Contains(backendGroupKinds, gk)
}

// backendGroupForKind maps a backend kind to its real group: a selector's group is pinned to
// gateway.networking.k8s.io, so selectors are matched by kind and given the group the kind lives in.
func backendGroupForKind(kind gwapiv1.Kind) (string, bool) {
	for _, gk := range backendGroupKinds {
		if gk.Kind == string(kind) {
			return gk.Group, true
		}
	}
	return "", false
}

func targetRefGroupKind(target policyTargetReferenceWithSectionName) schema.GroupKind {
	return schema.GroupKind{Group: string(target.Group), Kind: string(target.Kind)}
}

func isListenerSet(target policyTargetReferenceWithSectionName) bool {
	// If the target is a ListenerSet and the section name is nil, then it targets the whole ListenerSet.
	return target.Kind == resource.KindListenerSet && target.SectionName == nil
}

func isListenerSetListener(target policyTargetReferenceWithSectionName) bool {
	// If the target is a ListenerSet and the section name is not nil, then it targets a ListenerSet listener.
	return target.Kind == resource.KindListenerSet && target.SectionName != nil
}

func selectorFromTargetSelector(selector egv1a1.TargetSelector) labels.Selector {
	l, err := metav1.LabelSelectorAsSelector(&metav1.LabelSelector{
		MatchLabels:      selector.MatchLabels,
		MatchExpressions: selector.MatchExpressions,
	})
	if err != nil {
		// TODO - how do we we bubble this up
		return labels.Nothing()
	}
	return l
}

func targetNamespaceLabelSelector(namespaces *egv1a1.TargetSelectorNamespaces) labels.Selector {
	if namespaces == nil || namespaces.Selector == nil {
		return labels.Nothing()
	}

	selector, err := metav1.LabelSelectorAsSelector(namespaces.Selector)
	if err != nil {
		return labels.Nothing()
	}

	return selector
}

func targetSelectorNamespacesMatch(
	namespaces *egv1a1.TargetSelectorNamespaces,
	policyNamespace,
	targetNamespace string,
	targetNamespaceLabels map[string]string,
) bool {
	if namespaces == nil {
		return targetNamespace == policyNamespace
	}

	switch namespaces.From {
	case "", egv1a1.TargetNamespaceFromSame:
		return targetNamespace == policyNamespace
	case egv1a1.TargetNamespaceFromAll:
		return true
	case egv1a1.TargetNamespaceFromSelector:
		if targetNamespaceLabels == nil {
			return false
		}
		return targetNamespaceLabelSelector(namespaces).Matches(labels.Set(targetNamespaceLabels))
	default:
		return false
	}
}

func targetNamespaceMatches(
	selector egv1a1.TargetSelector,
	policyNamespace,
	targetNamespace string,
	namespaceLookup func(string) *corev1.Namespace,
) bool {
	var targetNamespaceLabels map[string]string
	if namespaceLookup != nil {
		if ns := namespaceLookup(targetNamespace); ns != nil {
			targetNamespaceLabels = ns.GetLabels()
		}
	}

	return targetSelectorNamespacesMatch(selector.Namespaces, policyNamespace, targetNamespace, targetNamespaceLabels)
}

// isCrossNamespaceReferencePermitted checks if a cross-namespace reference from a policy in one namespace to a target
// in another namespace is allowed by a ReferenceGrant in the target namespace.
func isCrossNamespaceReferencePermitted(
	from crossNamespaceFrom,
	to crossNamespaceTo,
	referenceGrants []*gwapiv1b1.ReferenceGrant,
) bool {
	if from.namespace == to.namespace {
		return true
	}

	for _, referenceGrant := range referenceGrants {
		if referenceGrant.Namespace != to.namespace {
			continue
		}

		var fromAllowed bool
		for _, refGrantFrom := range referenceGrant.Spec.From {
			if string(refGrantFrom.Namespace) == from.namespace &&
				string(refGrantFrom.Group) == from.group &&
				string(refGrantFrom.Kind) == from.kind {
				fromAllowed = true
				break
			}
		}
		if !fromAllowed {
			continue
		}

		for _, refGrantTo := range referenceGrant.Spec.To {
			if string(refGrantTo.Group) == to.group &&
				string(refGrantTo.Kind) == to.kind &&
				(refGrantTo.Name == nil || *refGrantTo.Name == "" || string(*refGrantTo.Name) == to.name) {
				return true
			}
		}
	}

	return false
}

// resolvePolicyTargetsFromSelectors returns policy target refs allowed by the policy's TargetSelectors.
func resolvePolicyTargetsFromSelectors[T client.Object](
	targetSelectors []egv1a1.TargetSelector,
	potentialTargets []T,
	referenceGrants []*gwapiv1b1.ReferenceGrant,
	policyGroup string,
	policyKind string,
	policyNamespace string,
	namespaceLookup func(string) *corev1.Namespace,
) []targetRefWithTimestamp {
	allowedDedup := sets.New[targetRefWithTimestamp]()
	targetRefs := make([]targetRefWithTimestamp, 0)
	for _, currSelector := range targetSelectors {
		labelSelector := selectorFromTargetSelector(currSelector)
		for _, obj := range potentialTargets {
			gvk := obj.GetObjectKind().GroupVersionKind()
			if gvk.Kind != string(currSelector.Kind) ||
				gvk.Group != string(ptr.Deref(currSelector.Group, gwapiv1.GroupName)) {
				continue
			}

			// Check if the target object's namespace matches the selector's namespace criteria.
			if !targetNamespaceMatches(currSelector, policyNamespace, obj.GetNamespace(), namespaceLookup) {
				continue
			}

			ref := policyTargetReferenceWithSectionName{
				Group:     gwapiv1.Group(gvk.Group),
				Kind:      gwapiv1.Kind(gvk.Kind),
				Name:      gwapiv1.ObjectName(obj.GetName()),
				Namespace: gwapiv1.Namespace(obj.GetNamespace()),
			}

			// Check if the target object's labels match the selector's label criteria.
			if !labelSelector.Matches(labels.Set(obj.GetLabels())) {
				continue
			}

			// Check if cross-namespace reference is allowed if the policy and target are in different namespaces.
			if !isCrossNamespaceReferencePermitted(
				crossNamespaceFrom{
					group:     policyGroup,
					kind:      policyKind,
					namespace: policyNamespace,
				},
				crossNamespaceTo{
					group:     gvk.Group,
					kind:      gvk.Kind,
					namespace: obj.GetNamespace(),
					name:      obj.GetName(),
				},
				referenceGrants,
			) {
				continue
			}

			targetRef := targetRefWithTimestamp{
				CreationTimestamp:                    obj.GetCreationTimestamp(),
				policyTargetReferenceWithSectionName: ref,
			}
			if allowedDedup.Has(targetRef) {
				continue
			}
			allowedDedup.Insert(targetRef)
			targetRefs = append(targetRefs, targetRef)
		}
	}

	return targetRefs
}

// resolvePolicyTargetsFromReferences returns a list of policy target refs specified in the policy's TargetRefs, with the namespace field populated.
func resolvePolicyTargetsFromReferences(
	targetRefs egv1a1.PolicyTargetReferences,
	policyNamespace string,
) []policyTargetReferenceWithSectionName {
	refs := targetRefs.GetTargetRefs()
	ret := make([]policyTargetReferenceWithSectionName, 0, len(refs))
	var emptyTargetRef gwapiv1.LocalPolicyTargetReferenceWithSectionName
	for _, v := range refs {
		if v == emptyTargetRef {
			// This can happen when the targetRef structure is read from extension server policies
			continue
		}
		ret = append(ret, policyTargetReferenceWithSectionName{
			Group:       v.Group,
			Kind:        v.Kind,
			Name:        v.Name,
			Namespace:   gwapiv1.Namespace(policyNamespace),
			SectionName: v.SectionName,
		})
	}

	return ret
}

// composePolicyTargetRefs combines the allowed target refs derived from the selectors and the plain target refs specified in the policy.
func composePolicyTargetRefs(
	selectorTargetRefs []targetRefWithTimestamp,
	plainTargetRefs []policyTargetReferenceWithSectionName,
) []policyTargetReferenceWithSectionName {
	// First add the target refs derived from the selectors, sorted by the creation timestamp of the matched objects.
	slices.SortFunc(selectorTargetRefs, func(i, j targetRefWithTimestamp) int {
		return i.CreationTimestamp.Compare(j.CreationTimestamp.Time)
	})
	ret := make([]policyTargetReferenceWithSectionName, len(selectorTargetRefs))
	for i, v := range selectorTargetRefs {
		ret[i] = v.policyTargetReferenceWithSectionName
	}

	// Plain targetRefs in the policy don't have an associated creation timestamp, but can still refer
	// to targets that were already found via the selectors. Only add them to the returned list if
	// they are not yet there. Always add them at the end.
	fastLookup := sets.New(ret...)
	for _, targetRef := range plainTargetRefs {
		if !fastLookup.Has(targetRef) {
			ret = append(ret, targetRef)
		}
	}

	return ret
}

// resolvePolicyTargets returns a list of policy target refs that are allowed by the policy's TargetSelectors.
// The list includes both target refs derived from the selectors and plain target refs specified in the policy.
func resolvePolicyTargets[T client.Object](
	targetRefs egv1a1.PolicyTargetReferences,
	potentialTargets []T,
	referenceGrants []*gwapiv1b1.ReferenceGrant,
	policyGroup string,
	policyKind string,
	policyNamespace string,
	namespaceLookup func(string) *corev1.Namespace,
) []policyTargetReferenceWithSectionName {
	selectorTargetRefs := resolvePolicyTargetsFromSelectors(
		targetRefs.TargetSelectors,
		potentialTargets,
		referenceGrants,
		policyGroup,
		policyKind,
		policyNamespace,
		namespaceLookup)
	plainTargetRefs := resolvePolicyTargetsFromReferences(targetRefs, policyNamespace)
	return composePolicyTargetRefs(selectorTargetRefs, plainTargetRefs)
}

// resolvePolicyTargetsForGatewayAndListenerSet is like resolvePolicyTargets but runs selector
// resolution against both Gateways and ListenerSets, merging the results before combining with
// plain targetRefs. Use this for policy types that support both kinds as targets.
func resolvePolicyTargetsForGatewayAndListenerSet(
	targetRefs egv1a1.PolicyTargetReferences,
	gateways []*GatewayContext,
	listenerSets []*gwapiv1.ListenerSet,
	referenceGrants []*gwapiv1b1.ReferenceGrant,
	policyGroup string,
	policyKind string,
	policyNamespace string,
	namespaceLookup func(string) *corev1.Namespace,
) []policyTargetReferenceWithSectionName {
	selectorTargetRefsGateways := resolvePolicyTargetsFromSelectors(
		targetRefs.TargetSelectors,
		gateways,
		referenceGrants,
		policyGroup,
		policyKind,
		policyNamespace,
		namespaceLookup,
	)
	selectorTargetRefsLS := resolvePolicyTargetsFromSelectors(
		targetRefs.TargetSelectors,
		listenerSets,
		referenceGrants,
		policyGroup,
		policyKind,
		policyNamespace,
		namespaceLookup,
	)
	plainTargetRefs := resolvePolicyTargetsFromReferences(targetRefs, policyNamespace)
	selectorTargetRefsGateways = append(selectorTargetRefsGateways, selectorTargetRefsLS...)
	return composePolicyTargetRefs(selectorTargetRefsGateways, plainTargetRefs)
}

// policyOwnerOr returns owner if non-nil, otherwise fallback.
// Used to resolve per-field owners from PolicyOwners: the owner is the policy
// that contributed the field (route overrides parent), falling back to the active policy
// when no merge occurred or the field was not set by either side.
func policyOwnerOr[T any](owner, fallback *T) *T {
	if owner != nil {
		return owner
	}
	return fallback
}

// ownerOf returns route if routeOwns(route) is true, otherwise parent.
// Use this when ownership of a merged field is determined by a single predicate.
func ownerOf[T any](
	route, parent *T,
	routeOwns func(*T) bool,
) *T {
	if routeOwns(route) {
		return route
	}
	return parent
}

// Sets *target to value if and only if *target is nil
func setIfNil[T any](target **T, value *T) {
	if *target == nil {
		*target = value
	}
}

// getServicePortProtocol returns the service port protocol. If the protocol is not specified, it defaults to TCP.
func getServicePortProtocol(protocol corev1.Protocol) corev1.Protocol {
	if protocol == "" {
		return corev1.ProtocolTCP
	}
	return protocol
}

// getServiceIPFamily returns the IP family configuration from a Kubernetes Service
// following the dual-stack service configuration scenarios:
// https://kubernetes.io/docs/concepts/services-networking/dual-stack/#dual-stack-service-configuration-scenarios
//
// The IP family is determined in the following order:
// 1. Service.Spec.IPFamilyPolicy == RequireDualStack -> DualStack
// 2. Service.Spec.IPFamilies length > 1 -> DualStack
// 3. Service.Spec.IPFamilies[0] -> IPv4 or IPv6
// 4. nil if not specified
func getServiceIPFamily(service *corev1.Service) *egv1a1.IPFamily {
	if service == nil {
		return nil
	}

	// If ipFamilyPolicy is RequireDualStack, return DualStack
	if service.Spec.IPFamilyPolicy != nil &&
		*service.Spec.IPFamilyPolicy == corev1.IPFamilyPolicyRequireDualStack {
		return new(egv1a1.DualStack)
	}

	// Check ipFamilies array
	if len(service.Spec.IPFamilies) > 0 {
		if len(service.Spec.IPFamilies) > 1 {
			return new(egv1a1.DualStack)
		}
		switch service.Spec.IPFamilies[0] {
		case corev1.IPv4Protocol:
			return new(egv1a1.IPv4)
		case corev1.IPv6Protocol:
			return new(egv1a1.IPv6)
		}
	}

	return nil
}

// getEnvoyIPFamily returns the IPFamily configuration from EnvoyProxy
func getEnvoyIPFamily(envoyProxy *egv1a1.EnvoyProxy) *egv1a1.IPFamily {
	if envoyProxy == nil || envoyProxy.Spec.IPFamily == nil {
		return nil
	}

	switch *envoyProxy.Spec.IPFamily {
	case egv1a1.IPv4:
		return new(egv1a1.IPv4)
	case egv1a1.IPv6:
		return new(egv1a1.IPv6)
	case egv1a1.DualStack, egv1a1.PreferDualStack:
		// Both build the same proxy listeners. Only the proxy Service differs.
		return new(egv1a1.DualStack)
	default:
		return nil
	}
}

// getPreserveRouteOrder returns true if route order should be preserved according to EnvoyProxy spec
func getPreserveRouteOrder(envoyProxy *egv1a1.EnvoyProxy) bool {
	if envoyProxy != nil && envoyProxy.Spec.PreserveRouteOrder != nil && *envoyProxy.Spec.PreserveRouteOrder {
		return true
	}
	return false
}

// getRequestIDExtensionAction returns the RequestIDExtensionAction configuration from EnvoyProxy
func getRequestIDExtensionAction(envoyProxy *egv1a1.EnvoyProxy) *ir.RequestIDExtensionAction {
	if envoyProxy == nil || envoyProxy.Spec.Telemetry == nil || envoyProxy.Spec.Telemetry.RequestID == nil {
		return nil
	}
	return (*ir.RequestIDExtensionAction)(envoyProxy.Spec.Telemetry.RequestID.Tracing)
}

// getFirstMatchFromData returns the value for the first key match in the data map
// or the first value if the key is not found only if data map has exactly one entry
func getFirstMatchOrFirstFromData[T any](data map[string]T, keys ...string) (T, bool) {
	for _, k := range keys {
		if v, ok := data[k]; ok {
			return v, true
		}
	}
	if len(data) == 1 {
		for _, value := range data {
			return value, true
		}
	}
	return *new(T), false
}

func irStringMatch(name string, match egv1a1.StringMatch) *ir.StringMatch {
	matchType := egv1a1.StringMatchExact
	if match.Type != nil {
		matchType = *match.Type
	}
	switch matchType {
	case egv1a1.StringMatchExact:
		return &ir.StringMatch{Name: name, Exact: &match.Value}
	case egv1a1.StringMatchPrefix:
		return &ir.StringMatch{Name: name, Prefix: &match.Value}
	case egv1a1.StringMatchSuffix:
		return &ir.StringMatch{Name: name, Suffix: &match.Value}
	case egv1a1.StringMatchRegularExpression:
		return &ir.StringMatch{Name: name, SafeRegex: &match.Value}
	default:
		return &ir.StringMatch{Name: name, Exact: &match.Value}
	}
}

func getOverriddenTargetsMessageForRoute(
	targetContext *policyRouteTargetContext,
	sectionName *gwapiv1.SectionName,
) string {
	var routes []string
	if sectionName == nil {
		if targetContext != nil {
			routes = targetContext.attachedToRouteRules.UnsortedList()
		}
	}
	if len(routes) > 0 {
		sort.Strings(routes)
		return fmt.Sprintf("these route rules: %v", routes)
	}
	return ""
}

// deprecatedField describes a deprecated field replaced by replacement, with no planned removal.
func deprecatedField(replacement string) status.DeprecatedField {
	return status.DeprecatedField{Replacement: replacement}
}

// deprecatedFieldScheduledForRemoval describes a deprecated field replaced by replacement that is
// scheduled for removal in status.DeprecatedFieldsRemovalRelease.
func deprecatedFieldScheduledForRemoval(replacement string) status.DeprecatedField {
	return status.DeprecatedField{Replacement: replacement, RemovedIn: status.DeprecatedFieldsRemovalRelease}
}

// isExtensionSecretRef reports whether a listener certificate ref points at a kind
// registered in ExtensionManager.SecretResources. Gateway API certificate refs carry
// no version, so only group and kind are compared.
func (t *Translator) isExtensionSecretRef(group, kind string) bool {
	for _, gk := range t.ExtensionSecretGroupKinds {
		if gk.Group == group && gk.Kind == kind {
			return true
		}
	}
	return false
}
