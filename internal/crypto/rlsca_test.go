// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package crypto

import (
	"crypto/x509"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRLSCA(t *testing.T) {
	now := time.Now()
	certPEM, keyPEM, err := GenerateCA(RLSCACommonName, 24*time.Hour, now)
	require.NoError(t, err)

	ca, err := ParseCA(certPEM, keyPEM, now)
	require.NoError(t, err)
	require.NotEmpty(t, ca.Fingerprint())
	// The CA can only sign end certificates.
	require.True(t, ca.Cert.MaxPathLenZero)
	require.Zero(t, ca.Cert.MaxPathLen)

	// The CA is rejected outside its validity period.
	_, err = ParseCA(certPEM, keyPEM, now.Add(48*time.Hour))
	require.ErrorContains(t, err, "expired")

	// A key that doesn't match is rejected.
	_, otherKey, err := GenerateCA("other", time.Hour, now)
	require.NoError(t, err)
	_, err = ParseCA(certPEM, otherKey, now)
	require.ErrorContains(t, err, "does not match")

	uri, _ := url.Parse("urn:envoy-gateway:ratelimit:ns:gw")
	req := LeafRequest{
		CommonName:  "gw",
		DNSNames:    []string{"svc.ns.svc.cluster.local"},
		ExtKeyUsage: x509.ExtKeyUsageServerAuth,
		Lifetime:    365 * 24 * time.Hour, // longer than the CA
	}
	leafCert, leafKey, err := ca.Issue(&req, now)
	require.NoError(t, err)
	require.True(t, ca.LeafMatches(leafCert, leafKey, &req, now))

	// The leaf expiry is capped at the CA expiry, and it is valid for replicas whose clocks run
	// behind.
	notBefore, notAfter, err := CertificateValidity(leafCert)
	require.NoError(t, err)
	require.False(t, notAfter.After(ca.Cert.NotAfter))
	require.True(t, ca.LeafMatches(leafCert, leafKey, &req, now.Add(-30*time.Minute)))
	require.False(t, notBefore.Before(ca.Cert.NotBefore))

	// A CA parsed from its certificate alone verifies leaves but can't issue them.
	verifier, err := ParseCACertificate(certPEM, now)
	require.NoError(t, err)
	require.Nil(t, verifier.Key)
	require.True(t, verifier.LeafMatches(leafCert, leafKey, &req, now))
	_, _, err = verifier.Issue(&req, now)
	require.Error(t, err)

	// A different SAN, usage or URI doesn't match.
	other := req
	other.DNSNames = []string{"other.ns.svc.cluster.local"}
	require.False(t, ca.LeafMatches(leafCert, leafKey, &other, now))
	other = req
	other.ExtKeyUsage = x509.ExtKeyUsageClientAuth
	require.False(t, ca.LeafMatches(leafCert, leafKey, &other, now))
	other = req
	other.URIs = []*url.URL{uri}
	require.False(t, ca.LeafMatches(leafCert, leafKey, &other, now))

	// A leaf from another CA doesn't match.
	otherCertPEM, otherKeyPEM, err := GenerateCA("other", time.Hour, now)
	require.NoError(t, err)
	otherCA, err := ParseCA(otherCertPEM, otherKeyPEM, now)
	require.NoError(t, err)
	require.False(t, otherCA.LeafMatches(leafCert, leafKey, &req, now))
}
