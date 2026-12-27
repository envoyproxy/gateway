// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
)

const (
	// KindClientTrafficPolicy is the name of the ClientTrafficPolicy kind.
	KindClientTrafficPolicy = "ClientTrafficPolicy"
)

// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=envoy-gateway,shortName=ctp
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// ClientTrafficPolicy allows the user to configure the behavior of the connection
// between the downstream client and Envoy Proxy listener.
// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type ClientTrafficPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec defines the desired state of ClientTrafficPolicy.
	Spec ClientTrafficPolicySpec `json:"spec"`

	// Status defines the current status of ClientTrafficPolicy.
	Status gwapiv1.PolicyStatus `json:"status,omitempty"`
}

// ClientTrafficPolicySpec defines the desired state of ClientTrafficPolicy.
//
// +kubebuilder:validation:XValidation:rule="(has(self.targetRef) && !has(self.targetRefs)) || (!has(self.targetRef) && has(self.targetRefs)) || (has(self.targetSelectors) && self.targetSelectors.size() > 0) ", message="either targetRef or targetRefs must be used"
// +kubebuilder:validation:XValidation:rule="has(self.targetRef) ? self.targetRef.group == 'gateway.networking.k8s.io' : true", message="this policy can only have a targetRef.group of gateway.networking.k8s.io"
// +kubebuilder:validation:XValidation:rule="has(self.targetRef) ? self.targetRef.kind in ['Gateway', 'ListenerSet'] : true", message="this policy can only have a targetRef.kind of Gateway or ListenerSet"
// +kubebuilder:validation:XValidation:rule="has(self.targetRefs) ? self.targetRefs.all(ref, ref.group == 'gateway.networking.k8s.io') : true", message="this policy can only have a targetRefs[*].group of gateway.networking.k8s.io"
// +kubebuilder:validation:XValidation:rule="has(self.targetRefs) ? self.targetRefs.all(ref, ref.kind in ['Gateway', 'ListenerSet']) : true", message="this policy can only have a targetRefs[*].kind of Gateway or ListenerSet"
type ClientTrafficPolicySpec struct {
	PolicyTargetReferences `json:",inline"`

	// TcpKeepalive settings associated with the downstream client connection.
	// If defined, sets SO_KEEPALIVE on the listener socket to enable TCP Keepalives.
	// Disabled by default.
	//
	// +optional
	TCPKeepalive *TCPKeepalive `json:"tcpKeepalive,omitempty"`
	// EnableProxyProtocol interprets the ProxyProtocol header and adds the
	// Client Address into the X-Forwarded-For header.
	// Note Proxy Protocol must be present when this field is set, else the connection
	// is closed.
	//
	// Deprecated: Use ProxyProtocol instead. This field will be removed in v1.11.
	//
	// +optional
	EnableProxyProtocol *bool `json:"enableProxyProtocol,omitempty"`
	// ProxyProtocol configures the Proxy Protocol settings. When configured,
	// the Proxy Protocol header will be interpreted and the Client Address
	// will be added into the X-Forwarded-For header.
	// If both EnableProxyProtocol and ProxyProtocol are set, ProxyProtocol takes precedence.
	//
	// +optional
	ProxyProtocol *ProxyProtocolSettings `json:"proxyProtocol,omitempty"`
	// ClientIPDetectionSettings provides configuration for determining the original client IP address for requests.
	//
	// +optional
	ClientIPDetection *ClientIPDetectionSettings `json:"clientIPDetection,omitempty"`
	// TLS settings configure TLS termination settings with the downstream client.
	//
	// +optional
	TLS *ClientTLSSettings `json:"tls,omitempty"`
	// Path enables managing how the incoming path set by clients can be normalized.
	//
	// +optional
	Path *PathSettings `json:"path,omitempty"`
	// HeaderSettings provides configuration for header management.
	//
	// +optional
	Headers *HeaderSettings `json:"headers,omitempty"`
	// Timeout settings for the client connections.
	//
	// +optional
	Timeout *ClientTimeout `json:"timeout,omitempty"`
	// Connection includes client connection settings.
	//
	// +optional
	Connection *ClientConnection `json:"connection,omitempty"`
	// HTTP1 provides HTTP/1 configuration on the listener.
	//
	// +optional
	HTTP1 *HTTP1Settings `json:"http1,omitempty"`
	// HTTP2 provides HTTP/2 configuration on the listener.
	//
	// +optional
	HTTP2 *HTTP2Settings `json:"http2,omitempty"`
	// HTTP3 provides HTTP/3 configuration on the listener.
	//
	// +optional
	HTTP3 *HTTP3Settings `json:"http3,omitempty"`
	// GRPC provides gRPC configuration on the listener.
	//
	// +optional
	GRPC *GRPCSettings `json:"grpc,omitempty"`
	// HealthCheck provides configuration for determining whether the HTTP/HTTPS listener is healthy.
	//
	// +optional
	HealthCheck *HealthCheckSettings `json:"healthCheck,omitempty"`
	// Scheme configures how the :scheme pseudo-header is set for requests forwarded to backends.
	//
	// - Preserve (default): Preserves the :scheme from the original client request.
	//   Use this when backends need to know the original client scheme for URL generation or redirects.
	//
	// - MatchBackend: Sets the :scheme to match the backend transport protocol.
	//   If the backend uses TLS, the scheme is "https", otherwise "http".
	//   Use this when backends require the scheme to match the actual transport protocol,
	//   such as strictly HTTPS services that validate the :scheme header.
	//
	// +optional
	Scheme *SchemeHeaderTransform `json:"scheme,omitempty"`
	// IPTagging configures Envoy's IP Tagging HTTP filter to match incoming requests
	// against CIDR ranges and tag them with a header for downstream processing.
	//
	// +optional
	IPTagging *IPTagging `json:"ipTagging,omitempty"`
}

