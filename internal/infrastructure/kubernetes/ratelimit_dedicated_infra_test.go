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
		ev += " cred=" + d.Spec.Template.Annotations[scope.AnnotationRedisURLVersion]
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
		ObjectMeta: metav1.ObjectMeta{Namespace: testControllerNS, Name: "team-a-redis", ResourceVersion: "1"},
		Data: map[string][]byte{
			"url":   []byte(url),
			"other": []byte("not-copied"),
		},
	}
}

func dedicatedInfraIR(gwName string) *ir.RateLimitInfra {
	return &ir.RateLimitInfra{
		GatewayNamespace: "team-a",
		GatewayName:      gwName,
		Namespace:        testControllerNS,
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
			SecretNamespace: testControllerNS,
			SecretName:      "team-a-redis",
			Keys:            []string{"url"},
			State:           ir.RateLimitCredentialValid,
			Version:         "cred-v1",
		}},
	}
}

func identityOf(rl *ir.RateLimitInfra) scope.Identity {
	return scope.GatewayIdentity(types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName})
}

func getObj[T client.Object](t *testing.T, i *Infra, ns, name string, obj T) T {
	t.Helper()
	require.NoError(t, i.Client.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, obj))
	return obj
}

// requireAbsent requires that the object name of obj's kind does not exist in the controller
// namespace.
func requireAbsent(t *testing.T, i *Infra, name string, obj client.Object) {
	t.Helper()
	err := i.Client.Get(context.Background(), types.NamespacedName{Namespace: testControllerNS, Name: name}, obj)
	require.True(t, kerrors.IsNotFound(err), "expected %T %s/%s to be absent, got %v", obj, testControllerNS, name, err)
}

func redisURLRef(d *appsv1.Deployment) *corev1.SecretKeySelector {
	for _, e := range d.Spec.Template.Spec.Containers[0].Env {
		if e.Name == ratelimit.RedisURLEnvVar && e.ValueFrom != nil {
			return e.ValueFrom.SecretKeyRef
		}
	}
	return nil
}

// unavailableRedisURLRef is the Redis URL reference of an RLS whose URL is not available: a key
// its certificate Secret never holds, so pods wait.
func unavailableRedisURLRef(id scope.Identity) *corev1.SecretKeySelector {
	return &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: id.CertificateSecretName()},
		Key:                  "redis-url-unavailable",
	}
}

