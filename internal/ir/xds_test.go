// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ir

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

var (
	// HTTPListener
	happyHTTPListener = HTTPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "happy",
			Address: "0.0.0.0",
			Port:    80,
		},
		Hostnames: []string{"example.com"},
		Routes:    []*HTTPRoute{&happyHTTPRoute},
	}
	happyHTTPSListener = HTTPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "happy",
			Address: "0.0.0.0",
			Port:    80,
		},
		Hostnames: []string{"example.com"},
		TLS: &TLSConfig{
			Certificates: []TLSCertificate{{
				Name:        "happy",
				Certificate: []byte{1, 2, 3},
				PrivateKey:  []byte{1, 2, 3},
			}},
		},
		Routes: []*HTTPRoute{&happyHTTPRoute},
	}
	redactedHappyHTTPSListener = HTTPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "happy",
			Address: "0.0.0.0",
			Port:    80,
		},
		Hostnames: []string{"example.com"},
		TLS: &TLSConfig{
			Certificates: []TLSCertificate{{
				Name:        "happy",
				Certificate: []byte{1, 2, 3},
				PrivateKey:  redacted,
			}},
		},
		Routes: []*HTTPRoute{&happyHTTPRoute},
	}
	invalidAddrHTTPListener = HTTPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "invalid-addr",
			Address: "1.0.0",
			Port:    80,
		},
		Hostnames: []string{"example.com"},
		Routes:    []*HTTPRoute{&happyHTTPRoute},
	}
	invalidBackendHTTPListener = HTTPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "invalid-backend-match",
			Address: "0.0.0.0",
			Port:    80,
		},
		Hostnames: []string{"example.com"},
		Routes:    []*HTTPRoute{&invalidBackendHTTPRoute},
	}
	weightedInvalidBackendsHTTPListener = HTTPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "weighted-invalid-backends-match",
			Address: "0.0.0.0",
			Port:    80,
		},
		Hostnames: []string{"example.com"},
		Routes:    []*HTTPRoute{&weightedInvalidBackendsHTTPRoute},
	}
	danglingBackendClusterRefHTTPRoute = HTTPRoute{
		Name:     "dangling-ref",
		Hostname: "example.com",
		Destination: &RouteDestination{
			Name:               "dangling-ref-dest",
			BackendClusterRefs: []*BackendClusterRef{{Name: "does-not-exist"}},
		},
	}
	danglingBackendClusterRefHTTPListener = HTTPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "dangling-ref",
			Address: "0.0.0.0",
			Port:    80,
		},
		Hostnames: []string{"example.com"},
		Routes:    []*HTTPRoute{&danglingBackendClusterRefHTTPRoute},
	}

	// TCPListener
	happyTCPListenerTLSPassthrough = TCPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "happy",
			Address: "0.0.0.0",
			Port:    80,
		},
		Routes: []*TCPRoute{&happyTCPRouteTLSPassthrough},
	}

	happyTCPListenerTLSTerminate = TCPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "happy",
			Address: "0.0.0.0",
			Port:    80,
		},
		Routes: []*TCPRoute{&happyTCPRouteTLSTermination},
	}

	emptySNITCPListenerTLSPassthrough = TCPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "empty-sni",
			Address: "0.0.0.0",
			Port:    80,
		},
		Routes: []*TCPRoute{&emptySNITCPRoute},
	}
	invalidNameTCPListenerTLSPassthrough = TCPListener{
		CoreListenerDetails: CoreListenerDetails{
			Address: "0.0.0.0",
			Port:    80,
		},
		Routes: []*TCPRoute{&happyTCPRouteTLSPassthrough},
	}
	invalidAddrTCPListenerTLSPassthrough = TCPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "invalid-addr",
			Address: "1.0.0",
			Port:    80,
		},
		Routes: []*TCPRoute{&happyTCPRouteTLSPassthrough},
	}
	invalidSNITCPListenerTLSPassthrough = TCPListener{
		CoreListenerDetails: CoreListenerDetails{
			Address: "0.0.0.0",
			Port:    80,
		},
		Routes: []*TCPRoute{&invalidSNITCPRoute},
	}

	// TCPRoute
	happyTCPRouteTLSPassthrough = TCPRoute{
		Name:        "happy-tls-passthrough",
		TLS:         &TLS{TLSInspectorConfig: &TLSInspectorConfig{SNIs: []string{"example.com"}}},
		Destination: &happyRouteDestination,
	}
	happyTCPRouteTLSTermination = TCPRoute{
		Name: "happy-tls-termination",
		TLS: &TLS{Terminate: &TLSConfig{Certificates: []TLSCertificate{{
			Name:        "happy",
			Certificate: []byte("server-cert"),
			PrivateKey:  []byte("priv-key"),
		}}}},
		Destination: &happyRouteDestination,
	}
	emptySNITCPRoute = TCPRoute{
		Name:        "empty-sni",
		Destination: &happyRouteDestination,
	}

	invalidSNITCPRoute = TCPRoute{
		Name:        "invalid-sni",
		TLS:         &TLS{TLSInspectorConfig: &TLSInspectorConfig{SNIs: []string{}}},
		Destination: &happyRouteDestination,
	}

	// UDPListener
	happyUDPListener = UDPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "happy",
			Address: "0.0.0.0",
			Port:    80,
		},
		Route: &happyUDPRoute,
	}
	invalidNameUDPListener = UDPListener{
		CoreListenerDetails: CoreListenerDetails{
			Address: "0.0.0.0",
			Port:    80,
		},
		Route: &happyUDPRoute,
	}
	invalidAddrUDPListener = UDPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "invalid-addr",
			Address: "1.0.0",
			Port:    80,
		},
		Route: &happyUDPRoute,
	}
	invalidPortUDPListenerT = UDPListener{
		CoreListenerDetails: CoreListenerDetails{
			Name:    "invalid-port",
			Address: "0.0.0.0",
			Port:    0,
		},
		Route: &happyUDPRoute,
	}

	// UDPRoute
	happyUDPRoute = UDPRoute{
		Name:        "happy",
		Destination: &happyRouteDestination,
	}

	// HTTPRoute
	happyHTTPRoute = HTTPRoute{
		Name:     "happy",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("example"),
		},
		Destination: &happyRouteDestination,
	}
	invalidBackendHTTPRoute = HTTPRoute{
		Name:     "invalid-backend",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("invalid-backend"),
		},
	}
	weightedInvalidBackendsHTTPRoute = HTTPRoute{
		Name:     "weighted-invalid-backends",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("invalid-backends"),
		},
		Destination: &happyRouteDestination,
	}

	redirectHTTPRoute = HTTPRoute{
		Name:     "redirect",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("redirect"),
		},
		Redirect: &Redirect{
			Scheme:   new("https"),
			Hostname: new("redirect.example.com"),
			Path: &ExtendedHTTPPathModifier{
				HTTPPathModifier: HTTPPathModifier{FullReplace: new("/redirect")},
			},
			Port:       new(uint32(8443)),
			StatusCode: new(int32(301)),
		},
	}
	// A direct response error is used when an invalid filter type is supplied
	invalidFilterHTTPRoute = HTTPRoute{
		Name:     "filter-error",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("filter-error"),
		},
		DirectResponse: &CustomResponse{
			StatusCode: new(uint32(500)),
		},
	}

	redirectFilterInvalidStatus = HTTPRoute{
		Name:     "redirect-bad-status-scheme-nopat",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("redirect"),
		},
		Redirect: &Redirect{
			Scheme:     new("err"),
			Hostname:   new("redirect.example.com"),
			Path:       &ExtendedHTTPPathModifier{},
			Port:       new(uint32(8443)),
			StatusCode: new(int32(305)),
		},
	}
	redirectFilterBadPath = HTTPRoute{
		Name:     "redirect",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("redirect"),
		},
		Redirect: &Redirect{
			Scheme:   new("https"),
			Hostname: new("redirect.example.com"),
			Path: &ExtendedHTTPPathModifier{
				HTTPPathModifier: HTTPPathModifier{
					FullReplace:        new("/redirect"),
					PrefixMatchReplace: new("/redirect"),
				},
			},
			Port:       new(uint32(8443)),
			StatusCode: new(int32(301)),
		},
	}
	directResponseBadStatus = HTTPRoute{
		Name:     "redirect",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("redirect"),
		},
		DirectResponse: &CustomResponse{
			StatusCode: new(uint32(799)),
		},
	}

	urlRewriteHTTPRoute = HTTPRoute{
		Name:     "rewrite",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("rewrite"),
		},
		URLRewrite: &URLRewrite{
			Host: &HTTPHostModifier{
				Name: new("rewrite.example.com"),
			},
			Path: &ExtendedHTTPPathModifier{
				HTTPPathModifier: HTTPPathModifier{
					FullReplace: new("/rewrite"),
				},
			},
		},
	}

	urlRewriteFilterBadPath = HTTPRoute{
		Name:     "rewrite",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("rewrite"),
		},
		URLRewrite: &URLRewrite{
			Host: &HTTPHostModifier{
				Name: new("rewrite.example.com"),
			},
			Path: &ExtendedHTTPPathModifier{
				HTTPPathModifier: HTTPPathModifier{
					FullReplace:        new("/rewrite"),
					PrefixMatchReplace: new("/rewrite"),
				},
			},
		},
	}

	addRequestHeaderHTTPRoute = HTTPRoute{
		Name:     "addheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("addheader"),
		},
		AddRequestHeaders: []AddHeader{
			{
				Name:   "example-header",
				Value:  []string{"example-value"},
				Append: true,
			},
			{
				Name:   "example-header-2",
				Value:  []string{"example-value-2"},
				Append: false,
			},
			{
				Name:   "empty-header",
				Append: false,
			},
		},
	}

	removeRequestHeaderHTTPRoute = HTTPRoute{
		Name:     "remheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("remheader"),
		},
		RemoveRequestHeaders: []string{
			"x-request-header",
			"example-header",
			"another-header",
		},
	}

	addAndRemoveRequestHeadersDupeHTTPRoute = HTTPRoute{
		Name:     "duplicateheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("duplicateheader"),
		},
		AddRequestHeaders: []AddHeader{
			{
				Name:   "example-header",
				Value:  []string{"example-value"},
				Append: true,
			},
			{
				Name:   "example-header",
				Value:  []string{"example-value-2"},
				Append: false,
			},
		},
		RemoveRequestHeaders: []string{
			"x-request-header",
			"example-header",
			"example-header",
		},
	}

	addRequestHeaderEmptyHTTPRoute = HTTPRoute{
		Name:     "addemptyheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("addemptyheader"),
		},
		AddRequestHeaders: []AddHeader{
			{
				Name:   "",
				Value:  []string{"example-value"},
				Append: true,
			},
		},
	}

	addResponseHeaderHTTPRoute = HTTPRoute{
		Name:     "addheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("addheader"),
		},
		AddResponseHeaders: []AddHeader{
			{
				Name:   "example-header",
				Value:  []string{"example-value"},
				Append: true,
			},
			{
				Name:   "example-header-2",
				Value:  []string{"example-value-2"},
				Append: false,
			},
			{
				Name:   "empty-header",
				Append: false,
			},
		},
	}

	removeResponseHeaderHTTPRoute = HTTPRoute{
		Name:     "remheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("remheader"),
		},
		RemoveResponseHeaders: []string{
			"x-request-header",
			"example-header",
			"another-header",
		},
	}

	addAndRemoveResponseHeadersDupeHTTPRoute = HTTPRoute{
		Name:     "duplicateheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("duplicateheader"),
		},
		AddResponseHeaders: []AddHeader{
			{
				Name:   "example-header",
				Value:  []string{"example-value"},
				Append: true,
			},
			{
				Name:   "example-header",
				Value:  []string{"example-value-2"},
				Append: false,
			},
		},
		RemoveResponseHeaders: []string{
			"x-request-header",
			"example-header",
			"example-header",
		},
	}

	addResponseHeaderEmptyHTTPRoute = HTTPRoute{
		Name:     "addemptyheader",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("addemptyheader"),
		},
		AddResponseHeaders: []AddHeader{
			{
				Name:   "",
				Value:  []string{"example-value"},
				Append: true,
			},
		},
	}

	jwtAuthenHTTPRoute = HTTPRoute{
		Name:     "jwtauthen",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("jwtauthen"),
		},
		Security: &SecurityFeatures{
			JWT: &JWT{
				Providers: []JWTProvider{
					{
						Name: "test1",
						RemoteJWKS: &RemoteJWKS{
							URI: "https://test1.local",
						},
					},
				},
			},
		},
	}
	requestMirrorFilter = HTTPRoute{
		Name:     "mirrorfilter",
		Hostname: "*",
		PathMatch: &StringMatch{
			Exact: new("mirrorfilter"),
		},
		Mirrors: []*MirrorPolicy{
			{
				Destination: &happyRouteDestination,
			},
		},
	}

	// RouteDestination
	happyRouteDestination = RouteDestination{
		Name: "happy-dest",
		Settings: []*DestinationSetting{
			{
				Endpoints: []*DestinationEndpoint{
					{
						Host: "10.11.12.13",
						Port: 8080,
					},
				},
			},
		},
	}
)

