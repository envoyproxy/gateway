// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

// This file contains code derived from Contour,
// https://github.com/projectcontour/contour
// from the source file
// https://github.com/projectcontour/contour/blob/main/internal/xds/v3/snapshotter.go
// and is provided here subject to the following:
// Copyright Project Contour Authors
// SPDX-License-Identifier: Apache-2.0

package cache

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	serverv3 "github.com/envoyproxy/go-control-plane/pkg/server/v3"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	ktypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"

	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/metrics"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

var (
	Hash   = cachev3.IDHash{}
	tracer = otel.Tracer("envoy-gateway/xds/snapshotcache")
)

// SnapshotCacheWithCallbacks uses the go-control-plane SimpleCache to store snapshots of
// Envoy resources, sliced by Node ID so that we can do incremental xDS properly.
// It does this by also implementing callbacks to make sure that the cache is kept
// up to date for each new node.
//
// Having the cache also implement the callbacks is a little bit hacky, but it makes sure
// that all the required bookkeeping happens.
// TODO(youngnick): Talk to the go-control-plane maintainers and see if we can upstream
// this in a better way.
type SnapshotCacheWithCallbacks interface {
	cachev3.SnapshotCache
	serverv3.Callbacks
	// GenerateNewSnapshot publishes resources for irKey on behalf of serviceAccount.
	// A nil resources deletes the snapshot and the service account binding of irKey.
	GenerateNewSnapshot(irKey string, serviceAccount ktypes.NamespacedName, resources types.XdsResources, ctx context.Context) error
	// PublishSnapshot publishes a prepared snapshot like GenerateNewSnapshot.
	PublishSnapshot(irKey string, serviceAccount ktypes.NamespacedName, snapshot *cachev3.Snapshot, ctx context.Context) error
	SnapshotHasIrKey(string) bool
	GetIrKeys() []string
	// ServiceAccountBinding returns the binding of the latest snapshot published for irKey.
	ServiceAccountBinding(irKey string) (ServiceAccountBinding, bool)
	// ServiceAccountBindingForVersion returns the binding the snapshot version of irKey was published under.
	ServiceAccountBindingForVersion(irKey, version string) (ServiceAccountBinding, bool)
	// SetOnNACKChange registers a callback invoked whenever the active xDS NACK state for an irKey changes.
	// The callback is invoked synchronously while holding the snapshot cache lock, so implementations must
	// be non-blocking and must not call back into the cache.
	SetOnNACKChange(fn OnNACKChangeFunc)
}

type snapshotMap map[string]*cachev3.Snapshot

type nodeInfoMap map[int64]*corev3.Node

type nodeFrequencyMap map[string]int

type streamDurationMap map[int64]time.Time

type snapshotCache struct {
	cachev3.SnapshotCache
	// streamIDNodeInfo and deltaStreamIDNodeInfo track the node of each SotW and
	// delta stream. They must be kept apart: go-control-plane numbers SotW and delta
	// streams with separate counters, so a SotW and a delta stream routinely share an ID.
	streamIDNodeInfo      nodeInfoMap
	deltaStreamIDNodeInfo nodeInfoMap
	nodeFrequency         nodeFrequencyMap
	streamDuration        streamDurationMap
	deltaStreamDuration   streamDurationMap
	lastSnapshot          snapshotMap
	nacks                 irNACKMap
	ackedPubSeq           ackedPubSeqMap
	publications          publicationHistoryMap
	streamOpenSeq         streamSeqMap
	nextEventSeq          uint64
	sotwResponses         sotwResponseMap
	deltaResponses        deltaResponseMap
	deltaSubscriptions    deltaSubscriptionMap
	snapshotDeletedAt     map[streamKey]uint64
	onNACKChange          OnNACKChangeFunc
	log                   *zap.SugaredLogger
	mu                    sync.Mutex

	// bindings is guarded by bindingsMu rather than mu: it is read on the
	// response path, which must not wait for a snapshot update that is
	// itself blocked handing a response to that path.
	bindingsMu   sync.RWMutex
	bindings     map[string]*irKeyBinding
	bindingEpoch uint64
}

