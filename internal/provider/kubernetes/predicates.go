// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"maps"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/utils"
)

// nolint: gosec
const (
	oidcHMACSecretName = "envoy-oidc-hmac"
	envoyTLSSecretName = "envoy"
	// rateLimitServiceName is the name of the in-cluster Service fronting the
	// envoy-ratelimit deployment. It is not referenced by any Gateway API
	// backendRef, so it needs its own reconcile-trigger checks below, mirroring
	// the OIDC HMAC and Envoy TLS Secrets.
	rateLimitServiceName = "envoy-ratelimit"
)

// hasMatchingController returns true if the provided object is a GatewayClass
// with a Spec.Controller string matching this Envoy Gateway's controller string,
// or false otherwise.
func (r *gatewayAPIReconciler) hasMatchingController(gc *gwapiv1.GatewayClass) bool {
	if gc.Spec.ControllerName == r.classController {
		r.log.Info("gatewayclass has matching controller name, processing", "name", gc.Name)
		return true
	}

	r.log.Info("bypassing reconciliation due to controller name", "controller", gc.Spec.ControllerName)
	return false
}

// hasMatchingNamespaceLabels returns true if the namespace of provided object has
// the provided labels or false otherwise.
func (r *gatewayAPIReconciler) hasMatchingNamespaceLabels(obj client.Object) bool {
	// Keep controller-namespace infrastructure events visible even when the
	// controller namespace does not match the user selector.
	if obj.GetNamespace() == r.namespace && isNamespaceSelectorBypassInfrastructureResource(obj) {
		return true
	}
	ok, err := checkObjectNamespaceLabels(context.Background(), r.client, r.namespaceLabel, obj)
	if err != nil {
		r.log.Error(
			err, "failed to get Namespace",
			"object", obj.GetObjectKind().GroupVersionKind().String(),
			"name", obj.GetName())
		return false
	}
	return ok
}

func isNamespaceSelectorBypassInfrastructureResource(obj any) bool {
	switch obj.(type) {
	case *appsv1.Deployment, appsv1.Deployment,
		*appsv1.DaemonSet, appsv1.DaemonSet,
		*corev1.ConfigMap, corev1.ConfigMap,
		*corev1.Secret, corev1.Secret,
		*corev1.Service, corev1.Service,
		*corev1.ServiceAccount, corev1.ServiceAccount,
		*discoveryv1.EndpointSlice, discoveryv1.EndpointSlice:
		return true
	default:
		return false
	}
}

// hasNamespaceSelectorListener reports whether any Gateway or ListenerSet admits
// Routes, or any Gateway admits ListenerSets, by a namespace label selector, so
// that a namespace label change can change what is attached.
func (r *gatewayAPIReconciler) hasNamespaceSelectorListener(ctx context.Context) bool {
	gtwList := &gwapiv1.GatewayList{}
	if err := r.client.List(ctx, gtwList, &client.ListOptions{}); err != nil {
		// If we can't list Gateways, we can't determine if
		// any of them have SelectorAllowedRoutes set to true, so we return true.
		return true
	}

	for i := range gtwList.Items {
		gtw := &gtwList.Items[i]
		if hasListenerNamespacesFromSelector(gtw.Spec.AllowedListeners) {
			return true
		}
		for _, l := range gtw.Spec.Listeners {
			if hasNamespacesFromSelector(l.AllowedRoutes) {
				return true
			}
		}
	}

	if !r.listenerSetCRDExists {
		return false
	}

	listenerSetList := &gwapiv1.ListenerSetList{}
	if err := r.client.List(ctx, listenerSetList, &client.ListOptions{}); err != nil {
		// If we can't list ListenerSet, we can't determine if
		// any of them have SelectorAllowedRoutes set to true, so we return true.
		return true
	}
	for i := range listenerSetList.Items {
		ls := &listenerSetList.Items[i]
		for _, l := range ls.Spec.Listeners {
			if hasNamespacesFromSelector(l.AllowedRoutes) {
				return true
			}
		}
	}

	return false
}

// hasNamespaceSelectorPolicy reports whether any policy selects its targets by a
// namespace label selector (targetSelectors.namespaces.from: Selector), so that a
// namespace label change can change what the policy is attached to.
func (r *gatewayAPIReconciler) hasNamespaceSelectorPolicy(ctx context.Context) bool {
	// If we can't list a policy kind, we can't determine if any of them select
	// targets by namespace labels, so we return true.
	if r.ctpCRDExists {
		ctpList := &egv1a1.ClientTrafficPolicyList{}
		if err := r.client.List(ctx, ctpList); err != nil {
			return true
		}
		for i := range ctpList.Items {
			if hasTargetNamespacesFromSelector(ctpList.Items[i].Spec.TargetSelectors) {
				return true
			}
		}
	}

	if r.btpCRDExists {
		btpList := &egv1a1.BackendTrafficPolicyList{}
		if err := r.client.List(ctx, btpList); err != nil {
			return true
		}
		for i := range btpList.Items {
			if hasTargetNamespacesFromSelector(btpList.Items[i].Spec.TargetSelectors) {
				return true
			}
		}
	}

	if r.spCRDExists {
		spList := &egv1a1.SecurityPolicyList{}
		if err := r.client.List(ctx, spList); err != nil {
			return true
		}
		for i := range spList.Items {
			if hasTargetNamespacesFromSelector(spList.Items[i].Spec.TargetSelectors) {
				return true
			}
		}
	}

	if r.eepCRDExists {
		eepList := &egv1a1.EnvoyExtensionPolicyList{}
		if err := r.client.List(ctx, eepList); err != nil {
			return true
		}
		for i := range eepList.Items {
			if hasTargetNamespacesFromSelector(eepList.Items[i].Spec.TargetSelectors) {
				return true
			}
		}
	}

	for _, gvk := range r.extServerPolicies {
		polList := &unstructured.UnstructuredList{}
		polList.SetGroupVersionKind(gvk)
		if err := r.client.List(ctx, polList); err != nil {
			return true
		}
		for i := range polList.Items {
			if hasUnstructuredTargetNamespacesFromSelector(&polList.Items[i]) {
				return true
			}
		}
	}

	return false
}

