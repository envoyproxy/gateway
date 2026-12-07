// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	cluster "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpoint "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

func TestSDSClusterNameFromURLIncludesReadableUnixPathAndHash(t *testing.T) {
	require.Equal(t, "sds_var_run_secrets_workload-spiffe-uds_socket_2465711674b623c4f815575b37404800", sdsClusterNameFromURL("unix:///var/run/secrets/workload-spiffe-uds/socket"))
}

func TestSDSClusterNameFromURLDistinguishesUnixSocketPaths(t *testing.T) {
	first := sdsClusterNameFromURL("/run/a/b/socket")
	second := sdsClusterNameFromURL("/run/a_b/socket")

	require.Equal(t, "sds_run_a_b_socket_73917e80488448b0df63fc687c91913f", first)
	require.NotEqual(t, first, second)
	require.Contains(t, first, "run_a_b_socket")
	require.Contains(t, second, "run_a_b_socket")
}

func TestSDSClusterNameFromURLPreservesValidUTF8(t *testing.T) {
	url := "unix:///" + strings.Repeat("a", 47) + "é/socket"

	name := sdsClusterNameFromURL(url)

	require.True(t, utf8.ValidString(name))
}

func TestSDSClusterNameFromURLUsesStrongHashWithoutReadablePrefix(t *testing.T) {
	name := sdsClusterNameFromURL("unix:///")

	require.Len(t, strings.TrimPrefix(name, "sds_"), 32)
}

func TestSDSClusterNameFromURLDistinguishesExternalServerAddresses(t *testing.T) {
	first := sdsClusterNameFromURL("https://external-sds.example.com:8234")
	second := sdsClusterNameFromURL("https://external-sds.example.com:8235")

	require.NotEqual(t, first, second)
	require.Contains(t, first, "external-sds.example.com:8234")
}

func TestProcessSDSClustersBuildsClusterForExternalServerAddress(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := xdsWithHTTPSDSURLs("https://external-sds.example.com:8234")

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	clusters := tCtx.XdsResources[resourcev3.ClusterType]
	require.Len(t, clusters, 1)

	c := clusters[0].(*cluster.Cluster)
	require.Equal(t, cluster.Cluster_STRICT_DNS, c.GetClusterDiscoveryType().(*cluster.Cluster_Type).Type)
	socketAddr := c.GetLoadAssignment().GetEndpoints()[0].GetLbEndpoints()[0].GetEndpoint().GetAddress().GetSocketAddress()
	require.Equal(t, "external-sds.example.com", socketAddr.GetAddress())
	require.EqualValues(t, 8234, socketAddr.GetPortValue())
}

func TestProcessSDSClustersBuildsStaticClusterForExternalServerIPAddress(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := xdsWithHTTPSDSURLs("https://10.0.0.1:8234")

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	require.Equal(t, cluster.Cluster_STATIC, c.GetClusterDiscoveryType().(*cluster.Cluster_Type).Type)
}

func TestProcessSDSClustersAddsUpstreamTLSSocketForExternalServer(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	require.NotNil(t, c.GetTransportSocket())

	tlsCtx := &tlsv3.UpstreamTlsContext{}
	require.NoError(t, c.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))

	// The cert/key and CA bundle are each referenced by name via an SdsSecretConfig pointing at
	// Envoy Gateway's own ADS channel, not a PathConfigSource: Envoy fetches the matching
	// tlsv3.Secret resources (pushed by processSDSClusters below) over that already-established
	// channel, rather than reading a generated descriptor file from disk.
	clusterName := sdsClusterNameFromURL("https://external-sds.example.com:8234")

	certSdsConfig := tlsCtx.GetCommonTlsContext().GetTlsCertificateSdsSecretConfigs()[0]
	require.Equal(t, clusterName+"/cert", certSdsConfig.GetName())
	require.Equal(t, makeConfigSource(), certSdsConfig.GetSdsConfig())

	caSdsConfig := tlsCtx.GetCommonTlsContext().GetCombinedValidationContext().GetValidationContextSdsSecretConfig()
	require.Equal(t, clusterName+"/ca", caSdsConfig.GetName())
	require.Equal(t, makeConfigSource(), caSdsConfig.GetSdsConfig())

	secrets := tCtx.XdsResources[resourcev3.SecretType]
	require.Len(t, secrets, 2)

	certSecret := findXdsSecret(tCtx, clusterName+"/cert")
	require.NotNil(t, certSecret)
	require.Equal(t, &corev3.DataSource{Specifier: &corev3.DataSource_Filename{Filename: "/certs/sds/tls.crt"}}, certSecret.GetTlsCertificate().GetCertificateChain())
	require.Equal(t, &corev3.DataSource{Specifier: &corev3.DataSource_Filename{Filename: "/certs/sds/tls.key"}}, certSecret.GetTlsCertificate().GetPrivateKey())

	caSecret := findXdsSecret(tCtx, clusterName+"/ca")
	require.NotNil(t, caSecret)
	require.Equal(t, &corev3.DataSource{Specifier: &corev3.DataSource_Filename{Filename: "/certs/sds-ca/ca.crt"}}, caSecret.GetValidationContext().GetTrustedCa())
}

