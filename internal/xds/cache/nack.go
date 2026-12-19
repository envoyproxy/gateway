// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	statusv3 "google.golang.org/genproto/googleapis/rpc/status"
)

// NACKSummary describes the aggregated active xDS rejection state for an IR key.
type NACKSummary struct {
	TypeURL string
	Code    int32
	Message string
}

// OnNACKChangeFunc is invoked whenever the aggregated NACK state for irKey changes.
// A nil summary indicates that all active NACKs for irKey have been cleared.
type OnNACKChangeFunc func(irKey string, summary *NACKSummary)

const (
	// maxInFlightResponses caps per-(stream, typeURL) tracked outgoing responses so
	// a misbehaving client that never responds cannot cause unbounded memory growth.
	maxInFlightResponses      = 64
	maxInFlightDeltaResponses = maxInFlightResponses

	// maxTrackedTypeVersions caps per-(irKey, typeURL) remembered snapshot versions
	// so responses built just before a newer snapshot is published still resolve to
	// the exact publication revision of the version they carry.
	maxTrackedTypeVersions = 64
)

type streamKey struct {
	id      int64
	isDelta bool
}

type nodeNACK struct {
	typeURL       string
	responseNonce string
	code          int32
	message       string
	pubSeq        uint64
	sentSeq       uint64
	nackSeq       uint64
}

type sotwResponseRecord struct {
	nonce                string
	resourceScoped       bool
	explicitSubscription bool
	complete             bool
	names                []string
	pubSeq               uint64
	sentSeq              uint64
	rejected             bool
	unresolved           bool
}

type deltaResponseRecord struct {
	nonce      string
	updated    []string
	removed    []string
	complete   bool
	pubSeq     uint64
	sentSeq    uint64
	rejected   bool
	unresolved bool
}

type typePublicationHistory struct {
	versions map[string]uint64
	order    []string
}

// publicationHistoryMap maps irKey -> per-type monotonic snapshot publication revisions.
type publicationHistoryMap map[string]map[string]*typePublicationHistory

// irNACKMap maps irKey -> nodeID -> streamKey -> typeURL -> resourceName ("" for whole-type) -> active NACK.
// Keeping per-stream ownership ensures that when two overlapping streams for the same node both NACK a
// resource, closing either stream first preserves the still-open stream's rejection record.
type irNACKMap map[string]map[string]map[streamKey]map[string]map[string]nodeNACK

type ackTypeKey struct {
	typeURL string
	isDelta bool
}

// ackedPubSeqMap maps irKey -> nodeID -> transport and typeURL -> resourceName ("" for SotW) -> highest ACKed pubSeq,
// preventing a delayed NACK from an older overlapping stream for an already-superseded snapshot revision
// from resurrecting a rejection after the node has already acknowledged a newer publication.
type ackedPubSeqMap map[string]map[string]map[ackTypeKey]map[string]uint64

// streamSeqMap tracks the causal sequence at which each active xDS stream opened.
type streamSeqMap map[streamKey]uint64

// sotwResponseMap maps streamID -> typeURL -> ordered recent SotW responses.
type sotwResponseMap map[int64]map[string][]sotwResponseRecord

// deltaResponseMap maps streamID -> typeURL -> ordered recent delta responses.
type deltaResponseMap map[int64]map[string][]deltaResponseRecord

func (s *snapshotCache) SetOnNACKChange(fn OnNACKChangeFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onNACKChange = fn
}

// nextSeq returns a strictly increasing causal event sequence number.
// Must be called with s.mu held.
func (s *snapshotCache) nextSeq() uint64 {
	s.nextEventSeq++
	return s.nextEventSeq
}

// registerStreamOpen assigns a monotonic open sequence to sk.
// Must be called with s.mu held.
func (s *snapshotCache) registerStreamOpen(sk streamKey) {
	seq := s.nextSeq()
	if s.streamOpenSeq == nil {
		s.streamOpenSeq = make(streamSeqMap)
	}
	s.streamOpenSeq[sk] = seq
}

// ensureStreamSeq assigns an open sequence to sk lazily if OnStreamOpen
// was bypassed (for example in direct callback unit tests).
// Must be called with s.mu held.
func (s *snapshotCache) ensureStreamSeq(sk streamKey) {
	if _, ok := s.streamOpenSeq[sk]; !ok {
		s.registerStreamOpen(sk)
	}
}

// recordSnapshotPublication assigns a sequence to each new resource type version.
// PrepareSnapshot and ReplaceEndpoints assign unique versions to changed types,
// so fast-path endpoint updates never evict or advance other resource types.
// Must be called with s.mu held.
func (s *snapshotCache) recordSnapshotPublication(irKey string, next *cachev3.Snapshot) {
	if irKey == "" || next == nil {
		return
	}
	pubSeq := s.nextSeq()
	if s.publications == nil {
		s.publications = make(publicationHistoryMap)
	}
	byType := s.publications[irKey]
	if byType == nil {
		byType = make(map[string]*typePublicationHistory)
		s.publications[irKey] = byType
	}

	for idx := range next.Resources {
		typeURL, err := cachev3.GetResponseTypeURL(cachetypes.ResponseType(idx))
		if err != nil {
			continue
		}
		version := next.Resources[idx].Version
		if version == "" {
			continue
		}
		th := byType[typeURL]
		if th == nil {
			th = &typePublicationHistory{
				versions: make(map[string]uint64),
			}
			byType[typeURL] = th
		}
		if _, ok := th.versions[version]; ok {
			continue
		}
		th.versions[version] = pubSeq
		th.order = append(th.order, version)
		if len(th.order) > maxTrackedTypeVersions {
			delete(th.versions, th.order[0])
			th.order = th.order[1:]
		}
	}
	s.pruneAckHistory(irKey)
}

// resolveResponsePubSeq maps an outgoing DiscoveryResponse / DeltaDiscoveryResponse back to the
// publication sequence of the snapshot version it was built from.
// Must be called with s.mu held.
func (s *snapshotCache) resolveResponsePubSeq(irKey, typeURL, version string) uint64 {
	th := s.publications[irKey][typeURL]
	if th == nil {
		return 0
	}
	return th.versions[version]
}

