// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
)

const (
	// KindHTTPRouteFilter is the name of the HTTPRouteFilter kind.
	KindHTTPRouteFilter = "HTTPRouteFilter"

	// InjectedCredentialKey is the key in the secret where the injected credential is stored.
	InjectedCredentialKey = "credential"
)

// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=envoy-gateway,shortName=hrf
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// HTTPRouteFilter is a custom Envoy Gateway HTTPRouteFilter which provides extended
// traffic processing options such as path regex rewrite, direct response and more.
// +genclient
// +genclient:noStatus
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type HTTPRouteFilter struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec defines the desired state of HTTPRouteFilter.
	Spec HTTPRouteFilterSpec `json:"spec"`
}

// HTTPRouteFilterSpec defines the desired state of HTTPRouteFilter.
// +union
// +kubebuilder:validation:XValidation:rule="!has(self.redirect) || (!has(self.urlRewrite) && !has(self.directResponse))",message="redirect cannot be combined with urlRewrite or directResponse"
type HTTPRouteFilterSpec struct {
	// +optional
	URLRewrite *HTTPURLRewriteFilter `json:"urlRewrite,omitempty"`
	// Redirect returns a redirect response with a regex path transformation.
	// Without a Gateway API RequestRedirect filter, the status code defaults to 302
	// and the request scheme, hostname and port are preserved. An optional
	// RequestRedirect filter on the same HTTPRoute rule can override the scheme,
	// hostname, port and status code, but must not specify path. Filter order does
	// not affect the resulting redirect.
	// Only one redirect extension is allowed per rule.
	// Redirect cannot be combined with URL rewriting or direct responses, and is
	// not supported on GRPCRoutes or backendRefs.
	// +optional
	Redirect *HTTPRedirectFilter `json:"redirect,omitempty"`
	// DirectResponse returns a fixed response for matching requests.
	//
	// When this filter is referenced from a GRPCRoute, only a non-2xx status code
	// is supported. gRPC signals success with a grpc-status trailer and a response
	// message, which a direct response cannot produce, so a 2xx status code (which
	// maps to the gRPC OK status) yields an invalid response for gRPC clients. Use a
	// non-2xx status code to deny or block gRPC requests (e.g. 403 maps to
	// PERMISSION_DENIED, 404 to UNIMPLEMENTED, 429/503 to UNAVAILABLE).
	//
	// +optional
	DirectResponse *HTTPDirectResponseFilter `json:"directResponse,omitempty"`
	// +optional
	CredentialInjection *HTTPCredentialInjectionFilter `json:"credentialInjection,omitempty"`
	// RequestMirror defines configuration for request mirroring modifiers.
	// This configuration works together with the Gateway API RequestMirror filter
	// on the attached HTTPRoute rule.
	//
	// +optional
	RequestMirror *HTTPRequestMirrorFilter `json:"requestMirror,omitempty"`
	// GRPCJSONTranscoder converts a JSON/HTTP request to a gRPC request, and the gRPC
	// response back to JSON.
	//
	// It can only be used in the rule filters of an HTTPRoute. It is not supported in a
	// GRPCRoute or in the filters of a backendRef.
	//
	// +optional
	GRPCJSONTranscoder *GRPCJSONTranscoder `json:"grpcJSONTranscoder,omitempty"`
	// Matches defines additional matching criteria for the HTTPRoute rule.
	// As with HTTPRouteRule.Matches, the rule is matched if any one match applies.
	// When both HTTPRouteRule.Matches and HTTPRouteFilter.Matches are set, the
	// effective matching is the logical AND of the two sets.
	//
	// +optional
	// +kubebuilder:validation:MaxItems=8
	Matches []HTTPRouteMatchFilter `json:"matches,omitempty"`
	// BackendPriority sets the Envoy locality priority of the endpoints belonging to the
	// backendRef this filter is attached to, enabling priority-based failover between the
	// backendRefs of a single route rule. 0 is the highest priority.
	//
	// Envoy sends traffic to the lowest priority value that has enough healthy endpoints,
	// and only spills over to the next value as that health degrades. It is highly
	// recommended to configure active or passive health checks so that failover can be
	// detected when the higher priority backends become unhealthy.
	//
	// This overrides the priority derived from the referenced Backend's fallback field.
	// For additional details, see
	// https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/load_balancing/priority
	//
	// This filter is only valid when referenced from a backendRef's filters. Referencing it
	// from a route rule's filters is rejected: a rule-level filter applies uniformly to every
	// backendRef of the rule, and a uniform priority carries no failover meaning.
	//
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=128
	BackendPriority *int32 `json:"backendPriority,omitempty"`
}

