// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
)

const (
	classGatewayIndex                = "classGatewayIndex"
	gatewayTLSRouteIndex             = "gatewayTLSRouteIndex"
	gatewayHTTPRouteIndex            = "gatewayHTTPRouteIndex"
	listenerSetHTTPRouteIndex        = "listenerSetHTTPRouteIndex"
	listenerSetGRPCRouteIndex        = "listenerSetGRPCRouteIndex"
	listenerSetTLSRouteIndex         = "listenerSetTLSRouteIndex"
	listenerSetTCPRouteIndex         = "listenerSetTCPRouteIndex"
	listenerSetUDPRouteIndex         = "listenerSetUDPRouteIndex"
	gatewayListenerSetIndex          = "gatewayListenerSetIndex"
	gatewayGRPCRouteIndex            = "gatewayGRPCRouteIndex"
	gatewayTCPRouteIndex             = "gatewayTCPRouteIndex"
	gatewayUDPRouteIndex             = "gatewayUDPRouteIndex"
	secretGatewayIndex               = "secretGatewayIndex"
	configMapGatewayIndex            = "configMapGatewayIndex"
	secretListenerSetIndex           = "secretListenerSetIndex"
	refGrantFromNamespaceToKindIndex = "refGrantFromNamespaceToKindIndex"
	backendHTTPRouteIndex            = "backendHTTPRouteIndex"
	backendGRPCRouteIndex            = "backendGRPCRouteIndex"
	backendTLSRouteIndex             = "backendTLSRouteIndex"
	backendTCPRouteIndex             = "backendTCPRouteIndex"
	backendUDPRouteIndex             = "backendUDPRouteIndex"
	serviceEndpointSliceIndex        = "serviceEndpointSliceIndex"
	serviceImportEndpointSliceIndex  = "serviceImportEndpointSliceIndex"
	secretSecurityPolicyIndex        = "secretSecurityPolicyIndex"
	backendSecurityPolicyIndex       = "backendSecurityPolicyIndex"
	serviceBackendIndex              = "serviceBackendIndex"
	configMapSecurityPolicyIndex     = "configMapSecurityPolicyIndex"
	configMapCtpIndex                = "configMapCtpIndex"
	secretCtpIndex                   = "secretCtpIndex"
	configMapBackendIndex            = "configMapBackendIndex"
	secretBackendIndex               = "secretBackendIndex"
	secretBtlsIndex                  = "secretBtlsIndex"
	configMapBtlsIndex               = "configMapBtlsIndex"
	backendEnvoyExtensionPolicyIndex = "backendEnvoyExtensionPolicyIndex"
	backendEnvoyProxyTelemetryIndex  = "backendEnvoyProxyTelemetryIndex"
	secretEnvoyProxyIndex            = "secretEnvoyProxyIndex"
	secretEnvoyExtensionPolicyIndex  = "secretEnvoyExtensionPolicyIndex"
	httpRouteFilterHTTPRouteIndex    = "httpRouteFilterHTTPRouteIndex"
	httpRouteFilterGRPCRouteIndex    = "httpRouteFilterGRPCRouteIndex"
	configMapBtpIndex                = "configMapBtpIndex"
	configMapEepIndex                = "configMapEepIndex"
	configMapHTTPRouteFilterIndex    = "configMapHTTPRouteFilterIndex"
	secretHTTPRouteFilterIndex       = "secretHTTPRouteFilterIndex"
	// namespaceSelectorPolicyIndex holds the policies that select their targets by namespace labels.
	namespaceSelectorPolicyIndex = "namespaceSelectorPolicyIndex"
	// namespaceSelectorPolicyIndexKey is the only key of namespaceSelectorPolicyIndex.
	namespaceSelectorPolicyIndexKey = "true"
	// ClusterTrustBundle related indexers
	clusterTrustBundleEepIndex     = "clusterTrustBundleEepIndex"
	clusterTrustBundleBackendIndex = "clusterTrustBundleBackendIndex"
	clusterTrustBundleBtlsIndex    = "clusterTrustBundleBtlsIndex"
	clusterTrustBundleCtpIndex     = "clusterTrustBundleCtpIndex"
	clusterTrustBundleGatewayIndex = "clusterTrustBundleGatewayIndex"
)

func addReferenceGrantIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1b1.ReferenceGrant{}, refGrantFromNamespaceToKindIndex, getReferenceGrantIndexerFunc); err != nil {
		return err
	}
	return nil
}

// getReferenceGrantIndexerFunc indexes a ReferenceGrant by every "<from namespace>/<to kind>" pair
// it allows (see refGrantFromNamespaceToKey). A common pattern is a shared namespace with a grant
// per namespace that references it, so keying by the to kind alone would still return all of them.
func getReferenceGrantIndexerFunc(rawObj client.Object) []string {
	refGrant := rawObj.(*gwapiv1b1.ReferenceGrant)
	keys := sets.New[string]()
	for _, from := range refGrant.Spec.From {
		for _, to := range refGrant.Spec.To {
			keys.Insert(refGrantFromNamespaceToKey(string(from.Namespace), string(to.Kind)))
		}
	}
	return sets.List(keys)
}

// refGrantFromNamespaceToKey returns the refGrantFromNamespaceToKindIndex key for references from
// fromNamespace to resources of toKind.
func refGrantFromNamespaceToKey(fromNamespace, toKind string) string {
	return fromNamespace + "/" + toKind
}

func addEndpointSliceIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &discoveryv1.EndpointSlice{}, serviceImportEndpointSliceIndex, serviceImportEndpointSliceIndexFunc); err != nil {
		return err
	}
	return nil
}

func serviceEndpointSliceIndexFunc(rawObj client.Object) []string {
	return backendEndpointSliceIndexFunc(rawObj, discoveryv1.LabelServiceName)
}

func serviceImportEndpointSliceIndexFunc(rawObj client.Object) []string {
	return backendEndpointSliceIndexFunc(rawObj, mcsapiv1a1.LabelServiceName)
}

func backendEndpointSliceIndexFunc(rawObj client.Object, label string) []string {
	endpointSlice := rawObj.(*discoveryv1.EndpointSlice)
	name := endpointSlice.GetLabels()[label]
	if name == "" {
		return nil
	}
	return []string{name}
}

// addHTTPRouteIndexers adds indexing on HTTPRoute.
//   - For Service, ServiceImports and Backend objects that are referenced in HTTPRoute objects via `.spec.rules.backendRefs`.
//     This helps in querying for HTTPRoutes that are affected by a particular Service CRUD.
func addHTTPRouteIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.HTTPRoute{}, gatewayHTTPRouteIndex, gatewayHTTPRouteIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.HTTPRoute{}, listenerSetHTTPRouteIndex, listenerSetHTTPRouteIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.HTTPRoute{}, httpRouteFilterHTTPRouteIndex, httpRouteFilterHTTPRouteIndexFunc); err != nil {
		return err
	}

	return nil
}

func addListenerSetIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.ListenerSet{}, gatewayListenerSetIndex, gatewayListenerSetIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.ListenerSet{}, secretListenerSetIndex, secretListenerSetIndexFunc); err != nil {
		return err
	}
	return nil
}

func gatewayListenerSetIndexFunc(rawObj client.Object) []string {
	parent := rawObj.(*gwapiv1.ListenerSet).Spec.ParentRef
	if parent.Kind == nil || string(*parent.Kind) == resource.KindGateway {
		// If an explicit Gateway namespace is not provided, use the ListenerSet namespace to
		// lookup the provided Gateway Name.
		return []string{
			types.NamespacedName{
				Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, rawObj.GetNamespace()),
				Name:      string(parent.Name),
			}.String(),
		}
	}

	return nil
}

