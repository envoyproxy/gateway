// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"slices"

	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/util/sets"
	clienttesting "k8s.io/client-go/testing"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/message"
)

// OfflineGatewayAPIReconciler can be used for non-kuberetes provider.
// It can let other providers to have the same reconcile logic without rely on apiserver.
type OfflineGatewayAPIReconciler struct {
	*gatewayAPIReconciler

	Client client.Client
}

func NewOfflineGatewayAPIController(
	ctx context.Context, cfg *config.Server, su Updater, resources *message.ProviderResources,
) (*OfflineGatewayAPIReconciler, error) {
	if cfg == nil || resources == nil {
		return nil, fmt.Errorf("missing config or resources that offline controller requires")
	}

	// Check provider type.
	if cfg.EnvoyGateway.Provider.Type == egv1a1.ProviderTypeKubernetes {
		return nil, fmt.Errorf("offline controller cannot work with kubernetes provider")
	}

	// Gather additional resources to watch from registered extensions.
	var (
		extGVKs                []schema.GroupVersionKind
		extServerPoliciesGVKs  []schema.GroupVersionKind
		extBackendPoliciesGVKs []schema.GroupVersionKind
		extSecretGVKs          []schema.GroupVersionKind
	)

	extensionManagers := apihelpers.GetExtensionManagers(&cfg.EnvoyGateway.EnvoyGatewaySpec)
	for i := range extensionManagers {
		em := &extensionManagers[i]
		for _, rsrc := range em.Resources {
			gvk := schema.GroupVersionKind(rsrc)
			extGVKs = append(extGVKs, gvk)
		}
		for _, rsrc := range em.PolicyResources {
			gvk := schema.GroupVersionKind(rsrc)
			extServerPoliciesGVKs = append(extServerPoliciesGVKs, gvk)
		}
		for _, rsrc := range em.BackendResources {
			gvk := schema.GroupVersionKind(rsrc)
			extBackendPoliciesGVKs = append(extBackendPoliciesGVKs, gvk)
		}
		for _, rsrc := range em.SecretResources {
			gvk := schema.GroupVersionKind(rsrc)
			extSecretGVKs = append(extSecretGVKs, gvk)
		}
	}
	allExtensions := slices.Concat(extGVKs, extServerPoliciesGVKs, extBackendPoliciesGVKs, extSecretGVKs)

	cli := newOfflineGatewayAPIClient(allExtensions, apihelpers.IsRuntimeFlagEnabled(cfg.EnvoyGateway.RuntimeFlags, egv1a1.EndpointSliceIndex))

	// Seed the fake client with the secrets that the CertGen job would create
	// in Kubernetes mode. This prevents spurious errors during reconciliation
	// when the controller tries to look up OIDC HMAC and Envoy TLS secrets.
	certs, err := crypto.GenerateCerts(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to generate certificates: %w", err)
	}
	secrets := CertsToSecret(cfg.ControllerNamespace, certs)
	for i := range secrets {
		if err := cli.Create(ctx, &secrets[i]); err != nil {
			return nil, fmt.Errorf("failed to seed secret %s: %w", secrets[i].Name, err)
		}
	}

	// In offline mode, assume all extension backend CRDs are available.
	extBackendCRDExists := make(map[schema.GroupVersionKind]bool)
	for _, gvk := range extBackendPoliciesGVKs {
		extBackendCRDExists[gvk] = true
	}
	extSecretCRDExists := make(map[schema.GroupVersionKind]bool)
	for _, gvk := range extSecretGVKs {
		extSecretCRDExists[gvk] = true
	}

	r := &gatewayAPIReconciler{
		client:            cli,
		log:               cfg.Logger,
		classController:   gwapiv1.GatewayController(cfg.EnvoyGateway.Gateway.ControllerName),
		namespace:         cfg.ControllerNamespace,
		statusUpdater:     su,
		resources:         resources,
		subscriptions:     &subscriptions{},
		extGVKs:           extGVKs,
		store:             newProviderStore(),
		envoyGateway:      cfg.EnvoyGateway,
		mergeGateways:     sets.New[string](),
		extServerPolicies: extServerPoliciesGVKs,
		extBackendGVKs:    extBackendPoliciesGVKs,
		// We assume all CRDs are available in offline mode.
		extBackendCRDExists:    extBackendCRDExists,
		extSecretGVKs:          extSecretGVKs,
		extSecretCRDExists:     extSecretCRDExists,
		btlsCRDExists:          true,
		btpCRDExists:           true,
		ctpCRDExists:           true,
		eepCRDExists:           true,
		epCRDExists:            true,
		eppCRDExists:           true,
		grpcRouteCRDExists:     true,
		hrfCRDExists:           true,
		listenerSetCRDExists:   true,
		serviceImportCRDExists: true,
		spCRDExists:            true,
		tcpRouteCRDExists:      true,
		tlsRouteCRDExists:      true,
		udpRouteCRDExists:      true,
		backendCRDExists:       true,
	}

	r.log.Info("created offline gatewayapi controller")

	// Do not call .Subscribe() inside Goroutine since it is supposed to be called from the same
	// Goroutine where Close() is called.
	r.subscribeToResources(ctx)

	if su != nil {
		r.updateStatusFromSubscriptions(ctx, len(extensionManagers) > 0)
	}

	return &OfflineGatewayAPIReconciler{
		gatewayAPIReconciler: r,
		Client:               cli,
	}, nil
}

