// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestServiceAccountName(t *testing.T) {
	for _, tt := range []struct {
		name     string
		config   *egv1a1.EnvoyProxy
		fallback string
		want     string
	}{
		{name: "no config", fallback: "gateway-1", want: "gateway-1"},
		{name: "no provider", config: &egv1a1.EnvoyProxy{}, fallback: "gateway-1", want: "gateway-1"},
		{name: "controller namespace default", fallback: "envoy-default-gateway-1-abcd1234", want: "envoy-default-gateway-1-abcd1234"},
		{
			name: "no Kubernetes config",
			config: &egv1a1.EnvoyProxy{Spec: egv1a1.EnvoyProxySpec{
				Provider: &egv1a1.EnvoyProxyProvider{Type: egv1a1.EnvoyProxyProviderTypeKubernetes},
			}},
			fallback: "gateway-1", want: "gateway-1",
		},
		{
			name: "custom service account",
			config: &egv1a1.EnvoyProxy{Spec: egv1a1.EnvoyProxySpec{
				Provider: &egv1a1.EnvoyProxyProvider{
					Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
						EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{Name: new("custom-sa")},
					},
				},
			}},
			fallback: "gateway-1", want: "custom-sa",
		},
		{
			name: "service account without name",
			config: &egv1a1.EnvoyProxy{Spec: egv1a1.EnvoyProxySpec{
				Provider: &egv1a1.EnvoyProxyProvider{
					Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
						EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{},
					},
				},
			}},
			fallback: "gateway-1", want: "gateway-1",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := tt.config.DeepCopy()
			assert.Equal(t, tt.want, ServiceAccountName(tt.config, tt.fallback))
			assert.Equal(t, before, tt.config)
		})
	}
}

func testProxyInfra(namespace, gateway string, account *string) *ir.ProxyInfra {
	proxy := &ir.ProxyInfra{Namespace: namespace, Name: gateway}
	if account != nil {
		proxy.Config = &egv1a1.EnvoyProxy{
			Spec: egv1a1.EnvoyProxySpec{
				Provider: &egv1a1.EnvoyProxyProvider{
					Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
						EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{Name: account},
					},
				},
			},
		}
	}
	return proxy
}

func TestProxyServiceAccount(t *testing.T) {
	for _, tt := range []struct {
		name  string
		key   string
		proxy *ir.ProxyInfra
		want  types.NamespacedName
	}{
		{
			name: "default service account", key: "tenant-a/gateway-1",
			proxy: testProxyInfra("tenant-a", "gateway-1", nil),
			want:  types.NamespacedName{Namespace: "tenant-a", Name: "gateway-1"},
		},
		{
			name: "custom service account", key: "tenant-a/gateway-1",
			proxy: testProxyInfra("tenant-a", "gateway-1", new("custom-sa")),
			want:  types.NamespacedName{Namespace: "tenant-a", Name: "custom-sa"},
		},
		{
			name: "inconsistent namespace", key: "tenant-b/gateway-1",
			proxy: testProxyInfra("tenant-a", "gateway-1", nil),
		},
		{
			name: "inconsistent gateway", key: "tenant-a/gateway-2",
			proxy: testProxyInfra("tenant-a", "gateway-1", nil),
		},
		{
			name: "missing namespace", key: "/gateway-1",
			proxy: testProxyInfra("", "gateway-1", nil),
		},
		{
			name: "missing gateway", key: "tenant-a/",
			proxy: testProxyInfra("tenant-a", "", nil),
		},
		{
			name: "empty custom account", key: "tenant-a/gateway-1",
			proxy: testProxyInfra("tenant-a", "gateway-1", new("")),
		},
		{name: "nil proxy", key: "tenant-a/gateway-1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var before *ir.ProxyInfra
			if tt.proxy != nil {
				before = tt.proxy.DeepCopy()
			}
			account, ok := ProxyServiceAccount(tt.key, tt.proxy, false)
			assert.Equal(t, tt.want, account)
			assert.Equal(t, tt.want.Name != "", ok)
			assert.Equal(t, before, tt.proxy)
		})
	}
}

