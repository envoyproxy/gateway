// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpoint "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	protobuf "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

const defaultConnectionTimeout = 10 * time.Second

func sdsClusterNameFromURL(url string) string {
	address := strings.TrimPrefix(strings.TrimPrefix(url, "unix://"), "sds://")
	hash := sha256.Sum256([]byte(address))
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

func sdsSecretConfig(secretName, clusterName string) *tlsv3.SdsSecretConfig {
	return &tlsv3.SdsSecretConfig{
		Name: secretName,
		SdsConfig: &corev3.ConfigSource{
			ConfigSourceSpecifier: &corev3.ConfigSource_ApiConfigSource{
				ApiConfigSource: &corev3.ApiConfigSource{
					ApiType: corev3.ApiConfigSource_GRPC,
					GrpcServices: []*corev3.GrpcService{
						{
							TargetSpecifier: &corev3.GrpcService_EnvoyGrpc_{
								EnvoyGrpc: &corev3.GrpcService_EnvoyGrpc{
									ClusterName: clusterName,
								},
							},
						},
					},
				},
			},
		},
	}
}

// buildSDSCluster builds the Envoy cluster Envoy Gateway owns to reach the SDS server
// described by sds: a Unix domain socket in the same pod, or an external server reachable
// over the network, optionally secured with an upstream TLS transport socket.
func buildSDSCluster(sds *ir.SDSConfig) (*cluster.Cluster, error) {
	clusterName := sdsClusterNameFromURL(sds.GetURL())

	discoveryType := cluster.Cluster_STATIC
	var address *corev3.Address
	// addressSNI is the default TLS SNI/SAN hostname derived from sds.Address. It's only
	// meaningful for a DNS hostname; an IP literal isn't a valid SNI value, so addressSNI stays
	// empty and SNI/SAN verification is skipped unless tlsSettings.SNI overrides it explicitly.
	var addressSNI string
	if sds.Scheme == "unix" {
		address = &corev3.Address{
			Address: &corev3.Address_Pipe{
				Pipe: &corev3.Pipe{Path: sds.Address},
			},
		}
	} else {
		host, portStr, err := net.SplitHostPort(sds.Address)
		if err != nil {
			return nil, fmt.Errorf("invalid external SDS server address %q: %w", sds.Address, err)
		}
		port, err := strconv.ParseUint(portStr, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid external SDS server port %q: %w", portStr, err)
		}
		if net.ParseIP(host) == nil {
			discoveryType = cluster.Cluster_STRICT_DNS
			addressSNI = host
		}
		address = &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Address: host,
					PortSpecifier: &corev3.SocketAddress_PortValue{
						PortValue: uint32(port),
					},
				},
			},
		}
	}

	c := &cluster.Cluster{
		Name: clusterName,
		ClusterDiscoveryType: &cluster.Cluster_Type{
			Type: discoveryType,
		},
		LoadAssignment: &endpoint.ClusterLoadAssignment{
			ClusterName: clusterName,
			Endpoints: []*endpoint.LocalityLbEndpoints{
				{
					LbEndpoints: []*endpoint.LbEndpoint{
						{
							HostIdentifier: &endpoint.LbEndpoint_Endpoint{
								Endpoint: &endpoint.Endpoint{
									Address: address,
								},
							},
						},
					},
				},
			},
		},
		ConnectTimeout:       durationpb.New(defaultConnectionTimeout),
		Http2ProtocolOptions: &corev3.Http2ProtocolOptions{},
	}

	if sds.TLS != nil {
		sni := addressSNI
		if sds.TLS.SNI != "" {
			sni = sds.TLS.SNI
		}
		socket, err := buildSDSUpstreamTLSSocket(clusterName, sds.TLS, sni)
		if err != nil {
			return nil, err
		}
		c.TransportSocket = socket
	}

	return c, nil
}

