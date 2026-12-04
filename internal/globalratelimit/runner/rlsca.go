// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/logging"
)

const (
	// rlsCARefreshInterval is how long the configuration server keeps the RLS CA it read from
	// the RLS CA Secret before reading the Secret again for new TLS handshakes.
	rlsCARefreshInterval = 10 * time.Second
	// rlsCAReadTimeout bounds how long a TLS handshake waits for the RLS CA Secret to be read.
	rlsCAReadTimeout = 5 * time.Second
)

// rlsCASource returns the RLS CA that dedicated rate limit services' configuration client
// certificates must chain to, or nil when no valid RLS CA is available.
type rlsCASource interface {
	Pool() *x509.CertPool
}

// secretRLSCASource reads the RLS CA from the RLS CA Secret in the controller namespace, and
// re-reads it at most every ttl, so creating, fixing or replacing the Secret takes effect for
// new TLS handshakes without a restart.
type secretRLSCASource struct {
	// reader returns the reader used to read the Secret, or nil while none is available.
	reader func() client.Reader
	key    types.NamespacedName
	ttl    time.Duration
	now    func() time.Time
	logger logging.Logger

	mu          sync.Mutex
	pool        *x509.CertPool
	fetchedAt   time.Time
	fetched     bool
	fingerprint string
	lastErr     string
}

func newSecretRLSCASource(reader func() client.Reader, namespace string, logger logging.Logger) *secretRLSCASource {
	return &secretRLSCASource{
		reader: reader,
		key:    types.NamespacedName{Namespace: namespace, Name: scope.CASecretName},
		ttl:    rlsCARefreshInterval,
		now:    time.Now,
		logger: logger,
	}
}

// Pool returns the RLS CA as a certificate pool, or nil when the Secret is missing, can't be
// read or doesn't hold a valid CA.
func (s *secretRLSCASource) Pool() *x509.CertPool {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	if s.fetched && now.Sub(s.fetchedAt) < s.ttl {
		return s.pool
	}

	reader := s.reader()
	if reader == nil {
		// The Kubernetes client isn't ready yet; try again on the next handshake.
		s.setError(errors.New("kubernetes client is not ready"))
		s.pool, s.fingerprint = nil, ""
		return nil
	}

	ca, err := s.load(reader, now)
	s.fetched, s.fetchedAt = true, now
	if err != nil {
		s.setError(err)
		s.pool, s.fingerprint = nil, ""
		return nil
	}

	s.lastErr = ""
	if fp := ca.Fingerprint(); fp != s.fingerprint {
		s.logger.Info("loaded the RLS CA for dedicated rate limit configuration clients",
			"secret", s.key.String(), "fingerprint", fp)
		s.fingerprint = fp
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	s.pool = pool
	return pool
}

func (s *secretRLSCASource) load(reader client.Reader, now time.Time) (*crypto.CA, error) {
	ctx, cancel := context.WithTimeout(context.Background(), rlsCAReadTimeout)
	defer cancel()

	secret := &corev1.Secret{}
	if err := reader.Get(ctx, s.key, secret); err != nil {
		return nil, fmt.Errorf("failed to get the RLS CA secret %s: %w", s.key, err)
	}
	ca, err := crypto.ParseCA(secret.Data[corev1.TLSCertKey], secret.Data[corev1.TLSPrivateKeyKey], now)
	if err != nil {
		return nil, fmt.Errorf("invalid RLS CA secret %s: %w", s.key, err)
	}
	return ca, nil
}

// setError logs err when it differs from the previous error, so a persistently missing Secret
// is logged once rather than on every refresh.
func (s *secretRLSCASource) setError(err error) {
	if msg := err.Error(); msg != s.lastErr {
		s.lastErr = msg
		s.logger.Info("no valid RLS CA, rejecting dedicated rate limit configuration clients", "reason", msg)
	}
}
