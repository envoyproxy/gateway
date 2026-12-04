// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/message"
)

const testControllerNS = "envoy-gateway-system"

// writeRecorder records the writes made through the fake client, in order.
type writeRecorder struct {
	mu     sync.Mutex
	events []string
	uid    int
}

func (w *writeRecorder) record(verb string, obj client.Object) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ev := fmt.Sprintf("%s %T %s", verb, obj, obj.GetName())
	if d, ok := obj.(*appsv1.Deployment); ok {
		ev += " cert=" + d.Spec.Template.Annotations[scope.AnnotationCertificateVersion]
		ev += " cred=" + d.Spec.Template.Annotations[scope.AnnotationCredentialVersion]
	}
	w.events = append(w.events, ev)
}

func (w *writeRecorder) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = nil
}

func (w *writeRecorder) snapshot() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.events)
}

func (w *writeRecorder) setUID(obj client.Object) {
	if obj.GetUID() != "" {
		return
	}
	w.mu.Lock()
	w.uid++
	n := w.uid
	w.mu.Unlock()
	obj.SetUID(types.UID(fmt.Sprintf("uid-%d", n)))
}

// newDedicatedTestInfra returns an Infra backed by a fake client holding objs. override, when
// set, may fail a write before it reaches the fake client.
func newDedicatedTestInfra(t *testing.T, gatewayNamespaceMode bool, override func(verb string, obj client.Object) error,
	objs ...client.Object,
) (*Infra, *writeRecorder) {
	t.Helper()
	rec := &writeRecorder{}
	check := func(verb string, obj client.Object) error {
		if override != nil {
			return override(verb, obj)
		}
		return nil
	}
	cli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(objs...).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if err := check("get", obj); err != nil {
					return err
				}
				return c.Get(ctx, key, obj, opts...)
			},
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if err := check("create", obj); err != nil {
					return err
				}
				rec.setUID(obj)
				rec.record("create", obj)
				return c.Create(ctx, obj, opts...)
			},
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if err := check("update", obj); err != nil {
					return err
				}
				rec.record("update", obj)
				return c.Update(ctx, obj, opts...)
			},
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				if err := check("delete", obj); err != nil {
					return err
				}
				rec.record("delete", obj)
				return c.Delete(ctx, obj, opts...)
			},
			Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				if patch.Type() != types.ApplyPatchType {
					return c.Patch(ctx, obj, patch, opts...)
				}
				if err := check("apply", obj); err != nil {
					return err
				}
				rec.record("apply", obj)
				existing := obj.DeepCopyObject().(client.Object)
				if err := c.Get(ctx, client.ObjectKeyFromObject(obj), existing); kerrors.IsNotFound(err) {
					created := obj.DeepCopyObject().(client.Object)
					rec.setUID(created)
					return c.Create(ctx, created)
				} else if err != nil {
					return err
				}
				obj.SetResourceVersion(existing.GetResourceVersion())
				obj.SetUID(existing.GetUID())
				return c.Update(ctx, obj)
			},
		}).
		Build()

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.ControllerNamespace = testControllerNS
	cfg.DNSDomain = "cluster.local"
	cfg.EnvoyGateway = &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
		Provider: &egv1a1.EnvoyGatewayProvider{
			Type:       egv1a1.ProviderTypeKubernetes,
			Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{},
		},
	}}
	if gatewayNamespaceMode {
		cfg.EnvoyGateway.Provider.Kubernetes.Deploy = &egv1a1.KubernetesDeployMode{
			Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
		}
	}
	infra := NewInfra(cli, cfg, message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}})
	return infra, rec
}

// controlPlaneObjects returns the RLS CA Secret and the control plane CA Secret.
func controlPlaneObjects(t *testing.T) []client.Object {
	t.Helper()
	caCert, caKey, err := crypto.GenerateCA(crypto.RLSCACommonName, 10*365*24*time.Hour, time.Now())
	require.NoError(t, err)
	cpCert, _, err := crypto.GenerateCA("envoy-gateway", 10*365*24*time.Hour, time.Now())
	require.NoError(t, err)
	return []client.Object{
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: testControllerNS, Name: scope.CASecretName},
			Type:       corev1.SecretTypeTLS,
			Data:       map[string][]byte{corev1.TLSCertKey: caCert, corev1.TLSPrivateKeyKey: caKey},
		},
		&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: testControllerNS, Name: controlPlaneCASecretName},
			Data:       map[string][]byte{controlPlaneCAKey: cpCert},
		},
	}
}

