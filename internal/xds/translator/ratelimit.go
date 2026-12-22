// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"bytes"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	xdscorev3 "github.com/cncf/xds/go/xds/core/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	ratelimitv3 "github.com/envoyproxy/go-control-plane/envoy/config/ratelimit/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	ratelimitfilterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/ratelimit/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	metadatav3 "github.com/envoyproxy/go-control-plane/envoy/type/metadata/v3"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	rlsconfv3 "github.com/envoyproxy/go-control-plane/ratelimit/config/ratelimit/v3"
	"github.com/envoyproxy/ratelimit/src/config"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	goyaml "gopkg.in/yaml.v3" // nolint: depguard
	"k8s.io/apimachinery/pkg/util/sets"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
)

const (
	descriptorKeyMaskedRemoteAddress               = "masked_remote_address"
	descriptorKeyRemoteAddress                     = "remote_address"
	descriptorValueInvertPrefix                    = "invert:"
	downstreamRemoteAddressWithoutPortCelFormatter = "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"
)

// patchHCMWithRateLimit builds and appends the Rate Limit Filter to the HTTP connection manager
// if applicable and it does not already exist.
func (t *Translator) patchHCMWithRateLimit(mgr *hcmv3.HttpConnectionManager, irListener *ir.HTTPListener) {
	// Return early if rate limits dont exist
	if !t.isRateLimitPresent(irListener) {
		return
	}

	// Return early if filter already exists.
	for _, httpFilter := range mgr.HttpFilters {
		if httpFilter.Name == wellknown.HTTPRateLimit {
			return
		}
	}

	rateLimitFilters := t.buildRateLimitFilter(irListener)
	// Only append if we have filters to add
	if len(rateLimitFilters) > 0 {
		mgr.HttpFilters = append(rateLimitFilters, mgr.HttpFilters...)
	}
}

// isRateLimitPresent returns true if rate limit config exists for the listener.
func (t *Translator) isRateLimitPresent(irListener *ir.HTTPListener) bool {
	// Return false if global ratelimiting is disabled.
	if t.GlobalRateLimit == nil {
		return false
	}
	// Return true if rate limit config exists.
	for _, route := range irListener.Routes {
		if isValidGlobalRateLimit(route) {
			return true
		}
	}
	return false
}

// buildRateLimitFilter constructs a list of HTTP filters for rate limiting based on the provided HTTP listener configuration.
// It creates separate filters for shared and non-shared rate limits.
func (t *Translator) buildRateLimitFilter(irListener *ir.HTTPListener) []*hcmv3.HttpFilter {
	if irListener == nil || irListener.Routes == nil {
		return nil
	}
	domains := sets.New[string]()
	for _, route := range irListener.Routes {
		if !isValidGlobalRateLimit(route) {
			continue
		}
		for _, rule := range route.Traffic.RateLimit.Global.Rules {
			if isRuleShared(rule) {
				domains.Insert(stripRuleIndexSuffix(rule.Name))
			}
		}
	}
	domains.Insert(irListener.Name)

	// Deterministic order otherwise tests break
	domainList := sets.List(domains)
	sort.Strings(domainList)

	var filters []*hcmv3.HttpFilter
	for _, domain := range domainList {
		filterName := egv1a1.EnvoyFilterRateLimit.String()
		if domain != irListener.Name {
			filterName += "/" + domain
		}
		if filter := createRateLimitFilter(t, irListener, domain, filterName); filter != nil {
			filters = append(filters, filter)
		}
	}
	return filters
}

// createRateLimitFilter creates a single rate limit filter for the given domain
func createRateLimitFilter(t *Translator, irListener *ir.HTTPListener, domain, filterName string) *hcmv3.HttpFilter {
	// Create a new rate limit filter configuration
	rateLimitFilterProto := &ratelimitfilterv3.RateLimit{
		Domain: domain,
		RateLimitService: &ratelimitv3.RateLimitServiceConfig{
			GrpcService: &corev3.GrpcService{
				TargetSpecifier: &corev3.GrpcService_EnvoyGrpc_{
					EnvoyGrpc: &corev3.GrpcService_EnvoyGrpc{
						ClusterName: getRateLimitServiceClusterName(),
					},
				},
			},
			TransportApiVersion: corev3.ApiVersion_V3,
		},
	}

	// Set the timeout for the rate limit service if specified
	if t.GlobalRateLimit.Timeout > 0 {
		rateLimitFilterProto.Timeout = durationpb.New(t.GlobalRateLimit.Timeout)
	}

	// Disable the x-envoy-ratelimited header unless envoy headers are explicitly enabled.
	rateLimitFilterProto.DisableXEnvoyRatelimitedHeader = true
	if irListener.Headers != nil && irListener.Headers.EnableEnvoyHeaders {
		rateLimitFilterProto.DisableXEnvoyRatelimitedHeader = false
	}

	// Configure the X-RateLimit headers based on the listener's header settings
	if irListener.Headers != nil && irListener.Headers.DisableRateLimitHeaders {
		rateLimitFilterProto.EnableXRatelimitHeaders = ratelimitfilterv3.RateLimit_OFF
	} else {
		rateLimitFilterProto.EnableXRatelimitHeaders = ratelimitfilterv3.RateLimit_DRAFT_VERSION_03
	}

	// Emit the Retry-After header on rate-limited 429 responses, unless disabled.
	rateLimitFilterProto.EnableRetryAfterHeader = true
	if irListener.Headers != nil && irListener.Headers.DisableRetryAfterHeader {
		rateLimitFilterProto.EnableRetryAfterHeader = false
	}

	// Set the failure mode to deny if the global rate limit is configured to fail closed
	if t.GlobalRateLimit.FailClosed {
		rateLimitFilterProto.FailureModeDeny = t.GlobalRateLimit.FailClosed
	}

	// Convert the rate limit filter configuration to a protobuf Any type
	rateLimitFilterAny, err := anypb.New(rateLimitFilterProto)
	if err != nil {
		// Return nil if there is an error in conversion
		return nil
	}

	// Create the HTTP filter with the rate limit configuration
	return &hcmv3.HttpFilter{
		Name: filterName,
		ConfigType: &hcmv3.HttpFilter_TypedConfig{
			TypedConfig: rateLimitFilterAny,
		},
	}
}

