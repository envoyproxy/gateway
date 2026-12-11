---
title: "Dedicated Rate Limit Service"
---

## Problem

Envoy Gateway currently uses one shared rate limit service (RLS) and one Redis configuration for all
Gateways it manages. Gateways share capacity, failure exposure, and settings such as timeout and
failure behavior. Teams that need independent rate limiting currently need separate control planes.

Tracking issue [#10520](https://github.com/envoyproxy/gateway/issues/10520).

## Proposal

Allow each Gateway to opt into its own RLS deployment. Separate Redis key prefixes alone would
isolate counters while leaving RLS capacity and failures shared. A deployment per Gateway lets
operators scale each RLS independently and gives each Gateway its own timeout, failure behavior,
and telemetry. Existing installations continue using the shared RLS by default.

Operators provide Redis. A dedicated RLS can use its own Redis or share a backend with other
services. A shared backend still shares capacity and can be a common point of failure.

The first release supports one dedicated RLS per Gateway that does not use `mergeGateways`, with
Envoy Gateway's built-in Kubernetes infrastructure. GatewayClass-level RLS, merged Gateways,
user-managed RLS, and other backends are outside this proposal.

## Architecture

```mermaid
flowchart LR
  eg[Envoy Gateway]
  a[team-a Gateway proxies]
  b[team-b Gateway proxies]
  shared[Shared RLS]
  dedicated[team-a dedicated RLS]
  redis[(Redis)]

  eg -->|configures| a
  eg -->|configures| b
  shared -->|fetches shared rules| eg
  dedicated -->|fetches team-a rules| eg
  b -->|rate limit calls| shared
  a -->|rate limit calls| dedicated
  shared --> redis
  dedicated --> redis
```

In this example, both Gateways use the same controller and Redis backend. The `team-b` Gateway
stays on the shared RLS. The `team-a` Gateway opts in, so Envoy Gateway provisions a dedicated
RLS alongside its proxies and configures them to use it. The dedicated RLS runs in the controller
namespace by default. In Gateway Namespace Mode, it runs in the Gateway's namespace. Dedicated
RLS also works in installations without a shared service.

## API

An administrator enables the feature in the `EnvoyGateway` configuration
(`extensionApis.enableDedicatedRateLimit`). A Gateway owner then adds `rateLimit` to the
`EnvoyProxy` that the Gateway references:

```yaml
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
    failClosed: true
    deployment:
      replicas: 3
```

`EnvoyProxy.spec.rateLimit` embeds the settings from `EnvoyGateway.rateLimit` and adds
`deployment`, `hpa`, and `pdb` for the dedicated RLS. Keeping these fields under
`spec.rateLimit` puts service selection, backend settings, and workload settings in one block.
The proxy workload continues to use `spec.provider.kubernetes`. Users declare rate limit rules
in `BackendTrafficPolicy`.

## Rate limit behavior

A shared rule shares a bucket among targets served by the same RLS. For example, a shared
100 requests-per-second rule spanning two dedicated RLS allows 100 requests per second on each.
Each dedicated RLS uses a Gateway-specific Redis key prefix, so counters stay separate even when
the services use the same backend. Envoy Gateway does not report when a shared rule spans more
than one RLS; one bucket across Gateways requires keeping them on the same RLS.

## Trust and ownership

Both connections to and from a dedicated RLS use mutual TLS.

* **Rate limit requests.** The proxies verify the identity of their dedicated RLS. The RLS
  accepts only clients presenting the matching Gateway's proxy identity.
* **Rule delivery.** The RLS verifies the configuration server against the control plane CA.
  It presents a separate client certificate that Envoy Gateway authorizes to fetch only that
  Gateway's rules.

The dedicated RLS CA signs the RLS serving certificate and both client certificates. The
controller reuses valid certificates across restarts. Operators manage renewal and revocation.

Envoy Gateway delivers the proxy client certificate in the Gateway's xDS snapshot. In the default
deployment mode, the proxy xDS server authenticates clients with mutual TLS and relies on them to
request only their own Gateway's snapshot. Dedicated RLS isolation therefore depends on trusting
workloads with proxy xDS credentials. In Gateway Namespace Mode, the proxy xDS server authorizes
snapshots against the proxy's Kubernetes service account.

Redis credential references stay within the Gateway's EnvoyProxy namespace. When the RLS runs
in another namespace, the controller copies the required Secret keys into a Secret it owns in
the RLS namespace. The Helm chart has a separate opt-in for the Secret write permissions needed
to provision credentials and certificates.

EnvoyProxy authors can configure RLS workloads with the same authority they have over proxy
workloads. Administrators control who can exercise that authority and who can access the RLS CA
signing key in the controller namespace.

## Status

Each Gateway with a dedicated RLS reports a `RateLimitReady` condition. It says whether the RLS was
provisioned with valid credentials and certificates. Operators verify workload health, Redis
connectivity, and enforcement separately. Credential or provisioning failures leave the
configured rate limit filters in place, so failed RLS calls follow `failClosed`.

As with proxy infrastructure, the controller reconciles an RLS when its Gateway's configuration or
referenced Secrets change. It does not retry a failed provisioning or recreate RLS resources
removed out of band; the next change or a controller restart does.

## Operational tradeoffs

Moving a Gateway between shared and dedicated RLS can briefly let requests bypass limits even
with `failClosed` enabled. The destination also uses a different counter scope and can start with
empty counters. The first release leaves cutover coordination to operators. For continuous
enforcement, operators pause traffic during the change and verify enforcement before restoring it.
Counter migration is outside the first release.

While the feature is enabled, Envoy Gateway removes a dedicated RLS when its Gateway is deleted
or stops opting in. Like its proxies, a Gateway that is not accepted keeps its RLS. Disabling the feature globally leaves existing dedicated RLS resources in
place for operators to remove after the proxies switch. A deployment-mode change provisions the
RLS in its new namespace and removes the old one if the controller can still delete it there.
