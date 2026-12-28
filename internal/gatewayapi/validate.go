// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1a2 "sigs.k8s.io/gateway-api/apis/v1alpha2"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
)

func (t *Translator) validateBackendRef(backendRefContext BackendRefContext, route RouteContext,
	resources *resource.Resources, backendNamespace string, routeKind gwapiv1.Kind,
) status.Error {
	backendRef := backendRefContext.GetBackendRef()

	if err := t.validateBackendRefFilters(backendRefContext, route, resources, routeKind); err != nil {
		return err
	}
	if err := t.validateBackendRefGroup(backendRef); err != nil {
		return err
	}
	if err := t.validateBackendRefKind(backendRef); err != nil {
		return err
	}
	if err := t.validateBackendNamespace(backendRef, route, resources, routeKind); err != nil {
		return err
	}
	if err := t.validateBackendPort(backendRef); err != nil {
		return err
	}

	protocol := corev1.ProtocolTCP
	if routeKind == resource.KindUDPRoute {
		protocol = corev1.ProtocolUDP
	}

	backendRefKind := KindDerefOr(backendRef.Kind, resource.KindService)
	switch backendRefKind {
	case resource.KindService:
		if err := t.validateBackendRefService(backendRef.BackendObjectReference, backendNamespace, protocol); err != nil {
			return err
		}
	case resource.KindServiceImport:
		if err := t.validateBackendServiceImport(backendRef.BackendObjectReference, backendNamespace, protocol); err != nil {
			return err
		}
	case egv1a1.KindBackend:
		if err := t.validateBackendRefBackend(backendRef.BackendObjectReference, resources, backendNamespace, protocol, false); err != nil {
			return err
		}
	}
	return nil
}

func (t *Translator) validateBackendRefGroup(backendRef *gwapiv1a2.BackendRef) status.Error {
	if backendRef.Group != nil && *backendRef.Group != "" && *backendRef.Group != GroupMultiClusterService && *backendRef.Group != egv1a1.GroupName {
		return status.NewRouteStatusError(
			fmt.Errorf("Group is invalid, only the core API group (specified by omitting the group field or setting it to an empty string), %s and %s are supported",
				GroupMultiClusterService,
				egv1a1.GroupName),
			gwapiv1.RouteReasonInvalidKind)
	}
	return nil
}

func (t *Translator) validateBackendRefKind(backendRef *gwapiv1a2.BackendRef) status.Error {
	if backendRef.Kind != nil && *backendRef.Kind != resource.KindService && *backendRef.Kind != resource.KindServiceImport && *backendRef.Kind != egv1a1.KindBackend {
		return status.NewRouteStatusError(
			fmt.Errorf("Kind is invalid, only Service, MCS ServiceImport and Envoy Gateway Backend are supported"),
			gwapiv1.RouteReasonInvalidKind)
	}
	return nil
}

func (t *Translator) validateBackendRefFilters(backendRef BackendRefContext, route RouteContext, resources *resource.Resources, routeKind gwapiv1.Kind) status.Error {
	filters := backendRef.GetFilters()
	if filters == nil {
		return nil
	}
	var unsupportedFilters bool

	switch routeKind {
	case resource.KindHTTPRoute:
		for _, filter := range filters.([]gwapiv1.HTTPRouteFilter) {
			// Reuse the same validation logic as HTTPRoute to validate the ExtensionRef
			if err := ValidateHTTPRouteFilter(&filter, t.ExtensionGroupKinds...); err != nil {
				unsupportedFilters = true
				continue
			}

			// BackendRef URLRewrite only supports hostname rewrites.
			// Path rewrites are not supported because Envoy weighted clusters
			// do not support path rewrite actions.
			if filter.Type == gwapiv1.HTTPRouteFilterURLRewrite &&
				filter.URLRewrite != nil &&
				filter.URLRewrite.Path != nil {
				return status.NewRouteStatusError(
					errors.New("URLRewrite path modifier is not supported within BackendRef"),
					status.RouteReasonUnsupportedRefValue,
				)
			}

			if filter.Type == gwapiv1.HTTPRouteFilterExtensionRef && filter.ExtensionRef != nil {
				if err := validateBackendRefExtensionFilter(resources, route.GetNamespace(), filter.ExtensionRef); err != nil {
					return err
				}
			}

			if filter.Type != gwapiv1.HTTPRouteFilterRequestHeaderModifier &&
				filter.Type != gwapiv1.HTTPRouteFilterResponseHeaderModifier &&
				filter.Type != gwapiv1.HTTPRouteFilterExtensionRef &&
				filter.Type != gwapiv1.HTTPRouteFilterURLRewrite {
				unsupportedFilters = true
			}
		}

	case resource.KindGRPCRoute:
		for _, filter := range filters.([]gwapiv1.GRPCRouteFilter) {
			if filter.Type != gwapiv1.GRPCRouteFilterRequestHeaderModifier &&
				filter.Type != gwapiv1.GRPCRouteFilterResponseHeaderModifier {
				unsupportedFilters = true
			}
		}

	default:
		return nil
	}

	if unsupportedFilters {
		message := "Specific filter is not supported within BackendRef, only RequestHeaderModifier, ResponseHeaderModifier, URLRewrite and gateway.envoyproxy.io/HTTPRouteFilter are supported"
		if routeKind == resource.KindGRPCRoute {
			message = "Specific filter is not supported within BackendRef, only RequestHeaderModifier and ResponseHeaderModifier are supported"
		}
		return status.NewRouteStatusError(
			errors.New(message),
			status.RouteReasonUnsupportedRefValue)
	}

	return nil
}

// validateBackendRefExtensionFilter rejects gateway.envoyproxy.io/HTTPRouteFilter fields
// that cannot be applied to a backendRef (ClusterWeight) and would otherwise be silently dropped.
func validateBackendRefExtensionFilter(resources *resource.Resources, ns string, extRef *gwapiv1.LocalObjectReference) status.Error {
	if extRef == nil ||
		resources == nil ||
		string(extRef.Group) != egv1a1.GroupVersion.Group ||
		string(extRef.Kind) != egv1a1.KindHTTPRouteFilter {
		return nil
	}
	for _, hrf := range resources.HTTPRouteFilters {
		if hrf.Namespace != ns || hrf.Name != string(extRef.Name) {
			continue
		}
		var unsupportedField string
		switch {
		case hrf.Spec.DirectResponse != nil:
			unsupportedField = "directResponse"
		case len(hrf.Spec.Matches) > 0:
			unsupportedField = "matches"
		case hrf.Spec.URLRewrite != nil:
			unsupportedField = "urlRewrite"
		case hrf.Spec.RequestMirror != nil:
			unsupportedField = "requestMirror"
		}
		if unsupportedField != "" {
			return status.NewRouteStatusError(
				fmt.Errorf("%s HTTPRouteFilter is not supported within BackendRef", unsupportedField),
				status.RouteReasonUnsupportedRefValue,
			)
		}
		return nil
	}
	return nil
}

func (t *Translator) validateBackendNamespace(backendRef *gwapiv1a2.BackendRef, route RouteContext,
	resources *resource.Resources, routeKind gwapiv1.Kind,
) status.Error {
	if backendRef.Namespace != nil && string(*backendRef.Namespace) != "" && string(*backendRef.Namespace) != route.GetNamespace() {
		if !isCrossNamespaceReferencePermitted(
			crossNamespaceFrom{
				group:     gwapiv1.GroupName,
				kind:      string(routeKind),
				namespace: route.GetNamespace(),
			},
			crossNamespaceTo{
				group:     GroupDerefOr(backendRef.Group, ""),
				kind:      KindDerefOr(backendRef.Kind, resource.KindService),
				namespace: string(*backendRef.Namespace),
				name:      string(backendRef.Name),
			},
			resources.ReferenceGrants,
		) {
			return status.NewRouteStatusError(
				fmt.Errorf("Backend ref to %s %s/%s not permitted by any ReferenceGrant.",
					KindDerefOr(backendRef.Kind, resource.KindService),
					*backendRef.Namespace,
					backendRef.Name),
				gwapiv1.RouteReasonRefNotPermitted)
		}
	}
	return nil
}

func (t *Translator) validateBackendPort(backendRef *gwapiv1a2.BackendRef) status.Error {
	if backendRef == nil {
		return nil
	}

	if KindDerefOr(backendRef.Kind, resource.KindService) == egv1a1.KindBackend {
		return nil
	}

	if backendRef.Port == nil {
		return status.NewRouteStatusError(
			errors.New("A valid port number corresponding to a port on the Service must be specified"),
			status.RouteReasonPortNotSpecified)
	}
	return nil
}