func (s *snapshotCache) currentTypePubSeq(irKey, typeURL string) uint64 {
	return s.resolveResponsePubSeq(irKey, typeURL, s.lastSnapshot[irKey].GetVersion(typeURL))
}

// recordSotWResponse remembers outgoing SotW DiscoveryResponse metadata so subsequent
// SotW ACKs and NACKs can be correlated to the exact snapshot publication and send order.
// Must be called with s.mu held.
func (s *snapshotCache) recordSotWResponse(streamID int64, irKey string, req *discoveryv3.DiscoveryRequest, resp *discoveryv3.DiscoveryResponse) {
	if resp == nil || resp.GetNonce() == "" || resp.GetTypeUrl() == "" {
		return
	}
	typeURL := resp.GetTypeUrl()
	if s.sotwResponses == nil {
		s.sotwResponses = make(sotwResponseMap)
	}
	byType := s.sotwResponses[streamID]
	if byType == nil {
		byType = make(map[string][]sotwResponseRecord)
		s.sotwResponses[streamID] = byType
	}
	records := byType[typeURL]
	rec := sotwResponseRecord{
		nonce:   resp.GetNonce(),
		pubSeq:  s.resolveResponsePubSeq(irKey, typeURL, resp.GetVersionInfo()),
		sentSeq: s.nextSeq(),
	}
	rec.unresolved = resp.GetVersionInfo() != "" && rec.pubSeq == 0 && s.publications[irKey][typeURL] != nil
	// RDS, EDS and other non-full-state types can carry only the subscribed
	// resources, including the first response on a stream. Version equality
	// does not establish that an ACK covers the entire type.
	if !cachev3.ResourceRequiresFullStateInSotw(typeURL) {
		rec.resourceScoped = true
		rec.explicitSubscription = len(req.GetResourceNames()) > 0 ||
			(len(records) > 0 && records[len(records)-1].explicitSubscription)
		for _, resource := range resp.GetResources() {
			decoded, err := resource.UnmarshalNew()
			if err != nil {
				continue
			}
			if name := cachev3.GetResourceName(decoded); name != "" {
				rec.names = append(rec.names, name)
			}
		}
		rec.complete = s.responseCoversType(irKey, typeURL, resp.GetVersionInfo(), rec.names)
	}
	replaced := false
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == rec.nonce {
			records[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		records = append(records, rec)
		if len(records) > maxInFlightResponses {
			records = records[len(records)-maxInFlightResponses:]
		}
	}
	byType[typeURL] = records
	if len(records) == maxInFlightResponses {
		s.pruneNodeACKHistory(irKey, s.streamIDNodeInfo[streamID].GetId(), ackTypeKey{typeURL: typeURL})
	}
}

// lookupSotWResponse returns the tracked SotW response record matching (streamID, typeURL, nonce).
// Must be called with s.mu held.
func (s *snapshotCache) lookupSotWResponse(streamID int64, typeURL, nonce string) (sotwResponseRecord, bool) {
	if nonce == "" {
		return sotwResponseRecord{}, false
	}
	byType := s.sotwResponses[streamID]
	if byType == nil {
		return sotwResponseRecord{}, false
	}
	records := byType[typeURL]
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == nonce {
			return records[i], true
		}
	}
	return sotwResponseRecord{}, false
}

func (s *snapshotCache) markSotWResponseRejected(streamID int64, typeURL, nonce string) {
	if nonce == "" {
		return
	}
	byType := s.sotwResponses[streamID]
	if byType == nil {
		return
	}
	records := byType[typeURL]
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == nonce {
			records[i].rejected = true
			return
		}
	}
}

// recordDeltaResponse remembers the resource names and publication metadata of an outgoing
// DeltaDiscoveryResponse so a subsequent Delta NACK or ACK can be correlated to the exact
// resources and snapshot publication order it covered.
// Must be called with s.mu held.
func (s *snapshotCache) recordDeltaResponse(streamID int64, irKey string, resp *discoveryv3.DeltaDiscoveryResponse) {
	if resp == nil || resp.GetNonce() == "" || resp.GetTypeUrl() == "" {
		return
	}
	typeURL := resp.GetTypeUrl()

	updated := make([]string, 0, len(resp.GetResources()))
	for _, res := range resp.GetResources() {
		if name := res.GetName(); name != "" {
			updated = append(updated, name)
		}
	}

	removed := make([]string, 0, len(resp.GetRemovedResources())+len(resp.GetRemovedResourceNames()))
	for _, name := range resp.GetRemovedResources() {
		if name != "" {
			removed = append(removed, name)
		}
	}
	for _, rn := range resp.GetRemovedResourceNames() {
		if name := rn.GetName(); name != "" {
			removed = append(removed, name)
		}
	}

	if s.deltaResponses == nil {
		s.deltaResponses = make(deltaResponseMap)
	}
	byType := s.deltaResponses[streamID]
	if byType == nil {
		byType = make(map[string][]deltaResponseRecord)
		s.deltaResponses[streamID] = byType
	}
	records := byType[typeURL]
	rec := deltaResponseRecord{
		nonce:   resp.GetNonce(),
		updated: updated,
		removed: removed,
		pubSeq:  s.resolveResponsePubSeq(irKey, typeURL, resp.GetSystemVersionInfo()),
		sentSeq: s.nextSeq(),
	}
	rec.unresolved = resp.GetSystemVersionInfo() != "" && rec.pubSeq == 0 && s.publications[irKey][typeURL] != nil
	// An incremental ACK normally cannot repair an uncorrelated type-wide
	// rejection. Remember whether this response includes the entire published
	// type, which is sufficient evidence to clear such a fallback.
	rec.complete = s.responseCoversType(irKey, typeURL, resp.GetSystemVersionInfo(), updated)
	// Replace in place if the same nonce is resent in a synthetic test; otherwise append.
	replaced := false
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == rec.nonce {
			records[i] = rec
			replaced = true
			break
		}
	}
	if !replaced {
		records = append(records, rec)
		if len(records) > maxInFlightDeltaResponses {
			records = records[len(records)-maxInFlightDeltaResponses:]
		}
	}
	byType[typeURL] = records
	if len(records) == maxInFlightDeltaResponses {
		s.pruneNodeACKHistory(irKey, s.deltaStreamIDNodeInfo[streamID].GetId(), ackTypeKey{typeURL: typeURL, isDelta: true})
	}
}

