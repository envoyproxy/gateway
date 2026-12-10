// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package publisher

import (
	"context"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"github.com/telepresenceio/watchable"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
	corev1 "k8s.io/api/core/v1"
	ktypes "k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/endpoint"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/xds/cache"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

const testSnapshotKey = "default/gateway"

var testBackend = ir.ServiceKey{Kind: "Service", Namespace: "default", Name: "orders"}

func fullEndpointResult(t *testing.T, revision uint64, address string, weight uint32) *fullPublication {
	t.Helper()
	var endpoints []*ir.DestinationEndpoint
	var hosts []*endpointv3.LbEndpoint
	if address != "" {
		endpoints = []*ir.DestinationEndpoint{{Host: address, Port: 8080}}
		hosts = []*endpointv3.LbEndpoint{{HostIdentifier: &endpointv3.LbEndpoint_Endpoint{Endpoint: &endpointv3.Endpoint{
			Address: &corev3.Address{Address: &corev3.Address_SocketAddress{SocketAddress: &corev3.SocketAddress{
				Address: address, PortSpecifier: &corev3.SocketAddress_PortValue{PortValue: 8080},
			}}},
		}}, LoadBalancingWeight: wrapperspb.UInt32(1)}}
	}
	assignment := &endpointv3.ClusterLoadAssignment{ClusterName: "orders", Endpoints: []*endpointv3.LocalityLbEndpoints{{
		LbEndpoints: hosts, LoadBalancingWeight: wrapperspb.UInt32(weight),
	}}}
	snapshot, err := cache.PrepareSnapshot(context.Background(), types.XdsResources{
		resourcev3.EndpointType: {assignment}, resourcev3.RouteType: {&routev3.RouteConfiguration{Name: "route"}},
	})
	require.NoError(t, err)
	return &fullPublication{
		ctx: context.Background(), snapshot: snapshot,
		endpointContexts: types.EndpointContexts{"orders": {Settings: []*ir.DestinationSetting{{
			Name: "backend", Weight: new(weight), Endpoints: endpoints, AddressType: new(ir.IP),
			EndpointSource: &ir.EndpointSource{Service: testBackend, PortName: "http", Protocol: "TCP", Revision: revision},
		}}}},
	}
}

func endpointUpdate(revision uint64, address string) *endpoint.BackendEndpoints {
	var endpoints []*ir.DestinationEndpoint
	if address != "" {
		endpoints = []*ir.DestinationEndpoint{{Host: address, Port: 8080}}
	}
	return &endpoint.BackendEndpoints{
		Backend: testBackend, Revision: revision,
		EndpointsByPort: map[endpoint.Port][]*ir.DestinationEndpoint{{Name: "http", Protocol: corev1.ProtocolTCP}: endpoints},
	}
}

func testPublisher(t *testing.T) (*Publisher, *[]*cachev3.Snapshot) {
	t.Helper()
	var installed []*cachev3.Snapshot
	p := New(context.Background(), nil, func(_ string, _ ktypes.NamespacedName, snapshot *cachev3.Snapshot, _ context.Context) error {
		installed = append(installed, snapshot)
		return nil
	}, logging.DefaultLogger(io.Discard, egv1a1.LogLevelError))
	return p, &installed
}

// sendEndpointUpdates hands updates to the publisher the way Run does, in
// order and coalesced per backend.
func sendEndpointUpdates(p *Publisher, updates ...*endpoint.BackendEndpoints) {
	batch := make([]watchable.Update[ir.ServiceKey, *endpoint.BackendEndpoints], 0, len(updates))
	for _, update := range updates {
		batch = append(batch, watchable.Update[ir.ServiceKey, *endpoint.BackendEndpoints]{Key: update.Backend, Value: update})
	}
	p.processEndpointUpdates(message.CoalesceUpdates(p.log, batch))
}

func applyFull(p *Publisher, publication *fullPublication) {
	p.processFullResults(watchable.Update[string, *fullPublication]{Key: testSnapshotKey, Value: publication, Delete: publication.snapshot == nil})
}

// publishedSetting returns the one setting of a published cluster.
func publishedSetting(p *Publisher, key, cluster string) *ir.DestinationSetting {
	return p.publishedEndpoints.get(key)[cluster].Settings[0]
}

func publishedRevision(p *Publisher) uint64 {
	return publishedSetting(p, testSnapshotKey, "orders").EndpointSource.Revision
}

// publishedAddresses returns the addresses in the published orders assignment.
func publishedAddresses(p *Publisher) []string {
	hosts := assignmentOf(p.snapshots[testSnapshotKey]).Endpoints[0].LbEndpoints
	addresses := make([]string, 0, len(hosts))
	for _, host := range hosts {
		addresses = append(addresses, host.GetEndpoint().Address.GetSocketAddress().Address)
	}
	return addresses
}

func assignmentOf(snapshot *cachev3.Snapshot) *endpointv3.ClusterLoadAssignment {
	return snapshot.Resources[cachetypes.Endpoint].Items["orders"].Resource.(*endpointv3.ClusterLoadAssignment)
}

// TestPublisherConvergesToNewestEndpoints interleaves endpoint changes, config
// changes, full builds and fast updates in random order. A full result always
// sets the config, and only an empty transition can roll endpoints back. Once
// the full path catches up (rule 1), the newest endpoints and config are published.
func TestPublisherConvergesToNewestEndpoints(t *testing.T) {
	type state struct {
		revision uint64
		address  string
		weight   uint32
	}
	for seed := range uint64(500) {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // seeded on purpose so failures replay
			p, _ := testPublisher(t)
			current := state{revision: 1, address: "10.0.0.1", weight: 1}
			applyFull(p, fullEndpointResult(t, current.revision, current.address, current.weight))
			hasHosts := func() bool {
				return len(publishedSetting(p, testSnapshotKey, "orders").Endpoints) > 0
			}
			// The recorded endpoints must be the ones in the published snapshot.
			requireRecorded := func() {
				endpoints := publishedSetting(p, testSnapshotKey, "orders").Endpoints
				recorded := make([]string, 0, len(endpoints))
				for _, e := range endpoints {
					recorded = append(recorded, e.Host)
				}
				require.Equal(t, recorded, publishedAddresses(p))
			}
			// builds holds full builds that read Kubernetes but haven't published yet,
			// and fast holds the endpoint controller's updates not yet sent, both oldest first.
			var builds []state
			var fast []*endpoint.BackendEndpoints
			sendFast := func() {
				n := 1 + rng.IntN(len(fast))
				batch := fast[:n]
				fast = fast[n:]
				before := publishedRevision(p)
				sendEndpointUpdates(p, batch...)
				require.GreaterOrEqual(t, publishedRevision(p), before, "a fast update rolled endpoints back")
				requireRecorded()
			}
			finishBuild := func() {
				build := builds[0]
				builds = builds[1:]
				before, hadHosts := publishedRevision(p), hasHosts()
				applyFull(p, fullEndpointResult(t, build.revision, build.address, build.weight))
				require.Equal(t, build.weight, assignmentOf(p.snapshots[testSnapshotKey]).Endpoints[0].LoadBalancingWeight.Value)
				if hadHosts && build.address != "" {
					require.GreaterOrEqual(t, publishedRevision(p), before, "a full result rolled endpoints back")
				}
				requireRecorded()
			}
			for range 30 {
				switch rng.IntN(5) {
				case 0: // The Service's endpoints change, sometimes to none.
					current.revision++
					current.address = ""
					if rng.IntN(5) != 0 {
						current.address = fmt.Sprintf("10.0.0.%d", current.revision)
					}
					fast = append(fast, endpointUpdate(current.revision, current.address))
				case 1: // A config change only the full path sees.
					current.weight++
				case 2:
					builds = append(builds, current)
				case 3:
					if len(builds) > 0 {
						finishBuild()
					}
				case 4:
					if len(fast) > 0 {
						sendFast()
					}
				}
			}
			// Rule 1: a full build always follows the last change.
			builds = append(builds, current)
			for len(builds) > 0 || len(fast) > 0 {
				if len(fast) > 0 && (len(builds) == 0 || rng.IntN(2) == 0) {
					sendFast()
				} else {
					finishBuild()
				}
			}
			require.Equal(t, current.revision, publishedRevision(p))
			require.Equal(t, current.weight, assignmentOf(p.snapshots[testSnapshotKey]).Endpoints[0].LoadBalancingWeight.Value)
			if current.address == "" {
				require.Empty(t, publishedAddresses(p))
			} else {
				require.Equal(t, []string{current.address}, publishedAddresses(p))
			}
		})
	}
}

