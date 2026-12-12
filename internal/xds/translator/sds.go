// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"time"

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

var sdsClusterNameFromURL = ir.SDSClusterNameFromURL

var sdsTLSSettingsEqual = ir.SDSTLSSettingsEqual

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
// over the network, optionally secured with an upstream TLS transport socket. When sds.TLS is
// set, it also returns the SDS Secret resources that must be pushed over Envoy Gateway's own
// ADS channel to deliver that transport socket's cert/key/CA material.
func buildSDSCluster(sds *ir.SDSConfig) (*cluster.Cluster, []*tlsv3.Secret, error) {
	clusterName := sdsClusterNameFromURL(sds.GetURL())

	discoveryType := cluster.Cluster_STATIC
	var address *corev3.Address
	// addressSNI is the default TLS ClientHello SNI derived from sds.Address. It's only
	// meaningful for a DNS hostname; an IP literal isn't a valid SNI value, so addressSNI stays
	// empty for an IP address, falling back to no SNI unless tlsSettings.SNI overrides it
	// explicitly. addressHost is the parsed host regardless of its kind (DNS hostname or IP
	// literal), used only to default the peer identity verified against the certificate's SAN
	// (never as the SNI value) so an IP-addressed SDS server still gets verified against its own
	// IP SAN instead of silently skipping identity verification.
	var addressSNI, addressHost string
	if sds.Scheme == "unix" {
		address = &corev3.Address{
			Address: &corev3.Address_Pipe{
				Pipe: &corev3.Pipe{Path: sds.Address},
			},
		}
	} else {
		host, portStr, err := net.SplitHostPort(sds.Address)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid external SDS server address %q: %w", sds.Address, err)
		}
		port, err := strconv.ParseUint(portStr, 10, 32)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid external SDS server port %q: %w", portStr, err)
		}
		addressHost = host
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

	var secrets []*tlsv3.Secret
	if sds.TLS != nil {
		sni := addressSNI
		defaultSAN := addressHost
		if sds.TLS.SNI != "" {
			sni = sds.TLS.SNI
			defaultSAN = sds.TLS.SNI
		}
		socket, s, err := buildSDSUpstreamTLSSocket(clusterName, sds.TLS, sni, defaultSAN)
		if err != nil {
			return nil, nil, err
		}
		c.TransportSocket = socket
		secrets = s
	}

	return c, secrets, nil
}

