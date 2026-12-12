// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ir

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSDSClusterNameFromURLIncludesReadableUnixPathAndHash(t *testing.T) {
	require.Equal(t, "sds_var_run_secrets_workload-spiffe-uds_socket_2465711674b623c4f815575b37404800", SDSClusterNameFromURL("unix:///var/run/secrets/workload-spiffe-uds/socket"))
}

func TestSDSClusterNameFromURLDistinguishesUnixSocketPaths(t *testing.T) {
	first := SDSClusterNameFromURL("/run/a/b/socket")
	second := SDSClusterNameFromURL("/run/a_b/socket")

	require.Equal(t, "sds_run_a_b_socket_73917e80488448b0df63fc687c91913f", first)
	require.NotEqual(t, first, second)
	require.Contains(t, first, "run_a_b_socket")
	require.Contains(t, second, "run_a_b_socket")
}

func TestSDSClusterNameFromURLPreservesValidUTF8(t *testing.T) {
	url := "unix:///" + strings.Repeat("a", 47) + "é/socket"

	name := SDSClusterNameFromURL(url)

	require.True(t, utf8.ValidString(name))
}

func TestSDSClusterNameFromURLUsesStrongHashWithoutReadablePrefix(t *testing.T) {
	name := SDSClusterNameFromURL("unix:///")

	require.Len(t, strings.TrimPrefix(name, "sds_"), 32)
}

func TestSDSClusterNameFromURLDistinguishesExternalServerAddresses(t *testing.T) {
	first := SDSClusterNameFromURL("https://external-sds.example.com:8234")
	second := SDSClusterNameFromURL("https://external-sds.example.com:8235")

	require.NotEqual(t, first, second)
	require.Contains(t, first, "external-sds.example.com:8234")
}

func TestSDSClusterNameFromURLDistinguishesHTTPFromHTTPS(t *testing.T) {
	http := SDSClusterNameFromURL("http://external-sds.example.com:8234")
	https := SDSClusterNameFromURL("https://external-sds.example.com:8234")

	require.NotEqual(t, http, https, "http and https references to the same host:port must not collapse onto the same cluster, since one is plaintext and the other is TLS-secured")
}

func TestSDSTLSSettingsEqual(t *testing.T) {
	settings := &SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c"}
	same := &SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c"}
	different := &SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/other"}

	require.True(t, SDSTLSSettingsEqual(nil, nil))
	require.True(t, SDSTLSSettingsEqual(settings, same))
	require.False(t, SDSTLSSettingsEqual(settings, nil))
	require.False(t, SDSTLSSettingsEqual(nil, settings))
	require.False(t, SDSTLSSettingsEqual(settings, different))

	withSANs := &SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c", SubjectAltNames: []string{"a.example.com", "b.example.com"}}
	sameSANs := &SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c", SubjectAltNames: []string{"a.example.com", "b.example.com"}}
	differentSANs := &SDSTLSSettings{CertificatePath: "/a", PrivateKeyPath: "/b", CACertificatePath: "/c", SubjectAltNames: []string{"a.example.com"}}

	require.True(t, SDSTLSSettingsEqual(withSANs, sameSANs))
	require.False(t, SDSTLSSettingsEqual(withSANs, differentSANs))
	require.False(t, SDSTLSSettingsEqual(settings, withSANs))
}

func sdsSecret(url, tlsSettings string) *corev1.Secret {
	data := map[string][]byte{
		"secretName": []byte("default"),
		"url":        []byte(url),
	}
	if tlsSettings != "" {
		data["tlsSettings"] = []byte(tlsSettings)
	}
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "sds-cert"},
		Data:       data,
	}
}

func TestNewSDSConfigHTTPIgnoresTLSSettingsEvenIfSupplied(t *testing.T) {
	cfg, downgraded, err := NewSDSConfig(sdsSecret("http://external-sds.example.com:8234", `{"certificatePath":"/certs/sds/tls.crt","privateKeyPath":"/certs/sds/tls.key"}`))

	require.NoError(t, err)
	require.False(t, downgraded)
	require.Equal(t, "http", cfg.Scheme)
	require.Nil(t, cfg.TLS)
}

func TestNewSDSConfigUnixIgnoresTLSSettingsEvenIfSupplied(t *testing.T) {
	cfg, downgraded, err := NewSDSConfig(sdsSecret("unix:///var/run/secrets/workload-spiffe-uds/socket", `{"certificatePath":"/certs/sds/tls.crt","privateKeyPath":"/certs/sds/tls.key"}`))

	require.NoError(t, err)
	require.False(t, downgraded)
	require.Equal(t, "unix", cfg.Scheme)
	require.Nil(t, cfg.TLS, "tlsSettings must never install a TLS transport socket on a Unix domain socket cluster")
}