// responseCoversType reports whether a response carries all resources of the
// currently published type. It cannot establish coverage of an older version.
func (s *snapshotCache) responseCoversType(irKey, typeURL, version string, names []string) bool {
	snapshot := s.lastSnapshot[irKey]
	if snapshot == nil || version == "" || snapshot.GetVersion(typeURL) != version {
		return false
	}
	resources := snapshot.GetResourcesAndTTL(typeURL)
	if len(names) != len(resources) {
		return false
	}
	for _, name := range names {
		if _, ok := resources[name]; !ok {
			return false
		}
	}
	return true
}

// lookupDeltaResponse returns the tracked response record matching (streamID, typeURL, nonce).
// Entries remain in the bounded per-stream ring until evicted or until the stream closes so a
// repeated request echoing the same nonce still resolves to its exact resource set.
// Must be called with s.mu held.
func (s *snapshotCache) lookupDeltaResponse(streamID int64, typeURL, nonce string) (deltaResponseRecord, bool) {
	if nonce == "" {
		return deltaResponseRecord{}, false
	}
	byType := s.deltaResponses[streamID]
	if byType == nil {
		return deltaResponseRecord{}, false
	}
	records := byType[typeURL]
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == nonce {
			return records[i], true
		}
	}
	return deltaResponseRecord{}, false
}

func (s *snapshotCache) markDeltaResponseRejected(streamID int64, typeURL, nonce string) {
	if nonce == "" {
		return
	}
	byType := s.deltaResponses[streamID]
	if byType == nil {
		return
	}
	records := byType[typeURL]
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == nonce {
			records[i].rejected = true
			return
		}
	}
}

func (s *snapshotCache) streamHasNACKNonce(irKey, nodeID string, sk streamKey, typeURL, nonce string) bool {
	if nonce == "" {
		return false
	}
	byNode := s.nacks[irKey]
	if byNode == nil {
		return false
	}
	byStream := byNode[nodeID]
	if byStream == nil {
		return false
	}
	byType := byStream[sk]
	if byType == nil {
		return false
	}
	for _, existing := range byType[typeURL] {
		if existing.responseNonce == nonce {
			return true
		}
	}
	return false
}

func (s *snapshotCache) recordAckedPubSeq(sk streamKey, irKey, nodeID, typeURL, resKey string, pubSeq uint64) {
	if pubSeq == 0 || irKey == "" || nodeID == "" || typeURL == "" {
		return
	}
	if s.ackedPubSeq == nil {
		s.ackedPubSeq = make(ackedPubSeqMap)
	}
	byNode := s.ackedPubSeq[irKey]
	if byNode == nil {
		byNode = make(map[string]map[ackTypeKey]map[string]uint64)
		s.ackedPubSeq[irKey] = byNode
	}
	byType := byNode[nodeID]
	if byType == nil {
		byType = make(map[ackTypeKey]map[string]uint64)
		byNode[nodeID] = byType
	}
	key := ackTypeKey{typeURL: typeURL, isDelta: sk.isDelta}
	byRes := byType[key]
	if byRes == nil {
		byRes = make(map[string]uint64)
		byType[key] = byRes
	}
	if prev, ok := byRes[resKey]; ok {
		if pubSeq > prev {
			byRes[resKey] = pubSeq
		}
		return
	}
	byRes[resKey] = pubSeq
}

func (s *snapshotCache) isSupersededByNewerACK(sk streamKey, irKey, nodeID, typeURL, resKey string, nackPubSeq uint64) bool {
	if nackPubSeq == 0 {
		return false
	}
	byNode := s.ackedPubSeq[irKey]
	if byNode == nil {
		return false
	}
	byType := byNode[nodeID]
	if byType == nil {
		return false
	}
	byRes := byType[ackTypeKey{typeURL: typeURL, isDelta: sk.isDelta}]
	if byRes == nil {
		return false
	}
	return byRes[resKey] > nackPubSeq || (!sk.isDelta && byRes[""] > nackPubSeq)
}

// canRetireNACK reports whether an ACK (or an accepted resource in a partially rejected delta batch)
// on reqSK for reqNonce can clear existing on existingSK.
// Must be called with s.mu held.
func (s *snapshotCache) canRetireNACK(
	existingSK streamKey,
	existing *nodeNACK,
	reqSK streamKey,
	reqNonce string,
	hasAckResp bool,
	ackPubSeq uint64,
	ackSentSeq uint64,
) bool {
	if existingSK.isDelta != reqSK.isDelta {
		return false
	}
	if existingSK == reqSK {
		if existing.responseNonce == reqNonce {
			return false
		}
		if !hasAckResp {
			// An uncorrelated ACK cannot establish that it is newer than a
			// rejection from a published snapshot or tracked response.
			return existing.pubSeq == 0 && existing.sentSeq == 0
		}
		if ackPubSeq < existing.pubSeq {
			return false
		}
		if existing.sentSeq > 0 {
			return ackSentSeq > existing.sentSeq
		}
		return ackSentSeq > existing.nackSeq
	}

	// Cross-stream retirement (overlapping streams for the same node):
	// Require the acknowledged response on reqSK to come from a snapshot publication at least
	// as new as the rejected publication; if both come from the same publication revision (for
	// instance during a reconnect without a snapshot update), require a newer stream and a
	// response sent strictly after the NACK was recorded. This prevents a dying stream's
	// delayed ACK from wiping out a rejection on its replacement.
	if hasAckResp {
		if ackPubSeq < existing.pubSeq {
			return false
		}
		if ackPubSeq > existing.pubSeq {
			return true
		}
		return s.streamOpenSeq[reqSK] > s.streamOpenSeq[existingSK] && ackSentSeq > existing.nackSeq
	}

	// Direct-callback fallback when neither PublishSnapshot nor OnStream*Response was used:
	// only allow retirement if reqSK itself opened strictly after existing's NACK was recorded.
	if existing.pubSeq > 0 || existing.sentSeq > 0 {
		return false
	}
	return s.streamOpenSeq[reqSK] > existing.nackSeq
}

