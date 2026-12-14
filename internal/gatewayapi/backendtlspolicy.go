// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils"
)

var (
	ErrRefNotPermitted          = fmt.Errorf("cross-namespace reference is not permitted by any ReferenceGrant")
	ErrInvalidCACertificateKind = fmt.Errorf("Unsupported reference kind, supported kinds are ConfigMap, Secret, and ClusterTrustBundle")
	ErrNoValidCACertificate     = fmt.Errorf(
		"no valid CA certificate found in referenced resources",
	)
)

// ProcessBackendTLSPolicyStatus is called to post-process Backend TLS Policy status
// after they were applied in all relevant translations.
func (t *Translator) ProcessBackendTLSPolicyStatus(btlsp []*gwapiv1.BackendTLSPolicy) {
	targetRefs := map[string]*gwapiv1.BackendTLSPolicy{}
	for _, policy := range btlsp {
		conflicted, conflictPolicy := false, &gwapiv1.BackendTLSPolicy{}
		for _, ref := range policy.Spec.TargetRefs {
			key := localPolicyTargetReferenceWithSectionNameToKey(policy.Namespace, ref)
			p, exists := targetRefs[key]
			if exists {
				conflicted = true
				conflictPolicy = p
				break
			}

			// TODO: do we need to verify a backend(Ref) used in somewhere?
			targetRefs[key] = policy
		}

		if conflicted {
			// let's copy the ancestorRefs from the conflictPolicy.
			ancestorRefs := make([]*gwapiv1.ParentReference, 0, len(policy.Status.Ancestors))
			for _, ancestor := range conflictPolicy.Status.Ancestors {
				ancestorRefs = append(ancestorRefs, &ancestor.AncestorRef)
			}
			status.SetConditionForPolicyAncestors(&policy.Status,
				ancestorRefs,
				t.GatewayControllerName,
				gwapiv1.PolicyConditionAccepted,
				metav1.ConditionFalse,
				gwapiv1.PolicyReasonConflicted,
				fmt.Sprintf("Policy conflicts with BackendTLSPolicy %s.", utils.NamespacedName(conflictPolicy).String()),
				policy.Generation,
			)
		}

		// Truncate Ancestor list of longer than 16
		if len(policy.Status.Ancestors) > 16 {
			status.TruncatePolicyAncestors(&policy.Status, t.GatewayControllerName, policy.Generation)
		}
	}
}

func localPolicyTargetReferenceWithSectionNameToKey(ns string, targetRef gwapiv1.LocalPolicyTargetReferenceWithSectionName) string {
	sectionName := ptr.Deref(targetRef.SectionName, "")
	return fmt.Sprintf("%s/%s/%s/%s/%v", ns, targetRef.Group, targetRef.Kind, targetRef.Name, sectionName)
}

