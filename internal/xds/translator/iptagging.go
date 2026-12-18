// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"errors"
	"net/netip"

	xdscorev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	iptaggingv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ip_tagging/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

const defaultIPTaggingHeaderName = "x-envoy-ip-tags"

func init() {
	registerHTTPFilter(&ipTagging{})
}

type ipTagging struct{}

var _ httpFilter = &ipTagging{}

func (*ipTagging) patchHCM(mgr *hcmv3.HttpConnectionManager, irListener *ir.HTTPListener) error {
	if mgr == nil {
		return errors.New("hcm is nil")
	}
	if irListener == nil {
		return errors.New("ir listener is nil")
	}
	if irListener.IPTagging == nil {
		return nil
	}
	if hcmContainsFilter(mgr, egv1a1.EnvoyFilterIPTagging.String()) {
		return nil
	}

	filter, err := buildHCMIPTaggingFilter(irListener.IPTagging)
	if err != nil {
		return err
	}

	mgr.HttpFilters = append(mgr.HttpFilters, filter)
	return nil
}

func buildHCMIPTaggingFilter(irIPTagging *ir.IPTagging) (*hcmv3.HttpFilter, error) {
	cfg := &iptaggingv3.IPTagging{
		RequestType: translateIPTaggingRequestType(irIPTagging.RequestType),
		IpTags:      make([]*iptaggingv3.IPTagging_IPTag, 0, len(irIPTagging.IPTags)),
	}

	if irIPTagging.Header != nil {
		cfg.IpTagHeader = &iptaggingv3.IPTagging_IpTagHeader{
			Header: ptr.Deref(irIPTagging.Header.Name, defaultIPTaggingHeaderName),
			Action: translateIPTaggingHeaderAction(irIPTagging.Header.Action),
		}
	} else {
		// Always configure ip_tag_header explicitly so Sanitize applies uniformly
		// to both external and internal requests, matching the CRD doc contract.
		cfg.IpTagHeader = &iptaggingv3.IPTagging_IpTagHeader{
			Header: defaultIPTaggingHeaderName,
			Action: iptaggingv3.IPTagging_IpTagHeader_SANITIZE,
		}
	}

	for _, tag := range irIPTagging.IPTags {
		ipList := make([]*xdscorev3.CidrRange, 0, len(tag.CIDRs))
		for _, cidr := range tag.CIDRs {
			if cidr == nil {
				return nil, errors.New("ipTagging cidr is nil")
			}
			addrPrefix := cidr.AddressPrefix()
			prefixLen := cidr.MaskLen
			// Normalize IPv4-mapped IPv6 CIDRs (e.g. ::ffff:192.0.2.0/120 -> 192.0.2.0/24)
			// where net.ParseCIDR formats an IPv4 network string while retaining a 128-bit mask.
			if prefix, err := netip.ParsePrefix(cidr.CIDR); err == nil {
				addrPrefix = prefix.Addr().String()
				prefixLen = uint32(prefix.Bits())
			}
			ipList = append(ipList, &xdscorev3.CidrRange{
				AddressPrefix: addrPrefix,
				PrefixLen:     wrapperspb.UInt32(prefixLen),
			})
		}
		cfg.IpTags = append(cfg.IpTags, &iptaggingv3.IPTagging_IPTag{
			IpTagName: tag.Name,
			IpList:    ipList,
		})
	}

	typedConfig, err := proto.ToAnyWithValidation(cfg)
	if err != nil {
		return nil, err
	}

	return &hcmv3.HttpFilter{
		Name: egv1a1.EnvoyFilterIPTagging.String(),
		ConfigType: &hcmv3.HttpFilter_TypedConfig{
			TypedConfig: typedConfig,
		},
	}, nil
}

func translateIPTaggingRequestType(reqType egv1a1.IPTaggingRequestType) iptaggingv3.IPTagging_RequestType {
	switch reqType {
	case egv1a1.IPTaggingRequestTypeInternal:
		return iptaggingv3.IPTagging_INTERNAL
	case egv1a1.IPTaggingRequestTypeExternal:
		return iptaggingv3.IPTagging_EXTERNAL
	default:
		return iptaggingv3.IPTagging_BOTH
	}
}

func translateIPTaggingHeaderAction(action egv1a1.IPTaggingHeaderAction) iptaggingv3.IPTagging_IpTagHeader_HeaderAction {
	switch action {
	case egv1a1.IPTaggingHeaderActionAppend:
		return iptaggingv3.IPTagging_IpTagHeader_APPEND_IF_EXISTS_OR_ADD
	default:
		return iptaggingv3.IPTagging_IpTagHeader_SANITIZE
	}
}

func (*ipTagging) patchRoute(_ *routev3.Route, _ *ir.HTTPRoute, _ *ir.HTTPListener) error {
	return nil
}

func (*ipTagging) patchResources(_ *types.ResourceVersionTable, _ []*ir.HTTPRoute) error {
	return nil
}
