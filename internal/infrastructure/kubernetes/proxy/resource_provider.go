// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	gwapiresource "github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/infrastructure/common"
	infracommon "github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/common"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/resource"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils"
	"github.com/envoyproxy/gateway/internal/xds/bootstrap"
)

const (
	// XdsServiceAccountTokenFilepath is the fully qualified path of the file containing
	// the service account token used for authentication in GatewayNamespaceMode.
	// #nosec G101 - This is a file path, not a credential
	XdsServiceAccountTokenFilepath = "/var/run/secrets/token/sa-token"
	// XdsTLSCertFilepath is the fully qualified path of the file containing Envoy's
	// xDS server TLS certificate.
	XdsTLSCertFilepath = "/certs/tls.crt"
	// XdsTLSKeyFilepath is the fully qualified path of the file containing Envoy's
	// xDS server TLS key.
	XdsTLSKeyFilepath = "/certs/tls.key"
	// XdsTLSCaFilepath is the fully qualified path of the file containing Envoy's
	// trusted CA certificate.
	XdsTLSCaFilepath = "/certs/ca.crt"

	// XdsTLSCaFileName is the file name of the xDS server TLS certificate.
	XdsTLSCaFileName = "ca.crt"
)

type ResourceRender struct {
	infra *ir.ProxyInfra

	// envoyNamespace is the namespace used for managed infra.
	envoyNamespace string

	// controllerNamespace is the namespace used for Envoy Gateway controller.
	controllerNamespace string

	// controllerSAName is the service account name of the Envoy Gateway controller pod.
	controllerSAName string

	// controllerName is the well-known name of the Envoy Gateway controller's own resources
	// (Deployment, Service, ServiceAccount). Used to detect naming collision attacks.
	controllerName string

	// controllerFullName is the Helm release fullname (eg.fullname) used for certgen and other
	// release-scoped resources.
	controllerFullName string

	// DNSDomain is the dns domain used by k8s services. Defaults to "cluster.local".
	DNSDomain string

	ShutdownManager *egv1a1.ShutdownManager

	// KubernetesVersion is the discovered API server git version.
	// Empty selects the legacy shutdown-manager container layout.
	KubernetesVersion string

	TopologyInjectorDisabled bool

	// EnvoyProxyPatchDisabled disables applying the Kubernetes resource `patch`
	// fields configured on EnvoyProxy's Kubernetes provider settings.
	EnvoyProxyPatchDisabled bool

	GatewayNamespaceMode bool

	// ownerReferenceUID store the uid of its owner reference. Key is the kind of owner resource.
	// - GatewayClass when enabled ControllerNamespaceMode, merged Gateway...
	// - Gateway when enabled GatewayNamespaceMode
	ownerReferenceUID map[string]types.UID
}

// KubernetesInfraProvider provide information for initializing the proxy resource render.
type KubernetesInfraProvider interface {
	GetControllerNamespace() string
	GetControllerName() string
	GetControllerFullName() string
	GetControllerServiceAccountName() string
	GetDNSDomain() string
	GetEnvoyGateway() *egv1a1.EnvoyGateway
	GetOwnerReferenceUID(ctx context.Context, infra *ir.Infra) (map[string]types.UID, error)
	GetResourceNamespace(ir *ir.Infra) string
	// GetKubernetesVersion returns the discovered API server git version.
	// An empty string means the version is unavailable and shutdown-manager stays
	// a regular container.
	GetKubernetesVersion(ctx context.Context) string
}

func NewResourceRender(ctx context.Context, kubeInfra KubernetesInfraProvider, infra *ir.Infra) (*ResourceRender, error) {
	ownerReference, err := kubeInfra.GetOwnerReferenceUID(ctx, infra)
	if err != nil {
		return nil, err
	}

	return &ResourceRender{
		envoyNamespace:           kubeInfra.GetResourceNamespace(infra),
		controllerNamespace:      kubeInfra.GetControllerNamespace(),
		controllerName:           kubeInfra.GetControllerName(),
		controllerFullName:       kubeInfra.GetControllerFullName(),
		controllerSAName:         kubeInfra.GetControllerServiceAccountName(),
		DNSDomain:                kubeInfra.GetDNSDomain(),
		infra:                    infra.GetProxyInfra(),
		ShutdownManager:          apihelpers.GetEnvoyGatewayKubeProvider(apihelpers.GetEnvoyGatewayProvider(kubeInfra.GetEnvoyGateway())).ShutdownManager,
		KubernetesVersion:        kubeInfra.GetKubernetesVersion(ctx),
		TopologyInjectorDisabled: apihelpers.TopologyInjectorDisabled(kubeInfra.GetEnvoyGateway()),
		EnvoyProxyPatchDisabled:  !apihelpers.IsRuntimeFlagEnabled(kubeInfra.GetEnvoyGateway().RuntimeFlags, egv1a1.EnvoyProxyPatch),
		GatewayNamespaceMode:     apihelpers.GatewayNamespaceMode(kubeInfra.GetEnvoyGateway()),
		ownerReferenceUID:        ownerReference,
	}, nil
}

// validateName returns an error if the resource name collides with a controller-owned name
// in ControllerNamespace mode.
func (r *ResourceRender) validateName(name string) error {
	if r.GatewayNamespaceMode || r.controllerName == "" {
		return nil
	}
	if name == r.controllerName || name == r.controllerName+"-config" {
		return fmt.Errorf("resource name %q is reserved for the Envoy Gateway controller "+
			"and cannot be used in a gateway deployment", name)
	}
	return nil
}

// validatePodSpec returns an error if the pod spec references controller-owned resources
// in ControllerNamespace mode, or, in GatewayNamespace mode, runs as a service account other
// than the one the xDS server serves this Gateway's configuration to.
func (r *ResourceRender) validatePodSpec(pod *corev1.PodSpec) error {
	if r.GatewayNamespaceMode {
		expected, err := infracommon.ProxyServiceAccountName(r.infra.Config, r.Name(), r.EnvoyProxyPatchDisabled)
		if err != nil {
			return err
		}
		if actual := infracommon.PodServiceAccountName(pod); actual != expected {
			return fmt.Errorf("proxy pods would run as service account %q, but the xDS server only serves "+
				"this Gateway's configuration to %q", actual, expected)
		}
		return nil
	}
	if r.controllerSAName != "" && pod.ServiceAccountName == r.controllerSAName {
		return fmt.Errorf("serviceAccountName %q is reserved for the Envoy Gateway controller "+
			"and cannot be used in a gateway deployment", pod.ServiceAccountName)
	}
	if r.controllerFullName != "" && pod.ServiceAccountName == r.controllerFullName+"-certgen" {
		return fmt.Errorf("serviceAccountName %q is reserved for the Envoy Gateway controller "+
			"and cannot be used in a gateway deployment", pod.ServiceAccountName)
	}
	for i := range pod.Volumes {
		vol := &pod.Volumes[i]
		if vol.Secret != nil && vol.Secret.SecretName == r.controllerName {
			return fmt.Errorf("volume %q references secret %q which is reserved for the Envoy Gateway controller",
				vol.Name, vol.Secret.SecretName)
		}
		if vol.ConfigMap != nil &&
			(vol.ConfigMap.Name == r.controllerName || vol.ConfigMap.Name == r.controllerName+"-config") {
			return fmt.Errorf("volume %q references configmap %q which is reserved for the Envoy Gateway controller",
				vol.Name, vol.ConfigMap.Name)
		}
		if vol.Projected != nil {
			for _, src := range vol.Projected.Sources {
				if src.Secret != nil && src.Secret.Name == r.controllerName {
					return fmt.Errorf("volume %q references secret %q which is reserved for the Envoy Gateway controller",
						vol.Name, src.Secret.Name)
				}
				if src.ConfigMap != nil &&
					(src.ConfigMap.Name == r.controllerName || src.ConfigMap.Name == r.controllerName+"-config") {
					return fmt.Errorf("volume %q references configmap %q which is reserved for the Envoy Gateway controller",
						vol.Name, src.ConfigMap.Name)
				}
			}
		}
	}
	for _, containers := range [][]corev1.Container{pod.Containers, pod.InitContainers} {
		for i := range containers {
			c := &containers[i]
			for _, env := range c.Env {
				if env.ValueFrom == nil {
					continue
				}
				if env.ValueFrom.SecretKeyRef != nil &&
					env.ValueFrom.SecretKeyRef.Name == r.controllerName {
					return fmt.Errorf("env var %q in container %q references secret %q which is reserved for the Envoy Gateway controller",
						env.Name, c.Name, r.controllerName)
				}
				if env.ValueFrom.ConfigMapKeyRef != nil &&
					(env.ValueFrom.ConfigMapKeyRef.Name == r.controllerName ||
						env.ValueFrom.ConfigMapKeyRef.Name == r.controllerName+"-config") {
					return fmt.Errorf("env var %q in container %q references configmap %q which is reserved for the Envoy Gateway controller",
						env.Name, c.Name, env.ValueFrom.ConfigMapKeyRef.Name)
				}
			}
			for _, envFrom := range c.EnvFrom {
				if envFrom.SecretRef != nil && envFrom.SecretRef.Name == r.controllerName {
					return fmt.Errorf("envFrom in container %q references secret %q which is reserved for the Envoy Gateway controller",
						c.Name, envFrom.SecretRef.Name)
				}
				if envFrom.ConfigMapRef != nil &&
					(envFrom.ConfigMapRef.Name == r.controllerName ||
						envFrom.ConfigMapRef.Name == r.controllerName+"-config") {
					return fmt.Errorf("envFrom in container %q references configmap %q which is reserved for the Envoy Gateway controller",
						c.Name, envFrom.ConfigMapRef.Name)
				}
			}
		}
	}
	return nil
}

func (r *ResourceRender) Name() string {
	if r.GatewayNamespaceMode {
		return r.infra.Name
	}

	return ExpectedResourceHashedName(r.infra.Name)
}

func (r *ResourceRender) Namespace() string {
	return r.envoyNamespace
}

func (r *ResourceRender) ControllerNamespace() string {
	return r.controllerNamespace
}

func (r *ResourceRender) LabelSelector() labels.Selector {
	return labels.SelectorFromSet(r.stableSelector().MatchLabels)
}

