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

// maxInFlightDeltaResponses caps per-(stream, typeURL) tracked delta responses so
// a misbehaving client that never responds cannot cause unbounded memory growth.
const maxInFlightDeltaResponses = 64

type nodeNACK struct {
	typeURL       string
	streamID      int64
	isDelta       bool
	responseNonce string
	code          int32
	message       string
}

func sameNACKResponse(n nodeNACK, streamID int64, isDelta bool, responseNonce string) bool {
	return n.streamID == streamID && n.isDelta == isDelta && n.responseNonce == responseNonce
}

type deltaResponseRecord struct {
	nonce   string
	updated []string
	removed []string
}

// irNACKMap maps irKey -> nodeID -> typeURL -> resourceName ("" for whole-type) -> active NACK.
type irNACKMap map[string]map[string]map[string]map[string]nodeNACK

// deltaResponseMap maps streamID -> typeURL -> ordered in-flight delta responses.
type deltaResponseMap map[int64]map[string][]deltaResponseRecord

func (s *snapshotCache) SetOnNACKChange(fn OnNACKChangeFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onNACKChange = fn
}

// recordDeltaResponse remembers the resource names included in an outgoing DeltaDiscoveryResponse
// so a subsequent Delta NACK or ACK can be correlated to the exact resources it covered.
// Must be called with s.mu held.
func (s *snapshotCache) recordDeltaResponse(streamID int64, resp *discoveryv3.DeltaDiscoveryResponse) {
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

	byType := s.deltaResponses[streamID]
	if byType == nil {
		byType = make(map[string][]deltaResponseRecord)
		s.deltaResponses[streamID] = byType
	}
	records := byType[typeURL]
	records = append(records, deltaResponseRecord{
		nonce:   resp.GetNonce(),
		updated: updated,
		removed: removed,
	})
	if len(records) > maxInFlightDeltaResponses {
		records = records[len(records)-maxInFlightDeltaResponses:]
	}
	byType[typeURL] = records
}

// consumeDeltaResponse removes and returns the tracked response record matching (streamID, typeURL, nonce).
// Must be called with s.mu held.
func (s *snapshotCache) consumeDeltaResponse(streamID int64, typeURL, nonce string) (deltaResponseRecord, bool) {
	if nonce == "" {
		return deltaResponseRecord{}, false
	}
	byType := s.deltaResponses[streamID]
	if byType == nil {
		return deltaResponseRecord{}, false
	}
	records := byType[typeURL]
	for i, rec := range records {
		if rec.nonce == nonce {
			records = slices.Delete(records, i, i+1)
			if len(records) == 0 {
				delete(byType, typeURL)
			} else {
				byType[typeURL] = records
			}
			if len(byType) == 0 {
				delete(s.deltaResponses, streamID)
			}
			return rec, true
		}
	}
	return deltaResponseRecord{}, false
}

// handleSotWNACKOrACK updates NACK state for a State-of-the-World DiscoveryRequest.
// Each SotW response carries the full set of resources for typeURL, so an ACK for a
// newer nonce clears all tracked NACKs for (irKey, nodeID, typeURL).
// Must be called with s.mu held.
func (s *snapshotCache) handleSotWNACKOrACK(streamID int64, irKey, nodeID, typeURL, responseNonce string, errDetail *statusv3.Status) {
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}

	if errDetail != nil {
		s.recordNACKs(streamID, false, irKey, nodeID, typeURL, responseNonce, []string{""}, nil, errDetail)
		return
	}

	// An empty response_nonce is an initial subscription or watch update, not an ACK.
	if responseNonce == "" {
		return
	}

	s.clearTypeNACKsIfNewerNonce(streamID, false, irKey, nodeID, typeURL, responseNonce)
}