func TestNewSDSConfigHTTPSWithoutTLSSettingsFallsBackToHTTP(t *testing.T) {
	cfg, downgraded, err := NewSDSConfig(sdsSecret("https://external-sds.example.com:8234", ""))

	require.NoError(t, err)
	require.True(t, downgraded)
	require.Equal(t, "http", cfg.Scheme)
	require.Nil(t, cfg.TLS)
}

func TestNewSDSConfigHTTPSWithTLSSettingsStaysSecure(t *testing.T) {
	cfg, downgraded, err := NewSDSConfig(sdsSecret("https://external-sds.example.com:8234", `{"certificatePath":"/certs/sds/tls.crt","privateKeyPath":"/certs/sds/tls.key"}`))

	require.NoError(t, err)
	require.False(t, downgraded)
	require.Equal(t, "https", cfg.Scheme)
	require.Equal(t, &SDSTLSSettings{CertificatePath: "/certs/sds/tls.crt", PrivateKeyPath: "/certs/sds/tls.key"}, cfg.TLS)
}

// sdsRefWithTLS builds an *SDSConfig referencing the given secret and TLS settings, all sharing
// one URL, so tests can construct two references that collide on tlsSettings. createdAt backs
// the oldest-Secret-wins precedence CollectSDSReferences applies to such conflicts.
func sdsRefWithTLS(secretName string, tlsSettings *SDSTLSSettings, createdAt time.Time) *SDSConfig {
	return &SDSConfig{
		SecretName:   secretName,
		Scheme:       "https",
		Address:      "external-sds.example.com:8234",
		TLS:          tlsSettings,
		createdAt:    metav1.NewTime(createdAt),
		refNamespace: "default",
		refName:      secretName,
	}
}

var (
	sdsTLSSettingsA = &SDSTLSSettings{CertificatePath: "/certs/sds/tls.crt", PrivateKeyPath: "/certs/sds/tls.key"}
	sdsTLSSettingsB = &SDSTLSSettings{CertificatePath: "/other/tls.crt", PrivateKeyPath: "/other/tls.key"}

	// sdsCreatedFirst predates sdsCreatedSecond predates sdsCreatedThird, so a reference stamped
	// with an earlier value should win any conflict against one stamped with a later value,
	// regardless of traversal order.
	sdsCreatedFirst  = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	sdsCreatedSecond = time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	sdsCreatedThird  = time.Date(2024, 1, 3, 0, 0, 0, 0, time.UTC)
)

const sdsExternalURL = "https://external-sds.example.com:8234"

func TestCollectSDSReferencesPrefersOlderSecretForConflictingCACertificateAcrossBackendClusters(t *testing.T) {
	xds := &Xds{
		BackendClusters: []*BackendCluster{
			{
				Name: "backend-1",
				Setting: &DestinationSetting{
					TLS: &TLSUpstreamConfig{CACertificate: &TLSCACertificate{SDS: sdsRefWithTLS("default", sdsTLSSettingsA, sdsCreatedSecond)}},
				},
			},
			{
				Name: "backend-2",
				Setting: &DestinationSetting{
					TLS: &TLSUpstreamConfig{CACertificate: &TLSCACertificate{SDS: sdsRefWithTLS("ROOTCA", sdsTLSSettingsB, sdsCreatedFirst)}},
				},
			},
		},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsB, configs[sdsExternalURL].TLS, "the older Secret (ROOTCA) must win over the newer one (default) despite being encountered second")
}

func TestCollectSDSReferencesPrefersOlderSecretForConflictingCACertificateAcrossExtensionBackends(t *testing.T) {
	xds := &Xds{
		ExtensionBackends: []*ExtensionBackend{
			{RouteDestination: RouteDestination{Settings: []*DestinationSetting{{
				TLS: &TLSUpstreamConfig{CACertificate: &TLSCACertificate{SDS: sdsRefWithTLS("default", sdsTLSSettingsA, sdsCreatedSecond)}},
			}}}},
			{RouteDestination: RouteDestination{Settings: []*DestinationSetting{{
				TLS: &TLSUpstreamConfig{CACertificate: &TLSCACertificate{SDS: sdsRefWithTLS("ROOTCA", sdsTLSSettingsB, sdsCreatedFirst)}},
			}}}},
		},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsB, configs[sdsExternalURL].TLS, "the older Secret (ROOTCA) must win over the newer one (default) despite being encountered second")
}

