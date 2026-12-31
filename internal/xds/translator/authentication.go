// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"errors"
	"maps"
	"slices"

	rbacconfigv3 "github.com/envoyproxy/go-control-plane/envoy/config/rbac/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	rbacv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/rbac/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

// The gate is a pair of RBAC filters that reject a request on which neither JWT
// nor BasicAuth recorded a verified identity. They share the RBAC prefix, so
// orderAuthenticationGate positions them after sorting.
//
// Envoy decides which disabled filters run from the route matched first, while
// each filter reads its per-route config from the current route, which an
// earlier filter can recompute. One filter covers each end of such a rewrite:
//
//   - authenticationGateName is enabled for every route of the listener and
//     enforces the rules of the route the request ends on. Routes without anyOf
//     carry no gate config, and the listener-level config enforces nothing.
//   - authenticationEntryGateName is enabled only when the route matched first
//     has anyOf. If the request ends on a route without anyOf, which carries no
//     gate config, the listener-level config still requires an identity verified
//     for one of the listener's anyOf policies.
var (
	authenticationGateName      = perRouteFilterName(egv1a1.EnvoyFilterRBAC, "authentication-any")
	authenticationEntryGateName = perRouteFilterName(egv1a1.EnvoyFilterRBAC, "authentication-any-entry")
)

func init() {
	registerHTTPFilter(&authenticationGate{})
}

type authenticationGate struct{}

var _ httpFilter = &authenticationGate{}

func (*authenticationGate) patchHCM(mgr *hcmv3.HttpConnectionManager, irListener *ir.HTTPListener) error {
	if mgr == nil {
		return errors.New("hcm is nil")
	}
	if irListener == nil {
		return errors.New("ir listener is nil")
	}
	policies := map[string]*rbacconfigv3.Policy{}
	found := false
	for _, route := range irListener.Routes {
		if authenticationAny(route.Security) {
			found = true
			maps.Copy(policies, authenticationPolicies(route.Security))
		}
	}
	if !found {
		return nil
	}

	if !hcmContainsFilter(mgr, authenticationGateName) {
		gateAny, err := proto.ToAnyWithValidation(&rbacv3.RBAC{})
		if err != nil {
			return err
		}
		mgr.HttpFilters = append(mgr.HttpFilters, &hcmv3.HttpFilter{
			Name:       authenticationGateName,
			ConfigType: &hcmv3.HttpFilter_TypedConfig{TypedConfig: gateAny},
		})
	}

	return patchAuthenticationEntryGate(mgr, policies)
}

// patchAuthenticationEntryGate adds policies to the entry gate, which listeners
// sharing a connection manager also share.
func patchAuthenticationEntryGate(mgr *hcmv3.HttpConnectionManager, policies map[string]*rbacconfigv3.Policy) error {
	index := slices.IndexFunc(mgr.HttpFilters, func(filter *hcmv3.HttpFilter) bool { return filter.Name == authenticationEntryGateName })
	if index == -1 {
		index = len(mgr.HttpFilters)
		mgr.HttpFilters = append(mgr.HttpFilters, &hcmv3.HttpFilter{Name: authenticationEntryGateName, Disabled: true})
	} else {
		existing := &rbacv3.RBAC{}
		if err := mgr.HttpFilters[index].GetTypedConfig().UnmarshalTo(existing); err != nil {
			return err
		}
		maps.Copy(policies, existing.GetRules().GetPolicies())
	}

	entryAny, err := proto.ToAnyWithValidation(&rbacv3.RBAC{Rules: authenticationRules(policies)})
	if err != nil {
		return err
	}
	mgr.HttpFilters[index].ConfigType = &hcmv3.HttpFilter_TypedConfig{TypedConfig: entryAny}
	return nil
}

func authenticationAny(security *ir.SecurityFeatures) bool {
	return security != nil && security.AuthenticationAny
}