// PublishSnapshot installs an already prepared immutable snapshot for irKey on
// behalf of serviceAccount. A nil snapshot removes the IR key and its service
// account binding while sending an empty snapshot to its connected Envoys.
func (s *snapshotCache) PublishSnapshot(irKey string, serviceAccount ktypes.NamespacedName, snapshot *cachev3.Snapshot, ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	deleted := snapshot == nil
	if deleted {
		delete(s.lastSnapshot, irKey)
		delete(s.publications, irKey)
		s.markSnapshotDeleted(irKey)
		s.clearIRKeyNACKs(irKey)
		var err error
		snapshot, err = PrepareSnapshot(ctx, nil)
		if err != nil {
			return err
		}
	} else {
		s.recordSnapshotPublication(irKey, snapshot)
		s.lastSnapshot[irKey] = snapshot
	}
	// Bind before handing the snapshot to any node, so no response for it
	// can be sent before its binding is known.
	s.bindSnapshot(irKey, serviceAccount, snapshotVersions(snapshot), deleted)

	var errs error
	for _, node := range s.getNodeIDs(irKey) {
		s.log.Debugf("Generating a snapshot with Node %s", node)
		if err := s.SetSnapshot(ctx, node, snapshot); err != nil {
			errs = errors.Join(errs, err)
			xdsSnapshotUpdateTotal.WithFailure(metrics.ReasonError, nodeIDLabel.Value(node)).Increment()
		} else {
			xdsSnapshotUpdateTotal.WithSuccess(nodeIDLabel.Value(node)).Increment()
		}
	}
	return errs
}

// snapshotVersions returns the distinct resource type versions of a snapshot.
// Responses carry the version of their type, and a snapshot with fast endpoint
// updates has a newer endpoint version than its other types.
func snapshotVersions(snapshot *cachev3.Snapshot) []string {
	var versions []string
	for _, resources := range snapshot.Resources {
		if resources.Version != "" && !slices.Contains(versions, resources.Version) {
			versions = append(versions, resources.Version)
		}
	}
	return versions
}

// GenerateNewSnapshot takes a table of resources (the output from the IR->xDS
// translator), builds a snapshot and publishes it for serviceAccount. Nil
// resources delete the snapshot and the service account binding of irKey.
func (s *snapshotCache) GenerateNewSnapshot(irKey string, serviceAccount ktypes.NamespacedName, resources types.XdsResources, ctx context.Context) error {
	_, span := tracer.Start(ctx, "SnapshotCache.GenerateNewSnapshot")
	defer span.End()

	var snapshot *cachev3.Snapshot
	if resources != nil {
		var err error
		if snapshot, err = PrepareSnapshot(ctx, resources); err != nil {
			return err
		}
	}
	return s.PublishSnapshot(irKey, serviceAccount, snapshot, ctx)
}

// PrepareSnapshot builds a snapshot and its delta xDS hashes, so the work is done
// before taking the cache lock. The version is a UUID, prefixed with the trace ID
// when ctx carries a trace to tie a proxy's version_info to the translation.
// Versions must be unique per snapshot, since authorization is keyed by the
// version a response carries; a trace can span several updates of an irKey.
func PrepareSnapshot(ctx context.Context, resources types.XdsResources) (*cachev3.Snapshot, error) {
	version := string(uuid.NewUUID())
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		version = sc.TraceID().String() + "-" + version
	}
	snapshot, err := cachev3.NewSnapshot(version, resources)
	if err == nil {
		// NewSnapshot leaves absent resource types with an empty version. Give
		// them a version too so a response removing the last resource of a type
		// can be correlated with the publication that produced it.
		for i := range snapshot.Resources {
			snapshot.Resources[i].Version = version
		}
		err = snapshot.ConstructVersionMap()
	}
	if err != nil {
		xdsSnapshotCreateTotal.WithFailure(metrics.ReasonError).Increment()
		return nil, err
	}
	xdsSnapshotCreateTotal.WithSuccess().Increment()
	return snapshot, nil
}