func gatewayHTTPRouteIndexFunc(rawObj client.Object) []string {
	httproute := rawObj.(*gwapiv1.HTTPRoute)
	var gateways []string
	for _, parent := range httproute.Spec.ParentRefs {
		if parent.Kind == nil || string(*parent.Kind) == resource.KindGateway {
			// If an explicit Gateway namespace is not provided, use the HTTPRoute namespace to
			// lookup the provided Gateway Name.
			gateways = append(gateways,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, httproute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return gateways
}

func listenerSetHTTPRouteIndexFunc(rawObj client.Object) []string {
	httproute := rawObj.(*gwapiv1.HTTPRoute)
	listenerSets := make([]string, 0, len(httproute.Spec.ParentRefs))
	for _, parent := range httproute.Spec.ParentRefs {
		if parent.Group != nil && string(*parent.Group) == gwapiv1.GroupVersion.Group &&
			parent.Kind != nil && string(*parent.Kind) == resource.KindListenerSet {
			listenerSets = append(listenerSets,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, httproute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return listenerSets
}

// isRouteBackendKind returns true if a route backendRef of the given kind is indexed,
// so that changes to the backend and its EndpointSlices reconcile the route.
func isRouteBackendKind(kind *gwapiv1.Kind) bool {
	switch ptr.Deref(kind, resource.KindService) {
	case resource.KindService, resource.KindServiceImport, egv1a1.KindBackend:
		return true
	default:
		return false
	}
}

func backendHTTPRouteIndexFunc(rawObj client.Object) []string {
	httproute := rawObj.(*gwapiv1.HTTPRoute)
	var backendRefs []string
	for _, rule := range httproute.Spec.Rules {
		for _, backend := range rule.BackendRefs {
			if isRouteBackendKind(backend.Kind) {
				backendRefs = append(backendRefs,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(backend.Namespace, httproute.Namespace),
						Name:      string(backend.Name),
					}.String(),
				)
			}
		}

		// Check for a RequestMirror filter to also include the backendRef from that filter
		for _, filter := range rule.Filters {
			if filter.Type != gwapiv1.HTTPRouteFilterRequestMirror {
				continue
			}

			mirrorBackendRef := filter.RequestMirror.BackendRef

			backendRefs = append(backendRefs,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(mirrorBackendRef.Namespace, httproute.Namespace),
					Name:      string(mirrorBackendRef.Name),
				}.String(),
			)
		}
	}
	return backendRefs
}

func httpRouteFilterHTTPRouteIndexFunc(rawObj client.Object) []string {
	httproute := rawObj.(*gwapiv1.HTTPRoute)
	httpRouteFilterRefs := make(map[string]struct{})
	for _, rule := range httproute.Spec.Rules {
		for _, filter := range rule.Filters {
			if gatewayapi.IsHTTPRouteFilterRef(filter.ExtensionRef) {
				httpRouteFilterRefs[types.NamespacedName{
					Namespace: httproute.Namespace,
					Name:      string(filter.ExtensionRef.Name),
				}.String()] = struct{}{}
			}
		}
		for _, backendRef := range rule.BackendRefs {
			for _, filter := range backendRef.Filters {
				if gatewayapi.IsHTTPRouteFilterRef(filter.ExtensionRef) {
					httpRouteFilterRefs[types.NamespacedName{
						Namespace: httproute.Namespace,
						Name:      string(filter.ExtensionRef.Name),
					}.String()] = struct{}{}
				}
			}
		}
	}
	refs := make([]string, 0, len(httpRouteFilterRefs))
	for ref := range httpRouteFilterRefs {
		refs = append(refs, ref)
	}
	return refs
}

func httpRouteFilterGRPCRouteIndexFunc(rawObj client.Object) []string {
	grpcroute := rawObj.(*gwapiv1.GRPCRoute)
	httpRouteFilterRefs := make(map[string]struct{})
	// HTTPRouteFilter is only supported at the rule level for GRPCRoute, so
	// backendRef-level filters are intentionally not indexed.
	for _, rule := range grpcroute.Spec.Rules {
		for _, filter := range rule.Filters {
			if gatewayapi.IsHTTPRouteFilterRef(filter.ExtensionRef) {
				httpRouteFilterRefs[types.NamespacedName{
					Namespace: grpcroute.Namespace,
					Name:      string(filter.ExtensionRef.Name),
				}.String()] = struct{}{}
			}
		}
	}
	refs := make([]string, 0, len(httpRouteFilterRefs))
	for ref := range httpRouteFilterRefs {
		refs = append(refs, ref)
	}
	return refs
}

func addEnvoyProxyIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.EnvoyProxy{}, backendEnvoyProxyTelemetryIndex, backendEnvoyProxyTelemetryIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.EnvoyProxy{}, secretEnvoyProxyIndex, secretEnvoyProxyIndexFunc); err != nil {
		return err
	}

	return nil
}

func backendEnvoyProxyTelemetryIndexFunc(rawObj client.Object) []string {
	ep := rawObj.(*egv1a1.EnvoyProxy)

	refs := sets.New[string]()
	refs.Insert(accessLogRefs(ep)...)
	refs.Insert(metricRefs(ep)...)
	refs.Insert(traceRefs(ep)...)

	return refs.UnsortedList()
}

func secretEnvoyProxyIndexFunc(rawObj client.Object) []string {
	ep := rawObj.(*egv1a1.EnvoyProxy)
	var secretReferences []string
	if ep.Spec.BackendTLS != nil {
		if ep.Spec.BackendTLS.ClientCertificateRef != nil {
			if *ep.Spec.BackendTLS.ClientCertificateRef.Kind == resource.KindSecret {
				secretReferences = append(secretReferences,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(ep.Spec.BackendTLS.ClientCertificateRef.Namespace, ep.Namespace),
						Name:      string(ep.Spec.BackendTLS.ClientCertificateRef.Name),
					}.String())
			}
		}
	}
	return secretReferences
}

func accessLogRefs(ep *egv1a1.EnvoyProxy) []string {
	var refs []string

	if ep.Spec.Telemetry == nil || ep.Spec.Telemetry.AccessLog == nil {
		return refs
	}

	for _, setting := range ep.Spec.Telemetry.AccessLog.Settings {
		for _, sink := range setting.Sinks {
			var backendRefs []egv1a1.BackendRef
			if sink.OpenTelemetry != nil {
				backendRefs = append(backendRefs, sink.OpenTelemetry.BackendRefs...)
			}

			if sink.ALS != nil {
				backendRefs = append(backendRefs, sink.ALS.BackendRefs...)
			}

			for _, ref := range backendRefs {
				refs = append(refs,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(ref.Namespace, ep.Namespace),
						Name:      string(ref.Name),
					}.String(),
				)
			}
		}
	}

	return refs
}

func metricRefs(ep *egv1a1.EnvoyProxy) []string {
	var refs []string

	if ep.Spec.Telemetry == nil || ep.Spec.Telemetry.Metrics == nil {
		return refs
	}

	for _, sink := range ep.Spec.Telemetry.Metrics.Sinks {
		if sink.OpenTelemetry != nil {
			for _, backend := range sink.OpenTelemetry.BackendRefs {
				refs = append(refs,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(backend.Namespace, ep.Namespace),
						Name:      string(backend.Name),
					}.String(),
				)
			}
		}
	}

	return refs
}

