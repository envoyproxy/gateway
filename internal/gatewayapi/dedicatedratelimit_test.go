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
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestResolveDedicatedRateLimitCertificate(t *testing.T) {
	const controllerNS = "envoy-gateway-system"
	now := time.Now()
	caKeys := map[*crypto.CA][]byte{}
	newCA := func(t *testing.T) *crypto.CA {
		t.Helper()
		certPEM, keyPEM, err := crypto.GenerateCA(crypto.RLSCACommonName, 24*time.Hour, now)
		require.NoError(t, err)
		ca, err := crypto.ParseCA(certPEM, keyPEM, now)
		require.NoError(t, err)
		caKeys[ca] = keyPEM
		return ca
	}
	caSecret := func(ca *crypto.CA) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: controllerNS, Name: scope.CASecretName},
			Data:       map[string][]byte{corev1.TLSCertKey: ca.CertPEM, corev1.TLSPrivateKeyKey: caKeys[ca]},
		}
	}
	id := scope.GatewayIdentity(types.NamespacedName{Namespace: "ns", Name: "gw"})
	clientSecret := func(t *testing.T, ca *crypto.CA, namespace, host string) *corev1.Secret {
		t.Helper()
		certPEM, keyPEM, err := ca.Issue(crypto.ProxyClientLeafRequest(host), now)
		require.NoError(t, err)
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: id.ProxyClientSecretName()},
			Data:       map[string][]byte{corev1.TLSCertKey: certPEM, corev1.TLSPrivateKeyKey: keyPEM},
		}
	}
	ca, otherCA := newCA(t), newCA(t)
	host := id.ServiceFQDN(controllerNS, "cluster.local")
	valid := clientSecret(t, ca, controllerNS, host)

	tests := []struct {
		name     string
		secrets  []*corev1.Secret
		wantCert bool
	}{
		{
			// Reported by the infrastructure, which reads the same Secret.
			name:    "missing RLS CA",
			secrets: []*corev1.Secret{valid},
		},
		{
			name:    "proxy client certificate not issued yet",
			secrets: []*corev1.Secret{caSecret(ca)},
		},
		{
			name:     "proxy client certificate issued",
			secrets:  []*corev1.Secret{caSecret(ca), valid},
			wantCert: true,
		},
		{
			name:    "proxy client certificate issued by another CA",
			secrets: []*corev1.Secret{caSecret(ca), clientSecret(t, otherCA, controllerNS, host)},
		},
		{
			name:    "proxy client certificate issued for another identity",
			secrets: []*corev1.Secret{caSecret(ca), clientSecret(t, ca, controllerNS, id.ServiceFQDN("other", "cluster.local"))},
		},
		{
			name:    "proxy client certificate in another namespace",
			secrets: []*corev1.Secret{caSecret(ca), clientSecret(t, ca, "other", host)},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ttr := &Translator{TranslatorContext: &TranslatorContext{}, ControllerNamespace: controllerNS, DNSDomain: "cluster.local"}
			ttr.SetSecrets(tc.secrets)
			d := &dedicatedRateLimit{id: id, namespace: controllerNS}
			ttr.resolveDedicatedRateLimitCertificate(d)
			if !tc.wantCert {
				require.Nil(t, d.clientCert)
				require.Nil(t, d.caCert)
				return
			}
			require.Equal(t, &ir.TLSCertificate{
				Name:        "ratelimit-client/ns/gw",
				Certificate: valid.Data[corev1.TLSCertKey],
				PrivateKey:  valid.Data[corev1.TLSPrivateKeyKey],
			}, d.clientCert)
			require.Equal(t, ca.CertPEM, d.caCert)
		})
	}
}

