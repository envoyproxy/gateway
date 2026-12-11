// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"errors"
	"sync"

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

	// dedicated records where the dedicated rate limit services of each InfraIR key run, so they
	// can be removed when the Gateway drops rateLimit (an update with a nil RateLimit carries no
	// previous value), moves to another namespace, or is deleted. It is seeded from the cluster on
	// startup and only used by the goroutine that handles InfraIR updates. A key has more than one
	// only while a previous placement could not be removed.
	dedicated map[string][]dedicatedRateLimitRef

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
			r.seedDedicatedRateLimitInfra(ctx)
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

			// report logs and forwards err, and reports whether ctx is done, so the update stops.
			report := func(err error, msg string) bool {
				select {
				case <-ctx.Done():
					return true
				default:
				}
				traceLogger.Error(err, msg)
				errChan <- err
				return false
			}

			var val *ir.Infra
			if update.Value != nil {
				val = update.Value.Infra
			}

			if update.Delete {
				if err := r.mgr.DeleteProxyInfra(traceCtx, val); err != nil && report(err, "failed to delete infra") {
					return
				}
				if err := r.deleteDedicatedRateLimitInfra(traceCtx, update.Key, val); err != nil && report(err, "failed to delete dedicated ratelimit infra") {
					return
				}
			} else {
				// Manage the dedicated rate limit service of the Gateway, if any.
				if err := r.reconcileDedicatedRateLimitInfra(traceCtx, update.Key, val); err != nil && report(err, "failed to reconcile dedicated ratelimit infra") {
					return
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

				if err := r.mgr.CreateOrUpdateProxyInfra(traceCtx, val); err != nil && report(err, "failed to create new infra") {
					return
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

// reconcileDedicatedRateLimitInfra creates or updates the dedicated rate limit service of the
// InfraIR key when it sets one, and removes every other one recorded for the key. A service that
// can't be removed stays recorded, so the next update or deletion of the key tries again.
// A failure is not retried otherwise, as for the proxy infra.
func (r *Runner) reconcileDedicatedRateLimitInfra(ctx context.Context, key string, infra *ir.Infra) error {
	if !r.DedicatedRateLimitEnabled() || (infra != nil && infra.KeepRateLimit) {
		return nil
	}
	var want *dedicatedRateLimitRef
	if infra != nil && infra.RateLimit != nil {
		ref := dedicatedRateLimitRefOf(infra.RateLimit)
		want = &ref
	}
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
		// Record it before provisioning, so a partially provisioned service is removed too.
		kept = append(kept, *want)
		if err := r.mgr.CreateOrUpdateDedicatedRateLimitInfra(ctx, infra.RateLimit); err != nil {
			errs = append(errs, err)
		}
	}
	switch {
	case len(kept) == 0:
		delete(r.dedicated, key)
	case r.dedicated == nil:
		r.dedicated = map[string][]dedicatedRateLimitRef{key: kept}
	default:
		r.dedicated[key] = kept
	}
	return errors.Join(errs...)
}

// deleteDedicatedRateLimitInfra removes the dedicated rate limit services of the deleted InfraIR
// key: those recorded for it, or the one its last value set.
func (r *Runner) deleteDedicatedRateLimitInfra(ctx context.Context, key string, last *ir.Infra) error {
	if !r.DedicatedRateLimitEnabled() {
		return nil
	}
	if _, ok := r.dedicated[key]; !ok && last != nil && last.RateLimit != nil {
		// Not recorded, for example because the startup listing failed: remove the one it set.
		ref := dedicatedRateLimitRefOf(last.RateLimit)
		return r.mgr.DeleteDedicatedRateLimitInfra(ctx, ref.gateway, ref.namespace)
	}
	return r.reconcileDedicatedRateLimitInfra(ctx, key, nil)
}

// seedDedicatedRateLimitInfra records the dedicated rate limit services that already exist, and
// removes those whose Gateway no longer exists. Failures are logged and not retried.
func (r *Runner) seedDedicatedRateLimitInfra(ctx context.Context) {
	r.dedicated = map[string][]dedicatedRateLimitRef{}
	// A disabled feature leaves previously provisioned dedicated services in place.
	if !r.DedicatedRateLimitEnabled() || !r.waitForProviderReady(ctx) {
		return
	}
	found, err := r.mgr.ListDedicatedRateLimitInfra(ctx)
	if err != nil {
		r.Logger.Error(err, "failed to list existing dedicated ratelimit infra")
	}
	for _, f := range found {
		if !f.GatewayExists {
			if err := r.mgr.DeleteDedicatedRateLimitInfra(ctx, f.Gateway, f.Namespace); err != nil {
				r.Logger.Error(err, "failed to delete dedicated ratelimit infra of a deleted Gateway", "gateway", f.Gateway)
			}
			continue
		}
		key := gatewayapi.GatewayIRKey(f.Gateway)
		r.dedicated[key] = append(r.dedicated[key], dedicatedRateLimitRef{gateway: f.Gateway, namespace: f.Namespace})
	}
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
