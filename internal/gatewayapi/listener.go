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
	"net/netip"
	"reflect"
	"strconv"
	"strings"

	"github.com/google/cel-go/cel"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils"
	"github.com/envoyproxy/gateway/internal/utils/naming"
	netutils "github.com/envoyproxy/gateway/internal/utils/net"
	"github.com/envoyproxy/gateway/internal/validation"
	"github.com/envoyproxy/gateway/internal/xds/bootstrap"
)

var _ ListenersTranslator = (*Translator)(nil)

const sdsCertificateOpaqueConditionMessage = "HTTP/2 is disabled by default because one or more HTTPS listeners on this port use an SDS-backed certificate whose DNS names cannot be inspected. Configure ALPN explicitly with ClientTrafficPolicy to override this default."

type ListenersTranslator interface {
	ProcessListeners(gateways []*GatewayContext, xdsIR resource.XdsIRMap, infraIR resource.InfraIRMap, resources *resource.Resources)
}

func (t *Translator) ProcessGatewayTLS(gateways []*GatewayContext, resources *resource.Resources) {
	for _, gtw := range gateways {
		if gtw.Spec.TLS == nil {
			continue
		}

		frontendResolvedRefsSuccess := true
		backendResolvedRefsSuccess := true
		if gtw.Spec.TLS.Frontend != nil {
			var gtwDefaultTLSCACertificate *ListenerFrontendTLSValidation
			gtwDefaultFrontendTLSValidation := gtw.Spec.TLS.Frontend.Default
			allowInsecureFallback := false
			if gtwDefaultFrontendTLSValidation.Validation != nil {
				caCert, sds, err := t.getCaCertsFromCARefs(resources, gtwDefaultFrontendTLSValidation.Validation.CACertificateRefs, resource.ResourceMetadata{
					Group:     gwapiv1.GroupVersion.Group,
					Kind:      resource.KindGateway,
					Name:      gtw.Name,
					Namespace: gtw.Namespace,
				})
				if err != nil {
					t.Logger.Error(err, "Failed to get default frontend CA certs for gateway", "gateway", fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name))
					status.UpdateGatewayStatusResolvedRefsCondition(gtw.Gateway, metav1.ConditionFalse, gwapiv1.GatewayReasonInvalidParameters,
						fmt.Sprintf("Failed to get default frontend CA certs for gateway: %v", err))
					frontendResolvedRefsSuccess = false
					gtwDefaultTLSCACertificate = &ListenerFrontendTLSValidation{
						ValidateError: err,
					}
				} else {
					gtwDefaultTLSCACertificate = &ListenerFrontendTLSValidation{
						TLSCACertificate: &ir.TLSCACertificate{
							Name:        irGatewayTLSCACertName(gtw.Gateway, "default"),
							Certificate: caCert,
							SDS:         sds,
						},
						Mode: frontendValidationMode(gtwDefaultFrontendTLSValidation.Validation.Mode),
					}
					if gtwDefaultFrontendTLSValidation.Validation.Mode == gwapiv1.AllowInsecureFallback {
						allowInsecureFallback = true
					}
				}
			}

			gtwPerPortCaCertificate := make(map[gwapiv1.PortNumber]*ListenerFrontendTLSValidation)
			for _, portValidation := range gtw.Spec.TLS.Frontend.PerPort {
				if portValidation.TLS.Validation == nil {
					// An explicit per-port tls override with no validation disables
					// frontend default validation on that port.
					gtwPerPortCaCertificate[portValidation.Port] = nil
					continue
				}
				caCert, sds, err := t.getCaCertsFromCARefs(resources, portValidation.TLS.Validation.CACertificateRefs, resource.ResourceMetadata{
					Group:     gwapiv1.GroupVersion.Group,
					Kind:      resource.KindGateway,
					Name:      gtw.Name,
					Namespace: gtw.Namespace,
				})
				if err != nil {
					t.Logger.Error(err, "Failed to get frontend CA certs for gateway", "gateway", fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name), "port", portValidation.Port)
					status.UpdateGatewayStatusResolvedRefsCondition(gtw.Gateway, metav1.ConditionFalse, gwapiv1.GatewayReasonInvalidParameters, fmt.Sprintf("Failed to get frontend CA certs for gateway: %v", err))
					frontendResolvedRefsSuccess = false
					// should we fallback to the default validation if per-port validation is invalid? The spec doesn't explicitly say, but it seems safer to not fallback to default validation if per-port validation is specified but invalid, as it could lead to unexpected successful TLS handshakes. Instead, we will treat it as a separate validation error.
					gtwPerPortCaCertificate[portValidation.Port] = &ListenerFrontendTLSValidation{
						ValidateError: err,
					}
				} else {
					gtwPerPortCaCertificate[portValidation.Port] = &ListenerFrontendTLSValidation{
						TLSCACertificate: &ir.TLSCACertificate{
							Name:        irGatewayTLSCACertName(gtw.Gateway, strconv.Itoa(int(portValidation.Port))),
							Certificate: caCert,
							SDS:         sds,
						},
						Mode: frontendValidationMode(portValidation.TLS.Validation.Mode),
					}
					if portValidation.TLS.Validation.Mode == gwapiv1.AllowInsecureFallback {
						allowInsecureFallback = true
					}
				}
			}

			if allowInsecureFallback {
				status.UpdateGatewayStatusCondition(gtw.Gateway, gwapiv1.GatewayConditionInsecureFrontendValidationMode, metav1.ConditionTrue, gwapiv1.GatewayReasonConfigurationChanged,
					"Gateway is using AllowInsecureFallback frontend validation mode.")
			}

			for _, listener := range gtw.listeners {
				// Frontend TLS validation only applies to HTTPS listeners, per the API contract.
				// Skip HTTP, TCP, TLS, and UDP listeners.
				if listener.Protocol != gwapiv1.HTTPSProtocolType {
					continue
				}

				if perPortConfig, exits := gtwPerPortCaCertificate[listener.Port]; exits {
					listener.tls.frontendTLSValidation = perPortConfig
				} else {
					// Listeners without a specific per-port validation configuration
					// will use the default validation configuration, if specified.
					listener.tls.frontendTLSValidation = gtwDefaultTLSCACertificate
				}
			}
		}

		if gtw.Spec.TLS.Backend != nil {
			if validateErr := validClientCertificateRef(gtw.Spec.TLS.Backend.ClientCertificateRef); validateErr != nil {
				t.Logger.Error(validateErr, "Invalid backend client certificate reference for gateway", "gateway", fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name))
				status.UpdateGatewayStatusResolvedRefsCondition(gtw.Gateway,
					metav1.ConditionFalse, gwapiv1.GatewayReasonInvalidClientCertificateRef,
					fmt.Sprintf("Invalid backend client certificate reference for gateway: %v", validateErr),
				)
				backendResolvedRefsSuccess = false
			} else if gtw.Spec.TLS.Backend.ClientCertificateRef != nil {
				ns := NamespaceDerefOr(gtw.Spec.TLS.Backend.ClientCertificateRef.Namespace, gtw.Namespace)
				if ns != gtw.Namespace {
					// check reference grant
					if !isCrossNamespaceReferencePermitted(
						crossNamespaceFrom{
							group:     gwapiv1.GroupName,
							kind:      string(resource.KindGateway),
							namespace: gtw.Namespace,
						},
						crossNamespaceTo{
							group:     GroupDerefOr(gtw.Spec.TLS.Backend.ClientCertificateRef.Group, ""),
							kind:      KindDerefOr(gtw.Spec.TLS.Backend.ClientCertificateRef.Kind, resource.KindSecret),
							namespace: ns,
							name:      string(gtw.Spec.TLS.Backend.ClientCertificateRef.Name),
						},
						resources.ReferenceGrants,
					) {
						err := fmt.Errorf("invalid cross-namespace reference to backend client certificate")
						t.Logger.Error(err, "Invalid backend client certificate reference for gateway", "gateway", fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name))
						status.UpdateGatewayStatusResolvedRefsCondition(gtw.Gateway,
							metav1.ConditionFalse, gwapiv1.GatewayReasonRefNotPermitted,
							err.Error(),
						)
						backendResolvedRefsSuccess = false
					}
				}
				if backendResolvedRefsSuccess {
					secret := t.GetSecret(ns, string(gtw.Spec.TLS.Backend.ClientCertificateRef.Name))
					switch {
					case secret == nil:
						err := fmt.Errorf("failed to get backend client certs for gateway")
						t.Logger.Error(err, "Failed to get backend client certs for gateway", "gateway", fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name))
						status.UpdateGatewayStatusResolvedRefsCondition(gtw.Gateway, metav1.ConditionFalse, gwapiv1.GatewayReasonInvalidClientCertificateRef, err.Error())
						backendResolvedRefsSuccess = false
					case !isValidClientCertificateRef(secret):
						err := fmt.Errorf("invalid backend client cert secret for gateway: secret %s/%s must contain 'tls.crt' and 'tls.key' fields", ns, string(gtw.Spec.TLS.Backend.ClientCertificateRef.Name))
						t.Logger.Error(err, "Invalid backend client cert secret for gateway", "gateway", fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name))
						status.UpdateGatewayStatusResolvedRefsCondition(gtw.Gateway, metav1.ConditionFalse, gwapiv1.GatewayReasonInvalidClientCertificateRef, err.Error())
						backendResolvedRefsSuccess = false
					default:
						gtw.backendTLS = &egv1a1.BackendTLSConfig{
							ClientCertificateRef: gtw.Spec.TLS.Backend.ClientCertificateRef,
						}
					}
				}

			}
		}

		if frontendResolvedRefsSuccess && backendResolvedRefsSuccess {
			status.UpdateGatewayStatusResolvedRefsCondition(gtw.Gateway, metav1.ConditionTrue, gwapiv1.GatewayReasonResolvedRefs, "Successfully resolved all TLS references for the gateway")
		}
	}
}

