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
	// KindEnvoyProxy is the name of the EnvoyProxy kind.
	KindEnvoyProxy = "EnvoyProxy"
)

// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=envoy-gateway,shortName=eproxy
// +kubebuilder:subresource:status

// EnvoyProxy is the schema for the envoyproxies API.
// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type EnvoyProxy struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// EnvoyProxySpec defines the desired state of EnvoyProxy.
	Spec EnvoyProxySpec `json:"spec"`
	// EnvoyProxyStatus defines the actual state of EnvoyProxy.
	// +optional
	Status EnvoyProxyStatus `json:"status,omitempty"`
}

// EnvoyProxySpec defines the desired state of EnvoyProxy.
// +kubebuilder:validation:XValidation:rule="!has(self.luaValidation) || !has(self.lua)",message="only one of luaValidation or lua may be set"
// +kubebuilder:validation:XValidation:message="mergeGateways and mergeBackends cannot both be enabled",rule="!(has(self.mergeGateways) && self.mergeGateways && has(self.mergeBackends))"
type EnvoyProxySpec struct {
	// XDS configures the xDS resources generated for this proxy.
	//
	// +optional
	XDS *ProxyXDS `json:"xds,omitempty"`

	// Provider defines the desired resource provider and provider-specific configuration.
	// If unspecified, the "Kubernetes" resource provider is used with default configuration
	// parameters.
	//
	// +optional
	Provider *EnvoyProxyProvider `json:"provider,omitempty"`

	// Logging defines logging parameters for managed proxies.
	// +kubebuilder:default={level: {default: warn}}
	Logging ProxyLogging `json:"logging,omitempty"`

	// Telemetry defines telemetry parameters for managed proxies.
	//
	// +optional
	Telemetry *ProxyTelemetry `json:"telemetry,omitempty"`

	// Bootstrap defines the Envoy Bootstrap as a YAML string.
	// Visit https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/bootstrap/v3/bootstrap.proto#envoy-v3-api-msg-config-bootstrap-v3-bootstrap
	// to learn more about the syntax.
	// If set, this is the Bootstrap configuration used for the managed Envoy Proxy fleet instead of the default Bootstrap configuration
	// set by Envoy Gateway.
	// Some fields within the Bootstrap that are required to communicate with the xDS Server (Envoy Gateway) and receive xDS resources
	// from it are not configurable and will result in the `EnvoyProxy` resource being rejected.
	// Backward compatibility across minor versions is not guaranteed.
	// We strongly recommend using `egctl x translate` to generate a `EnvoyProxy` resource with the `Bootstrap` field set to the default
	// Bootstrap configuration used. You can edit this configuration, and rerun `egctl x translate` to ensure there are no validation errors.
	//
	// +optional
	Bootstrap *ProxyBootstrap `json:"bootstrap,omitempty"`

	// Concurrency defines the number of worker threads to run. If unset, it defaults to
	// the number of cpuset threads on the platform.
	//
	// +optional
	Concurrency *int32 `json:"concurrency,omitempty"`

	// RoutingType can be set to "Service" to use the Service Cluster IP for routing to the backend,
	// or it can be set to "Endpoint" to use Endpoint routing. The default is "Endpoint".
	// +optional
	RoutingType *RoutingType `json:"routingType,omitempty"`

	// ExtraArgs defines additional command line options that are provided to Envoy.
	// More info: https://www.envoyproxy.io/docs/envoy/latest/operations/cli#command-line-options
	// Note: some command line options are used internally(e.g. --log-level) so they cannot be provided here.
	//
	// +optional
	ExtraArgs []string `json:"extraArgs,omitempty"`

	// MergeGateways defines if Gateway resources should be merged onto the same Envoy Proxy Infrastructure.
	// Setting this field to true would merge all Gateway Listeners under the parent Gateway Class.
	// This means that the port, protocol and hostname tuple must be unique for every listener.
	// If a duplicate listener is detected, the newer listener (based on timestamp) will be rejected and its status will be updated with a "Accepted=False" condition.
	//
	// Mutually exclusive with MergeBackends.
	//
	// +optional
	MergeGateways *bool `json:"mergeGateways,omitempty"`

	// MergeBackends configures cluster deduplication: routes that reference the same backend
	// share a single Envoy cluster instead of Envoy Gateway generating one cluster per route
	// rule. This reduces xDS size, active health-check traffic, and stats cardinality, and
	// improves upstream connection pooling.
	//
	// Only a route's own backendRefs (HTTPRoute, GRPCRoute, TLSRoute, TCPRoute, UDPRoute) are
	// considered. A backend used any other way, such as a RequestMirror filter or an external
	// service of a SecurityPolicy or EnvoyExtensionPolicy, is never merged. A BackendTrafficPolicy
	// that targets a backend only reports status for Gateways where the backend is used as a route
	// backendRef.
	//
	// Disabled when unset; specifying this field at all (even without further configuration)
	// enables it. Mutually exclusive with MergeGateways.
	//
	// +optional
	MergeBackends *MergeBackendsConfig `json:"mergeBackends,omitempty"`

	// Shutdown defines configuration for graceful envoy shutdown process.
	//
	// +optional
	Shutdown *ShutdownConfig `json:"shutdown,omitempty"`

	// FilterOrder defines the order of filters in the Envoy proxy's HTTP filter chain.
	// The FilterPosition in the list will be applied in the order they are defined.
	// If unspecified, the default filter order is applied.
	// Default filter order is:
	//
	// - envoy.filters.http.custom_response
	//
	// - envoy.filters.http.health_check
	//
	// - envoy.filters.http.fault
	//
	// - envoy.filters.http.cors
	//
	// - envoy.filters.http.header_mutation
	//
	// - envoy.filters.http.ext_authz
	//
	// - envoy.filters.http.api_key_auth
	//
	// - envoy.filters.http.basic_auth
	//
	// - envoy.filters.http.oauth2
	//
	// - envoy.filters.http.jwt_authn
	//
	// - envoy.filters.http.stateful_session
	//
	// - envoy.filters.http.buffer
	//
	// - envoy.filters.http.lua
	//
	// - envoy.filters.http.ext_proc
	//
	// - envoy.filters.http.wasm
	//
	// - envoy.filters.http.dynamic_modules
	//
	// - envoy.filters.http.geoip
	//
	// - envoy.filters.http.rbac
	//
	// - envoy.filters.http.local_ratelimit
	//
	// - envoy.filters.http.ratelimit
	//
	// - envoy.filters.http.bandwidth_limit
	//
	// - envoy.filters.http.grpc_web
	//
	// - envoy.filters.http.grpc_json_transcoder
	//
	// - envoy.filters.http.grpc_stats
	//
	// - envoy.filters.http.credential_injector
	//
	// - envoy.filters.http.compressor
	//
	// - envoy.filters.http.dynamic_forward_proxy
	//
	// - envoy.filters.http.alternate_protocols_cache
	//
	// - envoy.filters.http.router
	//
	// Note: "envoy.filters.http.router" cannot be reordered, it's always the last filter in the chain.
	//
	// +optional
	FilterOrder []FilterPosition `json:"filterOrder,omitempty"`
	// BackendTLS is the TLS configuration for the Envoy proxy to use when connecting to backends.
	// These settings are applied on backends for which TLS policies are specified.
	// +optional
	BackendTLS *BackendTLSConfig `json:"backendTLS,omitempty"`

	// IPFamily specifies the IP family for the EnvoyProxy fleet.
	// This setting only affects the Gateway listener port and does not impact
	// other aspects of the Envoy proxy configuration.
	// If not specified, the system will operate as follows:
	// - It defaults to IPv4 only.
	// - IPv6 and dual-stack environments are not supported in this default configuration.
	// Note: To enable IPv6 or dual-stack functionality, explicit configuration is required.
	// +kubebuilder:validation:Enum=IPv4;IPv6;DualStack;PreferDualStack
	// +optional
	IPFamily *IPFamily `json:"ipFamily,omitempty"`

	// PreserveRouteOrder determines if the order of matching for HTTPRoutes is determined by Gateway-API
	// specification (https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#httprouterule)
	// or preserves the order defined by users in the HTTPRoute's HTTPRouteRule list.
	// Default: False
	//
	// +optional
	PreserveRouteOrder *bool `json:"preserveRouteOrder,omitempty"`

	// LuaValidation determines strictness of the Lua script validation for Lua EnvoyExtensionPolicies
	// Default: Strict
	//
	// Deprecated: Use Lua.ValidationType instead. This field will be removed in a future release.
	// +optional
	LuaValidation *LuaValidation `json:"luaValidation,omitempty"`

	// Lua configures how Lua scripts from EnvoyExtensionPolicy resources are
	// validated in the gateway controller. It selects the validation mode and, for the Strict
	// mode, defines the filesystem paths and environment variables the scripts are permitted to
	// access during validation.
	//
	// +optional
	Lua *LuaValidationConfig `json:"lua,omitempty"`

	// DynamicModules defines the set of dynamic modules that are allowed to be
	// used by EnvoyExtensionPolicy resources and dynamic module load balancer
	// policies. Each entry registers a module by a logical name and specifies
	// the shared library that Envoy will load.
	//
	// The EnvoyProxy owner is responsible for ensuring the module .so files are available
	// on the proxy container's filesystem (e.g., via init containers, custom images,
	// or shared volumes).
	//
	// +kubebuilder:validation:MaxItems=16
	// +listType=map
	// +listMapKey=name
	// +optional
	DynamicModules []DynamicModuleEntry `json:"dynamicModules,omitempty"`

	// WasmModules defines the set of Wasm modules that are allowed to be used by
	// EnvoyExtensionPolicy resources. Each entry registers a module by a logical
	// name and a source (currently Local path).
	//
	// When EnvoyExtensionPolicy.wasm[].code is omitted, wasm[].name is looked up
	// in this list.
	//
	// The EnvoyProxy owner is responsible for ensuring Local modules are available
	// on the proxy container's filesystem (e.g., via init containers, custom images,
	// or shared volumes). EnvoyExtensionPolicy never carries a raw filesystem path.
	// +kubebuilder:validation:MaxItems=16
	// +listType=map
	// +listMapKey=name
	// +optional
	WasmModules []WasmModuleEntry `json:"wasmModules,omitempty"`

	// GeoIP defines shared GeoIP provider configuration for this EnvoyProxy fleet.
	//
	// +optional
	GeoIP *EnvoyProxyGeoIP `json:"geoIP,omitempty"`

	// RateLimit configures a dedicated rate limit service (RLS) for the Gateway that
	// references this EnvoyProxy through spec.infrastructure.parametersRef. Envoy Gateway
	// deploys one RLS per such Gateway, and the Gateway's proxies use it for global rate
	// limiting instead of the shared rate limit service configured in EnvoyGateway.rateLimit.
	//
	// It takes effect only when extensionApis.enableDedicatedRateLimit is enabled in the
	// EnvoyGateway configuration, and only on an EnvoyProxy referenced by a Gateway. It is
	// ignored, with a warning, on an EnvoyProxy referenced by a GatewayClass, and it is never
	// inherited from the GatewayClass through mergeType. Merged Gateways (mergeGateways)
	// always use the shared rate limit service, and it is ignored for them without a warning.
	//
	// Secrets referenced by the Redis settings must be in the namespace where the
	// dedicated RLS runs: the controller namespace by default, or the Gateway namespace
	// in Gateway Namespace Mode.
	//
	// +optional
	RateLimit *EnvoyProxyRateLimit `json:"rateLimit,omitempty"`

	// MergeType controls how this EnvoyProxy merges with less specific configurations
	// in the hierarchy (EnvoyGateway defaults < GatewayClass < Gateway).
	// If unset, this EnvoyProxy completely replaces less specific settings.
	// When merging, if this EnvoyProxy sets envoyDeployment or envoyDaemonSet and a less
	// specific configuration sets the other, the less specific workload is converted to
	// the selected kind: its container, pod and name settings are kept, and settings that
	// only apply to the previous kind (including its patch, and envoyHpa when switching
	// to envoyDaemonSet) are dropped.
	// Note: this field has no effect when set in EnvoyGateway's default EnvoyProxySpec.
	// +kubebuilder:validation:Enum=Replace;StrategicMerge;JSONMerge
	// +optional
	MergeType *MergeType `json:"mergeType,omitempty"`
}