// patchRouteWithRateLimit builds rate limit actions and appends to the route.
func patchRouteWithRateLimit(irListener *ir.HTTPListener, route *routev3.Route, irRoute *ir.HTTPRoute) error { //nolint:unparam
	// Return early if no rate limit config exists.
	if !isValidGlobalRateLimit(irRoute) || route.GetRoute() == nil {
		return nil
	}

	// TypedPerFilterConfig scopes each domain's rules to the matching rate limit filter, so each
	// request triggers exactly one ShouldRateLimit call. Route-level rate_limits carry no domain
	// and are picked up by every filter on the HCM, producing one call per listener domain with
	// all but one discarded by the RLS.
	listenerName := irListener.Name
	for domain, rls := range buildRouteRateLimits(listenerName, irRoute) {
		filterName := egv1a1.EnvoyFilterRateLimit.String()
		if domain != listenerName {
			filterName += "/" + domain
		}
		if err := patchRouteWithRateLimitOnTypedFilterConfig(route, filterName, domain, rls); err != nil {
			return err
		}
	}
	return nil
}

// patchRouteWithRateLimitOnTypedFilterConfig appends a RateLimitPerRoute entry for the given
// filter name and domain to the route's TypedPerFilterConfig map.
func patchRouteWithRateLimitOnTypedFilterConfig(route *routev3.Route, filterName, domain string, rateLimits []*routev3.RateLimit) error {
	filterCfg := route.TypedPerFilterConfig
	if filterCfg == nil {
		filterCfg = make(map[string]*anypb.Any)
		route.TypedPerFilterConfig = filterCfg
	}

	if _, ok := filterCfg[filterName]; ok {
		// This should not happen since this is the only place where the filter
		// config is added in a route.
		return fmt.Errorf(
			"route already contains global rate limit filter config: %s", route.Name)
	}

	perRouteCfg, err := anypb.New(&ratelimitfilterv3.RateLimitPerRoute{
		Domain:     domain,
		RateLimits: rateLimits,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal per-route ratelimit filter config: %w", err)
	}
	filterCfg[filterName] = perRouteCfg
	return nil
}

// buildRouteRateLimits constructs rate limit actions for a given route grouped by domain.
// Shared rules use their policy domain; non-shared rules use the listener domain.
func buildRouteRateLimits(listenerName string, route *ir.HTTPRoute) map[string][]*routev3.RateLimit {
	// Ensure route has rate limit config
	if !isValidGlobalRateLimit(route) {
		return nil
	}

	// Get the global rate limit configuration
	global := route.Traffic.RateLimit.Global
	rateLimitsByDomain := make(map[string][]*routev3.RateLimit)

	// Iterate over each rule in the global rate limit configuration.
	for rIdx, rule := range global.Rules {
		ruleShared := isRuleShared(rule)

		// Domain for this rule: shared rules use their policy domain, non-shared use the listener.
		var domain string
		if ruleShared {
			domain = stripRuleIndexSuffix(rule.Name)
		} else {
			domain = listenerName
		}

		// If method matches specified, create one rate limit rule per method (OR behavior),
		// these rules share the same limit counter, so they share the same descriptor.
		methodMatches := rule.MethodMatches
		if len(methodMatches) == 0 {
			// Use nil to indicate no method match
			methodMatches = []*ir.StringMatch{nil}
		}

		for _, methodMatch := range methodMatches {
			// Create a list of rate limit actions for the current rule.
			var rlActions []*routev3.RateLimit_Action

			// Create the route descriptor using the rule's shared attribute
			var descriptorKey, descriptorValue string
			if ruleShared {
				// For shared rule, use full rule name
				descriptorKey = rule.Name
				descriptorValue = rule.Name
			} else {
				// For non-shared rule, use route name in descriptor
				descriptorKey = getRouteDescriptor(route.Name)
				descriptorValue = descriptorKey
			}

			// Create a generic key action for the route descriptor.
			routeDescriptor := &routev3.RateLimit_Action{
				ActionSpecifier: &routev3.RateLimit_Action_GenericKey_{
					GenericKey: &routev3.RateLimit_Action_GenericKey{
						DescriptorKey:   descriptorKey,
						DescriptorValue: descriptorValue,
					},
				},
			}

			// Add the generic key action
			rlActions = append(rlActions, routeDescriptor)

			// Calculate the domain-specific rule index (0-based for each domain)
			domainRuleIdx := getDomainRuleIndex(global.Rules, rIdx, ruleShared)

			// Process each header match in the rule.
			buildHeaderMatchRateLimitActions(&rlActions, domainRuleIdx, rule.HeaderMatches)
			// Process each method match in the rule.
			buildMethodMatchRateLimitActions(&rlActions, domainRuleIdx, methodMatch)
			// Process each path match in the rule.
			buildPathMatchRateLimitActions(&rlActions, domainRuleIdx, rule.PathMatch)
			// Process each CIDR match in the rule.
			buildCIDRMatchRateLimitActions(&rlActions, rule.CIDRMatch)
			// Process each query parameter match in the rule.
			// Pass header match count as offset to continue match index sequence
			buildQueryParamMatchRateLimitActions(&rlActions, domainRuleIdx, len(rule.HeaderMatches), rule.QueryParamMatches)

			// Case when both header/method/path and cidr match are not set and the ratelimit
			// will be applied to all traffic.
			// 3) No Match (apply to all traffic)
			if !rule.IsMatchSet() {
				action := &routev3.RateLimit_Action{
					ActionSpecifier: &routev3.RateLimit_Action_GenericKey_{
						GenericKey: &routev3.RateLimit_Action_GenericKey{
							DescriptorKey:   getRouteRuleDescriptor(domainRuleIdx, -1),
							DescriptorValue: getRouteRuleDescriptor(domainRuleIdx, -1),
						},
					},
				}
				rlActions = append(rlActions, action)
			}

			// Create a rate limit object for the current rule.
			rateLimit := &routev3.RateLimit{Actions: rlActions}

			// Set the per-rule XRateLimitOption if specified, overriding the filter-level setting.
			rateLimit.XRatelimitOption = toEnvoyXRateLimitOption(rule.XRateLimitOption)

			// Source the limit value from dynamic metadata if specified, overriding the static
			// limit per request when the metadata value is present.
			if md := rule.Limit.FromMetadata; md != nil {
				rateLimit.Limit = buildRateLimitOverride(md)
			}

			if c := rule.RequestCost; c != nil {
				// Set the hits addend for the request cost if specified.
				rateLimit.HitsAddend = rateLimitCostToHitsAddend(c)
			}
			rateLimitsByDomain[domain] = append(rateLimitsByDomain[domain], rateLimit)

			// Handle response cost by creating a separate rate limit object.
			if c := rule.ResponseCost; c != nil {
				responseRule := &routev3.RateLimit{Actions: rlActions, ApplyOnStreamDone: true}
				responseRule.XRatelimitOption = rateLimit.XRatelimitOption
				responseRule.HitsAddend = rateLimitCostToHitsAddend(c)
				// Keep the limit override consistent with the request-time rule so both
				// descriptors for this shared counter reference the same per-request limit.
				responseRule.Limit = rateLimit.Limit
				rateLimitsByDomain[domain] = append(rateLimitsByDomain[domain], responseRule)
			}
		}
	}
	return rateLimitsByDomain
}

// toEnvoyXRateLimitOption maps the EG API XRateLimitHeadersOption to the Envoy
// per-descriptor XRateLimitOption. When nil (unset), UNSPECIFIED is returned,
// meaning the rule inherits the listener-level setting.
func toEnvoyXRateLimitOption(opt *egv1a1.XRateLimitHeadersOption) routev3.RateLimit_XRateLimitOption {
	if opt == nil {
		return routev3.RateLimit_UNSPECIFIED
	}
	switch *opt {
	case egv1a1.XRateLimitHeadersOptionDisabled:
		return routev3.RateLimit_OFF
	case egv1a1.XRateLimitHeadersOptionDraftVersion03:
		return routev3.RateLimit_DRAFT_VERSION_03
	default:
		return routev3.RateLimit_UNSPECIFIED
	}
}

func buildHeaderMatchRateLimitActions(
	rlActions *[]*routev3.RateLimit_Action,
	ruleIdx int,
	headerMatches []*ir.StringMatch,
) {
	for mIdx, match := range headerMatches {
		var action *routev3.RateLimit_Action

		// Handle distinct matches by setting up request header actions.
		if match.Distinct {
			descriptorKey := getRouteRuleDescriptor(ruleIdx, mIdx)
			action = &routev3.RateLimit_Action{
				ActionSpecifier: &routev3.RateLimit_Action_RequestHeaders_{
					RequestHeaders: &routev3.RateLimit_Action_RequestHeaders{
						HeaderName:    match.Name,
						DescriptorKey: descriptorKey,
					},
				},
			}
		} else {
			// Handle non-distinct matches by setting up header value match actions.
			descriptorKey := getRouteRuleDescriptor(ruleIdx, mIdx)
			descriptorVal := getRouteRuleDescriptor(ruleIdx, mIdx)
			headerMatcher := &routev3.HeaderMatcher{
				Name: match.Name,
				HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
					StringMatch: buildXdsStringMatcher(match),
				},
			}
			expectMatch := true
			if match.Invert != nil && *match.Invert {
				expectMatch = false
			}
			action = &routev3.RateLimit_Action{
				ActionSpecifier: &routev3.RateLimit_Action_HeaderValueMatch_{
					HeaderValueMatch: &routev3.RateLimit_Action_HeaderValueMatch{
						DescriptorKey:   descriptorKey,
						DescriptorValue: descriptorVal,
						ExpectMatch: &wrapperspb.BoolValue{
							Value: expectMatch,
						},
						Headers: []*routev3.HeaderMatcher{headerMatcher},
					},
				},
			}
		}
		// Add the action to the list of rate limit actions.
		*rlActions = append(*rlActions, action)
	}
}

