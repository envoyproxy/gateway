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

const maxInFlightDeltaResponses = 64

type streamKey struct {
	id      int64
	isDelta bool
}

type nodeNACK struct {
	typeURL       string
	responseNonce string
	code          int32
	message       string
}

type deltaResponseRecord struct {
	nonce    string
	updated  []string
	removed  []string
	rejected bool
}

// irNACKMap maps irKey -> nodeID -> streamKey -> typeURL -> resourceName ("" for whole-type) -> NACK.
// NACKs are strictly stream-scoped; overlapping streams during a proxy reconnect reconcile when the old stream closes.
type irNACKMap map[string]map[string]map[streamKey]map[string]map[string]nodeNACK

// deltaResponseMap maps streamID -> typeURL -> bounded recent delta responses.
type deltaResponseMap map[int64]map[string][]deltaResponseRecord

func (s *snapshotCache) SetOnNACKChange(fn OnNACKChangeFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onNACKChange = fn
}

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

	if s.deltaResponses == nil {
		s.deltaResponses = make(deltaResponseMap)
	}
	byType := s.deltaResponses[streamID]
	if byType == nil {
		byType = make(map[string][]deltaResponseRecord)
		s.deltaResponses[streamID] = byType
	}
	rec := deltaResponseRecord{
		nonce:   resp.GetNonce(),
		updated: updated,
		removed: removed,
	}
	records := byType[typeURL]
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == rec.nonce {
			records[i] = rec
			byType[typeURL] = records
			return
		}
	}
	if len(records) == maxInFlightDeltaResponses {
		copy(records, records[1:])
		records[maxInFlightDeltaResponses-1] = rec
	} else {
		records = append(records, rec)
	}
	byType[typeURL] = records
}

// Must be called with s.mu held.
func (s *snapshotCache) lookupDeltaResponse(streamID int64, typeURL, nonce string) (deltaResponseRecord, bool) {
	if nonce == "" {
		return deltaResponseRecord{}, false
	}
	records := s.deltaResponses[streamID][typeURL]
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].nonce == nonce {
			return records[i], true
		}
	}
	return deltaResponseRecord{}, false
}

// Must be called with s.mu held.
func (s *snapshotCache) markDeltaResponseRejected(streamID int64, typeURL, nonce string) {
	if nonce == "" {
		return
	}
	records := s.deltaResponses[streamID][typeURL]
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
	for _, existing := range s.nacks[irKey][nodeID][sk][typeURL] {
		if existing.responseNonce == nonce {
			return true
		}
	}
	return false
}

// Must be called with s.mu held.
func (s *snapshotCache) handleSotWNACKOrACK(streamID int64, irKey, nodeID string, req *discoveryv3.DiscoveryRequest) {
	typeURL, responseNonce, errDetail := req.GetTypeUrl(), req.GetResponseNonce(), req.GetErrorDetail()
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}
	sk := streamKey{id: streamID, isDelta: false}

	if errDetail != nil {
		s.recordStreamNACKs(sk, irKey, nodeID, typeURL, responseNonce, []string{""}, nil, errDetail)
		return
	}
	// An empty response_nonce is an initial subscription or watch update, not an ACK.
	if responseNonce == "" || len(s.nacks[irKey][nodeID][sk][typeURL]) == 0 {
		return
	}
	s.clearStreamTypeNACKs(sk, irKey, nodeID, typeURL, responseNonce, []string{""}, nil)
}

// Must be called with s.mu held.
func (s *snapshotCache) handleDeltaNACKOrACK(streamID int64, irKey, nodeID string, req *discoveryv3.DeltaDiscoveryRequest) {
	typeURL, responseNonce, errDetail := req.GetTypeUrl(), req.GetResponseNonce(), req.GetErrorDetail()
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}
	sk := streamKey{id: streamID, isDelta: true}
	if errDetail == nil && len(s.nacks[irKey][nodeID][sk][typeURL]) == 0 {
		return
	}

	rec, hasRecord := s.lookupDeltaResponse(streamID, typeURL, responseNonce)

	var unsubscribed []string
	var unsubSet map[string]struct{}
	for _, name := range req.GetResourceNamesUnsubscribe() {
		if name != "" && name != "*" {
			if unsubSet == nil {
				unsubSet = make(map[string]struct{}, len(req.GetResourceNamesUnsubscribe()))
			}
			if _, dup := unsubSet[name]; !dup {
				unsubSet[name] = struct{}{}
				unsubscribed = append(unsubscribed, name)
			}
		}
	}

	if errDetail != nil {
		s.markDeltaResponseRejected(streamID, typeURL, responseNonce)
		resourceKeys := []string{""}
		if hasRecord && (len(rec.updated) > 0 || len(rec.removed) > 0) {
			resourceKeys = deltaResponseResourceNames(&rec, unsubSet)
		}
		s.recordStreamNACKs(sk, irKey, nodeID, typeURL, responseNonce, resourceKeys, unsubscribed, errDetail)
		return
	}

	var ackedKeys []string
	isRejectedEcho := (hasRecord && rec.rejected) || s.streamHasNACKNonce(irKey, nodeID, sk, typeURL, responseNonce)
	if responseNonce != "" && !isRejectedEcho {
		if !hasRecord {
			ackedKeys = []string{""}
		} else {
			ackedKeys = make([]string, 0, len(rec.updated)+len(rec.removed)+1)
			ackedKeys = append(ackedKeys, "")
			ackedKeys = append(ackedKeys, rec.updated...)
			ackedKeys = append(ackedKeys, rec.removed...)
		}
	}
	s.clearStreamTypeNACKs(sk, irKey, nodeID, typeURL, responseNonce, ackedKeys, unsubscribed)
}

