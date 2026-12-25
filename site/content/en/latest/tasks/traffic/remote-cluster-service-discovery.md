---
title: "Remote Cluster Service Discovery"
---

Remote Cluster Service Discovery is an opt-in Envoy Gateway feature that adds
ready endpoints from identically named Kubernetes Services in configured remote
clusters to a Service backend. It is useful when the Envoy Gateway control plane
can authenticate to the Kubernetes API servers of a set of trusted clusters.

Remote discovery is disabled by default. Enabling it applies to every Service
backend reference in the installation. Treat the same namespace and Service
name as one identity across all participating clusters. An unrelated Service
with the same identity and a compatible port can receive traffic. Only connect
clusters that share this naming convention and trust boundary.

## Select kubeconfig Secrets

Configure `provider.kubernetes.remoteClusterDiscovery` in `EnvoyGateway`.
When enabled, discovery requires at least one credential namespace and a
non-empty Secret label selector. You can use existing Secrets with any name.
No additional CRD or ServiceImport is required.

This example selects Secrets produced by an Istio multi-cluster pipeline.
You can use any label selector that matches your own kubeconfig Secrets.

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyGateway
gateway:
  controllerName: gateway.envoyproxy.io/gatewayclass-controller
provider:
  type: Kubernetes
  kubernetes:
    remoteClusterDiscovery:
      enabled: true
      credentialNamespaces:
        - istio-system
      secretSelector:
        matchLabels:
          istio/multiCluster: "true"
```

Each data key in a matching Secret is a cluster ID, and its value is the
kubeconfig for that cluster. Use a unique ID across all matching Secrets.
The ID must be a valid Kubernetes label value. For example, to register
a cluster named `east` using a local kubeconfig file, run the following
commands against the cluster hosting Envoy Gateway.

```sh
kubectl -n istio-system create secret generic discovery-east --from-file=east=./east.kubeconfig
kubectl -n istio-system label secret discovery-east istio/multiCluster=true
```

## Route to a Service

Routes continue to reference a normal Kubernetes Service. No custom Backend
resource is required.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: inference
  namespace: ai
spec:
  parentRefs:
    - name: eg
  rules:
    - backendRefs:
        - name: llama
          port: 8000
```

Envoy Gateway resolves `ai/llama:8000` in the local cluster and in every remote
cluster, and publishes the combined ready endpoints to Envoy. A remote cluster
that has no matching Service contributes no endpoints.

Local-only Services keep their configured routing mode. When Envoy Gateway
finds a matching Service in a remote cluster, it uses EndpointSlice routing
for that Service, even if ClusterIP routing is configured. This applies while
the remote Service has no ready endpoints. If the last remote match disappears,
the local Service returns to its configured routing mode.

The Service does not need to exist in the Envoy Gateway cluster. If no local
Service is found for a backendRef, and some remote cluster has a Service of
that name, Envoy Gateway builds the backend from the remote Service's ports,
using the union of the ports across clusters.

The Service port number, transport protocol and `appProtocol` must agree.
Port names and pod target ports can differ. For example, a route to Service
port 8000 can reach pod port 8080 in one cluster and 9090 in another. A Service
exposing only port 9000 contributes nothing to that route, even if both ports
are named `http`. For remote-only Services, the first cluster in name order
defines the application protocol for each port and transport. Envoy Gateway
ignores orphan EndpointSlices and remote `ExternalName` Services.

## How endpoints stay current

Envoy Gateway watches Services and EndpointSlices in each remote cluster.
Each replica maintains its own in-memory caches and logs connection and
watch failures with the cluster ID. After initial synchronization, Envoy
Gateway keeps using cached endpoints without a time limit while it retries
failed watches. When the watches recover, discovery reconciles the cache
with the remote cluster. A restarted replica must synchronize again before
it can use that cluster's endpoints.

During an outage, cached addresses may belong to deleted pods or may have
been reassigned. Configure Envoy health checks and outlier detection to
limit traffic to unhealthy endpoints, and verify upstream workload identity
to guard against IP reuse. Outlier detection temporarily ejects failing
endpoints from load balancing. It does not remove them from discovery.

Each replica watches matching Secrets in each credential namespace. Creating,
updating, relabeling or deleting a Secret triggers discovery reconciliation.
When a kubeconfig changes under the same Secret name, namespace and data
key, the existing connection and cache stay active until the replacement
synchronizes and both remote watches are healthy. This has no time limit.
If the remote API rejects a token, cached endpoints can still receive traffic.

To withdraw a cluster, remove its data key, delete the Secret, or change
the labels so the Secret no longer matches. Envoy Gateway stops using
the old connection when it observes the change. A malformed kubeconfig
also stops the old connection. During a temporary watch outage, discovery
keeps the cached credentials for that namespace while the informer retries.
If a Secret list or watch request returns `Forbidden`, discovery stops using
that namespace's credentials. Other namespaces continue to process updates
independently.

While remote discovery is enabled, the endpoint fast path is not used.

## Security and networking

Restrict who can create, modify or label Secrets in the credential
namespaces. Anyone who can control a matching Secret can introduce remote
backends. The Envoy Gateway service account needs `list` and `watch` on
Secrets in each credential namespace. Kubernetes RBAC grants these permissions
for the entire namespace, even though discovery requests only matching Secrets.

Grant the remote credentials only `get`, `list` and `watch` on `services` and
`endpointslices.discovery.k8s.io`. The kubeconfig stays in the control plane
and is never distributed to Envoy data-plane pods.

A kubeconfig must use an `https` server, and token or inline certificate data
(`token`, `certificate-authority-data`, `client-certificate-data`,
`client-key-data`). Kubeconfigs that reference local files, use an exec
credential plugin or an auth provider, set a proxy, or disable TLS verification
are rejected.

Remote API access discovers endpoints only. It does not provide a packet path.
Use routable pod networks, a service mesh, or another approved inter-cluster
transport so Envoy can reach the selected endpoints.
