// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package status

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestMergeGatewayStatus(t *testing.T) {
	const foreign = "example.com/Audited"
	oldTime := metav1.NewTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	newTime := metav1.NewTime(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	cond := func(condType string, status metav1.ConditionStatus, generation int64, ltt metav1.Time) metav1.Condition {
		return metav1.Condition{
			Type:               condType,
			Status:             status,
			Reason:             "Reason",
			ObservedGeneration: generation,
			LastTransitionTime: ltt,
		}
	}
	accepted := string(gwapiv1.GatewayConditionAccepted)
	programmed := string(gwapiv1.GatewayConditionProgrammed)
	listenerAccepted := string(gwapiv1.ListenerConditionAccepted)
	listenerResolvedRefs := string(gwapiv1.ListenerConditionResolvedRefs)

	tests := []struct {
		name string
		old  gwapiv1.GatewayStatus
		new  gwapiv1.GatewayStatus
		want gwapiv1.GatewayStatus
	}{
		{
			name: "foreign Gateway conditions are kept as is and in place",
			old: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionFalse, 1, oldTime),
					cond(foreign, metav1.ConditionTrue, 1, oldTime),
					cond(programmed, metav1.ConditionFalse, 1, oldTime),
				},
			},
			new: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(programmed, metav1.ConditionTrue, 2, newTime),
					cond(accepted, metav1.ConditionTrue, 2, newTime),
				},
			},
			want: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 2, newTime),
					cond(foreign, metav1.ConditionTrue, 1, oldTime),
					cond(programmed, metav1.ConditionTrue, 2, newTime),
				},
			},
		},
		{
			name: "owned conditions that are not computed anymore are removed, new ones are appended",
			old: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(string(gwapiv1.GatewayConditionResolvedRefs), metav1.ConditionFalse, 1, oldTime),
					cond(foreign, metav1.ConditionTrue, 1, oldTime),
				},
			},
			new: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 2, newTime),
				},
			},
			want: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(foreign, metav1.ConditionTrue, 1, oldTime),
					cond(accepted, metav1.ConditionTrue, 2, newTime),
				},
			},
		},
		{
			name: "foreign conditions in the computed status are ignored",
			old: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 1, oldTime),
				},
			},
			new: gwapiv1.GatewayStatus{
				// e.g. computed from a cached object that still has a foreign condition
				// removed by its controller since then.
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 2, newTime),
					cond(foreign, metav1.ConditionTrue, 1, newTime),
				},
			},
			want: gwapiv1.GatewayStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 2, newTime),
				},
			},
		},
		{
			name: "no Gateway conditions results in nil",
			old:  gwapiv1.GatewayStatus{},
			new:  gwapiv1.GatewayStatus{Conditions: []metav1.Condition{}},
			want: gwapiv1.GatewayStatus{},
		},
		{
			name: "listeners are merged by name, other fields come from the computed status",
			old: gwapiv1.GatewayStatus{
				Addresses: []gwapiv1.GatewayStatusAddress{{Value: "10.0.0.1"}},
				Listeners: []gwapiv1.ListenerStatus{
					{
						Name:           "removed",
						AttachedRoutes: 1,
						Conditions: []metav1.Condition{
							cond(foreign, metav1.ConditionTrue, 1, oldTime),
						},
					},
					{
						Name:           "http",
						AttachedRoutes: 1,
						Conditions: []metav1.Condition{
							cond(foreign, metav1.ConditionTrue, 1, oldTime),
							cond(listenerAccepted, metav1.ConditionFalse, 1, oldTime),
							cond(listenerResolvedRefs, metav1.ConditionFalse, 1, oldTime),
						},
					},
				},
			},
			new: gwapiv1.GatewayStatus{
				Addresses: []gwapiv1.GatewayStatusAddress{{Value: "10.0.0.2"}},
				Listeners: []gwapiv1.ListenerStatus{
					{
						Name:           "https",
						AttachedRoutes: 3,
						Conditions:     []metav1.Condition{},
					},
					{
						Name:           "http",
						AttachedRoutes: 2,
						Conditions: []metav1.Condition{
							cond(listenerAccepted, metav1.ConditionTrue, 2, newTime),
						},
					},
				},
			},
			want: gwapiv1.GatewayStatus{
				Addresses: []gwapiv1.GatewayStatusAddress{{Value: "10.0.0.2"}},
				Listeners: []gwapiv1.ListenerStatus{
					{
						Name:           "https",
						AttachedRoutes: 3,
						Conditions:     []metav1.Condition{},
					},
					{
						Name:           "http",
						AttachedRoutes: 2,
						Conditions: []metav1.Condition{
							cond(foreign, metav1.ConditionTrue, 1, oldTime),
							cond(listenerAccepted, metav1.ConditionTrue, 2, newTime),
						},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := tt.old.DeepCopy()
			newStatus := tt.new.DeepCopy()
			require.Equal(t, tt.want, MergeGatewayStatus(old, newStatus))
			require.Equal(t, tt.old, *old, "old status must not be modified")
			require.Equal(t, tt.new, *newStatus, "new status must not be modified")
		})
	}
}

