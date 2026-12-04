// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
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