func traceRefs(ep *egv1a1.EnvoyProxy) []string {
	var refs []string

	if ep.Spec.Telemetry == nil || ep.Spec.Telemetry.Tracing == nil {
		return refs
	}

	for _, ref := range ep.Spec.Telemetry.Tracing.Provider.BackendRefs {
		refs = append(refs,
			types.NamespacedName{
				Namespace: gatewayapi.NamespaceDerefOr(ref.Namespace, ep.Namespace),
				Name:      string(ref.Name),
			}.String(),
		)
	}

	return refs
}

// addGRPCRouteIndexers adds indexing on GRPCRoute, for Service objects that are
// referenced in GRPCRoute objects via `.spec.rules.backendRefs`. This helps in
// querying for GRPCRoutes that are affected by a particular Service CRUD.
func addGRPCRouteIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.GRPCRoute{}, gatewayGRPCRouteIndex, gatewayGRPCRouteIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.GRPCRoute{}, listenerSetGRPCRouteIndex, listenerSetGRPCRouteIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.GRPCRoute{}, backendGRPCRouteIndex, backendGRPCRouteIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.GRPCRoute{}, httpRouteFilterGRPCRouteIndex, httpRouteFilterGRPCRouteIndexFunc); err != nil {
		return err
	}

	return nil
}

