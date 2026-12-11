---
title: "Dedicated Rate Limit Service"
---

By default, [global rate limiting][Global Rate Limit] uses a single rate limit service (RLS) and Redis, configured once in
the [EnvoyGateway][] `rateLimit` setting and shared by every Gateway the control plane manages. They all share its
capacity, its failures, and its `timeout` and `failClosed` behavior.

A **dedicated rate limit service** is an RLS that Envoy Gateway deploys for a single Gateway, with its own Redis
connection and its own `timeout`, `failClosed`, telemetry and connection settings. Use it when:

* one team's traffic must not be able to overload or break rate limiting for other teams;
* Gateways need different `timeout` or `failClosed` behavior, or different Redis backends;
* you want global rate limiting for some Gateways without running a shared RLS at all.

Envoy Gateway deploys and configures the RLS; you provide Redis. Several RLS may use the same Redis, so capacity and
failure isolation also depend on the Redis backends you supply. Each dedicated RLS accepts calls only from clients
holding its Gateway's client certificate, which Envoy Gateway delivers to the Gateway's proxies.

Dedicated RLS has the following limitations:

* It is set on the `EnvoyProxy` referenced by a Gateway's `spec.infrastructure.parametersRef`. `rateLimit` on a
  GatewayClass `EnvoyProxy` is ignored and is never inherited through `mergeType`.
* Merged Gateways (`mergeGateways`) keep using the shared RLS. `rateLimit` on their `EnvoyProxy` is ignored without
  a warning.
* Only the built-in Kubernetes provider is supported.
* Redis is the only supported backend.

