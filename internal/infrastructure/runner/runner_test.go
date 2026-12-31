// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
)

// retryWithin bounds, in the bubble's virtual time, how long a failed
// CreateOrUpdateProxyInfra call may wait before it is retried.
const retryWithin = time.Minute

// waitWithin bounds, in real time, how long the tests that run outside a
// synctest bubble wait for a retry to start or for an update to be applied.
const waitWithin = 10 * time.Second

// webhookErr is the error reported in
// https://github.com/envoyproxy/gateway/issues/10000, wrapped as
// kubernetes.Infra wraps the errors of the resources it applies.
var webhookErr = wrapApplyErr(kerrors.NewInternalError(errors.New(`failed calling webhook "mservice.elbv2.k8s.aws": ` +
	`tls: failed to verify certificate: x509: certificate signed by unknown authority`)))

func wrapApplyErr(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("failed to create or update service envoy-gateway-system/envoy-default-eg: %w", err)
}

// fakeManager is an infrastructure.Manager that records every
// CreateOrUpdateProxyInfra and DeleteProxyInfra call. The nth
// CreateOrUpdateProxyInfra call returns createErr(ctx, infra, n) if createErr
// is set, and otherwise the first calls fail with createErrs in turn. It also
// records how many calls run at once, in all and per proxy.
type fakeManager struct {
	createErr func(ctx context.Context, infra *ir.Infra, n int) error

	mu          sync.Mutex
	createErrs  []error
	creates     []*ir.Infra
	createdAt   []time.Time
	deletes     []*ir.Infra
	inFlight    int
	maxInFlight int
	keyInFlight map[string]int
	maxPerKey   int
}

// enter records the start of a proxy infra call for infra, and the func it
// returns records its end.
func (m *fakeManager) enter(infra *ir.Infra) func() {
	var name string
	if infra != nil && infra.Proxy != nil {
		name = infra.Proxy.Name
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.keyInFlight == nil {
		m.keyInFlight = make(map[string]int)
	}
	m.inFlight++
	m.maxInFlight = max(m.maxInFlight, m.inFlight)
	m.keyInFlight[name]++
	m.maxPerKey = max(m.maxPerKey, m.keyInFlight[name])
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.inFlight--
		m.keyInFlight[name]--
	}
}

func (m *fakeManager) CreateOrUpdateProxyInfra(ctx context.Context, infra *ir.Infra) error {
	exit := m.enter(infra)
	defer exit()

	m.mu.Lock()
	n := len(m.creates)
	m.creates = append(m.creates, infra)
	m.createdAt = append(m.createdAt, time.Now())
	var err error
	if len(m.createErrs) > 0 {
		err, m.createErrs = m.createErrs[0], m.createErrs[1:]
	}
	m.mu.Unlock()

	if m.createErr != nil {
		return m.createErr(ctx, infra, n)
	}
	return err
}

func (m *fakeManager) DeleteProxyInfra(_ context.Context, infra *ir.Infra) error {
	exit := m.enter(infra)
	defer exit()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletes = append(m.deletes, infra)
	return nil
}

func (m *fakeManager) CreateOrUpdateRateLimitInfra(context.Context) error { return nil }
func (m *fakeManager) DeleteRateLimitInfra(context.Context) error         { return nil }

// Close fails if a proxy infra call is still running, as one would be if
// Runner.Close did not wait for the goroutines that make them.
func (m *fakeManager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inFlight > 0 {
		return errors.New("manager closed during a proxy infra call")
	}
	return nil
}

func (m *fakeManager) createCalls() []*ir.Infra {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*ir.Infra(nil), m.creates...)
}

func (m *fakeManager) deleteCalls() []*ir.Infra {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*ir.Infra(nil), m.deletes...)
}

// createOffsets returns how long after start each CreateOrUpdateProxyInfra
// call for the proxy named name was made.
func (m *fakeManager) createOffsets(start time.Time, name string) []time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	offsets := make([]time.Duration, 0, len(m.creates))
	for i, infra := range m.creates {
		if infra.Proxy.Name == name {
			offsets = append(offsets, m.createdAt[i].Sub(start))
		}
	}
	return offsets
}

func seconds(secs ...int) []time.Duration {
	ds := make([]time.Duration, 0, len(secs))
	for _, s := range secs {
		ds = append(ds, time.Duration(s)*time.Second)
	}
	return ds
}

// startTestRunner subscribes a Runner backed by mgr to a new InfraIR map, as
// Start does once the Manager exists.
func startTestRunner(t *testing.T, mgr *fakeManager) (*Runner, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	r := New(&Config{
		Server: config.Server{
			Logger: logging.DefaultLogger(t.Output(), egv1a1.LogLevelInfo),
		},
		InfraIR: new(message.InfraIR),
	})
	setManager(t, r, mgr, cancel)
	sub := r.InfraIR.Subscribe(ctx)
	r.done.Go(func() { r.updateProxyInfraFromSubscription(ctx, sub) })
	return r, cancel
}

// setManager backs r with mgr. When the test ends, it stops r and checks that
// mgr was never called for one proxy twice at once, and at most twice at once
// in all: by the subscription handler and by retryProxyInfra.
func setManager(t *testing.T, r *Runner, mgr *fakeManager, cancel context.CancelFunc) {
	t.Helper()
	r.mgr = mgr
	t.Cleanup(func() {
		stopRunner(t, r, cancel)
		mgr.mu.Lock()
		defer mgr.mu.Unlock()
		require.LessOrEqual(t, mgr.maxPerKey, 1, "the runner applied one proxy twice at once")
		require.LessOrEqual(t, mgr.maxInFlight, 2, "the runner made more than two proxy infra calls at once")
	})
}

