// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/telepresenceio/watchable"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/utils"
)

func TestEnvoyEndpointNodeNamesForService(t *testing.T) {
	ns := "envoy-gateway-system"
	svcName := "envoy-svc"

	testCases := []struct {
		name           string
		endpointSlices []discoveryv1.EndpointSlice
		wantNodes      []string
	}{
		{
			name:      "no EndpointSlices returns empty",
			wantNodes: []string{},
		},
		{
			name: "ready endpoint included",
			endpointSlices: []discoveryv1.EndpointSlice{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eps-1",
						Namespace: ns,
						Labels:    map[string]string{discoveryv1.LabelServiceName: svcName},
					},
					Endpoints: []discoveryv1.Endpoint{
						{NodeName: new("node1"), Conditions: discoveryv1.EndpointConditions{Ready: new(true)}},
					},
				},
			},
			wantNodes: []string{"node1"},
		},
		{
			name: "nil Ready treated as ready (k8s backward compat)",
			endpointSlices: []discoveryv1.EndpointSlice{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eps-1",
						Namespace: ns,
						Labels:    map[string]string{discoveryv1.LabelServiceName: svcName},
					},
					Endpoints: []discoveryv1.Endpoint{
						{NodeName: new("node1"), Conditions: discoveryv1.EndpointConditions{Ready: nil}},
					},
				},
			},
			wantNodes: []string{"node1"},
		},
		{
			name: "not-ready endpoint excluded",
			endpointSlices: []discoveryv1.EndpointSlice{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eps-1",
						Namespace: ns,
						Labels:    map[string]string{discoveryv1.LabelServiceName: svcName},
					},
					Endpoints: []discoveryv1.Endpoint{
						{NodeName: new("node1"), Conditions: discoveryv1.EndpointConditions{Ready: new(false)}},
					},
				},
			},
			wantNodes: []string{},
		},
		{
			name: "endpoint with empty NodeName excluded",
			endpointSlices: []discoveryv1.EndpointSlice{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eps-1",
						Namespace: ns,
						Labels:    map[string]string{discoveryv1.LabelServiceName: svcName},
					},
					Endpoints: []discoveryv1.Endpoint{
						{NodeName: new(""), Conditions: discoveryv1.EndpointConditions{Ready: new(true)}},
						{NodeName: nil, Conditions: discoveryv1.EndpointConditions{Ready: new(true)}},
					},
				},
			},
			wantNodes: []string{},
		},
		{
			name: "duplicate nodes across multiple EndpointSlices deduplicated",
			endpointSlices: []discoveryv1.EndpointSlice{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eps-1",
						Namespace: ns,
						Labels:    map[string]string{discoveryv1.LabelServiceName: svcName},
					},
					Endpoints: []discoveryv1.Endpoint{
						{NodeName: new("node1"), Conditions: discoveryv1.EndpointConditions{Ready: new(true)}},
						{NodeName: new("node2"), Conditions: discoveryv1.EndpointConditions{Ready: new(true)}},
					},
				},
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eps-2",
						Namespace: ns,
						Labels:    map[string]string{discoveryv1.LabelServiceName: svcName},
					},
					Endpoints: []discoveryv1.Endpoint{
						{NodeName: new("node1"), Conditions: discoveryv1.EndpointConditions{Ready: new(true)}},
					},
				},
			},
			wantNodes: []string{"node1", "node2"},
		},
		{
			name: "EndpointSlice for different service ignored",
			endpointSlices: []discoveryv1.EndpointSlice{
				{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "eps-other",
						Namespace: ns,
						Labels:    map[string]string{discoveryv1.LabelServiceName: "other-svc"},
					},
					Endpoints: []discoveryv1.Endpoint{
						{NodeName: new("node1"), Conditions: discoveryv1.EndpointConditions{Ready: new(true)}},
					},
				},
			},
			wantNodes: []string{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			builder := fakeclient.NewClientBuilder().WithScheme(envoygateway.GetScheme())
			for i := range tc.endpointSlices {
				builder = builder.WithObjects(&tc.endpointSlices[i])
			}
			fakeClient := builder.Build()

			r := &gatewayAPIReconciler{client: fakeClient}

			svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: svcName, Namespace: ns}}
			got, err := r.envoyEndpointNodeNamesForService(context.Background(), svc)
			require.NoError(t, err)

			sort.Strings(got)
			sort.Strings(tc.wantNodes)
			require.Equal(t, tc.wantNodes, got)
		})
	}
}

