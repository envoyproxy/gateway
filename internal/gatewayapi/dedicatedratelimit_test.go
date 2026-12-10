// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestRateLimitClientCertCache(t *testing.T) {
	now := time.Now()
	newCA := func() *crypto.CA {
		certPEM, keyPEM, err := crypto.GenerateCA(crypto.RLSCACommonName, 24*time.Hour, now)
		require.NoError(t, err)
		ca, err := crypto.ParseCA(certPEM, keyPEM, now)
		require.NoError(t, err)
		return ca
	}
	ca := newCA()
	id := scope.Gateway(types.NamespacedName{Namespace: "ns", Name: "gw"})
	host := id.ServiceFQDN("ns", "cluster.local")

	cache := NewRateLimitClientCertCache()
	cert1, key1, err := cache.get(id, ca, host, now)
	require.NoError(t, err)

	// The cached certificate is reused while it matches.
	cert2, key2, err := cache.get(id, ca, host, now)
	require.NoError(t, err)
	require.Equal(t, cert1, cert2)
	require.Equal(t, key1, key2)

	// A different identity, a new CA or an expired certificate gets a new one.
	cert3, _, err := cache.get(id, ca, id.ServiceFQDN("other", "cluster.local"), now)
	require.NoError(t, err)
	require.NotEqual(t, cert1, cert3)

	ca2 := newCA()
	cert4, _, err := cache.get(id, ca2, host, now)
	require.NoError(t, err)
	require.NotEqual(t, cert3, cert4)
	require.True(t, ca2.LeafMatches(cert4, mustGet(t, cache, id).keyPEM, cacheReq(host), now))
}

func mustGet(t *testing.T, c *RateLimitClientCertCache, id scope.Identity) rateLimitClientCert {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	cert, ok := c.certs[id]
	require.True(t, ok)
	return cert
}

func TestAddCredentialVersion(t *testing.T) {
	secret := func(uid, rv string, data map[string][]byte) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "s", UID: types.UID(uid), ResourceVersion: rv},
			Data:       data,
		}
	}
	version := func(purpose ir.RateLimitCredentialPurpose, keys []string, s *corev1.Secret) string {
		d := &dedicatedRateLimit{}
		d.addCredentialVersion(&ir.RateLimitCredential{
			Purpose:         purpose,
			SecretNamespace: "ns",
			SecretName:      "s",
			Keys:            keys,
			Valid:           true,
		}, s)
		return d.credentialVer
	}
	tlsKeys := []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey}
	tlsData := func(cert, key string) map[string][]byte {
		return map[string][]byte{corev1.TLSCertKey: []byte(cert), corev1.TLSPrivateKeyKey: []byte(key)}
	}

	t.Run("redis tls follows the certificate content", func(t *testing.T) {
		base := version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-1", "1", tlsData("cert-1", "key-1")))
		// Metadata-only updates and a recreated Secret with the same certificate keep the version.
		require.Equal(t, base, version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-2", "7", tlsData("cert-1", "key-1"))))
		// A new certificate changes it.
		require.NotEqual(t, base, version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-1", "2", tlsData("cert-2", "key-2"))))
		// The private key is never part of the version.
		require.NotContains(t, base, "key-1")
		require.Equal(t, base, version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-1", "1", tlsData("cert-1", "other-key"))))
	})

	t.Run("redis url follows the Secret metadata, not its value", func(t *testing.T) {
		urlKeys := []string{"url"}
		url := func(v string) map[string][]byte { return map[string][]byte{"url": []byte(v)} }
		base := version(ir.RateLimitCredentialRedisURL, urlKeys, secret("uid-1", "1", url("redis://:pw1@redis:6379")))
		require.Equal(t, base, version(ir.RateLimitCredentialRedisURL, urlKeys, secret("uid-1", "1", url("redis://:pw2@redis:6379"))))
		require.NotEqual(t, base, version(ir.RateLimitCredentialRedisURL, urlKeys, secret("uid-1", "2", url("redis://:pw1@redis:6379"))))
		require.NotEqual(t, base, version(ir.RateLimitCredentialRedisURL, urlKeys, secret("uid-2", "1", url("redis://:pw1@redis:6379"))))
	})

	t.Run("missing secret", func(t *testing.T) {
		require.NotEqual(t,
			version(ir.RateLimitCredentialRedisTLS, tlsKeys, nil),
			version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-1", "1", tlsData("cert-1", "key-1"))))
	})
}