// stopRunner cancels the context of r and fails the test unless r.Close
// returns within a minute. Without that bound, a goroutine that never exits
// would hang the test instead of failing it, because the heartbeat of the
// retry queue keeps the bubble's clock running.
func stopRunner(t *testing.T, r *Runner, cancel context.CancelFunc) {
	t.Helper()
	cancel()
	closed := make(chan error, 1)
	go func() { closed <- r.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Minute):
		t.Error("Runner.Close did not return within a minute of its context being canceled")
	}
}

// requireNoRetry asserts that r neither holds an Infra IR to retry for key
// nor tracks failures of it, and that no key is being applied or retried. It
// must be called while r is idle, such as after synctest.Wait.
func requireNoRetry(t *testing.T, r *Runner, key string) {
	t.Helper()
	require.True(t, r.mu.TryLock(), "r.mu is held while the runner should be idle")
	defer r.mu.Unlock()
	require.NotContains(t, r.failed, key)
	require.Empty(t, r.inFlight, "a key is still marked as being applied")
	require.Empty(t, r.cancelRetry, "a retry is still marked as in flight")
	require.Zero(t, r.retries.NumRequeues(key))
}

func testInfra(name string) *ir.Infra {
	return &ir.Infra{
		Proxy: &ir.ProxyInfra{
			Name:      name,
			Namespace: "envoy-gateway-system",
			Listeners: []*ir.ProxyListener{{
				Name:  name + "/http",
				Ports: []ir.ListenerPort{{Name: "http-80", Protocol: ir.HTTPProtocolType, ServicePort: 80, ContainerPort: 10080}},
			}},
		},
	}
}

// TestCreateOrUpdateProxyInfraRetriesTransientError reproduces
// https://github.com/envoyproxy/gateway/issues/10000: a CreateOrUpdateProxyInfra
// call that fails because the API server could not call an admission webhook
// must be retried with the latest Infra IR, without waiting for the IR to change.
func TestCreateOrUpdateProxyInfraRetriesTransientError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mgr := &fakeManager{createErrs: []error{webhookErr}}
		r, _ := startTestRunner(t, mgr)

		want := testInfra("default/eg")
		r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: want})
		synctest.Wait()
		require.Len(t, mgr.createCalls(), 1)

		time.Sleep(retryWithin)
		synctest.Wait()
		calls := mgr.createCalls()
		require.Lenf(t, calls, 2, "a CreateOrUpdateProxyInfra call that failed with %q was not retried within %v", webhookErr, retryWithin)
		require.Equal(t, want, calls[1])
		// The handler's Infra IR is shared with the watchable map, which reads
		// it concurrently, so the retry must not hand the same one to the Manager.
		require.NotSame(t, calls[0], calls[1])
	})
}

// TestRetryBacksOffUntilWebhookRecovers replays the timeline of
// https://github.com/envoyproxy/gateway/issues/10000, where the webhook
// recovered 283s after the first failure. Retries back off from 1s to once a
// minute, the first one after the recovery succeeds, and none follow it. Like
// kubernetes.Infra, the Manager fills defaults into the Infra IR it is handed,
// which must not stop the retries.
func TestRetryBacksOffUntilWebhookRecovers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		mgr := &fakeManager{createErr: func(_ context.Context, infra *ir.Infra, _ int) error {
			infra.Proxy.GetProxyConfig()
			if time.Since(start) < 283*time.Second {
				return webhookErr
			}
			return nil
		}}
		r, _ := startTestRunner(t, mgr)

		r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		require.Equal(t, seconds(0, 1, 3, 7, 15, 31, 63, 123, 183, 243, 303), mgr.createOffsets(start, "default/eg"))
		requireNoRetry(t, r, "default/eg")
	})
}

// TestRetryAppliesOnlyNewestInfraIR checks that an update stored while a
// retry is pending supersedes the Infra IR that the retry holds, so an older
// Infra IR is never applied after a newer one, and that a retry of the newer
// one waits for its own backoff.
func TestRetryAppliesOnlyNewestInfraIR(t *testing.T) {
	older := testInfra("default/eg")
	newer := testInfra("default/eg")
	newer.Proxy.Listeners[0].Ports[0].ServicePort = 8080
	noListeners := testInfra("default/eg")
	noListeners.Proxy.Listeners = nil

	testCases := []struct {
		name        string
		newer       *ir.Infra
		createErrs  []error
		wantCreates []*ir.Infra
		wantOffsets []time.Duration
	}{
		{
			name:        "newer update succeeds",
			newer:       newer,
			createErrs:  []error{webhookErr},
			wantCreates: []*ir.Infra{older, newer},
			wantOffsets: []time.Duration{0, 500 * time.Millisecond},
		},
		{
			// The retry queue still holds the key for the older Infra IR, due
			// at 1s, but the newer one is retried 1s after it failed.
			name:        "newer update fails too",
			newer:       newer,
			createErrs:  []error{webhookErr, webhookErr},
			wantCreates: []*ir.Infra{older, newer, newer},
			wantOffsets: []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond},
		},
		{
			name:        "newer update has no listeners",
			newer:       noListeners,
			createErrs:  []error{webhookErr},
			wantCreates: []*ir.Infra{older},
			wantOffsets: []time.Duration{0},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				mgr := &fakeManager{createErrs: tc.createErrs}
				r, _ := startTestRunner(t, mgr)

				r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: older})
				time.Sleep(500 * time.Millisecond)
				r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: tc.newer})
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				require.Equal(t, tc.wantCreates, mgr.createCalls())
				require.Equal(t, tc.wantOffsets, mgr.createOffsets(start, "default/eg"))
				requireNoRetry(t, r, "default/eg")
			})
		})
	}
}

