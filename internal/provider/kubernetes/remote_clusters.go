// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	utilvalidation "k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/logging"
)

const remoteClusterDialTimeout = 10 * time.Second

// remoteClusterManager maintains a Service and EndpointSlice cache for each
// cluster discovered from a selected kubeconfig Secret.
//
// Endpoint reads use local caches. Once synced, a cache remains usable
// throughout a remote API outage. Watch failures delay credential handoff.
// Changes arrive as watch events and are signalled through Events().
//
// Each credential namespace has an independent, label-filtered Secret watch.
// An unavailable namespace cannot block updates from the other informers.
type remoteClusterManager struct {
	log                 logging.Logger
	credentials         []*credentialInformer
	indexEndpointSlices bool

	// events is signalled (coalesced) whenever remote endpoint data that a
	// reconcile has consumed may have changed.
	events chan struct{}
	// reconcile coalesces Secret changes and remote cache readiness updates.
	reconcile chan struct{}

	// Closed once at startup. Later additions and outages never reset readiness.
	initialSync        chan struct{}
	initialSyncTimeout time.Duration

	mu       sync.RWMutex
	clusters map[string]*remoteCluster
	// Only the sync loop manages replacements. Readers keep using clusters
	// until the replacement has synchronized both informers.
	pending map[string]*remoteCluster

	referencedServicesMu sync.RWMutex
	referencedServices   map[types.NamespacedName]uint64
	serviceGeneration    uint64
}

// A transient watch failure leaves the informer store usable. If permission is
// revoked, stop using that namespace's Secrets until a watch succeeds again.
type credentialInformer struct {
	toolscache.SharedIndexInformer
	namespace  string
	authorized atomic.Bool
}

// A completed LIST can synchronize a cache before its first WATCH returns.
// Distinguish a pending watch from a failure so the first error is logged.
const (
	watchPending uint32 = iota
	watchReady
	watchFailed
)

// remoteCluster is one connected remote cluster.
type remoteCluster struct {
	name                     string
	credentialsHash          [sha256.Size]byte
	reader                   client.Reader
	cancel                   context.CancelFunc
	synced                   atomic.Bool
	source                   types.NamespacedName
	serviceWatch, sliceWatch atomic.Uint32
	indexEndpointSlices      bool
}

// desiredCluster is keyed by the Secret data key, which names the cluster.
type desiredCluster struct {
	kubeconfig []byte
	source     types.NamespacedName
}

func newRemoteClusterManager(log logging.Logger, local kubernetes.Interface, cfg *egv1a1.RemoteClusterDiscovery, indexEndpointSlices bool) (*remoteClusterManager, error) {
	selector, err := metav1.LabelSelectorAsSelector(cfg.SecretSelector)
	if err != nil {
		return nil, fmt.Errorf("invalid remoteClusterDiscovery.secretSelector: %w", err)
	}
	if cfg.SecretSelector == nil || selector.Empty() {
		return nil, errors.New("remoteClusterDiscovery requires a non-empty secretSelector")
	}
	timeout, err := apihelpers.RemoteClusterInitialSyncTimeout(cfg)
	if err != nil {
		return nil, err
	}
	m := &remoteClusterManager{
		initialSync:         make(chan struct{}),
		initialSyncTimeout:  timeout,
		log:                 log,
		indexEndpointSlices: indexEndpointSlices,
		events:              make(chan struct{}, 1),
		reconcile:           make(chan struct{}, 1),
		clusters:            make(map[string]*remoteCluster),
		pending:             make(map[string]*remoteCluster),
		referencedServices:  make(map[types.NamespacedName]uint64),
	}
	for _, ns := range cfg.CredentialNamespaces {
		if ns == "" {
			return nil, errors.New("credential namespace must not be empty")
		}
		informer, err := m.newCredentialInformer(local, ns, selector.String())
		if err != nil {
			return nil, fmt.Errorf("watch credential Secrets in %q: %w", ns, err)
		}
		m.credentials = append(m.credentials, informer)
	}
	return m, nil
}