func buildMethodMatchRateLimitActions(
	rlActions *[]*routev3.RateLimit_Action,
	ruleIdx int,
	methodMatch *ir.StringMatch,
) {
	if methodMatch == nil {
		return
	}

	descriptorKey := getRouteRuleMethodDescriptor(ruleIdx)
	descriptorVal := getRouteRuleMethodDescriptor(ruleIdx)
	headerMatcher := &routev3.HeaderMatcher{
		Name: ":method",
		HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
			StringMatch: buildXdsStringMatcher(methodMatch),
		},
	}
	expectMatch := methodMatch.Invert == nil || !*methodMatch.Invert
	action := &routev3.RateLimit_Action{
		ActionSpecifier: &routev3.RateLimit_Action_HeaderValueMatch_{
			HeaderValueMatch: &routev3.RateLimit_Action_HeaderValueMatch{
				DescriptorKey:   descriptorKey,
				DescriptorValue: descriptorVal,
				ExpectMatch: &wrapperspb.BoolValue{
					Value: expectMatch,
				},
				Headers: []*routev3.HeaderMatcher{headerMatcher},
			},
		},
	}
	// Add the action to the list of rate limit actions.
	*rlActions = append(*rlActions, action)
}

func buildPathMatchRateLimitActions(
	rlActions *[]*routev3.RateLimit_Action,
	ruleIdx int,
	pathMatch *ir.StringMatch,
) {
	if pathMatch == nil {
		return
	}

	descriptorKey := getRouteRulePathDescriptor(ruleIdx)
	descriptorVal := getRouteRulePathDescriptor(ruleIdx)
	headerMatcher := &routev3.HeaderMatcher{
		Name: ":path",
		HeaderMatchSpecifier: &routev3.HeaderMatcher_StringMatch{
			StringMatch: buildXdsStringMatcher(pathMatch),
		},
	}
	expectMatch := pathMatch.Invert == nil || !*pathMatch.Invert
	action := &routev3.RateLimit_Action{
		ActionSpecifier: &routev3.RateLimit_Action_HeaderValueMatch_{
			HeaderValueMatch: &routev3.RateLimit_Action_HeaderValueMatch{
				DescriptorKey:   descriptorKey,
				DescriptorValue: descriptorVal,
				ExpectMatch: &wrapperspb.BoolValue{
					Value: expectMatch,
				},
				Headers: []*routev3.HeaderMatcher{headerMatcher},
			},
		},
	}
	// Add the action to the list of rate limit actions.
	*rlActions = append(*rlActions, action)
}

