// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"fmt"

	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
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
	var defaultProxy *egv1a1.EnvoyProxy
	if defaultSpec != nil {
		defaultProxy = &egv1a1.EnvoyProxy{Spec: *defaultSpec}
	}

	// Step 1: Merge Gateway over GatewayClass. Gateway's MergeType controls this step.
	gatewayMerged, err := mergeEnvoyProxies(gatewayClassProxy, gatewayProxy, mergeTypeOf(gatewayProxy))
	if err != nil {
		return nil, fmt.Errorf("failed to merge Gateway EnvoyProxy with GatewayClass config: %w", err)
	}

	// Step 2: Merge Step 1 result over EnvoyGateway defaults. GatewayClass's MergeType controls
	// this step, falling back to the Gateway's MergeType so a non-nil value propagates upward.
	merged, err := mergeEnvoyProxies(defaultProxy, gatewayMerged, mergeTypeOf(gatewayClassProxy, gatewayProxy))
	if err != nil {
		return nil, fmt.Errorf("failed to merge GatewayClass result with EnvoyGateway defaults: %w", err)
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
	base *egv1a1.EnvoyProxy,
	override *egv1a1.EnvoyProxy,
	mergeType egv1a1.MergeType,
) (*egv1a1.EnvoyProxy, error) {
	if override == nil {
		return base, nil
	}
	if base == nil {
		return override, nil
	}

	if mergeType == egv1a1.Replace {
		return override, nil
	}

	base = alignWorkloadKind(base, override)
	merged, err := utils.Merge(*withLocalTelemetryNamespaces(base), *withLocalTelemetryNamespaces(override), mergeType)
	if err != nil {
		return nil, err
	}
	return &merged, nil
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

// withLocalTelemetryNamespaces returns a copy of ep in which telemetry backendRefs without a
// namespace point to ep's own namespace. The merged EnvoyProxy takes its metadata from the
// override, so an inherited reference would otherwise resolve against the override's namespace
// instead of the namespace of the EnvoyProxy that declared it.
func withLocalTelemetryNamespaces(ep *egv1a1.EnvoyProxy) *egv1a1.EnvoyProxy {
	if ep.Namespace == "" || ep.Spec.Telemetry == nil {
		return ep
	}

	out := *ep
	out.Spec.Telemetry = ep.Spec.Telemetry.DeepCopy()
	ns := gwapiv1.Namespace(out.Namespace)
	setNamespace := func(refs []egv1a1.BackendRef) {
		for i := range refs {
			if refs[i].Namespace == nil {
				refs[i].Namespace = new(ns)
			}
		}
	}

	telemetry := out.Spec.Telemetry
	if telemetry.AccessLog != nil {
		for i := range telemetry.AccessLog.Settings {
			for j := range telemetry.AccessLog.Settings[i].Sinks {
				sink := &telemetry.AccessLog.Settings[i].Sinks[j]
				if sink.ALS != nil {
					setNamespace(sink.ALS.BackendRefs)
				}
				if sink.OpenTelemetry != nil {
					setNamespace(sink.OpenTelemetry.BackendRefs)
				}
			}
		}
	}
	if telemetry.Metrics != nil {
		for i := range telemetry.Metrics.Sinks {
			if sink := telemetry.Metrics.Sinks[i].OpenTelemetry; sink != nil {
				setNamespace(sink.BackendRefs)
			}
		}
	}
	if telemetry.Tracing != nil {
		setNamespace(telemetry.Tracing.Provider.BackendRefs)
	}
	return &out
}
