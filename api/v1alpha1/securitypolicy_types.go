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
	// KindSecurityPolicy is the name of the SecurityPolicy kind.
	KindSecurityPolicy = "SecurityPolicy"
)

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
// +kubebuilder:object:root=true
// +kubebuilder:resource:categories=envoy-gateway,shortName=sp
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// SecurityPolicy allows the user to configure various security settings for a
// Gateway.
type SecurityPolicy struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Spec defines the desired state of SecurityPolicy.
	Spec SecurityPolicySpec `json:"spec"`

	// Status defines the current status of SecurityPolicy.
	Status gwapiv1.PolicyStatus `json:"status,omitempty"`
}

// SecurityPolicySpec defines the desired state of SecurityPolicy.
//
// NOTE: SecurityPolicy can target Gateway, ListenerSet, HTTPRoute, GRPCRoute, TCPRoute,
// TLSRoute, and UDPRoute.
// When a SecurityPolicy targets a TCPRoute, TLSRoute, or UDPRoute, only Connection.Authorization or
// UDP.Authorization applies. Using Authorization for TCPRoute, TLSRoute, or UDPRoute targets is
// deprecated and will be removed in a future release; until then it still applies when
// the matching Connection.Authorization or UDP.Authorization is not set. Other authentication/
// authorization features such as JWT, API Key, Basic Auth, OIDC, External Authorization,
// or GeoIP based authorization are not applicable to TCPRoute, TLSRoute, or UDPRoute targets.
//
// +kubebuilder:validation:XValidation:rule="(has(self.targetRef) && !has(self.targetRefs)) || (!has(self.targetRef) && has(self.targetRefs)) || (has(self.targetSelectors) && self.targetSelectors.size() > 0) ", message="either targetRef or targetRefs must be used"
// +kubebuilder:validation:XValidation:rule="has(self.targetRef) ? self.targetRef.group == 'gateway.networking.k8s.io' : true", message="this policy can only have a targetRef.group of gateway.networking.k8s.io"
// +kubebuilder:validation:XValidation:rule="has(self.targetRef) ? self.targetRef.kind in ['Gateway', 'ListenerSet', 'HTTPRoute', 'GRPCRoute', 'TCPRoute', 'TLSRoute', 'UDPRoute'] : true", message="this policy can only have a targetRef.kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/TLSRoute/UDPRoute"
// +kubebuilder:validation:XValidation:rule="has(self.targetRefs) ? self.targetRefs.all(ref, ref.group == 'gateway.networking.k8s.io') : true ", message="this policy can only have a targetRefs[*].group of gateway.networking.k8s.io"
// +kubebuilder:validation:XValidation:rule="has(self.targetRefs) ? self.targetRefs.all(ref, ref.kind in ['Gateway', 'ListenerSet', 'HTTPRoute', 'GRPCRoute', 'TCPRoute', 'TLSRoute', 'UDPRoute']) : true ", message="this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/TLSRoute/UDPRoute"
// +kubebuilder:validation:XValidation:rule="!has(self.mergeType) || ((!has(self.targetRef) || self.targetRef.kind in ['HTTPRoute', 'GRPCRoute', 'TCPRoute', 'TLSRoute', 'UDPRoute']) && (!has(self.targetRefs) || self.targetRefs.all(ref, ref.kind in ['HTTPRoute', 'GRPCRoute', 'TCPRoute', 'TLSRoute', 'UDPRoute'])) && (!has(self.targetSelectors) || self.targetSelectors.all(sel, sel.kind in ['HTTPRoute', 'GRPCRoute', 'TCPRoute', 'TLSRoute', 'UDPRoute'])))", message="mergeType can only be used with xRoute targets"
// +kubebuilder:validation:XValidation:rule="has(self.targetRef) ? !(self.targetRef.kind in ['TCPRoute', 'TLSRoute'] && has(self.targetRef.sectionName)) : true", message="sectionName is not supported for TCPRoute/TLSRoute targets"
// +kubebuilder:validation:XValidation:rule="has(self.targetRefs) ? self.targetRefs.all(ref, !(ref.kind in ['TCPRoute', 'TLSRoute'] && has(ref.sectionName))) : true", message="sectionName is not supported for TCPRoute/TLSRoute targets"
// +kubebuilder:validation:XValidation:rule="!has(self.connection) || ((!has(self.targetRef) || !(self.targetRef.kind in ['HTTPRoute', 'GRPCRoute'])) && (!has(self.targetRefs) || self.targetRefs.all(ref, !(ref.kind in ['HTTPRoute', 'GRPCRoute']))) && (!has(self.targetSelectors) || self.targetSelectors.all(sel, !(sel.kind in ['HTTPRoute', 'GRPCRoute']))))", message="connection cannot be used with HTTPRoute or GRPCRoute targets"
// +kubebuilder:validation:XValidation:rule="(!has(self.mergeType) && has(self.authorization) && has(self.authorization.rules) && self.authorization.rules.exists(r, has(r.principal) ? has(r.principal.jwt) : false)) ? has(self.jwt) : true", message="if authorization.rules.principal.jwt is used, jwt must be defined, unless mergeType is set and the jwt providers are inherited from the parent policy"
// +kubebuilder:validation:XValidation:rule="(has(self.authentication) && has(self.authentication.anyOf) && !has(self.mergeType)) ? ((!('JWT' in self.authentication.anyOf) || has(self.jwt)) && (!('BasicAuth' in self.authentication.anyOf) || has(self.basicAuth))) : true", message="every method in authentication.anyOf must be configured, unless mergeType is set and it is inherited from the parent policy"
// +kubebuilder:validation:XValidation:rule="(has(self.authentication) && has(self.authentication.anyOf) && has(self.oidc)) ? ((!has(self.oidc.forwardAccessToken) || !self.oidc.forwardAccessToken) && (!has(self.oidc.passThroughAuthHeader) || !self.oidc.passThroughAuthHeader)) : true", message="authentication.anyOf does not support oidc.forwardAccessToken or oidc.passThroughAuthHeader"
// +kubebuilder:validation:XValidation:rule="(has(self.authentication) && has(self.authentication.anyOf) && has(self.oidc) && has(self.oidc.forwardIDToken)) ? self.oidc.forwardIDToken.header.lowerAscii() != 'authorization' : true", message="authentication.anyOf does not support oidc.forwardIDToken on the Authorization header"
// +kubebuilder:validation:XValidation:rule="(has(self.authentication) && has(self.authentication.anyOf) && has(self.extAuth)) ? (!has(self.extAuth.recomputeRoute) || !self.extAuth.recomputeRoute) : true", message="authentication.anyOf does not support extAuth.recomputeRoute"
// +kubebuilder:validation:XValidation:rule="(has(self.authentication) && has(self.authentication.anyOf) && 'JWT' in self.authentication.anyOf && has(self.jwt)) ? ((!has(self.jwt.failOpen) || !self.jwt.failOpen) && self.jwt.providers.all(p, !has(p.recomputeRoute) || !p.recomputeRoute)) : true", message="authentication.anyOf with JWT does not support jwt.failOpen or recomputeRoute on JWT providers"
// +kubebuilder:validation:XValidation:rule="(has(self.authentication) && has(self.authentication.anyOf) && 'JWT' in self.authentication.anyOf && has(self.jwt)) ? self.jwt.providers.all(p, !p.name.endsWith('/authentication-any')) : true", message="authentication.anyOf with JWT reserves JWT provider names ending in /authentication-any"
// +kubebuilder:validation:XValidation:rule="(has(self.authentication) && has(self.authentication.anyOf) && 'BasicAuth' in self.authentication.anyOf && has(self.basicAuth)) ? !has(self.basicAuth.forwardUsernameHeader) : true", message="authentication.anyOf with BasicAuth does not support basicAuth.forwardUsernameHeader"
type SecurityPolicySpec struct {
	PolicyTargetReferences `json:",inline"`

	// MergeType determines how this configuration is merged with existing SecurityPolicy
	// configurations targeting a parent resource. When set, this configuration will be merged
	// into the closest parent SecurityPolicy in the route's attachment hierarchy (for
	// example, one targeting a Gateway, Gateway listener, ListenerSet, or ListenerSet
	// listener).
	// Currently, this field can only be set when targeting xRoute resources.
	// If unset, no merging occurs, and only the most specific configuration takes effect.
	//
	// +kubebuilder:validation:XValidation:rule="self != 'Replace'",message="Replace is not a valid MergeType for SecurityPolicy"
	// +optional
	MergeType *MergeType `json:"mergeType,omitempty"`

	// Authentication defines how the configured authentication methods combine.
	//
	// +optional
	Authentication *Authentication `json:"authentication,omitempty"`

	// APIKeyAuth defines the configuration for the API Key Authentication.
	//
	// +optional
	APIKeyAuth *APIKeyAuth `json:"apiKeyAuth,omitempty"`

	// CORS defines the configuration for Cross-Origin Resource Sharing (CORS).
	//
	// +optional
	CORS *CORS `json:"cors,omitempty"`

	// CSRF defines the configuration for Cross-Site Request Forgery (CSRF) protection.
	// When enabled, the CSRF filter checks that the Origin header matches the destination
	// or one of the additional allowed origins on mutating requests (POST, PUT, DELETE, PATCH).
	//
	// +optional
	CSRF *CSRF `json:"csrf,omitempty"`

	// BasicAuth defines the configuration for the HTTP Basic Authentication.
	//
	// +optional
	BasicAuth *BasicAuth `json:"basicAuth,omitempty"`

	// JWT defines the configuration for JSON Web Token (JWT) authentication.
	//
	// +optional
	JWT *JWT `json:"jwt,omitempty"`

	// OIDC defines the configuration for the OpenID Connect (OIDC) authentication.
	//
	// +optional
	OIDC *OIDC `json:"oidc,omitempty"`

	// ExtAuth defines the configuration for External Authorization.
	//
	// +optional
	ExtAuth *ExtAuth `json:"extAuth,omitempty"`

	// Authorization defines the authorization configuration for HTTP traffic:
	// HTTP, HTTPS and GRPC listeners, HTTPRoute and GRPCRoute.
	//
	// Using Authorization for TCP and UDP traffic is deprecated and will be removed
	// in a future release: use Connection.Authorization and UDP.Authorization instead. Until
	// they are set, Authorization still applies to TCP, TLS and UDP listeners and to
	// TCPRoute, TLSRoute and UDPRoute targets, as it did before.
	//
	// +optional
	Authorization *Authorization `json:"authorization,omitempty"`

	// Connection defines security settings checked at the connection level:
	// TCP, TLS, HTTP and HTTPS listeners, TCPRoute and TLSRoute. It cannot be used
	// with HTTPRoute or GRPCRoute targets, and is ignored for UDP listeners and
	// UDPRoute. On HTTP and HTTPS listeners, it checks each connection, and
	// Authorization then checks each request on an allowed connection.
	//
	// +optional
	// +notImplementedHide
	Connection *ConnectionSecuritySettings `json:"connection,omitempty"`

	// UDP defines the security configuration for UDP traffic:
	// UDP listeners and UDPRoute. It is ignored for other targets.
	//
	// +optional
	// +notImplementedHide
	UDP *UDPSecuritySettings `json:"udp,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
// +kubebuilder:object:root=true

// SecurityPolicyList contains a list of SecurityPolicy resources.
type SecurityPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []SecurityPolicy `json:"items"`
}

func init() {
	localSchemeBuilder.Register(&SecurityPolicy{}, &SecurityPolicyList{})
}

// Authentication defines how the configured authentication methods combine.
type Authentication struct {
	// AnyOf lists authentication methods of which any one is enough to
	// authenticate a request. Every configured method not listed stays required.
	// Without AnyOf, every configured method applies on its own terms, so JWT and
	// BasicAuth are both required unless jwt.optional or jwt.failOpen relaxes JWT.
	//
	// Each listed method lets a request without its credentials through, and a
	// request without credentials for any listed method is rejected. A request
	// presenting invalid credentials for a listed method is rejected.
	// jwt.optional has no effect when JWT is listed. Authorization rules with a
	// jwt principal never match a request authenticated by BasicAuth.
	//
	// AnyOf currently requires both JWT and BasicAuth. It does not support
	// oidc.forwardAccessToken, oidc.passThroughAuthHeader, oidc.forwardIDToken on
	// the Authorization header or on a header a JWT provider reads,
	// extAuth.recomputeRoute, jwt.failOpen, JWT route recomputation or
	// basicAuth.forwardUsernameHeader. A JWT header extractor on the
	// Authorization header must use the valuePrefix "Bearer ", and JWT provider
	// names ending in /authentication-any are reserved.
	//
	// +listType=set
	// +kubebuilder:validation:MinItems=2
	// +kubebuilder:validation:MaxItems=2
	// +optional
	AnyOf []AuthenticationMethod `json:"anyOf,omitempty"`
}

// AuthenticationMethod names an authentication method of a SecurityPolicy.
//
// +kubebuilder:validation:Enum=JWT;BasicAuth
type AuthenticationMethod string

const (
	// AuthenticationMethodJWT is the jwt authentication method.
	AuthenticationMethodJWT AuthenticationMethod = "JWT"
	// AuthenticationMethodBasicAuth is the basicAuth authentication method.
	AuthenticationMethodBasicAuth AuthenticationMethod = "BasicAuth"
)