// To be able to rate limit each individual IP, we need to use a nested descriptors structure in the configuration
// of the rate limit server:
// * the outer layer is a masked_remote_address descriptor that catches all the source IPs inside a specified CIDR.
// * the inner layer is a remote_address descriptor that sets the limit for individual IP.
//
// An example of rate limit server configuration looks like this:
//
//	descriptors:
//	  - key: masked_remote_address //catch all the source IPs inside a CIDR
//	    value: 192.168.0.0/16
//	    descriptors:
//	      - key: remote_address //set limit for individual IP
//	        rate_limit:
//	          unit: second
//	          requests_per_unit: 100
//

// buildCIDRRateLimitActionAddressMatcher returns an AddressMatcher for the single CIDR range (address prefix + mask length).
func buildCIDRRateLimitActionAddressMatcher(addressPrefix string, maskLen uint32, invert bool) *matcherv3.AddressMatcher {
	return &matcherv3.AddressMatcher{
		Ranges: []*xdscorev3.CidrRange{
			{AddressPrefix: addressPrefix, PrefixLen: &wrapperspb.UInt32Value{Value: maskLen}},
		},
		InvertMatch: invert,
	}
}

// exactCIDRDescriptorValue builds the descriptor value for exact CIDR matches.
// When invert is enabled, the value is prefixed to indicate the source IP did not match the CIDR.
func exactCIDRDescriptorValue(cidr string, invert bool) string {
	if !invert {
		return cidr
	}
	return descriptorValueInvertPrefix + cidr
}

// buildExactCIDRMatchRateLimitAction returns a RemoteAddressMatch action for the masked/shared bucket (exact CIDR match).
func buildExactCIDRMatchRateLimitAction(cidrMatch *ir.CIDRMatch, descriptorKey string) *routev3.RateLimit_Action {
	return &routev3.RateLimit_Action{
		ActionSpecifier: &routev3.RateLimit_Action_RemoteAddressMatch_{
			RemoteAddressMatch: &routev3.RateLimit_Action_RemoteAddressMatch{
				DescriptorKey:   descriptorKey,
				DescriptorValue: exactCIDRDescriptorValue(cidrMatch.CIDR, cidrMatch.Invert),
				AddressMatcher:  buildCIDRRateLimitActionAddressMatcher(cidrMatch.AddressPrefix(), cidrMatch.MaskLen, cidrMatch.Invert),
			},
		},
	}
}

// buildDistinctCIDRMatchRateLimitAction returns a RemoteAddressMatch action for the per-IP bucket (distinct CIDR match).
func buildDistinctCIDRMatchRateLimitAction(cidrMatch *ir.CIDRMatch, descriptorKey string) *routev3.RateLimit_Action {
	return &routev3.RateLimit_Action{
		ActionSpecifier: &routev3.RateLimit_Action_RemoteAddressMatch_{
			RemoteAddressMatch: &routev3.RateLimit_Action_RemoteAddressMatch{
				DescriptorKey:   descriptorKey,
				DescriptorValue: downstreamRemoteAddressWithoutPortCelFormatter, // CEL formatter to get source IP
				AddressMatcher:  buildCIDRRateLimitActionAddressMatcher(cidrMatch.AddressPrefix(), cidrMatch.MaskLen, cidrMatch.Invert),
			},
		},
	}
}

// Please refer to [Rate Limit Service Descriptor list definition](https://github.com/envoyproxy/ratelimit#descriptor-list-definition) for details.
// If a CIDR match is specified, add RemoteAddressMatch (format specifier for masked or full address).
func buildCIDRMatchRateLimitActions(
	rlActions *[]*routev3.RateLimit_Action,
	cidrMatch *ir.CIDRMatch,
) {
	if cidrMatch == nil {
		return
	}
	*rlActions = append(*rlActions, buildExactCIDRMatchRateLimitAction(cidrMatch, descriptorKeyMaskedRemoteAddress))
	if cidrMatch.Distinct {
		*rlActions = append(*rlActions, buildDistinctCIDRMatchRateLimitAction(cidrMatch, descriptorKeyRemoteAddress))
	}
}

