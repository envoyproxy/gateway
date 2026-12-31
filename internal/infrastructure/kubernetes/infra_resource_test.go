// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/proxy"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/message"
	egmetrics "github.com/envoyproxy/gateway/internal/metrics"
)

// newDeleteTrackingClient builds a fake client whose interceptor counts
// DeleteAllOf invocations per concrete Go type (e.g. "*v1.DaemonSet").
func newDeleteTrackingClient(mu *sync.Mutex, counts map[string]int) client.Client {
	return fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithInterceptorFuncs(interceptor.Funcs{
			Patch: interceptorFunc.Patch,
			DeleteAllOf: func(ctx context.Context, clnt client.WithWatch, obj client.Object, opts ...client.DeleteAllOfOption) error {
				kind := fmt.Sprintf("%T", obj)
				mu.Lock()
				counts[kind]++
				mu.Unlock()
				return clnt.DeleteAllOf(ctx, obj, opts...)
			},
		}).
		Build()
}

func setupDeleteMetricsRecorder(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	previousProvider := otel.GetMeterProvider()
	previousDeleteTotal := resourceDeleteTotal
	previousDeleteDuration := resourceDeleteDurationSeconds

	otel.SetMeterProvider(provider)
	resourceDeleteTotal = egmetrics.NewCounter(
		"resource_delete_total",
		"Total number of deleted resources.",
	)
	resourceDeleteDurationSeconds = egmetrics.NewHistogram(
		"resource_delete_duration_seconds",
		"How long in seconds a resource be deleted successfully.",
		[]float64{0.001, 0.01, 0.1, 1, 5, 10},
	)

	t.Cleanup(func() {
		resourceDeleteTotal = previousDeleteTotal
		resourceDeleteDurationSeconds = previousDeleteDuration
		otel.SetMeterProvider(previousProvider)
	})

	return reader
}

func collectDeleteSuccessTotalForKind(t *testing.T, reader *sdkmetric.ManualReader, kind string) float64 {
	t.Helper()

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	var total float64
	for _, scopeMetric := range rm.ScopeMetrics {
		for _, metric := range scopeMetric.Metrics {
			if metric.Name != "resource_delete_total" {
				continue
			}

			sum, ok := metric.Data.(metricdata.Sum[float64])
			require.True(t, ok, "resource_delete_total should export a float64 sum")

			for _, point := range sum.DataPoints {
				if attributeValue(point.Attributes, "kind") == kind && attributeValue(point.Attributes, "status") == egmetrics.StatusSuccess {
					total += point.Value
				}
			}
		}
	}

	return total
}

func attributeValue(set attribute.Set, key string) string {
	for _, kv := range set.ToSlice() {
		if string(kv.Key) == key {
			return kv.Value.AsString()
		}
	}

	return ""
}

var sharedTestLabels = map[string]string{
	"app.kubernetes.io/name":                         "envoy",
	"app.kubernetes.io/component":                    "proxy",
	"app.kubernetes.io/managed-by":                   "envoy-gateway",
	"gateway.envoyproxy.io/owning-gateway-namespace": "default",
	"gateway.envoyproxy.io/owning-gateway-name":      "test-gw",
}

// standardDeploymentInfra returns an ir.Infra in Deployment mode
// (no DaemonSet, no HPA, no PDB configured).
func standardDeploymentInfra() *ir.Infra {
	infra := ir.NewInfra()
	infra.GetProxyInfra().GetProxyMetadata().Labels = sharedTestLabels
	infra.GetProxyInfra().GetProxyMetadata().OwnerReference = &ir.ResourceMetadata{
		Kind: resource.KindGateway,
		Name: testGatewayClass,
	}
	return infra
}

