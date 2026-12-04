// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/telepresenceio/watchable"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/infrastructure"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/message"
)

var tracer = otel.Tracer("envoy-gateway/infrastructure")

type Config struct {
	config.Server
	InfraIR      *message.InfraIR
	RunnerErrors *message.RunnerErrors
}

type Runner struct {
	Config
	mgr infrastructure.Manager

	// dedicatedMu guards dedicated and dedicatedRetries, and is held while reconciling dedicated
	// rate limit services, so they are reconciled one at a time in update order.
	dedicatedMu sync.Mutex
	// dedicated tracks the dedicated rate limit services provisioned for each InfraIR key, so
	// they can be removed when the Gateway drops rateLimit (an update with a nil RateLimit carries
	// no previous value) or is deleted. It is rebuilt from the cluster on startup. A key has
	// more than one only while a previous placement still has to be removed.
	dedicated map[string][]dedicatedRateLimitRef
	// dedicatedRetries holds the pending retry of each InfraIR key whose dedicated rate limit
	// service failed to provision, for example because a Secret permission was missing. A newer
	// update of the key cancels it.
	dedicatedRetries map[string]*time.Timer
	// dedicatedRecoveryDesired records updates received while discovery is incomplete.
	// A present nil value means deletion; a missing key has not been observed yet.
	// It is guarded by dedicatedMu and released when discovery succeeds.
	dedicatedRecoveryDesired map[string]*ir.Infra

	// done tracks goroutines started by Start so that Close can wait for
	// them to exit before closing mgr, which they call into.
	done sync.WaitGroup
}

// Close implements Runner interface.
func (r *Runner) Close() error {
	r.done.Wait()
	return r.mgr.Close()
}

// Name implements Runner interface.
func (r *Runner) Name() string {
	return string(egv1a1.LogComponentInfrastructureRunner)
}

func New(cfg *Config) *Runner {
	return &Runner{Config: *cfg}
}

// Start starts the infrastructure runner
func (r *Runner) Start(ctx context.Context) (err error) {
	r.Logger = r.Logger.WithName(r.Name()).WithValues("runner", r.Name())
	if r.EnvoyGateway.Provider.Type == egv1a1.ProviderTypeCustom &&
		r.EnvoyGateway.Provider.Custom.Infrastructure == nil {
		r.Logger.Info("provider is not specified, no infrastructure is available")
		return nil
	}
	errNotifier := message.RunnerErrorNotifier{RunnerName: r.Name(), RunnerErrors: r.RunnerErrors}
	r.mgr, err = infrastructure.NewManager(ctx, &r.Server, r.Logger, errNotifier)
	if err != nil {
		r.Logger.Error(err, "failed to create new manager")
		return err
	}

	// This is a blocking function that subscribes to the infraIR and initializes the infrastructure.
	subscribeInitInfra := func() {
		// Subscribe to InfraIR updates.
		sub := r.InfraIR.Subscribe(ctx)
		r.done.Go(func() {
			// Updates published meanwhile wait in the subscription.
			r.recoverDedicatedRateLimitInfra(ctx)
			r.updateProxyInfraFromSubscription(ctx, sub)
		})

		// Create the shared ratelimit infra during startup.
		r.done.Go(func() {
			r.initializeRateLimitInfra(ctx)
		})

		r.Logger.Info("started")
		<-ctx.Done()
		r.Logger.Info("shutting down")
	}

	// When leader election is active, infrastructure initialization occurs only upon acquiring leadership
	// to avoid multiple EG instances processing envoy proxy infra resources.
	if apihelpers.IsRunningOnKubernetes(r.EnvoyGateway.Provider) &&
		!ptr.Deref(apihelpers.GetKubernetesConfiguration(r.EnvoyGateway.Provider).LeaderElection.Disable, false) {
		r.done.Go(func() {
			select {
			case <-ctx.Done():
				return
			case <-r.Elected:
				// As a leader EG instance subscribe to infraIR to initialize the infrastructure.
				subscribeInitInfra()
			}
		})
	} else {
		// Since leader election is disabled subscribe to infraIR to initialize the infrastructure.
		r.done.Go(subscribeInitInfra)
	}
	return err
}

