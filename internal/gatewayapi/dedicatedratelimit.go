// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation/field"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/validation"
)

const (
	// dedicatedRateLimitPort is the gRPC port of a dedicated rate limit service.
	dedicatedRateLimitPort = 8081

	// msgDedicatedRateLimitDisabled is the warning for dedicated rate limit settings on a
	// Gateway's EnvoyProxy while the feature is disabled.
	msgDedicatedRateLimitDisabled = "%s ignored because extensionApis.enableDedicatedRateLimit is disabled in the EnvoyGateway configuration"
	// msgDedicatedRateLimitGatewayClass is the warning for dedicated rate limit settings on an
	// EnvoyProxy referenced by a GatewayClass.
	msgDedicatedRateLimitGatewayClass = "%s ignored on an EnvoyProxy referenced by a GatewayClass; dedicated rate limit services are configured on a Gateway's own EnvoyProxy"
)

// envoyGatewayOwnedSecrets are the Secrets in the controller namespace that Envoy Gateway owns or
// requires. A dedicated rate limit service never accepts them as a Redis client certificate, even
// with a ReferenceGrant.
var envoyGatewayOwnedSecrets = []string{
	"envoy-gateway",
	envoyTLSSecretName,
	"envoy-rate-limit",
	scope.CASecretName,
	"envoy-oidc-hmac",
}

// dedicatedRateLimit is the resolved dedicated rate limit service of a Gateway.
type dedicatedRateLimit struct {
	id scope.Identity
	// namespace is the namespace the RLS runs in.
	namespace string
	// envoyProxy is the Gateway's own, unmerged EnvoyProxy that configures the RLS.
	envoyProxy  *egv1a1.EnvoyProxy
	config      *egv1a1.RateLimit
	traffic     *ir.ClusterTrafficFeatures
	timeout     *metav1.Duration
	credentials []*ir.RateLimitCredential
	// credentialErrors describe the credentials that can't be used, without credential values.
	credentialErrors []string
	credentialVer    string
	clientCert       *ir.TLSCertificate
	caCert           []byte
	// certificateError is set when no proxy client certificate can be issued.
	certificateError error
	// caVersion identifies the version of the RLS CA Secret.
	caVersion string
}

// dedicatedRateLimitFieldsSet returns the dedicated rate limit fields set on spec.
func dedicatedRateLimitFieldsSet(spec *egv1a1.EnvoyProxySpec) []string {
	if spec == nil || spec.RateLimit == nil {
		return nil
	}
	return []string{"spec.rateLimit"}
}

// withoutDedicatedRateLimit returns ep without its dedicated rate limit fields, copying it only
// when it has any. They are never inherited through mergeType and never reach the proxy
// infrastructure.
func withoutDedicatedRateLimit(ep *egv1a1.EnvoyProxy) *egv1a1.EnvoyProxy {
	if ep == nil || len(dedicatedRateLimitFieldsSet(&ep.Spec)) == 0 {
		return ep
	}
	out := ep.DeepCopy()
	out.Spec.RateLimit = nil
	return out
}

// dedicatedRateLimitWarnings returns the warnings about the dedicated rate limit settings of ep.
// gatewayLevel is true for an EnvoyProxy referenced by a Gateway, false for one referenced by a
// GatewayClass.
func (t *Translator) dedicatedRateLimitWarnings(ep *egv1a1.EnvoyProxy, gatewayLevel bool) []string {
	fields := dedicatedRateLimitFieldsSet(&ep.Spec)
	if len(fields) == 0 {
		return nil
	}
	switch {
	case !gatewayLevel:
		return []string{fmt.Sprintf(msgDedicatedRateLimitGatewayClass, joinFields(fields))}
	case !t.DedicatedRateLimitEnabled:
		return []string{fmt.Sprintf(msgDedicatedRateLimitDisabled, joinFields(fields))}
	}

	rl := ep.Spec.RateLimit
	var named []string
	if rl.Deployment != nil && rl.Deployment.Name != nil {
		named = append(named, "spec.rateLimit.deployment.name")
	}
	if rl.HPA != nil && rl.HPA.Name != nil {
		named = append(named, "spec.rateLimit.hpa.name")
	}
	if rl.PDB != nil && rl.PDB.Name != nil {
		named = append(named, "spec.rateLimit.pdb.name")
	}
	if len(named) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%s ignored because dedicated rate limit resource names are generated", joinFields(named))}
}

