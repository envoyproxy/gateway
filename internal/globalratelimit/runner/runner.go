// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"crypto/tls"
	"fmt"
	"math"
	"net"
	"path/filepath"
	"strconv"
	"sync"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachetype "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	serverv3 "github.com/envoyproxy/go-control-plane/pkg/server/v3"
	"github.com/telepresenceio/watchable"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"sigs.k8s.io/controller-runtime/pkg/client"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/globalratelimit/auth"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/infrastructure/host"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/xds/translator"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

const (
	// XdsGrpcSotwConfigServerAddress is the listening address of the ratelimit xDS config server.
	XdsGrpcSotwConfigServerAddress = "0.0.0.0"

	// Default certificates path for envoy-gateway with Kubernetes provider.
	// rateLimitTLSCertFilepath is the ratelimit tls cert file.
	rateLimitTLSCertFilepath = "/certs/tls.crt"
	// rateLimitTLSKeyFilepath is the ratelimit key file.
	rateLimitTLSKeyFilepath = "/certs/tls.key"
	// rateLimitTLSCACertFilepath is the ratelimit ca cert file.
	rateLimitTLSCACertFilepath = "/certs/ca.crt"
)

var tracer = otel.Tracer("envoy-gateway/global-rate-limit/runner")

type Config struct {
	config.Server
	XdsIR           *message.XdsIR
	RunnerErrors    *message.RunnerErrors
	grpc            *grpc.Server
	cache           cachev3.SnapshotCache
	snapshotVersion int64
}

type Runner struct {
	Config

	// done tracks goroutines started by Start so that Close can block until
	// they have all exited, ensuring shared state they write to is not
	// closed out from under them during shutdown.
	done sync.WaitGroup
}

// Close implements Runner interface.
func (r *Runner) Close() error {
	r.done.Wait()
	return nil
}

// Name implements Runner interface.
func (r *Runner) Name() string {
	return string(egv1a1.LogComponentGlobalRateLimitRunner)
}

func New(cfg *Config) *Runner {
	return &Runner{Config: *cfg}
}

// Start starts the infrastructure runner
func (r *Runner) Start(ctx context.Context) error {
	r.Logger = r.Logger.WithName(r.Name()).WithValues("runner", r.Name())

	// Set up the gRPC server and register the xDS handler.
	// Create SnapshotCache before start subscribeAndTranslate,
	// prevent panics in case cache is nil.
	tlsConfig, err := r.loadTLSConfig()
	if err != nil {
		return fmt.Errorf("failed to load TLS config: %w", err)
	}
	r.Logger.Info("loaded TLS certificate and key")

	// Dedicated rate limit services authenticate with configuration client certificates
	// signed by the RLS CA, which is read from its Secret and followed without a restart.
	var rlsCA auth.RLSCASource
	if r.DedicatedRateLimitEnabled() && r.DedicatedRateLimitSupported() {
		rlsCA = auth.NewSecretRLSCASource(r.kubernetesReader, r.ControllerNamespace, r.Logger)
	}

	r.grpc = grpc.NewServer(grpc.Creds(auth.NewServerCredentials(tlsConfig, rlsCA)))

	r.cache = cachev3.NewSnapshotCache(false, cachev3.IDHash{}, r.Logger.Sugar())

	// Register xDS Config server. The callbacks authorize every request against the identity
	// of the client certificate.
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(r.grpc, serverv3.NewServer(ctx, r.cache, auth.ServerCallbacks(r.Logger)))

	// Bind the config server port before returning, so a bind failure stops
	// startup and the readiness probe only passes once the port is open.
	addr := net.JoinHostPort(XdsGrpcSotwConfigServerAddress, strconv.Itoa(ratelimit.XdsGrpcSotwConfigServerPort))
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}
	r.done.Go(func() {
		r.serveXdsConfigServer(ctx, l)
	})

	// Start message subscription.
	// Do not call .Subscribe() inside Goroutine since it is supposed to be called from the same
	// Goroutine where Close() is called.
	c := r.XdsIR.Subscribe(ctx)
	r.done.Go(func() {
		r.translateFromSubscription(ctx, c)
	})

	r.Logger.Info("started")
	return err
}

func (r *Runner) serveXdsConfigServer(ctx context.Context, l net.Listener) {
	go func() {
		<-ctx.Done()
		r.Logger.Info("grpc server shutting down")
		r.grpc.Stop()
	}()

	if err := r.grpc.Serve(l); err != nil {
		r.Logger.Error(err, "failed to start grpc based xds config server")
	}
}

