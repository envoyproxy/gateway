// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"k8s.io/utils/ptr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/http"
)

type FiltersTranslator interface {
	HTTPFiltersTranslator
}

var _ FiltersTranslator = (*Translator)(nil)

type HTTPFiltersTranslator interface {
	processURLRewriteFilter(rewrite *gwapiv1.HTTPURLRewriteFilter, filterContext *HTTPFiltersContext) status.Error
	processRedirectFilter(redirect *gwapiv1.HTTPRequestRedirectFilter, filterContext *HTTPFiltersContext) status.Error
	processRequestHeaderModifierFilter(headerModifier *gwapiv1.HTTPHeaderFilter, filterContext *HTTPFiltersContext) status.Error
	processResponseHeaderModifierFilter(headerModifier *gwapiv1.HTTPHeaderFilter, filterContext *HTTPFiltersContext) status.Error
	processRequestMirrorFilter(filterIdx int, mirror *gwapiv1.HTTPRequestMirrorFilter, filterContext *HTTPFiltersContext, resources *resource.Resources, xdsIR resource.XdsIRMap) status.Error
	processUnsupportedHTTPFilter(filterType string, filterContext *HTTPFiltersContext) status.Error
}

// HTTPFiltersContext is the context of http filters processing.
type HTTPFiltersContext struct {
	*HTTPFilterIR

	ParentRef *RouteParentContext
	Route     RouteContext
	RuleIdx   int

	// Redirect rules collect match constraints before validating their actions.
	redirectMatchesCollected bool
}

// HTTPFilterIR contains the ir processing results.
type HTTPFilterIR struct {
	DirectResponse      *ir.CustomResponse
	RedirectResponse    *ir.Redirect
	CredentialInjection *ir.CredentialInjection
	GRPCJSONTranscoder  *ir.GRPCJSONTranscoder

	URLRewrite *ir.URLRewrite

	AddRequestHeaders    []ir.AddHeader
	RemoveRequestHeaders []string

	AddResponseHeaders    []ir.AddHeader
	RemoveResponseHeaders []string

	Mirrors []*ir.MirrorPolicy

	CORS *ir.CORS

	ExtensionRefs []*ir.UnstructuredRef

	// Matches holds matchers defined on HTTPRouteFilters that must be ANDed with HTTPRouteRule.Matches.
	Matches []egv1a1.HTTPRouteMatchFilter

	// BackendPriority is the locality priority set by an HTTPRouteFilter's backendPriority.
	// It is only valid on a backendRef's filters.
	BackendPriority *uint32

	// RequestMirrorModifier holds the request mirror modifier defined on an attached HTTPRouteFilter.
	RequestMirrorModifier *egv1a1.RequestMirrorHostnameModifier
}

// Header value pattern according to RFC 7230
var HeaderValueRegexp = regexp.MustCompile(`^[!-~]+([\t ]?[!-~]+)*$`)

const (
	requestMirrorDirectResponseConflictMsg      = "RequestMirror filter cannot be used when the rule also configures a DirectResponse filter"
	requestMirrorRedirectConflictMsg            = "RequestMirror filter cannot be used when the rule also configures a RequestRedirect filter"
	grpcJSONTranscoderConflictMsg               = "%s cannot be used when the rule also configures a grpcJSONTranscoder filter"
	grpcJSONTranscoderDirectResponseConflictMsg = "DirectResponse filter cannot be used when the rule also configures a grpcJSONTranscoder filter"
	grpcDirectResponse2xxMsg                    = "DirectResponse with a 2xx status code is not supported for GRPCRoute: a 2xx status maps to the gRPC OK status, but a direct response cannot carry a gRPC response message, so the client would receive an invalid response. Use a non-2xx status code to deny or block the request instead"
	backendPriorityRuleLevelMsg                 = "backendPriority HTTPRouteFilter can only be referenced from a backendRef's filters, not from a route rule's filters"
	multipleBackendPrioritiesMsg                = "cannot configure multiple backendPriority filters for a single backendRef"
)

// validateRuleLevelFilters rejects filters that are only valid on a backendRef's filters
// but were referenced from a route rule's filters.
func validateRuleLevelFilters(resources *resource.Resources, ns string, extRefs ...*gwapiv1.LocalObjectReference) status.Error {
	if hasBackendPriorityFilter(resources, ns, extRefs...) {
		return status.NewRouteStatusError(
			errors.New(backendPriorityRuleLevelMsg),
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted)
	}
	return nil
}

// hasBackendPriorityFilter reports whether any of extRefs resolves to an HTTPRouteFilter in
// namespace ns that sets backendPriority.
func hasBackendPriorityFilter(resources *resource.Resources, ns string, extRefs ...*gwapiv1.LocalObjectReference) bool {
	for _, extRef := range extRefs {
		if extRef == nil ||
			string(extRef.Group) != egv1a1.GroupVersion.Group ||
			string(extRef.Kind) != egv1a1.KindHTTPRouteFilter {
			continue
		}
		for _, hrf := range resources.HTTPRouteFilters {
			if hrf.Namespace == ns && hrf.Name == string(extRef.Name) && hrf.Spec.BackendPriority != nil {
				return true
			}
		}
	}
	return false
}

