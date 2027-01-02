// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

// ExtAuth defines the configuration for External Authorization.
//
// +kubebuilder:validation:XValidation:rule="(has(self.grpc) || has(self.http))",message="one of grpc or http must be specified"
// +kubebuilder:validation:XValidation:rule="(has(self.grpc) && !has(self.http)) || (!has(self.grpc) && has(self.http))",message="only one of grpc or http can be specified"
// +kubebuilder:validation:XValidation:rule="!has(self.bodyToExtAuth) || !has(self.bodyToExtAuth.packAsBytes) || !self.bodyToExtAuth.packAsBytes || has(self.grpc)",message="packAsBytes can only be enabled when grpc is specified"
type ExtAuth struct {
	// GRPC defines the gRPC External Authorization service.
	// Either GRPCService or HTTPService must be specified,
	// and only one of them can be provided.
	GRPC *GRPCExtAuthService `json:"grpc,omitempty"`

	// HTTP defines the HTTP External Authorization service.
	// Either GRPCService or HTTPService must be specified,
	// and only one of them can be provided.
	HTTP *HTTPExtAuthService `json:"http,omitempty"`

	// HeadersToExtAuth defines the client request headers that will be included
	// in the request to the external authorization service.
	// Note: If not specified, the default behavior for gRPC and HTTP external
	// authorization services is different due to backward compatibility reasons.
	// All headers will be included in the check request to a gRPC authorization server.
	// Only the following headers will be included in the check request to an HTTP
	// authorization server: Host, Method, Path, Content-Length, and Authorization.
	// And these headers will always be included to the check request to an HTTP
	// authorization server by default, no matter whether they are specified
	// in HeadersToExtAuth or not.
	// +optional
	HeadersToExtAuth []string `json:"headersToExtAuth,omitempty"`

	// BodyToExtAuth defines the Body to Ext Auth configuration.
	// +optional
	BodyToExtAuth *BodyToExtAuth `json:"bodyToExtAuth,omitempty"`

	// Timeout defines the timeout for requests to the external authorization service.
	// If not specified, defaults to 10 seconds.
	// +optional
	Timeout *gwapiv1.Duration `json:"timeout,omitempty"`

	// FailOpen is a switch used to control the behavior when a response from the External Authorization service cannot be obtained.
	// If FailOpen is set to true, the system allows the traffic to pass through.
	// Otherwise, if it is set to false or not set (defaulting to false),
	// the system blocks the traffic and returns a HTTP 5xx error, reflecting a fail-closed approach.
	// This setting determines whether to prioritize accessibility over strict security in case of authorization service failure.
	//
	// If set to true, the External Authorization will also be bypassed if its configuration is invalid.
	//
	// +optional
	// +kubebuilder:default=false
	FailOpen *bool `json:"failOpen,omitempty"`

	// RecomputeRoute clears the route cache and recalculates the routing decision.
	// This field must be enabled if the headers added or modified by the ExtAuth are used for
	// route matching decisions. If the recomputation selects a new route, features targeting
	// the new matched route will be applied.
	//
	// +optional
	RecomputeRoute *bool `json:"recomputeRoute,omitempty"`

	// IncludeRouteMetadata sends Envoy Gateway's built-in route metadata to the
	// external authorization service as context.
	//
	// This includes Envoy Gateway's built-in metadata for the selected route in
	// the "envoy-gateway" metadata namespace.
	//
	// The metadata is exposed under the "resources" field as a list of route
	// resource objects. For example:
	//
	// envoy-gateway:
	//   resources:
	//   - kind: HTTPRoute
	//     name: backend
	//     namespace: default
	//     annotations:
	//       foo: bar
	//
	// The resource object may include fields such as kind, namespace, name,
	// sectionName, and supported route annotations.
	//
	// +optional
	IncludeRouteMetadata *bool `json:"includeRouteMetadata,omitempty"`

	// ContextExtensions are analogous to http_request.headers, however these
	// contents will not be sent to the upstream server. This provides an
	// extension mechanism for sending additional information to the auth server
	// without modifying the proto definition. It maps to the internal opaque
	// context in the filter chain.
	//
	// +optional
	// +patchMergeKey=name
	// +patchStrategy=merge
	// +listType=map
	// +listMapKey=name
	ContextExtensions []*ContextExtension `json:"contextExtensions,omitempty" patchMergeKey:"name" patchStrategy:"merge"`

	// Sets the HTTP status that is returned when the authorization service returns an error
	// or cannot be reached. Defaults to 403 Forbidden.
	// Only 4xx and 5xx status codes are supported.
	//
	// +optional
	// +kubebuilder:validation:Enum=400;401;402;403;404;405;406;407;408;409;410;411;412;413;414;415;416;417;421;422;423;424;426;428;429;431;500;501;502;503;504;505;506;507;508;510;511
	StatusOnError *int32 `json:"statusOnError,omitempty"`
}

