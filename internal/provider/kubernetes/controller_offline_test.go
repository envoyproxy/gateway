// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	client "sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/message"
)

func TestNewOfflineGatewayAPIController(t *testing.T) {
	t.Run("offline controller requires config and resources", func(t *testing.T) {
		_, err := NewOfflineGatewayAPIController(context.Background(), nil, nil, nil)
		require.Error(t, err)
	})

	t.Run("offline controller does not support k8s provider type", func(t *testing.T) {
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)

		cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
			Type: egv1a1.ProviderTypeKubernetes,
		}
		pResources := new(message.ProviderResources)
		_, err = NewOfflineGatewayAPIController(context.Background(), cfg, nil, pResources)
		require.Error(t, err)
	})

	t.Run("offline controller creation success", func(t *testing.T) {
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)

		cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
			Type: egv1a1.ProviderTypeCustom,
		}
		pResources := new(message.ProviderResources)
		_, err = NewOfflineGatewayAPIController(context.Background(), cfg, nil, pResources)
		require.NoError(t, err)
	})

	t.Run("offline controller with extension server and custom resource creation success", func(t *testing.T) {
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)

		extGVK := egv1a1.GroupVersionKind{
			Group:   "gateway.example.io",
			Version: "v1alpha1",
			Kind:    "CustomRouteFilterResource",
		}
		extServerPolicyGVK := egv1a1.GroupVersionKind{
			Group:   "extensions.example.io",
			Version: "v1alpha1",
			Kind:    "CustomExtensionServerPolicy",
		}
		extBackendGVK := egv1a1.GroupVersionKind{
			Group:   "backend.example.io",
			Version: "v1alpha1",
			Kind:    "CustomBackendResource",
		}

		cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
			Type: egv1a1.ProviderTypeCustom,
		}
		cfg.EnvoyGateway.ExtensionManager = &egv1a1.ExtensionManager{
			Resources:        []egv1a1.GroupVersionKind{extGVK},
			PolicyResources:  []egv1a1.GroupVersionKind{extServerPolicyGVK},
			BackendResources: []egv1a1.GroupVersionKind{extBackendGVK},
		}

		pResources := new(message.ProviderResources)
		reconciler, err := NewOfflineGatewayAPIController(context.Background(), cfg, nil, pResources)
		require.NoError(t, err)
		require.NotNil(t, reconciler)

		// Verify version registration and that the custom resource is recognized by the scheme
		assert.True(t, reconciler.client.Scheme().IsVersionRegistered(schema.GroupVersion{Group: extGVK.Group, Version: extGVK.Version}))
		assert.True(t, reconciler.client.Scheme().IsGroupRegistered(extGVK.Group))
		assert.True(t, reconciler.client.Scheme().Recognizes(schema.GroupVersionKind{Group: extGVK.Group, Version: extGVK.Version, Kind: extGVK.Kind}))
		assert.True(t, reconciler.client.Scheme().IsVersionRegistered(schema.GroupVersion{Group: extServerPolicyGVK.Group, Version: extServerPolicyGVK.Version}))
		assert.True(t, reconciler.client.Scheme().IsGroupRegistered(extServerPolicyGVK.Group))
		assert.True(t, reconciler.client.Scheme().Recognizes(schema.GroupVersionKind{Group: extServerPolicyGVK.Group, Version: extServerPolicyGVK.Version, Kind: extServerPolicyGVK.Kind}))
		assert.True(t, reconciler.client.Scheme().IsVersionRegistered(schema.GroupVersion{Group: extBackendGVK.Group, Version: extBackendGVK.Version}))
		assert.True(t, reconciler.client.Scheme().IsGroupRegistered(extBackendGVK.Group))
		assert.True(t, reconciler.client.Scheme().Recognizes(schema.GroupVersionKind{Group: extBackendGVK.Group, Version: extBackendGVK.Version, Kind: extBackendGVK.Kind}))

		// Verify the custom resource can be loaded from YAML
		inFile := "testdata/custom-resource.yaml"
		data, err := os.ReadFile(inFile)
		require.NoError(t, err)
		resources, err := resource.LoadResourcesFromYAMLBytes(data, true, cfg.EnvoyGateway)
		require.NoError(t, err)
		// Expect 1 extension server policy and 2 extension-managed resources (route filter and backend)
		require.Len(t, resources.ExtensionServerPolicies, 1)
		require.Len(t, resources.ExtensionRefFilters, 2)

		// Verify the custom resources get the default namespace
		require.Equal(t, config.DefaultNamespace, resources.ExtensionServerPolicies[0].GetNamespace())
		require.Equal(t, config.DefaultNamespace, resources.ExtensionRefFilters[0].GetNamespace())
		require.Equal(t, config.DefaultNamespace, resources.ExtensionRefFilters[1].GetNamespace())
	})

	t.Run("offline controller registers resources from every extension manager", func(t *testing.T) {
		cfg, err := config.New(os.Stdout, os.Stderr)
		require.NoError(t, err)

		extGVK := egv1a1.GroupVersionKind{
			Group:   "gateway.example.io",
			Version: "v1alpha1",
			Kind:    "CustomRouteFilterResource",
		}
		extServerPolicyGVK := egv1a1.GroupVersionKind{
			Group:   "extensions.example.io",
			Version: "v1alpha1",
			Kind:    "CustomExtensionServerPolicy",
		}
		extBackendGVK := egv1a1.GroupVersionKind{
			Group:   "backend.example.io",
			Version: "v1alpha1",
			Kind:    "CustomBackendResource",
		}
		extSecretGVK := egv1a1.GroupVersionKind{
			Group:   "cert.example.io",
			Version: "v1alpha1",
			Kind:    "CustomCertificate",
		}
		cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
			Type: egv1a1.ProviderTypeCustom,
		}
		cfg.EnvoyGateway.ExtensionManagers = []egv1a1.ExtensionManager{
			{
				Name:            "first",
				Resources:       []egv1a1.GroupVersionKind{extGVK},
				PolicyResources: []egv1a1.GroupVersionKind{extServerPolicyGVK},
			},
			{
				Name:             "second",
				BackendResources: []egv1a1.GroupVersionKind{extBackendGVK},
				SecretResources:  []egv1a1.GroupVersionKind{extSecretGVK},
			},
		}
		pResources := new(message.ProviderResources)
		reconciler, err := NewOfflineGatewayAPIController(context.Background(), cfg, nil, pResources)
		require.NoError(t, err)
		require.NotNil(t, reconciler)

		require.Equal(t, []schema.GroupVersionKind{schema.GroupVersionKind(extGVK)}, reconciler.extGVKs)
		require.Equal(t, []schema.GroupVersionKind{schema.GroupVersionKind(extServerPolicyGVK)}, reconciler.extServerPolicies)
		require.Equal(t, []schema.GroupVersionKind{schema.GroupVersionKind(extBackendGVK)}, reconciler.extBackendGVKs)
		require.Equal(t, []schema.GroupVersionKind{schema.GroupVersionKind(extSecretGVK)}, reconciler.extSecretGVKs)
		require.True(t, reconciler.extBackendCRDExists[schema.GroupVersionKind(extBackendGVK)])
		require.True(t, reconciler.extSecretCRDExists[schema.GroupVersionKind(extSecretGVK)])
		for _, gvk := range []egv1a1.GroupVersionKind{extGVK, extServerPolicyGVK, extBackendGVK, extSecretGVK} {
			assert.True(t, reconciler.client.Scheme().Recognizes(schema.GroupVersionKind(gvk)), "%s is not registered", gvk.Kind)
		}
	})
}

