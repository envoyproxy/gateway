// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"net/http"
	"regexp"
	"slices"
	"strings"

	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	"google.golang.org/protobuf/proto"

	"github.com/envoyproxy/gateway/internal/ir"
	xdsfilters "github.com/envoyproxy/gateway/internal/xds/filters"
)

const (
	// allHostnames is the listener hostname recorded when the Gateway listener has no hostname.
	// A 421 route for it does not match :authority; the virtual host domains select the request.
	allHostnames = "*"
	// authorityPortPattern matches an optional port suffix on :authority, e.g. ":443".
	authorityPortPattern = `(:\d+)?`
)

// detectMisdirectedRequests reports whether HTTP/2 is kept on a listener with overlapping TLS config
// and misdirected requests are answered with 421.
// A listener overlapping an SDS certificate records no hostnames, so it keeps the ALPN downgrade.
func detectMisdirectedRequests(httpListener *ir.HTTPListener) bool {
	return httpListener != nil && httpListener.TLSOverlaps &&
		len(httpListener.TLSOverlapsHostnames) > 0 &&
		httpListener.OverlappingTLSHandling == ir.OverlappingTLSHandlingMisdirectedRequest
}

// addMisdirectedRequestRoutes returns 421 Misdirected Request for HTTP/2 requests that a new connection would have
// sent to another listener with overlapping TLS config, since such requests were coalesced onto a connection
// established for this listener (see https://gateway-api.sigs.k8s.io/geps/gep-3567/). As in listener selection, the
// most specific hostname owns a request.
//
// A virtual host that receives requests owned by another listener gets 421 routes prepended, so HTTP/1.1 requests
// keep falling through to its routes. A separate virtual host would win the domain match over a wildcard domain and
// turn those HTTP/1.1 requests into 404 Not Found. The overlapping hostnames that no virtual host matches are handled
// by a catch-all virtual host.
func (t *Translator) addMisdirectedRequestRoutes(vHosts []*routev3.VirtualHost, httpListener *ir.HTTPListener) []*routev3.VirtualHost {
	var unmatched []string
	for _, hostname := range httpListener.TLSOverlapsHostnames {
		var matched bool
		for _, vHost := range vHosts {
			// The virtual host receives requests for the other listener's hostname, e.g. "*.example.com" receives
			// "foo.example.com".
			receives := domainsMatchHostname(vHost.Domains, hostname)
			// The other listener's hostname covers the virtual host and is more specific than this listener's,
			// e.g. "*.example.com" covers "foo.example.com" on a listener without hostname.
			owns := !receives && hostnameMatchesAny(hostname, vHost.Domains) &&
				!hostnameMatchesAny(hostname, httpListener.Hostnames)
			if receives || owns {
				vHost.Routes = append(buildMisdirectedRequestRoutes(hostname), vHost.Routes...)
			}
			matched = matched || receives
		}
		if !matched {
			unmatched = append(unmatched, hostname)
		}
	}

	if len(unmatched) == 0 {
		return vHosts
	}
	vHosts = append(vHosts, &routev3.VirtualHost{
		Name:    virtualHostName(httpListener, "catch_all_tls_overlapping", t.xdsNameSchemeV2()),
		Domains: unmatched,
		// The domains of this virtual host already select the misdirected requests.
		Routes: buildMisdirectedRequestRoutes(allHostnames),
	})

	// The catch-all virtual host also receives this listener's own hostname when another listener's hostname is
	// broader, e.g. "*". A virtual host without routes keeps those requests 404 Not Found instead of 421.
	for _, hostname := range httpListener.Hostnames {
		if domainsMatchHostname(unmatched, hostname) && !hasDomain(vHosts, hostname) {
			vHosts = append(vHosts, &routev3.VirtualHost{
				Name:    virtualHostName(httpListener, strings.ReplaceAll(hostname, ".", "_"), t.xdsNameSchemeV2()),
				Domains: []string{hostname},
			})
		}
	}
	return vHosts
}

// buildMisdirectedRequestRoutes builds the 421 routes for the hostname: one for requests with a path, including the
// asterisk form of OPTIONS, and one for CONNECT requests, which have no path.
func buildMisdirectedRequestRoutes(hostname string) []*routev3.Route {
	route := buildMisdirectedRequestRoute(hostname)
	connect := proto.Clone(route).(*routev3.Route)
	connect.Match.PathSpecifier = &routev3.RouteMatch_ConnectMatcher_{ConnectMatcher: &routev3.RouteMatch_ConnectMatcher{}}
	return []*routev3.Route{route, connect}
}

// buildMisdirectedRequestRoute builds a route returning 421 for HTTP/2 requests whose authority matches the hostname.
func buildMisdirectedRequestRoute(hostname string) *routev3.Route {
	route := &routev3.Route{
		Match: &routev3.RouteMatch{
			// ".*" rather than prefix "/" so the asterisk form ("OPTIONS *") also matches.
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
	}
	if hostname == allHostnames {
		return route
	}

	// :authority is "foo.example.com" or "foo.example.com:443". QuoteMeta keeps "." literal.
	//   foo.example.com -> ^foo\.example\.com(:\d+)?$
	//   *.example.com   -> ^.+\.example\.com(:\d+)?$
	// The wildcard form requires at least one label before the suffix, so "example.com" does not match.
	pattern := "^" + regexp.QuoteMeta(hostname) + authorityPortPattern + "$"
	if suffix, ok := strings.CutPrefix(hostname, "*."); ok {
		pattern = `^.+\.` + regexp.QuoteMeta(suffix) + authorityPortPattern + "$"
	}
	route.Match.Headers = []*routev3.HeaderMatcher{{
		Name: AuthorityHeaderKey,
		HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
			StringMatch: &matcherv3.StringMatcher{
				MatchPattern: &matcherv3.StringMatcher_SafeRegex{
					SafeRegex: &matcherv3.RegexMatcher{Regex: pattern},
				},
			},
		},
	}}
	return route
}

// domainsMatchHostname reports whether any of the virtual host domains matches the hostname, following the Envoy
// virtual host domain matching: "*" matches any hostname, and "*.example.com" matches any hostname ending with
// ".example.com", including a wildcard hostname such as "*.foo.example.com".
func domainsMatchHostname(domains []string, hostname string) bool {
	for _, domain := range domains {
		if domain == hostname {
			return true
		}
		if suffix, ok := strings.CutPrefix(domain, "*"); ok && len(hostname) > len(suffix) && strings.HasSuffix(hostname, suffix) {
			return true
		}
	}
	return false
}

// hostnameMatchesAny reports whether the hostname, used as a virtual host domain, matches any of the hostnames.
func hostnameMatchesAny(hostname string, hostnames []string) bool {
	for _, h := range hostnames {
		if domainsMatchHostname([]string{hostname}, h) {
			return true
		}
	}
	return false
}

// hasDomain reports whether any of the virtual hosts has the domain.
func hasDomain(vHosts []*routev3.VirtualHost, domain string) bool {
	for _, vHost := range vHosts {
		if slices.Contains(vHost.Domains, domain) {
			return true
		}
	}
	return false
}