// TestUpdateDuringSlowRetry checks an update stored while a retry is being
// applied, when each failing call takes as long as a webhook timeout: the
// update is applied no later than when that retry returns, an older Infra IR
// is never applied after a newer one, and each retry waits for its backoff
// after the failure it retries. The retry stores the update itself, as the
// last thing it does, so that the update is stored at a known instant while
// that retry is in flight.
func TestUpdateDuringSlowRetry(t *testing.T) {
	older := testInfra("default/eg")
	newer := testInfra("default/eg")
	newer.Proxy.Listeners[0].Ports[0].ServicePort = 8080
	other := testInfra("default/b")

	testCases := []struct {
		name string
		// stored is stored at the end of the first retry of older, and its
		// first storedFails applies fail.
		stored      *ir.Infra
		storedFails int
		wantCreates []*ir.Infra
		wantOffsets map[string][]time.Duration
	}{
		{
			name:        "newer update succeeds",
			stored:      newer,
			wantCreates: []*ir.Infra{older, older, newer},
			wantOffsets: map[string][]time.Duration{"default/eg": seconds(0, 11, 21)},
		},
		{
			// The newer update restarts the backoff, so it is retried 1s after
			// it fails, before the retry of older that was due at 23s.
			name:        "newer update fails once",
			stored:      newer,
			storedFails: 1,
			wantCreates: []*ir.Infra{older, older, newer, newer},
			wantOffsets: map[string][]time.Duration{"default/eg": seconds(0, 11, 21, 22)},
		},
		{
			name:        "update of another key",
			stored:      other,
			wantCreates: []*ir.Infra{older, older, other, older, older, older, older},
			wantOffsets: map[string][]time.Duration{
				"default/eg": seconds(0, 11, 23, 27, 35, 51),
				"default/b":  seconds(21),
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				storedFails := tc.storedFails
				var r *Runner
				mgr := &fakeManager{createErr: func(_ context.Context, infra *ir.Infra, n int) error {
					switch {
					case n <= 1: // the first apply of older and its first retry
						time.Sleep(10 * time.Second)
						if n == 1 {
							r.InfraIR.Store(tc.stored.Proxy.Name, &message.InfraIRWithContext{Infra: tc.stored})
						}
						return webhookErr
					case infra.Proxy.Name != tc.stored.Proxy.Name:
						return webhookErr
					case storedFails > 0:
						storedFails--
						return webhookErr
					}
					return nil
				}}
				r, _ = startTestRunner(t, mgr)

				r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: older})
				time.Sleep(time.Minute)
				synctest.Wait()
				require.Equal(t, tc.wantCreates, mgr.createCalls())
				for name, want := range tc.wantOffsets {
					require.Equal(t, want, mgr.createOffsets(start, name), name)
				}
				requireNoRetry(t, r, tc.stored.Proxy.Name)
			})
		})
	}
}

// TestDeleteCancelsPendingRetry checks that deleting a key cancels the retry
// pending for it, so its infra is not created again after it is deleted, and
// that a key created again afterwards is retried with its new Infra IR only.
func TestDeleteCancelsPendingRetry(t *testing.T) {
	older := testInfra("default/eg")
	same := testInfra("default/eg")
	changed := testInfra("default/eg")
	changed.Proxy.Listeners[0].Ports[0].ServicePort = 8080

	testCases := []struct {
		name        string
		recreated   *ir.Infra // stored 200ms after the delete, unless nil
		wantOffsets []time.Duration
		wantCreates []*ir.Infra
	}{
		{
			name:        "deleted",
			wantOffsets: seconds(0),
			wantCreates: []*ir.Infra{older},
		},
		{
			name:        "created again with the same Infra IR",
			recreated:   same,
			wantOffsets: []time.Duration{0, 700 * time.Millisecond, 1700 * time.Millisecond},
			wantCreates: []*ir.Infra{older, same, same},
		},
		{
			name:        "created again with a changed Infra IR",
			recreated:   changed,
			wantOffsets: []time.Duration{0, 700 * time.Millisecond, 1700 * time.Millisecond},
			wantCreates: []*ir.Infra{older, changed, changed},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				mgr := &fakeManager{createErrs: []error{webhookErr, webhookErr}}
				r, _ := startTestRunner(t, mgr)

				r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: older})
				time.Sleep(500 * time.Millisecond)
				r.InfraIR.Delete("default/eg")
				if tc.recreated != nil {
					time.Sleep(200 * time.Millisecond)
					r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: tc.recreated})
				}
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				require.Equal(t, tc.wantOffsets, mgr.createOffsets(start, "default/eg"))
				require.Equal(t, tc.wantCreates, mgr.createCalls())
				require.Equal(t, []*ir.Infra{older}, mgr.deleteCalls())
				requireNoRetry(t, r, "default/eg")
			})
		})
	}
}