func validClientCertificateRef(ref *gwapiv1.SecretObjectReference) error {
	if ref == nil {
		return nil
	}
	switch ptr.Deref(ref.Kind, gwapiv1.Kind("Secret")) {
	case resource.KindSecret:
		if ptr.Deref(ref.Group, "") != "" {
			return fmt.Errorf("invalid client certificate reference group: %s", ptr.Deref(ref.Group, ""))
		}
	default:
		return fmt.Errorf("invalid client certificate reference kind: %s", ptr.Deref(ref.Kind, gwapiv1.Kind("Secret")))
	}

	return nil
}

// allowedRouteKindsForProtocol returns the route kinds supported by the given listener protocol.
func allowedRouteKindsForProtocol(protocol gwapiv1.ProtocolType, tlsMode *gwapiv1.TLSModeType) []gwapiv1.Kind {
	switch protocol {
	case gwapiv1.HTTPProtocolType, gwapiv1.HTTPSProtocolType:
		return []gwapiv1.Kind{resource.KindHTTPRoute, resource.KindGRPCRoute}
	case gwapiv1.TLSProtocolType:
		if tlsMode != nil && *tlsMode == gwapiv1.TLSModePassthrough {
			return []gwapiv1.Kind{resource.KindTLSRoute}
		}
		// Terminate mode or unspecified defaults to accept both TCP and TLS routes
		return []gwapiv1.Kind{resource.KindTCPRoute, resource.KindTLSRoute}
	case gwapiv1.TCPProtocolType:
		return []gwapiv1.Kind{resource.KindTCPRoute}
	case gwapiv1.UDPProtocolType:
		return []gwapiv1.Kind{resource.KindUDPRoute}
	default:
		return nil
	}
}

func (t *Translator) validateListenerSpec(listener *ListenerContext, resources *resource.Resources) bool {
	// Validate listener spec directly without relying on conditions.
	// Start with valid assumption and invalidate on failures.
	// Phase 1: Validate fundamental rules
	specValid := t.validateAllowedNamespaces(listener)

	// Phase 2: Validate allowed routes based on protocol
	if isSupportedListenerProtocol(listener.Protocol) {
		var tlsMode *gwapiv1.TLSModeType
		if listener.TLS != nil {
			tlsMode = listener.TLS.Mode
		}
		allowedKinds := allowedRouteKindsForProtocol(listener.Protocol, tlsMode)
		if !t.validateAllowedRoutes(listener, allowedKinds...) {
			specValid = false
		}
	} else {
		// Unsupported protocol
		specValid = false
		listener.SetSupportedKinds()
		listener.SetCondition(
			gwapiv1.ListenerConditionAccepted,
			metav1.ConditionFalse,
			gwapiv1.ListenerReasonUnsupportedProtocol,
			fmt.Sprintf("Protocol %s is unsupported, must be %s, %s, %s or %s.", listener.Protocol,
				gwapiv1.HTTPProtocolType, gwapiv1.HTTPSProtocolType, gwapiv1.TCPProtocolType, gwapiv1.UDPProtocolType),
		)
	}

	// Phase 3: Validate TLS configuration details
	if !t.validateTLSConfiguration(listener, resources) {
		specValid = false
	}

	// Phase 4: Validate Hostname configuration
	if !t.validateHostName(listener) {
		specValid = false
	}

	// Phase 5: Reject pre-routing listener filters (GEP-5224, Gateway API v1.7).
	// Serving traffic while silently ignoring the requested filters (e.g. ExternalAuth)
	// would skip the requested authorization, so the listener is rejected instead.
	// An empty filter container is a valid no-op and is accepted.
	if listener.Filters != nil && len(listener.Filters.Requests) > 0 {
		specValid = false
		listener.SetCondition(
			gwapiv1.ListenerConditionAccepted,
			metav1.ConditionFalse,
			gwapiv1.ListenerReasonUnsupportedValue,
			"Pre-routing listener filters are not supported.",
		)
	}

	return specValid
}

func (t *Translator) ProcessListeners(gateways []*GatewayContext, xdsIR resource.XdsIRMap, infraIR resource.InfraIRMap, resources *resource.Resources) {
	// Infra IR proxy ports must be unique.
	foundPorts := make(map[string][]*protocolPort)

	// Phase 1: Validate each listener's spec independently.
	// This must happen before conflict resolution so that invalid listeners
	// don't block valid ones during conflict detection.
	for _, gateway := range gateways {
		for _, listener := range gateway.listeners {
			listener.specValid = t.validateListenerSpec(listener, resources)
		}
	}

	// Phase 2: Run conflict detection.
	// Only listeners that haven't been marked as invalid will participate in conflict resolution.
	t.validateConflictedProtocolsListeners(gateways)
	t.validateConflictedHostnameListeners(gateways)
	t.validateConflictedLayer4Listeners(gateways, gwapiv1.TCPProtocolType)
	t.validateConflictedLayer4Listeners(gateways, gwapiv1.UDPProtocolType)
	if t.MergeGateways {
		t.validateConflictedMergedListeners(gateways)
	}

	// Phase 3: Build IR for valid listeners.
	for _, gateway := range gateways {
		irKey := t.getIRKey(gateway.Gateway)

		if gateway.envoyProxy != nil {
			infraIR[irKey].Proxy.Config = gateway.envoyProxy
		}
		t.processProxyReadyListener(xdsIR[irKey], gateway.envoyProxy)
		xdsIR[irKey].DrainStrategy = getDrainStrategy(gateway.envoyProxy)
		t.processProxyObservability(gateway, xdsIR[irKey], infraIR[irKey].Proxy, resources)

		for _, listener := range gateway.listeners {
			// Finalize listener conditions and check readiness.
			t.validateListenerConditions(listener)
			if !listener.IsReady() {
				// Skip invalid listeners from IR building
				continue
			}

			// Skip listeners with invalid frontend TLS validation as they are not functional.
			if listener.frontendTLSValidationInvalid() {
				continue
			}

			address := netutils.IPv4ListenerAddress
			ipFamily := getEnvoyIPFamily(gateway.envoyProxy)
			if ipFamily != nil && (*ipFamily == egv1a1.IPv6 || *ipFamily == egv1a1.DualStack) {
				address = netutils.IPv6ListenerAddress
			}

			// Add the listener to the Xds IR
			servicePort := &protocolPort{protocol: listener.Protocol, port: listener.Port}
			containerPort := t.servicePortToContainerPort(listener.Port, gateway.envoyProxy)
			switch listener.Protocol {
			case gwapiv1.HTTPProtocolType, gwapiv1.HTTPSProtocolType:
				tlsConfig := t.irTLSConfigs(&listener.tls, xdsIR[irKey], gateway)
				irListener := &ir.HTTPListener{
					CoreListenerDetails: ir.CoreListenerDetails{
						Name:         irListenerName(listener),
						Address:      address,
						Port:         uint32(containerPort),
						ExternalPort: uint32(listener.Port),
						Metadata:     buildListenerMetadata(listener, gateway),
						IPFamily:     ipFamily,
					},
					TLS: tlsConfig,
					Path: ir.PathSettings{
						MergeSlashes:         true,
						EscapedSlashesAction: ir.UnescapeAndRedirect,
					},
				}
				if listener.Hostname != nil {
					irListener.Hostnames = append(irListener.Hostnames, string(*listener.Hostname))
				} else {
					// Hostname specifies the virtual hostname to match for protocol types that define this concept.
					// When unspecified, all hostnames are matched. This field is ignored for protocols that don't require hostname based matching.
					// see more https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#gateway.networking.k8s.io/gwapiv1.Listener.
					irListener.Hostnames = append(irListener.Hostnames, "*")
				}
				irListener.PreserveRouteOrder = getPreserveRouteOrder(gateway.envoyProxy)
				irListener.RequestID = getRequestIDExtensionAction(gateway.envoyProxy)
				t.processProxyGRPCSettings(irListener, gateway.envoyProxy)
				xdsIR[irKey].HTTP = append(xdsIR[irKey].HTTP, irListener)
				// Store the HTTPListener IR in the listener context for use in the overlapping TLS config check.
				listener.httpIR = irListener
			case gwapiv1.TCPProtocolType, gwapiv1.TLSProtocolType:
				tlsConfig := t.irTLSConfigsForTCPListener(&listener.tls, xdsIR[irKey], gateway)
				irListener := &ir.TCPListener{
					CoreListenerDetails: ir.CoreListenerDetails{
						Name:         irListenerName(listener),
						Address:      address,
						Port:         uint32(containerPort),
						ExternalPort: uint32(listener.Port),
						Metadata:     buildListenerMetadata(listener, gateway),
						IPFamily:     ipFamily,
					},

					// Gateway is processed firstly, then ClientTrafficPolicy, then xRoute.
					// TLS field should be added to TCPListener as ClientTrafficPolicy will affect
					// Listener TLS. Then TCPRoute whose TLS should be configured as Terminate just
					// refers to the Listener TLS.
					TLS: tlsConfig,
				}
				// TLS listeners support hostname-based (SNI) matching; TCP does not.
				if listener.Protocol == gwapiv1.TLSProtocolType && listener.Hostname != nil {
					irListener.Hostnames = append(irListener.Hostnames, string(*listener.Hostname))
				}
				xdsIR[irKey].TCP = append(xdsIR[irKey].TCP, irListener)
			case gwapiv1.UDPProtocolType:
				irListener := &ir.UDPListener{
					CoreListenerDetails: ir.CoreListenerDetails{
						Name:         irListenerName(listener),
						Address:      address,
						Port:         uint32(containerPort),
						ExternalPort: uint32(listener.Port),
						Metadata:     buildListenerMetadata(listener, gateway),
						IPFamily:     ipFamily,
					},
				}
				xdsIR[irKey].UDP = append(xdsIR[irKey].UDP, irListener)
			}

			// Add the listener to the Infra IR. Infra IR ports must have a unique port number per layer-4 protocol
			// (TCP or UDP).
			if !containsPort(foundPorts[irKey], servicePort) {
				t.processInfraIRListener(listener, infraIR, irKey, servicePort, containerPort)
				foundPorts[irKey] = append(foundPorts[irKey], servicePort)
			}
		}
	}

	t.checkOverlappingTLSConfig(gateways)

	// write the EnvoyProxy warnings once, after every Gateway added its telemetry fields.
	t.flushEnvoyProxyWarnings()
}