func TestMergeGatewayClassStatus(t *testing.T) {
	const foreign = "example.com/Audited"
	accepted := string(gwapiv1.GatewayClassConditionStatusAccepted)
	supportedVersion := string(gwapiv1.GatewayClassConditionStatusSupportedVersion)
	cond := func(condType string, status metav1.ConditionStatus, generation int64) metav1.Condition {
		return metav1.Condition{Type: condType, Status: status, Reason: "Reason", ObservedGeneration: generation}
	}

	tests := []struct {
		name string
		old  gwapiv1.GatewayClassStatus
		new  gwapiv1.GatewayClassStatus
		want gwapiv1.GatewayClassStatus
	}{
		{
			name: "foreign conditions are kept as is and in place, other fields come from the computed status",
			old: gwapiv1.GatewayClassStatus{
				Conditions: []metav1.Condition{
					// The default condition set by the CRD.
					cond(accepted, metav1.ConditionUnknown, 0),
					cond(foreign, metav1.ConditionTrue, 1),
				},
				SupportedFeatures: []gwapiv1.SupportedFeature{{Name: "Old"}},
			},
			new: gwapiv1.GatewayClassStatus{
				Conditions: []metav1.Condition{
					cond(supportedVersion, metav1.ConditionTrue, 1),
					cond(accepted, metav1.ConditionTrue, 1),
				},
				SupportedFeatures: []gwapiv1.SupportedFeature{{Name: "New"}},
			},
			want: gwapiv1.GatewayClassStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 1),
					cond(foreign, metav1.ConditionTrue, 1),
					cond(supportedVersion, metav1.ConditionTrue, 1),
				},
				SupportedFeatures: []gwapiv1.SupportedFeature{{Name: "New"}},
			},
		},
		{
			name: "foreign conditions in the computed status are ignored",
			old:  gwapiv1.GatewayClassStatus{},
			new: gwapiv1.GatewayClassStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 1),
					cond(foreign, metav1.ConditionTrue, 1),
				},
			},
			want: gwapiv1.GatewayClassStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 1),
				},
			},
		},
		{
			name: "no conditions results in nil",
			old:  gwapiv1.GatewayClassStatus{},
			new:  gwapiv1.GatewayClassStatus{Conditions: []metav1.Condition{}},
			want: gwapiv1.GatewayClassStatus{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := tt.old.DeepCopy()
			newStatus := tt.new.DeepCopy()
			require.Equal(t, tt.want, MergeGatewayClassStatus(old, newStatus))
			require.Equal(t, tt.old, *old, "old status must not be modified")
			require.Equal(t, tt.new, *newStatus, "new status must not be modified")
		})
	}
}