func (r *ResourceRender) ownerReferences() []metav1.OwnerReference {
	var ownerReferences []metav1.OwnerReference
	if r.ownerReferenceUID != nil {
		key := gwapiresource.KindGatewayClass
		if r.GatewayNamespaceMode {
			key = gwapiresource.KindGateway
		}
		if uid, ok := r.ownerReferenceUID[key]; ok {
			ownerReferences = append(ownerReferences, metav1.OwnerReference{
				APIVersion: gwapiv1.GroupVersion.String(),
				Kind:       r.infra.GetProxyMetadata().OwnerReference.Kind,
				Name:       r.infra.GetProxyMetadata().OwnerReference.Name,
				UID:        uid,
			})
		}
	}
	return ownerReferences
}

// ServiceAccount returns the expected proxy serviceAccount.
func (r *ResourceRender) ServiceAccount() (*corev1.ServiceAccount, error) {
	// Set the labels based on the owning gateway name.
	saLabels := r.objectLabels(r.infra.GetProxyMetadata().Labels)
	if OwningGatewayLabelsAbsent(saLabels) {
		return nil, fmt.Errorf("missing owning gateway labels")
	}

	return &corev1.ServiceAccount{
		TypeMeta: metav1.TypeMeta{
			Kind:       "ServiceAccount",
			APIVersion: "v1",
		},
		AutomountServiceAccountToken: new(false),
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Name:            infracommon.ServiceAccountName(r.infra.Config, r.Name()),
			Labels:          saLabels,
			Annotations:     r.infra.GetProxyMetadata().Annotations,
			OwnerReferences: r.ownerReferences(),
		},
	}, nil
}

// envoyLabels returns the labels used for Envoy resources. These also feed the
// immutable pod selector, so no keys may be added here for existing installs.
func (r *ResourceRender) envoyLabels(extraLabels map[string]string) map[string]string {
	appLabels := EnvoyAppLabel()
	if r.GatewayNamespaceMode {
		appLabels[gatewayapi.GatewayNameLabel] = r.Name()
	}
	maps.Copy(appLabels, extraLabels)

	return appLabels
}

// objectLabels returns the metadata labels for generated resources, adding the
// standard gateway-name label in default mode. It's kept out of envoyLabels
// since that feeds the immutable selector (merged gateways have no owning name).
func (r *ResourceRender) objectLabels(extraLabels map[string]string) map[string]string {
	labels := r.envoyLabels(extraLabels)
	if !r.GatewayNamespaceMode {
		// Merged gateways don't carry OwningGatewayNameLabel, so this
		// naturally skips them.
		if gwName := labels[gatewayapi.OwningGatewayNameLabel]; gwName != "" {
			labels[gatewayapi.GatewayNameLabel] = gwName
		}
	}

	return labels
}

// Service returns the expected Service based on the provided infra.
func (r *ResourceRender) Service() (*corev1.Service, error) {
	var ports []corev1.ServicePort
	for _, listener := range r.infra.Listeners {
		for _, port := range listener.Ports {
			target := intstr.IntOrString{IntVal: port.ContainerPort}
			protocol := corev1.ProtocolTCP
			if port.Protocol == ir.UDPProtocolType {
				protocol = corev1.ProtocolUDP
			}

			p := corev1.ServicePort{
				Name:       port.Name,
				Protocol:   protocol,
				Port:       port.ServicePort,
				TargetPort: target,
			}
			ports = append(ports, p)

			if port.Protocol == ir.HTTPSProtocolType {
				if listener.HTTP3 != nil {
					p := corev1.ServicePort{
						Name:       port.Name + "-h3",
						Protocol:   corev1.ProtocolUDP,
						Port:       port.ServicePort,
						TargetPort: target,
					}
					ports = append(ports, p)
				}
			}
		}
	}

	// Set the infraLabels based on the owning gatewayclass name.
	infraLabels := r.objectLabels(r.infra.GetProxyMetadata().Labels)
	if OwningGatewayLabelsAbsent(infraLabels) {
		return nil, fmt.Errorf("missing owning gateway infraLabels")
	}

	// Get annotations
	annotations := map[string]string{}
	maps.Copy(annotations, r.infra.GetProxyMetadata().Annotations)

	provider := apihelpers.GetEnvoyProxyProvider(r.infra.GetProxyConfig())
	envoyServiceConfig := apihelpers.GetEnvoyProxyKubeProvider(provider).EnvoyService
	if envoyServiceConfig.Annotations != nil {
		maps.Copy(annotations, envoyServiceConfig.Annotations)
	}
	if len(annotations) == 0 {
		annotations = nil
	}

	// Get service-specific labels
	svcLabels := map[string]string{}
	maps.Copy(svcLabels, infraLabels)
	if envoyServiceConfig.Labels != nil {
		maps.Copy(svcLabels, envoyServiceConfig.Labels)
	}
	if len(svcLabels) == 0 {
		svcLabels = nil
	}

	// Set the spec of gateway service
	serviceSpec := resource.ExpectedServiceSpec(envoyServiceConfig)
	serviceSpec.Ports = ports
	// Use the workload's stable selector so pod label overrides cannot break
	// Service selection. User-provided infrastructure labels are metadata only.
	serviceSpec.Selector = r.stableSelector().MatchLabels

	if (*envoyServiceConfig.Type) == egv1a1.ServiceTypeClusterIP {
		if len(r.infra.Addresses) > 0 {
			// Since K8s Service requires specify no more than one IP for each IP family
			// So we only use the first address
			// if address is not set, the automatically assigned clusterIP is used
			serviceSpec.ClusterIP = r.infra.Addresses[0]
			serviceSpec.ClusterIPs = r.infra.Addresses[0:1]
		}
	} else {
		serviceSpec.ExternalIPs = r.infra.Addresses
	}

	// Set IP family policy and families based on proxy config request
	ipFamily := r.infra.GetProxyConfig().Spec.IPFamily
	if ipFamily != nil {
		// SingleStack+IPv4 is default behavior from K8s and so is omitted
		switch *ipFamily {
		case egv1a1.IPv6:
			serviceSpec.IPFamilies = []corev1.IPFamily{corev1.IPv6Protocol}
			serviceSpec.IPFamilyPolicy = new(corev1.IPFamilyPolicySingleStack)
		case egv1a1.DualStack:
			serviceSpec.IPFamilies = []corev1.IPFamily{corev1.IPv4Protocol, corev1.IPv6Protocol}
			serviceSpec.IPFamilyPolicy = new(corev1.IPFamilyPolicyRequireDualStack)
		case egv1a1.PreferDualStack:
			// IPFamilies is left unset so the cluster assigns the families it has
			serviceSpec.IPFamilyPolicy = new(corev1.IPFamilyPolicyPreferDualStack)
		}
	}

	svc := &corev1.Service{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Service",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Labels:          svcLabels,
			Annotations:     annotations,
			OwnerReferences: r.ownerReferences(),
		},
		Spec: serviceSpec,
	}

	// set name
	if envoyServiceConfig.Name != nil {
		svc.Name = *envoyServiceConfig.Name
	} else {
		svc.Name = r.Name()
	}

	// apply merge patch to service
	var err error
	if svc, err = utils.MergeWithPatch(svc, envoyServiceConfig.Patch, r.EnvoyProxyPatchDisabled); err != nil {
		return nil, err
	}

	if err := r.validateName(svc.Name); err != nil {
		return nil, err
	}

	return svc, nil
}

// ConfigMap returns the expected ConfigMap based on the provided infra.
func (r *ResourceRender) ConfigMap(cert string) (*corev1.ConfigMap, error) {
	// Set the labels based on the owning gateway name.
	cmLabels := r.objectLabels(r.infra.GetProxyMetadata().Labels)
	if OwningGatewayLabelsAbsent(cmLabels) {
		return nil, fmt.Errorf("missing owning gateway labels")
	}

	data := map[string]string{
		common.SdsCAFilename:   common.GetSdsCAConfigMapData(XdsTLSCaFilepath),
		common.SdsCertFilename: common.GetSdsCertConfigMapData(XdsTLSCertFilepath, XdsTLSKeyFilepath),
	}

	if r.GatewayNamespaceMode {
		data[common.SdsServiceAccountTokenFilename] = common.GetSdsServiceAccountTokenConfigMapData(XdsServiceAccountTokenFilepath)
	}

	if cert != "" {
		data[XdsTLSCaFileName] = cert
	}

	return &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{
			Kind:       "ConfigMap",
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Name:            r.Name(),
			Labels:          cmLabels,
			Annotations:     r.infra.GetProxyMetadata().Annotations,
			OwnerReferences: r.ownerReferences(),
		},
		Data: data,
	}, nil
}

// stableSelector returns a stable selector based on the owning gateway labels.
// "stable" here means the selector doesn't change when the infra is updated.
func (r *ResourceRender) stableSelector() *metav1.LabelSelector {
	stableLabels := map[string]string{}
	for k, v := range r.infra.GetProxyMetadata().Labels {
		if k == gatewayapi.OwningGatewayNameLabel || k == gatewayapi.OwningGatewayNamespaceLabel || k == gatewayapi.OwningGatewayClassLabel {
			stableLabels[k] = v
		}
	}

	return resource.GetSelector(r.envoyLabels(stableLabels))
}

