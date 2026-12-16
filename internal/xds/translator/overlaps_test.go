// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"net/http"
	"testing"

	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/testing/protocmp"

	"github.com/envoyproxy/gateway/internal/ir"
	xdsfilters "github.com/envoyproxy/gateway/internal/xds/filters"
)

func TestDetectMisdirectedRequests(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		listener *ir.HTTPListener
		want     bool
	}{
		"nil listener": {},
		"no overlapping TLS": {
			listener: &ir.HTTPListener{
				OverlappingTLSHandling: ir.OverlappingTLSHandlingMisdirectedRequest,
			},
		},
		"unset handling": {
			listener: &ir.HTTPListener{
				TLSOverlaps: true,
			},
		},
		"downgrade handling": {
			listener: &ir.HTTPListener{
				TLSOverlaps:            true,
				OverlappingTLSHandling: ir.OverlappingTLSHandlingDowngradeToHTTP1,
			},
		},
		"misdirected request handling": {
			listener: &ir.HTTPListener{
				TLSOverlaps:            true,
				OverlappingTLSHandling: ir.OverlappingTLSHandlingMisdirectedRequest,
				TLSOverlapsHostnames:   []string{"bar.example.com"},
			},
			want: true,
		},
		"misdirected request handling without recorded hostnames (e.g. SDS)": {
			listener: &ir.HTTPListener{
				TLSOverlaps:            true,
				OverlappingTLSHandling: ir.OverlappingTLSHandlingMisdirectedRequest,
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Empty(t, cmp.Diff(tc.want, detectMisdirectedRequests(tc.listener)))
		})
	}
}

func TestDomainsMatchHostname(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		domains  []string
		hostname string
		want     bool
	}{
		"exact":                              {domains: []string{"foo.example.com"}, hostname: "foo.example.com", want: true},
		"exact mismatch":                     {domains: []string{"foo.example.com"}, hostname: "bar.example.com"},
		"any":                                {domains: []string{"*"}, hostname: "foo.example.com", want: true},
		"wildcard single label":              {domains: []string{"*.example.com"}, hostname: "foo.example.com", want: true},
		"wildcard multiple labels":           {domains: []string{"*.example.com"}, hostname: "foo.bar.example.com", want: true},
		"wildcard matches narrower wildcard": {domains: []string{"*.example.com"}, hostname: "*.foo.example.com", want: true},
		"wildcard does not match apex":       {domains: []string{"*.example.com"}, hostname: "example.com"},
		"wildcard does not match broader wildcard": {domains: []string{"*.foo.example.com"}, hostname: "*.example.com"},
		"exact does not match wildcard":            {domains: []string{"foo.example.com"}, hostname: "*.example.com"},
		"any of the domains":                       {domains: []string{"bar.com", "*.example.com"}, hostname: "foo.example.com", want: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Empty(t, cmp.Diff(tc.want, domainsMatchHostname(tc.domains, tc.hostname)))
		})
	}
}

