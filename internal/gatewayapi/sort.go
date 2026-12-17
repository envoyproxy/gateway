// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"sort"

	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/ir"
)

// XdsIRRoutes sorts IR HTTP routes by match precedence.
type XdsIRRoutes struct {
	// Routes are the IR HTTP routes to sort.
	Routes []*ir.HTTPRoute
	// RouteHostname, when set, returns the route hostname, before being
	// intersected with the listener hostname, that produced each route's
	// resolved Hostname. It ranks routes whose hostnames intersect into the
	// same hostname: routes with an exact hostname outrank routes with a
	// wildcard hostname, and routes with a more specific wildcard (longer
	// suffix) outrank routes with a less specific one, regardless of their
	// creation timestamps. When nil, routes are ordered by match precedence
	// only.
	RouteHostname func(r *ir.HTTPRoute) string
}

func (x XdsIRRoutes) Len() int      { return len(x.Routes) }
func (x XdsIRRoutes) Swap(i, j int) { x.Routes[i], x.Routes[j] = x.Routes[j], x.Routes[i] }
func (x XdsIRRoutes) Less(i, j int) bool {
	// 0. Sort based on hostname specificity. This only affects routes that
	// resolve to the same hostname, where Envoy matches routes in order; routes
	// resolving to distinct hostnames are matched against distinct virtual
	// hosts, where Envoy already prefers exact over wildcard domains, so
	// ordering them here has no functional effect. Comparing for every pair
	// (rather than only when both routes share the same resolved hostname)
	// keeps the comparator a valid strict weak ordering.
	if x.RouteHostname != nil {
		sI := hostnameSpecificity(x.RouteHostname(x.Routes[i]))
		sJ := hostnameSpecificity(x.RouteHostname(x.Routes[j]))
		if sI != sJ {
			// Less specific hostnames sort first; the sort is reversed below.
			return sI < sJ
		}
	}

	// 1. Sort based on path match type
	// Exact > RegularExpression > PathPrefix
	if x.Routes[i].PathMatch != nil {
		if x.Routes[i].PathMatch.Exact != nil {
			if x.Routes[j].PathMatch != nil {
				if x.Routes[j].PathMatch.SafeRegex != nil {
					return false
				}
				if x.Routes[j].PathMatch.Prefix != nil {
					return false
				}
			}
		}
		if x.Routes[i].PathMatch.SafeRegex != nil {
			if x.Routes[j].PathMatch != nil {
				if x.Routes[j].PathMatch.Exact != nil {
					return true
				}
				if x.Routes[j].PathMatch.Prefix != nil {
					return false
				}
			}
		}
		if x.Routes[i].PathMatch.Prefix != nil {
			if x.Routes[j].PathMatch != nil {
				if x.Routes[j].PathMatch.Exact != nil {
					return true
				}
				if x.Routes[j].PathMatch.SafeRegex != nil {
					return true
				}
			}
		}
	}

	// Equal case

	// 2. Sort based on characters in a matching path.
	pCountI := pathMatchCount(x.Routes[i].PathMatch)
	pCountJ := pathMatchCount(x.Routes[j].PathMatch)
	if pCountI < pCountJ {
		return true
	}
	if pCountI > pCountJ {
		return false
	}
	// Equal case

	// 3. Sort based on the number of Header matches.
	// When the number is same, sort based on number of Exact Header matches.
	hCountI := len(x.Routes[i].HeaderMatches)
	hCountJ := len(x.Routes[j].HeaderMatches)
	if hCountI < hCountJ {
		return true
	}
	if hCountI > hCountJ {
		return false
	}

	hExtNumberI := numberOfExactMatches(x.Routes[i].HeaderMatches)
	hExtNumberJ := numberOfExactMatches(x.Routes[j].HeaderMatches)
	if hExtNumberI < hExtNumberJ {
		return true
	}
	if hExtNumberI > hExtNumberJ {
		return false
	}
	// Equal case

	// 4. Sort based on the number of Cookie matches.
	// When the number is same, sort based on number of Exact Cookie matches.
	cCountI := len(x.Routes[i].CookieMatches)
	cCountJ := len(x.Routes[j].CookieMatches)
	if cCountI < cCountJ {
		return true
	}
	if cCountI > cCountJ {
		return false
	}

	cExtNumberI := numberOfExactMatches(x.Routes[i].CookieMatches)
	cExtNumberJ := numberOfExactMatches(x.Routes[j].CookieMatches)
	if cExtNumberI < cExtNumberJ {
		return true
	}
	if cExtNumberI > cExtNumberJ {
		return false
	}
	// Equal case

	// 4. Sort based on the number of Query param matches.
	// When the number is same, sort based on number of Exact Query param matches.
	qCountI := len(x.Routes[i].QueryParamMatches)
	qCountJ := len(x.Routes[j].QueryParamMatches)
	if qCountI < qCountJ {
		return true
	}
	if qCountI > qCountJ {
		return false
	}

	qExtNumberI := numberOfExactMatches(x.Routes[i].QueryParamMatches)
	qExtNumberJ := numberOfExactMatches(x.Routes[j].QueryParamMatches)
	return qExtNumberI < qExtNumberJ
}

// sortXdsIR sorts the xdsIR based on the match precedence
// defined in the Gateway API spec.
// https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#gateway.networking.k8s.io/v1.HTTPRouteRule
func sortXdsIRMap(xdsIR resource.XdsIRMap, routeHostnameByRoute map[*ir.HTTPRoute]string) {
	for _, irItem := range xdsIR {
		for _, http := range irItem.HTTP {
			if http.PreserveRouteOrder {
				continue
			}
			// descending order
			sort.Stable(sort.Reverse(XdsIRRoutes{
				Routes: http.Routes,
				RouteHostname: func(r *ir.HTTPRoute) string {
					return routeHostnameByRoute[r]
				},
			}))
		}
	}
}

func pathMatchCount(pathMatch *ir.StringMatch) int {
	if pathMatch != nil {
		if pathMatch.Exact != nil {
			return len(*pathMatch.Exact)
		}
		if pathMatch.SafeRegex != nil {
			return len(*pathMatch.SafeRegex)
		}
		if pathMatch.Prefix != nil {
			// special case: "/" prefix should have 0 count
			// as it matches all paths which equals to no path match
			if *pathMatch.Prefix == "/" {
				return 0
			}
			return len(*pathMatch.Prefix)
		}
	}
	return 0
}

func numberOfExactMatches(stringMatches []*ir.StringMatch) int {
	var cnt int
	for _, stringMatch := range stringMatches {
		if stringMatch != nil && stringMatch.Exact != nil {
			cnt++
		}
	}
	return cnt
}