// HeaderSettings provides configuration options for headers on the listener.
//
// +kubebuilder:validation:XValidation:rule="!(has(self.preserveXRequestID) && has(self.requestID))",message="preserveXRequestID and requestID cannot both be set."
type HeaderSettings struct {
	// EnableEnvoyHeaders configures Envoy Proxy to add the "X-Envoy-" headers to requests
	// and responses.
	// +optional
	EnableEnvoyHeaders *bool `json:"enableEnvoyHeaders,omitempty"`

	// DisableRateLimitHeaders configures Envoy Proxy to omit the "X-RateLimit-" response headers
	// when rate limiting is enabled.
	// +optional
	DisableRateLimitHeaders *bool `json:"disableRateLimitHeaders,omitempty"`

	// DisableRetryAfterHeader configures Envoy Proxy to omit the "Retry-After" response header
	// on rate-limited 429 responses.
	// +optional
	DisableRetryAfterHeader *bool `json:"disableRetryAfterHeader,omitempty"`

	// XForwardedClientCert configures how Envoy Proxy handle the x-forwarded-client-cert (XFCC) HTTP header.
	//
	// x-forwarded-client-cert (XFCC) is an HTTP header used to forward the certificate
	// information of part or all of the clients or proxies that a request has flowed through,
	// on its way from the client to the server.
	//
	// Envoy proxy may choose to sanitize/append/forward the XFCC header before proxying the request.
	//
	// If not set, the default behavior is sanitizing the XFCC header.
	// +optional
	XForwardedClientCert *XForwardedClientCert `json:"xForwardedClientCert,omitempty"`

	// WithUnderscoresAction configures the action to take when an HTTP header with underscores
	// is encountered. The default action is to reject the request.
	// +optional
	WithUnderscoresAction *WithUnderscoresAction `json:"withUnderscoresAction,omitempty"`

	// PreserveXRequestID configures Envoy to keep the X-Request-ID header if passed for a request that is edge
	// (Edge request is the request from external clients to front Envoy) and not reset it, which is the current Envoy behaviour.
	// Defaults to false and cannot be combined with RequestID.
	//
	// Deprecated: use RequestID=PreserveOrGenerate instead. This field will be removed in v1.11.
	//
	// +optional
	PreserveXRequestID *bool `json:"preserveXRequestID,omitempty"`

	// RequestID configures Envoy's behavior for handling the `X-Request-ID` header.
	// When omitted default behavior is `Generate` which builds the `X-Request-ID` for every request
	//  and ignores pre-existing values from the edge.
	// (An "edge request" refers to a request from an external client to the Envoy entrypoint.)
	//
	// +optional
	RequestID *RequestIDAction `json:"requestID,omitempty"`

	// EarlyRequestHeaders defines settings for early request header modification, before envoy performs
	// routing, tracing and built-in header manipulation.
	//
	// +optional
	EarlyRequestHeaders *HTTPHeaderFilter `json:"earlyRequestHeaders,omitempty"`

	// LateResponseHeaders defines settings for global response header modification.
	//
	// +optional
	LateResponseHeaders *HTTPHeaderFilter `json:"lateResponseHeaders,omitempty"`

	// Host enables managing how the Host/Authority header set by clients can be normalized.
	//
	// +optional
	Host *HostSettings `json:"host,omitempty"`

	// MaxRequestHeaderLimit provides configuration for the maximum size of the
	// request headers allowed for incoming connections, mapping to the Envoy
	// `max_request_headers_kb` HTTP connection manager setting. Requests whose
	// headers exceed this limit receive a 431 (Request Header Fields Too Large)
	// response. The value is rounded up to the nearest KiB, must be at least 1Ki,
	// and cannot exceed 8192Ki (the maximum Envoy supports).
	// For example, 60Ki, 96Ki, 128Ki etc.
	// Note that when the suffix is not provided, the value is interpreted as bytes.
	// Default: 60Ki bytes.
	//
	// +kubebuilder:validation:XIntOrString
	// +kubebuilder:validation:Pattern="^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$"
	// +optional
	MaxRequestHeaderLimit *resource.Quantity `json:"maxRequestHeaderLimit,omitempty"`
}