// applyBackendTLSSetting processes TLS settings from Backend resource, BackendTLSPolicy, and EnvoyProxy resource.
// It merges the TLS settings from these resources and returns the final TLS config to be applied to the upstream cluster.
func (t *Translator) applyBackendTLSSetting(
	backendRef gwapiv1.BackendObjectReference,
	backendNamespace string,
	parent gwapiv1.ParentReference,
	gtwCtx *GatewayContext,
	gwIR *ir.Xds,
) (*ir.TLSUpstreamConfig, error) {
	var (
		backendValidationTLSConfig *ir.TLSUpstreamConfig // the TLS config to validate the server cert from Backend TLS settings
		btpValidationTLSConfig     *ir.TLSUpstreamConfig // the TLS config to validate the server cert from BackendTLSPolicy
		backendClientTLSConfig     *ir.TLSConfig         // the TLS config for client cert and common TLS settings from Backend TLS settings
		envoyProxyClientTLSConfig  *ir.TLSConfig         // the TLS config for client cert and common TLS settings from EnvoyProxy BackendTLS
		mergedClientTLSConfig      *ir.TLSConfig         // the final merged client TLS config to return
		mergedTLSConfig            *ir.TLSUpstreamConfig // the final merged TLS config to return
		err                        error
	)

	// If the backendRef is a Backend resource, we need to check if it has TLS settings.
	// A custom backend resource in another group can also be of kind Backend; it isn't an
	// Envoy Gateway Backend, so it has no Backend TLS settings to look up.
	backendKind := KindDerefOr(backendRef.Kind, resource.KindService)
	if backendKind == egv1a1.KindBackend && !t.isCustomBackendResource(backendRef.Group, backendKind) {
		backend := t.GetBackend(backendNamespace, string(backendRef.Name))
		if backend == nil {
			return nil, fmt.Errorf("backend %s not found", backendRef.Name)
		}
		if backend.Spec.TLS != nil {
			// Get the server certificate validation settings from Backend resource.
			if backendValidationTLSConfig, err = t.processServerValidationTLSSettings(backend, gwIR, gtwCtx); err != nil {
				return nil, err
			}

			// Get the client certificate and common TLS settings from Backend resource.
			if backend.Spec.TLS.BackendTLSConfig != nil {
				if backendClientTLSConfig, err = t.processClientTLSSettings(
					backend.Spec.TLS.BackendTLSConfig, &ResourceMetadata{
						Name:      backend.Name,
						Namespace: backend.Namespace,
						Kind:      egv1a1.KindBackend,
					}); err != nil {
					return nil, err
				}
			}
		}
	}

	// Get the backend certificate validation settings from BackendTLSPolicy.
	if btpValidationTLSConfig, err = t.processBackendTLSPolicy(backendRef, backendNamespace, parent, gwIR, gtwCtx); err != nil {
		return nil, err
	}

	// Merge server validation TLS settings from Backend resource and BackendTLSPolicy.
	// BackendTLSPolicy takes precedence over Backend resource for identical attributes that are set in both.
	mergedTLSConfig = mergeServerValidationTLSConfigs(backendValidationTLSConfig, btpValidationTLSConfig)

	// If neither Backend resource nor BackendTLSPolicy has TLS settings, no TLS is needed.
	if mergedTLSConfig == nil {
		return nil, nil
	}

	if !mergedTLSConfig.InsecureSkipVerify && mergedTLSConfig.CACertificate == nil {
		return nil, fmt.Errorf("CACertificate must be specified when InsecureSkipVerify is false")
	}

	// Get the client certificate and common TLS settings from EnvoyProxy resource.
	if gtwCtx != nil {
		if gtwBackendTLSConfig, owner := gtwCtx.GetBackendTLSConfig(); gtwBackendTLSConfig != nil {
			if envoyProxyClientTLSConfig, err = t.processClientTLSSettings(
				gtwBackendTLSConfig, owner); err != nil {
				return nil, err
			}
		}
	}

	// Merge client TLS settings from Backend resource and EnvoyProxy resource.
	// Backend resource client TLS settings take precedence over EnvoyProxy client TLS settings.
	mergedClientTLSConfig = mergeClientTLSConfigs(backendClientTLSConfig, envoyProxyClientTLSConfig)
	if mergedClientTLSConfig != nil {
		mergedTLSConfig.TLSConfig = *mergedClientTLSConfig
	}

	// Set to the default TLS protocol versions (min 1.2, max 1.3) when
	// not explicitly configured.
	if mergedTLSConfig.MinVersion == nil {
		mergedTLSConfig.MinVersion = new(ir.TLSv12)
	}
	if mergedTLSConfig.MaxVersion == nil {
		mergedTLSConfig.MaxVersion = new(ir.TLSv13)
	}

	mergedTLSConfig.CACertificate = t.shareCACertificate(gwIR, gtwCtx, mergedTLSConfig.CACertificate)
	mergedTLSConfig.ClientCertificates = t.shareClientCertificates(gwIR, gtwCtx, mergedTLSConfig.ClientCertificates)

	return mergedTLSConfig, nil
}

// Merges TLS settings from Gateway API BackendTLSPolicy and Envoy Gateway Backend TL.
// BackendTLSPolicy takes precedence for identical attributes that are set in both.
func mergeServerValidationTLSConfigs(
	backendValidationTLSConfig *ir.TLSUpstreamConfig,
	btpValidationTLSConfig *ir.TLSUpstreamConfig,
) *ir.TLSUpstreamConfig {
	if backendValidationTLSConfig == nil && btpValidationTLSConfig == nil {
		return nil
	}

	if backendValidationTLSConfig == nil {
		return btpValidationTLSConfig
	}
	if btpValidationTLSConfig == nil {
		return backendValidationTLSConfig
	}

	// We don't use DeepCopy here to avoid unnecessary memory allocation.
	mergedConfig := backendValidationTLSConfig

	if btpValidationTLSConfig.CACertificate != nil {
		mergedConfig.CACertificate = btpValidationTLSConfig.CACertificate
		// If the BTLSP provides an explicit CA certificate, it overrides the backend's
		// system trust store — clear UseSystemTrustStore so the IR is consistent.
		if !btpValidationTLSConfig.UseSystemTrustStore {
			mergedConfig.UseSystemTrustStore = false
		}
	}
	if btpValidationTLSConfig.SNI != nil { // BTP takes precedence for SNI, if set, it will override Backend resource SNI and disable AutoSNIFromEndpointHostname
		mergedConfig.SNI = btpValidationTLSConfig.SNI
		mergedConfig.AutoSNIFromEndpointHostname = false
	}
	if btpValidationTLSConfig.UseSystemTrustStore {
		mergedConfig.UseSystemTrustStore = btpValidationTLSConfig.UseSystemTrustStore
	}
	if btpValidationTLSConfig.SubjectAltNames != nil {
		mergedConfig.SubjectAltNames = btpValidationTLSConfig.SubjectAltNames
	}

	return mergedConfig
}

