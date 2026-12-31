// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	xdscore "github.com/cncf/xds/go/xds/core/v3"
	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	tls_inspectorv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/listener/tls_inspector/v3"
	connection_limitv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/connection_limit/v3"
	hcmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	tcpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/tcp_proxy/v3"
	udpv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/udp/udp_proxy/v3"
	early_header_mutationv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/early_header_mutation/header_mutation/v3"
	preservecasev3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/header_formatters/preserve_case/v3"
	customheaderv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/original_ip_detection/custom_header/v3"
	xffv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/http/original_ip_detection/xff/v3"
	uuidv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/request_id/uuid/v3"
	quicv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/quic/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	typev3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	protobuf "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	extensionTypes "github.com/envoyproxy/gateway/internal/extension/types"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/proto"
	xdsfilters "github.com/envoyproxy/gateway/internal/xds/filters"
)

const (
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/listener/v3/listener.proto#envoy-v3-api-field-config-listener-v3-listener-per-connection-buffer-limit-bytes
	tcpListenerPerConnectionBufferLimitBytes = 32768
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto#envoy-v3-api-field-config-core-v3-http2protocoloptions-max-concurrent-streams
	http2MaxConcurrentStreamsLimit = 100
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto#envoy-v3-api-field-config-core-v3-http2protocoloptions-initial-stream-window-size
	http2InitialStreamWindowSize = 65536 // 64 KiB
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto#envoy-v3-api-field-config-core-v3-http2protocoloptions-initial-connection-window-size
	http2InitialConnectionWindowSize = 1048576 // 1 MiB
	// https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/network/connection_limit/v3/connection_limit.proto
	networkConnectionLimit                    = "envoy.filters.network.connection_limit"
	defaultMaxAcceptConnectionsPerSocketEvent = 1
)

func http1ProtocolOptions(opts *ir.HTTP1Settings) *corev3.Http1ProtocolOptions {
	if opts == nil {
		return nil
	}
	if !opts.EnableTrailers && !opts.PreserveHeaderCase && opts.HTTP10 == nil && len(opts.IgnoredUpgradeTypes) == 0 {
		return nil
	}
	// If PreserveHeaderCase is true and EnableTrailers is false then setting the EnableTrailers field to false
	// is simply keeping it at its default value of "disabled".
	r := &corev3.Http1ProtocolOptions{
		EnableTrailers: opts.EnableTrailers,
	}
	if opts.PreserveHeaderCase {
		preservecaseAny, _ := proto.ToAnyWithValidation(&preservecasev3.PreserveCaseFormatterConfig{})
		r.HeaderKeyFormat = &corev3.Http1ProtocolOptions_HeaderKeyFormat{
			HeaderFormat: &corev3.Http1ProtocolOptions_HeaderKeyFormat_StatefulFormatter{
				StatefulFormatter: &corev3.TypedExtensionConfig{
					Name:        "preserve_case",
					TypedConfig: preservecaseAny,
				},
			},
		}
	}
	if opts.HTTP10 != nil {
		r.AcceptHttp_10 = true
		r.DefaultHostForHttp_10 = ptr.Deref(opts.HTTP10.DefaultHost, "")
	}
	if len(opts.IgnoredUpgradeTypes) > 0 {
		matchers := make([]*matcherv3.StringMatcher, 0, len(opts.IgnoredUpgradeTypes))
		for _, m := range opts.IgnoredUpgradeTypes {
			matchers = append(matchers, buildXdsStringMatcher(m))
		}
		r.IgnoreHttp_11Upgrade = matchers
	}
	return r
}

func http2ProtocolOptions(opts *ir.HTTP2Settings) *corev3.Http2ProtocolOptions {
	if opts == nil {
		opts = &ir.HTTP2Settings{}
	}

	out := &corev3.Http2ProtocolOptions{
		MaxConcurrentStreams: &wrapperspb.UInt32Value{
			Value: ptr.Deref(opts.MaxConcurrentStreams, http2MaxConcurrentStreamsLimit),
		},
		InitialStreamWindowSize: &wrapperspb.UInt32Value{
			Value: ptr.Deref(opts.InitialStreamWindowSize, http2InitialStreamWindowSize),
		},
		InitialConnectionWindowSize: &wrapperspb.UInt32Value{
			Value: ptr.Deref(opts.InitialConnectionWindowSize, http2InitialConnectionWindowSize),
		},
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
			keepalive.IntervalJitter = &typev3.Percent{Value: float64(*opts.ConnectionKeepalive.IntervalJitter)}
		}
		if opts.ConnectionKeepalive.IdleInterval != nil {
			keepalive.ConnectionIdleInterval = durationpb.New(opts.ConnectionKeepalive.IdleInterval.Duration)
		}
		out.ConnectionKeepalive = keepalive
	}

	return out
}

// xffNumTrustedHops returns the number of hops to be configured in proxy
// Need to decrement number of hops configured by EGW user by 1 for backward compatibility
// See for more: https://github.com/envoyproxy/envoy/issues/34241
func xffNumTrustedHops(clientIPDetection *ir.ClientIPDetectionSettings) uint32 {
	if clientIPDetection != nil && clientIPDetection.XForwardedFor != nil &&
		clientIPDetection.XForwardedFor.NumTrustedHops != nil && *clientIPDetection.XForwardedFor.NumTrustedHops > 0 {
		return *clientIPDetection.XForwardedFor.NumTrustedHops - 1
	}
	return 0
}

func originalIPDetectionExtensions(clientIPDetection *ir.ClientIPDetectionSettings) []*corev3.TypedExtensionConfig {
	// Return early if settings are nil
	if clientIPDetection == nil {
		return nil
	}

	var extensionConfig []*corev3.TypedExtensionConfig

	// Custom header extension
	if clientIPDetection.CustomHeader != nil {
		var rejectWithStatus *typev3.HttpStatus
		if ptr.Deref(clientIPDetection.CustomHeader.FailClosed, false) {
			rejectWithStatus = &typev3.HttpStatus{Code: typev3.StatusCode_Forbidden}
		}

		customHeaderConfigAny, _ := proto.ToAnyWithValidation(&customheaderv3.CustomHeaderConfig{
			HeaderName:       clientIPDetection.CustomHeader.Name,
			RejectWithStatus: rejectWithStatus,

			AllowExtensionToSetAddressAsTrusted: true,
		})

		extensionConfig = append(extensionConfig, &corev3.TypedExtensionConfig{
			Name:        "envoy.extensions.http.original_ip_detection.custom_header",
			TypedConfig: customHeaderConfigAny,
		})
	} else if clientIPDetection.XForwardedFor != nil {
		var xffHeaderConfigAny *anypb.Any
		skipXffAppend := ptr.Deref(clientIPDetection.XForwardedFor.DisableXForwardedForAppend, false)
		if clientIPDetection.XForwardedFor.TrustedCIDRs != nil {
			trustedCidrs := make([]*corev3.CidrRange, 0)
			for _, cidr := range clientIPDetection.XForwardedFor.TrustedCIDRs {
				ip, nw, _ := net.ParseCIDR(string(cidr))
				prefixLen, _ := nw.Mask.Size()
				trustedCidrs = append(trustedCidrs, &corev3.CidrRange{
					AddressPrefix: ip.String(),
					PrefixLen:     wrapperspb.UInt32(uint32(prefixLen)),
				})
			}
			xffHeaderConfigAny, _ = proto.ToAnyWithValidation(&xffv3.XffConfig{
				XffTrustedCidrs: &xffv3.XffTrustedCidrs{
					Cidrs: trustedCidrs,
				},
				SkipXffAppend: wrapperspb.Bool(skipXffAppend),
			})
		} else if clientIPDetection.XForwardedFor.NumTrustedHops != nil {
			xffHeaderConfigAny, _ = proto.ToAnyWithValidation(&xffv3.XffConfig{
				XffNumTrustedHops: xffNumTrustedHops(clientIPDetection),
				SkipXffAppend:     wrapperspb.Bool(skipXffAppend),
			})
		}
		extensionConfig = append(extensionConfig, &corev3.TypedExtensionConfig{
			Name:        "envoy.extensions.http.original_ip_detection.xff",
			TypedConfig: xffHeaderConfigAny,
		})
	}

	return extensionConfig
}