func hasTargetNamespacesFromSelector(targetSelectors []egv1a1.TargetSelector) bool {
	for i := range targetSelectors {
		if ns := targetSelectors[i].Namespaces; ns != nil && ns.From == egv1a1.TargetNamespaceFromSelector {
			return true
		}
	}
	return false
}

// hasUnstructuredTargetNamespacesFromSelector is hasTargetNamespacesFromSelector for
// extension server policies. Malformed targetSelectors are ignored, since the
// translator rejects them.
func hasUnstructuredTargetNamespacesFromSelector(policy *unstructured.Unstructured) bool {
	targetSelectors, _, err := unstructured.NestedSlice(policy.Object, "spec", "targetSelectors")
	if err != nil {
		return false
	}
	for _, s := range targetSelectors {
		targetSelector, ok := s.(map[string]any)
		if !ok {
			continue
		}
		from, _, err := unstructured.NestedString(targetSelector, "namespaces", "from")
		if err == nil && from == string(egv1a1.TargetNamespaceFromSelector) {
			return true
		}
	}
	return false
}

// hasListenerNamespacesFromSelector reports whether a Gateway admits ListenerSets
// from namespaces chosen by a label selector (allowedListeners.namespaces.from: Selector).
func hasListenerNamespacesFromSelector(al *gwapiv1.AllowedListeners) bool {
	if al == nil || al.Namespaces == nil || al.Namespaces.From == nil {
		return false
	}
	return *al.Namespaces.From == gwapiv1.NamespacesFromSelector
}

func hasNamespacesFromSelector(ar *gwapiv1.AllowedRoutes) bool {
	if ar == nil || ar.Namespaces == nil {
		return false
	}
	return ptr.Deref(ar.Namespaces.From, gwapiv1.NamespacesFromSame) == gwapiv1.NamespacesFromSelector
}

type NamespaceGetter interface {
	GetNamespace() string
}

// checkObjectNamespaceLabels returns true if the namespace of provided object has
// the provided labels or false otherwise.
// Cluster-scoped resources (empty namespace) always return true.
func checkObjectNamespaceLabels(ctx context.Context, c client.Client, namespaceSelector *metav1.LabelSelector, obj metav1.Object) (bool, error) {
	var nsString string
	// Cluster-scoped resources should not be filtered
	if nsString = obj.GetNamespace(); len(nsString) == 0 {
		return true, nil
	}

	ns := &corev1.Namespace{}
	if err := c.Get(
		ctx,
		client.ObjectKey{
			Namespace: "", // Namespace object should have an empty Namespace
			Name:      nsString,
		},
		ns,
	); err != nil {
		// Namespace not found means the object doesn't match (it will likely be deleted soon)
		if kerrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	return matchLabelsAndExpressions(namespaceSelector, ns.Labels), nil
}

// matchLabelsAndExpressions extracts information from a given label selector and checks whether
// the provided object labels match the selector criteria.
// If the label selector is nil, it returns true, indicating a match.
// It returns false if there is an error while converting the label selector or if the labels do not match.
func matchLabelsAndExpressions(ls *metav1.LabelSelector, objLabels map[string]string) bool {
	if ls == nil {
		return true
	}

	selector, err := metav1.LabelSelectorAsSelector(ls)
	if err != nil {
		return false
	}

	return selector.Matches(labels.Set(objLabels))
}

// validateGatewayForReconcile returns true if the provided object is a Gateway
// using a GatewayClass matching the configured GatewayClass controller name.
func (r *gatewayAPIReconciler) validateGatewayForReconcile(gw *gwapiv1.Gateway) bool {
	gc := &gwapiv1.GatewayClass{}
	key := types.NamespacedName{Name: string(gw.Spec.GatewayClassName)}
	if err := r.client.Get(context.Background(), key, gc); err != nil {
		r.log.Error(err, "failed to get GatewayClass", "name", gw.Spec.GatewayClassName)
		return false
	}

	if gc.Spec.ControllerName != r.classController {
		r.log.Info("GatewayClass name for gateway doesn't match configured name",
			"namespace", gw.Namespace, "name", gw.Name,
			"GatewayClass controller name", string(gc.Spec.ControllerName),
			"class controller name", string(r.classController))
		return false
	}

	return true
}

// controlledGatewayPredicate returns the predicate selecting the Gateway events
// that trigger a reconcile: those of Gateways using a GatewayClass matching the
// configured GatewayClass controller name.
//
// A Gateway can be moved to another GatewayClass, so an update also counts when
// only the class it moved away from matches. Otherwise a Gateway moved to a class
// of another controller is never reconciled, which leaves its infrastructure and
// the finalizer of its former GatewayClass behind.
func (r *gatewayAPIReconciler) controlledGatewayPredicate() predicate.TypedPredicate[*gwapiv1.Gateway] {
	p := predicate.NewTypedPredicateFuncs(r.validateGatewayForReconcile)
	p.UpdateFunc = func(e event.TypedUpdateEvent[*gwapiv1.Gateway]) bool {
		if r.validateGatewayForReconcile(e.ObjectNew) {
			return true
		}
		// The former class only needs a look when the Gateway has moved.
		return e.ObjectOld.Spec.GatewayClassName != e.ObjectNew.Spec.GatewayClassName &&
			r.validateGatewayForReconcile(e.ObjectOld)
	}
	return p
}

// validateSecretForReconcile checks whether the Secret belongs to a valid Gateway.
func (r *gatewayAPIReconciler) validateSecretForReconcile(secret *corev1.Secret) bool {
	nsName := utils.NamespacedName(secret)

	if r.isGatewayReferencingSecret(&nsName) {
		return true
	}

	if r.listenerSetCRDExists {
		if r.isListenerSetReferencingSecret(&nsName) {
			return true
		}
	}

	if r.spCRDExists {
		if r.isSecurityPolicyReferencingSecret(&nsName) {
			return true
		}
	}

	if r.ctpCRDExists {
		if r.isCtpReferencingSecret(&nsName) {
			return true
		}
	}

	if r.isOIDCHMACSecret(&nsName) {
		return true
	}

	if r.isEnvoyTLSSecret(&nsName) {
		return true
	}

	if r.epCRDExists {
		if r.isEnvoyProxyReferencingSecret(&nsName) {
			return true
		}
	}

	if r.eepCRDExists {
		if r.isExtensionPolicyReferencingSecret(&nsName) {
			return true
		}
	}

	if r.btlsCRDExists {
		if r.isBackendTLSPolicyReferencingSecret(&nsName) {
			return true
		}
	}

	if r.hrfCRDExists {
		if r.isHTTPRouteFilterReferencingSecret(&nsName) {
			return true
		}
	}

	if !r.backendAPIDisabled() {
		if r.isBackendReferencingSecret(&nsName) {
			return true
		}
	}

	return false
}

func (r *gatewayAPIReconciler) isBackendReferencingSecret(nsName *types.NamespacedName) bool {
	backendList := &egv1a1.BackendList{}
	if err := r.client.List(context.Background(), backendList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretBackendIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated Backend")
		return false
	}

	if len(backendList.Items) > 0 {
		return true
	}

	return false
}

func (r *gatewayAPIReconciler) validateClusterTrustBundleForReconcile(ctb client.Object) bool {
	if r.isGatewayReferencingClusterTrustBundle(ctb) {
		return true
	}

	if !r.backendAPIDisabled() {
		if r.isBackendReferencingClusterTrustBundle(ctb) {
			return true
		}
	}

	if r.btlsCRDExists {
		if r.isBackendTLSPolicyReferencingClusterTrustBundle(ctb) {
			return true
		}
	}

	if r.ctpCRDExists {
		if r.isCtpReferencingClusterTrustBundle(ctb) {
			return true
		}
	}

	if r.eepCRDExists {
		if r.isEnvoyExtensionPolicyReferencingClusterTrustBundle(ctb) {
			return true
		}
	}

	return false
}

func (r *gatewayAPIReconciler) isEnvoyExtensionPolicyReferencingClusterTrustBundle(ctb client.Object) bool {
	eepList := &egv1a1.EnvoyExtensionPolicyList{}
	if err := r.client.List(context.Background(), eepList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(clusterTrustBundleEepIndex, ctb.GetName()),
	}); err != nil {
		r.log.Error(err, "unable to find associated EnvoyExtensionPolicy")
		return false
	}

	return len(eepList.Items) > 0
}

