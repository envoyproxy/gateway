// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ratelimit

import (
	"testing"

	"github.com/stretchr/testify/require"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestCheckTraceEndpointScheme(t *testing.T) {
	cases := []struct {
		caseName    string
		actualURL   string
		expectedURL string
	}{
		{
			caseName:    "normal url with http prefix",
			actualURL:   "http://collector.observability.svc.cluster.local:4318",
			expectedURL: "http://collector.observability.svc.cluster.local:4318",
		},
		{
			caseName:    "abnormal url without http prefix",
			actualURL:   "collector.observability.svc.cluster.local:4318",
			expectedURL: "http://collector.observability.svc.cluster.local:4318",
		},
	}

	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			actual := checkTraceEndpointScheme(tc.actualURL)
			require.Equal(t, tc.expectedURL, actual)
		})
	}
}

func TestSharedRedisCertsVolume(t *testing.T) {
	rateLimit := func(tls *egv1a1.RedisTLSSettings) *egv1a1.RateLimit {
		return &egv1a1.RateLimit{Backend: egv1a1.RateLimitDatabaseBackend{
			Type:  egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{URL: new("redis.redis.svc:6379"), TLS: tls},
		}}
	}
	has := func(rl *egv1a1.RateLimit) (mounted, volume bool) {
		p := sharedVolumeParams(rl)
		for _, m := range rateLimitVolumeMounts(p, &egv1a1.KubernetesContainerSpec{}) {
			mounted = mounted || m.Name == "redis-certs"
		}
		for _, v := range rateLimitVolumes(p, &egv1a1.KubernetesPodSpec{}) {
			volume = volume || v.Name == "redis-certs"
		}
		return mounted, volume
	}

	// TLS without a client certificate mounts nothing: a mount without its volume would make the
	// Deployment invalid.
	mounted, volume := has(rateLimit(&egv1a1.RedisTLSSettings{}))
	require.False(t, mounted)
	require.False(t, volume)

	mounted, volume = has(rateLimit(&egv1a1.RedisTLSSettings{
		CertificateRef: &gwapiv1.SecretObjectReference{Name: "ratelimit-cert"},
	}))
	require.True(t, mounted)
	require.True(t, volume)

	mounted, volume = has(rateLimit(nil))
	require.False(t, mounted)
	require.False(t, volume)
}
