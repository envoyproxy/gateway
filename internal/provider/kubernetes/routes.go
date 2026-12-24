// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/utils"
)

// processTLSRoute processes a single TLSRoute, performing namespace label checks,
// backend reference validation, and updating the resource map and tree.
func (r *gatewayAPIReconciler) processTLSRoute(ctx context.Context, tlsRoute *gwapiv1.TLSRoute,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) {
	r.log.Info("processing TLSRoute", "namespace", tlsRoute.Namespace, "name", tlsRoute.Name)

	key := utils.NamespacedName(tlsRoute).String()
	if resourceMap.allAssociatedTLSRoutes.Has(key) {
		r.log.Info("current TLSRoute has been processed already", "namespace", tlsRoute.Namespace, "name", tlsRoute.Name)
		return
	}
	r.log.Info("adding TLSRoute to resource tree", "namespace", tlsRoute.Namespace, "name", tlsRoute.Name)

	for _, rule := range tlsRoute.Spec.Rules {
		for _, backendRef := range rule.BackendRefs {
			if err := validateBackendRef(&backendRef); err != nil {
				r.log.Error(err, "invalid backendRef")
				continue
			}
			if err := r.processBackendRef(
				ctx,
				resourceMap,
				resourceTree,
				resource.KindTLSRoute,
				tlsRoute.Namespace,
				tlsRoute.Name,
				backendRef.BackendObjectReference); err != nil {
				r.log.Error(err,
					"failed to process BackendRef for TLSRoute",
					"tlsRoute", tlsRoute, "backendRef", backendRef.BackendObjectReference)
			}
		}
	}

	resourceMap.allAssociatedNamespaces.Insert(tlsRoute.Namespace)
	resourceMap.allAssociatedTLSRoutes.Insert(key)
	// Discard Status to reduce memory consumption in watchable
	// It will be recomputed by the gateway-api layer
	tlsRoute.Status = gwapiv1.TLSRouteStatus{}
	resourceTree.TLSRoutes = append(resourceTree.TLSRoutes, tlsRoute)
}

// processTLSRoutes finds TLSRoutes corresponding to a gatewayNamespaceName, further checks for
// the backend references and pushes the TLSRoutes to the resourceTree.
func (r *gatewayAPIReconciler) processTLSRoutes(ctx context.Context, gatewayNamespaceName string,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) error {
	tlsRouteList := &gwapiv1.TLSRouteList{}

	// Process TLSRoutes attached to the gateway
	if err := r.client.List(ctx, tlsRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(gatewayTLSRouteIndex, gatewayNamespaceName),
	}); err != nil {
		r.log.Error(err, "unable to find associated TLSRoutes")
		return err
	}

	for i := range tlsRouteList.Items {
		tlsRoute := &tlsRouteList.Items[i]
		r.processTLSRoute(ctx, tlsRoute, resourceMap, resourceTree)
	}

	// Process TLSRoutes attached to the ListenerSet
	for _, xlsNN := range resourceMap.gatewayToListenerSets[gatewayNamespaceName] {
		tlsRouteList = &gwapiv1.TLSRouteList{}
		if err := r.client.List(ctx, tlsRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(listenerSetTLSRouteIndex, xlsNN.String()),
		}); err != nil {
			r.log.Error(err, "failed to list TLSRoutes by ListenerSet", "listenerSet", xlsNN.String())
			return err
		}
		for i := range tlsRouteList.Items {
			tlsRoute := &tlsRouteList.Items[i]
			r.processTLSRoute(ctx, tlsRoute, resourceMap, resourceTree)
		}
	}

	return nil
}

// populateExtensionResources collects extension ref filters and custom backend resources
// managed by extensions into resourceMap. These resources are cluster-wide and not scoped to a specific Gateway,
// so this must be called once per reconcile rather than once per Gateway.
func (r *gatewayAPIReconciler) populateExtensionResources(ctx context.Context, resourceMap *resourceMappings) error {
	extensionRefFilters, err := r.getExtensionRefFilters(ctx)
	if err != nil {
		return err
	}
	for i := range extensionRefFilters {
		filter := extensionRefFilters[i]
		resourceMap.extensionRefFilters[utils.GetNamespacedNameWithGroupKind(&filter)] = filter
	}

	// Collect custom backend resources managed by extensions
	extensionBackendResources, err := r.getExtensionBackendResources(ctx)
	if err != nil {
		return err
	}
	for i := range extensionBackendResources {
		backend := extensionBackendResources[i]
		resourceMap.extensionRefFilters[utils.GetNamespacedNameWithGroupKind(&backend)] = backend
	}

	return nil
}