func redisSourceSecret(url string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "team-a-redis", ResourceVersion: "1"},
		Data: map[string][]byte{
			"url":   []byte(url),
			"other": []byte("not-copied"),
		},
	}
}

func dedicatedInfraIR(gwName string) *ir.RateLimitInfra {
	return &ir.RateLimitInfra{
		GatewayNamespace:    "team-a",
		GatewayName:         gwName,
		Namespace:           testControllerNS,
		EnvoyProxyNamespace: "team-a",
		Config: &egv1a1.RateLimit{
			Backend: egv1a1.RateLimitDatabaseBackend{
				Type: egv1a1.RedisBackendType,
				Redis: &egv1a1.RateLimitRedisSettings{
					URLRef: &egv1a1.RedisURLSource{SecretKeyRef: &corev1.SecretKeySelector{
						LocalObjectReference: corev1.LocalObjectReference{Name: "team-a-redis"},
						Key:                  "url",
					}},
				},
			},
		},
		Credentials: []*ir.RateLimitCredential{{
			Purpose:         ir.RateLimitCredentialRedisURL,
			SecretNamespace: "team-a",
			SecretName:      "team-a-redis",
			Keys:            []string{"url"},
			Valid:           true,
		}},
		CredentialVersion: "cred-v1",
	}
}

func identityOf(rl *ir.RateLimitInfra) scope.Identity {
	return scope.Gateway(types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName})
}

func getObj[T client.Object](t *testing.T, i *Infra, ns, name string, obj T) T {
	t.Helper()
	require.NoError(t, i.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, obj))
	return obj
}

func requireAbsent(t *testing.T, i *Infra, ns, name string, obj client.Object) {
	t.Helper()
	err := i.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, obj)
	require.True(t, kerrors.IsNotFound(err), "expected %T %s/%s to be absent, got %v", obj, ns, name, err)
}

func redisURLRef(d *appsv1.Deployment) *corev1.SecretKeySelector {
	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		if e.Name == ratelimit.RedisURLEnvVar && e.ValueFrom != nil {
			return e.ValueFrom.SecretKeyRef
		}
	}
	return nil
}

func parseCert(t *testing.T, data []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(data)
	require.NotNil(t, block)
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}

func indexOf(events []string, match func(string) bool) int {
	return slices.IndexFunc(events, match)
}

