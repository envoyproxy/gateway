// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

// FaultInjection defines the fault injection policy to be applied. This configuration can be used to
// inject delays and abort requests to mimic failure scenarios such as service failures and overloads
// +union
//
// +kubebuilder:validation:XValidation:rule=" has(self.delay) || has(self.abort) ",message="Delay and abort faults are set at least one."
type FaultInjection struct {
	// If specified, a delay will be injected into the request.
	//
	// +optional
	Delay *FaultInjectionDelay `json:"delay,omitempty"`

	// If specified, the request will be aborted if it meets the configuration criteria.
	//
	// +optional
	Abort *FaultInjectionAbort `json:"abort,omitempty"`
}

// FaultInjectionDelay defines the delay fault injection configuration
type FaultInjectionDelay struct {
	// FixedDelay specifies the fixed delay duration
	//
	// +required
	FixedDelay *gwapiv1.Duration `json:"fixedDelay"`

	// Percentage specifies the percentage of requests to be delayed. Default 100%, if set 0, no requests will be delayed. Accuracy to 0.0001%.
	// +optional
	// +kubebuilder:default=100
	Percentage *float32 `json:"percentage,omitempty"`
}

// FaultInjectionAbort defines the abort fault injection configuration
// +union
//
// +kubebuilder:validation:XValidation:rule=" !(has(self.httpStatus) && has(self.grpcStatus)) ",message="httpStatus and grpcStatus cannot be simultaneously defined."
// +kubebuilder:validation:XValidation:rule=" has(self.httpStatus) || has(self.grpcStatus) ",message="httpStatus and grpcStatus are set at least one."
// +kubebuilder:validation:XValidation:rule="!has(self.grpcStatus) || !has(self.responseHeaders) || ((!has(self.responseHeaders.set) || self.responseHeaders.set.all(h, h.name.lowerAscii() != 'grpc-status')) && (!has(self.responseHeaders.add) || self.responseHeaders.add.all(h, h.name.lowerAscii() != 'grpc-status')))",message="grpcStatus cannot be combined with a grpc-status response header."
type FaultInjectionAbort struct {
	// StatusCode specifies the HTTP status code to be returned
	//
	// +optional
	// +kubebuilder:validation:Minimum=200
	// +kubebuilder:validation:Maximum=600
	HTTPStatus *int32 `json:"httpStatus,omitempty"`

	// GrpcStatus specifies the GRPC status code to be returned
	//
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=16
	GrpcStatus *int32 `json:"grpcStatus,omitempty"`

	// Percentage specifies the percentage of requests to be aborted. Default 100%, if set 0, no requests will be aborted. Accuracy to 0.0001%.
	// +optional
	// +kubebuilder:default=100
	Percentage *float32 `json:"percentage,omitempty"`

	// ResponseHeaders defines headers to add to the local abort response. At most 10 entries may be
	// configured across Set and Add.
	//
	// +optional
	ResponseHeaders *FaultInjectionAbortResponseHeaders `json:"responseHeaders,omitempty"`
}

// FaultInjectionAbortResponseHeaders defines headers to include in a fault-injection abort response.
//
// +kubebuilder:validation:XValidation:rule="(has(self.set) ? size(self.set) : 0) + (has(self.add) ? size(self.add) : 0) <= 10",message="at most 10 response header entries are allowed across set and add."
type FaultInjectionAbortResponseHeaders struct {
	// Set overwrites existing values for these headers, or adds them when absent.
	//
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=10
	Set []gwapiv1.HTTPHeader `json:"set,omitempty"`

	// Add appends values to existing headers, or adds them when absent.
	//
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=10
	Add []gwapiv1.HTTPHeader `json:"add,omitempty"`
}