func (r *gatewayAPIReconciler) isCtpReferencingClusterTrustBundle(ctb client.Object) bool {
	ctpList := &egv1a1.ClientTrafficPolicyList{}
	if err := r.client.List(context.Background(), ctpList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(clusterTrustBundleCtpIndex, ctb.GetName()),
	}); err != nil {
		r.log.Error(err, "unable to find associated ClientTrafficPolicies")
		return false
	}

	return len(ctpList.Items) > 0
}

func (r *gatewayAPIReconciler) isBackendReferencingClusterTrustBundle(ctb client.Object) bool {
	backendList := &egv1a1.BackendList{}
	if err := r.client.List(context.Background(), backendList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(clusterTrustBundleBackendIndex, ctb.GetName()),
	}); err != nil {
		r.log.Error(err, "unable to find associated Backend")
		return false
	}

	return len(backendList.Items) > 0
}

func (r *gatewayAPIReconciler) isBackendTLSPolicyReferencingClusterTrustBundle(ctb client.Object) bool {
	btlsList := &gwapiv1.BackendTLSPolicyList{}
	if err := r.client.List(context.Background(), btlsList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(clusterTrustBundleBtlsIndex, ctb.GetName()),
	}); err != nil {
		r.log.Error(err, "unable to find associated BackendTLSPolicy")
		return false
	}

	if len(btlsList.Items) > 0 {
		return true
	}

	return false
}

func (r *gatewayAPIReconciler) isHTTPRouteFilterReferencingSecret(nsName *types.NamespacedName) bool {
	routeFilterList := &egv1a1.HTTPRouteFilterList{}
	if err := r.client.List(context.Background(), routeFilterList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretHTTPRouteFilterIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated HTTPRouteFilter")
		return false
	}

	if len(routeFilterList.Items) > 0 {
		return true
	}

	return false
}

func (r *gatewayAPIReconciler) isBackendTLSPolicyReferencingSecret(nsName *types.NamespacedName) bool {
	btlsList := &gwapiv1.BackendTLSPolicyList{}
	if err := r.client.List(context.Background(), btlsList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretBtlsIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated BackendTLSPolicy")
		return false
	}

	if len(btlsList.Items) > 0 {
		return true
	}

	return false
}

func (r *gatewayAPIReconciler) isEnvoyProxyReferencingSecret(nsName *types.NamespacedName) bool {
	epList := &egv1a1.EnvoyProxyList{}
	if err := r.client.List(context.Background(), epList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretEnvoyProxyIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated Gateways")
		return false
	}

	if len(epList.Items) == 0 {
		return false
	}

	for i := range epList.Items {
		ep := &epList.Items[i]
		if ep.Spec.BackendTLS != nil {
			if ep.Spec.BackendTLS.ClientCertificateRef != nil {
				certRef := ep.Spec.BackendTLS.ClientCertificateRef
				ns := gatewayapi.NamespaceDerefOr(certRef.Namespace, ep.Namespace)
				if nsName.Name == string(certRef.Name) && nsName.Namespace == ns {
					return true
				}
				continue
			}
		}
	}

	return false
}

func (r *gatewayAPIReconciler) isGatewayReferencingSecret(nsName *types.NamespacedName) bool {
	gwList := &gwapiv1.GatewayList{}
	if err := r.client.List(context.Background(), gwList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretGatewayIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated Gateways")
		return false
	}

	if len(gwList.Items) == 0 {
		return false
	}

	for i := range gwList.Items {
		gw := &gwList.Items[i]
		if r.validateGatewayForReconcile(gw) {
			return true
		}
	}
	return false
}

