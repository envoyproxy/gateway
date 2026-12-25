// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"sync"

	"github.com/telepresenceio/watchable"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/metrics"
)

const resourceStatusConditionName = "resource_status_condition"

var (
	resourceStatusCondition = metrics.NewGauge(
		resourceStatusConditionName,
		"Status condition of a resource as computed by this Envoy Gateway instance. 1 if the condition is True, 0 if False or Unknown.",
	)

	statusKindLabel                = metrics.NewLabel("kind")
	statusNamespaceLabel           = metrics.NewLabel("namespace")
	statusNameLabel                = metrics.NewLabel("name")
	statusAncestorKindLabel        = metrics.NewLabel("ancestor_kind")
	statusAncestorNamespaceLabel   = metrics.NewLabel("ancestor_namespace")
	statusAncestorNameLabel        = metrics.NewLabel("ancestor_name")
	statusAncestorSectionNameLabel = metrics.NewLabel("ancestor_section_name")
	statusTypeLabel                = metrics.NewLabel("type")
	statusReasonLabel              = metrics.NewLabel("reason")
)

// conditionLabels identifies one condition of a resource. The ancestor fields
// are empty for a resource whose conditions are not reported per ancestor.
type conditionLabels struct {
	ancestorKind        string
	ancestorNamespace   string
	ancestorName        string
	ancestorSectionName string
	conditionType       string
	reason              string
}

// reportedStatus is the set of status types reported by the metric.
type reportedStatus interface {
	*gwapiv1.PolicyStatus | *egv1a1.EnvoyProxyStatus | *egv1a1.BackendStatus
}

// seriesFromStatus returns the series of a status. The namespace is the one of
// the resource, used for ancestors that do not set their own.
func seriesFromStatus[V reportedStatus](namespace string, status V) map[conditionLabels]float64 {
	series := map[conditionLabels]float64{}
	if status == nil {
		return series
	}
	switch s := any(status).(type) {
	case *gwapiv1.PolicyStatus:
		for i := range s.Ancestors {
			addAncestorConditions(series, namespace, &s.Ancestors[i].AncestorRef, s.Ancestors[i].Conditions)
		}
	case *egv1a1.EnvoyProxyStatus:
		for i := range s.Ancestors {
			addAncestorConditions(series, namespace, &s.Ancestors[i].AncestorRef, s.Ancestors[i].Conditions)
		}
	case *egv1a1.BackendStatus:
		addConditions(series, &conditionLabels{}, s.Conditions)
	}
	return series
}

func addAncestorConditions(series map[conditionLabels]float64, namespace string, ref *gwapiv1.ParentReference, conditions []metav1.Condition) {
	labels := conditionLabels{
		ancestorKind: resource.KindGateway,
		ancestorName: string(ref.Name),
	}
	if ref.Kind != nil {
		labels.ancestorKind = string(*ref.Kind)
	}
	switch {
	case ref.Namespace != nil:
		labels.ancestorNamespace = string(*ref.Namespace)
	case labels.ancestorKind != resource.KindGatewayClass:
		// A namespaced ancestor without a namespace is in the namespace of the resource.
		labels.ancestorNamespace = namespace
	}
	if ref.SectionName != nil {
		labels.ancestorSectionName = string(*ref.SectionName)
	}
	addConditions(series, &labels, conditions)
}

// addConditions adds one series per condition, all sharing the given ancestor labels.
func addConditions(series map[conditionLabels]float64, ancestor *conditionLabels, conditions []metav1.Condition) {
	for i := range conditions {
		labels := *ancestor
		labels.conditionType = conditions[i].Type
		labels.reason = conditions[i].Reason
		if labels.reason == "" {
			labels.reason = "Unknown"
		}
		value := 0.0
		if conditions[i].Status == metav1.ConditionTrue {
			value = 1
		}
		series[labels] = value
	}
}

type statusObject struct {
	kind string
	types.NamespacedName
}

// statusRecorder keeps the series of each resource in step with its latest status.
type statusRecorder struct {
	gauge *metrics.Gauge

	mu sync.Mutex
	// recorded holds the series last recorded for each resource, so that the ones
	// a new status no longer has can be deleted.
	recorded map[statusObject]map[conditionLabels]float64
	closed   bool
}

func newStatusRecorder(gauge *metrics.Gauge) *statusRecorder {
	return &statusRecorder{
		gauge:    gauge,
		recorded: map[statusObject]map[conditionLabels]float64{},
	}
}