func TestResolveDedicatedRateLimitURLCredential(t *testing.T) {
	for _, tc := range []struct {
		name  string
		data  map[string][]byte
		state ir.RateLimitCredentialState
	}{
		{name: "missing Secret", state: ir.RateLimitCredentialMissing},
		{name: "missing key", data: map[string][]byte{}, state: ir.RateLimitCredentialMissing},
		{name: "empty value", data: map[string][]byte{"url": {}}, state: ir.RateLimitCredentialInvalid},
		{name: "invalid URL", data: map[string][]byte{"url": []byte("redis://user:fake-password@redis:bad-port")}, state: ir.RateLimitCredentialInvalid},
		{name: "valid endpoints", data: map[string][]byte{"url": []byte("10.0.0.1:6379,redis.example.com:6379")}, state: ir.RateLimitCredentialValid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{TranslatorContext: &TranslatorContext{}}
			if tc.data != nil {
				tr.SetSecrets([]*corev1.Secret{{
					ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "redis-endpoint"},
					Data:       tc.data,
				}})
			}
			d := &dedicatedRateLimit{
				namespace: "ns",
				settings: &egv1a1.EnvoyProxyRateLimit{RateLimit: egv1a1.RateLimit{
					Backend: egv1a1.RateLimitDatabaseBackend{Redis: &egv1a1.RateLimitRedisSettings{
						URLRef: &egv1a1.RedisURLSource{SecretKeyRef: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: "redis-endpoint"},
							Key:                  "url",
						}},
					}},
				}},
			}
			tr.resolveDedicatedRateLimitCredentials(d)
			require.Len(t, d.credentials, 1)
			require.Equal(t, tc.state, d.credentials[0].State)

			gateway := &GatewayContext{Gateway: &gwapiv1.Gateway{}, dedicatedRateLimit: d}
			setDedicatedRateLimitCondition(gateway)
			cond := meta.FindStatusCondition(gateway.Status.Conditions, string(scope.ConditionRateLimitCredentialsValid))
			require.NotNil(t, cond)
			if tc.state == ir.RateLimitCredentialValid {
				require.Equal(t, metav1.ConditionTrue, cond.Status)
				require.Equal(t, string(scope.ReasonValidCredentials), cond.Reason)
			} else {
				require.Equal(t, metav1.ConditionFalse, cond.Status)
				require.Equal(t, string(scope.ReasonInvalidCredentials), cond.Reason)
				require.Contains(t, cond.Message, "ns/redis-endpoint")
				require.NotContains(t, cond.Message, "fake-password")
			}
		})
	}
}

func TestResolveDedicatedRateLimitTLSCredential(t *testing.T) {
	now := time.Now()
	cert, key, err := crypto.GenerateCA("test", 24*time.Hour, now)
	require.NoError(t, err)
	_, otherKey, err := crypto.GenerateCA("other", 24*time.Hour, now)
	require.NoError(t, err)

	for _, tc := range []struct {
		name  string
		key   []byte
		state ir.RateLimitCredentialState
	}{
		{name: "matching pair", key: key, state: ir.RateLimitCredentialValid},
		{name: "malformed PEM", key: []byte("malformed-key"), state: ir.RateLimitCredentialInvalid},
		{name: "mismatched key", key: otherKey, state: ir.RateLimitCredentialInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{TranslatorContext: &TranslatorContext{}}
			tr.SetSecrets([]*corev1.Secret{{
				ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "redis-client"},
				Data:       map[string][]byte{corev1.TLSCertKey: cert, corev1.TLSPrivateKeyKey: tc.key},
			}})
			d := &dedicatedRateLimit{
				namespace: "ns",
				settings: &egv1a1.EnvoyProxyRateLimit{RateLimit: egv1a1.RateLimit{
					Backend: egv1a1.RateLimitDatabaseBackend{Redis: &egv1a1.RateLimitRedisSettings{
						TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-client"}},
					}},
				}},
			}
			tr.resolveDedicatedRateLimitCredentials(d)
			require.Len(t, d.credentials, 1)
			require.Equal(t, tc.state, d.credentials[0].State)
		})
	}
}

func TestSetCredentialVersion(t *testing.T) {
	secret := func(uid, rv string, data map[string][]byte) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "s", UID: types.UID(uid), ResourceVersion: rv},
			Data:       data,
		}
	}
	version := func(purpose ir.RateLimitCredentialPurpose, keys []string, s *corev1.Secret) string {
		cred := &ir.RateLimitCredential{
			Purpose:         purpose,
			SecretNamespace: "ns",
			SecretName:      "s",
			Keys:            keys,
			State:           ir.RateLimitCredentialValid,
		}
		setCredentialVersion(cred, s)
		return cred.Version
	}
	tlsKeys := []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey}
	tlsData := func(cert, key string) map[string][]byte {
		return map[string][]byte{corev1.TLSCertKey: []byte(cert), corev1.TLSPrivateKeyKey: []byte(key)}
	}

	t.Run("redis tls private key repair bumps the resource version", func(t *testing.T) {
		base := version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-1", "1", tlsData("cert-1", "bad-key")))
		require.NotEqual(t, base, version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-1", "2", tlsData("cert-1", "repaired-key"))))
		require.NotEqual(t, base, version(ir.RateLimitCredentialRedisTLS, tlsKeys, secret("uid-2", "1", tlsData("cert-1", "bad-key"))))
		// Only the Secret identity and resource version contribute, so no key material is exposed.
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
