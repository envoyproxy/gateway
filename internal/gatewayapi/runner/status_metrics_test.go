// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/message"
	egmetrics "github.com/envoyproxy/gateway/internal/metrics"
)

func condition(condType string, status metav1.ConditionStatus, reason string) metav1.Condition {
	return metav1.Condition{Type: condType, Status: status, Reason: reason}
}

func gatewayRef(namespace, name, section string) gwapiv1.ParentReference {
	ref := gwapiv1.ParentReference{
		Kind: new(gwapiv1.Kind(resource.KindGateway)),
		Name: gwapiv1.ObjectName(name),
	}
	if namespace != "" {
		ref.Namespace = new(gwapiv1.Namespace(namespace))
	}
	if section != "" {
		ref.SectionName = new(gwapiv1.SectionName(section))
	}
	return ref
}

var acceptedCondition = condition("Accepted", metav1.ConditionTrue, "Accepted")

func TestSeriesFromStatus(t *testing.T) {
	tests := []struct {
		name string
		got  map[conditionLabels]float64
		want map[conditionLabels]float64
	}{
		{
			name: "nil status",
			got:  seriesFromStatus[*gwapiv1.PolicyStatus]("default", nil),
			want: map[conditionLabels]float64{},
		},
		{
			name: "one series per ancestor and condition",
			got: seriesFromStatus("default", &gwapiv1.PolicyStatus{Ancestors: []gwapiv1.PolicyAncestorStatus{
				{
					AncestorRef: gatewayRef("infra", "eg", "http"),
					Conditions: []metav1.Condition{
						condition("Accepted", metav1.ConditionFalse, "Invalid"),
						condition("Overridden", metav1.ConditionTrue, "Overridden"),
					},
				},
				{
					AncestorRef: gatewayRef("infra", "eg-2", ""),
					Conditions:  []metav1.Condition{acceptedCondition},
				},
			}}),
			want: map[conditionLabels]float64{
				{"Gateway", "infra", "eg", "http", "Accepted", "Invalid"}:      0,
				{"Gateway", "infra", "eg", "http", "Overridden", "Overridden"}: 1,
				{"Gateway", "infra", "eg-2", "", "Accepted", "Accepted"}:       1,
			},
		},
		{
			name: "unknown status is zero and an empty reason is Unknown",
			got: seriesFromStatus("default", &gwapiv1.PolicyStatus{Ancestors: []gwapiv1.PolicyAncestorStatus{{
				AncestorRef: gatewayRef("infra", "eg", ""),
				Conditions:  []metav1.Condition{condition("Accepted", metav1.ConditionUnknown, "")},
			}}}),
			want: map[conditionLabels]float64{
				{"Gateway", "infra", "eg", "", "Accepted", "Unknown"}: 0,
			},
		},
		{
			name: "ancestor kind defaults to Gateway",
			got: seriesFromStatus("default", &gwapiv1.PolicyStatus{Ancestors: []gwapiv1.PolicyAncestorStatus{{
				AncestorRef: gwapiv1.ParentReference{Name: "eg"},
				Conditions:  []metav1.Condition{acceptedCondition},
			}}}),
			want: map[conditionLabels]float64{
				{"Gateway", "default", "eg", "", "Accepted", "Accepted"}: 1,
			},
		},
		{
			name: "ancestor namespace defaults to the policy namespace, except for a GatewayClass",
			got: seriesFromStatus("default", &gwapiv1.PolicyStatus{Ancestors: []gwapiv1.PolicyAncestorStatus{
				{
					AncestorRef: gatewayRef("", "eg", ""),
					Conditions:  []metav1.Condition{acceptedCondition},
				},
				{
					AncestorRef: gwapiv1.ParentReference{
						Kind: new(gwapiv1.Kind(resource.KindGatewayClass)),
						Name: "eg-class",
					},
					Conditions: []metav1.Condition{acceptedCondition},
				},
			}}),
			want: map[conditionLabels]float64{
				{"Gateway", "default", "eg", "", "Accepted", "Accepted"}:     1,
				{"GatewayClass", "", "eg-class", "", "Accepted", "Accepted"}: 1,
			},
		},
		{
			name: "EnvoyProxy ancestors",
			got: seriesFromStatus("default", &egv1a1.EnvoyProxyStatus{Ancestors: []egv1a1.EnvoyProxyAncestorStatus{{
				AncestorRef: gatewayRef("", "eg", ""),
				Conditions:  []metav1.Condition{acceptedCondition},
			}}}),
			want: map[conditionLabels]float64{
				{"Gateway", "default", "eg", "", "Accepted", "Accepted"}: 1,
			},
		},
		{
			name: "Backend has no ancestor",
			got: seriesFromStatus("default", &egv1a1.BackendStatus{
				Conditions: []metav1.Condition{condition("Accepted", metav1.ConditionFalse, "Invalid")},
			}),
			want: map[conditionLabels]float64{
				{"", "", "", "", "Accepted", "Invalid"}: 0,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.got)
		})
	}
}