func joinFields(fields []string) string {
	if len(fields) == 1 {
		return fields[0] + " is"
	}
	return strings.Join(fields, ", ") + " are"
}

// resolveDedicatedRateLimit resolves the dedicated rate limit service of gCtx from the Gateway's
// own, unmerged EnvoyProxy. It returns an error when the Gateway must not be accepted: when its
// dedicated rate limit settings are invalid, or the infrastructure can't provision them.
// Credential and certificate failures don't reject the Gateway; they are reported in the
// RateLimitReady condition.
func (t *Translator) resolveDedicatedRateLimit(gCtx *GatewayContext, resources *resource.Resources) error {
	gCtx.dedicatedRateLimit = nil
	if !t.DedicatedRateLimitEnabled || !gCtx.envoyProxyFromGateway || gCtx.gatewayEnvoyProxy == nil {
		return nil
	}
	ep := gCtx.gatewayEnvoyProxy
	if ep.Spec.RateLimit == nil {
		return nil
	}
	rl := &ep.Spec.RateLimit.RateLimit
	if !t.DedicatedRateLimitSupported {
		return errors.New("dedicated rate limit services (EnvoyProxy spec.rateLimit) are only supported with the built-in Kubernetes infrastructure")
	}

	if err := validation.ValidateRateLimitBackend(rl); err != nil {
		return fmt.Errorf("invalid spec.rateLimit: %w", err)
	}
	fldPath := field.NewPath("spec", "rateLimit", "serviceSettings")
	if err := config.ValidateRateLimitServiceSettings(fldPath, rl.ServiceSettings); err != nil {
		return fmt.Errorf("invalid spec.rateLimit.serviceSettings: %w", err)
	}
	var timeout *metav1.Duration
	if rl.Timeout != nil {
		d, err := time.ParseDuration(string(*rl.Timeout))
		if err != nil {
			return fmt.Errorf("invalid spec.rateLimit.timeout: %w", err)
		}
		timeout = &metav1.Duration{Duration: d}
	}
	var traffic *ir.ClusterTrafficFeatures
	if rl.ServiceSettings != nil {
		tf, err := translateExtServiceBackendSettings(&egv1a1.BackendSettings{ClusterSettings: *rl.ServiceSettings})
		if err != nil {
			return fmt.Errorf("invalid spec.rateLimit.serviceSettings: %w", err)
		}
		traffic = tf.ClusterFeatures()
	}

	id := scope.Gateway(types.NamespacedName{Namespace: gCtx.Namespace, Name: gCtx.Name})
	d := &dedicatedRateLimit{
		id:         id,
		namespace:  t.dedicatedRateLimitNamespace(gCtx),
		envoyProxy: ep,
		config:     rl,
		traffic:    traffic,
		timeout:    timeout,
	}
	t.resolveDedicatedRateLimitCredentials(d, resources)
	t.resolveDedicatedRateLimitCertificate(d)
	gCtx.dedicatedRateLimit = d
	return nil
}

// dedicatedRateLimitNamespace returns the namespace of the Gateway's proxies, where its dedicated
// rate limit service runs.
func (t *Translator) dedicatedRateLimitNamespace(gCtx *GatewayContext) string {
	if t.GatewayNamespaceMode {
		return gCtx.Namespace
	}
	return t.ControllerNamespace
}