func (m *remoteClusterManager) newCredentialInformer(local kubernetes.Interface, namespace, selector string) (*credentialInformer, error) {
	secrets := local.CoreV1().Secrets(namespace)
	informer := &credentialInformer{namespace: namespace}
	setAuthorized := func(allowed bool) {
		if informer.authorized.Swap(allowed) != allowed {
			m.requestReconcile()
		}
	}
	lw := &toolscache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
			opts.LabelSelector = selector
			list, err := secrets.List(ctx, opts)
			if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
				setAuthorized(false)
			}
			return list, err
		},
		WatchFuncWithContext: func(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
			opts.LabelSelector = selector
			w, err := secrets.Watch(ctx, opts)
			if err == nil {
				setAuthorized(true)
			} else if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
				setAuthorized(false)
			}
			return w, err
		},
	}
	informer.SharedIndexInformer = toolscache.NewSharedIndexInformer(
		toolscache.ToListWatcherWithWatchListSemantics(lw, local), &corev1.Secret{}, 0, nil)
	_, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { m.requestReconcile() },
		UpdateFunc: func(_, _ any) { m.requestReconcile() },
		DeleteFunc: func(any) { m.requestReconcile() },
	})
	return informer, err
}

// Events returns a channel that receives a value when remote endpoint data may
// have changed. Signals are coalesced.
func (m *remoteClusterManager) Events() <-chan struct{} { return m.events }

func (m *remoteClusterManager) notify() {
	select {
	case m.events <- struct{}{}:
	default:
	}
}

func (m *remoteClusterManager) requestReconcile() {
	select {
	case m.reconcile <- struct{}{}:
	default:
	}
}

// Every replica serves xDS and needs its own remote caches.
func (m *remoteClusterManager) NeedLeaderElection() bool { return false }

func (m *remoteClusterManager) waitForInitialSync(ctx context.Context) bool {
	if m == nil {
		return true
	}
	select {
	case <-m.initialSync:
		return true
	case <-ctx.Done():
		return false
	}
}

// Start implements manager.Runnable. It keeps the connected clusters in step
// with the desired set until ctx is cancelled.
func (m *remoteClusterManager) Start(ctx context.Context) error {
	var wg sync.WaitGroup
	checkers := make([]toolscache.DoneChecker, 0, len(m.credentials))
	for _, informer := range m.credentials {
		checkers = append(checkers, informer.HasSyncedChecker())
		wg.Go(func() { informer.RunWithContext(ctx) })
	}
	// An empty initial list produces no Secret events.
	wg.Go(func() {
		if toolscache.WaitFor(ctx, "remote cluster Secrets", checkers...) {
			m.requestReconcile()
		}
	})
	defer wg.Wait()
	defer m.stopAll()

	var timeout <-chan time.Time
	if m.initialSyncTimeout > 0 {
		timer := time.NewTimer(m.initialSyncTimeout)
		defer timer.Stop()
		timeout = timer.C
	}
	initialSync := m.initialSync
	for {
		expired := false
		select {
		case <-ctx.Done():
			return nil
		case <-timeout:
			expired = true
		case <-m.reconcile:
		}

		// Check the Secret stores before reading them so an initial list
		// completing during resolve cannot be mistaken for an empty list.
		var namespaces []string
		if initialSync != nil {
			for _, informer := range m.credentials {
				if !informer.HasSynced() || !informer.authorized.Load() {
					namespaces = append(namespaces, informer.namespace)
				}
			}
		}
		if m.apply(ctx, m.resolve()) {
			m.notify()
		}
		if initialSync == nil {
			continue
		}
		var clusters []string
		for name, rc := range m.clusters {
			if !rc.synced.Load() {
				clusters = append(clusters, name)
			}
		}
		if len(namespaces)+len(clusters) > 0 {
			if !expired {
				continue
			}
			m.log.Info("remote discovery initial sync timed out, continuing with synchronized caches",
				"credentialNamespaces", namespaces, "clusters", clusters)
		}
		close(initialSync)
		initialSync, timeout = nil, nil
	}
}

// resolve reads immutable informer snapshots. Rechecking a pending credential
// rotation never requires another request to the local Kubernetes API.
func (m *remoteClusterManager) resolve() map[string]desiredCluster {
	desired := make(map[string]desiredCluster)
	for _, informer := range m.credentials {
		if !informer.authorized.Load() {
			continue
		}
		// Keep duplicate cluster ID resolution stable across informer events.
		secrets := informer.GetStore().List()
		sort.Slice(secrets, func(i, j int) bool {
			return secrets[i].(*corev1.Secret).Name < secrets[j].(*corev1.Secret).Name
		})
		for _, obj := range secrets {
			secret := obj.(*corev1.Secret)
			for key, kubeconfig := range secret.Data {
				if errs := utilvalidation.IsValidLabelValue(key); len(errs) > 0 || key == "" {
					m.log.Info("ignoring remote cluster Secret key that is not a valid cluster name",
						"namespace", secret.Namespace, "secret", secret.Name, "key", key)
					continue
				}
				if len(kubeconfig) == 0 {
					continue
				}
				if _, taken := desired[key]; taken {
					m.log.Info("ignoring duplicate remote cluster ID", "cluster", key, "namespace", secret.Namespace, "secret", secret.Name)
					continue
				}
				desired[key] = desiredCluster{kubeconfig: kubeconfig, source: client.ObjectKeyFromObject(secret)}
			}
		}
	}
	return desired
}

