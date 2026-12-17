// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestPathMatchCount(t *testing.T) {
	cases := []struct {
		name     string
		match    *ir.StringMatch
		expected int
	}{
		{
			name:     "nil match returns 0",
			match:    nil,
			expected: 0,
		},
		{
			name:     "exact match returns length",
			match:    &ir.StringMatch{Exact: new("/foo/bar")},
			expected: 8,
		},
		{
			name:     "regex match returns length",
			match:    &ir.StringMatch{SafeRegex: new("/foo/.+")},
			expected: 7,
		},
		{
			name:     "prefix match returns length",
			match:    &ir.StringMatch{Prefix: new("/api")},
			expected: 4,
		},
		{
			name:     "root prefix returns 0",
			match:    &ir.StringMatch{Prefix: new("/")},
			expected: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, pathMatchCount(tc.match))
		})
	}
}

func TestNumberOfExactMatches(t *testing.T) {
	cases := []struct {
		name     string
		matches  []*ir.StringMatch
		expected int
	}{
		{
			name:     "nil slice returns 0",
			matches:  nil,
			expected: 0,
		},
		{
			name: "counts only exact matches",
			matches: []*ir.StringMatch{
				{Exact: new("val1")},
				{Prefix: new("val2")},
				{Exact: new("val3")},
			},
			expected: 2,
		},
		{
			name: "nil element skipped",
			matches: []*ir.StringMatch{
				nil,
				{Exact: new("val1")},
			},
			expected: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, numberOfExactMatches(tc.matches))
		})
	}
}

