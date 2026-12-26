// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	xdscorev3 "github.com/cncf/xds/go/xds/core/v3"
	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	mutation_rulesv3 "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	commondnsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/clusters/common/dns/v3"
	dnsclusterv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/clusters/dns/v3"
	dfpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/clusters/dynamic_forward_proxy/v3"
	commondfpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/common/dynamic_forward_proxy/v3"
	mutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_mutation/v3"
	codecv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/upstream_codec/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	hcfilev3 "github.com/envoyproxy/go-control-plane/envoy/extensions/health_check/event_sinks/file/v3"
	udphcv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/health_checkers/udp/v3"
	preservecasev3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/header_formatters/preserve_case/v3"
	cswrrv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/client_side_weighted_round_robin/v3"
	cluster_providedv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/cluster_provided/v3"
	commonv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/common/v3"
	least_requestv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/least_request/v3"
	maglevv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/maglev/v3"
	override_hostv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/override_host/v3"
	randomv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/random/v3"
	round_robinv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/round_robin/v3"
	wrr_localityv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/load_balancing_policies/wrr_locality/v3"
	proxyprotocolv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/proxy_protocol/v3"
	quicv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/quic/v3"
	rawbufferv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/raw_buffer/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	httpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/upstreams/http/v3"
	envoymatcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	xdstype "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	"github.com/golang/protobuf/ptypes/wrappers"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	extensionTypes "github.com/envoyproxy/gateway/internal/extension/types"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/utils"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

const (
	extensionOptionsKey = "envoy.extensions.upstreams.http.v3.HttpProtocolOptions"
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto#envoy-v3-api-field-config-cluster-v3-cluster-per-connection-buffer-limit-bytes
	tcpClusterPerConnectionBufferLimitBytes = 32768
	tcpClusterPerConnectTimeout             = 10 * time.Second
	dfpClusterTypeName                      = "envoy.clusters.dynamic_forward_proxy"
	dfpDNSCacheName                         = "envoy-gateway-dfp-cache"
	// dnsClusterTypeName is the registered name of Envoy's DNS cluster extension factory
	// (envoy.extensions.clusters.dns.v3.DnsCluster). Note the singular "cluster": this is the
	// factory name set in Envoy's ConfigurableClusterFactoryBase ctor, not the plural extension key.
	dnsClusterTypeName = "envoy.cluster.dns"
)

type xdsClusterArgs struct {
	name              string
	settings          []*ir.DestinationSetting
	tSocket           *corev3.TransportSocket
	endpointType      EndpointType
	loadBalancer      *ir.LoadBalancer
	proxyProtocol     *ir.ProxyProtocol
	circuitBreaker    *ir.CircuitBreaker
	healthCheck       *ir.HealthCheck
	routeHostname     string
	http1Settings     *ir.HTTP1Settings
	http2Settings     *ir.HTTP2Settings
	http3Settings     *ir.BackendHTTP3Settings
	timeout           *ir.ClusterTimeout
	tcpkeepalive      *ir.TCPKeepalive
	metrics           *ir.Metrics
	backendConnection *ir.BackendConnection
	dns               *ir.DNS
	admissionControl  *ir.AdmissionControl
	useClientProtocol bool
	ipFamily          *egv1a1.IPFamily
	metadata          *ir.ResourceMetadata
	statName          *string
	unstructuredRefs  []*unstructured.Unstructured
	extensionMgr      *extensionTypes.Manager
	logger            logging.Logger
	healthCheckLog    *ir.ProxyHealthCheckLog
	isRoute           bool
	// caIndex resolves name-only TLSCACertificate references in settings against the
	// current xdsIR's CACertificates registry. Nil when the settings carry their bytes.
	caIndex           caCertificateIndex
	filterDFPTargets  bool
	filterDFPInternal bool
}

type EndpointType int

const (
	EndpointTypeDNS EndpointType = iota
	EndpointTypeStatic
	EndpointTypeDynamicResolver
	EndpointTypeNone
)

var (
	// we need a dummy transport socket to pass the validation,
	// it's a no-op since transportSocketMatches takes effect
	dummyTLSContext = &tlsv3.UpstreamTlsContext{
		CommonTlsContext: &tlsv3.CommonTlsContext{
			TlsCertificateSdsSecretConfigs: nil,
			ValidationContextType:          nil,
		},
	}
	dummyAny, _          = proto.ToAnyWithValidation(dummyTLSContext)
	dummyTransportSocket = &corev3.TransportSocket{
		Name: "dummy.transport_socket",
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: dummyAny,
		},
	}
)

func buildEndpointType(settings []*ir.DestinationSetting) EndpointType {
	// Get endpoint address type for xds cluster by returning the first DestinationSetting's AddressType,
	// since there's no Mixed AddressType among all the DestinationSettings.
	if settings == nil {
		return EndpointTypeStatic
	}

	if settings[0].IsCustomBackend {
		return EndpointTypeNone
	}

	if settings[0].IsDynamicResolver {
		return EndpointTypeDynamicResolver
	}

	addrType := settings[0].AddressType

	if addrType != nil && *addrType == ir.FQDN {
		return EndpointTypeDNS
	}

	return EndpointTypeStatic
}

func computeDNSLookupFamily(ipFamily *egv1a1.IPFamily, dns *ir.DNS) clusterv3.Cluster_DnsLookupFamily {
	dnsLookupFamily := clusterv3.Cluster_V4_PREFERRED
	customDNSPolicy := dns != nil && dns.LookupFamily != nil
	// apply DNS lookup family if custom DNS traffic policy is set
	if customDNSPolicy {
		switch *dns.LookupFamily {
		case egv1a1.IPv4DNSLookupFamily:
			dnsLookupFamily = clusterv3.Cluster_V4_ONLY
		case egv1a1.IPv6DNSLookupFamily:
			dnsLookupFamily = clusterv3.Cluster_V6_ONLY
		case egv1a1.IPv6PreferredDNSLookupFamily:
			dnsLookupFamily = clusterv3.Cluster_AUTO
		case egv1a1.IPv4AndIPv6DNSLookupFamily:
			dnsLookupFamily = clusterv3.Cluster_ALL
		}
	}

	// Ensure to override if a specific IP family is set.
	if ipFamily != nil {
		switch *ipFamily {
		case egv1a1.IPv4:
			dnsLookupFamily = clusterv3.Cluster_V4_ONLY
		case egv1a1.IPv6:
			dnsLookupFamily = clusterv3.Cluster_V6_ONLY
		case egv1a1.DualStack:
			// if a custom DNS policy is set, prefer the custom policy as its more specific.
			if !customDNSPolicy {
				dnsLookupFamily = clusterv3.Cluster_ALL
			}
		}
	}

	return dnsLookupFamily
}

// toCommonDNSLookupFamily maps the deprecated config.cluster.v3.Cluster_DnsLookupFamily enum to its
// equivalent in extensions.clusters.common.dns.v3, used by the envoy.cluster.dns extension. The two
// enums are NOT integer-compatible: the common enum has an extra UNSPECIFIED=0 value, so it is offset
// by one. Mapping is done by name; any unknown value defaults to AUTO (the DnsCluster default).
func toCommonDNSLookupFamily(f clusterv3.Cluster_DnsLookupFamily) commondnsv3.DnsLookupFamily {
	switch f {
	case clusterv3.Cluster_V4_ONLY:
		return commondnsv3.DnsLookupFamily_V4_ONLY
	case clusterv3.Cluster_V6_ONLY:
		return commondnsv3.DnsLookupFamily_V6_ONLY
	case clusterv3.Cluster_V4_PREFERRED:
		return commondnsv3.DnsLookupFamily_V4_PREFERRED
	case clusterv3.Cluster_ALL:
		return commondnsv3.DnsLookupFamily_ALL
	default:
		return commondnsv3.DnsLookupFamily_AUTO
	}
}

func dfpCacheName(ipFamily *egv1a1.IPFamily, dns *ir.DNS) string {
	refresh := 30 * time.Second
	if dns != nil && dns.DNSRefreshRate != nil && dns.DNSRefreshRate.Duration > 0 {
		refresh = dns.DNSRefreshRate.Duration
	}

	dnsLookupFamily := computeDNSLookupFamily(ipFamily, dns)
	base := fmt.Sprintf("%s-%s-%dms", dfpDNSCacheName, strings.ToLower(dnsLookupFamily.String()), refresh/time.Millisecond)
	suffix := "default"
	if dns != nil && dns.Name != "" {
		suffix = dns.Name
	}
	// Hash to keep names short and avoid collisions when new DNS settings are added.
	return fmt.Sprintf("%s-%s", base, suffix)
}

func buildDFPDNSCacheConfig(
	name string,
	dns *ir.DNS,
	dnsLookupFamily clusterv3.Cluster_DnsLookupFamily,
	filterTargets bool,
	filterInternal bool,
) *commondfpv3.DnsCacheConfig {
	dnsCacheConfig := &commondfpv3.DnsCacheConfig{
		Name:            name,
		DnsLookupFamily: dnsLookupFamily,
		DnsRefreshRate:  durationpb.New(30 * time.Second),
	}

	if dns != nil && dns.DNSRefreshRate != nil && dns.DNSRefreshRate.Duration > 0 {
		dnsCacheConfig.DnsRefreshRate = durationpb.New(dns.DNSRefreshRate.Duration)
	}

	if filterTargets || filterInternal {
		dnsCacheConfig.ResolvedAddressFilter = buildTargetAddressFilter(filterTargets, filterInternal)
	}

	return dnsCacheConfig
}

// targetBlockedCIDRs is the denylist for DynamicResolverProtection: loopback, unspecified,
// link-local, and cloud IMDS. IPv4-mapped forms are included for dual-stack clusters.
// IPv4 link-local (169.254.0.0/16) covers AWS/GCP/Azure/ECS IMDS (169.254.169.254, 169.254.170.2).
// Alibaba Cloud IPv4 IMDS (100.100.100.200) sits outside link-local and is listed individually.
// IPv6 IMDS endpoints outside fe80::/10 are also listed individually.
var targetBlockedCIDRs = []struct {
	prefix string
	len    uint32
}{
	{"0.0.0.0", 32},             // IPv4 unspecified
	{"::", 128},                 // IPv6 unspecified
	{"127.0.0.0", 8},            // IPv4 loopback
	{"::1", 128},                // IPv6 loopback
	{"::ffff:127.0.0.0", 104},   // IPv4-mapped loopback
	{"169.254.0.0", 16},         // IPv4 link-local (AWS/GCP/Azure/ECS IMDS)
	{"::ffff:169.254.0.0", 112}, // IPv4-mapped link-local
	{"fe80::", 10},              // IPv6 link-local
	{"100.100.100.200", 32},     // Alibaba Cloud IPv4 IMDS
	{"fd00:ec2::254", 128},      // AWS IPv6 IMDS
	{"fd20:ce::254", 128},       // GCP IPv6 metadata server
	{"fd00:baba::254", 128},     // Alibaba Cloud IPv6 metadata server
}

// internalBlockedCIDRs is the denylist for DynamicResolverInternalProtection: RFC1918, ULA, CGNAT.
var internalBlockedCIDRs = []struct {
	prefix string
	len    uint32
}{
	{"10.0.0.0", 8},     // RFC1918
	{"172.16.0.0", 12},  // RFC1918
	{"192.168.0.0", 16}, // RFC1918
	{"fc00::", 7},       // IPv6 ULA
	{"100.64.0.0", 10},  // CGNAT / shared address space (RFC6598)
}

func buildTargetAddressFilter(filterTargets, filterInternal bool) *envoymatcherv3.AddressMatcher {
	var cidrs []struct {
		prefix string
		len    uint32
	}
	if filterTargets {
		cidrs = append(cidrs, targetBlockedCIDRs...)
	}
	if filterInternal {
		cidrs = append(cidrs, internalBlockedCIDRs...)
	}
	ranges := make([]*xdscorev3.CidrRange, 0, len(cidrs))
	for _, c := range cidrs {
		ranges = append(ranges, &xdscorev3.CidrRange{
			AddressPrefix: c.prefix,
			PrefixLen:     &wrappers.UInt32Value{Value: c.len},
		})
	}
	return &envoymatcherv3.AddressMatcher{Ranges: ranges}
}