func TestProxyServiceAccountName(t *testing.T) {
	patch := func(mergeType egv1a1.MergeType, raw string) *egv1a1.KubernetesPatchSpec {
		return &egv1a1.KubernetesPatchSpec{Type: new(mergeType), Value: apiextensionsv1.JSON{Raw: []byte(raw)}}
	}
	deployment := func(account *string, p *egv1a1.KubernetesPatchSpec) *egv1a1.EnvoyProxy {
		config := testProxyInfra("tenant-a", "gateway-1", account).Config
		if config == nil {
			config = testProxyInfra("tenant-a", "gateway-1", new("gateway-1")).Config
			config.Spec.Provider.Kubernetes.EnvoyServiceAccount = nil
		}
		config.Spec.Provider.Kubernetes.EnvoyDeployment = &egv1a1.KubernetesDeploymentSpec{Patch: p}
		return config
	}
	daemonSet := func(p *egv1a1.KubernetesPatchSpec) *egv1a1.EnvoyProxy {
		config := deployment(nil, nil)
		config.Spec.Provider.Kubernetes.EnvoyDeployment = nil
		config.Spec.Provider.Kubernetes.EnvoyDaemonSet = &egv1a1.KubernetesDaemonSetSpec{Patch: p}
		return config
	}
	const setAccount = `{"spec":{"template":{"spec":{"serviceAccountName":"patched"}}}}`

	for _, tt := range []struct {
		name          string
		config        *egv1a1.EnvoyProxy
		patchDisabled bool
		want          string
		wantErr       bool
	}{
		{name: "no config", want: "gateway-1"},
		{name: "custom account", config: testProxyInfra("tenant-a", "gateway-1", new("custom")).Config, want: "custom"},
		{name: "deployment without patch", config: deployment(new("custom"), nil), want: "custom"},
		{name: "deployment strategic merge", config: deployment(new("custom"), patch(egv1a1.StrategicMerge, setAccount)), want: "patched"},
		{name: "deployment JSON merge", config: deployment(nil, patch(egv1a1.JSONMerge, setAccount)), want: "patched"},
		{name: "daemonset strategic merge", config: daemonSet(patch(egv1a1.StrategicMerge, setAccount)), want: "patched"},
		{
			name:   "patch leaves the account alone",
			config: deployment(new("custom"), patch(egv1a1.StrategicMerge, `{"spec":{"template":{"spec":{"hostNetwork":true}}}}`)),
			want:   "custom",
		},
		{
			name:   "patch clears the account",
			config: deployment(new("custom"), patch(egv1a1.JSONMerge, `{"spec":{"template":{"spec":{"serviceAccountName":null}}}}`)),
			want:   "default",
		},
		{
			name: "patch sets the deprecated alias",
			config: deployment(new("custom"), patch(egv1a1.JSONMerge,
				`{"spec":{"template":{"spec":{"serviceAccountName":null,"serviceAccount":"alias"}}}}`)),
			want: "alias",
		},
		{
			name:          "patches disabled",
			config:        deployment(new("custom"), patch(egv1a1.StrategicMerge, setAccount)),
			patchDisabled: true,
			want:          "custom",
		},
		{name: "invalid patch", config: deployment(nil, patch(egv1a1.StrategicMerge, `{`)), wantErr: true},
		{name: "unsupported patch type", config: daemonSet(patch(egv1a1.Replace, setAccount)), wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var before *egv1a1.EnvoyProxy
			if tt.config != nil {
				before = tt.config.DeepCopy()
			}
			got, err := ProxyServiceAccountName(tt.config, "gateway-1", tt.patchDisabled)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
			assert.Equal(t, before, tt.config)
		})
	}

	// A patch that cannot be applied leaves the Gateway without an authorized account.
	proxy := &ir.ProxyInfra{Namespace: "tenant-a", Name: "gateway-1", Config: deployment(nil, patch(egv1a1.StrategicMerge, `{`))}
	account, ok := ProxyServiceAccount("tenant-a/gateway-1", proxy, false)
	assert.False(t, ok)
	assert.Empty(t, account)
	account, ok = ProxyServiceAccount("tenant-a/gateway-1", proxy, true)
	assert.True(t, ok)
	assert.Equal(t, types.NamespacedName{Namespace: "tenant-a", Name: "gateway-1"}, account)
}
