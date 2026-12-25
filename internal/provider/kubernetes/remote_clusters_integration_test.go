//go:build integration

// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

// Run two independent caches against a real API server. A local TLS proxy
// lets us interrupt watches and hold back only the replacement credential.
func TestRemoteClusterInformerLifecycle(t *testing.T) {
	env := &envtest.Environment{}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	api, err := client.New(cfg, client.Options{})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	key := types.NamespacedName{Namespace: "default", Name: "llama"}
	svc := testRemoteService(key.Namespace, key.Name, 8000)
	require.NoError(t, api.Create(ctx, svc))
	slice := testSlice("llama-east", key.Name)
	slice.Namespace = key.Namespace
	slice.AddressType = discoveryv1.AddressTypeIPv4
	slice.Endpoints = []discoveryv1.Endpoint{{Addresses: []string{"192.0.2.1"}}}
	require.NoError(t, api.Create(ctx, slice))

	target, err := url.Parse(cfg.Host)
	require.NoError(t, err)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport, err = rest.TransportFor(cfg)
	require.NoError(t, err)
	proxy.FlushInterval = -1
	var offline, rotating, replacementAttempted atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		blocked := rotating.Load() && r.Header.Get("Authorization") == "Bearer next"
		if blocked {
			replacementAttempted.Store(true)
		}
		if offline.Load() || blocked {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		r.Header.Del("Authorization")
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	kubeconfig := strings.NewReplacer("https://203.0.113.10:6443", server.URL, "Zm9v", base64.StdEncoding.EncodeToString(ca)).Replace(validTestKubeconfig)
	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"remote": "true"}}
	secret := kubeconfigSecret("default", "creds", selector.MatchLabels, map[string]string{"east": kubeconfig})
	require.NoError(t, api.Create(ctx, secret))
	local, err := kubernetes.NewForConfig(cfg)
	require.NoError(t, err)
	discovery := &egv1a1.RemoteClusterDiscovery{
		Enabled: true, CredentialNamespaces: []string{"default"}, SecretSelector: selector,
	}
	first := newTestRemoteClusterManagerWith(t, local, discovery)
	second := newTestRemoteClusterManagerWith(t, local, discovery)
	// Exercise both the indexed and label-based lookup against real caches.
	second.indexEndpointSlices = false
	done := make(chan error, 2)
	t.Cleanup(func() {
		cancel()
		for range 2 {
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(10 * time.Second):
				t.Fatal("manager did not stop")
			}
		}
	})
	for _, m := range []*remoteClusterManager{first, second} {
		require.False(t, m.NeedLeaderElection())
		go func() { done <- m.Start(ctx) }()
	}
	address := func(m *remoteClusterManager) string {
		eps, err := m.services(ctx, key).endpointSlices(ctx, svc)
		if err != nil || len(eps) != 1 || len(eps[0].Endpoints) != 1 {
			return ""
		}
		return eps[0].Endpoints[0].Addresses[0]
	}
	active := func() *remoteCluster {
		first.mu.RLock()
		defer first.mu.RUnlock()
		return first.clusters["east"]
	}
	eventually := func(f func() bool) { t.Helper(); require.Eventually(t, f, 30*time.Second, 50*time.Millisecond) }
	eventually(func() bool { return address(first) == "192.0.2.1" && address(second) == "192.0.2.1" })
	original := active()
	require.NotNil(t, original)
	rotating.Store(true)
	require.NoError(t, api.Get(ctx, client.ObjectKeyFromObject(secret), secret))
	secret.Data["east"] = []byte(strings.Replace(kubeconfig, "token: abc", "token: next", 1))
	require.NoError(t, api.Update(ctx, secret))
	eventually(replacementAttempted.Load)
	require.Same(t, original, active())
	require.Equal(t, "192.0.2.1", address(first))
	rotating.Store(false)
	eventually(func() bool {
		current := active()
		return current != nil && current != original && current.synced.Load() && current.watchesReady()
	})
	offline.Store(true)
	server.CloseClientConnections()
	eventually(func() bool { return !active().watchesReady() })
	require.Equal(t, "192.0.2.1", address(first))
	slice.Endpoints[0].Addresses[0] = "192.0.2.2"
	require.NoError(t, api.Update(ctx, slice))
	offline.Store(false)
	eventually(func() bool {
		return active().watchesReady() && address(first) == "192.0.2.2" && address(second) == "192.0.2.2"
	})
	// Removing the matching label withdraws the cluster on both replicas.
	secret.Labels = nil
	require.NoError(t, api.Update(ctx, secret))
	withdrawn := func() bool { return address(first) == "" && address(second) == "" }
	eventually(withdrawn)
	// Re-selection and deletion are also delivered without a manual refresh.
	secret.Labels = selector.MatchLabels
	require.NoError(t, api.Update(ctx, secret))
	eventually(func() bool { return address(first) == "192.0.2.2" && address(second) == "192.0.2.2" })
	require.NoError(t, api.Delete(ctx, secret))
	eventually(withdrawn)
}
