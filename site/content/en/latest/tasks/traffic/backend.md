---
title: "Backend Routing"
---

Envoy Gateway supports routing to native K8s resources such as `Service` and `ServiceImport`. The `Backend` API is a custom Envoy Gateway [extension resource][] that can used in Gateway-API [BackendObjectReference][].

## Motivation
The Backend API was added to support several use cases:
- Allowing users to integrate Envoy with services (Ext Auth, Rate Limit, ALS, ...) using Unix Domain Sockets, which are currently not supported by K8s.
- Simplify [routing to cluster-external backends][], which currently requires users to maintain both K8s `Service` and `EndpointSlice` resources.

## Warning

Similar to the K8s EndpointSlice API, the Backend API can be misused to allow traffic to be sent to otherwise restricted destinations, as described in [CVE-2021-25740][].
A Backend resource can be used to:
- Expose a Service or Pod that should not be accessible
- Reference a Service or Pod by a Route without appropriate Reference Grants
- Expose the Envoy Proxy localhost (including the Envoy admin endpoint)
- When configured as the `DynamicResolver` type, it can route traffic to any destination, effectively exposing all potential endpoints to clients. This can introduce security risks if not properly managed.

For these reasons, the Backend API is disabled by default in Envoy Gateway configuration. Envoy Gateway admins are advised to follow [upstream recommendations][] and restrict access to the Backend API using K8s RBAC.

### DynamicResolver

The `DynamicResolver` backend type is a general-purpose forward proxy: it routes requests to whatever host the client supplies, which is its intended function. Envoy Gateway provides a built-in post-DNS-resolution blocklist (enabled by default via the `DynamicResolverProtection` runtime flag) that prevents requests from reaching loopback addresses (including the Envoy admin API), the unspecified address (`0.0.0.0` / `::`), and cloud instance-metadata endpoints (IMDS).

The following ranges are blocked by `DynamicResolverProtection`:

| Range | Reason |
|---|---|
| `0.0.0.0/32`, `::/128` | IPv4/IPv6 unspecified address |
| `127.0.0.0/8`, `::1/128`, `::ffff:127.0.0.0/104` | IPv4/IPv6 loopback (including Envoy admin API) |
| `169.254.0.0/16`, `::ffff:169.254.0.0/112` | IPv4 link-local — covers IMDS for AWS (`169.254.169.254`), GCP (`169.254.169.254`), Azure (`169.254.169.254`), ECS task metadata (`169.254.170.2`), and OpenStack (`169.254.169.254`) |
| `fe80::/10` | IPv6 link-local — covers OpenStack IPv6 IMDS (`fe80::a9fe:a9fe`) |
| `100.100.100.200/32` | Alibaba Cloud IPv4 IMDS |
| `fd00:ec2::254/128` | AWS IPv6 IMDS |
| `fd20:ce::254/128` | GCP IPv6 metadata server |
| `fd00:baba::254/128` | Alibaba Cloud IPv6 metadata server |

In-cluster routing is a common use-case of `DynamicResolver` and is *not* blocked by default. Operators who want to forbid `DynamicResolver` routes from targeting internal endpoints can enable the `DynamicResolverInternalProtection` runtime flag, which additionally blocks RFC1918, IPv6 ULA, and CGNAT ranges.

When a request is blocked by the resolved-address filter, the client receives a **503** status code. Requests whose `Host` header matches a literal loopback address (e.g. `127.0.0.1`, `localhost`) are rejected with a **403** status code by a pre-DNS RBAC filter; other covered addresses are blocked post-DNS with a **503**. This applies to both HTTP routes using the dynamic forward proxy and TLS passthrough routes using the SNI dynamic forward proxy.

Regardless of which flags are enabled, operators are encouraged to apply defense-in-depth controls:

- **Kubernetes NetworkPolicy**: restrict which IPs and ports the Envoy proxy pods may reach.
- **SecurityPolicy authorization**: use `authorization` rules to explicitly allow only expected target hostnames or deny known-sensitive ones.
- **RBAC**: limit which tenants can create `Backend` resources of type `DynamicResolver` in namespaces attached to shared Gateways.

See the [Threat Model][threat-model] for broader guidance on `DynamicResolver` in multi-tenant deployments.

## Restrictions