// set replaces the series of a resource. An empty series removes the resource.
func (s *statusRecorder) set(kind string, nn types.NamespacedName, series map[conditionLabels]float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return
	}
	obj := statusObject{kind: kind, NamespacedName: nn}
	for labels := range s.recorded[obj] {
		if _, ok := series[labels]; !ok {
			s.gauge.Delete(obj.labelValues(&labels)...)
		}
	}
	for labels, value := range series {
		s.gauge.With(obj.labelValues(&labels)...).Record(value)
	}

	if len(series) == 0 {
		delete(s.recorded, obj)
		return
	}
	s.recorded[obj] = series
}

func (s *statusRecorder) remove(kind string, nn types.NamespacedName) {
	s.set(kind, nn, nil)
}

// close deletes every series of the recorder and stops it recording. The gauge
// outlives the runner, which is restarted when the configuration is reloaded,
// and the recorder of the next runner cannot delete series it did not record.
func (s *statusRecorder) close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for obj, series := range s.recorded {
		for labels := range series {
			s.gauge.Delete(obj.labelValues(&labels)...)
		}
	}
	s.recorded = nil
	s.closed = true
}

func (obj statusObject) labelValues(labels *conditionLabels) []metrics.LabelValue {
	return []metrics.LabelValue{
		statusKindLabel.Value(obj.kind),
		statusNamespaceLabel.Value(obj.Namespace),
		statusNameLabel.Value(obj.Name),
		statusAncestorKindLabel.Value(labels.ancestorKind),
		statusAncestorNamespaceLabel.Value(labels.ancestorNamespace),
		statusAncestorNameLabel.Value(labels.ancestorName),
		statusAncestorSectionNameLabel.Value(labels.ancestorSectionName),
		statusTypeLabel.Value(labels.conditionType),
		statusReasonLabel.Value(labels.reason),
	}
}

// startStatusMetrics records the status conditions of Envoy Gateway resources
// as they are published. It does not need leadership: every instance computes
// statuses, only the leader writes them.
func (r *Runner) startStatusMetrics(ctx context.Context) {
	rec := newStatusRecorder(resourceStatusCondition)
	statuses := r.ProviderResources

	// Subscribe here rather than in the goroutines, as in Start.
	r.recordStatusMetrics(rec, resource.KindClientTrafficPolicy, message.ClientTrafficPolicyStatusMessageName,
		statuses.ClientTrafficPolicyStatuses.Subscribe(ctx))
	r.recordStatusMetrics(rec, resource.KindBackendTrafficPolicy, message.BackendTrafficPolicyStatusMessageName,
		statuses.BackendTrafficPolicyStatuses.Subscribe(ctx))
	r.recordStatusMetrics(rec, resource.KindSecurityPolicy, message.SecurityPolicyStatusMessageName,
		statuses.SecurityPolicyStatuses.Subscribe(ctx))
	r.recordStatusMetrics(rec, resource.KindEnvoyExtensionPolicy, message.EnvoyExtensionPolicyStatusMessageName,
		statuses.EnvoyExtensionPolicyStatuses.Subscribe(ctx))
	r.recordStatusMetrics(rec, resource.KindEnvoyPatchPolicy, message.EnvoyPatchPolicyStatusMessageName,
		statuses.EnvoyPatchPolicyStatuses.Subscribe(ctx))
	r.recordStatusMetrics(rec, resource.KindEnvoyProxy, message.EnvoyProxyStatusMessageName,
		statuses.EnvoyProxyStatuses.Subscribe(ctx))
	r.recordStatusMetrics(rec, resource.KindBackend, message.BackendStatusMessageName,
		statuses.BackendStatuses.Subscribe(ctx))

	r.done.Go(func() {
		<-ctx.Done()
		rec.close()
	})
}

func (r *Runner) recordStatusMetrics[V reportedStatus](
	rec *statusRecorder,
	kind string,
	msg message.MessageName,
	sub <-chan watchable.Snapshot[types.NamespacedName, V],
) {
	r.done.Go(func() {
		message.HandleSubscription(r.Logger, message.Metadata{Runner: r.Name(), Message: msg}, sub,
			func(update message.Update[types.NamespacedName, V], _ chan error) {
				if update.Delete {
					rec.remove(kind, update.Key)
					return
				}
				rec.set(kind, update.Key, seriesFromStatus(update.Key.Namespace, update.Value))
			},
		)
	})
}
