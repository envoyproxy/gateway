// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	ec "github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/utils"
)

// dedicatedRateLimitEnabled reports whether dedicated rate limit services are enabled.
func (r *gatewayAPIReconciler) dedicatedRateLimitEnabled() bool {
	return r.envoyGateway != nil && r.envoyGateway.ExtensionAPIs != nil && r.envoyGateway.ExtensionAPIs.EnableDedicatedRateLimit
}

// rateLimitSecretRefs returns the Secrets referenced by the dedicated rate limit settings of ep.
func rateLimitSecretRefs(ep *egv1a1.EnvoyProxy) []types.NamespacedName {
	if ep == nil || ep.Spec.RateLimit == nil || ep.Spec.RateLimit.Backend.Redis == nil {
		return nil
	}
	var refs []types.NamespacedName
	redis := ep.Spec.RateLimit.Backend.Redis
	if redis.URLRef != nil && redis.URLRef.SecretKeyRef != nil && redis.URLRef.SecretKeyRef.Name != "" {
		refs = append(refs, types.NamespacedName{Namespace: ep.Namespace, Name: redis.URLRef.SecretKeyRef.Name})
	}
	if redis.TLS != nil && redis.TLS.CertificateRef != nil && refsSecret(redis.TLS.CertificateRef) {
		ref := redis.TLS.CertificateRef
		refs = append(refs, types.NamespacedName{
			Namespace: gatewayapi.NamespaceDerefOr(ref.Namespace, ep.Namespace),
			Name:      string(ref.Name),
		})
	}
	return refs
}

// processDedicatedRateLimitSecrets adds the Secrets referenced by the dedicated rate limit
// settings of the Gateway's EnvoyProxy to the resourceTree, so the translator can resolve them
// and version them. A Secret outside the EnvoyProxy's namespace is only added with a matching
// ReferenceGrant, which is added too. Missing Secrets are reported by the translator in the
// Gateway's RateLimitReady condition, so they don't fail the reconciliation.
func (r *gatewayAPIReconciler) processDedicatedRateLimitSecrets(ctx context.Context, ep *egv1a1.EnvoyProxy, resourceMap *resourceMappings, resourceTree *resource.Resources) {
	if !r.dedicatedRateLimitEnabled() {
		return
	}
	for _, ref := range rateLimitSecretRefs(ep) {
		ns := gwapiv1.Namespace(ref.Namespace)
		if err := r.processSecretRef(ctx, resourceMap, resourceTree, egv1a1.KindEnvoyProxy, ep.Namespace, ep.Name,
			gwapiv1.SecretObjectReference{Namespace: &ns, Name: gwapiv1.ObjectName(ref.Name)}); err != nil {
			r.log.Info("failed to process Secret for the dedicated rate limit service",
				"envoyproxy", utils.NamespacedName(ep).String(), "secret", ref.String(), "error", err.Error())
		}
	}
}

// processRateLimitCASecret adds the RLS CA Secret to the resourceTree. The translator uses it to
// issue the client certificates that proxies present to dedicated rate limit services.
func (r *gatewayAPIReconciler) processRateLimitCASecret(ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings) error {
	if !r.dedicatedRateLimitEnabled() {
		return nil
	}
	var secret corev1.Secret
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: r.namespace, Name: scope.CASecretName}, &secret); err != nil {
		if kerrors.IsNotFound(err) {
			// Reported as CertificateUnavailable on each Gateway with a dedicated rate limit service.
			return nil
		}
		return err
	}
	key := utils.NamespacedName(&secret).String()
	if !resourceMap.allAssociatedSecrets.Has(key) {
		resourceMap.allAssociatedSecrets.Insert(key)
		resourceTree.Secrets = append(resourceTree.Secrets, &secret)
	}
	return nil
}

// isRateLimitCASecret reports whether nsName is the RLS CA Secret and dedicated rate limit
// services are enabled.
func (r *gatewayAPIReconciler) isRateLimitCASecret(nsName *types.NamespacedName) bool {
	return r.dedicatedRateLimitEnabled() && *nsName == types.NamespacedName{Namespace: r.namespace, Name: scope.CASecretName}
}