// TestRetryWhileHandlerAppliesOtherKey checks the retry of a key that is updated
// or deleted while the handler applies another key: the waiting update or
// delete supersedes the retry, which then applies nothing, while a store that
// leaves the Infra IR unchanged does not.
func TestRetryWhileHandlerAppliesOtherKey(t *testing.T) {
	older := testInfra("default/a")
	newer := testInfra("default/a")
	newer.Proxy.Listeners[0].Ports[0].ServicePort = 8080
	noListeners := testInfra("default/a")
	noListeners.Proxy.Listeners = nil
	same := testInfra("default/a")
	other := testInfra("default/b")
	store := func(r *Runner, infra *ir.Infra) {
		r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: infra, StoredAt: time.Now()})
	}

	testCases := []struct {
		name        string
		change      func(*Runner) // made 500ms after default/a failed, while default/b is applied until 3s
		wantOffsets []time.Duration
		wantCreates []*ir.Infra
		wantDeletes []*ir.Infra
		msg         string
	}{
		{
			name:        "updated",
			change:      func(r *Runner) { store(r, newer) },
			wantOffsets: seconds(0, 3),
			wantCreates: []*ir.Infra{older, other, newer},
			msg:         "the retry applied an Infra IR of default/a while an update of it waited for the handler",
		},
		{
			name:        "deleted",
			change:      func(r *Runner) { r.InfraIR.Delete("default/a") },
			wantOffsets: seconds(0),
			wantCreates: []*ir.Infra{older, other},
			wantDeletes: []*ir.Infra{older},
			msg:         "the retry created default/a again after its delete",
		},
		{
			name:        "updated to an Infra IR without listeners",
			change:      func(r *Runner) { store(r, noListeners) },
			wantOffsets: seconds(0),
			wantCreates: []*ir.Infra{older, other},
			msg:         "the retry applied default/a after an Infra IR without listeners was stored",
		},
		{
			name:        "updated to an Infra IR without a proxy",
			change:      func(r *Runner) { store(r, &ir.Infra{}) },
			wantOffsets: seconds(0),
			wantCreates: []*ir.Infra{older, other},
			msg:         "the retry applied default/a after an Infra IR without a proxy was stored",
		},
		{
			name:        "stored again unchanged",
			change:      func(r *Runner) { store(r, same) },
			wantOffsets: seconds(0, 1),
			wantCreates: []*ir.Infra{older, other, same},
			msg:         "default/a was not retried while the handler applied default/b",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				release := make(chan struct{})
				mgr := &fakeManager{createErr: func(ctx context.Context, infra *ir.Infra, n int) error {
					switch {
					case infra.Proxy.Name == "default/b":
						select {
						case <-release:
						case <-ctx.Done():
						}
					case n == 0:
						return webhookErr
					}
					return nil
				}}
				r, _ := startTestRunner(t, mgr)

				store(r, older)
				synctest.Wait()
				r.InfraIR.Store("default/b", &message.InfraIRWithContext{Infra: other})
				time.Sleep(500 * time.Millisecond)
				tc.change(r)
				time.Sleep(2500 * time.Millisecond)
				close(release)
				time.Sleep(time.Minute)
				synctest.Wait()
				require.Equal(t, tc.wantOffsets, mgr.createOffsets(start, "default/a"), tc.msg)
				require.Equal(t, tc.wantCreates, mgr.createCalls(), tc.msg)
				require.Equal(t, tc.wantDeletes, mgr.deleteCalls())
				requireNoRetry(t, r, "default/a")
			})
		})
	}
}

// TestRetryKeepsUpdateOrder checks that a retry applies nothing while the
// handler holds a newer Infra IR of its key: default/b and a second Infra IR of
// default/a are stored while the first one fails, so the handler takes both at
// once and applies the slow default/b first, and a third Infra IR of default/a
// is stored before the retry comes due.
func TestRetryKeepsUpdateOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		version := func(port int32) *ir.Infra {
			infra := testInfra("default/a")
			infra.Proxy.Listeners[0].Ports[0].ServicePort = port
			return infra
		}
		v1, v2, v3 := version(81), version(82), version(83)
		other := testInfra("default/b")
		release := make(chan struct{})
		mgr := &fakeManager{createErr: func(ctx context.Context, infra *ir.Infra, n int) error {
			switch {
			case infra.Proxy.Name == "default/b":
				select {
				case <-release:
				case <-ctx.Done():
				}
			case n == 0:
				time.Sleep(500 * time.Millisecond)
				return webhookErr
			}
			return nil
		}}
		r, _ := startTestRunner(t, mgr)

		r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: v1})
		time.Sleep(100 * time.Millisecond)
		r.InfraIR.Store("default/b", &message.InfraIRWithContext{Infra: other})
		r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: v2})
		time.Sleep(900 * time.Millisecond)
		r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: v3})
		time.Sleep(4 * time.Second)
		close(release)
		time.Sleep(time.Minute)
		synctest.Wait()
		for _, at := range mgr.createOffsets(start, "default/a")[1:] {
			require.GreaterOrEqualf(t, at, 5*time.Second,
				"a retry applied an Infra IR of default/a at %v while the handler held a newer one", at)
		}
		calls := mgr.createCalls()
		require.Equal(t, v3, calls[len(calls)-1], "the newest Infra IR of default/a was not applied last")
		requireNoRetry(t, r, "default/a")
	})
}

// TestFailingKeyDoesNotDelayOtherKeys checks that a key whose infra keeps
// failing is retried with capped backoff, at most once a minute, while the
// updates of other keys are applied as soon as they are stored, including at
// the instant the failing key is retried.
func TestFailingKeyDoesNotDelayOtherKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		mgr := &fakeManager{createErr: func(_ context.Context, infra *ir.Infra, _ int) error {
			if infra.Proxy.Name == "default/a" {
				return webhookErr
			}
			return nil
		}}
		r, _ := startTestRunner(t, mgr)

		r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: testInfra("default/a")})
		time.Sleep(2 * time.Second)
		r.InfraIR.Store("default/b", &message.InfraIRWithContext{Infra: testInfra("default/b")})
		time.Sleep(61 * time.Second) // default/a is retried at 63s.
		r.InfraIR.Store("default/c", &message.InfraIRWithContext{Infra: testInfra("default/c")})
		time.Sleep(10*time.Minute - 63*time.Second)
		synctest.Wait()
		require.Equal(t, seconds(2), mgr.createOffsets(start, "default/b"))
		require.Equal(t, seconds(63), mgr.createOffsets(start, "default/c"))
		require.Equal(t, seconds(0, 1, 3, 7, 15, 31, 63, 123, 183, 243, 303, 363, 423, 483, 543),
			mgr.createOffsets(start, "default/a"))
		requireNoRetry(t, r, "default/b")
		requireNoRetry(t, r, "default/c")
	})
}