func TestProcessSDSClustersSetsSNIAndDefaultSANForExternalServer(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)
	require.NoError(t, err)

	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	tlsCtx := &tlsv3.UpstreamTlsContext{}
	require.NoError(t, c.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))

	require.Equal(t, "external-sds.example.com", tlsCtx.GetSni())
	require.Equal(t, []*tlsv3.SubjectAltNameMatcher{
		{SanType: tlsv3.SubjectAltNameMatcher_DNS, Matcher: &matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "external-sds.example.com"}}},
	}, caValidationContext(t, tlsCtx).GetMatchTypedSubjectAltNames())
}

func TestProcessSDSClustersSubjectAltNamesOverridesDefaultSANList(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
								SubjectAltNames:   []string{"sds-replica-1.example.com", "10.0.0.5"},
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)
	require.NoError(t, err)

	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	tlsCtx := &tlsv3.UpstreamTlsContext{}
	require.NoError(t, c.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))

	require.Equal(t, []*tlsv3.SubjectAltNameMatcher{
		{SanType: tlsv3.SubjectAltNameMatcher_DNS, Matcher: &matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "sds-replica-1.example.com"}}},
		{SanType: tlsv3.SubjectAltNameMatcher_IP_ADDRESS, Matcher: &matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "10.0.0.5"}}},
	}, caValidationContext(t, tlsCtx).GetMatchTypedSubjectAltNames())
}

// caValidationContext returns the default (statically configured) CertificateValidationContext
// combined with the CA bundle's SDS-sourced content, i.e. the part of the validation context that
// carries the SAN matchers Envoy Gateway computes itself.
func caValidationContext(t *testing.T, tlsCtx *tlsv3.UpstreamTlsContext) *tlsv3.CertificateValidationContext {
	t.Helper()
	return tlsCtx.GetCommonTlsContext().GetCombinedValidationContext().GetDefaultValidationContext()
}

func TestProcessSDSClustersOmitsSNIForUnixSocket(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "unix",
							Address:    "/var/run/secrets/sds/socket",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)
	require.NoError(t, err)

	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	tlsCtx := &tlsv3.UpstreamTlsContext{}
	require.NoError(t, c.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))

	require.Empty(t, tlsCtx.GetSni())
	require.Empty(t, caValidationContext(t, tlsCtx).GetMatchTypedSubjectAltNames())
}

func TestProcessSDSClustersSNIOverrideTakesPrecedenceOverAddressHostname(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
								SNI:               "sds.internal.example.com",
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)
	require.NoError(t, err)

	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	tlsCtx := &tlsv3.UpstreamTlsContext{}
	require.NoError(t, c.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))

	require.Equal(t, "sds.internal.example.com", tlsCtx.GetSni())
	require.Equal(t, []*tlsv3.SubjectAltNameMatcher{
		{SanType: tlsv3.SubjectAltNameMatcher_DNS, Matcher: &matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "sds.internal.example.com"}}},
	}, caValidationContext(t, tlsCtx).GetMatchTypedSubjectAltNames())
}

