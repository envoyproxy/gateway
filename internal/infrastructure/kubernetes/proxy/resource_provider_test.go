// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/cmd/envoy"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	gwapiresource "github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	infracommon "github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/common"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/test"
)

const (
	// envoyHTTPPort is the container port number of Envoy's HTTP endpoint.
	envoyHTTPPort = int32(8080)
	// envoyHTTPSPort is the container port number of Envoy's HTTPS endpoint.
	envoyHTTPSPort = int32(8443)
	// gatewayClassName is the gateway class name used in tests.
	gatewayClassName = "envoy-gateway-class"
)

type fakeKubernetesInfraProvider struct {
	ControllerNamespace          string
	ControllerName               string
	ControllerFullName           string
	ControllerServiceAccountName string
	DNSDomain                    string
	EnvoyGateway                 *egv1a1.EnvoyGateway
	KubernetesVersion            string
}

func newFakeKubernetesInfraProvider(cfg *config.Server) *fakeKubernetesInfraProvider {
	return &fakeKubernetesInfraProvider{
		ControllerNamespace:          cfg.ControllerNamespace,
		ControllerName:               cfg.ControllerName,
		ControllerFullName:           cfg.ControllerFullName,
		ControllerServiceAccountName: cfg.ControllerServiceAccountName,
		DNSDomain:                    cfg.DNSDomain,
		EnvoyGateway:                 cfg.EnvoyGateway,
	}
}

func (f *fakeKubernetesInfraProvider) GetControllerNamespace() string {
	return f.ControllerNamespace
}

func (f *fakeKubernetesInfraProvider) GetControllerName() string {
	return f.ControllerName
}

func (f *fakeKubernetesInfraProvider) GetControllerFullName() string {
	return f.ControllerFullName
}

func (f *fakeKubernetesInfraProvider) GetControllerServiceAccountName() string {
	return f.ControllerServiceAccountName
}

func (f *fakeKubernetesInfraProvider) GetDNSDomain() string {
	return f.DNSDomain
}

func (f *fakeKubernetesInfraProvider) GetEnvoyGateway() *egv1a1.EnvoyGateway {
	return f.EnvoyGateway
}

func (f *fakeKubernetesInfraProvider) GetOwnerReferenceUID(_ context.Context, _ *ir.Infra) (map[string]types.UID, error) {
	if apihelpers.GatewayNamespaceMode(f.EnvoyGateway) {
		return map[string]types.UID{
			gwapiresource.KindGateway: "test-owner-reference-uid-for-gateway",
		}, nil
	}
	return map[string]types.UID{
		gwapiresource.KindGatewayClass: "test-owner-reference-uid-for-gatewayclass",
	}, nil
}

func (f *fakeKubernetesInfraProvider) GetResourceNamespace(infra *ir.Infra) string {
	if apihelpers.GatewayNamespaceMode(f.EnvoyGateway) {
		return infra.Proxy.Namespace
	}
	return f.ControllerNamespace
}

func (f *fakeKubernetesInfraProvider) GetKubernetesVersion(context.Context) string {
	return f.KubernetesVersion
}

func newTestInfra() *ir.Infra {
	return newTestInfraWithAnnotations(nil)
}

func newTestInfraWithNamespacedName(gwNN types.NamespacedName) *ir.Infra {
	i := newTestInfraWithAnnotations(nil)
	i.Proxy.Name = gwNN.Name
	i.Proxy.Namespace = gwNN.Namespace
	i.Proxy.GetProxyMetadata().Labels[gatewayapi.OwningGatewayNamespaceLabel] = gwNN.Namespace
	i.Proxy.GetProxyMetadata().Labels[gatewayapi.OwningGatewayNameLabel] = gwNN.Name
	i.Proxy.GetProxyMetadata().OwnerReference = &ir.ResourceMetadata{
		Kind: gwapiresource.KindGateway,
		Name: gwNN.Name,
	}

	return i
}

func newTestInfraWithCustomServiceAccount(gwNN types.NamespacedName) *ir.Infra {
	i := newTestInfraWithNamespacedName(gwNN)
	i.Proxy.Config = new(egv1a1.EnvoyProxy)
	i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
	i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
		EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{
			Name: new("custom-sa"),
		},
	}

	return i
}

func newTestInfraWithIPFamily(family *egv1a1.IPFamily) *ir.Infra {
	i := newTestInfra()
	i.Proxy.Config = &egv1a1.EnvoyProxy{
		Spec: egv1a1.EnvoyProxySpec{
			IPFamily: family,
		},
	}
	return i
}

func newTestIPv6Infra() *ir.Infra {
	i := newTestInfra()
	i.Proxy.Config = &egv1a1.EnvoyProxy{
		Spec: egv1a1.EnvoyProxySpec{
			IPFamily: new(egv1a1.IPv6),
		},
	}
	return i
}

func newTestDualStackInfra() *ir.Infra {
	i := newTestInfra()
	i.Proxy.Config = &egv1a1.EnvoyProxy{
		Spec: egv1a1.EnvoyProxySpec{
			IPFamily: new(egv1a1.DualStack),
		},
	}
	return i
}

func newTestInfraWithAnnotations(annotations map[string]string) *ir.Infra {
	return newTestInfraWithAnnotationsAndLabels(annotations, nil)
}

func newTestInfraWithAddresses(addresses []string) *ir.Infra {
	infra := newTestInfraWithAnnotationsAndLabels(nil, nil)
	infra.Proxy.Addresses = addresses

	return infra
}

func newTestInfraWithAnnotationsAndLabels(annotations, labels map[string]string) *ir.Infra {
	i := ir.NewInfra()

	i.Proxy.GetProxyMetadata().Annotations = annotations
	if len(labels) > 0 {
		i.Proxy.GetProxyMetadata().Labels = labels
	}
	i.Proxy.GetProxyMetadata().Labels[gatewayapi.OwningGatewayNamespaceLabel] = "default"
	i.Proxy.GetProxyMetadata().Labels[gatewayapi.OwningGatewayNameLabel] = i.Proxy.Name
	i.Proxy.GetProxyMetadata().OwnerReference = &ir.ResourceMetadata{
		Kind: gwapiresource.KindGatewayClass,
		Name: gatewayClassName,
	}
	i.Proxy.Listeners = []*ir.ProxyListener{
		{
			Ports: []ir.ListenerPort{
				{
					Name:          "EnvoyHTTPPort",
					Protocol:      ir.TCPProtocolType,
					ContainerPort: envoyHTTPPort,
				},
				{
					Name:          "EnvoyHTTPSPort",
					Protocol:      ir.TCPProtocolType,
					ContainerPort: envoyHTTPSPort,
				},
			},
		},
	}

	return i
}

func TestDeployment(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}

	cases := []struct {
		caseName             string
		infra                *ir.Infra
		deploy               *egv1a1.KubernetesDeploymentSpec
		hpa                  *egv1a1.KubernetesHorizontalPodAutoscalerSpec
		shutdown             *egv1a1.ShutdownConfig
		shutdownManager      *egv1a1.ShutdownManager
		proxyLogging         map[egv1a1.ProxyLogComponent]egv1a1.LogLevel
		bootstrap            string
		telemetry            *egv1a1.ProxyTelemetry
		concurrency          *int32
		extraArgs            []string
		gatewayNamespaceMode bool
	}{
		{
			caseName: "default",
			infra:    newTestInfra(),
			deploy:   nil,
		},
		{
			caseName: "custom",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					Labels: map[string]string{
						"foo.bar": "custom-label",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
						Capabilities: &corev1.Capabilities{
							Add: []corev1.Capability{
								"NET_ADMIN",
							},
						},
					},
				},
			},
		},
		{
			caseName: "patch-deployment",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"spec\":{\"template\":{\"spec\":{\"hostNetwork\":true,\"dnsPolicy\":\"ClusterFirstWithHostNet\"}}}}"),
					},
				},
			},
		},
		{
			caseName: "shutdown-manager",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte(`{
							"spec":{
								"template":{
									"spec":{
										"containers":[{
											"name":"shutdown-manager",
											"resources":{
												"requests":{"cpu":"100m","memory":"64Mi"},
												"limits":{"cpu":"200m","memory":"96Mi"}
											},
											"securityContext":{"runAsUser":1234},
											"env":[
												{"name":"env_a","value":"env_a_value"},
												{"name":"env_b","value":"env_b_value"}
											]
										}]
									}
								}
							}
						}`),
					},
				},
			},
			shutdown: &egv1a1.ShutdownConfig{
				DrainTimeout:     new(gwapiv1.Duration("30s")),
				MinDrainDuration: new(gwapiv1.Duration("15s")),
			},
			shutdownManager: &egv1a1.ShutdownManager{
				Image: new("privaterepo/envoyproxy/gateway-dev:v1.2.3"),
			},
		},
		{
			caseName: "shutdown-manager-readonly-rootfs",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Container: &egv1a1.KubernetesContainerSpec{
					SecurityContext: &corev1.SecurityContext{
						ReadOnlyRootFilesystem: new(true),
					},
				},
			},
		},
		{
			caseName:  "bootstrap",
			infra:     newTestInfra(),
			deploy:    nil,
			bootstrap: `test bootstrap config`,
		},
		{
			caseName: "ipv6",
			infra:    newTestIPv6Infra(),
			deploy:   nil,
		},
		{
			caseName: "dual-stack",
			infra:    newTestDualStackInfra(),
			deploy:   nil,
		},
		{
			caseName: "extension-env",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  "env_a",
							Value: "env_a_value",
						},
						{
							Name:  "env_b",
							Value: "env_b_value",
						},
					},
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "default-env",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env:   nil,
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "volumes",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
					Volumes: []corev1.Volume{
						{
							Name: "certs",
							VolumeSource: corev1.VolumeSource{
								// #nosec G101 - This is a test secret name, not a credential
								Secret: &corev1.SecretVolumeSource{
									SecretName:  "custom-envoy-cert",
									DefaultMode: new(int32(420)),
								},
							},
						},
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  "env_a",
							Value: "env_a_value",
						},
						{
							Name:  "env_b",
							Value: "env_b_value",
						},
					},
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "component-level",
			infra:    newTestInfra(),
			deploy:   nil,
			proxyLogging: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
				egv1a1.LogComponentDefault: egv1a1.LogLevelTrace,
				egv1a1.LogComponentFilter:  egv1a1.LogLevelInfo,
			},
			bootstrap: `test bootstrap config`,
		},
		{
			caseName: "component-level-off",
			infra:    newTestInfra(),
			deploy:   nil,
			proxyLogging: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
				egv1a1.LogComponentDefault: egv1a1.LogLevelOff,
				egv1a1.LogComponentFilter:  egv1a1.LogLevelCritical,
			},
			bootstrap: `test bootstrap config`,
		},
		{
			caseName: "disable-prometheus",
			infra:    newTestInfra(),
			telemetry: &egv1a1.ProxyTelemetry{
				Metrics: &egv1a1.ProxyMetrics{
					Prometheus: &egv1a1.ProxyPrometheusProvider{
						Disable: true,
					},
				},
			},
		},
		{
			caseName: "override-prometheus-annotations",
			infra: newTestInfraWithAnnotations(map[string]string{
				"prometheus.io/scrape": "true",
			}),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "false",
					},
				},
			},
			telemetry: &egv1a1.ProxyTelemetry{
				Metrics: &egv1a1.ProxyMetrics{
					Prometheus: &egv1a1.ProxyPrometheusProvider{
						Disable: false,
					},
				},
			},
		},
		{
			caseName:    "with-concurrency",
			infra:       newTestInfra(),
			deploy:      nil,
			concurrency: new(int32(4)),
			bootstrap:   `test bootstrap config`,
		},
		{
			caseName: "custom_with_initcontainers",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(3)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					Labels: map[string]string{
						"foo.bar": "custom-label",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
					Volumes: []corev1.Volume{
						{
							Name: "custom-libs",
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{},
							},
						},
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
					VolumeMounts: []corev1.VolumeMount{
						{
							Name:      "custom-libs",
							MountPath: "/lib/filter_foo.so",
						},
					},
				},
				InitContainers: []corev1.Container{
					{
						Name:    "install-filter-foo",
						Image:   "alpine:3.11.3",
						Command: []string{"/bin/sh", "-c"},
						Args:    []string{"echo \"Installing filter-foo\"; wget -q https://example.com/download/filter_foo_v1.0.0.tgz -O - | tar -xz --directory=/lib filter_foo.so; echo \"Done\";"},
						VolumeMounts: []corev1.VolumeMount{
							{
								Name:      "custom-libs",
								MountPath: "/lib",
							},
						},
					},
				},
			},
		},
		{
			caseName: "with-annotations",
			infra: newTestInfraWithAnnotations(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}),
			deploy: nil,
		},
		{
			caseName: "override-labels-and-annotations",
			infra: newTestInfraWithAnnotationsAndLabels(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}, map[string]string{
				"label1": "value1",
				"label2": "value2",
			}),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"anno1": "value1-override",
					},
					Labels: map[string]string{
						"label1": "value1-override",
					},
				},
			},
		},
		{
			caseName: "with-image-pull-secrets",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					ImagePullSecrets: []corev1.LocalObjectReference{
						{
							Name: "aaa",
						},
						{
							Name: "bbb",
						},
					},
				},
			},
		},
		{
			caseName: "with-node-selector",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					NodeSelector: map[string]string{
						"key1": "value1",
						"key2": "value2",
					},
				},
			},
		},
		{
			caseName: "with-topology-spread-constraints",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
						{
							MaxSkew:           1,
							TopologyKey:       "kubernetes.io/hostname",
							WhenUnsatisfiable: corev1.DoNotSchedule,
							LabelSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"app": "foo"},
							},
							MatchLabelKeys: []string{"pod-template-hash"},
						},
					},
				},
			},
		},
		{
			caseName: "with-priority-class-name",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					PriorityClassName: new("high-priority"),
				},
			},
		},
		{
			caseName:  "with-extra-args",
			infra:     newTestInfra(),
			extraArgs: []string{"--key1", "val1", "--key2", "val2"},
		},
		{
			caseName: "with-empty-memory-limits",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Container: &egv1a1.KubernetesContainerSpec{
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("400m"),
						},
					},
				},
			},
		},
		{
			caseName: "with-name",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Name: new("custom-deployment-name"),
			},
		},
		{
			// The replicas field must not be rendered when an HPA is configured, so that
			// Envoy Gateway doesn't own spec.replicas and revert the replica count
			// computed by the HPA.
			caseName: "with-hpa",
			infra:    newTestInfra(),
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Replicas: new(int32(2)),
				Strategy: apihelpers.DefaultKubernetesDeploymentStrategy(),
			},
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MinReplicas: new(int32(3)),
				MaxReplicas: new(int32(10)),
			},
		},
		{
			caseName:             "gateway-namespace-mode",
			infra:                newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			deploy:               nil,
			gatewayNamespaceMode: true,
		},
		{
			caseName:             "custom-sa",
			infra:                newTestInfraWithCustomServiceAccount(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			deploy:               nil,
			gatewayNamespaceMode: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			kube := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(tc.infra.GetProxyInfra().GetProxyConfig()))
			if tc.deploy != nil {
				kube.EnvoyDeployment = tc.deploy
			}
			if tc.hpa != nil {
				kube.EnvoyHpa = tc.hpa
			}

			replace := egv1a1.BootstrapTypeReplace
			if tc.bootstrap != "" {
				bsValue := tc.bootstrap
				tc.infra.Proxy.Config.Spec.Bootstrap = &egv1a1.ProxyBootstrap{
					Type:  &replace,
					Value: &bsValue,
				}
			}

			if tc.telemetry != nil {
				tc.infra.Proxy.Config.Spec.Telemetry = tc.telemetry
			}

			if len(tc.proxyLogging) > 0 {
				tc.infra.Proxy.Config.Spec.Logging = egv1a1.ProxyLogging{
					Level: tc.proxyLogging,
				}
			}

			if tc.concurrency != nil {
				tc.infra.Proxy.Config.Spec.Concurrency = tc.concurrency
			}

			if tc.shutdown != nil {
				tc.infra.Proxy.Config.Spec.Shutdown = tc.shutdown
			}

			if tc.shutdownManager != nil {
				cfg.EnvoyGateway.Provider.Kubernetes.ShutdownManager = tc.shutdownManager
			} else {
				cfg.EnvoyGateway.Provider.Kubernetes.ShutdownManager = nil
			}

			if len(tc.extraArgs) > 0 {
				tc.infra.Proxy.Config.Spec.ExtraArgs = tc.extraArgs
			}
			if tc.gatewayNamespaceMode {
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}
			}

			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), tc.infra)
			require.NoError(t, err)
			dp, err := r.Deployment()
			require.NoError(t, err)
			if tc.caseName == "override-labels-and-annotations" {
				svc, err := r.Service()
				require.NoError(t, err)
				require.Subset(t, dp.Spec.Template.Labels, svc.Spec.Selector,
					"Service selector must match the Pod labels after overrides")
				require.Equal(t, "value1", svc.Labels["label1"])
				require.Equal(t, "value1", tc.infra.Proxy.GetProxyMetadata().Labels["label1"])
			}

			if test.OverrideTestData() {
				deploymentYAML, err := yaml.Marshal(dp)
				require.NoError(t, err)
				// nolint: gosec
				err = os.WriteFile(fmt.Sprintf("testdata/deployments/%s.yaml", tc.caseName), deploymentYAML, 0o644)
				require.NoError(t, err)
				return
			}

			expected, err := loadDeployment(tc.caseName)
			require.NoError(t, err)

			sortEnv := func(env []corev1.EnvVar) {
				sort.Slice(env, func(i, j int) bool {
					return env[i].Name > env[j].Name
				})
			}
			sortEnv(dp.Spec.Template.Spec.Containers[0].Env)
			sortEnv(expected.Spec.Template.Spec.Containers[0].Env)

			assert.Equal(t, expected, dp)
		})
	}
}

func loadDeployment(caseName string) (*appsv1.Deployment, error) {
	deploymentYAML, err := os.ReadFile(fmt.Sprintf("testdata/deployments/%s.yaml", caseName))
	if err != nil {
		return nil, err
	}
	deployment := &appsv1.Deployment{}
	_ = yaml.Unmarshal(deploymentYAML, deployment)
	return deployment, nil
}

func TestDaemonSet(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}

	cases := []struct {
		caseName             string
		infra                *ir.Infra
		daemonset            *egv1a1.KubernetesDaemonSetSpec
		shutdown             *egv1a1.ShutdownConfig
		proxyLogging         map[egv1a1.ProxyLogComponent]egv1a1.LogLevel
		bootstrap            string
		telemetry            *egv1a1.ProxyTelemetry
		concurrency          *int32
		extraArgs            []string
		gatewayNamespaceMode bool
	}{
		{
			caseName:  "default",
			infra:     newTestInfra(),
			daemonset: nil,
		},
		{
			caseName: "custom",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Strategy: apihelpers.DefaultKubernetesDaemonSetStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					Labels: map[string]string{
						"foo.bar": "custom-label",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "patch-daemonset",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"spec\":{\"template\":{\"spec\":{\"hostNetwork\":true,\"dnsPolicy\":\"ClusterFirstWithHostNet\"}}}}"),
					},
				},
			},
		},
		{
			caseName: "shutdown-manager",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte(`{
							"spec":{
								"template":{
									"spec":{
										"containers":[{
											"name":"shutdown-manager",
											"resources":{
												"requests":{"cpu":"100m","memory":"64Mi"},
												"limits":{"cpu":"200m","memory":"96Mi"}
											},
											"securityContext":{"runAsUser":1234},
											"env":[
												{"name":"env_a","value":"env_a_value"},
												{"name":"env_b","value":"env_b_value"}
											],
											"image":"envoyproxy/gateway-dev:v1.2.3"
										}]
									}
								}
							}
						}`),
					},
				},
			},
			shutdown: &egv1a1.ShutdownConfig{
				DrainTimeout:     new(gwapiv1.Duration("30s")),
				MinDrainDuration: new(gwapiv1.Duration("15s")),
			},
		},
		{
			caseName: "extension-env",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Strategy: apihelpers.DefaultKubernetesDaemonSetStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  "env_a",
							Value: "env_a_value",
						},
						{
							Name:  "env_b",
							Value: "env_b_value",
						},
					},
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "default-env",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Strategy: apihelpers.DefaultKubernetesDaemonSetStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env:   nil,
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName: "volumes",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Strategy: apihelpers.DefaultKubernetesDaemonSetStrategy(),
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser: new(int64(1000)),
					},
					Volumes: []corev1.Volume{
						{
							Name: "certs",
							VolumeSource: corev1.VolumeSource{
								// #nosec G101 - This is a test secret name, not a credential
								Secret: &corev1.SecretVolumeSource{
									SecretName:  "custom-envoy-cert",
									DefaultMode: new(int32(420)),
								},
							},
						},
					},
				},
				Container: &egv1a1.KubernetesContainerSpec{
					Env: []corev1.EnvVar{
						{
							Name:  "env_a",
							Value: "env_a_value",
						},
						{
							Name:  "env_b",
							Value: "env_b_value",
						},
					},
					Image: new("envoyproxy/envoy:v1.2.3"),
					Resources: &corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("400m"),
							corev1.ResourceMemory: resource.MustParse("2Gi"),
						},
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("200m"),
							corev1.ResourceMemory: resource.MustParse("1Gi"),
						},
					},
					SecurityContext: &corev1.SecurityContext{
						Privileged: new(true),
					},
				},
			},
		},
		{
			caseName:  "component-level",
			infra:     newTestInfra(),
			daemonset: nil,
			proxyLogging: map[egv1a1.ProxyLogComponent]egv1a1.LogLevel{
				egv1a1.LogComponentDefault: egv1a1.LogLevelError,
				egv1a1.LogComponentFilter:  egv1a1.LogLevelInfo,
			},
			bootstrap: `test bootstrap config`,
		},
		{
			caseName: "disable-prometheus",
			infra:    newTestInfra(),
			telemetry: &egv1a1.ProxyTelemetry{
				Metrics: &egv1a1.ProxyMetrics{
					Prometheus: &egv1a1.ProxyPrometheusProvider{
						Disable: true,
					},
				},
			},
		},
		{
			caseName: "override-prometheus-annotations",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"prometheus.io/scrape": "false",
					},
				},
			},
			telemetry: &egv1a1.ProxyTelemetry{
				Metrics: &egv1a1.ProxyMetrics{
					Prometheus: &egv1a1.ProxyPrometheusProvider{
						Disable: false,
					},
				},
			},
		},
		{
			caseName:    "with-concurrency",
			infra:       newTestInfra(),
			daemonset:   nil,
			concurrency: new(int32(4)),
			bootstrap:   `test bootstrap config`,
		},
		{
			caseName: "with-annotations",
			infra: newTestInfraWithAnnotations(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}),
			daemonset: nil,
		},
		{
			caseName: "override-labels-and-annotations",
			infra: newTestInfraWithAnnotationsAndLabels(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}, map[string]string{
				"label1": "value1",
				"label2": "value2",
			}),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					Annotations: map[string]string{
						"anno1": "value1-override",
					},
					Labels: map[string]string{
						"label1": "value1-override",
					},
				},
			},
		},
		{
			caseName: "with-image-pull-secrets",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					ImagePullSecrets: []corev1.LocalObjectReference{
						{
							Name: "aaa",
						},
						{
							Name: "bbb",
						},
					},
				},
			},
		},
		{
			caseName: "with-node-selector",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					NodeSelector: map[string]string{
						"key1": "value1",
						"key2": "value2",
					},
				},
			},
		},
		{
			caseName: "with-topology-spread-constraints",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
						{
							MaxSkew:           1,
							TopologyKey:       "kubernetes.io/hostname",
							WhenUnsatisfiable: corev1.DoNotSchedule,
							LabelSelector: &metav1.LabelSelector{
								MatchLabels: map[string]string{"app": "foo"},
							},
							MatchLabelKeys: []string{"pod-template-hash"},
						},
					},
				},
			},
		},
		{
			caseName: "with-priority-class-name",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Pod: &egv1a1.KubernetesPodSpec{
					PriorityClassName: new("high-priority"),
				},
			},
		},
		{
			caseName:  "with-extra-args",
			infra:     newTestInfra(),
			extraArgs: []string{"--key1", "val1", "--key2", "val2"},
		},
		{
			caseName: "with-name",
			infra:    newTestInfra(),
			daemonset: &egv1a1.KubernetesDaemonSetSpec{
				Name: new("custom-daemonset-name"),
			},
		},
		{
			caseName:             "gateway-namespace-mode",
			infra:                newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			daemonset:            nil,
			gatewayNamespaceMode: true,
		},
		{
			caseName:             "custom-sa",
			infra:                newTestInfraWithCustomServiceAccount(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			daemonset:            nil,
			gatewayNamespaceMode: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			if tc.gatewayNamespaceMode {
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}
			}

			kube := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(tc.infra.GetProxyInfra().GetProxyConfig()))

			// fill deploument, use daemonset
			kube.EnvoyDeployment = nil
			kube.EnvoyDaemonSet = apihelpers.DefaultKubernetesDaemonSet(egv1a1.DefaultEnvoyProxyImage)

			if tc.daemonset != nil {
				kube.EnvoyDaemonSet = tc.daemonset
			}

			replace := egv1a1.BootstrapTypeReplace
			if tc.bootstrap != "" {
				bsValue := tc.bootstrap
				tc.infra.Proxy.Config.Spec.Bootstrap = &egv1a1.ProxyBootstrap{
					Type:  &replace,
					Value: &bsValue,
				}
			}

			if tc.telemetry != nil {
				tc.infra.Proxy.Config.Spec.Telemetry = tc.telemetry
			}

			if len(tc.proxyLogging) > 0 {
				tc.infra.Proxy.Config.Spec.Logging = egv1a1.ProxyLogging{
					Level: tc.proxyLogging,
				}
			}

			if tc.concurrency != nil {
				tc.infra.Proxy.Config.Spec.Concurrency = tc.concurrency
			}

			if tc.shutdown != nil {
				tc.infra.Proxy.Config.Spec.Shutdown = tc.shutdown
			}

			if len(tc.extraArgs) > 0 {
				tc.infra.Proxy.Config.Spec.ExtraArgs = tc.extraArgs
			}

			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), tc.infra)
			require.NoError(t, err)
			ds, err := r.DaemonSet()
			require.NoError(t, err)
			if tc.caseName == "override-labels-and-annotations" {
				svc, err := r.Service()
				require.NoError(t, err)
				require.Subset(t, ds.Spec.Template.Labels, svc.Spec.Selector,
					"Service selector must match the Pod labels after overrides")
				require.Equal(t, "value1", svc.Labels["label1"])
				require.Equal(t, "value1", tc.infra.Proxy.GetProxyMetadata().Labels["label1"])
			}

			sortEnv := func(env []corev1.EnvVar) {
				sort.Slice(env, func(i, j int) bool {
					return env[i].Name > env[j].Name
				})
			}

			if test.OverrideTestData() {
				deploymentYAML, err := yaml.Marshal(ds)
				require.NoError(t, err)
				// nolint: gosec
				err = os.WriteFile(fmt.Sprintf("testdata/daemonsets/%s.yaml", tc.caseName), deploymentYAML, 0o644)
				require.NoError(t, err)
				return
			}

			expected, err := loadDaemonSet(tc.caseName)
			require.NoError(t, err)

			sortEnv(ds.Spec.Template.Spec.Containers[0].Env)
			sortEnv(expected.Spec.Template.Spec.Containers[0].Env)

			assert.Equal(t, expected, ds)
		})
	}
}