func buildQueryParamMatchRateLimitActions(
	rlActions *[]*routev3.RateLimit_Action,
	ruleIdx int,
	matchIdxOffset int,
	queryParamMatches []*ir.QueryParamMatch,
) {
	for mIdx, queryParam := range queryParamMatches {
		var action *routev3.RateLimit_Action

		if queryParam.Distinct {
			// For distinct matches, use QueryParameters action to match any value.
			// Each unique value will get its own rate limit bucket.
			descriptorKey := getRouteRuleDescriptor(ruleIdx, matchIdxOffset+mIdx)
			queryParamAction := &routev3.RateLimit_Action_QueryParameters{}
			queryParamAction.DescriptorKey = descriptorKey
			queryParamAction.QueryParameterName = queryParam.Name
			action = &routev3.RateLimit_Action{
				ActionSpecifier: &routev3.RateLimit_Action_QueryParameters_{
					QueryParameters: queryParamAction,
				},
			}
		} else {
			// For non-distinct matches (exact, regex, invert), use QueryParameterValueMatch
			// action to support advanced matching features like regex and invert.
			descriptorKey := getRouteRuleDescriptor(ruleIdx, matchIdxOffset+mIdx)
			descriptorVal := getRouteRuleDescriptor(ruleIdx, matchIdxOffset+mIdx)
			queryParamMatcher := &routev3.QueryParameterMatcher{
				Name: queryParam.Name,
				QueryParameterMatchSpecifier: &routev3.QueryParameterMatcher_StringMatch{
					StringMatch: buildXdsStringMatcher(&queryParam.StringMatch),
				},
			}
			expectMatch := queryParam.Invert == nil || !*queryParam.Invert
			action = &routev3.RateLimit_Action{
				ActionSpecifier: &routev3.RateLimit_Action_QueryParameterValueMatch_{
					QueryParameterValueMatch: &routev3.RateLimit_Action_QueryParameterValueMatch{
						DescriptorKey:   descriptorKey,
						DescriptorValue: descriptorVal,
						ExpectMatch: &wrapperspb.BoolValue{
							Value: expectMatch,
						},
						QueryParameters: []*routev3.QueryParameterMatcher{queryParamMatcher},
					},
				},
			}
		}
		*rlActions = append(*rlActions, action)
	}
}

func rateLimitCostToHitsAddend(c *ir.RateLimitCost) *routev3.RateLimit_HitsAddend {
	ret := &routev3.RateLimit_HitsAddend{}
	if c.Number != nil {
		ret.Number = &wrapperspb.UInt64Value{Value: *c.Number}
	}
	if c.Format != nil {
		ret.Format = *c.Format
	}
	ret.IsNegativeHits = c.Negative
	return ret
}

// buildRateLimitOverride builds an Envoy rate limit override that sources the limit value from
// per-request dynamic metadata. The referenced metadata value must be a struct containing
// "requests_per_unit" and "unit" properties.
func buildRateLimitOverride(md *ir.RateLimitValueMetadata) *routev3.RateLimit_Override {
	return &routev3.RateLimit_Override{
		OverrideSpecifier: &routev3.RateLimit_Override_DynamicMetadata_{
			DynamicMetadata: &routev3.RateLimit_Override_DynamicMetadata{
				MetadataKey: &metadatav3.MetadataKey{
					Key: md.Namespace,
					Path: []*metadatav3.MetadataKey_PathSegment{
						{Segment: &metadatav3.MetadataKey_PathSegment_Key{Key: md.Key}},
					},
				},
			},
		},
	}
}

// GetRateLimitServiceConfigStr returns the PB string for the rate limit service configuration.
func GetRateLimitServiceConfigStr(pbCfg *rlsconfv3.RateLimitConfig) (string, error) {
	var buf bytes.Buffer
	enc := goyaml.NewEncoder(&buf)
	enc.SetIndent(2)
	// Translate pb config to yaml
	yamlRoot := config.ConfigXdsProtoToYaml(pbCfg)
	rateLimitConfig := &struct {
		Name        string
		Domain      string
		Descriptors []config.YamlDescriptor
	}{
		Name:        pbCfg.Name,
		Domain:      yamlRoot.Domain,
		Descriptors: yamlRoot.Descriptors,
	}
	err := enc.Encode(rateLimitConfig)
	return buf.String(), err
}

// BuildRateLimitServiceConfig builds the rate limit service configurations based on
// https://github.com/envoyproxy/ratelimit#the-configuration-format
// It returns a list of unique configurations, one for each domain needed across all listeners.
// For shared rate limits, it ensures we only process each shared domain once to improve efficiency.
func BuildRateLimitServiceConfig(irListeners []*ir.HTTPListener) []*rlsconfv3.RateLimitConfig {
	// Map to store rate limit descriptors by domain name
	domainDesc := make(map[string][]*rlsconfv3.RateLimitDescriptor)

	// Process each listener
	for _, irListener := range irListeners {
		// Process each route in the listener
		for _, route := range irListener.Routes {
			// Skip routes without valid global rate limit configuration
			if !isValidGlobalRateLimit(route) {
				continue
			}

			// Build all descriptors for this route in a single pass to maintain consistent indices
			descriptors := buildRateLimitServiceDescriptors(route)

			// Skip if no descriptors were created
			if len(descriptors) == 0 {
				continue
			}

			// For each rule, add every sibling descriptor (Distinct default + overrides)
			// to the correct domain. getDomainRuleIndex stays keyed off the IR rule index.
			for rIdx, rule := range route.Traffic.RateLimit.Global.Rules {
				domain := irListener.Name
				if isRuleShared(rule) {
					domain = stripRuleIndexSuffix(rule.Name)
				}
				for _, descriptor := range descriptors[rIdx] {
					addRateLimitDescriptor(route, rule, descriptor, domain, domainDesc)
				}
			}
		}
	}

	// Convert domain descriptor map to list of rate limit configurations
	return createRateLimitConfigs(domainDesc)
}

// createRateLimitConfigs creates rate limit configs from the domain descriptor map
func createRateLimitConfigs(
	domainDescriptors map[string][]*rlsconfv3.RateLimitDescriptor,
) []*rlsconfv3.RateLimitConfig {
	var configs []*rlsconfv3.RateLimitConfig
	for domain, descriptors := range domainDescriptors {
		if len(descriptors) > 0 {
			configs = append(configs, &rlsconfv3.RateLimitConfig{
				Name:        domain,
				Domain:      domain,
				Descriptors: descriptors,
			})
		}
	}
	return configs
}