// Merges client TLS settings from backend TLS settings and EnvoyProxy BackendTLS settings.
// Backend TLS settings take precedence for identical attributes that are set in both.
func mergeClientTLSConfigs(
	backendClientTLSConfig *ir.TLSConfig,
	envoyProxyClientTLSConfig *ir.TLSConfig,
) *ir.TLSConfig {
	if backendClientTLSConfig == nil && envoyProxyClientTLSConfig == nil {
		return nil
	}

	if backendClientTLSConfig == nil {
		return envoyProxyClientTLSConfig
	}

	if envoyProxyClientTLSConfig == nil {
		return backendClientTLSConfig
	}

	// We don't use DeepCopy here to avoid unnecessary memory allocation.
	mergedConfig := envoyProxyClientTLSConfig

	if len(backendClientTLSConfig.ClientCertificates) > 0 {
		mergedConfig.ClientCertificates = backendClientTLSConfig.ClientCertificates
	}

	if backendClientTLSConfig.MinVersion != nil {
		minVersion := *backendClientTLSConfig.MinVersion
		mergedConfig.MinVersion = &minVersion
	}

	if backendClientTLSConfig.MaxVersion != nil {
		maxVersion := *backendClientTLSConfig.MaxVersion
		mergedConfig.MaxVersion = &maxVersion
	}

	if len(backendClientTLSConfig.Ciphers) > 0 {
		mergedConfig.Ciphers = backendClientTLSConfig.Ciphers
	}

	if len(backendClientTLSConfig.ECDHCurves) > 0 {
		mergedConfig.ECDHCurves = backendClientTLSConfig.ECDHCurves
	}

	if len(backendClientTLSConfig.SignatureAlgorithms) > 0 {
		mergedConfig.SignatureAlgorithms = backendClientTLSConfig.SignatureAlgorithms
	}

	if backendClientTLSConfig.ALPNProtocols != nil {
		mergedConfig.ALPNProtocols = backendClientTLSConfig.ALPNProtocols
	}

	return mergedConfig
}

func (t *Translator) processServerValidationTLSSettings(
	backend *egv1a1.Backend,
	gwIR *ir.Xds,
	gtwCtx *GatewayContext,
) (*ir.TLSUpstreamConfig, error) {
	tlsConfig := &ir.TLSUpstreamConfig{
		InsecureSkipVerify:          ptr.Deref(backend.Spec.TLS.InsecureSkipVerify, false),
		AutoSNIFromEndpointHostname: ptr.Deref(backend.Spec.TLS.AutoSNIFromEndpointHostname, false),
	}

	if backend.Spec.TLS.SNI != nil {
		tlsConfig.SNI = new(string(*backend.Spec.TLS.SNI))
	}

	if !tlsConfig.InsecureSkipVerify {
		tlsConfig.UseSystemTrustStore = ptr.Deref(backend.Spec.TLS.WellKnownCACertificates, "") == gwapiv1.WellKnownCACertificatesSystem
		if tlsConfig.UseSystemTrustStore {
			name := fmt.Sprintf("%s/%s-ca", backend.Name, backend.Namespace)
			if !t.PerResourceSystemCASecret {
				name = ir.SystemTrustStoreSecretName
			}
			tlsConfig.CACertificate = &ir.TLSCACertificate{
				Name: name,
			}
		} else if len(backend.Spec.TLS.CACertificateRefs) > 0 {
			caName := fmt.Sprintf("%s/%s-ca", backend.Name, backend.Namespace)
			if digest := t.resolvedCADigest(gwIR, gtwCtx, egv1a1.KindBackend,
				backend.Namespace, backend.Name); digest != "" {
				tlsConfig.CACertificate = &ir.TLSCACertificate{Name: caName, Digest: digest}
				return tlsConfig, nil
			}

			caRefs := getObjectReferences(gwapiv1.Namespace(backend.Namespace), backend.Spec.TLS.CACertificateRefs)
			// Backend doesn't allow cross-namespace reference, so pass nil resources here.
			caCert, sds, err := t.getCaCertsFromCARefs(nil, caRefs, resource.ResourceMetadata{
				Name:      backend.Name,
				Namespace: backend.Namespace,
				Kind:      resource.KindBackendTLSPolicy,
				Group:     egv1a1.GroupName,
			})
			if err != nil {
				return nil, err
			}
			if len(caCert) > 0 {
				t.recordResolvedCA(gwIR, gtwCtx, egv1a1.KindBackend,
					backend.Namespace, backend.Name, caDigest(caCert))
			}
			tlsConfig.CACertificate = &ir.TLSCACertificate{
				Certificate: caCert,
				Name:        caName,
				SDS:         sds,
			}
		}
	}
	return tlsConfig, nil
}

