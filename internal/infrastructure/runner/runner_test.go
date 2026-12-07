// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/telepresenceio/watchable"
	"k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
)

// fakeManager records the dedicated rate limit calls.
type fakeManager struct {
	mu        sync.Mutex
	created   []types.NamespacedName
	deleted   []string
	createErr error
	deleteErr error
	instances []scope.Instance
	listErr   error
	listCalls int
	// ops records the create and delete calls in order.
	ops []string
	// onCreate, if set, is called before each create, without holding mu.
	onCreate func(call int)
}

func (f *fakeManager) Close() error                                              { return nil }
func (f *fakeManager) CreateOrUpdateProxyInfra(context.Context, *ir.Infra) error { return nil }
func (f *fakeManager) DeleteProxyInfra(context.Context, *ir.Infra) error         { return nil }
func (f *fakeManager) CreateOrUpdateRateLimitInfra(context.Context) error        { return nil }
func (f *fakeManager) DeleteRateLimitInfra(context.Context) error                { return nil }

func (f *fakeManager) CreateOrUpdateDedicatedRateLimitInfra(_ context.Context, rl *ir.RateLimitInfra) error {
	f.mu.Lock()
	call, onCreate := len(f.created), f.onCreate
	f.mu.Unlock()
	if onCreate != nil {
		onCreate(call)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName})
	f.ops = append(f.ops, "create")
	return f.createErr
}

func (f *fakeManager) DeleteDedicatedRateLimitInfra(_ context.Context, gw types.NamespacedName, ns string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, ns+"|"+gw.String())
	f.ops = append(f.ops, "delete")
	return f.deleteErr
}

func (f *fakeManager) ListDedicatedRateLimitInfra(context.Context) ([]scope.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	return append([]scope.Instance(nil), f.instances...), f.listErr
}

func (f *fakeManager) calls() ([]types.NamespacedName, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]types.NamespacedName(nil), f.created...), append([]string(nil), f.deleted...)
}

func newTestRunner(mgr *fakeManager) *Runner {
	return &Runner{
		Config: Config{Server: config.Server{
			EnvoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				Provider: &egv1a1.EnvoyGatewayProvider{Type: egv1a1.ProviderTypeCustom},
			}},
			Logger: logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		}},
		mgr: mgr,
	}
}

func infraWithRateLimit(gwName, ns string) *ir.Infra {
	return &ir.Infra{
		Proxy: &ir.ProxyInfra{},
		RateLimit: &ir.RateLimitInfra{
			GatewayNamespace: "team-a",
			GatewayName:      gwName,
			Namespace:        ns,
		},
	}
}

func noRateLimit() *ir.Infra { return &ir.Infra{Proxy: &ir.ProxyInfra{}} }

func TestDedicatedRateLimitLifecycle(t *testing.T) {
	ctx := context.Background()
	mgr := &fakeManager{}
	r := newTestRunner(mgr)

	// Infra without a dedicated RLS never deletes anything.
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw-a", noRateLimit()))
	require.Empty(t, mgr.deleted)

	// Provision, then drop rateLimit: the tracked RLS is removed once.
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw-a", infraWithRateLimit("gw-a", "team-a")))
	require.Equal(t, []types.NamespacedName{{Namespace: "team-a", Name: "gw-a"}}, mgr.created)
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw-a", noRateLimit()))
	require.Equal(t, []string{"team-a|team-a/gw-a"}, mgr.deleted)
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw-a", noRateLimit()))
	require.Len(t, mgr.deleted, 1)

	// Gateway deletion removes the tracked RLS, and only that one.
	mgr.deleted = nil
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw-a", infraWithRateLimit("gw-a", "team-a")))
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw-b", infraWithRateLimit("gw-b", "team-a")))
	require.NoError(t, r.handleDedicatedRateLimitDelete(ctx, "team-a/gw-a", nil))
	require.Equal(t, []string{"team-a|team-a/gw-a"}, mgr.deleted)
	require.Contains(t, r.dedicated, "team-a/gw-b")
	require.NotContains(t, r.dedicated, "team-a/gw-a")

	// An untracked deletion falls back to the last value of the InfraIR.
	mgr.deleted = nil
	require.NoError(t, r.handleDedicatedRateLimitDelete(ctx, "team-a/gw-c", infraWithRateLimit("gw-c", "envoy-gateway-system")))
	require.Equal(t, []string{"envoy-gateway-system|team-a/gw-c"}, mgr.deleted)

	// A deleted InfraIR without a dedicated RLS deletes nothing.
	mgr.deleted = nil
	require.NoError(t, r.handleDedicatedRateLimitDelete(ctx, "team-a/gw-d", noRateLimit()))
	require.Empty(t, mgr.deleted)

	// A namespace change removes the previous placement before provisioning the new one.
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw-b", infraWithRateLimit("gw-b", "envoy-gateway-system")))
	require.Equal(t, []string{"team-a|team-a/gw-b"}, mgr.deleted)
}

