// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestRateLimitSecretRefs(t *testing.T) {
	ep := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "ep"},
		Spec: egv1a1.EnvoyProxySpec{
			RateLimit: &egv1a1.EnvoyProxyRateLimit{
				RateLimit: egv1a1.RateLimit{
					Backend: egv1a1.RateLimitDatabaseBackend{
						Type: egv1a1.RedisBackendType,
						Redis: &egv1a1.RateLimitRedisSettings{
							URLRef: &egv1a1.RedisURLSource{SecretKeyRef: &corev1.SecretKeySelector{
								LocalObjectReference: corev1.LocalObjectReference{Name: "redis-url"},
								Key:                  "url",
							}},
							TLS: &egv1a1.RedisTLSSettings{CertificateRef: &gwapiv1.SecretObjectReference{
								Name:      "redis-tls",
								Namespace: new(gwapiv1.Namespace("envoy-gateway-system")),
							}},
						},
					},
				},
			},
		},
	}
	// A TLS Secret outside the workload namespace is never read.
	require.Equal(t, []types.NamespacedName{
		{Namespace: "team-a", Name: "redis-url"},
	}, rateLimitSecretRefs(ep, ep.Namespace))

	require.Equal(t, []types.NamespacedName{
		{Namespace: "envoy-gateway-system", Name: "redis-url"},
		{Namespace: "envoy-gateway-system", Name: "redis-tls"},
	}, rateLimitSecretRefs(ep, "envoy-gateway-system"))

	ep.Spec.RateLimit.Backend.Redis.TLS.CertificateRef.Namespace = nil
	require.Equal(t, []types.NamespacedName{
		{Namespace: "team-a", Name: "redis-url"},
		{Namespace: "team-a", Name: "redis-tls"},
	}, rateLimitSecretRefs(ep, ep.Namespace))
	require.Empty(t, rateLimitSecretRefs(&egv1a1.EnvoyProxy{}, "team-a"))

	const controllerNamespace = "envoy-gateway-system"
	for _, gatewayNamespaceMode := range []bool{false, true} {
		secret := func(namespace string) *corev1.Secret {
			return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "redis-url"}}
		}
		r := &gatewayAPIReconciler{
			client: fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).
				WithObjects(secret(controllerNamespace), secret(ep.Namespace)).Build(),
			namespace: controllerNamespace,
			envoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				ExtensionAPIs: &egv1a1.ExtensionAPISettings{EnableDedicatedRateLimit: true},
			}},
			gatewayNamespaceMode: gatewayNamespaceMode,
			log:                  logging.DefaultLogger(io.Discard, egv1a1.LogLevelInfo),
		}
		tree := resource.NewResources()
		r.processDedicatedRateLimitSecrets(t.Context(), ep, newResourceMapping(), tree)
		namespace := controllerNamespace
		if gatewayNamespaceMode {
			namespace = ep.Namespace
		}
		require.Len(t, tree.Secrets, 1)
		require.Equal(t, namespace, tree.Secrets[0].Namespace)
	}
}

func TestIsRateLimitCertificateSecret(t *testing.T) {
	gateway := types.NamespacedName{Namespace: "team-a", Name: "gw"}
	id := scope.GatewayIdentity(gateway)
	enabled := &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
		ExtensionAPIs: &egv1a1.ExtensionAPISettings{EnableDedicatedRateLimit: true},
	}}
	secret := func(name string, labels map[string]string) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "controller", Name: name, Labels: labels}}
	}
	otherLabels := scope.GatewayIdentity(types.NamespacedName{Namespace: "team-a", Name: "other"}).Labels()
	cases := []struct {
		name   string
		eg     *egv1a1.EnvoyGateway
		secret *corev1.Secret
		want   bool
	}{
		{name: "proxy client Secret", eg: enabled, secret: secret(id.ProxyClientSecretName(), id.Labels()), want: true},
		{name: "feature disabled", eg: &egv1a1.EnvoyGateway{}, secret: secret(id.ProxyClientSecretName(), id.Labels())},
		{name: "serving Secret", eg: enabled, secret: secret(id.CertificateSecretName(), id.Labels()), want: true},
		{name: "unrelated Secret", eg: enabled, secret: secret("other", id.Labels())},
		{name: "no labels", eg: enabled, secret: secret(id.ProxyClientSecretName(), nil)},
		{name: "labels of another Gateway", eg: enabled, secret: secret(id.ProxyClientSecretName(), otherLabels)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &gatewayAPIReconciler{envoyGateway: tc.eg}
			require.Equal(t, tc.want, r.isRateLimitCertificateSecret(tc.secret))
		})
	}
}