// ProxyXDS configures xDS resources generated for an EnvoyProxy.
type ProxyXDS struct {
	// Metadata configures the metadata included in xDS resources.
	// +optional
	Metadata *ProxyXDSMetadata `json:"metadata,omitempty"`
}

// ProxyXDSMetadata configures metadata included in xDS resources.
type ProxyXDSMetadata struct {
	// Endpoint configures metadata included on individual load balancing endpoints.
	// +optional
	Endpoint *ProxyXDSEndpointMetadata `json:"endpoint,omitempty"`
}

// ProxyXDSEndpointMetadata configures xDS metadata for upstream endpoints.
type ProxyXDSEndpointMetadata struct {
	// Pod configures Pod metadata for Pod-backed upstream endpoints.
	// Enabling this increases the size of xDS endpoint resources.
	// When omitted, Pod metadata is disabled.
	// +optional
	Pod *PodMetadataConfig `json:"pod,omitempty"`
}

// PodMetadataConfig configures the metadata included from the backing Pod.
// An empty configuration includes the Pod name and namespace.
type PodMetadataConfig struct{}

// EnvoyProxyRateLimit configures the dedicated rate limit service (RLS) of a Gateway:
// the rate limit settings shared with EnvoyGateway.rateLimit, plus the workload settings
// of the dedicated RLS.
type EnvoyProxyRateLimit struct {
	RateLimit `json:",inline"`

	// Deployment defines the desired state of the dedicated rate limit service Deployment.
	// Omitted settings use built-in defaults; the container image and image pull secrets
	// default to those of the shared rate limit deployment.
	// The name field is not supported and is ignored.
	//
	// +optional
	Deployment *KubernetesDeploymentSpec `json:"deployment,omitempty"`

	// HPA defines the Horizontal Pod Autoscaler settings for the dedicated rate limit
	// service Deployment. If the HPA is set, the Replicas field from Deployment will be
	// ignored. The name field is not supported and is ignored.
	//
	// +optional
	HPA *KubernetesHorizontalPodAutoscalerSpec `json:"hpa,omitempty"`

	// PDB allows to control the pod disruption budget of the dedicated rate limit service.
	// The name field is not supported and is ignored.
	//
	// +optional
	PDB *KubernetesPodDisruptionBudgetSpec `json:"pdb,omitempty"`
}