func loadDaemonSet(caseName string) (*appsv1.DaemonSet, error) {
	daemonsetYAML, err := os.ReadFile(fmt.Sprintf("testdata/daemonsets/%s.yaml", caseName))
	if err != nil {
		return nil, err
	}
	daemonset := &appsv1.DaemonSet{}
	_ = yaml.Unmarshal(daemonsetYAML, daemonset)
	return daemonset, nil
}

func TestService(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}

	svcType := egv1a1.ServiceTypeClusterIP
	cases := []struct {
		caseName             string
		infra                *ir.Infra
		service              *egv1a1.KubernetesServiceSpec
		gatewayNamespaceMode bool
	}{
		{
			caseName: "default",
			infra:    newTestInfra(),
			service:  nil,
		},
		{
			caseName: "custom",
			infra:    newTestInfra(),
			service: &egv1a1.KubernetesServiceSpec{
				Labels: map[string]string{
					"key1": "value1",
				},
				Annotations: map[string]string{
					"key1": "value1",
				},
				Type: &svcType,
			},
		},
		{
			caseName: "with-annotations",
			infra: newTestInfraWithAnnotations(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}),
		},
		{
			caseName: "override-annotations",
			infra: newTestInfraWithAnnotationsAndLabels(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}, map[string]string{
				"label1": "value1",
				"label2": "value2",
			}),
			service: &egv1a1.KubernetesServiceSpec{
				Annotations: map[string]string{
					"anno1": "value1-override",
				},
			},
		},
		{
			caseName: "with-svc-labels",
			infra:    newTestInfra(),
			service: &egv1a1.KubernetesServiceSpec{
				Labels: map[string]string{
					"label1": "value1",
					"label2": "value2",
				},
			},
		},
		{
			caseName: "override-labels",
			infra: newTestInfraWithAnnotationsAndLabels(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}, map[string]string{
				"label1": "value1",
				"label2": "value2",
			}),
			service: &egv1a1.KubernetesServiceSpec{
				Labels: map[string]string{
					"label1": "value1-override",
				},
			},
		},
		{
			caseName: "clusterIP-custom-addresses",
			infra: newTestInfraWithAddresses([]string{
				"10.102.168.100",
			}),
			service: &egv1a1.KubernetesServiceSpec{
				Type: &svcType,
			},
		},
		{
			caseName: "patch-service",
			infra:    newTestInfra(),
			service: &egv1a1.KubernetesServiceSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"metadata\":{\"name\":\"foo\"}}"),
					},
				},
			},
		},
		{
			caseName: "with-name",
			infra:    newTestInfra(),
			service: &egv1a1.KubernetesServiceSpec{
				Name: new("custom-service-name"),
			},
		},
		{
			caseName: "dualstack",
			infra:    newTestInfraWithIPFamily(new(egv1a1.DualStack)),
			service:  nil,
		},
		{
			caseName: "prefer-dualstack",
			infra:    newTestInfraWithIPFamily(new(egv1a1.PreferDualStack)),
			service:  nil,
		},
		{
			caseName: "ipv4-singlestack",
			infra:    newTestInfraWithIPFamily(new(egv1a1.IPv4)),
			service:  nil,
		},
		{
			caseName: "ipv6-singlestack",
			infra:    newTestInfraWithIPFamily(new(egv1a1.IPv6)),
			service:  nil,
		},
		{
			caseName:             "gateway-namespace-mode",
			infra:                newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			service:              nil,
			gatewayNamespaceMode: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			if tc.gatewayNamespaceMode {
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}
			}

			provider := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(tc.infra.GetProxyInfra().GetProxyConfig()))
			if tc.service != nil {
				provider.EnvoyService = tc.service
			}

			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), tc.infra)
			require.NoError(t, err)
			svc, err := r.Service()
			require.NoError(t, err)

			if test.OverrideTestData() {
				data, err := yaml.Marshal(svc)
				require.NoError(t, err)
				err = os.WriteFile(fmt.Sprintf("testdata/services/%s.yaml", tc.caseName), data, 0o600)
				require.NoError(t, err)
				return
			}

			expected, err := loadService(tc.caseName)
			require.NoError(t, err)

			assert.Equal(t, expected, svc)
		})
	}
}

func loadService(caseName string) (*corev1.Service, error) {
	serviceYAML, err := os.ReadFile(fmt.Sprintf("testdata/services/%s.yaml", caseName))
	if err != nil {
		return nil, err
	}
	svc := &corev1.Service{}
	_ = yaml.Unmarshal(serviceYAML, svc)
	return svc, nil
}

func TestConfigMap(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cases := []struct {
		name                 string
		infra                *ir.Infra
		gatewayNamespaceMode bool
	}{
		{
			name:  "default",
			infra: newTestInfra(),
		},
		{
			name: "with-annotations",
			infra: newTestInfraWithAnnotations(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}),
		},
		{
			name:                 "gateway-namespace-mode",
			infra:                newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			gatewayNamespaceMode: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.gatewayNamespaceMode {
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}
			}
			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), tc.infra)
			require.NoError(t, err)
			cm, err := r.ConfigMap("")
			require.NoError(t, err)

			if test.OverrideTestData() {
				data, err := yaml.Marshal(cm)
				require.NoError(t, err)
				err = os.WriteFile(fmt.Sprintf("testdata/configmap/%s.yaml", tc.name), data, 0o600)
				require.NoError(t, err)
				return
			}

			expected, err := loadConfigmap(tc.name)
			require.NoError(t, err)
			assert.Equal(t, expected, cm)
		})
	}
}

func loadConfigmap(tc string) (*corev1.ConfigMap, error) {
	cmYAML, err := os.ReadFile(fmt.Sprintf("testdata/configmap/%s.yaml", tc))
	if err != nil {
		return nil, err
	}
	cm := &corev1.ConfigMap{}
	_ = yaml.Unmarshal(cmYAML, cm)
	return cm, nil
}

func TestServiceAccount(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cases := []struct {
		name                 string
		infra                *ir.Infra
		gatewayNamespaceMode bool
	}{
		{
			name:  "default",
			infra: newTestInfra(),
		},
		{
			name: "with-annotations",
			infra: newTestInfraWithAnnotations(map[string]string{
				"anno1": "value1",
				"anno2": "value2",
			}),
		},
		{
			name:                 "gateway-namespace-mode",
			infra:                newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			gatewayNamespaceMode: true,
		},
		{
			name:                 "custom-sa",
			infra:                newTestInfraWithCustomServiceAccount(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			gatewayNamespaceMode: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.gatewayNamespaceMode {
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}
			}
			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), tc.infra)
			require.NoError(t, err)
			sa, err := r.ServiceAccount()
			require.NoError(t, err)

			if test.OverrideTestData() {
				saYAML, err := yaml.Marshal(sa)
				require.NoError(t, err)
				err = os.WriteFile(fmt.Sprintf("testdata/serviceaccount/%s.yaml", tc.name), saYAML, 0o600)
				require.NoError(t, err)
				return
			}

			expected, err := loadServiceAccount(tc.name)
			require.NoError(t, err)

			assert.Equal(t, expected, sa)
		})
	}
}

func loadServiceAccount(tc string) (*corev1.ServiceAccount, error) {
	saYAML, err := os.ReadFile(fmt.Sprintf("testdata/serviceaccount/%s.yaml", tc))
	if err != nil {
		return nil, err
	}
	sa := &corev1.ServiceAccount{}
	_ = yaml.Unmarshal(saYAML, sa)
	return sa, nil
}

func TestPDB(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}

	cases := []struct {
		caseName             string
		infra                *ir.Infra
		pdb                  *egv1a1.KubernetesPodDisruptionBudgetSpec
		deploy               *egv1a1.KubernetesDeploymentSpec
		gatewayNamespaceMode bool
	}{
		{
			caseName: "default",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.IntOrString{Type: intstr.Int, IntVal: 1}),
			},
		},
		{
			caseName: "patch-json-pdb",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.IntOrString{Type: intstr.Int, IntVal: 1}),
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.JSONMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"metadata\":{\"name\":\"foo\"}, \"spec\": {\"selector\": {\"matchLabels\": {\"app\": \"bar\"}}}}"),
					},
				},
			},
		},
		{
			caseName: "patch-strategic-pdb",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.IntOrString{Type: intstr.Int, IntVal: 1}),
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"metadata\":{\"name\":\"foo\"}, \"spec\": {\"selector\": {\"matchLabels\": {\"app\": \"bar\"}}}}"),
					},
				},
			},
		},
		{
			caseName: "max-unavailable",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MaxUnavailable: new(intstr.IntOrString{Type: intstr.Int, IntVal: 1}),
			},
		},
		{
			caseName: "max-unavailable-percent",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MaxUnavailable: new(intstr.IntOrString{Type: intstr.String, StrVal: "20%"}),
			},
		},
		{
			caseName: "min-available-percent",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.IntOrString{Type: intstr.String, StrVal: "20%"}),
			},
		},
		{
			caseName: "patch-pdb-no-minmax",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"metadata\":{\"name\":\"foo\"}, \"spec\": {\"minAvailable\": 1, \"selector\": {\"matchLabels\": {\"app\": \"bar\"}}}}"),
					},
				},
			},
		},
		{
			caseName: "with-name",
			infra:    newTestInfra(),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.IntOrString{Type: intstr.Int, IntVal: 1}),
				Name:         new("custom-pdb-name"),
			},
		},
		{
			caseName: "gateway-namespace-mode",
			infra:    newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			pdb: &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.IntOrString{Type: intstr.Int, IntVal: 1}),
			},
			gatewayNamespaceMode: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			if tc.gatewayNamespaceMode {
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}
			}

			provider := apihelpers.GetEnvoyProxyProvider(tc.infra.GetProxyInfra().GetProxyConfig())
			provider.Kubernetes = apihelpers.DefaultEnvoyProxyKubeProvider()

			if tc.deploy != nil {
				provider.Kubernetes.EnvoyDeployment = tc.deploy
			}

			if tc.pdb != nil {
				provider.Kubernetes.EnvoyPDB = tc.pdb
			}
			apihelpers.GetEnvoyProxyKubeProvider(provider)

			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), tc.infra)
			require.NoError(t, err)

			pdb, err := r.PodDisruptionBudget()
			require.NoError(t, err)

			if test.OverrideTestData() {
				data, err := yaml.Marshal(pdb)
				require.NoError(t, err)
				err = os.WriteFile(fmt.Sprintf("testdata/pdb/%s.yaml", tc.caseName), data, 0o600)
				require.NoError(t, err)
				return
			}

			podPDBExpected, err := loadPDB(tc.caseName)
			require.NoError(t, err)
			assert.Equal(t, podPDBExpected, pdb)
		})
	}
}

func TestHorizontalPodAutoscaler(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}

	cases := []struct {
		caseName             string
		infra                *ir.Infra
		hpa                  *egv1a1.KubernetesHorizontalPodAutoscalerSpec
		deploy               *egv1a1.KubernetesDeploymentSpec
		gatewayNamespaceMode bool
	}{
		{
			caseName: "default",
			infra:    newTestInfra(),
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MaxReplicas: new(int32(1)),
			},
		},
		{
			caseName: "custom",
			infra:    newTestInfra(),
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MinReplicas: new(int32(5)),
				MaxReplicas: new(int32(10)),
				Metrics: []autoscalingv2.MetricSpec{
					{
						Resource: &autoscalingv2.ResourceMetricSource{
							Name: corev1.ResourceCPU,
							Target: autoscalingv2.MetricTarget{
								Type:               autoscalingv2.UtilizationMetricType,
								AverageUtilization: new(int32(60)),
							},
						},
						Type: autoscalingv2.ResourceMetricSourceType,
					},
					{
						Resource: &autoscalingv2.ResourceMetricSource{
							Name: corev1.ResourceMemory,
							Target: autoscalingv2.MetricTarget{
								Type:               autoscalingv2.UtilizationMetricType,
								AverageUtilization: new(int32(70)),
							},
						},
						Type: autoscalingv2.ResourceMetricSourceType,
					},
				},
			},
		},
		{
			caseName: "patch-json-hpa",
			infra:    newTestInfra(),
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MaxReplicas: new(int32(1)),
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.JSONMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"metadata\":{\"name\":\"foo\"}, \"spec\": {\"scaleTargetRef\": {\"name\": \"bar\"}}}"),
					},
				},
			},
		},
		{
			caseName: "patch-strategic-hpa",
			infra:    newTestInfra(),
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MaxReplicas: new(int32(1)),
				Patch: &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte("{\"metadata\":{\"name\":\"foo\"}, \"spec\": {\"metrics\": [{\"resource\": {\"name\": \"cpu\", \"target\": {\"averageUtilization\": 50, \"type\": \"Utilization\"}}, \"type\": \"Resource\"}]}}"),
					},
				},
			},
		},
		{
			caseName: "with-deployment-name",
			infra:    newTestInfra(),
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MinReplicas: new(int32(5)),
				MaxReplicas: new(int32(10)),
			},
			deploy: &egv1a1.KubernetesDeploymentSpec{
				Name: new("custom-deployment-name"),
			},
		},
		{
			caseName: "with-name",
			infra:    newTestInfra(),
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MaxReplicas: new(int32(1)),
				Name:        new("custom-hpa-name"),
			},
		},
		{
			caseName: "gateway-namespace-mode",
			infra:    newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"}),
			hpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MaxReplicas: new(int32(1)),
			},
			gatewayNamespaceMode: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			if tc.gatewayNamespaceMode {
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}
			}

			provider := apihelpers.GetEnvoyProxyProvider(tc.infra.GetProxyInfra().GetProxyConfig())
			provider.Kubernetes = apihelpers.DefaultEnvoyProxyKubeProvider()

			if tc.hpa != nil {
				provider.Kubernetes.EnvoyHpa = tc.hpa
			}
			if tc.deploy != nil {
				provider.Kubernetes.EnvoyDeployment = tc.deploy
			}
			apihelpers.GetEnvoyProxyKubeProvider(provider)

			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), tc.infra)
			require.NoError(t, err)
			hpa, err := r.HorizontalPodAutoscaler()
			require.NoError(t, err)

			if test.OverrideTestData() {
				data, err := yaml.Marshal(hpa)
				require.NoError(t, err)
				err = os.WriteFile(fmt.Sprintf("testdata/hpa/%s.yaml", tc.caseName), data, 0o600)
				require.NoError(t, err)
				return
			}

			want, err := loadHPA(tc.caseName)
			require.NoError(t, err)
			assert.Equal(t, want, hpa)
		})
	}
}

func loadHPA(caseName string) (*autoscalingv2.HorizontalPodAutoscaler, error) {
	hpaYAML, err := os.ReadFile(fmt.Sprintf("testdata/hpa/%s.yaml", caseName))
	if err != nil {
		return nil, err
	}

	hpa := &autoscalingv2.HorizontalPodAutoscaler{}
	_ = yaml.Unmarshal(hpaYAML, hpa)
	return hpa, nil
}

func loadPDB(caseName string) (*policyv1.PodDisruptionBudget, error) {
	pdbYAML, err := os.ReadFile(fmt.Sprintf("testdata/pdb/%s.yaml", caseName))
	if err != nil {
		return nil, err
	}

	pdb := &policyv1.PodDisruptionBudget{}
	_ = yaml.Unmarshal(pdbYAML, pdb)
	return pdb, nil
}

func TestOwningGatewayLabelsAbsent(t *testing.T) {
	cases := []struct {
		caseName string
		labels   map[string]string
		expect   bool
	}{
		{
			caseName: "OwningGatewayClassLabel exist, but lack OwningGatewayNameLabel or OwningGatewayNamespaceLabel",
			labels: map[string]string{
				"gateway.envoyproxy.io/owning-gatewayclass": "eg-class",
			},
			expect: false,
		},
		{
			caseName: "OwningGatewayNameLabel and OwningGatewayNamespaceLabel exist, but lack OwningGatewayClassLabel",
			labels: map[string]string{
				"gateway.envoyproxy.io/owning-gateway-name":      "eg",
				"gateway.envoyproxy.io/owning-gateway-namespace": "default",
			},
			expect: false,
		},
		{
			caseName: "OwningGatewayNameLabel exist, but lack OwningGatewayClassLabel and OwningGatewayNamespaceLabel",
			labels: map[string]string{
				"gateway.envoyproxy.io/owning-gateway-name": "eg",
			},
			expect: true,
		},
		{
			caseName: "OwningGatewayNamespaceLabel exist, but lack OwningGatewayClassLabel and OwningGatewayNameLabel",
			labels: map[string]string{
				"gateway.envoyproxy.io/owning-gateway-namespace": "default",
			},
			expect: true,
		},
		{
			caseName: "lack all labels",
			labels:   map[string]string{},
			expect:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.caseName, func(t *testing.T) {
			actual := OwningGatewayLabelsAbsent(tc.labels)
			require.Equal(t, tc.expect, actual)
		})
	}
}

func TestIPFamilyPresentInSpec(t *testing.T) {
	cases := []struct {
		name             string
		requestedFamily  *egv1a1.IPFamily
		expectedFamilies []corev1.IPFamily
		expectedPolicy   *corev1.IPFamilyPolicy
	}{
		{
			"no family specified",
			nil,
			nil,
			nil,
		},
		{
			"ipv4 specified",
			new(egv1a1.IPv4),
			nil,
			nil,
		},
		{
			"ipv6 specified",
			new(egv1a1.IPv6),
			[]corev1.IPFamily{corev1.IPv6Protocol},
			new(corev1.IPFamilyPolicySingleStack),
		},
		{
			"dual stack",
			new(egv1a1.DualStack),
			[]corev1.IPFamily{corev1.IPv4Protocol, corev1.IPv6Protocol},
			new(corev1.IPFamilyPolicyRequireDualStack),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := ResourceRender{infra: newTestInfraWithIPFamily(tc.requestedFamily).Proxy}
			svc, err := r.Service()
			require.NoError(t, err, "service render func")

			assert.ElementsMatch(t, tc.expectedFamilies, svc.Spec.IPFamilies, "families slice")
			assert.Equal(t, tc.expectedPolicy, svc.Spec.IPFamilyPolicy, "policy")
		})
	}
}

