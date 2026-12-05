// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package scope

import (
	"sync"

	"k8s.io/apimachinery/pkg/types"
)

// Reasons of the Gateway RateLimitReady condition.
const (
	ConditionRateLimitReady = "RateLimitReady"

	ReasonReady                  = "Ready"
	ReasonPendingObservation     = "PendingObservation"
	ReasonInvalidCredentials     = "InvalidCredentials"
	ReasonCertificateUnavailable = "CertificateUnavailable"
	ReasonProvisioningFailed     = "ProvisioningFailed"
	ReasonRolloutFailed          = "RolloutFailed"
	ReasonProvisioning           = "Provisioning"
	ReasonRollingOut             = "RollingOut"
	ReasonNoReadyEndpoints       = "NoReadyEndpoints"
)

// Annotations set on the pod template of a dedicated RLS.
const (
	// AnnotationCredentialVersion holds RateLimitInfra.CredentialVersion.
	AnnotationCredentialVersion = "gateway.envoyproxy.io/ratelimit-credential-version"
	// AnnotationCertificateVersion holds a hash of the certificates in the RLS certificate Secret.
	AnnotationCertificateVersion = "gateway.envoyproxy.io/ratelimit-certificate-version"
)

// ProvisioningResult is the outcome of the latest reconciliation of the infrastructure of a
// dedicated RLS, reported by the infrastructure manager.
type ProvisioningResult struct {
	// Namespace and Name locate the RLS Deployment and Service.
	Namespace string
	Name      string
	// Reason is empty on success, or one of ReasonInvalidCredentials,
	// ReasonCertificateUnavailable and ReasonProvisioningFailed.
	Reason string
	// Message describes the failure without exposing credential values.
	Message string
	// CredentialVersion and CertificateVersion are the versions the pod template must carry for
	// the current desired configuration.
	CredentialVersion  string
	CertificateVersion string
}

// ProvisioningStore holds the latest ProvisioningResult of each dedicated RLS, keyed by Gateway,
// so the Gateway status can report RateLimitReady. It is safe for concurrent use.
type ProvisioningStore struct {
	mu       sync.RWMutex
	results  map[types.NamespacedName]ProvisioningResult
	onChange func(types.NamespacedName)
}

// NewProvisioningStore returns an empty ProvisioningStore.
func NewProvisioningStore() *ProvisioningStore {
	return &ProvisioningStore{results: map[types.NamespacedName]ProvisioningResult{}}
}

// SetOnChange registers a function called, outside the store lock, whenever the result of a
// Gateway changes or is deleted.
func (s *ProvisioningStore) SetOnChange(fn func(types.NamespacedName)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = fn
}

// Store records the result for the Gateway gw.
func (s *ProvisioningStore) Store(gw types.NamespacedName, r *ProvisioningResult) {
	if s == nil {
		return
	}
	s.mu.Lock()
	old, existed := s.results[gw]
	s.results[gw] = *r
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil && (!existed || old != *r) {
		fn(gw)
	}
}

// Delete forgets the result for the Gateway gw.
func (s *ProvisioningStore) Delete(gw types.NamespacedName) {
	if s == nil {
		return
	}
	s.mu.Lock()
	_, existed := s.results[gw]
	delete(s.results, gw)
	fn := s.onChange
	s.mu.Unlock()
	if fn != nil && existed {
		fn(gw)
	}
}

// Load returns the result for the Gateway gw, if any.
func (s *ProvisioningStore) Load(gw types.NamespacedName) (ProvisioningResult, bool) {
	if s == nil {
		return ProvisioningResult{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.results[gw]
	return r, ok
}
