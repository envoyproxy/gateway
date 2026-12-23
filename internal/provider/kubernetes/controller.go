// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/telepresenceio/watchable"
	"go.opentelemetry.io/otel"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/util/retry"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/proxy"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
	workqueuemetrics "github.com/envoyproxy/gateway/internal/metrics/workqueue"
	"github.com/envoyproxy/gateway/internal/utils"
)

var skipNameValidation = func() *bool {
	return new(false)
}

var tracer = otel.Tracer("envoy-gateway/provider/runner")

// errNoMatchingReferenceGrant is returned by processBackendRef when a cross-namespace backendRef has no
// permitting ReferenceGrant. This is an expected condition - the Gateway API translation layer is the
// authority on whether the reference is ultimately allowed (e.g. EnvoyProxy Telemetry backendRefs may be
// permitted there via the PermissiveTelemetryReferenceGrant runtime flag) - so callers can use errors.Is
// to distinguish it from genuine failures when deciding how to log it.
var errNoMatchingReferenceGrant = errors.New("no matching ReferenceGrants found")

type gatewayAPIReconciler struct {
	client               client.Client
	log                  logging.Logger
	statusUpdater        Updater
	classController      gwapiv1.GatewayController
	store                *kubernetesProviderStore
	namespace            string
	namespaceLabel       *metav1.LabelSelector
	envoyGateway         *egv1a1.EnvoyGateway
	mergeGateways        sets.Set[string]
	mergeGatewaysMu      sync.RWMutex
	resources            *message.ProviderResources
	subscriptions        *subscriptions
	extGVKs              []schema.GroupVersionKind
	extServerPolicies    []schema.GroupVersionKind
	extBackendGVKs       []schema.GroupVersionKind
	extSecretGVKs        []schema.GroupVersionKind
	gatewayNamespaceMode bool

	// endpointRevisions gives each backend's endpoints a revision. Both the full
	// and endpoint controllers load endpoints through it, so the two paths agree
	// on revisions.
	endpointRevisions revisionTracker

	backendCRDExists       bool
	btlsCRDExists          bool
	btpCRDExists           bool
	ctpCRDExists           bool
	eepCRDExists           bool
	epCRDExists            bool
	eppCRDExists           bool
	grpcRouteCRDExists     bool
	hrfCRDExists           bool
	listenerSetCRDExists   bool
	serviceImportCRDExists bool
	spCRDExists            bool
	tcpRouteCRDExists      bool
	tlsRouteCRDExists      bool
	udpRouteCRDExists      bool
	extBackendCRDExists    map[schema.GroupVersionKind]bool
	extSecretCRDExists     map[schema.GroupVersionKind]bool

	// clusterTrustBundleGV is the served ClusterTrustBundle API version, empty if none is served.
	clusterTrustBundleGV schema.GroupVersion

	// Experimental Gateway API features
}

// isGatewayClassMerged reports whether the supplied GatewayClass has mergeGateways enabled.
func (r *gatewayAPIReconciler) isGatewayClassMerged(name string) bool {
	r.mergeGatewaysMu.RLock()
	defer r.mergeGatewaysMu.RUnlock()
	return r.mergeGateways.Has(name)
}

// setGatewayClassMerge toggles mergeGateways tracking for the supplied GatewayClass.
func (r *gatewayAPIReconciler) setGatewayClassMerge(name string, merged bool) {
	r.mergeGatewaysMu.Lock()
	defer r.mergeGatewaysMu.Unlock()
	if merged {
		r.mergeGateways.Insert(name)
		return
	}
	r.mergeGateways.Delete(name)
}

type subscriptions struct {
	gatewayClassStatuses         <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.GatewayClassStatus]
	gatewayStatuses              <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.GatewayStatus]
	httpRouteStatuses            <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.HTTPRouteStatus]
	grpcRouteStatuses            <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.GRPCRouteStatus]
	tlsRouteStatuses             <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.TLSRouteStatus]
	tcpRouteStatuses             <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.TCPRouteStatus]
	udpRouteStatuses             <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.UDPRouteStatus]
	listenerSetStatuses          <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.ListenerSetStatus]
	backendTLSPolicyStatuses     <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.PolicyStatus]
	backendTrafficPolicyStatuses <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.PolicyStatus]
	envoyExtensionPolicyStatuses <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.PolicyStatus]
	envoyPatchPolicyStatuses     <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.PolicyStatus]
	clientTrafficPolicyStatuses  <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.PolicyStatus]
	securityPolicyStatuses       <-chan watchable.Snapshot[types.NamespacedName, *gwapiv1.PolicyStatus]
	backendStatuses              <-chan watchable.Snapshot[types.NamespacedName, *egv1a1.BackendStatus]
	extensionPolicyStatuses      <-chan watchable.Snapshot[message.NamespacedNameAndGVK, *gwapiv1.PolicyStatus]
	envoyProxyStatuses           <-chan watchable.Snapshot[types.NamespacedName, *egv1a1.EnvoyProxyStatus]
}

type statusSubscriptionRunnable struct {
	reconciler              *gatewayAPIReconciler
	extensionManagerEnabled bool
	leaderElection          bool
}

func (r *statusSubscriptionRunnable) NeedLeaderElection() bool {
	return r.leaderElection
}

func (r *statusSubscriptionRunnable) Start(ctx context.Context) error {
	r.reconciler.subscribeToResources(ctx)
	r.reconciler.updateStatusFromSubscriptions(ctx, r.extensionManagerEnabled).Wait()
	return nil
}

// newGatewayAPIController
func newGatewayAPIController(ctx context.Context, mgr manager.Manager, cfg *config.Server, su Updater,
	resources *message.ProviderResources,
) error {
	// Gather additional resources to watch from registered extensions
	var extServerPoliciesGVKs []schema.GroupVersionKind
	var extGVKs []schema.GroupVersionKind
	var extBackendGVKs []schema.GroupVersionKind
	var extSecretGVKs []schema.GroupVersionKind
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
			extBackendGVKs = append(extBackendGVKs, gvk)
		}
		for _, rsrc := range em.SecretResources {
			gvk := schema.GroupVersionKind(rsrc)
			extSecretGVKs = append(extSecretGVKs, gvk)
		}
	}

	r := &gatewayAPIReconciler{
		client:               mgr.GetClient(),
		log:                  cfg.Logger,
		classController:      gwapiv1.GatewayController(cfg.EnvoyGateway.Gateway.ControllerName),
		namespace:            cfg.ControllerNamespace,
		statusUpdater:        su,
		resources:            resources,
		subscriptions:        &subscriptions{},
		extGVKs:              extGVKs,
		store:                newProviderStore(),
		envoyGateway:         cfg.EnvoyGateway,
		mergeGateways:        sets.New[string](),
		extServerPolicies:    extServerPoliciesGVKs,
		extBackendGVKs:       extBackendGVKs,
		extBackendCRDExists:  make(map[schema.GroupVersionKind]bool),
		extSecretGVKs:        extSecretGVKs,
		extSecretCRDExists:   make(map[schema.GroupVersionKind]bool),
		gatewayNamespaceMode: apihelpers.GatewayNamespaceMode(cfg.EnvoyGateway),
	}

	if byNamespaceSelectorEnabled(cfg.EnvoyGateway) {
		r.namespaceLabel = apihelpers.GetKubernetesConfiguration(cfg.EnvoyGateway.Provider).Watch.NamespaceSelector
		// Always allow controller-namespace infrastructure resources to bypass
		// user namespace selectors.
		r.client = newNamespaceSelectorClient(r.client, r.namespaceLabel, cfg.ControllerNamespace)
	}

	debounce := cfg.EnvoyGateway.Debounce
	var debounceAfter, debounceMax time.Duration
	if apihelpers.IsDebounceEnabled(debounce) {
		var err error
		if debounceAfter, debounceMax, err = apihelpers.ResolveDebounceDurations(debounce); err != nil {
			return err
		}
		r.log.Info("debouncing reconcile requests", "after", debounceAfter, "max", debounceMax)
	}

	// controller-runtime doesn't allow run controller with same name for more than once
	// see https://github.com/kubernetes-sigs/controller-runtime/blob/2b941650bce159006c88bd3ca0d132c7bc40e947/pkg/controller/name.go#L29
	name := fmt.Sprintf("gatewayapi-%d", time.Now().Unix())
	c, err := controller.New(name, mgr, controller.Options{
		Reconciler:         r,
		SkipNameValidation: skipNameValidation(),
		NewQueue: func(controllerName string, rateLimiter workqueue.TypedRateLimiter[reconcile.Request]) workqueue.TypedRateLimitingInterface[reconcile.Request] {
			q := newWorkqueue(controllerName, rateLimiter)
			if !apihelpers.IsDebounceEnabled(debounce) {
				return q
			}
			return newDebouncingQueue(q, debounceAfter, debounceMax)
		},
	})
	if err != nil {
		return fmt.Errorf("error creating controller: %w", err)
	}
	r.log.Info("created gatewayapi controller")

	// Watch resources
	if err := r.watchResources(ctx, mgr, c); err != nil {
		return fmt.Errorf("error watching resources: %w", err)
	}
	if r.endpointFastPathEnabled() {
		if err := r.watchEndpointUpdates(mgr, name+"-endpoints"); err != nil {
			return fmt.Errorf("error watching endpoint updates: %w", err)
		}
	}

	leaderElectionEnabled := apihelpers.IsRunningOnKubernetes(cfg.EnvoyGateway.Provider) &&
		!ptr.Deref(apihelpers.GetKubernetesConfiguration(cfg.EnvoyGateway.Provider).LeaderElection.Disable, false)
	if err := mgr.Add(&statusSubscriptionRunnable{
		reconciler:              r,
		extensionManagerEnabled: len(apihelpers.GetExtensionManagers(&cfg.EnvoyGateway.EnvoyGatewaySpec)) > 0,
		leaderElection:          leaderElectionEnabled,
	}); err != nil {
		return fmt.Errorf("error adding status subscription runnable: %w", err)
	}
	return nil
}

func (r *gatewayAPIReconciler) subscribeToResources(ctx context.Context) {
	// Subscribe to all resources.
	r.subscriptions.gatewayClassStatuses = r.resources.GatewayClassStatuses.Subscribe(ctx)
	r.subscriptions.gatewayStatuses = r.resources.GatewayStatuses.Subscribe(ctx)
	r.subscriptions.httpRouteStatuses = r.resources.HTTPRouteStatuses.Subscribe(ctx)
	r.subscriptions.grpcRouteStatuses = r.resources.GRPCRouteStatuses.Subscribe(ctx)
	r.subscriptions.tlsRouteStatuses = r.resources.TLSRouteStatuses.Subscribe(ctx)
	r.subscriptions.tcpRouteStatuses = r.resources.TCPRouteStatuses.Subscribe(ctx)
	r.subscriptions.udpRouteStatuses = r.resources.UDPRouteStatuses.Subscribe(ctx)
	r.subscriptions.listenerSetStatuses = r.resources.ListenerSetStatuses.Subscribe(ctx)
	r.subscriptions.backendTLSPolicyStatuses = r.resources.BackendTLSPolicyStatuses.Subscribe(ctx)
	r.subscriptions.backendTrafficPolicyStatuses = r.resources.BackendTrafficPolicyStatuses.Subscribe(ctx)
	r.subscriptions.envoyExtensionPolicyStatuses = r.resources.EnvoyExtensionPolicyStatuses.Subscribe(ctx)
	r.subscriptions.envoyPatchPolicyStatuses = r.resources.EnvoyPatchPolicyStatuses.Subscribe(ctx)
	r.subscriptions.clientTrafficPolicyStatuses = r.resources.ClientTrafficPolicyStatuses.Subscribe(ctx)
	r.subscriptions.securityPolicyStatuses = r.resources.SecurityPolicyStatuses.Subscribe(ctx)
	r.subscriptions.backendStatuses = r.resources.BackendStatuses.Subscribe(ctx)
	r.subscriptions.extensionPolicyStatuses = r.resources.ExtensionPolicyStatuses.Subscribe(ctx)
	r.subscriptions.envoyProxyStatuses = r.resources.EnvoyProxyStatuses.Subscribe(ctx)
}

func (r *gatewayAPIReconciler) backendAPIDisabled() bool {
	// we didn't check if the backend CRD exists every time for performance,
	// please make sure r.backendCRDExists is setting correctly before calling this
	if !r.backendCRDExists {
		return true
	}

	if r.envoyGateway == nil || r.envoyGateway.ExtensionAPIs == nil {
		return true
	}

	return !r.envoyGateway.ExtensionAPIs.EnableBackend
}

func (r *gatewayAPIReconciler) endpointSliceIndexEnabled() bool {
	var flags *egv1a1.RuntimeFlags
	if r != nil && r.envoyGateway != nil {
		flags = r.envoyGateway.RuntimeFlags
	}
	return apihelpers.IsRuntimeFlagEnabled(flags, egv1a1.EndpointSliceIndex)
}

func (r *gatewayAPIReconciler) permissiveTelemetryReferenceGrantEnabled() bool {
	var flags *egv1a1.RuntimeFlags
	if r != nil && r.envoyGateway != nil {
		flags = r.envoyGateway.RuntimeFlags
	}
	return apihelpers.IsRuntimeFlagEnabled(flags, egv1a1.PermissiveTelemetryReferenceGrant)
}

func byNamespaceSelectorEnabled(eg *egv1a1.EnvoyGateway) bool {
	if eg.Provider == nil {
		return false
	}
	watch := apihelpers.GetKubernetesConfiguration(eg.Provider).Watch
	if watch == nil {
		return false
	}
	switch watch.Type {
	case egv1a1.KubernetesWatchModeTypeNamespaceSelector:
		// Make sure that the namespace selector has at least one label or expression is set.
		return watch.NamespaceSelector.MatchLabels != nil || len(watch.NamespaceSelector.MatchExpressions) > 0
	default:
		return false
	}
}

// newWorkqueue builds a controller queue that reports EG's workqueue metrics.
func newWorkqueue[T comparable](name string, rateLimiter workqueue.TypedRateLimiter[T]) workqueue.TypedRateLimitingInterface[T] {
	return workqueue.NewTypedRateLimitingQueueWithConfig(rateLimiter, workqueue.TypedRateLimitingQueueConfig[T]{
		Name:            name,
		MetricsProvider: workqueuemetrics.WorkqueueMetricsProvider{},
	})
}

// isTransientError reports whether err is likely to clear up on its own, either an
// API server response such as a timeout or throttling, or a connection-level failure
// (refused, reset, dropped) that client-go returns without a Kubernetes status.
func isTransientError(err error) bool {
	return kerrors.IsServerTimeout(err) ||
		kerrors.IsTimeout(err) ||
		kerrors.IsTooManyRequests(err) ||
		kerrors.IsServiceUnavailable(err) ||
		kerrors.IsStoreReadError(err) ||
		kerrors.IsInternalError(err) ||
		kerrors.IsUnexpectedServerError(err) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		utilnet.IsConnectionRefused(err) ||
		utilnet.IsConnectionReset(err) ||
		utilnet.IsHTTP2ConnectionLost(err) ||
		utilnet.IsProbableEOF(err) ||
		utilnet.IsTimeout(err)
}

// Reconcile handles reconciling all resources in a single call. Any resource event should enqueue the
// same reconcile.Request containing the gateway controller name. This allows multiple resource updates to
func (r *gatewayAPIReconciler) Reconcile(ctx context.Context, _ reconcile.Request) (reconcile.Result, error) {
	ctx, span := tracer.Start(ctx, "GatewayAPIReconciler.Reconcile")
	defer span.End()
	logger := r.log.WithTrace(ctx)
	var (
		managedGCs []*gwapiv1.GatewayClass
		err        error
	)
	logger.Info("reconciling gateways")

	// Get the GatewayClasses managed by the Envoy Gateway Controller.
	managedGCs, err = r.managedGatewayClasses(ctx)
	if err != nil {
		return reconcile.Result{}, err
	}

	// 1. gets all GatewayClass statuses and put it in a set
	// 2. deletes the reconciled gateway classes names from the set
	// 3. deletes the remaining from watchable (representing non-existent gateway classes)
	gcStatusToDelete := r.loadGatewayClassStatusToDelete()

	defer func() {
		for _, key := range gcStatusToDelete.UnsortedList() {
			logger.Info("delete from GatewayClass statuses", "key", key)
			r.resources.GatewayClassStatuses.Delete(key)
		}
	}()

	// The gatewayclass was already deleted/finalized and there are stale queue entries.
	if managedGCs == nil {
		if r.endpointFastPathEnabled() {
			r.pruneBackends(nil)
		}
		r.resources.GatewayAPIResources.Delete(string(r.classController))
		logger.Info("no accepted gatewayclass")
		return reconcile.Result{}, nil
	}

	// Collect all the Gateway API resources, Envoy Gateway customized resources,
	// and their referenced resources for the managed GatewayClasses, and store
	// them per GatewayClass.
	// For example:
	// - Gateway API resources: Gateways, xRoutes ...
	// - Envoy Gateway customized resources: EnvoyPatchPolicies, ClientTrafficPolicies, BackendTrafficPolicies ...
	// - Referenced resources: Services, ServiceImports, EndpointSlices, Secrets, ConfigMaps ...
	gwcResources := make(resource.ControllerResources, 0, len(managedGCs))
	for _, managedGC := range managedGCs {
		gwcResource, err := r.reconcileGatewayClass(ctx, managedGC, gcStatusToDelete, logger)
		if err != nil {
			// A transient error here aborts the entire Reconcile call: managedGCs after this
			// one are left unprocessed this pass, and GatewayAPIResources is never Store()'d
			// below, so the previous snapshot is left untouched until the workqueue retries.
			return reconcile.Result{}, err
		}
		gwcResources = append(gwcResources, gwcResource)
	}

	if r.endpointFastPathEnabled() {
		// Load each referenced backend's endpoints now that every reference is known.
		// This takes turns with the endpoint controller, so full and fast updates
		// always see the same endpoints and revisions.
		if err := r.loadBackendEndpoints(ctx, gwcResources); err != nil {
			return reconcile.Result{}, err
		}
	}

	// Sort before storing to:
	// 1. ensure identical resources are not retranslated
	//    and updates are avoided by the watchable layer
	// 2. ensure gateway-api layer receives resources in order
	//    which impacts translation output
	gwcResources.Sort()

	// Store the Gateway Resources for the GatewayClass with trace context. Consumers
	// propagate only its SpanContext, so their spans may outlive this reconciliation.
	// The Store is triggered even when there are no Gateways associated to the
	// GatewayClass. This would happen in case the last Gateway is removed and the
	// Store will be required to trigger a cleanup of envoy infra resources.
	resourcesWithContext := &resource.ControllerResourcesContext{
		Resources: &gwcResources,
		Context:   ctx,
		StoredAt:  time.Now(),
	}
	r.resources.GatewayAPIResources.Store(string(r.classController), resourcesWithContext)
	message.PublishMetric(message.Metadata{
		Runner:  string(egv1a1.LogComponentProviderRunner),
		Message: message.ProviderResourcesMessageName,
	}, 1)

	logger.Info("reconciled gateways successfully")
	return reconcile.Result{}, nil
}

