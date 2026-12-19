// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

// Timeout defines configuration for timeouts related to connections.
type Timeout struct {
	// Timeout settings for TCP.
	//
	// +optional
	TCP *TCPTimeout `json:"tcp,omitempty"`

	// Timeout settings for HTTP.
	//
	// +optional
	HTTP *HTTPTimeout `json:"http,omitempty"`
}

type TCPTimeout struct {
	// The timeout for network connection establishment, including TCP and TLS handshakes.
	// Default: 10 seconds.
	//
	// +optional
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="connectTimeout must be greater than 0"
	ConnectTimeout *gwapiv1.Duration `json:"connectTimeout,omitempty"`
}

type HTTPTimeout struct {
	// The idle timeout for an HTTP connection. Idle time is defined as a period in which there are no active requests in the connection.
	// Default: 1 hour.
	//
	// +optional
	ConnectionIdleTimeout *gwapiv1.Duration `json:"connectionIdleTimeout,omitempty"`

	// The maximum duration of an HTTP connection.
	// Default: unlimited.
	//
	// +optional
	MaxConnectionDuration *gwapiv1.Duration `json:"maxConnectionDuration,omitempty"`

	// RequestTimeout is the time until which entire response is received from the upstream.
	//
	// +optional
	RequestTimeout *gwapiv1.Duration `json:"requestTimeout,omitempty" yaml:"requestTimeout,omitempty"`

	// MaxStreamDuration is the maximum duration for a stream to complete. This timeout measures the time
	// from when the request is sent until the response stream is fully consumed and does not apply to
	// non-streaming requests.
	// When set to "0s", no max duration is applied and streams can run indefinitely.
	//
	// +optional
	MaxStreamDuration *gwapiv1.Duration `json:"maxStreamDuration,omitempty"`

	//  The stream idle timeout defines the amount of time a stream can exist without any upstream or downstream activity.
	//  If not specified, StreamIdleTimeout is inherited from the listener-level setting, which can be configured via ClientTrafficPolicy.
	//
	// +optional
	StreamIdleTimeout *gwapiv1.Duration `json:"streamIdleTimeout,omitempty"`
}

type ClientTimeout struct {
	// Timeout settings for TCP.
	//
	// +optional
	TCP *TCPClientTimeout `json:"tcp,omitempty"`

	// Timeout settings for HTTP.
	//
	// +optional
	HTTP *HTTPClientTimeout `json:"http,omitempty"`

	// Timeout settings for UDP listeners. These do not apply to HTTP/3 (QUIC)
	// traffic on HTTPS listeners.
	//
	// +optional
	UDP *UDPClientTimeout `json:"udp,omitempty"`
}

// UDPClientTimeout configures sessions on listeners whose protocol is UDP.
// It has no effect on other listeners, including HTTP/3 (QUIC) on HTTPS listeners.
type UDPClientTimeout struct {
	// IdleTimeout for a UDP session. Idle time is defined as a period in which
	// there are no datagrams sent or received on either the upstream or
	// downstream side of the session. When the timeout fires, the session is
	// removed and its upstream socket is released.
	// Default: 1 minute.
	//
	// +optional
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="idleTimeout must be greater than 0"
	IdleTimeout *gwapiv1.Duration `json:"idleTimeout,omitempty"`
}

// TCPClientTimeout only provides timeout configuration on the listener whose protocol is TCP or TLS.
type TCPClientTimeout struct {
	// IdleTimeout for a TCP connection. Idle time is defined as a period in which there are no
	// bytes sent or received on either the upstream or downstream connection.
	// Default: 1 hour.
	//
	// +optional
	IdleTimeout *gwapiv1.Duration `json:"idleTimeout,omitempty"`

	// TLSHandshakeTimeout for a TCP connection. The maximum time to complete transport level connection negotiation
	// (e.g. the TLS handshake) after a connection is accepted.
	// If this expires before the transport reports connection establishment, the connection is summarily closed.
	//
	// +optional
	TLSHandshakeTimeout *gwapiv1.Duration `json:"tlsHandshakeTimeout,omitempty"`

	// ConnectionInspectionTimeout is the maximum time to wait for initial inspection
	// (TLS / SNI and protocol detection, or HTTP protocol parsing) of an incoming connection on the listener socket.
	// If exceeded, the connection is dropped.
	// Default: 15 seconds.
	//
	// +optional
	ConnectionInspectionTimeout *gwapiv1.Duration `json:"connectionInspectionTimeout,omitempty"`
}

type HTTPClientTimeout struct {
	// RequestReceivedTimeout is the duration envoy waits for the complete request reception. This timer starts upon request
	// initiation and stops when either the last byte of the request is sent upstream or when the response begins.
	//
	// +optional
	RequestReceivedTimeout *gwapiv1.Duration `json:"requestReceivedTimeout,omitempty"`

	// RequestHeadersReceivedTimeout is the duration envoy waits for the request headers to arrive.
	// The timer is activated when the first byte of the headers is received,
	// and is disarmed when the last byte of the headers has been received.
	// If not specified or set to 0, this timeout is disabled.
	//
	// +optional
	RequestHeadersReceivedTimeout *gwapiv1.Duration `json:"requestHeadersReceivedTimeout,omitempty"`

	// IdleTimeout for an HTTP connection. Idle time is defined as a period in which there are no active requests in the connection.
	// Default: 1 hour.
	//
	// +optional
	IdleTimeout *gwapiv1.Duration `json:"idleTimeout,omitempty"`

	//  The stream idle timeout defines the amount of time a stream can exist without any upstream or downstream activity.
	//  Default: 5 minutes.
	//
	// +optional
	StreamIdleTimeout *gwapiv1.Duration `json:"streamIdleTimeout,omitempty"`
}