// TestCancelStopsRetries checks that cancelling the runner's context stops
// retries, whether one is pending or in flight, and that Close then returns
// once nothing calls the manager. synctest fails the test if a goroutine, such
// as the retry worker or the retry queue's own, is left blocked.
func TestCancelStopsRetries(t *testing.T) {
	testCases := []struct {
		name      string
		createErr func(ctx context.Context, infra *ir.Infra, n int) error
		cancelAt  time.Duration
		wantCalls int
	}{
		{
			name: "retry pending",
			createErr: func(context.Context, *ir.Infra, int) error {
				return webhookErr
			},
			cancelAt:  500 * time.Millisecond,
			wantCalls: 1,
		},
		{
			name: "retry in flight",
			createErr: func(ctx context.Context, _ *ir.Infra, n int) error {
				if n == 0 {
					return webhookErr
				}
				<-ctx.Done()
				time.Sleep(time.Second) // the request takes a while to unwind
				return ctx.Err()
			},
			cancelAt:  2 * time.Second,
			wantCalls: 2,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mgr := &fakeManager{createErr: tc.createErr}
				r, cancel := startTestRunner(t, mgr)

				r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
				time.Sleep(tc.cancelAt)
				synctest.Wait()
				stopRunner(t, r, cancel)
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				require.Len(t, mgr.createCalls(), tc.wantCalls)
			})
		})
	}
}

// TestRetryKeySkipsCanceledContext checks that the retry worker does not apply
// a key it is handed once the runner's context is canceled, such as a key that
// comes due after the runner stopped but before the retry queue shuts down.
// It calls retryKey directly, with a context that is canceled or not.
func TestRetryKeySkipsCanceledContext(t *testing.T) {
	testCases := []struct {
		name      string
		canceled  bool
		wantCalls int
	}{
		{name: "running", wantCalls: 1},
		{name: "canceled", canceled: true, wantCalls: 0},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mgr := &fakeManager{}
			r := New(&Config{
				Server:  config.Server{Logger: logging.DefaultLogger(t.Output(), egv1a1.LogLevelInfo)},
				InfraIR: new(message.InfraIR),
			})
			r.mgr = mgr
			r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
			r.failed = map[string]*failedInfra{"default/eg": {infra: testInfra("default/eg")}}
			r.backoff = workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Second, time.Minute)
			r.retries = workqueue.NewTypedRateLimitingQueue(r.backoff)
			t.Cleanup(r.retries.ShutDown)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}

			r.retryKey(ctx, "default/eg")
			require.Len(t, mgr.createCalls(), tc.wantCalls)
		})
	}
}

// TestRetryOfKeyBeingAppliedIsQueuedAgain checks that a retry handed to the
// retry worker while the handler applies its key, such as the handler's own
// retry coming due while it reports the failure, is queued again once the
// handler is done. It calls beginKey, retryKey and endKey directly, as the
// handler and the retry worker do.
func TestRetryOfKeyBeingAppliedIsQueuedAgain(t *testing.T) {
	mgr := &fakeManager{}
	r := New(&Config{
		Server:  config.Server{Logger: logging.DefaultLogger(t.Output(), egv1a1.LogLevelInfo)},
		InfraIR: new(message.InfraIR),
	})
	r.mgr = mgr
	r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
	r.failed = map[string]*failedInfra{"default/eg": {infra: testInfra("default/eg")}}
	r.backoff = workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Second, time.Minute)
	r.retries = workqueue.NewTypedRateLimitingQueue(r.backoff)
	t.Cleanup(r.retries.ShutDown)

	r.mu.Lock()
	r.beginKey("default/eg")
	r.mu.Unlock()
	r.retryKey(t.Context(), "default/eg")
	require.Empty(t, mgr.createCalls(), "the retry applied a key that the handler was applying")

	r.endKey("default/eg")
	require.Equal(t, 1, r.retries.Len(), "the retry of default/eg was not queued again")
	key, _ := r.retries.Get()
	r.retryKey(t.Context(), key)
	r.retries.Done(key)
	require.Len(t, mgr.createCalls(), 1)
}

// TestNonRetryableErrorIsNotRetried checks that errors outside the retry
// policy keep the previous behavior: they are reported once, not retried.
func TestNonRetryableErrorIsNotRetried(t *testing.T) {
	gr := schema.GroupResource{Resource: "services"}
	testCases := []struct {
		name string
		err  error
	}{
		{"invalid", kerrors.NewInvalid(schema.GroupKind{Kind: "Service"}, "envoy-default-eg",
			field.ErrorList{field.Invalid(field.NewPath("spec", "ports"), 0, "must be greater than 0")})},
		{"webhook denial", kerrors.NewForbidden(gr, "envoy-default-eg",
			errors.New(`admission webhook "vservice.elbv2.k8s.aws" denied the request`))},
		{"plain error", errors.New("failed to render the envoy proxy service")},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				mgr := &fakeManager{createErrs: []error{wrapApplyErr(tc.err)}}
				r, _ := startTestRunner(t, mgr)

				r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				require.Len(t, mgr.createCalls(), 1)
				requireNoRetry(t, r, "default/eg")
			})
		})
	}
}

