// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ratelimit

import (
	_ "embed"
	"maps"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/common"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/resource"
	"github.com/envoyproxy/gateway/internal/utils"
)

// ResourceKind indicates the main resources of envoy-ratelimit,
// but also the key for the uid of their ownerReference.
const (
	ResourceKindService        = "Service"
	ResourceKindDeployment     = "Deployment"
	ResourceKindServiceAccount = "ServiceAccount"
	appsAPIVersion             = "apps/v1"
)

//go:embed statsd_conf.yaml
var statsConf string

type ResourceRender struct {
	// namespace is the Namespace used for managed infra.
	namespace string

	rateLimit           *egv1a1.RateLimit
	rateLimitDeployment *egv1a1.KubernetesDeploymentSpec
	rateLimitHpa        *egv1a1.KubernetesHorizontalPodAutoscalerSpec
	rateLimitPdb        *egv1a1.KubernetesPodDisruptionBudgetSpec

	// ownerReferenceUID store the uid of its owner reference.
	ownerReferenceUID map[string]types.UID
}

// NewResourceRender returns a new ResourceRender.
func NewResourceRender(ns string, gateway *egv1a1.EnvoyGateway, ownerReferenceUID map[string]types.UID) *ResourceRender {
	prov := apihelpers.GetEnvoyGatewayKubeProvider(apihelpers.GetEnvoyGatewayProvider(gateway))

	render := &ResourceRender{
		namespace:           ns,
		rateLimit:           gateway.RateLimit,
		rateLimitDeployment: prov.RateLimitDeployment,
		rateLimitHpa:        prov.RateLimitHpa,
		rateLimitPdb:        prov.RateLimitPDB,
		ownerReferenceUID:   ownerReferenceUID,
	}

	return render
}

func (r *ResourceRender) Name() string {
	return InfraName
}

func (r *ResourceRender) Namespace() string {
	return r.namespace
}

func (r *ResourceRender) LabelSelector() labels.Selector {
	return labels.SelectorFromSet(rateLimitLabels())
}

func enablePrometheus(rl *egv1a1.RateLimit) bool {
	if rl != nil &&
		rl.Telemetry != nil &&
		rl.Telemetry.Metrics != nil &&
		rl.Telemetry.Metrics.Prometheus != nil {
		return !rl.Telemetry.Metrics.Prometheus.Disable
	}

	return true
}

// ConfigMap returns the expected rate limit ConfigMap based on the provided infra.
func (r *ResourceRender) ConfigMap(_ string) (*corev1.ConfigMap, error) {
	if !enablePrometheus(r.rateLimit) {
		return nil, nil
	}
	return newStatsdConfigMap(r.Namespace(), "statsd-exporter-config", rateLimitLabels(), r.ownerReferences()), nil
}

// newStatsdConfigMap returns the statsd exporter ConfigMap of an RLS.
func newStatsdConfigMap(namespace, name string, labels map[string]string, ownerReferences []metav1.OwnerReference) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{
			Kind:       "ConfigMap",
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       namespace,
			Name:            name,
			Labels:          labels,
			OwnerReferences: ownerReferences,
		},
		Data: map[string]string{
			"conf.yaml": statsConf,
		},
	}
}

// Service returns the expected rate limit Service based on the provided infra.
func (r *ResourceRender) Service() (*corev1.Service, error) {
	svc := newService(InfraName, r.Namespace(), rateLimitLabels(), enablePrometheus(r.rateLimit))

	if r.ownerReferenceUID != nil {
		if uid, ok := r.ownerReferenceUID[ResourceKindService]; ok {
			svc.OwnerReferences = []metav1.OwnerReference{
				{
					Kind:       ResourceKindService,
					APIVersion: "v1",
					Name:       "envoy-gateway",
					UID:        uid,
				},
			}
		}
	}

	return svc, nil
}