// ProcessHTTPFilters translates gateway api http filters to IRs.
func (t *Translator) ProcessHTTPFilters(
	parentRef *RouteParentContext,
	route RouteContext,
	filters []gwapiv1.HTTPRouteFilter,
	ruleIdx int,
	resources *resource.Resources,
	xdsIR resource.XdsIRMap,
) (*HTTPFiltersContext, []status.Error) {
	httpFiltersContext := &HTTPFiltersContext{
		ParentRef:    parentRef,
		Route:        route,
		RuleIdx:      ruleIdx,
		HTTPFilterIR: &HTTPFilterIR{},
	}
	var errs status.TypedErrorCollector
	// Resolve redirect extensions before processing filters so composition and
	// conflict detection do not depend on filter order (including direct responses
	// which otherwise stop filter processing early).
	redirectPath, err := processRedirectExtension(filters, route, resources)
	if redirectPath != nil || err != nil {
		// Keep recovery and match collection scoped to the new redirect extension.
		// Existing filters retain their short-circuit behavior.
		httpFiltersContext.redirectMatchesCollected = true
		for _, filter := range filters {
			if filter.Type == gwapiv1.HTTPRouteFilterExtensionRef {
				errs.Add(collectExtensionRefMatches(filter.ExtensionRef, httpFiltersContext, resources))
			}
		}
	}
	if err != nil {
		errs.Add(err)
		for _, filter := range filters {
			if err := ValidateHTTPRouteFilter(&filter, t.ExtensionGroupKinds...); err != nil {
				errs.Add(t.processInvalidHTTPFilter(string(filter.Type), &HTTPFiltersContext{HTTPFilterIR: &HTTPFilterIR{}}, err))
				continue
			}
			switch filter.Type {
			case gwapiv1.HTTPRouteFilterExtensionRef:
				errs.Add(t.validateExtensionRefHTTPFilter(filter.ExtensionRef, httpFiltersContext, resources))
			case gwapiv1.HTTPRouteFilterRequestMirror:
				errs.Add(t.validateRequestMirrorFilter(filter.RequestMirror, route, resources))
			}
		}
		return httpFiltersContext, errs.GetAllErrors()
	}
	for i := range filters {
		filter := filters[i]
		// Preserve existing filter processing unless this is a regex redirect rule.
		if httpFiltersContext.DirectResponse != nil && redirectPath == nil {
			break
		}
		if err := ValidateHTTPRouteFilter(&filter, t.ExtensionGroupKinds...); err != nil {
			errs.Add(t.processInvalidHTTPFilter(string(filter.Type), httpFiltersContext, err))
			continue
		}
		if httpFiltersContext.DirectResponse != nil {
			// Stop applying actions, but do not hide references in later filters.
			var err status.Error
			switch filter.Type {
			case gwapiv1.HTTPRouteFilterExtensionRef:
				err = t.validateExtensionRefHTTPFilter(filter.ExtensionRef, httpFiltersContext, resources)
			case gwapiv1.HTTPRouteFilterRequestMirror:
				err = t.validateRequestMirrorFilter(filter.RequestMirror, route, resources)
			}
			if err != nil {
				errs.Add(err)
				httpFiltersContext.DirectResponse = &ir.CustomResponse{StatusCode: new(uint32(500))}
			}
			continue
		}

		switch filter.Type {
		case gwapiv1.HTTPRouteFilterURLRewrite:
			if err := t.processURLRewriteFilter(filter.URLRewrite, httpFiltersContext); err != nil {
				errs.Add(err)
			}
		case gwapiv1.HTTPRouteFilterRequestRedirect:
			if err := t.processRedirectFilter(filter.RequestRedirect, httpFiltersContext); err != nil {
				errs.Add(err)
			}
		case gwapiv1.HTTPRouteFilterRequestHeaderModifier:
			err := t.processRequestHeaderModifierFilter(filter.RequestHeaderModifier, httpFiltersContext)
			if err != nil {
				errs.Add(err)
			}
		case gwapiv1.HTTPRouteFilterResponseHeaderModifier:
			if err := t.processResponseHeaderModifierFilter(filter.ResponseHeaderModifier, httpFiltersContext); err != nil {
				errs.Add(err)
			}
		case gwapiv1.HTTPRouteFilterRequestMirror:
			if err := t.processRequestMirrorFilter(i, filter.RequestMirror, httpFiltersContext, resources, xdsIR); err != nil {
				errs.Add(err)
			}
		case gwapiv1.HTTPRouteFilterCORS:
			t.processCORSFilter(filter.CORS, httpFiltersContext)
		case gwapiv1.HTTPRouteFilterExtensionRef:
			if err := t.processExtensionRefHTTPFilter(filter.ExtensionRef, httpFiltersContext, resources, xdsIR); err != nil {
				errs.Add(err)
			}
		default:
			errs.Add(t.processUnsupportedHTTPFilter(string(filter.Type), httpFiltersContext))
		}
	}

	if redirectPath != nil {
		if httpFiltersContext.RedirectResponse == nil {
			if len(errs.GetAllErrors()) == 0 {
				httpFiltersContext.RedirectResponse = &ir.Redirect{StatusCode: new(int32(302))}
			}
		} else if httpFiltersContext.RedirectResponse.StatusCode == nil {
			httpFiltersContext.RedirectResponse.StatusCode = new(int32(302))
		}
		if httpFiltersContext.RedirectResponse != nil {
			httpFiltersContext.RedirectResponse.Path = &ir.ExtendedHTTPPathModifier{
				RegexMatchReplace: redirectPath,
			}
		}
	}

	// Check for conflicts between RequestMirror and DirectResponse or RequestRedirect filters
	if httpFiltersContext.DirectResponse != nil && len(httpFiltersContext.Mirrors) > 0 {
		// Clear the DirectResponse to prevent it from being configured in the IR
		httpFiltersContext.DirectResponse = nil
		httpFiltersContext.Mirrors = nil

		errs.Add(status.NewRouteStatusError(
			errors.New(requestMirrorDirectResponseConflictMsg),
			gwapiv1.RouteReasonIncompatibleFilters,
		).WithType(gwapiv1.RouteConditionAccepted))
	}
	if httpFiltersContext.RedirectResponse != nil && len(httpFiltersContext.Mirrors) > 0 {
		// Clear the RedirectResponse to prevent it from being configured in the IR
		httpFiltersContext.RedirectResponse = nil
		httpFiltersContext.Mirrors = nil

		errs.Add(status.NewRouteStatusError(
			errors.New(requestMirrorRedirectConflictMsg),
			gwapiv1.RouteReasonIncompatibleFilters,
		).WithType(gwapiv1.RouteConditionAccepted))
	}
	// The transcoder changes the path to the gRPC method before the router, so the filters
	// that use the path, like a redirect or a path rewrite, would not work as expected.
	if httpFiltersContext.GRPCJSONTranscoder != nil {
		// The mirrored request is also transcoded.
		for _, mirror := range httpFiltersContext.Mirrors {
			for _, ds := range mirror.Destination.Settings {
				if err := useGRPCUpstream(ds); err != nil {
					errs.Add(err)
				}
			}
		}

		var conflict string
		switch rw := httpFiltersContext.URLRewrite; {
		case httpFiltersContext.RedirectResponse != nil:
			conflict = "RequestRedirect"
		case rw != nil && rw.Path != nil:
			conflict = "URLRewrite with a path modifier"
		case rw != nil && rw.Host != nil && rw.Host.PathRegex != nil:
			conflict = "URLRewrite with a PathRegex hostname"
		}
		switch {
		case conflict != "":
			errs.Add(status.NewRouteStatusError(
				fmt.Errorf(grpcJSONTranscoderConflictMsg, conflict),
				gwapiv1.RouteReasonIncompatibleFilters,
			).WithType(gwapiv1.RouteConditionAccepted))
		// The transcoder is not enabled for a direct response.
		// Note: an invalid filter also sets a DirectResponse, so only check it if there is no error.
		case httpFiltersContext.DirectResponse != nil && errs.Empty():
			errs.Add(status.NewRouteStatusError(
				errors.New(grpcJSONTranscoderDirectResponseConflictMsg),
				gwapiv1.RouteReasonIncompatibleFilters,
			).WithType(gwapiv1.RouteConditionAccepted))
		}
	}

	if httpFiltersContext.RequestMirrorModifier != nil && len(httpFiltersContext.Mirrors) > 0 {
		if err := t.applyRequestMirrorModifier(httpFiltersContext); err != nil {
			errs.Add(err)
		}
	}

	return httpFiltersContext, errs.GetAllErrors()
}

// ProcessGRPCFilters translates gateway api grpc filters to IRs.
func (t *Translator) ProcessGRPCFilters(
	parentRef *RouteParentContext,
	route RouteContext,
	filters []gwapiv1.GRPCRouteFilter,
	resources *resource.Resources,
	xdsIR resource.XdsIRMap,
) (*HTTPFiltersContext, []status.Error) {
	httpFiltersContext := &HTTPFiltersContext{
		ParentRef: parentRef,
		Route:     route,

		HTTPFilterIR: &HTTPFilterIR{},
	}

	var errs status.TypedErrorCollector
	// Reject redirect extensions before processing actions: a direct response
	// must not hide an unsupported GRPCRoute attachment.
	for _, filter := range filters {
		ref := filter.ExtensionRef
		if filter.Type != gwapiv1.GRPCRouteFilterExtensionRef || ref == nil ||
			string(ref.Group) != egv1a1.GroupName || string(ref.Kind) != egv1a1.KindHTTPRouteFilter {
			continue
		}
		for _, hrf := range resources.HTTPRouteFilters {
			if hrf.Namespace == route.GetNamespace() && hrf.Name == string(ref.Name) && hrf.Spec.Redirect != nil {
				for _, filter := range filters {
					if filter.Type == gwapiv1.GRPCRouteFilterExtensionRef {
						errs.Add(collectExtensionRefMatches(filter.ExtensionRef, httpFiltersContext, resources))
					}
				}
				errs.Add(status.NewRouteStatusError(
					errors.New("HTTPRouteFilter redirect is only supported on HTTPRoute rules"),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted))
				for _, filter := range filters {
					if err := ValidateGRPCRouteFilter(&filter, t.ExtensionGroupKinds...); err != nil {
						errs.Add(t.processInvalidHTTPFilter(string(filter.Type), &HTTPFiltersContext{HTTPFilterIR: &HTTPFilterIR{}}, err))
						continue
					}
					switch filter.Type {
					case gwapiv1.GRPCRouteFilterExtensionRef:
						errs.Add(t.validateExtensionRefHTTPFilter(filter.ExtensionRef, httpFiltersContext, resources))
					case gwapiv1.GRPCRouteFilterRequestMirror:
						errs.Add(t.validateRequestMirrorFilter(filter.RequestMirror, route, resources))
					}
				}
				return httpFiltersContext, errs.GetAllErrors()
			}
		}
	}

	for i := range filters {
		filter := filters[i]
		// If an invalid filter type has been configured then skip processing any more filters
		if httpFiltersContext.DirectResponse != nil {
			break
		}
		if err := ValidateGRPCRouteFilter(&filter, t.ExtensionGroupKinds...); err != nil {
			errs.Add(t.processInvalidHTTPFilter(string(filter.Type), httpFiltersContext, err))
			continue
		}

		switch filter.Type {
		case gwapiv1.GRPCRouteFilterRequestHeaderModifier:
			if err := t.processRequestHeaderModifierFilter(filter.RequestHeaderModifier, httpFiltersContext); err != nil {
				errs.Add(err)
			}
		case gwapiv1.GRPCRouteFilterResponseHeaderModifier:
			if err := t.processResponseHeaderModifierFilter(filter.ResponseHeaderModifier, httpFiltersContext); err != nil {
				errs.Add(err)
			}
		case gwapiv1.GRPCRouteFilterRequestMirror:
			if err := t.processRequestMirrorFilter(i, filter.RequestMirror, httpFiltersContext, resources, xdsIR); err != nil {
				errs.Add(err)
			}
		case gwapiv1.GRPCRouteFilterExtensionRef:
			if err := t.processExtensionRefHTTPFilter(filter.ExtensionRef, httpFiltersContext, resources, xdsIR); err != nil {
				errs.Add(err)
			}
		default:
			errs.Add(t.processUnsupportedHTTPFilter(string(filter.Type), httpFiltersContext))
		}
	}

	if httpFiltersContext.DirectResponse != nil && len(httpFiltersContext.Mirrors) > 0 {
		httpFiltersContext.DirectResponse = nil
		httpFiltersContext.Mirrors = nil

		errs.Add(status.NewRouteStatusError(
			errors.New(requestMirrorDirectResponseConflictMsg),
			gwapiv1.RouteReasonIncompatibleFilters,
		).WithType(gwapiv1.RouteConditionAccepted))
	}

	// A 2xx direct response is meaningless for gRPC: gRPC signals success via a
	// grpc-status trailer plus a response message, which a direct response cannot
	// produce. Envoy maps the status to gRPC OK and emits a trailers-only reply with
	// no message, which unary clients treat as an invalid response. Only non-2xx
	// (deny/error) direct responses are supported for GRPCRoute.
	if dr := httpFiltersContext.DirectResponse; dr != nil && dr.StatusCode != nil &&
		*dr.StatusCode >= 200 && *dr.StatusCode < 300 {
		httpFiltersContext.DirectResponse = nil

		errs.Add(status.NewRouteStatusError(
			errors.New(grpcDirectResponse2xxMsg),
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted))
	}

	if httpFiltersContext.RequestMirrorModifier != nil && len(httpFiltersContext.Mirrors) > 0 {
		if err := t.applyRequestMirrorModifier(httpFiltersContext); err != nil {
			errs.Add(err)
		}
	}

	return httpFiltersContext, errs.GetAllErrors()
}