func TestDedicatedRateLimitDefaultMode(t *testing.T) {
	ctx := context.Background()
	objs := append(controlPlaneObjects(t), redisSourceSecret("redis://user:pass@redis-a:6379"))
	infra, rec := newDedicatedTestInfra(t, false, nil, objs...)
	rl := dedicatedInfraIR("gw")
	id := identityOf(rl)
	gw := types.NamespacedName{Namespace: "team-a", Name: "gw"}

	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))

	result, ok := infra.rateLimitProvisioning.Load(gw)
	require.True(t, ok)
	require.Empty(t, result.Reason, result.Message)
	require.Equal(t, testControllerNS, result.Namespace)
	require.Equal(t, id.ResourceName(), result.Name)
	require.Equal(t, "cred-v1", result.CredentialVersion)
	require.NotEmpty(t, result.CertificateVersion)

	// Every resource is in the controller namespace, without owner references.
	deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.Empty(t, deploy.OwnerReferences)
	require.Equal(t, id.Labels(), deploy.Spec.Selector.MatchLabels)
	require.Equal(t, result.CertificateVersion, deploy.Spec.Template.Annotations[scope.AnnotationCertificateVersion])
	require.Equal(t, "cred-v1", deploy.Spec.Template.Annotations[scope.AnnotationCredentialVersion])
	require.Equal(t, &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: id.RedisURLSecretName()},
		Key:                  "url",
	}, redisURLRef(deploy))
	require.Empty(t, getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.Service{}).OwnerReferences)
	require.Empty(t, getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.ServiceAccount{}).OwnerReferences)
	require.Empty(t, getObj(t, infra, testControllerNS, id.StatsdConfigMapName(), &corev1.ConfigMap{}).OwnerReferences)
	requireAbsent(t, infra, testControllerNS, ratelimit.InfraName, &corev1.ServiceAccount{})
	requireAbsent(t, infra, testControllerNS, "statsd-exporter-config", &corev1.ConfigMap{})

	deployOwner := []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: id.ResourceName(), UID: deploy.UID}}
	require.NotEmpty(t, deploy.UID)

	// The certificate Secret holds the serving and configuration client certificates and both CAs,
	// owned only by the Deployment.
	certs := getObj(t, infra, testControllerNS, id.CertificateSecretName(), &corev1.Secret{})
	require.Equal(t, deployOwner, certs.OwnerReferences)
	require.Equal(t, id.Labels(), certs.Labels)
	for _, k := range []string{
		ratelimit.CertSecretServingCertKey, ratelimit.CertSecretServingKeyKey, ratelimit.CertSecretCAKey,
		ratelimit.CertSecretConfigClientCertKey, ratelimit.CertSecretConfigClientKeyKey, ratelimit.CertSecretConfigServerCAKey,
	} {
		require.NotEmpty(t, certs.Data[k], k)
	}
	fqdn := id.ServiceFQDN(testControllerNS, "cluster.local")
	serving := parseCert(t, certs.Data[ratelimit.CertSecretServingCertKey])
	require.ElementsMatch(t, []string{
		id.ResourceName(),
		id.ResourceName() + "." + testControllerNS,
		id.ResourceName() + "." + testControllerNS + ".svc",
		fqdn,
	}, serving.DNSNames)
	require.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, serving.ExtKeyUsage)
	client := parseCert(t, certs.Data[ratelimit.CertSecretConfigClientCertKey])
	require.Empty(t, client.DNSNames)
	require.Len(t, client.URIs, 1)
	require.Equal(t, id.NodeID(), client.URIs[0].String())
	require.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, client.ExtKeyUsage)

	// The copy holds only the referenced key; the source Secret is untouched.
	cp := getObj(t, infra, testControllerNS, id.RedisURLSecretName(), &corev1.Secret{})
	require.Equal(t, map[string][]byte{"url": []byte("redis://user:pass@redis-a:6379")}, cp.Data)
	require.Equal(t, deployOwner, cp.OwnerReferences)
	src := getObj(t, infra, "team-a", "team-a-redis", &corev1.Secret{})
	require.Empty(t, src.OwnerReferences)
	require.Len(t, src.Data, 2)

	// The Secrets are written before the pod template references their versions.
	events := rec.snapshot()
	firstDeploy := indexOf(events, func(e string) bool { return strings.HasPrefix(e, "apply *v1.Deployment") })
	certWrite := indexOf(events, func(e string) bool { return e == "create *v1.Secret "+id.CertificateSecretName() })
	copyWrite := indexOf(events, func(e string) bool { return e == "create *v1.Secret "+id.RedisURLSecretName() })
	versioned := indexOf(events, func(e string) bool {
		return strings.HasPrefix(e, "apply *v1.Deployment") && strings.Contains(e, "cert="+result.CertificateVersion)
	})
	require.NotEqual(t, -1, firstDeploy, events)
	require.Contains(t, events[firstDeploy], "cert= cred=", "the first Deployment write must not carry the versions")
	require.Greater(t, certWrite, firstDeploy, events)
	require.Greater(t, copyWrite, firstDeploy, events)
	require.Greater(t, versioned, certWrite, events)
	require.Greater(t, versioned, copyWrite, events)

	// A second reconciliation reuses the certificates and writes no Secret.
	rec.reset()
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	certs2 := getObj(t, infra, testControllerNS, id.CertificateSecretName(), &corev1.Secret{})
	require.Equal(t, certs.Data, certs2.Data)
	result2, _ := infra.rateLimitProvisioning.Load(gw)
	require.Equal(t, result.CertificateVersion, result2.CertificateVersion)
	for _, e := range rec.snapshot() {
		require.NotContains(t, e, "*v1.Secret", "no Secret write expected on an unchanged reconcile")
	}

	// Rotation: the copy is updated before the credential version annotation changes.
	src.Data["url"] = []byte("redis://user:rotated@redis-a:6379")
	require.NoError(t, infra.Client.Update(ctx, src))
	rl.CredentialVersion = "cred-v2"
	rec.reset()
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	events = rec.snapshot()
	copyUpdate := indexOf(events, func(e string) bool { return e == "update *v1.Secret "+id.RedisURLSecretName() })
	rolled := indexOf(events, func(e string) bool {
		return strings.HasPrefix(e, "apply *v1.Deployment") && strings.Contains(e, "cred=cred-v2")
	})
	require.NotEqual(t, -1, copyUpdate, events)
	require.Greater(t, rolled, copyUpdate, events)
	cp = getObj(t, infra, testControllerNS, id.RedisURLSecretName(), &corev1.Secret{})
	require.Equal(t, "redis://user:rotated@redis-a:6379", string(cp.Data["url"]))
}