// MergeBackendsConfig configures backend cluster deduplication (MergeBackends). Its mere
// presence on EnvoyProxySpec enables it; a backendRef is only merged into a shared cluster when
// safe to do so, otherwise it falls back to a dedicated per-route cluster.
type MergeBackendsConfig struct {
	// Selector restricts cluster deduplication to backends whose target Service, ServiceImport,
	// or Backend resource matches this label selector. When unset, every otherwise-eligible
	// backend is merged. Use this to opt individual backends into deduplication gradually
	// instead of enabling it for every backend at once.
	//
	// +optional
	Selector *metav1.LabelSelector `json:"selector,omitempty"`
}

// EnvoyProxyGeoIP defines shared GeoIP provider settings for EnvoyProxy.
type EnvoyProxyGeoIP struct {
	// Provider defines the GeoIP provider configuration used by GeoIP filter instances.
	Provider GeoIPProvider `json:"provider"`
}

// +kubebuilder:validation:Enum=Strict;InsecureSyntax;Disabled
type LuaValidation string

const (
	// LuaValidationStrict is the default level and checks for issues during script execution.
	// Recommended if your scripts only use the standard Envoy Lua stream handle API and no external libraries.
	// For supported APIs, see: https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/lua_filter#stream-handle-api
	// INFO: This validation mode executes Lua scripts from EnvoyExtensionPolicy (EEP) resources in the gateway controller.
	// Since the Gateway controller watches EEPs across all namespaces (or namespaces matching the configured selector),
	// unprivileged users can create EEPs in their namespaces and cause arbitrary Lua code to execute in the Gateway controller process.
	// Security measures are in place to prevent unsafe Lua code from accessing critical system resources on the controller
	// and fail validation, preventing the unsafe code from flowing to the data plane proxy.
	LuaValidationStrict LuaValidation = "Strict"

	// LuaValidationInsecureSyntax checks for Lua syntax errors only.
	// Useful if your scripts use external libraries other than the standard Envoy Lua stream handle API.
	// WARNING: This mode does NOT offer any runtime validations, so no security measures are applied to validate Lua code safety.
	// Not recommended unless you completely trust all EnvoyExtensionPolicy resources.
	LuaValidationInsecureSyntax LuaValidation = "InsecureSyntax"

	// LuaValidationDisabled disables all Lua script validations.
	// WARNING: This mode does NOT offer any runtime or syntax validations, so no security measures are applied to validate Lua code safety.
	// Not recommended unless you completely trust all EnvoyExtensionPolicy resources.
	LuaValidationDisabled LuaValidation = "Disabled"
)

