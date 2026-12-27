// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cmd

import (
	"context"
	"io"
	"slices"

	"github.com/spf13/cobra"

	"github.com/envoyproxy/gateway/internal/admin"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/envoygateway/config/loader"
	extensionregistry "github.com/envoyproxy/gateway/internal/extension/registry"
	"github.com/envoyproxy/gateway/internal/extension/types"
	gatewayapirunner "github.com/envoyproxy/gateway/internal/gatewayapi/runner"
	ratelimitrunner "github.com/envoyproxy/gateway/internal/globalratelimit/runner"
	infrarunner "github.com/envoyproxy/gateway/internal/infrastructure/runner"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/metrics"
	providerrunner "github.com/envoyproxy/gateway/internal/provider/runner"
	"github.com/envoyproxy/gateway/internal/traces"
	xdsrunner "github.com/envoyproxy/gateway/internal/xds/runner"
)

type Runner interface {
	// Start the runner.
	Start(context.Context) error
	Name() string
	// Close closes the runner when the server is shutting down. Close must
	// block until every goroutine the runner started has actually exited,
	// since shared state (xdsIR, infraIR) is only closed after every runner's
	// Close has returned.
	Close() error
}

// cfgPath is the path to the EnvoyGateway configuration file.
var cfgPath string

// GetServerCommand returns the server cobra command to be executed.
// This command receives an async error handler to let the main process decide how to
// handle critical errors that may happen in the runners that may prevent Envoy Gateway from
// functioning properly.
// The Envoy AI Gateway CLI is an example use case of this function, where it needs to terminate
// if the infra runner fails to start the Envoy process.
func GetServerCommand(asyncErrHandler func(string, error)) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "server",
		Aliases: []string{"serve"},
		Short:   "Serve Envoy Gateway",
		RunE: func(cmd *cobra.Command, _ []string) error {
			runnerErrors := &message.RunnerErrors{}
			defer runnerErrors.Close()
			go message.HandleSubscription(
				logging.NewLogger(cmd.OutOrStdout(), apihelpers.DefaultEnvoyGatewayLogging()),
				message.Metadata{Runner: "runner-errors", Message: message.RunnerErrorsMessageName},
				runnerErrors.Subscribe(cmd.Context()),
				func(update message.Update[string, message.WatchableError], _ chan error) {
					if asyncErrHandler != nil {
						asyncErrHandler(update.Key, update.Value)
					}
				},
			)

			hook := func(c context.Context, cfg *config.Server) error {
				cfg.Logger.Info("Start runners")
				if err := startRunners(c, cfg, runnerErrors); err != nil {
					return err
				}
				return nil
			}

			return server(cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr(), cfgPath, hook, nil)
		},
	}
	cmd.PersistentFlags().StringVarP(&cfgPath, "config-path", "c", "",
		"The path to the configuration file.")
	return cmd
}

// server serves Envoy Gateway.
func server(ctx context.Context, stdout, stderr io.Writer, cfgPath string, hook loader.HookFunc, startedCallback func()) error {
	cfg, err := getConfig(stdout, stderr, cfgPath)
	if err != nil {
		return err
	}

	l := loader.New(cfgPath, cfg, hook)
	if err := l.Start(ctx, stdout); err != nil {
		return err
	}

	if startedCallback != nil {
		startedCallback()
	}

	for {
		select {
		// Exit if the config loader fails to start the runners.
		// Continuing with failed runners would cause EG to function incorrectly.
		case err := <-l.Errors():
			// Read the logger through the loader so the read is guarded by the
			// same mutex the reload path holds while replacing it. Reading
			// cfg.Logger directly here races with that swap.
			l.Logger().Error(err, "failed to start runners")
			// Wait for runners to finish before shutting down.
			// This is to make sure no orphaned runner process is left running in standalone mode.
			l.Wait()
			return err
		// Wait for the context to be done, which usually happens the process receives a SIGTERM or SIGINT.
		case <-ctx.Done():
			l.Logger().Info("shutting down")
			// Wait for runners to finish before shutting down.
			// This is to make sure no orphaned runner process is left running in standalone mode.
			l.Wait()
			return nil
		}
	}
}

// getConfig gets the Server configuration
func getConfig(stdout, stderr io.Writer, cfg string) (*config.Server, error) {
	return getConfigByPath(stdout, stderr, cfg)
}

