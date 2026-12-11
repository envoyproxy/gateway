// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/utils"
)

// dedicatedRateLimitEnabled reports whether dedicated rate limit services are enabled.
func (r *gatewayAPIReconciler) dedicatedRateLimitEnabled() bool {
	return apihelpers.DedicatedRateLimitEnabled(r.envoyGateway)
}

// rateLimitSecretRefs returns the Secrets referenced in the dedicated RLS workload namespace.
func rateLimitSecretRefs(ep *egv1a1.EnvoyProxy, namespace string) []types.NamespacedName {
	if ep == nil || ep.Spec.RateLimit == nil || ep.Spec.RateLimit.Backend.Redis == nil {
		return nil
	}
	var refs []types.NamespacedName
	redis := ep.Spec.RateLimit.Backend.Redis
	if redis.URLRef != nil && redis.URLRef.SecretKeyRef != nil && redis.URLRef.SecretKeyRef.Name != "" {
		refs = append(refs, types.NamespacedName{Namespace: namespace, Name: redis.URLRef.SecretKeyRef.Name})
	}
	if redis.TLS != nil && redis.TLS.CertificateRef != nil && refsSecret(redis.TLS.CertificateRef) &&
		gatewayapi.NamespaceDerefOr(redis.TLS.CertificateRef.Namespace, namespace) == namespace {
		refs = append(refs, types.NamespacedName{Namespace: namespace, Name: string(redis.TLS.CertificateRef.Name)})
	}
	return refs
}

// rateLimitSecretRefs returns the Secrets referenced by the dedicated RLS settings of ep, a
// Gateway's own EnvoyProxy, which is in the Gateway's namespace.
func (r *gatewayAPIReconciler) rateLimitSecretRefs(ep *egv1a1.EnvoyProxy) []types.NamespacedName {
	return rateLimitSecretRefs(ep, scope.Namespace(r.gatewayNamespaceMode, r.namespace, ep.Namespace))
}

func (r *gatewayAPIReconciler) watchesControllerRedisSecrets(namespace string) bool {
	return r.dedicatedRateLimitEnabled() && !r.gatewayNamespaceMode && namespace == r.namespace
}

// processDedicatedRateLimitSecrets adds the Secrets referenced by the dedicated rate limit
// settings of the Gateway's EnvoyProxy to the resourceTree, so the translator can resolve them
// and version them. Missing Secrets are reported in the Gateway's RateLimitCredentialsValid condition, so
// they don't fail the reconciliation.
func (r *gatewayAPIReconciler) processDedicatedRateLimitSecrets(ctx context.Context, ep *egv1a1.EnvoyProxy, resourceMap *resourceMappings, resourceTree *resource.Resources) {
	if !r.dedicatedRateLimitEnabled() {
		return
	}
	for _, ref := range r.rateLimitSecretRefs(ep) {
		if resourceMap.allAssociatedSecrets.Has(ref.String()) {
			continue
		}
		secret := &corev1.Secret{}
		if err := r.client.Get(ctx, ref, secret); err != nil {
			r.log.Info("failed to process Secret for the dedicated rate limit service",
				"envoyproxy", utils.NamespacedName(ep).String(), "secret", ref.String(), "error", err.Error())
			continue
		}
		resourceMap.allAssociatedNamespaces.Insert(ref.Namespace)
		resourceMap.allAssociatedSecrets.Insert(ref.String())
		resourceTree.Secrets = append(resourceTree.Secrets, secret)
	}
}

// processRateLimitCASecret adds the RLS CA Secret, without its private key, to the resourceTree.
// The translator uses it to verify the client certificates that proxies present to dedicated rate
// limit services, and delivers it to the proxies to verify the services. Only the infrastructure,
// which reads the Secret itself, needs the key.
func (r *gatewayAPIReconciler) processRateLimitCASecret(ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings) error {
	if !r.dedicatedRateLimitEnabled() {
		return nil
	}
	var secret corev1.Secret
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: r.namespace, Name: scope.CASecretName}, &secret); err != nil {
		if kerrors.IsNotFound(err) {
			// The infrastructure returns an error for it when it provisions a dedicated rate limit
			// service, and proxies get no RLS client certificate until it exists.
			return nil
		}
		return err
	}
	secret.Data = map[string][]byte{corev1.TLSCertKey: secret.Data[corev1.TLSCertKey]}
	secret.StringData = nil
	key := utils.NamespacedName(&secret).String()
	if !resourceMap.allAssociatedSecrets.Has(key) {
		resourceMap.allAssociatedSecrets.Insert(key)
		resourceTree.Secrets = append(resourceTree.Secrets, &secret)
	}
	return nil
}

// processRateLimitProxyClientSecret adds the proxy client certificate Secret of the dedicated rate
// limit service of gtw, if ep configures one and the Secret exists, to the resourceTree. The
// infrastructure writes it, and the translator delivers it to the Gateway's proxies.
// TODO: Trigger infrastructure reconciliation when either generated certificate Secret changes
// or is deleted so dedicated RLS can recover from missing or invalid credentials.
func (r *gatewayAPIReconciler) processRateLimitProxyClientSecret(ctx context.Context, gtw *gwapiv1.Gateway, ep *egv1a1.EnvoyProxy, resourceMap *resourceMappings, resourceTree *resource.Resources) {
	if !r.dedicatedRateLimitEnabled() || ep == nil || ep.Spec.RateLimit == nil {
		return
	}
	ns := scope.Namespace(r.gatewayNamespaceMode, r.namespace, gtw.Namespace)
	key := types.NamespacedName{Namespace: ns, Name: scope.GatewayIdentity(utils.NamespacedName(gtw)).ProxyClientSecretName()}
	if resourceMap.allAssociatedSecrets.Has(key.String()) {
		return
	}
	var secret corev1.Secret
	if err := r.client.Get(ctx, key, &secret); err != nil {
		if !kerrors.IsNotFound(err) {
			r.log.Info("failed to get the proxy client certificate Secret of the dedicated rate limit service",
				"gateway", utils.NamespacedName(gtw).String(), "secret", key.String(), "error", err.Error())
		}
		// Not issued yet; the translator delivers no client certificate until it is.
		return
	}
	resourceMap.allAssociatedSecrets.Insert(key.String())
	resourceTree.Secrets = append(resourceTree.Secrets, &secret)
}

// isRateLimitProxyClientSecret reports whether secret is the proxy client certificate Secret of a
// dedicated rate limit service and dedicated rate limit services are enabled.
func (r *gatewayAPIReconciler) isRateLimitProxyClientSecret(secret *corev1.Secret) bool {
	if !r.dedicatedRateLimitEnabled() || secret.Labels[scope.LabelScope] != scope.KindGateway {
		return false
	}
	gateway := types.NamespacedName{
		Namespace: secret.Labels[scope.LabelOwningGatewayNamespace],
		Name:      secret.Labels[scope.LabelOwningGatewayName],
	}
	return gateway.Namespace != "" && gateway.Name != "" &&
		secret.Name == scope.GatewayIdentity(gateway).ProxyClientSecretName()
}

// isRateLimitCASecret reports whether nsName is the RLS CA Secret and dedicated rate limit
// services are enabled.
func (r *gatewayAPIReconciler) isRateLimitCASecret(nsName *types.NamespacedName) bool {
	return r.dedicatedRateLimitEnabled() && *nsName == types.NamespacedName{Namespace: r.namespace, Name: scope.CASecretName}
}