type buildClusterResult struct {
	cluster *clusterv3.Cluster
	secrets []*tlsv3.Secret // Secrets used in the cluster filters, we may need to add other types of resources in the future.
}

func buildXdsCluster(args *xdsClusterArgs) (*buildClusterResult, error) {
	dnsLookupFamily := computeDNSLookupFamily(args.ipFamily, args.dns)

	cluster := &clusterv3.Cluster{
		Name:                          args.name,
		DnsLookupFamily:               dnsLookupFamily,
		CommonLbConfig:                &clusterv3.Cluster_CommonLbConfig{},
		PerConnectionBufferLimitBytes: buildBackandConnectionBufferLimitBytes(args.backendConnection),
		PreconnectPolicy:              buildBackendConnectionPreconnectPolicy(args.backendConnection),
		Metadata:                      buildXdsMetadata(args.metadata),
		// Dont wait for a health check to determine health and remove these endpoints
		// if the endpoint has been removed via EDS by the control plane or removed from DNS query results
		IgnoreHealthOnHostRemoval: true,
	}

	if args.statName != nil {
		cluster.AltStatName = *args.statName
	}

	// 50% is the Envoy default value for panic threshold. No need to explicitly set it in this case.
	if args.healthCheck != nil && args.healthCheck.PanicThreshold != nil && *args.healthCheck.PanicThreshold != 50 {
		cluster.CommonLbConfig.HealthyPanicThreshold = &xdstype.Percent{
			Value: float64(*args.healthCheck.PanicThreshold),
		}
	}

	cluster.ConnectTimeout = buildConnectTimeout(args.timeout)

	// Initialize TrackClusterStats if any metrics are enabled
	if args.metrics != nil && (args.metrics.EnablePerEndpointStats || args.metrics.EnableRequestResponseSizesStats) {
		cluster.TrackClusterStats = &clusterv3.TrackClusterStats{}

		// Set per endpoint stats if enabled
		if args.metrics.EnablePerEndpointStats {
			cluster.TrackClusterStats.PerEndpointStats = args.metrics.EnablePerEndpointStats
		}

		// Set request response sizes stats if enabled
		if args.metrics.EnableRequestResponseSizesStats {
			cluster.TrackClusterStats.RequestResponseSizes = args.metrics.EnableRequestResponseSizesStats
		}
	}

	// scan through settings to determine cluster-level configuration options, as some of them
	// influence transport socket specific settings
	requiresAutoHTTPConfig := len(args.settings) > 0
	requiresHTTP2Options := false
	forceHTTP1UpstreamProtocol := false
	hasLiteralSNI := false
	hasAutoSNIFromEndpointHostname := false
	for _, ds := range args.settings {
		if ds.Protocol == ir.GRPC ||
			ds.Protocol == ir.HTTP2 {
			requiresHTTP2Options = true
		}
		if ds.ForceHTTP1Upstream {
			forceHTTP1UpstreamProtocol = true
		}

		if ds.Protocol == ir.TCP {
			requiresAutoHTTPConfig = false
		}

		// auto HTTP config is required if all the destinations use HTTPS-based protocol
		requiresAutoHTTPConfig = requiresAutoHTTPConfig && (ds.TLS != nil)
		if ds.TLS != nil {
			// it's safe to set autoSNI on cluster level only if all endpoints do not set literal SNIs.
			// Otherwise, autoSNI will override transport-socket level SNI.
			// See here: https://www.envoyproxy.io/docs/envoy/latest/start/quick-start/securing#connect-to-an-endpoint-with-sni
			if ds.TLS.SNI != nil {
				hasLiteralSNI = true
			} else if ds.TLS.AutoSNIFromEndpointHostname {
				hasAutoSNIFromEndpointHostname = true
			}
		}
	}
	// only enable auto sni if TLS is configured
	requiresAutoSNI := !hasLiteralSNI && requiresAutoHTTPConfig && !hasAutoSNIFromEndpointHostname

	// Set Proxy Protocol
	proxyProtocolEnabled := args.proxyProtocol != nil

	if proxyProtocolEnabled {
		cluster.TransportSocket = buildProxyProtocolSocket(args.proxyProtocol, args.tSocket, requiresAutoHTTPConfig)
	} else if args.tSocket != nil {
		cluster.TransportSocket = args.tSocket
	}

	for i, ds := range args.settings {
		if ds.TLS != nil {
			socket, err := buildXdsUpstreamTLSSocketWthCert(ds.TLS, requiresAutoSNI, args.endpointType)
			if err != nil {
				// TODO: Log something here
				return nil, err
			}
			if proxyProtocolEnabled {
				socket = buildProxyProtocolSocket(args.proxyProtocol, socket, requiresAutoHTTPConfig)
			}
			matchName := fmt.Sprintf("%s/tls/%d", args.name, i)

			// Dynamic resolver clusters have no endpoints, so we need to set the transport socket directly.
			if args.endpointType == EndpointTypeDynamicResolver {
				cluster.TransportSocket = socket
			} else {
				cluster.TransportSocketMatches = append(cluster.TransportSocketMatches, &clusterv3.Cluster_TransportSocketMatch{
					Name: matchName,
					Match: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"name": structpb.NewStringValue(matchName),
						},
					},
					TransportSocket: socket,
				})
			}
		}
	}

	// TransportSocket is required for auto HTTP config
	if requiresAutoHTTPConfig && cluster.TransportSocket == nil && !proxyProtocolEnabled {
		// we need a dummy transport socket to pass the validation
		cluster.TransportSocket = dummyTransportSocket
	}

	// The gatewayapi translator only leaves HTTP3 on routes and clusters whose backends can
	// use it, see ir.HTTP3Incompatibilities.
	requiresHTTP3 := args.http3Settings != nil

	// When HTTP/3 is on, every transport socket is wrapped in QuicUpstreamTransport, which
	// supports both QUIC and plain TLS over TCP. Envoy checks the cluster-level socket, so a
	// cluster whose TLS lives in the matches gets the dummy one wrapped.
	if requiresHTTP3 {
		if cluster.TransportSocket == nil {
			cluster.TransportSocket = dummyTransportSocket
		}
		quicSocket, err := buildQuicUpstreamTransportSocket(cluster.TransportSocket)
		if err != nil {
			return nil, err
		}
		cluster.TransportSocket = quicSocket
		for _, match := range cluster.TransportSocketMatches {
			if match.TransportSocket, err = buildQuicUpstreamTransportSocket(match.TransportSocket); err != nil {
				return nil, err
			}
		}
	}

	requiresHTTP1Options := args.http1Settings != nil

	// build common, HTTP/1, HTTP/2 and HTTP/3 protocol options for cluster
	epo, secrets, err := buildTypedExtensionProtocolOptions(args, requiresAutoHTTPConfig, requiresHTTP2Options,
		requiresHTTP1Options, requiresAutoSNI, forceHTTP1UpstreamProtocol, requiresHTTP3)
	if err != nil {
		return nil, err
	}
	if epo != nil {
		cluster.TypedExtensionProtocolOptions = epo
	}

	localityLbConfig := buildLocalityLbConfig(args)

	// Set Load Balancer policy
	//nolint:gocritic
	// Use traditional load balancer policies
	switch {
	case args.loadBalancer != nil && args.loadBalancer.EndpointOverride != nil:
		// For EndpointOverride, we use LoadBalancingPolicy with HostOverride
		// and the configured load balancer type as fallback policy
		endpointOverridePolicy, err := buildEndpointOverrideLoadBalancingPolicy(args.loadBalancer)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = endpointOverridePolicy
		// Clear CommonLbConfig fields that conflict with LoadBalancingPolicy
		// This is required because Envoy doesn't allow both LoadBalancingPolicy and
		// CommonLbConfig partial fields to be set simultaneously
		if cluster.CommonLbConfig != nil {
			cluster.CommonLbConfig.LocalityConfigSpecifier = nil
		}
	case args.loadBalancer == nil:
		leastRequest := &least_requestv3.LeastRequest{
			LocalityLbConfig: localityLbConfig,
		}
		typedLeastRequest, err := proto.ToAnyWithValidation(leastRequest)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
				TypedExtensionConfig: &corev3.TypedExtensionConfig{
					Name:        "envoy.load_balancing_policies.least_request",
					TypedConfig: typedLeastRequest,
				},
			}},
		}
	case args.loadBalancer.LeastRequest != nil:
		leastRequest := &least_requestv3.LeastRequest{
			LocalityLbConfig: localityLbConfig,
		}
		if args.loadBalancer.LeastRequest.SlowStart != nil && args.loadBalancer.LeastRequest.SlowStart.Window != nil {
			leastRequest.SlowStartConfig = &commonv3.SlowStartConfig{
				SlowStartWindow: durationpb.New(args.loadBalancer.LeastRequest.SlowStart.Window.Duration),
			}
		}
		typedLeastRequest, err := proto.ToAnyWithValidation(leastRequest)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
				TypedExtensionConfig: &corev3.TypedExtensionConfig{
					Name:        "envoy.load_balancing_policies.least_request",
					TypedConfig: typedLeastRequest,
				},
			}},
		}
	case args.loadBalancer.RoundRobin != nil:
		roundRobin := &round_robinv3.RoundRobin{
			LocalityLbConfig: localityLbConfig,
		}
		if args.loadBalancer.RoundRobin.SlowStart != nil && args.loadBalancer.RoundRobin.SlowStart.Window != nil {
			roundRobin.SlowStartConfig = &commonv3.SlowStartConfig{
				SlowStartWindow: durationpb.New(args.loadBalancer.RoundRobin.SlowStart.Window.Duration),
			}
		}
		typedRoundRobin, err := proto.ToAnyWithValidation(roundRobin)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
				TypedExtensionConfig: &corev3.TypedExtensionConfig{
					Name:        "envoy.load_balancing_policies.round_robin",
					TypedConfig: typedRoundRobin,
				},
			}},
		}
	case args.loadBalancer.Random != nil:
		random := &randomv3.Random{
			LocalityLbConfig: localityLbConfig,
		}
		typeRandom, err := proto.ToAnyWithValidation(random)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
				TypedExtensionConfig: &corev3.TypedExtensionConfig{
					Name:        "envoy.load_balancing_policies.random",
					TypedConfig: typeRandom,
				},
			}},
		}
	case args.loadBalancer.ConsistentHash != nil:
		consistentHash := &maglevv3.Maglev{}
		if args.loadBalancer.ConsistentHash.TableSize != nil {
			consistentHash.TableSize = wrapperspb.UInt64(*args.loadBalancer.ConsistentHash.TableSize)
		}
		// Enable locality weighted load balancing for Maglev when weighted zones are configured
		if len(args.loadBalancer.WeightedZones) > 0 {
			consistentHash.LocalityWeightedLbConfig = &commonv3.LocalityLbConfig_LocalityWeightedLbConfig{}
		}
		typedConsistentHash, err := proto.ToAnyWithValidation(consistentHash)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
				TypedExtensionConfig: &corev3.TypedExtensionConfig{
					Name:        "envoy.load_balancing_policies.maglev",
					TypedConfig: typedConsistentHash,
				},
			}},
		}
	case args.loadBalancer.BackendUtilization != nil:
		backendUtilizationPolicy, err := buildBackendUtilizationLoadBalancingPolicy(args.loadBalancer)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = backendUtilizationPolicy
	}

	if args.healthCheck != nil && args.healthCheck.Active != nil &&
		// The UDP checker only applies to UDP clusters, and UDP clusters only take the UDP checker.
		// The policy translator already filters route health checks this way; this also covers
		// health checks from other sources, such as policy backend settings.
		(args.healthCheck.Active.UDP != nil) == isUDPCluster(args.settings) {
		var err error
		upstreamHTTP2 := requiresHTTP2Options && !forceHTTP1UpstreamProtocol
		upstreamNegotiated := requiresAutoHTTPConfig && !requiresHTTP2Options &&
			!requiresHTTP1Options && !forceHTTP1UpstreamProtocol && !args.useClientProtocol
		cluster.HealthChecks, err = buildXdsHealthCheck(args.healthCheck.Active, args.routeHostname, args.healthCheckLog,
			args.settings, upstreamHTTP2, upstreamNegotiated)
		if err != nil {
			return nil, err
		}
	}

	if args.healthCheck != nil && args.healthCheck.Passive != nil {
		cluster.OutlierDetection = buildXdsOutlierDetection(args.healthCheck.Passive)
	}

	cluster.CircuitBreakers = buildXdsClusterCircuitBreaker(args.circuitBreaker, args.metrics)

	if args.tcpkeepalive != nil {
		cluster.UpstreamConnectionOptions = buildXdsClusterUpstreamOptions(args.tcpkeepalive)
	}

	switch args.endpointType {
	case EndpointTypeDynamicResolver:
		cacheName := dfpCacheName(args.ipFamily, args.dns)
		dnsCacheConfig := buildDFPDNSCacheConfig(cacheName, args.dns, dnsLookupFamily, args.filterDFPTargets, args.filterDFPInternal)

		dfp := &dfpv3.ClusterConfig{
			ClusterImplementationSpecifier: &dfpv3.ClusterConfig_DnsCacheConfig{
				DnsCacheConfig: dnsCacheConfig,
			},
		}
		dfpAny, err := proto.ToAnyWithValidation(dfp)
		if err != nil {
			return nil, err
		}
		cluster.ClusterDiscoveryType = &clusterv3.Cluster_ClusterType{ClusterType: &clusterv3.Cluster_CustomClusterType{
			Name:        dfpClusterTypeName,
			TypedConfig: dfpAny,
		}}
		clusterProvided := &cluster_providedv3.ClusterProvided{}
		typedClusterProvided, err := proto.ToAnyWithValidation(clusterProvided)
		if err != nil {
			return nil, err
		}
		cluster.LoadBalancingPolicy = &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
				TypedExtensionConfig: &corev3.TypedExtensionConfig{
					Name:        "envoy.load_balancing_policies.cluster_provided",
					TypedConfig: typedClusterProvided,
				},
			}},
		}
	case EndpointTypeNone:
		// A custom backend has no endpoints of its own: it gets a STATIC cluster with an empty load
		// assignment, which the extension's cluster hook is expected to replace. If there is no hook,
		// or it fails open, this is still a valid cluster with no hosts.
		cluster.ClusterDiscoveryType = &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC}
	case EndpointTypeStatic:
		cluster.ClusterDiscoveryType = &clusterv3.Cluster_Type{Type: clusterv3.Cluster_EDS}
		cluster.EdsClusterConfig = &clusterv3.Cluster_EdsClusterConfig{
			ServiceName: args.name,
			EdsConfig: &corev3.ConfigSource{
				ResourceApiVersion: resource.DefaultAPIVersion,
				ConfigSourceSpecifier: &corev3.ConfigSource_Ads{
					Ads: &corev3.AggregatedConfigSource{},
				},
			},
		}
	default:
		// DNS-based endpoints use Envoy's DNS cluster extension (envoy.cluster.dns) instead of the
		// deprecated top-level Cluster.dns_refresh_rate / respect_dns_ttl fields. Leaving
		// all_addresses_in_single_endpoint unset (false) is equivalent to the legacy STRICT_DNS type.
		dnsCluster := &dnsclusterv3.DnsCluster{
			DnsRefreshRate: durationpb.New(30 * time.Second),
			RespectDnsTtl:  true,
			// When cluster_type is set, Envoy reads dns_lookup_family from the DnsCluster extension and
			// ignores the top-level Cluster.dns_lookup_family, so carry it over here to preserve behavior.
			DnsLookupFamily: toCommonDNSLookupFamily(dnsLookupFamily),
		}
		if args.dns != nil {
			if args.dns.DNSRefreshRate != nil {
				dnsCluster.DnsRefreshRate = durationpb.New(args.dns.DNSRefreshRate.Duration)
			}
			if args.dns.RespectDNSTTL != nil {
				dnsCluster.RespectDnsTtl = ptr.Deref(args.dns.RespectDNSTTL, true)
			}
		}
		dnsClusterAny, err := proto.ToAnyWithValidation(dnsCluster)
		if err != nil {
			return nil, err
		}
		cluster.ClusterDiscoveryType = &clusterv3.Cluster_ClusterType{
			ClusterType: &clusterv3.Cluster_CustomClusterType{
				Name:        dnsClusterTypeName,
				TypedConfig: dnsClusterAny,
			},
		}
	}

	return &buildClusterResult{
		cluster: cluster,
		secrets: secrets,
	}, nil
}