func TestValidateXds(t *testing.T) {
	tests := []struct {
		name  string
		input Xds
		want  []error
	}{
		{
			name: "happy",
			input: Xds{
				HTTP: []*HTTPListener{&happyHTTPListener},
			},
			want: nil,
		},
		{
			name: "happy tls passthrough",
			input: Xds{
				TCP: []*TCPListener{&happyTCPListenerTLSPassthrough},
			},
			want: nil,
		},
		{
			name: "happy tls terminate",
			input: Xds{
				TCP: []*TCPListener{&happyTCPListenerTLSTerminate},
			},
			want: nil,
		},
		{
			name: "invalid listener",
			input: Xds{
				HTTP: []*HTTPListener{&happyHTTPListener, &invalidAddrHTTPListener},
			},
			want: []error{ErrListenerAddressInvalid},
		},
		{
			name: "invalid backend",
			input: Xds{
				HTTP: []*HTTPListener{&happyHTTPListener, &invalidBackendHTTPListener},
			},
			want: nil,
		},
		{
			name: "weighted invalid backend",
			input: Xds{
				HTTP: []*HTTPListener{&happyHTTPListener, &weightedInvalidBackendsHTTPListener},
			},
			want: nil,
		},
		{
			name: "dangling backend cluster ref",
			input: Xds{
				HTTP: []*HTTPListener{&danglingBackendClusterRefHTTPListener},
			},
			want: []error{ErrBackendClusterRefNotFound},
		},
		{
			name: "backend cluster ref resolves",
			input: Xds{
				HTTP:            []*HTTPListener{&danglingBackendClusterRefHTTPListener},
				BackendClusters: []*BackendCluster{{Name: "does-not-exist", Setting: &DestinationSetting{Name: "does-not-exist"}}},
			},
			want: nil,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				got := (&test.input).Validate()
				for _, w := range test.want {
					require.ErrorContains(t, got, w.Error())
				}
			}
		})
	}
}

