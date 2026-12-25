---
title: "Merge Backends"
---

{{% alert title="Notice" color="warning" %}}

Merge Backends is an experimental feature. Its behavior and configuration may change in future releases.

{{% /alert %}}

By default, Envoy Gateway creates one Envoy cluster per route rule, even when many rules send traffic to the same
backend. With `mergeBackends` enabled in the [EnvoyProxy][] resource, routes that reference the same backend share a
single Envoy cluster instead.

Merging backends is useful when:

* Many routes or rules point to a small set of backends, for example one Service exposed under many hostnames or paths.
* Active health checks put noticeable load on backends, because each cluster checks every endpoint on its own.
* Envoy configuration size, memory usage, or the number of per-cluster metrics grows with the number of routes.

It brings little benefit in these cases:

* Each backend is used by only one rule. The backend still moves to a per-backend cluster, but no other route shares it.
  A rule with several backends can even get more clusters: one per backend instead of one for the whole rule.
* Most routes have their own backend settings, since those routes [keep their own cluster](#when-a-backend-is-merged).

## Benefits

Since the number of clusters follows the number of backends instead of the number of route rules:

* **Smaller xDS configuration**: fewer clusters and endpoint assignments are sent to and stored by each Envoy Proxy.
* **Lower Envoy Proxy memory usage**: each cluster carries its own endpoints, health check state, connection pools, and stats, so fewer clusters use less memory.
* **Less health check traffic**: each Envoy Proxy checks a backend's endpoints once, not once per route rule.
* **Fewer metrics**: there is one set of cluster metrics per backend.
* **Better connection reuse**: all routes to a backend share its upstream connection pools.
* **Per-backend settings**: a [BackendTrafficPolicy][] can [target a backend directly](#configure-a-merged-backend).

## How it works

Assume three HTTPRoutes, `backend`, `orders` and `payments`, that all reference port 3000 of the `backend` Service:

| | Envoy clusters |
| --- | --- |
| Default | `httproute/default/backend/rule/0`<br />`httproute/default/orders/rule/0`<br />`httproute/default/payments/rule/0` |
| With `mergeBackends` | `service/default/backend/3000/http` |

Routes share a cluster when their backendRefs have the same kind, namespace, name, and port, and use the same
application protocol, on the same Gateway. For example, an HTTPRoute and a GRPCRoute that reference the same Service
port get separate clusters if one uses HTTP and the other gRPC. Clusters are never shared between Gateways.

Matching, filters, timeouts, and retries of a route rule stay on the route, so they can still differ between routes that
share a cluster.

When an HTTPRoute or GRPCRoute rule has several backendRefs, each of them is evaluated separately. The rule then splits
traffic between the resulting clusters according to the backendRef weights.

## Prerequisites

{{< boilerplate prerequisites >}}

The verification steps below also use [egctl][] and [jq][].

## Configuration

Create two more HTTPRoutes that reference the `backend` Service from the Quickstart:

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: orders
spec:
  parentRefs:
  - name: eg
  hostnames:
  - "www.example.com"
  rules:
  - matches:
    - path:
        type: PathPrefix
        value: /orders
    backendRefs:
    - name: backend
      port: 3000
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: payments
spec:
  parentRefs:
  - name: eg
  hostnames:
  - "www.example.com"
  rules:
  - matches:
    - path:
        type: PathPrefix
        value: /payments
    backendRefs:
    - name: backend
      port: 3000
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
  name: orders
spec:
  parentRefs:
  - name: eg
  hostnames:
  - "www.example.com"
  rules:
  - matches:
    - path:
        type: PathPrefix
        value: /orders
    backendRefs:
    - name: backend
      port: 3000
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: payments
spec:
  parentRefs:
  - name: eg
  hostnames:
  - "www.example.com"
  rules:
  - matches:
    - path:
        type: PathPrefix
        value: /payments
    backendRefs:
    - name: backend
      port: 3000
```

{{% /tab %}}
{{< /tabpane >}}

List the Envoy clusters. Each HTTPRoute has its own:

```shell
egctl config envoy-proxy cluster -n envoy-gateway-system \
  -l gateway.envoyproxy.io/owning-gateway-name=eg -o json \
  | jq -r '.[][].dynamicActiveClusters[].cluster.name'
```

```console
httproute/default/backend/rule/0
httproute/default/orders/rule/0
httproute/default/payments/rule/0
```

Enable `mergeBackends` in an EnvoyProxy resource, and reference it from the Gateway:

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: merge-backends
spec:
  mergeBackends: {}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: eg
spec:
  gatewayClassName: eg
  infrastructure:
    parametersRef:
      group: gateway.envoyproxy.io
      kind: EnvoyProxy
      name: merge-backends
  listeners:
  - name: http
    port: 80
    protocol: HTTP
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resources to your cluster:

```yaml
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: merge-backends
spec:
  mergeBackends: {}
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: eg
spec:
  gatewayClassName: eg
  infrastructure:
    parametersRef:
      group: gateway.envoyproxy.io
      kind: EnvoyProxy
      name: merge-backends
  listeners:
  - name: http
    port: 80
    protocol: HTTP
```

{{% /tab %}}
{{< /tabpane >}}

List the Envoy clusters again. The three HTTPRoutes now share one:

```console
service/default/backend/3000/http
```

`mergeBackends` can also be set in the EnvoyProxy of the GatewayClass, or in the default EnvoyProxy settings of the
EnvoyGateway configuration. The EnvoyProxy of the Gateway takes precedence, then the one of the GatewayClass. A Gateway
whose EnvoyProxy does not set `mergeBackends` still uses the value from the GatewayClass or the default settings.

### Merge only selected backends

Use `selector` to enable merging gradually. Only backends whose Service, ServiceImport, or [Backend][] resource has
matching labels are merged:

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: merge-backends
spec:
  mergeBackends:
    selector:
      matchLabels:
        example.com/merge-backends: "true"
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resource to your cluster:

```yaml
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: merge-backends
spec:
  mergeBackends:
    selector:
      matchLabels:
        example.com/merge-backends: "true"
```

{{% /tab %}}
{{< /tabpane >}}

The clusters are separate again, because the `backend` Service does not have the label yet. Add it to merge them:

```shell
kubectl label service backend example.com/merge-backends=true
```

### Configure a merged backend

A BackendTrafficPolicy can target a Service, ServiceImport, or Backend directly. The settings apply to the merged
cluster, and therefore to all routes that share it:

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: backend-circuit-breaker
spec:
  targetRefs:
  - group: ""
    kind: Service
    name: backend
  mergeType: StrategicMerge
  circuitBreaker:
    maxConnections: 2048
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resource to your cluster:

```yaml
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: backend-circuit-breaker
spec:
  targetRefs:
  - group: ""
    kind: Service
    name: backend
  mergeType: StrategicMerge
  circuitBreaker:
    maxConnections: 2048
```

{{% /tab %}}
{{< /tabpane >}}

`mergeType` is required for these policies. The policy is merged with the BackendTrafficPolicy that targets the whole
Gateway, if there is one.

The policy only takes effect where the backend is merged. Otherwise, it reports `Accepted: False` for the Gateway:

| Reason | Meaning |
| --- | --- |
| `Disabled` | `mergeBackends` is not enabled for the Gateway. |
| `NotMerged` | `mergeBackends` is enabled, but the backend has no merged cluster on the Gateway. |

If only some of the targets of a policy are merged, the policy is accepted and has a `Warning` condition with the reason
`NotMerged` instead.

Policies that target a backend have these restrictions:

* Only settings of the cluster are allowed. Settings that belong to a route, such as `retry`, `rateLimit`,
  `faultInjection`, `routingType`, and `timeout.http.requestTimeout`, are rejected, and so is `ConsistentHash` load
  balancing.
* `targetSelectors` and `sectionName` are not supported.
* One policy cannot target both backends and other resources, such as a Gateway or an HTTPRoute.

## When a backend is merged

All Services, ServiceImports, and Backends referenced by an HTTPRoute, GRPCRoute, TLSRoute, TCPRoute, or UDPRoute are
merged, unless sharing the cluster could change the behavior of one of the routes. In that case, the route keeps its own
cluster, while other routes can still share the merged one. This is not an error and is not reported in the route
status.

A backendRef is **not** merged in the following cases.

**Because of the backend or backendRef:**

* The backend does not match the `selector`.
* The backendRef has `filters`. Filters of the route rule do not matter.
* The backend is a Backend of type `DynamicResolver`, or a custom backend handled by an [extension server][].
* The backendRef is invalid, or its backend has no ready endpoints. This is reported in the route status, and requests
  for it fail in the same way as without `mergeBackends`. For example, one Backend cannot mix FQDN endpoints with IP or
  Unix endpoints. Other valid backendRefs of the same rule can still be merged.
* The backendRef of a TCPRoute, TLSRoute or UDPRoute has a `weight` of 0. If it could otherwise be merged, it gets
  no cluster. On HTTPRoute and GRPCRoute, weight-0 backendRefs follow the same merging rules as other backendRefs.

**Because of the route rule:**

* An HTTPRoute rule uses the `backendPriority` filter.
* An HTTPRoute or GRPCRoute rule with several backendRefs uses session persistence, or one of its Backends sets
  `fallback: true`. These features need all backends of the rule in one cluster.
* A TCPRoute or UDPRoute has more than one backendRef, or a TLSRoute references more than one distinct backend across
  its rules. These routes can only forward to a single cluster.

**Because of a policy:**

* A BackendTrafficPolicy that targets a listener, a ListenerSet, a route, or a route rule sets any of these fields:
  `admissionControl`, `circuitBreaker`, `connection`, `dns`, `healthCheck`, `http1`, `http2`, `http3`,
  `loadBalancer`, `proxyProtocol`, `tcpKeepalive`, `timeout`, or `useClientProtocol`.
* A BackendTrafficPolicy that targets a route or a route rule does not set `mergeType`, whatever other fields it
  sets. Such a policy replaces the settings of the Gateway instead of adding to them.
* The `routingType` that applies to the route is different from the one of the Gateway.
* A ClientTrafficPolicy that targets a listener or a ListenerSet sets `http1`, unless the
  `ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly` runtime flag is enabled.

Policies that target the whole Gateway do not prevent merging, because they apply equally to all routes.

To add route settings such as `retry` or `rateLimit` and keep the backend merged, set `mergeType` in the
BackendTrafficPolicy. Move settings from the list above to a policy that targets the Gateway or the backend.

{{% alert title="Note" color="primary" %}}
Listener policies are evaluated for each listener. A route attached to several listeners can use the merged cluster on
one listener and its own cluster on another.
{{% /alert %}}

## Limitations

### Set a hostname for active health checks

{{% alert title="Warning" color="warning" %}}
Without an explicit `hostname`, active HTTP and gRPC health checks of a merged backend can fail even though the backend
is healthy.
{{% /alert %}}

Without merging, a health check uses the hostname of the route by default. A merged cluster is not tied to one route, so
Envoy sends the cluster name, such as `service/default/backend/3000/http`, as the `Host` or `:authority` header. Many
servers reject it as invalid. Unless the endpoints of a Backend define a `hostname`, set it in the health check before you
enable `mergeBackends`:

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: health-check
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: Gateway
    name: eg
  healthCheck:
    active:
      type: HTTP
      http:
        hostname: www.example.com
        path: /
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resource to your cluster:

```yaml
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: health-check
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: Gateway
    name: eg
  healthCheck:
    active:
      type: HTTP
      http:
        hostname: www.example.com
        path: /
```

{{% /tab %}}
{{< /tabpane >}}

If backends need different hostnames, use a policy that [targets the backend](#configure-a-merged-backend) instead. See
[Health Checks][BackendTrafficPolicy HealthCheck] for all fields.

### Circuit breakers are shared

Connection and request limits apply to the cluster, so all routes that share it count against the same limits. The
default limit of 1024 may be too low for the combined traffic of many routes. Review your
[circuit breaker][] settings before you enable `mergeBackends`.

### Rules with several backends do not shift traffic between them

Without merging, the backends of a rule are usually placed in one cluster, and Envoy can send traffic to the remaining
backends when health checks or outlier detection mark all endpoints of one backend as unhealthy. Merged backends are
separate clusters, so each one keeps its share of the traffic based on its weight, and the requests sent to the unhealthy
backend fail.

If you rely on this behavior, use `fallback` or `backendPriority`, which keep the backends of the rule in one cluster,
or exclude these backends with the `selector`.

### Cluster names change

Enabling or disabling `mergeBackends`, or changing whether a backend is merged, replaces the Envoy clusters. Upstream
connections are opened again, and the metrics of the new clusters start from zero. Also update everything that refers to
cluster names:

* Dashboards and alerts that use cluster metrics. Metrics of a merged cluster cannot be broken down by route.
* Access logs that use `%UPSTREAM_CLUSTER%`.
* EnvoyPatchPolicy resources that patch a cluster by name. A patch to a merged cluster affects all routes that share it.

If `telemetry.metrics.clusterStatName` is set in the EnvoyProxy, the metrics of a merged cluster are named
`<namespace>/<name>` after the backend, regardless of the configured pattern.

### Other limitations

* `mergeBackends` cannot be used together with `mergeGateways`. A Gateway for which both are enabled is not accepted.
* Only the backendRefs of routes are merged. Backends used by a `RequestMirror` filter, or as external services of a
  SecurityPolicy or an EnvoyExtensionPolicy, always have their own cluster.

## Clean-Up

Follow the steps from the [Quickstart](../../quickstart) to uninstall Envoy Gateway and the example manifest.

Delete the resources created in this task:

```shell
kubectl delete httproute/orders httproute/payments envoyproxy/merge-backends \
  backendtrafficpolicy/backend-circuit-breaker backendtrafficpolicy/health-check --ignore-not-found
```

[EnvoyProxy]: ../../../api/extension_types#envoyproxy
[Backend]: ../backend
[BackendTrafficPolicy]: ../../../concepts/gateway_api_extensions/backend-traffic-policy
[BackendTrafficPolicy HealthCheck]: ../../../api/extension_types#healthcheck
[circuit breaker]: ../circuit-breaker
[egctl]: ../../operations/egctl
[extension server]: ../../extensibility/extension-server
[jq]: https://jqlang.org/
