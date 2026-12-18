// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

import (
	"context"
	"os"
	"sync"
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
	statusv3 "google.golang.org/genproto/googleapis/rpc/status"
	ktypes "k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

func newTestSnapshotCache(t *testing.T) *snapshotCache {
	t.Helper()
	logger := logging.DefaultLogger(os.Stderr, egv1a1.LogLevelInfo)
	cache := NewSnapshotCache(false, logger)
	return cache.(*snapshotCache)
}

// TestOnStreamResponseConcurrentAccess verifies that OnStreamResponse and
// OnStreamOpen can safely run concurrently without a data race on streamIDNodeInfo.
func TestOnStreamResponseConcurrentAccess(t *testing.T) {
	sc := newTestSnapshotCache(t)

	err := sc.OnStreamOpen(context.Background(), 1, "")
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		streamID := int64(i + 100)

		go func() {
			defer wg.Done()
			sc.OnStreamResponse(context.Background(), 1, nil, nil)
		}()

		go func(id int64) {
			defer wg.Done()
			_ = sc.OnStreamOpen(context.Background(), id, "")
		}(streamID)
	}
	wg.Wait()
}

// TestOnStreamRequestNACK verifies that a NACK from Envoy is handled
// gracefully on both the SotW and delta request paths.
func TestOnStreamRequestNACK(t *testing.T) {
	const (
		nodeID  = "test-node"
		cluster = "test-cluster"
	)

	newPrimedCache := func(t *testing.T) *snapshotCache {
		t.Helper()
		sc := newTestSnapshotCache(t)
		// A non-nil last snapshot for the node's cluster is required, otherwise the
		// request handlers return early before reaching the NACK handling.
		snap, err := cachev3.NewSnapshot("1", nil)
		require.NoError(t, err)
		sc.lastSnapshot[cluster] = snap
		return sc
	}

	node := &corev3.Node{Id: nodeID, Cluster: cluster}
	errorDetail := &statusv3.Status{Code: 13, Message: "invalid access log format"}

	t.Run("sotw", func(t *testing.T) {
		sc := newPrimedCache(t)
		require.NoError(t, sc.OnStreamOpen(context.Background(), 1, ""))
		err := sc.OnStreamRequest(context.Background(), 1, &discoveryv3.DiscoveryRequest{
			Node:        node,
			TypeUrl:     resourcev3.ListenerType,
			ErrorDetail: errorDetail,
		})
		require.NoError(t, err)
	})

	t.Run("delta", func(t *testing.T) {
		sc := newPrimedCache(t)
		require.NoError(t, sc.OnDeltaStreamOpen(context.Background(), 1, ""))
		err := sc.OnStreamDeltaRequest(context.Background(), 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:        node,
			TypeUrl:     resourcev3.ListenerType,
			ErrorDetail: errorDetail,
		})
		require.NoError(t, err)
	})
}

// TestOnStreamDeltaResponseConcurrentAccess verifies the same for delta streams.
func TestOnStreamDeltaResponseConcurrentAccess(t *testing.T) {
	sc := newTestSnapshotCache(t)

	err := sc.OnDeltaStreamOpen(context.Background(), 1, "")
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		streamID := int64(i + 100)

		go func() {
			defer wg.Done()
			sc.OnStreamDeltaResponse(context.Background(), 1, nil, nil)
		}()

		go func(id int64) {
			defer wg.Done()
			_ = sc.OnDeltaStreamOpen(context.Background(), id, "")
		}(streamID)
	}
	wg.Wait()
}

// irKey is the Gateway the service account binding tests publish snapshots for.
const irKey = "tenant-a/gateway-1"

// latestVersion returns the version of the latest snapshot of irKey.
func latestVersion(t *testing.T, sc *snapshotCache) string {
	t.Helper()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	snapshot := sc.lastSnapshot[irKey]
	require.NotNil(t, snapshot)
	return snapshot.GetVersion(resourcev3.SecretType)
}

// TestSnapshotVersionsUniqueWithinTrace checks that snapshots published under
// one trace still get distinct versions, since authorization is keyed by version.
func TestSnapshotVersionsUniqueWithinTrace(t *testing.T) {
	sc := newTestSnapshotCache(t)
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{0x1},
		SpanID:     trace.SpanID{0x1},
		TraceFlags: trace.FlagsSampled,
	}))
	account := ktypes.NamespacedName{Namespace: "tenant-a", Name: "gateway-1"}
	require.NoError(t, sc.GenerateNewSnapshot(irKey, account, types.XdsResources{resourcev3.SecretType: {}}, ctx))
	first := latestVersion(t, sc)
	require.NoError(t, sc.GenerateNewSnapshot(irKey, account, types.XdsResources{resourcev3.SecretType: {}}, ctx))
	second := latestVersion(t, sc)
	require.NotEqual(t, first, second)
	require.Contains(t, first, trace.TraceID{0x1}.String())
}

// TestSotWAndDeltaStreamIDsDoNotCollide checks that a SotW stream and a delta
// stream sharing a stream ID are tracked independently. go-control-plane numbers
// SotW and delta streams with separate counters, so the same ID is routinely
// handed out to one stream of each kind; closing the SotW stream must not make
// the cache forget the node of the delta stream, or that node stops receiving
// snapshots until it reconnects.
func TestSotWAndDeltaStreamIDsDoNotCollide(t *testing.T) {
	const streamID = 1
	ctx := context.Background()
	deltaNode := &corev3.Node{Id: "gateway-a/proxy-a", Cluster: "tenant-a/gateway-a"}
	sotwNode := &corev3.Node{Id: "gateway-b/proxy-b", Cluster: "tenant-b/gateway-b"}

	sc := newTestSnapshotCache(t)

	require.NoError(t, sc.OnDeltaStreamOpen(ctx, streamID, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, streamID, &discoveryv3.DeltaDiscoveryRequest{
		Node:    deltaNode,
		TypeUrl: resourcev3.ListenerType,
	}))

	require.NoError(t, sc.OnStreamOpen(ctx, streamID, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, streamID, &discoveryv3.DiscoveryRequest{
		Node:    sotwNode,
		TypeUrl: resourcev3.ListenerType,
	}))
	require.ElementsMatch(t, []string{deltaNode.Id}, sc.getNodeIDs(deltaNode.Cluster))
	require.ElementsMatch(t, []string{sotwNode.Id}, sc.getNodeIDs(sotwNode.Cluster))

	sc.OnStreamClosed(ctx, streamID, sotwNode)
	require.ElementsMatch(t, []string{deltaNode.Id}, sc.getNodeIDs(deltaNode.Cluster))
	require.Empty(t, sc.getNodeIDs(sotwNode.Cluster))

	// The delta node must still receive new snapshots for its Gateway.
	require.NoError(t, sc.GenerateNewSnapshot(deltaNode.Cluster, ktypes.NamespacedName{Namespace: "tenant-a", Name: "envoy"},
		types.XdsResources{resourcev3.SecretType: {}}, ctx))
	snapshot, err := sc.GetSnapshot(deltaNode.Id)
	require.NoError(t, err)
	require.Equal(t, sc.lastSnapshot[deltaNode.Cluster].GetVersion(resourcev3.SecretType), snapshot.GetVersion(resourcev3.SecretType))

	sc.OnDeltaStreamClosed(ctx, streamID, deltaNode)
	require.Empty(t, sc.getNodeIDs(deltaNode.Cluster))
}