// buildSDSUpstreamTLSSocket builds the transport socket Envoy uses to secure its own
// connection to an external SDS server. The certificate material is always referenced by
// filesystem path, never inlined: Envoy Gateway doesn't read it, and it can't be sourced from
// SDS itself without making the SDS connection depend on the SDS connection.
//
// For the same reason, the cert/key and CA bundle can't be delivered as SDS secrets over Envoy
// Gateway's own ADS channel either: that would make this bootstrapping connection depend on a
// live subscription to Envoy Gateway's control plane for content that's static once written.
// Instead, each is referenced via a PathConfigSource pointing directly at
// tlsSettings.CertificatePath/CACertificatePath: Envoy requires that file to exist at config load
// time, in the shape of an SDS resource (an envoy.extensions.transport_sockets.tls.v3.Secret,
// wrapped exactly like an SDS DiscoveryResponse: {"resources":[{"@type":".../Secret","name":"...
// ","tls_certificate":{...}}]}, or "validation_context" for the CA). Envoy Gateway doesn't write
// this file; whatever provisions tlsSettings.CertificatePath/CACertificatePath is expected to
// provision it in that shape, and Envoy picks up rotations by watching the path for moves.
//
// sni is used as the TLS ClientHello SNI, and, when tlsSettings.SubjectAltNames is empty, as the
// sole name verified against the presented certificate's Subject Alternative Names. Without SAN
// verification, Envoy trusts any certificate signed by the configured CA regardless of which host
// presented it. The caller derives sni from tlsSettings.SNI if set, falling back to the external
// SDS server's hostname; it's empty for a Unix domain socket SDS server or an IP-addressed one
// with no SNI override, neither of which has a hostname to verify.
func buildSDSUpstreamTLSSocket(clusterName string, tlsSettings *ir.SDSTLSSettings, sni string) (*corev3.TransportSocket, error) {
	tlsCtx := &tlsv3.UpstreamTlsContext{
		CommonTlsContext: &tlsv3.CommonTlsContext{},
		Sni:              sni,
	}

	if tlsSettings.CACertificatePath != "" {
		defaultValidationContext := &tlsv3.CertificateValidationContext{}

		subjectAltNames := tlsSettings.SubjectAltNames
		if len(subjectAltNames) == 0 && sni != "" {
			subjectAltNames = []string{sni}
		}
		for _, san := range subjectAltNames {
			sanType := tlsv3.SubjectAltNameMatcher_DNS
			if net.ParseIP(san) != nil {
				sanType = tlsv3.SubjectAltNameMatcher_IP_ADDRESS
			}
			defaultValidationContext.MatchTypedSubjectAltNames = append(defaultValidationContext.MatchTypedSubjectAltNames, &tlsv3.SubjectAltNameMatcher{
				SanType: sanType,
				Matcher: &matcherv3.StringMatcher{
					MatchPattern: &matcherv3.StringMatcher_Exact{Exact: san},
				},
			})
		}

		tlsCtx.CommonTlsContext.ValidationContextType = &tlsv3.CommonTlsContext_CombinedValidationContext{
			CombinedValidationContext: &tlsv3.CommonTlsContext_CombinedCertificateValidationContext{
				DefaultValidationContext: defaultValidationContext,
				ValidationContextSdsSecretConfig: &tlsv3.SdsSecretConfig{
					Name:      clusterName + "/ca",
					SdsConfig: pathConfigSource(tlsSettings.CACertificatePath),
				},
			},
		}
	}

	if tlsSettings.CertificatePath != "" {
		tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs, &tlsv3.SdsSecretConfig{
			Name:      clusterName + "/cert",
			SdsConfig: pathConfigSource(tlsSettings.CertificatePath),
		})
	}

	tlsCtxAny, err := proto.ToAnyWithValidation(tlsCtx)
	if err != nil {
		return nil, err
	}

	return &corev3.TransportSocket{
		Name: wellknown.TransportSocketTLS,
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: tlsCtxAny,
		},
	}, nil
}

