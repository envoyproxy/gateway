// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	alternateprotocolscachev3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/alternate_protocols_cache/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/proto"
)

// routeUsesUpstreamHTTP3 reports whether the route sends traffic to a cluster that gets QUIC:
// its own cluster, built from Destination.Settings, or a merged cluster it shares with other
// routes, which carries its own settings. Redirect and direct-response routes reach no cluster.
func routeUsesUpstreamHTTP3(route *ir.HTTPRoute, backendIndex backendClusterIndex) bool {
	if route == nil || route.Destination == nil {
		return false
	}
	if len(route.Destination.Settings) > 0 && route.Traffic != nil && route.Traffic.HTTP3 != nil {
		return true
	}
	for _, bc := range resolveBackendClusters(route.Destination, backendIndex) {
		if bc != nil && bc.Traffic != nil && bc.Traffic.HTTP3 != nil {
			return true
		}
	}
	return false
}

// clusterUsesAutoHTTP3 reports whether the cluster uses HTTP/3 mode Auto, which learns from
// the backend's alt-svc whether to use QUIC, as opposed to Always, which uses it unconditionally.
func clusterUsesAutoHTTP3(args *xdsClusterArgs) bool {
	return args.http3Settings != nil && args.http3Settings.Mode != string(egv1a1.BackendHTTP3ModeAlways)
}

// buildAlternateProtocolsCacheFilter builds the upstream filter that records the backend's
// alt-svc into the cluster's cache, which is what lets HTTP/3 mode Auto discover backends that
// speak HTTP/3. The filter's own alternate_protocols_cache_options field is deprecated and
// ignored: Envoy reads the cache options off the cluster.
func buildAlternateProtocolsCacheFilter() (*hcmv3.HttpFilter, error) {
	cacheAny, err := proto.ToAnyWithValidation(&alternateprotocolscachev3.FilterConfig{})
	if err != nil {
		return nil, err
	}
	return &hcmv3.HttpFilter{
		Name: egv1a1.EnvoyFilterAlternateProtocolsCache.String(),
		ConfigType: &hcmv3.HttpFilter_TypedConfig{
			TypedConfig: cacheAny,
		},
	}, nil
}
