// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import (
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// WasmEnv defines the environment variables for the VM of a Wasm extension
type WasmEnv struct {
	// HostKeys is a list of keys for environment variables from the host envoy process
	// that should be passed into the Wasm VM. This is useful for passing secrets to to Wasm extensions.
	// +optional
	HostKeys []string `json:"hostKeys,omitempty"`
}

// Wasm defines a Wasm extension.
//
// Note: at the moment, Envoy Gateway does not support configuring Wasm runtime.
// v8 is used as the VM runtime for the Wasm extensions.
// +kubebuilder:validation:XValidation:rule="has(self.code) || (has(self.name) && self.name.matches('^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$'))",message="either code must be set, or name must be set and match the wasmModules name pattern"
// +kubebuilder:validation:XValidation:rule="!(has(self.failurePolicy) && has(self.failOpen) && self.failOpen)",message="failOpen cannot be set to true when failurePolicy is set; use failurePolicy only."
// +kubebuilder:validation:XValidation:rule="has(self.reload) ? self.failurePolicy == 'FailReload' : true",message="reload can only be set when failurePolicy is FailReload."
type Wasm struct {
	// Name is a unique name for this Wasm extension. It is used to identify the
	// Wasm extension if multiple extensions are handled by the same vm_id and root_id.
	// It's also used for logging/debugging.
	// If not specified, EG will generate a unique name for the Wasm extension.
	//
	// When Code is omitted, Name is required and must match a module registered
	// in EnvoyProxy.spec.wasmModules.
	//
	// +optional
	// +kubebuilder:validation:MaxLength=253
	Name *string `json:"name,omitempty"`

	// VMSharingScope defines the scope within which this extension may share a Wasm VM.
	// If Policy or unset, each policy's Wasm entry uses its own VM ID. The same
	// entry may reuse its VM across routes; different entries do not share a VM.
	// If Namespace, this extension may share a VM with other extensions that specify
	// Namespace in the same EnvoyExtensionPolicy namespace. Envoy determines VM
	// compatibility using the Wasm code and VM configuration, including environment
	// variables. Each Envoy worker has its own VM.
	//
	// Sharing a VM shares module-level state and VM failures. Plugin names and root
	// IDs are not changed; matching plugin identities may also share a root context.
	//
	// +optional
	// +kubebuilder:default=Policy
	VMSharingScope *WasmVMSharingScope `json:"vmSharingScope,omitempty"`

	// RootID is a unique ID for a set of extensions in a VM which will share a
	// RootContext and Contexts if applicable (e.g., an Wasm HttpFilter and an Wasm AccessLog).
	// If left blank, all extensions with a blank root_id with the same vm_id will share Context(s).
	//
	// Note: RootID must match the root_id parameter used to register the Context in the Wasm code.
	RootID *string `json:"rootID,omitempty"`

	// Code is the Wasm code for the extension.
	// When omitted, Name must match a module in EnvoyProxy.spec.wasmModules.
	//
	// +optional
	Code *WasmCodeSource `json:"code,omitempty"`

	// Config is the configuration for the Wasm extension.
	// This configuration will be passed as a JSON string to the Wasm extension.
	// +optional
	Config *apiextensionsv1.JSON `json:"config,omitempty"`

	// FailOpen is a switch used to control the behavior when a fatal error occurs
	// during the initialization or the execution of the Wasm extension.
	//
	// If FailOpen is set to true, the system bypasses the Wasm extension and
	// allows the traffic to pass through. If it is set to false or
	// not set (defaulting to false), the system blocks the traffic and returns
	// an HTTP 5xx error.
	//
	// If set to true, the Wasm extension will also be bypassed if the configuration is invalid.
	//
	// Prefer FailurePolicy, which supports the additional FailReload behavior.
	// FailOpen cannot be set to true together with FailurePolicy.
	//
	// +optional
	// +kubebuilder:default=false
	FailOpen *bool `json:"failOpen,omitempty"`

	// FailurePolicy defines the behavior when a fatal error occurs
	// during the initialization or the execution of the Wasm extension.
	//
	// If FailOpen is set, the system bypasses the Wasm extension and allows the
	// traffic to pass through. If FailClosed is set (default), the system blocks
	// the traffic and returns an HTTP 5xx error.
	//
	// If FailReload is set, the Wasm VM is reloaded with an exponential backoff
	// after a runtime error in the Wasm module, and traffic keeps failing
	// (following the FailClosed behavior) until the VM is successfully reloaded.
	// Note: Envoy applies FailReload only to runtime errors of the Wasm module;
	// other failures, such as a module that cannot be loaded, fall back to the
	// FailClosed behavior.
	//
	// FailurePolicy and the deprecated FailOpen field are mutually exclusive:
	// FailOpen cannot be set to true together with FailurePolicy.
	//
	// +optional
	FailurePolicy *WasmFailurePolicy `json:"failurePolicy,omitempty"`

	// Reload configures the Wasm VM reload behavior when FailurePolicy is
	// set to FailReload.
	//
	// +optional
	Reload *WasmReloadConfig `json:"reload,omitempty"`

	// Priority defines the location of the Wasm extension in the HTTP filter chain.
	// If not specified, the Wasm extension will be inserted before the router filter.
	// Priority *uint32 `json:"priority,omitempty"`

	// Env configures the environment for the Wasm extension
	// +optional
	Env *WasmEnv `json:"env,omitempty"`
}