func (t *Translator) validateBackendRefService(backendRef gwapiv1.BackendObjectReference,
	serviceNamespace string, protocol corev1.Protocol,
) status.Error {
	service, err := t.validateServiceExists(serviceNamespace, string(backendRef.Name))
	if err != nil {
		return err
	}
	return validateServicePortProtocol(service, backendRef, serviceNamespace, protocol)
}

// validateServiceExists returns the Service a backend points at. It fails if the Service is
// missing or is an ExternalName Service, which has no ClusterIP or EndpointSlices to route to.
func (t *Translator) validateServiceExists(serviceNamespace, serviceName string) (*corev1.Service, status.Error) {
	service := t.GetService(serviceNamespace, serviceName)
	if service == nil {
		return nil, status.NewRouteStatusError(
			fmt.Errorf("service %s/%s not found", serviceNamespace, serviceName),
			gwapiv1.RouteReasonBackendNotFound)
	}
	if isServiceExternalName(service) {
		return nil, status.NewRouteStatusError(
			fmt.Errorf("Service %s/%s is of type ExternalName, which is not supported as a backend; "+
				"use an Envoy Gateway Backend resource with an FQDN endpoint instead", serviceNamespace, serviceName),
			gwapiv1.RouteReasonUnsupportedValue)
	}
	return service, nil
}

// validateServicePortProtocol checks that the Service has a port matching the backendRef
// port number and protocol.
func validateServicePortProtocol(service *corev1.Service, backendRef gwapiv1.BackendObjectReference,
	serviceNamespace string, protocol corev1.Protocol,
) status.Error {
	var portFound bool
	for _, port := range service.Spec.Ports {
		portProtocol := getServicePortProtocol(port.Protocol)
		if port.Port == *backendRef.Port && portProtocol == protocol {
			portFound = true
			break
		}
	}

	if !portFound {
		return status.NewRouteStatusError(
			fmt.Errorf("%s Port %d not found on Service %s/%s", string(protocol), *backendRef.Port, serviceNamespace, string(backendRef.Name)),
			status.RouteReasonPortNotFound)
	}
	return nil
}

func (t *Translator) validateBackendServiceImport(
	backendRef gwapiv1.BackendObjectReference,
	serviceImportNamespace string,
	protocol corev1.Protocol,
) status.Error {
	serviceImport := t.GetServiceImport(serviceImportNamespace, string(backendRef.Name))
	if serviceImport == nil {
		return status.NewRouteStatusError(
			fmt.Errorf("service import %s/%s not found", serviceImportNamespace, backendRef.Name),
			gwapiv1.RouteReasonBackendNotFound)
	}

	var portFound bool
	for _, port := range serviceImport.Spec.Ports {
		portProtocol := getServicePortProtocol(port.Protocol)
		if port.Port == *backendRef.Port && portProtocol == protocol {
			portFound = true
			break
		}
	}

	if !portFound {
		return status.NewRouteStatusError(
			fmt.Errorf("%s port %d not found on service import %s/%s", string(protocol), *backendRef.Port, serviceImportNamespace, backendRef.Name),
			status.RouteReasonPortNotFound)
	}

	return nil
}

func (t *Translator) validateBackendRefBackend(
	backendRef gwapiv1.BackendObjectReference,
	resources *resource.Resources,
	backendNamespace string, protocol corev1.Protocol, allowUDS bool,
) status.Error {
	if !t.BackendEnabled {
		return status.NewRouteStatusError(
			errors.New("Backend is disabled in Envoy Gateway configuration"),
			gwapiv1.RouteReasonUnsupportedValue,
		)
	}

	backend := t.GetBackend(backendNamespace, string(backendRef.Name))
	if backend == nil {
		return status.NewRouteStatusError(
			fmt.Errorf("Backend %s/%s not found", backendNamespace, backendRef.Name),
			gwapiv1.RouteReasonBackendNotFound,
		)
	}

	if err := t.validateBackend(backend, resources.BackendTLSPolicies); err != nil {
		return err
	}

	if isKubernetesServiceBackend(backend) {
		if err := t.validateBackendServicePortProtocol(backend, protocol); err != nil {
			return err
		}
	}

	for _, bep := range backend.Spec.Endpoints {
		if bep.Unix != nil && !allowUDS {
			return status.NewRouteStatusError(
				errors.New("unix domain sockets are not supported in backend references"),
				status.RouteReasonUnsupportedAddressType,
			)
		}
	}

	return nil
}

func (t *Translator) validateListenerConditions(listener *ListenerContext) {
	lConditions := listener.GetConditions()
	if len(lConditions) == 0 {
		listener.SetCondition(gwapiv1.ListenerConditionProgrammed, metav1.ConditionTrue, gwapiv1.ListenerReasonProgrammed,
			"Sending translated listener configuration to the data plane")
		listener.SetCondition(gwapiv1.ListenerConditionAccepted, metav1.ConditionTrue, gwapiv1.ListenerReasonAccepted,
			"Listener has been successfully translated")
		listener.SetCondition(gwapiv1.ListenerConditionResolvedRefs, metav1.ConditionTrue, gwapiv1.ListenerReasonResolvedRefs,
			"Listener references have been resolved")
		if listener.isFromListenerSet() {
			listener.SetCondition(gwapiv1.ListenerConditionConflicted, metav1.ConditionFalse, gwapiv1.ListenerReasonNoConflicts,
				"No conflicts detected")
		}
		return
	}

	onlyResolvedRefFailure := len(lConditions) == 1 && lConditions[0].Type == string(gwapiv1.ListenerConditionResolvedRefs)
	if onlyResolvedRefFailure {
		switch lConditions[0].Reason {
		case string(status.ListenerReasonPartiallyInvalidCertificateRef):
			// The listener is ready because we program it using only the valid certificates.
			listener.SetCondition(gwapiv1.ListenerConditionAccepted, metav1.ConditionTrue, gwapiv1.ListenerReasonAccepted,
				"Listener has been successfully translated")
			listener.SetCondition(gwapiv1.ListenerConditionProgrammed, metav1.ConditionTrue, gwapiv1.ListenerReasonProgrammed,
				"Sending translated listener configuration to the data plane")
			return
		case string(gwapiv1.ListenerReasonInvalidCertificateRef):
			// The listener configuration is semantically valid, but the listener cannot serve traffic with an invalid certificate.
			listener.SetCondition(gwapiv1.ListenerConditionAccepted, metav1.ConditionTrue, gwapiv1.ListenerReasonAccepted,
				"Listener has been successfully translated")
			listener.SetCondition(gwapiv1.ListenerConditionProgrammed, metav1.ConditionFalse, gwapiv1.ListenerReasonInvalid,
				"Listener is invalid, see other Conditions for details.")
			return
		}
	}

	// Any condition on the listener apart from Programmed=true indicates an error.
	if lConditions[0].Type != string(gwapiv1.ListenerConditionProgrammed) || lConditions[0].Status != metav1.ConditionTrue {
		hasProgrammedCond := false
		hasRefsCond := false
		for _, existing := range lConditions {
			if existing.Type == string(gwapiv1.ListenerConditionProgrammed) {
				hasProgrammedCond = true
			}
			if existing.Type == string(gwapiv1.ListenerConditionResolvedRefs) {
				hasRefsCond = true
			}
		}
		// set "Programmed: false" if it's not set already.
		// xref: https://github.com/kubernetes-sigs/gateway-api/issues/4425
		// Invalid Listener shouldn't block IR
		if !hasProgrammedCond {
			listener.SetCondition(
				gwapiv1.ListenerConditionProgrammed,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalid,
				"Listener is invalid, see other Conditions for details.",
			)
		}
		// set "ResolvedRefs: true" if it's not set already.
		if !hasRefsCond {
			listener.SetCondition(
				gwapiv1.ListenerConditionResolvedRefs,
				metav1.ConditionTrue,
				gwapiv1.ListenerReasonResolvedRefs,
				"Listener references have been resolved",
			)
		}
	}
}