func Test_mergeRouteParentStatus(t *testing.T) {
	type args struct {
		old            []gwapiv1.RouteParentStatus
		new            []gwapiv1.RouteParentStatus
		specParentRefs []gwapiv1.ParentReference
	}
	tests := []struct {
		name string
		args args
		want []gwapiv1.RouteParentStatus
	}{
		{
			name: "old contains one parentRef of ours and one of another controller's, status of ours changed in new.",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "istio.io/gateway-controller",
						ParentRef: gwapiv1.ParentReference{
							Name:        "gateway1",
							Namespace:   new(gwapiv1.Namespace("default")),
							SectionName: new(gwapiv1.SectionName("listener1")),
							Port:        new(gwapiv1.PortNumber(80)),
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionFalse,
								Reason: "SomeReason",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{
					{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
					{Name: "gateway2"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "istio.io/gateway-controller",
					ParentRef: gwapiv1.ParentReference{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionFalse,
							Reason: "SomeReason",
						},
					},
				},
			},
		},
		{
			name: "old contains one parentRef of ours and one of another controller's, status of ours changed in new with an additional parentRef of ours",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "istio.io/gateway-controller",
						ParentRef: gwapiv1.ParentReference{
							Name:        "gateway1",
							Namespace:   new(gwapiv1.Namespace("default")),
							SectionName: new(gwapiv1.SectionName("listener1")),
							Port:        new(gwapiv1.PortNumber(80)),
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionFalse,
								Reason: "SomeReason",
							},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway3",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{
					{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
					{Name: "gateway2"},
					{Name: "gateway3"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "istio.io/gateway-controller",
					ParentRef: gwapiv1.ParentReference{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionFalse,
							Reason: "SomeReason",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway3",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
			},
		},
		{
			name: "old contains one parentRef of ours and one of another controller's, ours gets dropped in new and a different parentRef of ours is added",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "istio.io/gateway-controller",
						ParentRef: gwapiv1.ParentReference{
							Name:        "gateway1",
							Namespace:   new(gwapiv1.Namespace("default")),
							SectionName: new(gwapiv1.SectionName("listener1")),
							Port:        new(gwapiv1.PortNumber(80)),
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway3",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{
					{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
					{Name: "gateway2"},
					{Name: "gateway3"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "istio.io/gateway-controller",
					ParentRef: gwapiv1.ParentReference{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway3",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
			},
		},
		// Regression test for https://github.com/envoyproxy/gateway/issues/774: a parentRef
		// that has been removed from the route's spec must not leave a stale status entry
		// behind, even though other, still-referenced, parentRefs are preserved.
		{
			name: "old contains one parentRef of ours and one of another controller's, ours is removed from the route's spec.",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "istio.io/gateway-controller",
						ParentRef: gwapiv1.ParentReference{
							Name:        "gateway1",
							Namespace:   new(gwapiv1.Namespace("default")),
							SectionName: new(gwapiv1.SectionName("listener1")),
							Port:        new(gwapiv1.PortNumber(80)),
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{},
				// gateway2 was removed from the route's spec.parentRefs; gateway1 (managed by
				// another controller) is still referenced.
				specParentRefs: []gwapiv1.ParentReference{
					{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "istio.io/gateway-controller",
					ParentRef: gwapiv1.ParentReference{
						Name:        "gateway1",
						Namespace:   new(gwapiv1.Namespace("default")),
						SectionName: new(gwapiv1.SectionName("listener1")),
						Port:        new(gwapiv1.PortNumber(80)),
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
			},
		},

		{
			// Status entries owned by another controller must never be dropped by us, even if
			// their parentRef is no longer in the route's spec - that controller manages them.
			name: "old contains another controller's parentRef that was removed from the route's spec - should be preserved.",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "istio.io/gateway-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway1",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{},
				specParentRefs: []gwapiv1.ParentReference{
					{Name: "gateway2"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "istio.io/gateway-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway1",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
					},
				},
			},
		},
		{
			// Regression test: new was computed while gateway2 was still in spec.ParentRefs, but by the time
			// the merge runs the parentRef has already been removed from spec. The stale entry in new must be
			// dropped rather than leaking into the merged status.
			name: "new contains a parentRef of ours that has since been removed from the route's spec - should be dropped.",
			args: args{
				old: []gwapiv1.RouteParentStatus{},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{},
			},
			want: []gwapiv1.RouteParentStatus{},
		},
		{
			name: "old contains one parentRef of ours, status of ours changed in new.",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionFalse,
								Reason: "SomeReason",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{
					{Name: "gateway2"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionFalse,
							Reason: "SomeReason",
						},
					},
				},
			},
		},
		{
			name: "old contains one parentRef of ours, status of ours changed in new with an additional parentRef of ours",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionFalse,
								Reason: "SomeReason",
							},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway3",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{
					{Name: "gateway2"},
					{Name: "gateway3"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionFalse,
							Reason: "SomeReason",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway3",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
			},
		},
		{
			name: "old contains one parentRef of ours, ours gets dropped in new and a different parentRef of ours is added",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway3",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{
					{Name: "gateway2"},
					{Name: "gateway3"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway3",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
			},
		},
		// Test that parent refs managed by our controller are preserved even when not in new update.
		// This is important for routes with multiple parent references.
		{
			name: "old contains one parentRef of ours, and it's not in new - should be preserved.",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{},
				specParentRefs: []gwapiv1.ParentReference{
					{Name: "gateway2"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
			},
		},
		// Test multi-parent scenario where only one parent is updated at a time.
		{
			name: "multiple parents from same controller - update one, preserve others",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway1",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway2",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef: gwapiv1.ParentReference{
							Name: "gateway1",
						},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
							{
								Type:   string(gwapiv1.RouteConditionResolvedRefs),
								Status: metav1.ConditionTrue,
								Reason: "ResolvedRefs",
							},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{
					{Name: "gateway1"},
					{Name: "gateway2"},
				},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway1",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
						{
							Type:   string(gwapiv1.RouteConditionResolvedRefs),
							Status: metav1.ConditionTrue,
							Reason: "ResolvedRefs",
						},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef: gwapiv1.ParentReference{
						Name: "gateway2",
					},
					Conditions: []metav1.Condition{
						{
							Type:   string(gwapiv1.RouteConditionAccepted),
							Status: metav1.ConditionTrue,
							Reason: "Accepted",
						},
					},
				},
			},
		},
		{
			name: "parentRef in both old and new but removed from spec - dropped",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway2"},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{{Name: "gateway2"}},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef:      gwapiv1.ParentReference{Name: "gateway2"},
				},
			},
		},
		{
			name: "another controller's status for the same parentRef is preserved",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
					{
						ControllerName: "example.com/policy-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: "example.com/PolicyAffected", Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionFalse, Reason: "SomeReason"},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{{Name: "gateway1"}},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					Conditions: []metav1.Condition{
						{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionFalse, Reason: "SomeReason"},
					},
				},
				{
					ControllerName: "example.com/policy-controller",
					ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					Conditions: []metav1.Condition{
						{Type: "example.com/PolicyAffected", Status: metav1.ConditionTrue, Reason: "Accepted"},
					},
				},
			},
		},
		{
			name: "duplicate entries of ours for the same parentRef are collapsed",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
					{
						ControllerName: "example.com/policy-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: "example.com/PolicyAffected", Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{{Name: "gateway1"}},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					Conditions: []metav1.Condition{
						{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
					},
				},
				{
					ControllerName: "example.com/policy-controller",
					ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					Conditions: []metav1.Condition{
						{Type: "example.com/PolicyAffected", Status: metav1.ConditionTrue, Reason: "Accepted"},
					},
				},
			},
		},
		{
			name: "only another controller's status exists for the parentRef - ours is appended",
			args: args{
				old: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "example.com/policy-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: "example.com/PolicyAffected", Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
				},
				new: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
				},
				specParentRefs: []gwapiv1.ParentReference{{Name: "gateway1"}},
			},
			want: []gwapiv1.RouteParentStatus{
				{
					ControllerName: "example.com/policy-controller",
					ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					Conditions: []metav1.Condition{
						{Type: "example.com/PolicyAffected", Status: metav1.ConditionTrue, Reason: "Accepted"},
					},
				},
				{
					ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
					ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
					Conditions: []metav1.Condition{
						{Type: string(gwapiv1.RouteConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mergeRouteParentStatus("default", egv1a1.GatewayControllerName, tt.args.old, tt.args.new, tt.args.specParentRefs); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mergeRouteParentStatus() = %v, want %v", got, tt.want)
			}
		})
	}
}