func TestProcessSDSClustersSNIOverrideAppliesForIPAddress(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "10.0.0.1:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
								SNI:               "external-sds.example.com",
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)
	require.NoError(t, err)

	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	tlsCtx := &tlsv3.UpstreamTlsContext{}
	require.NoError(t, c.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))

	require.Equal(t, "external-sds.example.com", tlsCtx.GetSni())
	require.Equal(t, []*tlsv3.SubjectAltNameMatcher{
		{SanType: tlsv3.SubjectAltNameMatcher_DNS, Matcher: &matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "external-sds.example.com"}}},
	}, caValidationContext(t, tlsCtx).GetMatchTypedSubjectAltNames())
}

func TestProcessSDSClustersOmitsSNIButDefaultsSANToIPAddressWithoutOverride(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "10.0.0.1:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)
	require.NoError(t, err)

	c := tCtx.XdsResources[resourcev3.ClusterType][0].(*cluster.Cluster)
	tlsCtx := &tlsv3.UpstreamTlsContext{}
	require.NoError(t, c.GetTransportSocket().GetTypedConfig().UnmarshalTo(tlsCtx))

	require.Empty(t, tlsCtx.GetSni(), "an IP literal is never a valid SNI value")
	require.Equal(t, []*tlsv3.SubjectAltNameMatcher{
		{SanType: tlsv3.SubjectAltNameMatcher_IP_ADDRESS, Matcher: &matcherv3.StringMatcher{MatchPattern: &matcherv3.StringMatcher_Exact{Exact: "10.0.0.1"}}},
	}, caValidationContext(t, tlsCtx).GetMatchTypedSubjectAltNames(), "without an SNI/SAN override, the IP address itself must still be verified against the certificate's SAN, otherwise any certificate signed by the configured CA would be trusted regardless of which host presented it")
}

func TestProcessSDSClustersResolvesConflictingTLSSettingsOnSameURL(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "default-cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/certs/sds/tls.crt",
								PrivateKeyPath:    "/certs/sds/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
							},
						},
					},
					{
						Name: "rootca-cert",
						SDS: &ir.SDSConfig{
							SecretName: "ROOTCA",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS: &ir.SDSTLSSettings{
								CertificatePath:   "/other/tls.crt",
								PrivateKeyPath:    "/other/tls.key",
								CACertificatePath: "/certs/sds-ca/ca.crt",
							},
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1, "conflicting tlsSettings collapse onto one cluster via oldest-wins, rather than failing translation")
}

func TestProcessSDSClustersAllowsSameTLSSettingsOnSameURL(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	tlsSettings := &ir.SDSTLSSettings{
		CertificatePath:   "/certs/sds/tls.crt",
		PrivateKeyPath:    "/certs/sds/tls.key",
		CACertificatePath: "/certs/sds-ca/ca.crt",
	}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: &ir.TLSConfig{
				Certificates: []ir.TLSCertificate{
					{
						Name: "default-cert",
						SDS: &ir.SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS:        tlsSettings,
						},
					},
					{
						Name: "rootca-cert",
						SDS: &ir.SDSConfig{
							SecretName: "ROOTCA",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS:        tlsSettings,
						},
					},
				},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1)
}

// sdsRefWithTLS builds an *ir.SDSConfig referencing the given secret and TLS settings, all
// sharing one URL, so tests can construct two references that collide on tlsSettings.
func sdsRefWithTLS(secretName string, tlsSettings *ir.SDSTLSSettings) *ir.SDSConfig {
	return &ir.SDSConfig{
		SecretName: secretName,
		Scheme:     "https",
		Address:    "external-sds.example.com:8234",
		TLS:        tlsSettings,
	}
}

var (
	sdsTLSSettingsA = &ir.SDSTLSSettings{CertificatePath: "/certs/sds/tls.crt", PrivateKeyPath: "/certs/sds/tls.key"}
	sdsTLSSettingsB = &ir.SDSTLSSettings{CertificatePath: "/other/tls.crt", PrivateKeyPath: "/other/tls.key"}
)