func TestProcessRateLimitCertificateSecrets(t *testing.T) {
	const controllerNS = "envoy-gateway-system"
	gtw := &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "gw"}}
	id := scope.GatewayIdentity(types.NamespacedName{Namespace: gtw.Namespace, Name: gtw.Name})
	dedicated := &egv1a1.EnvoyProxy{Spec: egv1a1.EnvoyProxySpec{RateLimit: &egv1a1.EnvoyProxyRateLimit{}}}
	enabled := &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
		ExtensionAPIs: &egv1a1.ExtensionAPISettings{EnableDedicatedRateLimit: true},
	}}
	secretsIn := func(ns string) []client.Object {
		secrets := make([]client.Object, 0, 2)
		for _, name := range []string{id.ProxyClientSecretName(), id.CertificateSecretName()} {
			secrets = append(secrets, &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: id.Labels(), UID: "uid", ResourceVersion: "1"},
				Data:       map[string][]byte{corev1.TLSPrivateKeyKey: []byte("key")},
			})
		}
		return secrets
	}
	cases := []struct {
		name                 string
		eg                   *egv1a1.EnvoyGateway
		ep                   *egv1a1.EnvoyProxy
		gatewayNamespaceMode bool
		objects              []client.Object
		wantNS               string
	}{
		{name: "default mode", eg: enabled, ep: dedicated, objects: append(secretsIn(controllerNS), secretsIn("team-a")...), wantNS: controllerNS},
		{name: "gateway namespace mode", eg: enabled, ep: dedicated, gatewayNamespaceMode: true, objects: append(secretsIn(controllerNS), secretsIn("team-a")...), wantNS: "team-a"},
		{name: "not issued yet", eg: enabled, ep: dedicated},
		{name: "no dedicated rate limit service", eg: enabled, ep: &egv1a1.EnvoyProxy{}, objects: secretsIn(controllerNS)},
		{name: "feature disabled", eg: &egv1a1.EnvoyGateway{}, ep: dedicated, objects: secretsIn(controllerNS)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &gatewayAPIReconciler{
				client:               fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(tc.objects...).Build(),
				envoyGateway:         tc.eg,
				namespace:            controllerNS,
				gatewayNamespaceMode: tc.gatewayNamespaceMode,
				log:                  logging.DefaultLogger(io.Discard, egv1a1.LogLevelInfo),
			}
			resourceMap := newResourceMapping()
			tree := resource.NewResources()
			r.processRateLimitCertificateSecrets(t.Context(), gtw, tc.ep, resourceMap, tree)
			// Processing the same Gateway twice adds the Secret once.
			r.processRateLimitCertificateSecrets(t.Context(), gtw, tc.ep, resourceMap, tree)
			if tc.wantNS == "" {
				require.Empty(t, tree.Secrets)
				return
			}
			require.Len(t, tree.Secrets, 2)
			var names []string
			for _, secret := range tree.Secrets {
				names = append(names, secret.Name)
				require.Equal(t, tc.wantNS, secret.Namespace)
				require.Equal(t, types.UID("uid"), secret.UID)
				require.Equal(t, "1", secret.ResourceVersion)
				if secret.Name == id.CertificateSecretName() {
					require.Empty(t, secret.Data)
				} else {
					require.NotEmpty(t, secret.Data)
				}
			}
			require.ElementsMatch(t, []string{id.ProxyClientSecretName(), id.CertificateSecretName()}, names)
		})
	}
}

// TestProcessRateLimitCASecretWithoutKey checks that the RLS CA Secret enters the resourceTree
// without its private key, which only the infrastructure needs.
func TestProcessRateLimitCASecretWithoutKey(t *testing.T) {
	ca := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "envoy-gateway-system", Name: scope.CASecretName},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       []byte("cert"),
			corev1.TLSPrivateKeyKey: []byte("key"),
		},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(ca).Build()
	r := &gatewayAPIReconciler{
		client:    cli,
		namespace: "envoy-gateway-system",
		envoyGateway: &egv1a1.EnvoyGateway{EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
			ExtensionAPIs: &egv1a1.ExtensionAPISettings{EnableDedicatedRateLimit: true},
		}},
	}
	tree := resource.NewResources()
	require.NoError(t, r.processRateLimitCASecret(t.Context(), tree, newResourceMapping()))
	require.Len(t, tree.Secrets, 1)
	require.Equal(t, map[string][]byte{corev1.TLSCertKey: []byte("cert")}, tree.Secrets[0].Data)

	// The Secret in the cluster keeps its key.
	stored := &corev1.Secret{}
	require.NoError(t, cli.Get(t.Context(), client.ObjectKeyFromObject(ca), stored))
	require.Equal(t, []byte("key"), stored.Data[corev1.TLSPrivateKeyKey])
}