// processGRPCRoutes finds GRPCRoutes corresponding to a gatewayNamespaceName, further checks for
// the backend references and pushes the GRPCRoutes to the resourceTree.
func (r *gatewayAPIReconciler) processGRPCRoutes(ctx context.Context, gatewayNamespaceName string,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) error {
	grpcRouteList := &gwapiv1.GRPCRouteList{}

	// Process GRPCRoutes attached to the gateway
	if err := r.client.List(ctx, grpcRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(gatewayGRPCRouteIndex, gatewayNamespaceName),
	}); err != nil {
		r.log.Error(err, "failed to list GRPCRoutes")
		return err
	}
	for i := range grpcRouteList.Items {
		grpcRoute := &grpcRouteList.Items[i]
		r.processGRPCRoute(ctx, grpcRoute, resourceMap, resourceTree)
	}

	// Process GRPCRoutes attached to the ListenerSet
	for _, xlsNN := range resourceMap.gatewayToListenerSets[gatewayNamespaceName] {
		grpcRouteList = &gwapiv1.GRPCRouteList{}
		if err := r.client.List(ctx, grpcRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(listenerSetGRPCRouteIndex, xlsNN.String()),
		}); err != nil {
			r.log.Error(err, "failed to list GRPCRoutes by ListenerSet", "listenerSet", xlsNN.String())
			return err
		}
		for i := range grpcRouteList.Items {
			grpcRoute := &grpcRouteList.Items[i]
			r.processGRPCRoute(ctx, grpcRoute, resourceMap, resourceTree)
		}
	}

	return nil
}

func (r *gatewayAPIReconciler) processGRPCRoute(ctx context.Context, grpcRoute *gwapiv1.GRPCRoute,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) {
	key := utils.NamespacedName(grpcRoute).String()
	if resourceMap.allAssociatedGRPCRoutes.Has(key) {
		r.log.Info("current GRPCRoute has been processed already", "namespace", grpcRoute.Namespace, "name", grpcRoute.Name)
		return
	}

	r.log.Info("processing GRPCRoute", "namespace", grpcRoute.Namespace, "name", grpcRoute.Name)

	for _, rule := range grpcRoute.Spec.Rules {
		for _, backendRef := range rule.BackendRefs {
			backendRefKind := gatewayapi.KindDerefOr(backendRef.Kind, resource.KindService)
			if !r.isCustomBackendResource(backendRef.Group, backendRefKind) {
				if err := validateBackendRef(&backendRef.BackendRef); err != nil {
					r.log.Error(err, "invalid backendRef")
					continue
				}
			}
			if err := r.processBackendRef(
				ctx,
				resourceMap,
				resourceTree,
				resource.KindGRPCRoute,
				grpcRoute.Namespace,
				grpcRoute.Name,
				backendRef.BackendObjectReference); err != nil {
				r.log.Error(err,
					"failed to process BackendRef for GRPCRoute",
					"grpcRoute", grpcRoute, "backendRef", backendRef.BackendObjectReference)
			}
		}

		// HTTPRouteFilter is only supported at the rule level for GRPCRoute;
		// backendRef-level extended filters are not supported.
		for i := range rule.Filters {
			if err := r.processGRPCRouteFilter(ctx, &rule.Filters[i], grpcRoute, resourceMap, resourceTree); err != nil {
				r.log.Error(err, "bypassing filter rule", "index", i)
				continue
			}
		}
	}

	resourceMap.allAssociatedNamespaces.Insert(grpcRoute.Namespace)
	resourceMap.allAssociatedGRPCRoutes.Insert(key)
	grpcRoute.Status = gwapiv1.GRPCRouteStatus{}
	resourceTree.GRPCRoutes = append(resourceTree.GRPCRoutes, grpcRoute)
}