// LuaValidationConfig configures how Lua scripts from EnvoyExtensionPolicy resources are validated
// in the gateway controller.
//
// +union
// +kubebuilder:validation:XValidation:rule="!has(self.strictValidation) || !has(self.validationType) || self.validationType == 'Strict'",message="strictValidation can only be set when validationType is Strict"
type LuaValidationConfig struct {
	// ValidationType determines the strictness of the Lua script validation.
	// Default: Strict
	//
	// +unionDiscriminator
	// +kubebuilder:default=Strict
	// +optional
	ValidationType *LuaValidation `json:"validationType,omitempty"`

	// StrictValidation configures the security sandbox that the Strict validation mode executes Lua
	// scripts in, defining the filesystem paths and environment variables the scripts are permitted
	// to access during validation.
	//
	// It has no effect for the InsecureSyntax or Disabled modes, which do not execute the security
	// sandbox.
	//
	// +optional
	StrictValidation *StrictValidation `json:"strictValidation,omitempty"`
}

// StrictValidation defines the configuration that Strict Lua validation runs with.
//
// This configuration only applies to the Strict validation mode; it has no effect on the
// InsecureSyntax and Disabled modes.
type StrictValidation struct {
	// AllowedPaths is the list of filesystem path prefixes that Lua scripts are permitted to
	// access during validation (via io.open, io.input, io.output, io.lines, os.remove, os.rename).
	// A path is allowed when it equals an entry or is contained within an entry's subtree
	// (e.g. "/tmp" allows "/tmp/file.txt"). Paths are normalized (separators collapsed, made
	// absolute) before matching, and any "." or ".." traversal segment is always rejected.
	// When empty, all filesystem access is denied. Blank or whitespace-only entries are rejected,
	// as they would otherwise match every path and disable the sandbox. The filesystem root ("/")
	// is likewise rejected, as it would allow access to the entire filesystem and defeat the sandbox.
	// Note that a built-in set of sensitive paths is always denied, even if they are added to the
	// allowed paths here: /etc, /proc, /sys, /certs, /var/run/secrets, and /run/secrets.
	//
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=4096
	// +kubebuilder:validation:XValidation:rule="self.all(p, p.trim() != '')",message="allowedPaths entries must not be blank or whitespace-only"
	// +kubebuilder:validation:XValidation:rule="self.all(p, !p.matches('^/+$'))",message="allowedPaths entries must not be the filesystem root"
	// +optional
	AllowedPaths []string `json:"allowedPaths,omitempty"`

	// AllowedEnvVars is the list of environment variable names that Lua scripts are permitted to
	// access during validation (via os.getenv, os.setenv). Matching is exact and case-sensitive.
	// When empty, access to all environment variables is denied. Blank or whitespace-only entries
	// are rejected.
	//
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=256
	// +kubebuilder:validation:XValidation:rule="self.all(e, e.trim() != '')",message="allowedEnvVars entries must not be blank or whitespace-only"
	// +optional
	AllowedEnvVars []string `json:"allowedEnvVars,omitempty"`
}

// RoutingType defines the type of routing of this Envoy proxy.
type RoutingType string

const (
	// ServiceRoutingType is the RoutingType for Service Cluster IP routing.
	ServiceRoutingType RoutingType = "Service"
	// EndpointRoutingType is the RoutingType for Endpoint routing.
	EndpointRoutingType RoutingType = "Endpoint"
)

// BackendTLSConfig describes the BackendTLS configuration for Envoy Proxy.
type BackendTLSConfig struct {
	// ClientCertificateRef defines the reference to a Kubernetes Secret that contains
	// the client certificate and private key for Envoy to use when connecting to
	// backend services and external services, such as ExtAuth, ALS, OpenTelemetry, etc.
	// The Secret must be in the same namespace as the EnvoyProxy or Backend resource
	// that references it.
	// Cross-namespace references are not supported, even with a ReferenceGrant.
	// The ReferenceGrant requirement in the namespace field's description is inherited
	// from the Gateway API SecretObjectReference type and does not apply to this field.
	// +optional
	ClientCertificateRef *gwapiv1.SecretObjectReference `json:"clientCertificateRef,omitempty"`
	TLSSettings          `json:",inline"`
}

// FilterPosition defines the position of an Envoy HTTP filter in the filter chain.
// +kubebuilder:validation:XValidation:rule="(has(self.before) || has(self.after))",message="one of before or after must be specified"
// +kubebuilder:validation:XValidation:rule="(has(self.before) && !has(self.after)) || (!has(self.before) && has(self.after))",message="only one of before or after can be specified"
type FilterPosition struct {
	// Name of the filter.
	Name EnvoyFilter `json:"name"`

	// Before defines the filter that should come before the filter.
	// Only one of Before or After must be set.
	Before *EnvoyFilter `json:"before,omitempty"`

	// After defines the filter that should come after the filter.
	// Only one of Before or After must be set.
	After *EnvoyFilter `json:"after,omitempty"`
}

// EnvoyFilter defines the type of Envoy HTTP filter.
// +kubebuilder:validation:Enum=envoy.filters.http.custom_response;envoy.filters.http.health_check;envoy.filters.http.fault;envoy.filters.http.cors;envoy.filters.http.csrf;envoy.filters.http.header_mutation;envoy.filters.http.ext_authz;envoy.filters.http.api_key_auth;envoy.filters.http.basic_auth;envoy.filters.http.oauth2;envoy.filters.http.jwt_authn;envoy.filters.http.stateful_session;envoy.filters.http.buffer;envoy.filters.http.lua;envoy.filters.http.ext_proc;envoy.filters.http.wasm;envoy.filters.http.dynamic_modules;envoy.filters.http.geoip;envoy.filters.http.rbac;envoy.filters.http.local_ratelimit;envoy.filters.http.ratelimit;envoy.filters.http.bandwidth_limit;envoy.filters.http.grpc_web;envoy.filters.http.grpc_json_transcoder;envoy.filters.http.grpc_stats;envoy.filters.http.credential_injector;envoy.filters.http.compressor;envoy.filters.http.dynamic_forward_proxy;envoy.filters.http.alternate_protocols_cache
type EnvoyFilter string