func TestDedicatedRateLimitGatewayNamespaceMode(t *testing.T) {
	ctx := context.Background()
	gateway := &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "gw", UID: "gateway-uid"}}
	tlsSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "redis-client"},
		Data:       map[string][]byte{"tls.crt": []byte("crt"), "tls.key": []byte("key")},
	}
	objs := append(controlPlaneObjects(t), gateway, tlsSecret)
	infra, _ := newDedicatedTestInfra(t, true, nil, objs...)

	rl := &ir.RateLimitInfra{
		GatewayNamespace:    "team-a",
		GatewayName:         "gw",
		Namespace:           "team-a",
		EnvoyProxyNamespace: "team-a",
		OwnerReference:      &ir.ResourceMetadata{Kind: "Gateway", Name: "gw"},
		Config: &egv1a1.RateLimit{Backend: egv1a1.RateLimitDatabaseBackend{
			Type: egv1a1.RedisBackendType,
			Redis: &egv1a1.RateLimitRedisSettings{
				URL: new("redis:6379"),
				TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-client"}},
			},
		}},
		PDB: &egv1a1.KubernetesPodDisruptionBudgetSpec{},
		HPA: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{MaxReplicas: new(int32(3))},
		Credentials: []*ir.RateLimitCredential{{
			Purpose:         ir.RateLimitCredentialRedisTLS,
			SecretNamespace: "team-a",
			SecretName:      "redis-client",
			Keys:            []string{"tls.crt", "tls.key"},
			Valid:           true,
		}},
		CredentialVersion: "cred-v1",
	}
	id := identityOf(rl)
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))

	gwOwner := []metav1.OwnerReference{{APIVersion: "gateway.networking.k8s.io/v1", Kind: "Gateway", Name: "gw", UID: "gateway-uid"}}
	deploy := getObj(t, infra, "team-a", id.ResourceName(), &appsv1.Deployment{})
	require.Equal(t, gwOwner, deploy.OwnerReferences)
	require.Equal(t, gwOwner, getObj(t, infra, "team-a", id.ResourceName(), &corev1.Service{}).OwnerReferences)
	require.Equal(t, gwOwner, getObj(t, infra, "team-a", id.ResourceName(), &corev1.ServiceAccount{}).OwnerReferences)
	require.Equal(t, gwOwner, getObj(t, infra, "team-a", id.StatsdConfigMapName(), &corev1.ConfigMap{}).OwnerReferences)

	// The Secret in the RLS namespace is read directly: no copy, and the source is untouched.
	var tlsVolume *corev1.SecretVolumeSource
	for _, v := range deploy.Spec.Template.Spec.Volumes {
		if v.Name == "redis-certs" {
			tlsVolume = v.Secret
		}
	}
	require.NotNil(t, tlsVolume)
	require.Equal(t, "redis-client", tlsVolume.SecretName)
	requireAbsent(t, infra, "team-a", id.RedisTLSSecretName(), &corev1.Secret{})
	require.Empty(t, getObj(t, infra, "team-a", "redis-client", &corev1.Secret{}).OwnerReferences)

	certs := getObj(t, infra, "team-a", id.CertificateSecretName(), &corev1.Secret{})
	require.Equal(t, []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: id.ResourceName(), UID: deploy.UID}}, certs.OwnerReferences)
	serving := parseCert(t, certs.Data[ratelimit.CertSecretServingCertKey])
	require.Contains(t, serving.DNSNames, id.ServiceFQDN("team-a", "cluster.local"))

	// Nothing is created in the controller namespace.
	requireAbsent(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	requireAbsent(t, infra, testControllerNS, id.CertificateSecretName(), &corev1.Secret{})
}