func deltaResponseResourceNames(rec *deltaResponseRecord, exclude map[string]struct{}) []string {
	total := len(rec.updated) + len(rec.removed)
	names := make([]string, 0, total)
	seen := make(map[string]struct{}, total)
	add := func(list []string) {
		for _, name := range list {
			if _, skip := exclude[name]; skip {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}
	add(rec.updated)
	add(rec.removed)
	return names
}

// Must be called with s.mu held.
func (s *snapshotCache) recordStreamNACKs(
	sk streamKey,
	irKey, nodeID, typeURL, responseNonce string,
	resourceKeys, unsubscribed []string,
	errDetail *statusv3.Status,
) {
	prevSummary := s.summarizeNACKs(irKey)
	changed := false

	if byRes := s.nacks[irKey][nodeID][sk][typeURL]; len(byRes) > 0 {
		for _, name := range unsubscribed {
			if _, ok := byRes[name]; ok {
				delete(byRes, name)
				changed = true
			}
		}
	}

	if len(resourceKeys) > 0 {
		if s.nacks == nil {
			s.nacks = make(irNACKMap)
		}
		byNode := s.nacks[irKey]
		if byNode == nil {
			byNode = make(map[string]map[streamKey]map[string]map[string]nodeNACK)
			s.nacks[irKey] = byNode
		}
		byStream := byNode[nodeID]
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
		for _, resKey := range resourceKeys {
			byRes[resKey] = nodeNACK{
				typeURL:       typeURL,
				responseNonce: responseNonce,
				code:          errDetail.Code,
				message:       errDetail.Message,
			}
		}
		changed = true
	}

	s.cleanupEmptyNACKMaps(irKey, nodeID, sk, typeURL)
	if changed {
		s.notifyIfNACKChanged(irKey, prevSummary, s.summarizeNACKs(irKey))
	}
}

// Must be called with s.mu held.
func (s *snapshotCache) clearStreamTypeNACKs(
	sk streamKey,
	irKey, nodeID, typeURL, responseNonce string,
	ackedKeys, unsubscribed []string,
) {
	if len(ackedKeys) == 0 && len(unsubscribed) == 0 {
		return
	}
	byRes := s.nacks[irKey][nodeID][sk][typeURL]
	if len(byRes) == 0 {
		return
	}

	prevSummary := s.summarizeNACKs(irKey)
	changed := false
	for _, name := range unsubscribed {
		if _, ok := byRes[name]; ok {
			delete(byRes, name)
			changed = true
		}
	}
	for _, resKey := range ackedKeys {
		existing, ok := byRes[resKey]
		if !ok || existing.responseNonce == responseNonce {
			continue
		}
		delete(byRes, resKey)
		changed = true
	}
	if !changed {
		return
	}

	s.cleanupEmptyNACKMaps(irKey, nodeID, sk, typeURL)
	s.notifyIfNACKChanged(irKey, prevSummary, s.summarizeNACKs(irKey))
}

func (s *snapshotCache) cleanupEmptyNACKMaps(irKey, nodeID string, sk streamKey, typeURL string) {
	byNode := s.nacks[irKey]
	byStream := byNode[nodeID]
	byType := byStream[sk]
	if len(byType[typeURL]) == 0 {
		delete(byType, typeURL)
	}
	if len(byType) == 0 {
		delete(byStream, sk)
	}
	if len(byStream) == 0 {
		delete(byNode, nodeID)
	}
	if len(byNode) == 0 {
		delete(s.nacks, irKey)
	}
}

// Must be called with s.mu held.
func (s *snapshotCache) clearStreamNACKs(nodeID string, sk streamKey) {
	if nodeID == "" || len(s.nacks) == 0 {
		return
	}
	var affected []string
	for irKey, byNode := range s.nacks {
		if _, ok := byNode[nodeID][sk]; ok {
			affected = append(affected, irKey)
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
		s.notifyIfNACKChanged(irKey, prevSummary, s.summarizeNACKs(irKey))
	}
}

// clearNodeNACKs removes active NACKs for a disconnected Envoy node.
// Must be called with s.mu held.
func (s *snapshotCache) clearNodeNACKs(nodeID string) {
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
		delete(byNode, nodeID)
		if len(byNode) == 0 {
			delete(s.nacks, irKey)
		}
		s.notifyIfNACKChanged(irKey, prevSummary, s.summarizeNACKs(irKey))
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

// Must be called with s.mu held.
func (s *snapshotCache) summarizeNACKs(irKey string) *NACKSummary {
	byNode := s.nacks[irKey]
	if len(byNode) == 0 {
		return nil
	}

	type rejectionKey struct {
		typeURL string
		code    int32
		message string
	}
	seen := make(map[rejectionKey]struct{})
	var rejections []rejectionKey
	for _, byStream := range byNode {
		for _, byType := range byStream {
			for _, byRes := range byType {
				for _, n := range byRes {
					key := rejectionKey{
						typeURL: n.typeURL,
						code:    n.code,
						message: strings.TrimSpace(n.message),
					}
					if _, dup := seen[key]; !dup {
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

	slices.SortFunc(rejections, func(a, b rejectionKey) int {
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