// checkOverlappingTLSConfig checks for overlapping hostnames and certificates between listeners and sets
// the `OverlappingTLSConfig` condition if there are overlapping hostnames or certificates.
func (t *Translator) checkOverlappingTLSConfig(gateways []*GatewayContext) {
	// If merging gateways, check overlapping hostnames and certificates between listeners in all merged gateways.
	if t.MergeGateways {
		httpsListeners := []*ListenerContext{}
		for _, gateway := range gateways {
			for _, listener := range gateway.listeners {
				if listener.Protocol == gwapiv1.HTTPSProtocolType {
					httpsListeners = append(httpsListeners, listener)
				}
			}
		}
		// Note: order of processing matters here.
		// According to the Gateway API spec, If both hostname and certificate overlap,
		// the controller SHOULD set the "OverlappingCertificates" Reason.
		checkOverlappingHostnames(httpsListeners)
		checkOverlappingCertificates(httpsListeners)
	} else {
		// Check overlapping hostnames and certificates between listeners in each gateway.
		for _, gateway := range gateways {
			httpsListeners := []*ListenerContext{}
			for _, listener := range gateway.listeners {
				if listener.Protocol == gwapiv1.HTTPSProtocolType {
					httpsListeners = append(httpsListeners, listener)
				}
			}
			// Note: order of processing matters here.
			// According to the Gateway API spec, If both hostname and certificate overlap,
			// the controller SHOULD set the "OverlappingCertificates" Reason.
			checkOverlappingHostnames(httpsListeners)
			checkOverlappingCertificates(httpsListeners)
		}
	}
}

// checkOverlappingHostnames checks for overlapping hostnames between HTTPS listeners and sets
// the `OverlappingTLSConfig` condition if there are overlapping hostnames.
func checkOverlappingHostnames(httpsListeners []*ListenerContext) {
	type overlappingListener struct {
		gateway1  *GatewayContext
		gateway2  *GatewayContext
		listener1 string
		listener2 string
		hostname1 string
		hostname2 string
	}
	overlappingListeners := make([]*overlappingListener, len(httpsListeners))
	for i := range httpsListeners {
		if overlappingListeners[i] != nil {
			continue
		}
		// Skip listeners that are already marked as invalid from per-listener validation
		if hasInvalidCondition(httpsListeners[i]) {
			continue
		}
		for j := i + 1; j < len(httpsListeners); j++ {
			if overlappingListeners[j] != nil {
				continue
			}
			// Skip listeners that are already marked as invalid from per-listener validation
			if hasInvalidCondition(httpsListeners[j]) {
				continue
			}
			if httpsListeners[i].Port != httpsListeners[j].Port {
				continue
			}
			if areOverlappingHostnames(httpsListeners[i].Hostname, httpsListeners[j].Hostname) {
				// Overlapping listeners can be more than two, we only report the first two for simplicity.
				overlappingListeners[i] = &overlappingListener{
					gateway1:  httpsListeners[i].gateway,
					gateway2:  httpsListeners[j].gateway,
					listener1: string(httpsListeners[i].Name),
					listener2: string(httpsListeners[j].Name),
					hostname1: string(ptr.Deref(httpsListeners[i].Hostname, "")),
					hostname2: string(ptr.Deref(httpsListeners[j].Hostname, "")),
				}
				overlappingListeners[j] = &overlappingListener{
					gateway1:  httpsListeners[j].gateway,
					gateway2:  httpsListeners[i].gateway,
					listener1: string(httpsListeners[j].Name),
					listener2: string(httpsListeners[i].Name),
					hostname1: string(ptr.Deref(httpsListeners[j].Hostname, "")),
					hostname2: string(ptr.Deref(httpsListeners[i].Hostname, "")),
				}
			}
		}
	}

	for i, listener := range httpsListeners {
		if overlappingListeners[i] != nil {
			var message string
			gateway1 := overlappingListeners[i].gateway1
			gateway2 := overlappingListeners[i].gateway2
			if gateway1.Name == gateway2.Name &&
				gateway1.Namespace == gateway2.Namespace {
				message = fmt.Sprintf(
					"The hostname %s overlaps with the hostname %s in listener %s.",
					overlappingListeners[i].hostname1,
					overlappingListeners[i].hostname2,
					overlappingListeners[i].listener2,
				)
			} else {
				message = fmt.Sprintf(
					"The hostname %s overlaps with the hostname %s in listener %s of gateway %s.",
					overlappingListeners[i].hostname1,
					overlappingListeners[i].hostname2,
					overlappingListeners[i].listener2,
					gateway2.GetName(),
				)
			}

			listener.SetCondition(
				gwapiv1.ListenerConditionOverlappingTLSConfig,
				metav1.ConditionTrue,
				gwapiv1.ListenerReasonOverlappingHostnames,
				message,
			)
		}
	}
}

