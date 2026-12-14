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
	"strings"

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
// certsMountPath.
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

	// ConfigGRPCXDSServerTLSSANEnvVar is the name the configuration server certificate is verified against.
	ConfigGRPCXDSServerTLSSANEnvVar = "CONFIG_GRPC_XDS_SERVER_TLS_SAN"
	// CacheKeyPrefixEnvVar is prepended to every Redis key the RLS reads or writes.
	CacheKeyPrefixEnvVar = "CACHE_KEY_PREFIX"
)

// SecretMount is a Secret referenced by the pod template of a dedicated rate limit service.
type SecretMount struct {
	// SecretName is the name of the Secret in the RLS namespace.
	SecretName string
	// Keys are the keys of the Secret used by the RLS. The Redis URL uses the first key.
	Keys []string
	// Version is the version of the credential the Secret holds, set as a pod template annotation
	// when not empty, so a change to it rolls the RLS.
	Version string
}

// DedicatedTemplate is the state of the pod template of a dedicated rate limit service that
// depends on Secrets: which credential Secrets it references, and their version annotations. A
// required reference can point to a Secret that is still pending.
//
// When a credential is configured but its mount is nil, the pod template references a key of the
// RLS certificate Secret that never exists, so new pods wait instead of starting without it.
type DedicatedTemplate struct {
	// RedisURL is the Secret holding the Redis URL.
	RedisURL *SecretMount
	// RedisTLS is the Secret holding the Redis client certificate.
	RedisTLS *SecretMount
	// CertificateVersion is set as a pod template annotation when not empty.
	CertificateVersion string
}

// Mount returns the mount of the credential purpose.
func (t *DedicatedTemplate) Mount(purpose ir.RateLimitCredentialPurpose) *SecretMount {
	if purpose == ir.RateLimitCredentialRedisTLS {
		return t.RedisTLS
	}
	return t.RedisURL
}

// SetMount sets the mount of the credential purpose.
func (t *DedicatedTemplate) SetMount(purpose ir.RateLimitCredentialPurpose, m *SecretMount) {
	if purpose == ir.RateLimitCredentialRedisTLS {
		t.RedisTLS = m
		return
	}
	t.RedisURL = m
}

// Keys that the certificate Secret of a dedicated RLS never holds. A configured credential without
// a usable Secret references them, so new pods wait instead of starting without it.
const (
	unavailableRedisURLKey = "redis-url-unavailable"
	unavailableRedisTLSKey = "redis-tls-unavailable"
)

// DedicatedOptions holds the inputs of a DedicatedResourceRender.
type DedicatedOptions struct {
	// Infra is the desired dedicated RLS. Only GatewayNamespace, GatewayName and Namespace are
	// needed to delete it.
	Infra *ir.RateLimitInfra
	// EnvoyGateway supplies the inherited image settings and runtime flags.
	EnvoyGateway *egv1a1.EnvoyGateway
	// ControllerNamespace and DNSDomain locate the configuration server.
	ControllerNamespace string
	ControllerResources common.ControllerResources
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
	controllerResources common.ControllerResources
	dnsDomain           string
	gatewayUID          types.UID
	template            DedicatedTemplate

	deployment    *egv1a1.KubernetesDeploymentSpec
	hpa           *egv1a1.KubernetesHorizontalPodAutoscalerSpec
	pdb           *egv1a1.KubernetesPodDisruptionBudgetSpec
	patchDisabled bool
}

// NewDedicatedResourceRender returns a renderer for the dedicated rate limit service of opts.Infra.
func NewDedicatedResourceRender(opts *DedicatedOptions) *DedicatedResourceRender {
	rl := opts.Infra
	r := &DedicatedResourceRender{
		id:                  scope.GatewayIdentity(types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName}),
		infra:               rl,
		namespace:           rl.Namespace,
		controllerNamespace: opts.ControllerNamespace,
		controllerResources: opts.ControllerResources,
		dnsDomain:           opts.DNSDomain,
		gatewayUID:          opts.GatewayUID,
		template:            opts.Template,
	}
	var shared *egv1a1.KubernetesDeploymentSpec
	if opts.EnvoyGateway != nil {
		r.patchDisabled = !apihelpers.IsRuntimeFlagEnabled(opts.EnvoyGateway.RuntimeFlags, egv1a1.EnvoyProxyPatch)
		if p := opts.EnvoyGateway.Provider; p != nil && p.Kubernetes != nil {
			shared = p.Kubernetes.RateLimitDeployment
		}
	}
	r.deployment = dedicatedDeploymentSpec(rl.Deployment, shared)
	if rl.HPA != nil {
		r.hpa = rl.HPA.DeepCopy()
		r.hpa.Name = nil
		apihelpers.SetHPADefaults(r.hpa)
	}
	if rl.PDB != nil {
		r.pdb = rl.PDB.DeepCopy()
		r.pdb.Name = nil
	}
	return r
}