func (t *Translator) processBackendTLSPolicy(
	backendRef gwapiv1.BackendObjectReference,
	backendNamespace string,
	parent gwapiv1.ParentReference,
	gwIR *ir.Xds,
	gtwCtx *GatewayContext,
) (*ir.TLSUpstreamConfig, error) {
	policy := t.getBackendTLSPolicy(backendRef, backendNamespace)
	if policy == nil {
		return nil, nil
	}

	validationTLSConfig, err := t.buildBTPServerValidationTLSConfig(policy, gwIR, gtwCtx)
	ancestorRefs := getAncestorRefs(policy)
	ancestorRefs = append(ancestorRefs, &parent)

	if err != nil {
		acceptedReason := gwapiv1.BackendTLSPolicyReasonNoValidCACertificate
		resolvedReason := gwapiv1.BackendTLSPolicyReasonInvalidCACertificateRef

		if errors.Is(err, ErrInvalidCACertificateKind) {
			// Accepted MUST remain NoValidCACertificate (per Gateway API conformance)
			resolvedReason = gwapiv1.BackendTLSPolicyReasonInvalidKind
		}

		status.SetConditionForPolicyAncestors(
			&policy.Status,
			ancestorRefs,
			t.GatewayControllerName,
			gwapiv1.PolicyConditionAccepted,
			metav1.ConditionFalse,
			acceptedReason,
			status.Error2ConditionMsg(err),
			policy.Generation,
		)

		status.SetConditionForPolicyAncestors(
			&policy.Status,
			ancestorRefs,
			t.GatewayControllerName,
			gwapiv1.BackendTLSPolicyConditionResolvedRefs,
			metav1.ConditionFalse,
			resolvedReason,
			status.Error2ConditionMsg(err),
			policy.Generation,
		)

		return nil, err
	}

	status.SetConditionForPolicyAncestors(&policy.Status,
		ancestorRefs,
		t.GatewayControllerName,
		gwapiv1.BackendTLSPolicyConditionResolvedRefs,
		metav1.ConditionTrue,
		gwapiv1.BackendTLSPolicyReasonResolvedRefs,
		"Resolved all the Object references.",
		policy.Generation,
	)
	status.SetAcceptedForPolicyAncestors(&policy.Status, ancestorRefs, t.GatewayControllerName, policy.Generation)
	return validationTLSConfig, nil
}