func TestPublisherTracksEachConsumerSeparately(t *testing.T) {
	p, _ := testPublisher(t)
	full := fullEndpointResult(t, 1, "10.0.0.1", 1)
	empty := fullEndpointResult(t, 1, "", 1)
	secondAssignment := proto.Clone(assignmentOf(empty.snapshot)).(*endpointv3.ClusterLoadAssignment)
	secondAssignment.ClusterName = "empty"
	var err error
	full.snapshot, err = cache.PrepareSnapshot(context.Background(), types.XdsResources{resourcev3.EndpointType: {assignmentOf(full.snapshot), secondAssignment}})
	require.NoError(t, err)
	full.endpointContexts["empty"] = empty.endpointContexts["orders"]
	applyFull(p, full)
	sendEndpointUpdates(p, endpointUpdate(2, "10.0.0.2"))
	require.Equal(t, uint64(2), publishedRevision(p))
	require.Equal(t, uint64(1), publishedSetting(p, testSnapshotKey, "empty").EndpointSource.Revision)
	require.Empty(t, publishedSetting(p, testSnapshotKey, "empty").Endpoints)
}

// TestPublisherFastUpdateKeepsBackendIndex checks that a fast update leaves the
// backend index as it was, since it stores contexts without reindexing.
func TestPublisherFastUpdateKeepsBackendIndex(t *testing.T) {
	p, _ := testPublisher(t)
	applyFull(p, fullEndpointResult(t, 1, "10.0.0.1", 1))
	before := maps.Clone(p.publishedEndpoints.clustersByBackend)
	sendEndpointUpdates(p, endpointUpdate(2, "10.0.0.2"))
	require.Equal(t, uint64(2), publishedRevision(p))
	require.Equal(t, before, p.publishedEndpoints.clustersByBackend)
}