// reconcileGatewayClass reconciles a single managed GatewayClass: it processes its
// parametersRef, referenced secrets/services, Gateways, policies, and BackendRefs, updates its
// Accepted status and finalizer, and returns the collected resource.Resources for this class.
//
// A transient error aborts processing for this GatewayClass and is returned to the caller.
// The caller (Reconcile) in turn aborts the entire Reconcile call on any such error, so the
// workqueue retries the whole batch - this mirrors the original inline behavior exactly.
func (r *gatewayAPIReconciler) reconcileGatewayClass(ctx context.Context, managedGC *gwapiv1.GatewayClass, gcStatusToDelete sets.Set[types.NamespacedName], logger logging.Logger) (*resource.Resources, error) {
	// Initialize resource types.
	gwcResource := resource.NewResources()
	gwcResource.GatewayClass = managedGC

	// Set default EnvoyProxySpec from EnvoyGateway configuration if available.
	// This serves as the lowest priority fallback when no GatewayClass or Gateway level EnvoyProxy is specified.
	if r.envoyGateway != nil {
		gwcResource.EnvoyProxyDefaultSpec = apihelpers.GetEnvoyProxyDefaultSpec(r.envoyGateway)
	}

	gwcResourceMapping := newResourceMapping()
	gcLogger := logger.WithValues("GatewayClass", managedGC.Name)
	// Process the parametersRef of the accepted GatewayClass.
	// This should run before processGateways and processBackendRefs
	failToProcessGCParamsRef := false
	if managedGC.Spec.ParametersRef != nil && managedGC.DeletionTimestamp == nil {
		if err := r.processGatewayClassParamsRef(ctx, managedGC, gwcResourceMapping, gwcResource); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error processing parametersRef for GatewayClass")
				return nil, err
			}

			gcLogger.Error(err, "failed to process ParametersRef for GatewayClass")
			msg := fmt.Sprintf("%s: %v", status.MsgGatewayClassInvalidParams, err)
			status.SetGatewayClassAccepted(
				managedGC,
				false,
				string(gwapiv1.GatewayClassReasonInvalidParameters),
				msg)
			r.resources.GatewayClassStatuses.Store(utils.NamespacedName(managedGC), &managedGC.Status)
			message.PublishMetric(message.Metadata{
				Runner:  string(egv1a1.LogComponentProviderRunner),
				Message: message.GatewayClassStatusMessageName,
			}, 1)
			failToProcessGCParamsRef = true
		}
	}

	// Resolve the Telemetry backendRefs of the EnvoyProxy default spec, which applies to every
	// Gateway of this class that doesn't reference an EnvoyProxy itself.
	if err := r.processEnvoyProxyDefaultSpec(ctx, gwcResourceMapping, gwcResource); err != nil {
		gcLogger.Error(err, "transient error processing default EnvoyProxy spec")
		return nil, err
	}

	// process envoy gateway secret refs
	if err := r.processEnvoyProxySecretRef(ctx, gwcResource); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing TLS SecretRef for EnvoyProxy")
			return nil, err
		}

		gcLogger.Error(err, "failed to process TLS SecretRef for EnvoyProxy for GatewayClass")
		status.SetGatewayClassAccepted(
			managedGC,
			false,
			string(gwapiv1.GatewayClassReasonAccepted),
			fmt.Sprintf("%s: %v", status.MsgGatewayClassInvalidParams, err))
		r.resources.GatewayClassStatuses.Store(utils.NamespacedName(managedGC), &managedGC.Status)
		message.PublishMetric(message.Metadata{
			Runner:  string(egv1a1.LogComponentProviderRunner),
			Message: message.GatewayClassStatusMessageName,
		}, 1)
		failToProcessGCParamsRef = true
	}

	if !failToProcessGCParamsRef {
		// GatewayClass is valid so far, mark it as accepted.
		gcLogger.V(6).Info("Set GatewayClass Accepted")
		status.SetGatewayClassAccepted(
			managedGC,
			true,
			string(gwapiv1.GatewayClassReasonAccepted),
			status.MsgValidGatewayClass)
		r.resources.GatewayClassStatuses.Store(utils.NamespacedName(managedGC), &managedGC.Status)
	}

	// it's safe here to mark this GatewayClass as handled: gwcResource is returned to the
	// caller regardless of what happens below, so it will end up in the caller's gwcResources.
	gcStatusToDelete.Delete(utils.NamespacedName(managedGC))

	// process global resources
	// add the OIDC HMAC Secret to the resourceTree
	var err error
	if err = r.processOIDCHMACSecret(ctx, gwcResource, gwcResourceMapping); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing OIDC HMAC Secret")
			return nil, err
		}
		gcLogger.Error(err, "failed to process OIDC HMAC Secret for GatewayClass")
	}

	// add the Envoy TLS Secret to the resourceTree
	if err = r.processEnvoyTLSSecret(ctx, gwcResource, gwcResourceMapping); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing Envoy TLS Secret")
			return nil, err
		}
		gcLogger.Error(err, "failed to process EnvoyTLSSecret")
	}

	// add the rate limit Service and its EndpointSlices to the resourceTree
	if err = r.processRateLimitService(ctx, gwcResource, gwcResourceMapping); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing rate limit Service")
			return nil, err
		}
		gcLogger.Error(err, "failed to process rate limit Service")
	}

	// Add all Gateways, their associated ListenerSets, Routes, and referenced resources to the resourceTree
	if err = r.processGateways(ctx, managedGC, gwcResource, gwcResourceMapping); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing gateways")
			return nil, err
		}
		gcLogger.Error(err, "failed process gateways for GatewayClass")
	}

	if r.eppCRDExists {
		// Add all EnvoyPatchPolicies to the resourceTree
		if err = r.processEnvoyPatchPolicies(ctx, gwcResource, gwcResourceMapping); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error processing EnvoyPatchPolicies")
				return nil, err
			}
			gcLogger.Error(err, "failed to process EnvoyPatchPolicies for GatewayClass")
		}
	}

	if r.ctpCRDExists {
		// Add all ClientTrafficPolicies and their referenced resources to the resourceTree
		if err = r.processClientTrafficPolicies(ctx, gwcResource, gwcResourceMapping); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error processing ClientTrafficPolicies")
				return nil, err
			}
			gcLogger.Error(err, "failed process to ClientTrafficPolicies for GatewayClass")
		}
	}

	if r.btpCRDExists {
		// Add all BackendTrafficPolicies to the resourceTree
		if err = r.processBackendTrafficPolicies(ctx, gwcResource, gwcResourceMapping); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error processing BackendTrafficPolicies")
				return nil, err
			}
			gcLogger.Error(err, "failed to process BackendTrafficPolicies for GatewayClass")
		}
	}

	if r.spCRDExists {
		// Add all SecurityPolicies and their referenced resources to the resourceTree
		if err = r.processSecurityPolicies(ctx, gwcResource, gwcResourceMapping); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error processing SecurityPolicies")
				return nil, err
			}
			gcLogger.Error(err, "failed to process SecurityPolicies for GatewayClass")
		}
	}

	// Add all BackendTLSPolies to the resourceTree
	if r.btlsCRDExists {
		if err = r.processBackendTLSPolicies(ctx, gwcResource, gwcResourceMapping); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error processing BackendTLSPolicies")
				return nil, err
			}
			gcLogger.Error(err, "failed to process BackendTLSPolicies for GatewayClass")
		}
	}

	if r.eepCRDExists {
		// Add all EnvoyExtensionPolicies and their referenced resources to the resourceTree
		if err = r.processEnvoyExtensionPolicies(ctx, gwcResource, gwcResourceMapping); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error processing EnvoyExtensionPolicies")
				return nil, err
			}
			gcLogger.Error(err, "failed to process EnvoyExtensionPolicies for GatewayClass")
		}
	}

	if err = r.processExtensionSecrets(ctx, gwcResource); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing extension secrets")
			return nil, err
		}
		gcLogger.Error(err, "failed to process extension secrets for GatewayClass")
	}

	// ExtensionServerPolicies must be processed before policy target ReferenceGrants,
	// so that grants allowing them to target resources in other namespaces are collected.
	if err = r.processExtensionServerPolicies(ctx, gwcResource); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing ExtensionServerPolicies")
			return nil, err
		}
		gcLogger.Error(err, "failed to process ExtensionServerPolicies for GatewayClass")
	}

	if err = r.processPolicyTargetReferenceGrants(ctx, gwcResource, gwcResourceMapping); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing policy target ReferenceGrants")
			return nil, err
		}
		gcLogger.Error(err, "failed to process policy target ReferenceGrants for GatewayClass")
	}

	// Add the referenced services, ServiceImports, and EndpointSlices in
	// the collected BackendRefs to the resourceTree.
	// BackendRefs are referred by various Route objects and the ExtAuth in SecurityPolicies.
	if err = r.processBackendRefs(ctx, gwcResource, gwcResourceMapping); err != nil {
		if isTransientError(err) {
			gcLogger.Error(err, "transient error processing BackendRefs")
			return nil, err
		}

		gcLogger.Error(err, "failed to process BackendRefs for GatewayClass")
	}

	// For this particular Gateway, and all associated objects, check whether the
	// namespace exists. Add to the resourceTree.
	for ns := range gwcResourceMapping.allAssociatedNamespaces {
		namespace, err := r.getNamespace(ctx, ns)
		if err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error getting namespace", "namespace", ns)
				return nil, err
			}
			gcLogger.Error(err, "unable to find the namespace", "namespace", ns)
			if kerrors.IsNotFound(err) {
				continue
			}
			continue
		}

		gwcResource.Namespaces = append(gwcResource.Namespaces, namespace)
	}

	// Update merge gateways tracking based on EnvoyProxy configuration
	r.setGatewayClassMerge(managedGC.Name, gatewayapi.IsMergeGatewaysEnabled(gwcResource))

	if len(gwcResource.Gateways) == 0 {
		gcLogger.Info("No gateways found for accepted GatewayClass")

		// If needed, remove the finalizer from the accepted GatewayClass.
		if err := r.removeFinalizer(ctx, managedGC); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error removing finalizer from GatewayClass")
				return nil, err
			}
			gcLogger.Error(err, "failed to remove finalizer from GatewayClass")
		}
	} else {
		// finalize the accepted GatewayClass.
		if err := r.addFinalizer(ctx, managedGC); err != nil {
			if isTransientError(err) {
				gcLogger.Error(err, "transient error adding finalizer to gatewayClass")
				return nil, err
			}
			gcLogger.Error(err, "failed adding finalizer to gatewayClass")
		}
	}

	return gwcResource, nil
}

func (r *gatewayAPIReconciler) loadGatewayClassStatusToDelete() sets.Set[types.NamespacedName] {
	res := sets.New[types.NamespacedName]()
	for key := range r.resources.GatewayClassStatuses.LoadAll() {
		res.Insert(key)
	}

	return res
}

func (r *gatewayAPIReconciler) processEnvoyProxySecretRef(ctx context.Context, gwcResource *resource.Resources) error {
	if gwcResource.EnvoyProxyForGatewayClass == nil || gwcResource.EnvoyProxyForGatewayClass.Spec.BackendTLS == nil || gwcResource.EnvoyProxyForGatewayClass.Spec.BackendTLS.ClientCertificateRef == nil {
		return nil
	}
	certRef := gwcResource.EnvoyProxyForGatewayClass.Spec.BackendTLS.ClientCertificateRef
	if refsSecret(certRef) {
		if err := r.processSecretRef(
			ctx,
			newResourceMapping(),
			gwcResource,
			resource.KindGateway,
			gwcResource.EnvoyProxyForGatewayClass.Namespace,
			resource.KindEnvoyProxy,
			*certRef); err != nil {
			return err
		}
	}
	return nil
}

// managedGatewayClasses returns a list of GatewayClass objects that are managed by the Envoy Gateway Controller.
func (r *gatewayAPIReconciler) managedGatewayClasses(ctx context.Context) ([]*gwapiv1.GatewayClass, error) {
	var gatewayClasses gwapiv1.GatewayClassList
	if err := r.client.List(ctx, &gatewayClasses); err != nil {
		return nil, fmt.Errorf("error listing gatewayclasses: %w", err)
	}

	var cc controlledClasses

	for i := range gatewayClasses.Items {
		gwClass := &gatewayClasses.Items[i]
		if gwClass.Spec.ControllerName == r.classController {
			// The gatewayclass was marked for deletion and the finalizer removed,
			// so clean-up dependents.
			if !gwClass.DeletionTimestamp.IsZero() &&
				!slices.Contains(gwClass.Finalizers, gatewayClassFinalizer) {
				r.log.Info("gatewayclass marked for deletion", "name", gwClass.Name)
				cc.removeMatch(gwClass)
				continue
			}

			cc.addMatch(gwClass)
		}
	}

	return cc.matchedClasses, nil
}

// processBackendRefs adds the referenced resources in BackendRefs to the resourceTree, including:
// - Services
// - ServiceImports
// - EndpointSlices
// - Backends
// - CACertificateRefs in the Backends
func (r *gatewayAPIReconciler) processBackendRefs(ctx context.Context, gwcResource *resource.Resources, resourceMappings *resourceMappings) error {
	// Only transient errors are returned from this function to allow Reconcile to retry.
	// All other errors are just logged and ignored - these errors result in missing referenced backend resources
	// in the resource tree, which is acceptable as the Gateway API translation layer will handle them.
	// The Gateway API translation layer will surface these errors in the status of the resources referencing them.
	for _, backendRef := range resourceMappings.allAssociatedBackendRefs {
		backendRefKind := gatewayapi.KindDerefOr(backendRef.Kind, resource.KindService)
		backendNs, backendName := string(*backendRef.Namespace), string(backendRef.Name)
		logger := r.log.WithValues("kind", backendRefKind, "namespace", backendNs,
			"name", backendName)
		logger.Info("processing Backend")
		nn := types.NamespacedName{Namespace: backendNs, Name: backendName}
		var endpointSliceLabelKey string
		var endpointSliceIndex string
		endpointSliceName := string(backendRef.Name)
		// Custom backend resources are matched by group and kind, and must be handled before the
		// kind switch: an extension can register a kind that collides with a built-in one in its
		// own group (e.g. custom.example.io/Service).
		switch {
		case r.isCustomBackendResource(backendRef.Group, backendRefKind):
			// Handle custom backend resources defined in extension manager
			resourceMappings.allAssociatedNamespaces.Insert(string(*backendRef.Namespace))
			key := utils.NamespacedNameWithGroupKind{
				NamespacedName: types.NamespacedName{
					Namespace: string(*backendRef.Namespace),
					Name:      string(backendRef.Name),
				},
				GroupKind: schema.GroupKind{
					Group: gatewayapi.GroupDerefOr(backendRef.Group, ""),
					Kind:  backendRefKind,
				},
			}
			if !resourceMappings.allAssociatedBackendRefExtensionFilters.Has(key) {
				resourceMappings.allAssociatedBackendRefExtensionFilters.Insert(key)
				if extRefFilter, exists := resourceMappings.extensionRefFilters[key]; exists {
					resourceMappings.extensionRefFilters[key] = extRefFilter
					gwcResource.ExtensionRefFilters = append(gwcResource.ExtensionRefFilters, extRefFilter)
					logger.Info("added custom backend resource to resource tree")
				}
			}

		case backendRefKind == resource.KindService:
			service := new(corev1.Service)
			err := r.client.Get(ctx, nn, service)
			if err != nil {
				if isTransientError(err) {
					return err
				}
				logger.Error(err, "failed to get Service")
			} else {
				resourceMappings.allAssociatedNamespaces.Insert(service.Namespace)
				svcKey := utils.NamespacedName(service).String()
				if !resourceMappings.allAssociatedServices.Has(svcKey) {
					resourceMappings.allAssociatedServices.Insert(svcKey)
					gwcResource.Services = append(gwcResource.Services, service)
					logger.Info("added Service to resource tree")
				}
			}
			endpointSliceLabelKey = discoveryv1.LabelServiceName
			endpointSliceIndex = serviceEndpointSliceIndex

		case backendRefKind == resource.KindServiceImport:
			serviceImport := new(mcsapiv1a1.ServiceImport)
			err := r.client.Get(ctx, nn, serviceImport)
			if err != nil {
				if isTransientError(err) {
					return err
				}
				logger.Error(err, "failed to get ServiceImport")
			} else {
				resourceMappings.allAssociatedNamespaces.Insert(serviceImport.Namespace)
				key := utils.NamespacedName(serviceImport).String()
				if !resourceMappings.allAssociatedServiceImports.Has(key) {
					resourceMappings.allAssociatedServiceImports.Insert(key)
					gwcResource.ServiceImports = append(gwcResource.ServiceImports, serviceImport)
					logger.Info("added ServiceImport to resource tree", "namespace", string(*backendRef.Namespace),
						"name", string(backendRef.Name))
				}
			}
			endpointSliceLabelKey = mcsapiv1a1.LabelServiceName
			endpointSliceIndex = serviceImportEndpointSliceIndex

		case backendRefKind == egv1a1.KindBackend:
			if r.backendAPIDisabled() {
				logger.V(6).Info("skipping Backend processing as Backend API is disabled.")
				continue
			}
			backend := new(egv1a1.Backend)
			err := r.client.Get(ctx, nn, backend)
			if err != nil {
				if isTransientError(err) {
					return err
				}
				logger.Error(err, "failed to get Backend")
			} else {
				resourceMappings.allAssociatedNamespaces.Insert(backend.Namespace)
				key := utils.NamespacedName(backend).String()
				if !resourceMappings.allAssociatedBackends.Has(key) {
					resourceMappings.allAssociatedBackends.Insert(key)
					gwcResource.Backends = append(gwcResource.Backends, backend)
					logger.Info("added Backend to resource tree")
				}
			}

			// A KubernetesService Backend gets its endpoints from the Service it points at, so the
			// Service and its EndpointSlices are added the same way a Service backendRef adds them.
			if backend.Spec.Type != nil && *backend.Spec.Type == egv1a1.BackendTypeKubernetesService && backend.Spec.KubernetesService != nil {
				svcNN := types.NamespacedName{Namespace: backend.Namespace, Name: string(backend.Spec.KubernetesService.Name)}
				service := new(corev1.Service)
				if err := r.client.Get(ctx, svcNN, service); err != nil {
					if isTransientError(err) {
						return err
					}
					logger.Error(err, "failed to get Service of KubernetesService Backend")
				} else {
					resourceMappings.allAssociatedNamespaces.Insert(service.Namespace)
					svcKey := utils.NamespacedName(service).String()
					if !resourceMappings.allAssociatedServices.Has(svcKey) {
						resourceMappings.allAssociatedServices.Insert(svcKey)
						gwcResource.Services = append(gwcResource.Services, service)
						logger.Info("added Service of KubernetesService Backend to resource tree")
					}
				}
				endpointSliceLabelKey = discoveryv1.LabelServiceName
				endpointSliceIndex = serviceEndpointSliceIndex
				endpointSliceName = svcNN.Name
			}

			if backend.Spec.TLS != nil && backend.Spec.TLS.CACertificateRefs != nil {
				for _, caCertRef := range backend.Spec.TLS.CACertificateRefs {
					ref := &gwapiv1.ObjectReference{
						Group:     caCertRef.Group,
						Kind:      caCertRef.Kind,
						Name:      caCertRef.Name,
						Namespace: new(gwapiv1.Namespace(backend.Namespace)),
					}
					err := r.processTLSCACertificateRefs(ctx, gwcResource, resourceMappings,
						ref,
						&resource.ResourceMetadata{
							Kind:      resource.KindBackend,
							Name:      backend.Name,
							Namespace: backend.Namespace,
						})
					if err != nil {
						// If the error is transient, we return it to allow Reconcile to retry.
						if isTransientError(err) {
							return err
						}
						logger.Error(err, "failed to process CACertificateRef for Backend",
							"backend", backend, "caCertificateRef", caCertRef.Name)
					}
				}
			}

			if backend.Spec.TLS != nil && backend.Spec.TLS.BackendTLSConfig != nil && backend.Spec.TLS.ClientCertificateRef != nil {
				certRef := *backend.Spec.TLS.ClientCertificateRef
				if refsSecret(&certRef) {
					if err := r.processSecretRef(
						ctx, resourceMappings, gwcResource,
						resource.KindBackend, backend.Namespace, backend.Name,
						certRef); err != nil {
						if isTransientError(err) {
							return err
						}
						r.log.Error(err,
							"failed to process ClientTLS secret for Backend",
							"backend", backend, "clientCertificateRef", certRef.Name)
					}
				}
			}
		}

		// Retrieve the EndpointSlices associated with the Service and ServiceImport.
		// With the endpoint fast path, loadBackendEndpoints loads them at the end
		// of reconcile instead, so the slices and the BackendEndpoints revision come
		// from the same read.
		// TODO(robin): Always load endpoints through loadBackendEndpoints so there
		// is a single source of endpoint data, and remove this listing: https://github.com/envoyproxy/gateway/issues/10712
		if endpointSliceLabelKey != "" && !r.endpointFastPathEnabled() {
			endpointSliceList := new(discoveryv1.EndpointSliceList)
			opts := []client.ListOption{
				client.InNamespace(string(*backendRef.Namespace)),
			}
			if r.endpointSliceIndexEnabled() {
				opts = append(opts, client.MatchingFields{
					endpointSliceIndex: endpointSliceName,
				})
			} else {
				opts = append(opts, client.MatchingLabels{
					endpointSliceLabelKey: endpointSliceName,
				})
			}
			if err := r.client.List(ctx, endpointSliceList, opts...); err != nil {
				if isTransientError(err) {
					return err
				}
				logger.Error(err, "failed to get EndpointSlices")
			} else {
				for i := range endpointSliceList.Items {
					endpointSlice := &endpointSliceList.Items[i]
					key := utils.NamespacedName(endpointSlice).String()
					if !resourceMappings.allAssociatedEndpointSlices.Has(key) {
						resourceMappings.allAssociatedEndpointSlices.Insert(key)
						logger.Info("added EndpointSlice to resource tree",
							"namespace", endpointSlice.Namespace,
							"name", endpointSlice.Name)
						gwcResource.EndpointSlices = append(gwcResource.EndpointSlices, endpointSlice)
					}
				}
			}
		}
	}
	return nil
}

func (r *gatewayAPIReconciler) processTLSCACertificateRefs(ctx context.Context, gwcResource *resource.Resources, resourceMappings *resourceMappings,
	caCertRef *gwapiv1.ObjectReference, owner *resource.ResourceMetadata,
) error {
	var err error
	ns := ptr.Deref(caCertRef.Namespace, gwapiv1.Namespace(owner.Namespace))
	caRefNew := gwapiv1.SecretObjectReference{
		Group:     gatewayapi.GroupPtr(string(caCertRef.Group)),
		Kind:      gatewayapi.KindPtr(string(caCertRef.Kind)),
		Name:      caCertRef.Name,
		Namespace: new(ns),
	}
	switch string(caCertRef.Kind) {
	case resource.KindConfigMap:
		err = r.processConfigMapRef(
			ctx, resourceMappings, gwcResource,
			owner.Kind, owner.Namespace, owner.Name,
			caRefNew)
	case resource.KindSecret:
		err = r.processSecretRef(
			ctx, resourceMappings, gwcResource,
			owner.Kind, owner.Namespace, owner.Name,
			caRefNew)
	case resource.KindClusterTrustBundle:
		err = r.processClusterTrustBundleRef(ctx, resourceMappings, gwcResource, caRefNew)
	}

	return err
}