func (t *Translator) processClientTLSSettings(
	clientTLS *egv1a1.BackendTLSConfig,
	owner *ResourceMetadata,
) (*ir.TLSConfig, error) {
	tlsConfig := &ir.TLSConfig{}

	if len(clientTLS.Ciphers) > 0 {
		tlsConfig.Ciphers = clientTLS.Ciphers
	}
	if len(clientTLS.ECDHCurves) > 0 {
		tlsConfig.ECDHCurves = clientTLS.ECDHCurves
	}
	if len(clientTLS.SignatureAlgorithms) > 0 {
		tlsConfig.SignatureAlgorithms = clientTLS.SignatureAlgorithms
	}
	if clientTLS.MinVersion != nil {
		tlsConfig.MinVersion = new(ir.TLSVersion(*clientTLS.MinVersion))
	}
	if clientTLS.MaxVersion != nil {
		tlsConfig.MaxVersion = new(ir.TLSVersion(*clientTLS.MaxVersion))
	}
	// An empty list of ALPNProtocols means ALPN is disabled, while a nil value means it is not set.
	if clientTLS.ALPNProtocols != nil {
		tlsConfig.ALPNProtocols = make([]string, len(clientTLS.ALPNProtocols))
		for i := range clientTLS.ALPNProtocols {
			tlsConfig.ALPNProtocols[i] = string(clientTLS.ALPNProtocols[i])
		}
	}
	if ref := clientTLS.ClientCertificateRef; ref != nil {
		fromDefault := owner.Kind == egv1a1.KindEnvoyGateway
		if fromDefault {
			if err := validClientCertificateRef(ref); err != nil {
				return tlsConfig, err
			}
			if ref.Name == "" {
				return tlsConfig, fmt.Errorf("client certificate reference name must not be empty")
			}
			if owner.Namespace == "" {
				return tlsConfig, fmt.Errorf("controller namespace is required for the default EnvoyProxy client certificate reference")
			}
		}

		ns := NamespaceDerefOr(ref.Namespace, owner.Namespace)
		// cross-namespace Gateway.spec.tls.backend.clientCertificateRef is validated,
		// we don't need to check again here.
		if owner.Kind != resource.KindGateway && ns != owner.Namespace {
			return tlsConfig, fmt.Errorf("ClientCertificateRef Secret is not located in the same namespace as %s. Secret namespace: %s does not match %s namespace: %s", owner.Kind, ns, owner.Kind, owner.Namespace)
		}
		secret := t.GetSecret(ns, string(ref.Name))
		if secret == nil {
			if fromDefault {
				return tlsConfig, fmt.Errorf("failed to locate TLS secret for client auth: %s/%s specified in EnvoyGateway envoyProxy defaults", ns, ref.Name)
			}
			return tlsConfig, fmt.Errorf(
				"failed to locate TLS secret for client auth: %s specified in %s %s",
				types.NamespacedName{
					Namespace: owner.Namespace,
					Name:      string(ref.Name),
				}.String(),
				owner.Kind,
				types.NamespacedName{
					Namespace: owner.Namespace,
					Name:      owner.Name,
				}.String(),
			)
		}
		// Check if this is an SDS reference secret
		if secret.Type == egv1a1.SDSSecretType {
			if !t.SDSSecretRefEnabled {
				return tlsConfig, fmt.Errorf("SDS Secret reference is not enabled in EnvoyGateway configuration")
			}
			// For SDS reference secrets, extract the SDS secret name and URL from data
			s, downgraded, err := ir.NewSDSConfig(secret)
			if err != nil {
				return tlsConfig, fmt.Errorf("invalid SDS reference secret: %w", err)
			}
			if downgraded {
				t.Logger.Sugar().Warn("SDS reference secret has no tlsSettings for an https URL, falling back to http",
					"secret", types.NamespacedName{Namespace: secret.Namespace, Name: secret.Name},
				)
			}
			tlsConfig.ClientCertificates = []ir.TLSCertificate{
				{
					SDS: s,
				},
			}
		} else {
			cert := t.getTLSCertificateFromSecret(secret)
			if fromDefault {
				if err := cert.Validate(); err != nil {
					return tlsConfig, fmt.Errorf("invalid client TLS Secret %s/%s: %w", ns, ref.Name, err)
				}
			}
			tlsConfig.ClientCertificates = append(tlsConfig.ClientCertificates, cert)
		}
	}

	return tlsConfig, nil
}

// backendTLSPolicyKey identifies the backend, and optionally the section of it, that a
// BackendTLSPolicy targets. An empty SectionName means the policy targets the whole backend.
type backendTLSPolicyKey struct {
	Namespace   string
	Group       gwapiv1.Group
	Kind        gwapiv1.Kind
	Name        gwapiv1.ObjectName
	SectionName gwapiv1.SectionName
}

// BackendTLSPolicyIndex maps each backend (and section) targeted by a BackendTLSPolicy to the
// policy that applies to it, so a route's backendRef finds its policy without scanning them all.
type BackendTLSPolicyIndex map[backendTLSPolicyKey]*gwapiv1.BackendTLSPolicy

// BuildBackendTLSPolicyIndex indexes policies by every target they list. policies must already be
// in precedence order (oldest first): when several policies target the same backend and section,
// the first one wins.
func BuildBackendTLSPolicyIndex(policies []*gwapiv1.BackendTLSPolicy) BackendTLSPolicyIndex {
	idx := make(BackendTLSPolicyIndex, len(policies))
	for _, policy := range policies {
		for _, target := range policy.Spec.TargetRefs {
			key := backendTLSPolicyKey{
				Namespace:   policy.Namespace,
				Group:       target.Group,
				Kind:        target.Kind,
				Name:        target.Name,
				SectionName: ptr.Deref(target.SectionName, ""),
			}
			if _, ok := idx[key]; !ok {
				idx[key] = policy
			}
		}
	}
	return idx
}

func (t *Translator) getBackendTLSPolicy(
	backendRef gwapiv1.BackendObjectReference,
	backendNamespace string,
) *gwapiv1.BackendTLSPolicy {
	// SectionName is port number for EG Backend object
	target := t.getTargetBackendReference(backendRef, backendNamespace)
	key := backendTLSPolicyKey{
		Namespace: backendNamespace,
		Group:     target.Group,
		Kind:      target.Kind,
		Name:      target.Name,
	}
	// prefer policies that target this specific section over ones that target the whole backend
	if target.SectionName != nil {
		sectionKey := key
		sectionKey.SectionName = *target.SectionName
		if policy, ok := t.BackendTLSPolicyIndex[sectionKey]; ok {
			return policy
		}
	}
	return t.BackendTLSPolicyIndex[key]
}

