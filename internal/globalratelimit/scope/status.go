// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package scope

import gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

// The Gateway condition and reasons produced by Redis credential validation.
// #nosec G101 -- condition names, not credentials
const (
	ConditionRateLimitCredentialsValid gwapiv1.GatewayConditionType   = "RateLimitCredentialsValid"
	ReasonValidCredentials             gwapiv1.GatewayConditionReason = "ValidCredentials"
	ReasonInvalidCredentials           gwapiv1.GatewayConditionReason = "InvalidCredentials"
)

// Annotations set on the pod template of a dedicated RLS.
const (
	// AnnotationRedisURLVersion and AnnotationRedisTLSVersion hold the version of each Redis
	// credential applied to the pod template.
	AnnotationRedisURLVersion = "gateway.envoyproxy.io/ratelimit-redis-url-version"
	AnnotationRedisTLSVersion = "gateway.envoyproxy.io/ratelimit-redis-tls-version"
	// AnnotationCertificateVersion holds a hash of the certificates in the RLS certificate Secret.
	AnnotationCertificateVersion = "gateway.envoyproxy.io/ratelimit-certificate-version"
)
