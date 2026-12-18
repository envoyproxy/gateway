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
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	statusv3 "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	ktypes "k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/xds/types"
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

func sendDeltaListenerResp(t *testing.T, sc *snapshotCache, nonce string, updated, removed []string) {
	t.Helper()
	resources := make([]*discoveryv3.Resource, 0, len(updated))
	for _, name := range updated {
		resources = append(resources, &discoveryv3.Resource{Name: name})
	}
	sc.OnStreamDeltaResponse(context.Background(), 1, nil, &discoveryv3.DeltaDiscoveryResponse{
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

	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{Code: 13, Message: "bad"})))
	require.Len(t, *events, 1)
	require.NotNil(t, (*events)[0].summary)

	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestDeltaNACKRetainedAcrossUnrelatedResourceACK(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))

	// Initial subscribe (no nonce).
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

	// Push listener-A (nonce "1") -> Envoy NACKs.
	sendDeltaListenerResp(t, sc, "1", []string{"listener-A"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
		Code:    13,
		Message: "Error adding listener-A: bad format",
	})))
	require.Len(t, *events, 1)
	require.NotNil(t, (*events)[0].summary)

	// Push unrelated valid listener-B (nonce "2") -> Envoy ACKs nonce "2".
	// listener-A is still invalid in the snapshot, so the NACK must stay active.
	sendDeltaListenerResp(t, sc, "2", []string{"listener-B"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 1)
	require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))

	// Uncorrelated ACK (no matching OnStreamDeltaResponse) must not wipe resource-scoped Delta NACK.
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "99", nil)))
	require.Len(t, *events, 1)
	require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))

	// Push repaired listener-A (nonce "3") -> Envoy ACKs nonce "3" -> NACK clears.
	sendDeltaListenerResp(t, sc, "3", []string{"listener-A"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "3", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestDeltaNACKClearedOnResourceRemoval(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

	// Reject listener-A on nonce "1".
	sendDeltaListenerResp(t, sc, "1", []string{"listener-A"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
		Code:    13,
		Message: "bad listener-A",
	})))
	require.Len(t, *events, 1)

	// Remove listener-A via RemovedResourceNames on nonce "2" -> ACK clears NACK.
	sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl:              resourcev3.ListenerType,
		Nonce:                "2",
		RemovedResourceNames: []*discoveryv3.ResourceName{{Name: "listener-A"}},
	})
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestDeltaNACKMultiResourceBatch(t *testing.T) {
	t.Run("scoped by error message", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

		// Batch contains listener-A and listener-B; error message identifies listener-A.
		sendDeltaListenerResp(t, sc, "1", []string{"listener-A", "listener-B"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "Error adding listener-A: bad",
		})))
		require.Len(t, *events, 1)

		// ACK for listener-B leaves listener-A NACKed.
		sendDeltaListenerResp(t, sc, "2", []string{"listener-B"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
		require.Len(t, *events, 1)

		// ACK for listener-A clears.
		sendDeltaListenerResp(t, sc, "3", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "3", nil)))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("generic error keeps all batch resources until each is acked", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

		sendDeltaListenerResp(t, sc, "1", []string{"listener-A", "listener-B"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "generic failure",
		})))
		require.Len(t, *events, 1)

		// ACK for listener-A alone leaves listener-B active.
		sendDeltaListenerResp(t, sc, "2", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
		require.Len(t, *events, 1)

		// ACK for listener-B clears the remaining NACK.
		sendDeltaListenerResp(t, sc, "3", nil, []string{"listener-B"})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "3", nil)))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})
}