func buildLocalityLbConfig(args *xdsClusterArgs) *commonv3.LocalityLbConfig {
	// Default to LocalityWeightedLbConfig
	localityLbConfig := &commonv3.LocalityLbConfig{
		LocalityConfigSpecifier: &commonv3.LocalityLbConfig_LocalityWeightedLbConfig_{
			LocalityWeightedLbConfig: &commonv3.LocalityLbConfig_LocalityWeightedLbConfig{},
		},
	}

	// Check for LoadBalancer.PreferLocal configuration or if backendRef enables
	// PreferLocal (such as Topology Aware Routing or Traffic Distribution)
	if preferLocal := ptr.Deref(args.loadBalancer, ir.LoadBalancer{}).PreferLocal; preferLocal != nil {
		if cfg := buildZoneAwareLbConfig(preferLocal); cfg != nil {
			localityLbConfig.LocalityConfigSpecifier = cfg
		}
		// Zone aware enabled backendRefs use weighted clusters and
		// always have a single DestinationSetting per-cluster.
	} else if len(args.settings) == 1 && args.settings[0].PreferLocal != nil {
		if cfg := buildZoneAwareLbConfig(args.settings[0].PreferLocal); cfg != nil {
			localityLbConfig.LocalityConfigSpecifier = cfg
		}
	}

	return localityLbConfig
}

func buildZoneAwareLbConfig(preferLocal *ir.PreferLocalZone) *commonv3.LocalityLbConfig_ZoneAwareLbConfig_ {
	if preferLocal == nil {
		return nil
	}
	lbConfig := &commonv3.LocalityLbConfig_ZoneAwareLbConfig_{
		ZoneAwareLbConfig: &commonv3.LocalityLbConfig_ZoneAwareLbConfig{
			MinClusterSize: wrapperspb.UInt64(ptr.Deref(preferLocal.MinEndpointsThreshold, 6)),
		},
	}
	if preferLocal.PercentageEnabled != nil {
		lbConfig.ZoneAwareLbConfig.RoutingEnabled = &xdstype.Percent{Value: float64(*preferLocal.PercentageEnabled)}
	}
	if preferLocal.Force != nil {
		lbConfig.ZoneAwareLbConfig.ForceLocalZone = &commonv3.LocalityLbConfig_ZoneAwareLbConfig_ForceLocalZone{
			MinSize: wrapperspb.UInt32(ptr.Deref(preferLocal.Force.MinEndpointsInZoneThreshold, 1)),
		}
	}
	lbConfig.ZoneAwareLbConfig.FailTrafficOnPanic = ptr.Deref(preferLocal.FailTrafficOnPanic, false)
	return lbConfig
}