// processGRPCRouteFilter validates a GRPCRoute filter and loads referenced backends
// (for RequestMirror) or extension resources (for ExtensionRef) into the resourceTree.
// EG's own HTTPRouteFilter can be referenced from a GRPCRoute (gRPC runs over HTTP/2
// and shares the same extended filter behavior); any other kind is resolved from
// extension-server registered kinds. It is used for rule-level filters.
func (r *gatewayAPIReconciler) processGRPCRouteFilter(
	ctx context.Context,
	filter *gwapiv1.GRPCRouteFilter,
	grpcRoute *gwapiv1.GRPCRoute,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
) error {
	extGKs := make([]schema.GroupKind, 0, len(r.extGVKs))
	for _, gvk := range r.extGVKs {
		extGKs = append(extGKs, gvk.GroupKind())
	}
	if err := gatewayapi.ValidateGRPCRouteFilter(filter, extGKs...); err != nil {
		return err
	}

	switch filter.Type {
	case gwapiv1.GRPCRouteFilterRequestMirror:
		return r.processRequestMirrorFilter(
			ctx,
			filter.RequestMirror,
			resource.KindGRPCRoute,
			grpcRoute.Namespace,
			grpcRoute.Name,
			resourceMap,
			resourceTree,
		)
	case gwapiv1.GRPCRouteFilterExtensionRef:
		// NOTE: filters must be in the same namespace as the GRPCRoute.
		key := utils.NamespacedNameWithGroupKind{
			NamespacedName: types.NamespacedName{
				Namespace: grpcRoute.Namespace,
				Name:      string(filter.ExtensionRef.Name),
			},
			GroupKind: schema.GroupKind{
				Group: string(filter.ExtensionRef.Group),
				Kind:  string(filter.ExtensionRef.Kind),
			},
		}

		if gatewayapi.IsHTTPRouteFilterRef(filter.ExtensionRef) {
			return r.loadHTTPRouteFilter(ctx, key, resourceMap, resourceTree)
		}

		extRefFilter, ok := resourceMap.extensionRefFilters[key]
		if !ok {
			return fmt.Errorf("filter not found: %s", filter.ExtensionRef.Name)
		}
		if !resourceMap.allAssociatedHTTPRouteExtensionFilters.Has(key) {
			resourceMap.allAssociatedHTTPRouteExtensionFilters.Insert(key)
			resourceTree.ExtensionRefFilters = append(resourceTree.ExtensionRefFilters, extRefFilter)
		}
	}

	return nil
}

func (r *gatewayAPIReconciler) processRequestMirrorFilter(
	ctx context.Context,
	mirrorFilter *gwapiv1.HTTPRequestMirrorFilter,
	routeKind, routeNamespace, routeName string,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
) error {
	// Make sure the config actually exists
	if mirrorFilter == nil {
		return errors.New("invalid requestMirror filter")
	}

	mirrorBackendObj := mirrorFilter.BackendRef
	// Wrap the filter's BackendObjectReference into a BackendRef so we can use existing tooling to check it
	weight := int32(1)
	mirrorBackendRef := gwapiv1.BackendRef{
		BackendObjectReference: mirrorBackendObj,
		Weight:                 &weight,
	}

	// Skip validation for custom backend resources managed by extensions
	mirrorBackendRefKind := gatewayapi.KindDerefOr(mirrorBackendRef.Kind, resource.KindService)
	if !r.isCustomBackendResource(mirrorBackendRef.Group, mirrorBackendRefKind) {
		if err := validateBackendRef(&mirrorBackendRef); err != nil {
			return fmt.Errorf("invalid backendRef for requestMirror filter: %w", err)
		}
	}
	if err := r.processBackendRef(
		ctx,
		resourceMap,
		resourceTree,
		routeKind,
		routeNamespace,
		routeName,
		mirrorBackendRef.BackendObjectReference); err != nil {
		r.log.Error(err,
			"failed to process BackendRef for RequestMirror filter",
			"routeKind", routeKind, "namespace", routeNamespace, "name", routeName,
			"backendRef", mirrorBackendRef.BackendObjectReference)
	}

	return nil
}

// processHTTPRoutes finds HTTPRoutes corresponding to a gatewayNamespaceName, further checks for
// the backend references and pushes the HTTPRoutes to the resourceTree.
func (r *gatewayAPIReconciler) processHTTPRoutes(ctx context.Context, gatewayNamespaceName string,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) error {
	httpRouteList := &gwapiv1.HTTPRouteList{}

	// Process HTTPRoutes attached to the gateway
	if err := r.client.List(ctx, httpRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(gatewayHTTPRouteIndex, gatewayNamespaceName),
	}); err != nil {
		r.log.Error(err, "failed to list HTTPRoutes by Gateway", "gateway", gatewayNamespaceName)
		return err
	}
	for i := range httpRouteList.Items {
		httpRoute := &httpRouteList.Items[i]
		r.processHTTPRoute(ctx, httpRoute, resourceMap, resourceTree)
	}

	// Process HTTPRoutes attached to the ListenerSet
	for _, lsNN := range resourceMap.gatewayToListenerSets[gatewayNamespaceName] {
		httpRouteList = &gwapiv1.HTTPRouteList{}
		if err := r.client.List(ctx, httpRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(listenerSetHTTPRouteIndex, lsNN.String()),
		}); err != nil {
			r.log.Error(err, "failed to list HTTPRoutes by ListenerSet", "listenerSet", lsNN.String())
			return err
		}
		for i := range httpRouteList.Items {
			httpRoute := &httpRouteList.Items[i]
			r.processHTTPRoute(ctx, httpRoute, resourceMap, resourceTree)
		}
	}

	return nil
}

