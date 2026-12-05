---
title: "EnvoyPatchPolicy Migration for Retiring XDSNameSchemeV2"
---

`XDSNameSchemeV2` was added in v1.5 (off by default), and the v1.5 release notes said it would be
turned on in v1.6. As of v1.10 it is still off. Removing it turns v2 on for everyone. This
proposal covers the EnvoyPatchPolicy side of that: users can move their EnvoyPatchPolicies off xDS
names first, following a migration guide.

## Goals

- Let EnvoyPatchPolicies target Listeners and RouteConfigurations without depending on the
  naming scheme.
- Document how to move existing EnvoyPatchPolicies to the new targeting, and how to verify them
  before turning the flag on in production.
- Keep patches applied, with no failed requests, when the flag turns on for policies verified
  to work under both schemes. Name-only patches that require a coordinated change are excluded
  from this uninterrupted-migration goal; see [Production rollout](#production-rollout).

## Non-goals

- Extension server migration. This proposal only sets the direction, see
  [Extension servers](#3-extension-servers); the API, compatibility window and timing belong to a
  follow-up proposal.
- The release that removes the flag. It depends on the extension server follow-up, so it is
  decided there.
- Migrating user dashboards and alerts on the HCM stat prefix; the release notes cover them.
- Automated rewriting of EnvoyPatchPolicies. A tool would have to rebuild the controller's view
  of the cluster offline and still couldn't prove a rewritten patch behaves the same, so users
  would verify with the flag on either way. The rewrite is mechanical for the common cases (see
  [Migrating EnvoyPatchPolicies](#2-migrating-envoypatchpolicies)); a tool can be proposed
  separately if users ask for it.

## What v2 changes

v2 renames xDS resources. It does not change how they are grouped. Gateway listeners on the same
address and port already share one xDS Listener in v1 (`findXdsListenerByHostPort`); v1 just names
the shared resource after one of the Gateway listeners (`<namespace>/<gateway>/<section>`).

| xDS resource | v1 name | v2 name |
|---|---|---|
| TCP Listener | `<ns>/<gw>/<section>` | `tcp-<port>` |
| QUIC Listener | `<ns>/<gw>/<section>-quic` | `udp-<port>` |
| UDP Listener | `<ns>/<gw>/<section>` | `udp-<port>` |
| Default HTTP filter chain | `<ns>/<gw>/<section>` | `http-<port>` |
| HTTP RouteConfiguration | `<ns>/<gw>/<section>` | `http-<port>` |
| HTTPS filter chain and RouteConfiguration | unchanged | none needed |
| VirtualHost | `<ns>/<gw>/<section>/<host>` | `<host>` (dots replaced by `_` in both) |
| HCM stat prefix | `http-<container port>`, `https-<container port>` | `http-<listener port>`, `https-<listener port>` |
| Clusters, endpoints, secrets | unchanged | none needed |

`<port>` is the Gateway listener port. The container port differs for privileged ports, e.g. 80
becomes 10080.

Because the structure is the same, a patch path like `/default_filter_chain/filters/0/...` points
to the same place under both schemes. For patches that do not otherwise depend on scheme-specific
values, changing the resource target and VirtualHost name predicates is sufficient.

## What breaks when the flag turns on

| Who | Impact | Severity |
|---|---|---|
| EnvoyPatchPolicy targeting a renamed resource | The patch no longer finds its resource and is skipped. The policy reports `ResourceNotFound`, but traffic keeps flowing without the patch, e.g. without an auth filter or a header rule | High: silent behavior change |
| EnvoyPatchPolicy `jsonPath` filtering on a VirtualHost name | If the RouteConfiguration was renamed (HTTP), it reports `ResourceNotFound` as above. If not (HTTPS), the resource is found but the filter matches nothing, so the patch fails and the policy reports `Invalid` with "no jsonPointers were found". Either way traffic keeps flowing without the patch | High |
| Extension servers that look up resources by name | Depends on the extension | Medium |
| User dashboards and alerts on the HCM stat prefix | Metric labels change where the container port differs from the listener port. The dashboards shipped with Envoy Gateway aren't affected | Low: observability only |
| Live connections | Every renamed Listener is replaced, so Envoy drains all its existing connections, including TCP and TLS passthrough. Renamed filter chains drain too | Low: graceful, see [Drain](#drain-on-the-flip) |

For policies that work under both schemes, the goal is no failed requests and no skipped patches.
Envoy replaces a renamed Listener on the same address in one LDS update without a gap for new
connections, so the flip costs one graceful drain of the existing connections on every renamed
Listener. That is documented rather than avoided.

## Design

Selectors make a patch independent of the naming scheme, and users move existing patches to them
by following the migration guide. Neither changes the default or removes the flag. Extension
servers get the same mapping in a follow-up, see [Extension servers](#3-extension-servers).

```mermaid
flowchart LR
  A["EPP with v1 names"] -->|"migrate by hand"| B["EPP with selectors"]
  B -->|"flag off: resolves to v1 names"| C["Patch applied"]
  B -->|"flag on: resolves to v2 names"| C
  A -.->|"flag on"| D["Patch skipped"]
```

### 1. Scheme-independent targeting in EnvoyPatchPolicy

#### Gateway listener index (internal)

While building xDS, the translator records which Gateway listeners each Listener, filter chain
and RouteConfiguration serves, keyed by the xDS name it just generated:

```go
// in ResourceVersionTable, not sent to Envoy
GatewayListeners map[typedName][]ir.GatewayListenerRef

// GatewayListenerRef identifies a Gateway listener, or a ListenerSet listener.
type GatewayListenerRef struct {
	GatewayNamespace     string
	GatewayName          string
	ListenerSetNamespace string // set when the listener comes from a ListenerSet
	ListenerSetName      string
	SectionName          string
	Port                 uint32
}
```

It is a new type rather than `ir.ResourceMetadata`, which holds a single name and is filled with
the parent Gateway even for ListenerSet listeners. Two ListenerSets can reuse a section name, so
an origin without the ListenerSet couldn't tell their listeners apart.

A shared resource lists every Gateway listener it serves. The index is the same under both
schemes, so it is what the selector resolves against.

It stays in the translator rather than going into xDS `metadata`. A metadata-only change to a
Listener or filter chain makes Envoy drain it, so Listener metadata would drain the shared
listener every time a Gateway listener is added on its port, a drain that doesn't happen today.

Extension servers can get the same index later, see
[Extension servers](#3-extension-servers). The selector doesn't need anything sent to Envoy.

#### EnvoyPatchPolicy API

Make `name` and a new `selector` a oneOf in `EnvoyJSONPatchConfig`: exactly one must be set.

```go
// EnvoyJSONPatchConfig defines the configuration for patching a Envoy xDS Resource
// using JSONPatch semantic
//
// +kubebuilder:validation:XValidation:rule="has(self.name) != has(self.selector)",message="exactly one of name or selector must be set"
// +kubebuilder:validation:XValidation:rule="!has(self.selector) || self.type in ['type.googleapis.com/envoy.config.listener.v3.Listener', 'type.googleapis.com/envoy.config.route.v3.RouteConfiguration']",message="selector is only supported for Listener and RouteConfiguration"
type EnvoyJSONPatchConfig struct {
	// Type is the typed URL of the Envoy xDS Resource
	Type EnvoyResourceType `json:"type"`
	// Name is the name of the resource.
	// Exactly one of name or selector must be set.
	//
	// +optional
	Name *string `json:"name,omitempty"`
	// Selector selects the resource by the Gateway listener it serves, independent of the
	// xDS naming scheme. Only supported for Listener and RouteConfiguration.
	// Exactly one of name or selector must be set.
	//
	// +optional
	Selector *EnvoyPatchResourceSelector `json:"selector,omitempty"`
	// Patch defines the JSON Patch Operation
	Operation JSONPatchOperation `json:"operation"`
}

// EnvoyPatchResourceSelector selects an xDS resource by the Gateway listener it serves.
type EnvoyPatchResourceSelector struct {
	// SectionName is the name of the listener of the targeted Gateway.
	SectionName gwapiv1.SectionName `json:"sectionName"`
	// Name and Namespace of the Gateway, required when targetRef is a GatewayClass
	// (mergeGateways), and must be unset otherwise.
	//
	// +optional
	Name *gwapiv1.ObjectName `json:"name,omitempty"`
	// +optional
	Namespace *gwapiv1.Namespace `json:"namespace,omitempty"`
}
```

`name` is required today, so making it optional only relaxes validation: every existing policy
still has exactly one of the two and stays valid. It follows the `has(self.a) != has(self.b)`
pattern already used in the API, e.g. `url`/`urlRef` in `envoygateway_types.go`. `Name` becomes
a pointer, which is an internal Go change for the translator and the IR. The `mergeGateways`
rule for the selector's `name`/`namespace` depends on `targetRef`, which CEL on this struct can't
see, so the translator checks it and reports it in status.

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyPatchPolicy
metadata:
  name: custom-response
  namespace: default
spec:
  targetRef:
    group: gateway.networking.k8s.io
    kind: Gateway
    name: eg
  type: JSONPatch
  jsonPatches:
  - type: type.googleapis.com/envoy.config.listener.v3.Listener
    selector:
      sectionName: http
    operation:
      op: add
      path: /default_filter_chain/filters/0/typed_config/local_reply_config
      value:
        mappers: []
```

- `selector.sectionName` selects the xDS resource of `type` that serves that listener of the
  `targetRef` Gateway. With `mergeGateways`, where `targetRef` is the GatewayClass, the selector
  also takes the Gateway `name` and `namespace`.
- It applies to Listener and RouteConfiguration. Cluster, ClusterLoadAssignment and Secret
  names don't change, so they keep using `name`.
- Two Gateway listeners on one port select the same resource. That is the existing v1 behavior,
  where only one of them happens to give the resource its name, so this makes it explicit
  rather than new.
- A selector that matches nothing reports `ResourceNotFound`, as `name` does today.
- Selectors resolve against the resources as generated, before any EnvoyPatchPolicy is applied,
  and each one is bound to the resource itself rather than to its name. The index is keyed by
  the generated name, so resolving by name after a patch replaced `/name` would find nothing.
  With the binding, a selector still reaches its resource after an earlier patch, in this policy
  or another, renames it. `name` keeps today's behavior and looks up the current name.
- `sectionName` names a listener of the Gateway itself, as in a Gateway API `parentRef`. A
  resource that serves only ListenerSet listeners can't be selected; listener names can repeat
  across ListenerSets, so `sectionName` alone wouldn't identify one.
- With HTTP/3, one Gateway listener has a TCP and a QUIC Listener. A Listener selector matches
  the TCP one; the QUIC Listener can only be targeted by `name`.
- The first iteration supports only `sectionName`. Patches on ListenerSet-only or QUIC Listeners
  keep using `name` and switch to the v2 name when the flag is turned on. Other match fields,
  such as a ListenerSet, a protocol or a port, can be added later without breaking anything: a
  new optional field is additive, and making `sectionName` optional with an exactly-one-of rule
  only relaxes validation.

VirtualHosts aren't top-level xDS resources. Patches reach them through a `jsonPath` on the
RouteConfiguration, usually filtering on `name`. Filter on `domains` instead, which is the same
under both schemes:

```yaml
jsonPath: "$.virtual_hosts[?(@.domains[0]=='www.example.com')]"
```


### 2. Migrating EnvoyPatchPolicies

The migration guide covers the common cases. A v1 name already contains what the new form needs,
so no lookup is required. Namespaces, Gateway names and section names can't contain `/`, so the
name splits unambiguously.

| Patch today | After migration |
|---|---|
| Listener or RouteConfiguration `name: <ns>/<gw>/<section>`, `targetRef` is the Gateway | `selector.sectionName: <section>` |
| Same, with `mergeGateways` (`targetRef` is the GatewayClass) | `selector.sectionName: <section>`, `selector.name: <gw>`, `selector.namespace: <ns>` |
| `jsonPath` filter on a VirtualHost `name` (`<ns>/<gw>/<section>/<host>`) | filter on `domains`, e.g. `$.virtual_hosts[?(@.domains[0]=='<host>')]` |
| A v2 name, or a resource type v2 doesn't rename | no change |
| QUIC Listener, or a resource that serves only ListenerSet listeners | keep `name`; use the separate production rollout below |
| A v1 name inside `operation.value`, e.g. an HCM `rds.route_config_name` | no scheme-independent form; use the separate production rollout below |
| `jsonPath` filter on another generated name: the default filter chain, a RouteConfiguration, or an HCM `rds.route_config_name`, e.g. `$..[?(@.name=='default/gw/http')]` | for the default filter chain, a `/default_filter_chain/...` path, which is the same under both schemes; otherwise use the separate production rollout below |

The guide also lists patterns that need a closer look, since they depend on the scheme in ways
other than a target name:

- a filter or value using the HCM stat prefix (`http-10080` becomes `http-80`);
- a `copy` or `move` whose `from` reads a name, e.g. a Listener's `/name` copied into its HCM
  `rds.route_config_name`, which v1 gives the same name and v2 doesn't;
- a patch that sets a resource, VirtualHost or filter chain name to one that v2 gives a generated
  object, e.g. a custom Listener named `tcp-80`.

#### Verifying the migration

Users verify migrated policies in a non-production environment that runs the same Envoy Gateway
version and configuration before applying them to production:

1. For policies intended to work under both schemes, apply the migrated form with the flag
   still off. Every policy should report `Programmed: True`. Resolve any `ResourceNotFound` or
   `Invalid` reason before proceeding.
2. Turn on `XDSNameSchemeV2` in the EnvoyGateway `runtimeFlags`. For policies that require v2
   names or values, apply their v2 form in this non-production environment. Every policy should
   now report `Programmed: True`. This step does not demonstrate an uninterrupted transition
   for those policies.
3. Check that the patches still take effect: compare the patched fields in
   `egctl config envoy-proxy` output before and after the flip, and send test traffic for the
   behavior the patches add, such as an auth filter or a header rule. For v2-only policies,
   verify the intended behavior with the flag on; their v2 form has no working flag-off baseline.
4. Follow the production procedure below for the verified policies.

#### Production rollout

If every affected policy has been verified to work under both schemes, apply the migrated
policies with the flag off, confirm their status and behavior, and then turn the flag on.

This sequence does not cover patches that still require scheme-specific names or values,
including QUIC or ListenerSet-only targets and references inside `operation.value`. Keep their
working v1 form while production uses v1. Applying the v2 form early can remove patch behavior
or invalidate references. Updating the policies and flag together is not atomic: separate
reconciliations can expose either intermediate state.

For these cases, this proposal provides no uninterrupted in-place migration guarantee. Keep the
flag off until a separate rollout is ready. One option is an isolated v2 deployment with its
v2 policies already applied and verified before traffic is moved to it. Another is a maintenance
window that stops affected traffic, changes the flag and policies, and verifies status and patch
behavior before traffic resumes. Do not serve affected traffic through an intermediate state
with missing patches, especially authentication or authorization patches.

The release notes link to the guide and include this limitation alongside the verification steps.

### 3. Extension servers

Out of scope for this proposal, see [Non-goals](#non-goals). This section only sets the
direction for the follow-up.

Extension servers that look up Listeners or RouteConfigurations by name break on the flip, the
same way EnvoyPatchPolicies do. They need a name-independent way to map each xDS resource back to
the Gateway listeners behind it. The listener index above can provide that in two ways:

- **Hook context:** add the Gateway listeners behind each resource to the context message every
  hook already receives (`proto/extension/context.proto`). New proto fields are additive, so
  existing extensions ignore them, and nothing reaches Envoy, so there is no drain.
- **xDS metadata:** for tools that read the xDS Envoy receives, e.g. a config dump, write the same
  index into `filter_metadata["envoy-gateway"]`, opt-in through an EnvoyProxy setting. A metadata
  change to a Listener or filter chain drains it, so this stays off by default.

The follow-up decides the extension server migration path and when the flag can be removed.

## Rollout

```mermaid
flowchart LR
  N["Release N: new API"] --> L["Later release: flag removed"]
```

| Release | Change | User action |
|---|---|---|
| N | `selector` and the migration guide. The flag stays off by default | Migrate EnvoyPatchPolicies. Turn the flag on in a non-production environment to verify before upgrading |
| Later, set by the extension server follow-up | Flag and v1 naming removed; v2 is always on | Remove the flag from EnvoyGateway config |

The new API ships first so users can migrate while v1 names still work. The flag is removed no
earlier than N+1; the exact release is set by the extension server follow-up. There is no release
with v2 on by default and the flag as an opt-out, since the flag has been available since v1.5.

`name` stays supported. With v1 gone it just means "the v2 name".

### Drain on the flip

LDS identifies Listeners by name, so renaming a Listener is a remove plus an add on the same
address in one LDS update. Envoy handles that without a gap for new connections, which go to the
new Listener, but it drains the old Listener. This applies to every Listener v2 renames, which
is all of them, including TCP and TLS passthrough Listeners whose filter chain names don't
change. Renamed filter chains on HTTP Listeners drain the same way.

The drain timeout (`shutdown.drainTimeout`, Envoy `--drain-time-s`) is an upper bound, not when
connections close. When they close depends on the drain strategy (`shutdown.drainStrategy`):

- `Immediate`, the default: HTTP connections are told to close as soon as draining starts, with
  HTTP/1 `Connection: close` or HTTP/2 GOAWAY, and close once in-flight requests finish.
- `Gradual`: HTTP connections are told to close progressively over the drain timeout.
- Either way, connections that don't take part in HTTP draining, such as TCP proxy and TLS
  passthrough, are closed when the drain timeout ends.

Long-lived connections (WebSocket, gRPC streams, raw TCP) reconnect once. This is the same cost as
any Listener replacement, such as the drains the v1 names already cause today
([#6534](https://github.com/envoyproxy/gateway/issues/6534)), and is noted in the release notes.

## Testing

- **Unit:** golden tests for the listener index and the selector resolution under both schemes,
  including a selector whose resource an earlier patch renamed.
- **Migration examples:** for each scheme-independent case in the guide, a golden test with the
  v1 policy and its migrated form. With the flag off, the migrated policy must produce the same xDS as the
  original. With the flag on, it must produce the same xDS as the original with the flag off,
  apart from the renamed resources and the HCM stat prefix.
- **Name-only examples:** verify the original policy under v1 and its replacement under v2
  separately, including QUIC, ListenerSet-only targets, and references in `operation.value`.
  These cases do not assert that the replacement works under v1 or that the transition is atomic.
- **E2E:** extend `test/e2e/upgrade` to flip the flag on a live gateway while a load generator
  runs. Assert zero failed requests, and that an EnvoyPatchPolicy using `selector` is still
  applied after the flip. This guards the gap-free Listener rename against Envoy regressions.
  Also hold a long-lived connection on an HTTP and a TCP Listener across the flip, and assert
  that each is closed no later than the drain timeout plus a margin, and that a reconnect
  succeeds. The test doesn't assert a minimum lifetime, since with the default `Immediate`
  strategy HTTP connections close as soon as draining starts.
