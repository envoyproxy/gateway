// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ratelimit

import (
	"fmt"
	"maps"
	"net"
	"path"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/common"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/resource"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils"
)

// Keys of the certificate Secret of a dedicated rate limit service. The Secret is mounted at
// DedicatedCertsMountPath.
const (
	// CertSecretServingCertKey and CertSecretServingKeyKey hold the serving certificate and key
	// (serverAuth, DNS SANs of the RLS Service).
	CertSecretServingCertKey = "tls.crt"
	CertSecretServingKeyKey  = "tls.key"
	// CertSecretCAKey holds the RLS CA certificate, which the RLS trusts for proxy client certificates.
	CertSecretCAKey = "ca.crt"
	// CertSecretConfigClientCertKey and CertSecretConfigClientKeyKey hold the configuration client
	// certificate and key (clientAuth, only the scope URI SAN).
	CertSecretConfigClientCertKey = "config-client.crt" // #nosec G101 -- a Secret key name, not a credential
	CertSecretConfigClientKeyKey  = "config-client.key" // #nosec G101 -- a Secret key name, not a credential
	// CertSecretConfigServerCAKey holds the control plane CA certificate, which the RLS trusts for
	// the configuration server.
	CertSecretConfigServerCAKey = "config-server-ca.crt" // #nosec G101 -- a Secret key name, not a credential

	// DedicatedCertsMountPath is where the certificate Secret is mounted.
	DedicatedCertsMountPath = "/certs"

	// GRPCClientTLSCACertEnvVar is the CA the gRPC server trusts for client certificates.
	GRPCClientTLSCACertEnvVar = "GRPC_CLIENT_TLS_CACERT"
	// GRPCClientTLSSANEnvVar is the DNS SAN the gRPC server requires in client certificates.
	GRPCClientTLSSANEnvVar = "GRPC_CLIENT_TLS_SAN"
	// ConfigGRPCXDSServerTLSSANEnvVar is the name the configuration server certificate is verified against.
	ConfigGRPCXDSServerTLSSANEnvVar = "CONFIG_GRPC_XDS_SERVER_TLS_SAN"
	// CacheKeyPrefixEnvVar is prepended to every Redis key the RLS reads or writes.
	CacheKeyPrefixEnvVar = "CACHE_KEY_PREFIX"

	// redisCertsMountPath is where the Redis client certificate is mounted.
	redisCertsMountPath = "/redis-certs"
)

// SecretMount is a Secret referenced by the pod template of a dedicated rate limit service.
type SecretMount struct {
	// SecretName is the name of the Secret in the RLS namespace.
	SecretName string
	// Keys are the keys of the Secret used by the RLS. The Redis URL uses the first key.
	Keys []string
}

// DedicatedTemplate is the state of the pod template of a dedicated rate limit service that
// depends on Secrets written by the controller: which credential Secrets it references, and the
// credential and certificate version annotations. The controller changes it only after the
// Secrets it depends on have been written.
type DedicatedTemplate struct {
	// RedisURL is the Secret holding the Redis URL, or nil to set no Redis URL from a Secret.
	RedisURL *SecretMount
	// RedisTLS is the Secret holding the Redis client certificate, or nil to mount none.
	RedisTLS *SecretMount
	// CredentialVersion and CertificateVersion are set as pod template annotations when not empty.
	CredentialVersion  string
	CertificateVersion string
}

// DedicatedOptions holds the inputs of a DedicatedResourceRender.
type DedicatedOptions struct {
	// Infra is the desired dedicated RLS. Only GatewayNamespace, GatewayName and Namespace are
	// needed to delete it.
	Infra *ir.RateLimitInfra
	// EnvoyGateway supplies the inherited image settings and runtime flags.
	EnvoyGateway *egv1a1.EnvoyGateway
	// ControllerNamespace and DNSDomain locate the configuration server.
	ControllerNamespace string
	DNSDomain           string
	// GatewayUID is the UID of the owning Gateway, used when Infra.OwnerReference is set.
	GatewayUID types.UID
	// Template is the state of the pod template that depends on controller-written Secrets.
	Template DedicatedTemplate
}

// DedicatedResourceRender renders the resources of the dedicated rate limit service of a Gateway.
type DedicatedResourceRender struct {
	id        scope.Identity
	infra     *ir.RateLimitInfra
	namespace string

	controllerNamespace string
	dnsDomain           string
	gatewayUID          types.UID
	template            DedicatedTemplate

	deployment    *egv1a1.KubernetesDeploymentSpec
	hpa           *egv1a1.KubernetesHorizontalPodAutoscalerSpec
	pdb           *egv1a1.KubernetesPodDisruptionBudgetSpec
	inherited     inheritedImage
	patchDisabled bool
}