// newService returns a rate limit Service selecting the pods with labels.
func newService(name, namespace string, labels map[string]string, prometheus bool) *corev1.Service {
	ports := []corev1.ServicePort{
		{
			Name:       "http",
			Protocol:   corev1.ProtocolTCP,
			Port:       InfraGRPCPort,
			TargetPort: intstr.IntOrString{IntVal: InfraGRPCPort},
		},
	}

	if prometheus {
		metricsPort := corev1.ServicePort{
			Name:       "metrics",
			Protocol:   corev1.ProtocolTCP,
			Port:       PrometheusPort,
			TargetPort: intstr.IntOrString{IntVal: PrometheusPort},
		}
		ports = append(ports, metricsPort)
	}

	kubernetesServiceSpec := &egv1a1.KubernetesServiceSpec{
		Type: apihelpers.GetKubernetesServiceType(egv1a1.ServiceTypeClusterIP),
	}
	serviceSpec := resource.ExpectedServiceSpec(kubernetesServiceSpec)
	serviceSpec.Ports = ports
	serviceSpec.Selector = resource.GetSelector(labels).MatchLabels

	return &corev1.Service{
		TypeMeta: metav1.TypeMeta{
			Kind:       ResourceKindService,
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      name,
			Labels:    labels,
		},
		Spec: serviceSpec,
	}
}

// ServiceAccount returns the expected rateLimit serviceAccount.
func (r *ResourceRender) ServiceAccount() (*corev1.ServiceAccount, error) {
	var ownerReferences []metav1.OwnerReference
	if uid, ok := r.ownerReferenceUID[ResourceKindServiceAccount]; ok {
		ownerReferences = []metav1.OwnerReference{{
			Kind:       ResourceKindServiceAccount,
			APIVersion: "v1",
			Name:       "envoy-gateway",
			UID:        uid,
		}}
	}
	return newServiceAccount(r.Namespace(), InfraName, rateLimitLabels(), ownerReferences), nil
}

// newServiceAccount returns the ServiceAccount of an RLS, which mounts no API token.
func newServiceAccount(namespace, name string, labels map[string]string, ownerReferences []metav1.OwnerReference) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{
		TypeMeta: metav1.TypeMeta{
			Kind:       ResourceKindServiceAccount,
			APIVersion: "v1",
		},
		AutomountServiceAccountToken: new(false),
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       namespace,
			Name:            name,
			Labels:          labels,
			OwnerReferences: ownerReferences,
		},
	}
}

// Deployment returns the expected rate limit Deployment based on the provided infra.
func (r *ResourceRender) Deployment() (*appsv1.Deployment, error) {
	deployment := newDeployment(&deploymentParams{
		namespace:          r.Namespace(),
		labels:             rateLimitLabels(),
		deploymentSpec:     r.rateLimitDeployment,
		hpaEnabled:         r.rateLimitHpa != nil,
		prometheus:         enablePrometheus(r.rateLimit),
		serviceAccountName: InfraName,
		containers:         expectedRateLimitContainers(r.rateLimit, r.rateLimitDeployment, r.Namespace()),
		volumes:            rateLimitVolumes(sharedVolumeParams(r.rateLimit), r.rateLimitDeployment.Pod),
	})

	// set name
	if r.rateLimitDeployment.Name != nil {
		deployment.Name = *r.rateLimitDeployment.Name
	} else {
		deployment.Name = r.Name()
	}

	if r.ownerReferenceUID != nil {
		if uid, ok := r.ownerReferenceUID[ResourceKindDeployment]; ok {
			deployment.OwnerReferences = []metav1.OwnerReference{
				{
					Kind:       ResourceKindDeployment,
					APIVersion: appsAPIVersion,
					Name:       "envoy-gateway",
					UID:        uid,
				},
			}
		}
	}

	// apply merge patch to deployment
	// Patch is always applied here: the rate limit deployment config comes from
	// EnvoyGateway.spec.rateLimit, which is admin-authored, not tenant-facing.
	var err error
	deploymentConfig := r.rateLimitDeployment
	if deployment, err = utils.MergeWithPatch(deployment, deploymentConfig.Patch, false); err != nil {
		return nil, err
	}

	return deployment, nil
}

