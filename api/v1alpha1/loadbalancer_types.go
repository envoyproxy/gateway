// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// LoadBalancer defines the load balancer policy to be applied.
// +union
//
// +kubebuilder:validation:XValidation:rule="self.type == 'ConsistentHash' ? has(self.consistentHash) : !has(self.consistentHash)",message="If LoadBalancer type is consistentHash, consistentHash field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'BackendUtilization' ? has(self.backendUtilization) : !has(self.backendUtilization)",message="If LoadBalancer type is BackendUtilization, backendUtilization field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'DynamicModule' ? has(self.dynamicModule) : !has(self.dynamicModule)",message="If LoadBalancer type is DynamicModule, dynamicModule field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type in ['Random', 'ConsistentHash', 'DynamicModule'] ? !has(self.slowStart) : true",message="Currently SlowStart is only supported for RoundRobin, LeastRequest, and BackendUtilization load balancers."
// +kubebuilder:validation:XValidation:rule="self.type == 'ConsistentHash' && has(self.zoneAware) ? !has(self.zoneAware.preferLocal) : true",message="PreferLocal zone-aware routing is not supported for ConsistentHash load balancers. Use weightedZones instead."
// +kubebuilder:validation:XValidation:rule="self.type == 'BackendUtilization' && has(self.zoneAware) ? !has(self.zoneAware.preferLocal) : true",message="PreferLocal zone-aware routing is not currently supported for BackendUtilization load balancers. Only WeightedZones can be used with BackendUtilization."
// +kubebuilder:validation:XValidation:rule="self.type == 'DynamicModule' ? !has(self.zoneAware) : true",message="ZoneAware routing is not supported for DynamicModule load balancers."
// +kubebuilder:validation:XValidation:rule="has(self.zoneAware) ? !(has(self.zoneAware.preferLocal) && has(self.zoneAware.weightedZones)) : true",message="ZoneAware PreferLocal and WeightedZones cannot be specified together."
// +kubebuilder:validation:XValidation:rule="has(self.zoneAware) && has(self.zoneAware.loadAware) ? !has(self.zoneAware.preferLocal) && !has(self.zoneAware.weightedZones) : true",message="ZoneAware LoadAware cannot be specified together with PreferLocal or WeightedZones."
// +kubebuilder:validation:XValidation:rule="self.type == 'ConsistentHash' && has(self.zoneAware) ? !has(self.zoneAware.loadAware) : true",message="LoadAware zone-aware routing is not supported for ConsistentHash load balancers. Use weightedZones instead."
// +kubebuilder:validation:XValidation:rule="self.type == 'DynamicModule' ? !has(self.endpointOverride) : true",message="EndpointOverride is not supported for DynamicModule load balancers."
type LoadBalancer struct {
	// Type decides the type of Load Balancer policy.
	// Valid LoadBalancerType values are
	// "ConsistentHash",
	// "LeastRequest",
	// "Random",
	// "RoundRobin",
	// "BackendUtilization",
	// "DynamicModule".
	//
	// +unionDiscriminator
	Type LoadBalancerType `json:"type"`
	// ConsistentHash defines the configuration when the load balancer type is
	// set to ConsistentHash
	//
	// +optional
	ConsistentHash *ConsistentHash `json:"consistentHash,omitempty"`

	// BackendUtilization defines the configuration when the load balancer type is
	// set to BackendUtilization.
	//
	// +optional
	BackendUtilization *BackendUtilization `json:"backendUtilization,omitempty"`

	// DynamicModule defines the configuration when the load balancer type is
	// set to DynamicModule. The referenced module must be registered in the
	// EnvoyProxy resource's dynamicModules allowlist.
	//
	// +optional
	// +notImplementedHide
	DynamicModule *DynamicModuleLBPolicy `json:"dynamicModule,omitempty"`

	// EndpointOverride defines the configuration for endpoint override.
	// When specified, the load balancer will attempt to route requests to endpoints
	// based on the override information extracted from request headers or metadata.
	//  If the override endpoints are not available, the configured load balancer policy will be used as fallback.
	//
	// +optional
	EndpointOverride *EndpointOverride `json:"endpointOverride,omitempty"`

	// SlowStart defines the configuration related to the slow start load balancer policy.
	// If set, during slow start window, traffic sent to the newly added hosts will gradually increase.
	// Supported for RoundRobin, LeastRequest, and BackendUtilization load balancers.
	//
	// +optional
	SlowStart *SlowStart `json:"slowStart,omitempty"`

	// ZoneAware defines the configuration related to the distribution of requests between locality zones.
	//
	// +optional
	ZoneAware *ZoneAware `json:"zoneAware,omitempty"`
}