// NewDedicatedResourceRender returns a renderer for the dedicated rate limit service of opts.Infra.
func NewDedicatedResourceRender(opts *DedicatedOptions) *DedicatedResourceRender {
	rl := opts.Infra
	r := &DedicatedResourceRender{
		id:                  scope.Gateway(types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName}),
		infra:               rl,
		namespace:           rl.Namespace,
		controllerNamespace: opts.ControllerNamespace,
		dnsDomain:           opts.DNSDomain,
		gatewayUID:          opts.GatewayUID,
		template:            opts.Template,
	}
	if opts.EnvoyGateway != nil {
		r.inherited = inheritedImageSettings(opts.EnvoyGateway)
		r.patchDisabled = !apihelpers.IsRuntimeFlagEnabled(opts.EnvoyGateway.RuntimeFlags, egv1a1.EnvoyProxyPatch)
	} else {
		r.inherited = inheritedImage{image: egv1a1.DefaultRateLimitImage}
	}
	r.deployment = dedicatedDeploymentSpec(rl.Deployment, r.inherited)
	if rl.HPA != nil {
		r.hpa = rl.HPA.DeepCopy()
		r.hpa.Name = nil
		if len(r.hpa.Metrics) == 0 {
			r.hpa.Metrics = apihelpers.DefaultEnvoyProxyHpaMetrics()
		}
	}
	if rl.PDB != nil {
		r.pdb = rl.PDB.DeepCopy()
		r.pdb.Name = nil
	}
	return r
}

// inheritedImage holds the image settings a dedicated RLS inherits from the shared RLS settings.
type inheritedImage struct {
	image            string
	imagePullPolicy  corev1.PullPolicy
	imagePullSecrets []corev1.LocalObjectReference
}

// inheritedImageSettings returns the image, image pull policy and image pull secrets configured
// for the shared RLS in EnvoyGateway.provider.kubernetes.rateLimitDeployment, including those set
// through its patch, as the Helm chart does for the pull policy. They apply even when
// EnvoyGateway.rateLimit is not set.
func inheritedImageSettings(eg *egv1a1.EnvoyGateway) inheritedImage {
	out := inheritedImage{image: egv1a1.DefaultRateLimitImage}
	if eg.Provider == nil || eg.Provider.Kubernetes == nil || eg.Provider.Kubernetes.RateLimitDeployment == nil {
		return out
	}
	shared := eg.Provider.Kubernetes.RateLimitDeployment
	if shared.Container != nil && shared.Container.Image != nil && *shared.Container.Image != "" {
		out.image = *shared.Container.Image
	}
	if shared.Pod != nil && shared.Pod.ImagePullSecrets != nil {
		out.imagePullSecrets = shared.Pod.ImagePullSecrets
	}
	if shared.Patch == nil {
		return out
	}

	// Apply the shared patch to a minimal shared Deployment to see what it sets.
	probe := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{Kind: ResourceKindDeployment, APIVersion: appsAPIVersion},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					ImagePullSecrets: out.imagePullSecrets,
					Containers: []corev1.Container{{
						Name:            InfraName,
						Image:           out.image,
						ImagePullPolicy: corev1.PullIfNotPresent,
					}},
				},
			},
		},
	}
	patched, err := utils.MergeWithPatch(probe, shared.Patch, false)
	if err != nil {
		return out
	}
	out.imagePullSecrets = patched.Spec.Template.Spec.ImagePullSecrets
	for idx := range patched.Spec.Template.Spec.Containers {
		c := &patched.Spec.Template.Spec.Containers[idx]
		if c.Name != InfraName {
			continue
		}
		if c.Image != "" {
			out.image = c.Image
		}
		if c.ImagePullPolicy != corev1.PullIfNotPresent {
			out.imagePullPolicy = c.ImagePullPolicy
		}
	}
	return out
}