// WasmFailurePolicy defines the behavior when a fatal error occurs
// during the initialization or the execution of a Wasm extension.
// +kubebuilder:validation:Enum=FailClosed;FailOpen;FailReload
type WasmFailurePolicy string

const (
	// WasmFailurePolicyFailClosed blocks the traffic and returns an HTTP 5xx
	// error when the Wasm extension fails. This is the default behavior.
	WasmFailurePolicyFailClosed WasmFailurePolicy = "FailClosed"

	// WasmFailurePolicyFailOpen bypasses the Wasm extension and allows the
	// traffic to pass through when the Wasm extension fails.
	WasmFailurePolicyFailOpen WasmFailurePolicy = "FailOpen"

	// WasmFailurePolicyFailReload reloads the Wasm VM after a runtime error in
	// the Wasm module, and keeps blocking the traffic until the VM is
	// successfully reloaded.
	WasmFailurePolicyFailReload WasmFailurePolicy = "FailReload"
)

// WasmReloadConfig defines the Wasm VM reload behavior.
type WasmReloadConfig struct {
	// Backoff is the backoff strategy applied between Wasm VM reload attempts.
	// If unset, Envoy's default of a 1s base interval is used.
	//
	// +optional
	Backoff *WasmBackoff `json:"backoff,omitempty"`
}

// WasmBackoff defines a jittered exponential backoff strategy.
type WasmBackoff struct {
	// BaseInterval is the base interval between Wasm VM reload attempts.
	// It must be greater than zero.
	//
	// If MaxInterval is set, BaseInterval must be less than or equal to it.
	BaseInterval *gwapiv1.Duration `json:"baseInterval"`

	// MaxInterval is the maximum interval between Wasm VM reload attempts.
	// It must be greater than or equal to BaseInterval.
	//
	// +optional
	MaxInterval *gwapiv1.Duration `json:"maxInterval,omitempty"`
}

// WasmVMSharingScope defines the scope within which Wasm extensions may share a VM.
// +kubebuilder:validation:Enum=Policy;Namespace
type WasmVMSharingScope string

const (
	// WasmVMSharingScopePolicy gives each policy's Wasm entry its own VM ID.
	// The same entry may reuse its VM across routes; different entries do not share a VM.
	WasmVMSharingScopePolicy WasmVMSharingScope = "Policy"

	// WasmVMSharingScopeNamespace allows compatible extensions that specify this
	// scope in the same EnvoyExtensionPolicy namespace to share a VM.
	WasmVMSharingScopeNamespace WasmVMSharingScope = "Namespace"
)

// WasmCodeSource defines the source of the Wasm code.
// +union
//
// +kubebuilder:validation:XValidation:rule="self.type == 'HTTP' ? has(self.http) : !has(self.http)",message="If type is HTTP, http field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'Image' ? has(self.image) : !has(self.image)",message="If type is Image, image field needs to be set."
type WasmCodeSource struct {
	// Type is the type of the source of the Wasm code.
	// Valid WasmCodeSourceType values are "HTTP" or "Image".
	//
	// +kubebuilder:validation:Enum=HTTP;Image
	// +unionDiscriminator
	Type WasmCodeSourceType `json:"type"`

	// HTTP is the HTTP URL containing the Wasm code.
	//
	// Note that the HTTP server must be accessible from the Envoy proxy.
	// +optional
	HTTP *HTTPWasmCodeSource `json:"http,omitempty"`

	// Image is the OCI image containing the Wasm code.
	//
	// Note that the image must be accessible from the Envoy Gateway.
	// +optional
	Image *ImageWasmCodeSource `json:"image,omitempty"`

	// PullPolicy is the policy to use when pulling the Wasm module by either the HTTP or Image source.
	// This field is only applicable when the SHA256 field is not set.
	//
	// If not specified, the default policy is IfNotPresent except for OCI images whose tag is latest.
	//
	// Note: EG does not update the Wasm module every time an Envoy proxy requests
	// the Wasm module even if the pull policy is set to Always.
	// It only updates the Wasm module when the EnvoyExtension resource version changes.
	//
	// +optional
	PullPolicy *ImagePullPolicy `json:"pullPolicy,omitempty"`
}

// WasmCodeSourceType specifies the types of sources for the Wasm code.
// +kubebuilder:validation:Enum=HTTP;Image
type WasmCodeSourceType string

const (
	// HTTPWasmCodeSourceType allows the user to specify the Wasm code in an HTTP URL.
	HTTPWasmCodeSourceType WasmCodeSourceType = "HTTP"

	// ImageWasmCodeSourceType allows the user to specify the Wasm code in an OCI image.
	ImageWasmCodeSourceType WasmCodeSourceType = "Image"
)