// watchRateLimitProvisioning refreshes the status of a Gateway whenever the provisioning result
// of its dedicated rate limit service changes.
func (r *gatewayAPIReconciler) watchRateLimitProvisioning() {
	r.rateLimitProvisioning.SetOnChange(func(nn types.NamespacedName) {
		gtw := new(gwapiv1.Gateway)
		if err := r.client.Get(context.Background(), nn, gtw); err != nil {
			return
		}
		r.updateGatewayStatus(gtw)
	})
}

// updateRateLimitReadyCondition updates the RateLimitReady condition of a Gateway with a dedicated
// rate limit service from the observed infrastructure state. The translator sets the condition
// only on such Gateways, to the failures known at translation time or to PendingObservation.
func (r *gatewayAPIReconciler) updateRateLimitReadyCondition(ctx context.Context, gtw *gwapiv1.Gateway) {
	cond := meta.FindStatusCondition(gtw.Status.Conditions, scope.ConditionRateLimitReady)
	if cond == nil {
		return
	}
	// Credential failures found at translation time have the highest priority.
	if cond.Status == metav1.ConditionFalse && cond.Reason == scope.ReasonInvalidCredentials {
		return
	}
	res, ok := r.rateLimitProvisioning.Load(utils.NamespacedName(gtw))
	if !ok {
		// Not observed yet: keep the translator's condition.
		return
	}
	set := func(status metav1.ConditionStatus, reason, msg string) {
		meta.SetStatusCondition(&gtw.Status.Conditions, metav1.Condition{
			Type:               scope.ConditionRateLimitReady,
			Status:             status,
			Reason:             reason,
			Message:            msg,
			ObservedGeneration: gtw.Generation,
		})
	}

	switch {
	case res.Reason == scope.ReasonInvalidCredentials:
		set(metav1.ConditionFalse, res.Reason, res.Message)
		return
	case cond.Status == metav1.ConditionFalse && cond.Reason == scope.ReasonCertificateUnavailable:
		return
	case res.Reason != "":
		set(metav1.ConditionFalse, res.Reason, res.Message)
		return
	}

	name := types.NamespacedName{Namespace: res.Namespace, Name: res.Name}
	deploy := new(appsv1.Deployment)
	if err := r.client.Get(ctx, name, deploy); err != nil {
		set(metav1.ConditionFalse, scope.ReasonProvisioning, fmt.Sprintf("Deployment %s has not been observed yet.", name))
		return
	}
	if reason, msg, done := rateLimitRolloutStatus(deploy, &res); !done {
		set(metav1.ConditionFalse, reason, msg)
		return
	}

	svc := new(corev1.Service)
	if err := r.client.Get(ctx, name, svc); err != nil {
		set(metav1.ConditionFalse, scope.ReasonProvisioning, fmt.Sprintf("Service %s has not been observed yet.", name))
		return
	}
	ready, err := r.readyEndpointCount(ctx, name)
	if err != nil || ready == 0 {
		set(metav1.ConditionFalse, scope.ReasonNoReadyEndpoints, fmt.Sprintf("Service %s has no ready endpoints.", name))
		return
	}
	set(metav1.ConditionTrue, scope.ReasonReady,
		fmt.Sprintf("The dedicated rate limit service %s is ready.", name))
}

