// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package common

import (
	"testing"

	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/bootstrap"
)

func TestDrainStrategyArg(t *testing.T) {
	cases := []struct {
		name     string
		shutdown *egv1a1.ShutdownConfig
		expected string
	}{
		{
			name:     "nil shutdown config",
			expected: "immediate",
		},
		{
			name:     "drain strategy not set",
			shutdown: &egv1a1.ShutdownConfig{},
			expected: "immediate",
		},
		{
			name:     "gradual",
			shutdown: &egv1a1.ShutdownConfig{DrainStrategy: new(egv1a1.DrainStrategyGradual)},
			expected: "gradual",
		},
		{
			name:     "immediate",
			shutdown: &egv1a1.ShutdownConfig{DrainStrategy: new(egv1a1.DrainStrategyImmediate)},
			expected: "immediate",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, drainStrategyArg(tc.shutdown))
		})
	}
}

func TestBuildProxyArgsNilOptions(t *testing.T) {
	infra := &ir.ProxyInfra{Name: "eg", Namespace: "envoy-gateway-system"}

	// A nil RenderBootstrapConfigOptions means "defaults" for
	// GetRenderedBootstrapConfig, so BuildProxyArgs must normalize it instead of
	// dereferencing it.
	args, err := BuildProxyArgs(infra, nil, nil, "test-node", false)
	require.NoError(t, err)
	require.Contains(t, args, "--log-level")
	require.Contains(t, args, string(egv1a1.LogLevelWarn))
}

func TestBuildProxyArgsNilEnvoyProxy(t *testing.T) {
	infra := &ir.ProxyInfra{Name: "eg", Namespace: "envoy-gateway-system"}
	opts := &bootstrap.RenderBootstrapConfigOptions{}

	args, err := BuildProxyArgs(infra, nil, opts, "test-node", false)
	require.NoError(t, err)
	require.Contains(t, args, "--service-cluster")
}

func TestBuildProxyArgsNilOptionsMatchExplicitDefaults(t *testing.T) {
	nilInfra := &ir.ProxyInfra{Name: "eg", Namespace: "envoy-gateway-system"}
	explicitInfra := &ir.ProxyInfra{Name: "eg", Namespace: "envoy-gateway-system"}

	nilArgs, err := BuildProxyArgs(nilInfra, nil, nil, "test-node", false)
	require.NoError(t, err)

	explicitArgs, err := BuildProxyArgs(explicitInfra, nil, &bootstrap.RenderBootstrapConfigOptions{}, "test-node", false)
	require.NoError(t, err)

	require.Equal(t, explicitArgs, nilArgs)
}