// buildXdsTCPListener creates a xds Listener resource
func (t *Translator) buildXdsTCPListener(
	listenerDetails *ir.CoreListenerDetails,
	keepalive *ir.TCPKeepalive,
	connection *ir.ClientConnection,
	timeout *ir.ClientTimeout,
	accesslog *ir.AccessLog,
) (*listenerv3.Listener, error) {
	socketOptions := buildTCPSocketOptions(keepalive)
	al, err := buildXdsAccessLog(accesslog, ir.ProxyAccessLogTypeListener)
	if err != nil {
		return nil, err
	}
	bufferLimitBytes := buildPerConnectionBufferLimitBytes(connection)
	maxAcceptPerSocketEvent := buildMaxAcceptPerSocketEvent(connection)
	listener := &listenerv3.Listener{
		Name: xdsListenerName(
			listenerDetails.Name, listenerDetails.ExternalPort,
			corev3.SocketAddress_TCP, t.xdsNameSchemeV2()),
		AccessLog:                            al,
		SocketOptions:                        socketOptions,
		PerConnectionBufferLimitBytes:        bufferLimitBytes,
		MaxConnectionsToAcceptPerSocketEvent: maxAcceptPerSocketEvent,
		DrainType:                            t.listenerDrainType,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Protocol: corev3.SocketAddress_TCP,
					Address:  listenerDetails.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{
						PortValue: listenerDetails.Port,
					},
				},
			},
		},
	}

	if listenerDetails.IPFamily != nil && *listenerDetails.IPFamily == egv1a1.DualStack {
		socketAddress := listener.Address.GetSocketAddress()
		socketAddress.Ipv4Compat = true
	}

	if timeout != nil && timeout.TCP != nil && timeout.TCP.ConnectionInspectionTimeout != nil {
		listener.ListenerFiltersTimeout = durationpb.New(timeout.TCP.ConnectionInspectionTimeout.Duration)
	}

	return listener, nil
}

// buildListenerDrainType returns the drain type of the TCP listeners. UDP listeners are left
// alone because the UDP proxy does not drain sessions, so the drain type has no effect on them.
//
// MODIFY_ONLY keeps /healthcheck/fail from drain-closing every connection at once, which would
// bypass the gradual drain strategy. It is only used with the gradual strategy because changing
// the drain type replaces the listeners and drains their connections, which must not happen on
// existing proxies when upgrading with the default strategy.
func buildListenerDrainType(strategy egv1a1.DrainStrategy) listenerv3.Listener_DrainType {
	if strategy == egv1a1.DrainStrategyGradual {
		return listenerv3.Listener_MODIFY_ONLY
	}
	return listenerv3.Listener_DEFAULT
}

// xdsListenerName returns the name of the xDS listener in two formats:
// 1. "tcp-80" if xdsNameSchemeV2 is true.
// 2. "default/gateway-1/http" if xdsNameSchemeV2 is false.
// The second format can cause unnecessary listener drains and will be removed in the future.
// https://github.com/envoyproxy/gateway/issues/6534
func xdsListenerName(name string, externalPort uint32, protocol corev3.SocketAddress_Protocol, xdsNameSchemeV2 bool) string {
	if xdsNameSchemeV2 {
		protocolType := "tcp"
		if protocol == corev3.SocketAddress_UDP {
			protocolType = "udp"
		}
		return fmt.Sprintf("%s-%d", protocolType, externalPort)
	}

	return name
}

func buildPerConnectionBufferLimitBytes(connection *ir.ClientConnection) *wrapperspb.UInt32Value {
	if connection != nil && connection.BufferLimitBytes != nil {
		return wrapperspb.UInt32(*connection.BufferLimitBytes)
	}
	return wrapperspb.UInt32(tcpListenerPerConnectionBufferLimitBytes)
}

func buildMaxAcceptPerSocketEvent(connection *ir.ClientConnection) *wrapperspb.UInt32Value {
	if connection == nil || connection.MaxAcceptPerSocketEvent == nil {
		return wrapperspb.UInt32(defaultMaxAcceptConnectionsPerSocketEvent)
	}
	if *connection.MaxAcceptPerSocketEvent == 0 {
		return nil
	}
	return wrapperspb.UInt32(*connection.MaxAcceptPerSocketEvent)
}

// buildXdsQuicListener creates a xds Listener resource for quic
func (t *Translator) buildXdsQuicListener(
	listenerDetails *ir.CoreListenerDetails,
	ipFamily *egv1a1.IPFamily,
	accesslog *ir.AccessLog,
) (*listenerv3.Listener, error) {
	log, err := buildXdsAccessLog(accesslog, ir.ProxyAccessLogTypeListener)
	if err != nil {
		return nil, err
	}
	// Keep the listener name compatible with the old naming scheme
	listenerName := listenerDetails.Name + "-quic"
	if t.xdsNameSchemeV2() {
		listenerName = xdsListenerName(listenerDetails.Name, listenerDetails.ExternalPort, corev3.SocketAddress_UDP, true)
	}
	xdsListener := &listenerv3.Listener{
		Name:      listenerName,
		AccessLog: log,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Protocol: corev3.SocketAddress_UDP,
					Address:  listenerDetails.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{
						PortValue: listenerDetails.Port,
					},
				},
			},
		},
		UdpListenerConfig: &listenerv3.UdpListenerConfig{
			DownstreamSocketConfig: &corev3.UdpSocketConfig{},
			QuicOptions:            &listenerv3.QuicProtocolOptions{},
		},
		// Remove /healthcheck/fail from endpoints that trigger a drain of listeners for better control
		// over the drain process while still allowing the healthcheck to be failed during pod shutdown.
		DrainType: listenerv3.Listener_MODIFY_ONLY,
	}

	if ipFamily != nil && *ipFamily == egv1a1.DualStack {
		socketAddress := xdsListener.Address.GetSocketAddress()
		socketAddress.Ipv4Compat = true
	}

	return xdsListener, nil
}

