// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

// markSnapshotDeleted records a generation boundary for every stream that
// could still receive an ACK or NACK for the deleted snapshot. The boundary
// survives recreation of the same IR key and is discarded on stream close.
func (s *snapshotCache) markSnapshotDeleted(irKey string) {
	if s.snapshotDeletedAt == nil {
		s.snapshotDeletedAt = make(map[streamKey]uint64)
	}
	boundary := s.nextSeq()
	for _, delta := range []bool{false, true} {
		nodes := s.streamIDNodeInfo
		if delta {
			nodes = s.deltaStreamIDNodeInfo
		}
		for id, node := range nodes {
			if node.GetCluster() == irKey {
				s.snapshotDeletedAt[streamKey{id: id, isDelta: delta}] = boundary
			}
		}
	}
}

func (s *snapshotCache) staleSnapshotResponse(sk streamKey, pubSeq uint64) bool {
	boundary := s.snapshotDeletedAt[sk]
	return boundary != 0 && pubSeq <= boundary
}

// pruneAckHistory keeps ACK revisions until all older publications and
// correlated responses have left the history. Resource count is independent
// of the number of responses a proxy can have in flight.
func (s *snapshotCache) pruneAckHistory(irKey string) {
	for nodeID, byType := range s.ackedPubSeq[irKey] {
		for key := range byType {
			s.pruneNodeACKHistory(irKey, nodeID, key)
		}
	}
}

// An old response for one resource must not keep ACK history for unrelated
// resources alive. Publication history also permits a response built for an
// older snapshot to reach the callback after a newer publication.
func (s *snapshotCache) pruneNodeACKHistory(irKey, nodeID string, key ackTypeKey) {
	byResource := s.ackedPubSeq[irKey][nodeID][key]
	history := s.publications[irKey][key.typeURL]
	if len(byResource) == 0 || history == nil || len(history.order) == 0 {
		return
	}
	oldestPublication := history.versions[history.order[0]]
	oldest := make(map[string]uint64)
	remember := func(name string, pubSeq uint64) {
		if previous, ok := oldest[name]; !ok || pubSeq < previous {
			oldest[name] = pubSeq
		}
	}
	if key.isDelta {
		for id, node := range s.deltaStreamIDNodeInfo {
			if node.GetId() != nodeID || node.GetCluster() != irKey {
				continue
			}
			for _, rec := range s.deltaResponses[id][key.typeURL] {
				if rec.pubSeq == 0 || rec.pubSeq >= oldestPublication {
					continue
				}
				for _, names := range [][]string{rec.updated, rec.removed} {
					for _, name := range names {
						remember(name, rec.pubSeq)
					}
				}
			}
		}
	} else {
		for id, node := range s.streamIDNodeInfo {
			if node.GetId() != nodeID || node.GetCluster() != irKey {
				continue
			}
			for _, rec := range s.sotwResponses[id][key.typeURL] {
				if rec.pubSeq == 0 || rec.pubSeq >= oldestPublication {
					continue
				}
				remember("", rec.pubSeq)
				for _, name := range rec.names {
					remember(name, rec.pubSeq)
				}
			}
		}
	}
	for name, seq := range byResource {
		floor := oldestPublication
		if old, ok := oldest[name]; ok {
			floor = old
		}
		if seq <= floor {
			delete(byResource, name)
		}
	}
}