// fakeUpdater is a test Updater that forwards every Send to a channel, so a test can
// inspect the Update (and, in particular, invoke its Mutator) synchronously.
type fakeUpdater struct {
	updates chan Update
}

func (f *fakeUpdater) Send(_ context.Context, u Update) {
	f.updates <- u
}

// Test_updateStatusFromSubscriptions_HTTPRoute is a regression test for
// https://github.com/envoyproxy/gateway/issues/774: it drives an HTTPRoute status update
// through the real subscription/mutator wiring (not just mergeRouteParentStatus in
// isolation), confirming that the route's live spec.ParentRefs is threaded through
// correctly so a status entry for a parentRef removed from spec.ParentRefs is dropped.
func Test_updateStatusFromSubscriptions_HTTPRoute(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	key := types.NamespacedName{Namespace: "default", Name: "httproute-1"}

	// This reconciliation batch computed no parent status at all for the route (e.g.
	// gateway1 no longer matches now that it's gone from spec.ParentRefs, and gateway2's
	// status hasn't been computed in this particular batch).
	var httpRouteStatuses watchable.Map[types.NamespacedName, *gwapiv1.HTTPRouteStatus]
	httpRouteStatuses.Store(key, &gwapiv1.HTTPRouteStatus{
		RouteStatus: gwapiv1.RouteStatus{Parents: []gwapiv1.RouteParentStatus{}},
	})

	updater := &fakeUpdater{updates: make(chan Update, 1)}
	r := &gatewayAPIReconciler{
		log:             logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		classController: egv1a1.GatewayControllerName,
		statusUpdater:   updater,
		subscriptions: &subscriptions{
			httpRouteStatuses: httpRouteStatuses.Subscribe(ctx),
		},
	}

	go r.updateStatusFromSubscriptions(ctx, false)

	var update Update
	select {
	case update = <-updater.updates:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for status update")
	}

	if update.NamespacedName != key {
		t.Fatalf("update.NamespacedName = %v, want %v", update.NamespacedName, key)
	}

	// gateway1 has been removed from the route's spec.ParentRefs; gateway2 is the only
	// remaining live parentRef and isn't part of this reconciliation batch's new status.
	route := &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name},
		Spec: gwapiv1.HTTPRouteSpec{
			CommonRouteSpec: gwapiv1.CommonRouteSpec{
				ParentRefs: []gwapiv1.ParentReference{{Name: "gateway2"}},
			},
		},
		Status: gwapiv1.HTTPRouteStatus{
			RouteStatus: gwapiv1.RouteStatus{
				Parents: []gwapiv1.RouteParentStatus{
					{
						ControllerName: "gateway.envoyproxy.io/gatewayclass-controller",
						ParentRef:      gwapiv1.ParentReference{Name: "gateway1"},
						Conditions: []metav1.Condition{
							{
								Type:   string(gwapiv1.RouteConditionAccepted),
								Status: metav1.ConditionTrue,
								Reason: "Accepted",
							},
						},
					},
				},
			},
		},
	}

	mutatedObj := update.Mutator.Mutate(route)
	mutated, ok := mutatedObj.(*gwapiv1.HTTPRoute)
	if !ok {
		t.Fatalf("Mutate() returned unexpected type %T", mutatedObj)
	}

	if len(mutated.Status.Parents) != 0 {
		t.Errorf("mutated.Status.Parents = %v, want empty (stale gateway1 entry should be dropped)", mutated.Status.Parents)
	}
}

func newTestNACKGatewayReconciler(t *testing.T, resources *message.ProviderResources, updater Updater, mergedClasses []string, objs ...interface{}) *gatewayAPIReconciler {
	t.Helper()
	builder := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithIndex(&gwapiv1.Gateway{}, classGatewayIndex, gatewayIndexFunc)
	for _, o := range objs {
		switch v := o.(type) {
		case *gwapiv1.Gateway:
			builder = builder.WithObjects(v)
		case *corev1.Service:
			builder = builder.WithObjects(v)
		case *appsv1.Deployment:
			builder = builder.WithObjects(v)
		}
	}

	return &gatewayAPIReconciler{
		client:          builder.Build(),
		log:             logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
		classController: egv1a1.GatewayControllerName,
		namespace:       "envoy-gateway-system",
		statusUpdater:   updater,
		resources:       resources,
		store:           newProviderStore(),
		envoyGateway: &egv1a1.EnvoyGateway{
			EnvoyGatewaySpec: egv1a1.EnvoyGatewaySpec{
				Provider: &egv1a1.EnvoyGatewayProvider{
					Type: egv1a1.ProviderTypeKubernetes,
				},
			},
		},
		mergeGateways: sets.New(mergedClasses...),
		subscriptions: &subscriptions{},
	}
}

func findGatewayProgrammedCondition(conditions []metav1.Condition) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == string(gwapiv1.GatewayConditionProgrammed) {
			return &conditions[i]
		}
	}
	return nil
}

func Test_updateStatusFromSubscriptions_XdsNACK(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const (
		gwNS      = "default"
		gwName    = "eg"
		ctrlNS    = "envoy-gateway-system"
		className = "eg"
	)
	gwKey := types.NamespacedName{Namespace: gwNS, Name: gwName}
	gtw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gwNS, Name: gwName, Generation: 2},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
	}
	labels := gatewayapi.OwnerLabels(gtw, false)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "192.0.2.10"}},
			},
		},
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Status:     appsv1.DeploymentStatus{Replicas: 1, AvailableReplicas: 1},
	}

	resources := new(message.ProviderResources)
	defer resources.Close()
	resources.GatewayStatuses.Store(gwKey, &gwapiv1.GatewayStatus{
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
				},
			},
		},
	})

	updater := &fakeUpdater{updates: make(chan Update, 4)}
	r := newTestNACKGatewayReconciler(t, resources, updater, nil, gtw, svc, dep)
	r.subscriptions.xdsNACKs = resources.XdsNACKs.Subscribe(ctx)

	go r.updateStatusFromSubscriptions(ctx, false)

	// Record an xDS NACK for the Gateway's IR key.
	resources.XdsNACKs.Store("default/eg", &message.XdsNACK{
		TypeURL: "type.googleapis.com/envoy.config.listener.v3.Listener",
		Code:    13,
		Message: "Envoy rejected xDS configuration update (Listener: UPSTREAM_STATUS invalid)",
	})

	var u Update
	select {
	case u = <-updater.updates:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for NACK status update")
	}

	mutated := u.Mutator.Mutate(gtw.DeepCopy()).(*gwapiv1.Gateway)
	require.Len(t, mutated.Status.Addresses, 1)
	require.Equal(t, "192.0.2.10", mutated.Status.Addresses[0].Value)
	cond := findGatewayProgrammedCondition(mutated.Status.Conditions)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, string(gwapiv1.GatewayReasonInvalid), cond.Reason)
	require.Contains(t, cond.Message, "UPSTREAM_STATUS invalid")

	// Clearing the NACK restores Programmed=True.
	resources.XdsNACKs.Delete("default/eg")
	select {
	case u = <-updater.updates:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ACK recovery status update")
	}

	recovered := u.Mutator.Mutate(mutated.DeepCopy()).(*gwapiv1.Gateway)
	cond = findGatewayProgrammedCondition(recovered.Status.Conditions)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Equal(t, string(gwapiv1.GatewayReasonProgrammed), cond.Reason)
}