// WithUnderscoresAction configures the action to take when an HTTP header with underscores
// is encountered.
// +kubebuilder:validation:Enum=Allow;RejectRequest;DropHeader
type WithUnderscoresAction string

const (
	// WithUnderscoresActionAllow allows headers with underscores to be passed through.
	WithUnderscoresActionAllow WithUnderscoresAction = "Allow"
	// WithUnderscoresActionRejectRequest rejects the client request. HTTP/1 requests are rejected with
	// the 400 status. HTTP/2 requests end with the stream reset.
	WithUnderscoresActionRejectRequest WithUnderscoresAction = "RejectRequest"
	// WithUnderscoresActionDropHeader drops the client header with name containing underscores. The header
	// is dropped before the filter chain is invoked and as such filters will not see
	// dropped headers.
	WithUnderscoresActionDropHeader WithUnderscoresAction = "DropHeader"
)

// RequestIDAction configures Envoy's behavior for handling the `X-Request-ID` header at the edge.
// An "edge request" refers to a request from an external client to the Envoy entrypoint.
//
// +kubebuilder:validation:Enum=PreserveOrGenerate;Preserve;Generate;Disable
type RequestIDAction string

const (
	// Preserve `X-Request-ID` if already present or generate if empty
	RequestIDActionPreserveOrGenerate RequestIDAction = "PreserveOrGenerate"
	// Preserve `X-Request-ID` if already present, do not generate when empty
	RequestIDActionPreserve RequestIDAction = "Preserve"
	// Always generate `X-Request-ID` header, do not preserve `X-Request-ID`
	// header if it exists. This is the default behavior.
	RequestIDActionGenerate RequestIDAction = "Generate"
	// Do not preserve or generate `X-Request-ID` header
	RequestIDActionDisable RequestIDAction = "Disable"
)

