+++
title = "Install with Helm"
weight = -100
+++

[Helm](https://helm.sh) is a package manager for Kubernetes that automates the release and management of software on Kubernetes.

Envoy Gateway can be installed via a Helm chart with a few simple steps, depending on if you are deploying for the first time, upgrading Envoy Gateway from an existing installation, or migrating from Envoy Gateway.

## Before you begin

{{% alert title="Compatibility Matrix" color="warning" %}}
Refer to the [Version Compatibility Matrix](/news/releases/matrix) to learn more.
{{% /alert %}}

{{< boilerplate kind-cluster >}}

The Envoy Gateway Helm chart is hosted by DockerHub.

It is published at `oci://docker.io/envoyproxy/gateway-helm`.

{{% alert title="Note" color="primary" %}}
We use `v0.0.0-latest` as the latest development version.

You can visit [Envoy Gateway Helm Chart](https://hub.docker.com/r/envoyproxy/gateway-helm/tags) for more releases.
{{% /alert %}}

## Install with Helm

Install the Gateway API CRDs and Envoy Gateway:

{{% alert title="Gateway API CRD compatibility" color="warning" %}}
The default Helm install applies both Gateway API CRDs and Envoy Gateway CRDs. If your Kubernetes provider already
manages Gateway API CRDs for the cluster, confirm that the provider-installed Gateway API version and channel are
compatible with the Envoy Gateway release and the Gateway API resources you plan to use. If they are compatible,
install only the Envoy Gateway CRDs separately, then install the Envoy Gateway Helm chart with `--set crds.enabled=false`.
{{% /alert %}}

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version {{< helm-version >}} -n envoy-gateway-system --create-namespace
```

Wait for Envoy Gateway to become available:

```shell
kubectl wait --timeout=5m -n envoy-gateway-system deployment/envoy-gateway --for=condition=Available
```

Install the GatewayClass, Gateway, HTTPRoute and example app:

```shell
kubectl apply -f https://github.com/envoyproxy/gateway/releases/download/{{< yaml-version >}}/quickstart.yaml -n default
```

**Note**: [`quickstart.yaml`] defines that Envoy Gateway will listen for
traffic on port 80 on its globally-routable IP address, to make it easy to use
browsers to test Envoy Gateway. When Envoy Gateway sees that its Listener is
using a privileged port (<1024), it will map this internally to an
unprivileged port, so that Envoy Gateway doesn't need additional privileges.
It's important to be aware of this mapping, since you may need to take it into
consideration when debugging.

[`quickstart.yaml`]: https://github.com/envoyproxy/gateway/releases/download/{{< yaml-version >}}/quickstart.yaml

## Installing CRDs separately

The [Envoy Gateway Helm Chart](https://hub.docker.com/r/envoyproxy/gateway-helm/tags) includes two types of CRDs under its crds/ directory:
* [Gateway API CRDs](../concepts/gateway-api/) (from the *experimental* channel): This channel includes additional `alpha` resources
such as `TCPRoute` and `BackendTLSPolicy`, which are commonly used by Envoy Gateway users.
* [Envoy Gateway CRDs](../concepts/gateway_api_extensions/): These are custom CRDs that extend the Gateway API to support additional
Envoy Gateway-specific features.

If you prefer to manage CRDs separately, the [Envoy Gateway CRDs Helm Chart](https://hub.docker.com/r/envoyproxy/gateway-crds-helm/tags) allows you
to install just the CRDs, with fine-grained control over:
* Which Gateway API channel to use (`standard` or `experimental`)
* Whether to include Envoy Gateway-specific CRDs

Use the following command to install the CRDs using `helm template` and `kubectl`

```shell
helm template eg oci://docker.io/envoyproxy/gateway-crds-helm \
  --version {{< helm-version >}} \
  --set crds.gatewayAPI.enabled=true \
  --set crds.gatewayAPI.channel=standard \
  --set crds.envoyGateway.enabled=true \
  | kubectl apply --server-side -f -
```

**Note**: We're using `helm template` piped into `kubectl apply` instead of `helm install` due to a [known Helm limitation](https://github.com/helm/helm/pull/12277)
related to large CRDs in the `templates/` directory.

Once the CRDs are installed, you can install the main Envoy Gateway Helm chart without re-applying CRDs by disabling the dependency via `--set crds.enabled=false`:

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm \
  --version {{< helm-version >}} \
  -n envoy-gateway-system \
  --create-namespace \
  --set crds.enabled=false
```

### Clusters with compatible provider-managed Gateway API CRDs

Some Kubernetes providers can manage Gateway API CRDs for the cluster. For example, GKE can install Gateway API
Standard Channel CRDs when Gateway API is enabled for a cluster. Before relying on provider-managed CRDs, compare the
provider-installed Gateway API version and channel with the [Envoy Gateway compatibility matrix](/news/releases/matrix)
and the Gateway API resources required by your configuration.
You can check the installed Gateway API version and channel from the CRD annotations:

```shell
kubectl get crd gateways.gateway.networking.k8s.io \
  -o go-template='version={{ index .metadata.annotations "gateway.networking.k8s.io/bundle-version" }} channel={{ index .metadata.annotations "gateway.networking.k8s.io/channel" }}{{ "\n" }}'
```

If the provider-managed Gateway API CRDs are compatible, leave the provider as the owner of those CRDs and install only
the Envoy Gateway CRDs:

```shell
helm template eg-crds oci://docker.io/envoyproxy/gateway-crds-helm \
  --version {{< helm-version >}} \
  --set crds.gatewayAPI.enabled=false \
  --set crds.envoyGateway.enabled=true \
  | kubectl apply --server-side -f -
```

Then install the main Envoy Gateway Helm chart without re-applying CRDs. Gateway API safe upgrade policy resources
(the safe-upgrades ValidatingAdmissionPolicy and binding shipped with the Gateway API bundle) are rendered from the
chart templates on install by default, so disable them when these resources are managed outside this chart:

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm \
  --version {{< helm-version >}} \
  -n envoy-gateway-system \
  --create-namespace \
  --set crds.enabled=false
```

If the provider-managed Gateway API CRDs are not compatible with your Envoy Gateway release or required Gateway API
resources, do not mix them with another copy installed by Envoy Gateway. Use a compatible Gateway API CRD installation
method for the cluster first, then install Envoy Gateway with `--set crds.enabled=false`.

## Managing CRDs with Helm

Helm applies the CRDs in the chart's `crds/` directory once, on install, and never upgrades them. To have Helm install
and upgrade the CRDs with every release instead, render them as templates of the release:

* `crds.envoyGateway.managed=true` manages the Envoy Gateway CRDs.
* `crds.gatewayAPI.managed=true` manages the Gateway API CRDs (experimental channel).

Both render from the chart's `crds` dependency, so they need `crds.enabled=true`, its default. A release installed with
`--set crds.enabled=false`, as in the sections above, sets it back to `true` when it turns a set on; the chart refuses
a managed set with `crds.enabled=false`. `crds.enabled=true` also renders the Gateway API safe upgrade policy
resources, so add `--set crds.gatewayAPI.safeUpgradePolicy.enabled=false` where the Gateway API CRDs are managed
outside this chart.

Helm still applies the `crds/` directory on install, so install the release with `--skip-crds`, or with
`--take-ownership` (Helm 3.17 or later) to adopt CRDs that are already in the cluster, for example from an earlier
release of this chart. `--skip-crds` skips every CRD in `crds/`, so use it only when each set is either managed or
installed separately:

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm \
  --version {{< helm-version >}} \
  -n envoy-gateway-system \
  --create-namespace \
  --skip-crds \
  --set crds.envoyGateway.managed=true \
  --set crds.gatewayAPI.managed=true
```

Managed CRDs carry `helm.sh/resource-policy: keep`, so Helm leaves them in place on `helm uninstall` and when they
leave the release, for example when a managed set is turned off again. To have them deleted instead, together with
every resource of those kinds, first apply `crds.keep=false` with a `helm upgrade` while the set is still managed, then
uninstall or turn the set off: an upgrade that turns the set off no longer renders its CRDs, so a `crds.keep=false` in
that same upgrade never reaches them and they are kept. Helm 3 also leaves the annotation on CRDs that already carried
it when the release adopted them; remove it there with `kubectl annotate crd <name> helm.sh/resource-policy-` before
turning the set off. The rendered CRDs are part of the release record, which
Helm stores in a Secret of at most 1 MiB. Managing the Envoy Gateway CRDs alone uses about half of that limit,
managing both sets about three quarters, and both sets grow with each release. Tools that render the chart with
`helm template --include-crds`, such as Argo CD, emit the CRDs twice unless they skip `crds/` (`skipCrds` in Argo CD).

## Upgrading from the previous version

[Helm](https://helm.sh/docs/chart_best_practices/custom_resource_definitions/#some-caveats-and-explanations) does not update CRDs
that live in the `/crds` folder in the Helm Chart. So you will manually need to update the CRDs.
Follow the steps outlined in [this](./install-yaml/#upgrading-from-the-previous-version) section if you're upgrading from a previous version.

Note: make sure to upgrade the CRDs first, then upgrade Envoy Gateway. Otherwise, Envoy Gateway may not find the new CRD versions and could fail to reconcile existing resources.

A release that [manages its CRDs with Helm](#managing-crds-with-helm) upgrades them with `helm upgrade` instead, and
in the right order: Helm applies the CRDs before the Envoy Gateway Deployment in the same upgrade. To switch an existing
release to managed CRDs, let the upgrade adopt the CRDs that `crds/` installed. `helm upgrade` otherwise resets the
release to the chart's default values, so keep the values the release was installed with, here with
`--reset-then-reuse-values`, or by passing the same values files and `--set` flags again:

```shell
helm upgrade eg oci://docker.io/envoyproxy/gateway-helm \
  --version {{< helm-version >}} \
  -n envoy-gateway-system \
  --take-ownership \
  --reset-then-reuse-values \
  --set crds.envoyGateway.managed=true \
  --set crds.gatewayAPI.managed=true
```

A release installed with Helm 4 is applied server-side, and the upgrade then stops on a field conflict for every CRD
that another tool applied last, for example `kubectl apply --server-side`, with content that differs from the chart's.
Add `--force-conflicts` to the command in that case.

{{% alert title="Gateway API v1.6 CRD upgrade required before Envoy Gateway upgrade" color="warning" %}}
This release reconciles `TCPRoute` and `UDPRoute` via the `gateway.networking.k8s.io/v1` API group (promoted in Gateway API v1.6).
**You must upgrade the Gateway API CRDs to v1.6 before upgrading Envoy Gateway** to avoid traffic disruption.

**Standard channel users:** `v1alpha2` is no longer served in the Gateway API v1.6 standard channel.
You must update all `TCPRoute` and `UDPRoute` manifests to `apiVersion: gateway.networking.k8s.io/v1`
before upgrading the CRDs, or those routes will stop being served and traffic will be dropped.

**Experimental channel users:** both `v1` and `v1alpha2` are served after the CRD upgrade, so existing
`v1alpha2` manifests continue to work without immediate changes. Updating manifests to `v1` is still recommended.

If the v1.6 CRDs are not installed before Envoy Gateway is upgraded, TCP and UDP routes will be silently skipped until the CRDs are applied.

The stored version of `TCPRoute` and `UDPRoute` moves from `v1alpha2` to `v1`. Plan a storage-version migration
before `v1alpha2` is eventually removed:

```shell
kubectl get tcproutes.gateway.networking.k8s.io -A -o json | kubectl replace -f -
kubectl get udproutes.gateway.networking.k8s.io -A -o json | kubectl replace -f -
```
{{% /alert %}}

## Helm chart customizations

Some of the quick ways of using the helm install command for envoy gateway installation are below.

{{% alert title="Helm Chart Values" color="primary" %}}
If you want to know all the available fields inside the values.yaml file, please see the [Helm Chart Values](./gateway-helm-api).
{{% /alert %}}

### Enable Backend API

The Backend API is not enabled by default. Enable it via Helm values:

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version {{< helm-version >}} -n envoy-gateway-system --create-namespace --set config.envoyGateway.extensionApis.enableBackend=true
```

Or with a `values.yaml` file:

```yaml
config:
  envoyGateway:
    extensionApis:
      enableBackend: true
```

Then install using the file:

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version {{< helm-version >}} -n envoy-gateway-system --create-namespace -f values.yaml
```

### Increase the replicas

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version {{< helm-version >}} -n envoy-gateway-system --create-namespace --set deployment.replicas=2
```

### Change the kubernetesClusterDomain name

If you have installed your cluster with different domain name you can use below command.

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version {{< helm-version >}} -n envoy-gateway-system --create-namespace --set kubernetesClusterDomain=<domain name>
```

**Note**: Above are some of the ways we can directly use for customization of our installation. But if you are looking for more complex changes [values.yaml](https://helm.sh/docs/chart_template_guide/values_files/) comes to rescue.

### Using values.yaml file for complex installation

```yaml
deployment:
  envoyGateway:
    resources:
      limits:
        cpu: 700m
        memory: 128Mi
      requests:
        cpu: 10m
        memory: 64Mi
  ports:
    - name: grpc
      port: 18005
      targetPort: 18000
    - name: ratelimit
      port: 18006
      targetPort: 18001

config:
  envoyGateway:
    logging:
      level:
        default: debug
```

Here we have made three changes to our values.yaml file. Increase the resources limit for cpu to `700m`, changed the port for grpc to `18005` and for ratelimit to `18006` and also updated the logging level to `debug`.

You can use the below command to install the envoy gateway using values.yaml file.

```shell
helm install eg oci://docker.io/envoyproxy/gateway-helm --version {{< helm-version >}} -n envoy-gateway-system --create-namespace -f values.yaml
```

{{< boilerplate open-ports >}}

{{% alert title="Next Steps" color="warning" %}}
Envoy Gateway should now be successfully installed and running.  To experience more abilities of Envoy Gateway, refer to [Tasks](../tasks).
{{% /alert %}}
