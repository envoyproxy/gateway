// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

type MetricSinkType string

const (
	MetricSinkTypeOpenTelemetry MetricSinkType = "OpenTelemetry"
)

type ProxyMetrics struct {
	// Prometheus defines the configuration for Admin endpoint `/stats/prometheus`.
	Prometheus *ProxyPrometheusProvider `json:"prometheus,omitempty"`
	// Sinks defines the metric sinks where metrics are sent to.
	// +kubebuilder:validation:MaxItems=16
	Sinks []ProxyMetricSink `json:"sinks,omitempty"`
	// Matches defines configuration for selecting specific metrics instead of generating all metrics stats
	// that are enabled by default. This helps reduce CPU and memory overhead in Envoy, but eliminating some stats
	// may after critical functionality. Here are the stats that we strongly recommend not disabling:
	// `cluster_manager.warming_clusters`, `cluster.<cluster_name>.membership_total`,`cluster.<cluster_name>.membership_healthy`,
	// `cluster.<cluster_name>.membership_degraded`，reference  https://github.com/envoyproxy/envoy/issues/9856,
	// https://github.com/envoyproxy/envoy/issues/14610
	//
	Matches []StringMatch `json:"matches,omitempty"`

	// EnableVirtualHostStats enables envoy stat metrics for virtual hosts.
	//
	// +optional
	EnableVirtualHostStats *bool `json:"enableVirtualHostStats,omitempty"`

	// EnablePerEndpointStats enables per endpoint envoy stats metrics.
	// Please use with caution.
	//
	// +optional
	EnablePerEndpointStats *bool `json:"enablePerEndpointStats,omitempty"`

	// EnableRequestResponseSizesStats enables publishing of histograms tracking header and body sizes of requests and responses.
	//
	// +optional
	EnableRequestResponseSizesStats *bool `json:"enableRequestResponseSizesStats,omitempty"`

	// EnableCircuitBreakerRemainingStats enables Envoy's circuit breaker `remaining_*` gauges,
	// which expose the number of resources remaining before each circuit breaker opens.
	// Enabling this adds 5 additional gauges per cluster, see:
	// https://www.envoyproxy.io/docs/envoy/latest/configuration/upstream/cluster_manager/cluster_stats#circuit-breakers-statistics
	//
	// +optional
	EnableCircuitBreakerRemainingStats *bool `json:"enableCircuitBreakerRemainingStats,omitempty"`

	// EnableGRPCStats enables the gRPC stats filter on listeners.
	// This is enabled by default for GRPCRoute and opt-in for HTTPRoute.
	// In general, gRPC traffic should be handled via GRPCRoute, but there are cases where
	// users want to route gRPC using HTTPRoute for its richer matching capabilities.
	// Therefore, we enable this behavior only when it is explicitly opted in.
	//
	// +optional
	EnableGRPCStats *bool `json:"enableGRPCStats,omitempty"`

	// GRPCStats configures the gRPC stats filter on the listeners where it is enabled,
	// see EnableGRPCStats. Setting GRPCStats does not enable the filter.
	//
	// +optional
	GRPCStats *ProxyGRPCStats `json:"grpcStats,omitempty"`

	// ClusterStatName defines the value of cluster alt_stat_name, determining how cluster stats are named.
	// For more details, see envoy docs: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto.html
	// The supported operators for this pattern are:
	// `%ROUTE_NAME%`: name of Gateway API xRoute resource
	// `%ROUTE_NAMESPACE%`: namespace of Gateway API xRoute resource
	// `%ROUTE_KIND%`: kind of Gateway API xRoute resource
	// `%ROUTE_RULE_NAME%`: name of the Gateway API xRoute section
	// `%ROUTE_RULE_NUMBER%`: name of the Gateway API xRoute section
	// `%BACKEND_REFS%`: names of all backends referenced in `<NAMESPACE>/<NAME>|<NAMESPACE>/<NAME>|...` format
	// Only xDS Clusters created for HTTPRoute and GRPCRoute are currently supported.
	// A cluster shared by several routes through MergeBackends has no single route, so this
	// pattern isn't applied to it. Its stats are named `<NAMESPACE>/<NAME>` after the backend
	// instead, the value the `%BACKEND_REFS%` operator expands to for a rule with one backendRef.
	// Default: `%ROUTE_KIND%/%ROUTE_NAMESPACE%/%ROUTE_NAME%/rule/%ROUTE_RULE_NUMBER%`
	// Example: `httproute/my-ns/my-route/rule/0`
	//
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:XValidation:rule="self.matches('^([^%]|%(ROUTE_NAME|ROUTE_NAMESPACE|ROUTE_KIND|ROUTE_RULE_NAME|ROUTE_RULE_NUMBER|BACKEND_REFS)%)*$')",message="clusterStatName contains an unsupported or unterminated operator; supported operators are %ROUTE_NAME%, %ROUTE_NAMESPACE%, %ROUTE_KIND%, %ROUTE_RULE_NAME%, %ROUTE_RULE_NUMBER% and %BACKEND_REFS%"
	// +optional
	ClusterStatName *string `json:"clusterStatName,omitempty"`
}