func TestExtensionBackendValidation(t *testing.T) {
	x := &Xds{HTTP: []*HTTPListener{happyHTTPListener.DeepCopy()}}
	x.HTTP[0].Routes[0].EnvoyExtensions = &EnvoyExtensionFeatures{Backends: map[string]string{"resolver": "callout"}}
	require.ErrorIs(t, x.Validate(), ErrExtensionBackendRefNotFound)
	x.ExtensionBackends = []*ExtensionBackend{{RouteDestination: RouteDestination{Name: "callout"}}}
	require.NoError(t, x.Validate())
	x.ExtensionBackends[0].Name = ""
	require.ErrorIs(t, x.Validate(), ErrDestinationNameEmpty)
}

func TestTLSCertificateValidateDistinguishesMissingSDSFields(t *testing.T) {
	tests := []struct {
		name string
		sds  *SDSConfig
		want error
	}{
		{
			name: "scheme",
			sds:  &SDSConfig{SecretName: "listener", Address: "/var/run/sds.sock"},
			want: ErrTLSSDSSchemeEmpty,
		},
		{
			name: "address",
			sds:  &SDSConfig{SecretName: "listener", Scheme: "unix"},
			want: ErrTLSSDSAddressEmpty,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := (&TLSCertificate{SDS: test.sds}).Validate()

			require.ErrorIs(t, err, test.want)
		})
	}
}

func TestValidateHTTPListener(t *testing.T) {
	tests := []struct {
		name  string
		input HTTPListener
		want  []error
	}{
		{
			name:  "happy",
			input: happyHTTPListener,
			want:  nil,
		},
		{
			name: "invalid name",
			input: HTTPListener{
				CoreListenerDetails: CoreListenerDetails{
					Address: "0.0.0.0",
					Port:    80,
				},
				Hostnames: []string{"example.com"},
				Routes:    []*HTTPRoute{&happyHTTPRoute},
			},
			want: []error{ErrListenerNameEmpty},
		},
		{
			name:  "invalid addr",
			input: invalidAddrHTTPListener,
			want:  []error{ErrListenerAddressInvalid},
		},
		{
			name: "invalid port and hostnames",
			input: HTTPListener{
				CoreListenerDetails: CoreListenerDetails{
					Name:    "invalid-port-and-hostnames",
					Address: "1.0.0",
				},
				Routes: []*HTTPRoute{&happyHTTPRoute},
			},
			want: []error{ErrListenerPortInvalid, ErrHTTPListenerHostnamesEmpty},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				got := (&test.input).Validate()
				for _, w := range test.want {
					require.ErrorContains(t, got, w.Error())
				}
			}
		})
	}
}

func TestValidateTCPListener(t *testing.T) {
	tests := []struct {
		name  string
		input TCPListener
		want  []error
	}{
		{
			name:  "tls passthrough happy",
			input: happyTCPListenerTLSPassthrough,
			want:  nil,
		},
		{
			name:  "tls terminate happy",
			input: happyTCPListenerTLSTerminate,
			want:  nil,
		},
		{
			name:  "tcp empty SNIs",
			input: emptySNITCPListenerTLSPassthrough,
			want:  nil,
		},
		{
			name:  "tls passthrough invalid name",
			input: invalidNameTCPListenerTLSPassthrough,
			want:  []error{ErrListenerNameEmpty},
		},
		{
			name:  "tls passthrough invalid addr",
			input: invalidAddrTCPListenerTLSPassthrough,
			want:  []error{ErrListenerAddressInvalid},
		},
		{
			name:  "tls passthrough empty SNIs",
			input: invalidSNITCPListenerTLSPassthrough,
			want:  []error{ErrTCPRouteSNIsEmpty},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				got := (&test.input).Validate()
				for _, w := range test.want {
					require.ErrorContains(t, got, w.Error())
				}
			}
		})
	}
}

func TestValidateTLSListenerConfig(t *testing.T) {
	tests := []struct {
		name    string
		input   TLSConfig
		want    error
		wantErr bool
	}{
		{
			name: "happy",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					Certificate: []byte("server-cert"),
					PrivateKey:  []byte("priv-key"),
				}},
			},
			want: nil,
		},
		{
			name: "SDS happy",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					SDS: &SDSConfig{
						SecretName: "default",
						Scheme:     "unix",
						Address:    "/var/run/secrets/workload-spiffe-uds/socket",
					},
				}},
			},
			want: nil,
		},
		{
			name: "SDS with inline certificate and private key",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					SDS: &SDSConfig{
						SecretName: "default",
						Scheme:     "unix",
						Address:    "/var/run/secrets/workload-spiffe-uds/socket",
					},
					Certificate: []byte("server-cert"),
					PrivateKey:  []byte("priv-key"),
				}},
			},
			want: ErrTLSCertificateMultipleSources,
		},
		{
			name: "SDS with inline OCSP staple",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					SDS: &SDSConfig{
						SecretName: "default",
						Scheme:     "unix",
						Address:    "/var/run/secrets/workload-spiffe-uds/socket",
					},
					OCSPStaple: []byte("ocsp-staple"),
				}},
			},
			want: ErrTLSCertificateMultipleSources,
		},
		{
			name: "SDS empty",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					SDS: &SDSConfig{},
				}},
			},
			wantErr: true,
		},
		{
			name: "SDS missing URL",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					SDS: &SDSConfig{SecretName: "default"},
				}},
			},
			wantErr: true,
		},
		{
			name: "SDS missing secret name",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					SDS: &SDSConfig{Scheme: "unix", Address: "/x"},
				}},
			},
			wantErr: true,
		},
		{
			name: "invalid server cert",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					PrivateKey: []byte("priv-key"),
				}},
			},
			want: ErrTLSCertEmpty,
		},
		{
			name: "invalid private key",
			input: TLSConfig{
				Certificates: []TLSCertificate{{
					Certificate: []byte("server-cert"),
				}},
			},
			want: ErrTLSPrivateKey,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.wantErr {
				require.Error(t, (&test.input).Validate())
				return
			}
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				require.EqualError(t, test.input.Validate(), test.want.Error())
			}
		})
	}
}