func TestXdsIRRoutesSort(t *testing.T) {
	cases := []struct {
		name           string
		routes         []*ir.HTTPRoute
		routeHostnames map[string]string // route name -> originating route hostname
		expectedOrder  []string          // route names in expected order after descending sort
	}{
		{
			name: "exact before regex before prefix",
			routes: []*ir.HTTPRoute{
				{Name: "prefix", PathMatch: &ir.StringMatch{Prefix: new("/foo")}},
				{Name: "exact", PathMatch: &ir.StringMatch{Exact: new("/foo")}},
				{Name: "regex", PathMatch: &ir.StringMatch{SafeRegex: new("/foo")}},
			},
			expectedOrder: []string{"exact", "regex", "prefix"},
		},
		{
			name: "longer path wins within same type",
			routes: []*ir.HTTPRoute{
				{Name: "short", PathMatch: &ir.StringMatch{Prefix: new("/a")}},
				{Name: "long", PathMatch: &ir.StringMatch{Prefix: new("/api/v1")}},
			},
			expectedOrder: []string{"long", "short"},
		},
		{
			name: "root prefix treated as zero length",
			routes: []*ir.HTTPRoute{
				{Name: "root", PathMatch: &ir.StringMatch{Prefix: new("/")}},
				{Name: "api", PathMatch: &ir.StringMatch{Prefix: new("/api")}},
			},
			expectedOrder: []string{"api", "root"},
		},
		{
			name: "more headers wins when path equal",
			routes: []*ir.HTTPRoute{
				{
					Name:      "one-header",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
					HeaderMatches: []*ir.StringMatch{
						{Name: "h1", Exact: new("v1")},
					},
				},
				{
					Name:      "two-headers",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
					HeaderMatches: []*ir.StringMatch{
						{Name: "h1", Exact: new("v1")},
						{Name: "h2", Exact: new("v2")},
					},
				},
			},
			expectedOrder: []string{"two-headers", "one-header"},
		},
		{
			name: "more exact header matches wins when header count equal",
			routes: []*ir.HTTPRoute{
				{
					Name:      "prefix-headers",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
					HeaderMatches: []*ir.StringMatch{
						{Name: "h1", Prefix: new("v1")},
						{Name: "h2", Prefix: new("v2")},
					},
				},
				{
					Name:      "exact-headers",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
					HeaderMatches: []*ir.StringMatch{
						{Name: "h1", Exact: new("v1")},
						{Name: "h2", Exact: new("v2")},
					},
				},
			},
			expectedOrder: []string{"exact-headers", "prefix-headers"},
		},
		{
			name: "more cookie matches wins when headers equal",
			routes: []*ir.HTTPRoute{
				{
					Name:      "no-cookies",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
				},
				{
					Name:      "with-cookies",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
					CookieMatches: []*ir.StringMatch{
						{Name: "c1", Exact: new("v1")},
					},
				},
			},
			expectedOrder: []string{"with-cookies", "no-cookies"},
		},
		{
			name: "more query param matches wins when cookies equal",
			routes: []*ir.HTTPRoute{
				{
					Name:      "no-query",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
				},
				{
					Name:      "with-query",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
					QueryParamMatches: []*ir.StringMatch{
						{Name: "q1", Exact: new("v1")},
					},
				},
			},
			expectedOrder: []string{"with-query", "no-query"},
		},
		{
			name: "exact hostname wins over wildcard despite older path precedence",
			routes: []*ir.HTTPRoute{
				{
					Name:      "wildcard",
					Hostname:  "a.example.com",
					PathMatch: &ir.StringMatch{Prefix: new("/api/v1")},
				},
				{
					Name:      "exact",
					Hostname:  "a.example.com",
					PathMatch: &ir.StringMatch{Prefix: new("/api")},
				},
			},
			routeHostnames: map[string]string{
				"wildcard": "*.example.com",
				"exact":    "a.example.com",
			},
			expectedOrder: []string{"exact", "wildcard"},
		},
		{
			name: "more specific wildcard wins over less specific wildcard",
			routes: []*ir.HTTPRoute{
				{Name: "less-specific", Hostname: "a.example.com"},
				{Name: "more-specific", Hostname: "a.example.com"},
			},
			routeHostnames: map[string]string{
				"less-specific": "*.com",
				"more-specific": "*.example.com",
			},
			expectedOrder: []string{"more-specific", "less-specific"},
		},
		{
			name: "routes with hostnames win over routes without hostnames",
			routes: []*ir.HTTPRoute{
				{Name: "no-hostname", Hostname: "a.example.com"},
				{Name: "wildcard", Hostname: "a.example.com"},
			},
			routeHostnames: map[string]string{
				"no-hostname": "", // hostless route: least specific
				"wildcard":    "*.example.com",
			},
			expectedOrder: []string{"wildcard", "no-hostname"},
		},
		{
			name: "exact hostname wins over wildcard across distinct resolved hostnames",
			// Ordering between routes resolving to distinct hostnames has no
			// functional effect (Envoy matches them against distinct virtual
			// hosts), but the comparator stays total by comparing hostname
			// specificity first.
			routes: []*ir.HTTPRoute{
				{
					Name:      "wildcard",
					Hostname:  "*.example.com",
					PathMatch: &ir.StringMatch{Exact: new("/foo")},
				},
				{
					Name:      "exact",
					Hostname:  "b.example.com",
					PathMatch: &ir.StringMatch{Prefix: new("/foo")},
				},
			},
			routeHostnames: map[string]string{
				"wildcard": "*.example.com",
				"exact":    "b.example.com",
			},
			expectedOrder: []string{"exact", "wildcard"},
		},
		{
			name: "same hostname specificity falls back to path precedence",
			routes: []*ir.HTTPRoute{
				{Name: "wildcard", Hostname: "a.example.com"},
				{
					Name:      "wildcard-with-path",
					Hostname:  "a.example.com",
					PathMatch: &ir.StringMatch{Exact: new("/foo")},
				},
			},
			routeHostnames: map[string]string{
				"wildcard":           "*.example.com",
				"wildcard-with-path": "*.example.com",
			},
			expectedOrder: []string{"wildcard-with-path", "wildcard"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			routeHostnameByRoute := make(map[*ir.HTTPRoute]string, len(tc.routes))
			for _, r := range tc.routes {
				if origin, ok := tc.routeHostnames[r.Name]; ok {
					routeHostnameByRoute[r] = origin
				}
			}
			sorter := XdsIRRoutes{
				Routes: tc.routes,
				RouteHostname: func(r *ir.HTTPRoute) string {
					return routeHostnameByRoute[r]
				},
			}
			sort.Stable(sort.Reverse(sorter))

			gotOrder := make([]string, len(sorter.Routes))
			for i, r := range sorter.Routes {
				gotOrder[i] = r.Name
			}
			require.Equal(t, tc.expectedOrder, gotOrder)
		})
	}
}