// processSecurityPolicyObjectRefs adds the referenced resources in SecurityPolicies
// to the resourceTree
// - BackendRefs and Secrets for OIDC
// - Secrets for BasicAuth
// - BackendRefs, ConfigMaps, and Secrets for ExAuth
func (r *gatewayAPIReconciler) processSecurityPolicyObjectRefs(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	// we don't return errors from this method, because we want to continue reconciling
	// the rest of the SecurityPolicies despite that one reference is invalid. This
	// allows Envoy Gateway to continue serving traffic even if some SecurityPolicies
	// are invalid.
	//
	// This SecurityPolicy will be marked as invalid in its status when translating
	// to IR because the referenced secret can't be found.
	for _, policy := range resourceTree.SecurityPolicies {
		oidc := policy.Spec.OIDC

		// Add the referenced Secrets in OIDC to the resourceTree
		if oidc != nil {
			if err := r.processSecretRef(
				ctx,
				resourceMap,
				resourceTree,
				resource.KindSecurityPolicy,
				policy.Namespace,
				policy.Name,
				oidc.ClientSecret); err != nil {
				// If the error is transient, we return it to allow Reconcile to retry.
				if isTransientError(err) {
					return err
				}
				r.log.Error(err,
					"failed to process OIDC SecretRef for SecurityPolicy",
					"policy", policy, "secretRef", oidc.ClientSecret)
			}

			if oidc.ClientIDRef != nil {
				if err := r.processSecretRef(
					ctx,
					resourceMap,
					resourceTree,
					resource.KindSecurityPolicy,
					policy.Namespace,
					policy.Name,
					*oidc.ClientIDRef); err != nil {
					// If the error is transient, we return it to allow Reconcile to retry.
					if isTransientError(err) {
						return err
					}
					r.log.Error(err,
						"failed to process OIDC ClientIDRef for SecurityPolicy",
						"policy", policy, "secretRef", oidc.ClientIDRef)
				}
			}

			backendRefs := getBackendRefs(oidc.Provider.BackendCluster)
			for _, backendRef := range backendRefs {
				if err := r.processBackendRef(
					ctx, resourceMap, resourceTree,
					resource.KindSecurityPolicy, policy.Namespace, policy.Name,
					backendRef); err != nil {
					r.log.Error(err, "failed to process OIDC BackendRef for SecurityPolicy",
						"policy", policy, "backendRef", backendRef)
				}
			}
		}

		// Add the referenced Secretes in APIKeyAuth to the resourceTree.
		apiKeyAuth := policy.Spec.APIKeyAuth
		if apiKeyAuth != nil {
			for _, credRef := range apiKeyAuth.CredentialRefs {
				if err := r.processSecretRef(
					ctx,
					resourceMap,
					resourceTree,
					resource.KindSecurityPolicy,
					policy.Namespace,
					policy.Name,
					credRef); err != nil {
					// If the error is transient, we return it to allow Reconcile to retry.
					if isTransientError(err) {
						return err
					}
					r.log.Error(err,
						"failed to process APIKeyAuth SecretRef for SecurityPolicy",
						"policy", policy, "secretRef", apiKeyAuth.CredentialRefs)
				}
			}
		}

		// Add the referenced Secrets in BasicAuth to the resourceTree
		basicAuth := policy.Spec.BasicAuth
		if basicAuth != nil {
			if err := r.processSecretRef(
				ctx,
				resourceMap,
				resourceTree,
				resource.KindSecurityPolicy,
				policy.Namespace,
				policy.Name,
				basicAuth.Users); err != nil {
				// If the error is transient, we return it to allow Reconcile to retry.
				if isTransientError(err) {
					return err
				}
				r.log.Error(err,
					"failed to process BasicAuth SecretRef for SecurityPolicy",
					"policy", policy, "secretRef", basicAuth.Users)
			}
		}

		// Add the referenced BackendRefs and ReferenceGrants in ExtAuth to Maps for later processing
		extAuth := policy.Spec.ExtAuth
		if extAuth != nil {
			var backendCluster *egv1a1.BackendCluster
			switch {
			case extAuth.GRPC != nil:
				backendCluster = &extAuth.GRPC.BackendCluster
			case extAuth.HTTP != nil:
				backendCluster = &extAuth.HTTP.BackendCluster
			default:
				// this should not happen as the ExtAuth is validated in the CEL validation
				r.log.Info("ExtAuth is not configured for SecurityPolicy, skipping BackendRefs processing")
			}
			if backendCluster != nil {
				backendRefs := getBackendRefs(*backendCluster)
				for _, backendRef := range backendRefs {
					if err := r.processBackendRef(
						ctx, resourceMap, resourceTree,
						resource.KindSecurityPolicy, policy.Namespace, policy.Name,
						backendRef); err != nil {
						r.log.Error(err, "failed to process ExtAuth BackendRef for SecurityPolicy",
							"policy", policy, "backendRef", backendRef)
					}
				}
			}

			if len(extAuth.ContextExtensions) > 0 {
				for _, ctxExt := range extAuth.ContextExtensions {
					if ctxExt.Type != egv1a1.ContextExtensionValueTypeValueRef {
						continue
					}

					if ctxExt.ValueRef == nil {
						continue
					}

					switch ctxExt.ValueRef.Kind {
					case resource.KindConfigMap:
						configMap := new(corev1.ConfigMap)
						err := r.client.Get(ctx,
							types.NamespacedName{Namespace: policy.Namespace, Name: string(ctxExt.ValueRef.Name)},
							configMap,
						)
						if err != nil {
							// If the error is transient, we return it to retry later
							if isTransientError(err) {
								return err
							}
							r.log.Error(err,
								"failed to process ExtAuth ContextExtension ValueRef for SecurityPolicy",
								"policy", policy, "ValueRef", ctxExt.ValueRef)
						}

						resourceMap.allAssociatedNamespaces.Insert(policy.Namespace)
						if !resourceMap.allAssociatedConfigMaps.Has(utils.NamespacedName(configMap).String()) {
							resourceMap.allAssociatedConfigMaps.Insert(utils.NamespacedName(configMap).String())
							resourceTree.ConfigMaps = append(resourceTree.ConfigMaps, configMap)
							r.log.Info("processing ConfigMap", "namespace", policy.Namespace, "name", string(ctxExt.ValueRef.Name))
						}
					case resource.KindSecret:
						secret := new(corev1.Secret)
						err := r.client.Get(ctx,
							types.NamespacedName{Namespace: policy.Namespace, Name: string(ctxExt.ValueRef.Name)},
							secret,
						)
						if err != nil {
							// If the error is transient, we return it to retry later
							if isTransientError(err) {
								return err
							}
							r.log.Error(err,
								"failed to process ExtAuth ContextExtension ValueRef for SecurityPolicy",
								"policy", policy, "ValueRef", ctxExt.ValueRef)
						}

						resourceMap.allAssociatedNamespaces.Insert(policy.Namespace)
						if !resourceMap.allAssociatedSecrets.Has(utils.NamespacedName(secret).String()) {
							resourceMap.allAssociatedSecrets.Insert(utils.NamespacedName(secret).String())
							resourceTree.Secrets = append(resourceTree.Secrets, secret)
							r.log.Info("processing Secret", "namespace", policy.Namespace, "name", string(ctxExt.ValueRef.Name))
						}
					}
				}
			}
		}

		if policy.Spec.JWT != nil {
			for _, provider := range policy.Spec.JWT.Providers {
				if provider.LocalJWKS != nil &&
					provider.LocalJWKS.Type != nil &&
					*provider.LocalJWKS.Type == egv1a1.LocalJWKSTypeValueRef {
					if err := r.processConfigMapRef(
						ctx,
						resourceMap,
						resourceTree,
						resource.KindClientTrafficPolicy,
						policy.Namespace,
						policy.Name,
						gwapiv1.SecretObjectReference{
							Group: &provider.LocalJWKS.ValueRef.Group,
							Kind:  &provider.LocalJWKS.ValueRef.Kind,
							Name:  provider.LocalJWKS.ValueRef.Name,
						}); err != nil {
						// If the error is transient, we return it to allow Reconcile to retry.
						if isTransientError(err) {
							return err
						}
						r.log.Error(err, "failed to process LocalJWKS ConfigMap", "policy", policy, "localJWKS", provider.LocalJWKS)
					}
				} else if provider.RemoteJWKS != nil {
					for _, br := range provider.RemoteJWKS.BackendRefs {
						if err := r.processBackendRef(
							ctx,
							resourceMap,
							resourceTree,
							resource.KindSecurityPolicy,
							policy.Namespace,
							policy.Name,
							br.BackendObjectReference); err != nil {
							// If the error is transient, we return it to allow Reconcile to retry.
							if isTransientError(err) {
								return err
							}
							r.log.Error(err,
								"failed to process RemoteJWKS BackendRef for SecurityPolicy",
								"policy", policy, "backendRef", br.BackendObjectReference)
						}
					}
				}
			}
		}
	}
	return nil
}

func getBackendRefs(backendCluster egv1a1.BackendCluster) []gwapiv1.BackendObjectReference {
	// There is a CEL validation rule to ensure that backendRefs and backendRef
	// cannot both be set at the same time, so at most one of them contributes.
	// Size the slice from BackendRefs alone (avoiding len+1 arithmetic); append
	// grows it if BackendRef is set.
	backendRefs := make([]gwapiv1.BackendObjectReference, 0, len(backendCluster.BackendRefs))
	if backendCluster.BackendRef != nil {
		backendRefs = append(backendRefs, *backendCluster.BackendRef)
	}
	for _, ref := range backendCluster.BackendRefs {
		backendRefs = append(backendRefs, ref.BackendObjectReference)
	}
	return backendRefs
}

func backendRefKey(ref *gwapiv1.BackendObjectReference) utils.NamespacedNameWithGroupKind {
	if ref == nil {
		return utils.NamespacedNameWithGroupKind{}
	}
	namespace := gatewayapi.NamespaceDerefOr(ref.Namespace, "")
	group := gatewayapi.GroupDerefOr(ref.Group, "")
	kind := gatewayapi.KindDerefOr(ref.Kind, resource.KindService)
	return utils.NamespacedNameWithGroupKind{
		NamespacedName: types.NamespacedName{Namespace: namespace, Name: string(ref.Name)},
		GroupKind:      schema.GroupKind{Group: group, Kind: kind},
	}
}

func (rm *resourceMappings) insertBackendRef(ref gwapiv1.BackendObjectReference) {
	key := backendRefKey(&ref)
	if _, exists := rm.allAssociatedBackendRefs[key]; exists {
		return
	}
	rm.allAssociatedBackendRefs[key] = ref
}

// processBackendRef adds the referenced BackendRef to the resourceMap for later processBackendRefs.
// If BackendRef exists in a different namespace and there is a ReferenceGrant, adds ReferenceGrant to the resourceTree.
func (r *gatewayAPIReconciler) processBackendRef(
	ctx context.Context,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
	ownerKind string,
	ownerNS string,
	ownerName string,
	backendRef gwapiv1.BackendObjectReference,
) error {
	backendNamespace := gatewayapi.NamespaceDerefOr(backendRef.Namespace, ownerNS)
	normalizedRef := gwapiv1.BackendObjectReference{
		Group:     backendRef.Group,
		Kind:      backendRef.Kind,
		Namespace: gatewayapi.NamespacePtr(backendNamespace),
		Name:      backendRef.Name,
		Port:      backendRef.Port,
	}
	resourceMap.insertBackendRef(normalizedRef)

	if backendNamespace != ownerNS {
		from := ObjectKindNamespacedName{
			kind:      ownerKind,
			namespace: ownerNS,
			name:      ownerName,
		}
		to := ObjectKindNamespacedName{
			kind:      gatewayapi.KindDerefOr(backendRef.Kind, resource.KindService),
			namespace: backendNamespace,
			name:      string(backendRef.Name),
		}
		refGrant, err := r.findReferenceGrant(ctx, from, to)
		switch {
		case err != nil:
			return fmt.Errorf("failed to find ReferenceGrant: %w", err)
		case refGrant == nil:
			return fmt.Errorf(
				"%w: from %s/%s to %s/%s",
				errNoMatchingReferenceGrant, from.kind, from.namespace, to.kind, to.namespace)
		default:
			// RefGrant found
			if !resourceMap.allAssociatedReferenceGrants.Has(utils.NamespacedName(refGrant).String()) {
				resourceMap.allAssociatedReferenceGrants.Insert(utils.NamespacedName(refGrant).String())
				resourceTree.ReferenceGrants = append(resourceTree.ReferenceGrants, refGrant)
				r.log.Info("added ReferenceGrant to resource map", "namespace", refGrant.Namespace,
					"name", refGrant.Name)
			}
		}
	}
	return nil
}

// processOIDCHMACSecret adds the OIDC HMAC Secret to the resourceTree.
// The OIDC HMAC Secret is created by the CertGen job and is used by SecurityPolicy
// to configure OAuth2 filters.
func (r *gatewayAPIReconciler) processOIDCHMACSecret(ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings) error {
	var (
		secret corev1.Secret
		err    error
	)

	if err = r.client.Get(ctx,
		types.NamespacedName{Namespace: r.namespace, Name: oidcHMACSecretName},
		&secret); err != nil {
		return err
	}

	key := utils.NamespacedName(&secret).String()
	if !resourceMap.allAssociatedSecrets.Has(key) {
		resourceMap.allAssociatedSecrets.Insert(key)
		resourceTree.Secrets = append(resourceTree.Secrets, &secret)
		r.log.Info("processing OIDC HMAC Secret", "namespace", r.namespace, "name", oidcHMACSecretName)
	}
	return nil
}

// processEnvoyTLSSecret adds the Envoy TLS Secret to the resourceTree.
// The Envoy TLS Secret is created by the CertGen job and is used by envoy to establish
// TLS connections to the rate limit service.
func (r *gatewayAPIReconciler) processEnvoyTLSSecret(ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings) error {
	var secret corev1.Secret

	if err := r.client.Get(ctx,
		types.NamespacedName{Namespace: r.namespace, Name: envoyTLSSecretName},
		&secret,
	); err != nil {
		return err
	}

	key := utils.NamespacedName(&secret).String()
	if !resourceMap.allAssociatedSecrets.Has(key) {
		resourceMap.allAssociatedSecrets.Insert(key)
		resourceTree.Secrets = append(resourceTree.Secrets, &secret)
		r.log.Info("processing Envoy TLS Secret", "namespace", r.namespace, "name", envoyTLSSecretName)
	}
	return nil
}

// processRateLimitService adds the in-cluster envoy-ratelimit Service and its
// EndpointSlices to the resourceTree. Unlike other backends, this Service is
// never referenced by a Gateway API backendRef, so processBackendRefs never
// picks it up on its own. The gatewayapi translator uses these resources to
// build an EDS-based ratelimit_cluster instead of falling back to the
// DNS-resolved rate limit service address.
func (r *gatewayAPIReconciler) processRateLimitService(ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings) error {
	if r.envoyGateway == nil || r.envoyGateway.RateLimit == nil {
		// Global rate limiting isn't configured, so the rate limit Service won't exist.
		return nil
	}

	var service corev1.Service
	if err := r.client.Get(ctx,
		types.NamespacedName{Namespace: r.namespace, Name: rateLimitServiceName},
		&service,
	); err != nil {
		return err
	}

	svcKey := utils.NamespacedName(&service).String()
	if !resourceMap.allAssociatedServices.Has(svcKey) {
		resourceMap.allAssociatedServices.Insert(svcKey)
		resourceTree.Services = append(resourceTree.Services, &service)
		r.log.Info("processing rate limit Service", "namespace", r.namespace, "name", rateLimitServiceName)
	}

	if r.endpointFastPathEnabled() {
		// Full and fast collection share a serialized capture at the end of reconcile.
		return nil
	}
	endpointSliceList := new(discoveryv1.EndpointSliceList)
	opts := []client.ListOption{client.InNamespace(r.namespace)}
	if r.endpointSliceIndexEnabled() {
		opts = append(opts, client.MatchingFields{serviceEndpointSliceIndex: rateLimitServiceName})
	} else {
		opts = append(opts, client.MatchingLabels{discoveryv1.LabelServiceName: rateLimitServiceName})
	}
	if err := r.client.List(ctx, endpointSliceList, opts...); err != nil {
		return err
	}
	for i := range endpointSliceList.Items {
		endpointSlice := &endpointSliceList.Items[i]
		key := utils.NamespacedName(endpointSlice).String()
		if !resourceMap.allAssociatedEndpointSlices.Has(key) {
			resourceMap.allAssociatedEndpointSlices.Insert(key)
			resourceTree.EndpointSlices = append(resourceTree.EndpointSlices, endpointSlice)
			r.log.Info("processing EndpointSlice for rate limit Service",
				"namespace", endpointSlice.Namespace, "name", endpointSlice.Name)
		}
	}
	return nil
}

// processSecretRef adds the referenced Secret to the resourceTree if it's valid.
// - If it exists in the same namespace as the owner.
// - If it exists in a different namespace, and there is a ReferenceGrant.
func (r *gatewayAPIReconciler) processSecretRef(
	ctx context.Context,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
	ownerKind string,
	ownerNS string,
	ownerName string,
	secretRef gwapiv1.SecretObjectReference,
) error {
	secret := new(corev1.Secret)
	secretNS := gatewayapi.NamespaceDerefOr(secretRef.Namespace, ownerNS)
	if err := r.client.Get(ctx,
		types.NamespacedName{Namespace: secretNS, Name: string(secretRef.Name)},
		secret); err != nil {
		return fmt.Errorf("unable to find the Secret %s/%s: %w", secretNS, string(secretRef.Name), err)
	}

	if secretNS != ownerNS {
		from := ObjectKindNamespacedName{
			kind:      ownerKind,
			namespace: ownerNS,
			name:      ownerName,
		}
		to := ObjectKindNamespacedName{
			kind:      resource.KindSecret,
			namespace: secretNS,
			name:      secret.Name,
		}
		refGrant, err := r.findReferenceGrant(ctx, from, to)
		switch {
		case err != nil:
			return fmt.Errorf("failed to find ReferenceGrant: %w", err)
		case refGrant == nil:
			return fmt.Errorf(
				"no matching ReferenceGrants found: from %s/%s to %s/%s",
				from.kind, from.namespace, to.kind, to.namespace)
		default:
			// RefGrant found
			if !resourceMap.allAssociatedReferenceGrants.Has(utils.NamespacedName(refGrant).String()) {
				resourceMap.allAssociatedReferenceGrants.Insert(utils.NamespacedName(refGrant).String())
				resourceTree.ReferenceGrants = append(resourceTree.ReferenceGrants, refGrant)
				r.log.Info("added ReferenceGrant to resource map", "namespace", refGrant.Namespace,
					"name", refGrant.Name)
			}
		}
	}
	resourceMap.allAssociatedNamespaces.Insert(secretNS)
	key := utils.NamespacedName(secret).String()
	if !resourceMap.allAssociatedSecrets.Has(key) {
		resourceMap.allAssociatedSecrets.Insert(key)
		resourceTree.Secrets = append(resourceTree.Secrets, secret)
		r.log.Info("processing Secret", "namespace", secretNS, "name", string(secretRef.Name))
	}
	return nil
}

func (r *gatewayAPIReconciler) processClusterTrustBundleRef(
	ctx context.Context,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
	ref gwapiv1.SecretObjectReference,
) error {
	trustBundle, err := r.getClusterTrustBundle(ctx, string(ref.Name))
	if err != nil {
		return fmt.Errorf("unable to find the ClusterTrustBundle %s: %w", string(ref.Name), err)
	}

	key := trustBundle.Name
	if !resourceMap.allAssociatedClusterTrustBundles.Has(key) {
		resourceMap.allAssociatedClusterTrustBundles.Insert(key)
		resourceTree.ClusterTrustBundles = append(resourceTree.ClusterTrustBundles, trustBundle)
		r.log.Info("processing ClusterTrustBundle", "name", string(ref.Name))
	}
	return nil
}

// processSecretObjectRef is a helper to abstract the logic of handling
// of SecretObjectReferences - Secret, ConfigMap, and ClusterTrustBundle.
func (r *gatewayAPIReconciler) processSecretObjectRef(
	ctx context.Context,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
	ownerKind string,
	ownerNS string,
	ownerName string,
	ref gwapiv1.SecretObjectReference,
	refKind string,
) error {
	switch refKind {
	case resource.KindConfigMap:
		return r.processConfigMapRef(
			ctx,
			resourceMap,
			resourceTree,
			ownerKind,
			ownerNS,
			ownerName,
			ref)
	case resource.KindSecret:
		return r.processSecretRef(
			ctx,
			resourceMap,
			resourceTree,
			ownerKind,
			ownerNS,
			ownerName,
			ref)
	case resource.KindClusterTrustBundle:
		return r.processClusterTrustBundleRef(ctx, resourceMap, resourceTree, ref)
	default:
		return fmt.Errorf("unsupported ref kind: %s", refKind)
	}
}