func Test_updateStatusFromSubscriptions_XdsNACK_MergedGateways(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const (
		ctrlNS    = "envoy-gateway-system"
		className = "merged-eg"
	)
	gw1 := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "merged-eg-1", Generation: 1},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
	}
	gw2 := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "merged-eg-2", Generation: 1},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
	}
	labels := gatewayapi.OwnerLabels(gw1, true)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-merged-eg", Labels: labels},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "192.0.2.20"}},
			},
		},
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-merged-eg", Labels: labels},
		Status:     appsv1.DeploymentStatus{Replicas: 1, AvailableReplicas: 1},
	}

	resources := new(message.ProviderResources)
	defer resources.Close()
	acceptedStatus := &gwapiv1.GatewayStatus{
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
				},
			},
		},
	}
	resources.GatewayStatuses.Store(utils.NamespacedName(gw1), acceptedStatus.DeepCopy())
	resources.GatewayStatuses.Store(utils.NamespacedName(gw2), acceptedStatus.DeepCopy())

	updater := &fakeUpdater{updates: make(chan Update, 4)}
	r := newTestNACKGatewayReconciler(t, resources, updater, []string{className}, gw1, gw2, svc, dep)
	r.subscriptions.xdsNACKs = resources.XdsNACKs.Subscribe(ctx)

	go r.updateStatusFromSubscriptions(ctx, false)

	resources.XdsNACKs.Store(className, &message.XdsNACK{
		TypeURL: "type.googleapis.com/envoy.config.listener.v3.Listener",
		Code:    13,
		Message: "Envoy rejected xDS configuration update (Listener: bad config)",
	})

	seen := make(map[string]*gwapiv1.Gateway)
	for len(seen) < 2 {
		select {
		case u := <-updater.updates:
			var base *gwapiv1.Gateway
			if u.NamespacedName.Name == gw1.Name {
				base = gw1
			} else {
				base = gw2
			}
			seen[u.NamespacedName.Name] = u.Mutator.Mutate(base.DeepCopy()).(*gwapiv1.Gateway)
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for merged Gateway updates, got %d", len(seen))
		}
	}

	for _, name := range []string{"merged-eg-1", "merged-eg-2"} {
		cond := findGatewayProgrammedCondition(seen[name].Status.Conditions)
		require.NotNil(t, cond, "missing Programmed condition on %s", name)
		require.Equal(t, metav1.ConditionFalse, cond.Status)
		require.Equal(t, string(gwapiv1.GatewayReasonInvalid), cond.Reason)
		require.Contains(t, cond.Message, "bad config")
	}
}

func Test_updateStatusForGateway_NACKOverlayRaceInMutator(t *testing.T) {
	const (
		gwNS      = "default"
		gwName    = "eg"
		ctrlNS    = "envoy-gateway-system"
		className = "eg"
	)
	gtw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gwNS, Name: gwName, Generation: 3},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
		Status: gwapiv1.GatewayStatus{
			Listeners: []gwapiv1.ListenerStatus{
				{
					Name: "http",
					Conditions: []metav1.Condition{
						{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
					},
				},
			},
		},
	}
	labels := gatewayapi.OwnerLabels(gtw, false)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "192.0.2.30"}},
			},
		},
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Status:     appsv1.DeploymentStatus{Replicas: 1, AvailableReplicas: 1},
	}

	resources := new(message.ProviderResources)
	defer resources.Close()
	updater := &fakeUpdater{updates: make(chan Update, 1)}
	r := newTestNACKGatewayReconciler(t, resources, updater, nil, gtw, svc, dep)
	resources.GatewayStatuses.Store(utils.NamespacedName(gtw), gtw.Status.DeepCopy())

	// Enqueue an update while XdsNACKs is empty (simulating gatewayStatuses running before a NACK arrives).
	r.updateStatusForGateway(context.Background(), gtw.DeepCopy())
	u := <-updater.updates

	// Before the UpdateHandler runs Mutate, a NACK is recorded in XdsNACKs.
	resources.XdsNACKs.Store("default/eg", &message.XdsNACK{Message: "late nack"})
	mutated := u.Mutator.Mutate(gtw.DeepCopy()).(*gwapiv1.Gateway)
	cond := findGatewayProgrammedCondition(mutated.Status.Conditions)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, string(gwapiv1.GatewayReasonInvalid), cond.Reason)
	require.Equal(t, "late nack", cond.Message)

	// Conversely, if the NACK clears before Mutate runs, Programmed=True is written.
	resources.XdsNACKs.Delete("default/eg")
	recovered := u.Mutator.Mutate(gtw.DeepCopy()).(*gwapiv1.Gateway)
	cond = findGatewayProgrammedCondition(recovered.Status.Conditions)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Equal(t, string(gwapiv1.GatewayReasonProgrammed), cond.Reason)

	// Avoid applying a queued status from a deleted Gateway to its replacement.
	replacement := gtw.DeepCopy()
	replacement.UID = "replacement"
	require.Equal(t, replacement.Status, u.Mutator.Mutate(replacement).(*gwapiv1.Gateway).Status)

	// A queued normal refresh must also skip a Gateway removed from translation.
	resources.GatewayStatuses.Delete(utils.NamespacedName(gtw))
	require.Equal(t, mutated.Status, u.Mutator.Mutate(mutated.DeepCopy()).(*gwapiv1.Gateway).Status)
}

