// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cert

import (
	"testing"

	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestSystemCertPathFor(t *testing.T) {
	withInfrastructure := func(infra *egv1a1.EnvoyGatewayInfrastructureProvider) *egv1a1.EnvoyGateway {
		return &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
			Provider: &egv1a1.EnvoyGatewayProvider{
				Type:   egv1a1.ProviderTypeCustom,
				Custom: &egv1a1.EnvoyGatewayCustomProvider{Infrastructure: infra},
			},
		}}
	}
	for _, tc := range []struct {
		name string
		eg   *egv1a1.EnvoyGateway
		want string
	}{
		{name: "nil config", want: DefaultSystemCertPath()},
		{name: "no provider", eg: &egv1a1.EnvoyGateway{}, want: DefaultSystemCertPath()},
		{
			name: "kubernetes provider",
			eg: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				Provider: &egv1a1.EnvoyGatewayProvider{Type: egv1a1.ProviderTypeKubernetes},
			}},
			want: DefaultSystemCertPath(),
		},
		{name: "custom provider without infrastructure", eg: withInfrastructure(nil), want: DefaultSystemCertPath()},
		{
			name: "host infrastructure without the field",
			eg: withInfrastructure(&egv1a1.EnvoyGatewayInfrastructureProvider{
				Type: egv1a1.InfrastructureProviderTypeHost,
				Host: &egv1a1.EnvoyGatewayHostInfrastructureProvider{},
			}),
			want: DefaultSystemCertPath(),
		},
		{
			name: "host infrastructure with the field",
			eg: withInfrastructure(&egv1a1.EnvoyGatewayInfrastructureProvider{
				Type: egv1a1.InfrastructureProviderTypeHost,
				Host: &egv1a1.EnvoyGatewayHostInfrastructureProvider{
					SystemCACertificatesPath: new("/etc/ssl/certs/ca-bundle.crt"),
				},
			}),
			want: "/etc/ssl/certs/ca-bundle.crt",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, SystemCertPathFor(tc.eg))
		})
	}
}