// isGatewayReferencingConfigMap returns true if any Gateway managed by this
// controller references the ConfigMap, e.g. as a frontend TLS CA certificate.
func (r *gatewayAPIReconciler) isGatewayReferencingConfigMap(nsName *types.NamespacedName) bool {
	return r.isGatewayReferencingObject(configMapGatewayIndex, nsName.String())
}

// isGatewayReferencingClusterTrustBundle returns true if any Gateway managed by this
// controller references the ClusterTrustBundle as a frontend TLS CA certificate.
func (r *gatewayAPIReconciler) isGatewayReferencingClusterTrustBundle(ctb client.Object) bool {
	return r.isGatewayReferencingObject(clusterTrustBundleGatewayIndex, ctb.GetName())
}

func (r *gatewayAPIReconciler) isGatewayReferencingObject(index, key string) bool {
	gwList := &gwapiv1.GatewayList{}
	if err := r.client.List(context.Background(), gwList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(index, key),
	}); err != nil {
		r.log.Error(err, "unable to find associated Gateways")
		return false
	}

	for i := range gwList.Items {
		if r.validateGatewayForReconcile(&gwList.Items[i]) {
			return true
		}
	}
	return false
}

func (r *gatewayAPIReconciler) isListenerSetReferencingSecret(nsName *types.NamespacedName) bool {
	lsList := &gwapiv1.ListenerSetList{}
	if err := r.client.List(context.Background(), lsList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretListenerSetIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated ListenerSets")
		return false
	}

	if len(lsList.Items) == 0 {
		return false
	}

	for i := range lsList.Items {
		ls := &lsList.Items[i]
		parent := ls.Spec.ParentRef
		gw := &gwapiv1.Gateway{}
		key := types.NamespacedName{
			Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, ls.Namespace),
			Name:      string(parent.Name),
		}
		if err := r.client.Get(context.Background(), key, gw); err != nil {
			r.log.Error(err, "failed to get parent Gateway for ListenerSet",
				"namespace", ls.Namespace, "name", ls.Name)
			continue
		}
		if r.validateGatewayForReconcile(gw) {
			return true
		}
	}
	return false
}

func (r *gatewayAPIReconciler) isSecurityPolicyReferencingSecret(nsName *types.NamespacedName) bool {
	spList := &egv1a1.SecurityPolicyList{}
	if err := r.client.List(context.Background(), spList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretSecurityPolicyIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated SecurityPolicies")
		return false
	}

	return len(spList.Items) > 0
}

func (r *gatewayAPIReconciler) isCtpReferencingSecret(nsName *types.NamespacedName) bool {
	ctpList := &egv1a1.ClientTrafficPolicyList{}
	if err := r.client.List(context.Background(), ctpList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretCtpIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated ClientTrafficPolicies")
		return false
	}

	return len(ctpList.Items) > 0
}

func (r *gatewayAPIReconciler) isOIDCHMACSecret(nsName *types.NamespacedName) bool {
	oidcHMACSecret := types.NamespacedName{
		Namespace: r.namespace,
		Name:      oidcHMACSecretName,
	}
	return *nsName == oidcHMACSecret
}

func (r *gatewayAPIReconciler) isEnvoyTLSSecret(nsName *types.NamespacedName) bool {
	envoyTLSSecret := types.NamespacedName{
		Namespace: r.namespace,
		Name:      envoyTLSSecretName,
	}
	return *nsName == envoyTLSSecret
}

// isRateLimitService returns true if nsName is the in-cluster envoy-ratelimit
// Service, and global rate limiting is configured. The gatewayapi translator
// discovers this Service's endpoints to build an EDS-based ratelimit_cluster,
// so changes to it (or its EndpointSlices, see validateEndpointSliceForReconcile)
// must trigger reconciliation even though nothing references it as a backendRef.
func (r *gatewayAPIReconciler) isRateLimitService(nsName *types.NamespacedName) bool {
	if r.envoyGateway == nil || r.envoyGateway.RateLimit == nil {
		return false
	}
	rateLimitService := types.NamespacedName{
		Namespace: r.namespace,
		Name:      rateLimitServiceName,
	}
	return *nsName == rateLimitService
}

// validateServiceForReconcile tries finding the owning Gateway of the Service
// if it exists, finds the Gateway's Deployment, and further updates the Gateway
// status Ready condition. All Services are pushed for reconciliation.
func (r *gatewayAPIReconciler) validateServiceForReconcile(obj client.Object) bool {
	ctx := context.Background()
	svc, ok := obj.(*corev1.Service)
	if !ok {
		r.log.Info("unexpected object type, bypassing reconciliation", "object", obj)
		return false
	}
	labels := svc.GetLabels()

	// Check if the Service belongs to a Gateway, if so, update the Gateway status.
	gtw := r.findOwningGateway(ctx, labels)
	if gtw != nil {
		r.updateGatewayStatus(gtw)
		return false
	}

	// Merged gateways will have only this label, update status of all Gateways under found GatewayClass.
	gcName, ok := labels[gatewayapi.OwningGatewayClassLabel]
	if ok && r.isGatewayClassMerged(gcName) {
		if err := r.updateStatusForGatewaysUnderGatewayClass(ctx, gcName); err != nil {
			r.log.Info("no Gateways found under GatewayClass", "name", gcName)
			return false
		}
		return false
	}

	nsName := utils.NamespacedName(svc)
	if r.isRateLimitService(&nsName) {
		return true
	}

	if r.isRouteReferencingBackend(&nsName) {
		return true
	}

	if r.spCRDExists {
		if r.isSecurityPolicyReferencingBackend(&nsName) {
			return true
		}
	}

	if r.epCRDExists {
		if r.isEnvoyProxyReferencingBackend(&nsName) {
			return true
		}
	}

	if r.eepCRDExists {
		if r.isEnvoyExtensionPolicyReferencingBackend(&nsName) {
			return true
		}
	}

	return r.isServiceReferencedByBackend(&nsName)
}

