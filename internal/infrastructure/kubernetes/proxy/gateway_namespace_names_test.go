// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package proxy

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	infracommon "github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/common"
	"github.com/envoyproxy/gateway/internal/utils"
)

func TestGatewayNamespaceResourceNames(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeKubernetes,
		Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
			EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
				Deploy: &egv1a1.KubernetesDeployMode{Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace)},
			},
		},
	}
	for _, name := range []string{strings.Repeat("a", 63), strings.Repeat("a", 64), strings.Repeat("a", 253), "gateway.example", "123"} {
		t.Run(name, func(t *testing.T) {
			infra := newTestInfraWithNamespacedName(types.NamespacedName{Namespace: "default", Name: name})
			infra.Proxy.GetProxyMetadata().Labels = gatewayapi.GatewayOwnerLabels("default", name)
			r, err := NewResourceRender(context.Background(), newFakeKubernetesInfraProvider(cfg), infra)
			require.NoError(t, err)
			svc, err := r.Service()
			require.NoError(t, err)
			sa, err := r.ServiceAccount()
			require.NoError(t, err)
			dp, err := r.Deployment()
			require.NoError(t, err)
			require.NotNil(t, dp)
			expected := utils.GatewayResourceName(name)
			require.Equal(t, expected, svc.Name)
			require.Equal(t, expected, sa.Name)
			require.Equal(t, expected, dp.Name)
			require.Equal(t, expected, dp.Spec.Template.Spec.ServiceAccountName)
			account, ok := infracommon.ProxyServiceAccount("default/"+name, infra.Proxy, r.EnvoyProxyPatchDisabled)
			require.True(t, ok)
			require.Equal(t, sa.Name, account.Name)
			require.Equal(t, "default", account.Namespace)
			selector, err := metav1.LabelSelectorAsSelector(dp.Spec.Selector)
			require.NoError(t, err)
			require.True(t, selector.Matches(labels.Set(dp.Spec.Template.Labels)))
			require.True(t, labels.SelectorFromSet(svc.Spec.Selector).Matches(labels.Set(dp.Spec.Template.Labels)))
			require.Equal(t, gatewayapi.GatewayNameLabelValue(name), sa.Labels[gatewayapi.OwningGatewayNameLabel])
		})
	}
}