func TestValidateUDPListener(t *testing.T) {
	tests := []struct {
		name  string
		input UDPListener
		want  []error
	}{
		{
			name:  "udp happy",
			input: happyUDPListener,
			want:  nil,
		},
		{
			name:  "udp invalid name",
			input: invalidNameUDPListener,
			want:  []error{ErrListenerNameEmpty},
		},
		{
			name:  "udp invalid addr",
			input: invalidAddrUDPListener,
			want:  []error{ErrListenerAddressInvalid},
		},
		{
			name:  "udp invalid port",
			input: invalidPortUDPListenerT,
			want:  []error{ErrListenerPortInvalid},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				got := (&test.input).Validate()
				for _, w := range test.want {
					require.ErrorContains(t, got, w.Error())
				}
			}
		})
	}
}

func TestValidateHTTPRoute(t *testing.T) {
	tests := []struct {
		name  string
		input HTTPRoute
		want  []error
	}{
		{
			name:  "happy",
			input: happyHTTPRoute,
			want:  nil,
		},
		{
			name: "invalid name",
			input: HTTPRoute{
				Hostname: "*",
				PathMatch: &StringMatch{
					Exact: new("example"),
				},
				Destination: &happyRouteDestination,
			},
			want: []error{ErrRouteNameEmpty},
		},
		{
			name: "invalid hostname",
			input: HTTPRoute{
				Name: "invalid hostname",
				PathMatch: &StringMatch{
					Exact: new("example"),
				},
				Destination: &happyRouteDestination,
			},
			want: []error{ErrHTTPRouteHostnameEmpty},
		},
		{
			name:  "invalid backend",
			input: invalidBackendHTTPRoute,
			want:  nil,
		},
		{
			name:  "weighted invalid backends",
			input: weightedInvalidBackendsHTTPRoute,
			want:  nil,
		},
		{
			name: "empty name and invalid match",
			input: HTTPRoute{
				Hostname:      "*",
				HeaderMatches: []*StringMatch{new(StringMatch{})},
				Destination:   &happyRouteDestination,
			},
			want: []error{ErrRouteNameEmpty, ErrStringMatchConditionInvalid},
		},
		{
			name:  "redirect-httproute",
			input: redirectHTTPRoute,
			want:  nil,
		},
		{
			name:  "filter-error-httproute",
			input: invalidFilterHTTPRoute,
			want:  nil,
		},
		{
			name:  "redirect-bad-status-scheme-nopath",
			input: redirectFilterInvalidStatus,
			want:  []error{ErrRedirectUnsupportedStatus, ErrRedirectUnsupportedScheme, ErrHTTPPathModifierNoReplace},
		},
		{
			name:  "redirect-bad-path",
			input: redirectFilterBadPath,
			want:  []error{ErrHTTPPathModifierDoubleReplace},
		},
		{
			name:  "direct-response-bad-status",
			input: directResponseBadStatus,
			want:  []error{ErrDirectResponseStatusInvalid},
		},
		{
			name:  "rewrite-httproute",
			input: urlRewriteHTTPRoute,
			want:  nil,
		},
		{
			name:  "rewrite-bad-path",
			input: urlRewriteFilterBadPath,
			want:  []error{ErrHTTPPathModifierDoubleReplace},
		},
		{
			name:  "add-request-headers-httproute",
			input: addRequestHeaderHTTPRoute,
			want:  nil,
		},
		{
			name:  "remove-request-headers-httproute",
			input: removeRequestHeaderHTTPRoute,
			want:  nil,
		},
		{
			name:  "add-remove-request-headers-duplicate",
			input: addAndRemoveRequestHeadersDupeHTTPRoute,
			want:  []error{ErrAddHeaderDuplicate, ErrRemoveHeaderDuplicate},
		},
		{
			name:  "add-request-header-empty",
			input: addRequestHeaderEmptyHTTPRoute,
			want:  []error{ErrAddHeaderEmptyName},
		},
		{
			name:  "add-response-headers-httproute",
			input: addResponseHeaderHTTPRoute,
			want:  nil,
		},
		{
			name:  "remove-response-headers-httproute",
			input: removeResponseHeaderHTTPRoute,
			want:  nil,
		},
		{
			name:  "add-remove-response-headers-duplicate",
			input: addAndRemoveResponseHeadersDupeHTTPRoute,
			want:  []error{ErrAddHeaderDuplicate, ErrRemoveHeaderDuplicate},
		},
		{
			name:  "add-response-header-empty",
			input: addResponseHeaderEmptyHTTPRoute,
			want:  []error{ErrAddHeaderEmptyName},
		},
		{
			name:  "jwt-authen-httproute",
			input: jwtAuthenHTTPRoute,
		},
		{
			name:  "mirror-filter",
			input: requestMirrorFilter,
			want:  nil,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				got := (&test.input).Validate()
				for _, w := range test.want {
					require.ErrorContains(t, got, w.Error())
				}
			}
		})
	}
}

func TestValidateTCPRoute(t *testing.T) {
	tests := []struct {
		name  string
		input TCPRoute
		want  []error
	}{
		{
			name:  "tls passthrough happy",
			input: happyTCPRouteTLSPassthrough,
			want:  nil,
		},
		{
			name:  "tls terminatation happy",
			input: happyTCPRouteTLSTermination,
			want:  nil,
		},
		{
			name:  "empty sni",
			input: emptySNITCPRoute,
			want:  nil,
		},
		{
			name:  "invalid sni",
			input: invalidSNITCPRoute,
			want:  []error{ErrTCPRouteSNIsEmpty},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				got := (&test.input).Validate()
				for _, w := range test.want {
					assert.ErrorContains(t, got, w.Error())
				}
			}
		})
	}
}