// Reconcile calls reconcile method in gateway-api controller, this method
// should be called manually.
func (r *OfflineGatewayAPIReconciler) Reconcile(ctx context.Context) error {
	_, err := r.gatewayAPIReconciler.Reconcile(ctx, reconcile.Request{})
	return err
}

// newOfflineGatewayAPIClient returns an in-memory Kubernetes client that
// understands Envoy-Gateway, Gateway-API resources and any extension-server
// policy kinds supplied by an extension.
func newOfflineGatewayAPIClient(extensionPolicies []schema.GroupVersionKind, enableEndpointSliceIndex bool) client.Client {
	// Base scheme already holds Envoy-Gateway and Gateway-API types.
	scheme := envoygateway.GetScheme()
	// Register extension-server GVKs as Unstructured so the client can handle them.
	// nolint:copyloopvar
	for _, gvk := range extensionPolicies {
		// single object
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		// list object
		listGVK := gvk
		listGVK.Kind += "List"
		scheme.AddKnownTypeWithName(listGVK, &unstructured.UnstructuredList{})
	}

	builder := fake.NewClientBuilder().
		WithScheme(scheme).
		// Use a plain object tracker. The default field-managed tracker runs every
		// object through a deduced type converter, which panics on uint64 fields
		// (e.g. ConsistentHash.TableSize). Server-side apply isn't used offline.
		WithObjectTracker(clienttesting.NewObjectTracker(scheme, serializer.NewCodecFactory(scheme).UniversalDecoder())).
		WithIndex(&gwapiv1.Gateway{}, classGatewayIndex, gatewayIndexFunc).
		WithIndex(&gwapiv1.Gateway{}, secretGatewayIndex, secretGatewayIndexFunc).
		WithIndex(&gwapiv1.Gateway{}, configMapGatewayIndex, configMapGatewayIndexFunc).
		WithIndex(&gwapiv1.Gateway{}, clusterTrustBundleGatewayIndex, clusterTrustBundleGatewayIndexFunc).
		WithIndex(&gwapiv1.ListenerSet{}, gatewayListenerSetIndex, gatewayListenerSetIndexFunc).
		WithIndex(&gwapiv1.ListenerSet{}, secretListenerSetIndex, secretListenerSetIndexFunc).
		WithIndex(&gwapiv1.HTTPRoute{}, gatewayHTTPRouteIndex, gatewayHTTPRouteIndexFunc).
		WithIndex(&gwapiv1.HTTPRoute{}, backendHTTPRouteIndex, backendHTTPRouteIndexFunc).
		WithIndex(&gwapiv1.HTTPRoute{}, listenerSetHTTPRouteIndex, listenerSetHTTPRouteIndexFunc).
		WithIndex(&gwapiv1.HTTPRoute{}, httpRouteFilterHTTPRouteIndex, httpRouteFilterHTTPRouteIndexFunc).
		WithIndex(&gwapiv1.GRPCRoute{}, gatewayGRPCRouteIndex, gatewayGRPCRouteIndexFunc).
		WithIndex(&gwapiv1.GRPCRoute{}, backendGRPCRouteIndex, backendGRPCRouteIndexFunc).
		WithIndex(&gwapiv1.GRPCRoute{}, httpRouteFilterGRPCRouteIndex, httpRouteFilterGRPCRouteIndexFunc).
		WithIndex(&gwapiv1.GRPCRoute{}, listenerSetGRPCRouteIndex, listenerSetGRPCRouteIndexFunc).
		WithIndex(&gwapiv1.TCPRoute{}, gatewayTCPRouteIndex, gatewayTCPRouteIndexFunc).
		WithIndex(&gwapiv1.TCPRoute{}, backendTCPRouteIndex, backendTCPRouteIndexFunc).
		WithIndex(&gwapiv1.TCPRoute{}, listenerSetTCPRouteIndex, listenerSetTCPRouteIndexFunc).
		WithIndex(&gwapiv1.UDPRoute{}, gatewayUDPRouteIndex, gatewayUDPRouteIndexFunc).
		WithIndex(&gwapiv1.UDPRoute{}, backendUDPRouteIndex, backendUDPRouteIndexFunc).
		WithIndex(&gwapiv1.UDPRoute{}, listenerSetUDPRouteIndex, listenerSetUDPRouteIndexFunc).
		WithIndex(&gwapiv1.TLSRoute{}, gatewayTLSRouteIndex, gatewayTLSRouteIndexFunc).
		WithIndex(&gwapiv1.TLSRoute{}, backendTLSRouteIndex, backendTLSRouteIndexFunc).
		WithIndex(&gwapiv1.TLSRoute{}, listenerSetTLSRouteIndex, listenerSetTLSRouteIndexFunc)
	if enableEndpointSliceIndex {
		builder = builder.
			WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc).
			WithIndex(&discoveryv1.EndpointSlice{}, serviceImportEndpointSliceIndex, serviceImportEndpointSliceIndexFunc)
	}
	return builder.
		WithIndex(&egv1a1.EnvoyProxy{}, backendEnvoyProxyTelemetryIndex, backendEnvoyProxyTelemetryIndexFunc).
		WithIndex(&egv1a1.EnvoyProxy{}, secretEnvoyProxyIndex, secretEnvoyProxyIndexFunc).
		WithIndex(&egv1a1.EnvoyProxy{}, configMapEnvoyProxyIndex, configMapEnvoyProxyIndexFunc).
		WithIndex(&egv1a1.EnvoyProxy{}, clusterTrustBundleEnvoyProxyIndex, clusterTrustBundleEnvoyProxyIndexFunc).
		WithIndex(&egv1a1.BackendTrafficPolicy{}, configMapBtpIndex, configMapBtpIndexFunc).
		WithIndex(&egv1a1.ClientTrafficPolicy{}, configMapCtpIndex, configMapCtpIndexFunc).
		WithIndex(&egv1a1.ClientTrafficPolicy{}, secretCtpIndex, secretCtpIndexFunc).
		WithIndex(&egv1a1.ClientTrafficPolicy{}, clusterTrustBundleCtpIndex, clusterTrustBundleCtpIndexFunc).
		WithIndex(&egv1a1.SecurityPolicy{}, secretSecurityPolicyIndex, secretSecurityPolicyIndexFunc).
		WithIndex(&egv1a1.SecurityPolicy{}, backendSecurityPolicyIndex, backendSecurityPolicyIndexFunc).
		WithIndex(&egv1a1.SecurityPolicy{}, configMapSecurityPolicyIndex, configMapSecurityPolicyIndexFunc).
		WithIndex(&egv1a1.EnvoyExtensionPolicy{}, backendEnvoyExtensionPolicyIndex, backendEnvoyExtensionPolicyIndexFunc).
		WithIndex(&egv1a1.EnvoyExtensionPolicy{}, secretEnvoyExtensionPolicyIndex, secretEnvoyExtensionPolicyIndexFunc).
		WithIndex(&egv1a1.EnvoyExtensionPolicy{}, configMapEepIndex, configMapEepIndexFunc).
		WithIndex(&egv1a1.EnvoyExtensionPolicy{}, clusterTrustBundleEepIndex, clusterTrustBundleEepIndexFunc).
		WithIndex(&gwapiv1.BackendTLSPolicy{}, configMapBtlsIndex, configMapBtlsIndexFunc).
		WithIndex(&gwapiv1.BackendTLSPolicy{}, secretBtlsIndex, secretBtlsIndexFunc).
		WithIndex(&gwapiv1.BackendTLSPolicy{}, clusterTrustBundleBtlsIndex, clusterTrustBundleBtlsIndexFunc).
		WithIndex(&egv1a1.Backend{}, configMapBackendIndex, configMapBackendIndexFunc).
		WithIndex(&egv1a1.Backend{}, secretBackendIndex, secretBackendIndexFunc).
		WithIndex(&egv1a1.Backend{}, clusterTrustBundleBackendIndex, clusterTrustBundleBackendIndexFunc).
		WithIndex(&egv1a1.HTTPRouteFilter{}, configMapHTTPRouteFilterIndex, configMapRouteFilterIndexFunc).
		WithIndex(&egv1a1.HTTPRouteFilter{}, secretHTTPRouteFilterIndex, secretRouteFilterIndexFunc).
		WithIndex(&gwapiv1b1.ReferenceGrant{}, refGrantFromNamespaceToKindIndex, getReferenceGrantIndexerFunc).
		Build()
}