// unavailableRedisTLSMount is the live view of the placeholder Redis TLS volume.
func unavailableRedisTLSMount(id scope.Identity) *ratelimit.SecretMount {
	return &ratelimit.SecretMount{SecretName: id.CertificateSecretName(), Keys: []string{"redis-tls-unavailable"}}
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

	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))

	// Every resource is in the controller namespace, without owner references.
	deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.Empty(t, deploy.OwnerReferences)
	require.Equal(t, id.Labels(), deploy.Spec.Selector.MatchLabels)
	certVersion := deploy.Spec.Template.Annotations[scope.AnnotationCertificateVersion]
	require.NotEmpty(t, certVersion)
	require.Equal(t, "cred-v1", deploy.Spec.Template.Annotations[scope.AnnotationRedisURLVersion])
	require.Equal(t, &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "team-a-redis"},
		Key:                  "url",
	}, redisURLRef(deploy))
	require.Empty(t, getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.Service{}).OwnerReferences)
	require.Empty(t, getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.ServiceAccount{}).OwnerReferences)
	require.Empty(t, getObj(t, infra, testControllerNS, id.StatsdConfigMapName(), &corev1.ConfigMap{}).OwnerReferences)
	requireAbsent(t, infra, ratelimit.InfraName, &corev1.ServiceAccount{})
	requireAbsent(t, infra, "statsd-exporter-config", &corev1.ConfigMap{})

	// The certificate Secret holds the serving and configuration client certificates and both CAs.
	// Like the other resources in this mode, it has no owner.
	certs := getObj(t, infra, testControllerNS, id.CertificateSecretName(), &corev1.Secret{})
	require.Empty(t, certs.OwnerReferences)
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

	// The proxy client certificate Secret holds the certificate the Gateway's proxies present to
	// the RLS, issued for the Gateway identity.
	proxyClient := getObj(t, infra, testControllerNS, id.ProxyClientSecretName(), &corev1.Secret{})
	require.Empty(t, proxyClient.OwnerReferences)
	require.Equal(t, id.Labels(), proxyClient.Labels)
	require.NotEmpty(t, proxyClient.Data[corev1.TLSPrivateKeyKey])
	proxyCert := parseCert(t, proxyClient.Data[corev1.TLSCertKey])
	require.Equal(t, []string{fqdn}, proxyCert.DNSNames)
	require.Empty(t, proxyCert.URIs)
	require.Equal(t, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, proxyCert.ExtKeyUsage)

	// The source Secret is used directly and is untouched.
	src := getObj(t, infra, testControllerNS, "team-a-redis", &corev1.Secret{})
	require.Empty(t, src.OwnerReferences)
	require.Len(t, src.Data, 2)

	// The Secrets are written before the Deployment, which is written once and already references
	// them and carries their versions.
	events := rec.snapshot()
	var deployWrites []int
	for idx, e := range events {
		if strings.HasPrefix(e, "apply *v1.Deployment") {
			deployWrites = append(deployWrites, idx)
		}
	}
	require.Len(t, deployWrites, 1, events)
	deployWrite := deployWrites[0]
	require.Contains(t, events[deployWrite], "cert="+certVersion+" cred=cred-v1", events)
	for _, name := range []string{id.CertificateSecretName(), id.ProxyClientSecretName()} {
		write := indexOf(events, func(e string) bool { return e == "create *v1.Secret "+name })
		require.NotEqual(t, -1, write, events)
		require.Less(t, write, deployWrite, events)
	}

	// A second reconciliation reuses the certificates and writes no Secret.
	rec.reset()
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	certs2 := getObj(t, infra, testControllerNS, id.CertificateSecretName(), &corev1.Secret{})
	require.Equal(t, certs.Data, certs2.Data)
	require.Equal(t, proxyClient.Data, getObj(t, infra, testControllerNS, id.ProxyClientSecretName(), &corev1.Secret{}).Data)
	require.Equal(t, certVersion, getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{}).Spec.Template.Annotations[scope.AnnotationCertificateVersion])
	for _, e := range rec.snapshot() {
		require.NotContains(t, e, "*v1.Secret", "no Secret write expected on an unchanged reconcile")
	}

	// Updating the original Secret rolls the Deployment without writing a Redis Secret.
	src.Data["url"] = []byte("redis://user:rotated@redis-a:6379")
	require.NoError(t, infra.Client.Update(ctx, src))
	rl.Credentials[0].Version = "cred-v2"
	rec.reset()
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	deploy = getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.Equal(t, "cred-v2", deploy.Spec.Template.Annotations[scope.AnnotationRedisURLVersion])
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
		GatewayNamespace: "team-a",
		GatewayName:      "gw",
		Namespace:        "team-a",
		OwnerReference:   &ir.ResourceMetadata{Kind: "Gateway", Name: "gw"},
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
			State:           ir.RateLimitCredentialValid,
			Version:         "cred-v1",
		}},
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
	require.Empty(t, getObj(t, infra, "team-a", "redis-client", &corev1.Secret{}).OwnerReferences)

	certs := getObj(t, infra, "team-a", id.CertificateSecretName(), &corev1.Secret{})
	require.Equal(t, gwOwner, certs.OwnerReferences)
	serving := parseCert(t, certs.Data[ratelimit.CertSecretServingCertKey])
	require.Contains(t, serving.DNSNames, id.ServiceFQDN("team-a", "cluster.local"))
	proxyClient := getObj(t, infra, "team-a", id.ProxyClientSecretName(), &corev1.Secret{})
	require.Equal(t, certs.OwnerReferences, proxyClient.OwnerReferences)
	require.Equal(t, []string{id.ServiceFQDN("team-a", "cluster.local")}, parseCert(t, proxyClient.Data[corev1.TLSCertKey]).DNSNames)

	// Nothing is created in the controller namespace.
	requireAbsent(t, infra, id.ResourceName(), &appsv1.Deployment{})
	requireAbsent(t, infra, id.CertificateSecretName(), &corev1.Secret{})
	requireAbsent(t, infra, id.ProxyClientSecretName(), &corev1.Secret{})

	// The Gateway is recreated under the same name: the certificate Secrets, whose data is
	// unchanged, follow the new owner, so garbage collection of the old Gateway doesn't delete them.
	require.NoError(t, infra.Client.Delete(ctx, gateway))
	recreated := &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "gw", UID: "gateway-uid-2"}}
	require.NoError(t, infra.Client.Create(ctx, recreated))
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	newOwner := []metav1.OwnerReference{{APIVersion: "gateway.networking.k8s.io/v1", Kind: "Gateway", Name: "gw", UID: "gateway-uid-2"}}
	for _, name := range []string{id.CertificateSecretName(), id.ProxyClientSecretName()} {
		updated := getObj(t, infra, "team-a", name, &corev1.Secret{})
		require.Equal(t, newOwner, updated.OwnerReferences, name)
	}
	require.Equal(t, certs.Data, getObj(t, infra, "team-a", id.CertificateSecretName(), &corev1.Secret{}).Data)
}

