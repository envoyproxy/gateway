// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/extension/registry"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/bootstrap"
)

func Test_toNetworkFilter(t *testing.T) {
	tests := []struct {
		name    string
		proto   proto.Message
		wantErr error
	}{
		{
			name: "valid filter",
			proto: &hcmv3.HttpConnectionManager{
				StatPrefix: "stats",
				RouteSpecifier: &hcmv3.HttpConnectionManager_RouteConfig{
					RouteConfig: &routev3.RouteConfiguration{
						Name: "route",
					},
				},
			},
			wantErr: nil,
		},
		{
			name:    "invalid proto msg",
			proto:   &hcmv3.HttpConnectionManager{},
			wantErr: errors.New("invalid HttpConnectionManager.StatPrefix: value length must be at least 1 runes; invalid HttpConnectionManager.RouteSpecifier: value is required"),
		},
		{
			name:    "nil proto msg",
			proto:   nil,
			wantErr: errors.New("empty message received"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := toNetworkFilter("name", tt.proto)
			if tt.wantErr != nil {
				assert.Containsf(t, err.Error(), tt.wantErr.Error(), "toNetworkFilter(%v)", tt.proto)
			} else {
				assert.NoErrorf(t, err, "toNetworkFilter(%v)", tt.proto)
			}
		})
	}
}

func Test_buildTCPProxyHashPolicy(t *testing.T) {
	tests := []struct {
		name string
		lb   *ir.LoadBalancer
		want []*typev3.HashPolicy
	}{
		{
			name: "Nil LoadBalancer",
			lb:   nil,
			want: nil,
		},
		{
			name: "Nil ConsistentHash in LoadBalancer",
			lb:   &ir.LoadBalancer{},
			want: nil,
		},
		{
			name: "ConsistentHash without hash policy",
			lb:   &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{}},
			want: nil,
		},
		{
			name: "ConsistentHash with SourceIP set to false",
			lb:   &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{SourceIP: new(bool)}}, // *new(bool) defaults to false
			want: nil,
		},
		{
			name: "ConsistentHash with SourceIP set to true",
			lb:   &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{SourceIP: func(b bool) *bool { return &b }(true)}},
			want: []*typev3.HashPolicy{{PolicySpecifier: &typev3.HashPolicy_SourceIp_{SourceIp: &typev3.HashPolicy_SourceIp{}}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildTCPProxyHashPolicy(tt.lb)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildTCPProxyHashPolicy() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func newExtensionCertificate(name string) ir.TLSCertificate {
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion("cert.example.io/v1alpha1")
	obj.SetKind("ExampleCertificate")
	obj.SetNamespace("default")
	obj.SetName(name)
	return ir.TLSCertificate{Name: name, ExtensionRef: &ir.UnstructuredRef{Object: obj}}
}

func newSecretCertificate() ir.TLSCertificate {
	return ir.TLSCertificate{Name: "secret", Certificate: []byte("cert"), PrivateKey: []byte("key")}
}

func Test_allExtensionCertificatesUnresolved(t *testing.T) {
	resolved := map[string]*tlsv3.SdsSecretConfig{"ext": {Name: "resolved"}}
	tests := []struct {
		name        string
		tlsConfig   *ir.TLSConfig
		resolutions map[string]*tlsv3.SdsSecretConfig
		want        bool
	}{
		{
			name:      "no TLS",
			tlsConfig: nil,
			want:      false,
		},
		{
			name:      "no certificates",
			tlsConfig: &ir.TLSConfig{},
			want:      false,
		},
		{
			name:      "secret certificate only",
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{newSecretCertificate()}},
			want:      false,
		},
		{
			name: "secret certificate next to an unresolved extension certificate",
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{
				newSecretCertificate(), newExtensionCertificate("ext"),
			}},
			want: false,
		},
		{
			name:        "extension certificate resolved",
			tlsConfig:   &ir.TLSConfig{Certificates: []ir.TLSCertificate{newExtensionCertificate("ext")}},
			resolutions: resolved,
			want:        false,
		},
		{
			name: "one of two extension certificates resolved",
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{
				newExtensionCertificate("ext"), newExtensionCertificate("other"),
			}},
			resolutions: resolved,
			want:        false,
		},
		{
			name:        "extension certificate resolved to an empty name",
			tlsConfig:   &ir.TLSConfig{Certificates: []ir.TLSCertificate{newExtensionCertificate("ext")}},
			resolutions: map[string]*tlsv3.SdsSecretConfig{"ext": {}},
			want:        true,
		},
		{
			name:      "extension certificate unresolved",
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{newExtensionCertificate("ext")}},
			want:      true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, allExtensionCertificatesUnresolved(tt.tlsConfig, tt.resolutions))
		})
	}
}