// handleDeltaNACKOrACK updates NACK state for a DeltaDiscoveryRequest.
// Delta responses only carry changed/removed resources, so a Delta NACK is scoped to
// the rejected resource(s) from the correlated response (retiring any earlier NACKs on
// other resources accepted in the same delta), and a subsequent Delta ACK or explicit
// unsubscribe clears NACKs for the acknowledged or unsubscribed resources.
// Must be called with s.mu held.
func (s *snapshotCache) handleDeltaNACKOrACK(streamID int64, irKey, nodeID, typeURL, responseNonce string, unsubscribed []string, errDetail *statusv3.Status) {
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}

	rec, hasRecord := s.consumeDeltaResponse(streamID, typeURL, responseNonce)

	if errDetail != nil {
		resourceKeys := []string{""}
		var repairedKeys []string
		if hasRecord {
			if rejected, repaired := rejectedDeltaResourceNames(rec, errDetail.Message); len(rejected) > 0 {
				resourceKeys = rejected
				repairedKeys = repaired
			}
		}
		s.recordNACKs(streamID, true, irKey, nodeID, typeURL, responseNonce, resourceKeys, repairedKeys, errDetail)
		return
	}

	// An empty response_nonce is an initial subscription or resource subscribe/unsubscribe, not an ACK,
	// though explicit unsubscribes still retire NACKs for removed non-wildcard resources (e.g. RDS/EDS/SDS).
	var ackedCandidates []string
	if responseNonce != "" {
		if !hasRecord {
			// No tracked delta response for this nonce (e.g. a direct callback invocation without
			// OnStreamDeltaResponse); only clear whole-type fallback entries so per-resource
			// Delta NACKs are never dropped by an uncorrelated ACK.
			ackedCandidates = []string{""}
		} else {
			ackedCandidates = make([]string, 0, len(rec.updated)+len(rec.removed)+1)
			ackedCandidates = append(ackedCandidates, "")
			ackedCandidates = append(ackedCandidates, rec.updated...)
			ackedCandidates = append(ackedCandidates, rec.removed...)
		}
	}

	s.clearDeltaNACKKeys(streamID, irKey, nodeID, typeURL, responseNonce, unsubscribed, ackedCandidates)
}

// rejectedDeltaResourceNames splits a rejected delta response's resources into those that failed
// and those that were accepted in the same batch. When a multi-resource delta is rejected and
// Envoy's error message names specific resource(s) from that delta, only those named resources
// are tracked as NACKed, while the remaining resources in the delta can have earlier NACKs retired.
func rejectedDeltaResourceNames(rec deltaResponseRecord, errMsg string) (rejected, repaired []string) {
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

	var matched, unmatched []string
	for _, name := range all {
		if containsResourceName(errMsg, name) {
			matched = append(matched, name)
		} else {
			unmatched = append(unmatched, name)
		}
	}
	if len(matched) > 0 {
		return matched, unmatched
	}
	return all, nil
}