// ReplaceEndpoints returns a copy of the snapshot with the given endpoints swapped
// in. Everything else is reused as is.
func ReplaceEndpoints(snapshot *cachev3.Snapshot, replacements map[string]*endpointv3.ClusterLoadAssignment) (*cachev3.Snapshot, error) {
	if len(replacements) == 0 {
		return snapshot, nil
	}
	var updated *cachev3.Snapshot
	for name, assignment := range replacements {
		if _, found := snapshot.Resources[cachetypes.Endpoint].Items[name]; !found {
			return nil, fmt.Errorf("endpoint assignment %q is not in the current snapshot", name)
		}
		data, err := cachev3.MarshalResource(assignment)
		if err != nil {
			return nil, err
		}
		hash := cachev3.HashResource(data)
		// Skip an unchanged assignment, such as one rebuilt because another port
		// of the same Service changed, so a no-op update isn't published.
		if snapshot.VersionMap[resourcev3.EndpointType][name] == hash {
			continue
		}
		if updated == nil {
			copy := *snapshot
			updated = &copy
			updated.Resources[cachetypes.Endpoint].Items = maps.Clone(snapshot.Resources[cachetypes.Endpoint].Items)
			updated.Resources[cachetypes.Endpoint].Version = string(uuid.NewUUID())
			updated.VersionMap = maps.Clone(snapshot.VersionMap)
			updated.VersionMap[resourcev3.EndpointType] = maps.Clone(snapshot.VersionMap[resourcev3.EndpointType])
		}
		updated.Resources[cachetypes.Endpoint].Items[name] = cachetypes.ResourceWithTTL{Resource: assignment}
		updated.VersionMap[resourcev3.EndpointType][name] = hash
	}
	if updated == nil {
		return snapshot, nil
	}
	return updated, nil
}

// NewSnapshotCache gives you a fresh SnapshotCache.
// It needs a logger that supports the go-control-plane
// required interface (Debugf, Infof, Warnf, and Errorf).
func NewSnapshotCache(ads bool, logger logging.Logger) SnapshotCacheWithCallbacks {
	// Set up the nasty wrapper hack.
	wrappedLogger := logger.Sugar()
	return &snapshotCache{
		SnapshotCache:         cachev3.NewSnapshotCache(ads, &Hash, wrappedLogger),
		log:                   wrappedLogger,
		lastSnapshot:          make(snapshotMap),
		nacks:                 make(irNACKMap),
		ackedPubSeq:           make(ackedPubSeqMap),
		publications:          make(publicationHistoryMap),
		streamOpenSeq:         make(streamSeqMap),
		sotwResponses:         make(sotwResponseMap),
		deltaResponses:        make(deltaResponseMap),
		bindings:              make(map[string]*irKeyBinding),
		streamIDNodeInfo:      make(nodeInfoMap),
		deltaStreamIDNodeInfo: make(nodeInfoMap),
		nodeFrequency:         make(nodeFrequencyMap),
		streamDuration:        make(streamDurationMap),
		deltaStreamDuration:   make(streamDurationMap),
	}
}

// getNodeIDs retrieves the node ids of the SotW and delta streams whose
// cluster field matches the ir key
func (s *snapshotCache) getNodeIDs(irKey string) []string {
	var nodeIDs []string
	for _, nodes := range []nodeInfoMap{s.streamIDNodeInfo, s.deltaStreamIDNodeInfo} {
		for _, node := range nodes {
			if node != nil && node.Cluster == irKey {
				nodeIDs = append(nodeIDs, node.Id)
			}
		}
	}

	return nodeIDs
}

// OnStreamOpen and the other OnStream* functions implement the callbacks for the
// state-of-the-world stream types.
func (s *snapshotCache) OnStreamOpen(_ context.Context, streamID int64, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.streamIDNodeInfo[streamID] = nil
	s.streamDuration[streamID] = time.Now()
	s.registerStreamOpen(streamKey{id: streamID, isDelta: false})

	return nil
}