// Deployment returns the expected Deployment based on the provided infra.
func (r *ResourceRender) Deployment() (*appsv1.Deployment, error) {
	proxyConfig := r.infra.GetProxyConfig()

	// Get the EnvoyProxy config to configure the deployment.
	provider := apihelpers.GetEnvoyProxyProvider(proxyConfig)
	if provider.Type != egv1a1.EnvoyProxyProviderTypeKubernetes {
		return nil, fmt.Errorf("invalid provider type %v for Kubernetes infra manager", provider.Type)
	}
	deploymentConfig := apihelpers.GetEnvoyProxyKubeProvider(provider).EnvoyDeployment

	// If deployment config is nil, it's not Deployment installation.
	if deploymentConfig == nil {
		return nil, nil
	}

	// A user-supplied shutdown-manager init container already owns that name.
	// Render the generated one as a regular container (the empty version selects
	// that layout), so a patch written to remove it from containers still works
	// and leaves the user's init container alone.
	kubernetesVersion := r.KubernetesVersion
	if hasShutdownManagerContainer(deploymentConfig.InitContainers) {
		kubernetesVersion = ""
	}

	// Get expected bootstrap configurations rendered ProxyContainers
	containers, sidecarInit, err := expectedProxyContainers(r.infra, deploymentConfig.Container, proxyConfig.Spec.Shutdown, r.ShutdownManager, r.TopologyInjectorDisabled, r.ControllerNamespace(), r.DNSDomain, r.GatewayNamespaceMode, kubernetesVersion)
	if err != nil {
		return nil, err
	}

	dpAnnotations := r.infra.GetProxyMetadata().Annotations
	podAnnotations := r.getPodAnnotations(dpAnnotations, deploymentConfig.Pod)

	// Set the labels based on the owning gateway name.
	dpLabels, err := r.getLabels()
	if err != nil {
		return nil, err
	}

	// When an HPA is configured, the replica count is owned by the HPA, so the replicas
	// field is left unset here. Since the field is omitted from the server-side apply
	// patch, Envoy Gateway doesn't take ownership of it and won't revert the replica
	// count computed by the HPA on subsequent reconciliations.
	replicas := deploymentConfig.Replicas
	if apihelpers.GetEnvoyProxyKubeProvider(provider).EnvoyHpa != nil {
		replicas = nil
	}

	deployment := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Deployment",
			APIVersion: "apps/v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Labels:          dpLabels,
			Annotations:     dpAnnotations,
			OwnerReferences: r.ownerReferences(),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: replicas,
			Strategy: *deploymentConfig.Strategy,
			// Deployment's selector is immutable.
			Selector: r.stableSelector(),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      r.getPodLabels(deploymentConfig.Pod),
					Annotations: podAnnotations,
				},
				Spec: corev1.PodSpec{
					AutomountServiceAccountToken:  new(false),
					Containers:                    containers,
					InitContainers:                mergeInitContainers(deploymentConfig.InitContainers, sidecarInit),
					ServiceAccountName:            infracommon.ServiceAccountName(r.infra.Config, r.Name()),
					TerminationGracePeriodSeconds: expectedTerminationGracePeriodSeconds(proxyConfig.Spec.Shutdown),
					DNSPolicy:                     corev1.DNSClusterFirst,
					RestartPolicy:                 corev1.RestartPolicyAlways,
					SchedulerName:                 "default-scheduler",
					SecurityContext:               deploymentConfig.Pod.SecurityContext,
					Affinity:                      deploymentConfig.Pod.Affinity,
					Tolerations:                   deploymentConfig.Pod.Tolerations,
					Volumes:                       r.expectedVolumes(deploymentConfig.Pod),
					ImagePullSecrets:              deploymentConfig.Pod.ImagePullSecrets,
					NodeSelector:                  deploymentConfig.Pod.NodeSelector,
					TopologySpreadConstraints:     deploymentConfig.Pod.TopologySpreadConstraints,
					PriorityClassName:             ptr.Deref(deploymentConfig.Pod.PriorityClassName, ""),
				},
			},
			RevisionHistoryLimit:    new(int32(10)),
			ProgressDeadlineSeconds: new(int32(600)),
		},
	}

	// set name
	if deploymentConfig.Name != nil {
		deployment.Name = *deploymentConfig.Name
	} else {
		deployment.Name = r.Name()
	}

	// Redirect legacy patch entries targeting containers[name=shutdown-manager]
	// to initContainers before MergeWithPatch so they apply directly to the
	// native sidecar instead of creating a duplicate regular container.
	patch, err := r.redirectShutdownManagerPatch(deploymentConfig.Patch, &deployment.Spec.Template.Spec)
	if err != nil {
		return nil, err
	}

	// apply merge patch to deployment
	if deployment, err = utils.MergeWithPatch(deployment, patch, r.EnvoyProxyPatchDisabled); err != nil {
		return nil, err
	}

	if err := r.validateName(deployment.Name); err != nil {
		return nil, err
	}

	if err := r.validatePodSpec(&deployment.Spec.Template.Spec); err != nil {
		return nil, err
	}

	return deployment, nil
}

func (r *ResourceRender) DaemonSet() (*appsv1.DaemonSet, error) {
	proxyConfig := r.infra.GetProxyConfig()

	// Get the EnvoyProxy config to configure the daemonset.
	provider := apihelpers.GetEnvoyProxyProvider(proxyConfig)
	if provider.Type != egv1a1.EnvoyProxyProviderTypeKubernetes {
		return nil, fmt.Errorf("invalid provider type %v for Kubernetes infra manager", provider.Type)
	}

	daemonSetConfig := apihelpers.GetEnvoyProxyKubeProvider(provider).EnvoyDaemonSet

	// If daemonset config is nil, it's not DaemonSet installation.
	if daemonSetConfig == nil {
		return nil, nil
	}

	// Get expected bootstrap configurations rendered ProxyContainers
	containers, sidecarInit, err := expectedProxyContainers(r.infra, daemonSetConfig.Container, proxyConfig.Spec.Shutdown, r.ShutdownManager, r.TopologyInjectorDisabled, r.ControllerNamespace(), r.DNSDomain, r.GatewayNamespaceMode, r.KubernetesVersion)
	if err != nil {
		return nil, err
	}

	dsAnnotations := r.infra.GetProxyMetadata().Annotations
	podAnnotations := r.getPodAnnotations(dsAnnotations, daemonSetConfig.Pod)

	// Set the labels based on the owning gateway name.
	dsLabels, err := r.getLabels()
	if err != nil {
		return nil, err
	}

	daemonSet := &appsv1.DaemonSet{
		TypeMeta: metav1.TypeMeta{
			Kind:       "DaemonSet",
			APIVersion: "apps/v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Labels:          dsLabels,
			Annotations:     dsAnnotations,
			OwnerReferences: r.ownerReferences(),
		},
		Spec: appsv1.DaemonSetSpec{
			// Daemonset's selector is immutable.
			Selector:       r.stableSelector(),
			UpdateStrategy: *daemonSetConfig.Strategy,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      r.getPodLabels(daemonSetConfig.Pod),
					Annotations: podAnnotations,
				},
				Spec: r.getPodSpec(containers, mergeInitContainers(nil, sidecarInit), daemonSetConfig.Pod, proxyConfig),
			},
		},
	}

	// set name
	if daemonSetConfig.Name != nil {
		daemonSet.Name = *daemonSetConfig.Name
	} else {
		daemonSet.Name = r.Name()
	}

	// Redirect legacy patch entries targeting containers[name=shutdown-manager]
	// to initContainers before MergeWithPatch so they apply directly to the
	// native sidecar instead of creating a duplicate regular container.
	patch, err := r.redirectShutdownManagerPatch(daemonSetConfig.Patch, &daemonSet.Spec.Template.Spec)
	if err != nil {
		return nil, err
	}

	// apply merge patch to DaemonSet
	if daemonSet, err = utils.MergeWithPatch(daemonSet, patch, r.EnvoyProxyPatchDisabled); err != nil {
		return nil, err
	}

	if err := r.validatePodSpec(&daemonSet.Spec.Template.Spec); err != nil {
		return nil, err
	}
	return daemonSet, nil
}

func (r *ResourceRender) pdbConfig() (*egv1a1.KubernetesPodDisruptionBudgetSpec, error) {
	provider := apihelpers.GetEnvoyProxyProvider(r.infra.GetProxyConfig())
	if provider.Type != egv1a1.EnvoyProxyProviderTypeKubernetes {
		return nil, fmt.Errorf("invalid provider type %v for Kubernetes infra manager", provider.Type)
	}

	podDisruptionBudget := apihelpers.GetEnvoyProxyKubeProvider(provider).EnvoyPDB
	if podDisruptionBudget == nil || podDisruptionBudget.MinAvailable == nil && podDisruptionBudget.MaxUnavailable == nil && podDisruptionBudget.Patch == nil {
		return nil, nil
	}

	return podDisruptionBudget, nil
}

func (r *ResourceRender) PodDisruptionBudget() (*policyv1.PodDisruptionBudget, error) {
	pdb, err := r.pdbConfig()
	// If podDisruptionBudget config is nil, ignore PodDisruptionBudget.
	if pdb == nil {
		return nil, err
	}

	// set name
	resourceName := r.Name()
	if pdb.Name != nil {
		resourceName = *pdb.Name
	}

	return infracommon.GetPodDisruptionBudget(pdb, r.stableSelector(), r.objectLabels(r.stableSelector().MatchLabels), &types.NamespacedName{Name: resourceName, Namespace: r.Namespace()}, r.ownerReferences(), r.EnvoyProxyPatchDisabled)
}

func (r *ResourceRender) HorizontalPodAutoscaler() (*autoscalingv2.HorizontalPodAutoscaler, error) {
	provider := apihelpers.GetEnvoyProxyProvider(r.infra.GetProxyConfig())
	if provider.Type != egv1a1.EnvoyProxyProviderTypeKubernetes {
		return nil, fmt.Errorf("invalid provider type %v for Kubernetes infra manager", provider.Type)
	}

	hpaConfig := apihelpers.GetEnvoyProxyKubeProvider(provider).EnvoyHpa
	if hpaConfig == nil {
		return nil, nil
	}

	hpa := &autoscalingv2.HorizontalPodAutoscaler{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "autoscaling/v2",
			Kind:       "HorizontalPodAutoscaler",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Annotations:     r.infra.GetProxyMetadata().Annotations,
			Labels:          r.objectLabels(r.stableSelector().MatchLabels),
			OwnerReferences: r.ownerReferences(),
		},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
			},
			MinReplicas: hpaConfig.MinReplicas,
			MaxReplicas: ptr.Deref(hpaConfig.MaxReplicas, 1),
			Metrics:     hpaConfig.Metrics,
			Behavior:    hpaConfig.Behavior,
		},
	}

	// set deployment target ref name
	deploymentConfig := apihelpers.GetEnvoyProxyKubeProvider(provider).EnvoyDeployment
	if deploymentConfig.Name != nil {
		hpa.Spec.ScaleTargetRef.Name = *deploymentConfig.Name
	} else {
		hpa.Spec.ScaleTargetRef.Name = r.Name()
	}

	// set name
	if hpaConfig.Name != nil {
		hpa.Name = *hpaConfig.Name
	} else {
		hpa.Name = r.Name()
	}

	var err error
	if hpa, err = utils.MergeWithPatch(hpa, hpaConfig.Patch, r.EnvoyProxyPatchDisabled); err != nil {
		return nil, err
	}

	return hpa, nil
}