// XForwardedClientCert configures how Envoy Proxy handle the x-forwarded-client-cert (XFCC) HTTP header.
// +kubebuilder:validation:XValidation:rule="(has(self.certDetailsToAdd) && self.certDetailsToAdd.size() > 0) ? (self.mode == 'AppendForward' || self.mode == 'SanitizeSet') : true",message="certDetailsToAdd can only be set when mode is AppendForward or SanitizeSet"
type XForwardedClientCert struct {
	// Mode defines how XFCC header is handled by Envoy Proxy.
	// If not set, the default mode is `Sanitize`.
	// +optional
	Mode *XFCCForwardMode `json:"mode,omitempty"`

	// CertDetailsToAdd specifies the fields in the client certificate to be forwarded in the XFCC header.
	//
	// Hash(the SHA 256 digest of the current client certificate) and By(the Subject Alternative Name)
	// are always included if the client certificate is forwarded.
	//
	// This field is only applicable when the mode is set to `AppendForward` or
	// `SanitizeSet` and the client connection is mTLS.
	// +kubebuilder:validation:MaxItems=6
	// +optional
	CertDetailsToAdd []XFCCCertData `json:"certDetailsToAdd,omitempty"`
}

// XFCCForwardMode defines how XFCC header is handled by Envoy Proxy.
// +kubebuilder:validation:Enum=Sanitize;ForwardOnly;AppendForward;SanitizeSet;AlwaysForwardOnly
type XFCCForwardMode string

const (
	// XFCCForwardModeSanitize removes the XFCC header from the request. This is the default mode.
	XFCCForwardModeSanitize XFCCForwardMode = "Sanitize"

	// XFCCForwardModeForwardOnly forwards the XFCC header in the request if the client connection is mTLS.
	XFCCForwardModeForwardOnly XFCCForwardMode = "ForwardOnly"

	// XFCCForwardModeAppendForward appends the client certificate information to the request’s XFCC header and forward it if the client connection is mTLS.
	XFCCForwardModeAppendForward XFCCForwardMode = "AppendForward"

	// XFCCForwardModeSanitizeSet resets the XFCC header with the client certificate information and forward it if the client connection is mTLS.
	// The existing certificate information in the XFCC header is removed.
	XFCCForwardModeSanitizeSet XFCCForwardMode = "SanitizeSet"

	// XFCCForwardModeAlwaysForwardOnly always forwards the XFCC header in the request, regardless of whether the client connection is mTLS.
	XFCCForwardModeAlwaysForwardOnly XFCCForwardMode = "AlwaysForwardOnly"
)

// XFCCCertData specifies the fields in the client certificate to be forwarded in the XFCC header.
// +kubebuilder:validation:Enum=Subject;Cert;Chain;DNS;URI;Issuer
type XFCCCertData string

const (
	// XFCCCertDataSubject is the Subject field of the current client certificate.
	XFCCCertDataSubject XFCCCertData = "Subject"
	// XFCCCertDataCert is the entire client certificate in URL encoded PEM format.
	XFCCCertDataCert XFCCCertData = "Cert"
	// XFCCCertDataChain is the entire client certificate chain (including the leaf certificate) in URL encoded PEM format.
	XFCCCertDataChain XFCCCertData = "Chain"
	// XFCCCertDataDNS is the DNS type Subject Alternative Name field of the current client certificate.
	XFCCCertDataDNS XFCCCertData = "DNS"
	// XFCCCertDataURI is the URI type Subject Alternative Name field of the current client certificate.
	XFCCCertDataURI XFCCCertData = "URI"
	// XFCCCertDataIssuer is the Issuer field of the current client certificate.
	XFCCCertDataIssuer XFCCCertData = "Issuer"
)

// ClientIPDetectionSettings provides configuration for determining the original client IP address for requests.
//
// Exactly one of XForwardedFor, CustomHeader, or DirectSourceIP must be set.
// +kubebuilder:validation:XValidation:rule="[has(self.xForwardedFor), has(self.customHeader), has(self.directSourceIP)].filter(x, x).size() == 1",message="exactly one of xForwardedFor, customHeader, or directSourceIP must be set"
type ClientIPDetectionSettings struct {
	// XForwardedForSettings provides configuration for using X-Forwarded-For headers for determining the client IP address.
	//
	// +optional
	XForwardedFor *XForwardedForSettings `json:"xForwardedFor,omitempty"`
	// CustomHeader provides configuration for determining the client IP address for a request based on
	// a trusted custom HTTP header. This uses the custom_header original IP detection extension.
	// Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/http/original_ip_detection/custom_header/v3/custom_header.proto
	// for more details.
	//
	// +optional
	CustomHeader *CustomHeaderExtensionSettings `json:"customHeader,omitempty"`
	// DirectSourceIP configures the geoip filter to use the downstream connection
	// source address (the TCP peer of the connection terminated by Envoy) as the client IP.
	//
	// Use this in L4-transparent topologies where a load balancer preserves the original
	// client source IP at TCP level and does not populate XFF or a custom header — for
	// example, AWS NLB with target-type=instance + externalTrafficPolicy=Local, or
	// Azure Standard Load Balancer.
	//
	// Mutually exclusive with XForwardedFor and CustomHeader.
	//
	// +optional
	DirectSourceIP *DirectSourceIPSettings `json:"directSourceIP,omitempty"`
}