func TestGatewayNamespaceModeMultipleResources(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	// Configure gateway namespace mode
	cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeKubernetes,
		Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
			EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
				Deploy: &egv1a1.KubernetesDeployMode{
					Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
				},
			},
		},
	}

	// Create test infra with multiple namespaces
	infra1 := newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "namespace-1", Name: "gateway-1"})
	// Add HPA config to first infra
	if infra1.Proxy.Config == nil {
		infra1.Proxy.Config = &egv1a1.EnvoyProxy{Spec: egv1a1.EnvoyProxySpec{}}
	}
	if infra1.Proxy.Config.Spec.Provider == nil {
		infra1.Proxy.Config.Spec.Provider = &egv1a1.EnvoyProxyProvider{}
	}
	infra1.Proxy.Config.Spec.Provider.Type = egv1a1.EnvoyProxyProviderTypeKubernetes
	if infra1.Proxy.Config.Spec.Provider.Kubernetes == nil {
		infra1.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{}
	}
	infra1.Proxy.Config.Spec.Provider.Kubernetes.EnvoyHpa = &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
		MinReplicas: new(int32(1)),
		MaxReplicas: new(int32(3)),
	}

	infra2 := newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "namespace-2", Name: "gateway-2"})
	// Add HPA config to second infra
	if infra2.Proxy.Config == nil {
		infra2.Proxy.Config = &egv1a1.EnvoyProxy{Spec: egv1a1.EnvoyProxySpec{}}
	}
	if infra2.Proxy.Config.Spec.Provider == nil {
		infra2.Proxy.Config.Spec.Provider = &egv1a1.EnvoyProxyProvider{}
	}
	infra2.Proxy.Config.Spec.Provider.Type = egv1a1.EnvoyProxyProviderTypeKubernetes
	if infra2.Proxy.Config.Spec.Provider.Kubernetes == nil {
		infra2.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{}
	}
	infra2.Proxy.Config.Spec.Provider.Kubernetes.EnvoyHpa = &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
		MinReplicas: new(int32(1)),
		MaxReplicas: new(int32(3)),
	}

	infraList := []*ir.Infra{infra1, infra2}

	deployments := make([]*appsv1.Deployment, 0, len(infraList))
	services := make([]*corev1.Service, 0, len(infraList))
	serviceAccounts := make([]*corev1.ServiceAccount, 0, len(infraList))
	hpas := make([]*autoscalingv2.HorizontalPodAutoscaler, 0, len(infraList))

	for _, infra := range infraList {
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
		require.NoError(t, err)

		dp, err := r.Deployment()
		require.NoError(t, err)
		deployments = append(deployments, dp)

		svc, err := r.Service()
		require.NoError(t, err)
		services = append(services, svc)

		sa, err := r.ServiceAccount()
		require.NoError(t, err)
		serviceAccounts = append(serviceAccounts, sa)

		hpa, err := r.HorizontalPodAutoscaler()
		require.NoError(t, err)
		hpas = append(hpas, hpa)

	}

	// Verify correct number of resources
	require.Len(t, deployments, len(infraList))
	require.Len(t, services, len(infraList))
	require.Len(t, serviceAccounts, len(infraList))
	require.Len(t, hpas, len(infraList))

	if test.OverrideTestData() {
		deploymentInterfaces := make([]any, len(deployments))
		for i, dp := range deployments {
			deploymentInterfaces[i] = dp
		}

		err := writeTestDataToFile("testdata/gateway-namespace-mode/deployment.yaml", deploymentInterfaces)
		require.NoError(t, err)

		serviceInterfaces := make([]any, len(services))
		for i, svc := range services {
			serviceInterfaces[i] = svc
		}
		err = writeTestDataToFile("testdata/gateway-namespace-mode/service.yaml", serviceInterfaces)
		require.NoError(t, err)

		saInterfaces := make([]any, len(serviceAccounts))
		for i, sa := range serviceAccounts {
			saInterfaces[i] = sa
		}
		err = writeTestDataToFile("testdata/gateway-namespace-mode/serviceaccount.yaml", saInterfaces)
		require.NoError(t, err)

		hpaInterfaces := make([]any, len(hpas))
		for i, hpa := range hpas {
			hpaInterfaces[i] = hpa
		}
		err = writeTestDataToFile("testdata/gateway-namespace-mode/hpa.yaml", hpaInterfaces)
		require.NoError(t, err)

		return
	}

	for i, infra := range infraList {
		expectedNamespace := infra.GetProxyInfra().Namespace
		expectedName := infra.GetProxyInfra().Name

		require.Equal(t, expectedNamespace, deployments[i].Namespace)
		require.Equal(t, expectedName, deployments[i].Name)

		require.Equal(t, expectedNamespace, services[i].Namespace)
		require.Equal(t, expectedName, services[i].Name)

		require.Equal(t, expectedNamespace, serviceAccounts[i].Namespace)
		require.Equal(t, expectedName, serviceAccounts[i].Name)

		if i < len(hpas) {
			require.Equal(t, expectedNamespace, hpas[i].Namespace)
			require.Equal(t, expectedName, hpas[i].Name)
			require.Equal(t, expectedName, hpas[i].Spec.ScaleTargetRef.Name)
		}
	}
}

