// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"crypto/tls"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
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
	msgDedicatedRateLimitDisabled = "spec.rateLimit is ignored because extensionApis.enableDedicatedRateLimit is disabled in the EnvoyGateway configuration"
	// msgDedicatedRateLimitGatewayClass is the warning for dedicated rate limit settings on an
	// EnvoyProxy referenced by a GatewayClass.
	msgDedicatedRateLimitGatewayClass = "spec.rateLimit is ignored on an EnvoyProxy referenced by a GatewayClass; dedicated rate limit services are configured on a Gateway's own EnvoyProxy"
)

// dedicatedRateLimit is the resolved dedicated rate limit service of a Gateway.
type dedicatedRateLimit struct {
	id scope.Identity
	// namespace is the namespace the RLS runs in.
	namespace string
	// settings is spec.rateLimit of the Gateway's own, unmerged EnvoyProxy.
	settings    *egv1a1.EnvoyProxyRateLimit
	traffic     *ir.ClusterTrafficFeatures
	timeout     *metav1.Duration
	credentials []*ir.RateLimitCredential
	clientCert  *ir.TLSCertificate
	caCert      []byte
	// caVersion identifies the version of the RLS CA Secret.
	caVersion          string
	proxyClientVersion string
	serverVersion      string
}

// hasDedicatedRateLimit reports whether spec configures a dedicated rate limit service.
func hasDedicatedRateLimit(spec *egv1a1.EnvoyProxySpec) bool {
	return spec != nil && spec.RateLimit != nil
}

