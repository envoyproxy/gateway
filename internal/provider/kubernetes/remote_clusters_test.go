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
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	kubefake "k8s.io/client-go/kubernetes/fake"
	kubetesting "k8s.io/client-go/testing"
	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/endpoint"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/logging"
)

const validTestKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: remote
  cluster:
    server: https://203.0.113.10:6443
    certificate-authority-data: Zm9v
users:
- name: reader
  user:
    token: abc
contexts:
- name: remote
  context:
    cluster: remote
    user: reader
current-context: remote
`

type failingListReader struct {
	client.Reader
}

func (failingListReader) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return errors.New("remote API unavailable")
}

func newTestRemoteClusterManagerWith(t *testing.T, kube kubernetes.Interface, cfg *egv1a1.RemoteClusterDiscovery) *remoteClusterManager {
	t.Helper()
	m, err := newRemoteClusterManager(logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo), kube, cfg, true)
	require.NoError(t, err)
	return m
}

func newTestRemoteClusterManager(t *testing.T) *remoteClusterManager {
	t.Helper()
	kube := kubefake.NewClientset()
	return newTestRemoteClusterManagerWith(t, kube, &egv1a1.RemoteClusterDiscovery{
		Enabled:              true,
		CredentialNamespaces: []string{"istio-system"},
		SecretSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"remote": "true"}},
	})
}

// addTestRemoteCluster registers an already-synced cluster served by reader.
func addTestRemoteCluster(m *remoteClusterManager, name string, reader client.Reader) *remoteCluster {
	rc := &remoteCluster{name: name, reader: reader, cancel: func() {}}
	rc.synced.Store(true)
	rc.serviceWatch.Store(watchReady)
	rc.sliceWatch.Store(watchReady)
	m.clusters[name] = rc
	return rc
}

func testSlice(name, service string) *discoveryv1.EndpointSlice {
	return &discoveryv1.EndpointSlice{
		Ports: []discoveryv1.EndpointPort{{Port: new(int32(8080))}},
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "ai",
			Name:      name,
			Labels:    map[string]string{discoveryv1.LabelServiceName: service},
		},
	}
}

func kubeconfigSecret(ns, name string, labels, data map[string]string) *corev1.Secret {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: labels}, Data: map[string][]byte{}}
	for k, v := range data {
		s.Data[k] = []byte(v)
	}
	return s
}

func TestRemoteClusterEndpointSlices(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	// Registered out of order: results must be ordered by cluster name.
	addTestRemoteCluster(m, "us-west", fake.NewClientBuilder().WithObjects(testRemoteService("ai", "llama", 8000), testSlice("llama-b", "llama")).Build())
	addTestRemoteCluster(m, "us-east", fake.NewClientBuilder().WithObjects(
		testRemoteService("ai", "llama", 8000), testSlice("llama-a", "llama"),
		testSlice("other-a", "other"),
	).Build())

	slices, err := m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "llama"}).endpointSlices(t.Context(), testRemoteService("ai", "llama", 8000))
	require.NoError(t, err)
	require.Len(t, slices, 2)
	require.Equal(t, "us-east/llama-a", slices[0].Name)
	require.Equal(t, "us-east", slices[0].Labels[resource.RemoteClusterLabel])
	require.Equal(t, "llama", slices[0].Labels[discoveryv1.LabelServiceName])
	require.Equal(t, "us-west/llama-b", slices[1].Name)
}

func TestRemoteClusterEndpointSliceIndex(t *testing.T) {
	svc := testRemoteService("ai", "llama", 8000)
	otherNS := testSlice("other-ns", svc.Name)
	otherNS.Namespace = "other"
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("enabled=%t", enabled), func(t *testing.T) {
			builder := fake.NewClientBuilder().WithObjects(svc, testSlice("matching", svc.Name), testSlice("other", "other"), otherNS)
			usedIndex := false
			if enabled {
				builder.WithIndex(&discoveryv1.EndpointSlice{}, serviceEndpointSliceIndex, func(obj client.Object) []string {
					usedIndex = true
					return serviceEndpointSliceIndexFunc(obj)
				})
			}
			m := newTestRemoteClusterManager(t)
			rc := addTestRemoteCluster(m, "east", builder.Build())
			rc.indexEndpointSlices = enabled
			slices, err := m.services(t.Context(), client.ObjectKeyFromObject(svc)).endpointSlices(t.Context(), svc)
			require.NoError(t, err)
			require.Equal(t, enabled, usedIndex)
			require.Len(t, slices, 1)
			require.Equal(t, "east/matching", slices[0].Name)
		})
	}
}

func TestRemoteClusterEndpointSlicesSkipsUnsyncedAndAbsent(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	unsynced := addTestRemoteCluster(m, "booting", fake.NewClientBuilder().WithObjects(testRemoteService("ai", "llama", 8000), testSlice("llama-a", "llama")).Build())
	unsynced.synced.Store(false)
	addTestRemoteCluster(m, "us-east", fake.NewClientBuilder().Build())

	slices, err := m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "llama"}).endpointSlices(t.Context(), testRemoteService("ai", "llama", 8000))
	require.NoError(t, err)
	require.Empty(t, slices)
}

func TestRemoteClusterPortMapping(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	key := types.NamespacedName{Namespace: "ai", Name: "llama"}
	add := func(cluster, name string, number, target int32, external bool) {
		svc := testRemoteService("ai", "llama", number)
		svc.Spec.Ports[0].Name = name
		if external {
			svc.Spec.Type = corev1.ServiceTypeExternalName
		}
		slice := testSlice("same-name", "llama")
		slice.Ports = []discoveryv1.EndpointPort{{Name: &name, Port: &target}, {Name: new("unrelated"), Port: new(int32(9999))}}
		slice.Endpoints = []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.1"}}}
		addTestRemoteCluster(m, cluster, fake.NewClientBuilder().WithObjects(svc, slice).Build())
	}
	add("east", "http", 8000, 8080, false)
	add("west", "http", 9000, 9090, false)
	add("south", "other", 8000, 8081, false)
	add("external", "http", 8000, 8888, true)
	addTestRemoteCluster(m, "orphan", fake.NewClientBuilder().WithObjects(testSlice("orphan", "llama")).Build())
	services := m.services(t.Context(), key)
	require.Len(t, services, 3)
	local := testRemoteService("ai", "llama", 8000)
	local.Spec.Ports[0].Name = "http"
	slices, err := services.endpointSlices(t.Context(), local)
	require.NoError(t, err)
	require.Len(t, slices, 2)
	for _, slice := range slices {
		require.Len(t, slice.Ports, 1)
	}
	eps, _ := endpoint.FromSlices(slices, "http", corev1.ProtocolTCP)
	require.Len(t, eps, 2)
	require.Equal(t, uint32(8080), eps[0].Port)
	require.Equal(t, uint32(8081), eps[1].Port)
	// Without a local authority, http and other conflict for 8000/TCP.
	stub := services.stub()
	require.Len(t, stub.Spec.Ports, 1)
	require.Equal(t, int32(9000), stub.Spec.Ports[0].Port)
	slices, err = services.endpointSlices(t.Context(), stub)
	require.NoError(t, err)
	require.Len(t, slices, 1)
	require.Equal(t, "west", slices[0].Labels[resource.RemoteClusterLabel])

	delete(m.clusters, "south")
	services = m.services(t.Context(), key)
	stub = services.stub()
	require.Len(t, stub.Spec.Ports, 2)
	require.Equal(t, "http", stub.Spec.Ports[0].Name)
	require.Equal(t, "http", stub.Spec.Ports[1].Name, "keep the original name for TLS policy matching")
	slices, err = services.endpointSlices(t.Context(), stub)
	require.NoError(t, err)
	eps, _ = endpoint.FromSlices(slices, resource.EndpointPortName(stub, &stub.Spec.Ports[1]), corev1.ProtocolTCP)
	require.Len(t, eps, 1)
	require.Equal(t, uint32(9090), eps[0].Port)
}

func TestRemoteClusterConflictingPolicyPortNames(t *testing.T) {
	west := testRemoteService("ai", "llama", 443)
	west.Spec.Ports[0].Name = "https"
	east := west.DeepCopy()
	services := remoteServices{{service: west}}
	require.Equal(t, "https", services.stub().Spec.Ports[0].Name)
	// An earlier cluster cannot silently change the port a BackendTLSPolicy
	// targets. More matching clusters must not reinstate a disputed name.
	for _, name := range []string{"web", ""} {
		east.Spec.Ports[0].Name = name
		for _, group := range []remoteServices{
			{{service: east}, {service: west}, {service: west}},
			{{service: west}, {service: east}},
		} {
			require.Empty(t, group.stub().Spec.Ports)
		}
	}
	east.Spec.Ports[0].Protocol = corev1.ProtocolUDP
	services = remoteServices{{service: west}, {service: east}}
	require.Len(t, services.stub().Spec.Ports, 2)
}

func TestRemoteClusterUnnamedPorts(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	for _, port := range []int32{8000, 9000} {
		slice := testSlice("llama", "llama")
		slice.Ports[0].Port = new(port + 1)
		slice.Endpoints = []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.1"}}}
		addTestRemoteCluster(m, fmt.Sprint(port), fake.NewClientBuilder().WithObjects(testRemoteService("ai", "llama", port), slice).Build())
	}
	services := m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "llama"})
	stub := services.stub()
	require.Len(t, stub.Spec.Ports, 2)
	slices, err := services.endpointSlices(t.Context(), stub)
	require.NoError(t, err)
	for _, p := range stub.Spec.Ports {
		require.Empty(t, p.Name)
		eps, _ := endpoint.FromSlices(slices, resource.EndpointPortName(stub, &p), p.Protocol)
		require.Len(t, eps, 1)
		require.Equal(t, uint32(p.Port+1), eps[0].Port)
	}
}

func TestRemoteClusterRetainsSyncedEndpointsDuringOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestRemoteClusterManager(t)
		key := types.NamespacedName{Namespace: "ai", Name: "llama"}
		svc := testRemoteService(key.Namespace, key.Name, 8000)
		slice := testSlice("llama-east", key.Name)
		slice.Endpoints = []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.1"}}}
		rc := addTestRemoteCluster(m, "east", fake.NewClientBuilder().WithObjects(svc, slice).Build())
		rc.serviceWatch.Store(watchFailed)
		rc.sliceWatch.Store(watchFailed)
		time.Sleep(24 * time.Hour) // Virtual time, well beyond the former cutoff.
		rc.serviceWatch.Store(watchReady)
		require.False(t, rc.watchesReady())
		slices, err := m.services(t.Context(), key).endpointSlices(t.Context(), svc)
		require.NoError(t, err)
		require.Len(t, slices, 1)
		require.Equal(t, slice.Endpoints, slices[0].Endpoints)
		rc.sliceWatch.Store(watchReady)
		require.True(t, rc.watchesReady())
	})
}

func TestRemoteClusterRotationWaitsForHealthyReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestRemoteClusterManager(t)
		old := addTestRemoteCluster(m, "east", fake.NewClientBuilder().Build())
		oldCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		old.cancel = cancel
		config := []byte(validTestKubeconfig)
		next := &remoteCluster{name: "east", credentialsHash: sha256.Sum256(config), cancel: func() {}}
		m.pending["east"] = next
		desired := map[string]desiredCluster{"east": {kubeconfig: config}}
		apply := func() bool { return m.apply(t.Context(), desired) }

		time.Sleep(24 * time.Hour) // Virtual time.
		require.False(t, apply())
		next.synced.Store(true)
		require.Equal(t, watchPending, next.serviceWatch.Load())
		require.False(t, apply(), "completed lists alone must not promote a replacement")
		next.sliceWatch.Store(watchReady)
		require.False(t, apply(), "the Service watch has not returned")
		next.sliceWatch.Store(watchFailed)
		next.serviceWatch.Store(watchReady)
		require.False(t, apply())
		require.Same(t, old, m.clusters["east"])
		require.NoError(t, oldCtx.Err())

		next.sliceWatch.Store(watchReady)
		require.True(t, apply())
		require.Same(t, next, m.clusters["east"])
		require.Empty(t, m.pending)
		require.ErrorIs(t, oldCtx.Err(), context.Canceled)
	})
}

func TestRemoteClusterReferencedServicesLifecycle(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	m.beginServiceTracking()
	m.markServiceReferenced("ai", "old")
	m.commitServiceTracking()
	m.beginServiceTracking()
	m.markServiceReferenced("ai", "current")
	m.handleUpdate(testSlice("slice", "old"), testSlice("slice", "irrelevant"))
	require.Len(t, m.events, 1)
	<-m.events
	m.commitServiceTracking()
	m.handleEvent(testSlice("slice", "old"))
	require.Empty(t, m.events)
	m.handleUpdate(testSlice("slice", "irrelevant"), testSlice("slice", "current"))
	require.Len(t, m.events, 1)
}

func TestRemoteClusterServiceTrackingRetry(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	m.beginServiceTracking()
	m.markServiceReferenced("ai", "previous")
	m.commitServiceTracking()

	// A failed pass never commits, so both previous and new references are live.
	m.beginServiceTracking()
	m.markServiceReferenced("ai", "partial")
	m.beginServiceTracking()
	for _, name := range []string{"previous", "partial"} {
		m.handleEvent(testSlice("slice", name))
		require.Len(t, m.events, 1)
		<-m.events
	}
	m.markServiceReferenced("ai", "previous")
	m.commitServiceTracking()
	require.Len(t, m.referencedServices, 1)
	require.Contains(t, m.referencedServices, types.NamespacedName{Namespace: "ai", Name: "previous"})
	m.beginServiceTracking()
	m.commitServiceTracking()
	require.Empty(t, m.referencedServices)
}

func TestRemoteClusterSecretWatchRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		labels := map[string]string{"remote": "true"}
		kube := kubefake.NewClientset(kubeconfigSecret("trusted", "creds", labels, map[string]string{"east": validTestKubeconfig}))
		setWatchResponse := func(w watch.Interface, err error) {
			kube.PrependWatchReactor("secrets", kubetesting.DefaultWatchReactor(w, err))
		}
		w := watch.NewRaceFreeFake()
		setWatchResponse(w, nil)
		m := newTestRemoteClusterManagerWith(t, kube, &egv1a1.RemoteClusterDiscovery{
			Enabled: true, CredentialNamespaces: []string{"trusted"},
			SecretSelector: &metav1.LabelSelector{MatchLabels: labels},
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		// The default error logger throttles against the process-wide wall clock.
		require.NoError(t, m.credentials[0].SetWatchErrorHandlerWithContext(func(context.Context, *toolscache.Reflector, error) {}))
		go m.credentials[0].RunWithContext(ctx)
		synctest.Wait()
		require.Contains(t, m.resolve(), "east")
		time.Sleep(2 * time.Minute)
		require.Len(t, kube.Actions(), 2, "a healthy watch needs only the initial list and watch")

		setWatchResponse(nil, errors.New("temporarily unavailable"))
		w.Stop()
		time.Sleep(5 * time.Second)
		synctest.Wait()
		require.Contains(t, m.resolve(), "east")
		setWatchResponse(nil, apierrors.NewForbidden(corev1.Resource("secrets"), "", errors.New("access denied")))
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Empty(t, m.resolve())

		recovered := watch.NewRaceFreeFake()
		setWatchResponse(recovered, nil)
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		require.Contains(t, m.resolve(), "east")

		// An expired watch forces a fresh LIST. Losing list permission must
		// withdraw the cached credentials even before another watch can start.
		kube.PrependReactor("list", "secrets", func(kubetesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(corev1.Resource("secrets"), "", errors.New("access denied"))
		})
		recovered.Error(&apierrors.NewResourceExpired("expired").ErrStatus)
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Empty(t, m.resolve())
	})
}

func TestRemoteClusterIndependentSecretWatches(t *testing.T) {
	selector := map[string]string{"remote": "true"}
	secret := kubeconfigSecret("trusted", "creds", selector, map[string]string{"east": validTestKubeconfig})
	kube := kubefake.NewClientset(secret)
	kube.PrependReactor("list", "secrets", func(action kubetesting.Action) (bool, runtime.Object, error) {
		if action.GetNamespace() == "unreachable" {
			return true, nil, errors.New("temporary list failure")
		}
		return false, nil, nil
	})
	m := newTestRemoteClusterManagerWith(t, kube, &egv1a1.RemoteClusterDiscovery{
		Enabled: true, CredentialNamespaces: []string{"unreachable", "trusted"},
		SecretSelector: &metav1.LabelSelector{MatchLabels: selector},
	})
	for _, informer := range m.credentials {
		go informer.RunWithContext(t.Context())
	}
	require.Eventually(t, func() bool { return len(m.resolve()) == 1 }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, kube.CoreV1().Secrets("trusted").Delete(t.Context(), secret.Name, metav1.DeleteOptions{}))
	require.Eventually(t, func() bool { return len(m.resolve()) == 0 }, 5*time.Second, 10*time.Millisecond)
}

func TestRemoteClusterEndpointSlicesRetainsHealthyClusterOnError(t *testing.T) {
	healthy := fake.NewClientBuilder().WithObjects(testRemoteService("ai", "llama", 8000), testSlice("llama-a", "llama")).Build()
	m := newTestRemoteClusterManager(t)
	addTestRemoteCluster(m, "broken", failingListReader{Reader: healthy})
	addTestRemoteCluster(m, "us-east", healthy)

	slices, err := m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "llama"}).endpointSlices(t.Context(), testRemoteService("ai", "llama", 8000))
	require.ErrorContains(t, err, "remote API unavailable")
	require.Len(t, slices, 1)
	require.Equal(t, "us-east/llama-a", slices[0].Name)
}

func TestRemoteClusterSliceEventsOnlyNotifyForReferencedServices(t *testing.T) {
	m := newTestRemoteClusterManager(t)

	m.handleEvent(testSlice("llama-a", "llama"))
	require.Empty(t, m.events, "no backendRef has asked about llama yet")

	_, err := m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "llama"}).endpointSlices(t.Context(), testRemoteService("ai", "llama", 8000))
	require.NoError(t, err)
	m.handleEvent(testSlice("llama-a", "llama"))
	require.Len(t, m.events, 1)

	<-m.events
	m.handleEvent(testSlice("other-a", "other"))
	require.Empty(t, m.events)

	m.handleEvent(toolscache.DeletedFinalStateUnknown{Obj: testSlice("llama-a", "llama")})
	require.Len(t, m.events, 1)
	<-m.events
	m.handleEvent(toolscache.DeletedFinalStateUnknown{Key: "ai/llama-a"})
	require.Empty(t, m.events)
}

func testRemoteService(ns, name string, ports ...int32) *corev1.Service {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
	for _, p := range ports {
		svc.Spec.Ports = append(svc.Spec.Ports, corev1.ServicePort{Port: p, Protocol: corev1.ProtocolTCP})
	}
	return svc
}

func TestRemoteClusterServiceStub(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	addTestRemoteCluster(m, "us-west", fake.NewClientBuilder().WithObjects(
		testRemoteService("ai", "llama", 8000, 9000),
	).Build())
	addTestRemoteCluster(m, "us-east", fake.NewClientBuilder().WithObjects(
		testRemoteService("ai", "llama", 8000, 8080),
	).Build())

	stub := m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "llama"}).stub()
	require.NotNil(t, stub)
	ports := make([]int32, 0, len(stub.Spec.Ports))
	for _, p := range stub.Spec.Ports {
		ports = append(ports, p.Port)
	}
	require.Equal(t, []int32{8000, 8080, 9000}, ports, "union of ports in cluster-name order")

	require.Nil(t, m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "absent"}).stub())
}

func TestRemoteClusterServiceStubIgnoresUnsyncedClusters(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	rc := addTestRemoteCluster(m, "booting", fake.NewClientBuilder().WithObjects(testRemoteService("ai", "llama", 8000)).Build())
	rc.synced.Store(false)

	require.Nil(t, m.services(t.Context(), types.NamespacedName{Namespace: "ai", Name: "llama"}).stub())
}

func TestRemoteClusterResolve(t *testing.T) {
	selectorLabels := map[string]string{"istio/multiCluster": "true"}
	objs := []runtime.Object{
		kubeconfigSecret("istio-system", "any-secret-name", selectorLabels, map[string]string{
			"east": validTestKubeconfig, "west": validTestKubeconfig, "empty": "",
		}),
		kubeconfigSecret("istio-system", "bad-name", selectorLabels, map[string]string{"not a valid name!": validTestKubeconfig}),
		// The lexicographically first selected Secret wins duplicate cluster IDs.
		kubeconfigSecret("istio-system", "duplicate", selectorLabels, map[string]string{"east": "other credentials"}),
		// Unlabelled Secrets are never picked up.
		kubeconfigSecret("istio-system", "unrelated", nil, map[string]string{"stray": validTestKubeconfig}),
		// Labelled Secrets outside credentialNamespaces are never picked up.
		kubeconfigSecret("default", "elsewhere", selectorLabels, map[string]string{"elsewhere": validTestKubeconfig}),
	}
	kube := kubefake.NewClientset(objs...)
	m := newTestRemoteClusterManagerWith(t, kube, &egv1a1.RemoteClusterDiscovery{
		Enabled:              true,
		CredentialNamespaces: []string{"istio-system"},
		SecretSelector:       &metav1.LabelSelector{MatchLabels: selectorLabels},
	})

	informer := m.credentials[0]
	go informer.RunWithContext(t.Context())
	require.Eventually(t, func() bool { return informer.HasSynced() && informer.authorized.Load() }, 5*time.Second, 10*time.Millisecond)
	desired := m.resolve()
	require.ElementsMatch(t, []string{"east", "west"}, keys(desired))
	require.Equal(t, types.NamespacedName{Namespace: "istio-system", Name: "any-secret-name"}, desired["east"].source)
	require.Equal(t, validTestKubeconfig, string(desired["east"].kubeconfig))
	require.Equal(t, validTestKubeconfig, string(desired["west"].kubeconfig))
	// Rotation readiness and cache reads must never poll the local API.
	for range 5 {
		m.resolve()
	}
	var lists, watches int
	for _, action := range kube.Actions() {
		require.Equal(t, "istio-system", action.GetNamespace())
		switch a := action.(type) {
		case kubetesting.ListAction:
			lists++
			require.Equal(t, "istio/multiCluster=true", a.GetListRestrictions().Labels.String())
		case kubetesting.WatchAction:
			watches++
			require.Equal(t, "istio/multiCluster=true", a.GetWatchRestrictions().Labels.String())
		}
	}
	require.Equal(t, 1, lists)
	require.Equal(t, 1, watches)
}

func TestRemoteClusterManagerRejectsUnsafeWatchScope(t *testing.T) {
	for _, tc := range []struct {
		namespace string
		selector  *metav1.LabelSelector
		wantErr   string
	}{
		{"trusted", nil, "non-empty secretSelector"},
		{"trusted", &metav1.LabelSelector{}, "non-empty secretSelector"},
		{"trusted", &metav1.LabelSelector{MatchLabels: map[string]string{"invalid key": "true"}}, "invalid remoteClusterDiscovery.secretSelector"},
		{"", &metav1.LabelSelector{MatchLabels: map[string]string{"remote": "true"}}, "credential namespace must not be empty"},
	} {
		_, err := newRemoteClusterManager(logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
			kubefake.NewClientset(), &egv1a1.RemoteClusterDiscovery{
				Enabled: true, CredentialNamespaces: []string{tc.namespace}, SecretSelector: tc.selector,
			}, true)
		require.ErrorContains(t, err, tc.wantErr)
	}
}

func TestRemoteClusterCancelsActiveAndPendingCaches(t *testing.T) {
	for _, reason := range []string{"revocation", "shutdown"} {
		t.Run(reason, func(t *testing.T) {
			m := newTestRemoteClusterManager(t)
			active, cancelActive := context.WithCancel(t.Context())
			pending, cancelPending := context.WithCancel(t.Context())
			m.clusters["east"] = &remoteCluster{name: "east", cancel: cancelActive}
			m.pending["east"] = &remoteCluster{name: "east", cancel: cancelPending}
			if reason == "shutdown" {
				m.stopAll()
			} else {
				require.True(t, m.apply(t.Context(), nil))
			}
			require.Empty(t, m.clusters)
			require.Empty(t, m.pending)
			require.ErrorIs(t, active.Err(), context.Canceled)
			require.ErrorIs(t, pending.Err(), context.Canceled)
		})
	}
}

func TestRemoteClusterApplyDropsClusterWithInvalidKubeconfig(t *testing.T) {
	for name, config := range map[string]string{
		"malformed":              "not a kubeconfig",
		"invalid CA certificate": validTestKubeconfig, // The placeholder CA is not PEM.
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestRemoteClusterManager(t)
			addTestRemoteCluster(m, "east", fake.NewClientBuilder().Build())
			desired := map[string]desiredCluster{"east": {kubeconfig: []byte(config)}}
			require.True(t, m.apply(t.Context(), desired))
			require.NotContains(t, m.clusters, "east")
		})
	}
}

func TestRemoteClusterApplyKeepsClusterWithUnchangedCredentials(t *testing.T) {
	m := newTestRemoteClusterManager(t)
	rc := addTestRemoteCluster(m, "east", fake.NewClientBuilder().Build())
	rc.credentialsHash = sha256.Sum256([]byte(validTestKubeconfig))

	desired := map[string]desiredCluster{"east": {kubeconfig: []byte(validTestKubeconfig)}}
	changed := m.apply(t.Context(), desired)

	require.False(t, changed)
	require.Same(t, rc, m.clusters["east"])
}

func TestRestConfigForRemoteCluster(t *testing.T) {
	replace := func(old, replacement string) []byte {
		require.Contains(t, validTestKubeconfig, old)
		return []byte(strings.Replace(validTestKubeconfig, old, replacement, 1))
	}

	tests := []struct {
		name       string
		kubeconfig []byte
		wantErr    string
	}{
		{name: "token and inline CA data are accepted", kubeconfig: []byte(validTestKubeconfig)},
		{name: "missing clusters", kubeconfig: []byte("apiVersion: v1\nkind: Config"), wantErr: "defines no clusters"},
		{name: "unknown context", kubeconfig: replace("current-context: remote", "current-context: missing"), wantErr: "context"},
		{name: "http server", kubeconfig: replace("https://", "http://"), wantErr: "https URL"},
		{name: "insecure TLS", kubeconfig: replace("    certificate-authority-data: Zm9v", "    insecure-skip-tls-verify: true"), wantErr: "disables TLS verification"},
		{name: "CA file", kubeconfig: replace("certificate-authority-data: Zm9v", "certificate-authority: /etc/ssl/ca.pem"), wantErr: "certificate-authority file"},
		{name: "proxy", kubeconfig: replace("    certificate-authority-data: Zm9v", "    proxy-url: http://proxy:3128"), wantErr: "proxy-url"},
		{name: "token file", kubeconfig: replace("token: abc", "tokenFile: /var/run/secrets/token"), wantErr: "local credential files"},
		{name: "client key file", kubeconfig: replace("token: abc", "client-key: /etc/key"), wantErr: "local credential files"},
		{name: "exec plugin", kubeconfig: replace("token: abc", "exec:\n      apiVersion: client.authentication.k8s.io/v1\n      command: /bin/sh"), wantErr: "exec credential plugin"},
		{name: "auth provider", kubeconfig: replace("token: abc", "auth-provider:\n      name: oidc"), wantErr: "auth provider"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := restConfigForRemoteCluster(tc.kubeconfig)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, cfg.Dial)
			require.Zero(t, cfg.Timeout, "a request timeout would also cut watches")
		})
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestRemoteClusterInitialSync(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout *gwapiv1.Duration
		wait    time.Duration
		expired bool
	}{
		{"default timeout", nil, 30 * time.Second, true},
		{"custom timeout", new(gwapiv1.Duration("2s")), 2 * time.Second, true},
		{"no timeout", new(gwapiv1.Duration("0s")), time.Hour, false},
		{"early sync", nil, time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				labels := map[string]string{"remote": "true"}
				secret := kubeconfigSecret("trusted", "creds", labels, map[string]string{"east": validTestKubeconfig})
				m := newTestRemoteClusterManagerWith(t, kubefake.NewClientset(secret), &egv1a1.RemoteClusterDiscovery{
					Enabled: true, CredentialNamespaces: []string{"trusted"},
					SecretSelector: &metav1.LabelSelector{MatchLabels: labels}, InitialSyncTimeout: tc.timeout,
				})
				// Seed both stores so the first watch cannot remove the fake
				// connection while the Secret list is still being delivered.
				require.NoError(t, m.credentials[0].GetStore().Add(secret))
				m.credentials[0].authorized.Store(true)
				svc := testRemoteService("ai", "llama", 8000)
				rc := addTestRemoteCluster(m, "east", fake.NewClientBuilder().WithObjects(svc).Build())
				rc.source = client.ObjectKeyFromObject(secret)
				rc.credentialsHash = sha256.Sum256(secret.Data["east"])
				rc.synced.Store(false)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				go func() { _ = m.Start(ctx) }()
				ready := make(chan struct{})
				go signalProviderReady(ctx, m.waitForInitialSync, ready)
				check := func(want bool) {
					t.Helper()
					synctest.Wait()
					select {
					case <-ready:
						require.True(t, want)
					default:
						require.False(t, want)
					}
				}
				time.Sleep(tc.wait - time.Millisecond)
				check(false)
				time.Sleep(time.Millisecond)
				check(tc.expired)
				key := client.ObjectKeyFromObject(svc)
				require.Empty(t, m.services(ctx, key))
				rc.synced.Store(true)
				m.requestReconcile()
				check(true)
				require.Len(t, m.services(ctx, key), 1)
			})
		})
	}
}

func TestRemoteClusterInitialSyncEmptySecrets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestRemoteClusterManager(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		canceled, stop := context.WithCancel(ctx)
		stop()
		require.False(t, m.waitForInitialSync(canceled))
		go func() { _ = m.Start(ctx) }()
		synctest.Wait()
		select {
		case <-m.initialSync:
			require.True(t, m.credentials[0].HasSynced())
		default:
			t.Fatal("empty Secret list should complete startup immediately")
		}
	})
}

func TestRemoteClusterInitialSyncPendingSecretList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		kube := kubefake.NewClientset()
		release := make(chan struct{})
		kube.PrependReactor("list", "secrets", func(kubetesting.Action) (bool, runtime.Object, error) {
			<-release
			return false, nil, nil
		})
		m := newTestRemoteClusterManagerWith(t, kube, &egv1a1.RemoteClusterDiscovery{
			Enabled: true, CredentialNamespaces: []string{"trusted"},
			SecretSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"remote": "true"}},
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { _ = m.Start(ctx) }()
		synctest.Wait()
		m.requestReconcile()
		synctest.Wait()
		select {
		case <-m.initialSync:
			t.Fatal("pending Secret list treated as empty")
		default:
		}
		time.Sleep(30 * time.Second)
		synctest.Wait()
		select {
		case <-m.initialSync:
		default:
			t.Fatal("pending Secret list blocked startup past the timeout")
		}
		close(release)
		synctest.Wait()
		require.True(t, m.credentials[0].HasSynced())
	})
}