func buildXdsHealthCheck(healthcheck *ir.ActiveHealthCheck, routeHostname string, hcLog *ir.ProxyHealthCheckLog,
	settings []*ir.DestinationSetting, upstreamHTTP2, upstreamNegotiated bool,
) ([]*corev3.HealthCheck, error) {
	hc := &corev3.HealthCheck{
		Timeout:  durationpb.New(healthcheck.Timeout.Duration),
		Interval: durationpb.New(healthcheck.Interval.Duration),
	}
	if healthcheck.InitialJitter != nil {
		if d, err := time.ParseDuration(string(*healthcheck.InitialJitter)); err == nil {
			hc.InitialJitter = durationpb.New(d)
		}
	}
	if healthcheck.UnhealthyThreshold != nil {
		hc.UnhealthyThreshold = wrapperspb.UInt32(*healthcheck.UnhealthyThreshold)
	}
	if healthcheck.HealthyThreshold != nil {
		hc.HealthyThreshold = wrapperspb.UInt32(*healthcheck.HealthyThreshold)
	}
	if healthcheck.DisableConnectionReuse != nil {
		hc.ReuseConnection = wrapperspb.Bool(!*healthcheck.DisableConnectionReuse)
	}
	switch {
	case healthcheck.HTTP != nil:
		httpChecker := &corev3.HealthCheck_HttpHealthCheck{
			Host: httpHealthCheckHost(healthcheck.HTTP, routeHostname),
			Path: healthcheck.HTTP.Path,
		}
		if healthcheck.HTTP.Method != nil {
			httpChecker.Method = corev3.RequestMethod(corev3.RequestMethod_value[*healthcheck.HTTP.Method])
		}
		httpChecker.ExpectedStatuses = buildHTTPStatusRange(healthcheck.HTTP.ExpectedStatuses)
		httpChecker.RetriableStatuses = buildHTTPStatusRange(healthcheck.HTTP.RetriableStatuses)
		if receive := buildHealthCheckPayload(healthcheck.HTTP.ExpectedResponse); receive != nil {
			httpChecker.Receive = append(httpChecker.Receive, receive)
		}
		httpChecker.Send = buildHealthCheckPayload(healthcheck.HTTP.RequestBody)
		hcProtocol := ptr.Deref(healthcheck.HTTP.Protocol, egv1a1.HTTPHealthCheckProtocolAuto)
		httpChecker.CodecClientType = buildHealthCheckCodecClientType(hcProtocol, upstreamHTTP2)
		// A cluster that negotiates its upstream protocol through ALPN lets its health
		// checks negotiate theirs the same way, unless a protocol was configured explicitly.
		hcNegotiate := upstreamNegotiated && hcProtocol == egv1a1.HTTPHealthCheckProtocolAuto
		httpChecker.UseAlpnProtocol = hcNegotiate
		hc.TlsOptions = buildHealthCheckTLSOptions(settings, httpChecker.CodecClientType, hcNegotiate)
		hc.HealthChecker = &corev3.HealthCheck_HttpHealthCheck_{
			HttpHealthCheck: httpChecker,
		}
	case healthcheck.TCP != nil:
		tcpChecker := &corev3.HealthCheck_TcpHealthCheck{
			Send: buildHealthCheckPayload(healthcheck.TCP.Send),
		}
		if receive := buildHealthCheckPayload(healthcheck.TCP.Receive); receive != nil {
			tcpChecker.Receive = append(tcpChecker.Receive, receive)
		}
		hc.HealthChecker = &corev3.HealthCheck_TcpHealthCheck_{
			TcpHealthCheck: tcpChecker,
		}
	case healthcheck.UDP != nil:
		udpAny, err := proto.ToAnyWithValidation(&udphcv3.UdpHealthCheck{
			Send:    buildHealthCheckPayload(healthcheck.UDP.Send),
			Receive: buildHealthCheckPayload(healthcheck.UDP.Receive),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal UDP health check: %w", err)
		}
		hc.HealthChecker = &corev3.HealthCheck_CustomHealthCheck_{
			CustomHealthCheck: &corev3.HealthCheck_CustomHealthCheck{
				Name:       "envoy.health_checkers.udp",
				ConfigType: &corev3.HealthCheck_CustomHealthCheck_TypedConfig{TypedConfig: udpAny},
			},
		}
	case healthcheck.GRPC != nil:
		// Envoy always sends gRPC health check requests over HTTP/2.
		hc.TlsOptions = buildHealthCheckTLSOptions(settings, xdstype.CodecClientType_HTTP2, false)
		hc.HealthChecker = &corev3.HealthCheck_GrpcHealthCheck_{
			GrpcHealthCheck: &corev3.HealthCheck_GrpcHealthCheck{
				ServiceName: ptr.Deref(healthcheck.GRPC.Service, ""),
				Authority:   grpcHealthCheckAuthority(healthcheck.GRPC, routeHostname),
			},
		}
	}

	// BackendHealthCheckLog (per-backend) takes precedence over gateway-level hcLog.
	effectiveHCLog := hcLog
	if healthcheck.BackendHealthCheckLog != nil {
		effectiveHCLog = healthcheck.BackendHealthCheckLog
	}
	if effectiveHCLog != nil {
		hc.AlwaysLogHealthCheckFailures = effectiveHCLog.AlwaysLogHealthCheckFailures
		hc.AlwaysLogHealthCheckSuccess = effectiveHCLog.AlwaysLogHealthCheckSuccess
		for _, fs := range effectiveHCLog.FileSinks {
			fileSinkAny, err := proto.ToAnyWithValidation(&hcfilev3.HealthCheckEventFileSink{
				EventLogPath: fs.Path,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to marshal HC event file sink: %w", err)
			}
			hc.EventLogger = append(hc.EventLogger, &corev3.TypedExtensionConfig{
				Name:        "envoy.health_check.event_sinks.file",
				TypedConfig: fileSinkAny,
			})
		}
	}

	return []*corev3.HealthCheck{hc}, nil
}

// buildHealthCheckCodecClientType returns the codec of HTTP health check requests.
func buildHealthCheckCodecClientType(protocol egv1a1.HTTPHealthCheckProtocol, upstreamHTTP2 bool) xdstype.CodecClientType {
	// The explicitly configured protocol.
	switch protocol {
	case egv1a1.HTTPHealthCheckProtocolHTTP1:
		return xdstype.CodecClientType_HTTP1
	case egv1a1.HTTPHealthCheckProtocolHTTP2:
		return xdstype.CodecClientType_HTTP2
	}

	// The protocol is not explicitly configured, so the health check follows the protocol of the backend.
	if upstreamHTTP2 {
		return xdstype.CodecClientType_HTTP2
	}
	return xdstype.CodecClientType_HTTP1
}

// buildHealthCheckTLSOptions returns the ALPN protocols that health check connections to a
// TLS backend offer, so that a probe negotiates the same protocol as data connections.
//
// When the backend configures no ALPN, the cluster TLS context has none, and data connections
// get it from the connection pool instead, derived from the cluster protocol options: h2 and
// http/1.1 for auto_config, the single protocol for an explicit config. Health check
// connections are created outside the pool, so they would offer nothing. The list the pool
// would offer is set here instead:
//
//   - h2 and http/1.1 for a cluster that negotiates its protocol, letting each endpoint pick
//     the one it speaks, with use_alpn_protocol selecting the codec from the result.
//   - Only the protocol of the codec for a pinned health check, so that an endpoint that
//     speaks the other one fails the probe, as it would fail the requests to it.
//
// When a destination configures ALPN, a negotiating health check keeps it and nothing is set
// for the cluster, so a destination without one offers nothing and falls back to HTTP/1.1.
func buildHealthCheckTLSOptions(settings []*ir.DestinationSetting, codec xdstype.CodecClientType,
	negotiate bool,
) *corev3.HealthCheck_TlsOptions {
	tls := false
	for _, ds := range settings {
		if ds == nil || ds.TLS == nil {
			continue
		}
		// tls_options is one ALPN list for the whole cluster, so setting it overrides the
		// ALPN of every destination. A health check that picks its protocol from ALPN keeps
		// the ALPN a destination configures, as data connections do, so nothing is set when
		// any destination has one. A health check with a fixed protocol must offer that
		// protocol, so it is set regardless.
		if negotiate && ds.TLS.ALPNProtocols != nil {
			return nil
		}
		tls = true
	}
	if !tls {
		return nil
	}

	h2, http11 := string(egv1a1.HTTPProtocolVersion2), string(egv1a1.HTTPProtocolVersion1_1)
	switch {
	case negotiate:
		return &corev3.HealthCheck_TlsOptions{AlpnProtocols: []string{h2, http11}}
	// With use_alpn_protocol off, Envoy runs the configured codec no matter what ALPN
	// negotiates, while the backend picks its protocol from the ALPN result. Offering
	// only the codec's protocol is what keeps the two sides on the same one; offering
	// nothing lands most backends on HTTP/1.1 and breaks an HTTP/2 probe.
	case codec == xdstype.CodecClientType_HTTP2:
		return &corev3.HealthCheck_TlsOptions{AlpnProtocols: []string{h2}}
	default:
		return &corev3.HealthCheck_TlsOptions{AlpnProtocols: []string{http11}}
	}
}

func httpHealthCheckHost(healthcheck *ir.HTTPHealthChecker, routeHostname string) string {
	if healthcheck.Host != "" {
		return healthcheck.Host
	}
	return routeHostname
}

// grpcHealthCheckAuthority returns the value of the :authority header sent with
// active gRPC health checks. When left empty, Envoy falls back to the name of
// the cluster, which contains slashes and is therefore not a valid authority:
// gRPC servers built on recent versions of golang.org/x/net reject it with a
// PROTOCOL_ERROR, marking every endpoint as unhealthy.
func grpcHealthCheckAuthority(healthcheck *ir.GRPCHealthChecker, routeHostname string) string {
	if healthcheck.Authority != "" {
		return healthcheck.Authority
	}
	// A wildcard route hostname is not a valid authority either, so it is no
	// better a default than the cluster name.
	if strings.HasPrefix(routeHostname, "*") {
		return ""
	}
	return routeHostname
}

func buildXdsOutlierDetection(outlierDetection *ir.OutlierDetection) *clusterv3.OutlierDetection {
	od := &clusterv3.OutlierDetection{
		BaseEjectionTime: durationpb.New(outlierDetection.BaseEjectionTime.Duration),
		Interval:         durationpb.New(outlierDetection.Interval.Duration),
	}
	if outlierDetection.SplitExternalLocalOriginErrors != nil {
		od.SplitExternalLocalOriginErrors = *outlierDetection.SplitExternalLocalOriginErrors
	}

	// Preserve an explicitly configured 0% limit; only an unset value falls back to Envoy's
	// 10% default.
	if outlierDetection.MaxEjectionPercent != nil {
		od.MaxEjectionPercent = wrapperspb.UInt32(*outlierDetection.MaxEjectionPercent)
	}

	if outlierDetection.ConsecutiveLocalOriginFailures != nil {
		od.ConsecutiveLocalOriginFailure = wrapperspb.UInt32(*outlierDetection.ConsecutiveLocalOriginFailures)
	}

	if outlierDetection.Consecutive5xxErrors != nil {
		od.Consecutive_5Xx = wrapperspb.UInt32(*outlierDetection.Consecutive5xxErrors)
	}

	if outlierDetection.ConsecutiveGatewayErrors != nil {
		od.EnforcingConsecutiveGatewayFailure = wrapperspb.UInt32(100)
		od.ConsecutiveGatewayFailure = wrapperspb.UInt32(*outlierDetection.ConsecutiveGatewayErrors)
	}

	if outlierDetection.FailurePercentageThreshold != nil {
		od.FailurePercentageThreshold = wrapperspb.UInt32(*outlierDetection.FailurePercentageThreshold)
		od.EnforcingFailurePercentage = wrapperspb.UInt32(100)
	}

	if outlierDetection.AlwaysEjectOneEndpoint != nil {
		od.AlwaysEjectOneHost = wrapperspb.Bool(*outlierDetection.AlwaysEjectOneEndpoint)
	}

	return od
}

// buildHTTPStatusRange converts an array of http status to an array of the range of http status.
func buildHTTPStatusRange(irStatuses []ir.HTTPStatus) []*xdstype.Int64Range {
	if len(irStatuses) == 0 {
		return nil
	}
	ranges := []*xdstype.Int64Range{}
	sort.Slice(irStatuses, func(i, j int) bool {
		return irStatuses[i] < irStatuses[j]
	})
	var start, end int64
	for i := 0; i < len(irStatuses); i++ {
		switch {
		case start == 0:
			start = int64(irStatuses[i])
			end = int64(irStatuses[i] + 1)
		case int64(irStatuses[i]) == end:
			end++
		default:
			ranges = append(ranges, &xdstype.Int64Range{Start: start, End: end})
			start = int64(irStatuses[i])
			end = int64(irStatuses[i] + 1)
		}
	}
	if start != 0 {
		ranges = append(ranges, &xdstype.Int64Range{Start: start, End: end})
	}
	return ranges
}

// isUDPCluster reports whether the cluster's endpoints are reached over UDP.
func isUDPCluster(settings []*ir.DestinationSetting) bool {
	for _, ds := range settings {
		if ds != nil && ds.Protocol == ir.UDP {
			return true
		}
	}
	return false
}

func buildHealthCheckPayload(irLoad *ir.HealthCheckPayload) *corev3.HealthCheck_Payload {
	if irLoad == nil {
		return nil
	}

	var hcp corev3.HealthCheck_Payload
	if irLoad.Text != nil && *irLoad.Text != "" {
		hcp.Payload = &corev3.HealthCheck_Payload_Text{
			Text: hex.EncodeToString([]byte(*irLoad.Text)),
		}
	}
	if len(irLoad.Binary) > 0 {
		binPayload := &corev3.HealthCheck_Payload_Binary{
			Binary: make([]byte, len(irLoad.Binary)),
		}
		copy(binPayload.Binary, irLoad.Binary)
		hcp.Payload = binPayload
	}
	return &hcp
}

func buildXdsClusterCircuitBreaker(circuitBreaker *ir.CircuitBreaker, metrics *ir.Metrics) *clusterv3.CircuitBreakers {
	trackRemaining := metrics != nil && metrics.EnableCircuitBreakerRemainingStats

	// Always allow the same amount of retries as regular requests to handle surges in retries
	// related to pod restarts
	cbt := &clusterv3.CircuitBreakers_Thresholds{
		Priority: corev3.RoutingPriority_DEFAULT,
		MaxRetries: &wrapperspb.UInt32Value{
			Value: uint32(1024),
		},
		TrackRemaining: trackRemaining,
	}
	if circuitBreaker != nil {
		cbt.RetryBudget = buildCircuitBreakerRetryBudget(circuitBreaker.RetryBudget)
	}

	cbtPerEndpoint := []*clusterv3.CircuitBreakers_Thresholds{}

	if circuitBreaker != nil {
		if circuitBreaker.MaxConnections != nil {
			cbt.MaxConnections = &wrapperspb.UInt32Value{
				Value: *circuitBreaker.MaxConnections,
			}
		}

		if circuitBreaker.MaxPendingRequests != nil {
			cbt.MaxPendingRequests = &wrapperspb.UInt32Value{
				Value: *circuitBreaker.MaxPendingRequests,
			}
		}

		if circuitBreaker.MaxParallelRequests != nil {
			cbt.MaxRequests = &wrapperspb.UInt32Value{
				Value: *circuitBreaker.MaxParallelRequests,
			}
		}

		if circuitBreaker.MaxParallelRetries != nil {
			cbt.MaxRetries = &wrapperspb.UInt32Value{
				Value: *circuitBreaker.MaxParallelRetries,
			}
		}

		if circuitBreaker.PerEndpoint != nil {
			if circuitBreaker.PerEndpoint.MaxConnections != nil {
				cbtPerEndpoint = []*clusterv3.CircuitBreakers_Thresholds{
					{
						MaxConnections: &wrapperspb.UInt32Value{
							Value: *circuitBreaker.PerEndpoint.MaxConnections,
						},
					},
				}
			}
		}
	}

	ecb := &clusterv3.CircuitBreakers{
		Thresholds:        []*clusterv3.CircuitBreakers_Thresholds{cbt},
		PerHostThresholds: cbtPerEndpoint,
	}

	return ecb
}

func buildCircuitBreakerRetryBudget(rb *ir.RetryBudget) *clusterv3.CircuitBreakers_Thresholds_RetryBudget {
	if rb == nil {
		return nil
	}

	trb := &clusterv3.CircuitBreakers_Thresholds_RetryBudget{
		BudgetPercent: &xdstype.Percent{
			Value: rb.Percent,
		},
	}
	if rb.MinRetryConcurrency != 3 {
		trb.MinRetryConcurrency = wrapperspb.UInt32(rb.MinRetryConcurrency)
	}
	return trb
}

func buildXdsClusterLoadAssignment(clusterName string, args *types.LoadAssignmentArgs) *endpointv3.ClusterLoadAssignment {
	destSettings, hc, preferLocal, weightedZones := args.Settings, args.HealthCheck, args.PreferLocal, args.WeightedZones
	localities := make([]*endpointv3.LocalityLbEndpoints, 0, len(destSettings))
	for i, ds := range destSettings {

		var metadata *corev3.Metadata

		if ds.TLS != nil {
			metadata = &corev3.Metadata{
				FilterMetadata: map[string]*structpb.Struct{
					"envoy.transport_socket_match": {
						Fields: map[string]*structpb.Value{
							"name": structpb.NewStringValue(fmt.Sprintf("%s/tls/%d", clusterName, i)),
						},
					},
				},
			}
		}

		// If zone aware routing is enabled for a backendRefs we include endpoint zone info in localities.
		// Note: The locality.LoadBalancingWeight field applies only when using locality-weighted LB config
		// so in order to support traffic splitting we rely on weighted clusters defined at the route level
		// if multiple backendRefs exist. This pushes part of the routing logic higher up the stack which can
		// limit host selection controls during retries and session affinity.
		// For more details see https://github.com/envoyproxy/gateway/issues/5307#issuecomment-2688767482
		switch {
		case len(weightedZones) > 0:
			localities = append(localities, buildWeightedZonalLocalities(metadata, ds, hc, weightedZones)...)
		case ds.PreferLocal != nil || preferLocal != nil:
			localities = append(localities, buildZonalLocalities(metadata, ds, hc)...)
		default:
			localities = append(localities, buildWeightedLocalities(metadata, ds, hc))
		}
	}
	return &endpointv3.ClusterLoadAssignment{ClusterName: clusterName, Endpoints: localities}
}

// buildEndpointHostname derives the hostname Envoy uses for automatic Host rewriting
// and SNI without modifying the DNS address or creating a health-check override.
func buildEndpointHostname(ep *ir.DestinationEndpoint) string {
	if ep.Hostname != nil {
		return *ep.Hostname
	}
	if strings.HasSuffix(ep.Host, ".") {
		return strings.TrimSuffix(ep.Host, ".")
	}
	return ""
}

func buildZonalLocalities(metadata *corev3.Metadata, ds *ir.DestinationSetting, hc *ir.HealthCheck) []*endpointv3.LocalityLbEndpoints {
	zonalEndpoints := make(map[string][]*endpointv3.LbEndpoint)
	for _, irEp := range ds.Endpoints {
		healthStatus := corev3.HealthStatus_UNKNOWN
		if irEp.Draining {
			healthStatus = corev3.HealthStatus_DRAINING
		}
		lbEndpoint := &endpointv3.LbEndpoint{
			Metadata: metadata,
			HostIdentifier: &endpointv3.LbEndpoint_Endpoint{
				Endpoint: &endpointv3.Endpoint{
					Hostname:          buildEndpointHostname(irEp),
					Address:           buildAddress(irEp),
					HealthCheckConfig: buildHealthCheckConfig(hc, irEp),
				},
			},
			LoadBalancingWeight: wrapperspb.UInt32(1),
			HealthStatus:        healthStatus,
		}

		zone := ptr.Deref(irEp.Zone, "")
		zonalEndpoints[zone] = append(zonalEndpoints[zone], lbEndpoint)
	}

	localities := make([]*endpointv3.LocalityLbEndpoints, 0, len(zonalEndpoints))
	for zone, endPts := range zonalEndpoints {
		locality := &endpointv3.LocalityLbEndpoints{
			Locality: &corev3.Locality{
				Zone: zone,
			},
			LbEndpoints: endPts,
			Priority:    ptr.Deref(ds.Priority, 0),
			Metadata:    buildXdsMetadata(ds.Metadata),
		}
		localities = append(localities, locality)
	}
	// Sort localities by zone, so that the order is deterministic.
	sort.Slice(localities, func(i, j int) bool {
		return localities[i].Locality.Zone < localities[j].Locality.Zone
	})

	return localities
}

func buildWeightedZonalLocalities(metadata *corev3.Metadata, ds *ir.DestinationSetting, hc *ir.HealthCheck, weightedZones []ir.WeightedZoneConfig) []*endpointv3.LocalityLbEndpoints {
	// Build zone->weight lookup map
	zoneWeights := make(map[string]uint32, len(weightedZones))
	for _, wz := range weightedZones {
		zoneWeights[wz.Zone] = wz.Weight
	}

	// Group endpoints by zone
	zonalEndpoints := make(map[string][]*endpointv3.LbEndpoint)
	for _, irEp := range ds.Endpoints {
		healthStatus := corev3.HealthStatus_UNKNOWN
		if irEp.Draining {
			healthStatus = corev3.HealthStatus_DRAINING
		}
		lbEndpoint := &endpointv3.LbEndpoint{
			Metadata: metadata,
			HostIdentifier: &endpointv3.LbEndpoint_Endpoint{
				Endpoint: &endpointv3.Endpoint{
					Hostname:          buildEndpointHostname(irEp),
					Address:           buildAddress(irEp),
					HealthCheckConfig: buildHealthCheckConfig(hc, irEp),
				},
			},
			LoadBalancingWeight: wrapperspb.UInt32(1),
			HealthStatus:        healthStatus,
		}
		zone := ptr.Deref(irEp.Zone, "")
		zonalEndpoints[zone] = append(zonalEndpoints[zone], lbEndpoint)
	}

	localities := make([]*endpointv3.LocalityLbEndpoints, 0, len(zonalEndpoints))
	for zone, endPts := range zonalEndpoints {
		// Look up configured weight; default to 1 if zone not explicitly listed
		weight := uint32(1)
		if w, ok := zoneWeights[zone]; ok {
			weight = w
		}
		locality := &endpointv3.LocalityLbEndpoints{
			Locality: &corev3.Locality{
				Zone: zone,
			},
			LbEndpoints:         endPts,
			LoadBalancingWeight: wrapperspb.UInt32(weight),
			Priority:            ptr.Deref(ds.Priority, 0),
			Metadata:            buildXdsMetadata(ds.Metadata),
		}
		localities = append(localities, locality)
	}

	// Sort by zone for deterministic output
	sort.Slice(localities, func(i, j int) bool {
		return localities[i].Locality.Zone < localities[j].Locality.Zone
	})

	return localities
}

func buildWeightedLocalities(metadata *corev3.Metadata, ds *ir.DestinationSetting, hc *ir.HealthCheck) *endpointv3.LocalityLbEndpoints {
	endpoints := make([]*endpointv3.LbEndpoint, 0, len(ds.Endpoints))

	for _, irEp := range ds.Endpoints {
		healthStatus := corev3.HealthStatus_UNKNOWN
		if irEp.Draining {
			healthStatus = corev3.HealthStatus_DRAINING
		}
		lbEndpoint := &endpointv3.LbEndpoint{
			Metadata: metadata,
			HostIdentifier: &endpointv3.LbEndpoint_Endpoint{
				Endpoint: &endpointv3.Endpoint{
					Hostname:          buildEndpointHostname(irEp),
					Address:           buildAddress(irEp),
					HealthCheckConfig: buildHealthCheckConfig(hc, irEp),
				},
			},
			HealthStatus: healthStatus,
		}
		// Set default weight of 1 for all endpoints.
		lbEndpoint.LoadBalancingWeight = &wrapperspb.UInt32Value{Value: 1}
		endpoints = append(endpoints, lbEndpoint)
	}
	locality := &endpointv3.LocalityLbEndpoints{
		Locality: &corev3.Locality{
			Region: ds.Name,
		},
		LbEndpoints: endpoints,
		Priority:    0,
		Metadata:    buildXdsMetadata(ds.Metadata),
	}

	// Set locality weight
	var weight uint32
	if ds.Weight != nil {
		weight = *ds.Weight
	} else {
		weight = 1
	}
	locality.LoadBalancingWeight = &wrapperspb.UInt32Value{Value: weight}
	locality.Priority = ptr.Deref(ds.Priority, 0)
	return locality
}

func buildHealthCheckConfig(hc *ir.HealthCheck, ep *ir.DestinationEndpoint) *endpointv3.Endpoint_HealthCheckConfig {
	if hc == nil || hc.Active == nil {
		return nil
	}
	hostname := getHealthCheckOverridesHostname(hc, ep)
	port := getHealthCheckOverridesPort(hc)

	if hostname == "" && port == nil {
		return nil
	}
	epHC := &endpointv3.Endpoint_HealthCheckConfig{}
	if hostname != "" {
		epHC.Hostname = hostname
	}

	if port != nil {
		epHC.PortValue = *port
	}

	return epHC
}

func getHealthCheckOverridesPort(hc *ir.HealthCheck) *uint32 {
	if hc.Active.Overrides == nil {
		return nil
	}

	return new(hc.Active.Overrides.Port)
}

func getHealthCheckOverridesHostname(hc *ir.HealthCheck, ep *ir.DestinationEndpoint) string {
	// If the active health check has an explicit hostname override, keep that
	// cluster-level host. Route hostname is only a default, so Backend endpoint
	// hostname can still override it through EndpointHealthCheckConfig.
	if hc.Active.HTTP != nil && hc.Active.HTTP.Host != "" && hc.Active.HTTP.Host != "*" {
		return ""
	}
	if hc.Active.GRPC != nil && hc.Active.GRPC.Authority != "" {
		return ""
	}
	if ep == nil || ep.Hostname == nil {
		return ""
	}
	return *ep.Hostname
}

// buildQuicUpstreamTransportSocket wraps an upstream TLS transport socket in a
// QuicUpstreamTransport, which is how Envoy knows the cluster speaks QUIC. A QuicUpstreamTransport
// supports both QUIC and plain TLS over TCP: its UpstreamTlsContext drives the QUIC handshake, and
// when auto_config falls back to TCP, the same context builds the plain TLS over TCP sockets.
func buildQuicUpstreamTransportSocket(tlsSocket *corev3.TransportSocket) (*corev3.TransportSocket, error) {
	tlsCtx := &tlsv3.UpstreamTlsContext{}
	if err := tlsSocket.GetTypedConfig().UnmarshalTo(tlsCtx); err != nil {
		return nil, err
	}
	if tlsCtx.CommonTlsContext != nil {
		// The ALPN list is dropped: Envoy would send it on the QUIC connection too, and QUIC only accepts h3.
		// The Gateway API translator warns on the policy status when HTTP/3 drops a configured ALPN list.
		tlsCtx.CommonTlsContext.AlpnProtocols = nil
	}

	quicCtx := &quicv3.QuicUpstreamTransport{UpstreamTlsContext: tlsCtx}
	quicCtxAny, err := proto.ToAnyWithValidation(quicCtx)
	if err != nil {
		return nil, err
	}

	return &corev3.TransportSocket{
		Name: wellknown.TransportSocketQuic,
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: quicCtxAny,
		},
	}, nil
}

func hasTimeoutArgs(args *xdsClusterArgs) bool {
	if args.timeout == nil || args.timeout.HTTP == nil {
		return false
	}
	timeout := args.timeout.HTTP
	return timeout.MaxConnectionDuration != nil ||
		timeout.ConnectionIdleTimeout != nil ||
		(!args.isRoute && timeout.MaxStreamDuration != nil) // Only set cluster-level maxStreamDuration for non-route clusters
}

func buildTypedExtensionProtocolOptions(args *xdsClusterArgs, requiresAutoHTTPConfig, requiresHTTP2Options,
	requiresHTTP1Options, requiresAutoSNI, forceHTTP1UpstreamProtocol, requiresHTTP3 bool,
) (map[string]*anypb.Any, []*tlsv3.Secret, error) {
	requiresCommonHTTPOptions := hasTimeoutArgs(args) ||
		(args.circuitBreaker != nil && args.circuitBreaker.MaxRequestsPerConnection != nil)

	// Always uses HTTP/3 unconditionally; Auto only reaches for it once the backend has
	// advertised support through alt-svc, and falls back to TCP otherwise.
	alwaysHTTP3 := requiresHTTP3 && args.http3Settings.Mode == string(egv1a1.BackendHTTP3ModeAlways)
	autoHTTP3 := requiresHTTP3 && !alwaysHTTP3

	requiresHTTPFilters := (len(args.settings) > 0 && args.settings[0].Filters != nil && args.settings[0].Filters.CredentialInjection != nil) ||
		args.admissionControl != nil || nonRouteRequestHeaderFilters(args) != nil

	var clusterHashPolicy []*routev3.RouteAction_HashPolicy
	if !args.isRoute && args.loadBalancer != nil {
		clusterHashPolicy = buildConsistentHashPolicy(args.loadBalancer.ConsistentHash)
	}

	requiredHTTPProtocolOptions := args.useClientProtocol || requiresAutoHTTPConfig ||
		requiresCommonHTTPOptions || requiresHTTP1Options || requiresHTTP2Options || requiresHTTPFilters || requiresAutoSNI ||
		forceHTTP1UpstreamProtocol || requiresHTTP3 || len(clusterHashPolicy) > 0

	if !requiredHTTPProtocolOptions {
		return nil, nil, nil
	}
	protocolOptions := httpv3.HttpProtocolOptions{}
	if len(clusterHashPolicy) > 0 {
		protocolOptions.HashPolicy = clusterHashPolicy
	}
	if requiresCommonHTTPOptions {
		protocolOptions.CommonHttpProtocolOptions = &corev3.HttpProtocolOptions{}
		if args.timeout != nil && args.timeout.HTTP != nil {
			if args.timeout.HTTP.ConnectionIdleTimeout != nil {
				protocolOptions.CommonHttpProtocolOptions.IdleTimeout = durationpb.New(args.timeout.HTTP.ConnectionIdleTimeout.Duration)
			}

			if args.timeout.HTTP.MaxConnectionDuration != nil {
				protocolOptions.CommonHttpProtocolOptions.MaxConnectionDuration = durationpb.New(args.timeout.HTTP.MaxConnectionDuration.Duration)
			}

			if !args.isRoute && args.timeout.HTTP.MaxStreamDuration != nil {
				protocolOptions.CommonHttpProtocolOptions.MaxStreamDuration = durationpb.New(args.timeout.HTTP.MaxStreamDuration.Duration)
			}
		}

		if args.circuitBreaker != nil && args.circuitBreaker.MaxRequestsPerConnection != nil {
			protocolOptions.CommonHttpProtocolOptions.MaxRequestsPerConnection = &wrapperspb.UInt32Value{
				Value: *args.circuitBreaker.MaxRequestsPerConnection,
			}
		}
	}

	http1Opts, http2Opts := buildHTTP1Settings(args.http1Settings), buildHTTP2Settings(args.http2Settings)
	// When setting any Typed Extension Protocol Options, UpstreamProtocolOptions are mandatory
	// If translation requires HTTP2 enablement or HTTP1 trailers, set appropriate setting
	// Default to http1 otherwise
	switch {
	// If useClientProtocol is set, force Envoy to use the same protocol upstream as downstream, regardless of other settings.
	case args.useClientProtocol:
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_UseDownstreamProtocolConfig{
			UseDownstreamProtocolConfig: &httpv3.HttpProtocolOptions_UseDownstreamHttpConfig{
				HttpProtocolOptions:  http1Opts,
				Http2ProtocolOptions: http2Opts,
			},
		}
	// If forceHTTP1UpstreamProtocol is set, force Envoy to use HTTP1 upstream regardless of other settings.
	case forceHTTP1UpstreamProtocol:
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig_HttpProtocolOptions{
					HttpProtocolOptions: http1Opts,
				},
			},
		}
	// HTTP/3 only, with no TCP fallback.
	case alwaysHTTP3:
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig_Http3ProtocolOptions{
					Http3ProtocolOptions: &corev3.Http3ProtocolOptions{},
				},
			},
		}
	// In Auto mode Envoy decides per request whether to use QUIC, based on the alt-svc cache named below:
	//  1. A backend with no cache entry is dialed over TLS on TCP, with ALPN picking h2 or http/1.1.
	//  2. A backend that supports HTTP/3 says so with an alt-svc header on that h2 or http/1.1
	//     response. The alternate_protocols_cache filter on the listener stores it in the cache,
	//     which is in memory only.
	//  3. Once the cache says the backend advertises h3 on the dialed port, Envoy tries QUIC
	//     first and opens a TCP connection too if QUIC has not connected within ~300ms.
	// A backend that supports HTTP/3 but never sends alt-svc is never discovered and stays on
	// TCP. Always mode skips the discovery and sends every request over QUIC.
	case autoHTTP3:
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_AutoConfig{
			AutoConfig: &httpv3.HttpProtocolOptions_AutoHttpConfig{
				HttpProtocolOptions:  http1Opts,
				Http2ProtocolOptions: http2Opts,
				Http3ProtocolOptions: &corev3.Http3ProtocolOptions{},
				AlternateProtocolsCacheOptions: &corev3.AlternateProtocolsCacheOptions{
					Name: alternateProtocolsCacheName(args),
				},
			},
		}
	case requiresHTTP2Options:
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig_Http2ProtocolOptions{
					Http2ProtocolOptions: http2Opts,
				},
			},
		}
	case requiresHTTP1Options:
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig_HttpProtocolOptions{
					HttpProtocolOptions: http1Opts,
				},
			},
		}
	case requiresAutoHTTPConfig:
		// use Auto when there's a transport socket
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_AutoConfig{
			AutoConfig: &httpv3.HttpProtocolOptions_AutoHttpConfig{
				HttpProtocolOptions:  http1Opts,
				Http2ProtocolOptions: http2Opts,
			},
		}
	default:
		protocolOptions.UpstreamProtocolOptions = &httpv3.HttpProtocolOptions_ExplicitHttpConfig_{
			ExplicitHttpConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig{
				ProtocolConfig: &httpv3.HttpProtocolOptions_ExplicitHttpConfig_HttpProtocolOptions{},
			},
		}
	}

	// Envoy proxy requires AutoSNI and AutoSanValidation to be set to true for dynamic_forward_proxy clusters
	if args.endpointType == EndpointTypeDynamicResolver {
		protocolOptions.UpstreamHttpProtocolOptions = &corev3.UpstreamHttpProtocolOptions{
			AutoSni:           true,
			AutoSanValidation: true,
		}
	} else if requiresAutoSNI {
		protocolOptions.UpstreamHttpProtocolOptions = &corev3.UpstreamHttpProtocolOptions{
			AutoSni: true,
		}
	}

	var (
		filters []*hcmv3.HttpFilter
		secrets []*tlsv3.Secret
		err     error
	)
	if requiresHTTPFilters {
		filters, secrets, err = buildClusterHTTPFilters(args)
		if err != nil {
			return nil, nil, err
		}
		if len(filters) > 0 {
			protocolOptions.HttpFilters = filters
		}
	}

	anyProtocolOptions, _ := proto.ToAnyWithValidation(&protocolOptions)

	extensionOptions := map[string]*anypb.Any{
		extensionOptionsKey: anyProtocolOptions,
	}

	return extensionOptions, secrets, nil
}