// resolveDedicatedRateLimitCredentials resolves the Redis Secret references of d. They must be in
// the EnvoyProxy's namespace; in the default mode only, a TLS certificateRef may also name a
// Secret in the controller namespace that a ReferenceGrant there allows.
func (t *Translator) resolveDedicatedRateLimitCredentials(d *dedicatedRateLimit, resources *resource.Resources) {
	epNamespace := d.envoyProxy.Namespace
	redis := d.config.Backend.Redis

	if redis.URLRef != nil && redis.URLRef.SecretKeyRef != nil {
		ref := redis.URLRef.SecretKeyRef
		cred := &ir.RateLimitCredential{
			Purpose:         ir.RateLimitCredentialRedisURL,
			SecretNamespace: epNamespace,
			SecretName:      ref.Name,
			Keys:            []string{ref.Key},
		}
		secret := t.GetSecret(epNamespace, ref.Name)
		switch {
		case secret == nil:
			d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("spec.rateLimit.backend.redis.urlRef: Secret %s/%s does not exist", epNamespace, ref.Name))
		case len(secret.Data[ref.Key]) == 0:
			d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("spec.rateLimit.backend.redis.urlRef: Secret %s/%s has no key %q", epNamespace, ref.Name, ref.Key))
		default:
			cred.Valid = true
		}
		d.credentials = append(d.credentials, cred)
		d.addCredentialVersion(cred, secret)
	}

	if redis.TLS != nil && redis.TLS.CertificateRef != nil {
		ref := redis.TLS.CertificateRef
		ns := epNamespace
		if ref.Namespace != nil && *ref.Namespace != "" {
			ns = string(*ref.Namespace)
		}
		cred := &ir.RateLimitCredential{
			Purpose:         ir.RateLimitCredentialRedisTLS,
			SecretNamespace: ns,
			SecretName:      string(ref.Name),
			Keys:            []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey},
		}
		const fld = "spec.rateLimit.backend.redis.tls.certificateRef"
		var secret *corev1.Secret
		switch {
		case (ref.Group != nil && *ref.Group != "") || (ref.Kind != nil && *ref.Kind != resource.KindSecret):
			d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("%s: only a core Secret is supported", fld))
		case ns != epNamespace && (t.GatewayNamespaceMode || ns != t.ControllerNamespace):
			d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("%s: Secret %s/%s must be in the EnvoyProxy namespace %s", fld, ns, ref.Name, epNamespace))
		case ns != epNamespace && t.isEnvoyGatewayOwnedSecret(ns, string(ref.Name)):
			d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("%s: Secret %s/%s is owned by Envoy Gateway and cannot be referenced", fld, ns, ref.Name))
		case ns != epNamespace && !isCrossNamespaceReferencePermitted(
			crossNamespaceFrom{group: egv1a1.GroupName, kind: egv1a1.KindEnvoyProxy, namespace: epNamespace},
			crossNamespaceTo{group: "", kind: resource.KindSecret, namespace: ns, name: string(ref.Name)},
			resources.ReferenceGrants):
			d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("%s: reference to Secret %s/%s is not permitted by any ReferenceGrant", fld, ns, ref.Name))
		default:
			secret = t.GetSecret(ns, string(ref.Name))
			switch {
			case secret == nil:
				d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("%s: Secret %s/%s does not exist", fld, ns, ref.Name))
			case len(secret.Data[corev1.TLSCertKey]) == 0 || len(secret.Data[corev1.TLSPrivateKeyKey]) == 0:
				d.credentialErrors = append(d.credentialErrors, fmt.Sprintf("%s: Secret %s/%s must have the keys %s and %s", fld, ns, ref.Name, corev1.TLSCertKey, corev1.TLSPrivateKeyKey))
			default:
				cred.Valid = true
			}
		}
		d.credentials = append(d.credentials, cred)
		d.addCredentialVersion(cred, secret)
	}
	if len(d.credentials) > 0 {
		// A change-detection fingerprint of non-secret data, not a security digest, so a
		// non-cryptographic hash is sufficient.
		h := fnv.New64a()
		_, _ = h.Write([]byte(d.credentialVer))
		d.credentialVer = fmt.Sprintf("%016x", h.Sum64())
	}
}

// addCredentialVersion appends the non-secret version data of cred to the credential version: its
// purpose, resolved namespace and name, selected keys, the version of the source Secret, and
// whether it is valid.
//
// For the Redis TLS credential, the Secret version is a digest of the public certificate only:
// rotating the key always replaces the certificate, and metadata-only updates of the Secret do not
// roll the RLS. For the Redis URL, which embeds the Redis password, it is the Secret UID and
// resourceVersion, so no value derived from the password is ever exposed.
func (d *dedicatedRateLimit) addCredentialVersion(cred *ir.RateLimitCredential, secret *corev1.Secret) {
	var source string
	if secret != nil {
		if cred.Purpose == ir.RateLimitCredentialRedisTLS {
			sum := sha256.Sum256(secret.Data[corev1.TLSCertKey])
			source = hex.EncodeToString(sum[:])
		} else {
			source = string(secret.UID) + "/" + secret.ResourceVersion
		}
	}
	keys := slices.Clone(cred.Keys)
	slices.Sort(keys)
	// Length-prefixed fields keep the encoding unambiguous.
	for _, v := range []string{string(cred.Purpose), cred.SecretNamespace, cred.SecretName, strings.Join(keys, ","), source, fmt.Sprint(cred.Valid)} {
		d.credentialVer += fmt.Sprintf("%d:%s;", len(v), v)
	}
}