// String returns the string representation of the EnvoyFilter type.
func (f EnvoyFilter) String() string {
	return string(f)
}

const (
	// EnvoyFilterCustomResponse defines the Envoy HTTP custom response filter.
	EnvoyFilterCustomResponse EnvoyFilter = "envoy.filters.http.custom_response"

	// EnvoyFilterHealthCheck defines the Envoy HTTP health check filter.
	EnvoyFilterHealthCheck EnvoyFilter = "envoy.filters.http.health_check"

	// EnvoyFilterFault defines the Envoy HTTP fault filter.
	EnvoyFilterFault EnvoyFilter = "envoy.filters.http.fault"

	// EnvoyFilterCORS defines the Envoy HTTP CORS filter.
	EnvoyFilterCORS EnvoyFilter = "envoy.filters.http.cors"

	// EnvoyFilterCSRF defines the Envoy HTTP CSRF filter.
	EnvoyFilterCSRF EnvoyFilter = "envoy.filters.http.csrf"

	// EnvoyFilterHeaderMutation defines the Envoy HTTP header mutation filter
	EnvoyFilterHeaderMutation EnvoyFilter = "envoy.filters.http.header_mutation"

	// EnvoyFilterExtAuthz defines the Envoy HTTP external authorization filter.
	EnvoyFilterExtAuthz EnvoyFilter = "envoy.filters.http.ext_authz"

	// EnvoyFilterAPIKeyAuth defines the Envoy HTTP api key authentication filter.
	//nolint:gosec // this is not an API key credential.
	EnvoyFilterAPIKeyAuth EnvoyFilter = "envoy.filters.http.api_key_auth"

	// EnvoyFilterBasicAuth defines the Envoy HTTP basic authentication filter.
	EnvoyFilterBasicAuth EnvoyFilter = "envoy.filters.http.basic_auth"

	// EnvoyFilterOAuth2 defines the Envoy HTTP OAuth2 filter.
	EnvoyFilterOAuth2 EnvoyFilter = "envoy.filters.http.oauth2"

	// EnvoyFilterJWTAuthn defines the Envoy HTTP JWT authentication filter.
	EnvoyFilterJWTAuthn EnvoyFilter = "envoy.filters.http.jwt_authn"

	// EnvoyFilterSessionPersistence defines the Envoy HTTP session persistence filter.
	EnvoyFilterSessionPersistence EnvoyFilter = "envoy.filters.http.stateful_session"

	// EnvoyFilterBuffer defines the Envoy HTTP buffer filter
	EnvoyFilterBuffer EnvoyFilter = "envoy.filters.http.buffer"

	// EnvoyFilterLua defines the Envoy HTTP Lua filter.
	EnvoyFilterLua EnvoyFilter = "envoy.filters.http.lua"

	// EnvoyFilterExtProc defines the Envoy HTTP external process filter.
	EnvoyFilterExtProc EnvoyFilter = "envoy.filters.http.ext_proc"

	// EnvoyFilterWasm defines the Envoy HTTP WebAssembly filter.
	EnvoyFilterWasm EnvoyFilter = "envoy.filters.http.wasm"

	// EnvoyFilterDynamicModules defines the Envoy HTTP dynamic modules filter.
	EnvoyFilterDynamicModules EnvoyFilter = "envoy.filters.http.dynamic_modules"

	// EnvoyFilterGeoIP defines the Envoy HTTP GeoIP filter.
	EnvoyFilterGeoIP EnvoyFilter = "envoy.filters.http.geoip"

	// EnvoyFilterRBAC defines the Envoy RBAC filter.
	EnvoyFilterRBAC EnvoyFilter = "envoy.filters.http.rbac"

	// EnvoyFilterLocalRateLimit defines the Envoy HTTP local rate limit filter.
	EnvoyFilterLocalRateLimit EnvoyFilter = "envoy.filters.http.local_ratelimit"

	// EnvoyFilterRateLimit defines the Envoy HTTP rate limit filter.
	EnvoyFilterRateLimit EnvoyFilter = "envoy.filters.http.ratelimit"

	// EnvoyFilterBandwidthLimit defines the Envoy HTTP bandwidth limit filter.
	EnvoyFilterBandwidthLimit EnvoyFilter = "envoy.filters.http.bandwidth_limit"

	// EnvoyFilterGRPCWeb defines the Envoy HTTP gRPC-web filter.
	EnvoyFilterGRPCWeb EnvoyFilter = "envoy.filters.http.grpc_web"

	// EnvoyFilterGRPCJSONTranscoder defines the Envoy HTTP gRPC-JSON transcoder filter.
	EnvoyFilterGRPCJSONTranscoder EnvoyFilter = "envoy.filters.http.grpc_json_transcoder"

	// EnvoyFilterGRPCStats defines the Envoy HTTP gRPC stats filter.
	EnvoyFilterGRPCStats EnvoyFilter = "envoy.filters.http.grpc_stats"

	// EnvoyFilterCredentialInjector defines the Envoy HTTP credential injector filter.
	EnvoyFilterCredentialInjector EnvoyFilter = "envoy.filters.http.credential_injector"

	// EnvoyFilterCompressor defines the Envoy HTTP compressor filter.
	EnvoyFilterCompressor EnvoyFilter = "envoy.filters.http.compressor"

	// EnvoyFilterDynamicForwardProxy defines the Envoy HTTP dynamic forward proxy filter.
	EnvoyFilterDynamicForwardProxy EnvoyFilter = "envoy.filters.http.dynamic_forward_proxy"

	// EnvoyFilterAlternateProtocolsCache defines the Envoy HTTP alternate protocols cache filter.
	EnvoyFilterAlternateProtocolsCache EnvoyFilter = "envoy.filters.http.alternate_protocols_cache"

	// EnvoyFilterRouter defines the Envoy HTTP router filter.
	EnvoyFilterRouter EnvoyFilter = "envoy.filters.http.router"

	// StatFormatterRouteName defines the Route Name formatter for stats
	StatFormatterRouteName string = "%ROUTE_NAME%"

	// StatFormatterRouteNamespace defines the Route Name formatter for stats
	StatFormatterRouteNamespace string = "%ROUTE_NAMESPACE%"

	// StatFormatterRouteKind defines the Route Name formatter for stats
	StatFormatterRouteKind string = "%ROUTE_KIND%"

	// StatFormatterRouteRuleName defines the Route Name formatter for stats
	StatFormatterRouteRuleName string = "%ROUTE_RULE_NAME%"

	// StatFormatterRouteRuleNumber defines the Route Name formatter for stats
	StatFormatterRouteRuleNumber string = "%ROUTE_RULE_NUMBER%"

	// StatFormatterBackendRefs defines the Route Name formatter for stats
	StatFormatterBackendRefs string = "%BACKEND_REFS%"
)