// processCTPCACertificateRefs adds the referenced CACertificates in ClientTrafficPolicies
// to the resourceTree
func (r *gatewayAPIReconciler) processCTPCACertificateRefs(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	for _, policy := range resourceTree.ClientTrafficPolicies {
		tls := policy.Spec.TLS

		if tls != nil && tls.ClientValidation != nil {
			for _, caCertRef := range tls.ClientValidation.CACertificateRefs {
				caCertRefKind := string(ptr.Deref(caCertRef.Kind, resource.KindSecret))
				err := r.processSecretObjectRef(
					ctx,
					resourceMap,
					resourceTree,
					resource.KindClientTrafficPolicy,
					policy.Namespace,
					policy.Name,
					caCertRef,
					caCertRefKind)
				if err != nil {
					// we don't return an error here, because we want to continue
					// reconciling the rest of the ClientTrafficPolicies despite that this
					// reference is invalid.
					// This ClientTrafficPolicy will be marked as invalid in its status
					// when translating to IR because the referenced configmap can't be
					// found.

					// If the error is transient, we return it to allow Reconcile to retry.
					if isTransientError(err) {
						return err
					}
					r.log.Error(err,
						"failed to process CACertificateRef for ClientTrafficPolicy",
						"policy", policy, "caCertificateRef", caCertRef.Name, "kind", caCertRefKind)
				}
			}
		}
	}
	return nil
}

// processCTPCrlRefs adds the referenced CRLs in ClientTrafficPolicies
// to the resourceTree
func (r *gatewayAPIReconciler) processCTPCrlRefs(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	for _, policy := range resourceTree.ClientTrafficPolicies {
		tls := policy.Spec.TLS

		if tls != nil && tls.ClientValidation != nil && tls.ClientValidation.Crl != nil {
			for _, crlRef := range tls.ClientValidation.Crl.Refs {
				crlRefKind := string(ptr.Deref(crlRef.Kind, resource.KindSecret))
				err := r.processSecretObjectRef(
					ctx,
					resourceMap,
					resourceTree,
					resource.KindClientTrafficPolicy,
					policy.Namespace,
					policy.Name,
					crlRef,
					crlRefKind)
				if err != nil {
					// we don't return an error here, because we want to continue
					// reconciling the rest of the ClientTrafficPolicies despite that this
					// reference is invalid.
					// This ClientTrafficPolicy will be marked as invalid in its status
					// when translating to IR because the referenced configmap can't be
					// found.

					// If the error is transient, we return it to allow Reconcile to retry.
					if isTransientError(err) {
						return err
					}
					r.log.Error(err,
						"failed to process CRLRef for ClientTrafficPolicy",
						"policy", policy, "crlRef", crlRef.Name, "kind", crlRefKind)
				}
			}
		}
	}
	return nil
}

// processConfigMapRef adds the referenced ConfigMap to the resourceTree if it's valid.
// - If it exists in the same namespace as the owner.
// - If it exists in a different namespace, and there is a ReferenceGrant.
func (r *gatewayAPIReconciler) processConfigMapRef(
	ctx context.Context,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
	ownerKind string,
	ownerNS string,
	ownerName string,
	configMapRef gwapiv1.SecretObjectReference,
) error {
	configMap := new(corev1.ConfigMap)
	configMapNS := gatewayapi.NamespaceDerefOr(configMapRef.Namespace, ownerNS)
	if err := r.client.Get(ctx,
		types.NamespacedName{Namespace: configMapNS, Name: string(configMapRef.Name)},
		configMap); err != nil {
		return err
	}

	if configMapNS != ownerNS {
		from := ObjectKindNamespacedName{
			kind:      ownerKind,
			namespace: ownerNS,
			name:      ownerName,
		}
		to := ObjectKindNamespacedName{
			kind:      resource.KindConfigMap,
			namespace: configMapNS,
			name:      configMap.Name,
		}
		refGrant, err := r.findReferenceGrant(ctx, from, to)
		switch {
		case err != nil:
			return fmt.Errorf("failed to find ReferenceGrant: %w", err)
		case refGrant == nil:
			return fmt.Errorf(
				"no matching ReferenceGrants found: from %s/%s to %s/%s",
				from.kind, from.namespace, to.kind, to.namespace)
		default:
			// RefGrant found
			if !resourceMap.allAssociatedReferenceGrants.Has(utils.NamespacedName(refGrant).String()) {
				resourceMap.allAssociatedReferenceGrants.Insert(utils.NamespacedName(refGrant).String())
				resourceTree.ReferenceGrants = append(resourceTree.ReferenceGrants, refGrant)
				r.log.Info("added ReferenceGrant to resource map", "namespace", refGrant.Namespace,
					"name", refGrant.Name)
			}
		}
	}
	resourceMap.allAssociatedNamespaces.Insert(configMapNS)
	if !resourceMap.allAssociatedConfigMaps.Has(utils.NamespacedName(configMap).String()) {
		resourceMap.allAssociatedConfigMaps.Insert(utils.NamespacedName(configMap).String())
		resourceTree.ConfigMaps = append(resourceTree.ConfigMaps, configMap)
		r.log.Info("processing ConfigMap", "namespace", configMapNS, "name", string(configMapRef.Name))
	}
	return nil
}

// processBtpConfigMapRefs adds the referenced ConfigMaps in BackendTrafficPolicies
// to the resourceTree
func (r *gatewayAPIReconciler) processBtpConfigMapRefs(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	for _, policy := range resourceTree.BackendTrafficPolicies {
		for _, ro := range policy.Spec.ResponseOverride {
			if ro.Response != nil && ro.Response.Body != nil && ro.Response.Body.ValueRef != nil && string(ro.Response.Body.ValueRef.Kind) == resource.KindConfigMap {
				configMap := new(corev1.ConfigMap)
				err := r.client.Get(ctx,
					types.NamespacedName{Namespace: policy.Namespace, Name: string(ro.Response.Body.ValueRef.Name)},
					configMap,
				)
				// we don't return an error here, because we want to continue
				// reconciling the rest of the BackendTrafficPolicies despite that this
				// reference is invalid.
				// This BackendTrafficPolicies will be marked as invalid in its status
				// when translating to IR because the referenced configmap can't be
				// found.
				if err != nil {
					// If the error is transient, we return it to allow Reconcile to retry.
					if isTransientError(err) {
						return err
					}
					r.log.Error(err,
						"failed to process ResponseOverride ValueRef for BackendTrafficPolicy",
						"policy", policy, "ValueRef", ro.Response.Body.ValueRef.Name)
				}

				resourceMap.allAssociatedNamespaces.Insert(policy.Namespace)
				if !resourceMap.allAssociatedConfigMaps.Has(utils.NamespacedName(configMap).String()) {
					resourceMap.allAssociatedConfigMaps.Insert(utils.NamespacedName(configMap).String())
					resourceTree.ConfigMaps = append(resourceTree.ConfigMaps, configMap)
					r.log.Info("processing ConfigMap", "namespace", policy.Namespace, "name", string(ro.Response.Body.ValueRef.Name))
				}
			}
		}
	}
	return nil
}

func (r *gatewayAPIReconciler) getNamespace(ctx context.Context, name string) (*corev1.Namespace, error) {
	nsKey := types.NamespacedName{Name: name}
	ns := new(corev1.Namespace)
	if err := r.client.Get(ctx, nsKey, ns); err != nil {
		return nil, err
	}
	return ns, nil
}

func (r *gatewayAPIReconciler) findReferenceGrant(ctx context.Context, from, to ObjectKindNamespacedName) (*gwapiv1b1.ReferenceGrant, error) {
	refGrantList := new(gwapiv1b1.ReferenceGrantList)
	// A ReferenceGrant only applies to resources in its own namespace, so only list the grants in
	// the target namespace, and of those only the ones that allow references from the source
	// namespace to the target kind. The field index is kept per namespace, so this is a direct
	// lookup instead of listing every grant for the kind across the cluster.
	opts := &client.ListOptions{
		Namespace:     to.namespace,
		FieldSelector: fields.OneTermEqualSelector(refGrantFromNamespaceToKindIndex, refGrantFromNamespaceToKey(from.namespace, to.kind)),
	}
	if err := r.client.List(ctx, refGrantList, opts); err != nil {
		return nil, fmt.Errorf("failed to list ReferenceGrants: %w", err)
	}

	for i := range refGrantList.Items {
		refGrant := &refGrantList.Items[i]
		var fromAllowed bool
		for _, refGrantFrom := range refGrant.Spec.From {
			if string(refGrantFrom.Kind) == from.kind && string(refGrantFrom.Namespace) == from.namespace {
				fromAllowed = true
				break
			}
		}

		if !fromAllowed {
			continue
		}

		var toAllowed bool
		for _, refGrantTo := range refGrant.Spec.To {
			if string(refGrantTo.Kind) == to.kind && (refGrantTo.Name == nil || *refGrantTo.Name == "" || string(*refGrantTo.Name) == to.name) {
				toAllowed = true
				break
			}
		}

		if !toAllowed {
			continue
		}

		return refGrant, nil
	}

	// No ReferenceGrant found.
	return nil, nil
}

// processPolicyTargetReferenceGrants finds the ReferenceGrants that allow policies in this GatewayClass to reference resources in other namespaces, and adds them to the resourceTree.
func (r *gatewayAPIReconciler) processPolicyTargetReferenceGrants(
	ctx context.Context,
	resourceTree *resource.Resources,
	resourceMap *resourceMappings,
) error {
	targetNamespaces := sets.New[string]()
	for _, gateway := range resourceTree.Gateways {
		targetNamespaces.Insert(gateway.Namespace)
	}
	for _, listenerSet := range resourceTree.ListenerSets {
		targetNamespaces.Insert(listenerSet.Namespace)
	}
	for _, route := range resourceTree.HTTPRoutes {
		targetNamespaces.Insert(route.Namespace)
	}
	for _, route := range resourceTree.GRPCRoutes {
		targetNamespaces.Insert(route.Namespace)
	}
	for _, route := range resourceTree.TLSRoutes {
		targetNamespaces.Insert(route.Namespace)
	}
	for _, route := range resourceTree.TCPRoutes {
		targetNamespaces.Insert(route.Namespace)
	}
	for _, route := range resourceTree.UDPRoutes {
		targetNamespaces.Insert(route.Namespace)
	}
	if targetNamespaces.Len() == 0 {
		return nil
	}

	egGroupKind := func(kind string) schema.GroupKind {
		return schema.GroupKind{Group: egv1a1.GroupVersion.Group, Kind: kind}
	}
	clientTrafficPolicyGK := egGroupKind(resource.KindClientTrafficPolicy)
	backendTrafficPolicyGK := egGroupKind(resource.KindBackendTrafficPolicy)
	envoyExtensionPolicyGK := egGroupKind(resource.KindEnvoyExtensionPolicy)
	securityPolicyGK := egGroupKind(resource.KindSecurityPolicy)

	policyFromNamespaces := map[schema.GroupKind]sets.Set[string]{
		clientTrafficPolicyGK:  sets.New[string](),
		backendTrafficPolicyGK: sets.New[string](),
		envoyExtensionPolicyGK: sets.New[string](),
		securityPolicyGK:       sets.New[string](),
	}
	for _, policy := range resourceTree.ClientTrafficPolicies {
		policyFromNamespaces[clientTrafficPolicyGK].Insert(policy.Namespace)
	}
	for _, policy := range resourceTree.BackendTrafficPolicies {
		policyFromNamespaces[backendTrafficPolicyGK].Insert(policy.Namespace)
	}
	for _, policy := range resourceTree.EnvoyExtensionPolicies {
		policyFromNamespaces[envoyExtensionPolicyGK].Insert(policy.Namespace)
	}
	for _, policy := range resourceTree.SecurityPolicies {
		policyFromNamespaces[securityPolicyGK].Insert(policy.Namespace)
	}

	allowedTargetKinds := map[schema.GroupKind]sets.Set[string]{
		clientTrafficPolicyGK: sets.New[string](
			resource.KindGateway,
			resource.KindListenerSet,
		),
		backendTrafficPolicyGK: sets.New[string](
			resource.KindGateway,
			resource.KindListenerSet,
			resource.KindHTTPRoute,
			resource.KindGRPCRoute,
			resource.KindTLSRoute,
			resource.KindTCPRoute,
			resource.KindUDPRoute,
		),
		envoyExtensionPolicyGK: sets.New[string](
			resource.KindGateway,
			resource.KindListenerSet,
			resource.KindHTTPRoute,
			resource.KindGRPCRoute,
			resource.KindTLSRoute,
			resource.KindTCPRoute,
			resource.KindUDPRoute,
		),
		securityPolicyGK: sets.New[string](
			resource.KindGateway,
			resource.KindListenerSet,
			resource.KindHTTPRoute,
			resource.KindGRPCRoute,
			resource.KindTCPRoute,
			resource.KindTLSRoute,
			resource.KindUDPRoute,
		),
	}
	// ExtensionServerPolicies can target Gateways, ListenerSets, HTTPRoutes and GRPCRoutes in other namespaces
	// through targetSelectors. GatewayClass is cluster-scoped and doesn't need a ReferenceGrant.
	for i := range resourceTree.ExtensionServerPolicies {
		policy := &resourceTree.ExtensionServerPolicies[i]
		gk := policy.GroupVersionKind().GroupKind()
		if _, ok := policyFromNamespaces[gk]; !ok {
			policyFromNamespaces[gk] = sets.New[string]()
			allowedTargetKinds[gk] = sets.New[string](
				resource.KindGateway,
				resource.KindListenerSet,
				resource.KindHTTPRoute,
				resource.KindGRPCRoute,
			)
		}
		policyFromNamespaces[gk].Insert(policy.GetNamespace())
	}

	refGrantList := new(gwapiv1b1.ReferenceGrantList)
	if err := r.client.List(ctx, refGrantList); err != nil {
		return fmt.Errorf("failed to list ReferenceGrants: %w", err)
	}

	for i := range refGrantList.Items {
		refGrant := &refGrantList.Items[i]
		if !targetNamespaces.Has(refGrant.Namespace) {
			continue
		}
		if !policyTargetReferenceGrantAllowed(refGrant, policyFromNamespaces, allowedTargetKinds) {
			continue
		}

		key := utils.NamespacedName(refGrant).String()
		if resourceMap.allAssociatedReferenceGrants.Has(key) {
			continue
		}
		resourceMap.allAssociatedReferenceGrants.Insert(key)
		resourceTree.ReferenceGrants = append(resourceTree.ReferenceGrants, refGrant)
		r.log.Info("added policy target ReferenceGrant to resource map", "namespace", refGrant.Namespace, "name", refGrant.Name)
	}

	return nil
}

// policyTargetReferenceGrantAllowed checks if the ReferenceGrant allows any of the policies in this GatewayClass to reference resources in other namespaces.
// This is a coarse check that looks at the "from" and "to" of the ReferenceGrant to see if it potentially allows any valid reference from policies to gateways/routes.
// The detailed check is done in the Gateway API IR translation, where we check if the ReferenceGrant allows the specific reference from the specific policy to the specific gateway/route.
func policyTargetReferenceGrantAllowed(
	refGrant *gwapiv1b1.ReferenceGrant,
	policyFromNamespaces map[schema.GroupKind]sets.Set[string],
	allowedTargetKinds map[schema.GroupKind]sets.Set[string],
) bool {
	for _, refGrantFrom := range refGrant.Spec.From {
		fromGK := schema.GroupKind{Group: string(refGrantFrom.Group), Kind: string(refGrantFrom.Kind)}
		fromNamespaces, ok := policyFromNamespaces[fromGK]
		if !ok || !fromNamespaces.Has(string(refGrantFrom.Namespace)) {
			continue
		}

		for _, refGrantTo := range refGrant.Spec.To {
			if string(refGrantTo.Group) != gwapiv1.GroupName {
				continue
			}
			if allowedTargetKinds[fromGK].Has(string(refGrantTo.Kind)) {
				return true
			}
		}
	}

	return false
}

func (r *gatewayAPIReconciler) processGateways(ctx context.Context, managedGC *gwapiv1.GatewayClass, resourceTree *resource.Resources, resourceMap *resourceMappings) error {
	// Find gateways for the managedGC
	// Find the Gateways that reference this Class.
	gatewayList := &gwapiv1.GatewayList{}
	if err := r.client.List(ctx, gatewayList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(classGatewayIndex, managedGC.Name),
	}); err != nil {
		r.log.Error(err, "failed to list gateways for GatewayClass", "GatewayClass", managedGC.Name)
		return err
	}

	mergedGateways := false
	if r.isGatewayClassMerged(managedGC.Name) {
		mergedGateways = true
		// processGatewayClassParamsRef has been called for this GatewayClass, its EnvoyProxy should exist in resourceTree
		r.processServiceClusterForGatewayClass(ctx, resourceTree.EnvoyProxyForGatewayClass, managedGC, resourceMap)
	}

	if len(gatewayList.Items) == 0 {
		return nil
	}

	// The extension ref filters and backend resources are cluster-wide,
	// so they are collected once per GatewayClass instead of once per Gateway.
	if err := r.populateExtensionResources(ctx, resourceMap); err != nil {
		return err
	}

	for i := range gatewayList.Items {
		gtw := &gatewayList.Items[i]

		r.log.Info("processing Gateway", "namespace", gtw.Namespace, "name", gtw.Name)
		resourceMap.allAssociatedNamespaces.Insert(gtw.Namespace)

		for _, listener := range gtw.Spec.Listeners {
			// Get Secret for gateway if it exists.
			if terminatesTLS(&listener) {
				for _, certRef := range listener.TLS.CertificateRefs {
					if refsSecret(&certRef) {
						if err := r.processSecretRef(ctx,
							resourceMap, resourceTree,
							resource.KindGateway, gtw.Namespace, gtw.Name,
							certRef); err != nil {
							if isTransientError(err) {
								return err
							}
							r.log.Error(err, "failed to process TLS SecretRef for gateway",
								"gateway", gtw, "secretRef", certRef)
						}
					} else if r.isExtensionSecretResource(certRef.Group, gatewayapi.KindDerefOr(certRef.Kind, resource.KindSecret)) {
						if err := r.processExtensionSecretRef(ctx,
							resourceMap, resourceTree,
							resource.KindGateway, gtw.Namespace, gtw.Name,
							certRef); err != nil {
							if isTransientError(err) {
								return err
							}
							r.log.Error(err, "failed to process TLS extension secret ref for gateway",
								"gateway", gtw, "secretRef", certRef)
						}
					}
				}
			}
		}

		if gtw.Spec.TLS != nil {
			tls := gtw.Spec.TLS
			if tls.Backend != nil {
				certRef := tls.Backend.ClientCertificateRef
				if refsSecret(certRef) {
					if err := r.processSecretRef(ctx,
						resourceMap, resourceTree,
						resource.KindGateway, gtw.Namespace, gtw.Name,
						*certRef); err != nil {
						if isTransientError(err) {
							return err
						}
						r.log.Error(err, "failed to process TLS Backend ClientCertificateRef for gateway",
							"gateway", gtw, "clientCertificateRef", certRef)
					}
				}
			}

			if tls.Frontend != nil {
				if tls.Frontend.Default.Validation != nil {
					validation := tls.Frontend.Default.Validation
					for _, certRef := range validation.CACertificateRefs {
						err := r.processTLSCACertificateRefs(ctx, resourceTree, resourceMap,
							&gwapiv1.ObjectReference{
								Group:     certRef.Group,
								Kind:      certRef.Kind,
								Name:      certRef.Name,
								Namespace: certRef.Namespace,
							},
							&resource.ResourceMetadata{
								Kind:      resource.KindGateway,
								Name:      gtw.Name,
								Namespace: gtw.Namespace,
							})
						if isTransientError(err) {
							return err
						}
						if err != nil {
							r.log.Error(err, "failed to process default TLS Frontend CACertificateRefs for gateway",
								"gateway", gtw, "caCertificateRef", certRef)
						}
					}
				}
				for _, perPort := range tls.Frontend.PerPort {
					if perPort.TLS.Validation == nil {
						continue
					}
					for _, certRef := range perPort.TLS.Validation.CACertificateRefs {
						err := r.processTLSCACertificateRefs(ctx, resourceTree, resourceMap,
							&gwapiv1.ObjectReference{
								Group:     certRef.Group,
								Kind:      certRef.Kind,
								Name:      certRef.Name,
								Namespace: certRef.Namespace,
							},
							&resource.ResourceMetadata{
								Kind:      resource.KindGateway,
								Name:      gtw.Name,
								Namespace: gtw.Namespace,
							})
						if isTransientError(err) {
							return err
						}

						if err != nil {
							r.log.Error(err, "failed to process perPort TLS Frontend CACertificateRefs for gateway",
								"gateway", gtw, "port", perPort.Port, "caCertificateRef", certRef)
						}
					}
				}
			}
		}
		gtwNamespacedName := utils.NamespacedName(gtw).String()

		// ListenerSet Processing (must be done before route processing)
		if r.listenerSetCRDExists {
			if err := r.processListenerSets(ctx, gtwNamespacedName, resourceMap, resourceTree); err != nil {
				if isTransientError(err) {
					return err
				}
				r.log.Error(err, "failed to process ListenerSets for gateway", "namespace", gtw.Namespace, "name", gtw.Name)
			}
		}

		// Route Processing

		if r.tlsRouteCRDExists {
			// Get TLSRoute objects and check if it exists.
			if err := r.processTLSRoutes(ctx, gtwNamespacedName, resourceMap, resourceTree); err != nil {
				return err
			}
		}

		// Get HTTPRoute objects and check if it exists.
		if err := r.processHTTPRoutes(ctx, gtwNamespacedName, resourceMap, resourceTree); err != nil {
			return err
		}

		if r.grpcRouteCRDExists {
			// Get GRPCRoute objects and check if it exists.
			if err := r.processGRPCRoutes(ctx, gtwNamespacedName, resourceMap, resourceTree); err != nil {
				return err
			}
		}

		if r.tcpRouteCRDExists {
			// Get TCPRoute objects and check if it exists.
			if err := r.processTCPRoutes(ctx, gtwNamespacedName, resourceMap, resourceTree); err != nil {
				return err
			}
		}

		if r.udpRouteCRDExists {
			// Get UDPRoute objects and check if it exists.
			if err := r.processUDPRoutes(ctx, gtwNamespacedName, resourceMap, resourceTree); err != nil {
				return err
			}
		}

		// Discard Status to reduce memory consumption in watchable
		// It will be recomputed by the gateway-api layer
		gtw.Status = gwapiv1.GatewayStatus{}

		if err := r.processGatewayParamsRef(ctx, gtw, resourceMap, resourceTree); err != nil {
			// If the error is transient, we return it to allow Reconcile to retry.
			if isTransientError(err) {
				return err
			}
			// Update the Gateway status to not accepted if there is an error processing the parametersRef.
			// These not-accepted gateways will not be processed by the gateway-api layer, but their status will be
			// updated in the gateway-api layer along with other gateways. This is to avoid the potential race condition
			// of updating the status in both the controller and the gateway-api layer.
			status.UpdateGatewayStatusNotAccepted(gtw, gwapiv1.GatewayReasonInvalidParameters, err.Error())
			r.log.Error(err, "failed to process infrastructure.parametersRef for gateway", "namespace", gtw.Namespace, "name", gtw.Name)
		}

		if !mergedGateways {
			var ep *egv1a1.EnvoyProxy = nil
			if gtw.Spec.Infrastructure != nil && gtw.Spec.Infrastructure.ParametersRef != nil {
				// processGatewayParamsRef has been called for this gateway, its EnvoyProxy should exist in resourceTree
				ep = resourceTree.GetEnvoyProxy(gtw.Namespace, gtw.Spec.Infrastructure.ParametersRef.Name)
			}
			// when gateway's EnvoyProxy is nil and gatewayclass 's EnvoyProxy is not nil
			// the specified proxySvcName should get from gatewayclass's EnvoyProxy
			if ep == nil && resourceTree.EnvoyProxyForGatewayClass != nil {
				ep = resourceTree.EnvoyProxyForGatewayClass
			}
			r.processServiceClusterForGateway(ctx, ep, gtw, resourceMap)
		}

		if !resourceMap.allAssociatedGateways.Has(gtwNamespacedName) {
			resourceMap.allAssociatedGateways.Insert(gtwNamespacedName)
			resourceTree.Gateways = append(resourceTree.Gateways, gtw)
		}
	}

	return nil
}