func TestMergeListenerSetStatus(t *testing.T) {
	const foreign = "example.com/Audited"
	accepted := string(gwapiv1.ListenerSetConditionAccepted)
	programmed := string(gwapiv1.ListenerSetConditionProgrammed)
	listenerAccepted := string(gwapiv1.ListenerEntryConditionAccepted)
	listenerResolvedRefs := string(gwapiv1.ListenerEntryConditionResolvedRefs)
	listenerOverlappingTLSConfig := string(gwapiv1.ListenerConditionOverlappingTLSConfig)
	cond := func(condType string, status metav1.ConditionStatus, generation int64) metav1.Condition {
		return metav1.Condition{Type: condType, Status: status, Reason: "Reason", ObservedGeneration: generation}
	}

	tests := []struct {
		name string
		old  gwapiv1.ListenerSetStatus
		new  gwapiv1.ListenerSetStatus
		want gwapiv1.ListenerSetStatus
	}{
		{
			name: "foreign ListenerSet conditions are kept as is and in place",
			old: gwapiv1.ListenerSetStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionFalse, 1),
					cond(foreign, metav1.ConditionTrue, 1),
					cond(programmed, metav1.ConditionFalse, 1),
				},
			},
			new: gwapiv1.ListenerSetStatus{
				Conditions: []metav1.Condition{
					cond(programmed, metav1.ConditionTrue, 2),
					cond(accepted, metav1.ConditionTrue, 2),
					// e.g. computed from a cached object.
					cond(foreign, metav1.ConditionFalse, 2),
				},
			},
			want: gwapiv1.ListenerSetStatus{
				Conditions: []metav1.Condition{
					cond(accepted, metav1.ConditionTrue, 2),
					cond(foreign, metav1.ConditionTrue, 1),
					cond(programmed, metav1.ConditionTrue, 2),
				},
			},
		},
		{
			name: "no ListenerSet conditions results in nil",
			old:  gwapiv1.ListenerSetStatus{},
			new:  gwapiv1.ListenerSetStatus{Conditions: []metav1.Condition{}},
			want: gwapiv1.ListenerSetStatus{},
		},
		{
			name: "listeners are merged by name, other fields come from the computed status",
			old: gwapiv1.ListenerSetStatus{
				Listeners: []gwapiv1.ListenerEntryStatus{
					{
						Name:           "removed",
						AttachedRoutes: 1,
						Conditions:     []metav1.Condition{cond(foreign, metav1.ConditionTrue, 1)},
					},
					{
						Name:           "http",
						AttachedRoutes: 1,
						Conditions: []metav1.Condition{
							cond(foreign, metav1.ConditionTrue, 1),
							cond(listenerAccepted, metav1.ConditionFalse, 1),
							cond(listenerResolvedRefs, metav1.ConditionFalse, 1),
						},
					},
				},
			},
			new: gwapiv1.ListenerSetStatus{
				Listeners: []gwapiv1.ListenerEntryStatus{
					{
						Name:           "https",
						AttachedRoutes: 3,
						Conditions:     []metav1.Condition{},
					},
					{
						Name:           "http",
						AttachedRoutes: 2,
						Conditions: []metav1.Condition{
							cond(listenerAccepted, metav1.ConditionTrue, 2),
							cond(listenerOverlappingTLSConfig, metav1.ConditionFalse, 2),
						},
					},
				},
			},
			want: gwapiv1.ListenerSetStatus{
				Listeners: []gwapiv1.ListenerEntryStatus{
					{
						Name:           "https",
						AttachedRoutes: 3,
						Conditions:     []metav1.Condition{},
					},
					{
						Name:           "http",
						AttachedRoutes: 2,
						Conditions: []metav1.Condition{
							cond(foreign, metav1.ConditionTrue, 1),
							cond(listenerAccepted, metav1.ConditionTrue, 2),
							cond(listenerOverlappingTLSConfig, metav1.ConditionFalse, 2),
						},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := tt.old.DeepCopy()
			newStatus := tt.new.DeepCopy()
			require.Equal(t, tt.want, MergeListenerSetStatus(old, newStatus))
			require.Equal(t, tt.old, *old, "old status must not be modified")
			require.Equal(t, tt.new, *newStatus, "new status must not be modified")
		})
	}
}