func TestBuildMisdirectedRequestRouteAuthority(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		hostname string
		want     *routev3.Route
	}{
		"exact hostname includes an optional port": {
			hostname: "foo.example.com",
			want: &routev3.Route{
				Match: &routev3.RouteMatch{
					PathSpecifier: &routev3.RouteMatch_SafeRegex{SafeRegex: &matcherv3.RegexMatcher{Regex: ".*"}},
					FilterState: []*matcherv3.FilterStateMatcher{{
						Key: xdsfilters.DownstreamProtocolKey,
						Matcher: &matcherv3.FilterStateMatcher_StringMatch{
							StringMatch: &matcherv3.StringMatcher{
								MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "HTTP/2"},
							},
						},
					}},
					Headers: []*routev3.HeaderMatcher{{
						Name: AuthorityHeaderKey,
						HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
							StringMatch: &matcherv3.StringMatcher{
								MatchPattern: &matcherv3.StringMatcher_SafeRegex{
									SafeRegex: &matcherv3.RegexMatcher{Regex: `^foo\.example\.com(:\d+)?$`},
								},
							},
						},
					}},
				},
				Action: &routev3.Route_DirectResponse{
					DirectResponse: &routev3.DirectResponseAction{Status: http.StatusMisdirectedRequest},
				},
			},
		},
		"wildcard hostname matches one or more labels": {
			hostname: "*.example.com",
			want: &routev3.Route{
				Match: &routev3.RouteMatch{
					PathSpecifier: &routev3.RouteMatch_SafeRegex{SafeRegex: &matcherv3.RegexMatcher{Regex: ".*"}},
					FilterState: []*matcherv3.FilterStateMatcher{{
						Key: xdsfilters.DownstreamProtocolKey,
						Matcher: &matcherv3.FilterStateMatcher_StringMatch{
							StringMatch: &matcherv3.StringMatcher{
								MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "HTTP/2"},
							},
						},
					}},
					Headers: []*routev3.HeaderMatcher{{
						Name: AuthorityHeaderKey,
						HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
							StringMatch: &matcherv3.StringMatcher{
								MatchPattern: &matcherv3.StringMatcher_SafeRegex{
									SafeRegex: &matcherv3.RegexMatcher{Regex: `^.+\.example\.com(:\d+)?$`},
								},
							},
						},
					}},
				},
				Action: &routev3.Route_DirectResponse{
					DirectResponse: &routev3.DirectResponseAction{Status: http.StatusMisdirectedRequest},
				},
			},
		},
		"all hostnames omit the authority match": {
			hostname: "*",
			want: &routev3.Route{
				Match: &routev3.RouteMatch{
					PathSpecifier: &routev3.RouteMatch_SafeRegex{SafeRegex: &matcherv3.RegexMatcher{Regex: ".*"}},
					FilterState: []*matcherv3.FilterStateMatcher{{
						Key: xdsfilters.DownstreamProtocolKey,
						Matcher: &matcherv3.FilterStateMatcher_StringMatch{
							StringMatch: &matcherv3.StringMatcher{
								MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "HTTP/2"},
							},
						},
					}},
				},
				Action: &routev3.Route_DirectResponse{
					DirectResponse: &routev3.DirectResponseAction{Status: http.StatusMisdirectedRequest},
				},
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Empty(t, cmp.Diff(tc.want, buildMisdirectedRequestRoute(tc.hostname), protocmp.Transform()))
		})
	}
}