// daemonSetModeInfra returns an ir.Infra in DaemonSet mode
// (EnvoyDaemonSet configured, EnvoyDeployment is nil, no HPA, no PDB).
func daemonSetModeInfra() *ir.Infra {
	infra := ir.NewInfra()
	infra.GetProxyInfra().GetProxyMetadata().Labels = sharedTestLabels
	infra.GetProxyInfra().GetProxyMetadata().OwnerReference = &ir.ResourceMetadata{
		Kind: resource.KindGateway,
		Name: testGatewayClass,
	}
	infra.GetProxyInfra().Config = &egv1a1.EnvoyProxy{
		Spec: egv1a1.EnvoyProxySpec{
			Provider: &egv1a1.EnvoyProxyProvider{
				Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
					// DaemonSet mode: Deployment() returns nil, DaemonSet() returns non-nil.
					EnvoyDaemonSet: apihelpers.DefaultKubernetesDaemonSet(egv1a1.DefaultEnvoyProxyImage),
					EnvoyService:   apihelpers.DefaultKubernetesService(),
				},
			},
		},
	}
	return infra
}

// TestNoopDeleteMetricsSuppressedInDeploymentMode verifies that in Deployment mode,
// optional-resource cleanup does not record success delete metrics when those
// resources do not exist.
func TestNoopDeleteMetricsSuppressedInDeploymentMode(t *testing.T) {
	reader := setupDeleteMetricsRecorder(t)
	cli := newDeleteTrackingClient(&sync.Mutex{}, make(map[string]int))
	kube := newTestInfraWithClient(t, cli)
	require.NoError(t, setupOwnerReferenceResources(context.Background(), kube.Client))

	err := kube.CreateOrUpdateProxyInfra(context.Background(), standardDeploymentInfra())
	require.NoError(t, err)

	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "DaemonSet"),
		"no-op reconcile should not record a successful delete metric for DaemonSet")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "HPA"),
		"no-op reconcile should not record a successful delete metric for HPA")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "PDB"),
		"no-op reconcile should not record a successful delete metric for PDB")
}

// TestNoopDeleteMetricsSuppressedInDaemonSetMode verifies that in DaemonSet mode,
// optional-resource cleanup does not record success delete metrics when those
// resources do not exist.
func TestNoopDeleteMetricsSuppressedInDaemonSetMode(t *testing.T) {
	reader := setupDeleteMetricsRecorder(t)
	cli := newDeleteTrackingClient(&sync.Mutex{}, make(map[string]int))
	kube := newTestInfraWithClient(t, cli)
	require.NoError(t, setupOwnerReferenceResources(context.Background(), kube.Client))

	err := kube.CreateOrUpdateProxyInfra(context.Background(), daemonSetModeInfra())
	require.NoError(t, err)

	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "Deployment"),
		"no-op reconcile should not record a successful delete metric for Deployment")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "HPA"),
		"no-op reconcile should not record a successful delete metric for HPA")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "PDB"),
		"no-op reconcile should not record a successful delete metric for PDB")
}

// TestDeleteMetricsRecordedForStaleResourcesInDeploymentMode verifies that in
// Deployment mode, stale DaemonSet/HPA/PDB cleanup records successful delete
// metrics when those resources actually exist.
func TestDeleteMetricsRecordedForStaleResourcesInDeploymentMode(t *testing.T) {
	reader := setupDeleteMetricsRecorder(t)
	cli := newDeleteTrackingClient(&sync.Mutex{}, make(map[string]int))
	kube := newTestInfraWithClient(t, cli)
	ctx := context.Background()
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	// Pre-create stale resources from a previous DaemonSet-mode configuration.
	ds := &appsv1.DaemonSet{}
	ds.Name = "envoy-default-test-gw-abc123"
	ds.Namespace = kube.ControllerNamespace
	ds.Labels = sharedTestLabels
	require.NoError(t, cli.Create(ctx, ds))

	hpa := &autoscalingv2.HorizontalPodAutoscaler{}
	hpa.Name = "envoy-default-test-gw-abc123"
	hpa.Namespace = kube.ControllerNamespace
	hpa.Labels = sharedTestLabels
	require.NoError(t, cli.Create(ctx, hpa))

	pdb := &policyv1.PodDisruptionBudget{}
	pdb.Name = "envoy-default-test-gw-abc123"
	pdb.Namespace = kube.ControllerNamespace
	pdb.Labels = sharedTestLabels
	require.NoError(t, cli.Create(ctx, pdb))

	// Reconcile in Deployment mode → should DELETE the stale DaemonSet/HPA/PDB.
	err := kube.CreateOrUpdateProxyInfra(ctx, standardDeploymentInfra())
	require.NoError(t, err)

	assert.Positive(t, collectDeleteSuccessTotalForKind(t, reader, "DaemonSet"),
		"stale DaemonSet cleanup should record a successful delete metric")
	assert.Positive(t, collectDeleteSuccessTotalForKind(t, reader, "HPA"),
		"stale HPA cleanup should record a successful delete metric")
	assert.Positive(t, collectDeleteSuccessTotalForKind(t, reader, "PDB"),
		"stale PDB cleanup should record a successful delete metric")
}