// Checks if the context and the rewrite both contain a core gw-api HTTP URL rewrite
func hasMultipleCoreRewrites(rewrite *gwapiv1.HTTPURLRewriteFilter, contextRewrite *ir.URLRewrite) bool {
	contextHasCoreRewrites := contextRewrite.Path != nil && (contextRewrite.Path.FullReplace != nil ||
		contextRewrite.Path.PrefixMatchReplace != nil) || (contextRewrite.Host != nil && contextRewrite.Host.Name != nil)
	rewriteHasCoreRewrites := rewrite.Hostname != nil || rewrite.Path != nil
	return contextHasCoreRewrites && rewriteHasCoreRewrites
}

// Checks if the context and the rewrite both contain a envoy-gateway extended HTTP URL rewrite
func hasMultipleExtensionRewrites(rewrite *egv1a1.HTTPURLRewriteFilter, contextRewrite *ir.URLRewrite) bool {
	contextHasExtensionRewrites := (contextRewrite.Path != nil && contextRewrite.Path.RegexMatchReplace != nil) ||
		(contextRewrite.Host != nil && (contextRewrite.Host.Header != nil || contextRewrite.Host.Backend != nil ||
			contextRewrite.Host.PathRegex != nil))

	return contextHasExtensionRewrites && (rewrite.Hostname != nil || rewrite.Path != nil)
}

// Checks if the context and the gw-api core rewrite both contain an HTTP URL rewrite that creates a conflict (e.g. both rewrite path)
func hasConflictingCoreAndExtensionRewrites(rewrite *gwapiv1.HTTPURLRewriteFilter, contextRewrite *ir.URLRewrite) bool {
	contextHasExtensionPathRewrites := contextRewrite.Path != nil && contextRewrite.Path.RegexMatchReplace != nil
	contextHasExtensionHostRewrites := contextRewrite.Host != nil && (contextRewrite.Host.Header != nil ||
		contextRewrite.Host.Backend != nil || contextRewrite.Host.PathRegex != nil)
	return (rewrite.Hostname != nil && contextHasExtensionHostRewrites) || (rewrite.Path != nil && contextHasExtensionPathRewrites)
}

// Checks if the context and the envoy-gateway extended rewrite both contain an HTTP URL rewrite that creates a conflict (e.g. both rewrite path)
func hasConflictingExtensionAndCoreRewrites(rewrite *egv1a1.HTTPURLRewriteFilter, contextRewrite *ir.URLRewrite) bool {
	contextHasCorePathRewrites := contextRewrite.Path != nil && (contextRewrite.Path.FullReplace != nil ||
		contextRewrite.Path.PrefixMatchReplace != nil)
	contextHasCoreHostnameRewrites := contextRewrite.Host != nil && contextRewrite.Host.Name != nil

	return (rewrite.Hostname != nil && contextHasCoreHostnameRewrites) || (rewrite.Path != nil && contextHasCorePathRewrites)
}