// mergeInitContainers appends extra init containers after user-configured ones.
// The shutdown-manager native sidecar is extra, so regular init containers still
// run to completion before it starts. A nil extra leaves the user slice untouched.
func mergeInitContainers(user, extra []corev1.Container) []corev1.Container {
	if len(extra) == 0 {
		return user
	}
	merged := make([]corev1.Container, 0, len(user)+len(extra))
	merged = append(merged, user...)
	merged = append(merged, extra...)
	return merged
}

// hasShutdownManagerContainer reports whether containers holds a container named
// shutdown-manager.
func hasShutdownManagerContainer(containers []corev1.Container) bool {
	return slices.ContainsFunc(containers, func(c corev1.Container) bool {
		return c.Name == shutdownManagerContainerName
	})
}

const (
	setElementOrderContainersKey     = "$setElementOrder/containers"
	setElementOrderInitContainersKey = "$setElementOrder/initContainers"
)

// containerListMergeKeys maps corev1.Container slice fields that use strategic
// merge by key to their patchMergeKey JSON field name. Atomic lists such as
// resizePolicy are left out so a later entry replaces the earlier list.
var containerListMergeKeys = map[string]string{
	"env":           "name",
	"ports":         "containerPort",
	"volumeDevices": "devicePath",
	"volumeMounts":  "mountPath",
}

// redirectShutdownManagerPatch rewrites a raw StrategicMerge or JSONMerge patch
// before MergeWithPatch runs, moving any spec.template.spec.containers entries
// named shutdown-manager into spec.template.spec.initContainers when Kubernetes
// 1.33+ runs shutdown-manager as a native sidecar init container.
//
// Patches written for the legacy layout target containers[name=shutdown-manager].
// On Kubernetes 1.33+ that name only exists as an init container, so applying
// such a patch directly would add a duplicate regular container and the API
// server would reject the pod template. Rewriting the raw patch JSON instead of
// merging after unmarshaling preserves explicit strategic merge deletion
// directives (such as httpGet: null, $patch: delete, and $retainKeys) that are
// lost once unmarshaled into a typed corev1.Container. For patches that replace
// spec.template.spec.containers wholesale (JSONMerge patches, or StrategicMerge
// patches carrying a list-level {"$patch": "replace"} entry in containers), the
// shutdown-manager entry is removed from the replacement list and carried into
// initContainers with replacement semantics so no generated defaults are
// inherited; only the fields a native sidecar requires (restartPolicy Always)
// are added, and the list-level replace directive stays on the remaining
// regular containers list. StrategicMerge patches carrying a $patch: replace
// directive on an ancestor of the containers list are left untouched, since the
// replacement already drops the generated sidecar.
func (r *ResourceRender) redirectShutdownManagerPatch(patch *egv1a1.KubernetesPatchSpec, pod *corev1.PodSpec) (*egv1a1.KubernetesPatchSpec, error) {
	if patch == nil || r.EnvoyProxyPatchDisabled || !supportsNativeSidecar(r.KubernetesVersion) {
		return patch, nil
	}
	mergeType := egv1a1.StrategicMerge
	if patch.Type != nil {
		mergeType = *patch.Type
	}
	if mergeType != egv1a1.StrategicMerge && mergeType != egv1a1.JSONMerge {
		return patch, nil
	}
	// The generated shutdown-manager is a regular container when the user supplies
	// their own shutdown-manager init container, so the patch applies as written.
	if hasShutdownManagerContainer(pod.Containers) {
		return patch, nil
	}
	shutdownIdx := slices.IndexFunc(pod.InitContainers, func(c corev1.Container) bool {
		return c.Name == shutdownManagerContainerName
	})
	if shutdownIdx < 0 {
		return patch, nil
	}
	if len(patch.Value.Raw) == 0 {
		return patch, nil
	}

	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(patch.Value.Raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		// Let MergeWithPatch surface invalid JSON errors consistently.
		return patch, nil
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return patch, nil
	}

	spec, ok := doc["spec"].(map[string]any)
	if !ok {
		return patch, nil
	}
	template, ok := spec["template"].(map[string]any)
	if !ok {
		return patch, nil
	}
	podSpec, ok := template["spec"].(map[string]any)
	if !ok {
		return patch, nil
	}

	// A $patch: replace directive on an ancestor of the containers list
	// (doc, spec, template, or podSpec) makes the strategic merge replace
	// that whole object, which discards the rendered native sidecar init
	// container. Leave such patches untouched so the containers entry stays
	// where the user put it.
	if mergeType == egv1a1.StrategicMerge &&
		(hasReplaceDirective(doc) || hasReplaceDirective(spec) ||
			hasReplaceDirective(template) || hasReplaceDirective(podSpec)) {
		return patch, nil
	}

	if mergeType == egv1a1.StrategicMerge {
		normalizeListReplaceMarkers(podSpec)
	}

	// A JSONMerge patch that sets initContainers (to null or to a list without
	// shutdown-manager) replaces the rendered init containers and drops the
	// native sidecar, e.g. a patch that only adds a setup init container. Keep
	// the generated shutdown-manager as a regular container, as it was before it
	// moved to initContainers; a containers list in the same patch still
	// replaces it.
	if mergeType == egv1a1.JSONMerge {
		if initVal, has := podSpec["initContainers"]; has && !hasNamedEntry(initVal, shutdownManagerContainerName) {
			restoreLegacyShutdownManagerContainer(pod, shutdownIdx)
		}
	}

	// The same holds for a StrategicMerge patch that removes the native sidecar
	// (initContainers: null, a list-level $patch: replace or a named
	// shutdown-manager $patch: delete that adds no shutdown-manager back, or a
	// PodSpec $retainKeys without initContainers), including one that also merges keyed containers entries
	// such as containers[name=envoy]. Only a patch that replaces or deletes the
	// whole containers list removed the legacy container, so skip those.
	if mergeType == egv1a1.StrategicMerge && !strategicPatchReplacesContainers(podSpec) &&
		strategicPatchDropsNativeSidecar(podSpec) {
		restoreLegacyShutdownManagerContainer(pod, shutdownIdx)
	}

	containers, ok := podSpec["containers"].([]any)
	if !ok {
		return patch, nil
	}

	var moved []map[string]any
	remaining := make([]any, 0, len(containers))
	containersListReplace := false
	for _, item := range containers {
		if entry, ok := item.(map[string]any); ok {
			name, hasName := entry["name"].(string)
			if hasName && name == shutdownManagerContainerName {
				moved = append(moved, entry)
				continue
			}
			if !hasName && hasReplaceDirective(entry) {
				containersListReplace = true
			}
		}
		remaining = append(remaining, item)
	}
	if len(moved) == 0 {
		// A wholesale containers replacement (any JSONMerge containers list, or a
		// StrategicMerge list-level $patch: replace) that omits shutdown-manager
		// removed it before it moved to initContainers. Drop the generated native
		// sidecar too, unless the patch keeps it by naming it in initContainers.
		if mergeType == egv1a1.JSONMerge || containersListReplace {
			if !hasNamedEntry(podSpec["initContainers"], shutdownManagerContainerName) {
				pod.InitContainers = slices.Delete(slices.Clone(pod.InitContainers), shutdownIdx, shutdownIdx+1)
			}
		}
		return patch, nil
	}

	if mergeType == egv1a1.JSONMerge {
		modified, err := redirectShutdownManagerJSONMerge(podSpec, pod.InitContainers, shutdownIdx, moved, remaining)
		if err != nil {
			return nil, err
		}
		if !modified {
			return patch, nil
		}
	} else {
		var movedEntry map[string]any
		// deleteFirst records that the containers list carries a shutdown-manager
		// $patch: delete entry next to entries that re-add the container. Strategic
		// merge removes every deleted key from the original list before it merges
		// the other entries, whatever the marker's position, so the composed entry
		// holds only the re-added fields, and a delete marker must precede it in
		// initContainers so the re-added container replaces the generated native
		// sidecar instead of merging into it (and inheriting, for example, its
		// httpGet readinessProbe next to a tcpSocket one).
		deleteFirst := false
		// deleteOnly records that the containers list only deletes shutdown-manager.
		// A shutdown-manager the patch supplies in initContainers then replaces the
		// generated native sidecar too.
		deleteOnly := false
		var renderedTarget *corev1.Container
		if containersListReplace {
			// Strategic merge drops delete markers from a replacement list and
			// keeps the other entries. Only markers means no shutdown-manager.
			kept := slices.DeleteFunc(slices.Clone(moved), isDeleteMarker)
			if len(kept) == 0 {
				kept = moved
			}
			movedEntry = nativeSidecarContainer(kept)
		} else {
			hasDelete := slices.ContainsFunc(moved, isDeleteMarker)
			initListReplace, initDelete := false, false
			if initContainers, ok := podSpec["initContainers"].([]any); ok {
				initListReplace = hasListLevelPatch(initContainers, "name")
				initDelete = slices.ContainsFunc(initContainers, func(item any) bool {
					entry, ok := item.(map[string]any)
					return ok && entry["name"] == shutdownManagerContainerName && isDeleteMarker(entry)
				})
			}
			switch {
			case hasDelete || initDelete:
				// The delete runs first, so the entries re-add the container from
				// nothing: a key an order list names but no entry has set yet does
				// not exist.
				renderedTarget = &corev1.Container{}
			case !initListReplace:
				renderedTarget = &pod.InitContainers[shutdownIdx]
			}
			for _, entry := range moved {
				if isDeleteMarker(entry) {
					continue
				}
				if movedEntry == nil {
					movedEntry = entry
				} else {
					movedEntry = mergeContainerPatchEntry(movedEntry, entry, renderedTarget)
				}
			}
			if movedEntry == nil {
				// Only delete markers: the patch removes the container.
				movedEntry = moved[0]
				deleteOnly = true
			} else {
				deleteFirst = hasDelete && !hasReplaceDirective(movedEntry)
			}
		}

		if retainKeys, ok := podSpec["$retainKeys"].([]any); ok && !slices.Contains(retainKeys, any("initContainers")) {
			// A PodSpec-level $retainKeys list without initContainers clears all init
			// containers (including the native sidecar) and rejects an added
			// initContainers field, so treat it like initContainers: null.
			if !containersListReplace {
				restoreLegacyShutdownManagerContainer(pod, shutdownIdx)
			}
			return patch, nil
		}

		initVal, hasInitContainers := podSpec["initContainers"]
		if !hasInitContainers {
			podSpec["initContainers"] = withShutdownManagerDeleteMarker(
				[]any{protectNativeSidecarRestartPolicy(movedEntry)}, 0, deleteFirst)
		} else {
			initContainers, ok := initVal.([]any)
			if !ok {
				// e.g. initContainers: null deletes all init containers (including the
				// native sidecar), so leave the patch untouched and keep the generated
				// defaults in the regular containers list the legacy entry merges into.
				if !containersListReplace {
					restoreLegacyShutdownManagerContainer(pod, shutdownIdx)
				}
				return patch, nil
			}

			existingIdx := -1
			listReplace, namedDelete := false, false
			for i, item := range initContainers {
				entry, ok := item.(map[string]any)
				if !ok {
					continue
				}
				name, hasName := entry["name"].(string)
				if hasName && name == shutdownManagerContainerName {
					if isDeleteMarker(entry) {
						namedDelete = true
						continue
					}
					if existingIdx < 0 {
						existingIdx = i
					}
					continue
				}
				if !hasName {
					if directive, ok := entry["$patch"].(string); ok {
						switch directive {
						case "delete":
							// List-level delete removes all init containers, including
							// the native sidecar.
							return patch, nil
						case "replace":
							listReplace = true
						}
					}
				}
			}

			switch {
			case existingIdx >= 0:
				existingEntry := initContainers[existingIdx].(map[string]any)
				// Explicit initContainers fields take precedence over legacy containers fields.
				initContainers[existingIdx] = protectNativeSidecarRestartPolicy(mergeContainerPatchEntry(movedEntry, existingEntry, renderedTarget))
				initContainers = withShutdownManagerDeleteMarker(initContainers, existingIdx, (deleteFirst || deleteOnly) && !hasReplaceOrDeleteDirective(existingEntry))
			case listReplace || namedDelete:
				// The patch removes the native sidecar and does not add it back. Leave
				// the patch untouched and keep the generated defaults in the regular
				// containers list the legacy entry merges into.
				if !containersListReplace {
					restoreLegacyShutdownManagerContainer(pod, shutdownIdx)
				}
				return patch, nil
			default:
				orderList, _ := podSpec[setElementOrderInitContainersKey].([]any)
				initContainers = insertInitContainerForOrder(initContainers, protectNativeSidecarRestartPolicy(movedEntry), orderList)
				initContainers = withShutdownManagerDeleteMarker(initContainers, len(initContainers), deleteFirst)
			}
			podSpec["initContainers"] = initContainers
		}

		ensureInSetElementOrder(podSpec, setElementOrderInitContainersKey, shutdownManagerContainerName)

		if containersListReplace {
			// Clear the rendered shutdown-manager init container to a stub with only
			// its merge key so StrategicMergePatch applies the moved entry without
			// inheriting generated defaults (such as the httpGet readinessProbe),
			// while keeping its position after any regular init containers.
			pod.InitContainers = slices.Clone(pod.InitContainers)
			pod.InitContainers[shutdownIdx] = corev1.Container{Name: shutdownManagerContainerName}
		}

		if len(remaining) == 0 {
			delete(podSpec, "containers")
			delete(podSpec, setElementOrderContainersKey)
		} else {
			podSpec["containers"] = remaining
			removeFromSetElementOrder(podSpec, setElementOrderContainersKey, shutdownManagerContainerName)
		}
	}

	rewritten, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("error marshaling rewritten shutdown-manager patch: %w", err)
	}

	return &egv1a1.KubernetesPatchSpec{
		Type:  patch.Type,
		Value: apiextensionsv1.JSON{Raw: rewritten},
	}, nil
}