// addHCMToXDSListener adds a HCM filter to the listener's filter chain, and adds
// all the necessary HTTP filters to that HCM.
//
//   - If tls is not enabled, a HCM filter is added to the Listener's default TCP filter chain.
//     All the ir HTTP Listeners on the same address + port combination share the
//     same HCM + HTTP filters.
//   - If tls is enabled, a new TCP filter chain is created and added to the listener.
//     A HCM filter is added to the new TCP filter chain.
//     The newly created TCP filter chain is configured with a filter chain match to
//     match the server names(SNI) based on the listener's hostnames.
func (t *Translator) addHCMToXDSListener(
	xdsListener *listenerv3.Listener,
	irListener *ir.HTTPListener,
	accesslog *ir.AccessLog,
	tracing *ir.Tracing,
	http3Listener bool,
	connection *ir.ClientConnection,
	certResolutions map[string]*tlsv3.SdsSecretConfig,
) error {
	al, err := buildXdsAccessLog(accesslog, ir.ProxyAccessLogTypeRoute)
	if err != nil {
		return err
	}

	hcmTracing, err := buildHCMTracing(tracing)
	if err != nil {
		return err
	}

	// HTTP filter configuration
	// Client IP detection
	useRemoteAddress := true
	originalIPDetectionExtensions := originalIPDetectionExtensions(irListener.ClientIPDetection)
	if originalIPDetectionExtensions != nil {
		useRemoteAddress = false
	}
	statPrefix := hcmStatPrefix(irListener, t.xdsNameSchemeV2())
	mgr := &hcmv3.HttpConnectionManager{
		AccessLog:  al,
		CodecType:  hcmv3.HttpConnectionManager_AUTO,
		StatPrefix: statPrefix,
		RouteSpecifier: &hcmv3.HttpConnectionManager_Rds{
			Rds: &hcmv3.Rds{
				ConfigSource: makeConfigSource(),
				// Configure route name to be found via RDS.
				RouteConfigName: routeConfigName(irListener, t.xdsNameSchemeV2()),
			},
		},
		HttpProtocolOptions: http1ProtocolOptions(irListener.HTTP1),
		// Hide the Envoy proxy in the Server header by default
		ServerHeaderTransformation: hcmv3.HttpConnectionManager_PASS_THROUGH,
		// Add HTTP2 protocol options
		// Set it by default to also support HTTP1.1 to HTTP2 Upgrades
		Http2ProtocolOptions: http2ProtocolOptions(irListener.HTTP2),
		// https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_conn_man/headers#x-forwarded-for
		UseRemoteAddress:              &wrapperspb.BoolValue{Value: useRemoteAddress},
		OriginalIpDetectionExtensions: originalIPDetectionExtensions,
		// normalize paths according to RFC 3986
		NormalizePath:                &wrapperspb.BoolValue{Value: true},
		MergeSlashes:                 irListener.Path.MergeSlashes,
		PathWithEscapedSlashesAction: translateEscapePath(irListener.Path.EscapedSlashesAction),
		CommonHttpProtocolOptions: &corev3.HttpProtocolOptions{
			HeadersWithUnderscoresAction: buildHeadersWithUnderscoresAction(irListener.Headers),
		},
		Tracing:                       hcmTracing,
		ForwardClientCertDetails:      buildForwardClientCertDetailsAction(irListener.Headers),
		EarlyHeaderMutationExtensions: buildEarlyHeaderMutation(irListener.Headers),
		RequestIdExtension:            buildRequestIDExtension(irListener.RequestID),
	}

	// Normalize the Host/Authority header if configured.
	if irListener.Host != nil {
		mgr.StripTrailingHostDot = irListener.Host.StripTrailingHostDot
	}

	// Set the maximum request headers size if configured.
	if h := irListener.Headers; h != nil && h.MaxRequestHeadersKB != nil {
		mgr.MaxRequestHeadersKb = wrapperspb.UInt32(*h.MaxRequestHeadersKB)
	}

	// Set the :scheme header to match the upstream transport protocol (http/https) if configured.
	// This ensures the correct scheme is sent to backends using TLS when enabled.
	if irListener.MatchBackendScheme {
		mgr.SchemeHeaderTransformation = &corev3.SchemeHeaderTransformation{
			MatchUpstream: true,
		}
	}

	// Set forward_proto_config to infer the x-forwarded-proto header from the PROXY protocol
	// destination port. Requires the PROXY protocol listener filter to be enabled, which is added
	// from the same irListener.ProxyProtocol field.
	if irListener.ProxyProtocol != nil && irListener.ProxyProtocol.ForwardProto != nil {
		fpc := irListener.ProxyProtocol.ForwardProto
		mgr.ForwardProtoConfig = &hcmv3.ForwardProtoConfig{
			HttpsDestinationPorts: fpc.HTTPSDestinationPorts,
			HttpDestinationPorts:  fpc.HTTPDestinationPorts,
		}
	}

	if requestID := ptr.Deref(irListener.Headers, ir.HeaderSettings{}).RequestID; requestID != nil {
		switch *requestID {
		case ir.RequestIDActionPreserveOrGenerate:
			mgr.GenerateRequestId = wrapperspb.Bool(true)
			mgr.PreserveExternalRequestId = true
		case ir.RequestIDActionPreserve:
			mgr.GenerateRequestId = wrapperspb.Bool(false)
			mgr.PreserveExternalRequestId = true
		case ir.RequestIDActionDisable:
			mgr.GenerateRequestId = wrapperspb.Bool(false)
			mgr.PreserveExternalRequestId = false
		case ir.RequestIDActionGenerate:
			mgr.GenerateRequestId = wrapperspb.Bool(true)
			mgr.PreserveExternalRequestId = false
		}
	}

	if mgr.ForwardClientCertDetails == hcmv3.HttpConnectionManager_APPEND_FORWARD || mgr.ForwardClientCertDetails == hcmv3.HttpConnectionManager_SANITIZE_SET {
		mgr.SetCurrentClientCertDetails = buildSetCurrentClientCertDetails(irListener.Headers)
	}

	if irListener.Timeout != nil && irListener.Timeout.HTTP != nil {
		if irListener.Timeout.HTTP.RequestReceivedTimeout != nil {
			mgr.RequestTimeout = durationpb.New(irListener.Timeout.HTTP.RequestReceivedTimeout.Duration)
		}

		if irListener.Timeout.HTTP.RequestHeadersReceivedTimeout != nil {
			mgr.RequestHeadersTimeout = durationpb.New(irListener.Timeout.HTTP.RequestHeadersReceivedTimeout.Duration)
		}

		if irListener.Timeout.HTTP.IdleTimeout != nil {
			mgr.CommonHttpProtocolOptions.IdleTimeout = durationpb.New(irListener.Timeout.HTTP.IdleTimeout.Duration)
		}

		if irListener.Timeout.HTTP.StreamIdleTimeout != nil {
			mgr.StreamIdleTimeout = durationpb.New(irListener.Timeout.HTTP.StreamIdleTimeout.Duration)
		}
	}

	// Add the proxy protocol filter if needed
	patchProxyProtocolFilter(xdsListener, irListener.ProxyProtocol)

	// Add gRPC specific filters if needed
	if irListener.GRPC != nil {
		if ptr.Deref(irListener.GRPC.EnableGRPCWeb, false) {
			mgr.HttpFilters = append(mgr.HttpFilters, xdsfilters.GRPCWeb)
		}
		if ptr.Deref(irListener.GRPC.EnableGRPCStats, false) {
			mgr.HttpFilters = append(mgr.HttpFilters, xdsfilters.GRPCStats)
		}
	}

	if http3Listener {
		mgr.CodecType = hcmv3.HttpConnectionManager_HTTP3
		mgr.Http3ProtocolOptions = &corev3.Http3ProtocolOptions{}
	}
	// Add HTTP filters to the HCM, the filters have already been sorted in the
	// correct order in the patchHCMWithFilters function.
	if err := t.patchHCMWithFilters(mgr, irListener, accesslog); err != nil {
		return err
	}

	var filters []*listenerv3.Filter

	if connection != nil && connection.ConnectionLimit != nil {
		connLimit := connection.ConnectionLimit
		if connLimit.MaxConnectionDuration != nil {
			mgr.CommonHttpProtocolOptions.MaxConnectionDuration = durationpb.New(connLimit.MaxConnectionDuration.Duration)
			mgr.Http1SafeMaxConnectionDuration = !ptr.Deref(irListener.HTTP1, ir.HTTP1Settings{}).DisableSafeMaxConnectionDuration
			if connLimit.MaxConnectionDurationJitter != nil {
				mgr.CommonHttpProtocolOptions.MaxConnectionDurationJitter = &typev3.Percent{
					Value: float64(*connLimit.MaxConnectionDurationJitter),
				}
			}
		}
		if connLimit.MaxRequestsPerConnection != nil {
			mgr.CommonHttpProtocolOptions.MaxRequestsPerConnection = wrapperspb.UInt32(*connLimit.MaxRequestsPerConnection)
		}
		if connLimit.MaxStreamDuration != nil {
			mgr.CommonHttpProtocolOptions.MaxStreamDuration = durationpb.New(connLimit.MaxStreamDuration.Duration)
		}

		if connLimit.Value != nil {
			cl := buildConnectionLimitFilter(statPrefix, connection)
			if clf, err := toNetworkFilter(networkConnectionLimit, cl); err == nil {
				filters = append(filters, clf)
			} else {
				return err
			}
		}
	}

	if mgrf, err := toNetworkFilter(wellknown.HTTPConnectionManager, mgr); err == nil {
		filters = append(filters, mgrf)
	} else {
		return err
	}

	filterChain := &listenerv3.FilterChain{
		Name:    httpsListenerFilterChainName(irListener),
		Filters: filters,
	}

	if irListener.Timeout != nil && irListener.Timeout.TCP != nil && irListener.Timeout.TCP.TLSHandshakeTimeout != nil {
		filterChain.TransportSocketConnectTimeout = durationpb.New(irListener.Timeout.TCP.TLSHandshakeTimeout.Duration)
	}

	if irListener.TLS != nil {
		var tSocket *corev3.TransportSocket

		if http3Listener {
			tSocket, err = buildDownstreamQUICTransportSocket(irListener.TLS, certResolutions)
		} else {
			config := irListener.TLS.DeepCopy()
			// If the listener has overlapping TLS config with other listeners, we need to disable HTTP/2
			// to avoid the HTTP/2 Connection Coalescing issue (see https://gateway-api.sigs.k8s.io/geps/gep-3567/)
			// Note: if ALPN is explicitly set by the user using ClientTrafficPolicy, we keep it as is
			if irListener.TLSOverlaps && config.ALPNProtocols == nil {
				config.ALPNProtocols = []string{"http/1.1"}
			}
			tSocket, err = buildXdsDownstreamTLSSocket(config, certResolutions)
		}
		if err != nil {
			return err
		}
		filterChain.TransportSocket = tSocket

		if err := addServerNamesMatch(xdsListener, filterChain, irListener.Hostnames, irListener.TLS.Fingerprints); err != nil {
			return err
		}
		// QUIC always negotiates h3, so the configured ALPN list only applies to TCP.
		if !http3Listener {
			if err := addALPNMatch(xdsListener, filterChain, irListener.TLS.ALPNProtocols, irListener.TLS.Fingerprints); err != nil {
				return err
			}
		}
		xdsListener.FilterChains = append(xdsListener.FilterChains, filterChain)
	} else {
		// Add the HTTP filter chain as the default filter chain
		// Make sure one does not exist
		if xdsListener.DefaultFilterChain != nil {
			return errors.New("default filter chain already exists")
		}
		filterChain.Name = httpListenerDefaultFilterChainName(irListener, t.xdsNameSchemeV2())
		xdsListener.DefaultFilterChain = filterChain
	}

	return nil
}