func TestUnidentifiedDeltaStreamCloseDoesNotAffectSotWStream(t *testing.T) {
	const sharedStreamID = int64(1)
	sc, events := newNACKTestCache(t)
	ctx := context.Background()
	sotwNode := &corev3.Node{Id: "sotw-pod", Cluster: testNACKIRKey}

	require.NoError(t, sc.OnStreamOpen(ctx, sharedStreamID, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, sharedStreamID, sotwReq(sotwNode, "1", &statusv3.Status{
		Code:    13,
		Message: "bad listener",
	})))
	require.Len(t, *events, 1)
	require.ElementsMatch(t, []string{sotwNode.Id}, sc.getNodeIDs(testNACKIRKey))

	// Open and immediately close an unidentified Delta stream with the same numeric ID.
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, sharedStreamID, ""))
	sc.OnDeltaStreamClosed(ctx, sharedStreamID, &corev3.Node{})

	// Live SotW node and its active NACK must remain intact.
	require.ElementsMatch(t, []string{sotwNode.Id}, sc.getNodeIDs(testNACKIRKey))
	require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
	require.Len(t, *events, 1)

	// Closing the SotW stream cleanly clears its node and NACK.
	sc.OnStreamClosed(ctx, sharedStreamID, nil)
	require.Empty(t, sc.getNodeIDs(testNACKIRKey))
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