// normalizeListReplaceMarkers rewrites every $patch: replace entry of the
// container lists, and of the keyed lists in their shutdown-manager entries, to
// a bare {"$patch": "replace"}. Strategic merge replaces the whole list whatever
// else such an entry holds, its merge key included, and then drops the entry.
func normalizeListReplaceMarkers(podSpec map[string]any) {
	normalize := func(list any) {
		items, _ := list.([]any)
		for i, item := range items {
			if entry, ok := item.(map[string]any); ok && hasReplaceDirective(entry) {
				items[i] = map[string]any{"$patch": "replace"}
			}
		}
	}
	for _, field := range []string{"containers", "initContainers"} {
		normalize(podSpec[field])
		items, _ := podSpec[field].([]any)
		for _, item := range items {
			if isNamedElementOrderEntry(item, shutdownManagerContainerName) {
				for listField := range containerListMergeKeys {
					normalize(item.(map[string]any)[listField])
				}
			}
		}
	}
}

// withShutdownManagerDeleteMarker inserts a shutdown-manager $patch: delete
// entry into the initContainers patch list at idx when enabled. Strategic merge
// removes every deleted key from the original list before it merges the other
// entries, so the marker deletes the generated native sidecar and the named
// shutdown-manager entry next to it is added as a new container, whatever the
// marker's position in the list.
func withShutdownManagerDeleteMarker(initContainers []any, idx int, enabled bool) []any {
	if !enabled {
		return initContainers
	}
	marker := map[string]any{"name": shutdownManagerContainerName, "$patch": "delete"}
	return slices.Insert(initContainers, min(max(idx, 0), len(initContainers)), any(marker))
}

// restoreLegacyShutdownManagerContainer adds the rendered shutdown-manager, as a
// regular container, to pod.Containers. It is used when a strategic merge patch
// removes the native sidecar init container (initContainers: null, a
// list-level $patch: replace, a named $patch: delete, or a PodSpec
// $retainKeys without initContainers), with or without a
// containers[name=shutdown-manager] entry, or when a JSONMerge patch replaces
// initContainers with a list that has no shutdown-manager. The unchanged patch then merges the legacy
// entry into the generated defaults, as it did before shutdown-manager moved to
// initContainers, instead of creating a partial container with no image.
func restoreLegacyShutdownManagerContainer(pod *corev1.PodSpec, shutdownIdx int) {
	if hasShutdownManagerContainer(pod.Containers) {
		return
	}
	legacy := *pod.InitContainers[shutdownIdx].DeepCopy()
	legacy.RestartPolicy = nil
	pod.Containers = append(slices.Clone(pod.Containers), legacy)
}

// strategicPatchDropsNativeSidecar reports whether a raw StrategicMerge PodSpec
// patch removes the shutdown-manager native sidecar init container without adding
// it back.
func strategicPatchDropsNativeSidecar(podSpec map[string]any) bool {
	if retainKeys, ok := podSpec["$retainKeys"].([]any); ok && !slices.Contains(retainKeys, any("initContainers")) {
		return true
	}
	initVal, has := podSpec["initContainers"]
	if !has {
		return false
	}
	initContainers, ok := initVal.([]any)
	if !ok {
		return true
	}
	hasShutdownManager, removed := false, false
	for _, item := range initContainers {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		directive, _ := entry["$patch"].(string)
		if name, hasName := entry["name"].(string); hasName {
			if name == shutdownManagerContainerName {
				if directive == "delete" {
					removed = true
				} else {
					hasShutdownManager = true
				}
			}
			continue
		}
		if directive == "replace" {
			removed = true
		}
	}
	return removed && !hasShutdownManager
}

// strategicPatchReplacesContainers reports whether a raw StrategicMerge PodSpec
// patch replaces or deletes the whole containers list (containers: null, or a
// list-level $patch: replace or delete entry), which also removed a legacy
// shutdown-manager regular container.
func strategicPatchReplacesContainers(podSpec map[string]any) bool {
	val, has := podSpec["containers"]
	if !has {
		return false
	}
	containers, ok := val.([]any)
	if !ok {
		return true
	}
	return slices.ContainsFunc(containers, func(item any) bool {
		entry, ok := item.(map[string]any)
		if !ok {
			return false
		}
		if _, hasName := entry["name"]; hasName {
			return false
		}
		directive, _ := entry["$patch"].(string)
		return directive == "replace" || directive == "delete"
	})
}

// hasNamedEntry reports whether list is a raw patch list holding an entry
// with the given name.
func hasNamedEntry(list any, name string) bool {
	items, ok := list.([]any)
	return ok && slices.ContainsFunc(items, func(item any) bool {
		return isNamedElementOrderEntry(item, name)
	})
}

// hasReplaceDirective reports whether the raw patch map carries a strategic
// merge "$patch": "replace" directive.
func hasReplaceDirective(m map[string]any) bool {
	return m["$patch"] == "replace"
}

// isDeleteMarker reports whether the raw patch list entry carries a strategic
// merge "$patch": "delete" directive.
func isDeleteMarker(entry map[string]any) bool {
	return entry["$patch"] == "delete"
}

// hasReplaceOrDeleteDirective reports whether the raw patch map carries a
// strategic merge "$patch": "replace" or "$patch": "delete" directive.
func hasReplaceOrDeleteDirective(m map[string]any) bool {
	directive, _ := m["$patch"].(string)
	return directive == "replace" || directive == "delete"
}

func isNamedElementOrderEntry(item any, name string) bool {
	entry, ok := item.(map[string]any)
	if !ok {
		return false
	}
	entryName, ok := entry["name"].(string)
	return ok && entryName == name
}

func findInSetElementOrder(orderList []any, name string) int {
	return slices.IndexFunc(orderList, func(item any) bool {
		return isNamedElementOrderEntry(item, name)
	})
}

// insertInitContainerForOrder appends movedEntry to initContainers unless
// orderList already places shutdown-manager ahead of an entry in initContainers,
// in which case movedEntry is inserted before the first such entry so the patch
// list stays consistent with $setElementOrder/initContainers.
func insertInitContainerForOrder(initContainers []any, movedEntry map[string]any, orderList []any) []any {
	targetIdx := findInSetElementOrder(orderList, shutdownManagerContainerName)
	if targetIdx >= 0 {
		for i, item := range initContainers {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, ok := entry["name"].(string)
			if !ok {
				continue
			}
			if idx := findInSetElementOrder(orderList, name); idx > targetIdx {
				return slices.Insert(initContainers, i, any(movedEntry))
			}
		}
	}
	return append(initContainers, movedEntry)
}

// ensureInSetElementOrder appends {"name": name} to podSpec[key] when key holds
// a non-empty $setElementOrder list that does not already reference name.
func ensureInSetElementOrder(podSpec map[string]any, key, name string) {
	orderList, ok := podSpec[key].([]any)
	if !ok || len(orderList) == 0 {
		return
	}
	if findInSetElementOrder(orderList, name) >= 0 {
		return
	}
	podSpec[key] = append(orderList, map[string]any{"name": name})
}

