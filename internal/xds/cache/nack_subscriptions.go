// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

import (
	"strings"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	stream "github.com/envoyproxy/go-control-plane/pkg/server/stream/v3"
)

type deltaSubscriptionMap map[int64]map[string]*stream.Subscription

// Mirror the subscription state maintained by the Delta server, including its
// legacy wildcard behavior. Requests must be tracked even before a snapshot exists.
func (s *snapshotCache) updateDeltaSubscription(streamID int64, req *discoveryv3.DeltaDiscoveryRequest) {
	if s.deltaSubscriptions == nil {
		s.deltaSubscriptions = make(deltaSubscriptionMap)
	}
	byType := s.deltaSubscriptions[streamID]
	if byType == nil {
		byType = make(map[string]*stream.Subscription)
		s.deltaSubscriptions[streamID] = byType
	}
	sub := byType[req.GetTypeUrl()]
	if sub == nil {
		initial := stream.NewDeltaSubscription(req.GetResourceNamesSubscribe(), req.GetResourceNamesUnsubscribe(), nil, true)
		byType[req.GetTypeUrl()] = &initial
		return
	}
	sub.UpdateResourceSubscriptions(req.GetResourceNamesSubscribe(), req.GetResourceNamesUnsubscribe())
	// The server tracks returned versions; this mirror only needs subscriptions.
	clear(sub.ReturnedResources())
}

func (s *snapshotCache) deltaUnsubscriptions(streamID int64, irKey, nodeID, typeURL, nonce string) []string {
	sub := s.deltaSubscriptions[streamID][typeURL]
	if sub == nil || sub.IsWildcard() {
		return nil
	}
	isSubscribed := func(name string) bool {
		if name == "" {
			return len(sub.SubscribedResources()) > 0 || len(sub.SubscribedPrefixes()) > 0
		}
		if _, ok := sub.SubscribedResources()[name]; ok {
			return true
		}
		for prefix := range sub.SubscribedPrefixes() {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		}
		return false
	}
	var unsubscribed []string
	for name := range s.nacks[irKey][nodeID][streamKey{id: streamID, isDelta: true}][typeURL] {
		if !isSubscribed(name) {
			unsubscribed = append(unsubscribed, name)
		}
	}
	if rec, ok := s.lookupDeltaResponse(streamID, typeURL, nonce); ok {
		for _, names := range [][]string{rec.updated, rec.removed} {
			for _, name := range names {
				if !isSubscribed(name) {
					unsubscribed = append(unsubscribed, name)
				}
			}
		}
	}
	if !isSubscribed("") {
		unsubscribed = append(unsubscribed, "")
	}
	return unsubscribed
}