type ProxyTelemetry struct {
	// AccessLogs defines accesslog parameters for managed proxies.
	// If unspecified, will send default format to stdout.
	// +optional
	AccessLog *ProxyAccessLog `json:"accessLog,omitempty"`
	// Tracing defines tracing configuration for managed proxies.
	// If unspecified, will not send tracing data.
	// +optional
	Tracing *ProxyTracing `json:"tracing,omitempty"`

	// Metrics defines metrics configuration for managed proxies.
	Metrics *ProxyMetrics `json:"metrics,omitempty"`

	// RequestID configures Envoy request ID behavior.
	// +optional
	RequestID *RequestIDSettings `json:"requestID,omitempty"`

	// HealthCheckLog defines health check event logging for xRoute-backed clusters.
	// +optional
	HealthCheckLog *ProxyHealthCheckLog `json:"healthCheckLog,omitempty"`
}

// EnvoyProxyProviderType defines the types of providers supported by Envoy Proxy.
//
// +kubebuilder:validation:Enum=Kubernetes;Host
type EnvoyProxyProviderType string

const (
	// EnvoyProxyProviderTypeKubernetes defines the "Kubernetes" provider.
	EnvoyProxyProviderTypeKubernetes EnvoyProxyProviderType = "Kubernetes"

	// EnvoyProxyProviderTypeHost defines the "Host" provider.
	EnvoyProxyProviderTypeHost EnvoyProxyProviderType = "Host"
)

// RequestIDSettings defines configuration for Envoy's UUID request ID extension.
type RequestIDSettings struct {
	// Tracing configures Envoy's behavior for the UUID request ID extension,
	// including whether the trace sampling decision is packed into the UUID and
	// whether `X-Request-ID` is used for trace sampling decisions.
	//
	// When omitted, the default behavior is `PackAndSample`, which alters the UUID
	// to contain the trace sampling decision and uses `X-Request-ID` for stable
	// trace sampling.
	//
	// +optional
	Tracing *RequestIDExtensionAction `json:"tracing,omitempty"`
}

// RequestIDExtensionAction defines how the UUID request ID extension behaves
// with respect to packing the trace reason into the UUID and using the
// request ID for trace sampling decisions.
//
// +kubebuilder:validation:Enum=PackAndSample;Sample;Pack;Disable
type RequestIDExtensionAction string

const (
	// PackAndSample enables both behaviors:
	// - Alters the UUID to contain the trace sampling decision
	// - Uses `X-Request-ID` for trace sampling
	RequestIDExtensionActionPackAndSample RequestIDExtensionAction = "PackAndSample"
	// Sample uses `X-Request-ID` for trace sampling decisions, but does NOT alter
	// the UUID to pack the trace sampling decision.
	RequestIDExtensionActionSample RequestIDExtensionAction = "Sample"
	// Pack alters the UUID to contain the trace sampling decision, but does NOT
	// use `X-Request-ID` for trace sampling decisions.
	RequestIDExtensionActionPack RequestIDExtensionAction = "Pack"
	// Disable disables both behaviors:
	// - Does not alter the UUID
	// - Does not use `X-Request-ID` for trace sampling
	RequestIDExtensionActionDisable RequestIDExtensionAction = "Disable"
)

// EnvoyProxyProvider defines the desired state of a resource provider.
// +union
type EnvoyProxyProvider struct {
	// Type is the type of resource provider to use. A resource provider provides
	// infrastructure resources for running the data plane, e.g. Envoy proxy, and
	// optional auxiliary control planes. Supported types are "Kubernetes" and "Host".
	//
	// +unionDiscriminator
	Type EnvoyProxyProviderType `json:"type"`
	// Kubernetes defines the desired state of the Kubernetes resource provider.
	// Kubernetes provides infrastructure resources for running the data plane,
	// e.g. Envoy proxy. If unspecified and type is "Kubernetes", default settings
	// for managed Kubernetes resources are applied.
	//
	// +optional
	Kubernetes *EnvoyProxyKubernetesProvider `json:"kubernetes,omitempty"`
	// Host provides runtime deployment of the data plane as a child process on the
	// host environment.
	// If unspecified and type is "Host", default settings for the custom provider
	// are applied.
	//
	// +optional
	Host *EnvoyProxyHostProvider `json:"host,omitempty"`
}

// ShutdownConfig defines configuration for graceful envoy shutdown process.
type ShutdownConfig struct {
	// HealthCheckFailureDelay defines the delay before failing health checks during the graceful drain process.
	// If unspecified, defaults to 0 seconds.
	//
	// +optional
	HealthCheckFailureDelay *gwapiv1.Duration `json:"healthCheckFailureDelay,omitempty"`
	// DrainTimeout defines the graceful drain timeout. This should be less than the pod's terminationGracePeriodSeconds.
	// If unspecified, defaults to 60 seconds.
	//
	// +optional
	DrainTimeout *gwapiv1.Duration `json:"drainTimeout,omitempty"`
	// MinDrainDuration defines the minimum drain duration allowing time for endpoint deprogramming to complete.
	// If unspecified, defaults to 10 seconds.
	//
	// +optional
	MinDrainDuration *gwapiv1.Duration `json:"minDrainDuration,omitempty"`
	// DrainStrategy defines how Envoy drains HTTP connections during the graceful drain process.
	// TCP and UDP proxy connections are not drained by either strategy.
	// If unspecified, defaults to "Immediate".
	//
	// Switching to or from "Gradual" changes the listener configuration, which makes the running
	// Envoy proxies replace their listeners and drain the existing connections.
	//
	// +optional
	DrainStrategy *DrainStrategy `json:"drainStrategy,omitempty"`
}