// TestDeleteMetricsRecordedForStaleResourcesInDaemonSetMode verifies that in
// DaemonSet mode, stale Deployment cleanup records a successful delete metric
// when the resource actually exists.
func TestDeleteMetricsRecordedForStaleResourcesInDaemonSetMode(t *testing.T) {
	reader := setupDeleteMetricsRecorder(t)
	cli := newDeleteTrackingClient(&sync.Mutex{}, make(map[string]int))
	kube := newTestInfraWithClient(t, cli)
	ctx := context.Background()
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	// Pre-create a stale Deployment from a previous Deployment-mode configuration.
	deploy := &appsv1.Deployment{}
	deploy.Name = "envoy-default-test-gw-abc123"
	deploy.Namespace = kube.ControllerNamespace
	deploy.Labels = sharedTestLabels
	require.NoError(t, cli.Create(ctx, deploy))

	// Reconcile in DaemonSet mode → should DELETE the stale Deployment.
	err := kube.CreateOrUpdateProxyInfra(ctx, daemonSetModeInfra())
	require.NoError(t, err)

	assert.Positive(t, collectDeleteSuccessTotalForKind(t, reader, "Deployment"),
		"stale Deployment cleanup should record a successful delete metric")
}

// TestNoopDeleteMetricsStaySuppressedAcrossDeploymentReconciles is a regression test that runs
// CreateOrUpdateProxyInfra multiple times in Deployment mode and verifies
// that repeated no-op reconciles still do not emit successful delete metrics
// for optional resources that were already absent.
func TestNoopDeleteMetricsStaySuppressedAcrossDeploymentReconciles(t *testing.T) {
	reader := setupDeleteMetricsRecorder(t)
	cli := newDeleteTrackingClient(&sync.Mutex{}, make(map[string]int))
	kube := newTestInfraWithClient(t, cli)
	ctx := context.Background()
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	infra := standardDeploymentInfra()

	// Simulate 3 consecutive reconcile loops.
	for i := 0; i < 3; i++ {
		require.NoError(t, kube.CreateOrUpdateProxyInfra(ctx, infra))
	}

	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "DaemonSet"),
		"repeated no-op reconciles should not record successful delete metrics for DaemonSet")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "HPA"),
		"repeated no-op reconciles should not record successful delete metrics for HPA")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "PDB"),
		"repeated no-op reconciles should not record successful delete metrics for PDB")
}

// TestNoopDeleteMetricsStaySuppressedAcrossDaemonSetReconciles is a regression test that runs
// CreateOrUpdateProxyInfra multiple times in DaemonSet mode and verifies
// that repeated no-op reconciles still do not emit successful delete metrics
// for optional resources that were already absent.
func TestNoopDeleteMetricsStaySuppressedAcrossDaemonSetReconciles(t *testing.T) {
	reader := setupDeleteMetricsRecorder(t)
	cli := newDeleteTrackingClient(&sync.Mutex{}, make(map[string]int))
	kube := newTestInfraWithClient(t, cli)
	ctx := context.Background()
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	infra := daemonSetModeInfra()

	// Simulate 3 consecutive reconcile loops.
	for i := 0; i < 3; i++ {
		require.NoError(t, kube.CreateOrUpdateProxyInfra(ctx, infra))
	}

	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "Deployment"),
		"repeated no-op reconciles should not record successful delete metrics for Deployment")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "HPA"),
		"repeated no-op reconciles should not record successful delete metrics for HPA")
	assert.Zero(t, collectDeleteSuccessTotalForKind(t, reader, "PDB"),
		"repeated no-op reconciles should not record successful delete metrics for PDB")
}