// DirectSourceIPSettings configures client IP detection from the downstream
// connection source address. It currently has no fields; its presence opts the listener
// into using the TCP peer address as the client IP.
type DirectSourceIPSettings struct{}

// XForwardedForSettings provides configuration for using X-Forwarded-For headers for determining the client IP address.
// Refer to https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_conn_man/headers#x-forwarded-for
// for more details.
// +kubebuilder:validation:XValidation:rule="(has(self.numTrustedHops) && !has(self.trustedCIDRs)) || (!has(self.numTrustedHops) && has(self.trustedCIDRs))", message="only one of numTrustedHops or trustedCIDRs must be set"
type XForwardedForSettings struct {
	// NumTrustedHops specifies how many trusted hops to count from the rightmost side of
	// the X-Forwarded-For (XFF) header when determining the original client’s IP address.
	//
	// If NumTrustedHops is set to N, the client IP is taken from the Nth address from the
	// right end of the XFF header.
	//
	// Example:
	//   XFF = "203.0.113.128, 203.0.113.10, 203.0.113.1"
	//   NumTrustedHops = 2
	//   → Trusted client address = 203.0.113.10
	//
	// Only one of NumTrustedHops or TrustedCIDRs should be configured.
	// +optional
	NumTrustedHops *uint32 `json:"numTrustedHops,omitempty"`

	// TrustedCIDRs is a list of CIDR ranges to trust when evaluating
	// the remote IP address to determine the original client’s IP address.
	// When the remote IP address matches a trusted CIDR and the x-forwarded-for header was sent,
	// each entry in the x-forwarded-for header is evaluated from right to left
	// and the first public non-trusted address is used as the original client address.
	// If all addresses in x-forwarded-for are within the trusted list, the first (leftmost) entry is used.
	// Only one of NumTrustedHops and TrustedCIDRs must be set.
	//
	// +optional
	// +kubebuilder:validation:MinItems=1
	TrustedCIDRs []CIDR `json:"trustedCIDRs,omitempty"`

	// DisableXForwardedForAppend configures Envoy Proxy to stop appending the downstream address
	// to the X-Forwarded-For header.
	//
	// This only disables the automatic append behavior. It does not remove or sanitize
	// an incoming X-Forwarded-For header.
	// +optional
	DisableXForwardedForAppend *bool `json:"disableXForwardedForAppend,omitempty"`
}

// CustomHeaderExtensionSettings provides configuration for determining the client IP address for a request based on
// a trusted custom HTTP header. This uses the the custom_header original IP detection extension.
// Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/http/original_ip_detection/custom_header/v3/custom_header.proto
// for more details.
type CustomHeaderExtensionSettings struct {
	// Name of the header containing the original downstream remote address, if present.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern="^[A-Za-z0-9-]+$"
	//
	Name string `json:"name"`
	// FailClosed is a switch used to control the flow of traffic when client IP detection
	// fails. If set to true, the listener will respond with 403 Forbidden when the client
	// IP address cannot be determined.
	//
	// +optional
	FailClosed *bool `json:"failClosed,omitempty"`
}