// DrainStrategy defines the strategy Envoy uses to drain listener connections.
//
// +kubebuilder:validation:Enum=Gradual;Immediate
type DrainStrategy string

const (
	// DrainStrategyGradual drains HTTP connections progressively within the drain timeout.
	DrainStrategyGradual DrainStrategy = "Gradual"
	// DrainStrategyImmediate drains all HTTP connections once the drain process starts.
	DrainStrategyImmediate DrainStrategy = "Immediate"
)

// +kubebuilder:validation:XValidation:rule="((has(self.envoyDeployment) && !has(self.envoyDaemonSet)) || (!has(self.envoyDeployment) && has(self.envoyDaemonSet))) || (!has(self.envoyDeployment) && !has(self.envoyDaemonSet))",message="only one of envoyDeployment or envoyDaemonSet can be specified"
// +kubebuilder:validation:XValidation:rule="((has(self.envoyHpa) && !has(self.envoyDaemonSet)) || (!has(self.envoyHpa) && has(self.envoyDaemonSet))) || (!has(self.envoyHpa) && !has(self.envoyDaemonSet))",message="cannot use envoyHpa if envoyDaemonSet is used"
//
// EnvoyProxyKubernetesProvider defines configuration for the Kubernetes resource
// provider.
type EnvoyProxyKubernetesProvider struct {
	// EnvoyDeployment defines the desired state of the Envoy deployment resource.
	// If unspecified, default settings for the managed Envoy deployment resource
	// are applied.
	//
	// +optional
	EnvoyDeployment *KubernetesDeploymentSpec `json:"envoyDeployment,omitempty"`

	// EnvoyDaemonSet defines the desired state of the Envoy daemonset resource.
	// Disabled by default, a deployment resource is used instead to provision the Envoy Proxy fleet
	//
	// +optional
	EnvoyDaemonSet *KubernetesDaemonSetSpec `json:"envoyDaemonSet,omitempty"`

	// EnvoyService defines the desired state of the Envoy service resource.
	// If unspecified, default settings for the managed Envoy service resource
	// are applied.
	//
	// +optional
	EnvoyService *KubernetesServiceSpec `json:"envoyService,omitempty"`

	// EnvoyHpa defines the Horizontal Pod Autoscaler settings for Envoy Proxy Deployment.
	// If the HPA is set, the Replicas field from EnvoyDeployment will be ignored, and the
	// number of replicas is solely managed by the HPA. Use MinReplicas to control the
	// lower bound of the replica count instead.
	//
	// +optional
	EnvoyHpa *KubernetesHorizontalPodAutoscalerSpec `json:"envoyHpa,omitempty"`

	// UseListenerPortAsContainerPort disables the port shifting feature in the Envoy Proxy.
	// When set to false (default value), if the service port is a privileged port (1-1023), add a constant to the value converting it into an ephemeral port.
	// This allows the container to bind to the port without needing a CAP_NET_BIND_SERVICE capability.
	//
	// +optional
	UseListenerPortAsContainerPort *bool `json:"useListenerPortAsContainerPort,omitempty"`

	// EnvoyPDB allows to control the pod disruption budget of an Envoy Proxy.
	// +optional
	EnvoyPDB *KubernetesPodDisruptionBudgetSpec `json:"envoyPDB,omitempty"`

	// EnvoyServiceAccount defines the desired state of the Envoy service account resource.
	EnvoyServiceAccount *KubernetesServiceAccountSpec `json:"envoyServiceAccount,omitempty"`
}

// EnvoyProxyHostProvider defines configuration for the "Host" resource provider.
type EnvoyProxyHostProvider struct {
	// EnvoyVersion is the version of Envoy to use. If unspecified, the version
	// against which Envoy Gateway is built will be used.
	//
	// +optional
	EnvoyVersion *string `json:"envoyVersion,omitempty"`
}

type KubernetesServiceAccountSpec struct {
	// Name of the Service Account.
	// When unset, this defaults to an autogenerated name.
	//
	// +optional
	Name *string `json:"name,omitempty"`
}

// ProxyLogging defines logging parameters for managed proxies.
type ProxyLogging struct {
	// Level is a map of logging level per component, where the component is the key
	// and the log level is the value. If unspecified, defaults to "default: warn".
	//
	// +kubebuilder:default={default: warn}
	Level map[ProxyLogComponent]LogLevel `json:"level,omitempty"`
}

// ProxyLogComponent defines a component that supports a configured logging level.
// +kubebuilder:validation:Enum=system;upstream;http;connection;admin;client;filter;main;router;runtime
type ProxyLogComponent string

const (
	// LogComponentDefault defines the default logging component.
	// See more details: https://www.envoyproxy.io/docs/envoy/latest/operations/cli#cmdoption-l
	LogComponentDefault ProxyLogComponent = "default"

	// LogComponentUpstream defines the "upstream" logging component.
	LogComponentUpstream ProxyLogComponent = "upstream"

	// LogComponentHTTP defines the "http" logging component.
	LogComponentHTTP ProxyLogComponent = "http"

	// LogComponentConnection defines the "connection" logging component.
	LogComponentConnection ProxyLogComponent = "connection"

	// LogComponentAdmin defines the "admin" logging component.
	LogComponentAdmin ProxyLogComponent = "admin"

	// LogComponentClient defines the "client" logging component.
	LogComponentClient ProxyLogComponent = "client"

	// LogComponentFilter defines the "filter" logging component.
	LogComponentFilter ProxyLogComponent = "filter"

	// LogComponentMain defines the "main" logging component.
	LogComponentMain ProxyLogComponent = "main"

	// LogComponentRouter defines the "router" logging component.
	LogComponentRouter ProxyLogComponent = "router"

	// LogComponentRuntime defines the "runtime" logging component.
	LogComponentRuntime ProxyLogComponent = "runtime"
)