// LoadBalancerType specifies the types of LoadBalancer.
// +kubebuilder:validation:Enum=ConsistentHash;LeastRequest;Random;RoundRobin;BackendUtilization;DynamicModule
type LoadBalancerType string

const (
	// ConsistentHashLoadBalancerType load balancer policy.
	ConsistentHashLoadBalancerType LoadBalancerType = "ConsistentHash"
	// LeastRequestLoadBalancerType load balancer policy.
	LeastRequestLoadBalancerType LoadBalancerType = "LeastRequest"
	// RandomLoadBalancerType load balancer policy.
	RandomLoadBalancerType LoadBalancerType = "Random"
	// RoundRobinLoadBalancerType load balancer policy.
	RoundRobinLoadBalancerType LoadBalancerType = "RoundRobin"
	// BackendUtilizationLoadBalancerType load balancer policy.
	BackendUtilizationLoadBalancerType LoadBalancerType = "BackendUtilization"
	// DynamicModuleLoadBalancerType load balancer policy.
	// +notImplementedHide
	DynamicModuleLoadBalancerType LoadBalancerType = "DynamicModule"
)

// ConsistentHash defines the configuration related to the consistent hash
// load balancer policy.
// +union
//
// +kubebuilder:validation:XValidation:rule="self.type == 'Header' ? has(self.header) : !has(self.header)",message="If consistent hash type is header, the header field must be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'Headers' ? has(self.headers) : !has(self.headers)",message="If consistent hash type is headers, the headers field must be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'Cookie' ? has(self.cookie) : !has(self.cookie)",message="If consistent hash type is cookie, the cookie field must be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'QueryParams' ? has(self.queryParams) : !has(self.queryParams)",message="If consistent hash type is queryParams, the queryParams field must be set."
type ConsistentHash struct {
	// ConsistentHashType defines the type of input to hash on. Valid Type values are
	// "SourceIP",
	// "Header",
	// "Headers",
	// "Cookie".
	// "QueryParams".
	//
	// +unionDiscriminator
	Type ConsistentHashType `json:"type"`

	// Header configures the header hash policy when the consistent hash type is set to Header.
	//
	// Deprecated: use Headers instead. This field will be removed in v1.11.
	// +optional
	Header *Header `json:"header,omitempty"`

	// Headers configures the header hash policy for each header, when the consistent hash type is set to Headers.
	//
	// +optional
	Headers []*Header `json:"headers,omitempty"`

	// Cookie configures the cookie hash policy when the consistent hash type is set to Cookie.
	//
	// +optional
	Cookie *Cookie `json:"cookie,omitempty"`

	// QueryParams configures the query parameter hash policy when the consistent hash type is set to QueryParams.
	//
	// +optional
	QueryParams []*QueryParam `json:"queryParams,omitempty"`

	// The table size for consistent hashing, must be prime number limited to 5000011.
	//
	// +kubebuilder:validation:Minimum=2
	// +kubebuilder:validation:Maximum=5000011
	// +kubebuilder:default=65537
	// +optional
	TableSize *uint64 `json:"tableSize,omitempty"`
}

// Header defines the header hashing configuration for consistent hash based
// load balancing.
type Header struct {
	// Name of the header to hash.
	Name string `json:"name"`
}

// QueryParam defines the query parameter name hashing configuration for consistent hash based
// load balancing.
type QueryParam struct {
	// Name of the query param to hash.
	Name string `json:"name"`
}

// Cookie defines the cookie hashing configuration for consistent hash based
// load balancing.
type Cookie struct {
	// Name of the cookie to hash.
	// If this cookie does not exist in the request, Envoy will generate a cookie and set
	// the TTL on the response back to the client based on Layer 4
	// attributes of the backend endpoint, to ensure that these future requests
	// go to the same backend endpoint. Make sure to set the TTL field for this case.
	Name string `json:"name"`
	// TTL of the generated cookie if the cookie is not present. This value sets the
	// Max-Age attribute value.
	//
	// +optional
	TTL *gwapiv1.Duration `json:"ttl,omitempty"`
	// Additional Attributes to set for the generated cookie.
	//
	// +optional
	Attributes map[string]string `json:"attributes,omitempty"`
}