// Called on a GatewayClass when merged gateways mode is enabled for it.
func (r *gatewayAPIReconciler) processServiceClusterForGatewayClass(ctx context.Context, ep *egv1a1.EnvoyProxy, gatewayClass *gwapiv1.GatewayClass, resourceMap *resourceMappings) {
	// Skip processing if topology injector is disabled
	if r.envoyGateway != nil && apihelpers.TopologyInjectorDisabled(r.envoyGateway) {
		return
	}

	proxySvcName, proxySvcNamespace := proxy.ExpectedResourceHashedName(gatewayClass.Name), r.namespace

	// Check if the service name was specified in EnvoyProxy
	if ep != nil {
		provider := apihelpers.GetEnvoyProxyProvider(ep)
		if provider.Kubernetes != nil && provider.Kubernetes.EnvoyService != nil && provider.Kubernetes.EnvoyService.Name != nil {
			proxySvcName = *provider.Kubernetes.EnvoyService.Name
		}
	}

	r.insertProxyServiceIfExists(ctx, proxySvcName, proxySvcNamespace, resourceMap)
}

// Called on a Gateway when merged gateways mode is not enabled for its parent GatewayClass.
func (r *gatewayAPIReconciler) processServiceClusterForGateway(ctx context.Context, ep *egv1a1.EnvoyProxy, gateway *gwapiv1.Gateway, resourceMap *resourceMappings) {
	// Skip processing if topology injector is disabled
	if r.envoyGateway != nil && apihelpers.TopologyInjectorDisabled(r.envoyGateway) {
		return
	}

	proxySvcName, proxySvcNamespace := proxy.ExpectedResourceHashedName(utils.NamespacedName(gateway).String()), r.namespace
	// Check if gateway namespaced mode is used. If it is, the service's name is the same as
	// the gateway's and it lives in the gateway's namespace not the controller's.
	if r.gatewayNamespaceMode {
		proxySvcName, proxySvcNamespace = gateway.Name, gateway.Namespace
	}

	// Check if the service name was specified in EnvoyProxy
	if ep != nil {
		provider := apihelpers.GetEnvoyProxyProvider(ep)
		if provider.Kubernetes != nil && provider.Kubernetes.EnvoyService != nil && provider.Kubernetes.EnvoyService.Name != nil {
			proxySvcName = *provider.Kubernetes.EnvoyService.Name
		}
	}

	r.insertProxyServiceIfExists(ctx, proxySvcName, proxySvcNamespace, resourceMap)
}

func (r *gatewayAPIReconciler) insertProxyServiceIfExists(ctx context.Context, name, namespace string, resourceMap *resourceMappings) {
	svcNN := types.NamespacedName{Name: name, Namespace: namespace}
	svc := new(corev1.Service)
	err := r.client.Get(ctx, svcNN, svc)
	// Only insert if service exists
	if err != nil {
		if !kerrors.IsNotFound(err) {
			r.log.Info("failed to get proxy service", "namespace", namespace, "name", name, "error", err)
		}
		return
	}
	resourceMap.insertBackendRef(gwapiv1.BackendObjectReference{
		Kind:      new(gwapiv1.Kind(resource.KindService)),
		Namespace: gatewayapi.NamespacePtr(svc.Namespace),
		Name:      gwapiv1.ObjectName(svc.Name),
	})
}

// policyTargetsInTree reports whether a policy has at least one target that belongs to
// this GatewayClass's resources. Target refs and target selectors are both considered.
// The filter is deliberately loose: target kinds that are resolved later in the reconcile
// (a Service or a Backend, for example) are treated as a match, so the filter may keep
// extra policies, but must never drop one that could apply.
func policyTargetsInTree(
	policyNamespace string,
	targets egv1a1.PolicyTargetReferences,
	resourceTree *resource.Resources,
	resourceMap *resourceMappings,
) bool {
	targetRefs := targets.GetTargetRefs()
	if len(targetRefs) == 0 && len(targets.TargetSelectors) == 0 {
		return true
	}
	return policyTargetRefsInTree(policyNamespace, targetRefs, resourceTree, resourceMap) ||
		policyTargetSelectorsInTree(policyNamespace, targets.TargetSelectors, resourceTree)
}

// policyTargetRefsInTree reports whether at least one of the targetRefs belongs to this
// GatewayClass's resources.
func policyTargetRefsInTree(
	policyNamespace string,
	targetRefs []gwapiv1.LocalPolicyTargetReferenceWithSectionName,
	resourceTree *resource.Resources,
	resourceMap *resourceMappings,
) bool {
	for _, targetRef := range targetRefs {
		if string(targetRef.Group) != gwapiv1.GroupName {
			return true
		}
		key := types.NamespacedName{Namespace: policyNamespace, Name: string(targetRef.Name)}.String()
		switch string(targetRef.Kind) {
		case resource.KindGateway:
			if resourceMap.allAssociatedGateways.Has(key) {
				return true
			}
		case resource.KindListenerSet:
			if resourceMap.allAssociatedListenerSets.Has(key) {
				return true
			}
		case resource.KindHTTPRoute:
			if resourceMap.allAssociatedHTTPRoutes.Has(key) {
				return true
			}
		case resource.KindGRPCRoute:
			if resourceMap.allAssociatedGRPCRoutes.Has(key) {
				return true
			}
		case resource.KindTLSRoute:
			if resourceMap.allAssociatedTLSRoutes.Has(key) {
				return true
			}
		case resource.KindTCPRoute:
			if resourceMap.allAssociatedTCPRoutes.Has(key) {
				return true
			}
		case resource.KindUDPRoute:
			if resourceMap.allAssociatedUDPRoutes.Has(key) {
				return true
			}
		case resource.KindGatewayClass:
			if resourceTree.GatewayClass != nil && resourceTree.GatewayClass.Name == string(targetRef.Name) {
				return true
			}
		default:
			return true
		}
	}

	return false
}

// policyTargetSelectorsInTree reports whether at least one target selector matches a
// resource already in this GatewayClass's tree. Selectors over kinds this filter does not
// track are treated as a match so the policy is kept.
func policyTargetSelectorsInTree(
	policyNamespace string,
	selectors []egv1a1.TargetSelector,
	resourceTree *resource.Resources,
) bool {
	for _, selector := range selectors {
		group := string(gwapiv1.GroupName)
		if selector.Group != nil {
			group = string(*selector.Group)
		}
		if group != gwapiv1.GroupName {
			return true
		}

		labelSelector, err := metav1.LabelSelectorAsSelector(&metav1.LabelSelector{
			MatchLabels:      selector.MatchLabels,
			MatchExpressions: selector.MatchExpressions,
		})
		if err != nil {
			return true
		}

		matches := func(namespace string, objLabels map[string]string) bool {
			return selectorNamespaceMatches(selector.Namespaces, policyNamespace, namespace) &&
				labelSelector.Matches(labels.Set(objLabels))
		}

		switch string(selector.Kind) {
		case resource.KindGateway:
			for _, gw := range resourceTree.Gateways {
				if matches(gw.Namespace, gw.Labels) {
					return true
				}
			}
		case resource.KindListenerSet:
			for _, ls := range resourceTree.ListenerSets {
				if matches(ls.Namespace, ls.Labels) {
					return true
				}
			}
		case resource.KindHTTPRoute:
			for _, route := range resourceTree.HTTPRoutes {
				if matches(route.Namespace, route.Labels) {
					return true
				}
			}
		case resource.KindGRPCRoute:
			for _, route := range resourceTree.GRPCRoutes {
				if matches(route.Namespace, route.Labels) {
					return true
				}
			}
		case resource.KindTLSRoute:
			for _, route := range resourceTree.TLSRoutes {
				if matches(route.Namespace, route.Labels) {
					return true
				}
			}
		case resource.KindTCPRoute:
			for _, route := range resourceTree.TCPRoutes {
				if matches(route.Namespace, route.Labels) {
					return true
				}
			}
		case resource.KindUDPRoute:
			for _, route := range resourceTree.UDPRoutes {
				if matches(route.Namespace, route.Labels) {
					return true
				}
			}
		default:
			// Kinds handled later in translation (Service, ServiceImport, Backend, ...)
			// are not tracked here, so keep the policy to avoid dropping a needed one.
			return true
		}
	}

	return false
}

func selectorNamespaceMatches(ns *egv1a1.TargetSelectorNamespaces, policyNamespace, targetNamespace string) bool {
	if ns == nil {
		return targetNamespace == policyNamespace
	}
	switch ns.From {
	case "", egv1a1.TargetNamespaceFromSame:
		return targetNamespace == policyNamespace
	case egv1a1.TargetNamespaceFromAll:
		return true
	case egv1a1.TargetNamespaceFromSelector:
		// Namespace objects are not available while policies are collected, so treat
		// this as matching all namespaces to avoid dropping a potentially matching policy.
		return true
	default:
		return true
	}
}

// processEnvoyPatchPolicies adds EnvoyPatchPolicies to the resourceTree
func (r *gatewayAPIReconciler) processEnvoyPatchPolicies(ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings) error {
	envoyPatchPolicies := egv1a1.EnvoyPatchPolicyList{}
	if err := r.client.List(ctx, &envoyPatchPolicies, client.UnsafeDisableDeepCopy); err != nil {
		return fmt.Errorf("error listing EnvoyPatchPolicies: %w", err)
	}

	for i := range envoyPatchPolicies.Items {
		envoyPatchPolicy := &envoyPatchPolicies.Items[i]
		if !policyTargetRefsInTree(envoyPatchPolicy.Namespace, []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
			{LocalPolicyTargetReference: envoyPatchPolicy.Spec.TargetRef},
		}, resourceTree, resourceMap) {
			continue
		}
		// Discard Status to reduce memory consumption in watchable
		// It will be recomputed by the gateway-api layer
		envoyPatchPolicy.Status = gwapiv1.PolicyStatus{}
		// TypeMeta is not populated when listing with UnsafeDisableDeepCopy. Items[i] is a
		// value copy of the cached object, so setting it here does not mutate the cache.
		envoyPatchPolicy.SetGroupVersionKind(egv1a1.GroupVersion.WithKind(egv1a1.KindEnvoyPatchPolicy))
		if !resourceMap.allAssociatedEnvoyPatchPolicies.Has(utils.NamespacedName(envoyPatchPolicy).String()) {
			resourceMap.allAssociatedEnvoyPatchPolicies.Insert(utils.NamespacedName(envoyPatchPolicy).String())
			resourceTree.EnvoyPatchPolicies = append(resourceTree.EnvoyPatchPolicies, envoyPatchPolicy)
		}
	}
	return nil
}

// processClientTrafficPolicies adds ClientTrafficPolicies to the resourceTree
func (r *gatewayAPIReconciler) processClientTrafficPolicies(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	clientTrafficPolicies := egv1a1.ClientTrafficPolicyList{}
	if err := r.client.List(ctx, &clientTrafficPolicies, client.UnsafeDisableDeepCopy); err != nil {
		return fmt.Errorf("error listing ClientTrafficPolicies: %w", err)
	}

	for i := range clientTrafficPolicies.Items {
		clientTrafficPolicy := &clientTrafficPolicies.Items[i]
		if !policyTargetsInTree(clientTrafficPolicy.Namespace, clientTrafficPolicy.Spec.PolicyTargetReferences, resourceTree, resourceMap) {
			continue
		}
		// Discard Status to reduce memory consumption in watchable
		// It will be recomputed by the gateway-api layer
		clientTrafficPolicy.Status = gwapiv1.PolicyStatus{}
		// TypeMeta is not populated when listing with UnsafeDisableDeepCopy. Items[i] is a
		// value copy of the cached object, so setting it here does not mutate the cache.
		clientTrafficPolicy.SetGroupVersionKind(egv1a1.GroupVersion.WithKind(egv1a1.KindClientTrafficPolicy))
		if !resourceMap.allAssociatedClientTrafficPolicies.Has(utils.NamespacedName(clientTrafficPolicy).String()) {
			resourceMap.allAssociatedClientTrafficPolicies.Insert(utils.NamespacedName(clientTrafficPolicy).String())
			resourceTree.ClientTrafficPolicies = append(resourceTree.ClientTrafficPolicies, clientTrafficPolicy)
		}
	}

	if err := r.processCTPCACertificateRefs(ctx, resourceTree, resourceMap); err != nil {
		return err
	}
	return r.processCTPCrlRefs(ctx, resourceTree, resourceMap)
}

func (r *gatewayAPIReconciler) processListenerSets(ctx context.Context, gatewayNamespaceName string,
	resourceMap *resourceMappings, resourceTree *resource.Resources,
) error {
	resourceMap.gatewayToListenerSets[gatewayNamespaceName] = nil

	listenerSetList := &gwapiv1.ListenerSetList{}
	if err := r.client.List(ctx, listenerSetList, &client.ListOptions{
		FieldSelector: fields.OneTermEqualSelector(gatewayListenerSetIndex, gatewayNamespaceName),
	}); err != nil {
		r.log.Error(err, "failed to list ListenerSets", "gateway", gatewayNamespaceName)
		return err
	}

	for i := range listenerSetList.Items {
		ls := &listenerSetList.Items[i]

		key := utils.NamespacedName(ls).String()
		if resourceMap.allAssociatedListenerSets.Has(key) {
			continue
		}

		for _, listener := range ls.Spec.Listeners {
			// Listener TLS is optional; only process when TLS termination occurs.
			if !isListenerEntryTerminatesTLS(&listener) {
				continue
			}

			for _, certRef := range listener.TLS.CertificateRefs {
				if refsSecret(&certRef) {
					if err := r.processSecretRef(ctx,
						resourceMap, resourceTree,
						resource.KindListenerSet, ls.Namespace, ls.Name,
						certRef); err != nil {
						if isTransientError(err) {
							return err
						}
						r.log.Error(err, "failed to process TLS SecretRef for ListenerSet",
							"listenerSet", ls, "secretRef", certRef)
					}
				} else if r.isExtensionSecretResource(certRef.Group, gatewayapi.KindDerefOr(certRef.Kind, resource.KindSecret)) {
					if err := r.processExtensionSecretRef(ctx,
						resourceMap, resourceTree,
						resource.KindListenerSet, ls.Namespace, ls.Name,
						certRef); err != nil {
						if isTransientError(err) {
							return err
						}
						r.log.Error(err, "failed to process TLS extension secret ref for ListenerSet",
							"listenerSet", ls, "secretRef", certRef)
					}
				}
			}
		}

		// Drop Status to reduce memory
		ls.Status = gwapiv1.ListenerSetStatus{}
		resourceMap.allAssociatedNamespaces.Insert(ls.Namespace)
		resourceMap.allAssociatedListenerSets.Insert(key)
		resourceMap.gatewayToListenerSets[gatewayNamespaceName] = append(
			resourceMap.gatewayToListenerSets[gatewayNamespaceName],
			utils.NamespacedName(ls),
		)
		resourceTree.ListenerSets = append(resourceTree.ListenerSets, ls)
	}

	return nil
}

// processBackendTrafficPolicies adds BackendTrafficPolicies to the resourceTree
func (r *gatewayAPIReconciler) processBackendTrafficPolicies(ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	backendTrafficPolicies := egv1a1.BackendTrafficPolicyList{}
	if err := r.client.List(ctx, &backendTrafficPolicies, client.UnsafeDisableDeepCopy); err != nil {
		return fmt.Errorf("error listing BackendTrafficPolicies: %w", err)
	}

	for i := range backendTrafficPolicies.Items {
		backendTrafficPolicy := &backendTrafficPolicies.Items[i]
		if !policyTargetsInTree(backendTrafficPolicy.Namespace, backendTrafficPolicy.Spec.PolicyTargetReferences, resourceTree, resourceMap) {
			continue
		}
		// Discard Status to reduce memory consumption in watchable
		// It will be recomputed by the gateway-api layer
		backendTrafficPolicy.Status = gwapiv1.PolicyStatus{}
		// TypeMeta is not populated when listing with UnsafeDisableDeepCopy. Items[i] is a
		// value copy of the cached object, so setting it here does not mutate the cache.
		backendTrafficPolicy.SetGroupVersionKind(egv1a1.GroupVersion.WithKind(egv1a1.KindBackendTrafficPolicy))
		if !resourceMap.allAssociatedBackendTrafficPolicies.Has(utils.NamespacedName(backendTrafficPolicy).String()) {
			resourceMap.allAssociatedBackendTrafficPolicies.Insert(utils.NamespacedName(backendTrafficPolicy).String())
			resourceTree.BackendTrafficPolicies = append(resourceTree.BackendTrafficPolicies, backendTrafficPolicy)
		}
	}
	return r.processBtpConfigMapRefs(ctx, resourceTree, resourceMap)
}

// processSecurityPolicies adds SecurityPolicies and their referenced resources to the resourceTree
func (r *gatewayAPIReconciler) processSecurityPolicies(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	securityPolicies := egv1a1.SecurityPolicyList{}
	if err := r.client.List(ctx, &securityPolicies, client.UnsafeDisableDeepCopy); err != nil {
		return fmt.Errorf("error listing SecurityPolicies: %w", err)
	}

	for i := range securityPolicies.Items {
		securityPolicy := &securityPolicies.Items[i]
		if !policyTargetsInTree(securityPolicy.Namespace, securityPolicy.Spec.PolicyTargetReferences, resourceTree, resourceMap) {
			continue
		}
		// Discard Status to reduce memory consumption in watchable
		// It will be recomputed by the gateway-api layer
		securityPolicy.Status = gwapiv1.PolicyStatus{}
		// TypeMeta is not populated when listing with UnsafeDisableDeepCopy. Items[i] is a
		// value copy of the cached object, so setting it here does not mutate the cache.
		securityPolicy.SetGroupVersionKind(egv1a1.GroupVersion.WithKind(egv1a1.KindSecurityPolicy))
		if !resourceMap.allAssociatedSecurityPolicies.Has(utils.NamespacedName(securityPolicy).String()) {
			resourceMap.allAssociatedSecurityPolicies.Insert(utils.NamespacedName(securityPolicy).String())
			resourceTree.SecurityPolicies = append(resourceTree.SecurityPolicies, securityPolicy)
		}
	}

	// Add the referenced Resources in SecurityPolicies to the resourceTree
	return r.processSecurityPolicyObjectRefs(ctx, resourceTree, resourceMap)
}