// HTTP3Settings provides HTTP/3 configuration on the listener.
type HTTP3Settings struct {
	// AdvertisedPort specifies the port advertised to clients in the HTTP/3
	// `alt-svc` response header. It does not change the listener or Service port.
	// If unset, the Gateway listener port is advertised.
	//
	// +optional
	// +kubebuilder:validation:XValidation:rule="self >= 1 && self <= 65535",message="advertisedPort must be between 1 and 65535"
	AdvertisedPort *gwapiv1.PortNumber `json:"advertisedPort,omitempty"`
}

// HTTP1Settings provides HTTP/1 configuration on the listener.
type HTTP1Settings struct {
	// EnableTrailers defines if HTTP/1 trailers should be proxied by Envoy.
	//
	// Note: this field currently configures both the client connection and the backend HTTP/1
	// protocol settings. In a future release it will be restricted to the client connection only.
	// Use BackendTrafficPolicy.http1.enableTrailers for backend settings.
	// Enable the EnvoyGateway runtimeFlag ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly
	// to opt in to the new behavior now.
	//
	// +optional
	EnableTrailers *bool `json:"enableTrailers,omitempty"`
	// PreserveHeaderCase defines if Envoy should preserve the letter case of headers.
	// By default, Envoy will lowercase all the headers.
	//
	// Note: this field currently configures both the client connection and the backend HTTP/1
	// protocol settings. In a future release it will be restricted to the client connection only.
	// Use BackendTrafficPolicy.http1.preserveHeaderCase for backend settings.
	// Enable the EnvoyGateway runtimeFlag ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly
	// to opt in to the new behavior now.
	//
	// +optional
	PreserveHeaderCase *bool `json:"preserveHeaderCase,omitempty"`
	// HTTP10 turns on support for HTTP/1.0 and HTTP/0.9 requests.
	//
	// Note: this field currently forces explicit HTTP/1 for backend connections when other
	// backend-relevant HTTP/1 fields like EnableTrailers and PreserveHeaderCase are absent.
	// In a future release it will no longer force explicit HTTP/1 on backend connections.
	// Use BackendTrafficPolicy.http1: {} to force HTTP/1 on a backend cluster explicitly.
	//
	// +optional
	HTTP10 *HTTP10Settings `json:"http10,omitempty"`
	// DisableSafeMaxConnectionDuration controls the close behavior for HTTP/1 connections.
	// By default, connection closure is delayed until the next request arrives after maxConnectionDuration is exceeded.
	// It then adds a Connection: close header and gracefully closes the connection after the response completes.
	// When set to true (disabled), Envoy uses its default drain behavior, closing the connection shortly after maxConnectionDuration elapses.
	// Has no effect unless maxConnectionDuration is set.
	//
	// +optional
	DisableSafeMaxConnectionDuration *bool `json:"disableSafeMaxConnectionDuration,omitempty"`
	// IgnoredUpgradeTypes specifies a list of upgrade types for which
	// HTTP/1.1 Upgrade requests should be ignored by Envoy instead of being
	// rejected with a 403 response. When a client sends an HTTP/1.1 request
	// with Connection: Upgrade and an Upgrade header matching one of these
	// matchers, Envoy will strip the upgrade headers and process the request
	// as a normal HTTP/1.1 request.
	//
	// Example: To ignore TLS upgrade requests (RFC 2817), use a Prefix match with value "TLS/".
	//
	// +optional
	IgnoredUpgradeTypes []StringMatch `json:"ignoredUpgradeTypes,omitempty"`
}

// HTTP10Settings provides HTTP/1.0 configuration on the listener.
type HTTP10Settings struct {
	// UseDefaultHost specifies whether a default Host header should be injected
	// into HTTP/1.0 requests that do not include one.
	//
	// When set to true, Envoy Gateway injects the hostname associated with the
	// listener or route into the request, in the following order:
	//
	//   1. If the targeted listener has a non-wildcard hostname, use that hostname.
	//   2. If there is exactly one HTTPRoute with a non-wildcard hostname under
	//      the targeted listener, use that hostname.
	//
	//  Note: Setting this field to true without a non-wildcard hostname makes the
	// ClientTrafficPolicy invalid.
	//
	// +optional
	UseDefaultHost *bool `json:"useDefaultHost,omitempty"`
}

