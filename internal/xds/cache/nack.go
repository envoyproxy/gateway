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

type nodeNACK struct {
	typeURL       string
	responseNonce string
	code          int32
	message       string
}

// irNACKMap maps irKey -> nodeID -> typeURL -> active NACK.
type irNACKMap map[string]map[string]map[string]nodeNACK

func (s *snapshotCache) SetOnNACKChange(fn OnNACKChangeFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onNACKChange = fn
}

// handleDiscoveryNACKOrACK updates the tracked NACK state for (irKey, nodeID, typeURL)
// from an incoming SotW or Delta DiscoveryRequest. Must be called with s.mu held.
func (s *snapshotCache) handleDiscoveryNACKOrACK(irKey, nodeID, typeURL, responseNonce string, errDetail *statusv3.Status) {
	if irKey == "" || nodeID == "" || typeURL == "" {
		return
	}

	if errDetail != nil {
		prevSummary := s.summarizeNACKs(irKey)
		byNode := s.nacks[irKey]
		if byNode == nil {
			byNode = make(map[string]map[string]nodeNACK)
			s.nacks[irKey] = byNode
		}
		byType := byNode[nodeID]
		if byType == nil {
			byType = make(map[string]nodeNACK)
			byNode[nodeID] = byType
		}
		byType[typeURL] = nodeNACK{
			typeURL:       typeURL,
			responseNonce: responseNonce,
			code:          errDetail.Code,
			message:       errDetail.Message,
		}
		nextSummary := s.summarizeNACKs(irKey)
		s.notifyIfNACKChanged(irKey, prevSummary, nextSummary)
		return
	}

	// An empty response_nonce is an initial subscription or resource watch update
	// rather than an ACK of a previously pushed response.
	if responseNonce == "" {
		return
	}

	byNode := s.nacks[irKey]
	if byNode == nil {
		return
	}
	byType := byNode[nodeID]
	if byType == nil {
		return
	}
	existing, hasNACK := byType[typeURL]
	if !hasNACK || existing.responseNonce == responseNonce {
		return
	}

	prevSummary := s.summarizeNACKs(irKey)
	delete(byType, typeURL)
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

// summarizeNACKs aggregates active NACKs for irKey deterministically across nodes
// and resource types, deduplicating identical rejections reported by multiple proxy replicas.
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
		for _, n := range byType {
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
	if idx := strings.LastIndex(typeURL, "."); idx >= 0 && idx+1 < len(typeURL) {
		return typeURL[idx+1:]
	}
	if idx := strings.LastIndex(typeURL, "/"); idx >= 0 && idx+1 < len(typeURL) {
		return typeURL[idx+1:]
	}
	return typeURL
}