// HTTPRedirectFilter defines a redirect with a regex path transformation.
type HTTPRedirectFilter struct {
	// Path transforms the path in the redirect Location header using RE2 matching
	// and substitution. The query string is preserved. Capture groups use backslash
	// references such as \1, not $1. All matching portions are replaced.
	// If the pattern does not match, the path is unchanged but the redirect still
	// occurs. Constrain the HTTPRoute matches to avoid redirecting to the same URL.
	// An optional native RequestRedirect can override the scheme, hostname, port
	// and status code.
	// Substitution must be non-empty and must not contain NUL, CR, LF, '?' or '#'.
	// +kubebuilder:validation:Required
	// +kubebuilder:validation:XValidation:rule="!has(self.replaceRegexMatch) || size(self.replaceRegexMatch.substitution) > 0",message="redirect substitution must not be empty"
	Path HTTPPathModifier `json:"path"`
}

// HTTPURLRewriteFilter define rewrites of HTTP URL components such as path and host
type HTTPURLRewriteFilter struct {
	// Hostname is the value to be used to replace the Host header value during
	// forwarding.
	//
	// +optional
	Hostname *HTTPHostnameModifier `json:"hostname,omitempty"`
	// Path defines a path rewrite.
	//
	// +optional
	Path *HTTPPathModifier `json:"path,omitempty"`
	// AppendXForwardedHost controls whether the original Host header value is
	// appended to the X-Forwarded-Host header when hostname rewriting is configured.
	// Defaults to true for backward compatibility.
	//
	// +optional
	AppendXForwardedHost *bool `json:"appendXForwardedHost,omitempty"`
}

// HTTPDirectResponseFilter defines the configuration to return a fixed response.
type HTTPDirectResponseFilter struct {
	// Content Type of the direct response. This will be set in the Content-Type header.
	//
	// +optional
	ContentType *string `json:"contentType,omitempty"`

	// Body of the direct response.
	// Supports Envoy command operators for dynamic content (see https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators).
	// +optional
	Body *CustomResponseBody `json:"body,omitempty"`

	// Status Code of the HTTP response
	// If unset, defaults to 200.
	// Note: when this filter is referenced from a GRPCRoute, a 2xx status code
	// (including the default 200) is rejected; a non-2xx status code must be set.
	// +optional
	StatusCode *int `json:"statusCode,omitempty"`

	// Header defines the headers of the direct response.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!has(self.remove) || size(self.remove) == 0",message="header.remove is not supported for DirectResponse"
	Header *gwapiv1.HTTPHeaderFilter `json:"header,omitempty"`
}

// HTTPPathModifierType defines the type of path redirect or rewrite.
type HTTPPathModifierType string

const (
	// RegexHTTPPathModifier This type of modifier indicates that the portions of the path that match the specified
	//  regex would be substituted with the specified substitution value
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/type/matcher/v3/regex.proto#type-matcher-v3-regexmatchandsubstitute
	RegexHTTPPathModifier HTTPPathModifierType = "ReplaceRegexMatch"
)

// HTTPPathModifierType defines the type of Hostname rewrite.
type HTTPHostnameModifierType string

const (
	// HeaderHTTPHostnameModifier indicates that the Host header value would be replaced with the value of the header specified in header.
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-host-rewrite-header
	HeaderHTTPHostnameModifier HTTPHostnameModifierType = "Header"
	// BackendHTTPHostnameModifier indicates that the Host header value would be replaced by the DNS name of the backend if it exists.
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-auto-host-rewrite
	BackendHTTPHostnameModifier HTTPHostnameModifierType = "Backend"
	// PathRegexHTTPHostnameModifier indicates that the Host header value would be rewritten by applying a regex
	// match and substitution to the request path.
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-host-rewrite-path-regex
	PathRegexHTTPHostnameModifier HTTPHostnameModifierType = "PathRegex"
)

