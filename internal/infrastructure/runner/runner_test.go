// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"errors"
	"os"
	"testing"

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
	created   []types.NamespacedName
	deleted   []string
	createErr error
	deleteErr error
	instances []scope.Instance
	listErr   error
	listCalls int
	// ops records the create and delete calls in order.
	ops []string
}

func (f *fakeManager) Close() error                                              { return nil }
func (f *fakeManager) CreateOrUpdateProxyInfra(context.Context, *ir.Infra) error { return nil }
func (f *fakeManager) DeleteProxyInfra(context.Context, *ir.Infra) error         { return nil }
func (f *fakeManager) CreateOrUpdateRateLimitInfra(context.Context) error        { return nil }
func (f *fakeManager) DeleteRateLimitInfra(context.Context) error                { return nil }

func (f *fakeManager) CreateOrUpdateDedicatedRateLimitInfra(_ context.Context, rl *ir.RateLimitInfra) error {
	f.created = append(f.created, types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName})
	f.ops = append(f.ops, "create")
	return f.createErr
}

func (f *fakeManager) DeleteDedicatedRateLimitInfra(_ context.Context, gw types.NamespacedName, ns string) error {
	f.deleted = append(f.deleted, ns+"|"+gw.String())
	f.ops = append(f.ops, "delete")
	return f.deleteErr
}

func (f *fakeManager) ListDedicatedRateLimitInfra(context.Context) ([]scope.Instance, error) {
	f.listCalls++
	return append([]scope.Instance(nil), f.instances...), f.listErr
}

func newTestRunner(mgr *fakeManager) *Runner {
	return &Runner{
		Config: Config{Server: config.Server{
			EnvoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				Provider:      &egv1a1.EnvoyGatewayProvider{Type: egv1a1.ProviderTypeCustom},
				ExtensionAPIs: &egv1a1.ExtensionAPISettings{EnableDedicatedRateLimit: true},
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

func TestDedicatedRateLimitDisabledPreservesExistingServices(t *testing.T) {
	ctx := t.Context()
	gateway := types.NamespacedName{Namespace: "team-a", Name: "gw"}
	mgr := &fakeManager{instances: []scope.Instance{{Gateway: gateway, Namespace: "envoy-gateway-system", GatewayExists: true}}}
	r := newTestRunner(mgr)
	r.EnvoyGateway.ExtensionAPIs.EnableDedicatedRateLimit = false
	r.seedDedicatedRateLimitInfra(ctx)
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, gateway.String(), noRateLimit()))
	require.NoError(t, r.deleteDedicatedRateLimitInfra(ctx, gateway.String(), infraWithRateLimit(gateway.Name, "envoy-gateway-system")))
	require.Zero(t, mgr.listCalls)
	require.Empty(t, mgr.ops)
}

func TestDedicatedRateLimitLifecycle(t *testing.T) {
	ctx := t.Context()
	mgr := &fakeManager{}
	r := newTestRunner(mgr)

	// Infra without a dedicated RLS never deletes anything.
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/gw-a", noRateLimit()))
	require.Empty(t, mgr.deleted)

	// Provision, then drop rateLimit: the recorded RLS is removed once.
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/gw-a", infraWithRateLimit("gw-a", "team-a")))
	require.Equal(t, []types.NamespacedName{{Namespace: "team-a", Name: "gw-a"}}, mgr.created)
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/gw-a", noRateLimit()))
	require.Equal(t, []string{"team-a|team-a/gw-a"}, mgr.deleted)
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/gw-a", noRateLimit()))
	require.Len(t, mgr.deleted, 1)

	// Gateway deletion removes the recorded RLS, and only that one.
	mgr.deleted = nil
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/gw-a", infraWithRateLimit("gw-a", "team-a")))
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/gw-b", infraWithRateLimit("gw-b", "team-a")))
	require.NoError(t, r.deleteDedicatedRateLimitInfra(ctx, "team-a/gw-a", nil))
	require.Equal(t, []string{"team-a|team-a/gw-a"}, mgr.deleted)
	require.Contains(t, r.dedicated, "team-a/gw-b")
	require.NotContains(t, r.dedicated, "team-a/gw-a")

	// An unrecorded deletion falls back to the last value of the InfraIR.
	mgr.deleted = nil
	require.NoError(t, r.deleteDedicatedRateLimitInfra(ctx, "team-a/gw-c", infraWithRateLimit("gw-c", "envoy-gateway-system")))
	require.Equal(t, []string{"envoy-gateway-system|team-a/gw-c"}, mgr.deleted)

	// A deleted InfraIR without a dedicated RLS deletes nothing.
	mgr.deleted = nil
	require.NoError(t, r.deleteDedicatedRateLimitInfra(ctx, "team-a/gw-d", noRateLimit()))
	require.Empty(t, mgr.deleted)

	// A namespace change removes the previous placement before provisioning the new one.
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/gw-b", infraWithRateLimit("gw-b", "envoy-gateway-system")))
	require.Equal(t, []string{"team-a|team-a/gw-b"}, mgr.deleted)
}

func TestDedicatedRateLimitMoveWithFailedCleanup(t *testing.T) {
	ctx := t.Context()
	cleanupErr := errors.New("deletion forbidden in the old namespace")
	mgr := &fakeManager{deleteErr: cleanupErr}
	r := newTestRunner(mgr)
	const key = "team-a/gw"
	old := infraWithRateLimit("gw", "team-a")
	desired := infraWithRateLimit("gw", "envoy-gateway-system")
	r.dedicated = map[string][]dedicatedRateLimitRef{key: {dedicatedRateLimitRefOf(old.RateLimit)}}

	// The new placement is provisioned anyway, and the old one stays recorded.
	require.ErrorIs(t, r.reconcileDedicatedRateLimitInfra(ctx, key, desired), cleanupErr)
	require.Equal(t, []string{"delete", "create"}, mgr.ops)
	require.Equal(t, []dedicatedRateLimitRef{dedicatedRateLimitRefOf(old.RateLimit), dedicatedRateLimitRefOf(desired.RateLimit)}, r.dedicated[key])
}

// TestDedicatedRateLimitFailedRemoval checks that a removal that fails is tried again on the
// next update of the key, and only then.
func TestDedicatedRateLimitFailedRemoval(t *testing.T) {
	ctx := t.Context()
	mgr := &fakeManager{}
	r := newTestRunner(mgr)
	const key = "team-a/gw"
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, key, infraWithRateLimit("gw", "team-a")))

	mgr.deleteErr = errors.New("temporary failure")
	require.Error(t, r.reconcileDedicatedRateLimitInfra(ctx, key, noRateLimit()))
	require.Contains(t, r.dedicated, key)

	mgr.deleteErr = nil
	require.NoError(t, r.deleteDedicatedRateLimitInfra(ctx, key, noRateLimit()))
	require.Equal(t, []string{"create", "delete", "delete"}, mgr.ops)
	require.Empty(t, r.dedicated)
}

