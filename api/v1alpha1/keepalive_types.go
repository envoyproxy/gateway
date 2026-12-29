// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import (
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// TCPKeepalive define the TCP Keepalive configuration.
type TCPKeepalive struct {
	// The total number of unacknowledged probes to send before deciding
	// the connection is dead.
	// Defaults to 9.
	// Must be between 1 and 127, or 0 to disable TCP keepalive on backend connections.
	// 0 is not supported in ClientTrafficPolicy.
	//
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=127
	Probes *uint32 `json:"probes,omitempty"`
	// The duration a connection needs to be idle before keep-alive
	// probes start being sent.
	// The duration format is
	// Defaults to `7200s`.
	// Must be between 1s and 32767s, or 0s to disable TCP keepalive on backend connections.
	// Rounded down to whole seconds. 0s is not supported in ClientTrafficPolicy.
	//
	// +optional
	// +kubebuilder:validation:XValidation:rule="duration(self) == duration('0s') || (duration(self) >= duration('1s') && duration(self) < duration('32768s'))",message="idleTime must be between 1s and 32767s, or 0s where supported"
	IdleTime *gwapiv1.Duration `json:"idleTime,omitempty"`
	// The duration between keep-alive probes.
	// Defaults to `75s`.
	// Must be between 1s and 32767s, or 0s to disable TCP keepalive on backend connections.
	// Rounded down to whole seconds. 0s is not supported in ClientTrafficPolicy.
	//
	// +optional
	// +kubebuilder:validation:XValidation:rule="duration(self) == duration('0s') || (duration(self) >= duration('1s') && duration(self) < duration('32768s'))",message="interval must be between 1s and 32767s, or 0s where supported"
	Interval *gwapiv1.Duration `json:"interval,omitempty"`
}