// validateBackendForReconcile tries finding the owning Gateway of the Backend
// if it exists, finds the Gateway's Deployment, and further updates the Gateway
// status Ready condition. All Services are pushed for reconciliation.
func (r *gatewayAPIReconciler) validateBackendForReconcile(obj client.Object) bool {
	be, ok := obj.(*egv1a1.Backend)
	if !ok {
		r.log.Info("unexpected object type, bypassing reconciliation", "object", obj)
		return false
	}

	nsName := utils.NamespacedName(be)
	if r.isRouteReferencingBackend(&nsName) {
		return true
	}

	if r.spCRDExists {
		if r.isSecurityPolicyReferencingBackend(&nsName) {
			return true
		}
	}

	if r.epCRDExists {
		if r.isEnvoyProxyReferencingBackend(&nsName) {
			return true
		}
	}

	if r.eepCRDExists {
		if r.isEnvoyExtensionPolicyReferencingBackend(&nsName) {
			return true
		}
	}

	return false
}

func (r *gatewayAPIReconciler) isSecurityPolicyReferencingBackend(nsName *types.NamespacedName) bool {
	spList := &egv1a1.SecurityPolicyList{}
	if err := r.client.List(context.Background(), spList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(backendSecurityPolicyIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated SecurityPolicies")
		return false
	}

	return len(spList.Items) > 0
}

// isServiceReferencedByBackend returns true if a KubernetesService Backend that points at
// the named Service is referenced by a route or policy, so the Service is part of the resource tree.
func (r *gatewayAPIReconciler) isServiceReferencedByBackend(nsName *types.NamespacedName) bool {
	if r.backendAPIDisabled() {
		return false
	}

	backendList := &egv1a1.BackendList{}
	if err := r.client.List(context.Background(), backendList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(serviceBackendIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated Backends")
		return false
	}

	for i := range backendList.Items {
		if r.validateBackendForReconcile(&backendList.Items[i]) {
			return true
		}
	}
	return false
}

// validateServiceImportForReconcile tries finding the owning Gateway of the ServiceImport
// if it exists, finds the Gateway's Deployment, and further updates the Gateway
// status Ready condition. All Services are pushed for reconciliation.
func (r *gatewayAPIReconciler) validateServiceImportForReconcile(obj client.Object) bool {
	svcImport, ok := obj.(*mcsapiv1a1.ServiceImport)
	if !ok {
		r.log.Info("unexpected object type, bypassing reconciliation", "object", obj)
		return false
	}

	nsName := utils.NamespacedName(svcImport)
	if r.isRouteReferencingBackend(&nsName) {
		return true
	}

	if r.spCRDExists {
		if r.isSecurityPolicyReferencingBackend(&nsName) {
			return true
		}
	}

	if r.eepCRDExists {
		if r.isEnvoyExtensionPolicyReferencingBackend(&nsName) {
			return true
		}
	}

	return false
}

// isRouteReferencingBackend returns true if the backend(service and serviceImport) is referenced by any of the xRoutes
// in the system, else returns false.
func (r *gatewayAPIReconciler) isRouteReferencingBackend(nsName *types.NamespacedName) bool {
	ctx := context.Background()
	httpRouteList := &gwapiv1.HTTPRouteList{}
	if err := r.client.List(ctx, httpRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(backendHTTPRouteIndex, nsName.String()),
	}); err != nil && !kerrors.IsNotFound(err) {
		r.log.Error(err, "failed to find associated HTTPRoutes")
		return false
	}
	if len(httpRouteList.Items) > 0 {
		return true
	}

	if r.grpcRouteCRDExists {
		grpcRouteList := &gwapiv1.GRPCRouteList{}
		if err := r.client.List(ctx, grpcRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(backendGRPCRouteIndex, nsName.String()),
		}); err != nil && !kerrors.IsNotFound(err) {
			r.log.Error(err, "failed to find associated GRPCRoutes")
			return false
		}
		if len(grpcRouteList.Items) > 0 {
			return true
		}
	}

	if r.tlsRouteCRDExists {
		tlsRouteList := &gwapiv1.TLSRouteList{}
		if err := r.client.List(ctx, tlsRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(backendTLSRouteIndex, nsName.String()),
		}); err != nil && !kerrors.IsNotFound(err) {
			r.log.Error(err, "failed to find associated TLSRoutes")
			return false
		}
		if len(tlsRouteList.Items) > 0 {
			return true
		}
	}

	if r.tcpRouteCRDExists {
		tcpRouteList := &gwapiv1.TCPRouteList{}
		if err := r.client.List(ctx, tcpRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(backendTCPRouteIndex, nsName.String()),
		}); err != nil && !kerrors.IsNotFound(err) {
			r.log.Error(err, "failed to find associated TCPRoutes")
			return false
		}
		if len(tcpRouteList.Items) > 0 {
			return true
		}
	}

	if r.udpRouteCRDExists {
		udpRouteList := &gwapiv1.UDPRouteList{}
		if err := r.client.List(ctx, udpRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(backendUDPRouteIndex, nsName.String()),
		}); err != nil && !kerrors.IsNotFound(err) {
			r.log.Error(err, "failed to find associated UDPRoutes")
			return false
		}
		if len(udpRouteList.Items) > 0 {
			return true
		}
	}

	return false
}

// endpointSliceBackendPredicate filters out EndpointSlice events that don't affect
// a referenced backend. An update is kept if either the old or the new slice
// belongs to one: when a slice is relabeled or detached, only the old slice still
// names the backend whose endpoints have to be removed.
func (r *gatewayAPIReconciler) endpointSliceBackendPredicate() predicate.TypedPredicate[*discoveryv1.EndpointSlice] {
	p := predicate.NewTypedPredicateFuncs(func(eps *discoveryv1.EndpointSlice) bool {
		return r.validateEndpointSliceForReconcile(eps)
	})
	p.UpdateFunc = func(e event.TypedUpdateEvent[*discoveryv1.EndpointSlice]) bool {
		return r.validateEndpointSliceForReconcile(e.ObjectNew) ||
			(!maps.Equal(e.ObjectNew.Labels, e.ObjectOld.Labels) && r.validateEndpointSliceForReconcile(e.ObjectOld))
	}
	return p
}