// Helper to recursively compare two RateLimitDescriptors for equality
func descriptorsEqual(a, b *rlsconfv3.RateLimitDescriptor) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Key != b.Key || a.Value != b.Value {
		return false
	}
	if len(a.Descriptors) != len(b.Descriptors) {
		return false
	}
	for i := range a.Descriptors {
		if !descriptorsEqual(a.Descriptors[i], b.Descriptors[i]) {
			return false
		}
	}
	return true
}

// addRateLimitDescriptor adds rate limit descriptors from a single rule to the domain descriptor map.
// Handles both shared and route-specific rate limits.
//
// An example of route descriptor looks like this:
// descriptors:
//   - key:   ${RouteDescriptor}
//     value: ${RouteDescriptor}
//     descriptors:
//   - key:   ${RouteRuleDescriptor}
//     value: ${RouteRuleDescriptor}
//   - ...
func addRateLimitDescriptor(
	route *ir.HTTPRoute,
	rule *ir.RateLimitRule,
	descriptor *rlsconfv3.RateLimitDescriptor,
	domain string,
	domainDescriptors map[string][]*rlsconfv3.RateLimitDescriptor,
) {
	if !isValidGlobalRateLimit(route) || descriptor == nil {
		return
	}

	var descriptorKey string
	if isRuleShared(rule) {
		descriptorKey = rule.Name
	} else {
		descriptorKey = getRouteDescriptor(route.Name)
	}

	// Find or create descriptor in domainDescriptors[domain]
	var descriptorRule *rlsconfv3.RateLimitDescriptor
	found := false
	for _, d := range domainDescriptors[domain] {
		if d.Key == descriptorKey {
			descriptorRule = d
			found = true
			break
		}
	}
	if !found {
		descriptorRule = &rlsconfv3.RateLimitDescriptor{Key: descriptorKey, Value: descriptorKey}
		domainDescriptors[domain] = append(domainDescriptors[domain], descriptorRule)
	}

	// Ensure no duplicate descriptors
	alreadyExists := false
	for _, existing := range descriptorRule.Descriptors {
		if descriptorsEqual(existing, descriptor) {
			alreadyExists = true
			break
		}
	}
	if !alreadyExists {
		descriptorRule.Descriptors = append(descriptorRule.Descriptors, descriptor)
	}
}

// Helper function to check if a specific rule is shared
func isRuleShared(rule *ir.RateLimitRule) bool {
	return rule != nil && rule.Shared != nil && *rule.Shared
}

// Helper function to check if a specific rule is in shadow mode
func isRuleShadowMode(rule *ir.RateLimitRule) bool {
	return rule != nil && rule.ShadowMode != nil && *rule.ShadowMode
}

// Helper function to map a global rule index to a domain-specific rule index
// This ensures that both shared and non-shared rules have indices starting from 0 in their own domains.
func getDomainRuleIndex(rules []*ir.RateLimitRule, globalRuleIdx int, ruleIsShared bool) int {
	if globalRuleIdx < 0 || globalRuleIdx >= len(rules) {
		return 0
	}

	// Count how many rules of the same "shared" status came before this one
	count := 0
	for i := 0; i < globalRuleIdx; i++ {
		// If we're looking for shared rules, count shared ones; otherwise count non-shared ones
		if (ruleIsShared && isRuleShared(rules[i])) || (!ruleIsShared && !isRuleShared(rules[i])) {
			count++
		}
	}
	return count
}