func TestDedicatedRateLimitProxyClientCertificate(t *testing.T) {
	ctx := context.Background()
	objs := append(controlPlaneObjects(t), redisSourceSecret("redis://redis-a:6379"))
	infra, rec := newDedicatedTestInfra(t, false, nil, objs...)
	rl := dedicatedInfraIR("gw")
	id := identityOf(rl)
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	certVersion := deploy.Spec.Template.Annotations[scope.AnnotationCertificateVersion]
	issued := getObj(t, infra, testControllerNS, id.ProxyClientSecretName(), &corev1.Secret{})

	// A certificate that no longer matches the CA or the identity is reissued, without changing
	// the RLS pod template: only the proxies use it.
	issued.Data[corev1.TLSCertKey] = []byte("not a certificate")
	require.NoError(t, infra.Client.Update(ctx, issued))
	rec.reset()
	require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	require.Contains(t, rec.snapshot(), "update *v1.Secret "+id.ProxyClientSecretName())
	reissued := getObj(t, infra, testControllerNS, id.ProxyClientSecretName(), &corev1.Secret{})
	require.Equal(t, []string{id.ServiceFQDN(testControllerNS, "cluster.local")}, parseCert(t, reissued.Data[corev1.TLSCertKey]).DNSNames)
	deploy = getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.Equal(t, certVersion, deploy.Spec.Template.Annotations[scope.AnnotationCertificateVersion])

	// A Secret with the same name that the RLS does not own is never overwritten.
	foreign := reissued.DeepCopy()
	foreign.Labels = nil
	foreign.Data = map[string][]byte{corev1.TLSCertKey: []byte("foreign")}
	require.NoError(t, infra.Client.Update(ctx, foreign))
	err := infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl)
	require.ErrorContains(t, err, "the Secret "+testControllerNS+"/"+id.ProxyClientSecretName()+" already exists and is not owned")
	require.Equal(t, []byte("foreign"), getObj(t, infra, testControllerNS, id.ProxyClientSecretName(), &corev1.Secret{}).Data[corev1.TLSCertKey])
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

	err := infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl)
	require.ErrorContains(t, err, "missing permission to create secrets in namespace "+testControllerNS)
	require.NotContains(t, err.Error(), "redis://")

	// The Deployment directly references the Redis URL even when certificate writes fail.
	getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.Service{})
	deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.NotContains(t, deploy.Spec.Template.Annotations, scope.AnnotationCertificateVersion)
	require.Equal(t, "cred-v1", deploy.Spec.Template.Annotations[scope.AnnotationRedisURLVersion])
	require.Equal(t, &corev1.SecretKeySelector{
		LocalObjectReference: corev1.LocalObjectReference{Name: "team-a-redis"},
		Key:                  "url",
	}, redisURLRef(deploy))
}