// validateEndpointSliceForReconcile returns true if the endpointSlice references
// a service that is referenced by a xRoute
func (r *gatewayAPIReconciler) validateEndpointSliceForReconcile(obj client.Object) bool {
	ep, ok := obj.(*discoveryv1.EndpointSlice)
	if !ok {
		r.log.Info("unexpected object type, bypassing reconciliation", "object", obj)
		return false
	}

	svcName, ok := ep.GetLabels()[discoveryv1.LabelServiceName]
	multiClusterSvcName, isMCS := ep.GetLabels()[mcsapiv1a1.LabelServiceName]
	if !ok && !isMCS {
		r.log.Info("endpointslice is missing kubernetes.io/service-name or multicluster.kubernetes.io/service-name label", "object", obj)
		return false
	}

	// A slice may carry both service-name labels (e.g. Cilium ClusterMesh MCS
	// slices); it is relevant if either the Service or the ServiceImport is.
	var backendNames []string
	if ok {
		backendNames = append(backendNames, svcName)
	}
	if isMCS {
		backendNames = append(backendNames, multiClusterSvcName)
	}
	for _, name := range backendNames {
		if r.isEndpointSliceBackendReferenced(&types.NamespacedName{Namespace: obj.GetNamespace(), Name: name}) {
			return true
		}
	}

	if r.isProxyServiceCluster(ep.GetLabels()) {
		return true
	}

	if r.isNodePortLocalEnvoyService(obj.GetNamespace(), svcName, ep.GetLabels()) {
		return true
	}

	return false
}

// isEndpointSliceBackendReferenced returns true if the named Service or
// ServiceImport is referenced by a rate limit config, route or policy.
func (r *gatewayAPIReconciler) isEndpointSliceBackendReferenced(nsName *types.NamespacedName) bool {
	if r.isRateLimitService(nsName) {
		return true
	}

	if r.isRouteReferencingBackend(nsName) {
		return true
	}

	if r.spCRDExists {
		if r.isSecurityPolicyReferencingBackend(nsName) {
			return true
		}
	}

	if r.epCRDExists {
		if r.isEnvoyProxyReferencingBackend(nsName) {
			return true
		}
	}

	if r.eepCRDExists {
		if r.isEnvoyExtensionPolicyReferencingBackend(nsName) {
			return true
		}
	}

	return r.isServiceReferencedByBackend(nsName)
}

// validateObjectForReconcile tries finding the owning Gateway of the Deployment or DaemonSet
// if it exists, finds the Gateway's Service, and further updates the Gateway
// status Ready condition. No Deployments or DaemonSets are pushed for reconciliation.
func (r *gatewayAPIReconciler) validateObjectForReconcile(obj client.Object) bool {
	ctx := context.Background()
	labels := obj.GetLabels()

	// Only objects in the configured namespace should be reconciled.
	if obj.GetNamespace() == r.namespace || r.gatewayNamespaceMode {
		// Check if the obj belongs to a Gateway, if so, update the Gateway status.
		gtw := r.findOwningGateway(ctx, labels)
		if gtw != nil {
			r.updateGatewayStatus(gtw)
			return false
		}
	}

	// Merged gateways will have only this label, update status of all Gateways under found GatewayClass.
	gcName, ok := labels[gatewayapi.OwningGatewayClassLabel]
	if ok && r.isGatewayClassMerged(gcName) {
		if err := r.updateStatusForGatewaysUnderGatewayClass(ctx, gcName); err != nil {
			r.log.Info("no Gateways found under GatewayClass", "name", gcName)
			return false
		}
		return false
	}

	// There is no need to reconcile the object any further.
	return false
}

func envoyObjectNamespace(r *gatewayAPIReconciler, gateway *gwapiv1.Gateway) string {
	if r.gatewayNamespaceMode {
		return gateway.Namespace
	}
	return r.namespace
}

// envoyObjectForGateway returns the Envoy Deployment or DaemonSet, returning nil if neither exists.
func (r *gatewayAPIReconciler) envoyObjectForGateway(ctx context.Context, gateway *gwapiv1.Gateway) (client.Object, error) {
	// Helper func to list and return the first object from results
	merged := r.isGatewayClassMerged(string(gateway.Spec.GatewayClassName))

	listResource := func(list client.ObjectList) (client.Object, error) {
		if err := r.client.List(ctx, list, &client.ListOptions{
			LabelSelector: labels.SelectorFromSet(gatewayapi.OwnerLabels(gateway, merged)),
			Namespace:     envoyObjectNamespace(r, gateway),
		}); err != nil {
			if !kerrors.IsNotFound(err) {
				return nil, err
			}
		}
		items, err := meta.ExtractList(list)
		if err != nil || len(items) == 0 {
			return nil, nil
		}
		return items[0].(client.Object), nil
	}

	// Check for Deployment
	deployments := &appsv1.DeploymentList{}
	if obj, err := listResource(deployments); obj != nil || err != nil {
		return obj, err
	}

	// Check for DaemonSet
	daemonsets := &appsv1.DaemonSetList{}
	if obj, err := listResource(daemonsets); obj != nil || err != nil {
		return obj, err
	}

	return nil, nil
}