// setupStatusMetricsReader points resourceStatusCondition at a meter provider the test can read.
func setupStatusMetricsReader(t *testing.T) *sdkmetric.ManualReader {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	previousProvider := otel.GetMeterProvider()
	previousGauge := resourceStatusCondition

	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	resourceStatusCondition = egmetrics.NewGauge(resourceStatusConditionName, "test")

	t.Cleanup(func() {
		resourceStatusCondition = previousGauge
		otel.SetMeterProvider(previousProvider)
	})

	return reader
}

// collectStatusSeries renders every exported series as
// "<kind> <namespace>/<name> <ancestor kind> <ancestor namespace>/<ancestor name>/<section> <type>=<reason> <value>".
func collectStatusSeries(t *testing.T, reader *sdkmetric.ManualReader) []string {
	t.Helper()

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	series := []string{}
	for _, scopeMetric := range rm.ScopeMetrics {
		for _, m := range scopeMetric.Metrics {
			if m.Name != "resource_status_condition" {
				continue
			}
			gauge, ok := m.Data.(metricdata.Gauge[float64])
			require.True(t, ok)
			for _, point := range gauge.DataPoints {
				label := func(key string) string {
					v, _ := point.Attributes.Value(attribute.Key(key))
					return v.AsString()
				}
				series = append(series, fmt.Sprintf("%s %s/%s %s %s/%s/%s %s=%s %v",
					label("kind"), label("namespace"), label("name"),
					label("ancestor_kind"), label("ancestor_namespace"), label("ancestor_name"), label("ancestor_section_name"),
					label("type"), label("reason"), point.Value))
			}
		}
	}
	return series
}

func TestStatusRecorder(t *testing.T) {
	var (
		policy   = types.NamespacedName{Namespace: "default", Name: "policy"}
		accepted = conditionLabels{"Gateway", "default", "eg", "", "Accepted", "Accepted"}
		invalid  = conditionLabels{"Gateway", "default", "eg", "", "Accepted", "Invalid"}
		second   = conditionLabels{"Gateway", "default", "eg-2", "", "Accepted", "Accepted"}
	)

	t.Run("a changed reason replaces the series", func(t *testing.T) {
		reader := setupStatusMetricsReader(t)
		rec := newStatusRecorder(resourceStatusCondition)

		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{accepted: 1})
		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{invalid: 0})

		assert.Equal(t, []string{
			"SecurityPolicy default/policy Gateway default/eg/ Accepted=Invalid 0",
		}, collectStatusSeries(t, reader))
	})

	t.Run("a removed ancestor loses its series", func(t *testing.T) {
		reader := setupStatusMetricsReader(t)
		rec := newStatusRecorder(resourceStatusCondition)

		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{accepted: 1, second: 1})
		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{second: 1})

		assert.Equal(t, []string{
			"SecurityPolicy default/policy Gateway default/eg-2/ Accepted=Accepted 1",
		}, collectStatusSeries(t, reader))
	})

	t.Run("remove and an empty set both clear an object", func(t *testing.T) {
		reader := setupStatusMetricsReader(t)
		rec := newStatusRecorder(resourceStatusCondition)

		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{accepted: 1})
		rec.remove(resource.KindSecurityPolicy, policy)
		assert.Empty(t, collectStatusSeries(t, reader))

		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{accepted: 1})
		rec.set(resource.KindSecurityPolicy, policy, nil)
		assert.Empty(t, collectStatusSeries(t, reader))
	})

	t.Run("a closed recorder drops its series and records no more", func(t *testing.T) {
		reader := setupStatusMetricsReader(t)
		rec := newStatusRecorder(resourceStatusCondition)

		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{accepted: 1})
		rec.set(resource.KindClientTrafficPolicy, policy, map[conditionLabels]float64{accepted: 1})
		rec.close()
		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{accepted: 1})

		assert.Empty(t, collectStatusSeries(t, reader))
	})

	t.Run("objects of different kinds with the same name are independent", func(t *testing.T) {
		reader := setupStatusMetricsReader(t)
		rec := newStatusRecorder(resourceStatusCondition)

		rec.set(resource.KindSecurityPolicy, policy, map[conditionLabels]float64{accepted: 1})
		rec.set(resource.KindClientTrafficPolicy, policy, map[conditionLabels]float64{accepted: 1})
		rec.remove(resource.KindSecurityPolicy, policy)

		assert.Equal(t, []string{
			"ClientTrafficPolicy default/policy Gateway default/eg/ Accepted=Accepted 1",
		}, collectStatusSeries(t, reader))
	})
}