// containsResourceName reports whether name appears in errMsg as a complete resource
// identifier rather than a prefix or substring of a longer identifier (e.g. "http" vs "https").
// Trailing or leading "." / ":" delimiters (common in Envoy errors like "listener foo: bad"
// or "foo.") remain valid boundaries when not immediately followed/preceded by another name char.
func containsResourceName(errMsg, name string) bool {
	if name == "" || len(name) > len(errMsg) {
		return false
	}
	for offset := 0; offset+len(name) <= len(errMsg); {
		idx := strings.Index(errMsg[offset:], name)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(name)
		leftOK := start == 0 || isResourceBoundary(errMsg, start-1, start-2)
		rightOK := end == len(errMsg) || isResourceBoundary(errMsg, end, end+1)
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
	return false
}

func isResourceBoundary(s string, adjIdx, outerIdx int) bool {
	adj := s[adjIdx]
	if isResourceNameChar(adj) {
		return false
	}
	if (adj == '.' || adj == ':') && outerIdx >= 0 && outerIdx < len(s) && isResourceNameChar(s[outerIdx]) {
		return false
	}
	return true
}

func isResourceNameChar(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '-' || b == '_' || b == '/'
}

func (s *snapshotCache) recordNACKs(streamID int64, isDelta bool, irKey, nodeID, typeURL, responseNonce string, resourceKeys, repairedKeys []string, errDetail *statusv3.Status) {
	prevSummary := s.summarizeNACKs(irKey)
	byNode := s.nacks[irKey]
	if byNode == nil {
		byNode = make(map[string]map[string]map[string]nodeNACK)
		s.nacks[irKey] = byNode
	}
	byType := byNode[nodeID]
	if byType == nil {
		byType = make(map[string]map[string]nodeNACK)
		byNode[nodeID] = byType
	}
	byRes := byType[typeURL]
	if byRes == nil {
		byRes = make(map[string]nodeNACK)
		byType[typeURL] = byRes
	}
	for _, repKey := range repairedKeys {
		if existing, ok := byRes[repKey]; ok && !sameNACKResponse(existing, streamID, isDelta, responseNonce) {
			delete(byRes, repKey)
		}
	}
	entry := nodeNACK{
		typeURL:       typeURL,
		streamID:      streamID,
		isDelta:       isDelta,
		responseNonce: responseNonce,
		code:          errDetail.Code,
		message:       errDetail.Message,
	}
	for _, resKey := range resourceKeys {
		byRes[resKey] = entry
	}
	nextSummary := s.summarizeNACKs(irKey)
	s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
}

func (s *snapshotCache) clearTypeNACKsIfNewerNonce(streamID int64, isDelta bool, irKey, nodeID, typeURL, responseNonce string) {
	byNode := s.nacks[irKey]
	if byNode == nil {
		return
	}
	byType := byNode[nodeID]
	if byType == nil {
		return
	}
	byRes := byType[typeURL]
	if len(byRes) == 0 {
		return
	}

	var keysToClear []string
	for resKey, existing := range byRes {
		if !sameNACKResponse(existing, streamID, isDelta, responseNonce) {
			keysToClear = append(keysToClear, resKey)
		}
	}
	if len(keysToClear) == 0 {
		return
	}

	s.deleteResourceNACKKeys(irKey, nodeID, typeURL, keysToClear)
}

func (s *snapshotCache) clearDeltaNACKKeys(streamID int64, irKey, nodeID, typeURL, responseNonce string, unsubscribed, ackedCandidates []string) {
	byNode := s.nacks[irKey]
	if byNode == nil {
		return
	}
	byType := byNode[nodeID]
	if byType == nil {
		return
	}
	byRes := byType[typeURL]
	if len(byRes) == 0 {
		return
	}

	var keysToClear []string
	for _, resKey := range unsubscribed {
		if _, ok := byRes[resKey]; ok {
			keysToClear = append(keysToClear, resKey)
		}
	}
	for _, resKey := range ackedCandidates {
		if existing, ok := byRes[resKey]; ok && !sameNACKResponse(existing, streamID, true, responseNonce) {
			keysToClear = append(keysToClear, resKey)
		}
	}
	if len(keysToClear) == 0 {
		return
	}

	s.deleteResourceNACKKeys(irKey, nodeID, typeURL, keysToClear)
}

func (s *snapshotCache) deleteResourceNACKKeys(irKey, nodeID, typeURL string, keysToClear []string) {
	prevSummary := s.summarizeNACKs(irKey)
	byNode := s.nacks[irKey]
	byType := byNode[nodeID]
	byRes := byType[typeURL]

	for _, resKey := range keysToClear {
		delete(byRes, resKey)
	}
	if len(byRes) == 0 {
		delete(byType, typeURL)
	}
	if len(byType) == 0 {
		delete(byNode, nodeID)
	}
	if len(byNode) == 0 {
		delete(s.nacks, irKey)
	}
	nextSummary := s.summarizeNACKs(irKey)
	s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
}

// clearStreamNACKs removes active NACKs recorded on a closed stream for a node that still has
// another active stream (e.g. during overlapping pod reconnection).
// Must be called with s.mu held.
func (s *snapshotCache) clearStreamNACKs(nodeID string, streamID int64, isDelta bool) {
	if nodeID == "" || len(s.nacks) == 0 {
		return
	}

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
		byType := byNode[nodeID]
		for typeURL, byRes := range byType {
			for resKey, n := range byRes {
				if n.streamID == streamID && n.isDelta == isDelta {
					delete(byRes, resKey)
				}
			}
			if len(byRes) == 0 {
				delete(byType, typeURL)
			}
		}
		if len(byType) == 0 {
			delete(byNode, nodeID)
		}
		if len(byNode) == 0 {
			delete(s.nacks, irKey)
		}
		nextSummary := s.summarizeNACKs(irKey)
		s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
	}
}

// clearNodeNACKs removes any active NACKs for a disconnected Envoy node.
// Must be called with s.mu held.
func (s *snapshotCache) clearNodeNACKs(nodeID string) {
	if nodeID == "" || len(s.nacks) == 0 {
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

// clearIRKeyNACKs removes all tracked NACKs for an IR key when its snapshot is deleted.
// Must be called with s.mu held.
func (s *snapshotCache) clearIRKeyNACKs(irKey string) {
	if _, ok := s.nacks[irKey]; !ok {
		return
	}
	prevSummary := s.summarizeNACKs(irKey)
	delete(s.nacks, irKey)
	s.notifyIfNACKChanged(irKey, prevSummary, nil)
}

// summarizeNACKs aggregates active NACKs for irKey deterministically across nodes,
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

	for _, byType := range byNode {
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