// TestEnvoyProxyPatchDisabled verifies that when EnvoyGateway disables
// EnvoyProxy resource patches, the Kubernetes resource `patch` fields
// configured on EnvoyProxy's Kubernetes provider settings are ignored when
// rendering Deployment, DaemonSet, Service, HorizontalPodAutoscaler, and
// PodDisruptionBudget resources, rather than being merged onto the rendered
// object.
func TestEnvoyProxyPatchDisabled(t *testing.T) {
	newRender := func(t *testing.T, disablePatch bool, configure func(kube *egv1a1.EnvoyProxyKubernetesProvider)) *ResourceRender {
		t.Helper()
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)
		if disablePatch {
			cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Disabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}
		}

		infra := newTestInfra()
		provider := apihelpers.GetEnvoyProxyProvider(infra.GetProxyInfra().GetProxyConfig())
		provider.Kubernetes = apihelpers.DefaultEnvoyProxyKubeProvider()
		configure(provider.Kubernetes)

		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
		require.NoError(t, err)
		return r
	}

	t.Run("deployment", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{"spec":{"template":{"spec":{"hostNetwork":true,"dnsPolicy":"ClusterFirstWithHostNet"}}}}`),
			},
		}
		configure := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			kube.EnvoyDeployment.Patch = patch
		}

		unpatched, err := newRender(t, true, func(*egv1a1.EnvoyProxyKubernetesProvider) {}).Deployment()
		require.NoError(t, err)

		enabled, err := newRender(t, false, configure).Deployment()
		require.NoError(t, err)
		assert.True(t, enabled.Spec.Template.Spec.HostNetwork)

		disabled, err := newRender(t, true, configure).Deployment()
		require.NoError(t, err)
		assert.False(t, disabled.Spec.Template.Spec.HostNetwork)
		assert.Equal(t, unpatched, disabled)
	})

	t.Run("daemonset", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{"spec":{"template":{"spec":{"hostNetwork":true,"dnsPolicy":"ClusterFirstWithHostNet"}}}}`),
			},
		}
		configure := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			kube.EnvoyDaemonSet = &egv1a1.KubernetesDaemonSetSpec{Patch: patch}
		}
		baseline := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			kube.EnvoyDaemonSet = &egv1a1.KubernetesDaemonSetSpec{}
		}

		unpatched, err := newRender(t, true, baseline).DaemonSet()
		require.NoError(t, err)

		enabled, err := newRender(t, false, configure).DaemonSet()
		require.NoError(t, err)
		assert.True(t, enabled.Spec.Template.Spec.HostNetwork)

		disabled, err := newRender(t, true, configure).DaemonSet()
		require.NoError(t, err)
		assert.False(t, disabled.Spec.Template.Spec.HostNetwork)
		assert.Equal(t, unpatched, disabled)
	})

	t.Run("service", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{"metadata":{"annotations":{"tenant-injected":"true"}}}`),
			},
		}
		configure := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			kube.EnvoyService.Patch = patch
		}

		unpatched, err := newRender(t, true, func(*egv1a1.EnvoyProxyKubernetesProvider) {}).Service()
		require.NoError(t, err)

		enabled, err := newRender(t, false, configure).Service()
		require.NoError(t, err)
		assert.Equal(t, "true", enabled.Annotations["tenant-injected"])

		disabled, err := newRender(t, true, configure).Service()
		require.NoError(t, err)
		assert.NotContains(t, disabled.Annotations, "tenant-injected")
		assert.Equal(t, unpatched, disabled)
	})

	t.Run("horizontalpodautoscaler", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{"spec":{"minReplicas":9}}`),
			},
		}
		hpaBase := func() *egv1a1.KubernetesHorizontalPodAutoscalerSpec {
			return &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MinReplicas: new(int32(1)),
				MaxReplicas: new(int32(10)),
			}
		}
		configure := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			hpa := hpaBase()
			hpa.Patch = patch
			kube.EnvoyHpa = hpa
		}
		baseline := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			kube.EnvoyHpa = hpaBase()
		}

		unpatched, err := newRender(t, true, baseline).HorizontalPodAutoscaler()
		require.NoError(t, err)

		enabled, err := newRender(t, false, configure).HorizontalPodAutoscaler()
		require.NoError(t, err)
		require.NotNil(t, enabled.Spec.MinReplicas)
		assert.EqualValues(t, 9, *enabled.Spec.MinReplicas)

		disabled, err := newRender(t, true, configure).HorizontalPodAutoscaler()
		require.NoError(t, err)
		require.NotNil(t, disabled.Spec.MinReplicas)
		assert.EqualValues(t, 1, *disabled.Spec.MinReplicas)
		assert.Equal(t, unpatched, disabled)
	})

	t.Run("poddisruptionbudget", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{"metadata":{"annotations":{"tenant-injected":"true"}}}`),
			},
		}
		pdbBase := func() *egv1a1.KubernetesPodDisruptionBudgetSpec {
			return &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.IntOrString{Type: intstr.Int, IntVal: 1}),
			}
		}
		configure := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			pdb := pdbBase()
			pdb.Patch = patch
			kube.EnvoyPDB = pdb
		}
		baseline := func(kube *egv1a1.EnvoyProxyKubernetesProvider) {
			kube.EnvoyPDB = pdbBase()
		}

		unpatched, err := newRender(t, true, baseline).PodDisruptionBudget()
		require.NoError(t, err)

		enabled, err := newRender(t, false, configure).PodDisruptionBudget()
		require.NoError(t, err)
		assert.Equal(t, "true", enabled.Annotations["tenant-injected"])

		disabled, err := newRender(t, true, configure).PodDisruptionBudget()
		require.NoError(t, err)
		assert.NotContains(t, disabled.Annotations, "tenant-injected")
		assert.Equal(t, unpatched, disabled)
	})
}

func writeTestDataToFile(filename string, resources []any) error {
	var combinedYAML []byte
	for i, res := range resources {
		resourceYAML, err := yaml.Marshal(res)
		if err != nil {
			return err
		}
		if i > 0 {
			combinedYAML = append(combinedYAML, []byte("---\n")...)
		}
		combinedYAML = append(combinedYAML, resourceYAML...)
	}

	return os.WriteFile(filename, combinedYAML, 0o600)
}

// TestSanitizeControllerServiceAccount verifies that a tenant cannot cause the controller's
// own service account to be used in a gateway Deployment or DaemonSet.
func TestSanitizeControllerServiceAccount(t *testing.T) {
	const controllerSA = "envoy-gateway"

	newInfraWithSA := func(saName string) *ir.Infra {
		i := newTestInfra()
		i.Proxy.Config = new(egv1a1.EnvoyProxy)
		i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
		i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
			EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{
				Name: &saName,
			},
		}
		return i
	}

	newInfraWithSAPatch := func(saName string) *ir.Infra {
		i := newTestInfra()
		i.Proxy.Config = new(egv1a1.EnvoyProxy)
		i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
		patch := []byte(`{"spec":{"template":{"spec":{"serviceAccountName":"` + saName + `"}}}}`)
		i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
			EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type:  (*egv1a1.MergeType)(func() *string { s := string(egv1a1.StrategicMerge); return &s }()),
					Value: apiextensionsv1.JSON{Raw: patch},
				},
			},
			EnvoyDaemonSet: &egv1a1.KubernetesDaemonSetSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type:  (*egv1a1.MergeType)(func() *string { s := string(egv1a1.StrategicMerge); return &s }()),
					Value: apiextensionsv1.JSON{Raw: patch},
				},
			},
		}
		return i
	}

	newCfgWithSA := func(saName string, gwNamespaceMode bool) *config.Server {
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)
		cfg.ControllerServiceAccountName = saName
		cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}
		if gwNamespaceMode {
			cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
				Type: egv1a1.ProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
					EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
						Deploy: &egv1a1.KubernetesDeployMode{
							Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
						},
					},
				},
			}
		}
		return cfg
	}

	t.Run("deployment/explicit-sa-sanitized", func(t *testing.T) {
		cfg := newCfgWithSA(controllerSA, false)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithSA(controllerSA))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "controller SA must be rejected")
		assert.Contains(t, err.Error(), controllerSA)
	})

	t.Run("deployment/patch-sa-sanitized", func(t *testing.T) {
		cfg := newCfgWithSA(controllerSA, false)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithSAPatch(controllerSA))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "controller SA set via patch must be rejected")
		assert.Contains(t, err.Error(), controllerSA)
	})

	t.Run("deployment/non-controller-sa-allowed", func(t *testing.T) {
		cfg := newCfgWithSA(controllerSA, false)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithSA("other-sa"))
		require.NoError(t, err)
		deploy, err := r.Deployment()
		require.NoError(t, err)
		assert.Equal(t, "other-sa", deploy.Spec.Template.Spec.ServiceAccountName,
			"non-controller SA must pass through unchanged")
	})

	t.Run("deployment/gateway-namespace-mode-not-sanitized", func(t *testing.T) {
		cfg := newCfgWithSA(controllerSA, true)
		infra := newInfraWithSA(controllerSA)
		infra.Proxy.Namespace = "tenant-ns"
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
		require.NoError(t, err)
		deploy, err := r.Deployment()
		require.NoError(t, err)
		assert.Equal(t, controllerSA, deploy.Spec.Template.Spec.ServiceAccountName,
			"in GatewayNamespaceMode the SA is not restricted since deployment lands in tenant namespace")
	})

	t.Run("daemonset/explicit-sa-sanitized", func(t *testing.T) {
		cfg := newCfgWithSA(controllerSA, false)
		i := newTestInfra()
		i.Proxy.Config = new(egv1a1.EnvoyProxy)
		i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
		saName := controllerSA
		i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
			EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{Name: &saName},
			EnvoyDaemonSet:      apihelpers.DefaultKubernetesDaemonSet(""),
		}
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), i)
		require.NoError(t, err)
		_, err = r.DaemonSet()
		require.Error(t, err, "controller SA must be rejected in daemonset")
		assert.Contains(t, err.Error(), controllerSA)
	})
}

// TestCheckResourceName verifies that a tenant cannot overwrite EG-owned resources by setting
// a deployment/daemonset/service name that collides with the controller's own resource names.
func TestCheckResourceName(t *testing.T) {
	const controllerName = "envoy-gateway"

	newCfgWithName := func(name string, gwNamespaceMode bool) *config.Server {
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)
		cfg.ControllerName = name
		cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}
		if gwNamespaceMode {
			cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
				Type: egv1a1.ProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
					EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
						Deploy: &egv1a1.KubernetesDeployMode{
							Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
						},
					},
				},
			}
		}
		return cfg
	}

	newInfraWithDeploymentName := func(name string) *ir.Infra {
		i := newTestInfra()
		i.Proxy.Config = new(egv1a1.EnvoyProxy)
		i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
		i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
			EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
				Name: &name,
			},
		}
		return i
	}

	newInfraWithDeploymentNamePatch := func(name string) *ir.Infra {
		i := newTestInfra()
		i.Proxy.Config = new(egv1a1.EnvoyProxy)
		i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
		patch := []byte(`{"metadata":{"name":"` + name + `"}}`)
		i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
			EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type:  (*egv1a1.MergeType)(func() *string { s := string(egv1a1.StrategicMerge); return &s }()),
					Value: apiextensionsv1.JSON{Raw: patch},
				},
			},
		}
		return i
	}

	newInfraWithServiceName := func(name string) *ir.Infra {
		i := newTestInfra()
		i.Proxy.Config = new(egv1a1.EnvoyProxy)
		i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
		i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
			EnvoyService: &egv1a1.KubernetesServiceSpec{
				Name: &name,
			},
		}
		return i
	}

	t.Run("deployment/explicit-name-collision", func(t *testing.T) {
		cfg := newCfgWithName(controllerName, false)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithDeploymentName(controllerName))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "controller deployment name must be rejected")
		assert.Contains(t, err.Error(), controllerName)
	})

	t.Run("deployment/patch-name-collision", func(t *testing.T) {
		cfg := newCfgWithName(controllerName, false)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithDeploymentNamePatch(controllerName))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "controller deployment name set via patch must be rejected")
		assert.Contains(t, err.Error(), controllerName)
	})

	t.Run("deployment/config-suffix-collision", func(t *testing.T) {
		cfg := newCfgWithName(controllerName, false)
		configName := controllerName + "-config"
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithDeploymentName(configName))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "envoy-gateway-config name must be rejected")
		assert.Contains(t, err.Error(), configName)
	})

	t.Run("deployment/non-controller-name-allowed", func(t *testing.T) {
		cfg := newCfgWithName(controllerName, false)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithDeploymentName("my-gateway"))
		require.NoError(t, err)
		deploy, err := r.Deployment()
		require.NoError(t, err)
		assert.Equal(t, "my-gateway", deploy.Name)
	})

	t.Run("deployment/gateway-namespace-mode-not-restricted", func(t *testing.T) {
		cfg := newCfgWithName(controllerName, true)
		infra := newInfraWithDeploymentName(controllerName)
		infra.Proxy.Namespace = "tenant-ns"
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
		require.NoError(t, err)
		deploy, err := r.Deployment()
		require.NoError(t, err)
		assert.Equal(t, controllerName, deploy.Name,
			"in GatewayNamespaceMode the name is not restricted since deployment lands in tenant namespace")
	})

	t.Run("service/explicit-name-collision", func(t *testing.T) {
		cfg := newCfgWithName(controllerName, false)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithServiceName(controllerName))
		require.NoError(t, err)
		_, err = r.Service()
		require.Error(t, err, "controller service name must be rejected")
		assert.Contains(t, err.Error(), controllerName)
	})
}

// TestCheckPodSpecVolumes verifies that a tenant cannot mount the controller's own Secret
// into a gateway pod to exfiltrate the xDS TLS private key.
func TestCheckPodSpecVolumes(t *testing.T) {
	const controllerName = "envoy-gateway"

	newCfgWithName := func(gwNamespaceMode bool) *config.Server {
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)
		cfg.ControllerName = controllerName
		cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}
		if gwNamespaceMode {
			cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
				Type: egv1a1.ProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
					EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
						Deploy: &egv1a1.KubernetesDeployMode{
							Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
						},
					},
				},
			}
		}
		return cfg
	}

	newInfraWithVolumePatch := func(patch []byte) *ir.Infra {
		i := newTestInfra()
		i.Proxy.Config = new(egv1a1.EnvoyProxy)
		i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
		i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
			EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
				Patch: &egv1a1.KubernetesPatchSpec{
					Type:  (*egv1a1.MergeType)(func() *string { s := string(egv1a1.StrategicMerge); return &s }()),
					Value: apiextensionsv1.JSON{Raw: patch},
				},
			},
		}
		return i
	}

	t.Run("deployment/secret-volume-blocked", func(t *testing.T) {
		cfg := newCfgWithName(false)
		patch := []byte(`{"spec":{"template":{"spec":{"volumes":[{"name":"stolen","secret":{"secretName":"envoy-gateway"}}]}}}}`)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithVolumePatch(patch))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "mounting controller secret must be rejected")
		assert.Contains(t, err.Error(), controllerName)
	})

	t.Run("deployment/projected-secret-volume-blocked", func(t *testing.T) {
		cfg := newCfgWithName(false)
		patch := []byte(`{"spec":{"template":{"spec":{"volumes":[{"name":"stolen","projected":{"sources":[{"secret":{"name":"envoy-gateway"}}]}}]}}}}`)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithVolumePatch(patch))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "mounting controller secret via projected volume must be rejected")
		assert.Contains(t, err.Error(), controllerName)
	})

	t.Run("deployment/other-secret-allowed", func(t *testing.T) {
		cfg := newCfgWithName(false)
		patch := []byte(`{"spec":{"template":{"spec":{"volumes":[{"name":"my-secret","secret":{"secretName":"my-own-secret"}}]}}}}`)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithVolumePatch(patch))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.NoError(t, err, "mounting a non-controller secret must be allowed")
	})

	t.Run("deployment/gateway-namespace-mode-not-restricted", func(t *testing.T) {
		cfg := newCfgWithName(true)
		patch := []byte(`{"spec":{"template":{"spec":{"volumes":[{"name":"stolen","secret":{"secretName":"envoy-gateway"}}]}}}}`)
		i := newInfraWithVolumePatch(patch)
		i.Proxy.Namespace = "tenant-ns"
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), i)
		require.NoError(t, err)
		_, err = r.Deployment()
		require.NoError(t, err, "in GatewayNamespaceMode secret volume is not restricted")
	})

	t.Run("deployment/secret-env-var-blocked", func(t *testing.T) {
		cfg := newCfgWithName(false)
		patch := []byte(`{"spec":{"template":{"spec":{"containers":[{"name":"envoy","env":[{"name":"STOLEN","valueFrom":{"secretKeyRef":{"name":"envoy-gateway","key":"tls.key"}}}]}]}}}}`)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithVolumePatch(patch))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "referencing controller secret via env secretKeyRef must be rejected")
		assert.Contains(t, err.Error(), controllerName)
	})

	t.Run("deployment/configmap-volume-blocked", func(t *testing.T) {
		cfg := newCfgWithName(false)
		patch := []byte(`{"spec":{"template":{"spec":{"volumes":[{"name":"stolen","configMap":{"name":"envoy-gateway-config"}}]}}}}`)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithVolumePatch(patch))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "mounting controller configmap as volume must be rejected")
		assert.Contains(t, err.Error(), controllerName+"-config")
	})

	t.Run("deployment/configmap-env-var-blocked", func(t *testing.T) {
		cfg := newCfgWithName(false)
		patch := []byte(`{"spec":{"template":{"spec":{"containers":[{"name":"envoy","env":[{"name":"EG_CONFIG","valueFrom":{"configMapKeyRef":{"name":"envoy-gateway-config","key":"envoy-gateway.yaml"}}}]}]}}}}`)
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newInfraWithVolumePatch(patch))
		require.NoError(t, err)
		_, err = r.Deployment()
		require.Error(t, err, "referencing controller configmap via env configMapKeyRef must be rejected")
		assert.Contains(t, err.Error(), controllerName+"-config")
	})
}

// TestNearMissNames verifies that names that are similar to but not equal to reserved names
// are all allowed through — e.g. "envoy-gateway-foo" is not "envoy-gateway".
func TestNearMissNames(t *testing.T) {
	const (
		controllerName = "envoy-gateway"
		controllerSA   = "envoy-gateway"
		nearMissName   = "envoy-gateway-foo"
	)

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.ControllerName = controllerName
	cfg.ControllerServiceAccountName = controllerSA

	patch := []byte(`{
		"spec": {"template": {"spec": {
			"volumes": [
				{"name": "secret-vol",    "secret":    {"secretName": "envoy-gateway-bar"}},
				{"name": "cm-vol",        "configMap": {"name": "envoy-gateway-bar"}},
				{"name": "proj-vol",      "projected": {"sources": [
					{"secret":    {"name": "envoy-gateway-bar"}},
					{"configMap": {"name": "envoy-gateway-bar"}}
				]}}
			],
			"containers": [{"name": "envoy", "env": [
				{"name": "FROM_SECRET",    "valueFrom": {"secretKeyRef":   {"name": "envoy-gateway-bar", "key": "k"}}},
				{"name": "FROM_CONFIGMAP", "valueFrom": {"configMapKeyRef": {"name": "envoy-gateway-bar", "key": "k"}}}
			]}]
		}}}
	}`)

	i := newTestInfra()
	i.Proxy.Config = new(egv1a1.EnvoyProxy)
	i.Proxy.Config.Spec.Provider = apihelpers.DefaultEnvoyProxyProvider()
	saName := nearMissName
	deployName := nearMissName
	svcName := nearMissName
	i.Proxy.Config.Spec.Provider.Kubernetes = &egv1a1.EnvoyProxyKubernetesProvider{
		EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{Name: &saName},
		EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
			Name: &deployName,
			Patch: &egv1a1.KubernetesPatchSpec{
				Type:  (*egv1a1.MergeType)(func() *string { s := string(egv1a1.StrategicMerge); return &s }()),
				Value: apiextensionsv1.JSON{Raw: patch},
			},
		},
		EnvoyService: &egv1a1.KubernetesServiceSpec{Name: &svcName},
	}

	r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), i)
	require.NoError(t, err)

	deploy, err := r.Deployment()
	require.NoError(t, err, "near-miss names must all be allowed")
	assert.Equal(t, nearMissName, deploy.Name)
	assert.Equal(t, nearMissName, deploy.Spec.Template.Spec.ServiceAccountName)

	svc, err := r.Service()
	require.NoError(t, err, "near-miss service name must be allowed")
	assert.Equal(t, nearMissName, svc.Name)
}

// TestGatewayNameLabelPropagation verifies the gateway-name label is on
// resources in default mode, omitted for merged gateways, and never on the
// (immutable) default-mode selector.
func TestGatewayNameLabelPropagation(t *testing.T) {
	newRender := func(gatewayNamespaceMode bool, metaLabels map[string]string) *ResourceRender {
		i := ir.NewInfra()
		i.Proxy.Name = "default/eg"
		i.Proxy.GetProxyMetadata().Labels = metaLabels
		return &ResourceRender{
			infra:                i.GetProxyInfra(),
			GatewayNamespaceMode: gatewayNamespaceMode,
		}
	}

	t.Run("default mode, single gateway: label on resources, not on selector", func(t *testing.T) {
		r := newRender(false, map[string]string{
			gatewayapi.OwningGatewayNameLabel:      "eg",
			gatewayapi.OwningGatewayNamespaceLabel: "default",
		})

		objLabels := r.objectLabels(r.infra.GetProxyMetadata().Labels)
		require.Equal(t, "eg", objLabels[gatewayapi.GatewayNameLabel],
			"generated resources must carry the standard gateway-name label")

		selector := r.stableSelector().MatchLabels
		require.NotContains(t, selector, gatewayapi.GatewayNameLabel,
			"gateway-name must NOT be part of the immutable selector in default mode")
	})

	t.Run("merged gateways: label omitted", func(t *testing.T) {
		r := newRender(false, map[string]string{
			gatewayapi.OwningGatewayClassLabel: "eg-class",
		})

		objLabels := r.objectLabels(r.infra.GetProxyMetadata().Labels)
		require.NotContains(t, objLabels, gatewayapi.GatewayNameLabel,
			"merged fleets belong to the GatewayClass; the per-Gateway label must be omitted")
	})

	t.Run("gateway namespace mode: unchanged (label on resources and selector)", func(t *testing.T) {
		r := newRender(true, map[string]string{
			gatewayapi.OwningGatewayNameLabel:      "eg",
			gatewayapi.OwningGatewayNamespaceLabel: "default",
		})

		objLabels := r.objectLabels(r.infra.GetProxyMetadata().Labels)
		require.Contains(t, objLabels, gatewayapi.GatewayNameLabel)

		selector := r.stableSelector().MatchLabels
		require.Contains(t, selector, gatewayapi.GatewayNameLabel,
			"gateway namespace mode keeps its existing selector behavior")
	})
}

func TestAutoscalingAndDisruptionBudgetGatewayNameLabel(t *testing.T) {
	for _, mode := range []string{"default", "merged", "gateway-namespace"} {
		t.Run(mode, func(t *testing.T) {
			cfg, err := config.New(os.Stdout, os.Stderr)
			require.NoError(t, err)
			infra := newTestInfra()
			if mode == "merged" {
				infra.Proxy.GetProxyMetadata().Labels = gatewayapi.GatewayClassOwnerLabel("eg-class")
			}
			provider := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(infra.GetProxyInfra().GetProxyConfig()))
			provider.EnvoyPDB = &egv1a1.KubernetesPodDisruptionBudgetSpec{
				MinAvailable: new(intstr.FromInt32(1)),
			}
			provider.EnvoyHpa = &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
				MaxReplicas: new(int32(2)),
			}
			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
			require.NoError(t, err)
			r.GatewayNamespaceMode = mode == "gateway-namespace"
			selector := r.stableSelector()

			pdb, err := r.PodDisruptionBudget()
			require.NoError(t, err)
			hpa, err := r.HorizontalPodAutoscaler()
			require.NoError(t, err)
			require.Equal(t, selector, pdb.Spec.Selector)
			require.Equal(t, selector, r.stableSelector())
			require.Equal(t, r.Name(), hpa.Spec.ScaleTargetRef.Name)
			for _, labels := range []map[string]string{pdb.Labels, hpa.Labels} {
				if mode == "merged" {
					require.NotContains(t, labels, gatewayapi.GatewayNameLabel)
				} else {
					want := infra.Proxy.GetProxyMetadata().Labels[gatewayapi.OwningGatewayNameLabel]
					if mode == "gateway-namespace" {
						want = r.Name()
					}
					require.Equal(t, want, labels[gatewayapi.GatewayNameLabel])
				}
			}
		})
	}
}

// TestServiceSelectorGatewayName guards against gateway-name leaking into the
// Service selector, which is built independently of stableSelector.
func TestServiceSelectorGatewayName(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	t.Run("default mode: gateway-name on metadata, not on selector", func(t *testing.T) {
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), newTestInfra())
		require.NoError(t, err)
		svc, err := r.Service()
		require.NoError(t, err)

		require.Contains(t, svc.Labels, gatewayapi.GatewayNameLabel,
			"Service metadata must carry the standard gateway-name label")
		require.NotContains(t, svc.Spec.Selector, gatewayapi.GatewayNameLabel,
			"gateway-name must NOT leak into the Service selector in default mode")
	})

	t.Run("gateway namespace mode: gateway-name on selector", func(t *testing.T) {
		cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
			Type: egv1a1.ProviderTypeKubernetes,
			Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
				Deploy: &egv1a1.KubernetesDeployMode{
					Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
				},
			},
		}
		infra := newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns1", Name: "gateway-1"})
		r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
		require.NoError(t, err)
		svc, err := r.Service()
		require.NoError(t, err)

		require.Contains(t, svc.Spec.Selector, gatewayapi.GatewayNameLabel,
			"gateway namespace mode keeps gateway-name in the Service selector")
	})
}

func TestShutdownManagerNativeSidecar(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	const shutdownImage = "privaterepo/envoyproxy/gateway-dev:v1.2.3"
	cfg.EnvoyGateway.Provider.Kubernetes.ShutdownManager = &egv1a1.ShutdownManager{
		Image: new(shutdownImage),
	}

	userInit := []corev1.Container{{
		Name:  "install-filter-foo",
		Image: "alpine:3.11.3",
	}}

	cases := []struct {
		name    string
		version string
		native  bool
	}{
		{name: "v1.33.0", version: "v1.33.0", native: true},
		{name: "v1.35.9+k3s1", version: "v1.35.9+k3s1", native: true},
		{name: "v1.33.0-rc.1+k3s1", version: "v1.33.0-rc.1+k3s1", native: true},
		{name: "v1.32.8", version: "v1.32.8", native: false},
		{name: "v1.32.x", version: "v1.32.x", native: false},
		{name: "unavailable", version: "", native: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, kind := range []string{"Deployment", "DaemonSet"} {
				t.Run(kind, func(t *testing.T) {
					infra := newTestInfra()
					infra.Proxy.GetProxyConfig().Spec.Shutdown = &egv1a1.ShutdownConfig{
						DrainTimeout:     new(gwapiv1.Duration("30s")),
						MinDrainDuration: new(gwapiv1.Duration("15s")),
					}
					kubeProvider := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(infra.GetProxyInfra().GetProxyConfig()))
					if kind == "DaemonSet" {
						kubeProvider.EnvoyDeployment = nil
						kubeProvider.EnvoyDaemonSet = apihelpers.DefaultKubernetesDaemonSet(egv1a1.DefaultEnvoyProxyImage)
					} else {
						kubeProvider.EnvoyDeployment.InitContainers = userInit
					}

					fake := newFakeKubernetesInfraProvider(cfg)
					fake.KubernetesVersion = tc.version
					r, err := NewResourceRender(context.Background(), fake, infra)
					require.NoError(t, err)

					var pod corev1.PodSpec
					if kind == "Deployment" {
						dp, err := r.Deployment()
						require.NoError(t, err)
						require.NotNil(t, dp)
						pod = dp.Spec.Template.Spec
					} else {
						ds, err := r.DaemonSet()
						require.NoError(t, err)
						require.NotNil(t, ds)
						pod = ds.Spec.Template.Spec
					}

					var wantInit []corev1.Container
					if kind == "Deployment" {
						wantInit = userInit
					}
					assertShutdownManagerLayout(t, &pod, tc.native, wantInit, shutdownImage)
				})
			}
		})
	}
}

func assertShutdownManagerLayout(t *testing.T, pod *corev1.PodSpec, native bool, userInit []corev1.Container, image string) {
	t.Helper()

	var envoyContainer *corev1.Container
	var shutdownInContainers *corev1.Container
	for i := range pod.Containers {
		c := &pod.Containers[i]
		switch c.Name {
		case envoyContainerName:
			envoyContainer = c
		case shutdownManagerContainerName:
			shutdownInContainers = c
		}
	}
	require.NotNil(t, envoyContainer)
	require.NotNil(t, envoyContainer.Lifecycle)
	require.NotNil(t, envoyContainer.Lifecycle.PreStop)
	require.NotNil(t, envoyContainer.Lifecycle.PreStop.HTTPGet)
	require.Equal(t, envoy.ShutdownManagerReadyPath, envoyContainer.Lifecycle.PreStop.HTTPGet.Path)
	require.Equal(t, intstr.FromInt32(envoy.ShutdownManagerPort), envoyContainer.Lifecycle.PreStop.HTTPGet.Port)

	var shutdown *corev1.Container
	if native {
		require.Nil(t, shutdownInContainers)
		require.Len(t, pod.InitContainers, len(userInit)+1)
		for i := range userInit {
			require.Equal(t, userInit[i].Name, pod.InitContainers[i].Name)
			require.Equal(t, userInit[i].Image, pod.InitContainers[i].Image)
		}
		shutdown = &pod.InitContainers[len(pod.InitContainers)-1]
		require.Equal(t, shutdownManagerContainerName, shutdown.Name)
		require.NotNil(t, shutdown.RestartPolicy)
		require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
		require.Equal(t, int32(1), shutdown.StartupProbe.PeriodSeconds)
		require.Equal(t, int32(300), shutdown.StartupProbe.FailureThreshold)
	} else {
		require.NotNil(t, shutdownInContainers)
		require.Nil(t, shutdownInContainers.RestartPolicy)
		require.Equal(t, int32(10), shutdownInContainers.StartupProbe.PeriodSeconds)
		require.Equal(t, int32(30), shutdownInContainers.StartupProbe.FailureThreshold)
		require.Equal(t, userInit, pod.InitContainers)
		shutdown = shutdownInContainers
	}

	require.Equal(t, image, shutdown.Image)
	require.Equal(t, []string{"envoy-gateway"}, shutdown.Command)
	require.Equal(t, []string{"envoy", "shutdown-manager", "--ready-timeout=40s"}, shutdown.Args)
	require.Equal(t, []corev1.VolumeMount{{
		Name:      shutdownManagerTmpVolumeName,
		MountPath: "/tmp",
	}}, shutdown.VolumeMounts)
	for _, probe := range []*corev1.Probe{shutdown.StartupProbe, shutdown.ReadinessProbe, shutdown.LivenessProbe} {
		require.NotNil(t, probe)
		require.NotNil(t, probe.HTTPGet)
		require.Equal(t, envoy.ShutdownManagerHealthCheckPath, probe.HTTPGet.Path)
		require.Equal(t, intstr.IntOrString{Type: intstr.Int, IntVal: envoy.ShutdownManagerPort}, probe.HTTPGet.Port)
	}
	require.NotNil(t, shutdown.Lifecycle)
	require.NotNil(t, shutdown.Lifecycle.PreStop)
	require.NotNil(t, shutdown.Lifecycle.PreStop.Exec)
	require.Equal(t, []string{
		"envoy-gateway", "envoy", "shutdown",
		"--drain-timeout=30s",
		"--min-drain-duration=15s",
	}, shutdown.Lifecycle.PreStop.Exec.Command)
	require.NotNil(t, shutdown.SecurityContext)
	require.Equal(t, new(int64(65532)), shutdown.SecurityContext.RunAsUser)
	require.Equal(t, new(int64(65532)), shutdown.SecurityContext.RunAsGroup)
	require.Nil(t, shutdown.SecurityContext.ReadOnlyRootFilesystem)

	var tmpVolume bool
	for i := range pod.Volumes {
		vol := &pod.Volumes[i]
		if vol.Name == shutdownManagerTmpVolumeName {
			tmpVolume = true
			require.NotNil(t, vol.EmptyDir)
		}
	}
	require.True(t, tmpVolume)
}

func TestShutdownManagerNativeSidecarPatch(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}

	// The documented StrategicMerge customization patches the shutdown-manager
	// through containers[name=shutdown-manager].
	patch := &egv1a1.KubernetesPatchSpec{
		Type: new(egv1a1.StrategicMerge),
		Value: apiextensionsv1.JSON{
			Raw: []byte(`{
				"spec":{
					"template":{
						"spec":{
							"containers":[{
								"name":"shutdown-manager",
								"resources":{
									"requests":{"cpu":"100m","memory":"64Mi"},
									"limits":{"cpu":"200m","memory":"96Mi"}
								}
							}]
						}
					}
				}
			}`),
		},
	}

	wantResources := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("64Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("200m"),
			corev1.ResourceMemory: resource.MustParse("96Mi"),
		},
	}

	cases := []struct {
		name    string
		version string
		native  bool
	}{
		{name: "v1.33.0", version: "v1.33.0", native: true},
		{name: "v1.32.8", version: "v1.32.8", native: false},
		{name: "unavailable", version: "", native: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, kind := range []string{"Deployment", "DaemonSet"} {
				t.Run(kind, func(t *testing.T) {
					infra := newTestInfra()
					kubeProvider := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(infra.GetProxyInfra().GetProxyConfig()))
					if kind == "DaemonSet" {
						kubeProvider.EnvoyDeployment = nil
						kubeProvider.EnvoyDaemonSet = apihelpers.DefaultKubernetesDaemonSet(egv1a1.DefaultEnvoyProxyImage)
						kubeProvider.EnvoyDaemonSet.Patch = patch
					} else {
						kubeProvider.EnvoyDeployment.Patch = patch
					}

					fake := newFakeKubernetesInfraProvider(cfg)
					fake.KubernetesVersion = tc.version
					r, err := NewResourceRender(context.Background(), fake, infra)
					require.NoError(t, err)

					var pod corev1.PodSpec
					if kind == "Deployment" {
						dp, err := r.Deployment()
						require.NoError(t, err)
						require.NotNil(t, dp)
						pod = dp.Spec.Template.Spec
					} else {
						ds, err := r.DaemonSet()
						require.NoError(t, err)
						require.NotNil(t, ds)
						pod = ds.Spec.Template.Spec
					}

					// Exactly one shutdown-manager container may exist; the API
					// server rejects duplicate names across containers and
					// initContainers.
					shutdownCount := 0
					for _, containers := range [][]corev1.Container{pod.Containers, pod.InitContainers} {
						for _, c := range containers {
							if c.Name == shutdownManagerContainerName {
								shutdownCount++
							}
						}
					}
					require.Equal(t, 1, shutdownCount)

					var shutdown *corev1.Container
					if tc.native {
						// The patched entry lands on the native sidecar init
						// container and keeps its native sidecar settings.
						require.Len(t, pod.Containers, 1)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						require.Len(t, pod.InitContainers, 1)
						shutdown = &pod.InitContainers[0]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.NotNil(t, shutdown.RestartPolicy)
						require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
						require.Equal(t, int32(1), shutdown.StartupProbe.PeriodSeconds)
						require.Equal(t, int32(300), shutdown.StartupProbe.FailureThreshold)
					} else {
						// The legacy layout is unchanged: the patched entry stays
						// a regular container.
						require.Len(t, pod.Containers, 2)
						require.Empty(t, pod.InitContainers)
						shutdown = &pod.Containers[1]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.Nil(t, shutdown.RestartPolicy)
					}

					require.Equal(t, wantResources, shutdown.Resources)
					// Base fields of the shutdown-manager survive the patch merge.
					require.Equal(t, egv1a1.DefaultShutdownManagerImage, shutdown.Image)
					require.Equal(t, []string{"envoy-gateway"}, shutdown.Command)
				})
			}
		})
	}
}

func TestShutdownManagerNativeSidecarPatchDirectives(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}

	renderPodWithInit := func(t *testing.T, kind string, patch *egv1a1.KubernetesPatchSpec, userInit []corev1.Container) corev1.PodSpec {
		t.Helper()
		infra := newTestInfra()
		kubeProvider := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(infra.GetProxyInfra().GetProxyConfig()))
		if kind == "DaemonSet" {
			kubeProvider.EnvoyDeployment = nil
			kubeProvider.EnvoyDaemonSet = apihelpers.DefaultKubernetesDaemonSet(egv1a1.DefaultEnvoyProxyImage)
			kubeProvider.EnvoyDaemonSet.Patch = patch
		} else {
			kubeProvider.EnvoyDeployment.InitContainers = userInit
			kubeProvider.EnvoyDeployment.Patch = patch
		}

		fake := newFakeKubernetesInfraProvider(cfg)
		fake.KubernetesVersion = "v1.33.0"
		r, err := NewResourceRender(context.Background(), fake, infra)
		require.NoError(t, err)

		if kind == "Deployment" {
			dp, err := r.Deployment()
			require.NoError(t, err)
			require.NotNil(t, dp)
			return dp.Spec.Template.Spec
		}
		ds, err := r.DaemonSet()
		require.NoError(t, err)
		require.NotNil(t, ds)
		return ds.Spec.Template.Spec
	}

	renderPod := func(t *testing.T, kind string, patch *egv1a1.KubernetesPatchSpec) corev1.PodSpec {
		t.Helper()
		return renderPodWithInit(t, kind, patch, nil)
	}

	assertNoDuplicateContainerNames := func(t *testing.T, pod *corev1.PodSpec) {
		t.Helper()
		seen := make(map[string]struct{}, len(pod.Containers)+len(pod.InitContainers))
		for _, containers := range [][]corev1.Container{pod.Containers, pod.InitContainers} {
			for _, c := range containers {
				_, dup := seen[c.Name]
				require.False(t, dup, "duplicate container name %q across containers and initContainers", c.Name)
				seen[c.Name] = struct{}{}
			}
		}
	}

	t.Run("user-supplied shutdown-manager init container is preserved", func(t *testing.T) {
		userInit := []corev1.Container{
			{Name: "setup", Image: "setup:v1"},
			{
				Name:          shutdownManagerContainerName,
				Image:         "custom-shutdown:v1",
				RestartPolicy: new(corev1.ContainerRestartPolicyAlways),
			},
		}

		for _, tc := range []struct {
			name      string
			patchType egv1a1.MergeType
			rawPatch  string
		}{
			{
				name:      "StrategicMerge named delete",
				patchType: egv1a1.StrategicMerge,
				rawPatch: `{"spec":{"template":{"spec":{"containers":[
					{"name":"shutdown-manager","$patch":"delete"}
				]}}}}`,
			},
			{
				name:      "StrategicMerge list replace without shutdown-manager",
				patchType: egv1a1.StrategicMerge,
				rawPatch: `{"spec":{"template":{"spec":{"containers":[
					{"$patch":"replace"},
					{"name":"envoy","image":"custom-envoy:v1"}
				]}}}}`,
			},
			{
				name:      "JSONMerge containers without shutdown-manager",
				patchType: egv1a1.JSONMerge,
				rawPatch: `{"spec":{"template":{"spec":{"containers":[
					{"name":"envoy","image":"custom-envoy:v1"}
				]}}}}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				pod := renderPodWithInit(t, "Deployment", &egv1a1.KubernetesPatchSpec{
					Type:  new(tc.patchType),
					Value: apiextensionsv1.JSON{Raw: []byte(tc.rawPatch)},
				}, userInit)

				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Equal(t, userInit, pod.InitContainers)
			})
		}
	})

	t.Run("probe httpGet null replaced by tcpSocket", func(t *testing.T) {
		rawPatch := []byte(`{
			"spec":{
				"template":{
					"spec":{
						"containers":[{
							"name":"shutdown-manager",
							"readinessProbe":{
								"httpGet":null,
								"tcpSocket":{"port":19002}
							},
							"livenessProbe":{
								"httpGet":null,
								"tcpSocket":{"port":19002}
							}
						}]
					}
				}
			}
		}`)

		for _, patchTypeCase := range []struct {
			name      string
			patchType *egv1a1.MergeType
		}{
			{name: "explicit StrategicMerge", patchType: new(egv1a1.StrategicMerge)},
			{name: "default nil Type", patchType: nil},
		} {
			t.Run(patchTypeCase.name, func(t *testing.T) {
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						patch := &egv1a1.KubernetesPatchSpec{
							Type:  patchTypeCase.patchType,
							Value: apiextensionsv1.JSON{Raw: append([]byte(nil), rawPatch...)},
						}
						pod := renderPod(t, kind, patch)
						// Original patch JSON must not be mutated.
						require.Equal(t, string(rawPatch), string(patch.Value.Raw))

						require.Len(t, pod.Containers, 1)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						require.Len(t, pod.InitContainers, 1)

						shutdown := pod.InitContainers[0]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.NotNil(t, shutdown.RestartPolicy)
						require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)

						for _, probe := range []*corev1.Probe{shutdown.ReadinessProbe, shutdown.LivenessProbe} {
							require.NotNil(t, probe)
							require.Nil(t, probe.HTTPGet)
							require.NotNil(t, probe.TCPSocket)
							require.Equal(t, intstr.FromInt32(19002), probe.TCPSocket.Port)
							// Unmodified probe fields remain intact.
							require.Equal(t, int32(10), probe.PeriodSeconds)
							require.Equal(t, int32(3), probe.FailureThreshold)
						}

						// StartupProbe keeps its native sidecar defaults.
						require.NotNil(t, shutdown.StartupProbe)
						require.NotNil(t, shutdown.StartupProbe.HTTPGet)
						require.Equal(t, int32(1), shutdown.StartupProbe.PeriodSeconds)
						require.Equal(t, int32(300), shutdown.StartupProbe.FailureThreshold)
					})
				}
			})
		}
	})

	t.Run("retainKeys directive on probe", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[{
									"name":"shutdown-manager",
									"readinessProbe":{
										"$retainKeys":["tcpSocket"],
										"tcpSocket":{"port":19002}
									}
								}]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				require.Len(t, pod.Containers, 1)
				require.Len(t, pod.InitContainers, 1)

				probe := pod.InitContainers[0].ReadinessProbe
				require.NotNil(t, probe)
				require.Nil(t, probe.HTTPGet)
				require.NotNil(t, probe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), probe.TCPSocket.Port)
				require.Zero(t, probe.PeriodSeconds)
			})
		}
	})

	t.Run("ordinary strategic merge keeps native sidecar restartPolicy", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			rawPatch string
			userInit []corev1.Container
		}{
			{
				name: "restartPolicy null",
				rawPatch: `{"spec":{"template":{"spec":{"containers":[{
					"name":"shutdown-manager",
					"image":"custom-shutdown:v1",
					"restartPolicy":null
				}]}}}}`,
			},
			{
				name: "restartPolicy null with user init container",
				rawPatch: `{"spec":{"template":{"spec":{"containers":[{
					"name":"shutdown-manager",
					"image":"custom-shutdown:v1",
					"restartPolicy":null
				}]}}}}`,
				userInit: []corev1.Container{{Name: "install-filter-foo", Image: "alpine:3.11.3"}},
			},
			{
				name: "restartPolicy null with initContainers entry in patch",
				rawPatch: `{"spec":{"template":{"spec":{
					"initContainers":[{"name":"shutdown-manager","restartPolicy":null}],
					"containers":[{
						"name":"shutdown-manager",
						"image":"custom-shutdown:v1",
						"restartPolicy":null
					}]
				}}}}`,
			},
			{
				name: "restartPolicy null with other initContainers entry in patch",
				rawPatch: `{"spec":{"template":{"spec":{
					"initContainers":[{"name":"custom-init","image":"busybox:latest"}],
					"containers":[{
						"name":"shutdown-manager",
						"image":"custom-shutdown:v1",
						"restartPolicy":null
					}]
				}}}}`,
			},
			{
				name: "container-level retainKeys omitting restartPolicy",
				rawPatch: `{"spec":{"template":{"spec":{"containers":[{
					"name":"shutdown-manager",
					"$retainKeys":["name","image"],
					"image":"custom-shutdown:v1"
				}]}}}}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						if kind == "DaemonSet" && len(tc.userInit) > 0 {
							t.Skip("user init containers are configured on the Deployment spec only")
						}
						patch := &egv1a1.KubernetesPatchSpec{
							Type:  new(egv1a1.StrategicMerge),
							Value: apiextensionsv1.JSON{Raw: []byte(tc.rawPatch)},
						}
						pod := renderPodWithInit(t, kind, patch, tc.userInit)
						assertNoDuplicateContainerNames(t, &pod)
						require.Equal(t, tc.rawPatch, string(patch.Value.Raw))

						require.Len(t, pod.Containers, 1)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)

						idx := slices.IndexFunc(pod.InitContainers, func(c corev1.Container) bool {
							return c.Name == shutdownManagerContainerName
						})
						require.GreaterOrEqual(t, idx, 0)
						shutdown := pod.InitContainers[idx]
						require.Equal(t, "custom-shutdown:v1", shutdown.Image)
						require.NotNil(t, shutdown.RestartPolicy)
						require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
					})
				}
			})
		}
	})

	t.Run("patch delete directive removes shutdown-manager init container", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[{
									"name":"shutdown-manager",
									"$patch":"delete"
								}]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Empty(t, pod.InitContainers)
			})
		}
	})

	t.Run("appends to existing initContainers in patch and keeps other container patches", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"initContainers":[{
									"name":"custom-init",
									"image":"busybox:latest"
								}],
								"containers":[
									{
										"name":"envoy",
										"resources":{"limits":{"cpu":"500m"}}
									},
									{
										"name":"shutdown-manager",
										"readinessProbe":{"httpGet":null,"tcpSocket":{"port":19002}}
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Equal(t, resource.MustParse("500m"), pod.Containers[0].Resources.Limits[corev1.ResourceCPU])

				require.Len(t, pod.InitContainers, 2)
				var customInit, shutdown *corev1.Container
				for i := range pod.InitContainers {
					switch pod.InitContainers[i].Name {
					case "custom-init":
						customInit = &pod.InitContainers[i]
					case shutdownManagerContainerName:
						shutdown = &pod.InitContainers[i]
					}
				}
				require.NotNil(t, customInit)
				require.Equal(t, "busybox:latest", customInit.Image)
				require.NotNil(t, shutdown)
				require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
				require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
			})
		}
	})

	t.Run("keeps a delete before a later duplicate entry sets the same field", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{
										"name":"shutdown-manager",
										"readinessProbe":null
									},
									{
										"name":"shutdown-manager",
										"readinessProbe":{"tcpSocket":{"port":19002}}
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				var shutdown *corev1.Container
				for i := range pod.InitContainers {
					if pod.InitContainers[i].Name == shutdownManagerContainerName {
						shutdown = &pod.InitContainers[i]
					}
				}
				require.NotNil(t, shutdown)
				require.NotNil(t, shutdown.ReadinessProbe)
				require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
				require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
			})
		}
	})

	t.Run("keeps a keyed env delete before a later duplicate entry re-adds it", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{
										"name":"shutdown-manager",
										"env":[{"name":"ENVOY_POD_NAMESPACE","$patch":"delete"}]
									},
									{
										"name":"shutdown-manager",
										"env":[{"name":"ENVOY_POD_NAMESPACE","value":"custom-ns"}]
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				var shutdown *corev1.Container
				for i := range pod.InitContainers {
					if pod.InitContainers[i].Name == shutdownManagerContainerName {
						shutdown = &pod.InitContainers[i]
					}
				}
				require.NotNil(t, shutdown)
				var found []corev1.EnvVar
				for _, e := range shutdown.Env {
					if e.Name == "ENVOY_POD_NAMESPACE" {
						found = append(found, e)
					}
				}
				require.Len(t, found, 1)
				require.Equal(t, "custom-ns", found[0].Value)
				require.Nil(t, found[0].ValueFrom)
			})
		}
	})

	t.Run("shutdown-manager supplied in patch initContainers replaces the deleted generated sidecar", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":{
				"containers":[{"name":"shutdown-manager","$patch":"delete"}],
				"initContainers":[{
					"name":"shutdown-manager",
					"image":"example.com/shutdown-manager:custom",
					"restartPolicy":"Always",
					"readinessProbe":{"tcpSocket":{"port":19002}}
				}]
			}}}}`)},
		}
		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch.DeepCopy())

				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Equal(t, []corev1.Container{{
					Name:          shutdownManagerContainerName,
					Image:         "example.com/shutdown-manager:custom",
					RestartPolicy: new(corev1.ContainerRestartPolicyAlways),
					ReadinessProbe: &corev1.Probe{ProbeHandler: corev1.ProbeHandler{
						TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(19002)},
					}},
				}}, pod.InitContainers)
			})
		}
	})

	t.Run("re-added shutdown-manager ignores ordered env keys that no entry has set yet", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":{"containers":[
				{"name":"shutdown-manager","$patch":"delete"},
				{
					"name":"shutdown-manager",
					"image":"example.com/shutdown-manager:custom",
					"$setElementOrder/env":[{"name":"GOMEMLIMIT"},{"name":"LIMIT"}],
					"env":[{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]
				},
				{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}
			]}}}}`)},
		}
		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch.DeepCopy())

				require.Len(t, pod.InitContainers, 1)
				// LIMIT must come first or kubelet leaves $(LIMIT) unexpanded.
				require.Equal(t, []corev1.EnvVar{
					{Name: "LIMIT", Value: "128MiB"},
					{Name: "GOMEMLIMIT", Value: "$(LIMIT)"},
				}, pod.InitContainers[0].Env)
			})
		}
	})

	t.Run("re-adds shutdown-manager after a delete entry instead of merging into the generated sidecar", func(t *testing.T) {
		containers := `"containers":[
			{"name":"shutdown-manager","$patch":"delete"},
			{
				"name":"shutdown-manager",
				"image":"example.com/shutdown-manager:custom",
				"readinessProbe":{"tcpSocket":{"port":19002}}
			}
		]`
		// Strategic merge applies every delete marker before the other entries,
		// whatever its position, so a trailing delete also re-adds the container.
		deleteLast := `"containers":[
			{
				"name":"shutdown-manager",
				"image":"example.com/shutdown-manager:custom",
				"readinessProbe":{"tcpSocket":{"port":19002}}
			},
			{"name":"shutdown-manager","$patch":"delete"}
		]`
		for _, tc := range []struct {
			name      string
			podSpec   string
			initNames []string
		}{
			{
				name:      "without initContainers",
				podSpec:   `{` + containers + `}`,
				initNames: []string{shutdownManagerContainerName},
			},
			{
				name:      "with another initContainers entry",
				podSpec:   `{` + containers + `,"initContainers":[{"name":"setup","image":"busybox"}]}`,
				initNames: []string{"setup", shutdownManagerContainerName},
			},
			{
				name:      "with a shutdown-manager initContainers entry",
				podSpec:   `{` + containers + `,"initContainers":[{"name":"shutdown-manager","args":["custom"]}]}`,
				initNames: []string{shutdownManagerContainerName},
			},
			{
				name:      "delete last without initContainers",
				podSpec:   `{` + deleteLast + `}`,
				initNames: []string{shutdownManagerContainerName},
			},
			{
				name:      "delete last with another initContainers entry",
				podSpec:   `{` + deleteLast + `,"initContainers":[{"name":"setup","image":"busybox"}]}`,
				initNames: []string{"setup", shutdownManagerContainerName},
			},
			{
				name:      "delete last with a shutdown-manager initContainers entry",
				podSpec:   `{` + deleteLast + `,"initContainers":[{"name":"shutdown-manager","args":["custom"]}]}`,
				initNames: []string{shutdownManagerContainerName},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						patch := &egv1a1.KubernetesPatchSpec{
							Type: new(egv1a1.StrategicMerge),
							Value: apiextensionsv1.JSON{
								Raw: []byte(`{"spec":{"template":{"spec":` + tc.podSpec + `}}}`),
							},
						}
						pod := renderPod(t, kind, patch)

						require.Len(t, pod.Containers, 1)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						names := make([]string, 0, len(pod.InitContainers))
						var shutdown *corev1.Container
						for i := range pod.InitContainers {
							names = append(names, pod.InitContainers[i].Name)
							if pod.InitContainers[i].Name == shutdownManagerContainerName {
								shutdown = &pod.InitContainers[i]
							}
						}
						require.ElementsMatch(t, tc.initNames, names)
						require.NotNil(t, shutdown)
						require.Equal(t, "example.com/shutdown-manager:custom", shutdown.Image)
						require.NotNil(t, shutdown.RestartPolicy)
						require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
						require.NotNil(t, shutdown.ReadinessProbe)
						require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
						require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
						require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
						// The re-added container does not inherit generated defaults.
						require.Nil(t, shutdown.StartupProbe)
						require.Nil(t, shutdown.Lifecycle)
					})
				}
			})
		}
	})

	t.Run("replaces an atomic resizePolicy list from a later duplicate entry", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{
										"name":"shutdown-manager",
										"resizePolicy":[{"resourceName":"cpu","restartPolicy":"RestartContainer"}]
									},
									{
										"name":"shutdown-manager",
										"resizePolicy":[{"resourceName":"memory","restartPolicy":"NotRequired"}]
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				var shutdown *corev1.Container
				for i := range pod.InitContainers {
					if pod.InitContainers[i].Name == shutdownManagerContainerName {
						shutdown = &pod.InitContainers[i]
					}
				}
				require.NotNil(t, shutdown)
				require.Equal(t, []corev1.ContainerResizePolicy{{
					ResourceName:  corev1.ResourceMemory,
					RestartPolicy: corev1.NotRequired,
				}}, shutdown.ResizePolicy)
			})
		}
	})

	t.Run("composes retainKeys with a later duplicate entry's added field", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{
										"name":"shutdown-manager",
										"readinessProbe":{"$retainKeys":["tcpSocket"],"tcpSocket":{"port":19002}}
									},
									{
										"name":"shutdown-manager",
										"readinessProbe":{"timeoutSeconds":5}
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				var shutdown *corev1.Container
				for i := range pod.InitContainers {
					if pod.InitContainers[i].Name == shutdownManagerContainerName {
						shutdown = &pod.InitContainers[i]
					}
				}
				require.NotNil(t, shutdown)
				require.NotNil(t, shutdown.ReadinessProbe)
				require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
				require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
				require.Equal(t, int32(5), shutdown.ReadinessProbe.TimeoutSeconds)
				require.Zero(t, shutdown.ReadinessProbe.PeriodSeconds)
			})
		}
	})

	t.Run("drops earlier duplicate entry fields a later retainKeys clears", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{
										"name":"shutdown-manager",
										"readinessProbe":{"timeoutSeconds":5}
									},
									{
										"name":"shutdown-manager",
										"readinessProbe":{"$retainKeys":["tcpSocket"],"tcpSocket":{"port":19002}}
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				var shutdown *corev1.Container
				for i := range pod.InitContainers {
					if pod.InitContainers[i].Name == shutdownManagerContainerName {
						shutdown = &pod.InitContainers[i]
					}
				}
				require.NotNil(t, shutdown)
				require.NotNil(t, shutdown.ReadinessProbe)
				require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
				require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
				require.Zero(t, shutdown.ReadinessProbe.TimeoutSeconds)
			})
		}
	})

	t.Run("composes setElementOrder across duplicate entries", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			entry1      string
			entry2      string
			firstEnv    string
			firstValue  string
			secondEnv   string
			secondValue string
		}{
			{
				name:        "later entry orders",
				entry1:      `{"name":"shutdown-manager","env":[{"name":"A","value":"a"}]}`,
				entry2:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"}],"env":[{"name":"B","value":"b"}]}`,
				firstEnv:    "B",
				firstValue:  "b",
				secondEnv:   "A",
				secondValue: "a",
			},
			{
				name:        "earlier entry orders",
				entry1:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"A"}],"env":[{"name":"A","value":"a"}]}`,
				entry2:      `{"name":"shutdown-manager","env":[{"name":"B","value":"b"}]}`,
				firstEnv:    "B",
				firstValue:  "b",
				secondEnv:   "A",
				secondValue: "a",
			},
			{
				name:        "GOMEMLIMIT references later LIMIT",
				entry1:      `{"name":"shutdown-manager","env":[{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
				entry2:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"LIMIT"}],"env":[{"name":"LIMIT","value":"128MiB"}]}`,
				firstEnv:    "LIMIT",
				firstValue:  "128MiB",
				secondEnv:   "GOMEMLIMIT",
				secondValue: "$(LIMIT)",
			},
			{
				name:        "later entry references rendered env var before GOMEMLIMIT",
				entry1:      `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}`,
				entry2:      `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAMESPACE"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
				firstEnv:    "LIMIT",
				firstValue:  "128MiB",
				secondEnv:   "GOMEMLIMIT",
				secondValue: "$(LIMIT)",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				patch := &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte(`{"spec":{"template":{"spec":{"containers":[` + tc.entry1 + `,` + tc.entry2 + `]}}}}`),
					},
				}
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						basePod := renderPod(t, kind, nil)
						var baseShutdown *corev1.Container
						for i := range basePod.InitContainers {
							if basePod.InitContainers[i].Name == shutdownManagerContainerName {
								baseShutdown = &basePod.InitContainers[i]
							}
						}
						require.NotNil(t, baseShutdown)

						seqBytes, err := json.Marshal(*baseShutdown)
						require.NoError(t, err)
						for _, rawEntry := range []string{tc.entry1, tc.entry2} {
							seqBytes, err = strategicpatch.StrategicMergePatch(seqBytes, []byte(rawEntry), corev1.Container{})
							require.NoError(t, err)
						}
						var wantShutdown corev1.Container
						require.NoError(t, json.Unmarshal(seqBytes, &wantShutdown))

						pod := renderPod(t, kind, patch)
						var shutdown *corev1.Container
						for i := range pod.InitContainers {
							if pod.InitContainers[i].Name == shutdownManagerContainerName {
								shutdown = &pod.InitContainers[i]
							}
						}
						require.NotNil(t, shutdown)
						require.Equal(t, wantShutdown.Env, shutdown.Env)

						idxFirst := slices.IndexFunc(shutdown.Env, func(e corev1.EnvVar) bool { return e.Name == tc.firstEnv })
						idxSecond := slices.IndexFunc(shutdown.Env, func(e corev1.EnvVar) bool { return e.Name == tc.secondEnv })
						require.GreaterOrEqual(t, idxFirst, 0)
						require.Greater(t, idxSecond, idxFirst)
						require.Equal(t, tc.firstValue, shutdown.Env[idxFirst].Value)
						require.Equal(t, tc.secondValue, shutdown.Env[idxSecond].Value)
					})
				}
			})
		}
	})

	t.Run("merges when patch targets shutdown-manager in both containers and initContainers", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"initContainers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"150m"}
									},
									"readinessProbe":{
										"timeoutSeconds":5
									}
								}],
								"containers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"100m","memory":"64Mi"},
										"limits":{"cpu":"200m"}
									},
									"readinessProbe":{
										"httpGet":null,
										"tcpSocket":{"port":19002}
									}
								}]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Len(t, pod.InitContainers, 1)

				shutdown := pod.InitContainers[0]
				require.Equal(t, shutdownManagerContainerName, shutdown.Name)
				// Explicit initContainers value wins on conflict; non-conflicting fields from containers survive.
				require.Equal(t, resource.MustParse("150m"), shutdown.Resources.Requests[corev1.ResourceCPU])
				require.Equal(t, resource.MustParse("64Mi"), shutdown.Resources.Requests[corev1.ResourceMemory])
				require.Equal(t, resource.MustParse("200m"), shutdown.Resources.Limits[corev1.ResourceCPU])

				require.NotNil(t, shutdown.ReadinessProbe)
				require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
				require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
				require.Equal(t, int32(5), shutdown.ReadinessProbe.TimeoutSeconds)
			})
		}
	})

	t.Run("podSpec replace directive leaves patch untouched", func(t *testing.T) {
		rawPatch := []byte(`{
			"spec":{
				"template":{
					"spec":{
						"$patch":"replace",
						"containers":[
							{
								"name":"envoy",
								"image":"envoyproxy/envoy:test"
							},
							{
								"name":"shutdown-manager",
								"image":"envoyproxy/gateway:test"
							}
						]
					}
				}
			}
		}`)

		patch := &egv1a1.KubernetesPatchSpec{
			Type:  new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{Raw: append([]byte(nil), rawPatch...)},
		}
		pod := renderPod(t, "Deployment", patch)
		// Original patch JSON must not be mutated.
		require.Equal(t, string(rawPatch), string(patch.Value.Raw))
		assertNoDuplicateContainerNames(t, &pod)

		// The replacement drops the rendered native sidecar init container,
		// so the patch must stay untouched: shutdown-manager remains a
		// regular container instead of being redirected to initContainers.
		require.Len(t, pod.Containers, 2)
		require.Equal(t, envoyContainerName, pod.Containers[0].Name)
		require.Equal(t, "envoyproxy/envoy:test", pod.Containers[0].Image)
		require.Equal(t, shutdownManagerContainerName, pod.Containers[1].Name)
		require.Equal(t, "envoyproxy/gateway:test", pod.Containers[1].Image)

		require.Empty(t, pod.InitContainers)
	})

	t.Run("containers replacement without shutdown-manager drops native sidecar", func(t *testing.T) {
		cases := []struct {
			name      string
			mergeType egv1a1.MergeType
			raw       string
			wantInit  bool
		}{
			{
				name:      "JSONMerge",
				mergeType: egv1a1.JSONMerge,
				raw:       `{"spec":{"template":{"spec":{"containers":[{"name":"envoy","image":"custom-envoy:v1"}],"volumes":null}}}}`,
			},
			{
				name:      "StrategicMerge list-level replace",
				mergeType: egv1a1.StrategicMerge,
				raw:       `{"spec":{"template":{"spec":{"containers":[{"$patch":"replace"},{"name":"envoy","image":"custom-envoy:v1"}]}}}}`,
			},
			{
				name:      "StrategicMerge replace marker named shutdown-manager",
				mergeType: egv1a1.StrategicMerge,
				raw:       `{"spec":{"template":{"spec":{"containers":[{"name":"shutdown-manager","$patch":"replace"},{"name":"envoy","image":"custom-envoy:v1"}]}}}}`,
			},
			{
				name:      "JSONMerge keeps sidecar named in initContainers",
				mergeType: egv1a1.JSONMerge,
				raw:       `{"spec":{"template":{"spec":{"containers":[{"name":"envoy","image":"custom-envoy:v1"}],"initContainers":[{"name":"shutdown-manager","image":"custom-shutdown:v1","restartPolicy":"Always"}]}}}}`,
				wantInit:  true,
			},
			{
				name:      "StrategicMerge merge without replace keeps sidecar",
				mergeType: egv1a1.StrategicMerge,
				raw:       `{"spec":{"template":{"spec":{"containers":[{"name":"envoy","image":"custom-envoy:v1"}]}}}}`,
				wantInit:  true,
			},
		}
		for _, tc := range cases {
			for _, kind := range []string{"Deployment", "DaemonSet"} {
				t.Run(tc.name+"/"+kind, func(t *testing.T) {
					patch := &egv1a1.KubernetesPatchSpec{
						Type:  new(tc.mergeType),
						Value: apiextensionsv1.JSON{Raw: []byte(tc.raw)},
					}
					pod := renderPod(t, kind, patch)
					assertNoDuplicateContainerNames(t, &pod)
					require.Len(t, pod.Containers, 1)
					require.Equal(t, envoyContainerName, pod.Containers[0].Name)
					hasSidecar := slices.ContainsFunc(pod.InitContainers, func(c corev1.Container) bool {
						return c.Name == shutdownManagerContainerName
					})
					require.Equal(t, tc.wantInit, hasSidecar)
				})
			}
		}
	})

	t.Run("JSONMerge legacy containers list moves shutdown-manager to initContainers", func(t *testing.T) {
		rawPatch := []byte(`{
			"spec":{
				"template":{
					"spec":{
						"containers":[
							{
								"name":"envoy",
								"image":"custom-envoy:v1"
							},
							{
								"name":"shutdown-manager",
								"image":"custom-shutdown:v1"
							}
						]
					}
				}
			}
		}`)

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				patch := &egv1a1.KubernetesPatchSpec{
					Type:  new(egv1a1.JSONMerge),
					Value: apiextensionsv1.JSON{Raw: append([]byte(nil), rawPatch...)},
				}
				pod := renderPod(t, kind, patch)
				// Original patch JSON must not be mutated.
				require.Equal(t, string(rawPatch), string(patch.Value.Raw))
				assertNoDuplicateContainerNames(t, &pod)

				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Equal(t, "custom-envoy:v1", pod.Containers[0].Image)

				require.Len(t, pod.InitContainers, 1)
				shutdown := pod.InitContainers[0]
				require.Equal(t, shutdownManagerContainerName, shutdown.Name)
				require.Equal(t, "custom-shutdown:v1", shutdown.Image)
				require.NotNil(t, shutdown.RestartPolicy)
				require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
				// JSONMerge replaces the containers entry outright: fields
				// the user did not specify are not inherited from the
				// rendered container.
				require.Empty(t, shutdown.Command)
				require.Nil(t, shutdown.StartupProbe)
			})
		}
	})

	t.Run("JSONMerge moved container keeps user tcpSocket probe", func(t *testing.T) {
		t.Run("containers only", func(t *testing.T) {
			rawPatch := []byte(`{
				"spec":{
					"template":{
						"spec":{
							"containers":[
								{
									"name":"envoy",
									"image":"custom-envoy:v1"
								},
								{
									"name":"shutdown-manager",
									"image":"custom-shutdown:v1",
									"readinessProbe":{
										"tcpSocket":{"port":19002}
									}
								}
							]
						}
					}
				}
			}`)

			for _, kind := range []string{"Deployment", "DaemonSet"} {
				t.Run(kind, func(t *testing.T) {
					patch := &egv1a1.KubernetesPatchSpec{
						Type:  new(egv1a1.JSONMerge),
						Value: apiextensionsv1.JSON{Raw: append([]byte(nil), rawPatch...)},
					}
					pod := renderPod(t, kind, patch)
					// Original patch JSON must not be mutated.
					require.Equal(t, string(rawPatch), string(patch.Value.Raw))
					assertNoDuplicateContainerNames(t, &pod)

					require.Len(t, pod.Containers, 1)
					require.Equal(t, envoyContainerName, pod.Containers[0].Name)

					require.Len(t, pod.InitContainers, 1)
					shutdown := pod.InitContainers[0]
					require.Equal(t, shutdownManagerContainerName, shutdown.Name)
					require.Equal(t, "custom-shutdown:v1", shutdown.Image)
					require.NotNil(t, shutdown.RestartPolicy)
					require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)

					// JSONMerge replaces the containers entry outright, so
					// the user's tcpSocket probe must not keep the generated
					// httpGet handler alongside it.
					require.NotNil(t, shutdown.ReadinessProbe)
					require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
					require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
					require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
				})
			}
		})

		t.Run("explicit initContainers", func(t *testing.T) {
			rawPatch := []byte(`{
				"spec":{
					"template":{
						"spec":{
							"initContainers":[{
								"name":"custom-init",
								"image":"busybox:latest"
							}],
							"containers":[
								{
									"name":"envoy",
									"image":"custom-envoy:v1"
								},
								{
									"name":"shutdown-manager",
									"image":"custom-shutdown:v1",
									"readinessProbe":{
										"tcpSocket":{"port":19002}
									}
								}
							]
						}
					}
				}
			}`)

			for _, kind := range []string{"Deployment", "DaemonSet"} {
				t.Run(kind, func(t *testing.T) {
					patch := &egv1a1.KubernetesPatchSpec{
						Type:  new(egv1a1.JSONMerge),
						Value: apiextensionsv1.JSON{Raw: append([]byte(nil), rawPatch...)},
					}
					pod := renderPod(t, kind, patch)
					// Original patch JSON must not be mutated.
					require.Equal(t, string(rawPatch), string(patch.Value.Raw))
					assertNoDuplicateContainerNames(t, &pod)

					require.Len(t, pod.Containers, 1)
					require.Equal(t, envoyContainerName, pod.Containers[0].Name)

					require.Len(t, pod.InitContainers, 2)
					require.Equal(t, "custom-init", pod.InitContainers[0].Name)

					shutdown := pod.InitContainers[1]
					require.Equal(t, shutdownManagerContainerName, shutdown.Name)
					require.Equal(t, "custom-shutdown:v1", shutdown.Image)
					require.NotNil(t, shutdown.RestartPolicy)
					require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)

					// JSONMerge replaces the containers entry outright, so
					// the user's tcpSocket probe must not keep the generated
					// httpGet handler alongside it.
					require.NotNil(t, shutdown.ReadinessProbe)
					require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
					require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
					require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
				})
			}
		})
	})

	t.Run("StrategicMerge list-level replace on containers keeps user tcpSocket probe", func(t *testing.T) {
		cases := []struct {
			name               string
			patchType          *egv1a1.MergeType
			userInit           []corev1.Container
			kinds              []string
			rawPatch           []byte
			wantInitOrder      []string
			wantShutdownCPUReq string
		}{
			{
				name:      "containers only",
				patchType: new(egv1a1.StrategicMerge),
				kinds:     []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{"$patch":"replace"},
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"custom-shutdown:v1",
										"readinessProbe":{
											"tcpSocket":{"port":19002}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder: []string{shutdownManagerContainerName},
			},
			{
				name:      "replace marker with a container name",
				patchType: new(egv1a1.StrategicMerge),
				kinds:     []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{"name":"envoy","$patch":"replace"},
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"custom-shutdown:v1",
										"readinessProbe":{
											"tcpSocket":{"port":19002}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder: []string{shutdownManagerContainerName},
			},
			{
				name:      "containers only default nil Type",
				patchType: nil,
				kinds:     []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{"$patch":"replace"},
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"custom-shutdown:v1",
										"readinessProbe":{
											"tcpSocket":{"port":19002}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder: []string{shutdownManagerContainerName},
			},
			{
				name:      "explicit initContainers",
				patchType: new(egv1a1.StrategicMerge),
				kinds:     []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"initContainers":[{
									"name":"custom-init",
									"image":"busybox:latest"
								}],
								"containers":[
									{"$patch":"replace"},
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"custom-shutdown:v1",
										"readinessProbe":{
											"tcpSocket":{"port":19002}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder: []string{"custom-init", shutdownManagerContainerName},
			},
			{
				name:      "duplicate shutdown-manager entries",
				patchType: new(egv1a1.StrategicMerge),
				kinds:     []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{"$patch":"replace"},
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"custom-shutdown:v1",
										"readinessProbe":{
											"tcpSocket":{"port":19002}
										}
									},
									{
										"name":"shutdown-manager",
										"resources":{
											"requests":{"cpu":"100m"}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder:      []string{shutdownManagerContainerName},
				wantShutdownCPUReq: "100m",
			},
			{
				name:      "explicit initContainers targeting shutdown-manager",
				patchType: new(egv1a1.StrategicMerge),
				kinds:     []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"initContainers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"150m"}
									}
								}],
								"containers":[
									{"$patch":"replace"},
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"custom-shutdown:v1",
										"readinessProbe":{
											"tcpSocket":{"port":19002}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder:      []string{shutdownManagerContainerName},
				wantShutdownCPUReq: "150m",
			},
			{
				name:      "preserves spec-level initContainers before moved shutdown-manager",
				patchType: new(egv1a1.StrategicMerge),
				userInit: []corev1.Container{{
					Name:  "install-filter-foo",
					Image: "alpine:3.11.3",
				}},
				kinds: []string{"Deployment"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"containers":[
									{"$patch":"replace"},
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"custom-shutdown:v1",
										"readinessProbe":{
											"tcpSocket":{"port":19002}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder: []string{"install-filter-foo", shutdownManagerContainerName},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				for _, kind := range tc.kinds {
					t.Run(kind, func(t *testing.T) {
						patch := &egv1a1.KubernetesPatchSpec{
							Type:  tc.patchType,
							Value: apiextensionsv1.JSON{Raw: append([]byte(nil), tc.rawPatch...)},
						}
						pod := renderPodWithInit(t, kind, patch, tc.userInit)
						// Original patch JSON must not be mutated.
						require.Equal(t, string(tc.rawPatch), string(patch.Value.Raw))
						assertNoDuplicateContainerNames(t, &pod)

						// The list-level $patch: replace stays on the remaining
						// regular containers list, so envoy is replaced outright.
						require.Len(t, pod.Containers, 1)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						require.Equal(t, "custom-envoy:v1", pod.Containers[0].Image)
						require.Empty(t, pod.Containers[0].Command)

						require.Len(t, pod.InitContainers, len(tc.wantInitOrder))
						for i, wantName := range tc.wantInitOrder {
							require.Equal(t, wantName, pod.InitContainers[i].Name)
						}

						shutdown := pod.InitContainers[len(pod.InitContainers)-1]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.Equal(t, "custom-shutdown:v1", shutdown.Image)
						require.NotNil(t, shutdown.RestartPolicy)
						require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)

						// List-level replace drops generated defaults, so the
						// user's tcpSocket probe must not keep the generated
						// httpGet handler alongside it.
						require.NotNil(t, shutdown.ReadinessProbe)
						require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
						require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
						require.Equal(t, intstr.FromInt32(19002), shutdown.ReadinessProbe.TCPSocket.Port)
						require.Empty(t, shutdown.Command)
						require.Nil(t, shutdown.StartupProbe)
						require.Nil(t, shutdown.LivenessProbe)

						if tc.wantShutdownCPUReq != "" {
							require.Equal(t, resource.MustParse(tc.wantShutdownCPUReq), shutdown.Resources.Requests[corev1.ResourceCPU])
						}
					})
				}
			})
		}
	})

	t.Run("StrategicMerge setElementOrder directives", func(t *testing.T) {
		cases := []struct {
			name                        string
			userInit                    []corev1.Container
			kinds                       []string
			rawPatch                    []byte
			wantInitOrder               []string
			wantContainerOrder          []string
			wantEnvoyCPULimit           string
			wantShutdownCPUReq          string
			wantShutdownCPULimit        string
			wantHasSetOrderInit         bool
			wantSetOrderInitNames       []string
			wantHasSetOrderContainers   bool
			wantSetOrderContainersNames []string
		}{
			{
				name:  "setElementOrder initContainers appends shutdown-manager",
				kinds: []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"$setElementOrder/initContainers":[
									{"name":"init-a"}
								],
								"initContainers":[{
									"name":"init-a",
									"image":"busybox:latest"
								}],
								"containers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"100m"}
									}
								}]
							}
						}
					}
				}`),
				wantInitOrder:             []string{"init-a", shutdownManagerContainerName},
				wantContainerOrder:        []string{envoyContainerName},
				wantShutdownCPUReq:        "100m",
				wantHasSetOrderInit:       true,
				wantSetOrderInitNames:     []string{"init-a", shutdownManagerContainerName},
				wantHasSetOrderContainers: false,
			},
			{
				name:  "setElementOrder initContainers and containers with remaining container",
				kinds: []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"$setElementOrder/initContainers":[
									{"name":"init-a"}
								],
								"initContainers":[{
									"name":"init-a",
									"image":"busybox:latest"
								}],
								"$setElementOrder/containers":[
									{"name":"extra-sidecar"},
									{"name":"envoy"},
									{"name":"shutdown-manager"}
								],
								"containers":[
									{
										"name":"extra-sidecar",
										"image":"busybox:latest"
									},
									{
										"name":"envoy",
										"resources":{
											"limits":{"cpu":"500m"}
										}
									},
									{
										"name":"shutdown-manager",
										"resources":{
											"requests":{"cpu":"100m"}
										}
									}
								]
							}
						}
					}
				}`),
				wantInitOrder:               []string{"init-a", shutdownManagerContainerName},
				wantContainerOrder:          []string{"extra-sidecar", envoyContainerName},
				wantEnvoyCPULimit:           "500m",
				wantShutdownCPUReq:          "100m",
				wantHasSetOrderInit:         true,
				wantSetOrderInitNames:       []string{"init-a", shutdownManagerContainerName},
				wantHasSetOrderContainers:   true,
				wantSetOrderContainersNames: []string{"extra-sidecar", envoyContainerName},
			},
			{
				name:  "setElementOrder containers dropped when containers becomes empty",
				kinds: []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"$setElementOrder/initContainers":[
									{"name":"init-a"}
								],
								"initContainers":[{
									"name":"init-a",
									"image":"busybox:latest"
								}],
								"$setElementOrder/containers":[
									{"name":"envoy"},
									{"name":"shutdown-manager"}
								],
								"containers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"100m"}
									}
								}]
							}
						}
					}
				}`),
				wantInitOrder:             []string{"init-a", shutdownManagerContainerName},
				wantContainerOrder:        []string{envoyContainerName},
				wantShutdownCPUReq:        "100m",
				wantHasSetOrderInit:       true,
				wantSetOrderInitNames:     []string{"init-a", shutdownManagerContainerName},
				wantHasSetOrderContainers: false,
			},
			{
				name:  "setElementOrder initContainers already containing shutdown-manager avoids duplicate",
				kinds: []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"$setElementOrder/initContainers":[
									{"name":"init-a"},
									{"name":"shutdown-manager"}
								],
								"initContainers":[{
									"name":"init-a",
									"image":"busybox:latest"
								}],
								"containers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"100m"}
									}
								}]
							}
						}
					}
				}`),
				wantInitOrder:             []string{"init-a", shutdownManagerContainerName},
				wantContainerOrder:        []string{envoyContainerName},
				wantShutdownCPUReq:        "100m",
				wantHasSetOrderInit:       true,
				wantSetOrderInitNames:     []string{"init-a", shutdownManagerContainerName},
				wantHasSetOrderContainers: false,
			},
			{
				name:  "setElementOrder initContainers merged into existing shutdown-manager entry",
				kinds: []string{"Deployment", "DaemonSet"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"$setElementOrder/initContainers":[
									{"name":"init-a"}
								],
								"initContainers":[
									{
										"name":"init-a",
										"image":"busybox:latest"
									},
									{
										"name":"shutdown-manager",
										"resources":{
											"limits":{"cpu":"200m"}
										}
									}
								],
								"containers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"100m"}
									}
								}]
							}
						}
					}
				}`),
				wantInitOrder:             []string{"init-a", shutdownManagerContainerName},
				wantContainerOrder:        []string{envoyContainerName},
				wantShutdownCPUReq:        "100m",
				wantShutdownCPULimit:      "200m",
				wantHasSetOrderInit:       true,
				wantSetOrderInitNames:     []string{"init-a", shutdownManagerContainerName},
				wantHasSetOrderContainers: false,
			},
			{
				name: "setElementOrder initContainers without patch initContainers",
				userInit: []corev1.Container{{
					Name:  "init-a",
					Image: "busybox:latest",
				}},
				kinds: []string{"Deployment"},
				rawPatch: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"$setElementOrder/initContainers":[
									{"name":"init-a"}
								],
								"containers":[{
									"name":"shutdown-manager",
									"resources":{
										"requests":{"cpu":"100m"}
									}
								}]
							}
						}
					}
				}`),
				wantInitOrder:             []string{"init-a", shutdownManagerContainerName},
				wantContainerOrder:        []string{envoyContainerName},
				wantShutdownCPUReq:        "100m",
				wantHasSetOrderInit:       true,
				wantSetOrderInitNames:     []string{"init-a", shutdownManagerContainerName},
				wantHasSetOrderContainers: false,
			},
		}

		extractOrderNames := func(t *testing.T, raw any) []string {
			t.Helper()
			list, ok := raw.([]any)
			require.True(t, ok)
			names := make([]string, 0, len(list))
			for _, item := range list {
				entry, ok := item.(map[string]any)
				require.True(t, ok)
				name, ok := entry["name"].(string)
				require.True(t, ok)
				names = append(names, name)
			}
			return names
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				// Verify the rewritten patch directives directly.
				r := &ResourceRender{KubernetesVersion: "v1.33.0"}
				patchForRewrite := &egv1a1.KubernetesPatchSpec{
					Type:  new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{Raw: append([]byte(nil), tc.rawPatch...)},
				}
				basePod := &corev1.PodSpec{
					InitContainers: append(append([]corev1.Container(nil), tc.userInit...), corev1.Container{Name: shutdownManagerContainerName}),
				}
				rewritten, err := r.redirectShutdownManagerPatch(patchForRewrite, basePod)
				require.NoError(t, err)
				require.Equal(t, string(tc.rawPatch), string(patchForRewrite.Value.Raw))

				var doc map[string]any
				require.NoError(t, json.Unmarshal(rewritten.Value.Raw, &doc))
				podSpec := doc["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)

				orderInit, hasOrderInit := podSpec[setElementOrderInitContainersKey]
				require.Equal(t, tc.wantHasSetOrderInit, hasOrderInit)
				if tc.wantHasSetOrderInit {
					require.Equal(t, tc.wantSetOrderInitNames, extractOrderNames(t, orderInit))
				}

				orderContainers, hasOrderContainers := podSpec[setElementOrderContainersKey]
				require.Equal(t, tc.wantHasSetOrderContainers, hasOrderContainers)
				if tc.wantHasSetOrderContainers {
					require.Equal(t, tc.wantSetOrderContainersNames, extractOrderNames(t, orderContainers))
				}

				for _, kind := range tc.kinds {
					t.Run(kind, func(t *testing.T) {
						patch := &egv1a1.KubernetesPatchSpec{
							Type:  new(egv1a1.StrategicMerge),
							Value: apiextensionsv1.JSON{Raw: append([]byte(nil), tc.rawPatch...)},
						}
						pod := renderPodWithInit(t, kind, patch, tc.userInit)
						// Original patch JSON must not be mutated.
						require.Equal(t, string(tc.rawPatch), string(patch.Value.Raw))
						assertNoDuplicateContainerNames(t, &pod)

						require.Len(t, pod.Containers, len(tc.wantContainerOrder))
						for i, wantName := range tc.wantContainerOrder {
							require.Equal(t, wantName, pod.Containers[i].Name)
							if wantName == envoyContainerName && tc.wantEnvoyCPULimit != "" {
								require.Equal(t, resource.MustParse(tc.wantEnvoyCPULimit), pod.Containers[i].Resources.Limits[corev1.ResourceCPU])
							}
						}

						require.Len(t, pod.InitContainers, len(tc.wantInitOrder))
						for i, wantName := range tc.wantInitOrder {
							require.Equal(t, wantName, pod.InitContainers[i].Name)
						}

						shutdown := pod.InitContainers[len(pod.InitContainers)-1]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.NotNil(t, shutdown.RestartPolicy)
						require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
						require.Equal(t, egv1a1.DefaultShutdownManagerImage, shutdown.Image)
						require.Equal(t, []string{"envoy-gateway"}, shutdown.Command)
						require.Equal(t, resource.MustParse(tc.wantShutdownCPUReq), shutdown.Resources.Requests[corev1.ResourceCPU])
						if tc.wantShutdownCPULimit != "" {
							require.Equal(t, resource.MustParse(tc.wantShutdownCPULimit), shutdown.Resources.Limits[corev1.ResourceCPU])
						}
					})
				}
			})
		}
	})

	t.Run("JSONMerge patch without containers is unchanged", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.JSONMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"hostNetwork":true
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				assertNoDuplicateContainerNames(t, &pod)

				require.True(t, pod.HostNetwork)
				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Len(t, pod.InitContainers, 1)
				shutdown := pod.InitContainers[0]
				require.Equal(t, shutdownManagerContainerName, shutdown.Name)
				require.Equal(t, egv1a1.DefaultShutdownManagerImage, shutdown.Image)
				require.NotNil(t, shutdown.RestartPolicy)
				require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
			})
		}
	})

	t.Run("JSONMerge preserves user-configured init container alongside moved shutdown-manager", func(t *testing.T) {
		userInit := []corev1.Container{{
			Name:  "install-filter-foo",
			Image: "alpine:3.11.3",
		}}

		// Deployment with spec-level InitContainers and a JSONMerge patch that
		// only sets containers (not initContainers).
		t.Run("Deployment", func(t *testing.T) {
			patch := &egv1a1.KubernetesPatchSpec{
				Type: new(egv1a1.JSONMerge),
				Value: apiextensionsv1.JSON{
					Raw: []byte(`{
						"spec":{
							"template":{
								"spec":{
									"containers":[
										{
											"name":"envoy",
											"image":"custom-envoy:v1"
										},
										{
											"name":"shutdown-manager",
											"image":"custom-shutdown:v1"
										}
									]
								}
							}
						}
					}`),
				},
			}

			pod := renderPodWithInit(t, "Deployment", patch, userInit)
			assertNoDuplicateContainerNames(t, &pod)

			require.Len(t, pod.Containers, 1)
			require.Equal(t, envoyContainerName, pod.Containers[0].Name)

			require.Len(t, pod.InitContainers, 2)
			require.Equal(t, "install-filter-foo", pod.InitContainers[0].Name)
			require.Equal(t, "alpine:3.11.3", pod.InitContainers[0].Image)

			shutdown := pod.InitContainers[1]
			require.Equal(t, shutdownManagerContainerName, shutdown.Name)
			require.Equal(t, "custom-shutdown:v1", shutdown.Image)
			require.NotNil(t, shutdown.RestartPolicy)
			require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
			// JSONMerge replaces the containers entry outright: fields the
			// user did not specify are not inherited from the rendered
			// container.
			require.Empty(t, shutdown.Command)
		})

		// Deployment and DaemonSet with a user-configured init container in
		// the JSONMerge patch itself (without shutdown-manager).
		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind+" patch initContainers", func(t *testing.T) {
				patch := &egv1a1.KubernetesPatchSpec{
					Type: new(egv1a1.JSONMerge),
					Value: apiextensionsv1.JSON{
						Raw: []byte(`{
							"spec":{
								"template":{
									"spec":{
										"initContainers":[{
											"name":"custom-init",
											"image":"busybox:latest"
										}],
										"containers":[
											{
												"name":"envoy",
												"image":"custom-envoy:v1"
											},
											{
												"name":"shutdown-manager",
												"image":"custom-shutdown:v1",
												"restartPolicy":null
											}
										]
									}
								}
							}
						}`),
					},
				}

				pod := renderPod(t, kind, patch)
				assertNoDuplicateContainerNames(t, &pod)

				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)

				require.Len(t, pod.InitContainers, 2)
				require.Equal(t, "custom-init", pod.InitContainers[0].Name)
				require.Equal(t, "busybox:latest", pod.InitContainers[0].Image)

				shutdown := pod.InitContainers[1]
				require.Equal(t, shutdownManagerContainerName, shutdown.Name)
				require.Equal(t, "custom-shutdown:v1", shutdown.Image)
				require.NotNil(t, shutdown.RestartPolicy)
				require.Equal(t, corev1.ContainerRestartPolicyAlways, *shutdown.RestartPolicy)
				// JSONMerge replaces the containers entry outright: fields
				// the user did not specify are not inherited from the
				// rendered container.
				require.Empty(t, shutdown.Command)
			})
		}
	})

	t.Run("JSONMerge keeps user initContainers shutdown-manager and drops containers entry", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.JSONMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"initContainers":[{
									"name":"shutdown-manager",
									"image":"init-shutdown:v2",
									"restartPolicy":"Always"
								}],
								"containers":[
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"legacy-shutdown:v1"
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				assertNoDuplicateContainerNames(t, &pod)

				require.Len(t, pod.Containers, 1)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Len(t, pod.InitContainers, 1)
				require.Equal(t, shutdownManagerContainerName, pod.InitContainers[0].Name)
				require.Equal(t, "init-shutdown:v2", pod.InitContainers[0].Image)
			})
		}
	})

	t.Run("strategic merge removing native sidecar keeps legacy shutdown-manager defaults", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			podSpecKV string
			userInit  []corev1.Container
		}{
			{name: "initContainers null", podSpecKV: `"initContainers":null`},
			{name: "initContainers list-level replace", podSpecKV: `"initContainers":[{"$patch":"replace"}]`},
			{
				name:      "initContainers list-level replace with other init container",
				podSpecKV: `"initContainers":[{"$patch":"replace"},{"name":"custom-init","image":"busybox:latest"}]`,
			},
			{
				name:      "initContainers replace marker with a container name",
				podSpecKV: `"initContainers":[{"name":"custom-init","$patch":"replace"},{"name":"custom-init","image":"busybox:latest"}]`,
			},
			{
				name:      "initContainers null with user init container",
				podSpecKV: `"initContainers":null`,
				userInit:  []corev1.Container{{Name: "install-filter-foo", Image: "alpine:3.11.3"}},
			},
			{name: "retainKeys without initContainers", podSpecKV: `"$retainKeys":["containers","volumes"]`},
			{name: "initContainers named delete", podSpecKV: `"initContainers":[{"name":"shutdown-manager","$patch":"delete"}]`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rawPatch := `{"spec":{"template":{"spec":{
					` + tc.podSpecKV + `,
					"containers":[{
						"name":"shutdown-manager",
						"resources":{"requests":{"cpu":"50m"}}
					}]
				}}}}`
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						if kind == "DaemonSet" && len(tc.userInit) > 0 {
							t.Skip("user init containers are configured on the Deployment spec only")
						}
						patch := &egv1a1.KubernetesPatchSpec{
							Type:  new(egv1a1.StrategicMerge),
							Value: apiextensionsv1.JSON{Raw: []byte(rawPatch)},
						}
						pod := renderPodWithInit(t, kind, patch, tc.userInit)
						assertNoDuplicateContainerNames(t, &pod)
						require.Equal(t, rawPatch, string(patch.Value.Raw))

						require.False(t, slices.ContainsFunc(pod.InitContainers, func(c corev1.Container) bool {
							return c.Name == shutdownManagerContainerName
						}))
						require.Len(t, pod.Containers, 2)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						shutdown := pod.Containers[1]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.Equal(t, egv1a1.DefaultShutdownManagerImage, shutdown.Image)
						require.Nil(t, shutdown.RestartPolicy)
						require.NotNil(t, shutdown.Lifecycle)
						require.NotNil(t, shutdown.Lifecycle.PreStop)
						require.NotNil(t, shutdown.ReadinessProbe)
						require.Equal(t, resource.MustParse("50m"), shutdown.Resources.Requests[corev1.ResourceCPU])
					})
				}
			})
		}
	})

	t.Run("JSONMerge replacing initContainers keeps legacy shutdown-manager", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			initList string
			wantInit []string
		}{
			{name: "setup init container only", initList: `[{"name":"setup","image":"busybox:latest"}]`, wantInit: []string{"setup"}},
			{name: "initContainers null", initList: `null`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				patch := &egv1a1.KubernetesPatchSpec{
					Type:  new(egv1a1.JSONMerge),
					Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":{"initContainers":` + tc.initList + `}}}}`)},
				}
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						pod := renderPod(t, kind, patch)
						assertNoDuplicateContainerNames(t, &pod)

						gotInit := make([]string, 0, len(pod.InitContainers))
						for _, c := range pod.InitContainers {
							gotInit = append(gotInit, c.Name)
						}
						require.Equal(t, append([]string{}, tc.wantInit...), gotInit)
						require.Len(t, pod.Containers, 2)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						shutdown := pod.Containers[1]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.Equal(t, egv1a1.DefaultShutdownManagerImage, shutdown.Image)
						require.Nil(t, shutdown.RestartPolicy)
						require.NotNil(t, shutdown.Lifecycle)
						require.NotNil(t, shutdown.Lifecycle.PreStop)
					})
				}
			})
		}
	})

	t.Run("StrategicMerge removing the native sidecar keeps legacy shutdown-manager", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			podSpec  string
			wantInit []string
		}{
			{name: "initContainers null", podSpec: `{"initContainers":null}`},
			{name: "list-level replace", podSpec: `{"initContainers":[{"$patch":"replace"},{"name":"setup","image":"busybox:latest"}]}`, wantInit: []string{"setup"}},
			{name: "named delete", podSpec: `{"initContainers":[{"name":"shutdown-manager","$patch":"delete"}]}`},
			{name: "initContainers null with envoy edit", podSpec: `{"initContainers":null,"containers":[{"name":"envoy","image":"custom-envoy:v1"}]}`},
			{name: "list-level replace with envoy edit", podSpec: `{"initContainers":[{"$patch":"replace"},{"name":"setup","image":"busybox:latest"}],"containers":[{"name":"envoy","resources":{"limits":{"cpu":"2"}}}]}`, wantInit: []string{"setup"}},
			{name: "named delete with envoy edit", podSpec: `{"initContainers":[{"name":"shutdown-manager","$patch":"delete"}],"containers":[{"name":"envoy","image":"custom-envoy:v1"}]}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				patch := &egv1a1.KubernetesPatchSpec{
					Type:  new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":` + tc.podSpec + `}}}`)},
				}
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						pod := renderPod(t, kind, patch)
						assertNoDuplicateContainerNames(t, &pod)

						gotInit := make([]string, 0, len(pod.InitContainers))
						for _, c := range pod.InitContainers {
							gotInit = append(gotInit, c.Name)
						}
						require.Equal(t, append([]string{}, tc.wantInit...), gotInit)
						require.Len(t, pod.Containers, 2)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						shutdown := pod.Containers[1]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.Equal(t, egv1a1.DefaultShutdownManagerImage, shutdown.Image)
						require.Nil(t, shutdown.RestartPolicy)
						require.NotNil(t, shutdown.Lifecycle)
						require.NotNil(t, shutdown.Lifecycle.PreStop)
					})
				}
			})
		}
	})

	t.Run("StrategicMerge deleting and re-adding shutdown-manager keeps one native sidecar", func(t *testing.T) {
		const replacement = `{"name":"shutdown-manager","image":"custom-shutdown:v1","restartPolicy":"Always","readinessProbe":{"tcpSocket":{"port":19002}}}`
		const marker = `{"name":"shutdown-manager","$patch":"delete"}`
		for _, tc := range []struct {
			name       string
			podSpec    string
			wantCPUReq string
		}{
			{name: "initContainers only", podSpec: `{"initContainers":[` + marker + `,` + replacement + `]}`},
			{name: "initContainers marker last", podSpec: `{"initContainers":[` + replacement + `,` + marker + `]}`},
			{name: "initContainers with envoy edit", podSpec: `{"initContainers":[` + marker + `,` + replacement + `],"containers":[{"name":"envoy","image":"custom-envoy:v1"}]}`},
			{
				name:       "initContainers with shutdown-manager edit",
				podSpec:    `{"initContainers":[` + marker + `,` + replacement + `],"containers":[{"name":"shutdown-manager","resources":{"requests":{"cpu":"150m"}}}]}`,
				wantCPUReq: "150m",
			},
			{name: "replaced containers", podSpec: `{"containers":[{"$patch":"replace"},{"name":"envoy","image":"custom-envoy:v1"},` + replacement + `,` + marker + `]}`},
			{name: "replaced containers marker first", podSpec: `{"containers":[{"$patch":"replace"},` + marker + `,{"name":"envoy","image":"custom-envoy:v1"},` + replacement + `]}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				patch := &egv1a1.KubernetesPatchSpec{
					Type:  new(egv1a1.StrategicMerge),
					Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":` + tc.podSpec + `}}}`)},
				}
				for _, kind := range []string{"Deployment", "DaemonSet"} {
					t.Run(kind, func(t *testing.T) {
						pod := renderPod(t, kind, patch)
						assertNoDuplicateContainerNames(t, &pod)

						require.Len(t, pod.Containers, 1)
						require.Equal(t, envoyContainerName, pod.Containers[0].Name)
						require.Len(t, pod.InitContainers, 1)
						shutdown := pod.InitContainers[0]
						require.Equal(t, shutdownManagerContainerName, shutdown.Name)
						require.Equal(t, "custom-shutdown:v1", shutdown.Image)
						require.Equal(t, new(corev1.ContainerRestartPolicyAlways), shutdown.RestartPolicy)
						require.NotNil(t, shutdown.ReadinessProbe)
						require.NotNil(t, shutdown.ReadinessProbe.TCPSocket)
						require.Nil(t, shutdown.ReadinessProbe.HTTPGet)
						if tc.wantCPUReq != "" {
							require.Equal(t, resource.MustParse(tc.wantCPUReq), shutdown.Resources.Requests[corev1.ResourceCPU])
						}
					})
				}
			})
		}
	})

	t.Run("StrategicMerge env replace marker with a name replaces the generated env", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":{"containers":[
				{"name":"shutdown-manager","env":[{"name":"A","$patch":"replace"},{"name":"A","value":"a1"}]},
				{"name":"shutdown-manager","env":[{"name":"A","value":"a2"}]}
			]}}}}`)},
		}
		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				require.Len(t, pod.InitContainers, 1)
				require.Equal(t, []corev1.EnvVar{{Name: "A", Value: "a2"}}, pod.InitContainers[0].Env)
			})
		}
	})

	t.Run("StrategicMerge adding an init container keeps native sidecar", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type:  new(egv1a1.StrategicMerge),
			Value: apiextensionsv1.JSON{Raw: []byte(`{"spec":{"template":{"spec":{"initContainers":[{"name":"setup","image":"busybox:latest"}]}}}}`)},
		}
		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				assertNoDuplicateContainerNames(t, &pod)
				require.Len(t, pod.Containers, 1)
				require.True(t, slices.ContainsFunc(pod.InitContainers, func(c corev1.Container) bool {
					return c.Name == shutdownManagerContainerName && c.RestartPolicy != nil
				}))
			})
		}
	})

	t.Run("JSONMerge leaves patch unchanged when initContainers is null", func(t *testing.T) {
		patch := &egv1a1.KubernetesPatchSpec{
			Type: new(egv1a1.JSONMerge),
			Value: apiextensionsv1.JSON{
				Raw: []byte(`{
					"spec":{
						"template":{
							"spec":{
								"initContainers":null,
								"containers":[
									{
										"name":"envoy",
										"image":"custom-envoy:v1"
									},
									{
										"name":"shutdown-manager",
										"image":"legacy-shutdown:v1"
									}
								]
							}
						}
					}
				}`),
			},
		}

		for _, kind := range []string{"Deployment", "DaemonSet"} {
			t.Run(kind, func(t *testing.T) {
				pod := renderPod(t, kind, patch)
				assertNoDuplicateContainerNames(t, &pod)

				require.Empty(t, pod.InitContainers)
				require.Len(t, pod.Containers, 2)
				require.Equal(t, envoyContainerName, pod.Containers[0].Name)
				require.Equal(t, shutdownManagerContainerName, pod.Containers[1].Name)
				require.Equal(t, "legacy-shutdown:v1", pod.Containers[1].Image)
			})
		}
	})
}

func TestComposeSetElementOrderMatchesSequentialStrategicMerge(t *testing.T) {
	containers := map[string]corev1.Container{
		"empty env": {
			Name: shutdownManagerContainerName,
		},
		"default env": {
			Name: shutdownManagerContainerName,
			Env:  expectedContainerEnv(nil),
		},
	}

	cases := []struct {
		name              string
		base              string
		override          string
		extra             []string
		wantOrder         []string            // expected leading env var names for all targets when non-nil
		wantOrderByTarget map[string][]string // optional per-target expected leading env var names
	}{
		{
			name:      "GOMEMLIMIT before LIMIT with later setElementOrder",
			base:      `{"name":"shutdown-manager","env":[{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"LIMIT"}],"env":[{"name":"LIMIT","value":"128MiB"}]}`,
			wantOrder: []string{"LIMIT", "GOMEMLIMIT"},
		},
		{
			name:      "earlier entry orders and later entry adds new env",
			base:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"A"}],"env":[{"name":"A","value":"a"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"name":"B","value":"b"}]}`,
			wantOrder: []string{"B", "A"},
		},
		{
			name:      "base-only item stays before shared key named by override",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"a"},{"name":"B","value":"b1"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"}],"env":[{"name":"B","value":"b2"}]}`,
			wantOrder: []string{"A", "B"},
		},
		{
			name:      "override reorders shared keys while preserving base-only lead",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"a"},{"name":"B","value":"b"},{"name":"C","value":"c"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"C"},{"name":"B"}]}`,
			wantOrder: []string{"A", "C", "B"},
		},
		{
			name:      "override reorders shared keys around middle base-only item",
			base:      `{"name":"shutdown-manager","env":[{"name":"B","value":"b"},{"name":"A","value":"a"},{"name":"C","value":"c"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"C"},{"name":"B"}]}`,
			wantOrder: []string{"A", "C", "B"},
		},
		{
			name:      "override prepends new key ahead of base-only item before shared key",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"a"},{"name":"B","value":"b"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"X"},{"name":"B"}],"env":[{"name":"X","value":"x"}]}`,
			wantOrder: []string{"X", "A", "B"},
		},
		{
			name:      "override inserts new key after shared key and before trailing base-only item",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"a"},{"name":"B","value":"b"},{"name":"C","value":"c"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"},{"name":"X"}],"env":[{"name":"X","value":"x"}]}`,
			wantOrder: []string{"A", "B", "X", "C"},
		},
		{
			name:      "both entries order against existing server env var",
			base:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"A"},{"name":"ENVOY_POD_NAME"}],"env":[{"name":"A","value":"a"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"C"},{"name":"ENVOY_POD_NAME"}],"env":[{"name":"C","value":"c"}]}`,
			wantOrder: []string{"C", "A"},
		},
		{
			name:      "base deletes key and adds B, override re-adds key with setElementOrder",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","$patch":"delete"},{"name":"B","value":"b"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"A"}],"env":[{"name":"A","value":"new"}]}`,
			wantOrder: []string{"A", "B"},
		},
		{
			name:      "base repeats a key and override orders a new env",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"first"},{"name":"A","value":"second"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"}],"env":[{"name":"B","value":"b"}]}`,
			wantOrder: []string{"B", "A"},
		},
		{
			name:      "base repeats a key with different fields and override orders it",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"first"},{"name":"A","value":null,"valueFrom":{"fieldRef":{"fieldPath":"metadata.name"}}}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"},{"name":"A"}],"env":[{"name":"B","value":"b"}]}`,
			wantOrder: []string{"B", "A"},
		},
		{
			name:     "repeated ports keep both protocols when an order follows",
			base:     `{"name":"shutdown-manager","ports":[{"containerPort":53,"protocol":"TCP"},{"containerPort":53,"protocol":"UDP"}]}`,
			override: `{"name":"shutdown-manager","$setElementOrder/ports":[{"containerPort":80}],"ports":[{"containerPort":80,"protocol":"TCP"}]}`,
		},
		{
			name:     "override edits a repeated port",
			base:     `{"name":"shutdown-manager","ports":[{"containerPort":53,"protocol":"TCP"},{"containerPort":53,"protocol":"UDP"}]}`,
			override: `{"name":"shutdown-manager","ports":[{"containerPort":53,"hostPort":5353}]}`,
		},
		{
			name:      "override edits a repeated env",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"first"},{"name":"A","value":"second"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"name":"A","value":"third"}]}`,
			wantOrder: []string{"A"},
		},
		{
			name:     "override edits a repeated env in a replaced list",
			base:     `{"name":"shutdown-manager","env":[{"$patch":"replace"},{"name":"A","value":"first"},{"name":"A","value":"second"}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"A","value":"third"}]}`,
		},
		{
			name:     "replaced env list repeats a key and override orders a new env",
			base:     `{"name":"shutdown-manager","env":[{"$patch":"replace"},{"name":"A","value":"first"},{"name":"A","value":"second"}]}`,
			override: `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"}],"env":[{"name":"B","value":"b"}]}`,
		},
		{
			name:      "base orders and override replaces env list",
			base:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"A"}],"env":[{"name":"A","value":"a"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"$patch":"replace"},{"name":"B","value":"b"}]}`,
			wantOrder: []string{"B"},
		},
		{
			name:      "GOMEMLIMIT before LIMIT without ordering directives",
			base:      `{"name":"shutdown-manager","env":[{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}`,
			wantOrder: []string{"LIMIT", "GOMEMLIMIT"},
		},
		{
			name:     "later empty setElementOrder appends new env",
			base:     `{"name":"shutdown-manager","env":[{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			override: `{"name":"shutdown-manager","$setElementOrder/env":[],"env":[{"name":"LIMIT","value":"128MiB"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env":   {"GOMEMLIMIT", "LIMIT"},
				"default env": {"GOMEMLIMIT", "ENVOY_POD_NAMESPACE", "ENVOY_POD_NAME", "ENVOY_SERVICE_ZONE", "LIMIT"},
			},
		},
		{
			name:      "earlier entry orders and later empty setElementOrder adds new env",
			base:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"},{"name":"A"}],"env":[{"name":"B","value":"b"},{"name":"A","value":"a"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[],"env":[{"name":"C","value":"c"}]}`,
			wantOrder: []string{"B", "A"},
		},
		{
			name:      "earlier entry orders and later empty setElementOrder has no env",
			base:      `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"B"},{"name":"A"}],"env":[{"name":"B","value":"b"},{"name":"A","value":"a"}]}`,
			override:  `{"name":"shutdown-manager","$setElementOrder/env":[]}`,
			wantOrder: []string{"B", "A"},
		},
		{
			name:      "plain lists keep base-only item before shared key",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"a"},{"name":"B","value":"b1"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"name":"X","value":"x"},{"name":"B","value":"b2"}]}`,
			wantOrder: []string{"X", "A", "B"},
		},
		{
			name:      "plain lists with override delete and new key",
			base:      `{"name":"shutdown-manager","env":[{"name":"A","value":"a"},{"name":"B","value":"b"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"name":"A","$patch":"delete"},{"name":"C","value":"c"}]}`,
			wantOrder: []string{"C", "B"},
		},
		{
			name:     "order-only directives without env field",
			base:     `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"ENVOY_SERVICE_ZONE"},{"name":"ENVOY_POD_NAMESPACE"}]}`,
			override: `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"ENVOY_POD_NAMESPACE"}]}`,
		},
		{
			name:     "rendered env var anchors earlier LIMIT before later GOMEMLIMIT",
			base:     `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAMESPACE"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env":   {"ENVOY_POD_NAMESPACE", "GOMEMLIMIT", "LIMIT"},
				"default env": {"LIMIT", "ENVOY_POD_NAMESPACE", "GOMEMLIMIT"},
			},
		},
		{
			name:     "rendered env var in override setElementOrder anchors earlier LIMIT before GOMEMLIMIT",
			base:     `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}`,
			override: `{"name":"shutdown-manager","$setElementOrder/env":[{"name":"ENVOY_POD_NAMESPACE"},{"name":"GOMEMLIMIT"}],"env":[{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env":   {"GOMEMLIMIT", "LIMIT"},
				"default env": {"LIMIT", "ENVOY_POD_NAMESPACE", "GOMEMLIMIT"},
			},
		},
		{
			name:     "deleting rendered anchor emits setElementOrder to preserve middle rendered env var",
			base:     `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAME"},{"name":"A","value":"a"}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAME","$patch":"delete"},{"name":"B","value":"b"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env":   {"B", "A"},
				"default env": {"B", "ENVOY_POD_NAMESPACE", "A", "ENVOY_SERVICE_ZONE"},
			},
		},
		{
			name:     "three entries accumulate rendered order across merges",
			base:     `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAMESPACE"},{"name":"HALF","value":"$(LIMIT)"}]}`,
			extra: []string{
				`{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAME"},{"name":"GOMEMLIMIT","value":"$(HALF)"}]}`,
			},
			wantOrderByTarget: map[string][]string{
				"empty env":   {"ENVOY_POD_NAME", "GOMEMLIMIT", "ENVOY_POD_NAMESPACE", "HALF", "LIMIT"},
				"default env": {"LIMIT", "ENVOY_POD_NAMESPACE", "HALF", "ENVOY_POD_NAME", "GOMEMLIMIT", "ENVOY_SERVICE_ZONE"},
			},
		},
		{
			name:     "three entries accumulate emitted setElementOrder after deleting rendered anchor",
			base:     `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAME"},{"name":"LIMIT","value":"128MiB"}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAME","$patch":"delete"},{"name":"FIRST","value":"1"}]}`,
			extra: []string{
				`{"name":"shutdown-manager","env":[{"name":"ENVOY_SERVICE_ZONE"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			},
			wantOrderByTarget: map[string][]string{
				"empty env":   {"ENVOY_SERVICE_ZONE", "GOMEMLIMIT", "FIRST", "LIMIT"},
				"default env": {"FIRST", "ENVOY_POD_NAMESPACE", "LIMIT", "ENVOY_SERVICE_ZONE", "GOMEMLIMIT"},
			},
		},
		{
			name:      "base list-level replace drops rendered env before override",
			base:      `{"name":"shutdown-manager","env":[{"$patch":"replace"},{"name":"LIMIT","value":"128MiB"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAMESPACE"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			wantOrder: []string{"ENVOY_POD_NAMESPACE", "GOMEMLIMIT", "LIMIT"},
		},
		{
			name:     "trailing delete in override keeps the re-added LIMIT before GOMEMLIMIT",
			base:     `{"name":"shutdown-manager","env":[{"name":"A","value":"a"}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"},{"name":"LIMIT","$patch":"delete"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env": {"LIMIT", "GOMEMLIMIT", "A"},
			},
		},
		{
			name:     "trailing delete in override drops the fields base set on LIMIT",
			base:     `{"name":"shutdown-manager","env":[{"name":"LIMIT","valueFrom":{"fieldRef":{"fieldPath":"metadata.name"}}}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"},{"name":"LIMIT","$patch":"delete"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env": {"LIMIT", "GOMEMLIMIT"},
			},
		},
		{
			name:     "trailing delete in base lets override merge into the re-added LIMIT",
			base:     `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"},{"name":"LIMIT","$patch":"delete"}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"LIMIT"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env": {"LIMIT", "GOMEMLIMIT"},
			},
		},
		{
			name:      "override delete removes every duplicate base entry for the key",
			base:      `{"name":"shutdown-manager","env":[{"name":"EXTRA","value":"1"},{"name":"EXTRA","value":"2"},{"name":"KEEP","value":"k"}]}`,
			override:  `{"name":"shutdown-manager","env":[{"name":"EXTRA","$patch":"delete"}]}`,
			wantOrder: []string{"KEEP"},
		},
		{
			name:     "override delete and re-add drops the fields of every duplicate base entry",
			base:     `{"name":"shutdown-manager","env":[{"name":"EXTRA","value":"1"},{"name":"EXTRA","valueFrom":{"fieldRef":{"fieldPath":"metadata.name"}}}]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"EXTRA","value":"3"},{"name":"EXTRA","$patch":"delete"}]}`,
			wantOrderByTarget: map[string][]string{
				"empty env": {"EXTRA"},
			},
		},
		{
			name:     "base null drops rendered env across three entries",
			base:     `{"name":"shutdown-manager","env":null}`,
			override: `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}`,
			extra: []string{
				`{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAMESPACE"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			},
			wantOrder: []string{"ENVOY_POD_NAMESPACE", "GOMEMLIMIT", "LIMIT"},
		},
		{
			name:     "base retainKeys without env drops rendered env across three entries",
			base:     `{"name":"shutdown-manager","$retainKeys":["name"]}`,
			override: `{"name":"shutdown-manager","env":[{"name":"LIMIT","value":"128MiB"}]}`,
			extra: []string{
				`{"name":"shutdown-manager","env":[{"name":"ENVOY_POD_NAMESPACE"},{"name":"GOMEMLIMIT","value":"$(LIMIT)"}]}`,
			},
			wantOrder: []string{"ENVOY_POD_NAMESPACE", "GOMEMLIMIT", "LIMIT"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawEntries := append([]string{tc.base, tc.override}, tc.extra...)
			entryMaps := make([]map[string]any, len(rawEntries))
			for i, raw := range rawEntries {
				// Decode numbers as the renderer does, so port keys compare equal.
				decoded, err := decodeJSONValue(json.RawMessage(raw))
				require.NoError(t, err)
				entryMaps[i] = decoded.(map[string]any)
			}

			for targetName, target := range containers {
				t.Run(targetName, func(t *testing.T) {
					composed := entryMaps[0]
					for _, next := range entryMaps[1:] {
						composed = mergeContainerPatchEntry(composed, next, &target)
					}
					composedPatch, err := json.Marshal(composed)
					require.NoError(t, err)

					origJSON, err := json.Marshal(target)
					require.NoError(t, err)

					seqJSON := origJSON
					for _, raw := range rawEntries {
						seqJSON, err = strategicpatch.StrategicMergePatch(seqJSON, []byte(raw), corev1.Container{})
						require.NoError(t, err)
					}

					compJSON, err := strategicpatch.StrategicMergePatch(origJSON, composedPatch, corev1.Container{})
					require.NoError(t, err)

					var want, got corev1.Container
					require.NoError(t, json.Unmarshal(seqJSON, &want))
					require.NoError(t, json.Unmarshal(compJSON, &got))
					require.Equal(t, want.Env, got.Env)
					require.Equal(t, want.Ports, got.Ports)

					wantOrder := tc.wantOrder
					if perTarget, ok := tc.wantOrderByTarget[targetName]; ok {
						wantOrder = perTarget
					}
					if len(wantOrder) > 0 {
						require.GreaterOrEqual(t, len(got.Env), len(wantOrder))
						gotNames := make([]string, len(wantOrder))
						for i := range wantOrder {
							gotNames[i] = got.Env[i].Name
						}
						require.Equal(t, wantOrder, gotNames)
					}
				})
			}
		})
	}

	t.Run("nil rendered target keeps base-only behavior", func(t *testing.T) {
		var baseMap, overrideMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(`{"name":"shutdown-manager","$setElementOrder/env":[{"name":"A"},{"name":"ENVOY_POD_NAME"}],"env":[{"name":"A","value":"a"}]}`), &baseMap))
		require.NoError(t, json.Unmarshal([]byte(`{"name":"shutdown-manager","$setElementOrder/env":[{"name":"C"},{"name":"ENVOY_POD_NAME"}],"env":[{"name":"C","value":"c"}]}`), &overrideMap))

		composed := mergeContainerPatchEntry(baseMap, overrideMap, nil)
		require.Equal(t, []any{
			map[string]any{"name": "C"},
			map[string]any{"name": "A"},
			map[string]any{"name": "ENVOY_POD_NAME"},
		}, composed["$setElementOrder/env"])
	})

	t.Run("non-env merge-keyed list uses rendered order", func(t *testing.T) {
		target := corev1.Container{
			Name: shutdownManagerContainerName,
			VolumeMounts: []corev1.VolumeMount{
				{Name: "shutdown-manager-tmp", MountPath: "/tmp"},
			},
		}
		rawEntries := []string{
			`{"name":"shutdown-manager","volumeMounts":[{"name":"first","mountPath":"/first"}]}`,
			`{"name":"shutdown-manager","volumeMounts":[{"mountPath":"/tmp"},{"name":"second","mountPath":"/second"}]}`,
		}
		var baseMap, overrideMap map[string]any
		require.NoError(t, json.Unmarshal([]byte(rawEntries[0]), &baseMap))
		require.NoError(t, json.Unmarshal([]byte(rawEntries[1]), &overrideMap))

		composed := mergeContainerPatchEntry(baseMap, overrideMap, &target)
		composedPatch, err := json.Marshal(composed)
		require.NoError(t, err)

		origJSON, err := json.Marshal(target)
		require.NoError(t, err)

		seqJSON := origJSON
		for _, raw := range rawEntries {
			seqJSON, err = strategicpatch.StrategicMergePatch(seqJSON, []byte(raw), corev1.Container{})
			require.NoError(t, err)
		}
		compJSON, err := strategicpatch.StrategicMergePatch(origJSON, composedPatch, corev1.Container{})
		require.NoError(t, err)

		var want, got corev1.Container
		require.NoError(t, json.Unmarshal(seqJSON, &want))
		require.NoError(t, json.Unmarshal(compJSON, &got))
		require.Equal(t, want.VolumeMounts, got.VolumeMounts)
		require.Equal(t, []string{"/first", "/tmp", "/second"}, []string{
			got.VolumeMounts[0].MountPath,
			got.VolumeMounts[1].MountPath,
			got.VolumeMounts[2].MountPath,
		})
	})
}