// buildClusterHTTPFilters builds the upstream HTTP filters for the cluster.
func buildClusterHTTPFilters(args *xdsClusterArgs) ([]*hcmv3.HttpFilter, []*tlsv3.Secret, error) {
	filters := make([]*hcmv3.HttpFilter, 0)
	secrets := make([]*tlsv3.Secret, 0)
	if len(args.settings) > 0 {
		// There is only one setting in the settings slice because EG creates one cluster per backendRef
		// if there are backend filters.
		if args.settings[0].Filters != nil && args.settings[0].Filters.CredentialInjection != nil {
			filter, err := buildHCMCredentialInjectorFilter(args.settings[0].Filters.CredentialInjection)
			if err != nil {
				return nil, nil, err
			}
			filter.Disabled = false
			secret := buildCredentialSecret(args.settings[0].Filters.CredentialInjection)
			filters = append(filters, filter)
			secrets = append(secrets, secret)
		}
	}

	if args.admissionControl != nil {
		filter, err := buildUpstreamAdmissionControlFilter(args.admissionControl)
		if err != nil {
			return nil, nil, err
		}
		filters = append(filters, filter)
	}

	if headerFilters := nonRouteRequestHeaderFilters(args); headerFilters != nil {
		filter, err := buildUpstreamRequestHeaderMutationFilter(headerFilters)
		if err != nil {
			return nil, nil, err
		}
		filters = append(filters, filter)
	}

	// UpstreamCodec filter is required as the terminal filter for the upstream HTTP filters.
	if len(filters) > 0 {
		upstreamCodec, err := buildUpstreamCodecFilter()
		if err != nil {
			return nil, nil, err
		}
		filters = append(filters, upstreamCodec)
	}
	return filters, secrets, nil
}