func TestRouteDestination_NeedsClusterPerSetting(t *testing.T) {
	tests := []struct {
		name     string
		input    RouteDestination
		expected bool
	}{
		{
			name: "single cluster",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
					},
				},
			},
			expected: false,
		},
		{
			name: "cluster per setting mixed endpoints",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
					},
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.0.1.2",
								Port: 8080,
							},
						},
						AddressType: new(IP),
					},
				},
			},
			expected: true,
		},
		{
			name: "cluster per setting has zone aware routing more than one setting",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
						PreferLocal: &PreferLocalZone{
							Force: &ForceLocalZone{MinEndpointsInZoneThreshold: new(uint32(1))},
						},
					},
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example1.com",
								Port: 8082,
							},
						},
						AddressType: new(FQDN),
					},
				},
			},
			expected: true,
		},
		{
			name: "cluster per setting has zone aware routing one setting",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
						PreferLocal: &PreferLocalZone{
							Force: &ForceLocalZone{MinEndpointsInZoneThreshold: new(uint32(1))},
						},
					},
				},
			},
			expected: false,
		},
		{
			name: "cluster per setting has filters",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
						Filters:     &DestinationFilters{},
					},
				},
			},
			expected: true,
		},
		{
			name: "cluster per setting mixed upstream protocol requirements",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.0.1.1",
								Port: 8080,
							},
						},
						AddressType:        new(IP),
						Protocol:           HTTP,
						ForceHTTP1Upstream: true,
					},
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.0.1.2",
								Port: 8080,
							},
						},
						AddressType: new(IP),
						Protocol:    HTTP2,
					},
				},
			},
			expected: true,
		},
		{
			name: "single cluster compatible websocket and http backends",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.0.1.1",
								Port: 8080,
							},
						},
						AddressType:        new(IP),
						Protocol:           HTTP,
						ForceHTTP1Upstream: true,
					},
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.0.1.2",
								Port: 8080,
							},
						},
						AddressType: new(IP),
						Protocol:    HTTP,
					},
				},
			},
			expected: false,
		},
		{
			name: "single cluster compatible http2 and grpc backends",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.0.1.1",
								Port: 8080,
							},
						},
						AddressType: new(IP),
						Protocol:    HTTP2,
					},
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.0.1.2",
								Port: 8080,
							},
						},
						AddressType: new(IP),
						Protocol:    GRPC,
					},
				},
			},
			expected: false,
		},
		{
			name: "cluster per setting mixed auto sni",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
						TLS: &TLSUpstreamConfig{
							AutoSNIFromEndpointHostname: true,
						},
					},
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "other.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
						TLS:         &TLSUpstreamConfig{},
					},
				},
			},
			expected: true,
		},
		{
			name: "single cluster all auto sni from upstream host",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
						TLS: &TLSUpstreamConfig{
							AutoSNIFromEndpointHostname: true,
						},
					},
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "other.com",
								Port: 8080,
							},
						},
						AddressType: new(FQDN),
						TLS: &TLSUpstreamConfig{
							AutoSNIFromEndpointHostname: true,
						},
					},
				},
			},
			expected: false,
		},
		{
			name: "cluster per setting shared ip endpoint with different tls",
			input: RouteDestination{
				Name: "shared endpoint",
				Settings: []*DestinationSetting{
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{SNI: new("a.example.com")},
					},
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{SNI: new("b.example.com")},
					},
				},
			},
			expected: true,
		},
		{
			name: "cluster per setting shared ip endpoint with and without tls",
			input: RouteDestination{
				Name: "shared endpoint",
				Settings: []*DestinationSetting{
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{SNI: new("a.example.com")},
					},
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443}},
						AddressType: new(IP),
						TLS:         nil,
					},
				},
			},
			expected: true,
		},
		{
			name: "single cluster shared ip endpoint with same tls",
			input: RouteDestination{
				Name: "shared endpoint",
				Settings: []*DestinationSetting{
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{SNI: new("a.example.com")},
					},
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{SNI: new("a.example.com")},
					},
				},
			},
			expected: false,
		},
		{
			name: "cluster per setting shared ip endpoint with different hostnames and same tls",
			input: RouteDestination{
				Name: "shared endpoint",
				Settings: []*DestinationSetting{
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443, Hostname: new("a.example.com")}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{AutoSNIFromEndpointHostname: true},
					},
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443, Hostname: new("b.example.com")}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{AutoSNIFromEndpointHostname: true},
					},
				},
			},
			expected: true,
		},
		{
			name: "single cluster shared ip endpoint with same hostname and same tls",
			input: RouteDestination{
				Name: "shared endpoint",
				Settings: []*DestinationSetting{
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443, Hostname: new("a.example.com")}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{AutoSNIFromEndpointHostname: true},
					},
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443, Hostname: new("a.example.com")}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{AutoSNIFromEndpointHostname: true},
					},
				},
			},
			expected: false,
		},
		{
			name: "single cluster different ip endpoints with different tls",
			input: RouteDestination{
				Name: "shared endpoint",
				Settings: []*DestinationSetting{
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.2", Port: 8443}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{SNI: new("a.example.com")},
					},
					{
						Endpoints:   []*DestinationEndpoint{{Host: "10.0.1.3", Port: 8443}},
						AddressType: new(IP),
						TLS:         &TLSUpstreamConfig{SNI: new("b.example.com")},
					},
				},
			},
			expected: false,
		},
		{
			name: "single cluster shared fqdn endpoint with different tls",
			input: RouteDestination{
				Name: "shared endpoint",
				Settings: []*DestinationSetting{
					{
						Endpoints:   []*DestinationEndpoint{{Host: "example.com", Port: 8443}},
						AddressType: new(FQDN),
						TLS:         &TLSUpstreamConfig{SNI: new("a.example.com")},
					},
					{
						Endpoints:   []*DestinationEndpoint{{Host: "example.com", Port: 8443}},
						AddressType: new(FQDN),
						TLS:         &TLSUpstreamConfig{SNI: new("b.example.com")},
					},
				},
			},
			expected: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.expected, test.input.NeedsClusterPerSetting())
		})
	}
}

func TestValidateDestinationEndpointHostname(t *testing.T) {
	tests := []struct {
		name  string
		input DestinationEndpoint
		want  error
	}{
		{
			name: "valid hostname",
			input: DestinationEndpoint{
				Host: "example.com",
				Port: 8080,
			},
			want: nil,
		},
		{
			name: "valid hostname with trailing dot",
			input: DestinationEndpoint{
				Host: "example.com.",
				Port: 8080,
			},
			want: nil,
		},
		{
			name: "multiple trailing dots",
			input: DestinationEndpoint{
				Host: "example.com..",
				Port: 8080,
			},
			want: ErrDestEndpointHostInvalid,
		},
		{
			name: "empty label",
			input: DestinationEndpoint{
				Host: "example..com.",
				Port: 8080,
			},
			want: ErrDestEndpointHostInvalid,
		},
		{
			name: "root hostname",
			input: DestinationEndpoint{
				Host: ".",
				Port: 8080,
			},
			want: ErrDestEndpointHostInvalid,
		},
		{
			name: "valid IPv6",
			input: DestinationEndpoint{
				Host: "2001:db8::1",
				Port: 8080,
			},
			want: nil,
		},
		{
			name: "IPv6 with trailing dot",
			input: DestinationEndpoint{
				Host: "2001:db8::1.",
				Port: 8080,
			},
			want: ErrDestEndpointHostInvalid,
		},
		{
			name: "trailing whitespace",
			input: DestinationEndpoint{
				Host: "example.com ",
				Port: 8080,
			},
			want: ErrDestEndpointHostInvalid,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			originalHost := test.input.Host
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				require.EqualError(t, test.input.Validate(), test.want.Error())
			}
			require.Equal(t, originalHost, test.input.Host)
		})
	}
}

func TestValidateRouteDestination(t *testing.T) {
	tests := []struct {
		name  string
		input RouteDestination
		want  error
	}{
		{
			name:  "happy",
			input: happyRouteDestination,
			want:  nil,
		},
		{
			name: "valid hostname",
			input: RouteDestination{
				Name: "valid hostname",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com",
								Port: 8080,
							},
						},
					},
				},
			},
			want: nil,
		},
		{
			name: "valid ip",
			input: RouteDestination{
				Name: "valid ip",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "1.2.3.4",
								Port: 8080,
							},
						},
					},
				},
			},
			want: nil,
		},
		{
			name: "invalid address",
			input: RouteDestination{
				Name: "invalid address",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "example.com::foo.bar",
								Port: 8080,
							},
						},
					},
				},
			},
			want: ErrDestEndpointHostInvalid,
		},
		{
			name: "missing ip",
			input: RouteDestination{
				Name: "missing ip",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Port: 8080,
							},
						},
					},
				},
			},
			want: ErrDestEndpointHostInvalid,
		},
		{
			name: "missing port",
			input: RouteDestination{
				Name: "missing port",
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.11.12.13",
							},
						},
					},
				},
			},
			want: ErrDestEndpointPortInvalid,
		},
		{
			name: "missing name",
			input: RouteDestination{
				Settings: []*DestinationSetting{
					{
						Endpoints: []*DestinationEndpoint{
							{
								Host: "10.11.12.13",
								Port: 8080,
							},
						},
					},
				},
			},
			want: ErrDestinationNameEmpty,
		},
		{
			name: "valid single backend cluster ref",
			input: RouteDestination{
				Name: "single-bc",
				BackendClusterRefs: []*BackendClusterRef{{
					Name: "bc-1",
				}},
			},
			want: nil,
		},
		{
			name: "valid multiple backend cluster refs",
			input: RouteDestination{
				Name: "multi-bc",
				BackendClusterRefs: []*BackendClusterRef{
					{Name: "bc-1"},
					{Name: "bc-2"},
				},
			},
			want: nil,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				require.EqualError(t, test.input.Validate(), test.want.Error())
			}
		})
	}
}