func TestMergeContainerPatchEntryPatchDirectives(t *testing.T) {
	target := corev1.Container{
		Name: shutdownManagerContainerName,
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path: "/readyz",
					Port: intstr.FromInt32(19001),
				},
			},
			InitialDelaySeconds: 5,
		},
	}
	origJSON, err := json.Marshal(target)
	require.NoError(t, err)

	cases := []struct {
		name          string
		base          string
		override      string
		wantErrSubstr string
		checkComposed func(t *testing.T, composed map[string]any)
		checkProbe    func(t *testing.T, probe *corev1.Probe)
	}{
		{
			// k8s.io/apimachinery/pkg/util/strategicpatch only accepts "$patch": "replace"
			// and "$patch": "delete" on maps (rejecting "$patch": "merge" with
			// ErrBadPatchType). Keeping earlier fields such as httpGet: null alongside
			// "$patch": "merge" ensures only replace/delete discard accumulated fields
			// while matching sequential strategicpatch error behavior.
			name:          "probe httpGet null followed by $patch merge keeps earlier fields and matches sequential rejection",
			base:          `{"name":"shutdown-manager","readinessProbe":{"httpGet":null}}`,
			override:      `{"name":"shutdown-manager","readinessProbe":{"$patch":"merge","tcpSocket":{"port":19002}}}`,
			wantErrSubstr: "unknown patch type: merge",
			checkComposed: func(t *testing.T, composed map[string]any) {
				probe, ok := composed["readinessProbe"].(map[string]any)
				require.True(t, ok)
				val, hasHTTPGet := probe["httpGet"]
				require.True(t, hasHTTPGet)
				require.Nil(t, val)
				require.Equal(t, "merge", probe["$patch"])
				require.Equal(t, map[string]any{"port": float64(19002)}, probe["tcpSocket"])
			},
		},
		{
			name:     "probe httpGet null followed by plain tcpSocket merge yields tcp-only probe",
			base:     `{"name":"shutdown-manager","readinessProbe":{"httpGet":null}}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"tcpSocket":{"port":19002}}}`,
			checkProbe: func(t *testing.T, probe *corev1.Probe) {
				require.NotNil(t, probe)
				require.Nil(t, probe.HTTPGet)
				require.NotNil(t, probe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), probe.TCPSocket.Port)
				require.Equal(t, int32(5), probe.InitialDelaySeconds)
			},
		},
		{
			name:     "probe httpGet null followed by $patch replace still replaces",
			base:     `{"name":"shutdown-manager","readinessProbe":{"httpGet":null,"timeoutSeconds":7}}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"$patch":"replace","tcpSocket":{"port":19002}}}`,
			checkComposed: func(t *testing.T, composed map[string]any) {
				probe, ok := composed["readinessProbe"].(map[string]any)
				require.True(t, ok)
				_, hasHTTPGet := probe["httpGet"]
				require.False(t, hasHTTPGet)
				_, hasTimeout := probe["timeoutSeconds"]
				require.False(t, hasTimeout)
				require.Equal(t, "replace", probe["$patch"])
			},
			checkProbe: func(t *testing.T, probe *corev1.Probe) {
				require.NotNil(t, probe)
				require.Nil(t, probe.HTTPGet)
				require.NotNil(t, probe.TCPSocket)
				require.Equal(t, intstr.FromInt32(19002), probe.TCPSocket.Port)
				require.Zero(t, probe.InitialDelaySeconds)
				require.Zero(t, probe.TimeoutSeconds)
			},
		},
		{
			name:     "probe httpGet null followed by $patch delete still deletes",
			base:     `{"name":"shutdown-manager","readinessProbe":{"httpGet":null,"timeoutSeconds":7}}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"$patch":"delete"}}`,
			checkProbe: func(t *testing.T, probe *corev1.Probe) {
				require.Equal(t, &corev1.Probe{}, probe)
			},
		},
		{
			name:     "probe null followed by $patch delete stays absent",
			base:     `{"name":"shutdown-manager","readinessProbe":null}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"$patch":"delete"}}`,
			checkProbe: func(t *testing.T, probe *corev1.Probe) {
				require.Nil(t, probe)
			},
		},
		{
			name:     "probe $patch delete followed by tcpSocket yields tcp-only probe",
			base:     `{"name":"shutdown-manager","readinessProbe":{"$patch":"delete"}}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"tcpSocket":{"port":19002}}}`,
			checkProbe: func(t *testing.T, probe *corev1.Probe) {
				require.NotNil(t, probe)
				require.Nil(t, probe.HTTPGet)
				require.NotNil(t, probe.TCPSocket)
				require.Zero(t, probe.InitialDelaySeconds)
			},
		},
		{
			// Strategic merge turns a nested $patch: delete into an empty map,
			// not a removed field, so httpGet stays set in both results.
			name:     "probe $patch replace followed by nested httpGet delete",
			base:     `{"name":"shutdown-manager","readinessProbe":{"$patch":"replace","httpGet":{"path":"/healthz","port":19002}}}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"httpGet":{"$patch":"delete"},"tcpSocket":{"port":19002}}}`,
			checkProbe: func(t *testing.T, probe *corev1.Probe) {
				require.NotNil(t, probe)
				require.Equal(t, &corev1.HTTPGetAction{}, probe.HTTPGet)
				require.NotNil(t, probe.TCPSocket)
			},
		},
		{
			name:     "probe $patch replace followed by httpGet null yields tcp-only probe",
			base:     `{"name":"shutdown-manager","readinessProbe":{"$patch":"replace","httpGet":{"path":"/healthz","port":19002}}}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"httpGet":null,"tcpSocket":{"port":19002}}}`,
			checkProbe: func(t *testing.T, probe *corev1.Probe) {
				require.NotNil(t, probe)
				require.Nil(t, probe.HTTPGet)
				require.NotNil(t, probe.TCPSocket)
			},
		},
		{
			name:          "container-level $patch merge keeps earlier fields and matches sequential rejection",
			base:          `{"name":"shutdown-manager","readinessProbe":{"httpGet":null}}`,
			override:      `{"name":"shutdown-manager","$patch":"merge","image":"custom:v1"}`,
			wantErrSubstr: "unknown patch type: merge",
			checkComposed: func(t *testing.T, composed map[string]any) {
				require.Equal(t, "merge", composed["$patch"])
				require.Equal(t, "custom:v1", composed["image"])
				probe, ok := composed["readinessProbe"].(map[string]any)
				require.True(t, ok)
				val, hasHTTPGet := probe["httpGet"]
				require.True(t, hasHTTPGet)
				require.Nil(t, val)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var baseMap, overrideMap map[string]any
			require.NoError(t, json.Unmarshal([]byte(tc.base), &baseMap))
			require.NoError(t, json.Unmarshal([]byte(tc.override), &overrideMap))

			composed := mergeContainerPatchEntry(baseMap, overrideMap, &target)
			if tc.checkComposed != nil {
				tc.checkComposed(t, composed)
			}

			composedPatch, err := json.Marshal(composed)
			require.NoError(t, err)

			seqJSON, seqErr := strategicpatch.StrategicMergePatch(origJSON, []byte(tc.base), corev1.Container{})
			require.NoError(t, seqErr)
			seqJSON, seqErr = strategicpatch.StrategicMergePatch(seqJSON, []byte(tc.override), corev1.Container{})

			compJSON, compErr := strategicpatch.StrategicMergePatch(origJSON, composedPatch, corev1.Container{})

			if tc.wantErrSubstr != "" {
				require.ErrorContains(t, seqErr, tc.wantErrSubstr)
				require.ErrorContains(t, compErr, tc.wantErrSubstr)
				return
			}

			require.NoError(t, seqErr)
			require.NoError(t, compErr)

			var want, got corev1.Container
			require.NoError(t, json.Unmarshal(seqJSON, &want))
			require.NoError(t, json.Unmarshal(compJSON, &got))
			require.Equal(t, want, got)
			if tc.checkProbe != nil {
				tc.checkProbe(t, got.ReadinessProbe)
			}
		})
	}
}