// isEnvoyGatewayOwnedSecret reports whether the Secret ns/name is one Envoy Gateway owns or requires.
func (t *Translator) isEnvoyGatewayOwnedSecret(ns, name string) bool {
	if ns != t.ControllerNamespace {
		return false
	}
	if slices.Contains(envoyGatewayOwnedSecrets, name) || strings.HasPrefix(name, scope.SharedName) {
		return true
	}
	if secret := t.GetSecret(ns, name); secret != nil {
		if secret.Labels[scope.LabelScope] != "" || secret.Labels["control-plane"] == "envoy-gateway" ||
			secret.Labels["app.kubernetes.io/managed-by"] == "envoy-gateway" {
			return true
		}
	}
	return false
}

// resolveDedicatedRateLimitCertificate issues, or reuses, the client certificate the Gateway's
// proxies present to its dedicated rate limit service.
func (t *Translator) resolveDedicatedRateLimitCertificate(d *dedicatedRateLimit) {
	secret := t.GetSecret(t.ControllerNamespace, scope.CASecretName)
	if secret == nil {
		d.certificateError = fmt.Errorf("RLS CA Secret %s/%s not found", t.ControllerNamespace, scope.CASecretName)
		return
	}
	// A digest of the CA Secret content. The key is a high-entropy secret, so its digest reveals
	// nothing usable.
	sum := sha256.Sum256(append(append([]byte{}, secret.Data[corev1.TLSCertKey]...), secret.Data[corev1.TLSPrivateKeyKey]...))
	d.caVersion = hex.EncodeToString(sum[:8])
	now := time.Now()
	ca, err := crypto.ParseCA(secret.Data[corev1.TLSCertKey], secret.Data[corev1.TLSPrivateKeyKey], now)
	if err != nil {
		d.certificateError = fmt.Errorf("RLS CA Secret %s/%s is invalid: %w", t.ControllerNamespace, scope.CASecretName, err)
		return
	}
	host := d.id.ServiceFQDN(d.namespace, t.DNSDomain)
	certPEM, keyPEM, err := t.RateLimitClientCerts.get(d.id, ca, host, now)
	if err != nil {
		d.certificateError = fmt.Errorf("failed to issue the rate limit client certificate: %w", err)
		return
	}
	d.caCert = ca.CertPEM
	d.clientCert = &ir.TLSCertificate{
		Name:        "ratelimit-client/" + d.id.Gateway.String(),
		Certificate: certPEM,
		PrivateKey:  keyPEM,
	}
}

// cacheReq returns the request for a proxy client certificate whose only DNS SAN is host, the
// Gateway identity.
func cacheReq(host string) *crypto.LeafRequest {
	return &crypto.LeafRequest{
		CommonName:  host,
		DNSNames:    []string{host},
		ExtKeyUsage: x509.ExtKeyUsageClientAuth,
		Lifetime:    crypto.DefaultCertificateLifetime * 24 * time.Hour,
	}
}

// RateLimitClientCertCache holds the client certificates that proxies present to dedicated rate
// limit services, issued by this controller replica. They are kept in memory only: a restart
// issues new ones, which are delivered over SDS without restarting proxies.
type RateLimitClientCertCache struct {
	mu    sync.Mutex
	certs map[scope.Identity]rateLimitClientCert
}

type rateLimitClientCert struct {
	certPEM, keyPEM []byte
}

// NewRateLimitClientCertCache returns an empty RateLimitClientCertCache.
func NewRateLimitClientCertCache() *RateLimitClientCertCache {
	return &RateLimitClientCertCache{certs: map[scope.Identity]rateLimitClientCert{}}
}