// TODO: implement this method
func (r *ResourceRender) DaemonSet() (*appsv1.DaemonSet, error) {
	return nil, nil
}

// HorizontalPodAutoscalerSpec returns the `HorizontalPodAutoscaler` sets spec.
func (r *ResourceRender) HorizontalPodAutoscalerSpec() (*egv1a1.KubernetesHorizontalPodAutoscalerSpec, error) {
	return r.rateLimitHpa, nil
}

func (r *ResourceRender) HorizontalPodAutoscaler() (*autoscalingv2.HorizontalPodAutoscaler, error) {
	hpaConfig, err := r.HorizontalPodAutoscalerSpec()
	if hpaConfig == nil {
		return nil, err
	}

	hpa := newHPA(r.Name(), r.Namespace(), rateLimitLabels(), r.ownerReferences(), hpaConfig, "")

	// set deployment target ref name
	deploymentConfig := r.rateLimitDeployment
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

	// Patch is always applied here: the rate limit HPA config comes from
	// EnvoyGateway.spec.rateLimit, which is admin-authored, not tenant-facing.
	if hpa, err = utils.MergeWithPatch(hpa, hpaConfig.Patch, false); err != nil {
		return nil, err
	}

	return hpa, nil
}

func (r *ResourceRender) PodDisruptionBudget() (*policyv1.PodDisruptionBudget, error) {
	pdb := r.rateLimitPdb
	if pdb == nil {
		return nil, nil
	}

	// set name
	resourceName := r.Name()
	if pdb.Name != nil {
		resourceName = *pdb.Name
	}

	// Patch is always applied here: the rate limit PDB config comes from
	// EnvoyGateway.spec.rateLimit, which is admin-authored, not tenant-facing.
	return common.GetPodDisruptionBudget(r.rateLimitPdb, resource.GetSelector(rateLimitLabels()), rateLimitLabels(), &types.NamespacedName{
		Name:      resourceName,
		Namespace: r.Namespace(),
	}, r.ownerReferences(), false)
}

func (r *ResourceRender) ownerReferences() []metav1.OwnerReference {
	var ownerReferences []metav1.OwnerReference
	if r.ownerReferenceUID != nil {
		if uid, ok := r.ownerReferenceUID[ResourceKindDeployment]; ok {
			ownerReferences = []metav1.OwnerReference{
				{
					Kind:       ResourceKindDeployment,
					APIVersion: appsAPIVersion,
					Name:       "envoy-gateway",
					UID:        uid,
				},
			}
		}
	}
	return ownerReferences
}

// deploymentParams holds the inputs of newDeployment.
type deploymentParams struct {
	name               string
	namespace          string
	labels             map[string]string
	deploymentSpec     *egv1a1.KubernetesDeploymentSpec
	hpaEnabled         bool
	prometheus         bool
	serviceAccountName string
	containers         []corev1.Container
	volumes            []corev1.Volume
	// podAnnotations are set on the pod template after the user-provided pod annotations.
	podAnnotations map[string]string
}

