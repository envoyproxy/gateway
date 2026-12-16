// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

import (
	"context"
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	statusv3 "google.golang.org/genproto/googleapis/rpc/status"
	ktypes "k8s.io/apimachinery/pkg/types"
)

const testNACKIRKey = "default/gw"

type nackEvent struct {
	irKey   string
	summary *NACKSummary
}

func newNACKTestCache(t *testing.T) (*snapshotCache, *[]nackEvent) {
	t.Helper()
	sc := newTestSnapshotCache(t)
	snap, err := cachev3.NewSnapshot("1", nil)
	require.NoError(t, err)
	sc.lastSnapshot[testNACKIRKey] = snap
	events := &[]nackEvent{}
	sc.SetOnNACKChange(func(k string, s *NACKSummary) {
		*events = append(*events, nackEvent{k, s})
	})
	return sc, events
}

func sotwReq(node *corev3.Node, nonce string, errDetail *statusv3.Status) *discoveryv3.DiscoveryRequest {
	return &discoveryv3.DiscoveryRequest{Node: node, TypeUrl: resourcev3.ListenerType, ResponseNonce: nonce, ErrorDetail: errDetail}
}

func TestNACKLifecycleSotW(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))

	// Initial request: no NACK.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "", nil)))
	require.Empty(t, *events)

	// NACK recorded.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{Code: 13, Message: "bad format"})))
	require.Len(t, *events, 1)
	require.NotNil(t, (*events)[0].summary)
	require.Contains(t, (*events)[0].summary.Message, "bad format")
	require.Equal(t, testNACKIRKey, (*events)[0].irKey)

	// Repeated identical NACK for the same nonce does not re-notify.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{Code: 13, Message: "bad format"})))
	require.Len(t, *events, 1)

	// ACK of the rejected nonce itself (e.g. resubscribe) must not clear.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", nil)))
	require.Len(t, *events, 1)

	// ACK of a newer nonce clears.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKLifecycleDelta(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))

	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
		Node: node, TypeUrl: resourcev3.ListenerType, ResponseNonce: "1",
		ErrorDetail: &statusv3.Status{Code: 13, Message: "bad"},
	}))
	require.Len(t, *events, 1)
	require.NotNil(t, (*events)[0].summary)

	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
		Node: node, TypeUrl: resourcev3.ListenerType, ResponseNonce: "2",
	}))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKClearedOnNodeDisconnect(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{Code: 13, Message: "bad"})))
	require.Len(t, *events, 1)

	sc.OnStreamClosed(ctx, 1, node)
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKMultipleReplicasDeduplicatedAndPartiallyCleared(t *testing.T) {
	sc, events := newNACKTestCache(t)
	ctx := context.Background()
	n1 := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	n2 := &corev3.Node{Id: "pod-2", Cluster: testNACKIRKey}
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamOpen(ctx, 2, ""))

	nack := &statusv3.Status{Code: 13, Message: "same error"}
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(n1, "1", nack)))
	require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(n2, "1", nack)))
	// Identical rejections aggregate to the same summary: only one notification.
	require.Len(t, *events, 1)

	// pod-1 ACKs a newer version, but pod-2 is still rejecting: still NACKed, no change event.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(n1, "2", nil)))
	require.Len(t, *events, 1)
	require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))

	// pod-2 ACKs: cleared.
	require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(n2, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKClearedOnSnapshotDelete(t *testing.T) {
	sc, events := newNACKTestCache(t)
	ctx := context.Background()
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{Code: 13, Message: "bad"})))
	require.Len(t, *events, 1)

	require.NoError(t, sc.GenerateNewSnapshot(testNACKIRKey, ktypes.NamespacedName{}, nil, ctx))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestShortResourceType(t *testing.T) {
	require.Equal(t, "Listener", shortResourceType(resourcev3.ListenerType))
	require.Equal(t, "foo", shortResourceType("foo"))
}