func TestNACKSummaryFormattingAndEdgeCases(t *testing.T) {
	sc, events := newNACKTestCache(t)
	ctx := context.Background()
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))

	// Empty fields are no-ops.
	sc.mu.Lock()
	sc.handleSotWNACKOrACK(1, "", "pod-1", resourcev3.ListenerType, "1", &statusv3.Status{Code: 13})
	sc.handleDeltaNACKOrACK(1, "", "pod-1", resourcev3.ListenerType, "1", nil, &statusv3.Status{Code: 13})
	sc.clearNodeNACKs("")
	sc.clearStreamNACKs("", streamKey{id: 1, isDelta: false})
	sc.recordDeltaResponse(1, testNACKIRKey, nil)
	sc.mu.Unlock()
	require.Empty(t, *events)

	// Empty-message NACK and multi-type sorting (including same-type code/message tie-breakers).
	require.NoError(t, sc.OnStreamRequest(ctx, 1, &discoveryv3.DiscoveryRequest{
		Node:          node,
		TypeUrl:       resourcev3.RouteType,
		ResponseNonce: "1",
		ErrorDetail:   &statusv3.Status{Code: 3},
	}))
	require.NoError(t, sc.OnStreamRequest(ctx, 1, &discoveryv3.DiscoveryRequest{
		Node:          node,
		TypeUrl:       resourcev3.ClusterType,
		ResponseNonce: "1",
		ErrorDetail:   &statusv3.Status{Code: 13, Message: "bad cluster z"},
	}))
	require.NoError(t, sc.OnStreamOpen(ctx, 3, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, 3, &discoveryv3.DiscoveryRequest{
		Node:          node,
		TypeUrl:       resourcev3.ClusterType,
		ResponseNonce: "1",
		ErrorDetail:   &statusv3.Status{Code: 13, Message: "bad cluster a"},
	}))
	require.NoError(t, sc.OnStreamOpen(ctx, 4, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, 4, &discoveryv3.DiscoveryRequest{
		Node:          node,
		TypeUrl:       resourcev3.ClusterType,
		ResponseNonce: "1",
		ErrorDetail:   &statusv3.Status{Code: 3, Message: "arg cluster"},
	}))
	require.Len(t, *events, 4)
	require.Contains(t, (*events)[3].summary.Message, "Cluster: arg cluster; Cluster: bad cluster a; Cluster: bad cluster z; RouteConfiguration (code 3)")

	// Lazy stream sequence assignment (when OnStreamOpen was not called), summary equality,
	// removed-resource deduplication, and filterUnsubscribedFromRejected fallback.
	require.True(t, nackSummaryEqual(nil, nil))
	rejected, repaired := rejectedDeltaResourceNames(&deltaResponseRecord{
		updated: []string{"r1"},
		removed: []string{"r1", "r2"},
	}, "Error removing r2: failed")
	require.Equal(t, []string{"r2"}, rejected)
	require.Equal(t, []string{"r1"}, repaired)
	require.Empty(t, filterUnsubscribedFromRejected([]string{"r1", "r2"}, []string{"r1", "r2"}))
	require.Empty(t, filterUnsubscribedFromRejected([]string{"r1"}, []string{"r1"}))

	sc.mu.Lock()
	sc.streamOpenSeq = nil
	sc.handleSotWNACKOrACK(99, testNACKIRKey, "lazy-node", resourcev3.ListenerType, "1", nil)
	sc.handleDeltaNACKOrACK(99, testNACKIRKey, "lazy-node", resourcev3.ListenerType, "", nil, nil)
	sc.handleDeltaNACKOrACK(99, testNACKIRKey, "lazy-node", resourcev3.ListenerType, "1", nil, nil)
	sc.mu.Unlock()

	// In-flight delta responses are capped to maxInFlightDeltaResponses.
	sc.mu.Lock()
	for i := 0; i < maxInFlightDeltaResponses+5; i++ {
		sc.recordDeltaResponse(2, testNACKIRKey, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.ListenerType,
			Nonce:     fmt.Sprintf("n-%d", i),
			Resources: []*discoveryv3.Resource{{Name: "l1"}},
		})
	}
	// Duplicate nonce replaces in place without growing past maxInFlightDeltaResponses.
	sc.recordDeltaResponse(2, testNACKIRKey, &discoveryv3.DeltaDiscoveryResponse{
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

func TestShortResourceType(t *testing.T) {
	require.Equal(t, "Listener", shortResourceType(resourcev3.ListenerType))
	require.Equal(t, "CustomType", shortResourceType("type.googleapis.com/CustomType"))
	require.Equal(t, "foo", shortResourceType("foo"))
}

func TestDeltaNACKPrefixResourceNames(t *testing.T) {
	t.Run("containsResourceName boundaries", func(t *testing.T) {
		require.True(t, containsResourceName("Error adding listener default/gw/http: invalid", "default/gw/http"))
		require.True(t, containsResourceName("Rejected default/gw/http.", "default/gw/http"))
		require.True(t, containsResourceName("default/gw/https: bad, default/gw/http: also bad", "default/gw/http"))
		require.False(t, containsResourceName("Error adding listener default/gw/https: invalid", "default/gw/http"))
		require.False(t, containsResourceName("Error adding default/gw/http.example", "default/gw/http"))
		require.False(t, containsResourceName("Error adding default/gw/http:8080", "default/gw/http"))
		require.False(t, containsResourceName("Error adding default/gw/http/v2", "default/gw/http"))
		require.False(t, containsResourceName("Error adding my-default/gw/http", "default/gw/http"))
		require.False(t, containsResourceName("Error adding foo.default/gw/http", "default/gw/http"))
		require.False(t, containsResourceName("any error", ""))
	})

	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

	// Batch contains default/gw/http and default/gw/https; only https fails.
	sendDeltaListenerResp(t, sc, "1", []string{"default/gw/http", "default/gw/https"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
		Code:    13,
		Message: "Error adding/updating listener(s) default/gw/https: invalid config",
	})))
	require.Len(t, *events, 1)

	// Repairing only default/gw/https must clear all NACKs without leaving default/gw/http stuck.
	sendDeltaListenerResp(t, sc, "2", []string{"default/gw/https"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestDeltaNACKPartialBatchRetiresRepairedResource(t *testing.T) {
	sc, events := newNACKTestCache(t)
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	ctx := context.Background()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

	// Reject listener-A first.
	sendDeltaListenerResp(t, sc, "1", []string{"listener-A"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
		Code:    13,
		Message: "Error adding listener-A: bad format",
	})))
	require.Len(t, *events, 1)

	// Next delta repairs listener-A alongside a newly broken listener-B.
	// Envoy applies listener-A and rejects the delta naming only listener-B.
	sendDeltaListenerResp(t, sc, "2", []string{"listener-A", "listener-B"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", &statusv3.Status{
		Code:    13,
		Message: "Error adding listener-B: invalid filter",
	})))
	// Single transition directly from listener-A failure to listener-B failure (never nil in between).
	require.Len(t, *events, 2)
	require.NotNil(t, (*events)[1].summary)
	require.NotContains(t, (*events)[1].summary.Message, "listener-A")
	require.Contains(t, (*events)[1].summary.Message, "listener-B")

	// Repairing only listener-B clears everything because listener-A was retired on nonce "2".
	sendDeltaListenerResp(t, sc, "3", []string{"listener-B"}, nil)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "3", nil)))
	require.Len(t, *events, 3)
	require.Nil(t, (*events)[2].summary)
}