// alternateProtocolsCacheName names the alt-svc cache after the cluster's set of backends, so
// route rules with the same backends share one cache instead of each relearning the same
// alt-svc advertisement. Rules with different backend sets get separate caches, which also
// keeps dynamic resolver backends, with one origin per Host header, from evicting entries of
// clusters that do not reach them. Entries are keyed by origin, so sharing is always safe.
func alternateProtocolsCacheName(args *xdsClusterArgs) string {
	backends := make([]string, 0, len(args.settings))
	for _, ds := range args.settings {
		if ds == nil || ds.Metadata == nil || ds.Metadata.Name == "" {
			// Without backend metadata there is nothing stable to share on, so fall back to a
			// cache private to this cluster.
			return args.name
		}
		backends = append(backends, fmt.Sprintf("%s/%s/%s", ds.Metadata.Kind, ds.Metadata.Namespace, ds.Metadata.Name))
	}
	if len(backends) == 0 {
		return args.name
	}
	sort.Strings(backends)
	return utils.GetHashedName(strings.Join(backends, ","), 48)
}

// Route clusters apply DestinationFilters headers on the route's weighted cluster instead.
func nonRouteRequestHeaderFilters(args *xdsClusterArgs) *ir.DestinationFilters {
	if args.isRoute || len(args.settings) == 0 || args.settings[0].Filters == nil {
		return nil
	}
	filters := args.settings[0].Filters
	if len(filters.AddRequestHeaders) == 0 && len(filters.RemoveRequestHeaders) == 0 {
		return nil
	}
	return filters
}

