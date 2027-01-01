// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

// ProxyTracing defines the tracing configuration for a proxy.
// +kubebuilder:validation:XValidation:message="only one of SamplingRate or SamplingFraction can be specified",rule="!(has(self.samplingRate) && has(self.samplingFraction))"
type ProxyTracing struct {
	Tracing `json:",inline"`
	// SamplingRate controls the rate at which traffic will be
	// selected for tracing if no prior sampling decision has been made.
	// Defaults to 100, valid values [0-100]. 100 indicates 100% sampling.
	//
	// Only one of SamplingRate or SamplingFraction may be specified.
	// If neither field is specified, all requests will be sampled.
	//
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +optional
	SamplingRate *uint32 `json:"samplingRate,omitempty"`
	// Provider defines the tracing provider.
	Provider TracingProvider `json:"provider"`
}

type TracingProviderType string

const (
	TracingProviderTypeOpenTelemetry TracingProviderType = "OpenTelemetry"
	TracingProviderTypeZipkin        TracingProviderType = "Zipkin"
	TracingProviderTypeDatadog       TracingProviderType = "Datadog"
)

// The CEL rule below still accepts port 4317, the former CRD default: objects stored before the default
// was removed carry it even if the user never set it, and would otherwise be rejected on update.

// TracingProvider defines the tracing provider configuration.
//
// +kubebuilder:validation:XValidation:rule="!has(self.host) && (!has(self.port) || self.port == 4317)",message="host and port are no longer supported, use backendRefs"
// +kubebuilder:validation:XValidation:rule="has(self.backendRefs) && self.backendRefs.size() > 0",message="backendRefs needs to be set"
// +kubebuilder:validation:XValidation:message="BackendRefs must be used, backendRef is not supported.",rule="!has(self.backendRef)"
// +kubebuilder:validation:XValidation:message="BackendRefs only support Service and Backend kind.",rule="has(self.backendRefs) ? self.backendRefs.all(f, f.kind == 'Service' || f.kind == 'Backend') : true"
// +kubebuilder:validation:XValidation:message="BackendRefs only support Core and gateway.envoyproxy.io group.",rule="has(self.backendRefs) ? (self.backendRefs.all(f, f.group == \"\" || f.group == 'gateway.envoyproxy.io')) : true"
// +kubebuilder:validation:XValidation:message="openTelemetry can only be used with type OpenTelemetry",rule="has(self.openTelemetry) ? self.type == 'OpenTelemetry' : true"
// +kubebuilder:validation:XValidation:message="http1 is not supported for OpenTelemetry tracing backends, which use gRPC.",rule="self.type != 'OpenTelemetry' || !has(self.backendSettings) || !has(self.backendSettings.http1)"
type TracingProvider struct {
	BackendCluster `json:",inline"`
	// Type defines the tracing provider type.
	// +kubebuilder:validation:Enum=OpenTelemetry;Zipkin;Datadog
	// +kubebuilder:default=OpenTelemetry
	Type TracingProviderType `json:"type"`
	// Host define the provider service hostname.
	//
	// Deprecated: Use BackendRefs instead. This field will be removed in v1.12.
	//
	// +optional
	Host *string `json:"host,omitempty"`
	// Port defines the port the provider service is exposed on.
	//
	// Deprecated: Use BackendRefs instead. This field will be removed in v1.12.
	//
	// +optional
	// +kubebuilder:validation:Minimum=0
	Port int32 `json:"port,omitempty"`
	// ServiceName defines the service name to use in tracing configuration.
	// If not set, Envoy Gateway will use a default service name set as
	// "name.namespace" (e.g., "my-gateway.default").
	// Note: This field is only supported for OpenTelemetry and Datadog tracing providers.
	// For Zipkin, the service name in traces is always derived from the Envoy --service-cluster flag
	// (typically "namespace/name" format). Setting this field has no effect for Zipkin.
	//
	// +optional
	// +kubebuilder:validation:XValidation:message="serviceName cannot be empty if provided",rule="self != \"\""
	ServiceName *string `json:"serviceName,omitempty"`
	// Zipkin defines the Zipkin tracing provider configuration
	// +optional
	Zipkin *ZipkinTracingProvider `json:"zipkin,omitempty"`
	// OpenTelemetry defines the OpenTelemetry tracing provider configuration
	// +optional
	OpenTelemetry *OpenTelemetryTracingProvider `json:"openTelemetry,omitempty"`
}

type CustomTagType string

const (
	// CustomTagTypeLiteral adds hard-coded value to each span.
	CustomTagTypeLiteral CustomTagType = "Literal"
	// CustomTagTypeEnvironment adds value from environment variable to each span.
	CustomTagTypeEnvironment CustomTagType = "Environment"
	// CustomTagTypeRequestHeader adds value from request header to each span.
	CustomTagTypeRequestHeader CustomTagType = "RequestHeader"
)

type CustomTag struct {
	// Type defines the type of custom tag.
	// +kubebuilder:validation:Enum=Literal;Environment;RequestHeader
	// +unionDiscriminator
	// +kubebuilder:default=Literal
	Type CustomTagType `json:"type"`
	// Literal adds hard-coded value to each span.
	// It's required when the type is "Literal".
	Literal *LiteralCustomTag `json:"literal,omitempty"`
	// Environment adds value from environment variable to each span.
	// It's required when the type is "Environment".
	Environment *EnvironmentCustomTag `json:"environment,omitempty"`
	// RequestHeader adds value from request header to each span.
	// It's required when the type is "RequestHeader".
	RequestHeader *RequestHeaderCustomTag `json:"requestHeader,omitempty"`
}

