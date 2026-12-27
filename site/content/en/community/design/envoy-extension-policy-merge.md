---
title: "Appending extensions when merging EnvoyExtensionPolicies"
---

## Overview

An EnvoyExtensionPolicy (EEP) that targets a route can set `mergeType` to merge with the EEP of its parent (a
Gateway, a Gateway listener, a ListenerSet or a ListenerSet listener). Every field of the EEP spec is a list:
`extProc`, `lua`, `wasm`, `dynamicModule` and `backends`. The extension lists declare no patch strategy, so with
both `StrategicMerge` and `JSONMerge` a non-empty list on the route replaces the parent's list of the same type
(`internal/utils/testdata/envoyextensionpolicy_all.strategicmerge.out.yaml`), and both policies report
`Merged=True`.

`mergeType` therefore helps only when the two levels use different extension types, for example Lua on the
Gateway and ext_proc on the route, which is the case covered by the e2e test. When both levels use the same type,
the route has to copy the parent's list into its own policy.

This document proposes that `StrategicMerge` appends the route's extensions after the parent's, while
`JSONMerge` keeps replacing the lists. That matches how the BackendTrafficPolicy concept page already describes
the two types: strategic merge "including arrays", JSON merge where "arrays are completely replaced".

Issue: [#8845](https://github.com/envoyproxy/gateway/issues/8845).

## Use case

A platform team owns the Gateway. Its EEP runs an ext_proc on every route, for example an admission check that
calls an external service, or request metering. Application teams own their HTTPRoutes, and some of them need
extensions of their own:

- an ext_proc that signs the request for a backend that only accepts signed requests;
- a Lua script that strips or rewrites cookies before they reach the backend.

```yaml
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyExtensionPolicy
metadata:
  name: platform-checks
  namespace: infra
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: Gateway
    name: eg
  extProc:
  - backendRefs:
    - name: admission-check
      port: 9002
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyExtensionPolicy
metadata:
  name: signed-backend
  namespace: app
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: signed-backend
  mergeType: StrategicMerge
  extProc:
  - backendRefs:
    - name: request-signer
      port: 9002
```

Today the route's `extProc` list replaces the Gateway's: requests to `signed-backend` skip the admission check,
while both policies report `Merged=True`. The workarounds all have a cost:

- **Copy the parent's ext_proc into every route EEP that has one of its own.** The platform team no longer owns
  the check on those routes, every change has to be repeated in each copy, and each copy is a separate HCM filter
  and a separate cluster, because both are named after the policy that declares the extension.
- **Move the route's extension to the Gateway EEP.** Not possible when it must run only on some routes.
- **EnvoyPatchPolicy.** Depends on generated resource names.

Other users reported the same problem in #8845 with Lua on both levels, and with combinations of Wasm extensions.

## Goals

- A route EEP with `mergeType: StrategicMerge` keeps the parent's extensions and adds its own.
- A deterministic order: the parent's extensions first, then the route's, each in list order.
- No new API field.
- The parent's extensions on a route are the same HCM filters and clusters that the other routes already use.
- The status says which lists were combined.

## Non Goals

- Merging several EEPs that target the same resource. One EEP per target still applies, and a second one is
  still `Conflicted`.
- Removing or reordering single entries of the parent from the route.
- Other policy kinds (BackendTrafficPolicy, SecurityPolicy).
- Changing the order across extension types: Lua, ext_proc, Wasm and dynamic modules keep their fixed order, and
  `EnvoyProxy.spec.filterOrder` still moves whole types.

## API

No new field. Only the documented semantics of `mergeType` on EEP change:

| `mergeType` | `extProc`, `lua`, `wasm`, `dynamicModule` | `backends` |
|---|---|---|
| unset | the route's policy only, no merge (unchanged) | unchanged |
| `StrategicMerge` | the parent's entries, then the route's | union by `name`, the route wins on the same name |
| `JSONMerge` | a non-empty route list replaces the parent's (today's behavior) | a non-empty route list replaces the parent's (unchanged) |

`Replace` stays rejected on EEP by CEL.

## Semantics

### Order

On a route, the filters of one extension type run in this order: the parent's entries in their list order, then
the route's entries in their list order. On the response path Envoy runs them in reverse, so the parent's
filters see the response last.

The parent goes first because it carries the checks that must hold on every route: they see the request before
the route's filters change it. A route that needs its own filter before the parent's can still own the whole
chain with `JSONMerge` and a copy of the parent's list, as today.

### Naming and ownership

Each entry keeps the policy that declared it:

