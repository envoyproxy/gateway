# gateway-helm

![Version: v0.0.0-latest](https://img.shields.io/badge/Version-v0.0.0--latest-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: latest](https://img.shields.io/badge/AppVersion-latest-informational?style=flat-square)

The Helm chart for Envoy Gateway

**Homepage:** <https://gateway.envoyproxy.io/>

## Maintainers

| Name | Email | URL |
| ---- | ------ | --- |
| envoy-gateway-steering-committee |  | <https://github.com/envoyproxy/gateway/blob/main/GOVERNANCE.md> |
| envoy-gateway-maintainers |  | <https://github.com/envoyproxy/gateway/blob/main/CODEOWNERS> |

## Source Code

* <https://github.com/envoyproxy/gateway>

## Requirements

| Repository | Name | Version |
|------------|------|---------|
|  | crds | 0.0.0 |

## Usage

[Helm](https://helm.sh) must be installed to use the charts.
Please refer to Helm's [documentation](https://helm.sh/docs) to get started.

### Install from DockerHub

Once Helm has been set up correctly, install the chart from dockerhub:

``` shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version v0.0.0-latest -n envoy-gateway-system --create-namespace
```

Image overrides target different components. `global.images.envoyGateway.*` configures the Envoy Gateway control plane Deployment rendered by this chart. `global.images.envoyProxy.*` configures the managed Envoy Proxy data plane through the generated `EnvoyGateway` config.

This command installs both Gateway API CRDs and Envoy Gateway CRDs. If your Kubernetes provider already manages
Gateway API CRDs for the cluster, confirm that the provider-installed Gateway API version and channel are compatible
with the Envoy Gateway release and the Gateway API resources you plan to use. If they are compatible, install only the
Envoy Gateway CRDs separately and use `--set crds.enabled=false` when installing this chart.

You can find all helm chart release in [Dockerhub](https://hub.docker.com/r/envoyproxy/gateway-helm/tags)

### Install from Source Code

You can also install the helm chart from the source code:

To install the eg chart along with Gateway API CRDs and Envoy Gateway CRDs:

``` shell
make kube-deploy TAG=latest
```

### Skip install CRDs

You can install the eg chart without the bundled Gateway API CRDs, Envoy Gateway CRDs, and Gateway API safe upgrade
policy resources by setting `crds.enabled=false`. Make sure these resources exist in the cluster before installing the
chart with `--set crds.enabled=false`, otherwise Envoy Gateway may fail to start.

If your Kubernetes provider manages compatible Gateway API CRDs, install only the Envoy Gateway CRDs from the
`gateway-crds-helm` chart first:

``` shell
helm template eg-crds oci://docker.io/envoyproxy/gateway-crds-helm --set 'crds.gatewayAPI.enabled=false' --set 'crds.envoyGateway.enabled=true' \
    --version v0.0.0-latest | kubectl apply --server-side -f -
```

If the provider-managed Gateway API CRDs are not compatible, use a compatible Gateway API CRD installation method for
the cluster first, then install this chart with `--set crds.enabled=false`.

After the required CRDs are installed, install the eg chart with `--set crds.enabled=false`. Setting `crds.enabled=false`
also skips the Gateway API safe upgrade policy resources (the safe-upgrades ValidatingAdmissionPolicy and binding shipped
with the Gateway API bundle), so manage them outside this chart when these resources are owned elsewhere:

``` shell
helm install eg --create-namespace oci://docker.io/envoyproxy/gateway-helm --version v0.0.0-latest -n envoy-gateway-system --set crds.enabled=false
```

### Manage CRDs with Helm

Helm applies the CRDs in the chart's `crds/` directory once, on install, and never upgrades them. To have Helm install
and upgrade the CRDs with every release instead, render them as templates with `crds.envoyGateway.managed=true` (Envoy
Gateway CRDs) and `crds.gatewayAPI.managed=true` (Gateway API CRDs, experimental channel). Install the release with
`--skip-crds`, so the `crds/` directory is not applied first, or with `--take-ownership` (Helm 3.17 or later) to adopt
CRDs that are already in the cluster, for example from an earlier release of this chart. `--skip-crds` skips every CRD
in `crds/`, so use it only when each set is either managed or installed separately:

``` shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version v0.0.0-latest -n envoy-gateway-system --create-namespace --skip-crds --set crds.envoyGateway.managed=true --set crds.gatewayAPI.managed=true
```

To switch an existing release to managed CRDs, run `helm upgrade --take-ownership` with the same values, so the
upgrade adopts the CRDs that `crds/` installed. A release installed with Helm 4 is applied server-side and also needs
`--force-conflicts` when another tool, such as `kubectl apply --server-side`, applied the CRDs last.

Both sets render from the chart's `crds` dependency, so they need `crds.enabled=true`, its default; the chart refuses
a managed set with `crds.enabled=false`. `crds.enabled=true` also renders the Gateway API safe upgrade policy
resources, so set `crds.gatewayAPI.safeUpgradePolicy.enabled=false` where the Gateway API CRDs are managed outside
this chart.

Managed CRDs carry `helm.sh/resource-policy: keep`, so Helm leaves them in place on `helm uninstall` and when they
leave the release, for example when a managed set is turned off again. To have them deleted instead, together with
every resource of those kinds, first apply `crds.keep=false` with a `helm upgrade` while the set is still managed, then
uninstall or turn the set off: an upgrade that turns the set off no longer renders its CRDs, so a `crds.keep=false` in
that same upgrade never reaches them and they are kept. Helm 3 also leaves the annotation on CRDs that already carried
it when the release adopted them; remove it there with `kubectl annotate crd <name> helm.sh/resource-policy-` before
turning the set off. The rendered CRDs are part of the release record, which
Helm stores in a Secret of at most 1 MiB: managing the Envoy Gateway CRDs alone uses about half of that limit, managing
both sets about three quarters, and both sets grow with each release.

To uninstall the chart:

``` shell
helm uninstall eg -n envoy-gateway-system
```

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| certgen | object | `{"job":{"affinity":{},"annotations":{},"args":[],"nodeSelector":{},"pod":{"annotations":{},"labels":{},"securityContext":{"fsGroup":65532,"runAsGroup":65532,"runAsNonRoot":true,"runAsUser":65532,"seccompProfile":{"type":"RuntimeDefault"}}},"resources":{},"securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]},"privileged":false,"readOnlyRootFilesystem":true,"runAsGroup":65532,"runAsNonRoot":true,"runAsUser":65532,"seccompProfile":{"type":"RuntimeDefault"}},"tolerations":[],"ttlSecondsAfterFinished":30},"rbac":{"annotations":{},"labels":{}}}` | Certgen is used to generate the certificates required by EnvoyGateway. If you want to construct a custom certificate, you can generate a custom certificate through Cert-Manager before installing EnvoyGateway. Certgen will not overwrite the custom certificate. Please do not manually modify `values.yaml` to disable certgen, it may cause EnvoyGateway OIDC,OAuth2,etc. to not work as expected. |
| commonLabels | object | `{}` | Labels to apply to all resources |
| config.envoyGateway | object | `{"extensionApis":{},"gateway":{"controllerName":"gateway.envoyproxy.io/gatewayclass-controller"},"logging":{"level":{"default":"info"}},"provider":{"type":"Kubernetes"}}` | EnvoyGateway configuration. Visit https://gateway.envoyproxy.io/docs/api/extension_types/#envoygateway to view all options. Values are rendered as templates, so a parent chart can set one from a global value, e.g. `value: '{{ .Values.global.myValue }}'` in `provider.kubernetes.rateLimitDeployment.container.env`. |
| crds.enabled | bool | `true` | Install Envoy Gateway CRDs, Gateway API CRDs, and Gateway API safe upgrade policy resources. Set to false when these resources are managed separately. |
| crds.envoyGateway.managed | bool | `false` | Render the Envoy Gateway CRDs as templates of the release, so Helm installs and upgrades them with the chart instead of applying them once from the crds/ directory. Install or upgrade the release with `--take-ownership` to adopt CRDs that are already in the cluster, or install it with `--skip-crds` when every CRD set is managed or installed separately. |
| crds.gatewayAPI.managed | bool | `false` | Render the Gateway API CRDs (experimental channel) as templates of the release, like `crds.envoyGateway.managed`. |
| crds.keep | bool | `true` | Add `helm.sh/resource-policy: keep` to managed CRDs, so Helm leaves them and their resources in place on `helm uninstall` and when they leave the release. To delete them instead, apply `false` with a `helm upgrade` while the set is still managed, before the uninstall or the upgrade that turns it off. |
| createNamespace | bool | `false` |  |
| deployment.annotations | object | `{}` |  |
| deployment.envoyGateway.extraEnv | list | `[]` | Additional environment variables for the envoy-gateway container. Values are rendered as templates, so a parent chart can set one from a global value, e.g. `value: '{{ .Values.global.myValue }}'`. |
| deployment.envoyGateway.image.repository | string | `""` |  |
| deployment.envoyGateway.image.tag | string | `""` |  |
| deployment.envoyGateway.imagePullPolicy | string | `""` |  |
| deployment.envoyGateway.imagePullSecrets | list | `[]` |  |
| deployment.envoyGateway.livenessProbe.httpGet.path | string | `"/healthz"` |  |
| deployment.envoyGateway.livenessProbe.httpGet.port | int | `8081` |  |
| deployment.envoyGateway.livenessProbe.periodSeconds | int | `20` |  |
| deployment.envoyGateway.livenessProbe.successThreshold | int | `1` |  |
| deployment.envoyGateway.livenessProbe.timeoutSeconds | int | `1` |  |
| deployment.envoyGateway.readinessProbe.httpGet.path | string | `"/readyz"` |  |
| deployment.envoyGateway.readinessProbe.httpGet.port | int | `8081` |  |
| deployment.envoyGateway.readinessProbe.periodSeconds | int | `10` |  |
| deployment.envoyGateway.readinessProbe.successThreshold | int | `1` |  |
| deployment.envoyGateway.readinessProbe.timeoutSeconds | int | `1` |  |
| deployment.envoyGateway.resources.limits.memory | string | `"1024Mi"` |  |
| deployment.envoyGateway.resources.requests.cpu | string | `"100m"` |  |
| deployment.envoyGateway.resources.requests.memory | string | `"256Mi"` |  |
| deployment.envoyGateway.securityContext.allowPrivilegeEscalation | bool | `false` |  |
| deployment.envoyGateway.securityContext.capabilities.drop[0] | string | `"ALL"` |  |
| deployment.envoyGateway.securityContext.privileged | bool | `false` |  |
| deployment.envoyGateway.securityContext.readOnlyRootFilesystem | bool | `true` |  |
| deployment.envoyGateway.securityContext.runAsGroup | int | `65532` |  |
| deployment.envoyGateway.securityContext.runAsNonRoot | bool | `true` |  |
| deployment.envoyGateway.securityContext.runAsUser | int | `65532` |  |
| deployment.envoyGateway.securityContext.seccompProfile.type | string | `"RuntimeDefault"` |  |
| deployment.envoyGateway.startupProbe.failureThreshold | int | `30` |  |
| deployment.envoyGateway.startupProbe.httpGet.path | string | `"/healthz"` |  |
| deployment.envoyGateway.startupProbe.httpGet.port | int | `8081` |  |
| deployment.envoyGateway.startupProbe.periodSeconds | int | `1` |  |
| deployment.envoyGateway.startupProbe.successThreshold | int | `1` |  |
| deployment.envoyGateway.startupProbe.timeoutSeconds | int | `1` |  |
| deployment.envoyGateway.strategy | object | `{}` | Volume source for the Wasm module cache mounted at /var/lib/eg/wasm. Defaults to an emptyDir when left empty. Example: persist the Wasm module cache across controller restarts by backing it with a PersistentVolumeClaim:   wasmCacheVolume:     persistentVolumeClaim:       claimName: envoy-gateway-wasm-cache |
| deployment.envoyGateway.wasmCacheVolume | object | `{}` |  |
| deployment.pod.affinity | object | `{}` |  |
| deployment.pod.annotations."prometheus.io/port" | string | `"19001"` |  |
| deployment.pod.annotations."prometheus.io/scrape" | string | `"true"` |  |
| deployment.pod.extraContainers | list | `[]` | Additional sidecar containers on the deployment definition. |
| deployment.pod.extraVolumeMounts | list | `[]` |  |
| deployment.pod.extraVolumes | list | `[]` |  |
| deployment.pod.initContainers | list | `[]` | Additional init containers on the deployment definition. Also used for native sidecars (an init container with restartPolicy: Always). |
| deployment.pod.labels | object | `{}` |  |
| deployment.pod.nodeSelector | object | `{}` |  |
| deployment.pod.securityContext.fsGroup | int | `65532` |  |
| deployment.pod.securityContext.runAsGroup | int | `65532` |  |
| deployment.pod.securityContext.runAsNonRoot | bool | `true` |  |
| deployment.pod.securityContext.runAsUser | int | `65532` |  |
| deployment.pod.securityContext.seccompProfile.type | string | `"RuntimeDefault"` |  |
| deployment.pod.tolerations | list | `[]` |  |
| deployment.pod.topologySpreadConstraints | list | `[]` |  |
| deployment.ports[0].name | string | `"grpc"` |  |
| deployment.ports[0].port | int | `18000` |  |
| deployment.ports[0].targetPort | int | `18000` |  |
| deployment.ports[1].name | string | `"ratelimit"` |  |
| deployment.ports[1].port | int | `18001` |  |
| deployment.ports[1].targetPort | int | `18001` |  |
| deployment.ports[2].name | string | `"wasm"` |  |
| deployment.ports[2].port | int | `18002` |  |
| deployment.ports[2].targetPort | int | `18002` |  |
| deployment.ports[3].name | string | `"metrics"` |  |
| deployment.ports[3].port | int | `19001` |  |
| deployment.ports[3].targetPort | int | `19001` |  |
| deployment.priorityClassName | string | `nil` |  |
| deployment.replicas | int | `1` |  |
| extensionManagersMap | object | `{}` | Extension managers keyed by name, rendered into `config.envoyGateway.extensionManagers`. Each entry takes the ExtensionManager fields (https://gateway.envoyproxy.io/docs/api/extension_types/#extensionmanager) except `name`, which comes from the key, plus `order` (non-negative integer sort key, default 0; ties sort by name) and `enabled` (default true; a bool, or a template string such as "{{ .Values.global.myExtension.enabled }}" that renders to true or false). Can't be combined with `config.envoyGateway.extensionManagers` or `config.envoyGateway.extensionManager`. |
| global.imagePullSecrets | list | `[]` | Global override for image pull secrets |
| global.imageRegistry | string | `""` | Global override for image registry |
| global.images.envoyGateway.image | string | `nil` | Full image for the Envoy Gateway control plane Deployment installed by this chart. |
| global.images.envoyGateway.pullPolicy | string | `nil` | Image pull policy for the Envoy Gateway control plane Deployment. Default behavior: latest images will be Always else IfNotPresent. |
| global.images.envoyGateway.pullSecrets | list | `[]` | Pull secrets for the Envoy Gateway control plane Deployment. |
| global.images.envoyProxy.image | string | `"docker.io/envoyproxy/envoy:distroless-dev"` | Full image for the managed Envoy Proxy data plane. This updates the generated `envoyProxy` config and does not change the `envoy-gateway` control plane Deployment image. Defaults to the Envoy Proxy image this Envoy Gateway release is built for. An image set inline under `config.envoyGateway.envoyProxy` takes precedence. Set to `""` to omit it and fall back to the default image built into `envoy-gateway`. |
| global.images.envoyProxy.pullPolicy | string | `""` | Image pull policy for the managed Envoy Proxy data plane. Default behavior: IfNotPresent. |
| global.images.envoyProxy.pullSecrets | list | `[]` | Pull secrets for the managed Envoy Proxy data plane. |
| global.images.ratelimit.image | string | `"docker.io/envoyproxy/ratelimit:master"` |  |
| global.images.ratelimit.pullPolicy | string | `"IfNotPresent"` |  |
| global.images.ratelimit.pullSecrets | list | `[]` |  |
| hpa.behavior | object | `{}` |  |
| hpa.enabled | bool | `false` |  |
| hpa.maxReplicas | int | `1` |  |
| hpa.metrics | list | `[]` |  |
| hpa.minReplicas | int | `1` |  |
| kubernetesClusterDomain | string | `"cluster.local"` |  |
| namespaceOverride | string | `""` | Override the namespace for resources deployed by the chart. Defaults to the release namespace. |
| podDisruptionBudget.minAvailable | int | `0` |  |
| rbac | object | `{"create":true}` | RBAC configuration. If disabled (`rbac.create=false`), no Roles, RoleBindings, ClusterRoles, or ClusterRoleBindings will be created by the chart. Warning: If disabled, you must manage and apply the required RBAC permissions externally, otherwise Envoy Gateway will lack permissions to watch resources and will not work as expected. |
| rbac.create | bool | `true` | Specifies whether RBAC resources should be created |
| service.annotations | object | `{}` |  |
| service.trafficDistribution | string | `""` |  |
| service.type | string | `"ClusterIP"` | Service type. Can be set to LoadBalancer with specific IP, e.g.: type: LoadBalancer loadBalancerIP: 10.236.90.20 |
| serviceAccount.annotations | object | `{}` | Annotations to add to the envoy-gateway ServiceAccount, e.g. to bind it to a cloud identity (Azure Workload Identity, EKS IRSA, GKE Workload Identity). |
| topologyInjector.annotations | object | `{}` |  |
| topologyInjector.enabled | bool | `true` |  |