func listenerSetGRPCRouteIndexFunc(rawObj client.Object) []string {
	grpcRoute := rawObj.(*gwapiv1.GRPCRoute)
	listenerSets := make([]string, 0, len(grpcRoute.Spec.ParentRefs))
	for _, parent := range grpcRoute.Spec.ParentRefs {
		if parent.Group != nil && string(*parent.Group) == gwapiv1.GroupVersion.Group &&
			parent.Kind != nil && string(*parent.Kind) == resource.KindListenerSet {
			listenerSets = append(listenerSets,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, grpcRoute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return listenerSets
}

func listenerSetTLSRouteIndexFunc(rawObj client.Object) []string {
	tlsRoute := rawObj.(*gwapiv1.TLSRoute)
	listenerSets := make([]string, 0, len(tlsRoute.Spec.ParentRefs))
	for _, parent := range tlsRoute.Spec.ParentRefs {
		if parent.Group != nil && string(*parent.Group) == gwapiv1.GroupVersion.Group &&
			parent.Kind != nil && string(*parent.Kind) == resource.KindListenerSet {
			listenerSets = append(listenerSets,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, tlsRoute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return listenerSets
}

func listenerSetTCPRouteIndexFunc(rawObj client.Object) []string {
	tcpRoute := rawObj.(*gwapiv1.TCPRoute)
	listenerSets := make([]string, 0, len(tcpRoute.Spec.ParentRefs))
	for _, parent := range tcpRoute.Spec.ParentRefs {
		if parent.Group != nil && string(*parent.Group) == gwapiv1.GroupVersion.Group &&
			parent.Kind != nil && string(*parent.Kind) == resource.KindListenerSet {
			listenerSets = append(listenerSets,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, tcpRoute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return listenerSets
}

func listenerSetUDPRouteIndexFunc(rawObj client.Object) []string {
	udpRoute := rawObj.(*gwapiv1.UDPRoute)
	listenerSets := make([]string, 0, len(udpRoute.Spec.ParentRefs))
	for _, parent := range udpRoute.Spec.ParentRefs {
		if parent.Group != nil && string(*parent.Group) == gwapiv1.GroupVersion.Group &&
			parent.Kind != nil && string(*parent.Kind) == resource.KindListenerSet {
			listenerSets = append(listenerSets,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, udpRoute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return listenerSets
}

func gatewayGRPCRouteIndexFunc(rawObj client.Object) []string {
	grpcroute := rawObj.(*gwapiv1.GRPCRoute)
	var gateways []string
	for _, parent := range grpcroute.Spec.ParentRefs {
		if parent.Kind == nil || string(*parent.Kind) == resource.KindGateway {
			// If an explicit Gateway namespace is not provided, use the GRPCRoute namespace to
			// lookup the provided Gateway Name.
			gateways = append(gateways,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, grpcroute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return gateways
}

func backendGRPCRouteIndexFunc(rawObj client.Object) []string {
	grpcroute := rawObj.(*gwapiv1.GRPCRoute)
	var backendRefs []string
	for _, rule := range grpcroute.Spec.Rules {
		for _, backend := range rule.BackendRefs {
			if isRouteBackendKind(backend.Kind) {
				// If an explicit Backend namespace is not provided, use the GRPCRoute namespace to
				// lookup the provided Gateway Name.
				backendRefs = append(backendRefs,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(backend.Namespace, grpcroute.Namespace),
						Name:      string(backend.Name),
					}.String(),
				)
			}
		}

		for _, filter := range rule.Filters {
			if filter.Type != gwapiv1.GRPCRouteFilterRequestMirror {
				continue
			}

			mirrorBackendRef := filter.RequestMirror.BackendRef

			backendRefs = append(backendRefs,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(mirrorBackendRef.Namespace, grpcroute.Namespace),
					Name:      string(mirrorBackendRef.Name),
				}.String(),
			)
		}
	}
	return backendRefs
}

// addTLSRouteIndexers adds indexing on TLSRoute, for Service objects that are
// referenced in TLSRoute objects via `.spec.rules.backendRefs`. This helps in
// querying for TLSRoutes that are affected by a particular Service CRUD.
func addTLSRouteIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.TLSRoute{}, gatewayTLSRouteIndex, gatewayTLSRouteIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.TLSRoute{}, listenerSetTLSRouteIndex, listenerSetTLSRouteIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.TLSRoute{}, backendTLSRouteIndex, backendTLSRouteIndexFunc); err != nil {
		return err
	}
	return nil
}

func gatewayTLSRouteIndexFunc(rawObj client.Object) []string {
	tlsRoute := rawObj.(*gwapiv1.TLSRoute)
	var gateways []string
	for _, parent := range tlsRoute.Spec.ParentRefs {
		if string(*parent.Kind) == resource.KindGateway {
			// If an explicit Gateway namespace is not provided, use the TLSRoute namespace to
			// lookup the provided Gateway Name.
			gateways = append(gateways,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, tlsRoute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return gateways
}

func backendTLSRouteIndexFunc(rawObj client.Object) []string {
	tlsroute := rawObj.(*gwapiv1.TLSRoute)
	var backendRefs []string
	for _, rule := range tlsroute.Spec.Rules {
		for _, backend := range rule.BackendRefs {
			if isRouteBackendKind(backend.Kind) {
				// If an explicit Backend namespace is not provided, use the TLSRoute namespace to
				// lookup the provided Gateway Name.
				backendRefs = append(backendRefs,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(backend.Namespace, tlsroute.Namespace),
						Name:      string(backend.Name),
					}.String(),
				)
			}
		}
	}
	return backendRefs
}

// addTCPRouteIndexers adds indexing on TCPRoute, for Service objects that are
// referenced in TCPRoute objects via `.spec.rules.backendRefs`. This helps in
// querying for TCPRoutes that are affected by a particular Service CRUD.
func addTCPRouteIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.TCPRoute{}, gatewayTCPRouteIndex, gatewayTCPRouteIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.TCPRoute{}, listenerSetTCPRouteIndex, listenerSetTCPRouteIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.TCPRoute{}, backendTCPRouteIndex, backendTCPRouteIndexFunc); err != nil {
		return err
	}
	return nil
}

func gatewayTCPRouteIndexFunc(rawObj client.Object) []string {
	tcpRoute := rawObj.(*gwapiv1.TCPRoute)
	var gateways []string
	for _, parent := range tcpRoute.Spec.ParentRefs {
		if string(*parent.Kind) == resource.KindGateway {
			// If an explicit Gateway namespace is not provided, use the TCPRoute namespace to
			// lookup the provided Gateway Name.
			gateways = append(gateways,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, tcpRoute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return gateways
}

func backendTCPRouteIndexFunc(rawObj client.Object) []string {
	tcpRoute := rawObj.(*gwapiv1.TCPRoute)
	var backendRefs []string
	for _, rule := range tcpRoute.Spec.Rules {
		for _, backend := range rule.BackendRefs {
			if isRouteBackendKind(backend.Kind) {
				// If an explicit Backend namespace is not provided, use the TCPRoute namespace to
				// lookup the provided Gateway Name.
				backendRefs = append(backendRefs,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(backend.Namespace, tcpRoute.Namespace),
						Name:      string(backend.Name),
					}.String(),
				)
			}
		}
	}
	return backendRefs
}

// addUDPRouteIndexers adds indexing on UDPRoute.
//   - For Gateway objects that are referenced in UDPRoute objects via `.spec.parentRefs`. This helps in
//     querying for UDPRoutes that are affected by a particular Gateway CRUD.
//   - For Service objects that are referenced in UDPRoute objects via `.spec.rules.backendRefs`. This helps in
//     querying for UDPRoutes that are affected by a particular Service CRUD.
func addUDPRouteIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.UDPRoute{}, gatewayUDPRouteIndex, gatewayUDPRouteIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.UDPRoute{}, listenerSetUDPRouteIndex, listenerSetUDPRouteIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.UDPRoute{}, backendUDPRouteIndex, backendUDPRouteIndexFunc); err != nil {
		return err
	}
	return nil
}

func gatewayUDPRouteIndexFunc(rawObj client.Object) []string {
	udpRoute := rawObj.(*gwapiv1.UDPRoute)
	var gateways []string
	for _, parent := range udpRoute.Spec.ParentRefs {
		if string(*parent.Kind) == resource.KindGateway {
			// If an explicit Gateway namespace is not provided, use the UDPRoute namespace to
			// lookup the provided Gateway Name.
			gateways = append(gateways,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(parent.Namespace, udpRoute.Namespace),
					Name:      string(parent.Name),
				}.String(),
			)
		}
	}
	return gateways
}

func backendUDPRouteIndexFunc(rawObj client.Object) []string {
	udproute := rawObj.(*gwapiv1.UDPRoute)
	var backendRefs []string
	for _, rule := range udproute.Spec.Rules {
		for _, backend := range rule.BackendRefs {
			if isRouteBackendKind(backend.Kind) {
				// If an explicit Backend namespace is not provided, use the UDPRoute namespace to
				// lookup the provided Gateway Name.
				backendRefs = append(backendRefs,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(backend.Namespace, udproute.Namespace),
						Name:      string(backend.Name),
					}.String(),
				)
			}
		}
	}
	return backendRefs
}

// addGatewayIndexers adds indexing on Gateway, for Secret, ConfigMap and
// ClusterTrustBundle objects that are referenced in Gateway objects. This helps
// in querying for Gateways that are affected by a particular CRUD on those objects.
func addGatewayIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.Gateway{}, secretGatewayIndex, secretGatewayIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.Gateway{}, configMapGatewayIndex, configMapGatewayIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.Gateway{}, clusterTrustBundleGatewayIndex, clusterTrustBundleGatewayIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.Gateway{}, classGatewayIndex, gatewayIndexFunc); err != nil {
		return err
	}
	return nil
}

func secretGatewayIndexFunc(rawObj client.Object) []string {
	gateway := rawObj.(*gwapiv1.Gateway)
	var secretReferences []string
	for _, listener := range gateway.Spec.Listeners {
		if listener.TLS == nil || *listener.TLS.Mode != gwapiv1.TLSModeTerminate {
			continue
		}
		for _, cert := range listener.TLS.CertificateRefs {
			if *cert.Kind == resource.KindSecret {
				// If an explicit Secret namespace is not provided, use the Gateway namespace to
				// lookup the provided Secret Name.
				secretReferences = append(secretReferences,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(cert.Namespace, gateway.Namespace),
						Name:      string(cert.Name),
					}.String(),
				)
			}
		}
	}

	if gateway.Spec.TLS != nil && gateway.Spec.TLS.Backend != nil {
		certRef := gateway.Spec.TLS.Backend.ClientCertificateRef
		if certRef != nil && refsSecret(certRef) {
			secretReferences = append(secretReferences,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(certRef.Namespace, gateway.Namespace),
					Name:      string(certRef.Name),
				}.String(),
			)
		}
	}

	secretReferences = append(secretReferences, gatewayFrontendCACertificateRefs(gateway, resource.KindSecret)...)
	return secretReferences
}

// configMapGatewayIndexFunc indexes Gateway objects by the ConfigMaps they
// reference in spec.tls.frontend CA certificate refs.
func configMapGatewayIndexFunc(rawObj client.Object) []string {
	gateway := rawObj.(*gwapiv1.Gateway)
	return gatewayFrontendCACertificateRefs(gateway, resource.KindConfigMap)
}

// clusterTrustBundleGatewayIndexFunc indexes Gateway objects by the
// ClusterTrustBundles they reference in spec.tls.frontend CA certificate refs.
func clusterTrustBundleGatewayIndexFunc(rawObj client.Object) []string {
	gateway := rawObj.(*gwapiv1.Gateway)
	var refs []string
	for _, caCertRef := range gatewayFrontendCACertificateRefList(gateway) {
		if string(caCertRef.Kind) == resource.KindClusterTrustBundle {
			refs = append(refs, string(caCertRef.Name))
		}
	}
	return refs
}

// gatewayFrontendCACertificateRefs returns the namespaced names of the objects of
// the given core kind (Secret or ConfigMap) referenced as CA certificates in
// spec.tls.frontend of the Gateway, from both the default and the per-port configs.
func gatewayFrontendCACertificateRefs(gateway *gwapiv1.Gateway, kind string) []string {
	var refs []string
	for _, caCertRef := range gatewayFrontendCACertificateRefList(gateway) {
		if string(caCertRef.Group) != corev1.GroupName || string(caCertRef.Kind) != kind {
			continue
		}
		refs = append(refs,
			types.NamespacedName{
				Namespace: gatewayapi.NamespaceDerefOr(caCertRef.Namespace, gateway.Namespace),
				Name:      string(caCertRef.Name),
			}.String(),
		)
	}
	return refs
}

func gatewayFrontendCACertificateRefList(gateway *gwapiv1.Gateway) []gwapiv1.ObjectReference {
	if gateway.Spec.TLS == nil || gateway.Spec.TLS.Frontend == nil {
		return nil
	}
	frontend := gateway.Spec.TLS.Frontend
	var refs []gwapiv1.ObjectReference
	if frontend.Default.Validation != nil {
		refs = append(refs, frontend.Default.Validation.CACertificateRefs...)
	}
	for _, perPort := range frontend.PerPort {
		if perPort.TLS.Validation != nil {
			refs = append(refs, perPort.TLS.Validation.CACertificateRefs...)
		}
	}
	return refs
}

// secretListenerSetIndexFunc indexes ListenerSet objects by the Secrets they
// reference in listeners[].tls.certificateRefs, mirroring secretGatewayIndexFunc.
func secretListenerSetIndexFunc(rawObj client.Object) []string {
	listenerSet := rawObj.(*gwapiv1.ListenerSet)
	var secretReferences []string
	for _, listener := range listenerSet.Spec.Listeners {
		if listener.TLS == nil || *listener.TLS.Mode != gwapiv1.TLSModeTerminate {
			continue
		}
		for _, cert := range listener.TLS.CertificateRefs {
			if *cert.Kind == resource.KindSecret {
				secretReferences = append(secretReferences,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(cert.Namespace, listenerSet.Namespace),
						Name:      string(cert.Name),
					}.String(),
				)
			}
		}
	}
	return secretReferences
}

func gatewayIndexFunc(rawObj client.Object) []string {
	gateway := rawObj.(*gwapiv1.Gateway)
	return []string{string(gateway.Spec.GatewayClassName)}
}

// addSecurityPolicyIndexers adds indexing on SecurityPolicy.
//   - For Secret objects that are referenced in SecurityPolicy objects via
//     `.spec.OIDC.clientSecret` and `.spec.basicAuth.users`. This helps in
//     querying for SecurityPolicies that are affected by a particular Secret CRUD.
//   - For Service objects that are referenced in SecurityPolicy objects via
//     `.spec.extAuth.http.backendObjectReference`. This helps in querying for
//     SecurityPolicies that are affected by a particular Service CRUD.
func addSecurityPolicyIndexers(ctx context.Context, mgr manager.Manager) error {
	var err error

	if err = mgr.GetFieldIndexer().IndexField(
		ctx, &egv1a1.SecurityPolicy{}, secretSecurityPolicyIndex,
		secretSecurityPolicyIndexFunc); err != nil {
		return err
	}

	if err = mgr.GetFieldIndexer().IndexField(
		ctx, &egv1a1.SecurityPolicy{}, backendSecurityPolicyIndex,
		backendSecurityPolicyIndexFunc); err != nil {
		return err
	}

	if err = mgr.GetFieldIndexer().IndexField(
		ctx, &egv1a1.SecurityPolicy{}, configMapSecurityPolicyIndex,
		configMapSecurityPolicyIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.SecurityPolicy{}, namespaceSelectorPolicyIndex, namespaceSelectorPolicyIndexFunc); err != nil {
		return err
	}

	return nil
}

func secretSecurityPolicyIndexFunc(rawObj client.Object) []string {
	securityPolicy := rawObj.(*egv1a1.SecurityPolicy)

	var (
		secretReferences = make([]gwapiv1.SecretObjectReference, 0, 4) // OIDC (2) + APIKeyAuth + BasicAuth
		values           = make([]string, 0, 4)
	)

	if securityPolicy.Spec.OIDC != nil {
		secretReferences = append(secretReferences, securityPolicy.Spec.OIDC.ClientSecret)
		if securityPolicy.Spec.OIDC.ClientIDRef != nil {
			secretReferences = append(secretReferences, *securityPolicy.Spec.OIDC.ClientIDRef)
		}
	}
	if securityPolicy.Spec.APIKeyAuth != nil {
		secretReferences = append(secretReferences, securityPolicy.Spec.APIKeyAuth.CredentialRefs...)
	}
	if securityPolicy.Spec.BasicAuth != nil {
		secretReferences = append(secretReferences, securityPolicy.Spec.BasicAuth.Users)
	}

	for _, reference := range secretReferences {
		values = append(values,
			types.NamespacedName{
				Namespace: gatewayapi.NamespaceDerefOr(reference.Namespace, securityPolicy.Namespace),
				Name:      string(reference.Name),
			}.String(),
		)
	}

	if securityPolicy.Spec.ExtAuth != nil && len(securityPolicy.Spec.ExtAuth.ContextExtensions) > 0 {
		for _, ctxExt := range securityPolicy.Spec.ExtAuth.ContextExtensions {
			if ctxExt.Type == egv1a1.ContextExtensionValueTypeValueRef &&
				ctxExt.ValueRef != nil &&
				ctxExt.ValueRef.Kind == resource.KindSecret {
				values = append(values,
					types.NamespacedName{
						Namespace: securityPolicy.Namespace,
						Name:      string(ctxExt.ValueRef.Name),
					}.String(),
				)
			}
		}
	}

	return values
}

func backendSecurityPolicyIndexFunc(rawObj client.Object) []string {
	securityPolicy := rawObj.(*egv1a1.SecurityPolicy)

	var (
		backendRefs = make([]gwapiv1.BackendObjectReference, 0, 2) // HTTP + GRPC
		values      = make([]string, 0, 2)
	)

	if securityPolicy.Spec.ExtAuth != nil {
		if securityPolicy.Spec.ExtAuth.HTTP != nil {
			http := securityPolicy.Spec.ExtAuth.HTTP
			if http.BackendRef != nil {
				backendRefs = append(backendRefs, *http.BackendRef)
			}
			for _, backendRef := range http.BackendRefs {
				backendRefs = append(backendRefs, backendRef.BackendObjectReference)
			}
		} else if securityPolicy.Spec.ExtAuth.GRPC != nil {
			grpc := securityPolicy.Spec.ExtAuth.GRPC
			if grpc.BackendRef != nil {
				backendRefs = append(backendRefs, *grpc.BackendRef)
			}
			for _, backendRef := range grpc.BackendRefs {
				backendRefs = append(backendRefs, backendRef.BackendObjectReference)
			}
		}
	}
	if securityPolicy.Spec.JWT != nil {
		for _, provider := range securityPolicy.Spec.JWT.Providers {
			if provider.RemoteJWKS != nil {
				for _, backendRef := range provider.RemoteJWKS.BackendRefs {
					backendRefs = append(backendRefs, backendRef.BackendObjectReference)
				}
			}
		}
	}
	if securityPolicy.Spec.OIDC != nil {
		for _, backendRef := range securityPolicy.Spec.OIDC.Provider.BackendRefs {
			backendRefs = append(backendRefs, backendRef.BackendObjectReference)
		}
	}

	for _, reference := range backendRefs {
		values = append(values,
			types.NamespacedName{
				Namespace: gatewayapi.NamespaceDerefOr(reference.Namespace, securityPolicy.Namespace),
				Name:      string(reference.Name),
			}.String(),
		)
	}
	return values
}

func configMapSecurityPolicyIndexFunc(rawObj client.Object) []string {
	securityPolicy := rawObj.(*egv1a1.SecurityPolicy)
	values := []string{}

	if securityPolicy.Spec.JWT != nil {
		for _, provider := range securityPolicy.Spec.JWT.Providers {
			if provider.LocalJWKS != nil &&
				provider.LocalJWKS.Type != nil &&
				*provider.LocalJWKS.Type == egv1a1.LocalJWKSTypeValueRef {
				values = append(values,
					types.NamespacedName{
						Namespace: securityPolicy.Namespace,
						Name:      string(provider.LocalJWKS.ValueRef.Name),
					}.String(),
				)
			}
		}
	}

	if securityPolicy.Spec.ExtAuth != nil && len(securityPolicy.Spec.ExtAuth.ContextExtensions) > 0 {
		for _, ctxExt := range securityPolicy.Spec.ExtAuth.ContextExtensions {
			if ctxExt.Type == egv1a1.ContextExtensionValueTypeValueRef &&
				ctxExt.ValueRef != nil &&
				ctxExt.ValueRef.Kind == resource.KindConfigMap {
				values = append(values,
					types.NamespacedName{
						Namespace: securityPolicy.Namespace,
						Name:      string(ctxExt.ValueRef.Name),
					}.String(),
				)
			}
		}
	}

	return values
}

// addCtpIndexers adds indexing on ClientTrafficPolicy, for ConfigMap or Secret objects that are
// referenced in ClientTrafficPolicy objects. This helps in querying for ClientTrafficPolicies that are
// affected by a particular ConfigMap or Secret CRUD.
func addCtpIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.ClientTrafficPolicy{}, configMapCtpIndex, configMapCtpIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.ClientTrafficPolicy{}, secretCtpIndex, secretCtpIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.ClientTrafficPolicy{}, clusterTrustBundleCtpIndex, clusterTrustBundleCtpIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.ClientTrafficPolicy{}, namespaceSelectorPolicyIndex, namespaceSelectorPolicyIndexFunc); err != nil {
		return err
	}

	return nil
}

func configMapCtpIndexFunc(rawObj client.Object) []string {
	ctp := rawObj.(*egv1a1.ClientTrafficPolicy)
	var configMapReferences []string
	if ctp.Spec.TLS != nil && ctp.Spec.TLS.ClientValidation != nil {
		for _, caCertRef := range ctp.Spec.TLS.ClientValidation.CACertificateRefs {
			if caCertRef.Kind != nil && string(*caCertRef.Kind) == resource.KindConfigMap {
				// If an explicit configmap namespace is not provided, use the ctp namespace to
				// lookup the provided config map Name.
				configMapReferences = append(configMapReferences,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(caCertRef.Namespace, ctp.Namespace),
						Name:      string(caCertRef.Name),
					}.String(),
				)
			}
		}
		// Add CRL ConfigMap references
		if ctp.Spec.TLS.ClientValidation.Crl != nil {
			for _, crlRef := range ctp.Spec.TLS.ClientValidation.Crl.Refs {
				if crlRef.Kind != nil && string(*crlRef.Kind) == resource.KindConfigMap {
					configMapReferences = append(configMapReferences,
						types.NamespacedName{
							Namespace: gatewayapi.NamespaceDerefOr(crlRef.Namespace, ctp.Namespace),
							Name:      string(crlRef.Name),
						}.String(),
					)
				}
			}
		}
	}
	return configMapReferences
}

func secretCtpIndexFunc(rawObj client.Object) []string {
	ctp := rawObj.(*egv1a1.ClientTrafficPolicy)
	var secretReferences []string
	if ctp.Spec.TLS != nil && ctp.Spec.TLS.ClientValidation != nil {
		for _, caCertRef := range ctp.Spec.TLS.ClientValidation.CACertificateRefs {
			if caCertRef.Kind == nil || (string(*caCertRef.Kind) == resource.KindSecret) {
				// If an explicit namespace is not provided, use the ctp namespace to
				// lookup the provided secrent Name.
				secretReferences = append(secretReferences,
					types.NamespacedName{
						Namespace: gatewayapi.NamespaceDerefOr(caCertRef.Namespace, ctp.Namespace),
						Name:      string(caCertRef.Name),
					}.String(),
				)
			}
		}
		// Add CRL Secret references
		if ctp.Spec.TLS.ClientValidation.Crl != nil {
			for _, crlRef := range ctp.Spec.TLS.ClientValidation.Crl.Refs {
				if crlRef.Kind == nil || (string(*crlRef.Kind) == resource.KindSecret) {
					secretReferences = append(secretReferences,
						types.NamespacedName{
							Namespace: gatewayapi.NamespaceDerefOr(crlRef.Namespace, ctp.Namespace),
							Name:      string(crlRef.Name),
						}.String(),
					)
				}
			}
		}
	}
	return secretReferences
}

func clusterTrustBundleCtpIndexFunc(rawObj client.Object) []string {
	ctp := rawObj.(*egv1a1.ClientTrafficPolicy)
	var refs []string
	if ctp.Spec.TLS != nil && ctp.Spec.TLS.ClientValidation != nil {
		for _, caCertRef := range ctp.Spec.TLS.ClientValidation.CACertificateRefs {
			if caCertRef.Kind != nil || (string(*caCertRef.Kind) == resource.KindClusterTrustBundle) {
				refs = append(refs, string(caCertRef.Name))
			}
		}
		// Add CRL ClusterTrustBundle references
		if ctp.Spec.TLS.ClientValidation.Crl != nil {
			for _, crlRef := range ctp.Spec.TLS.ClientValidation.Crl.Refs {
				if crlRef.Kind != nil || (string(*crlRef.Kind) == resource.KindClusterTrustBundle) {
					refs = append(refs, string(crlRef.Name))
				}
			}
		}
	}
	return refs
}

// addBackendIndexers adds indexing on Backend, for ConfigMap or Secret objects that are
// referenced in Backend objects.
func addBackendIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.Backend{}, configMapBackendIndex, configMapBackendIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.Backend{}, secretBackendIndex, secretBackendIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.Backend{}, clusterTrustBundleBackendIndex, clusterTrustBundleBackendIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.Backend{}, serviceBackendIndex, serviceBackendIndexFunc); err != nil {
		return err
	}

	return nil
}