// GRPCPerMethodStatsType defines which gRPC methods get their own stats.
// +kubebuilder:validation:Enum=All;None;Allowlist
type GRPCPerMethodStatsType string

const (
	// GRPCPerMethodStatsAll emits stats for every service and method name in the request path.
	// The client chooses these names. On a route without an exact path match, for example a
	// GRPCRoute rule that does not set both service and method, every new path creates new stats,
	// and Envoy keeps them until the cluster is removed or the proxy restarts.
	// Only use All when every client is trusted.
	GRPCPerMethodStatsAll GRPCPerMethodStatsType = "All"
	// GRPCPerMethodStatsNone emits stats per cluster only, without the service and method.
	GRPCPerMethodStatsNone GRPCPerMethodStatsType = "None"
	// GRPCPerMethodStatsAllowlist emits stats per method only for the methods in MethodAllowlist.
	// Other calls are counted in the stats per cluster.
	GRPCPerMethodStatsAllowlist GRPCPerMethodStatsType = "Allowlist"
)

// ProxyGRPCStats configures the Envoy gRPC stats filter.
//
// +kubebuilder:validation:XValidation:rule="(has(self.perMethodStats) && self.perMethodStats == 'Allowlist') == has(self.methodAllowlist)",message="methodAllowlist must be set if and only if perMethodStats is Allowlist"
// +kubebuilder:validation:XValidation:rule="!has(self.replaceDotsInServiceName) || !self.replaceDotsInServiceName || !has(self.perMethodStats) || self.perMethodStats != 'None'",message="replaceDotsInServiceName does not apply when perMethodStats is None"
type ProxyGRPCStats struct {
	// PerMethodStats defines which gRPC methods get their own stats.
	// Defaults to All.
	//
	// +optional
	PerMethodStats *GRPCPerMethodStatsType `json:"perMethodStats,omitempty"`

	// MethodAllowlist lists the methods that get their own stats when PerMethodStats is Allowlist.
	// Use the service name as clients send it, with dots. ReplaceDotsInServiceName only changes
	// the stat names.
	//
	// +optional
	// +listType=map
	// +listMapKey=service
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	MethodAllowlist []GRPCServiceMethods `json:"methodAllowlist,omitempty"`

	// ReplaceDotsInServiceName replaces the dots in the gRPC service name with underscores
	// in stat names, so the default Envoy tag extraction sets the service and method tags.
	// Two services that only differ in dots and underscores, for example `foo.bar` and `foo_bar`,
	// then share one stat. Applies when PerMethodStats is All or Allowlist.
	//
	// +optional
	ReplaceDotsInServiceName *bool `json:"replaceDotsInServiceName,omitempty"`

	// EnableUpstreamStats records a histogram of the upstream request time, measured from the
	// last byte sent to the upstream to the last byte received from it.
	// The histogram is per method in the same cases as the other gRPC stats.
	// With PerMethodStats None it is close to the cluster upstream_rq_time histogram.
	//
	// +optional
	EnableUpstreamStats *bool `json:"enableUpstreamStats,omitempty"`
}

// GRPCServiceMethods lists methods of one gRPC service.
type GRPCServiceMethods struct {
	// Service is the full gRPC service name, including the package, for example `foo.v1.BarService`.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Service string `json:"service"`

	// Methods are the method names in this service, for example `GetThing`.
	//
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=256
	Methods []string `json:"methods"`
}