// checkOverlappingCertificates checks for overlapping certificates SANs between HTTPSlisteners and sets
// the `OverlappingTLSConfig` condition if there are overlapping certificates.
func checkOverlappingCertificates(httpsListeners []*ListenerContext) {
	// Envoy Gateway cannot inspect certificates served over SDS. When multiple
	// valid listeners share a port, disable HTTP/2 on SDS-backed listeners and on
	// peers whose known certificate SANs may overlap the SDS listener hostname. A
	// nil SDS listener hostname matches every peer because it accepts all hostnames.
	validListenerCountByPort := make(map[gwapiv1.PortNumber]int)
	sdsListenersByPort := make(map[gwapiv1.PortNumber][]*ListenerContext)
	for _, listener := range httpsListeners {
		if hasInvalidCondition(listener) {
			continue
		}
		validListenerCountByPort[listener.Port]++

		for _, secret := range listener.tls.secrets {
			if secret.extensionSecret != nil || secret.kubernetesSecret.Type == egv1a1.SDSSecretType {
				sdsListenersByPort[listener.Port] = append(sdsListenersByPort[listener.Port], listener)
				break
			}
		}
	}

	for _, listener := range httpsListeners {
		if hasInvalidCondition(listener) || validListenerCountByPort[listener.Port] < 2 {
			continue
		}

		disableHTTP2 := false
		for _, sdsListener := range sdsListenersByPort[listener.Port] {
			if listener == sdsListener || sdsListener.Hostname == nil {
				disableHTTP2 = true
				break
			}
			for _, dnsName := range listener.tls.certDNSNames {
				if areOverlappingHostnames(sdsListener.Hostname, new(gwapiv1.Hostname(dnsName))) {
					disableHTTP2 = true
					break
				}
			}
			if disableHTTP2 {
				break
			}
		}
		if !disableHTTP2 {
			continue
		}
		if listener.httpIR != nil {
			listener.httpIR.TLSOverlaps = true
		}
		listener.SetCondition(
			gwapiv1.ListenerConditionOverlappingTLSConfig,
			metav1.ConditionTrue,
			status.ListenerReasonSDSCertificateOpaque,
			sdsCertificateOpaqueConditionMessage,
		)
	}

	type overlappingListener struct {
		gateway1  *GatewayContext
		gateway2  *GatewayContext
		listener1 string
		listener2 string
		san1      string
		san2      string
	}

	overlappingListeners := make([]*overlappingListener, len(httpsListeners))
	for i := range httpsListeners {
		if overlappingListeners[i] != nil {
			continue
		}
		// Skip listeners that are already marked as invalid from per-listener validation
		if hasInvalidCondition(httpsListeners[i]) {
			continue
		}
		for j := i + 1; j < len(httpsListeners); j++ {
			if overlappingListeners[j] != nil {
				continue
			}
			// Skip listeners that are already marked as invalid from per-listener validation
			if hasInvalidCondition(httpsListeners[j]) {
				continue
			}
			if httpsListeners[i].Port != httpsListeners[j].Port {
				continue
			}

			overlappingCertificate := isOverlappingCertificate(httpsListeners[i].tls.certDNSNames, httpsListeners[j].tls.certDNSNames)
			if overlappingCertificate != nil {
				// Overlapping listeners can be more than two, we only report the first two for simplicity.
				overlappingListeners[i] = &overlappingListener{
					gateway1:  httpsListeners[i].gateway,
					gateway2:  httpsListeners[j].gateway,
					listener1: string(httpsListeners[i].Name),
					listener2: string(httpsListeners[j].Name),
					san1:      overlappingCertificate.san1,
					san2:      overlappingCertificate.san2,
				}
				overlappingListeners[j] = &overlappingListener{
					gateway1:  httpsListeners[j].gateway,
					gateway2:  httpsListeners[i].gateway,
					listener1: string(httpsListeners[j].Name),
					listener2: string(httpsListeners[i].Name),
					san1:      overlappingCertificate.san2,
					san2:      overlappingCertificate.san1,
				}
			}
		}
	}

	for i, listener := range httpsListeners {
		if overlappingListeners[i] != nil {
			var message string
			gateway1 := overlappingListeners[i].gateway1
			gateway2 := overlappingListeners[i].gateway2
			if gateway1.Name == gateway2.Name &&
				gateway1.Namespace == gateway2.Namespace {
				message = fmt.Sprintf(
					"The certificate SAN %s overlaps with the certificate SAN %s in listener %s. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
					overlappingListeners[i].san1,
					overlappingListeners[i].san2,
					overlappingListeners[i].listener2,
				)
			} else {
				message = fmt.Sprintf(
					"The certificate SAN %s overlaps with the certificate SAN %s in listener %s of gateway %s. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
					overlappingListeners[i].san1,
					overlappingListeners[i].san2,
					overlappingListeners[i].listener2,
					gateway2.GetName(),
				)
			}

			listener.SetCondition(
				gwapiv1.ListenerConditionOverlappingTLSConfig,
				metav1.ConditionTrue,
				gwapiv1.ListenerReasonOverlappingCertificates,
				message)
			if listener.httpIR != nil {
				listener.httpIR.TLSOverlaps = true
			}
		}
	}
}

type overlappingCertificate struct {
	san1 string
	san2 string
}

func isOverlappingCertificate(cert1DNSNames, cert2DNSNames []string) *overlappingCertificate {
	for _, dns1 := range cert1DNSNames {
		for _, dns2 := range cert2DNSNames {
			if areOverlappingHostnames(new(gwapiv1.Hostname(dns1)), new(gwapiv1.Hostname(dns2))) {
				return &overlappingCertificate{
					san1: dns1,
					san2: dns2,
				}
			}
		}
	}
	return nil
}

func areOverlappingHostnames(this, other *gwapiv1.Hostname) bool {
	if this == nil || other == nil {
		return true
	}
	return hostnameMatchesWithOther(this, other) || hostnameMatchesWithOther(other, this)
}

// hostnameMatchesWithOther returns true if this hostname matches other hostname.
// Assumes that hostnames will either be fully qualified or a wildcard hostname prefixed with a single wildcard.
// E.g. "*.*.example.com" is not valid.
func hostnameMatchesWithOther(this, other *gwapiv1.Hostname) bool {
	thisString := string(*this)
	otherString := string(*other)
	if hasWildcardPrefix(other) && !hasWildcardPrefix(this) {
		return strings.HasSuffix(thisString, otherString[1:]) &&
			!strings.Contains(strings.TrimSuffix(thisString, otherString[1:]), ".") // not a subdomain
	}
	return thisString == otherString
}

func hasWildcardPrefix(h *gwapiv1.Hostname) bool {
	if h == nil {
		return false
	}
	return len(string(*h)) > 1 && string(*h)[0] == '*'
}

func buildListenerMetadata(listener *ListenerContext, gateway *GatewayContext) *ir.ResourceMetadata {
	return &ir.ResourceMetadata{
		Kind:        gateway.GetObjectKind().GroupVersionKind().Kind,
		Name:        gateway.GetName(),
		Namespace:   gateway.GetNamespace(),
		Annotations: ir.MapToSlice(filterEGPrefix(gateway.GetAnnotations())),
		SectionName: string(listener.Name),
	}
}

func (t *Translator) processProxyReadyListener(xdsIR *ir.Xds, envoyProxy *egv1a1.EnvoyProxy) {
	var (
		ipFamily = egv1a1.IPv4
		address  = netutils.IPv4ListenerAddress
	)

	if envoyIPFamily := getEnvoyIPFamily(envoyProxy); envoyIPFamily != nil {
		ipFamily = *envoyIPFamily
	}
	if ipFamily == egv1a1.IPv6 || ipFamily == egv1a1.DualStack {
		address = netutils.IPv6ListenerAddress
	}

	xdsIR.ReadyListener = &ir.ReadyListener{
		Address:  address,
		Port:     uint32(bootstrap.EnvoyReadinessPort),
		Path:     bootstrap.EnvoyReadinessPath,
		IPFamily: ipFamily,
	}
}

func getDrainStrategy(envoyProxy *egv1a1.EnvoyProxy) egv1a1.DrainStrategy {
	if envoyProxy == nil || envoyProxy.Spec.Shutdown == nil || envoyProxy.Spec.Shutdown.DrainStrategy == nil {
		return ""
	}
	return *envoyProxy.Spec.Shutdown.DrainStrategy
}

type telemetryFeature int

const (
	telemetryAccessLog telemetryFeature = iota
	telemetryTracing
	telemetryMetrics
)

const (
	tracingBackendRefsField     = "provider.backendRefs"
	tracingBackendSettingsField = "provider.backendSettings"
	// backendTLSClientCertField is relative to the EnvoyProxy spec, unlike backendSettings.
	backendTLSClientCertField = "backendTLS.clientCertificateRef"
)

// errTelemetryRefNotPermitted marks a cross-namespace telemetry backendRef without a ReferenceGrant.
var errTelemetryRefNotPermitted = errors.New("not permitted by any ReferenceGrant")

// fieldError tags err with the EnvoyProxy field it comes from.
type fieldError struct {
	field string
	err   error
}

func (e *fieldError) Error() string {
	return e.err.Error()
}

func (e *fieldError) Unwrap() error {
	return e.err
}

// telemetryError locates a translation failure in the effective EnvoyProxy.
type telemetryError struct {
	feature telemetryFeature
	// index is the access log setting or metrics sink index, -1 for tracing.
	index int
	// sink is the access log sink index, -1 when the error is not about a sink.
	sink int
	// field is the failing path below the entry, if any, or backendTLSClientCertField.
	field string
	err   error
}

// newTelemetryError locates the error of a telemetry backend.
func newTelemetryError(feature telemetryFeature, index, sink int, err error) *telemetryError {
	e := &telemetryError{feature: feature, index: index, sink: sink, err: err}
	var fe *fieldError
	tagged := errors.As(err, &fe)
	switch {
	case tagged && fe.field == backendTLSClientCertField:
		// set outside telemetry and shared by every telemetry backend.
		e.field = fe.field
	case feature != telemetryTracing:
		// a list entry is owned as a whole.
	case tagged:
		// tracing is merged field by field, so name the field.
		e.field = "provider." + fe.field
	default:
		e.field = tracingBackendRefsField
	}
	return e
}

// path returns the failing path, with list indices mapped back to the source by indices.
func (e *telemetryError) path(indices validation.TelemetryIndices) string {
	if e.field == backendTLSClientCertField {
		return e.field
	}
	var path string
	switch e.feature {
	case telemetryAccessLog:
		index, sink := indices.AccessLog(e.index, e.sink)
		path = fmt.Sprintf("telemetry.accessLog.settings[%d]", index)
		if sink >= 0 {
			path += fmt.Sprintf(".sinks[%d]", sink)
		}
	case telemetryTracing:
		path = "telemetry.tracing"
	case telemetryMetrics:
		path = fmt.Sprintf("telemetry.metrics.sinks[%d]", indices.MetricSink(e.index))
	}
	if e.field != "" {
		path += "." + e.field
	}
	return path
}

func (e *telemetryError) Error() string {
	return fmt.Sprintf("%s: %v", e.path(validation.TelemetryIndices{}), e.err)
}

func (e *telemetryError) Unwrap() error {
	return e.err
}