func (s *snapshotCache) OnStreamClosed(_ context.Context, streamID int64, node *corev3.Node) {
	// TODO: something with the node?
	s.mu.Lock()
	defer s.mu.Unlock()

	if (node == nil || node.Id == "") && s.streamIDNodeInfo[streamID] != nil {
		node = s.streamIDNodeInfo[streamID]
	}

	if startTime, ok := s.streamDuration[streamID]; ok {
		streamDuration := time.Since(startTime)
		xdsStreamDurationSeconds.With(
			streamIDLabel.Value(strconv.FormatInt(streamID, 10)),
			nodeIDLabel.Value(node.GetId()),
			isDeltaStreamLabel.Value("false"),
		).Record(streamDuration.Seconds())
	}

	delete(s.streamIDNodeInfo, streamID)
	delete(s.streamDuration, streamID)
	delete(s.sotwResponses, streamID)
	sk := streamKey{id: streamID, isDelta: false}
	defer delete(s.streamOpenSeq, sk)
	defer delete(s.snapshotDeletedAt, sk)

	if node.GetId() == "" {
		return
	}

	s.nodeFrequency[node.Id] -= 1
	if s.nodeFrequency[node.Id] <= 0 {
		delete(s.nodeFrequency, node.Id)
		s.clearNodeNACKs(node.Id)

		// Only snapshots for nodes with active connections are updated, we need to clear
		// the snapshot for this node so it doesn't get stale data when it reconnects.
		s.ClearSnapshot(node.Id)
	} else {
		s.clearStreamNACKs(node.Id, sk)
		s.pruneAckHistory(node.GetCluster())
	}
}

func (s *snapshotCache) OnStreamRequest(_ context.Context, streamID int64, req *discoveryv3.DiscoveryRequest) error {
	s.mu.Lock()
	// We could do this a little earlier than the defer, since the last half of this func is only logging
	// but that seemed like a premature optimization.
	defer s.mu.Unlock()

	// It's possible that only the first discovery request will have a node ID set.
	// We also need to save the node ID to the node list anyway.
	// So check if we have a nodeID for this stream already, then set it if not.
	if s.streamIDNodeInfo[streamID] == nil {
		if req.GetNode().GetId() == "" {
			return fmt.Errorf("couldn't get the node ID from the first discovery request on stream %d", streamID)
		}
		s.log.Debugf("First discovery request on stream %d, got nodeID %s", streamID, req.Node.Id)
		s.streamIDNodeInfo[streamID] = req.Node
		s.nodeFrequency[req.Node.Id] += 1
	}
	nodeID := s.streamIDNodeInfo[streamID].Id
	cluster := s.streamIDNodeInfo[streamID].Cluster

	var nodeVersion string

	var errorCode int32
	var errorMessage string

	// If no snapshot has been generated yet, we can't do anything, so don't mess with this request.
	// go-control-plane will respond with an empty response, then send an update when a snapshot is generated.
	if s.lastSnapshot[cluster] == nil {
		return nil
	}

	_, err := s.GetSnapshot(nodeID)
	if err != nil {
		err = s.SetSnapshot(context.TODO(), nodeID, s.lastSnapshot[cluster])
		if err != nil {
			return err
		}
	}

	if req.Node != nil {
		if bv := req.Node.GetUserAgentBuildVersion(); bv != nil && bv.Version != nil {
			nodeVersion = fmt.Sprintf("v%d.%d.%d", bv.Version.MajorNumber, bv.Version.MinorNumber, bv.Version.Patch)
		}
	}

	s.log.Debugf("Got a new request, version_info %s, response_nonce %s, nodeID %s, node_version %s", req.VersionInfo, req.ResponseNonce, nodeID, nodeVersion)

	if status := req.ErrorDetail; status != nil {
		// Envoy rejected (NACKed) the last update. It keeps serving its last known
		// good config, so this is silent from the user's point of view, but any
		// proxy that (re)starts will fail to load the rejected config. Surface it
		// as a metric so it can be alerted on, in addition to logging the details.
		errorCode = status.Code
		errorMessage = status.Message
		xdsNACKTotal.With(nodeIDLabel.Value(nodeID), typeURLLabel.Value(req.GetTypeUrl())).Increment()
	}
	s.handleSotWNACKOrACK(streamID, cluster, nodeID, req)

	s.log.Debugf("handling v3 xDS resource request, version_info %s, response_nonce %s, nodeID %s, node_version %s, resource_names %v, type_url %s, errorCode %d, errorMessage %s",
		req.VersionInfo, req.ResponseNonce,
		nodeID, nodeVersion, req.ResourceNames, req.GetTypeUrl(),
		errorCode, errorMessage)

	if errorCode != 0 {
		s.log.Errorf("Envoy rejected the last update for type %s on node %s with code %d and message %s; the proxy is still serving its last known good config and a restarting proxy will fail to load this config",
			req.GetTypeUrl(), nodeID, errorCode, errorMessage)
	}

	return nil
}

