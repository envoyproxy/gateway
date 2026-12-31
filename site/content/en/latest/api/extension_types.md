+++
title = "Gateway API Extensions"
weight = 1
description = "Envoy Gateway provides these extensions to support additional features not available in the Gateway API today"
+++


## Packages
- [gateway.envoyproxy.io/v1alpha1](#gatewayenvoyproxyiov1alpha1)


## gateway.envoyproxy.io/v1alpha1

Package v1alpha1 contains API schema definitions for the gateway.envoyproxy.io
API group.


### Resource Types
- [Backend](#backend)
- [BackendTrafficPolicy](#backendtrafficpolicy)
- [ClientTrafficPolicy](#clienttrafficpolicy)
- [EnvoyExtensionPolicy](#envoyextensionpolicy)
- [EnvoyGateway](#envoygateway)
- [EnvoyPatchPolicy](#envoypatchpolicy)
- [EnvoyProxy](#envoyproxy)
- [HTTPRouteFilter](#httproutefilter)
- [SecurityPolicy](#securitypolicy)



#### ALPNProtocol

_Underlying type:_ _string_

ALPNProtocol specifies the protocol to be negotiated using ALPN

_Appears in:_
- [BackendTLSConfig](#backendtlsconfig)
- [ClientTLSSettings](#clienttlssettings)
- [TLSSettings](#tlssettings)

| Value | Description |
| ----- | ----------- |
| `http/1.0` | HTTPProtocolVersion1_0 specifies that HTTP/1.0 should be negotiable with ALPN<br /> | 
| `http/1.1` | HTTPProtocolVersion1_1 specifies that HTTP/1.1 should be negotiable with ALPN<br /> | 
| `h2` | HTTPProtocolVersion2 specifies that HTTP/2 should be negotiable with ALPN<br /> | 


#### ALSEnvoyProxyAccessLog



ALSEnvoyProxyAccessLog defines the gRPC Access Log Service (ALS) sink.
The service must implement the Envoy gRPC Access Log Service streaming API:
https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/accesslog/v3/als.proto
Access log format information is passed in the form of gRPC metadata when the
stream is established.

_Appears in:_
- [ProxyAccessLogSink](#proxyaccesslogsink)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `logName` | _string_ |  false  |  | LogName defines the friendly name of the access log to be returned in<br />StreamAccessLogsMessage.Identifier. This allows the access log server<br />to differentiate between different access logs coming from the same Envoy. |
| `type` | _[ALSEnvoyProxyAccessLogType](#alsenvoyproxyaccesslogtype)_ |  true  |  | Type defines the type of accesslog. Supported types are "HTTP" and "TCP". |
| `http` | _[ALSEnvoyProxyHTTPAccessLogConfig](#alsenvoyproxyhttpaccesslogconfig)_ |  false  |  | HTTP defines additional configuration specific to HTTP access logs. |


#### ALSEnvoyProxyAccessLogType

_Underlying type:_ _string_



_Appears in:_
- [ALSEnvoyProxyAccessLog](#alsenvoyproxyaccesslog)

| Value | Description |
| ----- | ----------- |
| `HTTP` | ALSEnvoyProxyAccessLogTypeHTTP defines the HTTP access log type and will populate StreamAccessLogsMessage.http_logs.<br /> | 
| `TCP` | ALSEnvoyProxyAccessLogTypeTCP defines the TCP access log type and will populate StreamAccessLogsMessage.tcp_logs.<br /> | 


#### ALSEnvoyProxyHTTPAccessLogConfig





_Appears in:_
- [ALSEnvoyProxyAccessLog](#alsenvoyproxyaccesslog)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `requestHeaders` | _string array_ |  false  |  | RequestHeaders defines request headers to include in log entries sent to the access log service. |
| `responseHeaders` | _string array_ |  false  |  | ResponseHeaders defines response headers to include in log entries sent to the access log service. |
| `responseTrailers` | _string array_ |  false  |  | ResponseTrailers defines response trailers to include in log entries sent to the access log service. |


#### APIKeyAuth



APIKeyAuth defines the configuration for the API Key Authentication.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `credentialRefs` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference) array_ |  true  |  | CredentialRefs is the Kubernetes secret which contains the API keys.<br />This is an Opaque secret.<br />Each API key is stored in the key representing the client id.<br />If the secrets have a key for a duplicated client, the first one will be used. |
| `extractFrom` | _[ExtractFrom](#extractfrom) array_ |  true  |  | ExtractFrom is where to fetch the key from the coming request.<br />The value from the first source that has a key will be used. |
| `forwardClientIDHeader` | _string_ |  false  |  | ForwardClientIDHeader is the name of the header to forward the client identity to the backend<br />service. The header will be added to the request with the client id as the value. |
| `sanitize` | _boolean_ |  false  |  | Sanitize indicates whether to remove the API key from the request before forwarding it to the backend service. |


#### ActiveHealthCheck



ActiveHealthCheck defines the active health check configuration.
EG supports various types of active health checking including HTTP, TCP, GRPC and UDP.

_Appears in:_
- [HealthCheck](#healthcheck)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `timeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  | 1s | Timeout defines the time to wait for a health check response. |
| `interval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  | 3s | Interval defines the time between active health checks. |
| `initialJitter` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | InitialJitter defines the maximum time Envoy will wait before the first health check.<br />Envoy will randomly select a value between 0 and the initial jitter value. |
| `unhealthyThreshold` | _integer_ |  false  | 3 | UnhealthyThreshold defines the number of unhealthy health checks required before a backend host is marked unhealthy.<br />Without RetriableStatuses configured, any health check failure results in the host being immediately<br />considered unhealthy. When RetriableStatuses is set, health checks returning those statuses are retried<br />up to this threshold before the host is marked unhealthy. |
| `healthyThreshold` | _integer_ |  false  | 1 | HealthyThreshold defines the number of healthy health checks required before a backend host is marked healthy. |
| `disableConnectionReuse` | _boolean_ |  false  |  | DisableConnectionReuse determines whether the active health check connection to a<br />backend host is closed after each health check probe. When set to true, Envoy opens a<br />new connection for each health check, which is useful for backends (such as<br />haproxy-style agent checks) that do not expect a reused connection.<br />Defaults to false, which reuses the connection across probes.<br />It cannot be set for the UDP health checker, which always uses a new socket per probe. |
| `type` | _[ActiveHealthCheckerType](#activehealthcheckertype)_ |  true  |  | Type defines the type of health checker. |
| `http` | _[HTTPActiveHealthChecker](#httpactivehealthchecker)_ |  false  |  | HTTP defines the configuration of http health checker.<br />It's required while the health checker type is HTTP. |
| `tcp` | _[TCPActiveHealthChecker](#tcpactivehealthchecker)_ |  false  |  | TCP defines the configuration of tcp health checker.<br />It's required while the health checker type is TCP. |
| `grpc` | _[GRPCActiveHealthChecker](#grpcactivehealthchecker)_ |  false  |  | GRPC defines the configuration of the GRPC health checker.<br />It's optional, and can only be used if the specified type is GRPC. |
| `udp` | _[UDPActiveHealthChecker](#udpactivehealthchecker)_ |  false  |  | UDP defines the configuration of the UDP health checker.<br />It's required while the health checker type is UDP.<br />It only applies to UDPRoute backends. It's ignored for other routes and for the<br />backends of other resources, such as telemetry, ext-auth or ext-proc backends. |
| `overrides` | _[HealthCheckOverrides](#healthcheckoverrides)_ |  false  |  | Overrides defines the configuration of the overriding health check settings for all endpoints<br />in the backend cluster. This allows customization of port and other settings that may differ<br />from the main service configuration. |
| `healthCheckLog` | _[ProxyHealthCheckLog](#proxyhealthchecklog)_ |  false  |  | HealthCheckLog defines health check event logging configuration for this cluster.<br />When set, HC probe outcomes are logged to the configured sinks.<br />Takes precedence over the gateway-level EnvoyProxy.spec.telemetry.healthCheckLog. |


#### ActiveHealthCheckPayload



ActiveHealthCheckPayload defines the encoding of the payload bytes in the payload.

_Appears in:_
- [HTTPActiveHealthChecker](#httpactivehealthchecker)
- [TCPActiveHealthChecker](#tcpactivehealthchecker)
- [UDPActiveHealthChecker](#udpactivehealthchecker)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ActiveHealthCheckPayloadType](#activehealthcheckpayloadtype)_ |  true  |  | Type defines the type of the payload. |
| `text` | _string_ |  false  |  | Text payload in plain text. |
| `binary` | _integer array_ |  false  |  | Binary payload base64 encoded. |


#### ActiveHealthCheckPayloadType

_Underlying type:_ _string_

ActiveHealthCheckPayloadType is the type of the payload.

_Appears in:_
- [ActiveHealthCheckPayload](#activehealthcheckpayload)

| Value | Description |
| ----- | ----------- |
| `Text` | ActiveHealthCheckPayloadTypeText defines the Text type payload.<br /> | 
| `Binary` | ActiveHealthCheckPayloadTypeBinary defines the Binary type payload.<br /> | 


#### ActiveHealthCheckerType

_Underlying type:_ _string_

ActiveHealthCheckerType is the type of health checker.

_Appears in:_
- [ActiveHealthCheck](#activehealthcheck)

| Value | Description |
| ----- | ----------- |
| `HTTP` | ActiveHealthCheckerTypeHTTP defines the HTTP type of health checking.<br /> | 
| `TCP` | ActiveHealthCheckerTypeTCP defines the TCP type of health checking.<br /> | 
| `GRPC` | ActiveHealthCheckerTypeGRPC defines the GRPC type of health checking.<br /> | 
| `UDP` | ActiveHealthCheckerTypeUDP defines the UDP type of health checking.<br /> | 


#### AdmissionControl



AdmissionControl configures health-based load shedding for upstream backends.

Envoy tracks recent upstream responses over a sliding sampling window. When the
observed success rate drops below the configured threshold, Envoy
probabilistically rejects new requests before forwarding them upstream. This can
reduce pressure on degraded backends and give them time to recover.

All fields are optional. When omitted, Envoy's admission control defaults are used.

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `samplingWindow` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | SamplingWindow defines the time window over which request success rates are calculated.<br />Must be at least 1s; Envoy truncates the window to whole seconds and uses it as the<br />denominator in RPS calculations, so sub-second values would produce a zero denominator.<br />Defaults to 30s if not specified. |
| `minSuccessRate` | _integer_ |  false  |  | MinSuccessRate is the lowest request success rate, as a percentage in the<br />range [1, 100], at which the filter will not reject requests. Defaults to 95 if<br />not specified. Envoy rejects values below 1%, so values lower than 1 are not allowed. |
| `rejectionAggression` | _integer_ |  false  |  | RejectionAggression controls how steeply the rejection probability rises<br />as the observed success rate falls below MinSuccessRate. A value of 1<br />produces a linear curve; higher values reject more aggressively for a<br />given drop in success rate. Must be greater than 0; values below 1 are<br />clamped to 1. Defaults to 1. |
| `minRequestRate` | _integer_ |  false  |  | MinRequestRate defines the minimum requests per second below which requests will<br />pass through the filter without rejection. Defaults to 0 if not specified. |
| `maxRejectionPercent` | _integer_ |  false  |  | MaxRejectionPercent represents the upper limit of the rejection probability,<br />expressed as a percentage in the range [0, 100]. Defaults to 80 if not specified. |
| `successCriteria` | _[AdmissionControlSuccessCriteria](#admissioncontrolsuccesscriteria)_ |  false  |  | SuccessCriteria defines what constitutes a successful request for both HTTP and gRPC. |


#### AdmissionControlSuccessCriteria



AdmissionControlSuccessCriteria defines the criteria for determining successful requests.

_Appears in:_
- [AdmissionControl](#admissioncontrol)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `http` | _[HTTPSuccessCriteria](#httpsuccesscriteria)_ |  false  |  | HTTP defines success criteria for HTTP requests. |
| `grpc` | _[GRPCSuccessCriteria](#grpcsuccesscriteria)_ |  false  |  | GRPC defines success criteria for gRPC requests. |


#### AppProtocolType

_Underlying type:_ _string_

AppProtocolType defines various backend applications protocols supported by Envoy Gateway

_Appears in:_
- [BackendSpec](#backendspec)

| Value | Description |
| ----- | ----------- |
| `gateway.envoyproxy.io/h2c` | AppProtocolTypeH2C defines the HTTP/2 application protocol.<br /> | 
| `gateway.envoyproxy.io/ws` | AppProtocolTypeWS defines the WebSocket over HTTP protocol.<br /> | 
| `gateway.envoyproxy.io/wss` | AppProtocolTypeWSS defines the WebSocket over HTTPS protocol.<br /> | 


#### Authorization



Authorization defines the authorization configuration.

Note: if neither `Rules` nor `DefaultAction` is specified, the default action is to deny all requests.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rules` | _[AuthorizationRule](#authorizationrule) array_ |  false  |  | Rules defines a list of authorization rules.<br />These rules are evaluated in order, the first matching rule will be applied,<br />and the rest will be skipped.<br />For example, if there are two rules: the first rule allows the request<br />and the second rule denies it, when a request matches both rules, it will be allowed. |
| `defaultAction` | _[AuthorizationAction](#authorizationaction)_ |  false  |  | DefaultAction defines the default action to be taken if no rules match.<br />If not specified, the default action is Deny. |


#### AuthorizationAction

_Underlying type:_ _string_

AuthorizationAction defines the action to be taken if a rule matches.

_Appears in:_
- [Authorization](#authorization)
- [AuthorizationRule](#authorizationrule)
- [ConnectionAuthorization](#connectionauthorization)
- [ConnectionAuthorizationRule](#connectionauthorizationrule)
- [UDPAuthorization](#udpauthorization)
- [UDPAuthorizationRule](#udpauthorizationrule)

| Value | Description |
| ----- | ----------- |
| `Allow` | AuthorizationActionAllow is the action to allow the request.<br /> | 
| `Deny` | AuthorizationActionDeny is the action to deny the request.<br /> | 


#### AuthorizationHeaderMatch



AuthorizationHeaderMatch specifies how to match against the value of an HTTP header within a authorization rule.

_Appears in:_
- [Principal](#principal)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name of the HTTP header.<br />The header name is case-insensitive unless PreserveHeaderCase is set to true.<br />For example, "Foo" and "foo" are considered the same header. |
| `values` | _string array_ |  true  |  | Values are the values that the header must match.<br />If multiple values are specified, the rule will match if any of the values match. |


#### AuthorizationRule



AuthorizationRule defines a single authorization rule.

_Appears in:_
- [Authorization](#authorization)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  false  |  | Name is a user-friendly name for the rule.<br />If not specified, Envoy Gateway will generate a unique name for the rule.<br />The name is reported as the matched policy in access logs and RBAC metadata,<br />so it should be unique within the policy. "default" is reported when no rule matches. |
| `action` | _[AuthorizationAction](#authorizationaction)_ |  true  |  | Action defines the action to be taken if the rule matches. |
| `operation` | _[Operation](#operation)_ |  false  |  | Operation specifies the operation of a request, such as HTTP methods.<br />If not specified, all operations are matched on. |
| `principal` | _[Principal](#principal)_ |  false  |  | Principal specifies the client identity of a request.<br />If there are multiple principal types, all principals must match for the rule to match.<br />For example, if there are two principals: one for client IP and one for JWT claim,<br />the rule will match only if both the client IP and the JWT claim match. |
| `cel` | _[CELExpression](#celexpression)_ |  false  |  | CEL specifies a Common Expression Language expression to evaluate for the<br />request. If specified, the expression must evaluate to true for the rule to match.<br />The expression can use Envoy attributes exposed to the CEL runtime.<br />Request attributes, such as request.path, request.url_path, request.host,<br />request.scheme, request.method, request.headers, and request.query, are<br />generally available during authorization. Connection attributes, such as<br />source.address, source.port, destination.address, destination.port,<br />connection.mtls, and connection.requested_server_name, may also be used.<br />Dynamic metadata and filter state produced by earlier filters may also be<br />available through attributes such as metadata and filter_state.<br />Response attributes are only available after the request completes and<br />should not be used for authorization decisions.<br />For more details, see:<br />https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/advanced/attributes<br />The rule matches only when the expression evaluates to a boolean true.<br />Non-boolean results, false, null, and CEL evaluation errors are treated as<br />no match.<br />Examples:<br />`request.headers['x-tenant'] == 'team-a'`<br />`request.method == 'POST' && request.path.startsWith('/admin')` |


#### BackOffPolicy





_Appears in:_
- [PerRetryPolicy](#perretrypolicy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `baseInterval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | BaseInterval is the base interval between retries. |
| `maxInterval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxInterval is the maximum interval between retries. This parameter is optional, but must be greater than or equal to the base_interval if set.<br />The default is 10 times the base_interval |


#### Backend



Backend allows the user to configure the endpoints of a backend and
the behavior of the connection from Envoy Proxy to the backend.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`Backend`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  true  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[BackendSpec](#backendspec)_ |  true  |  | Spec defines the desired state of Backend. |
| `status` | _[BackendStatus](#backendstatus)_ |  true  |  | Status defines the current status of Backend. |


#### BackendCluster



BackendCluster contains all the configuration required for configuring access
to a backend. This can include multiple endpoints, and settings that apply for
managing the connection to all these endpoints.

_Appears in:_
- [ALSEnvoyProxyAccessLog](#alsenvoyproxyaccesslog)
- [ExtProc](#extproc)
- [GRPCExtAuthService](#grpcextauthservice)
- [HTTPExtAuthService](#httpextauthservice)
- [OIDCProvider](#oidcprovider)
- [OpenTelemetryEnvoyProxyAccessLog](#opentelemetryenvoyproxyaccesslog)
- [ProxyOpenTelemetrySink](#proxyopentelemetrysink)
- [RemoteJWKS](#remotejwks)
- [TracingProvider](#tracingprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |






#### BackendConnection



BackendConnection allows users to configure connection-level settings of backend

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `bufferLimit` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | BufferLimit Soft limit on size of the cluster’s connections read and write buffers.<br />BufferLimit applies to connection streaming (maybe non-streaming) channel between processes, it's in user space.<br />If unspecified, an implementation defined default is applied (32768 bytes).<br />For example, 20Mi, 1Gi, 256Ki etc.<br />Note: that when the suffix is not provided, the value is interpreted as bytes. |
| `preconnect` | _[PreconnectPolicy](#preconnectpolicy)_ |  false  |  | Preconnect configures proactive upstream connections to reduce latency by establishing<br />connections before they’re needed and avoiding connection establishment overhead.<br />If unset, Envoy will fetch connections as needed to serve in-flight requests. |


#### BackendEndpoint



BackendEndpoint describes a backend endpoint, which can be either a fully-qualified domain name, IP address or unix domain socket
corresponding to Envoy's Address: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/address.proto#config-core-v3-address

_Appears in:_
- [BackendSpec](#backendspec)
- [ExtensionService](#extensionservice)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `hostname` | _string_ |  false  |  | Hostname defines an optional hostname for the backend endpoint. |
| `fqdn` | _[FQDNEndpoint](#fqdnendpoint)_ |  false  |  | FQDN defines a FQDN endpoint |
| `ip` | _[IPEndpoint](#ipendpoint)_ |  false  |  | IP defines an IP endpoint. Supports both IPv4 and IPv6 addresses. |
| `unix` | _[UnixSocket](#unixsocket)_ |  false  |  | Unix defines the unix domain socket endpoint |
| `zone` | _string_ |  false  |  | Zone defines the service zone of the backend endpoint. |


#### BackendHTTP1Settings



BackendHTTP1Settings provides HTTP/1 configuration for backend connections.
Setting this field to an empty value (http1: {}), or configuring any of its members,
forces explicit HTTP/1 for backend connections.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enableTrailers` | _boolean_ |  false  |  | EnableTrailers defines if HTTP/1 trailers should be proxied by Envoy. |
| `preserveHeaderCase` | _boolean_ |  false  |  | PreserveHeaderCase defines if Envoy should preserve the letter case of headers.<br />By default, Envoy will lowercase all the headers. |


#### BackendHTTP3Mode

_Underlying type:_ _string_

BackendHTTP3Mode determines when Envoy uses HTTP/3 to reach a backend.

_Appears in:_
- [BackendHTTP3Settings](#backendhttp3settings)

| Value | Description |
| ----- | ----------- |
| `Auto` | BackendHTTP3ModeAuto uses HTTP/3 only for backends that advertise support for it<br />through an alt-svc response header. Envoy races a QUIC connection against a TCP one<br />and uses whichever is established first, so it falls back to HTTP/1.1 or HTTP/2 when<br />QUIC is unavailable.<br /> | 
| `Always` | BackendHTTP3ModeAlways always uses HTTP/3, without falling back to TCP. Use this only<br />in environments where the backend is known to speak HTTP/3. Active health checks are<br />still sent over TLS on TCP, so a backend with an active health check must also accept<br />TCP on the same port.<br /> | 


#### BackendHTTP3Settings



BackendHTTP3Settings provides HTTP/3 configuration for backend connections.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `mode` | _[BackendHTTP3Mode](#backendhttp3mode)_ |  false  |  | Mode determines when HTTP/3 is used to reach the backend.<br />Defaults to Auto, which only uses HTTP/3 for backends advertising it via alt-svc. |


#### BackendMetrics





_Appears in:_
- [BackendTelemetry](#backendtelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `routeStatName` | _string_ |  false  |  | RouteStatName defines the value of the Route stat_prefix, determining how the route stats are named.<br />For more details, see envoy docs: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#config-route-v3-route<br />The supported operators for this pattern are:<br />%ROUTE_NAME%: name of Gateway API xRoute resource<br />%ROUTE_NAMESPACE%: namespace of Gateway API xRoute resource<br />%ROUTE_KIND%: kind of Gateway API xRoute resource<br />Example: %ROUTE_KIND%/%ROUTE_NAMESPACE%/%ROUTE_NAME% => httproute/my-ns/my-route<br />Disabled by default. |


#### BackendRef



BackendRef defines how an ObjectReference that is specific to BackendRef.

_Appears in:_
- [ALSEnvoyProxyAccessLog](#alsenvoyproxyaccesslog)
- [BackendCluster](#backendcluster)
- [ExtProc](#extproc)
- [GRPCExtAuthService](#grpcextauthservice)
- [HTTPExtAuthService](#httpextauthservice)
- [OIDCProvider](#oidcprovider)
- [OpenTelemetryEnvoyProxyAccessLog](#opentelemetryenvoyproxyaccesslog)
- [ProxyOpenTelemetrySink](#proxyopentelemetrysink)
- [RemoteJWKS](#remotejwks)
- [TracingProvider](#tracingprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `group` | _[Group](#group)_ |  false  |  | Group is the group of the referent. For example, "gateway.networking.k8s.io".<br />When unspecified or empty string, core API group is inferred. |
| `kind` | _[Kind](#kind)_ |  false  | Service | Kind is the Kubernetes resource kind of the referent. For example<br />"Service".<br />Defaults to "Service" when not specified.<br />ExternalName services can refer to CNAME DNS records that may live<br />outside of the cluster and as such are difficult to reason about in<br />terms of conformance. They also may not be safe to forward to (see<br />CVE-2021-25740 for more information). Implementations SHOULD NOT<br />support ExternalName Services.<br />Support: Core (Services with a type other than ExternalName)<br />Support: Implementation-specific (Services with type ExternalName) |
| `name` | _[ObjectName](#objectname)_ |  true  |  | Name is the name of the referent. |
| `namespace` | _[Namespace](#namespace)_ |  false  |  | Namespace is the namespace of the backend. When unspecified, the local<br />namespace is inferred.<br />Note that when a namespace different than the local namespace is specified,<br />a ReferenceGrant object is required in the referent namespace to allow that<br />namespace's owner to accept the reference. See the ReferenceGrant<br />documentation for details.<br />Support: Core |
| `port` | _[PortNumber](#portnumber)_ |  false  |  | Port specifies the destination port number to use for this resource.<br />Port is required when the referent is a Kubernetes Service. In this<br />case, the port number is the service port number, not the target port.<br />For other resources, destination port might be derived from the referent<br />resource or this field. |
| `weight` | _integer_ |  false  | 1 | Weight specifies the proportion of requests forwarded to the referenced<br />backend. This is computed as weight/(sum of all weights in this<br />BackendRefs list). For non-zero values, there may be some epsilon from<br />the exact proportion defined here depending on the precision an<br />implementation supports. Weight is not a percentage and the sum of<br />weights does not need to equal 100.<br />If only one backend is specified and it has a weight greater than 0, 100%<br />of the traffic is forwarded to that backend. If weight is set to 0, no<br />traffic should be forwarded for this entry. If unspecified, weight<br />defaults to 1.<br />Support for this field varies based on the context where used. |
| `fallback` | _boolean_ |  false  |  | Fallback indicates whether the backend is designated as a fallback.<br />Multiple fallback backends can be configured.<br />It is highly recommended to configure active or passive health checks to ensure that failover can be detected<br />when the active backends become unhealthy and to automatically readjust once the primary backends are healthy again.<br />The overprovisioning factor is set to 1.4, meaning the fallback backends will only start receiving traffic when<br />the health of the active backends falls below 72%. |


#### BackendSettings



BackendSettings provides the various knobs that can be set to control how traffic to a given
backend will be configured. It embeds ClusterSettings (CDS-only fields) and adds
route-level fields like Retry.

_Appears in:_
- [ALSEnvoyProxyAccessLog](#alsenvoyproxyaccesslog)
- [BackendCluster](#backendcluster)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ExtProc](#extproc)
- [GRPCExtAuthService](#grpcextauthservice)
- [HTTPExtAuthService](#httpextauthservice)
- [OIDCProvider](#oidcprovider)
- [OpenTelemetryEnvoyProxyAccessLog](#opentelemetryenvoyproxyaccesslog)
- [ProxyOpenTelemetrySink](#proxyopentelemetrysink)
- [RemoteJWKS](#remotejwks)
- [TracingProvider](#tracingprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `loadBalancer` | _[LoadBalancer](#loadbalancer)_ |  false  |  | LoadBalancer policy to apply when routing traffic from the gateway to<br />the backend endpoints. Defaults to `LeastRequest`. |
| `proxyProtocol` | _[ProxyProtocol](#proxyprotocol)_ |  false  |  | ProxyProtocol enables the Proxy Protocol when communicating with the backend. |
| `tcpKeepalive` | _[TCPKeepalive](#tcpkeepalive)_ |  false  |  | TcpKeepalive settings associated with the upstream client connection.<br />Disabled by default. |
| `healthCheck` | _[HealthCheck](#healthcheck)_ |  false  |  | HealthCheck allows gateway to perform active health checking on backends. |
| `circuitBreaker` | _[CircuitBreaker](#circuitbreaker)_ |  false  |  | Circuit Breaker settings for the upstream connections and requests.<br />If not set, circuit breakers will be enabled with the default thresholds |
| `timeout` | _[Timeout](#timeout)_ |  false  |  | Timeout settings for the backend connections. |
| `connection` | _[BackendConnection](#backendconnection)_ |  false  |  | Connection includes backend connection settings. |
| `dns` | _[DNS](#dns)_ |  false  |  | DNS includes dns resolution settings. |
| `http2` | _[HTTP2Settings](#http2settings)_ |  false  |  | HTTP2 provides HTTP/2 configuration for backend connections. |
| `http3` | _[BackendHTTP3Settings](#backendhttp3settings)_ |  false  |  | HTTP3 enables HTTP/3 for backend connections.<br />HTTP/3 always runs over TLS, so the backend must be configured<br />with TLS through a BackendTLSPolicy or the Backend's spec.tls.<br />HTTP/3 is only supported for the backends of a route, through<br />BackendTrafficPolicy. It is rejected for the backends of other<br />resources, such as the external services of a SecurityPolicy<br />or EnvoyExtensionPolicy and the sinks of an EnvoyProxy. |
| `http1` | _[BackendHTTP1Settings](#backendhttp1settings)_ |  false  |  | HTTP1 provides HTTP/1 configuration for backend connections.<br />When both this field and the deprecated HTTP1 field on ClientTrafficPolicy are set,<br />this field takes precedence for backend (upstream) traffic.<br />Behavior when targeting route kinds that do not use HTTP/1:<br />  - GRPCRoute, TCPRoute, TLSRoute, UDPRoute: targeting these route kinds<br />    directly adds a Warning condition on the policy; the field is ignored.<br />  - Gateway / ListenerSet / sectionName targets: this field is silently<br />    ignored for any GRPCRoute, TCPRoute, TLSRoute, or UDPRoute destinations<br />    beneath that target; no warning is emitted.<br />  - gRPC-only external services (ExtProc, gRPC ExtAuth, ALS, OpenTelemetry<br />    access log/metrics, tracing providers): rejected at admission on their<br />    own BackendSettings via separate validation rules. |
| `retry` | _[Retry](#retry)_ |  false  |  | Retry provides more advanced usage, allowing users to customize the number of retries, retry fallback strategy, and retry triggering conditions.<br />If not set, retry will be disabled. |


#### BackendSpec



BackendSpec describes the desired state of BackendSpec.

_Appears in:_
- [Backend](#backend)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[BackendType](#backendtype)_ |  false  | Endpoints | Type defines the type of the backend. Defaults to "Endpoints" |
| `endpoints` | _[BackendEndpoint](#backendendpoint) array_ |  true  |  | Endpoints defines the endpoints to be used when connecting to the backend. |
| `kubernetesService` | _[KubernetesServiceReference](#kubernetesservicereference)_ |  false  |  | KubernetesService defines the Kubernetes Service to be used when connecting to the backend.<br />It must be set when Type is KubernetesService, and must not be set otherwise.<br />The endpoints of the Service are discovered from its EndpointSlices, exactly as they<br />are for a Service backendRef, so the resulting cluster keeps pod-level load balancing,<br />health checking, session persistence, endpoint draining and zone awareness. |
| `appProtocols` | _[AppProtocolType](#appprotocoltype) array_ |  false  |  | AppProtocols defines the application protocols to be supported when connecting to the backend.<br />For a KubernetesService backend, this takes precedence over the appProtocol of the Service port. |
| `fallback` | _boolean_ |  false  |  | Fallback indicates whether the backend is designated as a fallback.<br />It is highly recommended to configure active or passive health checks to ensure that failover can be detected<br />when the active backends become unhealthy and to automatically readjust once the primary backends are healthy again.<br />The overprovisioning factor is set to 1.4, meaning the fallback backends will only start receiving traffic when<br />the health of the active backends falls below 72%. |
| `tls` | _[BackendTLSSettings](#backendtlssettings)_ |  false  |  | TLS defines the TLS settings for the backend.<br />If TLS is specified here and a BackendTLSPolicy is also configured for the backend, the final TLS settings will<br />be a merge of both configurations. In case of overlapping fields, the values defined in the BackendTLSPolicy will<br />take precedence. |


#### BackendStatus



BackendStatus defines the state of Backend

_Appears in:_
- [Backend](#backend)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `conditions` | _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#condition-v1-meta) array_ |  false  |  | Conditions describe the current conditions of the Backend. |


#### BackendTLSConfig



BackendTLSConfig describes the BackendTLS configuration for Envoy Proxy.

_Appears in:_
- [BackendTLSSettings](#backendtlssettings)
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `clientCertificateRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  false  |  | ClientCertificateRef defines the reference to a Kubernetes Secret that contains<br />the client certificate and private key for Envoy to use when connecting to<br />backend services and external services, such as ExtAuth, ALS, OpenTelemetry, etc.<br />The Secret must be in the same namespace as the EnvoyProxy or Backend resource<br />that references it.<br />Cross-namespace references are not supported, even with a ReferenceGrant.<br />The ReferenceGrant requirement in the namespace field's description is inherited<br />from the Gateway API SecretObjectReference type and does not apply to this field. |
| `minVersion` | _[TLSVersion](#tlsversion)_ |  false  |  | Min specifies the minimal TLS protocol version to allow.<br />The default is TLS 1.2 if this is not specified. |
| `maxVersion` | _[TLSVersion](#tlsversion)_ |  false  |  | Max specifies the maximal TLS protocol version to allow<br />The default is TLS 1.3 if this is not specified. |
| `ciphers` | _string array_ |  false  |  | Ciphers specifies the set of cipher suites supported when<br />negotiating TLS 1.0 - 1.2. This setting has no effect for TLS 1.3.<br />For Envoy TLS cipher suite configuration semantics and default cipher<br />lists, see the Envoy documentation:<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#extensions-transport-sockets-tls-v3-tlsparameters<br />Supported cipher suite names:<br />- ECDHE-ECDSA-AES128-GCM-SHA256<br />- ECDHE-RSA-AES128-GCM-SHA256<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384<br />- ECDHE-ECDSA-CHACHA20-POLY1305<br />- ECDHE-RSA-CHACHA20-POLY1305<br />- ECDHE-ECDSA-AES128-SHA<br />- ECDHE-RSA-AES128-SHA<br />- AES128-GCM-SHA256<br />- AES128-SHA<br />- ECDHE-ECDSA-AES256-SHA<br />- ECDHE-RSA-AES256-SHA<br />- AES256-GCM-SHA384<br />- AES256-SHA<br />Supported IANA/RFC aliases:<br />- TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256<br />- TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256<br />- TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384<br />- TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384<br />- TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256<br />- TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256<br />- TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA<br />- TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA<br />- TLS_RSA_WITH_AES_128_GCM_SHA256<br />- TLS_RSA_WITH_AES_128_CBC_SHA<br />- TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA<br />- TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA<br />- TLS_RSA_WITH_AES_256_GCM_SHA384<br />- TLS_RSA_WITH_AES_256_CBC_SHA<br />In non-FIPS Envoy Proxy builds the default cipher list is:<br />- [ECDHE-ECDSA-AES128-GCM-SHA256\|ECDHE-ECDSA-CHACHA20-POLY1305]<br />- [ECDHE-RSA-AES128-GCM-SHA256\|ECDHE-RSA-CHACHA20-POLY1305]<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384<br />In builds using BoringSSL FIPS the default cipher list is:<br />- ECDHE-ECDSA-AES128-GCM-SHA256<br />- ECDHE-RSA-AES128-GCM-SHA256<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384 |
| `ecdhCurves` | _string array_ |  false  |  | ECDHCurves specifies the set of supported ECDH curves.<br />In non-FIPS Envoy Proxy builds the default curves are:<br />- X25519<br />- P-256<br />In builds using BoringSSL FIPS the default curve is:<br />- P-256 |
| `signatureAlgorithms` | _string array_ |  false  |  | SignatureAlgorithms specifies which signature algorithms the listener should<br />support. |
| `alpnProtocols` | _[ALPNProtocol](#alpnprotocol) array_ |  false  |  | ALPNProtocols supplies the list of ALPN protocols that should be<br />exposed by the listener or used by the proxy to connect to the backend.<br />Defaults:<br />1. HTTPS Routes: h2 and http/1.1 are enabled in listener context.<br />2. Other Routes: ALPN is disabled.<br />3. Backends: proxy uses the appropriate ALPN options for the backend protocol.<br />When an empty list is provided, the ALPN TLS extension is disabled.<br />Defaults to [h2, http/1.1] if not specified.<br />Typical Supported values are:<br />- http/1.0<br />- http/1.1<br />- h2 |
| `fingerprints` | _[TLSFingerprintType](#tlsfingerprinttype) array_ |  false  |  | Fingerprints specifies TLS client fingerprinting.<br />When specified, a JAX fingerprint derived from the client’s TLS handshake<br />is generated. The fingerprint can be logged in access logs or<br />forwarded to upstream services using request headers.<br />Fingerprinting is disabled if not specified.<br />Supported values are:<br />- JA3<br />- JA4 |
| `compliancePolicies` | _[TLSCompliancePolicy](#tlscompliancepolicy) array_ |  false  |  | CompliancePolicies specifies the TLS compliance policies to apply.<br />A compliance policy restricts the TLS protocol versions, cipher suites, key<br />agreement groups and signature algorithms together, following the BoringSSL<br />compliance policy of the same name. Unlike Ciphers, it also restricts the<br />TLS 1.3 cipher suites.<br />The policy is applied after MinVersion, MaxVersion, Ciphers, ECDHCurves and<br />SignatureAlgorithms, and may override them. Values of those fields that are<br />outside the policy have no effect, and a combination that leaves no value<br />allowed by the policy causes the TLS handshake to fail.<br />Envoy supports at most one compliance policy.<br />For more details, see the Envoy documentation:<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#envoy-v3-api-enum-extensions-transport-sockets-tls-v3-tlsparameters-compliancepolicy<br />Supported values are:<br />- FIPS_202205<br />- CNSA1_202603<br />- CNSA2_202603 |


#### BackendTLSSettings



BackendTLSSettings holds the TLS settings for the backend.

_Appears in:_
- [BackendSpec](#backendspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `caCertificateRefs` | _[LocalObjectReference](#localobjectreference) array_ |  false  |  | CACertificateRefs contains one or more references to Kubernetes objects that<br />contain TLS certificates of the Certificate Authorities that can be used<br />as a trust anchor to validate the certificates presented by the backend.<br />A single reference to a Kubernetes ConfigMap or a Kubernetes Secret,<br />with the CA certificate in a key named `ca.crt` is currently supported.<br />If CACertificateRefs is empty or unspecified, then WellKnownCACertificates must be<br />specified. Only one of CACertificateRefs or WellKnownCACertificates may be specified,<br />not both. |
| `wellKnownCACertificates` | _[WellKnownCACertificatesType](#wellknowncacertificatestype)_ |  false  |  | WellKnownCACertificates specifies whether system CA certificates may be used in<br />the TLS handshake between the gateway and backend pod.<br />If WellKnownCACertificates is unspecified or empty (""), then CACertificateRefs<br />must be specified with at least one entry for a valid configuration. Only one of<br />CACertificateRefs or WellKnownCACertificates may be specified, not both. |
| `insecureSkipVerify` | _boolean_ |  false  | false | InsecureSkipVerify indicates whether the upstream's certificate verification<br />should be skipped. Defaults to "false". |
| `sni` | _[PreciseHostname](#precisehostname)_ |  false  |  | SNI specifies the fixed SNI value used when establishing an upstream TLS connection to the backend.<br />Envoy Gateway will use the HTTP host header value for SNI, when all resources referenced in BackendRefs are:<br />1. Backend resources that do not set SNI, or<br />2. Service/ServiceImport resources that do not have a BackendTLSPolicy attached to them<br />If a BackendTLSPolicy is attached to the Backend resource, the BackendTLSPolicy's validation.hostname<br />value takes precedence over this field.<br />If no BackendTLSPolicy validation.hostname applies and both this field and AutoSNIFromEndpointHostname<br />are unset, Envoy Gateway configures Envoy to set the upstream SNI from the downstream HTTP host/authority header. |
| `autoSNIFromEndpointHostname` | _boolean_ |  false  |  | AutoSNIFromEndpointHostname indicates whether the upstream endpoint's hostname should be used as the SNI value<br />when establishing a TLS connection to the backend.<br />This uses the resolved hostname of the upstream endpoint (e.g., from the Backend Endpoints list),<br />rather than a static value.<br />Mutually exclusive with SNI. When a BackendTLSPolicy is attached, its Hostname value takes<br />precedence and AutoSNIFromEndpointHostname is ignored. |


#### BackendTelemetry





_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `tracing` | _[Tracing](#tracing)_ |  false  |  | Tracing configures the tracing settings for the backend or HTTPRoute.<br />This takes precedence over EnvoyProxy tracing when set. |
| `metrics` | _[BackendMetrics](#backendmetrics)_ |  false  |  | Metrics defines metrics configuration for the backend or Route. |


#### BackendTrafficPolicy



BackendTrafficPolicy allows the user to configure the behavior of the connection
between the Envoy Proxy listener and the backend service.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`BackendTrafficPolicy`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  true  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[BackendTrafficPolicySpec](#backendtrafficpolicyspec)_ |  true  |  | spec defines the desired state of BackendTrafficPolicy. |
| `status` | _[PolicyStatus](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#policystatus)_ |  true  |  | status defines the current status of BackendTrafficPolicy. |


#### BackendTrafficPolicySpec



BackendTrafficPolicySpec defines the desired state of BackendTrafficPolicy.

Backend-targeted BackendTrafficPolicy (Service/ServiceImport/Backend targets) only applies to
a backend that resolves into a merged Envoy cluster (requires the MergeBackends EnvoyProxy
feature). A backend that never merges for any reason does not get the policy applied.

_Appears in:_
- [BackendTrafficPolicy](#backendtrafficpolicy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `targetRef` | _[LocalPolicyTargetReferenceWithSectionName](#localpolicytargetreferencewithsectionname)_ |  true  |  | TargetRef is the name of the resource this policy is being attached to.<br />This policy and the TargetRef MUST be in the same namespace for this<br />Policy to have effect<br />Deprecated: use targetRefs/targetSelectors instead. This field will be removed in v1.11. |
| `targetRefs` | _LocalPolicyTargetReferenceWithSectionName array_ |  true  |  | TargetRefs are the names of the Gateway resources this policy<br />is being attached to. |
| `targetSelectors` | _[TargetSelector](#targetselector) array_ |  true  |  | TargetSelectors allow targeting resources for this policy based on labels |
| `loadBalancer` | _[LoadBalancer](#loadbalancer)_ |  false  |  | LoadBalancer policy to apply when routing traffic from the gateway to<br />the backend endpoints. Defaults to `LeastRequest`. |
| `proxyProtocol` | _[ProxyProtocol](#proxyprotocol)_ |  false  |  | ProxyProtocol enables the Proxy Protocol when communicating with the backend. |
| `tcpKeepalive` | _[TCPKeepalive](#tcpkeepalive)_ |  false  |  | TcpKeepalive settings associated with the upstream client connection.<br />Disabled by default. |
| `healthCheck` | _[HealthCheck](#healthcheck)_ |  false  |  | HealthCheck allows gateway to perform active health checking on backends. |
| `circuitBreaker` | _[CircuitBreaker](#circuitbreaker)_ |  false  |  | Circuit Breaker settings for the upstream connections and requests.<br />If not set, circuit breakers will be enabled with the default thresholds |
| `timeout` | _[Timeout](#timeout)_ |  false  |  | Timeout settings for the backend connections. |
| `connection` | _[BackendConnection](#backendconnection)_ |  false  |  | Connection includes backend connection settings. |
| `dns` | _[DNS](#dns)_ |  false  |  | DNS includes dns resolution settings. |
| `http2` | _[HTTP2Settings](#http2settings)_ |  false  |  | HTTP2 provides HTTP/2 configuration for backend connections. |
| `http3` | _[BackendHTTP3Settings](#backendhttp3settings)_ |  false  |  | HTTP3 enables HTTP/3 for backend connections.<br />HTTP/3 always runs over TLS, so the backend must be configured<br />with TLS through a BackendTLSPolicy or the Backend's spec.tls.<br />HTTP/3 is only supported for the backends of a route, through<br />BackendTrafficPolicy. It is rejected for the backends of other<br />resources, such as the external services of a SecurityPolicy<br />or EnvoyExtensionPolicy and the sinks of an EnvoyProxy. |
| `http1` | _[BackendHTTP1Settings](#backendhttp1settings)_ |  false  |  | HTTP1 provides HTTP/1 configuration for backend connections.<br />When both this field and the deprecated HTTP1 field on ClientTrafficPolicy are set,<br />this field takes precedence for backend (upstream) traffic.<br />Behavior when targeting route kinds that do not use HTTP/1:<br />  - GRPCRoute, TCPRoute, TLSRoute, UDPRoute: targeting these route kinds<br />    directly adds a Warning condition on the policy; the field is ignored.<br />  - Gateway / ListenerSet / sectionName targets: this field is silently<br />    ignored for any GRPCRoute, TCPRoute, TLSRoute, or UDPRoute destinations<br />    beneath that target; no warning is emitted.<br />  - gRPC-only external services (ExtProc, gRPC ExtAuth, ALS, OpenTelemetry<br />    access log/metrics, tracing providers): rejected at admission on their<br />    own BackendSettings via separate validation rules. |
| `retry` | _[Retry](#retry)_ |  false  |  | Retry provides more advanced usage, allowing users to customize the number of retries, retry fallback strategy, and retry triggering conditions.<br />If not set, retry will be disabled. |
| `mergeType` | _[MergeType](#mergetype)_ |  false  |  | MergeType determines how this configuration is merged with existing BackendTrafficPolicy<br />configurations targeting a parent resource. When set, this configuration will be merged<br />into the closest parent BackendTrafficPolicy in the route's attachment hierarchy (for<br />example, one targeting a Gateway, Gateway listener, ListenerSet, or ListenerSet listener).<br />This field can only be set when targeting xRoute or backend (Service/ServiceImport/Backend)<br />resources, and is required when targeting a backend.<br />If unset, no merging occurs, and only the most specific configuration takes effect. |
| `rateLimit` | _[RateLimitSpec](#ratelimitspec)_ |  false  |  | RateLimit allows the user to limit the number of incoming requests<br />to a predefined value based on attributes within the traffic flow. |
| `bandwidthLimit` | _[BandwidthLimitSpec](#bandwidthlimitspec)_ |  false  |  | BandwidthLimit allows the user to limit the bandwidth of traffic<br />sent to and received from the backend. |
| `faultInjection` | _[FaultInjection](#faultinjection)_ |  false  |  | FaultInjection defines the fault injection policy to be applied. This configuration can be used to<br />inject delays and abort requests to mimic failure scenarios such as service failures and overloads |
| `admissionControl` | _[AdmissionControl](#admissioncontrol)_ |  false  |  | AdmissionControl defines the admission control policy to be applied. This configuration<br />probabilistically rejects requests based on the success rate of previous requests in a<br />configurable sliding time window. |
| `useClientProtocol` | _boolean_ |  false  |  | UseClientProtocol configures Envoy to prefer sending requests to backends using<br />the same HTTP protocol that the incoming request used. Defaults to false, which means<br />that Envoy will use the protocol indicated by the attached BackendRef. |
| `compression` | _[Compression](#compression) array_ |  false  |  | The compression config for the http streams.<br />Deprecated: Use Compressor instead. This field will be removed in v1.11. |
| `compressor` | _[Compression](#compression) array_ |  false  |  | The compressor config for the http streams.<br />This provides more granular control over compression configuration.<br />Order matters: The first compressor in the list is preferred when q-values in Accept-Encoding are equal. |
| `responseOverride` | _[ResponseOverride](#responseoverride) array_ |  false  |  | ResponseOverride defines the configuration to override specific responses with a custom one.<br />If multiple configurations are specified, the first one to match wins. |
| `httpUpgrade` | _[ProtocolUpgradeConfig](#protocolupgradeconfig) array_ |  false  |  | HTTPUpgrade defines the configuration for HTTP protocol upgrades.<br />If not specified, the default upgrade configuration (websocket) will be used.<br />However, if requestBuffer is configured with mode BufferAndLimit, the default<br />upgrade configuration will be ignored. |
| `requestBuffer` | _[RequestBuffer](#requestbuffer)_ |  false  |  | RequestBuffer configures how much of a request body Envoy is allowed to buffer for a route,<br />and whether the gateway fully buffers each request before forwarding it upstream.<br />A request whose buffered body exceeds the configured limit is rejected with HTTP 413 Content Too<br />Large. How much of a request is buffered, and therefore whether the limit acts as a maximum request<br />body size, depends on the mode: see the mode field.<br />Buffering increases memory usage for Envoy that should be accounted for in your deployment settings. |
| `telemetry` | _[BackendTelemetry](#backendtelemetry)_ |  false  |  | Telemetry configures the telemetry settings for the policy target (Gateway or xRoute).<br />This will override the telemetry settings in the EnvoyProxy resource. |
| `routingType` | _[RoutingType](#routingtype)_ |  false  |  | RoutingType can be set to "Service" to use the Service Cluster IP for routing to the backend,<br />or it can be set to "Endpoint" to use Endpoint routing.<br />When specified, this overrides the EnvoyProxy-level setting for the relevant targetRefs.<br />If not specified, the EnvoyProxy-level setting is used. |


#### BackendType

_Underlying type:_ _string_

BackendType defines the type of the Backend.

_Appears in:_
- [BackendSpec](#backendspec)

| Value | Description |
| ----- | ----------- |
| `Endpoints` | BackendTypeEndpoints defines the type of the backend as Endpoints.<br /> | 
| `DynamicResolver` | BackendTypeDynamicResolver defines the type of the backend as DynamicResolver.<br />When a backend is of type DynamicResolver, the Envoy will resolve the upstream<br />ip address and port from the host header of the incoming request. If the ip address<br />is directly set in the host header, the Envoy will use the ip address and port as the<br />upstream address. If the hostname is set in the host header, the Envoy will resolve the<br />ip address and port from the hostname using the DNS resolver.<br /> | 
| `KubernetesService` | BackendTypeKubernetesService defines the type of the backend as a Kubernetes Service.<br />When a backend is of type KubernetesService, Envoy Gateway watches the EndpointSlices<br />of the referenced Service and programs them as EDS endpoints, the same as it does for a<br />Service backendRef. This lets the Backend-only settings, such as TLS and appProtocols,<br />be layered on top of Service endpoint semantics instead of a DNS cluster.<br /> | 


#### BackendUtilization



BackendUtilization defines configuration for Envoy's Backend Utilization policy.
It uses Open Resource Cost Application (ORCA) load metrics reported by endpoints to make load balancing decisions.
These metrics are typically sent by the backend service in response headers or trailers.

The backend should report these metrics in header/trailer as one of the following formats:
- Binary: `endpoint-load-metrics-bin` with base64-encoded serialized `OrcaLoadReport` proto.
- JSON: `endpoint-load-metrics` with JSON-encoded `OrcaLoadReport` proto, e.g., `JSON {"cpu_utilization": 0.3}`.
- TEXT: `endpoint-load-metrics` with comma-separated key-value pairs, e.g., `TEXT cpu=0.3,mem=0.8`.

By default, Envoy Gateway removes these ORCA response headers/trailers before sending the response to the client
(see KeepResponseHeaders). If you need the downstream client to see them, set KeepResponseHeaders to true.

See Envoy proto: envoy.extensions.load_balancing_policies.client_side_weighted_round_robin.v3.ClientSideWeightedRoundRobin
See ORCA Load Report proto: xds.data.orca.v3.orca_load_report.proto

_Appears in:_
- [LoadBalancer](#loadbalancer)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `blackoutPeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | A given endpoint must report load metrics continuously for at least this long before the endpoint weight will be used.<br />Default is 10s. |
| `weightExpirationPeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | If a given endpoint has not reported load metrics in this long, stop using the reported weight. Defaults to 3m. |
| `weightUpdatePeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | How often endpoint weights are recalculated. Values less than 100ms are capped at 100ms. Default 1s. |
| `errorUtilizationPenaltyPercent` | _integer_ |  false  |  | ErrorUtilizationPenaltyPercent adjusts endpoint weights based on the error rate (eps/qps).<br />This is expressed as a percentage-based integer where 100 represents 1.0, 150 represents 1.5, etc.<br />For example:<br />- 100 => 1.0x<br />- 120 => 1.2x<br />- 200 => 2.0x<br />Must be non-negative. |
| `metricNamesForComputingUtilization` | _string array_ |  false  |  | Metric names used to compute utilization if application_utilization is not set.<br />For map fields in ORCA proto, use the form "<map_field>.<key>", e.g., "named_metrics.foo". |
| `keepResponseHeaders` | _boolean_ |  false  | false | KeepResponseHeaders keeps the ORCA load report headers/trailers before sending the response to the client.<br />Defaults to false. |
| `outOfBand` | _[OutOfBandReporting](#outofbandreporting)_ |  false  |  | OutOfBand enables out-of-band ORCA load reporting. When set, Envoy opens a<br />server-streaming gRPC connection to each endpoint's<br />xds.service.orca.v3.OpenRcaService/StreamCoreMetrics and pulls load<br />reports periodically, instead of relying on in-band ORCA metrics<br />carried in response headers/trailers.<br />The backend must implement OpenRcaService for this to take effect. |


#### BandwidthLimitRequestConfig



BandwidthLimitRequestConfig defines the bandwidth limit configuration for the request direction.

_Appears in:_
- [BandwidthLimitSpec](#bandwidthlimitspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `limit` | _[BandwidthLimitValue](#bandwidthlimitvalue)_ |  true  |  | Limit specifies the bandwidth limit as a bytes-per-unit throughput rate. |


#### BandwidthLimitResponseConfig



BandwidthLimitResponseConfig defines the bandwidth limit configuration for the response direction.

_Appears in:_
- [BandwidthLimitSpec](#bandwidthlimitspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `limit` | _[BandwidthLimitValue](#bandwidthlimitvalue)_ |  true  |  | Limit specifies the bandwidth limit as a bytes-per-unit throughput rate. |
| `responseTrailers` | _[BandwidthLimitResponseTrailers](#bandwidthlimitresponsetrailers)_ |  false  |  | ResponseTrailers configures the trailer headers appended to responses<br />when bandwidth limiting introduces delays. |


#### BandwidthLimitResponseTrailers



BandwidthLimitResponseTrailers defines the trailer headers appended to responses.

_Appears in:_
- [BandwidthLimitResponseConfig](#bandwidthlimitresponseconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `prefix` | _string_ |  false  |  | Prefix is prepended to each trailer header name.<br />If not set, no prefix is added and the trailers are named as-is.<br />For example, setting "x-eg" produces trailers such as "x-eg-bandwidth-request-delay-ms",<br />while leaving it unset produces "bandwidth-request-delay-ms".<br />The following four trailers can be added:<br />"bandwidth-request-delay-ms" is delay time in milliseconds it took for the request stream transfer<br />including request body transfer time and the time added by the filter.<br />"bandwidth-response-delay-ms" is delay time in milliseconds it took for the response stream transfer<br />including response body transfer time and the time added by the filter.<br />"bandwidth-request-filter-delay-ms" is delay time in milliseconds in request stream transfer added by the filter.<br />"bandwidth-response-filter-delay-ms" is delay time in milliseconds that added by the filter. |


#### BandwidthLimitSpec



BandwidthLimitSpec defines the desired state of BandwidthLimit.

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `request` | _[BandwidthLimitRequestConfig](#bandwidthlimitrequestconfig)_ |  false  |  | Request configures bandwidth limits for traffic sent to the backend. |
| `response` | _[BandwidthLimitResponseConfig](#bandwidthlimitresponseconfig)_ |  false  |  | Response configures bandwidth limits for traffic sent from the backend. |


#### BandwidthLimitUnit

_Underlying type:_ _string_

BandwidthLimitUnit specifies the intervals for setting bandwidth limits.
Valid BandwidthLimitUnit values are "Second", "Minute", "Hour".

_Appears in:_
- [BandwidthLimitValue](#bandwidthlimitvalue)

| Value | Description |
| ----- | ----------- |
| `Second` | BandwidthLimitUnitSecond specifies the bandwidth limit interval to be 1 second.<br /> | 
| `Minute` | BandwidthLimitUnitMinute specifies the bandwidth limit interval to be 1 minute.<br /> | 
| `Hour` | BandwidthLimitUnitHour specifies the bandwidth limit interval to be 1 hour.<br /> | 


#### BandwidthLimitValue



BandwidthLimitValue defines the bandwidth limit value and its time unit.

_Appears in:_
- [BandwidthLimitRequestConfig](#bandwidthlimitrequestconfig)
- [BandwidthLimitResponseConfig](#bandwidthlimitresponseconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `value` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  true  |  | Value specifies the bandwidth limit. |
| `unit` | _[BandwidthLimitUnit](#bandwidthlimitunit)_ |  true  |  | Unit specifies the time unit for the bandwidth limit (e.g. Second, Minute, Hour). |


#### BasicAuth



BasicAuth defines the configuration for 	the HTTP Basic Authentication.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `users` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  true  |  | The Kubernetes secret which contains the username-password pairs in<br />htpasswd format, used to verify user credentials in the "Authorization"<br />header.<br />This is an Opaque secret. The username-password pairs should be stored in<br />the key ".htpasswd". As the key name indicates, the value needs to be the<br />htpasswd format, for example: "user1:\{SHA\}hashed_user1_password".<br />Right now, only SHA hash algorithm is supported.<br />Reference to https://httpd.apache.org/docs/2.4/programs/htpasswd.html<br />for more details. |
| `forwardUsernameHeader` | _string_ |  false  |  | This field specifies the header name to forward a successfully authenticated user to<br />the backend. The header will be added to the request with the username as the value.<br />If it is not specified, the username will not be forwarded. |


#### BodyToExtAuth



BodyToExtAuth defines the Body to Ext Auth configuration

_Appears in:_
- [ExtAuth](#extauth)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `maxRequestBytes` | _integer_ |  false  |  | MaxRequestBytes is the maximum size of a message body that the filter will hold in memory.<br />Envoy will return HTTP 413 and will not initiate the authorization process when buffer<br />reaches the number set in this field.<br />Note that this setting will have precedence over failOpen mode.<br />Defaults to 32768 bytes (32KiB), which matches the default per-connection buffer limit. |
| `packAsBytes` | _boolean_ |  false  |  | PackAsBytes, when true, sends the request body to the external authorization<br />service as raw bytes, populating the raw_body field of the HTTP request<br />attribute context. Otherwise, the body is sent as a UTF-8 string in the body field.<br />This field is only supported for gRPC external authorization services.<br />Defaults to false. |


#### BootstrapType

_Underlying type:_ _string_

BootstrapType defines the types of bootstrap supported by Envoy Gateway.

_Appears in:_
- [ProxyBootstrap](#proxybootstrap)

| Value | Description |
| ----- | ----------- |
| `Merge` | Merge merges the provided bootstrap with the default one. The provided bootstrap can add or override a value<br />within a map, or add a new value to a list.<br />Please note that the provided bootstrap can't override a value within a list.<br /> | 
| `Replace` | Replace replaces the default bootstrap with the provided one.<br /> | 
| `JSONPatch` | JSONPatch applies the provided JSONPatches to the default bootstrap.<br /> | 


#### BrotliCompressor



BrotliCompressor defines the config for the Brotli compressor.
The default values can be found here:
https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/compression/brotli/compressor/v3/brotli.proto#extension-envoy-compression-brotli-compressor

_Appears in:_
- [Compression](#compression)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `quality` | _integer_ |  false  |  | Quality controls the main compression speed-density lever, from 0 to 11.<br />The higher the quality, the slower the compression. If not set, defaults to 3. |
| `encoderMode` | _[BrotliEncoderMode](#brotliencodermode)_ |  false  |  | EncoderMode tunes the encoder for a specific input.<br />If not set, defaults to Default. |
| `windowBits` | _integer_ |  false  |  | WindowBits represents the base two logarithm of the compressor's window size,<br />from 10 to 24. Larger window results in better compression at the expense of<br />memory usage. If not set, defaults to 18. |
| `inputBlockBits` | _integer_ |  false  |  | InputBlockBits represents the base two logarithm of the compressor's input block<br />size, from 16 to 24. Larger input block results in better compression at the<br />expense of memory usage. If not set, defaults to 24. |
| `chunkSize` | _integer_ |  false  |  | ChunkSize is the size in bytes of the compressor's next output buffer, from<br />4096 to 65536. If not set, defaults to 4096. |
| `disableLiteralContextModeling` | _boolean_ |  false  |  | DisableLiteralContextModeling disables the "literal context modeling" format<br />feature. This flag is a "decoding-speed vs compression ratio" trade-off.<br />If not set, defaults to false. |


#### BrotliEncoderMode

_Underlying type:_ _string_

BrotliEncoderMode defines the modes to tune the Brotli encoder for a specific input.

_Appears in:_
- [BrotliCompressor](#brotlicompressor)

| Value | Description |
| ----- | ----------- |
| `Default` | BrotliEncoderModeDefault is the default encoder mode.<br /> | 
| `Generic` | BrotliEncoderModeGeneric tunes the encoder for any input.<br /> | 
| `Text` | BrotliEncoderModeText tunes the encoder for UTF-8 formatted text input.<br /> | 
| `Font` | BrotliEncoderModeFont tunes the encoder for WOFF 2.0 font input.<br /> | 


#### CELExpression

_Underlying type:_ _string_

CELExpression specifies a CEL expression.

_Appears in:_
- [AuthorizationRule](#authorizationrule)



#### CIDR

_Underlying type:_ _string_

CIDR defines a CIDR Address range.
A CIDR can be an IPv4 address range such as "192.168.1.0/24" or an IPv6 address range such as "2001:0db8:11a3:09d7::/64".

_Appears in:_
- [ConnectionPrincipal](#connectionprincipal)
- [Principal](#principal)
- [UDPPrincipal](#udpprincipal)
- [XForwardedForSettings](#xforwardedforsettings)



#### CORS



CORS defines the configuration for Cross-Origin Resource Sharing (CORS).

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `allowOrigins` | _[Origin](#origin) array_ |  false  |  | AllowOrigins defines the origins that are allowed to make requests.<br />It specifies the allowed origins in the Access-Control-Allow-Origin CORS response header.<br />The value "*" allows any origin to make requests. |
| `allowOriginRegexes` | _[CORSOriginRegex](#corsoriginregex) array_ |  false  |  | AllowOriginRegexes defines regular expressions that are matched against the Origin header.<br />It specifies additional allowed origins in the Access-Control-Allow-Origin CORS response header.<br />An origin is allowed when it matches any entry in AllowOrigins or AllowOriginRegexes. |
| `allowMethods` | _string array_ |  false  |  | AllowMethods defines the methods that are allowed to make requests.<br />It specifies the allowed methods in the Access-Control-Allow-Methods CORS response header..<br />The value "*" allows any method to be used. |
| `allowHeaders` | _string array_ |  false  |  | AllowHeaders defines the headers that are allowed to be sent with requests.<br />It specifies the allowed headers in the Access-Control-Allow-Headers CORS response header..<br />The value "*" allows any header to be sent. |
| `exposeHeaders` | _string array_ |  false  |  | ExposeHeaders defines which response headers should be made accessible to<br />scripts running in the browser.<br />It specifies the headers in the Access-Control-Expose-Headers CORS response header..<br />The value "*" allows any header to be exposed. |
| `maxAge` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxAge defines how long the results of a preflight request can be cached.<br />It specifies the value in the Access-Control-Max-Age CORS response header.. |
| `allowCredentials` | _boolean_ |  false  |  | AllowCredentials indicates whether a request can include user credentials<br />like cookies, authentication headers, or TLS client certificates.<br />It specifies the value in the Access-Control-Allow-Credentials CORS response header. |


#### CORSOriginRegex

_Underlying type:_ _string_

CORSOriginRegex is a regular expression that is matched against the full Origin header value,
including the scheme and the port if present.
The regex string must adhere to the syntax documented in
https://github.com/google/re2/wiki/Syntax, except for the \C escape sequence,
which is not supported.
A regular expression that matches the literal string "*" is rejected.
The value "*" in AllowOrigins allows any origin.

_Appears in:_
- [CORS](#cors)



#### CSRF



CSRF defines the configuration for the Cross-Site Request Forgery (CSRF) filter.
The CSRF filter checks that the Origin header in HTTP requests matches the destination,
preventing cross-origin mutating requests (POST, PUT, DELETE, PATCH) from being processed.
GET and HEAD requests are always allowed.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `shadowFraction` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | ShadowFraction represents the fraction of requests for which the CSRF policy is<br />evaluated in shadow (dry-run) mode. For these requests, the filter records whether<br />the request would have been allowed or rejected in the `csrf.request_valid` and<br />`csrf.request_invalid` stats, but always lets the request through. The remaining<br />requests are enforced, i.e. a mutating request with a missing or non-matching<br />Origin header is rejected with a 403.<br />Defaults to 0% (all requests are enforced) if not specified. Set it to 100% to<br />dry run the filter, watch the stats to find origins that would be rejected, then<br />lower it to roll enforcement out gradually. |
| `additionalOrigins` | _[Origin](#origin) array_ |  false  |  | AdditionalOrigins specifies additional origins that are allowed to make mutating<br />requests, beyond the destination origin. A request whose Origin header matches one<br />of them is allowed. The value "*" allows any origin, which effectively disables<br />origin validation.<br />Note: Envoy's CSRF filter compares the host and port of the origin only, so the<br />scheme is ignored: "https://www.example.com" and "http://www.example.com" are<br />equivalent here, and both allow the request regardless of the scheme the client<br />used. |


#### CircuitBreaker



CircuitBreaker defines the Circuit Breaker configuration.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `maxConnections` | _integer_ |  false  | 1024 | The maximum number of connections that Envoy will establish to the referenced backend defined within a xRoute rule.<br />For a UDPRoute, this limits the number of concurrent UDP sessions. The other circuit breaker thresholds are ignored. |
| `maxPendingRequests` | _integer_ |  false  | 1024 | The maximum number of pending requests that Envoy will queue to the referenced backend defined within a xRoute rule. |
| `maxParallelRequests` | _integer_ |  false  | 1024 | The maximum number of parallel requests that Envoy will make to the referenced backend defined within a xRoute rule. |
| `maxParallelRetries` | _integer_ |  false  | 1024 | The maximum number of parallel retries that Envoy will make to the referenced backend defined within a xRoute rule. |
| `maxRequestsPerConnection` | _integer_ |  false  |  | The maximum number of requests that Envoy will make over a single connection to the referenced backend defined within a xRoute rule.<br />Default: unlimited. |
| `perEndpoint` | _[PerEndpointCircuitBreakers](#perendpointcircuitbreakers)_ |  false  |  | PerEndpoint defines Circuit Breakers that will apply per-endpoint for an upstream cluster |
| `retryBudget` | _[RetryBudget](#retrybudget)_ |  false  |  | RetryBudget provides settings for retry budget, which limits the number of retries in a given percentage.<br />RetryBudget take precedence over maxParallelRetries. |


#### ClaimToHeader



ClaimToHeader defines a configuration to convert JWT claims into HTTP headers

_Appears in:_
- [JWTProvider](#jwtprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `header` | _string_ |  true  |  | Header defines the name of the HTTP request header that the JWT Claim will be saved into. |
| `claim` | _string_ |  false  |  | Claim is the JWT Claim that should be saved into the header : it can be a nested claim of type<br />(eg. "claim.nested.key", "sub"). The nested claim name must use dot "."<br />to separate the JSON name path.<br />Because the name is always split on ".", a claim whose own name contains a dot -- a<br />URI-namespaced claim such as "https://example.com/claims/tenant_name" commonly emitted by<br />OIDC providers -- cannot be addressed this way. Use ClaimPath for those claims instead.<br />Exactly one of Claim or ClaimPath must be specified. |
| `claimPath` | _string array_ |  false  |  | ClaimPath is the path to the claim to copy, given as an explicit list of segments. Each<br />segment is matched in full against a key of the enclosing JSON object, so claim names<br />containing dots are addressable. For example, a top-level claim named<br />"https://example.com/claims/tenant_name" is selected with:<br />	claimPath:<br />	- "https://example.com/claims/tenant_name"<br />and a nested claim `\{"nested": \{"claim": \{"key": "value"\}\}\}` is selected with:<br />	claimPath:<br />	- nested<br />	- claim<br />	- key<br />Exactly one of Claim or ClaimPath must be specified. |


#### ClientConnection



ClientConnection allows users to configure connection-level settings of client

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `connectionLimit` | _[ConnectionLimit](#connectionlimit)_ |  false  |  | ConnectionLimit defines limits related to connections |
| `bufferLimit` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | BufferLimit provides configuration for the maximum buffer size in bytes for each incoming connection.<br />BufferLimit applies to connection streaming (maybe non-streaming) channel between processes, it's in user space.<br />For example, 20Mi, 1Gi, 256Ki etc.<br />Note that when the suffix is not provided, the value is interpreted as bytes.<br />Default: 32768 bytes. |
| `maxAcceptPerSocketEvent` | _integer_ |  false  | 1 | MaxAcceptPerSocketEvent provides configuration for the maximum number of connections to accept from the kernel<br />per socket event. If there are more than MaxAcceptPerSocketEvent connections pending accept, connections over<br />this threshold will be accepted in later event loop iterations.<br />Defaults to 1 and can be disabled by setting to 0 for allowing unlimited accepted connections. |


#### ClientIPDetectionSettings



ClientIPDetectionSettings provides configuration for determining the original client IP address for requests.

Exactly one of XForwardedFor, CustomHeader, or DirectSourceIP must be set.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `xForwardedFor` | _[XForwardedForSettings](#xforwardedforsettings)_ |  false  |  | XForwardedForSettings provides configuration for using X-Forwarded-For headers for determining the client IP address. |
| `customHeader` | _[CustomHeaderExtensionSettings](#customheaderextensionsettings)_ |  false  |  | CustomHeader provides configuration for determining the client IP address for a request based on<br />a trusted custom HTTP header. This uses the custom_header original IP detection extension.<br />Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/http/original_ip_detection/custom_header/v3/custom_header.proto<br />for more details. |
| `directSourceIP` | _[DirectSourceIPSettings](#directsourceipsettings)_ |  false  |  | DirectSourceIP configures the geoip filter to use the downstream connection<br />source address (the TCP peer of the connection terminated by Envoy) as the client IP.<br />Use this in L4-transparent topologies where a load balancer preserves the original<br />client source IP at TCP level and does not populate XFF or a custom header — for<br />example, AWS NLB with target-type=instance + externalTrafficPolicy=Local, or<br />Azure Standard Load Balancer.<br />Mutually exclusive with XForwardedFor and CustomHeader. |


#### ClientIPGeoLocation



ClientIPGeoLocation specifies geolocation-based match criteria for authorization.

_Appears in:_
- [Principal](#principal)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `country` | _string_ |  false  |  | Country is the country ISO code associated with the client IP. |
| `region` | _string_ |  false  |  | Region is the region ISO code associated with the client IP. |
| `city` | _string_ |  false  |  | City is the city associated with the client IP. |
| `asn` | _integer_ |  false  |  | ASN is the autonomous system number associated with the client IP. |
| `isp` | _string_ |  false  |  | ISP is the internet service provider associated with the client IP. |
| `anonymous` | _[GeoIPAnonymousMatch](#geoipanonymousmatch)_ |  false  |  | Anonymous matches anonymous network detection signals. |


#### ClientTLSSettings





_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `clientValidation` | _[ClientValidationContext](#clientvalidationcontext)_ |  false  |  | ClientValidation specifies the configuration to validate the client<br />initiating the TLS connection to the Gateway listener. |
| `minVersion` | _[TLSVersion](#tlsversion)_ |  false  |  | Min specifies the minimal TLS protocol version to allow.<br />The default is TLS 1.2 if this is not specified. |
| `maxVersion` | _[TLSVersion](#tlsversion)_ |  false  |  | Max specifies the maximal TLS protocol version to allow<br />The default is TLS 1.3 if this is not specified. |
| `ciphers` | _string array_ |  false  |  | Ciphers specifies the set of cipher suites supported when<br />negotiating TLS 1.0 - 1.2. This setting has no effect for TLS 1.3.<br />For Envoy TLS cipher suite configuration semantics and default cipher<br />lists, see the Envoy documentation:<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#extensions-transport-sockets-tls-v3-tlsparameters<br />Supported cipher suite names:<br />- ECDHE-ECDSA-AES128-GCM-SHA256<br />- ECDHE-RSA-AES128-GCM-SHA256<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384<br />- ECDHE-ECDSA-CHACHA20-POLY1305<br />- ECDHE-RSA-CHACHA20-POLY1305<br />- ECDHE-ECDSA-AES128-SHA<br />- ECDHE-RSA-AES128-SHA<br />- AES128-GCM-SHA256<br />- AES128-SHA<br />- ECDHE-ECDSA-AES256-SHA<br />- ECDHE-RSA-AES256-SHA<br />- AES256-GCM-SHA384<br />- AES256-SHA<br />Supported IANA/RFC aliases:<br />- TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256<br />- TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256<br />- TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384<br />- TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384<br />- TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256<br />- TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256<br />- TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA<br />- TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA<br />- TLS_RSA_WITH_AES_128_GCM_SHA256<br />- TLS_RSA_WITH_AES_128_CBC_SHA<br />- TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA<br />- TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA<br />- TLS_RSA_WITH_AES_256_GCM_SHA384<br />- TLS_RSA_WITH_AES_256_CBC_SHA<br />In non-FIPS Envoy Proxy builds the default cipher list is:<br />- [ECDHE-ECDSA-AES128-GCM-SHA256\|ECDHE-ECDSA-CHACHA20-POLY1305]<br />- [ECDHE-RSA-AES128-GCM-SHA256\|ECDHE-RSA-CHACHA20-POLY1305]<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384<br />In builds using BoringSSL FIPS the default cipher list is:<br />- ECDHE-ECDSA-AES128-GCM-SHA256<br />- ECDHE-RSA-AES128-GCM-SHA256<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384 |
| `ecdhCurves` | _string array_ |  false  |  | ECDHCurves specifies the set of supported ECDH curves.<br />In non-FIPS Envoy Proxy builds the default curves are:<br />- X25519<br />- P-256<br />In builds using BoringSSL FIPS the default curve is:<br />- P-256 |
| `signatureAlgorithms` | _string array_ |  false  |  | SignatureAlgorithms specifies which signature algorithms the listener should<br />support. |
| `alpnProtocols` | _[ALPNProtocol](#alpnprotocol) array_ |  false  |  | ALPNProtocols supplies the list of ALPN protocols that should be<br />exposed by the listener or used by the proxy to connect to the backend.<br />Defaults:<br />1. HTTPS Routes: h2 and http/1.1 are enabled in listener context.<br />2. Other Routes: ALPN is disabled.<br />3. Backends: proxy uses the appropriate ALPN options for the backend protocol.<br />When an empty list is provided, the ALPN TLS extension is disabled.<br />Defaults to [h2, http/1.1] if not specified.<br />Typical Supported values are:<br />- http/1.0<br />- http/1.1<br />- h2 |
| `fingerprints` | _[TLSFingerprintType](#tlsfingerprinttype) array_ |  false  |  | Fingerprints specifies TLS client fingerprinting.<br />When specified, a JAX fingerprint derived from the client’s TLS handshake<br />is generated. The fingerprint can be logged in access logs or<br />forwarded to upstream services using request headers.<br />Fingerprinting is disabled if not specified.<br />Supported values are:<br />- JA3<br />- JA4 |
| `compliancePolicies` | _[TLSCompliancePolicy](#tlscompliancepolicy) array_ |  false  |  | CompliancePolicies specifies the TLS compliance policies to apply.<br />A compliance policy restricts the TLS protocol versions, cipher suites, key<br />agreement groups and signature algorithms together, following the BoringSSL<br />compliance policy of the same name. Unlike Ciphers, it also restricts the<br />TLS 1.3 cipher suites.<br />The policy is applied after MinVersion, MaxVersion, Ciphers, ECDHCurves and<br />SignatureAlgorithms, and may override them. Values of those fields that are<br />outside the policy have no effect, and a combination that leaves no value<br />allowed by the policy causes the TLS handshake to fail.<br />Envoy supports at most one compliance policy.<br />For more details, see the Envoy documentation:<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#envoy-v3-api-enum-extensions-transport-sockets-tls-v3-tlsparameters-compliancepolicy<br />Supported values are:<br />- FIPS_202205<br />- CNSA1_202603<br />- CNSA2_202603 |
| `session` | _[Session](#session)_ |  false  |  | Session defines settings related to TLS session management. |


#### ClientTimeout





_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `tcp` | _[TCPClientTimeout](#tcpclienttimeout)_ |  false  |  | Timeout settings for TCP. |
| `http` | _[HTTPClientTimeout](#httpclienttimeout)_ |  false  |  | Timeout settings for HTTP. |
| `udp` | _[UDPClientTimeout](#udpclienttimeout)_ |  false  |  | Timeout settings for UDP listeners. These do not apply to HTTP/3 (QUIC)<br />traffic on HTTPS listeners. |


#### ClientTrafficPolicy



ClientTrafficPolicy allows the user to configure the behavior of the connection
between the downstream client and Envoy Proxy listener.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`ClientTrafficPolicy`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  true  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[ClientTrafficPolicySpec](#clienttrafficpolicyspec)_ |  true  |  | Spec defines the desired state of ClientTrafficPolicy. |
| `status` | _[PolicyStatus](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#policystatus)_ |  true  |  | Status defines the current status of ClientTrafficPolicy. |


#### ClientTrafficPolicySpec



ClientTrafficPolicySpec defines the desired state of ClientTrafficPolicy.

_Appears in:_
- [ClientTrafficPolicy](#clienttrafficpolicy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `targetRef` | _[LocalPolicyTargetReferenceWithSectionName](#localpolicytargetreferencewithsectionname)_ |  true  |  | TargetRef is the name of the resource this policy is being attached to.<br />This policy and the TargetRef MUST be in the same namespace for this<br />Policy to have effect<br />Deprecated: use targetRefs/targetSelectors instead. This field will be removed in v1.11. |
| `targetRefs` | _LocalPolicyTargetReferenceWithSectionName array_ |  true  |  | TargetRefs are the names of the Gateway resources this policy<br />is being attached to. |
| `targetSelectors` | _[TargetSelector](#targetselector) array_ |  true  |  | TargetSelectors allow targeting resources for this policy based on labels |
| `tcpKeepalive` | _[TCPKeepalive](#tcpkeepalive)_ |  false  |  | TcpKeepalive settings associated with the downstream client connection.<br />If defined, sets SO_KEEPALIVE on the listener socket to enable TCP Keepalives.<br />Disabled by default. |
| `enableProxyProtocol` | _boolean_ |  false  |  | EnableProxyProtocol interprets the ProxyProtocol header and adds the<br />Client Address into the X-Forwarded-For header.<br />Note Proxy Protocol must be present when this field is set, else the connection<br />is closed.<br />Deprecated: Use ProxyProtocol instead. This field will be removed in v1.11. |
| `proxyProtocol` | _[ProxyProtocolSettings](#proxyprotocolsettings)_ |  false  |  | ProxyProtocol configures the Proxy Protocol settings. When configured,<br />the Proxy Protocol header will be interpreted and the Client Address<br />will be added into the X-Forwarded-For header.<br />If both EnableProxyProtocol and ProxyProtocol are set, ProxyProtocol takes precedence. |
| `clientIPDetection` | _[ClientIPDetectionSettings](#clientipdetectionsettings)_ |  false  |  | ClientIPDetectionSettings provides configuration for determining the original client IP address for requests. |
| `tls` | _[ClientTLSSettings](#clienttlssettings)_ |  false  |  | TLS settings configure TLS termination settings with the downstream client. |
| `path` | _[PathSettings](#pathsettings)_ |  false  |  | Path enables managing how the incoming path set by clients can be normalized. |
| `headers` | _[HeaderSettings](#headersettings)_ |  false  |  | HeaderSettings provides configuration for header management. |
| `timeout` | _[ClientTimeout](#clienttimeout)_ |  false  |  | Timeout settings for the client connections. |
| `connection` | _[ClientConnection](#clientconnection)_ |  false  |  | Connection includes client connection settings. |
| `http1` | _[HTTP1Settings](#http1settings)_ |  false  |  | HTTP1 provides HTTP/1 configuration on the listener. |
| `http2` | _[HTTP2Settings](#http2settings)_ |  false  |  | HTTP2 provides HTTP/2 configuration on the listener. |
| `http3` | _[HTTP3Settings](#http3settings)_ |  false  |  | HTTP3 provides HTTP/3 configuration on the listener. |
| `grpc` | _[GRPCSettings](#grpcsettings)_ |  false  |  | GRPC provides gRPC configuration on the listener. |
| `healthCheck` | _[HealthCheckSettings](#healthchecksettings)_ |  false  |  | HealthCheck provides configuration for determining whether the HTTP/HTTPS listener is healthy. |
| `scheme` | _[SchemeHeaderTransform](#schemeheadertransform)_ |  false  |  | Scheme configures how the :scheme pseudo-header is set for requests forwarded to backends.<br />- Preserve (default): Preserves the :scheme from the original client request.<br />  Use this when backends need to know the original client scheme for URL generation or redirects.<br />- MatchBackend: Sets the :scheme to match the backend transport protocol.<br />  If the backend uses TLS, the scheme is "https", otherwise "http".<br />  Use this when backends require the scheme to match the actual transport protocol,<br />  such as strictly HTTPS services that validate the :scheme header. |


#### ClientValidationContext



ClientValidationContext holds configuration that can be used to validate the client initiating the TLS connection
to the Gateway.
By default, no client specific configuration is validated.

_Appears in:_
- [ClientTLSSettings](#clienttlssettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `optional` | _boolean_ |  false  |  | Optional set to true accepts connections even when a client doesn't present a certificate.<br />Defaults to false, which rejects connections without a valid client certificate.<br />Deprecated: Use Mode instead. |
| `mode` | _[ClientValidationModeType](#clientvalidationmodetype)_ |  false  |  | Mode defines how the Gateway or Listener validates client certificates.<br />If not specified, defaults to RequireAndVerify. |
| `caCertificateRefs` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference) array_ |  false  |  | CACertificateRefs contains one or more references to<br />Kubernetes objects that contain TLS certificates of<br />the Certificate Authorities that can be used<br />as a trust anchor to validate the certificates presented by the client.<br />A single reference to a Kubernetes ConfigMap or a Kubernetes Secret,<br />with the CA certificate in a key named `ca.crt` is currently supported.<br />References to a resource in different namespace are invalid UNLESS there<br />is a ReferenceGrant in the target namespace that allows the certificate<br />to be attached. |
| `spkiHashes` | _string array_ |  false  |  | An optional list of base64-encoded SHA-256 hashes. If specified, Envoy will<br />verify that the SHA-256 of the DER-encoded Subject Public Key Information<br />(SPKI) of the presented certificate matches one of the specified values.<br />Setting this requires a client certificate, so it cannot be combined with<br />mode VerifyIfGiven or the deprecated optional: true. |
| `certificateHashes` | _string array_ |  false  |  | An optional list of hex-encoded SHA-256 hashes. If specified, Envoy will<br />verify that the SHA-256 of the DER-encoded presented certificate matches<br />one of the specified values.<br />Setting this requires a client certificate, so it cannot be combined with<br />mode VerifyIfGiven or the deprecated optional: true. |
| `subjectAltNames` | _[SubjectAltNames](#subjectaltnames)_ |  false  |  | An optional list of Subject Alternative name matchers. If specified, Envoy<br />will verify that the Subject Alternative Name of the presented certificate<br />matches one of the specified matchers.<br />Setting this requires a client certificate, so it cannot be combined with<br />mode VerifyIfGiven or the deprecated optional: true. |
| `crl` | _[CrlContext](#crlcontext)_ |  false  |  | Crl specifies the crl configuration that can be used to validate the client initiating the TLS connection |
| `allowExpiredCertificate` | _boolean_ |  false  |  | AllowExpiredCertificate permits client certificates that have expired<br />but are otherwise valid (CA chain, signature). When true, Envoy skips<br />the NotAfter check during client certificate validation.<br />Defaults to false. |


#### ClientValidationModeType

_Underlying type:_ _string_

ClientValidationModeType defines how a Gateway or Listener validates client certificates.

_Appears in:_
- [ClientValidationContext](#clientvalidationcontext)

| Value | Description |
| ----- | ----------- |
| `Request` | Request indicates that a client certificate is requested<br />during the TLS handshake but does not require one.<br /> | 
| `RequireAny` | RequireAny indicates that a client certificate is required during<br />the handshake, but the connection is permitted even when the<br />client certificate verification fails.<br /> | 
| `VerifyIfGiven` | VerifyIfGiven indicates that a client certificate is requested<br />but not required. If presented, the certificate must be valid.<br />SubjectAltNames, CertificateHashes and SPKIHashes cannot be used with<br />this mode: Envoy requires a client certificate whenever they are set.<br /> | 
| `RequireAndVerify` | RequireAndVerify indicates that a valid client certificate must be<br />presented during the handshake and validated<br />using CA certificates defined in CACertificateRefs.<br /> | 


#### ClusterSettings



ClusterSettings contains CDS-only fields that configure the upstream Envoy Cluster.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ExtensionBackend](#extensionbackend)
- [RateLimit](#ratelimit)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `loadBalancer` | _[LoadBalancer](#loadbalancer)_ |  false  |  | LoadBalancer policy to apply when routing traffic from the gateway to<br />the backend endpoints. Defaults to `LeastRequest`. |
| `proxyProtocol` | _[ProxyProtocol](#proxyprotocol)_ |  false  |  | ProxyProtocol enables the Proxy Protocol when communicating with the backend. |
| `tcpKeepalive` | _[TCPKeepalive](#tcpkeepalive)_ |  false  |  | TcpKeepalive settings associated with the upstream client connection.<br />Disabled by default. |
| `healthCheck` | _[HealthCheck](#healthcheck)_ |  false  |  | HealthCheck allows gateway to perform active health checking on backends. |
| `circuitBreaker` | _[CircuitBreaker](#circuitbreaker)_ |  false  |  | Circuit Breaker settings for the upstream connections and requests.<br />If not set, circuit breakers will be enabled with the default thresholds |
| `timeout` | _[Timeout](#timeout)_ |  false  |  | Timeout settings for the backend connections. |
| `connection` | _[BackendConnection](#backendconnection)_ |  false  |  | Connection includes backend connection settings. |
| `dns` | _[DNS](#dns)_ |  false  |  | DNS includes dns resolution settings. |
| `http2` | _[HTTP2Settings](#http2settings)_ |  false  |  | HTTP2 provides HTTP/2 configuration for backend connections. |
| `http3` | _[BackendHTTP3Settings](#backendhttp3settings)_ |  false  |  | HTTP3 enables HTTP/3 for backend connections.<br />HTTP/3 always runs over TLS, so the backend must be configured<br />with TLS through a BackendTLSPolicy or the Backend's spec.tls.<br />HTTP/3 is only supported for the backends of a route, through<br />BackendTrafficPolicy. It is rejected for the backends of other<br />resources, such as the external services of a SecurityPolicy<br />or EnvoyExtensionPolicy and the sinks of an EnvoyProxy. |
| `http1` | _[BackendHTTP1Settings](#backendhttp1settings)_ |  false  |  | HTTP1 provides HTTP/1 configuration for backend connections.<br />When both this field and the deprecated HTTP1 field on ClientTrafficPolicy are set,<br />this field takes precedence for backend (upstream) traffic.<br />Behavior when targeting route kinds that do not use HTTP/1:<br />  - GRPCRoute, TCPRoute, TLSRoute, UDPRoute: targeting these route kinds<br />    directly adds a Warning condition on the policy; the field is ignored.<br />  - Gateway / ListenerSet / sectionName targets: this field is silently<br />    ignored for any GRPCRoute, TCPRoute, TLSRoute, or UDPRoute destinations<br />    beneath that target; no warning is emitted.<br />  - gRPC-only external services (ExtProc, gRPC ExtAuth, ALS, OpenTelemetry<br />    access log/metrics, tracing providers): rejected at admission on their<br />    own BackendSettings via separate validation rules. |


#### ClusterTranslationConfig





_Appears in:_
- [TranslationConfig](#translationconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `includeAll` | _boolean_ |  false  |  | IncludeAll defines whether all clusters should be included in the translation hook.<br />Default is true for backward compatibility. |


#### Compression



Compression defines the config of enabling compression.
This can help reduce the bandwidth at the expense of higher CPU.

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ProxyPrometheusProvider](#proxyprometheusprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[CompressorType](#compressortype)_ |  true  |  | CompressorType defines the compressor type to use for compression. |
| `brotli` | _[BrotliCompressor](#brotlicompressor)_ |  false  |  | The configuration for Brotli compressor. |
| `gzip` | _[GzipCompressor](#gzipcompressor)_ |  false  |  | The configuration for GZIP compressor. |
| `zstd` | _[ZstdCompressor](#zstdcompressor)_ |  false  |  | The configuration for Zstd compressor. |
| `minContentLength` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | MinContentLength defines the minimum response size in bytes to apply compression.<br />Responses smaller than this threshold will not be compressed.<br />Must be at least 30 bytes as enforced by Envoy Proxy.<br />Note that when the suffix is not provided, the value is interpreted as bytes.<br />Default: 30 bytes |


#### CompressorType

_Underlying type:_ _string_

CompressorType defines the types of compressor library supported by Envoy Gateway.

_Appears in:_
- [Compression](#compression)

| Value | Description |
| ----- | ----------- |
| `Gzip` |  | 
| `Brotli` |  | 
| `Zstd` |  | 


#### ConnectConfig





_Appears in:_
- [ProtocolUpgradeConfig](#protocolupgradeconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `terminate` | _boolean_ |  false  |  | Terminate the CONNECT request, and forwards the payload as raw TCP data. |


#### ConnectionAuthorization



ConnectionAuthorization defines the authorization configuration for connections.

Note: if neither `Rules` nor `DefaultAction` is specified, the default action is to deny all connections.

_Appears in:_
- [ConnectionSecuritySettings](#connectionsecuritysettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rules` | _[ConnectionAuthorizationRule](#connectionauthorizationrule) array_ |  false  |  | Rules defines a list of authorization rules.<br />These rules are evaluated in order, the first matching rule will be applied,<br />and the rest will be skipped. |
| `defaultAction` | _[AuthorizationAction](#authorizationaction)_ |  false  |  | DefaultAction defines the default action to be taken if no rules match.<br />If not specified, the default action is Deny. |


#### ConnectionAuthorizationRule



ConnectionAuthorizationRule defines a single authorization rule for connections.

_Appears in:_
- [ConnectionAuthorization](#connectionauthorization)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  false  |  | Name is a user-friendly name for the rule.<br />If not specified, Envoy Gateway will generate a unique name for the rule. |
| `action` | _[AuthorizationAction](#authorizationaction)_ |  true  |  | Action defines the action to be taken if the rule matches. |
| `principal` | _[ConnectionPrincipal](#connectionprincipal)_ |  true  |  | Principal specifies the client identity of a connection. |


#### ConnectionLimit





_Appears in:_
- [ClientConnection](#clientconnection)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `value` | _integer_ |  false  |  | Value of the maximum concurrent connections limit.<br />When the limit is reached, incoming connections will be closed after the CloseDelay duration. |
| `closeDelay` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | CloseDelay defines the delay to use before closing connections that are rejected<br />once the limit value is reached.<br />Default: none. |
| `maxConnectionDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxConnectionDuration is the maximum amount of time a connection can remain established<br />(usually via TCP/HTTP Keepalive packets) before being drained and/or closed.<br />If not specified, there is no limit. |
| `maxConnectionDurationJitter` | _integer_ |  false  |  | MaxConnectionDurationJitter adds a random extra amount of time to each connection's<br />MaxConnectionDuration, up to this percentage of that duration. This keeps connections<br />opened together from expiring at the same moment. Requires MaxConnectionDuration.<br />If not specified, no jitter is added. |
| `maxRequestsPerConnection` | _integer_ |  false  |  | MaxRequestsPerConnection defines the maximum number of requests allowed over a single connection.<br />If not specified, there is no limit. Setting this parameter to 1 will effectively disable keep alive. |
| `maxStreamDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxStreamDuration is the maximum amount of time to keep alive an http stream. When the limit is reached<br />the stream will be reset independent of any other timeouts. If not specified, no value is set. |


#### ConnectionPrincipal



ConnectionPrincipal specifies the client identity of a connection.
If there are multiple principal types, all principals must match for the rule to match.

_Appears in:_
- [ConnectionAuthorizationRule](#connectionauthorizationrule)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `clientCIDRs` | _[CIDR](#cidr) array_ |  false  |  | ClientCIDRs are the IP CIDR ranges of the client.<br />Valid examples are "192.168.1.0/24" or "2001:db8::/64"<br />If multiple CIDR ranges are specified, one of the CIDR ranges must match<br />the client IP for the rule to match.<br />The client IP is the peer address of the TCP connection, or the address<br />carried by the PROXY protocol when it is enabled on the listener with<br />`ClientTrafficPolicy`. |


#### ConnectionSecuritySettings



ConnectionSecuritySettings defines security settings checked at the connection level.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `authorization` | _[ConnectionAuthorization](#connectionauthorization)_ |  false  |  | Authorization defines the authorization configuration for connections.<br />On TCP and TLS listeners and routes, it replaces the policy's top-level<br />Authorization when set. On HTTP and HTTPS listeners, it runs in addition to it. |


#### ConsistentHash



ConsistentHash defines the configuration related to the consistent hash
load balancer policy.

_Appears in:_
- [LoadBalancer](#loadbalancer)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ConsistentHashType](#consistenthashtype)_ |  true  |  | ConsistentHashType defines the type of input to hash on. Valid Type values are<br />"SourceIP",<br />"Header",<br />"Headers",<br />"Cookie".<br />"QueryParams". |
| `header` | _[Header](#header)_ |  false  |  | Header configures the header hash policy when the consistent hash type is set to Header.<br />Deprecated: use Headers instead. This field will be removed in v1.11. |
| `headers` | _[Header](#header) array_ |  false  |  | Headers configures the header hash policy for each header, when the consistent hash type is set to Headers. |
| `cookie` | _[Cookie](#cookie)_ |  false  |  | Cookie configures the cookie hash policy when the consistent hash type is set to Cookie. |
| `queryParams` | _[QueryParam](#queryparam) array_ |  false  |  | QueryParams configures the query parameter hash policy when the consistent hash type is set to QueryParams. |
| `tableSize` | _integer_ |  false  | 65537 | The table size for consistent hashing, must be prime number limited to 5000011. |


#### ConsistentHashType

_Underlying type:_ _string_

ConsistentHashType defines the type of input to hash on.

_Appears in:_
- [ConsistentHash](#consistenthash)

| Value | Description |
| ----- | ----------- |
| `SourceIP` | SourceIPConsistentHashType hashes based on the source IP address.<br /> | 
| `Header` | HeaderConsistentHashType hashes based on a request header.<br />Deprecated: use HeadersConsistentHashType instead. This value will be removed in v1.11.<br /> | 
| `Headers` | HeadersConsistentHashType hashes based on multiple request headers.<br /> | 
| `Cookie` | CookieConsistentHashType hashes based on a cookie.<br /> | 
| `QueryParams` | QueryParamsConsistentHashType hashes based on a multiple query parameter.<br /> | 


#### ContextExtension



ContextExtension is analogous to http_request.headers, however these
contents will not be sent to the upstream server. This provides an
extension mechanism for sending additional information to the auth server
without modifying the proto definition. It maps to the internal opaque
context in the filter chain.

_Appears in:_
- [ExtAuth](#extauth)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name of the context extension. |
| `type` | _[ContextExtensionValueType](#contextextensionvaluetype)_ |  true  | Value | Type is the type of method to use to read the ContextExtension value.<br />Valid values are Value and ValueRef, default is Value. |
| `value` | _string_ |  false  |  | Value of the context extension. |
| `valueRef` | _[LocalObjectKeyReference](#localobjectkeyreference)_ |  false  |  | ValueRef for the context extension's value. |


#### ContextExtensionValueType

_Underlying type:_ _string_

ContextExtensionValueType defines the types of values for ContextExtension supported by Envoy Gateway.

_Appears in:_
- [ContextExtension](#contextextension)

| Value | Description |
| ----- | ----------- |
| `Value` | ContextExtensionValueTypeValue defines the "Value" ContextExtension type.<br /> | 
| `ValueRef` | ContextExtensionValueTypeValueRef defines the "ValueRef" ContextExtension type.<br /> | 


#### Cookie



Cookie defines the cookie hashing configuration for consistent hash based
load balancing.

_Appears in:_
- [ConsistentHash](#consistenthash)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name of the cookie to hash.<br />If this cookie does not exist in the request, Envoy will generate a cookie and set<br />the TTL on the response back to the client based on Layer 4<br />attributes of the backend endpoint, to ensure that these future requests<br />go to the same backend endpoint. Make sure to set the TTL field for this case. |
| `ttl` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | TTL of the generated cookie if the cookie is not present. This value sets the<br />Max-Age attribute value. |
| `attributes` | _object (keys:string, values:string)_ |  false  |  | Additional Attributes to set for the generated cookie. |


#### CookieMatchType

_Underlying type:_ _string_

CookieMatchType specifies the semantics of how cookie values should be compared.
Valid CookieMatchType values are "Exact" and "RegularExpression".

_Appears in:_
- [HTTPCookieMatch](#httpcookiematch)

| Value | Description |
| ----- | ----------- |
| `Exact` | CookieMatchExact matches the exact value of the cookie.<br /> | 
| `RegularExpression` | CookieMatchRegularExpression matches a regular expression against the value of the cookie.<br />The regex string must adhere to the syntax documented in https://github.com/google/re2/wiki/Syntax.<br /> | 


#### CrlContext



CrlContext holds certificate revocation list configuration that can be used to validate the client initiating the TLS connection

_Appears in:_
- [ClientValidationContext](#clientvalidationcontext)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `refs` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference) array_ |  true  |  | Refs contains one or more references to a Kubernetes ConfigMap or a Kubernetes Secret,<br />containing the certificate revocation list in PEM format<br />Expects the content in a key named `ca.crl`.<br />References to a resource in different namespace are invalid UNLESS there<br />is a ReferenceGrant in the target namespace that allows the crl<br />to be attached. |
| `onlyVerifyLeafCertificate` | _boolean_ |  false  |  | If this option is set to true,  Envoy will only verify the certificate at the end of the certificate chain against the CRL.<br />Defaults to false, which will verify the entire certificate chain against the CRL. |


#### CustomHeaderExtensionSettings



CustomHeaderExtensionSettings provides configuration for determining the client IP address for a request based on
a trusted custom HTTP header. This uses the the custom_header original IP detection extension.
Refer to https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/http/original_ip_detection/custom_header/v3/custom_header.proto
for more details.

_Appears in:_
- [ClientIPDetectionSettings](#clientipdetectionsettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name of the header containing the original downstream remote address, if present. |
| `failClosed` | _boolean_ |  false  |  | FailClosed is a switch used to control the flow of traffic when client IP detection<br />fails. If set to true, the listener will respond with 403 Forbidden when the client<br />IP address cannot be determined. |


#### CustomRedirect



CustomRedirect contains configuration for returning a custom redirect.

_Appears in:_
- [ResponseOverride](#responseoverride)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `scheme` | _string_ |  false  |  | Scheme is the scheme to be used in the value of the `Location` header in<br />the response. When empty, the scheme of the request is used. |
| `hostname` | _[PreciseHostname](#precisehostname)_ |  false  |  | Hostname is the hostname to be used in the value of the `Location`<br />header in the response.<br />When empty, the hostname in the `Host` header of the request is used. |
| `path` | _[HTTPPathModifier](#httppathmodifier)_ |  false  |  | Path defines parameters used to modify the path of the incoming request.<br />The modified path is then used to construct the `Location` header. When<br />empty, the request path is used as-is.<br />Only ReplaceFullPath path modifier is supported currently. |
| `port` | _[PortNumber](#portnumber)_ |  false  |  | Port is the port to be used in the value of the `Location`<br />header in the response.<br />If redirect scheme is not-empty, the well-known port associated with the redirect scheme will be used.<br />Specifically "http" to port 80 and "https" to port 443. If the redirect scheme does not have a<br />well-known port or redirect scheme is empty, the listener port of the Gateway will be used.<br />Port will not be added in the 'Location' header if scheme is HTTP and port is 80<br />or scheme is HTTPS and port is 443. |
| `statusCode` | _integer_ |  false  | 302 | StatusCode is the HTTP status code to be used in response. |


#### CustomResponse



CustomResponse defines the configuration for returning a custom response.

_Appears in:_
- [ResponseOverride](#responseoverride)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `contentType` | _string_ |  false  |  | Content Type of the response. This will be set in the Content-Type header. |
| `body` | _[CustomResponseBody](#customresponsebody)_ |  false  |  | Body of the Custom Response<br />Supports Envoy command operators for dynamic content (see https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators). |
| `statusCode` | _integer_ |  false  |  | Status Code of the Custom Response<br />If unset, does not override the status of response. |
| `header` | _[HTTPHeaderFilter](#httpheaderfilter)_ |  false  |  | Header defines headers to add, set or remove from the response.<br />This allows the response policy to append, add or override headers<br />of the final response before it is sent to a downstream client.<br />Note: Header removal is not supported for responseOverride. |


#### CustomResponseBody



CustomResponseBody

_Appears in:_
- [CustomResponse](#customresponse)
- [HTTPDirectResponseFilter](#httpdirectresponsefilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ResponseValueType](#responsevaluetype)_ |  true  | Inline | Type is the type of method to use to read the body value.<br />Valid values are Inline and ValueRef, default is Inline. |
| `inline` | _string_ |  false  |  | Inline contains the value as an inline string. |
| `valueRef` | _[LocalObjectReference](#localobjectreference)_ |  false  |  | ValueRef contains the contents of the body<br />specified as a local object reference.<br />Only a reference to ConfigMap is supported.<br />The value of key `response.body` in the ConfigMap will be used as the response body.<br />If the key is not found, the first value in the ConfigMap will be used. |


#### CustomResponseMatch



CustomResponseMatch defines the configuration for matching a user response to return a custom one.
When more than one of statusCodes, requestHeaders and responseHeaders is specified, all of them must match.

_Appears in:_
- [ResponseOverride](#responseoverride)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `statusCodes` | _[StatusCodeMatch](#statuscodematch) array_ |  false  |  | Status code to match on. The match evaluates to true if any of the matches are successful. |
| `requestHeaders` | _[ResponseOverrideHeaderMatch](#responseoverrideheadermatch) array_ |  false  |  | Request headers to match on. The match evaluates to true if all matches are successful.<br />Note that the request headers are not available for all Envoy-generated responses,<br />in which case a request header match never evaluates to true. |
| `responseHeaders` | _[ResponseOverrideHeaderMatch](#responseoverrideheadermatch) array_ |  false  |  | Response headers to match on. The match evaluates to true if all matches are successful. |


#### CustomTag





_Appears in:_
- [ProxyTracing](#proxytracing)
- [Tracing](#tracing)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[CustomTagType](#customtagtype)_ |  true  | Literal | Type defines the type of custom tag. |
| `literal` | _[LiteralCustomTag](#literalcustomtag)_ |  true  |  | Literal adds hard-coded value to each span.<br />It's required when the type is "Literal". |
| `environment` | _[EnvironmentCustomTag](#environmentcustomtag)_ |  true  |  | Environment adds value from environment variable to each span.<br />It's required when the type is "Environment". |
| `requestHeader` | _[RequestHeaderCustomTag](#requestheadercustomtag)_ |  true  |  | RequestHeader adds value from request header to each span.<br />It's required when the type is "RequestHeader". |


#### CustomTagType

_Underlying type:_ _string_



_Appears in:_
- [CustomTag](#customtag)

| Value | Description |
| ----- | ----------- |
| `Literal` | CustomTagTypeLiteral adds hard-coded value to each span.<br /> | 
| `Environment` | CustomTagTypeEnvironment adds value from environment variable to each span.<br /> | 
| `RequestHeader` | CustomTagTypeRequestHeader adds value from request header to each span.<br /> | 


#### DNS





_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `dnsRefreshRate` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | DNSRefreshRate specifies the rate at which DNS records should be refreshed.<br />Defaults to 30 seconds. |
| `respectDnsTtl` | _boolean_ |  false  |  | RespectDNSTTL indicates whether the DNS Time-To-Live (TTL) should be respected.<br />If the value is set to true, the DNS refresh rate will be set to the resource record’s TTL.<br />Defaults to true. |
| `lookupFamily` | _[DNSLookupFamily](#dnslookupfamily)_ |  false  |  | LookupFamily determines how Envoy would resolve DNS for Routes where the backend is specified as a fully qualified domain name (FQDN).<br />If set, this configuration overrides other defaults. |


#### DNSLookupFamily

_Underlying type:_ _string_

DNSLookupFamily defines the behavior of Envoy when resolving DNS for hostnames

_Appears in:_
- [DNS](#dns)

| Value | Description |
| ----- | ----------- |
| `IPv4` | IPv4DNSLookupFamily means the DNS resolver will first perform a lookup for addresses in the IPv4 family.<br /> | 
| `IPv6` | IPv6DNSLookupFamily means the DNS resolver will first perform a lookup for addresses in the IPv6 family.<br /> | 
| `IPv4Preferred` | IPv4PreferredDNSLookupFamily means the DNS resolver will first perform a lookup for addresses in the IPv4 family and fallback<br />to a lookup for addresses in the IPv6 family.<br /> | 
| `IPv6Preferred` | IPv6PreferredDNSLookupFamily means the DNS resolver will first perform a lookup for addresses in the IPv6 family and fallback<br />to a lookup for addresses in the IPv4 family.<br /> | 
| `IPv4AndIPv6` | IPv4AndIPv6DNSLookupFamily mean the DNS resolver will perform a lookup for both IPv4 and IPv6 families, and return all resolved<br />addresses. When this is used, Happy Eyeballs will be enabled for upstream connections.<br /> | 


#### Debounce



Debounce defines how Envoy Gateway coalesces bursts of resource changes before
reconciling them into new configuration for Envoy Proxy.

Without debouncing, each resource change costs a full reconcile, so a burst of
changes rebuilds the resource tree, retranslates and pushes once per change even
though only the resulting state matters. That spends control plane CPU on work that
is immediately superseded, and makes the proxies apply configuration that will be
replaced moments later.

Debouncing merges changes that arrive close together into a single reconcile, so the
cost of a burst approaches that of a single change. The tradeoff is that propagation
of a change, and of the status derived from it, may be delayed by up to Max.

Debouncing is opt in: it is on whenever this field is set, and off when it is
left unset.

This applies to the Kubernetes provider only. It has no effect when the resource
provider is File, whose reconcile loop is driven directly by file change events.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `after` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  | 100ms | After is the quiet period. A pending batch of changes is flushed once no new<br />change has arrived for this duration, so isolated changes still propagate<br />promptly.<br />If unspecified, defaults to 100ms. |
| `max` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  | 10s | Max bounds how long a change may be held before a flush is forced. Under<br />sustained churn the quiet period never elapses, so this caps how far behind<br />the proxies' configuration can fall.<br />Must be greater than or equal to After. If unspecified, defaults to 10s. |


#### DirectSourceIPSettings



DirectSourceIPSettings configures client IP detection from the downstream
connection source address. It currently has no fields; its presence opts the listener
into using the TCP peer address as the client IP.

_Appears in:_
- [ClientIPDetectionSettings](#clientipdetectionsettings)



#### DrainStrategy

_Underlying type:_ _string_

DrainStrategy defines the strategy Envoy uses to drain listener connections.

_Appears in:_
- [ShutdownConfig](#shutdownconfig)

| Value | Description |
| ----- | ----------- |
| `Gradual` | DrainStrategyGradual drains HTTP connections progressively within the drain timeout.<br /> | 
| `Immediate` | DrainStrategyImmediate drains all HTTP connections once the drain process starts.<br /> | 


#### DynamicModule



DynamicModule defines a dynamic module HTTP filter to be loaded by Envoy.
The module must be registered in the EnvoyProxy resource's dynamicModules
allowlist by the infrastructure operator.

_Appears in:_
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name references a dynamic module registered in the EnvoyProxy resource's<br />dynamicModules list. The referenced module must exist in the registry;<br />otherwise, the policy will be rejected. |
| `filterName` | _string_ |  false  |  | FilterName identifies a specific filter implementation within the dynamic<br />module. A single shared library can contain multiple filter implementations.<br />This value is passed to the module's HTTP filter config init function to<br />select the appropriate implementation.<br />If not specified, defaults to an empty string. |
| `config` | _[JSON](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#json-v1-apiextensions-k8s-io)_ |  false  |  | Config is the configuration for the dynamic module filter.<br />This is serialized as JSON and passed to the module's initialization function. |
| `terminalFilter` | _boolean_ |  false  | false | TerminalFilter indicates that this dynamic module handles requests without<br />requiring an upstream backend. The module is responsible for generating and<br />sending the response to downstream directly.<br />Defaults to false. |


#### DynamicModuleEntry



DynamicModuleEntry defines a dynamic module that is registered and allowed
for use by EnvoyExtensionPolicy resources.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name is the logical name for this module. EnvoyExtensionPolicy resources<br />reference modules by this name. |
| `source` | _[DynamicModuleSource](#dynamicmodulesource)_ |  true  |  | Source defines where the dynamic module code is loaded from. |
| `doNotClose` | _boolean_ |  false  | false | DoNotClose prevents the module from being unloaded with dlclose when no<br />more references exist. This is useful for modules that maintain global<br />state that should not be destroyed on configuration updates.<br />Defaults to false. |
| `loadGlobally` | _boolean_ |  false  | false | LoadGlobally loads the dynamic module with the RTLD_GLOBAL flag.<br />By default, modules are loaded with RTLD_LOCAL to avoid symbol conflicts.<br />Set this to true when the module needs to share symbols with other<br />dynamic libraries it loads.<br />Defaults to false. |


#### DynamicModuleLBPolicy



DynamicModuleLBPolicy configures a custom load balancing algorithm
implemented as a dynamic module (runtime-loaded shared library).
The module must be registered in the EnvoyProxy resource's dynamicModules allowlist.

See https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/load_balancing_policies/dynamic_modules/v3/dynamic_modules.proto

_Appears in:_
- [LoadBalancer](#loadbalancer)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name references a dynamic module registered in the EnvoyProxy resource's<br />dynamicModules list. The referenced module must exist in the registry;<br />otherwise, the policy will be rejected. |
| `lbPolicyName` | _string_ |  true  |  | LBPolicyName identifies a specific load balancer implementation within<br />the dynamic module. A single shared library can contain multiple LB<br />policy implementations. This value is passed to the module's<br />initialization function to select the appropriate implementation. |
| `config` | _[JSON](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#json-v1-apiextensions-k8s-io)_ |  false  |  | Config is optional configuration for the module's load balancer<br />implementation. This is serialized and passed to the module's<br />initialization function. |


#### DynamicModuleSource



DynamicModuleSource defines the source of the dynamic module code.

_Appears in:_
- [DynamicModuleEntry](#dynamicmoduleentry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[DynamicModuleSourceType](#dynamicmodulesourcetype)_ |  false  | Local | Type is the type of the source of the dynamic module code.<br />Defaults to Local. |
| `local` | _[LocalDynamicModuleSource](#localdynamicmodulesource)_ |  false  |  | Local specifies a module loaded from the proxy's local filesystem<br />by absolute path. |
| `remote` | _[RemoteDynamicModuleSource](#remotedynamicmodulesource)_ |  false  |  | Remote specifies a module fetched from a remote source.<br />The module binary is downloaded and cached by Envoy. |


#### DynamicModuleSourceType

_Underlying type:_ _string_

DynamicModuleSourceType specifies the types of sources for dynamic module code.

_Appears in:_
- [DynamicModuleSource](#dynamicmodulesource)

| Value | Description |
| ----- | ----------- |
| `Local` | LocalDynamicModuleSourceType specifies a module loaded from the local filesystem.<br /> | 
| `Remote` | RemoteDynamicModuleSourceType specifies a module fetched from a remote source.<br /> | 


#### EndpointOverride



EndpointOverride defines the configuration for endpoint override.
This allows endpoint picking to be implemented based on request headers or metadata.
It extracts selected override endpoints from the specified sources (request headers, metadata, etc.).
If no valid endpoint in the override list, then the configured load balancing policy is used as fallback.

_Appears in:_
- [LoadBalancer](#loadbalancer)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `extractFrom` | _[EndpointOverrideExtractFrom](#endpointoverrideextractfrom) array_ |  true  |  | ExtractFrom defines the sources to extract endpoint override information from. |


#### EndpointOverrideExtractFrom



EndpointOverrideExtractFrom defines a source to extract endpoint override information from.

_Appears in:_
- [EndpointOverride](#endpointoverride)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `header` | _string_ |  false  |  | Header defines the header to get the override endpoint addresses.<br />The header value must specify at least one endpoint in `IP:Port` format or multiple endpoints in `IP:Port,IP:Port,...` format.<br />For example `10.0.0.5:8080` or `[2600:4040:5204::1574:24ae]:80`.<br />The IPv6 address is enclosed in square brackets. |


#### EnvironmentCustomTag



EnvironmentCustomTag adds value from environment variable to each span.

_Appears in:_
- [CustomTag](#customtag)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name defines the name of the environment variable which to extract the value from. |
| `defaultValue` | _string_ |  false  |  | DefaultValue defines the default value to use if the environment variable is not set. |


#### EnvoyExtensionPolicy



EnvoyExtensionPolicy allows the user to configure various envoy extensibility options for the Gateway.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`EnvoyExtensionPolicy`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  true  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)_ |  true  |  | Spec defines the desired state of EnvoyExtensionPolicy. |
| `status` | _[PolicyStatus](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#policystatus)_ |  true  |  | Status defines the current status of EnvoyExtensionPolicy. |


#### EnvoyExtensionPolicySpec



EnvoyExtensionPolicySpec defines the desired state of EnvoyExtensionPolicy.

_Appears in:_
- [EnvoyExtensionPolicy](#envoyextensionpolicy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `targetRef` | _[LocalPolicyTargetReferenceWithSectionName](#localpolicytargetreferencewithsectionname)_ |  true  |  | TargetRef is the name of the resource this policy is being attached to.<br />This policy and the TargetRef MUST be in the same namespace for this<br />Policy to have effect<br />Deprecated: use targetRefs/targetSelectors instead. This field will be removed in v1.11. |
| `targetRefs` | _LocalPolicyTargetReferenceWithSectionName array_ |  true  |  | TargetRefs are the names of the Gateway resources this policy<br />is being attached to. |
| `targetSelectors` | _[TargetSelector](#targetselector) array_ |  true  |  | TargetSelectors allow targeting resources for this policy based on labels |
| `mergeType` | _[MergeType](#mergetype)_ |  false  |  | MergeType determines how this configuration is merged with existing EnvoyExtensionPolicy<br />configurations targeting a parent resource. When set, this configuration will be merged<br />into the closest parent EnvoyExtensionPolicy in the route's attachment hierarchy (for<br />example, one targeting a Gateway, Gateway listener, ListenerSet, or ListenerSet<br />listener).<br />Currently, this field can only be set when targeting xRoute resources.<br />If unset, no merging occurs, and only the most specific configuration takes effect. |
| `backends` | _[ExtensionBackend](#extensionbackend) array_ |  false  |  | Backends declares HTTP callout dependencies for Lua, Wasm and dynamic modules.<br />Requires extensionApis.enableExtensionBackends to be set to true in the<br />EnvoyGateway configuration.<br />Each name is an alias in this policy. Extensions read the generated cluster<br />name from route metadata during a request. Initialization and independent<br />background callbacks have no request route. Asynchronous callbacks can use<br />bindings resolved for their request.<br />When merging policies, a nonempty list replaces the parent's list.<br />Inherited references keep the namespace of the policy that declared them. |
| `wasm` | _[Wasm](#wasm) array_ |  false  |  | Wasm is a list of Wasm extensions to be loaded by the Gateway.<br />Order matters, as the extensions will be loaded in the order they are<br />defined in this list. |
| `extProc` | _[ExtProc](#extproc) array_ |  false  |  | ExtProc is an ordered list of external processing filters<br />that should be added to the envoy filter chain |
| `lua` | _[Lua](#lua) array_ |  false  |  | Lua is an ordered list of Lua filters<br />that should be added to the envoy filter chain |
| `dynamicModule` | _[DynamicModule](#dynamicmodule) array_ |  false  |  | DynamicModule is an ordered list of dynamic module HTTP filters<br />that should be added to the envoy filter chain.<br />Each module must be registered in the EnvoyProxy resource's dynamicModules<br />allowlist.<br />Order matters, as the filters will be loaded in the order they are<br />defined in this list. |


#### EnvoyFilter

_Underlying type:_ _string_

EnvoyFilter defines the type of Envoy HTTP filter.

_Appears in:_
- [FilterPosition](#filterposition)

| Value | Description |
| ----- | ----------- |
| `envoy.filters.http.custom_response` | EnvoyFilterCustomResponse defines the Envoy HTTP custom response filter.<br /> | 
| `envoy.filters.http.health_check` | EnvoyFilterHealthCheck defines the Envoy HTTP health check filter.<br /> | 
| `envoy.filters.http.fault` | EnvoyFilterFault defines the Envoy HTTP fault filter.<br /> | 
| `envoy.filters.http.cors` | EnvoyFilterCORS defines the Envoy HTTP CORS filter.<br /> | 
| `envoy.filters.http.csrf` | EnvoyFilterCSRF defines the Envoy HTTP CSRF filter.<br /> | 
| `envoy.filters.http.header_mutation` | EnvoyFilterHeaderMutation defines the Envoy HTTP header mutation filter<br /> | 
| `envoy.filters.http.ext_authz` | EnvoyFilterExtAuthz defines the Envoy HTTP external authorization filter.<br /> | 
| `envoy.filters.http.api_key_auth` | EnvoyFilterAPIKeyAuth defines the Envoy HTTP api key authentication filter.<br /> | 
| `envoy.filters.http.basic_auth` | EnvoyFilterBasicAuth defines the Envoy HTTP basic authentication filter.<br /> | 
| `envoy.filters.http.oauth2` | EnvoyFilterOAuth2 defines the Envoy HTTP OAuth2 filter.<br /> | 
| `envoy.filters.http.jwt_authn` | EnvoyFilterJWTAuthn defines the Envoy HTTP JWT authentication filter.<br /> | 
| `envoy.filters.http.stateful_session` | EnvoyFilterSessionPersistence defines the Envoy HTTP session persistence filter.<br /> | 
| `envoy.filters.http.buffer` | EnvoyFilterBuffer defines the Envoy HTTP buffer filter<br /> | 
| `envoy.filters.http.lua` | EnvoyFilterLua defines the Envoy HTTP Lua filter.<br /> | 
| `envoy.filters.http.ext_proc` | EnvoyFilterExtProc defines the Envoy HTTP external process filter.<br /> | 
| `envoy.filters.http.wasm` | EnvoyFilterWasm defines the Envoy HTTP WebAssembly filter.<br /> | 
| `envoy.filters.http.dynamic_modules` | EnvoyFilterDynamicModules defines the Envoy HTTP dynamic modules filter.<br /> | 
| `envoy.filters.http.geoip` | EnvoyFilterGeoIP defines the Envoy HTTP GeoIP filter.<br /> | 
| `envoy.filters.http.rbac` | EnvoyFilterRBAC defines the Envoy RBAC filter.<br /> | 
| `envoy.filters.http.local_ratelimit` | EnvoyFilterLocalRateLimit defines the Envoy HTTP local rate limit filter.<br /> | 
| `envoy.filters.http.ratelimit` | EnvoyFilterRateLimit defines the Envoy HTTP rate limit filter.<br /> | 
| `envoy.filters.http.bandwidth_limit` | EnvoyFilterBandwidthLimit defines the Envoy HTTP bandwidth limit filter.<br /> | 
| `envoy.filters.http.grpc_web` | EnvoyFilterGRPCWeb defines the Envoy HTTP gRPC-web filter.<br /> | 
| `envoy.filters.http.grpc_json_transcoder` | EnvoyFilterGRPCJSONTranscoder defines the Envoy HTTP gRPC-JSON transcoder filter.<br /> | 
| `envoy.filters.http.grpc_stats` | EnvoyFilterGRPCStats defines the Envoy HTTP gRPC stats filter.<br /> | 
| `envoy.filters.http.credential_injector` | EnvoyFilterCredentialInjector defines the Envoy HTTP credential injector filter.<br /> | 
| `envoy.filters.http.compressor` | EnvoyFilterCompressor defines the Envoy HTTP compressor filter.<br /> | 
| `envoy.filters.http.dynamic_forward_proxy` | EnvoyFilterDynamicForwardProxy defines the Envoy HTTP dynamic forward proxy filter.<br /> | 
| `envoy.filters.http.alternate_protocols_cache` | EnvoyFilterAlternateProtocolsCache defines the Envoy HTTP alternate protocols cache filter.<br /> | 
| `envoy.filters.http.router` | EnvoyFilterRouter defines the Envoy HTTP router filter.<br /> | 


#### EnvoyGateway



EnvoyGateway is the schema for the envoygateways API.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`EnvoyGateway`
| `gateway` | _[Gateway](#gateway)_ |  false  |  | Gateway defines desired Gateway API specific configuration. If unset,<br />default configuration parameters will apply. |
| `provider` | _[EnvoyGatewayProvider](#envoygatewayprovider)_ |  false  |  | Provider defines the desired provider and provider-specific configuration.<br />If unspecified, the Kubernetes provider is used with default configuration<br />parameters. |
| `logging` | _[EnvoyGatewayLogging](#envoygatewaylogging)_ |  false  | \{ default:info \} | Logging defines logging parameters for Envoy Gateway. |
| `admin` | _[EnvoyGatewayAdmin](#envoygatewayadmin)_ |  false  |  | Admin defines the desired admin related abilities.<br />If unspecified, the Admin is used with default configuration<br />parameters. |
| `telemetry` | _[EnvoyGatewayTelemetry](#envoygatewaytelemetry)_ |  false  |  | Telemetry defines the desired control plane telemetry related abilities.<br />If unspecified, the telemetry is used with default configuration. |
| `xdsServer` | _[XDSServer](#xdsserver)_ |  false  |  | XDSServer defines the configuration for the Envoy Gateway xDS gRPC server.<br />If unspecified, default connection keepalive settings will be used. |
| `debounce` | _[Debounce](#debounce)_ |  false  |  | Debounce defines how Envoy Gateway coalesces bursts of resource changes<br />before reconciling them into new configuration for Envoy Proxy.<br />If unspecified, debouncing is disabled and every change is reconciled on<br />its own. Applies to the Kubernetes provider only. |
| `rateLimit` | _[RateLimit](#ratelimit)_ |  false  |  | RateLimit defines the configuration associated with the Rate Limit service<br />deployed by Envoy Gateway required to implement the Global Rate limiting<br />functionality. The specific rate limit service used here is the reference<br />implementation in Envoy. For more details visit https://github.com/envoyproxy/ratelimit.<br />This configuration is unneeded for "Local" rate limiting. |
| `extensionManager` | _[ExtensionManager](#extensionmanager)_ |  false  |  | ExtensionManager defines an extension manager to register for the Envoy Gateway Control Plane.<br />Warning: Enabling an Extension Server may lead to complete security compromise of your system.<br />Users that control the Extension Server can inject arbitrary configuration to proxies,<br />leading to high Confidentiality, Integrity and Availability risks. |
| `extensionManagers` | _[ExtensionManager](#extensionmanager) array_ |  false  |  | ExtensionManagers defines multiple extension managers to register for the Envoy Gateway Control Plane.<br />Each extension's output becomes the next extension's input, enabling sequential chaining.<br />Each entry must have a unique Name field for identification.<br />This field is mutually exclusive with ExtensionManager.<br />Warning: Enabling Extension Servers may lead to complete security compromise of your system.<br />Users that control Extension Servers can inject arbitrary configuration to proxies,<br />leading to high Confidentiality, Integrity and Availability risks. |
| `extensionApis` | _[ExtensionAPISettings](#extensionapisettings)_ |  false  |  | ExtensionAPIs defines the settings related to specific Gateway API Extensions<br />implemented by Envoy Gateway |
| `gatewayAPI` | _[GatewayAPISettings](#gatewayapisettings)_ |  false  |  | GatewayAPI defines feature flags for experimental Gateway API resources.<br />These APIs live under the gateway.networking.x-k8s.io group and are opt-in. |
| `runtimeFlags` | _[RuntimeFlags](#runtimeflags)_ |  true  |  | RuntimeFlags defines the runtime flags for Envoy Gateway.<br />Unlike ExtensionAPIs, these flags are temporary and will be removed in future releases once the related features are stable. |
| `envoyProxy` | _[EnvoyProxySpec](#envoyproxyspec)_ |  false  |  | EnvoyProxy defines the default EnvoyProxy configuration that applies<br />to all managed Envoy Proxy fleet. This is an optional field and when<br />provided, the settings from this EnvoyProxySpec serve as the base<br />defaults for all Envoy Proxy instances.<br />The hierarchy for EnvoyProxy configuration is (highest to lowest priority):<br />1. Gateway-level EnvoyProxy (referenced via Gateway.spec.infrastructure.parametersRef)<br />2. GatewayClass-level EnvoyProxy (referenced via GatewayClass.spec.parametersRef)<br />3. This EnvoyProxy default spec<br />The merge strategy for a more specific EnvoyProxy is controlled by its<br />spec.mergeType field. If unset on the Gateway-level EnvoyProxy, it completely<br />replaces the GatewayClass-level settings. If unset on the GatewayClass-level<br />EnvoyProxy, the Gateway-level mergeType is used to merge over this default spec,<br />and Replace if that is unset too.<br />Note: mergeType has no effect in this default EnvoyProxySpec. |


#### EnvoyGatewayAdmin



EnvoyGatewayAdmin defines the Envoy Gateway Admin configuration.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `address` | _[EnvoyGatewayAdminAddress](#envoygatewayadminaddress)_ |  false  |  | Address defines the address of Envoy Gateway Admin Server. |
| `enableDumpConfig` | _boolean_ |  false  |  | EnableDumpConfig defines if enable dump config in Envoy Gateway logs. |
| `enablePprof` | _boolean_ |  false  |  | EnablePprof defines if enable pprof in Envoy Gateway Admin Server. |


#### EnvoyGatewayAdminAddress



EnvoyGatewayAdminAddress defines the Envoy Gateway Admin Address configuration.

_Appears in:_
- [EnvoyGatewayAdmin](#envoygatewayadmin)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `port` | _integer_ |  false  | 19000 | Port defines the port the admin server is exposed on. |
| `host` | _string_ |  false  | 127.0.0.1 | Host defines the admin server hostname. |


#### EnvoyGatewayCustomProvider



EnvoyGatewayCustomProvider defines configuration for the Custom provider.

_Appears in:_
- [EnvoyGatewayProvider](#envoygatewayprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `resource` | _[EnvoyGatewayResourceProvider](#envoygatewayresourceprovider)_ |  true  |  | Resource defines the desired resource provider.<br />This provider is used to specify the provider to be used<br />to retrieve the resource configurations such as Gateway API<br />resources |
| `infrastructure` | _[EnvoyGatewayInfrastructureProvider](#envoygatewayinfrastructureprovider)_ |  false  |  | Infrastructure defines the desired infrastructure provider.<br />This provider is used to specify the provider to be used<br />to provide an environment to deploy the out resources like<br />the Envoy Proxy data plane.<br />Infrastructure is optional, if provider is not specified,<br />No infrastructure provider is available. |


#### EnvoyGatewayFileResourceProvider



EnvoyGatewayFileResourceProvider defines configuration for the File Resource provider.

_Appears in:_
- [EnvoyGatewayResourceProvider](#envoygatewayresourceprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `paths` | _string array_ |  true  |  | Paths are the paths to a directory or file containing the resource configuration.<br />Recursive subdirectories are not currently supported. |


#### EnvoyGatewayHostInfrastructureProvider



EnvoyGatewayHostInfrastructureProvider defines configuration for the Host Infrastructure provider.

_Appears in:_
- [EnvoyGatewayInfrastructureProvider](#envoygatewayinfrastructureprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `configHome` | _string_ |  false  |  | ConfigHome is the directory for configuration files.<br />Defaults to ~/.config/envoy-gateway |
| `dataHome` | _string_ |  false  |  | DataHome is the directory for persistent data (Envoy binaries).<br />Defaults to ~/.local/share/envoy-gateway |
| `stateHome` | _string_ |  false  |  | StateHome is the directory for persistent state (logs).<br />Defaults to ~/.local/state/envoy-gateway |
| `runtimeDir` | _string_ |  false  |  | RuntimeDir is the directory for ephemeral runtime files.<br />Defaults to /tmp/envoy-gateway-$\{UID\} |


#### EnvoyGatewayInfrastructureProvider



EnvoyGatewayInfrastructureProvider defines configuration for the Custom Infrastructure provider.

_Appears in:_
- [EnvoyGatewayCustomProvider](#envoygatewaycustomprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[InfrastructureProviderType](#infrastructureprovidertype)_ |  true  |  | Type is the type of infrastructure providers to use. Supported types are "Host" or "Remote". |
| `host` | _[EnvoyGatewayHostInfrastructureProvider](#envoygatewayhostinfrastructureprovider)_ |  false  |  | Host defines the configuration of the Host provider. Host provides runtime<br />deployment of the data plane as a child process on the host environment. |
| `remote` | _[EnvoyGatewayRemoteInfrastructureProvider](#envoygatewayremoteinfrastructureprovider)_ |  false  |  | Remote defines the configuration of the Remote provider. Remotes defers<br />runtime deployment of the data plane to aW remote infrastructure manager. |


#### EnvoyGatewayKubernetesConfiguration



EnvoyGatewayKubernetesConfiguration defines configuration for how Envoy Gateway communicates with the Kubernetes API server.

_Appears in:_
- [EnvoyGatewayKubernetesCustomProvider](#envoygatewaykubernetescustomprovider)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `watch` | _[KubernetesWatchMode](#kuberneteswatchmode)_ |  false  |  | Watch holds configuration of which input resources should be watched and reconciled. |
| `leaderElection` | _[LeaderElection](#leaderelection)_ |  false  |  | LeaderElection specifies the configuration for leader election.<br />If it's not set up, leader election will be active by default, using Kubernetes' standard settings. |
| `client` | _[KubernetesClient](#kubernetesclient)_ |  true  |  | Client holds the configuration for the Kubernetes client. |
| `cacheSyncPeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | CacheSyncPeriod determines the minimum frequency at which watched resources are synced.<br />Note that a sync in the provider layer will not lead to a full reconciliation (including translation),<br />unless there are actual changes in the provider resources.<br />This option can be used to protect against missed events or issues in Envoy Gateway where resources<br />are not requeued when they should be, at the cost of increased resource consumption.<br />Learn more about the implications of this option: https://pkg.go.dev/sigs.k8s.io/controller-runtime/pkg/cache#Options<br />Default: 10 hours |


#### EnvoyGatewayKubernetesCustomProvider



EnvoyGatewayKubernetesCustomProvider defines configuration for the Kubernetes provider when using a Custom provider.

_Appears in:_
- [EnvoyGatewayResourceProvider](#envoygatewayresourceprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `watch` | _[KubernetesWatchMode](#kuberneteswatchmode)_ |  false  |  | Watch holds configuration of which input resources should be watched and reconciled. |
| `leaderElection` | _[LeaderElection](#leaderelection)_ |  false  |  | LeaderElection specifies the configuration for leader election.<br />If it's not set up, leader election will be active by default, using Kubernetes' standard settings. |
| `client` | _[KubernetesClient](#kubernetesclient)_ |  true  |  | Client holds the configuration for the Kubernetes client. |
| `cacheSyncPeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | CacheSyncPeriod determines the minimum frequency at which watched resources are synced.<br />Note that a sync in the provider layer will not lead to a full reconciliation (including translation),<br />unless there are actual changes in the provider resources.<br />This option can be used to protect against missed events or issues in Envoy Gateway where resources<br />are not requeued when they should be, at the cost of increased resource consumption.<br />Learn more about the implications of this option: https://pkg.go.dev/sigs.k8s.io/controller-runtime/pkg/cache#Options<br />Default: 10 hours |


#### EnvoyGatewayKubernetesInfrastructureConfiguration



EnvoyGatewayKubernetesInfrastructureConfiguration defines configuration for the Kubernetes infrastructure provider.

_Appears in:_
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rateLimitDeployment` | _[KubernetesDeploymentSpec](#kubernetesdeploymentspec)_ |  false  |  | RateLimitDeployment defines the desired state of the Envoy ratelimit deployment resource.<br />If unspecified, default settings for the managed Envoy ratelimit deployment resource<br />are applied. |
| `rateLimitHpa` | _[KubernetesHorizontalPodAutoscalerSpec](#kuberneteshorizontalpodautoscalerspec)_ |  false  |  | RateLimitHpa defines the Horizontal Pod Autoscaler settings for Envoy ratelimit Deployment.<br />If the HPA is set, Replicas field from RateLimitDeployment will be ignored. |
| `rateLimitPDB` | _[KubernetesPodDisruptionBudgetSpec](#kubernetespoddisruptionbudgetspec)_ |  false  |  | RateLimitPDB allows to control the pod disruption budget of rate limit service. |
| `deploy` | _[KubernetesDeployMode](#kubernetesdeploymode)_ |  false  |  | Deploy holds configuration of how output managed resources such as the Envoy Proxy data plane<br />should be deployed |
| `shutdownManager` | _[ShutdownManager](#shutdownmanager)_ |  false  |  | ShutdownManager defines the configuration for the shutdown manager. |
| `proxyTopologyInjector` | _[EnvoyGatewayTopologyInjector](#envoygatewaytopologyinjector)_ |  false  |  | TopologyInjector defines the configuration for topology injector MutatatingWebhookConfiguration |


#### EnvoyGatewayKubernetesProvider



EnvoyGatewayKubernetesProvider defines configuration for the Kubernetes provider.

_Appears in:_
- [EnvoyGatewayProvider](#envoygatewayprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rateLimitDeployment` | _[KubernetesDeploymentSpec](#kubernetesdeploymentspec)_ |  false  |  | RateLimitDeployment defines the desired state of the Envoy ratelimit deployment resource.<br />If unspecified, default settings for the managed Envoy ratelimit deployment resource<br />are applied. |
| `rateLimitHpa` | _[KubernetesHorizontalPodAutoscalerSpec](#kuberneteshorizontalpodautoscalerspec)_ |  false  |  | RateLimitHpa defines the Horizontal Pod Autoscaler settings for Envoy ratelimit Deployment.<br />If the HPA is set, Replicas field from RateLimitDeployment will be ignored. |
| `rateLimitPDB` | _[KubernetesPodDisruptionBudgetSpec](#kubernetespoddisruptionbudgetspec)_ |  false  |  | RateLimitPDB allows to control the pod disruption budget of rate limit service. |
| `deploy` | _[KubernetesDeployMode](#kubernetesdeploymode)_ |  false  |  | Deploy holds configuration of how output managed resources such as the Envoy Proxy data plane<br />should be deployed |
| `shutdownManager` | _[ShutdownManager](#shutdownmanager)_ |  false  |  | ShutdownManager defines the configuration for the shutdown manager. |
| `proxyTopologyInjector` | _[EnvoyGatewayTopologyInjector](#envoygatewaytopologyinjector)_ |  false  |  | TopologyInjector defines the configuration for topology injector MutatatingWebhookConfiguration |
| `watch` | _[KubernetesWatchMode](#kuberneteswatchmode)_ |  false  |  | Watch holds configuration of which input resources should be watched and reconciled. |
| `leaderElection` | _[LeaderElection](#leaderelection)_ |  false  |  | LeaderElection specifies the configuration for leader election.<br />If it's not set up, leader election will be active by default, using Kubernetes' standard settings. |
| `client` | _[KubernetesClient](#kubernetesclient)_ |  true  |  | Client holds the configuration for the Kubernetes client. |
| `cacheSyncPeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | CacheSyncPeriod determines the minimum frequency at which watched resources are synced.<br />Note that a sync in the provider layer will not lead to a full reconciliation (including translation),<br />unless there are actual changes in the provider resources.<br />This option can be used to protect against missed events or issues in Envoy Gateway where resources<br />are not requeued when they should be, at the cost of increased resource consumption.<br />Learn more about the implications of this option: https://pkg.go.dev/sigs.k8s.io/controller-runtime/pkg/cache#Options<br />Default: 10 hours |


#### EnvoyGatewayLogComponent

_Underlying type:_ _string_

EnvoyGatewayLogComponent defines a component that supports a configured logging level.

_Appears in:_
- [EnvoyGatewayLogging](#envoygatewaylogging)

| Value | Description |
| ----- | ----------- |
| `default` | LogComponentGatewayDefault defines the "default"-wide logging component. When specified,<br />all other logging components are ignored.<br /> | 
| `provider` | LogComponentProviderRunner defines the "provider" runner component.<br /> | 
| `gateway-api` | LogComponentGatewayAPIRunner defines the "gateway-api" runner component.<br /> | 
| `xds-translator` | LogComponentXdsTranslatorRunner defines the "xds-translator" runner component.<br /> | 
| `xds-server` | LogComponentXdsServerRunner defines the "xds-server" runner component.<br /> | 
| `xds` | LogComponentXdsRunner defines the "xds" runner component.<br /> | 
| `infrastructure` | LogComponentInfrastructureRunner defines the "infrastructure" runner component.<br /> | 
| `global-ratelimit` | LogComponentGlobalRateLimitRunner defines the "global-ratelimit" runner component.<br /> | 


#### EnvoyGatewayLogEncoder

_Underlying type:_ _string_



_Appears in:_
- [EnvoyGatewayLogging](#envoygatewaylogging)

| Value | Description |
| ----- | ----------- |
| `Text` | EnvoyGatewayLogEncoderText defines the "Text" log encoder.<br /> | 
| `JSON` | EnvoyGatewayLogEncoderJSON defines the "JSON" log encoder.<br /> | 


#### EnvoyGatewayLogging



EnvoyGatewayLogging defines logging for Envoy Gateway.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `level` | _object (keys:[EnvoyGatewayLogComponent](#envoygatewaylogcomponent), values:[LogLevel](#loglevel))_ |  true  | \{ default:info \} | Level is the logging level. If unspecified, defaults to "info".<br />EnvoyGatewayLogComponent options: default/provider/gateway-api/xds-translator/xds-server/infrastructure/global-ratelimit.<br />LogLevel options: debug/info/error/warn. |
| `encoder` | _[EnvoyGatewayLogEncoder](#envoygatewaylogencoder)_ |  false  |  | Encoder defines the log encoder format.<br />If unspecified, defaults to "Text". |


#### EnvoyGatewayMetricSink



EnvoyGatewayMetricSink defines control plane
metric sinks where metrics are sent to.

_Appears in:_
- [EnvoyGatewayMetrics](#envoygatewaymetrics)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[MetricSinkType](#metricsinktype)_ |  true  | OpenTelemetry | Type defines the metric sink type.<br />EG control plane currently supports OpenTelemetry. |
| `openTelemetry` | _[EnvoyGatewayOpenTelemetrySink](#envoygatewayopentelemetrysink)_ |  true  |  | OpenTelemetry defines the configuration for OpenTelemetry sink.<br />It's required if the sink type is OpenTelemetry. |


#### EnvoyGatewayMetrics



EnvoyGatewayMetrics defines control plane push/pull metrics configurations.

_Appears in:_
- [EnvoyGatewayTelemetry](#envoygatewaytelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `sinks` | _[EnvoyGatewayMetricSink](#envoygatewaymetricsink) array_ |  true  |  | Sinks defines the metric sinks where metrics are sent to. |
| `prometheus` | _[EnvoyGatewayPrometheusProvider](#envoygatewayprometheusprovider)_ |  true  |  | Prometheus defines the configuration for prometheus endpoint. |


#### EnvoyGatewayOpenTelemetrySink





_Appears in:_
- [EnvoyGatewayMetricSink](#envoygatewaymetricsink)
- [EnvoyGatewayTraceSink](#envoygatewaytracesink)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `host` | _string_ |  true  |  | Host define the sink service hostname. |
| `protocol` | _string_ |  true  |  | Protocol define the sink service protocol. |
| `port` | _integer_ |  false  | 4317 | Port defines the port the sink service is exposed on. |
| `exportInterval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  true  |  | ExportInterval configures the intervening time between exports for a<br />Sink. This option overrides any value set for the<br />OTEL_METRIC_EXPORT_INTERVAL environment variable.<br />If ExportInterval is less than or equal to zero, 60 seconds<br />is used as the default. |
| `exportTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  true  |  | ExportTimeout configures the time a Sink waits for an export to<br />complete before canceling it. This option overrides any value set for the<br />OTEL_METRIC_EXPORT_TIMEOUT environment variable.<br />If ExportTimeout is less than or equal to zero, 30 seconds<br />is used as the default. |


#### EnvoyGatewayPrometheusProvider



EnvoyGatewayPrometheusProvider will expose prometheus endpoint in pull mode.

_Appears in:_
- [EnvoyGatewayMetrics](#envoygatewaymetrics)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `disable` | _boolean_ |  true  |  | Disable defines if disables the prometheus metrics in pull mode. |


#### EnvoyGatewayProvider



EnvoyGatewayProvider defines the desired configuration of a provider.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ProviderType](#providertype)_ |  true  |  | Type is the type of provider to use. Supported types are "Kubernetes", "Custom". |
| `kubernetes` | _[EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)_ |  false  |  | Kubernetes defines the configuration of the Kubernetes provider. Kubernetes<br />provides runtime configuration via the Kubernetes API. |
| `custom` | _[EnvoyGatewayCustomProvider](#envoygatewaycustomprovider)_ |  false  |  | Custom defines the configuration for the Custom provider. This provider<br />allows you to define a specific resource provider and an infrastructure<br />provider. |


#### EnvoyGatewayRemoteInfrastructureProvider



EnvoyGatewayRemoteInfrastructureProvider defines configuration for the Remote Infrastructure provider.

_Appears in:_
- [EnvoyGatewayInfrastructureProvider](#envoygatewayinfrastructureprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `service` | _[ExtensionService](#extensionservice)_ |  true  |  | Service defines the configuration of the remote infrastructure service that the Envoy<br />Gateway Control Plane will call through the infrastructure manager. |


#### EnvoyGatewayResourceProvider



EnvoyGatewayResourceProvider defines configuration for the Custom Resource provider.

_Appears in:_
- [EnvoyGatewayCustomProvider](#envoygatewaycustomprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ResourceProviderType](#resourceprovidertype)_ |  true  |  | Type is the type of resource provider to use. Supported types are "File" or "Kubernetes". |
| `file` | _[EnvoyGatewayFileResourceProvider](#envoygatewayfileresourceprovider)_ |  false  |  | File defines the configuration of the File provider. File provides runtime<br />configuration defined by one or more files. |
| `kubernetes` | _[EnvoyGatewayKubernetesCustomProvider](#envoygatewaykubernetescustomprovider)_ |  false  |  | Kubernetes defines the configuration of the Kubernetes provider. This provider retrieves Envoy configuration<br />from a Kubernetes API. |


#### EnvoyGatewaySpec



EnvoyGatewaySpec defines the desired state of Envoy Gateway.

_Appears in:_
- [EnvoyGateway](#envoygateway)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `gateway` | _[Gateway](#gateway)_ |  false  |  | Gateway defines desired Gateway API specific configuration. If unset,<br />default configuration parameters will apply. |
| `provider` | _[EnvoyGatewayProvider](#envoygatewayprovider)_ |  false  |  | Provider defines the desired provider and provider-specific configuration.<br />If unspecified, the Kubernetes provider is used with default configuration<br />parameters. |
| `logging` | _[EnvoyGatewayLogging](#envoygatewaylogging)_ |  false  | \{ default:info \} | Logging defines logging parameters for Envoy Gateway. |
| `admin` | _[EnvoyGatewayAdmin](#envoygatewayadmin)_ |  false  |  | Admin defines the desired admin related abilities.<br />If unspecified, the Admin is used with default configuration<br />parameters. |
| `telemetry` | _[EnvoyGatewayTelemetry](#envoygatewaytelemetry)_ |  false  |  | Telemetry defines the desired control plane telemetry related abilities.<br />If unspecified, the telemetry is used with default configuration. |
| `xdsServer` | _[XDSServer](#xdsserver)_ |  false  |  | XDSServer defines the configuration for the Envoy Gateway xDS gRPC server.<br />If unspecified, default connection keepalive settings will be used. |
| `debounce` | _[Debounce](#debounce)_ |  false  |  | Debounce defines how Envoy Gateway coalesces bursts of resource changes<br />before reconciling them into new configuration for Envoy Proxy.<br />If unspecified, debouncing is disabled and every change is reconciled on<br />its own. Applies to the Kubernetes provider only. |
| `rateLimit` | _[RateLimit](#ratelimit)_ |  false  |  | RateLimit defines the configuration associated with the Rate Limit service<br />deployed by Envoy Gateway required to implement the Global Rate limiting<br />functionality. The specific rate limit service used here is the reference<br />implementation in Envoy. For more details visit https://github.com/envoyproxy/ratelimit.<br />This configuration is unneeded for "Local" rate limiting. |
| `extensionManager` | _[ExtensionManager](#extensionmanager)_ |  false  |  | ExtensionManager defines an extension manager to register for the Envoy Gateway Control Plane.<br />Warning: Enabling an Extension Server may lead to complete security compromise of your system.<br />Users that control the Extension Server can inject arbitrary configuration to proxies,<br />leading to high Confidentiality, Integrity and Availability risks. |
| `extensionManagers` | _[ExtensionManager](#extensionmanager) array_ |  false  |  | ExtensionManagers defines multiple extension managers to register for the Envoy Gateway Control Plane.<br />Each extension's output becomes the next extension's input, enabling sequential chaining.<br />Each entry must have a unique Name field for identification.<br />This field is mutually exclusive with ExtensionManager.<br />Warning: Enabling Extension Servers may lead to complete security compromise of your system.<br />Users that control Extension Servers can inject arbitrary configuration to proxies,<br />leading to high Confidentiality, Integrity and Availability risks. |
| `extensionApis` | _[ExtensionAPISettings](#extensionapisettings)_ |  false  |  | ExtensionAPIs defines the settings related to specific Gateway API Extensions<br />implemented by Envoy Gateway |
| `gatewayAPI` | _[GatewayAPISettings](#gatewayapisettings)_ |  false  |  | GatewayAPI defines feature flags for experimental Gateway API resources.<br />These APIs live under the gateway.networking.x-k8s.io group and are opt-in. |
| `runtimeFlags` | _[RuntimeFlags](#runtimeflags)_ |  true  |  | RuntimeFlags defines the runtime flags for Envoy Gateway.<br />Unlike ExtensionAPIs, these flags are temporary and will be removed in future releases once the related features are stable. |
| `envoyProxy` | _[EnvoyProxySpec](#envoyproxyspec)_ |  false  |  | EnvoyProxy defines the default EnvoyProxy configuration that applies<br />to all managed Envoy Proxy fleet. This is an optional field and when<br />provided, the settings from this EnvoyProxySpec serve as the base<br />defaults for all Envoy Proxy instances.<br />The hierarchy for EnvoyProxy configuration is (highest to lowest priority):<br />1. Gateway-level EnvoyProxy (referenced via Gateway.spec.infrastructure.parametersRef)<br />2. GatewayClass-level EnvoyProxy (referenced via GatewayClass.spec.parametersRef)<br />3. This EnvoyProxy default spec<br />The merge strategy for a more specific EnvoyProxy is controlled by its<br />spec.mergeType field. If unset on the Gateway-level EnvoyProxy, it completely<br />replaces the GatewayClass-level settings. If unset on the GatewayClass-level<br />EnvoyProxy, the Gateway-level mergeType is used to merge over this default spec,<br />and Replace if that is unset too.<br />Note: mergeType has no effect in this default EnvoyProxySpec. |


#### EnvoyGatewayTelemetry



EnvoyGatewayTelemetry defines telemetry configurations for envoy gateway control plane.
Control plane will focus on metrics observability telemetry and tracing telemetry later.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `metrics` | _[EnvoyGatewayMetrics](#envoygatewaymetrics)_ |  true  |  | Metrics defines metrics configuration for envoy gateway. |
| `traces` | _[EnvoyGatewayTraces](#envoygatewaytraces)_ |  true  |  | Traces defines traces configuration for envoy gateway. |


#### EnvoyGatewayTopologyInjector



EnvoyGatewayTopologyInjector defines the configuration for topology injector MutatatingWebhookConfiguration

_Appears in:_
- [EnvoyGatewayKubernetesInfrastructureConfiguration](#envoygatewaykubernetesinfrastructureconfiguration)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `disabled` | _boolean_ |  false  |  |  |


#### EnvoyGatewayTraceSink



EnvoyGatewayTraceSink defines control plane
trace sinks where traces are sent to.

_Appears in:_
- [EnvoyGatewayTraces](#envoygatewaytraces)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[TraceSinkType](#tracesinktype)_ |  true  | OpenTelemetry | Type defines the trace sink type.<br />EG control plane currently supports OpenTelemetry. |
| `openTelemetry` | _[EnvoyGatewayOpenTelemetrySink](#envoygatewayopentelemetrysink)_ |  true  |  | OpenTelemetry defines the configuration for OpenTelemetry sink.<br />It's required if the sink type is OpenTelemetry. |


#### EnvoyGatewayTraces



EnvoyGatewayTraces defines control plane tracing configurations.

_Appears in:_
- [EnvoyGatewayTelemetry](#envoygatewaytelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `sink` | _[EnvoyGatewayTraceSink](#envoygatewaytracesink)_ |  true  |  | Sink defines the trace sink where traces are sent to. |
| `samplingRate` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | SamplingRate controls the fraction of traces that are sampled.<br />The value is expressed as a Gateway API Fraction (numerator/denominator).<br />If denominator is omitted, it defaults to 100. |


#### EnvoyJSONPatchConfig



EnvoyJSONPatchConfig defines the configuration for patching a Envoy xDS Resource
using JSONPatch semantic

_Appears in:_
- [EnvoyPatchPolicySpec](#envoypatchpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[EnvoyResourceType](#envoyresourcetype)_ |  true  |  | Type is the typed URL of the Envoy xDS Resource |
| `name` | _string_ |  true  |  | Name is the name of the resource |
| `operation` | _[JSONPatchOperation](#jsonpatchoperation)_ |  true  |  | Patch defines the JSON Patch Operation |


#### EnvoyPatchPolicy



EnvoyPatchPolicy allows the user to modify the generated Envoy xDS
resources by Envoy Gateway using this patch API



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`EnvoyPatchPolicy`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  true  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[EnvoyPatchPolicySpec](#envoypatchpolicyspec)_ |  true  |  | Spec defines the desired state of EnvoyPatchPolicy. |
| `status` | _[PolicyStatus](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#policystatus)_ |  true  |  | Status defines the current status of EnvoyPatchPolicy. |


#### EnvoyPatchPolicySpec



EnvoyPatchPolicySpec defines the desired state of EnvoyPatchPolicy.

_Appears in:_
- [EnvoyPatchPolicy](#envoypatchpolicy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[EnvoyPatchType](#envoypatchtype)_ |  true  |  | Type decides the type of patch.<br />Valid EnvoyPatchType values are "JSONPatch". |
| `jsonPatches` | _[EnvoyJSONPatchConfig](#envoyjsonpatchconfig) array_ |  false  |  | JSONPatch defines the JSONPatch configuration. |
| `targetRef` | _[LocalPolicyTargetReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#localpolicytargetreference)_ |  true  |  | TargetRef is the name of the Gateway API resource this policy<br />is being attached to.<br />By default, attaching to Gateway is supported and<br />when mergeGateways is enabled it should attach to GatewayClass.<br />This Policy and the TargetRef MUST be in the same namespace<br />for this Policy to have effect and be applied to the Gateway<br />TargetRef |
| `priority` | _integer_ |  true  |  | Priority of the EnvoyPatchPolicy.<br />If multiple EnvoyPatchPolicies are applied to the same<br />TargetRef, they will be applied in the ascending order of<br />the priority i.e. int32.min has the highest priority and<br />int32.max has the lowest priority.<br />Defaults to 0. |


#### EnvoyPatchType

_Underlying type:_ _string_

EnvoyPatchType specifies the types of Envoy patching mechanisms.

_Appears in:_
- [EnvoyPatchPolicySpec](#envoypatchpolicyspec)

| Value | Description |
| ----- | ----------- |
| `JSONPatch` | JSONPatchEnvoyPatchType allows the user to patch the generated xDS resources using JSONPatch semantics.<br />For more details on the semantics, please refer to https://datatracker.ietf.org/doc/html/rfc6902<br /> | 


#### EnvoyProxy



EnvoyProxy is the schema for the envoyproxies API.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`EnvoyProxy`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  false  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[EnvoyProxySpec](#envoyproxyspec)_ |  true  |  | EnvoyProxySpec defines the desired state of EnvoyProxy. |
| `status` | _[EnvoyProxyStatus](#envoyproxystatus)_ |  false  |  | EnvoyProxyStatus defines the actual state of EnvoyProxy. |


#### EnvoyProxyAncestorStatus





_Appears in:_
- [EnvoyProxyStatus](#envoyproxystatus)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `conditions` | _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#condition-v1-meta) array_ |  false  |  | Conditions describes the status of the Policy with respect to the given Ancestor. |
| `ancestorRef` | _[ParentReference](#parentreference)_ |  true  |  | AncestorRef corresponds a GatewayClass or Gateway use this EnvoyProxy with ParametersReference. |






#### EnvoyProxyGeoIP



EnvoyProxyGeoIP defines shared GeoIP provider settings for EnvoyProxy.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `provider` | _[GeoIPProvider](#geoipprovider)_ |  true  |  | Provider defines the GeoIP provider configuration used by GeoIP filter instances. |


#### EnvoyProxyHostProvider



EnvoyProxyHostProvider defines configuration for the "Host" resource provider.

_Appears in:_
- [EnvoyProxyProvider](#envoyproxyprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `envoyVersion` | _string_ |  false  |  | EnvoyVersion is the version of Envoy to use. If unspecified, the version<br />against which Envoy Gateway is built will be used. |


#### EnvoyProxyKubernetesProvider



EnvoyProxyKubernetesProvider defines configuration for the Kubernetes resource
provider.

_Appears in:_
- [EnvoyProxyProvider](#envoyproxyprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `envoyDeployment` | _[KubernetesDeploymentSpec](#kubernetesdeploymentspec)_ |  false  |  | EnvoyDeployment defines the desired state of the Envoy deployment resource.<br />If unspecified, default settings for the managed Envoy deployment resource<br />are applied. |
| `envoyDaemonSet` | _[KubernetesDaemonSetSpec](#kubernetesdaemonsetspec)_ |  false  |  | EnvoyDaemonSet defines the desired state of the Envoy daemonset resource.<br />Disabled by default, a deployment resource is used instead to provision the Envoy Proxy fleet |
| `envoyService` | _[KubernetesServiceSpec](#kubernetesservicespec)_ |  false  |  | EnvoyService defines the desired state of the Envoy service resource.<br />If unspecified, default settings for the managed Envoy service resource<br />are applied. |
| `envoyHpa` | _[KubernetesHorizontalPodAutoscalerSpec](#kuberneteshorizontalpodautoscalerspec)_ |  false  |  | EnvoyHpa defines the Horizontal Pod Autoscaler settings for Envoy Proxy Deployment.<br />If the HPA is set, the Replicas field from EnvoyDeployment will be ignored, and the<br />number of replicas is solely managed by the HPA. Use MinReplicas to control the<br />lower bound of the replica count instead. |
| `useListenerPortAsContainerPort` | _boolean_ |  false  |  | UseListenerPortAsContainerPort disables the port shifting feature in the Envoy Proxy.<br />When set to false (default value), if the service port is a privileged port (1-1023), add a constant to the value converting it into an ephemeral port.<br />This allows the container to bind to the port without needing a CAP_NET_BIND_SERVICE capability. |
| `envoyPDB` | _[KubernetesPodDisruptionBudgetSpec](#kubernetespoddisruptionbudgetspec)_ |  false  |  | EnvoyPDB allows to control the pod disruption budget of an Envoy Proxy. |
| `envoyServiceAccount` | _[KubernetesServiceAccountSpec](#kubernetesserviceaccountspec)_ |  true  |  | EnvoyServiceAccount defines the desired state of the Envoy service account resource. |


#### EnvoyProxyProvider



EnvoyProxyProvider defines the desired state of a resource provider.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[EnvoyProxyProviderType](#envoyproxyprovidertype)_ |  true  |  | Type is the type of resource provider to use. A resource provider provides<br />infrastructure resources for running the data plane, e.g. Envoy proxy, and<br />optional auxiliary control planes. Supported types are "Kubernetes" and "Host". |
| `kubernetes` | _[EnvoyProxyKubernetesProvider](#envoyproxykubernetesprovider)_ |  false  |  | Kubernetes defines the desired state of the Kubernetes resource provider.<br />Kubernetes provides infrastructure resources for running the data plane,<br />e.g. Envoy proxy. If unspecified and type is "Kubernetes", default settings<br />for managed Kubernetes resources are applied. |
| `host` | _[EnvoyProxyHostProvider](#envoyproxyhostprovider)_ |  false  |  | Host provides runtime deployment of the data plane as a child process on the<br />host environment.<br />If unspecified and type is "Host", default settings for the custom provider<br />are applied. |


#### EnvoyProxyProviderType

_Underlying type:_ _string_

EnvoyProxyProviderType defines the types of providers supported by Envoy Proxy.

_Appears in:_
- [EnvoyProxyProvider](#envoyproxyprovider)

| Value | Description |
| ----- | ----------- |
| `Kubernetes` | EnvoyProxyProviderTypeKubernetes defines the "Kubernetes" provider.<br /> | 
| `Host` | EnvoyProxyProviderTypeHost defines the "Host" provider.<br /> | 


#### EnvoyProxySpec



EnvoyProxySpec defines the desired state of EnvoyProxy.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)
- [EnvoyProxy](#envoyproxy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `xds` | _[ProxyXDS](#proxyxds)_ |  false  |  | XDS configures the xDS resources generated for this proxy. |
| `provider` | _[EnvoyProxyProvider](#envoyproxyprovider)_ |  false  |  | Provider defines the desired resource provider and provider-specific configuration.<br />If unspecified, the "Kubernetes" resource provider is used with default configuration<br />parameters. |
| `logging` | _[ProxyLogging](#proxylogging)_ |  true  | \{ level:map[default:warn] \} | Logging defines logging parameters for managed proxies. |
| `telemetry` | _[ProxyTelemetry](#proxytelemetry)_ |  false  |  | Telemetry defines telemetry parameters for managed proxies. |
| `bootstrap` | _[ProxyBootstrap](#proxybootstrap)_ |  false  |  | Bootstrap defines the Envoy Bootstrap as a YAML string.<br />Visit https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/bootstrap/v3/bootstrap.proto#envoy-v3-api-msg-config-bootstrap-v3-bootstrap<br />to learn more about the syntax.<br />If set, this is the Bootstrap configuration used for the managed Envoy Proxy fleet instead of the default Bootstrap configuration<br />set by Envoy Gateway.<br />Some fields within the Bootstrap that are required to communicate with the xDS Server (Envoy Gateway) and receive xDS resources<br />from it are not configurable and will result in the `EnvoyProxy` resource being rejected.<br />Backward compatibility across minor versions is not guaranteed.<br />We strongly recommend using `egctl x translate` to generate a `EnvoyProxy` resource with the `Bootstrap` field set to the default<br />Bootstrap configuration used. You can edit this configuration, and rerun `egctl x translate` to ensure there are no validation errors. |
| `concurrency` | _integer_ |  false  |  | Concurrency defines the number of worker threads to run. If unset, it defaults to<br />the number of cpuset threads on the platform. |
| `routingType` | _[RoutingType](#routingtype)_ |  false  |  | RoutingType can be set to "Service" to use the Service Cluster IP for routing to the backend,<br />or it can be set to "Endpoint" to use Endpoint routing. The default is "Endpoint". |
| `extraArgs` | _string array_ |  false  |  | ExtraArgs defines additional command line options that are provided to Envoy.<br />More info: https://www.envoyproxy.io/docs/envoy/latest/operations/cli#command-line-options<br />Note: some command line options are used internally(e.g. --log-level) so they cannot be provided here. |
| `mergeGateways` | _boolean_ |  false  |  | MergeGateways defines if Gateway resources should be merged onto the same Envoy Proxy Infrastructure.<br />Setting this field to true would merge all Gateway Listeners under the parent Gateway Class.<br />This means that the port, protocol and hostname tuple must be unique for every listener.<br />If a duplicate listener is detected, the newer listener (based on timestamp) will be rejected and its status will be updated with a "Accepted=False" condition.<br />Mutually exclusive with MergeBackends. |
| `mergeBackends` | _[MergeBackendsConfig](#mergebackendsconfig)_ |  false  |  | MergeBackends configures cluster deduplication: routes that reference the same backend<br />share a single Envoy cluster instead of Envoy Gateway generating one cluster per route<br />rule. This reduces xDS size, active health-check traffic, and stats cardinality, and<br />improves upstream connection pooling.<br />Only a route's own backendRefs (HTTPRoute, GRPCRoute, TLSRoute, TCPRoute, UDPRoute) are<br />considered. A backend used any other way, such as a RequestMirror filter or an external<br />service of a SecurityPolicy or EnvoyExtensionPolicy, is never merged. A BackendTrafficPolicy<br />that targets a backend only reports status for Gateways where the backend is used as a route<br />backendRef.<br />Disabled when unset; specifying this field at all (even without further configuration)<br />enables it. Mutually exclusive with MergeGateways. |
| `shutdown` | _[ShutdownConfig](#shutdownconfig)_ |  false  |  | Shutdown defines configuration for graceful envoy shutdown process. |
| `filterOrder` | _[FilterPosition](#filterposition) array_ |  false  |  | FilterOrder defines the order of filters in the Envoy proxy's HTTP filter chain.<br />The FilterPosition in the list will be applied in the order they are defined.<br />If unspecified, the default filter order is applied.<br />Default filter order is:<br />- envoy.filters.http.custom_response<br />- envoy.filters.http.health_check<br />- envoy.filters.http.fault<br />- envoy.filters.http.cors<br />- envoy.filters.http.header_mutation<br />- envoy.filters.http.ext_authz<br />- envoy.filters.http.api_key_auth<br />- envoy.filters.http.basic_auth<br />- envoy.filters.http.oauth2<br />- envoy.filters.http.jwt_authn<br />- envoy.filters.http.stateful_session<br />- envoy.filters.http.buffer<br />- envoy.filters.http.lua<br />- envoy.filters.http.ext_proc<br />- envoy.filters.http.wasm<br />- envoy.filters.http.dynamic_modules<br />- envoy.filters.http.geoip<br />- envoy.filters.http.rbac<br />- envoy.filters.http.local_ratelimit<br />- envoy.filters.http.ratelimit<br />- envoy.filters.http.bandwidth_limit<br />- envoy.filters.http.grpc_web<br />- envoy.filters.http.grpc_json_transcoder<br />- envoy.filters.http.grpc_stats<br />- envoy.filters.http.credential_injector<br />- envoy.filters.http.compressor<br />- envoy.filters.http.dynamic_forward_proxy<br />- envoy.filters.http.alternate_protocols_cache<br />- envoy.filters.http.router<br />Note: "envoy.filters.http.router" cannot be reordered, it's always the last filter in the chain. |
| `backendTLS` | _[BackendTLSConfig](#backendtlsconfig)_ |  false  |  | BackendTLS is the TLS configuration for the Envoy proxy to use when connecting to backends.<br />These settings are applied on backends for which TLS policies are specified. |
| `ipFamily` | _[IPFamily](#ipfamily)_ |  false  |  | IPFamily specifies the IP family for the EnvoyProxy fleet.<br />This setting only affects the Gateway listener port and does not impact<br />other aspects of the Envoy proxy configuration.<br />If not specified, the system will operate as follows:<br />- It defaults to IPv4 only.<br />- IPv6 and dual-stack environments are not supported in this default configuration.<br />Note: To enable IPv6 or dual-stack functionality, explicit configuration is required. |
| `preserveRouteOrder` | _boolean_ |  false  |  | PreserveRouteOrder determines if the order of matching for HTTPRoutes is determined by Gateway-API<br />specification (https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#httprouterule)<br />or preserves the order defined by users in the HTTPRoute's HTTPRouteRule list.<br />Default: False |
| `luaValidation` | _[LuaValidation](#luavalidation)_ |  false  |  | LuaValidation determines strictness of the Lua script validation for Lua EnvoyExtensionPolicies<br />Default: Strict<br />Deprecated: Use Lua.ValidationType instead. This field will be removed in a future release. |
| `lua` | _[LuaValidationConfig](#luavalidationconfig)_ |  false  |  | Lua configures how Lua scripts from EnvoyExtensionPolicy resources are<br />validated in the gateway controller. It selects the validation mode and, for the Strict<br />mode, defines the filesystem paths and environment variables the scripts are permitted to<br />access during validation. |
| `dynamicModules` | _[DynamicModuleEntry](#dynamicmoduleentry) array_ |  false  |  | DynamicModules defines the set of dynamic modules that are allowed to be<br />used by EnvoyExtensionPolicy resources and dynamic module load balancer<br />policies. Each entry registers a module by a logical name and specifies<br />the shared library that Envoy will load.<br />The EnvoyProxy owner is responsible for ensuring the module .so files are available<br />on the proxy container's filesystem (e.g., via init containers, custom images,<br />or shared volumes). |
| `wasmModules` | _[WasmModuleEntry](#wasmmoduleentry) array_ |  false  |  | WasmModules defines the set of Wasm modules that are allowed to be used by<br />EnvoyExtensionPolicy resources. Each entry registers a module by a logical<br />name and a source (currently Local path).<br />When EnvoyExtensionPolicy.wasm[].code is omitted, wasm[].name is looked up<br />in this list.<br />The EnvoyProxy owner is responsible for ensuring Local modules are available<br />on the proxy container's filesystem (e.g., via init containers, custom images,<br />or shared volumes). EnvoyExtensionPolicy never carries a raw filesystem path. |
| `geoIP` | _[EnvoyProxyGeoIP](#envoyproxygeoip)_ |  false  |  | GeoIP defines shared GeoIP provider configuration for this EnvoyProxy fleet. |
| `mergeType` | _[MergeType](#mergetype)_ |  false  |  | MergeType controls how this EnvoyProxy merges with less specific configurations<br />in the hierarchy (EnvoyGateway defaults < GatewayClass < Gateway).<br />If unset on a Gateway's EnvoyProxy, it completely replaces the GatewayClass's settings.<br />If unset on a GatewayClass's EnvoyProxy, the Gateway EnvoyProxy's MergeType is used to<br />merge over EnvoyGateway defaults, and Replace if that is unset too.<br />When merging, if this EnvoyProxy sets envoyDeployment or envoyDaemonSet and a less<br />specific configuration sets the other, the less specific workload is converted to<br />the selected kind: its container, pod and name settings are kept, and settings that<br />only apply to the previous kind (including its patch, and envoyHpa when switching<br />to envoyDaemonSet) are dropped.<br />Note: this field has no effect when set in EnvoyGateway's default EnvoyProxySpec. |


#### EnvoyProxyStatus



EnvoyProxyStatus defines the observed state of EnvoyProxy.

_Appears in:_
- [EnvoyProxy](#envoyproxy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |


#### EnvoyResourceType

_Underlying type:_ _string_

EnvoyResourceType specifies the type URL of the Envoy resource.

_Appears in:_
- [EnvoyJSONPatchConfig](#envoyjsonpatchconfig)

| Value | Description |
| ----- | ----------- |
| `type.googleapis.com/envoy.config.listener.v3.Listener` | ListenerEnvoyResourceType defines the Type URL of the Listener resource<br /> | 
| `type.googleapis.com/envoy.config.route.v3.RouteConfiguration` | RouteConfigurationEnvoyResourceType defines the Type URL of the RouteConfiguration resource<br /> | 
| `type.googleapis.com/envoy.config.cluster.v3.Cluster` | ClusterEnvoyResourceType defines the Type URL of the Cluster resource<br /> | 
| `type.googleapis.com/envoy.config.endpoint.v3.ClusterLoadAssignment` | ClusterLoadAssignmentEnvoyResourceType defines the Type URL of the ClusterLoadAssignment resource<br /> | 
| `type.googleapis.com/envoy.extensions.transport_sockets.tls.v3.Secret` | SecretEnvoyResourceType defines the Type URL of the Secret resource<br /> | 


#### ExtAuth



ExtAuth defines the configuration for External Authorization.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `grpc` | _[GRPCExtAuthService](#grpcextauthservice)_ |  true  |  | GRPC defines the gRPC External Authorization service.<br />Either GRPCService or HTTPService must be specified,<br />and only one of them can be provided. |
| `http` | _[HTTPExtAuthService](#httpextauthservice)_ |  true  |  | HTTP defines the HTTP External Authorization service.<br />Either GRPCService or HTTPService must be specified,<br />and only one of them can be provided. |
| `headersToExtAuth` | _string array_ |  false  |  | HeadersToExtAuth defines the client request headers that will be included<br />in the request to the external authorization service.<br />Note: If not specified, the default behavior for gRPC and HTTP external<br />authorization services is different due to backward compatibility reasons.<br />All headers will be included in the check request to a gRPC authorization server.<br />Only the following headers will be included in the check request to an HTTP<br />authorization server: Host, Method, Path, Content-Length, and Authorization.<br />And these headers will always be included to the check request to an HTTP<br />authorization server by default, no matter whether they are specified<br />in HeadersToExtAuth or not. |
| `bodyToExtAuth` | _[BodyToExtAuth](#bodytoextauth)_ |  false  |  | BodyToExtAuth defines the Body to Ext Auth configuration. |
| `timeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | Timeout defines the timeout for requests to the external authorization service.<br />If not specified, defaults to 10 seconds. |
| `failOpen` | _boolean_ |  false  | false | FailOpen is a switch used to control the behavior when a response from the External Authorization service cannot be obtained.<br />If FailOpen is set to true, the system allows the traffic to pass through.<br />Otherwise, if it is set to false or not set (defaulting to false),<br />the system blocks the traffic and returns a HTTP 5xx error, reflecting a fail-closed approach.<br />This setting determines whether to prioritize accessibility over strict security in case of authorization service failure.<br />If set to true, the External Authorization will also be bypassed if its configuration is invalid. |
| `recomputeRoute` | _boolean_ |  false  |  | RecomputeRoute clears the route cache and recalculates the routing decision.<br />This field must be enabled if the headers added or modified by the ExtAuth are used for<br />route matching decisions. If the recomputation selects a new route, features targeting<br />the new matched route will be applied. |
| `includeRouteMetadata` | _boolean_ |  false  |  | IncludeRouteMetadata sends Envoy Gateway's built-in route metadata to the<br />external authorization service as context.<br />This includes Envoy Gateway's built-in metadata for the selected route in<br />the "envoy-gateway" metadata namespace.<br />The metadata is exposed under the "resources" field as a list of route<br />resource objects. For example:<br />envoy-gateway:<br />  resources:<br />  - kind: HTTPRoute<br />    name: backend<br />    namespace: default<br />    annotations:<br />      foo: bar<br />The resource object may include fields such as kind, namespace, name,<br />sectionName, and supported route annotations. |
| `contextExtensions` | _[ContextExtension](#contextextension) array_ |  false  |  | ContextExtensions are analogous to http_request.headers, however these<br />contents will not be sent to the upstream server. This provides an<br />extension mechanism for sending additional information to the auth server<br />without modifying the proto definition. It maps to the internal opaque<br />context in the filter chain. |
| `statusOnError` | _integer_ |  false  |  | Sets the HTTP status that is returned when the authorization service returns an error<br />or cannot be reached. Defaults to 403 Forbidden.<br />Only 4xx and 5xx status codes are supported. |


#### ExtProc



ExtProc defines the configuration for External Processing filter.

_Appears in:_
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `messageTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MessageTimeout is the timeout for a response to be returned from the external processor<br />Default: 200ms |
| `failOpen` | _boolean_ |  false  | false | FailOpen is a switch used to control the behavior when failing to call the external processor.<br />If FailOpen is set to true, the system bypasses the ExtProc extension and<br />allows the traffic to pass through. If it is set to false or<br />not set (defaulting to false), the system blocks the traffic and returns<br />an HTTP 5xx error.<br />If set to true, the ExtProc extension will also be bypassed if the configuration is invalid. |
| `processingMode` | _[ExtProcProcessingMode](#extprocprocessingmode)_ |  false  |  | ProcessingMode defines how request and response body is processed<br />Default: header and body are not sent to the external processor |
| `shadowMode` | _boolean_ |  false  |  | ShadowMode sets if envoy gateway should treat this external processor as "send and go".<br />When enabled, Envoy forwards request/response data to the external processor but does<br />not wait for or apply any response from it. This maps to Envoy's `observability_mode`<br />on the ext_proc filter.<br />Defaults to false. |
| `metadata` | _[ExtProcMetadata](#extprocmetadata)_ |  false  |  | Metadata defines options related to the sending and receiving of dynamic metadata.<br />These options define which metadata namespaces would be sent to the processor and which dynamic metadata<br />namespaces the processor would be permitted to emit metadata to.<br />Users can specify custom namespaces or well-known envoy metadata namespace (such as envoy.filters.http.ext_authz)<br />documented here: https://www.envoyproxy.io/docs/envoy/latest/configuration/advanced/well_known_dynamic_metadata#well-known-dynamic-metadata<br />Default: no metadata context is sent or received from the external processor |
| `statusOnError` | _integer_ |  false  |  | Sets the HTTP status that is returned to the client when the external processor returns an error<br />or cannot be reached. Defaults to 500 Internal Server Error.<br />Only 4xx and 5xx status codes are supported. |


#### ExtProcBodyProcessingMode

_Underlying type:_ _string_



_Appears in:_
- [ProcessingModeOptions](#processingmodeoptions)

| Value | Description |
| ----- | ----------- |
| `Streamed` | StreamedExtProcBodyProcessingMode will stream the body to the server in pieces as they arrive at the proxy.<br /> | 
| `Buffered` | BufferedExtProcBodyProcessingMode will buffer the message body in memory and send the entire body at once. If the body exceeds the configured buffer limit, then the downstream system will receive an error.<br /> | 
| `FullDuplexStreamed` | FullDuplexStreamedExtBodyProcessingMode will send the body in pieces, to be read in a stream. When enabled, trailers are also sent, and failOpen must be false.<br />Full details here: https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/processing_mode.proto.html#enum-extensions-filters-http-ext-proc-v3-processingmode-bodysendmode<br /> | 
| `BufferedPartial` | BufferedPartialExtBodyHeaderProcessingMode will buffer the message body in memory and send the entire body in one chunk. If the body exceeds the configured buffer limit, then the body contents up to the buffer limit will be sent.<br /> | 


#### ExtProcMetadata



ExtProcMetadata defines options related to the sending and receiving of dynamic metadata to and from the
external processor service

_Appears in:_
- [ExtProc](#extproc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `accessibleNamespaces` | _string array_ |  false  |  | AccessibleNamespaces are metadata namespaces that are sent to the external processor as context |
| `writableNamespaces` | _string array_ |  false  |  | WritableNamespaces are metadata namespaces that the external processor can write to |


#### ExtProcProcessingMode



ExtProcProcessingMode defines if and how headers and bodies are sent to the service.
https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ext_proc/v3/processing_mode.proto#envoy-v3-api-msg-extensions-filters-http-ext-proc-v3-processingmode

_Appears in:_
- [ExtProc](#extproc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `request` | _[ProcessingModeOptions](#processingmodeoptions)_ |  false  |  | Defines processing mode for requests. If present, request headers are sent. Request body is processed according<br />to the specified mode. |
| `response` | _[ProcessingModeOptions](#processingmodeoptions)_ |  false  |  | Defines processing mode for responses. If present, response headers are sent. Response body is processed according<br />to the specified mode. |
| `allowModeOverride` | _boolean_ |  false  |  | AllowModeOverride allows the external processor to override the processing mode set via the<br />`mode_override` field in the gRPC response message. This defaults to false. |


#### ExtensionAPISettings



ExtensionAPISettings defines the settings specific to Gateway API Extensions.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enableEnvoyPatchPolicy` | _boolean_ |  true  |  | EnableEnvoyPatchPolicy enables Envoy Gateway to<br />reconcile and implement the EnvoyPatchPolicy resources.<br />Warning: Enabling `EnvoyPatchPolicy` may lead to complete security compromise of your system.<br />Users with `EnvoyPatchPolicy` permissions can inject arbitrary configuration to proxies,<br />leading to high Confidentiality, Integrity and Availability risks. |
| `enableBackend` | _boolean_ |  true  |  | EnableBackend enables Envoy Gateway to<br />reconcile and implement the Backend resources. |
| `enableExtensionBackends` | _boolean_ |  false  |  | EnableExtensionBackends enables HTTP callout backend bindings declared in<br />EnvoyExtensionPolicy for Lua, Wasm and dynamic modules.<br />Disabled by default. Backend resources also require EnableBackend.<br />Bindings can add destinations that Envoy contacts using its network<br />access and any client certificate selected by the backend TLS configuration. |
| `disableLua` | _boolean_ |  false  |  | DisableLua determines if Lua EnvoyExtensionPolicies should be disabled.<br />If set to true, the Lua EnvoyExtensionPolicy feature will be disabled.<br />This field is mutually exclusive with EnableLua.<br />Deprecated: Use EnableLua instead. This field will be removed in a future release. |
| `enableLua` | _boolean_ |  false  |  | EnableLua enables the Lua EnvoyExtensionPolicy feature.<br />If set to true, the Lua EnvoyExtensionPolicy feature will be enabled.<br />By default, Lua policies are disabled.<br />This field is mutually exclusive with DisableLua. |
| `enableSDSSecretRef` | _boolean_ |  true  |  | EnableSDSSecretRef enables read SDS(Secret Discovery Service) settings from a secret(with type gateway.envoyproxy.io/sds). |


#### ExtensionBackend



ExtensionBackend binds an extension's backend alias to a backend resource.

_Appears in:_
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name is the alias used by extensions. It must be a lowercase DNS label<br />and unique within this policy. |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  true  |  | BackendRef references the backend for HTTP callouts. References to another<br />namespace require a ReferenceGrant allowing the policy that declares this binding. |
| `backendSettings` | _[ClusterSettings](#clustersettings)_ |  false  |  | BackendSettings configures connections and traffic for this binding's cluster.<br />Request timeouts and retries are controlled by the extension's callout API.<br />RequestTimeout and StreamIdleTimeout are not supported here.<br />DynamicModule load balancing is not supported here.<br />HTTP3 is not supported for extension backends. |


#### ExtensionHooks



ExtensionHooks defines extension hooks across all supported runners

_Appears in:_
- [ExtensionManager](#extensionmanager)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `xdsTranslator` | _[XDSTranslatorHooks](#xdstranslatorhooks)_ |  true  |  | XDSTranslator defines all the supported extension hooks for the xds-translator runner |


#### ExtensionManager



ExtensionManager defines the configuration for registering an extension manager to
the Envoy Gateway control plane.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  false  |  | Name is a unique identifier for this extension manager. Required when using<br />the plural ExtensionManagers field. Used for logging, metrics, and error identification. |
| `resources` | _[GroupVersionKind](#groupversionkind) array_ |  false  |  | Resources defines the set of K8s resources the extension will handle as route<br />filter resources |
| `policyResources` | _[GroupVersionKind](#groupversionkind) array_ |  false  |  | PolicyResources defines the set of K8S resources the extension server will handle<br />as directly attached Gateway API policies. Only policies in the same namespace as<br />the target Gateway resources are supported. Cross-namespace attachments are not supported. |
| `backendResources` | _[GroupVersionKind](#groupversionkind) array_ |  false  |  | BackendResources defines the set of K8s resources the extension will handle as<br />custom backendRef resources. These resources can be referenced in HTTPRoute<br />backendRefs to enable support for custom backend types (e.g., S3, Lambda, etc.)<br />that are not natively supported by Envoy Gateway.<br />The backend kinds Envoy Gateway resolves itself (core Service,<br />multicluster.x-k8s.io/ServiceImport and gateway.envoyproxy.io/Backend) are not allowed:<br />backendRefs are matched by group and kind, so listing one of them would hand every backendRef<br />of that kind in the cluster to the extension, bypassing Envoy Gateway's own validation and<br />endpoint resolution for it. Use the xDS translator hooks to adjust the clusters Envoy Gateway<br />generates for those backends instead. |
| `secretResources` | _[GroupVersionKind](#groupversionkind) array_ |  false  |  | SecretResources defines the set of K8s resources the extension will handle as secret<br />sources. These resources can be referenced in place of a Kubernetes Secret by group<br />and kind, allowing Envoy to use a secret held by an external provider. Currently this<br />covers a Gateway or ListenerSet listener's tls.certificateRefs; other secret consumers<br />may be added over time. |
| `hooks` | _[ExtensionHooks](#extensionhooks)_ |  true  |  | Hooks defines the set of hooks the extension supports |
| `service` | _[ExtensionService](#extensionservice)_ |  true  |  | Service defines the configuration of the extension service that the Envoy<br />Gateway Control Plane will call through extension hooks. |
| `failOpen` | _boolean_ |  false  |  | FailOpen defines if Envoy Gateway should ignore errors returned from the Extension Service hooks.<br />When set to false, Envoy Gateway does not ignore extension Service hook errors. As a result,<br />xDS updates are skipped for the relevant envoy proxy fleet and the previous state is preserved.<br />When set to true, if the Extension Service hooks return an error, no changes will be applied to the<br />source of the configuration which was sent to the extension server. The errors are ignored and the resulting<br />xDS configuration is updated in the xDS snapshot.<br />FailOpen does not apply to the Secret hook: its errors are never ignored.<br />Default: false |
| `maxMessageSize` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | MaxMessageSize defines the maximum message size in bytes that can be<br />sent to or received from the Extension Service.<br />Default: 4M |


#### ExtensionService



ExtensionService defines the configuration for connecting to a registered extension service.

_Appears in:_
- [EnvoyGatewayRemoteInfrastructureProvider](#envoygatewayremoteinfrastructureprovider)
- [ExtensionManager](#extensionmanager)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `hostname` | _string_ |  false  |  | Hostname defines an optional hostname for the backend endpoint. |
| `fqdn` | _[FQDNEndpoint](#fqdnendpoint)_ |  false  |  | FQDN defines a FQDN endpoint |
| `ip` | _[IPEndpoint](#ipendpoint)_ |  false  |  | IP defines an IP endpoint. Supports both IPv4 and IPv6 addresses. |
| `unix` | _[UnixSocket](#unixsocket)_ |  false  |  | Unix defines the unix domain socket endpoint |
| `zone` | _string_ |  false  |  | Zone defines the service zone of the backend endpoint. |
| `host` | _string_ |  false  |  | Host define the extension service hostname.<br />Deprecated: use the appropriate transport attribute instead (FQDN,IP,Unix). This field will be removed in v1.11. |
| `port` | _integer_ |  false  | 80 | Port defines the port the extension service is exposed on.<br />Deprecated: use the appropriate transport attribute instead (FQDN,IP,Unix). This field will be removed in v1.11. |
| `tls` | _[ExtensionTLS](#extensiontls)_ |  false  |  | TLS defines TLS configuration for communication between Envoy Gateway and<br />the extension service. |
| `retry` | _[ExtensionServiceRetry](#extensionserviceretry)_ |  false  |  | Retry defines the retry policy for to use when errors are encountered in communication with<br />the extension service. |
| `timeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | Timeout is the maximum duration of a single call to the extension service,<br />including the time spent waiting for the connection to become ready and<br />any retries. When the timeout is exceeded the call fails with<br />DEADLINE_EXCEEDED, which lets ExtensionManager.FailOpen take effect when the<br />extension service is unreachable.<br />If unset, calls have no deadline and block until the extension service<br />becomes reachable. |


#### ExtensionServiceRetry



ExtensionServiceRetry defines the retry policy for to use when errors are encountered in communication with the extension service.

_Appears in:_
- [ExtensionService](#extensionservice)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `maxAttempts` | _integer_ |  false  |  | MaxAttempts defines the maximum number of retry attempts.<br />Default: 4 |
| `initialBackoff` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | InitialBackoff defines the initial backoff in seconds for retries, details: https://github.com/grpc/proposal/blob/master/A6-client-retries.md#integration-with-service-config.<br />Default: 0.1s |
| `maxBackoff` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxBackoff defines the maximum backoff in seconds for retries.<br />Default: 1s |
| `backoffMultiplier` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | BackoffMultiplier defines the multiplier to use for exponential backoff for retries.<br />Default: 2.0 |
| `RetryableStatusCodes` | _[RetryableGRPCStatusCode](#retryablegrpcstatuscode) array_ |  false  |  | RetryableStatusCodes defines the grpc status code for which retries will be attempted.<br />Default: [ "UNAVAILABLE" ] |


#### ExtensionTLS



ExtensionTLS defines the TLS configuration when connecting to an extension service.

_Appears in:_
- [ExtensionService](#extensionservice)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `certificateRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  true  |  | CertificateRef is a reference to a Kubernetes Secret with a CA certificate in a key named "tls.crt".<br />The CA certificate is used by Envoy Gateway to verify the server certificate presented by the extension server. |
| `clientCertificateRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  false  |  | ClientCertificateRef is a reference to a Kubernetes Secret with a client certificate and key<br />for client certificate authentication (mTLS). The secret must contain both "tls.crt" and "tls.key" keys.<br />When specified, Envoy Gateway will present this client certificate to the extension server<br />for mTLS authentication. If not specified, only server certificate validation is performed. |


#### ExtractFrom



ExtractFrom is where to fetch the key from the coming request.
Only one of headers, params or cookies must be specified.

_Appears in:_
- [APIKeyAuth](#apikeyauth)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `headers` | _string array_ |  false  |  | Headers is the names of the header to fetch the key from.<br />If multiple headers are specified, envoy will look for the api key in the order of the list.<br />This field is optional, but only one of headers, params or cookies must be specified. |
| `params` | _string array_ |  false  |  | Params is the names of the query parameter to fetch the key from.<br />If multiple params are specified, envoy will look for the api key in the order of the list.<br />This field is optional, but only one of headers, params or cookies must be specified. |
| `cookies` | _string array_ |  false  |  | Cookies is the names of the cookie to fetch the key from.<br />If multiple cookies are specified, envoy will look for the api key in the order of the list.<br />This field is optional, but only one of headers, params or cookies must be specified. |


#### FQDNEndpoint



FQDNEndpoint describes TCP/UDP socket address, corresponding to Envoy's Socket Address
https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/address.proto#config-core-v3-socketaddress

_Appears in:_
- [BackendEndpoint](#backendendpoint)
- [ExtensionService](#extensionservice)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `hostname` | _string_ |  true  |  | Hostname defines the FQDN hostname of the backend endpoint. |
| `port` | _integer_ |  true  |  | Port defines the port of the backend endpoint. |


#### FaultInjection



FaultInjection defines the fault injection policy to be applied. This configuration can be used to
inject delays and abort requests to mimic failure scenarios such as service failures and overloads

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `delay` | _[FaultInjectionDelay](#faultinjectiondelay)_ |  false  |  | If specified, a delay will be injected into the request. |
| `abort` | _[FaultInjectionAbort](#faultinjectionabort)_ |  false  |  | If specified, the request will be aborted if it meets the configuration criteria. |


#### FaultInjectionAbort



FaultInjectionAbort defines the abort fault injection configuration

_Appears in:_
- [FaultInjection](#faultinjection)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `httpStatus` | _integer_ |  false  |  | StatusCode specifies the HTTP status code to be returned |
| `grpcStatus` | _integer_ |  false  |  | GrpcStatus specifies the GRPC status code to be returned |
| `percentage` | _float_ |  false  | 100 | Percentage specifies the percentage of requests to be aborted. Default 100%, if set 0, no requests will be aborted. Accuracy to 0.0001%. |


#### FaultInjectionDelay



FaultInjectionDelay defines the delay fault injection configuration

_Appears in:_
- [FaultInjection](#faultinjection)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `fixedDelay` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  true  |  | FixedDelay specifies the fixed delay duration |
| `percentage` | _float_ |  false  | 100 | Percentage specifies the percentage of requests to be delayed. Default 100%, if set 0, no requests will be delayed. Accuracy to 0.0001%. |


#### FileEnvoyProxyAccessLog





_Appears in:_
- [ProxyAccessLogSink](#proxyaccesslogsink)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _string_ |  true  |  | Path defines the file path used to expose envoy access log(e.g. /dev/stdout). |


#### FileEnvoyProxyHealthCheckLog



FileEnvoyProxyHealthCheckLog writes health check events as JSON to a local file path.

See: https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/health_check/event_sinks/file/v3/file.proto

_Appears in:_
- [ProxyHealthCheckLogSink](#proxyhealthchecklogsink)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _string_ |  true  |  | Path specifies the file path for health check event output.<br />Use /dev/stdout to write to standard output. |


#### FilterPosition



FilterPosition defines the position of an Envoy HTTP filter in the filter chain.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _[EnvoyFilter](#envoyfilter)_ |  true  |  | Name of the filter. |
| `before` | _[EnvoyFilter](#envoyfilter)_ |  true  |  | Before defines the filter that should come before the filter.<br />Only one of Before or After must be set. |
| `after` | _[EnvoyFilter](#envoyfilter)_ |  true  |  | After defines the filter that should come after the filter.<br />Only one of Before or After must be set. |


#### ForceLocalZone



ForceLocalZone defines override configuration for forcing all traffic to stay within the local zone instead of the default behavior
which maintains equal distribution among upstream endpoints while sending as much traffic as possible locally.

_Appears in:_
- [PreferLocalZone](#preferlocalzone)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `minEndpointsInZoneThreshold` | _integer_ |  false  |  | MinEndpointsInZoneThreshold is the minimum number of upstream endpoints in the local zone required to honor the forceLocalZone<br />override. This is useful for protecting zones with fewer endpoints. |


#### ForwardProtoConfig



ForwardProtoConfig configures the ports used to infer the x-forwarded-proto
header from the PROXY protocol destination port. When the restored local address
(populated by the PROXY protocol listener filter) has a destination port matching
one of these lists, the x-forwarded-proto header is set to the corresponding scheme.
At least one of httpsDestinationPorts or httpDestinationPorts must be set.

_Appears in:_
- [ProxyProtocolSettings](#proxyprotocolsettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `httpsDestinationPorts` | _integer array_ |  false  |  | HTTPSDestinationPorts are the destination ports treated as HTTPS.<br />When the PROXY protocol destination port matches one of these, the<br />x-forwarded-proto header is set to "https".<br />Common values: 443, 8443. |
| `httpDestinationPorts` | _integer array_ |  false  |  | HTTPDestinationPorts are the destination ports treated as HTTP.<br />When the PROXY protocol destination port matches one of these, the<br />x-forwarded-proto header is set to "http".<br />Common values: 80, 8080. |


#### GRPCActiveHealthChecker



GRPCActiveHealthChecker defines the settings of the GRPC health check.

_Appears in:_
- [ActiveHealthCheck](#activehealthcheck)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `service` | _string_ |  false  |  | Service to send in the health check request.<br />If this is not specified, then the health check request applies to the entire<br />server and not to a specific service. |
| `hostname` | _string_ |  false  |  | Hostname defines the value of the :authority header sent with active gRPC<br />health checks. Authority selection uses this order: this field, the<br />associated Backend endpoint hostname if available, then the effective Route<br />hostname. If none of them is set, Envoy falls back to the name of the<br />cluster, which is not a valid authority and is rejected by some gRPC<br />servers. |


#### GRPCExtAuthService



GRPCExtAuthService defines the gRPC External Authorization service
The authorization request message is defined in
https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/auth/v3/external_auth.proto

_Appears in:_
- [ExtAuth](#extauth)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |


#### GRPCJSONTranscoder



GRPCJSONTranscoder defines the configuration for gRPC-JSON transcoding.

_Appears in:_
- [HTTPRouteFilterSpec](#httproutefilterspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `protoDescriptor` | _[ProtoDescriptor](#protodescriptor)_ |  true  |  | ProtoDescriptor defines where to find the protobuf descriptor set of the gRPC services. |
| `services` | _string array_ |  false  |  | Services defines the gRPC services to transcode.<br />If not specified, all the services defined in the descriptor are transcoded,<br />except the ones that come from imported files. |
| `printOptions` | _[JSONPrintOptions](#jsonprintoptions)_ |  false  |  | PrintOptions defines how the gRPC response is printed as JSON. |
| `ignoreUnknownQueryParameters` | _boolean_ |  false  |  | IgnoreUnknownQueryParameters ignores the query parameters that can't be mapped to<br />a field of the gRPC request.<br />If false, a request with such a parameter is not transcoded and is sent to the<br />backend as is. |
| `convertGRPCStatus` | _boolean_ |  false  |  | ConvertGRPCStatus converts the gRPC status of an error response to the HTTP<br />status code and a JSON body. |
| `bodySize` | _[GRPCJSONTranscoderBodySize](#grpcjsontranscoderbodysize)_ |  false  |  | BodySize defines the maximum size of the request and response bodies to transcode. |


#### GRPCJSONTranscoderBodySize



GRPCJSONTranscoderBodySize defines the maximum size of the bodies to transcode.

_Appears in:_
- [GRPCJSONTranscoder](#grpcjsontranscoder)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `maxRequest` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | MaxRequest is the maximum size of a request body to transcode. A larger body is rejected<br />with HTTP 413. A JSON body is checked per chunk unless requestBuffer buffers it first.<br />If not set, the stream buffer limit is used, 32Ki for HTTP/1.1 and 64Ki for HTTP/2 by default.<br />Must be at most 4294967295 bytes.<br />For example, 1Mi, 64Mi etc.<br />Note that when the suffix is not provided, the value is interpreted as bytes. |
| `maxResponse` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | MaxResponse is the maximum size of a gRPC response to transcode. A larger unary response<br />is replaced with HTTP 500. A server stream is reset when the data held at once exceeds it.<br />If not set, the stream buffer limit is used, 32Ki for HTTP/1.1 and 64Ki for HTTP/2 by default.<br />Must be at most 4294967295 bytes.<br />For example, 1Mi, 64Mi etc.<br />Note that when the suffix is not provided, the value is interpreted as bytes. |


#### GRPCSettings



GRPCSettings provides gRPC configuration for listeners.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enableWeb` | _boolean_ |  false  |  | EnableWeb configures the gRPC-web filter on the listener.<br />The gRPC-web filter allows clients (typically browsers) to make gRPC calls<br />using HTTP/1.1 or HTTP/2.<br />This is enabled by default for GRPCRoute and opt-in for HTTPRoute.<br />In general, gRPC traffic should be handled via GRPCRoute, but there are cases where<br />users want to route gRPC using HTTPRoute for its richer matching capabilities.<br />Therefore, we enable this behavior only when it is explicitly opted in. |


#### GRPCSuccessCode

_Underlying type:_ _string_

GRPCSuccessCode defines gRPC status codes as defined in
https://github.com/grpc/grpc/blob/master/doc/statuscodes.md#status-codes-and-their-use-in-grpc.

_Appears in:_
- [GRPCSuccessCriteria](#grpcsuccesscriteria)

| Value | Description |
| ----- | ----------- |
| `Ok` |  | 
| `Cancelled` |  | 
| `Unknown` |  | 
| `InvalidArgument` |  | 
| `DeadlineExceeded` |  | 
| `NotFound` |  | 
| `AlreadyExists` |  | 
| `PermissionDenied` |  | 
| `ResourceExhausted` |  | 
| `FailedPrecondition` |  | 
| `Aborted` |  | 
| `OutOfRange` |  | 
| `Unimplemented` |  | 
| `Internal` |  | 
| `Unavailable` |  | 
| `DataLoss` |  | 
| `Unauthenticated` |  | 


#### GRPCSuccessCriteria



GRPCSuccessCriteria defines success criteria for gRPC requests.

_Appears in:_
- [AdmissionControlSuccessCriteria](#admissioncontrolsuccesscriteria)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `statusCodes` | _[GRPCSuccessCode](#grpcsuccesscode) array_ |  false  |  | StatusCodes defines gRPC status codes that are considered successful.<br />Status codes are defined in https://github.com/grpc/grpc/blob/master/doc/statuscodes.md#status-codes-and-their-use-in-grpc. |


#### Gateway



Gateway defines the desired Gateway API configuration of Envoy Gateway.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `controllerName` | _string_ |  false  |  | ControllerName defines the name of the Gateway API controller. If unspecified,<br />defaults to "gateway.envoyproxy.io/gatewayclass-controller". See the following<br />for additional details:<br />  https://gateway-api.sigs.k8s.io/reference/api-spec/main/spec/#gatewayclass |


#### GatewayAPI

_Underlying type:_ _string_

GatewayAPI defines an experimental Gateway API resource that can be enabled.

_Appears in:_
- [GatewayAPISettings](#gatewayapisettings)



#### GatewayAPISettings



GatewayAPISettings provides a mechanism to opt into experimental Gateway API resources.
These APIs are experimental today and are subject to change or removal as they mature.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enabled` | _[GatewayAPI](#gatewayapi) array_ |  true  |  |  |


#### GeoIPAnonymousMatch



GeoIPAnonymousMatch matches anonymous network signals emitted by the GeoIP provider.
If multiple fields are specified, all specified fields must match.
These signals are not mutually exclusive. A single IP may satisfy multiple
flags at the same time (for example, a commercial VPN exit IP may also be
classified as a public proxy, so both IsVPN and IsProxy can be true).

_Appears in:_
- [ClientIPGeoLocation](#clientipgeolocation)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `isAnonymous` | _boolean_ |  false  |  | IsAnonymous matches whether the client IP is considered anonymous. |
| `isVPN` | _boolean_ |  false  |  | IsVPN matches whether the client IP is detected as VPN. |
| `isHosting` | _boolean_ |  false  |  | IsHosting matches whether the client IP belongs to a hosting provider. |
| `isTor` | _boolean_ |  false  |  | IsTor matches whether the client IP belongs to a Tor exit node. |
| `isProxy` | _boolean_ |  false  |  | IsProxy matches whether the client IP belongs to a public proxy. |


#### GeoIPDBSource



GeoIPDBSource defines where a GeoIP .mmdb database can be loaded from.

_Appears in:_
- [GeoIPMaxMind](#geoipmaxmind)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `local` | _[LocalGeoIPDBSource](#localgeoipdbsource)_ |  true  |  | Local is a database source from a local file. |


#### GeoIPMaxMind



GeoIPMaxMind configures the MaxMind provider.
These database files are expected to be mounted into the Envoy container, and a sidecar container can be used to update the database files.

_Appears in:_
- [GeoIPProvider](#geoipprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `cityDbSource` | _[GeoIPDBSource](#geoipdbsource)_ |  false  |  | CityDBSource configures the City database source. |
| `countryDbSource` | _[GeoIPDBSource](#geoipdbsource)_ |  false  |  | CountryDBSource configures the Country database source. |
| `asnDbSource` | _[GeoIPDBSource](#geoipdbsource)_ |  false  |  | ASNDBSource configures the ASN database source. |
| `ispDbSource` | _[GeoIPDBSource](#geoipdbsource)_ |  false  |  | ISPDBSource configures the ISP database source. |
| `anonymousIpDbSource` | _[GeoIPDBSource](#geoipdbsource)_ |  false  |  | AnonymousIPDBSource configures the Anonymous IP database source. |


#### GeoIPProvider



GeoIPProvider defines provider-specific settings.

_Appears in:_
- [EnvoyProxyGeoIP](#envoyproxygeoip)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[GeoIPProviderType](#geoipprovidertype)_ |  true  |  |  |
| `maxMind` | _[GeoIPMaxMind](#geoipmaxmind)_ |  false  |  | MaxMind configures the MaxMind provider. |


#### GeoIPProviderType

_Underlying type:_ _string_

GeoIPProviderType enumerates GeoIP providers supported by Envoy Gateway.

_Appears in:_
- [GeoIPProvider](#geoipprovider)

| Value | Description |
| ----- | ----------- |
| `MaxMind` | GeoIPProviderTypeMaxMind configures Envoy with the MaxMind provider pointing to local files.<br /> | 


#### GlobalRateLimit



GlobalRateLimit defines global rate limit configuration.

_Appears in:_
- [RateLimitSpec](#ratelimitspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rules` | _[RateLimitRule](#ratelimitrule) array_ |  true  |  | Rules are a list of RateLimit selectors and limits. Each rule and its<br />associated limit is applied in a mutually exclusive way. If a request<br />matches multiple rules, each of their associated limits get applied, so a<br />single request might increase the rate limit counters for multiple rules<br />if selected. The rate limit service will return a logical OR of the individual<br />rate limit decisions of all matching rules. For example, if a request<br />matches two rules, one rate limited and one not, the final decision will be<br />to rate limit the request. |


#### GroupVersionKind



GroupVersionKind unambiguously identifies a Kind.
It can be converted to k8s.io/apimachinery/pkg/runtime/schema.GroupVersionKind

_Appears in:_
- [ExtensionManager](#extensionmanager)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `group` | _string_ |  true  |  |  |
| `version` | _string_ |  true  |  |  |
| `kind` | _string_ |  true  |  |  |


#### GzipCompressionStrategy

_Underlying type:_ _string_

GzipCompressionStrategy defines the zlib compression strategies supported by the Gzip compressor.

_Appears in:_
- [GzipCompressor](#gzipcompressor)

| Value | Description |
| ----- | ----------- |
| `Default` | GzipCompressionStrategyDefault is the default zlib compression strategy,<br />suitable for most of the content.<br /> | 
| `Filtered` | GzipCompressionStrategyFiltered is a compression strategy for data produced<br />by a filter or predictor.<br /> | 
| `HuffmanOnly` | GzipCompressionStrategyHuffmanOnly is a compression strategy that only uses<br />Huffman encoding.<br /> | 
| `RLE` | GzipCompressionStrategyRLE is a compression strategy that limits match<br />distances to one (run-length encoding), designed for image data.<br /> | 
| `Fixed` | GzipCompressionStrategyFixed is a compression strategy that prevents the<br />use of dynamic Huffman codes.<br /> | 


#### GzipCompressor



GzipCompressor defines the config for the Gzip compressor.
The default values can be found here:
https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/compression/gzip/compressor/v3/gzip.proto#extension-envoy-compression-gzip-compressor

_Appears in:_
- [Compression](#compression)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `compressionLevel` | _integer_ |  false  |  | CompressionLevel sets the zlib compression level, from 1 (fastest compression,<br />lowest compression ratio) to 9 (slowest compression, best compression ratio).<br />If not set, Envoy uses the zlib default level, which is equivalent to level 6. |
| `compressionStrategy` | _[GzipCompressionStrategy](#gzipcompressionstrategy)_ |  false  |  | CompressionStrategy selects the zlib compression strategy, which is directly<br />related to the characteristics of the content. Most of the time "Default" is<br />the best choice. If not set, defaults to Default. |
| `memoryLevel` | _integer_ |  false  |  | MemoryLevel controls the amount of internal memory used by zlib, from 1 to 9.<br />Higher values use more memory, but are faster and produce better compression<br />results. If not set, defaults to 5. |
| `windowBits` | _integer_ |  false  |  | WindowBits represents the base two logarithm of the compressor's window size,<br />from 9 to 15. Larger window results in better compression at the expense of<br />memory usage. If not set, defaults to 12, which will produce a 4096 bytes window. |
| `chunkSize` | _integer_ |  false  |  | ChunkSize is the size in bytes of zlib's next output buffer, from 4096 to 65536.<br />If not set, defaults to 4096. |


#### HTTP10Settings



HTTP10Settings provides HTTP/1.0 configuration on the listener.

_Appears in:_
- [HTTP1Settings](#http1settings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `useDefaultHost` | _boolean_ |  false  |  | UseDefaultHost specifies whether a default Host header should be injected<br />into HTTP/1.0 requests that do not include one.<br />When set to true, Envoy Gateway injects the hostname associated with the<br />listener or route into the request, in the following order:<br />  1. If the targeted listener has a non-wildcard hostname, use that hostname.<br />  2. If there is exactly one HTTPRoute with a non-wildcard hostname under<br />     the targeted listener, use that hostname.<br /> Note: Setting this field to true without a non-wildcard hostname makes the<br />ClientTrafficPolicy invalid. |


#### HTTP1Settings



HTTP1Settings provides HTTP/1 configuration on the listener.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enableTrailers` | _boolean_ |  false  |  | EnableTrailers defines if HTTP/1 trailers should be proxied by Envoy.<br />Note: this field currently configures both the client connection and the backend HTTP/1<br />protocol settings. In a future release it will be restricted to the client connection only.<br />Use BackendTrafficPolicy.http1.enableTrailers for backend settings.<br />Enable the EnvoyGateway runtimeFlag ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly<br />to opt in to the new behavior now. |
| `preserveHeaderCase` | _boolean_ |  false  |  | PreserveHeaderCase defines if Envoy should preserve the letter case of headers.<br />By default, Envoy will lowercase all the headers.<br />Note: this field currently configures both the client connection and the backend HTTP/1<br />protocol settings. In a future release it will be restricted to the client connection only.<br />Use BackendTrafficPolicy.http1.preserveHeaderCase for backend settings.<br />Enable the EnvoyGateway runtimeFlag ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly<br />to opt in to the new behavior now. |
| `http10` | _[HTTP10Settings](#http10settings)_ |  false  |  | HTTP10 turns on support for HTTP/1.0 and HTTP/0.9 requests.<br />Note: this field currently forces explicit HTTP/1 for backend connections when other<br />backend-relevant HTTP/1 fields like EnableTrailers and PreserveHeaderCase are absent.<br />In a future release it will no longer force explicit HTTP/1 on backend connections.<br />Use BackendTrafficPolicy.http1: \{\} to force HTTP/1 on a backend cluster explicitly. |
| `disableSafeMaxConnectionDuration` | _boolean_ |  false  |  | DisableSafeMaxConnectionDuration controls the close behavior for HTTP/1 connections.<br />By default, connection closure is delayed until the next request arrives after maxConnectionDuration is exceeded.<br />It then adds a Connection: close header and gracefully closes the connection after the response completes.<br />When set to true (disabled), Envoy uses its default drain behavior, closing the connection shortly after maxConnectionDuration elapses.<br />Has no effect unless maxConnectionDuration is set. |
| `ignoredUpgradeTypes` | _[StringMatch](#stringmatch) array_ |  false  |  | IgnoredUpgradeTypes specifies a list of upgrade types for which<br />HTTP/1.1 Upgrade requests should be ignored by Envoy instead of being<br />rejected with a 403 response. When a client sends an HTTP/1.1 request<br />with Connection: Upgrade and an Upgrade header matching one of these<br />matchers, Envoy will strip the upgrade headers and process the request<br />as a normal HTTP/1.1 request.<br />Example: To ignore TLS upgrade requests (RFC 2817), use a Prefix match with value "TLS/". |


#### HTTP2KeepaliveSettings



HTTP2KeepaliveSettings configures HTTP/2 PING-based keepalive settings.

_Appears in:_
- [HTTP2Settings](#http2settings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `interval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | Interval specifies how often to send HTTP/2 PING frames to keep the connection alive. |
| `timeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | Timeout specifies how long to wait for a PING response before considering the connection dead. |
| `intervalJitter` | _integer_ |  false  |  | IntervalJitter specifies a random jitter percentage added to each interval.<br />Defaults to 15% if not specified. |
| `idleInterval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | IdleInterval specifies how long a connection must be idle before a PING is sent. |


#### HTTP2Settings



HTTP2Settings provides HTTP/2 configuration for listeners and backends.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `initialStreamWindowSize` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | InitialStreamWindowSize sets the initial window size for HTTP/2 streams.<br />If not set, the default value is 64 KiB(64*1024). |
| `initialConnectionWindowSize` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | InitialConnectionWindowSize sets the initial window size for HTTP/2 connections.<br />If not set, the default value is 1 MiB. |
| `maxConcurrentStreams` | _integer_ |  false  |  | MaxConcurrentStreams sets the maximum number of concurrent streams allowed per connection.<br />If not set, the default value is 100. |
| `onInvalidMessage` | _[InvalidMessageAction](#invalidmessageaction)_ |  false  |  | OnInvalidMessage determines if Envoy will terminate the connection or just the offending stream in the event of HTTP messaging error<br />It's recommended for L2 Envoy deployments to set this value to TerminateStream.<br />https://www.envoyproxy.io/docs/envoy/latest/configuration/best_practices/level_two<br />Default: TerminateConnection |
| `connectionKeepalive` | _[HTTP2KeepaliveSettings](#http2keepalivesettings)_ |  false  |  | ConnectionKeepalive configures HTTP/2 connection keepalive using PING frames. |


#### HTTP3Settings



HTTP3Settings provides HTTP/3 configuration on the listener.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `advertisedPort` | _[PortNumber](#portnumber)_ |  false  |  | AdvertisedPort specifies the port advertised to clients in the HTTP/3<br />`alt-svc` response header. It does not change the listener or Service port.<br />If unset, the Gateway listener port is advertised. |


#### HTTPActiveHealthChecker



HTTPActiveHealthChecker defines the settings of http health check.

_Appears in:_
- [ActiveHealthCheck](#activehealthcheck)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `hostname` | _string_ |  false  |  | Hostname defines the HTTP Host header used for active HTTP health checks.<br />Host selection uses this order: this field, the associated Backend endpoint<br />hostname if available, then the effective Route hostname. |
| `path` | _string_ |  true  |  | Path defines the HTTP path that will be requested during health checking. |
| `protocol` | _[HTTPHealthCheckProtocol](#httphealthcheckprotocol)_ |  false  | Auto | Protocol is the HTTP protocol that active health check requests are sent with.<br />Defaults to Auto, which uses the same protocol as regular requests to the backend:<br />  - HTTP2 for a backend configured for HTTP/2, through a `kubernetes.io/h2c`,<br />    `gateway.envoyproxy.io/h2c` or `grpc` appProtocol, or as the backend of a<br />    GRPCRoute.<br />  - The protocol negotiated through ALPN for a TLS backend that negotiates it,<br />    with HTTP1 as the fallback when nothing is negotiated.<br />  - HTTP1 otherwise.<br />Set HTTP1 or HTTP2 when the health check endpoint speaks a different protocol than<br />the application, for example a backend that serves HTTP/1.1 traffic but only<br />accepts HTTP/2 health checks. An explicit protocol is always used as is. |
| `method` | _string_ |  false  |  | Method defines the HTTP method used for health checking.<br />Defaults to GET |
| `expectedStatuses` | _[HTTPStatus](#httpstatus) array_ |  false  |  | ExpectedStatuses defines a list of HTTP response statuses considered healthy.<br />Defaults to 200 only |
| `retriableStatuses` | _[HTTPStatus](#httpstatus) array_ |  false  |  | RetriableStatuses defines a list of HTTP response statuses considered retriable.<br />Responses matching these statuses count towards the unhealthy threshold but<br />do not result in the host being considered immediately unhealthy.<br />The expected statuses take precedence for any range overlaps with this field. |
| `expectedResponse` | _[ActiveHealthCheckPayload](#activehealthcheckpayload)_ |  false  |  | ExpectedResponse defines a list of HTTP expected responses to match. |
| `requestBody` | _[ActiveHealthCheckPayload](#activehealthcheckpayload)_ |  false  |  | RequestBody defines the HTTP request body payload sent during health checking. |


#### HTTPClientTimeout





_Appears in:_
- [ClientTimeout](#clienttimeout)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `requestReceivedTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | RequestReceivedTimeout is the duration envoy waits for the complete request reception. This timer starts upon request<br />initiation and stops when either the last byte of the request is sent upstream or when the response begins. |
| `requestHeadersReceivedTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | RequestHeadersReceivedTimeout is the duration envoy waits for the request headers to arrive.<br />The timer is activated when the first byte of the headers is received,<br />and is disarmed when the last byte of the headers has been received.<br />If not specified or set to 0, this timeout is disabled. |
| `idleTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | IdleTimeout for an HTTP connection. Idle time is defined as a period in which there are no active requests in the connection.<br />Default: 1 hour. |
| `streamIdleTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  |  The stream idle timeout defines the amount of time a stream can exist without any upstream or downstream activity.<br /> Default: 5 minutes. |


#### HTTPCookieMatch



HTTPCookieMatch defines how to match a single cookie.

_Appears in:_
- [HTTPRouteMatchFilter](#httproutematchfilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[CookieMatchType](#cookiematchtype)_ |  false  | Exact | Type specifies how to match against the value of the cookie. |
| `name` | _string_ |  true  |  | Name is the cookie name to evaluate. |
| `value` | _string_ |  true  |  | Value is the cookie value to be matched. |


#### HTTPCredentialInjectionFilter



HTTPCredentialInjectionFilter defines the configuration to inject credentials into the request.
This is useful when the backend service requires credentials in the request, and the original
request does not contain them. The filter can inject credentials into the request before forwarding
it to the backend service.

_Appears in:_
- [HTTPRouteFilterSpec](#httproutefilterspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `header` | _string_ |  false  |  | Header is the name of the header where the credentials are injected.<br />If not specified, the credentials are injected into the Authorization header. |
| `overwrite` | _boolean_ |  false  |  | Whether to overwrite the value or not if the injected headers already exist.<br />If not specified, the default value is false. |
| `credential` | _[InjectedCredential](#injectedcredential)_ |  true  |  | Credential is the credential to be injected. |


#### HTTPDirectResponseFilter



HTTPDirectResponseFilter defines the configuration to return a fixed response.

_Appears in:_
- [HTTPRouteFilterSpec](#httproutefilterspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `contentType` | _string_ |  false  |  | Content Type of the direct response. This will be set in the Content-Type header. |
| `body` | _[CustomResponseBody](#customresponsebody)_ |  false  |  | Body of the direct response.<br />Supports Envoy command operators for dynamic content (see https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators). |
| `statusCode` | _integer_ |  false  |  | Status Code of the HTTP response<br />If unset, defaults to 200.<br />Note: when this filter is referenced from a GRPCRoute, a 2xx status code<br />(including the default 200) is rejected; a non-2xx status code must be set. |
| `header` | _[HTTPHeaderFilter](#httpheaderfilter)_ |  false  |  | Header defines the headers of the direct response. |


#### HTTPExtAuthService



HTTPExtAuthService defines the HTTP External Authorization service

_Appears in:_
- [ExtAuth](#extauth)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `path` | _string_ |  false  |  | Path is the path of the HTTP External Authorization service.<br />If path is specified, the authorization request will be sent to that path,<br />or else the authorization request will use the path of the original request.<br />Please note that the original request path will be appended to the path specified here.<br />For example, if the original request path is "/hello", and the path specified here is "/auth",<br />then the path of the authorization request will be "/auth/hello". If the path is not specified,<br />the path of the authorization request will be "/hello".<br />Only one of Path or PathOverride can be set. |
| `pathOverride` | _string_ |  false  |  | PathOverride replaces the original request path in the authorization request.<br />If set, the path will be overridden to this value during authorization.<br />For example, if the original request path is "/hello", and PathOverride is set to "/auth",<br />then the path of the authorization request will be "/auth".<br />Only one of Path or PathOverride can be set. |
| `headersToBackend` | _string array_ |  false  |  | HeadersToBackend are the authorization response headers that will be added<br />to the original client request before sending it to the backend server.<br />Note that coexisting headers will be overridden.<br />If not specified, no authorization response headers will be added to the<br />original client request. |


#### HTTPHeaderFilter



HTTPHeaderFilter defines a filter that modifies the headers of an HTTP
request or response.

The Set, Add, AddIfAbsent, Remove and RemoveOnMatch fields permit only one
action for a given header name. Specifying multiple actions of the same or
different type for any one header name via those fields is invalid, and
configuration to set or add multiple values for a header must use RFC 7230
header value formatting, separating each value with a comma.

The Mutations field has no such restriction. It is an ordered list, so the
same header name may appear in any number of operations and each one is
applied in turn.

_Appears in:_
- [HeaderSettings](#headersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `mutations` | _[HTTPHeaderMutation](#httpheadermutation) array_ |  false  |  | Mutations is an ordered list of header operations that are applied in<br />exactly the order specified. Use this field when the sequence of<br />operations matters, for example setting a header and then appending to<br />it, or removing a header and then re-adding it.<br />Mutations are always applied FIRST, in list order. The Set, Add,<br />AddIfAbsent, Remove and RemoveOnMatch fields below are then applied after<br />the mutations, preserving their existing ordering (Add, then Set, then<br />AddIfAbsent, then Remove, then RemoveOnMatch). |
| `set` | _[HTTPHeader](#httpheader) array_ |  false  |  | Set overwrites the request with the given header (name, value)<br />before the action.<br />Input:<br />  GET /foo HTTP/1.1<br />  my-header: foo<br />Config:<br />  set:<br />  - name: "my-header"<br />    value: "bar"<br />Output:<br />  GET /foo HTTP/1.1<br />  my-header: bar |
| `add` | _[HTTPHeader](#httpheader) array_ |  false  |  | Add adds the given header(s) (name, value) to the request<br />before the action. It appends to any existing values associated<br />with the header name.<br />Input:<br />  GET /foo HTTP/1.1<br />  my-header: foo<br />Config:<br />  add:<br />  - name: "my-header"<br />    value: "bar,baz"<br />Output:<br />  GET /foo HTTP/1.1<br />  my-header: foo,bar,baz |
| `addIfAbsent` | _[HTTPHeader](#httpheader) array_ |  false  |  | AddIfAbsent adds the given header(s) (name, value) to the request/response<br />only if the header does not already exist. Unlike Add which appends to<br />existing values, this is a no-op if the header is already present.<br />Input:<br />  GET /foo HTTP/1.1<br />  my-header: foo<br />Config:<br />  addIfAbsent:<br />  - name: "my-header"<br />    value: "bar"<br />Output:<br />  GET /foo HTTP/1.1<br />  my-header: foo |
| `remove` | _string array_ |  false  |  | Remove the given header(s) from the HTTP request before the action. The<br />value of Remove is a list of HTTP header names. Note that the header<br />names are case-insensitive (see<br />https://datatracker.ietf.org/doc/html/rfc2616#section-4.2).<br />Input:<br />  GET /foo HTTP/1.1<br />  my-header1: foo<br />  my-header2: bar<br />  my-header3: baz<br />Config:<br />  remove: ["my-header1", "my-header3"]<br />Output:<br />  GET /foo HTTP/1.1<br />  my-header2: bar |
| `removeOnMatch` | _[StringMatch](#stringmatch) array_ |  false  |  | RemoveOnMatch removes headers whose names match the specified string matchers.<br />Matching is performed on the header name (case-insensitive). |


#### HTTPHeaderMutation



HTTPHeaderMutation defines a single header mutation operation.

_Appears in:_
- [HTTPHeaderFilter](#httpheaderfilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `write` | _[HTTPHeaderWrite](#httpheaderwrite)_ |  false  |  | Write adds or modifies a header using the specified action. |
| `remove` | _string_ |  false  |  | Remove removes the named header if it exists. Header names are<br />case-insensitive. |
| `removeOnMatch` | _[StringMatch](#stringmatch)_ |  false  |  | RemoveOnMatch removes every header whose name matches the specified string<br />matcher. Matching is performed on the header name (case-insensitive). |


#### HTTPHeaderWrite



HTTPHeaderWrite defines a header to write and how it should be applied when a
header with the same name already exists. It mirrors Envoy's
core.v3.HeaderValueOption.

_Appears in:_
- [HTTPHeaderMutation](#httpheadermutation)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `header` | _[HTTPHeader](#httpheader)_ |  true  |  | Header is the header name and value to write. The value may contain<br />Envoy substitution format operators such as "%REQ(x-foo)%", which are<br />evaluated per request.<br />See https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators |
| `action` | _[HeaderWriteAction](#headerwriteaction)_ |  false  | Add | Action controls how the header value is written when a header with the<br />same name already exists. Defaults to Add. |
| `keepEmptyValue` | _boolean_ |  false  |  | KeepEmptyValue controls whether the header is still written when its<br />value is empty. This matters for values produced by substitution<br />formatters, e.g. "%REQ(x-foo)%", which may resolve to an empty string at<br />request time. Envoy drops such headers by default; set this to true to<br />keep them with an empty value.<br />When unset, it defaults to true only if the configured value itself is<br />the empty string, so a literal empty header is always written. |


#### HTTPHealthCheckProtocol

_Underlying type:_ _string_

HTTPHealthCheckProtocol specifies the HTTP protocol used to send active HTTP
health check requests to the backend.

_Appears in:_
- [HTTPActiveHealthChecker](#httpactivehealthchecker)

| Value | Description |
| ----- | ----------- |
| `Auto` | HTTPHealthCheckProtocolAuto derives the health check protocol from the effective<br />upstream protocol of the backend.<br /> | 
| `HTTP1` | HTTPHealthCheckProtocolHTTP1 sends health check requests using HTTP/1.1.<br /> | 
| `HTTP2` | HTTPHealthCheckProtocolHTTP2 sends health check requests using HTTP/2.<br /> | 


#### HTTPHostnameModifier





_Appears in:_
- [HTTPURLRewriteFilter](#httpurlrewritefilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[HTTPHostnameModifierType](#httphostnamemodifiertype)_ |  true  |  |  |
| `header` | _string_ |  false  |  | Header is the name of the header whose value would be used to rewrite the Host header |
| `pathRegex` | _[HostnamePathRegexRewrite](#hostnamepathregexrewrite)_ |  false  |  | PathRegex defines a regex match and substitution applied to the request path to compute<br />the rewritten Host header.<br />For example, with:<br />pathRegex:<br />  pattern: "^/tenant/([a-z0-9-]+)/.*"<br />  substitution: "\\1.example.internal"<br />a request to "http://foo.bar.com/tenant/tenant1/api/v1" has its upstream Host header rewritten<br />to "tenant1.example.internal" (the request path "/tenant/tenant1/api/v1" is preserved). |


#### HTTPHostnameModifierType

_Underlying type:_ _string_

HTTPPathModifierType defines the type of Hostname rewrite.

_Appears in:_
- [HTTPHostnameModifier](#httphostnamemodifier)

| Value | Description |
| ----- | ----------- |
| `Header` | HeaderHTTPHostnameModifier indicates that the Host header value would be replaced with the value of the header specified in header.<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-host-rewrite-header<br /> | 
| `Backend` | BackendHTTPHostnameModifier indicates that the Host header value would be replaced by the DNS name of the backend if it exists.<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-auto-host-rewrite<br /> | 
| `PathRegex` | PathRegexHTTPHostnameModifier indicates that the Host header value would be rewritten by applying a regex<br />match and substitution to the request path.<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-host-rewrite-path-regex<br /> | 


#### HTTPPathModifier





_Appears in:_
- [HTTPRedirectFilter](#httpredirectfilter)
- [HTTPURLRewriteFilter](#httpurlrewritefilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[HTTPPathModifierType](#httppathmodifiertype)_ |  true  |  |  |
| `replaceRegexMatch` | _[ReplaceRegexMatch](#replaceregexmatch)_ |  false  |  | ReplaceRegexMatch defines a path regex rewrite. The path portions matched by the regex pattern are replaced by the defined substitution.<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-field-config-route-v3-routeaction-regex-rewrite<br />Some examples:<br />(1) replaceRegexMatch:<br />      pattern: ^/service/([^/]+)(/.*)$<br />      substitution: \2/instance/\1<br />    Would transform /service/foo/v1/api into /v1/api/instance/foo.<br />(2) replaceRegexMatch:<br />      pattern: one<br />      substitution: two<br />    Would transform /xxx/one/yyy/one/zzz into /xxx/two/yyy/two/zzz.<br />(3) replaceRegexMatch:<br />      pattern: ^(.*?)one(.*)$<br />      substitution: \1two\2<br />    Would transform /xxx/one/yyy/one/zzz into /xxx/two/yyy/one/zzz.<br />(3) replaceRegexMatch:<br />      pattern: (?i)/xxx/<br />      substitution: /yyy/<br />    Would transform path /aaa/XxX/bbb into /aaa/yyy/bbb (case-insensitive). |


#### HTTPPathModifierType

_Underlying type:_ _string_

HTTPPathModifierType defines the type of path redirect or rewrite.

_Appears in:_
- [HTTPPathModifier](#httppathmodifier)

| Value | Description |
| ----- | ----------- |
| `ReplaceRegexMatch` | RegexHTTPPathModifier This type of modifier indicates that the portions of the path that match the specified<br /> regex would be substituted with the specified substitution value<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/type/matcher/v3/regex.proto#type-matcher-v3-regexmatchandsubstitute<br /> | 


#### HTTPRedirectFilter



HTTPRedirectFilter defines a redirect with a regex path transformation.

_Appears in:_
- [HTTPRouteFilterSpec](#httproutefilterspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _[HTTPPathModifier](#httppathmodifier)_ |  true  |  | Path transforms the path in the redirect Location header using RE2 matching<br />and substitution. The query string is preserved. Capture groups use backslash<br />references such as \1, not $1. All matching portions are replaced.<br />If the pattern does not match, the path is unchanged but the redirect still<br />occurs. Constrain the HTTPRoute matches to avoid redirecting to the same URL.<br />An optional native RequestRedirect can override the scheme, hostname, port<br />and status code.<br />Substitution must be non-empty and must not contain NUL, CR, LF, '?' or '#'. |


#### HTTPRequestMirrorFilter



HTTPRequestMirrorFilter defines configuration for request mirroring modifiers.

_Appears in:_
- [HTTPRouteFilterSpec](#httproutefilterspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `hostname` | _[RequestMirrorHostnameModifier](#requestmirrorhostnamemodifier)_ |  false  |  | Hostname defines the configuration to rewrite the Host header for mirrored requests. |


#### HTTPRouteFilter



HTTPRouteFilter is a custom Envoy Gateway HTTPRouteFilter which provides extended
traffic processing options such as path regex rewrite, direct response and more.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`HTTPRouteFilter`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  true  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[HTTPRouteFilterSpec](#httproutefilterspec)_ |  true  |  | Spec defines the desired state of HTTPRouteFilter. |


#### HTTPRouteFilterSpec



HTTPRouteFilterSpec defines the desired state of HTTPRouteFilter.

_Appears in:_
- [HTTPRouteFilter](#httproutefilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `urlRewrite` | _[HTTPURLRewriteFilter](#httpurlrewritefilter)_ |  false  |  |  |
| `redirect` | _[HTTPRedirectFilter](#httpredirectfilter)_ |  false  |  | Redirect returns a redirect response with a regex path transformation.<br />Without a Gateway API RequestRedirect filter, the status code defaults to 302<br />and the request scheme, hostname and port are preserved. An optional<br />RequestRedirect filter on the same HTTPRoute rule can override the scheme,<br />hostname, port and status code, but must not specify path. Filter order does<br />not affect the resulting redirect.<br />Only one redirect extension is allowed per rule.<br />Redirect cannot be combined with URL rewriting or direct responses, and is<br />not supported on GRPCRoutes or backendRefs. |
| `directResponse` | _[HTTPDirectResponseFilter](#httpdirectresponsefilter)_ |  false  |  | DirectResponse returns a fixed response for matching requests.<br />When this filter is referenced from a GRPCRoute, only a non-2xx status code<br />is supported. gRPC signals success with a grpc-status trailer and a response<br />message, which a direct response cannot produce, so a 2xx status code (which<br />maps to the gRPC OK status) yields an invalid response for gRPC clients. Use a<br />non-2xx status code to deny or block gRPC requests (e.g. 403 maps to<br />PERMISSION_DENIED, 404 to UNIMPLEMENTED, 429/503 to UNAVAILABLE). |
| `credentialInjection` | _[HTTPCredentialInjectionFilter](#httpcredentialinjectionfilter)_ |  false  |  |  |
| `requestMirror` | _[HTTPRequestMirrorFilter](#httprequestmirrorfilter)_ |  false  |  | RequestMirror defines configuration for request mirroring modifiers.<br />This configuration works together with the Gateway API RequestMirror filter<br />on the attached HTTPRoute rule. |
| `grpcJSONTranscoder` | _[GRPCJSONTranscoder](#grpcjsontranscoder)_ |  false  |  | GRPCJSONTranscoder converts a JSON/HTTP request to a gRPC request, and the gRPC<br />response back to JSON.<br />It can only be used in the rule filters of an HTTPRoute. It is not supported in a<br />GRPCRoute or in the filters of a backendRef. |
| `matches` | _[HTTPRouteMatchFilter](#httproutematchfilter) array_ |  false  |  | Matches defines additional matching criteria for the HTTPRoute rule.<br />As with HTTPRouteRule.Matches, the rule is matched if any one match applies.<br />When both HTTPRouteRule.Matches and HTTPRouteFilter.Matches are set, the<br />effective matching is the logical AND of the two sets. |
| `backendPriority` | _integer_ |  false  |  | BackendPriority sets the Envoy locality priority of the endpoints belonging to the<br />backendRef this filter is attached to, enabling priority-based failover between the<br />backendRefs of a single route rule. 0 is the highest priority.<br />Envoy sends traffic to the lowest priority value that has enough healthy endpoints,<br />and only spills over to the next value as that health degrades. It is highly<br />recommended to configure active or passive health checks so that failover can be<br />detected when the higher priority backends become unhealthy.<br />This overrides the priority derived from the referenced Backend's fallback field.<br />For additional details, see<br />https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/load_balancing/priority<br />This filter is only valid when referenced from a backendRef's filters. Referencing it<br />from a route rule's filters is rejected: a rule-level filter applies uniformly to every<br />backendRef of the rule, and a uniform priority carries no failover meaning. |


#### HTTPRouteMatchFilter



HTTPRouteMatchFilter defines additional matching criteria for the HTTPRoute rule.
At least one matcher must be specified.

_Appears in:_
- [HTTPRouteFilterSpec](#httproutefilterspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `cookies` | _[HTTPCookieMatch](#httpcookiematch) array_ |  true  |  | Cookies is a list of cookie matchers evaluated against the HTTP request.<br />All specified matchers must match. |


#### HTTPStatus

_Underlying type:_ _integer_

HTTPStatus defines the http status code.

_Appears in:_
- [HTTPActiveHealthChecker](#httpactivehealthchecker)
- [HTTPSuccessCriteria](#httpsuccesscriteria)
- [RetryOn](#retryon)



#### HTTPSuccessCriteria



HTTPSuccessCriteria defines success criteria for HTTP requests.

_Appears in:_
- [AdmissionControlSuccessCriteria](#admissioncontrolsuccesscriteria)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `statusCodes` | _[HTTPStatus](#httpstatus) array_ |  false  |  | StatusCodes defines HTTP status codes that are considered successful. |


#### HTTPTimeout





_Appears in:_
- [Timeout](#timeout)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `connectionIdleTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | The idle timeout for an HTTP connection. Idle time is defined as a period in which there are no active requests in the connection.<br />Default: 1 hour. |
| `maxConnectionDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | The maximum duration of an HTTP connection.<br />Default: unlimited. |
| `requestTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | RequestTimeout is the time until which entire response is received from the upstream. |
| `maxStreamDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxStreamDuration is the maximum duration for a stream to complete. This timeout measures the time<br />from when the request is sent until the response stream is fully consumed and does not apply to<br />non-streaming requests.<br />When set to "0s", no max duration is applied and streams can run indefinitely. |
| `streamIdleTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  |  The stream idle timeout defines the amount of time a stream can exist without any upstream or downstream activity.<br /> If not specified, StreamIdleTimeout is inherited from the listener-level setting, which can be configured via ClientTrafficPolicy. |


#### HTTPURLRewriteFilter



HTTPURLRewriteFilter define rewrites of HTTP URL components such as path and host

_Appears in:_
- [HTTPRouteFilterSpec](#httproutefilterspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `hostname` | _[HTTPHostnameModifier](#httphostnamemodifier)_ |  false  |  | Hostname is the value to be used to replace the Host header value during<br />forwarding. |
| `path` | _[HTTPPathModifier](#httppathmodifier)_ |  false  |  | Path defines a path rewrite. |
| `appendXForwardedHost` | _boolean_ |  false  |  | AppendXForwardedHost controls whether the original Host header value is<br />appended to the X-Forwarded-Host header when hostname rewriting is configured.<br />Defaults to true for backward compatibility. |


#### HTTPWasmCodeSource



HTTPWasmCodeSource defines the HTTP URL containing the Wasm code.

_Appears in:_
- [WasmCodeSource](#wasmcodesource)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `url` | _string_ |  true  |  | URL is the URL containing the Wasm code. |
| `sha256` | _string_ |  false  |  | SHA256 checksum that will be used to verify the Wasm code.<br />If not specified, Envoy Gateway will not verify the downloaded Wasm code. |
| `tls` | _[WasmCodeSourceTLSConfig](#wasmcodesourcetlsconfig)_ |  false  |  | TLS configuration when connecting to the Wasm code source.<br />If unset, system trust store is used for HTTPS url. |


#### Header



Header defines the header hashing configuration for consistent hash based
load balancing.

_Appears in:_
- [ConsistentHash](#consistenthash)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name of the header to hash. |


#### HeaderMatch



HeaderMatch defines the match attributes within the HTTP Headers of the request.

_Appears in:_
- [RateLimitSelectCondition](#ratelimitselectcondition)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[HeaderMatchType](#headermatchtype)_ |  false  | Exact | Type specifies how to match against the value of the header. |
| `name` | _string_ |  true  |  | Name of the HTTP header.<br />The header name is case-insensitive unless PreserveHeaderCase is set to true.<br />For example, "Foo" and "foo" are considered the same header. |
| `value` | _string_ |  false  |  | Value within the HTTP header.<br />Do not set this field when Type="Distinct", implying matching on any/all unique<br />values within the header. |
| `invert` | _boolean_ |  false  | false | Invert specifies whether the value match result will be inverted.<br />Do not set this field when Type="Distinct", implying matching on any/all unique<br />values within the header. |


#### HeaderMatchType

_Underlying type:_ _string_

HeaderMatchType specifies the semantics of how HTTP header values should be compared.
Valid HeaderMatchType values are "Exact", "RegularExpression", and "Distinct".

_Appears in:_
- [HeaderMatch](#headermatch)

| Value | Description |
| ----- | ----------- |
| `Exact` | HeaderMatchExact matches the exact value of the Value field against the value of<br />the specified HTTP Header.<br /> | 
| `RegularExpression` | HeaderMatchRegularExpression matches a regular expression against the value of the<br />specified HTTP Header. The regex string must adhere to the syntax documented in<br />https://github.com/google/re2/wiki/Syntax.<br /> | 
| `Distinct` | HeaderMatchDistinct matches any and all possible unique values encountered in the<br />specified HTTP Header. Note that each unique value will receive its own rate limit<br />bucket.<br /> | 


#### HeaderSettings



HeaderSettings provides configuration options for headers on the listener.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enableEnvoyHeaders` | _boolean_ |  false  |  | EnableEnvoyHeaders configures Envoy Proxy to add the "X-Envoy-" headers to requests<br />and responses. |
| `disableRateLimitHeaders` | _boolean_ |  false  |  | DisableRateLimitHeaders configures Envoy Proxy to omit the "X-RateLimit-" response headers<br />when rate limiting is enabled. |
| `disableRetryAfterHeader` | _boolean_ |  false  |  | DisableRetryAfterHeader configures Envoy Proxy to omit the "Retry-After" response header<br />on rate-limited 429 responses. |
| `xForwardedClientCert` | _[XForwardedClientCert](#xforwardedclientcert)_ |  false  |  | XForwardedClientCert configures how Envoy Proxy handle the x-forwarded-client-cert (XFCC) HTTP header.<br />x-forwarded-client-cert (XFCC) is an HTTP header used to forward the certificate<br />information of part or all of the clients or proxies that a request has flowed through,<br />on its way from the client to the server.<br />Envoy proxy may choose to sanitize/append/forward the XFCC header before proxying the request.<br />If not set, the default behavior is sanitizing the XFCC header. |
| `withUnderscoresAction` | _[WithUnderscoresAction](#withunderscoresaction)_ |  false  |  | WithUnderscoresAction configures the action to take when an HTTP header with underscores<br />is encountered. The default action is to reject the request. |
| `preserveXRequestID` | _boolean_ |  false  |  | PreserveXRequestID configures Envoy to keep the X-Request-ID header if passed for a request that is edge<br />(Edge request is the request from external clients to front Envoy) and not reset it, which is the current Envoy behaviour.<br />Defaults to false and cannot be combined with RequestID.<br />Deprecated: use RequestID=PreserveOrGenerate instead. This field will be removed in v1.11. |
| `requestID` | _[RequestIDAction](#requestidaction)_ |  false  |  | RequestID configures Envoy's behavior for handling the `X-Request-ID` header.<br />When omitted default behavior is `Generate` which builds the `X-Request-ID` for every request<br /> and ignores pre-existing values from the edge.<br />(An "edge request" refers to a request from an external client to the Envoy entrypoint.) |
| `earlyRequestHeaders` | _[HTTPHeaderFilter](#httpheaderfilter)_ |  false  |  | EarlyRequestHeaders defines settings for early request header modification, before envoy performs<br />routing, tracing and built-in header manipulation. |
| `lateResponseHeaders` | _[HTTPHeaderFilter](#httpheaderfilter)_ |  false  |  | LateResponseHeaders defines settings for global response header modification. |
| `host` | _[HostSettings](#hostsettings)_ |  false  |  | Host enables managing how the Host/Authority header set by clients can be normalized. |
| `maxRequestHeaderLimit` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | MaxRequestHeaderLimit provides configuration for the maximum size of the<br />request headers allowed for incoming connections, mapping to the Envoy<br />`max_request_headers_kb` HTTP connection manager setting. Requests whose<br />headers exceed this limit receive a 431 (Request Header Fields Too Large)<br />response. The value is rounded up to the nearest KiB, must be at least 1Ki,<br />and cannot exceed 8192Ki (the maximum Envoy supports).<br />For example, 60Ki, 96Ki, 128Ki etc.<br />Note that when the suffix is not provided, the value is interpreted as bytes.<br />Default: 60Ki bytes. |


#### HeaderWriteAction

_Underlying type:_ _string_

HeaderWriteAction controls how a header value is written when a header with
the same name already exists. The names match the Add, Set and AddIfAbsent
fields of HTTPHeaderFilter.

_Appears in:_
- [HTTPHeaderWrite](#httpheaderwrite)

| Value | Description |
| ----- | ----------- |
| `Add` | HeaderWriteAdd appends the value if the header exists, or adds the<br />header otherwise. (Envoy: APPEND_IF_EXISTS_OR_ADD)<br /> | 
| `Set` | HeaderWriteSet overwrites the value if the header exists, or adds<br />the header otherwise. (Envoy: OVERWRITE_IF_EXISTS_OR_ADD)<br /> | 
| `AddIfAbsent` | HeaderWriteAddIfAbsent adds the header only if it is not already present.<br />(Envoy: ADD_IF_ABSENT)<br /> | 
| `SetIfExists` | HeaderWriteSetIfExists overwrites the value only if the header is<br />already present, and does nothing otherwise. (Envoy: OVERWRITE_IF_EXISTS)<br /> | 


#### HealthCheck



HealthCheck configuration to decide which endpoints
are healthy and can be used for routing.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `active` | _[ActiveHealthCheck](#activehealthcheck)_ |  false  |  | Active health check configuration |
| `passive` | _[PassiveHealthCheck](#passivehealthcheck)_ |  false  |  | Passive passive check configuration |
| `panicThreshold` | _integer_ |  false  |  | When number of unhealthy endpoints for a backend reaches this threshold<br />Envoy will disregard health status and balance across all endpoints.<br />It's designed to prevent a situation in which host failures cascade throughout the cluster<br />as load increases. If not set, the default value is 50%. To disable panic mode, set value to `0`. |


#### HealthCheckOverrides



HealthCheckOverrides allows overriding default health check behavior for specific use cases.

_Appears in:_
- [ActiveHealthCheck](#activehealthcheck)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `port` | _integer_ |  false  |  | Port overrides the health check port.<br />If not set, the endpoint's serving port is used for health checks.<br />This is useful when health checks are served on a different port than<br />the main service port (e.g., port 443 for service, port 9090 for health checks). |


#### HealthCheckSettings



HealthCheckSettings provides HealthCheck configuration on the HTTP/HTTPS listener.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _string_ |  true  |  | Path specifies the HTTP path to match on for health check requests. |


#### HostSettings



HostSettings provides settings that manage how the incoming Host/Authority header
set by clients is normalized.

_Appears in:_
- [HeaderSettings](#headersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `stripTrailingHostDot` | _boolean_ |  false  |  | StripTrailingHostDot determines if the trailing dot of the host should be removed<br />from the Host/Authority header before any processing of the request.<br />This affects the upstream host header as well. Without this option, incoming requests<br />with host "example.com." will not match routes with domains set to "example.com".<br />When the host includes a port (for example "example.com.:443"), only the trailing dot<br />from the host section is stripped, leaving the port as-is ("example.com:443").<br />Defaults to false. |


#### HostnamePathRegexRewrite



HostnamePathRegexRewrite defines a hostname rewrite computed from the request path using regex.

_Appears in:_
- [HTTPHostnameModifier](#httphostnamemodifier)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `pattern` | _string_ |  true  |  | Pattern matches a regular expression against the value of the HTTP Path. The regex string must<br />adhere to the syntax documented in https://github.com/google/re2/wiki/Syntax. |
| `substitution` | _string_ |  true  |  | Substitution is an expression that replaces the matched portion. The expression may include numbered<br />capture groups that adhere to syntax documented in https://github.com/google/re2/wiki/Syntax.<br />The resulting value is used as the upstream Host header and should be constrained to a valid<br />DNS hostname by using explicit regex capture groups in Pattern.<br />The NUL, CR, and LF characters are not allowed: they are invalid in an HTTP header value and are<br />rejected by the Envoy proto (well_known_regex HTTP_HEADER_VALUE), which would otherwise cause the<br />generated configuration to be rejected by the data plane. |


#### IPEndpoint



IPEndpoint describes TCP/UDP socket address, corresponding to Envoy's Socket Address
https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/address.proto#config-core-v3-socketaddress

_Appears in:_
- [BackendEndpoint](#backendendpoint)
- [ExtensionService](#extensionservice)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `address` | _string_ |  true  |  | Address defines the IP address of the backend endpoint.<br />Supports both IPv4 and IPv6 addresses. |
| `port` | _integer_ |  true  |  | Port defines the port of the backend endpoint. |


#### IPFamily

_Underlying type:_ _string_

IPFamily defines the IP family to use for the Envoy proxy.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Value | Description |
| ----- | ----------- |
| `IPv4` | IPv4 defines the IPv4 family.<br /> | 
| `IPv6` | IPv6 defines the IPv6 family.<br /> | 
| `DualStack` | DualStack defines the dual-stack family.<br />When set to DualStack, Envoy proxy will listen on both IPv4 and IPv6 addresses<br />for incoming client traffic, enabling support for both IP protocol versions.<br /> | 
| `PreferDualStack` | PreferDualStack defines the dual-stack family, degrading to the single family<br />the cluster provides instead of failing when the cluster is not dual-stack.<br /> | 


#### ImagePullPolicy

_Underlying type:_ _string_

ImagePullPolicy defines the policy to use when pulling an OIC image.

_Appears in:_
- [WasmCodeSource](#wasmcodesource)

| Value | Description |
| ----- | ----------- |
| `IfNotPresent` | ImagePullPolicyIfNotPresent will only pull the image if it does not already exist in the EG cache.<br /> | 
| `Always` | ImagePullPolicyAlways will pull the image when the EnvoyExtension resource version changes.<br />Note: EG does not update the Wasm module every time an Envoy proxy requests the Wasm module.<br /> | 


#### ImageWasmCodeSource



ImageWasmCodeSource defines the OCI image containing the Wasm code.

_Appears in:_
- [WasmCodeSource](#wasmcodesource)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `url` | _string_ |  true  |  | URL is the URL of the OCI image.<br />URL can be in the format of `registry/image:tag` or `registry/image@sha256:digest`. |
| `sha256` | _string_ |  false  |  | SHA256 checksum that will be used to verify the OCI image.<br />It must match the digest of the OCI image.<br />If not specified, Envoy Gateway will not verify the downloaded OCI image. |
| `pullSecretRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  false  |  | PullSecretRef is a reference to the secret containing the credentials to pull the image. |
| `tls` | _[WasmCodeSourceTLSConfig](#wasmcodesourcetlsconfig)_ |  false  |  | TLS configuration when connecting to the Wasm code source.<br />If unset, system trust store is used. |


#### InfrastructureProviderType

_Underlying type:_ _string_

InfrastructureProviderType defines the types of custom infrastructure providers supported by Envoy Gateway.

_Appears in:_
- [EnvoyGatewayInfrastructureProvider](#envoygatewayinfrastructureprovider)

| Value | Description |
| ----- | ----------- |
| `Host` | InfrastructureProviderTypeHost defines the "Host" provider.<br /> | 
| `Remote` | InfrastructureProviderTypeRemote defines the "Remote" provider.<br /> | 


#### InjectedCredential



InjectedCredential defines the credential to be injected.

_Appears in:_
- [HTTPCredentialInjectionFilter](#httpcredentialinjectionfilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `valueRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  true  |  | ValueRef is a reference to the secret containing the credentials to be injected.<br />This is an Opaque secret. The credential should be stored in the key<br />"credential", and the value should be the credential to be injected.<br />For example, for basic authentication, the value should be "Basic <base64 encoded username:password>".<br />for bearer token, the value should be "Bearer <token>". |


#### InvalidMessageAction

_Underlying type:_ _string_



_Appears in:_
- [HTTP2Settings](#http2settings)

| Value | Description |
| ----- | ----------- |
| `TerminateConnection` |  | 
| `TerminateStream` |  | 


#### JSONPatchOperation



JSONPatchOperation defines the JSON Patch Operation as defined in
https://datatracker.ietf.org/doc/html/rfc6902

_Appears in:_
- [EnvoyJSONPatchConfig](#envoyjsonpatchconfig)
- [ProxyBootstrap](#proxybootstrap)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `op` | _[JSONPatchOperationType](#jsonpatchoperationtype)_ |  true  |  | Op is the type of operation to perform |
| `path` | _string_ |  false  |  | Path is a JSONPointer expression. Refer to https://datatracker.ietf.org/doc/html/rfc6901 for more details.<br />It specifies the location of the target document/field where the operation will be performed |
| `jsonPath` | _string_ |  false  |  | JSONPath is a JSONPath expression. Refer to https://datatracker.ietf.org/doc/rfc9535/ for more details.<br />It produces one or more JSONPointer expressions based on the given JSON document.<br />If no JSONPointer is found, it will result in an error.<br />If the 'Path' property is also set, it will be appended to the resulting JSONPointer expressions from the JSONPath evaluation.<br />This is useful when creating a property that does not yet exist in the JSON document.<br />The final JSONPointer expressions specifies the locations in the target document/field where the operation will be applied. |
| `from` | _string_ |  false  |  | From is the source location of the value to be copied or moved. Only valid<br />for move or copy operations<br />Refer to https://datatracker.ietf.org/doc/html/rfc6901 for more details. |
| `value` | _[JSON](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#json-v1-apiextensions-k8s-io)_ |  false  |  | Value is the new value of the path location. The value is only used by<br />the `add` and `replace` operations. |


#### JSONPatchOperationType

_Underlying type:_ _string_

JSONPatchOperationType specifies the JSON Patch operations that can be performed.

_Appears in:_
- [JSONPatchOperation](#jsonpatchoperation)



#### JSONPrintOptions



JSONPrintOptions defines how the gRPC response is printed as JSON.

_Appears in:_
- [GRPCJSONTranscoder](#grpcjsontranscoder)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `addWhitespace` | _boolean_ |  false  |  | AddWhitespace adds spaces, line breaks and indentation to the JSON output. |
| `alwaysPrintPrimitiveFields` | _boolean_ |  false  |  | AlwaysPrintPrimitiveFields prints the primitive fields even when they have<br />default values. |
| `preserveProtoFieldNames` | _boolean_ |  false  |  | PreserveProtoFieldNames uses the field names in the proto file instead of<br />lowerCamelCase names. |
| `alwaysPrintEnumsAsInts` | _boolean_ |  false  |  | AlwaysPrintEnumsAsInts prints enums as integers instead of names. |
| `streamFormat` | _[JSONStreamFormat](#jsonstreamformat)_ |  false  |  | StreamFormat defines how the messages of a streaming response are printed.<br />Defaults to Array. |


#### JSONStreamFormat

_Underlying type:_ _string_

JSONStreamFormat defines how the messages of a streaming response are printed.

_Appears in:_
- [JSONPrintOptions](#jsonprintoptions)

| Value | Description |
| ----- | ----------- |
| `Array` | Print the messages as a JSON array, which the client can only parse when the<br />stream ends.<br /> | 
| `NewlineDelimited` | Print one JSON message per line.<br /> | 
| `SSE` | Print the messages as Server-Sent Events, each framed as `data: <message>`.<br /> | 


#### JWT



JWT defines the configuration for JSON Web Token (JWT) authentication.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `optional` | _boolean_ |  false  |  | Optional determines whether a missing JWT is acceptable, defaulting to false if not specified.<br />Note: Even if optional is set to true, JWT authentication will still fail if an invalid JWT<br />is presented. See FailOpen if this is necessary for your use case. |
| `failOpen` | _boolean_ |  false  |  | FailOpen lets a request pass JWT authentication even when its JWT is<br />missing or invalid, rather than being rejected. This helps when a header<br />that clients use to carry a JWT may also legitimately hold a non-JWT value<br />that the backend relies on.<br />A valid JWT is still verified and its claims forwarded as usual; only the<br />rejection of requests with a missing or invalid JWT is relaxed. Because this<br />does not enforce authentication on its own, pair it with an Authorization<br />policy when access needs to be restricted.<br />This is broader than Optional (which tolerates a missing JWT but still<br />rejects an invalid one) and takes precedence over it. |
| `providers` | _[JWTProvider](#jwtprovider) array_ |  true  |  | Providers defines the JSON Web Token (JWT) authentication provider type.<br />When multiple JWT providers are specified, the JWT is considered valid if<br />any of the providers successfully validate the JWT. For additional details,<br />see https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/jwt_authn_filter.html. |


#### JWTClaim



JWTClaim specifies a claim in a JWT token.

_Appears in:_
- [JWTPrincipal](#jwtprincipal)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name is the name of the claim.<br />If it is a nested claim, use a dot (.) separated string as the name to<br />represent the full path to the claim.<br />For example, if the claim is in the "department" field in the "organization" field,<br />the name should be "organization.department". |
| `valueType` | _[JWTClaimValueType](#jwtclaimvaluetype)_ |  false  | String | ValueType is the type of the claim value.<br />Only String and StringArray types are supported for now. |
| `values` | _string array_ |  true  |  | Values are the values that the claim must match.<br />If the claim is a string type, the specified value must match exactly.<br />If the claim is a string array type, the specified value must match one of the values in the array.<br />If multiple values are specified, one of the values must match for the rule to match. |


#### JWTClaimValueType

_Underlying type:_ _string_



_Appears in:_
- [JWTClaim](#jwtclaim)

| Value | Description |
| ----- | ----------- |
| `String` |  | 
| `StringArray` |  | 


#### JWTExtractor



JWTExtractor defines a custom JWT token extraction from HTTP request.
If specified, Envoy will extract the JWT token from the listed extractors (headers, cookies, or params) and validate each of them.
If any value extracted is found to be an invalid JWT, a 401 error will be returned.

_Appears in:_
- [JWTProvider](#jwtprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `headers` | _[JWTHeaderExtractor](#jwtheaderextractor) array_ |  false  |  | Headers represents a list of HTTP request headers to extract the JWT token from. |
| `cookies` | _string array_ |  false  |  | Cookies represents a list of cookie names to extract the JWT token from. |
| `params` | _string array_ |  false  |  | Params represents a list of query parameters to extract the JWT token from. |


#### JWTHeaderExtractor



JWTHeaderExtractor defines an HTTP header location to extract JWT token

_Appears in:_
- [JWTExtractor](#jwtextractor)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name is the HTTP header name to retrieve the token |
| `valuePrefix` | _string_ |  false  |  | ValuePrefix is the prefix that should be stripped before extracting the token.<br />The format would be used by Envoy like "\{ValuePrefix\}<TOKEN>".<br />For example, "Authorization: Bearer <TOKEN>", then the ValuePrefix="Bearer " with a space at the end. |


#### JWTPrincipal



JWTPrincipal specifies the client identity of a request based on the JWT claims and scopes.
At least one of the claims or scopes must be specified.
Claims and scopes are And-ed together if both are specified.

_Appears in:_
- [Principal](#principal)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `provider` | _string_ |  true  |  | Provider is the name of the JWT provider that used to verify the JWT token.<br />In order to use JWT claims for authorization, you must configure the JWT<br />authentication with the same provider in the same `SecurityPolicy`, or,<br />when `mergeType` is set, in the parent `SecurityPolicy` this policy is<br />merged into. |
| `claims` | _[JWTClaim](#jwtclaim) array_ |  false  |  | Claims are the claims in a JWT token.<br />If multiple claims are specified, all claims must match for the rule to match.<br />For example, if there are two claims: one for the audience and one for the issuer,<br />the rule will match only if both the audience and the issuer match. |
| `scopes` | _[JWTScope](#jwtscope) array_ |  false  |  | Scopes are a special type of claim in a JWT token that represents the permissions of the client.<br />The value of the scopes field should be a space delimited string that is expected in the<br />scope (or scp) claim, as defined in RFC 6749: https://datatracker.ietf.org/doc/html/rfc6749#page-23.<br />If multiple scopes are specified, all scopes must match for the rule to match. |


#### JWTProvider



JWTProvider defines how a JSON Web Token (JWT) can be verified.

_Appears in:_
- [JWT](#jwt)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name defines a unique name for the JWT provider. A name can have a variety of forms,<br />including RFC1123 subdomains, RFC 1123 labels, or RFC 1035 labels. |
| `issuer` | _string_ |  false  |  | Issuer is the principal that issued the JWT and takes the form of a URL or email address.<br />For additional details, see https://tools.ietf.org/html/rfc7519#section-4.1.1 for<br />URL format and https://rfc-editor.org/rfc/rfc5322.html for email format. If not provided,<br />the JWT issuer is not checked. |
| `audiences` | _string array_ |  false  |  | Audiences is a list of JWT audiences allowed access. For additional details, see<br />https://tools.ietf.org/html/rfc7519#section-4.1.3. If not provided, JWT audiences<br />are not checked. |
| `remoteJWKS` | _[RemoteJWKS](#remotejwks)_ |  false  |  | RemoteJWKS defines how to fetch and cache JSON Web Key Sets (JWKS) from a remote<br />HTTP/HTTPS endpoint. |
| `localJWKS` | _[LocalJWKS](#localjwks)_ |  false  |  | LocalJWKS defines how to get the JSON Web Key Sets (JWKS) from a local source. |
| `claimToHeaders` | _[ClaimToHeader](#claimtoheader) array_ |  false  |  | ClaimToHeaders is a list of JWT claims that must be extracted into HTTP request headers<br />For examples, following config:<br />The claim must be of type; string, int, double, bool. Array type claims are not supported |
| `recomputeRoute` | _boolean_ |  false  |  | RecomputeRoute clears the route cache and recalculates the routing decision.<br />This field must be enabled if the headers generated from the claim are used for<br />route matching decisions. If the recomputation selects a new route, features targeting<br />the new matched route will be applied. |
| `extractFrom` | _[JWTExtractor](#jwtextractor)_ |  false  |  | ExtractFrom defines different ways to extract the JWT token from HTTP request.<br />If empty, it defaults to extract JWT token from the Authorization HTTP request header using Bearer schema<br />or access_token from query parameters. |
| `sanitize` | _boolean_ |  false  |  | Sanitize removes the JWT from the request after it is verified. The whole<br />header or query parameter that carried the token is removed, so filters<br />that run after JWT authentication (such as rate limiting or ext_proc) and<br />the backend no longer see it; headers set by ClaimToHeaders are still sent.<br />It cannot be used with cookie extraction, because Envoy does not remove<br />tokens from cookies. Defaults to false. |


#### JWTScope

_Underlying type:_ _string_



_Appears in:_
- [JWTPrincipal](#jwtprincipal)



#### KubernetesClient





_Appears in:_
- [EnvoyGatewayKubernetesConfiguration](#envoygatewaykubernetesconfiguration)
- [EnvoyGatewayKubernetesCustomProvider](#envoygatewaykubernetescustomprovider)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rateLimit` | _[KubernetesClientRateLimit](#kubernetesclientratelimit)_ |  true  |  | RateLimit defines the rate limit settings for the Kubernetes client. |


#### KubernetesClientRateLimit



KubernetesClientRateLimit defines the rate limit settings for the Kubernetes client.

_Appears in:_
- [KubernetesClient](#kubernetesclient)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `qps` | _integer_ |  false  | 50 | QPS defines the queries per second limit for the Kubernetes client. |
| `burst` | _integer_ |  false  | 100 | Burst defines the maximum burst of requests allowed when tokens have accumulated. |


#### KubernetesContainerSpec



KubernetesContainerSpec defines the desired state of the Kubernetes container resource.

_Appears in:_
- [KubernetesDaemonSetSpec](#kubernetesdaemonsetspec)
- [KubernetesDeploymentSpec](#kubernetesdeploymentspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `env` | _[EnvVar](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#envvar-v1-core) array_ |  false  |  | List of environment variables to set in the container. |
| `resources` | _[ResourceRequirements](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#resourcerequirements-v1-core)_ |  false  |  | Resources required by this container.<br />More info: https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/ |
| `securityContext` | _[SecurityContext](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#securitycontext-v1-core)_ |  false  |  | SecurityContext defines the security options the container should be run with.<br />If set, the fields of SecurityContext override the equivalent fields of PodSecurityContext.<br />More info: https://kubernetes.io/docs/tasks/configure-pod-container/security-context/ |
| `image` | _string_ |  false  |  | Image specifies the EnvoyProxy container image to be used including a tag, instead of the default image.<br />This field is mutually exclusive with ImageRepository. |
| `imageRepository` | _string_ |  false  |  | ImageRepository specifies the container image repository to be used without specifying a tag.<br />The default tag will be used.<br />This field is mutually exclusive with Image. |
| `volumeMounts` | _[VolumeMount](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#volumemount-v1-core) array_ |  false  |  | VolumeMounts are volumes to mount into the container's filesystem.<br />Cannot be updated. |


#### KubernetesDaemonSetSpec



KubernetesDaemonSetSpec defines the desired state of the Kubernetes daemonset resource.

_Appears in:_
- [EnvoyProxyKubernetesProvider](#envoyproxykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `patch` | _[KubernetesPatchSpec](#kubernetespatchspec)_ |  false  |  | Patch defines how to perform the patch operation to daemonset |
| `strategy` | _[DaemonSetUpdateStrategy](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#daemonsetupdatestrategy-v1-apps)_ |  false  |  | The daemonset strategy to use to replace existing pods with new ones. |
| `pod` | _[KubernetesPodSpec](#kubernetespodspec)_ |  false  |  | Pod defines the desired specification of pod. |
| `container` | _[KubernetesContainerSpec](#kubernetescontainerspec)_ |  false  |  | Container defines the desired specification of main container. |
| `name` | _string_ |  false  |  | Name of the daemonSet.<br />When unset, this defaults to an autogenerated name. |


#### KubernetesDeployMode



KubernetesDeployMode holds configuration for how to deploy managed resources such as the Envoy Proxy
data plane fleet.

_Appears in:_
- [EnvoyGatewayKubernetesInfrastructureConfiguration](#envoygatewaykubernetesinfrastructureconfiguration)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[KubernetesDeployModeType](#kubernetesdeploymodetype)_ |  false  | ControllerNamespace | Type indicates what deployment mode to use. "ControllerNamespace" and<br />"GatewayNamespace" are currently supported.<br />By default, when this field is unset or empty, Envoy Gateway will deploy Envoy Proxy fleet in the Controller namespace. |


#### KubernetesDeployModeType

_Underlying type:_ _string_

KubernetesDeployModeType defines the type of KubernetesDeployMode

_Appears in:_
- [KubernetesDeployMode](#kubernetesdeploymode)

| Value | Description |
| ----- | ----------- |
| `ControllerNamespace` | KubernetesDeployModeTypeControllerNamespace indicates that the controller namespace is used for the infra proxy deployments.<br /> | 
| `GatewayNamespace` | KubernetesDeployModeTypeGatewayNamespace indicates that the gateway namespace is used for the infra proxy deployments.<br /> | 


#### KubernetesDeploymentSpec



KubernetesDeploymentSpec defines the desired state of the Kubernetes deployment resource.

_Appears in:_
- [EnvoyGatewayKubernetesInfrastructureConfiguration](#envoygatewaykubernetesinfrastructureconfiguration)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)
- [EnvoyProxyKubernetesProvider](#envoyproxykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `patch` | _[KubernetesPatchSpec](#kubernetespatchspec)_ |  false  |  | Patch defines how to perform the patch operation to deployment |
| `replicas` | _integer_ |  false  |  | Replicas is the number of desired pods. Defaults to 1. |
| `strategy` | _[DeploymentStrategy](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#deploymentstrategy-v1-apps)_ |  false  |  | The deployment strategy to use to replace existing pods with new ones. |
| `pod` | _[KubernetesPodSpec](#kubernetespodspec)_ |  false  |  | Pod defines the desired specification of pod. |
| `container` | _[KubernetesContainerSpec](#kubernetescontainerspec)_ |  false  |  | Container defines the desired specification of main container. |
| `initContainers` | _[Container](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#container-v1-core) array_ |  false  |  | List of initialization containers belonging to the pod.<br />More info: https://kubernetes.io/docs/concepts/workloads/pods/init-containers/ |
| `name` | _string_ |  false  |  | Name of the deployment.<br />When unset, this defaults to an autogenerated name. |


#### KubernetesHorizontalPodAutoscalerSpec



KubernetesHorizontalPodAutoscalerSpec defines Kubernetes Horizontal Pod Autoscaler settings of Envoy Proxy Deployment.
When HPA is enabled, it is recommended that the value in `KubernetesDeploymentSpec.replicas` be removed, otherwise
Envoy Gateway will revert back to this value every time reconciliation occurs.
See k8s.io.autoscaling.v2.HorizontalPodAutoScalerSpec.

_Appears in:_
- [EnvoyGatewayKubernetesInfrastructureConfiguration](#envoygatewaykubernetesinfrastructureconfiguration)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)
- [EnvoyProxyKubernetesProvider](#envoyproxykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `minReplicas` | _integer_ |  false  |  | minReplicas is the lower limit for the number of replicas to which the autoscaler<br />can scale down. It defaults to 1 replica. |
| `maxReplicas` | _integer_ |  true  |  | maxReplicas is the upper limit for the number of replicas to which the autoscaler can scale up.<br />It cannot be less that minReplicas. |
| `metrics` | _[MetricSpec](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#metricspec-v2-autoscaling) array_ |  false  |  | metrics contains the specifications for which to use to calculate the<br />desired replica count (the maximum replica count across all metrics will<br />be used).<br />If left empty, it defaults to being based on CPU utilization with average on 80% usage. |
| `behavior` | _[HorizontalPodAutoscalerBehavior](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#horizontalpodautoscalerbehavior-v2-autoscaling)_ |  false  |  | behavior configures the scaling behavior of the target<br />in both Up and Down directions (scaleUp and scaleDown fields respectively).<br />If not set, the default HPAScalingRules for scale up and scale down are used.<br />See k8s.io.autoscaling.v2.HorizontalPodAutoScalerBehavior. |
| `patch` | _[KubernetesPatchSpec](#kubernetespatchspec)_ |  false  |  | Patch defines how to perform the patch operation to the HorizontalPodAutoscaler |
| `name` | _string_ |  false  |  | Name of the horizontalPodAutoScaler.<br />When unset, this defaults to an autogenerated name. |


#### KubernetesPatchSpec



KubernetesPatchSpec defines how to perform the patch operation.
Note that `value` can be an in-line YAML document, as can be seen in e.g. (the example of patching the Envoy proxy Deployment)[https://gateway.envoyproxy.io/docs/tasks/operations/customize-envoyproxy/#patching-deployment-for-envoyproxy].
Note also that, currently, strings containing literal JSON are _rejected_.

Warning: this patch is merged directly onto the fully-computed Kubernetes resource with no
allowlist on which fields may be set. Whoever can author the EnvoyProxy resource that carries
this patch can therefore set arbitrary fields — including hostPath volumes, hostNetwork/hostPID,
privileged containers, or an arbitrary image/command — on a resource that Envoy Gateway's own,
more privileged, ServiceAccount applies. Because EnvoyProxy is commonly namespace-scoped and
tenant-authored, treat this field as untrusted input in multi-tenant clusters: restrict who may
set it via RBAC, or disable EnvoyGateway's `EnvoyProxyPatch` runtime flag.

_Appears in:_
- [KubernetesDaemonSetSpec](#kubernetesdaemonsetspec)
- [KubernetesDeploymentSpec](#kubernetesdeploymentspec)
- [KubernetesHorizontalPodAutoscalerSpec](#kuberneteshorizontalpodautoscalerspec)
- [KubernetesPodDisruptionBudgetSpec](#kubernetespoddisruptionbudgetspec)
- [KubernetesServiceSpec](#kubernetesservicespec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[MergeType](#mergetype)_ |  false  |  | Type is the type of merge operation to perform<br />By default, StrategicMerge is used as the patch type. |
| `value` | _[JSON](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#json-v1-apiextensions-k8s-io)_ |  true  |  | Object contains the raw configuration for merged object |


#### KubernetesPodDisruptionBudgetSpec



KubernetesPodDisruptionBudgetSpec defines Kubernetes PodDisruptionBudget settings of Envoy Proxy Deployment.

_Appears in:_
- [EnvoyGatewayKubernetesInfrastructureConfiguration](#envoygatewaykubernetesinfrastructureconfiguration)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)
- [EnvoyProxyKubernetesProvider](#envoyproxykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `minAvailable` | _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#intorstring-intstr-util)_ |  false  |  | MinAvailable specifies the minimum amount of pods (can be expressed as integers or as a percentage) that must be available at all times during voluntary disruptions,<br />such as node drains or updates. This setting ensures that your envoy proxy maintains a certain level of availability<br />and resilience during maintenance operations. Cannot be combined with maxUnavailable. |
| `maxUnavailable` | _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#intorstring-intstr-util)_ |  false  |  | MaxUnavailable specifies the maximum amount of pods (can be expressed as integers or as a percentage) that can be unavailable at all times during voluntary disruptions,<br />such as node drains or updates. This setting ensures that your envoy proxy maintains a certain level of availability<br />and resilience during maintenance operations. Cannot be combined with minAvailable. |
| `patch` | _[KubernetesPatchSpec](#kubernetespatchspec)_ |  false  |  | Patch defines how to perform the patch operation to the PodDisruptionBudget |
| `name` | _string_ |  false  |  | Name of the podDisruptionBudget.<br />When unset, this defaults to an autogenerated name. |


#### KubernetesPodSpec



KubernetesPodSpec defines the desired state of the Kubernetes pod resource.

_Appears in:_
- [KubernetesDaemonSetSpec](#kubernetesdaemonsetspec)
- [KubernetesDeploymentSpec](#kubernetesdeploymentspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `annotations` | _object (keys:string, values:string)_ |  false  |  | Annotations are the annotations that should be appended to the pods.<br />By default, no pod annotations are appended. |
| `labels` | _object (keys:string, values:string)_ |  false  |  | Labels are the additional labels that should be tagged to the pods.<br />By default, no additional pod labels are tagged. |
| `securityContext` | _[PodSecurityContext](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#podsecuritycontext-v1-core)_ |  false  |  | SecurityContext holds pod-level security attributes and common container settings.<br />Optional: Defaults to empty.  See type description for default values of each field. |
| `affinity` | _[Affinity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#affinity-v1-core)_ |  false  |  | If specified, the pod's scheduling constraints. |
| `tolerations` | _[Toleration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#toleration-v1-core) array_ |  false  |  | If specified, the pod's tolerations. |
| `volumes` | _[Volume](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#volume-v1-core) array_ |  false  |  | Volumes that can be mounted by containers belonging to the pod.<br />More info: https://kubernetes.io/docs/concepts/storage/volumes |
| `imagePullSecrets` | _[LocalObjectReference](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#localobjectreference-v1-core) array_ |  false  |  | ImagePullSecrets is an optional list of references to secrets<br />in the same namespace to use for pulling any of the images used by this PodSpec.<br />If specified, these secrets will be passed to individual puller implementations for them to use.<br />More info: https://kubernetes.io/docs/concepts/containers/images#specifying-imagepullsecrets-on-a-pod |
| `nodeSelector` | _object (keys:string, values:string)_ |  false  |  | NodeSelector is a selector which must be true for the pod to fit on a node.<br />Selector which must match a node's labels for the pod to be scheduled on that node.<br />More info: https://kubernetes.io/docs/concepts/configuration/assign-pod-node/ |
| `topologySpreadConstraints` | _[TopologySpreadConstraint](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#topologyspreadconstraint-v1-core) array_ |  false  |  | TopologySpreadConstraints describes how a group of pods ought to spread across topology<br />domains. Scheduler will schedule pods in a way which abides by the constraints.<br />All topologySpreadConstraints are ANDed. |
| `priorityClassName` | _string_ |  false  |  | PriorityClassName indicates the importance of a Pod relative to other Pods.<br />If a PriorityClassName is not specified, the pod priority will be default or zero if there is no default.<br />More info: https://kubernetes.io/docs/concepts/scheduling-eviction/pod-priority-preemption/ |


#### KubernetesServiceAccountSpec





_Appears in:_
- [EnvoyProxyKubernetesProvider](#envoyproxykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  false  |  | Name of the Service Account.<br />When unset, this defaults to an autogenerated name. |


#### KubernetesServiceReference



KubernetesServiceReference references a Kubernetes Service in the same namespace
as the Backend.

_Appears in:_
- [BackendSpec](#backendspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _[ObjectName](#objectname)_ |  true  |  | Name is the name of the Kubernetes Service. |
| `port` | _integer_ |  true  |  | Port is the port of the Kubernetes Service. |


#### KubernetesServiceSpec



KubernetesServiceSpec defines the desired state of the Kubernetes service resource.

_Appears in:_
- [EnvoyProxyKubernetesProvider](#envoyproxykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `annotations` | _object (keys:string, values:string)_ |  false  |  | Annotations that should be appended to the service.<br />By default, no annotations are appended. |
| `labels` | _object (keys:string, values:string)_ |  false  |  | Labels that should be appended to the service.<br />By default, no labels are appended. |
| `type` | _[ServiceType](#servicetype)_ |  false  | LoadBalancer | Type determines how the Service is exposed. Defaults to LoadBalancer.<br />Valid options are ClusterIP, LoadBalancer and NodePort.<br />"LoadBalancer" means a service will be exposed via an external load balancer (if the cloud provider supports it).<br />"ClusterIP" means a service will only be accessible inside the cluster, via the cluster IP.<br />"NodePort" means a service will be exposed on a static Port on all Nodes of the cluster. |
| `loadBalancerClass` | _string_ |  false  |  | LoadBalancerClass, when specified, allows for choosing the LoadBalancer provider<br />implementation if more than one are available or is otherwise expected to be specified |
| `allocateLoadBalancerNodePorts` | _boolean_ |  false  |  | AllocateLoadBalancerNodePorts defines if NodePorts will be automatically allocated for<br />services with type LoadBalancer. Default is "true". It may be set to "false" if the cluster<br />load-balancer does not rely on NodePorts. If the caller requests specific NodePorts (by specifying a<br />value), those requests will be respected, regardless of this field. This field may only be set for<br />services with type LoadBalancer and will be cleared if the type is changed to any other type. |
| `loadBalancerSourceRanges` | _string array_ |  false  |  | LoadBalancerSourceRanges defines a list of allowed IP addresses which will be configured as<br />firewall rules on the platform providers load balancer. This is not guaranteed to be working as<br />it happens outside of kubernetes and has to be supported and handled by the platform provider.<br />This field may only be set for services with type LoadBalancer and will be cleared if the type<br />is changed to any other type. |
| `loadBalancerIP` | _string_ |  false  |  | LoadBalancerIP defines the IP Address of the underlying load balancer service. This field<br />may be ignored if the load balancer provider does not support this feature.<br />This field has been deprecated in Kubernetes, but it is still used for setting the IP Address in some cloud<br />providers such as GCP. |
| `externalTrafficPolicy` | _[ServiceExternalTrafficPolicy](#serviceexternaltrafficpolicy)_ |  false  | Local | ExternalTrafficPolicy determines the externalTrafficPolicy for the Envoy Service. Valid options<br />are Local and Cluster. Default is "Local". "Local" means traffic will only go to pods on the node<br />receiving the traffic. "Cluster" means connections are loadbalanced to all pods in the cluster. |
| `patch` | _[KubernetesPatchSpec](#kubernetespatchspec)_ |  false  |  | Patch defines how to perform the patch operation to the service |
| `name` | _string_ |  false  |  | Name of the service.<br />When unset, this defaults to an autogenerated name. |


#### KubernetesWatchMode



KubernetesWatchMode holds the configuration for which input resources to watch and reconcile.

_Appears in:_
- [EnvoyGatewayKubernetesConfiguration](#envoygatewaykubernetesconfiguration)
- [EnvoyGatewayKubernetesCustomProvider](#envoygatewaykubernetescustomprovider)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[KubernetesWatchModeType](#kuberneteswatchmodetype)_ |  true  |  | Type indicates what watch mode to use. KubernetesWatchModeTypeNamespaces and<br />KubernetesWatchModeTypeNamespaceSelector are currently supported<br />By default, when this field is unset or empty, Envoy Gateway will watch for input namespaced resources<br />from all namespaces. |
| `namespaces` | _string array_ |  true  |  | Namespaces holds the list of namespaces that Envoy Gateway will watch for namespaced scoped<br />resources such as Gateway, HTTPRoute and Service.<br />The namespace where Envoy Gateway runs is always included so Envoy Gateway can reconcile its<br />own managed infrastructure resources.<br />Note that Envoy Gateway will continue to reconcile relevant cluster scoped resources such as<br />GatewayClass that it is linked to. Precisely one of Namespaces and NamespaceSelector must be set. |
| `namespaceSelector` | _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#labelselector-v1-meta)_ |  true  |  | NamespaceSelector holds the label selector used to dynamically select namespaces.<br />Envoy Gateway will watch for namespaces matching the specified label selector.<br />The namespace where Envoy Gateway runs is always included so Envoy Gateway can reconcile its<br />own managed infrastructure resources.<br />Precisely one of Namespaces and NamespaceSelector must be set. |


#### KubernetesWatchModeType

_Underlying type:_ _string_

KubernetesWatchModeType defines the type of KubernetesWatchMode

_Appears in:_
- [KubernetesWatchMode](#kuberneteswatchmode)



#### LeaderElection



LeaderElection defines the desired leader election settings.

_Appears in:_
- [EnvoyGatewayKubernetesConfiguration](#envoygatewaykubernetesconfiguration)
- [EnvoyGatewayKubernetesCustomProvider](#envoygatewaykubernetescustomprovider)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `leaseDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | LeaseDuration defines the time non-leader contenders will wait before attempting to claim leadership.<br />It's based on the timestamp of the last acknowledged signal.<br />The default setting is 15 seconds. |
| `renewDeadline` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | RenewDeadline represents the time frame within which the current leader will attempt to renew its leadership<br />status before relinquishing its position.<br />The default setting is 10 seconds. |
| `retryPeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | RetryPeriod denotes the interval at which LeaderElector clients should perform action retries.<br />The default setting is 2 seconds. |
| `disable` | _boolean_ |  true  |  | Disable provides the option to turn off leader election, which is enabled by default. |


#### ListenerTranslationConfig





_Appears in:_
- [TranslationConfig](#translationconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `includeAll` | _boolean_ |  false  |  | IncludeAll defines whether all listeners should be included in the translation hook.<br />Default is false. |


#### LiteralCustomTag



LiteralCustomTag adds hard-coded value to each span.

_Appears in:_
- [CustomTag](#customtag)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `value` | _string_ |  true  |  | Value defines the hard-coded value to add to each span. |


#### LoadBalancer



LoadBalancer defines the load balancer policy to be applied.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[LoadBalancerType](#loadbalancertype)_ |  true  |  | Type decides the type of Load Balancer policy.<br />Valid LoadBalancerType values are<br />"ConsistentHash",<br />"LeastRequest",<br />"Random",<br />"RoundRobin",<br />"BackendUtilization",<br />"DynamicModule". |
| `consistentHash` | _[ConsistentHash](#consistenthash)_ |  false  |  | ConsistentHash defines the configuration when the load balancer type is<br />set to ConsistentHash |
| `backendUtilization` | _[BackendUtilization](#backendutilization)_ |  false  |  | BackendUtilization defines the configuration when the load balancer type is<br />set to BackendUtilization. |
| `endpointOverride` | _[EndpointOverride](#endpointoverride)_ |  false  |  | EndpointOverride defines the configuration for endpoint override.<br />When specified, the load balancer will attempt to route requests to endpoints<br />based on the override information extracted from request headers or metadata.<br /> If the override endpoints are not available, the configured load balancer policy will be used as fallback. |
| `slowStart` | _[SlowStart](#slowstart)_ |  false  |  | SlowStart defines the configuration related to the slow start load balancer policy.<br />If set, during slow start window, traffic sent to the newly added hosts will gradually increase.<br />Supported for RoundRobin, LeastRequest, and BackendUtilization load balancers. |
| `zoneAware` | _[ZoneAware](#zoneaware)_ |  false  |  | ZoneAware defines the configuration related to the distribution of requests between locality zones. |


#### LoadBalancerType

_Underlying type:_ _string_

LoadBalancerType specifies the types of LoadBalancer.

_Appears in:_
- [LoadBalancer](#loadbalancer)

| Value | Description |
| ----- | ----------- |
| `ConsistentHash` | ConsistentHashLoadBalancerType load balancer policy.<br /> | 
| `LeastRequest` | LeastRequestLoadBalancerType load balancer policy.<br /> | 
| `Random` | RandomLoadBalancerType load balancer policy.<br /> | 
| `RoundRobin` | RoundRobinLoadBalancerType load balancer policy.<br /> | 
| `BackendUtilization` | BackendUtilizationLoadBalancerType load balancer policy.<br /> | 
| `DynamicModule` | DynamicModuleLoadBalancerType load balancer policy.<br />+notImplementedHide<br /> | 


#### LocalDynamicModuleSource



LocalDynamicModuleSource defines a dynamic module loaded from the local filesystem.

_Appears in:_
- [DynamicModuleSource](#dynamicmodulesource)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _string_ |  true  |  | Path is the absolute filesystem path to the dynamic module shared library (.so file). |


#### LocalGeoIPDBSource



LocalGeoIPDBSource configures a GeoIP database from a local file path.

_Appears in:_
- [GeoIPDBSource](#geoipdbsource)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _string_ |  true  |  | Path is the path to the database file. |


#### LocalJWKS



LocalJWKS defines how to load a JSON Web Key Sets (JWKS) from a local source, either inline or from a reference to a ConfigMap.

_Appears in:_
- [JWTProvider](#jwtprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[LocalJWKSType](#localjwkstype)_ |  true  | Inline | Type is the type of method to use to read the body value.<br />Valid values are Inline and ValueRef, default is Inline. |
| `inline` | _string_ |  false  |  | Inline contains the value as an inline string. |
| `valueRef` | _[LocalObjectReference](#localobjectreference)_ |  false  |  | ValueRef is a reference to a local ConfigMap that contains the JSON Web Key Sets (JWKS).<br />The value of key `jwks` in the ConfigMap will be used.<br />If the key is not found, the first value in the ConfigMap will be used. |


#### LocalJWKSType

_Underlying type:_ _string_

LocalJWKSType defines the types of values for Local JWKS.

_Appears in:_
- [LocalJWKS](#localjwks)

| Value | Description |
| ----- | ----------- |
| `Inline` | LocalJWKSTypeInline defines the "Inline" LocalJWKS type.<br /> | 
| `ValueRef` | LocalJWKSTypeValueRef defines the "ValueRef" LocalJWKS type.<br /> | 


#### LocalObjectKeyReference



LocalObjectKeyReference selects a key from a local object.

_Appears in:_
- [ContextExtension](#contextextension)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `group` | _[Group](#group)_ |  true  |  | Group is the group of the referent. For example, "gateway.networking.k8s.io".<br />When unspecified or empty string, core API group is inferred. |
| `kind` | _[Kind](#kind)_ |  true  |  | Kind is kind of the referent. For example "HTTPRoute" or "Service". |
| `name` | _[ObjectName](#objectname)_ |  true  |  | Name is the name of the referent. |
| `key` | _string_ |  true  |  | The key to select. |


#### LocalRateLimit



LocalRateLimit defines local rate limit configuration.

_Appears in:_
- [RateLimitSpec](#ratelimitspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rules` | _[RateLimitRule](#ratelimitrule) array_ |  false  |  | Rules are a list of RateLimit selectors and limits. If a request matches<br />multiple rules, the strictest limit is applied. For example, if a request<br />matches two rules, one with 10rps and one with 20rps, the final limit will<br />be based on the rule with 10rps. |


#### LocalWasmModuleSource



LocalWasmModuleSource defines a Wasm module loaded from the local filesystem.

_Appears in:_
- [WasmModuleSource](#wasmmodulesource)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _string_ |  true  |  | Path is the absolute filesystem path to the Wasm module on the Envoy proxy. |


#### LogLevel

_Underlying type:_ _string_

LogLevel defines a log level for Envoy Gateway and EnvoyProxy system logs.

_Appears in:_
- [EnvoyGatewayLogging](#envoygatewaylogging)
- [ProxyLogging](#proxylogging)

| Value | Description |
| ----- | ----------- |
| `trace` | LogLevelTrace defines the "Trace" logging level.<br /> | 
| `debug` | LogLevelDebug defines the "debug" logging level.<br /> | 
| `info` | LogLevelInfo defines the "Info" logging level.<br /> | 
| `warn` | LogLevelWarn defines the "Warn" logging level.<br /> | 
| `error` | LogLevelError defines the "Error" logging level.<br /> | 
| `off` | LogLevelOff disables logging.<br /> | 
| `critical` | LogLevelCritical defines the "critical" logging level.<br /> | 


#### Lua



Lua defines a Lua extension
Only one of Inline or ValueRef must be set

_Appears in:_
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[LuaValueType](#luavaluetype)_ |  true  | Inline | Type is the type of method to use to read the Lua value.<br />Valid values are Inline and ValueRef, default is Inline. |
| `inline` | _string_ |  false  |  | Inline contains the source code as an inline string. |
| `valueRef` | _[LocalObjectReference](#localobjectreference)_ |  false  |  | ValueRef has the source code specified as a local object reference.<br />Only a reference to ConfigMap is supported.<br />The value of key `lua` in the ConfigMap will be used.<br />If the key is not found, the first value in the ConfigMap will be used. |
| `filterContext` | _[JSON](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#json-v1-apiextensions-k8s-io)_ |  false  |  | FilterContext is the filter context configuration for the Lua script.<br />This must be a JSON object (key/value pairs). The values are made available<br />to the Lua script via request_handle:filterContext(). This allows a shared<br />script to be parameterized differently per EnvoyExtensionPolicy/route. |


#### LuaValidation

_Underlying type:_ _string_



_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)
- [LuaValidationConfig](#luavalidationconfig)

| Value | Description |
| ----- | ----------- |
| `Strict` | LuaValidationStrict is the default level and checks for issues during script execution.<br />Recommended if your scripts only use the standard Envoy Lua stream handle API and no external libraries.<br />For supported APIs, see: https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/lua_filter#stream-handle-api<br />INFO: This validation mode executes Lua scripts from EnvoyExtensionPolicy (EEP) resources in the gateway controller.<br />Since the Gateway controller watches EEPs across all namespaces (or namespaces matching the configured selector),<br />unprivileged users can create EEPs in their namespaces and cause arbitrary Lua code to execute in the Gateway controller process.<br />Security measures are in place to prevent unsafe Lua code from accessing critical system resources on the controller<br />and fail validation, preventing the unsafe code from flowing to the data plane proxy.<br /> | 
| `InsecureSyntax` | LuaValidationInsecureSyntax checks for Lua syntax errors only.<br />Useful if your scripts use external libraries other than the standard Envoy Lua stream handle API.<br />WARNING: This mode does NOT offer any runtime validations, so no security measures are applied to validate Lua code safety.<br />Not recommended unless you completely trust all EnvoyExtensionPolicy resources.<br /> | 
| `Disabled` | LuaValidationDisabled disables all Lua script validations.<br />WARNING: This mode does NOT offer any runtime or syntax validations, so no security measures are applied to validate Lua code safety.<br />Not recommended unless you completely trust all EnvoyExtensionPolicy resources.<br /> | 


#### LuaValidationConfig



LuaValidationConfig configures how Lua scripts from EnvoyExtensionPolicy resources are validated
in the gateway controller.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `validationType` | _[LuaValidation](#luavalidation)_ |  false  | Strict | ValidationType determines the strictness of the Lua script validation.<br />Default: Strict |
| `strictValidation` | _[StrictValidation](#strictvalidation)_ |  false  |  | StrictValidation configures the security sandbox that the Strict validation mode executes Lua<br />scripts in, defining the filesystem paths and environment variables the scripts are permitted<br />to access during validation.<br />It has no effect for the InsecureSyntax or Disabled modes, which do not execute the security<br />sandbox. |


#### LuaValueType

_Underlying type:_ _string_

LuaValueType defines the types of values for Lua supported by Envoy Gateway.

_Appears in:_
- [Lua](#lua)

| Value | Description |
| ----- | ----------- |
| `Inline` | LuaValueTypeInline defines the "Inline" Lua type.<br /> | 
| `ValueRef` | LuaValueTypeValueRef defines the "ValueRef" Lua type.<br /> | 


#### MergeBackendsConfig



MergeBackendsConfig configures backend cluster deduplication (MergeBackends). Its mere
presence on EnvoyProxySpec enables it; a backendRef is only merged into a shared cluster when
safe to do so, otherwise it falls back to a dedicated per-route cluster.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `selector` | _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#labelselector-v1-meta)_ |  false  |  | Selector restricts cluster deduplication to backends whose target Service, ServiceImport,<br />or Backend resource matches this label selector. When unset, every otherwise-eligible<br />backend is merged. Use this to opt individual backends into deduplication gradually<br />instead of enabling it for every backend at once. |


#### MergeType

_Underlying type:_ _string_

MergeType defines the type of merge operation

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)
- [EnvoyProxySpec](#envoyproxyspec)
- [KubernetesPatchSpec](#kubernetespatchspec)
- [SecurityPolicySpec](#securitypolicyspec)

| Value | Description |
| ----- | ----------- |
| `StrategicMerge` | StrategicMerge indicates a strategic merge patch type<br /> | 
| `JSONMerge` | JSONMerge indicates a JSON merge patch type<br /> | 
| `Replace` | Replace type - ie no merging<br /> | 


#### MethodMatch



MethodMatch defines the matching criteria for the HTTP method of a request.

_Appears in:_
- [RateLimitSelectCondition](#ratelimitselectcondition)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `value` | _[HTTPMethod](#httpmethod)_ |  true  |  | Value specifies the HTTP method. |
| `invert` | _boolean_ |  false  | false | Invert specifies whether the value match result will be inverted. |


#### MetricSinkType

_Underlying type:_ _string_



_Appears in:_
- [EnvoyGatewayMetricSink](#envoygatewaymetricsink)
- [ProxyMetricSink](#proxymetricsink)

| Value | Description |
| ----- | ----------- |
| `OpenTelemetry` |  | 


#### OIDC



OIDC defines the configuration for the OpenID Connect (OIDC) authentication.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `provider` | _[OIDCProvider](#oidcprovider)_ |  true  |  | The OIDC Provider configuration. |
| `clientID` | _string_ |  false  |  | The client ID to be used in the OIDC<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />Only one of clientID or clientIDRef must be set. |
| `clientIDRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  false  |  | The Kubernetes secret which contains the client ID to be used in the<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />Exactly one of clientID or clientIDRef must be set.<br />This is an Opaque secret. The client ID should be stored in the key "client-id".<br />Only one of clientID or clientIDRef must be set. |
| `clientSecret` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  true  |  | The Kubernetes secret which contains the OIDC client secret to be used in the<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />This is an Opaque secret. The client secret should be stored in the key<br />"client-secret". |
| `cookieNames` | _[OIDCCookieNames](#oidccookienames)_ |  false  |  | CookieNames configures the names of the cookies that Envoy sets for the<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />By default, every cookie is named "<Purpose>-<suffix>", where the suffix is<br />derived from the identity of this SecurityPolicy. Set "suffix" to pin that<br />suffix for all cookies at once, or set a per-cookie field to name a single<br />cookie outright. |
| `cookieConfig` | _[OIDCCookieConfig](#oidccookieconfig)_ |  false  |  | CookieConfig allows setting the SameSite and Path attributes for OIDC cookies.<br />By default, its unset. |
| `cookieDomain` | _string_ |  false  |  | The optional domain to set the access and ID token cookies on.<br />If not set, the cookies will default to the host of the request, not including the subdomains.<br />If set, the cookies will be set on the specified domain and all subdomains.<br />This means that requests to any subdomain will not require reauthentication after users log in to the parent domain. |
| `scopes` | _string array_ |  false  |  | The OIDC scopes to be used in the<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />The "openid" scope is always added to the list of scopes if not already<br />specified. |
| `resources` | _string array_ |  false  |  | The OIDC resources to be used in the<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest). |
| `redirectURL` | _string_ |  true  |  | The redirect URL to be used in the OIDC<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />If not specified, uses the default redirect URI "%REQ(x-forwarded-proto)%://%REQ(:authority)%/oauth2/callback" |
| `denyRedirect` | _[OIDCDenyRedirect](#oidcdenyredirect)_ |  false  |  | Any request that matches any of the provided matchers (with either tokens that are expired or missing tokens) will not be redirected to the OIDC Provider.<br />This behavior can be useful for AJAX or machine requests. |
| `logoutPath` | _string_ |  true  |  | The path to log a user out, clearing their credential cookies.<br />If not specified, uses a default logout path "/logout" |
| `postLogoutRedirect` | _[OIDCPostLogoutRedirect](#oidcpostlogoutredirect)_ |  false  |  | PostLogoutRedirect configures the `post_logout_redirect_uri` parameter that EG sends to the<br />OIDC Provider's end session endpoint when a user accesses the logout path.<br />This only applies when the OIDC Provider's end session endpoint is configured or discovered,<br />i.e. when RP-Initiated Logout is in use. It is ignored otherwise.<br />If not specified, Envoy sends the root of the request's host, "<scheme>://<host>/".<br />Note that many OIDC Providers require the post logout redirect URI to be pre-registered for<br />the client and reject the logout request otherwise. If the default value is not registered,<br />set an explicit uri here, or set disabled to true to omit the parameter altogether. |
| `forwardAccessToken` | _boolean_ |  false  |  | ForwardAccessToken indicates whether the Envoy should forward the access token<br />via the Authorization header Bearer scheme to the upstream.<br />If not specified, defaults to false. |
| `forwardIDToken` | _[OIDCTokenForwarding](#oidctokenforwarding)_ |  false  |  | ForwardIDToken configures forwarding of the OIDC ID token to the upstream.<br />If the configured header is "Authorization", EG forwards the ID token using<br />the "Bearer " prefix. For any other header, EG forwards the raw token value.<br />If not specified, the ID token will not be forwarded.<br />Note: when passThroughAuthHeader is enabled, this header must not be the same<br />as a header a JWT provider extracts from (the "Authorization" header by<br />default). The forwarded ID token header is owned by Envoy, and Envoy rejects<br />an OAuth2 configuration whose pass-through matcher keys on it. |
| `defaultTokenTTL` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | DefaultTokenTTL is the default lifetime of the id token and access token.<br />Please note that Envoy will always use the expiry time from the response<br />of the authorization server if it is provided. This field is only used when<br />the expiry time is not provided by the authorization.<br />If not specified, defaults to 0. In this case, the "expires_in" field in<br />the authorization response must be set by the authorization server, or the<br />OAuth flow will fail. |
| `refreshToken` | _boolean_ |  false  | true | RefreshToken indicates whether the Envoy should automatically refresh the<br />id token and access token when they expire.<br />When set to true, the Envoy will use the refresh token to get a new id token<br />and access token when they expire.<br />If not specified, defaults to true. |
| `defaultRefreshTokenTTL` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | DefaultRefreshTokenTTL is the default lifetime of the refresh token.<br />This field is only used when the exp (expiration time) claim is omitted in<br />the refresh token or the refresh token is not JWT.<br />If not specified, defaults to 604800s (one week).<br />Note: this field is only applicable when the "refreshToken" field is set to true. |
| `csrfTokenTTL` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | CSRFTokenTTL defines how long the CSRF token generated during the OAuth2 authorization flow remains valid.<br />This duration determines the lifetime of the CSRF cookie, which is validated against the CSRF token<br />in the "state" parameter when the provider redirects back to the callback endpoint.<br />If omitted, Envoy Gateway defaults the token expiration to 10 minutes. |
| `codeVerifierTTL` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | CodeVerifierTTL defines how long the PKCE code verifier generated during the OAuth2<br />authorization flow remains valid.<br />This duration determines the lifetime of the code verifier cookie, which is exchanged<br />for the access token when the provider redirects back to the callback endpoint.<br />Both this cookie and the CSRF cookie are only consumed on the callback endpoint, so an<br />authorization flow that is started but never completed leaves them behind until they<br />expire. Lowering this value along with csrfTokenTTL bounds how many such cookies a<br />browser can accumulate. It must stay long enough for a user to complete the login,<br />including any multi-factor prompt: once it elapses the browser drops the cookie and<br />the callback fails.<br />If omitted, Envoy Gateway defaults the code verifier expiration to 10 minutes. |
| `disableTokenEncryption` | _boolean_ |  false  |  | Disable token encryption. When set to true, both the access token and the ID token will be stored in plain text.<br />This option should only be used in secure environments where token encryption is not required.<br />Default is false (tokens are encrypted). |
| `passThroughAuthHeader` | _boolean_ |  false  |  | Skips OIDC authentication when the request contains a header that will be extracted by the JWT filter. Unless<br />explicitly stated otherwise in the extractFrom field, this will be the "Authorization: Bearer ..." header.<br />The passThroughAuthHeader option is typically used for non-browser clients that may not be able to handle OIDC<br />redirects and wish to directly supply a token instead.<br />If not specified, defaults to false. |


#### OIDCCookieConfig



OIDCCookieConfig defines the cookie configuration for OAuth2 cookies.

_Appears in:_
- [OIDC](#oidc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `sameSite` | _string_ |  false  |  |  |
| `path` | _string_ |  false  |  | Path sets the Path attribute of the session cookies: the access token,<br />ID token, refresh token, OAuth HMAC and OAuth expires cookies.<br />The nonce and code verifier cookies are always scoped to the path of the<br />redirectURL and are not affected by this field.<br />Note: the path must cover all routes protected by this SecurityPolicy.<br />Otherwise, the browser does not send the session cookies on those requests<br />and the user is redirected to the OIDC Provider again.<br />The logoutPath, which defaults to "/logout", must be within the path, so<br />that the browser sends the session cookies on logout.<br />The path must be "/" if any session cookie name in cookieNames starts with<br />the "__Host-" prefix.<br />Changing the path of an existing SecurityPolicy leaves the cookies issued<br />under the previous path in the browser until they expire, and logout does<br />not clear them. Rename the session cookies together with the new path, by<br />setting a new cookieNames.suffix and new names for the session cookies set<br />explicitly in cookieNames, so that the cookies issued under the previous<br />path are no longer used.<br />If not specified, defaults to "/". |


#### OIDCCookieNames



OIDCCookieNames defines the names of the cookies that Envoy sets for the OIDC flow.

Envoy Gateway names every cookie "<Purpose>-<suffix>". By default the suffix is
derived from the identity of the SecurityPolicy, which keeps the cookies of
different policies from overwriting each other. Suffix replaces that generated
suffix for all cookies at once, while the per-cookie fields replace the entire
name of a single cookie and take precedence over Suffix.

Each cookie holds a different value, so the resulting names must be distinct,
otherwise the cookies would overwrite each other and break the OIDC flow.

_Appears in:_
- [OIDC](#oidc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `suffix` | _string_ |  false  |  | Suffix replaces the generated suffix in the default name of every OAuth2<br />cookie, for example "AccessToken-<suffix>" and "IdToken-<suffix>".<br />The generated suffix is derived from the identity of the SecurityPolicy, so<br />it changes when the policy is deleted and recreated, which logs users out.<br />Set this field to keep the cookie names stable across the lifetime of the<br />policy, or to share a session between policies that authenticate the same<br />users against the same provider. Policies sharing a suffix must also agree<br />on the OIDC provider, the client, the cookieDomain, and the cookieConfig.path.<br />If not specified, the generated suffix is used. |
| `accessToken` | _string_ |  false  |  | The name of the cookie used to store the AccessToken in the<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />If not specified, defaults to "AccessToken-<suffix>", see the "suffix" field. |
| `oauthExpires` | _string_ |  false  |  | The name of the cookie used to store the OAuth expires value.<br />If not specified, defaults to "OauthExpires-<suffix>", see the "suffix" field. |
| `oauthHmac` | _string_ |  false  |  | The name of the cookie used to store the OAuth HMAC value.<br />If not specified, defaults to "OauthHMAC-<suffix>", see the "suffix" field. |
| `idToken` | _string_ |  false  |  | The name of the cookie used to store the IdToken in the<br />[Authentication Request](https://openid.net/specs/openid-connect-core-1_0.html#AuthRequest).<br />If not specified, defaults to "IdToken-<suffix>", see the "suffix" field. |
| `refreshToken` | _string_ |  false  |  | The name of the cookie used to store the RefreshToken.<br />If not specified, defaults to "RefreshToken-<suffix>", see the "suffix" field. |
| `oauthNonce` | _string_ |  false  |  | The name of the cookie used to store the OAuth nonce value.<br />If not specified, defaults to "OauthNonce-<suffix>", see the "suffix" field. |
| `codeVerifier` | _string_ |  false  |  | The name of the cookie used to store the PKCE code verifier.<br />If not specified, defaults to "CodeVerifier-<suffix>", see the "suffix" field. |


#### OIDCDenyRedirect



OIDCDenyRedirect defines headers to match against the request to deny redirect to the OIDC Provider.

_Appears in:_
- [OIDC](#oidc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `headers` | _[OIDCDenyRedirectHeader](#oidcdenyredirectheader) array_ |  true  |  | Defines the headers to match against the request to deny redirect to the OIDC Provider. |


#### OIDCDenyRedirectHeader



OIDCDenyRedirectHeader defines how a header is matched

_Appears in:_
- [OIDCDenyRedirect](#oidcdenyredirect)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Specifies the name of the header in the request. |
| `type` | _[StringMatchType](#stringmatchtype)_ |  false  | Exact | Type specifies how to match against a string. |
| `value` | _string_ |  true  |  | Value specifies the string value that the match must have. |


#### OIDCPostLogoutRedirect



OIDCPostLogoutRedirect configures the `post_logout_redirect_uri` parameter used in OIDC
[RP-Initiated Logout](https://openid.net/specs/openid-connect-rpinitiated-1_0.html) requests.

At least one of uri or disabled must be set, and uri cannot be set when disabled is true.

_Appears in:_
- [OIDC](#oidc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `uri` | _string_ |  false  |  | URI is sent as the `post_logout_redirect_uri` parameter to the OIDC Provider's end session<br />endpoint. The provider redirects the user to this URI after the logout completes, so it<br />usually must be pre-registered for the client with the provider.<br />The URI may contain the Envoy "%REQ(header)%"<br />[command operator](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators)<br />to build the URI from the request, for example<br />"%REQ(x-forwarded-proto)%://%REQ(:authority)%/loggedout". Envoy Gateway accepts only that<br />operator here, since it is the only one meaningful in a URI derived from the request, and<br />rejects any other so that a typo surfaces on this policy instead of being rejected by Envoy<br />as an invalid configuration. A literal percent is written as "%%".<br />The scheme must be http, https, or a "%REQ(header)%" command operator. The URI is<br />percent-encoded automatically when the logout URL is built, so do not pre-encode it. |
| `disabled` | _boolean_ |  false  |  | Disabled omits the `post_logout_redirect_uri` parameter from the logout request entirely.<br />Use this when the OIDC Provider rejects unregistered post logout redirect URIs and you do<br />not need the user redirected back after the logout completes. In that case the user is left<br />on a page controlled by the provider.<br />Setting this to false is equivalent to leaving disabled unset. |


#### OIDCProvider



OIDCProvider defines the OIDC Provider configuration.

BackendRefs is used to specify the address of the OIDC Provider.
If the BackendRefs is not specified, The host and port of the OIDC Provider's token endpoint
will be used as the address of the OIDC Provider.

TLS configuration can be specified in a BackendTLSConfig resource and target the BackendRefs.

Other settings for the connection to the OIDC Provider can be specified in the BackendSettings resource.

_Appears in:_
- [OIDC](#oidc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `issuer` | _string_ |  true  |  | The OIDC Provider's [issuer identifier](https://openid.net/specs/openid-connect-discovery-1_0.html#IssuerDiscovery).<br />Issuer MUST be a URI RFC 3986 [RFC3986] with a scheme component that MUST<br />be https, a host component, and optionally, port and path components and<br />no query or fragment components. |
| `authorizationEndpoint` | _string_ |  false  |  | The OIDC Provider's [authorization endpoint](https://openid.net/specs/openid-connect-core-1_0.html#AuthorizationEndpoint).<br />If not provided, EG will try to discover it from the provider's [Well-Known Configuration Endpoint](https://openid.net/specs/openid-connect-discovery-1_0.html#ProviderConfigurationResponse). |
| `tokenEndpoint` | _string_ |  false  |  | The OIDC Provider's [token endpoint](https://openid.net/specs/openid-connect-core-1_0.html#TokenEndpoint).<br />If not provided, EG will try to discover it from the provider's [Well-Known Configuration Endpoint](https://openid.net/specs/openid-connect-discovery-1_0.html#ProviderConfigurationResponse). |
| `endSessionEndpoint` | _string_ |  false  |  | The OIDC Provider's [end session endpoint](https://openid.net/specs/openid-connect-core-1_0.html#RPLogout).<br />If the end session endpoint is provided, EG will use it to log out the user from the OIDC Provider when the user accesses the logout path.<br />EG will also try to discover the end session endpoint from the provider's [Well-Known Configuration Endpoint](https://openid.net/specs/openid-connect-discovery-1_0.html#ProviderConfigurationResponse) when authorizationEndpoint or tokenEndpoint is not provided. |


#### OIDCTokenForwarding



OIDCTokenForwarding defines how an OIDC token is forwarded upstream.

_Appears in:_
- [OIDC](#oidc)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `header` | _string_ |  true  |  | Header is the upstream request header that will carry the ID token.<br />It must be a valid HTTP header name. Pseudo-headers (names starting with ":")<br />and the "Host" header are not allowed. |


#### OTelSampler



OTelSampler configures the OpenTelemetry sampler.
Type maps to OTEL_TRACES_SAMPLER.

_Appears in:_
- [OpenTelemetryTracingProvider](#opentelemetrytracingprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[OTelSamplerType](#otelsamplertype)_ |  true  | AlwaysOn | Type is the sampler type. |
| `samplingPercentage` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | SamplingPercentage controls the percentage of traces to sample.<br />Defaults to 100% when not set. |


#### OTelSamplerType

_Underlying type:_ _string_

OTelSamplerType specifies the sampler type.
Values correspond to the OTEL_TRACES_SAMPLER environment variable.

_Appears in:_
- [OTelSampler](#otelsampler)

| Value | Description |
| ----- | ----------- |
| `AlwaysOn` | OTelSamplerTypeAlwaysOn exports all spans.<br /> | 
| `AlwaysOff` | OTelSamplerTypeAlwaysOff drops all spans.<br /> | 
| `TraceIdRatio` | OTelSamplerTypeTraceIDRatio exports a percentage of spans based on trace ID.<br /> | 
| `ParentBasedAlwaysOn` | OTelSamplerTypeParentBasedAlwaysOn respects the parent span's sampling decision, sampling when no parent exists.<br /> | 
| `ParentBasedAlwaysOff` | OTelSamplerTypeParentBasedAlwaysOff respects the parent span's sampling decision, dropping when no parent exists.<br /> | 
| `ParentBasedTraceIdRatio` | OTelSamplerTypeParentBasedTraceIDRatio respects the parent span's sampling decision, using trace ID ratio when no parent exists.<br /> | 


#### OpenTelemetryEnvoyProxyAccessLog



OpenTelemetryEnvoyProxyAccessLog defines the OpenTelemetry access log sink.

_Appears in:_
- [ProxyAccessLogSink](#proxyaccesslogsink)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `host` | _string_ |  false  |  | Host define the extension service hostname.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `port` | _integer_ |  false  | 4317 | Port defines the port the extension service is exposed on.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `resources` | _object (keys:string, values:string)_ |  false  |  | Resources is a set of labels that describe the source of a log entry, including envoy node info.<br />It's recommended to follow [semantic conventions](https://opentelemetry.io/docs/reference/specification/resource/semantic_conventions/).<br />Deprecated: Use ResourceAttributes instead. |
| `resourceAttributes` | _object (keys:string, values:string)_ |  false  |  | ResourceAttributes is a set of labels that describe the source of a log entry, including envoy node info.<br />It's recommended to follow [semantic conventions](https://opentelemetry.io/docs/reference/specification/resource/semantic_conventions/). |
| `headers` | _[HTTPHeader](#httpheader) array_ |  false  |  | Headers is a list of additional headers to send with OTLP export requests.<br />These headers are added as gRPC initial metadata for the OTLP gRPC service. |


#### OpenTelemetryTracingProvider



OpenTelemetryTracingProvider defines the OpenTelemetry tracing provider configuration.

_Appears in:_
- [TracingProvider](#tracingprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `headers` | _[HTTPHeader](#httpheader) array_ |  false  |  | Headers is a list of additional headers to send with OTLP export requests.<br />These headers are added as gRPC initial metadata for the OTLP gRPC service. |
| `resourceAttributes` | _object (keys:string, values:string)_ |  false  |  | ResourceAttributes is a set of labels that describe the source of traces.<br />It's recommended to follow semantic conventions: https://opentelemetry.io/docs/reference/specification/resource/semantic_conventions/ |
| `sampler` | _[OTelSampler](#otelsampler)_ |  false  |  | Sampler controls whether spans are exported. |


#### Operation



Operation specifies the operation of a request.

_Appears in:_
- [AuthorizationRule](#authorizationrule)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `methods` | _[HTTPMethod](#httpmethod) array_ |  false  |  | Methods are the HTTP methods of the request.<br />If multiple methods are specified, all specified methods are allowed or denied, based on the action of the rule. |
| `path` | _[PathMatch](#pathmatch)_ |  false  |  | Path is the HTTP path of the request.<br />Support Exact, PathPrefix and RegularExpression match types. |


#### Origin

_Underlying type:_ _string_

Origin is defined by the scheme (protocol), hostname (domain), and port of
the URL used to access it. The hostname can be "precise" which is just the
domain name or "wildcard" which is a domain name prefixed with a single
wildcard label such as "*.example.com".
In addition to that a single wildcard (with or without scheme) can be
configured to match any origin.

For example, the following are valid origins:
- https://foo.example.com
- https://*.example.com
- http://foo.example.com:8080
- http://*.example.com:8080
- https://*
- moz-extension://example.com
- foo://*.example.com:8080

_Appears in:_
- [CORS](#cors)
- [CSRF](#csrf)



#### OtherSANMatch





_Appears in:_
- [SubjectAltNames](#subjectaltnames)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `oid` | _string_ |  true  |  | OID Value |
| `type` | _[StringMatchType](#stringmatchtype)_ |  false  | Exact | Type specifies how to match against a string. |
| `value` | _string_ |  true  |  | Value specifies the string value that the match must have. |


#### OutOfBandReporting



OutOfBandReporting configures out-of-band ORCA load reporting for the
BackendUtilization load balancer.

_Appears in:_
- [BackendUtilization](#backendutilization)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `reportingPeriod` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | ReportingPeriod is how often Envoy requests load reports from the server.<br />Must be greater than 0. Defaults to 10s. |
| `port` | _integer_ |  false  |  | Port overrides the port used for the OutOfBand reporting connection, e.g. to<br />reach a separate reporting sidecar. Defaults to the endpoint's port. |
| `authority` | _string_ |  false  |  | Authority overrides the :authority header on the OutOfBand gRPC stream.<br />If unset, Envoy uses the endpoint hostname, then the dialed address, then<br />the cluster name. |


#### PassiveHealthCheck



PassiveHealthCheck defines the configuration for passive health checks in the context of Envoy's Outlier Detection,
see https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/upstream/outlier

_Appears in:_
- [HealthCheck](#healthcheck)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `splitExternalLocalOriginErrors` | _boolean_ |  false  | false | SplitExternalLocalOriginErrors enables splitting of errors between external and local origin. |
| `interval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  | 3s | Interval defines the time between passive health checks. |
| `consecutiveLocalOriginFailures` | _integer_ |  false  | 5 | ConsecutiveLocalOriginFailures sets the number of consecutive local origin failures triggering ejection.<br />Parameter takes effect only when split_external_local_origin_errors is set to true. |
| `consecutiveGatewayErrors` | _integer_ |  false  |  | ConsecutiveGatewayErrors sets the number of consecutive gateway errors triggering ejection. |
| `consecutive5XxErrors` | _integer_ |  false  | 5 | Consecutive5xxErrors sets the number of consecutive 5xx errors triggering ejection. |
| `baseEjectionTime` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  | 30s | BaseEjectionTime defines the base duration for which a host will be ejected on consecutive failures. |
| `maxEjectionPercent` | _integer_ |  false  | 10 | MaxEjectionPercent sets the maximum percentage of hosts in a cluster that can be ejected. |
| `failurePercentageThreshold` | _integer_ |  false  |  | FailurePercentageThreshold sets the failure percentage threshold for outlier detection.<br />If the failure percentage of a given host is greater than or equal to this value, it will be ejected.<br />Defaults to 85. |
| `alwaysEjectOneEndpoint` | _boolean_ |  false  | false | AlwaysEjectOneEndpoint defines whether at least one host should be ejected,<br />regardless of MaxEjectionPercent. |


#### PathEscapedSlashAction

_Underlying type:_ _string_

PathEscapedSlashAction determines the action for requests that contain %2F, %2f, %5C, or %5c
sequences in the URI path.

_Appears in:_
- [PathSettings](#pathsettings)

| Value | Description |
| ----- | ----------- |
| `KeepUnchanged` | KeepUnchangedAction keeps escaped slashes as they arrive without changes<br /> | 
| `RejectRequest` | RejectRequestAction rejects client requests containing escaped slashes<br />with a 400 status. gRPC requests will be rejected with the INTERNAL (13)<br />error code.<br />The "httpN.downstream_rq_failed_path_normalization" counter is incremented<br />for each rejected request.<br /> | 
| `UnescapeAndRedirect` | UnescapeAndRedirect unescapes %2F and %5C sequences and redirects to the new path<br />if these sequences were present.<br />Redirect occurs after path normalization and merge slashes transformations if<br />they were configured. gRPC requests will be rejected with the INTERNAL (13)<br />error code.<br />This option minimizes possibility of path confusion exploits by forcing request<br />with unescaped slashes to traverse all parties: downstream client, intermediate<br />proxies, Envoy and upstream server.<br />The “httpN.downstream_rq_redirected_with_normalized_path” counter is incremented<br />for each redirected request.<br /> | 
| `UnescapeAndForward` | UnescapeAndForward unescapes %2F and %5C sequences and forwards the request.<br />Note: this option should not be enabled if intermediaries perform path based access<br />control as it may lead to path confusion vulnerabilities.<br /> | 


#### PathMatch



PathMatch defines the matching criteria for the HTTP path of a request.

_Appears in:_
- [Operation](#operation)
- [RateLimitSelectCondition](#ratelimitselectcondition)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[PathMatchType](#pathmatchtype)_ |  false  | PathPrefix | Type specifies how to match against the value of the path. |
| `value` | _string_ |  true  | / | Value specifies the HTTP path. |
| `invert` | _boolean_ |  false  | false | Invert specifies whether the value match result will be inverted. |


#### PathSettings



PathSettings provides settings that managing how the incoming path set by clients is handled.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `escapedSlashesAction` | _[PathEscapedSlashAction](#pathescapedslashaction)_ |  false  |  | EscapedSlashesAction determines how %2f, %2F, %5c, or %5C sequences in the path URI<br />should be handled.<br />The default is UnescapeAndRedirect. |
| `disableMergeSlashes` | _boolean_ |  false  |  | DisableMergeSlashes allows disabling the default configuration of merging adjacent<br />slashes in the path.<br />Note that slash merging is not part of the HTTP spec and is provided for convenience. |


#### PerEndpointCircuitBreakers



PerEndpointCircuitBreakers defines Circuit Breakers that will apply per-endpoint for an upstream cluster

_Appears in:_
- [CircuitBreaker](#circuitbreaker)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `maxConnections` | _integer_ |  false  | 1024 | MaxConnections configures the maximum number of connections that Envoy will establish per-endpoint to the referenced backend defined within a xRoute rule. |


#### PerRetryPolicy





_Appears in:_
- [Retry](#retry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `timeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | Timeout is the timeout per retry attempt. |
| `backOff` | _[BackOffPolicy](#backoffpolicy)_ |  false  |  | Backoff is the backoff policy to be applied per retry attempt. gateway uses a fully jittered exponential<br />back-off algorithm for retries. For additional details,<br />see https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/router_filter#config-http-filters-router-x-envoy-max-retries |


#### PodMetadataConfig



PodMetadataConfig configures the metadata included from the backing Pod.
An empty configuration includes the Pod name and namespace.

_Appears in:_
- [ProxyXDSEndpointMetadata](#proxyxdsendpointmetadata)



#### PolicyTargetReferences





_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `targetRef` | _[LocalPolicyTargetReferenceWithSectionName](#localpolicytargetreferencewithsectionname)_ |  true  |  | TargetRef is the name of the resource this policy is being attached to.<br />This policy and the TargetRef MUST be in the same namespace for this<br />Policy to have effect<br />Deprecated: use targetRefs/targetSelectors instead. This field will be removed in v1.11. |
| `targetRefs` | _LocalPolicyTargetReferenceWithSectionName array_ |  true  |  | TargetRefs are the names of the Gateway resources this policy<br />is being attached to. |
| `targetSelectors` | _[TargetSelector](#targetselector) array_ |  true  |  | TargetSelectors allow targeting resources for this policy based on labels |


#### PreconnectPolicy



Preconnect configures proactive upstream connections to avoid
connection establishment overhead and reduce latency.

_Appears in:_
- [BackendConnection](#backendconnection)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `perEndpointPercent` | _integer_ |  false  |  | PerEndpointPercent configures how many additional connections to maintain per<br />upstream endpoint, useful for high-QPS or latency sensitive services. Expressed as a<br />percentage of the connections required by active streams<br />(e.g. 100 = preconnect disabled, 105 = 1.05x connections per-endpoint, 200 = 2.00×).<br />Allowed value range is between 100-300. When both PerEndpointPercent and<br />PredictivePercent are set, Envoy ensures both are satisfied (max of the two). |
| `predictivePercent` | _integer_ |  false  |  | PredictivePercent configures how many additional connections to maintain<br />across the cluster by anticipating which upstream endpoint the load balancer<br />will select next, useful for low-QPS services. Relies on deterministic<br />loadbalancing and is only supported with Random or RoundRobin.<br />Expressed as a percentage of the connections required by active streams<br />(e.g. 100 = 1.0 (no preconnect), 105 = 1.05× connections across the cluster, 200 = 2.00×).<br />Minimum allowed value is 100. When both PerEndpointPercent and PredictivePercent are<br />set Envoy ensures both are satisfied per host (max of the two). |


#### PreferLocalZone



PreferLocalZone configures zone-aware routing to prefer sending traffic to the local locality zone.

_Appears in:_
- [ZoneAware](#zoneaware)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `force` | _[ForceLocalZone](#forcelocalzone)_ |  false  |  | ForceLocalZone defines override configuration for forcing all traffic to stay within the local zone instead of the default behavior<br />which maintains equal distribution among upstream endpoints while sending as much traffic as possible locally. |
| `minEndpointsThreshold` | _integer_ |  false  |  | MinEndpointsThreshold is the minimum number of total upstream endpoints across all zones required to enable zone-aware routing. |
| `percentageEnabled` | _integer_ |  false  |  | Configures percentage of requests that will be considered for zone aware routing if zone aware routing is configured. If not specified, Envoy defaults to 100%. |
| `failTrafficOnPanic` | _boolean_ |  false  |  | FailTrafficOnPanic rejects traffic instead of routing to all endpoints when the<br />cluster is in panic mode. Panic mode is entered when the share of healthy endpoints<br />drops below HealthCheck.PanicThreshold, and by default Envoy then load balances<br />across every endpoint, healthy or not. Setting this to true makes Envoy fail the<br />requests instead, applying backpressure to clients and giving the backend room to<br />recover.<br />Defaults to false. |


#### Principal



Principal specifies the client identity of a request.
A client identity can be a client IP, a JWT claim, username from the Authorization header,
or any other identity that can be extracted from a custom header.
If there are multiple principal types, all principals must match for the rule to match.

_Appears in:_
- [AuthorizationRule](#authorizationrule)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `clientCIDRs` | _[CIDR](#cidr) array_ |  false  |  | ClientCIDRs are the IP CIDR ranges of the client.<br />Valid examples are "192.168.1.0/24" or "2001:db8::/64"<br />If multiple CIDR ranges are specified, one of the CIDR ranges must match<br />the client IP for the rule to match.<br />The client IP is inferred from the X-Forwarded-For header, a custom header,<br />or the proxy protocol.<br />You can use the `ClientIPDetection` or the `ProxyProtocol` field in<br />the `ClientTrafficPolicy` to configure how the client IP is detected.<br />For TCPRoute and UDPRoute targets (raw L4 traffic), HTTP headers such as<br />X-Forwarded-For are not available. The client IP is obtained from the<br />TCP connection's peer address, or from the source address of the UDP<br />datagram. If intermediaries (load balancers, NAT) terminate or proxy the<br />traffic, the original client IP will only be available if the<br />intermediary preserves the source address (for example by enabling the<br />PROXY protocol or avoiding SNAT). Note that the PROXY protocol is not<br />available on the UDP path, so a UDPRoute target relies entirely on the<br />datagram source address being preserved. Ensure your L4 proxy is<br />configured to preserve the source IP to enable correct client-IP<br />matching for TCPRoute and UDPRoute targets. |
| `jwt` | _[JWTPrincipal](#jwtprincipal)_ |  false  |  | JWT authorize the request based on the JWT claims and scopes.<br />Note: in order to use JWT claims for authorization, you must configure the<br />JWT authentication in the same `SecurityPolicy`. |
| `headers` | _[AuthorizationHeaderMatch](#authorizationheadermatch) array_ |  false  |  | Headers authorize the request based on user identity extracted from custom headers.<br />If multiple headers are specified, all headers must match for the rule to match. |
| `clientIPGeoLocations` | _[ClientIPGeoLocation](#clientipgeolocation) array_ |  false  |  | ClientIPGeoLocations authorizes the request based on geolocation metadata derived from the client IP.<br />This field is supported for HTTPRoute and GRPCRoute authorization.<br />It is not supported for TCPRoute or UDPRoute targets.<br />If multiple entries are specified,  one of the ClientIPGeoLocation entries must match for the rule to match.<br />The client IP is inferred from the X-Forwarded-For header, a custom header, or the<br />direct downstream connection source address (the TCP peer of the connection terminated by Envoy).<br />You can use the `ClientIPDetection` field in the `ClientTrafficPolicy` to configure the client IP detection. |


#### ProcessingModeOptions



ProcessingModeOptions defines if headers or body should be processed by the external service
and which attributes are sent to the processor

_Appears in:_
- [ExtProcProcessingMode](#extprocprocessingmode)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `body` | _[ExtProcBodyProcessingMode](#extprocbodyprocessingmode)_ |  false  |  | Defines body processing mode |
| `attributes` | _string array_ |  false  |  | Defines which attributes are sent to the external processor. Envoy Gateway currently<br />supports only the following attribute prefixes: connection, source, destination,<br />request, response, upstream and xds.route.<br />https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/advanced/attributes |


#### ProtoDescriptor



ProtoDescriptor defines where to find the protobuf descriptor set.

_Appears in:_
- [GRPCJSONTranscoder](#grpcjsontranscoder)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `valueRef` | _[LocalObjectReference](#localobjectreference)_ |  true  |  | ValueRef references a ConfigMap in the same namespace that holds the descriptor set.<br />The descriptor set is read from the `proto-descriptor` key, either in `binaryData`<br />or in `data`, where it can be base64-encoded. If the ConfigMap has no `data` and only<br />one `binaryData` entry, that entry is used.<br />The descriptor set must include all the imported files. It can be generated with<br />`protoc --include_imports --descriptor_set_out=...`. |


#### ProtocolUpgradeConfig



ProtocolUpgradeConfig specifies the configuration for protocol upgrades.

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _string_ |  true  |  | Type is the case-insensitive type of protocol upgrade.<br />e.g. `websocket`, `CONNECT`, `spdy/3.1` etc. |
| `connect` | _[ConnectConfig](#connectconfig)_ |  false  |  | Connect specifies the configuration for the CONNECT config.<br />This is allowed only when type is CONNECT. |


#### ProviderType

_Underlying type:_ _string_

ProviderType defines the types of providers supported by Envoy Gateway.

_Appears in:_
- [EnvoyGatewayProvider](#envoygatewayprovider)

| Value | Description |
| ----- | ----------- |
| `Kubernetes` | ProviderTypeKubernetes defines the "Kubernetes" provider.<br /> | 
| `Custom` | ProviderTypeCustom defines the "Custom" provider.<br /> | 


#### ProxyAccessLog





_Appears in:_
- [ProxyTelemetry](#proxytelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `disable` | _boolean_ |  false  |  | Disable disables access logging for managed proxies if set to true. |
| `settings` | _[ProxyAccessLogSetting](#proxyaccesslogsetting) array_ |  false  |  | Settings defines accesslog settings for managed proxies.<br />If unspecified, will send default format to stdout. |


#### ProxyAccessLogFormat



ProxyAccessLogFormat defines the format of accesslog.
By default, accesslogs are written to standard output.

_Appears in:_
- [ProxyAccessLogSetting](#proxyaccesslogsetting)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ProxyAccessLogFormatType](#proxyaccesslogformattype)_ |  false  |  | Type defines the type of accesslog format.<br />When unset, both text and json can be specified. |
| `text` | _string_ |  false  |  | Text defines the text accesslog format, following Envoy accesslog formatting,<br />It's required when the format type is "Text".<br />Envoy [command operators](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators) may be used in the format.<br />The [format string documentation](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#config-access-log-format-strings) provides more information. |
| `json` | _object (keys:string, values:string)_ |  false  |  | JSON is additional attributes that describe the specific event occurrence.<br />Structured format for the envoy access logs. Envoy [command operators](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators)<br />can be used as values for fields within the Struct.<br />It's required when the format type is "JSON". |


#### ProxyAccessLogFormatType

_Underlying type:_ _string_



_Appears in:_
- [ProxyAccessLogFormat](#proxyaccesslogformat)

| Value | Description |
| ----- | ----------- |
| `Text` | ProxyAccessLogFormatTypeText defines the text accesslog format.<br /> | 
| `JSON` | ProxyAccessLogFormatTypeJSON defines the JSON accesslog format.<br /> | 


#### ProxyAccessLogSetting





_Appears in:_
- [ProxyAccessLog](#proxyaccesslog)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `format` | _[ProxyAccessLogFormat](#proxyaccesslogformat)_ |  false  |  | Format defines the format of accesslog.<br />This will be ignored if sink type is ALS. |
| `matches` | _string array_ |  true  |  | Matches defines the match conditions for accesslog in CEL expression.<br />An accesslog will be emitted only when one or more match conditions are evaluated to true.<br />Invalid [CEL](https://www.envoyproxy.io/docs/envoy/latest/xds/type/v3/cel.proto.html#common-expression-language-cel-proto) expressions will be ignored. |
| `sinks` | _[ProxyAccessLogSink](#proxyaccesslogsink) array_ |  true  |  | Sinks defines the sinks of accesslog. |
| `type` | _[ProxyAccessLogType](#proxyaccesslogtype)_ |  false  |  | Type defines the component emitting the accesslog, such as Listener and Route.<br />If type not defined, the setting would apply to:<br />(1) All Routes.<br />(2) Listeners if and only if Envoy does not find a matching route for a request.<br />If type is defined, the accesslog settings would apply to the relevant component (as-is). |


#### ProxyAccessLogSink



ProxyAccessLogSink defines the sink of accesslog.

_Appears in:_
- [ProxyAccessLogSetting](#proxyaccesslogsetting)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ProxyAccessLogSinkType](#proxyaccesslogsinktype)_ |  true  |  | Type defines the type of accesslog sink. |
| `als` | _[ALSEnvoyProxyAccessLog](#alsenvoyproxyaccesslog)_ |  false  |  | ALS defines the gRPC Access Log Service (ALS) sink. |
| `file` | _[FileEnvoyProxyAccessLog](#fileenvoyproxyaccesslog)_ |  false  |  | File defines the file accesslog sink. |
| `openTelemetry` | _[OpenTelemetryEnvoyProxyAccessLog](#opentelemetryenvoyproxyaccesslog)_ |  false  |  | OpenTelemetry defines the OpenTelemetry accesslog sink. |


#### ProxyAccessLogSinkType

_Underlying type:_ _string_



_Appears in:_
- [ProxyAccessLogSink](#proxyaccesslogsink)

| Value | Description |
| ----- | ----------- |
| `ALS` | ProxyAccessLogSinkTypeALS defines the gRPC Access Log Service (ALS) sink.<br />The service must implement the Envoy gRPC Access Log Service streaming API:<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/service/accesslog/v3/als.proto<br /> | 
| `File` | ProxyAccessLogSinkTypeFile defines the file accesslog sink.<br /> | 
| `OpenTelemetry` | ProxyAccessLogSinkTypeOpenTelemetry defines the OpenTelemetry accesslog sink.<br />When the provider is Kubernetes, EnvoyGateway always sends `k8s.namespace.name`<br />and `k8s.pod.name` as additional attributes.<br /> | 


#### ProxyAccessLogType

_Underlying type:_ _string_



_Appears in:_
- [ProxyAccessLogSetting](#proxyaccesslogsetting)

| Value | Description |
| ----- | ----------- |
| `Listener` | ProxyAccessLogTypeListener defines the accesslog for Listeners.<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/listener/v3/listener.proto#envoy-v3-api-field-config-listener-v3-listener-access-log<br /> | 
| `Route` | ProxyAccessLogTypeRoute defines the accesslog for HTTP, GRPC, UDP and TCP Routes.<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/udp/udp_proxy/v3/udp_proxy.proto#envoy-v3-api-field-extensions-filters-udp-udp-proxy-v3-udpproxyconfig-access-log<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/network/tcp_proxy/v3/tcp_proxy.proto#envoy-v3-api-field-extensions-filters-network-tcp-proxy-v3-tcpproxy-access-log<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/network/http_connection_manager/v3/http_connection_manager.proto#envoy-v3-api-field-extensions-filters-network-http-connection-manager-v3-httpconnectionmanager-access-log<br /> | 
| `Upstream` | ProxyAccessLogTypeUpstream defines the accesslog for upstream.<br /> | 


#### ProxyBootstrap



ProxyBootstrap defines Envoy Bootstrap configuration.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[BootstrapType](#bootstraptype)_ |  false  | Replace | Type is the type of the bootstrap configuration, it should be either **Replace**,  **Merge**, or **JSONPatch**.<br />If unspecified, it defaults to Replace. |
| `value` | _string_ |  false  |  | Value is a YAML string of the bootstrap. |
| `jsonPatches` | _[JSONPatchOperation](#jsonpatchoperation) array_ |  true  |  | JSONPatches is an array of JSONPatches to be applied to the default bootstrap. Patches are<br />applied in the order in which they are defined. |


#### ProxyHealthCheckLog



ProxyHealthCheckLog configures Envoy health check event logging.
Health check events (state transitions, failures, successes) are emitted
to each configured sink.

See the Envoy health check API reference for details on the underlying fields:
https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/health_check.proto

_Appears in:_
- [ActiveHealthCheck](#activehealthcheck)
- [ProxyTelemetry](#proxytelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `sinks` | _[ProxyHealthCheckLogSink](#proxyhealthchecklogsink) array_ |  false  |  | Sinks defines where health check events are written.<br />When omitted, events are written to /dev/stdout. |
| `matches` | _[ProxyHealthCheckLogEventType](#proxyhealthchecklogeventtype) array_ |  false  |  | Matches defines which health check probe outcomes produce a log entry.<br />When omitted or empty, all events are logged.<br />Each value must be unique. Multiple values are ORed. If any failure type is<br />specified then a success type must also be specified, and vice versa. |


#### ProxyHealthCheckLogEventType

_Underlying type:_ _string_

ProxyHealthCheckLogEventType specifies which health check probe outcomes produce a log entry.

_Appears in:_
- [ProxyHealthCheckLog](#proxyhealthchecklog)

| Value | Description |
| ----- | ----------- |
| `Failure` | ProxyHealthCheckLogEventTypeFailure logs every failed probe regardless of<br />the host's current health state (Envoy's always_log_health_check_failures=true).<br /> | 
| `FailureSeriesStart` | ProxyHealthCheckLogEventTypeFailureSeriesStart logs only the first failed probe<br />of a consecutive failure run — the probe that starts a potential healthy→unhealthy<br />transition, regardless of whether unhealthyThreshold is ultimately reached<br />(Envoy's always_log_health_check_failures=false).<br /> | 
| `Success` | ProxyHealthCheckLogEventTypeSuccess logs every successful probe regardless<br />of the host's current health state (Envoy's always_log_health_check_success=true).<br /> | 
| `HealthyTransition` | ProxyHealthCheckLogEventTypeHealthyTransition logs the first successful probe of<br />a consecutive success run AND when the host reaches the healthy threshold and<br />transitions back to healthy (Envoy's always_log_health_check_success=false).<br /> | 


#### ProxyHealthCheckLogSink



ProxyHealthCheckLogSink defines a destination for health check event logs.

_Appears in:_
- [ProxyHealthCheckLog](#proxyhealthchecklog)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[ProxyHealthCheckLogSinkType](#proxyhealthchecklogsinktype)_ |  true  |  | Type defines the type of sink. |
| `file` | _[FileEnvoyProxyHealthCheckLog](#fileenvoyproxyhealthchecklog)_ |  false  |  | File defines the file sink configuration.<br />Required when type is File. |


#### ProxyHealthCheckLogSinkType

_Underlying type:_ _string_

ProxyHealthCheckLogSinkType is the type of a ProxyHealthCheckLog sink.

_Appears in:_
- [ProxyHealthCheckLogSink](#proxyhealthchecklogsink)

| Value | Description |
| ----- | ----------- |
| `File` | ProxyHealthCheckLogSinkTypeFile writes health check events as JSON to a local file.<br /> | 


#### ProxyLogComponent

_Underlying type:_ _string_

ProxyLogComponent defines a component that supports a configured logging level.

_Appears in:_
- [ProxyLogging](#proxylogging)

| Value | Description |
| ----- | ----------- |
| `default` | LogComponentDefault defines the default logging component.<br />See more details: https://www.envoyproxy.io/docs/envoy/latest/operations/cli#cmdoption-l<br /> | 
| `upstream` | LogComponentUpstream defines the "upstream" logging component.<br /> | 
| `http` | LogComponentHTTP defines the "http" logging component.<br /> | 
| `connection` | LogComponentConnection defines the "connection" logging component.<br /> | 
| `admin` | LogComponentAdmin defines the "admin" logging component.<br /> | 
| `client` | LogComponentClient defines the "client" logging component.<br /> | 
| `filter` | LogComponentFilter defines the "filter" logging component.<br /> | 
| `main` | LogComponentMain defines the "main" logging component.<br /> | 
| `router` | LogComponentRouter defines the "router" logging component.<br /> | 
| `runtime` | LogComponentRuntime defines the "runtime" logging component.<br /> | 


#### ProxyLogging



ProxyLogging defines logging parameters for managed proxies.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `level` | _object (keys:[ProxyLogComponent](#proxylogcomponent), values:[LogLevel](#loglevel))_ |  true  | \{ default:warn \} | Level is a map of logging level per component, where the component is the key<br />and the log level is the value. If unspecified, defaults to "default: warn". |


#### ProxyMetricSink



ProxyMetricSink defines the sink of metrics.
Default metrics sink is OpenTelemetry.

_Appears in:_
- [ProxyMetrics](#proxymetrics)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[MetricSinkType](#metricsinktype)_ |  true  | OpenTelemetry | Type defines the metric sink type.<br />EG currently only supports OpenTelemetry. |
| `openTelemetry` | _[ProxyOpenTelemetrySink](#proxyopentelemetrysink)_ |  false  |  | OpenTelemetry defines the configuration for OpenTelemetry sink.<br />It's required if the sink type is OpenTelemetry. |


#### ProxyMetrics





_Appears in:_
- [ProxyTelemetry](#proxytelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `prometheus` | _[ProxyPrometheusProvider](#proxyprometheusprovider)_ |  true  |  | Prometheus defines the configuration for Admin endpoint `/stats/prometheus`. |
| `sinks` | _[ProxyMetricSink](#proxymetricsink) array_ |  true  |  | Sinks defines the metric sinks where metrics are sent to. |
| `matches` | _[StringMatch](#stringmatch) array_ |  true  |  | Matches defines configuration for selecting specific metrics instead of generating all metrics stats<br />that are enabled by default. This helps reduce CPU and memory overhead in Envoy, but eliminating some stats<br />may after critical functionality. Here are the stats that we strongly recommend not disabling:<br />`cluster_manager.warming_clusters`, `cluster.<cluster_name>.membership_total`,`cluster.<cluster_name>.membership_healthy`,<br />`cluster.<cluster_name>.membership_degraded`，reference  https://github.com/envoyproxy/envoy/issues/9856,<br />https://github.com/envoyproxy/envoy/issues/14610 |
| `enableVirtualHostStats` | _boolean_ |  false  |  | EnableVirtualHostStats enables envoy stat metrics for virtual hosts. |
| `enablePerEndpointStats` | _boolean_ |  false  |  | EnablePerEndpointStats enables per endpoint envoy stats metrics.<br />Please use with caution. |
| `enableRequestResponseSizesStats` | _boolean_ |  false  |  | EnableRequestResponseSizesStats enables publishing of histograms tracking header and body sizes of requests and responses. |
| `enableCircuitBreakerRemainingStats` | _boolean_ |  false  |  | EnableCircuitBreakerRemainingStats enables Envoy's circuit breaker `remaining_*` gauges,<br />which expose the number of resources remaining before each circuit breaker opens.<br />Enabling this adds 5 additional gauges per cluster, see:<br />https://www.envoyproxy.io/docs/envoy/latest/configuration/upstream/cluster_manager/cluster_stats#circuit-breakers-statistics |
| `enableGRPCStats` | _boolean_ |  false  |  | EnableGRPCStats enables the gRPC stats filter on listeners.<br />This is enabled by default for GRPCRoute and opt-in for HTTPRoute.<br />In general, gRPC traffic should be handled via GRPCRoute, but there are cases where<br />users want to route gRPC using HTTPRoute for its richer matching capabilities.<br />Therefore, we enable this behavior only when it is explicitly opted in. |
| `clusterStatName` | _string_ |  false  |  | ClusterStatName defines the value of cluster alt_stat_name, determining how cluster stats are named.<br />For more details, see envoy docs: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto.html<br />The supported operators for this pattern are:<br />`%ROUTE_NAME%`: name of Gateway API xRoute resource<br />`%ROUTE_NAMESPACE%`: namespace of Gateway API xRoute resource<br />`%ROUTE_KIND%`: kind of Gateway API xRoute resource<br />`%ROUTE_RULE_NAME%`: name of the Gateway API xRoute section<br />`%ROUTE_RULE_NUMBER%`: name of the Gateway API xRoute section<br />`%BACKEND_REFS%`: names of all backends referenced in `<NAMESPACE>/<NAME>\|<NAMESPACE>/<NAME>\|...` format<br />Only xDS Clusters created for HTTPRoute and GRPCRoute are currently supported.<br />A cluster shared by several routes through MergeBackends has no single route, so this<br />pattern isn't applied to it. Its stats are named `<NAMESPACE>/<NAME>` after the backend<br />instead, the value the `%BACKEND_REFS%` operator expands to for a rule with one backendRef.<br />Default: `%ROUTE_KIND%/%ROUTE_NAMESPACE%/%ROUTE_NAME%/rule/%ROUTE_RULE_NUMBER%`<br />Example: `httproute/my-ns/my-route/rule/0` |


#### ProxyOpenTelemetrySink



ProxyOpenTelemetrySink defines the configuration for OpenTelemetry sink.

_Appears in:_
- [ProxyMetricSink](#proxymetricsink)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `host` | _string_ |  false  |  | Host define the service hostname.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `port` | _integer_ |  false  | 4317 | Port defines the port the service is exposed on.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `reportCountersAsDeltas` | _boolean_ |  false  |  | ReportCountersAsDeltas configures the OpenTelemetry sink to report<br />counters as delta temporality instead of cumulative. |
| `reportHistogramsAsDeltas` | _boolean_ |  false  |  | ReportHistogramsAsDeltas configures the OpenTelemetry sink to report<br />histograms as delta temporality instead of cumulative.<br />Required for backends like Elastic that drop cumulative histograms. |
| `prefix` | _string_ |  false  |  | Prefix configures the OpenTelemetry sink to prepend the given prefix to emitted stat names,<br />the full stat name will be `<prefix>.<stat_name>`. |
| `headers` | _[HTTPHeader](#httpheader) array_ |  false  |  | Headers is a list of additional headers to send with OTLP export requests.<br />These headers are added as gRPC initial metadata for the OTLP gRPC service. |
| `resourceAttributes` | _object (keys:string, values:string)_ |  false  |  | ResourceAttributes is a set of labels that describe the source of metrics.<br />It's recommended to follow semantic conventions: https://opentelemetry.io/docs/reference/specification/resource/semantic_conventions/ |


#### ProxyPrometheusProvider





_Appears in:_
- [ProxyMetrics](#proxymetrics)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `disable` | _boolean_ |  true  |  | Disable the Prometheus endpoint. |
| `compression` | _[Compression](#compression)_ |  false  |  | Configure the compression on Prometheus endpoint. Compression is useful in situations when bandwidth is scarce and large payloads can be effectively compressed at the expense of higher CPU load. |


#### ProxyProtocol



ProxyProtocol defines the configuration related to the proxy protocol
when communicating with the backend.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `version` | _[ProxyProtocolVersion](#proxyprotocolversion)_ |  true  |  | Version of ProxyProtocol<br />Valid ProxyProtocolVersion values are<br />"V1"<br />"V2" |


#### ProxyProtocolSettings



ProxyProtocolSettings configures the Proxy Protocol settings. When configured,
the Proxy Protocol header will be interpreted and the Client Address
will be added into the X-Forwarded-For header.
If both EnableProxyProtocol and ProxyProtocol are set, ProxyProtocol takes precedence.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `optional` | _boolean_ |  false  |  | Optional allows requests without a Proxy Protocol header to be proxied.<br />If set to true, the listener will accept requests without a Proxy Protocol header.<br />If set to false, the listener will reject requests without a Proxy Protocol header.<br />If not set, the default behavior is to reject requests without a Proxy Protocol header.<br />Warning: Optional breaks conformance with the specification. Only enable if ALL traffic to the listener comes from a trusted source.<br />For more information on security implications, see haproxy.org/download/2.1/doc/proxy-protocol.txt |
| `forwardProtoConfig` | _[ForwardProtoConfig](#forwardprotoconfig)_ |  false  |  | ForwardProtoConfig infers the x-forwarded-proto header from the PROXY protocol<br />destination port. Only takes effect when PROXY protocol is enabled.<br />This is useful when a Layer 4 load balancer (such as AWS NLB) terminates TLS and<br />forwards traffic to Envoy over PROXY protocol, so that Envoy can set the correct<br />scheme for the forwarded request. |


#### ProxyProtocolVersion

_Underlying type:_ _string_

ProxyProtocolVersion defines the version of the Proxy Protocol to use.

_Appears in:_
- [ProxyProtocol](#proxyprotocol)

| Value | Description |
| ----- | ----------- |
| `V1` | ProxyProtocolVersionV1 is the PROXY protocol version 1 (human readable format).<br /> | 
| `V2` | ProxyProtocolVersionV2 is the PROXY protocol version 2 (binary format).<br /> | 


#### ProxyTelemetry





_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `accessLog` | _[ProxyAccessLog](#proxyaccesslog)_ |  false  |  | AccessLogs defines accesslog parameters for managed proxies.<br />If unspecified, will send default format to stdout. |
| `tracing` | _[ProxyTracing](#proxytracing)_ |  false  |  | Tracing defines tracing configuration for managed proxies.<br />If unspecified, will not send tracing data. |
| `metrics` | _[ProxyMetrics](#proxymetrics)_ |  true  |  | Metrics defines metrics configuration for managed proxies. |
| `requestID` | _[RequestIDSettings](#requestidsettings)_ |  false  |  | RequestID configures Envoy request ID behavior. |
| `healthCheckLog` | _[ProxyHealthCheckLog](#proxyhealthchecklog)_ |  false  |  | HealthCheckLog defines health check event logging for xRoute-backed clusters. |


#### ProxyTracing



ProxyTracing defines the tracing configuration for a proxy.

_Appears in:_
- [ProxyTelemetry](#proxytelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `samplingFraction` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | SamplingFraction represents the fraction of requests that should be<br />selected for tracing if no prior sampling decision has been made. |
| `clientSamplingFraction` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | ClientSamplingFraction represents the fraction of requests that should be<br />selected for tracing when requested by the client.<br />If unspecified, client-forced tracing is disabled by default and users must<br />set this field to opt in. |
| `overallSamplingFraction` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | OverallSamplingFraction represents the fraction of requests that should be<br />selected for tracing after all other sampling checks have been applied. |
| `customTags` | _object (keys:string, values:[CustomTag](#customtag))_ |  false  |  | CustomTags defines the custom tags to add to each span.<br />If provider is kubernetes, pod name and namespace are added by default.<br />Deprecated: Use Tags instead. |
| `tags` | _object (keys:string, values:string)_ |  false  |  | Tags defines the custom tags to add to each span.<br />Envoy [command operators](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators) may be used in the value.<br />The [format string documentation](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#config-access-log-format-strings) provides more information.<br />If provider is kubernetes, pod name and namespace are added by default.<br />Same keys take precedence over CustomTags. |
| `spanName` | _[TracingSpanName](#tracingspanname)_ |  false  |  | SpanName defines the name of the span which will be used for tracing.<br />Envoy [command operators](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators) may be used in the value.<br />The [format string documentation](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#config-access-log-format-strings) provides more information.<br />If not set, the span name is provider specific.<br />e.g. Datadog use `ingress` as the default client span name,<br />and `router <UPSTREAM_CLUSTER> egress` as the server span name. |
| `samplingRate` | _integer_ |  false  |  | SamplingRate controls the rate at which traffic will be<br />selected for tracing if no prior sampling decision has been made.<br />Defaults to 100, valid values [0-100]. 100 indicates 100% sampling.<br />Only one of SamplingRate or SamplingFraction may be specified.<br />If neither field is specified, all requests will be sampled. |
| `provider` | _[TracingProvider](#tracingprovider)_ |  true  |  | Provider defines the tracing provider. |


#### ProxyXDS



ProxyXDS configures xDS resources generated for an EnvoyProxy.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `metadata` | _[ProxyXDSMetadata](#proxyxdsmetadata)_ |  false  |  | Metadata configures the metadata included in xDS resources. |


#### ProxyXDSEndpointMetadata



ProxyXDSEndpointMetadata configures xDS metadata for upstream endpoints.

_Appears in:_
- [ProxyXDSMetadata](#proxyxdsmetadata)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `pod` | _[PodMetadataConfig](#podmetadataconfig)_ |  false  |  | Pod configures Pod metadata for Pod-backed upstream endpoints.<br />Enabling this increases the size of xDS endpoint resources.<br />When omitted, Pod metadata is disabled. |


#### ProxyXDSMetadata



ProxyXDSMetadata configures metadata included in xDS resources.

_Appears in:_
- [ProxyXDS](#proxyxds)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `endpoint` | _[ProxyXDSEndpointMetadata](#proxyxdsendpointmetadata)_ |  false  |  | Endpoint configures metadata included on individual load balancing endpoints. |


#### QueryParam



QueryParam defines the query parameter name hashing configuration for consistent hash based
load balancing.

_Appears in:_
- [ConsistentHash](#consistenthash)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name of the query param to hash. |


#### QueryParamMatch



QueryParamMatch defines the match attributes within the query parameters of the request.

_Appears in:_
- [RateLimitSelectCondition](#ratelimitselectcondition)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[QueryParamMatchType](#queryparammatchtype)_ |  false  | Exact | Type specifies how to match against the value of the query parameter. |
| `name` | _string_ |  true  |  | Name of the query parameter. |
| `value` | _string_ |  false  |  | Value of the query parameter.<br />Do not set this field when Type="Distinct", implying matching on any/all unique<br />values within the query parameter. |
| `invert` | _boolean_ |  false  | false | Invert specifies whether the value match result will be inverted.<br />Do not set this field when Type="Distinct", implying matching on any/all unique<br />values within the query parameter. |


#### QueryParamMatchType

_Underlying type:_ _string_

QueryParamMatchType specifies the semantics of how query parameter values should be compared.
Valid QueryParamMatchType values are "Exact", "RegularExpression", and "Distinct".

_Appears in:_
- [QueryParamMatch](#queryparammatch)

| Value | Description |
| ----- | ----------- |
| `Exact` | QueryParamMatchExact matches the exact value of the Value field against the value of<br />the specified query parameter.<br /> | 
| `RegularExpression` | QueryParamMatchRegularExpression matches a regular expression against the value of the<br />specified query parameter. The regex string must adhere to the syntax documented in<br />https://github.com/google/re2/wiki/Syntax.<br /> | 
| `Distinct` | QueryParamMatchDistinct matches any and all possible unique values encountered in the<br />specified query parameter. Note that each unique value will receive its own rate limit<br />bucket.<br /> | 


#### RateLimit



RateLimit defines the configuration associated with the Rate Limit Service
used for Global Rate Limiting.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backend` | _[RateLimitDatabaseBackend](#ratelimitdatabasebackend)_ |  true  |  | Backend holds the configuration associated with the<br />database backend used by the rate limit service to store<br />state associated with global ratelimiting. |
| `timeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | Timeout specifies the timeout period for the proxy to access the ratelimit server<br />If not set, timeout is 20ms. |
| `failClosed` | _boolean_ |  true  |  | FailClosed is a switch used to control the flow of traffic<br />when the response from the ratelimit server cannot be obtained.<br />If FailClosed is false, let the traffic pass,<br />otherwise, don't let the traffic pass and return 500.<br />If not set, FailClosed is False. |
| `telemetry` | _[RateLimitTelemetry](#ratelimittelemetry)_ |  false  |  | Telemetry defines telemetry configuration for RateLimit. |
| `serviceSettings` | _[ClusterSettings](#clustersettings)_ |  false  |  | ServiceSettings holds configuration for the Envoy cluster that connects the proxies<br />to the rate limit service, such as circuit breakers, timeouts and health checks.<br />The rate limit service is a gRPC (HTTP/2) service reached over mTLS, with no<br />associated route, so NOT all of the ClusterSettings fields are supported here.<br />Fields are supported on a best-effort basis: a field that only applies to routes<br />or to other protocols (e.g. timeout.http.streamIdleTimeout) may have no effect.<br />Envoy Gateway fails to start if any of these known-unsupported fields are set:<br />  - http1, http3 and proxyProtocol: the rate limit service only accepts gRPC over mTLS.<br />  - healthCheck.active of type HTTP: the rate limit service only serves its HTTP<br />    health endpoint in plaintext; use the GRPC or TCP type instead.<br />  - timeout.http.requestTimeout: use RateLimit.Timeout instead.<br />  - loadBalancer of type ConsistentHash: there is no route to compute the hash from. |


#### RateLimitCost





_Appears in:_
- [RateLimitRule](#ratelimitrule)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `request` | _[RateLimitCostSpecifier](#ratelimitcostspecifier)_ |  false  |  | Request specifies the number to reduce the rate limit counters<br />on the request path. If this is not specified, the default behavior<br />is to reduce the rate limit counters by 1.<br />When Envoy receives a request that matches the rule, it tries to reduce the<br />rate limit counters by the specified number. If the counter doesn't have<br />enough capacity, the request is rate limited. |
| `response` | _[RateLimitCostSpecifier](#ratelimitcostspecifier)_ |  false  |  | Response specifies the number to reduce the rate limit counters<br />after the response is sent back to the client or the request stream is closed.<br />The cost is used to reduce the rate limit counters for the matching requests.<br />Since the reduction happens after the request stream is complete, the rate limit<br />won't be enforced for the current request, but for the subsequent matching requests.<br />This is optional and if not specified, the rate limit counters are not reduced<br />on the response path. |
| `refundOnResponse` | _boolean_ |  false  |  | RefundOnResponse gives the request cost back to the counters when the stream is closed<br />instead of consuming another cost. This tracks the number of requests in flight for<br />each descriptor, which can be used to limit concurrency.<br />This is only supported for a Number request cost and HTTP Global Rate Limits. |


#### RateLimitCostFrom

_Underlying type:_ _string_

RateLimitCostFrom specifies the source of the rate limit cost.
Valid RateLimitCostType values are "Number" and "Metadata".

_Appears in:_
- [RateLimitCostSpecifier](#ratelimitcostspecifier)

| Value | Description |
| ----- | ----------- |
| `Number` | RateLimitCostFromNumber specifies the rate limit cost to be a fixed number.<br /> | 
| `Metadata` | RateLimitCostFromMetadata specifies the rate limit cost to be retrieved from the per-request dynamic metadata.<br /> | 


#### RateLimitCostMetadata



RateLimitCostMetadata specifies the filter metadata to retrieve the usage number from.

_Appears in:_
- [RateLimitCostSpecifier](#ratelimitcostspecifier)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `namespace` | _string_ |  true  |  | Namespace is the namespace of the dynamic metadata. |
| `key` | _string_ |  true  |  | Key is the key to retrieve the usage number from the filter metadata. |


#### RateLimitCostSpecifier



RateLimitCostSpecifier specifies where the Envoy retrieves the number to reduce the rate limit counters.

_Appears in:_
- [RateLimitCost](#ratelimitcost)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `from` | _[RateLimitCostFrom](#ratelimitcostfrom)_ |  true  |  | From specifies where to get the rate limit cost. Currently, only "Number" and "Metadata" are supported. |
| `number` | _integer_ |  false  |  | Number specifies the fixed usage number to reduce the rate limit counters.<br />Using zero can be used to only check the rate limit counters without reducing them. |
| `metadata` | _[RateLimitCostMetadata](#ratelimitcostmetadata)_ |  false  |  | Metadata specifies the per-request metadata to retrieve the usage number from. |


#### RateLimitDatabaseBackend



RateLimitDatabaseBackend defines the configuration associated with
the database backend used by the rate limit service.

_Appears in:_
- [RateLimit](#ratelimit)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[RateLimitDatabaseBackendType](#ratelimitdatabasebackendtype)_ |  true  |  | Type is the type of database backend to use. Supported types are:<br />	* Redis: Connects to a Redis database. |
| `redis` | _[RateLimitRedisSettings](#ratelimitredissettings)_ |  false  |  | Redis defines the settings needed to connect to a Redis database. |


#### RateLimitDatabaseBackendType

_Underlying type:_ _string_

RateLimitDatabaseBackendType specifies the types of database backend
to be used by the rate limit service.

_Appears in:_
- [RateLimitDatabaseBackend](#ratelimitdatabasebackend)

| Value | Description |
| ----- | ----------- |
| `Redis` | RedisBackendType uses a redis database for the rate limit service.<br /> | 


#### RateLimitMetrics





_Appears in:_
- [RateLimitTelemetry](#ratelimittelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `prometheus` | _[RateLimitMetricsPrometheusProvider](#ratelimitmetricsprometheusprovider)_ |  true  |  | Prometheus defines the configuration for prometheus endpoint. |


#### RateLimitMetricsPrometheusProvider





_Appears in:_
- [RateLimitMetrics](#ratelimitmetrics)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `disable` | _boolean_ |  true  |  | Disable the Prometheus endpoint. |


#### RateLimitRedisSettings



RateLimitRedisSettings defines the configuration for connecting to redis database.

_Appears in:_
- [RateLimitDatabaseBackend](#ratelimitdatabasebackend)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `url` | _string_ |  false  |  | URL of the Redis Database.<br />This can reference a single Redis host or a comma delimited list for Sentinel and Cluster deployments of Redis.<br />See Type for the format each deployment expects.<br />Mutually exclusive with URLRef. |
| `type` | _[RateLimitRedisType](#ratelimitredistype)_ |  false  |  | Type is the kind of Redis deployment the rate limit service connects to.<br />Supported values are:<br />* Single: one Redis host, given as host:port.<br />* Cluster: a Redis Cluster, given as a comma delimited list of host:port seed nodes.<br />* Sentinel: the master name followed by a comma delimited list of sentinel<br />  host:port addresses, e.g. "mymaster,sentinel-0.redis.svc:26379,sentinel-1.redis.svc:26379".<br />Defaults to Single. |
| `urlRef` | _[RedisURLSource](#redisurlsource)_ |  false  |  | URLRef sources the Redis URL from a Kubernetes Secret key. Use this for GitOps<br />flows where the Redis endpoint is provisioned by an external controller.<br />The referenced Secret must exist in the namespace of the Envoy Gateway rate limit<br />deployment. Mutually exclusive with URL. |
| `tls` | _[RedisTLSSettings](#redistlssettings)_ |  false  |  | TLS defines TLS configuration for connecting to redis database. |


#### RateLimitRedisType

_Underlying type:_ _string_

RateLimitRedisType is the kind of Redis deployment used by the rate limit service.

_Appears in:_
- [RateLimitRedisSettings](#ratelimitredissettings)

| Value | Description |
| ----- | ----------- |
| `Single` | RateLimitRedisTypeSingle connects to a single Redis host.<br /> | 
| `Cluster` | RateLimitRedisTypeCluster connects to a Redis Cluster.<br /> | 
| `Sentinel` | RateLimitRedisTypeSentinel connects to Redis through Sentinel.<br /> | 


#### RateLimitRule



RateLimitRule defines the semantics for matching attributes
from the incoming requests, and setting limits for them.

_Appears in:_
- [GlobalRateLimit](#globalratelimit)
- [LocalRateLimit](#localratelimit)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `clientSelectors` | _[RateLimitSelectCondition](#ratelimitselectcondition) array_ |  false  |  | ClientSelectors holds the list of select conditions to select<br />specific clients using attributes from the traffic flow.<br />All individual select conditions must hold True for this rule<br />and its limit to be applied.<br />If no client selectors are specified, the rule applies to all traffic of<br />the targeted Route.<br />If the policy targets a Gateway, the rule applies to each Route of the Gateway.<br />Please note that each Route has its own rate limit counters. For example,<br />if a Gateway has two Routes, and the policy has a rule with limit 10rps,<br />each Route will have its own 10rps limit. |
| `limit` | _[RateLimitValue](#ratelimitvalue)_ |  true  |  | Limit holds the rate limit values.<br />This limit is applied for traffic flows when the selectors<br />compute to True, causing the request to be counted towards the limit.<br />The limit is enforced and the request is ratelimited, i.e. a response with<br />429 HTTP status code is sent back to the client when<br />the selected requests have reached the limit. |
| `cost` | _[RateLimitCost](#ratelimitcost)_ |  false  |  | Cost specifies the cost of requests and responses for the rule.<br />This is optional and if not specified, the default behavior is to reduce the rate limit counters by 1 on<br />the request path and do not reduce the rate limit counters on the response path. |
| `shared` | _boolean_ |  false  |  | Shared determines whether this rate limit rule applies across all the policy targets.<br />If set to true, the rule is treated as a common bucket and is shared across all policy targets (xRoutes).<br />Default: false. |
| `shadowMode` | _boolean_ |  false  |  | ShadowMode indicates whether this rate-limit rule runs in shadow mode.<br />When enabled, all rate-limiting operations are performed (cache lookups,<br />counter updates, telemetry generation), but the outcome is never enforced.<br />The request always succeeds, even if the configured limit is exceeded.<br />Only supported for Global Rate Limits. |
| `xRateLimitHeaders` | _[XRateLimitHeadersOption](#xratelimitheadersoption)_ |  false  |  | XRateLimitHeaders controls whether X-RateLimit response headers are emitted for this rate limit rule.<br />When set, this overrides the global DisableRateLimitHeaders setting in ClientTrafficPolicy for this rule.<br />If not set, the rule inherits the listener-level setting (default behavior). |


#### RateLimitSelectCondition



RateLimitSelectCondition specifies the attributes within the traffic flow that can
be used to select a subset of clients to be ratelimited.
All the individual conditions must hold True for the overall condition to hold True.
And, at least one of headers or methods or path or sourceCIDR or queryParams condition must be specified.

_Appears in:_
- [RateLimitRule](#ratelimitrule)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `headers` | _[HeaderMatch](#headermatch) array_ |  false  |  | Headers is a list of request headers to match. Multiple header values are ANDed together,<br />meaning, a request MUST match all the specified headers. |
| `methods` | _[MethodMatch](#methodmatch) array_ |  false  |  | Methods is a list of request methods to match. Multiple method values are ORed together,<br />meaning, a request can match any one of the specified methods. If not specified, it matches all methods. |
| `path` | _[PathMatch](#pathmatch)_ |  false  |  | Path is the request path to match.<br />Support Exact, PathPrefix and RegularExpression match types. |
| `sourceCIDR` | _[SourceMatch](#sourcematch)_ |  false  |  | SourceCIDR is the client IP Address range to match on. |
| `queryParams` | _[QueryParamMatch](#queryparammatch) array_ |  false  |  | QueryParams is a list of query parameters to match. Multiple query parameter values are ANDed together,<br />meaning, a request MUST match all the specified query parameters. |


#### RateLimitSpec



RateLimitSpec defines the desired state of RateLimitSpec.

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[RateLimitType](#ratelimittype)_ |  false  |  | Type decides the scope for the RateLimits.<br />Valid RateLimitType values are "Global" or "Local".<br />Deprecated: Use Global and/or Local fields directly instead. Both can be specified simultaneously for combined rate limiting. |
| `global` | _[GlobalRateLimit](#globalratelimit)_ |  false  |  | Global defines global rate limit configuration. |
| `local` | _[LocalRateLimit](#localratelimit)_ |  false  |  | Local defines local rate limit configuration. |


#### RateLimitTelemetry





_Appears in:_
- [RateLimit](#ratelimit)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `metrics` | _[RateLimitMetrics](#ratelimitmetrics)_ |  true  |  | Metrics defines metrics configuration for RateLimit. |
| `tracing` | _[RateLimitTracing](#ratelimittracing)_ |  true  |  | Tracing defines traces configuration for RateLimit. |


#### RateLimitTracing





_Appears in:_
- [RateLimitTelemetry](#ratelimittelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `samplingRate` | _integer_ |  false  |  | SamplingRate controls the rate at which traffic will be<br />selected for tracing if no prior sampling decision has been made.<br />Defaults to 100, valid values [0-100]. 100 indicates 100% sampling. |
| `provider` | _[RateLimitTracingProvider](#ratelimittracingprovider)_ |  true  |  | Provider defines the rateLimit tracing provider.<br />Only OpenTelemetry is supported currently. |


#### RateLimitTracingProvider



RateLimitTracingProvider defines the tracing provider configuration of RateLimit

_Appears in:_
- [RateLimitTracing](#ratelimittracing)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[RateLimitTracingProviderType](#ratelimittracingprovidertype)_ |  true  |  | Type defines the tracing provider type.<br />Since to RateLimit Exporter currently using OpenTelemetry, only OpenTelemetry is supported |
| `url` | _string_ |  true  |  | URL is the endpoint of the trace collector that supports the OTLP protocol |


#### RateLimitTracingProviderType

_Underlying type:_ _string_



_Appears in:_
- [RateLimitTracingProvider](#ratelimittracingprovider)



#### RateLimitType

_Underlying type:_ _string_

RateLimitType specifies the types of RateLimiting.

_Appears in:_
- [RateLimitSpec](#ratelimitspec)

| Value | Description |
| ----- | ----------- |
| `Global` | GlobalRateLimitType allows the rate limits to be applied across all Envoy<br />proxy instances.<br /> | 
| `Local` | LocalRateLimitType allows the rate limits to be applied on a per Envoy<br />proxy instance basis.<br /> | 


#### RateLimitUnit

_Underlying type:_ _string_

RateLimitUnit specifies the intervals for setting rate limits.
Valid RateLimitUnit values are "Second", "Minute", "Hour", "Day", "Week", "Month" and "Year".

_Appears in:_
- [RateLimitValue](#ratelimitvalue)

| Value | Description |
| ----- | ----------- |
| `Second` | RateLimitUnitSecond specifies the rate limit interval to be 1 second.<br /> | 
| `Minute` | RateLimitUnitMinute specifies the rate limit interval to be 1 minute.<br /> | 
| `Hour` | RateLimitUnitHour specifies the rate limit interval to be 1 hour.<br /> | 
| `Day` | RateLimitUnitDay specifies the rate limit interval to be 1 day.<br /> | 
| `Week` | RateLimitUnitWeek specifies the rate limit interval to be 1 week.<br /> | 
| `Month` | RateLimitUnitMonth specifies the rate limit interval to be 1 month.<br /> | 
| `Year` | RateLimitUnitYear specifies the rate limit interval to be 1 year.<br /> | 


#### RateLimitValue



RateLimitValue defines the limits for rate limiting.

_Appears in:_
- [RateLimitRule](#ratelimitrule)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `requests` | _integer_ |  true  |  | Requests is the number of requests (or cost units, when used with<br />cost-based rate limiting) allowed per Unit. |
| `unit` | _[RateLimitUnit](#ratelimitunit)_ |  true  |  |  |
| `fromMetadata` | _[RateLimitValueMetadata](#ratelimitvaluemetadata)_ |  false  |  | FromMetadata sources the limit value from per-request dynamic metadata.<br />When the referenced metadata value is present, it overrides Requests/Unit for that<br />request; otherwise Requests/Unit are used as the default.<br />The referenced metadata value must be a struct containing an integer "requests_per_unit"<br />property and a "unit" property with a value parseable to a RateLimitUnit. An upstream<br />filter (e.g. ext_proc) is responsible for writing this struct into dynamic metadata.<br />Only supported for Global Rate Limits. |


#### RateLimitValueMetadata



RateLimitValueMetadata specifies the dynamic metadata to retrieve the limit value from.

_Appears in:_
- [RateLimitValue](#ratelimitvalue)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `namespace` | _string_ |  true  |  | Namespace is the namespace of the dynamic metadata. |
| `key` | _string_ |  true  |  | Key is the key to retrieve the limit value from within the namespaced filter metadata. |


#### RedisTLSSettings



RedisTLSSettings defines the TLS configuration for connecting to redis database.

_Appears in:_
- [RateLimitRedisSettings](#ratelimitredissettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `certificateRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  false  |  | CertificateRef defines the client certificate reference for TLS connections.<br />Currently only a Kubernetes Secret of type TLS is supported. |


#### RedisURLSource



RedisURLSource specifies where to source the Redis URL from.

_Appears in:_
- [RateLimitRedisSettings](#ratelimitredissettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `secretKeyRef` | _[SecretKeySelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#secretkeyselector-v1-core)_ |  true  |  | SecretKeyRef references the Secret and key that hold the Redis URL.<br />The Secret must be in the same namespace as the Envoy Gateway rate limit deployment.<br />The reference is always required: optional must not be set to true, otherwise<br />the rate limit pod could start with an unset REDIS_URL instead of waiting for<br />the externally provisioned Secret. |


#### RemoteDynamicModuleSource



RemoteDynamicModuleSource defines a dynamic module fetched from a remote HTTP source.

_Appears in:_
- [DynamicModuleSource](#dynamicmodulesource)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `url` | _string_ |  true  |  | URL is the HTTP or HTTPS URL of the dynamic module shared library (.so file). |
| `sha256` | _string_ |  true  |  | SHA256 checksum that Envoy will use to verify the downloaded module binary. |


#### RemoteJWKS



RemoteJWKS defines how to fetch and cache JSON Web Key Sets (JWKS) from a remote HTTP/HTTPS endpoint.

BackendRefs is used to specify the address of the Remote JWKS.
If the BackendRefs is not specified, the URI field is used to determine the address of the Remote JWKS.

TLS configuration can be specified in a BackendTLSConfig resource and target the BackendRefs.

Other settings for the connection to the remote JWKS can be specified in the BackendSettings resource.

_Appears in:_
- [JWTProvider](#jwtprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `uri` | _string_ |  true  |  | URI is the HTTPS URI to fetch the JWKS. Envoy's system trust bundle is used to validate the server certificate.<br />If a custom trust bundle is needed, it can be specified in a BackendTLSConfig resource and target the BackendRefs. |
| `cacheDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  | 300s |  |
| `failedRefetchDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | FailedRefetchDuration is the duration Envoy waits before re-fetching the JWKS<br />after a failed fetch.<br />This does not control retries within a single fetch attempt (see BackendSettings.Retry),<br />only the interval between fetch attempts after a failure.<br />If not specified, Envoy's default of 1 second is used. |


#### ReplaceRegexMatch





_Appears in:_
- [HTTPPathModifier](#httppathmodifier)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `pattern` | _string_ |  true  |  | Pattern matches a regular expression against the value of the HTTP Path.The regex string must<br />adhere to the syntax documented in https://github.com/google/re2/wiki/Syntax. |
| `substitution` | _string_ |  true  |  | Substitution is an expression that replaces the matched portion.The expression may include numbered<br />capture groups that adhere to syntax documented in https://github.com/google/re2/wiki/Syntax. |


#### RequestBuffer





_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `limit` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  true  |  | Limit specifies the maximum size in bytes that Envoy may buffer for an incoming request body.<br />If a request's buffered body exceeds this limit, the request is rejected with HTTP 413 Content<br />Too Large.<br />In BufferAndLimit mode the entire body is always buffered, so this acts as a maximum request body size.<br />In LimitOnly mode only what a filter later in the chain actually buffers counts against the limit,<br />so a streamed request that nothing buffers can exceed it and still be forwarded upstream.<br />Accepts values in resource.Quantity format (e.g., "10Mi", "500Ki"). |
| `mode` | _[RequestBufferMode](#requestbuffermode)_ |  false  | BufferAndLimit | Mode determines how Limit is enforced. Defaults to BufferAndLimit.<br />Limit applies in both modes: it is always set as the request body buffer limit for the route. Mode<br />only controls whether the gateway additionally buffers the whole request body itself, which is what<br />makes Limit a guaranteed maximum request body size.<br />BufferAndLimit makes the gateway receive each request from the client in full before it starts sending<br />the request upstream to the backends. This can be helpful to shield your backend servers from slow<br />clients, and Limit acts as a maximum request body size for the route.<br />Buffering whole request bodies costs memory and adds latency, so this mode should only be used when<br />necessary. It is also incompatible with streaming APIs and protocol upgrades such as gRPC streaming<br />and WebSocket: HTTP upgrades are disabled on routes using this mode, and a request whose body is<br />never completed is never forwarded upstream. Do not use this mode on routes that need those<br />protocols.<br />LimitOnly only raises how much of a request body the gateway is allowed to buffer, without buffering<br />requests itself. Use this mode when something later in the request path (ext_proc, Lua, Wasm, ...)<br />buffers the request body and the default limit is too small. Unlike BufferAndLimit, this mode is<br />compatible with streaming APIs and protocol upgrades, because the gateway does not wait for the whole<br />request body before forwarding it upstream.<br />In both modes, Limit applies to an individual request body and is separate from the connection buffer<br />limits configured by ClientTrafficPolicy and BackendTrafficPolicy, which control per-connection<br />read/write buffering and back pressure. There is no need to raise the connection buffer limits for<br />Limit to take effect. |


#### RequestBufferMode

_Underlying type:_ _string_

RequestBufferMode determines how RequestBuffer.Limit is applied.

_Appears in:_
- [RequestBuffer](#requestbuffer)

| Value | Description |
| ----- | ----------- |
| `BufferAndLimit` | RequestBufferModeBufferAndLimit buffers the entire request body in the gateway before forwarding the<br />request upstream, so Limit acts as a maximum request body size. It is incompatible with streaming<br />APIs and protocol upgrades.<br /> | 
| `LimitOnly` | RequestBufferModeLimitOnly only raises the request body buffer limit for the route, without<br />enabling full request buffering.<br /> | 


#### RequestHeaderCustomTag



RequestHeaderCustomTag adds value from request header to each span.

_Appears in:_
- [CustomTag](#customtag)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name defines the name of the request header which to extract the value from. |
| `defaultValue` | _string_ |  false  |  | DefaultValue defines the default value to use if the request header is not set. |


#### RequestIDAction

_Underlying type:_ _string_

RequestIDAction configures Envoy's behavior for handling the `X-Request-ID` header at the edge.
An "edge request" refers to a request from an external client to the Envoy entrypoint.

_Appears in:_
- [HeaderSettings](#headersettings)

| Value | Description |
| ----- | ----------- |
| `PreserveOrGenerate` | Preserve `X-Request-ID` if already present or generate if empty<br /> | 
| `Preserve` | Preserve `X-Request-ID` if already present, do not generate when empty<br /> | 
| `Generate` | Always generate `X-Request-ID` header, do not preserve `X-Request-ID`<br />header if it exists. This is the default behavior.<br /> | 
| `Disable` | Do not preserve or generate `X-Request-ID` header<br /> | 


#### RequestIDExtensionAction

_Underlying type:_ _string_

RequestIDExtensionAction defines how the UUID request ID extension behaves
with respect to packing the trace reason into the UUID and using the
request ID for trace sampling decisions.

_Appears in:_
- [RequestIDSettings](#requestidsettings)

| Value | Description |
| ----- | ----------- |
| `PackAndSample` | PackAndSample enables both behaviors:<br />- Alters the UUID to contain the trace sampling decision<br />- Uses `X-Request-ID` for trace sampling<br /> | 
| `Sample` | Sample uses `X-Request-ID` for trace sampling decisions, but does NOT alter<br />the UUID to pack the trace sampling decision.<br /> | 
| `Pack` | Pack alters the UUID to contain the trace sampling decision, but does NOT<br />use `X-Request-ID` for trace sampling decisions.<br /> | 
| `Disable` | Disable disables both behaviors:<br />- Does not alter the UUID<br />- Does not use `X-Request-ID` for trace sampling<br /> | 


#### RequestIDSettings



RequestIDSettings defines configuration for Envoy's UUID request ID extension.

_Appears in:_
- [ProxyTelemetry](#proxytelemetry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `tracing` | _[RequestIDExtensionAction](#requestidextensionaction)_ |  false  |  | Tracing configures Envoy's behavior for the UUID request ID extension,<br />including whether the trace sampling decision is packed into the UUID and<br />whether `X-Request-ID` is used for trace sampling decisions.<br />When omitted, the default behavior is `PackAndSample`, which alters the UUID<br />to contain the trace sampling decision and uses `X-Request-ID` for stable<br />trace sampling. |


#### RequestMirrorHostnameModifier





_Appears in:_
- [HTTPRequestMirrorFilter](#httprequestmirrorfilter)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[RequestMirrorHostnameModifierType](#requestmirrorhostnamemodifiertype)_ |  true  |  | Type defines the type of hostname rewrite. |
| `literal` | _[PreciseHostname](#precisehostname)_ |  false  |  | Literal specifies a fixed hostname to rewrite the Host header to.<br />Required when Type is "Literal". Must be empty when Type is "Backend".<br />Note: gwapiv1.PreciseHostname already carries MinLength=1, MaxLength=253,<br />and RFC 1123 pattern validation, which automatically flow into the generated CRD. |


#### RequestMirrorHostnameModifierType

_Underlying type:_ _string_

RequestMirrorHostnameModifierType defines the type of hostname rewrite for mirrored requests.

_Appears in:_
- [RequestMirrorHostnameModifier](#requestmirrorhostnamemodifier)

| Value | Description |
| ----- | ----------- |
| `Backend` | RequestMirrorHostnameModifierBackend indicates that the Host header value<br />will be replaced by the FQDN of the mirror backend.<br /> | 
| `Literal` | RequestMirrorHostnameModifierLiteral indicates that the Host header value<br />will be replaced by a fixed literal string.<br /> | 


#### ResourceProviderType

_Underlying type:_ _string_

ResourceProviderType defines the types of custom resource providers supported by Envoy Gateway.

_Appears in:_
- [EnvoyGatewayResourceProvider](#envoygatewayresourceprovider)

| Value | Description |
| ----- | ----------- |
| `File` | ResourceProviderTypeFile defines the "File" provider.<br /> | 
| `Kubernetes` | ResourceProviderTypeKubernetes defines the "Kubernetes" provider.<br /> | 


#### ResponseOverride



ResponseOverride defines the configuration to override specific responses with a custom one.

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `match` | _[CustomResponseMatch](#customresponsematch)_ |  true  |  | Match configuration. |
| `response` | _[CustomResponse](#customresponse)_ |  true  |  | Response configuration. |
| `redirect` | _[CustomRedirect](#customredirect)_ |  true  |  | Redirect configuration |
| `source` | _[ResponseOverrideSource](#responseoverridesource)_ |  false  |  | Source specifies which responses this rule applies to.<br />Local overrides only Envoy-generated responses (e.g. auth failures).<br />Backend overrides only upstream responses.<br />All (default) overrides both. |


#### ResponseOverrideHeaderMatch



ResponseOverrideHeaderMatch defines the configuration for matching a request or response header.

_Appears in:_
- [CustomResponseMatch](#customresponsematch)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _[HTTPHeaderName](#httpheadername)_ |  true  |  | Name of the HTTP header.<br />The header name is case-insensitive.<br />For example, "Foo" and "foo" are considered the same header. |
| `value` | _[StringMatch](#stringmatch)_ |  true  |  | Value within the HTTP header to match against. |


#### ResponseOverrideSource

_Underlying type:_ _string_

ResponseOverrideSource specifies the source of responses to override.

_Appears in:_
- [ResponseOverride](#responseoverride)

| Value | Description |
| ----- | ----------- |
| `All` | ResponseOverrideSourceAll overrides both Envoy-generated and upstream responses.<br /> | 
| `Local` | ResponseOverrideSourceLocal overrides only Envoy-generated responses (e.g. auth failures, rate limits).<br /> | 
| `Backend` | ResponseOverrideSourceBackend overrides only upstream/backend responses.<br /> | 


#### ResponseValueType

_Underlying type:_ _string_

ResponseValueType defines the types of values for the response body supported by Envoy Gateway.

_Appears in:_
- [CustomResponseBody](#customresponsebody)

| Value | Description |
| ----- | ----------- |
| `Inline` | ResponseValueTypeInline defines the "Inline" response body type.<br /> | 
| `ValueRef` | ResponseValueTypeValueRef defines the "ValueRef" response body type.<br /> | 


#### Retry



Retry defines the retry strategy to be applied.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `numRetries` | _integer_ |  false  | 2 | NumRetries is the number of retries to be attempted. Defaults to 2. |
| `numAttemptsPerPriority` | _integer_ |  false  |  | NumAttemptsPerPriority defines the number of requests (initial attempt + retries)<br />that should be sent to the same priority before switching to a different one.<br />If not specified or set to 0, all requests are sent to the highest priority that is healthy. |
| `retryOn` | _[RetryOn](#retryon)_ |  false  |  | RetryOn specifies the retry trigger condition.<br />If not specified, the default is to retry on connect-failure,refused-stream,unavailable,cancelled,retriable-status-codes(503). |
| `perRetry` | _[PerRetryPolicy](#perretrypolicy)_ |  false  |  | PerRetry is the retry policy to be applied per retry attempt. |


#### RetryBudget



RetryBudget specifies the details of the retry budget configuration, like
the percentage of requests in the budget, and the min retry concurrency.

_Appears in:_
- [CircuitBreaker](#circuitbreaker)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `percent` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  true  |  | Percent specifies the limit on concurrent retries as a percentage [0, 100] of<br />the sum of active requests and active pending requests. |
| `minRetryConcurrency` | _integer_ |  false  |  | MinRetryConcurrency specifies the minimum retry concurrency allowed for the retry budget.<br />For example, a budget of 20% with a minimum retry concurrency of 3<br />will allow 5 active retries while there are 25 active requests.<br />If there are 2 active requests, there are still 3 active retries<br />allowed because of the minimum retry concurrency.<br />Defaults to 3. |


#### RetryOn





_Appears in:_
- [Retry](#retry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `triggers` | _[TriggerEnum](#triggerenum) array_ |  false  |  | Triggers specifies the retry trigger condition(Http/Grpc). |
| `httpStatusCodes` | _[HTTPStatus](#httpstatus) array_ |  false  |  | HttpStatusCodes specifies the http status codes to be retried.<br />The retriable-status-codes trigger must also be configured for these status codes to trigger a retry. |


#### RetryableGRPCStatusCode

_Underlying type:_ _string_

GRPCStatus defines grpc status codes as defined in https://github.com/grpc/grpc/blob/master/doc/statuscodes.md.

_Appears in:_
- [ExtensionServiceRetry](#extensionserviceretry)



#### RouteTranslationConfig





_Appears in:_
- [TranslationConfig](#translationconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `includeAll` | _boolean_ |  false  |  | IncludeAll defines whether all routes should be included in the translation hook.<br />Default is false. |


#### RoutingType

_Underlying type:_ _string_

RoutingType defines the type of routing of this Envoy proxy.

_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [EnvoyProxySpec](#envoyproxyspec)

| Value | Description |
| ----- | ----------- |
| `Service` | ServiceRoutingType is the RoutingType for Service Cluster IP routing.<br /> | 
| `Endpoint` | EndpointRoutingType is the RoutingType for Endpoint routing.<br /> | 


#### RuntimeFlag

_Underlying type:_ _string_

RuntimeFlag defines a runtime flag used to guard breaking changes or risky experimental features in new Envoy Gateway releases.
A runtime flag may be enabled or disabled by default and can be toggled through the EnvoyGateway resource.

_Appears in:_
- [RuntimeFlags](#runtimeflags)

| Value | Description |
| ----- | ----------- |
| `XDSNameSchemeV2` | XDSNameSchemeV2 indicates that the xds name scheme v2 is used.<br />* The listener name will be generated using the protocol and port of the listener.<br /> | 
| `EndpointSliceIndex` | EndpointSliceIndex indicates that field indexes are used to look up EndpointSlices by backend.<br />It is enabled by default to reduce CPU usage for EndpointSlice lookups in large clusters.<br />If the additional controller memory usage for the indexes becomes a concern,<br />consider disabling this flag.<br /> | 
| `EndpointFastPath` | EndpointFastPath enables publishing eligible Kubernetes endpoint changes without<br />waiting for full translation. Full reconciliation remains enabled. Disabled by default;<br />it is planned to be enabled by default in the next release.<br />It has no effect while an extension server registers the Endpoints hook, and it skips<br />any cluster whose endpoints an EnvoyPatchPolicy patches, since fast updates would<br />rebuild endpoints without calling the hook or applying the patch.<br /> | 
| `PerResourceSystemCASecret` | PerResourceSystemCASecret restores the pre-1.x behavior of emitting one SDS secret per<br />BackendTLSPolicy or Backend resource that uses WellKnownCACertificates: System, instead<br />of sharing a single system_ca_certificates secret across all of them.<br />Disabled by default (i.e. the shared secret is used). Enable this flag to opt out during<br />upgrades — Envoy must warm the new system_ca_certificates secret before clusters can use<br />it, which may cause a brief disruption to new connections on first enable.<br /> | 
| `EnvoyProxyPatch` | EnvoyProxyPatch enables applying the Kubernetes resource `patch` fields configured on<br />EnvoyProxy's Kubernetes provider settings. It is enabled by default to preserve<br />pre-existing behavior. Because EnvoyProxy is commonly namespace-scoped and<br />tenant-authored, a patch may grant arbitrary access to resources applied by Envoy<br />Gateway's more privileged ServiceAccount; disable this flag in multi-tenant clusters<br />where tenants can author their own EnvoyProxy resources.<br /> | 
| `ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly` | ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly restricts the ClientTrafficPolicy http1 fields<br />(enableTrailers, preserveHeaderCase, http10) to client connections only.<br />When enabled, these fields no longer affect backend HTTP/1 protocol settings.<br />Use BackendTrafficPolicy.http1 to configure backend HTTP/1 protocol settings.<br />Disabled by default to preserve existing behavior. Users are encouraged to migrate<br />to BackendTrafficPolicy.http1 for backend settings and enable this flag to opt in<br />to the new behavior. This flag will be enabled by default in a future release.<br /> | 
| `OIDCTokenCookieChunking` | OIDCTokenCookieChunking splits an OIDC access, ID or refresh token too large for one<br />browser cookie across several cookies, instead of the browser dropping it and the login<br />looping back to the OIDC provider. It is enabled by default. Envoy Proxy older than v1.40<br />can't read the split cookies, so a client that holds such a token in one cookie today, such<br />as a non-browser client, is sent back to the OIDC provider when it reaches an older proxy.<br />Disable this flag while proxies of an earlier Envoy Gateway release serve the same<br />hostnames, for example during an upgrade.<br /> | 
| `DynamicResolverProtection` | DynamicResolverProtection blocks DynamicResolver backends from resolving to<br />loopback (127.0.0.0/8, ::1/128), unspecified (0.0.0.0/32, ::/128), link-local<br />(169.254.0.0/16, fe80::/10), Alibaba Cloud IMDS (100.100.100.200/32), and cloud<br />IPv6 instance metadata (fd00:ec2::254/128, fd20:ce::254/128, fd00:baba::254/128)<br />addresses, preventing server-side request forgery (SSRF) attacks.<br />Enabled by default. Disable only if you have a legitimate need to proxy to these ranges.<br /> | 
| `DynamicResolverInternalProtection` | DynamicResolverInternalProtection blocks DynamicResolver backends from resolving to<br />RFC1918 private ranges (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16), IPv6 ULA (fc00::/7),<br />and CGNAT (100.64.0.0/10), preventing SSRF to in-cluster pods and services.<br />This flag is disabled by default because routing to in-cluster services is a common<br />use-case of DynamicResolver; enabling it restricts that to external destinations only.<br /> | 
| `PermissiveTelemetryReferenceGrant` | PermissiveTelemetryReferenceGrant allows a cross-namespace EnvoyProxy Telemetry (accessLog/tracing/<br />metrics) backendRef to be used even when no ReferenceGrant permits it, logging a warning instead of<br />rejecting the Gateway. It is enabled by default in patch releases to preserve pre-existing<br />behavior. Disable this flag to reject such references, matching every other cross-namespace<br />backendRef in Envoy Gateway (GHSA-w8pq-w3vf-3w7r).<br /> | 


#### RuntimeFlags



RuntimeFlags provide a mechanism to guard breaking changes or risky experimental features in new Envoy Gateway releases.
Each flag may be enabled or disabled by default and can be toggled through the EnvoyGateway resource.
The names of these flags will be included in the release notes alongside an explanation of the change.
Please note that these flags are temporary and will be removed in future releases once the related features are stable.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enabled` | _[RuntimeFlag](#runtimeflag) array_ |  true  |  |  |
| `disabled` | _[RuntimeFlag](#runtimeflag) array_ |  true  |  |  |




#### SchemeHeaderTransform

_Underlying type:_ _string_

SchemeHeaderTransform defines how the :scheme pseudo-header is set for requests forwarded to backends.

_Appears in:_
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)

| Value | Description |
| ----- | ----------- |
| `Preserve` | SchemeHeaderTransformPreserve preserves the :scheme from the original client request.<br />This is the default behavior.<br /> | 
| `MatchBackend` | SchemeHeaderTransformMatchBackend sets the :scheme to match the backend transport protocol.<br />If the backend uses TLS, the scheme is "https", otherwise "http".<br /> | 


#### SecretTranslationConfig





_Appears in:_
- [TranslationConfig](#translationconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `includeAll` | _boolean_ |  false  |  | IncludeAll defines whether all secrets should be included in the translation hook.<br />Default is true for backward compatibility. |


#### SecurityPolicy



SecurityPolicy allows the user to configure various security settings for a
Gateway.



| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `apiVersion` | _string_ | |`gateway.envoyproxy.io/v1alpha1`
| `kind` | _string_ | |`SecurityPolicy`
| `metadata` | _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#objectmeta-v1-meta)_ |  true  |  | Refer to Kubernetes API documentation for fields of `metadata`. |
| `spec` | _[SecurityPolicySpec](#securitypolicyspec)_ |  true  |  | Spec defines the desired state of SecurityPolicy. |
| `status` | _[PolicyStatus](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#policystatus)_ |  true  |  | Status defines the current status of SecurityPolicy. |


#### SecurityPolicySpec



SecurityPolicySpec defines the desired state of SecurityPolicy.

NOTE: SecurityPolicy can target Gateway, ListenerSet, HTTPRoute, GRPCRoute, TCPRoute,
TLSRoute, and UDPRoute.
When a SecurityPolicy targets a TCPRoute, TLSRoute, or UDPRoute, only Connection.Authorization or
UDP.Authorization applies. Using Authorization for TCPRoute, TLSRoute, or UDPRoute targets is
deprecated and will be removed in a future release; until then it still applies when
the matching Connection.Authorization or UDP.Authorization is not set. Other authentication/
authorization features such as JWT, API Key, Basic Auth, OIDC, External Authorization,
or GeoIP based authorization are not applicable to TCPRoute, TLSRoute, or UDPRoute targets.

_Appears in:_
- [SecurityPolicy](#securitypolicy)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `targetRef` | _[LocalPolicyTargetReferenceWithSectionName](#localpolicytargetreferencewithsectionname)_ |  true  |  | TargetRef is the name of the resource this policy is being attached to.<br />This policy and the TargetRef MUST be in the same namespace for this<br />Policy to have effect<br />Deprecated: use targetRefs/targetSelectors instead. This field will be removed in v1.11. |
| `targetRefs` | _LocalPolicyTargetReferenceWithSectionName array_ |  true  |  | TargetRefs are the names of the Gateway resources this policy<br />is being attached to. |
| `targetSelectors` | _[TargetSelector](#targetselector) array_ |  true  |  | TargetSelectors allow targeting resources for this policy based on labels |
| `mergeType` | _[MergeType](#mergetype)_ |  false  |  | MergeType determines how this configuration is merged with existing SecurityPolicy<br />configurations targeting a parent resource. When set, this configuration will be merged<br />into the closest parent SecurityPolicy in the route's attachment hierarchy (for<br />example, one targeting a Gateway, Gateway listener, ListenerSet, or ListenerSet<br />listener).<br />Currently, this field can only be set when targeting xRoute resources.<br />If unset, no merging occurs, and only the most specific configuration takes effect. |
| `apiKeyAuth` | _[APIKeyAuth](#apikeyauth)_ |  false  |  | APIKeyAuth defines the configuration for the API Key Authentication. |
| `cors` | _[CORS](#cors)_ |  false  |  | CORS defines the configuration for Cross-Origin Resource Sharing (CORS). |
| `csrf` | _[CSRF](#csrf)_ |  false  |  | CSRF defines the configuration for Cross-Site Request Forgery (CSRF) protection.<br />When enabled, the CSRF filter checks that the Origin header matches the destination<br />or one of the additional allowed origins on mutating requests (POST, PUT, DELETE, PATCH). |
| `basicAuth` | _[BasicAuth](#basicauth)_ |  false  |  | BasicAuth defines the configuration for the HTTP Basic Authentication. |
| `jwt` | _[JWT](#jwt)_ |  false  |  | JWT defines the configuration for JSON Web Token (JWT) authentication. |
| `oidc` | _[OIDC](#oidc)_ |  false  |  | OIDC defines the configuration for the OpenID Connect (OIDC) authentication. |
| `extAuth` | _[ExtAuth](#extauth)_ |  false  |  | ExtAuth defines the configuration for External Authorization. |
| `authorization` | _[Authorization](#authorization)_ |  false  |  | Authorization defines the authorization configuration for HTTP traffic:<br />HTTP, HTTPS and GRPC listeners, HTTPRoute and GRPCRoute.<br />Using Authorization for TCP and UDP traffic is deprecated and will be removed<br />in a future release: use Connection.Authorization and UDP.Authorization instead. Until<br />they are set, Authorization still applies to TCP, TLS and UDP listeners and to<br />TCPRoute, TLSRoute and UDPRoute targets, as it did before. |


#### ServiceExternalTrafficPolicy

_Underlying type:_ _string_

ServiceExternalTrafficPolicy describes how nodes distribute service traffic they
receive on one of the Service's "externally-facing" addresses (NodePorts, ExternalIPs,
and LoadBalancer IPs.

_Appears in:_
- [KubernetesServiceSpec](#kubernetesservicespec)

| Value | Description |
| ----- | ----------- |
| `Cluster` | ServiceExternalTrafficPolicyCluster routes traffic to all endpoints.<br /> | 
| `Local` | ServiceExternalTrafficPolicyLocal preserves the source IP of the traffic by<br />routing only to endpoints on the same node as the traffic was received on<br />(dropping the traffic if there are no local endpoints).<br /> | 


#### ServiceType

_Underlying type:_ _string_

ServiceType string describes ingress methods for a service

_Appears in:_
- [KubernetesServiceSpec](#kubernetesservicespec)

| Value | Description |
| ----- | ----------- |
| `ClusterIP` | ServiceTypeClusterIP means a service will only be accessible inside the<br />cluster, via the cluster IP.<br /> | 
| `LoadBalancer` | ServiceTypeLoadBalancer means a service will be exposed via an<br />external load balancer (if the cloud provider supports it).<br /> | 
| `NodePort` | ServiceTypeNodePort means a service will be exposed on each Kubernetes Node<br />at a static Port, common across all Nodes.<br /> | 


#### Session



Session defines settings related to TLS session management.

_Appears in:_
- [ClientTLSSettings](#clienttlssettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `resumption` | _[SessionResumption](#sessionresumption)_ |  false  |  | Resumption determines the proxy's supported TLS session resumption option.<br />By default, Envoy Gateway does not enable session resumption. Use sessionResumption to<br />enable stateful and stateless session resumption. Users should consider security impacts<br />of different resumption methods. Performance gains from resumption are diminished when<br />Envoy proxy is deployed with more than one replica. |


#### SessionResumption



SessionResumption defines supported tls session resumption methods and their associated configuration.

_Appears in:_
- [Session](#session)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `stateless` | _[StatelessTLSSessionResumption](#statelesstlssessionresumption)_ |  false  |  | Stateless defines setting for stateless (session-ticket based) session resumption |
| `stateful` | _[StatefulTLSSessionResumption](#statefultlssessionresumption)_ |  false  |  | Stateful defines setting for stateful (session-id based) session resumption |


#### ShutdownConfig



ShutdownConfig defines configuration for graceful envoy shutdown process.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `healthCheckFailureDelay` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | HealthCheckFailureDelay defines the delay before failing health checks during the graceful drain process.<br />If unspecified, defaults to 0 seconds. |
| `drainTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | DrainTimeout defines the graceful drain timeout. This should be less than the pod's terminationGracePeriodSeconds.<br />If unspecified, defaults to 60 seconds. |
| `minDrainDuration` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MinDrainDuration defines the minimum drain duration allowing time for endpoint deprogramming to complete.<br />If unspecified, defaults to 10 seconds. |
| `drainStrategy` | _[DrainStrategy](#drainstrategy)_ |  false  |  | DrainStrategy defines how Envoy drains HTTP connections during the graceful drain process.<br />TCP and UDP proxy connections are not drained by either strategy.<br />If unspecified, defaults to "Immediate".<br />Switching to or from "Gradual" changes the listener configuration, which makes the running<br />Envoy proxies replace their listeners and drain the existing connections. |


#### ShutdownManager



ShutdownManager defines the configuration for the shutdown manager.

_Appears in:_
- [EnvoyGatewayKubernetesInfrastructureConfiguration](#envoygatewaykubernetesinfrastructureconfiguration)
- [EnvoyGatewayKubernetesProvider](#envoygatewaykubernetesprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `image` | _string_ |  true  |  | Image specifies the ShutdownManager container image to be used, instead of the default image. |


#### SlowStart



SlowStart defines the configuration related to the slow start load balancer policy.

_Appears in:_
- [LoadBalancer](#loadbalancer)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `window` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  true  |  | Window defines the duration of the warm up period for newly added host.<br />During slow start window, traffic sent to the newly added hosts will gradually increase.<br />Currently only supports linear growth of traffic. For additional details,<br />see https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto#config-cluster-v3-cluster-slowstartconfig |


#### SourceMatch





_Appears in:_
- [RateLimitSelectCondition](#ratelimitselectcondition)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[SourceMatchType](#sourcematchtype)_ |  false  | Exact |  |
| `value` | _string_ |  true  |  | Value is the IP CIDR that represents the range of Source IP Addresses of the client.<br />These could also be the intermediate addresses through which the request has flown through and is part of the  `X-Forwarded-For` header.<br />For example, `192.168.0.1/32`, `192.168.0.0/24`, `001:db8::/64`. |
| `invert` | _boolean_ |  false  | false | Invert specifies whether the source range match result will be inverted.<br />When true, the rule matches when the client IP is not in the specified range(s). |


#### SourceMatchType

_Underlying type:_ _string_



_Appears in:_
- [SourceMatch](#sourcematch)

| Value | Description |
| ----- | ----------- |
| `Exact` | SourceMatchExact All IP Addresses within the specified Source IP CIDR are treated as a single client selector<br />and share the same rate limit bucket.<br /> | 
| `Distinct` | SourceMatchDistinct Each IP Address within the specified Source IP CIDR is treated as a distinct client selector<br />and uses a separate rate limit bucket/counter.<br /> | 


#### StatefulTLSSessionResumption



StatefulTLSSessionResumption defines the stateful (session-id based) type of TLS session resumption.
Note: When Envoy Proxy is deployed with more than one replica, session caches are not synchronized
between instances, possibly leading to resumption failures.
Envoy does not re-validate client certificates upon session resumption.
https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#config-route-v3-routematch-tlscontextmatchoptions

_Appears in:_
- [SessionResumption](#sessionresumption)



#### StatelessTLSSessionResumption



StatelessTLSSessionResumption defines the stateless (session-ticket based) type of TLS session resumption.
Note: When Envoy Proxy is deployed with more than one replica, session ticket encryption keys are not
synchronized between instances, possibly leading to resumption failures.
In-memory session ticket encryption keys are rotated every 48 hours.
https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#extensions-transport-sockets-tls-v3-tlssessionticketkeys
https://commondatastorage.googleapis.com/chromium-boringssl-docs/ssl.h.html#Session-tickets

_Appears in:_
- [SessionResumption](#sessionresumption)



#### StatusCodeMatch



StatusCodeMatch defines the configuration for matching a status code.

_Appears in:_
- [CustomResponseMatch](#customresponsematch)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[StatusCodeValueType](#statuscodevaluetype)_ |  true  | Value | Type is the type of value.<br />Valid values are Value and Range, default is Value. |
| `value` | _integer_ |  false  |  | Value contains the value of the status code. |
| `range` | _[StatusCodeRange](#statuscoderange)_ |  false  |  | Range contains the range of status codes. |


#### StatusCodeRange



StatusCodeRange defines the configuration for define a range of status codes.

_Appears in:_
- [StatusCodeMatch](#statuscodematch)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `start` | _integer_ |  true  |  | Start of the range, including the start value. |
| `end` | _integer_ |  true  |  | End of the range, including the end value. |


#### StatusCodeValueType

_Underlying type:_ _string_

StatusCodeValueType defines the types of values for the status code match supported by Envoy Gateway.

_Appears in:_
- [StatusCodeMatch](#statuscodematch)

| Value | Description |
| ----- | ----------- |
| `Value` | StatusCodeValueTypeValue defines the "Value" status code match type.<br /> | 
| `Range` | StatusCodeValueTypeRange defines the "Range" status code match type.<br /> | 


#### StrictValidation



StrictValidation defines the configuration that Strict Lua validation runs with.

This configuration only applies to the Strict validation mode; it has no effect on the
InsecureSyntax and Disabled modes.

_Appears in:_
- [LuaValidationConfig](#luavalidationconfig)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `allowedPaths` | _string array_ |  false  |  | AllowedPaths is the list of filesystem path prefixes that Lua scripts are permitted to<br />access during validation (via io.open, io.input, io.output, io.lines, os.remove, os.rename).<br />A path is allowed when it equals an entry or is contained within an entry's subtree<br />(e.g. "/tmp" allows "/tmp/file.txt"). Paths are normalized (separators collapsed, made<br />absolute) before matching, and any "." or ".." traversal segment is always rejected.<br />When empty, all filesystem access is denied. Blank or whitespace-only entries are rejected,<br />as they would otherwise match every path and disable the sandbox. The filesystem root ("/")<br />is likewise rejected, as it would allow access to the entire filesystem and defeat the sandbox.<br />Note that a built-in set of sensitive paths is always denied, even if they are added to the<br />allowed paths here: /etc, /proc, /sys, /certs, /var/run/secrets, and /run/secrets. |
| `allowedEnvVars` | _string array_ |  false  |  | AllowedEnvVars is the list of environment variable names that Lua scripts are permitted to<br />access during validation (via os.getenv, os.setenv). Matching is exact and case-sensitive.<br />When empty, access to all environment variables is denied. Blank or whitespace-only entries<br />are rejected. |


#### StringMatch



StringMatch defines how to match any strings.
This is a general purpose match condition that can be used by other EG APIs
that need to match against a string.

_Appears in:_
- [HTTP1Settings](#http1settings)
- [HTTPHeaderFilter](#httpheaderfilter)
- [HTTPHeaderMutation](#httpheadermutation)
- [OIDCDenyRedirectHeader](#oidcdenyredirectheader)
- [OtherSANMatch](#othersanmatch)
- [ProxyMetrics](#proxymetrics)
- [ResponseOverrideHeaderMatch](#responseoverrideheadermatch)
- [SubjectAltNames](#subjectaltnames)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[StringMatchType](#stringmatchtype)_ |  false  | Exact | Type specifies how to match against a string. |
| `value` | _string_ |  true  |  | Value specifies the string value that the match must have. |


#### StringMatchType

_Underlying type:_ _string_

StringMatchType specifies the semantics of how a string value should be compared.
Valid MatchType values are "Exact", "Prefix", "Suffix", "RegularExpression".

_Appears in:_
- [OIDCDenyRedirectHeader](#oidcdenyredirectheader)
- [OtherSANMatch](#othersanmatch)
- [StringMatch](#stringmatch)

| Value | Description |
| ----- | ----------- |
| `Exact` | StringMatchExact :the input string must match exactly the match value.<br /> | 
| `Prefix` | StringMatchPrefix :the input string must start with the match value.<br /> | 
| `Suffix` | StringMatchSuffix :the input string must end with the match value.<br /> | 
| `RegularExpression` | StringMatchRegularExpression :The input string must match the regular expression<br />specified in the match value.<br />The regex string must adhere to the syntax documented in<br />https://github.com/google/re2/wiki/Syntax.<br /> | 


#### SubjectAltNames





_Appears in:_
- [ClientValidationContext](#clientvalidationcontext)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `dnsNames` | _[StringMatch](#stringmatch) array_ |  false  |  | DNS names matchers |
| `emailAddresses` | _[StringMatch](#stringmatch) array_ |  false  |  | Email addresses matchers |
| `ipAddresses` | _[StringMatch](#stringmatch) array_ |  false  |  | IP addresses matchers |
| `uris` | _[StringMatch](#stringmatch) array_ |  false  |  | URIs matchers |
| `otherNames` | _[OtherSANMatch](#othersanmatch) array_ |  false  |  | Other names matchers |


#### TCPActiveHealthChecker



TCPActiveHealthChecker defines the settings of tcp health check.

_Appears in:_
- [ActiveHealthCheck](#activehealthcheck)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `send` | _[ActiveHealthCheckPayload](#activehealthcheckpayload)_ |  false  |  | Send defines the request payload. |
| `receive` | _[ActiveHealthCheckPayload](#activehealthcheckpayload)_ |  false  |  | Receive defines the expected response payload. |


#### TCPClientTimeout



TCPClientTimeout only provides timeout configuration on the listener whose protocol is TCP or TLS.

_Appears in:_
- [ClientTimeout](#clienttimeout)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `idleTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | IdleTimeout for a TCP connection. Idle time is defined as a period in which there are no<br />bytes sent or received on either the upstream or downstream connection.<br />Default: 1 hour. |
| `tlsHandshakeTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | TLSHandshakeTimeout for a TCP connection. The maximum time to complete transport level connection negotiation<br />(e.g. the TLS handshake) after a connection is accepted.<br />If this expires before the transport reports connection establishment, the connection is summarily closed. |
| `connectionInspectionTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | ConnectionInspectionTimeout is the maximum time to wait for initial inspection<br />(TLS / SNI and protocol detection, or HTTP protocol parsing) of an incoming connection on the listener socket.<br />If exceeded, the connection is dropped.<br />Default: 15 seconds. |


#### TCPKeepalive



TCPKeepalive define the TCP Keepalive configuration.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `probes` | _integer_ |  false  |  | The total number of unacknowledged probes to send before deciding<br />the connection is dead.<br />Defaults to 9. |
| `idleTime` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | The duration a connection needs to be idle before keep-alive<br />probes start being sent.<br />The duration format is<br />Defaults to `7200s`. |
| `interval` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | The duration between keep-alive probes.<br />Defaults to `75s`. |


#### TCPTimeout





_Appears in:_
- [Timeout](#timeout)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `connectTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | The timeout for network connection establishment, including TCP and TLS handshakes.<br />Default: 10 seconds. |


#### TLSCompliancePolicy

_Underlying type:_ _string_

TLSCompliancePolicy specifies a TLS compliance policy.

_Appears in:_
- [BackendTLSConfig](#backendtlsconfig)
- [ClientTLSSettings](#clienttlssettings)
- [TLSSettings](#tlssettings)

| Value | Description |
| ----- | ----------- |
| `FIPS_202205` | TLSCompliancePolicyFIPS202205 allows TLS 1.2 or 1.3. For TLS 1.2, only<br />ECDHE with AES-GCM cipher suites are allowed, and for TLS 1.3, only AES-GCM.<br />Only P-256 or P-384 are allowed for key agreement.<br /> | 
| `CNSA1_202603` | TLSCompliancePolicyCNSA1202603 allows TLS 1.2 or 1.3. For TLS 1.2, only<br />ECDHE with AES-256-GCM cipher suites are allowed, and for TLS 1.3, only<br />AES-256-GCM. Only ML-KEM-1024 or P-384 are allowed for key agreement.<br /> | 
| `CNSA2_202603` | TLSCompliancePolicyCNSA2202603 allows only TLS 1.3 with AES-256-GCM.<br />Only ML-KEM-1024 is allowed for key agreement.<br /> | 


#### TLSFingerprintType

_Underlying type:_ _string_

TLSFingerprintType specifies the TLS client fingerprinting mode.

_Appears in:_
- [BackendTLSConfig](#backendtlsconfig)
- [ClientTLSSettings](#clienttlssettings)
- [TLSSettings](#tlssettings)

| Value | Description |
| ----- | ----------- |
| `JA3` | Enable JA3 TLS fingerprinting only.<br />The fingerprint will be available as %TLS_JA3_FINGERPRINT%.<br /> | 
| `JA4` | Enable JA4 TLS fingerprinting only.<br />The fingerprint will be available as %TLS_JA4_FINGERPRINT%.<br /> | 


#### TLSSettings





_Appears in:_
- [BackendTLSConfig](#backendtlsconfig)
- [ClientTLSSettings](#clienttlssettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `minVersion` | _[TLSVersion](#tlsversion)_ |  false  |  | Min specifies the minimal TLS protocol version to allow.<br />The default is TLS 1.2 if this is not specified. |
| `maxVersion` | _[TLSVersion](#tlsversion)_ |  false  |  | Max specifies the maximal TLS protocol version to allow<br />The default is TLS 1.3 if this is not specified. |
| `ciphers` | _string array_ |  false  |  | Ciphers specifies the set of cipher suites supported when<br />negotiating TLS 1.0 - 1.2. This setting has no effect for TLS 1.3.<br />For Envoy TLS cipher suite configuration semantics and default cipher<br />lists, see the Envoy documentation:<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#extensions-transport-sockets-tls-v3-tlsparameters<br />Supported cipher suite names:<br />- ECDHE-ECDSA-AES128-GCM-SHA256<br />- ECDHE-RSA-AES128-GCM-SHA256<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384<br />- ECDHE-ECDSA-CHACHA20-POLY1305<br />- ECDHE-RSA-CHACHA20-POLY1305<br />- ECDHE-ECDSA-AES128-SHA<br />- ECDHE-RSA-AES128-SHA<br />- AES128-GCM-SHA256<br />- AES128-SHA<br />- ECDHE-ECDSA-AES256-SHA<br />- ECDHE-RSA-AES256-SHA<br />- AES256-GCM-SHA384<br />- AES256-SHA<br />Supported IANA/RFC aliases:<br />- TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256<br />- TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256<br />- TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384<br />- TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384<br />- TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256<br />- TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256<br />- TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA<br />- TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA<br />- TLS_RSA_WITH_AES_128_GCM_SHA256<br />- TLS_RSA_WITH_AES_128_CBC_SHA<br />- TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA<br />- TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA<br />- TLS_RSA_WITH_AES_256_GCM_SHA384<br />- TLS_RSA_WITH_AES_256_CBC_SHA<br />In non-FIPS Envoy Proxy builds the default cipher list is:<br />- [ECDHE-ECDSA-AES128-GCM-SHA256\|ECDHE-ECDSA-CHACHA20-POLY1305]<br />- [ECDHE-RSA-AES128-GCM-SHA256\|ECDHE-RSA-CHACHA20-POLY1305]<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384<br />In builds using BoringSSL FIPS the default cipher list is:<br />- ECDHE-ECDSA-AES128-GCM-SHA256<br />- ECDHE-RSA-AES128-GCM-SHA256<br />- ECDHE-ECDSA-AES256-GCM-SHA384<br />- ECDHE-RSA-AES256-GCM-SHA384 |
| `ecdhCurves` | _string array_ |  false  |  | ECDHCurves specifies the set of supported ECDH curves.<br />In non-FIPS Envoy Proxy builds the default curves are:<br />- X25519<br />- P-256<br />In builds using BoringSSL FIPS the default curve is:<br />- P-256 |
| `signatureAlgorithms` | _string array_ |  false  |  | SignatureAlgorithms specifies which signature algorithms the listener should<br />support. |
| `alpnProtocols` | _[ALPNProtocol](#alpnprotocol) array_ |  false  |  | ALPNProtocols supplies the list of ALPN protocols that should be<br />exposed by the listener or used by the proxy to connect to the backend.<br />Defaults:<br />1. HTTPS Routes: h2 and http/1.1 are enabled in listener context.<br />2. Other Routes: ALPN is disabled.<br />3. Backends: proxy uses the appropriate ALPN options for the backend protocol.<br />When an empty list is provided, the ALPN TLS extension is disabled.<br />Defaults to [h2, http/1.1] if not specified.<br />Typical Supported values are:<br />- http/1.0<br />- http/1.1<br />- h2 |
| `fingerprints` | _[TLSFingerprintType](#tlsfingerprinttype) array_ |  false  |  | Fingerprints specifies TLS client fingerprinting.<br />When specified, a JAX fingerprint derived from the client’s TLS handshake<br />is generated. The fingerprint can be logged in access logs or<br />forwarded to upstream services using request headers.<br />Fingerprinting is disabled if not specified.<br />Supported values are:<br />- JA3<br />- JA4 |
| `compliancePolicies` | _[TLSCompliancePolicy](#tlscompliancepolicy) array_ |  false  |  | CompliancePolicies specifies the TLS compliance policies to apply.<br />A compliance policy restricts the TLS protocol versions, cipher suites, key<br />agreement groups and signature algorithms together, following the BoringSSL<br />compliance policy of the same name. Unlike Ciphers, it also restricts the<br />TLS 1.3 cipher suites.<br />The policy is applied after MinVersion, MaxVersion, Ciphers, ECDHCurves and<br />SignatureAlgorithms, and may override them. Values of those fields that are<br />outside the policy have no effect, and a combination that leaves no value<br />allowed by the policy causes the TLS handshake to fail.<br />Envoy supports at most one compliance policy.<br />For more details, see the Envoy documentation:<br />https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/transport_sockets/tls/v3/common.proto#envoy-v3-api-enum-extensions-transport-sockets-tls-v3-tlsparameters-compliancepolicy<br />Supported values are:<br />- FIPS_202205<br />- CNSA1_202603<br />- CNSA2_202603 |


#### TLSVersion

_Underlying type:_ _string_

TLSVersion specifies the TLS version

_Appears in:_
- [BackendTLSConfig](#backendtlsconfig)
- [ClientTLSSettings](#clienttlssettings)
- [TLSSettings](#tlssettings)

| Value | Description |
| ----- | ----------- |
| `Auto` | TLSAuto allows Envoy to choose the optimal TLS Version<br /> | 
| `1.0` | TLS1.0 specifies TLS version 1.0<br /> | 
| `1.1` | TLS1.1 specifies TLS version 1.1<br /> | 
| `1.2` | TLSv1.2 specifies TLS version 1.2<br /> | 
| `1.3` | TLSv1.3 specifies TLS version 1.3<br /> | 


#### TargetNamespaceFrom

_Underlying type:_ _string_



_Appears in:_
- [TargetSelectorNamespaces](#targetselectornamespaces)

| Value | Description |
| ----- | ----------- |
| `Same` | TargetNamespaceFromSame limits target selection to the policy's namespace.<br /> | 
| `All` | TargetNamespaceFromAll allows target selection from all watched namespaces.<br /> | 
| `Selector` | TargetNamespaceFromSelector allows target selection from watched namespaces matching the selector.<br /> | 


#### TargetSelector





_Appears in:_
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClientTrafficPolicySpec](#clienttrafficpolicyspec)
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)
- [PolicyTargetReferences](#policytargetreferences)
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `group` | _[Group](#group)_ |  true  | gateway.networking.k8s.io | Group is the group that this selector targets. Defaults to gateway.networking.k8s.io |
| `kind` | _[Kind](#kind)_ |  true  |  | Kind is the resource kind that this selector targets. |
| `namespaces` | _[TargetSelectorNamespaces](#targetselectornamespaces)_ |  false  |  | Namespaces determines which namespaces are considered for target selection.<br />If unspecified, only targets in the same namespace as this policy are considered.<br />When specified, the effective set of namespaces is always constrained to the<br />namespaces watched by Envoy Gateway.<br />Selecting targets across namespaces requires a ReferenceGrant in the target<br />namespace that allows this policy kind to reference the selected target kind.<br />Cross-namespace targets without a matching ReferenceGrant are ignored. |
| `matchLabels` | _object (keys:string, values:string)_ |  false  |  | MatchLabels are the set of label selectors for identifying the targeted resource. |
| `matchExpressions` | _[LabelSelectorRequirement](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#labelselectorrequirement-v1-meta) array_ |  false  |  | MatchExpressions is a list of label selector requirements. The requirements are ANDed. |


#### TargetSelectorNamespaces



TargetSelectorNamespaces determines which namespaces are considered for target selection.

_Appears in:_
- [TargetSelector](#targetselector)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `from` | _[TargetNamespaceFrom](#targetnamespacefrom)_ |  true  | Same | From indicates how namespaces are selected for this target selector.<br />All means all namespaces watched by Envoy Gateway.<br />Selector means namespaces watched by Envoy Gateway that match Selector. |
| `selector` | _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#labelselector-v1-meta)_ |  false  |  | Selector selects namespaces when From is set to Selector. |


#### Timeout



Timeout defines configuration for timeouts related to connections.

_Appears in:_
- [BackendSettings](#backendsettings)
- [BackendTrafficPolicySpec](#backendtrafficpolicyspec)
- [ClusterSettings](#clustersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `tcp` | _[TCPTimeout](#tcptimeout)_ |  false  |  | Timeout settings for TCP. |
| `http` | _[HTTPTimeout](#httptimeout)_ |  false  |  | Timeout settings for HTTP. |


#### TraceSinkType

_Underlying type:_ _string_

TraceSinkType specifies the types of trace sinks supported by Envoy Gateway.

_Appears in:_
- [EnvoyGatewayTraceSink](#envoygatewaytracesink)

| Value | Description |
| ----- | ----------- |
| `OpenTelemetry` | TraceSinkTypeOpenTelemetry captures traces for the OpenTelemetry sink.<br /> | 


#### Tracing



Tracing defines the configuration for tracing.

_Appears in:_
- [BackendTelemetry](#backendtelemetry)
- [ProxyTracing](#proxytracing)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `samplingFraction` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | SamplingFraction represents the fraction of requests that should be<br />selected for tracing if no prior sampling decision has been made. |
| `clientSamplingFraction` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | ClientSamplingFraction represents the fraction of requests that should be<br />selected for tracing when requested by the client.<br />If unspecified, client-forced tracing is disabled by default and users must<br />set this field to opt in. |
| `overallSamplingFraction` | _[Fraction](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#fraction)_ |  false  |  | OverallSamplingFraction represents the fraction of requests that should be<br />selected for tracing after all other sampling checks have been applied. |
| `customTags` | _object (keys:string, values:[CustomTag](#customtag))_ |  false  |  | CustomTags defines the custom tags to add to each span.<br />If provider is kubernetes, pod name and namespace are added by default.<br />Deprecated: Use Tags instead. |
| `tags` | _object (keys:string, values:string)_ |  false  |  | Tags defines the custom tags to add to each span.<br />Envoy [command operators](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators) may be used in the value.<br />The [format string documentation](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#config-access-log-format-strings) provides more information.<br />If provider is kubernetes, pod name and namespace are added by default.<br />Same keys take precedence over CustomTags. |
| `spanName` | _[TracingSpanName](#tracingspanname)_ |  false  |  | SpanName defines the name of the span which will be used for tracing.<br />Envoy [command operators](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#command-operators) may be used in the value.<br />The [format string documentation](https://www.envoyproxy.io/docs/envoy/latest/configuration/observability/access_log/usage#config-access-log-format-strings) provides more information.<br />If not set, the span name is provider specific.<br />e.g. Datadog use `ingress` as the default client span name,<br />and `router <UPSTREAM_CLUSTER> egress` as the server span name. |


#### TracingProvider



TracingProvider defines the tracing provider configuration.

_Appears in:_
- [ProxyTracing](#proxytracing)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `backendRef` | _[BackendObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#backendobjectreference)_ |  false  |  | BackendRef references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `backendRefs` | _[BackendRef](#backendref) array_ |  false  |  | BackendRefs references a Kubernetes object that represents the<br />backend server to which the authorization request will be sent. |
| `backendSettings` | _[BackendSettings](#backendsettings)_ |  false  |  | BackendSettings holds configuration for managing the connection<br />to the backend. |
| `type` | _[TracingProviderType](#tracingprovidertype)_ |  true  | OpenTelemetry | Type defines the tracing provider type. |
| `host` | _string_ |  false  |  | Host define the provider service hostname.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `port` | _integer_ |  false  | 4317 | Port defines the port the provider service is exposed on.<br />Deprecated: Use BackendRefs instead. This field will be removed in v1.11. |
| `serviceName` | _string_ |  false  |  | ServiceName defines the service name to use in tracing configuration.<br />If not set, Envoy Gateway will use a default service name set as<br />"name.namespace" (e.g., "my-gateway.default").<br />Note: This field is only supported for OpenTelemetry and Datadog tracing providers.<br />For Zipkin, the service name in traces is always derived from the Envoy --service-cluster flag<br />(typically "namespace/name" format). Setting this field has no effect for Zipkin. |
| `zipkin` | _[ZipkinTracingProvider](#zipkintracingprovider)_ |  false  |  | Zipkin defines the Zipkin tracing provider configuration |
| `openTelemetry` | _[OpenTelemetryTracingProvider](#opentelemetrytracingprovider)_ |  false  |  | OpenTelemetry defines the OpenTelemetry tracing provider configuration |


#### TracingProviderType

_Underlying type:_ _string_



_Appears in:_
- [TracingProvider](#tracingprovider)

| Value | Description |
| ----- | ----------- |
| `OpenTelemetry` |  | 
| `OpenTelemetry` |  | 
| `Zipkin` |  | 
| `Datadog` |  | 


#### TracingSpanName





_Appears in:_
- [ProxyTracing](#proxytracing)
- [Tracing](#tracing)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `client` | _string_ |  true  |  | Client defines operation name of the span which will be used for tracing. |
| `server` | _string_ |  true  |  | Server defines the operation name of the upstream span which will be used for tracing. |


#### TranslationConfig



TranslationConfig defines the configuration for the translation hook.

_Appears in:_
- [XDSTranslatorHooks](#xdstranslatorhooks)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `listener` | _[ListenerTranslationConfig](#listenertranslationconfig)_ |  false  |  | Listener defines the configuration for the listener translation hook. |
| `route` | _[RouteTranslationConfig](#routetranslationconfig)_ |  false  |  | Route defines the configuration for the route translation hook. |
| `cluster` | _[ClusterTranslationConfig](#clustertranslationconfig)_ |  false  |  | Cluster defines the configuration for the cluster translation hook. |
| `secret` | _[SecretTranslationConfig](#secrettranslationconfig)_ |  false  |  | Secret defines the configuration for the secret translation hook. |


#### TriggerEnum

_Underlying type:_ _string_

TriggerEnum specifies the conditions that trigger retries.

_Appears in:_
- [RetryOn](#retryon)

| Value | Description |
| ----- | ----------- |
| `5xx` | The upstream server responds with any 5xx response code, or does not respond at all (disconnect/reset/read timeout).<br />Includes connect-failure and refused-stream.<br /> | 
| `gateway-error` | The response is a gateway error (502,503 or 504).<br /> | 
| `reset` | The upstream server does not respond at all (disconnect/reset/read timeout.)<br /> | 
| `reset-before-request` | Like reset, but only retry if the request headers have not been sent to the upstream server.<br /> | 
| `connect-failure` | Connection failure to the upstream server (connect timeout, etc.). (Included in *5xx*)<br /> | 
| `retriable-4xx` | The upstream server responds with a retriable 4xx response code.<br />Currently, the only response code in this category is 409.<br /> | 
| `refused-stream` | The upstream server resets the stream with a REFUSED_STREAM error code.<br /> | 
| `retriable-status-codes` | The upstream server responds with any response code matching one defined in the RetriableStatusCodes.<br /> | 
| `cancelled` | The gRPC status code in the response headers is “cancelled”.<br /> | 
| `deadline-exceeded` | The gRPC status code in the response headers is “deadline-exceeded”.<br /> | 
| `internal` | The gRPC status code in the response headers is “internal”.<br /> | 
| `resource-exhausted` | The gRPC status code in the response headers is “resource-exhausted”.<br /> | 
| `unavailable` | The gRPC status code in the response headers is “unavailable”.<br /> | 


#### UDPActiveHealthChecker



UDPActiveHealthChecker defines the settings of the UDP health check.

_Appears in:_
- [ActiveHealthCheck](#activehealthcheck)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `send` | _[ActiveHealthCheckPayload](#activehealthcheckpayload)_ |  true  |  | Send defines the payload sent as one datagram on each probe. |
| `receive` | _[ActiveHealthCheckPayload](#activehealthcheckpayload)_ |  true  |  | Receive defines the reply that marks the probe as successful.<br />The reply must match this payload exactly. |


#### UDPAuthorization



UDPAuthorization defines the authorization configuration for UDP traffic.

Note: if neither `Rules` nor `DefaultAction` is specified, the default action is to deny all datagrams.

_Appears in:_
- [UDPSecuritySettings](#udpsecuritysettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `rules` | _[UDPAuthorizationRule](#udpauthorizationrule) array_ |  false  |  | Rules defines a list of authorization rules.<br />These rules are evaluated in order, the first matching rule will be applied,<br />and the rest will be skipped. |
| `defaultAction` | _[AuthorizationAction](#authorizationaction)_ |  false  |  | DefaultAction defines the default action to be taken if no rules match.<br />If not specified, the default action is Deny. |


#### UDPAuthorizationRule



UDPAuthorizationRule defines a single authorization rule for UDP traffic.

_Appears in:_
- [UDPAuthorization](#udpauthorization)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  false  |  | Name is a user-friendly name for the rule.<br />If not specified, Envoy Gateway will generate a unique name for the rule. |
| `action` | _[AuthorizationAction](#authorizationaction)_ |  true  |  | Action defines the action to be taken if the rule matches. |
| `principal` | _[UDPPrincipal](#udpprincipal)_ |  true  |  | Principal specifies the client identity of a datagram. |


#### UDPClientTimeout



UDPClientTimeout configures sessions on listeners whose protocol is UDP.
It has no effect on other listeners, including HTTP/3 (QUIC) on HTTPS listeners.

_Appears in:_
- [ClientTimeout](#clienttimeout)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `idleTimeout` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | IdleTimeout for a UDP session. Idle time is defined as a period in which<br />there are no datagrams sent or received on either the upstream or<br />downstream side of the session. When the timeout fires, the session is<br />removed and its upstream socket is released.<br />Default: 1 minute. |


#### UDPPrincipal



UDPPrincipal specifies the client identity of a UDP datagram.
If there are multiple principal types, all principals must match for the rule to match.

_Appears in:_
- [UDPAuthorizationRule](#udpauthorizationrule)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `clientCIDRs` | _[CIDR](#cidr) array_ |  false  |  | ClientCIDRs are the IP CIDR ranges of the client.<br />Valid examples are "192.168.1.0/24" or "2001:db8::/64"<br />If multiple CIDR ranges are specified, one of the CIDR ranges must match<br />the client IP for the rule to match.<br />The client IP is the source address of the datagram. The PROXY protocol<br />is not available for UDP, so any load balancer or NAT in front of Envoy<br />must preserve the source address for this to match the original client. |


#### UDPSecuritySettings



UDPSecuritySettings defines the security configuration for UDP traffic.

_Appears in:_
- [SecurityPolicySpec](#securitypolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `authorization` | _[UDPAuthorization](#udpauthorization)_ |  false  |  | Authorization defines the authorization configuration for UDP traffic.<br />When set, it replaces the policy's top-level Authorization for UDP traffic. |


#### UnixSocket



UnixSocket describes TCP/UDP unix domain socket address, corresponding to Envoy's Pipe
https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/address.proto#config-core-v3-pipe

_Appears in:_
- [BackendEndpoint](#backendendpoint)
- [ExtensionService](#extensionservice)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `path` | _string_ |  true  |  | Path defines the unix domain socket path of the backend endpoint.<br />The path length must not exceed 108 characters. |


#### Wasm



Wasm defines a Wasm extension.

Note: at the moment, Envoy Gateway does not support configuring Wasm runtime.
v8 is used as the VM runtime for the Wasm extensions.

_Appears in:_
- [EnvoyExtensionPolicySpec](#envoyextensionpolicyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  false  |  | Name is a unique name for this Wasm extension. It is used to identify the<br />Wasm extension if multiple extensions are handled by the same vm_id and root_id.<br />It's also used for logging/debugging.<br />If not specified, EG will generate a unique name for the Wasm extension.<br />When Code is omitted, Name is required and must match a module registered<br />in EnvoyProxy.spec.wasmModules. |
| `vmSharingScope` | _[WasmVMSharingScope](#wasmvmsharingscope)_ |  false  | Policy | VMSharingScope defines the scope within which this extension may share a Wasm VM.<br />If Policy or unset, each policy's Wasm entry uses its own VM ID. The same<br />entry may reuse its VM across routes; different entries do not share a VM.<br />If Namespace, this extension may share a VM with other extensions that specify<br />Namespace in the same EnvoyExtensionPolicy namespace. Envoy determines VM<br />compatibility using the Wasm code and VM configuration, including environment<br />variables. Each Envoy worker has its own VM.<br />Sharing a VM shares module-level state and VM failures. Plugin names and root<br />IDs are not changed; matching plugin identities may also share a root context. |
| `rootID` | _string_ |  true  |  | RootID is a unique ID for a set of extensions in a VM which will share a<br />RootContext and Contexts if applicable (e.g., an Wasm HttpFilter and an Wasm AccessLog).<br />If left blank, all extensions with a blank root_id with the same vm_id will share Context(s).<br />Note: RootID must match the root_id parameter used to register the Context in the Wasm code. |
| `code` | _[WasmCodeSource](#wasmcodesource)_ |  false  |  | Code is the Wasm code for the extension.<br />When omitted, Name must match a module in EnvoyProxy.spec.wasmModules. |
| `config` | _[JSON](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#json-v1-apiextensions-k8s-io)_ |  false  |  | Config is the configuration for the Wasm extension.<br />This configuration will be passed as a JSON string to the Wasm extension. |
| `failOpen` | _boolean_ |  false  | false | FailOpen is a switch used to control the behavior when a fatal error occurs<br />during the initialization or the execution of the Wasm extension.<br />If FailOpen is set to true, the system bypasses the Wasm extension and<br />allows the traffic to pass through. If it is set to false or<br />not set (defaulting to false), the system blocks the traffic and returns<br />an HTTP 5xx error.<br />If set to true, the Wasm extension will also be bypassed if the configuration is invalid. |
| `env` | _[WasmEnv](#wasmenv)_ |  false  |  | Env configures the environment for the Wasm extension |


#### WasmCodeSource



WasmCodeSource defines the source of the Wasm code.

_Appears in:_
- [Wasm](#wasm)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[WasmCodeSourceType](#wasmcodesourcetype)_ |  true  |  | Type is the type of the source of the Wasm code.<br />Valid WasmCodeSourceType values are "HTTP" or "Image". |
| `http` | _[HTTPWasmCodeSource](#httpwasmcodesource)_ |  false  |  | HTTP is the HTTP URL containing the Wasm code.<br />Note that the HTTP server must be accessible from the Envoy proxy. |
| `image` | _[ImageWasmCodeSource](#imagewasmcodesource)_ |  false  |  | Image is the OCI image containing the Wasm code.<br />Note that the image must be accessible from the Envoy Gateway. |
| `pullPolicy` | _[ImagePullPolicy](#imagepullpolicy)_ |  false  |  | PullPolicy is the policy to use when pulling the Wasm module by either the HTTP or Image source.<br />This field is only applicable when the SHA256 field is not set.<br />If not specified, the default policy is IfNotPresent except for OCI images whose tag is latest.<br />Note: EG does not update the Wasm module every time an Envoy proxy requests<br />the Wasm module even if the pull policy is set to Always.<br />It only updates the Wasm module when the EnvoyExtension resource version changes. |


#### WasmCodeSourceTLSConfig



WasmCodeSourceTLSConfig defines the TLS configuration when connecting to the Wasm code source.

_Appears in:_
- [HTTPWasmCodeSource](#httpwasmcodesource)
- [ImageWasmCodeSource](#imagewasmcodesource)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `caCertificateRef` | _[SecretObjectReference](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#secretobjectreference)_ |  true  |  | CACertificateRef contains a reference to<br />Kubernetes objects that contain TLS certificates of<br />the Certificate Authorities that can be used<br />as a trust anchor to validate the certificates presented by the Wasm code source.<br />Kubernetes ConfigMap, Kubernetes Secret, and Kubernetes ClusterTrustBundle are supported. |


#### WasmCodeSourceType

_Underlying type:_ _string_

WasmCodeSourceType specifies the types of sources for the Wasm code.

_Appears in:_
- [WasmCodeSource](#wasmcodesource)

| Value | Description |
| ----- | ----------- |
| `HTTP` | HTTPWasmCodeSourceType allows the user to specify the Wasm code in an HTTP URL.<br /> | 
| `Image` | ImageWasmCodeSourceType allows the user to specify the Wasm code in an OCI image.<br /> | 


#### WasmEnv



WasmEnv defines the environment variables for the VM of a Wasm extension

_Appears in:_
- [Wasm](#wasm)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `hostKeys` | _string array_ |  false  |  | HostKeys is a list of keys for environment variables from the host envoy process<br />that should be passed into the Wasm VM. This is useful for passing secrets to to Wasm extensions. |


#### WasmModuleEntry



WasmModuleEntry defines a Wasm module that is registered and allowed for use
by EnvoyExtensionPolicy resources.

_Appears in:_
- [EnvoyProxySpec](#envoyproxyspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `name` | _string_ |  true  |  | Name is the logical name for this module. EnvoyExtensionPolicy resources<br />reference modules by this name when wasm[].code is omitted. |
| `source` | _[WasmModuleSource](#wasmmodulesource)_ |  true  |  | Source defines where the Wasm module code is loaded from. |


#### WasmModuleSource



WasmModuleSource defines where a registered Wasm module is loaded from.
Mirrors DynamicModuleSource so additional source types can be added later.

_Appears in:_
- [WasmModuleEntry](#wasmmoduleentry)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `type` | _[WasmModuleSourceType](#wasmmodulesourcetype)_ |  false  | Local | Type is the type of the source of the Wasm module.<br />Defaults to Local. |
| `local` | _[LocalWasmModuleSource](#localwasmmodulesource)_ |  false  |  | Local specifies a module loaded from the proxy's local filesystem<br />by absolute path. |


#### WasmModuleSourceType

_Underlying type:_ _string_

WasmModuleSourceType specifies the types of sources for registered Wasm modules.

_Appears in:_
- [WasmModuleSource](#wasmmodulesource)

| Value | Description |
| ----- | ----------- |
| `Local` | LocalWasmModuleSourceType loads the module from the Envoy proxy local filesystem.<br /> | 


#### WasmVMSharingScope

_Underlying type:_ _string_

WasmVMSharingScope defines the scope within which Wasm extensions may share a VM.

_Appears in:_
- [Wasm](#wasm)

| Value | Description |
| ----- | ----------- |
| `Policy` | WasmVMSharingScopePolicy gives each policy's Wasm entry its own VM ID.<br />The same entry may reuse its VM across routes; different entries do not share a VM.<br /> | 
| `Namespace` | WasmVMSharingScopeNamespace allows compatible extensions that specify this<br />scope in the same EnvoyExtensionPolicy namespace to share a VM.<br /> | 


#### WeightedZoneConfig



WeightedZoneConfig defines the weight for a specific locality zone.

_Appears in:_
- [ZoneAware](#zoneaware)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `zone` | _string_ |  true  |  | Zone specifies the topology zone this weight applies to.<br />The value should match the topology.kubernetes.io/zone label<br />of the nodes where endpoints are running.<br />Zones not listed in the configuration receive a default weight of 1. |
| `weight` | _integer_ |  true  |  | Weight defines the weight for this locality.<br />Higher values receive more traffic. The actual traffic distribution<br />is proportional to this value relative to other localities. |


#### WithUnderscoresAction

_Underlying type:_ _string_

WithUnderscoresAction configures the action to take when an HTTP header with underscores
is encountered.

_Appears in:_
- [HeaderSettings](#headersettings)

| Value | Description |
| ----- | ----------- |
| `Allow` | WithUnderscoresActionAllow allows headers with underscores to be passed through.<br /> | 
| `RejectRequest` | WithUnderscoresActionRejectRequest rejects the client request. HTTP/1 requests are rejected with<br />the 400 status. HTTP/2 requests end with the stream reset.<br /> | 
| `DropHeader` | WithUnderscoresActionDropHeader drops the client header with name containing underscores. The header<br />is dropped before the filter chain is invoked and as such filters will not see<br />dropped headers.<br /> | 


#### XDSServer



XDSServer defines configuration values for the xDS gRPC server.

_Appears in:_
- [EnvoyGateway](#envoygateway)
- [EnvoyGatewaySpec](#envoygatewayspec)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `maxConnectionAge` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxConnectionAge is the maximum age of an active connection before Envoy Gateway will initiate a graceful close.<br />If unspecified, Envoy Gateway randomly selects a value between 10h and 12h to stagger reconnects across replicas. |
| `maxConnectionAgeGrace` | _[Duration](https://gateway-api.sigs.k8s.io/reference/api-spec/1.5/spec/#duration)_ |  false  |  | MaxConnectionAgeGrace is the grace period granted after reaching MaxConnectionAge before the connection is forcibly closed.<br />The default grace period is 2m. |
| `maxReceiveMessageSize` | _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.32/#quantity-resource-api)_ |  false  |  | MaxReceiveMessageSize defines the maximum size of a single xDS message that the xDS gRPC<br />server will accept from an Envoy proxy.<br />Envoy's requests grow with the number of resources it holds: on every stream (re)connect,<br />the first delta xDS request for each resource type echoes back the name and version of<br />every resource the proxy currently has. At a large enough scale this exceeds the 4MiB<br />default, and the stream fails immediately with "received message larger than max", leaving<br />the proxy stuck on its last known-good configuration.<br />Note this limit applies only to what Envoy Gateway receives; the configuration it sends to<br />Envoy is not bounded by it.<br />If unspecified, defaults to 32MiB. |


#### XDSTranslatorHook

_Underlying type:_ _string_

XDSTranslatorHook defines the types of hooks that an Envoy Gateway extension may support
for the xds-translator

_Appears in:_
- [XDSTranslatorHooks](#xdstranslatorhooks)

| Value | Description |
| ----- | ----------- |
| `VirtualHost` |  | 
| `Route` |  | 
| `HTTPListener` |  | 
| `Cluster` |  | 
| `Endpoints` |  | 
| `Translation` |  | 
| `Secret` |  | 


#### XDSTranslatorHooks



XDSTranslatorHooks contains all the pre and post hooks for the xds-translator runner.

_Appears in:_
- [ExtensionHooks](#extensionhooks)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `pre` | _[XDSTranslatorHook](#xdstranslatorhook) array_ |  true  |  |  |
| `post` | _[XDSTranslatorHook](#xdstranslatorhook) array_ |  true  |  |  |
| `translation` | _[TranslationConfig](#translationconfig)_ |  true  |  | Translation defines the configuration for the translation hook. |


#### XFCCCertData

_Underlying type:_ _string_

XFCCCertData specifies the fields in the client certificate to be forwarded in the XFCC header.

_Appears in:_
- [XForwardedClientCert](#xforwardedclientcert)

| Value | Description |
| ----- | ----------- |
| `Subject` | XFCCCertDataSubject is the Subject field of the current client certificate.<br /> | 
| `Cert` | XFCCCertDataCert is the entire client certificate in URL encoded PEM format.<br /> | 
| `Chain` | XFCCCertDataChain is the entire client certificate chain (including the leaf certificate) in URL encoded PEM format.<br /> | 
| `DNS` | XFCCCertDataDNS is the DNS type Subject Alternative Name field of the current client certificate.<br /> | 
| `URI` | XFCCCertDataURI is the URI type Subject Alternative Name field of the current client certificate.<br /> | 
| `Issuer` | XFCCCertDataIssuer is the Issuer field of the current client certificate.<br /> | 


#### XFCCForwardMode

_Underlying type:_ _string_

XFCCForwardMode defines how XFCC header is handled by Envoy Proxy.

_Appears in:_
- [XForwardedClientCert](#xforwardedclientcert)

| Value | Description |
| ----- | ----------- |
| `Sanitize` | XFCCForwardModeSanitize removes the XFCC header from the request. This is the default mode.<br /> | 
| `ForwardOnly` | XFCCForwardModeForwardOnly forwards the XFCC header in the request if the client connection is mTLS.<br /> | 
| `AppendForward` | XFCCForwardModeAppendForward appends the client certificate information to the request’s XFCC header and forward it if the client connection is mTLS.<br /> | 
| `SanitizeSet` | XFCCForwardModeSanitizeSet resets the XFCC header with the client certificate information and forward it if the client connection is mTLS.<br />The existing certificate information in the XFCC header is removed.<br /> | 
| `AlwaysForwardOnly` | XFCCForwardModeAlwaysForwardOnly always forwards the XFCC header in the request, regardless of whether the client connection is mTLS.<br /> | 


#### XForwardedClientCert



XForwardedClientCert configures how Envoy Proxy handle the x-forwarded-client-cert (XFCC) HTTP header.

_Appears in:_
- [HeaderSettings](#headersettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `mode` | _[XFCCForwardMode](#xfccforwardmode)_ |  false  |  | Mode defines how XFCC header is handled by Envoy Proxy.<br />If not set, the default mode is `Sanitize`. |
| `certDetailsToAdd` | _[XFCCCertData](#xfcccertdata) array_ |  false  |  | CertDetailsToAdd specifies the fields in the client certificate to be forwarded in the XFCC header.<br />Hash(the SHA 256 digest of the current client certificate) and By(the Subject Alternative Name)<br />are always included if the client certificate is forwarded.<br />This field is only applicable when the mode is set to `AppendForward` or<br />`SanitizeSet` and the client connection is mTLS. |


#### XForwardedForSettings



XForwardedForSettings provides configuration for using X-Forwarded-For headers for determining the client IP address.
Refer to https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_conn_man/headers#x-forwarded-for
for more details.

_Appears in:_
- [ClientIPDetectionSettings](#clientipdetectionsettings)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `numTrustedHops` | _integer_ |  false  |  | NumTrustedHops specifies how many trusted hops to count from the rightmost side of<br />the X-Forwarded-For (XFF) header when determining the original client’s IP address.<br />If NumTrustedHops is set to N, the client IP is taken from the Nth address from the<br />right end of the XFF header.<br />Example:<br />  XFF = "203.0.113.128, 203.0.113.10, 203.0.113.1"<br />  NumTrustedHops = 2<br />  → Trusted client address = 203.0.113.10<br />Only one of NumTrustedHops or TrustedCIDRs should be configured. |
| `trustedCIDRs` | _[CIDR](#cidr) array_ |  false  |  | TrustedCIDRs is a list of CIDR ranges to trust when evaluating<br />the remote IP address to determine the original client’s IP address.<br />When the remote IP address matches a trusted CIDR and the x-forwarded-for header was sent,<br />each entry in the x-forwarded-for header is evaluated from right to left<br />and the first public non-trusted address is used as the original client address.<br />If all addresses in x-forwarded-for are within the trusted list, the first (leftmost) entry is used.<br />Only one of NumTrustedHops and TrustedCIDRs must be set. |
| `disableXForwardedForAppend` | _boolean_ |  false  |  | DisableXForwardedForAppend configures Envoy Proxy to stop appending the downstream address<br />to the X-Forwarded-For header.<br />This only disables the automatic append behavior. It does not remove or sanitize<br />an incoming X-Forwarded-For header. |


#### XRateLimitHeadersOption

_Underlying type:_ _string_

XRateLimitHeadersOption controls whether X-RateLimit response headers are sent for a rate limit rule.
Valid values are "Off" and "DraftVersion03".
This allows per-rule override of the global X-RateLimit header setting in ClientTrafficPolicy.

_Appears in:_
- [RateLimitRule](#ratelimitrule)

| Value | Description |
| ----- | ----------- |
| `Off` | XRateLimitHeadersOptionDisabled disables X-RateLimit headers for this rate limit rule,<br />regardless of the global ClientTrafficPolicy setting.<br /> | 
| `DraftVersion03` | XRateLimitHeadersOptionDraftVersion03 enables X-RateLimit headers using RFC draft version 03<br />for this rate limit rule, regardless of the global ClientTrafficPolicy setting.<br /> | 


#### ZipkinTraceContextMode

_Underlying type:_ _string_

ZipkinTraceContextMode defines the trace context headers used by the Zipkin tracer.

_Appears in:_
- [ZipkinTracingProvider](#zipkintracingprovider)

| Value | Description |
| ----- | ----------- |
| `UseB3` | ZipkinTraceContextModeUseB3 uses B3 headers only, for both extraction and injection.<br /> | 
| `UseB3WithW3CPropagation` | ZipkinTraceContextModeUseB3WithW3CPropagation uses both B3 and W3C trace context headers.<br />Extraction: prefers B3 headers, falling back to the W3C traceparent header if B3 headers are absent.<br />Injection: emits both B3 and W3C traceparent headers.<br /> | 


#### ZipkinTracingProvider



ZipkinTracingProvider defines the Zipkin tracing provider configuration.

_Appears in:_
- [TracingProvider](#tracingprovider)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `enable128BitTraceId` | _boolean_ |  false  |  | Enable128BitTraceID determines whether a 128bit trace id will be used<br />when creating a new trace instance. If set to false, a 64bit trace<br />id will be used. |
| `disableSharedSpanContext` | _boolean_ |  false  |  | DisableSharedSpanContext determines whether the default Envoy behaviour of<br />client and server spans sharing the same span context should be disabled. |
| `traceContextMode` | _[ZipkinTraceContextMode](#zipkintracecontextmode)_ |  false  |  | TraceContextMode determines which trace context headers are used to extract<br />the trace context from downstream requests and to inject it into upstream requests.<br />Defaults to UseB3. |


#### ZoneAware



ZoneAware defines the configuration related to the distribution of requests between locality zones.

_Appears in:_
- [LoadBalancer](#loadbalancer)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `preferLocal` | _[PreferLocalZone](#preferlocalzone)_ |  false  |  | PreferLocalZone configures zone-aware routing to prefer sending traffic to the local locality zone. |
| `weightedZones` | _[WeightedZoneConfig](#weightedzoneconfig) array_ |  false  |  | WeightedZones configures weight-based traffic distribution across locality zones.<br />Traffic is distributed proportionally based on the sum of all zone weights. |


#### ZstdCompressionStrategy

_Underlying type:_ _string_

ZstdCompressionStrategy defines the compression strategies supported by the Zstd compressor.
The higher the value of the selected strategy, the more complex it is, resulting in stronger
and slower compression.

_Appears in:_
- [ZstdCompressor](#zstdcompressor)

| Value | Description |
| ----- | ----------- |
| `Default` |  | 
| `Fast` |  | 
| `DFast` |  | 
| `Greedy` |  | 
| `Lazy` |  | 
| `Lazy2` |  | 
| `BTLazy2` |  | 
| `BTOpt` |  | 
| `BTUltra` |  | 
| `BTUltra2` |  | 


#### ZstdCompressor



ZstdCompressor defines the config for the Zstd compressor.
The default values can be found here:
https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/compression/zstd/compressor/v3/zstd.proto#extension-envoy-compression-zstd-compressor

_Appears in:_
- [Compression](#compression)

| Field | Type | Required | Default | Description |
| ---   | ---  | ---      | ---     | ---         |
| `compressionLevel` | _integer_ |  false  |  | CompressionLevel sets the compression parameters according to the pre-defined<br />zstd compression level table, from 1 to 22. Note that the exact compression<br />parameters are dynamically determined, depending on both compression level and<br />source content size (when known). If not set, defaults to 3. |
| `enableChecksum` | _boolean_ |  false  |  | EnableChecksum specifies whether a 32-bits checksum of the content is written<br />at the end of the frame. If not set, defaults to false. |
| `strategy` | _[ZstdCompressionStrategy](#zstdcompressionstrategy)_ |  false  |  | Strategy selects the zstd compression strategy. The higher the value of the<br />selected strategy, the more complex it is, resulting in stronger and slower<br />compression. If not set, defaults to Default. |
| `chunkSize` | _integer_ |  false  |  | ChunkSize is the size in bytes of the compressor's next output buffer, from<br />4096 to 65536. If not set, defaults to 4096. |