// get returns a client certificate for id with host as its only DNS SAN, issued by ca, reusing
// the cached one while it is still valid and matches.
func (c *RateLimitClientCertCache) get(id scope.Identity, ca *crypto.CA, host string, now time.Time) ([]byte, []byte, error) {
	req := cacheReq(host)
	if c == nil {
		return ca.Issue(req, now)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cached, ok := c.certs[id]; ok && ca.LeafMatches(cached.certPEM, cached.keyPEM, req, now) {
		return cached.certPEM, cached.keyPEM, nil
	}
	certPEM, keyPEM, err := ca.Issue(req, now)
	if err != nil {
		return nil, nil, err
	}
	c.certs[id] = rateLimitClientCert{certPEM: certPEM, keyPEM: keyPEM}
	return certPEM, keyPEM, nil
}

// buildDedicatedRateLimitIR fills in the dedicated rate limit service of the Gateway, if any, in
// its xDS and infrastructure IR.
func (t *Translator) buildDedicatedRateLimitIR(gateway *GatewayContext, xdsIR *ir.Xds, infraIR *ir.Infra) {
	d := gateway.dedicatedRateLimit
	if d == nil {
		return
	}
	xdsIR.DedicatedRateLimit = &ir.DedicatedRateLimitService{
		NodeID:            d.id.NodeID(),
		Host:              d.id.ServiceFQDN(d.namespace, t.DNSDomain),
		Port:              dedicatedRateLimitPort,
		Timeout:           d.timeout,
		FailClosed:        d.config.FailClosed,
		Traffic:           d.traffic,
		ClientCertificate: d.clientCert,
		CACertificate:     d.caCert,
	}

	rli := &ir.RateLimitInfra{
		GatewayNamespace:    gateway.Namespace,
		GatewayName:         gateway.Name,
		Namespace:           d.namespace,
		EnvoyProxyNamespace: d.envoyProxy.Namespace,
		Config:              d.config,
		Credentials:         d.credentials,
		CredentialVersion:   d.credentialVer,
		CAVersion:           d.caVersion,
	}
	if rl := d.envoyProxy.Spec.RateLimit; rl != nil {
		rli.Deployment = rl.Deployment
		rli.HPA = rl.HPA
		rli.PDB = rl.PDB
	}
	if t.GatewayNamespaceMode {
		rli.OwnerReference = &ir.ResourceMetadata{Kind: resource.KindGateway, Name: gateway.Name}
	}
	infraIR.RateLimit = rli
}

// setDedicatedRateLimitCondition sets the RateLimitReady condition of a Gateway with a dedicated
// rate limit service to the failures known at translation time, or to PendingObservation until
// the infrastructure state is observed. It removes the condition from other Gateways.
func setDedicatedRateLimitCondition(gateway *GatewayContext) {
	d := gateway.dedicatedRateLimit
	if d == nil {
		removeGatewayCondition(gateway.Gateway, scope.ConditionRateLimitReady)
		return
	}
	condStatus, reason, msg := metav1.ConditionUnknown, scope.ReasonPendingObservation,
		fmt.Sprintf("Waiting for the dedicated rate limit service %s/%s to be observed.", d.namespace, d.id.ResourceName())
	switch {
	case len(d.credentialErrors) > 0:
		condStatus, reason, msg = metav1.ConditionFalse, scope.ReasonInvalidCredentials, strings.Join(d.credentialErrors, "; ")
	case d.certificateError != nil:
		condStatus, reason, msg = metav1.ConditionFalse, scope.ReasonCertificateUnavailable, d.certificateError.Error()
	}
	setGatewayCondition(gateway.Gateway, scope.ConditionRateLimitReady, condStatus, reason, msg)
}

func setGatewayCondition(gw *gwapiv1.Gateway, condType string, condStatus metav1.ConditionStatus, reason, msg string) {
	cond := metav1.Condition{
		Type:               condType,
		Status:             condStatus,
		Reason:             reason,
		Message:            msg,
		ObservedGeneration: gw.Generation,
		LastTransitionTime: metav1.NewTime(time.Now()),
	}
	for i := range gw.Status.Conditions {
		existing := &gw.Status.Conditions[i]
		if existing.Type != condType {
			continue
		}
		if existing.Status == condStatus {
			cond.LastTransitionTime = existing.LastTransitionTime
		}
		*existing = cond
		return
	}
	gw.Status.Conditions = append(gw.Status.Conditions, cond)
}

func removeGatewayCondition(gw *gwapiv1.Gateway, condType string) {
	gw.Status.Conditions = slices.DeleteFunc(gw.Status.Conditions, func(c metav1.Condition) bool {
		return c.Type == condType
	})
}

// globalRateLimitAvailable reports whether the proxies of x have a rate limit service for global
// rate limiting: their dedicated one, or the shared one.
func (t *Translator) globalRateLimitAvailable(x *ir.Xds) bool {
	return t.GlobalRateLimitEnabled || (x != nil && x.DedicatedRateLimit != nil)
}

// errGlobalRateLimitUnavailable is returned for global rate limits on a Gateway without any rate
// limit service.
var errGlobalRateLimitUnavailable = errors.New("enable Ratelimit in the EnvoyGateway config, or configure a dedicated rate limit service on the Gateway's EnvoyProxy, to configure global rateLimit")

// hasGlobalRateLimit reports whether tf has global rate limit rules.
func hasGlobalRateLimit(tf *ir.TrafficFeatures) bool {
	return tf != nil && tf.RateLimit != nil && tf.RateLimit.Global != nil
}

const (
	// PolicyConditionSharedRateLimitCrossScope is set on a BackendTrafficPolicy whose shared
	// global rate limit rules apply to targets that use more than one rate limit service.
	PolicyConditionSharedRateLimitCrossScope gwapiv1.PolicyConditionType = "SharedRateLimitCrossScope"
	// PolicyReasonMultipleRLSScopes is the reason of PolicyConditionSharedRateLimitCrossScope.
	PolicyReasonMultipleRLSScopes gwapiv1.PolicyConditionReason = "MultipleRLSScopes"
)

// setSharedRateLimitCrossScopeConditions reports the BackendTrafficPolicies whose shared global
// rate limit rules apply to targets on more than one rate limit service. Each rate limit service
// keeps its own bucket for such a rule, so the limit is enforced separately by each of them.
func (t *Translator) setSharedRateLimitCrossScopeConditions(policies []*egv1a1.BackendTrafficPolicy, xdsIR resource.XdsIRMap) {
	scopes := map[types.NamespacedName]map[string]struct{}{}
	for _, x := range xdsIR {
		if x == nil || !t.globalRateLimitAvailable(x) {
			continue
		}
		rls := "the shared rate limit service"
		if x.DedicatedRateLimit != nil {
			if id, ok := scope.ParseNodeID(x.DedicatedRateLimit.NodeID); ok {
				rls = "the dedicated rate limit service of Gateway " + id.Gateway.String()
			}
		}
		for _, l := range x.HTTP {
			for _, r := range l.Routes {
				if r.Traffic == nil || r.Traffic.RateLimit == nil || r.Traffic.RateLimit.Global == nil {
					continue
				}
				for _, rule := range r.Traffic.RateLimit.Global.Rules {
					if rule == nil || rule.Shared == nil || !*rule.Shared {
						continue
					}
					// Rule names are <policy-ns>/<policy-name>/rule/<rule-index>.
					parts := strings.SplitN(rule.Name, "/", 3)
					if len(parts) < 3 {
						continue
					}
					key := types.NamespacedName{Namespace: parts[0], Name: parts[1]}
					if scopes[key] == nil {
						scopes[key] = map[string]struct{}{}
					}
					scopes[key][rls] = struct{}{}
				}
			}
		}
	}

	for _, policy := range policies {
		ancestors := make([]*gwapiv1.ParentReference, 0, len(policy.Status.Ancestors))
		for i := range policy.Status.Ancestors {
			if string(policy.Status.Ancestors[i].ControllerName) == t.GatewayControllerName {
				ancestors = append(ancestors, &policy.Status.Ancestors[i].AncestorRef)
			}
		}
		rls := scopes[types.NamespacedName{Namespace: policy.Namespace, Name: policy.Name}]
		if len(rls) < 2 {
			for i := range policy.Status.Ancestors {
				policy.Status.Ancestors[i].Conditions = slices.DeleteFunc(policy.Status.Ancestors[i].Conditions, func(c metav1.Condition) bool {
					return c.Type == string(PolicyConditionSharedRateLimitCrossScope)
				})
			}
			continue
		}
		names := make([]string, 0, len(rls))
		for name := range rls {
			names = append(names, name)
		}
		slices.Sort(names)
		msg := fmt.Sprintf("Shared rate limit rules apply to targets on %d rate limit services (%s); each enforces the limit separately.",
			len(names), strings.Join(names, ", "))
		status.SetConditionForPolicyAncestors(&policy.Status, ancestors, t.GatewayControllerName,
			PolicyConditionSharedRateLimitCrossScope, metav1.ConditionTrue, PolicyReasonMultipleRLSScopes, msg, policy.Generation)
	}
}