// handleSotWNACKOrACK updates NACK state for a State-of-the-World DiscoveryRequest.
// A full SotW response can clear the entire type; a partial response only
// acknowledges the resources it actually carries.
// Must be called with s.mu held.
func (s *snapshotCache) handleSotWNACKOrACK(streamID int64, irKey, nodeID string, req *discoveryv3.DiscoveryRequest) {
	typeURL, responseNonce, errDetail := req.GetTypeUrl(), req.GetResponseNonce(), req.GetErrorDetail()
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}

	sk := streamKey{id: streamID, isDelta: false}
	s.ensureStreamSeq(sk)
	rec, hasRecord := s.lookupSotWResponse(streamID, typeURL, responseNonce)
	unsubscribed := s.sotwUnsubscriptions(sk, irKey, nodeID, req, &rec, hasRecord)
	// A response outside the retained history or from a deleted snapshot
	// cannot establish the state of the current publication.
	if rec.unresolved || s.staleSnapshotResponse(sk, rec.pubSeq) || (!hasRecord && len(s.sotwResponses[streamID][typeURL]) > 0) {
		s.clearTypeNACKs(sk, irKey, nodeID, typeURL, responseNonce, &rec, hasRecord, false, unsubscribed)
		return
	}

	if errDetail != nil {
		s.markSotWResponseRejected(streamID, typeURL, responseNonce)
		nackPubSeq := rec.pubSeq
		var nackSentSeq uint64
		if hasRecord {
			nackSentSeq = rec.sentSeq
		}
		if nackPubSeq == 0 {
			nackPubSeq = s.currentTypePubSeq(irKey, typeURL)
		}
		resourceKeys := []string{""}
		if rec.resourceScoped && len(rec.names) > 0 {
			resourceKeys = rec.names
		}
		resourceKeys = filterUnsubscribedFromRejected(resourceKeys, unsubscribed)
		s.recordNACKs(sk, irKey, nodeID, typeURL, responseNonce, hasRecord, nackPubSeq, nackSentSeq, resourceKeys, nil, unsubscribed, errDetail)
		return
	}

	// An empty response_nonce is an initial subscription or watch update, not an ACK.
	// A watch/subscription update echoing an already-rejected response_nonce on the same stream is not an ACK.
	if responseNonce == "" || (hasRecord && rec.rejected) || s.streamHasNACKNonce(irKey, nodeID, sk, typeURL, responseNonce) {
		if len(unsubscribed) > 0 {
			s.clearTypeNACKs(sk, irKey, nodeID, typeURL, responseNonce, &rec, hasRecord, false, unsubscribed)
		}
		return
	}
	if hasRecord && rec.pubSeq > 0 {
		if rec.resourceScoped {
			for _, name := range rec.names {
				s.recordAckedPubSeq(sk, irKey, nodeID, typeURL, name, rec.pubSeq)
			}
		} else {
			s.recordAckedPubSeq(sk, irKey, nodeID, typeURL, "", rec.pubSeq)
		}
	}

	s.clearTypeNACKs(sk, irKey, nodeID, typeURL, responseNonce, &rec, hasRecord, true, unsubscribed)
}

// sotwUnsubscriptions identifies rejected resources removed from this stream's
// subscription. Only the latest response nonce can change a SotW subscription.
func (s *snapshotCache) sotwUnsubscriptions(sk streamKey, irKey, nodeID string, req *discoveryv3.DiscoveryRequest, rec *sotwResponseRecord, hasRecord bool) []string {
	if !hasRecord || !rec.resourceScoped {
		return nil
	}
	typeURL := req.GetTypeUrl()
	responses := s.sotwResponses[sk.id][typeURL]
	if responses[len(responses)-1].nonce != rec.nonce {
		return nil
	}
	subscribed := req.GetResourceNames()
	// Before the first explicit subscription, an empty list is a legacy wildcard.
	if slices.Contains(subscribed, "*") || (len(subscribed) == 0 && !rec.explicitSubscription) {
		return nil
	}
	// A collection subscription can cover resources without listing each name.
	isSubscribed := func(name string) bool {
		for _, subscription := range subscribed {
			if subscription == name || (strings.HasSuffix(subscription, "/*") && strings.HasPrefix(name, strings.TrimSuffix(subscription, "*"))) {
				return true
			}
		}
		return false
	}
	var unsubscribed []string
	for name := range s.nacks[irKey][nodeID][sk][typeURL] {
		if !isSubscribed(name) && (name != "" || len(subscribed) == 0) {
			unsubscribed = append(unsubscribed, name)
		}
	}
	for _, name := range rec.names {
		if !isSubscribed(name) {
			unsubscribed = append(unsubscribed, name)
		}
	}
	if len(subscribed) == 0 {
		unsubscribed = append(unsubscribed, "")
	}
	return unsubscribed
}