func TestDedicatedRateLimitSecretWriteForbidden(t *testing.T) {
	ctx := context.Background()
	objs := append(controlPlaneObjects(t), redisSourceSecret("redis://redis-a:6379"))
	forbidSecretWrites := func(verb string, obj client.Object) error {
		if _, ok := obj.(*corev1.Secret); ok && verb != "get" {
			return kerrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, obj.GetName(), fmt.Errorf("RBAC denied"))
		}
		return nil
	}
	infra, _ := newDedicatedTestInfra(t, false, forbidSecretWrites, objs...)
	rl := dedicatedInfraIR("gw")
	id := identityOf(rl)

	require.Error(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	result, _ := infra.rateLimitProvisioning.Load(types.NamespacedName{Namespace: "team-a", Name: "gw"})
	require.Equal(t, scope.ReasonProvisioningFailed, result.Reason)
	require.Contains(t, result.Message, "missing permission to create secrets in namespace "+testControllerNS)
	require.NotContains(t, result.Message, "redis://")

	// The Service and Deployment exist, but the template doesn't reference what couldn't be written.
	getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.Service{})
	deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.NotContains(t, deploy.Spec.Template.Annotations, scope.AnnotationCertificateVersion)
	require.NotContains(t, deploy.Spec.Template.Annotations, scope.AnnotationCredentialVersion)
	require.Nil(t, redisURLRef(deploy))
}

func TestDedicatedRateLimitCAUnavailable(t *testing.T) {
	ctx := context.Background()
	infra, _ := newDedicatedTestInfra(t, false, nil, redisSourceSecret("redis://redis-a:6379"))
	rl := dedicatedInfraIR("gw")
	id := identityOf(rl)

	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	result, _ := infra.rateLimitProvisioning.Load(types.NamespacedName{Namespace: "team-a", Name: "gw"})
	require.Equal(t, scope.ReasonCertificateUnavailable, result.Reason)
	require.Contains(t, result.Message, scope.CASecretName)

	getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.Service{})
	deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.NotContains(t, deploy.Spec.Template.Annotations, scope.AnnotationCertificateVersion)
	requireAbsent(t, infra, testControllerNS, id.CertificateSecretName(), &corev1.Secret{})
	// The credentials are still provisioned.
	require.Equal(t, "cred-v1", deploy.Spec.Template.Annotations[scope.AnnotationCredentialVersion])
}

