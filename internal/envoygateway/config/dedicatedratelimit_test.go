// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package config

import (
	"testing"

	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestValidateDefaultEnvoyProxyRateLimit(t *testing.T) {
	require.NoError(t, validateDefaultEnvoyProxyRateLimit(nil))
	require.NoError(t, validateDefaultEnvoyProxyRateLimit(&egv1a1.EnvoyProxySpec{}))

	err := validateDefaultEnvoyProxyRateLimit(&egv1a1.EnvoyProxySpec{
		RateLimit: &egv1a1.EnvoyProxyRateLimit{
			Deployment: &egv1a1.KubernetesDeploymentSpec{},
		},
	})
	require.ErrorContains(t, err, "envoyProxy.rateLimit")
}

func TestDedicatedRateLimitSettings(t *testing.T) {
	s := &Server{EnvoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
		Provider: &egv1a1.EnvoyGatewayProvider{Type: egv1a1.ProviderTypeKubernetes},
	}}}
	require.False(t, s.DedicatedRateLimitEnabled())
	require.True(t, s.DedicatedRateLimitSupported())
	require.False(t, s.RateLimitConfigServerNeeded())

	s.EnvoyGateway.ExtensionAPIs = &egv1a1.ExtensionAPISettings{EnableDedicatedRateLimit: true}
	require.True(t, s.DedicatedRateLimitEnabled())
	require.True(t, s.RateLimitConfigServerNeeded())

	// Dedicated rate limit services aren't supported by a custom provider, so they alone don't
	// need the configuration server.
	s.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{Type: egv1a1.ProviderTypeCustom}
	require.False(t, s.DedicatedRateLimitSupported())
	require.False(t, s.RateLimitConfigServerNeeded())

	s.EnvoyGateway.RateLimit = &egv1a1.RateLimit{}
	require.True(t, s.RateLimitConfigServerNeeded())
}
