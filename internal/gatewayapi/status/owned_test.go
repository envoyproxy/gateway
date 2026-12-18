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
