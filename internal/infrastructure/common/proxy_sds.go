// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package common

import "fmt"

// xDS certificate rotation is supported by using SDS path-based resource files.

const (
	SdsCAFilename   = "xds-trusted-ca.json"
	SdsCertFilename = "xds-certificate.json"
)

func GetSdsCAConfigMapData(ca string) string {
	return fmt.Sprintf(`{"resources":[{"@type":"type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret",`+
		`"name":"xds_trusted_ca","validation_context":{"trusted_ca":{"filename":"%s"},`+
		`"match_typed_subject_alt_names":[{"san_type":"DNS","matcher":{"exact":"envoy-gateway"}}]}}]}`, ca)
}

func GetSdsCertConfigMapData(tlsCert, tlsKey string) string {
	return fmt.Sprintf(`{"resources":[{"@type":"type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret",`+
		`"name":"xds_certificate","tls_certificate":{"certificate_chain":{"filename":"%s"},`+
		`"private_key":{"filename":"%s"}}}]}`, tlsCert, tlsKey)
}

// GetSdsExternalCAConfigMapData returns the SDS-wrapper JSON descriptor Envoy requires to load
// a CA bundle used to secure its own connection to an external SDS server. Unlike
// GetSdsCAConfigMapData, no SAN matcher is embedded here: SAN verification for the external SDS
// server's certificate is already expressed inline via the UpstreamTlsContext's
// DefaultValidationContext, which Envoy merges with this SDS-sourced trusted_ca under
// CombinedCertificateValidationContext.
func GetSdsExternalCAConfigMapData(name, caCertificatePath string) string {
	return fmt.Sprintf(`{"resources":[{"@type":"type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret",`+
		`"name":"%s","validation_context":{"trusted_ca":{"filename":"%s"}}}]}`, name, caCertificatePath)
}

// GetSdsExternalCertConfigMapData returns the SDS-wrapper JSON descriptor Envoy requires to load
// the client certificate/key Envoy presents to an external SDS server.
func GetSdsExternalCertConfigMapData(name, certificatePath, privateKeyPath string) string {
	return fmt.Sprintf(`{"resources":[{"@type":"type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret",`+
		`"name":"%s","tls_certificate":{"certificate_chain":{"filename":"%s"},`+
		`"private_key":{"filename":"%s"}}}]}`, name, certificatePath, privateKeyPath)
}
