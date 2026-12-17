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
	responseNonce string
	code          int32
	message       string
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
func (s *snapshotCache) handleSotWNACKOrACK(irKey, nodeID, typeURL, responseNonce string, errDetail *statusv3.Status) {
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}

	if errDetail != nil {
		s.recordNACKs(irKey, nodeID, typeURL, responseNonce, []string{""}, errDetail)
		return
	}

	// An empty response_nonce is an initial subscription or watch update, not an ACK.
	if responseNonce == "" {
		return
	}

	s.clearTypeNACKsIfNewerNonce(irKey, nodeID, typeURL, responseNonce)
}

// handleDeltaNACKOrACK updates NACK state for a DeltaDiscoveryRequest.
// Delta responses only carry changed/removed resources, so a Delta NACK is scoped to
// the rejected resource(s) from the correlated response, and a subsequent Delta ACK
// only clears NACKs for resources actually updated or removed in that ACKed delta.
// Must be called with s.mu held.
func (s *snapshotCache) handleDeltaNACKOrACK(streamID int64, irKey, nodeID, typeURL, responseNonce string, errDetail *statusv3.Status) {
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}

	rec, hasRecord := s.consumeDeltaResponse(streamID, typeURL, responseNonce)

	if errDetail != nil {
		resourceKeys := []string{""}
		if hasRecord {
			if names := rejectedDeltaResourceNames(rec, errDetail.Message); len(names) > 0 {
				resourceKeys = names
			}
		}
		s.recordNACKs(irKey, nodeID, typeURL, responseNonce, resourceKeys, errDetail)
		return
	}

	// An empty response_nonce is an initial subscription or resource subscribe/unsubscribe, not an ACK.
	if responseNonce == "" {
		return
	}

	if !hasRecord {
		// No tracked delta response for this nonce (e.g. a direct callback invocation without
		// OnStreamDeltaResponse); only clear whole-type fallback entries so per-resource
		// Delta NACKs are never dropped by an uncorrelated ACK.
		s.clearResourceNACKs(irKey, nodeID, typeURL, responseNonce, []string{""})
		return
	}

	ackedResources := make([]string, 0, len(rec.updated)+len(rec.removed)+1)
	ackedResources = append(ackedResources, "")
	ackedResources = append(ackedResources, rec.updated...)
	ackedResources = append(ackedResources, rec.removed...)
	s.clearResourceNACKs(irKey, nodeID, typeURL, responseNonce, ackedResources)
}

// rejectedDeltaResourceNames picks which resource names from a rejected delta response
// should be tracked as NACKed. When a multi-resource delta is rejected and Envoy's error
// message names specific resource(s) from that delta, only those named resources are
// tracked so unaffected resources in the same batch do not stay stuck in NACK state.
func rejectedDeltaResourceNames(rec deltaResponseRecord, errMsg string) []string {
	all := make([]string, 0, len(rec.updated)+len(rec.removed))
	all = append(all, rec.updated...)
	all = append(all, rec.removed...)
	if len(all) <= 1 || errMsg == "" {
		return all
	}

	var matched []string
	for _, name := range all {
		if strings.Contains(errMsg, name) {
			matched = append(matched, name)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	return all
}

func (s *snapshotCache) recordNACKs(irKey, nodeID, typeURL, responseNonce string, resourceKeys []string, errDetail *statusv3.Status) {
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
	entry := nodeNACK{
		typeURL:       typeURL,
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

func (s *snapshotCache) clearTypeNACKsIfNewerNonce(irKey, nodeID, typeURL, responseNonce string) {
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
		if existing.responseNonce != responseNonce {
			keysToClear = append(keysToClear, resKey)
		}
	}
	if len(keysToClear) == 0 {
		return
	}

	s.deleteResourceNACKKeys(irKey, nodeID, typeURL, keysToClear)
}

func (s *snapshotCache) clearResourceNACKs(irKey, nodeID, typeURL, responseNonce string, resourceKeys []string) {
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
	for _, resKey := range resourceKeys {
		if existing, ok := byRes[resKey]; ok && existing.responseNonce != responseNonce {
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