func hcmStatPrefix(irListener *ir.HTTPListener, nameSchemeV2 bool) string {
	statPrefix := "http"
	if irListener.TLS != nil {
		statPrefix = "https"
	}

	if nameSchemeV2 {
		return fmt.Sprintf("%s-%d", statPrefix, irListener.ExternalPort)
	}
	return fmt.Sprintf("%s-%d", statPrefix, irListener.Port)
}

// use the same name for the route config as the filter chain name, as they're 1:1 mapping.
func routeConfigName(irListener *ir.HTTPListener, nameSchemeV2 bool) string {
	if irListener.TLS != nil {
		return httpsListenerFilterChainName(irListener)
	}
	return httpListenerDefaultFilterChainName(irListener, nameSchemeV2)
}

// port value is used for the default filter chain name for HTTP listeners, as multiple HTTP listeners are merged into
// one filter chain.
func httpListenerDefaultFilterChainName(irListener *ir.HTTPListener, nameSchemeV2 bool) string {
	if nameSchemeV2 {
		return fmt.Sprint("http-", irListener.ExternalPort)
	}
	// For backward compatibility, we use the listener name as the filter chain name.
	return irListener.Name
}

// irListener name is used as the filter chain name for HTTPS listener, as HTTPS Listener is 1:1 mapping to the filter chain.
// The Gateway API layer ensures that each listener has a unique combination of hostname and port.
func httpsListenerFilterChainName(irListener *ir.HTTPListener) string {
	return irListener.Name
}

// irRoute name is used as the filter chain name for TLS listener, as TLSRoute is 1:1 mapping to the filter chain.
func tlsListenerFilterChainName(irRoute *ir.TCPRoute) string {
	return irRoute.Name
}

func buildEarlyHeaderMutation(headers *ir.HeaderSettings) []*corev3.TypedExtensionConfig {
	if headers == nil {
		return nil
	}

	mutations := buildHeaderMutationRules(headers.EarlyRequestHeaderMutations)
	if len(mutations) == 0 {
		return nil
	}

	earlyHeaderMutationAny, _ := proto.ToAnyWithValidation(&early_header_mutationv3.HeaderMutation{
		Mutations: mutations,
	})

	return []*corev3.TypedExtensionConfig{
		{
			Name:        "envoy.http.early_header_mutation.header_mutation",
			TypedConfig: earlyHeaderMutationAny,
		},
	}
}

func addServerNamesMatch(xdsListener *listenerv3.Listener, filterChain *listenerv3.FilterChain, hostnames []string, fingerprints []ir.TLSFingerprintType) error {
	if xdsListener == nil {
		return nil
	}

	// Add filter chain match only if SNI is not a pure wildcard
	hasSNIs := len(hostnames) > 0 && hostnames[0] != "*"
	if hasSNIs {
		filterChain.FilterChainMatch = &listenerv3.FilterChainMatch{
			ServerNames: hostnames,
		}
	}

	isQUICListener := xdsListener.GetAddress() != nil &&
		xdsListener.GetAddress().GetSocketAddress() != nil &&
		xdsListener.GetAddress().GetSocketAddress().GetProtocol() == corev3.SocketAddress_UDP

	// Envoy’s QUIC stack parses SNI itself, so filter_chain_match.server_names works without TLS Inspector.
	// TLS Inspector is a TCP listener filter: Envoy rejects a UDP listener that has one, and it cannot
	// fingerprint QUIC handshakes, so it is only added to TCP/TLS listeners, with or without fingerprinting.
	if !isQUICListener && (len(fingerprints) > 0 || hasSNIs) {
		if err := addXdsTLSInspectorFilter(xdsListener, fingerprints); err != nil {
			return err
		}
	}

	return nil
}

// addALPNMatch makes an HTTPS filter chain accept only clients that offer one of the
// configured ALPN protocols, when that list leaves out HTTP/1.x.
//
// The ALPN list of the TLS context is only a preference: when a client offers none of the
// listed protocols, or sends no ALPN at all, the handshake still succeeds without ALPN and
// the HTTP connection manager serves the request as HTTP/1.1. Matching on the ALPN of the
// ClientHello closes those connections instead.
//
// A list that includes HTTP/1.x is left alone, because HTTP/1.1 clients are not required to
// send ALPN, and an application_protocols match also rejects every connection without it.
// HTTP/2 over TLS, in contrast, must be negotiated with ALPN (RFC 9113, section 3.3).
func addALPNMatch(xdsListener *listenerv3.Listener, filterChain *listenerv3.FilterChain, alpnProtocols []string, fingerprints []ir.TLSFingerprintType) error {
	if xdsListener == nil || !alpnExcludesHTTP1(alpnProtocols) {
		return nil
	}

	if filterChain.FilterChainMatch == nil {
		filterChain.FilterChainMatch = &listenerv3.FilterChainMatch{}
	}
	filterChain.FilterChainMatch.ApplicationProtocols = slices.Clone(alpnProtocols)

	// The TLS Inspector reads the ALPN protocols offered in the ClientHello.
	return addXdsTLSInspectorFilter(xdsListener, fingerprints)
}

// alpnExcludesHTTP1 reports whether an ALPN list was configured and it allows neither
// HTTP/1.1 nor HTTP/1.0. A nil list means ALPN is not configured, and an empty list
// means ALPN is disabled.
func alpnExcludesHTTP1(alpnProtocols []string) bool {
	if len(alpnProtocols) == 0 {
		return false
	}
	return !slices.ContainsFunc(alpnProtocols, func(p string) bool {
		return p == string(egv1a1.HTTPProtocolVersion1_1) || p == string(egv1a1.HTTPProtocolVersion1_0)
	})
}

// findXdsHTTPRouteConfigName finds the name of the route config associated with the
// http connection manager within the default filter chain and returns an empty string if
// not found.
func findXdsHTTPRouteConfigName(xdsListener *listenerv3.Listener) string {
	if xdsListener == nil || xdsListener.DefaultFilterChain == nil || xdsListener.DefaultFilterChain.Filters == nil {
		return ""
	}

	for _, filter := range xdsListener.DefaultFilterChain.Filters {
		if filter.Name == wellknown.HTTPConnectionManager {
			m := new(hcmv3.HttpConnectionManager)
			if err := filter.GetTypedConfig().UnmarshalTo(m); err != nil {
				return ""
			}
			rds := m.GetRds()
			if rds == nil {
				return ""
			}
			return rds.GetRouteConfigName()
		}
	}
	return ""
}

func hasHCMInDefaultFilterChain(xdsListener *listenerv3.Listener) bool {
	if xdsListener == nil || xdsListener.DefaultFilterChain == nil || xdsListener.DefaultFilterChain.Filters == nil {
		return false
	}
	for _, filter := range xdsListener.DefaultFilterChain.Filters {
		if filter.Name == wellknown.HTTPConnectionManager {
			return true
		}
	}
	return false
}

func (t *Translator) addXdsTCPFilterChain(
	xdsListener *listenerv3.Listener, tcpListener *ir.TCPListener, irRoute *ir.TCPRoute,
	clusterName string, accesslog *ir.AccessLog,
	certResolutions map[string]*tlsv3.SdsSecretConfig,
) error {
	if irRoute == nil {
		return errors.New("tcp listener is nil")
	}

	var snis []string
	if irRoute.TLS != nil && irRoute.TLS.TLSInspectorConfig != nil {
		snis = irRoute.TLS.TLSInspectorConfig.SNIs
	}
	if len(snis) == 0 {
		// Fall back to the Gateway listener hostname. Multiple listeners can share one xDS
		// listener (an HTTPS and a TLS listener on the same port, for example), and Envoy NACKs
		// a listener whose filter chains do not all have a distinct match. The hostnames are
		// already unique here: the Gateway API layer marks a listener Conflicted when another
		// listener on the same port resolves to the same SNI, so it never reaches the IR.
		snis = tcpListener.Hostnames
	}

	isTLSPassthrough := len(snis) > 0 || (irRoute.TLS != nil && irRoute.TLS.TLSInspectorConfig != nil)
	isTLSTerminate := irRoute.TLS != nil && irRoute.TLS.Terminate != nil
	statPrefix := ptr.Deref(irRoute.StatName, "")
	if statPrefix == "" {
		statPrefix = "tcp"
		if isTLSPassthrough {
			statPrefix = "tls-passthrough"
		}

		if isTLSTerminate {
			statPrefix = "tls-terminate"
		}

		// Append port to the statPrefix.
		statPrefix = strings.Join([]string{statPrefix, strconv.Itoa(int(xdsListener.Address.GetSocketAddress().GetPortValue()))}, "-")
	}

	filterChain, err := buildTCPFilterChain(
		irRoute,
		clusterName,
		statPrefix,
		accesslog,
		tcpListener.Timeout,
		tcpListener.Connection,
		apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverProtection),
		apihelpers.IsRuntimeFlagEnabled(t.RuntimeFlags, egv1a1.DynamicResolverInternalProtection),
	)
	if err != nil {
		return err
	}

	var fingerprints []ir.TLSFingerprintType
	if tcpListener.TLS != nil {
		fingerprints = tcpListener.TLS.Fingerprints
	}

	if err := addServerNamesMatch(xdsListener, filterChain, snis, fingerprints); err != nil {
		return err
	}

	// The SNI dynamic forward proxy relies on the SNI extracted by the tls_inspector listener
	// filter, so ensure it is present even when no explicit SNI hostnames are configured for matching.
	if isSNIDynamicForwardProxyRoute(irRoute) {
		if err := addXdsTLSInspectorFilter(xdsListener, nil); err != nil {
			return err
		}
	}

	if isTLSTerminate {

		tSocket, err := buildXdsDownstreamTLSSocket(irRoute.TLS.Terminate, certResolutions)
		if err != nil {
			return err
		}
		filterChain.TransportSocket = tSocket
	}

	xdsListener.FilterChains = append(xdsListener.FilterChains, filterChain)

	return nil
}

