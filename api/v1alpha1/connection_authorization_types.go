// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

// ConnectionSecuritySettings defines security settings checked at the connection level.
type ConnectionSecuritySettings struct {
	// Authorization defines the authorization configuration for connections.
	// On TCP and TLS listeners and routes, it replaces the policy's top-level
	// Authorization when set. On HTTP and HTTPS listeners, it runs in addition to it.
	//
	// +optional
	Authorization *ConnectionAuthorization `json:"authorization,omitempty"`
}

// ConnectionAuthorization defines the authorization configuration for connections.
//
// Note: if neither `Rules` nor `DefaultAction` is specified, the default action is to deny all connections.
type ConnectionAuthorization struct {
	// Rules defines a list of authorization rules.
	// These rules are evaluated in order, the first matching rule will be applied,
	// and the rest will be skipped.
	//
	// +optional
	Rules []ConnectionAuthorizationRule `json:"rules,omitempty"`

	// DefaultAction defines the default action to be taken if no rules match.
	// If not specified, the default action is Deny.
	//
	// +optional
	DefaultAction *AuthorizationAction `json:"defaultAction,omitempty"`
}

// ConnectionAuthorizationRule defines a single authorization rule for connections.
type ConnectionAuthorizationRule struct {
	// Name is a user-friendly name for the rule.
	// If not specified, Envoy Gateway will generate a unique name for the rule.
	//
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name *string `json:"name,omitempty"`

	// Action defines the action to be taken if the rule matches.
	Action AuthorizationAction `json:"action"`

	// Principal specifies the client identity of a connection.
	Principal ConnectionPrincipal `json:"principal"`
}

// ConnectionPrincipal specifies the client identity of a connection.
// If there are multiple principal types, all principals must match for the rule to match.
//
// +kubebuilder:validation:XValidation:rule="has(self.clientCIDRs)",message="clientCIDRs must be specified"
type ConnectionPrincipal struct {
	// ClientCIDRs are the IP CIDR ranges of the client.
	// Valid examples are "192.168.1.0/24" or "2001:db8::/64"
	//
	// If multiple CIDR ranges are specified, one of the CIDR ranges must match
	// the client IP for the rule to match.
	//
	// The client IP is the peer address of the TCP connection, or the address
	// carried by the PROXY protocol when it is enabled on the listener with
	// `ClientTrafficPolicy`.
	//
	// +optional
	// +kubebuilder:validation:MinItems=1
	ClientCIDRs []CIDR `json:"clientCIDRs,omitempty"`
}
