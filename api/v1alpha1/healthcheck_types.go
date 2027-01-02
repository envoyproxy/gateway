// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

// HealthCheck configuration to decide which endpoints
// are healthy and can be used for routing.
type HealthCheck struct {
	// Active health check configuration
	// +optional
	Active *ActiveHealthCheck `json:"active,omitempty"`

	// Passive passive check configuration
	// +optional
	Passive *PassiveHealthCheck `json:"passive,omitempty"`

	// When number of unhealthy endpoints for a backend reaches this threshold
	// Envoy will disregard health status and balance across all endpoints.
	// It's designed to prevent a situation in which host failures cascade throughout the cluster
	// as load increases. If not set, the default value is 50%. To disable panic mode, set value to `0`.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +optional
	PanicThreshold *uint32 `json:"panicThreshold,omitempty"`
}

// PassiveHealthCheck defines the configuration for passive health checks in the context of Envoy's Outlier Detection,
// see https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/outlier
type PassiveHealthCheck struct {
	// SplitExternalLocalOriginErrors enables splitting of errors between external and local origin.
	//
	// +kubebuilder:default=false
	// +optional
	SplitExternalLocalOriginErrors *bool `json:"splitExternalLocalOriginErrors,omitempty"`

	// Interval defines the time between passive health checks.
	//
	// +kubebuilder:default="3s"
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="interval must be greater than 0"
	// +optional
	Interval *gwapiv1.Duration `json:"interval,omitempty"`

	// ConsecutiveLocalOriginFailures sets the number of consecutive local origin failures triggering ejection.
	// Parameter takes effect only when split_external_local_origin_errors is set to true.
	//
	// +kubebuilder:default=5
	// +optional
	ConsecutiveLocalOriginFailures *uint32 `json:"consecutiveLocalOriginFailures,omitempty"`

	// ConsecutiveGatewayErrors sets the number of consecutive gateway errors triggering ejection.
	//
	// +optional
	ConsecutiveGatewayErrors *uint32 `json:"consecutiveGatewayErrors,omitempty"`

	// Consecutive5xxErrors sets the number of consecutive 5xx errors triggering ejection.
	//
	// +kubebuilder:default=5
	// +optional
	Consecutive5xxErrors *uint32 `json:"consecutive5XxErrors,omitempty"`

	// BaseEjectionTime defines the base duration for which a host will be ejected on consecutive failures.
	//
	// +kubebuilder:default="30s"
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="baseEjectionTime must be greater than 0"
	// +optional
	BaseEjectionTime *gwapiv1.Duration `json:"baseEjectionTime,omitempty"`

	// MaxEjectionPercent sets the maximum percentage of hosts in a cluster that can be ejected.
	//
	// +kubebuilder:default=10
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +optional
	MaxEjectionPercent *int32 `json:"maxEjectionPercent,omitempty"`

	// EnforcingSuccessRate is the percentage chance of ejecting an endpoint
	// identified as an outlier by success-rate statistics. A value of 0 disables
	// ejection by this detector. If omitted, Envoy uses its default of 100.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +optional
	EnforcingSuccessRate *uint32 `json:"enforcingSuccessRate,omitempty"`

	// EnforcingLocalOriginSuccessRate is the percentage chance of ejecting an
	// endpoint identified as an outlier by local-origin success-rate statistics.
	// A value of 0 disables ejection by this detector. If omitted, Envoy uses its
	// default of 100. This field only takes effect when splitExternalLocalOriginErrors is true.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +optional
	EnforcingLocalOriginSuccessRate *uint32 `json:"enforcingLocalOriginSuccessRate,omitempty"`

	// FailurePercentageThreshold sets the failure percentage threshold for outlier detection.
	// If the failure percentage of a given host is greater than or equal to this value, it will be ejected.
	// Defaults to 85.
	//
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	// +optional
	FailurePercentageThreshold *uint32 `json:"failurePercentageThreshold,omitempty"`

	// AlwaysEjectOneEndpoint defines whether at least one host should be ejected,
	// regardless of MaxEjectionPercent.
	//
	// +kubebuilder:default=false
	// +optional
	AlwaysEjectOneEndpoint *bool `json:"alwaysEjectOneEndpoint,omitempty"`
}

