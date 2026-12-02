// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/ir"
)

func sdsCertificate(secretName string, tls *ir.SDSTLSSettings) ir.TLSCertificate {
	return ir.TLSCertificate{
		Name: secretName,
		SDS: &ir.SDSConfig{
			SecretName: secretName,
			Scheme:     "https",
			Address:    "external-sds.example.com:8234",
			TLS:        tls,
		},
	}
}

func TestProcessExternalSDSDescriptorsPopulatesDescriptors(t *testing.T) {
	translator := &Translator{}
	tls := &ir.SDSTLSSettings{
		CertificatePath:   "/certs/sds/tls.crt",
		PrivateKeyPath:    "/certs/sds/tls.key",
		CACertificatePath: "/certs/sds-ca/ca.crt",
	}
	xdsIR := resource.XdsIRMap{
		"gateway-1": &ir.Xds{
			HTTP: []*ir.HTTPListener{{
				TLS: &ir.TLSConfig{
					Certificates: []ir.TLSCertificate{sdsCertificate("default", tls)},
				},
			}},
		},
	}
	infraIR := resource.InfraIRMap{"gateway-1": ir.NewInfra()}

	err := translator.processExternalSDSDescriptors(xdsIR, infraIR)

	require.NoError(t, err)
	descriptors := infraIR["gateway-1"].Proxy.ExternalSDSDescriptors
	require.Len(t, descriptors, 2)

	clusterName := ir.SDSClusterNameFromURL("https://external-sds.example.com:8234")
	filenames := []string{descriptors[0].Filename, descriptors[1].Filename}
	require.ElementsMatch(t, []string{clusterName + "-ca.json", clusterName + "-cert.json"}, filenames)
}

func TestProcessExternalSDSDescriptorsLeavesGatewayWithoutSDSUntouched(t *testing.T) {
	translator := &Translator{}
	tls := &ir.SDSTLSSettings{
		CertificatePath:   "/certs/sds/tls.crt",
		PrivateKeyPath:    "/certs/sds/tls.key",
		CACertificatePath: "/certs/sds-ca/ca.crt",
	}
	xdsIR := resource.XdsIRMap{
		"gateway-with-sds": &ir.Xds{
			HTTP: []*ir.HTTPListener{{
				TLS: &ir.TLSConfig{
					Certificates: []ir.TLSCertificate{sdsCertificate("default", tls)},
				},
			}},
		},
		"gateway-without-sds": &ir.Xds{
			HTTP: []*ir.HTTPListener{{}},
		},
	}
	infraIR := resource.InfraIRMap{
		"gateway-with-sds":    ir.NewInfra(),
		"gateway-without-sds": ir.NewInfra(),
	}

	err := translator.processExternalSDSDescriptors(xdsIR, infraIR)

	require.NoError(t, err)
	require.NotEmpty(t, infraIR["gateway-with-sds"].Proxy.ExternalSDSDescriptors)
	require.Empty(t, infraIR["gateway-without-sds"].Proxy.ExternalSDSDescriptors)
}

func TestProcessExternalSDSDescriptorsDedupesSharedURLAcrossSecrets(t *testing.T) {
	translator := &Translator{}
	tls := &ir.SDSTLSSettings{
		CertificatePath:   "/certs/sds/tls.crt",
		PrivateKeyPath:    "/certs/sds/tls.key",
		CACertificatePath: "/certs/sds-ca/ca.crt",
	}
	xdsIR := resource.XdsIRMap{
		"gateway-1": &ir.Xds{
			HTTP: []*ir.HTTPListener{{
				TLS: &ir.TLSConfig{
					Certificates: []ir.TLSCertificate{
						sdsCertificate("default", tls),
						sdsCertificate("ROOTCA", tls),
					},
				},
			}},
		},
	}
	infraIR := resource.InfraIRMap{"gateway-1": ir.NewInfra()}

	err := translator.processExternalSDSDescriptors(xdsIR, infraIR)

	require.NoError(t, err)
	descriptors := infraIR["gateway-1"].Proxy.ExternalSDSDescriptors
	require.Len(t, descriptors, 2)
}