// handleDeltaNACKOrACK updates NACK state for a DeltaDiscoveryRequest.
// Delta responses only carry changed/removed resources, so a Delta NACK is scoped to
// the rejected resource(s) from the correlated response (retiring any earlier NACKs on
// other resources accepted in the same delta as well as any resources explicitly unsubscribed
// on this stream), and a subsequent Delta ACK or explicit unsubscribe clears NACKs
// for the acknowledged or unsubscribed resources.
// Must be called with s.mu held.
func (s *snapshotCache) handleDeltaNACKOrACK(streamID int64, irKey, nodeID, typeURL, responseNonce string, unsubscribed []string, errDetail *statusv3.Status) {
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}

	sk := streamKey{id: streamID, isDelta: true}
	s.ensureStreamSeq(sk)
	rec, hasRecord := s.lookupDeltaResponse(streamID, typeURL, responseNonce)
	// Subscription changes remain valid even if the response is too old
	// to correlate with the current publication.
	if rec.unresolved || s.staleSnapshotResponse(sk, rec.pubSeq) || (!hasRecord && len(s.deltaResponses[streamID][typeURL]) > 0) {
		s.clearDeltaNACKKeys(sk, irKey, nodeID, typeURL, responseNonce, false, 0, 0, false, unsubscribed, nil)
		return
	}

	if errDetail != nil {
		s.markDeltaResponseRejected(streamID, typeURL, responseNonce)
		resourceKeys := []string{""}
		var repairedKeys []string
		if hasRecord {
			if rejected, repaired := rejectedDeltaResourceNames(&rec, errDetail.Message); len(rejected) > 0 {
				resourceKeys = rejected
				repairedKeys = repaired
			}
		}
		nackPubSeq := rec.pubSeq
		var nackSentSeq uint64
		if hasRecord {
			nackSentSeq = rec.sentSeq
			if rec.pubSeq > 0 {
				for _, repKey := range repairedKeys {
					s.recordAckedPubSeq(sk, irKey, nodeID, typeURL, repKey, rec.pubSeq)
				}
			}
		}
		if nackPubSeq == 0 {
			nackPubSeq = s.currentTypePubSeq(irKey, typeURL)
		}
		resourceKeys = filterUnsubscribedFromRejected(resourceKeys, unsubscribed)
		s.recordNACKs(sk, irKey, nodeID, typeURL, responseNonce, hasRecord, nackPubSeq, nackSentSeq, resourceKeys, repairedKeys, unsubscribed, errDetail)
		return
	}

	// An empty response_nonce is an initial subscription or resource subscribe/unsubscribe, not an ACK,
	// though explicit unsubscribes still retire NACKs on this stream for removed non-wildcard resources.
	var ackedCandidates []string
	isRejectedEcho := (hasRecord && rec.rejected) || s.streamHasNACKNonce(irKey, nodeID, sk, typeURL, responseNonce)
	if responseNonce != "" && !isRejectedEcho {
		if !hasRecord {
			// No tracked delta response for this nonce (e.g. a direct callback invocation without
			// OnStreamDeltaResponse); only clear whole-type fallback entries on this stream so
			// per-resource Delta NACKs are never dropped by an uncorrelated ACK.
			ackedCandidates = []string{""}
		} else {
			ackedCandidates = make([]string, 0, len(rec.updated)+len(rec.removed)+1)
			ackedCandidates = append(ackedCandidates, "")
			ackedCandidates = append(ackedCandidates, rec.updated...)
			ackedCandidates = append(ackedCandidates, rec.removed...)
			if rec.pubSeq > 0 {
				for _, name := range rec.updated {
					s.recordAckedPubSeq(sk, irKey, nodeID, typeURL, name, rec.pubSeq)
				}
				for _, name := range rec.removed {
					s.recordAckedPubSeq(sk, irKey, nodeID, typeURL, name, rec.pubSeq)
				}
			}
		}
	}

	s.clearDeltaNACKKeys(sk, irKey, nodeID, typeURL, responseNonce, hasRecord, rec.pubSeq, rec.sentSeq, rec.complete, unsubscribed, ackedCandidates)
}

// filterUnsubscribedFromRejected excludes resources outside the current subscription.
func filterUnsubscribedFromRejected(rejected, unsubscribed []string) []string {
	if len(unsubscribed) == 0 {
		return rejected
	}
	filtered := make([]string, 0, len(rejected))
	for _, name := range rejected {
		if !slices.Contains(unsubscribed, name) {
			filtered = append(filtered, name)
		}
	}
	return filtered
}

// rejectedDeltaResourceNames splits a rejected delta response's resources into those that failed
// and those that were accepted in the same batch. When a multi-resource delta is rejected and
// a recognized Envoy error subject identifies specific resources, those resources
// are tracked as NACKed. For unrecognized formats, keep the entire batch.
//
// Envoy aggregates the rejections of one response under a single report header: every
// rejected resource is listed either as a continuation line or as a same-line entry.
// Missing an entry would classify a rejected resource as repaired and retire its NACK
// while Envoy still serves the previous configuration, so an entry that cannot be
// correlated safely rejects the entire batch instead.
func rejectedDeltaResourceNames(rec *deltaResponseRecord, errMsg string) (rejected, repaired []string) {
	all := make([]string, 0, len(rec.updated)+len(rec.removed))
	seen := make(map[string]struct{}, len(rec.updated)+len(rec.removed))
	for _, name := range rec.updated {
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			all = append(all, name)
		}
	}
	for _, name := range rec.removed {
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			all = append(all, name)
		}
	}
	if len(all) <= 1 || errMsg == "" {
		return all, nil
	}

	subjects := deltaErrorResourceNames(errMsg)
	if len(subjects) == 0 {
		return all, nil
	}
	for name := range subjects {
		if _, ok := seen[name]; !ok {
			// A subject outside the response makes the correlation ambiguous.
			return all, nil
		}
	}
	for _, name := range all {
		if _, ok := subjects[name]; ok {
			rejected = append(rejected, name)
		} else {
			repaired = append(repaired, name)
		}
	}
	return rejected, repaired
}