func buildTCPFilterChain(
	irRoute *ir.TCPRoute,
	clusterName string,
	statPrefix string,
	accesslog *ir.AccessLog,
	timeout *ir.ClientTimeout,
	connection *ir.ClientConnection,
	filterTargets bool,
	filterInternal bool,
) (*listenerv3.FilterChain, error) {
	var filters []*listenerv3.Filter

	al, err := buildXdsAccessLog(accesslog, ir.ProxyAccessLogTypeRoute)
	if err != nil {
		return nil, err
	}

	if authzFilter, err := buildTCPRBACFilter(statPrefix, irRoute.Authorization); err != nil {
		return nil, err
	} else if authzFilter != nil {
		filters = append(filters, authzFilter)
	}

	// Connection limit (if configured)
	if connection != nil && connection.ConnectionLimit != nil && connection.ConnectionLimit.Value != nil {
		cl := buildConnectionLimitFilter(statPrefix, connection)
		if clf, err := toNetworkFilter(networkConnectionLimit, cl); err == nil {
			filters = append(filters, clf)
		} else {
			return nil, err
		}
	}

	// SNI based dynamic forward proxy: deny loopback SNIs, then resolve the upstream host from the
	// SNI extracted by the tls_inspector listener filter. Both filters run before the tcp_proxy.
	if isSNIDynamicForwardProxyRoute(irRoute) {
		loopbackRBAC, err := buildDFPLoopbackNetworkRBAC(statPrefix)
		if err != nil {
			return nil, err
		}
		filters = append(filters, loopbackRBAC)

		sniDFP, err := buildSNIDynamicForwardProxyFilter(irRoute, filterTargets, filterInternal)
		if err != nil {
			return nil, err
		}
		filters = append(filters, sniDFP)
	}

	// TCP proxy last
	mgr := &tcpv3.TcpProxy{
		AccessLog:  al,
		StatPrefix: statPrefix,
		ClusterSpecifier: &tcpv3.TcpProxy_Cluster{
			Cluster: clusterName,
		},
		HashPolicy: buildTCPProxyHashPolicy(irRoute.LoadBalancer),
	}
	if timeout != nil && timeout.TCP != nil && timeout.TCP.IdleTimeout != nil {
		mgr.IdleTimeout = durationpb.New(timeout.TCP.IdleTimeout.Duration)
	}
	if mgrf, err := toNetworkFilter(wellknown.TCPProxy, mgr); err == nil {
		filters = append(filters, mgrf)
	} else {
		return nil, err
	}

	filterChain := &listenerv3.FilterChain{
		Filters: filters,
		Name:    tlsListenerFilterChainName(irRoute),
	}

	if timeout != nil && timeout.TCP != nil && timeout.TCP.TLSHandshakeTimeout != nil {
		filterChain.TransportSocketConnectTimeout = durationpb.New(timeout.TCP.TLSHandshakeTimeout.Duration)
	}

	return filterChain, nil
}

func buildConnectionLimitFilter(statPrefix string, connection *ir.ClientConnection) *connection_limitv3.ConnectionLimit {
	cl := &connection_limitv3.ConnectionLimit{
		StatPrefix:     statPrefix,
		MaxConnections: wrapperspb.UInt64(*connection.ConnectionLimit.Value),
	}

	if connection.ConnectionLimit.CloseDelay != nil {
		cl.Delay = durationpb.New(connection.ConnectionLimit.CloseDelay.Duration)
	}
	return cl
}

// addXdsTLSInspectorFilter adds a Tls Inspector filter if it does not yet exist, and otherwise
// enables the requested fingerprints on the existing one.
func addXdsTLSInspectorFilter(xdsListener *listenerv3.Listener, fingerprints []ir.TLSFingerprintType) error {
	// The TLS Inspector is shared by every filter chain of the listener, so an
	// existing one gets any fingerprints this filter chain asks for.
	for _, filter := range xdsListener.ListenerFilters {
		if filter.Name == wellknown.TlsInspector {
			return enableTLSFingerprints(filter, fingerprints)
		}
	}

	tlsInspector := &tls_inspectorv3.TlsInspector{}
	setTLSFingerprints(tlsInspector, fingerprints)

	tlsInspectorAny, err := proto.ToAnyWithValidation(tlsInspector)
	if err != nil {
		return err
	}

	filter := &listenerv3.ListenerFilter{
		Name: wellknown.TlsInspector,
		ConfigType: &listenerv3.ListenerFilter_TypedConfig{
			TypedConfig: tlsInspectorAny,
		},
	}

	xdsListener.ListenerFilters = append(xdsListener.ListenerFilters, filter)

	return nil
}

// enableTLSFingerprints turns on the requested fingerprints in an existing TLS Inspector
// listener filter, keeping the ones it already has.
func enableTLSFingerprints(filter *listenerv3.ListenerFilter, fingerprints []ir.TLSFingerprintType) error {
	if len(fingerprints) == 0 {
		return nil
	}

	tlsInspector := &tls_inspectorv3.TlsInspector{}
	if err := filter.GetTypedConfig().UnmarshalTo(tlsInspector); err != nil {
		return err
	}
	setTLSFingerprints(tlsInspector, fingerprints)

	tlsInspectorAny, err := proto.ToAnyWithValidation(tlsInspector)
	if err != nil {
		return err
	}
	filter.ConfigType = &listenerv3.ListenerFilter_TypedConfig{
		TypedConfig: tlsInspectorAny,
	}

	return nil
}

func setTLSFingerprints(tlsInspector *tls_inspectorv3.TlsInspector, fingerprints []ir.TLSFingerprintType) {
	for _, fingerprint := range fingerprints {
		switch fingerprint {
		case ir.TLSFingerprintTypeJA3:
			tlsInspector.EnableJa3Fingerprinting = &wrapperspb.BoolValue{Value: true}
		case ir.TLSFingerprintTypeJA4:
			tlsInspector.EnableJa4Fingerprinting = &wrapperspb.BoolValue{Value: true}
		}
	}
}

// allExtensionCertificatesUnresolved reports whether tlsConfig references only
// extension-resolved certificates and none of them resolved, leaving nothing to serve with.
//
// It is always false for a TLS config holding any Secret or SDS certificate, so listeners that
// do not use an extension server for certificates are never affected. A certificate that did not
// resolve is omitted while another remains; only when none remain is the listener closed instead,
// since a filter chain without a certificate is rejected by Envoy together with every other
// filter chain on the same listener.
func allExtensionCertificatesUnresolved(tlsConfig *ir.TLSConfig, certResolutions map[string]*tlsv3.SdsSecretConfig) bool {
	if tlsConfig == nil || len(tlsConfig.Certificates) == 0 {
		return false
	}
	for i := range tlsConfig.Certificates {
		cert := &tlsConfig.Certificates[i]
		if cert.ExtensionRef == nil {
			// Secret-backed certificates are always servable: Envoy Gateway emits them itself.
			return false
		}
		if resolved := certResolutions[cert.Name]; resolved != nil && resolved.GetName() != "" {
			return false
		}
	}
	return true
}

