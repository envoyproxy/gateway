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

Envoy Gateway supports three types of Wasm extensions:
* HTTP Wasm Extension: The Wasm extension is fetched from a remote URL.
* Image Wasm Extension: The Wasm extension is packaged as an OCI image and fetched from an image registry.
* Registered Wasm module: The Wasm extension is loaded from a module registered on [EnvoyProxy][] (`spec.wasmModules`). Today only a Local filesystem path is supported. Omit `code` and set `wasm[].name` to the registered module name.

The following example demonstrates how to configure an [EnvoyExtensionPolicy][] to attach a Wasm extension to an [EnvoyExtensionPolicy][] .
This Wasm extension adds a custom header `x-wasm-custom: FOO` to the response.

### HTTP Wasm Extension

This [EnvoyExtensionPolicy][] configuration fetches the Wasm extension from an HTTP URL.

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
    code:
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
    code:
      type: HTTP
      http:
        url: https://raw.githubusercontent.com/envoyproxy/examples/main/wasm-cc/lib/envoy_filter_http_wasm_example.wasm
        sha256: 79c9f85128bb0177b6511afa85d587224efded376ac0ef76df56595f1e6315c0
```

{{% /tab %}}
{{< /tabpane >}}

Verify the EnvoyExtensionPolicy status:

```shell
kubectl get envoyextensionpolicy/wasm-test -o yaml
```

### Image Wasm Extension

This [EnvoyExtensionPolicy][] configuration fetches the Wasm extension from an OCI image.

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
    code:
      type: Image
      image:
        url: zhaohuabing/testwasm:v0.0.1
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
    code:
      type: Image
      image:
        url: zhaohuabing/testwasm:v0.0.1
```

{{% /tab %}}
{{< /tabpane >}}

### Registered Wasm module

Register the module on the [EnvoyProxy][] attached to the Gateway, then omit `code` and set `wasm[].name` to that module name on the [EnvoyExtensionPolicy][]. Local modules skip both the control-plane download cache and the proxy HTTP fetch from Envoy Gateway, loading synchronously from disk. This avoids the fail-closed load window that remote Wasm modules have when configuration is applied.

Envoy Gateway does not place Local modules on the proxy container. On Kubernetes `1.35` and later (GA in `1.36`) with a container runtime that supports Image Volumes (such as containerd `2.1` or later), you can mount an OCI Wasm image built with [Build a Wasm image](../build-wasm-image/) directly using [Kubernetes Image Volumes](https://kubernetes.io/docs/tasks/configure-pod-container/image-volumes/) with no init container or custom Envoy image.

Create an [EnvoyProxy][] that mounts the OCI Wasm image and registers the local path (if your `GatewayClass` or `Gateway` already references an `EnvoyProxy`, add `volumes`, `volumeMounts`, and `wasmModules` to that existing resource):

{{< tabpane text=true >}}
{{% tab header="Apply from stdin" %}}

```shell
cat <<EOF | kubectl apply -f -
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: EnvoyProxy
metadata:
  name: custom-proxy-config
  namespace: envoy-gateway-system
spec:
  provider:
    type: Kubernetes
    kubernetes:
      envoyDeployment:
        pod:
          volumes:
          - name: example-filter-wasm
            image:
              reference: zhaohuabing/testwasm:v0.0.1
              pullPolicy: IfNotPresent
        container:
          volumeMounts:
          - name: example-filter-wasm
            mountPath: /var/lib/envoy/wasm/example-filter
            readOnly: true
  wasmModules:
  - name: example-filter
    source:
      type: Local
      local:
        path: /var/lib/envoy/wasm/example-filter/plugin.wasm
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
  name: custom-proxy-config
  namespace: envoy-gateway-system
spec:
  provider:
    type: Kubernetes
    kubernetes:
      envoyDeployment:
        pod:
          volumes:
          - name: example-filter-wasm
            image:
              reference: zhaohuabing/testwasm:v0.0.1
              pullPolicy: IfNotPresent
        container:
          volumeMounts:
          - name: example-filter-wasm
            mountPath: /var/lib/envoy/wasm/example-filter
            readOnly: true
  wasmModules:
  - name: example-filter
    source:
      type: Local
      local:
        path: /var/lib/envoy/wasm/example-filter/plugin.wasm
```

{{% /tab %}}
{{< /tabpane >}}

For private registries, add the registry credential Secret to `provider.kubernetes.envoyDeployment.pod.imagePullSecrets`. Because kubelet pulls the image volume (unlike `code.image.pullSecretRef`, which Envoy Gateway reads), the Secret must exist in the proxy namespace (`envoy-gateway-system` by default, or the Gateway's namespace when Gateway namespace mode is enabled).

On Kubernetes versions earlier than `1.35`, provide the `.wasm` file using one of these alternatives:
- Build a custom Envoy image containing the `.wasm` file.
- Copy the `.wasm` file from an `initContainer` into a shared `emptyDir` volume mounted on the Envoy container.

Attach the [EnvoyProxy][] to the `GatewayClass` with `spec.parametersRef` (skip this step if you updated an `EnvoyProxy` that is already attached):

```shell
kubectl patch gatewayclass eg --type=merge -p '{
  "spec": {
    "parametersRef": {
      "group": "gateway.envoyproxy.io",
      "kind": "EnvoyProxy",
      "name": "custom-proxy-config",
      "namespace": "envoy-gateway-system"
    }
  }
}'
```

Wait for the Envoy proxy Deployment rollout to finish before applying the `EnvoyExtensionPolicy`. Applying the policy before the rollout completes (including when migrating an existing Gateway from `code.type: Image` or `code.type: HTTP`) pushes the local file path to older pods that do not have the volume mounted yet, causing those pods to reject the listener update:

```shell
kubectl rollout status deployment -n envoy-gateway-system --selector=gateway.envoyproxy.io/owning-gateway-namespace=default,gateway.envoyproxy.io/owning-gateway-name=eg
```

If you applied `EnvoyExtensionPolicy/wasm-test` from an earlier section, delete it first so the test confirms the local module loaded:

```shell
kubectl delete envoyextensionpolicy/wasm-test --ignore-not-found
```

Then apply the EnvoyExtensionPolicy:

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
  - name: example-filter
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
  - name: example-filter
    rootID: my_root_id
```

{{% /tab %}}
{{< /tabpane >}}

Verify the EnvoyExtensionPolicy status:

```shell
kubectl get envoyextensionpolicy/wasm-test -o yaml
```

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

Delete the EnvoyExtensionPolicy:

```shell
kubectl delete envoyextensionpolicy/wasm-test
```

If you used the registered Wasm module example, remove `spec.parametersRef` from the `GatewayClass` before deleting the `EnvoyProxy`:

```shell
kubectl patch gatewayclass eg --type=json -p '[{"op":"remove","path":"/spec/parametersRef"}]'
kubectl delete envoyproxy/custom-proxy-config -n envoy-gateway-system
```

## Next Steps

Checkout the [Developer Guide](/community/develop) to get involved in the project.

[EnvoyExtensionPolicy]: ../../../api/extension_types#envoyextensionpolicy
[EnvoyProxy]: ../../../api/extension_types#envoyproxy
[Gateway]: https://gateway-api.sigs.k8s.io/reference/api-types/gateway/
[HTTPRoute]: https://gateway-api.sigs.k8s.io/reference/api-types/httproute/

## Backend dependencies

Declare HTTP callout dependencies with [extension backend bindings](../extension-backends/).