// envoyServiceForGateway returns the Envoy service, returning nil if the service doesn't exist.
func (r *gatewayAPIReconciler) envoyServiceForGateway(ctx context.Context, gateway *gwapiv1.Gateway) (*corev1.Service, error) {
	var services corev1.ServiceList
	merged := r.isGatewayClassMerged(string(gateway.Spec.GatewayClassName))
	labelSelector := labels.SelectorFromSet(labels.Set(gatewayapi.OwnerLabels(gateway, merged)))
	if err := r.client.List(ctx, &services, &client.ListOptions{
		LabelSelector: labelSelector,
		Namespace:     envoyObjectNamespace(r, gateway),
	}); err != nil {
		if kerrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(services.Items) == 0 {
		return nil, nil
	}
	return &services.Items[0], nil
}

// findOwningGateway finds a Gateway using the provided labels.
// Returns the Gateway only if it belongs to this controller, or nil otherwise.
func (r *gatewayAPIReconciler) findOwningGateway(ctx context.Context, labels map[string]string) *gwapiv1.Gateway {
	gwName, ok := labels[gatewayapi.OwningGatewayNameLabel]
	if !ok {
		return nil
	}

	gwNamespace, ok := labels[gatewayapi.OwningGatewayNamespaceLabel]
	if !ok {
		return nil
	}

	gatewayKey := types.NamespacedName{Namespace: gwNamespace, Name: gwName}
	gtw := new(gwapiv1.Gateway)
	if err := r.client.Get(ctx, gatewayKey, gtw); err != nil {
		r.log.Info("gateway not found", "namespace", gtw.Namespace, "name", gtw.Name)
		return nil
	}

	if !r.validateGatewayForReconcile(gtw) {
		return nil
	}

	return gtw
}

// updateStatusForGatewaysUnderGatewayClass updates status of all Gateways under the GatewayClass.
func (r *gatewayAPIReconciler) updateStatusForGatewaysUnderGatewayClass(ctx context.Context, gatewayClassName string) error {
	gateways := new(gwapiv1.GatewayList)
	if err := r.client.List(ctx, gateways, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(classGatewayIndex, gatewayClassName),
	}); err != nil {
		return err
	}

	if len(gateways.Items) == 0 {
		return fmt.Errorf("no gateways found for gatewayclass: %s", gatewayClassName)
	}

	for i := range gateways.Items {
		gateway := &gateways.Items[i]
		r.updateGatewayStatus(gateway)
	}

	return nil
}

// updateGatewayStatus triggers a status update for the Gateway.
func (r *gatewayAPIReconciler) updateGatewayStatus(gateway *gwapiv1.Gateway) {
	gwName := utils.NamespacedName(gateway)
	status := &gateway.Status
	// Use the existing status if it exists to avoid losing the status calculated by the Gateway API translator.
	if existing, ok := r.resources.GatewayStatuses.Load(gwName); ok {
		status = existing
	}

	// Since the status does not reflect the actual changed status, we need to delete it first
	// to prevent it from being considered unchanged. This ensures that subscribers receive the update event.
	r.resources.GatewayStatuses.Delete(gwName)
	// The status that is stored in the GatewayStatuses GatewayStatuses is solely used to trigger the status updater
	// and does not reflect the real changed status.
	//
	// The status updater will check the Envoy Proxy service to get the addresses of the Gateway,
	// and check the Envoy Proxy Deployment/DaemonSet to get the status of the Gateway workload.
	r.resources.GatewayStatuses.Store(gwName, status)
}

func (r *gatewayAPIReconciler) handleNode(obj client.Object) bool {
	ctx := context.Background()
	node, ok := obj.(*corev1.Node)
	if !ok {
		r.log.Info("unexpected object type, bypassing reconciliation", "object", obj)
		return false
	}

	key := types.NamespacedName{Name: node.Name}
	if err := r.client.Get(ctx, key, node); err != nil {
		if kerrors.IsNotFound(err) {
			r.store.removeNode(node)
			return true
		}
		r.log.Error(err, "unable to find node", "name", node.Name)
		return false
	}

	r.store.addNode(node)
	return true
}

// validateConfigMapForReconcile checks whether the ConfigMap belongs to a valid EG resource.
func (r *gatewayAPIReconciler) validateConfigMapForReconcile(obj client.Object) bool {
	configMap, ok := obj.(*corev1.ConfigMap)
	if !ok {
		r.log.Info("unexpected object type, bypassing reconciliation", "object", obj)
		return false
	}

	cmNsName := utils.NamespacedName(configMap)
	if r.isGatewayReferencingConfigMap(&cmNsName) {
		return true
	}

	if r.ctpCRDExists {
		ctpList := &egv1a1.ClientTrafficPolicyList{}
		if err := r.client.List(context.Background(), ctpList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(configMapCtpIndex, utils.NamespacedName(configMap).String()),
		}); err != nil {
			r.log.Error(err, "unable to find associated ClientTrafficPolicy")
			return false
		}

		if len(ctpList.Items) > 0 {
			return true
		}
	}

	if r.btlsCRDExists {
		btlsList := &gwapiv1.BackendTLSPolicyList{}
		if err := r.client.List(context.Background(), btlsList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(configMapBtlsIndex, utils.NamespacedName(configMap).String()),
		}); err != nil {
			r.log.Error(err, "unable to find associated BackendTLSPolicy")
			return false
		}

		if len(btlsList.Items) > 0 {
			return true
		}
	}

	if r.btpCRDExists {
		btpList := &egv1a1.BackendTrafficPolicyList{}
		if err := r.client.List(context.Background(), btpList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(configMapBtpIndex, utils.NamespacedName(configMap).String()),
		}); err != nil {
			r.log.Error(err, "unable to find associated BackendTrafficPolicy")
			return false
		}

		if len(btpList.Items) > 0 {
			return true
		}
	}

	if r.eepCRDExists {
		eepList := &egv1a1.EnvoyExtensionPolicyList{}
		if err := r.client.List(context.Background(), eepList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(configMapEepIndex, utils.NamespacedName(configMap).String()),
		}); err != nil {
			r.log.Error(err, "unable to find associated EnvoyExtensionPolicy")
			return false
		}

		if len(eepList.Items) > 0 {
			return true
		}
	}

	if r.hrfCRDExists {
		routeFilterList := &egv1a1.HTTPRouteFilterList{}
		if err := r.client.List(context.Background(), routeFilterList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(configMapHTTPRouteFilterIndex, utils.NamespacedName(configMap).String()),
		}); err != nil {
			r.log.Error(err, "unable to find associated HTTPRouteFilter")
			return false
		}

		if len(routeFilterList.Items) > 0 {
			return true
		}
	}

	if r.spCRDExists {
		spList := &egv1a1.SecurityPolicyList{}
		if err := r.client.List(context.Background(), spList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(configMapSecurityPolicyIndex, utils.NamespacedName(configMap).String()),
		}); err != nil {
			r.log.Error(err, "unable to find associated SecurityPolicy")
			return false
		}

		if len(spList.Items) > 0 {
			return true
		}
	}

	if !r.backendAPIDisabled() {
		backendList := &egv1a1.BackendList{}
		if err := r.client.List(context.Background(), backendList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(configMapBackendIndex, utils.NamespacedName(configMap).String()),
		}); err != nil {
			r.log.Error(err, "unable to find associated Backend")
			return false
		}

		if len(backendList.Items) > 0 {
			return true
		}
	}

	return false
}

