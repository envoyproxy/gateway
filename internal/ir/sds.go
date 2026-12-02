// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ir

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// SDSDescriptor is a generated SDS-wrapper JSON file Envoy Gateway mounts into the Envoy Proxy
// pod so Envoy can locate the cert material used to secure its connection to an external SDS
// server.
// +k8s:deepcopy-gen=true
type SDSDescriptor struct {
	// Filename is the name this descriptor is stored under in the proxy's SDS ConfigMap, and the
	// path segment it's mounted at under /sds.
	Filename string `json:"filename" yaml:"filename"`
	// Content is the descriptor's JSON content.
	Content string `json:"content" yaml:"content"`
}

// SDSClusterNameFromURL derives the Envoy cluster name Envoy Gateway uses for the SDS server at
// url. The same url always yields the same cluster name, so multiple SDS references sharing a
// server collapse onto a single cluster.
func SDSClusterNameFromURL(url string) string {
	address := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(url, "unix://"), "http://"), "https://")

	// An http and an https reference to the same host:port are different Envoy clusters (one
	// plaintext, one secured with TLS), so the scheme must stay part of the hashed identity for
	// network-reachable SDS servers to avoid colliding. A Unix domain socket address has no such
	// ambiguity, so its hash input stays just the socket path.
	hashInput := address
	if scheme, _, found := strings.Cut(url, "://"); found && scheme != "unix" {
		hashInput = url
	}
	hash := sha256.Sum256([]byte(hashInput))
	const maxReadablePrefixLength = 48

	hashSuffix := hex.EncodeToString(hash[:16])
	readablePrefix := strings.Trim(strings.ReplaceAll(address, "/", "_"), "_")
	for len(readablePrefix) > maxReadablePrefixLength {
		_, size := utf8.DecodeLastRuneInString(readablePrefix)
		readablePrefix = readablePrefix[:len(readablePrefix)-size]
	}
	if readablePrefix != "" {
		return fmt.Sprintf("sds_%s_%s", readablePrefix, hashSuffix)
	}
	return fmt.Sprintf("sds_%s", hashSuffix)
}

// SDSTLSSettingsEqual reports whether two SDS references agree on the TLS settings used to
// secure the connection to their (shared) SDS server. Two SDS Secrets can legitimately share a
// URL with different secretNames (e.g. a client cert and a CA cert served by the same external
// SDS server), but since they collapse onto a single Envoy cluster, they must agree on how that
// cluster's connection is secured.
func SDSTLSSettingsEqual(a, b *SDSTLSSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.CertificatePath == b.CertificatePath &&
		a.PrivateKeyPath == b.PrivateKeyPath &&
		a.CACertificatePath == b.CACertificatePath &&
		a.SNI == b.SNI &&
		slices.Equal(a.SubjectAltNames, b.SubjectAltNames)
}

// CollectSDSReferences scans xds for every SDS reference used to secure listener or backend
// TLS, and returns the set of distinct SDS servers referenced, keyed by GetURL(). Two SDS
// references sharing a URL collapse onto a single Envoy cluster, so it is an error for them to
// disagree on TLS settings for that connection.
func CollectSDSReferences(xds *Xds) (map[string]*SDSConfig, error) {
	sdsConfigs := make(map[string]*SDSConfig)

	collectSDS := func(sds *SDSConfig) error {
		if sds == nil || sds.GetURL() == "" {
			return nil
		}
		url := sds.GetURL()
		if existing, ok := sdsConfigs[url]; ok && !SDSTLSSettingsEqual(existing.TLS, sds.TLS) {
			return fmt.Errorf("SDS references for %q have conflicting tlsSettings", url)
		}
		sdsConfigs[url] = sds
		return nil
	}

	collectSDSFromDestinations := func(dest []*DestinationSetting) error {
		for _, d := range dest {
			if d.TLS == nil {
				continue
			}
			if caCert := d.TLS.CACertificate; caCert != nil {
				if err := collectSDS(caCert.SDS); err != nil {
					return err
				}
			}
			for _, cert := range d.TLS.ClientCertificates {
				if err := collectSDS(cert.SDS); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, bc := range xds.BackendClusters {
		if err := collectSDSFromDestinations([]*DestinationSetting{bc.Setting}); err != nil {
			return nil, err
		}
	}
	for _, backend := range xds.ExtensionBackends {
		if err := collectSDSFromDestinations(backend.Settings); err != nil {
			return nil, err
		}
	}

	for _, httpListener := range xds.HTTP {
		if httpListener.TLS != nil {
			for _, cert := range httpListener.TLS.Certificates {
				if err := collectSDS(cert.SDS); err != nil {
					return nil, err
				}
			}
		}

		for _, route := range httpListener.Routes {
			if route.Destination != nil {
				if err := collectSDSFromDestinations(route.Destination.Settings); err != nil {
					return nil, err
				}
			}
			for _, mirror := range route.Mirrors {
				if mirror.Destination != nil {
					if err := collectSDSFromDestinations(mirror.Destination.Settings); err != nil {
						return nil, err
					}
				}
			}
		}
	}

	for _, tcpListener := range xds.TCP {
		for _, route := range tcpListener.Routes {
			if route.TLS != nil && route.TLS.Terminate != nil {
				for _, cert := range route.TLS.Terminate.Certificates {
					if err := collectSDS(cert.SDS); err != nil {
						return nil, err
					}
				}
			}

			if route.Destination != nil {
				if err := collectSDSFromDestinations(route.Destination.Settings); err != nil {
					return nil, err
				}
			}
		}
	}

	return sdsConfigs, nil
}