func TestResolveTCPRouteSNIConflicts(t *testing.T) {
	// sniRoute builds a TCP route whose SNIs were produced by the given
	// originating route hostnames (aligned by index) and registers them in the
	// translator. An origin equal to the SNI itself means the route hostname
	// was not narrowed.
	sniRoute := func(tr *Translator, name string, snis, origins []string) *ir.TCPRoute {
		route := &ir.TCPRoute{
			Name: name,
			TLS: &ir.TLS{
				TLSInspectorConfig: &ir.TLSInspectorConfig{SNIs: snis},
			},
		}
		originBySNI := make(map[string]string, len(snis))
		for i, sni := range snis {
			if i < len(origins) && origins[i] != "" {
				originBySNI[sni] = origins[i]
			} else {
				originBySNI[sni] = sni
			}
		}
		tr.sniRouteHostnameByTCPRoute[route] = originBySNI
		return route
	}

	cases := []struct {
		name           string
		routes         func(tr *Translator) []*ir.TCPRoute
		expectedRoutes []string
		expectedSNIs   map[string][]string
	}{
		{
			name: "exact route takes over the SNI resolved from an older wildcard route",
			routes: func(tr *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					sniRoute(tr, "exact", []string{"abc.example.com"}, []string{"abc.example.com"}),
					sniRoute(tr, "wildcard", []string{"abc.example.com"}, []string{"*.example.com"}),
				}
			},
			expectedRoutes: []string{"exact"},
		},
		{
			name: "more specific wildcard route takes over the SNI resolved from a less specific one",
			routes: func(tr *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					sniRoute(tr, "more-specific", []string{"*.example.com"}, []string{"*.example.com"}),
					sniRoute(tr, "less-specific", []string{"*.example.com"}, []string{"*.com"}),
				}
			},
			expectedRoutes: []string{"more-specific"},
		},
		{
			name: "routes with distinct SNIs are kept",
			routes: func(tr *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					sniRoute(tr, "exact", []string{"abc.example.com"}, []string{"abc.example.com"}),
					sniRoute(tr, "wildcard", []string{"*.example.com"}, []string{"*.example.com"}),
				}
			},
			expectedRoutes: []string{"exact", "wildcard"},
		},
		{
			name: "route with a less specific original hostname loses only the conflicting SNI",
			// An older route for *.example.com and a newer route for
			// [foo.example.com, *.com]: for the intersected *.example.com SNI
			// the older route is more specific (*.example.com outranks *.com),
			// so it keeps it; the newer route only keeps its exact hostname.
			routes: func(tr *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					sniRoute(tr, "newer-mixed", []string{"foo.example.com", "*.example.com"},
						[]string{"foo.example.com", "*.com"}),
					sniRoute(tr, "older", []string{"*.example.com"}, []string{"*.example.com"}),
				}
			},
			expectedRoutes: []string{"newer-mixed", "older"},
			expectedSNIs: map[string][]string{
				"newer-mixed": {"foo.example.com"},
				"older":       {"*.example.com"},
			},
		},
		{
			name: "only the covered SNIs are removed from a route with several SNIs",
			routes: func(tr *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					sniRoute(tr, "exact", []string{"abc.example.com"}, []string{"abc.example.com"}),
					sniRoute(tr, "wildcard", []string{"abc.example.com", "*.example.com"},
						[]string{"*.example.com", "*.example.com"}),
				}
			},
			expectedRoutes: []string{"exact", "wildcard"},
			expectedSNIs: map[string][]string{
				"wildcard": {"*.example.com"},
			},
		},
		{
			name: "routes without SNIs are kept",
			routes: func(tr *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					{Name: "no-tls"},
					sniRoute(tr, "exact", []string{"abc.example.com"}, []string{"abc.example.com"}),
				}
			},
			expectedRoutes: []string{"no-tls", "exact"},
		},
		{
			name: "equal specificity claims keep the oldest route",
			routes: func(tr *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					sniRoute(tr, "older", []string{"*.example.com"}, []string{"*.example.com"}),
					sniRoute(tr, "newer", []string{"*.example.com"}, []string{"*.example.com"}),
				}
			},
			expectedRoutes: []string{"older"},
		},
		{
			name: "routes without recorded origins fall back to the SNI specificity",
			// Two hostname-less routes resolve to the same match-all SNI; the
			// first one (oldest) keeps it.
			routes: func(_ *Translator) []*ir.TCPRoute {
				return []*ir.TCPRoute{
					{Name: "first", TLS: &ir.TLS{TLSInspectorConfig: &ir.TLSInspectorConfig{SNIs: []string{"*"}}}},
					{Name: "second", TLS: &ir.TLS{
						TLSInspectorConfig: &ir.TLSInspectorConfig{SNIs: []string{"*"}},
					}},
				}
			},
			expectedRoutes: []string{"first"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{sniRouteHostnameByTCPRoute: make(map[*ir.TCPRoute]map[string]string)}
			routes := tc.routes(tr)
			listener := &ir.TCPListener{Routes: routes}
			tr.resolveTCPRouteSNIConflicts(resource.XdsIRMap{"test": {TCP: []*ir.TCPListener{listener}}})

			gotRoutes := make([]string, 0, len(listener.Routes))
			for _, r := range listener.Routes {
				gotRoutes = append(gotRoutes, r.Name)
			}
			require.Equal(t, tc.expectedRoutes, gotRoutes)

			for name, snis := range tc.expectedSNIs {
				var got []string
				for _, r := range listener.Routes {
					if r.Name == name && r.TLS != nil && r.TLS.TLSInspectorConfig != nil {
						got = r.TLS.TLSInspectorConfig.SNIs
					}
				}
				require.Equal(t, snis, got)
			}
		})
	}
}