func (r *gatewayAPIReconciler) isEnvoyExtensionPolicyReferencingBackend(nsName *types.NamespacedName) bool {
	spList := &egv1a1.EnvoyExtensionPolicyList{}
	if err := r.client.List(context.Background(), spList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(backendEnvoyExtensionPolicyIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated EnvoyExtensionPolicies")
		return false
	}

	return len(spList.Items) > 0
}

func (r *gatewayAPIReconciler) isEnvoyProxyReferencingBackend(nn *types.NamespacedName) bool {
	if r.isDefaultEnvoyProxyReferencingBackend(nn) {
		return true
	}

	proxyList := &egv1a1.EnvoyProxyList{}
	if err := r.client.List(context.Background(), proxyList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(backendEnvoyProxyTelemetryIndex, nn.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated EnvoyProxies")
		return false
	}

	return len(proxyList.Items) > 0
}

// isDefaultEnvoyProxyReferencingBackend returns true if the EnvoyProxy default spec from the
// EnvoyGateway configuration has a Telemetry backendRef to the named backend. The default spec
// isn't an object in the cluster, so it isn't covered by the EnvoyProxy index. Its backendRefs
// are used by Gateways without an EnvoyProxy and inherited by merged EnvoyProxies.
//
// A backendRef without a namespace resolves to the namespace of the EnvoyProxy it's merged
// into, so it matches the named backend in any namespace.
func (r *gatewayAPIReconciler) isDefaultEnvoyProxyReferencingBackend(nn *types.NamespacedName) bool {
	if r.envoyGateway == nil || r.envoyGateway.EnvoyProxy == nil {
		return false
	}

	defaultProxy := &egv1a1.EnvoyProxy{Spec: *r.envoyGateway.EnvoyProxy}
	unqualified := types.NamespacedName{Name: nn.Name}.String()
	for _, ref := range backendEnvoyProxyTelemetryIndexFunc(defaultProxy) {
		if ref == nn.String() || ref == unqualified {
			return true
		}
	}

	return false
}

func (r *gatewayAPIReconciler) isExtensionPolicyReferencingSecret(nsName *types.NamespacedName) bool {
	eepList := &egv1a1.EnvoyExtensionPolicyList{}
	if err := r.client.List(context.Background(), eepList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(secretEnvoyExtensionPolicyIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated ExtensionPolicies")
		return false
	}

	return len(eepList.Items) > 0
}

// isRouteReferencingHTTPRouteFilter returns true if the HTTPRouteFilter is referenced by an HTTPRoute or GRPCRoute
func (r *gatewayAPIReconciler) isRouteReferencingHTTPRouteFilter(nsName *types.NamespacedName) bool {
	ctx := context.Background()
	httpRouteList := &gwapiv1.HTTPRouteList{}
	if err := r.client.List(ctx, httpRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(httpRouteFilterHTTPRouteIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated HTTPRoutes")
		return false
	}
	if len(httpRouteList.Items) != 0 {
		return true
	}

	if !r.grpcRouteCRDExists {
		return false
	}

	grpcRouteList := &gwapiv1.GRPCRouteList{}
	if err := r.client.List(ctx, grpcRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(httpRouteFilterGRPCRouteIndex, nsName.String()),
	}); err != nil {
		r.log.Error(err, "unable to find associated GRPCRoutes")
		return false
	}

	return len(grpcRouteList.Items) != 0
}

// isNodePortLocalEnvoyService returns true if the named service is a NodePort
// service with externalTrafficPolicy: Local that is owned by an Envoy gateway
func (r *gatewayAPIReconciler) isNodePortLocalEnvoyService(namespace, name string, epLabels map[string]string) bool {
	if r.findOwningGateway(context.Background(), epLabels) == nil {
		return false
	}
	svc := &corev1.Service{}
	if err := r.client.Get(context.Background(), types.NamespacedName{Namespace: namespace, Name: name}, svc); err != nil {
		return false
	}
	return svc.Spec.Type == corev1.ServiceTypeNodePort &&
		svc.Spec.ExternalTrafficPolicy == corev1.ServiceExternalTrafficPolicyTypeLocal
}

// isProxyServiceCluster returns true if the provided labels reference an owning Gateway or GatewayClass
func (r *gatewayAPIReconciler) isProxyServiceCluster(labels map[string]string) bool {
	// Skip processing if topology injector is disabled
	if r.envoyGateway != nil && apihelpers.TopologyInjectorDisabled(r.envoyGateway) {
		return false
	}

	if gtw := r.findOwningGateway(context.Background(), labels); gtw != nil {
		return true
	}

	gcName, ok := labels[gatewayapi.OwningGatewayClassLabel]
	if ok && r.isGatewayClassMerged(gcName) {
		return true
	}

	return false
}

// validateHTTPRouteFilterForReconcile tries finding the referencing HTTPRoute of the filter
func (r *gatewayAPIReconciler) validateHTTPRouteFilterForReconcile(obj client.Object) bool {
	hrf, ok := obj.(*egv1a1.HTTPRouteFilter)
	if !ok {
		r.log.Info("unexpected object type, bypassing reconciliation", "object", obj)
		return false
	}

	nsName := utils.NamespacedName(hrf)
	return r.isRouteReferencingHTTPRouteFilter(&nsName)
}

func commonPredicates[T client.Object]() []predicate.TypedPredicate[T] {
	return []predicate.TypedPredicate[T]{
		metadataPredicate[T](),
	}
}

func metadataPredicate[T client.Object]() predicate.TypedPredicate[T] {
	return predicate.Or(predicate.TypedGenerationChangedPredicate[T]{},
		predicate.TypedLabelChangedPredicate[T]{},
		predicate.TypedAnnotationChangedPredicate[T]{},
	)
}