func (r *gatewayAPIReconciler) processHTTPRoute(ctx context.Context, httpRoute *gwapiv1.HTTPRoute,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) {
	key := utils.NamespacedName(httpRoute).String()
	if resourceMap.allAssociatedHTTPRoutes.Has(key) {
		r.log.Info("current HTTPRoute has been processed already", "namespace", httpRoute.Namespace, "name", httpRoute.Name)
		return
	}

	r.log.Info("processing HTTPRoute", "namespace", httpRoute.Namespace, "name", httpRoute.Name)

	for _, rule := range httpRoute.Spec.Rules {
		for _, backendRef := range rule.BackendRefs {
			// Skip validation for custom backend resources managed by extensions
			backendRefKind := gatewayapi.KindDerefOr(backendRef.Kind, resource.KindService)
			if !r.isCustomBackendResource(backendRef.Group, backendRefKind) {
				if err := validateBackendRef(&backendRef.BackendRef); err != nil {
					r.log.Error(err, "invalid backendRef")
					continue
				}
			}
			if err := r.processBackendRef(
				ctx,
				resourceMap,
				resourceTree,
				resource.KindHTTPRoute,
				httpRoute.Namespace,
				httpRoute.Name,
				backendRef.BackendObjectReference); err != nil {
				r.log.Error(err,
					"failed to process BackendRef for HTTPRoute",
					"httpRoute", httpRoute, "backendRef", backendRef.BackendObjectReference)
			}

			for j := range backendRef.Filters {
				// Some of the validation logic in processHTTPRouteFilter is not needed for backendRef filters.
				// However, we reuse the same function to avoid code duplication.
				if err := r.processHTTPRouteFilter(ctx, &backendRef.Filters[j], httpRoute, resourceMap, resourceTree); err != nil {
					r.log.Error(err, "bypassing backendRef filter", "index", j)
					continue
				}
			}
		}

		for j := range rule.Filters {
			if err := r.processHTTPRouteFilter(ctx, &rule.Filters[j], httpRoute, resourceMap, resourceTree); err != nil {
				r.log.Error(err, "bypassing filter rule", "index", j)
				continue
			}
		}
	}

	resourceMap.allAssociatedNamespaces.Insert(httpRoute.Namespace)
	resourceMap.allAssociatedHTTPRoutes.Insert(key)
	// Discard Status to reduce memory consumption in watchable
	// It will be recomputed by the gateway-api layer
	httpRoute.Status = gwapiv1.HTTPRouteStatus{}
	resourceTree.HTTPRoutes = append(resourceTree.HTTPRoutes, httpRoute)
}

func (r *gatewayAPIReconciler) processHTTPRouteFilter(
	ctx context.Context,
	filter *gwapiv1.HTTPRouteFilter,
	httpRoute *gwapiv1.HTTPRoute,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
) error {
	extGKs := make([]schema.GroupKind, 0, len(r.extGVKs))
	for _, gvk := range r.extGVKs {
		extGKs = append(extGKs, gvk.GroupKind())
	}
	if err := gatewayapi.ValidateHTTPRouteFilter(filter, extGKs...); err != nil {
		return err
	}

	// Load in the backendRefs from any requestMirrorFilters on the HTTPRoute
	switch filter.Type {
	case gwapiv1.HTTPRouteFilterRequestMirror:
		return r.processRequestMirrorFilter(
			ctx,
			filter.RequestMirror,
			resource.KindHTTPRoute,
			httpRoute.Namespace,
			httpRoute.Name,
			resourceMap,
			resourceTree,
		)
	case gwapiv1.HTTPRouteFilterExtensionRef:
		// NOTE: filters must be in the same namespace as the HTTPRoute
		// Check if it's a Kind managed by an extension and add to resourceTree
		key := utils.NamespacedNameWithGroupKind{
			NamespacedName: types.NamespacedName{
				Namespace: httpRoute.Namespace,
				Name:      string(filter.ExtensionRef.Name),
			},
			GroupKind: schema.GroupKind{
				Group: string(filter.ExtensionRef.Group),
				Kind:  string(filter.ExtensionRef.Kind),
			},
		}

		if gatewayapi.IsHTTPRouteFilterRef(filter.ExtensionRef) {
			return r.loadHTTPRouteFilter(ctx, key, resourceMap, resourceTree)
		}

		extRefFilter, ok := resourceMap.extensionRefFilters[key]
		if !ok {
			return fmt.Errorf("filter not found: %s", filter.ExtensionRef.Name)
		}

		if !resourceMap.allAssociatedHTTPRouteExtensionFilters.Has(key) {
			resourceMap.allAssociatedHTTPRouteExtensionFilters.Insert(key)
			resourceTree.ExtensionRefFilters = append(resourceTree.ExtensionRefFilters, extRefFilter)
		}
	}
	return nil
}