// ActiveHealthCheck defines the active health check configuration.
// EG supports various types of active health checking including HTTP, TCP, GRPC and UDP.
// +union
//
// +kubebuilder:validation:XValidation:rule="self.type == 'HTTP' ? has(self.http) : !has(self.http)",message="If Health Checker type is HTTP, http field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'TCP' ? has(self.tcp) : !has(self.tcp)",message="If Health Checker type is TCP, tcp field needs to be set."
// +kubebuilder:validation:XValidation:rule="has(self.grpc) ? self.type == 'GRPC' : true", message="The grpc field can only be set if the Health Checker type is GRPC."
// +kubebuilder:validation:XValidation:rule="self.type == 'UDP' ? has(self.udp) : !has(self.udp)",message="If Health Checker type is UDP, udp field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'UDP' ? !has(self.disableConnectionReuse) : true",message="disableConnectionReuse cannot be set if the Health Checker type is UDP."
type ActiveHealthCheck struct {
	// Timeout defines the time to wait for a health check response.
	//
	// +kubebuilder:default="1s"
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="timeout must be greater than 0"
	// +optional
	Timeout *gwapiv1.Duration `json:"timeout"`

	// Interval defines the time between active health checks.
	//
	// +kubebuilder:default="3s"
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="interval must be greater than 0"
	// +optional
	Interval *gwapiv1.Duration `json:"interval"`

	// InitialJitter defines the maximum time Envoy will wait before the first health check.
	// Envoy will randomly select a value between 0 and the initial jitter value.
	//
	// +optional
	InitialJitter *gwapiv1.Duration `json:"initialJitter,omitempty"`

	// UnhealthyThreshold defines the number of unhealthy health checks required before a backend host is marked unhealthy.
	// Without RetriableStatuses configured, any health check failure results in the host being immediately
	// considered unhealthy. When RetriableStatuses is set, health checks returning those statuses are retried
	// up to this threshold before the host is marked unhealthy.
	//
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=3
	// +optional
	UnhealthyThreshold *uint32 `json:"unhealthyThreshold"`

	// HealthyThreshold defines the number of healthy health checks required before a backend host is marked healthy.
	//
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=1
	// +optional
	HealthyThreshold *uint32 `json:"healthyThreshold"`

	// DisableConnectionReuse determines whether the active health check connection to a
	// backend host is closed after each health check probe. When set to true, Envoy opens a
	// new connection for each health check, which is useful for backends (such as
	// haproxy-style agent checks) that do not expect a reused connection.
	// Defaults to false, which reuses the connection across probes.
	// It cannot be set for the UDP health checker, which always uses a new socket per probe.
	//
	// +optional
	DisableConnectionReuse *bool `json:"disableConnectionReuse,omitempty"`

	// Type defines the type of health checker.
	// +kubebuilder:validation:Enum=HTTP;TCP;GRPC;UDP
	// +unionDiscriminator
	Type ActiveHealthCheckerType `json:"type" yaml:"type"`

	// HTTP defines the configuration of http health checker.
	// It's required while the health checker type is HTTP.
	// +optional
	HTTP *HTTPActiveHealthChecker `json:"http,omitempty" yaml:"http,omitempty"`

	// TCP defines the configuration of tcp health checker.
	// It's required while the health checker type is TCP.
	// +optional
	TCP *TCPActiveHealthChecker `json:"tcp,omitempty" yaml:"tcp,omitempty"`

	// GRPC defines the configuration of the GRPC health checker.
	// It's optional, and can only be used if the specified type is GRPC.
	// +optional
	GRPC *GRPCActiveHealthChecker `json:"grpc,omitempty" yaml:"grpc,omitempty"`

	// UDP defines the configuration of the UDP health checker.
	// It's required while the health checker type is UDP.
	// It only applies to UDPRoute backends. It's ignored for other routes and for the
	// backends of other resources, such as telemetry, ext-auth or ext-proc backends.
	// +optional
	UDP *UDPActiveHealthChecker `json:"udp,omitempty" yaml:"udp,omitempty"`

	// Overrides defines the configuration of the overriding health check settings for all endpoints
	// in the backend cluster. This allows customization of port and other settings that may differ
	// from the main service configuration.
	// +optional
	Overrides *HealthCheckOverrides `json:"overrides,omitempty" yaml:"overrides,omitempty"`

	// HealthCheckLog defines health check event logging configuration for this cluster.
	// When set, HC probe outcomes are logged to the configured sinks.
	// Takes precedence over the gateway-level EnvoyProxy.spec.telemetry.healthCheckLog.
	// +optional
	HealthCheckLog *ProxyHealthCheckLog `json:"healthCheckLog,omitempty" yaml:"healthCheckLog,omitempty"`
}

