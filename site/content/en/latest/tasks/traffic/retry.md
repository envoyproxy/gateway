---
title: Retry
---

{{% alert color="warning" %}}
Starting from `v1.3`, Envoy Gateway supports [HTTPRoute Retries(GEP-1731)][],
this setting in the core Gateway API takes precedence over the BackendTrafficPolicy configuration.
{{% /alert %}}

A retry setting specifies the maximum number of times an Envoy proxy attempts to connect to a service if the initial call fails. Retries can enhance service availability and application performance by making sure that calls don’t fail permanently because of transient problems such as a temporarily overloaded service or network. The interval between retries prevents the called service from being overwhelmed with requests.

Envoy Gateway supports the following retry settings:
- **NumRetries**: is the number of retries to be attempted. Defaults to 2.
- **RetryOn**: specifies the retry trigger condition.
- **PerRetryPolicy**: is the retry policy to be applied per retry attempt.

Envoy Gateway introduces a new CRD called [BackendTrafficPolicy][] that allows the user to describe their desired retry settings. This instantiated resource can be linked to a [Gateway][], [HTTPRoute][] or [GRPCRoute][] resource.

**Note**: There are distinct circuit breaker counters for each `BackendReference` in an `xRoute` rule. Even if a `BackendTrafficPolicy` targets a `Gateway`, each `BackendReference` in that gateway still has separate circuit breaker counter.

## Prerequisites

{{< boilerplate prerequisites >}}

## Test and customize retry settings

Before applying a `BackendTrafficPolicy` with retry setting to a route, let's test the default retry settings.

```shell
curl -v -H "Host: www.example.com" "http://${GATEWAY_HOST}/status/500"
```

It will return `500` response immediately.

```console
*   Trying 172.18.255.200:80...
* Connected to 172.18.255.200 (172.18.255.200) port 80
> GET /status/500 HTTP/1.1
> Host: www.example.com
> User-Agent: curl/8.4.0
> Accept: */*
>
< HTTP/1.1 500 Internal Server Error
< date: Fri, 01 Mar 2024 15:12:55 GMT
< content-length: 0
<
* Connection #0 to host 172.18.255.200 left intact
```

Let's create a `BackendTrafficPolicy` with a retry setting.

The request will be retried 5 times with a 100ms base interval and a 10s maximum interval.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: retry-for-route
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: backend
  retry:
    numRetries: 5
    perRetry:
      backOff:
        baseInterval: 100ms
        maxInterval: 10s
      timeout: 250ms
    retryOn:
      httpStatusCodes:
        - 500
      triggers:
        - connect-failure
        - retriable-status-codes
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
  name: retry-for-route
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: backend
  retry:
    numRetries: 5
    perRetry:
      backOff:
        baseInterval: 100ms
        maxInterval: 10s
      timeout: 250ms
    retryOn:
      httpStatusCodes:
        - 500
      triggers:
        - connect-failure
        - retriable-status-codes
```

{{% /tab %}}
{{< /tabpane >}}

Execute the test again.

```shell
curl -v -H "Host: www.example.com" "http://${GATEWAY_HOST}/status/500"
```

It will return `500` response after a few while.

```console
*   Trying 172.18.255.200:80...
* Connected to 172.18.255.200 (172.18.255.200) port 80
> GET /status/500 HTTP/1.1
> Host: www.example.com
> User-Agent: curl/8.4.0
> Accept: */*
>
< HTTP/1.1 500 Internal Server Error
< date: Fri, 01 Mar 2024 15:15:53 GMT
< content-length: 0
<
* Connection #0 to host 172.18.255.200 left intact
```

Let's check the stats to see the retry behavior.

```shell
egctl x stats envoy-proxy -n envoy-gateway-system -l gateway.envoyproxy.io/owning-gateway-name=eg,gateway.envoyproxy.io/owning-gateway-namespace=default | grep "envoy_cluster_upstream_rq_retry{envoy_cluster_name=\"httproute/default/backend/rule/0\"}"
```

You will expect to see the stats.

```console
envoy_cluster_upstream_rq_retry{envoy_cluster_name="httproute/default/backend/rule/0"} 5
```

## Retry a stalled upstream with a per-attempt idle timeout

`perRetry.timeout` applies to every attempt, including the initial one, and bounds the total duration of the attempt.
Setting it short enough to catch an upstream that is connected but silent also cuts healthy responses that are
simply long-running, such as long-polling or server-streaming responses.

`perRetry.idleTimeout` is idle-gap based instead: the timer is reset whenever response data is received from the
upstream, so an attempt is only considered failed when the upstream stops sending data for the configured duration.
A failed attempt is then retried according to the configured `retryOn` triggers, which allows the request to fail
over to another endpoint. Like `perRetry.timeout`, it applies to every attempt including the initial one, and only starts
after the entire request has been received and a connection to the upstream has been obtained.

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: retry-idle-timeout
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: HTTPRoute
      name: backend
  retry:
    numRetries: 3
    retryOn:
      triggers:
        - reset
    perRetry:
      idleTimeout: 60s
```

[HTTPRoute Retries(GEP-1731)]: https://gateway-api.sigs.k8s.io/geps/gep-1731/
[BackendTrafficPolicy]: ../../../api/extension_types#backendtrafficpolicy
[Gateway]: https://gateway-api.sigs.k8s.io/reference/api-types/gateway/
[HTTPRoute]: https://gateway-api.sigs.k8s.io/reference/api-types/httproute/
[GRPCRoute]: https://gateway-api.sigs.k8s.io/reference/api-types/grpcroute/