// ContextExtensionValueType defines the types of values for ContextExtension supported by Envoy Gateway.
//
// +kubebuilder:validation:Enum=Value;ValueRef
type ContextExtensionValueType string

const (
	// ContextExtensionValueTypeValue defines the "Value" ContextExtension type.
	ContextExtensionValueTypeValue ContextExtensionValueType = "Value"

	// ContextExtensionValueTypeValueRef defines the "ValueRef" ContextExtension type.
	ContextExtensionValueTypeValueRef ContextExtensionValueType = "ValueRef"
)

// ContextExtension is analogous to http_request.headers, however these
// contents will not be sent to the upstream server. This provides an
// extension mechanism for sending additional information to the auth server
// without modifying the proto definition. It maps to the internal opaque
// context in the filter chain.
//
// +kubebuilder:validation:XValidation:rule="(self.type == 'Value' && has(self.value) && !has(self.valueRef)) || (self.type == 'ValueRef' && !has(self.value) && has(self.valueRef))",message="Exactly one of value or valueRef must be set with correct type."
type ContextExtension struct {
	// Name of the context extension.
	Name string `json:"name"`

	// Type is the type of method to use to read the ContextExtension value.
	// Valid values are Value and ValueRef, default is Value.
	//
	// +kubebuilder:default=Value
	// +unionDiscriminator
	// +required
	Type ContextExtensionValueType `json:"type"`

	// Value of the context extension.
	//
	// +optional
	// +unionMember
	Value *string `json:"value,omitempty"`

	// ValueRef for the context extension's value.
	//
	// +kubebuilder:validation:XValidation:rule="self.kind in ['ConfigMap', 'Secret'] && self.group in ['', 'v1']",message="Only a reference to an object of kind ConfigMap or Secret belonging to default v1 API group is supported."
	// +optional
	// +unionMember
	ValueRef *LocalObjectKeyReference `json:"valueRef,omitempty"`
}

// GRPCExtAuthService defines the gRPC External Authorization service
// The authorization request message is defined in
// https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/auth/v3/external_auth.proto
// +kubebuilder:validation:XValidation:message="backendRef or backendRefs needs to be set",rule="has(self.backendRef) || self.backendRefs.size() > 0"
// +kubebuilder:validation:XValidation:message="BackendRefs only supports Service, ServiceImport, and Backend kind.",rule="has(self.backendRefs) ? self.backendRefs.all(f, f.kind == 'Service' || f.kind == 'ServiceImport' || f.kind == 'Backend') : true"
// +kubebuilder:validation:XValidation:message="BackendRefs only supports Core, multicluster.x-k8s.io, and gateway.envoyproxy.io groups.",rule="has(self.backendRefs) ? (self.backendRefs.all(f, f.group == \"\" || f.group == 'multicluster.x-k8s.io' || f.group == 'gateway.envoyproxy.io')) : true"
// +kubebuilder:validation:XValidation:message="http1 is not supported for gRPC ExtAuth backends, which always use gRPC.",rule="!has(self.backendSettings) || !has(self.backendSettings.http1)"
type GRPCExtAuthService struct {
	// Only Service kind is supported for now.
	BackendCluster `json:",inline"`

	// HeadersToBackend are the request headers that the authorization service is
	// allowed to modify before the request is sent to the backend server.
	// Header names are matched exactly and case-insensitively.
	// If not specified, all header modifications returned by the authorization
	// service are applied.
	//
	// When specified, modifications to any other header are ignored. This includes
	// headers_to_remove: if the authorization service removes a header that is not
	// listed here, such as Authorization, the removal is ignored and the client's
	// header is sent to the backend server. List the header here to allow its removal.
	//
	// Coexisting headers are overridden, unless the authorization service sets
	// append to true, in which case the value is appended to the client's value.
	// Removals are applied last, so a header that is both set and removed by the
	// authorization service is not sent to the backend server.
	// +optional
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:Pattern=`^:?[A-Za-z0-9!#$%&'*+\-.^_\x60|~]+$`
	HeadersToBackend []string `json:"headersToBackend,omitempty"`
}