// setIn reports whether spec sets the field e failed on.
func (e *telemetryError) setIn(spec *egv1a1.EnvoyProxySpec) bool {
	if e.field == backendTLSClientCertField {
		return spec.BackendTLS != nil && spec.BackendTLS.ClientCertificateRef != nil
	}
	telemetry := spec.Telemetry
	if telemetry == nil {
		return false
	}
	// lists are replaced on merge, so the layer that sets one owns all its entries.
	switch e.feature {
	case telemetryAccessLog:
		return telemetry.AccessLog != nil && len(telemetry.AccessLog.Settings) > 0
	case telemetryTracing:
		if telemetry.Tracing == nil {
			return false
		}
		if e.field == tracingBackendSettingsField {
			return telemetry.Tracing.Provider.BackendSettings != nil
		}
		return len(telemetry.Tracing.Provider.BackendRefs) > 0
	case telemetryMetrics:
		return telemetry.Metrics != nil && len(telemetry.Metrics.Sinks) > 0
	}
	return false
}

func (t *Translator) processProxyObservability(gwCtx *GatewayContext, xdsIR *ir.Xds, proxyInfra *ir.ProxyInfra, resources *resource.Resources) {
	envoyProxy := proxyInfra.Config

	// translate each feature independently and warn instead of rejecting the Gateway.
	var errs []error

	accessLog, err := t.processAccessLog(gwCtx, envoyProxy, resources)
	if err != nil {
		errs = append(errs, err)
	}
	xdsIR.AccessLog = accessLog

	tracing, err := t.processTracing(gwCtx, envoyProxy, t.MergeGateways, resources)
	if err != nil {
		errs = append(errs, err)
	}
	xdsIR.Tracing = tracing

	metrics, resolvedSinks, err := t.processMetrics(gwCtx, envoyProxy, resources)
	if err != nil {
		errs = append(errs, err)
	}
	xdsIR.Metrics = metrics
	proxyInfra.ResolvedMetricSinks = resolvedSinks

	xdsIR.HealthCheckLog = processHealthCheckLog(envoyProxy)

	if len(errs) == 0 {
		return
	}

	// a merged config can take each field from a different layer, so warn the layer that sets it.
	layers := telemetryLayers(gwCtx, resources)
	seen := sets.New[string]()
	var unowned []validation.InvalidField
	for _, err := range utilerrors.Flatten(utilerrors.NewAggregate(errs)).Errors() {
		var te *telemetryError
		if !errors.As(err, &te) {
			continue
		}
		owners := ownerTelemetryLayers(layers, te, envoyProxy)
		field := validation.InvalidField{Path: te.path(validation.TelemetryIndices{}), Err: te.err}
		switch {
		case len(owners) > 0:
			// only list entries have indices, and a list has a single owner.
			field.Path = te.path(owners[0].indices)
			// grants are checked from the effective namespace, so warn the most specific layer.
			if errors.Is(te.err, errTelemetryRefNotPermitted) && owners[0] != layers[0] {
				field.Path += fmt.Sprintf(" (inherited from EnvoyProxy %s/%s)", owners[0].source.Namespace, owners[0].source.Name)
				owners = layers[:1]
			}
		case len(layers) > 0:
			// no layer sets the field, so it comes from the EnvoyGateway defaults; warn the most specific layer.
			owners = layers[:1]
			field.Path += " (from the EnvoyGateway envoyProxy defaults)"
		}
		// a backendTLS failure repeats for every telemetry backend.
		if seen.Has(field.Error()) {
			continue
		}
		seen.Insert(field.Error())
		if len(owners) == 0 {
			// there is no EnvoyProxy object to warn, so the field can only be logged.
			unowned = append(unowned, field)
			continue
		}
		for _, layer := range owners {
			t.recordIgnoredFields(layer.source, layer.ancestor, field)
		}
	}
	if len(unowned) > 0 {
		t.Logger.Info("Ignoring invalid telemetry configuration in the EnvoyGateway envoyProxy defaults",
			"gateway", gwCtx.Name, "namespace", gwCtx.Namespace, "error", errors.Join(fieldErrors(unowned)...).Error())
	}
}

// telemetryLayer is an EnvoyProxy merged into the effective one.
type telemetryLayer struct {
	// source is the EnvoyProxy the warning is reported on.
	source *egv1a1.EnvoyProxy
	// merged is DropInvalidFields(source), and indices map its telemetry lists back to source.
	merged   *egv1a1.EnvoyProxy
	indices  validation.TelemetryIndices
	ancestor *gwapiv1.ParentReference
}

func newTelemetryLayer(source *egv1a1.EnvoyProxy, ancestor gwapiv1.ParentReference) *telemetryLayer {
	merged, indices := validation.DropInvalidFieldsWithIndices(source)
	return &telemetryLayer{source: source, merged: merged, indices: indices, ancestor: &ancestor}
}

// telemetryLayers returns the EnvoyProxy layers that can supply telemetry, most specific first.
func telemetryLayers(gwCtx *GatewayContext, resources *resource.Resources) []*telemetryLayer {
	var layers []*telemetryLayer
	if gwCtx.envoyProxyFromGateway && gwCtx.gatewayEnvoyProxy != nil {
		layers = append(layers, newTelemetryLayer(gwCtx.gatewayEnvoyProxy, getAncestorRefForPolicy(utils.NamespacedName(gwCtx.Gateway), nil)))
		// without a merge type, the Gateway-level EnvoyProxy replaces the GatewayClass-level one.
		if mergeTypeOf(gwCtx.gatewayEnvoyProxy) == egv1a1.Replace {
			return layers
		}
	}
	if resources.EnvoyProxyForGatewayClass != nil && resources.GatewayClass != nil {
		layers = append(layers, newTelemetryLayer(resources.EnvoyProxyForGatewayClass,
			getAncestorRefForGatewayClassPolicy(gwapiv1.ObjectName(resources.GatewayClass.Name), nil)))
	}
	return layers
}

// ownerTelemetryLayers returns the layers that set the field e failed on in effective.
func ownerTelemetryLayers(layers []*telemetryLayer, e *telemetryError, effective *egv1a1.EnvoyProxy) []*telemetryLayer {
	if e.field == backendTLSClientCertField {
		// the reference is merged field by field, so the most specific layer owns it only if it sets all of it.
		var setting []*telemetryLayer
		for _, layer := range layers {
			if e.setIn(&layer.merged.Spec) {
				setting = append(setting, layer)
			}
		}
		if len(setting) > 0 && effective != nil && effective.Spec.BackendTLS != nil &&
			reflect.DeepEqual(setting[0].merged.Spec.BackendTLS.ClientCertificateRef, effective.Spec.BackendTLS.ClientCertificateRef) {
			return setting[:1]
		}
		return setting
	}
	if e.feature == telemetryTracing && e.field == tracingBackendSettingsField {
		// backendSettings is merged field by field, so warn the layers whose own value fails the same way.
		var setting, failing []*telemetryLayer
		for _, layer := range layers {
			if !e.setIn(&layer.merged.Spec) {
				continue
			}
			setting = append(setting, layer)
			// the errors are untyped, so the message is what identifies the same failure.
			// translation can write through the settings, so probe a copy of the source.
			_, err := translateExtServiceBackendSettings(layer.merged.Spec.Telemetry.Tracing.Provider.BackendSettings.DeepCopy())
			if err != nil && err.Error() == e.err.Error() {
				failing = append(failing, layer)
			}
		}
		if len(failing) > 0 {
			return failing
		}
		// the error comes from the merged value.
		return setting
	}

	for _, layer := range layers {
		if e.setIn(&layer.merged.Spec) {
			return []*telemetryLayer{layer}
		}
	}
	return nil
}

func (t *Translator) processInfraIRListener(listener *ListenerContext, infraIR resource.InfraIRMap, irKey string, servicePort *protocolPort, containerPort int32) {
	var proto ir.ProtocolType
	switch listener.Protocol {
	case gwapiv1.HTTPProtocolType:
		proto = ir.HTTPProtocolType
	case gwapiv1.HTTPSProtocolType:
		proto = ir.HTTPSProtocolType
	case gwapiv1.TLSProtocolType:
		proto = ir.TLSProtocolType
	case gwapiv1.TCPProtocolType:
		proto = ir.TCPProtocolType
	case gwapiv1.UDPProtocolType:
		proto = ir.UDPProtocolType
	}

	infraPort := ir.ListenerPort{
		Name:          irListenerPortName(proto, servicePort.port),
		Protocol:      proto,
		ServicePort:   servicePort.port,
		ContainerPort: containerPort,
	}

	proxyListener := &ir.ProxyListener{
		Name:  irListenerName(listener),
		Ports: []ir.ListenerPort{infraPort},
	}

	infraIR[irKey].Proxy.Listeners = append(infraIR[irKey].Proxy.Listeners, proxyListener)
}

