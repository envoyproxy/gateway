// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

import (
	"context"
	"fmt"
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

func deltaListenerReq(node *corev3.Node, nonce string, errDetail *statusv3.Status) *discoveryv3.DeltaDiscoveryRequest {
	return &discoveryv3.DeltaDiscoveryRequest{Node: node, TypeUrl: resourcev3.ListenerType, ResponseNonce: nonce, ErrorDetail: errDetail}
}

func sendDeltaListenerResp(sc *snapshotCache, streamID int64, nonce string, updated, removed []string) {
	resources := make([]*discoveryv3.Resource, 0, len(updated))
	for _, name := range updated {
		resources = append(resources, &discoveryv3.Resource{Name: name})
	}
	sc.OnStreamDeltaResponse(context.Background(), streamID, nil, &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl:          resourcev3.ListenerType,
		Nonce:            nonce,
		Resources:        resources,
		RemovedResources: removed,
	})
}

func TestNACKLifecycleSotW(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))

	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "", nil)))
	require.Empty(t, *events)

	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{Code: 13, Message: "bad format"})))
	require.Len(t, *events, 1)
	require.NotNil(t, (*events)[0].summary)
	require.Contains(t, (*events)[0].summary.Message, "Listener: bad format")

	// Empty nonce and echoing the rejected nonce are not ACKs.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "", nil)))
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", nil)))
	require.Len(t, *events, 1)

	// Newer nonce ACK clears the NACK.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKLifecycleDelta(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))

	// Whole-type fallback when no response was recorded.
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad filter"})))
	require.Len(t, *events, 1)
	require.Contains(t, (*events)[0].summary.Message, "bad filter")

	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", nil)))
	require.Len(t, *events, 1)

	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestDeltaNACKRetainedAcrossUnrelatedResourceACK(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

	sendDeltaListenerResp(sc, 1, "1", []string{"listener-A"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad listener-A"})))
	require.Len(t, *events, 1)

	// ACKing an unrelated listener does not clear listener-A's NACK.
	sendDeltaListenerResp(sc, 1, "2", []string{"listener-B"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 1)

	// ACKing a repaired listener-A clears it.
	sendDeltaListenerResp(sc, 1, "3", []string{"listener-A"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "3", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestDeltaNACKClearedOnResourceRemovalAndUnsubscribe(t *testing.T) {
	t.Run("removed resource ACK", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

		sendDeltaListenerResp(sc, 1, "1", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad listener-A"})))
		require.Len(t, *events, 1)

		sendDeltaListenerResp(sc, 1, "2", nil, []string{"listener-A"})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("explicit unsubscribe", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

		sendDeltaListenerResp(sc, 1, "1", []string{"listener-A", "listener-B"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad batch"})))
		require.Len(t, *events, 1)

		// Wildcard unsubscribe does not clear resource NACKs; explicit names do.
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.ListenerType,
			ResponseNonce:            "1",
			ResourceNamesUnsubscribe: []string{"*", "listener-A"},
		}))
		require.Len(t, *events, 1)

		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.ListenerType,
			ResponseNonce:            "1",
			ResourceNamesUnsubscribe: []string{"listener-B"},
		}))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("NACK while unsubscribing the only rejected resource records nothing", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

		sendDeltaListenerResp(sc, 1, "1", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.ListenerType,
			ResponseNonce:            "1",
			ResourceNamesUnsubscribe: []string{"listener-A"},
			ErrorDetail:              &statusv3.Status{Code: 13, Message: "bad listener-A"},
		}))
		require.Empty(t, *events)
	})
}

func TestDeltaNACKBatchKeptUntilAllResourcesRepaired(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

	sendDeltaListenerResp(sc, 1, "1", []string{"listener-A", "listener-B"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad batch"})))
	require.Len(t, *events, 1)

	sendDeltaListenerResp(sc, 1, "2", []string{"listener-A"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 1)

	sendDeltaListenerResp(sc, 1, "3", []string{"listener-B"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "3", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKMultipleReplicasDeduplicatedAndPartiallyCleared(t *testing.T) {
	sc, events := newNACKTestCache(t)
	pod1 := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	pod2 := &corev3.Node{Id: "pod-2", Cluster: testNACKIRKey}
	ctx := context.Background()

	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamOpen(ctx, 2, ""))

	errStatus := &statusv3.Status{Code: 13, Message: "invalid operator"}
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(pod1, "1", errStatus)))
	require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(pod2, "1", errStatus)))
	require.Len(t, *events, 1)

	// Clearing pod-1 keeps pod-2's rejection active without extra notifications.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(pod1, "2", nil)))
	require.Len(t, *events, 1)

	// Clearing pod-2 restores nil summary.
	require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(pod2, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKStreamIsolationAndDisconnect(t *testing.T) {
	t.Run("closing old stream clears its NACK without affecting new stream", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))
		sendDeltaListenerResp(sc, 1, "1", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad listener-A"})))
		require.Len(t, *events, 1)

		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "", nil)))
		sendDeltaListenerResp(sc, 2, "1", []string{"listener-B"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "1", nil)))
		require.Len(t, *events, 1)

		sc.OnDeltaStreamClosed(ctx, 1, node)
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)

		sc.OnDeltaStreamClosed(ctx, 2, node)
	})

	t.Run("closing one stream preserves another rejecting stream on same node", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))
		sendDeltaListenerResp(sc, 1, "1", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad listener-A"})))

		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "", nil)))
		sendDeltaListenerResp(sc, 2, "2", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "2", &statusv3.Status{Code: 13, Message: "bad listener-A"})))
		require.Len(t, *events, 1)

		// Unsubscribing on stream 2 does not clear stream 1's NACK.
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.ListenerType,
			ResponseNonce:            "2",
			ResourceNamesUnsubscribe: []string{"listener-A"},
		}))
		require.Len(t, *events, 1)

		sc.OnDeltaStreamClosed(ctx, 2, node)
		require.Len(t, *events, 1)

		sc.OnDeltaStreamClosed(ctx, 1, node)
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("unidentified delta stream close does not affect colliding SotW stream ID", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{Code: 13, Message: "bad listener"})))
		require.Len(t, *events, 1)

		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		sc.OnDeltaStreamClosed(ctx, 1, nil)
		require.Len(t, *events, 1)

		sc.OnStreamClosed(ctx, 1, nil)
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})
}