// LiteralCustomTag adds hard-coded value to each span.
type LiteralCustomTag struct {
	// Value defines the hard-coded value to add to each span.
	Value string `json:"value"`
}

// EnvironmentCustomTag adds value from environment variable to each span.
type EnvironmentCustomTag struct {
	// Name defines the name of the environment variable which to extract the value from.
	Name string `json:"name"`
	// DefaultValue defines the default value to use if the environment variable is not set.
	// +optional
	DefaultValue *string `json:"defaultValue,omitempty"`
}

// RequestHeaderCustomTag adds value from request header to each span.
type RequestHeaderCustomTag struct {
	// Name defines the name of the request header which to extract the value from.
	Name string `json:"name"`
	// DefaultValue defines the default value to use if the request header is not set.
	// +optional
	DefaultValue *string `json:"defaultValue,omitempty"`
}

// ZipkinTracingProvider defines the Zipkin tracing provider configuration.
type ZipkinTracingProvider struct {
	// Enable128BitTraceID determines whether a 128bit trace id will be used
	// when creating a new trace instance. If set to false, a 64bit trace
	// id will be used.
	// +optional
	Enable128BitTraceID *bool `json:"enable128BitTraceId,omitempty"`
	// DisableSharedSpanContext determines whether the default Envoy behaviour of
	// client and server spans sharing the same span context should be disabled.
	// +optional
	DisableSharedSpanContext *bool `json:"disableSharedSpanContext,omitempty"`
	// TraceContextMode determines which trace context headers are used to extract
	// the trace context from downstream requests and to inject it into upstream requests.
	// Defaults to UseB3.
	// +optional
	TraceContextMode *ZipkinTraceContextMode `json:"traceContextMode,omitempty"`
}

// ZipkinTraceContextMode defines the trace context headers used by the Zipkin tracer.
// +kubebuilder:validation:Enum=UseB3;UseB3WithW3CPropagation
type ZipkinTraceContextMode string

const (
	// ZipkinTraceContextModeUseB3 uses B3 headers only, for both extraction and injection.
	ZipkinTraceContextModeUseB3 ZipkinTraceContextMode = "UseB3"
	// ZipkinTraceContextModeUseB3WithW3CPropagation uses both B3 and W3C trace context headers.
	// Extraction: prefers B3 headers, falling back to the W3C traceparent header if B3 headers are absent.
	// Injection: emits both B3 and W3C traceparent headers.
	ZipkinTraceContextModeUseB3WithW3CPropagation ZipkinTraceContextMode = "UseB3WithW3CPropagation"
)

// OpenTelemetryTracingProvider defines the OpenTelemetry tracing provider configuration.
type OpenTelemetryTracingProvider struct {
	// Headers is a list of additional headers to send with OTLP export requests.
	// These headers are added as gRPC initial metadata for the OTLP gRPC service.
	// +optional
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	Headers []gwapiv1.HTTPHeader `json:"headers,omitempty"`
	// ResourceAttributes is a set of labels that describe the source of traces.
	// It's recommended to follow semantic conventions: https://opentelemetry.io/docs/reference/specification/resource/semantic_conventions/
	// +optional
	ResourceAttributes map[string]string `json:"resourceAttributes,omitempty"`
	// Sampler controls whether spans are exported.
	// +optional
	Sampler *OTelSampler `json:"sampler,omitempty"`
}

// OTelSamplerType specifies the sampler type.
// Values correspond to the OTEL_TRACES_SAMPLER environment variable.
// +kubebuilder:validation:Enum=AlwaysOn;AlwaysOff;TraceIdRatio;ParentBasedAlwaysOn;ParentBasedAlwaysOff;ParentBasedTraceIdRatio
type OTelSamplerType string

const (
	// OTelSamplerTypeAlwaysOn exports all spans.
	OTelSamplerTypeAlwaysOn OTelSamplerType = "AlwaysOn"
	// OTelSamplerTypeAlwaysOff drops all spans.
	OTelSamplerTypeAlwaysOff OTelSamplerType = "AlwaysOff"
	// OTelSamplerTypeTraceIDRatio exports a percentage of spans based on trace ID.
	OTelSamplerTypeTraceIDRatio OTelSamplerType = "TraceIdRatio"
	// OTelSamplerTypeParentBasedAlwaysOn respects the parent span's sampling decision, sampling when no parent exists.
	OTelSamplerTypeParentBasedAlwaysOn OTelSamplerType = "ParentBasedAlwaysOn"
	// OTelSamplerTypeParentBasedAlwaysOff respects the parent span's sampling decision, dropping when no parent exists.
	OTelSamplerTypeParentBasedAlwaysOff OTelSamplerType = "ParentBasedAlwaysOff"
	// OTelSamplerTypeParentBasedTraceIDRatio respects the parent span's sampling decision, using trace ID ratio when no parent exists.
	OTelSamplerTypeParentBasedTraceIDRatio OTelSamplerType = "ParentBasedTraceIdRatio"
)

// OTelSampler configures the OpenTelemetry sampler.
// Type maps to OTEL_TRACES_SAMPLER.
//
// +kubebuilder:validation:XValidation:message="samplingPercentage can only be set with TraceIdRatio or ParentBasedTraceIdRatio",rule="has(self.samplingPercentage) ? (self.type == 'TraceIdRatio' || self.type == 'ParentBasedTraceIdRatio') : true"
type OTelSampler struct {
	// Type is the sampler type.
	// +kubebuilder:default=AlwaysOn
	Type OTelSamplerType `json:"type"`
	// SamplingPercentage controls the percentage of traces to sample.
	// Defaults to 100% when not set.
	// +optional
	SamplingPercentage *gwapiv1.Fraction `json:"samplingPercentage,omitempty"`
}