func TestMergeContainerPatchEntryNullThenListMatchesSequentialStrategicMerge(t *testing.T) {
	target := corev1.Container{
		Name:         shutdownManagerContainerName,
		Env:          []corev1.EnvVar{{Name: "GENERATED", Value: "1"}},
		VolumeMounts: []corev1.VolumeMount{{Name: "shutdown-manager-tmp", MountPath: "/tmp"}},
		EnvFrom: []corev1.EnvFromSource{{
			ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "generated-env"}},
		}},
		ReadinessProbe: &corev1.Probe{
			ProbeHandler: corev1.ProbeHandler{
				HTTPGet: &corev1.HTTPGetAction{
					Path:        "/readyz",
					Port:        intstr.FromInt32(19001),
					HTTPHeaders: []corev1.HTTPHeader{{Name: "X-Generated", Value: "1"}},
				},
			},
		},
	}
	origJSON, err := json.Marshal(target)
	require.NoError(t, err)

	cases := []struct {
		name     string
		base     string
		override string
		check    func(t *testing.T, composed map[string]any, got corev1.Container)
	}{
		{
			name:     "atomic envFrom list gets no replace directive element",
			base:     `{"name":"shutdown-manager","envFrom":null}`,
			override: `{"name":"shutdown-manager","envFrom":[{"configMapRef":{"name":"shutdown-env"}}]}`,
			check: func(t *testing.T, composed map[string]any, got corev1.Container) {
				require.Equal(t, []any{map[string]any{"configMapRef": map[string]any{"name": "shutdown-env"}}}, composed["envFrom"])
				require.Len(t, got.EnvFrom, 1)
				require.NotNil(t, got.EnvFrom[0].ConfigMapRef)
				require.Equal(t, "shutdown-env", got.EnvFrom[0].ConfigMapRef.Name)
			},
		},
		{
			name:     "nested atomic httpHeaders list gets no replace directive element",
			base:     `{"name":"shutdown-manager","readinessProbe":{"httpGet":{"httpHeaders":null}}}`,
			override: `{"name":"shutdown-manager","readinessProbe":{"httpGet":{"httpHeaders":[{"name":"X-Custom","value":"2"}]}}}`,
			check: func(t *testing.T, _ map[string]any, got corev1.Container) {
				require.Equal(t, []corev1.HTTPHeader{{Name: "X-Custom", Value: "2"}}, got.ReadinessProbe.HTTPGet.HTTPHeaders)
			},
		},
		{
			name:     "merge-keyed env list still drops generated entries",
			base:     `{"name":"shutdown-manager","env":null}`,
			override: `{"name":"shutdown-manager","env":[{"name":"CUSTOM","value":"2"}]}`,
			check: func(t *testing.T, _ map[string]any, got corev1.Container) {
				require.Equal(t, []corev1.EnvVar{{Name: "CUSTOM", Value: "2"}}, got.Env)
			},
		},
		{
			name:     "empty merge-keyed env list still drops generated entries",
			base:     `{"name":"shutdown-manager","env":null}`,
			override: `{"name":"shutdown-manager","env":[]}`,
			check: func(t *testing.T, composed map[string]any, got corev1.Container) {
				require.Equal(t, []any{map[string]any{"$patch": "replace"}}, composed["env"])
				require.Empty(t, got.Env)
			},
		},
		{
			name:     "empty merge-keyed volumeMounts list still drops generated mounts",
			base:     `{"name":"shutdown-manager","volumeMounts":null}`,
			override: `{"name":"shutdown-manager","volumeMounts":[]}`,
			check: func(t *testing.T, _ map[string]any, got corev1.Container) {
				require.Empty(t, got.VolumeMounts)
			},
		},
		{
			name:     "keyed volumeMounts delete after null is not mistaken for a list directive",
			base:     `{"name":"shutdown-manager","volumeMounts":null}`,
			override: `{"name":"shutdown-manager","volumeMounts":[{"mountPath":"/old","$patch":"delete"},{"name":"custom","mountPath":"/custom"}]}`,
			check: func(t *testing.T, composed map[string]any, got corev1.Container) {
				mounts, ok := composed["volumeMounts"].([]any)
				require.True(t, ok)
				require.Equal(t, map[string]any{"$patch": "replace"}, mounts[0])
				require.Equal(t, []corev1.VolumeMount{{Name: "custom", MountPath: "/custom"}}, got.VolumeMounts)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var baseMap, overrideMap map[string]any
			require.NoError(t, json.Unmarshal([]byte(tc.base), &baseMap))
			require.NoError(t, json.Unmarshal([]byte(tc.override), &overrideMap))

			composed := mergeContainerPatchEntry(baseMap, overrideMap, &target)
			composedPatch, err := json.Marshal(composed)
			require.NoError(t, err)

			seqJSON, err := strategicpatch.StrategicMergePatch(origJSON, []byte(tc.base), corev1.Container{})
			require.NoError(t, err)
			seqJSON, err = strategicpatch.StrategicMergePatch(seqJSON, []byte(tc.override), corev1.Container{})
			require.NoError(t, err)
			compJSON, err := strategicpatch.StrategicMergePatch(origJSON, composedPatch, corev1.Container{})
			require.NoError(t, err)

			var want, got corev1.Container
			require.NoError(t, json.Unmarshal(seqJSON, &want))
			require.NoError(t, json.Unmarshal(compJSON, &got))
			require.Equal(t, want, got)
			tc.check(t, composed, got)
		})
	}
}