func TestPublisherNoClusterDropsPreviouslyPublishedInputs(t *testing.T) {
	p, _ := testPublisher(t)
	require.Empty(t, p.publishedEndpoints.clustersByBackend)
	applyFull(p, fullEndpointResult(t, 1, "10.0.0.1", 1))
	require.Contains(t, p.publishedEndpoints.clustersByBackend, testBackend)
	// A full translation can replace forwarding with a direct response.
	snapshot, err := cache.PrepareSnapshot(context.Background(), types.XdsResources{resourcev3.RouteType: {&routev3.RouteConfiguration{Name: "direct-response"}}})
	require.NoError(t, err)
	applyFull(p, &fullPublication{ctx: t.Context(), snapshot: snapshot})
	require.NotContains(t, p.publishedEndpoints.clustersByBackend, testBackend)
	sendEndpointUpdates(p, endpointUpdate(2, "10.0.0.2"))
	require.Same(t, snapshot, p.snapshots[testSnapshotKey])
	require.Empty(t, p.publishedEndpoints.get(testSnapshotKey))
}

func TestPublisherSharedBackendAcrossKeys(t *testing.T) {
	p, _ := testPublisher(t)
	installed := make(map[string][]*cachev3.Snapshot)
	p.publishSnapshot = func(key string, _ ktypes.NamespacedName, snapshot *cachev3.Snapshot, _ context.Context) error {
		installed[key] = append(installed[key], snapshot)
		return nil
	}
	const otherKey = "default/other"
	applyFull(p, fullEndpointResult(t, 1, "10.0.0.1", 1))
	p.processFullResults(watchable.Update[string, *fullPublication]{Key: otherKey, Value: fullEndpointResult(t, 1, "10.0.0.1", 3)})
	sendEndpointUpdates(p, endpointUpdate(2, "10.0.0.2"))
	for key, weight := range map[string]uint32{testSnapshotKey: 1, otherKey: 3} {
		require.Len(t, installed[key], 2)
		require.Equal(t, uint64(2), publishedSetting(p, key, "orders").EndpointSource.Revision)
		assignment := assignmentOf(p.snapshots[key])
		require.Equal(t, "10.0.0.2", assignment.Endpoints[0].LbEndpoints[0].GetEndpoint().Address.GetSocketAddress().Address)
		require.Equal(t, weight, assignment.Endpoints[0].LoadBalancingWeight.Value)
	}

	applyFull(p, &fullPublication{ctx: t.Context()})
	require.NotContains(t, p.snapshots, testSnapshotKey)
	require.Contains(t, p.publishedEndpoints.clustersByBackend[testBackend], otherKey)
	sendEndpointUpdates(p, endpointUpdate(3, "10.0.0.3"))
	require.Len(t, installed[testSnapshotKey], 3, "the deleted key must not receive endpoint publications")
	require.Nil(t, installed[testSnapshotKey][2])
	require.Len(t, installed[otherKey], 3)
	require.Equal(t, uint64(3), publishedSetting(p, otherKey, "orders").EndpointSource.Revision)

	p.processFullResults(watchable.Update[string, *fullPublication]{Key: otherKey, Value: &fullPublication{ctx: t.Context()}, Delete: true})
	require.Empty(t, p.snapshots)
	require.Empty(t, p.publishedEndpoints.byKey)
	require.Empty(t, p.publishedEndpoints.clustersByBackend)
}