func buildUpstreamRequestHeaderMutationFilter(filters *ir.DestinationFilters) (*hcmv3.HttpFilter, error) {
	mutations := make([]*mutation_rulesv3.HeaderMutation, 0, len(filters.AddRequestHeaders)+len(filters.RemoveRequestHeaders))
	for _, header := range buildXdsAddedHeaders(filters.AddRequestHeaders) {
		mutations = append(mutations, &mutation_rulesv3.HeaderMutation{
			Action: &mutation_rulesv3.HeaderMutation_Append{Append: header},
		})
	}
	for _, header := range filters.RemoveRequestHeaders {
		mutations = append(mutations, &mutation_rulesv3.HeaderMutation{
			Action: &mutation_rulesv3.HeaderMutation_Remove{Remove: header},
		})
	}
	mutationAny, err := proto.ToAnyWithValidation(&mutationv3.HeaderMutation{
		Mutations: &mutationv3.Mutations{RequestMutations: mutations},
	})
	if err != nil {
		return nil, err
	}
	return &hcmv3.HttpFilter{
		Name: egv1a1.EnvoyFilterHeaderMutation.String(),
		ConfigType: &hcmv3.HttpFilter_TypedConfig{
			TypedConfig: mutationAny,
		},
	}, nil
}

func buildUpstreamCodecFilter() (*hcmv3.HttpFilter, error) {
	codec := &codecv3.UpstreamCodec{}
	codecAny, err := proto.ToAnyWithValidation(codec)
	if err != nil {
		return nil, err
	}
	return &hcmv3.HttpFilter{
		Name: "envoy.extensions.filters.http.upstream_codec.v3.UpstreamCodec",
		ConfigType: &hcmv3.HttpFilter_TypedConfig{
			TypedConfig: codecAny,
		},
	}, nil
}

// buildProxyProtocolSocket builds the ProxyProtocol transport socket.
func buildProxyProtocolSocket(proxyProtocol *ir.ProxyProtocol, tSocket *corev3.TransportSocket, requiresAutoHTTPConfig bool) *corev3.TransportSocket {
	if proxyProtocol == nil {
		return nil
	}

	ppCtx := &proxyprotocolv3.ProxyProtocolUpstreamTransport{}

	switch proxyProtocol.Version {
	case ir.ProxyProtocolVersionV1:
		ppCtx.Config = &corev3.ProxyProtocolConfig{
			Version: corev3.ProxyProtocolConfig_V1,
		}
	case ir.ProxyProtocolVersionV2:
		ppCtx.Config = &corev3.ProxyProtocolConfig{
			Version: corev3.ProxyProtocolConfig_V2,
		}
	}

	// If existing transport socket does not exist wrap around raw buffer
	if tSocket == nil {
		if requiresAutoHTTPConfig {
			ppCtx.TransportSocket = dummyTransportSocket
		} else {
			rawCtx := &rawbufferv3.RawBuffer{}
			rawCtxAny, err := proto.ToAnyWithValidation(rawCtx)
			if err != nil {
				return nil
			}
			rawSocket := &corev3.TransportSocket{
				Name: wellknown.TransportSocketRawBuffer,
				ConfigType: &corev3.TransportSocket_TypedConfig{
					TypedConfig: rawCtxAny,
				},
			}
			ppCtx.TransportSocket = rawSocket
		}
	} else {
		ppCtx.TransportSocket = tSocket
	}

	ppCtxAny, err := proto.ToAnyWithValidation(ppCtx)
	if err != nil {
		return nil
	}

	return &corev3.TransportSocket{
		Name: "envoy.transport_sockets.upstream_proxy_protocol",
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: ppCtxAny,
		},
	}
}

func buildConnectTimeout(to *ir.ClusterTimeout) *durationpb.Duration {
	if to != nil && to.TCP != nil && to.TCP.ConnectTimeout != nil {
		return durationpb.New(to.TCP.ConnectTimeout.Duration)
	}
	return durationpb.New(tcpClusterPerConnectTimeout)
}

func buildXdsClusterUpstreamOptions(tcpkeepalive *ir.TCPKeepalive) *clusterv3.UpstreamConnectionOptions {
	if tcpkeepalive == nil {
		return nil
	}

	ka := &clusterv3.UpstreamConnectionOptions{
		TcpKeepalive: &corev3.TcpKeepalive{},
	}

	if tcpkeepalive.Probes != nil {
		ka.TcpKeepalive.KeepaliveProbes = wrapperspb.UInt32(*tcpkeepalive.Probes)
	}

	if tcpkeepalive.IdleTime != nil {
		ka.TcpKeepalive.KeepaliveTime = wrapperspb.UInt32(*tcpkeepalive.IdleTime)
	}

	if tcpkeepalive.Interval != nil {
		ka.TcpKeepalive.KeepaliveInterval = wrapperspb.UInt32(*tcpkeepalive.Interval)
	}

	return ka
}

func buildBackendConnectionPreconnectPolicy(bc *ir.BackendConnection) *clusterv3.Cluster_PreconnectPolicy {
	if bc == nil || bc.Preconnect == nil {
		return nil
	}

	pc := bc.Preconnect
	if pc.PerEndpointPercent == nil && pc.PredictivePercent == nil {
		return nil
	}

	policy := &clusterv3.Cluster_PreconnectPolicy{}

	if pc.PerEndpointPercent != nil {
		policy.PerUpstreamPreconnectRatio = &wrapperspb.DoubleValue{
			Value: 0.01 * float64(*pc.PerEndpointPercent),
		}
	}

	if pc.PredictivePercent != nil {
		policy.PredictivePreconnectRatio = &wrapperspb.DoubleValue{
			Value: 0.01 * float64(*pc.PredictivePercent),
		}
	}

	return policy
}

func buildAddress(irEp *ir.DestinationEndpoint) *corev3.Address {
	if irEp.Path != nil {
		return &corev3.Address{
			Address: &corev3.Address_Pipe{
				Pipe: &corev3.Pipe{
					Path: *irEp.Path,
				},
			},
		}
	}
	return &corev3.Address{
		Address: &corev3.Address_SocketAddress{
			SocketAddress: &corev3.SocketAddress{
				Protocol: corev3.SocketAddress_TCP,
				Address:  irEp.Host,
				PortSpecifier: &corev3.SocketAddress_PortValue{
					PortValue: irEp.Port,
				},
			},
		},
	}
}

func buildBackandConnectionBufferLimitBytes(bc *ir.BackendConnection) *wrappers.UInt32Value {
	if bc != nil && bc.BufferLimitBytes != nil {
		return wrapperspb.UInt32(*bc.BufferLimitBytes)
	}

	return wrapperspb.UInt32(tcpClusterPerConnectionBufferLimitBytes)
}

type ExtraArgs struct {
	metrics       *ir.Metrics
	http1Settings *ir.HTTP1Settings
	http2Settings *ir.HTTP2Settings
	ipFamily      *egv1a1.IPFamily
	statName      *string
	extensionMgr  *extensionTypes.Manager
	// unstructuredRefs are the extension resources passed to the extension's PostClusterModifyHook
	// for the cluster being built. They are scoped to that cluster (see clusterExtensionResources),
	// not the whole route: route-level resources such as extensionRef filters are passed to every
	// cluster of the route, while a custom backend resource is only passed to the cluster built from
	// its own backendRef. ExtraArgs is shared across a route's clusters, so it must be set before
	// each cluster is built. Empty means the hook is not called.
	unstructuredRefs  []*unstructured.Unstructured
	logger            logging.Logger
	traffic           *ir.ClusterTrafficFeatures
	useClientProtocol *bool
	healthCheckLog    *ir.ProxyHealthCheckLog
	filterDFPTargets  bool
	filterDFPInternal bool
}

type clusterArgs interface {
	asClusterArgs(name string, settings []*ir.DestinationSetting, extras *ExtraArgs, metadata *ir.ResourceMetadata) *xdsClusterArgs
}

type UDPRouteTranslator struct {
	*ir.UDPRoute
}

func (route *UDPRouteTranslator) asClusterArgs(name string,
	settings []*ir.DestinationSetting,
	extra *ExtraArgs,
	metadata *ir.ResourceMetadata,
) *xdsClusterArgs {
	return &xdsClusterArgs{
		name:              name,
		settings:          settings,
		loadBalancer:      route.LoadBalancer,
		circuitBreaker:    route.CircuitBreaker,
		healthCheck:       route.HealthCheck,
		endpointType:      buildEndpointType(settings),
		metrics:           extra.metrics,
		dns:               route.DNS,
		ipFamily:          extra.ipFamily,
		metadata:          metadata,
		healthCheckLog:    extra.healthCheckLog,
		isRoute:           true,
		filterDFPTargets:  extra.filterDFPTargets,
		filterDFPInternal: extra.filterDFPInternal,
	}
}

type TCPRouteTranslator struct {
	*ir.TCPRoute
}

func (route *TCPRouteTranslator) asClusterArgs(name string,
	settings []*ir.DestinationSetting,
	extra *ExtraArgs,
	metadata *ir.ResourceMetadata,
) *xdsClusterArgs {
	return &xdsClusterArgs{
		name:              name,
		settings:          settings,
		loadBalancer:      route.LoadBalancer,
		proxyProtocol:     route.ProxyProtocol,
		circuitBreaker:    route.CircuitBreaker,
		tcpkeepalive:      route.TCPKeepalive,
		healthCheck:       route.HealthCheck,
		timeout:           route.Timeout.ClusterOnly(),
		endpointType:      buildEndpointType(settings),
		metrics:           extra.metrics,
		backendConnection: route.BackendConnection,
		dns:               route.DNS,
		ipFamily:          extra.ipFamily,
		metadata:          metadata,
		healthCheckLog:    extra.healthCheckLog,
		isRoute:           true,
		filterDFPTargets:  extra.filterDFPTargets,
		filterDFPInternal: extra.filterDFPInternal,
	}
}

type HTTPRouteTranslator struct {
	*ir.HTTPRoute
}

func (httpRoute *HTTPRouteTranslator) asClusterArgs(name string,
	settings []*ir.DestinationSetting,
	extra *ExtraArgs,
	metadata *ir.ResourceMetadata,
) *xdsClusterArgs {
	clusterArgs := &xdsClusterArgs{
		name:              name,
		settings:          settings,
		tSocket:           nil,
		endpointType:      buildEndpointType(settings),
		routeHostname:     httpRoute.Hostname,
		metrics:           extra.metrics,
		http1Settings:     extra.http1Settings,
		http2Settings:     extra.http2Settings,
		useClientProtocol: ptr.Deref(httpRoute.UseClientProtocol, false),
		ipFamily:          extra.ipFamily,
		metadata:          metadata,
		statName:          extra.statName,
		extensionMgr:      extra.extensionMgr,
		unstructuredRefs:  extra.unstructuredRefs,
		logger:            extra.logger,
		healthCheckLog:    extra.healthCheckLog,
		isRoute:           true,
		filterDFPTargets:  extra.filterDFPTargets,
		filterDFPInternal: extra.filterDFPInternal,
	}

	applyTraffic(clusterArgs, httpRoute.Traffic.ClusterFeatures())

	return clusterArgs
}

// BackendClusterTranslator implements clusterArgs for a merged backend cluster, shared across
// routes — so route-specific values are never used, but the shared gateway-level Traffic is.
type BackendClusterTranslator struct{}

func (BackendClusterTranslator) asClusterArgs(name string,
	settings []*ir.DestinationSetting,
	extra *ExtraArgs,
	metadata *ir.ResourceMetadata,
) *xdsClusterArgs {
	clusterArgs := &xdsClusterArgs{
		name:              name,
		settings:          settings,
		tSocket:           nil,
		endpointType:      buildEndpointType(settings),
		routeHostname:     "",
		metrics:           extra.metrics,
		http1Settings:     extra.http1Settings,
		http2Settings:     extra.http2Settings,
		useClientProtocol: ptr.Deref(extra.useClientProtocol, false),
		ipFamily:          extra.ipFamily,
		statName:          extra.statName,
		metadata:          metadata,
		extensionMgr:      extra.extensionMgr,
		unstructuredRefs:  extra.unstructuredRefs,
		logger:            extra.logger,
		healthCheckLog:    extra.healthCheckLog,
		isRoute:           true,
	}

	applyTraffic(clusterArgs, extra.traffic)

	return clusterArgs
}