func Test_updateStatusFromSubscriptions_XdsNACK_SkipsUntranslatedGateway(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const className = "merged-eg"
	gwKnown := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "known", Generation: 1},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
	}
	gwUntranslated := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "untranslated", Generation: 1},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
	}

	resources := new(message.ProviderResources)
	defer resources.Close()
	resources.GatewayStatuses.Store(utils.NamespacedName(gwKnown), &gwapiv1.GatewayStatus{
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
				},
			},
		},
	})

	updater := &fakeUpdater{updates: make(chan Update, 4)}
	r := newTestNACKGatewayReconciler(t, resources, updater, []string{className}, gwKnown, gwUntranslated)
	r.subscriptions.xdsNACKs = resources.XdsNACKs.Subscribe(ctx)

	go r.updateStatusFromSubscriptions(ctx, false)

	resources.XdsNACKs.Store(className, &message.XdsNACK{Message: "bad config"})

	select {
	case u := <-updater.updates:
		require.Equal(t, utils.NamespacedName(gwKnown), u.NamespacedName)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for known Gateway update")
	}

	select {
	case u := <-updater.updates:
		t.Fatalf("unexpected status update for untranslated Gateway %s", u.NamespacedName)
	case <-time.After(100 * time.Millisecond):
	}
}

func Test_updateStatusForGateway_XdsNACK_RespectsNotAcceptedAndGeneration(t *testing.T) {
	t.Run("not accepted listeners prevent NACK Programmed override", func(t *testing.T) {
		gtw := &gwapiv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "eg", Generation: 2},
			Spec:       gwapiv1.GatewaySpec{GatewayClassName: "eg"},
			Status: gwapiv1.GatewayStatus{
				Listeners: []gwapiv1.ListenerStatus{
					{
						Name: "http",
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionFalse, Reason: "Invalid"},
						},
					},
				},
			},
		}
		resources := new(message.ProviderResources)
		defer resources.Close()
		resources.GatewayStatuses.Store(utils.NamespacedName(gtw), gtw.Status.DeepCopy())
		resources.XdsNACKs.Store("default/eg", &message.XdsNACK{Message: "stale nack"})

		updater := &fakeUpdater{updates: make(chan Update, 1)}
		r := newTestNACKGatewayReconciler(t, resources, updater, nil, gtw)
		r.updateStatusForGateway(context.Background(), gtw.DeepCopy())

		u := <-updater.updates
		mutated := u.Mutator.Mutate(gtw.DeepCopy()).(*gwapiv1.Gateway)
		require.False(t, status.GatewayAccepted(mutated))
		cond := findGatewayProgrammedCondition(mutated.Status.Conditions)
		require.NotNil(t, cond)
		require.NotEqual(t, string(gwapiv1.GatewayReasonInvalid), cond.Reason)
		require.NotContains(t, cond.Message, "stale nack")
	})

	t.Run("NACK condition keeps translator ObservedGeneration", func(t *testing.T) {
		gtw := &gwapiv1.Gateway{
			ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "eg", Generation: 4},
			Spec:       gwapiv1.GatewaySpec{GatewayClassName: "eg"},
			Status: gwapiv1.GatewayStatus{
				Listeners: []gwapiv1.ListenerStatus{
					{
						Name: "http",
						Conditions: []metav1.Condition{
							{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted"},
						},
					},
				},
			},
		}
		resources := new(message.ProviderResources)
		defer resources.Close()
		resources.GatewayStatuses.Store(utils.NamespacedName(gtw), gtw.Status.DeepCopy())
		resources.XdsNACKs.Store("default/eg", &message.XdsNACK{Message: "nack msg"})

		updater := &fakeUpdater{updates: make(chan Update, 1)}
		r := newTestNACKGatewayReconciler(t, resources, updater, nil, gtw)
		r.updateStatusForGateway(context.Background(), gtw.DeepCopy())

		u := <-updater.updates
		liveObj := gtw.DeepCopy()
		liveObj.Generation = 7
		mutated := u.Mutator.Mutate(liveObj).(*gwapiv1.Gateway)
		cond := findGatewayProgrammedCondition(mutated.Status.Conditions)
		require.NotNil(t, cond)
		require.Equal(t, int64(4), cond.ObservedGeneration)
	})
}

func Test_handleXdsNACKUpdate_ReloadsLatestTranslatedStatusInMutator(t *testing.T) {
	ctx := context.Background()
	const (
		gwNS      = "default"
		gwName    = "eg"
		ctrlNS    = "envoy-gateway-system"
		className = "eg"
	)
	gwKey := types.NamespacedName{Namespace: gwNS, Name: gwName}
	gtw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gwNS, Name: gwName, Generation: 1},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
	}
	labels := gatewayapi.OwnerLabels(gtw, false)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "192.0.2.40"}},
			},
		},
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Status:     appsv1.DeploymentStatus{Replicas: 1, AvailableReplicas: 1},
	}

	resources := new(message.ProviderResources)
	defer resources.Close()

	// Initial translated status v1 has two listeners (http and https).
	resources.GatewayStatuses.Store(gwKey, &gwapiv1.GatewayStatus{
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted", ObservedGeneration: 1},
				},
			},
			{
				Name: "https",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted", ObservedGeneration: 1},
				},
			},
		},
	})
	resources.XdsNACKs.Store("default/eg", &message.XdsNACK{Message: "http still rejected"})

	updater := &fakeUpdater{updates: make(chan Update, 2)}
	r := newTestNACKGatewayReconciler(t, resources, updater, nil, gtw, svc, dep)

	// Queue an xDS NACK refresh while v1 is in GatewayStatuses.
	errChan := make(chan error, 1)
	r.handleXdsNACKUpdate(ctx, "default/eg", errChan)
	u := <-updater.updates

	// Before the queued mutation executes, translation publishes v2 (removing https, ObservedGeneration: 2).
	resources.GatewayStatuses.Store(gwKey, &gwapiv1.GatewayStatus{
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted", ObservedGeneration: 2},
				},
			},
		},
	})

	liveGW := gtw.DeepCopy()
	liveGW.Generation = 2
	mutated := u.Mutator.Mutate(liveGW).(*gwapiv1.Gateway)
	require.Len(t, mutated.Status.Listeners, 1)
	require.Equal(t, gwapiv1.SectionName("http"), mutated.Status.Listeners[0].Name)
	cond := findGatewayProgrammedCondition(mutated.Status.Conditions)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, string(gwapiv1.GatewayReasonInvalid), cond.Reason)
	require.Equal(t, int64(2), cond.ObservedGeneration)
	require.Equal(t, "http still rejected", cond.Message)

	// If GatewayStatuses removes the Gateway before a queued NACK mutation runs, the live status is left untouched.
	resources.GatewayStatuses.Delete(gwKey)
	unchanged := u.Mutator.Mutate(mutated.DeepCopy()).(*gwapiv1.Gateway)
	require.Equal(t, mutated.Status, unchanged.Status)

	// Non-existent Gateway on single-Gateway IR key is a clean no-op.
	r.handleXdsNACKUpdate(ctx, "default/missing", errChan)
	require.Empty(t, errChan)
}