// dedicatedDeploymentSpec returns the workload settings of a dedicated RLS: the Gateway's
// settings on top of built-in defaults, with the image settings inherited from the shared RLS
// as defaults. Any name is ignored.
func dedicatedDeploymentSpec(user *egv1a1.KubernetesDeploymentSpec, inherited inheritedImage) *egv1a1.KubernetesDeploymentSpec {
	d := &egv1a1.KubernetesDeploymentSpec{}
	if user != nil {
		d = user.DeepCopy()
	}
	d.Name = nil
	if d.Strategy == nil {
		d.Strategy = apihelpers.DefaultKubernetesDeploymentStrategy()
	}
	if d.Pod == nil {
		d.Pod = apihelpers.DefaultKubernetesPod()
	}
	if d.Container == nil {
		d.Container = &egv1a1.KubernetesContainerSpec{}
	}
	if d.Container.Resources == nil {
		d.Container.Resources = apihelpers.DefaultResourceRequirements()
	}
	if d.Container.Image == nil || *d.Container.Image == "" {
		d.Container.Image = new(inherited.image)
	}
	if d.Pod.ImagePullSecrets == nil && inherited.imagePullSecrets != nil {
		d.Pod.ImagePullSecrets = append([]corev1.LocalObjectReference(nil), inherited.imagePullSecrets...)
	}
	return d
}

// Identity returns the scope identity of the dedicated RLS.
func (r *DedicatedResourceRender) Identity() scope.Identity {
	return r.id
}

func (r *DedicatedResourceRender) Name() string {
	return r.id.ResourceName()
}

func (r *DedicatedResourceRender) Namespace() string {
	return r.namespace
}

func (r *DedicatedResourceRender) LabelSelector() labels.Selector {
	return labels.SelectorFromSet(r.id.Labels())
}

// ServiceFQDN returns the certificate identity of the dedicated RLS.
func (r *DedicatedResourceRender) ServiceFQDN() string {
	return r.id.ServiceFQDN(r.namespace, r.dnsDomain)
}

// ServiceDNSNames returns the DNS SANs of the serving certificate of the dedicated RLS.
func (r *DedicatedResourceRender) ServiceDNSNames() []string {
	name := r.Name()
	return []string{
		name,
		name + "." + r.namespace,
		name + "." + r.namespace + ".svc",
		r.ServiceFQDN(),
	}
}

// ConfigServerHost returns the fully qualified name of the configuration server.
func (r *DedicatedResourceRender) ConfigServerHost() string {
	return fmt.Sprintf("%s.%s.svc.%s", XdsGrpcSotwConfigServerHost, r.controllerNamespace, r.dnsDomain)
}

func (r *DedicatedResourceRender) rateLimit() *egv1a1.RateLimit {
	if r.infra.Config == nil {
		return &egv1a1.RateLimit{}
	}
	return r.infra.Config
}

func (r *DedicatedResourceRender) prometheus() bool {
	return enablePrometheus(r.rateLimit())
}

// ownerReferences returns the owner references of every resource except Secrets: the Gateway in
// Gateway namespace mode, none otherwise.
func (r *DedicatedResourceRender) ownerReferences() []metav1.OwnerReference {
	owner := r.infra.OwnerReference
	if owner == nil || r.gatewayUID == "" {
		return nil
	}
	return []metav1.OwnerReference{{
		APIVersion: gwapiv1.GroupVersion.String(),
		Kind:       owner.Kind,
		Name:       owner.Name,
		UID:        r.gatewayUID,
	}}
}

// ServiceAccount returns the ServiceAccount of the dedicated RLS.
func (r *DedicatedResourceRender) ServiceAccount() (*corev1.ServiceAccount, error) {
	return &corev1.ServiceAccount{
		TypeMeta: metav1.TypeMeta{
			Kind:       ResourceKindServiceAccount,
			APIVersion: "v1",
		},
		AutomountServiceAccountToken: new(false),
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Name:            r.Name(),
			Labels:          r.id.Labels(),
			OwnerReferences: r.ownerReferences(),
		},
	}, nil
}

// ConfigMap returns the statsd exporter ConfigMap of the dedicated RLS, or nil when Prometheus
// metrics are disabled.
func (r *DedicatedResourceRender) ConfigMap(_ string) (*corev1.ConfigMap, error) {
	if !r.prometheus() {
		return nil, nil
	}
	return &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{
			Kind:       "ConfigMap",
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Name:            r.id.StatsdConfigMapName(),
			Labels:          r.id.Labels(),
			OwnerReferences: r.ownerReferences(),
		},
		Data: map[string]string{
			"conf.yaml": statsConf,
		},
	}, nil
}

// Service returns the Service of the dedicated RLS.
func (r *DedicatedResourceRender) Service() (*corev1.Service, error) {
	svc := newService(r.Name(), r.Namespace(), r.id.Labels(), r.prometheus())
	svc.OwnerReferences = r.ownerReferences()
	return svc, nil
}

