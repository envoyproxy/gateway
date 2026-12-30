// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"net/netip"
	"slices"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/envoyproxy/gateway/internal/ir"
)

// buildQUICSourcePrefixRanges turns the ordered connection authorization rules
// into the source ranges a QUIC filter chain matches. A QUIC connection whose
// source matches no filter chain is closed during the handshake, which is how
// the rules are enforced on HTTP/3. It returns nil when every source is allowed.
func buildQUICSourcePrefixRanges(authorization *ir.Authorization) []*corev3.CidrRange {
	if authorization == nil {
		return nil
	}

	var rules [][]netip.Prefix
	var allows []bool
	for _, rule := range authorization.Rules {
		var prefixes []netip.Prefix
		for _, cidr := range rule.Principal.ClientCIDRs {
			if p, err := netip.ParsePrefix(cidr.CIDR); err == nil {
				prefixes = append(prefixes, p.Masked())
			}
		}
		rules = append(rules, prefixes)
		allows = append(allows, ruleAllows(rule))
	}
	defaultAllow := defaultAllows(authorization)

	var allowed []netip.Prefix
	everything := true
	for _, family := range []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")} {
		ranges := allowedRanges(family, rules, allows, defaultAllow)
		if len(ranges) != 1 || ranges[0] != (addrRange{family.Addr(), lastAddr(family)}) {
			everything = false
		}
		for _, r := range ranges {
			allowed = append(allowed, r.prefixes()...)
		}
	}
	if everything {
		return nil
	}
	// An empty list would match every source. No packet comes from the
	// unspecified address, so matching only that denies every connection.
	if len(allowed) == 0 {
		allowed = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/32"), netip.MustParsePrefix("::/128")}
	}

	ranges := make([]*corev3.CidrRange, 0, len(allowed))
	for _, p := range allowed {
		ranges = append(ranges, &corev3.CidrRange{
			AddressPrefix: p.Addr().String(),
			PrefixLen:     wrapperspb.UInt32(uint32(p.Bits())),
		})
	}
	return ranges
}

// addrRange is an inclusive range of addresses of one IP family.
type addrRange struct{ from, to netip.Addr }

// allowedRanges splits the family's addresses at every rule CIDR boundary. Within
// each piece every CIDR either contains all addresses or none, so checking the
// piece's first address against the rules in order decides the whole piece.
func allowedRanges(family netip.Prefix, rules [][]netip.Prefix, allows []bool, defaultAllow bool) []addrRange {
	starts := []netip.Addr{family.Addr()}
	for _, prefixes := range rules {
		for _, p := range prefixes {
			if p.Addr().Is4() != family.Addr().Is4() {
				continue
			}
			starts = append(starts, p.Addr())
			if next := lastAddr(p).Next(); next.IsValid() {
				starts = append(starts, next)
			}
		}
	}
	slices.SortFunc(starts, netip.Addr.Compare)
	starts = slices.Compact(starts)

	var result []addrRange
	for i, start := range starts {
		end := lastAddr(family)
		if i+1 < len(starts) {
			end = starts[i+1].Prev()
		}
		if !addrAllowed(start, rules, allows, defaultAllow) {
			continue
		}
		if n := len(result); n > 0 && result[n-1].to.Next() == start {
			result[n-1].to = end
		} else {
			result = append(result, addrRange{start, end})
		}
	}
	return result
}

func addrAllowed(addr netip.Addr, rules [][]netip.Prefix, allows []bool, defaultAllow bool) bool {
	for i, prefixes := range rules {
		for _, p := range prefixes {
			if p.Contains(addr) {
				return allows[i]
			}
		}
	}
	return defaultAllow
}

// prefixes returns the fewest CIDRs that cover the range exactly.
func (r addrRange) prefixes() []netip.Prefix {
	var result []netip.Prefix
	from := r.from
	for from.IsValid() && from.Compare(r.to) <= 0 {
		for bits := 0; bits <= from.BitLen(); bits++ {
			p := netip.PrefixFrom(from, bits)
			if p.Masked().Addr() == from && lastAddr(p).Compare(r.to) <= 0 {
				result = append(result, p)
				from = lastAddr(p).Next()
				break
			}
		}
	}
	return result
}

// lastAddr returns the highest address in p.
func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().AsSlice()
	for i := p.Bits(); i < len(b)*8; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	addr, _ := netip.AddrFromSlice(b)
	return addr
}