// apply reconciles connected clusters to desired. It reports whether the set of
// usable clusters or their credentials changed.
func (m *remoteClusterManager) apply(ctx context.Context, desired map[string]desiredCluster) bool {
	changed := false
	for name, next := range m.pending {
		d, exists := desired[name]
		if !exists || next.source != d.source || next.credentialsHash != sha256.Sum256(d.kubeconfig) {
			next.cancel()
			delete(m.pending, name)
		}
	}

	for name, d := range desired {
		hash := sha256.Sum256(d.kubeconfig)
		m.mu.RLock()
		old := m.clusters[name]
		m.mu.RUnlock()
		if old != nil && old.credentialsHash == hash && old.source == d.source {
			continue
		}

		rc := m.pending[name]
		if rc == nil {
			var err error
			rc, err = m.connect(ctx, name, hash, d.kubeconfig)
			if err != nil {
				// A malformed or policy-violating replacement is a revocation.
				m.log.Error(err, "failed to configure remote cluster", "cluster", name, "secret", d.source)
				delete(desired, name)
				continue
			}
			rc.source = d.source
		}
		// Keep serving the synced cache until both replacement informers
		// are ready. A changed reference must stop using the old authority.
		if old != nil && old.source == d.source && old.synced.Load() &&
			(!rc.synced.Load() || !rc.watchesReady()) {
			m.pending[name] = rc
			continue
		}
		delete(m.pending, name)
		m.mu.Lock()
		m.clusters[name] = rc
		m.mu.Unlock()
		if old != nil {
			old.cancel()
		}
		m.log.Info("configured remote cluster", "cluster", name)
		changed = true
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for name, rc := range m.clusters {
		if _, ok := desired[name]; ok {
			continue
		}
		rc.cancel()
		delete(m.clusters, name)
		m.log.Info("disconnected remote cluster", "cluster", name)
		changed = true
	}
	return changed
}

// connect validates the kubeconfig and starts a watch-backed cache for the
// cluster.
func (m *remoteClusterManager) connect(parent context.Context, name string, hash [sha256.Size]byte, kubeconfig []byte) (*remoteCluster, error) {
	restConfig, err := restConfigForRemoteCluster(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("invalid kubeconfig: %w", err)
	}

	scheme := runtime.NewScheme()
	if err := discoveryv1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		return nil, err
	}
	// Both resources have fixed namespaced REST mappings. Avoid synchronous
	// API discovery here so one unreachable cluster cannot stall revocations.
	mapper := apimeta.NewDefaultRESTMapper([]schema.GroupVersion{corev1.SchemeGroupVersion, discoveryv1.SchemeGroupVersion})
	mapper.Add(corev1.SchemeGroupVersion.WithKind("Service"), apimeta.RESTScopeNamespace)
	mapper.Add(discoveryv1.SchemeGroupVersion.WithKind("EndpointSlice"), apimeta.RESTScopeNamespace)
	rc := &remoteCluster{name: name, credentialsHash: hash, indexEndpointSlices: m.indexEndpointSlices}
	c, err := cache.New(restConfig, cache.Options{
		Scheme:           scheme,
		Mapper:           mapper,
		NewInformer:      m.newRemoteInformer(rc),
		DefaultTransform: cache.TransformStripManagedFields(),
	})
	if err != nil {
		return nil, fmt.Errorf("create cache: %w", err)
	}

	ctx, cancel := context.WithCancel(parent)
	rc.reader, rc.cancel = c, cancel
	if rc.indexEndpointSlices {
		if err := c.IndexField(ctx, &discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, serviceEndpointSliceIndexFunc); err != nil {
			cancel()
			return nil, fmt.Errorf("index remote EndpointSlices by Service: %w", err)
		}
	}

	for _, obj := range []client.Object{&discoveryv1.EndpointSlice{}, &corev1.Service{}} {
		informer, err := c.GetInformer(ctx, obj, cache.BlockUntilSynced(false))
		if err != nil {
			cancel()
			return nil, fmt.Errorf("create %T informer: %w", obj, err)
		}
		if _, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
			AddFunc:    func(obj any) { m.handleEvent(obj) },
			UpdateFunc: m.handleUpdate,
			DeleteFunc: func(obj any) { m.handleEvent(obj) },
		}); err != nil {
			cancel()
			return nil, fmt.Errorf("register %T handler: %w", obj, err)
		}
	}

	go func() {
		if err := c.Start(ctx); err != nil {
			m.log.Error(err, "remote cluster cache stopped", "cluster", name)
		}
	}()
	go func() {
		if c.WaitForCacheSync(ctx) {
			rc.synced.Store(true)
			m.log.Info("remote cluster Services and EndpointSlices synced", "cluster", name)
			// Publish new endpoints and promote any synchronized replacement.
			m.notify()
			m.requestReconcile()
		}
	}()
	return rc, nil
}