func (t *Translator) processURLRewriteFilter(
	rewrite *gwapiv1.HTTPURLRewriteFilter,
	filterContext *HTTPFiltersContext,
) status.Error {
	if filterContext.URLRewrite != nil {
		if hasMultipleCoreRewrites(rewrite, filterContext.URLRewrite) ||
			hasConflictingCoreAndExtensionRewrites(rewrite, filterContext.URLRewrite) {
			return status.NewRouteStatusError(
				errors.New("cannot configure multiple urlRewrite filters for a single HTTPRouteRule"),
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
	}

	if rewrite == nil {
		return nil
	}

	if rewrite.Hostname != nil {
		if err := t.validateHostname(string(*rewrite.Hostname)); err != nil {
			return status.NewRouteStatusError(
				err,
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
		redirectHost := string(*rewrite.Hostname)
		if filterContext.URLRewrite == nil {
			filterContext.URLRewrite = &ir.URLRewrite{
				Host: &ir.HTTPHostModifier{
					Name: &redirectHost,
				},
			}
		} else if filterContext.URLRewrite.Host == nil {
			filterContext.URLRewrite.Host = &ir.HTTPHostModifier{
				Name: &redirectHost,
			}
		}
	}

	if rewrite.Path != nil {
		var pathModifier *ir.ExtendedHTTPPathModifier

		switch rewrite.Path.Type {
		case gwapiv1.FullPathHTTPPathModifier:
			if rewrite.Path.ReplacePrefixMatch != nil {
				return status.NewRouteStatusError(
					errors.New("ReplacePrefixMatch cannot be set when rewrite path type is \"ReplaceFullPath\""),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted)
			}
			if rewrite.Path.ReplaceFullPath == nil {
				return status.NewRouteStatusError(
					errors.New("ReplaceFullPath must be set when rewrite path type is \"ReplaceFullPath\""),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted)
			}
			if rewrite.Path.ReplaceFullPath != nil {
				pathModifier = &ir.ExtendedHTTPPathModifier{
					HTTPPathModifier: ir.HTTPPathModifier{
						FullReplace: rewrite.Path.ReplaceFullPath,
					},
				}
			}
		case gwapiv1.PrefixMatchHTTPPathModifier:
			if rewrite.Path.ReplaceFullPath != nil {
				return status.NewRouteStatusError(
					errors.New("ReplaceFullPath cannot be set when rewrite path type is \"ReplacePrefixMatch\""),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted)
			}
			if rewrite.Path.ReplacePrefixMatch == nil {
				return status.NewRouteStatusError(
					errors.New("ReplacePrefixMatch must be set when rewrite path type is \"ReplacePrefixMatch\""),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted)
			}
			if rewrite.Path.ReplacePrefixMatch != nil {
				pathModifier = &ir.ExtendedHTTPPathModifier{
					HTTPPathModifier: ir.HTTPPathModifier{
						PrefixMatchReplace: rewrite.Path.ReplacePrefixMatch,
					},
				}
			}
		default:
			return status.NewRouteStatusError(
				fmt.Errorf(
					"rewrite path type: %s is invalid, only \"ReplaceFullPath\" and \"ReplacePrefixMatch\" are supported",
					rewrite.Path.Type),
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
		if filterContext.URLRewrite == nil {
			filterContext.URLRewrite = &ir.URLRewrite{
				Path: pathModifier,
			}
		} else if filterContext.URLRewrite.Path == nil {
			filterContext.URLRewrite.Path = pathModifier
		}
	}

	return nil
}

func (t *Translator) processRedirectFilter(
	redirect *gwapiv1.HTTPRequestRedirectFilter,
	filterContext *HTTPFiltersContext,
) status.Error {
	// Can't have two redirects for the same route
	if filterContext.RedirectResponse != nil {
		return status.NewRouteStatusError(
			errors.New("cannot configure multiple requestRedirect filters for a single HTTPRouteRule"),
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted)
	}

	if redirect == nil {
		return nil
	}

	redir := &ir.Redirect{}
	if redirect.Scheme != nil {
		// Note that gateway API may support additional schemes in the future, but unknown values
		// must result in an UnsupportedValue status
		if *redirect.Scheme == "http" || *redirect.Scheme == "https" {
			redir.Scheme = redirect.Scheme
		} else {
			return status.NewRouteStatusError(
				fmt.Errorf("scheme: %s is unsupported, only 'https' and 'http' are supported", *redirect.Scheme),
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
	}

	if redirect.Hostname != nil {
		if err := t.validateHostname(string(*redirect.Hostname)); err != nil {
			return status.NewRouteStatusError(
				err,
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		} else {
			redirectHost := string(*redirect.Hostname)
			redir.Hostname = &redirectHost
		}
	}

	if redirect.Path != nil {
		switch redirect.Path.Type {
		case gwapiv1.FullPathHTTPPathModifier:
			if redirect.Path.ReplaceFullPath != nil {
				redir.Path = &ir.ExtendedHTTPPathModifier{
					HTTPPathModifier: ir.HTTPPathModifier{FullReplace: redirect.Path.ReplaceFullPath},
				}
			}
		case gwapiv1.PrefixMatchHTTPPathModifier:
			if redirect.Path.ReplacePrefixMatch != nil {
				redir.Path = &ir.ExtendedHTTPPathModifier{
					HTTPPathModifier: ir.HTTPPathModifier{PrefixMatchReplace: redirect.Path.ReplacePrefixMatch},
				}
			}
		default:
			return status.NewRouteStatusError(
				fmt.Errorf(
					"redirect path type: %s is invalid, only \"ReplaceFullPath\" and \"ReplacePrefixMatch\" are supported",
					redirect.Path.Type),
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
	}

	if redirect.StatusCode != nil {
		redirectCode := int32(*redirect.StatusCode)
		// Envoy supports 302, 303, 307, and 308, but gateway API only includes 301 and 302
		if http.SupportedRedirectCodes.Has(redirectCode) {
			redir.StatusCode = &redirectCode
		} else {
			return status.NewRouteStatusError(
				fmt.Errorf("status code %d is invalid, only 302 and 301 are supported", redirectCode),
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
	}

	if redirect.Port != nil {
		redirectPort := uint32(*redirect.Port)
		redir.Port = &redirectPort
	}

	filterContext.RedirectResponse = redir
	return nil
}

func (t *Translator) processRequestHeaderModifierFilter(
	headerModifier *gwapiv1.HTTPHeaderFilter,
	filterContext *HTTPFiltersContext,
) status.Error {
	// Make sure the header modifier config actually exists
	if headerModifier == nil {
		return nil
	}
	emptyFilterConfig := true // keep track of whether the provided config is empty or not

	var errs error
	// Add request headers
	if headersToAdd := headerModifier.Add; headersToAdd != nil {
		if len(headersToAdd) > 0 {
			emptyFilterConfig = false
		}
		for _, addHeader := range headersToAdd {

			emptyFilterConfig = false
			if addHeader.Name == "" {
				errs = errors.Join(errs, errors.New(
					"RequestHeaderModifier Filter cannot add a header with an empty name"))
				// try to process the rest of the headers and produce a valid config.
				continue
			}

			if !isModifiableHeader(string(addHeader.Name)) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. The RequestHeaderModifier filter cannot add the Host header or headers with a '/' "+
						"or ':' character in them. To modify the Host header use the URLRewrite or the HTTPRouteFilter filter.",
					string(addHeader.Name)),
				)
				continue
			}

			if !HeaderValueRegexp.MatchString(addHeader.Value) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. RequestHeaderModifier Filter cannot add a header with an invalid value.",
					string(addHeader.Name)))
				continue
			}

			// Check if the header is a duplicate
			headerKey := string(addHeader.Name)
			canAddHeader := true
			for _, h := range filterContext.AddRequestHeaders {
				if strings.EqualFold(h.Name, headerKey) {
					canAddHeader = false
					break
				}
			}

			if !canAddHeader {
				continue
			}

			newHeader := ir.AddHeader{
				Name:   headerKey,
				Append: true,
				Value:  []string{addHeader.Value},
			}

			filterContext.AddRequestHeaders = append(filterContext.AddRequestHeaders, newHeader)
		}
	}

	// Set headers
	if headersToSet := headerModifier.Set; headersToSet != nil {
		if len(headersToSet) > 0 {
			emptyFilterConfig = false
		}
		for _, setHeader := range headersToSet {

			if setHeader.Name == "" {
				errs = errors.Join(errs, errors.New(
					"RequestHeaderModifier Filter cannot set a header with an empty name"))
				continue
			}

			if !isModifiableHeader(string(setHeader.Name)) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. The RequestHeaderModifier filter cannot set the Host header or headers with a '/' "+
						"or ':' character in them. To modify the Host header use the URLRewrite or the HTTPRouteFilter filter.",
					string(setHeader.Name)),
				)
				continue
			}

			if !HeaderValueRegexp.MatchString(setHeader.Value) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. RequestHeaderModifier Filter cannot set a header with an invalid value.",
					string(setHeader.Name)))
				continue
			}

			// Check if the header to be set has already been configured
			headerKey := string(setHeader.Name)
			canAddHeader := true
			for _, h := range filterContext.AddRequestHeaders {
				if strings.EqualFold(h.Name, headerKey) {
					canAddHeader = false
					break
				}
			}
			if !canAddHeader {
				continue
			}
			newHeader := ir.AddHeader{
				Name:   string(setHeader.Name),
				Append: false,
				Value:  []string{setHeader.Value},
			}

			filterContext.AddRequestHeaders = append(filterContext.AddRequestHeaders, newHeader)
		}
	}

	// Remove request headers
	// As far as Envoy is concerned, it is ok to configure a header to be added/set and also in the list of
	// headers to remove. It will remove the original header if present and then add/set the header after.
	if headersToRemove := headerModifier.Remove; headersToRemove != nil {
		if len(headersToRemove) > 0 {
			emptyFilterConfig = false
		}
		for _, removedHeader := range headersToRemove {
			if removedHeader == "" {
				errs = errors.Join(errs, errors.New(
					"RequestHeaderModifier Filter cannot remove a header with an empty name"))
				continue
			}

			if !isModifiableHeader(removedHeader) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. The RequestHeaderModifier filter cannot remove the Host header or headers with a '/' "+
						"or ':' character in them.",
					removedHeader),
				)
				continue
			}

			canRemHeader := true
			for _, h := range filterContext.RemoveRequestHeaders {
				if strings.EqualFold(h, removedHeader) {
					canRemHeader = false
					break
				}
			}
			if !canRemHeader {
				continue
			}

			filterContext.RemoveRequestHeaders = append(filterContext.RemoveRequestHeaders, removedHeader)
		}
	}

	// Update the status if the filter failed to configure any valid headers to add/remove
	if len(filterContext.AddRequestHeaders) == 0 && len(filterContext.RemoveRequestHeaders) == 0 && !emptyFilterConfig {
		return status.NewRouteStatusError(
			errors.New("RequestHeaderModifier Filter did not provide valid configuration to add/set/remove any headers"),
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted)
	}

	if errs != nil {
		return status.NewRouteStatusError(
			errs,
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted)
	}
	return nil
}

func isModifiableHeader(headerName string) bool {
	// Per Gateway API specification on HTTPHeaderName, : and / are invalid characters in header names
	// And Envoy does not allow modification the pseudo headers and the host header
	return !strings.Contains(headerName, "/") && !strings.Contains(headerName, ":") && !strings.EqualFold(headerName, "host")
}

func (t *Translator) processResponseHeaderModifierFilter(
	headerModifier *gwapiv1.HTTPHeaderFilter,
	filterContext *HTTPFiltersContext,
) status.Error {
	// Make sure the header modifier config actually exists
	if headerModifier == nil {
		return nil
	}
	emptyFilterConfig := true // keep track of whether the provided config is empty or not

	var errs error
	// Add response headers
	if headersToAdd := headerModifier.Add; headersToAdd != nil {
		if len(headersToAdd) > 0 {
			emptyFilterConfig = false
		}
		for _, addHeader := range headersToAdd {
			emptyFilterConfig = false
			if addHeader.Name == "" {
				errs = errors.Join(errs, errors.New(
					"ResponseHeaderModifier Filter cannot add a header with an empty name"))
				// try to process the rest of the headers and produce a valid config.
				continue
			}

			if !isModifiableHeader(string(addHeader.Name)) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. The ResponseHeaderModifier filter cannot set the Host header or headers with a '/' "+
						"or ':' character in them.",
					string(addHeader.Name)),
				)
				continue
			}

			if !HeaderValueRegexp.MatchString(addHeader.Value) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. ResponseHeaderModifier Filter cannot add a header with an invalid value.",
					string(addHeader.Name)))
				continue
			}

			// Check if the header is a duplicate
			headerKey := string(addHeader.Name)
			canAddHeader := true
			for _, h := range filterContext.AddResponseHeaders {
				if strings.EqualFold(h.Name, headerKey) {
					canAddHeader = false
					break
				}
			}

			if !canAddHeader {
				continue
			}

			newHeader := ir.AddHeader{
				Name:   headerKey,
				Append: true,
				Value:  []string{addHeader.Value},
			}

			filterContext.AddResponseHeaders = append(filterContext.AddResponseHeaders, newHeader)
		}
	}

	// Set headers
	if headersToSet := headerModifier.Set; headersToSet != nil {
		if len(headersToSet) > 0 {
			emptyFilterConfig = false
		}
		for _, setHeader := range headersToSet {

			if setHeader.Name == "" {
				errs = errors.Join(errs, errors.New(
					"ResponseHeaderModifier Filter cannot set a header with an empty name"))
				continue
			}

			if !isModifiableHeader(string(setHeader.Name)) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. The ResponseHeaderModifier filter cannot set the Host header or headers with a '/' "+
						"or ':' character in them.",
					string(setHeader.Name)),
				)
				continue
			}

			if !HeaderValueRegexp.MatchString(setHeader.Value) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. ResponseHeaderModifier Filter cannot set a header with an invalid value.",
					string(setHeader.Name)))
				continue
			}

			// Check if the header to be set has already been configured
			headerKey := string(setHeader.Name)
			canAddHeader := true
			for _, h := range filterContext.AddResponseHeaders {
				if strings.EqualFold(h.Name, headerKey) {
					canAddHeader = false
					break
				}
			}
			if !canAddHeader {
				continue
			}
			newHeader := ir.AddHeader{
				Name:   string(setHeader.Name),
				Append: false,
				Value:  []string{setHeader.Value},
			}

			filterContext.AddResponseHeaders = append(filterContext.AddResponseHeaders, newHeader)
		}
	}

	// Remove response headers
	// As far as Envoy is concerned, it is ok to configure a header to be added/set and also in the list of
	// headers to remove. It will remove the original header if present and then add/set the header after.
	if headersToRemove := headerModifier.Remove; headersToRemove != nil {
		if len(headersToRemove) > 0 {
			emptyFilterConfig = false
		}
		for _, removedHeader := range headersToRemove {
			if removedHeader == "" {
				errs = errors.Join(errs, errors.New(
					"ResponseHeaderModifier Filter cannot remove a header with an empty name"))
				continue
			}
			if !isModifiableHeader(removedHeader) {
				errs = errors.Join(errs, fmt.Errorf(
					"Header: %q. The ResponseHeaderModifier filter cannot remove the Host header or headers with a '/' "+
						"or ':' character in them.",
					removedHeader),
				)
				continue
			}

			canRemHeader := true
			for _, h := range filterContext.RemoveResponseHeaders {
				if strings.EqualFold(h, removedHeader) {
					canRemHeader = false
					break
				}
			}
			if !canRemHeader {
				continue
			}

			filterContext.RemoveResponseHeaders = append(filterContext.RemoveResponseHeaders, removedHeader)

		}
	}

	// Update the status if the filter failed to configure any valid headers to add/remove
	if len(filterContext.AddResponseHeaders) == 0 && len(filterContext.RemoveResponseHeaders) == 0 && !emptyFilterConfig {
		return status.NewRouteStatusError(
			errors.New("ResponseHeaderModifier Filter did not provide valid configuration to add/remove any headers"),
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted)
	}

	if errs != nil {
		return status.NewRouteStatusError(
			errs,
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted)
	}

	return nil
}