// hasInvalidCondition checks if a listener has been marked as invalid during per-listener validation.
// A listener is considered invalid if it has Programmed=False, Accepted=False, or ResolvedRefs=False
// (except for the special case of PartiallyInvalidCertificateRef which is allowed).
// This is used during conflict resolution to skip invalid listeners so they don't block valid ones.
func hasInvalidCondition(listener *ListenerContext) bool {
	conditions := listener.GetConditions()
	for _, cond := range conditions {
		if cond.Type == string(gwapiv1.ListenerConditionProgrammed) && cond.Status == metav1.ConditionFalse {
			return true
		}
		if cond.Type == string(gwapiv1.ListenerConditionAccepted) && cond.Status == metav1.ConditionFalse {
			return true
		}
		// ResolvedRefs=False is invalid except for PartiallyInvalidCertificateRef which allows
		// the listener to still be programmed with valid certificates
		if cond.Type == string(gwapiv1.ListenerConditionResolvedRefs) &&
			cond.Status == metav1.ConditionFalse &&
			cond.Reason != string(status.ListenerReasonPartiallyInvalidCertificateRef) {
			return true
		}
	}
	return false
}

// isSpecValidForConflictChecks returns whether a listener should participate in
// conflict detection. In the normal translation flow this is driven by
// listener.specValid. The fallback to hasInvalidCondition exists only for unit
// tests that invoke conflict checks directly without running per-listener spec
// validation (Phase 1) first. Production code paths always run validateListenerSpec
// before conflict detection.
func isSpecValidForConflictChecks(listener *ListenerContext) bool {
	if listener.specValid {
		return true
	}
	return !hasInvalidCondition(listener)
}

// validateAllowedNamespaces validates namespace selector configuration.
// Returns true if the namespace spec is valid, false otherwise.
func (t *Translator) validateAllowedNamespaces(listener *ListenerContext) bool {
	if listener.AllowedRoutes != nil &&
		listener.AllowedRoutes.Namespaces != nil &&
		listener.AllowedRoutes.Namespaces.From != nil &&
		*listener.AllowedRoutes.Namespaces.From == gwapiv1.NamespacesFromSelector {
		if listener.AllowedRoutes.Namespaces.Selector == nil {
			listener.SetCondition(
				gwapiv1.ListenerConditionProgrammed,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalid,
				"The allowedRoutes.namespaces.selector field must be specified when allowedRoutes.namespaces.from is set to \"Selector\".",
			)
			return false
		}
		selector, err := metav1.LabelSelectorAsSelector(listener.AllowedRoutes.Namespaces.Selector)
		if err != nil {
			listener.SetCondition(
				gwapiv1.ListenerConditionProgrammed,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalid,
				fmt.Sprintf("The allowedRoutes.namespaces.selector could not be parsed: %v.", err),
			)
			return false
		}

		listener.namespaceSelector = selector
	}
	return true
}

// resolveExtensionCertificateRef checks a listener certificate ref to a kind registered in
// ExtensionManager.SecretResources: that it is permitted and exists. Whether the
// certificate can be served is decided by the extension when the xDS is translated.
func (t *Translator) resolveExtensionCertificateRef(
	listener *ListenerContext,
	certificateRef gwapiv1.SecretObjectReference,
	refGroup, refKind string,
	idx int,
	resources *resource.Resources,
) (*unstructured.Unstructured, status.ListenerError) {
	listenerNamespace := listener.GetNamespace()
	certNamespace := listenerNamespace

	if certificateRef.Namespace != nil && string(*certificateRef.Namespace) != "" &&
		string(*certificateRef.Namespace) != listenerNamespace {
		fromGroup := gwapiv1.GroupName
		fromKind := resource.KindGateway
		if listener.isFromListenerSet() {
			fromGroup = gwapiv1.GroupVersion.Group
			fromKind = resource.KindListenerSet
		}

		if !isCrossNamespaceReferencePermitted(
			crossNamespaceFrom{
				group:     fromGroup,
				kind:      fromKind,
				namespace: listenerNamespace,
			},
			crossNamespaceTo{
				group:     refGroup,
				kind:      refKind,
				namespace: string(*certificateRef.Namespace),
				name:      string(certificateRef.Name),
			},
			resources.ReferenceGrants,
		) {
			return nil, status.NewListenerStatusError(
				fmt.Errorf("certificate refs %d: Certificate ref to %s %s/%s not permitted by any ReferenceGrant.",
					idx, refKind, *certificateRef.Namespace, certificateRef.Name),
				gwapiv1.ListenerReasonRefNotPermitted,
			)
		}

		certNamespace = string(*certificateRef.Namespace)
	}

	obj := resources.GetExtensionSecret(refGroup, refKind, certNamespace, string(certificateRef.Name))
	if obj == nil {
		return nil, status.NewListenerStatusError(
			fmt.Errorf("certificate refs %d: %s %s/%s does not exist.", idx, refKind, certNamespace, certificateRef.Name),
			gwapiv1.ListenerReasonInvalidCertificateRef,
		)
	}

	return obj, nil
}