// BackendUtilization defines configuration for Envoy's Backend Utilization policy.
// It uses Open Resource Cost Application (ORCA) load metrics reported by endpoints to make load balancing decisions.
// These metrics are typically sent by the backend service in response headers or trailers.
//
// The backend should report these metrics in header/trailer as one of the following formats:
// - Binary: `endpoint-load-metrics-bin` with base64-encoded serialized `OrcaLoadReport` proto.
// - JSON: `endpoint-load-metrics` with JSON-encoded `OrcaLoadReport` proto, e.g., `JSON {"cpu_utilization": 0.3}`.
// - TEXT: `endpoint-load-metrics` with comma-separated key-value pairs, e.g., `TEXT cpu=0.3,mem=0.8`.
//
// By default, Envoy Gateway removes these ORCA response headers/trailers before sending the response to the client
// (see KeepResponseHeaders). If you need the downstream client to see them, set KeepResponseHeaders to true.
//
// See Envoy proto: envoy.extensions.load_balancing_policies.client_side_weighted_round_robin.v3.ClientSideWeightedRoundRobin
// See ORCA Load Report proto: xds.data.orca.v3.orca_load_report.proto
type BackendUtilization struct {
	// A given endpoint must report load metrics continuously for at least this long before the endpoint weight will be used.
	// Default is 10s.
	// +optional
	BlackoutPeriod *gwapiv1.Duration `json:"blackoutPeriod,omitempty"`

	// If a given endpoint has not reported load metrics in this long, stop using the reported weight. Defaults to 3m.
	// +optional
	WeightExpirationPeriod *gwapiv1.Duration `json:"weightExpirationPeriod,omitempty"`

	// How often endpoint weights are recalculated. Values less than 100ms are capped at 100ms. Default 1s.
	// +optional
	WeightUpdatePeriod *gwapiv1.Duration `json:"weightUpdatePeriod,omitempty"`

	// ErrorUtilizationPenaltyPercent adjusts endpoint weights based on the error rate (eps/qps).
	// This is expressed as a percentage-based integer where 100 represents 1.0, 150 represents 1.5, etc.
	//
	// For example:
	// - 100 => 1.0x
	// - 120 => 1.2x
	// - 200 => 2.0x
	//
	// Must be non-negative.
	// +kubebuilder:validation:Minimum=0
	// +optional
	ErrorUtilizationPenaltyPercent *uint32 `json:"errorUtilizationPenaltyPercent,omitempty"`

	// Metric names used to compute utilization if application_utilization is not set.
	// For map fields in ORCA proto, use the form "<map_field>.<key>", e.g., "named_metrics.foo".
	// +optional
	MetricNamesForComputingUtilization []string `json:"metricNamesForComputingUtilization,omitempty"`

	// KeepResponseHeaders keeps the ORCA load report headers/trailers before sending the response to the client.
	// Defaults to false.
	// +optional
	// +kubebuilder:default=false
	KeepResponseHeaders *bool `json:"keepResponseHeaders,omitempty"`

	// OutOfBand enables out-of-band ORCA load reporting. When set, Envoy opens a
	// server-streaming gRPC connection to each endpoint's
	// xds.service.orca.v3.OpenRcaService/StreamCoreMetrics and pulls load
	// reports periodically, instead of relying on in-band ORCA metrics
	// carried in response headers/trailers.
	//
	// The backend must implement OpenRcaService for this to take effect.
	//
	// +optional
	OutOfBand *OutOfBandReporting `json:"outOfBand,omitempty"`
}

// OutOfBandReporting configures out-of-band ORCA load reporting for the
// BackendUtilization load balancer.
type OutOfBandReporting struct {
	// ReportingPeriod is how often Envoy requests load reports from the server.
	// Must be greater than 0. Defaults to 10s.
	//
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="reportingPeriod must be greater than 0"
	// +optional
	ReportingPeriod *gwapiv1.Duration `json:"reportingPeriod,omitempty"`

	// Port overrides the port used for the OutOfBand reporting connection, e.g. to
	// reach a separate reporting sidecar. Defaults to the endpoint's port.
	//
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	// +optional
	Port *int32 `json:"port,omitempty"`

	// Authority overrides the :authority header on the OutOfBand gRPC stream.
	// If unset, Envoy uses the endpoint hostname, then the dialed address, then
	// the cluster name.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=259
	// +kubebuilder:validation:Pattern=`^[^\x00\n\r]*$`
	// +optional
	Authority *string `json:"authority,omitempty"`
}