func (t *Translator) buildBTPServerValidationTLSConfig(backendTLSPolicy *gwapiv1.BackendTLSPolicy, gwIR *ir.Xds, gtwCtx *GatewayContext) (*ir.TLSUpstreamConfig, error) {
	// Translate SubjectAltNames from gwapiv1a3 to ir
	subjectAltNames := make([]ir.SubjectAltName, 0, len(backendTLSPolicy.Spec.Validation.SubjectAltNames))
	for _, san := range backendTLSPolicy.Spec.Validation.SubjectAltNames {
		var subjectAltName ir.SubjectAltName
		switch san.Type {
		case gwapiv1.HostnameSubjectAltNameType:
			subjectAltName.Hostname = new(string(san.Hostname))
		case gwapiv1.URISubjectAltNameType:
			subjectAltName.URI = new(string(san.URI))
		default:
			continue // skip unknown types
		}
		subjectAltNames = append(subjectAltNames, subjectAltName)
	}

	validationTLSConfig := &ir.TLSUpstreamConfig{
		SNI:                 new(string(backendTLSPolicy.Spec.Validation.Hostname)),
		UseSystemTrustStore: ptr.Deref(backendTLSPolicy.Spec.Validation.WellKnownCACertificates, "") == gwapiv1.WellKnownCACertificatesSystem,
		SubjectAltNames:     subjectAltNames,
	}
	if validationTLSConfig.UseSystemTrustStore {
		name := fmt.Sprintf("%s/%s-ca", backendTLSPolicy.Name, backendTLSPolicy.Namespace)
		if !t.PerResourceSystemCASecret {
			name = ir.SystemTrustStoreSecretName
		}
		validationTLSConfig.CACertificate = &ir.TLSCACertificate{
			Name: name,
		}
		return validationTLSConfig, nil
	}

	// Skip re-reading and re-concatenating the refs for a policy already resolved during this
	// translation. This only short-circuits repeats of the same policy; bundles shared with
	// other policies are collapsed later, by digest, in shareCACertificate.
	caName := fmt.Sprintf("%s/%s-ca", backendTLSPolicy.Name, backendTLSPolicy.Namespace)
	if digest := t.resolvedCADigest(gwIR, gtwCtx, resource.KindBackendTLSPolicy,
		backendTLSPolicy.Namespace, backendTLSPolicy.Name); digest != "" {
		validationTLSConfig.CACertificate = &ir.TLSCACertificate{Name: caName, Digest: digest}
		return validationTLSConfig, nil
	}

	caRefs := getObjectReferences(gwapiv1.Namespace(backendTLSPolicy.Namespace), backendTLSPolicy.Spec.Validation.CACertificateRefs)
	// BackendTLSPolicy doesn't allow cross-namespace reference,
	// so pass nil resources here
	caCert, sds, err := t.getCaCertsFromCARefs(nil, caRefs, resource.ResourceMetadata{
		Group:     egv1a1.GroupName,
		Name:      backendTLSPolicy.Name,
		Namespace: backendTLSPolicy.Namespace,
		Kind:      resource.KindBackendTLSPolicy,
	})
	if err != nil {
		return nil, err
	}

	if len(caCert) > 0 {
		t.recordResolvedCA(gwIR, gtwCtx, resource.KindBackendTLSPolicy,
			backendTLSPolicy.Namespace, backendTLSPolicy.Name, caDigest(caCert))
	}

	validationTLSConfig.CACertificate = &ir.TLSCACertificate{
		Certificate: caCert,
		Name:        caName,
		SDS:         sds,
	}

	return validationTLSConfig, nil
}

func getObjectReferences(ns gwapiv1.Namespace, refs []gwapiv1.LocalObjectReference) []gwapiv1.ObjectReference {
	caRefs := make([]gwapiv1.ObjectReference, 0, len(refs))
	for _, caRef := range refs {
		caRefs = append(caRefs, gwapiv1.ObjectReference{
			Group:     caRef.Group,
			Kind:      caRef.Kind,
			Name:      caRef.Name,
			Namespace: new(ns),
		})
	}
	return caRefs
}