func TestNewOfflineGatewayAPIControllerIndexRegistration(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeCustom,
	}

	pResources := new(message.ProviderResources)
	reconciler, err := NewOfflineGatewayAPIController(context.Background(), cfg, nil, pResources)
	require.NoError(t, err)
	require.NotNil(t, reconciler)

	// verify all indices registered by newOfflineGatewayAPIClient are usable via MatchingFields
	cli := reconciler.Client

	t.Run("Gateway indices", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.GatewayList{}, client.MatchingFields{classGatewayIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.GatewayList{}, client.MatchingFields{secretGatewayIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("ListenerSet index", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.ListenerSetList{}, client.MatchingFields{gatewayListenerSetIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.ListenerSetList{}, client.MatchingFields{secretListenerSetIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("HTTPRoute indices", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.HTTPRouteList{}, client.MatchingFields{gatewayHTTPRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.HTTPRouteList{}, client.MatchingFields{backendHTTPRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.HTTPRouteList{}, client.MatchingFields{listenerSetHTTPRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.HTTPRouteList{}, client.MatchingFields{httpRouteFilterHTTPRouteIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("GRPCRoute indices", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.GRPCRouteList{}, client.MatchingFields{gatewayGRPCRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.GRPCRouteList{}, client.MatchingFields{backendGRPCRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.GRPCRouteList{}, client.MatchingFields{listenerSetGRPCRouteIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("TCPRoute indices", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.TCPRouteList{}, client.MatchingFields{gatewayTCPRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.TCPRouteList{}, client.MatchingFields{backendTCPRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.TCPRouteList{}, client.MatchingFields{listenerSetTCPRouteIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("UDPRoute indices", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.UDPRouteList{}, client.MatchingFields{gatewayUDPRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.UDPRouteList{}, client.MatchingFields{backendUDPRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.UDPRouteList{}, client.MatchingFields{listenerSetUDPRouteIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("TLSRoute indices", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.TLSRouteList{}, client.MatchingFields{gatewayTLSRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.TLSRouteList{}, client.MatchingFields{backendTLSRouteIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.TLSRouteList{}, client.MatchingFields{listenerSetTLSRouteIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("EndpointSlice indices", func(t *testing.T) {
		err := cli.List(context.Background(), &discoveryv1.EndpointSliceList{}, client.MatchingFields{serviceEndpointSliceIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &discoveryv1.EndpointSliceList{}, client.MatchingFields{serviceImportEndpointSliceIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("EnvoyProxy indices", func(t *testing.T) {
		err := cli.List(context.Background(), &egv1a1.EnvoyProxyList{}, client.MatchingFields{backendEnvoyProxyTelemetryIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.EnvoyProxyList{}, client.MatchingFields{secretEnvoyProxyIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.EnvoyProxyList{}, client.MatchingFields{configMapEnvoyProxyIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.EnvoyProxyList{}, client.MatchingFields{clusterTrustBundleEnvoyProxyIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("BackendTrafficPolicy index", func(t *testing.T) {
		err := cli.List(context.Background(), &egv1a1.BackendTrafficPolicyList{}, client.MatchingFields{configMapBtpIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("ClientTrafficPolicy indices", func(t *testing.T) {
		err := cli.List(context.Background(), &egv1a1.ClientTrafficPolicyList{}, client.MatchingFields{configMapCtpIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.ClientTrafficPolicyList{}, client.MatchingFields{secretCtpIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.ClientTrafficPolicyList{}, client.MatchingFields{clusterTrustBundleCtpIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("SecurityPolicy indices", func(t *testing.T) {
		err := cli.List(context.Background(), &egv1a1.SecurityPolicyList{}, client.MatchingFields{secretSecurityPolicyIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.SecurityPolicyList{}, client.MatchingFields{backendSecurityPolicyIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.SecurityPolicyList{}, client.MatchingFields{configMapSecurityPolicyIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("EnvoyExtensionPolicy indices", func(t *testing.T) {
		err := cli.List(context.Background(), &egv1a1.EnvoyExtensionPolicyList{}, client.MatchingFields{backendEnvoyExtensionPolicyIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.EnvoyExtensionPolicyList{}, client.MatchingFields{secretEnvoyExtensionPolicyIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.EnvoyExtensionPolicyList{}, client.MatchingFields{configMapEepIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.EnvoyExtensionPolicyList{}, client.MatchingFields{clusterTrustBundleEepIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("BackendTLSPolicy indices", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1.BackendTLSPolicyList{}, client.MatchingFields{configMapBtlsIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.BackendTLSPolicyList{}, client.MatchingFields{secretBtlsIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &gwapiv1.BackendTLSPolicyList{}, client.MatchingFields{clusterTrustBundleBtlsIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("Backend indices", func(t *testing.T) {
		err := cli.List(context.Background(), &egv1a1.BackendList{}, client.MatchingFields{configMapBackendIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.BackendList{}, client.MatchingFields{secretBackendIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.BackendList{}, client.MatchingFields{clusterTrustBundleBackendIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("HTTPRouteFilter indices", func(t *testing.T) {
		err := cli.List(context.Background(), &egv1a1.HTTPRouteFilterList{}, client.MatchingFields{configMapHTTPRouteFilterIndex: "any"})
		require.NoError(t, err)
		err = cli.List(context.Background(), &egv1a1.HTTPRouteFilterList{}, client.MatchingFields{secretHTTPRouteFilterIndex: "any"})
		require.NoError(t, err)
	})

	t.Run("ReferenceGrant index", func(t *testing.T) {
		err := cli.List(context.Background(), &gwapiv1b1.ReferenceGrantList{}, client.MatchingFields{refGrantFromNamespaceToKindIndex: "any"})
		require.NoError(t, err)
	})
}

// TestOfflineControllerSeedsSecrets verifies that the offline controller seeds
// the fake Kubernetes client with the secrets normally created by the CertGen
// job. Without these, the reconciler logs spurious errors on every startup.
// See https://github.com/envoyproxy/gateway/issues/6596
func TestOfflineControllerSeedsSecrets(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeCustom,
	}
	pResources := new(message.ProviderResources)
	reconciler, err := NewOfflineGatewayAPIController(context.Background(), cfg, nil, pResources)
	require.NoError(t, err)

	cases := []struct {
		name       string
		secretType corev1.SecretType
		keys       []string
	}{
		{
			name:       "envoy-gateway",
			secretType: corev1.SecretTypeTLS,
			keys:       []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey, "ca.crt"},
		},
		{
			name:       "envoy",
			secretType: corev1.SecretTypeTLS,
			keys:       []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey, "ca.crt"},
		},
		{
			name:       "envoy-rate-limit",
			secretType: corev1.SecretTypeTLS,
			keys:       []string{corev1.TLSCertKey, corev1.TLSPrivateKeyKey, "ca.crt"},
		},
		{
			name:       "envoy-oidc-hmac",
			secretType: corev1.SecretTypeOpaque,
			keys:       []string{"hmac-secret"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var secret corev1.Secret
			err := reconciler.Client.Get(context.Background(), types.NamespacedName{
				Namespace: cfg.ControllerNamespace,
				Name:      tc.name,
			}, &secret)
			require.NoError(t, err)
			assert.Equal(t, tc.secretType, secret.Type)
			for _, key := range tc.keys {
				assert.NotEmpty(t, secret.Data[key], "expected key %s to have data", key)
			}
		})
	}
}

// TestOfflineClientUint64Fields guards against the fake client's managed-fields
// tracker panicking with "unsupported type: uint64" on API fields such as
// ConsistentHash.TableSize, which hung standalone mode.
func TestOfflineClientUint64Fields(t *testing.T) {
	cli := newOfflineGatewayAPIClient(nil, false)
	ctx := context.Background()

	btp := &egv1a1.BackendTrafficPolicy{
		TypeMeta: metav1.TypeMeta{
			APIVersion: egv1a1.GroupVersion.String(),
			Kind:       egv1a1.KindBackendTrafficPolicy,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "consistent-hash",
			Namespace: "default",
		},
		Spec: egv1a1.BackendTrafficPolicySpec{
			LoadBalancer: &egv1a1.LoadBalancer{
				Type: egv1a1.ConsistentHashLoadBalancerType,
				ConsistentHash: &egv1a1.ConsistentHash{
					Type:      egv1a1.SourceIPConsistentHashType,
					TableSize: new(uint64(65537)),
				},
			},
		},
	}

	require.NotPanics(t, func() {
		require.NoError(t, cli.Create(ctx, btp.DeepCopy()))
	})

	got := &egv1a1.BackendTrafficPolicy{}
	require.NoError(t, cli.Get(ctx, client.ObjectKeyFromObject(btp), got))
	require.Equal(t, uint64(65537), *got.Spec.LoadBalancer.ConsistentHash.TableSize)

	updated := btp.DeepCopy()
	updated.Spec.LoadBalancer.ConsistentHash.TableSize = new(uint64(131071))
	require.NotPanics(t, func() {
		require.NoError(t, cli.Patch(ctx, updated, client.Merge))
	})
	require.NoError(t, cli.Get(ctx, client.ObjectKeyFromObject(btp), got))
	require.Equal(t, uint64(131071), *got.Spec.LoadBalancer.ConsistentHash.TableSize)
}