// rateLimitConfigs is the rate limit configuration translated from one xds IR, and the node ID
// of the snapshot it is served in.
type rateLimitConfigs struct {
	nodeID    string
	resources []cachetype.Resource
}

// snapshotNodeID returns the node ID of the snapshot that serves the rate limit configuration of
// xdsIR: its dedicated rate limit service's, or the shared rate limit service's.
func snapshotNodeID(xdsIR *ir.Xds) string {
	if xdsIR != nil && xdsIR.DedicatedRateLimit != nil {
		return xdsIR.DedicatedRateLimit.NodeID
	}
	return scope.SharedName
}

// buildXDSResourceFromCache returns the rate limit configuration of every xds IR served in the
// snapshot of nodeID.
func buildXDSResourceFromCache(rateLimitConfigsCache map[string]rateLimitConfigs, nodeID string) types.XdsResources {
	xdsResourcesToUpdate := types.XdsResources{}
	for _, c := range rateLimitConfigsCache {
		if c.nodeID != nodeID {
			continue
		}
		xdsResourcesToUpdate[resourcev3.RateLimitConfigType] = append(xdsResourcesToUpdate[resourcev3.RateLimitConfigType], c.resources...)
	}

	return xdsResourcesToUpdate
}

// hasNode reports whether any xds IR is served in the snapshot of nodeID.
func hasNode(rateLimitConfigsCache map[string]rateLimitConfigs, nodeID string) bool {
	for _, c := range rateLimitConfigsCache {
		if c.nodeID == nodeID {
			return true
		}
	}
	return false
}

func (r *Runner) translateFromSubscription(ctx context.Context, c <-chan watchable.Snapshot[string, *message.XdsIRWithContext]) {
	// rateLimitConfigsCache is a cache of the rate limit config, which is keyed by the xdsIR key.
	rateLimitConfigsCache := map[string]rateLimitConfigs{}

	message.HandleSubscription(
		r.Logger,
		message.Metadata{Runner: r.Name(), Message: message.XDSIRMessageName}, c,
		func(update message.Update[string, *message.XdsIRWithContext], errChan chan error) {
			message.PublishRunnerEventMetric(r.Name(), update.Delete)

			parentCtx := update.Value.ParentContext(ctx)
			var startOpts []trace.SpanStartOption
			if !update.Delete && !update.Initial {
				parentCtx, startOpts = message.RecordQueueWait(parentCtx, tracer, r.Name(), update.Value.StoredAtTime())
			}

			traceCtx, span := tracer.Start(parentCtx, "GlobalRateLimitRunner.translateFromSubscription", startOpts...)
			defer span.End()

			traceLogger := r.Logger.WithTrace(traceCtx)
			traceLogger.Info("received a notification")

			span.SetAttributes(
				attribute.String("xds-ir.key", update.Key),
				attribute.Bool("update.delete", update.Delete),
			)

			if update.Delete {
				nodeID := scope.SharedName
				if old, ok := rateLimitConfigsCache[update.Key]; ok {
					nodeID = old.nodeID
				}
				delete(rateLimitConfigsCache, update.Key)
				r.updateSnapshots(traceCtx, rateLimitConfigsCache, nodeID)
			} else {
				// Translate to ratelimit xDS Config.
				_, tSpan := tracer.Start(traceCtx, "Translator.Translate")
				rvt, err := r.translate(update.Value.XdsIR)
				tSpan.End()
				if err != nil {
					r.Logger.Error(err, "failed to translate an updated xds-ir to ratelimit xDS Config")
					errChan <- err
				}

				// Update ratelimit xDS config cache.
				if rvt != nil {
					// Update the snapshot the xds IR is served in, and the one it was served in
					// before if that changed.
					nodeID := snapshotNodeID(update.Value.XdsIR)
					nodeIDs := []string{nodeID}
					if old, ok := rateLimitConfigsCache[update.Key]; ok && old.nodeID != nodeID {
						nodeIDs = append(nodeIDs, old.nodeID)
					}
					rateLimitConfigsCache[update.Key] = rateLimitConfigs{
						nodeID:    nodeID,
						resources: rvt.XdsResources[resourcev3.RateLimitConfigType],
					}
					r.updateSnapshots(traceCtx, rateLimitConfigsCache, nodeIDs...)
				}
			}
		},
	)
	r.Logger.Info("subscriber shutting down")
}

