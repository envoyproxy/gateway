// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"regexp"
	"testing"

	envoymatcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"github.com/stretchr/testify/require"

	"github.com/envoyproxy/gateway/internal/ir"
)

func TestDFPLoopbackRBACHostMatching(t *testing.T) {
	for _, header := range []string{":authority", "x-dynamic-host-header"} {
		t.Run(header, func(t *testing.T) {
			route := &ir.HTTPRoute{}
			if header != ":authority" {
				route.URLRewrite = &ir.URLRewrite{Host: &ir.HTTPHostModifier{Header: new(header)}}
			}
			config, err := buildDFPLoopbackRBACPerRoute(route)
			require.NoError(t, err)
			matcher := config.GetRbac().GetMatcher().GetMatcherList().GetMatchers()[0]
			predicates := matcher.GetPredicate().GetOrMatcher().GetPredicate()
			patterns := make([]*regexp.Regexp, 0, len(predicates))
			for _, predicate := range predicates {
				single := predicate.GetSinglePredicate()
				input := &envoymatcherv3.HttpRequestHeaderMatchInput{}
				require.NoError(t, single.GetInput().GetTypedConfig().UnmarshalTo(input))
				require.Equal(t, header, input.GetHeaderName())
				pattern, err := regexp.Compile(single.GetValueMatch().GetSafeRegex().GetRegex())
				require.NoError(t, err)
				patterns = append(patterns, pattern)
			}
			for _, tc := range []struct {
				host string
				deny bool
			}{
				{host: "localhost", deny: true},
				{host: "LOCALHOST", deny: true},
				{host: "localhost.", deny: true},
				{host: "localhost.:19000", deny: true},
				{host: "LoCaLhOsT.:19000", deny: true},
				{host: "probe.localhost", deny: true},
				{host: "probe.localhost.", deny: true},
				{host: "probe.localhost:19000", deny: true},
				{host: "probe.localhost.:19000", deny: true},
				{host: "nested.probe.LoCaLhOsT.:19000", deny: true},
				{host: "LOCALHOST.LOCALDOMAIN.:19000", deny: true},
				{host: "IP6-LOCALHOST.:19000", deny: true},
				{host: "IP6-LOOPBACK.:19000", deny: true},
				{host: "127.0.0.1:19000", deny: true},
				{host: "[::1]:19000", deny: true},
				{host: "::1", deny: true},
				{host: "example.com"},
				{host: "localhost.example.com:19000"},
				{host: "probe.notlocalhost:19000"},
				{host: "notlocalhost.:19000"},
				{host: "probe.localhost:invalid"},
				{host: "localhost:19000."},
			} {
				t.Run(tc.host, func(t *testing.T) {
					matched := false
					for _, pattern := range patterns {
						matched = matched || pattern.MatchString(tc.host)
					}
					require.Equal(t, tc.deny, matched)
				})
			}
		})
	}
}
