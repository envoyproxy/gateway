// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"testing"

	iptaggingv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ip_tagging/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestIPTaggingPatchHCM(t *testing.T) {
	filter := &ipTagging{}

	t.Run("nil hcm", func(t *testing.T) {
		err := filter.patchHCM(nil, &ir.HTTPListener{})
		require.EqualError(t, err, "hcm is nil")
	})

	t.Run("nil irListener", func(t *testing.T) {
		err := filter.patchHCM(&hcmv3.HttpConnectionManager{}, nil)
		require.EqualError(t, err, "ir listener is nil")
	})

	t.Run("nil ipTagging is no-op", func(t *testing.T) {
		mgr := &hcmv3.HttpConnectionManager{}
		err := filter.patchHCM(mgr, &ir.HTTPListener{})
		require.NoError(t, err)
		require.Empty(t, mgr.HttpFilters)
	})

	t.Run("deduplicates existing filter", func(t *testing.T) {
		mgr := &hcmv3.HttpConnectionManager{
			HttpFilters: []*hcmv3.HttpFilter{
				{Name: egv1a1.EnvoyFilterIPTagging.String()},
			},
		}
		err := filter.patchHCM(mgr, &ir.HTTPListener{
			IPTagging: &ir.IPTagging{
				IPTags: []ir.IPTag{{Name: "allowlist", CIDRs: []*ir.CIDRMatch{{CIDR: "10.0.0.0/8", MaskLen: 8}}}},
			},
		})
		require.NoError(t, err)
		require.Len(t, mgr.HttpFilters, 1)
	})

	t.Run("nil cidr returns error instead of panic", func(t *testing.T) {
		mgr := &hcmv3.HttpConnectionManager{}
		err := filter.patchHCM(mgr, &ir.HTTPListener{
			IPTagging: &ir.IPTagging{
				IPTags: []ir.IPTag{{Name: "allowlist", CIDRs: []*ir.CIDRMatch{nil}}},
			},
		})
		require.EqualError(t, err, "ipTagging cidr is nil")
	})

	t.Run("header nil defaults to x-envoy-ip-tags with SANITIZE", func(t *testing.T) {
		mgr := &hcmv3.HttpConnectionManager{}
		err := filter.patchHCM(mgr, &ir.HTTPListener{
			IPTagging: &ir.IPTagging{
				RequestType: egv1a1.IPTaggingRequestTypeInternal,
				IPTags:      []ir.IPTag{{Name: "internal", CIDRs: []*ir.CIDRMatch{{CIDR: "10.0.0.0/8", MaskLen: 8}}}},
			},
		})
		require.NoError(t, err)
		require.Len(t, mgr.HttpFilters, 1)

		var cfg iptaggingv3.IPTagging
		require.NoError(t, mgr.HttpFilters[0].GetTypedConfig().UnmarshalTo(&cfg))
		require.Equal(t, iptaggingv3.IPTagging_INTERNAL, cfg.RequestType)
		require.NotNil(t, cfg.IpTagHeader)
		require.Equal(t, defaultIPTaggingHeaderName, cfg.IpTagHeader.Header)
		require.Equal(t, iptaggingv3.IPTagging_IpTagHeader_SANITIZE, cfg.IpTagHeader.Action)
	})

	t.Run("mapped IPv4-in-IPv6 CIDR normalizes prefix length from canonical CIDR", func(t *testing.T) {
		mgr := &hcmv3.HttpConnectionManager{}
		err := filter.patchHCM(mgr, &ir.HTTPListener{
			IPTagging: &ir.IPTagging{
				IPTags: []ir.IPTag{{
					Name: "mapped",
					// Simulate parseCIDR("::ffff:192.0.2.0/120") which produces "192.0.2.0/24" with MaskLen=120.
					CIDRs: []*ir.CIDRMatch{{CIDR: "192.0.2.0/24", MaskLen: 120}},
				}},
			},
		})
		require.NoError(t, err)
		require.Len(t, mgr.HttpFilters, 1)

		var cfg iptaggingv3.IPTagging
		require.NoError(t, mgr.HttpFilters[0].GetTypedConfig().UnmarshalTo(&cfg))
		require.Len(t, cfg.IpTags, 1)
		require.Len(t, cfg.IpTags[0].IpList, 1)
		require.Equal(t, "192.0.2.0", cfg.IpTags[0].IpList[0].AddressPrefix)
		require.Equal(t, uint32(24), cfg.IpTags[0].IpList[0].PrefixLen.GetValue())
	})

	t.Run("invalid proto config returns validation error", func(t *testing.T) {
		badHeader := "bad\nheader"
		mgr := &hcmv3.HttpConnectionManager{}
		err := filter.patchHCM(mgr, &ir.HTTPListener{
			IPTagging: &ir.IPTagging{
				Header: &ir.IPTaggingHeader{Name: &badHeader},
				IPTags: []ir.IPTag{{Name: "allowlist", CIDRs: []*ir.CIDRMatch{{CIDR: "10.0.0.0/8", MaskLen: 8}}}},
			},
		})
		require.Error(t, err)
		require.Empty(t, mgr.HttpFilters)
	})
}

func TestIPTaggingFilterOrdering(t *testing.T) {
	t.Run("default order places ip_tagging after health_check and before fault, cors, csrf, and header_mutation", func(t *testing.T) {
		filters := []*hcmv3.HttpFilter{
			httpFilterForTest(egv1a1.EnvoyFilterHeaderMutation),
			httpFilterForTest(egv1a1.EnvoyFilterCSRF),
			httpFilterForTest(egv1a1.EnvoyFilterCORS),
			httpFilterForTest(egv1a1.EnvoyFilterFault),
			httpFilterForTest(egv1a1.EnvoyFilterIPTagging),
			httpFilterForTest(egv1a1.EnvoyFilterHealthCheck),
			httpFilterForTest(egv1a1.EnvoyFilterRouter),
		}
		got := sortHTTPFilters(filters, nil)
		require.Equal(t, []*hcmv3.HttpFilter{
			httpFilterForTest(egv1a1.EnvoyFilterHealthCheck),
			httpFilterForTest(egv1a1.EnvoyFilterIPTagging),
			httpFilterForTest(egv1a1.EnvoyFilterFault),
			httpFilterForTest(egv1a1.EnvoyFilterCORS),
			httpFilterForTest(egv1a1.EnvoyFilterCSRF),
			httpFilterForTest(egv1a1.EnvoyFilterHeaderMutation),
			httpFilterForTest(egv1a1.EnvoyFilterRouter),
		}, got)
	})

	t.Run("custom FilterOrder repositions ip_tagging", func(t *testing.T) {
		filters := []*hcmv3.HttpFilter{
			httpFilterForTest(egv1a1.EnvoyFilterIPTagging),
			httpFilterForTest(egv1a1.EnvoyFilterHeaderMutation),
			httpFilterForTest(egv1a1.EnvoyFilterRateLimit),
			httpFilterForTest(egv1a1.EnvoyFilterRouter),
		}
		order := []egv1a1.FilterPosition{
			{
				Name:  egv1a1.EnvoyFilterIPTagging,
				After: new(egv1a1.EnvoyFilterHeaderMutation),
			},
		}
		got := sortHTTPFilters(filters, order)
		require.Equal(t, []*hcmv3.HttpFilter{
			httpFilterForTest(egv1a1.EnvoyFilterHeaderMutation),
			httpFilterForTest(egv1a1.EnvoyFilterIPTagging),
			httpFilterForTest(egv1a1.EnvoyFilterRateLimit),
			httpFilterForTest(egv1a1.EnvoyFilterRouter),
		}, got)
	})
}