// loadHTTPRouteFilter fetches the EG HTTPRouteFilter referenced by an extensionRef
// filter (from either an HTTPRoute or a GRPCRoute) along with any Secret/ConfigMap
// it references, and adds them to the resourceTree. It is a no-op if the
// HTTPRouteFilter CRD is not installed or the filter has already been processed.
func (r *gatewayAPIReconciler) loadHTTPRouteFilter(
	ctx context.Context,
	key utils.NamespacedNameWithGroupKind,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
) error {
	if !r.hrfCRDExists {
		return nil
	}
	httpFilter, err := r.getHTTPRouteFilter(ctx, key.Name, key.Namespace)
	if err != nil {
		return fmt.Errorf("filter not found: %w", err)
	}
	if !resourceMap.allAssociatedHTTPRouteExtensionFilters.Has(key) {
		r.processRouteFilterConfigMapRef(ctx, httpFilter, resourceMap, resourceTree)
		r.processRouteFilterSecretRef(ctx, httpFilter, resourceMap, resourceTree)
		resourceMap.allAssociatedHTTPRouteExtensionFilters.Insert(key)
		resourceTree.HTTPRouteFilters = append(resourceTree.HTTPRouteFilters, httpFilter)
	}
	return nil
}

// processTCPRoute processes a single TCPRoute, performing namespace label checks,
// backend reference validation, and updating the resource map and tree.
func (r *gatewayAPIReconciler) processTCPRoute(ctx context.Context, tcpRoute *gwapiv1.TCPRoute,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) {
	key := utils.NamespacedName(tcpRoute).String()
	if resourceMap.allAssociatedTCPRoutes.Has(key) {
		r.log.Info("current TCPRoute has been processed already", "namespace", tcpRoute.Namespace, "name", tcpRoute.Name)
		return
	}

	r.log.Info("processing TCPRoute", "namespace", tcpRoute.Namespace, "name", tcpRoute.Name)

	for _, rule := range tcpRoute.Spec.Rules {
		for _, backendRef := range rule.BackendRefs {
			if err := validateBackendRef(&backendRef); err != nil {
				r.log.Error(err, "invalid backendRef")
				continue
			}
			if err := r.processBackendRef(
				ctx,
				resourceMap,
				resourceTree,
				resource.KindTCPRoute,
				tcpRoute.Namespace,
				tcpRoute.Name,
				backendRef.BackendObjectReference); err != nil {
				r.log.Error(err,
					"failed to process BackendRef for TCPRoute",
					"tcpRoute", tcpRoute, "backendRef", backendRef.BackendObjectReference)
			}
		}
	}

	resourceMap.allAssociatedNamespaces.Insert(tcpRoute.Namespace)
	resourceMap.allAssociatedTCPRoutes.Insert(key)
	// Discard Status to reduce memory consumption in watchable
	// It will be recomputed by the gateway-api layer
	tcpRoute.Status = gwapiv1.TCPRouteStatus{}
	resourceTree.TCPRoutes = append(resourceTree.TCPRoutes, tcpRoute)
}