func (t *Translator) processAccessLog(gwCtx *GatewayContext, envoyproxy *egv1a1.EnvoyProxy, resources *resource.Resources) (*ir.AccessLog, error) {
	if envoyproxy == nil ||
		envoyproxy.Spec.Telemetry == nil ||
		envoyproxy.Spec.Telemetry.AccessLog == nil ||
		(!ptr.Deref(envoyproxy.Spec.Telemetry.AccessLog.Disable, false) && len(envoyproxy.Spec.Telemetry.AccessLog.Settings) == 0) {
		// use the default access log
		return &ir.AccessLog{
			JSON: []*ir.JSONAccessLog{
				{
					Path: "/dev/stdout",
				},
			},
		}, nil
	}
	if ptr.Deref(envoyproxy.Spec.Telemetry.AccessLog.Disable, false) {
		return nil, nil
	}

	irAccessLog := &ir.AccessLog{}
	// collect errors per sink, so one bad sink does not drop the rest.
	var errs []error
	// translate the access log configuration to the IR
	for i, accessLog := range envoyproxy.Spec.Telemetry.AccessLog.Settings {
		var accessLogType *ir.ProxyAccessLogType
		if accessLog.Type != nil {
			switch *accessLog.Type {
			case egv1a1.ProxyAccessLogTypeRoute:
				accessLogType = new(ir.ProxyAccessLogTypeRoute)
			case egv1a1.ProxyAccessLogTypeListener:
				accessLogType = new(ir.ProxyAccessLogTypeListener)
			case egv1a1.ProxyAccessLogTypeUpstream:
				accessLogType = new(ir.ProxyAccessLogTypeUpstream)
			}
		}

		var format egv1a1.ProxyAccessLogFormat
		if accessLog.Format != nil {
			format = *accessLog.Format
		} else {
			defaultType := egv1a1.ProxyAccessLogFormatTypeJSON
			format = egv1a1.ProxyAccessLogFormat{
				Type: &defaultType,
				// Empty means default format
			}
		}

		// ProxyAccessLogFormat.Type is optional: when it is unset the API only requires that
		// one of text or json is set. The File and ALS sinks can render just one of the two,
		// so resolve the effective type once here instead of defaulting to JSON at each sink
		// and silently dropping a text format that was accepted by the API server.
		// An unset type with both text and json set stays JSON, which is what those sinks
		// have always picked for that input; only the text-only case changes.
		// OpenTelemetry is deliberately excluded below: it can carry text and attributes at
		// the same time and handles the unset type itself.
		formatType := egv1a1.ProxyAccessLogFormatTypeJSON
		switch {
		case format.Type != nil:
			formatType = *format.Type
		case format.Text != nil && format.JSON == nil:
			formatType = egv1a1.ProxyAccessLogFormatTypeText
		}

		// matches are ANDed, so dropping one invalid match would log more; skip the whole setting.
		var celErrs []error
		for _, expr := range accessLog.Matches {
			if !validCELExpression(expr) {
				celErrs = append(celErrs, fmt.Errorf("invalid CEL expression: %s", expr))
			}
		}
		if len(celErrs) > 0 {
			errs = append(errs, &telemetryError{feature: telemetryAccessLog, index: i, sink: -1, field: "matches", err: utilerrors.NewAggregate(celErrs)})
			continue
		}

		if len(accessLog.Sinks) == 0 {
			if formatType == egv1a1.ProxyAccessLogFormatTypeText {
				al := &ir.TextAccessLog{
					Format:     format.Text,
					CELMatches: accessLog.Matches,
					LogType:    accessLogType,
					Path:       "/dev/stdout",
				}
				irAccessLog.Text = append(irAccessLog.Text, al)
			} else {
				al := &ir.JSONAccessLog{
					JSON:       ir.MapToSlice(format.JSON),
					CELMatches: accessLog.Matches,
					LogType:    accessLogType,
					Path:       "/dev/stdout",
				}
				irAccessLog.JSON = append(irAccessLog.JSON, al)
			}
		}

		for j, sink := range accessLog.Sinks {
			switch sink.Type {
			case egv1a1.ProxyAccessLogSinkTypeFile:
				if sink.File == nil {
					continue
				}

				if formatType == egv1a1.ProxyAccessLogFormatTypeText {
					al := &ir.TextAccessLog{
						Format:     format.Text,
						Path:       sink.File.Path,
						CELMatches: accessLog.Matches,
						LogType:    accessLogType,
					}
					irAccessLog.Text = append(irAccessLog.Text, al)
				} else {
					// Default to JSON format if type is nil or JSON
					al := &ir.JSONAccessLog{
						JSON:       ir.MapToSlice(format.JSON),
						Path:       sink.File.Path,
						CELMatches: accessLog.Matches,
						LogType:    accessLogType,
					}
					irAccessLog.JSON = append(irAccessLog.JSON, al)
				}
			case egv1a1.ProxyAccessLogSinkTypeALS:
				if sink.ALS == nil {
					continue
				}

				var logName string
				if sink.ALS.LogName != nil {
					logName = *sink.ALS.LogName
				} else {
					logName = fmt.Sprintf("%s/%s", envoyproxy.Namespace, envoyproxy.Name)
				}

				// TODO: rename this, so that we can share backend with tracing?
				destName := fmt.Sprintf("accesslog_als_%d_%d", i, j)
				settingName := irDestinationSettingName(destName, -1)
				// TODO: how to get authority from the backendRefs?
				ds, traffic, err := t.processBackendRefsForTelemetry(settingName, sink.ALS.BackendCluster, envoyproxy.Namespace, resources, envoyproxy, gwCtx)
				if err != nil {
					errs = append(errs, newTelemetryError(telemetryAccessLog, i, j, err))
					continue
				}
				// ALS should always use GRPC protocol. Setting this adds http2 by default to the cluster.
				for _, setting := range ds {
					setting.Protocol = ir.GRPC
				}

				al := &ir.ALSAccessLog{
					LogName: logName,
					Destination: ir.RouteDestination{
						Name:     destName,
						Settings: ds,
						Metadata: buildResourceMetadata(envoyproxy, nil),
					},
					Traffic:    traffic,
					Type:       sink.ALS.Type,
					CELMatches: accessLog.Matches,
					LogType:    accessLogType,
				}

				if al.Type == egv1a1.ALSEnvoyProxyAccessLogTypeHTTP && sink.ALS.HTTP != nil {
					http := &ir.ALSAccessLogHTTP{
						RequestHeaders:   sink.ALS.HTTP.RequestHeaders,
						ResponseHeaders:  sink.ALS.HTTP.ResponseHeaders,
						ResponseTrailers: sink.ALS.HTTP.ResponseTrailers,
					}
					al.HTTP = http
				}
				if formatType == egv1a1.ProxyAccessLogFormatTypeText {
					al.Text = format.Text
				} else {
					al.Attributes = ir.MapToSlice(format.JSON)
				}

				irAccessLog.ALS = append(irAccessLog.ALS, al)
			case egv1a1.ProxyAccessLogSinkTypeOpenTelemetry:
				if sink.OpenTelemetry == nil {
					continue
				}

				// TODO: rename this, so that we can share backend with tracing?
				destName := fmt.Sprintf("accesslog_otel_%d_%d", i, j)
				settingName := irDestinationSettingName(destName, -1)
				ds, traffic, err := t.processBackendRefsForTelemetry(settingName, sink.OpenTelemetry.BackendCluster, envoyproxy.Namespace, resources, envoyproxy, gwCtx)
				if err != nil {
					errs = append(errs, newTelemetryError(telemetryAccessLog, i, j, err))
					continue
				}
				// TODO: update when OTLP/HTTP is completely supported (logs, traces, metrics)
				for _, d := range ds {
					d.Protocol = ir.GRPC
				}

				al := &ir.OpenTelemetryAccessLog{
					CELMatches:         accessLog.Matches,
					ResourceAttributes: ir.MapToSlice(sink.OpenTelemetry.GetResourceAttributes()),
					Headers:            sink.OpenTelemetry.Headers,
					Authority:          getAuthorityFromDestination(ds),
					Destination: ir.RouteDestination{
						Name:     destName,
						Settings: ds,
						Metadata: buildResourceMetadata(envoyproxy, nil),
					},
					Traffic: traffic,
					LogType: accessLogType,
				}

				if len(ds) == 0 {
					// fallback to host and port
					var host string
					var port uint32
					if sink.OpenTelemetry.Host != nil {
						host, port = *sink.OpenTelemetry.Host, uint32(sink.OpenTelemetry.Port)
					}
					al.Destination.Settings = destinationSettingFromHostAndPort(settingName, host, port)
					al.Authority = strings.TrimSuffix(host, ".")
				}

				// For OpenTelemetry, text (body) and attributes can be used together.
				// When format.Type is nil, both text and json from format can be used.
				if format.Type == nil || *format.Type == egv1a1.ProxyAccessLogFormatTypeText {
					al.Text = format.Text
				}
				if format.Type == nil || *format.Type == egv1a1.ProxyAccessLogFormatTypeJSON {
					al.Attributes = ir.MapToSlice(format.JSON)
				}

				irAccessLog.OpenTelemetry = append(irAccessLog.OpenTelemetry, al)
			}
		}
	}
	if len(errs) > 0 {
		return irAccessLog, utilerrors.NewAggregate(errs)
	}
	return irAccessLog, nil
}