// withoutDedicatedRateLimit returns ep without its dedicated rate limit fields, copying it only
// when it has any. They are never inherited through mergeType and never reach the proxy
// infrastructure.
func withoutDedicatedRateLimit(ep *egv1a1.EnvoyProxy) *egv1a1.EnvoyProxy {
	if ep == nil || !hasDedicatedRateLimit(&ep.Spec) {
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
	switch {
	case !hasDedicatedRateLimit(&ep.Spec):
		return nil
	case !gatewayLevel:
		return []string{msgDedicatedRateLimitGatewayClass}
	case !t.DedicatedRateLimitEnabled:
		return []string{msgDedicatedRateLimitDisabled}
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
// RateLimitCredentialsValid condition.
func (t *Translator) resolveDedicatedRateLimit(gCtx *GatewayContext) error {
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

	id := scope.GatewayIdentity(types.NamespacedName{Namespace: gCtx.Namespace, Name: gCtx.Name})
	d := &dedicatedRateLimit{
		id:        id,
		namespace: scope.Namespace(t.GatewayNamespaceMode, t.ControllerNamespace, gCtx.Namespace),
		settings:  ep.Spec.RateLimit,
		traffic:   traffic,
		timeout:   timeout,
	}
	t.resolveDedicatedRateLimitCredentials(d)
	t.resolveDedicatedRateLimitCertificate(d)
	gCtx.dedicatedRateLimit = d
	return nil
}

// resolveDedicatedRateLimitCredentials resolves Redis Secret references in the workload namespace.
func (t *Translator) resolveDedicatedRateLimitCredentials(d *dedicatedRateLimit) {
	redis := d.settings.Backend.Redis

	if redis.URLRef != nil && redis.URLRef.SecretKeyRef != nil {
		ref := redis.URLRef.SecretKeyRef
		cred := &ir.RateLimitCredential{
			Purpose:         ir.RateLimitCredentialRedisURL,
			SecretNamespace: d.namespace,
			SecretName:      ref.Name,
			Keys:            []string{ref.Key},
			State:           ir.RateLimitCredentialMissing,
		}
		secret := t.GetSecret(d.namespace, ref.Name)
		if secret != nil {
			if value, ok := secret.Data[ref.Key]; ok {
				// The parse error can contain the URL, so carry only the validation state.
				if validation.ValidateRedisURL(string(value)) != nil {
					cred.State = ir.RateLimitCredentialInvalid
				} else {
					cred.State = ir.RateLimitCredentialValid
				}
			}
		}
		d.credentials = append(d.credentials, cred)
		setCredentialVersion(cred, secret)
	}

	if redis.TLS != nil && redis.TLS.CertificateRef != nil {
		ref := redis.TLS.CertificateRef
		ns := NamespaceDerefOr(ref.Namespace, d.namespace)
		cred := &ir.RateLimitCredential{
			Purpose:         ir.RateLimitCredentialRedisTLS,
			SecretNamespace: ns,
			SecretName:      string(ref.Name),
			Keys:            []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey},
			State:           ir.RateLimitCredentialMissing,
		}
		var secret *corev1.Secret
		switch {
		case ns != d.namespace || (ref.Group != nil && *ref.Group != "") ||
			(ref.Kind != nil && *ref.Kind != resource.KindSecret):
			cred.State = ir.RateLimitCredentialDenied
		default:
			secret = t.GetSecret(ns, string(ref.Name))
			if secret != nil {
				cert, hasCert := secret.Data[corev1.TLSCertKey]
				key, hasKey := secret.Data[corev1.TLSPrivateKeyKey]
				if !hasCert || !hasKey {
					break
				}
				if _, err := tls.X509KeyPair(cert, key); err != nil {
					cred.State = ir.RateLimitCredentialInvalid
				} else {
					cred.State = ir.RateLimitCredentialValid
				}
			}
		}
		d.credentials = append(d.credentials, cred)
		setCredentialVersion(cred, secret)
	}
}

// setCredentialVersion sets the version of cred from its non-secret version data: its purpose,
// resolved namespace and name, selected keys, the version of the source Secret, and its state.
//
// The Secret UID and resourceVersion detect updates to the credential, including repairs to a
// Redis TLS private key with an unchanged certificate, without exposing Secret data.
func setCredentialVersion(cred *ir.RateLimitCredential, secret *corev1.Secret) {
	var source string
	if secret != nil {
		source = string(secret.UID) + "/" + secret.ResourceVersion
	}
	keys := slices.Clone(cred.Keys)
	slices.Sort(keys)
	cred.Version = fingerprint(string(cred.Purpose), cred.SecretNamespace, cred.SecretName, strings.Join(keys, ","), source, string(cred.State))
}

// fingerprint returns a change-detection hash of non-secret fields. It is not a security digest,
// so a non-cryptographic hash is sufficient. Length-prefixed fields keep the encoding unambiguous.
func fingerprint(fields ...string) string {
	h := fnv.New64a()
	for _, v := range fields {
		_, _ = fmt.Fprintf(h, "%d:%s;", len(v), v)
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

// resolveDedicatedRateLimitCertificate resolves the client certificate the Gateway's proxies
// present to its dedicated rate limit service. The infrastructure issues it into the Secret
// ProxyClientSecretName in the namespace of the service; until that Secret holds a certificate
// issued by the current RLS CA for the Gateway identity, no client certificate or CA is
// delivered to the proxies.
func (t *Translator) resolveDedicatedRateLimitCertificate(d *dedicatedRateLimit) {
	// Track both generated Secrets even when invalid so infrastructure can repair them.
	if server := t.GetSecret(d.namespace, d.id.CertificateSecretName()); server != nil {
		d.serverVersion = fingerprint(string(server.UID), server.ResourceVersion)
	}
	client := t.GetSecret(d.namespace, d.id.ProxyClientSecretName())
	if client != nil {
		d.proxyClientVersion = fingerprint(string(client.UID), client.ResourceVersion)
	}

	// A missing or invalid RLS CA is reported by the infrastructure, which reads the same Secret.
	secret := t.GetSecret(t.ControllerNamespace, scope.CASecretName)
	if secret == nil {
		return
	}
	// The provider passes the CA Secret without its private key. Its UID and resourceVersion
	// change on any edit, including to the key, which the infrastructure reads and checks.
	d.caVersion = fingerprint(string(secret.UID), secret.ResourceVersion)
	now := time.Now()
	ca, err := crypto.ParseCACertificate(secret.Data[corev1.TLSCertKey], now)
	if err != nil {
		return
	}

	if client == nil {
		// Not issued yet. The infrastructure writes the Secret while provisioning the service from
		// this translation's infra IR, and the Secret event triggers another translation that
		// delivers the certificate.
		return
	}
	certPEM, keyPEM := client.Data[corev1.TLSCertKey], client.Data[corev1.TLSPrivateKeyKey]
	// The certificate must be issued by the current RLS CA for the Gateway identity, so a Secret
	// written by anyone else, or left over from a previous CA, is never delivered.
	if !ca.LeafMatches(certPEM, keyPEM, crypto.ProxyClientLeafRequest(d.id.ServiceFQDN(d.namespace, t.DNSDomain)), now) {
		return
	}
	d.caCert = ca.CertPEM
	d.clientCert = &ir.TLSCertificate{
		Name:        "ratelimit-client/" + d.id.Gateway.String(),
		Certificate: certPEM,
		PrivateKey:  keyPEM,
	}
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
		FailClosed:        d.settings.FailClosed,
		Traffic:           d.traffic,
		ClientCertificate: d.clientCert,
		CACertificate:     d.caCert,
	}

	rli := &ir.RateLimitInfra{
		GatewayNamespace:   gateway.Namespace,
		GatewayName:        gateway.Name,
		Namespace:          d.namespace,
		Config:             &d.settings.RateLimit,
		Deployment:         d.settings.Deployment,
		HPA:                d.settings.HPA,
		PDB:                d.settings.PDB,
		Credentials:        d.credentials,
		CAVersion:          d.caVersion,
		ProxyClientVersion: d.proxyClientVersion,
		ServerVersion:      d.serverVersion,
	}
	if t.GatewayNamespaceMode {
		rli.OwnerReference = &ir.ResourceMetadata{Kind: resource.KindGateway, Name: gateway.Name}
	}
	infraIR.RateLimit = rli
}

// setDedicatedRateLimitCondition reports Redis credential validation independently of provisioning.
func setDedicatedRateLimitCondition(gateway *GatewayContext) {
	d := gateway.dedicatedRateLimit
	if d == nil {
		removeGatewayCondition(gateway.Gateway, scope.ConditionRateLimitCredentialsValid)
		return
	}
	var failures []string
	for _, credential := range d.credentials {
		if message := redisCredentialError(credential, d.namespace); message != "" {
			failures = append(failures, message)
		}
	}
	if len(failures) > 0 {
		status.UpdateGatewayStatusCondition(gateway.Gateway, scope.ConditionRateLimitCredentialsValid, metav1.ConditionFalse,
			scope.ReasonInvalidCredentials, strings.Join(failures, ". ")+".")
		return
	}
	status.UpdateGatewayStatusCondition(gateway.Gateway, scope.ConditionRateLimitCredentialsValid, metav1.ConditionTrue,
		scope.ReasonValidCredentials, "The Redis credentials are valid.")
}

// redisCredentialError describes a validation failure without including any Secret data.
func redisCredentialError(credential *ir.RateLimitCredential, namespace string) string {
	what := "Redis URL"
	if credential.Purpose == ir.RateLimitCredentialRedisTLS {
		what = "Redis TLS certificate"
	}
	description := fmt.Sprintf("%s Secret reference %s/%s", what, credential.SecretNamespace, credential.SecretName)
	if credential.SecretNamespace != namespace {
		return fmt.Sprintf("%s must be in the dedicated rate limit service namespace %s", description, namespace)
	}
	switch credential.State {
	case ir.RateLimitCredentialValid:
		return ""
	case ir.RateLimitCredentialMissing:
		return fmt.Sprintf("%s or its required keys (%s) are missing or empty", description, strings.Join(credential.Keys, ", "))
	case ir.RateLimitCredentialInvalid:
		if credential.Purpose == ir.RateLimitCredentialRedisURL {
			return fmt.Sprintf("%s must contain a valid Redis URL in key %q", description, credential.Keys[0])
		}
		return description + " must contain a valid TLS certificate and matching private key"
	case ir.RateLimitCredentialDenied:
		return description + " must refer to a core Secret"
	default:
		return fmt.Sprintf("%s has an unknown credential state %q", description, credential.State)
	}
}

func removeGatewayCondition(gw *gwapiv1.Gateway, condType gwapiv1.GatewayConditionType) {
	gw.Status.Conditions = slices.DeleteFunc(gw.Status.Conditions, func(c metav1.Condition) bool {
		return c.Type == string(condType)
	})
}

// dedicatedRateLimitUsable reports whether Gateways can have dedicated rate limit services: the
// feature is enabled and the infrastructure can provision them.
func (t *Translator) dedicatedRateLimitUsable() bool {
	return t.DedicatedRateLimitEnabled && t.DedicatedRateLimitSupported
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