// processTCPRoutes finds TCPRoutes corresponding to a gatewayNamespaceName, further checks for
// the backend references and pushes the TCPRoutes to the resourceTree.
func (r *gatewayAPIReconciler) processTCPRoutes(ctx context.Context, gatewayNamespaceName string,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) error {
	tcpRouteList := &gwapiv1.TCPRouteList{}

	// Process TCPRoutes attached to the gateway
	if err := r.client.List(ctx, tcpRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(gatewayTCPRouteIndex, gatewayNamespaceName),
	}); err != nil {
		r.log.Error(err, "unable to find associated TCPRoutes")
		return err
	}

	for i := range tcpRouteList.Items {
		tcpRoute := &tcpRouteList.Items[i]
		r.processTCPRoute(ctx, tcpRoute, resourceMap, resourceTree)
	}

	// Process TCPRoutes attached to the ListenerSet
	for _, lsNN := range resourceMap.gatewayToListenerSets[gatewayNamespaceName] {
		tcpRouteList = &gwapiv1.TCPRouteList{}
		if err := r.client.List(ctx, tcpRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(listenerSetTCPRouteIndex, lsNN.String()),
		}); err != nil {
			r.log.Error(err, "failed to list TCPRoutes by ListenerSet", "listenerSet", lsNN.String())
			return err
		}
		for i := range tcpRouteList.Items {
			tcpRoute := &tcpRouteList.Items[i]
			r.processTCPRoute(ctx, tcpRoute, resourceMap, resourceTree)
		}
	}

	return nil
}

// processUDPRoute processes a single UDPRoute, performing namespace label checks,
// backend reference validation, and updating the resource map and tree.
func (r *gatewayAPIReconciler) processUDPRoute(ctx context.Context, udpRoute *gwapiv1.UDPRoute,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) {
	key := utils.NamespacedName(udpRoute).String()
	if resourceMap.allAssociatedUDPRoutes.Has(key) {
		r.log.Info("current UDPRoute has been processed already", "namespace", udpRoute.Namespace, "name", udpRoute.Name)
		return
	}

	r.log.Info("processing UDPRoute", "namespace", udpRoute.Namespace, "name", udpRoute.Name)

	for _, rule := range udpRoute.Spec.Rules {
		for _, backendRef := range rule.BackendRefs {
			if err := validateBackendRef(&backendRef); err != nil {
				r.log.Error(err, "invalid backendRef")
				continue
			}
			if err := r.processBackendRef(
				ctx,
				resourceMap,
				resourceTree,
				resource.KindUDPRoute,
				udpRoute.Namespace,
				udpRoute.Name,
				backendRef.BackendObjectReference); err != nil {
				r.log.Error(err,
					"failed to process BackendRef for UDPRoute",
					"udpRoute", udpRoute, "backendRef", backendRef.BackendObjectReference)
			}
		}
	}

	resourceMap.allAssociatedNamespaces.Insert(udpRoute.Namespace)
	resourceMap.allAssociatedUDPRoutes.Insert(key)
	// Discard Status to reduce memory consumption in watchable
	// It will be recomputed by the gateway-api layer
	udpRoute.Status = gwapiv1.UDPRouteStatus{}
	resourceTree.UDPRoutes = append(resourceTree.UDPRoutes, udpRoute)
}

// processUDPRoutes finds UDPRoutes corresponding to a gatewayNamespaceName, further checks for
// the backend references and pushes the UDPRoutes to the resourceTree.
func (r *gatewayAPIReconciler) processUDPRoutes(ctx context.Context, gatewayNamespaceName string,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) error {
	udpRouteList := &gwapiv1.UDPRouteList{}

	// Process UDPRoutes attached to the gateway
	if err := r.client.List(ctx, udpRouteList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(gatewayUDPRouteIndex, gatewayNamespaceName),
	}); err != nil {
		r.log.Error(err, "unable to find associated UDPRoutes")
		return err
	}

	for i := range udpRouteList.Items {
		udpRoute := &udpRouteList.Items[i]
		r.processUDPRoute(ctx, udpRoute, resourceMap, resourceTree)
	}

	// Process UDPRoutes attached to the ListenerSet
	for _, lsNN := range resourceMap.gatewayToListenerSets[gatewayNamespaceName] {
		udpRouteList = &gwapiv1.UDPRouteList{}
		if err := r.client.List(ctx, udpRouteList, &client.ListOptions{
			FieldSelector: fields.OneTermEqualSelector(listenerSetUDPRouteIndex, lsNN.String()),
		}); err != nil {
			r.log.Error(err, "failed to list UDPRoutes by ListenerSet", "listenerSet", lsNN.String())
			return err
		}
		for i := range udpRouteList.Items {
			udpRoute := &udpRouteList.Items[i]
			r.processUDPRoute(ctx, udpRoute, resourceMap, resourceTree)
		}
	}

	return nil
}