// serviceBackendIndexFunc indexes KubernetesService Backends by the Service they point at.
func serviceBackendIndexFunc(rawObj client.Object) []string {
	backend := rawObj.(*egv1a1.Backend)
	if backend.Spec.Type == nil || *backend.Spec.Type != egv1a1.BackendTypeKubernetesService || backend.Spec.KubernetesService == nil {
		return nil
	}
	return []string{
		types.NamespacedName{
			Namespace: backend.Namespace,
			Name:      string(backend.Spec.KubernetesService.Name),
		}.String(),
	}
}

func configMapBackendIndexFunc(rawObj client.Object) []string {
	backend := rawObj.(*egv1a1.Backend)
	var configMapReferences []string
	if backend.Spec.TLS != nil && backend.Spec.TLS.CACertificateRefs != nil {
		for _, caCertRef := range backend.Spec.TLS.CACertificateRefs {
			if caCertRef.Kind == resource.KindConfigMap {
				configMapReferences = append(configMapReferences,
					types.NamespacedName{
						Namespace: backend.Namespace,
						Name:      string(caCertRef.Name),
					}.String(),
				)
			}
		}
	}
	return configMapReferences
}

func secretBackendIndexFunc(rawObj client.Object) []string {
	backend := rawObj.(*egv1a1.Backend)
	var secretReferences []string
	if backend.Spec.TLS == nil {
		return secretReferences
	}

	if backend.Spec.TLS.CACertificateRefs != nil {
		for _, caCertRef := range backend.Spec.TLS.CACertificateRefs {
			if caCertRef.Kind == resource.KindSecret {
				secretReferences = append(secretReferences,
					types.NamespacedName{
						Namespace: backend.Namespace,
						Name:      string(caCertRef.Name),
					}.String(),
				)
			}
		}
	}

	if backend.Spec.TLS.BackendTLSConfig != nil && backend.Spec.TLS.ClientCertificateRef != nil {
		certRef := backend.Spec.TLS.ClientCertificateRef
		if certRef.Kind == nil || string(*certRef.Kind) == resource.KindSecret {
			secretReferences = append(secretReferences,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(certRef.Namespace, backend.Namespace),
					Name:      string(certRef.Name),
				}.String(),
			)
		}
	}
	return secretReferences
}