type ReplaceRegexMatch struct {
	// Pattern matches a regular expression against the value of the HTTP Path.The regex string must
	// adhere to the syntax documented in https://github.com/google/re2/wiki/Syntax.
	// +kubebuilder:validation:MinLength=1
	Pattern string `json:"pattern"`
	// Substitution is an expression that replaces the matched portion.The expression may include numbered
	// capture groups that adhere to syntax documented in https://github.com/google/re2/wiki/Syntax.
	Substitution string `json:"substitution"`
}

// HostnamePathRegexRewrite defines a hostname rewrite computed from the request path using regex.
type HostnamePathRegexRewrite struct {
	// Pattern matches a regular expression against the value of the HTTP Path. The regex string must
	// adhere to the syntax documented in https://github.com/google/re2/wiki/Syntax.
	// +kubebuilder:validation:MinLength=1
	Pattern string `json:"pattern"`
	// Substitution is an expression that replaces the matched portion. The expression may include numbered
	// capture groups that adhere to syntax documented in https://github.com/google/re2/wiki/Syntax.
	//
	// The resulting value is used as the upstream Host header and should be constrained to a valid
	// DNS hostname by using explicit regex capture groups in Pattern.
	//
	// The NUL, CR, and LF characters are not allowed: they are invalid in an HTTP header value and are
	// rejected by the Envoy proto (well_known_regex HTTP_HEADER_VALUE), which would otherwise cause the
	// generated configuration to be rejected by the data plane.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^[^\r\n\x00]*$`
	Substitution string `json:"substitution"`
}

// +kubebuilder:validation:XValidation:rule="self.type == 'ReplaceRegexMatch' ? has(self.replaceRegexMatch) : !has(self.replaceRegexMatch)",message="If HTTPPathModifier type is ReplaceRegexMatch, replaceRegexMatch field needs to be set."
type HTTPPathModifier struct {
	// +kubebuilder:validation:Enum=ReplaceRegexMatch
	// +kubebuilder:validation:Required
	Type HTTPPathModifierType `json:"type"`
	// ReplaceRegexMatch defines a path regex rewrite. The path portions matched by the regex pattern are replaced by the defined substitution.
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-regex-rewrite
	// Some examples:
	// (1) replaceRegexMatch:
	//       pattern: ^/service/([^/]+)(/.*)$
	//       substitution: \2/instance/\1
	//     Would transform /service/foo/v1/api into /v1/api/instance/foo.
	// (2) replaceRegexMatch:
	//       pattern: one
	//       substitution: two
	//     Would transform /xxx/one/yyy/one/zzz into /xxx/two/yyy/two/zzz.
	// (3) replaceRegexMatch:
	//       pattern: ^(.*?)one(.*)$
	//       substitution: \1two\2
	//     Would transform /xxx/one/yyy/one/zzz into /xxx/two/yyy/one/zzz.
	// (3) replaceRegexMatch:
	//       pattern: (?i)/xxx/
	//       substitution: /yyy/
	//     Would transform path /aaa/XxX/bbb into /aaa/yyy/bbb (case-insensitive).
	// +optional
	ReplaceRegexMatch *ReplaceRegexMatch `json:"replaceRegexMatch,omitempty"`
}

// +kubebuilder:validation:XValidation:message="header must be nil if the type is not Header",rule="!(has(self.header) && self.type != 'Header')"
// +kubebuilder:validation:XValidation:message="header must be specified for Header type",rule="!(!has(self.header) && self.type == 'Header')"
// +kubebuilder:validation:XValidation:message="pathRegex must be nil if the type is not PathRegex",rule="!(has(self.pathRegex) && self.type != 'PathRegex')"
// +kubebuilder:validation:XValidation:message="pathRegex must be specified for PathRegex type",rule="!(!has(self.pathRegex) && self.type == 'PathRegex')"
type HTTPHostnameModifier struct {
	// +kubebuilder:validation:Enum=Header;Backend;PathRegex
	// +kubebuilder:validation:Required
	Type HTTPHostnameModifierType `json:"type"`

	// Header is the name of the header whose value would be used to rewrite the Host header
	// +optional
	Header *string `json:"header,omitempty"`

	// PathRegex defines a regex match and substitution applied to the request path to compute
	// the rewritten Host header.
	// For example, with:
	// pathRegex:
	//   pattern: "^/tenant/([a-z0-9-]+)/.*"
	//   substitution: "\\1.example.internal"
	// a request to "http://foo.bar.com/tenant/tenant1/api/v1" has its upstream Host header rewritten
	// to "tenant1.example.internal" (the request path "/tenant/tenant1/api/v1" is preserved).
	//
	// +optional
	PathRegex *HostnamePathRegexRewrite `json:"pathRegex,omitempty"`
}