func buildDownstreamQUICTransportSocket(tlsConfig *ir.TLSConfig, certResolutions map[string]*tlsv3.SdsSecretConfig) (*corev3.TransportSocket, error) {
	tlsCtx := &quicv3.QuicDownstreamTransport{
		DownstreamTlsContext: &tlsv3.DownstreamTlsContext{
			CommonTlsContext: &tlsv3.CommonTlsContext{
				TlsParams:     buildTLSParams(tlsConfig),
				AlpnProtocols: []string{"h3"},
			},
		},
	}

	for _, cert := range tlsConfig.Certificates {
		if cert.ExtensionRef != nil {
			// Resolved by an extension server
			if resolved := certResolutions[cert.Name]; resolved != nil {
				tlsCtx.DownstreamTlsContext.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(
					tlsCtx.DownstreamTlsContext.CommonTlsContext.TlsCertificateSdsSecretConfigs,
					resolved)
			}
			continue
		}
		sdsConfig := &tlsv3.SdsSecretConfig{
			Name:      cert.Name,
			SdsConfig: makeConfigSource(),
		}
		if cert.SDS != nil {
			// Use external SDS server instead of ADS
			clusterName := sdsClusterNameFromURL(cert.SDS.GetURL())
			sdsConfig = sdsSecretConfig(cert.SDS.SecretName, clusterName)
		}
		tlsCtx.DownstreamTlsContext.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(
			tlsCtx.DownstreamTlsContext.CommonTlsContext.TlsCertificateSdsSecretConfigs,
			sdsConfig)
	}

	if tlsConfig.CACertificate != nil || tlsConfig.ClientValidationEnabled {
		tlsCtx.DownstreamTlsContext.RequireClientCertificate = &wrapperspb.BoolValue{Value: tlsConfig.RequireClientCertificate}
		setTLSValidationContext(tlsConfig, tlsCtx.DownstreamTlsContext.CommonTlsContext)
	}

	setDownstreamTLSSessionSettings(tlsConfig, tlsCtx.DownstreamTlsContext)

	tlsCtxAny, err := proto.ToAnyWithValidation(tlsCtx)
	if err != nil {
		return nil, err
	}
	return &corev3.TransportSocket{
		Name: wellknown.TransportSocketQuic,
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: tlsCtxAny,
		},
	}, nil
}

func buildXdsDownstreamTLSSocket(tlsConfig *ir.TLSConfig, certResolutions map[string]*tlsv3.SdsSecretConfig) (*corev3.TransportSocket, error) {
	tlsCtx := &tlsv3.DownstreamTlsContext{
		CommonTlsContext: &tlsv3.CommonTlsContext{
			TlsParams:                      buildTLSParams(tlsConfig),
			AlpnProtocols:                  buildALPNProtocols(tlsConfig.ALPNProtocols),
			TlsCertificateSdsSecretConfigs: []*tlsv3.SdsSecretConfig{},
		},
	}

	for _, cert := range tlsConfig.Certificates {
		if cert.ExtensionRef != nil {
			// Resolved by an extension server
			if resolved := certResolutions[cert.Name]; resolved != nil {
				tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(
					tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs,
					resolved)
			}
			continue
		}
		sdsConfig := &tlsv3.SdsSecretConfig{
			Name:      cert.Name,
			SdsConfig: makeConfigSource(),
		}
		if cert.SDS != nil {
			// Use external SDS server instead of ADS
			clusterName := sdsClusterNameFromURL(cert.SDS.GetURL())
			sdsConfig = sdsSecretConfig(cert.SDS.SecretName, clusterName)
		}
		tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs = append(
			tlsCtx.CommonTlsContext.TlsCertificateSdsSecretConfigs,
			sdsConfig)
	}

	if tlsConfig.CACertificate != nil || tlsConfig.ClientValidationEnabled {
		tlsCtx.RequireClientCertificate = &wrapperspb.BoolValue{Value: tlsConfig.RequireClientCertificate}
		setTLSValidationContext(tlsConfig, tlsCtx.CommonTlsContext)
	}
	setDownstreamTLSSessionSettings(tlsConfig, tlsCtx)

	tlsCtxAny, err := proto.ToAnyWithValidation(tlsCtx)
	if err != nil {
		return nil, err
	}

	return &corev3.TransportSocket{
		Name: wellknown.TransportSocketTls,
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: tlsCtxAny,
		},
	}, nil
}

func setTLSValidationContext(tlsConfig *ir.TLSConfig, tlsCtx *tlsv3.CommonTlsContext) {
	needsDefaultValidationContext := tlsConfig.AcceptUntrusted ||
		tlsConfig.AllowExpiredCertificate ||
		len(tlsConfig.VerifyCertificateSpki) > 0 ||
		len(tlsConfig.VerifyCertificateHash) > 0 ||
		len(tlsConfig.MatchTypedSubjectAltNames) > 0

	validationContext := &tlsv3.CertificateValidationContext{}

	if tlsConfig.AcceptUntrusted {
		validationContext.TrustChainVerification = tlsv3.CertificateValidationContext_ACCEPT_UNTRUSTED
	}
	if tlsConfig.AllowExpiredCertificate {
		validationContext.AllowExpiredCertificate = true
	}

	validationContext.VerifyCertificateSpki = append(validationContext.VerifyCertificateSpki, tlsConfig.VerifyCertificateSpki...)
	validationContext.VerifyCertificateHash = append(validationContext.VerifyCertificateHash, tlsConfig.VerifyCertificateHash...)

	for _, match := range tlsConfig.MatchTypedSubjectAltNames {
		sanType := tlsv3.SubjectAltNameMatcher_OTHER_NAME
		oid := ""
		switch match.Name {
		case "":
			sanType = tlsv3.SubjectAltNameMatcher_SAN_TYPE_UNSPECIFIED
		case "EMAIL":
			sanType = tlsv3.SubjectAltNameMatcher_EMAIL
		case "DNS":
			sanType = tlsv3.SubjectAltNameMatcher_DNS
		case "URI":
			sanType = tlsv3.SubjectAltNameMatcher_URI
		case "IP_ADDRESS":
			sanType = tlsv3.SubjectAltNameMatcher_IP_ADDRESS
		default:
			oid = match.Name
		}
		validationContext.MatchTypedSubjectAltNames = append(validationContext.MatchTypedSubjectAltNames, &tlsv3.SubjectAltNameMatcher{
			SanType: sanType,
			Matcher: buildXdsStringMatcher(match),
			Oid:     oid,
		})
	}

	if tlsConfig.CACertificate == nil {
		tlsCtx.ValidationContextType = &tlsv3.CommonTlsContext_ValidationContext{
			ValidationContext: validationContext,
		}
		return
	}

	sdsConfig := &tlsv3.SdsSecretConfig{
		Name:      tlsConfig.CACertificate.Name,
		SdsConfig: makeConfigSource(),
	}

	if tlsConfig.CACertificate.SDS != nil {
		// Use external SDS server instead of ADS
		clusterName := sdsClusterNameFromURL(tlsConfig.CACertificate.SDS.GetURL())
		sdsConfig = sdsSecretConfig(tlsConfig.CACertificate.SDS.SecretName, clusterName)
	}

	if needsDefaultValidationContext {
		tlsCtx.ValidationContextType = &tlsv3.CommonTlsContext_CombinedValidationContext{
			CombinedValidationContext: &tlsv3.CommonTlsContext_CombinedCertificateValidationContext{
				DefaultValidationContext:         validationContext,
				ValidationContextSdsSecretConfig: sdsConfig,
			},
		}
	} else {
		tlsCtx.ValidationContextType = &tlsv3.CommonTlsContext_ValidationContextSdsSecretConfig{
			ValidationContextSdsSecretConfig: sdsConfig,
		}
	}
}

func setDownstreamTLSSessionSettings(tlsConfig *ir.TLSConfig, tlsCtx *tlsv3.DownstreamTlsContext) {
	if !tlsConfig.StatefulSessionResumption {
		tlsCtx.DisableStatefulSessionResumption = true
	}

	if !tlsConfig.StatelessSessionResumption {
		tlsCtx.SessionTicketKeysType = &tlsv3.DownstreamTlsContext_DisableStatelessSessionResumption{
			DisableStatelessSessionResumption: true,
		}
	}
}

func buildTLSParams(tlsConfig *ir.TLSConfig) *tlsv3.TlsParameters {
	p := &tlsv3.TlsParameters{}
	isEmpty := true
	if tlsConfig.MinVersion != nil {
		p.TlsMinimumProtocolVersion = buildTLSVersion(tlsConfig.MinVersion)
		isEmpty = false
	}
	if tlsConfig.MaxVersion != nil {
		p.TlsMaximumProtocolVersion = buildTLSVersion(tlsConfig.MaxVersion)
		isEmpty = false
	}
	if len(tlsConfig.Ciphers) > 0 {
		p.CipherSuites = tlsConfig.Ciphers
		isEmpty = false
	}
	if len(tlsConfig.ECDHCurves) > 0 {
		p.EcdhCurves = tlsConfig.ECDHCurves
		isEmpty = false
	}
	if len(tlsConfig.SignatureAlgorithms) > 0 {
		p.SignatureAlgorithms = tlsConfig.SignatureAlgorithms
		isEmpty = false
	}
	if isEmpty {
		return nil
	}
	return p
}