// DynamicModuleLBPolicy configures a custom load balancing algorithm
// implemented as a dynamic module (runtime-loaded shared library).
// The module must be registered in the EnvoyProxy resource's dynamicModules allowlist.
//
// See https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/load_balancing_policies/dynamic_modules/v3/dynamic_modules.proto
//
// +notImplementedHide
type DynamicModuleLBPolicy struct {
	// Name references a dynamic module registered in the EnvoyProxy resource's
	// dynamicModules list. The referenced module must exist in the registry;
	// otherwise, the policy will be rejected.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`
	Name string `json:"name"`

	// LBPolicyName identifies a specific load balancer implementation within
	// the dynamic module. A single shared library can contain multiple LB
	// policy implementations. This value is passed to the module's
	// initialization function to select the appropriate implementation.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	LBPolicyName string `json:"lbPolicyName"`

	// Config is optional configuration for the module's load balancer
	// implementation. This is serialized and passed to the module's
	// initialization function.
	//
	// +optional
	Config *apiextensionsv1.JSON `json:"config,omitempty"`
}

// ConsistentHashType defines the type of input to hash on.
// +kubebuilder:validation:Enum=SourceIP;Header;Headers;Cookie;QueryParams
type ConsistentHashType string

const (
	// SourceIPConsistentHashType hashes based on the source IP address.
	SourceIPConsistentHashType ConsistentHashType = "SourceIP"
	// HeaderConsistentHashType hashes based on a request header.
	//
	// Deprecated: use HeadersConsistentHashType instead. This value will be removed in v1.11.
	HeaderConsistentHashType ConsistentHashType = "Header"
	// HeadersConsistentHashType hashes based on multiple request headers.
	HeadersConsistentHashType ConsistentHashType = "Headers"
	// CookieConsistentHashType hashes based on a cookie.
	CookieConsistentHashType ConsistentHashType = "Cookie"
	// QueryParamsConsistentHashType hashes based on a multiple query parameter.
	QueryParamsConsistentHashType ConsistentHashType = "QueryParams"
)

// SlowStart defines the configuration related to the slow start load balancer policy.
type SlowStart struct {
	// Window defines the duration of the warm up period for newly added host.
	// During slow start window, traffic sent to the newly added hosts will gradually increase.
	// Currently only supports linear growth of traffic. For additional details,
	// see https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto#config-cluster-v3-cluster-slowstartconfig
	// +kubebuilder:validation:Required
	Window *gwapiv1.Duration `json:"window"`
	// TODO: Add support for non-linear traffic increases based on user usage.
}

// ZoneAware defines the configuration related to the distribution of requests between locality zones.
type ZoneAware struct {
	// PreferLocalZone configures zone-aware routing to prefer sending traffic to the local locality zone.
	//
	// +optional
	PreferLocal *PreferLocalZone `json:"preferLocal,omitempty"`

	// WeightedZones configures weight-based traffic distribution across locality zones.
	// Traffic is distributed proportionally based on the sum of all zone weights.
	//
	// +optional
	// +listType=map
	// +listMapKey=zone
	WeightedZones []WeightedZoneConfig `json:"weightedZones,omitempty"`

	// LoadAware configures load-aware routing across locality zones. Traffic stays in the
	// local zone while its utilization is within SpilloverThreshold of the remote
	// zones' average. Beyond that, traffic spills over to the remote zones based on their
	// available headroom.
	//
	// Zone utilization is computed from Open Request Cost Aggregation (ORCA) load reports, so
	// the backends must report ORCA load metrics, either in response headers/trailers or
	// out-of-band. See BackendUtilization for the supported formats.
	//
	// When the load balancer type is BackendUtilization, its settings (metric names, weight
	// update and expiration periods, and out-of-band reporting) are also used to compute zone
	// utilization. For other load balancer types, Envoy's defaults are used, and endpoints
	// within a zone are picked with the configured type.
	//
	// +optional
	// +notImplementedHide
	LoadAware *LoadAwareZone `json:"loadAware,omitempty"`
}