// Observe each informer's list and watch attempts independently. A successful
// list alone cannot prove watch access, and a quiet watch is still healthy.
func (m *remoteClusterManager) newRemoteInformer(rc *remoteCluster) func(toolscache.ListerWatcher, runtime.Object, time.Duration, toolscache.Indexers) toolscache.SharedIndexInformer {
	return func(lw toolscache.ListerWatcher, obj runtime.Object, resync time.Duration, indexers toolscache.Indexers) toolscache.SharedIndexInformer {
		state := &rc.sliceWatch
		if _, ok := obj.(*corev1.Service); ok {
			state = &rc.serviceWatch
		}
		record := func(ctx context.Context, err error) {
			if ctx.Err() != nil {
				return
			}
			next := watchReady
			if err != nil {
				next = watchFailed
			}
			if state.Swap(next) == next {
				return
			}
			if err != nil {
				m.log.Error(err, "remote list/watch failed", "cluster", rc.name, "resource", fmt.Sprintf("%T", obj))
			}
			m.requestReconcile()
		}
		wrapped := toolscache.ToListerWatcherWithContext(lw)
		return toolscache.NewSharedIndexInformer(&toolscache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, opts metav1.ListOptions) (runtime.Object, error) {
				list, err := wrapped.ListWithContext(ctx, opts)
				if err != nil {
					record(ctx, err)
				}
				return list, err
			},
			WatchFuncWithContext: func(ctx context.Context, opts metav1.ListOptions) (watch.Interface, error) {
				w, err := wrapped.WatchWithContext(ctx, opts)
				record(ctx, err)
				return w, err
			},
		}, obj, resync, indexers)
	}
}

func (rc *remoteCluster) watchesReady() bool {
	return rc.serviceWatch.Load() == watchReady && rc.sliceWatch.Load() == watchReady
}

// handleEvent signals a reconcile only for Services some backendRef has asked
// about, so unrelated remote churn does not trigger translation. It handles
// both EndpointSlice events and events for the Service itself.
func (m *remoteClusterManager) handleEvent(obj any) {
	if tombstone, ok := obj.(toolscache.DeletedFinalStateUnknown); ok {
		obj = tombstone.Obj
	}
	var key types.NamespacedName
	switch o := obj.(type) {
	case *discoveryv1.EndpointSlice:
		key = types.NamespacedName{Namespace: o.Namespace, Name: o.Labels[discoveryv1.LabelServiceName]}
	case *corev1.Service:
		key = types.NamespacedName{Namespace: o.Namespace, Name: o.Name}
	default:
		return
	}
	m.referencedServicesMu.RLock()
	_, wanted := m.referencedServices[key]
	m.referencedServicesMu.RUnlock()
	if wanted {
		m.notify()
	}
}

func (m *remoteClusterManager) handleUpdate(old, current any) {
	// A relabelled slice must also invalidate its former Service.
	if prev, ok := old.(*discoveryv1.EndpointSlice); ok {
		if next, ok := current.(*discoveryv1.EndpointSlice); ok && prev.Labels[discoveryv1.LabelServiceName] != next.Labels[discoveryv1.LabelServiceName] {
			m.handleEvent(prev)
		}
	}
	m.handleEvent(current)
}