// processBackendTLSPolicies adds BackendTLSPolicies and their referenced resources to the resourceTree
func (r *gatewayAPIReconciler) processBackendTLSPolicies(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	backendTLSPolicies := gwapiv1.BackendTLSPolicyList{}
	if err := r.client.List(ctx, &backendTLSPolicies, client.UnsafeDisableDeepCopy); err != nil {
		return fmt.Errorf("error listing BackendTLSPolicies: %w", err)
	}

	for i := range backendTLSPolicies.Items {
		backendTLSPolicy := &backendTLSPolicies.Items[i]
		// Discard Status to reduce memory consumption in watchable
		// It will be recomputed by the gateway-api layer
		backendTLSPolicy.Status = gwapiv1.PolicyStatus{}
		// TypeMeta is not populated when listing with UnsafeDisableDeepCopy. Items[i] is a
		// value copy of the cached object, so setting it here does not mutate the cache.
		backendTLSPolicy.SetGroupVersionKind(gwapiv1.SchemeGroupVersion.WithKind(resource.KindBackendTLSPolicy))
		if !resourceMap.allAssociatedBackendTLSPolicies.Has(utils.NamespacedName(backendTLSPolicy).String()) {
			resourceMap.allAssociatedBackendTLSPolicies.Insert(utils.NamespacedName(backendTLSPolicy).String())
			resourceTree.BackendTLSPolicies = append(resourceTree.BackendTLSPolicies, backendTLSPolicy)
		}
	}

	// Add the referenced Secrets and ConfigMaps in BackendTLSPolicies to the resourceTree.
	return r.processBackendTLSPolicyRefs(ctx, resourceTree, resourceMap)
}

// removeFinalizer removes the GatewayClass finalizer from the provided gc, if it exists.
func (r *gatewayAPIReconciler) removeFinalizer(ctx context.Context, gc *gwapiv1.GatewayClass) error {
	if slices.Contains(gc.Finalizers, gatewayClassFinalizer) {
		base := client.MergeFrom(gc.DeepCopy())
		gc.Finalizers = slices.DeleteFunc(gc.Finalizers, func(s string) bool {
			return s == gatewayClassFinalizer
		})
		if err := r.client.Patch(ctx, gc, base); err != nil {
			return fmt.Errorf("failed to remove finalizer from gatewayclass %s: %w", gc.Name, err)
		}
	}
	return nil
}

// addFinalizer adds the gatewayclass finalizer to the provided gc, if it doesn't exist.
func (r *gatewayAPIReconciler) addFinalizer(ctx context.Context, gc *gwapiv1.GatewayClass) error {
	if !slices.Contains(gc.Finalizers, gatewayClassFinalizer) {
		base := client.MergeFrom(gc.DeepCopy())
		gc.Finalizers = append(gc.Finalizers, gatewayClassFinalizer)
		if err := r.client.Patch(ctx, gc, base); err != nil {
			return fmt.Errorf("failed to add finalizer to gatewayclass %s: %w", gc.Name, err)
		}
	}
	return nil
}

// watchResources watches gateway api resources.
func (r *gatewayAPIReconciler) watchResources(ctx context.Context, mgr manager.Manager, c controller.Controller) error {
	// Upon leader election, we retrigger the reconciliation process to allow the elected leader to
	// process status updates and infrastructure changes. This step is crucial for synchronizing resources
	// that may have been altered or introduced while there was no elected leader.
	if err := c.Watch(NewWatchAndReconcileSource(mgr.Elected(), &gwapiv1.GatewayClass{}, handler.EnqueueRequestsFromMapFunc(r.enqueueClass))); err != nil {
		return fmt.Errorf("failed to watch GatewayClass: %w", err)
	}

	if err := c.Watch(
		source.Kind(mgr.GetCache(), &gwapiv1.GatewayClass{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, gc *gwapiv1.GatewayClass) []reconcile.Request {
				return r.enqueueClass(ctx, gc)
			}),
			&predicate.TypedGenerationChangedPredicate[*gwapiv1.GatewayClass]{},
			predicate.NewTypedPredicateFuncs(r.hasMatchingController))); err != nil {
		return fmt.Errorf("failed to watch GatewayClass: %w", err)
	}

	discoveryClient, err := discovery.NewDiscoveryClientForConfig(mgr.GetConfig())
	if err != nil {
		return fmt.Errorf("failed to create discovery client: %w", err)
	}
	checkCRD := func(kind, groupVersion string) (bool, error) {
		exists, err := r.crdExists(ctx, discoveryClient, kind, groupVersion)
		if err != nil {
			return false, fmt.Errorf("failed to discover %s CRD: %w", kind, err)
		}
		return exists, nil
	}

	r.epCRDExists, err = checkCRD(resource.KindEnvoyProxy, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.epCRDExists {
		r.log.Info("EnvoyProxy CRD not found, skipping EnvoyProxy watch")
	} else {
		epPredicates := []predicate.TypedPredicate[*egv1a1.EnvoyProxy]{
			&predicate.TypedGenerationChangedPredicate[*egv1a1.EnvoyProxy]{},
		}
		if r.namespaceLabel != nil {
			epPredicates = append(epPredicates, predicate.NewTypedPredicateFuncs(func(ep *egv1a1.EnvoyProxy) bool {
				return r.hasMatchingNamespaceLabels(ep)
			}))
		}

		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.EnvoyProxy{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, t *egv1a1.EnvoyProxy) []reconcile.Request {
					return r.enqueueClass(ctx, t)
				}),
				epPredicates...)); err != nil {
			return err
		}
		if err := addEnvoyProxyIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	// Watch Gateway CRUDs and reconcile affected GatewayClass.
	gPredicates := []predicate.TypedPredicate[*gwapiv1.Gateway]{
		metadataPredicate[*gwapiv1.Gateway](),
		r.controlledGatewayPredicate(),
	}
	if r.namespaceLabel != nil {
		gPredicates = append(gPredicates, predicate.NewTypedPredicateFuncs(func(gtw *gwapiv1.Gateway) bool {
			return r.hasMatchingNamespaceLabels(gtw)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &gwapiv1.Gateway{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, gtw *gwapiv1.Gateway) []reconcile.Request {
				return r.enqueueClass(ctx, gtw)
			}),
			gPredicates...)); err != nil {
		return err
	}
	if err := addGatewayIndexers(ctx, mgr); err != nil {
		return err
	}

	// The watches for ListenerSet, GRPCRoute, TLSRoute, TCPRoute and UDPRoute are all optional. These
	// kinds are in the Gateway API standard channel today (ListenerSet and TLSRoute graduated in
	// v1.5, TCPRoute and UDPRoute in v1.6), but they are still not guaranteed to be installed:
	//   - The cluster may run an older Gateway API bundle, or a standard channel bundle from before
	//     the kind graduated, so the kind is simply not there.
	//   - Some managed Kubernetes offerings install only a curated subset of the standard channel and
	//     don't let users add the missing CRDs. For example, GKE's managed gateway-api-crds addon
	//     ships Gateway API v1.5 without ListenerSet and GRPCRoute, because the GKE Gateway
	//     controller doesn't implement them.
	// Envoy Gateway must start on those clusters instead of crash-looping: an absent kind can't be
	// used there anyway, so its absence should disable the feature, not take down the controller.
	r.listenerSetCRDExists, err = checkCRD(resource.KindListenerSet, gwapiv1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.listenerSetCRDExists {
		r.log.Info("ListenerSet CRD not found, skipping ListenerSet watch")
	} else {
		xlsPredicates := []predicate.TypedPredicate[*gwapiv1.ListenerSet]{
			metadataPredicate[*gwapiv1.ListenerSet](),
		}
		if r.namespaceLabel != nil {
			xlsPredicates = append(xlsPredicates, predicate.NewTypedPredicateFuncs(func(obj *gwapiv1.ListenerSet) bool {
				return r.hasMatchingNamespaceLabels(obj)
			}))
		}

		if err := c.Watch(
			source.Kind(mgr.GetCache(), &gwapiv1.ListenerSet{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, obj *gwapiv1.ListenerSet) []reconcile.Request {
					return r.enqueueClass(ctx, obj)
				}),
				xlsPredicates...)); err != nil {
			return err
		}
		if err := addListenerSetIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	if err := c.Watch(
		source.Kind(mgr.GetCache(), &corev1.Namespace{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, ns *corev1.Namespace) []reconcile.Request {
				// Gateway listener restricts route attachment with allowedRoutes.namespaces.from: Selector,
				// or a Gateway restricts ListenerSet attachment with allowedListeners.namespaces.from: Selector:
				// changing a namespace's labels after a Route or ListenerSet in it has been evaluated should
				// trigger re-evaluation.
				// It's hard to determine which Gateway/GatewayClass(es) are affected by a namespace label change,
				// so we enqueue all GatewayClasses for reconciliation.
				// Any namespace holding a candidate Route is already tracked in allAssociatedNamespaces by
				// the route processors (processHTTPRoutes et al.) regardless of whether it currently
				// satisfies any listener's selector, and is re-fetched fresh on every reconcile (see the
				// allAssociatedNamespaces loop that builds gwcResource.Namespaces). So a label change on a
				// namespace that actually contains a candidate route always shows up as a genuine diff in
				// Resources.Namespaces and triggers a retranslation; a label change on any other namespace
				// touches nothing tracked and correctly no-ops via the normal reflect.DeepEqual dedup.
				if !r.hasNamespaceSelectorListener(ctx) {
					return nil
				}
				return r.enqueueClass(ctx, ns)
			}),
			predicate.NewTypedPredicateFuncs(func(_ *corev1.Namespace) bool {
				// TODO: respect the namespaceLabel filter here, but we need to be careful
				// about the case where the label is removed from a namespace, which should trigger a reconciliation.
				return true
			}))); err != nil {
		return fmt.Errorf("failed to watch Namespace: %w", err)
	}

	// Watch HTTPRoute CRUDs and process affected Gateways.
	httprPredicates := commonPredicates[*gwapiv1.HTTPRoute]()
	if r.namespaceLabel != nil {
		httprPredicates = append(httprPredicates, predicate.NewTypedPredicateFuncs(func(hr *gwapiv1.HTTPRoute) bool {
			return r.hasMatchingNamespaceLabels(hr)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &gwapiv1.HTTPRoute{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, route *gwapiv1.HTTPRoute) []reconcile.Request {
				return r.enqueueClass(ctx, route)
			}),
			httprPredicates...)); err != nil {
		return err
	}
	if err := addHTTPRouteIndexers(ctx, mgr); err != nil {
		return err
	}

	r.grpcRouteCRDExists, err = checkCRD(resource.KindGRPCRoute, gwapiv1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.grpcRouteCRDExists {
		r.log.Info("GRPCRoute CRD not found, skipping GRPCRoute watch")
	} else {
		// Watch GRPCRoute CRUDs and process affected Gateways.
		grpcrPredicates := commonPredicates[*gwapiv1.GRPCRoute]()
		if r.namespaceLabel != nil {
			grpcrPredicates = append(grpcrPredicates, predicate.NewTypedPredicateFuncs(func(grpc *gwapiv1.GRPCRoute) bool {
				return r.hasMatchingNamespaceLabels(grpc)
			}))
		}
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &gwapiv1.GRPCRoute{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, route *gwapiv1.GRPCRoute) []reconcile.Request {
					return r.enqueueClass(ctx, route)
				}),
				grpcrPredicates...)); err != nil {
			return err
		}
		if err := addGRPCRouteIndexers(ctx, mgr); err != nil {
			return err
		}
	}
	r.tlsRouteCRDExists, err = checkCRD(resource.KindTLSRoute, gwapiv1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.tlsRouteCRDExists {
		r.log.Info("TLSRoute CRD not found, skipping TLSRoute watch")
	} else {
		// Watch TLSRoute CRUDs and process affected Gateways.
		tlsrPredicates := commonPredicates[*gwapiv1.TLSRoute]()
		if r.namespaceLabel != nil {
			tlsrPredicates = append(tlsrPredicates, predicate.NewTypedPredicateFuncs(func(route *gwapiv1.TLSRoute) bool {
				return r.hasMatchingNamespaceLabels(route)
			}))
		}
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &gwapiv1.TLSRoute{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, route *gwapiv1.TLSRoute) []reconcile.Request {
					return r.enqueueClass(ctx, route)
				}),
				tlsrPredicates...)); err != nil {
			return err
		}
		if err := addTLSRouteIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	r.udpRouteCRDExists, err = checkCRD(resource.KindUDPRoute, gwapiv1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.udpRouteCRDExists {
		r.log.Info("UDPRoute CRD not found, skipping UDPRoute watch")
	} else {
		// Watch UDPRoute CRUDs and process affected Gateways.
		udprPredicates := commonPredicates[*gwapiv1.UDPRoute]()
		if r.namespaceLabel != nil {
			udprPredicates = append(udprPredicates, predicate.NewTypedPredicateFuncs(func(route *gwapiv1.UDPRoute) bool {
				return r.hasMatchingNamespaceLabels(route)
			}))
		}
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &gwapiv1.UDPRoute{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, route *gwapiv1.UDPRoute) []reconcile.Request {
					return r.enqueueClass(ctx, route)
				}),
				udprPredicates...)); err != nil {
			return err
		}
		if err := addUDPRouteIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	r.tcpRouteCRDExists, err = checkCRD(resource.KindTCPRoute, gwapiv1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.tcpRouteCRDExists {
		r.log.Info("TCPRoute CRD not found, skipping TCPRoute watch")
	} else {
		// Watch TCPRoute CRUDs and process affected Gateways.
		tcprPredicates := commonPredicates[*gwapiv1.TCPRoute]()
		if r.namespaceLabel != nil {
			tcprPredicates = append(tcprPredicates, predicate.NewTypedPredicateFuncs(func(route *gwapiv1.TCPRoute) bool {
				return r.hasMatchingNamespaceLabels(route)
			}))
		}
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &gwapiv1.TCPRoute{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, route *gwapiv1.TCPRoute) []reconcile.Request {
					return r.enqueueClass(ctx, route)
				}),
				tcprPredicates...)); err != nil {
			return err
		}
		if err := addTCPRouteIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	// Watch Service CRUDs and process affected *Route objects.
	servicePredicates := []predicate.TypedPredicate[*corev1.Service]{
		predicate.NewTypedPredicateFuncs(func(svc *corev1.Service) bool {
			return r.validateServiceForReconcile(svc)
		}),
	}
	if r.namespaceLabel != nil {
		servicePredicates = append(servicePredicates, predicate.NewTypedPredicateFuncs(func(svc *corev1.Service) bool {
			return r.hasMatchingNamespaceLabels(svc)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &corev1.Service{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, svc *corev1.Service) []reconcile.Request {
				return r.enqueueClass(ctx, svc)
			}),
			servicePredicates...)); err != nil {
		return err
	}

	// Watch ServiceImport CRUDs and process affected *Route objects.
	r.serviceImportCRDExists, err = checkCRD(resource.KindServiceImport, mcsapiv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.serviceImportCRDExists {
		r.log.Info("ServiceImport CRD not found, skipping ServiceImport watch")
	} else {
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &mcsapiv1a1.ServiceImport{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, si *mcsapiv1a1.ServiceImport) []reconcile.Request {
					return r.enqueueClass(ctx, si)
				}),
				metadataPredicate[*mcsapiv1a1.ServiceImport](),
				predicate.NewTypedPredicateFuncs(func(si *mcsapiv1a1.ServiceImport) bool {
					return r.validateServiceImportForReconcile(si)
				}))); err != nil {
			// ServiceImport is not available in the cluster, skip the watch and not throw error.
			r.log.Info("unable to watch ServiceImport: %s", err.Error())
		}
	}

	// Watch EndpointSlice CRUDs and process affected *Route objects.
	esPredicates := []predicate.TypedPredicate[*discoveryv1.EndpointSlice]{
		predicate.TypedGenerationChangedPredicate[*discoveryv1.EndpointSlice]{},
		predicate.NewTypedPredicateFuncs(func(eps *discoveryv1.EndpointSlice) bool {
			return r.validateEndpointSliceForReconcile(eps)
		}),
	}
	if r.namespaceLabel != nil {
		esPredicates = append(esPredicates, predicate.NewTypedPredicateFuncs(func(eps *discoveryv1.EndpointSlice) bool {
			return r.hasMatchingNamespaceLabels(eps)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &discoveryv1.EndpointSlice{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, si *discoveryv1.EndpointSlice) []reconcile.Request {
				return r.enqueueClass(ctx, si)
			}),
			esPredicates...)); err != nil {
		return err
	}
	if r.endpointSliceIndexEnabled() {
		if err := addEndpointSliceIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	// we didn't check if the backend CRD exists every time for performance,
	// please make sure r.backendCRDExists is setting correctly before calling this
	r.backendCRDExists, err = checkCRD(resource.KindBackend, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if r.backendAPIDisabled() {
		if !r.backendCRDExists {
			r.log.Info("Backend CRD not found, skipping Backend watch")
		} else {
			r.log.Info("Backend API disabled, skipping Backend watch")
		}
	} else {
		// Watch Backend CRUDs and process affected *Route objects.
		backendPredicates := []predicate.TypedPredicate[*egv1a1.Backend]{
			metadataPredicate[*egv1a1.Backend](),
			predicate.NewTypedPredicateFuncs(func(be *egv1a1.Backend) bool {
				return r.validateBackendForReconcile(be)
			}),
		}
		if r.namespaceLabel != nil {
			backendPredicates = append(backendPredicates, predicate.NewTypedPredicateFuncs(func(be *egv1a1.Backend) bool {
				return r.hasMatchingNamespaceLabels(be)
			}))
		}
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.Backend{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, be *egv1a1.Backend) []reconcile.Request {
					return r.enqueueClass(ctx, be)
				}),
				backendPredicates...)); err != nil {
			return err
		}

		if err := addBackendIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	// Watch Node CRUDs to update Gateway Address exposed by Service of type NodePort.
	// Node creation/deletion and ExternalIP updates would require update in the Gateway
	nPredicates := []predicate.TypedPredicate[*corev1.Node]{
		predicate.TypedGenerationChangedPredicate[*corev1.Node]{},
		predicate.NewTypedPredicateFuncs(func(node *corev1.Node) bool {
			return r.handleNode(node)
		}),
	}
	// resource address.
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &corev1.Node{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, si *corev1.Node) []reconcile.Request {
				return r.enqueueClass(ctx, si)
			}),
			nPredicates...)); err != nil {
		return err
	}

	// Watch Secret CRUDs and process affected EG CRs (Gateway, SecurityPolicy, more in the future).
	secretPredicates := []predicate.TypedPredicate[*corev1.Secret]{
		predicate.NewTypedPredicateFuncs(func(s *corev1.Secret) bool {
			return r.validateSecretForReconcile(s)
		}),
	}
	if r.namespaceLabel != nil {
		secretPredicates = append(secretPredicates, predicate.NewTypedPredicateFuncs(func(s *corev1.Secret) bool {
			return r.hasMatchingNamespaceLabels(s)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &corev1.Secret{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, s *corev1.Secret) []reconcile.Request {
				return r.enqueueClass(ctx, s)
			}),
			secretPredicates...)); err != nil {
		return err
	}

	// Watch ConfigMap CRUDs and process affected EG Resources.
	configMapPredicates := []predicate.TypedPredicate[*corev1.ConfigMap]{
		predicate.NewTypedPredicateFuncs(func(cm *corev1.ConfigMap) bool {
			return r.validateConfigMapForReconcile(cm)
		}),
	}
	if r.namespaceLabel != nil {
		configMapPredicates = append(configMapPredicates, predicate.NewTypedPredicateFuncs(func(cm *corev1.ConfigMap) bool {
			return r.hasMatchingNamespaceLabels(cm)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &corev1.ConfigMap{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, cm *corev1.ConfigMap) []reconcile.Request {
				return r.enqueueClass(ctx, cm)
			}),
			configMapPredicates...)); err != nil {
		return err
	}

	// Watch ReferenceGrant CRUDs and process affected Gateways.
	rgPredicates := []predicate.TypedPredicate[*gwapiv1b1.ReferenceGrant]{
		predicate.TypedGenerationChangedPredicate[*gwapiv1b1.ReferenceGrant]{},
	}
	if r.namespaceLabel != nil {
		rgPredicates = append(rgPredicates, predicate.NewTypedPredicateFuncs(func(rg *gwapiv1b1.ReferenceGrant) bool {
			return r.hasMatchingNamespaceLabels(rg)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &gwapiv1b1.ReferenceGrant{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, rg *gwapiv1b1.ReferenceGrant) []reconcile.Request {
				return r.enqueueClass(ctx, rg)
			}),
			rgPredicates...)); err != nil {
		return err
	}
	if err := addReferenceGrantIndexers(ctx, mgr); err != nil {
		return err
	}

	// Watch Deployment CRUDs and process affected Gateways.
	deploymentPredicates := []predicate.TypedPredicate[*appsv1.Deployment]{
		predicate.NewTypedPredicateFuncs(func(deploy *appsv1.Deployment) bool {
			return r.validateObjectForReconcile(deploy)
		}),
	}
	if r.namespaceLabel != nil {
		deploymentPredicates = append(deploymentPredicates, predicate.NewTypedPredicateFuncs(func(deploy *appsv1.Deployment) bool {
			return r.hasMatchingNamespaceLabels(deploy)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &appsv1.Deployment{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, deploy *appsv1.Deployment) []reconcile.Request {
				return r.enqueueClass(ctx, deploy)
			}),
			deploymentPredicates...)); err != nil {
		return err
	}

	// Watch DaemonSet CRUDs and process affected Gateways.
	daemonsetPredicates := []predicate.TypedPredicate[*appsv1.DaemonSet]{
		predicate.NewTypedPredicateFuncs(func(daemonset *appsv1.DaemonSet) bool {
			return r.validateObjectForReconcile(daemonset)
		}),
	}
	if r.namespaceLabel != nil {
		daemonsetPredicates = append(daemonsetPredicates, predicate.NewTypedPredicateFuncs(func(daemonset *appsv1.DaemonSet) bool {
			return r.hasMatchingNamespaceLabels(daemonset)
		}))
	}
	if err := c.Watch(
		source.Kind(mgr.GetCache(), &appsv1.DaemonSet{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, daemonset *appsv1.DaemonSet) []reconcile.Request {
				return r.enqueueClass(ctx, daemonset)
			}),
			daemonsetPredicates...)); err != nil {
		return err
	}

	r.eppCRDExists, err = checkCRD(resource.KindEnvoyPatchPolicy, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.eppCRDExists {
		r.log.Info("EnvoyPatchPolicy CRD not found, skipping EnvoyPatchPolicy watch")
	} else if r.envoyGateway.ExtensionAPIs != nil && r.envoyGateway.ExtensionAPIs.EnableEnvoyPatchPolicy {
		// Watch EnvoyPatchPolicy if enabled in config
		eppPredicates := []predicate.TypedPredicate[*egv1a1.EnvoyPatchPolicy]{
			predicate.TypedGenerationChangedPredicate[*egv1a1.EnvoyPatchPolicy]{},
		}
		if r.namespaceLabel != nil {
			eppPredicates = append(eppPredicates, predicate.NewTypedPredicateFuncs(func(epp *egv1a1.EnvoyPatchPolicy) bool {
				return r.hasMatchingNamespaceLabels(epp)
			}))
		}
		// Watch EnvoyPatchPolicy CRUDs
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.EnvoyPatchPolicy{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, epp *egv1a1.EnvoyPatchPolicy) []reconcile.Request {
					return r.enqueueClass(ctx, epp)
				}),
				eppPredicates...)); err != nil {
			return err
		}
	}

	r.ctpCRDExists, err = checkCRD(resource.KindClientTrafficPolicy, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.ctpCRDExists {
		r.log.Info("ClientTrafficPolicy CRD not found, skipping ClientTrafficPolicy watch")
	} else {
		// Watch ClientTrafficPolicy
		ctpPredicates := []predicate.TypedPredicate[*egv1a1.ClientTrafficPolicy]{
			predicate.TypedGenerationChangedPredicate[*egv1a1.ClientTrafficPolicy]{},
		}
		if r.namespaceLabel != nil {
			ctpPredicates = append(ctpPredicates, predicate.NewTypedPredicateFuncs(func(ctp *egv1a1.ClientTrafficPolicy) bool {
				return r.hasMatchingNamespaceLabels(ctp)
			}))
		}

		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.ClientTrafficPolicy{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, ctp *egv1a1.ClientTrafficPolicy) []reconcile.Request {
					return r.enqueueClass(ctx, ctp)
				}),
				ctpPredicates...)); err != nil {
			return err
		}

		if err := addCtpIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	r.btpCRDExists, err = checkCRD(resource.KindBackendTrafficPolicy, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.btpCRDExists {
		r.log.Info("BackendTrafficPolicy CRD not found, skipping BackendTrafficPolicy watch")
	} else {
		// Watch BackendTrafficPolicy
		btpPredicates := []predicate.TypedPredicate[*egv1a1.BackendTrafficPolicy]{
			predicate.TypedGenerationChangedPredicate[*egv1a1.BackendTrafficPolicy]{},
		}
		if r.namespaceLabel != nil {
			btpPredicates = append(btpPredicates, predicate.NewTypedPredicateFuncs(func(btp *egv1a1.BackendTrafficPolicy) bool {
				return r.hasMatchingNamespaceLabels(btp)
			}))
		}

		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.BackendTrafficPolicy{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, btp *egv1a1.BackendTrafficPolicy) []reconcile.Request {
					return r.enqueueClass(ctx, btp)
				}),
				btpPredicates...)); err != nil {
			return err
		}

		if err := addBtpIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	r.spCRDExists, err = checkCRD(resource.KindSecurityPolicy, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.spCRDExists {
		r.log.Info("SecurityPolicy CRD not found, skipping SecurityPolicy watch")
	} else {
		// Watch SecurityPolicy
		spPredicates := []predicate.TypedPredicate[*egv1a1.SecurityPolicy]{
			predicate.TypedGenerationChangedPredicate[*egv1a1.SecurityPolicy]{},
		}
		if r.namespaceLabel != nil {
			spPredicates = append(spPredicates, predicate.NewTypedPredicateFuncs(func(sp *egv1a1.SecurityPolicy) bool {
				return r.hasMatchingNamespaceLabels(sp)
			}))
		}

		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.SecurityPolicy{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, sp *egv1a1.SecurityPolicy) []reconcile.Request {
					return r.enqueueClass(ctx, sp)
				}),
				spPredicates...)); err != nil {
			return err
		}
		if err := addSecurityPolicyIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	// BackendTLSPolicy is in the standard channel from Gateway API v1.4 onwards,
	// but a cluster can still be serving an older standard bundle without it.
	r.btlsCRDExists, err = checkCRD(resource.KindBackendTLSPolicy, gwapiv1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.btlsCRDExists {
		r.log.Info("BackendTLSPolicy CRD not found, skipping BackendTLSPolicy watch")
	} else {
		// Watch BackendTLSPolicy
		btlsPredicates := []predicate.TypedPredicate[*gwapiv1.BackendTLSPolicy]{
			predicate.TypedGenerationChangedPredicate[*gwapiv1.BackendTLSPolicy]{},
		}
		if r.namespaceLabel != nil {
			btlsPredicates = append(btlsPredicates, predicate.NewTypedPredicateFuncs(func(btp *gwapiv1.BackendTLSPolicy) bool {
				return r.hasMatchingNamespaceLabels(btp)
			}))
		}

		if err := c.Watch(
			source.Kind(mgr.GetCache(), &gwapiv1.BackendTLSPolicy{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, btp *gwapiv1.BackendTLSPolicy) []reconcile.Request {
					return r.enqueueClass(ctx, btp)
				}),
				btlsPredicates...)); err != nil {
			return err
		}

		if err := addBtlsIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	r.eepCRDExists, err = checkCRD(resource.KindEnvoyExtensionPolicy, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.eepCRDExists {
		r.log.Info("EnvoyExtensionPolicy CRD not found, skipping EnvoyExtensionPolicy watch")
	} else {
		// Watch EnvoyExtensionPolicy
		eepPredicates := []predicate.TypedPredicate[*egv1a1.EnvoyExtensionPolicy]{
			predicate.TypedGenerationChangedPredicate[*egv1a1.EnvoyExtensionPolicy]{},
		}
		if r.namespaceLabel != nil {
			eepPredicates = append(eepPredicates, predicate.NewTypedPredicateFuncs(func(eep *egv1a1.EnvoyExtensionPolicy) bool {
				return r.hasMatchingNamespaceLabels(eep)
			}))
		}

		// Watch EnvoyExtensionPolicy CRUDs
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.EnvoyExtensionPolicy{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, eep *egv1a1.EnvoyExtensionPolicy) []reconcile.Request {
					return r.enqueueClass(ctx, eep)
				}),
				eepPredicates...)); err != nil {
			return err
		}
		if err := addEnvoyExtensionPolicyIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	r.log.Info("Watching gatewayAPI related objects")

	// Watch any additional GVKs from the registered extension.
	uPredicates := commonPredicates[*unstructured.Unstructured]()
	if r.namespaceLabel != nil {
		uPredicates = append(uPredicates, predicate.NewTypedPredicateFuncs(func(obj *unstructured.Unstructured) bool {
			return r.hasMatchingNamespaceLabels(obj)
		}))
	}
	for _, gvk := range r.extGVKs {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		if err := c.Watch(source.Kind(mgr.GetCache(), u,
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, si *unstructured.Unstructured) []reconcile.Request {
				return r.enqueueClass(ctx, si)
			}),
			uPredicates...)); err != nil {
			return err
		}
		r.log.Info("Watching additional resource", "resource", gvk.String())
	}
	for _, gvk := range r.extServerPolicies {
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		if err := c.Watch(source.Kind(mgr.GetCache(), u,
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, si *unstructured.Unstructured) []reconcile.Request {
				return r.enqueueClass(ctx, si)
			}),
			uPredicates...)); err != nil {
			return err
		}
		r.log.Info("Watching additional policy resource", "resource", gvk.String())
	}
	for _, gvk := range r.extBackendGVKs {
		// Check if the backend resource CRD exists before registering the watch.
		// If the CRD is missing (or RBAC is insufficient), skip the watch for this
		// GVK instead of failing WaitForCacheSync and crashing the controller.
		// This follows the same pattern used for ServiceImport, Backend, and other
		// optional CRDs.
		crdExists, err := checkCRD(gvk.Kind, gvk.GroupVersion().String())
		if err != nil {
			return err
		}
		if !crdExists {
			r.log.Info("backend resource CRD not found, skipping watch", "resource", gvk.String())
			continue
		}
		r.extBackendCRDExists[gvk] = true
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		extBackendPredicates := commonPredicates[*unstructured.Unstructured]()
		if r.namespaceLabel != nil {
			extBackendPredicates = append(extBackendPredicates, predicate.NewTypedPredicateFuncs(func(obj *unstructured.Unstructured) bool {
				return r.hasMatchingNamespaceLabels(obj)
			}))
		}
		if err := c.Watch(source.Kind(mgr.GetCache(), u,
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, si *unstructured.Unstructured) []reconcile.Request {
				return r.enqueueClass(ctx, si)
			}),
			extBackendPredicates...)); err != nil {
			return err
		}
		r.log.Info("Watching additional backend resource", "resource", gvk.String())
	}
	for _, gvk := range r.extSecretGVKs {
		crdExists, err := checkCRD(gvk.Kind, gvk.GroupVersion().String())
		if err != nil {
			return err
		}
		if !crdExists {
			r.log.Info("secret resource CRD not found, skipping watch", "resource", gvk.String())
			continue
		}
		r.extSecretCRDExists[gvk] = true
		u := &unstructured.Unstructured{}
		u.SetGroupVersionKind(gvk)
		if err := c.Watch(source.Kind(mgr.GetCache(), u,
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, si *unstructured.Unstructured) []reconcile.Request {
				return r.enqueueClass(ctx, si)
			}),
			r.secretResourcePredicates()...)); err != nil {
			return err
		}
		r.log.Info("Watching additional secret resource", "resource", gvk.String())
	}

	r.hrfCRDExists, err = checkCRD(resource.KindHTTPRouteFilter, egv1a1.GroupVersion.String())
	if err != nil {
		return err
	}
	if !r.hrfCRDExists {
		r.log.Info("HTTPRouteFilter CRD not found, skipping HTTPRouteFilter watch")
	} else {
		// Watch HTTPRouteFilter CRUDs and process affected HTTPRoute objects.
		httpRouteFilter := []predicate.TypedPredicate[*egv1a1.HTTPRouteFilter]{
			predicate.TypedGenerationChangedPredicate[*egv1a1.HTTPRouteFilter]{},
			predicate.NewTypedPredicateFuncs(func(be *egv1a1.HTTPRouteFilter) bool {
				return r.validateHTTPRouteFilterForReconcile(be)
			}),
		}
		if r.namespaceLabel != nil {
			httpRouteFilter = append(httpRouteFilter, predicate.NewTypedPredicateFuncs(func(be *egv1a1.HTTPRouteFilter) bool {
				return r.hasMatchingNamespaceLabels(be)
			}))
		}
		if err := c.Watch(
			source.Kind(mgr.GetCache(), &egv1a1.HTTPRouteFilter{},
				handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, be *egv1a1.HTTPRouteFilter) []reconcile.Request {
					return r.enqueueClass(ctx, be)
				}),
				httpRouteFilter...)); err != nil {
			return err
		}

		if err := addRouteFilterIndexers(ctx, mgr); err != nil {
			return err
		}
	}

	if err := r.watchClusterTrustBundle(ctx, c, mgr, discoveryClient); err != nil {
		return err
	}

	return nil
}