func (r *Runner) translate(xdsIR *ir.Xds) (*types.ResourceVersionTable, error) {
	resourceVT := new(types.ResourceVersionTable)

	// Generate rate limit configurations for all listeners at once
	configs := translator.BuildRateLimitServiceConfig(xdsIR.HTTP)

	// Add each configuration to the resource version table
	for _, cfg := range configs {
		// If the config is not nil, add it to the xDS Config resources
		if cfg != nil {
			if err := resourceVT.AddXdsResource(resourcev3.RateLimitConfigType, cfg); err != nil {
				return nil, err
			}
		}
	}

	return resourceVT, nil
}

// updateSnapshots updates the snapshots of nodeIDs from the cache. The snapshot of a dedicated rate
// limit service that no longer serves any xds IR is removed; the shared snapshot is kept, empty.
func (r *Runner) updateSnapshots(ctx context.Context, rateLimitConfigsCache map[string]rateLimitConfigs, nodeIDs ...string) {
	_, span := tracer.Start(ctx, "GlobalRateLimitRunner.updateSnapshot")
	defer span.End()

	if r.cache == nil {
		r.Logger.Error(nil, "failed to init the snapshot cache")
		return
	}

	for _, nodeID := range nodeIDs {
		if nodeID != scope.SharedName && !hasNode(rateLimitConfigsCache, nodeID) {
			r.cache.ClearSnapshot(nodeID)
			continue
		}
		if err := r.addNewSnapshot(ctx, nodeID, buildXDSResourceFromCache(rateLimitConfigsCache, nodeID)); err != nil {
			r.Logger.Error(err, "failed to update the snapshot cache", "nodeID", nodeID)
		}
	}
}

func (r *Runner) addNewSnapshot(ctx context.Context, nodeID string, resource types.XdsResources) error {
	// Increment the snapshot version.
	if r.snapshotVersion == math.MaxInt64 {
		r.snapshotVersion = 0
	}
	r.snapshotVersion++

	snapshot, err := cachev3.NewSnapshot(fmt.Sprintf("%d", r.snapshotVersion), resource)
	if err != nil {
		return fmt.Errorf("failed to generate a config snapshot: %w", err)
	}
	err = r.cache.SetSnapshot(ctx, nodeID, snapshot)
	if err != nil {
		return fmt.Errorf("failed to set a config snapshot: %w", err)
	}
	return nil
}

// kubernetesReader returns the reader used to read the RLS CA Secret: the uncached API reader if
// available, else the cached client, or nil while the Kubernetes provider isn't ready.
func (r *Runner) kubernetesReader() client.Reader {
	if reader := r.KubernetesClient.GetAPIReader(); reader != nil {
		return reader
	}
	return r.KubernetesClient.Get()
}

func (r *Runner) loadTLSConfig() (*tls.Config, error) {
	var certPath, keyPath, caPath string

	switch {
	case apihelpers.IsRunningOnKubernetes(r.EnvoyGateway.Provider):
		certPath = rateLimitTLSCertFilepath
		keyPath = rateLimitTLSKeyFilepath
		caPath = rateLimitTLSCACertFilepath
	case apihelpers.IsRunningOnHost(r.EnvoyGateway.Provider):
		// Get configuration from provider
		var hostCfg *egv1a1.EnvoyGatewayHostInfrastructureProvider
		if p := r.EnvoyGateway.Provider; p != nil && p.Custom != nil &&
			p.Custom.Infrastructure != nil && p.Custom.Infrastructure.Host != nil {
			hostCfg = p.Custom.Infrastructure.Host
		}

		paths, err := host.GetPaths(hostCfg)
		if err != nil {
			return nil, fmt.Errorf("failed to determine paths: %w", err)
		}

		certDir := paths.CertDir("envoy-gateway")
		certPath = filepath.Join(certDir, "tls.crt")
		keyPath = filepath.Join(certDir, "tls.key")
		caPath = filepath.Join(certDir, "ca.crt")
	default:
		return nil, fmt.Errorf("no valid tls certificates")
	}

	tlsConfig, err := crypto.LoadTLSConfig(certPath, keyPath, caPath)
	if err != nil {
		return nil, fmt.Errorf("failed to create tls config: %w", err)
	}
	return tlsConfig, err
}