func (t *Translator) processTracing(gwCtx *GatewayContext, envoyproxy *egv1a1.EnvoyProxy,
	mergeGateways bool, resources *resource.Resources,
) (*ir.Tracing, error) {
	if envoyproxy == nil ||
		envoyproxy.Spec.Telemetry == nil ||
		envoyproxy.Spec.Telemetry.Tracing == nil {
		return nil, nil
	}
	tracing := envoyproxy.Spec.Telemetry.Tracing

	// TODO: rename this, so that we can share backend with accesslog?
	destName := "tracing"
	settingName := irDestinationSettingName(destName, -1)
	ds, traffic, err := t.processBackendRefsForTelemetry(settingName, tracing.Provider.BackendCluster, envoyproxy.Namespace, resources, envoyproxy, gwCtx)
	if err != nil {
		return nil, newTelemetryError(telemetryTracing, -1, -1, err)
	}
	if tracing.Provider.Type == egv1a1.TracingProviderTypeOpenTelemetry {
		// TODO: update when OTLP/HTTP is completely supported (logs, traces, metrics)
		for _, d := range ds {
			d.Protocol = ir.GRPC
		}
	}

	authority := getAuthorityFromDestination(ds)

	// fallback to host and port
	// TODO: remove support for Host/Port in v1.2
	if len(ds) == 0 {
		var host string
		var port uint32
		if tracing.Provider.Host != nil {
			host, port = *tracing.Provider.Host, uint32(tracing.Provider.Port)
		}
		ds = destinationSettingFromHostAndPort(settingName, host, port)
		authority = strings.TrimSuffix(host, ".")
	}

	gw := gwCtx.Gateway
	serviceName := naming.ServiceName(utils.NamespacedName(gw))
	if mergeGateways {
		serviceName = string(gw.Spec.GatewayClassName)
	}

	// Use configured service name if provided
	if tracing.Provider.ServiceName != nil {
		serviceName = *tracing.Provider.ServiceName
	}

	return &ir.Tracing{
		Authority:           authority,
		ServiceName:         serviceName,
		SamplingRate:        proxySamplingRate(tracing.SamplingRate, tracing.SamplingFraction),
		ClientSamplingRate:  proxySamplingFractionPtr(tracing.ClientSamplingFraction),
		OverallSamplingRate: proxySamplingFractionPtr(tracing.OverallSamplingFraction),
		CustomTags:          ir.CustomTagMapToSlice(tracing.CustomTags),
		Tags:                ir.MapToSlice(tracing.Tags),
		ResourceAttributes:  ir.MapToSlice(getOpenTelemetryTracingResourceAttributes(&tracing.Provider)),
		Destination: ir.RouteDestination{
			Name:     destName,
			Settings: ds,
			Metadata: buildResourceMetadata(envoyproxy, nil),
		},
		Provider: tracing.Provider,
		Traffic:  traffic,
		Headers:  getOpenTelemetryTracingHeaders(&tracing.Provider),
		SpanName: tracing.SpanName,
	}, nil
}

func proxySamplingFractionPtr(fraction *gwapiv1.Fraction) *float64 {
	if fraction == nil {
		return nil
	}
	return new(proxySamplingRate(nil, fraction))
}

func proxySamplingRate(rate *uint32, fraction *gwapiv1.Fraction) float64 {
	if rate != nil {
		return float64(*rate)
	}
	if fraction == nil {
		return 100.0
	}

	numerator := float64(fraction.Numerator)
	denominator := ptr.Deref(fraction.Denominator, 100)

	value := numerator * 100 / float64(denominator)
	// Identifies a percentage, in the range [0.0, 100.0]
	value = math.Max(0, value)
	value = math.Min(100, value)
	return value
}

// getAuthorityFromDestination extracts the gRPC authority from a destination setting.
// Priority: SNI > hostname > Service/Backend metadata.
func getAuthorityFromDestination(ds []*ir.DestinationSetting) string {
	if len(ds) == 0 {
		return ""
	}
	dest := ds[0]

	// Priority 1: SNI from TLS config
	if dest.TLS != nil && dest.TLS.SNI != nil {
		return *dest.TLS.SNI
	}

	// Priority 2: Endpoint host if it's a hostname (not IP)
	if len(dest.Endpoints) > 0 {
		host := dest.Endpoints[0].Host
		if _, err := netip.ParseAddr(host); err != nil {
			// Not an IP - use as authority
			return strings.TrimSuffix(host, ".")
		}

		// Priority 3: Derive from metadata when endpoint is an IP
		if dest.Metadata != nil && dest.Metadata.Name != "" {
			if dest.Metadata.Namespace != "" {
				if dest.Metadata.Kind == resource.KindService {
					return fmt.Sprintf("%s.%s.svc", dest.Metadata.Name, dest.Metadata.Namespace)
				}
				return fmt.Sprintf("%s.%s", dest.Metadata.Name, dest.Metadata.Namespace)
			}
			return dest.Metadata.Name
		}
	}
	// Don't set authority to an IP - let Envoy use defaults
	return ""
}

func getOpenTelemetryTracingHeaders(provider *egv1a1.TracingProvider) []gwapiv1.HTTPHeader {
	if provider != nil && provider.OpenTelemetry != nil {
		return provider.OpenTelemetry.Headers
	}
	return nil
}

func getOpenTelemetryTracingResourceAttributes(provider *egv1a1.TracingProvider) map[string]string {
	if provider != nil && provider.OpenTelemetry != nil {
		return provider.OpenTelemetry.ResourceAttributes
	}
	return nil
}

// processHealthCheckLog extracts the gateway-level HC event log config from EnvoyProxy telemetry.
func processHealthCheckLog(envoyProxy *egv1a1.EnvoyProxy) *ir.ProxyHealthCheckLog {
	if envoyProxy == nil ||
		envoyProxy.Spec.Telemetry == nil ||
		envoyProxy.Spec.Telemetry.HealthCheckLog == nil {
		return nil
	}
	return translateHealthCheckLog(envoyProxy.Spec.Telemetry.HealthCheckLog)
}

// translateHealthCheckLog converts a ProxyHealthCheckLog API type to its IR representation.
func translateHealthCheckLog(hcLogging *egv1a1.ProxyHealthCheckLog) *ir.ProxyHealthCheckLog {
	if hcLogging == nil {
		return nil
	}

	irHCLogging := &ir.ProxyHealthCheckLog{}

	// Empty/omitted Matches means log everything.
	if len(hcLogging.Matches) == 0 {
		irHCLogging.AlwaysLogHealthCheckFailures = true
		irHCLogging.AlwaysLogHealthCheckSuccess = true
	} else {
		for _, et := range hcLogging.Matches {
			switch et {
			case egv1a1.ProxyHealthCheckLogEventTypeFailure:
				irHCLogging.AlwaysLogHealthCheckFailures = true
			case egv1a1.ProxyHealthCheckLogEventTypeSuccess:
				irHCLogging.AlwaysLogHealthCheckSuccess = true
			case egv1a1.ProxyHealthCheckLogEventTypeFailureSeriesStart,
				egv1a1.ProxyHealthCheckLogEventTypeHealthyTransition:
				// Intentional no-op: leaving the flag false tells Envoy transition-only mode
			}
		}
	}

	// Default to /dev/stdout when no sinks are configured, matching access log behavior.
	if len(hcLogging.Sinks) == 0 {
		irHCLogging.FileSinks = append(irHCLogging.FileSinks, ir.FileEnvoyProxyHealthCheckLog{
			Path: "/dev/stdout",
		})
	}
	for _, sink := range hcLogging.Sinks {
		if sink.Type == egv1a1.ProxyHealthCheckLogSinkTypeFile && sink.File != nil {
			irHCLogging.FileSinks = append(irHCLogging.FileSinks, ir.FileEnvoyProxyHealthCheckLog{
				Path: sink.File.Path,
			})
		}
	}

	return irHCLogging
}