func clusterTrustBundleBackendIndexFunc(rawObj client.Object) []string {
	backend := rawObj.(*egv1a1.Backend)
	var ctbReferences []string
	if backend.Spec.TLS != nil && backend.Spec.TLS.CACertificateRefs != nil {
		for _, caCertRef := range backend.Spec.TLS.CACertificateRefs {
			if caCertRef.Kind == resource.KindClusterTrustBundle {
				ctbReferences = append(ctbReferences, string(caCertRef.Name))
			}
		}
	}
	return ctbReferences
}

// addBtpIndexers adds indexing on BackendTrafficPolicy, for ConfigMap objects that are
// referenced in BackendTrafficPolicy objects. This helps in querying for BackendTrafficPolies that are
// affected by a particular ConfigMap CRUD.
func addBtpIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.BackendTrafficPolicy{}, configMapBtpIndex, configMapBtpIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.BackendTrafficPolicy{}, namespaceSelectorPolicyIndex, namespaceSelectorPolicyIndexFunc); err != nil {
		return err
	}

	return nil
}

func configMapBtpIndexFunc(rawObj client.Object) []string {
	btp := rawObj.(*egv1a1.BackendTrafficPolicy)
	var configMapReferences []string

	for _, ro := range btp.Spec.ResponseOverride {
		if ro.Response != nil && ro.Response.Body != nil && ro.Response.Body.ValueRef != nil {
			if string(ro.Response.Body.ValueRef.Kind) == resource.KindConfigMap {
				configMapReferences = append(configMapReferences,
					types.NamespacedName{
						Namespace: btp.Namespace,
						Name:      string(ro.Response.Body.ValueRef.Name),
					}.String(),
				)
			}
		}
	}
	return configMapReferences
}

