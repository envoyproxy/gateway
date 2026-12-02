// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"fmt"
	"slices"

	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/infrastructure/common"
	"github.com/envoyproxy/gateway/internal/ir"
)

// processExternalSDSDescriptors scans every Gateway's xDS IR for distinct external SDS servers
// referenced with tlsSettings, and generates the SDS-wrapper descriptor files Envoy Gateway
// must mount into that Gateway's Envoy Proxy pod so Envoy can locate the cert material
// referenced by tlsSettings.CertificatePath/PrivateKeyPath/CACertificatePath. A no-op for any
// Gateway with no such references, which is the common case.
func (t *Translator) processExternalSDSDescriptors(xdsIR resource.XdsIRMap, infraIR resource.InfraIRMap) error {
	for key, xds := range xdsIR {
		sdsConfigs, err := ir.CollectSDSReferences(xds)
		if err != nil {
			return err
		}
		if len(sdsConfigs) == 0 {
			continue
		}

		urls := make([]string, 0, len(sdsConfigs))
		for url := range sdsConfigs {
			urls = append(urls, url)
		}
		slices.Sort(urls)

		var descriptors []ir.SDSDescriptor
		for _, url := range urls {
			sds := sdsConfigs[url]
			if sds.TLS == nil {
				continue
			}
			clusterName := ir.SDSClusterNameFromURL(url)
			if sds.TLS.CACertificatePath != "" {
				descriptors = append(descriptors, ir.SDSDescriptor{
					Filename: fmt.Sprintf("%s-ca.json", clusterName),
					Content:  common.GetSdsExternalCAConfigMapData(clusterName+"/ca", sds.TLS.CACertificatePath),
				})
			}
			if sds.TLS.CertificatePath != "" {
				descriptors = append(descriptors, ir.SDSDescriptor{
					Filename: fmt.Sprintf("%s-cert.json", clusterName),
					Content:  common.GetSdsExternalCertConfigMapData(clusterName+"/cert", sds.TLS.CertificatePath, sds.TLS.PrivateKeyPath),
				})
			}
		}
		if len(descriptors) == 0 {
			continue
		}

		if infra, ok := infraIR[key]; ok && infra.Proxy != nil {
			infra.Proxy.ExternalSDSDescriptors = descriptors
		}
	}
	return nil
}