func Test_buildXdsTLSCertSecret(t *testing.T) {
	tests := []struct {
		name       string
		cert       ir.TLSCertificate
		wantSecret bool
	}{
		{
			name:       "secret certificate",
			cert:       newSecretCertificate(),
			wantSecret: true,
		},
		{
			name:       "extension certificate carries no key material",
			cert:       newExtensionCertificate("ext"),
			wantSecret: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantSecret, buildXdsTLSCertSecret(&tt.cert) != nil)
		})
	}
}

// The success and refusal paths are covered by the extension-xds-ir golden tests. These cover the
// failures, which fail translation and so have no golden output.
func Test_resolveExtensionCertificates(t *testing.T) {
	withTLSCertificateHook := buildExtensionManagerConfig(false)
	failOpen := buildExtensionManagerConfig(true)
	withoutTLSCertificateHook := buildExtensionManagerConfig(false)
	withoutTLSCertificateHook.Hooks.XDSTranslator.Post = []egv1a1.XDSTranslatorHook{egv1a1.XDSRoute}

	tests := []struct {
		name      string
		extension *egv1a1.ExtensionManager
		tlsConfig *ir.TLSConfig
		wantErr   string
	}{
		{
			name:      "no TLS needs no extension",
			tlsConfig: nil,
		},
		{
			name:      "secret certificate needs no extension",
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{newSecretCertificate()}},
		},
		{
			name:      "extension certificate without an extension manager",
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{newExtensionCertificate("ext")}},
			wantErr:   "requires an extension server but none is configured",
		},
		{
			name:      "extension certificate without the Secret hook",
			extension: &withoutTLSCertificateHook,
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{newExtensionCertificate("ext")}},
			wantErr:   "requires the Secret hook but no extension registered it",
		},
		{
			name:      "extension server error",
			extension: &withTLSCertificateHook,
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{newExtensionCertificate("error-cert")}},
			wantErr:   "secret resolve error",
		},
		{
			// failOpen does not apply to the Secret hook: the error still fails translation.
			name:      "extension server error with failOpen",
			extension: &failOpen,
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{newExtensionCertificate("error-cert")}},
			wantErr:   "secret resolve error",
		},
		{
			// A name-only reference must be in the IR's extension resources.
			name:      "extension certificate referencing a resource not in the IR",
			extension: &withTLSCertificateHook,
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{{
				Name:         "ext",
				ExtensionRef: &ir.UnstructuredRef{Name: "cert.example.io/examplecertificate/default/missing"},
			}}},
			wantErr: "which is not in the IR",
		},
		{
			// A resolution to a secret Envoy Gateway provides itself is ignored, not an error.
			name:      "resolution to a reserved secret is ignored",
			extension: &withTLSCertificateHook,
			tlsConfig: &ir.TLSConfig{Certificates: []ir.TLSCertificate{
				newExtensionCertificate("reserved-xds_certificate"),
				newExtensionCertificate("reserved-" + SystemTrustStoreSecretName),
				newExtensionCertificate("reserved-envoy-gateway-system/envoy"),
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := &Translator{ControllerNamespace: "envoy-gateway-system"}
			if tt.extension != nil {
				extMgr, closeFunc, err := registry.NewInMemoryManager(tt.extension, &testingExtensionServer{})
				require.NoError(t, err)
				defer closeFunc()
				tr.ExtensionManager = &extMgr
			}

			resolutions, err := tr.resolveExtensionCertificates(tt.tlsConfig)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Empty(t, resolutions)
		})
	}
}

func Test_isReservedSecretName(t *testing.T) {
	tr := &Translator{ControllerNamespace: "envoy-gateway-system"}
	tests := []struct {
		name     string
		sdsName  string
		reserved bool
	}{
		{name: "xds client certificate", sdsName: "xds_certificate", reserved: true},
		{name: "xds trusted CA", sdsName: "xds_trusted_ca", reserved: true},
		{name: "service account token", sdsName: "jwt-sa-bearer", reserved: true},
		{name: "envoy client certificate", sdsName: "envoy-gateway-system/envoy", reserved: true},
		{name: "system trust store", sdsName: SystemTrustStoreSecretName, reserved: true},
		{name: "envoy secret in another namespace", sdsName: "default/envoy", reserved: false},
		{name: "name chosen by the extension", sdsName: "example-provider-cert", reserved: false},
		{name: "listener certificate from a Secret", sdsName: "default/app-cert", reserved: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.reserved, tr.isReservedSecretName(tt.sdsName))
		})
	}
}

