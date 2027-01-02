//go:build integration

// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/provider/kubernetes/test"
)

func TestProbesAcrossProviderReload(t *testing.T) {
	env, adminConfig, err := startEnv()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.Provider.Kubernetes.TopologyInjector = &egv1a1.EnvoyGatewayTopologyInjector{Disable: new(true)}
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EndpointFastPath}}
	close(cfg.RunnersReady) // The other Envoy Gateway runners are outside this provider test.

	// The loader copies Server for each generation. startRunners replaces the
	// generation's channels while keeping the process-wide state.
	next := *cfg
	next.Elected = make(chan struct{})
	next.ProviderReady = make(chan struct{})
	next.RunnersReady = make(chan struct{})
	close(next.RunnersReady)

	ctx := t.Context()
	admin, err := client.New(adminConfig, client.Options{Scheme: envoygateway.GetScheme()})
	require.NoError(t, err)
	require.NoError(t, admin.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: cfg.ControllerNamespace}}))

	const userName = "probe-test"
	user, err := env.AddUser(envtest.User{Name: userName}, adminConfig)
	require.NoError(t, err)
	kube, err := kubernetes.NewForConfig(adminConfig)
	require.NoError(t, err)
	gatewayResources, err := kube.Discovery().ServerResourcesForGroupVersion(gwapiv1.GroupVersion.String())
	require.NoError(t, err)

	// Allow all resources used by the provider except GatewayClass. Its informer is
	// registered by the controller watches, with no indexer to register it early.
	gatewayGroup := gwapiv1.GroupVersion.Group
	role := &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: userName},
		Rules: []rbacv1.PolicyRule{{
			APIGroups: []string{"", "apps", "autoscaling", "policy", "coordination.k8s.io", "discovery.k8s.io", "certificates.k8s.io", "events.k8s.io", "gateway.envoyproxy.io", "multicluster.x-k8s.io"},
			Resources: []string{"*"}, Verbs: []string{"*"},
		}, {
			APIGroups: []string{gatewayGroup}, Resources: []string{"referencegrants"}, Verbs: []string{"*"},
		}},
	}
	for _, resource := range gatewayResources.APIResources {
		if resource.Name != "gatewayclasses" {
			role.Rules = append(role.Rules, rbacv1.PolicyRule{
				APIGroups: []string{gatewayGroup}, Resources: []string{resource.Name}, Verbs: []string{"*"},
			})
		}
	}
	require.NoError(t, admin.Create(ctx, role))
	require.NoError(t, admin.Create(ctx, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: userName},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: userName},
		Subjects:   []rbacv1.Subject{{Kind: rbacv1.UserKind, Name: userName, APIGroup: rbacv1.GroupName}},
	}))

	restricted, err := client.New(user.Config(), client.Options{Scheme: envoygateway.GetScheme()})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		return restricted.List(ctx, &gwapiv1.GatewayList{}) == nil
	}, defaultWait, defaultTick)
	require.True(t, apierrors.IsForbidden(restricted.List(ctx, &gwapiv1.GatewayClassList{})))

	lease := &coordinationv1.Lease{
		ObjectMeta: metav1.ObjectMeta{Name: leaderElectionID, Namespace: cfg.ControllerNamespace},
		Spec: coordinationv1.LeaseSpec{
			HolderIdentity:       new("old-replica"),
			LeaseDurationSeconds: new(int32(300)),
			RenewTime:            &metav1.MicroTime{Time: time.Now()},
		},
	}
	require.NoError(t, admin.Create(ctx, lease))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	probeAddress := listener.Addr().String()
	previousAddress := healthProbeBindAddress
	healthProbeBindAddress = probeAddress
	t.Cleanup(func() { healthProbeBindAddress = previousAddress })
	require.NoError(t, listener.Close())

	var watchDenied atomic.Bool
	providerConfig := rest.CopyConfig(user.Config())
	providerConfig.Wrap(func(transport http.RoundTripper) http.RoundTripper {
		return probeTestTransport(func(req *http.Request) (*http.Response, error) {
			resp, err := transport.RoundTrip(req)
			if err == nil && resp.StatusCode == http.StatusForbidden &&
				req.URL.Path == "/apis/"+gwapiv1.GroupVersion.String()+"/gatewayclasses" {
				watchDenied.Store(true)
			}
			return resp, err
		})
	})
	_, provider, err := newProviderWithMetricsServerDisabled(t, providerConfig, cfg)
	require.NoError(t, err)
	providerCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- provider.Start(providerCtx) }()
	firstStopped := false
	t.Cleanup(func() {
		if firstStopped {
			return
		}
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Error("provider did not stop")
		}
	})

	probeClient := &http.Client{Timeout: 2 * time.Second}
	t.Cleanup(probeClient.CloseIdleConnections)
	probe := func(path string) int {
		resp, err := probeClient.Get("http://" + probeAddress + path)
		if err != nil {
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	var healthStatus int
	require.Eventually(t, func() bool {
		healthStatus = probe("/healthz")
		return healthStatus != 0
	}, defaultWait, defaultTick)
	require.Equal(t, http.StatusInternalServerError, healthStatus, "startup probe passed with a required watch forbidden")
	require.Eventually(t, watchDenied.Load, defaultWait, defaultTick, "the provider should start its watches before acquiring the lease")
	require.Equal(t, http.StatusInternalServerError, probe("/healthz"))
	require.Equal(t, http.StatusInternalServerError, probe("/readyz"))

	role.Rules = append(role.Rules, rbacv1.PolicyRule{
		APIGroups: []string{gatewayGroup}, Resources: []string{"gatewayclasses"}, Verbs: []string{"*"},
	})
	require.NoError(t, admin.Update(ctx, role))
	require.Eventually(t, func() bool {
		return probe("/healthz") == http.StatusOK && probe("/readyz") == http.StatusOK
	}, defaultWait, 100*time.Millisecond, "a healthy replica should pass probes while waiting for leadership")
	require.NoError(t, admin.Get(ctx, client.ObjectKeyFromObject(lease), lease))
	require.Equal(t, "old-replica", *lease.Spec.HolderIdentity)

	gatewayClass := test.GetGatewayClass("probe-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, admin.Create(ctx, gatewayClass))
	require.NoError(t, admin.Delete(ctx, lease))
	requireGatewayClassAccepted(t, admin, gatewayClass)

	cancel()
	select {
	case err := <-done:
		firstStopped = true
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("first provider did not stop")
	}

	// Model an in-process reload by replacing the provider on the same address.
	// Delay a real, authorized Kubernetes watch in the second generation.
	release := make(chan struct{})
	var blocked atomic.Bool
	delayedConfig := rest.CopyConfig(user.Config())
	delayedConfig.Wrap(func(transport http.RoundTripper) http.RoundTripper {
		return probeTestTransport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/apis/"+gwapiv1.GroupVersion.String()+"/gatewayclasses" {
				blocked.Store(true)
				select {
				case <-release:
				case <-req.Context().Done():
					return nil, req.Context().Err()
				}
			}
			return transport.RoundTrip(req)
		})
	})
	_, reloaded, err := newProviderWithMetricsServerDisabled(t, delayedConfig, &next)
	require.NoError(t, err)
	reloadCtx, stopReload := context.WithCancel(ctx)
	reloadDone := make(chan error, 1)
	go func() { reloadDone <- reloaded.Start(reloadCtx) }()
	t.Cleanup(func() {
		stopReload()
		select {
		case err := <-reloadDone:
			require.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Error("reloaded provider did not stop")
		}
	})
	require.Eventually(t, blocked.Load, defaultWait, defaultTick)
	require.Equal(t, http.StatusOK, probe("/healthz"), "reload should not fail liveness after initial startup")
	require.Equal(t, http.StatusInternalServerError, probe("/readyz"))
	close(release)
	require.Eventually(t, func() bool {
		return probe("/healthz") == http.StatusOK && probe("/readyz") == http.StatusOK
	}, defaultWait, 100*time.Millisecond)
}

type probeTestTransport func(*http.Request) (*http.Response, error)

func (f probeTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