func TestNACKOverlappingStreamReconnectSameNonce(t *testing.T) {
	t.Run("Delta stream reconnect reusing nonce 1 clears NACK", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))
		sendDeltaListenerResp(t, sc, "1", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "Error adding listener-A: bad",
		})))
		require.Len(t, *events, 1)

		// Pod reconnects on stream 2 before stream 1 closes; go-control-plane restarts nonce at "1".
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "", nil)))
		sc.OnStreamDeltaResponse(ctx, 2, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.ListenerType,
			Nonce:     "1",
			Resources: []*discoveryv3.Resource{{Name: "listener-A"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "1", nil)))

		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("SotW stream reconnect reusing nonce 1 clears NACK", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "bad sotw",
		})))
		require.Len(t, *events, 1)

		// Overlapping reconnect on stream 2 ACKs with its own nonce "1".
		require.NoError(t, sc.OnStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(node, "1", nil)))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})
}

func TestNACKOverlappingStreamsPublicationOrder(t *testing.T) {
	for _, delta := range []bool{false, true} {
		for _, tc := range []struct {
			name            string
			delayedResponse bool
			empty           bool
		}{
			{name: "delayed ACK"},
			{name: "delayed response", delayedResponse: true},
			{name: "delayed empty response", delayedResponse: true, empty: true},
		} {
			t.Run(fmt.Sprintf("delta=%t/%s", delta, tc.name), func(t *testing.T) {
				sc, events := newNACKTestCache(t)
				ctx := context.Background()
				node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
				open := sc.OnStreamOpen
				closeStream := sc.OnStreamClosed
				request := func(streamID int64, nonce string, detail *statusv3.Status) {
					require.NoError(t, sc.OnStreamRequest(ctx, streamID, sotwReq(node, nonce, detail)))
				}
				if delta {
					open = sc.OnDeltaStreamOpen
					closeStream = sc.OnDeltaStreamClosed
					request = func(streamID int64, nonce string, detail *statusv3.Status) {
						require.NoError(t, sc.OnStreamDeltaRequest(ctx, streamID, deltaListenerReq(node, nonce, detail)))
					}
				}
				publish := func(bufferLimit uint32) *cachev3.Snapshot {
					resources := types.XdsResources{}
					if bufferLimit != 0 {
						resources[resourcev3.ListenerType] = []cachetypes.Resource{&listenerv3.Listener{
							Name:                          "listener-A",
							PerConnectionBufferLimitBytes: wrapperspb.UInt32(bufferLimit),
						}}
					}
					snapshot, err := PrepareSnapshot(ctx, resources)
					require.NoError(t, err)
					require.NoError(t, sc.PublishSnapshot(testNACKIRKey, ktypes.NamespacedName{}, snapshot, ctx))
					return snapshot
				}
				send := func(streamID int64, nonce string, snapshot *cachev3.Snapshot) {
					version := snapshot.GetVersion(resourcev3.ListenerType)
					var resources []*anypb.Any
					var deltaResources []*discoveryv3.Resource
					var removed []string
					if listener := snapshot.GetResources(resourcev3.ListenerType)["listener-A"]; listener != nil {
						resource, err := anypb.New(listener)
						require.NoError(t, err)
						resources = []*anypb.Any{resource}
						deltaResources = []*discoveryv3.Resource{{
							Name:     "listener-A",
							Version:  snapshot.VersionMap[resourcev3.ListenerType]["listener-A"],
							Resource: resource,
						}}
					} else {
						removed = []string{"listener-A"}
					}
					if delta {
						sc.OnStreamDeltaResponse(ctx, streamID, nil, &discoveryv3.DeltaDiscoveryResponse{
							TypeUrl:           resourcev3.ListenerType,
							Nonce:             nonce,
							SystemVersionInfo: version,
							Resources:         deltaResources,
							RemovedResources:  removed,
						})
						return
					}
					sc.OnStreamResponse(ctx, streamID, nil, &discoveryv3.DiscoveryResponse{
						TypeUrl:     resourcev3.ListenerType,
						Nonce:       nonce,
						VersionInfo: version,
						Resources:   resources,
					})
				}

				initialLimit, repairedLimit := uint32(1), uint32(3)
				if tc.empty {
					initialLimit, repairedLimit = 0, 0
				}
				v1 := publish(initialLimit)
				for _, streamID := range []int64{1, 2} {
					require.NoError(t, open(ctx, streamID, ""))
					request(streamID, "", nil)
				}
				if !tc.delayedResponse {
					send(2, "1", v1)
				}
				v2 := publish(2)
				send(1, "1", v2)
				request(1, "1", &statusv3.Status{Code: 13, Message: "bad listener-A"})
				require.Len(t, *events, 1)
				v3 := publish(repairedLimit)
				require.NotEqual(t, v1.GetVersion(resourcev3.ListenerType), v3.GetVersion(resourcev3.ListenerType))

				// Even a V1 response built before V2 but sent after the NACK is stale.
				if tc.delayedResponse {
					send(2, "1", v1)
				}
				request(2, "1", nil)
				require.Len(t, *events, 1)
				require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
				closeStream(ctx, 2, node)
				require.Len(t, *events, 1)

				// A replacement stream acknowledging a newer publication can recover the Gateway.
				require.NoError(t, open(ctx, 3, ""))
				request(3, "", nil)
				send(3, "1", v3)
				request(3, "1", nil)
				require.Len(t, *events, 2)
				require.Nil(t, (*events)[1].summary)
			})
		}
	}
}