// The reserved bootstrap secret names must match the names the bootstrap gives Envoy.
func Test_isReservedSecretName_matchesBootstrap(t *testing.T) {
	tr := &Translator{}
	cfg, err := bootstrap.GetRenderedBootstrapConfig(nil)
	require.NoError(t, err)
	nsModeCfg, err := bootstrap.GetRenderedBootstrapConfig(&bootstrap.RenderBootstrapConfigOptions{GatewayNamespaceMode: true})
	require.NoError(t, err)

	for _, name := range []string{"xds_certificate", "xds_trusted_ca"} {
		assert.Contains(t, cfg, "name: "+name+"\n")
		assert.True(t, tr.isReservedSecretName(name))
	}
	assert.Contains(t, nsModeCfg, "name: jwt-sa-bearer\n")
	assert.True(t, tr.isReservedSecretName("jwt-sa-bearer"))
}

func Test_resolveTCPSocketSettings(t *testing.T) {
	t.Run("case 1: second listener sets all 4 fields", func(t *testing.T) {
		l1 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Address: "0.0.0.0",
				Port:    443,
			},
		}
		l2 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Address: "0.0.0.0",
				Port:    443,
			},
			TCPKeepalive: &ir.TCPKeepalive{
				Probes: new(uint32(5)),
			},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(65536)),
				MaxAcceptPerSocketEvent: new(uint32(64)),
			},
			Timeout: &ir.ClientTimeout{
				TCP: &ir.TCPClientTimeout{
					ConnectionInspectionTimeout: &metav1.Duration{Duration: 5 * time.Second},
				},
			},
		}
		settings := resolveTCPSocketSettings([]*ir.HTTPListener{l1, l2}, nil)
		key := listenerKey{Address: "0.0.0.0", Port: 443}
		res, ok := settings[key]
		require.True(t, ok)
		require.NotNil(t, res.keepalive)
		assert.Equal(t, uint32(5), *res.keepalive.Probes)
		require.NotNil(t, res.connection)
		require.NotNil(t, res.connection.BufferLimitBytes)
		assert.Equal(t, uint32(65536), *res.connection.BufferLimitBytes)
		require.NotNil(t, res.connection.MaxAcceptPerSocketEvent)
		assert.Equal(t, uint32(64), *res.connection.MaxAcceptPerSocketEvent)
		require.NotNil(t, res.timeout)
		require.NotNil(t, res.timeout.TCP)
		require.NotNil(t, res.timeout.TCP.ConnectionInspectionTimeout)
		assert.Equal(t, 5*time.Second, res.timeout.TCP.ConnectionInspectionTimeout.Duration)
	})

	t.Run("case 2: bufferLimit with CRD default maxAcceptPerSocketEvent=1 overridden by explicit non-default", func(t *testing.T) {
		// Test with MaxAcceptPerSocketEvent = 64
		l1 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(65536)),
				MaxAcceptPerSocketEvent: new(uint32(defaultMaxAcceptConnectionsPerSocketEvent)),
			},
		}
		l2 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			Connection: &ir.ClientConnection{
				MaxAcceptPerSocketEvent: new(uint32(64)),
			},
		}
		settings := resolveTCPSocketSettings([]*ir.HTTPListener{l1, l2}, nil)
		res := settings[listenerKey{Address: "0.0.0.0", Port: 443}]
		require.NotNil(t, res.connection)
		require.NotNil(t, res.connection.BufferLimitBytes)
		assert.Equal(t, uint32(65536), *res.connection.BufferLimitBytes)
		require.NotNil(t, res.connection.MaxAcceptPerSocketEvent)
		assert.Equal(t, uint32(64), *res.connection.MaxAcceptPerSocketEvent)

		// Test with MaxAcceptPerSocketEvent = 0 (unlimited)
		l2Unlimited := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			Connection: &ir.ClientConnection{
				MaxAcceptPerSocketEvent: new(uint32(0)),
			},
		}
		settingsUnlimited := resolveTCPSocketSettings([]*ir.HTTPListener{l1, l2Unlimited}, nil)
		resUnlimited := settingsUnlimited[listenerKey{Address: "0.0.0.0", Port: 443}]
		require.NotNil(t, resUnlimited.connection)
		require.NotNil(t, resUnlimited.connection.BufferLimitBytes)
		assert.Equal(t, uint32(65536), *resUnlimited.connection.BufferLimitBytes)
		require.NotNil(t, resUnlimited.connection.MaxAcceptPerSocketEvent)
		assert.Equal(t, uint32(0), *resUnlimited.connection.MaxAcceptPerSocketEvent)
	})

	t.Run("case 3: both listeners configure explicit non-default values, first wins", func(t *testing.T) {
		l1 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			TCPKeepalive:        &ir.TCPKeepalive{Probes: new(uint32(3))},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(65536)),
				MaxAcceptPerSocketEvent: new(uint32(32)),
			},
			Timeout: &ir.ClientTimeout{
				TCP: &ir.TCPClientTimeout{
					ConnectionInspectionTimeout: &metav1.Duration{Duration: 5 * time.Second},
				},
			},
		}
		l2 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			TCPKeepalive:        &ir.TCPKeepalive{Probes: new(uint32(5))},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(131072)),
				MaxAcceptPerSocketEvent: new(uint32(64)),
			},
			Timeout: &ir.ClientTimeout{
				TCP: &ir.TCPClientTimeout{
					ConnectionInspectionTimeout: &metav1.Duration{Duration: 10 * time.Second},
				},
			},
		}
		settings := resolveTCPSocketSettings([]*ir.HTTPListener{l1, l2}, nil)
		res := settings[listenerKey{Address: "0.0.0.0", Port: 443}]
		require.NotNil(t, res.keepalive)
		assert.Equal(t, uint32(3), *res.keepalive.Probes)
		require.NotNil(t, res.connection)
		require.NotNil(t, res.connection.BufferLimitBytes)
		assert.Equal(t, uint32(65536), *res.connection.BufferLimitBytes)
		require.NotNil(t, res.connection.MaxAcceptPerSocketEvent)
		assert.Equal(t, uint32(32), *res.connection.MaxAcceptPerSocketEvent)
		require.NotNil(t, res.timeout)
		require.NotNil(t, res.timeout.TCP)
		require.NotNil(t, res.timeout.TCP.ConnectionInspectionTimeout)
		assert.Equal(t, 5*time.Second, res.timeout.TCP.ConnectionInspectionTimeout.Duration)
	})

	t.Run("case 4: cross-protocol shared port HTTP and TCP listeners", func(t *testing.T) {
		lHTTP := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
		}
		lTCP := &ir.TCPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			TCPKeepalive:        &ir.TCPKeepalive{Probes: new(uint32(7))},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(262144)),
				MaxAcceptPerSocketEvent: new(uint32(16)),
			},
			Timeout: &ir.ClientTimeout{
				TCP: &ir.TCPClientTimeout{
					ConnectionInspectionTimeout: &metav1.Duration{Duration: 3 * time.Second},
				},
			},
		}
		settings := resolveTCPSocketSettings([]*ir.HTTPListener{lHTTP}, []*ir.TCPListener{lTCP})
		res := settings[listenerKey{Address: "0.0.0.0", Port: 443}]
		require.NotNil(t, res.keepalive)
		assert.Equal(t, uint32(7), *res.keepalive.Probes)
		require.NotNil(t, res.connection)
		require.NotNil(t, res.connection.BufferLimitBytes)
		assert.Equal(t, uint32(262144), *res.connection.BufferLimitBytes)
		require.NotNil(t, res.connection.MaxAcceptPerSocketEvent)
		assert.Equal(t, uint32(16), *res.connection.MaxAcceptPerSocketEvent)
		require.NotNil(t, res.timeout)
		require.NotNil(t, res.timeout.TCP)
		require.NotNil(t, res.timeout.TCP.ConnectionInspectionTimeout)
		assert.Equal(t, 3*time.Second, res.timeout.TCP.ConnectionInspectionTimeout.Duration)
	})

	t.Run("case 5: different ports do not interfere", func(t *testing.T) {
		l443 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			TCPKeepalive:        &ir.TCPKeepalive{Probes: new(uint32(3))},
			Connection:          &ir.ClientConnection{BufferLimitBytes: new(uint32(65536))},
		}
		l8443 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 8443},
			TCPKeepalive:        &ir.TCPKeepalive{Probes: new(uint32(9))},
			Connection:          &ir.ClientConnection{BufferLimitBytes: new(uint32(131072))},
		}
		settings := resolveTCPSocketSettings([]*ir.HTTPListener{l443, l8443}, nil)
		res443 := settings[listenerKey{Address: "0.0.0.0", Port: 443}]
		res8443 := settings[listenerKey{Address: "0.0.0.0", Port: 8443}]
		assert.Equal(t, uint32(3), *res443.keepalive.Probes)
		assert.Equal(t, uint32(65536), *res443.connection.BufferLimitBytes)
		assert.Equal(t, uint32(9), *res8443.keepalive.Probes)
		assert.Equal(t, uint32(131072), *res8443.connection.BufferLimitBytes)
	})

	t.Run("case 6: input ClientConnection and ClientTimeout are not mutated in place", func(t *testing.T) {
		conn1 := &ir.ClientConnection{
			BufferLimitBytes: new(uint32(65536)),
		}
		conn2 := &ir.ClientConnection{
			MaxAcceptPerSocketEvent: new(uint32(64)),
		}
		timeout1 := &ir.ClientTimeout{
			TCP: &ir.TCPClientTimeout{
				ConnectionInspectionTimeout: &metav1.Duration{Duration: 5 * time.Second},
			},
		}
		timeout2 := &ir.ClientTimeout{
			TCP: &ir.TCPClientTimeout{
				ConnectionInspectionTimeout: &metav1.Duration{Duration: 10 * time.Second},
			},
		}

		l1 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			Connection:          conn1,
			Timeout:             timeout1,
		}
		l2 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{Address: "0.0.0.0", Port: 443},
			Connection:          conn2,
			Timeout:             timeout2,
		}

		settings := resolveTCPSocketSettings([]*ir.HTTPListener{l1, l2}, nil)
		res := settings[listenerKey{Address: "0.0.0.0", Port: 443}]

		// Assert that input structs were not modified
		assert.Equal(t, uint32(65536), *conn1.BufferLimitBytes)
		assert.Nil(t, conn1.MaxAcceptPerSocketEvent)
		assert.Nil(t, conn2.BufferLimitBytes)
		assert.Equal(t, uint32(64), *conn2.MaxAcceptPerSocketEvent)
		assert.Equal(t, 5*time.Second, timeout1.TCP.ConnectionInspectionTimeout.Duration)
		assert.Equal(t, 10*time.Second, timeout2.TCP.ConnectionInspectionTimeout.Duration)

		// Assert that merged structs are separate copies
		assert.NotSame(t, conn1, res.connection)
		assert.NotSame(t, conn2, res.connection)
		assert.NotSame(t, timeout1, res.timeout)
		assert.NotSame(t, timeout2, res.timeout)
	})
}

