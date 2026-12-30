// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package v1alpha1

import (
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
)

const BasicAuthUsersSecretKey = ".htpasswd"

// BasicAuth defines the configuration for 	the HTTP Basic Authentication.
type BasicAuth struct {
	// The Kubernetes secret which contains the username-password pairs in
	// htpasswd format, used to verify user credentials in the "Authorization"
	// header.
	//
	// This is an Opaque secret. The username-password pairs should be stored in
	// the key ".htpasswd". As the key name indicates, the value needs to be the
	// htpasswd format, for example: "user1:{SHA}hashed_user1_password".
	// Right now, only SHA hash algorithm is supported.
	// Reference to https://httpd.apache.org/docs/2.4/programs/htpasswd.html
	// for more details.
	Users gwapiv1.SecretObjectReference `json:"users"`

	// This field specifies the header name to forward a successfully authenticated user to
	// the backend. The header will be added to the request with the username as the value.
	//
	// If it is not specified, the username will not be forwarded.
	//
	// +optional
	ForwardUsernameHeader *string `json:"forwardUsernameHeader,omitempty"`

	// Realm sets the value of the WWW-Authenticate realm field returned in 401 responses.
	// Browsers cache Basic Auth credentials per (origin, realm) per RFC 7617, so setting
	// a fixed realm allows credential reuse across different paths of the same protected route.
	// If unset, Envoy defaults the realm to the full request URI.
	// If set, the realm must not be empty or whitespace only, and must not contain
	// C0, DEL, or C1 control characters.
	//
	// +optional
	// +kubebuilder:validation:XValidation:rule="self.trim() != ''",message="basicAuth.realm must not be empty or whitespace only"
	// +kubebuilder:validation:XValidation:rule="!self.matches(r'[\\x00-\\x1f\\x7f-\\x9f]')",message="basicAuth.realm must not contain control characters"
	Realm *string `json:"realm,omitempty"`
}