// startRunner starts a Runner through Start, with leader election enabled
// unless disableLeaderElection, and backs it with mgr. mgr replaces the
// Manager that Start creates before Start's goroutines can call it: they only
// do once Elected is closed or, without leader election, once an Infra IR is
// stored.
func startRunner(t *testing.T, mgr *fakeManager, disableLeaderElection bool) *Runner {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cfg, err := config.New(t.Output(), t.Output())
	require.NoError(t, err)
	cfg.EnvoyGateway.Provider.Kubernetes.LeaderElection.Disable = new(disableLeaderElection)
	cfg.KubernetesClient.Set(fake.NewClientBuilder().Build())
	r := New(&Config{Server: *cfg, InfraIR: new(message.InfraIR)})
	require.NoError(t, r.Start(ctx))
	setManager(t, r, mgr, cancel)
	return r
}

// TestRetriesStartOnlyAfterElected checks that, with leader election enabled,
// neither the first attempt nor its retries happen before the runner is elected.
func TestRetriesStartOnlyAfterElected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mgr := &fakeManager{createErrs: []error{webhookErr}}
		r := startRunner(t, mgr, false)

		r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		require.Empty(t, mgr.createCalls())

		close(r.Elected)
		time.Sleep(retryWithin)
		synctest.Wait()
		require.Len(t, mgr.createCalls(), 2)
	})
}

func TestIsRetryable(t *testing.T) {
	gr := schema.GroupResource{Resource: "services"}
	urlErr := func(err error) error {
		return &url.Error{Op: "Patch", URL: "https://10.96.0.1:443/api/v1/namespaces/envoy-gateway-system/services/envoy-default-eg", Err: err}
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()

	testCases := []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"no error", t.Context(), nil, false},
		{"webhook call failed", t.Context(), webhookErr, true},
		{"too many requests", t.Context(), kerrors.NewTooManyRequests("throttled", 1), true},
		{"service unavailable", t.Context(), kerrors.NewServiceUnavailable("etcd leader changed"), true},
		{"gateway timeout", t.Context(), kerrors.NewTimeoutError("request timed out", 1), true},
		{"server timeout", t.Context(), kerrors.NewServerTimeout(gr, "patch", 1), true},
		{"client deadline exceeded", t.Context(), context.DeadlineExceeded, true},
		{"inner context canceled", t.Context(), context.Canceled, false},
		{"connection refused", t.Context(), urlErr(&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}), true},
		{"connection reset", t.Context(), urlErr(&net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}), true},
		{"EOF", t.Context(), urlErr(io.EOF), true},
		{"GOAWAY", t.Context(), urlErr(errors.New("http2: server sent GOAWAY and closed the connection; LastStreamID=3, ErrCode=NO_ERROR, debug=\"\"")), true},
		{"I/O timeout", t.Context(), urlErr(os.ErrDeadlineExceeded), true},
		{"HTTP/2 connection lost", t.Context(), urlErr(errors.New("http2: client connection lost")), true},
		{"no route to host", t.Context(), urlErr(&net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}), true},
		{"invalid", t.Context(), kerrors.NewInvalid(schema.GroupKind{Kind: "Service"}, "envoy-default-eg", nil), false},
		{"forbidden", t.Context(), kerrors.NewForbidden(gr, "envoy-default-eg", errors.New("denied")), false},
		{"not found", t.Context(), kerrors.NewNotFound(gr, "envoy-default-eg"), false},
		{"conflict", t.Context(), kerrors.NewConflict(gr, "envoy-default-eg", errors.New("modified")), false},
		{"bad request", t.Context(), kerrors.NewBadRequest("bad request"), false},
		{"plain error", t.Context(), errors.New("failed to render"), false},
		{"gRPC unavailable", t.Context(), status.Error(codes.Unavailable, "remote infra provider unavailable"), false},
		{"gRPC unavailable after a reset", t.Context(), status.Error(codes.Unavailable, "error reading from server: read tcp 10.0.0.1:4321->10.0.0.2:9002: read: connection reset by peer"), false},
		{"forbidden, message quotes a reset", t.Context(), kerrors.NewForbidden(gr, "envoy-default-eg", errors.New("denied: upstream connection reset by peer")), false},
		{"runner stopping", stopped, webhookErr, false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isRetryable(tc.ctx, wrapApplyErr(tc.err)))
		})
	}
}

// TestHandlerPanicDoesNotBlockRetries checks that a panic recovered in the
// handler, here on an Infra IR without a proxy, leaves later updates and
// retries running.
func TestHandlerPanicDoesNotBlockRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var failed atomic.Bool
		mgr := &fakeManager{createErr: func(_ context.Context, infra *ir.Infra, _ int) error {
			if infra.Proxy.Name == "default/eg" && failed.CompareAndSwap(false, true) {
				return webhookErr
			}
			return nil
		}}
		r, _ := startTestRunner(t, mgr)

		r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
		r.InfraIR.Store("default/bad", &message.InfraIRWithContext{Infra: &ir.Infra{}})
		r.InfraIR.Store("default/b", &message.InfraIRWithContext{Infra: testInfra("default/b")})
		time.Sleep(time.Minute)
		synctest.Wait()
		require.Equal(t, seconds(0, 1), mgr.createOffsets(start, "default/eg"))
		require.Equal(t, seconds(0), mgr.createOffsets(start, "default/b"))
		requireNoRetry(t, r, "default/bad")
	})
}