func (s *snapshotCache) OnStreamResponse(_ context.Context, streamID int64, req *discoveryv3.DiscoveryRequest, resp *discoveryv3.DiscoveryResponse) {
	s.mu.Lock()
	node := s.streamIDNodeInfo[streamID]
	irKey := ""
	if node != nil {
		irKey = node.Cluster
	} else if req != nil && req.GetNode() != nil {
		irKey = req.GetNode().Cluster
	}
	s.recordSotWResponse(streamID, irKey, req, resp)
	s.mu.Unlock()
	if node == nil {
		s.log.Errorf("Tried to send a response to a node we haven't seen yet on stream %d", streamID)
	} else {
		s.log.Debugf("Sending Response on stream %d to node %s", streamID, node.Id)
	}
}

// OnDeltaStreamOpen and the other OnDeltaStream*/OnStreamDelta* functions implement
// the callbacks for the incremental xDS versions.
// Yes, the different ordering in the name is part of the go-control-plane interface.
func (s *snapshotCache) OnDeltaStreamOpen(_ context.Context, streamID int64, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Ensure that we're adding the streamID to the Node ID list.
	s.deltaStreamIDNodeInfo[streamID] = nil
	s.deltaStreamDuration[streamID] = time.Now()
	s.registerStreamOpen(streamKey{id: streamID, isDelta: true})

	return nil
}

func (s *snapshotCache) OnDeltaStreamClosed(_ context.Context, streamID int64, node *corev3.Node) {
	// TODO: something with the node?
	s.mu.Lock()
	defer s.mu.Unlock()

	if (node == nil || node.Id == "") && s.deltaStreamIDNodeInfo[streamID] != nil {
		node = s.deltaStreamIDNodeInfo[streamID]
	}

	if startTime, ok := s.deltaStreamDuration[streamID]; ok {
		deltaStreamDuration := time.Since(startTime)
		xdsStreamDurationSeconds.With(
			streamIDLabel.Value(strconv.FormatInt(streamID, 10)),
			nodeIDLabel.Value(node.GetId()),
			isDeltaStreamLabel.Value("true"),
		).Record(deltaStreamDuration.Seconds())
	}

	delete(s.deltaStreamIDNodeInfo, streamID)
	delete(s.deltaStreamDuration, streamID)
	delete(s.deltaResponses, streamID)
	delete(s.deltaSubscriptions, streamID)
	sk := streamKey{id: streamID, isDelta: true}
	defer delete(s.streamOpenSeq, sk)
	defer delete(s.snapshotDeletedAt, sk)

	if node.GetId() == "" {
		return
	}

	s.nodeFrequency[node.Id] -= 1
	if s.nodeFrequency[node.Id] <= 0 {
		delete(s.nodeFrequency, node.Id)
		s.clearNodeNACKs(node.Id)

		// Only snapshots for nodes with active connections are updated, we need to clear
		// the snapshot for this node so it doesn't get stale data when it reconnects.
		s.ClearSnapshot(node.Id)
	} else {
		s.clearStreamNACKs(node.Id, sk)
		s.pruneAckHistory(node.GetCluster())
	}
}