// newDeployment returns a rate limit Deployment. labels are the object labels and the
// selector, and are always set on the pods, overriding user-provided pod labels.
// TODO: Preserve the Deployment name and namespace when applying patches in both RLS
// modes so HPAs and dedicated credential reconciliation can find the Deployment.
func newDeployment(p *deploymentParams) *appsv1.Deployment {
	deploymentSpec := p.deploymentSpec
	selector := resource.GetSelector(p.labels)

	podLabels := maps.Clone(p.labels)
	if deploymentSpec.Pod.Labels != nil {
		maps.Copy(podLabels, deploymentSpec.Pod.Labels)
		// Copy overwrites values in the dest map if they exist in the src map https://pkg.go.dev/maps#Copy
		// It's applied again with the labels that are used as deployment selector to ensure those are not overwritten by user input
		maps.Copy(podLabels, p.labels)
	}

	var podAnnotations map[string]string
	if p.prometheus {
		podAnnotations = map[string]string{
			"prometheus.io/path":   "/metrics",
			"prometheus.io/port":   strconv.Itoa(PrometheusPort),
			"prometheus.io/scrape": "true",
		}
	}
	if deploymentSpec.Pod.Annotations != nil {
		if podAnnotations != nil {
			maps.Copy(podAnnotations, deploymentSpec.Pod.Annotations)
		} else {
			podAnnotations = deploymentSpec.Pod.Annotations
		}
	}
	if len(p.podAnnotations) > 0 {
		podAnnotations = maps.Clone(podAnnotations)
		if podAnnotations == nil {
			podAnnotations = map[string]string{}
		}
		maps.Copy(podAnnotations, p.podAnnotations)
	}

	// When an HPA is configured, the replica count is owned by the HPA, so the replicas
	// field is left unset here. Since the field is omitted from the server-side apply
	// patch, Envoy Gateway doesn't take ownership of it and won't revert the replica
	// count computed by the HPA on subsequent reconciliations.
	replicas := deploymentSpec.Replicas
	if p.hpaEnabled {
		replicas = nil
	}

	return &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			Kind:       ResourceKindDeployment,
			APIVersion: appsAPIVersion,
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace: p.namespace,
			Name:      p.name,
			Labels:    maps.Clone(p.labels),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: replicas,
			Strategy: *deploymentSpec.Strategy,
			Selector: selector,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      podLabels,
					Annotations: podAnnotations,
				},
				Spec: corev1.PodSpec{
					Containers:                    p.containers,
					InitContainers:                deploymentSpec.InitContainers,
					ServiceAccountName:            p.serviceAccountName,
					AutomountServiceAccountToken:  new(false),
					TerminationGracePeriodSeconds: new(int64(300)),
					DNSPolicy:                     corev1.DNSClusterFirst,
					RestartPolicy:                 corev1.RestartPolicyAlways,
					SchedulerName:                 "default-scheduler",
					SecurityContext:               deploymentSpec.Pod.SecurityContext,
					Volumes:                       p.volumes,
					Affinity:                      deploymentSpec.Pod.Affinity,
					Tolerations:                   deploymentSpec.Pod.Tolerations,
					ImagePullSecrets:              deploymentSpec.Pod.ImagePullSecrets,
					NodeSelector:                  deploymentSpec.Pod.NodeSelector,
					TopologySpreadConstraints:     deploymentSpec.Pod.TopologySpreadConstraints,
					// Honor rateLimitDeployment.pod.priorityClassName so the rate limit
					// pod uses the same scheduling priority as other managed workloads.
					PriorityClassName: ptr.Deref(deploymentSpec.Pod.PriorityClassName, ""),
				},
			},
			RevisionHistoryLimit:    new(int32(10)),
			ProgressDeadlineSeconds: new(int32(600)),
		},
	}
}

// newHPA returns a rate limit HorizontalPodAutoscaler scaling the Deployment targetName.
func newHPA(name, namespace string, labels map[string]string, ownerReferences []metav1.OwnerReference,
	hpaConfig *egv1a1.KubernetesHorizontalPodAutoscalerSpec, targetName string,
) *autoscalingv2.HorizontalPodAutoscaler {
	return &autoscalingv2.HorizontalPodAutoscaler{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "autoscaling/v2",
			Kind:       "HorizontalPodAutoscaler",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       namespace,
			Name:            name,
			Labels:          labels,
			OwnerReferences: ownerReferences,
		},
		Spec: autoscalingv2.HorizontalPodAutoscalerSpec{
			ScaleTargetRef: autoscalingv2.CrossVersionObjectReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Name:       targetName,
			},
			MinReplicas: hpaConfig.MinReplicas,
			MaxReplicas: ptr.Deref(hpaConfig.MaxReplicas, 1),
			Metrics:     hpaConfig.Metrics,
			Behavior:    hpaConfig.Behavior,
		},
	}
}