func (r *Runner) updateProxyInfraFromSubscription(ctx context.Context, sub <-chan watchable.Snapshot[string, *message.InfraIRWithContext]) {
	// Subscribe to resources
	message.HandleSubscription(
		r.Logger,
		message.Metadata{Runner: r.Name(), Message: message.InfraIRMessageName}, sub,
		func(update message.Update[string, *message.InfraIRWithContext], errChan chan error) {
			// Check if context is done before logging to avoid writing to test output after test completes
			select {
			case <-ctx.Done():
				return
			default:
			}

			parentCtx := update.Value.ParentContext(ctx)
			var startOpts []trace.SpanStartOption
			if !update.Delete && !update.Initial {
				parentCtx, startOpts = message.RecordQueueWait(parentCtx, tracer, r.Name(), update.Value.StoredAtTime())
			}

			traceCtx, span := tracer.Start(parentCtx, "InfrastructureRunner.updateProxyInfraFromSubscription", startOpts...)
			defer span.End()
			traceLogger := r.Logger.WithTrace(traceCtx)

			traceLogger.Info("received an update", "key", update.Key, "delete", update.Delete)
			message.PublishRunnerEventMetric(r.Name(), update.Delete)
			span.SetAttributes(
				attribute.String("infra-ir.key", update.Key),
				attribute.Bool("update.delete", update.Delete),
			)

			var val *ir.Infra
			if update.Value != nil {
				val = update.Value.Infra
			}

			if update.Delete {
				if err := r.mgr.DeleteProxyInfra(traceCtx, val); err != nil {
					select {
					case <-ctx.Done():
						return
					default:
						traceLogger.Error(err, "failed to delete infra")
					}
					errChan <- err
				}
				if err := r.handleDedicatedRateLimitDelete(traceCtx, update.Key, val); err != nil {
					select {
					case <-ctx.Done():
						return
					default:
						traceLogger.Error(err, "failed to delete dedicated ratelimit infra")
					}
					errChan <- err
				}
			} else {
				// Manage the dedicated rate limit service of the Gateway, if any. A failure is
				// retried until it succeeds or a newer update of the key arrives.
				if err := r.handleDedicatedRateLimitUpdate(ctx, traceCtx, update.Key, val); err != nil {
					select {
					case <-ctx.Done():
						return
					default:
						traceLogger.Error(err, "failed to reconcile dedicated ratelimit infra")
					}
					errChan <- err
				}

				// Manage the proxy infra.
				// Skip creating or updating infra if the Infra IR without any listener.
				// e.g.https://github.com/envoyproxy/gateway/issues/3044 --- Invalid Listener
				//     https://github.com/envoyproxy/gateway/issues/7735 --- Invalid EnvoyProxy
				if len(val.Proxy.Listeners) == 0 {
					select {
					case <-ctx.Done():
						return
					default:
						traceLogger.Info("Infra IR was updated, but no listeners were found. Skipping infra creation.")
					}
					return
				}

				if err := r.mgr.CreateOrUpdateProxyInfra(traceCtx, val); err != nil {
					select {
					case <-ctx.Done():
						return
					default:
						traceLogger.Error(err, "failed to create new infra")
					}
					errChan <- err
				}

			}
		},
	)
	select {
	case <-ctx.Done():
		return
	default:
		r.Logger.Info("infra subscriber shutting down")
	}
}

// dedicatedRateLimitRef locates the dedicated rate limit service of a Gateway.
type dedicatedRateLimitRef struct {
	gateway   types.NamespacedName
	namespace string
}

func dedicatedRateLimitRefOf(rl *ir.RateLimitInfra) dedicatedRateLimitRef {
	return dedicatedRateLimitRef{
		gateway:   types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName},
		namespace: rl.Namespace,
	}
}

// handleDedicatedRateLimitUpdate reconciles the dedicated rate limit service of the InfraIR key
// with infra, replacing any pending retry, and schedules a retry if it fails. The lock is held
// from the cancellation through the reconciliation, so a retry of an older value never runs
// concurrently with or after a newer update.
// The retry runs with ctx; this reconciliation with reconcileCtx, which may carry a trace.
func (r *Runner) handleDedicatedRateLimitUpdate(ctx, reconcileCtx context.Context, key string, infra *ir.Infra) error {
	r.dedicatedMu.Lock()
	defer r.dedicatedMu.Unlock()
	if r.dedicatedRecoveryDesired != nil {
		r.dedicatedRecoveryDesired[key] = infra
	}
	r.cancelDedicatedRetryLocked(key)
	err := r.reconcileDedicatedRateLimitInfraLocked(reconcileCtx, key, infra)
	if err != nil {
		r.scheduleDedicatedRetryLocked(ctx, key, infra)
	}
	return err
}