func TestDedicatedRateLimitCAUnavailable(t *testing.T) {
	ctx := context.Background()
	infra, _ := newDedicatedTestInfra(t, false, nil, redisSourceSecret("redis://redis-a:6379"))
	rl := dedicatedInfraIR("gw")
	id := identityOf(rl)

	err := infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl)
	require.ErrorContains(t, err, scope.CASecretName)

	getObj(t, infra, testControllerNS, id.ResourceName(), &corev1.Service{})
	deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
	require.NotContains(t, deploy.Spec.Template.Annotations, scope.AnnotationCertificateVersion)
	requireAbsent(t, infra, id.CertificateSecretName(), &corev1.Secret{})
	requireAbsent(t, infra, id.ProxyClientSecretName(), &corev1.Secret{})
	// The missing CA is reported once, not again for the proxy client certificate.
	require.Equal(t, 1, strings.Count(err.Error(), scope.CASecretName), err)
	// The credentials are still provisioned.
	require.Equal(t, "cred-v1", deploy.Spec.Template.Annotations[scope.AnnotationRedisURLVersion])
}

func TestDedicatedRateLimitInvalidCredentials(t *testing.T) {
	ctx := context.Background()

	t.Run("initially missing source retains a required reference", func(t *testing.T) {
		infra, _ := newDedicatedTestInfra(t, false, nil, controlPlaneObjects(t)...)
		rl := dedicatedInfraIR("gw")
		rl.Credentials[0].State = ir.RateLimitCredentialMissing
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: "team-a-redis"},
			Key:                  "url",
		}, redisURLRef(deploy))

		source := redisSourceSecret("redis://redis-a:6379")
		source.ResourceVersion = ""
		require.NoError(t, infra.Client.Create(ctx, source))
		rl.Credentials[0].State = ir.RateLimitCredentialValid
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
	})

	t.Run("initially missing key retains a required reference to the source", func(t *testing.T) {
		source := redisSourceSecret("redis://redis-a:6379")
		source.Namespace = "team-a"
		delete(source.Data, "url")
		infra, _ := newDedicatedTestInfra(t, true, nil, append(controlPlaneObjects(t), source)...)
		rl := dedicatedInfraIR("gw")
		rl.Namespace = "team-a"
		rl.Credentials[0].SecretNamespace = rl.Namespace
		rl.Credentials[0].State = ir.RateLimitCredentialMissing
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy := getObj(t, infra, rl.Namespace, identityOf(rl).ResourceName(), &appsv1.Deployment{})
		require.Equal(t, rl.Config.Backend.Redis.URLRef.SecretKeyRef, redisURLRef(deploy))
	})

	t.Run("a key change makes new pods wait for the new key", func(t *testing.T) {
		source := redisSourceSecret("redis://redis-a:6379")
		source.Namespace = "team-a"
		infra, _ := newDedicatedTestInfra(t, true, nil, append(controlPlaneObjects(t), source)...)
		rl := dedicatedInfraIR("gw")
		rl.Namespace = "team-a"
		rl.Credentials[0].SecretNamespace = rl.Namespace
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))

		// The Secret still has the old key, but not the new one.
		rl.Config.Backend.Redis.URLRef.SecretKeyRef.Key = "url2"
		rl.Credentials[0].Keys = []string{"url2"}
		rl.Credentials[0].State = ir.RateLimitCredentialMissing
		rl.Credentials[0].Version = "cred-v2"
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy := getObj(t, infra, rl.Namespace, id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: "team-a-redis"},
			Key:                  "url2",
		}, redisURLRef(deploy))
	})

	t.Run("a reference to a Secret outside the RLS namespace is blocked", func(t *testing.T) {
		infra, _ := newDedicatedTestInfra(t, false, nil, controlPlaneObjects(t)...)
		rl := dedicatedInfraIR("gw")
		rl.Credentials[0].SecretNamespace = "team-a"
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, unavailableRedisURLRef(id), redisURLRef(deploy))
	})

	t.Run("a malformed Redis URL blocks new pods until repaired", func(t *testing.T) {
		infra, _ := newDedicatedTestInfra(t, false, nil, controlPlaneObjects(t)...)
		rl := dedicatedInfraIR("gw")
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))

		rl.Credentials[0].State = ir.RateLimitCredentialInvalid
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy := getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, unavailableRedisURLRef(id), redisURLRef(deploy))

		rl.Credentials[0].State = ir.RateLimitCredentialValid
		rl.Credentials[0].Version = "cred-v2"
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy = getObj(t, infra, testControllerNS, id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, rl.Config.Backend.Redis.URLRef.SecretKeyRef, redisURLRef(deploy))
		require.Equal(t, "cred-v2", deploy.Spec.Template.Annotations[scope.AnnotationRedisURLVersion])
	})

	t.Run("malformed TLS credentials block new pods", func(t *testing.T) {
		infra, _ := newDedicatedTestInfra(t, false, nil, controlPlaneObjects(t)...)
		rl := dedicatedInfraIR("gw")
		rl.Config.Backend.Redis = &egv1a1.RateLimitRedisSettings{
			URL: new("redis:6379"),
			TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-client"}},
		}
		rl.Credentials = []*ir.RateLimitCredential{{
			Purpose:         ir.RateLimitCredentialRedisTLS,
			SecretNamespace: testControllerNS,
			SecretName:      "redis-client",
			Keys:            []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey},
			State:           ir.RateLimitCredentialInvalid,
		}}
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		id := identityOf(rl)
		deploy := getObj(t, infra, rl.Namespace, id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, unavailableRedisTLSMount(id), liveTemplate(deploy).RedisTLS)
	})

	t.Run("initially missing TLS Secret makes new pods wait for it", func(t *testing.T) {
		infra, _ := newDedicatedTestInfra(t, false, nil, controlPlaneObjects(t)...)
		rl := dedicatedInfraIR("gw")
		rl.Config.Backend.Redis = &egv1a1.RateLimitRedisSettings{
			URL: new("redis:6379"),
			TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-client"}},
		}
		rl.Credentials = []*ir.RateLimitCredential{{
			Purpose:         ir.RateLimitCredentialRedisTLS,
			SecretNamespace: testControllerNS,
			SecretName:      "redis-client",
			Keys:            []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey},
			State:           ir.RateLimitCredentialMissing,
		}}
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy := getObj(t, infra, rl.Namespace, identityOf(rl).ResourceName(), &appsv1.Deployment{})
		require.Equal(t, &ratelimit.SecretMount{
			SecretName: "redis-client",
			Keys:       []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey},
		}, liveTemplate(deploy).RedisTLS)
	})

	t.Run("revoked direct mount is removed", func(t *testing.T) {
		// GatewayNamespace mode: a Secret in the Gateway namespace is mounted directly, not copied.
		tlsSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "redis-client"},
			Data:       map[string][]byte{"tls.crt": []byte("crt"), "tls.key": []byte("key")},
		}
		gateway := &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "gw", UID: "gateway-uid"}}
		objs := append(controlPlaneObjects(t), gateway, tlsSecret)
		infra, _ := newDedicatedTestInfra(t, true, nil, objs...)
		rl := dedicatedInfraIR("gw")
		rl.Namespace = "team-a"
		rl.Config.Backend.Redis = &egv1a1.RateLimitRedisSettings{
			URL: new("redis:6379"),
			TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{Name: "redis-client"}},
		}
		rl.Credentials = []*ir.RateLimitCredential{{ // #nosec G101 -- a Secret reference, not a credential
			Purpose:         ir.RateLimitCredentialRedisTLS,
			SecretNamespace: "team-a",
			SecretName:      "redis-client",
			Keys:            []string{"tls.crt", "tls.key"},
			State:           ir.RateLimitCredentialValid,
		}}
		id := identityOf(rl)
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))

		// A missing key in a still-authorized Secret preserves its existing mount.
		rl.Credentials[0].State = ir.RateLimitCredentialMissing
		require.NoError(t, infra.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy := getObj(t, infra, "team-a", id.ResourceName(), &appsv1.Deployment{})
		require.NotNil(t, liveTemplate(deploy).RedisTLS)

		// Deny the reference and simulate a controller restart with a fresh Infra on the same client.
		rl.Credentials[0].State = ir.RateLimitCredentialDenied
		restarted := NewInfra(infra.Client.Client, &config.Server{
			EnvoyGateway:        infra.EnvoyGateway,
			ControllerNamespace: testControllerNS,
			DNSDomain:           "cluster.local",
			Logger:              infra.logger,
		}, infra.errors)
		require.NoError(t, restarted.CreateOrUpdateDedicatedRateLimitInfra(ctx, rl))
		deploy = getObj(t, restarted, "team-a", id.ResourceName(), &appsv1.Deployment{})
		require.Equal(t, unavailableRedisTLSMount(id), liveTemplate(deploy).RedisTLS)
		getObj(t, restarted, "team-a", "redis-client", &corev1.Secret{})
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
			err := infra.DeleteDedicatedRateLimitInfra(ctx, types.NamespacedName{Namespace: "team-a", Name: "gw-a"}, testControllerNS)
			denySecrets = false
			if withSecretPermission {
				require.NoError(t, err)
			} else {
				// The caller learns that Secrets were left behind, so it can try again.
				require.Error(t, err)
				getObj(t, infra, testControllerNS, idA.CertificateSecretName(), &corev1.Secret{})
			}

			requireAbsent(t, infra, idA.ResourceName(), &appsv1.Deployment{})
			requireAbsent(t, infra, idA.ResourceName(), &corev1.Service{})
			requireAbsent(t, infra, idA.ResourceName(), &corev1.ServiceAccount{})
			requireAbsent(t, infra, idA.StatsdConfigMapName(), &corev1.ConfigMap{})
			if withSecretPermission {
				requireAbsent(t, infra, idA.CertificateSecretName(), &corev1.Secret{})
				requireAbsent(t, infra, idA.ProxyClientSecretName(), &corev1.Secret{})
			}

			// The other Gateway's dedicated RLS and the source Secret are untouched.
			getObj(t, infra, testControllerNS, idB.ResourceName(), &appsv1.Deployment{})
			getObj(t, infra, testControllerNS, idB.ResourceName(), &corev1.Service{})
			getObj(t, infra, testControllerNS, idB.ResourceName(), &corev1.ServiceAccount{})
			getObj(t, infra, testControllerNS, idB.StatsdConfigMapName(), &corev1.ConfigMap{})
			getObj(t, infra, testControllerNS, idB.CertificateSecretName(), &corev1.Secret{})
			getObj(t, infra, testControllerNS, idB.ProxyClientSecretName(), &corev1.Secret{})
			getObj(t, infra, testControllerNS, "team-a-redis", &corev1.Secret{})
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
	partial := scope.GatewayIdentity(gw("gw-c"))
	// A dedicated RLS whose Secret could not be deleted with the rest of it.
	leaked := scope.GatewayIdentity(gw("gw-d"))
	objs := append(controlPlaneObjects(t), redisSourceSecret("redis://redis-a:6379"),
		gateway("gw-a"), gateway("gw-c"),
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
			Namespace: testControllerNS, Name: partial.ResourceName(), Labels: partial.Labels(),
		}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Namespace: testControllerNS, Name: leaked.CertificateSecretName(), Labels: leaked.Labels(),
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
	old := scope.GatewayIdentity(gw("gw-a"))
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
		{Gateway: gw("gw-d"), Namespace: testControllerNS, GatewayExists: false},
	}, found)
}

func TestRecoverDedicatedRateLimitWithOnlyHPAOrPDB(t *testing.T) {
	for _, kind := range []string{"hpa", "pdb"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			gw := types.NamespacedName{Namespace: "team-a", Name: "deleted"}
			id := scope.GatewayIdentity(gw)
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