func TestProcessSDSClustersResolvesConflictingCACertificateAcrossBackendClusters(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		BackendClusters: []*ir.BackendCluster{
			{
				Name: "backend-1",
				Setting: &ir.DestinationSetting{
					TLS: &ir.TLSUpstreamConfig{CACertificate: &ir.TLSCACertificate{SDS: sdsRefWithTLS("default", sdsTLSSettingsA)}},
				},
			},
			{
				Name: "backend-2",
				Setting: &ir.DestinationSetting{
					TLS: &ir.TLSUpstreamConfig{CACertificate: &ir.TLSCACertificate{SDS: sdsRefWithTLS("ROOTCA", sdsTLSSettingsB)}},
				},
			},
		},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1, "conflicting tlsSettings collapse onto one cluster via oldest-wins, rather than failing translation")
}

func TestProcessSDSClustersResolvesConflictingCACertificateAcrossExtensionBackends(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		ExtensionBackends: []*ir.ExtensionBackend{
			{RouteDestination: ir.RouteDestination{Settings: []*ir.DestinationSetting{{
				TLS: &ir.TLSUpstreamConfig{CACertificate: &ir.TLSCACertificate{SDS: sdsRefWithTLS("default", sdsTLSSettingsA)}},
			}}}},
			{RouteDestination: ir.RouteDestination{Settings: []*ir.DestinationSetting{{
				TLS: &ir.TLSUpstreamConfig{CACertificate: &ir.TLSCACertificate{SDS: sdsRefWithTLS("ROOTCA", sdsTLSSettingsB)}},
			}}}},
		},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1, "conflicting tlsSettings collapse onto one cluster via oldest-wins, rather than failing translation")
}

func TestProcessSDSClustersResolvesConflictingClientCertificateAcrossHTTPRouteDestinations(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	destinationWithClientCert := func(secretName string, tlsSettings *ir.SDSTLSSettings) *ir.RouteDestination {
		return &ir.RouteDestination{Settings: []*ir.DestinationSetting{{
			TLS: &ir.TLSUpstreamConfig{TLSConfig: ir.TLSConfig{
				ClientCertificates: []ir.TLSCertificate{{SDS: sdsRefWithTLS(secretName, tlsSettings)}},
			}},
		}}}
	}
	xdsIR := &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			Routes: []*ir.HTTPRoute{
				{Destination: destinationWithClientCert("default", sdsTLSSettingsA)},
				{Destination: destinationWithClientCert("ROOTCA", sdsTLSSettingsB)},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1, "conflicting tlsSettings collapse onto one cluster via oldest-wins, rather than failing translation")
}

func TestProcessSDSClustersResolvesConflictingTLSSettingsOnTCPRouteTerminate(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := &ir.Xds{
		TCP: []*ir.TCPListener{{
			Routes: []*ir.TCPRoute{
				{TLS: &ir.TLS{Terminate: &ir.TLSConfig{Certificates: []ir.TLSCertificate{{SDS: sdsRefWithTLS("default", sdsTLSSettingsA)}}}}},
				{TLS: &ir.TLS{Terminate: &ir.TLSConfig{Certificates: []ir.TLSCertificate{{SDS: sdsRefWithTLS("ROOTCA", sdsTLSSettingsB)}}}}},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1, "conflicting tlsSettings collapse onto one cluster via oldest-wins, rather than failing translation")
}

func TestProcessSDSClustersResolvesConflictingClientCertificateAcrossTCPRouteDestinations(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	destinationWithClientCert := func(secretName string, tlsSettings *ir.SDSTLSSettings) *ir.RouteDestination {
		return &ir.RouteDestination{Settings: []*ir.DestinationSetting{{
			TLS: &ir.TLSUpstreamConfig{TLSConfig: ir.TLSConfig{
				ClientCertificates: []ir.TLSCertificate{{SDS: sdsRefWithTLS(secretName, tlsSettings)}},
			}},
		}}}
	}
	xdsIR := &ir.Xds{
		TCP: []*ir.TCPListener{{
			Routes: []*ir.TCPRoute{
				{Destination: destinationWithClientCert("default", sdsTLSSettingsA)},
				{Destination: destinationWithClientCert("ROOTCA", sdsTLSSettingsB)},
			},
		}},
	}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1, "conflicting tlsSettings collapse onto one cluster via oldest-wins, rather than failing translation")
}

func TestCreateSDSClusterRejectsInvalidExternalServerPort(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}

	err := createSDSCluster(tCtx, &ir.SDSConfig{SecretName: "default", Scheme: "https", Address: "external-sds.example.com:not-a-port"})

	require.ErrorContains(t, err, `invalid external SDS server port "not-a-port"`)
}

func TestCreateSDSClusterRejectsInvalidExternalServerAddress(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}

	err := createSDSCluster(tCtx, &ir.SDSConfig{SecretName: "default", Scheme: "https", Address: "no-port-here"})

	require.Error(t, err)
}