func (*authenticationGate) patchRoute(route *routev3.Route, irRoute *ir.HTTPRoute, _ *ir.HTTPListener) error {
	if route == nil {
		return errors.New("xds route is nil")
	}
	if irRoute == nil {
		return errors.New("ir route is nil")
	}
	security := irRoute.Security
	if !authenticationAny(security) {
		return nil
	}
	perRoute := &rbacv3.RBACPerRoute{Rbac: &rbacv3.RBAC{Rules: authenticationRules(authenticationPolicies(security))}}
	return errors.Join(
		enableFilterOnRoute(route, authenticationGateName, perRoute),
		enableFilterOnRoute(route, authenticationEntryGateName, perRoute),
	)
}

// authenticationRules allows requests that match one of policies. Without any,
// it denies every request.
func authenticationRules(policies map[string]*rbacconfigv3.Policy) *rbacconfigv3.RBAC {
	return &rbacconfigv3.RBAC{Action: rbacconfigv3.RBAC_ALLOW, Policies: policies}
}

// authenticationPolicies returns the RBAC policy that matches a request verified
// by JWT or BasicAuth, keyed by the effective SecurityPolicy. gatewayapi rejects
// anyOf without both methods and closes the route, but the route is still
// patched; it gets no policy, so the gate denies every request.
func authenticationPolicies(security *ir.SecurityFeatures) map[string]*rbacconfigv3.Policy {
	if security.JWT == nil || security.BasicAuth == nil {
		return nil
	}
	return map[string]*rbacconfigv3.Policy{
		authenticationAnyJWTMetadataKey(security.JWT): {
			Permissions: []*rbacconfigv3.Permission{{Rule: &rbacconfigv3.Permission_Any{Any: true}}},
			Principals: []*rbacconfigv3.Principal{
				metadataPresentPrincipal(basicAuthFilterName(security.BasicAuth), "username"),
				metadataPresentPrincipal(egv1a1.EnvoyFilterJWTAuthn.String(), authenticationAnyJWTMetadataKey(security.JWT)),
			},
		},
	}
}

// authenticationAnyJWTMetadataKey is the jwt_authn dynamic metadata key under
// which the providers of an AuthenticationAny JWT record a verified token. It is
// the requirement name: unique to the policy, so a token verified for another
// policy's route never satisfies this gate after a route recomputation, and
// independent of provider names, so the gate keeps matching on connections whose
// listener still carries a renamed provider. Providers write their payload
// under their own name, which gatewayapi requires to be a qualified name; a
// requirement name is never one, so no payload can take the marker's place.
func authenticationAnyJWTMetadataKey(jwt *ir.JWT) string {
	return jwt.Name
}

func metadataPresentPrincipal(namespace, key string) *rbacconfigv3.Principal {
	return &rbacconfigv3.Principal{
		Identifier: &rbacconfigv3.Principal_Metadata{
			Metadata: &matcherv3.MetadataMatcher{
				Filter: namespace,
				Path:   []*matcherv3.MetadataMatcher_PathSegment{{Segment: &matcherv3.MetadataMatcher_PathSegment_Key{Key: key}}},
				Value:  &matcherv3.ValueMatcher{MatchPattern: &matcherv3.ValueMatcher_PresentMatch{PresentMatch: true}},
			},
		},
	}
}

func (*authenticationGate) patchResources(*types.ResourceVersionTable, []*ir.HTTPRoute) error {
	return nil
}

// orderAuthenticationGate moves the gate filters directly after the last JWT or
// BasicAuth filter, whatever order EnvoyProxy.spec.filterOrder produced, so they
// always see the metadata of both methods. Without such a filter there is no
// metadata to wait for, and the gates keep their sorted position behind the
// health check filter.
func orderAuthenticationGate(filters []*hcmv3.HttpFilter) []*hcmv3.HttpFilter {
	var gate []*hcmv3.HttpFilter
	ordered := make([]*hcmv3.HttpFilter, 0, len(filters))
	lastAuthentication := -1
	for _, filter := range filters {
		if filter.Name == authenticationGateName || filter.Name == authenticationEntryGateName {
			gate = append(gate, filter)
			continue
		}
		ordered = append(ordered, filter)
		if isFilterType(filter, egv1a1.EnvoyFilterJWTAuthn) || isFilterType(filter, egv1a1.EnvoyFilterBasicAuth) {
			lastAuthentication = len(ordered) - 1
		}
	}
	if lastAuthentication < 0 {
		return filters
	}
	return slices.Insert(ordered, lastAuthentication+1, gate...)
}