func TestPublisherValidationFailurePreservesPublishedState(t *testing.T) {
	p, installed := testPublisher(t)
	applyFull(p, fullEndpointResult(t, 1, "10.0.0.1", 1))
	update := endpointUpdate(2, "bad address")
	// An invalid port is rejected by Envoy protobuf validation.
	update.EndpointsByPort[endpoint.Port{Name: "http", Protocol: corev1.ProtocolTCP}][0].Port = 70000
	sendEndpointUpdates(p, update)
	require.Len(t, *installed, 1)
	require.Equal(t, uint64(1), publishedRevision(p))
}

func TestPublisherSerializesRefreshAndFullPublication(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var updates watchable.Map[ir.ServiceKey, *endpoint.BackendEndpoints]
	defer updates.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	installed := make(chan *cachev3.Snapshot, 4)
	first := true
	publisher := New(ctx, updates.Subscribe(ctx), func(_ string, _ ktypes.NamespacedName, snapshot *cachev3.Snapshot, _ context.Context) error {
		if first {
			first = false
			close(entered)
			<-release
		}
		installed <- snapshot
		return nil
	}, logging.DefaultLogger(io.Discard, egv1a1.LogLevelError))
	done := make(chan struct{})
	go func() { publisher.Run(); close(done) }()
	require.NoError(t, publisher.enqueueFullResult("gateway", fullEndpointResult(t, 1, "10.0.0.1", 1)))
	<-entered
	updates.Store(testBackend, endpointUpdate(2, "10.0.0.2"))
	require.NoError(t, publisher.enqueueFullResult("gateway", fullEndpointResult(t, 1, "10.0.0.1", 3)))
	close(release)
	var last *cachev3.Snapshot
	for range 3 {
		select {
		case last = <-installed:
		case <-time.After(5 * time.Second):
			t.Fatal("publisher did not process full and fast publications")
		}
	}
	assignment := assignmentOf(last)
	require.Equal(t, "10.0.0.2", assignment.Endpoints[0].LbEndpoints[0].GetEndpoint().Address.GetSocketAddress().Address)
	require.Equal(t, uint32(3), assignment.Endpoints[0].LoadBalancingWeight.Value)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("publisher did not stop")
	}
	require.Empty(t, publisher.publishedEndpoints.clustersByBackend)
}

func TestPublisherCancellationUnblocksFullQueue(t *testing.T) {
	p, _ := testPublisher(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p.ctx = ctx
	full := fullEndpointResult(t, 1, "10.0.0.1", 1)
	for range cap(p.fullResults) {
		require.NoError(t, p.enqueueFullResult(testSnapshotKey, full))
	}
	started := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(started)
		result <- p.enqueueFullResult("other", full)
	}()
	<-started
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not unblock submission to the full queue")
	}
	require.ErrorIs(t, p.enqueueFullResult("other", full), context.Canceled)
}