// buildRateLimitServiceDescriptors creates the rate limit service pb descriptors based on the global rate limit IR config.
// The return value is one slice of sibling descriptor heads per IR rule. A Distinct rule
// with overrides emits the default (unvalued) head plus one valued sibling per override.
func buildRateLimitServiceDescriptors(route *ir.HTTPRoute) [][]*rlsconfv3.RateLimitDescriptor {
	// Safely check that we have a GlobalRateLimit config
	if route == nil || route.Traffic == nil || route.Traffic.RateLimit == nil || route.Traffic.RateLimit.Global == nil {
		return nil
	}
	global := route.Traffic.RateLimit.Global

	pbDescriptors := make([][]*rlsconfv3.RateLimitDescriptor, 0, len(global.Rules))

	// The order in which matching descriptors are built is consistent with
	// the order in which ratelimit actions are built:
	//  1) Header Matches
	//  2) Method Match
	//  3) Path Match
	//  4) CIDR Match
	//  5) Query Parameters
	//  6) No Match

	for rIdx, rule := range global.Rules {
		rateLimitPolicy := buildRateLimitPolicy(rule.Limit)

		// We use a chain structure to describe the matching descriptors for one rule.
		var head, cur, distinct *rlsconfv3.RateLimitDescriptor

		// Calculate the domain-specific rule index (0-based for each domain)
		ruleIsShared := isRuleShared(rule)
		domainRuleIdx := getDomainRuleIndex(global.Rules, rIdx, ruleIsShared)

		// 1) Header Matches
		for mIdx, match := range rule.HeaderMatches {
			pbDesc := new(rlsconfv3.RateLimitDescriptor)
			pbDesc.ShadowMode = isRuleShadowMode(rule)
			// Distinct vs HeaderValueMatch
			if match.Distinct {
				// RequestHeader case
				pbDesc.Key = getRouteRuleDescriptor(domainRuleIdx, mIdx)
				distinct = pbDesc
			} else {
				// HeaderValueMatch case
				pbDesc.Key = getRouteRuleDescriptor(domainRuleIdx, mIdx)
				pbDesc.Value = getRouteRuleDescriptor(domainRuleIdx, mIdx)
			}

			if mIdx == 0 {
				head = pbDesc
			} else {
				cur.Descriptors = []*rlsconfv3.RateLimitDescriptor{pbDesc}
			}
			cur = pbDesc

			// Do not add the RateLimitPolicy to the last header match descriptor yet,
			// as it is also possible that Method/Path/CIDR match descriptor also exist.
		}

		// 2) Method Match
		if len(rule.MethodMatches) > 0 {
			pbDesc := new(rlsconfv3.RateLimitDescriptor)
			pbDesc.ShadowMode = isRuleShadowMode(rule)
			pbDesc.Key = getRouteRuleMethodDescriptor(domainRuleIdx)
			pbDesc.Value = getRouteRuleMethodDescriptor(domainRuleIdx)

			if cur != nil {
				// The header match descriptor chain exist, add current
				// descriptor to the chain.
				cur.Descriptors = []*rlsconfv3.RateLimitDescriptor{pbDesc}
			} else {
				head = pbDesc
			}
			cur = pbDesc

			// Do not add the RateLimitPolicy to method match descriptor yet,
			// as it is also possible that Path/CIDR match descriptor also exist.
		}

		// 3) Path Match
		if rule.PathMatch != nil {
			pbDesc := new(rlsconfv3.RateLimitDescriptor)
			pbDesc.ShadowMode = isRuleShadowMode(rule)
			pbDesc.Key = getRouteRulePathDescriptor(domainRuleIdx)
			pbDesc.Value = getRouteRulePathDescriptor(domainRuleIdx)

			if cur != nil {
				// The header/method match descriptor chain exist, add current
				// descriptor to the chain.
				cur.Descriptors = []*rlsconfv3.RateLimitDescriptor{pbDesc}
			} else {
				head = pbDesc
			}
			cur = pbDesc

			// Do not add the RateLimitPolicy to path match descriptor yet,
			// as it is also possible that CIDR match descriptor also exist.
		}

		// EG supports two kinds of rate limit descriptors for the source IP: exact and distinct.
		// * exact means that all IP Addresses within the specified Source IP CIDR share the same rate limit bucket.
		// * distinct means that each IP Address within the specified Source IP CIDR has its own rate limit bucket.
		//
		// To be able to rate limit each individual IP, we need to use a nested descriptors structure in the configuration
		// of the rate limit server:
		// * the outer layer is a masked_remote_address descriptor that catches all the source IPs inside a specified CIDR.
		// * the inner layer is a remote_address descriptor that sets the limit for individual IP.
		//
		// An example of rate limit server configuration looks like this:
		//
		//  descriptors:
		//    - key: masked_remote_address //catch all the source IPs inside a CIDR
		//      value: 192.168.0.0/16
		//      descriptors:
		//        - key: remote_address //set limit for individual IP
		//          rate_limit:
		//            unit: second
		//            requests_per_unit: 100
		//
		// Please refer to [Rate Limit Service Descriptor list definition](https://github.com/envoyproxy/ratelimit#descriptor-list-definition) for details.
		// 4) CIDR Match
		if rule.CIDRMatch != nil {
			// MaskedRemoteAddress case.
			pbDesc := new(rlsconfv3.RateLimitDescriptor)
			pbDesc.ShadowMode = isRuleShadowMode(rule)
			pbDesc.Key = descriptorKeyMaskedRemoteAddress
			pbDesc.Value = exactCIDRDescriptorValue(rule.CIDRMatch.CIDR, rule.CIDRMatch.Invert)

			if cur != nil {
				// The header/method/path match descriptor chain exist, add current
				// descriptor to the chain.
				cur.Descriptors = []*rlsconfv3.RateLimitDescriptor{pbDesc}
			} else {
				head = pbDesc
			}
			cur = pbDesc

			if rule.CIDRMatch.Distinct {
				pbDesc := new(rlsconfv3.RateLimitDescriptor)
				pbDesc.ShadowMode = isRuleShadowMode(rule)
				pbDesc.Key = descriptorKeyRemoteAddress
				cur.Descriptors = []*rlsconfv3.RateLimitDescriptor{pbDesc}
				cur = pbDesc
				distinct = pbDesc
			}
		}

		// 5) Query Parameters
		// Use header match count as offset to continue match index sequence
		queryParamOffset := len(rule.HeaderMatches)
		for mIdx, queryParam := range rule.QueryParamMatches {
			pbDesc := new(rlsconfv3.RateLimitDescriptor)
			pbDesc.ShadowMode = isRuleShadowMode(rule)
			// Use the same descriptor key pattern as header matches for consistency.
			// For distinct matches, only set the key; for non-distinct, set both key and value.
			if queryParam.Distinct {
				pbDesc.Key = getRouteRuleDescriptor(domainRuleIdx, queryParamOffset+mIdx)
				distinct = pbDesc
			} else {
				pbDesc.Key = getRouteRuleDescriptor(domainRuleIdx, queryParamOffset+mIdx)
				pbDesc.Value = getRouteRuleDescriptor(domainRuleIdx, queryParamOffset+mIdx)
			}

			if cur != nil {
				// The header/method/path or cidr match descriptor chain exists, add current
				// descriptor to the chain.
				cur.Descriptors = []*rlsconfv3.RateLimitDescriptor{pbDesc}
			} else {
				head = pbDesc
			}
			cur = pbDesc
		}

		// Case when both header/method/path and cidr match are not set and the ratelimit
		// will be applied to all traffic.
		// 6) No Match (apply to all traffic)
		if !rule.IsMatchSet() {
			pbDesc := new(rlsconfv3.RateLimitDescriptor)
			pbDesc.ShadowMode = isRuleShadowMode(rule)
			pbDesc.Key = getRouteRuleDescriptor(domainRuleIdx, -1)
			pbDesc.Value = getRouteRuleDescriptor(domainRuleIdx, -1)
			head = pbDesc
			cur = head
		}

		// Finalize rate-limit policy on the last descriptor in the chain
		cur.RateLimit = rateLimitPolicy
		pbDescriptors = append(pbDescriptors, attachOverrideSiblings(head, distinct, rule))
	}

	return pbDescriptors
}