// buildSDSUpstreamTLSSocket builds the transport socket Envoy uses to secure its own
// connection to an external SDS server, referencing the cert/key and CA bundle by filesystem
// path, never inlined: Envoy Gateway doesn't read that material itself, and it can't be sourced
// from the SDS server this connection is securing without making the SDS connection depend on
// the SDS connection.
//
// Those filesystem paths (tlsSettings.CertificatePath/PrivateKeyPath/CACertificatePath, the raw
// PEM files the operator mounts into the pod) are delivered to Envoy as SDS Secret resources
// over Envoy Gateway's own ADS channel, the same mechanism used for every other TLS secret this
// translator builds. This doesn't reintroduce the dependency a bootstrap-level secret would
// have (e.g. the proxy's xDS bootstrap certificate, which secures the ADS channel itself and so
// must come from a static file): the SDS cluster being secured here is itself delivered to
// Envoy over that already-established ADS channel, so by the time Envoy needs this secret, the
// channel already exists. Envoy watches a file-sourced SDS secret's parent directory for moves
// to pick up rotations, regardless of whether the secret itself arrived over ADS or a
// PathConfigSource.
//
// sni is used as the TLS ClientHello SNI; it's empty for a Unix domain socket SDS server or an
// IP-addressed one with no SNI override, neither of which has a hostname to present.
//
// defaultSAN, when tlsSettings.SubjectAltNames is empty, is the sole name verified against the
// presented certificate's Subject Alternative Names, so it's never left empty for a network-
// reachable SDS server even when sni is (the IP-addressed case): without SAN verification, Envoy
// trusts any certificate signed by the configured CA regardless of which host presented it,
// letting an on-path attacker impersonate the SDS server with any other certificate from that
// same CA. The caller derives both sni and defaultSAN from tlsSettings.SNI if set; otherwise sni
// falls back to the external SDS server's DNS hostname (empty for an IP literal, which isn't a
// valid SNI value) while defaultSAN falls back to the literal host address, DNS hostname or IP,
// either of which is a valid SAN to verify.
func buildSDSUpstreamTLSSocket(clusterName string, tlsSettings *ir.SDSTLSSettings, sni, defaultSAN string) (*corev3.TransportSocket, []*tlsv3.Secret, error) {
	var secrets []*tlsv3.Secret
	tlsCtx := &tlsv3.UpstreamTlsContext{
		CommonTlsContext: &tlsv3.CommonTlsContext{},
		Sni:              sni,
	}

	if tlsSettings.CACertificatePath != "" {
		caName := clusterName + "/ca"
		defaultValidationContext := &tlsv3.CertificateValidationContext{}

		subjectAltNames := tlsSettings.SubjectAltNames
		if len(subjectAltNames) == 0 && defaultSAN != "" {
			subjectAltNames = []string{defaultSAN}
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
					Name:      caName,
					SdsConfig: makeConfigSource(),
				},
			},
		}

		secrets = append(secrets, &tlsv3.Secret{
			Name: caName,
			Type: &tlsv3.Secret_ValidationContext{
				ValidationContext: &tlsv3.CertificateValidationContext{
					TrustedCa: &corev3.DataSource{
						Specifier: &corev3.DataSource_Filename{Filename: tlsSettings.CACertificatePath},
					},
				},
			},
		})
	}

	if tlsSettings.CertificatePath != "" {
		certName := clusterName + "/cert"
		tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs, &tlsv3.SdsSecretConfig{
			Name:      certName,
			SdsConfig: makeConfigSource(),
		})

		secrets = append(secrets, &tlsv3.Secret{
			Name: certName,
			Type: &tlsv3.Secret_TlsCertificate{
				TlsCertificate: &tlsv3.TlsCertificate{
					CertificateChain: &corev3.DataSource{
						Specifier: &corev3.DataSource_Filename{Filename: tlsSettings.CertificatePath},
					},
					PrivateKey: &corev3.DataSource{
						Specifier: &corev3.DataSource_Filename{Filename: tlsSettings.PrivateKeyPath},
					},
				},
			},
		})
	}

	tlsCtxAny, err := proto.ToAnyWithValidation(tlsCtx)
	if err != nil {
		return nil, nil, err
	}

	return &corev3.TransportSocket{
		Name: wellknown.TransportSocketTLS,
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: tlsCtxAny,
		},
	}, secrets, nil
}

// createSDSCluster creates an SDS cluster for the given SDS config, along with any SDS Secret
// resources its upstream TLS transport socket references.
func createSDSCluster(tCtx *types.ResourceVersionTable, sds *ir.SDSConfig) error {
	c, secrets, err := buildSDSCluster(sds)
	if err != nil {
		return err
	}

	if existing := findXdsCluster(tCtx, c.Name); existing != nil {
		if !protobuf.Equal(existing, c) {
			return fmt.Errorf("SDS cluster %q conflicts with an existing cluster", c.Name)
		}
	} else if err := tCtx.AddXdsResource(resourcev3.ClusterType, c); err != nil {
		return err
	}

	for _, secret := range secrets {
		if err := addXdsSecret(tCtx, secret); err != nil {
			return err
		}
	}

	return nil
}

// processSDSClusters scans the IR for SDS references and creates clusters for them
func processSDSClusters(tCtx *types.ResourceVersionTable, xdsIR *ir.Xds) error {
	sdsConfigs := ir.CollectSDSReferences(xdsIR)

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