// make `cfgPath` an argument to test it without polluting the global var
func getConfigByPath(stdout, stderr io.Writer, cfgPath string) (*config.Server, error) {
	// Initialize with default config parameters.
	cfg, err := config.New(stdout, stderr)
	if err != nil {
		return nil, err
	}

	logger := cfg.Logger

	// Read the config file.
	if cfgPath == "" {
		// Use default config parameters
		logger.Info("No config file provided, using default parameters")
	} else {
		// Load the config file.
		eg, err := config.Decode(cfgPath)
		if err != nil {
			logger.Error(err, "failed to decode config file", "name", cfgPath)
			return nil, err
		}
		// Set defaults for unset fields
		apihelpers.SetEnvoyGatewayDefaults(eg)
		cfg.EnvoyGateway = eg
		// update cfg logger
		apihelpers.SetEnvoyGatewayLoggingDefaults(eg.Logging)
		cfg.Logger = logging.NewLogger(stdout, eg.Logging)
	}

	warnings, err := cfg.Validate()
	if err != nil {
		return nil, err
	}
	if err := config.ApplyEnvoyGatewaySchemaDefaults(cfg.EnvoyGateway); err != nil {
		return nil, err
	}

	for _, w := range warnings {
		cfg.Logger.Sugar().Warn(w)
	}

	return cfg, nil
}

// startRunners starts all the runners required for the Envoy Gateway to
// fulfill its tasks.
//
// This will block until the context is done, and returns after synchronously
// closing all the runners.
func startRunners(ctx context.Context, cfg *config.Server, runnerErrors *message.RunnerErrors) (err error) {
	channels := struct {
		pResources *message.ProviderResources
		xdsIR      *message.XdsIR
		infraIR    *message.InfraIR
	}{
		pResources: new(message.ProviderResources),
		xdsIR:      new(message.XdsIR),
		infraIR:    new(message.InfraIR),
	}

	// The Elected channel is used to block the tasks that are waiting for the leader to be elected.
	// It will be closed once the leader is elected in the controller manager.
	cfg.Elected = make(chan struct{})
	// ProviderReady is used to block consumers of the provider's cached client until the provider has
	// synced its cache.
	cfg.ProviderReady = make(chan struct{})
	// RunnersReady keeps the readiness probe failing until every runner's Start below has returned.
	// Leader-only work, such as infra reconciliation, may still be waiting for election after that.
	cfg.RunnersReady = make(chan struct{})

	// Setup the Extension Manager
	var extMgr types.Manager
	if extMgr, err = extensionregistry.NewManager(cfg, apihelpers.IsRunningOnKubernetes(cfg.EnvoyGateway.Provider)); err != nil {
		return err
	}

	// The provider runner holds the leader election lease; runRunners releases it last.
	provider := providerrunner.New(&providerrunner.Config{
		Server:            *cfg,
		ProviderResources: channels.pResources,
		RunnerErrors:      runnerErrors,
	})

	// afterLease marks the runners that do no leader-only work. They are closed after the lease
	// is released, so their shutdown timeouts do not delay the next leader.
	runners := []struct {
		runner     Runner
		afterLease bool
	}{
		{
			// Start the Traces Server
			runner:     traces.New(cfg),
			afterLease: true,
		},
		{
			// Start the Provider Service
			// It fetches the resources from the configured provider type
			// and publishes it.
			// It also subscribes to status resources and once it receives
			// a status resource back, it writes it out.
			//
			// Important: order matters here: the provider runner must be started before the infra manager runner because
			// the provider runner creates the Kubernetes client that is needed by the infra manager runner to reconcile
			// the Envoy Proxy and the rate limit infra resources.
			runner: provider,
		},
		{
			// Start the GatewayAPI Translator Runner
			// It subscribes to the provider resources, translates it to xDS IR
			// and infra IR resources and publishes them.
			runner: gatewayapirunner.New(&gatewayapirunner.Config{
				Server:            *cfg,
				ProviderResources: channels.pResources,
				RunnerErrors:      runnerErrors,
				XdsIR:             channels.xdsIR,
				InfraIR:           channels.infraIR,
				ExtensionManager:  extMgr,
			}),
		},
		{
			// Start the Xds Service
			// It subscribes to the xdsIR, translates it into xds Resources
			// and publishes it into the xDS Cache.
			// It also computes the EnvoyPatchPolicy statuses and publishes it.
			runner: xdsrunner.New(&xdsrunner.Config{
				Server:            *cfg,
				XdsIR:             channels.xdsIR,
				ExtensionManager:  extMgr,
				ProviderResources: channels.pResources,
				RunnerErrors:      runnerErrors,
			}),
		},
		{
			// Start the Infra Manager Runner
			// It subscribes to the infraIR, translates it into Envoy Proxy infrastructure
			// resources such as K8s deployment and services.
			runner: infrarunner.New(&infrarunner.Config{
				Server:       *cfg,
				InfraIR:      channels.infraIR,
				RunnerErrors: runnerErrors,
			}),
		},
		{
			// Start the Admin Server
			// It provides admin endpoints including pprof for debugging.
			runner: admin.New(&admin.Config{
				Server:            *cfg,
				ProviderResources: channels.pResources,
				RunnerErrors:      runnerErrors,
			}),
			afterLease: true,
		},
		{
			// Start the Metrics Server
			// It provides metrics endpoints for monitoring.
			runner:     metrics.New(cfg),
			afterLease: true,
		},
	}

	// Start the global rateLimit if it has been enabled through the config.
	// It subscribes to the xds Resources and translates it to Envoy Ratelimit configuration.
	// Appended to runners so it's started last, matching prior behavior, while still being
	// tracked for shutdown below.
	if cfg.EnvoyGateway.RateLimit != nil {
		runners = append(runners, struct {
			runner     Runner
			afterLease bool
		}{
			runner: ratelimitrunner.New(&ratelimitrunner.Config{
				Server:       *cfg,
				XdsIR:        channels.xdsIR,
				RunnerErrors: runnerErrors,
			}),
		})
	}

	list := make([]Runner, 0, len(runners))
	var afterLease []Runner
	for _, r := range runners {
		list = append(list, r.runner)
		if r.afterLease {
			afterLease = append(afterLease, r.runner)
		}
	}
	return runRunners(ctx, cfg, list, provider, afterLease, func() {
		// Close shared channels/maps only after all runner goroutines have exited.
		//
		// pResources is intentionally not closed: controller-runtime reconcilers may still
		// write to it after the provider runner has returned, and writes to a closed
		// watchable.Map panic. Its subscriptions are already closed by ctx cancellation,
		// and each runner generation creates its own pResources, so the old maps are
		// garbage-collected once the remaining references are released.
		channels.xdsIR.Close()
		channels.infraIR.Close()

		if extMgr != nil {
			extMgr.CleanupHookConns()
		}
	})
}

