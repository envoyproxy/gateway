// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ir

import (
	"crypto/tls"
	"crypto/x509"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	httputils "github.com/envoyproxy/gateway/internal/utils/http"
	netutil "github.com/envoyproxy/gateway/internal/utils/net"
)

const (
	EmptyPath = ""

	// SystemTrustStoreSecretName is the shared SDS secret name used by all clusters that reference
	// the system CA trust store when backend cluster deduplication is enabled.
	SystemTrustStoreSecretName = "system_ca_certificates" //nolint:gosec // not a credential
)

var (
	ErrListenerNameEmpty                        = errors.New("field Name must be specified")
	ErrListenerAddressInvalid                   = errors.New("field Address must be a valid IP address")
	ErrListenerPortInvalid                      = errors.New("field Port specified is invalid")
	ErrHTTPListenerHostnamesEmpty               = errors.New("field Hostnames must be specified with at least a single hostname entry")
	ErrTCPRouteSNIsEmpty                        = errors.New("field SNIs must be specified with at least a single server name entry")
	ErrTLSCertEmpty                             = errors.New("field certificate must be specified")
	ErrTLSPrivateKey                            = errors.New("field PrivateKey must be specified")
	ErrTLSSDSSecretNameEmpty                    = errors.New("field SDS SecretName must be specified")
	ErrTLSSDSSchemeEmpty                        = errors.New("field SDS Scheme must be specified")
	ErrTLSSDSAddressEmpty                       = errors.New("field SDS Address must be specified")
	ErrTLSCertificateMultipleSources            = errors.New("only one of SDS, ExtensionRef or inline certificate fields may be specified")
	ErrTLSExtensionRefEmpty                     = errors.New("field ExtensionRef Object or Name must be specified")
	ErrRouteNameEmpty                           = errors.New("field Name must be specified")
	ErrHTTPRouteHostnameEmpty                   = errors.New("field Hostname must be specified")
	ErrDestinationNameEmpty                     = errors.New("field Name must be specified")
	ErrDestEndpointHostInvalid                  = errors.New("field Address must be a valid IP or FQDN address")
	ErrDestEndpointPortInvalid                  = errors.New("field Port specified is invalid")
	ErrDestEndpointUDSPortInvalid               = errors.New("field Port must not be specified for Unix Domain Socket address")
	ErrDestEndpointUDSHostInvalid               = errors.New("field Host must not be specified for Unix Domain Socket address")
	ErrStringMatchConditionInvalid              = errors.New("only one of the Exact, Prefix, SafeRegex or Distinct fields must be set")
	ErrStringMatchInvertDistinctInvalid         = errors.New("only one of the Invert or Distinct fields can be set")
	ErrStringMatchNameIsEmpty                   = errors.New("field Name must be specified")
	ErrDirectResponseStatusInvalid              = errors.New("only HTTP status codes 100 - 599 are supported for DirectResponse")
	ErrRedirectUnsupportedStatus                = errors.New("only HTTP status codes 301, 302, 303, 307 and 308 are supported for redirect filters")
	ErrRedirectUnsupportedScheme                = errors.New("only http and https are supported for the scheme in redirect filters")
	ErrHTTPPathModifierDoubleReplace            = errors.New("redirect filter cannot have a path modifier that supplies more than one of fullPathReplace, prefixMatchReplace and regexMatchReplace")
	ErrHTTPPathModifierNoReplace                = errors.New("redirect filter cannot have a path modifier that does not supply either fullPathReplace, prefixMatchReplace or regexMatchReplace")
	ErrHTTPPathRegexModifierNoSetting           = errors.New("redirect filter cannot have a path modifier that does not supply either fullPathReplace, prefixMatchReplace or regexMatchReplace")
	ErrHTTPHostModifierDoubleReplace            = errors.New("url rewrite filter cannot have a host modifier that supplies more than one of Name, Header, Backend and PathRegex")
	ErrHTTPHostModifierEmptyPathRegex           = errors.New("host modifier with a PathRegex must supply both a Pattern and a Substitution")
	ErrAddHeaderEmptyName                       = errors.New("header modifier filter cannot configure a header without a name to be added")
	ErrAddHeaderDuplicate                       = errors.New("header modifier filter attempts to add the same header more than once (case insensitive)")
	ErrRemoveHeaderDuplicate                    = errors.New("header modifier filter attempts to remove the same header more than once (case insensitive)")
	ErrLoadBalancerInvalid                      = errors.New("loadBalancer setting is invalid, only one setting can be set")
	ErrHealthCheckTimeoutInvalid                = errors.New("field HealthCheck.Timeout must be specified")
	ErrHealthCheckIntervalInvalid               = errors.New("field HealthCheck.Interval must be specified")
	ErrHealthCheckInitialJitterInvalid          = errors.New("field HealthCheck.InitialJitter should be greater than or equal to 0")
	ErrHealthCheckUnhealthyThresholdInvalid     = errors.New("field HealthCheck.UnhealthyThreshold should be greater than 0")
	ErrHealthCheckHealthyThresholdInvalid       = errors.New("field HealthCheck.HealthyThreshold should be greater than 0")
	ErrHealthCheckerInvalid                     = errors.New("health checker setting is invalid, only one health checker can be set")
	ErrHCHTTPPathInvalid                        = errors.New("field HTTPHealthChecker.Path should be specified")
	ErrHCHTTPMethodInvalid                      = errors.New("only one of the GET, HEAD, POST, DELETE, OPTIONS, TRACE, PATCH of HTTPHealthChecker.Method could be set")
	ErrHCHTTPExpectedStatusesInvalid            = errors.New("field HTTPHealthChecker.ExpectedStatuses should be specified")
	ErrHealthCheckOverridesPortInvalid          = errors.New("field HealthCheckOverrides.Port must be between 1 and 65535")
	ErrHealthCheckPayloadInvalid                = errors.New("one of Text, Binary fields must be set in payload")
	ErrUDPHealthCheckerPayloadMissing           = errors.New("both send and receive payloads must be set for the UDP health checker")
	ErrHTTPStatusInvalid                        = errors.New("HTTPStatus should be in [200,600)")
	ErrOutlierDetectionBaseEjectionTimeInvalid  = errors.New("field OutlierDetection.BaseEjectionTime must be specified")
	ErrOutlierDetectionIntervalInvalid          = errors.New("field OutlierDetection.Interval must be specified")
	ErrBothXForwardedForAndCustomHeaderInvalid  = errors.New("only one of ClientIPDetection.XForwardedFor and ClientIPDetection.CustomHeader must be set")
	ErrBothNumTrustedHopsAndTrustedCIDRsInvalid = errors.New("only one of ClientIPDetection.XForwardedFor.NumTrustedHops and ClientIPDetection.XForwardedFor.TrustedCIDRs must be set")
	ErrPanicThresholdInvalid                    = errors.New("PanicThreshold value is outside of 0-100 range")
	ErrCredentialInjectionCredentialEmpty       = errors.New("field CredentialInjection.Credential must be specified")
	ErrBackendClusterMergedDynamicResolver      = errors.New("a BackendCluster must not be a dynamic resolver")
	ErrBackendClusterRefNotFound                = errors.New("field BackendClusterRefs references a BackendCluster name that does not exist")
	ErrExtensionBackendRefNotFound              = errors.New("field Backends references an ExtensionBackend name that does not exist")

	redacted = []byte("[redacted]")
)

// PrivateBytes implements a custom []byte type so that we can override the
// various string-ish printing functions to redact the contents.
type PrivateBytes []byte

var (
	_ fmt.Stringer           = PrivateBytes{}
	_ encoding.TextMarshaler = PrivateBytes{}
)

// MarshalText redacts the contents of the PrivateBytes type.
// Note that MarshalJSON will call MarshalText if it exists, so we don't
// need to implement MarshalJSON.
func (p PrivateBytes) MarshalText() ([]byte, error) {
	if len(p) == 0 {
		return nil, nil
	}
	return redacted, nil
}

// String redacts the contents of the PrivateBytes type.
func (p PrivateBytes) String() string {
	if len(p) == 0 {
		return ""
	}
	return string(redacted)
}

func (p *PrivateBytes) UnmarshalJSON(data []byte) error {
	if len(data) == 0 {
		*p = nil
		return nil
	}
	if string(data) == `"`+string(redacted)+`"` {
		*p = redacted
		return nil
	}
	var b []byte
	err := json.Unmarshal(data, &b)
	if err != nil {
		return fmt.Errorf("UnmarshalJSON failed: %w, %q", err, string(data))
	}
	*p = b
	return err
}

// MetaV1DurationPtr converts a time.Duration to a *metav1.Duration
func MetaV1DurationPtr(d time.Duration) *metav1.Duration {
	return &metav1.Duration{Duration: d}
}

// MapEntry holds a key-value pair for a map.
// +k8s:deepcopy-gen=true
type MapEntry struct {
	Key   string `json:"key" yaml:"key"`
	Value string `json:"value" yaml:"value"`
}

// CustomTagMapEntry holds a key-value pair for a CustomTag map.
// +k8s:deepcopy-gen=true
type CustomTagMapEntry struct {
	Key   string           `json:"key" yaml:"key"`
	Value egv1a1.CustomTag `json:"value" yaml:"value"`
}

// Xds holds the intermediate representation of a Gateway and is
// used by the xDS Translator to convert it into xDS resources.
// +k8s:deepcopy-gen=true
type Xds struct {
	// ReadyListener is the listener that is ready to accept traffic.
	ReadyListener *ReadyListener `json:"readyListener,omitempty" yaml:"readyListener,omitempty"`
	// AccessLog configuration for the gateway.
	AccessLog *AccessLog `json:"accessLog,omitempty" yaml:"accessLog,omitempty"`
	// Tracing configuration for the gateway.
	Tracing *Tracing `json:"tracing,omitempty" yaml:"tracing,omitempty"`
	// Metrics configuration for the gateway.
	Metrics *Metrics `json:"metrics,omitempty" yaml:"metrics,omitempty"`
	// HealthCheckLog holds gateway-level HC event logging config.
	HealthCheckLog *ProxyHealthCheckLog `json:"healthCheckLog,omitempty" yaml:"healthCheckLog,omitempty"`
	// DrainStrategy is the drain strategy configured in the EnvoyProxy shutdown settings.
	DrainStrategy egv1a1.DrainStrategy `json:"drainStrategy,omitempty" yaml:"drainStrategy,omitempty"`
	// HTTP listeners exposed by the gateway.
	HTTP []*HTTPListener `json:"http,omitempty" yaml:"http,omitempty"`
	// TCP Listeners exposed by the gateway.
	TCP []*TCPListener `json:"tcp,omitempty" yaml:"tcp,omitempty"`
	// UDP Listeners exposed by the gateway.
	UDP []*UDPListener `json:"udp,omitempty" yaml:"udp,omitempty"`
	// EnvoyPatchPolicies is the intermediate representation of the EnvoyPatchPolicy resource
	EnvoyPatchPolicies []*EnvoyPatchPolicy `json:"envoyPatchPolicies,omitempty" yaml:"envoyPatchPolicies,omitempty"`
	// FilterOrder holds the custom order of the HTTP filters
	FilterOrder []egv1a1.FilterPosition `json:"filterOrder,omitempty" yaml:"filterOrder,omitempty"`
	// GlobalResources holds the global resources used by the Envoy, for example, the envoy client certificate and the OIDC HMAC secret
	GlobalResources *GlobalResources `json:"globalResources,omitempty" yaml:"globalResources,omitempty"`
	// ExtensionServerPolicies is the intermediate representation of the ExtensionServerPolicy resource
	ExtensionServerPolicies []*UnstructuredRef `json:"extensionServerPolicies,omitempty" yaml:"extensionServerPolicies,omitempty"`
	// BackendClusters holds every distinct merged BackendCluster for this gateway - the single
	// source of truth for a cluster's Settings/Metadata.
	BackendClusters []*BackendCluster `json:"backendClusters,omitempty" yaml:"backendClusters,omitempty"`
	// ExtensionBackends holds callout destinations once per generated cluster name.
	// Routes reference these definitions through EnvoyExtensionFeatures.Backends.
	ExtensionBackends []*ExtensionBackend `json:"extensionBackends,omitempty" yaml:"extensionBackends,omitempty"`
	// ExtensionResources holds extension-introduced resources deduplicated into a single shared
	// entry, keyed by their Name. Other IR fields reference these via UnstructuredRef.Name instead
	// of embedding Object.
	//
	// +optional
	ExtensionResources []*UnstructuredRef `json:"extensionResources,omitempty" yaml:"extensionResources,omitempty"`

	// CACertificates holds upstream CA bundles deduplicated by content, so policies trusting
	// the same CA share one entry whichever Secret or ConfigMap they read it from.
	//
	// +optional
	CACertificates []*CACertificateEntry `json:"caCertificates,omitempty" yaml:"caCertificates,omitempty"`

	// ClientCertificates holds upstream client certificates once per Secret, keyed by Name.
	// A destination's TLS.ClientCertificates entry that has only a Name refers to one of these.
	//
	// +optional
	ClientCertificates []*TLSCertificate `json:"clientCertificates,omitempty" yaml:"clientCertificates,omitempty"`
}