// handleDedicatedRateLimitDelete removes the dedicated rate limit service of the deleted InfraIR
// key and cancels its pending retry, atomically.
func (r *Runner) handleDedicatedRateLimitDelete(ctx context.Context, key string, infra *ir.Infra) error {
	r.dedicatedMu.Lock()
	defer r.dedicatedMu.Unlock()
	if r.dedicatedRecoveryDesired != nil {
		r.dedicatedRecoveryDesired[key] = nil
	}
	r.cancelDedicatedRetryLocked(key)
	err := r.deleteDedicatedRateLimitInfraLocked(ctx, key, infra)
	if err != nil {
		r.scheduleDedicatedRetryLocked(ctx, key, nil)
	}
	return err
}

// reconcileDedicatedRateLimitInfraLocked creates or updates the dedicated rate limit service of
// the InfraIR key when it sets one, and removes every other one tracked for the key. The caller
// holds dedicatedMu.
func (r *Runner) reconcileDedicatedRateLimitInfraLocked(ctx context.Context, key string, infra *ir.Infra) error {
	if r.dedicated == nil {
		r.dedicated = map[string][]dedicatedRateLimitRef{}
	}

	var want *dedicatedRateLimitRef
	if infra != nil && infra.RateLimit != nil {
		ref := dedicatedRateLimitRefOf(infra.RateLimit)
		want = &ref
	}
	// Remove the tracked services the key no longer sets, keeping those that failed to be removed
	// so a later update retries them.
	var kept []dedicatedRateLimitRef
	var errs []error
	for _, old := range r.dedicated[key] {
		if want != nil && old == *want {
			continue
		}
		if err := r.mgr.DeleteDedicatedRateLimitInfra(ctx, old.gateway, old.namespace); err != nil {
			errs = append(errs, err)
			kept = append(kept, old)
		}
	}
	if want != nil {
		// Track it before provisioning, so a partially provisioned service is removed too.
		kept = append(kept, *want)
	}
	if len(kept) == 0 {
		delete(r.dedicated, key)
	} else {
		r.dedicated[key] = kept
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	if want == nil {
		return nil
	}
	return r.mgr.CreateOrUpdateDedicatedRateLimitInfra(ctx, infra.RateLimit)
}

// dedicatedRetryInterval is how long to wait before retrying a dedicated rate limit service that
// failed to provision.
var dedicatedRetryInterval = 30 * time.Second

// scheduleDedicatedRetryLocked retries reconciling the dedicated rate limit service of key with
// infra, until it succeeds or a newer update of key cancels the retry. The caller holds
// dedicatedMu.
func (r *Runner) scheduleDedicatedRetryLocked(ctx context.Context, key string, infra *ir.Infra) {
	if ctx.Err() != nil {
		return
	}
	if r.dedicatedRetries == nil {
		r.dedicatedRetries = map[string]*time.Timer{}
	}
	r.cancelDedicatedRetryLocked(key)
	var timer *time.Timer
	timer = time.AfterFunc(dedicatedRetryInterval, func() {
		r.dedicatedMu.Lock()
		defer r.dedicatedMu.Unlock()
		// A newer update or deletion of key replaced or cancelled this retry under the lock, so
		// once it is no longer current its value is stale and it must neither apply it nor
		// schedule another retry.
		if ctx.Err() != nil || r.dedicatedRetries[key] != timer {
			return
		}
		delete(r.dedicatedRetries, key)
		if err := r.reconcileDedicatedRateLimitInfraLocked(ctx, key, infra); err != nil {
			r.Logger.Error(err, "failed to reconcile dedicated ratelimit infra, retrying", "key", key)
			r.scheduleDedicatedRetryLocked(ctx, key, infra)
		}
	})
	r.dedicatedRetries[key] = timer
}

// cancelDedicatedRetryLocked cancels the pending retry of key, if any. The caller holds
// dedicatedMu.
func (r *Runner) cancelDedicatedRetryLocked(key string) {
	if t, ok := r.dedicatedRetries[key]; ok {
		t.Stop()
		delete(r.dedicatedRetries, key)
	}
}

// deleteDedicatedRateLimitInfraLocked removes the dedicated rate limit services of the deleted
// InfraIR key: those tracked for it, or the one its last value set. The caller holds dedicatedMu.
func (r *Runner) deleteDedicatedRateLimitInfraLocked(ctx context.Context, key string, infra *ir.Infra) error {
	refs := r.dedicated[key]
	if len(refs) == 0 {
		if infra == nil || infra.RateLimit == nil {
			return nil
		}
		refs = []dedicatedRateLimitRef{dedicatedRateLimitRefOf(infra.RateLimit)}
	}
	var kept []dedicatedRateLimitRef
	var errs []error
	for _, ref := range refs {
		if err := r.mgr.DeleteDedicatedRateLimitInfra(ctx, ref.gateway, ref.namespace); err != nil {
			errs = append(errs, err)
			kept = append(kept, ref)
		}
	}
	if len(kept) == 0 {
		delete(r.dedicated, key)
	} else {
		if r.dedicated == nil {
			r.dedicated = map[string][]dedicatedRateLimitRef{}
		}
		r.dedicated[key] = kept
	}
	return errors.Join(errs...)
}

// recoverDedicatedRateLimitInfra discovers existing services before processing updates.
// Incomplete discovery is retried without blocking the subscription; updates received
// meanwhile are retained so newly discovered resources use the current desired state.
func (r *Runner) recoverDedicatedRateLimitInfra(ctx context.Context) {
	if !r.waitForProviderReady(ctx) {
		return
	}
	if r.recoverDedicatedRateLimitInfraOnce(ctx) {
		return
	}
	r.done.Go(func() {
		ticker := time.NewTicker(dedicatedRetryInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if r.recoverDedicatedRateLimitInfraOnce(ctx) {
					return
				}
			}
		}
	})
}