func configMapEepIndexFunc(rawObj client.Object) []string {
	eep := rawObj.(*egv1a1.EnvoyExtensionPolicy)
	var configMapReferences []string

	for _, p := range eep.Spec.Lua {
		if p.ValueRef != nil {
			if string(p.ValueRef.Kind) == resource.KindConfigMap {
				configMapReferences = append(configMapReferences,
					types.NamespacedName{
						Namespace: eep.Namespace,
						Name:      string(p.ValueRef.Name),
					}.String(),
				)
			}
		}
	}

	for _, wasm := range eep.Spec.Wasm {
		if wasm.Code == nil {
			continue
		}
		var caCertRef *gwapiv1.SecretObjectReference
		if wasm.Code.HTTP != nil && wasm.Code.HTTP.TLS != nil {
			caCertRef = &wasm.Code.HTTP.TLS.CACertificateRef
		} else if wasm.Code.Image != nil && wasm.Code.Image.TLS != nil {
			caCertRef = &wasm.Code.Image.TLS.CACertificateRef
		}

		if caCertRef != nil && caCertRef.Kind != nil && string(*caCertRef.Kind) == resource.KindConfigMap {
			configMapReferences = append(configMapReferences,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(caCertRef.Namespace, eep.Namespace),
					Name:      string(caCertRef.Name),
				}.String(),
			)
		}
	}

	return configMapReferences
}

// addRouteFilterIndexers adds indexing on HTTPRouteFilter, for ConfigMap objects that are
// referenced in HTTPRouteFilter objects. This helps in querying for HTTPRouteFilters that are
// affected by a particular ConfigMap CRUD.
func addRouteFilterIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.HTTPRouteFilter{},
		configMapHTTPRouteFilterIndex, configMapRouteFilterIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.HTTPRouteFilter{},
		secretHTTPRouteFilterIndex, secretRouteFilterIndexFunc); err != nil {
		return err
	}

	return nil
}

func configMapRouteFilterIndexFunc(rawObj client.Object) []string {
	filter := rawObj.(*egv1a1.HTTPRouteFilter)
	var configMapReferences []string
	if filter.Spec.DirectResponse != nil &&
		filter.Spec.DirectResponse.Body != nil &&
		filter.Spec.DirectResponse.Body.ValueRef != nil {
		if string(filter.Spec.DirectResponse.Body.ValueRef.Kind) == resource.KindConfigMap {
			configMapReferences = append(configMapReferences,
				types.NamespacedName{
					Namespace: filter.Namespace,
					Name:      string(filter.Spec.DirectResponse.Body.ValueRef.Name),
				}.String(),
			)
		}
	}
	if t := filter.Spec.GRPCJSONTranscoder; t != nil {
		ref := t.ProtoDescriptor.ValueRef
		if string(ref.Group) == "" && string(ref.Kind) == resource.KindConfigMap {
			configMapReferences = append(configMapReferences,
				types.NamespacedName{
					Namespace: filter.Namespace,
					Name:      string(ref.Name),
				}.String(),
			)
		}
	}
	return configMapReferences
}

func secretRouteFilterIndexFunc(rawObj client.Object) []string {
	filter := rawObj.(*egv1a1.HTTPRouteFilter)
	var secretReferences []string
	if filter.Spec.CredentialInjection != nil {
		secretReferences = append(secretReferences,
			types.NamespacedName{
				Namespace: filter.Namespace,
				Name:      string(filter.Spec.CredentialInjection.Credential.ValueRef.Name),
			}.String(),
		)
	}

	return secretReferences
}

// addBtlsIndexers adds indexing on BackendTLSPolicy, for ConfigMap and Secret objects that are
// referenced in BackendTLSPolicy objects. This helps in querying for BackendTLSPolicies that are
// affected by a particular ConfigMap CRUD.
func addBtlsIndexers(ctx context.Context, mgr manager.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.BackendTLSPolicy{}, configMapBtlsIndex, configMapBtlsIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.BackendTLSPolicy{}, secretBtlsIndex, secretBtlsIndexFunc); err != nil {
		return err
	}

	if err := mgr.GetFieldIndexer().IndexField(ctx, &gwapiv1.BackendTLSPolicy{}, clusterTrustBundleBtlsIndex, clusterTrustBundleBtlsIndexFunc); err != nil {
		return err
	}

	return nil
}

func configMapBtlsIndexFunc(rawObj client.Object) []string {
	btls := rawObj.(*gwapiv1.BackendTLSPolicy)
	var configMapReferences []string
	if btls.Spec.Validation.CACertificateRefs != nil {
		for _, caCertRef := range btls.Spec.Validation.CACertificateRefs {
			if string(caCertRef.Kind) == resource.KindConfigMap {
				configMapReferences = append(configMapReferences,
					types.NamespacedName{
						Namespace: btls.Namespace,
						Name:      string(caCertRef.Name),
					}.String(),
				)
			}
		}
	}
	return configMapReferences
}

func secretBtlsIndexFunc(rawObj client.Object) []string {
	btls := rawObj.(*gwapiv1.BackendTLSPolicy)
	var secretReferences []string
	if btls.Spec.Validation.CACertificateRefs != nil {
		for _, caCertRef := range btls.Spec.Validation.CACertificateRefs {
			if string(caCertRef.Kind) == resource.KindSecret {
				secretReferences = append(secretReferences,
					types.NamespacedName{
						Namespace: btls.Namespace,
						Name:      string(caCertRef.Name),
					}.String(),
				)
			}
		}
	}
	return secretReferences
}