- the parent's entries keep the parent's IR name (`envoyextensionpolicy/<ns>/<parent>/extproc/<i>`), resolve
  their references in the parent's namespace, and enable the HCM filter that the other routes of the listener
  already enable;
- the route's entries are named after the route policy and numbered from 16, the maximum length of a list
  (`envoyextensionpolicy/<ns>/<route>/extproc/<16+i>`), so the existing index-based order in
  `internal/xds/translator/httpfilters.go` puts them after the parent's (0–15).

The offset is fixed on purpose: it does not depend on how many entries the parent has. A route can attach to
several listeners whose parent policies differ, and listeners on the same address and port share one HCM, where
filters are deduplicated by name (`internal/xds/translator/extproc.go`). With a fixed offset a route entry has the
same name, and the same filter configuration, on every listener.

Each list has at most 16 items, so a merged list has at most 32 per type and the indices stay inside the range of
each type (Lua 13–44, ext_proc 100–131, Wasm 200–231, dynamic modules 250–281).

### Backends

Lua, Wasm and dynamic modules look up `backends` aliases in the route metadata. The parent's extensions still need
their aliases on the merged route, so with `StrategicMerge` the two lists are joined by `name`. If both declare
the same name, the route's entry wins, and a parent extension that uses the alias calls the route's backend: the
API docs say so. Each alias keeps the namespace of the policy that declared it, as today.

### Status

The `Merged` condition names the lists that were appended, for example
`Merged with policy infra/platform-checks (appended: extProc)`. This addresses the discoverability concern raised
in the community meeting: the condition on the route policy says which parent extensions it runs.

## Compatibility

This changes the result for route EEPs that set `mergeType: StrategicMerge` (EEP merging exists since v1.9) in
two cases:

- the route declares an extension type that the parent also declares: the parent's extensions start running on
  those routes too;
- both levels declare `backends`: the route also gets the parent's aliases, even when the extension types differ.
  For example, with a parent Lua policy with alias `a` and a route Wasm policy with alias `b`, the route's aliases
  become `{a, b}` instead of `{b}`, and an extension that looks up an alias can see a different set.

Both go in `release-notes/current/breaking_changes/`, and users who want today's result switch to `JSONMerge`.
Policies whose two levels use different extension types and do not both declare `backends`, like the existing
e2e test, produce the same configuration as before.

If changing `StrategicMerge` is not acceptable, the same mechanics can sit behind an explicit opt-in instead (see
the alternatives).

## Implementation

- `mergeEnvoyExtensionPolicy` (`internal/gatewayapi/envoyextensionpolicy.go`): with `StrategicMerge`, the four
  extension lists are no longer merged through `utils.Merge`. The parent's and the route's lists are translated
  each with its own owner, and the IR lists are concatenated, parent first, with the route's indices offset by 16.
  `JSONMerge` keeps the current path.
- `buildEnvoyExtensionPolicyOwners`: an owner per entry instead of one per list.
- `backends`: joined by `name` with `StrategicMerge`.
- The `Merged` status message and the `mergeType` API docs.

## Test plan

- `internal/utils` and `internal/gatewayapi` golden files: a Gateway EEP with `extProc` and `lua`, a route EEP with
  `StrategicMerge` and the same two types; the same with a ListenerSet parent; the `JSONMerge` case unchanged; two
  `backends` with the same name.
- xDS golden files: the parent's filters are enabled on the merged route, with no copy, and the route's filters
  come after them; a route attached to two listeners on the same port, whose parents have lists of different
  length, gets the same filter names on both.
- e2e, in `EnvoyExtensionPolicyMerged`: a Gateway Lua sets `x-example-parent`, and a route Lua with
  `StrategicMerge` copies it to `x-example-route-saw`. The backend receives both headers, which proves that both
  scripts run and that the parent's runs first.
- Docs: a section on merging in the EEP concept page.

## Alternatives considered

- **`patchMergeKey` on the extension lists.** `ExtProc`, `Lua` and `DynamicModule` have no `name`, and strategic
  merge patch fails on items without the key (`does not contain declared merge key`). Making `name` required is a
  breaking API change. Even with a key, strategic merge patch puts the patch items first, so the route's filters
  would run before the parent's.
- **An opt-in merge type accepted only on EEP**, the same way CEL rejects `Replace` on EEP today. No behavior
  change, but one more value to explain, and `StrategicMerge` keeps giving the same lists as `JSONMerge` on EEP.
- **Merging sibling policies** (several EEPs on the same target). More general, but it raises the complexity and
  ordering questions discussed in #8845. This proposal covers parent and child only, and does not prevent it later.