func TestAddMisdirectedRequestRoutes(t *testing.T) {
	t.Parallel()

	// vHost summarizes a virtual host: a 421 route is shown as "421 <authority regex>" ("421 any" without an
	// authority match), with a " CONNECT" suffix for the CONNECT variant; other routes by name.
	type vHost struct {
		Domains []string
		Routes  []string
	}
	const (
		fooAuthority      = `421 ^foo\.example\.com(:\d+)?$`
		wildcardAuthority = `421 ^.+\.example\.com(:\d+)?$`
	)
	misdirected := func(authority string) []string {
		return []string{authority, authority + " CONNECT"}
	}
	withRoute := func(routes []string, name string) []string {
		return append(routes, name)
	}

	tests := map[string]struct {
		hostnames []string
		peers     []string
		vHosts    []vHost
		want      []vHost
	}{
		"peer exact hostname under a wildcard virtual host": {
			hostnames: []string{"*"},
			peers:     []string{"foo.example.com"},
			vHosts:    []vHost{{Domains: []string{"*.example.com"}, Routes: []string{"route"}}},
			want: []vHost{
				{Domains: []string{"*.example.com"}, Routes: withRoute(misdirected(fooAuthority), "route")},
			},
		},
		"peer wildcard takes a more specific virtual host from a no-hostname listener": {
			hostnames: []string{"*"},
			peers:     []string{"*.example.com"},
			vHosts: []vHost{
				{Domains: []string{"foo.example.com"}, Routes: []string{"route"}},
				{Domains: []string{"*.foo.example.com"}, Routes: []string{"route"}},
			},
			want: []vHost{
				{Domains: []string{"foo.example.com"}, Routes: withRoute(misdirected(wildcardAuthority), "route")},
				{Domains: []string{"*.foo.example.com"}, Routes: withRoute(misdirected(wildcardAuthority), "route")},
				{Domains: []string{"*.example.com"}, Routes: misdirected("421 any")},
			},
		},
		"peer wildcard does not take the listener's own more specific hostname": {
			hostnames: []string{"foo.example.com"},
			peers:     []string{"*.example.com"},
			vHosts:    []vHost{{Domains: []string{"foo.example.com"}, Routes: []string{"route"}}},
			want: []vHost{
				{Domains: []string{"foo.example.com"}, Routes: []string{"route"}},
				{Domains: []string{"*.example.com"}, Routes: misdirected("421 any")},
			},
		},
		"listener hostname without routes answers 404, not 421": {
			hostnames: []string{"foo.example.com"},
			peers:     []string{"*.example.com"},
			want: []vHost{
				{Domains: []string{"*.example.com"}, Routes: misdirected("421 any")},
				{Domains: []string{"foo.example.com"}},
			},
		},
		"wildcard listener keeps unrouted hostnames from a no-hostname peer": {
			hostnames: []string{"*.example.com"},
			peers:     []string{"*", "foo.example.com"},
			vHosts:    []vHost{{Domains: []string{"a.example.com"}, Routes: []string{"route"}}},
			want: []vHost{
				{Domains: []string{"a.example.com"}, Routes: []string{"route"}},
				{Domains: []string{"*", "foo.example.com"}, Routes: misdirected("421 any")},
				{Domains: []string{"*.example.com"}},
			},
		},
		"no-hostname listener leaves unknown hostnames to 404": {
			hostnames: []string{"*"},
			peers:     []string{"*.wildcard.org", "fourth-example.wildcard.org", "second-example.org"},
			vHosts:    []vHost{{Domains: []string{"example.org"}, Routes: []string{"route"}}},
			want: []vHost{
				{Domains: []string{"example.org"}, Routes: []string{"route"}},
				{Domains: []string{"*.wildcard.org", "fourth-example.wildcard.org", "second-example.org"}, Routes: misdirected("421 any")},
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			vHosts := make([]*routev3.VirtualHost, 0, len(tc.vHosts))
			for _, v := range tc.vHosts {
				vh := &routev3.VirtualHost{Domains: v.Domains}
				for _, r := range v.Routes {
					vh.Routes = append(vh.Routes, &routev3.Route{Name: r})
				}
				vHosts = append(vHosts, vh)
			}
			listener := &ir.HTTPListener{
				CoreListenerDetails:  ir.CoreListenerDetails{Name: "listener"},
				Hostnames:            tc.hostnames,
				TLSOverlapsHostnames: tc.peers,
			}

			var got []vHost
			for _, vh := range (&Translator{}).addMisdirectedRequestRoutes(vHosts, listener) {
				v := vHost{Domains: vh.Domains}
				for _, r := range vh.Routes {
					v.Routes = append(v.Routes, summarizeRoute(r))
				}
				got = append(got, v)
			}
			require.Empty(t, cmp.Diff(tc.want, got))
		})
	}
}

func summarizeRoute(r *routev3.Route) string {
	if r.GetDirectResponse().GetStatus() != http.StatusMisdirectedRequest {
		return r.Name
	}
	s := "421 any"
	for _, h := range r.GetMatch().GetHeaders() {
		if h.Name == AuthorityHeaderKey {
			s = "421 " + h.GetStringMatch().GetSafeRegex().GetRegex()
		}
	}
	if r.GetMatch().GetConnectMatcher() != nil {
		s += " CONNECT"
	}
	return s
}