// TestDedicatedRateLimitRecovery covers a restart: dedicated RLS provisioned before it are
// tracked again, and removed when their Gateway is gone or no longer sets rateLimit.
func TestDedicatedRateLimitRecovery(t *testing.T) {
	ctx := context.Background()
	const ns = "envoy-gateway-system"
	gw := func(name string) types.NamespacedName { return types.NamespacedName{Namespace: "team-a", Name: name} }
	mgr := &fakeManager{instances: []scope.Instance{
		{Gateway: gw("kept"), Namespace: ns, GatewayExists: true},
		{Gateway: gw("dropped"), Namespace: ns, GatewayExists: true},
		{Gateway: gw("deleted"), Namespace: ns, GatewayExists: false},
		// A leftover from before the deployment mode changed.
		{Gateway: gw("moved"), Namespace: ns, GatewayExists: true},
		{Gateway: gw("moved"), Namespace: "team-a", GatewayExists: true},
	}}
	r := newTestRunner(mgr)

	r.recoverDedicatedRateLimitInfra(ctx)
	// The RLS of the deleted Gateway is removed right away: no update will ever come for it.
	require.Equal(t, []string{ns + "|team-a/deleted"}, mgr.deleted)
	require.NotContains(t, r.dedicated, "team-a/deleted")

	mgr.deleted = nil
	// The Gateway that still sets rateLimit keeps its RLS.
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/kept", infraWithRateLimit("kept", ns)))
	require.Empty(t, mgr.deleted)
	// The Gateway that dropped rateLimit (or whose feature was disabled) loses it.
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/dropped", noRateLimit()))
	require.Equal(t, []string{ns + "|team-a/dropped"}, mgr.deleted)
	// Only the current placement is kept.
	mgr.deleted = nil
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/moved", infraWithRateLimit("moved", "team-a")))
	require.Equal(t, []string{ns + "|team-a/moved"}, mgr.deleted)
	require.Equal(t, []dedicatedRateLimitRef{{gateway: gw("moved"), namespace: "team-a"}}, r.dedicated["team-a/moved"])
}

// TestDedicatedRateLimitStaleRetry checks that a retry already provisioning an older value when
// a newer update arrives is never applied after that update, and schedules no further retry.
func TestDedicatedRateLimitStaleRetry(t *testing.T) {
	interval := dedicatedRetryInterval
	dedicatedRetryInterval = time.Millisecond
	t.Cleanup(func() { dedicatedRetryInterval = interval })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	retrying, release := make(chan struct{}), make(chan struct{})
	mgr := &fakeManager{createErr: errors.New("forbidden")}
	mgr.onCreate = func(call int) {
		// Block the first retry while it provisions.
		if call == 1 {
			close(retrying)
			<-release
		}
	}
	r := newTestRunner(mgr)

	require.Error(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw", infraWithRateLimit("gw", "team-a")))
	<-retrying

	// The Gateway is deleted while the retry provisions: its deletion waits for the retry.
	deleted := make(chan error, 1)
	go func() { deleted <- r.handleDedicatedRateLimitDelete(ctx, "team-a/gw", nil) }()
	select {
	case err := <-deleted:
		t.Fatalf("the deletion must not run while the retry of an older value provisions (returned %v)", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-deleted)

	// Give a further retry, which the deletion cancelled, the time to fire.
	time.Sleep(50 * time.Millisecond)
	mgr.mu.Lock()
	ops := append([]string(nil), mgr.ops...)
	mgr.mu.Unlock()
	require.Equal(t, []string{"create", "create", "delete"}, ops, "the deletion must be applied last")
	r.dedicatedMu.Lock()
	defer r.dedicatedMu.Unlock()
	require.Empty(t, r.dedicatedRetries)
	require.Empty(t, r.dedicated)
}

// TestDedicatedRateLimitRetry checks that a failed provisioning is retried until it succeeds.
func TestDedicatedRateLimitRetry(t *testing.T) {
	interval := dedicatedRetryInterval
	dedicatedRetryInterval = time.Millisecond
	t.Cleanup(func() { dedicatedRetryInterval = interval })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := &fakeManager{createErr: errors.New("forbidden")}
	r := newTestRunner(mgr)

	require.Error(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/gw", infraWithRateLimit("gw", "team-a")))
	require.Eventually(t, func() bool {
		created, _ := mgr.calls()
		return len(created) >= 3
	}, time.Second, time.Millisecond)

	mgr.mu.Lock()
	mgr.createErr = nil
	mgr.mu.Unlock()
	require.Eventually(t, func() bool {
		r.dedicatedMu.Lock()
		defer r.dedicatedMu.Unlock()
		return len(r.dedicatedRetries) == 0
	}, time.Second, time.Millisecond)
}

func TestDedicatedRemovalRetry(t *testing.T) {
	interval := dedicatedRetryInterval
	dedicatedRetryInterval = time.Millisecond
	t.Cleanup(func() { dedicatedRetryInterval = interval })
	for _, action := range []string{"removed", "deleted", "orphan"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mgr := &fakeManager{deleteErr: errors.New("temporary failure")}
			r := newTestRunner(mgr)
			const key = "team-a/gw"
			infra := infraWithRateLimit("gw", "team-a")
			switch action {
			case "removed":
				require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, key, infra))
				require.Error(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, key, noRateLimit()))
			case "deleted":
				// Exercise fallback tracking on a deletion without an earlier update.
				require.Error(t, r.handleDedicatedRateLimitDelete(ctx, key, infra))
			case "orphan":
				mgr.instances = []scope.Instance{{Gateway: types.NamespacedName{Namespace: "team-a", Name: "gw"}, Namespace: "team-a"}}
				r.recoverDedicatedRateLimitInfra(ctx)
			}
			require.Eventually(t, func() bool {
				_, deleted := mgr.calls()
				return len(deleted) >= 2
			}, time.Second, time.Millisecond)
			mgr.mu.Lock()
			mgr.deleteErr = nil
			mgr.mu.Unlock()
			require.Eventually(t, func() bool {
				r.dedicatedMu.Lock()
				defer r.dedicatedMu.Unlock()
				return len(r.dedicated) == 0 && len(r.dedicatedRetries) == 0
			}, time.Second, time.Millisecond)
		})
	}
}