// getCaCertsFromCARefs retrieves CA certificates from the given CA refs. It supports ConfigMap, Secret, and ClusterTrustBundle kinds.
// TODO: move out of backendtlspolicy.go
func (t *Translator) getCaCertsFromCARefs(resources *resource.Resources, caCertificates []gwapiv1.ObjectReference, meta resource.ResourceMetadata,
) (caCert []byte, sds *ir.SDSConfig, err error) {
	ca := ""
	foundSupportedRef := false
	var foundSDSConfig *ir.SDSConfig
	for _, caRef := range caCertificates {
		kind := string(caRef.Kind)
		var caRefNs string

		if caRef.Namespace == nil {
			caRefNs = meta.Namespace
		} else {
			caRefNs = string(*caRef.Namespace)
		}
		if caRefNs != meta.Namespace && resources != nil {
			// check reference grant
			if !isCrossNamespaceReferencePermitted(
				crossNamespaceFrom{
					group:     meta.Group,
					kind:      meta.Kind,
					namespace: meta.Namespace,
				},
				crossNamespaceTo{
					group:     string(caRef.Group),
					kind:      kind,
					namespace: caRefNs,
					name:      string(caRef.Name),
				},
				resources.ReferenceGrants,
			) {
				return nil, nil, fmt.Errorf("%w for caCertificateRef %s/%s (kind: %s, namespace: %s)", ErrRefNotPermitted, caRef.Group, caRef.Name, kind, caRefNs)
			}
		}

		switch kind {
		case resource.KindConfigMap:
			foundSupportedRef = true
			cm := t.GetConfigMap(caRefNs, string(caRef.Name))
			if cm != nil {
				if crt, dataOk := getFirstMatchOrFirstFromData(cm.Data, CACertKey, TLSCertKey); dataOk {
					if ca != "" {
						ca += "\n"
					}
					ca += crt
				} else {
					return nil, nil, fmt.Errorf("no ca found in configmap %s", cm.Name)
				}
			} else {
				return nil, nil, fmt.Errorf("configmap %s not found in namespace %s", caRef.Name, caRefNs)
			}
		case resource.KindSecret:
			foundSupportedRef = true
			secret := t.GetSecret(caRefNs, string(caRef.Name))
			if secret != nil {
				// Check if this is an SDS reference secret
				if secret.Type == egv1a1.SDSSecretType {
					if !t.SDSSecretRefEnabled {
						return nil, nil, fmt.Errorf("SDS Secret reference is not enabled in EnvoyGateway configuration")
					}
					if foundSDSConfig != nil {
						return nil, nil, fmt.Errorf("multiple SDS reference secrets are not supported")
					}
					// For SDS reference secrets, extract the SDS secret name and URL from data
					var downgraded bool
					foundSDSConfig, downgraded, err = ir.NewSDSConfig(secret)
					if err != nil {
						return nil, nil, fmt.Errorf("invalid SDS reference secret %s: %w", secret.Name, err)
					}
					if downgraded {
						t.Logger.Sugar().Warn("SDS reference secret has no tlsSettings for an https URL, falling back to http",
							"secret", types.NamespacedName{Namespace: secret.Namespace, Name: secret.Name},
						)
					}
					continue
				}
				// Regular secret processing
				if crt, dataOk := getFirstMatchOrFirstFromData(secret.Data, CACertKey, TLSCertKey); dataOk {
					if ca != "" {
						ca += "\n"
					}
					ca += string(crt)
				} else {
					return nil, nil, fmt.Errorf("no ca found in secret %s", secret.Name)
				}
			} else {
				return nil, nil, fmt.Errorf("secret %s not found in namespace %s", caRef.Name, caRefNs)
			}
		case resource.KindClusterTrustBundle:
			foundSupportedRef = true
			ctb := t.GetClusterTrustBundle(string(caRef.Name))
			if ctb != nil {
				if ca != "" {
					ca += "\n"
				}
				ca += ctb.Spec.TrustBundle
			} else {
				return nil, nil, fmt.Errorf("cluster trust bundle %s not found", caRef.Name)
			}
		}
	}

	// Validate that SDS is not mixed with regular certificates
	if foundSDSConfig != nil && ca != "" {
		return nil, nil, fmt.Errorf("cannot mix SDS reference secrets with other CA certificate types")
	}

	// Return SDS config if found
	if foundSDSConfig != nil {
		return nil, foundSDSConfig, nil
	}

	// Return regular certificates if found
	if ca == "" {
		if !foundSupportedRef {
			return nil, nil, fmt.Errorf("%w in caCertificateRefs", ErrInvalidCACertificateKind)
		}
		return nil, nil, ErrNoValidCACertificate
	}
	return []byte(ca), nil, nil
}

// caDigest content-addresses a CA bundle, so that policies trusting the same CA share one
// entry regardless of which Secret or ConfigMap they read it from.
func caDigest(bundle []byte) string {
	sum := sha256.Sum256(bundle)
	return "sha256-" + hex.EncodeToString(sum[:])
}

// resolvedCAKeyFor identifies a resource whose CA has been resolved during this translation.
func (t *Translator) resolvedCAKeyFor(gtwCtx *GatewayContext, kind, namespace, name string) ResolvedCAKey {
	return ResolvedCAKey{
		GatewayIRKey: t.getIRKey(gtwCtx.Gateway),
		Kind:         kind,
		Namespace:    namespace,
		Name:         name,
	}
}