// Validate the fields within the Xds structure.
func (x *Xds) Validate() error {
	var errs error
	for _, http := range x.HTTP {
		if err := http.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, tcp := range x.TCP {
		if err := tcp.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, udp := range x.UDP {
		if err := udp.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, bc := range x.BackendClusters {
		if err := bc.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if err := x.validateBackendClusterRefs(); err != nil {
		errs = errors.Join(errs, err)
	}
	if err := x.validateExtensionBackends(); err != nil {
		errs = errors.Join(errs, err)
	}
	return errs
}

// Routes store backend names instead of definitions. Check that the names resolve
// before publishing the IR, so missing definitions cannot reach extension callouts.
func (x *Xds) validateExtensionBackends() error {
	names := make(map[string]struct{}, len(x.ExtensionBackends))
	var errs error
	for _, backend := range x.ExtensionBackends {
		names[backend.Name] = struct{}{}
		if err := backend.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, listener := range x.HTTP {
		for _, route := range listener.Routes {
			if route.EnvoyExtensions == nil {
				continue
			}
			for alias, name := range route.EnvoyExtensions.Backends {
				if _, ok := names[name]; !ok {
					errs = errors.Join(errs, fmt.Errorf("%w: route %s alias %s: %s", ErrExtensionBackendRefNotFound, route.Name, alias, name))
				}
			}
		}
	}
	return errs
}

func (x *Xds) validateBackendClusterRefs() error {
	names := make(map[string]struct{}, len(x.BackendClusters))
	for _, bc := range x.BackendClusters {
		names[bc.Name] = struct{}{}
	}

	var errs error
	check := func(rd *RouteDestination) {
		if rd == nil {
			return
		}
		for _, ref := range rd.BackendClusterRefs {
			if _, ok := names[ref.Name]; !ok {
				errs = errors.Join(errs, fmt.Errorf("%w: %s", ErrBackendClusterRefNotFound, ref.Name))
			}
		}
	}

	for _, http := range x.HTTP {
		for _, route := range http.Routes {
			check(route.Destination)
			for _, mirror := range route.Mirrors {
				check(mirror.Destination)
			}
		}
	}
	for _, tcp := range x.TCP {
		for _, route := range tcp.Routes {
			check(route.Destination)
		}
	}
	for _, udp := range x.UDP {
		if udp.Route != nil {
			check(udp.Route.Destination)
		}
	}
	return errs
}

func (x *Xds) GetHTTPListener(name string) *HTTPListener {
	for _, listener := range x.HTTP {
		if listener.Name == name {
			return listener
		}
	}
	return nil
}

func (x *Xds) GetTCPListener(name string) *TCPListener {
	for _, listener := range x.TCP {
		if listener.Name == name {
			return listener
		}
	}
	return nil
}

func (x *Xds) GetUDPListener(name string) *UDPListener {
	for _, listener := range x.UDP {
		if listener.Name == name {
			return listener
		}
	}
	return nil
}

func (x *Xds) YAMLString() string {
	y, _ := yaml.Marshal(x)
	return string(y)
}

func (x *Xds) JSONString() string {
	j, _ := json.Marshal(x)
	return string(j)
}

type Listener interface {
	GetName() string
	GetAddress() string
	GetPort() uint32
	GetExtensionRefs() []*UnstructuredRef
}

// +k8s:deepcopy-gen=true
type CoreListenerDetails struct {
	// Name of the HttpListener
	Name string `json:"name" yaml:"name"`
	// Address that the listener should listen on.
	Address string `json:"address" yaml:"address"`
	// Port on which the service can be expected to be accessed by clients.
	Port uint32 `json:"port" yaml:"port"`
	// ExternalPort is the port on which the listener can be accessed by clients.
	ExternalPort uint32 `json:"externalPort,omitempty" yaml:"externalPort,omitempty"`
	// ExtensionRefs holds unstructured resources that were introduced by an extension policy
	ExtensionRefs []*UnstructuredRef `json:"extensionRefs,omitempty" yaml:"extensionRefs,omitempty"`
	// Metadata is used to enrich envoy resource metadata with user and provider-specific information
	Metadata *ResourceMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// IPFamily specifies the IP address family used by the Gateway for its listening ports.
	IPFamily *egv1a1.IPFamily `json:"ipFamily,omitempty" yaml:"ipFamily,omitempty"`
}

func (l *CoreListenerDetails) GetName() string {
	return l.Name
}

func (l *CoreListenerDetails) GetAddress() string {
	return l.Address
}

func (l *CoreListenerDetails) GetPort() uint32 {
	return l.Port
}

func (l *CoreListenerDetails) GetExtensionRefs() []*UnstructuredRef {
	return l.ExtensionRefs
}

// RequestIDExtension defines configuration for the UUID request ID extension.
// +k8s:deepcopy-gen=true
type RequestIDExtensionAction egv1a1.RequestIDExtensionAction

const (
	RequestIDExtensionActionPackAndSample = RequestIDExtensionAction(egv1a1.RequestIDExtensionActionPackAndSample)
	RequestIDExtensionActionSample        = RequestIDExtensionAction(egv1a1.RequestIDExtensionActionSample)
	RequestIDExtensionActionPack          = RequestIDExtensionAction(egv1a1.RequestIDExtensionActionPack)
	RequestIDExtensionActionDisable       = RequestIDExtensionAction(egv1a1.RequestIDExtensionActionDisable)
)

// HTTPListener holds the listener configuration.
// +k8s:deepcopy-gen=true
type HTTPListener struct {
	CoreListenerDetails `json:",inline" yaml:",inline"`
	// Hostnames (Host/Authority header value) with which the service can be expected to be accessed by clients.
	// This field is required. Wildcard hosts are supported in the suffix or prefix form.
	// Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#config-route-v3-virtualhost
	// for more info.
	Hostnames []string `json:"hostnames" yaml:"hostnames"`
	// Tls configuration. If omitted, the gateway will expose a plain text HTTP server.
	TLS *TLSConfig `json:"tls,omitempty" yaml:"tls,omitempty"`
	// TLSOverlaps indicates that another listener on the same port either has overlapping certificate SANs or uses an
	// SDS-backed certificate whose SANs cannot be inspected.
	// HTTP/2 should be disabled if this is true to avoid the HTTP/2 Connection Coalescing issue (see https://gateway-api.sigs.k8s.io/geps/gep-3567/)
	// We use a standalone field to avoid messing with the ClientTrafficPolicy ALPN config.
	TLSOverlaps bool `json:"tlsOverlaps,omitempty" yaml:"tlsOverlaps,omitempty"`
	// Routes associated with HTTP traffic to the service.
	Routes []*HTTPRoute `json:"routes,omitempty" yaml:"routes,omitempty"`
	// TCPKeepalive configuration for the listener
	TCPKeepalive *TCPKeepalive `json:"tcpKeepalive,omitempty" yaml:"tcpKeepalive,omitempty"`
	// Headers configures special header management for the listener
	Headers *HeaderSettings `json:"headers,omitempty" yaml:"headers,omitempty"`
	// ProxyProtocol provides proxy protocol configuration.
	ProxyProtocol *ProxyProtocolSettings `json:"proxyProtocol,omitempty" yaml:"proxyProtocol,omitempty"`
	// ClientIPDetection controls how the original client IP address is determined for requests.
	ClientIPDetection *ClientIPDetectionSettings `json:"clientIPDetection,omitempty" yaml:"clientIPDetection,omitempty"`
	// GeoIPProvider holds the shared GeoIP provider configuration used by request-time GeoIP filters.
	GeoIPProvider *GeoIPProvider `json:"geoIPProvider,omitempty" yaml:"geoIPProvider,omitempty"`
	// Path contains settings for path URI manipulations
	Path PathSettings `json:"path,omitempty"`
	// Host contains settings for Host/Authority header normalization
	Host *HostSettings `json:"host,omitempty" yaml:"host,omitempty"`
	// HTTP1 provides HTTP/1 configuration on the listener
	// +optional
	HTTP1 *HTTP1Settings `json:"http1,omitempty" yaml:"http1,omitempty"`
	// HTTP2 provides HTTP/2 configuration on the listener
	// +optional
	HTTP2 *HTTP2Settings `json:"http2,omitempty" yaml:"http2,omitempty"`
	// HTTP3 provides HTTP/3 configuration on the listener.
	// +optional
	HTTP3 *HTTP3Settings `json:"http3,omitempty"`
	// GRPC provides gRPC configuration on the listener.
	// +optional
	GRPC *GRPCSettings `json:"grpc,omitempty" yaml:"grpc,omitempty"`
	// HealthCheck provides configuration for determining whether the HTTP/HTTPS listener is healthy.
	HealthCheck *HealthCheckSettings `json:"healthCheck,omitempty" yaml:"healthCheck,omitempty"`
	// ClientTimeout sets the timeout configuration for downstream connections
	Timeout *ClientTimeout `json:"timeout,omitempty" yaml:"clientTimeout,omitempty"`
	// Connection settings
	Connection *ClientConnection `json:"connection,omitempty" yaml:"connection,omitempty"`
	// PreserveRouteOrder determines if routes should be sorted according to GW-API specs
	PreserveRouteOrder bool `json:"preserveRouteOrder,omitempty" yaml:"preserveRouteOrder,omitempty"`
	// MatchBackendScheme configures Envoy to set the :scheme pseudo-header to match
	// the upstream transport protocol (http/https) instead of preserving the downstream scheme.
	MatchBackendScheme bool `json:"matchBackendScheme,omitempty" yaml:"matchBackendScheme,omitempty"`
	// RequestID defines configuration for the UUID request ID extension.
	RequestID *RequestIDExtensionAction `json:"requestID,omitempty" yaml:"requestID,omitempty"`
}

// Validate the fields within the HTTPListener structure
func (h *HTTPListener) Validate() error {
	var errs error
	if h.Name == "" {
		errs = errors.Join(errs, ErrListenerNameEmpty)
	}
	if _, err := netip.ParseAddr(h.Address); err != nil {
		errs = errors.Join(errs, ErrListenerAddressInvalid)
	}
	if h.Port == 0 {
		errs = errors.Join(errs, ErrListenerPortInvalid)
	}
	if len(h.Hostnames) == 0 {
		errs = errors.Join(errs, ErrHTTPListenerHostnamesEmpty)
	}
	if h.TLS != nil {
		if err := h.TLS.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, route := range h.Routes {
		if err := route.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if h.ClientIPDetection != nil {
		if h.ClientIPDetection.XForwardedFor != nil && h.ClientIPDetection.CustomHeader != nil {
			errs = errors.Join(errs, ErrBothXForwardedForAndCustomHeaderInvalid)
		} else if h.ClientIPDetection.XForwardedFor != nil {
			if h.ClientIPDetection.XForwardedFor.NumTrustedHops != nil && h.ClientIPDetection.XForwardedFor.TrustedCIDRs != nil {
				errs = errors.Join(errs, ErrBothNumTrustedHopsAndTrustedCIDRsInvalid)
			}
		}
	}
	return errs
}

type TLSVersion egv1a1.TLSVersion

const (
	// TLSAuto allows Envoy to choose the optimal TLS Version
	TLSAuto = TLSVersion(egv1a1.TLSAuto)
	// TLSv10 specifies TLS version 1.0
	TLSv10 = TLSVersion(egv1a1.TLSv10)
	// TLSv11 specifies TLS version 1.1
	TLSv11 = TLSVersion(egv1a1.TLSv11)
	// TLSv12 specifies TLS version 1.2
	TLSv12 = TLSVersion(egv1a1.TLSv12)
	// TLSv13 specifies TLS version 1.3
	TLSv13 = TLSVersion(egv1a1.TLSv13)
)

func (t TLSVersion) Int() uint16 {
	switch t {
	case TLSAuto:
		return tls.VersionTLS13
	case TLSv10:
		return tls.VersionTLS10
	case TLSv11:
		return tls.VersionTLS11
	case TLSv12:
		return tls.VersionTLS12
	case TLSv13:
		return tls.VersionTLS13
	default:
		return tls.VersionTLS13
	}
}

type TLSFingerprintType egv1a1.TLSFingerprintType

const (
	// Enable JA3 TLS fingerprinting only.
	TLSFingerprintTypeJA3 = TLSFingerprintType(egv1a1.TLSFingerprintTypeJA3)
	// Enable JA4 TLS fingerprinting only.
	TLSFingerprintTypeJA4 = TLSFingerprintType(egv1a1.TLSFingerprintTypeJA4)
)

// TLSConfig holds the configuration for downstream TLS context.
// +k8s:deepcopy-gen=true
type TLSConfig struct {
	// Certificates contains the set of certificates associated with this listener
	Certificates []TLSCertificate `json:"certificates,omitempty" yaml:"certificates,omitempty"`
	// ClientCertificates contains the set of certificates used for mtls as client side certificates.
	// On an upstream destination an entry with only a Name refers to Xds.ClientCertificates.
	ClientCertificates []TLSCertificate `json:"clientCertificates,omitempty" yaml:"clientCertificates,omitempty"`
	// CACertificate to verify the client
	CACertificate *TLSCACertificate `json:"caCertificate,omitempty" yaml:"caCertificate,omitempty"`
	// RequireClientCertificate to enforce client certificate
	RequireClientCertificate bool `json:"requireClientCertificate,omitempty" yaml:"requireClientCertificate,omitempty"`
	// ClientValidationEnabled indicates downstream client-certificate request/validation must be configured
	// even when CACertificate is nil (e.g. Request/RequireAny modes).
	ClientValidationEnabled bool `json:"clientValidationEnabled,omitempty" yaml:"clientValidationEnabled,omitempty"`
	// AcceptUntrusted permits the connection even when client certificate verification fails.
	// This maps to Envoy CertificateValidationContext.trust_chain_verification=ACCEPT_UNTRUSTED.
	AcceptUntrusted bool `json:"acceptUntrusted,omitempty" yaml:"acceptUntrusted,omitempty"`
	// AllowExpiredCertificate permits client certificates that have expired but are otherwise valid.
	//
	// Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#envoy-v3-api-field-extensions-transport-sockets-tls-v3-certificatevalidationcontext-allow-expired-certificate
	AllowExpiredCertificate bool `json:"allowExpiredCertificate,omitempty" yaml:"allowExpiredCertificate,omitempty"`
	// A list of allowed base64-encoded SHA-256 hashes of the DER-encoded Subject Public Key Information (SPKI)
	VerifyCertificateSpki []string `json:"verifyCertificateSpki,omitempty" yaml:"verifyCertificateSpki,omitempty"`
	// A list of allowed hex-encoded SHA-256 hashes of the DER-encoded certificate
	VerifyCertificateHash []string `json:"verifyCertificateHash,omitempty" yaml:"verifyCertificateHash,omitempty"`
	// CRL to verify the client certificates
	Crl *TLSCrl `json:"crl,omitempty" yaml:"crl,omitempty"`
	// A list of Subject Alternative name matchers
	MatchTypedSubjectAltNames []*StringMatch `json:"matchTypedSubjectAltNames,omitempty" yaml:"matchTypedSubjectAltNames,omitempty"`
	// MinVersion defines the minimal version of the TLS protocol supported by this listener.
	MinVersion *TLSVersion `json:"minVersion,omitempty" yaml:"version,omitempty"`
	// MaxVersion defines the maximal version of the TLS protocol supported by this listener.
	MaxVersion *TLSVersion `json:"maxVersion,omitempty" yaml:"version,omitempty"`
	// CipherSuites supported by this listener
	Ciphers []string `json:"ciphers,omitempty" yaml:"ciphers,omitempty"`
	// EDCHCurves supported by this listener
	ECDHCurves []string `json:"ecdhCurves,omitempty" yaml:"ecdhCurves,omitempty"`
	// SignatureAlgorithms supported by this listener
	SignatureAlgorithms []string `json:"signatureAlgorithms,omitempty" yaml:"signatureAlgorithms,omitempty"`
	// ALPNProtocols exposed by this listener
	ALPNProtocols []string `json:"alpnProtocols" yaml:"alpnProtocols"`
	// StatelessSessionResumption determines if stateless (session-ticket based) session resumption is enabled
	StatelessSessionResumption bool `json:"statelessSessionResumption,omitempty" yaml:"statelessSessionResumption,omitempty"`
	// StatefulSessionResumption determines if stateful (session-id based) session resumption is enabled
	StatefulSessionResumption bool `json:"statefulSessionResumption,omitempty" yaml:"statefulSessionResumption,omitempty"`
	// EnableFingerprint enables TLS client fingerprinting.
	Fingerprints []TLSFingerprintType `json:"fingerprints,omitempty" yaml:"fingerprints,omitempty"`
}

// TLSCertificate holds a single certificate's details
// +k8s:deepcopy-gen=true
type TLSCertificate struct {
	// Name of the Secret object.
	Name string `json:"name" yaml:"name"`
	// SDS holds the configuration for a Secret Discovery Service (SDS) server.
	SDS *SDSConfig `json:"sds,omitempty" yaml:"sds,omitempty"`
	// ExtensionRef holds the custom resource this certificate was resolved from, for a
	// kind registered in ExtensionManager.SecretResources. How Envoy obtains the
	// certificate is decided by the extension server via the Secret hook.
	ExtensionRef *UnstructuredRef `json:"extensionRef,omitempty" yaml:"extensionRef,omitempty"`
	// Certificate can be either a client or server certificate.
	Certificate []byte `json:"certificate,omitempty" yaml:"certificate,omitempty"`
	// PrivateKey for the server.
	PrivateKey PrivateBytes `json:"privateKey,omitempty" yaml:"privateKey,omitempty"`
	// OCSPStaple contains the stapled OCSP response associated with the certificate, if provided.
	OCSPStaple []byte `json:"ocspStaple,omitempty" yaml:"ocspStaple,omitempty"`
}

// SDSConfig holds the configuration for a Secret Discovery Service (SDS) server.
// +k8s:deepcopy-gen=true
type SDSConfig struct {
	// SecretName is an identifier for the SDS configuration.
	SecretName string `json:"secretName" yaml:"secretName"`
	// Scheme is the communication scheme to use when connecting to the SDS server (e.g., "http", "https", or "unix").
	Scheme string `json:"scheme" yaml:"scheme"`
	// Address is the host and port of the SDS server
	Address string `json:"address" yaml:"address"`
	// TLS holds the TLS settings Envoy Gateway uses to establish its own connection to an
	// external SDS server reachable over the network. Nil when the SDS server is reached over
	// a Unix domain socket in the same pod, or does not require TLS.
	TLS *SDSTLSSettings `json:"tls,omitempty" yaml:"tls,omitempty"`

	// createdAt, refNamespace and refName record the provenance of the Secret this config was
	// parsed from. They're unexported (and so excluded from JSON/YAML and don't affect equality
	// in tests built from literals) and exist solely to resolve conflicting tlsSettings when two
	// SDS references collapse onto the same URL: see CollectSDSReferences.
	createdAt    metav1.Time
	refNamespace string
	refName      string
}

// SDSTLSSettings holds filesystem paths to the certificate material Envoy uses to connect to
// an external SDS server. These are paths, not the certificate bytes themselves: the files must
// be mounted into the Envoy Proxy pod (e.g. via EnvoyProxy's pod patch, the same way the socket
// directory is mounted for a Unix domain socket SDS server). The material can't be sourced from
// SDS itself, since that would make establishing the SDS connection depend on the SDS connection.
// +k8s:deepcopy-gen=true
// TODO: support the Secret itself carrying the certificate/key material inline (as Secret data
// bytes) as an alternative to these filesystem paths, delivered to Envoy as inline bytes rather
// than a mounted file.
type SDSTLSSettings struct {
	// CertificatePath is the path to the client certificate Envoy presents to the SDS server.
	CertificatePath string `json:"certificatePath,omitempty" yaml:"certificatePath,omitempty"`
	// PrivateKeyPath is the path to the private key for CertificatePath.
	PrivateKeyPath string `json:"privateKeyPath,omitempty" yaml:"privateKeyPath,omitempty"`
	// CACertificatePath is the path to the CA certificate used to validate the SDS server's certificate.
	CACertificatePath string `json:"caCertificatePath,omitempty" yaml:"caCertificatePath,omitempty"`
	// SNI overrides the hostname used for the TLS ClientHello SNI, and, when SubjectAltNames is
	// unset, the hostname verified against the SDS server's presented certificate. Defaults to the
	// hostname in the SDS server's address. Set this when the address is an IP literal, or
	// otherwise differs from the hostname the server's certificate is issued for.
	SNI string `json:"sni,omitempty" yaml:"sni,omitempty"`
	// SubjectAltNames overrides the set of names verified against the SDS server's presented
	// certificate's Subject Alternative Names. Defaults to a single entry equal to SNI. Each entry
	// is matched as a DNS SAN, or as an IP address SAN if it parses as one, so this can validate a
	// certificate's IP SAN, or a certificate presenting multiple valid names (e.g. several SDS
	// replicas behind one address, each with its own SAN).
	SubjectAltNames []string `json:"subjectAltNames,omitempty" yaml:"subjectAltNames,omitempty"`
}

func (s *SDSConfig) GetURL() string {
	if s.Scheme == "" {
		return s.Address
	}

	return fmt.Sprintf("%s://%s", s.Scheme, s.Address)
}

// Equal reports whether s and other represent the same SDS configuration. It ignores the
// unexported provenance fields (createdAt, refNamespace, refName), which exist only to break
// ties between SDS references that conflict on tlsSettings (see CollectSDSReferences) and aren't
// part of the configuration's observable shape. go-cmp calls this automatically wherever an
// *SDSConfig is compared, which also sidesteps its default panic on unexported struct fields.
func (s *SDSConfig) Equal(other *SDSConfig) bool {
	if s == nil || other == nil {
		return s == other
	}
	return s.SecretName == other.SecretName &&
		s.Scheme == other.Scheme &&
		s.Address == other.Address &&
		SDSTLSSettingsEqual(s.TLS, other.TLS)
}

// olderThan reports whether the Secret s was parsed from precedes the one other was parsed from,
// breaking ties by namespace then name for a deterministic result. This is the same oldest-first
// precedence Envoy Gateway already applies when multiple Gateway API resources conflict (e.g.
// BuildBackendTLSPolicyIndex), applied here to resolve two SDS references that collapse onto the
// same URL/cluster but disagree on tlsSettings.
func (s *SDSConfig) olderThan(other *SDSConfig) bool {
	if !s.createdAt.Equal(&other.createdAt) {
		return s.createdAt.Before(&other.createdAt)
	}
	if s.refNamespace != other.refNamespace {
		return s.refNamespace < other.refNamespace
	}
	return s.refName < other.refName
}

// NewSDSConfig parses an SDS reference Secret into an SDSConfig. downgradedFromHTTPS reports
// whether an https:// URL was downgraded to http:// because the secret carried no tlsSettings to
// secure that connection; callers that have access to a logger should log this, since it silently
// changes how Envoy Gateway talks to the external SDS server.
func NewSDSConfig(s *corev1.Secret) (cfg *SDSConfig, downgradedFromHTTPS bool, err error) {
	sdsSecretName, hasSecretName := s.Data["secretName"]
	sdsURLBytes, hasURL := s.Data["url"]
	if !hasSecretName || len(sdsSecretName) == 0 {
		return nil, false, fmt.Errorf("no secretName found in SDS reference secret %s/%s", s.Namespace, s.Name)
	}
	if !hasURL || len(sdsURLBytes) == 0 {
		return nil, false, fmt.Errorf("no url found in SDS reference secret %s/%s", s.Namespace, s.Name)
	}
	scheme, hostAndPort, err := netutil.ParseURL(string(sdsURLBytes)) // validate the URL format
	if err != nil {
		return nil, false, fmt.Errorf("invalid URL in SDS reference secret %s/%s: %w", s.Namespace, s.Name, err)
	}

	cfg = &SDSConfig{
		SecretName:   string(sdsSecretName),
		Scheme:       scheme,
		Address:      hostAndPort,
		createdAt:    s.CreationTimestamp,
		refNamespace: s.Namespace,
		refName:      s.Name,
	}

	tlsSettingsBytes, hasTLSSettings := s.Data["tlsSettings"]
	hasTLSSettings = hasTLSSettings && len(tlsSettingsBytes) > 0

	if scheme == "https" && !hasTLSSettings {
		// No tlsSettings to secure the connection: fall back to http rather than connecting over
		// TLS with no certificate material.
		cfg.Scheme = "http"
		return cfg, true, nil
	}

	// tlsSettings only secures a network-reachable https SDS server's connection: an http server
	// is unencrypted regardless, and a unix domain socket isn't a TLS connection at all, so any
	// tlsSettings on either is ignored rather than installing a TLS transport socket that would
	// break the plaintext Workload API/SDS socket.
	if hasTLSSettings && scheme == "https" {
		var tls SDSTLSSettings
		if err := json.Unmarshal(tlsSettingsBytes, &tls); err != nil {
			return nil, false, fmt.Errorf("invalid tlsSettings in SDS reference secret %s/%s: %w", s.Namespace, s.Name, err)
		}
		if (tls.CertificatePath == "") != (tls.PrivateKeyPath == "") {
			return nil, false, fmt.Errorf("tlsSettings in SDS reference secret %s/%s must set both certificatePath and privateKeyPath, or neither", s.Namespace, s.Name)
		}
		cfg.TLS = &tls
	}

	return cfg, false, nil
}

// TLSCrl holds a single CRL's details
// +k8s:deepcopy-gen=true
type TLSCrl struct {
	// Name of the Secret object.
	Name string `json:"name" yaml:"name"`
	// CRL content.
	Data []byte `json:"data,omitempty" yaml:"data,omitempty"`
	// OnlyVerifyLeafCertificate to verify the leaf certificate against the CRL
	OnlyVerifyLeafCertificate bool `json:"onlyVerifyLeafCertificate,omitempty" yaml:"onlyVerifyLeafCertificate,omitempty"`
}

// TLSCACertificate holds CA Certificate to validate clients
// +k8s:deepcopy-gen=true
type TLSCACertificate struct {
	// Name of the Secret object.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Digest names the Xds.CACertificates entry holding this reference's bytes. Empty when
	// Certificate is carried inline instead, which happens where no gateway IR is in scope
	// to register against.
	Digest string `json:"digest,omitempty" yaml:"digest,omitempty"`
	// Certificate content. Empty when the bytes live in Xds.CACertificates under Digest.
	Certificate []byte `json:"certificate,omitempty" yaml:"certificate,omitempty"`
	// SDS holds the configuration for a Secret Discovery Service (SDS) server.
	SDS *SDSConfig `json:"sds,omitempty" yaml:"sds,omitempty"`
}

// CACertificateEntry is one CA bundle in Xds.CACertificates, shared by every
// TLSCACertificate whose Digest matches.
// +k8s:deepcopy-gen=true
type CACertificateEntry struct {
	// Digest content-addresses Certificate, and is what references join on.
	Digest string `json:"digest" yaml:"digest"`
	// Certificate content.
	Certificate []byte `json:"certificate,omitempty" yaml:"certificate,omitempty"`
}

// SubjectAltName holds the subject alternative name for the certificate
// This is the internal representation of the SubjectAltName in the Gateway API
// https://github.com/kubernetes-sigs/gateway-api/blob/6fbbd90954c2a30a6502cbb22ec6e7f3359ed3a0/apis/v1alpha3/backendtlspolicy_types.go#L177
// +k8s:deepcopy-gen=true
type SubjectAltName struct {
	// Only one of the following fields should be set.
	// Hostname contains Subject Alternative Name specified in DNS name format.
	Hostname *string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
	// URI contains Subject Alternative Name specified in a full URI format.
	// It MUST include both a scheme (e.g., "http" or "ftp") and a scheme-specific-part.
	// Common values include SPIFFE IDs like "spiffe://mycluster.example.com/ns/myns/sa/svc1sa".
	URI *string `json:"uri,omitempty" yaml:"uri,omitempty"`
}

func (t *TLSCertificate) Validate() error {
	var errs error
	if t.SDS != nil && t.ExtensionRef != nil {
		return errors.Join(errs, ErrTLSCertificateMultipleSources)
	}
	if t.ExtensionRef != nil {
		if len(t.Certificate) > 0 || len(t.PrivateKey) > 0 || len(t.OCSPStaple) > 0 {
			errs = errors.Join(errs, ErrTLSCertificateMultipleSources)
		}
		if t.ExtensionRef.Object == nil && t.ExtensionRef.Name == "" {
			errs = errors.Join(errs, ErrTLSExtensionRefEmpty)
		}
		return errs
	}
	if t.SDS != nil {
		if len(t.Certificate) > 0 || len(t.PrivateKey) > 0 || len(t.OCSPStaple) > 0 {
			errs = errors.Join(errs, ErrTLSCertificateMultipleSources)
		}
		if t.SDS.SecretName == "" {
			errs = errors.Join(errs, ErrTLSSDSSecretNameEmpty)
		}
		if t.SDS.Scheme == "" {
			errs = errors.Join(errs, ErrTLSSDSSchemeEmpty)
		}
		if t.SDS.Address == "" {
			errs = errors.Join(errs, ErrTLSSDSAddressEmpty)
		}
		return errs
	}
	if len(t.Certificate) == 0 {
		errs = errors.Join(errs, ErrTLSCertEmpty)
	}
	if len(t.PrivateKey) == 0 {
		errs = errors.Join(errs, ErrTLSPrivateKey)
	}
	return errs
}

// Validate the fields within the TLSListenerConfig structure
func (t *TLSConfig) Validate() error {
	var errs error
	for _, cert := range t.Certificates {
		if err := cert.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	// Correct values for cipher suites, ECDH curves, and signature algorithms are
	// dependent on the version of EnvoyProxy being used - different values are valid
	// depending if Envoy was compiled against BoringSSL or OpenSSL, or even the exact version
	// of each of these libraries.
	// Validation for TLS versions was done with CEL
	return errs
}

type PathEscapedSlashAction egv1a1.PathEscapedSlashAction

const (
	KeepUnchangedAction = PathEscapedSlashAction(egv1a1.KeepUnchangedAction)
	RejectRequestAction = PathEscapedSlashAction(egv1a1.RejectRequestAction)
	UnescapeAndRedirect = PathEscapedSlashAction(egv1a1.UnescapeAndRedirect)
	UnescapeAndForward  = PathEscapedSlashAction(egv1a1.UnescapeAndForward)
)

// PathSettings holds configuration for path URI manipulations
// +k8s:deepcopy-gen=true
type PathSettings struct {
	MergeSlashes         bool                   `json:"mergeSlashes" yaml:"mergeSlashes"`
	EscapedSlashesAction PathEscapedSlashAction `json:"escapedSlashesAction" yaml:"escapedSlashesAction"`
}

// HostSettings holds configuration for Host/Authority header normalization
// +k8s:deepcopy-gen=true
type HostSettings struct {
	// StripTrailingHostDot strips the trailing dot from the Host/Authority header before processing.
	StripTrailingHostDot bool `json:"stripTrailingHostDot,omitempty" yaml:"stripTrailingHostDot,omitempty"`
}

// ProxyProtocolSettings holds configuration for proxy protocol
// +k8s:deepcopy-gen=true
type ProxyProtocolSettings struct {
	// Optional allows requests without a Proxy Protocol header to be proxied.
	// If set to true, the listener will accept requests without a Proxy Protocol header.
	// If set to false, the listener will reject requests without a Proxy Protocol header.
	// If not set, the default behavior is to reject requests without a Proxy Protocol header.
	Optional bool `json:"optional,omitempty" yaml:"optional,omitempty"`
	// ForwardProtoConfig infers the x-forwarded-proto header from the PROXY protocol
	// destination port. Only takes effect when PROXY protocol is enabled.
	// +optional
	ForwardProto *ForwardProtoConfig `json:"forwardProtoConfig,omitempty" yaml:"forwardProtoConfig,omitempty"`
}

// ForwardProtoConfig holds configuration for inferring the x-forwarded-proto header
// from the PROXY protocol destination port.
// +k8s:deepcopy-gen=true
type ForwardProtoConfig struct {
	// HTTPSDestinationPorts are the destination ports treated as HTTPS.
	HTTPSDestinationPorts []uint32 `json:"httpsDestinationPorts,omitempty" yaml:"httpsDestinationPorts,omitempty"`
	// HTTPDestinationPorts are the destination ports treated as HTTP.
	HTTPDestinationPorts []uint32 `json:"httpDestinationPorts,omitempty" yaml:"httpDestinationPorts,omitempty"`
}

type WithUnderscoresAction egv1a1.WithUnderscoresAction

const (
	WithUnderscoresActionAllow         = WithUnderscoresAction(egv1a1.WithUnderscoresActionAllow)
	WithUnderscoresActionRejectRequest = WithUnderscoresAction(egv1a1.WithUnderscoresActionRejectRequest)
	WithUnderscoresActionDropHeader    = WithUnderscoresAction(egv1a1.WithUnderscoresActionDropHeader)
)

type RequestIDAction egv1a1.RequestIDAction

const (
	RequestIDActionPreserveOrGenerate = RequestIDAction(egv1a1.RequestIDActionPreserveOrGenerate)
	RequestIDActionPreserve           = RequestIDAction(egv1a1.RequestIDActionPreserve)
	RequestIDActionGenerate           = RequestIDAction(egv1a1.RequestIDActionGenerate)
	RequestIDActionDisable            = RequestIDAction(egv1a1.RequestIDActionDisable)
)

// Configure Envoy proxy how to handle the x-forwarded-client-cert (XFCC) HTTP header.
// +k8s:deepcopy-gen=true
type XForwardedClientCert struct {
	// Envoy Proxy mode how to handle the x-forwarded-client-cert (XFCC) HTTP header.
	Mode egv1a1.XFCCForwardMode `json:"mode,omitempty" yaml:"mode,omitempty"`
	// Specifies the fields in the client certificate to be forwarded on the x-forwarded-client-cert (XFCC) HTTP header
	CertDetailsToAdd []egv1a1.XFCCCertData `json:"certDetailsToAdd,omitempty" yaml:"certDetailsToAdd,omitempty"`
}

// ClientIPDetectionSettings provides configuration for determining the original client IP address for requests.
// +k8s:deepcopy-gen=true
type ClientIPDetectionSettings egv1a1.ClientIPDetectionSettings

// BackendWeights stores the weights of valid, invalid and no endpoints backends for the route so that 500/503 error responses can be returned in the same proportions
type BackendWeights struct {
	Valid       uint32 `json:"valid" yaml:"valid"`
	Invalid     uint32 `json:"invalid" yaml:"invalid"`
	NoEndpoints uint32 `json:"noEndpoints" yaml:"noEndpoints"`
}

func (b *BackendWeights) UnavailableWeight() uint32 {
	return b.Invalid + b.NoEndpoints
}

// AddWeighted adds weight to b under the category that s's own status indicates (invalid,
// dynamic-resolver, custom backend, has/no endpoints), independent of s.Weight.
func (b *BackendWeights) AddWeighted(s *DestinationSetting, weight *uint32) {
	if weight == nil {
		return
	}

	switch {
	case s.Invalid: // If invalid, add to invalid weight
		b.Invalid += *weight
	case s.IsDynamicResolver: // Dynamic resolver has no endpoints
		b.Valid += *weight
	case s.IsCustomBackend: // Custom backends has no endpoints
		b.Valid += *weight
	case len(s.Endpoints) > 0: // All other cases should have endpoints
		b.Valid += *weight
	default: // DestinationSetting with no endpoints
		b.NoEndpoints += *weight
	}
}

// HTTP1Settings provides HTTP/1 configuration on the listener.
// +k8s:deepcopy-gen=true
type HTTP1Settings struct {
	EnableTrailers                   bool            `json:"enableTrailers,omitempty" yaml:"enableTrailers,omitempty"`
	PreserveHeaderCase               bool            `json:"preserveHeaderCase,omitempty" yaml:"preserveHeaderCase,omitempty"`
	HTTP10                           *HTTP10Settings `json:"http10,omitempty" yaml:"http10,omitempty"`
	DisableSafeMaxConnectionDuration bool            `json:"disableSafeMaxConnectionDuration,omitempty" yaml:"disableSafeMaxConnectionDuration,omitempty"`
	IgnoredUpgradeTypes              []*StringMatch  `json:"ignoredUpgradeTypes,omitempty" yaml:"ignoredUpgradeTypes,omitempty"`
}

// HTTP10Settings provides HTTP/1.0 configuration on the listener.
// +k8s:deepcopy-gen=true
type HTTP10Settings struct {
	// defaultHost is set to the default host that should be injected for HTTP10. If the hostname shouldn't
	// be set, then defaultHost will be nil
	DefaultHost *string `json:"defaultHost,omitempty" yaml:"defaultHost,omitempty"`
}

// HTTP2Settings provides HTTP/2 configuration on the listener.
// +k8s:deepcopy-gen=true
type HTTP2Settings struct {
	// InitialStreamWindowSize is the initial window size for a stream.
	InitialStreamWindowSize *uint32 `json:"initialStreamWindowSize,omitempty" yaml:"initialStreamWindowSize,omitempty"`
	// InitialConnectionWindowSize is the initial window size for a connection.
	InitialConnectionWindowSize *uint32 `json:"initialConnectionWindowSize,omitempty" yaml:"initialConnectionWindowSize,omitempty"`
	// MaxConcurrentStreams is the maximum number of concurrent streams that can be opened on a connection.
	MaxConcurrentStreams *uint32 `json:"maxConcurrentStreams,omitempty" yaml:"maxConcurrentStreams,omitempty"`
	// ResetStreamOnError determines if a stream or connection is reset on messaging error.
	ResetStreamOnError *bool `json:"resetStreamOnError,omitempty" yaml:"resetStreamOnError,omitempty"`
	// ConnectionKeepalive configures HTTP/2 PING-based keepalive settings.
	ConnectionKeepalive *HTTP2KeepaliveSettings `json:"connectionKeepalive,omitempty" yaml:"connectionKeepalive,omitempty"`
}

// HTTP2KeepaliveSettings configures HTTP/2 PING-based keepalive settings.
// +k8s:deepcopy-gen=true
type HTTP2KeepaliveSettings struct {
	// Interval specifies how often to send HTTP/2 PING frames.
	Interval *metav1.Duration `json:"interval,omitempty" yaml:"interval,omitempty"`
	// Timeout specifies how long to wait for a PING response.
	Timeout *metav1.Duration `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	// IntervalJitter specifies a random jitter percentage added to each interval (0-100).
	IntervalJitter *uint32 `json:"intervalJitter,omitempty" yaml:"intervalJitter,omitempty"`
	// IdleInterval specifies idle time before sending a PING.
	IdleInterval *metav1.Duration `json:"idleInterval,omitempty" yaml:"idleInterval,omitempty"`
}

// BackendHTTP3Settings provides HTTP/3 configuration for clusters.
// +k8s:deepcopy-gen=true
type BackendHTTP3Settings struct {
	// Mode determines when HTTP/3 is used to reach the backend: "Auto" or "Always".
	Mode string `json:"mode" yaml:"mode"`
}

// GRPCSettings provides gRPC configuration on the listener.
// +k8s:deepcopy-gen=true
type GRPCSettings struct {
	EnableGRPCWeb   *bool `json:"enableGRPCWeb,omitempty" yaml:"enableGRPCWeb,omitempty"`
	EnableGRPCStats *bool `json:"enableGRPCStats,omitempty" yaml:"enableGRPCStats,omitempty"`
}

// ResponseOverride defines the configuration to override specific responses with a custom one.
// +k8s:deepcopy-gen=true
type ResponseOverride struct {
	// Name is a unique name for a ResponseOverride configuration.
	// The xds translator only generates one CustomResponse filter for each unique name.
	Name string `json:"name" yaml:"name"`

	// Rules contains the list of rules to override responses.
	Rules []ResponseOverrideRule `json:"rules,omitempty"`
}

// ResponseOverrideRule defines the configuration for overriding a response.
// +k8s:deepcopy-gen=true
type ResponseOverrideRule struct {
	// Name is a generated name for the rule.
	Name string `json:"name"`
	// Match configuration.
	Match CustomResponseMatch `json:"match"`
	// Response configuration.
	Response *CustomResponse `json:"response,omitempty"`
	// Redirect configuration
	Redirect *Redirect `json:"redirect,omitempty"`
	// Source specifies the origin of the response this rule applies to.
	Source egv1a1.ResponseOverrideSource `json:"source,omitempty" yaml:"source,omitempty"`
}

// CustomResponseMatch defines the configuration for matching a user response to return a custom one.
// When more than one of statusCodes, requestHeaders and responseHeaders is specified, all of them must match.
// +k8s:deepcopy-gen=true
type CustomResponseMatch struct {
	// Status code to match on. The match evaluates to true if any of the matches are successful.
	StatusCodes []StatusCodeMatch `json:"statusCodes,omitempty"`

	// Request headers to match on. The match evaluates to true if all matches are successful.
	RequestHeaders []StringMatch `json:"requestHeaders,omitempty"`

	// Response headers to match on. The match evaluates to true if all matches are successful.
	ResponseHeaders []StringMatch `json:"responseHeaders,omitempty"`
}

// StatusCodeMatch defines the configuration for matching a status code.
// +k8s:deepcopy-gen=true
type StatusCodeMatch struct {
	// Value contains the value of the status code.
	Value *int `json:"value,omitempty"`

	// Range contains a range of status codes.
	Range *StatusCodeRange `json:"range,omitempty"`
}

// StatusCodeRange defines the configuration for define a range of status codes.
type StatusCodeRange struct {
	// Start of the range, including the start value.
	Start int `json:"start"`
	// End of the range, including the end value.
	End int `json:"end"`
}

// CustomResponse defines the configuration for returning a custom response.
// +k8s:deepcopy-gen=true
type CustomResponse struct {
	// Content Type of the response. This will be set in the Content-Type header.
	ContentType *string `json:"contentType,omitempty"`

	// Body of the Custom Response
	// Supports Envoy command operators for dynamic content (see https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators).
	Body []byte `json:"body,omitempty"`

	// StatusCode will be used for the response's status code.
	StatusCode *uint32 `json:"statusCode,omitempty"`

	// AddResponseHeaders defines header/value sets to be added to the headers of response.
	AddResponseHeaders []AddHeader `json:"addResponseHeaders,omitempty" yaml:"addResponseHeaders,omitempty"`
}

// Validate the fields within the CustomResponse structure
func (r *CustomResponse) Validate() error {
	var errs error
	if status := r.StatusCode; status != nil && (*status > 599 || *status < 100) {
		errs = errors.Join(errs, ErrDirectResponseStatusInvalid)
	}

	return errs
}

// CredentialInjection defines the configuration for injecting credentials into the request.
// +k8s:deepcopy-gen=true
type CredentialInjection struct {
	// Name is a unique name for a CredentialInjection configuration.
	// The xds translator only generates one CredentialInjecor filter for each unique name.
	Name string `json:"name" yaml:"name"`

	// Header is the name of the header where the credentials are injected.
	// If not specified, the credentials are injected into the Authorization header.
	Header *string `json:"header,omitempty"`

	// Whether to overwrite the value or not if the injected headers already exist.
	// If not specified, the default value is false.
	Overwrite *bool `json:"overwrite,omitempty"`

	// Credential is the credential to be injected.
	Credential PrivateBytes `json:"credential"`
}

func (c *CredentialInjection) Validate() error {
	if len(c.Credential) == 0 {
		return ErrCredentialInjectionCredentialEmpty
	}
	return nil
}

// HealthCheckSettings provides HealthCheck configuration on the HTTP/HTTPS listener.
// +k8s:deepcopy-gen=true
type HealthCheckSettings egv1a1.HealthCheckSettings

// HeaderSettings provides configuration related to header processing on the listener.
// +k8s:deepcopy-gen=true
type HeaderSettings struct {
	// EnableEnvoyHeaders controls if "x-envoy-" headers are added by the HTTP Router filter.
	// The default is to suppress these headers.
	// Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/router/v3/router.proto#extensions-filters-http-router-v3-router
	EnableEnvoyHeaders bool `json:"enableEnvoyHeaders,omitempty" yaml:"enableEnvoyHeaders,omitempty"`

	// DisableRateLimitHeaders controls if "x-ratelimit-" headers are added by the HTTP Router filter.
	// The default is to emit these headers.
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ratelimit/v3/rate_limit.proto#extensions-filters-http-ratelimit-v3-ratelimit
	DisableRateLimitHeaders bool `json:"disableRateLimitHeaders,omitempty" yaml:"disableRateLimitHeaders,omitempty"`

	// DisableRetryAfterHeader controls if a "Retry-After" header is added to rate-limited 429 responses.
	// The default is to emit this header.
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ratelimit/v3/rate_limit.proto#extensions-filters-http-ratelimit-v3-ratelimit
	DisableRetryAfterHeader bool `json:"disableRetryAfterHeader,omitempty" yaml:"disableRetryAfterHeader,omitempty"`

	// Configure Envoy proxy how to handle the x-forwarded-client-cert (XFCC) HTTP header.
	// refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/network/http_connection_manager/v3/http_connection_manager.proto#envoy-v3-api-enum-extensions-filters-network-http-connection-manager-v3-httpconnectionmanager-forwardclientcertdetails
	XForwardedClientCert *XForwardedClientCert `json:"xForwardedClientCert,omitempty" yaml:"xForwardedClientCert,omitempty"`

	// WithUnderscoresAction configures the action to take when an HTTP header with underscores
	// is encountered. The default action is to reject the request.
	// Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto#envoy-v3-api-enum-config-core-v3-httpprotocoloptions-headerswithunderscoresaction
	WithUnderscoresAction WithUnderscoresAction `json:"withUnderscoresAction,omitempty" yaml:"withUnderscoresAction,omitempty"`

	// RequestID configures Envoy's behavior for handling the `X-Request-ID` header.
	// Defaults to `Generate` and builds the `X-Request-ID` for every request and ignores pre-existing values from the edge.
	// (An "edge request" refers to a request from an external client to the Envoy entrypoint.)
	RequestID *RequestIDAction `json:"requestID,omitempty" yaml:"requestID,omitempty"`

	// EarlyRequestHeaderMutations defines an ordered list of header mutations applied before envoy
	// request processing (routing, tracing and built-in header manipulation).
	EarlyRequestHeaderMutations []HeaderMutation `json:"earlyRequestHeaderMutations,omitempty" yaml:"earlyRequestHeaderMutations,omitempty"`

	// LateResponseHeaderMutations defines an ordered list of header mutations applied after envoy
	// response processing.
	LateResponseHeaderMutations []HeaderMutation `json:"lateResponseHeaderMutations,omitempty" yaml:"lateResponseHeaderMutations,omitempty"`

	// MaxRequestHeadersKB defines the maximum request headers size in KiB allowed for incoming connections.
	// Maps to the Envoy `max_request_headers_kb` HTTP connection manager setting.
	MaxRequestHeadersKB *uint32 `json:"maxRequestHeadersKB,omitempty" yaml:"maxRequestHeadersKB,omitempty"`
}

// ClientTimeout sets the timeout configuration for downstream connections
// +k8s:deepcopy-gen=true
type ClientTimeout struct {
	// Timeout settings for TCP (not HTTP).
	TCP *TCPClientTimeout `json:"tcp,omitempty" yaml:"tcp,omitempty"`

	// Timeout settings for HTTP.
	HTTP *HTTPClientTimeout `json:"http,omitempty" yaml:"http,omitempty"`

	// Timeout settings for UDP.
	UDP *UDPClientTimeout `json:"udp,omitempty" yaml:"udp,omitempty"`
}

// UDPClientTimeout set the configuration for client UDP sessions.
// +k8s:deepcopy-gen=true
type UDPClientTimeout struct {
	// IdleTimeout for a UDP session. Idle time is defined as a period in which there are no
	// datagrams sent or received on either the upstream or downstream side of the session.
	IdleTimeout *metav1.Duration `json:"idleTimeout,omitempty" yaml:"idleTimeout,omitempty"`
}

// TCPClientTimeout set the configuration for client TCP (not HTTP).
// +k8s:deepcopy-gen=true
type TCPClientTimeout struct {
	// IdleTimeout for a TCP connection. Idle time is defined as a period in which there are no
	// bytes sent or received on either the upstream or downstream connection.
	IdleTimeout *metav1.Duration `json:"idleTimeout,omitempty" yaml:"idleTimeout,omitempty"`
	// TLSHandshakeTimeout for a TCP connection. The maximum time to complete transport level connection negotiation
	// (e.g. the TLS handshake) after a connection is accepted.
	// If this expires before the transport reports connection establishment, the connection is summarily closed.
	TLSHandshakeTimeout *metav1.Duration `json:"tlsHandshakeTimeout,omitempty" yaml:"tlsHandshakeTimeout,omitempty"`
	// ConnectionInspectionTimeout is the maximum time to wait for initial inspection
	// (TLS / SNI and protocol detection, or HTTP protocol parsing) of an incoming connection.
	// If exceeded, the connection is dropped.
	ConnectionInspectionTimeout *metav1.Duration `json:"connectionInspectionTimeout,omitempty" yaml:"connectionInspectionTimeout,omitempty"`
}

// HTTPClientTimeout set the configuration for client HTTP.
// +k8s:deepcopy-gen=true
type HTTPClientTimeout struct {
	// The duration envoy waits for the complete request reception. This timer starts upon request
	// initiation and stops when either the last byte of the request is sent upstream or when the response begins.
	RequestReceivedTimeout *metav1.Duration `json:"requestReceivedTimeout,omitempty" yaml:"requestReceivedTimeout,omitempty"`
	// RequestHeadersReceivedTimeout is the duration envoy waits for the request headers to arrive.
	// The timer is activated when the first byte of the headers is received,
	// and is disarmed when the last byte of the headers has been received.
	RequestHeadersReceivedTimeout *metav1.Duration `json:"requestHeadersReceivedTimeout,omitempty" yaml:"requestHeadersReceivedTimeout,omitempty"`
	// IdleTimeout for an HTTP connection. Idle time is defined as a period in which there are no active requests in the connection.
	IdleTimeout *metav1.Duration `json:"idleTimeout,omitempty" yaml:"idleTimeout,omitempty"`
	// The stream idle timeout for connections managed by the connection manager.
	// If not specified, this defaults to 5 minutes. The default value was selected
	// so as not to interfere with any smaller configured timeouts that may have
	// existed in configurations prior to the introduction of this feature, while
	// introducing robustness to TCP connections that terminate without a FIN.
	StreamIdleTimeout *metav1.Duration `json:"streamIdleTimeout,omitempty" yaml:"streamIdleTimeout,omitempty"`
}

// HTTPRoute holds the route information associated with the HTTP Route
// +k8s:deepcopy-gen=true
type HTTPRoute struct {
	// Name of the HTTPRoute
	Name string `json:"name" yaml:"name"`
	// StatName is the name of the route used for statistics and metrics.
	StatName *string `json:"statName,omitempty" yaml:"statName,omitempty"`
	// Hostname that the route matches against
	Hostname string `json:"hostname" yaml:"hostname,omitempty"`
	// IsHTTP2 is set if the route is configured to serve HTTP2 traffic
	IsHTTP2 bool `json:"isHTTP2" yaml:"isHTTP2"`
	// PathMatch defines the match conditions on the path.
	PathMatch *StringMatch `json:"pathMatch,omitempty" yaml:"pathMatch,omitempty"`
	// HeaderMatches define the match conditions on the request headers for this route.
	HeaderMatches []*StringMatch `json:"headerMatches,omitempty" yaml:"headerMatches,omitempty"`
	// QueryParamMatches define the match conditions on the query parameters.
	QueryParamMatches []*StringMatch `json:"queryParamMatches,omitempty" yaml:"queryParamMatches,omitempty"`
	// CookieMatches define the match conditions on the request cookies for this route.
	CookieMatches []*StringMatch `json:"cookieMatches,omitempty" yaml:"cookieMatches,omitempty"`
	// AddRequestHeaders defines header/value sets to be added to the headers of requests.
	AddRequestHeaders []AddHeader `json:"addRequestHeaders,omitempty" yaml:"addRequestHeaders,omitempty"`
	// RemoveRequestHeaders defines a list of headers to be removed from requests.
	RemoveRequestHeaders []string `json:"removeRequestHeaders,omitempty" yaml:"removeRequestHeaders,omitempty"`
	// AddResponseHeaders defines header/value sets to be added to the headers of response.
	AddResponseHeaders []AddHeader `json:"addResponseHeaders,omitempty" yaml:"addResponseHeaders,omitempty"`
	// RemoveResponseHeaders defines a list of headers to be removed from response.
	RemoveResponseHeaders []string `json:"removeResponseHeaders,omitempty" yaml:"removeResponseHeaders,omitempty"`
	// Direct responses to be returned for this route. Takes precedence over Destinations and Redirect.
	DirectResponse *CustomResponse `json:"directResponse,omitempty" yaml:"directResponse,omitempty"`
	// Redirections to be returned for this route. Takes precedence over Destinations.
	Redirect *Redirect `json:"redirect,omitempty" yaml:"redirect,omitempty"`
	// Destination that requests to this HTTPRoute will be mirrored to
	Mirrors []*MirrorPolicy `json:"mirrors,omitempty" yaml:"mirrors,omitempty"`
	// Destination associated with this matched route.
	Destination *RouteDestination `json:"destination,omitempty" yaml:"destination,omitempty"`
	// Rewrite to be changed for this route.
	URLRewrite *URLRewrite `json:"urlRewrite,omitempty" yaml:"urlRewrite,omitempty"`
	// Credentials to be injected into the request.
	CredentialInjection *CredentialInjection `json:"credentialInjection,omitempty" yaml:"credentialInjection,omitempty"`
	// GRPCJSONTranscoder defines the gRPC-JSON transcoding configuration for this route.
	GRPCJSONTranscoder *GRPCJSONTranscoder `json:"grpcJSONTranscoder,omitempty" yaml:"grpcJSONTranscoder,omitempty"`
	// ExtensionRefs holds unstructured resources that were introduced by an extension and used on the HTTPRoute as extensionRef filters or on the backendRef as a dynamic backend
	ExtensionRefs []*UnstructuredRef `json:"extensionRefs,omitempty" yaml:"extensionRefs,omitempty"`
	// ExtensionServerPolicies holds unstructured resources that were introduced by an extension and
	// target this route: either the whole HTTPRoute/GRPCRoute (targetRef without sectionName) or one
	// of its rules (targetRef with a sectionName matching the rule).
	ExtensionServerPolicies []*UnstructuredRef `json:"extensionServerPolicies,omitempty" yaml:"extensionServerPolicies,omitempty"`
	// Traffic holds the features associated with BackendTrafficPolicy
	Traffic *TrafficFeatures `json:"traffic,omitempty" yaml:"traffic,omitempty"`
	// Security holds the features associated with SecurityPolicy
	Security *SecurityFeatures `json:"security,omitempty" yaml:"security,omitempty"`
	// EnvoyExtension holds the features associated with EnvoyExtensionPolicy
	EnvoyExtensions *EnvoyExtensionFeatures `json:"envoyExtensions,omitempty" yaml:"envoyExtensions,omitempty"`
	// UseClientProtocol enables using the same protocol upstream that was used downstream
	UseClientProtocol *bool `json:"useClientProtocol,omitempty" yaml:"useClientProtocol,omitempty"`
	// Metadata is used to enrich envoy route metadata with user and provider-specific information
	Metadata *ResourceMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// SessionPersistence holds the configuration for session persistence.
	SessionPersistence *SessionPersistence `json:"sessionPersistence,omitempty" yaml:"sessionPersistence,omitempty"`
	// Timeout is the time until which entire response is received from the upstream.
	Timeout *metav1.Duration `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	// Retry defines the retry policy for the route.
	// This is derived from the core Gateway API, and should take precedence over Traffic.Retry.
	Retry *Retry `json:"retry,omitempty" yaml:"retry,omitempty"`
	// CORS defines the CORS policy for the route.
	// This is derived from the core Gateway API, and should take precedence over Security.CORS.
	CORS *CORS `json:"cors,omitempty" yaml:"cors,omitempty"`
}

func (h *HTTPRoute) GetRetry() *Retry {
	if h.Retry != nil {
		return h.Retry
	}

	if h.Traffic != nil {
		return h.Traffic.Retry
	}

	return nil
}

func (h *HTTPRoute) NeedsClusterPerSetting() bool {
	return len(h.ClusterPerSettingReasons()) > 0
}

// ClusterPerSettingReasons returns why each of HTTPRoute's destination settings needs its own cluster,
// or nil when they can share one.
func (h *HTTPRoute) ClusterPerSettingReasons() []string {
	var reasons []string
	if h.Traffic != nil &&
		h.Traffic.LoadBalancer != nil &&
		(h.Traffic.LoadBalancer.PreferLocal != nil || len(h.Traffic.LoadBalancer.WeightedZones) > 0) {
		reasons = append(reasons, "the load balancer uses preferLocal or weightedZones")
	}
	// When the destination has both valid and invalid backend weights, we use weighted clusters to distribute between
	// valid backends and the `invalid-backend-cluster` for 500/503 responses according to their configured weights.
	if weights := h.Destination.ToBackendWeights(); weights.Invalid > 0 || weights.NoEndpoints > 0 {
		reasons = append(reasons, "some backendRefs are invalid or have no endpoints")
	}
	return append(reasons, h.Destination.ClusterPerSettingReasons()...)
}

// IsDynamicResolverRoute reports whether h's destination is a dynamic resolver.
func (h *HTTPRoute) IsDynamicResolverRoute() bool {
	// Only checks Settings, never BackendClusterRefs: a dynamic-resolver backend is never
	// merge-eligible, so its setting always lives in Settings.
	return h.Destination != nil && len(h.Destination.Settings) == 1 && h.Destination.Settings[0].IsDynamicResolver
}

// DNS contains configuration options for DNS resolution.
// +k8s:deepcopy-gen=true
type DNS struct {
	// DNSRefreshRate specifies the rate at which DNS records should be refreshed.
	DNSRefreshRate *metav1.Duration `json:"dnsRefreshRate,omitempty"`
	// RespectDNSTTL indicates whether the DNS Time-To-Live (TTL) should be respected.
	RespectDNSTTL *bool `json:"respectDnsTtl,omitempty"`
	// LookupFamily allows to configure the dns lookup policy
	LookupFamily *egv1a1.DNSLookupFamily `json:"lookupFamily,omitempty"`
	// Name is a unique name for a DNS configuration.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
}

// SessionPersistence defines the desired state of SessionPersistence.
// +k8s:deepcopy-gen=true
type SessionPersistence struct {
	// Cookie defines the configuration for cookie-based session persistence.
	// Either Cookie or Header must be non-empty.
	Cookie *CookieBasedSessionPersistence `json:"cookie,omitempty" yaml:"cookie,omitempty"`
	// Header defines the configuration for header-based session persistence.
	// Either Cookie or Header must be non-empty.
	Header *HeaderBasedSessionPersistence `json:"header,omitempty" yaml:"header,omitempty"`
}

// CookieBasedSessionPersistence defines the configuration for cookie-based session persistence.
// +k8s:deepcopy-gen=true
type CookieBasedSessionPersistence struct {
	// Name defines the name of the persistent session token.
	Name string `json:"name"`

	TTL *metav1.Duration `json:"ttl,omitempty" yaml:"ttl,omitempty"`
}

// HeaderBasedSessionPersistence defines the configuration for header-based session persistence.
// +k8s:deepcopy-gen=true
type HeaderBasedSessionPersistence struct {
	// Name defines the name of the persistent session token.
	Name string `json:"name"`
}

// Compression holds the configuration for HTTP compression.
// +k8s:deepcopy-gen=true
type Compression struct {
	// Type of compression to be used.
	Type egv1a1.CompressorType `json:"type" yaml:"type"`
	// ChooseFirst indicates this compressor is preferred when q-values in Accept-Encoding are equal.
	ChooseFirst bool `json:"chooseFirst,omitempty" yaml:"chooseFirst,omitempty"`
	// MinContentLength defines the minimum response size in bytes to apply compression.
	MinContentLength *uint32 `json:"minContentLength,omitempty" yaml:"minContentLength,omitempty"`
	// Gzip holds the custom settings for the Gzip compressor library.
	// It is only set when Type is Gzip and at least one setting is specified.
	Gzip *egv1a1.GzipCompressor `json:"gzip,omitempty" yaml:"gzip,omitempty"`
	// Brotli holds the custom settings for the Brotli compressor library.
	// It is only set when Type is Brotli and at least one setting is specified.
	Brotli *egv1a1.BrotliCompressor `json:"brotli,omitempty" yaml:"brotli,omitempty"`
	// Zstd holds the custom settings for the Zstd compressor library.
	// It is only set when Type is Zstd and at least one setting is specified.
	Zstd *egv1a1.ZstdCompressor `json:"zstd,omitempty" yaml:"zstd,omitempty"`
}

// ClusterTrafficFeatures holds the TrafficFeatures fields that translate to Envoy cluster (CDS)
// configuration. Route- and HCM-scoped features live on TrafficFeatures instead.
// +k8s:deepcopy-gen=true
type ClusterTrafficFeatures struct {
	// load balancer policy to use when routing to the backend endpoints.
	LoadBalancer *LoadBalancer `json:"loadBalancer,omitempty" yaml:"loadBalancer,omitempty"`
	// Proxy Protocol Settings
	ProxyProtocol *ProxyProtocol `json:"proxyProtocol,omitempty" yaml:"proxyProtocol,omitempty"`
	// HealthCheck defines the configuration for health checking on the upstream.
	HealthCheck *HealthCheck `json:"healthCheck,omitempty" yaml:"healthCheck,omitempty"`
	// AdmissionControl defines the schema for admission control based on success rate.
	AdmissionControl *AdmissionControl `json:"admissionControl,omitempty" yaml:"admissionControl,omitempty"`
	// Circuit Breaker Settings
	CircuitBreaker *CircuitBreaker `json:"circuitBreaker,omitempty" yaml:"circuitBreaker,omitempty"`
	// Request and connection timeout settings. Holds the full Timeout rather than ClusterTimeout
	// because TrafficFeatures inlines this struct, and its route and filter paths read the
	// route-scoped members through the promoted field. Cluster translation takes
	// Timeout.ClusterOnly(), which is what keeps those members out of CDS.
	Timeout *Timeout `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	// TcpKeepalive settings associated with the upstream client connection.
	TCPKeepalive *TCPKeepalive `json:"tcpKeepalive,omitempty" yaml:"tcpKeepalive,omitempty"`
	// settings of upstream connection
	BackendConnection *BackendConnection `json:"backendConnection,omitempty" yaml:"backendConnection,omitempty"`
	// HTTP2 provides HTTP/2 configuration for clusters
	// +optional
	HTTP2 *HTTP2Settings `json:"http2,omitempty" yaml:"http2,omitempty"`
	// HTTP3 provides HTTP/3 configuration for clusters
	// +optional
	HTTP3 *BackendHTTP3Settings `json:"http3,omitempty" yaml:"http3,omitempty"`
	// HTTP1 provides HTTP/1 upstream protocol configuration for clusters
	// +optional
	HTTP1 *HTTP1Settings `json:"http1,omitempty" yaml:"http1,omitempty"`
	// DNS is used to configure how DNS resolution is handled by the Envoy Proxy cluster
	DNS *DNS `json:"dns,omitempty" yaml:"dns,omitempty"`
}

// ForProtocol returns the part of cf that a cluster serving protocol p uses, or nil when none of
// it does. This is the one place that decides which settings reach which kind of cluster: UDP
// and TCP clusters only take what ir.UDPRoute and ir.TCPRoute carry, and a gRPC cluster always
// speaks HTTP/2, so HTTP/1 settings are dropped. Route-scoped timeouts never reach a cluster.
func (cf *ClusterTrafficFeatures) ForProtocol(p AppProtocol) *ClusterTrafficFeatures {
	if cf == nil {
		return nil
	}
	var out *ClusterTrafficFeatures
	switch p {
	case UDP:
		out = &ClusterTrafficFeatures{
			LoadBalancer:   cf.LoadBalancer.DeepCopy(),
			HealthCheck:    cf.HealthCheck.UDPOnly(),
			CircuitBreaker: cf.CircuitBreaker.UDPOnly(),
			DNS:            cf.DNS.DeepCopy(),
		}
	case TCP:
		out = &ClusterTrafficFeatures{
			LoadBalancer:      cf.LoadBalancer.DeepCopy(),
			ProxyProtocol:     cf.ProxyProtocol.DeepCopy(),
			HealthCheck:       cf.HealthCheck.NonUDP(),
			CircuitBreaker:    cf.CircuitBreaker.DeepCopy(),
			Timeout:           cf.Timeout.ClusterOnly().AsTimeout(),
			TCPKeepalive:      cf.TCPKeepalive.DeepCopy(),
			BackendConnection: cf.BackendConnection.DeepCopy(),
			DNS:               cf.DNS.DeepCopy(),
		}
	default:
		out = cf.DeepCopy()
		out.HealthCheck = cf.HealthCheck.NonUDP()
		out.Timeout = cf.Timeout.ClusterOnly().AsTimeout()
		if p == GRPC {
			out.HTTP1 = nil
		}
	}
	if *out == (ClusterTrafficFeatures{}) {
		return nil
	}
	return out
}

// TrafficFeatures holds the information associated with the Backend Traffic Policy.
// +k8s:deepcopy-gen=true
type TrafficFeatures struct {
	// ClusterTrafficFeatures holds the cluster (CDS) scoped fields. Inlined, so serialization and
	// promoted field access (e.g. tf.CircuitBreaker) are unchanged.
	ClusterTrafficFeatures `json:",inline" yaml:",inline"`
	// RateLimit defines the more specific match conditions as well as limits for ratelimiting
	// the requests on this route.
	RateLimit *RateLimit `json:"rateLimit,omitempty" yaml:"rateLimit,omitempty"`
	// BandwidthLimit defines bandwidth limiting for the backend.
	BandwidthLimit *BandwidthLimit `json:"bandwidthLimit,omitempty" yaml:"bandwidthLimit,omitempty"`
	// FaultInjection defines the schema for injecting faults into HTTP requests.
	FaultInjection *FaultInjection `json:"faultInjection,omitempty" yaml:"faultInjection,omitempty"`
	// Retry settings
	Retry *Retry `json:"retry,omitempty" yaml:"retry,omitempty"`
	// ResponseOverride defines the schema for overriding the response.
	ResponseOverride *ResponseOverride `json:"responseOverride,omitempty" yaml:"responseOverride,omitempty"`
	// Compression settings for HTTP Response
	Compression []*Compression `json:"compression,omitempty" yaml:"compression,omitempty"`
	// HTTPUpgrade defines the schema for upgrading the HTTP protocol.
	HTTPUpgrade []HTTPUpgradeConfig `json:"httpUpgrade,omitempty" yaml:"httpUpgrade,omitempty"`
	// Telemetry defines the schema for telemetry configuration.
	Telemetry *BackendTelemetry `json:"telemetry,omitempty" yaml:"telemetry,omitempty"`
	// RequestBuffer defines the schema for enabling buffered requests
	RequestBuffer *RequestBuffer `json:"requestBuffer,omitempty" yaml:"requestBuffer,omitempty"`
	// RequestBodyBufferLimit is the maximum number of bytes Envoy may buffer for an individual request body.
	RequestBodyBufferLimit *uint64 `json:"requestBodyBufferLimit,omitempty" yaml:"requestBodyBufferLimit,omitempty"`
}

// ClusterFeatures returns the cluster-scoped subset of these traffic features, or nil if there are
// none. Nil-safe, so callers holding a possibly-nil *TrafficFeatures can pass the result straight
// to the cluster translation path.
func (b *TrafficFeatures) ClusterFeatures() *ClusterTrafficFeatures {
	if b == nil {
		return nil
	}
	return &b.ClusterTrafficFeatures
}

// BackendTelemetry defines the telemetry configuration for the backend.
// +k8s:deepcopy-gen=true
type BackendTelemetry struct {
	Tracing *BackendTracing `json:"tracing,omitempty" yaml:"tracing,omitempty"`
	Metrics *BackendMetrics `json:"metrics,omitempty" yaml:"metrics,omitempty"`
}

// BackendTracing defines the tracing configuration for the backend.
// +k8s:deepcopy-gen=true
type BackendTracing struct {
	SamplingFraction        *gwapiv1.Fraction       `json:"samplingFraction,omitempty" yaml:"samplingFraction,omitempty"`
	ClientSamplingFraction  *gwapiv1.Fraction       `json:"clientSamplingFraction,omitempty" yaml:"clientSamplingFraction,omitempty"`
	OverallSamplingFraction *gwapiv1.Fraction       `json:"overallSamplingFraction,omitempty" yaml:"overallSamplingFraction,omitempty"`
	CustomTags              []CustomTagMapEntry     `json:"customTags,omitempty" yaml:"customTags,omitempty"`
	Tags                    []MapEntry              `json:"tags,omitempty" yaml:"tags,omitempty"`
	SpanName                *egv1a1.TracingSpanName `json:"spanName,omitempty" yaml:"spanName,omitempty"`
}

// BackendMetrics defines the metrics configuration for the backend.
// +k8s:deepcopy-gen=true
type BackendMetrics struct {
	RouteStatName *string `json:"routeStatName,omitempty" yaml:"routeStatName,omitempty"`
}

// +k8s:deepcopy-gen=true
type HTTPUpgradeConfig struct {
	Type    string         `json:"type" yaml:"type"`
	Connect *ConnectConfig `json:"connect,omitempty" yaml:"connect,omitempty"`
}

// ConnectConfig indicates whether the CONNECT should be terminated.
//
// +k8s:deepcopy-gen=true
type ConnectConfig struct {
	Terminate bool `json:"terminate" yaml:"terminate"`
}

// HasConnectUpgrade returns true if the HTTP CONNECT upgrade is enabled.
func (b *TrafficFeatures) HasConnectUpgrade() bool {
	if b == nil {
		return false
	}
	for _, protocol := range b.HTTPUpgrade {
		if strings.EqualFold(protocol.Type, "CONNECT") {
			return true
		}
	}
	return false
}

func (b *TrafficFeatures) Validate() error {
	var errs error

	if b.LoadBalancer != nil {
		if err := b.LoadBalancer.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if b.HealthCheck != nil {
		if err := b.HealthCheck.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

// SecurityFeatures holds the information associated with the Security Policy.
// +k8s:deepcopy-gen=true
type SecurityFeatures struct {
	// CORS policy for the route.
	CORS *CORS `json:"cors,omitempty" yaml:"cors,omitempty"`
	// CSRF policy for the route.
	CSRF *CSRF `json:"csrf,omitempty" yaml:"csrf,omitempty"`
	// JWT defines the schema for authenticating HTTP requests using JSON Web Tokens (JWT).
	JWT *JWT `json:"jwt,omitempty" yaml:"jwt,omitempty"`
	// OIDC defines the schema for authenticating HTTP requests using OpenID Connect (OIDC).
	OIDC *OIDC `json:"oidc,omitempty" yaml:"oidc,omitempty"`
	// APIKeyAuth defines the schema for the API Key Authentication.
	APIKeyAuth *APIKeyAuth `json:"apiKeyAuth,omitempty" yaml:"apiKeyAuth,omitempty"`
	// BasicAuth defines the schema for the HTTP Basic Authentication.
	BasicAuth *BasicAuth `json:"basicAuth,omitempty" yaml:"basicAuth,omitempty"`
	// ExtAuth defines the schema for the external authorization.
	ExtAuth *ExtAuth `json:"extAuth,omitempty" yaml:"extAuth,omitempty"`
	// Authorization defines the schema for the authorization.
	Authorization *Authorization `json:"authorization,omitempty" yaml:"authorization,omitempty"`
}

// EnvoyExtensionFeatures holds the information associated with the Envoy Extension Policy.
// +k8s:deepcopy-gen=true
type EnvoyExtensionFeatures struct {
	// Backends maps extension aliases to cluster names in Xds.ExtensionBackends.
	Backends map[string]string `json:"backends,omitempty" yaml:"backends,omitempty"`
	// External Processing extensions
	ExtProcs []ExtProc `json:"extProcs,omitempty" yaml:"extProcs,omitempty"`
	// Wasm extensions
	Wasms []Wasm `json:"wasms,omitempty" yaml:"wasms,omitempty"`
	// Lua extensions
	Luas []Lua `json:"luas,omitempty" yaml:"luas,omitempty"`
	// Dynamic Module extensions
	DynamicModules []DynamicModule `json:"dynamicModules,omitempty" yaml:"dynamicModules,omitempty"`
}

// ExtensionBackend holds a callout destination and its cluster settings.
// +k8s:deepcopy-gen=true
type ExtensionBackend struct {
	RouteDestination `json:",inline" yaml:",inline"`
	Traffic          *TrafficFeatures `json:"traffic,omitempty" yaml:"traffic,omitempty"`
}

// UnstructuredRef holds unstructured data for an arbitrary k8s resource introduced by an extension
// Envoy Gateway does not need to know about the resource types in order to store and pass the data for these objects
// to an extension.
//
// +k8s:deepcopy-gen=true
type UnstructuredRef struct {
	// Name uniquely identifies this resource within a single Xds.ExtensionResources registry, in
	// which case Object is nil here and must be looked up by Name. It is derived from the
	// resource's GroupVersionKind and namespaced name as "<group>/<kind>/<namespace>/<name>",
	// lowercasing only the group and kind, e.g. "foo.example.io/bar/default/my-bar". When Group
	// is empty, the leading segment is omitted: "<kind>/<namespace>/<name>". Empty when Object is
	// embedded directly instead (no gateway scope was available to dedup against).
	//
	// +optional
	Name string `json:"name,omitempty" yaml:"name,omitempty"`

	Object *unstructured.Unstructured `json:"object,omitempty" yaml:"object,omitempty"`
}

// RegexMatchReplace defines the schema for modifying HTTP request path using regex.
//
// +k8s:deepcopy-gen=true
type RegexMatchReplace struct {
	// Pattern matches a regular expression against the value of the HTTP Path.The regex string must
	// adhere to the syntax documented in https://github.com/google/re2/wiki/Syntax.
	Pattern string `json:"pattern" yaml:"pattern"`
	// Substitution is an expression that replaces the matched portion.The expression may include numbered
	// capture groups that adhere to syntax documented in https://github.com/google/re2/wiki/Syntax.
	Substitution string `json:"substitution" yaml:"substitution"`
}

// CORS holds the Cross-Origin Resource Sharing (CORS) policy for the route.
//
// +k8s:deepcopy-gen=true
type CORS struct {
	// AllowOrigins defines the origins that are allowed to make requests.
	AllowOrigins []*StringMatch `json:"allowOrigins,omitempty" yaml:"allowOrigins,omitempty"`
	// AllowMethods defines the methods that are allowed to make requests.
	AllowMethods []string `json:"allowMethods,omitempty" yaml:"allowMethods,omitempty"`
	// AllowHeaders defines the headers that are allowed to be sent with requests.
	AllowHeaders []string `json:"allowHeaders,omitempty" yaml:"allowHeaders,omitempty"`
	// ExposeHeaders defines the headers that can be exposed in the responses.
	ExposeHeaders []string `json:"exposeHeaders,omitempty" yaml:"exposeHeaders,omitempty"`
	// MaxAge defines how long the results of a preflight request can be cached.
	MaxAge *metav1.Duration `json:"maxAge,omitempty" yaml:"maxAge,omitempty"`
	// AllowCredentials indicates whether a request can include user credentials.
	AllowCredentials bool `json:"allowCredentials,omitempty" yaml:"allowCredentials,omitempty"`
}

// CSRF holds the Cross-Site Request Forgery (CSRF) policy for the route.
//
// +k8s:deepcopy-gen=true
type CSRF struct {
	// ShadowFraction is the fraction of requests evaluated in shadow/dry-run mode.
	// The remaining requests are enforced. nil means 0%, i.e. everything is enforced.
	ShadowFraction *gwapiv1.Fraction `json:"shadowFraction,omitempty" yaml:"shadowFraction,omitempty"`
	// AdditionalOrigins specifies additional origins that are allowed.
	AdditionalOrigins []*StringMatch `json:"additionalOrigins,omitempty" yaml:"additionalOrigins,omitempty"`
}

// JWT defines the schema for authenticating HTTP requests using
// JSON Web Tokens (JWT).
//
// +k8s:deepcopy-gen=true
type JWT struct {
	// AllowMissing determines whether a missing JWT is acceptable.
	AllowMissing bool `json:"allowMissing,omitempty" yaml:"allowMissing,omitempty"`

	// AllowMissingOrFailed determines whether a missing or invalid JWT is tolerated.
	// When true it supersedes AllowMissing and maps to Envoy's `allow_missing_or_failed`.
	AllowMissingOrFailed bool `json:"allowMissingOrFailed,omitempty" yaml:"allowMissingOrFailed,omitempty"`

	// Providers defines a list of JSON Web Token (JWT) authentication providers.
	Providers []JWTProvider `json:"providers,omitempty" yaml:"providers,omitempty"`

	// Name is a unique name for this JWT configuration. The xds translator uses
	// it as the jwt_authn requirement name, so JWTs that share a name must be equal.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
}

// JWTProvider defines the schema for the JWT Provider.
//
// +k8s:deepcopy-gen=true
type JWTProvider struct {
	// Name defines a unique name for the JWT provider. A name can have a variety of forms,
	// including RFC1123 subdomains, RFC 1123 labels, or RFC 1035 labels.
	Name string `json:"name"`

	// Issuer is the principal that issued the JWT and takes the form of a URL or email address.
	Issuer string `json:"issuer,omitempty"`

	// Audiences is a list of JWT audiences allowed access. For additional details, see
	// https://tools.ietf.org/html/rfc7519#section-4.1.3. If not provided, JWT audiences
	// are not checked.
	Audiences []string `json:"audiences,omitempty"`

	// RemoteJWKS defines how to fetch and cache JSON Web Key Sets (JWKS) from a remote
	// HTTP/HTTPS endpoint.
	RemoteJWKS *RemoteJWKS `json:"remoteJWKS,omitempty"`

	// LocalJWKS defines a JSON Web Key Set (JWKS) that is stored in a string.
	LocalJWKS *string `json:"localJWKS,omitempty"`

	// ClaimToHeaders is a list of JWT claims that must be extracted into HTTP request headers
	// For examples, following config:
	// The claim must be of type; string, int, double, bool. Array type claims are not supported
	ClaimToHeaders []egv1a1.ClaimToHeader `json:"claimToHeaders,omitempty"`

	// RecomputeRoute clears the route cache and recalculates the routing decision.
	// This field must be enabled if the headers generated from the claim are used for
	// route matching decisions. If the recomputation selects a new route, features targeting
	// the new matched route will be applied.
	RecomputeRoute *bool `json:"recomputeRoute,omitempty"`

	// ExtractFrom defines different ways to extract the JWT token from HTTP request.
	// If empty, it defaults to extract JWT token from the Authorization HTTP request header using Bearer schema
	// or access_token from query parameters.
	ExtractFrom *egv1a1.JWTExtractor `json:"extractFrom,omitempty"`

	// Sanitize removes the JWT from the request after it is verified.
	Sanitize *bool `json:"sanitize,omitempty"`
}

// RemoteJWKSBackend holds the configuration for a remote JWKS backend.
//
// +k8s:deepcopy-gen=true
type RemoteJWKS struct {
	// Destination defines the destination for the OIDC Provider.
	Destination *RouteDestination `json:"destination,omitempty"`

	// Traffic contains configuration for traffic features for the OIDC Provider
	Traffic *TrafficFeatures `json:"traffic,omitempty"`

	// URI is the HTTPS URI to fetch the JWKS. Envoy's system trust bundle is used to validate the server certificate.
	// If a custom trust bundle is needed, it can be specified in a BackendTLSConfig resource and target the BackendRefs.
	URI string `json:"uri"`

	// Duration after which the cached JWKS should be expired. If not specified, default cache duration is 5 minutes.
	CacheDuration *metav1.Duration `json:"cacheDuration,omitempty"`

	// FailedRefetchDuration is the interval Envoy waits before re-fetching the JWKS after a
	// failed fetch. If not specified, Envoy's default of 1 second is used.
	FailedRefetchDuration *metav1.Duration `json:"failedRefetchDuration,omitempty"`
}

// OIDC defines the schema for authenticating HTTP requests using
// OpenID Connect (OIDC).
//
// +k8s:deepcopy-gen=true
type OIDC struct {
	// Name is a unique name for an OIDC configuration.
	// The xds translator only generates one OAuth2 filter for each unique name.
	Name string `json:"name" yaml:"name"`

	// The OIDC Provider configuration.
	Provider OIDCProvider `json:"provider" yaml:"provider"`

	// The OIDC client ID to be used in the
	// [Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).
	ClientID string `json:"clientID" yaml:"clientID"`

	// The OIDC client secret to be used in the
	// [Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).
	//
	// This is an Opaque secret. The client secret should be stored in the key "client-secret".
	ClientSecret PrivateBytes `json:"clientSecret,omitempty" yaml:"clientSecret,omitempty"`

	// HMACSecret is the secret used to sign the HMAC of the OAuth2 filter cookies.
	HMACSecret PrivateBytes `json:"hmacSecret,omitempty" yaml:"hmacSecret,omitempty"`

	// The OIDC scopes to be used in the
	// [Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).
	Scopes []string `json:"scopes,omitempty" yaml:"scopes,omitempty"`

	// The OIDC resources to be used in the
	// [Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).
	Resources []string `json:"resources,omitempty" yaml:"resources,omitempty"`

	// The redirect URL to be used in the OIDC
	// [Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).
	RedirectURL string `json:"redirectURL,omitempty"`

	// The path part of the redirect URL
	RedirectPath string `json:"redirectPath,omitempty"`

	// The path to log a user out, clearing their credential cookies.
	LogoutPath string `json:"logoutPath,omitempty"`

	// PostLogoutRedirect configures the `post_logout_redirect_uri` parameter sent to the OIDC
	// Provider's end session endpoint. If nil, Envoy's default is used.
	PostLogoutRedirect *egv1a1.OIDCPostLogoutRedirect `json:"postLogoutRedirect,omitempty"`

	// ForwardAccessToken indicates whether the Envoy should forward the access token
	// via the Authorization header Bearer scheme to the upstream.
	ForwardAccessToken bool `json:"forwardAccessToken,omitempty"`

	// ForwardIDTokenHeader is the upstream request header on which the OIDC ID token
	// is forwarded. If nil, the ID token is not forwarded.
	ForwardIDTokenHeader *string `json:"forwardIDTokenHeader,omitempty"`

	// DefaultTokenTTL is the default lifetime of the id token and access token.
	DefaultTokenTTL *metav1.Duration `json:"defaultTokenTTL,omitempty"`

	// RefreshToken indicates whether the Envoy should automatically refresh the
	// id token and access token when they expire.
	RefreshToken bool `json:"refreshToken,omitempty"`

	// DefaultRefreshTokenTTL is the default lifetime of the refresh token.
	DefaultRefreshTokenTTL *metav1.Duration `json:"defaultRefreshTokenTTL,omitempty"`

	// CSRFTokenTTL configures the lifetime of the csrf token Envoy stores in the cookie.
	CSRFTokenTTL *metav1.Duration `json:"csrfTokenTTL,omitempty"`

	// CodeVerifierTTL configures the lifetime of the PKCE code verifier Envoy stores in the cookie.
	CodeVerifierTTL *metav1.Duration `json:"codeVerifierTTL,omitempty"`

	// CookieSuffix will be added to the name of the cookies set by the oauth filter.
	// Adding a suffix avoids multiple oauth filters from overwriting each other's cookies.
	// These cookies are set by the oauth filter, including: AccessToken,
	// OauthHMAC, OauthExpires, IdToken, RefreshToken, OauthNonce and CodeVerifier.
	// It defaults to a digest of the policy identity, and can be pinned by the user
	// through the OIDC cookieNames.suffix field.
	CookieSuffix string `json:"cookieSuffix,omitempty"`

	// CookieNameOverrides can optionally override the generated name of the cookies set by the oauth filter.
	CookieNameOverrides *egv1a1.OIDCCookieNames `json:"cookieNameOverrides,omitempty"`

	// CookieDomain sets the domain of the cookies set by the oauth filter.
	CookieDomain *string `json:"cookieDomain,omitempty"`

	// CookieConfig allows overriding the SameSite attribute for OIDC cookies.
	// If a specific cookie is not configured, it will use the default xds value of disabled.
	// +optional
	CookieConfig *egv1a1.OIDCCookieConfig `json:"cookieConfig,omitempty"`

	// TokenCookieChunking splits a token too large for one cookie across several cookies,
	// within Envoy's default limits.
	TokenCookieChunking bool `json:"tokenCookieChunking,omitempty"`

	// Skips OIDC authentication when the request contains any header that will be extracted by the JWT
	// filter, normally "Authorization: Bearer ...". This is typically used for non-browser clients that
	// may not be able to handle OIDC redirects and wish to directly supply a token instead.
	PassThroughAuthHeader bool `json:"passThroughAuthHeader,omitempty"`

	// DisableTokenEncryption disables encryption of ID and access tokens stored in cookies.
	DisableTokenEncryption bool `json:"disableTokenEncryption,omitempty"`

	// Any request that matches any of the provided matchers won't be redirected to OAuth server when tokens are not valid.
	// Automatic access token refresh will be performed for these requests, if enabled.
	// This behavior can be useful for AJAX requests.
	DenyRedirect *egv1a1.OIDCDenyRedirect `json:"denyRedirect,omitempty"`
}

// OIDCProvider defines the schema for the OIDC Provider.
//
// +k8s:deepcopy-gen=true
type OIDCProvider struct {
	// Destination defines the destination for the OIDC Provider.
	Destination *RouteDestination `json:"destination,omitempty"`

	// Traffic contains configuration for traffic features for the OIDC Provider
	Traffic *TrafficFeatures `json:"traffic,omitempty"`

	// The OIDC Provider's [authorization endpoint](https://openid.net/specs/openid-connect-core-1_0.html#AuthorizationEndpoint).
	AuthorizationEndpoint string `json:"authorizationEndpoint"`

	// The OIDC Provider's [token endpoint](https://openid.net/specs/openid-connect-core-1_0.html#TokenEndpoint).
	TokenEndpoint string `json:"tokenEndpoint"`

	// The OIDC Provider's [end session endpoint](https://openid.net/specs/openid-connect-core-1_0.html#RPLogout).
	EndSessionEndpoint *string `json:"endSessionEndpoint,omitempty"`
}

// BasicAuth defines the schema for the HTTP Basic Authentication.
//
// +k8s:deepcopy-gen=true
type BasicAuth struct {
	// Name is a unique name for an BasicAuth configuration.
	// The xds translator only generates one basic auth filter for each unique name.
	Name string `json:"name" yaml:"name"`

	// The username-password pairs in htpasswd format.
	Users PrivateBytes `json:"users,omitempty" yaml:"users,omitempty"`

	// This field specifies the header name to forward a successfully authenticated user to
	// the backend. The header will be added to the request with the username as the value.
	//
	// If it is not specified, the username will not be forwarded.
	ForwardUsernameHeader *string `json:"forwardUsernameHeader,omitempty" yaml:"forwardUsernameHeader,omitempty"`
}

// APIKeyCredential defines a single API key credential.
//
// +k8s:deepcopy-gen=true
type APIKeyCredential struct {
	// Client is the client ID.
	Client PrivateBytes `json:"client" yaml:"client"`
	// Key is the API key associated with the client.
	Key PrivateBytes `json:"key" yaml:"key"`
}

// APIKeyAuth defines the schema for the API Key Authentication.
//
// +k8s:deepcopy-gen=true
type APIKeyAuth struct {
	// Credentials is the list of API key credentials.
	// Each credential contains a client ID and the associated API key.
	Credentials []APIKeyCredential `json:"credentials,omitempty" yaml:"credentials,omitempty"`

	// ExtractFrom is where to fetch the key from the coming request.
	// The value from the first source that has a key will be used.
	ExtractFrom []*ExtractFrom `json:"extractFrom"`

	// ForwardClientIDHeader is the name of the header to forward the client identity to the backend
	// service. The header will be added to the request with the client id as the value.
	//
	// +optional
	ForwardClientIDHeader *string `json:"forwardClientIDHeader,omitempty"`

	// Sanitize indicates whether to remove the API key from the request before forwarding it to the backend service.
	//
	// +optional
	Sanitize *bool `json:"sanitize,omitempty"`
}

// ExtractFrom defines the source of the key.
//
// +k8s:deepcopy-gen=true
type ExtractFrom struct {
	// Headers is the names of the header to fetch the key from.
	// If multiple headers are specified, envoy will look for the api key in the order of the list.
	// This field is optional, but only one of headers, params or cookies is supposed to be specified.
	//
	// +optional
	Headers []string `json:"headers,omitempty"`
	// Params is the names of the query parameter to fetch the key from.
	// If multiple params are specified, envoy will look for the api key in the order of the list.
	// This field is optional, but only one of headers, params or cookies is supposed to be specified.
	//
	// +optional
	Params []string `json:"params,omitempty"`
	// Cookies is the names of the cookie to fetch the key from.
	// If multiple cookies are specified, envoy will look for the api key in the order of the list.
	// This field is optional, but only one of headers, params or cookies is supposed to be specified.
	//
	// +optional
	Cookies []string `json:"cookies,omitempty"`
}

// ExtAuth defines the schema for the external authorization.
//
// +k8s:deepcopy-gen=true
type ExtAuth struct {
	// Name is a unique name for an ExtAuth configuration.
	// The xds translator only generates one external authorization filter for each unique name.
	Name string `json:"name" yaml:"name"`

	// GRPC defines the gRPC External Authorization service.
	// Only one of GRPCService or HTTPService may be specified.
	GRPC *GRPCExtAuthService `json:"grpc,omitempty"`

	// HTTP defines the HTTP External Authorization service.
	// Only one of GRPCService or HTTPService may be specified.
	HTTP *HTTPExtAuthService `json:"http,omitempty"`

	// Traffic contains configuration for traffic features for the ExtAuth service
	Traffic *TrafficFeatures `json:"traffic,omitempty"`

	// HeadersToExtAuth defines the client request headers that will be included
	// in the request to the external authorization service.
	// Note: If not specified, the default behavior for gRPC and HTTP external
	// authorization services is different due to backward compatibility reasons.
	// All headers will be included in the check request to a gRPC authorization server.
	// Only the following headers will be included in the check request to an HTTP
	// authorization server: Host, Method, Path, Content-Length, and Authorization.
	// And these headers will always be included to the check request to an HTTP
	// authorization server by default, no matter whether they are specified
	// in HeadersToExtAuth or not.
	// +optional
	HeadersToExtAuth []string `json:"headersToExtAuth,omitempty"`

	// BodyToExtAuth defines the Body to Ext Auth configuration.
	// +optional
	BodyToExtAuth *BodyToExtAuth `json:"bodyToExtAuth,omitempty"`

	// Timeout defines the timeout for requests to the external authorization service.
	// If not specified, defaults to 10 seconds.
	// +optional
	Timeout *metav1.Duration `json:"timeout,omitempty"`

	// FailOpen is a switch used to control the behavior when a response from the External Authorization service cannot be obtained.
	// If FailOpen is set to true, the system allows the traffic to pass through.
	// Otherwise, if it is set to false or not set (defaulting to false),
	// the system blocks the traffic and returns a HTTP 5xx error, reflecting a fail-closed approach.
	// This setting determines whether to prioritize accessibility over strict security in case of authorization service failure.
	// +optional
	FailOpen *bool `json:"failOpen,omitempty"`

	// RecomputeRoute clears the route cache and recalculates the routing decision.
	// This field must be enabled if the headers generated from the claim are used for
	// route matching decisions. If the recomputation selects a new route, features targeting
	// the new matched route will be applied.
	// +optional
	RecomputeRoute *bool `json:"recomputeRoute,omitempty"`

	// IncludeRouteMetadata sends Envoy Gateway route metadata to the external
	// authorization service as route metadata context.
	// +optional
	IncludeRouteMetadata *bool `json:"includeRouteMetadata,omitempty"`

	// ContextExtensions are analogous to http_request.headers, however these
	// contents will not be sent to the upstream server. This provides an
	// extension mechanism for sending additional information to the auth server
	// without modifying the proto definition. It maps to the internal opaque
	// context in the filter chain.
	// +optional
	ContextExtensions []*ContextExtention `json:"contextExtensions,omitempty"`

	// Sets the HTTP status that is returned when the authorization service returns an error
	// or cannot be reached. Defaults to 403 Forbidden.
	// +optional
	StatusOnError *int32 `json:"statusOnError,omitempty" yaml:"statusOnError,omitempty"`
}

// BodyToExtAuth defines the Body to Ext Auth configuration
// +k8s:deepcopy-gen=true
type BodyToExtAuth struct {
	// MaxRequestBytes is the maximum size of a message body that the filter will hold in memory.
	// Envoy will return HTTP 413 and will not initiate the authorization process when buffer
	// reaches the number set in this field.
	// Note that this setting will have precedence over failOpen mode.
	MaxRequestBytes uint32 `json:"maxRequestBytes"`

	// PackAsBytes sends the request body to the external authorization service as raw bytes.
	// Only supported for gRPC external authorization services.
	PackAsBytes bool `json:"packAsBytes,omitempty"`
}

// ContextExtension is analogous to http_request.headers, however these
// contents will not be sent to the upstream server. This provides an
// extension mechanism for sending additional information to the auth server
// without modifying the proto definition. It maps to the internal opaque
// context in the filter chain.
//
// +k8s:deepcopy-gen=true
type ContextExtention struct {
	// Name of the context extension.
	Name string `json:"name"`

	// Value of the context extension.
	Value PrivateBytes `json:"value"`
}

// HTTPExtAuthService defines the HTTP External Authorization service
// +k8s:deepcopy-gen=true
type HTTPExtAuthService struct {
	// Destination defines the destination for the HTTP External Authorization service.
	Destination RouteDestination `json:"destination"`

	// Authority is the hostname:port of the HTTP External Authorization service.
	Authority string `json:"authority"`

	// Path is the path of the HTTP External Authorization service.
	// If path is not empty, the authorization request will be sent to that path,
	// or else the authorization request will be sent to the root path.
	Path string `json:"path"`

	// PathOverride replaces the value of authorization request path with this value.
	PathOverride string `json:"pathOverride,omitempty"`

	// HeadersToBackend are the authorization response headers that will be added
	// to the original client request before sending it to the backend server.
	// Note that coexisting headers will be overridden.
	// If not specified, no authorization response headers will be added to the
	// original client request.
	// +optional
	HeadersToBackend []string `json:"headersToBackend,omitempty"`
}

// GRPCExtAuthService defines the gRPC External Authorization service
// The authorization request message is defined in
// https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/auth/v3/external_auth.proto
// +k8s:deepcopy-gen=true
type GRPCExtAuthService struct {
	// Destination defines the destination for the gRPC External Authorization service.
	Destination RouteDestination `json:"destination"`

	// Authority is the hostname:port of the gRPC External Authorization service.
	Authority string `json:"authority"`
}

// Authorization defines the schema for the authorization.
//
// +k8s:deepcopy-gen=true
type Authorization struct {
	// Rules defines the authorization rules.
	Rules []*AuthorizationRule `json:"rules,omitempty"`

	// DefaultAction defines the default action to be taken if no rules match.
	DefaultAction egv1a1.AuthorizationAction `json:"defaultAction"`
}

func (a *Authorization) UsesClientIPGeoLocations() bool {
	if a == nil {
		return false
	}

	for _, rule := range a.Rules {
		if rule != nil && len(rule.Principal.ClientIPGeoLocations) > 0 {
			return true
		}
	}

	return false
}

func (a *Authorization) GeoIPRequirements() (country, region, city, asn, isp, anonymous bool) {
	if a == nil {
		return false, false, false, false, false, false
	}

	for _, rule := range a.Rules {
		if rule == nil {
			continue
		}

		for _, geo := range rule.Principal.ClientIPGeoLocations {
			country = country || geo.Country != nil
			region = region || geo.Region != nil
			city = city || geo.City != nil
			asn = asn || geo.ASN != nil
			isp = isp || geo.ISP != nil
			anonymous = anonymous || geo.Anonymous != nil
		}
	}

	return country, region, city, asn, isp, anonymous
}

// AuthorizationRule defines the schema for the authorization rule.
//
// +k8s:deepcopy-gen=true
type AuthorizationRule struct {
	// Name is a user-defined name for the rule.
	// If not specified, a name will be generated by EG.
	Name string `json:"name"`

	// Action defines the action to be taken if the rule matches.
	Action egv1a1.AuthorizationAction `json:"action"`

	// Operation specifies the operation of a request, such as HTTP methods.
	Operation *egv1a1.Operation `json:"operation,omitempty"`

	// Principal defines the principal to be matched.
	Principal Principal `json:"principal"`

	// CEL defines a CEL expression to be matched.
	CEL *string `json:"cel,omitempty"`
}

// Principal defines the schema for the principal.
//
// +k8s:deepcopy-gen=true
type Principal struct {
	// ClientCIDRs defines the client CIDRs to be matched.
	ClientCIDRs []*CIDRMatch `json:"clientCIDRs,omitempty"`
	// JWT defines the JWT principal to be matched.
	JWT *egv1a1.JWTPrincipal `json:"jwt,omitempty"`
	// Headers defines the headers to be matched.
	Headers []egv1a1.AuthorizationHeaderMatch `json:"headers,omitempty"`
	// ClientIPGeoLocations defines the geolocation metadata to be matched.
	ClientIPGeoLocations []egv1a1.ClientIPGeoLocation `json:"clientIPGeoLocations,omitempty"`
}

// FaultInjection defines the schema for injecting faults into requests.
//
// +k8s:deepcopy-gen=true
type FaultInjection struct {
	// Delay defines the fault injection delay.
	Delay *FaultInjectionDelay `json:"delay,omitempty" yaml:"delay,omitempty"`
	// Abort defines the fault injection abort.
	Abort *FaultInjectionAbort `json:"abort,omitempty" yaml:"abort,omitempty"`
}

// FaultInjectionDelay defines the schema for injecting delay into requests.
//
// +k8s:deepcopy-gen=true
type FaultInjectionDelay struct {
	// FixedDelay defines the fixed delay duration.
	FixedDelay *metav1.Duration `json:"fixedDelay,omitempty" yaml:"fixedDelay,omitempty"`
	// Percentage defines the percentage of requests to be delayed.
	Percentage *float32 `json:"percentage,omitempty" yaml:"percentage,omitempty"`
}

// FaultInjectionAbort defines the schema for injecting abort into requests.
//
// +k8s:deepcopy-gen=true
type FaultInjectionAbort struct {
	// HTTPStatus defines the HTTP status code to be returned.
	HTTPStatus *int32 `json:"httpStatus,omitempty" yaml:"httpStatus,omitempty"`
	// GrpcStatus defines the gRPC status code to be returned.
	GrpcStatus *uint32 `json:"grpcStatus,omitempty" yaml:"grpcStatus,omitempty"`
	// Percentage defines the percentage of requests to be aborted.
	Percentage *float32 `json:"percentage,omitempty" yaml:"percentage,omitempty"`
}

// AdmissionControl defines the schema for admission control based on success rate.
//
// +k8s:deepcopy-gen=true
type AdmissionControl struct {
	// SamplingWindow defines the time window over which request success rates are calculated.
	SamplingWindow *metav1.Duration `json:"samplingWindow,omitempty" yaml:"samplingWindow,omitempty"`
	// MinSuccessRate is the lowest request success rate, as a percentage in the
	// range [1, 100], at which the filter will not reject requests.
	MinSuccessRate *uint32 `json:"minSuccessRate,omitempty" yaml:"minSuccessRate,omitempty"`
	// RejectionAggression controls the rejection probability curve.
	RejectionAggression *uint32 `json:"rejectionAggression,omitempty" yaml:"rejectionAggression,omitempty"`
	// MinRequestRate defines the minimum requests per second below which requests will
	// pass through the filter without rejection.
	MinRequestRate *uint32 `json:"minRequestRate,omitempty" yaml:"minRequestRate,omitempty"`
	// MaxRejectionPercent represents the upper limit of the rejection probability,
	// as a percentage in the range [0, 100].
	MaxRejectionPercent *uint32 `json:"maxRejectionPercent,omitempty" yaml:"maxRejectionPercent,omitempty"`
	// SuccessCriteria defines what constitutes a successful request for both HTTP and gRPC.
	SuccessCriteria *AdmissionControlSuccessCriteria `json:"successCriteria,omitempty" yaml:"successCriteria,omitempty"`
}

// AdmissionControlSuccessCriteria defines the criteria for determining successful requests.
//
// +k8s:deepcopy-gen=true
type AdmissionControlSuccessCriteria struct {
	// HTTP defines success criteria for HTTP requests.
	HTTP *HTTPSuccessCriteria `json:"http,omitempty" yaml:"http,omitempty"`
	// GRPC defines success criteria for gRPC requests.
	GRPC *GRPCSuccessCriteria `json:"grpc,omitempty" yaml:"grpc,omitempty"`
}

// HTTPSuccessCriteria defines success criteria for HTTP requests.
//
// +k8s:deepcopy-gen=true
type HTTPSuccessCriteria struct {
	// StatusCodes defines HTTP status codes that are considered successful.
	StatusCodes []int32 `json:"statusCodes,omitempty" yaml:"statusCodes,omitempty"`
}

// GRPCSuccessCriteria defines success criteria for gRPC requests.
//
// +k8s:deepcopy-gen=true
type GRPCSuccessCriteria struct {
	// StatusCodes defines gRPC status codes that are considered successful (string enum names).
	StatusCodes []string `json:"statusCodes,omitempty" yaml:"statusCodes,omitempty"`
}

// MirrorPolicy specifies a destination to mirror traffic in addition
// to the original destination
//
// +kubebuilder:object:generate=true
type MirrorPolicy struct {
	// Destination defines the target where the request will be mirrored.
	Destination *RouteDestination `json:"destination" yaml:"destination"`
	// Percentage of the traffic to be mirrored by the `destination` field.
	// When absent, all the traffic (100%) will be mirrored.
	// Values are in the range of [0.0, 100.0].
	Percentage *float32 `json:"percentage,omitempty" yaml:"percentage,omitempty"`
	// HostRewrite defines the host/authority header override for the mirrored traffic.
	// When set, the Host header of the mirrored request is rewritten to this value.
	HostRewrite *string `json:"hostRewrite,omitempty" yaml:"hostRewrite,omitempty"`
}

// Validate the fields within the HTTPRoute structure
func (h *HTTPRoute) Validate() error {
	var errs error
	if h.Name == "" {
		errs = errors.Join(errs, ErrRouteNameEmpty)
	}
	if h.Hostname == "" {
		errs = errors.Join(errs, ErrHTTPRouteHostnameEmpty)
	}
	if h.PathMatch != nil {
		if err := h.PathMatch.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, hMatch := range h.HeaderMatches {
		if err := hMatch.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, qMatch := range h.QueryParamMatches {
		if err := qMatch.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, cMatch := range h.CookieMatches {
		if err := cMatch.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if h.Destination != nil {
		if err := h.Destination.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if h.Redirect != nil {
		if err := h.Redirect.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if h.DirectResponse != nil {
		if err := h.DirectResponse.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if h.CredentialInjection != nil {
		if err := h.CredentialInjection.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if h.URLRewrite != nil {
		if err := h.URLRewrite.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if h.Mirrors != nil {
		for _, mirror := range h.Mirrors {
			if err := mirror.Destination.Validate(); err != nil {
				errs = errors.Join(errs, err)
			}
		}
	}
	if len(h.AddRequestHeaders) > 0 {
		occurred := sets.New[string]()
		for _, header := range h.AddRequestHeaders {
			if err := header.Validate(); err != nil {
				errs = errors.Join(errs, err)
			}
			if occurred.Has(header.Name) {
				errs = errors.Join(errs, ErrAddHeaderDuplicate)
				break
			}
			occurred.Insert(header.Name)
		}
	}
	if len(h.RemoveRequestHeaders) > 0 {
		occurred := sets.New[string]()
		for _, header := range h.RemoveRequestHeaders {
			if occurred.Has(header) {
				errs = errors.Join(errs, ErrRemoveHeaderDuplicate)
				break
			}
			occurred.Insert(header)
		}
	}
	if len(h.AddResponseHeaders) > 0 {
		occurred := sets.New[string]()
		for _, header := range h.AddResponseHeaders {
			if err := header.Validate(); err != nil {
				errs = errors.Join(errs, err)
			}
			if occurred.Has(header.Name) {
				errs = errors.Join(errs, ErrAddHeaderDuplicate)
				break
			}
			occurred.Insert(header.Name)
		}
	}
	if len(h.RemoveResponseHeaders) > 0 {
		occurred := sets.New[string]()
		for _, header := range h.RemoveResponseHeaders {
			if occurred.Has(header) {
				errs = errors.Join(errs, ErrRemoveHeaderDuplicate)
				break
			}
			occurred.Insert(header)
		}
	}
	if h.Traffic != nil {
		if err := h.Traffic.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

// RouteDestination holds the destination details associated with the route
// +kubebuilder:object:generate=true
type RouteDestination struct {
	// Name of the destination. This field allows the xds layer
	// to check if this route destination already exists and can be
	// reused
	Name     string  `json:"name" yaml:"name"`
	StatName *string `json:"statName,omitempty" yaml:"statName,omitempty"`
	// Settings holds this destination's own, non-merged backends. Setting objects may
	// be shared across matches and listeners of the same rule; consumers must not
	// mutate them.
	Settings []*DestinationSetting `json:"settings,omitempty" yaml:"settings,omitempty"`
	// BackendClusterRefs holds references to backend clusters for this route rule. The
	// referenced BackendCluster's data lives exclusively in the owning Xds's Backends registry,
	// never here.
	BackendClusterRefs []*BackendClusterRef `json:"backendClusterRefs,omitempty" yaml:"backendClusterRefs,omitempty"`
	// Metadata is used to enrich envoy route metadata with user and provider-specific information
	// RouteDestination metadata is primarily derived from the xRoute resources. In some cases,
	// the primary resource is a Policy or Envoy Proxy, when non-xRoute backendRefs are used.
	Metadata *ResourceMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
}

// Validate the fields within the RouteDestination structure. BackendCluster-level validation
// happens once per distinct cluster, not here per-ref.
func (r *RouteDestination) Validate() error {
	var errs error
	if len(r.Name) == 0 {
		errs = errors.Join(errs, ErrDestinationNameEmpty)
	}
	for _, s := range r.Settings {
		if err := s.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, ref := range r.BackendClusterRefs {
		if len(ref.Name) == 0 {
			errs = errors.Join(errs, ErrDestinationNameEmpty)
		}
	}
	return errs
}

func (r *RouteDestination) NeedsClusterPerSetting() bool {
	return len(r.ClusterPerSettingReasons()) > 0
}

// ClusterPerSettingReasons returns why each of RouteDestination's settings needs its own cluster, or nil when
// they can share one.
func (r *RouteDestination) ClusterPerSettingReasons() []string {
	var reasons []string
	if r.HasMixedEndpoints() {
		reasons = append(reasons, "FQDN endpoints are mixed with IP or UDS endpoints")
	}
	if r.HasFiltersInSettings() {
		reasons = append(reasons, "backendRefs have filters other than backendPriority")
	}
	if len(r.Settings) > 1 && r.HasPreferLocalZone() {
		reasons = append(reasons, "backends use preferLocal")
	}
	if r.HasCustomBackend() {
		reasons = append(reasons, "backendRefs have custom backend kind")
	}
	if r.HasMixedUpstreamProtocolRequirements() {
		reasons = append(reasons, "backends require different upstream protocols")
	}
	if r.HasMixedAutoSNISettings() {
		reasons = append(reasons, "only some backends use autoSNI from the endpoint hostname")
	}
	return reasons
}

// HasPriorityFailover reports whether RouteDestination's usable settings span more than one locality priority,
// i.e. traffic is expected to fail over between them.
func (r *RouteDestination) HasPriorityFailover() bool {
	priorities := sets.New[uint32]()
	for _, s := range r.Settings {
		if s == nil || s.Invalid || (s.Weight != nil && *s.Weight == 0) ||
			(len(s.Endpoints) == 0 && !s.IsDynamicResolver && !s.IsCustomBackend) {
			continue
		}
		priorities.Insert(ptr.Deref(s.Priority, 0))
	}
	return priorities.Len() > 1
}

// HasMixedEndpoints returns true if the RouteDestination has endpoints of multiple types
// that Envoy cannot handle in a single cluster. IP+UDS combinations are allowed since
// both are static address types; only FQDN mixing with IP or UDS is unsupported.
func (r *RouteDestination) HasMixedEndpoints() bool {
	destinationAddressTypes := sets.Set[DestinationAddressType]{}
	for _, s := range r.Settings {
		if s.AddressType != nil {
			destinationAddressTypes.Insert(*s.AddressType)
		}
	}
	// IP+UDS mix is valid (both are static); only flag as mixed when FQDN is involved.
	if destinationAddressTypes.Has(MIXED) {
		return true
	}
	if destinationAddressTypes.Has(FQDN) && destinationAddressTypes.Len() > 1 {
		return true
	}
	return false
}

// HasFiltersInSettings returns true if any setting in the destination has a filter
func (r *RouteDestination) HasFiltersInSettings() bool {
	for _, setting := range r.Settings {
		filters := setting.Filters
		if filters != nil {
			return true
		}
	}
	return false
}

// HasPreferLocalZone returns true if any setting in the destination has PreferLocalZone set
func (r *RouteDestination) HasPreferLocalZone() bool {
	for _, setting := range r.Settings {
		if setting.PreferLocal != nil {
			return true
		}
	}
	return false
}

// HasMixedUpstreamProtocolRequirements returns true if destination settings require
// mutually exclusive cluster-level upstream protocol configuration.
func (r *RouteDestination) HasMixedUpstreamProtocolRequirements() bool {
	hasForceHTTP1Upstream := false
	hasHTTP2Upstream := false

	for _, setting := range r.Settings {
		if setting == nil {
			continue
		}
		if setting.ForceHTTP1Upstream {
			hasForceHTTP1Upstream = true
		}
		if setting.Protocol == HTTP2 || setting.Protocol == GRPC {
			hasHTTP2Upstream = true
		}
	}

	return hasForceHTTP1Upstream && hasHTTP2Upstream
}

// HasMixedAutoSNISettings returns true if some settings use AutoSNIFromEndpointHostname while
// others don't. These two modes compute requiresAutoSNI in conflicting ways and cannot share a cluster.
func (r *RouteDestination) HasMixedAutoSNISettings() bool {
	hasAutoSNIFromHost := 0
	totalSettings := len(r.Settings)

	for _, s := range r.Settings {
		if s.TLS == nil {
			continue
		}
		if s.TLS.AutoSNIFromEndpointHostname {
			hasAutoSNIFromHost++
		}
	}

	return hasAutoSNIFromHost > 0 && hasAutoSNIFromHost != totalSettings
}

// AllSettingsHaveTLS returns true if every destination setting is configured with TLS.
// HTTP/3 to the backend requires it, because QUIC always runs over TLS.
func AllSettingsHaveTLS(settings []*DestinationSetting) bool {
	if len(settings) == 0 {
		return false
	}
	for _, s := range settings {
		if s == nil || s.TLS == nil {
			return false
		}
	}
	return true
}

// HTTP3Incompatibilities reports why HTTP/3 cannot be used to reach the given backends,
// or nothing when it can. QUIC always runs over TLS and replaces the cluster's TCP
// transport socket, so it is incompatible with plaintext or TCP backends and with
// settings that assume a TCP stream. An unresolvable backendRef gets a cluster of its
// own with nothing to wrap in QUIC, so it is incompatible too until it resolves.
//
// These incompatibilities can’t be caught by CRD validation. In such cases, the BTP
// drops HTTP/3 and reports a warning in the policy status, and the xds translator can
// trust that a route or cluster carrying HTTP3 is able to use it.
func HTTP3Incompatibilities(settings []*DestinationSetting, useClientProtocol, proxyProtocol bool) []string {
	var reasons []string
	valid := validSettings(settings)
	if len(valid) < len(settings) {
		// An unresolvable backendRef gets its own cluster with no TLS.
		reasons = append(reasons, "backendRefs that cannot be resolved cannot be used together with http3")
	}
	settings = valid
	if len(settings) == 0 {
		return reasons
	}
	if !AllSettingsHaveTLS(settings) {
		reasons = append(reasons, "HTTP/3 requires TLS to the backend, "+
			"configured with a BackendTLSPolicy or the Backend's spec.tls")
	}
	if useClientProtocol {
		// TODO: allow it with an unset mode, forwarding HTTP/3 clients over HTTP/3 through
		// use_downstream_protocol_config, see https://github.com/envoyproxy/gateway/issues/10250.
		reasons = append(reasons, "useClientProtocol cannot be used together with http3")
	}
	if proxyProtocol {
		reasons = append(reasons, "proxyProtocol cannot be used together with http3, it has no QUIC equivalent")
	}
	forceHTTP1, http2OrGRPC, tcp, skipVerify := false, false, false, false
	for _, s := range settings {
		if s == nil {
			continue
		}
		forceHTTP1 = forceHTTP1 || s.ForceHTTP1Upstream
		http2OrGRPC = http2OrGRPC || s.Protocol == HTTP2 || s.Protocol == GRPC
		tcp = tcp || s.Protocol == TCP
		skipVerify = skipVerify || (s.TLS != nil && s.TLS.InsecureSkipVerify)
	}
	// TODO: lift this once https://github.com/envoyproxy/envoy/issues/48215 is fixed, by
	// marking the QUIC-wrapped context ACCEPT_UNTRUSTED for insecureSkipVerify. Envoy's QUIC
	// client checks the leaf certificate against the SNI even when the context skips
	// verification, and ACCEPT_UNTRUSTED is ignored on the synchronous validation path the
	// default validator takes, so until then HTTP/3 is limited to verified backends.
	if skipVerify {
		reasons = append(reasons, "insecureSkipVerify cannot be used together with http3, "+
			"configure the backend's CA certificate instead")
	}
	if forceHTTP1 {
		reasons = append(reasons, "backends requiring HTTP/1.1 upstream cannot be used together with http3")
	}
	if http2OrGRPC {
		reasons = append(reasons, "backends with an HTTP/2 or gRPC appProtocol cannot be used together with http3")
	}
	if tcp {
		reasons = append(reasons, "TCP backends cannot be used together with http3")
	}
	return reasons
}

// HTTP3IgnoresALPN reports whether a cluster given QUIC drops a configured ALPN list.
// Only h3 is supported over QUIC, so any configured ALPN list is ignored.
func HTTP3IgnoresALPN(settings []*DestinationSetting) bool {
	for _, s := range validSettings(settings) {
		if s.TLS != nil && len(s.TLS.ALPNProtocols) > 0 {
			return true
		}
	}
	return false
}

// validSettings drops invalid settings.
func validSettings(settings []*DestinationSetting) []*DestinationSetting {
	out := make([]*DestinationSetting, 0, len(settings))
	for _, s := range settings {
		if s != nil && !s.Invalid {
			out = append(out, s)
		}
	}
	return out
}

func (r *RouteDestination) ToBackendWeights() *BackendWeights {
	w := &BackendWeights{}
	for _, s := range r.Settings {
		w.AddWeighted(s, s.Weight)
	}
	return w
}

func (r *RouteDestination) HasCustomBackend() bool {
	for _, s := range r.Settings {
		if s.IsCustomBackend {
			return true
		}
	}
	return false
}

// BackendCluster is a shared, identity-deduplicated backend: exactly one backend identity, one
// setting. Only ever constructed for genuinely merged backends.
// +kubebuilder:object:generate=true
type BackendCluster struct {
	// Name uniquely identifies this backend cluster.
	Name string `json:"name" yaml:"name"`
	// Setting holds this backend's own configuration. Always exactly one, since a merged
	// cluster is by definition a single deduplicated backend identity.
	Setting *DestinationSetting `json:"setting,omitempty" yaml:"setting,omitempty"`
	// Metadata describes the backend resource (Service, Backend, etc.)
	Metadata *ResourceMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// StatName is the cluster's alt_stat_name. It is named after the backend, not a route,
	// since the cluster is shared by every route that references the backend.
	StatName *string `json:"statName,omitempty" yaml:"statName,omitempty"`
	// Traffic holds the cluster-scoped settings from the accepted whole-gateway
	// BackendTrafficPolicy, if any - gateway level is the only one guaranteed uniform across a
	// merged cluster's routes.
	Traffic *ClusterTrafficFeatures `json:"traffic,omitempty" yaml:"traffic,omitempty"`
	// UseClientProtocol holds the accepted whole-gateway BackendTrafficPolicy's UseClientProtocol,
	// if any - same gateway-level-only reasoning as Traffic.
	UseClientProtocol *bool `json:"useClientProtocol,omitempty" yaml:"useClientProtocol,omitempty"`
}

// Protocol reports the upstream protocol this cluster serves.
func (b *BackendCluster) Protocol() AppProtocol {
	if b == nil || b.Setting == nil {
		return ""
	}
	return b.Setting.Protocol
}

func (b *BackendCluster) Validate() error {
	var errs error
	if len(b.Name) == 0 {
		errs = errors.Join(errs, ErrDestinationNameEmpty)
	}
	if b.Setting != nil {
		if err := b.Setting.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
		if b.Setting.IsDynamicResolver {
			errs = errors.Join(errs, ErrBackendClusterMergedDynamicResolver)
		}
	}
	return errs
}

// BackendClusterRef is a reference from a route rule to a backend cluster, identified by name.
// The referenced BackendCluster's data lives exclusively in the owning Xds's Backends registry,
// never here.
// +kubebuilder:object:generate=true
type BackendClusterRef struct {
	// Name identifies the referenced BackendCluster in the owning Xds's Backends registry.
	Name string `json:"name" yaml:"name"`
	// Weight for weighted routing across multiple BackendRefs.
	Weight *uint32 `json:"weight,omitempty" yaml:"weight,omitempty"`
}

// DestinationSetting holds the settings associated with the destination
// +kubebuilder:object:generate=true
type DestinationSetting struct {
	// Name of the setting
	Name string `json:"name" yaml:"name"`

	// IsDynamicResolver specifies whether the destination is a dynamic resolver.
	// A dynamic resolver is a destination that is resolved dynamically using the request's host header.
	IsDynamicResolver bool `json:"isDynamicResolver,omitempty" yaml:"isDynamicResolver,omitempty"`

	// IsCustomBackend specifies whether the destination is a custom backend.
	IsCustomBackend bool `json:"isCustomBackend,omitempty" yaml:"isCustomBackend,omitempty"`
	// TODO: we might want to merge IsDynamicResolver and IsCustomBackend into a single field indicating the type of destination.

	// CustomBackendRef is the custom backend resource this destination was built from.
	// It is only set when IsCustomBackend is true, and is passed to the extension's cluster hook
	// only for the cluster built from this destination.
	CustomBackendRef *UnstructuredRef `json:"customBackendRef,omitempty" yaml:"customBackendRef,omitempty"`

	// Weight associated with this destination,
	// invalid endpoints are represents with a
	// non-zero weight with an empty endpoints list
	Weight *uint32 `json:"weight,omitempty" yaml:"weight,omitempty"`
	// Priority default to priority 0, the highest level.
	// If multiple destinations share the same priority, they will all be utilized.
	// Lower priority endpoints will be used only if higher priority levels are unavailable.
	Priority *uint32 `json:"priority,omitempty"`
	// Protocol associated with this destination/port.
	Protocol AppProtocol `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	// ForceHTTP1Upstream requires Envoy to use explicit HTTP/1.1 upstream protocol selection.
	// This is used for websocket backends where upstream HTTP/2 negotiation would break upgrades.
	ForceHTTP1Upstream bool                   `json:"forceHTTP1Upstream,omitempty" yaml:"forceHTTP1Upstream,omitempty"`
	Endpoints          []*DestinationEndpoint `json:"endpoints,omitempty" yaml:"endpoints,omitempty"`
	// EndpointSource identifies the immutable provider inputs used for these endpoints.
	EndpointSource *EndpointSource `json:"endpointSource,omitempty" yaml:"endpointSource,omitempty"`
	// AddressTypeState specifies the state of DestinationEndpoint address type.
	AddressType *DestinationAddressType `json:"addressType,omitempty" yaml:"addressType,omitempty"`
	// IPFamily specifies the IP family (IPv4 or IPv6) to use for this destination's endpoints.
	// This is derived from the backend service and endpoint slice information.
	IPFamily *egv1a1.IPFamily    `json:"ipFamily,omitempty" yaml:"ipFamily,omitempty"`
	TLS      *TLSUpstreamConfig  `json:"tls,omitempty" yaml:"tls,omitempty"`
	Filters  *DestinationFilters `json:"filters,omitempty" yaml:"filters,omitempty"`
	// PreferLocal specifies whether to enable Zone Aware Routing for this destination's endpoints.
	// This is derived from the backend service and depends on having Kubernetes Topology Aware Routing or Traffic Distribution enabled.
	PreferLocal *PreferLocalZone `json:"preferLocal,omitempty" yaml:"preferLocal,omitempty"`
	// Metadata is used to enrich envoy route metadata with user and provider-specific information
	// The primary metadata for DestinationSettings comes from the Backend resource reference in BackendRef
	Metadata *ResourceMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// Invalid is true if the destination setting is invalid (e.g. reference to non-existent backend, invalid TLS config, no matching port, etc.)
	// DS without endpoints is considered valid.
	// This is required because Gateway API spec requires different status code for invalid backend and backend without endpoints.
	// * invalid 500
	// * without endpoints 503
	Invalid bool `json:"invalid,omitempty" yaml:"invalid,omitempty"`
}

// Validate the fields within the DestinationSetting structure
func (d *DestinationSetting) Validate() error {
	var errs error
	for _, ep := range d.Endpoints {
		if err := ep.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

// DestinationAddressType describes the address type state for a group of DestinationEndpoint
type DestinationAddressType string

const (
	IP     DestinationAddressType = "IP"
	FQDN   DestinationAddressType = "FQDN"
	MIXED  DestinationAddressType = "Mixed"
	UDS    DestinationAddressType = "UDS"
	STATIC DestinationAddressType = "STATIC" // a mix of static addresses (IP and UDS)
)

// DestinationEndpoint holds the endpoint details associated with the destination
// +kubebuilder:object:generate=true
type DestinationEndpoint struct {
	// Hostname refers to the endpoint's hostname
	Hostname *string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
	// Host refers to the FQDN or IP address of the backend service.
	Host string `json:"host" yaml:"host"`
	// Port on the service to forward the request to.
	Port uint32 `json:"port" yaml:"port"`
	// Path refers to the Unix Domain Socket
	Path *string `json:"path,omitempty" yaml:"path,omitempty"`
	// Draining is true if this endpoint should be drained
	Draining bool `json:"draining,omitempty" yaml:"draining,omitempty"`
	// Zone refers to the topology zone the Endpoint resides in
	Zone *string `json:"zone,omitempty" yaml:"zone,omitempty"`
	// Pod identifies the backing Pod when the EndpointSlice references one.
	Pod *PodMetadata `json:"pod,omitempty" yaml:"pod,omitempty"`
}

// PodMetadata identifies the Pod backing an endpoint.
type PodMetadata struct {
	Name      string `json:"name" yaml:"name"`
	Namespace string `json:"namespace" yaml:"namespace"`
}

// Validate the fields within the DestinationEndpoint structure
func (d DestinationEndpoint) Validate() error {
	var errs error

	// unix domain socket
	if d.Path != nil {
		if d.Port != 0 {
			errs = errors.Join(errs, ErrDestEndpointUDSPortInvalid)
		}
		if d.Host != "" {
			errs = errors.Join(errs, ErrDestEndpointUDSHostInvalid)
		}
	} else { // IP or FQDN
		hostnameToValidate := strings.TrimSuffix(d.Host, ".")
		err := validation.IsDNS1123Subdomain(hostnameToValidate)
		_, pErr := netip.ParseAddr(d.Host)

		if err != nil && pErr != nil {
			errs = errors.Join(errs, ErrDestEndpointHostInvalid)
		}

		if d.Port == 0 {
			errs = errors.Join(errs, ErrDestEndpointPortInvalid)
		}
	}

	return errs
}

// NewDestEndpoint creates a new DestinationEndpoint.
func NewDestEndpoint(hostname *string, host string, port uint32, draining bool, zone *string) *DestinationEndpoint {
	return &DestinationEndpoint{
		Hostname: hostname,
		Host:     host,
		Port:     port,
		Draining: draining,
		Zone:     zone,
	}
}

// AddHeader configures a header to be added to a request or response.
// +k8s:deepcopy-gen=true
type AddHeader struct {
	Name        string   `json:"name" yaml:"name"`
	Value       []string `json:"value" yaml:"value"`
	Append      bool     `json:"append" yaml:"append"`
	AddIfAbsent bool     `json:"addIfAbsent" yaml:"addIfAbsent"`
}

// Validate the fields within the AddHeader structure
func (h AddHeader) Validate() error {
	var errs error
	if h.Name == "" {
		errs = errors.Join(errs, ErrAddHeaderEmptyName)
	}

	return errs
}

// HeaderMutation configures a single, ordered header mutation. Exactly one of
// its fields is set. It maps directly to Envoy's mutation_rules HeaderMutation.
// +k8s:deepcopy-gen=true
type HeaderMutation struct {
	// Write adds or modifies a header using the specified action.
	Write *HeaderWrite `json:"write,omitempty" yaml:"write,omitempty"`
	// Remove removes the named header if it exists.
	Remove *string `json:"remove,omitempty" yaml:"remove,omitempty"`
	// RemoveOnMatch removes headers whose name matches the matcher.
	RemoveOnMatch *StringMatch `json:"removeOnMatch,omitempty" yaml:"removeOnMatch,omitempty"`
}

// HeaderWrite configures a header to be written and the action used when a
// header with the same name already exists.
// +k8s:deepcopy-gen=true
type HeaderWrite struct {
	Name           string            `json:"name" yaml:"name"`
	Value          string            `json:"value,omitempty" yaml:"value,omitempty"`
	Action         HeaderWriteAction `json:"action" yaml:"action"`
	KeepEmptyValue bool              `json:"keepEmptyValue,omitempty" yaml:"keepEmptyValue,omitempty"`
}

// HeaderWriteAction controls how a header value is written when a header with
// the same name already exists.
type HeaderWriteAction string

const (
	// HeaderWriteAdd maps to Envoy APPEND_IF_EXISTS_OR_ADD.
	HeaderWriteAdd HeaderWriteAction = "Add"
	// HeaderWriteSet maps to Envoy OVERWRITE_IF_EXISTS_OR_ADD.
	HeaderWriteSet HeaderWriteAction = "Set"
	// HeaderWriteAddIfAbsent maps to Envoy ADD_IF_ABSENT.
	HeaderWriteAddIfAbsent HeaderWriteAction = "AddIfAbsent"
	// HeaderWriteSetIfExists maps to Envoy OVERWRITE_IF_EXISTS.
	HeaderWriteSetIfExists HeaderWriteAction = "SetIfExists"
)

// URLRewrite holds the details for how to rewrite a request
// +k8s:deepcopy-gen=true
type URLRewrite struct {
	// Path contains config for rewriting the path of the request.
	Path *ExtendedHTTPPathModifier `json:"path,omitempty" yaml:"path,omitempty"`
	// Host configures the replacement of the request's host header.
	Host *HTTPHostModifier `json:"host,omitempty" yaml:"host,omitempty"`
	// AppendXForwardedHost controls whether the original Host value is appended
	// to the X-Forwarded-Host header when hostname rewriting is configured.
	// Defaults to true when nil.
	AppendXForwardedHost *bool `json:"appendXForwardedHost,omitempty" yaml:"appendXForwardedHost,omitempty"`
}

// Validate the fields within the URLRewrite structure
func (r URLRewrite) Validate() error {
	var errs error

	if r.Path != nil {
		if err := r.Path.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	if r.Host != nil {
		if err := r.Host.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

// Redirect holds the details for how and where to redirect a request
// +k8s:deepcopy-gen=true
type Redirect struct {
	// Scheme configures the replacement of the request's scheme.
	Scheme *string `json:"scheme,omitempty" yaml:"scheme,omitempty"`
	// Hostname configures the replacement of the request's hostname.
	Hostname *string `json:"hostname,omitempty" yaml:"hostname,omitempty"`
	// Path contains config for rewriting the path of the request.
	Path *ExtendedHTTPPathModifier `json:"path,omitempty" yaml:"path,omitempty"`
	// Port configures the replacement of the request's port.
	Port *uint32 `json:"port,omitempty" yaml:"port,omitempty"`
	// Status code configures the redirection response's status code.
	StatusCode *int32 `json:"statusCode,omitempty" yaml:"statusCode,omitempty"`
}

// Validate the fields within the Redirect structure
func (r Redirect) Validate() error {
	var errs error

	if r.Scheme != nil {
		if *r.Scheme != "http" && *r.Scheme != "https" {
			errs = errors.Join(errs, ErrRedirectUnsupportedScheme)
		}
	}

	if r.Path != nil {
		if err := r.Path.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	if r.StatusCode != nil {
		if !httputils.SupportedRedirectCodes.Has(*r.StatusCode) {
			errs = errors.Join(errs, ErrRedirectUnsupportedStatus)
		}
	}

	return errs
}

// HTTPPathModifier holds instructions for how to modify the path of a request on a redirect response
// +k8s:deepcopy-gen=true
type HTTPPathModifier struct {
	// FullReplace provides a string to replace the full path of the request.
	FullReplace *string `json:"fullReplace" yaml:"fullReplace"`
	// PrefixMatchReplace provides a string to replace the matched prefix of the request.
	PrefixMatchReplace *string `json:"prefixMatchReplace" yaml:"prefixMatchReplace"`
}

// Validate the fields within the HTTPPathModifier structure
func (r HTTPPathModifier) Validate() error {
	var errs error

	if r.FullReplace != nil && r.PrefixMatchReplace != nil {
		errs = errors.Join(errs, ErrHTTPPathModifierDoubleReplace)
	}

	if r.FullReplace == nil && r.PrefixMatchReplace == nil {
		errs = errors.Join(errs, ErrHTTPPathModifierNoReplace)
	}

	return errs
}

// ExtendedHTTPPathModifier holds instructions for how to modify the path of a request on a redirect response
// with both core gateway-api and extended envoy gateway capabilities
// +k8s:deepcopy-gen=true
type ExtendedHTTPPathModifier struct {
	HTTPPathModifier `json:",inline" yaml:",inline"`
	// RegexMatchReplace provides a regex to match an a replacement to perform on the path.
	RegexMatchReplace *RegexMatchReplace `json:"regexMatchReplace,omitempty" yaml:"regexMatchReplace,omitempty"`
}

// Validate the fields within the HTTPPathModifier structure
func (r ExtendedHTTPPathModifier) Validate() error {
	var errs error

	rewrites := []bool{r.RegexMatchReplace != nil, r.PrefixMatchReplace != nil, r.FullReplace != nil}
	rwc := 0
	for _, rw := range rewrites {
		if rw {
			rwc++
		}
	}

	if rwc > 1 {
		errs = errors.Join(errs, ErrHTTPPathModifierDoubleReplace)
	}

	if r.FullReplace == nil && r.PrefixMatchReplace == nil && r.RegexMatchReplace == nil {
		errs = errors.Join(errs, ErrHTTPPathModifierNoReplace)
	}

	if r.RegexMatchReplace != nil && (r.RegexMatchReplace.Pattern == "" || r.RegexMatchReplace.Substitution == "") {
		errs = errors.Join(errs, ErrHTTPPathModifierNoReplace)
	}

	return errs
}

// HTTPHostModifier holds instructions for how to modify the host of a request
// with both core gateway-api and extended envoy gateway capabilities
// +k8s:deepcopy-gen=true
type HTTPHostModifier struct {
	// Name provides a string to replace the host of the request.
	Name      *string            `json:"name,omitempty" yaml:"name,omitempty"`
	Header    *string            `json:"header,omitempty" yaml:"header,omitempty"`
	Backend   *bool              `json:"backend,omitempty" yaml:"backend,omitempty"`
	PathRegex *RegexMatchReplace `json:"pathRegex,omitempty" yaml:"pathRegex,omitempty"`
}

// Validate the fields within the HTTPPathModifier structure
func (r HTTPHostModifier) Validate() error {
	var errs error

	rewrites := []bool{r.Name != nil, r.Header != nil, r.Backend != nil, r.PathRegex != nil}
	rwc := 0
	for _, rw := range rewrites {
		if rw {
			rwc++
		}
	}

	if rwc > 1 {
		errs = errors.Join(errs, ErrHTTPHostModifierDoubleReplace)
	}

	if r.PathRegex != nil && (r.PathRegex.Pattern == "" || r.PathRegex.Substitution == "") {
		errs = errors.Join(errs, ErrHTTPHostModifierEmptyPathRegex)
	}

	return errs
}

// StringMatch holds the various match conditions.
// Only one of Exact, Prefix, SafeRegex or Distinct can be set.
// +k8s:deepcopy-gen=true
type StringMatch struct {
	// Name of the field to match on.
	Name string `json:"name" yaml:"name"`
	// Exact match condition.
	Exact *string `json:"exact,omitempty" yaml:"exact,omitempty"`
	// Prefix match condition.
	Prefix *string `json:"prefix,omitempty" yaml:"prefix,omitempty"`
	// Suffix match condition.
	Suffix *string `json:"suffix,omitempty" yaml:"suffix,omitempty"`
	// SafeRegex match condition.
	SafeRegex *string `json:"safeRegex,omitempty" yaml:"safeRegex,omitempty"`
	// Distinct match condition.
	// Used to match any and all possible unique values encountered within the Name field.
	Distinct bool `json:"distinct" yaml:"distinct"`
	// Invert inverts the final match decision
	Invert *bool `json:"invert,omitempty" yaml:"invert,omitempty"`
}

// Validate the fields within the StringMatch structure
func (s StringMatch) Validate() error {
	var errs error
	matchCount := 0
	if s.Exact != nil {
		matchCount++
	}
	if s.Prefix != nil {
		matchCount++
	}
	if s.Suffix != nil {
		matchCount++
	}
	if s.SafeRegex != nil {
		matchCount++
	}
	if s.Distinct {
		if s.Name == "" {
			errs = errors.Join(errs, ErrStringMatchNameIsEmpty)
		}
		if s.Invert != nil && *s.Invert {
			errs = errors.Join(errs, ErrStringMatchInvertDistinctInvalid)
		}
		matchCount++
	}

	if matchCount != 1 {
		errs = errors.Join(errs, ErrStringMatchConditionInvalid)
	}

	return errs
}

// TCPListener holds the TCP listener configuration.
// +k8s:deepcopy-gen=true
type TCPListener struct {
	CoreListenerDetails `json:",inline" yaml:",inline"`
	// Hostnames from the Gateway listener, matched against the SNI of an incoming
	// connection. Only set for TLS listeners; TCP listeners have no hostname.
	Hostnames []string `json:"hostnames,omitempty" yaml:"hostnames,omitempty"`
	// TLS holds information for configuring TLS on a listener.
	TLS *TLSConfig `json:"tls,omitempty" yaml:"tls,omitempty"`
	// TCPKeepalive configuration for the listener
	TCPKeepalive *TCPKeepalive `json:"tcpKeepalive,omitempty" yaml:"tcpKeepalive,omitempty"`
	// ProxyProtocol provides proxy protocol configuration.
	ProxyProtocol *ProxyProtocolSettings `json:"proxyProtocol,omitempty" yaml:"proxyProtocol,omitempty"`
	// ClientTimeout sets the timeout configuration for downstream connections.
	Timeout *ClientTimeout `json:"timeout,omitempty" yaml:"clientTimeout,omitempty"`
	// Connection settings for clients
	Connection *ClientConnection `json:"connection,omitempty" yaml:"connection,omitempty"`
	// Routes associated with TCP traffic to the listener.
	Routes []*TCPRoute `json:"routes,omitempty" yaml:"routes,omitempty"`
}

// TCPRoute holds the route information associated with the TCP Route
// +k8s:deepcopy-gen=true
type TCPRoute struct {
	// Name of the TCPRoute.
	Name string `json:"name" yaml:"name"`
	// StatName is the name of the route used for statistics and metrics.
	StatName *string `json:"statName,omitempty" yaml:"statName,omitempty"`
	// TLS holds information for configuring TLS on a listener
	TLS *TLS `json:"tls,omitempty" yaml:"tls,omitempty"`
	// Destinations associated with TCP traffic to the service.
	Destination *RouteDestination `json:"destination,omitempty" yaml:"destination,omitempty"`
	// TCPKeepalive settings associated with the upstream client connection.
	TCPKeepalive *TCPKeepalive `json:"tcpKeepalive,omitempty" yaml:"tcpKeepalive,omitempty"`
	// load balancer policy to use when routing to the backend endpoints.
	LoadBalancer *LoadBalancer `json:"loadBalancer,omitempty" yaml:"loadBalancer,omitempty"`
	// Request and connection timeout settings
	Timeout *Timeout `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	// Retry settings
	CircuitBreaker *CircuitBreaker `json:"circuitBreaker,omitempty" yaml:"circuitBreaker,omitempty"`
	// HealthCheck defines the configuration for health checking on the upstream.
	HealthCheck *HealthCheck `json:"healthCheck,omitempty" yaml:"healthCheck,omitempty"`
	// Proxy Protocol Settings
	ProxyProtocol *ProxyProtocol `json:"proxyProtocol,omitempty" yaml:"proxyProtocol,omitempty"`
	// Metadata is used to enrich envoy route metadata with user and provider-specific information
	Metadata *ResourceMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// settings of upstream connection
	BackendConnection *BackendConnection `json:"backendConnection,omitempty" yaml:"backendConnection,omitempty"`
	// Preconnect configures preconnecting to upstream endpoints
	// +optional
	Preconnect *Preconnect `json:"preconnect,omitempty" yaml:"preconnect,omitempty"`
	// DNS is used to configure how DNS resolution is handled for the route
	DNS *DNS `json:"dns,omitempty" yaml:"dns,omitempty"`
	// Authorization defines the schema for the authorization.
	Authorization *Authorization `json:"authorization,omitempty" yaml:"authorization,omitempty"`
}

// IsDynamicResolverRoute returns true if the TCPRoute routes to a dynamic resolver backend.
func (t *TCPRoute) IsDynamicResolverRoute() bool {
	// If using a dynamic resolver, only a single destination setting is expected and enforced during IR translation.
	return t.Destination != nil && len(t.Destination.Settings) == 1 && t.Destination.Settings[0].IsDynamicResolver
}

// TLS holds information for configuring TLS on a listener
// +k8s:deepcopy-gen=true
type TLS struct {
	// TLS information required for TLS Passthrough, If provided, incoming
	// connections' server names are inspected and routed to backends accordingly.
	TLSInspectorConfig *TLSInspectorConfig `json:"inspector,omitempty" yaml:"inspector,omitempty"`
	// TLS information required for TLS Termination
	Terminate *TLSConfig `json:"terminate,omitempty" yaml:"terminate,omitempty"`
}

// Validate the fields within the TCPListener structure
func (t *TCPListener) Validate() error {
	var errs error
	if t.Name == "" {
		errs = errors.Join(errs, ErrListenerNameEmpty)
	}
	if _, err := netip.ParseAddr(t.Address); err != nil {
		errs = errors.Join(errs, ErrListenerAddressInvalid)
	}
	if t.Port == 0 {
		errs = errors.Join(errs, ErrListenerPortInvalid)
	}
	for _, route := range t.Routes {
		if err := route.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

func (t *TCPRoute) Validate() error {
	var errs error

	if t.Name == "" {
		errs = errors.Join(errs, ErrRouteNameEmpty)
	}

	if t.TLS != nil && t.TLS.TLSInspectorConfig != nil {
		if err := t.TLS.TLSInspectorConfig.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	if t.TLS != nil && t.TLS.Terminate != nil {
		if err := t.TLS.Terminate.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	if t.Destination != nil {
		if err := t.Destination.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	if t.LoadBalancer != nil {
		if err := t.LoadBalancer.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	if t.HealthCheck != nil {
		if err := t.HealthCheck.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

// TLSInspectorConfig holds the configuration required for inspecting TLS
// connections.
// +k8s:deepcopy-gen=true
type TLSInspectorConfig struct {
	// Server names that are compared against the server names of a new connection.
	// Wildcard hosts are supported in the prefix form. Partial wildcards are not
	// supported, and values like *w.example.com are invalid.
	SNIs []string `json:"snis,omitempty" yaml:"snis,omitempty"`
}

func (t TLSInspectorConfig) Validate() error {
	var errs error
	if len(t.SNIs) == 0 {
		errs = errors.Join(errs, ErrTCPRouteSNIsEmpty)
	}
	return errs
}

// UDPListener holds the UDP listener configuration.
// +k8s:deepcopy-gen=true
type UDPListener struct {
	CoreListenerDetails `json:",inline" yaml:",inline"`
	// ClientTimeout sets the timeout configuration for downstream connections.
	Timeout *ClientTimeout `json:"timeout,omitempty" yaml:"clientTimeout,omitempty"`
	// Route associated with UDP traffic to the listener.
	Route *UDPRoute `json:"route,omitempty" yaml:"route,omitempty"`
}

// UDPRoute holds the route information associated with the UDP Route.
// +k8s:deepcopy-gen=true
type UDPRoute struct {
	// Name of the UDPRoute.
	Name string `json:"name" yaml:"name"`
	// Destination associated with UDP traffic to the service.
	Destination *RouteDestination `json:"destination,omitempty" yaml:"destination,omitempty"`
	// load balancer policy to use when routing to the backend endpoints.
	LoadBalancer *LoadBalancer `json:"loadBalancer,omitempty" yaml:"loadBalancer,omitempty"`
	// DNS is used to configure how DNS resolution is handled by the Envoy Proxy cluster
	DNS *DNS `json:"dns,omitempty" yaml:"dns,omitempty"`
	// CircuitBreaker holds the circuit breaker thresholds that apply to UDP. Envoy counts each
	// UDP session against the cluster's connection limit, so only MaxConnections is carried.
	CircuitBreaker *CircuitBreaker `json:"circuitBreaker,omitempty" yaml:"circuitBreaker,omitempty"`
	// HealthCheck defines the health check settings for the backend endpoints.
	HealthCheck *HealthCheck `json:"healthCheck,omitempty" yaml:"healthCheck,omitempty"`
	// Authorization defines the schema for the authorization.
	Authorization *Authorization `json:"authorization,omitempty" yaml:"authorization,omitempty"`
}

// Validate the fields within the UDPListener structure
func (h *UDPListener) Validate() error {
	var errs error
	if h.Name == "" {
		errs = errors.Join(errs, ErrListenerNameEmpty)
	}
	if _, err := netip.ParseAddr(h.Address); err != nil {
		errs = errors.Join(errs, ErrListenerAddressInvalid)
	}
	if h.Port == 0 {
		errs = errors.Join(errs, ErrListenerPortInvalid)
	}

	if h.Route != nil {
		if err := h.Route.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

func (u UDPRoute) Validate() error {
	var errs error

	if u.Name == "" {
		errs = errors.Join(errs, ErrRouteNameEmpty)
	}

	if u.Destination != nil {
		if err := u.Destination.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	if u.HealthCheck != nil {
		if err := u.HealthCheck.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}

	return errs
}

// RateLimit holds the rate limiting configuration.
// +k8s:deepcopy-gen=true
type RateLimit struct {
	// Global rate limit settings.
	Global *GlobalRateLimit `json:"global,omitempty" yaml:"global,omitempty"`

	// Local rate limit settings.
	Local *LocalRateLimit `json:"local,omitempty" yaml:"local,omitempty"`
}

// GlobalRateLimit holds the global rate limiting configuration.
// +k8s:deepcopy-gen=true
type GlobalRateLimit struct {
	// Rules for rate limiting.
	Rules []*RateLimitRule `json:"rules,omitempty" yaml:"rules,omitempty" patchStrategy:"merge" patchMergeKey:"name"`
}

// GlobalResources holds the global resources used by the Envoy that are not specific to any listener or route.
// +k8s:deepcopy-gen=true
type GlobalResources struct {
	// EnvoyClientCertificate holds the client certificate secret for envoy to use when establishing a TLS connection to
	// control plane components. For example, the rate limit service, WASM HTTP server, etc.
	EnvoyClientCertificate *TLSCertificate `json:"envoyClientCertificate,omitempty" yaml:"envoyClientCertificate,omitempty"`
	// RateLimitServiceCluster holds the rate limit service endpoints discovered from Kubernetes resources.
	RateLimitServiceCluster *RouteDestination `json:"rateLimitServiceCluster,omitempty" yaml:"rateLimitServiceCluster,omitempty"`
	// RateLimitServiceClusterTraffic holds the cluster-scoped traffic settings of the rate limit
	// service cluster, translated from EnvoyGateway.RateLimit.ServiceSettings.
	RateLimitServiceClusterTraffic *ClusterTrafficFeatures `json:"rateLimitServiceClusterTraffic,omitempty" yaml:"rateLimitServiceClusterTraffic,omitempty"`
	// ProxyServiceCluster holds the local cluster of EnvoyProxy instances
	ProxyServiceCluster *RouteDestination `json:"proxyServiceCluster,omitempty" yaml:"proxyServiceCluster,omitempty"`
	// HMACSecret holds the HMAC Secret used by the OIDC.
	// TODO: zhaohuabing move HMACSecret here
	// HMACSecret PrivateBytes
}

// GeoIPProvider holds the shared GeoIP provider configuration used by request-time GeoIP filters.
// +k8s:deepcopy-gen=true
type GeoIPProvider struct {
	// MaxMind holds MaxMind-specific provider settings.
	MaxMind *GeoIPMaxMindProvider `json:"maxMind,omitempty" yaml:"maxMind,omitempty"`
}

// GeoIPMaxMindProvider holds MaxMind database file paths.
// +k8s:deepcopy-gen=true
type GeoIPMaxMindProvider struct {
	CityDBPath        *string `json:"cityDbPath,omitempty" yaml:"cityDbPath,omitempty"`
	CountryDBPath     *string `json:"countryDbPath,omitempty" yaml:"countryDbPath,omitempty"`
	ASNDBPath         *string `json:"asnDbPath,omitempty" yaml:"asnDbPath,omitempty"`
	ISPDBPath         *string `json:"ispDbPath,omitempty" yaml:"ispDbPath,omitempty"`
	AnonymousIPDBPath *string `json:"anonymousIpDbPath,omitempty" yaml:"anonymousIpDbPath,omitempty"`
}

// LocalRateLimit holds the local rate limiting configuration.
// +k8s:deepcopy-gen=true
type LocalRateLimit struct {
	// Default rate limiting values.
	// If a request does not match any of the rules, the default values are used.
	Default RateLimitValue `json:"default,omitempty" yaml:"default,omitempty"`

	// Rules for rate limiting.
	Rules []*RateLimitRule `json:"rules,omitempty" yaml:"rules,omitempty" patchStrategy:"merge" patchMergeKey:"name"`

	// DefaultXRateLimitOption controls whether X-RateLimit response headers are emitted for
	// the default bucket (requests not matching any rule).
	// When nil, the default bucket inherits the listener-level setting from DisableRateLimitHeaders.
	// +optional
	DefaultXRateLimitOption *egv1a1.XRateLimitHeadersOption `json:"defaultXRateLimitOption,omitempty" yaml:"defaultXRateLimitOption,omitempty"`
}

// RateLimitRule holds the match and limit configuration for ratelimiting.
// +k8s:deepcopy-gen=true
type RateLimitRule struct {
	// HeaderMatches define the match conditions on the request headers for this route.
	HeaderMatches []*StringMatch `json:"headerMatches" yaml:"headerMatches"`
	// PathMatch defines the match conditions on the request path for this route.
	PathMatch *StringMatch `json:"pathMatch,omitempty" yaml:"pathMatch,omitempty"`
	// MethodMatches define the match conditions on the request methods for this route.
	MethodMatches []*StringMatch `json:"methodMatches,omitempty" yaml:"methodMatches,omitempty"`
	// CIDRMatch define the match conditions on the source IP's CIDR for this route.
	CIDRMatch *CIDRMatch `json:"cidrMatch,omitempty" yaml:"cidrMatch,omitempty"`
	// QueryParamMatches define the match conditions on the request query parameters for this route.
	QueryParamMatches []*QueryParamMatch `json:"queryParamMatches,omitempty" yaml:"queryParamMatches,omitempty"`
	// Limit holds the rate limit values.
	Limit RateLimitValue `json:"limit,omitempty" yaml:"limit,omitempty"`
	// RequestCost specifies the cost of the request.
	RequestCost *RateLimitCost `json:"requestCost,omitempty" yaml:"requestCost,omitempty"`
	// ResponseCost specifies the cost of the response.
	ResponseCost *RateLimitCost `json:"responseCost,omitempty" yaml:"responseCost,omitempty"`
	// Shared determines whether this rate limit rule applies globally across the gateway, or xRoute(s).
	// If set to true, the rule is treated as a common bucket and is shared across all routes under the backend traffic policy.
	// Must have targetRef set to Gateway or xRoute(s).
	// Default: false.
	//
	// +optional
	Shared *bool `json:"shared,omitempty" yaml:"shared,omitempty"`
	// ShadowMode determines whether this rate limit rule enables shadow mode.
	// When enabled, rate limiting functions execute as normal (cache lookup, statistics),
	// but the result is always success regardless of whether the limit was exceeded.
	// +optional
	ShadowMode *bool `json:"shadowMode,omitempty" yaml:"shadowMode,omitempty"`
	// XRateLimitOption controls whether X-RateLimit response headers are emitted for this rule.
	// When nil, the rule inherits the listener-level setting from DisableRateLimitHeaders.
	// +optional
	XRateLimitOption *egv1a1.XRateLimitHeadersOption `json:"xRateLimitOption,omitempty" yaml:"xRateLimitOption,omitempty"`
	// Name is a unique identifier for this rule, set as <policy-ns>/<policy-name>/rule/<rule-index>.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
}

// RateLimitCost specifies the cost of the request or response.
// +k8s:deepcopy-gen=true
type RateLimitCost struct {
	Number *uint64 `json:"number,omitempty" yaml:"number,omitempty"`
	Format *string `json:"format,omitempty" yaml:"format,omitempty"`
	// Negative adds the cost back to the counters instead of consuming it.
	Negative bool `json:"negative,omitempty" yaml:"negative,omitempty"`
}

// CIDRMatch defines the match conditions on the source IP's CIDR for rate limiting.
// +k8s:deepcopy-gen=true
type CIDRMatch struct {
	// CIDR is the full CIDR string (e.g. "192.168.0.0/24") from the API source match.
	CIDR string `json:"cidr" yaml:"cidr"`
	// MaskLen is the prefix length in bits (e.g. 24 for /24).
	MaskLen uint32 `json:"maskLen" yaml:"maskLen"`
	// IsIPv6 is true when the CIDR is an IPv6 range.
	IsIPv6 bool `json:"isIPv6" yaml:"isIPv6"`
	// Distinct means that each IP Address within the specified Source IP CIDR is treated as a distinct client selector
	// and uses a separate rate limit bucket/counter.
	Distinct bool `json:"distinct" yaml:"distinct"`
	// Invert when true matches when the client IP is not in the specified range(s).
	Invert bool `json:"invert" yaml:"invert"`
}

// AddressPrefix returns the network/base IP address derived from CIDR.
func (c *CIDRMatch) AddressPrefix() string {
	if c == nil {
		return ""
	}

	prefix, err := netip.ParsePrefix(c.CIDR)
	if err != nil {
		return ""
	}

	return prefix.Masked().Addr().String()
}

// QueryParamMatch defines the match attributes within the query parameters of the request.
// +k8s:deepcopy-gen=true
type QueryParamMatch struct {
	// StringMatch defines how to match against the value of the query parameter.
	// The Name field within StringMatch is used for the query parameter name.
	StringMatch `json:",inline" yaml:",inline"`
}

// TODO zhaohuabing: remove this function
func (r *RateLimitRule) IsMatchSet() bool {
	return len(r.HeaderMatches) != 0 || r.PathMatch != nil || len(r.MethodMatches) != 0 || r.CIDRMatch != nil || len(r.QueryParamMatches) != 0
}

type RateLimitUnit egv1a1.RateLimitUnit

// RateLimitValue holds the
// +k8s:deepcopy-gen=true
type RateLimitValue struct {
	// Requests are the number of requests that need to be rate limited.
	Requests uint32 `json:"requests" yaml:"requests"`
	// Unit of rate limiting.
	Unit RateLimitUnit `json:"unit" yaml:"unit"`
	// FromMetadata sources the limit value from per-request dynamic metadata,
	// overriding Requests/Unit when the metadata value is present.
	FromMetadata *RateLimitValueMetadata `json:"fromMetadata,omitempty" yaml:"fromMetadata,omitempty"`
}

// RateLimitValueMetadata specifies the dynamic metadata to source the limit value from.
// +k8s:deepcopy-gen=true
type RateLimitValueMetadata struct {
	// Namespace is the namespace of the dynamic metadata.
	Namespace string `json:"namespace" yaml:"namespace"`
	// Key is the key to retrieve the limit value from within the namespaced filter metadata.
	Key string `json:"key" yaml:"key"`
}

// BandwidthLimit holds bandwidth limiting configuration for request and/or response directions.
// At least one of Request or Response must be non-nil.
// +k8s:deepcopy-gen=true
type BandwidthLimit struct {
	// Request configures bandwidth limiting for the request direction.
	Request *BandwidthLimitConfig `json:"request,omitempty" yaml:"request,omitempty"`
	// Response configures bandwidth limiting for the response direction.
	Response *BandwidthLimitConfig `json:"response,omitempty" yaml:"response,omitempty"`
}

// BandwidthLimitConfig holds the bandwidth limit configuration for one direction.
// +k8s:deepcopy-gen=true
type BandwidthLimitConfig struct {
	// LimitKibps specifies the bandwidth in kibibytes per second (KiB/s).
	LimitKibps uint64 `json:"limitKibps" yaml:"limitKibps"`
	// ResponseTrailers configures trailer headers appended when bandwidth limiting introduces delays.
	// Only applicable to the response direction.
	ResponseTrailers *BandwidthLimitResponseTrailers `json:"responseTrailers,omitempty" yaml:"responseTrailers,omitempty"`
}

// BandwidthLimitResponseTrailers holds trailer prefix configuration for bandwidth limiting.
// +k8s:deepcopy-gen=true
type BandwidthLimitResponseTrailers struct {
	// Prefix is prepended to each trailer header name.
	Prefix *string `json:"prefix,omitempty" yaml:"prefix,omitempty"`
}

type ProxyAccessLogType egv1a1.ProxyAccessLogType

const (
	ProxyAccessLogTypeRoute    = ProxyAccessLogType(egv1a1.ProxyAccessLogTypeRoute)
	ProxyAccessLogTypeListener = ProxyAccessLogType(egv1a1.ProxyAccessLogTypeListener)
	ProxyAccessLogTypeUpstream = ProxyAccessLogType(egv1a1.ProxyAccessLogTypeUpstream)
)

// ReadyListener holds the configuration for ready listener.
// +k8s:deepcopy-gen=true
type ReadyListener struct {
	IPFamily egv1a1.IPFamily `json:"ipFamily" yaml:"ipFamily"`
	Address  string          `json:"address" yaml:"address"`
	Port     uint32          `json:"port" yaml:"port"`
	Path     string          `json:"path" yaml:"path"`
}

// AccessLog holds the access logging configuration.
// +k8s:deepcopy-gen=true
type AccessLog struct {
	Text          []*TextAccessLog          `json:"text,omitempty" yaml:"text,omitempty"`
	JSON          []*JSONAccessLog          `json:"json,omitempty" yaml:"json,omitempty"`
	ALS           []*ALSAccessLog           `json:"als,omitempty" yaml:"als,omitempty"`
	OpenTelemetry []*OpenTelemetryAccessLog `json:"openTelemetry,omitempty" yaml:"openTelemetry,omitempty"`
}

// TextAccessLog holds the configuration for text access logging.
// +k8s:deepcopy-gen=true
type TextAccessLog struct {
	CELMatches []string            `json:"celMatches,omitempty" yaml:"celMatches,omitempty"`
	Format     *string             `json:"format,omitempty" yaml:"format,omitempty"`
	Path       string              `json:"path" yaml:"path"`
	LogType    *ProxyAccessLogType `json:"logType,omitempty" yaml:"logType,omitempty"`
}

// JSONAccessLog holds the configuration for JSON access logging.
// +k8s:deepcopy-gen=true
type JSONAccessLog struct {
	CELMatches []string            `json:"celMatches,omitempty" yaml:"celMatches,omitempty"`
	JSON       []MapEntry          `json:"json,omitempty" yaml:"json,omitempty"`
	Path       string              `json:"path" yaml:"path"`
	LogType    *ProxyAccessLogType `json:"logType,omitempty" yaml:"logType,omitempty"`
}

// ALSAccessLog holds the configuration for gRPC ALS access logging.
// +k8s:deepcopy-gen=true
type ALSAccessLog struct {
	CELMatches  []string                          `json:"celMatches,omitempty" yaml:"celMatches,omitempty"`
	LogName     string                            `json:"name" yaml:"name"`
	Destination RouteDestination                  `json:"destination,omitempty" yaml:"destination,omitempty"`
	Traffic     *TrafficFeatures                  `json:"traffic,omitempty" yaml:"traffic,omitempty"`
	Type        egv1a1.ALSEnvoyProxyAccessLogType `json:"type" yaml:"type"`
	Text        *string                           `json:"text,omitempty" yaml:"text,omitempty"`
	Attributes  []MapEntry                        `json:"attributes,omitempty" yaml:"attributes,omitempty"`
	HTTP        *ALSAccessLogHTTP                 `json:"http,omitempty" yaml:"http,omitempty"`
	LogType     *ProxyAccessLogType               `json:"logType,omitempty" yaml:"logType,omitempty"`
}

// ALSAccessLogHTTP holds the configuration for HTTP ALS access logging.
// +k8s:deepcopy-gen=true
type ALSAccessLogHTTP struct {
	RequestHeaders   []string `json:"requestHeaders,omitempty" yaml:"requestHeaders,omitempty"`
	ResponseHeaders  []string `json:"responseHeaders,omitempty" yaml:"responseHeaders,omitempty"`
	ResponseTrailers []string `json:"responseTrailers,omitempty" yaml:"responseTrailers,omitempty"`
}

// OpenTelemetryAccessLog holds the configuration for OpenTelemetry access logging.
// +k8s:deepcopy-gen=true
type OpenTelemetryAccessLog struct {
	CELMatches         []string             `json:"celMatches,omitempty" yaml:"celMatches,omitempty"`
	Authority          string               `json:"authority,omitempty" yaml:"authority,omitempty"`
	Text               *string              `json:"text,omitempty" yaml:"text,omitempty"`
	Attributes         []MapEntry           `json:"attributes,omitempty" yaml:"attributes,omitempty"`
	ResourceAttributes []MapEntry           `json:"resourceAttributes,omitempty" yaml:"resourceAttributes,omitempty"`
	Headers            []gwapiv1.HTTPHeader `json:"headers,omitempty" yaml:"headers,omitempty"`
	Destination        RouteDestination     `json:"destination,omitempty" yaml:"destination,omitempty"`
	Traffic            *TrafficFeatures     `json:"traffic,omitempty" yaml:"traffic,omitempty"`
	LogType            *ProxyAccessLogType  `json:"logType,omitempty" yaml:"logType,omitempty"`
}

// EnvoyPatchPolicy defines the intermediate representation of the EnvoyPatchPolicy resource.
// +k8s:deepcopy-gen=true
type EnvoyPatchPolicy struct {
	EnvoyPatchPolicyStatus
	// JSONPatches are the JSON Patches that
	// are to be applied to generated Xds linked to the gateway.
	JSONPatches []*JSONPatchConfig `json:"jsonPatches,omitempty" yaml:"jsonPatches,omitempty"`
}

// EnvoyPatchPolicyStatus defines the status reference for the EnvoyPatchPolicy resource
// +k8s:deepcopy-gen=true
type EnvoyPatchPolicyStatus struct {
	Name       string `json:"name,omitempty" yaml:"name"`
	Namespace  string `json:"namespace,omitempty" yaml:"namespace"`
	Generation int64  `json:"generation,omitempty" yaml:"generation"`
	// Status of the EnvoyPatchPolicy
	Status *gwapiv1.PolicyStatus `json:"status,omitempty" yaml:"status,omitempty"`
}

// JSONPatchConfig defines the configuration for patching a Envoy xDS Resource
// using JSONPatch semantics
// +k8s:deepcopy-gen=true
type JSONPatchConfig struct {
	// Type is the typed URL of the Envoy xDS Resource
	Type string `json:"type" yaml:"type"`
	// Name is the name of the resource
	Name string `json:"name" yaml:"name"`
	// Patch defines the JSON Patch Operation
	Operation JSONPatchOperation `json:"operation" yaml:"operation"`
}

type JSONPatchOp string

const (
	JSONPatchOpAdd     JSONPatchOp = "add"
	JSONPatchOpRemove  JSONPatchOp = "remove"
	JSONPatchOpReplace JSONPatchOp = "replace"
	JSONPatchOpCopy    JSONPatchOp = "copy"
	JSONPatchOpMove    JSONPatchOp = "move"
	JSONPatchOpTest    JSONPatchOp = "test"
)

func TranslateJSONPatchOp(op egv1a1.JSONPatchOperationType) JSONPatchOp {
	switch op {
	case "add":
		return JSONPatchOpAdd
	case "remove":
		return JSONPatchOpRemove
	case "replace":
		return JSONPatchOpReplace
	case "move":
		return JSONPatchOpMove
	case "copy":
		return JSONPatchOpCopy
	case "test":
		return JSONPatchOpTest
	default:
		return ""
	}
}

// JSONPatchOperation defines the JSON Patch Operation as defined in
// https://datatracker.ietf.org/doc/html/rfc6902
// +k8s:deepcopy-gen=true
type JSONPatchOperation struct {
	// Op is the type of operation to perform
	Op JSONPatchOp `json:"op" yaml:"op"`
	// Path is the location of the target document/field where the operation will be performed
	// Refer to https://datatracker.ietf.org/doc/html/rfc6901 for more details.
	// +optional
	Path *string `json:"path,omitempty"  yaml:"path,omitempty"`
	// JSONPath specifies the locations of the target document/field where the operation will be performed
	// Refer to https://datatracker.ietf.org/doc/rfc9535/ for more details.
	// +optional
	JSONPath *string `json:"jsonPath,omitempty"  yaml:"jsonPath,omitempty"`
	// From is the source location of the value to be copied or moved. Only valid
	// for move or copy operations
	// Refer to https://datatracker.ietf.org/doc/html/rfc6901 for more details.
	// +optional
	From *string `json:"from,omitempty" yaml:"from,omitempty"`
	// Value is the new value of the path location.
	Value *apiextensionsv1.JSON `json:"value,omitempty" yaml:"value,omitempty"`
}

func (o *JSONPatchOperation) IsPathNilOrEmpty() bool {
	return o.Path == nil || *o.Path == EmptyPath
}

func (o *JSONPatchOperation) IsJSONPathNilOrEmpty() bool {
	return o.JSONPath == nil || *o.JSONPath == EmptyPath
}

// Validate ensures that the appropriate fields are set for each operation type according to RFC 6902:
// https://www.rfc-editor.org/rfc/rfc6902.html
func (o *JSONPatchOperation) Validate() error {
	if o.Path == nil && o.JSONPath == nil {
		return fmt.Errorf("a patch operation must specify a path or jsonPath")
	}
	switch o.Op {
	case JSONPatchOpAdd, JSONPatchOpReplace, JSONPatchOpTest:
		if o.Value == nil {
			return fmt.Errorf("the %s operation requires a value", o.Op)
		}
		if o.From != nil {
			return fmt.Errorf("the %s operation doesn't support a from attribute", o.Op)
		}
	case JSONPatchOpRemove:
		if o.From != nil || o.Value != nil {
			return fmt.Errorf("value and from can't be specified with the remove operation")
		}
	case JSONPatchOpMove, JSONPatchOpCopy:
		if o.From == nil {
			return fmt.Errorf("the %s operation requires a valid from attribute", o.Op)
		}
		if o.Value != nil {
			return fmt.Errorf("the %s operation doesn't support a value attribute", o.Op)
		}
	default:
		return fmt.Errorf("unsupported JSONPatch operation")
	}
	return nil
}

// Tracing defines the configuration for tracing a Envoy xDS Resource
// +k8s:deepcopy-gen=true
type Tracing struct {
	ServiceName         string                  `json:"serviceName"`
	Authority           string                  `json:"authority,omitempty"`
	SamplingRate        float64                 `json:"samplingRate,omitempty"`
	ClientSamplingRate  *float64                `json:"clientSamplingRate,omitempty"`
	OverallSamplingRate *float64                `json:"overallSamplingRate,omitempty"`
	CustomTags          []CustomTagMapEntry     `json:"customTags,omitempty"`
	Tags                []MapEntry              `json:"tags,omitempty"`
	ResourceAttributes  []MapEntry              `json:"resourceAttributes,omitempty" yaml:"resourceAttributes,omitempty"`
	Destination         RouteDestination        `json:"destination,omitempty"`
	Traffic             *TrafficFeatures        `json:"traffic,omitempty"`
	Provider            egv1a1.TracingProvider  `json:"provider"`
	Headers             []gwapiv1.HTTPHeader    `json:"headers,omitempty" yaml:"headers,omitempty"`
	SpanName            *egv1a1.TracingSpanName `json:"spanName,omitempty"`
}

// Metrics defines the configuration for metrics generated by Envoy
// +k8s:deepcopy-gen=true
type Metrics struct {
	EnableVirtualHostStats             bool `json:"enableVirtualHostStats" yaml:"enableVirtualHostStats"`
	EnablePerEndpointStats             bool `json:"enablePerEndpointStats" yaml:"enablePerEndpointStats"`
	EnableRequestResponseSizesStats    bool `json:"enableRequestResponseSizesStats" yaml:"enableRequestResponseSizesStats"`
	EnableCircuitBreakerRemainingStats bool `json:"enableCircuitBreakerRemainingStats" yaml:"enableCircuitBreakerRemainingStats"`
}

// TCPKeepalive define the TCP Keepalive configuration.
// +k8s:deepcopy-gen=true
type TCPKeepalive struct {
	// The total number of unacknowledged probes to send before deciding
	// the connection is dead.
	// Defaults to 9.
	Probes *uint32 `json:"probes,omitempty" yaml:"probes,omitempty"`
	// The duration, in seconds, a connection needs to be idle before keep-alive
	// probes start being sent.
	// Defaults to `7200s`.
	IdleTime *uint32 `json:"idleTime,omitempty" yaml:"idleTime,omitempty"`
	// The duration, in seconds, between keep-alive probes.
	// Defaults to `75s`.
	Interval *uint32 `json:"interval,omitempty" yaml:"interval,omitempty"`
}

// LoadBalancer defines the load balancer settings.
// +k8s:deepcopy-gen=true
type LoadBalancer struct {
	// RoundRobin load balacning policy
	RoundRobin *RoundRobin `json:"roundRobin,omitempty" yaml:"roundRobin,omitempty"`
	// LeastRequest load balancer policy
	LeastRequest *LeastRequest `json:"leastRequest,omitempty" yaml:"leastRequest,omitempty"`
	// Random load balancer policy
	Random *Random `json:"random,omitempty" yaml:"random,omitempty"`
	// ConsistentHash load balancer policy
	ConsistentHash *ConsistentHash `json:"consistentHash,omitempty" yaml:"consistentHash,omitempty"`
	// BackendUtilization load balancer policy
	BackendUtilization *BackendUtilization `json:"backendUtilization,omitempty" yaml:"backendUtilization,omitempty"`
	// PreferLocal defines the configuration related to the distribution of requests between locality zones.
	PreferLocal *PreferLocalZone `json:"preferLocal,omitempty" yaml:"preferLocal,omitempty"`
	// WeightedZones defines explicit weight-based traffic distribution across locality zones.
	WeightedZones []WeightedZoneConfig `json:"weightedZones,omitempty" yaml:"weightedZones,omitempty"`
	// EndpointOverride defines the configuration for endpoint override.
	// When specified, the load balancer will attempt to route requests to endpoints
	// based on the override information extracted from request headers or metadata.
	//  If the override endpoints are not available, the configured load balancer policy will be used as fallback.
	EndpointOverride *EndpointOverride `json:"endpointOverride,omitempty" yaml:"endpointOverride,omitempty"`
}

// Validate the fields within the LoadBalancer structure
func (l *LoadBalancer) Validate() error {
	var errs error
	matchCount := 0
	if l.RoundRobin != nil {
		matchCount++
	}
	if l.LeastRequest != nil {
		matchCount++
	}
	if l.Random != nil {
		matchCount++
	}
	if l.ConsistentHash != nil {
		matchCount++
	}
	if l.BackendUtilization != nil {
		matchCount++
	}
	if matchCount != 1 {
		errs = errors.Join(errs, ErrLoadBalancerInvalid)
	}

	return errs
}

// RoundRobin load balancer settings
// +k8s:deepcopy-gen=true
type RoundRobin struct {
	// SlowStart defines the slow start configuration.
	// If set, slow start mode is enabled for newly added hosts in the cluster.
	SlowStart *SlowStart `json:"slowStart,omitempty" yaml:"slowStart,omitempty"`
}

// LeastRequest load balancer settings
// +k8s:deepcopy-gen=true
type LeastRequest struct {
	// SlowStart defines the slow start configuration.
	// If set, slow start mode is enabled for newly added hosts in the cluster.
	SlowStart *SlowStart `json:"slowStart,omitempty" yaml:"slowStart,omitempty"`
}

// Random load balancer settings
// +k8s:deepcopy-gen=true
type Random struct{}

// BackendUtilization load balancer settings
// +k8s:deepcopy-gen=true
type BackendUtilization struct {
	BlackoutPeriod                     *metav1.Duration    `json:"blackoutPeriod,omitempty" yaml:"blackoutPeriod,omitempty"`
	WeightExpirationPeriod             *metav1.Duration    `json:"weightExpirationPeriod,omitempty" yaml:"weightExpirationPeriod,omitempty"`
	WeightUpdatePeriod                 *metav1.Duration    `json:"weightUpdatePeriod,omitempty" yaml:"weightUpdatePeriod,omitempty"`
	ErrorUtilizationPenaltyPercent     *uint32             `json:"errorUtilizationPenaltyPercent,omitempty" yaml:"errorUtilizationPenaltyPercent,omitempty"`
	MetricNamesForComputingUtilization []string            `json:"metricNamesForComputingUtilization,omitempty" yaml:"metricNamesForComputingUtilization,omitempty"`
	SlowStart                          *SlowStart          `json:"slowStart,omitempty" yaml:"slowStart,omitempty"`
	KeepResponseHeaders                *bool               `json:"keepResponseHeaders,omitempty" yaml:"keepResponseHeaders,omitempty"`
	OutOfBand                          *OutOfBandReporting `json:"outOfBand,omitempty" yaml:"outOfBand,omitempty"`
}

// OutOfBandReporting configures out-of-band ORCA load reporting for the
// BackendUtilization load balancer.
// +k8s:deepcopy-gen=true
type OutOfBandReporting struct {
	// ReportingPeriod is how often Envoy requests load reports from the server.
	ReportingPeriod *metav1.Duration `json:"reportingPeriod,omitempty" yaml:"reportingPeriod,omitempty"`
	// Port overrides the port used for the out-of-band reporting connection.
	Port *int32 `json:"port,omitempty" yaml:"port,omitempty"`
	// Authority overrides the :authority header on the out-of-band gRPC stream.
	Authority *string `json:"authority,omitempty" yaml:"authority,omitempty"`
}

// ConsistentHash load balancer settings
// +k8s:deepcopy-gen=true
type ConsistentHash struct {
	// Hash based on the Source IP Address
	SourceIP    *bool                `json:"sourceIP,omitempty" yaml:"sourceIP,omitempty"`
	Headers     []*egv1a1.Header     `json:"headers,omitempty" yaml:"headers,omitempty"`
	Cookie      *egv1a1.Cookie       `json:"cookie,omitempty" yaml:"cookie,omitempty"`
	QueryParams []*egv1a1.QueryParam `json:"queryParams,omitempty" yaml:"queryParams,omitempty"`
	TableSize   *uint64              `json:"tableSize,omitempty" yaml:"tableSize,omitempty"`
}

type ProxyProtocolVersion string

const (
	// ProxyProtocolVersionV1 is the PROXY protocol version 1 (human readable format).
	ProxyProtocolVersionV1 ProxyProtocolVersion = "V1"
	// ProxyProtocolVersionV2 is the PROXY protocol version 2 (binary format).
	ProxyProtocolVersionV2 ProxyProtocolVersion = "V2"
)

// ProxyProtocol upstream settings
// +k8s:deepcopy-gen=true
type ProxyProtocol struct {
	// Version of proxy protocol to use
	Version ProxyProtocolVersion `json:"version,omitempty" yaml:"version,omitempty"`
}

// SlowStart defines the slow start configuration.
// +k8s:deepcopy-gen=true
type SlowStart struct {
	// Window defines the duration of the warm up period for newly added host.
	Window *metav1.Duration `json:"window" yaml:"window"`
}

// Backend CircuitBreaker settings for the DEFAULT routing priority
// +k8s:deepcopy-gen=true
type CircuitBreaker struct {
	// The maximum number of connections that Envoy will establish.
	MaxConnections *uint32 `json:"maxConnections,omitempty" yaml:"maxConnections,omitempty"`

	// The maximum number of pending requests that Envoy will queue.
	MaxPendingRequests *uint32 `json:"maxPendingRequests,omitempty" yaml:"maxPendingRequests,omitempty"`

	// The maximum number of parallel requests that Envoy will make.
	MaxParallelRequests *uint32 `json:"maxParallelRequests,omitempty" yaml:"maxParallelRequests,omitempty"`

	// The maximum number of parallel requests that Envoy will make.
	MaxRequestsPerConnection *uint32 `json:"maxRequestsPerConnection,omitempty" yaml:"maxRequestsPerConnection,omitempty"`

	// The maximum number of parallel retries that Envoy will make.
	MaxParallelRetries *uint32 `json:"maxParallelRetries,omitempty" yaml:"maxParallelRetries,omitempty"`

	// PerEndpoint defines per-endpoint Circuit Breakers
	PerEndpoint *PerEndpointCircuitBreakers `json:"perEndpoint,omitempty"`

	// RetryBudget defines the retry budget configuration.
	RetryBudget *RetryBudget `json:"retryBudget,omitempty" yaml:"retryBudget,omitempty"`
}

// UDPOnly returns the subset of cb that Envoy enforces on a udp_proxy cluster, or nil if none of
// it applies. udp_proxy counts each session against the cluster's connection limit and checks no
// other threshold, so only MaxConnections is kept.
func (cb *CircuitBreaker) UDPOnly() *CircuitBreaker {
	if cb == nil || cb.MaxConnections == nil {
		return nil
	}
	return &CircuitBreaker{MaxConnections: new(*cb.MaxConnections)}
}

// PerEndpointCircuitBreakers defines the per-endpoint Circuit Breaker configuration.
// +k8s:deepcopy-gen=true
type PerEndpointCircuitBreakers struct {
	// MaxConnections configures the maximum number of connections that Envoy will establish per-endpoint to the referenced backend defined within a xRoute rule.
	MaxConnections *uint32 `json:"maxConnections,omitempty"`
}

// HealthCheck defines health check settings
// +k8s:deepcopy-gen=true
type HealthCheck struct {
	Active *ActiveHealthCheck `json:"active,omitempty" yaml:"active,omitempty"`

	Passive *OutlierDetection `json:"passive,omitempty" yaml:"passive,omitempty"`

	PanicThreshold *uint32 `json:"panicThreshold,omitempty" yaml:"panicThreshold,omitempty"`
}

// UDPOnly returns the part of hc that a UDP cluster can use: only the UDP active checker applies
// to a UDPRoute backend, and passive checks have no effect there.
func (hc *HealthCheck) UDPOnly() *HealthCheck {
	if hc == nil {
		return nil
	}
	out := &HealthCheck{PanicThreshold: hc.PanicThreshold}
	if hc.Active != nil && hc.Active.UDP != nil {
		out.Active = hc.Active.DeepCopy()
	}
	if out.Active == nil && out.PanicThreshold == nil {
		return nil
	}
	return out
}

// NonUDP returns the part of hc that an HTTP, gRPC, TCP or TLS cluster can use: the UDP active
// checker only applies to UDPRoute, so it's dropped here.
func (hc *HealthCheck) NonUDP() *HealthCheck {
	if hc == nil || hc.Active == nil || hc.Active.UDP == nil {
		return hc.DeepCopy()
	}
	out := hc.DeepCopy()
	out.Active = nil
	if out.Passive == nil && out.PanicThreshold == nil {
		return nil
	}
	return out
}

// OutlierDetection defines passive health check settings
// +k8s:deepcopy-gen=true
type OutlierDetection struct {
	// Interval defines the time between passive health checks.
	Interval *metav1.Duration `json:"interval,omitempty"`
	// SplitExternalLocalOriginErrors enables splitting of errors between external and local origin.
	SplitExternalLocalOriginErrors *bool `json:"splitExternalLocalOriginErrors,omitempty" yaml:"splitExternalLocalOriginErrors,omitempty"`
	// ConsecutiveLocalOriginFailures sets the number of consecutive local origin failures triggering ejection.
	ConsecutiveLocalOriginFailures *uint32 `json:"consecutiveLocalOriginFailures,omitempty" yaml:"consecutiveLocalOriginFailures,omitempty"`
	// ConsecutiveGatewayErrors sets the number of consecutive gateway errors triggering ejection.
	ConsecutiveGatewayErrors *uint32 `json:"consecutiveGatewayErrors,omitempty" yaml:"consecutiveGatewayErrors,omitempty"`
	// Consecutive5xxErrors sets the number of consecutive 5xx errors triggering ejection.
	Consecutive5xxErrors *uint32 `json:"consecutive5XxErrors,omitempty" yaml:"consecutive5XxErrors,omitempty"`
	// BaseEjectionTime defines the base duration for which a host will be ejected on consecutive failures.
	BaseEjectionTime *metav1.Duration `json:"baseEjectionTime,omitempty" yaml:"baseEjectionTime,omitempty"`
	// MaxEjectionPercent sets the maximum percentage of hosts in a cluster that can be ejected.
	MaxEjectionPercent *uint32 `json:"maxEjectionPercent,omitempty" yaml:"maxEjectionPercent,omitempty"`
	// FailurePercentageThreshold sets the failure percentage threshold for outlier detection.
	FailurePercentageThreshold *uint32 `json:"failurePercentageThreshold,omitempty" yaml:"failurePercentageThreshold,omitempty"`
	// AlwaysEjectOneEndpoint defines whether at least one host should be ejected, regardless of MaxEjectionPercent.
	AlwaysEjectOneEndpoint *bool `json:"alwaysEjectOneEndpoint,omitempty" yaml:"alwaysEjectOneEndpoint,omitempty"`
}

// ActiveHealthCheck defines active health check settings
// +k8s:deepcopy-gen=true
type ActiveHealthCheck struct {
	// Timeout defines the time to wait for a health check response.
	Timeout *metav1.Duration `json:"timeout"`
	// Interval defines the time between active health checks.
	Interval *metav1.Duration `json:"interval"`
	// InitialJitter defines the initial jitter to apply to the health check interval.
	InitialJitter *gwapiv1.Duration `json:"initialJitter,omitempty"`
	// UnhealthyThreshold defines the number of unhealthy health checks required before a backend host is marked unhealthy.
	UnhealthyThreshold *uint32 `json:"unhealthyThreshold"`
	// HealthyThreshold defines the number of healthy health checks required before a backend host is marked healthy.
	HealthyThreshold *uint32 `json:"healthyThreshold"`
	// DisableConnectionReuse determines whether the health check connection is closed after each probe.
	DisableConnectionReuse *bool `json:"disableConnectionReuse,omitempty" yaml:"disableConnectionReuse,omitempty"`
	// HTTP defines the configuration of http health checker.
	HTTP *HTTPHealthChecker `json:"http,omitempty" yaml:"http,omitempty"`
	// TCP defines the configuration of tcp health checker.
	TCP *TCPHealthChecker `json:"tcp,omitempty" yaml:"tcp,omitempty"`
	// GRPC defines if the GRPC healthcheck service should be used
	GRPC *GRPCHealthChecker `json:"grpc,omitempty" yaml:"grpc,omitempty"`
	// UDP defines the configuration of the UDP health checker.
	UDP *UDPHealthChecker `json:"udp,omitempty" yaml:"udp,omitempty"`
	// Overrides defines the configuration of the overriding health check settings for all endpoints
	// in the backend cluster.
	Overrides *HealthCheckOverrides `json:"overrides,omitempty" yaml:"overrides,omitempty"`
	// BackendHealthCheckLog configures HC event logging for this cluster via BTP ClusterSettings.
	// Takes precedence over the gateway-level HealthCheckLog.
	BackendHealthCheckLog *ProxyHealthCheckLog `json:"backendHealthCheckLog,omitempty" yaml:"backendHealthCheckLog,omitempty"`
}

// ProxyHealthCheckLog holds health check event logging configuration.
// +k8s:deepcopy-gen=true
type ProxyHealthCheckLog struct {
	// FileSinks is the list of file-based sinks for health check event logs.
	FileSinks []FileEnvoyProxyHealthCheckLog `json:"fileSinks,omitempty" yaml:"fileSinks,omitempty"`
	// AlwaysLogHealthCheckFailures enables logging of all HC failures.
	AlwaysLogHealthCheckFailures bool `json:"alwaysLogHealthCheckFailures,omitempty" yaml:"alwaysLogHealthCheckFailures,omitempty"`
	// AlwaysLogHealthCheckSuccess enables logging of all HC successes.
	AlwaysLogHealthCheckSuccess bool `json:"alwaysLogHealthCheckSuccess,omitempty" yaml:"alwaysLogHealthCheckSuccess,omitempty"`
}

// FileEnvoyProxyHealthCheckLog is the IR representation of a file-based health check event log sink.
// +k8s:deepcopy-gen=true
type FileEnvoyProxyHealthCheckLog struct {
	// Path is the file path for the health check event log.
	Path string `json:"path" yaml:"path"`
}

// Validate the fields within the HealthCheck structure.
func (h *HealthCheck) Validate() error {
	var errs error
	if h.Active != nil {
		if h.Active.Timeout != nil && h.Active.Timeout.Duration == 0 {
			errs = errors.Join(errs, ErrHealthCheckTimeoutInvalid)
		}
		if h.Active.Interval != nil && h.Active.Interval.Duration == 0 {
			errs = errors.Join(errs, ErrHealthCheckIntervalInvalid)
		}
		if h.Active.InitialJitter != nil {
			if d, err := time.ParseDuration(string(*h.Active.InitialJitter)); err != nil || d < 0 {
				errs = errors.Join(errs, ErrHealthCheckInitialJitterInvalid)
			}
		}
		if h.Active.UnhealthyThreshold != nil && *h.Active.UnhealthyThreshold == 0 {
			errs = errors.Join(errs, ErrHealthCheckUnhealthyThresholdInvalid)
		}
		if h.Active.HealthyThreshold != nil && *h.Active.HealthyThreshold == 0 {
			errs = errors.Join(errs, ErrHealthCheckHealthyThresholdInvalid)
		}

		matchCount := 0
		if h.Active.HTTP != nil {
			matchCount++
		}
		if h.Active.TCP != nil {
			matchCount++
		}
		if h.Active.GRPC != nil {
			matchCount++
		}
		if h.Active.UDP != nil {
			matchCount++
		}
		if matchCount > 1 {
			errs = errors.Join(errs, ErrHealthCheckerInvalid)
		}

		if h.Active.HTTP != nil {
			if err := h.Active.HTTP.Validate(); err != nil {
				errs = errors.Join(errs, err)
			}
		}
		if h.Active.TCP != nil {
			if err := h.Active.TCP.Validate(); err != nil {
				errs = errors.Join(errs, err)
			}
		}
		if h.Active.UDP != nil {
			if err := h.Active.UDP.Validate(); err != nil {
				errs = errors.Join(errs, err)
			}
		}

		if h.Active.Overrides != nil {
			if err := h.Active.Overrides.Validate(); err != nil {
				errs = errors.Join(errs, err)
			}
		}
	}

	if h.Passive != nil {
		if h.Passive.BaseEjectionTime != nil && h.Passive.BaseEjectionTime.Duration == 0 {
			errs = errors.Join(errs, ErrOutlierDetectionBaseEjectionTimeInvalid)
		}

		if h.Passive.Interval != nil && h.Passive.Interval.Duration == 0 {
			errs = errors.Join(errs, ErrOutlierDetectionIntervalInvalid)
		}
	}

	if h.PanicThreshold != nil {
		if *h.PanicThreshold > 100 {
			errs = errors.Join(errs, ErrPanicThresholdInvalid)
		}
	}

	return errs
}

// HTTPHealthChecker defines the settings of http health check.
// +k8s:deepcopy-gen=true
type HTTPHealthChecker struct {
	// Host defines the value of the host header in the HTTP health check request.
	Host string `json:"host" yaml:"host"`
	// Path defines the HTTP path that will be requested during health checking.
	Path string `json:"path" yaml:"path"`
	// Protocol defines the HTTP protocol used to send health check requests.
	// If unset or set to Auto, it's derived from the effective upstream protocol of
	// the backend.
	Protocol *egv1a1.HTTPHealthCheckProtocol `json:"protocol,omitempty" yaml:"protocol,omitempty"`
	// Method defines the HTTP method used for health checking.
	Method *string `json:"method,omitempty" yaml:"method,omitempty"`
	// ExpectedStatuses defines a list of HTTP response statuses considered healthy.
	ExpectedStatuses []HTTPStatus `json:"expectedStatuses,omitempty" yaml:"expectedStatuses,omitempty"`
	// RetriableStatuses defines a list of HTTP response statuses considered retriable.
	RetriableStatuses []HTTPStatus `json:"retriableStatuses,omitempty" yaml:"retriableStatuses,omitempty"`
	// ExpectedResponse defines a list of HTTP expected responses to match.
	ExpectedResponse *HealthCheckPayload `json:"expectedResponse,omitempty" yaml:"expectedResponses,omitempty"`
	// RequestBody defines the HTTP request body payload sent during health checking.
	RequestBody *HealthCheckPayload `json:"requestBody,omitempty" yaml:"requestBody,omitempty"`
}

// Validate the fields within the HTTPHealthChecker structure.
func (c *HTTPHealthChecker) Validate() error {
	var errs error
	if c.Path == "" {
		errs = errors.Join(errs, ErrHCHTTPPathInvalid)
	}
	if c.Method != nil {
		switch *c.Method {
		case http.MethodGet:
		case http.MethodHead:
		case http.MethodPost:
		case http.MethodPut:
		case http.MethodDelete:
		case http.MethodOptions:
		case http.MethodTrace:
		case http.MethodPatch:
		case "":
		default:
			errs = errors.Join(errs, ErrHCHTTPMethodInvalid)
		}
	}
	if len(c.ExpectedStatuses) == 0 {
		errs = errors.Join(errs, ErrHCHTTPExpectedStatusesInvalid)
	}
	for _, r := range c.ExpectedStatuses {
		if err := r.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	for _, r := range c.RetriableStatuses {
		if err := r.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if c.ExpectedResponse != nil {
		if err := c.ExpectedResponse.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if c.RequestBody != nil {
		if err := c.RequestBody.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

// HTTPStatus represents http status code.
type HTTPStatus int

func (h HTTPStatus) Validate() error {
	if h < 100 || h >= 600 {
		return ErrHTTPStatusInvalid
	}
	return nil
}

// GRPCHealthChecker defines the settings of the gRPC health check.
// +k8s:deepcopy-gen=true
type GRPCHealthChecker struct {
	// Service is the name of a specific service hosted by the server for
	// which the health check should be requested. If not specified, then the default
	// is to send a health check request for the entire server.
	Service *string `json:"service,omitempty" yaml:"service,omitempty"`
	// Authority is the value of the :authority header in the gRPC health check request.
	// If not specified, the effective route hostname is used, and if that is not
	// available either, Envoy falls back to the cluster name.
	Authority string `json:"authority,omitempty" yaml:"authority,omitempty"`
}

// TCPHealthChecker defines the settings of tcp health check.
// +k8s:deepcopy-gen=true
type TCPHealthChecker struct {
	Send    *HealthCheckPayload `json:"send,omitempty" yaml:"send,omitempty"`
	Receive *HealthCheckPayload `json:"receive,omitempty" yaml:"receive,omitempty"`
}

// Validate the fields within the TCPHealthChecker structure.
func (c *TCPHealthChecker) Validate() error {
	var errs error
	if c.Send != nil {
		if err := c.Send.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	if c.Receive != nil {
		if err := c.Receive.Validate(); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

// UDPHealthChecker defines the settings of the UDP health checker.
// +k8s:deepcopy-gen=true
type UDPHealthChecker struct {
	Send    *HealthCheckPayload `json:"send,omitempty" yaml:"send,omitempty"`
	Receive *HealthCheckPayload `json:"receive,omitempty" yaml:"receive,omitempty"`
}

// Validate the fields within the UDPHealthChecker structure.
func (c *UDPHealthChecker) Validate() error {
	if c.Send == nil || c.Receive == nil {
		return ErrUDPHealthCheckerPayloadMissing
	}
	return errors.Join(c.Send.Validate(), c.Receive.Validate())
}

// HealthCheckOverrides allows overriding default health check behavior for specific use cases.
type HealthCheckOverrides struct {
	Port uint32 `json:"port,omitempty" yaml:"port,omitempty"`
}

// Validate the fields within the HealthCheckOverrides structure.
func (h *HealthCheckOverrides) Validate() error {
	if h.Port < 1 || h.Port > 65535 {
		return ErrHealthCheckOverridesPortInvalid
	}
	return nil
}

// HealthCheckPayload defines the encoding of the payload bytes in the payload.
// +k8s:deepcopy-gen=true
type HealthCheckPayload struct {
	// Text payload in plain text.
	Text *string `json:"text,omitempty" yaml:"text,omitempty"`
	// Binary payload base64 encoded
	Binary []byte `json:"binary,omitempty" yaml:"binary,omitempty"`
}

// Size returns the number of bytes the payload decodes to.
func (p *HealthCheckPayload) Size() int {
	if p == nil {
		return 0
	}
	if len(p.Binary) > 0 {
		return len(p.Binary)
	}
	if p.Text != nil {
		return len(*p.Text)
	}
	return 0
}

// Validate the fields in the HealthCheckPayload.
func (p *HealthCheckPayload) Validate() error {
	var errs error
	matchCount := 0
	if p.Text != nil && *p.Text != "" {
		matchCount++
	}
	if len(p.Binary) > 0 {
		matchCount++
	}
	if matchCount != 1 {
		errs = errors.Join(errs, ErrHealthCheckPayloadInvalid)
	}
	return errs
}

// Backend connection timeout settings
// +k8s:deepcopy-gen=true
type Timeout struct {
	// Timeout settings for TCP.
	TCP *TCPTimeout `json:"tcp,omitempty" yaml:"tcp,omitempty"`

	// Timeout settings for HTTP.
	HTTP *HTTPTimeout `json:"http,omitempty" yaml:"tcp,omitempty"`
}

// +k8s:deepcopy-gen=true
type TCPTimeout struct {
	// The timeout for network connection establishment, including TCP and TLS handshakes.
	ConnectTimeout *metav1.Duration `json:"connectTimeout,omitempty" yaml:"connectTimeout,omitempty"`
}

// ClusterTimeout holds the Timeout members that translate to Envoy cluster (CDS) configuration.
// +k8s:deepcopy-gen=true
type ClusterTimeout struct {
	// Timeout settings for TCP.
	TCP *TCPTimeout `json:"tcp,omitempty" yaml:"tcp,omitempty"`

	// Timeout settings for HTTP.
	HTTP *ClusterHTTPTimeout `json:"http,omitempty" yaml:"http,omitempty"`
}

// AsTimeout widens t back to a Timeout, for the IR fields that hold the full type.
func (t *ClusterTimeout) AsTimeout() *Timeout {
	if t == nil {
		return nil
	}
	out := &Timeout{TCP: t.TCP.DeepCopy()}
	if t.HTTP != nil {
		out.HTTP = &HTTPTimeout{ClusterHTTPTimeout: *t.HTTP.DeepCopy()}
	}
	return out
}

// ClusterOnly returns the cluster-scoped subset of t, or nil. It is built from ClusterHTTPTimeout
// rather than by clearing the route-scoped members, so a member added to HTTPTimeout stays out of
// cluster configuration unless it is added to ClusterHTTPTimeout deliberately.
func (t *Timeout) ClusterOnly() *ClusterTimeout {
	if t == nil {
		return nil
	}
	out := &ClusterTimeout{TCP: t.TCP.DeepCopy()}
	if t.HTTP != nil {
		out.HTTP = t.HTTP.ClusterHTTPTimeout.DeepCopy()
	}
	return out
}

// ClusterHTTPTimeout holds the HTTPTimeout members that translate to Envoy cluster (CDS)
// configuration.
// +k8s:deepcopy-gen=true
type ClusterHTTPTimeout struct {
	// The idle timeout for an HTTP connection. Idle time is defined as a period in which there are no active requests in the connection.
	ConnectionIdleTimeout *metav1.Duration `json:"connectionIdleTimeout,omitempty" yaml:"connectionIdleTimeout,omitempty"`

	// The maximum duration of an HTTP connection.
	MaxConnectionDuration *metav1.Duration `json:"maxConnectionDuration,omitempty" yaml:"maxConnectionDuration,omitempty"`

	// The maximum duration of an HTTP stream.
	MaxStreamDuration *metav1.Duration `json:"maxStreamDuration,omitempty" yaml:"maxStreamDuration,omitempty"`
}

// +k8s:deepcopy-gen=true
type HTTPTimeout struct {
	// ClusterHTTPTimeout holds the members that translate to cluster (CDS) configuration. Inlined,
	// so serialization and promoted field access (e.g. to.MaxStreamDuration) are unchanged.
	ClusterHTTPTimeout `json:",inline" yaml:",inline"`

	// RequestTimeout is the time until which entire response is received from the upstream.
	RequestTimeout *metav1.Duration `json:"requestTimeout,omitempty" yaml:"requestTimeout,omitempty"`

	// The stream idle timeout defines the amount of time a stream can exist without any upstream or downstream activity.
	// If not specified, StreamIdleTimeout is inherited from the listener-level setting.
	StreamIdleTimeout *metav1.Duration `json:"streamIdleTimeout,omitempty" yaml:"streamIdleTimeout,omitempty"`
}

// Retry define the retry policy configuration.
// +k8s:deepcopy-gen=true
type Retry struct {
	// NumRetries is the number of retries to be attempted. Defaults to 2.
	NumRetries *uint32 `json:"numRetries,omitempty"`

	// NumAttemptsPerPriority defines the number of requests (initial attempt + retries)
	// that should be sent to the same priority before switching to a different one.
	// If not specified or set to 0, all requests are sent to the highest priority that is healthy.
	NumAttemptsPerPriority *int32 `json:"numAttemptsPerPriority,omitempty"`

	// RetryOn specifies the retry trigger condition.
	RetryOn *RetryOn `json:"retryOn,omitempty"`

	// PerRetry is the retry policy to be applied per retry attempt.
	PerRetry *PerRetryPolicy `json:"perRetry,omitempty"`
}

// RetryBudget defines the retry budget configuration.
// +k8s:deepcopy-gen=true
type RetryBudget struct {
	// Percent is the percentage of requests that can be retried within a given time window.
	Percent float64 `json:"percent"`
	// MinRetryConcurrency is the minimum number of requests that can be retried concurrently.
	MinRetryConcurrency uint32 `json:"minRetryConcurrency"`
}

type TriggerEnum egv1a1.TriggerEnum

const (
	Error5XX             = TriggerEnum(egv1a1.Error5XX)
	GatewayError         = TriggerEnum(egv1a1.GatewayError)
	Reset                = TriggerEnum(egv1a1.Reset)
	ResetBeforeRequest   = TriggerEnum(egv1a1.ResetBeforeRequest)
	ConnectFailure       = TriggerEnum(egv1a1.ConnectFailure)
	Retriable4XX         = TriggerEnum(egv1a1.Retriable4XX)
	RefusedStream        = TriggerEnum(egv1a1.RefusedStream)
	RetriableStatusCodes = TriggerEnum(egv1a1.RetriableStatusCodes)
	Cancelled            = TriggerEnum(egv1a1.Cancelled)
	DeadlineExceeded     = TriggerEnum(egv1a1.DeadlineExceeded)
	Internal             = TriggerEnum(egv1a1.Internal)
	ResourceExhausted    = TriggerEnum(egv1a1.ResourceExhausted)
	Unavailable          = TriggerEnum(egv1a1.Unavailable)
)

// RetryOn specifies the retry policy.
// +k8s:deepcopy-gen=true
type RetryOn struct {
	// Triggers specifies the retry trigger condition(Http/Grpc).
	Triggers []TriggerEnum `json:"triggers,omitempty"`

	// HttpStatusCodes specifies the http status codes to be retried.
	HTTPStatusCodes []HTTPStatus `json:"httpStatusCodes,omitempty"`
}

// +k8s:deepcopy-gen=true
type PerRetryPolicy struct {
	// Timeout is the timeout per retry attempt.
	Timeout *metav1.Duration `json:"timeout,omitempty"`
	// Backoff is the backoff policy to be applied per retry attempt.
	BackOff *BackOffPolicy `json:"backOff,omitempty"`
}

// +k8s:deepcopy-gen=true
type BackOffPolicy struct {
	// BaseInterval is the base interval between retries.
	BaseInterval *metav1.Duration `json:"baseInterval,omitempty"`
	// MaxInterval is the maximum interval between retries.
	MaxInterval *metav1.Duration `json:"maxInterval,omitempty"`
}

// TLSUpstreamConfig contains sni and ca file in []byte format.
// +k8s:deepcopy-gen=true
type TLSUpstreamConfig struct {
	SNI                         *string           `json:"sni,omitempty" yaml:"sni,omitempty"`
	AutoSNIFromEndpointHostname bool              `json:"autoSNIFromEndpointHostname,omitempty" yaml:"autoSNIFromEndpointHostname,omitempty"`
	UseSystemTrustStore         bool              `json:"useSystemTrustStore,omitempty" yaml:"useSystemTrustStore,omitempty"`
	CACertificate               *TLSCACertificate `json:"caCertificate,omitempty" yaml:"caCertificate,omitempty"`
	TLSConfig                   `json:",inline"`
	SubjectAltNames             []SubjectAltName `json:"subjectAltNames,omitempty" yaml:"subjectAltNames,omitempty"`
	InsecureSkipVerify          bool             `json:"insecureSkipVerify,omitempty" yaml:"insecureSkipVerify,omitempty"`
}

func (t *TLSUpstreamConfig) ToTLSConfig() (*tls.Config, error) {
	// nolint:gosec
	tlsConfig := &tls.Config{}
	// nolint:gosec
	tlsConfig.InsecureSkipVerify = t.InsecureSkipVerify
	if t.SNI != nil {
		tlsConfig.ServerName = *t.SNI
	}
	if t.MinVersion != nil {
		tlsConfig.MinVersion = t.MinVersion.Int()
	}
	if t.MaxVersion != nil {
		tlsConfig.MaxVersion = t.MaxVersion.Int()
	}
	if t.CACertificate != nil {
		caCertPool := x509.NewCertPool()
		caCertPool.AppendCertsFromPEM(t.CACertificate.Certificate)
		tlsConfig.RootCAs = caCertPool
	}
	for _, cert := range t.ClientCertificates {
		cert, err := tls.X509KeyPair(cert.Certificate, cert.PrivateKey)
		if err != nil {
			return nil, err
		}
		tlsConfig.Certificates = append(tlsConfig.Certificates, cert)
	}
	return tlsConfig, nil
}

// BackendConnection settings for upstream connections
// +k8s:deepcopy-gen=true
type BackendConnection struct {
	// BufferLimitBytes is the maximum number of bytes that can be buffered for a connection.
	BufferLimitBytes *uint32 `json:"bufferLimit,omitempty" yaml:"bufferLimit,omitempty"`
	// Preconnect configures preconnecting to upstream endpoints
	// +optional
	Preconnect *Preconnect `json:"preconnect,omitempty" yaml:"preconnect,omitempty"`
}

// Preconnect configures preconnecting to upstream endpoints
// +k8s:deepcopy-gen=true
type Preconnect struct {
	// PerEndpointPercent is the percent of connections to preconnect per upstream endpoint.
	PerEndpointPercent *uint32 `json:"perEndpointPercent,omitempty" yaml:"perEndpointPercent,omitempty"`
	// PredictivePercent is the percent of connections to preconnect across the entire cluster.
	PredictivePercent *uint32 `json:"predictivePercent,omitempty" yaml:"predictivePercent,omitempty"`
}

// ClientConnection settings for downstream connections
// +k8s:deepcopy-gen=true
type ClientConnection struct {
	// ConnectionLimit is the limit of number of connections
	ConnectionLimit *ConnectionLimit `json:"limit,omitempty" yaml:"limit,omitempty"`
	// BufferLimitBytes is the maximum number of bytes that can be buffered for a connection.
	BufferLimitBytes *uint32 `json:"bufferLimit,omitempty" yaml:"bufferLimit,omitempty"`
	// MaxAcceptPerSocketEvent is the maximum number of connections to accept from the kernel per socket event.
	MaxAcceptPerSocketEvent *uint32 `json:"maxAcceptPerSocketEvent,omitempty" yaml:"maxAcceptPerSocketEvent,omitempty"`
}

// ConnectionLimit contains settings for downstream connection limits
// +k8s:deepcopy-gen=true
type ConnectionLimit struct {
	// Value of the maximum concurrent connections limit.
	// When the limit is reached, incoming connections will be closed after the CloseDelay duration.
	Value *uint64 `json:"value,omitempty" yaml:"value,omitempty"`
	// CloseDelay defines the delay to use before closing connections that are rejected
	// once the limit value is reached.
	CloseDelay *metav1.Duration `json:"closeDelay,omitempty" yaml:"closeDelay,omitempty"`
	// MaxConnectionDuration is the maximum amount of time a connection can remain established
	// before being drained and/or closed.
	MaxConnectionDuration *metav1.Duration `json:"maxConnectionDuration,omitempty" yaml:"maxConnectionDuration,omitempty"`
	// MaxConnectionDurationJitter is the percentage (0-100) of MaxConnectionDuration added as random jitter.
	MaxConnectionDurationJitter *uint32 `json:"maxConnectionDurationJitter,omitempty" yaml:"maxConnectionDurationJitter,omitempty"`
	// MaxRequestsPerConnection defines the maximum number of requests allowed over a single connection.
	// If not specified, there is no limit. Setting this parameter to 1 will effectively disable keep alive.
	MaxRequestsPerConnection *uint32 `json:"maxRequestsPerConnection,omitempty" yaml:"maxRequestsPerConnection,omitempty"`
	// MaxStreamDuration is the maximum amount of time to keep alive an http stream. When the limit is reached
	// the stream will be reset independent of any other timeouts. If not specified, no value is set.
	MaxStreamDuration *metav1.Duration `json:"maxStreamDuration,omitempty" yaml:"maxStreamDuration,omitempty"`
}

type ExtProcBodyProcessingMode egv1a1.ExtProcBodyProcessingMode

const (
	// ExtProcBodyStreamed sets the streamed body processing mode
	ExtProcBodyStreamed = ExtProcBodyProcessingMode(egv1a1.StreamedExtProcBodyProcessingMode)
	// ExtProcBodyBuffered sets the buffered body processing mode
	ExtProcBodyBuffered = ExtProcBodyProcessingMode(egv1a1.BufferedExtProcBodyProcessingMode)
	// ExtProcBodyBufferedPartial sets the partial buffered body processing mode
	ExtProcBodyBufferedPartial = ExtProcBodyProcessingMode(egv1a1.BufferedPartialExtBodyHeaderProcessingMode)
	// ExtProcBodyFullDuplexStreamed sets the full duplex streamed processing mode
	ExtProcBodyFullDuplexStreamed = ExtProcBodyProcessingMode(egv1a1.FullDuplexStreamedExtBodyProcessingMode)
)

// ExtProc holds the information associated with the ExtProc extensions.
// +k8s:deepcopy-gen=true
type ExtProc struct {
	// Name is a unique name for an ExtProc configuration.
	// The xds translator only generates one ExtProc filter for each unique name.
	Name string `json:"name" yaml:"name"`

	// Destination defines the destination for the gRPC External Processing service.
	Destination RouteDestination `json:"destination" yaml:"destination"`

	// Traffic holds the features associated with traffic management
	Traffic *TrafficFeatures `json:"traffic,omitempty" yaml:"traffic,omitempty"`

	// Authority is the hostname:port of the HTTP External Processing service.
	Authority string `json:"authority" yaml:"authority"`

	// MessageTimeout is the timeout for a response to be returned from the external processor
	MessageTimeout *metav1.Duration `json:"messageTimeout,omitempty" yaml:"messageTimeout,omitempty"`

	// ShadowMode sets if envoy gateway should treat this external processor as "send and go".
	// Maps to Envoy's `observability_mode` on the ext_proc filter.
	ShadowMode *bool `json:"shadowMode,omitempty" yaml:"shadowMode,omitempty"`

	// FailOpen defines if requests or responses that cannot be processed due to connectivity to the
	// external processor are terminated or passed-through.
	FailOpen *bool `json:"failOpen,omitempty" yaml:"failOpen,omitempty"`

	// RequestHeaderProcessing Defines if request headers are processed
	RequestHeaderProcessing bool `json:"requestHeaderProcessing,omitempty" yaml:"requestHeaderProcessing,omitempty"`

	// RequestBodyProcessingMode Defines request body processing
	RequestBodyProcessingMode *ExtProcBodyProcessingMode `json:"requestBodyProcessingMode,omitempty" yaml:"requestBodyProcessingMode,omitempty"`

	// ResponseHeaderProcessingMode Defines if response headers are processed
	ResponseHeaderProcessing bool `json:"responseHeaderProcessing,omitempty" yaml:"responseHeaderProcessing,omitempty"`

	// ResponseBodyProcessingMode Defines response body processing
	ResponseBodyProcessingMode *ExtProcBodyProcessingMode `json:"responseBodyProcessingMode,omitempty" yaml:"responseBodyProcessingMode,omitempty"`

	// RequestAttributes defines which envoy attributes are provided as context to external processor
	// when processing requests
	RequestAttributes []string `json:"requestAttributes,omitempty" yaml:"requestAttributes,omitempty"`

	// ResponseAttributes defines which envoy attributes are provided as context to external processor
	// when processing responses
	ResponseAttributes []string `json:"responseAttributes,omitempty" yaml:"responseAttributes,omitempty"`

	// ForwardingMetadataNamespaces are metadata namespaces forwarded to external processor
	ForwardingMetadataNamespaces []string `json:"forwardingMetadataNamespaces,omitempty" yaml:"forwardingMetadataNamespaces,omitempty"`

	// ReceivingMetadataNamespaces are metadata namespaces updatable by external processor
	ReceivingMetadataNamespaces []string `json:"receivingMetadataNamespaces,omitempty" yaml:"receivingMetadataNamespaces,omitempty"`

	// AllowModeOverride allows the external processor to modify the processing mode.
	AllowModeOverride bool `json:"allowModeOverride,omitempty" yaml:"allowModeOverride,omitempty"`

	// Sets the HTTP status that is returned when the external processor returns an error
	// or cannot be reached. Defaults to 500 Internal Server Error.
	// +optional
	StatusOnError *int32 `json:"statusOnError,omitempty" yaml:"statusOnError,omitempty"`
}

// Lua holds the information associated with Lua extensions
// +k8s:deepcopy-gen=true
type Lua struct {
	// Name is a unique name for the LUa configuration.
	// The xds translator only generates one Lua filter for each unique name
	Name string
	// Code is the Lua source code
	Code *string
	// FilterContext is the filter context configuration for the Lua script.
	// This is a JSON object passed to the Lua script via request_handle:filterContext().
	FilterContext *apiextensionsv1.JSON
}

// Wasm holds the information associated with the Wasm extensions.
// +k8s:deepcopy-gen=true
type Wasm struct {
	// Name is a unique name for an Wasm configuration.
	// The xds translator only generates one Wasm filter for each unique name.
	Name string `json:"name"`

	// VMID overrides the VM ID to allow compatible extensions to share a VM.
	// If unset, Name is used to keep different Wasm entries in separate VMs.
	VMID string `json:"vmID,omitempty"`

	// RootID is a unique ID for a set of extensions in a VM which will share a
	// RootContext and Contexts if applicable (e.g., an Wasm HttpFilter and an Wasm AccessLog).
	// If left blank, all extensions with a blank root_id with the same vm_id will share Context(s).
	RootID *string `json:"rootID,omitempty"`

	// WasmName is used to identify the Wasm extension if multiple extensions are
	// handled by the same vm_id and root_id.
	// It's also used for logging/debugging.
	WasmName string `json:"wasmName"`

	// Config is the configuration for the Wasm extension.
	// This configuration will be passed as a JSON string to the Wasm extension.
	Config *apiextensionsv1.JSON `json:"config"`

	// FailOpen is a switch used to control the behavior when a fatal error occurs
	// during the initialization or the execution of the Wasm extension.
	FailOpen bool `json:"failOpen"`

	// Code is the HTTP Wasm code source when the module is served by the EG HTTP
	// server (HTTP/Image sources downloaded by the control plane).
	Code *HTTPWasmCode `json:"httpWasmCode,omitempty"`

	// Path is the absolute filesystem path to the Wasm module on the Envoy proxy
	// when policy code is omitted and name matches EnvoyProxy.spec.wasmModules.
	// Mutually exclusive with Code.
	Path string `json:"path,omitempty"`

	// HostKeys is a list of keys for environment variables from the host envoy process
	// that should be passed into the Wasm VM.
	HostKeys []string `json:"hostKeys,omitempty"`
}

// HTTPWasmCode holds the information associated with the HTTP Wasm code source.
// +k8s:deepcopy-gen=true
type HTTPWasmCode struct {
	// ServingURL is the URL of the Wasm code served by the local EG HTTP server.
	ServingURL string `json:"servingURL"`

	// SHA256 checksum that will be used by the Envoy to verify the Wasm code.
	// It's different from the digest of the OCI image.
	SHA256 string `json:"sha256"`

	// OriginalURL is the original downloading URL of the Wasm code.
	// Note: This field is just used for testing. It's not used to generate the Envoy configuration.
	OriginalURL string `json:"originalDownloadingURL"`
}

// DynamicModule holds the information associated with a dynamic module HTTP filter.
// +k8s:deepcopy-gen=true
type DynamicModule struct {
	// Name is a unique name for this dynamic module filter configuration.
	// The xds translator generates one filter for each unique name.
	Name string `json:"name"`

	// Path is the absolute filesystem path to the dynamic module shared library.
	Path string `json:"path,omitempty"`

	// Remote is the remote source of the dynamic module shared library.
	Remote *RemoteDynamicModuleSource `json:"remote,omitempty"`

	// FilterName identifies the filter implementation within the module.
	FilterName string `json:"filterName,omitempty"`

	// Config is the JSON configuration for the filter.
	Config *apiextensionsv1.JSON `json:"config,omitempty"`

	// DoNotClose prevents the module from being unloaded.
	DoNotClose bool `json:"doNotClose"`

	// LoadGlobally loads with RTLD_GLOBAL flag.
	LoadGlobally bool `json:"loadGlobally"`

	// TerminalFilter indicates the module handles requests without upstream.
	TerminalFilter bool `json:"terminalFilter"`
}

// RemoteDynamicModuleSource holds the remote source information for a dynamic module.
// +k8s:deepcopy-gen=true
type RemoteDynamicModuleSource struct {
	// URL is the HTTP(S) URL of the dynamic module shared library.
	URL string `json:"url"`

	// SHA256 is the checksum used by Envoy to verify the downloaded module.
	SHA256 string `json:"sha256"`
}

// DestinationFilters contains HTTP filters that will be used with the DestinationSetting.
// +k8s:deepcopy-gen=true
type DestinationFilters struct {
	// AddRequestHeaders defines header/value sets to be added to the headers of requests.
	AddRequestHeaders []AddHeader `json:"addRequestHeaders,omitempty" yaml:"addRequestHeaders,omitempty"`
	// RemoveRequestHeaders defines a list of headers to be removed from requests.
	RemoveRequestHeaders []string `json:"removeRequestHeaders,omitempty" yaml:"removeRequestHeaders,omitempty"`
	// AddResponseHeaders defines header/value sets to be added to the headers of response.
	AddResponseHeaders []AddHeader `json:"addResponseHeaders,omitempty" yaml:"addResponseHeaders,omitempty"`
	// RemoveResponseHeaders defines a list of headers to be removed from response.
	RemoveResponseHeaders []string `json:"removeResponseHeaders,omitempty" yaml:"removeResponseHeaders,omitempty"`
	// CredentialInjection defines the credential injection configuration.
	CredentialInjection *CredentialInjection `json:"credentialInjection,omitempty" yaml:"credentialInjection,omitempty"`
	// URLRewrite defines the URL rewrite configuration for the backend.
	URLRewrite *URLRewrite `json:"urlRewrite,omitempty" yaml:"urlRewrite,omitempty"`
}

// ResourceMetadata is metadata from the provider resource that is translated to an envoy resource
// +k8s:deepcopy-gen=true
type ResourceMetadata struct {
	// Kind is the kind of the resource
	Kind string `json:"kind,omitempty" yaml:"kind,omitempty"`
	// Name is the name of the resource
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Namespace is the namespace of the resource
	Namespace string `json:"namespace,omitempty" yaml:"namespace,omitempty"`
	// Annotations are the annotations of the resource
	Annotations []MapEntry `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	// SectionName is the name of a section of a resource
	SectionName string `json:"sectionName,omitempty" yaml:"sectionName,omitempty"`

	// Policies is the information of the xPolicy resource associated with this resource
	// If merged with parent policy, users need to check the status to find more details.
	Policies []*PolicyMetadata `json:"policies,omitempty" yaml:"policies,omitempty"`
}

type PolicyMetadata struct {
	// Kind is the kind of the policy
	Kind string `json:"kind,omitempty" yaml:"kind,omitempty"`
	// Name is the name of the policy
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Namespace is the namespace of the policy
	Namespace string `json:"namespace,omitempty" yaml:"namespace,omitempty"`
}

// RequestBuffer holds the information for the Buffer filter
// +k8s:deepcopy-gen=true
type RequestBuffer struct {
	// Limit defines the maximum buffer size for requests
	Limit resource.Quantity `json:"limit" yaml:"limit"`
}

// PreferLocalZone configures zone-aware routing to prefer sending traffic to the local locality zone.
// +k8s:deepcopy-gen=true
type PreferLocalZone struct {
	// ForceLocalZone defines override configuration for forcing all traffic to stay within the local zone instead of the default behavior
	// which maintains equal distribution among upstream endpoints while sending as much traffic as possible locally.
	Force *ForceLocalZone `json:"force,omitempty" yaml:"force,omitempty"`
	// MinEndpointsThreshold is the minimum number of total upstream endpoints across all zones required to enable zone-aware routing.
	MinEndpointsThreshold *uint64 `json:"minEndpointsThreshold,omitempty" yaml:"minEndpointsThreshold,omitempty"`
	// Configures percentage of requests that will be considered for zone aware routing if zone aware routing is configured. If not specified, the default is 100%.
	PercentageEnabled *uint32 `json:"percentageEnabled,omitempty" yaml:"percentageEnabled,omitempty"`
	// FailTrafficOnPanic rejects traffic instead of routing to all endpoints when the cluster is in panic mode.
	FailTrafficOnPanic *bool `json:"failTrafficOnPanic,omitempty" yaml:"failTrafficOnPanic,omitempty"`
}

// ForceLocalZone defines override configuration for forcing all traffic to stay within the local zone instead of the default behavior
// which maintains equal distribution among upstream endpoints while sending as much traffic as possible locally.
// +k8s:deepcopy-gen=true
type ForceLocalZone struct {
	// MinEndpointsInZoneThreshold is the minimum number of upstream endpoints in the local zone required to honor the forceLocalZone
	// override. This is useful for protecting zones with fewer endpoints.
	MinEndpointsInZoneThreshold *uint32 `json:"minEndpointsInZoneThreshold,omitempty" yaml:"minEndpointsInZoneThreshold,omitempty"`
}

// WeightedZoneConfig defines the weight for a specific locality zone.
// +k8s:deepcopy-gen=true
type WeightedZoneConfig struct {
	// Zone is the locality zone name.
	Zone string `json:"zone" yaml:"zone"`
	// Weight is the proportional traffic weight for this zone.
	Weight uint32 `json:"weight" yaml:"weight"`
}

// EndpointOverride defines the configuration for endpoint override.
// +k8s:deepcopy-gen=true
type EndpointOverride struct {
	// ExtractFrom defines the sources to extract endpoint override information from.
	ExtractFrom []EndpointOverrideExtractFrom `json:"extractFrom" yaml:"extractFrom"`
}

// EndpointOverrideExtractFrom defines a source to extract endpoint override information from.
// +k8s:deepcopy-gen=true
type EndpointOverrideExtractFrom struct {
	// Header defines the header to get the override endpoint addresses.
	Header *string `json:"header,omitempty" yaml:"header,omitempty"`
}

// GRPCJSONTranscoder holds the gRPC-JSON transcoder configuration of a route.
// +k8s:deepcopy-gen=true
type GRPCJSONTranscoder struct {
	// Name is the name of the transcoder filter.
	Name string `json:"name" yaml:"name"`
	// ProtoDescriptorBin is the binary FileDescriptorSet of the gRPC services.
	ProtoDescriptorBin []byte `json:"protoDescriptorBin" yaml:"protoDescriptorBin"`
	// Services are the full names of the gRPC services to transcode.
	Services                     []string                 `json:"services" yaml:"services"`
	PrintOptions                 *egv1a1.JSONPrintOptions `json:"printOptions,omitempty" yaml:"printOptions,omitempty"`
	IgnoreUnknownQueryParameters *bool                    `json:"ignoreUnknownQueryParameters,omitempty" yaml:"ignoreUnknownQueryParameters,omitempty"`
	ConvertGRPCStatus            *bool                    `json:"convertGRPCStatus,omitempty" yaml:"convertGRPCStatus,omitempty"`
	MaxRequestBodyBytes          *uint32                  `json:"maxRequestBodyBytes,omitempty" yaml:"maxRequestBodyBytes,omitempty"`
	MaxResponseBodyBytes         *uint32                  `json:"maxResponseBodyBytes,omitempty" yaml:"maxResponseBodyBytes,omitempty"`
}

// LoadBalancerType defines the type of load balancer for IR.
type LoadBalancerType string

const (
	// LeastRequestLoadBalancer is the least request load balancer type.
	LeastRequestLoadBalancer LoadBalancerType = "LeastRequest"
	// RoundRobinLoadBalancer is the round robin load balancer type.
	RoundRobinLoadBalancer LoadBalancerType = "RoundRobin"
	// RandomLoadBalancer is the random load balancer type.
	RandomLoadBalancer LoadBalancerType = "Random"
	// ConsistentHashLoadBalancer is the consistent hash load balancer type.
	ConsistentHashLoadBalancer LoadBalancerType = "ConsistentHash"
	// BackendUtilizationLoadBalancer is the backend utilization load balancer type.
	BackendUtilizationLoadBalancer LoadBalancerType = "BackendUtilization"
)