The Backend API is currently supported only in the following BackendReferences:
- [HTTPRoute]: IP and FQDN endpoints, and a Kubernetes Service in the same namespace (`type: KubernetesService`)
- [TLSRoute]: IP and FQDN endpoints
- [Envoy Extension Policy] (ExtProc): IP, FQDN and unix domain socket endpoints
- [Security Policy]: IP and FQDN endpoints for the OIDC providers
- [EnvoyProxy]: IP, FQDN and unix domain socket endpoints

The Backend API supports attachment the following policies:
- [Backend TLS Policy][]

Certain restrictions apply on the value of hostnames and addresses. For example, the loopback IP address range, `localhost`, names ending in `.localhost`, and the loopback aliases `localhost.localdomain`, `ip6-localhost`, and `ip6-loopback` are forbidden unless the Host infrastructure provider is used. Hostname restrictions also apply to names with a trailing dot.

Envoy Gateway does not manage the lifecycle of unix domain sockets referenced by the Backend resource. Envoy Gateway admins are responsible for creating and mounting the sockets into the envoy proxy pod. The latter can be achieved by patching the envoy deployment using the [EnvoyProxy][] resource.

Envoy Gateway does not resolve DNS for FQDN endpoints and defers this responsibility to Envoy. When targeting a Kubernetes `Service` using a FQDN endpoint, Envoy will not consider Kubernetes `Endpoint` information (such as zone, draining status, specific pod IP).
As a result, features like load balancing, session persistence, draining and zone aware routing may not work as expected. When targeting a Kubernetes `Service`, consider using the `KubernetesService` endpoint type.

Single-label DNS names such as `ml-service` are also accepted:

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: backend-short-dns
spec:
  endpoints:
    - fqdn:
        hostname: ml-service
        port: 8080
```

Short names are resolved by Envoy using the DNS configuration of the Envoy proxy pods (e.g. search domains), not the namespace of the Backend resource. When the proxy pods run in a different namespace than the target Service, configure an explicit search domain via `dnsConfig` on the proxy pods using an [EnvoyProxy][] deployment patch. Allowing short names changes hostname validation only. DNS resolution does not by itself replace the HTTP `Host` header or TLS SNI with the canonical DNS target; configure the appropriate hostname and certificate validation for the upstream.

## Kubernetes Service Backends

A `Backend` with `type: KubernetesService` points at a `Service` in the same namespace. Envoy Gateway discovers the endpoints from the Service's EndpointSlices, the same way it does for a `Service` backendRef, so pod-level load balancing, session persistence, health checking, endpoint draining and zone-aware routing still apply. Backend settings such as `tls` and `appProtocols` are layered on top.

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: foo-mtls
  namespace: foo
spec:
  type: KubernetesService
  kubernetesService:
    name: foo-svc
    port: 5001
  appProtocols:
    - gateway.envoyproxy.io/h2c
```

The `appProtocols` on the Backend take precedence over the `appProtocol` of the Service port. The `endpoints` field must not be set for this type.

## Quickstart

### Prerequisites

{{< boilerplate prerequisites >}}

### Enable Backend

* By default [Backend][] is disabled. Lets enable it in the [EnvoyGateway][] startup configuration

* The default installation of Envoy Gateway installs a default [EnvoyGateway][] configuration and attaches it
  using a `ConfigMap`. In the next step, we will update this resource to enable Backend.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: v1
kind: ConfigMap
metadata:
  name: envoy-gateway-config
  namespace: envoy-gateway-system
data:
  envoy-gateway.yaml: |
    apiVersion: gateway.envoyproxy.io/v1alpha1
    kind: EnvoyGateway
    provider:
      type: Kubernetes
    gateway:
      controllerName: gateway.envoyproxy.io/gatewayclass-controller
    extensionApis:
      enableBackend: true
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resource to your cluster:

```yaml
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: envoy-gateway-config
  namespace: envoy-gateway-system
data:
  envoy-gateway.yaml: |
    apiVersion: gateway.envoyproxy.io/v1alpha1
    kind: EnvoyGateway
    provider:
      type: Kubernetes
    gateway:
      controllerName: gateway.envoyproxy.io/gatewayclass-controller
    extensionApis:
      enableBackend: true
```

{{% /tab %}}
{{< /tabpane >}}

{{< boilerplate rollout-envoy-gateway >}}