// LoadAwareZone configures load-aware routing across locality zones, based on the
// utilization the backends report through ORCA.
//
// See Envoy proto: envoy.extensions.load_balancing_policies.load_aware_locality.v3.LoadAwareLocality
//
// +notImplementedHide
type LoadAwareZone struct {
	// SpilloverThreshold is how much busier the local zone may be than the average
	// of the remote zones while still receiving all traffic. It is measured in utilization
	// points: with a threshold of 10%, a local zone at 60% utilization keeps all traffic as
	// long as the remote zones average at least 50%. This avoids cross-zone traffic when load
	// is roughly balanced. When the local zone is less utilized than the remote zones, all
	// traffic always stays local.
	// Defaults to 10%.
	//
	// +optional
	// +notImplementedHide
	SpilloverThreshold *gwapiv1.Fraction `json:"spilloverThreshold,omitempty"`

	// SmoothingTimeConstant controls how quickly zone utilization follows changes in the
	// reported load. Larger values give steadier traffic splits; smaller values react faster
	// to load shifts.
	// Must be greater than 0. Defaults to 5s, which settles within about 15s.
	//
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="smoothingTimeConstant must be greater than 0"
	// +optional
	// +notImplementedHide
	SmoothingTimeConstant *gwapiv1.Duration `json:"smoothingTimeConstant,omitempty"`

	// RemoteProbeFraction is the minimum share of traffic sent to the remote zones while all
	// traffic would otherwise stay local, so that their load reports stay fresh. It is split
	// across the remote zones in proportion to their number of endpoints.
	// Must be less than 100%. Set it to 0 to keep all such traffic local, which is only safe
	// when load is reported out-of-band, or when cross-zone traffic must be avoided.
	// Defaults to 3%.
	//
	// +kubebuilder:validation:XValidation:rule="self.numerator < self.denominator",message="remoteProbeFraction must be less than 100%"
	// +optional
	// +notImplementedHide
	RemoteProbeFraction *gwapiv1.Fraction `json:"remoteProbeFraction,omitempty"`
}

// PreferLocalZone configures zone-aware routing to prefer sending traffic to the local locality zone.
type PreferLocalZone struct {
	// ForceLocalZone defines override configuration for forcing all traffic to stay within the local zone instead of the default behavior
	// which maintains equal distribution among upstream endpoints while sending as much traffic as possible locally.
	//
	// +optional
	Force *ForceLocalZone `json:"force,omitempty"`

	// MinEndpointsThreshold is the minimum number of total upstream endpoints across all zones required to enable zone-aware routing.
	//
	// +optional
	MinEndpointsThreshold *uint64 `json:"minEndpointsThreshold,omitempty"`

	// Configures percentage of requests that will be considered for zone aware routing if zone aware routing is configured. If not specified, Envoy defaults to 100%.
	//
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +optional
	PercentageEnabled *uint32 `json:"percentageEnabled,omitempty"`

	// FailTrafficOnPanic rejects traffic instead of routing to all endpoints when the
	// cluster is in panic mode. Panic mode is entered when the share of healthy endpoints
	// drops below HealthCheck.PanicThreshold, and by default Envoy then load balances
	// across every endpoint, healthy or not. Setting this to true makes Envoy fail the
	// requests instead, applying backpressure to clients and giving the backend room to
	// recover.
	// Defaults to false.
	//
	// +optional
	FailTrafficOnPanic *bool `json:"failTrafficOnPanic,omitempty"`
}

// ForceLocalZone defines override configuration for forcing all traffic to stay within the local zone instead of the default behavior
// which maintains equal distribution among upstream endpoints while sending as much traffic as possible locally.
type ForceLocalZone struct {
	// MinEndpointsInZoneThreshold is the minimum number of upstream endpoints in the local zone required to honor the forceLocalZone
	// override. This is useful for protecting zones with fewer endpoints.
	//
	// +optional
	MinEndpointsInZoneThreshold *uint32 `json:"minEndpointsInZoneThreshold,omitempty"`
}

// WeightedZoneConfig defines the weight for a specific locality zone.
type WeightedZoneConfig struct {
	// Zone specifies the topology zone this weight applies to.
	// The value should match the topology.kubernetes.io/zone label
	// of the nodes where endpoints are running.
	// Zones not listed in the configuration receive a default weight of 1.
	Zone string `json:"zone"`

	// Weight defines the weight for this locality.
	// Higher values receive more traffic. The actual traffic distribution
	// is proportional to this value relative to other localities.
	Weight uint32 `json:"weight"`
}

// EndpointOverride defines the configuration for endpoint override.
// This allows endpoint picking to be implemented based on request headers or metadata.
// It extracts selected override endpoints from the specified sources (request headers, metadata, etc.).
// If no valid endpoint in the override list, then the configured load balancing policy is used as fallback.
type EndpointOverride struct {
	// ExtractFrom defines the sources to extract endpoint override information from.
	//
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=10
	ExtractFrom []EndpointOverrideExtractFrom `json:"extractFrom"`
}

// EndpointOverrideExtractFrom defines a source to extract endpoint override information from.
type EndpointOverrideExtractFrom struct {
	// Header defines the header to get the override endpoint addresses.
	// The header value must specify at least one endpoint in `IP:Port` format or multiple endpoints in `IP:Port,IP:Port,...` format.
	// For example `10.0.0.5:8080` or `[2600:4040:5204::1574:24ae]:80`.
	// The IPv6 address is enclosed in square brackets.
	//
	// +optional
	Header *string `json:"header,omitempty"`
}