// deltaErrorResourceNames extracts subjects from recognized Envoy error
// headers and from the entries of their aggregate reports. The diagnostic of
// a non-aggregate rejection can name dependencies of the rejected resource,
// so it does not participate in correlation; the entries of an aggregate
// report do.
//
// Envoy reports the rejections of one response under a single aggregate
// header ("Error adding/updating listener(s) ...") whose further entries are
// bare "name: diagnostic" records: on the following lines (LDS accumulates
// them separated by "\n") or after ", " separators on the same line (CDS and
// the WatchMap aggregation join reports with ", "). Those entries are part of
// the report itself and are correlated too; any other diagnostic text,
// including lines that follow a non-aggregate header, is not. A line shaped
// like "name: text" inside a report is conservatively treated as an entry:
// an uncorrelated subject rejects the whole batch downstream, which keeps
// active NACKs rather than losing one. Entry names are taken as-is, spaces
// included, because resource names may contain them
// (envoyproxy/gateway#8847): dropping such an entry would misclassify a
// rejected resource as repaired, while an uncorrelated over-capture only
// keeps NACKs. An open report stays open to the end of the message: an entry
// diagnostic can span several lines, and neither a non-entry line nor a
// header-shaped diagnostic between entries must cut the remaining entries
// off. Anything captured past the report's end is an uncorrelated subject,
// which only rejects the whole batch downstream.
//
// Accepted limitation, like the truncation cut: a ", " join that follows a
// singular-kind report on the same line, putting an aggregate header inside
// that diagnostic, is not parsed — neither the mid-line header nor the
// entries of its report are extracted. No current Envoy producer emits that
// order: the WatchMap sorts the joined reports, and an aggregate "Error ..."
// text sorts before lowercase singular texts, so the aggregate is handled
// where it appears (at a line start or as a nested segment).
func deltaErrorResourceNames(message string) map[string]struct{} {
	subjects := make(map[string]struct{})
	// aggregate records whether an aggregate report is open, whose entries
	// name rejected resources directly. Once open it stays open: closing on
	// a header-shaped diagnostic line or on a non-entry line would drop the
	// entries that follow and misclassify their rejections as repaired.
	aggregate := false
	for _, line := range strings.Split(message, "\n") {
		line = strings.TrimSpace(line)
		// The ", " that joins the reports of failed watches can start a
		// continuation line after a multi-line report.
		line = strings.TrimPrefix(line, ", ")
		if header, ok := matchErrorHeader(line); ok {
			// A header name is taken as-is, spaces included: the report of
			// envoyproxy/gateway#8847 names "envoy-gateway-system/internal http".
			if header.name != "" {
				subjects[header.name] = struct{}{}
			}
			if !header.aggregate {
				continue
			}
			aggregate = true
			collectAggregateEntries(header.diagnostic, subjects)
			continue
		}
		if !aggregate {
			continue
		}
		if name, ok := errorEntrySubject(line); ok {
			subjects[name] = struct{}{}
		}
	}
	return subjects
}

// collectAggregateEntries adds the subjects of the "name: diagnostic" entries
// that an aggregate diagnostic joins with ", " (CDS, and the failed-watch
// aggregation). A joined segment can itself be a whole report — the WatchMap
// concatenates whatever its watches produced — so a segment that matches an
// aggregate header contributes its own name and entries; treating such a
// segment as an entry would cut its name at the first ": " and invent a
// subject out of the header text. Any other match of the loose header
// prefixes ("invalid ...", singular kinds) is diagnostic text, not a report,
// and is parsed as an entry instead: a phantom subject only rejects the whole
// batch downstream, while dropping an entry could lose a rejection.
func collectAggregateEntries(diagnostic string, subjects map[string]struct{}) {
	for _, seg := range strings.Split(diagnostic, ", ") {
		if header, ok := matchErrorHeader(seg); ok && header.aggregate {
			if header.name != "" {
				subjects[header.name] = struct{}{}
			}
			collectAggregateEntries(header.diagnostic, subjects)
			continue
		}
		// A segment shaped like an entry contributes its subject; its name
		// is taken as-is, spaces included (envoyproxy/gateway#8847).
		if name, ok := errorEntrySubject(seg); ok {
			subjects[name] = struct{}{}
		}
	}
}

// errorHeader describes a recognized Envoy error header line. aggregate reports
// whether the header opens an aggregate report with continuation entries.
type errorHeader struct {
	name       string
	diagnostic string
	aggregate  bool
}

// matchErrorHeader recognizes an Envoy error header line and extracts its first
// named subject. Only aggregate headers carry continuation entries.
func matchErrorHeader(line string) (errorHeader, bool) {
	for _, prefix := range []string{"Error adding/updating ", "Error adding ", "Error removing ", "invalid "} {
		subject, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}
		aggregate := false
		for _, kind := range []string{"listener(s) ", "listener ", "cluster(s) ", "cluster ", "route(s) ", "route ", "endpoint(s) ", "endpoint ", "secret(s) ", "secret "} {
			if rest, ok := strings.CutPrefix(subject, kind); ok {
				subject = rest
				// Only the "(s) " kind suffix marks an aggregate report:
				// Envoy joins the entries of a singular-kind rejection into
				// the diagnostic itself, leaving no continuation lines.
				aggregate = strings.HasSuffix(kind, "(s) ")
				break
			}
		}
		name, diagnostic, _ := strings.Cut(subject, ": ")
		// Surrounding whitespace is trimmed with the trailing separator, but
		// spaces inside the name are kept: resource names may contain them
		// (envoyproxy/gateway#8847), and an over-captured uncorrelated name
		// only rejects the whole batch downstream.
		name = strings.TrimSpace(strings.TrimSuffix(name, ":"))
		return errorHeader{name: name, diagnostic: diagnostic, aggregate: aggregate}, true
	}
	return errorHeader{}, false
}

// errorEntrySubject extracts the resource name from an aggregate report entry,
// which always names its subject before the ": " separator (or a trailing ":").
// The name is taken as-is, spaces included: resource names may contain them
// (envoyproxy/gateway#8847), and dropping an entry would misclassify a
// rejected resource as repaired, while an uncorrelated over-capture only
// rejects the whole batch downstream and keeps active NACKs.
func errorEntrySubject(entry string) (string, bool) {
	if entry == "" || (!strings.Contains(entry, ": ") && !strings.HasSuffix(entry, ":")) {
		return "", false
	}
	name, _, _ := strings.Cut(entry, ": ")
	name = strings.TrimSpace(strings.TrimSuffix(name, ":"))
	if name == "" {
		return "", false
	}
	return name, true
}