// dedicatedDeploymentSpec returns the workload settings of a dedicated RLS: the Gateway's
// settings on top of built-in defaults. The image and image pull secrets of the shared RLS
// (EnvoyGateway.provider.kubernetes.rateLimitDeployment) are the defaults for the Gateway's, even
// when EnvoyGateway.rateLimit is not set; the shared patch is not inherited. Any name is ignored.
func dedicatedDeploymentSpec(user, shared *egv1a1.KubernetesDeploymentSpec) *egv1a1.KubernetesDeploymentSpec {
	d := &egv1a1.KubernetesDeploymentSpec{}
	if user != nil {
		d = user.DeepCopy()
	}
	d.Name = nil
	if d.Container != nil && d.Container.Image != nil && *d.Container.Image == "" {
		d.Container.Image = nil
	}
	image := egv1a1.DefaultRateLimitImage
	if shared != nil && shared.Container != nil && shared.Container.Image != nil && *shared.Container.Image != "" {
		image = *shared.Container.Image
	}
	if d.Container != nil && d.Container.Image == nil && d.Container.ImageRepository != nil && *d.Container.ImageRepository != "" {
		// Like the proxy, a repository override uses the tag of the built-in image.
		// TODO: share this logic with resolveProxyImage in the proxy package.
		image = *d.Container.ImageRepository + egv1a1.DefaultRateLimitImage[strings.LastIndex(egv1a1.DefaultRateLimitImage, ":"):]
	}
	apihelpers.SetKubernetesDeploymentSpecDefaults(d, image)
	if d.Pod.ImagePullSecrets == nil && shared != nil && shared.Pod != nil && shared.Pod.ImagePullSecrets != nil {
		d.Pod.ImagePullSecrets = append([]corev1.LocalObjectReference(nil), shared.Pod.ImagePullSecrets...)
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

// ownerReferences returns the owner references of every resource of the dedicated RLS: the Gateway
// in Gateway namespace mode, none otherwise.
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
	return newServiceAccount(r.Namespace(), r.Name(), r.id.Labels(), r.ownerReferences()), nil
}

// ConfigMap returns the statsd exporter ConfigMap of the dedicated RLS, or nil when Prometheus
// metrics are disabled.
func (r *DedicatedResourceRender) ConfigMap(_ string) (*corev1.ConfigMap, error) {
	if !r.prometheus() {
		return nil, nil
	}
	return newStatsdConfigMap(r.Namespace(), r.id.StatsdConfigMapName(), r.id.Labels(), r.ownerReferences()), nil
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
	containers := rateLimitContainers(rateLimit, r.deployment, r.containerEnv(), rateLimitVolumeMounts(r.volumeParams(), r.deployment.Container))

	annotations := map[string]string{}
	if m := r.template.RedisURL; m != nil && m.Version != "" {
		annotations[scope.AnnotationRedisURLVersion] = m.Version
	}
	if m := r.template.RedisTLS; m != nil && m.Version != "" {
		annotations[scope.AnnotationRedisTLSVersion] = m.Version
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
		volumes:            rateLimitVolumes(r.volumeParams(), r.deployment.Pod),
		podAnnotations:     annotations,
	})
	deployment.OwnerReferences = r.ownerReferences()

	deployment, err := utils.MergeWithPatch(deployment, r.deployment.Patch, r.patchDisabled)
	if err != nil {
		return nil, err
	}
	if r.Namespace() == r.controllerNamespace || deployment.Namespace == r.controllerNamespace {
		if err := r.controllerResources.ValidatePodSpec(&deployment.Spec.Template.Spec); err != nil {
			return nil, err
		}
	}
	return deployment, nil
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
	return path.Join(certsMountPath, key)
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
			ref := &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: r.id.CertificateSecretName()},
				Key:                  unavailableRedisURLKey,
			}
			if m := r.template.RedisURL; m != nil && len(m.Keys) > 0 {
				ref = &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: m.SecretName},
					Key:                  m.Keys[0],
				}
			}
			redisURLEnv.ValueFrom = &corev1.EnvVarSource{SecretKeyRef: ref}
		case redis.URL != nil:
			redisURLEnv.Value = *redis.URL
		}
		env = append(env, redisURLEnvs(redisURLEnv)...)

		if redis.TLS != nil {
			env = append(env, redisTLSEnvs(redis.TLS.CertificateRef != nil)...)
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

// volumeParams returns the volume parameters of the dedicated RLS.
func (r *DedicatedResourceRender) volumeParams() *volumeParams {
	p := &volumeParams{certsSecret: r.id.CertificateSecretName()}
	if r.prometheus() {
		p.statsdConfigMap = r.id.StatsdConfigMapName()
	}
	redis := r.rateLimit().Backend.Redis
	if redis == nil || redis.TLS == nil || redis.TLS.CertificateRef == nil {
		return p
	}
	p.redisCerts = &corev1.SecretVolumeSource{
		SecretName:  r.id.CertificateSecretName(),
		Items:       []corev1.KeyToPath{{Key: unavailableRedisTLSKey, Path: corev1.TLSCertKey}},
		DefaultMode: new(int32(420)),
	}
	if m := r.template.RedisTLS; m != nil && len(m.Keys) > 0 {
		p.redisCerts.SecretName = m.SecretName
		p.redisCerts.Items = nil
		for _, k := range m.Keys {
			p.redisCerts.Items = append(p.redisCerts.Items, corev1.KeyToPath{Key: k, Path: k})
		}
	}
	return p
}

// OwnedSecret returns a Secret of the dedicated RLS named name with data. It has the same owner as
// the other RLS resources: the Gateway in Gateway namespace mode, none otherwise.
func (r *DedicatedResourceRender) OwnedSecret(name string, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Secret",
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Name:            name,
			Labels:          r.id.Labels(),
			OwnerReferences: r.ownerReferences(),
		},
		Type: corev1.SecretTypeOpaque,
		Data: maps.Clone(data),
	}
}

// OwnedSecretNames returns the names of every Secret the controller may write for the dedicated RLS.
func (r *DedicatedResourceRender) OwnedSecretNames() []string {
	return []string{
		r.id.CertificateSecretName(),
		r.id.ProxyClientSecretName(),
	}
}