// runRunners starts the runners in order, blocks until ctx is done, and then closes them.
//
// leaseHolder is the runner that holds the leader election lease (the provider runner). Other
// runners do leader-only work outside its controller-runtime manager, for example the
// infrastructure runner after cfg.Elected. The manager releases the lease when its context is
// canceled, so leaseHolder gets a context of its own, canceled only after every other runner
// has been closed: another replica cannot take the lease while leader-only work here is
// still in flight. The runners in afterLease do no leader-only work; they are closed after the
// lease holder, so that their shutdown timeouts do not delay the release of the lease within
// the Pod's termination grace period. cleanup runs after every runner has been closed.
func runRunners(ctx context.Context, cfg *config.Server, runners []Runner, leaseHolder Runner, afterLease []Runner, cleanup func()) (err error) {
	// leaseCtx is not derived from the cancelable ctx below, so cancel() leaves the lease holder
	// running until the other runners have stopped.
	leaseCtx, cancelLease := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelLease()

	// Derive a locally-cancelable context so that if a runner fails to start partway
	// through the loop below, the already-started runners can be signaled to shut down
	// via cancel() before we wait on them in the deferred cleanup. Without this, those
	// runners would block on the caller's ctx, which isn't canceled until this function
	// returns -- a deadlock.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// started tracks the runners that have actually been started, so that if
	// starting one fails partway through the loop below, the ones already
	// running are still closed instead of being left as leaked goroutines.
	var started []Runner
	defer func() {
		// Cancel first so already-started runners observe ctx.Done() and can actually
		// return when we Close() them below -- otherwise a runner that failed to start
		// partway through the loop leaves the others waiting on a ctx that only this
		// function's caller would ever cancel, after this function returns.
		cancel()

		cfg.Logger.Info("runners are shutting down")
		closeRunner := func(r Runner) {
			if cerr := r.Close(); cerr != nil {
				cfg.Logger.Error(cerr, "failed to close runner", "name", r.Name())
			}
		}
		holderStarted := false
		var later []Runner
		for _, r := range started {
			switch {
			case r == leaseHolder:
				holderStarted = true
			case slices.Contains(afterLease, r):
				later = append(later, r)
			default:
				closeRunner(r)
			}
		}

		// Every runner with leader-only work has exited, so the lease can be released.
		cancelLease()
		if holderStarted {
			closeRunner(leaseHolder)
		}
		for _, r := range later {
			closeRunner(r)
		}

		if cleanup != nil {
			cleanup()
		}
	}()

	// Start all runners
	for _, r := range runners {
		rctx := ctx
		if r == leaseHolder {
			rctx = leaseCtx
		}
		if err = startRunner(rctx, cfg, r); err != nil {
			return err
		}
		started = append(started, r)
	}
	close(cfg.RunnersReady)

	// Wait until done
	<-ctx.Done()
	return nil
}

func startRunner(ctx context.Context, cfg *config.Server, runner Runner) error {
	cfg.Logger.Info("Starting runner", "name", runner.Name())
	if err := runner.Start(ctx); err != nil {
		return err
	}
	return nil
}