// HTTPRequestMirrorFilter defines configuration for request mirroring modifiers.
type HTTPRequestMirrorFilter struct {
	// Hostname defines the configuration to rewrite the Host header for mirrored requests.
	//
	// +optional
	Hostname *RequestMirrorHostnameModifier `json:"hostname,omitempty"`
}

// RequestMirrorHostnameModifierType defines the type of hostname rewrite for mirrored requests.
type RequestMirrorHostnameModifierType string

const (
	// RequestMirrorHostnameModifierBackend indicates that the Host header value
	// will be replaced by the FQDN of the mirror backend.
	RequestMirrorHostnameModifierBackend RequestMirrorHostnameModifierType = "Backend"

	// RequestMirrorHostnameModifierLiteral indicates that the Host header value
	// will be replaced by a fixed literal string.
	RequestMirrorHostnameModifierLiteral RequestMirrorHostnameModifierType = "Literal"
)

// +kubebuilder:validation:XValidation:message="literal must be nil if the type is not Literal",rule="!(has(self.literal) && self.type != 'Literal')"
// +kubebuilder:validation:XValidation:message="literal must be specified for Literal type",rule="!(!has(self.literal) && self.type == 'Literal')"
type RequestMirrorHostnameModifier struct {
	// Type defines the type of hostname rewrite.
	// +kubebuilder:validation:Enum=Backend;Literal
	// +kubebuilder:validation:Required
	Type RequestMirrorHostnameModifierType `json:"type"`

	// Literal specifies a fixed hostname to rewrite the Host header to.
	// Required when Type is "Literal". Must be empty when Type is "Backend".
	// Note: gwapiv1.PreciseHostname already carries MinLength=1, MaxLength=253,
	// and RFC 1123 pattern validation, which automatically flow into the generated CRD.
	// +optional
	Literal *gwapiv1.PreciseHostname `json:"literal,omitempty"`
}

// HTTPCredentialInjectionFilter defines the configuration to inject credentials into the request.
// This is useful when the backend service requires credentials in the request, and the original
// request does not contain them. The filter can inject credentials into the request before forwarding
// it to the backend service.
//
// +kubebuilder:validation:XValidation:rule="!(has(self.credential.oauth2) && has(self.header))",message="header cannot be set when credential.oauth2 is set, the OAuth2 access token is always injected into the Authorization header"
type HTTPCredentialInjectionFilter struct {
	// Header is the name of the header where the credentials are injected.
	// If not specified, the credentials are injected into the Authorization header.
	// It cannot be set when credential.oauth2 is set.
	// +optional
	Header *string `json:"header,omitempty"`

	// Whether to overwrite the value or not if the injected headers already exist.
	// If not specified, the default value is false.
	// +optional
	Overwrite *bool `json:"overwrite"`

	// Credential is the credential to be injected.
	Credential InjectedCredential `json:"credential"`
}

// InjectedCredential defines the credential to be injected.
// Exactly one of valueRef or oauth2 must be set.
//
// +kubebuilder:validation:XValidation:rule="has(self.valueRef) != has(self.oauth2)",message="exactly one of valueRef or oauth2 must be set"
type InjectedCredential struct {
	// ValueRef is a reference to the secret containing the credentials to be injected.
	// This is an Opaque secret. The credential should be stored in the key
	// "credential", and the value should be the credential to be injected.
	// For example, for basic authentication, the value should be "Basic <base64 encoded username:password>".
	// for bearer token, the value should be "Bearer <token>".
	//
	// +optional
	ValueRef *gwapiv1.SecretObjectReference `json:"valueRef,omitempty"`

	// OAuth2 configures Envoy to retrieve an OAuth2 access token from an authorization server
	// with the Client Credentials Grant flow, and to inject it into the Authorization header as
	// a bearer token. Envoy refreshes the token before it expires.
	//
	// The upstream Envoy API for this credential is marked as work in progress, so its
	// behavior may change in future Envoy releases.
	//
	// +optional
	OAuth2 *InjectedOAuth2Credential `json:"oauth2,omitempty"`
}