// TestPanicInRetryIsRecovered checks that a retry that panics stops retrying
// its key but leaves the retries of other keys and the handler running.
func TestPanicInRetryIsRecovered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var mu sync.Mutex
		calls := map[string]int{}
		mgr := &fakeManager{createErr: func(_ context.Context, infra *ir.Infra, _ int) error {
			mu.Lock()
			calls[infra.Proxy.Name]++
			n := calls[infra.Proxy.Name]
			mu.Unlock()
			switch {
			case infra.Proxy.Name == "default/a" && n == 2:
				panic("failed to render the HPA")
			case n == 1:
				return webhookErr
			}
			return nil
		}}
		r, _ := startTestRunner(t, mgr)

		r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: testInfra("default/a")})
		time.Sleep(2 * time.Second) // the retry of default/a panics at 1s.
		r.InfraIR.Store("default/b", &message.InfraIRWithContext{Infra: testInfra("default/b")})
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		require.Equal(t, seconds(0, 1), mgr.createOffsets(start, "default/a"))
		require.Equal(t, seconds(2, 3), mgr.createOffsets(start, "default/b"))
		requireNoRetry(t, r, "default/a")
		requireNoRetry(t, r, "default/b")
	})
}

// TestRetrySpanLinksToFailedUpdate checks that each retry starts a new trace
// whose span links to the span of the update that failed, rather than
// becoming a child of that completed span.
func TestRetrySpanLinksToFailedUpdate(t *testing.T) {
	sr := tracetest.NewSpanRecorder()
	original := tracer
	tracer = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr)).Tracer("test")
	t.Cleanup(func() { tracer = original })

	synctest.Test(t, func(t *testing.T) {
		mgr := &fakeManager{createErrs: []error{webhookErr}}
		r, _ := startTestRunner(t, mgr)

		r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
		time.Sleep(retryWithin)
		synctest.Wait()
	})
	var update trace.SpanContext
	var retries []sdktrace.ReadOnlySpan
	for _, s := range sr.Ended() {
		switch s.Name() {
		case "InfrastructureRunner.updateProxyInfraFromSubscription":
			update = s.SpanContext()
		case "InfrastructureRunner.retryProxyInfra":
			retries = append(retries, s)
		}
	}
	require.True(t, update.IsValid())
	require.Len(t, retries, 1)
	require.False(t, retries[0].Parent().IsValid())
	require.Len(t, retries[0].Links(), 1)
	require.Equal(t, update, retries[0].Links()[0].SpanContext)
}

// TestSlowRetryDoesNotHoldUpOtherKeys checks that an update of another key is
// applied while a retry is still in flight, which can last as long as a
// webhook timeout, instead of waiting for that retry, and that it leaves the
// retry running. It runs in real time rather than under synctest, so that an
// update that waits for the retry fails the test instead of hanging it.
func TestSlowRetryDoesNotHoldUpOtherKeys(t *testing.T) {
	testCases := []struct {
		name string
		// existing applies default/b before default/a fails.
		existing bool
		// update changes default/b while the retry of default/a is in flight.
		update  func(m *message.InfraIR)
		applied func(mgr *fakeManager) bool
	}{
		{
			name: "create",
			update: func(m *message.InfraIR) {
				m.Store("default/b", &message.InfraIRWithContext{Infra: testInfra("default/b")})
			},
			applied: func(mgr *fakeManager) bool { return len(mgr.createOffsets(time.Time{}, "default/b")) == 1 },
		},
		{
			name:     "delete",
			existing: true,
			update:   func(m *message.InfraIR) { m.Delete("default/b") },
			applied:  func(mgr *fakeManager) bool { return len(mgr.deleteCalls()) == 1 },
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			releaseRetry := sync.OnceFunc(func() { close(release) })
			retrying := make(chan struct{}, 1)
			var calls atomic.Int32
			mgr := &fakeManager{createErr: func(ctx context.Context, infra *ir.Infra, _ int) error {
				if infra.Proxy.Name != "default/a" {
					return nil
				}
				if calls.Add(1) > 1 { // a retry: hold it until released
					select {
					case retrying <- struct{}{}:
					default:
					}
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				return webhookErr
			}}
			r, _ := startTestRunner(t, mgr)
			defer releaseRetry()

			if tc.existing {
				r.InfraIR.Store("default/b", &message.InfraIRWithContext{Infra: testInfra("default/b")})
				require.Eventually(t, func() bool {
					return len(mgr.createOffsets(time.Time{}, "default/b")) == 1
				}, waitWithin, 10*time.Millisecond, "default/b was not applied")
			}
			r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: testInfra("default/a")})
			select {
			case <-retrying:
			case <-time.After(waitWithin):
				t.Fatal("default/a was not retried")
			}
			tc.update(r.InfraIR)
			require.Eventually(t, func() bool { return tc.applied(mgr) },
				waitWithin, 10*time.Millisecond, "the update of default/b waited for the retry of default/a")
			// Once released, the retry of default/a fails again and is retried
			// once more: the update of default/b did not stop it.
			releaseRetry()
			require.Eventually(t, func() bool { return calls.Load() >= 3 },
				waitWithin, 10*time.Millisecond, "default/a was not retried again after the update of default/b")
		})
	}
}