// removeFromSetElementOrder removes any entries matching name from podSpec[key]
// when key holds a $setElementOrder list, dropping the key if the list becomes empty.
func removeFromSetElementOrder(podSpec map[string]any, key, name string) {
	orderList, ok := podSpec[key].([]any)
	if !ok {
		return
	}
	filtered := make([]any, 0, len(orderList))
	for _, item := range orderList {
		if isNamedElementOrderEntry(item, name) {
			continue
		}
		filtered = append(filtered, item)
	}
	if len(filtered) == len(orderList) {
		return
	}
	if len(filtered) == 0 {
		delete(podSpec, key)
		return
	}
	podSpec[key] = filtered
}

// redirectShutdownManagerJSONMerge rewrites a JSONMerge podSpec patch in place,
// removing shutdown-manager entries from the replacement containers list and
// carrying them into initContainers as a native sidecar. It returns false when
// the patch should be left unchanged.
func redirectShutdownManagerJSONMerge(
	podSpec map[string]any,
	renderedInitContainers []corev1.Container,
	shutdownIdx int,
	moved []map[string]any,
	remaining []any,
) (bool, error) {
	initVal, hasInitContainers := podSpec["initContainers"]
	if !hasInitContainers {
		renderedListVal, err := decodeJSONValue(renderedInitContainers)
		if err != nil {
			return false, fmt.Errorf("error encoding rendered initContainers: %w", err)
		}
		renderedList, ok := renderedListVal.([]any)
		if !ok || shutdownIdx >= len(renderedList) {
			return false, fmt.Errorf("unexpected rendered initContainers JSON representation")
		}

		renderedList[shutdownIdx] = nativeSidecarContainer(moved)

		podSpec["initContainers"] = renderedList
		podSpec["containers"] = remaining
		return true, nil
	}

	initContainers, ok := initVal.([]any)
	if !ok {
		// e.g. initContainers: null or non-list: leave the patch unchanged.
		return false, nil
	}

	if hasNamedEntry(initContainers, shutdownManagerContainerName) {
		// Keep the user's initContainers entry and drop the containers one.
		podSpec["containers"] = remaining
		return true, nil
	}

	podSpec["initContainers"] = append(initContainers, nativeSidecarContainer(moved))
	podSpec["containers"] = remaining
	return true, nil
}

// nativeSidecarContainer builds the native sidecar init container entry from
// the shutdown-manager entries of a replacement containers list (JSONMerge or
// StrategicMerge with a list-level $patch: replace directive). The list
// replaces its entries outright, so the user's container is kept as given
// instead of being merged over the rendered defaults; only the fields a native
// sidecar requires (restartPolicy Always) are added on top.
func nativeSidecarContainer(moved []map[string]any) map[string]any {
	merged := make(map[string]any)
	for _, entry := range moved {
		merged = jsonMergePatchObject(merged, entry)
	}
	merged["restartPolicy"] = string(corev1.ContainerRestartPolicyAlways)
	return merged
}

// protectNativeSidecarRestartPolicy keeps the restartPolicy Always that the
// native sidecar requires on a shutdown-manager entry redirected by an ordinary
// strategic merge patch. A legacy containers entry may carry restartPolicy: null
// or a container-level $retainKeys list that omits restartPolicy; either would
// strip the policy from the rendered init container while its lifecycle hook and
// probes remain, which the API server rejects for a regular init container. An
// entry with $patch: delete is returned unchanged so explicit removal still works.
func protectNativeSidecarRestartPolicy(entry map[string]any) map[string]any {
	if entry["$patch"] == "delete" {
		return entry
	}
	out := maps.Clone(entry)
	out["restartPolicy"] = string(corev1.ContainerRestartPolicyAlways)
	if keys, ok := out["$retainKeys"].([]any); ok {
		retained := false
		for _, k := range keys {
			if name, ok := k.(string); ok && name == "restartPolicy" {
				retained = true
				break
			}
		}
		if !retained {
			out["$retainKeys"] = append(slices.Clone(keys), "restartPolicy")
		}
	}
	return out
}