// processRedirectExtension validates a rule's redirect extension and optional native redirect.
// Other extension handling, including unresolved references, remains in the
// normal filter processing path.
func processRedirectExtension(filters []gwapiv1.HTTPRouteFilter, route RouteContext, resources *resource.Resources) (*ir.RegexMatchReplace, status.Error) {
	var extension *egv1a1.HTTPRouteFilter
	var redirect *gwapiv1.HTTPRequestRedirectFilter
	var redirectCount int
	var conflictingAction bool
	var hasRequestMirror bool
	var duplicateExtension bool
	for _, filter := range filters {
		switch filter.Type {
		case gwapiv1.HTTPRouteFilterRequestRedirect:
			redirectCount++
			redirect = filter.RequestRedirect
		case gwapiv1.HTTPRouteFilterURLRewrite:
			conflictingAction = true
		case gwapiv1.HTTPRouteFilterRequestMirror:
			hasRequestMirror = true
		case gwapiv1.HTTPRouteFilterExtensionRef:
			ref := filter.ExtensionRef
			if ref == nil || string(ref.Group) != egv1a1.GroupName || string(ref.Kind) != egv1a1.KindHTTPRouteFilter {
				continue
			}
			for _, hrf := range resources.HTTPRouteFilters {
				if hrf.Namespace != route.GetNamespace() || hrf.Name != string(ref.Name) {
					continue
				}
				conflictingAction = conflictingAction || hrf.Spec.URLRewrite != nil || hrf.Spec.DirectResponse != nil
				if hrf.Spec.Redirect != nil {
					duplicateExtension = duplicateExtension || extension != nil
					extension = hrf
				}
				break
			}
		}
	}
	if extension == nil {
		return nil, nil
	}
	invalid := func(message string, reason gwapiv1.RouteConditionReason) (*ir.RegexMatchReplace, status.Error) {
		return nil, status.NewRouteStatusError(
			fmt.Errorf("HTTPRouteFilter %s/%s: %s", extension.Namespace, extension.Name, message), reason,
		).WithType(gwapiv1.RouteConditionAccepted)
	}
	switch {
	case duplicateExtension:
		return invalid("only one redirect extension is supported per HTTPRoute rule", gwapiv1.RouteReasonIncompatibleFilters)
	case redirectCount > 1:
		return invalid("redirect supports at most one RequestRedirect filter on the same HTTPRoute rule", gwapiv1.RouteReasonIncompatibleFilters)
	case redirectCount == 1 && redirect == nil:
		return invalid("RequestRedirect filter must specify requestRedirect", gwapiv1.RouteReasonIncompatibleFilters)
	case redirect != nil && redirect.Path != nil:
		return invalid("redirect path cannot be combined with RequestRedirect.path", gwapiv1.RouteReasonIncompatibleFilters)
	case conflictingAction:
		return invalid("redirect cannot be combined with URLRewrite or DirectResponse", gwapiv1.RouteReasonIncompatibleFilters)
	case hasRequestMirror:
		// Check the configured filter, not the generated mirror IR: an unavailable
		// mirror backend must not hide the redirect/mirror incompatibility.
		return invalid(requestMirrorRedirectConflictMsg, gwapiv1.RouteReasonIncompatibleFilters)
	}
	path := extension.Spec.Redirect.Path
	if path.Type != egv1a1.RegexHTTPPathModifier || path.ReplaceRegexMatch == nil || path.ReplaceRegexMatch.Pattern == "" {
		return invalid("redirect path requires ReplaceRegexMatch with a non-empty pattern", gwapiv1.RouteReasonUnsupportedValue)
	}
	replacement := path.ReplaceRegexMatch
	pattern, err := regexp.Compile(replacement.Pattern)
	if err != nil {
		return invalid("redirect pattern must be a valid RE2 regular expression", gwapiv1.RouteReasonUnsupportedValue)
	}
	if err := validateRedirectSubstitution(replacement.Substitution, pattern.NumSubexp()); err != nil {
		return invalid(err.Error(), gwapiv1.RouteReasonUnsupportedValue)
	}
	return &ir.RegexMatchReplace{Pattern: replacement.Pattern, Substitution: replacement.Substitution}, nil
}

// RE2 replacement strings support \\ and single-digit capture references \0..\9.
// Validate these separately from the pattern: Go's replacement syntax differs.
func validateRedirectSubstitution(substitution string, captures int) error {
	if substitution == "" || strings.ContainsAny(substitution, "\r\n\x00?#") {
		return errors.New("redirect substitution must be non-empty and must not contain NUL, CR, LF, '?' or '#'")
	}
	for i := 0; i < len(substitution); i++ {
		if substitution[i] != '\\' {
			continue
		}
		i++
		if i == len(substitution) {
			return errors.New("redirect substitution must not end with an unescaped backslash")
		}
		if substitution[i] == '\\' {
			continue
		}
		if substitution[i] < '0' || substitution[i] > '9' || int(substitution[i]-'0') > captures {
			return errors.New("redirect substitution must use valid RE2 capture references (\\0 through \\9) or an escaped backslash")
		}
	}
	return nil
}

