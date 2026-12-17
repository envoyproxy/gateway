// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"math"
	"sort"

	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/ir"
)

type XdsIRRoutes []*ir.HTTPRoute

func (x XdsIRRoutes) Len() int      { return len(x) }
func (x XdsIRRoutes) Swap(i, j int) { x[i], x[j] = x[j], x[i] }
func (x XdsIRRoutes) Less(i, j int) bool {
	// 0. Sort based on the specificity of the Route's own hostname, so that when the
	// listener narrows several Route hostnames to the same host, the Route with the more
	// specific hostname takes precedence. Routes whose hostname was not narrowed rank
	// equally here and fall through to the match-based ordering below.
	rhSpecI := routeHostnameSpecificity(x[i])
	rhSpecJ := routeHostnameSpecificity(x[j])
	if rhSpecI != rhSpecJ {
		return rhSpecI < rhSpecJ
	}

	// 1. Sort based on path match type
	// Exact > RegularExpression > PathPrefix
	if x[i].PathMatch != nil {
		if x[i].PathMatch.Exact != nil {
			if x[j].PathMatch != nil {
				if x[j].PathMatch.SafeRegex != nil {
					return false
				}
				if x[j].PathMatch.Prefix != nil {
					return false
				}
			}
		}
		if x[i].PathMatch.SafeRegex != nil {
			if x[j].PathMatch != nil {
				if x[j].PathMatch.Exact != nil {
					return true
				}
				if x[j].PathMatch.Prefix != nil {
					return false
				}
			}
		}
		if x[i].PathMatch.Prefix != nil {
			if x[j].PathMatch != nil {
				if x[j].PathMatch.Exact != nil {
					return true
				}
				if x[j].PathMatch.SafeRegex != nil {
					return true
				}
			}
		}
	}

	// Equal case

	// 2. Sort based on characters in a matching path.
	pCountI := pathMatchCount(x[i].PathMatch)
	pCountJ := pathMatchCount(x[j].PathMatch)
	if pCountI < pCountJ {
		return true
	}
	if pCountI > pCountJ {
		return false
	}
	// Equal case

	// 3. Sort based on the number of Header matches.
	// When the number is same, sort based on number of Exact Header matches.
	hCountI := len(x[i].HeaderMatches)
	hCountJ := len(x[j].HeaderMatches)
	if hCountI < hCountJ {
		return true
	}
	if hCountI > hCountJ {
		return false
	}

	hExtNumberI := numberOfExactMatches(x[i].HeaderMatches)
	hExtNumberJ := numberOfExactMatches(x[j].HeaderMatches)
	if hExtNumberI < hExtNumberJ {
		return true
	}
	if hExtNumberI > hExtNumberJ {
		return false
	}
	// Equal case

	// 4. Sort based on the number of Cookie matches.
	// When the number is same, sort based on number of Exact Cookie matches.
	cCountI := len(x[i].CookieMatches)
	cCountJ := len(x[j].CookieMatches)
	if cCountI < cCountJ {
		return true
	}
	if cCountI > cCountJ {
		return false
	}

	cExtNumberI := numberOfExactMatches(x[i].CookieMatches)
	cExtNumberJ := numberOfExactMatches(x[j].CookieMatches)
	if cExtNumberI < cExtNumberJ {
		return true
	}
	if cExtNumberI > cExtNumberJ {
		return false
	}
	// Equal case

	// 4. Sort based on the number of Query param matches.
	// When the number is same, sort based on number of Exact Query param matches.
	qCountI := len(x[i].QueryParamMatches)
	qCountJ := len(x[j].QueryParamMatches)
	if qCountI < qCountJ {
		return true
	}
	if qCountI > qCountJ {
		return false
	}

	qExtNumberI := numberOfExactMatches(x[i].QueryParamMatches)
	qExtNumberJ := numberOfExactMatches(x[j].QueryParamMatches)
	return qExtNumberI < qExtNumberJ
}

// sortXdsIR sorts the xdsIR based on the match precedence
// defined in the Gateway API spec.
// https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#gateway.networking.k8s.io/v1.HTTPRouteRule
func sortXdsIRMap(xdsIR resource.XdsIRMap) {
	for _, irItem := range xdsIR {
		for _, http := range irItem.HTTP {
			if !http.PreserveRouteOrder {
				// descending order
				sort.Stable(sort.Reverse(XdsIRRoutes(http.Routes)))
			}
		}
	}
}

// routeHostnameSpecificity ranks a route by the hostname configured on its Route. A
// route whose hostname was not narrowed by the listener ranks above any narrowed one.
func routeHostnameSpecificity(route *ir.HTTPRoute) int {
	if route.RouteHostname == "" {
		return math.MaxInt
	}
	return hostnameSpecificity(route.RouteHostname)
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