func TestDedicatedRateLimitInvalidCredentials(t *testing.T) {
	ctx := context.Background()

	t.Run("revoked copy is deleted and the existing reference retained", func(t *testing.T) {
		objs := append(controlPlaneObjects(t), redisSourceSecret("redis://redis-a:6379"))
		infra, _ := newDedicatedTestInfra(t, false, nil, objs...)
		rl := dedicatedInfraIR("gw")
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		getObj(t, infra, testControllerNS, id.RedisURLSecretName(), &corev1.Secret{})

		rl.Credentials[0].Valid = false
		rl.CredentialVersion = "cred-v2"
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		result, _ := infra.rateLimitProvisioning.Load(types.NamespacedName{Namespace: "team-a", Name: "gw"})
		require.Equal(t, scope.ReasonInvalidCredentials, result.Reason)
		require.Contains(t, result.Message, "team-a/team-a-redis")
		requireAbsent(t, infra, testControllerNS, id.RedisURLSecretName(), &corev1.Secret{})
		deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, id.RedisURLSecretName(), redisURLRef(deploy).Name)
		require.Equal(t, "cred-v2", deploy.Spec.Template.Annotations[scope.AnnotationCredentialVersion])
		// The source Secret is never touched.
		getObj(t, infra, "team-a", "team-a-redis", &corev1.Secret{})
	})

	t.Run("initially invalid reference gains no reference", func(t *testing.T) {
		infra, _ := newDedicatedTestInfra(t, false, nil, controlPlaneObjects(t)...)
		rl := dedicatedInfraIR("gw")
		rl.Credentials[0].Valid = false
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		result, _ := infra.rateLimitProvisioning.Load(types.NamespacedName{Namespace: "team-a", Name: "gw"})
		require.Equal(t, scope.ReasonInvalidCredentials, result.Reason)
		deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
		require.Nil(t, redisURLRef(deploy))
	})

	t.Run("revoked direct mount is retained", func(t *testing.T) {
		// Default mode TLS exception: a granted Secret in the controller namespace is read directly.
		tlsSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: testControllerNS, Name: "admin-redis-client"},
			Data:       map[string][]byte{"tls.crt": []byte("crt"), "tls.key": []byte("key")},
		}
		objs := append(controlPlaneObjects(t), tlsSecret)
		infra, _ := newDedicatedTestInfra(t, false, nil, objs...)
		rl := dedicatedInfraIR("gw")
		rl.Config.Backend.Redis = &egv1a1.RateLimitRedisSettings{
			URL: new("redis:6379"),
			TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{Name: "admin-redis-client"}},
		}
		rl.Credentials = []*ir.RateLimitCredential{{ // #nosec G101 -- a Secret reference, not a credential
			Purpose:         ir.RateLimitCredentialRedisTLS,
			SecretNamespace: testControllerNS,
			SecretName:      "admin-redis-client",
			Keys:            []string{"tls.crt", "tls.key"},
			Valid:           true,
		}}
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))

		// Revoke the grant, and simulate a controller restart with a fresh Infra on the same client.
		rl.Credentials[0].Valid = false
		restarted := NewInfra(infra.Client.Client, &config.Server{
			EnvoyGateway:          infra.EnvoyGateway,
			ControllerNamespace:   testControllerNS,
			DNSDomain:             "cluster.local",
			Logger:                infra.logger,
			RateLimitProvisioning: scope.NewProvisioningStore(),
		}, infra.errors)
		require.NoError(t, restarted.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		result, _ := restarted.rateLimitProvisioning.Load(types.NamespacedName{Namespace: "team-a", Name: "gw"})
		require.Equal(t, scope.ReasonInvalidCredentials, result.Reason)
		deploy := getObj(t, restarted, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
		found := false
		for _, v := range deploy.Spec.Template.Spec.Volumes {
			if v.Name == "redis-certs" && v.Secret != nil && v.Secret.SecretName == "admin-redis-client" {
				found = true
			}
		}
		require.True(t, found, "the existing direct mount must be retained")
		getObj(t, restarted, testControllerNS, "admin-redis-client", &corev1.Secret{})
	})
}

func TestDeleteDedicatedRateLimitInfra(t *testing.T) {
	ctx := context.Background()
	objs := append(controlPlaneObjects(t), redisSourceSecret("redis://redis-a:6379"))

	for _, withSecretPermission := range []bool{true, false} {
		t.Run(fmt.Sprintf("secret permission %t", withSecretPermission), func(t *testing.T) {
			denySecrets := false
			infra, _ := newDedicatedTestInfra(t, false, func(_ string, obj client.Object) error {
				if _, ok := obj.(*corev1.Secret); ok && denySecrets {
					return kerrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, obj.GetName(), fmt.Errorf("RBAC denied"))
				}
				return nil
			}, objs...)
			a := dedicatedInfraIR("gw-a")
			b := dedicatedInfraIR("gw-b")
			require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, a))
			require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, b))
			idA, idB := identityOf(a), identityOf(b)

			denySecrets = !withSecretPermission
			require.NoError(t, infra.DeleteDedicatedRateLimitInfra(ctx, types.NamespacedName{Namespace: "team-a", Name: "gw-a"}, testControllerNS))
			denySecrets = false

			requireAbsent(t, infra, testControllerNS, idA.ResourceName(), &appsv1.Deployment{})
			requireAbsent(t, infra, testControllerNS, idA.ResourceName(), &corev1.Service{})
			requireAbsent(t, infra, testControllerNS, idA.ResourceName(), &corev1.ServiceAccount{})
			requireAbsent(t, infra, testControllerNS, idA.StatsdConfigMapName(), &corev1.ConfigMap{})
			if withSecretPermission {
				requireAbsent(t, infra, testControllerNS, idA.CertificateSecretName(), &corev1.Secret{})
				requireAbsent(t, infra, testControllerNS, idA.RedisURLSecretName(), &corev1.Secret{})
			}
			_, ok := infra.rateLimitProvisioning.Load(types.NamespacedName{Namespace: "team-a", Name: "gw-a"})
			require.False(t, ok)

			// The other Gateway's dedicated RLS and the source Secret are untouched.
			getObj(t, infra, testControllerNS, idB.ResourceName(), &appsv1.Deployment{})
			getObj(t, infra, testControllerNS, idB.ResourceName(), &corev1.Service{})
			getObj(t, infra, testControllerNS, idB.ResourceName(), &corev1.ServiceAccount{})
			getObj(t, infra, testControllerNS, idB.StatsdConfigMapName(), &corev1.ConfigMap{})
			getObj(t, infra, testControllerNS, idB.CertificateSecretName(), &corev1.Secret{})
			getObj(t, infra, testControllerNS, idB.RedisURLSecretName(), &corev1.Secret{})
			getObj(t, infra, "team-a", "team-a-redis", &corev1.Secret{})
			_, ok = infra.rateLimitProvisioning.Load(types.NamespacedName{Namespace: "team-a", Name: "gw-b"})
			require.True(t, ok)
		})
	}
}