// collectExtensionRefMatches preserves the scope of regex redirect rules even when
// an invalid action or reference prevents normal filter processing.
func collectExtensionRefMatches(ref *gwapiv1.LocalObjectReference, context *HTTPFiltersContext, resources *resource.Resources) status.Error {
	if ref == nil || string(ref.Group) != egv1a1.GroupName || string(ref.Kind) != egv1a1.KindHTTPRouteFilter {
		return nil
	}
	for _, hrf := range resources.HTTPRouteFilters {
		if hrf.Namespace != context.Route.GetNamespace() || hrf.Name != string(ref.Name) || len(hrf.Spec.Matches) == 0 {
			continue
		}
		if len(context.Matches) > 0 {
			return status.NewRouteStatusError(
				errors.New("only one HTTPRouteFilter with matches is supported per HTTPRouteRule"),
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
		context.Matches = hrf.Spec.Matches
		break
	}
	return nil
}

// validateExtensionRefHTTPFilter checks existence without executing actions or
// registering extension resources. Callers validate supported group/kinds first.
func (t *Translator) validateExtensionRefHTTPFilter(ref *gwapiv1.LocalObjectReference, context *HTTPFiltersContext, resources *resource.Resources) status.Error {
	if ref == nil {
		return nil
	}
	namespace := context.Route.GetNamespace()
	if string(ref.Group) == egv1a1.GroupName && string(ref.Kind) == egv1a1.KindHTTPRouteFilter {
		for _, hrf := range resources.HTTPRouteFilters {
			if hrf.Namespace == namespace && hrf.Name == string(ref.Name) {
				if hrf.Spec.DirectResponse != nil && hrf.Spec.DirectResponse.Body != nil {
					if _, err := t.getCustomResponseBody(hrf.Spec.DirectResponse.Body, namespace); err != nil {
						return t.processInvalidHTTPFilter(egv1a1.KindHTTPRouteFilter, context, err)
					}
				}
				if hrf.Spec.CredentialInjection != nil {
					if err := t.validateCredentialInjectionFilter(hrf, namespace, resources, context); err != nil {
						return err
					}
				}
				if hrf.Spec.GRPCJSONTranscoder != nil {
					if _, err := t.getProtoDescriptorConfigMap(hrf.Spec.GRPCJSONTranscoder.ProtoDescriptor, namespace); err != nil {
						return t.processInvalidHTTPFilter(egv1a1.KindHTTPRouteFilter, context, err)
					}
				}
				return nil
			}
		}
		return status.NewRouteStatusError(
			fmt.Errorf("Unable to translate HTTPRouteFilter: %s/%s", namespace, ref.Name),
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionResolvedRefs)
	}
	for _, res := range resources.ExtensionRefFilters {
		if res.GetKind() == string(ref.Kind) && res.GetName() == string(ref.Name) && res.GetNamespace() == namespace &&
			res.GroupVersionKind().Group == string(ref.Group) {
			return nil
		}
	}
	return status.NewRouteStatusError(
		fmt.Errorf("Reference %s/%s not found for filter type: %v", namespace, ref.Name, ref.Kind),
		gwapiv1.RouteReasonUnsupportedValue,
	).WithType(gwapiv1.RouteConditionResolvedRefs)
}

func (t *Translator) validateCredentialInjectionFilter(
	hrf *egv1a1.HTTPRouteFilter,
	filterNs string,
	resources *resource.Resources,
	filterContext *HTTPFiltersContext,
) status.Error {
	secret, err := t.validateSecretRef(
		true,
		crossNamespaceFrom{
			group:     egv1a1.GroupName,
			kind:      resource.KindHTTPRouteFilter,
			namespace: filterNs,
		},
		hrf.Spec.CredentialInjection.Credential.ValueRef, resources)
	if err != nil {
		return t.processInvalidHTTPFilter(egv1a1.KindHTTPRouteFilter, filterContext, err)
	}

	if secretBytes, ok := secret.Data[egv1a1.InjectedCredentialKey]; !ok || len(secretBytes) == 0 {
		err := fmt.Errorf(
			"credential key %s not found in secret %s/%s",
			egv1a1.InjectedCredentialKey, secret.Namespace, secret.Name)
		return t.processInvalidHTTPFilter(egv1a1.KindHTTPRouteFilter, filterContext, err)
	}
	return nil
}

func (t *Translator) processExtensionRefHTTPFilter(extFilter *gwapiv1.LocalObjectReference, filterContext *HTTPFiltersContext, resources *resource.Resources, xdsIR resource.XdsIRMap) status.Error {
	// Make sure the config actually exists.
	if extFilter == nil {
		return nil
	}

	filterNs := filterContext.Route.GetNamespace()

	if IsHTTPRouteFilterRef(extFilter) {
		found := false
		for _, hrf := range resources.HTTPRouteFilters {
			if hrf.Namespace == filterNs && hrf.Name == string(extFilter.Name) {
				found = true
				if !filterContext.redirectMatchesCollected && len(hrf.Spec.Matches) > 0 && len(filterContext.Matches) > 0 {
					return status.NewRouteStatusError(
						errors.New("only one HTTPRouteFilter with matches is supported per HTTPRouteRule"),
						gwapiv1.RouteReasonUnsupportedValue,
					).WithType(gwapiv1.RouteConditionAccepted)
				}
				if !filterContext.redirectMatchesCollected && len(hrf.Spec.Matches) > 0 {
					filterContext.Matches = hrf.Spec.Matches
				}
				if hrf.Spec.BackendPriority != nil {
					if filterContext.BackendPriority != nil {
						return status.NewRouteStatusError(
							errors.New(multipleBackendPrioritiesMsg),
							gwapiv1.RouteReasonUnsupportedValue,
						).WithType(gwapiv1.RouteConditionAccepted)
					}
					filterContext.BackendPriority = new(uint32(*hrf.Spec.BackendPriority))
				}
				if hrf.Spec.URLRewrite != nil {

					if filterContext.URLRewrite != nil {
						if hasMultipleExtensionRewrites(hrf.Spec.URLRewrite, filterContext.URLRewrite) ||
							hasConflictingExtensionAndCoreRewrites(hrf.Spec.URLRewrite, filterContext.URLRewrite) {
							return status.NewRouteStatusError(
								errors.New("cannot configure multiple urlRewrite filters for a single HTTPRouteRule"),
								gwapiv1.RouteReasonUnsupportedValue,
							).WithType(gwapiv1.RouteConditionAccepted)
						}
					}

					if hrf.Spec.URLRewrite.Path != nil {
						if hrf.Spec.URLRewrite.Path.Type == egv1a1.RegexHTTPPathModifier {
							if hrf.Spec.URLRewrite.Path.ReplaceRegexMatch == nil ||
								hrf.Spec.URLRewrite.Path.ReplaceRegexMatch.Pattern == "" {
								return status.NewRouteStatusError(
									errors.New("ReplaceRegexMatch Pattern must be set when rewrite path type is \"ReplaceRegexMatch\""),
									gwapiv1.RouteReasonUnsupportedValue,
								).WithType(gwapiv1.RouteConditionAccepted)
							} else if _, err := regexp.Compile(hrf.Spec.URLRewrite.Path.ReplaceRegexMatch.Pattern); err != nil {
								// Avoid envoy NACKs due to invalid regex.
								// Golang's regexp is almost identical to RE2: https://pkg.go.dev/regexp/syntax
								return status.NewRouteStatusError(
									errors.New("ReplaceRegexMatch must be a valid RE2 regular expression"),
									gwapiv1.RouteReasonUnsupportedValue,
								).WithType(gwapiv1.RouteConditionAccepted)
							}

							rmr := &ir.RegexMatchReplace{
								Pattern:      hrf.Spec.URLRewrite.Path.ReplaceRegexMatch.Pattern,
								Substitution: hrf.Spec.URLRewrite.Path.ReplaceRegexMatch.Substitution,
							}

							if filterContext.URLRewrite != nil {
								if filterContext.URLRewrite.Path == nil {
									filterContext.URLRewrite.Path = &ir.ExtendedHTTPPathModifier{
										RegexMatchReplace: rmr,
									}
								}
							} else { // no url rewrite
								filterContext.URLRewrite = &ir.URLRewrite{
									Path: &ir.ExtendedHTTPPathModifier{
										RegexMatchReplace: rmr,
									},
								}
							}
						}
					}

					if hrf.Spec.URLRewrite.Hostname != nil {
						var hm *ir.HTTPHostModifier
						switch hrf.Spec.URLRewrite.Hostname.Type {
						case egv1a1.HeaderHTTPHostnameModifier:
							if hrf.Spec.URLRewrite.Hostname.Header == nil {
								return status.NewRouteStatusError(
									errors.New("Header must be set when rewrite path type is \"Header\""),
									gwapiv1.RouteReasonUnsupportedValue,
								).WithType(gwapiv1.RouteConditionAccepted)
							}
							hm = &ir.HTTPHostModifier{
								Header: hrf.Spec.URLRewrite.Hostname.Header,
							}
						case egv1a1.BackendHTTPHostnameModifier:
							hm = &ir.HTTPHostModifier{
								Backend: new(true),
							}
						case egv1a1.PathRegexHTTPHostnameModifier:
							if hrf.Spec.URLRewrite.Hostname.PathRegex == nil ||
								hrf.Spec.URLRewrite.Hostname.PathRegex.Pattern == "" ||
								hrf.Spec.URLRewrite.Hostname.PathRegex.Substitution == "" {
								return status.NewRouteStatusError(
									errors.New("PathRegex Pattern and Substitution must be set when rewrite hostname type is \"PathRegex\""),
									gwapiv1.RouteReasonUnsupportedValue,
								).WithType(gwapiv1.RouteConditionAccepted)
							} else if _, err := regexp.Compile(hrf.Spec.URLRewrite.Hostname.PathRegex.Pattern); err != nil {
								// Avoid envoy NACKs due to invalid regex.
								// Go's regexp syntax is RE2: https://pkg.go.dev/regexp/syntax
								return status.NewRouteStatusError(
									errors.New("PathRegex must be a valid RE2 regular expression"),
									gwapiv1.RouteReasonUnsupportedValue,
								).WithType(gwapiv1.RouteConditionAccepted)
							}
							hm = &ir.HTTPHostModifier{
								PathRegex: &ir.RegexMatchReplace{
									Pattern:      hrf.Spec.URLRewrite.Hostname.PathRegex.Pattern,
									Substitution: hrf.Spec.URLRewrite.Hostname.PathRegex.Substitution,
								},
							}
						}

						if filterContext.URLRewrite != nil {
							if filterContext.URLRewrite.Host == nil {
								filterContext.URLRewrite.Host = hm
							}
						} else { // no url rewrite
							filterContext.URLRewrite = &ir.URLRewrite{
								Host: hm,
							}
						}
					}

					if hrf.Spec.URLRewrite.AppendXForwardedHost != nil {
						if filterContext.URLRewrite == nil {
							filterContext.URLRewrite = &ir.URLRewrite{}
						}
						filterContext.URLRewrite.AppendXForwardedHost = hrf.Spec.URLRewrite.AppendXForwardedHost
					}

				}

				if hrf.Spec.DirectResponse != nil {
					dr := &ir.CustomResponse{}
					if hrf.Spec.DirectResponse.Body != nil {
						var err error
						if dr.Body, err = t.getCustomResponseBody(hrf.Spec.DirectResponse.Body, filterNs); err != nil {
							return t.processInvalidHTTPFilter(string(extFilter.Kind), filterContext, err)
						}
					}

					if hrf.Spec.DirectResponse.StatusCode != nil {
						dr.StatusCode = new(uint32(*hrf.Spec.DirectResponse.StatusCode))
					} else {
						dr.StatusCode = new(uint32(200))
					}

					if hrf.Spec.DirectResponse.ContentType != nil {
						newHeader := ir.AddHeader{
							Name:  "Content-Type",
							Value: []string{*hrf.Spec.DirectResponse.ContentType},
						}
						filterContext.AddResponseHeaders = append(filterContext.AddResponseHeaders, newHeader)
					}
					filterContext.DirectResponse = dr

					// Add response headers from the direct response filter.
					// Headers must be added to the filter context to get applied to the response.
					rhm := hrf.Spec.DirectResponse.Header
					if rhm != nil {
						for h := range rhm.Add {
							filterContext.AddResponseHeaders = append(filterContext.AddResponseHeaders, ir.AddHeader{
								Name:   string(rhm.Add[h].Name),
								Append: true,
								Value:  []string{rhm.Add[h].Value},
							})
						}
						for h := range rhm.Set {
							filterContext.AddResponseHeaders = append(filterContext.AddResponseHeaders, ir.AddHeader{
								Name:   string(rhm.Set[h].Name),
								Append: false,
								Value:  []string{rhm.Set[h].Value},
							})
						}
					}
				}

				if hrf.Spec.CredentialInjection != nil {
					injection, err := t.buildCredentialInjection(hrf, filterNs, resources, filterContext.ParentRef.GetGateway())
					if err != nil {
						return t.processInvalidHTTPFilter(string(extFilter.Kind), filterContext, err)
					}
					filterContext.CredentialInjection = injection
				}

				if hrf.Spec.RequestMirror != nil && hrf.Spec.RequestMirror.Hostname != nil {
					if filterContext.RequestMirrorModifier != nil {
						return status.NewRouteStatusError(
							errors.New("cannot configure multiple requestMirror filters for a single HTTPRouteRule"),
							gwapiv1.RouteReasonUnsupportedValue,
						).WithType(gwapiv1.RouteConditionAccepted)
					}
					filterContext.RequestMirrorModifier = hrf.Spec.RequestMirror.Hostname
				}

				if hrf.Spec.GRPCJSONTranscoder != nil {
					if err := t.applyGRPCJSONTranscoder(hrf, filterContext); err != nil {
						return err
					}
				}
			}
		}
		if !found {
			errMsg := fmt.Sprintf("Unable to translate HTTPRouteFilter: %s/%s", filterNs,
				extFilter.Name)
			return t.processUnresolvedHTTPFilter(errMsg, filterContext)
		}
		return nil
	}

	// This list of resources will be empty unless an extension is loaded (and introduces resources)
	res, malformed := t.getExtensionRef(resources, string(extFilter.Group), string(extFilter.Kind), filterNs, string(extFilter.Name))
	if malformed {
		errMsg := fmt.Sprintf("Unable to translate APIVersion for Extension Filter: kind: %s, %s/%s", extFilter.Kind, filterNs, extFilter.Name)
		return t.processUnresolvedHTTPFilter(errMsg, filterContext)
	}
	if res != nil {
		var gwIR *ir.Xds
		gatewayCtx := filterContext.ParentRef.GetGateway()
		if gatewayCtx != nil {
			gwIR = xdsIR[t.getIRKey(gatewayCtx.Gateway)]
		}
		filterContext.ExtensionRefs = append(filterContext.ExtensionRefs, t.getOrCreateExtensionResource(gwIR, gatewayCtx, res))
		return nil
	}

	// Matching filter not found, so set negative status condition.
	errMsg := fmt.Sprintf("Reference %s/%s not found for filter type: %v", filterNs,
		extFilter.Name, extFilter.Kind)
	return t.processUnresolvedHTTPFilter(errMsg, filterContext)
}

// validateRequestMirrorFilter checks references without creating mirror destinations,
// so rejected redirect rules still report unresolved references without publishing IR.
func (t *Translator) validateRequestMirrorFilter(mirrorFilter *gwapiv1.HTTPRequestMirrorFilter, route RouteContext, resources *resource.Resources) status.Error {
	if mirrorFilter == nil {
		return nil
	}
	backendRef := DirectBackendRef{BackendRef: &gwapiv1.BackendRef{BackendObjectReference: mirrorFilter.BackendRef}}
	backendNamespace := NamespaceDerefOr(mirrorFilter.BackendRef.Namespace, route.GetNamespace())
	if err := t.validateBackendRef(backendRef, route, resources, backendNamespace, route.GetRouteType()); err != nil {
		return status.NewRouteStatusError(
			fmt.Errorf("failed to validate the RequestMirror filter: %w", err), err.Reason()).WithType(gwapiv1.RouteConditionResolvedRefs)
	}
	return nil
}

func (t *Translator) processRequestMirrorFilter(
	filterIdx int,
	mirrorFilter *gwapiv1.HTTPRequestMirrorFilter,
	filterContext *HTTPFiltersContext,
	resources *resource.Resources,
	xdsIR resource.XdsIRMap,
) (err status.Error) {
	// Make sure the config actually exists
	if mirrorFilter == nil {
		return nil
	}

	// Get the route type from the filter context to determine the correct BackendRef type
	routeType := filterContext.Route.GetRouteType()
	weight := int32(1)
	mirrorBackend := mirrorFilter.BackendRef

	// Create a DirectBackendRef for the mirror backend (no filters needed)
	mirrorBackendRef := DirectBackendRef{
		BackendRef: &gwapiv1.BackendRef{
			BackendObjectReference: mirrorBackend,
			Weight:                 &weight,
		},
	}

	// This sets the status on the Route, should the usage be changed so that the status message reflects that the backendRef is from the filter?
	filterNs := filterContext.Route.GetNamespace()
	serviceNamespace := NamespaceDerefOr(mirrorBackend.Namespace, filterNs)
	err = t.validateBackendRef(mirrorBackendRef, filterContext.Route,
		resources, serviceNamespace, routeType)
	if err != nil {
		return status.NewRouteStatusError(
			fmt.Errorf("failed to validate the RequestMirror filter: %w", err), err.Reason()).WithType(gwapiv1.RouteConditionResolvedRefs)
	}

	destName := fmt.Sprintf("%s-mirror-%d", irRouteDestinationName(filterContext.Route, filterContext.RuleIdx), filterIdx)
	settingName := irDestinationSettingName(destName, -1 /*unused*/)
	gatewayCtx := GetRouteParentContext(filterContext.Route, *filterContext.ParentRef.ParentReference, t.GatewayControllerName).GetGateway()
	btpRoutingType := t.resolveBTPRoutingType(gatewayCtx, filterContext.Route, filterContext.ParentRef, nil)
	ds, _, err := t.processDestination(settingName, mirrorBackendRef, filterContext.ParentRef, filterContext.Route, resources, gatewayCtx, btpRoutingType, xdsIR)
	if err != nil {
		// Gateway API conformance: When backendRef Service exists but has no endpoints,
		// the ResolvedRefs condition should NOT be set to False.
		// so we return the custom condition error to handle this case and set the status in the caller function.
		if err.Reason() == status.RouteReasonEndpointsNotFound {
			return status.NewRouteStatusError(
				fmt.Errorf("failed to validate the RequestMirror filter: %w", err), err.Reason()).WithType(status.RouteConditionBackendsAvailable)
		}
		return err
	}

	routeDst := &ir.RouteDestination{
		Name:     destName,
		Settings: []*ir.DestinationSetting{ds},
	}

	var percent *float32
	if f := mirrorFilter.Fraction; f != nil {
		percent = new(100 * float32(f.Numerator) / float32(ptr.Deref(f.Denominator, int32(100))))
	} else if p := mirrorFilter.Percent; p != nil {
		percent = new(float32(*p))
	}

	filterContext.Mirrors = append(filterContext.Mirrors, &ir.MirrorPolicy{Destination: routeDst, Percentage: percent})
	return nil
}

func (t *Translator) applyRequestMirrorModifier(filterContext *HTTPFiltersContext) status.Error {
	if filterContext == nil || filterContext.RequestMirrorModifier == nil {
		return nil
	}

	modifier := filterContext.RequestMirrorModifier
	switch modifier.Type {
	case egv1a1.RequestMirrorHostnameModifierLiteral:
		if modifier.Literal == nil {
			return status.NewRouteStatusError(
				errors.New("literal hostname must be set when type is Literal"),
				gwapiv1.RouteReasonUnsupportedValue,
			).WithType(gwapiv1.RouteConditionAccepted)
		}
		literal := string(*modifier.Literal)
		for _, mirror := range filterContext.Mirrors {
			mirror.HostRewrite = &literal
		}
	case egv1a1.RequestMirrorHostnameModifierBackend:
		for _, mirror := range filterContext.Mirrors {
			if mirror.Destination == nil || len(mirror.Destination.Settings) != 1 {
				return status.NewRouteStatusError(
					errors.New("mirror backend must resolve to a single destination setting when hostname type is Backend"),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted)
			}
			ds := mirror.Destination.Settings[0]
			if len(ds.Endpoints) != 1 {
				return status.NewRouteStatusError(
					fmt.Errorf("mirror backend must resolve to a single endpoint when hostname type is Backend, got %d endpoints", len(ds.Endpoints)),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted)
			}
			if ds.AddressType == nil || *ds.AddressType != ir.FQDN {
				return status.NewRouteStatusError(
					errors.New("mirror backend must resolve to an FQDN endpoint when hostname type is Backend"),
					gwapiv1.RouteReasonUnsupportedValue,
				).WithType(gwapiv1.RouteConditionAccepted)
			}
			hostname := strings.TrimSuffix(ds.Endpoints[0].Host, ".")
			mirror.HostRewrite = &hostname
		}
	default:
		return status.NewRouteStatusError(
			fmt.Errorf("unsupported requestMirror hostname modifier type: %s", modifier.Type),
			gwapiv1.RouteReasonUnsupportedValue,
		).WithType(gwapiv1.RouteConditionAccepted)
	}

	return nil
}

func (t *Translator) processCORSFilter(
	corsFilter *gwapiv1.HTTPCORSFilter,
	filterContext *HTTPFiltersContext,
) {
	// Make sure the config actually exists
	if corsFilter == nil {
		return
	}

	var allowOrigins []*ir.StringMatch
	for _, origin := range corsFilter.AllowOrigins {
		if containsWildcard(string(origin)) {
			regexStr := wildcard2regex(string(origin))
			allowOrigins = append(allowOrigins, &ir.StringMatch{
				SafeRegex: &regexStr,
			})
		} else {
			allowOrigins = append(allowOrigins, &ir.StringMatch{
				Exact: (*string)(&origin),
			})
		}
	}

	allowMethods := make([]string, 0, len(corsFilter.AllowMethods))
	for _, method := range corsFilter.AllowMethods {
		allowMethods = append(allowMethods, string(method))
	}

	allowHeaders := make([]string, 0, len(corsFilter.AllowHeaders))
	for _, header := range corsFilter.AllowHeaders {
		allowHeaders = append(allowHeaders, string(header))
	}

	exposeHeaders := make([]string, 0, len(corsFilter.ExposeHeaders))
	for _, header := range corsFilter.ExposeHeaders {
		exposeHeaders = append(exposeHeaders, string(header))
	}

	allowCredentials := ptr.Deref(corsFilter.AllowCredentials, false)
	filterContext.CORS = &ir.CORS{
		AllowOrigins:     allowOrigins,
		AllowMethods:     allowMethods,
		AllowHeaders:     allowHeaders,
		ExposeHeaders:    exposeHeaders,
		MaxAge:           ir.MetaV1DurationPtr(time.Duration(corsFilter.MaxAge) * time.Second),
		AllowCredentials: allowCredentials,
	}
}

// Unresolvable or unsupported filters should be treated like other reference failures:
// (`Accepted` will be set to true, `ResolvedRefs` to false, and traffic that would have
// matched the filter should receive a 500 error.)
// ref: https://gateway-api.sigs.k8s.io/geps/gep-1364/#new-and-updated-conditions
func (t *Translator) processUnresolvedHTTPFilter(errMsg string, filterContext *HTTPFiltersContext) status.Error {
	t.Logger.Info("marking route unresolved due to HTTP filter error", "error", errMsg)
	filterContext.DirectResponse = &ir.CustomResponse{
		StatusCode: new(uint32(500)),
	}
	return status.NewRouteStatusError(
		errors.New(errMsg),
		gwapiv1.RouteReasonUnsupportedValue,
	).WithType(gwapiv1.RouteConditionResolvedRefs)
}

// Unresolvable or unsupported filters should be treated like other reference failures:
// (`Accepted` will be set to true, `ResolvedRefs` to false, and traffic that would have
// matched the filter should receive a 500 error.)
// ref: https://gateway-api.sigs.k8s.io/geps/gep-1364/#new-and-updated-conditions
func (t *Translator) processUnsupportedHTTPFilter(filterType string, filterContext *HTTPFiltersContext) status.Error {
	t.Logger.Info("marking route unsupported due to HTTP filter type", "filterType", filterType)
	filterContext.DirectResponse = &ir.CustomResponse{
		StatusCode: new(uint32(500)),
	}
	return status.NewRouteStatusError(
		fmt.Errorf("unsupported filter type: %s", filterType),
		gwapiv1.RouteReasonUnsupportedValue,
	).WithType(gwapiv1.RouteConditionResolvedRefs)
}

func (t *Translator) processInvalidHTTPFilter(filterType string, filterContext *HTTPFiltersContext, err error) status.Error {
	t.Logger.Info("marking route invalid due to HTTP filter error", "filterType", filterType, "error", err)
	filterContext.DirectResponse = &ir.CustomResponse{
		StatusCode: new(uint32(500)),
	}
	return status.NewRouteStatusError(
		fmt.Errorf("invalid filter %s: %w", filterType, err),
		gwapiv1.RouteReasonUnsupportedValue,
	).WithType(gwapiv1.RouteConditionAccepted)
}

// buildCredentialInjection translates the CredentialInjection of a HTTPRouteFilter into IR.
// The credential is read from the secret referenced by valueRef, or, for OAuth2, the client
// secret is read from the secret referenced by oauth2.clientSecret.
func (t *Translator) buildCredentialInjection(
	hrf *egv1a1.HTTPRouteFilter, filterNs string, resources *resource.Resources, gtwCtx *GatewayContext,
) (*ir.CredentialInjection, error) {
	credential := hrf.Spec.CredentialInjection.Credential
	from := crossNamespaceFrom{
		group:     egv1a1.GroupName,
		kind:      resource.KindHTTPRouteFilter,
		namespace: filterNs,
	}

	secretRef, secretKey := credential.ValueRef, egv1a1.InjectedCredentialKey
	if credential.OAuth2 != nil {
		secretRef, secretKey = &credential.OAuth2.ClientSecret, egv1a1.OIDCClientSecretKey
	}
	if secretRef == nil {
		return nil, errors.New("one of credential.valueRef or credential.oauth2 must be set")
	}

	secret, err := t.validateSecretRef(true, from, *secretRef, resources)
	if err != nil {
		return nil, err
	}
	secretBytes, ok := secret.Data[secretKey]
	if !ok || len(secretBytes) == 0 {
		return nil, fmt.Errorf(
			"credential key %s not found in secret %s/%s",
			secretKey, secret.Namespace, secret.Name)
	}

	injection := &ir.CredentialInjection{
		Name:      irConfigName(hrf),
		Header:    hrf.Spec.CredentialInjection.Header,
		Overwrite: hrf.Spec.CredentialInjection.Overwrite,
	}
	if credential.OAuth2 == nil {
		injection.Credential = secretBytes
		return injection, nil
	}

	oauth2, err := t.buildCredentialInjectionOAuth2(hrf, credential.OAuth2, resources, gtwCtx)
	if err != nil {
		return nil, err
	}
	oauth2.ClientSecret = secretBytes
	injection.OAuth2 = oauth2
	return injection, nil
}

// buildCredentialInjectionOAuth2 translates the OAuth2 credential of a HTTPRouteFilter into IR,
// resolving the token endpoint the same way as the OIDC provider does.
func (t *Translator) buildCredentialInjectionOAuth2(
	hrf *egv1a1.HTTPRouteFilter,
	oauth2 *egv1a1.InjectedOAuth2Credential,
	resources *resource.Resources,
	gtwCtx *GatewayContext,
) (*ir.CredentialInjectionOAuth2, error) {
	var (
		protocol ir.AppProtocol
		rd       *ir.RouteDestination
		traffic  *ir.TrafficFeatures
		err      error
	)

	u, err := url.Parse(oauth2.TokenEndpoint)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "https" {
		protocol = ir.HTTPS
	} else {
		protocol = ir.HTTP
	}

	if len(oauth2.BackendRefs) > 0 {
		if gtwCtx == nil {
			return nil, errors.New("credential.oauth2.backendRefs requires the route to be attached to a Gateway")
		}
		if rd, err = t.translateExtServiceBackendRefs(
			hrf, oauth2.BackendRefs, protocol, resources, gtwCtx, "credentialinjection", 0); err != nil {
			return nil, err
		}
	}

	if err = validateTokenEndpoint(oauth2.TokenEndpoint); err != nil {
		return nil, err
	}

	if traffic, err = translateExtServiceBackendSettings(oauth2.BackendSettings); err != nil {
		return nil, err
	}

	return &ir.CredentialInjectionOAuth2{
		Destination:   rd,
		Traffic:       traffic,
		TokenEndpoint: oauth2.TokenEndpoint,
		ClientID:      oauth2.ClientID,
		Scopes:        oauth2.Scopes,
	}, nil
}