func TestNACKClearedOnSnapshotDelete(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()

	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{Code: 13, Message: "bad"})))
	require.Len(t, *events, 1)

	require.NoError(t, sc.PublishSnapshot(testNACKIRKey, ktypes.NamespacedName{}, nil, ctx))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKSummaryFormattingAndBoundedHistory(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))

	// Multiple types sorted deterministically; empty message falls back to code.
	require.NoError(t, sc.OnStreamRequest(ctx, 1, &discoveryv3.DiscoveryRequest{
		Node: node, TypeUrl: resourcev3.RouteType, ResponseNonce: "1",
		ErrorDetail: &statusv3.Status{Code: 3},
	}))
	require.NoError(t, sc.OnStreamRequest(ctx, 1, &discoveryv3.DiscoveryRequest{
		Node: node, TypeUrl: resourcev3.ClusterType, ResponseNonce: "2",
		ErrorDetail: &statusv3.Status{Code: 13, Message: "  bad cluster  "},
	}))
	require.Len(t, *events, 2)
	require.Equal(t,
		"Envoy rejected xDS configuration update (Cluster: bad cluster; RouteConfiguration (code 3))",
		(*events)[1].summary.Message,
	)
	require.Equal(t, "CustomType", shortResourceType("type.googleapis.com/CustomType"))

	// Delta response history stays bounded to maxInFlightDeltaResponses.
	sc.mu.Lock()
	for i := range maxInFlightDeltaResponses + 5 {
		sc.recordDeltaResponse(2, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.ListenerType,
			Nonce:     fmt.Sprintf("n-%d", i),
			Resources: []*discoveryv3.Resource{{Name: "l1"}},
		})
	}
	sc.recordDeltaResponse(2, &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl:   resourcev3.ListenerType,
		Nonce:     fmt.Sprintf("n-%d", maxInFlightDeltaResponses+4),
		Resources: []*discoveryv3.Resource{{Name: "l1-updated"}},
	})
	require.Len(t, sc.deltaResponses[2][resourcev3.ListenerType], maxInFlightDeltaResponses)
	_, dropped := sc.lookupDeltaResponse(2, resourcev3.ListenerType, "n-0")
	require.False(t, dropped)
	rec, kept := sc.lookupDeltaResponse(2, resourcev3.ListenerType, fmt.Sprintf("n-%d", maxInFlightDeltaResponses+4))
	require.True(t, kept)
	require.Equal(t, []string{"l1-updated"}, rec.updated)
	sc.mu.Unlock()
}