func (t *Translator) processMetrics(gwCtx *GatewayContext, envoyproxy *egv1a1.EnvoyProxy, resources *resource.Resources) (*ir.Metrics, []ir.ResolvedMetricSink, error) {
	if envoyproxy == nil ||
		envoyproxy.Spec.Telemetry == nil ||
		envoyproxy.Spec.Telemetry.Metrics == nil {
		return nil, nil, nil
	}

	var resolvedSinks []ir.ResolvedMetricSink
	var errs []error
	seen := sets.New[string]()

	for i, sink := range envoyproxy.Spec.Telemetry.Metrics.Sinks {
		if sink.OpenTelemetry == nil {
			continue
		}

		destName := fmt.Sprintf("metrics_otel_%d", i)
		settingName := irDestinationSettingName(destName, -1)
		ds, _, err := t.processBackendRefsForTelemetry(settingName, sink.OpenTelemetry.BackendCluster, envoyproxy.Namespace, resources, envoyproxy, gwCtx)
		if err != nil {
			errs = append(errs, newTelemetryError(telemetryMetrics, i, -1, err))
			continue
		}
		// TODO: update when OTLP/HTTP is completely supported (logs, traces, metrics)
		for _, d := range ds {
			d.Protocol = ir.GRPC
		}

		authority := getAuthorityFromDestination(ds)

		// Fallback to deprecated host/port
		if len(ds) == 0 && sink.OpenTelemetry.Host != nil {
			ds = destinationSettingFromHostAndPort(settingName, *sink.OpenTelemetry.Host, uint32(sink.OpenTelemetry.Port))
			authority = strings.TrimSuffix(*sink.OpenTelemetry.Host, ".")
		}

		if len(ds) > 0 && len(ds[0].Endpoints) > 0 {
			// Skip duplicate sinks (same address:port)
			ep := ds[0].Endpoints[0]
			addr := net.JoinHostPort(ep.Host, strconv.Itoa(int(ep.Port)))
			if seen.Has(addr) {
				continue
			}
			seen.Insert(addr)

			resolvedSinks = append(resolvedSinks, ir.ResolvedMetricSink{
				Destination: ir.RouteDestination{
					Name:     destName,
					Settings: ds,
					Metadata: buildResourceMetadata(envoyproxy, nil),
				},
				Authority:                authority,
				Headers:                  sink.OpenTelemetry.Headers,
				ResourceAttributes:       sink.OpenTelemetry.ResourceAttributes,
				ReportCountersAsDeltas:   ptr.Deref(sink.OpenTelemetry.ReportCountersAsDeltas, false),
				ReportHistogramsAsDeltas: ptr.Deref(sink.OpenTelemetry.ReportHistogramsAsDeltas, false),
				Prefix:                   ptr.Deref(sink.OpenTelemetry.Prefix, ""),
			})
		}
	}

	irMetrics := &ir.Metrics{
		EnableVirtualHostStats:             ptr.Deref(envoyproxy.Spec.Telemetry.Metrics.EnableVirtualHostStats, false),
		EnablePerEndpointStats:             ptr.Deref(envoyproxy.Spec.Telemetry.Metrics.EnablePerEndpointStats, false),
		EnableRequestResponseSizesStats:    ptr.Deref(envoyproxy.Spec.Telemetry.Metrics.EnableRequestResponseSizesStats, false),
		EnableCircuitBreakerRemainingStats: ptr.Deref(envoyproxy.Spec.Telemetry.Metrics.EnableCircuitBreakerRemainingStats, false),
	}
	if len(errs) > 0 {
		return irMetrics, resolvedSinks, utilerrors.NewAggregate(errs)
	}
	return irMetrics, resolvedSinks, nil
}

func (t *Translator) processProxyGRPCSettings(
	irListener *ir.HTTPListener,
	envoyProxy *egv1a1.EnvoyProxy,
) {
	if envoyProxy == nil {
		return
	}

	if envoyProxy.Spec.Telemetry != nil && envoyProxy.Spec.Telemetry.Metrics != nil &&
		envoyProxy.Spec.Telemetry.Metrics.EnableGRPCStats != nil {
		if irListener.GRPC == nil {
			irListener.GRPC = &ir.GRPCSettings{}
		}
		irListener.GRPC.EnableGRPCStats = envoyProxy.Spec.Telemetry.Metrics.EnableGRPCStats
	}
}

func (t *Translator) processBackendRefsForTelemetry(name string, backendCluster egv1a1.BackendCluster, namespace string,
	resources *resource.Resources, envoyProxy *egv1a1.EnvoyProxy, gwCtx *GatewayContext,
) ([]*ir.DestinationSetting, *ir.TrafficFeatures, error) {
	traffic, err := translateExtServiceBackendSettings(backendCluster.BackendSettings)
	if err != nil {
		return nil, nil, &fieldError{field: "backendSettings", err: err}
	}

	parent := gwapiv1.ParentReference{
		Group:     new(gwapiv1.Group(egv1a1.GroupName)),
		Kind:      new(gwapiv1.Kind(egv1a1.KindEnvoyProxy)),
		Namespace: new(gwapiv1.Namespace(envoyProxy.Namespace)),
		Name:      gwapiv1.ObjectName(envoyProxy.Name),
	}

	result := make([]*ir.DestinationSetting, 0, len(backendCluster.BackendRefs))
	for i := range backendCluster.BackendRefs {
		ref := &backendCluster.BackendRefs[i]
		ns := NamespaceDerefOr(ref.Namespace, namespace)
		kind := KindDerefOr(ref.Kind, resource.KindService)

		var ds *ir.DestinationSetting
		switch kind {
		case resource.KindService:
			if err := t.validateBackendRefService(ref.BackendObjectReference, ns, corev1.ProtocolTCP); err != nil {
				return nil, nil, err
			}
			ds, err = t.processServiceDestinationSetting(name, ref.BackendObjectReference, ns, ir.TCP, envoyProxy, nil)
			if err != nil {
				return nil, nil, err
			}
		case resource.KindBackend:
			if err := t.validateBackendRefBackend(ref.BackendObjectReference, resources, ns, corev1.ProtocolTCP, true); err != nil {
				return nil, nil, err
			}
			ds, err = t.processBackendDestinationSetting(name, ref.BackendObjectReference, ns, ir.TCP, envoyProxy, nil)
			if err != nil {
				return nil, nil, err
			}
			// Dynamic resolver destinations are not supported for none-route destinations
			if ds.IsDynamicResolver {
				return nil, nil, errors.New("dynamic resolver destinations are not supported")
			}
		default:
			return nil, nil, fmt.Errorf("unsupported kind for backendRefs: %s", kind)
		}

		// A cross-namespace telemetry backendRef requires a permitting ReferenceGrant in the
		// target namespace, same as every other cross-namespace backendRef in Envoy Gateway.
		if ns != envoyProxy.Namespace {
			if !isCrossNamespaceReferencePermitted(
				crossNamespaceFrom{
					group:     egv1a1.GroupName,
					kind:      egv1a1.KindEnvoyProxy,
					namespace: envoyProxy.Namespace,
				},
				crossNamespaceTo{
					group:     GroupDerefOr(ref.Group, ""),
					kind:      kind,
					namespace: ns,
					name:      string(ref.Name),
				},
				resources.ReferenceGrants,
			) {
				if !t.PermissiveTelemetryReferenceGrant {
					return nil, nil, fmt.Errorf("backend ref to %s %s/%s from namespace %s %w",
						kind, ns, ref.Name, envoyProxy.Namespace, errTelemetryRefNotPermitted)
				}
				t.Logger.Info("cross-namespace Telemetry backendRef has no matching ReferenceGrant; "+
					"allowing due to PermissiveTelemetryReferenceGrant runtime flag",
					"kind", kind, "namespace", ns, "name", string(ref.Name))
			}
		}

		// Apply TLS from Backend resource, BackendTLSPolicy, and EnvoyProxy.
		backendTLS, err := t.applyBackendTLSSetting(ref.BackendObjectReference, ns, parent, gwCtx, nil)
		if err != nil {
			return nil, nil, err
		}
		ds.TLS = backendTLS

		// Infer SNI from FQDN for telemetry backends (no Host header available).
		if ds.TLS != nil && ds.TLS.SNI == nil && kind == resource.KindBackend {
			backend := t.GetBackend(ns, string(ref.Name))
			if len(backend.Spec.Endpoints) == 1 && backend.Spec.Endpoints[0].FQDN != nil {
				sni := strings.TrimSuffix(backend.Spec.Endpoints[0].FQDN.Hostname, ".")
				ds.TLS.SNI = &sni
			}
		}

		result = append(result, ds)
	}
	if len(result) == 0 {
		return nil, traffic, nil
	}
	return result, traffic, nil
}

func destinationSettingFromHostAndPort(name, host string, port uint32) []*ir.DestinationSetting {
	// check if host is an IP address or a hostname
	addressType := ir.FQDN
	if net.ParseIP(host) != nil {
		addressType = ir.IP
	}

	return []*ir.DestinationSetting{
		{
			Name:        name,
			Weight:      new(uint32(1)),
			Protocol:    ir.GRPC,
			AddressType: new(addressType),
			Endpoints:   []*ir.DestinationEndpoint{ir.NewDestEndpoint(nil, host, port, false, nil)},
		},
	}
}

var celEnv, _ = cel.NewEnv()

func validCELExpression(expr string) bool {
	_, issue := celEnv.Parse(expr)
	return issue.Err() == nil
}

// servicePortToContainerPort translates a service port into an ephemeral
// container port.
func (t *Translator) servicePortToContainerPort(servicePort int32, envoyProxy *egv1a1.EnvoyProxy) int32 {
	// When running on the local host using the Host infrastructure provider or being managed in a remote data plane,
	// disable translating the gateway listener port into a non-privileged port and reuse the specified value.
	if t.RunningOnHost || t.InfraRemotelyManaged {
		return servicePort
	}

	if envoyProxy != nil {
		if !apihelpers.NeedToSwitchPorts(envoyProxy) {
			return servicePort
		}
	}

	// If the service port is a privileged port (1-1023)
	// add a constant to the value converting it into an ephemeral port.
	// This allows the container to bind to the port without needing a
	// CAP_NET_BIND_SERVICE capability.
	if servicePort < minEphemeralPort {
		return servicePort + wellKnownPortShift
	}

	return servicePort
}