// resolvedCADigest returns the digest a resource's CA resolved to earlier in this translation,
// but only once that bundle has been registered — a destination rejected before registration
// leaves nothing to reuse.
func (t *Translator) resolvedCADigest(gwIR *ir.Xds, gtwCtx *GatewayContext, kind, namespace, name string) string {
	if gwIR == nil || gtwCtx == nil {
		return ""
	}
	digest := t.ResolvedCAMap[t.resolvedCAKeyFor(gtwCtx, kind, namespace, name)]
	if digest == "" {
		return ""
	}
	if _, ok := t.CACertificateMap[CACertificateKey{GatewayIRKey: t.getIRKey(gtwCtx.Gateway), Digest: digest}]; !ok {
		return ""
	}
	return digest
}

// recordResolvedCA remembers the bundle a resource's CA resolved to, so its other destinations
// can skip re-reading the refs.
func (t *Translator) recordResolvedCA(gwIR *ir.Xds, gtwCtx *GatewayContext, kind, namespace, name, digest string) {
	if gwIR == nil || gtwCtx == nil {
		return
	}
	if t.ResolvedCAMap == nil {
		t.ResolvedCAMap = make(map[ResolvedCAKey]string)
	}
	t.ResolvedCAMap[t.resolvedCAKeyFor(gtwCtx, kind, namespace, name)] = digest
}

// shareCACertificate moves cert's bytes into gwIR.CACertificates, one entry per distinct
// bundle, and returns a reference in their place. The reference keeps cert's own Name, so the
// xDS secret name is unchanged. Without a gateway to share against, cert comes back untouched
// and stays self-contained.
func (t *Translator) shareCACertificate(gwIR *ir.Xds, gtwCtx *GatewayContext, cert *ir.TLSCACertificate) *ir.TLSCACertificate {
	if gwIR == nil || gtwCtx == nil || cert == nil || len(cert.Certificate) == 0 {
		return cert
	}
	entry := t.caEntryFor(gwIR, t.getIRKey(gtwCtx.Gateway), cert.Certificate)
	return &ir.TLSCACertificate{Name: cert.Name, Digest: entry.Digest, SDS: cert.SDS}
}

// caEntryFor returns the gwIR entry holding bundle, adding it when this is the first sight of
// that content.
func (t *Translator) caEntryFor(gwIR *ir.Xds, gwIRKey string, bundle []byte) *ir.CACertificateEntry {
	if t.CACertificateMap == nil {
		t.CACertificateMap = make(map[CACertificateKey]*ir.CACertificateEntry)
	}
	key := CACertificateKey{GatewayIRKey: gwIRKey, Digest: caDigest(bundle)}
	entry, ok := t.CACertificateMap[key]
	if !ok {
		entry = &ir.CACertificateEntry{Digest: key.Digest, Certificate: bundle}
		t.CACertificateMap[key] = entry
		gwIR.CACertificates = append(gwIR.CACertificates, entry)
	}
	return entry
}

// shareClientCertificates moves the bytes of certs into gwIR.ClientCertificates, one entry per
// Secret, and returns name-only references in their place. The EnvoyProxy client certificate
// applies to every TLS backend, so without this each destination would carry its own copy.
// SDS and extension certificates carry no bytes and are returned as they are.
func (t *Translator) shareClientCertificates(gwIR *ir.Xds, gtwCtx *GatewayContext, certs []ir.TLSCertificate) []ir.TLSCertificate {
	if gwIR == nil || gtwCtx == nil || len(certs) == 0 {
		return certs
	}
	gwIRKey := t.getIRKey(gtwCtx.Gateway)
	// Build a new slice: certs may belong to a config shared with other destinations.
	shared := make([]ir.TLSCertificate, len(certs))
	for i := range certs {
		cert := certs[i]
		if cert.SDS != nil || cert.ExtensionRef != nil || len(cert.Certificate) == 0 {
			shared[i] = cert
			continue
		}
		if t.ClientCertificateMap == nil {
			t.ClientCertificateMap = make(map[ClientCertificateKey]*ir.TLSCertificate)
		}
		key := ClientCertificateKey{GatewayIRKey: gwIRKey, Name: cert.Name}
		if _, ok := t.ClientCertificateMap[key]; !ok {
			entry := cert
			t.ClientCertificateMap[key] = &entry
			gwIR.ClientCertificates = append(gwIR.ClientCertificates, &entry)
		}
		shared[i] = ir.TLSCertificate{Name: cert.Name}
	}
	return shared
}

func getAncestorRefs(policy *gwapiv1.BackendTLSPolicy) []*gwapiv1.ParentReference {
	ret := make([]*gwapiv1.ParentReference, len(policy.Status.Ancestors))
	for i, ancestor := range policy.Status.Ancestors {
		ret[i] = &ancestor.AncestorRef
	}
	return ret
}