func TestDedicatedRemovalWithoutListeners(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr := &fakeManager{createErr: errors.New("temporary failure")}
	r := newTestRunner(mgr)
	const key = "team-a/gw"
	require.Error(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, key, infraWithRateLimit("gw", "team-a")))
	sub := make(chan watchable.Snapshot[string, *message.InfraIRWithContext], 1)
	sub <- watchable.Snapshot[string, *message.InfraIRWithContext]{State: map[string]*message.InfraIRWithContext{
		key: {Infra: noRateLimit()},
	}}
	close(sub)
	r.updateProxyInfraFromSubscription(ctx, sub)
	require.Equal(t, []string{"team-a|team-a/gw"}, mgr.deleted)
	require.Empty(t, r.dedicated)
	require.Empty(t, r.dedicatedRetries)
}

func TestDedicatedRecoveryRetriesWithCurrentDesiredState(t *testing.T) {
	interval := dedicatedRetryInterval
	dedicatedRetryInterval = time.Millisecond
	t.Cleanup(func() { dedicatedRetryInterval = interval })
	ctx, cancel := context.WithCancel(context.Background())
	mgr := &fakeManager{listErr: errors.New("temporary list failure")}
	r := newTestRunner(mgr)
	t.Cleanup(func() { cancel(); r.done.Wait() })
	r.recoverDedicatedRateLimitInfra(ctx)

	// These updates arrive after failed discovery, before the old resources are found.
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/removed", noRateLimit()))
	require.NoError(t, r.handleDedicatedRateLimitDelete(ctx, "team-a/deleted", nil))
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/kept", infraWithRateLimit("kept", "team-a")))
	require.NoError(t, r.handleDedicatedRateLimitUpdate(ctx, ctx, "team-a/moved", infraWithRateLimit("moved", "team-a")))

	mgr.mu.Lock()
	for _, name := range []string{"removed", "deleted", "kept", "moved", "orphan"} {
		ns := "team-a"
		if name == "moved" {
			ns = "old-namespace"
		}
		mgr.instances = append(mgr.instances, scope.Instance{
			Gateway: types.NamespacedName{Namespace: "team-a", Name: name}, Namespace: ns,
			// A current desired value must win even if discovery reports an absent Gateway.
			GatewayExists: name != "orphan" && name != "kept",
		})
	}
	mgr.listErr = nil
	mgr.mu.Unlock()

	require.Eventually(t, func() bool {
		r.dedicatedMu.Lock()
		defer r.dedicatedMu.Unlock()
		return r.dedicatedRecoveryDesired == nil
	}, time.Second, time.Millisecond)
	r.done.Wait()
	_, deleted := mgr.calls()
	require.ElementsMatch(t, []string{
		"team-a|team-a/removed", "team-a|team-a/deleted", "old-namespace|team-a/moved", "team-a|team-a/orphan",
	}, deleted)
	mgr.mu.Lock()
	require.GreaterOrEqual(t, mgr.listCalls, 2)
	mgr.mu.Unlock()
}

func TestDedicatedRecoveryRetryStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	mgr := &fakeManager{listErr: errors.New("list unavailable")}
	r := newTestRunner(mgr)
	r.recoverDedicatedRateLimitInfra(ctx)
	cancel()
	done := make(chan struct{})
	go func() { r.done.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("discovery did not stop on cancellation")
	}
}