func (r *gatewayAPIReconciler) enqueueClass(_ context.Context, _ client.Object) []reconcile.Request {
	return []reconcile.Request{{NamespacedName: types.NamespacedName{
		Name: string(r.classController),
	}}}
}

// processGatewayParamsRef processes the infrastructure.parametersRef of the provided Gateway.
func (r *gatewayAPIReconciler) processGatewayParamsRef(ctx context.Context, gtw *gwapiv1.Gateway, resourceMap *resourceMappings, resourceTree *resource.Resources) error {
	if gtw == nil || gtw.Spec.Infrastructure == nil || gtw.Spec.Infrastructure.ParametersRef == nil {
		return nil
	}

	if resourceTree.EnvoyProxyForGatewayClass != nil && resourceTree.EnvoyProxyForGatewayClass.Spec.MergeGateways != nil && *resourceTree.EnvoyProxyForGatewayClass.Spec.MergeGateways {
		return fmt.Errorf("infrastructure.parametersref must be nil when MergeGateways feature is enabled by gatewayclass")
	}

	ref := gtw.Spec.Infrastructure.ParametersRef
	if string(ref.Group) != egv1a1.GroupVersion.Group ||
		ref.Kind != egv1a1.KindEnvoyProxy ||
		len(ref.Name) == 0 {
		return fmt.Errorf("unsupported parametersRef for gateway %s/%s", gtw.Namespace, gtw.Name)
	}

	ep := new(egv1a1.EnvoyProxy)
	if err := r.client.Get(ctx, types.NamespacedName{Namespace: gtw.Namespace, Name: ref.Name}, ep); err != nil {
		return fmt.Errorf("failed to find envoyproxy %s/%s for Gateway %s: %w", gtw.Namespace, ref.Name, gtw.Name, err)
	}

	// Discard Status to reduce memory consumption in watchable
	// It will be recomputed by the gateway-api layer
	ep.Status = egv1a1.EnvoyProxyStatus{}
	if err := r.processEnvoyProxy(ctx, ep, resourceTree.EnvoyProxyForGatewayClass, resourceMap, resourceTree); err != nil {
		return err
	}

	// Missing secret shouldn't stop the Gateway infrastructure from coming up
	if ep.Spec.BackendTLS != nil && ep.Spec.BackendTLS.ClientCertificateRef != nil {
		certRef := ep.Spec.BackendTLS.ClientCertificateRef
		if refsSecret(certRef) {
			if err := r.processSecretRef(ctx,
				resourceMap, resourceTree, resource.KindGateway,
				gtw.Namespace, gtw.Name, *certRef); err != nil {
				r.log.Error(err, "failed to process ClientCertificateRef for EnvoyProxy", "namespace", gtw.Namespace, "name", gtw.Name)
			}
		}
	}

	resourceTree.EnvoyProxiesForGateways = append(resourceTree.EnvoyProxiesForGateways, ep)
	return nil
}

// processGatewayClassParamsRef processes the parametersRef of the provided GatewayClass.
func (r *gatewayAPIReconciler) processGatewayClassParamsRef(ctx context.Context, gc *gwapiv1.GatewayClass, resourceMap *resourceMappings, resourceTree *resource.Resources) error {
	if !refsEnvoyProxy(gc) {
		return fmt.Errorf("unsupported parametersRef(invalid group or kind) for gatewayclass %s", gc.Name)
	}

	ep := new(egv1a1.EnvoyProxy)
	ns := ptr.Deref(gc.Spec.ParametersRef.Namespace, "default")
	nn := types.NamespacedName{Namespace: string(ns), Name: gc.Spec.ParametersRef.Name}
	if err := r.client.Get(ctx, nn, ep); err != nil {
		return fmt.Errorf("failed to find envoyproxy %s/%s for GatewayClass %s: %w", nn.Namespace, nn.Name, gc.Name, err)
	}

	// Check for incompatible configuration: both MergeGateways and GatewayNamespaceMode enabled
	if r.gatewayNamespaceMode && ep.Spec.MergeGateways != nil && *ep.Spec.MergeGateways {
		return errors.New("using Merged Gateways with Gateway Namespace Mode is not supported")
	}

	// Discard Status to reduce memory consumption in watchable
	// It will be recomputed by the gateway-api layer
	ep.Status = egv1a1.EnvoyProxyStatus{}
	if err := r.processEnvoyProxy(ctx, ep, nil, resourceMap, resourceTree); err != nil {
		return err
	}
	resourceTree.EnvoyProxyForGatewayClass = ep
	return nil
}

// processEnvoyProxy processes the parametersRef of the provided GatewayClass/Gateway.
// It also resolves any cross-namespace Telemetry backendRefs so that the ReferenceGrant
// permitting them (if any) is discovered and added to the resourceTree - the Gateway API
// translation layer relies on that ReferenceGrant being present to authorize the reference.
//
// gatewayClassProxy is the GatewayClass-level EnvoyProxy when ep is referenced by a Gateway,
// and nil when ep is the GatewayClass-level EnvoyProxy itself.
func (r *gatewayAPIReconciler) processEnvoyProxy(ctx context.Context, ep, gatewayClassProxy *egv1a1.EnvoyProxy, resourceMap *resourceMappings, resourceTree *resource.Resources) error {
	key := utils.NamespacedName(ep).String()
	if resourceMap.allAssociatedEnvoyProxies.Has(key) {
		r.log.Info("current EnvoyProxy has been processed already", "namespace", ep.Namespace, "name", ep.Name)
		return nil
	}

	r.log.Info("processing EnvoyProxy", "namespace", ep.Namespace, "name", ep.Name)

	if err := r.processEnvoyProxyTelemetryBackendRefs(ctx, ep, resourceMap, resourceTree); err != nil {
		return err
	}

	// The translation layer authorizes Telemetry backendRefs against the effective EnvoyProxy,
	// i.e. the result of merging this EnvoyProxy over the GatewayClass-level EnvoyProxy and the
	// EnvoyGateway defaults. The merged proxy carries this EnvoyProxy's namespace but may contain
	// backendRefs inherited from the other levels, so discover the ReferenceGrants for the merged
	// proxy as well, using exactly the same identity the translation layer will check against.
	merged, err := gatewayapi.MergeEnvoyProxyConfigs(resourceTree.EnvoyProxyDefaultSpec, gatewayClassProxy, ep)
	if err != nil {
		// The translation layer surfaces the merge failure; nothing more to discover here.
		r.log.Error(err, "failed to merge EnvoyProxy configs", "namespace", ep.Namespace, "name", ep.Name)
	} else if merged != nil && merged != ep {
		if err := r.processEnvoyProxyTelemetryBackendRefs(ctx, merged, resourceMap, resourceTree); err != nil {
			return err
		}
	}

	resourceMap.allAssociatedEnvoyProxies.Insert(key)
	return nil
}

// processEnvoyProxyDefaultSpec resolves the Telemetry backendRefs of the EnvoyProxy default spec
// from the EnvoyGateway configuration when there's no GatewayClass-level EnvoyProxy. Gateways
// of the class that don't reference an EnvoyProxy use the default spec as is, so the backends it
// references must be in the resourceTree even if no EnvoyProxy is processed. If there's a
// GatewayClass-level EnvoyProxy, processEnvoyProxy already resolves the merged config.
//
// Like processEnvoyProxyTelemetryBackendRefs, it only returns transient errors.
func (r *gatewayAPIReconciler) processEnvoyProxyDefaultSpec(ctx context.Context, resourceMap *resourceMappings, resourceTree *resource.Resources) error {
	if resourceTree.EnvoyProxyForGatewayClass != nil || resourceTree.EnvoyProxyDefaultSpec == nil {
		return nil
	}

	// The translation layer uses the default spec as an EnvoyProxy with no name or namespace.
	defaultProxy := &egv1a1.EnvoyProxy{Spec: *resourceTree.EnvoyProxyDefaultSpec}
	return r.processEnvoyProxyTelemetryBackendRefs(ctx, defaultProxy, resourceMap, resourceTree)
}

