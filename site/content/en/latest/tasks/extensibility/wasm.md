---
title: "Wasm Extensions"
---

This task provides instructions for extending Envoy Gateway with WebAssembly (Wasm) extensions.

Wasm extensions allow you to extend the functionality of Envoy Gateway by running custom code against HTTP requests and responses,
without modifying the Envoy Gateway binary. These extensions can be written in any language that compiles to Wasm, such as C++, Rust, AssemblyScript, or TinyGo.

Envoy Gateway introduces a new CRD called [EnvoyExtensionPolicy][] that allows the user to configure Wasm extensions.
This instantiated resource can be linked to a [Gateway][Gateway] and [HTTPRoute][HTTPRoute] resource.

## Prerequisites

{{< boilerplate prerequisites >}}

## Configuration

A Wasm extension is configured in two places:
* The Wasm module is registered in `spec.wasmModules` of the [EnvoyProxy][] attached to the Gateway.
* An [EnvoyExtensionPolicy][] references the registered module by name in `wasm[].name`.

A module can be loaded from one of these sources:
* `HTTP`: The module is fetched from a remote URL.
* `Image`: The module is packaged as an OCI image and fetched from an image registry.
* `Local`: The module is loaded from the filesystem of the Envoy proxy.

{{% alert title="Note" color="warning" %}}
Inline `wasm[].code` on an EnvoyExtensionPolicy is deprecated and will be removed in a future release.
Policies that still use it get a `DeprecatedField` warning in their status.
See [Migrate Deprecated API Fields](../../operations/migrate-deprecated-fields#inline-wasm-code) to move to registered modules.
{{% /alert %}}

The following example adds a Wasm extension to the `backend` [HTTPRoute][HTTPRoute] from the Quickstart.
This Wasm extension adds a custom header `x-wasm-custom: FOO` to the response.

### Register the Wasm module

This [EnvoyProxy][] registers a module named `wasm-filter`, which is fetched from an HTTP URL.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: wasm-proxy-config
spec:
  wasmModules:
  - name: wasm-filter
    source:
      type: HTTP
      http:
        url: https://raw.githubusercontent.com/envoyproxy/examples/main/wasm-cc/lib/envoy_filter_http_wasm_example.wasm
        sha256: 79c9f85128bb0177b6511afa85d587224efded376ac0ef76df56595f1e6315c0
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
  name: wasm-proxy-config
spec:
  wasmModules:
  - name: wasm-filter
    source:
      type: HTTP
      http:
        url: https://raw.githubusercontent.com/envoyproxy/examples/main/wasm-cc/lib/envoy_filter_http_wasm_example.wasm
        sha256: 79c9f85128bb0177b6511afa85d587224efded376ac0ef76df56595f1e6315c0
```

{{% /tab %}}
{{< /tabpane >}}

Attach the EnvoyProxy to the Gateway:

```shell
kubectl patch gateway eg --type=merge --patch '
spec:
  infrastructure:
    parametersRef:
      group: gateway.envoyproxy.io
      kind: EnvoyProxy
      name: wasm-proxy-config
'
```

If your Gateway already uses an EnvoyProxy, add `wasmModules` to that one instead.

### Use the Wasm module

This [EnvoyExtensionPolicy][] adds the registered module to the HTTPRoute. `wasm[].name` must match the name in `wasmModules`.

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyExtensionPolicy
metadata:
  name: wasm-test
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: backend
  wasm:
  - name: wasm-filter
    rootID: my_root_id
EOF
```

{{% /tab %}}
{{% tab header="Apply from file" %}}
Save and apply the following resource to your cluster:

```yaml
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyExtensionPolicy
metadata:
  name: wasm-test
spec:
  targetRefs:
  - group: gateway.networking.k8s.io
    kind: HTTPRoute
    name: backend
  wasm:
  - name: wasm-filter
    rootID: my_root_id
```

{{% /tab %}}
{{< /tabpane >}}

Verify the EnvoyExtensionPolicy status:

```shell
kubectl get envoyextensionpolicy/wasm-test -o yaml
```

### Other module sources

HTTP and Image modules are fetched by Envoy Gateway and served to the proxy, so their source must be accessible from Envoy Gateway.
If they use a pull secret or CA certificate, it must be in the namespace of the EnvoyProxy.

To use another source, change the `source` of the module in the EnvoyProxy. The EnvoyExtensionPolicy stays the same.

#### Image

This module is fetched from an OCI image:

```yaml
wasmModules:
- name: wasm-filter
  source:
    type: Image
    image:
      url: zhaohuabing/testwasm:v0.0.1
```

#### Local

This module is loaded from the filesystem of the Envoy proxy:

```yaml
wasmModules:
- name: wasm-filter
  source:
    type: Local
    local:
      path: /var/lib/envoy/example-filter.wasm
```

Envoy Gateway does not place the file on the proxy. Provision it with a custom Envoy image or a volume mount.
Envoy doesn't have to download a Local module, so there's no window where requests fail while the module is loading.

### Testing

Ensure the `GATEWAY_HOST` environment variable from the [Quickstart](../../quickstart) is set. If not, follow the
Quickstart instructions to set the variable.

```shell
echo $GATEWAY_HOST
```

Send a request to the backend service:

```shell
curl -i -H "Host: www.example.com" "http://${GATEWAY_HOST}"
```

You should see that the wasm extension has added this header to the response:

```
x-wasm-custom: FOO
```

## Clean-Up

Follow the steps from the [Quickstart](../../quickstart) to uninstall Envoy Gateway and the example manifest.

Delete the EnvoyExtensionPolicy and the EnvoyProxy, and detach the EnvoyProxy from the Gateway:

```shell
kubectl delete envoyextensionpolicy/wasm-test
kubectl patch gateway eg --type=json --patch '[{"op": "remove", "path": "/spec/infrastructure/parametersRef"}]'
kubectl delete envoyproxy/wasm-proxy-config
```

## Next Steps

Checkout the [Developer Guide](/community/develop) to get involved in the project.

[EnvoyExtensionPolicy]: ../../../api/extension_types#envoyextensionpolicy
[EnvoyProxy]: ../../../api/extension_types#envoyproxy
[Gateway]: https://gateway-api.sigs.k8s.io/reference/api-types/gateway/
[HTTPRoute]: https://gateway-api.sigs.k8s.io/reference/api-types/httproute/

## Backend dependencies

Declare HTTP callout dependencies with [extension backend bindings](../extension-backends/).
