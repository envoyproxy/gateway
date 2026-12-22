---
title: "System Design"
weight: 2
---

## Goals

* Define the system components needed to satisfy the requirements of Envoy Gateway.

## Non-Goals

* Create a detailed design and interface specification for each system component.

## Terminology

* Control Plane- A collection of inter-related software components for providing application gateway and routing
  functionality. The control plane is implemented by Envoy Gateway and provides services for managing the data plane.
  These services are detailed in the [components](#components) section.
* Data Plane- Provides intelligent application-level traffic routing and is implemented as one or more Envoy proxies.

## Architecture

![Architecture](/img/architecture.png)

## Configuration

Envoy Gateway is configured statically at startup and the managed data plane is configured dynamically through
Kubernetes resources, primarily [Gateway API][gw_api] objects.

### Static Configuration

Static configuration is used to configure Envoy Gateway at startup, i.e. change the GatewayClass controllerName,
configure a Provider, etc. Currently, Envoy Gateway only supports configuration through a configuration file. If the
configuration file is not provided, Envoy Gateway starts-up with default configuration parameters.

### Dynamic Configuration

Dynamic configuration is based on the concept of a declaring the desired state of the data plane and using
reconciliation loops to drive the actual state toward the desired state. The desired state of the data plane is
defined as Kubernetes resources that provide the following services:

* Infrastructure Management- Manage the data plane infrastructure, i.e. deploy, upgrade, etc. This configuration is
  expressed through [GatewayClass][gc] and [Gateway][gw] resources. The `EnvoyProxy` [Custom Resource][cr] can be
  referenced by `gatewayclass.spec.parametersRef` to modify data plane infrastructure default parameters,
  e.g. expose Envoy network endpoints using a `ClusterIP` service instead of a `LoadBalancer` service.
* Traffic Routing- Define how to handle application-level requests to backend services. For example, route all HTTP
  requests for "www.example.com" to a backend service running a web server. This configuration is expressed through
  [HTTPRoute][hroute] and [TLSRoute][troute] resources that match, filter, and route traffic to a [backend][be].
  Although a backend can be any valid Kubernetes Group/Kind resource, Envoy Gateway only supports a [Service][svc]
  reference.

## Components

Envoy Gateway is made up of several components that communicate in-process; how this communication happens is described
in the [Watching Components Design][wcd].

### Provider

A Provider is an infrastructure component that Envoy Gateway calls to establish its runtime configuration, resolve
services, persist data, etc. As of v0.2, Kubernetes is the only implemented provider. A file provider is on the roadmap
via [Issue #37][]. Other providers can be added in the future as Envoy Gateway use cases are better understood. A
provider is configured at start up through Envoy Gateway's [static configuration](#static-configuration).

#### Kubernetes Provider

* Uses Kubernetes-style controllers to reconcile Kubernetes resources that comprise the
  [dynamic configuration](#dynamic-configuration).
* Manages the data plane through Kubernetes API CRUD operations.
* Uses Kubernetes for Service discovery.
* Uses etcd (via Kubernetes API) to persist data.

#### File Provider

* Uses a file watcher to watch files in a directory that define the data plane configuration.
* Manages the data plane by calling internal APIs, e.g. `CreateDataPlane()`.
* Uses the host's DNS for Service discovery.
* If needed, the local filesystem is used to persist data.

### Resource Watcher

The Resource Watcher watches resources used to establish and maintain Envoy Gateway's dynamic configuration. The
mechanics for watching resources is provider-specific, e.g. informers, caches, etc. are used for the Kubernetes
provider. The Resource Watcher uses the configured provider for input and provides resources to the Resource Translator
as output.

### Resource Translator

The Resource Translator translates external resources, e.g. GatewayClass, from the Resource Watcher to the Intermediate
Representation (IR). It is responsible for:

* Translating infrastructure-specific resources/fields from the Resource Watcher to the Infra IR.
* Translating proxy configuration resources/fields from the Resource Watcher to the xDS IR.

__Note:__ The Resource Translator is implemented as the `Translator` API type in the `gatewayapi` package.

### Intermediate Representation (IR)

The Intermediate Representation defines internal data models that external resources are translated into. This allows
Envoy Gateway to be decoupled from the external resources used for dynamic configuration. The IR consists of an Infra IR
used as input for the Infra Manager and an xDS IR used as input for the xDS Translator.

* Infra IR- Used as the internal definition of the managed data plane infrastructure.
* xDS IR- Used as the internal definition of the managed data plane xDS configuration.

### xDS Translator

The xDS Translator translates the xDS IR into xDS Resources that are consumed by the xDS server.

### xDS Server

The xDS Server is a xDS gRPC Server based on [Go Control Plane][go_cp]. Go Control Plane implements the Delta xDS Server
Protocol and is responsible for using xDS to configure the data plane.

### Infra Manager

The Infra Manager is a provider-specific component responsible for managing the following infrastructure:

* Data Plane - Manages all the infrastructure required to run the managed Envoy proxies. For example, CRUD Deployment,
  Service, etc. resources to run Envoy in a Kubernetes cluster.
* Auxiliary Control Planes - Optional infrastructure needed to implement application Gateway features that require
  external integrations with the managed Envoy proxies. For example, [Global Rate Limiting][grl] requires provisioning
  and configuring the [Envoy Rate Limit Service][rls] and the [Rate Limit filter][rlf]. Such features are exposed to
  users through the [Custom Route Filters][crf] extension.

The Infra Manager consumes the Infra IR as input to manage the data plane infrastructure.

## Runners

In code, each component runs as a runner: a goroutine started by `startRunners` in `internal/cmd/server.go`. Runners
don't call each other. They share three message maps from `internal/message`, and each runner subscribes to the maps it
needs and stores its results in others.

```mermaid
flowchart LR
  P[provider runner] -- GatewayAPIResources --> G[gateway-api runner]
  G -- XdsIR --> X[xds runner]
  G -- InfraIR --> I[infrastructure runner]
  G -- XdsIR --> R[global rate limit runner]
  G -- route, gateway and policy statuses --> P
  X -- EnvoyPatchPolicy statuses --> P
  P -- EndpointUpdates --> X
  A[admin runner] -. reads .-> P
```

| Runner              | Package                             | Subscribes to                                                  | Publishes                                                      |
|---------------------|-------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|
| provider            | `internal/provider/runner`          | Status maps in `ProviderResources`                             | `ProviderResources.GatewayAPIResources`, `EndpointUpdates`     |
| gateway-api         | `internal/gatewayapi/runner`        | `ProviderResources.GatewayAPIResources`                        | `XdsIR`, `InfraIR`, status maps in `ProviderResources`         |
| xds                 | `internal/xds/runner`               | `XdsIR`, `ProviderResources.EndpointUpdates`                   | xDS snapshots to Envoy, `EnvoyPatchPolicyStatuses`             |
| infrastructure      | `internal/infrastructure/runner`    | `InfraIR`                                                      | Envoy proxy infrastructure, such as Deployments and Services   |
| global rate limit   | `internal/globalratelimit/runner`   | `XdsIR`                                                        | Configuration for the [Envoy Rate Limit Service][rls]          |
| admin               | `internal/admin`                    | Reads `ProviderResources` on request                           | The admin console and debug endpoints                          |

The three message maps are:

* `ProviderResources`: Gateway API resources and endpoint updates from the provider, plus the statuses that the
  provider writes back to the API server.
* `XdsIR`: the xDS IR for each Gateway, or for each GatewayClass when Gateways are merged.
* `InfraIR`: the Infra IR for the Envoy proxies that serve each of those keys.

Every runner also reports errors to a shared `RunnerErrors` map. How the maps work is described in the
[Watching Components Design][wcd].

### Status updates

Statuses flow back through the same maps, in the opposite direction:

```mermaid
flowchart LR
  G[gateway-api runner] -- route, gateway and policy statuses --> S[(status maps in ProviderResources)]
  X[xds runner] -- EnvoyPatchPolicy statuses --> S
  S --> W[provider status subscribers]
  W -- Update --> U[status update handler]
  U -- status subresource write --> K[Kubernetes API server]
```

1. After each translation, the gateway-api runner stores the status of every GatewayClass, Gateway, ListenerSet, route
   and policy in the status maps of `ProviderResources`. Statuses of objects that the translation no longer produced
   are deleted from the maps.
1. The xds runner stores EnvoyPatchPolicy statuses, because only it knows whether a patch applied to the generated
   xDS.
1. The provider runs one subscriber per status map. Delete events are ignored, since there is nothing left to write.
   Every other event becomes an update, carrying a function that sets the new status on the object, and is queued
   to the status update handler.
1. The status update handler is a single goroutine that only runs on the leader. It reads the object, applies the
   update, skips the write if the status hasn't changed, and otherwise writes the status subresource. Conflicts and
   transient API server errors are retried with a short backoff.

The Gateway status is completed by the provider, not by translation: when writing it, the provider adds the addresses
and the `Programmed` condition from the Envoy Service and Deployment or DaemonSet. When those objects change, the
provider stores the Gateway's last status into `GatewayStatuses` again, so the Gateway status is rewritten without a
new translation.

The file provider runs the same subscribers, but its status handler logs each status instead of writing it.

## Design Decisions

* Envoy Gateway can consume multiple [GatewayClass][gc] by comparing its configured controller name with
  `spec.controllerName` of a GatewayClass.
  `gatewayclass.spec.parametersRef` refers to the `EnvoyProxy` custom resource for configuring the managed proxy
  infrastructure. If unspecified, default configuration parameters are used for the managed proxy infrastructure.
* Envoy Gateway manages [Gateways][gw] that reference its GatewayClass.
  * A Gateway resource causes Envoy Gateway to provision managed Envoy proxy infrastructure.
  * Envoy Gateway groups Listeners by Port and collapses each group of Listeners into a single Listener if the Listeners
    in the group are compatible. Envoy Gateway considers Listeners to be compatible if all the following conditions are
    met:
    * Either each Listener within the group specifies the “HTTP” Protocol or each Listener within the group specifies
      either the “HTTPS” or “TLS” Protocol.
    * Each Listener within the group specifies a unique "Hostname".
    * As a special case, one Listener within a group may omit "Hostname", in which case this Listener matches when no
      other Listener matches.
  * Envoy Gateway does __not__ merge listeners across multiple Gateways.
* Envoy Gateway follows Gateway API [guidelines][gwapi_conflicts] to resolve any conflicts.
  * A Gateway `listener` corresponds to an Envoy proxy [Listener][listener].
* An [HTTPRoute][hroute] resource corresponds to an Envoy proxy [Route][route].
  * Each [backendRef][be_ref] corresponds to an Envoy proxy [Cluster][cluster].
* The goal is to make Envoy Gateway components extensible in the future. See the [roadmap][] for additional details.

The draft for this document is [here][draft_design].

[gw_api]: https://gateway-api.sigs.k8s.io
[gc]: https://gateway-api.sigs.k8s.io/docs/concepts/api-overview/#gatewayclass
[gw]: https://gateway-api.sigs.k8s.io/docs/concepts/api-overview/#gateway
[hroute]: https://gateway-api.sigs.k8s.io/docs/concepts/api-overview/#httproute
[troute]: https://gateway-api.sigs.k8s.io/docs/concepts/api-overview/#tlsroute
[go_cp]: https://github.com/envoyproxy/go-control-plane
[grl]: https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/other_features/global_rate_limiting
[rls]: https://github.com/envoyproxy/ratelimit
[rlf]: https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/ratelimit/v3/rate_limit.proto#envoy-v3-api-msg-extensions-filters-http-ratelimit-v3-ratelimit
[crf]: https://gateway-api.sigs.k8s.io/reference/api-types/httproute/#filters-optional
[gwapi_conflicts]: https://gateway-api.sigs.k8s.io/guides/api-design/#conflicts
[listener]: https://www.envoyproxy.io/docs/envoy/latest/configuration/listeners/listeners#config-listeners
[route]: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/route/v3/route_components.proto#envoy-v3-api-msg-config-route-v3-route
[be_ref]: https://gateway-api.sigs.k8s.io/reference/api-types/httproute/#backendrefs-optional
[cluster]: https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/cluster/v3/cluster.proto#config-cluster-v3-cluster
[draft_design]: https://docs.google.com/document/d/1riyTPPYuvNzIhBdrAX8dpfxTmcobWZDSYTTB5NeybuY/edit
[cr]: https://kubernetes.io/docs/concepts/extend-kubernetes/api-extension/custom-resources/
[be]: {{<gateway-api-spec>}}#backendobjectreference
[svc]: https://kubernetes.io/docs/concepts/services-networking/service/
[wcd]: ../watching
[Issue #37]: https://github.com/envoyproxy/gateway/issues/37
[roadmap]: /community/roadmap/
