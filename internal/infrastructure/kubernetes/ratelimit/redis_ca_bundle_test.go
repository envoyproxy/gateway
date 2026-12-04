// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ratelimit

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestBuildRedisCABundle(t *testing.T) {
	const ns = "envoy-gateway-system"
	rl := func(refs ...gwapiv1.LocalObjectReference) *egv1a1.RateLimit {
		return &egv1a1.RateLimit{
			Backend: egv1a1.RateLimitDatabaseBackend{
				Type: egv1a1.RedisBackendType,
				Redis: &egv1a1.RateLimitRedisSettings{
					URL: new("redis.redis.svc:6379"),
					TLS: &egv1a1.RedisTLSSettings{CACertificateRefs: refs},
				},
			},
		}
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "old-ca", Namespace: ns},
		Data:       map[string]string{"ca.crt": "OLD\n"},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "new-ca", Namespace: ns},
		Data:       map[string][]byte{"ca.crt": []byte("NEW")},
	}
	noKey := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "no-key", Namespace: ns},
		Data:       map[string]string{"other": "x"},
	}
	c := fakeclient.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(cm, secret, noKey).Build()

	cases := []struct {
		name      string
		rateLimit *egv1a1.RateLimit
		want      string
		expectErr bool
	}{
		{name: "nil ratelimit", rateLimit: nil, want: ""},
		{name: "no tls", rateLimit: &egv1a1.RateLimit{Backend: egv1a1.RateLimitDatabaseBackend{Type: egv1a1.RedisBackendType, Redis: &egv1a1.RateLimitRedisSettings{URL: new("r:6379")}}}, want: ""},
		{name: "no refs", rateLimit: rl(), want: ""},
		{name: "configmap", rateLimit: rl(gwapiv1.LocalObjectReference{Kind: "ConfigMap", Name: "old-ca"}), want: "OLD\n"},
		{name: "secret", rateLimit: rl(gwapiv1.LocalObjectReference{Kind: "Secret", Name: "new-ca"}), want: "NEW\n"},
		{
			name: "merged in order",
			rateLimit: rl(
				gwapiv1.LocalObjectReference{Kind: "ConfigMap", Name: "old-ca"},
				gwapiv1.LocalObjectReference{Kind: "Secret", Name: "new-ca"},
			),
			want: "OLD\nNEW\n",
		},
		{name: "missing object", rateLimit: rl(gwapiv1.LocalObjectReference{Kind: "ConfigMap", Name: "absent"}), expectErr: true},
		{name: "missing key", rateLimit: rl(gwapiv1.LocalObjectReference{Kind: "ConfigMap", Name: "no-key"}), expectErr: true},
		{name: "unsupported kind", rateLimit: rl(gwapiv1.LocalObjectReference{Kind: "Pod", Name: "old-ca"}), expectErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildRedisCABundle(context.Background(), c, tc.rateLimit, ns)
			if tc.expectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestRedisCABundleConfigMap(t *testing.T) {
	r := NewResourceRender("envoy-gateway-system", &egv1a1.EnvoyGateway{}, nil)

	require.Nil(t, r.RedisCABundleConfigMap(""))

	cm := r.RedisCABundleConfigMap("PEM\n")
	require.NotNil(t, cm)
	require.Equal(t, RedisTLSCABundleConfigMapName, cm.Name)
	require.Equal(t, "envoy-gateway-system", cm.Namespace)
	require.Equal(t, map[string]string{"ca.crt": "PEM\n"}, cm.Data)
}