func TestListDedicatedRateLimitInfra(t *testing.T) {
	ctx := context.Background()
	gw := func(name string) types.NamespacedName { return types.NamespacedName{Namespace: "team-a", Name: name} }
	gateway := func(name string) *gwapiv1.Gateway {
		return &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: name}}
	}
	// A partially provisioned dedicated RLS: only its ServiceAccount was created.
	partial := scope.Gateway(gw("gw-c"))
	objs := append(controlPlaneObjects(t), redisSourceSecret("redis://redis-a:6379"),
		gateway("gw-a"), gateway("gw-c"),
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
			Namespace: testControllerNS, Name: partial.ResourceName(), Labels: partial.Labels(),
		}},
		// Proxy resources carry the owning-gateway labels but no scope label.
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
			Namespace: testControllerNS, Name: "envoy-team-a-gw-a",
			Labels: map[string]string{
				scope.LabelOwningGatewayNamespace: "team-a",
				scope.LabelOwningGatewayName:      "gw-a",
			},
		}},
	)
	infra, _ := newDedicatedTestInfra(t, false, nil, objs...)
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, dedicatedInfraIR("gw-a")))
	// gw-b's Gateway doesn't exist: it was deleted while the controller was down.
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, dedicatedInfraIR("gw-b")))

	// A Service left in the Gateway namespace after switching to default mode.
	old := scope.Gateway(gw("gw-a"))
	require.NoError(t, infra.Client.Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{
		Namespace: "team-a", Name: old.ResourceName(), Labels: old.Labels(),
	}}))

	found, err := infra.ListDedicatedRateLimitInfra(ctx)
	require.NoError(t, err)
	require.ElementsMatch(t, []scope.Instance{
		{Gateway: gw("gw-a"), Namespace: "team-a", GatewayExists: true},
		{Gateway: gw("gw-a"), Namespace: testControllerNS, GatewayExists: true},
		{Gateway: gw("gw-b"), Namespace: testControllerNS, GatewayExists: false},
		{Gateway: gw("gw-c"), Namespace: testControllerNS, GatewayExists: true},
	}, found)
}

func TestRecoverDedicatedRateLimitWithOnlyHPAOrPDB(t *testing.T) {
	for _, kind := range []string{"hpa", "pdb"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			gw := types.NamespacedName{Namespace: "team-a", Name: "deleted"}
			id := scope.Gateway(gw)
			meta := metav1.ObjectMeta{Namespace: testControllerNS, Name: id.ResourceName(), Labels: id.Labels()}
			var obj client.Object = &autoscalingv2.HorizontalPodAutoscaler{ObjectMeta: meta}
			if kind == "pdb" {
				obj = &policyv1.PodDisruptionBudget{ObjectMeta: meta}
			}
			infra, _ := newDedicatedTestInfra(t, false, nil, obj)
			found, err := infra.ListDedicatedRateLimitInfra(ctx)
			require.NoError(t, err)
			require.Equal(t, []scope.Instance{{Gateway: gw, Namespace: testControllerNS}}, found)
			require.NoError(t, infra.DeleteDedicatedRateLimitInfra(ctx, found[0].Gateway, found[0].Namespace))
			require.True(t, kerrors.IsNotFound(infra.Client.Get(ctx, client.ObjectKeyFromObject(obj), obj)))
		})
	}
}