// WasmModuleSourceType specifies the types of sources for registered Wasm modules.
// +kubebuilder:validation:Enum=Local
type WasmModuleSourceType string

const (
	// LocalWasmModuleSourceType loads the module from the Envoy proxy local filesystem.
	LocalWasmModuleSourceType WasmModuleSourceType = "Local"
)

// WasmModuleSource defines where a registered Wasm module is loaded from.
// Mirrors DynamicModuleSource so additional source types can be added later.
// +union
//
// +kubebuilder:validation:XValidation:rule="self.type != 'Local' || has(self.local)",message="If type is Local, local field needs to be set."
type WasmModuleSource struct {
	// Type is the type of the source of the Wasm module.
	// Defaults to Local.
	//
	// +kubebuilder:default=Local
	// +unionDiscriminator
	// +optional
	Type *WasmModuleSourceType `json:"type,omitempty"`

	// Local specifies a module loaded from the proxy's local filesystem
	// by absolute path.
	//
	// +optional
	Local *LocalWasmModuleSource `json:"local,omitempty"`
}

// LocalWasmModuleSource defines a Wasm module loaded from the local filesystem.
type LocalWasmModuleSource struct {
	// Path is the absolute filesystem path to the Wasm module on the Envoy proxy.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=4096
	// +kubebuilder:validation:Pattern=`^/.*`
	Path string `json:"path"`
}

// WasmModuleEntry defines a Wasm module that is registered and allowed for use
// by EnvoyExtensionPolicy resources.
type WasmModuleEntry struct {
	// Name is the logical name for this module. EnvoyExtensionPolicy resources
	// reference modules by this name when wasm[].code is omitted.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`
	Name string `json:"name"`

	// Source defines where the Wasm module code is loaded from.
	Source WasmModuleSource `json:"source"`
}

// HTTPWasmCodeSource defines the HTTP URL containing the Wasm code.
type HTTPWasmCodeSource struct {
	// URL is the URL containing the Wasm code.
	// +kubebuilder:validation:Pattern=`^((https?:)(\/\/\/?)([\w]*(?::[\w]*)?@)?([\d\w\.-]+)(?::(\d+))?)?([\/\\\w\.()-]*)?(?:([?][^#]*)?(#.*)?)*`
	URL string `json:"url"`

	// SHA256 checksum that will be used to verify the Wasm code.
	//
	// If not specified, Envoy Gateway will not verify the downloaded Wasm code.
	// kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
	// +optional
	SHA256 *string `json:"sha256"`

	// TLS configuration when connecting to the Wasm code source.
	// If unset, system trust store is used for HTTPS url.
	// +optional
	TLS *WasmCodeSourceTLSConfig `json:"tls,omitempty"`
}

// ImageWasmCodeSource defines the OCI image containing the Wasm code.
type ImageWasmCodeSource struct {
	// URL is the URL of the OCI image.
	// URL can be in the format of `registry/image:tag` or `registry/image@sha256:digest`.
	URL string `json:"url"`

	// SHA256 checksum that will be used to verify the OCI image.
	//
	// It must match the digest of the OCI image.
	//
	// If not specified, Envoy Gateway will not verify the downloaded OCI image.
	// kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
	// +optional
	SHA256 *string `json:"sha256"`

	// PullSecretRef is a reference to the secret containing the credentials to pull the image.
	// +kubebuilder:validation:XValidation:message="only support Secret kind.",rule="self.kind == 'Secret'"
	// +optional
	PullSecretRef *gwapiv1.SecretObjectReference `json:"pullSecretRef,omitempty"`

	// TLS configuration when connecting to the Wasm code source.
	// If unset, system trust store is used.
	// +optional
	TLS *WasmCodeSourceTLSConfig `json:"tls,omitempty"`
}

// ImagePullPolicy defines the policy to use when pulling an OIC image.
// +kubebuilder:validation:Enum=IfNotPresent;Always
type ImagePullPolicy string

const (
	// ImagePullPolicyIfNotPresent will only pull the image if it does not already exist in the EG cache.
	ImagePullPolicyIfNotPresent ImagePullPolicy = "IfNotPresent"

	// ImagePullPolicyAlways will pull the image when the EnvoyExtension resource version changes.
	// Note: EG does not update the Wasm module every time an Envoy proxy requests the Wasm module.
	ImagePullPolicyAlways ImagePullPolicy = "Always"
)

// WasmCodeSourceTLSConfig defines the TLS configuration when connecting to the Wasm code source.
type WasmCodeSourceTLSConfig struct {
	// CACertificateRef contains a reference to
	// Kubernetes objects that contain TLS certificates of
	// the Certificate Authorities that can be used
	// as a trust anchor to validate the certificates presented by the Wasm code source.
	//
	// Kubernetes ConfigMap, Kubernetes Secret, and Kubernetes ClusterTrustBundle are supported.
	CACertificateRef gwapiv1.SecretObjectReference `json:"caCertificateRef"`
}