func (m *remoteClusterManager) stopAll() {
	for name, next := range m.pending {
		next.cancel()
		delete(m.pending, name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, rc := range m.clusters {
		rc.cancel()
		delete(m.clusters, name)
	}
}

// Resolve the Service and its slices from the same set of remote caches.
// Service port numbers are stable across clusters. Names and target ports
// can differ, so a slice must be interpreted using its own Service.
type remoteService struct {
	cluster *remoteCluster
	service *corev1.Service
}

type remoteServices []remoteService

func (m *remoteClusterManager) services(ctx context.Context, key types.NamespacedName) remoteServices {
	m.markServiceReferenced(key.Namespace, key.Name)
	m.mu.RLock()
	clusters := make([]*remoteCluster, 0, len(m.clusters))
	for _, rc := range m.clusters {
		if rc.synced.Load() {
			clusters = append(clusters, rc)
		}
	}
	m.mu.RUnlock()
	sort.Slice(clusters, func(i, j int) bool { return clusters[i].name < clusters[j].name })
	var result remoteServices
	for _, rc := range clusters {
		svc := new(corev1.Service)
		if err := rc.reader.Get(ctx, key, svc); err != nil {
			if !apierrors.IsNotFound(err) {
				m.log.Error(err, "failed to read remote Service", "cluster", rc.name, "service", key)
			}
			continue
		}
		if svc.Spec.Type != corev1.ServiceTypeExternalName {
			result = append(result, remoteService{rc, svc})
		}
	}
	return result
}

type remotePortKey struct {
	number   int32
	protocol corev1.Protocol
}

func portKey(number int32, protocol corev1.Protocol) remotePortKey {
	if protocol == "" {
		protocol = corev1.ProtocolTCP
	}
	return remotePortKey{number, protocol}
}

// A remote-only backend has no authoritative local port names. Omit a
// conflicting port so cluster ordering cannot silently bypass a named TLS policy.
func (services remoteServices) stub() *corev1.Service {
	if len(services) == 0 {
		return nil
	}
	first := services[0].service
	stub := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: first.Namespace, Name: first.Name},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP},
	}
	ports := make(map[remotePortKey]*corev1.ServicePort)
	var order []remotePortKey
	for _, remote := range services {
		for _, p := range remote.service.Spec.Ports {
			key := portKey(p.Port, p.Protocol)
			if first, seen := ports[key]; seen {
				if first != nil && first.Name != p.Name {
					ports[key] = nil
				}
				continue
			}
			p.Protocol = key.protocol
			ports[key] = &p
			order = append(order, key)
		}
	}
	for _, key := range order {
		if p := ports[key]; p != nil {
			stub.Spec.Ports = append(stub.Spec.Ports, *p)
		}
	}
	return stub
}

func (services remoteServices) endpointSlices(ctx context.Context, backend *corev1.Service) ([]*discoveryv1.EndpointSlice, error) {
	if backend == nil || backend.Spec.Type == corev1.ServiceTypeExternalName {
		return nil, nil
	}
	canonical := make(map[remotePortKey]corev1.ServicePort)
	for _, p := range backend.Spec.Ports {
		p.Name = resource.EndpointPortName(backend, &p)
		canonical[portKey(p.Port, p.Protocol)] = p
	}
	var out []*discoveryv1.EndpointSlice
	var errs []error
	for _, remote := range services {
		name := remote.cluster.name
		list := new(discoveryv1.EndpointSliceList)
		var selector client.ListOption = client.MatchingLabels{discoveryv1.LabelServiceName: backend.Name}
		if remote.cluster.indexEndpointSlices {
			selector = client.MatchingFields{serviceEndpointSliceIndex: backend.Name}
		}
		err := remote.cluster.reader.List(ctx, list, client.InNamespace(backend.Namespace), selector)
		if err != nil {
			errs = append(errs, fmt.Errorf("list EndpointSlices for Service %s/%s from remote cluster %q: %w", backend.Namespace, backend.Name, name, err))
			continue
		}
		sort.Slice(list.Items, func(i, j int) bool { return list.Items[i].Name < list.Items[j].Name })
		for i := range list.Items {
			slice := &list.Items[i]
			var ports []discoveryv1.EndpointPort
			for _, ep := range slice.Ports {
				for _, sp := range remote.service.Spec.Ports {
					key := portKey(sp.Port, sp.Protocol)
					if sp.Name != ptr.Deref(ep.Name, "") || key.protocol != ptr.Deref(ep.Protocol, corev1.ProtocolTCP) {
						continue
					}
					target, ok := canonical[key]
					if ok && ptr.Deref(target.AppProtocol, "") == ptr.Deref(sp.AppProtocol, "") {
						// Preserve the actual endpoint port. Only its lookup name changes.
						ep.Name = new(target.Name)
						ports = append(ports, ep)
					}
					break
				}
			}
			if len(ports) == 0 {
				continue
			}
			slice.Ports = ports
			// Never index a remote slice as a local MCS ServiceImport.
			delete(slice.Labels, mcsapiv1a1.LabelServiceName)
			slice.Labels[resource.RemoteClusterLabel] = name
			slice.Name = remoteEndpointSliceName(name, slice.Name)
			slice.UID = ""
			slice.ResourceVersion = ""
			out = append(out, slice)
		}
	}
	return out, errors.Join(errs...)
}

