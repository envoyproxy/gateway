// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"slices"

	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/envoyproxy/gateway/internal/ir"
	xdsfilters "github.com/envoyproxy/gateway/internal/xds/filters"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

func init() {
	registerHTTPFilter(&grpcWeb{})
}

type grpcWeb struct{}

var _ httpFilter = &grpcWeb{}

func (*grpcWeb) patchHCM(mgr *hcmv3.HttpConnectionManager, listener *ir.HTTPListener) error {
	if hcmContainsFilter(mgr, xdsfilters.GRPCWeb.Name) {
		return nil
	}
	if !slices.ContainsFunc(listener.Routes, func(route *ir.HTTPRoute) bool {
		return grpcWebEnabledForRoute(listener, route)
	}) {
		return nil
	}

	filter := proto.CloneOf(xdsfilters.GRPCWeb)
	filter.Disabled = true
	mgr.HttpFilters = append(mgr.HttpFilters, filter)
	return nil
}

func (*grpcWeb) patchRoute(route *routev3.Route, irRoute *ir.HTTPRoute, listener *ir.HTTPListener) error {
	if !grpcWebEnabledForRoute(listener, irRoute) {
		return nil
	}

	return enableFilterOnRoute(route, xdsfilters.GRPCWeb.Name,
		&routev3.FilterConfig{Config: &anypb.Any{}})
}

func (*grpcWeb) patchResources(*types.ResourceVersionTable, []*ir.HTTPRoute) error {
	return nil
}

func grpcWebEnabledForRoute(listener *ir.HTTPListener, route *ir.HTTPRoute) bool {
	if listener != nil && listener.GRPC != nil && listener.GRPC.EnableGRPCWeb != nil {
		return *listener.GRPC.EnableGRPCWeb
	}
	return route.Metadata != nil && route.Metadata.Kind == "GRPCRoute"
}