// Deployment returns the Deployment of the dedicated RLS.
func (r *DedicatedResourceRender) Deployment() (*appsv1.Deployment, error) {
	rateLimit := r.rateLimit()
	containers := rateLimitContainers(rateLimit, r.deployment, r.containerEnv(), r.volumeMounts())
	if r.inherited.imagePullPolicy != "" {
		containers[0].ImagePullPolicy = r.inherited.imagePullPolicy
	}

	annotations := map[string]string{}
	if r.template.CredentialVersion != "" {
		annotations[scope.AnnotationCredentialVersion] = r.template.CredentialVersion
	}
	if r.template.CertificateVersion != "" {
		annotations[scope.AnnotationCertificateVersion] = r.template.CertificateVersion
	}

	deployment := newDeployment(&deploymentParams{
		name:               r.Name(),
		namespace:          r.Namespace(),
		labels:             r.id.Labels(),
		deploymentSpec:     r.deployment,
		hpaEnabled:         r.hpa != nil,
		prometheus:         r.prometheus(),
		serviceAccountName: r.Name(),
		containers:         containers,
		volumes:            r.volumes(),
		podAnnotations:     annotations,
	})
	deployment.OwnerReferences = r.ownerReferences()

	return utils.MergeWithPatch(deployment, r.deployment.Patch, r.patchDisabled)
}

// DaemonSet returns nil: a dedicated RLS always runs as a Deployment.
func (r *DedicatedResourceRender) DaemonSet() (*appsv1.DaemonSet, error) {
	return nil, nil
}

// HorizontalPodAutoscaler returns the HPA of the dedicated RLS, or nil when not configured.
func (r *DedicatedResourceRender) HorizontalPodAutoscaler() (*autoscalingv2.HorizontalPodAutoscaler, error) {
	if r.hpa == nil {
		return nil, nil
	}
	hpa := newHPA(r.Name(), r.Namespace(), r.id.Labels(), r.ownerReferences(), r.hpa, r.Name())
	return utils.MergeWithPatch(hpa, r.hpa.Patch, r.patchDisabled)
}

// PodDisruptionBudget returns the PDB of the dedicated RLS, or nil when not configured.
func (r *DedicatedResourceRender) PodDisruptionBudget() (*policyv1.PodDisruptionBudget, error) {
	if r.pdb == nil {
		return nil, nil
	}
	return common.GetPodDisruptionBudget(r.pdb, resource.GetSelector(r.id.Labels()), r.id.Labels(), &types.NamespacedName{
		Name:      r.Name(),
		Namespace: r.Namespace(),
	}, r.ownerReferences(), r.patchDisabled)
}

func certPath(key string) string {
	return path.Join(DedicatedCertsMountPath, key)
}

// containerEnv returns the env of the dedicated RLS container.
func (r *DedicatedResourceRender) containerEnv() []corev1.EnvVar {
	rateLimit := r.rateLimit()
	env := runtimeEnv()
	env = append(env, []corev1.EnvVar{
		{
			Name:  ConfigGrpcXdsServerURLEnvVar,
			Value: net.JoinHostPort(r.ConfigServerHost(), strconv.Itoa(XdsGrpcSotwConfigServerPort)),
		},
		{
			Name:  ConfigGrpcXdsNodeIDEnvVar,
			Value: r.id.NodeID(),
		},
		{
			Name:  GRPCServerUseTLSEnvVar,
			Value: "true",
		},
		{
			Name:  GRPCServerTLSCertEnvVar,
			Value: certPath(CertSecretServingCertKey),
		},
		{
			Name:  GRPCServerTLSKeyEnvVarEnvVar,
			Value: certPath(CertSecretServingKeyKey),
		},
		{
			Name:  GRPCClientTLSCACertEnvVar,
			Value: certPath(CertSecretCAKey),
		},
		{
			Name:  GRPCClientTLSSANEnvVar,
			Value: r.ServiceFQDN(),
		},
		{
			Name:  ConfigGRPCXDSServerUseTLSEnvVar,
			Value: "true",
		},
		{
			Name:  ConfigGRPCXDSClientTLSCertEnvVar,
			Value: certPath(CertSecretConfigClientCertKey),
		},
		{
			Name:  ConfigGRPCXDSClientTLSKeyEnvVar,
			Value: certPath(CertSecretConfigClientKeyKey),
		},
		{
			Name:  ConfigGRPCXDSServerTLSCACertEnvVar,
			Value: certPath(CertSecretConfigServerCAKey),
		},
		{
			Name:  ConfigGRPCXDSServerTLSSANEnvVar,
			Value: r.ConfigServerHost(),
		},
		{
			Name:  ForceStartWithoutInitialConfigEnvVar,
			Value: "true",
		},
		{
			Name:  CacheKeyPrefixEnvVar,
			Value: r.id.CacheKeyPrefix(),
		},
	}...)

	if redis := rateLimit.Backend.Redis; redis != nil {
		redisURLEnv := corev1.EnvVar{Name: RedisURLEnvVar}
		switch {
		case redis.URLRef != nil:
			if m := r.template.RedisURL; m != nil && len(m.Keys) > 0 {
				redisURLEnv.ValueFrom = &corev1.EnvVarSource{
					SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: m.SecretName},
						Key:                  m.Keys[0],
					},
				}
			}
		case redis.URL != nil:
			redisURLEnv.Value = *redis.URL
		}
		env = append(env, redisURLEnvs(redisURLEnv)...)

		if redis.TLS != nil {
			env = append(env, redisTLSEnvs(r.template.RedisTLS != nil)...)
		}
	}

	if r.prometheus() {
		env = append(env, prometheusEnvs()...)
	}

	if enableTracing(rateLimit) {
		env = append(env, tracingEnvs(rateLimit, r.Name(), r.Namespace())...)
	}

	return resource.ExpectedContainerEnv(r.deployment.Container, env)
}