// owningLabels returns the full set of labels that envoy-gateway stamps on resources
// it manages for a given Gateway.
func owningLabels(ns, name string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by":         "envoy-gateway",
		gatewayapi.OwningGatewayNamespaceLabel: ns,
		gatewayapi.OwningGatewayNameLabel:      name,
	}
}

// owningClassLabels returns labels for a MergeGateways resource identified by GatewayClass.
func owningClassLabels(gwClass string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by":     "envoy-gateway",
		gatewayapi.OwningGatewayClassLabel: gwClass,
	}
}

// newGatewayNamespaceInfra returns a test Infra with GatewayNamespace mode enabled.
func newGatewayNamespaceInfra(t *testing.T, cli client.Client) *Infra {
	t.Helper()
	kube := newTestInfraWithClient(t, cli)
	kube.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeKubernetes,
		Kubernetes: &egv1a1.EnvoyGatewayKubernetesProvider{
			EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
				Deploy: &egv1a1.KubernetesDeployMode{
					Type: new(egv1a1.KubernetesDeployModeTypeGatewayNamespace),
				},
			},
		},
	}
	return kube
}

// TestOwnedByGateway covers ownedByGateway across all three labels.
func TestOwnedByGateway(t *testing.T) {
	tests := []struct {
		name     string
		existing map[string]string
		desired  map[string]string
		want     bool
	}{
		// gateway-scoped
		{
			name:     "gateway-scoped: exact match",
			existing: owningLabels("default", "my-gateway"),
			desired:  owningLabels("default", "my-gateway"),
			want:     true,
		},
		{
			name:     "gateway-scoped: different gateway name",
			existing: owningLabels("default", "other-gateway"),
			desired:  owningLabels("default", "my-gateway"),
			want:     false,
		},
		{
			name:     "gateway-scoped: different namespace",
			existing: owningLabels("other-ns", "my-gateway"),
			desired:  owningLabels("default", "my-gateway"),
			want:     false,
		},
		{
			name:     "gateway-scoped: managed-by absent on existing",
			existing: map[string]string{gatewayapi.OwningGatewayNamespaceLabel: "default", gatewayapi.OwningGatewayNameLabel: "my-gateway"},
			desired:  owningLabels("default", "my-gateway"),
			want:     false,
		},
		{
			name:     "gateway-scoped: managed-by wrong controller",
			existing: map[string]string{"app.kubernetes.io/managed-by": "helm", gatewayapi.OwningGatewayNamespaceLabel: "default", gatewayapi.OwningGatewayNameLabel: "my-gateway"},
			desired:  owningLabels("default", "my-gateway"),
			want:     false,
		},
		// gatewayclass-scoped
		{
			name:     "gatewayclass-scoped: exact match",
			existing: owningClassLabels("my-class"),
			desired:  owningClassLabels("my-class"),
			want:     true,
		},
		{
			name:     "gatewayclass-scoped: different class",
			existing: owningClassLabels("other-class"),
			desired:  owningClassLabels("my-class"),
			want:     false,
		},
		{
			name:     "gatewayclass-scoped: existing has correct managed-by but empty class",
			existing: map[string]string{"app.kubernetes.io/managed-by": "envoy-gateway"},
			desired:  owningClassLabels("my-class"),
			want:     false,
		},
		// no-identity-labels
		{
			name:     "no-identity-labels: existing has managed-by only",
			existing: map[string]string{"app.kubernetes.io/managed-by": "envoy-gateway"},
			desired:  map[string]string{"app.kubernetes.io/managed-by": "envoy-gateway"},
			want:     false,
		},
		{
			name:     "no-identity-labels: nil existing labels",
			existing: nil,
			desired:  map[string]string{"app.kubernetes.io/managed-by": "envoy-gateway"},
			want:     false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ownedByGateway(tt.existing, tt.desired))
		})
	}
}

// TestCheckOwnership_NotFound verifies that checkOwnership returns nil when the
// resource does not yet exist.
func TestCheckOwnership_NotFound(t *testing.T) {
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	sa := &corev1.ServiceAccount{
		TypeMeta:   metav1.TypeMeta{Kind: "ServiceAccount", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "does-not-exist", Labels: owningLabels("default", "my-gateway")},
	}
	require.NoError(t, kube.checkOwnership(context.Background(), sa))
}