func TestSotWPartialResponseRetainsUnrelatedNACK(t *testing.T) {
	sc, events := newNACKTestCache(t)
	ctx := context.Background()
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	snapshot, err := PrepareSnapshot(ctx, types.XdsResources{
		resourcev3.RouteType: {&routev3.RouteConfiguration{Name: "route-A"}, &routev3.RouteConfiguration{Name: "route-B"}},
	})
	require.NoError(t, err)
	require.NoError(t, sc.PublishSnapshot(testNACKIRKey, ktypes.NamespacedName{}, snapshot, ctx))
	version := snapshot.GetVersion(resourcev3.RouteType)
	require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
	req := &discoveryv3.DiscoveryRequest{Node: node, TypeUrl: resourcev3.RouteType, VersionInfo: version}
	require.NoError(t, sc.OnStreamRequest(ctx, 1, req))

	send := func(nonce, name string, detail *statusv3.Status) {
		resource, err := anypb.New(snapshot.GetResources(resourcev3.RouteType)[name])
		require.NoError(t, err)
		sc.OnStreamResponse(ctx, 1, req, &discoveryv3.DiscoveryResponse{
			TypeUrl: resourcev3.RouteType, Nonce: nonce, VersionInfo: version, Resources: []*anypb.Any{resource},
		})
		require.NoError(t, sc.OnStreamRequest(ctx, 1, &discoveryv3.DiscoveryRequest{
			Node: node, TypeUrl: resourcev3.RouteType, VersionInfo: version, ResponseNonce: nonce, ErrorDetail: detail,
		}))
	}

	send("1", "route-A", &statusv3.Status{Code: 13, Message: "invalid route-A"})
	require.Len(t, *events, 1)
	send("2", "route-B", nil)
	require.Len(t, *events, 1)
	require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
	send("3", "route-A", nil)
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKAckHistoryIsTransportSpecific(t *testing.T) {
	sc, events := newNACKTestCache(t)
	ctx := context.Background()
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	publish := func() string {
		require.NoError(t, sc.GenerateNewSnapshot(testNACKIRKey, ktypes.NamespacedName{}, types.XdsResources{
			resourcev3.ListenerType: {&listenerv3.Listener{Name: "listener-A"}},
		}, ctx))
		return sc.lastSnapshot[testNACKIRKey].GetVersion(resourcev3.ListenerType)
	}
	v1 := publish()
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))
	sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
		TypeUrl: resourcev3.ListenerType, Nonce: "1", SystemVersionInfo: v1,
		Resources: []*discoveryv3.Resource{{Name: "listener-A"}},
	})

	v2 := publish()
	require.NoError(t, sc.OnStreamOpen(ctx, 2, ""))
	require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(node, "", nil)))
	sc.OnStreamResponse(ctx, 2, nil, &discoveryv3.DiscoveryResponse{
		TypeUrl: resourcev3.ListenerType, Nonce: "1", VersionInfo: v2,
	})
	require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(node, "1", nil)))

	// SotW acknowledgements must not suppress a rejection on the Delta stream.
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
		Code: 13, Message: "invalid listener-A",
	})))
	require.Len(t, *events, 1)
	require.NotNil(t, (*events)[0].summary)
}