func (s *snapshotCache) recordNACKs(
	sk streamKey,
	irKey, nodeID, typeURL, responseNonce string,
	hasRespRecord bool,
	respPubSeq, respSentSeq uint64,
	resourceKeys, repairedKeys, unsubscribed []string,
	errDetail *statusv3.Status,
) {
	prevSummary := s.summarizeNACKs(irKey)
	byNode := s.nacks[irKey]
	var byStream map[streamKey]map[string]map[string]nodeNACK
	if byNode != nil {
		byStream = byNode[nodeID]
	}

	// Retire explicitly unsubscribed resources on this stream and repaired resources from
	// partially rejected delta batches whose publication/send order supersedes active NACKs.
	if byStream != nil && (len(unsubscribed) > 0 || len(repairedKeys) > 0) {
		for existingSK, existingByType := range byStream {
			if existingSK.isDelta != sk.isDelta {
				continue
			}
			existingByRes := existingByType[typeURL]
			if len(existingByRes) == 0 {
				continue
			}
			if existingSK == sk {
				for _, unsubKey := range unsubscribed {
					delete(existingByRes, unsubKey)
				}
			}
			for _, repKey := range repairedKeys {
				if existing, ok := existingByRes[repKey]; ok &&
					s.canRetireNACK(existingSK, &existing, sk, responseNonce, hasRespRecord, respPubSeq, respSentSeq) {
					delete(existingByRes, repKey)
				}
			}
			if len(existingByRes) == 0 {
				delete(existingByType, typeURL)
			}
			if len(existingByType) == 0 {
				delete(byStream, existingSK)
			}
		}
	}

	var activeKeys []string
	for _, resKey := range resourceKeys {
		if !s.isSupersededByNewerACK(sk, irKey, nodeID, typeURL, resKey, respPubSeq) {
			activeKeys = append(activeKeys, resKey)
		}
	}

	if len(activeKeys) > 0 {
		nackEventSeq := s.nextSeq()
		if byNode == nil {
			byNode = make(map[string]map[streamKey]map[string]map[string]nodeNACK)
			s.nacks[irKey] = byNode
		}
		if byStream == nil {
			byStream = make(map[streamKey]map[string]map[string]nodeNACK)
			byNode[nodeID] = byStream
		}
		byType := byStream[sk]
		if byType == nil {
			byType = make(map[string]map[string]nodeNACK)
			byStream[sk] = byType
		}
		byRes := byType[typeURL]
		if byRes == nil {
			byRes = make(map[string]nodeNACK)
			byType[typeURL] = byRes
		}
		for _, resKey := range activeKeys {
			if existing, ok := byRes[resKey]; ok {
				if existing.responseNonce == responseNonce {
					existing.code = errDetail.Code
					existing.message = errDetail.Message
					byRes[resKey] = existing
					continue
				}
				if (respPubSeq > 0 && existing.pubSeq > respPubSeq) ||
					(hasRespRecord && existing.sentSeq > 0 && respSentSeq < existing.sentSeq) {
					continue
				}
			}
			byRes[resKey] = nodeNACK{
				typeURL:       typeURL,
				responseNonce: responseNonce,
				code:          errDetail.Code,
				message:       errDetail.Message,
				pubSeq:        respPubSeq,
				sentSeq:       respSentSeq,
				nackSeq:       nackEventSeq,
			}
		}
		if len(byRes) == 0 {
			delete(byType, typeURL)
		}
		if len(byType) == 0 {
			delete(byStream, sk)
		}
	}

	if byNode != nil {
		if len(byStream) == 0 {
			delete(byNode, nodeID)
		}
		if len(byNode) == 0 {
			delete(s.nacks, irKey)
		}
	}

	nextSummary := s.summarizeNACKs(irKey)
	s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
}

func (s *snapshotCache) clearTypeNACKs(
	sk streamKey,
	irKey, nodeID, typeURL, responseNonce string,
	rec *sotwResponseRecord,
	hasAckResp, acknowledged bool,
	unsubscribed []string,
) {
	byNode := s.nacks[irKey]
	if byNode == nil {
		return
	}
	byStream := byNode[nodeID]
	if len(byStream) == 0 {
		return
	}

	prevSummary := s.summarizeNACKs(irKey)
	changed := false
	for existingSK, byType := range byStream {
		if existingSK.isDelta != sk.isDelta {
			continue
		}
		byRes := byType[typeURL]
		if len(byRes) == 0 {
			continue
		}
		for resKey, existing := range byRes {
			if existingSK == sk && slices.Contains(unsubscribed, resKey) {
				delete(byRes, resKey)
				changed = true
				continue
			}
			if !acknowledged {
				continue
			}
			// A complete response can resolve an uncorrelated rejection owned
			// by this stream. Named ACKs still cannot retire other resources.
			completeFallback := rec.complete && resKey == "" && existingSK == sk
			if rec.resourceScoped && !completeFallback && !slices.Contains(rec.names, resKey) {
				continue
			}
			if s.canRetireNACK(existingSK, &existing, sk, responseNonce, hasAckResp, rec.pubSeq, rec.sentSeq) {
				delete(byRes, resKey)
				changed = true
			}
		}
		if len(byRes) == 0 {
			delete(byType, typeURL)
		}
		if len(byType) == 0 {
			delete(byStream, existingSK)
		}
	}
	if !changed {
		return
	}
	if len(byStream) == 0 {
		delete(byNode, nodeID)
	}
	if len(byNode) == 0 {
		delete(s.nacks, irKey)
	}
	nextSummary := s.summarizeNACKs(irKey)
	s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
}

func (s *snapshotCache) clearDeltaNACKKeys(
	sk streamKey,
	irKey, nodeID, typeURL, responseNonce string,
	hasAckResp bool,
	ackPubSeq, ackSentSeq uint64,
	complete bool,
	unsubscribed, ackedCandidates []string,
) {
	if len(unsubscribed) == 0 && len(ackedCandidates) == 0 {
		return
	}
	byNode := s.nacks[irKey]
	if byNode == nil {
		return
	}
	byStream := byNode[nodeID]
	if len(byStream) == 0 {
		return
	}

	prevSummary := s.summarizeNACKs(irKey)
	changed := false
	for existingSK, byType := range byStream {
		if existingSK.isDelta != sk.isDelta {
			continue
		}
		byRes := byType[typeURL]
		if len(byRes) == 0 {
			continue
		}
		if existingSK == sk {
			for _, resKey := range unsubscribed {
				if _, ok := byRes[resKey]; ok {
					delete(byRes, resKey)
					changed = true
				}
			}
		}
		for _, resKey := range ackedCandidates {
			if resKey == "" && existingSK != sk {
				continue
			}
			existing, ok := byRes[resKey]
			if !ok {
				continue
			}
			// If a Delta rejection could not be tied to specific resources in a
			// published snapshot, no subsequent partial ACK can prove it was
			// repaired. Only a response covering the entire published type can
			// clear that fallback while the stream remains open.
			if resKey == "" && existing.pubSeq != 0 && !complete {
				continue
			}
			if s.canRetireNACK(existingSK, &existing, sk, responseNonce, hasAckResp, ackPubSeq, ackSentSeq) {
				delete(byRes, resKey)
				changed = true
			}
		}
		if len(byRes) == 0 {
			delete(byType, typeURL)
		}
		if len(byType) == 0 {
			delete(byStream, existingSK)
		}
	}
	if !changed {
		return
	}
	if len(byStream) == 0 {
		delete(byNode, nodeID)
	}
	if len(byNode) == 0 {
		delete(s.nacks, irKey)
	}
	nextSummary := s.summarizeNACKs(irKey)
	s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
}

