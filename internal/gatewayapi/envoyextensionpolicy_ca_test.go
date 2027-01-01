// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/wasm"
)

type caCapturingMockWasmCache struct {
	GetFunc func(downloadURL string, opts *wasm.GetOptions) (string, string, error)
}

func (m *caCapturingMockWasmCache) Start(_ context.Context) {}
func (m *caCapturingMockWasmCache) Get(downloadURL string, opts *wasm.GetOptions) (string, string, error) {
	if m.GetFunc != nil {
		return m.GetFunc(downloadURL, opts)
	}
	return "http://eg.default/wasm", "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef", nil
}

func TestBuildWasmWithTLS(t *testing.T) {
	ns := "default"
	caData := []byte("fake-ca-cert")

	tests := []struct {
		name      string
		source    egv1a1.WasmModuleSource
		resources *resource.Resources
		wantCA    []byte
		wantErr   bool
	}{
		{
			name: "HTTP with TLS",
			source: egv1a1.WasmModuleSource{
				Type: new(egv1a1.HTTPWasmModuleSourceType),
				HTTP: &egv1a1.HTTPWasmCodeSource{
					URL: "https://example.com/wasm",
					TLS: &egv1a1.WasmCodeSourceTLSConfig{
						CACertificateRef: gwapiv1.SecretObjectReference{
							Name: "ca-secret",
						},
					},
				},
			},
			resources: &resource.Resources{
				Secrets: []*corev1.Secret{
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: ns,
							Name:      "ca-secret",
						},
						Data: map[string][]byte{
							"ca.crt": caData,
						},
					},
				},
			},
			wantCA: caData,
		},
		{
			name: "Image with TLS",
			source: egv1a1.WasmModuleSource{
				Type: new(egv1a1.ImageWasmModuleSourceType),
				Image: &egv1a1.ImageWasmCodeSource{
					URL: "example.com/wasm:v1",
					TLS: &egv1a1.WasmCodeSourceTLSConfig{
						CACertificateRef: gwapiv1.SecretObjectReference{
							Name: "ca-secret",
						},
					},
				},
			},
			resources: &resource.Resources{
				Secrets: []*corev1.Secret{
					{
						ObjectMeta: metav1.ObjectMeta{
							Namespace: ns,
							Name:      "ca-secret",
						},
						Data: map[string][]byte{
							"ca.crt": caData,
						},
					},
				},
			},
			wantCA: caData,
		},
		{
			name: "HTTP with TLS error",
			source: egv1a1.WasmModuleSource{
				Type: new(egv1a1.HTTPWasmModuleSourceType),
				HTTP: &egv1a1.HTTPWasmCodeSource{
					URL: "https://example.com/wasm",
					TLS: &egv1a1.WasmCodeSourceTLSConfig{
						CACertificateRef: gwapiv1.SecretObjectReference{
							Name: "non-existent",
						},
					},
				},
			},
			resources: &resource.Resources{},
			wantErr:   true,
		},
		{
			name: "Image with TLS error",
			source: egv1a1.WasmModuleSource{
				Type: new(egv1a1.ImageWasmModuleSourceType),
				Image: &egv1a1.ImageWasmCodeSource{
					URL: "example.com/wasm:v1",
					TLS: &egv1a1.WasmCodeSourceTLSConfig{
						CACertificateRef: gwapiv1.SecretObjectReference{
							Name: "non-existent",
						},
					},
				},
			},
			resources: &resource.Resources{},
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedCA []byte
			mockCache := &caCapturingMockWasmCache{
				GetFunc: func(_ string, opts *wasm.GetOptions) (string, string, error) {
					capturedCA = opts.CACert
					return "http://eg.default/wasm", "1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef", nil
				},
			}

			translator := &Translator{
				TranslatorContext: &TranslatorContext{},
				WasmCache:         mockCache,
			}
			if tt.resources != nil {
				translator.SetSecrets(tt.resources.Secrets)
				translator.SetConfigMaps(tt.resources.ConfigMaps)
				translator.SetClusterTrustBundles(tt.resources.ClusterTrustBundles)
			}

			policy := &egv1a1.EnvoyExtensionPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "policy-ns",
					Name:      "test-policy",
				},
			}

			// The CA is read from the namespace of the EnvoyProxy, not the policy.
			envoyProxy := &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "test-proxy"},
				Spec: egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{{Name: "test-module", Source: tt.source}},
				},
			}
			gateway := &GatewayContext{envoyProxy: envoyProxy, gatewayEnvoyProxy: envoyProxy, envoyProxyFromGateway: true}

			_, err := translator.buildWasm("test-wasm", &egv1a1.Wasm{Name: new("test-module")}, policy, 0, tt.resources, gateway)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.wantCA, capturedCA)
			}
		})
	}
}