func (t *Translator) validateTerminateModeAndGetTLSSecrets(
	listener *ListenerContext,
	resources *resource.Resources,
) ([]listenerSecret, []*x509.Certificate, bool) {
	if len(listener.TLS.CertificateRefs) == 0 {
		listener.SetCondition(
			gwapiv1.ListenerConditionProgrammed,
			metav1.ConditionFalse,
			gwapiv1.ListenerReasonInvalid,
			"Listener must have at least 1 TLS certificate ref",
		)
		return nil, nil, false
	}

	var errs []status.ListenerError
	tlsSecrets := make([]*corev1.Secret, 0, len(listener.TLS.CertificateRefs))
	sdsSecrets := make([]*corev1.Secret, 0, len(listener.TLS.CertificateRefs))
	orderedSecrets := make([]listenerSecret, 0, len(listener.TLS.CertificateRefs))
	extensionSecretCount := 0
	resolvedSDSSecretNames := make(map[types.NamespacedName]struct{})
	for idx, certificateRef := range listener.TLS.CertificateRefs {
		refGroup, refKind := "", resource.KindSecret
		if certificateRef.Group != nil {
			refGroup = string(*certificateRef.Group)
		}
		if certificateRef.Kind != nil && string(*certificateRef.Kind) != "" {
			refKind = string(*certificateRef.Kind)
		}

		// A ref to a kind registered in ExtensionManager.SecretResources is resolved by an extension.
		if t.isExtensionSecretRef(refGroup, refKind) {
			cert, err := t.resolveExtensionCertificateRef(listener, certificateRef, refGroup, refKind, idx, resources)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			orderedSecrets = append(orderedSecrets, listenerSecret{extensionSecret: cert})
			extensionSecretCount++
			continue
		}

		if refGroup != "" {
			errs = append(errs, status.NewListenerStatusError(
				fmt.Errorf("certificate refs %d: Listener's TLS certificate ref group must be unspecified/empty.", idx),
				gwapiv1.ListenerReasonInvalidCertificateRef,
			))
			continue
		}

		if certificateRef.Kind != nil && string(*certificateRef.Kind) != resource.KindSecret {
			errs = append(errs, status.NewListenerStatusError(
				fmt.Errorf("certificate refs %d: Listener's TLS certificate ref kind must be %s.", idx, resource.KindSecret),
				gwapiv1.ListenerReasonInvalidCertificateRef,
			))
			continue
		}

		listenerNamespace := listener.GetNamespace()
		secretNamespace := listenerNamespace

		if certificateRef.Namespace != nil && string(*certificateRef.Namespace) != "" && string(*certificateRef.Namespace) != listenerNamespace {
			fromGroup := gwapiv1.GroupName
			fromKind := resource.KindGateway

			if listener.isFromListenerSet() {
				fromGroup = gwapiv1.GroupVersion.Group
				fromKind = resource.KindListenerSet
			}

			if !isCrossNamespaceReferencePermitted(
				crossNamespaceFrom{
					group:     fromGroup,
					kind:      fromKind,
					namespace: listenerNamespace,
				},
				crossNamespaceTo{
					group:     "",
					kind:      resource.KindSecret,
					namespace: string(*certificateRef.Namespace),
					name:      string(certificateRef.Name),
				},
				resources.ReferenceGrants,
			) {
				errs = append(errs, status.NewListenerStatusError(
					fmt.Errorf("certificate refs %d: Certificate ref to secret %s/%s not permitted by any ReferenceGrant.", idx, *certificateRef.Namespace, certificateRef.Name),
					gwapiv1.ListenerReasonRefNotPermitted,
				))
				continue
			}

			secretNamespace = string(*certificateRef.Namespace)
		}

		secret := t.GetSecret(secretNamespace, string(certificateRef.Name))

		if secret == nil {
			errs = append(errs, status.NewListenerStatusError(
				fmt.Errorf("certificate refs %d: Secret %s/%s does not exist.", idx, secretNamespace, certificateRef.Name),
				gwapiv1.ListenerReasonInvalidCertificateRef,
			))
			continue
		}

		if secret.Type == egv1a1.SDSSecretType {
			if !t.SDSSecretRefEnabled {
				errs = append(errs, status.NewListenerStatusError(
					fmt.Errorf("certificate refs %d: SDS Secret %s/%s cannot be used because SDS Secret references are not enabled in EnvoyGateway configuration.", idx, secretNamespace, certificateRef.Name),
					gwapiv1.ListenerReasonInvalidCertificateRef,
				))
				continue
			}

			_, downgraded, err := ir.NewSDSConfig(secret)
			if err != nil {
				errs = append(errs, status.NewListenerStatusError(
					fmt.Errorf("certificate refs %d: Secret %s/%s is not a valid SDS reference secret: %w.", idx, secretNamespace, certificateRef.Name, err),
					gwapiv1.ListenerReasonInvalidCertificateRef,
				))
				continue
			}
			if downgraded {
				t.Logger.Sugar().Warn("SDS reference secret has no tlsSettings for an https URL, falling back to http",
					"secret", types.NamespacedName{Namespace: secretNamespace, Name: string(certificateRef.Name)},
				)
			}
			name := types.NamespacedName{Namespace: secret.Namespace, Name: secret.Name}
			// Repeated SDS refs are ignored after their first occurrence to avoid duplicate xDS secret configs.
			if _, ok := resolvedSDSSecretNames[name]; ok {
				continue
			}
			resolvedSDSSecretNames[name] = struct{}{}
			sdsSecrets = append(sdsSecrets, secret)
			orderedSecrets = append(orderedSecrets, listenerSecret{kubernetesSecret: secret})
			continue
		}

		if secret.Type != corev1.SecretTypeTLS {
			errs = append(errs, status.NewListenerStatusError(
				fmt.Errorf("certificate refs %d: Secret %s/%s must be of type %s.", idx, secretNamespace, certificateRef.Name, corev1.SecretTypeTLS),
				gwapiv1.ListenerReasonInvalidCertificateRef,
			))
			continue
		}

		if len(secret.Data[corev1.TLSCertKey]) == 0 || len(secret.Data[corev1.TLSPrivateKeyKey]) == 0 {
			errs = append(errs, status.NewListenerStatusError(
				fmt.Errorf("certificate refs %d: Secret %s/%s must contain %s and %s.", idx, secretNamespace, certificateRef.Name, corev1.TLSCertKey, corev1.TLSPrivateKeyKey),
				gwapiv1.ListenerReasonInvalidCertificateRef,
			))
			continue
		}

		tlsSecrets = append(tlsSecrets, secret)
		orderedSecrets = append(orderedSecrets, listenerSecret{kubernetesSecret: secret})
	}

	if len(tlsSecrets)+len(sdsSecrets)+extensionSecretCount == 0 {
		// Use RefNotPermitted only if ALL errors are RefNotPermitted
		// Otherwise use InvalidCertificateRef as the general catch-all
		reason := gwapiv1.ListenerReasonRefNotPermitted
		for _, err := range errs {
			if err.Reason() != gwapiv1.ListenerReasonRefNotPermitted {
				reason = gwapiv1.ListenerReasonInvalidCertificateRef
				break
			}
		}
		errList := make([]error, len(errs))
		for i, e := range errs {
			errList[i] = e
		}

		listener.SetCondition(
			gwapiv1.ListenerConditionResolvedRefs,
			metav1.ConditionFalse,
			reason,
			fmt.Sprintf("No valid secrets exist: %v", errors.Join(errList...)),
		)

		return nil, nil, false
	}

	validSecrets, certs, err := parseCertsFromTLSSecretsData(tlsSecrets)
	if err != nil {
		if err.Reason() != status.ListenerReasonPartiallyInvalidCertificateRef {
			if len(validSecrets) == 0 && len(sdsSecrets)+extensionSecretCount > 0 {
				errs = append(errs, err)
			} else {
				listener.SetCondition(
					gwapiv1.ListenerConditionResolvedRefs,
					metav1.ConditionFalse,
					err.Reason(),
					fmt.Sprintf("No valid secrets exist: %v.", err.Error()),
				)
				return nil, nil, false
			}
		} else {
			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		errList := make([]error, len(errs))
		for i, e := range errs {
			errList[i] = e
		}

		listener.SetCondition(
			gwapiv1.ListenerConditionResolvedRefs,
			metav1.ConditionFalse,
			status.ListenerReasonPartiallyInvalidCertificateRef,
			fmt.Sprintf("Some secrets are invalid: %v", errors.Join(errList...)),
		)
	}
	validTLSSecretsByName := make(map[types.NamespacedName][]*corev1.Secret, len(validSecrets))
	for _, secret := range validSecrets {
		name := types.NamespacedName{Namespace: secret.Namespace, Name: secret.Name}
		validTLSSecretsByName[name] = append(validTLSSecretsByName[name], secret)
	}

	resolvedSecrets := make([]listenerSecret, 0, len(validSecrets)+len(sdsSecrets)+extensionSecretCount)
	for _, secret := range orderedSecrets {
		if secret.extensionSecret != nil || secret.kubernetesSecret.Type == egv1a1.SDSSecretType {
			resolvedSecrets = append(resolvedSecrets, secret)
			continue
		}

		name := types.NamespacedName{Namespace: secret.kubernetesSecret.Namespace, Name: secret.kubernetesSecret.Name}
		matchingSecrets := validTLSSecretsByName[name]
		if len(matchingSecrets) == 0 {
			continue
		}
		resolvedSecrets = append(resolvedSecrets, listenerSecret{kubernetesSecret: matchingSecrets[0]})
		validTLSSecretsByName[name] = matchingSecrets[1:]
	}

	return resolvedSecrets, certs, true
}

// validateTLSConfiguration validates TLS configuration per protocol.
// Returns true if the TLS spec is valid, false otherwise.
func (t *Translator) validateTLSConfiguration(
	listener *ListenerContext,
	resources *resource.Resources,
) bool {
	specValid := true

	switch listener.Protocol {
	case gwapiv1.HTTPProtocolType, gwapiv1.UDPProtocolType, gwapiv1.TCPProtocolType:
		if listener.TLS != nil {
			listener.SetCondition(
				gwapiv1.ListenerConditionProgrammed,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalid,
				fmt.Sprintf("Listener must not have TLS set when protocol is %s.", listener.Protocol),
			)
			specValid = false
		}
	case gwapiv1.HTTPSProtocolType:
		if listener.TLS == nil {
			listener.SetCondition(
				gwapiv1.ListenerConditionProgrammed,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalid,
				fmt.Sprintf("Listener must have TLS set when protocol is %s.", listener.Protocol),
			)
			specValid = false
		} else {
			if listener.TLS.Mode != nil && *listener.TLS.Mode != gwapiv1.TLSModeTerminate {
				listener.SetCondition(
					gwapiv1.ListenerConditionProgrammed,
					metav1.ConditionFalse,
					"UnsupportedTLSMode",
					fmt.Sprintf("TLS %s mode is not supported, TLS mode must be Terminate.", *listener.TLS.Mode),
				)
				specValid = false
			} else {
				secrets, certs, ok := t.validateTerminateModeAndGetTLSSecrets(listener, resources)
				listener.SetTLSSecrets(secrets)

				if !ok {
					specValid = false
				}

				listener.tls.certDNSNames = make([]string, 0)
				for _, cert := range certs {
					listener.tls.certDNSNames = append(listener.tls.certDNSNames, cert.DNSNames...)
				}
			}
		}
	case gwapiv1.TLSProtocolType:
		if listener.TLS == nil {
			listener.SetCondition(
				gwapiv1.ListenerConditionProgrammed,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalid,
				fmt.Sprintf("Listener must have TLS set when protocol is %s.", listener.Protocol),
			)
			specValid = false
		} else {
			if listener.TLS.Mode != nil && *listener.TLS.Mode == gwapiv1.TLSModePassthrough {
				if len(listener.TLS.CertificateRefs) > 0 {
					listener.SetCondition(
						gwapiv1.ListenerConditionProgrammed,
						metav1.ConditionFalse,
						gwapiv1.ListenerReasonInvalid,
						"Listener must not have TLS certificate refs set for TLS mode Passthrough.",
					)
					specValid = false
				}
			}

			if listener.TLS.Mode != nil && *listener.TLS.Mode == gwapiv1.TLSModeTerminate {
				if len(listener.TLS.CertificateRefs) == 0 {
					listener.SetCondition(
						gwapiv1.ListenerConditionProgrammed,
						metav1.ConditionFalse,
						gwapiv1.ListenerReasonInvalid,
						"Listener must have TLS certificate refs set for TLS mode Terminate.",
					)
					specValid = false
				} else {
					secrets, _, ok := t.validateTerminateModeAndGetTLSSecrets(listener, resources)
					listener.SetTLSSecrets(secrets)

					if !ok {
						specValid = false
					}
				}
			}
		}
	}

	if listener.tls.frontendTLSValidation != nil &&
		listener.tls.frontendTLSValidation.ValidateError != nil {
		message := fmt.Sprintf("Listener has invalid caCertificateRef for frontend TLS validation: %v", listener.tls.frontendTLSValidation.ValidateError)
		reason := gwapiv1.ListenerReasonInvalidCACertificateRef
		switch {
		case errors.Is(listener.tls.frontendTLSValidation.ValidateError, ErrInvalidCACertificateKind):
			reason = gwapiv1.ListenerReasonInvalidCACertificateKind
		case errors.Is(listener.tls.frontendTLSValidation.ValidateError, ErrNoValidCACertificate):
			reason = gwapiv1.ListenerReasonNoValidCACertificate
		case errors.Is(listener.tls.frontendTLSValidation.ValidateError, ErrRefNotPermitted):
			reason = gwapiv1.ListenerReasonRefNotPermitted
		}
		listener.SetCondition(
			gwapiv1.ListenerConditionResolvedRefs,
			metav1.ConditionFalse,
			reason,
			message,
		)
		listener.SetCondition(
			gwapiv1.ListenerConditionProgrammed,
			metav1.ConditionFalse,
			reason,
			message,
		)
		listener.SetCondition(
			gwapiv1.ListenerConditionAccepted,
			metav1.ConditionFalse,
			gwapiv1.ListenerReasonNoValidCACertificate,
			message,
		)
		specValid = false
	}

	return specValid
}

// validateHostName validates hostname configuration per protocol.
// Returns true if the hostname spec is valid, false otherwise.
func (t *Translator) validateHostName(listener *ListenerContext) bool {
	if listener.Protocol == gwapiv1.UDPProtocolType || listener.Protocol == gwapiv1.TCPProtocolType {
		if listener.Hostname != nil {
			listener.SetCondition(
				gwapiv1.ListenerConditionProgrammed,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalid,
				fmt.Sprintf("Listener must not have hostname set when protocol is %s.", listener.Protocol),
			)
			return false
		}
	}
	return true
}

// validateAllowedRoutes validates allowed route kinds configuration.
// Returns true if the allowed routes spec is valid, false otherwise.
func (t *Translator) validateAllowedRoutes(listener *ListenerContext, routeKinds ...gwapiv1.Kind) bool {
	canSupportKinds := make([]gwapiv1.RouteGroupKind, len(routeKinds))
	for i, routeKind := range routeKinds {
		canSupportKinds[i] = gwapiv1.RouteGroupKind{Group: GroupPtr(gwapiv1.GroupName), Kind: routeKind}
	}
	if listener.AllowedRoutes == nil || len(listener.AllowedRoutes.Kinds) == 0 {
		listener.SetSupportedKinds(canSupportKinds...)
		return true
	}

	specValid := true
	supportedRouteKinds := make([]gwapiv1.Kind, 0)
	supportedKinds := make([]gwapiv1.RouteGroupKind, 0)
	unSupportedKinds := make([]gwapiv1.RouteGroupKind, 0)

	for _, kind := range listener.AllowedRoutes.Kinds {

		// if there is a group it must match `gateway.networking.k8s.io`
		if kind.Group != nil && string(*kind.Group) != gwapiv1.GroupName {
			listener.SetCondition(
				gwapiv1.ListenerConditionResolvedRefs,
				metav1.ConditionFalse,
				gwapiv1.ListenerReasonInvalidRouteKinds,
				fmt.Sprintf("Group is not supported, group must be %s", gwapiv1.GroupName),
			)
			specValid = false
			continue
		}

		found := false
		for _, routeKind := range routeKinds {
			if kind.Kind == routeKind {
				supportedKinds = append(supportedKinds, kind)
				supportedRouteKinds = append(supportedRouteKinds, kind.Kind)
				found = true
				break
			}
		}

		if !found {
			unSupportedKinds = append(unSupportedKinds, kind)
		}
	}

	for _, kind := range unSupportedKinds {
		var printRouteKinds []gwapiv1.Kind
		if len(supportedKinds) == 0 {
			printRouteKinds = routeKinds
		} else {
			printRouteKinds = supportedRouteKinds
		}
		listener.SetCondition(
			gwapiv1.ListenerConditionResolvedRefs,
			metav1.ConditionFalse,
			gwapiv1.ListenerReasonInvalidRouteKinds,
			fmt.Sprintf("%s is not supported, kind must be one of %v", string(kind.Kind), printRouteKinds),
		)
		specValid = false
	}

	listener.SetSupportedKinds(supportedKinds...)
	return specValid
}

type portListeners struct {
	listeners []*ListenerContext
	hostnames map[string]int
}

// setConflictedConditions sets Conflicted=True on the listener. For ListenerSet listeners it also
// sets Accepted=False and Programmed=False with the same reason, as required by the Gateway API spec.
func setConflictedConditions(listener *ListenerContext, reason gwapiv1.ListenerConditionReason, msg string) {
	listener.SetCondition(gwapiv1.ListenerConditionConflicted, metav1.ConditionTrue, reason, msg)
	if listener.isFromListenerSet() {
		listener.SetCondition(gwapiv1.ListenerConditionAccepted, metav1.ConditionFalse, reason, msg)
		listener.SetCondition(gwapiv1.ListenerConditionProgrammed, metav1.ConditionFalse, reason, msg)
	}
	if reason == gwapiv1.ListenerReasonProtocolConflict {
		listener.protocolConflicted = true
	}
}

// Port, protocol and hostname tuple should be unique across all listeners on merged Gateways.
func (t *Translator) validateConflictedMergedListeners(gateways []*GatewayContext) {
	listenerSets := sets.Set[string]{}
	for _, gateway := range gateways {
		for _, listener := range gateway.listeners {
			// Skip listeners that are already marked as invalid from per-listener validation.
			// This prevents an invalid first listener from blocking valid subsequent listeners.
			if !isSpecValidForConflictChecks(listener) {
				continue
			}
			hostname := new(gwapiv1.Hostname)
			if listener.Hostname != nil {
				hostname = listener.Hostname
			}
			// Use the protocol class rather than the protocol itself: HTTPS and TLS listeners
			// share a port by matching on SNI, so two of them with the same hostname cannot both
			// be served no matter which Gateway they came from. This mirrors what
			// validateConflictedHostnameListeners already does within a single Gateway.
			portProtocolHostname := fmt.Sprintf("%s:%s:%d", getProtocolForListener(listener), *hostname, listener.Port)
			if listenerSets.Has(portProtocolHostname) {
				setConflictedConditions(listener, gwapiv1.ListenerReasonHostnameConflict,
					"Port, protocol and hostname tuple must be unique for every listener")
			}
			listenerSets.Insert(portProtocolHostname)
		}
	}
}

// validateConflictedProtocolsListeners checks for listeners that have conflicting protocols on the same port.
// UDP can coexist with any protocol. HTTPS and TLS are treated as compatible via getProtocolForListener.
//
// For each port, listeners are grouped into Gateway-owned listeners and ListenerSet-owned listeners,
// and one of the following cases applies:
//  1. No conflict: at most one distinct non-UDP protocol is used on the port.
//  2. Gateway-owned listeners disagree: two or more distinct protocols are used by Gateway-owned
//     listeners themselves, so no protocol can win — every non-UDP listener on the port, Gateway-owned
//     or ListenerSet-owned, is marked conflicted.
//  3. Gateway-owned listeners agree, some ListenerSet listener disagrees: the single Gateway-owned
//     protocol wins; any ListenerSet listener using a different protocol is marked conflicted.
//  4. No Gateway-owned listeners, ListenerSet listeners disagree:
//     a. A single ListenerSet uses multiple protocols internally — every listener belonging to that
//     ListenerSet is marked conflicted.
//     b. Otherwise, the first listener encountered establishes the winner protocol, and any later
//     listener using a different protocol is marked conflicted.
func (t *Translator) validateConflictedProtocolsListeners(gateways []*GatewayContext) {
	validateByPort := func(listeners []*ListenerContext) {
		portListenerInfo := map[gwapiv1.PortNumber][]*ListenerContext{}
		for _, listener := range listeners {
			if !isSpecValidForConflictChecks(listener) || !isSupportedListenerProtocol(listener.Protocol) {
				continue
			}
			portListenerInfo[listener.Port] = append(portListenerInfo[listener.Port], listener)
		}

		for _, listenersOnPort := range portListenerInfo {
			nonUDPProtocols := sets.New[string]()
			// Track distinct protocols used by Gateway-owned (non-ListenerSet) listeners.
			// Multiple distinct protocols from gateway listeners means no winner can be determined.
			// Multiple gateway listeners sharing the same protocol is fine — they all contribute
			// to that protocol being the "gateway winner".
			nonListenerSetProtocols := sets.New[string]()
			// Track which ListenerSets have multiple protocols on this port (no winner for those).
			sameListenerSetProtocolConflicts := sets.New[string]()
			listenerSetProtocolsOnPort := map[string]sets.Set[string]{}
			for _, listener := range listenersOnPort {
				protocol := getProtocolForListener(listener)
				if protocol == string(gwapiv1.UDPProtocolType) {
					continue
				}
				nonUDPProtocols.Insert(protocol)
				if !listener.isFromListenerSet() {
					nonListenerSetProtocols.Insert(protocol)
				} else {
					lsKey := listener.listenerSet.Namespace + "/" + listener.listenerSet.Name
					if listenerSetProtocolsOnPort[lsKey] == nil {
						listenerSetProtocolsOnPort[lsKey] = sets.New[string]()
					}
					listenerSetProtocolsOnPort[lsKey].Insert(protocol)
					if listenerSetProtocolsOnPort[lsKey].Len() > 1 {
						sameListenerSetProtocolConflicts.Insert(lsKey)
					}
				}
			}

			// No protocol conflict when all non-UDP listeners are compatible.
			if len(nonUDPProtocols) <= 1 {
				continue
			}

			// Build a sorted list of conflicting listener display names for inclusion in messages.
			conflictingNames := make([]string, 0, len(listenersOnPort))
			for _, listener := range listenersOnPort {
				if getProtocolForListener(listener) != string(gwapiv1.UDPProtocolType) {
					conflictingNames = append(conflictingNames, listenerDisplayName(listener))
				}
			}
			slices.Sort(conflictingNames)
			conflictMsg := fmt.Sprintf("All listeners for a given port must use a compatible protocol, conflicting listeners: %s",
				strings.Join(conflictingNames, ", "))

			// If Gateway-owned listeners themselves disagree on protocol, no winner can be selected
			// and all listeners on this port are marked conflicted.
			if nonListenerSetProtocols.Len() > 1 {
				// If any conflicted listener is not from ListenerSet, do not pick a winner.
				for _, listener := range listenersOnPort {
					if getProtocolForListener(listener) == string(gwapiv1.UDPProtocolType) {
						continue
					}
					setConflictedConditions(listener, gwapiv1.ListenerReasonProtocolConflict, conflictMsg)
				}
				continue
			}

			// When Gateway-owned listeners share exactly one protocol, that protocol wins.
			// When there are no Gateway-owned listeners, the first ListenerSet listener wins.
			var winnerProtocol string
			if nonListenerSetProtocols.Len() == 1 {
				winnerProtocol = nonListenerSetProtocols.UnsortedList()[0]
			}

			for _, listener := range listenersOnPort {
				protocol := getProtocolForListener(listener)
				// Skip UDP listeners as they are handled by validateConflictedLayer4Listeners
				if protocol == string(gwapiv1.UDPProtocolType) {
					continue
				}

				// When no Gateway listener establishes a winner protocol, a ListenerSet with
				// internal protocol conflicts has no winner: all its listeners are marked.
				if listener.isFromListenerSet() && nonListenerSetProtocols.Len() == 0 {
					lsKey := listener.listenerSet.Namespace + "/" + listener.listenerSet.Name
					if sameListenerSetProtocolConflicts.Has(lsKey) {
						setConflictedConditions(listener, gwapiv1.ListenerReasonProtocolConflict, conflictMsg)
						continue
					}
				}

				// If we have an explicit winner protocol, use it; otherwise first one wins
				if winnerProtocol != "" {
					if protocol != winnerProtocol {
						setConflictedConditions(listener, gwapiv1.ListenerReasonProtocolConflict, conflictMsg)
					}
				} else {
					// All conflicted listeners are from ListenerSet, first one wins
					winnerProtocol = protocol
				}
			}
		}
	}

	for _, gateway := range gateways {
		validateByPort(gateway.listeners)
	}

	if t.MergeGateways {
		allListeners := make([]*ListenerContext, 0)
		for _, gateway := range gateways {
			allListeners = append(allListeners, gateway.listeners...)
		}
		validateByPort(allListeners)
	}
}

func listenerDisplayName(l *ListenerContext) string {
	if l.isFromListenerSet() {
		return l.listenerSet.Namespace + "/" + l.listenerSet.Name + "/" + string(l.Name)
	}
	return l.gateway.Namespace + "/" + l.gateway.Name + "/" + string(l.Name)
}

func (t *Translator) validateConflictedHostnameListeners(gateways []*GatewayContext) {
	// Iterate through all layer-7 (HTTP, HTTPS, TLS) listeners and collect info about protocols
	// and hostnames per port.
	for _, gateway := range gateways {
		portListenerInfo := map[gwapiv1.PortNumber]*portListeners{}
		for _, listener := range gateway.listeners {
			if listener.Protocol == gwapiv1.UDPProtocolType || listener.Protocol == gwapiv1.TCPProtocolType {
				continue
			}
			// Skip listeners that are already marked as invalid from per-listener validation.
			// This prevents an invalid first listener from blocking valid subsequent listeners.
			// Also skip listeners already rejected by protocol conflict resolution — a protocol
			// loser must not win hostname precedence over a valid same-hostname listener.
			if !isSpecValidForConflictChecks(listener) || listener.protocolConflicted {
				continue
			}
			if portListenerInfo[listener.Port] == nil {
				portListenerInfo[listener.Port] = &portListeners{
					hostnames: map[string]int{},
				}
			}

			portListenerInfo[listener.Port].listeners = append(portListenerInfo[listener.Port].listeners, listener)

			var hostname string
			if listener.Hostname != nil {
				hostname = string(*listener.Hostname)
			}

			portListenerInfo[listener.Port].hostnames[hostname]++
		}

		// Set Conflicted conditions for any listeners with conflicting specs.
		for _, info := range portListenerInfo {
			// For each conflicting hostname group, determine the winner using these rules:
			// - Multiple Gateway (non-ListenerSet) listeners conflict: no winner, all marked conflicted.
			// - Exactly one Gateway listener conflicts with ListenerSet listeners: Gateway wins.
			// - Only ListenerSet listeners conflict: first in the slice wins.

			// Count Gateway (non-ListenerSet) listeners per conflicting hostname, and detect
			// hostnames with >1 listener from the same ListenerSet (no winner for either case).
			gatewayListenerCountPerHostname := map[string]int{}
			sameListenerSetHostnameConflicts := sets.Set[string]{}
			listenerSetHostnameCount := map[string]map[string]int{}
			for _, listener := range info.listeners {
				var hostname string
				if listener.Hostname != nil {
					hostname = string(*listener.Hostname)
				}
				if info.hostnames[hostname] <= 1 {
					continue
				}
				if !listener.isFromListenerSet() {
					gatewayListenerCountPerHostname[hostname]++
				} else {
					lsKey := listener.listenerSet.Namespace + "/" + listener.listenerSet.Name
					if listenerSetHostnameCount[lsKey] == nil {
						listenerSetHostnameCount[lsKey] = map[string]int{}
					}
					listenerSetHostnameCount[lsKey][hostname]++
					if listenerSetHostnameCount[lsKey][hostname] > 1 {
						sameListenerSetHostnameConflicts.Insert(hostname)
					}
				}
			}

			hostnameWinners := map[string]*ListenerContext{}
			for _, listener := range info.listeners {
				var hostname string
				if listener.Hostname != nil {
					hostname = string(*listener.Hostname)
				}
				if info.hostnames[hostname] <= 1 {
					continue
				}
				// When multiple Gateway listeners conflict, no winner is selected.
				if gatewayListenerCountPerHostname[hostname] > 1 {
					continue
				}
				// When multiple listeners from the same ListenerSet conflict, no winner is selected
				// for ListenerSet listeners. A parent Gateway listener can still win.
				if sameListenerSetHostnameConflicts.Has(hostname) && listener.isFromListenerSet() {
					continue
				}
				existing, exists := hostnameWinners[hostname]
				if !exists {
					hostnameWinners[hostname] = listener
				} else if existing.isFromListenerSet() && !listener.isFromListenerSet() {
					// Gateway listener takes precedence over ListenerSet listener.
					hostnameWinners[hostname] = listener
				}
			}

			// Build a sorted list of display names per hostname to include in conflict messages.
			hostnameConflictingNames := map[string][]string{}
			for _, listener := range info.listeners {
				var hostname string
				if listener.Hostname != nil {
					hostname = string(*listener.Hostname)
				}
				if info.hostnames[hostname] <= 1 {
					continue
				}
				hostnameConflictingNames[hostname] = append(hostnameConflictingNames[hostname], listenerDisplayName(listener))
			}
			for hostname := range hostnameConflictingNames {
				slices.Sort(hostnameConflictingNames[hostname])
			}

			for _, listener := range info.listeners {
				var hostname string
				if listener.Hostname != nil {
					hostname = string(*listener.Hostname)
				}

				conflictMsg := fmt.Sprintf("All listeners for a given port must use a unique hostname, conflicting listeners: %s",
					strings.Join(hostnameConflictingNames[hostname], ", "))
				if winner, hasWinner := hostnameWinners[hostname]; hasWinner {
					// A winner exists: only the non-winner listeners are conflicted.
					if listener != winner {
						listener.hostnameConflictLoser = true
						setConflictedConditions(listener, gwapiv1.ListenerReasonHostnameConflict, conflictMsg)
					}
				} else if info.hostnames[hostname] > 1 {
					// No winner (multiple Gateway listeners conflict): all are conflicted.
					setConflictedConditions(listener, gwapiv1.ListenerReasonHostnameConflict, conflictMsg)
				}
			}
		}
	}
}

func (t *Translator) validateConflictedLayer4Listeners(gateways []*GatewayContext, protocols ...gwapiv1.ProtocolType) {
	// Iterate through all layer-4(TCP UDP) listeners and check if there are more than one listener on the same port
	for _, gateway := range gateways {
		portListenerInfo := map[gwapiv1.PortNumber]*portListeners{}
		for _, listener := range gateway.listeners {
			// Skip listeners that are already marked as invalid from per-listener validation.
			// This prevents an invalid first listener from blocking valid subsequent listeners.
			if !isSpecValidForConflictChecks(listener) {
				continue
			}
			for _, protocol := range protocols {
				if listener.Protocol == protocol {
					if portListenerInfo[listener.Port] == nil {
						portListenerInfo[listener.Port] = &portListeners{}
					}
					portListenerInfo[listener.Port].listeners = append(portListenerInfo[listener.Port].listeners, listener)
				}
			}
		}

		// Leave the first one and set Conflicted conditions for all other listeners with conflicting specs.
		for _, info := range portListenerInfo {
			if len(info.listeners) > 1 {
				for i := 1; i < len(info.listeners); i++ {
					info.listeners[i].SetCondition(
						gwapiv1.ListenerConditionConflicted,
						metav1.ConditionTrue,
						gwapiv1.ListenerReasonProtocolConflict,
						fmt.Sprintf("Only one %s listener is allowed in a given port", strings.Join(protocolSliceToStringSlice(protocols), "/")),
					)
				}
			}
		}
	}
}

func getProtocolForListener(listener *ListenerContext) string {
	switch listener.Protocol {
	// HTTPS and TLS can co-exist on the same port.
	case gwapiv1.HTTPSProtocolType, gwapiv1.TLSProtocolType:
		return "https/tls"
	default:
		return string(listener.Protocol)
	}
}

func isSupportedListenerProtocol(protocol gwapiv1.ProtocolType) bool {
	switch protocol {
	case gwapiv1.HTTPProtocolType, gwapiv1.HTTPSProtocolType, gwapiv1.TLSProtocolType,
		gwapiv1.TCPProtocolType, gwapiv1.UDPProtocolType:
		return true
	default:
		return false
	}
}

// Checks if a hostname is valid according to RFC 1123 and gateway API's requirement that it not be an IP address
func (t *Translator) validateHostname(hostname string) error {
	if errs := validation.IsDNS1123Subdomain(hostname); errs != nil {
		return fmt.Errorf("hostname %q is invalid: %v", hostname, errs)
	}

	// IP addresses are not allowed so parsing the hostname as an address needs to fail
	if _, err := netip.ParseAddr(hostname); err == nil {
		return fmt.Errorf("hostname: %q cannot be an ip address", hostname)
	}

	labelIdx := 0
	for i := range hostname {
		if hostname[i] == '.' {

			if i-labelIdx > 63 {
				return fmt.Errorf("label: %q in hostname %q cannot exceed 63 characters", hostname[labelIdx:i], hostname)
			}
			labelIdx = i + 1
		}
	}
	// Check the last label
	if len(hostname)-labelIdx > 63 {
		return fmt.Errorf("label: %q in hostname %q cannot exceed 63 characters", hostname[labelIdx:], hostname)
	}

	return nil
}

// validateSecretRef checks three things:
//  1. Does the secret reference have a valid Group and kind
//  2. If the secret reference is a cross-namespace reference,
//     is it permitted by any ReferenceGrant
//  3. Does the secret exist
//
// nolint:unparam
func (t *Translator) validateSecretRef(
	allowCrossNamespace bool,
	from crossNamespaceFrom,
	secretObjRef gwapiv1.SecretObjectReference,
	resources *resource.Resources,
) (*corev1.Secret, error) {
	// validateSecretObjectRef checks the ReferenceGrant against the kind in the ref,
	// so a ref of any other kind must not be allowed to resolve to a Secret.
	if secretObjRef.Kind != nil && string(*secretObjRef.Kind) != resource.KindSecret {
		return nil, fmt.Errorf("secret ref kind must be %s", resource.KindSecret)
	}
	if err := t.validateSecretObjectRef(allowCrossNamespace, from, secretObjRef, resources); err != nil {
		return nil, err
	}

	secretNamespace := from.namespace
	if secretObjRef.Namespace != nil {
		secretNamespace = string(*secretObjRef.Namespace)
	}
	secret := t.GetSecret(secretNamespace, string(secretObjRef.Name))

	if secret == nil {
		return nil, fmt.Errorf(
			"secret %s/%s does not exist", secretNamespace, secretObjRef.Name)
	}

	return secret, nil
}

func (t *Translator) validateConfigMapRef(
	allowCrossNamespace bool,
	from crossNamespaceFrom,
	secretObjRef gwapiv1.SecretObjectReference,
	resources *resource.Resources,
) (*corev1.ConfigMap, error) {
	if err := t.validateSecretObjectRef(allowCrossNamespace, from, secretObjRef, resources); err != nil {
		return nil, err
	}

	configMapNamespace := from.namespace
	if secretObjRef.Namespace != nil {
		configMapNamespace = string(*secretObjRef.Namespace)
	}
	configMap := t.GetConfigMap(configMapNamespace, string(secretObjRef.Name))

	if configMap == nil {
		return nil, fmt.Errorf(
			"configmap %s/%s does not exist", configMapNamespace, secretObjRef.Name)
	}

	return configMap, nil
}

func (t *Translator) validateSecretObjectRef(
	allowCrossNamespace bool,
	from crossNamespaceFrom,
	secretRef gwapiv1.SecretObjectReference,
	resources *resource.Resources,
) error {
	var kind string
	if secretRef.Group != nil && string(*secretRef.Group) != "" {
		return errors.New("secret ref group must be unspecified/empty")
	}

	if secretRef.Kind == nil { // nolint
		kind = resource.KindSecret
	} else if string(*secretRef.Kind) == resource.KindSecret {
		kind = resource.KindSecret
	} else if string(*secretRef.Kind) == resource.KindConfigMap {
		kind = resource.KindConfigMap
	} else {
		return fmt.Errorf("secret ref kind must be %s", resource.KindSecret)
	}

	if secretRef.Namespace != nil &&
		string(*secretRef.Namespace) != "" &&
		string(*secretRef.Namespace) != from.namespace {
		if !allowCrossNamespace {
			return fmt.Errorf(
				"secret ref namespace must be unspecified/empty or %s",
				from.namespace)
		}

		if !isCrossNamespaceReferencePermitted(
			from,
			crossNamespaceTo{
				group:     "",
				kind:      kind,
				namespace: string(*secretRef.Namespace),
				name:      string(secretRef.Name),
			},
			resources.ReferenceGrants,
		) {
			return fmt.Errorf(
				"ref to %s %s/%s not permitted by any ReferenceGrant",
				kind,
				*secretRef.Namespace, secretRef.Name)
		}

	}

	return nil
}

// TODO: zhaohuabing combine this function with the one in the route translator
// validateExtServiceBackendReference validates the backend reference for an
// external service referenced by an EG policy.
// This can also be used for the other external services deployed in the cluster,
// such as the external processing filter, gRPC Access Log Service, etc.
// It checks:
//  1. The group is nil or empty, indicating the core API group, or gateway.envoyproxy.io
//  2. The kind is Service or Backend.
//  3. The port is specified for Services.
//  4. The Service or Backend exists and the specified port is found.
//  5. The cross-namespace reference is permitted by the ReferenceGrants if the
//     namespace is different from the policy's namespace.
func (t *Translator) validateExtServiceBackendReference(
	backendRef *gwapiv1.BackendObjectReference,
	ownerNamespace string,
	policyKind string,
	resources *resource.Resources,
) error {
	// These are sanity checks, they should never happen because the API server
	// should have caught them
	if backendRef.Group != nil && *backendRef.Group != "" && *backendRef.Group != GroupMultiClusterService && *backendRef.Group != egv1a1.GroupName {
		return fmt.Errorf("group is invalid, only the core API group (specified by omitting the group field or setting it to an empty string), the %s API group, and the %s API group are supported", GroupMultiClusterService, egv1a1.GroupName)
	}
	if backendRef.Kind != nil && *backendRef.Kind != resource.KindService && *backendRef.Kind != resource.KindServiceImport && *backendRef.Kind != egv1a1.KindBackend {
		return errors.New("kind is invalid, only Service (specified by omitting " +
			"the kind field or setting it to 'Service'), ServiceImport, and Backend are supported")
	}
	if backendRef.Port == nil && (backendRef.Kind == nil || *backendRef.Kind != egv1a1.KindBackend) {
		return errors.New("a valid port number corresponding to a port on the Service must be specified")
	}

	backendRefKind := KindDerefOr(backendRef.Kind, resource.KindService)
	switch backendRefKind {
	case resource.KindService:
		// check if the service is valid
		serviceNamespace := NamespaceDerefOr(backendRef.Namespace, ownerNamespace)
		service := t.GetService(serviceNamespace, string(backendRef.Name))
		if service == nil {
			return fmt.Errorf("service %s/%s not found", serviceNamespace, backendRef.Name)
		}
		var portFound bool
		for _, port := range service.Spec.Ports {
			portProtocol := getServicePortProtocol(port.Protocol)
			// currently only HTTP and GRPC are supported, both of which are TCP
			if port.Port == *backendRef.Port && portProtocol == corev1.ProtocolTCP {
				portFound = true
				break
			}
		}

		if !portFound {
			return fmt.Errorf(
				"TCP Port %d not found on service %s/%s",
				*backendRef.Port, serviceNamespace, string(backendRef.Name),
			)
		}
	case resource.KindServiceImport:
		// check if the service import is valid
		serviceImportNamespace := NamespaceDerefOr(backendRef.Namespace, ownerNamespace)
		serviceImport := t.GetServiceImport(serviceImportNamespace, string(backendRef.Name))
		if serviceImport == nil {
			return fmt.Errorf("serviceimport %s/%s not found", serviceImportNamespace, backendRef.Name)
		}
		var portFound bool
		for _, port := range serviceImport.Spec.Ports {
			portProtocol := getServicePortProtocol(port.Protocol)
			// currently only HTTP and GRPC are supported, both of which are TCP
			if port.Port == *backendRef.Port && portProtocol == corev1.ProtocolTCP {
				portFound = true
				break
			}
		}

		if !portFound {
			return fmt.Errorf(
				"TCP Port %d not found on service %s/%s",
				*backendRef.Port, serviceImportNamespace, string(backendRef.Name),
			)
		}
	case egv1a1.KindBackend:
		backendNamespace := NamespaceDerefOr(backendRef.Namespace, ownerNamespace)
		backend := t.GetBackend(backendNamespace, string(backendRef.Name))
		if backend == nil {
			return fmt.Errorf("backend %s/%s not found", backendNamespace, backendRef.Name)
		}
		// Dynamic resolver backend is not supported for EG policies
		if backend.Spec.Type != nil && *backend.Spec.Type == egv1a1.BackendTypeDynamicResolver {
			return fmt.Errorf("dynamic resolver backend %s/%s is not supported", backendNamespace, backendRef.Name)
		}
		if isKubernetesServiceBackend(backend) {
			if err := t.validateBackendServiceAndPortExists(backend); err != nil {
				return err
			}
			if err := t.validateBackendServicePortProtocol(backend, corev1.ProtocolTCP); err != nil {
				return err
			}
		}
	}

	// check if the cross-namespace reference is permitted
	if backendRef.Namespace != nil && string(*backendRef.Namespace) != "" &&
		string(*backendRef.Namespace) != ownerNamespace {
		if !isCrossNamespaceReferencePermitted(
			crossNamespaceFrom{
				group:     egv1a1.GroupName,
				kind:      policyKind,
				namespace: ownerNamespace,
			},
			crossNamespaceTo{
				group:     GroupDerefOr(backendRef.Group, ""),
				kind:      KindDerefOr(backendRef.Kind, backendRefKind),
				namespace: string(*backendRef.Namespace),
				name:      string(backendRef.Name),
			},
			resources.ReferenceGrants,
		) {
			return fmt.Errorf(
				"backend ref to %s %s/%s not permitted by any ReferenceGrant",
				backendRefKind, *backendRef.Namespace, backendRef.Name)
		}
	}
	return nil
}

// validateListenerSetListenerSectionName check:
// if the section name exists in the target ListenerSet listeners.
func validateListenerSetListenerSectionName(
	sectionName gwapiv1.SectionName,
	targetKey types.NamespacedName,
	listeners []gwapiv1.ListenerEntry,
) *status.PolicyResolveError {
	found := false
	for _, l := range listeners {
		if l.Name == sectionName {
			found = true
			break
		}
	}
	if !found {
		message := fmt.Sprintf("No section name %s found for ListenerSet %s",
			string(sectionName), targetKey.String())

		return &status.PolicyResolveError{
			Reason:  gwapiv1.PolicyReasonTargetNotFound,
			Message: message,
		}
	}
	return nil
}

// validateGatewayListenerSectionName check:
// if the section name exists in the target Gateway listeners.
func validateGatewayListenerSectionName(
	sectionName gwapiv1.SectionName,
	targetKey types.NamespacedName,
	listeners []*ListenerContext,
) *status.PolicyResolveError {
	found := false
	for _, l := range listeners {
		if l.Name == sectionName {
			found = true
			break
		}
	}
	if !found {
		message := fmt.Sprintf("No section name %s found for Gateway %s",
			string(sectionName), targetKey.String())

		return &status.PolicyResolveError{
			Reason:  gwapiv1.PolicyReasonTargetNotFound,
			Message: message,
		}
	}
	return nil
}

// validateRouteRuleSectionName check:
// if the section name exists in the target Route rules.
func validateRouteRuleSectionName(
	sectionName gwapiv1.SectionName,
	targetKey policyTargetRouteKey,
	route *policyRouteTargetContext,
) *status.PolicyResolveError {
	if !route.HasRuleNames(sectionName) {
		message := fmt.Sprintf("No section name %s found for %s %s/%s",
			string(sectionName), targetKey.Kind, targetKey.Namespace, targetKey.Name)

		return &status.PolicyResolveError{
			Reason:  gwapiv1.PolicyReasonTargetNotFound,
			Message: message,
		}
	}
	return nil
}