// ActiveHealthCheckerType is the type of health checker.
// +kubebuilder:validation:Enum=HTTP;TCP;GRPC;UDP
type ActiveHealthCheckerType string

const (
	// ActiveHealthCheckerTypeHTTP defines the HTTP type of health checking.
	ActiveHealthCheckerTypeHTTP ActiveHealthCheckerType = "HTTP"
	// ActiveHealthCheckerTypeTCP defines the TCP type of health checking.
	ActiveHealthCheckerTypeTCP ActiveHealthCheckerType = "TCP"
	// ActiveHealthCheckerTypeGRPC defines the GRPC type of health checking.
	ActiveHealthCheckerTypeGRPC ActiveHealthCheckerType = "GRPC"
	// ActiveHealthCheckerTypeUDP defines the UDP type of health checking.
	ActiveHealthCheckerTypeUDP ActiveHealthCheckerType = "UDP"
)

// HTTPActiveHealthChecker defines the settings of http health check.
// +kubebuilder:validation:XValidation:rule="!has(self.requestBody) || (has(self.method) && self.method.upperAscii() in ['POST','PUT'])",message="The requestBody field can only be set when method is POST or PUT."
type HTTPActiveHealthChecker struct {
	// Hostname defines the HTTP Host header used for active HTTP health checks.
	// Host selection uses this order: this field, the associated Backend endpoint
	// hostname if available, then the effective Route hostname.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	// +optional
	Hostname *string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
	// Path defines the HTTP path that will be requested during health checking.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Path string `json:"path" yaml:"path"`
	// Protocol is the HTTP protocol that active health check requests are sent with.
	//
	// Defaults to Auto, which uses the same protocol as regular requests to the backend:
	//
	//   - HTTP2 for a backend configured for HTTP/2, through a `kubernetes.io/h2c`,
	//     `gateway.envoyproxy.io/h2c` or `grpc` appProtocol, or as the backend of a
	//     GRPCRoute.
	//   - The protocol negotiated through ALPN for a TLS backend that negotiates it,
	//     with HTTP1 as the fallback when nothing is negotiated.
	//   - HTTP1 otherwise.
	//
	// Set HTTP1 or HTTP2 when the health check endpoint speaks a different protocol than
	// the application, for example a backend that serves HTTP/1.1 traffic but only
	// accepts HTTP/2 health checks. An explicit protocol is always used as is.
	//
	// +kubebuilder:default=Auto
	// +optional
	Protocol *HTTPHealthCheckProtocol `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	// Method defines the HTTP method used for health checking.
	// Defaults to GET
	// +kubebuilder:validation:MaxLength=16
	// +optional
	Method *string `json:"method,omitempty" yaml:"method,omitempty"`
	// ExpectedStatuses defines a list of HTTP response statuses considered healthy.
	// Defaults to 200 only
	// +optional
	ExpectedStatuses []HTTPStatus `json:"expectedStatuses,omitempty" yaml:"expectedStatuses,omitempty"`
	// RetriableStatuses defines a list of HTTP response statuses considered retriable.
	// Responses matching these statuses count towards the unhealthy threshold but
	// do not result in the host being considered immediately unhealthy.
	// The expected statuses take precedence for any range overlaps with this field.
	// +optional
	RetriableStatuses []HTTPStatus `json:"retriableStatuses,omitempty" yaml:"retriableStatuses,omitempty"`
	// ExpectedResponse defines a list of HTTP expected responses to match.
	// +optional
	ExpectedResponse *ActiveHealthCheckPayload `json:"expectedResponse,omitempty" yaml:"expectedResponse,omitempty"`
	// RequestBody defines the HTTP request body payload sent during health checking.
	// +optional
	RequestBody *ActiveHealthCheckPayload `json:"requestBody,omitempty" yaml:"requestBody,omitempty"`
}

// HTTPHealthCheckProtocol specifies the HTTP protocol used to send active HTTP
// health check requests to the backend.
// +kubebuilder:validation:Enum=Auto;HTTP1;HTTP2
type HTTPHealthCheckProtocol string

const (
	// HTTPHealthCheckProtocolAuto derives the health check protocol from the effective
	// upstream protocol of the backend.
	HTTPHealthCheckProtocolAuto HTTPHealthCheckProtocol = "Auto"
	// HTTPHealthCheckProtocolHTTP1 sends health check requests using HTTP/1.1.
	HTTPHealthCheckProtocolHTTP1 HTTPHealthCheckProtocol = "HTTP1"
	// HTTPHealthCheckProtocolHTTP2 sends health check requests using HTTP/2.
	HTTPHealthCheckProtocolHTTP2 HTTPHealthCheckProtocol = "HTTP2"
)

// TCPActiveHealthChecker defines the settings of tcp health check.
type TCPActiveHealthChecker struct {
	// Send defines the request payload.
	// +optional
	Send *ActiveHealthCheckPayload `json:"send,omitempty" yaml:"send,omitempty"`
	// Receive defines the expected response payload.
	// +optional
	Receive *ActiveHealthCheckPayload `json:"receive,omitempty" yaml:"receive,omitempty"`
}

// UDPActiveHealthChecker defines the settings of the UDP health check.
//
// +kubebuilder:validation:XValidation:rule="(!has(self.send.text) || size(self.send.text) > 0) && (!has(self.send.binary) || size(self.send.binary) > 0)",message="The UDP health check send payload must not be empty."
// +kubebuilder:validation:XValidation:rule="(!has(self.receive.text) || size(self.receive.text) > 0) && (!has(self.receive.binary) || size(self.receive.binary) > 0)",message="The UDP health check receive payload must not be empty."
type UDPActiveHealthChecker struct {
	// Send defines the payload sent as one datagram on each probe.
	Send ActiveHealthCheckPayload `json:"send" yaml:"send"`
	// Receive defines the reply that marks the probe as successful.
	// The reply must match this payload exactly.
	Receive ActiveHealthCheckPayload `json:"receive" yaml:"receive"`
}

// GRPCActiveHealthChecker defines the settings of the GRPC health check.
type GRPCActiveHealthChecker struct {
	// Service to send in the health check request.
	// If this is not specified, then the health check request applies to the entire
	// server and not to a specific service.
	// +optional
	Service *string `json:"service,omitempty" yaml:"service,omitempty"`
	// Hostname defines the value of the :authority header sent with active gRPC
	// health checks. Authority selection uses this order: this field, the
	// associated Backend endpoint hostname if available, then the effective Route
	// hostname. If none of them is set, Envoy falls back to the name of the
	// cluster, which is not a valid authority and is rejected by some gRPC
	// servers.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	// +optional
	Hostname *string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
}

// HealthCheckOverrides allows overriding default health check behavior for specific use cases.
type HealthCheckOverrides struct {
	// Port overrides the health check port.
	// If not set, the endpoint's serving port is used for health checks.
	// This is useful when health checks are served on a different port than
	// the main service port (e.g., port 443 for service, port 9090 for health checks).
	//
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port,omitempty"`
}

