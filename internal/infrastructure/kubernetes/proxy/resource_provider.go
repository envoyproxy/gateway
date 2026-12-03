// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package proxy

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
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

func (r *ResourceRender) serviceAccountName() string {
	prov := apihelpers.GetEnvoyProxyKubeProvider(apihelpers.GetEnvoyProxyProvider(r.infra.GetProxyConfig()))
	if prov != nil &&
		prov.EnvoyServiceAccount != nil &&
		prov.EnvoyServiceAccount.Name != nil {
		return *prov.EnvoyServiceAccount.Name
	}

	return r.Name()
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
// in ControllerNamespace mode.
func (r *ResourceRender) validatePodSpec(pod *corev1.PodSpec) error {
	if r.GatewayNamespaceMode {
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
			Name:            r.serviceAccountName(),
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

	// Get expected bootstrap configurations rendered ProxyContainers
	containers, sidecarInit, err := expectedProxyContainers(r.infra, deploymentConfig.Container, proxyConfig.Spec.Shutdown, r.ShutdownManager, r.TopologyInjectorDisabled, r.ControllerNamespace(), r.DNSDomain, r.GatewayNamespaceMode, r.KubernetesVersion)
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
					ServiceAccountName:            r.serviceAccountName(),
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

	// apply merge patch to deployment
	if deployment, err = utils.MergeWithPatch(deployment, deploymentConfig.Patch, r.EnvoyProxyPatchDisabled); err != nil {
		return nil, err
	}

	// A patch entry targeting containers[name=shutdown-manager] must land on the
	// native sidecar init container instead of adding a duplicate regular container.
	if err := r.redirectShutdownManagerPatch(&deployment.Spec.Template.Spec); err != nil {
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

	// apply merge patch to DaemonSet
	if daemonSet, err = utils.MergeWithPatch(daemonSet, daemonSetConfig.Patch, r.EnvoyProxyPatchDisabled); err != nil {
		return nil, err
	}

	// A patch entry targeting containers[name=shutdown-manager] must land on the
	// native sidecar init container instead of adding a duplicate regular container.
	if err := r.redirectShutdownManagerPatch(&daemonSet.Spec.Template.Spec); err != nil {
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

// redirectShutdownManagerPatch moves a shutdown-manager entry that a user patch
// added to the regular container list onto the native sidecar init container.
//
// Patches written for the legacy layout target containers[name=shutdown-manager].
// On Kubernetes 1.33+ that name only exists as an init container, so applying
// such a patch would add a duplicate regular container and the API server would
// reject the pod template, because container names must be unique across
// containers and initContainers. Strategic-merging the patched entry onto the
// init container keeps the native sidecar settings, restartPolicy: Always and
// the native startup probe, unless the patch explicitly overrides them.
func (r *ResourceRender) redirectShutdownManagerPatch(pod *corev1.PodSpec) error {
	if !supportsNativeSidecar(r.KubernetesVersion) {
		return nil
	}

	patchIdx := slices.IndexFunc(pod.Containers, func(c corev1.Container) bool {
		return c.Name == shutdownManagerContainerName
	})
	if patchIdx < 0 {
		return nil
	}

	initIdx := slices.IndexFunc(pod.InitContainers, func(c corev1.Container) bool {
		return c.Name == shutdownManagerContainerName
	})
	if initIdx < 0 {
		// The patch already removed the native sidecar, so no duplicate name
		// conflict is possible; keep the patched regular container as-is.
		return nil
	}

	merged, err := utils.Merge(pod.InitContainers[initIdx], pod.Containers[patchIdx], egv1a1.StrategicMerge)
	if err != nil {
		return fmt.Errorf("error merging shutdown-manager patch onto the native sidecar: %w", err)
	}
	pod.InitContainers[initIdx] = merged
	pod.Containers = slices.Delete(pod.Containers, patchIdx, patchIdx+1)

	return nil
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
		ServiceAccountName:            r.serviceAccountName(),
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