func TestProcessSDSClustersCreatesDistinctClustersForAmbiguousUnixPaths(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := xdsWithHTTPSDSURLs("unix:///run/a/b/socket", "unix:///run/a_b/socket")

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 2)
	require.NotEqual(t, sdsClusterNameFromURL("unix:///run/a/b/socket"), sdsClusterNameFromURL("unix:///run/a_b/socket"))
}

func TestProcessSDSClustersDeduplicatesSameURLAcrossHTTPAndTCP(t *testing.T) {
	sdsURL := "unix:///var/run/secrets/workload-spiffe-uds/socket"
	tCtx := &types.ResourceVersionTable{}
	xdsIR := xdsWithHTTPSDSURLs(sdsURL)
	xdsIR.TCP = []*ir.TCPListener{{
		Routes: []*ir.TCPRoute{{
			TLS: &ir.TLS{Terminate: tlsConfigWithSDSURLs(sdsURL)},
		}},
	}}

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1)
}

func TestProcessSDSClustersOrdersClustersByURL(t *testing.T) {
	tCtx := &types.ResourceVersionTable{}
	xdsIR := xdsWithHTTPSDSURLs(
		"unix:///var/run/sds/z.sock",
		"unix:///var/run/sds/a.sock",
		"unix:///var/run/sds/m.sock",
	)

	err := processSDSClusters(tCtx, xdsIR)

	require.NoError(t, err)
	clusters := tCtx.XdsResources[resourcev3.ClusterType]
	clusterA := clusters[0].(*cluster.Cluster)
	clusterM := clusters[1].(*cluster.Cluster)
	clusterZ := clusters[2].(*cluster.Cluster)
	require.Equal(t, []string{
		sdsClusterNameFromURL("unix:///var/run/sds/a.sock"),
		sdsClusterNameFromURL("unix:///var/run/sds/m.sock"),
		sdsClusterNameFromURL("unix:///var/run/sds/z.sock"),
	}, []string{
		clusterA.GetName(),
		clusterM.GetName(),
		clusterZ.GetName(),
	})
}

func TestProcessSDSClustersReturnsCollisionForPreexistingNonSDSCluster(t *testing.T) {
	sdsURL := "unix:///var/run/sds/socket"
	clusterName := sdsClusterNameFromURL(sdsURL)
	tCtx := &types.ResourceVersionTable{}
	tCtx.XdsResources = types.XdsResources{
		resourcev3.ClusterType: {&cluster.Cluster{Name: clusterName}},
	}

	err := processSDSClusters(tCtx, xdsWithHTTPSDSURLs(sdsURL))

	require.EqualError(t, err, `SDS cluster "`+clusterName+`" conflicts with an existing cluster`)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1)
}

func TestProcessSDSClustersAcceptsPreexistingCanonicalSDSCluster(t *testing.T) {
	sdsURL := "unix:///var/run/sds/socket"
	tCtx := &types.ResourceVersionTable{}
	require.NoError(t, createSDSCluster(tCtx, &ir.SDSConfig{SecretName: "default", Scheme: "unix", Address: strings.TrimPrefix(sdsURL, "unix://")}))

	err := processSDSClusters(tCtx, xdsWithHTTPSDSURLs(sdsURL))

	require.NoError(t, err)
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1)
}

func TestProcessSDSClustersReturnsCollisionWhenPreexistingClusterMissesHTTP2Options(t *testing.T) {
	sdsURL := "unix:///var/run/sds/socket"
	tCtx := &types.ResourceVersionTable{}
	require.NoError(t, createSDSCluster(tCtx, &ir.SDSConfig{SecretName: "default", Scheme: "unix", Address: strings.TrimPrefix(sdsURL, "unix://")}))
	existing := findXdsCluster(tCtx, sdsClusterNameFromURL(sdsURL))
	require.NotNil(t, existing)
	http2Options := existing.ProtoReflect().Descriptor().Fields().ByName("http2_protocol_options")
	existing.ProtoReflect().Clear(http2Options)

	err := processSDSClusters(tCtx, xdsWithHTTPSDSURLs(sdsURL))

	require.EqualError(t, err, sdsCollisionError(sdsURL))
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1)
}