func buildHTTP1Settings(opts *ir.HTTP1Settings) *corev3.Http1ProtocolOptions {
	http1Opts := &corev3.Http1ProtocolOptions{}
	if opts != nil {
		http1Opts.EnableTrailers = opts.EnableTrailers
		if opts.PreserveHeaderCase {
			preservecaseAny, _ := proto.ToAnyWithValidation(&preservecasev3.PreserveCaseFormatterConfig{})
			http1Opts.HeaderKeyFormat = &corev3.Http1ProtocolOptions_HeaderKeyFormat{
				HeaderFormat: &corev3.Http1ProtocolOptions_HeaderKeyFormat_StatefulFormatter{
					StatefulFormatter: &corev3.TypedExtensionConfig{
						Name:        "preserve_case",
						TypedConfig: preservecaseAny,
					},
				},
			}
		}
	}

	return http1Opts
}

func buildHTTP2Settings(opts *ir.HTTP2Settings) *corev3.Http2ProtocolOptions {
	if opts == nil {
		opts = &ir.HTTP2Settings{}
	}

	// defaults based on https://www.envoyproxy.io/docs/envoy/latest/configuration/best_practices/edge
	out := &corev3.Http2ProtocolOptions{
		InitialStreamWindowSize: &wrapperspb.UInt32Value{
			Value: ptr.Deref(opts.InitialStreamWindowSize, http2InitialStreamWindowSize),
		},
		InitialConnectionWindowSize: &wrapperspb.UInt32Value{
			Value: ptr.Deref(opts.InitialConnectionWindowSize, http2InitialConnectionWindowSize),
		},
	}

	if opts.MaxConcurrentStreams != nil {
		out.MaxConcurrentStreams = &wrapperspb.UInt32Value{
			Value: *opts.MaxConcurrentStreams,
		}
	}

	if opts.ResetStreamOnError != nil {
		out.OverrideStreamErrorOnInvalidHttpMessage = &wrapperspb.BoolValue{
			Value: *opts.ResetStreamOnError,
		}
	}

	if opts.ConnectionKeepalive != nil {
		keepalive := &corev3.KeepaliveSettings{}
		if opts.ConnectionKeepalive.Interval != nil {
			keepalive.Interval = durationpb.New(opts.ConnectionKeepalive.Interval.Duration)
		}
		if opts.ConnectionKeepalive.Timeout != nil {
			keepalive.Timeout = durationpb.New(opts.ConnectionKeepalive.Timeout.Duration)
		}
		if opts.ConnectionKeepalive.IntervalJitter != nil {
			keepalive.IntervalJitter = &xdstype.Percent{Value: float64(*opts.ConnectionKeepalive.IntervalJitter)}
		}
		if opts.ConnectionKeepalive.IdleInterval != nil {
			keepalive.ConnectionIdleInterval = durationpb.New(opts.ConnectionKeepalive.IdleInterval.Duration)
		}
		out.ConnectionKeepalive = keepalive
	}

	return out
}

// buildEndpointOverrideLoadBalancingPolicy builds the Envoy LoadBalancingPolicy for EndpointOverride
func buildEndpointOverrideLoadBalancingPolicy(loadBalancer *ir.LoadBalancer) (*clusterv3.LoadBalancingPolicy, error) {
	// Build override host sources from EndpointOverride
	overrideHostSources := make([]*override_hostv3.OverrideHost_OverrideHostSource, 0, len(loadBalancer.EndpointOverride.ExtractFrom))

	for _, source := range loadBalancer.EndpointOverride.ExtractFrom {
		overrideSource := &override_hostv3.OverrideHost_OverrideHostSource{}

		if source.Header != nil {
			overrideSource.Header = *source.Header
		}

		overrideHostSources = append(overrideHostSources, overrideSource)
	}

	// Determine fallback policy based on the configured load balancer type
	var fallbackType ir.LoadBalancerType
	switch {
	case loadBalancer.LeastRequest != nil:
		fallbackType = ir.LeastRequestLoadBalancer
	case loadBalancer.RoundRobin != nil:
		fallbackType = ir.RoundRobinLoadBalancer
	case loadBalancer.Random != nil:
		fallbackType = ir.RandomLoadBalancer
	case loadBalancer.ConsistentHash != nil:
		fallbackType = ir.ConsistentHashLoadBalancer
	case loadBalancer.BackendUtilization != nil:
		fallbackType = ir.BackendUtilizationLoadBalancer
	default:
		// Default to LeastRequest if no specific type is set
		fallbackType = ir.LeastRequestLoadBalancer
	}

	// Build fallback policy.
	var fallbackPolicy *clusterv3.LoadBalancingPolicy
	var err error
	if fallbackType == ir.BackendUtilizationLoadBalancer {
		fallbackPolicy, err = buildBackendUtilizationLoadBalancingPolicy(loadBalancer)
	} else {
		fallbackPolicy, err = buildFallbackLoadBalancingPolicy(fallbackType)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to build fallback policy: %w", err)
	}

	// Build override host policy
	overrideHostPolicy := &override_hostv3.OverrideHost{
		OverrideHostSources: overrideHostSources,
		FallbackPolicy:      fallbackPolicy,
	}

	typedOverrideHostPolicy, err := anypb.New(overrideHostPolicy)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal override host policy: %w", err)
	}

	return &clusterv3.LoadBalancingPolicy{
		Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
			TypedExtensionConfig: &corev3.TypedExtensionConfig{
				Name:        "envoy.load_balancing_policies.override_host",
				TypedConfig: typedOverrideHostPolicy,
			},
		}},
	}, nil
}

func buildBackendUtilizationLoadBalancingPolicy(loadBalancer *ir.LoadBalancer) (*clusterv3.LoadBalancingPolicy, error) {
	if loadBalancer == nil || loadBalancer.BackendUtilization == nil {
		return nil, fmt.Errorf("backend utilization load balancer config is required")
	}

	cswrr := &cswrrv3.ClientSideWeightedRoundRobin{}
	v := loadBalancer.BackendUtilization
	if v.BlackoutPeriod != nil && v.BlackoutPeriod.Duration > 0 {
		cswrr.BlackoutPeriod = durationpb.New(v.BlackoutPeriod.Duration)
	}
	if v.WeightExpirationPeriod != nil && v.WeightExpirationPeriod.Duration > 0 {
		cswrr.WeightExpirationPeriod = durationpb.New(v.WeightExpirationPeriod.Duration)
	}
	if v.WeightUpdatePeriod != nil && v.WeightUpdatePeriod.Duration > 0 {
		cswrr.WeightUpdatePeriod = durationpb.New(v.WeightUpdatePeriod.Duration)
	}
	if v.SlowStart != nil && v.SlowStart.Window != nil && v.SlowStart.Window.Duration > 0 {
		cswrr.SlowStartConfig = &commonv3.SlowStartConfig{
			SlowStartWindow: durationpb.New(v.SlowStart.Window.Duration),
		}
	}
	if v.ErrorUtilizationPenaltyPercent != nil {
		cswrr.ErrorUtilizationPenalty = wrapperspb.Float(float32(*v.ErrorUtilizationPenaltyPercent) / 100.0)
	}
	if len(v.MetricNamesForComputingUtilization) > 0 {
		cswrr.MetricNamesForComputingUtilization = append([]string(nil), v.MetricNamesForComputingUtilization...)
	}
	if v.OutOfBand != nil {
		cswrr.EnableOobLoadReport = wrapperspb.Bool(true)
		if v.OutOfBand.ReportingPeriod != nil {
			cswrr.OobReportingPeriod = durationpb.New(v.OutOfBand.ReportingPeriod.Duration)
		}
		if v.OutOfBand.Port != nil || v.OutOfBand.Authority != nil {
			oobConfig := &commonv3.OrcaOobReportingConfig{}
			if v.OutOfBand.Port != nil {
				oobConfig.PortValue = uint32(*v.OutOfBand.Port)
			}
			if v.OutOfBand.Authority != nil {
				oobConfig.Authority = *v.OutOfBand.Authority
			}
			cswrr.OobReportingConfig = oobConfig
		}
	}
	typedCSWRR, err := proto.ToAnyWithValidation(cswrr)
	if err != nil {
		return nil, err
	}
	cswrrPolicy := &clusterv3.LoadBalancingPolicy{
		Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
			TypedExtensionConfig: &corev3.TypedExtensionConfig{
				Name:        "envoy.load_balancing_policies.client_side_weighted_round_robin",
				TypedConfig: typedCSWRR,
			},
		}},
	}
	if len(loadBalancer.WeightedZones) == 0 {
		return cswrrPolicy, nil
	}

	// CSWRR has no LocalityLbConfig field, so wrap it in wrr_locality to honor
	// per-zone weights from the EDS ClusterLoadAssignment.
	wrrLocality := &wrr_localityv3.WrrLocality{
		EndpointPickingPolicy: cswrrPolicy,
	}
	typedWrrLocality, err := proto.ToAnyWithValidation(wrrLocality)
	if err != nil {
		return nil, err
	}
	return &clusterv3.LoadBalancingPolicy{
		Policies: []*clusterv3.LoadBalancingPolicy_Policy{{
			TypedExtensionConfig: &corev3.TypedExtensionConfig{
				Name:        "envoy.load_balancing_policies.wrr_locality",
				TypedConfig: typedWrrLocality,
			},
		}},
	}, nil
}

// buildFallbackLoadBalancingPolicy builds a fallback LoadBalancingPolicy for HostOverride
func buildFallbackLoadBalancingPolicy(fallbackType ir.LoadBalancerType) (*clusterv3.LoadBalancingPolicy, error) {
	switch fallbackType {
	case ir.LeastRequestLoadBalancer:
		fallbackPolicyAny, err := anypb.New(&least_requestv3.LeastRequest{})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal LeastRequest policy: %w", err)
		}
		return &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{
				{
					TypedExtensionConfig: &corev3.TypedExtensionConfig{
						Name:        "envoy.load_balancing_policies.least_request",
						TypedConfig: fallbackPolicyAny,
					},
				},
			},
		}, nil
	case ir.RoundRobinLoadBalancer:
		fallbackPolicyAny, err := anypb.New(&round_robinv3.RoundRobin{})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal RoundRobin policy: %w", err)
		}
		return &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{
				{
					TypedExtensionConfig: &corev3.TypedExtensionConfig{
						Name:        "envoy.load_balancing_policies.round_robin",
						TypedConfig: fallbackPolicyAny,
					},
				},
			},
		}, nil
	case ir.RandomLoadBalancer:
		fallbackPolicyAny, err := anypb.New(&randomv3.Random{})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal Random policy: %w", err)
		}
		return &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{
				{
					TypedExtensionConfig: &corev3.TypedExtensionConfig{
						Name:        "envoy.load_balancing_policies.random",
						TypedConfig: fallbackPolicyAny,
					},
				},
			},
		}, nil
	case ir.ConsistentHashLoadBalancer:
		fallbackPolicyAny, err := anypb.New(&maglevv3.Maglev{})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal Maglev policy: %w", err)
		}
		return &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{
				{
					TypedExtensionConfig: &corev3.TypedExtensionConfig{
						Name:        "envoy.load_balancing_policies.maglev",
						TypedConfig: fallbackPolicyAny,
					},
				},
			},
		}, nil
	case ir.BackendUtilizationLoadBalancer:
		fallbackPolicyAny, err := anypb.New(&cswrrv3.ClientSideWeightedRoundRobin{})
		if err != nil {
			return nil, fmt.Errorf("failed to marshal BackendUtilization policy: %w", err)
		}
		return &clusterv3.LoadBalancingPolicy{
			Policies: []*clusterv3.LoadBalancingPolicy_Policy{
				{
					TypedExtensionConfig: &corev3.TypedExtensionConfig{
						Name:        "envoy.load_balancing_policies.client_side_weighted_round_robin",
						TypedConfig: fallbackPolicyAny,
					},
				},
			},
		}, nil
	default:
		return nil, fmt.Errorf("unsupported fallback policy: %s", fallbackType)
	}
}