// volumeMounts returns the volume mounts of the dedicated RLS container.
func (r *DedicatedResourceRender) volumeMounts() []corev1.VolumeMount {
	mounts := []corev1.VolumeMount{{
		Name:      "certs",
		MountPath: DedicatedCertsMountPath,
		ReadOnly:  true,
	}}
	if r.prometheus() {
		mounts = append(mounts, corev1.VolumeMount{
			Name:      "statsd-exporter-config",
			MountPath: "/etc/statsd-exporter",
			ReadOnly:  true,
		})
	}
	if r.template.RedisTLS != nil {
		mounts = append(mounts, corev1.VolumeMount{
			Name:      "redis-certs",
			MountPath: redisCertsMountPath,
			ReadOnly:  true,
		})
	}
	return resource.ExpectedContainerVolumeMounts(r.deployment.Container, mounts)
}

// volumes returns the volumes of the dedicated RLS pods.
func (r *DedicatedResourceRender) volumes() []corev1.Volume {
	var volumes []corev1.Volume
	if m := r.template.RedisTLS; m != nil {
		src := &corev1.SecretVolumeSource{
			SecretName:  m.SecretName,
			DefaultMode: new(int32(420)),
		}
		for _, k := range m.Keys {
			src.Items = append(src.Items, corev1.KeyToPath{Key: k, Path: k})
		}
		volumes = append(volumes, corev1.Volume{
			Name:         "redis-certs",
			VolumeSource: corev1.VolumeSource{Secret: src},
		})
	}
	volumes = append(volumes, corev1.Volume{
		Name: "certs",
		VolumeSource: corev1.VolumeSource{
			Secret: &corev1.SecretVolumeSource{
				SecretName:  r.id.CertificateSecretName(),
				DefaultMode: new(int32(420)),
			},
		},
	})
	if r.prometheus() {
		volumes = append(volumes, corev1.Volume{
			Name: "statsd-exporter-config",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: r.id.StatsdConfigMapName(),
					},
					Optional:    new(true),
					DefaultMode: new(int32(420)),
				},
			},
		})
	}
	return resource.ExpectedVolumes(r.deployment.Pod, volumes)
}

// OwnedSecret returns a Secret of the dedicated RLS named name with data. Its only owner is the
// RLS Deployment with deploymentUID, so it is garbage-collected with the Deployment.
func (r *DedicatedResourceRender) OwnedSecret(name string, data map[string][]byte, deploymentUID types.UID) *corev1.Secret {
	return &corev1.Secret{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Secret",
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace: r.Namespace(),
			Name:      name,
			Labels:    r.id.Labels(),
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: appsAPIVersion,
				Kind:       ResourceKindDeployment,
				Name:       r.Name(),
				UID:        deploymentUID,
			}},
		},
		Type: corev1.SecretTypeOpaque,
		Data: maps.Clone(data),
	}
}

// OwnedSecretNames returns the names of every Secret the controller may write for the dedicated RLS.
func (r *DedicatedResourceRender) OwnedSecretNames() []string {
	return []string{
		r.id.CertificateSecretName(),
		r.id.RedisURLSecretName(),
		r.id.RedisTLSSecretName(),
	}
}