func TestProcessSDSClustersReturnsCollisionWhenPreexistingClusterHasWrongConnectTimeout(t *testing.T) {
	sdsURL := "unix:///var/run/sds/socket"
	tCtx := &types.ResourceVersionTable{}
	require.NoError(t, createSDSCluster(tCtx, &ir.SDSConfig{SecretName: "default", Scheme: "unix", Address: strings.TrimPrefix(sdsURL, "unix://")}))
	findXdsCluster(tCtx, sdsClusterNameFromURL(sdsURL)).ConnectTimeout = durationpb.New(5 * time.Second)

	err := processSDSClusters(tCtx, xdsWithHTTPSDSURLs(sdsURL))

	require.EqualError(t, err, sdsCollisionError(sdsURL))
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1)
}

func TestProcessSDSClustersReturnsCollisionWhenPreexistingClusterHasEmptyLoadAssignment(t *testing.T) {
	sdsURL := "unix:///var/run/sds/socket"
	tCtx := &types.ResourceVersionTable{}
	require.NoError(t, createSDSCluster(tCtx, &ir.SDSConfig{SecretName: "default", Scheme: "unix", Address: strings.TrimPrefix(sdsURL, "unix://")}))
	clusterName := sdsClusterNameFromURL(sdsURL)
	findXdsCluster(tCtx, clusterName).LoadAssignment = &endpoint.ClusterLoadAssignment{ClusterName: clusterName}

	err := processSDSClusters(tCtx, xdsWithHTTPSDSURLs(sdsURL))

	require.EqualError(t, err, sdsCollisionError(sdsURL))
	require.Len(t, tCtx.XdsResources[resourcev3.ClusterType], 1)
}

func xdsWithHTTPSDSURLs(urls ...string) *ir.Xds {
	return &ir.Xds{
		HTTP: []*ir.HTTPListener{{
			TLS: tlsConfigWithSDSURLs(urls...),
		}},
	}
}

func tlsConfigWithSDSURLs(urls ...string) *ir.TLSConfig {
	certificates := make([]ir.TLSCertificate, 0, len(urls))
	for _, url := range urls {
		scheme, address := "unix", strings.TrimPrefix(url, "unix://")
		if addr, ok := strings.CutPrefix(url, "https://"); ok {
			scheme, address = "https", addr
		}
		certificates = append(certificates, ir.TLSCertificate{
			Name: strings.Trim(url, "/"),
			SDS: &ir.SDSConfig{
				SecretName: "default",
				Scheme:     scheme,
				Address:    address,
			},
		})
	}
	return &ir.TLSConfig{Certificates: certificates}
}

func TestSDSTLSSettingsEqual(t *testing.T) {
	settings := &ir.SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c"}
	same := &ir.SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c"}
	different := &ir.SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/other"}

	require.True(t, sdsTLSSettingsEqual(nil, nil))
	require.True(t, sdsTLSSettingsEqual(settings, same))
	require.False(t, sdsTLSSettingsEqual(settings, nil))
	require.False(t, sdsTLSSettingsEqual(nil, settings))
	require.False(t, sdsTLSSettingsEqual(settings, different))

	withSANs := &ir.SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c", SubjectAltNames: []string{"a.example.com", "b.example.com"}}
	sameSANs := &ir.SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c", SubjectAltNames: []string{"a.example.com", "b.example.com"}}
	differentSANs := &ir.SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c", SubjectAltNames: []string{"a.example.com"}}

	require.True(t, sdsTLSSettingsEqual(withSANs, sameSANs))
	require.False(t, sdsTLSSettingsEqual(withSANs, differentSANs))
	require.False(t, sdsTLSSettingsEqual(settings, withSANs))
}

func sdsCollisionError(sdsURL string) string {
	return `SDS cluster "` + sdsClusterNameFromURL(sdsURL) + `" conflicts with an existing cluster`
}