func TestStartStatusMetrics(t *testing.T) {
	reader := setupStatusMetricsReader(t)

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{
		Server:            *cfg,
		ProviderResources: new(message.ProviderResources),
	})

	ctx, cancel := context.WithCancel(context.Background())
	r.startStatusMetrics(ctx)
	t.Cleanup(func() {
		cancel()
		require.NoError(t, r.Close())
	})

	eventually := func(want ...string) {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.ElementsMatch(c, want, collectStatusSeries(t, reader))
		}, 5*time.Second, 20*time.Millisecond)
	}

	var (
		policy       = types.NamespacedName{Namespace: "default", Name: "policy"}
		proxy        = types.NamespacedName{Namespace: "default", Name: "proxy"}
		backend      = types.NamespacedName{Namespace: "default", Name: "backend"}
		acceptedByEG = []gwapiv1.PolicyAncestorStatus{{
			AncestorRef: gatewayRef("default", "eg", ""),
			Conditions:  []metav1.Condition{acceptedCondition},
		}}
	)

	// A stored status is recorded, and a deleted one is removed.
	r.ProviderResources.SecurityPolicyStatuses.Store(policy, &gwapiv1.PolicyStatus{Ancestors: acceptedByEG})
	eventually("SecurityPolicy default/policy Gateway default/eg/ Accepted=Accepted 1")
	r.ProviderResources.SecurityPolicyStatuses.Delete(policy)
	eventually()

	// An EnvoyProxy that lost its ancestors is stored with an empty status rather than deleted.
	r.ProviderResources.EnvoyProxyStatuses.Store(proxy, &egv1a1.EnvoyProxyStatus{
		Ancestors: []egv1a1.EnvoyProxyAncestorStatus{{
			AncestorRef: gatewayRef("default", "eg", ""),
			Conditions:  []metav1.Condition{acceptedCondition},
		}},
	})
	eventually("EnvoyProxy default/proxy Gateway default/eg/ Accepted=Accepted 1")
	r.ProviderResources.EnvoyProxyStatuses.Store(proxy, &egv1a1.EnvoyProxyStatus{Ancestors: []egv1a1.EnvoyProxyAncestorStatus{}})
	eventually()

	// The remaining kinds are recorded under their own kind.
	r.ProviderResources.ClientTrafficPolicyStatuses.Store(policy, &gwapiv1.PolicyStatus{Ancestors: acceptedByEG})
	r.ProviderResources.BackendTrafficPolicyStatuses.Store(policy, &gwapiv1.PolicyStatus{Ancestors: acceptedByEG})
	r.ProviderResources.EnvoyExtensionPolicyStatuses.Store(policy, &gwapiv1.PolicyStatus{Ancestors: acceptedByEG})
	r.ProviderResources.EnvoyPatchPolicyStatuses.Store(policy, &gwapiv1.PolicyStatus{Ancestors: acceptedByEG})
	r.ProviderResources.BackendStatuses.Store(backend, &egv1a1.BackendStatus{
		Conditions: []metav1.Condition{acceptedCondition},
	})
	eventually(
		"ClientTrafficPolicy default/policy Gateway default/eg/ Accepted=Accepted 1",
		"BackendTrafficPolicy default/policy Gateway default/eg/ Accepted=Accepted 1",
		"EnvoyExtensionPolicy default/policy Gateway default/eg/ Accepted=Accepted 1",
		"EnvoyPatchPolicy default/policy Gateway default/eg/ Accepted=Accepted 1",
		"Backend default/backend  // Accepted=Accepted 1",
	)

	// A runner that stops takes its series with it: the runner that replaces it
	// after a configuration reload could not delete them.
	cancel()
	require.NoError(t, r.Close())
	assert.Empty(t, collectStatusSeries(t, reader))
}