func buildRateLimitPolicy(limit ir.RateLimitValue) *rlsconfv3.RateLimitPolicy {
	return &rlsconfv3.RateLimitPolicy{
		RequestsPerUnit: limit.Requests,
		Unit: rlsconfv3.RateLimitUnit(
			rlsconfv3.RateLimitUnit_value[strings.ToUpper(string(limit.Unit))]),
	}
}

// attachOverrideSiblings returns the default descriptor head plus valued Distinct
// siblings. When method/path (or anything else) follows Distinct, each sibling
// clones that suffix and hangs the override limit on the cloned leaf. Putting
// the limit on the Distinct node itself would leave leftover request descriptors
// unmatched and the VIP unlimited.
func attachOverrideSiblings(head, distinct *rlsconfv3.RateLimitDescriptor, rule *ir.RateLimitRule) []*rlsconfv3.RateLimitDescriptor {
	if head == nil {
		return nil
	}
	if len(rule.Overrides) == 0 || distinct == nil {
		return []*rlsconfv3.RateLimitDescriptor{head}
	}

	overrides := make([]*rlsconfv3.RateLimitDescriptor, 0, len(rule.Overrides))
	for i := range rule.Overrides {
		override := rule.Overrides[i]
		sibling := &rlsconfv3.RateLimitDescriptor{
			Key:        distinct.Key,
			Value:      override.Value,
			ShadowMode: isRuleShadowMode(rule),
		}
		if len(distinct.Descriptors) == 0 {
			sibling.RateLimit = buildRateLimitPolicy(override.Limit)
		} else {
			sibling.Descriptors = cloneDescriptorBranch(distinct.Descriptors)
			applyLimitToLeaf(sibling, buildRateLimitPolicy(override.Limit))
		}
		overrides = append(overrides, sibling)
	}

	if distinct == head {
		return append([]*rlsconfv3.RateLimitDescriptor{head}, overrides...)
	}

	if parent := findDescriptorParent(head, distinct); parent != nil {
		parent.Descriptors = append(parent.Descriptors, overrides...)
	}
	return []*rlsconfv3.RateLimitDescriptor{head}
}

func cloneDescriptorBranch(in []*rlsconfv3.RateLimitDescriptor) []*rlsconfv3.RateLimitDescriptor {
	if len(in) == 0 {
		return nil
	}
	out := make([]*rlsconfv3.RateLimitDescriptor, len(in))
	for i, d := range in {
		if d == nil {
			continue
		}
		// Copy identity and shadow flags only. The default branch already owns
		// the default RateLimit on its leaf; the clone gets the override limit.
		c := &rlsconfv3.RateLimitDescriptor{
			Key:        d.Key,
			Value:      d.Value,
			ShadowMode: d.ShadowMode,
		}
		c.Descriptors = cloneDescriptorBranch(d.Descriptors)
		out[i] = c
	}
	return out
}

func applyLimitToLeaf(n *rlsconfv3.RateLimitDescriptor, limit *rlsconfv3.RateLimitPolicy) {
	if n == nil {
		return
	}
	if len(n.Descriptors) == 0 {
		n.RateLimit = limit
		return
	}
	applyLimitToLeaf(n.Descriptors[len(n.Descriptors)-1], limit)
}

func findDescriptorParent(head, target *rlsconfv3.RateLimitDescriptor) *rlsconfv3.RateLimitDescriptor {
	if head == nil || target == nil {
		return nil
	}
	for _, child := range head.Descriptors {
		if child == target {
			return head
		}
		if parent := findDescriptorParent(child, target); parent != nil {
			return parent
		}
	}
	return nil
}

func getRouteRuleDescriptor(ruleIndex, matchIndex int) string {
	return "rule-" + strconv.Itoa(ruleIndex) + "-match-" + strconv.Itoa(matchIndex)
}

func getRouteRuleMethodDescriptor(ruleIndex int) string {
	return "rule-" + strconv.Itoa(ruleIndex) + "-method"
}

func getRouteRulePathDescriptor(ruleIndex int) string {
	return "rule-" + strconv.Itoa(ruleIndex) + "-path"
}

func getRouteRuleMaskedRemoteAddressDescriptor(ruleIndex int) string {
	return "rule-" + strconv.Itoa(ruleIndex) + "-masked-remote-address"
}

func getRouteRuleRemoteAddressDescriptor(ruleIndex int) string {
	return "rule-" + strconv.Itoa(ruleIndex) + "-remote-address"
}

func getRouteDescriptor(routeName string) string {
	return routeName
}

func getRateLimitServiceClusterName() string {
	return "ratelimit_cluster"
}

func (t *Translator) getRateLimitServiceGrpcHostPort() (string, uint32) {
	u, err := url.Parse(t.GlobalRateLimit.ServiceURL)
	if err != nil {
		panic(err)
	}
	p, err := strconv.ParseUint(u.Port(), 10, 32)
	if err != nil {
		panic(err)
	}
	return u.Hostname(), uint32(p)
}

// Helper to strip /rule/<index> from a rule name in order to use shared http filter
func stripRuleIndexSuffix(name string) string {
	if i := strings.LastIndex(name, "/rule/"); i != -1 {
		return name[:i]
	}
	return strings.Replace(name, "/", "-", 1)
}

// Helper to check if a route has a valid global rate limit config
func isValidGlobalRateLimit(route *ir.HTTPRoute) bool {
	return route != nil &&
		route.Traffic != nil &&
		route.Traffic.RateLimit != nil &&
		route.Traffic.RateLimit.Global != nil
}