func TestMergeRouteParentStatusEntry(t *testing.T) {
	const foreign = "example.com/Audited"
	accepted := string(gwapiv1.RouteConditionAccepted)
	resolvedRefs := string(gwapiv1.RouteConditionResolvedRefs)
	partiallyInvalid := string(gwapiv1.RouteConditionPartiallyInvalid)
	cond := func(condType string, status metav1.ConditionStatus, generation int64) metav1.Condition {
		return metav1.Condition{Type: condType, Status: status, Reason: "Reason", ObservedGeneration: generation}
	}
	entry := func(name gwapiv1.ObjectName, conds ...metav1.Condition) gwapiv1.RouteParentStatus {
		return gwapiv1.RouteParentStatus{
			ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
			ParentRef:      gwapiv1.ParentReference{Name: name},
			Conditions:     conds,
		}
	}

	old := entry("gateway1",
		cond(accepted, metav1.ConditionTrue, 1),
		cond(foreign, metav1.ConditionTrue, 1),
		cond(partiallyInvalid, metav1.ConditionTrue, 1),
		// Envoy Gateway condition types that are not computed anymore are removed.
		cond(string(RouteConditionRouteRulesOverlap), metav1.ConditionTrue, 1),
		cond(string(RouteConditionBackendPriorityIneffective), metav1.ConditionTrue, 1),
		cond(string(RouteConditionWarning), metav1.ConditionTrue, 1),
		cond(string(routeConditionAggregated), metav1.ConditionTrue, 1),
		cond(string(RouteConditionBackendsAvailable), metav1.ConditionFalse, 1),
		cond(resolvedRefs, metav1.ConditionTrue, 1),
	)
	newEntry := entry("gateway1",
		cond(accepted, metav1.ConditionTrue, 2),
		cond(string(RouteConditionBackendsAvailable), metav1.ConditionTrue, 2),
		cond(resolvedRefs, metav1.ConditionFalse, 2),
		// e.g. computed from a cached object.
		cond(foreign, metav1.ConditionFalse, 2),
	)
	want := entry("gateway1",
		cond(accepted, metav1.ConditionTrue, 2),
		cond(foreign, metav1.ConditionTrue, 1),
		cond(string(RouteConditionBackendsAvailable), metav1.ConditionTrue, 2),
		cond(resolvedRefs, metav1.ConditionFalse, 2),
	)

	oldCopy := old.DeepCopy()
	newCopy := newEntry.DeepCopy()
	require.Equal(t, want, MergeRouteParentStatusEntry(oldCopy, newCopy))
	require.Equal(t, old, *oldCopy, "old entry must not be modified")
	require.Equal(t, newEntry, *newCopy, "new entry must not be modified")

	// A newly computed Warning condition is preserved on an existing parent status.
	existing := entry("gateway1", cond(accepted, metav1.ConditionTrue, 1))
	withWarning := entry("gateway1",
		cond(accepted, metav1.ConditionTrue, 2),
		cond(string(RouteConditionWarning), metav1.ConditionTrue, 2),
	)
	require.Equal(t, withWarning, MergeRouteParentStatusEntry(&existing, &withWarning))
}

func TestMergePolicyAncestorStatusEntry(t *testing.T) {
	const foreign = "example.com/Audited"
	accepted := string(gwapiv1.PolicyConditionAccepted)
	overridden := string(egv1a1.PolicyConditionOverridden)
	merged := string(egv1a1.PolicyConditionMerged)
	aggregated := string(egv1a1.PolicyConditionAggregated)
	cond := func(condType string, status metav1.ConditionStatus, generation int64) metav1.Condition {
		return metav1.Condition{Type: condType, Status: status, Reason: "Reason", ObservedGeneration: generation}
	}
	entry := func(name gwapiv1.ObjectName, conds ...metav1.Condition) gwapiv1.PolicyAncestorStatus {
		return gwapiv1.PolicyAncestorStatus{
			ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
			AncestorRef:    gwapiv1.ParentReference{Name: name},
			Conditions:     conds,
		}
	}

	old := entry("gateway1",
		cond(foreign, metav1.ConditionTrue, 1),
		cond(accepted, metav1.ConditionTrue, 1),
		cond(overridden, metav1.ConditionTrue, 1),
		cond(aggregated, metav1.ConditionTrue, 1),
	)
	newEntry := entry("gateway1",
		cond(accepted, metav1.ConditionTrue, 2),
		cond(merged, metav1.ConditionTrue, 2),
		// e.g. computed from a cached object.
		cond(foreign, metav1.ConditionFalse, 2),
	)
	want := entry("gateway1",
		cond(foreign, metav1.ConditionTrue, 1),
		cond(accepted, metav1.ConditionTrue, 2),
		cond(merged, metav1.ConditionTrue, 2),
	)

	oldCopy := old.DeepCopy()
	newCopy := newEntry.DeepCopy()
	require.Equal(t, want, MergePolicyAncestorStatusEntry(oldCopy, newCopy))
	require.Equal(t, old, *oldCopy, "old entry must not be modified")
	require.Equal(t, newEntry, *newCopy, "new entry must not be modified")
}
