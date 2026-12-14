// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

import (
	"slices"

	ktypes "k8s.io/apimachinery/pkg/types"
)

// ServiceAccountBinding is the service account a snapshot of an irKey was published for.
type ServiceAccountBinding struct {
	ServiceAccount ktypes.NamespacedName
	// Epoch changes whenever an irKey is bound anew: on its first snapshot, on the
	// first snapshot after a deletion, and when its service account changes.
	// Holders of an older epoch must not receive snapshots of a newer one, even
	// when the service account name is the same.
	Epoch uint64
}

// maxBoundVersions bounds how many recent snapshot versions per irKey keep their
// binding, so that a response computed just before a newer snapshot was
// published can still be authorized against the exact version it carries.
const maxBoundVersions = 16

type irKeyBinding struct {
	current ServiceAccountBinding
	// versions maps each recent snapshot version of the irKey to its binding;
	// order lists those versions oldest first for pruning.
	versions map[string]ServiceAccountBinding
	order    []string
}

// bindSnapshot records the service account the versions of irKey were published
// for. A version bound again, such as the cluster version a fast endpoint update
// keeps, becomes the most recent one, so it is not pruned while still in use.
// Deleting irKey drops its binding and every recorded version, so responses
// from deleted or older snapshots are no longer authorized.
func (s *snapshotCache) bindSnapshot(irKey string, serviceAccount ktypes.NamespacedName, versions []string, deleted bool) {
	s.bindingsMu.Lock()
	defer s.bindingsMu.Unlock()

	if deleted {
		delete(s.bindings, irKey)
		return
	}
	b := s.bindings[irKey]
	if b == nil || b.current.ServiceAccount != serviceAccount {
		s.bindingEpoch++
		b = &irKeyBinding{
			current:  ServiceAccountBinding{ServiceAccount: serviceAccount, Epoch: s.bindingEpoch},
			versions: make(map[string]ServiceAccountBinding),
		}
		s.bindings[irKey] = b
	}
	for _, version := range versions {
		if _, ok := b.versions[version]; ok {
			b.order = slices.DeleteFunc(b.order, func(v string) bool { return v == version })
		}
		b.versions[version] = b.current
		b.order = append(b.order, version)
	}
	for len(b.order) > maxBoundVersions {
		delete(b.versions, b.order[0])
		b.order = b.order[1:]
	}
}

func (s *snapshotCache) ServiceAccountBinding(irKey string) (ServiceAccountBinding, bool) {
	s.bindingsMu.RLock()
	defer s.bindingsMu.RUnlock()

	b, ok := s.bindings[irKey]
	if !ok {
		return ServiceAccountBinding{}, false
	}
	return b.current, true
}

func (s *snapshotCache) ServiceAccountBindingForVersion(irKey, version string) (ServiceAccountBinding, bool) {
	s.bindingsMu.RLock()
	defer s.bindingsMu.RUnlock()

	b, ok := s.bindings[irKey]
	if !ok {
		return ServiceAccountBinding{}, false
	}
	binding, ok := b.versions[version]
	return binding, ok
}