// TestUpdateCancelsInFlightRetry checks that an update or a delete of a key
// cancels a retry of that key in flight, since the retry applies an older
// Infra IR, and is applied as soon as that retry returns instead of waiting
// for its call to run its course, and that the older Infra IR is not applied
// again. It runs in real time, like TestSlowRetryDoesNotHoldUpOtherKeys.
func TestUpdateCancelsInFlightRetry(t *testing.T) {
	newer := testInfra("default/eg")
	newer.Proxy.Listeners[0].Ports[0].ServicePort = 8080

	testCases := []struct {
		name        string
		update      func(m *message.InfraIR)
		applied     func(mgr *fakeManager) bool
		wantCreates int
	}{
		{
			name:   "newer update",
			update: func(m *message.InfraIR) { m.Store("default/eg", &message.InfraIRWithContext{Infra: newer}) },
			applied: func(mgr *fakeManager) bool {
				calls := mgr.createCalls()
				return len(calls) == 3 && calls[2].Proxy.Listeners[0].Ports[0].ServicePort == 8080
			},
			wantCreates: 3,
		},
		{
			name:        "delete",
			update:      func(m *message.InfraIR) { m.Delete("default/eg") },
			applied:     func(mgr *fakeManager) bool { return len(mgr.deleteCalls()) == 1 },
			wantCreates: 2,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			retrying := make(chan struct{}, 1)
			mgr := &fakeManager{createErr: func(ctx context.Context, _ *ir.Infra, n int) error {
				switch n {
				case 0:
					return webhookErr
				case 1: // the retry: hold it until canceled
					select {
					case retrying <- struct{}{}:
					default:
					}
					<-ctx.Done()
					time.Sleep(200 * time.Millisecond) // the canceled request takes a while to unwind
					// A canceled client-go request fails with a *url.Error,
					// which isRetryable accepts.
					return wrapApplyErr(&url.Error{Op: "Patch", URL: "https://10.96.0.1:443/api/v1/namespaces/envoy-gateway-system/services/envoy-default-eg", Err: ctx.Err()})
				}
				return nil
			}}
			r, _ := startTestRunner(t, mgr)

			r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
			select {
			case <-retrying:
			case <-time.After(waitWithin):
				t.Fatal("default/eg was not retried")
			}
			tc.update(r.InfraIR)
			require.Eventually(t, func() bool { return tc.applied(mgr) },
				waitWithin, 10*time.Millisecond, "the update of default/eg waited for its retry")
			// Wait past the backoff that a retry of the older Infra IR would get.
			time.Sleep(3 * time.Second)
			require.Len(t, mgr.createCalls(), tc.wantCreates, "the older Infra IR was applied again after the update")
		})
	}
}

// TestSlowUpdateDoesNotHoldUpRetries checks that the retries of a key run on
// time while the handler applies an update of another key slowly, also when the
// retry worker is handed the key being applied meanwhile, and that the update
// is retried when it then fails. TestRetryOfKeyBeingAppliedIsQueuedAgain checks
// what the retry worker does with that key. Like
// TestSlowRetryDoesNotHoldUpOtherKeys, it runs in real time.
func TestSlowUpdateDoesNotHoldUpRetries(t *testing.T) {
	newer := testInfra("default/k")
	newer.Proxy.Listeners[0].Ports[0].ServicePort = 8080
	release := make(chan struct{})
	releaseUpdate := sync.OnceFunc(func() { close(release) })
	var calls, newerCalls atomic.Int32
	mgr := &fakeManager{createErr: func(ctx context.Context, infra *ir.Infra, _ int) error {
		switch {
		case infra.Proxy.Name == "default/a":
			calls.Add(1)
		case infra.Proxy.Listeners[0].Ports[0].ServicePort == 8080: // the update of default/k: hold it
			newerCalls.Add(1)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return webhookErr
	}}
	r, _ := startTestRunner(t, mgr)
	defer releaseUpdate()

	r.InfraIR.Store("default/a", &message.InfraIRWithContext{Infra: testInfra("default/a")})
	r.InfraIR.Store("default/k", &message.InfraIRWithContext{Infra: testInfra("default/k")})
	require.Eventually(t, func() bool { return len(mgr.createCalls()) >= 2 },
		waitWithin, 10*time.Millisecond, "default/a and default/k were not applied")
	// The update of default/k is held while the retries of default/a, and the
	// retry of default/k that it superseded, come due.
	r.InfraIR.Store("default/k", &message.InfraIRWithContext{Infra: newer})
	require.Eventually(t, func() bool { return calls.Load() >= 3 },
		waitWithin, 10*time.Millisecond, "the retries of default/a waited for the update of default/k")
	// Released, the update fails after the retries of default/a, which the
	// runner recorded meanwhile, and is retried.
	releaseUpdate()
	require.Eventually(t, func() bool { return newerCalls.Load() >= 2 },
		waitWithin, 10*time.Millisecond, "the failed update of default/k was not retried")
}

// TestSuccessfulRetryContextOutlivesCall checks that the context of a retry
// that succeeds is not canceled when the call returns, as the context of the
// handler's call is not, since a Manager may keep using it: host.Infra runs
// Envoy under it. Unlike the handler's context, shutdown does not cancel it
// either, since no retry stays registered with the runner's context.
func TestSuccessfulRetryContextOutlivesCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var ctxs []context.Context
		mgr := &fakeManager{createErr: func(ctx context.Context, _ *ir.Infra, n int) error {
			mu.Lock()
			defer mu.Unlock()
			ctxs = append(ctxs, ctx)
			if n == 0 {
				return webhookErr
			}
			return nil
		}}
		r, cancel := startTestRunner(t, mgr)

		r.InfraIR.Store("default/eg", &message.InfraIRWithContext{Infra: testInfra("default/eg")})
		time.Sleep(retryWithin)
		synctest.Wait()
		mu.Lock()
		require.Len(t, ctxs, 2)
		handlerCtx, retryCtx := ctxs[0], ctxs[1]
		mu.Unlock()
		require.NoError(t, handlerCtx.Err(), "the context of the handler's call was canceled")
		require.NoError(t, retryCtx.Err(), "the context of the retry was canceled when it returned")

		stopRunner(t, r, cancel)
		synctest.Wait()
		require.Error(t, handlerCtx.Err(), "shutdown did not cancel the context of the handler's call")
		require.NoError(t, retryCtx.Err(), "shutdown canceled the context of a retry that had returned")
	})
}