// clearStreamNACKs removes active NACKs owned by a closing stream for a node that still has
// another active stream (e.g. during overlapping pod reconnection), without disturbing NACKs
// recorded independently on other still-open streams.
// Must be called with s.mu held.
func (s *snapshotCache) clearStreamNACKs(nodeID string, sk streamKey) {
	if nodeID == "" || len(s.nacks) == 0 {
		return
	}

	var affected []string
	for irKey, byNode := range s.nacks {
		if byStream, ok := byNode[nodeID]; ok {
			if _, hasStream := byStream[sk]; hasStream {
				affected = append(affected, irKey)
			}
		}
	}
	slices.Sort(affected)

	for _, irKey := range affected {
		prevSummary := s.summarizeNACKs(irKey)
		byNode := s.nacks[irKey]
		byStream := byNode[nodeID]
		delete(byStream, sk)
		if len(byStream) == 0 {
			delete(byNode, nodeID)
		}
		if len(byNode) == 0 {
			delete(s.nacks, irKey)
		}
		nextSummary := s.summarizeNACKs(irKey)
		s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
	}
}

// clearNodeNACKs removes any active NACKs and tracked ACK revisions for a disconnected Envoy node.
// Must be called with s.mu held.
func (s *snapshotCache) clearNodeNACKs(nodeID string) {
	if nodeID == "" {
		return
	}
	for irKey, byNode := range s.ackedPubSeq {
		delete(byNode, nodeID)
		if len(byNode) == 0 {
			delete(s.ackedPubSeq, irKey)
		}
	}
	if len(s.nacks) == 0 {
		return
	}

	// Collect affected IR keys first so map deletion during iteration stays clean.
	var affected []string
	for irKey, byNode := range s.nacks {
		if _, ok := byNode[nodeID]; ok {
			affected = append(affected, irKey)
		}
	}
	slices.Sort(affected)

	for _, irKey := range affected {
		prevSummary := s.summarizeNACKs(irKey)
		byNode := s.nacks[irKey]
		delete(byNode, nodeID)
		if len(byNode) == 0 {
			delete(s.nacks, irKey)
		}
		nextSummary := s.summarizeNACKs(irKey)
		s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
	}
}

// clearIRKeyNACKs removes all tracked NACKs and ACK revisions for an IR key when its snapshot is deleted.
// Must be called with s.mu held.
func (s *snapshotCache) clearIRKeyNACKs(irKey string) {
	delete(s.ackedPubSeq, irKey)
	if _, ok := s.nacks[irKey]; !ok {
		return
	}
	prevSummary := s.summarizeNACKs(irKey)
	delete(s.nacks, irKey)
	s.notifyIfNACKChanged(irKey, prevSummary, nil)
}

// summarizeNACKs aggregates active NACKs for irKey deterministically across nodes, streams,
// resource types, and resources, deduplicating identical rejections reported by multiple proxy replicas.
// Must be called with s.mu held.
func (s *snapshotCache) summarizeNACKs(irKey string) *NACKSummary {
	byNode := s.nacks[irKey]
	if len(byNode) == 0 {
		return nil
	}

	type uniqueRejection struct {
		typeURL string
		code    int32
		message string
	}
	seen := make(map[uniqueRejection]struct{})
	var rejections []uniqueRejection

	for _, byStream := range byNode {
		for _, byType := range byStream {
			for _, byRes := range byType {
				for _, n := range byRes {
					key := uniqueRejection{
						typeURL: n.typeURL,
						code:    n.code,
						message: strings.TrimSpace(n.message),
					}
					if _, exists := seen[key]; !exists {
						seen[key] = struct{}{}
						rejections = append(rejections, key)
					}
				}
			}
		}
	}
	if len(rejections) == 0 {
		return nil
	}

	slices.SortFunc(rejections, func(a, b uniqueRejection) int {
		if c := cmp.Compare(a.typeURL, b.typeURL); c != 0 {
			return c
		}
		if c := cmp.Compare(a.code, b.code); c != 0 {
			return c
		}
		return cmp.Compare(a.message, b.message)
	})

	parts := make([]string, 0, len(rejections))
	for _, r := range rejections {
		shortType := shortResourceType(r.typeURL)
		if r.message != "" {
			parts = append(parts, fmt.Sprintf("%s: %s", shortType, r.message))
		} else {
			parts = append(parts, fmt.Sprintf("%s (code %d)", shortType, r.code))
		}
	}

	return &NACKSummary{
		TypeURL: rejections[0].typeURL,
		Code:    rejections[0].code,
		Message: fmt.Sprintf("Envoy rejected xDS configuration update (%s)", strings.Join(parts, "; ")),
	}
}

func (s *snapshotCache) notifyIfNACKChanged(irKey string, prev, next *NACKSummary) {
	if s.onNACKChange == nil || nackSummaryEqual(prev, next) {
		return
	}
	s.onNACKChange(irKey, next)
}

func nackSummaryEqual(a, b *NACKSummary) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func shortResourceType(typeURL string) string {
	if idx := strings.LastIndex(typeURL, "/"); idx >= 0 && idx+1 < len(typeURL) {
		typeURL = typeURL[idx+1:]
	}
	if idx := strings.LastIndex(typeURL, "."); idx >= 0 && idx+1 < len(typeURL) {
		return typeURL[idx+1:]
	}
	return typeURL
}