func (s *snapshotCache) OnStreamDeltaRequest(_ context.Context, streamID int64, req *discoveryv3.DeltaDiscoveryRequest) error {
	s.mu.Lock()
	// We could do this a little earlier than with a defer, since the last half of this func is logging
	// but that seemed like a premature optimization.
	defer s.mu.Unlock()

	var nodeVersion string
	var errorCode int32
	var errorMessage string

	// It's possible that only the first incremental discovery request will have a node ID set.
	// We also need to save the node ID to the node list anyway.
	// So check if we have a nodeID for this stream already, then set it if not.
	node := s.deltaStreamIDNodeInfo[streamID]
	if node == nil {
		if req.GetNode().GetId() == "" {
			return fmt.Errorf("couldn't get the node ID from the first incremental discovery request on stream %d", streamID)
		}
		s.log.Debugf("First incremental discovery request on stream %d, got nodeID %s", streamID, req.Node.Id)
		s.deltaStreamIDNodeInfo[streamID] = req.Node
		s.nodeFrequency[req.Node.Id] += 1
	}
	nodeID := s.deltaStreamIDNodeInfo[streamID].Id
	cluster := s.deltaStreamIDNodeInfo[streamID].Cluster

	s.updateDeltaSubscription(streamID, req)

	// If no snapshot has been written into the snapshotCache yet, we can't do anything, so don't mess with
	// this request. go-control-plane will respond with an empty response, then send an update when a
	// snapshot is generated.
	if s.lastSnapshot[cluster] == nil {
		return nil
	}

	_, err := s.GetSnapshot(nodeID)
	if err != nil {
		err = s.SetSnapshot(context.TODO(), nodeID, s.lastSnapshot[cluster])
		if err != nil {
			return err
		}
	}

	if req.Node != nil {
		if bv := req.Node.GetUserAgentBuildVersion(); bv != nil && bv.Version != nil {
			nodeVersion = fmt.Sprintf("v%d.%d.%d", bv.Version.MajorNumber, bv.Version.MinorNumber, bv.Version.Patch)
		}
	}

	s.log.Debugf("Got a new request, response_nonce %s, nodeID %s, node_version %s",
		req.ResponseNonce, nodeID, nodeVersion)
	if status := req.ErrorDetail; status != nil {
		// Envoy rejected (NACKed) the last update. It keeps serving its last known
		// good config, so this is silent from the user's point of view, but any
		// proxy that (re)starts will fail to load the rejected config. Surface it
		// as a metric so it can be alerted on, in addition to logging the details.
		errorCode = status.Code
		errorMessage = status.Message
		xdsNACKTotal.With(nodeIDLabel.Value(nodeID), typeURLLabel.Value(req.GetTypeUrl())).Increment()
	}
	s.handleDeltaNACKOrACK(streamID, cluster, nodeID, req.GetTypeUrl(), req.GetResponseNonce(), s.deltaUnsubscriptions(streamID, cluster, nodeID, req.GetTypeUrl(), req.GetResponseNonce()), req.ErrorDetail)
	s.log.Debugf("handling v3 xDS resource request, response_nonce %s, nodeID %s, node_version %s, resource_names_subscribe %v, resource_names_unsubscribe %v, type_url %s, errorCode %d, errorMessage %s",
		req.ResponseNonce,
		nodeID, nodeVersion,
		req.ResourceNamesSubscribe, req.ResourceNamesUnsubscribe,
		req.GetTypeUrl(),
		errorCode, errorMessage)

	if errorCode != 0 {
		s.log.Errorf("Envoy rejected the last update for type %s on node %s with code %d and message %s; the proxy is still serving its last known good config and a restarting proxy will fail to load this config",
			req.GetTypeUrl(), nodeID, errorCode, errorMessage)
	}

	return nil
}

func (s *snapshotCache) OnStreamDeltaResponse(_ context.Context, streamID int64, req *discoveryv3.DeltaDiscoveryRequest, resp *discoveryv3.DeltaDiscoveryResponse) {
	s.mu.Lock()
	node := s.deltaStreamIDNodeInfo[streamID]
	irKey := ""
	if node != nil {
		irKey = node.Cluster
	} else if req != nil && req.GetNode() != nil {
		irKey = req.GetNode().Cluster
	}
	s.recordDeltaResponse(streamID, irKey, resp)
	s.mu.Unlock()
	if node == nil {
		s.log.Errorf("Tried to send a response to a node we haven't seen yet on stream %d", streamID)
	} else {
		s.log.Debugf("Sending Incremental Response on stream %d to node %s", streamID, node.Id)
	}
}

func (s *snapshotCache) OnFetchRequest(_ context.Context, _ *discoveryv3.DiscoveryRequest) error {
	return nil
}

func (s *snapshotCache) OnFetchResponse(_ *discoveryv3.DiscoveryRequest, _ *discoveryv3.DiscoveryResponse) {
}

func (s *snapshotCache) SnapshotHasIrKey(irKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for key, snapshot := range s.lastSnapshot {
		if snapshot != nil && key == irKey {
			return true
		}
	}

	return false
}

func (s *snapshotCache) GetIrKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	irKeys := make([]string, 0, len(s.lastSnapshot))
	for key := range s.lastSnapshot {
		irKeys = append(irKeys, key)
	}

	return irKeys
}