// pathConfigSource builds a ConfigSource that reads a static SDS resource from a local file,
// rather than subscribing to it dynamically. Envoy requires the file to exist at config load
// time; it isn't delivered or written by Envoy Gateway.
func pathConfigSource(path string) *corev3.ConfigSource {
	return &corev3.ConfigSource{
		ResourceApiVersion: resourcev3.DefaultAPIVersion,
		ConfigSourceSpecifier: &corev3.ConfigSource_PathConfigSource{
			PathConfigSource: &corev3.PathConfigSource{
				Path: path,
			},
		},
	}
}

// createSDSCluster creates an SDS cluster for the given SDS config.
func createSDSCluster(tCtx *types.ResourceVersionTable, sds *ir.SDSConfig) error {
	c, err := buildSDSCluster(sds)
	if err != nil {
		return err
	}

	if existing := findXdsCluster(tCtx, c.Name); existing != nil {
		if !protobuf.Equal(existing, c) {
			return fmt.Errorf("SDS cluster %q conflicts with an existing cluster", c.Name)
		}
		return nil
	}

	if err := tCtx.AddXdsResource(resourcev3.ClusterType, c); err != nil {
		return err
	}
	return nil
}

// processSDSClusters scans the IR for SDS references and creates clusters for them
func processSDSClusters(tCtx *types.ResourceVersionTable, xdsIR *ir.Xds) error {
	sdsConfigs := make(map[string]*ir.SDSConfig)

	collectSDS := func(sds *ir.SDSConfig) error {
		if sds == nil || sds.GetURL() == "" {
			return nil
		}
		url := sds.GetURL()
		if existing, ok := sdsConfigs[url]; ok && !sdsTLSSettingsEqual(existing.TLS, sds.TLS) {
			return fmt.Errorf("SDS references for %q have conflicting tlsSettings", url)
		}
		sdsConfigs[url] = sds
		return nil
	}

	collectSDSFromDestinations := func(dest []*ir.DestinationSetting) error {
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

	for _, bc := range xdsIR.BackendClusters {
		if err := collectSDSFromDestinations([]*ir.DestinationSetting{bc.Setting}); err != nil {
			return err
		}
	}
	for _, backend := range xdsIR.ExtensionBackends {
		if err := collectSDSFromDestinations(backend.Settings); err != nil {
			return err
		}
	}

	for _, httpListener := range xdsIR.HTTP {
		if httpListener.TLS != nil {
			for _, cert := range httpListener.TLS.Certificates {
				if err := collectSDS(cert.SDS); err != nil {
					return err
				}
			}
		}

		for _, route := range httpListener.Routes {
			if route.Destination != nil {
				if err := collectSDSFromDestinations(route.Destination.Settings); err != nil {
					return err
				}
			}
		}
	}

	for _, tcpListener := range xdsIR.TCP {
		for _, route := range tcpListener.Routes {
			if route.TLS != nil && route.TLS.Terminate != nil {
				for _, cert := range route.TLS.Terminate.Certificates {
					if err := collectSDS(cert.SDS); err != nil {
						return err
					}
				}
			}

			if route.Destination != nil {
				if err := collectSDSFromDestinations(route.Destination.Settings); err != nil {
					return err
				}
			}
		}
	}

	urls := make([]string, 0, len(sdsConfigs))
	for url := range sdsConfigs {
		urls = append(urls, url)
	}
	slices.Sort(urls)

	for _, url := range urls {
		if err := createSDSCluster(tCtx, sdsConfigs[url]); err != nil {
			return err
		}
	}

	return nil
}

// sdsTLSSettingsEqual reports whether two SDS references agree on the TLS settings used to
// secure the connection to their (shared) SDS server. Two SDS Secrets can legitimately share a
// URL with different secretNames (e.g. a client cert and a CA cert served by the same external
// SDS server), but since they collapse onto a single Envoy cluster, they must agree on how that
// cluster's connection is secured.
func sdsTLSSettingsEqual(a, b *ir.SDSTLSSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.CertificatePath == b.CertificatePath &&
		a.PrivateKeyPath == b.PrivateKeyPath &&
		a.CACertificatePath == b.CACertificatePath &&
		a.SNI == b.SNI &&
		slices.Equal(a.SubjectAltNames, b.SubjectAltNames)
}