Tracking issue: [#10520](https://github.com/envoyproxy/gateway/issues/10520).

## Prerequisites

### Install Envoy Gateway

{{< boilerplate prerequisites >}}

### Install Redis

Install a Redis instance that the dedicated RLS can reach, for example by following the
[Global Rate Limit][Global Rate Limit] task.

## Enable dedicated rate limit services

Dedicated RLS is disabled by default. Enabling it lets anyone who can author a Gateway's `EnvoyProxy` run an RLS workload
with the same reach as the proxy workload settings there; see [Tenant isolation](#tenant-isolation).

Two settings are needed: the Helm value `dedicatedRateLimit.rbac.enabled`, which grants the controller write access to
Secrets where dedicated RLS run, and `extensionApis.enableDedicatedRateLimit` in the [EnvoyGateway][] configuration,
which turns the feature on. Set the Helm value before, or together with, the setting:

```shell
helm upgrade eg oci://docker.io/envoyproxy/gateway-helm \
  --set dedicatedRateLimit.rbac.enabled=true \
  --set config.envoyGateway.extensionApis.enableDedicatedRateLimit=true \
  --reuse-values \
  -n envoy-gateway-system
```

{{< boilerplate rollout-envoy-gateway >}}

In [Gateway Namespace Mode][] without a list of watched namespaces, the Helm value grants write access to Secrets in
every namespace of the cluster. If you manage RBAC yourself (`rbac.create=false`), grant the controller `create`,
`update` and `delete` on Secrets in the controller namespace, or in each Gateway namespace in Gateway Namespace Mode.

## Configure a dedicated rate limit service

Store the Redis URL in a Secret in the namespace where the RLS runs. This example uses the default controller namespace.
In [Gateway Namespace Mode][], create the Secret in the Gateway's namespace instead:

```shell
kubectl create namespace team-a
kubectl create secret generic team-a-redis -n envoy-gateway-system \
  --from-literal=url=redis.redis-system.svc.cluster.local:6379
```

Add `rateLimit` to the Gateway's `EnvoyProxy`. It takes the same settings as `EnvoyGateway.rateLimit`, plus optional
workload settings; see the [EnvoyProxy][] API reference. Both the Redis URL Secret and any Redis TLS client certificate
Secret must be in the RLS namespace; when changing deployment modes, create them in the new namespace before switching.
In default mode, these references can select Secrets in the controller namespace without a ReferenceGrant, so restrict
who can configure dedicated RLS.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: team-a
  namespace: team-a
spec:
  rateLimit:
    backend:
      type: Redis
      redis:
        urlRef:
          secretKeyRef:
            name: team-a-redis
            key: url
    timeout: 50ms
    failClosed: true
    deployment:
      replicas: 3
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: team-a
  namespace: team-a
spec:
  gatewayClassName: eg
  infrastructure:
    parametersRef:
      group: gateway.envoyproxy.io
      kind: EnvoyProxy
      name: team-a
  listeners:
  - name: http
    protocol: HTTP
    port: 80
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
  name: team-a
  namespace: team-a
spec:
  rateLimit:
    backend:
      type: Redis
      redis:
        urlRef:
          secretKeyRef:
            name: team-a-redis
            key: url
    timeout: 50ms
    failClosed: true
    deployment:
      replicas: 3
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: team-a
  namespace: team-a
spec:
  gatewayClassName: eg
  infrastructure:
    parametersRef:
      group: gateway.envoyproxy.io
      kind: EnvoyProxy
      name: team-a
  listeners:
  - name: http
    protocol: HTTP
    port: 80
```

{{% /tab %}}
{{< /tabpane >}}

Rate limit rules are configured with [BackendTrafficPolicy][] exactly as in the [Global Rate Limit][] task. Routes on
this Gateway are rate limited by its dedicated RLS.

## Verify

Check the Gateway's `RateLimitCredentialsValid` condition:

```shell
kubectl get gateway team-a -n team-a \
  -o jsonpath='{.status.conditions[?(@.type=="RateLimitCredentialsValid")]}'
```

`True` means Envoy Gateway validated the Redis credentials. `False` reports an invalid credential, such as a missing
Secret or a malformed Redis URL. While it is `False`, new RLS pods do not start; running pods keep serving. Check the
Deployment separately to verify that the RLS is running:

```shell
kubectl get deployments -A \
  -l gateway.envoyproxy.io/ratelimit-scope=gateway,gateway.envoyproxy.io/owning-gateway-namespace=team-a,gateway.envoyproxy.io/owning-gateway-name=team-a
```

The RLS runs next to the Gateway's proxies: in the controller namespace by default, or in the Gateway's namespace in
[Gateway Namespace Mode][].

The condition does not cover provisioning. If the Deployment is missing or out of date, check the Envoy Gateway logs for
errors such as missing Secret permissions or a missing `envoy-rate-limit-ca` Secret. Envoy Gateway does not retry a
failed provisioning; it tries again when the Gateway, its `EnvoyProxy`, a referenced Redis Secret, or the
`envoy-rate-limit-ca` Secret changes. After fixing a cause that changes none of them, such as RBAC, restart Envoy
Gateway.

## Shared rules

Rules with `shared: true` share one bucket only among targets **that use the same RLS**, even when the RLS use the same
Redis. Envoy Gateway does not warn when a shared rule's targets use more than one RLS. To enforce one bucket across
Gateways, keep them on the shared RLS.

## Custom certificates

Dedicated RLS use a separate CA, the `envoy-rate-limit-ca` Secret in the controller namespace. The certgen job creates
it when it is missing, also when you supply your own control plane certificates (see [Custom Certificates][]). If you
install without the certgen job, create it yourself before enabling dedicated RLS: a self-signed CA of type
`kubernetes.io/tls`. For example, with cert-manager:

```yaml
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: envoy-rate-limit-ca
  namespace: envoy-gateway-system
spec:
  isCA: true
  commonName: envoy-rate-limit-ca
  secretName: envoy-rate-limit-ca
  duration: 43800h
  privateKey:
    algorithm: RSA
    size: 2048
  issuerRef:
    name: selfsigned-issuer
    kind: Issuer
```

Do not point cert-manager at a CA Secret that certgen already created. Renewing the CA replaces its key, and every
certificate it issued stops being trusted until Envoy Gateway reissues them. Set `duration` long enough, and replace the
CA deliberately rather than through automatic renewal.

The certificates Envoy Gateway issues from this CA are valid for five years and are not renewed automatically; monitor
their expiry.

## Tenant isolation

Enabling dedicated RLS does not by itself isolate tenants. Restrict who can author `EnvoyProxy` resources, or restrict
their workload fields with admission policy, and limit who can read Secrets in the controller namespace: the RLS CA key
there can impersonate any Gateway. Gateway owners choose the Redis and telemetry addresses the RLS connects to; restrict
that egress with a NetworkPolicy if needed.

In the default deployment mode, the proxy xDS server trusts proxies to request only their own Gateway's configuration,
which carries the Gateway's RLS client certificate. A workload holding proxy xDS credentials can therefore call any
Gateway's dedicated RLS. In [Gateway Namespace Mode][], the xDS server checks the proxy's service account, so each
Gateway's proxies get only their own certificate.

Deleting a referenced Redis Secret sets `RateLimitCredentialsValid` to `False`, but is **not** a reliable way to cut off
Redis access: running pods keep their credentials. To stop an RLS from using credentials, revoke them at Redis by changing the
password or ACL, or revoking the client certificate.

## Changing the configuration

Moving a Gateway between the shared RLS and a dedicated one, by adding or removing `rateLimit`, can briefly let requests
bypass limits, **even with `failClosed: true`**, and counters may start from zero. If you need continuous enforcement,
gate traffic to the Gateway during the change and verify rate limiting before restoring it.

Turning off `enableDedicatedRateLimit` moves every such Gateway at once and leaves the dedicated RLS resources in place.
Remove `rateLimit` from each `EnvoyProxy` first, then turn the setting off.

## Clean-up

To remove the resources created in this task:

```shell
kubectl delete gateway/team-a envoyproxy/team-a -n team-a
kubectl delete secret/team-a-redis -n envoy-gateway-system
```

Envoy Gateway removes a dedicated RLS when its Gateway is deleted or drops `rateLimit`, also when that happens while
Envoy Gateway is stopped. Resources are left behind after the feature is turned off, or when Envoy Gateway cannot delete
them, for example in the old namespace after the deployment mode changes and the controller lost access there. They are
also left behind when `mergeGateways` is enabled and the Gateway's `parametersRef` is removed while Envoy Gateway is
stopped. Delete them by their labels, in the namespace they run in:

```shell
kubectl delete deployment,service,hpa,pdb,serviceaccount,configmap,secret -n <rls-namespace> \
  -l 'gateway.envoyproxy.io/ratelimit-scope=gateway,gateway.envoyproxy.io/owning-gateway-namespace=<gateway-namespace>,gateway.envoyproxy.io/owning-gateway-name=<gateway-name>'
```

[Global Rate Limit]: ../global-rate-limit
[Gateway Namespace Mode]: ../../operations/gateway-namespace-mode
[Custom Certificates]: ../../../install/custom-cert
[BackendTrafficPolicy]: ../../../api/extension_types#backendtrafficpolicy
[EnvoyProxy]: ../../../api/extension_types#envoyproxy
[EnvoyGateway]: ../../../api/extension_types#envoygateway