func TestGatewayNamespaceModePatchServiceAccount(t *testing.T) {
	saPatch := &egv1a1.KubernetesPatchSpec{
		Type: new(egv1a1.StrategicMerge),
		Value: apiextensionsv1.JSON{
			Raw: []byte(`{"spec":{"template":{"spec":{"serviceAccountName":"patched"}}}}`),
		},
	}

	for _, tc := range []struct {
		name     string
		provider *egv1a1.EnvoyProxyKubernetesProvider
		render   func(r *ResourceRender) (*corev1.PodSpec, error)
	}{
		{
			name:     "deployment",
			provider: &egv1a1.EnvoyProxyKubernetesProvider{EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{Patch: saPatch}},
			render: func(r *ResourceRender) (*corev1.PodSpec, error) {
				deployment, err := r.Deployment()
				if err != nil {
					return nil, err
				}
				return &deployment.Spec.Template.Spec, nil
			},
		},
		{
			name:     "daemonset",
			provider: &egv1a1.EnvoyProxyKubernetesProvider{EnvoyDaemonSet: &egv1a1.KubernetesDaemonSetSpec{Patch: saPatch}},
			render: func(r *ResourceRender) (*corev1.PodSpec, error) {
				daemonSet, err := r.DaemonSet()
				if err != nil {
					return nil, err
				}
				return &daemonSet.Spec.Template.Spec, nil
			},
		},
	} {
		for _, patchEnabled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/patch enabled %t", tc.name, patchEnabled), func(t *testing.T) {
				cfg, err := config.New(os.Stdout, os.Stderr)
				require.NoError(t, err)
				cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}
				if !patchEnabled {
					cfg.EnvoyGateway.RuntimeFlags = &egv1a1.RuntimeFlags{Disabled: []egv1a1.RuntimeFlag{egv1a1.EnvoyProxyPatch}}
				}
				cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
						EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
							Deploy: &egv1a1.KubernetesDeployMode{
								Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
							},
						},
					},
				}

				infra := newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "ns-1", Name: "gateway-1"})
				infra.Proxy.Config = &egv1a1.EnvoyProxy{
					Spec: egv1a1.EnvoyProxySpec{
						Provider: &egv1a1.EnvoyProxyProvider{
							Type:       egv1a1.EnvoyProxyProviderTypeKubernetes,
							Kubernetes: tc.provider,
						},
					},
				}

				r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
				require.NoError(t, err)
				pod, err := tc.render(r)
				require.NoError(t, err)

				// The pods run as the account the xDS server binds the Gateway's snapshots to.
				want := r.Name()
				if patchEnabled {
					want = "patched"
				}
				assert.Equal(t, want, pod.ServiceAccountName)
				account, ok := infracommon.ProxyServiceAccount(infra.Proxy.Namespace+"/"+infra.Proxy.Name, infra.Proxy, !patchEnabled)
				require.True(t, ok)
				assert.Equal(t, types.NamespacedName{Namespace: "ns-1", Name: want}, account)
			})
		}
	}
}