// All GatewayClasses share a single reconcile. Keep previous Service references
// live until a complete new snapshot has been collected, including on retry.
func (m *remoteClusterManager) beginServiceTracking() {
	m.referencedServicesMu.Lock()
	defer m.referencedServicesMu.Unlock()
	m.serviceGeneration++
}

func (m *remoteClusterManager) commitServiceTracking() {
	m.referencedServicesMu.Lock()
	defer m.referencedServicesMu.Unlock()
	for key, generation := range m.referencedServices {
		if generation != m.serviceGeneration {
			delete(m.referencedServices, key)
		}
	}
}

func (m *remoteClusterManager) markServiceReferenced(namespace, serviceName string) {
	key := types.NamespacedName{Namespace: namespace, Name: serviceName}
	m.referencedServicesMu.Lock()
	defer m.referencedServicesMu.Unlock()
	m.referencedServices[key] = m.serviceGeneration
}

func remoteEndpointSliceName(cluster, name string) string {
	// The name only needs to be unique within EG's in-memory resource snapshot;
	// it is never persisted to a Kubernetes API server. A separator that cannot
	// occur in a Kubernetes object name keeps the source name unambiguous.
	return cluster + "/" + name
}

// remoteClusterDiscoveryEnabled is kept here rather than in apihelpers so the
// feature's provider behavior remains localized. The API field itself is a
// generic Kubernetes discovery setting, not an Istio integration.
func remoteClusterDiscoveryEnabled(config egv1a1.EnvoyGatewayKubernetesConfiguration) bool {
	return config.RemoteClusterDiscovery != nil && config.RemoteClusterDiscovery.Enabled
}

// restConfigForRemoteCluster parses a kubeconfig supplied by a remote-cluster
// Secret and refuses anything that would make the controller read local files,
// run local programs, or weaken transport security on that Secret's behalf.
// Token and inline-data credentials, such as those in Istio remote Secrets,
// are accepted.
func restConfigForRemoteCluster(kubeconfig []byte) (*rest.Config, error) {
	cfg, err := clientcmd.Load(kubeconfig)
	if err != nil {
		return nil, err
	}
	if len(cfg.Clusters) == 0 {
		return nil, errors.New("kubeconfig defines no clusters")
	}
	for name, c := range cfg.Clusters {
		switch {
		case c.CertificateAuthority != "":
			return nil, fmt.Errorf("cluster %q references a local certificate-authority file; use certificate-authority-data", name)
		case c.InsecureSkipTLSVerify:
			return nil, fmt.Errorf("cluster %q disables TLS verification", name)
		case c.ProxyURL != "":
			return nil, fmt.Errorf("cluster %q sets a proxy-url, which is not supported", name)
		}
		u, err := url.Parse(c.Server)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, fmt.Errorf("cluster %q server must be an https URL", name)
		}
	}
	for name, a := range cfg.AuthInfos {
		switch {
		case a.Exec != nil:
			return nil, fmt.Errorf("user %q uses an unsupported exec credential plugin", name)
		case a.AuthProvider != nil:
			return nil, fmt.Errorf("user %q uses an unsupported auth provider", name)
		case a.TokenFile != "", a.ClientCertificate != "", a.ClientKey != "":
			return nil, fmt.Errorf("user %q references local credential files; use inline token or client-*-data", name)
		}
	}

	restConfig, err := clientcmd.NewDefaultClientConfig(*cfg, &clientcmd.ConfigOverrides{}).ClientConfig()
	if err != nil {
		return nil, err
	}
	// Bound connection setup so an unreachable API server fails fast. A request
	// timeout is deliberately not set: it would also cut long-lived watches.
	restConfig.Dial = (&net.Dialer{Timeout: remoteClusterDialTimeout, KeepAlive: 30 * time.Second}).DialContext
	restConfig.QPS = 20
	restConfig.Burst = 40
	restConfig.UserAgent = "envoy-gateway-remote-discovery"
	return restConfig, nil
}