func Test_updateStatusFromSubscriptions_GatewayStatusesAndXdsNACKSerialized(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const (
		gwNS      = "default"
		gwName    = "eg"
		ctrlNS    = "envoy-gateway-system"
		className = "eg"
	)
	gwKey := types.NamespacedName{Namespace: gwNS, Name: gwName}
	gtw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gwNS, Name: gwName, Generation: 3},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
	}
	labels := gatewayapi.OwnerLabels(gtw, false)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "192.0.2.50"}},
			},
		},
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Status:     appsv1.DeploymentStatus{Replicas: 1, AvailableReplicas: 1},
	}

	resources := new(message.ProviderResources)
	defer resources.Close()

	updater := &fakeUpdater{updates: make(chan Update, 16)}
	r := newTestNACKGatewayReconciler(t, resources, updater, nil, gtw, svc, dep)
	r.subscriptions.gatewayStatuses = resources.GatewayStatuses.Subscribe(ctx)
	r.subscriptions.xdsNACKs = resources.XdsNACKs.Subscribe(ctx)

	go r.updateStatusFromSubscriptions(ctx, false)

	// Publish an initial GatewayStatus (with top-level ObservedGeneration) and concurrent NACK updates.
	resources.GatewayStatuses.Store(gwKey, &gwapiv1.GatewayStatus{
		Conditions: []metav1.Condition{
			{Type: string(gwapiv1.GatewayConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted", ObservedGeneration: 3},
		},
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted", ObservedGeneration: 3},
				},
			},
			{
				Name: "https",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted", ObservedGeneration: 3},
				},
			},
		},
	})
	resources.XdsNACKs.Store("default/eg", &message.XdsNACK{Message: "listener rejected"})

	// Update GatewayStatuses removing https, then exercise Delete (skipped by gatewayStatuses subscriber).
	resources.GatewayStatuses.Store(gwKey, &gwapiv1.GatewayStatus{
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{Type: string(gwapiv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, Reason: "Accepted", ObservedGeneration: 3},
				},
			},
		},
	})

	var latest *gwapiv1.Gateway
	require.Eventually(t, func() bool {
		for {
			select {
			case u := <-updater.updates:
				base := gtw.DeepCopy()
				if latest != nil {
					base = latest.DeepCopy()
				}
				latest = u.Mutator.Mutate(base).(*gwapiv1.Gateway)
			default:
				if latest == nil || len(latest.Status.Listeners) != 1 {
					return false
				}
				cond := findGatewayProgrammedCondition(latest.Status.Conditions)
				return cond != nil &&
					cond.Status == metav1.ConditionFalse &&
					cond.Reason == string(gwapiv1.GatewayReasonInvalid) &&
					cond.Message == "listener rejected"
			}
		}
	}, 5*time.Second, 20*time.Millisecond)

	resources.GatewayStatuses.Delete(gwKey)
}