func buildTLSVersion(version *ir.TLSVersion) tlsv3.TlsParameters_TlsProtocol {
	lookup := map[ir.TLSVersion]tlsv3.TlsParameters_TlsProtocol{
		ir.TLSv10: tlsv3.TlsParameters_TLSv1_0,
		ir.TLSv11: tlsv3.TlsParameters_TLSv1_1,
		ir.TLSv12: tlsv3.TlsParameters_TLSv1_2,
		ir.TLSv13: tlsv3.TlsParameters_TLSv1_3,
	}
	if r, found := lookup[*version]; found {
		return r
	}
	return tlsv3.TlsParameters_TLS_AUTO
}

func buildALPNProtocols(alpn []string) []string {
	if alpn == nil { // not set - default to h2 and http/1.1
		out := []string{"h2", "http/1.1"}
		return out
	} else {
		return alpn
	}
}

func buildXdsTLSCertSecret(tlsConfig *ir.TLSCertificate) *tlsv3.Secret {
	tlsCertificate := &tlsv3.TlsCertificate{
		CertificateChain: &corev3.DataSource{
			Specifier: &corev3.DataSource_InlineBytes{InlineBytes: tlsConfig.Certificate},
		},
		PrivateKey: &corev3.DataSource{
			Specifier: &corev3.DataSource_InlineBytes{InlineBytes: tlsConfig.PrivateKey},
		},
	}

	if len(tlsConfig.OCSPStaple) > 0 {
		tlsCertificate.OcspStaple = &corev3.DataSource{
			Specifier: &corev3.DataSource_InlineBytes{InlineBytes: tlsConfig.OCSPStaple},
		}
	}

	// For SDS based CA certificate, the secret will be generated by SDS server, so we can skip adding the secret here
	if tlsConfig.SDS != nil {
		return nil
	}

	// For an extension-resolved certificate, skip adding the secret here
	if tlsConfig.ExtensionRef != nil {
		return nil
	}

	return &tlsv3.Secret{
		Name: tlsConfig.Name,
		Type: &tlsv3.Secret_TlsCertificate{
			TlsCertificate: tlsCertificate,
		},
	}
}

func buildXdsTLSCaCertSecret(caCertificate *ir.TLSCACertificate, crl *ir.TLSCrl) *tlsv3.Secret {
	validationContext := &tlsv3.CertificateValidationContext{
		TrustedCa: &corev3.DataSource{
			Specifier: &corev3.DataSource_InlineBytes{InlineBytes: caCertificate.Certificate},
		},
	}
	if crl != nil {
		validationContext.Crl = &corev3.DataSource{
			Specifier: &corev3.DataSource_InlineBytes{InlineBytes: crl.Data},
		}
		validationContext.OnlyVerifyLeafCertCrl = crl.OnlyVerifyLeafCertificate
	}
	// For SDS based CA certificate, the secret will be generated by SDS server, so we can skip adding the secret here
	if caCertificate.SDS != nil {
		return nil
	}

	return &tlsv3.Secret{
		Name: caCertificate.Name,
		Type: &tlsv3.Secret_ValidationContext{
			ValidationContext: validationContext,
		},
	}
}

func buildXdsUDPListener(
	clusterName string,
	udpListener *ir.UDPListener,
	accesslog *ir.AccessLog,
	xdsNameSchemeV2 bool,
) (*listenerv3.Listener, error) {
	if udpListener == nil {
		return nil, errors.New("udp listener is nil")
	}

	statPrefix := "service"

	route := &udpv3.Route{
		Cluster: clusterName,
	}
	routeAny, err := proto.ToAnyWithValidation(route)
	if err != nil {
		return nil, err
	}

	var authorization *ir.Authorization
	if udpListener.Route != nil {
		authorization = udpListener.Route.Authorization
	}
	routeMatcher, err := buildUDPProxyMatcher(
		&xdscore.TypedExtensionConfig{
			Name:        "route",
			TypedConfig: routeAny,
		},
		authorization,
	)
	if err != nil {
		return nil, err
	}

	al, error := buildXdsAccessLog(accesslog, ir.ProxyAccessLogTypeRoute)
	if error != nil {
		return nil, error
	}

	var udpProxyHashPolicies []*udpv3.UdpProxyConfig_HashPolicy
	if udpListener.Route != nil {
		udpProxyHashPolicies = buildUDPProxyHashPolicy(udpListener.Route.LoadBalancer)
	}
	udpProxy := &udpv3.UdpProxyConfig{
		StatPrefix:   statPrefix,
		AccessLog:    al,
		HashPolicies: udpProxyHashPolicies,
		RouteSpecifier: &udpv3.UdpProxyConfig_Matcher{
			Matcher: routeMatcher,
		},
	}

	if udpListener.Timeout != nil && udpListener.Timeout.UDP != nil && udpListener.Timeout.UDP.IdleTimeout != nil {
		udpProxy.IdleTimeout = durationpb.New(udpListener.Timeout.UDP.IdleTimeout.Duration)
	}

	udpProxyAny, err := proto.ToAnyWithValidation(udpProxy)
	if err != nil {
		return nil, err
	}

	if al, err = buildXdsAccessLog(accesslog, ir.ProxyAccessLogTypeListener); err != nil {
		return nil, err
	}
	xdsListener := &listenerv3.Listener{
		Name:      xdsListenerName(udpListener.Name, udpListener.ExternalPort, corev3.SocketAddress_UDP, xdsNameSchemeV2),
		AccessLog: al,
		Address: &corev3.Address{
			Address: &corev3.Address_SocketAddress{
				SocketAddress: &corev3.SocketAddress{
					Protocol: corev3.SocketAddress_UDP,
					Address:  udpListener.Address,
					PortSpecifier: &corev3.SocketAddress_PortValue{
						PortValue: udpListener.Port,
					},
				},
			},
		},
		ListenerFilters: []*listenerv3.ListenerFilter{{
			Name: "envoy.filters.udp_listener.udp_proxy",
			ConfigType: &listenerv3.ListenerFilter_TypedConfig{
				TypedConfig: udpProxyAny,
			},
		}},
	}

	if udpListener.IPFamily != nil && *udpListener.IPFamily == egv1a1.DualStack {
		socketAddress := xdsListener.Address.GetSocketAddress()
		socketAddress.Ipv4Compat = true
	}

	return xdsListener, nil
}

// Point to xds cluster.
func makeConfigSource() *corev3.ConfigSource {
	source := &corev3.ConfigSource{}
	source.ResourceApiVersion = resource.DefaultAPIVersion
	source.ConfigSourceSpecifier = &corev3.ConfigSource_Ads{
		Ads: &corev3.AggregatedConfigSource{},
	}
	return source
}

func translateEscapePath(in ir.PathEscapedSlashAction) hcmv3.HttpConnectionManager_PathWithEscapedSlashesAction {
	lookup := map[ir.PathEscapedSlashAction]hcmv3.HttpConnectionManager_PathWithEscapedSlashesAction{
		ir.KeepUnchangedAction: hcmv3.HttpConnectionManager_KEEP_UNCHANGED,
		ir.RejectRequestAction: hcmv3.HttpConnectionManager_REJECT_REQUEST,
		ir.UnescapeAndRedirect: hcmv3.HttpConnectionManager_UNESCAPE_AND_REDIRECT,
		ir.UnescapeAndForward:  hcmv3.HttpConnectionManager_UNESCAPE_AND_FORWARD,
	}
	if r, found := lookup[in]; found {
		return r
	}
	return hcmv3.HttpConnectionManager_IMPLEMENTATION_SPECIFIC_DEFAULT
}

func toNetworkFilter(filterName string, filterProto protobuf.Message) (*listenerv3.Filter, error) {
	filterAny, err := proto.ToAnyWithValidation(filterProto)
	if err != nil {
		return nil, err
	}

	return &listenerv3.Filter{
		Name: filterName,
		ConfigType: &listenerv3.Filter_TypedConfig{
			TypedConfig: filterAny,
		},
	}, nil
}