// InjectedOAuth2Credential defines an OAuth2 access token retrieved with the
// [Client Credentials Grant](https://datatracker.ietf.org/doc/html/rfc6749#section-4.4) flow.
//
// BackendRefs is used to specify the address of the token endpoint.
// If the BackendRefs is not specified, the TokenEndpoint field is used to determine the address of the token endpoint.
//
// TLS configuration can be specified in a BackendTLSConfig resource and target the BackendRefs.
//
// Other settings for the connection to the token endpoint can be specified in the BackendSettings resource.
//
// +kubebuilder:validation:XValidation:rule="!has(self.backendRef)",message="BackendRefs must be used, backendRef is not supported."
// +kubebuilder:validation:XValidation:rule="has(self.backendSettings)? (has(self.backendSettings.retry)?(has(self.backendSettings.retry.perRetry)? !has(self.backendSettings.retry.perRetry.timeout):true):true):true",message="Retry timeout is not supported."
// +kubebuilder:validation:XValidation:rule="has(self.backendSettings)? (has(self.backendSettings.retry)?(has(self.backendSettings.retry.retryOn)? !has(self.backendSettings.retry.retryOn.httpStatusCodes):true):true):true",message="HTTPStatusCodes is not supported."
type InjectedOAuth2Credential struct {
	// +optional
	BackendCluster `json:",inline"`

	// TokenEndpoint is the URL of the authorization server's token endpoint.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:Pattern=`^https?://[^/?#]+`
	TokenEndpoint string `json:"tokenEndpoint"`

	// ClientID is the client identifier issued to the client by the authorization server.
	//
	// +kubebuilder:validation:MinLength=1
	ClientID string `json:"clientID"`

	// ClientSecret is a reference to the secret containing the OAuth2 client secret.
	// This is an Opaque secret. The client secret should be stored in the key
	// "client-secret".
	ClientSecret gwapiv1.SecretObjectReference `json:"clientSecret"`

	// Scopes is a list of OAuth2 scopes to request from the authorization server.
	//
	// +optional
	Scopes []string `json:"scopes,omitempty"`
}

// HTTPRouteMatchFilter defines additional matching criteria for the HTTPRoute rule.
// At least one matcher must be specified.
//
// +kubebuilder:validation:MinProperties=1
type HTTPRouteMatchFilter struct {
	// Cookies is a list of cookie matchers evaluated against the HTTP request.
	// All specified matchers must match.
	//
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Cookies []HTTPCookieMatch `json:"cookies,omitempty"`
}

// CookieMatchType specifies the semantics of how cookie values should be compared.
// Valid CookieMatchType values are "Exact" and "RegularExpression".
//
// +kubebuilder:validation:Enum=Exact;RegularExpression
type CookieMatchType string

// CookieMatchType constants.
const (
	// CookieMatchExact matches the exact value of the cookie.
	CookieMatchExact CookieMatchType = "Exact"
	// CookieMatchRegularExpression matches a regular expression against the value of the cookie.
	// The regex string must adhere to the syntax documented in https://github.com/google/re2/wiki/Syntax.
	CookieMatchRegularExpression CookieMatchType = "RegularExpression"
)

// HTTPCookieMatch defines how to match a single cookie.
type HTTPCookieMatch struct {
	// Type specifies how to match against the value of the cookie.
	//
	// +optional
	// +kubebuilder:default=Exact
	Type *CookieMatchType `json:"type,omitempty"`

	// Name is the cookie name to evaluate.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	Name string `json:"name"`

	// Value is the cookie value to be matched.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=4096
	Value string `json:"value"`
}

//+kubebuilder:object:root=true

// HTTPRouteFilterList contains a list of HTTPRouteFilter resources.
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type HTTPRouteFilterList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []HTTPRouteFilter `json:"items"`
}

func init() {
	localSchemeBuilder.Register(&HTTPRouteFilter{}, &HTTPRouteFilterList{})
}