// ProxyBootstrap defines Envoy Bootstrap configuration.
// +union
// +kubebuilder:validation:XValidation:rule="self.type == 'JSONPatch' ? self.jsonPatches.size() > 0 : has(self.value)", message="provided bootstrap patch doesn't match the configured patch type"
type ProxyBootstrap struct {
	// Type is the type of the bootstrap configuration, it should be either **Replace**,  **Merge**, or **JSONPatch**.
	// If unspecified, it defaults to Replace.
	// +optional
	// +kubebuilder:default=Replace
	// +unionDiscriminator
	Type *BootstrapType `json:"type"`

	// Value is a YAML string of the bootstrap.
	// +optional
	Value *string `json:"value,omitempty"`

	// JSONPatches is an array of JSONPatches to be applied to the default bootstrap. Patches are
	// applied in the order in which they are defined.
	JSONPatches []JSONPatchOperation `json:"jsonPatches,omitempty"`
}

// BootstrapType defines the types of bootstrap supported by Envoy Gateway.
// +kubebuilder:validation:Enum=Merge;Replace;JSONPatch
type BootstrapType string

const (
	// Merge merges the provided bootstrap with the default one. The provided bootstrap can add or override a value
	// within a map, or add a new value to a list.
	// Please note that the provided bootstrap can't override a value within a list.
	BootstrapTypeMerge BootstrapType = "Merge"

	// Replace replaces the default bootstrap with the provided one.
	BootstrapTypeReplace BootstrapType = "Replace"

	// JSONPatch applies the provided JSONPatches to the default bootstrap.
	BootstrapTypeJSONPatch BootstrapType = "JSONPatch"
)

// EnvoyProxyStatus defines the observed state of EnvoyProxy.
type EnvoyProxyStatus struct {
	// Ancestors represent the status information for all the GatewayClass or Gateway
	// reference this EnvoyProxy with ParametersReference.
	//
	// +optional
	// +notImplementedHide
	Ancestors []EnvoyProxyAncestorStatus `json:"ancestors,omitempty"`
}

type EnvoyProxyAncestorStatus struct {
	// Conditions describes the status of the Policy with respect to the given Ancestor.
	//
	// +required
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// AncestorRef corresponds a GatewayClass or Gateway use this EnvoyProxy with ParametersReference.
	// +required
	AncestorRef gwapiv1.ParentReference `json:"ancestorRef"`
}

type EnvoyProxyConditionType string

const (
	EnvoyProxyConditionAccepted EnvoyProxyConditionType = "Accepted"

	EnvoyProxyConditionWarning EnvoyProxyConditionType = "Warning"
)

type EnvoyProxyConditionReason string

const (
	EnvoyProxyReasonAccepted EnvoyProxyConditionReason = "Accepted"

	EnvoyProxyReasonInvalidParameters EnvoyProxyConditionReason = "InvalidParameters"

	EnvoyProxyReasonDeprecatedField EnvoyProxyConditionReason = "DeprecatedField"

	// EnvoyProxyReasonPatchDisabled indicates that one or more Kubernetes resource
	// `patch` fields configured on this EnvoyProxy were ignored because patching is
	// disabled in the EnvoyGateway configuration.
	EnvoyProxyReasonPatchDisabled EnvoyProxyConditionReason = "PatchDisabled"

	// EnvoyProxyReasonInvalidField indicates that one or more fields configured on this
	// EnvoyProxy are invalid and were ignored, while the rest of the EnvoyProxy is applied.
	EnvoyProxyReasonInvalidField EnvoyProxyConditionReason = "InvalidField"

	// EnvoyProxyReasonDedicatedRateLimitIgnored indicates that dedicated rate limit settings
	// (rateLimit, including rateLimit.deployment, rateLimit.hpa and rateLimit.pdb) configured
	// on this EnvoyProxy were ignored, for example because dedicated rate limit services are disabled, or because
	// the EnvoyProxy is referenced by a GatewayClass.
	EnvoyProxyReasonDedicatedRateLimitIgnored EnvoyProxyConditionReason = "DedicatedRateLimitIgnored"

	// EnvoyProxyReasonMultipleWarnings is used with the "Warning" condition when the EnvoyProxy
	// has warnings with different reasons; the condition message lists all of them.
	EnvoyProxyReasonMultipleWarnings EnvoyProxyConditionReason = "Warnings"
)

// +kubebuilder:object:root=true

// EnvoyProxyList contains a list of EnvoyProxy
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
type EnvoyProxyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []EnvoyProxy `json:"items"`
}

// IPFamily defines the IP family to use for the Envoy proxy.
type IPFamily string

const (
	// IPv4 defines the IPv4 family.
	IPv4 IPFamily = "IPv4"
	// IPv6 defines the IPv6 family.
	IPv6 IPFamily = "IPv6"
	// DualStack defines the dual-stack family.
	// When set to DualStack, Envoy proxy will listen on both IPv4 and IPv6 addresses
	// for incoming client traffic, enabling support for both IP protocol versions.
	DualStack IPFamily = "DualStack"
	// PreferDualStack defines the dual-stack family, degrading to the single family
	// the cluster provides instead of failing when the cluster is not dual-stack.
	PreferDualStack IPFamily = "PreferDualStack"
)

func init() {
	localSchemeBuilder.Register(&EnvoyProxy{}, &EnvoyProxyList{})
}
