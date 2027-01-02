// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/stretchr/testify/require"
)

func TestSkippedExtAuthGRPCHeaders(t *testing.T) {
	settings := func(names ...string) *egv1a1.BackendSettings {
		headers := make([]*egv1a1.Header, 0, len(names))
		for _, name := range names {
			headers = append(headers, &egv1a1.Header{Name: name})
		}
		return &egv1a1.BackendSettings{ClusterSettings: egv1a1.ClusterSettings{
			LoadBalancer: &egv1a1.LoadBalancer{Type: egv1a1.ConsistentHashLoadBalancerType, ConsistentHash: &egv1a1.ConsistentHash{Type: egv1a1.HeadersConsistentHashType, Headers: headers}},
		}}
	}
	grpcPolicy := func(s *egv1a1.BackendSettings) *egv1a1.SecurityPolicy {
		return &egv1a1.SecurityPolicy{Spec: egv1a1.SecurityPolicySpec{ExtAuth: &egv1a1.ExtAuth{
			GRPC: &egv1a1.GRPCExtAuthService{BackendCluster: egv1a1.BackendCluster{BackendSettings: s}},
		}}}
	}
	legacy := settings()
	legacy.LoadBalancer.ConsistentHash.Type = egv1a1.HeaderConsistentHashType
	legacy.LoadBalancer.ConsistentHash.Header = &egv1a1.Header{Name: "Host"}
	cookie := settings("Host")
	cookie.LoadBalancer.ConsistentHash.Type = egv1a1.CookieConsistentHashType
	tests := []struct {
		name   string
		policy *egv1a1.SecurityPolicy
		want   []string
	}{
		{name: "nil policy"},
		{name: "no ext auth", policy: &egv1a1.SecurityPolicy{}},
		{name: "http auth", policy: &egv1a1.SecurityPolicy{Spec: egv1a1.SecurityPolicySpec{ExtAuth: &egv1a1.ExtAuth{
			HTTP: &egv1a1.HTTPExtAuthService{BackendCluster: egv1a1.BackendCluster{BackendSettings: settings("Host")}},
		}}}},
		{name: "legacy header", policy: grpcPolicy(legacy), want: []string{"Host"}},
		{name: "non-header hash type", policy: grpcPolicy(cookie)},
		{name: "no settings", policy: grpcPolicy(nil)},
		{name: "ordinary headers", policy: grpcPolicy(settings("X-User", "authorization"))},
		{name: "mixed headers preserve original names", policy: grpcPolicy(settings("Host", "X-User", ":authority", ":path", "HOST")), want: []string{"Host", ":authority", ":path", "HOST"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, skippedExtAuthGRPCHeaders(tc.policy))
		})
	}
}