func Test_updateStatusForGateway_XdsNACK_PreservesForeignConditionTransitionTimes(t *testing.T) {
	const (
		gwNS                = "default"
		gwName              = "eg"
		ctrlNS              = "envoy-gateway-system"
		className           = "eg"
		foreignGatewayType  = "example.com/GatewayAudited"
		foreignListenerType = "example.com/ListenerAudited"
	)
	foreignTime := metav1.NewTime(time.Date(2025, 6, 15, 12, 0, 0, 0, time.UTC))
	gwKey := types.NamespacedName{Namespace: gwNS, Name: gwName}

	gtw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gwNS, Name: gwName, Generation: 2},
		Spec:       gwapiv1.GatewaySpec{GatewayClassName: className},
		Status: gwapiv1.GatewayStatus{
			Conditions: []metav1.Condition{
				{
					Type:               foreignGatewayType,
					Status:             metav1.ConditionTrue,
					Reason:             "Audited",
					Message:            "owned by external controller",
					ObservedGeneration: 1,
					LastTransitionTime: foreignTime,
				},
			},
			Listeners: []gwapiv1.ListenerStatus{
				{
					Name: "http",
					Conditions: []metav1.Condition{
						{
							Type:               foreignListenerType,
							Status:             metav1.ConditionTrue,
							Reason:             "Audited",
							Message:            "listener owned by external controller",
							ObservedGeneration: 1,
							LastTransitionTime: foreignTime,
						},
					},
				},
			},
		},
	}

	labels := gatewayapi.OwnerLabels(gtw, false)
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "192.0.2.60"}},
			},
		},
	}
	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: ctrlNS, Name: "envoy-default-eg", Labels: labels},
		Status:     appsv1.DeploymentStatus{Replicas: 1, AvailableReplicas: 1},
	}

	resources := new(message.ProviderResources)
	defer resources.Close()
	resources.GatewayStatuses.Store(gwKey, &gwapiv1.GatewayStatus{
		Listeners: []gwapiv1.ListenerStatus{
			{
				Name: "http",
				Conditions: []metav1.Condition{
					{
						Type:               string(gwapiv1.ListenerConditionAccepted),
						Status:             metav1.ConditionTrue,
						Reason:             string(gwapiv1.ListenerReasonAccepted),
						ObservedGeneration: 2,
					},
				},
			},
		},
	})

	updater := &fakeUpdater{updates: make(chan Update, 2)}
	r := newTestNACKGatewayReconciler(t, resources, updater, nil, gtw, svc, dep)

	assertForeignTimestampsPreserved := func(got *gwapiv1.Gateway) {
		t.Helper()
		var foundGWForeign bool
		for _, c := range got.Status.Conditions {
			if c.Type == foreignGatewayType {
				foundGWForeign = true
				require.True(t, c.LastTransitionTime.Equal(&foreignTime),
					"expected foreign Gateway condition LastTransitionTime %v, got %v", foreignTime, c.LastTransitionTime)
			}
		}
		require.True(t, foundGWForeign, "expected foreign Gateway condition to be preserved")

		require.Len(t, got.Status.Listeners, 1)
		var foundListenerForeign bool
		for _, c := range got.Status.Listeners[0].Conditions {
			if c.Type == foreignListenerType {
				foundListenerForeign = true
				require.True(t, c.LastTransitionTime.Equal(&foreignTime),
					"expected foreign Listener condition LastTransitionTime %v, got %v", foreignTime, c.LastTransitionTime)
			}
		}
		require.True(t, foundListenerForeign, "expected foreign Listener condition to be preserved")
	}

	// 1. Record an xDS NACK and verify Programmed=False while foreign LastTransitionTime values stay intact.
	resources.XdsNACKs.Store("default/eg", &message.XdsNACK{Message: "rejected config"})
	errChan := make(chan error, 1)
	r.handleXdsNACKUpdate(context.Background(), "default/eg", errChan)
	require.Empty(t, errChan)

	u := <-updater.updates
	afterNACK := u.Mutator.Mutate(gtw.DeepCopy()).(*gwapiv1.Gateway)
	// Use a known older time to make the test independent of clock resolution.
	for i := range afterNACK.Status.Listeners[0].Conditions {
		c := &afterNACK.Status.Listeners[0].Conditions[i]
		if c.Type == string(gwapiv1.ListenerConditionAccepted) {
			c.LastTransitionTime = foreignTime
		}
	}
	cond := findGatewayProgrammedCondition(afterNACK.Status.Conditions)
	require.NotNil(t, cond)
	cond.LastTransitionTime = foreignTime
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	assertForeignTimestampsPreserved(afterNACK)

	// 2. Clear the xDS NACK and verify Programmed=True while foreign LastTransitionTime values still stay intact.
	resources.XdsNACKs.Delete("default/eg")
	r.handleXdsNACKUpdate(context.Background(), "default/eg", errChan)
	require.Empty(t, errChan)

	u = <-updater.updates
	afterACK := u.Mutator.Mutate(afterNACK.DeepCopy()).(*gwapiv1.Gateway)
	cond = findGatewayProgrammedCondition(afterACK.Status.Conditions)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	assertForeignTimestampsPreserved(afterACK)
	require.False(t, cond.LastTransitionTime.Equal(&foreignTime), "Programmed changed status")
	accepted := meta.FindStatusCondition(afterACK.Status.Listeners[0].Conditions, string(gwapiv1.ListenerConditionAccepted))
	require.NotNil(t, accepted)
	require.True(t, accepted.LastTransitionTime.Equal(&foreignTime), "Accepted did not change status")
}

