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
type Wasm struct {
	// Name is a unique name for this Wasm extension. It is used to identify the
	// Wasm extension if multiple extensions are handled by the same vm_id and root_id.
	// It's also used for logging/debugging.
	// If not specified, EG will generate a unique name for the Wasm extension.
	//
	// To use a module registered in EnvoyProxy.spec.wasmModules, set Name to the
	// registered module name. This is the recommended way to configure a Wasm
	// extension.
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
	// Deprecated: Register the module in EnvoyProxy.spec.wasmModules and
	// reference it by wasm[].name instead. This field will be removed in a
	// future release.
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
	// +optional
	// +kubebuilder:default=false
	FailOpen *bool `json:"failOpen,omitempty"`

	// Priority defines the location of the Wasm extension in the HTTP filter chain.
	// If not specified, the Wasm extension will be inserted before the router filter.
	// Priority *uint32 `json:"priority,omitempty"`

	// Env configures the environment for the Wasm extension
	// +optional
	Env *WasmEnv `json:"env,omitempty"`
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
// +kubebuilder:validation:Enum=Local;HTTP;Image
type WasmModuleSourceType string

const (
	// LocalWasmModuleSourceType loads the module from the Envoy proxy local filesystem.
	LocalWasmModuleSourceType WasmModuleSourceType = "Local"

	// HTTPWasmModuleSourceType fetches the module from an HTTP URL.
	HTTPWasmModuleSourceType WasmModuleSourceType = "HTTP"

	// ImageWasmModuleSourceType fetches the module from an OCI image.
	ImageWasmModuleSourceType WasmModuleSourceType = "Image"
)

// WasmModuleSource defines where a registered Wasm module is loaded from.
// +union
//
// +kubebuilder:validation:XValidation:rule="self.type != 'Local' || has(self.local)",message="If type is Local, local field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'Local' || !has(self.local)",message="If type is not Local, local field must not be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'HTTP' ? has(self.http) : !has(self.http)",message="If type is HTTP, http field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type == 'Image' ? has(self.image) : !has(self.image)",message="If type is Image, image field needs to be set."
// +kubebuilder:validation:XValidation:rule="self.type != 'Local' || !has(self.pullPolicy)",message="pullPolicy is only supported for HTTP and Image sources."
type WasmModuleSource struct {
	// Type is the type of the source of the Wasm module.
	// Valid values are "Local", "HTTP" and "Image". Defaults to Local.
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

	// HTTP is the HTTP URL containing the Wasm module.
	// The module is fetched by Envoy Gateway and served to the Envoy proxy,
	// so the HTTP server must be accessible from Envoy Gateway.
	//
	// +optional
	HTTP *HTTPWasmCodeSource `json:"http,omitempty"`

	// Image is the OCI image containing the Wasm module.
	// The module is fetched by Envoy Gateway and served to the Envoy proxy,
	// so the image must be accessible from Envoy Gateway.
	//
	// +optional
	Image *ImageWasmCodeSource `json:"image,omitempty"`

	// PullPolicy is the policy to use when pulling the Wasm module from an HTTP or
	// Image source. It is not allowed for Local, and has no effect when sha256 is set.
	//
	// Defaults to IfNotPresent, or to Always for OCI images whose tag is latest.
	//
	// Note: Always does not pull the module every time an Envoy proxy requests it.
	// Envoy Gateway pulls it again only when the EnvoyProxy resource, or the
	// EnvoyGateway configuration, that registers it changes.
	//
	// +optional
	PullPolicy *ImagePullPolicy `json:"pullPolicy,omitempty"`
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
	// reference modules by this name in wasm[].name.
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
	// +kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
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
	// +kubebuilder:validation:Pattern=`^[a-f0-9]{64}$`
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