// recoverDedicatedRateLimitInfraOnce returns true once discovery is complete. Serialize
// discovery and reconciliation with updates so a discovered orphan cannot delete a
// service that has just been recreated by a newer update.
func (r *Runner) recoverDedicatedRateLimitInfraOnce(ctx context.Context) bool {
	r.dedicatedMu.Lock()
	defer r.dedicatedMu.Unlock()
	if ctx.Err() != nil {
		return true
	}
	if r.dedicatedRecoveryDesired == nil {
		r.dedicatedRecoveryDesired = map[string]*ir.Infra{}
	}
	found, err := r.mgr.ListDedicatedRateLimitInfra(ctx)
	if err != nil {
		r.Logger.Error(err, "failed to list existing dedicated ratelimit infra, retrying")
	}
	if r.dedicated == nil {
		r.dedicated = map[string][]dedicatedRateLimitRef{}
	}
	toReconcile := map[string]*ir.Infra{}
	for _, f := range found {
		key := gatewayapi.GatewayIRKey(f.Gateway)
		ref := dedicatedRateLimitRef{gateway: f.Gateway, namespace: f.Namespace}
		if !slices.Contains(r.dedicated[key], ref) {
			r.dedicated[key] = append(r.dedicated[key], ref)
		}
		if desired, observed := r.dedicatedRecoveryDesired[key]; observed {
			toReconcile[key] = desired
		} else if !f.GatewayExists {
			toReconcile[key] = nil
		}
	}
	for key, desired := range toReconcile {
		r.cancelDedicatedRetryLocked(key)
		if reconcileErr := r.reconcileDedicatedRateLimitInfraLocked(ctx, key, desired); reconcileErr != nil {
			r.Logger.Error(reconcileErr, "failed to reconcile recovered dedicated ratelimit infra", "key", key)
			r.scheduleDedicatedRetryLocked(ctx, key, desired)
		}
	}
	if err == nil {
		r.dedicatedRecoveryDesired = nil
	}
	return err == nil
}

func (r *Runner) initializeRateLimitInfra(ctx context.Context) {
	if !r.waitForProviderReady(ctx) {
		return
	}

	if r.EnvoyGateway.RateLimit != nil {
		if err := r.mgr.CreateOrUpdateRateLimitInfra(ctx); err != nil {
			r.Logger.Error(err, "failed to create ratelimit infra")
		}
		return
	}

	if err := r.mgr.DeleteRateLimitInfra(ctx); err != nil {
		r.Logger.Error(err, "failed to delete ratelimit infra")
	}
}

func (r *Runner) waitForProviderReady(ctx context.Context) bool {
	if !apihelpers.IsRunningOnKubernetes(r.EnvoyGateway.Provider) {
		return true
	}

	select {
	case <-ctx.Done():
		return false
	case <-r.ProviderReady:
		return true
	}
}