// ProxyMetricSink defines the sink of metrics.
// Default metrics sink is OpenTelemetry.
// +union
//
// +kubebuilder:validation:XValidation:rule="self.type == 'OpenTelemetry' ? has(self.openTelemetry) : !has(self.openTelemetry)",message="If MetricSink type is OpenTelemetry, openTelemetry field needs to be set."
type ProxyMetricSink struct {
	// Type defines the metric sink type.
	// EG currently only supports OpenTelemetry.
	// +kubebuilder:validation:Enum=OpenTelemetry
	// +kubebuilder:default=OpenTelemetry
	// +unionDiscriminator
	Type MetricSinkType `json:"type"`
	// OpenTelemetry defines the configuration for OpenTelemetry sink.
	// It's required if the sink type is OpenTelemetry.
	// +optional
	OpenTelemetry *ProxyOpenTelemetrySink `json:"openTelemetry,omitempty"`
}

// ProxyOpenTelemetrySink defines the configuration for OpenTelemetry sink.
//
// +kubebuilder:validation:XValidation:message="host or backendRefs needs to be set",rule="has(self.host) || self.backendRefs.size() > 0"
// +kubebuilder:validation:XValidation:message="BackendRefs must be used, backendRef is not supported.",rule="!has(self.backendRef)"
// +kubebuilder:validation:XValidation:message="BackendRefs only support Service and Backend kind.",rule="has(self.backendRefs) ? self.backendRefs.all(f, f.kind == 'Service' || f.kind == 'Backend') : true"
// +kubebuilder:validation:XValidation:message="BackendRefs only support Core and gateway.envoyproxy.io group.",rule="has(self.backendRefs) ? (self.backendRefs.all(f, f.group == \"\" || f.group == 'gateway.envoyproxy.io')) : true"
// +kubebuilder:validation:XValidation:message="http1 is not supported for OpenTelemetry metrics backends, which always use gRPC.",rule="!has(self.backendSettings) || !has(self.backendSettings.http1)"
type ProxyOpenTelemetrySink struct {
	BackendCluster `json:",inline"`
	// Host define the service hostname.
	//
	// Deprecated: Use BackendRefs instead. This field will be removed in v1.11.
	//
	// +optional
	Host *string `json:"host,omitempty"`
	// Port defines the port the service is exposed on.
	//
	// Deprecated: Use BackendRefs instead. This field will be removed in v1.11.
	//
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=65535
	// +kubebuilder:default=4317
	Port int32 `json:"port,omitempty"`
	// ReportCountersAsDeltas configures the OpenTelemetry sink to report
	// counters as delta temporality instead of cumulative.
	//
	// +optional
	ReportCountersAsDeltas *bool `json:"reportCountersAsDeltas,omitempty"`
	// ReportHistogramsAsDeltas configures the OpenTelemetry sink to report
	// histograms as delta temporality instead of cumulative.
	// Required for backends like Elastic that drop cumulative histograms.
	//
	// +optional
	ReportHistogramsAsDeltas *bool `json:"reportHistogramsAsDeltas,omitempty"`
	// Prefix configures the OpenTelemetry sink to prepend the given prefix to emitted stat names,
	// the full stat name will be `<prefix>.<stat_name>`.
	//
	// +optional
	Prefix *string `json:"prefix,omitempty"`
	// Headers is a list of additional headers to send with OTLP export requests.
	// These headers are added as gRPC initial metadata for the OTLP gRPC service.
	// +optional
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	Headers []gwapiv1.HTTPHeader `json:"headers,omitempty"`
	// ResourceAttributes is a set of labels that describe the source of metrics.
	// It's recommended to follow semantic conventions: https://opentelemetry.io/docs/reference/specification/resource/semantic_conventions/
	// +optional
	ResourceAttributes map[string]string `json:"resourceAttributes,omitempty"`
}

type ProxyPrometheusProvider struct {
	// Disable the Prometheus endpoint.
	Disable bool `json:"disable,omitempty"`
	// Configure the compression on Prometheus endpoint. Compression is useful in situations when bandwidth is scarce and large payloads can be effectively compressed at the expense of higher CPU load.
	// +optional
	Compression *Compression `json:"compression,omitempty"`
}