// HealthCheckSettings provides HealthCheck configuration on the HTTP/HTTPS listener.
type HealthCheckSettings struct {
	// Path specifies the HTTP path to match on for health check requests.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Path string `json:"path"`
}

// ProxyProtocolSettings configures the Proxy Protocol settings. When configured,
// the Proxy Protocol header will be interpreted and the Client Address
// will be added into the X-Forwarded-For header.
// If both EnableProxyProtocol and ProxyProtocol are set, ProxyProtocol takes precedence.
//
// +kubebuilder:validation:MinProperties=0
type ProxyProtocolSettings struct {
	// Optional allows requests without a Proxy Protocol header to be proxied.
	// If set to true, the listener will accept requests without a Proxy Protocol header.
	// If set to false, the listener will reject requests without a Proxy Protocol header.
	// If not set, the default behavior is to reject requests without a Proxy Protocol header.
	// Warning: Optional breaks conformance with the specification. Only enable if ALL traffic to the listener comes from a trusted source.
	// For more information on security implications, see haproxy.org/download/2.1/doc/proxy-protocol.txt
	//
	//
	// +optional
	Optional *bool `json:"optional,omitempty"`
	// ForwardProtoConfig infers the x-forwarded-proto header from the PROXY protocol
	// destination port. Only takes effect when PROXY protocol is enabled.
	//
	// This is useful when a Layer 4 load balancer (such as AWS NLB) terminates TLS and
	// forwards traffic to Envoy over PROXY protocol, so that Envoy can set the correct
	// scheme for the forwarded request.
	//
	// +optional
	ForwardProto *ForwardProtoConfig `json:"forwardProtoConfig,omitempty"`
}

// ForwardProtoConfig configures the ports used to infer the x-forwarded-proto
// header from the PROXY protocol destination port. When the restored local address
// (populated by the PROXY protocol listener filter) has a destination port matching
// one of these lists, the x-forwarded-proto header is set to the corresponding scheme.
// At least one of httpsDestinationPorts or httpDestinationPorts must be set.
//
// +kubebuilder:validation:XValidation:rule="(has(self.httpsDestinationPorts) ? self.httpsDestinationPorts.size() : 0) + (has(self.httpDestinationPorts) ? self.httpDestinationPorts.size() : 0) >= 1",message="at least one of httpsDestinationPorts or httpDestinationPorts must be set"
// +kubebuilder:validation:XValidation:rule="!(has(self.httpsDestinationPorts) && has(self.httpDestinationPorts) && self.httpsDestinationPorts.exists(p, p in self.httpDestinationPorts))",message="httpsDestinationPorts and httpDestinationPorts must be disjoint"
type ForwardProtoConfig struct {
	// HTTPSDestinationPorts are the destination ports treated as HTTPS.
	// When the PROXY protocol destination port matches one of these, the
	// x-forwarded-proto header is set to "https".
	// Common values: 443, 8443.
	//
	// +optional
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:XValidation:rule="self >= 1 && self <= 65535",message="port must be in the range [1, 65535]"
	HTTPSDestinationPorts []int32 `json:"httpsDestinationPorts,omitempty"`
	// HTTPDestinationPorts are the destination ports treated as HTTP.
	// When the PROXY protocol destination port matches one of these, the
	// x-forwarded-proto header is set to "http".
	// Common values: 80, 8080.
	//
	// +optional
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:XValidation:rule="self >= 1 && self <= 65535",message="port must be in the range [1, 65535]"
	HTTPDestinationPorts []int32 `json:"httpDestinationPorts,omitempty"`
}

// IPTagging configures Envoy's IP Tagging HTTP filter.
// Refer to https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/ip_tagging_filter
// for more details.
type IPTagging struct {
	// RequestType specifies the type of requests the filter should apply to.
	// Valid values are "Both", "Internal", and "External".
	// Defaults to "Both".
	//
	// +optional
	// +kubebuilder:default=Both
	RequestType *IPTaggingRequestType `json:"requestType,omitempty"`

	// Header specifies the HTTP header to which matched IP tags are written,
	// and how any pre-existing header of that name is handled.
	// If unset, tags are appended to the "x-envoy-ip-tags" header and sanitized by default.
	//
	// +optional
	Header *IPTaggingHeader `json:"header,omitempty"`

	// IPTags defines the list of tag names and their associated IPv4/IPv6 CIDR ranges.
	//
	// +kubebuilder:validation:MinItems=1
	// +listType=map
	// +listMapKey=name
	IPTags []IPTag `json:"ipTags"`
}