// processEnvoyProxyTelemetryBackendRefs registers the Telemetry backendRefs of the provided
// EnvoyProxy and discovers the ReferenceGrants permitting the cross-namespace ones, using the
// EnvoyProxy's namespace as the referencing namespace.
func (r *gatewayAPIReconciler) processEnvoyProxyTelemetryBackendRefs(ctx context.Context, ep *egv1a1.EnvoyProxy, resourceMap *resourceMappings, resourceTree *resource.Resources) error {
	if ep.Spec.Telemetry != nil {
		var backendRefs []gwapiv1.BackendObjectReference
		telemetry := ep.Spec.Telemetry

		if telemetry.AccessLog != nil {
			for _, setting := range telemetry.AccessLog.Settings {
				for _, sink := range setting.Sinks {
					if sink.OpenTelemetry != nil {
						backendRefs = append(backendRefs, getBackendRefs(sink.OpenTelemetry.BackendCluster)...)
					}
					if sink.ALS != nil {
						backendRefs = append(backendRefs, getBackendRefs(sink.ALS.BackendCluster)...)
					}
				}
			}
		}

		if telemetry.Metrics != nil {
			for _, sink := range telemetry.Metrics.Sinks {
				if sink.OpenTelemetry != nil {
					backendRefs = append(backendRefs, getBackendRefs(sink.OpenTelemetry.BackendCluster)...)
				}
			}
		}

		if telemetry.Tracing != nil {
			backendRefs = append(backendRefs, getBackendRefs(telemetry.Tracing.Provider.BackendCluster)...)
		}

		// When the PermissiveTelemetryReferenceGrant runtime flag is enabled, the translation
		// layer authorizes cross-namespace Telemetry backendRefs regardless of a matching
		// ReferenceGrant, so there's no need to discover one here - just register the
		// backendRef directly, same as before ReferenceGrants were enforced for Telemetry.
		if r.permissiveTelemetryReferenceGrantEnabled() {
			for _, backendRef := range backendRefs {
				backendNamespace := gatewayapi.NamespaceDerefOr(backendRef.Namespace, ep.Namespace)
				resourceMap.insertBackendRef(gwapiv1.BackendObjectReference{
					Group:     backendRef.Group,
					Kind:      backendRef.Kind,
					Namespace: gatewayapi.NamespacePtr(backendNamespace),
					Name:      backendRef.Name,
					Port:      backendRef.Port,
				})
			}
		} else {
			for _, backendRef := range backendRefs {
				if err := r.processBackendRef(
					ctx, resourceMap, resourceTree,
					egv1a1.KindEnvoyProxy, ep.Namespace, ep.Name,
					backendRef); err != nil {
					// If the error is transient, we return it to allow Reconcile to retry.
					if isTransientError(err) {
						return err
					}
					// A missing ReferenceGrant is expected here: the Gateway API translation layer is
					// the authority on whether the Telemetry backendRef is ultimately allowed, and it
					// surfaces rejection through the Gateway's status. Log it for visibility without
					// treating it as a processing failure.
					if errors.Is(err, errNoMatchingReferenceGrant) {
						r.log.Info("Telemetry backendRef for EnvoyProxy has no matching ReferenceGrant; "+
							"the translation layer will reject it",
							"envoyproxy", ep, "backendRef", backendRef)
						continue
					}
					r.log.Error(err, "failed to process Telemetry BackendRef for EnvoyProxy",
						"envoyproxy", ep, "backendRef", backendRef)
				}
			}
		}
	}

	return nil
}

// crdExists checks for the existence of the CRD in k8s APIServer before watching it.
func (r *gatewayAPIReconciler) crdExists(ctx context.Context, discoveryClient discovery.DiscoveryInterface, kind, groupVersion string) (bool, error) {
	return r.crdExistsWithClient(ctx, discoveryClient, kind, groupVersion, wait.Backoff{
		Duration: time.Second,
		Factor:   1.5,
		Jitter:   0.1,
		Steps:    10,
	})
}

func (r *gatewayAPIReconciler) crdExistsWithClient(ctx context.Context, discoveryClient discovery.DiscoveryInterface, kind, groupVersion string, backoff wait.Backoff) (bool, error) {
	var exists bool

	err := retry.OnError(backoff, isTransientError, func() error {
		if err := ctx.Err(); err != nil {
			// Wrap the error to make it non-retryable if the outer context is done.
			return fmt.Errorf("context done: %w", err)
		}

		apiResourceList, err := discoveryClient.ServerResourcesForGroupVersion(groupVersion)
		switch {
		// check if the CRD exists
		case err == nil:
			for i := range apiResourceList.APIResources {
				res := apiResourceList.APIResources[i]
				if res.Kind == kind {
					exists = true
					return nil
				}
			}
			exists = false
			return nil
		// the CRD doesn't exist when the GroupVersion doesn't exist
		case kerrors.IsNotFound(err) || apimeta.IsNoMatchError(err):
			exists = false
			return nil
		default:
			return err
		}
	})
	// Propagate the error to trigger an EG pod restart.
	// Continuing after this error may cause EG to reconcile incomplete resources.
	if err != nil {
		return false, fmt.Errorf("discover resources for %s: %w", groupVersion, err)
	}

	return exists, nil
}

// isCustomBackendResource checks if the given group and kind match any of the configured custom backend resources
func (r *gatewayAPIReconciler) isCustomBackendResource(group *gwapiv1.Group, kind string) bool {
	groupStr := gatewayapi.GroupDerefOr(group, "")
	for _, gvk := range r.extBackendGVKs {
		if gvk.Group == groupStr && gvk.Kind == kind {
			return true
		}
	}
	return false
}

func (r *gatewayAPIReconciler) processBackendTLSPolicyRefs(
	ctx context.Context,
	resourceTree *resource.Resources,
	resourceMap *resourceMappings,
) error {
	for _, policy := range resourceTree.BackendTLSPolicies {
		tls := policy.Spec.Validation

		if tls.CACertificateRefs != nil {
			for _, caCertRef := range tls.CACertificateRefs {
				var err error
				caRefNew := gwapiv1.SecretObjectReference{
					Group:     gatewayapi.GroupPtr(string(caCertRef.Group)),
					Kind:      gatewayapi.KindPtr(string(caCertRef.Kind)),
					Name:      caCertRef.Name,
					Namespace: gatewayapi.NamespacePtr(policy.Namespace),
				}
				switch string(caCertRef.Kind) {
				case resource.KindConfigMap:
					err = r.processConfigMapRef(
						ctx,
						resourceMap,
						resourceTree,
						resource.KindBackendTLSPolicy,
						policy.Namespace,
						policy.Name,
						caRefNew)
				case resource.KindSecret:
					err = r.processSecretRef(
						ctx,
						resourceMap,
						resourceTree,
						resource.KindBackendTLSPolicy,
						policy.Namespace,
						policy.Name,
						caRefNew)
				case resource.KindClusterTrustBundle:
					err = r.processClusterTrustBundleRef(ctx, resourceMap, resourceTree, caRefNew)
				}
				if err != nil {
					// if the error is transient, we return it to retry later
					if isTransientError(err) {
						return err
					}
					// we don't return an error here, because we want to continue
					// reconciling the rest of the ClientTrafficPolicies despite that this
					// reference is invalid.
					// This ClientTrafficPolicy will be marked as invalid in its status
					// when translating to IR because the referenced configmap can't be
					// found.
					r.log.Error(err,
						"failed to process CACertificateRef for BackendTLSPolicy",
						"policy", policy, "caCertificateRef", caCertRef.Name)
				}
			}
		}
	}
	return nil
}

// processEnvoyExtensionPolicies adds EnvoyExtensionPolicies and their referenced resources to the resourceTree
func (r *gatewayAPIReconciler) processEnvoyExtensionPolicies(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	envoyExtensionPolicies := egv1a1.EnvoyExtensionPolicyList{}
	if err := r.client.List(ctx, &envoyExtensionPolicies, client.UnsafeDisableDeepCopy); err != nil {
		return fmt.Errorf("error listing EnvoyExtensionPolicies: %w", err)
	}

	for i := range envoyExtensionPolicies.Items {
		envoyExtensionPolicy := &envoyExtensionPolicies.Items[i]
		// EnvoyExtensionPolicies are intentionally not filtered by target here: their
		// resolution path checks the target kind while attaching and reports that state
		// through the policy status, so dropping an unmatched policy would lose status
		// updates that belong to this GatewayClass.
		// Discard Status to reduce memory consumption in watchable
		// It will be recomputed by the gateway-api layer
		envoyExtensionPolicy.Status = gwapiv1.PolicyStatus{}
		// TypeMeta is not populated when listing with UnsafeDisableDeepCopy. Items[i] is a
		// value copy of the cached object, so setting it here does not mutate the cache.
		envoyExtensionPolicy.SetGroupVersionKind(egv1a1.GroupVersion.WithKind(egv1a1.KindEnvoyExtensionPolicy))
		if !resourceMap.allAssociatedEnvoyExtensionPolicies.Has(utils.NamespacedName(envoyExtensionPolicy).String()) {
			resourceMap.allAssociatedEnvoyExtensionPolicies.Insert(utils.NamespacedName(envoyExtensionPolicy).String())
			resourceTree.EnvoyExtensionPolicies = append(resourceTree.EnvoyExtensionPolicies, envoyExtensionPolicy)
		}
	}

	// Add the referenced Resources in EnvoyExtensionPolicies to the resourceTree
	return r.processEnvoyExtensionPolicyObjectRefs(ctx, resourceTree, resourceMap)
}

// processExtensionServerPolicies adds directly attached policies intended for the extension server
func (r *gatewayAPIReconciler) processExtensionServerPolicies(
	ctx context.Context, resourceTree *resource.Resources,
) error {
	for _, gvk := range r.extServerPolicies {
		polList := unstructured.UnstructuredList{}
		polList.SetAPIVersion(gvk.GroupVersion().String())
		polList.SetKind(gvk.Kind)

		if err := r.client.List(ctx, &polList); err != nil {
			return fmt.Errorf("error listing extension server policy %s: %w", gvk, err)
		}

		for _, policy := range polList.Items {
			policySpec, found := policy.Object["spec"].(map[string]any)
			if !found {
				return fmt.Errorf("no spec found in %s.%s %s", policy.GetAPIVersion(), policy.GetKind(), policy.GetName())
			}
			_, foundTargetRef := policySpec["targetRef"]
			_, foundTargetRefs := policySpec["targetRefs"]
			_, foundTargetSelectors := policySpec["targetSelectors"]
			if !foundTargetRef && !foundTargetRefs && !foundTargetSelectors {
				return fmt.Errorf("not a policy object - no targetRef or targetRefs or targetSelectors found in %s.%s %s",
					policy.GetAPIVersion(), policy.GetKind(), policy.GetName())
			}

			delete(policy.Object, "status")
			resourceTree.ExtensionServerPolicies = append(resourceTree.ExtensionServerPolicies, policy)
		}
	}

	return nil
}

// processEnvoyExtensionPolicyObjectRefs adds the referenced resources in EnvoyExtensionPolicies
// to the resourceTree
// - BackendRefs for ExtProcs, Lua, Wasm and dynamic modules
// - SecretRefs for Wasms
// - ValueRefs for Luas
func (r *gatewayAPIReconciler) processEnvoyExtensionPolicyObjectRefs(
	ctx context.Context, resourceTree *resource.Resources, resourceMap *resourceMappings,
) error {
	// we don't return errors from this method, because we want to continue reconciling
	// the rest of the EnvoyExtensionPolicies despite that one reference is invalid. This
	// allows Envoy Gateway to continue serving traffic even if some EnvoyExtensionPolicies
	// are invalid.
	//
	// This EnvoyExtensionPolicy will be marked as invalid in its status when translating
	// to IR because the referenced service can't be found.
	for _, policy := range resourceTree.EnvoyExtensionPolicies {
		// Add the referenced BackendRefs and ReferenceGrants in ExtAuth to Maps for later processing
		for _, ep := range policy.Spec.ExtProc {
			for _, br := range ep.BackendRefs {
				if err := r.processBackendRef(
					ctx,
					resourceMap,
					resourceTree,
					resource.KindEnvoyExtensionPolicy,
					policy.Namespace,
					policy.Name,
					br.BackendObjectReference); err != nil {
					r.log.Error(err,
						"failed to process ExtProc BackendRef for EnvoyExtensionPolicy",
						"policy", policy, "backendRef", br.BackendObjectReference)
				}
			}
		}

		for _, backend := range policy.Spec.Backends {
			if err := r.processBackendRef(ctx, resourceMap, resourceTree,
				resource.KindEnvoyExtensionPolicy, policy.Namespace, policy.Name, backend.BackendRef); err != nil {
				r.log.Error(err, "failed to process extension BackendRef for EnvoyExtensionPolicy",
					"policy", policy, "backendRef", backend.BackendRef)
			}
		}

		// Add the referenced SecretRefs, ConfigMapRefs, and ClusterTrustBundleRefs in EnvoyExtensionPolicies to the resourceTree
		for _, wasm := range policy.Spec.Wasm {
			if wasm.Code == nil {
				continue
			}
			if wasm.Code.Image != nil && wasm.Code.Image.PullSecretRef != nil {
				if err := r.processSecretRef(
					ctx,
					resourceMap,
					resourceTree,
					resource.KindEnvoyExtensionPolicy,
					policy.Namespace,
					policy.Name,
					*wasm.Code.Image.PullSecretRef); err != nil {
					// If the error is transient, we return it to retry later
					if isTransientError(err) {
						return err
					}
					r.log.Error(err,
						"failed to process Wasm Image PullSecretRef for EnvoyExtensionPolicy",
						"policy", policy, "secretRef", wasm.Code.Image.PullSecretRef)
				}
			}

			var caCertRef *gwapiv1.SecretObjectReference
			if wasm.Code.HTTP != nil && wasm.Code.HTTP.TLS != nil {
				caCertRef = &wasm.Code.HTTP.TLS.CACertificateRef
			} else if wasm.Code.Image != nil && wasm.Code.Image.TLS != nil {
				caCertRef = &wasm.Code.Image.TLS.CACertificateRef
			}

			if caCertRef != nil {
				kind := resource.KindSecret
				if caCertRef.Kind != nil {
					kind = string(*caCertRef.Kind)
				}

				switch kind {
				case resource.KindSecret:
					if err := r.processSecretRef(
						ctx,
						resourceMap,
						resourceTree,
						resource.KindEnvoyExtensionPolicy,
						policy.Namespace,
						policy.Name,
						*caCertRef); err != nil {
						// If the error is transient, we return it to retry later
						if isTransientError(err) {
							return err
						}
						r.log.Error(err,
							"failed to process Wasm TLS Secret CA Cert Ref for EnvoyExtensionPolicy",
							"policy", policy, "secretRef", caCertRef)
					}
				case resource.KindConfigMap:
					if err := r.processConfigMapRef(
						ctx,
						resourceMap,
						resourceTree,
						resource.KindEnvoyExtensionPolicy,
						policy.Namespace,
						policy.Name,
						*caCertRef); err != nil {
						// If the error is transient, we return it to retry later
						if isTransientError(err) {
							return err
						}
						r.log.Error(err,
							"failed to process Wasm TLS ConfigMap CA Cert Ref for EnvoyExtensionPolicy",
							"policy", policy, "configMapRef", caCertRef)
					}
				case resource.KindClusterTrustBundle:
					if err := r.processClusterTrustBundleRef(
						ctx,
						resourceMap,
						resourceTree,
						*caCertRef); err != nil {
						// If the error is transient, we return it to retry later
						if isTransientError(err) {
							return err
						}
						r.log.Error(err,
							"failed to process Wasm TLS ClusterTrustBundle CA Cert Ref for EnvoyExtensionPolicy",
							"policy", policy, "ctbRef", caCertRef)
					}
				}
			}
		}

		// Add referenced ConfigMaps in Lua EnvoyExtensionPolicies to the resource tree
		for _, lua := range policy.Spec.Lua {
			if lua.Type == egv1a1.LuaValueTypeValueRef {
				if lua.ValueRef != nil && string(lua.ValueRef.Kind) == resource.KindConfigMap {
					configMap := new(corev1.ConfigMap)
					err := r.client.Get(ctx,
						types.NamespacedName{Namespace: policy.Namespace, Name: string(lua.ValueRef.Name)},
						configMap,
					)
					if err != nil {
						// If the error is transient, we return it to retry later
						if isTransientError(err) {
							return err
						}
						r.log.Error(err,
							"failed to process Lua ValueRef for EnvoyExtensionPolicy",
							"policy", policy, "ValueRef", lua.ValueRef.Name)
					}

					resourceMap.allAssociatedNamespaces.Insert(policy.Namespace)
					if !resourceMap.allAssociatedConfigMaps.Has(utils.NamespacedName(configMap).String()) {
						resourceMap.allAssociatedConfigMaps.Insert(utils.NamespacedName(configMap).String())
						resourceTree.ConfigMaps = append(resourceTree.ConfigMaps, configMap)
						r.log.Info("processing ConfigMap", "namespace", policy.Namespace, "name", string(lua.ValueRef.Name))
					}
				}
			}
		}
	}
	return nil
}

// secretResourcePredicates omits the generation-change filter used for other extension
// resources, so a status-only update from the provider retriggers secret resolution.
func (r *gatewayAPIReconciler) secretResourcePredicates() []predicate.TypedPredicate[*unstructured.Unstructured] {
	var predicates []predicate.TypedPredicate[*unstructured.Unstructured]
	if r.namespaceLabel != nil {
		predicates = append(predicates, predicate.NewTypedPredicateFuncs(func(obj *unstructured.Unstructured) bool {
			return r.hasMatchingNamespaceLabels(obj)
		}))
	}
	return predicates
}

// processExtensionSecrets adds extension secret resources to the resourceTree.
func (r *gatewayAPIReconciler) processExtensionSecrets(
	ctx context.Context, resourceTree *resource.Resources,
) error {
	for _, gvk := range r.extSecretGVKs {
		if r.extSecretCRDExists != nil && !r.extSecretCRDExists[gvk] {
			continue
		}

		secretList := unstructured.UnstructuredList{}
		secretList.SetAPIVersion(gvk.GroupVersion().String())
		secretList.SetKind(gvk.Kind)

		if err := r.client.List(ctx, &secretList); err != nil {
			return fmt.Errorf("error listing extension secret %s: %w", gvk, err)
		}

		resourceTree.ExtensionSecrets = append(resourceTree.ExtensionSecrets, secretList.Items...)
	}

	return nil
}

// isExtensionSecretResource checks if the given group and kind match any of the configured extension secret resources.
func (r *gatewayAPIReconciler) isExtensionSecretResource(group *gwapiv1.Group, kind string) bool {
	groupStr := gatewayapi.GroupDerefOr(group, "")
	for _, gvk := range r.extSecretGVKs {
		if gvk.Group == groupStr && gvk.Kind == kind {
			return true
		}
	}
	return false
}

// processExtensionSecretRef adds the ReferenceGrant permitting a cross-namespace reference to an
// extension secret resource to the resourceTree. The resource itself is added by processExtensionSecrets.
func (r *gatewayAPIReconciler) processExtensionSecretRef(
	ctx context.Context,
	resourceMap *resourceMappings,
	resourceTree *resource.Resources,
	ownerKind string,
	ownerNS string,
	ownerName string,
	secretRef gwapiv1.SecretObjectReference,
) error {
	kind := gatewayapi.KindDerefOr(secretRef.Kind, resource.KindSecret)
	if !r.isExtensionSecretResource(secretRef.Group, kind) {
		return nil
	}
	secretNS := gatewayapi.NamespaceDerefOr(secretRef.Namespace, ownerNS)
	if secretNS == ownerNS {
		return nil
	}

	from := ObjectKindNamespacedName{
		kind:      ownerKind,
		namespace: ownerNS,
		name:      ownerName,
	}
	to := ObjectKindNamespacedName{
		kind:      kind,
		namespace: secretNS,
		name:      string(secretRef.Name),
	}
	refGrant, err := r.findReferenceGrant(ctx, from, to)
	switch {
	case err != nil:
		return fmt.Errorf("failed to find ReferenceGrant: %w", err)
	case refGrant == nil:
		return fmt.Errorf(
			"no matching ReferenceGrants found: from %s/%s to %s/%s",
			from.kind, from.namespace, to.kind, to.namespace)
	default:
		if !resourceMap.allAssociatedReferenceGrants.Has(utils.NamespacedName(refGrant).String()) {
			resourceMap.allAssociatedReferenceGrants.Insert(utils.NamespacedName(refGrant).String())
			resourceTree.ReferenceGrants = append(resourceTree.ReferenceGrants, refGrant)
			r.log.Info("added ReferenceGrant to resource map", "namespace", refGrant.Namespace,
				"name", refGrant.Name)
		}
	}
	resourceMap.allAssociatedNamespaces.Insert(secretNS)
	return nil
}
