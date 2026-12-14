// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"fmt"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/utils"
)

// MergeEnvoyProxyConfigs merges EnvoyProxy configurations using a 3-level hierarchy.
// The merge is performed in two steps, with the MergeType on the more specific
// (override) resource at each step exclusively controlling the merge strategy:
//
// Step 1 - Gateway over GatewayClass:
//   - base: gatewayClassProxy
//   - override: gatewayProxy
//   - mergeType: gatewayProxy.Spec.MergeType (nil → Replace)
//
// Step 2 - Step 1 result over EnvoyGateway defaults:
//   - base: defaultSpec
//   - override: Step 1 result
//   - mergeType: gatewayClassProxy.Spec.MergeType if set, else gatewayProxy.Spec.MergeType (nil → Replace)
//
// The MergeType field in EnvoyGateway defaultSpec has no effect on merge
// behavior; it is treated as an ordinary data field.
//
// Note: If the MergeGateways option is specified then gatewayProxy will be nil
// and will not affect the resulting configuration. Settings not supplied by the
// merged EnvoyProxy are applied later at infrastructure creation time via
// GetEnvoyProxyKubeProvider().
func MergeEnvoyProxyConfigs(
	defaultSpec *egv1a1.EnvoyProxySpec,
	gatewayClassProxy *egv1a1.EnvoyProxy,
	gatewayProxy *egv1a1.EnvoyProxy,
) (*egv1a1.EnvoyProxy, error) {
	merged, err := mergeEnvoyProxyConfigs(defaultSpec, gatewayClassProxy, gatewayProxy)
	return merged.proxy, err
}

type envoyProxyConfig struct {
	proxy                   *egv1a1.EnvoyProxy
	clientCertificateSource *egv1a1.EnvoyProxy
}

func mergeEnvoyProxyConfigs(
	defaultSpec *egv1a1.EnvoyProxySpec,
	gatewayClassProxy *egv1a1.EnvoyProxy,
	gatewayProxy *egv1a1.EnvoyProxy,
) (envoyProxyConfig, error) {
	var defaultProxy *egv1a1.EnvoyProxy
	if defaultSpec != nil {
		defaultProxy = &egv1a1.EnvoyProxy{Spec: *defaultSpec}
	}

	// Step 1: Merge Gateway over GatewayClass. Gateway's MergeType controls this step.
	gatewayMerged, err := mergeEnvoyProxies(
		envoyProxyConfig{proxy: gatewayClassProxy, clientCertificateSource: gatewayClassProxy},
		envoyProxyConfig{proxy: gatewayProxy, clientCertificateSource: gatewayProxy},
		mergeTypeOf(gatewayProxy),
	)
	if err != nil {
		return envoyProxyConfig{}, fmt.Errorf("failed to merge Gateway EnvoyProxy with GatewayClass config: %w", err)
	}

	// Step 2: Merge Step 1 result over EnvoyGateway defaults. GatewayClass's MergeType controls
	// this step, falling back to the Gateway's MergeType so a non-nil value propagates upward.
	merged, err := mergeEnvoyProxies(
		envoyProxyConfig{proxy: defaultProxy, clientCertificateSource: defaultProxy},
		gatewayMerged, mergeTypeOf(gatewayClassProxy, gatewayProxy),
	)
	if err != nil {
		return envoyProxyConfig{}, fmt.Errorf("failed to merge GatewayClass result with EnvoyGateway defaults: %w", err)
	}

	return merged, nil
}

// mergeTypeOf returns the first non-nil MergeType from the given proxies,
// defaulting to Replace if none is set. This allows a more specific proxy's
// MergeType to propagate upward when a less specific proxy has none set.
func mergeTypeOf(proxies ...*egv1a1.EnvoyProxy) egv1a1.MergeType {
	for _, ep := range proxies {
		if ep != nil && ep.Spec.MergeType != nil {
			return *ep.Spec.MergeType
		}
	}
	return egv1a1.Replace
}

// mergeEnvoyProxies merges an override EnvoyProxy over a base EnvoyProxy using
// the given mergeType. If base is nil, override is returned unchanged. If
// override is nil, base is returned unchanged.
func mergeEnvoyProxies(
	base, override envoyProxyConfig,
	mergeType egv1a1.MergeType,
) (envoyProxyConfig, error) {
	if override.proxy == nil {
		return base, nil
	}
	if base.proxy == nil || mergeType == egv1a1.Replace {
		return override, nil
	}

	merged, err := utils.Merge(*alignWorkloadKind(base.proxy, override.proxy), *override.proxy, mergeType)
	if err != nil {
		return envoyProxyConfig{}, err
	}

	// A certificate reference is atomic. In particular, an override that omits the
	// namespace must use its own namespace rather than inherit one from the base.
	ref := apihelpers.GetBackendTLSClientCertificateRef(&override.proxy.Spec)
	source := override.clientCertificateSource
	if ref == nil {
		ref = apihelpers.GetBackendTLSClientCertificateRef(&base.proxy.Spec)
		source = base.clientCertificateSource
	}
	if ref != nil {
		merged.Spec.BackendTLS.ClientCertificateRef = ref.DeepCopy()
	}
	return envoyProxyConfig{proxy: &merged, clientCertificateSource: source}, nil
}

// alignWorkloadKind returns base with its Envoy workload converted to the kind
// that override selects, so a merge never yields both an envoyDeployment and an
// envoyDaemonSet. The container, pod and name settings carry over to the new
// kind; settings that only apply to the previous kind are dropped, including
// its patch and, when switching to a DaemonSet, envoyHpa.
func alignWorkloadKind(base, override *egv1a1.EnvoyProxy) *egv1a1.EnvoyProxy {
	baseKube, overrideKube := kubernetesProvider(base), kubernetesProvider(override)
	if baseKube == nil || overrideKube == nil {
		return base
	}

	switch {
	case overrideKube.EnvoyDaemonSet != nil && overrideKube.EnvoyDeployment == nil && baseKube.EnvoyDeployment != nil:
		aligned := base.DeepCopy()
		kube := aligned.Spec.Provider.Kubernetes
		if kube.EnvoyDaemonSet == nil {
			deployment := kube.EnvoyDeployment
			kube.EnvoyDaemonSet = &egv1a1.KubernetesDaemonSetSpec{
				Pod:       deployment.Pod,
				Container: deployment.Container,
				Name:      deployment.Name,
			}
		}
		kube.EnvoyDeployment = nil
		kube.EnvoyHpa = nil
		return aligned
	case overrideKube.EnvoyDeployment != nil && overrideKube.EnvoyDaemonSet == nil && baseKube.EnvoyDaemonSet != nil:
		aligned := base.DeepCopy()
		kube := aligned.Spec.Provider.Kubernetes
		if kube.EnvoyDeployment == nil {
			daemonSet := kube.EnvoyDaemonSet
			kube.EnvoyDeployment = &egv1a1.KubernetesDeploymentSpec{
				Pod:       daemonSet.Pod,
				Container: daemonSet.Container,
				Name:      daemonSet.Name,
			}
		}
		kube.EnvoyDaemonSet = nil
		return aligned
	}
	return base
}

func kubernetesProvider(ep *egv1a1.EnvoyProxy) *egv1a1.EnvoyProxyKubernetesProvider {
	if ep.Spec.Provider == nil {
		return nil
	}
	return ep.Spec.Provider.Kubernetes
}