// IPTaggingRequestType specifies which requests the IP Tagging filter applies to.
// +kubebuilder:validation:Enum=Both;Internal;External
type IPTaggingRequestType string

const (
	// IPTaggingRequestTypeBoth applies the IP Tagging filter to both internal and external requests.
	IPTaggingRequestTypeBoth IPTaggingRequestType = "Both"
	// IPTaggingRequestTypeInternal applies the IP Tagging filter only to internal requests.
	IPTaggingRequestTypeInternal IPTaggingRequestType = "Internal"
	// IPTaggingRequestTypeExternal applies the IP Tagging filter only to external requests.
	IPTaggingRequestTypeExternal IPTaggingRequestType = "External"
)

// IPTaggingHeader configures the header used by the IP Tagging filter.
type IPTaggingHeader struct {
	// Name is the HTTP header name to write IP tags to.
	// If unset, Envoy defaults to "x-envoy-ip-tags".
	// Pseudo-headers (names starting with ":") and the "Host" header are not allowed.
	//
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9!#$%&'*+\-.^_\x60|~]+$`
	// +kubebuilder:validation:XValidation:rule="self.lowerAscii() != 'host'",message="header cannot be the Host header"
	Name *string `json:"name,omitempty"`

	// Action controls whether the header is sanitized or appended to.
	// Valid values are "Sanitize" and "Append".
	// Defaults to "Sanitize".
	//
	// +optional
	// +kubebuilder:default=Sanitize
	Action *IPTaggingHeaderAction `json:"action,omitempty"`
}

// IPTaggingHeaderAction defines how IP tags are applied to the target header.
// +kubebuilder:validation:Enum=Sanitize;Append
type IPTaggingHeaderAction string

const (
	// IPTaggingHeaderActionSanitize removes any client-supplied header before writing matched tags.
	IPTaggingHeaderActionSanitize IPTaggingHeaderAction = "Sanitize"
	// IPTaggingHeaderActionAppend appends matched tags to the existing header if present, or adds it.
	IPTaggingHeaderActionAppend IPTaggingHeaderAction = "Append"
)

// IPTag associates a tag name with a list of CIDR ranges.
type IPTag struct {
	// Name is the tag value written to the IP tag header when a request matches.
	// NUL, CR, and LF characters are not allowed as they are invalid in HTTP header values.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:Pattern=`^[^\r\n\x00]*$`
	Name string `json:"name"`

	// CIDRs is the list of IPv4 or IPv6 CIDR ranges that will be tagged with Name.
	//
	// +kubebuilder:validation:MinItems=1
	CIDRs []CIDR `json:"cidrs"`
}

//+kubebuilder:object:root=true

// ClientTrafficPolicyList contains a list of ClientTrafficPolicy resources.
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type ClientTrafficPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClientTrafficPolicy `json:"items"`
}

// SchemeHeaderTransform defines how the :scheme pseudo-header is set for requests forwarded to backends.
//
// +kubebuilder:validation:Enum=Preserve;MatchBackend
type SchemeHeaderTransform string

const (
	// SchemeHeaderTransformPreserve preserves the :scheme from the original client request.
	// This is the default behavior.
	SchemeHeaderTransformPreserve SchemeHeaderTransform = "Preserve"

	// SchemeHeaderTransformMatchBackend sets the :scheme to match the backend transport protocol.
	// If the backend uses TLS, the scheme is "https", otherwise "http".
	SchemeHeaderTransformMatchBackend SchemeHeaderTransform = "MatchBackend"
)

func init() {
	localSchemeBuilder.Register(&ClientTrafficPolicy{}, &ClientTrafficPolicyList{})
}