// TestDedicatedRateLimitSeed covers a restart: dedicated RLS provisioned before it are recorded
// again, and removed when their Gateway is gone or no longer sets rateLimit.
func TestDedicatedRateLimitSeed(t *testing.T) {
	ctx := t.Context()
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

	r.seedDedicatedRateLimitInfra(ctx)
	// The RLS of the deleted Gateway is removed right away: no update will ever come for it.
	require.Equal(t, []string{ns + "|team-a/deleted"}, mgr.deleted)
	require.NotContains(t, r.dedicated, "team-a/deleted")

	mgr.deleted = nil
	// The Gateway that still sets rateLimit keeps its RLS.
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/kept", infraWithRateLimit("kept", ns)))
	require.Empty(t, mgr.deleted)
	// The Gateway that dropped rateLimit loses it.
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/dropped", noRateLimit()))
	require.Equal(t, []string{ns + "|team-a/dropped"}, mgr.deleted)
	// Only the current placement is kept.
	mgr.deleted = nil
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, "team-a/moved", infraWithRateLimit("moved", "team-a")))
	require.Equal(t, []string{ns + "|team-a/moved"}, mgr.deleted)
	require.Equal(t, []dedicatedRateLimitRef{{gateway: gw("moved"), namespace: "team-a"}}, r.dedicated["team-a/moved"])
}

// TestDedicatedRateLimitSeedListFailure checks that a failed listing is logged, not retried, and
// that what was listed is still recorded.
func TestDedicatedRateLimitSeedListFailure(t *testing.T) {
	ctx := t.Context()
	gateway := types.NamespacedName{Namespace: "team-a", Name: "gw"}
	mgr := &fakeManager{
		instances: []scope.Instance{{Gateway: gateway, Namespace: "team-a", GatewayExists: true}},
		listErr:   errors.New("list unavailable"),
	}
	r := newTestRunner(mgr)
	r.seedDedicatedRateLimitInfra(ctx)
	require.Equal(t, 1, mgr.listCalls)
	require.Equal(t, []dedicatedRateLimitRef{{gateway: gateway, namespace: "team-a"}}, r.dedicated["team-a/gw"])
}

func TestDedicatedRemovalWithoutListeners(t *testing.T) {
	ctx := t.Context()
	mgr := &fakeManager{createErr: errors.New("temporary failure")}
	r := newTestRunner(mgr)
	const key = "team-a/gw"
	require.Error(t, r.reconcileDedicatedRateLimitInfra(ctx, key, infraWithRateLimit("gw", "team-a")))
	sub := make(chan watchable.Snapshot[string, *message.InfraIRWithContext], 1)
	sub <- watchable.Snapshot[string, *message.InfraIRWithContext]{State: map[string]*message.InfraIRWithContext{
		key: {Infra: noRateLimit()},
	}}
	close(sub)
	r.updateProxyInfraFromSubscription(ctx, sub)
	require.Equal(t, []string{"team-a|team-a/gw"}, mgr.deleted)
	require.Empty(t, r.dedicated)
}

// TestDedicatedRateLimitKeptForRejectedGateway checks that an update of a Gateway that is not
// accepted, and whose dedicated rate limit service could not be resolved, leaves it in place,
// while deleting the Gateway still removes it.
func TestDedicatedRateLimitKeptForRejectedGateway(t *testing.T) {
	ctx := t.Context()
	mgr := &fakeManager{}
	r := newTestRunner(mgr)
	const key = "team-a/gw"
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, key, infraWithRateLimit("gw", "team-a")))

	rejected := noRateLimit()
	rejected.KeepRateLimit = true
	require.NoError(t, r.reconcileDedicatedRateLimitInfra(ctx, key, rejected))
	require.Equal(t, []string{"create"}, mgr.ops)
	require.Contains(t, r.dedicated, key)

	require.NoError(t, r.deleteDedicatedRateLimitInfra(ctx, key, rejected))
	require.Equal(t, []string{"create", "delete"}, mgr.ops)
}