func TestDeltaUncorrelatedNACKRequiresCompleteACK(t *testing.T) {
	sc, events := newNACKTestCache(t)
	ctx := context.Background()
	node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
	snapshot, err := PrepareSnapshot(ctx, types.XdsResources{
		resourcev3.ListenerType: {&listenerv3.Listener{Name: "listener-A"}, &listenerv3.Listener{Name: "listener-B"}},
	})
	require.NoError(t, err)
	require.NoError(t, sc.PublishSnapshot(testNACKIRKey, ktypes.NamespacedName{}, snapshot, ctx))
	require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))

	// The rejected response has been evicted from the response history.
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
		Code: 13, Message: "invalid configuration",
	})))
	require.Len(t, *events, 1)
	require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "2", nil)))
	require.Len(t, *events, 1)

	send := func(nonce string, names ...string) {
		resources := make([]*discoveryv3.Resource, 0, len(names))
		for _, name := range names {
			resources = append(resources, &discoveryv3.Resource{Name: name})
		}
		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl: resourcev3.ListenerType, Nonce: nonce, SystemVersionInfo: snapshot.GetVersion(resourcev3.ListenerType),
			Resources: resources,
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, nonce, nil)))
	}
	send("3", "listener-B")
	require.Len(t, *events, 1)
	send("4", "listener-A", "listener-B")
	require.Len(t, *events, 2)
	require.Nil(t, (*events)[1].summary)
}