// TestCheckOwnership_SameGateway verifies that checkOwnership returns nil when the
// resource already exists and is owned by the same Gateway being reconciled.
func TestCheckOwnership_SameGateway(t *testing.T) {
	ctx := context.Background()
	sa := &corev1.ServiceAccount{
		TypeMeta:   metav1.TypeMeta{Kind: "ServiceAccount", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "my-gateway", Labels: owningLabels("default", "my-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(sa).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	require.NoError(t, kube.checkOwnership(ctx, sa))
}

// TestCheckOwnership_UnownedResource verifies that checkOwnership returns an error
// when the resource exists but has no envoy-gateway ownership labels.
func TestCheckOwnership_UnownedResource(t *testing.T) {
	ctx := context.Background()
	existing := &corev1.ServiceAccount{
		TypeMeta:   metav1.TypeMeta{Kind: "ServiceAccount", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "envoy-gateway"},
	}
	desired := &corev1.ServiceAccount{
		TypeMeta:   metav1.TypeMeta{Kind: "ServiceAccount", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "envoy-gateway", Labels: owningLabels("kube-system", "envoy-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCheckOwnership_DifferentGateway verifies that a resource owned by another Gateway
// with same managed-by label, different owning-gateway identity is rejected.
func TestCheckOwnership_DifferentGateway(t *testing.T) {
	ctx := context.Background()
	existing := &corev1.ServiceAccount{
		TypeMeta:   metav1.TypeMeta{Kind: "ServiceAccount", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "shared-name", Labels: owningLabels("default", "gateway-a")},
	}
	desired := &corev1.ServiceAccount{
		TypeMeta:   metav1.TypeMeta{Kind: "ServiceAccount", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "shared-name", Labels: owningLabels("default", "gateway-b")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCheckOwnership_UnownedConfigMap verifies the same protection applies to ConfigMaps.
func TestCheckOwnership_UnownedConfigMap(t *testing.T) {
	ctx := context.Background()
	existing := &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{Kind: "ConfigMap", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "envoy-gateway", Labels: map[string]string{"app": "something-else"}},
	}
	desired := &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{Kind: "ConfigMap", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "kube-system", Name: "envoy-gateway", Labels: owningLabels("kube-system", "envoy-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCheckOwnership_UnownedDeployment verifies the protection applies to Deployments.
func TestCheckOwnership_UnownedDeployment(t *testing.T) {
	ctx := context.Background()
	existing := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway"},
	}
	desired := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway", Labels: owningLabels("gateway-ns", "my-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCheckOwnership_UnownedDaemonSet verifies the protection applies to DaemonSets.
func TestCheckOwnership_UnownedDaemonSet(t *testing.T) {
	ctx := context.Background()
	existing := &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{Kind: "DaemonSet", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway"},
	}
	desired := &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{Kind: "DaemonSet", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway", Labels: owningLabels("gateway-ns", "my-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCheckOwnership_UnownedService verifies the protection applies to Services.
func TestCheckOwnership_UnownedService(t *testing.T) {
	ctx := context.Background()
	existing := &corev1.Service{
		TypeMeta:   metav1.TypeMeta{Kind: "Service", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway"},
	}
	desired := &corev1.Service{
		TypeMeta:   metav1.TypeMeta{Kind: "Service", APIVersion: "v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway", Labels: owningLabels("gateway-ns", "my-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCheckOwnership_UnownedPDB verifies the protection applies to PodDisruptionBudgets.
func TestCheckOwnership_UnownedPDB(t *testing.T) {
	ctx := context.Background()
	existing := &policyv1.PodDisruptionBudget{
		TypeMeta:   metav1.TypeMeta{Kind: "PodDisruptionBudget", APIVersion: "policy/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway"},
	}
	desired := &policyv1.PodDisruptionBudget{
		TypeMeta:   metav1.TypeMeta{Kind: "PodDisruptionBudget", APIVersion: "policy/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway", Labels: owningLabels("gateway-ns", "my-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCheckOwnership_UnownedHPA verifies the protection applies to HPAs.
func TestCheckOwnership_UnownedHPA(t *testing.T) {
	ctx := context.Background()
	existing := &autoscalingv2.HorizontalPodAutoscaler{
		TypeMeta:   metav1.TypeMeta{Kind: "HorizontalPodAutoscaler", APIVersion: "autoscaling/v2"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway"},
	}
	desired := &autoscalingv2.HorizontalPodAutoscaler{
		TypeMeta:   metav1.TypeMeta{Kind: "HorizontalPodAutoscaler", APIVersion: "autoscaling/v2"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "gateway-ns", Name: "my-gateway", Labels: owningLabels("gateway-ns", "my-gateway")},
	}
	cli := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme()).WithObjects(existing).Build()
	kube := newGatewayNamespaceInfra(t, cli)

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

// TestCreateOrUpdateDeployment_UnmanagedSameNameReturnsOwnershipError is a regression test
// for #9132: in GatewayNamespace mode, when a pre-existing, unmanaged Deployment shares the
// Gateway's name (e.g. an unrelated nginx Deployment), the reconcile must surface a clear
// ownership-conflict error rather than the misleading "illegal change in a custom label"
// selector-migration error. The latter fired because the unmanaged Deployment has a different
// selector, and the ownership check ran after the selector-migration block.
func TestCreateOrUpdateDeployment_UnmanagedSameNameReturnsOwnershipError(t *testing.T) {
	ctx := context.Background()

	_, gwInfra, gwCfg, err := setupCreateOrUpdateProxyDeployment(t, true)
	require.NoError(t, err)

	// An unrelated, unmanaged Deployment with a different selector and no envoy-gateway
	// labels — the nginx scenario from the issue. In GatewayNamespace mode the managed
	// Deployment is named after the Gateway (gateway-1) in its namespace (ns1).
	unmanaged := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1"},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "nginx"}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "nginx", Image: "nginx"}}},
			},
		},
	}
	cli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(unmanaged).
		WithInterceptorFuncs(interceptorFunc).
		Build()
	errorNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
	kube := NewInfra(cli, gwCfg, errorNotifier)
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	r, err := proxy.NewResourceRender(ctx, kube, gwInfra)
	require.NoError(t, err)

	err = kube.createOrUpdateDeployment(ctx, r)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
	assert.NotContains(t, err.Error(), "illegal change in a custom label",
		"unmanaged same-name Deployment must not surface the selector-migration error")

	// The unmanaged Deployment must be left untouched: no envoy-gateway labels applied.
	got := &appsv1.Deployment{}
	require.NoError(t, kube.Client.Get(ctx, client.ObjectKey{Namespace: "ns1", Name: "gateway-1"}, got))
	assert.NotContains(t, got.Labels, "app.kubernetes.io/managed-by",
		"unmanaged Deployment must not be adopted")
}

// TestCreateOrUpdateDaemonSet_UnmanagedSameNameReturnsOwnershipError is the DaemonSet-mode
// counterpart of the Deployment regression test above for #9132.
func TestCreateOrUpdateDaemonSet_UnmanagedSameNameReturnsOwnershipError(t *testing.T) {
	ctx := context.Background()

	// Build a DaemonSet-mode infra in GatewayNamespace mode.
	deploy, gwInfra, gwCfg, err := setupCreateOrUpdateProxyDaemonSet(t, true)
	require.NoError(t, err)
	require.NotNil(t, deploy)

	unmanaged := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1"},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "nginx"}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "nginx", Image: "nginx"}}},
			},
		},
	}
	cli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(unmanaged).
		WithInterceptorFuncs(interceptorFunc).
		Build()
	errorNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
	kube := NewInfra(cli, gwCfg, errorNotifier)
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	r, err := proxy.NewResourceRender(ctx, kube, gwInfra)
	require.NoError(t, err)

	err = kube.createOrUpdateDaemonSet(ctx, r)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
	assert.NotContains(t, err.Error(), "illegal change in a custom label",
		"unmanaged same-name DaemonSet must not surface the selector-migration error")

	got := &appsv1.DaemonSet{}
	require.NoError(t, kube.Client.Get(ctx, client.ObjectKey{Namespace: "ns1", Name: "gateway-1"}, got))
	assert.NotContains(t, got.Labels, "app.kubernetes.io/managed-by",
		"unmanaged DaemonSet must not be adopted")
}

// TestCreateOrUpdateDeployment_OwnedSameNameStillApplies confirms that an EG-managed
// Deployment sharing the Gateway name is still updated normally in GatewayNamespace mode —
// i.e. the ownership check added for #9132 does not block the legitimate reconcile path.
func TestCreateOrUpdateDeployment_OwnedSameNameStillApplies(t *testing.T) {
	ctx := context.Background()

	_, gwInfra, gwCfg, err := setupCreateOrUpdateProxyDeployment(t, true)
	require.NoError(t, err)

	cli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithInterceptorFuncs(interceptorFunc).
		Build()
	errorNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
	kube := NewInfra(cli, gwCfg, errorNotifier)
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	// First reconcile creates the managed Deployment (no pre-existing object).
	r, err := proxy.NewResourceRender(ctx, kube, gwInfra)
	require.NoError(t, err)
	require.NoError(t, kube.createOrUpdateDeployment(ctx, r))

	// Second reconcile over the now-existing, EG-owned Deployment must succeed.
	r2, err := proxy.NewResourceRender(ctx, kube, gwInfra)
	require.NoError(t, err)
	require.NoError(t, kube.createOrUpdateDeployment(ctx, r2))
}

// TestCreateOrUpdateDaemonSet_ChecksOwnershipOnceOnUpdate verifies that an
// existing DaemonSet does not perform a second live ownership read while
// applying after the pre-update ownership check has succeeded.
func TestCreateOrUpdateDaemonSet_ChecksOwnershipOnceOnUpdate(t *testing.T) {
	ctx := context.Background()

	ds, gwInfra, gwCfg, err := setupCreateOrUpdateProxyDaemonSet(t, true)
	require.NoError(t, err)
	require.NotNil(t, ds)

	cachedCli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(ds.DeepCopy()).
		WithInterceptorFuncs(interceptorFunc).
		Build()

	apiReaderGets := 0
	apiReader := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(ds.DeepCopy()).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*appsv1.DaemonSet); ok {
					apiReaderGets++
				}
				return c.Get(ctx, key, obj, opts...)
			},
		}).
		Build()

	errorNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
	kube := NewInfra(cachedCli, gwCfg, errorNotifier)
	kube.apiReader = apiReader
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	r, err := proxy.NewResourceRender(ctx, kube, gwInfra)
	require.NoError(t, err)
	require.NoError(t, kube.createOrUpdateDaemonSet(ctx, r))
	assert.Equal(t, 1, apiReaderGets, "DaemonSet updates must perform one live ownership read")
}

// TestCheckOwnership_UsesAPIReaderWhenCacheMisses covers the production cache
// behavior called out in the #9132 review: DaemonSets (and HPA/PDB) are cached
// behind the envoy managed-label selector, so an unmanaged same-name DaemonSet
// is absent from the cache. The cached Get returns NotFound, but the conflict
// check must still see the resource via the uncached API reader and surface the
// ownership error rather than proceeding to adopt it.
func TestCheckOwnership_UsesAPIReaderWhenCacheMisses(t *testing.T) {
	ctx := context.Background()

	unmanaged := &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{Kind: "DaemonSet", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1"},
	}

	// Cached client: simulates the label-filtered cache missing the unmanaged
	// DaemonSet by returning NotFound for its Get.
	cachedCli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*appsv1.DaemonSet); ok {
					return apierrors.NewNotFound(appsv1.Resource("daemonsets"), key.Name)
				}
				return c.Get(ctx, key, obj, opts...)
			},
		}).
		Build()
	// API reader: sees the unmanaged resource live.
	apiReader := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(unmanaged).
		Build()

	kube := newGatewayNamespaceInfra(t, cachedCli)
	kube.apiReader = apiReader

	desired := &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{Kind: "DaemonSet", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1", Labels: owningLabels("ns1", "gateway-1")},
	}

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway",
		"ownership check must read through the cache miss via the API reader")
}

// TestCheckOwnership_UsesCachedClientForUnfilteredKind verifies that configuring
// an API reader does not add live API calls for resource kinds whose caches are
// not label-filtered.
func TestCheckOwnership_UsesCachedClientForUnfilteredKind(t *testing.T) {
	ctx := context.Background()

	unmanaged := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1"},
	}
	cachedCli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(unmanaged).
		Build()

	apiReaderCalled := false
	apiReader := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithInterceptorFuncs(interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				apiReaderCalled = true
				return c.Get(ctx, key, obj, opts...)
			},
		}).
		Build()

	kube := newGatewayNamespaceInfra(t, cachedCli)
	kube.apiReader = apiReader

	desired := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1", Labels: owningLabels("ns1", "gateway-1")},
	}

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
	assert.False(t, apiReaderCalled, "unfiltered resource kinds must use the cached client")
}

// TestCheckOwnership_FallsBackToCachedClientWhenNoAPIReader confirms the
// ownership check still works against the cached client when no API reader is
// configured (the unit-test default), preserving the pre-existing behavior.
func TestCheckOwnership_FallsBackToCachedClientWhenNoAPIReader(t *testing.T) {
	ctx := context.Background()
	existing := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1"},
	}
	cachedCli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(existing).
		Build()
	kube := newGatewayNamespaceInfra(t, cachedCli)
	require.Nil(t, kube.apiReader, "no API reader configured by default in tests")

	desired := &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"},
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: "gateway-1", Labels: owningLabels("ns1", "gateway-1")},
	}

	err := kube.checkOwnership(ctx, desired)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists and is not owned by this Gateway")
}

func TestFailedApplyKeepsOldResources(t *testing.T) {
	ctx := context.Background()
	failApply := false
	cli := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithInterceptorFuncs(interceptor.Funcs{
			Patch: func(ctx context.Context, clnt client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				if failApply {
					return errors.New("failed calling webhook")
				}
				return interceptorFunc.Patch(ctx, clnt, obj, patch, opts...)
			},
		}).
		Build()
	kube := newTestInfraWithClient(t, cli)
	require.NoError(t, setupOwnerReferenceResources(ctx, kube.Client))

	infra := standardDeploymentInfra()
	provider := apihelpers.DefaultEnvoyProxyKubeProvider()
	infra.GetProxyInfra().Config = &egv1a1.EnvoyProxy{Spec: egv1a1.EnvoyProxySpec{
		Provider: &egv1a1.EnvoyProxyProvider{Type: egv1a1.EnvoyProxyProviderTypeKubernetes, Kubernetes: provider},
	}}
	setName := func(name string) {
		provider.EnvoyDeployment.Name = &name
		provider.EnvoyService.Name = &name
		provider.EnvoyHpa = &egv1a1.KubernetesHorizontalPodAutoscalerSpec{Name: &name, MaxReplicas: new(int32(2))}
		provider.EnvoyPDB = &egv1a1.KubernetesPodDisruptionBudgetSpec{Name: &name, MinAvailable: new(intstr.FromInt32(1))}
	}
	setName("old")
	require.NoError(t, kube.CreateOrUpdateProxyInfra(ctx, infra))

	failApply = true
	setName("new")
	r, err := proxy.NewResourceRender(ctx, kube, infra)
	require.NoError(t, err)
	require.Error(t, kube.createOrUpdateDeployment(ctx, r))
	require.Error(t, kube.createOrUpdateService(ctx, r))
	require.Error(t, kube.createOrUpdateHPA(ctx, r))
	require.Error(t, kube.createOrUpdatePodDisruptionBudget(ctx, r))

	old := client.ObjectKey{Namespace: r.Namespace(), Name: "old"}
	require.NoError(t, cli.Get(ctx, old, &appsv1.Deployment{}))
	require.NoError(t, cli.Get(ctx, old, &corev1.Service{}))
	require.NoError(t, cli.Get(ctx, old, &autoscalingv2.HorizontalPodAutoscaler{}))
	require.NoError(t, cli.Get(ctx, old, &policyv1.PodDisruptionBudget{}))
}