// decodeJSONValue marshals v to JSON and decodes it into generic Go values
// using json.Number so integer fields preserve exact formatting.
func decodeJSONValue(v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// jsonMergePatchObject applies an RFC 7386 JSON Merge Patch to target without
// mutating either input map.
func jsonMergePatchObject(target, patch map[string]any) map[string]any {
	merged := maps.Clone(target)
	if merged == nil {
		merged = make(map[string]any, len(patch))
	}
	for k, patchVal := range patch {
		if patchVal == nil {
			delete(merged, k)
			continue
		}
		merged[k] = jsonMergePatchValue(merged[k], patchVal)
	}
	return merged
}

func jsonMergePatchValue(target, patch any) any {
	patchMap, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	targetMap, _ := target.(map[string]any)
	return jsonMergePatchObject(targetMap, patchMap)
}

// mergeContainerPatchEntry merges two raw JSON container patch maps while
// preserving explicit null values and strategic merge directives. On conflict,
// override takes precedence over base. When rendered is non-nil, its existing
// list order seeds composeSetElementOrder for fields in containerListMergeKeys.
func mergeContainerPatchEntry(base, override map[string]any, rendered *corev1.Container) map[string]any {
	if hasReplaceOrDeleteDirective(override) || base["$patch"] == "delete" {
		return override
	}
	if hasReplaceDirective(base) {
		rendered = nil
	}
	merged := make(map[string]any, len(base)+len(override))
	maps.Copy(merged, base)
	for k, overrideVal := range override {
		baseVal, exists := merged[k]
		if !exists {
			merged[k] = overrideVal
			continue
		}
		if baseVal == nil {
			merged[k] = replaceAfterDelete(overrideVal, containerListMergeKeys[k])
			continue
		}
		if mergeKey, ok := containerListMergeKeys[k]; ok {
			baseList, baseIsList := baseVal.([]any)
			overrideList, overrideIsList := overrideVal.([]any)
			if baseIsList && overrideIsList {
				// Applied to a list the container already has, repeated entries
				// for a key fold into one element. A new or replaced list keeps
				// them all, and a later patch then edits only the first.
				folds := len(renderedContainerListKeys(rendered, k)) > 0 && !hasListLevelPatch(baseList, mergeKey)
				merged[k] = mergeRawJSONListByKey(baseList, overrideList, mergeKey, folds)
				continue
			}
		}
		merged[k] = mergeRawJSONValue(baseVal, overrideVal)
	}
	composeRetainKeys(base, override, merged, containerListMergeKeys)
	for field, mergeKey := range containerListMergeKeys {
		composeSetElementOrder(base, override, merged, rendered, field, mergeKey)
	}
	return merged
}

// composeSetElementOrder fixes the $setElementOrder/<field> directive of
// merged, the combination of two raw container patch maps base and override,
// so that applying merged once yields the same element order as applying base
// and then override with strategic merge.
//
// In k8s.io/apimachinery/pkg/util/strategicpatch, applying a patch with a
// $setElementOrder list (or a plain keyed list when no directive is present)
// partitions the merged list into patch items (ordered by the patch's order
// list) and server-only items (in the prior list's order), then interleaves
// them with mergeSortedSlice: a server-only item precedes a patch item only
// when both existed in the prior list and the server-only item came earlier;
// otherwise the patch item comes first (so new items in override precede items
// contributed only by base).
//
// When rendered is non-nil, its current list order for field is used as the
// starting order: base is simulated onto the rendered order and override onto
// that result, so keys already in the rendered container (such as
// ENVOY_POD_NAMESPACE) anchor relative positions accurately. If neither patch
// carried a directive but applying merged[field] alone to rendered would not
// reproduce the simulated sequential order, a $setElementOrder directive is
// emitted to pin it. When rendered is nil, the prior order is derived only from
// base.
func composeSetElementOrder(base, override, merged map[string]any, rendered *corev1.Container, field, mergeKey string) {
	orderKey := "$setElementOrder/" + field
	baseOrder, baseHas := base[orderKey].([]any)
	overrideOrder, overrideHas := override[orderKey].([]any)
	// Without either directive, strategic merge still orders each patch's
	// keyed entries by the patch list itself, so two plain keyed lists need the
	// same composition; reorder merged[field] and emit a directive only if
	// rendered keys prevent the plain merged list from reproducing the
	// sequential order on its own.
	listOnly := false
	if !baseHas && !overrideHas {
		_, baseIsList := base[field].([]any)
		_, overrideIsList := override[field].([]any)
		if !baseIsList || !overrideIsList {
			return
		}
		listOnly = true
	}
	listVal, hasList := merged[field]
	var list []any
	if hasList {
		var ok bool
		list, ok = listVal.([]any)
		if !ok {
			// e.g. field: null deletes the whole list, so no ordering applies.
			delete(merged, orderKey)
			return
		}
	}

	// A list-level $patch (replace or delete) in override discards base's list
	// and ordering; keep override's directive if it has one, or drop base's.
	if overrideList, ok := override[field].([]any); ok && hasListLevelPatch(overrideList, mergeKey) {
		if !overrideHas {
			delete(merged, orderKey)
		}
		return
	}

	var orderKeys []any
	var renderedKeys []any
	if rendered != nil {
		renderedKeys = renderedContainerListKeys(rendered, field)
		afterBase := simulateListOrder(renderedKeys, base, field, mergeKey)
		orderKeys = simulateListOrder(afterBase, override, field, mergeKey)
	} else {
		// Effective order base establishes in the list before override runs.
		var baseKeys []any
		baseCleared := false
		if baseVal, exists := base[field]; exists && baseVal == nil {
			baseCleared = true
		} else if baseRetain, ok := base["$retainKeys"].([]any); ok && !slices.Contains(baseRetain, any(field)) {
			baseCleared = true
		}
		if !baseCleared {
			if baseHas && len(baseOrder) > 0 {
				baseKeys = extractListMergeKeys(baseOrder, mergeKey)
			}
			if baseList, ok := base[field].([]any); ok {
				for _, k := range extractListMergeKeys(baseList, mergeKey) {
					if !slices.Contains(baseKeys, k) {
						baseKeys = append(baseKeys, k)
					}
				}
			}
		}

		// Effective order override applies: its $setElementOrder list if present,
		// otherwise the non-deleted keyed entries of override[field].
		var overrideKeys []any
		if overrideHas {
			overrideKeys = extractListMergeKeys(overrideOrder, mergeKey)
		} else if overrideList, ok := override[field].([]any); ok {
			overrideKeys = extractListMergeKeys(overrideList, mergeKey)
		}

		// Keys explicitly deleted by override (and not re-added in overrideKeys)
		// do not survive sequential merge as server-only items.
		var overrideDeleted []any
		if overrideList, ok := override[field].([]any); ok {
			for _, item := range overrideList {
				m, ok := item.(map[string]any)
				if !ok || m["$patch"] != "delete" {
					continue
				}
				if k, ok := m[mergeKey]; ok && isComparableJSONScalar(k) && !slices.Contains(overrideKeys, k) {
					overrideDeleted = append(overrideDeleted, k)
				}
			}
		}

		// Server-only items with respect to override: keys base placed that
		// override neither names nor deletes, kept in base's order.
		baseOnly := make([]any, 0, len(baseKeys))
		for _, k := range baseKeys {
			if !slices.Contains(overrideKeys, k) && !slices.Contains(overrideDeleted, k) {
				baseOnly = append(baseOnly, k)
			}
		}

		if overrideHas && len(overrideOrder) == 0 {
			orderKeys = simulateListOrder(baseKeys, override, field, mergeKey)
		} else {
			orderKeys = mergeSortedKeySlices(baseOnly, overrideKeys, baseKeys)
		}
	}

	if hasList {
		// Reorder only the keyed, non-deleted entries among their own slots so
		// deletions and list-level directives stay where they were.
		var slots []int
		var entries []any
		for i, item := range list {
			if _, ok := listItemMergeKey(item, mergeKey); ok {
				slots = append(slots, i)
				entries = append(entries, item)
			}
		}
		slices.SortStableFunc(entries, func(a, b any) int {
			ka, _ := listItemMergeKey(a, mergeKey)
			kb, _ := listItemMergeKey(b, mergeKey)
			return slices.Index(orderKeys, ka) - slices.Index(orderKeys, kb)
		})
		sorted := slices.Clone(list)
		for i, slot := range slots {
			sorted[slot] = entries[i]
		}
		merged[field] = sorted
	}

	if rendered == nil {
		if !listOnly {
			merged[orderKey] = makeSetElementOrderList(orderKeys, merged[field], mergeKey)
		}
		return
	}

	if !listOnly {
		if len(orderKeys) > 0 {
			merged[orderKey] = makeSetElementOrderList(orderKeys, merged[field], mergeKey)
		} else {
			delete(merged, orderKey)
		}
		return
	}

	if len(orderKeys) > 0 && !slices.Equal(simulateListOrder(renderedKeys, merged, field, mergeKey), orderKeys) {
		merged[orderKey] = makeSetElementOrderList(orderKeys, merged[field], mergeKey)
	}
}

func listItemMergeKey(item any, mergeKey string) (any, bool) {
	m, ok := item.(map[string]any)
	if !ok || m["$patch"] == "delete" {
		return nil, false
	}
	k, ok := m[mergeKey]
	if !ok || !isComparableJSONScalar(k) {
		return nil, false
	}
	return k, true
}

func extractListMergeKeys(items []any, mergeKey string) []any {
	var keys []any
	for _, item := range items {
		if k, ok := listItemMergeKey(item, mergeKey); ok && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

// makeSetElementOrderList builds the $setElementOrder list for keys. Strategic
// merge matches the patch list against it entry by entry, so a key that list
// names more than once is repeated here as often.
func makeSetElementOrderList(keys []any, list any, mergeKey string) []any {
	counts := map[any]int{}
	items, _ := list.([]any)
	for _, item := range items {
		if k, ok := listItemMergeKey(item, mergeKey); ok {
			counts[k]++
		}
	}
	order := make([]any, 0, max(len(keys), len(items)))
	for _, k := range keys {
		for range max(1, counts[k]) {
			order = append(order, map[string]any{mergeKey: k})
		}
	}
	return order
}

// mergeSortedKeySlices interleaves left (server-only keys) and right (patch keys)
// following mergeSortedSlice in k8s.io/apimachinery/pkg/util/strategicpatch:
// a left key precedes a right key only when both exist in serverOrder and left
// came earlier; otherwise the right key comes first.
func mergeSortedKeySlices(left, right, serverOrder []any) []any {
	order := make([]any, 0, len(left)+len(right))
	i, j := 0, 0
	for i < len(left) && j < len(right) {
		li := slices.Index(serverOrder, left[i])
		ri := slices.Index(serverOrder, right[j])
		if li >= 0 && ri >= 0 && li < ri {
			order = append(order, left[i])
			i++
		} else {
			order = append(order, right[j])
			j++
		}
	}
	order = append(order, left[i:]...)
	order = append(order, right[j:]...)
	return order
}

// renderedContainerListKeys returns the deduplicated merge-key values of field
// in rendered in list order for every field in containerListMergeKeys.
func renderedContainerListKeys(rendered *corev1.Container, field string) []any {
	if rendered == nil {
		return nil
	}
	var keys []any
	add := func(k any) {
		if !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	switch field {
	case "env":
		for _, e := range rendered.Env {
			add(e.Name)
		}
	case "ports":
		for _, p := range rendered.Ports {
			add(json.Number(strconv.FormatInt(int64(p.ContainerPort), 10)))
		}
	case "volumeDevices":
		for _, d := range rendered.VolumeDevices {
			add(d.DevicePath)
		}
	case "volumeMounts":
		for _, m := range rendered.VolumeMounts {
			add(m.MountPath)
		}
	}
	return keys
}

// simulateListOrder computes the resulting merge-key order after applying raw
// container patch map patch to a list whose current key order is prior,
// following k8s.io/apimachinery/pkg/util/strategicpatch.
func simulateListOrder(prior []any, patch map[string]any, field, mergeKey string) []any {
	if patch["$patch"] == "delete" {
		return nil
	}
	if hasReplaceDirective(patch) {
		prior = nil
	}
	if retain, ok := patch["$retainKeys"].([]any); ok && !slices.Contains(retain, any(field)) {
		prior = nil
	}

	orderKey := "$setElementOrder/" + field
	patchOrder, hasOrder := patch[orderKey].([]any)
	fieldVal, hasField := patch[field]
	if hasField && fieldVal == nil {
		return nil
	}
	patchList, hasList := fieldVal.([]any)
	if !hasList && !hasOrder {
		return slices.Clone(prior)
	}

	if hasList && hasListLevelPatch(patchList, mergeKey) {
		if hasListLevelDeleteOnly(patchList, mergeKey) {
			return nil
		}
		listKeys := extractListMergeKeys(patchList, mergeKey)
		if hasOrder && len(patchOrder) > 0 {
			ordered := make([]any, 0, len(listKeys))
			for _, k := range extractListMergeKeys(patchOrder, mergeKey) {
				if slices.Contains(listKeys, k) {
					ordered = append(ordered, k)
				}
			}
			for _, k := range listKeys {
				if !slices.Contains(ordered, k) {
					ordered = append(ordered, k)
				}
			}
			return ordered
		}
		return listKeys
	}

	// Keys deleted by patch[field] are removed from prior before merging.
	var deleted []any
	if hasList {
		for _, item := range patchList {
			m, ok := item.(map[string]any)
			if !ok || m["$patch"] != "delete" {
				continue
			}
			if k, ok := m[mergeKey]; ok && isComparableJSONScalar(k) && !slices.Contains(deleted, k) {
				deleted = append(deleted, k)
			}
		}
	}

	origAfterDelete := make([]any, 0, len(prior))
	for _, k := range prior {
		if !slices.Contains(deleted, k) {
			origAfterDelete = append(origAfterDelete, k)
		}
	}

	var listKeys []any
	if hasList {
		listKeys = extractListMergeKeys(patchList, mergeKey)
	}

	// With an explicit empty $setElementOrder list, strategic merge treats every
	// item as server-only: existing items keep their order and new ones go last.
	if hasOrder && len(patchOrder) == 0 {
		order := slices.Clone(origAfterDelete)
		for _, k := range listKeys {
			if !slices.Contains(order, k) {
				order = append(order, k)
			}
		}
		return order
	}

	var patchKeys []any
	if hasOrder {
		for _, k := range extractListMergeKeys(patchOrder, mergeKey) {
			if slices.Contains(origAfterDelete, k) || slices.Contains(listKeys, k) {
				patchKeys = append(patchKeys, k)
			}
		}
	} else {
		patchKeys = listKeys
	}

	serverOnly := make([]any, 0, len(origAfterDelete))
	for _, k := range origAfterDelete {
		if !slices.Contains(patchKeys, k) {
			serverOnly = append(serverOnly, k)
		}
	}

	return mergeSortedKeySlices(serverOnly, patchKeys, origAfterDelete)
}

func hasListLevelDeleteOnly(list []any, mergeKey string) bool {
	hasDelete := false
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if _, hasKey := m[mergeKey]; hasKey {
			continue
		}
		switch m["$patch"] {
		case "replace":
			return false
		case "delete":
			hasDelete = true
		}
	}
	return hasDelete
}

func mergeRawJSONValue(baseVal, overrideVal any) any {
	if baseVal == nil {
		return replaceAfterDelete(overrideVal, "")
	}
	baseMap, baseIsMap := baseVal.(map[string]any)
	overrideMap, overrideIsMap := overrideVal.(map[string]any)
	if !baseIsMap || !overrideIsMap {
		return overrideVal
	}
	if hasReplaceOrDeleteDirective(overrideMap) {
		return overrideMap
	}
	if baseMap["$patch"] == "delete" {
		return replaceAfterDelete(overrideMap, "")
	}
	merged := make(map[string]any, len(baseMap)+len(overrideMap))
	maps.Copy(merged, baseMap)
	for k, v := range overrideMap {
		if existing, exists := merged[k]; exists {
			merged[k] = mergeRawJSONValue(existing, v)
		} else {
			merged[k] = v
		}
	}
	composeRetainKeys(baseMap, overrideMap, merged, nil)
	return merged
}

// composeRetainKeys fixes the $retainKeys directive of merged, the combination
// of two raw patch maps base and override, so that applying merged once matches
// applying base and then override. A $retainKeys list clears every field it
// does not name, and the API server rejects a patch map that sets a field its
// own $retainKeys list leaves out. So the composed list keeps the keys both
// lists retain plus the fields override sets; base fields a later override
// $retainKeys clears are dropped; and override fields that base's $retainKeys
// had already cleared replace the generated value instead of merging into it.
// listMergeKeys names the fields of these maps that are merge-keyed lists.
func composeRetainKeys(base, override, merged map[string]any, listMergeKeys map[string]string) {
	baseKeys, baseHas := base["$retainKeys"].([]any)
	overrideKeys, overrideHas := override["$retainKeys"].([]any)
	if !baseHas && !overrideHas {
		return
	}
	isField := func(k string) bool { return !strings.HasPrefix(k, "$") }

	if overrideHas {
		for k := range base {
			if _, inOverride := override[k]; isField(k) && !inOverride && !slices.Contains(overrideKeys, any(k)) {
				delete(merged, k)
			}
		}
	}
	if baseHas {
		for k, v := range override {
			if _, inBase := base[k]; isField(k) && v != nil && !inBase && !slices.Contains(baseKeys, any(k)) {
				merged[k] = replaceAfterDelete(v, listMergeKeys[k])
			}
		}
	}

	var composed []any
	switch {
	case baseHas && overrideHas:
		for _, k := range baseKeys {
			if slices.Contains(overrideKeys, k) {
				composed = append(composed, k)
			}
		}
	case baseHas:
		composed = slices.Clone(baseKeys)
	default:
		composed = slices.Clone(overrideKeys)
	}
	fields := make([]string, 0, len(override))
	for k, v := range override {
		if isField(k) && v != nil && !slices.Contains(composed, any(k)) {
			fields = append(fields, k)
		}
	}
	slices.Sort(fields)
	for _, k := range fields {
		composed = append(composed, k)
	}
	if composed == nil {
		composed = []any{}
	}
	merged["$retainKeys"] = composed
}

// replaceAfterDelete composes an explicit null (a strategic merge delete)
// followed by overrideVal. Applied one after the other, the null removes the
// generated value and overrideVal then stands alone; merged into one entry,
// overrideVal would instead merge into the generated value. A map therefore
// carries $patch: replace, and a merge-keyed list of maps a {"$patch": "replace"}
// element, so the composed entry still discards what the null deleted. Atomic
// lists are replaced whole by a strategic merge already, and a directive element
// in one would be applied verbatim as an empty list item, so they are returned
// unchanged. mergeKey names the list's merge key, empty for an atomic list.
func replaceAfterDelete(overrideVal any, mergeKey string) any {
	switch v := overrideVal.(type) {
	case map[string]any:
		if isDeleteMarker(v) {
			// The field is already gone, so it stays absent. The directive alone
			// would leave an empty object in place of the generated value.
			return nil
		}
		if _, hasPatch := v["$patch"]; hasPatch {
			return v
		}
		out := maps.Clone(v)
		out["$patch"] = "replace"
		return out
	case []any:
		if mergeKey == "" {
			return v
		}
		// An empty merge-keyed list after a null still has to clear the
		// generated entries, so it composes to a lone replace directive.
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				// A list of scalars is replaced whole by a strategic merge anyway.
				return v
			}
			// A directive without the merge key is list-level; one carrying
			// it (a keyed delete) still needs the replace marker before it.
			if _, hasPatch := m["$patch"]; hasPatch {
				if _, hasKey := m[mergeKey]; !hasKey {
					return v
				}
			}
		}
		return append([]any{map[string]any{"$patch": "replace"}}, v...)
	default:
		return overrideVal
	}
}

func hasListLevelPatch(list []any, mergeKey string) bool {
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			if _, hasKey := m[mergeKey]; !hasKey {
				if hasReplaceOrDeleteDirective(m) {
					return true
				}
			}
		}
	}
	return false
}