func Test_TranslateSharedSocketListenerSettings(t *testing.T) {
	t.Run("scenario A: two HTTPS listeners sharing 0.0.0.0:443", func(t *testing.T) {
		l1 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Name:    "https-1",
				Address: "0.0.0.0",
				Port:    443,
			},
			Hostnames: []string{"foo.example.com"},
			TLS: &ir.TLSConfig{
				ALPNProtocols: []string{"h2", "http/1.1"},
				Certificates: []ir.TLSCertificate{
					{
						Name:        "cert-1",
						Certificate: []byte("cert"),
						PrivateKey:  []byte("key"),
					},
				},
			},
		}
		l2 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Name:    "https-2",
				Address: "0.0.0.0",
				Port:    443,
			},
			Hostnames: []string{"bar.example.com"},
			TLS: &ir.TLSConfig{
				ALPNProtocols: []string{"h2", "http/1.1"},
				Certificates: []ir.TLSCertificate{
					{
						Name:        "cert-2",
						Certificate: []byte("cert"),
						PrivateKey:  []byte("key"),
					},
				},
			},
			TCPKeepalive: &ir.TCPKeepalive{
				Probes: new(uint32(5)),
			},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(65536)),
				MaxAcceptPerSocketEvent: new(uint32(64)),
			},
			Timeout: &ir.ClientTimeout{
				TCP: &ir.TCPClientTimeout{
					ConnectionInspectionTimeout: &metav1.Duration{Duration: 5 * time.Second},
				},
			},
		}
		xdsIR := &ir.Xds{
			HTTP: []*ir.HTTPListener{l1, l2},
		}

		tCtx, err := (&Translator{}).Translate(context.Background(), xdsIR)
		require.NoError(t, err)
		listeners := tCtx.XdsResources[resourcev3.ListenerType]
		require.Len(t, listeners, 1)
		listener := listeners[0].(*listenerv3.Listener)

		require.NotEmpty(t, listener.SocketOptions)
		require.NotNil(t, listener.PerConnectionBufferLimitBytes)
		assert.Equal(t, uint32(65536), listener.PerConnectionBufferLimitBytes.Value)
		require.NotNil(t, listener.MaxConnectionsToAcceptPerSocketEvent)
		assert.Equal(t, uint32(64), listener.MaxConnectionsToAcceptPerSocketEvent.Value)
		require.NotNil(t, listener.ListenerFiltersTimeout)
		assert.Equal(t, 5*time.Second, listener.ListenerFiltersTimeout.AsDuration())
	})

	t.Run("scenario B: HTTPS listener and TCP listener sharing 0.0.0.0:443", func(t *testing.T) {
		l1 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Name:    "https-1",
				Address: "0.0.0.0",
				Port:    443,
			},
			Hostnames: []string{"foo.example.com"},
			TLS: &ir.TLSConfig{
				ALPNProtocols: []string{"h2", "http/1.1"},
				Certificates: []ir.TLSCertificate{
					{
						Name:        "cert-1",
						Certificate: []byte("cert"),
						PrivateKey:  []byte("key"),
					},
				},
			},
		}
		l2 := &ir.TCPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Name:    "tcp-1",
				Address: "0.0.0.0",
				Port:    443,
			},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(131072)),
				MaxAcceptPerSocketEvent: new(uint32(0)),
			},
		}
		xdsIR := &ir.Xds{
			HTTP: []*ir.HTTPListener{l1},
			TCP:  []*ir.TCPListener{l2},
		}

		tCtx, err := (&Translator{}).Translate(context.Background(), xdsIR)
		require.NoError(t, err)
		listeners := tCtx.XdsResources[resourcev3.ListenerType]
		require.Len(t, listeners, 1)
		listener := listeners[0].(*listenerv3.Listener)

		require.NotNil(t, listener.PerConnectionBufferLimitBytes)
		assert.Equal(t, uint32(131072), listener.PerConnectionBufferLimitBytes.Value)
		assert.Nil(t, listener.MaxConnectionsToAcceptPerSocketEvent)
	})

	t.Run("scenario C: first HTTPS sets bufferLimit and default maxAccept=1, second sets maxAccept=32", func(t *testing.T) {
		l1 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Name:    "https-1",
				Address: "0.0.0.0",
				Port:    443,
			},
			Hostnames: []string{"foo.example.com"},
			TLS: &ir.TLSConfig{
				ALPNProtocols: []string{"h2", "http/1.1"},
				Certificates: []ir.TLSCertificate{
					{
						Name:        "cert-1",
						Certificate: []byte("cert"),
						PrivateKey:  []byte("key"),
					},
				},
			},
			Connection: &ir.ClientConnection{
				BufferLimitBytes:        new(uint32(65536)),
				MaxAcceptPerSocketEvent: new(uint32(defaultMaxAcceptConnectionsPerSocketEvent)),
			},
		}
		l2 := &ir.HTTPListener{
			CoreListenerDetails: ir.CoreListenerDetails{
				Name:    "https-2",
				Address: "0.0.0.0",
				Port:    443,
			},
			Hostnames: []string{"bar.example.com"},
			TLS: &ir.TLSConfig{
				ALPNProtocols: []string{"h2", "http/1.1"},
				Certificates: []ir.TLSCertificate{
					{
						Name:        "cert-2",
						Certificate: []byte("cert"),
						PrivateKey:  []byte("key"),
					},
				},
			},
			Connection: &ir.ClientConnection{
				MaxAcceptPerSocketEvent: new(uint32(32)),
			},
		}
		xdsIR := &ir.Xds{
			HTTP: []*ir.HTTPListener{l1, l2},
		}

		tCtx, err := (&Translator{}).Translate(context.Background(), xdsIR)
		require.NoError(t, err)
		listeners := tCtx.XdsResources[resourcev3.ListenerType]
		require.Len(t, listeners, 1)
		listener := listeners[0].(*listenerv3.Listener)

		require.NotNil(t, listener.PerConnectionBufferLimitBytes)
		assert.Equal(t, uint32(65536), listener.PerConnectionBufferLimitBytes.Value)
		require.NotNil(t, listener.MaxConnectionsToAcceptPerSocketEvent)
		assert.Equal(t, uint32(32), listener.MaxConnectionsToAcceptPerSocketEvent.Value)
	})
}