// ActiveHealthCheckPayloadType is the type of the payload.
// +kubebuilder:validation:Enum=Text;Binary
type ActiveHealthCheckPayloadType string

const (
	// ActiveHealthCheckPayloadTypeText defines the Text type payload.
	ActiveHealthCheckPayloadTypeText ActiveHealthCheckPayloadType = "Text"
	// ActiveHealthCheckPayloadTypeBinary defines the Binary type payload.
	ActiveHealthCheckPayloadTypeBinary ActiveHealthCheckPayloadType = "Binary"
)

// ActiveHealthCheckPayload defines the encoding of the payload bytes in the payload.
// +union
// +kubebuilder:validation:XValidation:rule="self.type == 'Text' ? has(self.text) : !has(self.text)",message="If payload type is Text, text field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'Binary' ? has(self.binary) : !has(self.binary)",message="If payload type is Binary, binary field needs to be set."
type ActiveHealthCheckPayload struct {
	// Type defines the type of the payload.
	// +kubebuilder:validation:Enum=Text;Binary
	// +unionDiscriminator
	Type ActiveHealthCheckPayloadType `json:"type" yaml:"type"`
	// Text payload in plain text.
	// +optional
	Text *string `json:"text,omitempty" yaml:"text,omitempty"`
	// Binary payload base64 encoded.
	// +optional
	Binary []byte `json:"binary,omitempty" yaml:"binary,omitempty"`
}
