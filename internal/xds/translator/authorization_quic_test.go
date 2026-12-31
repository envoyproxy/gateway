// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestBuildQUICSourcePrefixRanges(t *testing.T) {
	rule := func(action egv1a1.AuthorizationAction, cidrs ...string) *ir.AuthorizationRule {
		r := &ir.AuthorizationRule{Action: action}
		for _, c := range cidrs {
			r.Principal.ClientCIDRs = append(r.Principal.ClientCIDRs, &ir.CIDRMatch{CIDR: c})
		}
		return r
	}
	allow, deny := egv1a1.AuthorizationActionAllow, egv1a1.AuthorizationActionDeny

	tests := []struct {
		name string
		auth *ir.Authorization
		want []string
	}{
		{
			name: "no authorization",
			auth: nil,
			want: nil,
		},
		{
			name: "allow by default",
			auth: &ir.Authorization{DefaultAction: allow},
			want: nil,
		},
		{
			name: "deny by default with no rules",
			auth: &ir.Authorization{DefaultAction: deny},
			want: []string{"0.0.0.0/32", "::/128"},
		},
		{
			name: "allow list",
			auth: &ir.Authorization{DefaultAction: deny, Rules: []*ir.AuthorizationRule{
				rule(allow, "10.0.0.0/8", "2001:db8::/32"),
				rule(allow, "192.168.1.7/24"),
			}},
			want: []string{"10.0.0.0/8", "192.168.1.0/24", "2001:db8::/32"},
		},
		{
			name: "earlier deny carves a hole in a later allow",
			auth: &ir.Authorization{DefaultAction: deny, Rules: []*ir.AuthorizationRule{
				rule(deny, "10.1.0.0/16"),
				rule(allow, "10.0.0.0/14"),
			}},
			want: []string{"10.0.0.0/16", "10.2.0.0/15"},
		},
		{
			name: "earlier allow wins over a later deny",
			auth: &ir.Authorization{DefaultAction: deny, Rules: []*ir.AuthorizationRule{
				rule(allow, "10.0.0.0/8"),
				rule(deny, "10.1.0.0/16"),
			}},
			want: []string{"10.0.0.0/8"},
		},
		{
			name: "deny list with allow by default",
			auth: &ir.Authorization{DefaultAction: allow, Rules: []*ir.AuthorizationRule{
				rule(deny, "128.0.0.0/1", "::/1"),
			}},
			want: []string{"0.0.0.0/1", "8000::/1"},
		},
		{
			name: "deny covering everything",
			auth: &ir.Authorization{DefaultAction: allow, Rules: []*ir.AuthorizationRule{
				rule(deny, "0.0.0.0/0", "::/0"),
			}},
			want: []string{"0.0.0.0/32", "::/128"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, r := range buildQUICSourcePrefixRanges(tc.auth) {
				got = append(got, fmt.Sprintf("%s/%d", r.AddressPrefix, r.PrefixLen.GetValue()))
			}
			require.Equal(t, tc.want, got)
		})
	}
}