// rateLimitRolloutStatus reports whether the rollout of the current desired configuration of a
// dedicated rate limit service Deployment is complete, and why not otherwise.
func rateLimitRolloutStatus(deploy *appsv1.Deployment, res *scope.ProvisioningResult) (reason, msg string, done bool) {
	name := utils.NamespacedName(deploy).String()
	ann := deploy.Spec.Template.Annotations
	if ann[scope.AnnotationCredentialVersion] != res.CredentialVersion ||
		ann[scope.AnnotationCertificateVersion] != res.CertificateVersion {
		return scope.ReasonRollingOut, fmt.Sprintf("Deployment %s does not carry the current credential and certificate versions yet.", name), false
	}
	for _, c := range deploy.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse && c.Reason == "ProgressDeadlineExceeded" {
			return scope.ReasonRolloutFailed, fmt.Sprintf("Deployment %s exceeded its progress deadline: %s", name, c.Message), false
		}
	}
	desired := ptr.Deref(deploy.Spec.Replicas, 1)
	st := deploy.Status
	if st.ObservedGeneration < deploy.Generation ||
		st.UpdatedReplicas < desired ||
		st.Replicas > st.UpdatedReplicas ||
		st.AvailableReplicas < 1 {
		return scope.ReasonRollingOut, fmt.Sprintf("Deployment %s rollout is in progress: %d of %d replicas updated, %d available.",
			name, st.UpdatedReplicas, desired, st.AvailableReplicas), false
	}
	return "", "", true
}

// readyEndpointCount returns the number of ready endpoints of the Service name.
func (r *gatewayAPIReconciler) readyEndpointCount(ctx context.Context, name types.NamespacedName) (int, error) {
	list := new(discoveryv1.EndpointSliceList)
	if err := r.client.List(ctx, list, client.InNamespace(name.Namespace),
		client.MatchingLabels{discoveryv1.LabelServiceName: name.Name}); err != nil {
		return 0, err
	}
	ready := 0
	for i := range list.Items {
		for _, ep := range list.Items[i].Endpoints {
			if ep.Conditions.Ready == nil || *ep.Conditions.Ready {
				ready++
			}
		}
	}
	return ready, nil
}

// dedicatedRateLimitPermissionCheck is a manager runnable that warns at startup when dedicated rate
// limit services are enabled but the controller lacks the permissions they need: writing Secrets
// where dedicated rate limit services run, and reading ReferenceGrants in the controller
// namespace. Those permissions come from the Helm value dedicatedRateLimit.rbac.enabled, not from
// the EnvoyGateway configuration, so they can drift from the setting.
func dedicatedRateLimitPermissionCheck(c client.Client, svrCfg *ec.Server) manager.RunnableFunc {
	return func(ctx context.Context) error {
		var namespaces []string
		switch {
		case !apihelpers.GatewayNamespaceMode(svrCfg.EnvoyGateway):
			namespaces = []string{svrCfg.ControllerNamespace}
		default:
			if k := apihelpers.GetKubernetesConfiguration(svrCfg.EnvoyGateway.Provider); k.Watch != nil && len(k.Watch.Namespaces) > 0 {
				namespaces = k.Watch.Namespaces
			} else {
				// All namespaces.
				namespaces = []string{""}
			}
		}

		var missing []string
		check := func(verb, group, res, ns string) {
			ssar := &authorizationv1.SelfSubjectAccessReview{
				Spec: authorizationv1.SelfSubjectAccessReviewSpec{
					ResourceAttributes: &authorizationv1.ResourceAttributes{
						Namespace: ns, Verb: verb, Group: group, Resource: res,
					},
				},
			}
			if err := c.Create(ctx, ssar); err != nil {
				svrCfg.Logger.Info("unable to check permissions for dedicated rate limit services", "error", err.Error())
				return
			}
			if !ssar.Status.Allowed {
				where := "all namespaces"
				if ns != "" {
					where = "namespace " + ns
				}
				missing = append(missing, fmt.Sprintf("%s %s in %s", verb, res, where))
			}
		}
		for _, ns := range namespaces {
			for _, verb := range []string{"create", "update", "delete"} {
				check(verb, "", "secrets", ns)
			}
		}
		for _, verb := range []string{"list", "watch"} {
			check(verb, gwapiv1.GroupName, "referencegrants", svrCfg.ControllerNamespace)
		}
		if len(missing) > 0 {
			svrCfg.Logger.Info("WARNING: extensionApis.enableDedicatedRateLimit is enabled but the controller lacks permissions "+
				"that dedicated rate limit services need; set the Helm value dedicatedRateLimit.rbac.enabled or grant them manually",
				"missing", strings.Join(missing, "; "))
		}
		return nil
	}
}