func TestValidateBackendCluster(t *testing.T) {
	tests := []struct {
		name  string
		input BackendCluster
		want  error
	}{
		{
			name: "happy",
			input: BackendCluster{
				Name:    "bc-1",
				Setting: &DestinationSetting{},
			},
			want: nil,
		},
		{
			name: "missing name",
			input: BackendCluster{
				Setting: &DestinationSetting{},
			},
			want: ErrDestinationNameEmpty,
		},
		{
			name: "dynamic resolver is invalid",
			input: BackendCluster{
				Name:    "bc-1",
				Setting: &DestinationSetting{IsDynamicResolver: true},
			},
			want: ErrBackendClusterMergedDynamicResolver,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				require.EqualError(t, test.input.Validate(), test.want.Error())
			}
		})
	}
}

func TestValidateStringMatch(t *testing.T) {
	tests := []struct {
		name  string
		input StringMatch
		want  error
	}{
		{
			name: "happy exact",
			input: StringMatch{
				Exact: new("example"),
			},
			want: nil,
		},
		{
			name: "happy distinct",
			input: StringMatch{
				Distinct: true,
				Name:     "example",
			},
			want: nil,
		},
		{
			name:  "no fields set",
			input: StringMatch{},
			want:  ErrStringMatchConditionInvalid,
		},
		{
			name: "multiple fields set",
			input: StringMatch{
				Exact:  new("example"),
				Name:   "example",
				Prefix: new("example"),
			},
			want: ErrStringMatchConditionInvalid,
		},
		{
			name: "both invert and distinct fields are set",
			input: StringMatch{
				Distinct: true,
				Name:     "example",
				Invert:   new(true),
			},
			want: ErrStringMatchInvertDistinctInvalid,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				require.EqualError(t, test.input.Validate(), test.want.Error())
			}
		})
	}
}

func TestValidateLoadBalancer(t *testing.T) {
	tests := []struct {
		name  string
		input LoadBalancer
		want  error
	}{
		{
			name: "random",
			input: LoadBalancer{
				Random: &Random{},
			},
			want: nil,
		},
		{
			name: "consistent hash with source IP hash policy",
			input: LoadBalancer{
				ConsistentHash: &ConsistentHash{
					SourceIP: new(true),
				},
			},
			want: nil,
		},
		{
			name: "consistent hash with header hash policy",
			input: LoadBalancer{
				ConsistentHash: &ConsistentHash{
					Headers: []*egv1a1.Header{
						{
							Name: "name",
						},
					},
				},
			},
			want: nil,
		},
		{
			name: "least request and random set",
			input: LoadBalancer{
				Random:       &Random{},
				LeastRequest: &LeastRequest{},
			},
			want: ErrLoadBalancerInvalid,
		},
		{
			name: "backend utilization set",
			input: LoadBalancer{
				BackendUtilization: &BackendUtilization{
					BlackoutPeriod:                     MetaV1DurationPtr(30 * time.Second),
					WeightExpirationPeriod:             MetaV1DurationPtr(10 * time.Second),
					WeightUpdatePeriod:                 MetaV1DurationPtr(1 * time.Second),
					MetricNamesForComputingUtilization: []string{"named_metrics.foo"},
				},
			},
		},
	}
	for i := range tests {
		test := tests[i]
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				require.EqualError(t, test.input.Validate(), test.want.Error())
			}
		})
	}
}