func clusterTrustBundleBtlsIndexFunc(rawObj client.Object) []string {
	btls := rawObj.(*gwapiv1.BackendTLSPolicy)
	var refs []string
	for _, caCertRef := range btls.Spec.Validation.CACertificateRefs {
		if string(caCertRef.Kind) == resource.KindClusterTrustBundle {
			refs = append(refs, string(caCertRef.Name))
		}
	}
	return refs
}

// addEnvoyExtensionPolicyIndexers adds indexing on EnvoyExtensionPolicy.
//   - For Service objects that are referenced in EnvoyExtensionPolicy objects via
//     `.spec.extProc.[*].service.backendObjectReference`. This helps in querying for
//     EnvoyExtensionPolicy that are affected by a particular Service CRUD.
func addEnvoyExtensionPolicyIndexers(ctx context.Context, mgr manager.Manager) error {
	var err error

	if err = mgr.GetFieldIndexer().IndexField(
		ctx, &egv1a1.EnvoyExtensionPolicy{}, backendEnvoyExtensionPolicyIndex,
		backendEnvoyExtensionPolicyIndexFunc); err != nil {
		return err
	}

	if err = mgr.GetFieldIndexer().IndexField(
		ctx, &egv1a1.EnvoyExtensionPolicy{}, secretEnvoyExtensionPolicyIndex,
		secretEnvoyExtensionPolicyIndexFunc); err != nil {
		return err
	}

	if err = mgr.GetFieldIndexer().IndexField(
		ctx, &egv1a1.EnvoyExtensionPolicy{}, configMapEepIndex,
		configMapEepIndexFunc); err != nil {
		return err
	}

	if err = mgr.GetFieldIndexer().IndexField(
		ctx, &egv1a1.EnvoyExtensionPolicy{}, clusterTrustBundleEepIndex,
		clusterTrustBundleEepIndexFunc); err != nil {
		return err
	}
	if err := mgr.GetFieldIndexer().IndexField(ctx, &egv1a1.EnvoyExtensionPolicy{}, namespaceSelectorPolicyIndex, namespaceSelectorPolicyIndexFunc); err != nil {
		return err
	}

	return nil
}

func backendEnvoyExtensionPolicyIndexFunc(rawObj client.Object) []string {
	envoyExtensionPolicy := rawObj.(*egv1a1.EnvoyExtensionPolicy)

	var ret []string

	for _, ep := range envoyExtensionPolicy.Spec.ExtProc {
		for _, br := range ep.BackendRefs {
			backendRef := br.BackendObjectReference
			ret = append(ret,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(backendRef.Namespace, envoyExtensionPolicy.Namespace),
					Name:      string(backendRef.Name),
				}.String())
		}
	}

	for _, backend := range envoyExtensionPolicy.Spec.Backends {
		ret = append(ret, types.NamespacedName{
			Namespace: gatewayapi.NamespaceDerefOr(backend.BackendRef.Namespace, envoyExtensionPolicy.Namespace),
			Name:      string(backend.BackendRef.Name),
		}.String())
	}

	return ret
}

func secretEnvoyExtensionPolicyIndexFunc(rawObj client.Object) []string {
	envoyExtensionPolicy := rawObj.(*egv1a1.EnvoyExtensionPolicy)

	var ret []string

	for _, wasm := range envoyExtensionPolicy.Spec.Wasm {
		if wasm.Code == nil {
			continue
		}
		if wasm.Code.Image != nil && wasm.Code.Image.PullSecretRef != nil {
			secretRef := wasm.Code.Image.PullSecretRef
			ret = append(ret,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(secretRef.Namespace, envoyExtensionPolicy.Namespace),
					Name:      string(secretRef.Name),
				}.String())
		}

		var caCertRef *gwapiv1.SecretObjectReference
		if wasm.Code.HTTP != nil && wasm.Code.HTTP.TLS != nil {
			caCertRef = &wasm.Code.HTTP.TLS.CACertificateRef
		} else if wasm.Code.Image != nil && wasm.Code.Image.TLS != nil {
			caCertRef = &wasm.Code.Image.TLS.CACertificateRef
		}

		if caCertRef != nil && (caCertRef.Kind == nil || string(*caCertRef.Kind) == resource.KindSecret) {
			ret = append(ret,
				types.NamespacedName{
					Namespace: gatewayapi.NamespaceDerefOr(caCertRef.Namespace, envoyExtensionPolicy.Namespace),
					Name:      string(caCertRef.Name),
				}.String())
		}
	}

	return ret
}

func clusterTrustBundleEepIndexFunc(rawObj client.Object) []string {
	eep := rawObj.(*egv1a1.EnvoyExtensionPolicy)
	var refs []string
	for _, wasm := range eep.Spec.Wasm {
		if wasm.Code == nil {
			continue
		}
		var caCertRef *gwapiv1.SecretObjectReference
		if wasm.Code.HTTP != nil && wasm.Code.HTTP.TLS != nil {
			caCertRef = &wasm.Code.HTTP.TLS.CACertificateRef
		} else if wasm.Code.Image != nil && wasm.Code.Image.TLS != nil {
			caCertRef = &wasm.Code.Image.TLS.CACertificateRef
		}

		if caCertRef != nil && caCertRef.Kind != nil && string(*caCertRef.Kind) == resource.KindClusterTrustBundle {
			refs = append(refs, string(caCertRef.Name))
		}
	}
	return refs
}

// addExtServerPolicyIndexers indexes the extension server policies.
func (r *gatewayAPIReconciler) addExtServerPolicyIndexers(ctx context.Context, mgr manager.Manager) error {
	// The same policy resource can be registered by more than one extension,
	// but an index can only be added once.
	for gvk := range sets.New(r.extServerPolicies...) {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		if err := mgr.GetFieldIndexer().IndexField(ctx, u, namespaceSelectorPolicyIndex, namespaceSelectorPolicyIndexFunc); err != nil {
			// The watch waits for a CRD that is not installed yet, so don't fail here. Listing by the
			// missing index returns an error, which hasNamespaceSelectorPolicy counts as a match.
			if meta.IsNoMatchError(err) {
				r.log.Info("policy resource CRD not found, skipping index", "resource", gvk.String())
				continue
			}
			return err
		}
	}
	return nil
}

// namespaceSelectorPolicyIndexFunc indexes the policies that select their targets by a
// namespace label selector (targetSelectors.namespaces.from: Selector).
func namespaceSelectorPolicyIndexFunc(rawObj client.Object) []string {
	var found bool
	switch policy := rawObj.(type) {
	case *egv1a1.ClientTrafficPolicy:
		found = hasTargetNamespacesFromSelector(policy.Spec.TargetSelectors)
	case *egv1a1.BackendTrafficPolicy:
		found = hasTargetNamespacesFromSelector(policy.Spec.TargetSelectors)
	case *egv1a1.SecurityPolicy:
		found = hasTargetNamespacesFromSelector(policy.Spec.TargetSelectors)
	case *egv1a1.EnvoyExtensionPolicy:
		found = hasTargetNamespacesFromSelector(policy.Spec.TargetSelectors)
	case *unstructured.Unstructured:
		found = hasUnstructuredTargetNamespacesFromSelector(policy)
	}
	if !found {
		return nil
	}
	return []string{namespaceSelectorPolicyIndexKey}
}