func TestCollectSDSReferencesPrefersOlderSecretForConflictingClientCertificateAcrossHTTPRouteDestinations(t *testing.T) {
	destinationWithClientCert := func(secretName string, tlsSettings *SDSTLSSettings, createdAt time.Time) *RouteDestination {
		return &RouteDestination{Settings: []*DestinationSetting{{
			TLS: &TLSUpstreamConfig{TLSConfig: TLSConfig{
				ClientCertificates: []TLSCertificate{{SDS: sdsRefWithTLS(secretName, tlsSettings, createdAt)}},
			}},
		}}}
	}
	xds := &Xds{
		HTTP: []*HTTPListener{{
			Routes: []*HTTPRoute{
				{Destination: destinationWithClientCert("default", sdsTLSSettingsA, sdsCreatedSecond)},
				{Destination: destinationWithClientCert("ROOTCA", sdsTLSSettingsB, sdsCreatedFirst)},
			},
		}},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsB, configs[sdsExternalURL].TLS, "the older Secret (ROOTCA) must win over the newer one (default) despite being encountered second")
}

func TestCollectSDSReferencesPrefersOlderSecretForConflictingClientCertificateAcrossMirrorDestinations(t *testing.T) {
	destinationWithClientCert := func(secretName string, tlsSettings *SDSTLSSettings, createdAt time.Time) *RouteDestination {
		return &RouteDestination{Settings: []*DestinationSetting{{
			TLS: &TLSUpstreamConfig{TLSConfig: TLSConfig{
				ClientCertificates: []TLSCertificate{{SDS: sdsRefWithTLS(secretName, tlsSettings, createdAt)}},
			}},
		}}}
	}
	xds := &Xds{
		HTTP: []*HTTPListener{{
			Routes: []*HTTPRoute{
				{Mirrors: []*MirrorPolicy{
					{Destination: destinationWithClientCert("default", sdsTLSSettingsA, sdsCreatedSecond)},
					{Destination: destinationWithClientCert("ROOTCA", sdsTLSSettingsB, sdsCreatedFirst)},
				}},
			},
		}},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsB, configs[sdsExternalURL].TLS, "the older Secret (ROOTCA) must win over the newer one (default) despite being encountered second")
}

func TestCollectSDSReferencesPrefersOlderSecretForConflictingClientCertificateAcrossExtProcDestinations(t *testing.T) {
	destinationWithClientCert := func(secretName string, tlsSettings *SDSTLSSettings, createdAt time.Time) RouteDestination {
		return RouteDestination{Settings: []*DestinationSetting{{
			TLS: &TLSUpstreamConfig{TLSConfig: TLSConfig{
				ClientCertificates: []TLSCertificate{{SDS: sdsRefWithTLS(secretName, tlsSettings, createdAt)}},
			}},
		}}}
	}
	xds := &Xds{
		HTTP: []*HTTPListener{{
			Routes: []*HTTPRoute{
				{EnvoyExtensions: &EnvoyExtensionFeatures{ExtProcs: []ExtProc{
					{Destination: destinationWithClientCert("default", sdsTLSSettingsA, sdsCreatedSecond)},
					{Destination: destinationWithClientCert("ROOTCA", sdsTLSSettingsB, sdsCreatedFirst)},
				}}},
			},
		}},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsB, configs[sdsExternalURL].TLS, "the older Secret (ROOTCA) must win over the newer one (default) despite being encountered second")
}

func TestCollectSDSReferencesPrefersOlderSecretForConflictingTLSSettingsOnTCPRouteTerminate(t *testing.T) {
	xds := &Xds{
		TCP: []*TCPListener{{
			Routes: []*TCPRoute{
				{TLS: &TLS{Terminate: &TLSConfig{Certificates: []TLSCertificate{{SDS: sdsRefWithTLS("default", sdsTLSSettingsA, sdsCreatedSecond)}}}}},
				{TLS: &TLS{Terminate: &TLSConfig{Certificates: []TLSCertificate{{SDS: sdsRefWithTLS("ROOTCA", sdsTLSSettingsB, sdsCreatedFirst)}}}}},
			},
		}},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsB, configs[sdsExternalURL].TLS, "the older Secret (ROOTCA) must win over the newer one (default) despite being encountered second")
}