// buildUDPProxyHashPolicy builds the hash policies for the UDP proxy listener filter.
// Only source IP based hashing is supported for UDP, since the other consistent hash
// types (header, cookie, query param) are not applicable to UDP datagrams.
func buildUDPProxyHashPolicy(lb *ir.LoadBalancer) []*udpv3.UdpProxyConfig_HashPolicy {
	// Return early
	if lb == nil || lb.ConsistentHash == nil {
		return nil
	}

	if lb.ConsistentHash.SourceIP != nil && *lb.ConsistentHash.SourceIP {
		hashPolicy := &udpv3.UdpProxyConfig_HashPolicy{
			PolicySpecifier: &udpv3.UdpProxyConfig_HashPolicy_SourceIp{
				SourceIp: true,
			},
		}

		return []*udpv3.UdpProxyConfig_HashPolicy{hashPolicy}
	}

	return nil
}

func buildTCPProxyHashPolicy(lb *ir.LoadBalancer) []*typev3.HashPolicy {
	// Return early
	if lb == nil || lb.ConsistentHash == nil {
		return nil
	}

	if lb.ConsistentHash.SourceIP != nil && *lb.ConsistentHash.SourceIP {
		hashPolicy := &typev3.HashPolicy{
			PolicySpecifier: &typev3.HashPolicy_SourceIp_{
				SourceIp: &typev3.HashPolicy_SourceIp{},
			},
		}

		return []*typev3.HashPolicy{hashPolicy}
	}

	return nil
}

func buildHeadersWithUnderscoresAction(in *ir.HeaderSettings) corev3.HttpProtocolOptions_HeadersWithUnderscoresAction {
	if in != nil {
		switch in.WithUnderscoresAction {
		case ir.WithUnderscoresActionAllow:
			return corev3.HttpProtocolOptions_ALLOW
		case ir.WithUnderscoresActionRejectRequest:
			return corev3.HttpProtocolOptions_REJECT_REQUEST
		case ir.WithUnderscoresActionDropHeader:
			return corev3.HttpProtocolOptions_DROP_HEADER
		}
	}
	return corev3.HttpProtocolOptions_REJECT_REQUEST
}

func buildForwardClientCertDetailsAction(in *ir.HeaderSettings) hcmv3.HttpConnectionManager_ForwardClientCertDetails {
	if in != nil {
		if in.XForwardedClientCert != nil {
			switch in.XForwardedClientCert.Mode {
			case egv1a1.XFCCForwardModeSanitize:
				return hcmv3.HttpConnectionManager_SANITIZE
			case egv1a1.XFCCForwardModeForwardOnly:
				return hcmv3.HttpConnectionManager_FORWARD_ONLY
			case egv1a1.XFCCForwardModeAppendForward:
				return hcmv3.HttpConnectionManager_APPEND_FORWARD
			case egv1a1.XFCCForwardModeSanitizeSet:
				return hcmv3.HttpConnectionManager_SANITIZE_SET
			case egv1a1.XFCCForwardModeAlwaysForwardOnly:
				return hcmv3.HttpConnectionManager_ALWAYS_FORWARD_ONLY
			}
		}
	}
	return hcmv3.HttpConnectionManager_SANITIZE
}

func buildSetCurrentClientCertDetails(in *ir.HeaderSettings) *hcmv3.HttpConnectionManager_SetCurrentClientCertDetails {
	if in == nil {
		return nil
	}

	if in.XForwardedClientCert == nil {
		return nil
	}

	if len(in.XForwardedClientCert.CertDetailsToAdd) == 0 {
		return nil
	}

	clientCertDetails := &hcmv3.HttpConnectionManager_SetCurrentClientCertDetails{}
	for _, data := range in.XForwardedClientCert.CertDetailsToAdd {
		switch data {
		case egv1a1.XFCCCertDataCert:
			clientCertDetails.Cert = true
		case egv1a1.XFCCCertDataChain:
			clientCertDetails.Chain = true
		case egv1a1.XFCCCertDataDNS:
			clientCertDetails.Dns = true
		case egv1a1.XFCCCertDataSubject:
			clientCertDetails.Subject = &wrapperspb.BoolValue{Value: true}
		case egv1a1.XFCCCertDataURI:
			clientCertDetails.Uri = true
		case egv1a1.XFCCCertDataIssuer:
			clientCertDetails.Issuer = true
		}
	}

	return clientCertDetails
}

func buildRequestIDExtension(requestID *ir.RequestIDExtensionAction) *hcmv3.RequestIDExtension {
	if requestID == nil || *requestID == ir.RequestIDExtensionActionPackAndSample {
		return nil
	}

	packTraceReason := false
	useRequestIDForSampling := false

	switch *requestID {
	case ir.RequestIDExtensionActionPack:
		packTraceReason = true
	case ir.RequestIDExtensionActionSample:
		useRequestIDForSampling = true
	}

	cfg := &uuidv3.UuidRequestIdConfig{
		PackTraceReason:              wrapperspb.Bool(packTraceReason),
		UseRequestIdForTraceSampling: wrapperspb.Bool(useRequestIDForSampling),
	}

	requestIDConfig, _ := proto.ToAnyWithValidation(cfg)
	return &hcmv3.RequestIDExtension{
		TypedConfig: requestIDConfig,
	}
}

// resolveExtensionCertificates asks the owning extension server how Envoy should obtain each
// certificate in tlsConfig that was resolved from an extension-registered kind, returning the
// results keyed by IR certificate name. Certificates that are not extension-resolved are skipped,
// so a listener without any returns an empty result and no extension is called.
func (t *Translator) resolveExtensionCertificates(
	tlsConfig *ir.TLSConfig,
) (map[string]*tlsv3.SdsSecretConfig, error) {
	if tlsConfig == nil {
		return nil, nil
	}

	var resolutions map[string]*tlsv3.SdsSecretConfig
	for i := range tlsConfig.Certificates {
		cert := &tlsConfig.Certificates[i]
		if cert.ExtensionRef == nil {
			continue
		}

		if t.ExtensionManager == nil {
			return nil, fmt.Errorf("certificate %q requires an extension server but none is configured", cert.Name)
		}
		hookClient, err := (*t.ExtensionManager).GetPostXDSHookClient(egv1a1.XDSSecret)
		if err != nil {
			return nil, err
		}
		if hookClient == nil {
			return nil, fmt.Errorf("certificate %q requires the %s hook but no extension registered it",
				cert.Name, egv1a1.XDSSecret)
		}

		secret := resolveUnstructuredRef(cert.ExtensionRef, t.extensionIndex)
		if secret == nil {
			return nil, fmt.Errorf("certificate %q references extension resource %q, which is not in the IR",
				cert.Name, cert.ExtensionRef.Name)
		}
		secretCtx := &extensionTypes.SecretContext{
			Secret:              secret,
			ProxyInfraName:      t.ProxyInfraName,
			ProxyInfraNamespace: t.ProxyInfraNamespace,
		}

		resolution, err := hookClient.ResolveSecretHook(secretCtx)
		if err != nil {
			// A hook error fails translation even with failOpen, so Envoy keeps its last good
			// config instead of losing the listener's certificate.
			return nil, fmt.Errorf("failed to resolve certificate %q (failOpen does not apply to the Secret hook): %w", cert.Name, err)
		}
		if resolution == nil {
			continue
		}
		// If the extension could not resolve the certificate, omit it.
		if resolution.FailureReason != "" {
			t.Logger.Info("extension did not resolve certificate", "certificate", cert.Name,
				"reason", resolution.FailureReason, "message", resolution.FailureMessage)
			continue
		}
		if resolution.SdsSecretConfig == nil || resolution.SdsSecretConfig.GetName() == "" {
			continue
		}
		// An extension must not point a listener at a secret Envoy Gateway provides to Envoy itself.
		if secretName := resolution.SdsSecretConfig.GetName(); t.isReservedSecretName(secretName) {
			t.Logger.Error(fmt.Errorf("secret %q is reserved by Envoy Gateway", secretName),
				"ignoring extension resolution of certificate", "certificate", cert.Name)
			continue
		}

		if resolutions == nil {
			resolutions = make(map[string]*tlsv3.SdsSecretConfig, len(tlsConfig.Certificates))
		}
		resolutions[cert.Name] = resolution.SdsSecretConfig
	}

	return resolutions, nil
}

// isReservedSecretName reports whether name is a secret Envoy Gateway gives Envoy for its own use,
// either from the bootstrap or over xDS.
func (t *Translator) isReservedSecretName(name string) bool {
	switch name {
	// Secrets the bootstrap gives Envoy for its connection to Envoy Gateway.
	case "xds_certificate", "xds_trusted_ca", "jwt-sa-bearer",
		// Envoy's client certificate for control plane components, such as the rate limit service.
		t.ControllerNamespace + "/envoy",
		SystemTrustStoreSecretName:
		return true
	}
	return false
}
