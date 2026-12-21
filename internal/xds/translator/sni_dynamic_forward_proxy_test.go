// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"regexp"
	"testing"

	networkrbacv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/rbac/v3"
	"github.com/stretchr/testify/require"
)

// TestDFPLoopbackSNIMatching checks the loopback SNIs the network RBAC filter denies in front
// of the SNI dynamic forward proxy. The host set mirrors TestDFPLoopbackRBACHostMatching, less
// the port suffixes: an SNI carries a hostname only, so there is nothing for the HTTP path's
// optional ":port" group to match.
func TestDFPLoopbackSNIMatching(t *testing.T) {
	filter, err := buildDFPLoopbackNetworkRBAC("tls-passthrough-10443")
	require.NoError(t, err)
	rbac := &networkrbacv3.RBAC{}
	require.NoError(t, filter.GetTypedConfig().UnmarshalTo(rbac))
	policy := rbac.GetRules().GetPolicies()["deny-loopback-sni"]
	require.NotNil(t, policy)
	pattern, err := regexp.Compile(policy.GetPermissions()[0].GetRequestedServerName().GetSafeRegex().GetRegex())
	require.NoError(t, err)

	for _, tc := range []struct {
		sni  string
		deny bool
	}{
		{sni: "localhost", deny: true},
		{sni: "LOCALHOST", deny: true},
		{sni: "localhost.", deny: true},
		{sni: "probe.localhost", deny: true},
		{sni: "probe.localhost.", deny: true},
		{sni: "nested.probe.LoCaLhOsT.", deny: true},
		{sni: "LOCALHOST.LOCALDOMAIN.", deny: true},
		{sni: "IP6-LOCALHOST.", deny: true},
		{sni: "IP6-LOOPBACK.", deny: true},
		{sni: "127.0.0.1", deny: true},
		{sni: "[::1]", deny: true},
		{sni: "::1", deny: true},
		{sni: "example.com"},
		{sni: "localhost.example.com"},
		{sni: "probe.notlocalhost"},
		{sni: "notlocalhost."},
	} {
		t.Run(tc.sni, func(t *testing.T) {
			require.Equal(t, tc.deny, pattern.MatchString(tc.sni))
		})
	}
}