func TestNACKOverlappingStreamCloseCleansOrphanedStreamNACKs(t *testing.T) {
	t.Run("closing old stream clears NACK for deleted resource not seen by new stream", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))
		sendDeltaListenerResp(t, sc, "1", []string{"listener-A"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "bad listener-A",
		})))
		require.Len(t, *events, 1)

		// Reconnecting stream 2 only receives listener-B (listener-A was already removed from snapshot).
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "", nil)))
		sc.OnStreamDeltaResponse(ctx, 2, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.ListenerType,
			Nonce:     "1",
			Resources: []*discoveryv3.Resource{{Name: "listener-B"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "1", nil)))
		require.Len(t, *events, 1)

		// When old stream 1 finally closes (nodeFrequency drops 2 -> 1), its orphaned NACK must clear.
		sc.OnDeltaStreamClosed(ctx, 1, node)
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("closing old SotW stream preserves NACK also reported by active stream", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "still broken",
		})))
		require.Len(t, *events, 1)

		require.NoError(t, sc.OnStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "still broken",
		})))
		sc.OnStreamClosed(ctx, 1, node)

		require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
		require.Len(t, *events, 1)

		sc.OnStreamClosed(ctx, 2, node)
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("closing newer SotW stream first preserves NACK on still-open older stream", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		require.NoError(t, sc.OnStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamRequest(ctx, 1, sotwReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "still broken",
		})))
		require.Len(t, *events, 1)

		require.NoError(t, sc.OnStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamRequest(ctx, 2, sotwReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "still broken",
		})))

		// Second stream closes first while first stream remains open and un-ACKed.
		sc.OnStreamClosed(ctx, 2, node)
		require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
		require.Len(t, *events, 1)

		sc.OnStreamClosed(ctx, 1, node)
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("Delta overlapping streams preserve NACK in both close orders", func(t *testing.T) {
		for _, closeFirst := range []int64{2, 1} {
			closeSecond := int64(1)
			if closeFirst == 1 {
				closeSecond = 2
			}
			sc, events := newNACKTestCache(t)
			node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
			ctx := context.Background()

			for _, sid := range []int64{1, 2} {
				require.NoError(t, sc.OnDeltaStreamOpen(ctx, sid, ""))
				require.NoError(t, sc.OnStreamDeltaRequest(ctx, sid, deltaListenerReq(node, "", nil)))
				sc.OnStreamDeltaResponse(ctx, sid, nil, &discoveryv3.DeltaDiscoveryResponse{
					TypeUrl:   resourcev3.ListenerType,
					Nonce:     "1",
					Resources: []*discoveryv3.Resource{{Name: "listener-A"}},
				})
				require.NoError(t, sc.OnStreamDeltaRequest(ctx, sid, deltaListenerReq(node, "1", &statusv3.Status{
					Code:    13,
					Message: "Error adding listener-A: bad",
				})))
			}
			require.Len(t, *events, 1)

			sc.OnDeltaStreamClosed(ctx, closeFirst, node)
			require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
			require.Len(t, *events, 1)

			sc.OnDeltaStreamClosed(ctx, closeSecond, node)
			require.Len(t, *events, 2)
			require.Nil(t, (*events)[1].summary)
		}
	})

	t.Run("delayed ACK from older stream does not wipe NACK on newer stream", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()

		// Stream 1 opens and receives an earlier valid response (nonce "5").
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "", nil)))
		sendDeltaListenerResp(t, sc, "5", []string{"listener-A"}, nil)

		// Newer stream 2 opens and NACKs a broken update for listener-A.
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 2, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "", nil)))
		sc.OnStreamDeltaResponse(ctx, 2, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.ListenerType,
			Nonce:     "1",
			Resources: []*discoveryv3.Resource{{Name: "listener-A"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 2, deltaListenerReq(node, "1", &statusv3.Status{
			Code:    13,
			Message: "Error adding listener-A: broken",
		})))
		require.Len(t, *events, 1)

		// Delayed ACK arriving on older stream 1 must not clear newer stream 2's active NACK.
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, deltaListenerReq(node, "5", nil)))
		require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
		require.Len(t, *events, 1)

		// Likewise, a SotW ACK or partial-repair/unsubscribe on an older stream leaves newer stream NACKs intact.
		sendDeltaListenerResp(t, sc, "6", []string{"listener-A", "listener-C"}, nil)
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.ListenerType,
			ResponseNonce:            "6",
			ResourceNamesUnsubscribe: []string{"listener-A"},
			ErrorDetail:              &statusv3.Status{Code: 13, Message: "Error adding listener-C: bad"},
		}))
		sc.OnDeltaStreamClosed(ctx, 1, node)
		require.NotNil(t, sc.summarizeNACKs(testNACKIRKey))
		require.Contains(t, sc.summarizeNACKs(testNACKIRKey).Message, "listener-A: broken")
	})
}