## Testing

### Route to External Backend

* In the following example, we will create a `Backend` resource that routes to httpbin.org:80 and a `HTTPRoute` that references this backend.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: backend
spec:
  parentRefs:
    - name: eg
  hostnames:
    - "www.example.com"
  rules:
    - backendRefs:
        - group: gateway.envoyproxy.io
          kind: Backend
          name: httpbin
      matches:
        - path:
            type: PathPrefix
            value: /
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: httpbin
  namespace: default
spec:
  endpoints:
    - fqdn:
        hostname: httpbin.org
        port: 80
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resources to your cluster:

```yaml
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: backend
spec:
  parentRefs:
    - name: eg
  hostnames:
    - "www.example.com"
  rules:
    - backendRefs:
        - group: gateway.envoyproxy.io
          kind: Backend
          name: httpbin
      matches:
        - path:
            type: PathPrefix
            value: /
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: httpbin
  namespace: default
spec:
  endpoints:
    - fqdn:
        hostname: httpbin.org
        port: 80

```

{{% /tab %}}
{{< /tabpane >}}

Get the Gateway address:

```shell
export GATEWAY_HOST=$(kubectl get gateway/eg -o jsonpath='{.status.addresses[0].value}')
```

Send a request and view the response:

```shell
curl -I -HHost:www.example.com http://${GATEWAY_HOST}/headers
```

### Dynamic Forward Proxy

Envoy Gateway can be configured as a dynamic forward proxy using the [Backend][] API by setting its type to `DynamicResolver`.
This allows Envoy Gateway to act as an HTTP proxy without needing prior knowledge of destination hostnames or IP addresses,
while still maintaining its advanced routing and traffic management capabilities.

Under the hood, Envoy Gateway uses the Envoy [Dynamic Forward Proxy](https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/http/http_proxy)
to implement this feature.

In the following example, we will create a `HTTPRoute` that references a `Backend` resource of type `DynamicResolver`.
This setup allows Envoy Gateway to dynamically resolve the hostname in the request and forward the traffic to the original
destination of the request.

#### Forwarding Based on the Original Host

Note: the TLS configuration in the following example is optional. It's only required if you want to use TLS to connect
to the backend service. The example uses the system well-known CA certificate to validate the backend service's certificate.
You can also use a custom CA certificate by specifying the `caCertificate` field in the `tls` section.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: dynamic-forward-proxy
spec:
  parentRefs:
    - name: eg
  rules:
    - backendRefs:
      - group: gateway.envoyproxy.io
        kind: Backend
        name: backend-dynamic-resolver
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: backend-dynamic-resolver
spec:
  type: DynamicResolver
  tls:
    wellKnownCACertificates: System
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resources to your cluster:

```yaml
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: dynamic-forward-proxy
spec:
  parentRefs:
    - name: eg
  rules:
    - backendRefs:
      - group: gateway.envoyproxy.io
        kind: Backend
        name: backend-dynamic-resolver
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: backend-dynamic-resolver
spec:
  type: DynamicResolver
  tls:
    wellKnownCACertificates: System
```

{{% /tab %}}
{{< /tabpane >}}

Get the Gateway address:

```shell
export GATEWAY_HOST=$(kubectl get gateway/eg -o jsonpath='{.status.addresses[0].value}')
```

Send a request to `gateway.envoyproxy.io` and view the response:

```shell
curl -HHost:gateway.envoyproxy.io http://${GATEWAY_HOST}
```

You can also send a request to any other domain, and Envoy Gateway will resolve the hostname and route the traffic accordingly:

```shell
curl -HHost:httpbin.org http://${GATEWAY_HOST}/get
```

#### Host Rewriting from a Custom Header

You can rewrite the host using a request header while still relying on the DynamicResolver backend to resolve that host.
Loopback hostnames/addresses (for example `localhost`, `127.0.0.1`, `::1`) are denied by default so rewritten hosts cannot
route to the proxy's own loopback interface. Add explicit allow/deny rules for other destinations with [SecurityPolicy][]
authorization when you want tighter controls.

> **Note:** The host-rewrite header must be sent exactly once per request. If the header appears more than once, Envoy Gateway denies the request with a 403 regardless of the header values.