// keyedDeletesFirst returns a copy of list with its keyed $patch: delete entries
// moved to the front, keeping the relative order otherwise. Strategic merge
// applies a list's deletions before merging its other entries, wherever the
// delete markers sit in the list.
func keyedDeletesFirst(list []any, mergeKey string) []any {
	deletes := make([]any, 0, len(list))
	var others []any
	for _, item := range list {
		if m, ok := item.(map[string]any); ok && m["$patch"] == "delete" {
			if _, hasKey := m[mergeKey]; hasKey {
				deletes = append(deletes, item)
				continue
			}
		}
		others = append(others, item)
	}
	return append(deletes, others...)
}

// mergeRawJSONListByKey composes two raw patch lists by merge key. folds says
// that strategic merge will fold repeated base entries for a key into one
// element, so that an override entry must land on the last of them to win.
// Otherwise it edits the first, as strategic merge does.
func mergeRawJSONListByKey(base, override []any, mergeKey string, folds bool) []any {
	if hasListLevelPatch(override, mergeKey) {
		return override
	}
	result := keyedDeletesFirst(base, mergeKey)
	for _, item := range keyedDeletesFirst(override, mergeKey) {
		oMap, ok := item.(map[string]any)
		if !ok {
			result = append(result, item)
			continue
		}
		oKey, hasKey := oMap[mergeKey]
		if !hasKey || !isComparableJSONScalar(oKey) {
			result = append(result, item)
			continue
		}
		if oMap["$patch"] == "delete" {
			// A list may name the same key more than once, and strategic merge
			// folds those entries into one element. The delete removes that
			// element, so drop every accumulated entry for the key.
			result = slices.DeleteFunc(result, func(r any) bool {
				rMap, ok := r.(map[string]any)
				return ok && rMap[mergeKey] == oKey
			})
			result = append(result, item)
			continue
		}
		// A delete marker matches only when nothing re-added the key after it:
		// later entries apply to the re-added element.
		idx := -1
		for i := range result {
			bMap, ok := result[i].(map[string]any)
			if !ok {
				continue
			}
			if bKey, ok := bMap[mergeKey]; !ok || !isComparableJSONScalar(bKey) || bKey != oKey {
				continue
			}
			idx = i
			if !folds && bMap["$patch"] != "delete" {
				break
			}
		}
		switch {
		case idx < 0:
			result = append(result, item)
		case !hasReplaceOrDeleteDirective(oMap) && result[idx].(map[string]any)["$patch"] == "delete":
			// A keyed delete followed by a re-add of the same key: keep both
			// entries so the strategic merge removes the generated element
			// before adding the new one, instead of merging the new fields
			// into the generated element.
			result = append(result, item)
		default:
			result[idx] = mergeRawJSONValue(result[idx], oMap)
		}
	}
	return result
}

func isComparableJSONScalar(v any) bool {
	switch v.(type) {
	case string, json.Number, bool:
		return true
	default:
		return false
	}
}

func expectedTerminationGracePeriodSeconds(cfg *egv1a1.ShutdownConfig) *int64 {
	s := 360 // default
	if cfg != nil && cfg.DrainTimeout != nil {
		d, err := time.ParseDuration(string(*cfg.DrainTimeout))
		if err != nil {
			return nil
		}
		s = int(d.Seconds() + 300) // 5 minutes longer than drain timeout
	}
	return new(int64(s))
}

func (r *ResourceRender) getPodSpec(
	containers, initContainers []corev1.Container,
	pod *egv1a1.KubernetesPodSpec,
	proxyConfig *egv1a1.EnvoyProxy,
) corev1.PodSpec {
	return corev1.PodSpec{
		AutomountServiceAccountToken:  new(false),
		Containers:                    containers,
		InitContainers:                initContainers,
		ServiceAccountName:            infracommon.ServiceAccountName(r.infra.Config, r.Name()),
		TerminationGracePeriodSeconds: expectedTerminationGracePeriodSeconds(proxyConfig.Spec.Shutdown),
		DNSPolicy:                     corev1.DNSClusterFirst,
		RestartPolicy:                 corev1.RestartPolicyAlways,
		SchedulerName:                 "default-scheduler",
		SecurityContext:               pod.SecurityContext,
		Affinity:                      pod.Affinity,
		Tolerations:                   pod.Tolerations,
		Volumes:                       r.expectedVolumes(pod),
		ImagePullSecrets:              pod.ImagePullSecrets,
		NodeSelector:                  pod.NodeSelector,
		TopologySpreadConstraints:     pod.TopologySpreadConstraints,
		PriorityClassName:             ptr.Deref(pod.PriorityClassName, ""),
	}
}

func (r *ResourceRender) getPodAnnotations(resourceAnnotation map[string]string, pod *egv1a1.KubernetesPodSpec) map[string]string {
	podAnnotations := map[string]string{}
	if enablePrometheus(r.infra) {
		podAnnotations["prometheus.io/path"] = "/stats/prometheus" // TODO: make this configurable
		podAnnotations["prometheus.io/scrape"] = "true"
		podAnnotations["prometheus.io/port"] = strconv.Itoa(bootstrap.EnvoyStatsPort)
	}
	maps.Copy(podAnnotations, resourceAnnotation)
	maps.Copy(podAnnotations, pod.Annotations)

	if len(podAnnotations) == 0 {
		podAnnotations = nil
	}

	return podAnnotations
}

func (r *ResourceRender) getLabels() (map[string]string, error) {
	// Set the labels based on the owning gateway name.
	resourceLabels := r.objectLabels(r.infra.GetProxyMetadata().Labels)
	if OwningGatewayLabelsAbsent(resourceLabels) {
		return nil, fmt.Errorf("missing owning gateway labels")
	}

	return resourceLabels, nil
}

func (r *ResourceRender) getPodLabels(pod *egv1a1.KubernetesPodSpec) map[string]string {
	// Copy into a fresh map so the pod-spec labels are not written back into the
	// shared infra metadata map (which also feeds getLabels/stableSelector).
	podLabels := map[string]string{}
	maps.Copy(podLabels, r.infra.GetProxyMetadata().Labels)
	maps.Copy(podLabels, pod.Labels)

	return r.objectLabels(podLabels)
}

// OwningGatewayLabelsAbsent Check if labels are missing some OwningGatewayLabels
func OwningGatewayLabelsAbsent(labels map[string]string) bool {
	return (len(labels[gatewayapi.OwningGatewayNameLabel]) == 0 ||
		len(labels[gatewayapi.OwningGatewayNamespaceLabel]) == 0) &&
		len(labels[gatewayapi.OwningGatewayClassLabel]) == 0
}