func TestDeltaNACKClearedOnResourceUnsubscribe(t *testing.T) {
	t.Run("unsubscribe with empty nonce clears NACK", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:    node,
			TypeUrl: resourcev3.RouteType,
		}))

		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.RouteType,
			Nonce:     "1",
			Resources: []*discoveryv3.Resource{{Name: "default/gw/http"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:          node,
			TypeUrl:       resourcev3.RouteType,
			ResponseNonce: "1",
			ErrorDetail:   &statusv3.Status{Code: 13, Message: "bad route"},
		}))
		require.Len(t, *events, 1)

		// For non-wildcard RDS/EDS/SDS resources, Envoy unsubscribes with empty response_nonce
		// after the listener drops the route reference.
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.RouteType,
			ResourceNamesUnsubscribe: []string{"default/gw/http"},
		}))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("combined ACK and unsubscribe clears both in one notification", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:    node,
			TypeUrl: resourcev3.RouteType,
		}))

		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl: resourcev3.RouteType,
			Nonce:   "1",
			Resources: []*discoveryv3.Resource{
				{Name: "route-A"},
				{Name: "route-B"},
			},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:          node,
			TypeUrl:       resourcev3.RouteType,
			ResponseNonce: "1",
			ErrorDetail:   &statusv3.Status{Code: 13, Message: "generic route error"},
		}))
		require.Len(t, *events, 1)

		// Next request ACKs route-A and unsubscribes from route-B simultaneously.
		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.RouteType,
			Nonce:     "2",
			Resources: []*discoveryv3.Resource{{Name: "route-A"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.RouteType,
			ResponseNonce:            "2",
			ResourceNamesUnsubscribe: []string{"route-B"},
		}))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
	})

	t.Run("combined NACK and unsubscribe retires unsubscribed resource while recording new NACK", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:    node,
			TypeUrl: resourcev3.RouteType,
		}))

		// Reject route-A on nonce "1".
		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.RouteType,
			Nonce:     "1",
			Resources: []*discoveryv3.Resource{{Name: "route-A"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:          node,
			TypeUrl:       resourcev3.RouteType,
			ResponseNonce: "1",
			ErrorDetail:   &statusv3.Status{Code: 13, Message: "Error adding route-A: bad"},
		}))
		require.Len(t, *events, 1)

		// Next request simultaneously NACKs route-B (even with a generic error across [route-A, route-B])
		// and unsubscribes from route-A.
		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl: resourcev3.RouteType,
			Nonce:   "2",
			Resources: []*discoveryv3.Resource{
				{Name: "route-A"},
				{Name: "route-B"},
			},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.RouteType,
			ResponseNonce:            "2",
			ResourceNamesUnsubscribe: []string{"route-A"},
			ErrorDetail:              &statusv3.Status{Code: 13, Message: "generic route rejection"},
		}))
		require.Len(t, *events, 2)
		require.NotNil(t, (*events)[1].summary)
		require.Contains(t, (*events)[1].summary.Message, "generic route rejection")

		// Repairing and ACKing only route-B must clear all NACKs because route-A was unsubscribed.
		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.RouteType,
			Nonce:     "3",
			Resources: []*discoveryv3.Resource{{Name: "route-B"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:          node,
			TypeUrl:       resourcev3.RouteType,
			ResponseNonce: "3",
		}))
		require.Len(t, *events, 3)
		require.Nil(t, (*events)[2].summary)
	})

	t.Run("NACK and unsubscribe for the same single resource leaves no stuck rejection", func(t *testing.T) {
		sc, events := newNACKTestCache(t)
		node := &corev3.Node{Id: "pod-1", Cluster: testNACKIRKey}
		ctx := context.Background()
		require.NoError(t, sc.OnDeltaStreamOpen(ctx, 1, ""))
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:    node,
			TypeUrl: resourcev3.RouteType,
		}))

		// Case 1: no prior NACK — simultaneous NACK + unsubscribe of route-A does not record a NACK or leak empty maps.
		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.RouteType,
			Nonce:     "1",
			Resources: []*discoveryv3.Resource{{Name: "route-A"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.RouteType,
			ResponseNonce:            "1",
			ResourceNamesUnsubscribe: []string{"route-A"},
			ErrorDetail:              &statusv3.Status{Code: 13, Message: "Error adding route-A: bad"},
		}))
		require.Empty(t, *events)
		require.Empty(t, sc.nacks)

		// Case 2: prior NACK on route-A — subsequent NACK + unsubscribe of route-A clears the active NACK cleanly.
		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.RouteType,
			Nonce:     "2",
			Resources: []*discoveryv3.Resource{{Name: "route-A"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:          node,
			TypeUrl:       resourcev3.RouteType,
			ResponseNonce: "2",
			ErrorDetail:   &statusv3.Status{Code: 13, Message: "Error adding route-A: bad"},
		}))
		require.Len(t, *events, 1)
		require.NotNil(t, (*events)[0].summary)

		sc.OnStreamDeltaResponse(ctx, 1, nil, &discoveryv3.DeltaDiscoveryResponse{
			TypeUrl:   resourcev3.RouteType,
			Nonce:     "3",
			Resources: []*discoveryv3.Resource{{Name: "route-A"}},
		})
		require.NoError(t, sc.OnStreamDeltaRequest(ctx, 1, &discoveryv3.DeltaDiscoveryRequest{
			Node:                     node,
			TypeUrl:                  resourcev3.RouteType,
			ResponseNonce:            "3",
			ResourceNamesUnsubscribe: []string{"route-A"},
			ErrorDetail:              &statusv3.Status{Code: 13, Message: "Error adding route-A: still bad"},
		}))
		require.Len(t, *events, 2)
		require.Nil(t, (*events)[1].summary)
		require.Empty(t, sc.nacks)
	})
}