func TestCollectSDSReferencesPrefersOlderSecretForConflictingClientCertificateAcrossTCPRouteDestinations(t *testing.T) {
	destinationWithClientCert := func(secretName string, tlsSettings *SDSTLSSettings, createdAt time.Time) *RouteDestination {
		return &RouteDestination{Settings: []*DestinationSetting{{
			TLS: &TLSUpstreamConfig{TLSConfig: TLSConfig{
				ClientCertificates: []TLSCertificate{{SDS: sdsRefWithTLS(secretName, tlsSettings, createdAt)}},
			}},
		}}}
	}
	xds := &Xds{
		TCP: []*TCPListener{{
			Routes: []*TCPRoute{
				{Destination: destinationWithClientCert("default", sdsTLSSettingsA, sdsCreatedSecond)},
				{Destination: destinationWithClientCert("ROOTCA", sdsTLSSettingsB, sdsCreatedFirst)},
			},
		}},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsB, configs[sdsExternalURL].TLS, "the older Secret (ROOTCA) must win over the newer one (default) despite being encountered second")
}

func TestCollectSDSReferencesBreaksConflictingTLSSettingsTieByNamespaceThenName(t *testing.T) {
	older := sdsRefWithTLS("a-secret", sdsTLSSettingsA, sdsCreatedFirst)
	older.refNamespace = "a-namespace"
	newer := sdsRefWithTLS("z-secret", sdsTLSSettingsB, sdsCreatedFirst)
	newer.refNamespace = "z-namespace"
	xds := &Xds{
		HTTP: []*HTTPListener{{
			TLS: &TLSConfig{Certificates: []TLSCertificate{{SDS: newer}, {SDS: older}}},
		}},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsA, configs[sdsExternalURL].TLS, "with equal creation times, the lexicographically-first namespace must win")
}

func TestCollectSDSReferencesTracksOldestProvenanceThroughEqualSettingsMatch(t *testing.T) {
	newest := sdsRefWithTLS("newest", sdsTLSSettingsA, sdsCreatedThird)
	oldest := sdsRefWithTLS("oldest", sdsTLSSettingsA, sdsCreatedFirst)
	middle := sdsRefWithTLS("middle", sdsTLSSettingsB, sdsCreatedSecond)
	xds := &Xds{
		HTTP: []*HTTPListener{{
			TLS: &TLSConfig{Certificates: []TLSCertificate{{SDS: newest}, {SDS: oldest}, {SDS: middle}}},
		}},
	}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
	require.Equal(t, sdsTLSSettingsA, configs[sdsExternalURL].TLS, "settling on equal settings (newest, oldest) must still track the oldest Secret's provenance, so it correctly beats the middle-aged conflicting reference encountered afterward")
}

func TestCollectSDSReferencesAllowsSameTLSSettingsOnSameURL(t *testing.T) {
	tlsSettings := &SDSTLSSettings{
		CertificatePath:   "/certs/sds/tls.crt",
		PrivateKeyPath:    "/certs/sds/tls.key",
		CACertificatePath: "/certs/sds-ca/ca.crt",
	}
	xds := &Xds{
		HTTP: []*HTTPListener{{
			TLS: &TLSConfig{
				Certificates: []TLSCertificate{
					{
						Name: "default-cert",
						SDS: &SDSConfig{
							SecretName: "default",
							Scheme:     "https",
							Address:    "external-sds.example.com:8234",
							TLS:        tlsSettings,
						},
					},
					{
						Name: "rootca-cert",
						SDS: &SDSConfig{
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

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
}

func TestCollectSDSReferencesDeduplicatesSameURLAcrossHTTPAndTCP(t *testing.T) {
	sdsURL := "unix:///var/run/secrets/workload-spiffe-uds/socket"
	xds := xdsWithHTTPSDSURLs(sdsURL)
	xds.TCP = []*TCPListener{{
		Routes: []*TCPRoute{{
			TLS: &TLS{Terminate: tlsConfigWithSDSURLs(sdsURL)},
		}},
	}}

	configs := CollectSDSReferences(xds)

	require.Len(t, configs, 1)
}

func xdsWithHTTPSDSURLs(urls ...string) *Xds {
	return &Xds{
		HTTP: []*HTTPListener{{
			TLS: tlsConfigWithSDSURLs(urls...),
		}},
	}
}

func tlsConfigWithSDSURLs(urls ...string) *TLSConfig {
	certificates := make([]TLSCertificate, 0, len(urls))
	for _, url := range urls {
		scheme, address := "unix", strings.TrimPrefix(url, "unix://")
		if addr, ok := strings.CutPrefix(url, "https://"); ok {
			scheme, address = "https", addr
		}
		certificates = append(certificates, TLSCertificate{
			Name: strings.Trim(url, "/"),
			SDS: &SDSConfig{
				SecretName: "default",
				Scheme:     scheme,
				Address:    address,
			},
		})
	}
	return &TLSConfig{Certificates: certificates}
}