Example: rewrite from a custom header and deny rewrites to `forbidden.com`.

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: HTTPRouteFilter
metadata:
  name: host-rewrite-from-header
  namespace: default
spec:
  urlRewrite:
    hostname:
      type: Header
      header: x-dynamic-host-header
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: my-dynamic-resolver-route
  namespace: default
spec:
  parentRefs:
    - name: eg
  rules:
    - backendRefs:
        - group: gateway.envoyproxy.io
          kind: Backend
          name: backend-dynamic-resolver
      filters:
        - type: ExtensionRef
          extensionRef:
            group: gateway.envoyproxy.io
            kind: HTTPRouteFilter
            name: host-rewrite-from-header
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: SecurityPolicy
metadata:
  name: deny-forbidden-rewrites
  namespace: default
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: my-dynamic-resolver-route
  authorization:
    defaultAction: Allow
    rules:
      - name: disallow-forbidden-hosts
        action: Deny
        principal:
          headers:
            - name: x-dynamic-host-header
              values:
                - forbidden.com
```

#### SNI Based Forwarding

A `DynamicResolver` `Backend` can also be referenced by a [TLSRoute][] to forward TLS traffic based on the Server Name
Indication (SNI) of the incoming connection. Envoy Gateway resolves the upstream host from the SNI and forwards the
TLS bytes unchanged (TLS passthrough), without needing prior knowledge of the destination hostnames.

Under the hood, Envoy Gateway uses the Envoy [SNI Dynamic Forward Proxy](https://www.envoyproxy.io/docs/envoy/latest/configuration/listeners/network_filters/sni_dynamic_forward_proxy_filter)
network filter. The upstream connection always targets port `443`. Loopback hostnames/addresses (for example `localhost`,
`127.0.0.1`, `::1`) presented as the SNI are denied by default so they cannot route to the proxy's own loopback interface.

The referenced `Backend` must be the only backend of the route, and the parent Gateway listener must use TLS `Passthrough`
mode.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
---
apiVersion: gateway.networking.k8s.io/v1alpha2
kind: TLSRoute
metadata:
  name: sni-dynamic-forward-proxy
spec:
  parentRefs:
    - name: eg
  hostnames:
    - "foo.example.com"
    - "bar.example.com"
  rules:
    - backendRefs:
        - group: gateway.envoyproxy.io
          kind: Backend
          name: backend-dynamic-resolver
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: backend-dynamic-resolver
spec:
  type: DynamicResolver
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resources to your cluster:

```yaml
---
apiVersion: gateway.networking.k8s.io/v1alpha2
kind: TLSRoute
metadata:
  name: sni-dynamic-forward-proxy
spec:
  parentRefs:
    - name: eg
  hostnames:
    - "foo.example.com"
    - "bar.example.com"
  rules:
    - backendRefs:
        - group: gateway.envoyproxy.io
          kind: Backend
          name: backend-dynamic-resolver
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: Backend
metadata:
  name: backend-dynamic-resolver
spec:
  type: DynamicResolver
```

{{% /tab %}}
{{< /tabpane >}}

[threat-model]: ../security/threat-model
[Backend]: ../../../api/extension_types#backend
[routing to cluster-external backends]: ./../../tasks/traffic/routing-outside-kubernetes.md
[BackendObjectReference]: {{<gateway-api-spec>}}#backendobjectreference
[extension resource]: https://gateway-api.sigs.k8s.io/guides/getting-started/migrating-from-ingress/#approach-to-extensibility
[CVE-2021-25740]: https://nvd.nist.gov/vuln/detail/CVE-2021-25740
[upstream recommendations]: https://github.com/kubernetes/kubernetes/issues/103675
[HTTPRoute]: https://gateway-api.sigs.k8s.io/reference/api-types/httproute/
[TLSRoute]: {{<gateway-api-spec>}}#tlsroute
[Envoy Extension Policy]: ../../../api/extension_types#envoyextensionpolicy
[Security Policy]: ../../../api/extension_types#oidcprovider
[Backend TLS Policy]: https://gateway-api.sigs.k8s.io/reference/api-types/policy/backendtlspolicy/
[EnvoyProxy]: ../../../api/extension_types#envoyproxy
[EnvoyGateway]: ../../../api/extension_types#envoygateway
[SecurityPolicy]: ../../../api/extension_types#securitypolicy