// HTTPExtAuthService defines the HTTP External Authorization service
//
// +kubebuilder:validation:XValidation:message="backendRef or backendRefs needs to be set",rule="has(self.backendRef) || self.backendRefs.size() > 0"
// +kubebuilder:validation:XValidation:message="BackendRefs only supports Service, ServiceImport, and Backend kind.",rule="has(self.backendRefs) ? self.backendRefs.all(f, f.kind == 'Service' || f.kind == 'ServiceImport' || f.kind == 'Backend') : true"
// +kubebuilder:validation:XValidation:message="BackendRefs only supports Core, multicluster.x-k8s.io, and gateway.envoyproxy.io groups.",rule="has(self.backendRefs) ? (self.backendRefs.all(f, f.group == \"\" || f.group == 'multicluster.x-k8s.io' || f.group == 'gateway.envoyproxy.io')) : true"
// +kubebuilder:validation:XValidation:message="only one of path or pathOverride can be specified",rule="!(has(self.path) && has(self.pathOverride))"
type HTTPExtAuthService struct {
	// Only Service kind is supported for now.
	BackendCluster `json:",inline"`

	// Path is the path of the HTTP External Authorization service.
	// If path is specified, the authorization request will be sent to that path,
	// or else the authorization request will use the path of the original request.
	//
	// Please note that the original request path will be appended to the path specified here.
	// For example, if the original request path is "/hello", and the path specified here is "/auth",
	// then the path of the authorization request will be "/auth/hello". If the path is not specified,
	// the path of the authorization request will be "/hello".
	// Only one of Path or PathOverride can be set.
	// +optional
	Path *string `json:"path,omitempty"`

	// PathOverride replaces the original request path in the authorization request.
	// If set, the path will be overridden to this value during authorization.
	// For example, if the original request path is "/hello", and PathOverride is set to "/auth",
	// then the path of the authorization request will be "/auth".
	// Only one of Path or PathOverride can be set.
	//
	// +optional
	PathOverride *string `json:"pathOverride,omitempty"`

	// HeadersToBackend are the authorization response headers that will be added
	// to the original client request before sending it to the backend server.
	// Note that coexisting headers will be overridden.
	// If not specified, no authorization response headers will be added to the
	// original client request.
	// +optional
	HeadersToBackend []string `json:"headersToBackend,omitempty"`
}

// BodyToExtAuth defines the Body to Ext Auth configuration
type BodyToExtAuth struct {
	// MaxRequestBytes is the maximum size of a message body that the filter will hold in memory.
	// Envoy will return HTTP 413 and will not initiate the authorization process when buffer
	// reaches the number set in this field.
	// Note that this setting will have precedence over failOpen mode.
	// Defaults to 32768 bytes (32KiB), which matches the default per-connection buffer limit.
	//
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxRequestBytes *uint32 `json:"maxRequestBytes,omitempty"`

	// PackAsBytes, when true, sends the request body to the external authorization
	// service as raw bytes, populating the raw_body field of the HTTP request
	// attribute context. Otherwise, the body is sent as a UTF-8 string in the body field.
	// This field is only supported for gRPC external authorization services.
	// Defaults to false.
	//
	// +optional
	PackAsBytes *bool `json:"packAsBytes,omitempty"`
}