func TestRedaction(t *testing.T) {
	tests := []struct {
		name    string
		input   Xds
		want    *Xds
		wantStr string
	}{
		{
			name:  "empty",
			input: Xds{},
			want:  &Xds{},
		},
		{
			name: "http",
			input: Xds{
				HTTP: []*HTTPListener{&happyHTTPListener},
			},
			want: &Xds{
				HTTP: []*HTTPListener{&happyHTTPListener},
			},
		},
		{
			name: "https",
			input: Xds{
				HTTP: []*HTTPListener{&happyHTTPSListener},
			},
			want: &Xds{
				HTTP: []*HTTPListener{&redactedHappyHTTPSListener},
			},
		},
		{
			name: "explicit string check",
			input: Xds{
				GlobalResources: &GlobalResources{
					EnvoyClientCertificate: &TLSCertificate{
						Name:        "test",
						Certificate: []byte("Certificate"),
						PrivateKey:  PrivateBytes([]byte("PrivateBytes")),
					},
				},
				HTTP: []*HTTPListener{{
					TLS: &TLSConfig{
						Certificates: []TLSCertificate{{
							Name:        "server",
							Certificate: []byte("---"),
							PrivateKey:  []byte("secret"),
						}},
						ClientCertificates: []TLSCertificate{{
							Name:        "client",
							Certificate: []byte("---"),
							PrivateKey:  []byte("secret"),
						}},
					},
					Routes: []*HTTPRoute{{
						Security: &SecurityFeatures{
							OIDC: &OIDC{
								ClientSecret: []byte("secret"),
								HMACSecret:   []byte("secret"),
							},
							APIKeyAuth: &APIKeyAuth{
								Credentials: []APIKeyCredential{{Client: []byte("client-id"), Key: []byte("secret")}},
							},
							BasicAuth: &BasicAuth{
								Users: []byte("secret"),
							},
							ExtAuth: &ExtAuth{
								ContextExtensions: []*ContextExtention{{Name: "key", Value: []byte("secret")}},
							},
						},
					}},
				}},
			},
			wantStr: `{"http":[{"name":"","address":"","port":0,"hostnames":null,` +
				`"tls":{` +
				`"certificates":[{"name":"server","certificate":"LS0t","privateKey":"[redacted]"}],` +
				`"clientCertificates":[{"name":"client","certificate":"LS0t","privateKey":"[redacted]"}],` +
				`"alpnProtocols":null},` +
				`"routes":[{` +
				`"name":"","hostname":"","isHTTP2":false,"security":{` +
				`"oidc":{"name":"","provider":{"authorizationEndpoint":"","tokenEndpoint":""},"clientID":"","clientSecret":"[redacted]","hmacSecret":"[redacted]"},` +
				`"apiKeyAuth":{"credentials":[{"client":"[redacted]","key":"[redacted]"}],"extractFrom":null},` +
				`"basicAuth":{"name":"","users":"[redacted]"},` +
				`"extAuth":{"name":"","contextExtensions":[{"name":"key","value":"[redacted]"}]}` +
				`}}],` +
				`"path":{"mergeSlashes":false,"escapedSlashesAction":""}}],` +
				`"globalResources":{"envoyClientCertificate":{"name":"test","certificate":"Q2VydGlmaWNhdGU=","privateKey":"[redacted]"}}}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.want != nil {
				if test.wantStr != "" {
					t.Fatalf("Don't set both want and wantStr")
				}
				wantJSON, err := json.Marshal(test.want)
				require.NoError(t, err)
				test.wantStr = string(wantJSON)
			}
			assert.Equal(t, test.wantStr, test.input.JSONString())
		})
	}
}

func TestValidateHealthCheck(t *testing.T) {
	tests := []struct {
		name  string
		input HealthCheck
		want  error
	}{
		{
			name: "invalid timeout",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Duration(0)),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				}, &OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckTimeoutInvalid,
		},
		{
			name: "invalid panic threshold",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Duration(3)),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				}, &OutlierDetection{},
				new(uint32(200)),
			},
			want: ErrPanicThresholdInvalid,
		},
		{
			name: "invalid interval",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Duration(0)),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodGet),
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckIntervalInvalid,
		},
		{
			name: "invalid initial jitter",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					InitialJitter:      new(gwapiv1.Duration("-1s")),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodGet),
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckInitialJitterInvalid,
		},
		{
			name: "invalid unhealthy threshold",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(0)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodPatch),
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckUnhealthyThresholdInvalid,
		},
		{
			name: "invalid healthy threshold",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(0)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodPost),
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckHealthyThresholdInvalid,
		},
		{
			name: "http-health-check: empty host",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Path:             "/healthz",
						Method:           new(http.MethodPut),
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
		},
		{
			name: "http-health-check: invalid path",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "",
						Method:           new(http.MethodPut),
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHCHTTPPathInvalid,
		},
		{
			name: "http-health-check: invalid method",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodConnect),
						ExpectedStatuses: []HTTPStatus{200, 400},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHCHTTPMethodInvalid,
		},
		{
			name: "http-health-check: invalid expected-statuses",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodDelete),
						ExpectedStatuses: []HTTPStatus{},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHCHTTPExpectedStatusesInvalid,
		},
		{
			name: "http-health-check: invalid range",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodHead),
						ExpectedStatuses: []HTTPStatus{100, 600},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHTTPStatusInvalid,
		},
		{
			name: "http-health-check: invalid retriable-statuses range",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:              "*",
						Path:              "/healthz",
						Method:            new(http.MethodHead),
						ExpectedStatuses:  []HTTPStatus{200},
						RetriableStatuses: []HTTPStatus{503, 600},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHTTPStatusInvalid,
		},
		{
			name: "http-health-check: valid retriable-statuses",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:              "*",
						Path:              "/healthz",
						Method:            new(http.MethodGet),
						ExpectedStatuses:  []HTTPStatus{200},
						RetriableStatuses: []HTTPStatus{503, 429},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: nil,
		},
		{
			name: "http-health-check: invalid expected-responses",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodOptions),
						ExpectedStatuses: []HTTPStatus{200, 300},
						ExpectedResponse: &HealthCheckPayload{
							Text:   new("foo"),
							Binary: []byte{'f', 'o', 'o'},
						},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckPayloadInvalid,
		},
		{
			name: "http-health-check: invalid send payload",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					HTTP: &HTTPHealthChecker{
						Host:             "*",
						Path:             "/healthz",
						Method:           new(http.MethodPost),
						ExpectedStatuses: []HTTPStatus{200, 300},
						RequestBody: &HealthCheckPayload{
							Text:   new("foo"),
							Binary: []byte{'f', 'o', 'o'},
						},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckPayloadInvalid,
		},
		{
			name: "tcp-health-check: invalid send payload",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					TCP: &TCPHealthChecker{
						Send: &HealthCheckPayload{
							Text:   new("foo"),
							Binary: []byte{'f', 'o', 'o'},
						},
						Receive: &HealthCheckPayload{
							Text: new("foo"),
						},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckPayloadInvalid,
		},
		{
			name: "tcp-health-check: invalid receive payload",
			input: HealthCheck{
				&ActiveHealthCheck{
					Timeout:            MetaV1DurationPtr(time.Second),
					Interval:           MetaV1DurationPtr(time.Second),
					UnhealthyThreshold: new(uint32(3)),
					HealthyThreshold:   new(uint32(3)),
					TCP: &TCPHealthChecker{
						Send: &HealthCheckPayload{
							Text: new("foo"),
						},
						Receive: &HealthCheckPayload{
							Text:   new("foo"),
							Binary: []byte{'f', 'o', 'o'},
						},
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckPayloadInvalid,
		},
		{
			name: "OutlierDetection invalid interval",
			input: HealthCheck{
				&ActiveHealthCheck{},
				&OutlierDetection{
					Interval:         MetaV1DurationPtr(time.Duration(0)),
					BaseEjectionTime: MetaV1DurationPtr(time.Second),
				},
				new(uint32(10)),
			},
			want: ErrOutlierDetectionIntervalInvalid,
		},
		{
			name: "OutlierDetection invalid BaseEjectionTime",
			input: HealthCheck{
				&ActiveHealthCheck{},
				&OutlierDetection{
					Interval:         MetaV1DurationPtr(time.Second),
					BaseEjectionTime: MetaV1DurationPtr(time.Duration(0)),
				},
				new(uint32(10)),
			},
			want: ErrOutlierDetectionBaseEjectionTimeInvalid,
		},
		{
			name: "HealthCheckOverrides invalid port",
			input: HealthCheck{
				&ActiveHealthCheck{
					Overrides: &HealthCheckOverrides{
						Port: uint32(65536),
					},
				},
				&OutlierDetection{},
				new(uint32(10)),
			},
			want: ErrHealthCheckOverridesPortInvalid,
		},
	}
	for i := range tests {
		test := tests[i]
		t.Run(test.name, func(t *testing.T) {
			if test.want == nil {
				require.NoError(t, (&test.input).Validate())
			} else {
				require.EqualError(t, test.input.Validate(), test.want.Error())
			}
		})
	}
}

func TestJSONPatchOperationValidation(t *testing.T) {
	tests := []struct {
		name  string
		input JSONPatchOperation
		want  *string
	}{
		{
			name: "no path or jsonpath",
			input: JSONPatchOperation{
				Op: TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("remove")),
			},
			want: new("a patch operation must specify a path or jsonPath"),
		},
		{
			name: "replace with from",
			input: JSONPatchOperation{
				Op:       TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("replace")),
				JSONPath: new("$.some.json[@?name=='lala'].key"),
				Value: &apiextensionsv1.JSON{
					Raw: []byte{},
				},
				From: new("/some/from"),
			},
			want: new("the replace operation doesn't support a from attribute"),
		},
		{
			name: "add with no value",
			input: JSONPatchOperation{
				Op:       TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("add")),
				JSONPath: new("$.some.json[@?name=='lala'].key"),
			},
			want: new("the add operation requires a value"),
		},
		{
			name: "remove with from",
			input: JSONPatchOperation{
				Op:       TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("remove")),
				JSONPath: new("$.some.json[@?name=='lala'].key"),
				From:     new("/some/from"),
			},
			want: new("value and from can't be specified with the remove operation"),
		},
		{
			name: "remove with value",
			input: JSONPatchOperation{
				Op:       TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("remove")),
				JSONPath: new("$.some.json[@?name=='lala'].key"),
				Value: &apiextensionsv1.JSON{
					Raw: []byte{},
				},
			},
			want: new("value and from can't be specified with the remove operation"),
		},
		{
			name: "move without from",
			input: JSONPatchOperation{
				Op:       TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("move")),
				JSONPath: new("$.some.json[@?name=='lala'].key"),
			},
			want: new("the move operation requires a valid from attribute"),
		},
		{
			name: "copy with value",
			input: JSONPatchOperation{
				Op:       TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("copy")),
				JSONPath: new("$.some.json[@?name=='lala'].key"),
				From:     new("/some/from"),
				Value: &apiextensionsv1.JSON{
					Raw: []byte{},
				},
			},
			want: new("the copy operation doesn't support a value attribute"),
		},
		{
			name: "invalid operation",
			input: JSONPatchOperation{
				Op:   TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("invalid")),
				Path: new("/some/path"),
			},
			want: new("unsupported JSONPatch operation"),
		},
		{
			name: "valid test operation",
			input: JSONPatchOperation{
				Op:   TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("test")),
				Path: new("/some/path"),
				Value: &apiextensionsv1.JSON{
					Raw: []byte{},
				},
			},
		},
		{
			name: "valid remove operation",
			input: JSONPatchOperation{
				Op:   TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("remove")),
				Path: new("/some/path"),
			},
		},
		{
			name: "valid copy operation",
			input: JSONPatchOperation{
				Op:   TranslateJSONPatchOp(egv1a1.JSONPatchOperationType("copy")),
				Path: new("/some/path"),
				From: new("/some/other/path"),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.input.Validate()
			if tc.want != nil {
				require.EqualError(t, err, *tc.want)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestHTTP3Incompatibilities(t *testing.T) {
	tlsSetting := &DestinationSetting{Protocol: HTTP, TLS: &TLSUpstreamConfig{}}
	skipVerifySetting := &DestinationSetting{Protocol: HTTP, TLS: &TLSUpstreamConfig{InsecureSkipVerify: true}}
	plainSetting := &DestinationSetting{Protocol: HTTP}
	invalidSetting := &DestinationSetting{Protocol: HTTP, Invalid: true}

	tests := []struct {
		name        string
		settings    []*DestinationSetting
		wantReasons int
	}{
		{name: "tls", settings: []*DestinationSetting{tlsSetting}},
		{name: "tls with insecureSkipVerify", settings: []*DestinationSetting{skipVerifySetting}, wantReasons: 1},
		{name: "plaintext", settings: []*DestinationSetting{tlsSetting, plainSetting}, wantReasons: 1},
		// An unresolvable backendRef gets a cluster of its own that cannot be given QUIC.
		{name: "tls and invalid", settings: []*DestinationSetting{tlsSetting, invalidSetting}, wantReasons: 1},
		{name: "all invalid", settings: []*DestinationSetting{invalidSetting}, wantReasons: 1},
		{name: "none", settings: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Len(t, HTTP3Incompatibilities(tc.settings, false, false), tc.wantReasons)
		})
	}
}

func TestCircuitBreakerUDPOnly(t *testing.T) {
	tests := []struct {
		name string
		in   *CircuitBreaker
		want *CircuitBreaker
	}{
		{name: "nil", in: nil, want: nil},
		{name: "no maxConnections", in: &CircuitBreaker{MaxPendingRequests: new(uint32(1))}, want: nil},
		{
			name: "keeps only maxConnections",
			in: &CircuitBreaker{
				MaxConnections:      new(uint32(100)),
				MaxPendingRequests:  new(uint32(1)),
				MaxParallelRequests: new(uint32(2)),
				PerEndpoint:         &PerEndpointCircuitBreakers{MaxConnections: new(uint32(3))},
			},
			want: &CircuitBreaker{MaxConnections: new(uint32(100))},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.UDPOnly()
			require.Equal(t, tc.want, got)
			if got != nil {
				// The result must not alias the policy's value.
				require.NotSame(t, tc.in.MaxConnections, got.MaxConnections)
			}
		})
	}
}

func TestRouteDestination_HasPriorityFailover(t *testing.T) {
	endpoints := []*DestinationEndpoint{{Host: "1.2.3.4", Port: 8080}}
	tests := []struct {
		name     string
		settings []*DestinationSetting
		expected bool
	}{
		{
			name: "same priority",
			settings: []*DestinationSetting{
				{Endpoints: endpoints},
				{Endpoints: endpoints, Priority: new(uint32(0))},
			},
			expected: false,
		},
		{
			name: "different priorities",
			settings: []*DestinationSetting{
				{Endpoints: endpoints},
				{Endpoints: endpoints, Priority: new(uint32(1))},
			},
			expected: true,
		},
		{
			name: "only the lower priority setting is invalid",
			settings: []*DestinationSetting{
				{Endpoints: endpoints},
				{Invalid: true, Priority: new(uint32(1))},
			},
			expected: false,
		},
		{
			name: "only the lower priority setting has no endpoints",
			settings: []*DestinationSetting{
				{Endpoints: endpoints},
				{Priority: new(uint32(1))},
			},
			expected: false,
		},
		{
			name: "only the lower priority setting has zero weight",
			settings: []*DestinationSetting{
				{Endpoints: endpoints},
				{Endpoints: endpoints, Priority: new(uint32(1)), Weight: new(uint32(0))},
			},
			expected: false,
		},
		{
			name: "custom backend at a different priority",
			settings: []*DestinationSetting{
				{IsCustomBackend: true},
				{Endpoints: endpoints, Priority: new(uint32(1))},
			},
			expected: true,
		},
		{
			name: "dynamic resolver at a different priority",
			settings: []*DestinationSetting{
				{IsDynamicResolver: true},
				{Endpoints: endpoints, Priority: new(uint32(1))},
			},
			expected: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rd := RouteDestination{Settings: test.settings}
			assert.Equal(t, test.expected, rd.HasPriorityFailover())
		})
	}
}

func TestHTTPRoute_ClusterPerSettingReasons(t *testing.T) {
	endpoints := []*DestinationEndpoint{{Host: "1.2.3.4", Port: 8080}}
	route := HTTPRoute{
		Traffic: &TrafficFeatures{LoadBalancer: &LoadBalancer{PreferLocal: &PreferLocalZone{}}},
		Destination: &RouteDestination{
			Settings: []*DestinationSetting{
				{Endpoints: endpoints, Weight: new(uint32(1))},
				{Endpoints: endpoints, Weight: new(uint32(1)), Filters: &DestinationFilters{}},
			},
		},
	}
	assert.Equal(t, []string{
		"the load balancer uses preferLocal or weightedZones",
		"backendRefs have filters other than backendPriority",
	}, route.ClusterPerSettingReasons())
	assert.True(t, route.NeedsClusterPerSetting())

	route.Traffic = nil
	route.Destination.Settings[1].Filters = nil
	assert.Empty(t, route.ClusterPerSettingReasons())
	assert.False(t, route.NeedsClusterPerSetting())
}