func Test_mergePolicyAncestorStatus(t *testing.T) {
	const (
		ours  = gwapiv1.GatewayController("gateway.envoyproxy.io/gatewayclass-controller")
		other = gwapiv1.GatewayController("example.com/other-controller")
	)
	ancestor := func(controller gwapiv1.GatewayController, name, condType string, condStatus metav1.ConditionStatus) gwapiv1.PolicyAncestorStatus {
		return gwapiv1.PolicyAncestorStatus{
			ControllerName: controller,
			AncestorRef:    gwapiv1.ParentReference{Name: gwapiv1.ObjectName(name)},
			Conditions: []metav1.Condition{
				{Type: condType, Status: condStatus, Reason: "Reason", ObservedGeneration: 1},
			},
		}
	}
	accepted := string(gwapiv1.PolicyConditionAccepted)
	foreign := "example.com/Audited"
	ancestors := func(controller gwapiv1.GatewayController, prefix string, n int, condType string) []gwapiv1.PolicyAncestorStatus {
		res := make([]gwapiv1.PolicyAncestorStatus, 0, n)
		for i := range n {
			res = append(res, ancestor(controller, fmt.Sprintf("%s-%02d", prefix, i), condType, metav1.ConditionTrue))
		}
		return res
	}
	concat := func(lists ...[]gwapiv1.PolicyAncestorStatus) []gwapiv1.PolicyAncestorStatus {
		var res []gwapiv1.PolicyAncestorStatus
		for _, l := range lists {
			res = append(res, l...)
		}
		return res
	}
	aggregated := func(as []gwapiv1.PolicyAncestorStatus) []gwapiv1.PolicyAncestorStatus {
		for i := range as {
			as[i].Conditions = append(as[i].Conditions, metav1.Condition{
				Type:               string(egv1a1.PolicyConditionAggregated),
				Status:             metav1.ConditionTrue,
				Reason:             string(egv1a1.PolicyReasonAggregated),
				Message:            "Ancestors have been truncated because the number of policy ancestors exceeds 16.",
				ObservedGeneration: 1,
			})
		}
		return as
	}

	tests := []struct {
		name string
		old  []gwapiv1.PolicyAncestorStatus
		new  []gwapiv1.PolicyAncestorStatus
		want []gwapiv1.PolicyAncestorStatus
	}{
		{
			name: "no old status",
			new:  []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionTrue)},
			want: []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionTrue)},
		},
		{
			name: "our entry is updated",
			old:  []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionTrue)},
			new:  []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionFalse)},
			want: []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionFalse)},
		},
		{
			name: "stale entry of ours is removed",
			old: []gwapiv1.PolicyAncestorStatus{
				ancestor(ours, "gateway1", accepted, metav1.ConditionTrue),
				ancestor(ours, "gateway2", accepted, metav1.ConditionTrue),
			},
			new:  []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway2", accepted, metav1.ConditionTrue)},
			want: []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway2", accepted, metav1.ConditionTrue)},
		},
		{
			name: "all entries of ours are removed when the new status is empty",
			old: []gwapiv1.PolicyAncestorStatus{
				ancestor(ours, "gateway1", accepted, metav1.ConditionTrue),
				ancestor(other, "gateway1", foreign, metav1.ConditionTrue),
			},
			want: []gwapiv1.PolicyAncestorStatus{ancestor(other, "gateway1", foreign, metav1.ConditionTrue)},
		},
		{
			name: "another controller's entries are preserved in place",
			old: []gwapiv1.PolicyAncestorStatus{
				ancestor(other, "gateway0", foreign, metav1.ConditionTrue),
				ancestor(ours, "gateway1", accepted, metav1.ConditionTrue),
				ancestor(other, "gateway1", foreign, metav1.ConditionTrue),
			},
			new: []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionFalse)},
			want: []gwapiv1.PolicyAncestorStatus{
				ancestor(other, "gateway0", foreign, metav1.ConditionTrue),
				ancestor(ours, "gateway1", accepted, metav1.ConditionFalse),
				ancestor(other, "gateway1", foreign, metav1.ConditionTrue),
			},
		},
		{
			name: "only another controller's entry exists for the ancestorRef - ours is appended",
			old:  []gwapiv1.PolicyAncestorStatus{ancestor(other, "gateway1", foreign, metav1.ConditionTrue)},
			new:  []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionTrue)},
			want: []gwapiv1.PolicyAncestorStatus{
				ancestor(other, "gateway1", foreign, metav1.ConditionTrue),
				ancestor(ours, "gateway1", accepted, metav1.ConditionTrue),
			},
		},
		{
			name: "duplicate entries of ours are collapsed",
			old: []gwapiv1.PolicyAncestorStatus{
				ancestor(ours, "gateway1", accepted, metav1.ConditionTrue),
				ancestor(ours, "gateway1", accepted, metav1.ConditionTrue),
			},
			new:  []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionTrue)},
			want: []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionTrue)},
		},
		{
			name: "ours are truncated to the slots left by other controllers",
			old:  concat(ancestors(other, "other", 4, foreign), ancestors(ours, "gw", 10, accepted)),
			new:  ancestors(ours, "gw", 14, accepted),
			want: concat(ancestors(other, "other", 4, foreign), ancestors(ours, "gw", 11, accepted), aggregated(ancestors(ours, "gw", 12, accepted)[11:])),
		},
		{
			name: "other controllers' entries are kept when ours fill the limit",
			old:  concat(ancestors(ours, "gw", 1, accepted), ancestors(other, "other", 3, foreign)),
			new:  ancestors(ours, "gw", 16, accepted),
			want: concat(ancestors(ours, "gw", 1, accepted), ancestors(other, "other", 3, foreign), ancestors(ours, "gw", 12, accepted)[1:], aggregated(ancestors(ours, "gw", 13, accepted)[12:])),
		},
		{
			name: "all of ours are dropped when other controllers fill the limit",
			old:  ancestors(other, "other", 16, foreign),
			new:  ancestors(ours, "gw", 3, accepted),
			want: ancestors(other, "other", 16, foreign),
		},
		{
			name: "other controllers' entries are kept up to the limit",
			old:  ancestors(other, "other", 10, foreign),
			new:  ancestors(ours, "gw", 6, accepted),
			want: concat(ancestors(other, "other", 10, foreign), ancestors(ours, "gw", 6, accepted)),
		},
		{
			name: "ancestorRef with explicit default namespace matches",
			old: []gwapiv1.PolicyAncestorStatus{
				{
					ControllerName: ours,
					AncestorRef:    gwapiv1.ParentReference{Name: "gateway1", Namespace: new(gwapiv1.Namespace("default"))},
					Conditions:     []metav1.Condition{{Type: accepted, Status: metav1.ConditionTrue, Reason: "Reason"}},
				},
				ancestor(other, "gateway2", foreign, metav1.ConditionTrue),
			},
			new: []gwapiv1.PolicyAncestorStatus{ancestor(ours, "gateway1", accepted, metav1.ConditionFalse)},
			want: []gwapiv1.PolicyAncestorStatus{
				ancestor(ours, "gateway1", accepted, metav1.ConditionFalse),
				ancestor(other, "gateway2", foreign, metav1.ConditionTrue),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mergePolicyAncestorStatus("default", ours, tt.old, tt.new)
			require.LessOrEqual(t, len(got), 16)
			// The Aggregated condition set on truncation is given the current time.
			for i := range got {
				for j := range got[i].Conditions {
					if got[i].Conditions[j].Type == string(egv1a1.PolicyConditionAggregated) {
						require.False(t, got[i].Conditions[j].LastTransitionTime.IsZero())
						got[i].Conditions[j].LastTransitionTime = metav1.Time{}
					}
				}
			}
			require.Equal(t, tt.want, got)
		})
	}
}

func Test_unstructuredPolicyAncestors(t *testing.T) {
	policy := func(status any) *unstructured.Unstructured {
		obj := map[string]any{
			"apiVersion": "example.com/v1alpha1",
			"kind":       "ExampleExtPolicy",
			"metadata":   map[string]any{"name": "policy", "namespace": "default"},
		}
		if status != nil {
			obj["status"] = status
		}
		return &unstructured.Unstructured{Object: obj}
	}

	tests := []struct {
		name string
		obj  *unstructured.Unstructured
		want []gwapiv1.PolicyAncestorStatus
	}{
		{
			name: "no status",
			obj:  policy(nil),
		},
		{
			name: "status is not a map",
			obj:  policy("invalid"),
		},
		{
			name: "status is not a PolicyStatus",
			obj:  policy(map[string]any{"ancestors": "invalid"}),
		},
		{
			name: "ancestors are decoded",
			// As decoded from the API server's JSON response.
			obj: policy(map[string]any{
				"ancestors": []any{
					map[string]any{
						"ancestorRef":    map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "gateway1"},
						"controllerName": "example.com/other-controller",
						"conditions": []any{
							map[string]any{
								"type":               "example.com/Audited",
								"status":             "True",
								"reason":             "Checked",
								"message":            "added by another controller",
								"observedGeneration": int64(1),
								"lastTransitionTime": "2026-01-01T00:00:00Z",
							},
						},
					},
				},
			}),
			want: []gwapiv1.PolicyAncestorStatus{
				{
					AncestorRef: gwapiv1.ParentReference{
						Group: new(gwapiv1.Group("gateway.networking.k8s.io")),
						Kind:  new(gwapiv1.Kind("Gateway")),
						Name:  "gateway1",
					},
					ControllerName: "example.com/other-controller",
					Conditions: []metav1.Condition{
						{
							Type:               "example.com/Audited",
							Status:             metav1.ConditionTrue,
							Reason:             "Checked",
							Message:            "added by another controller",
							ObservedGeneration: 1,
							LastTransitionTime: metav1.NewTime(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Local()),
						},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, unstructuredPolicyAncestors(tt.obj))
		})
	}
}
