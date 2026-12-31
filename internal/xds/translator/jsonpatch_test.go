// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"testing"
	"time"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

func TestProcessJSONPatchesSpan(t *testing.T) {
	// A zero-valued span is what tells an operator that EnvoyPatchPolicy is not the
	// suspect, so the phase is always recorded, even with nothing to patch.
	t.Run("span reports zero counts when there are no EnvoyPatchPolicies", func(t *testing.T) {
		sr := recordSpans(t)

		require.NoError(t, processJSONPatches(t.Context(), new(types.ResourceVersionTable), nil))

		spans := sr.Ended()
		require.Len(t, spans, 1)
		require.Equal(t, "XdsTranslator.processJSONPatches", spans[0].Name())
		require.ElementsMatch(t, []attribute.KeyValue{
			attribute.Int("envoy-patch-policies.count", 0),
			attribute.Int("json-patches.count", 0),
			attribute.Int("json-patches.applied", 0),
			attribute.Int("json-patches.resource-not-found", 0),
			attribute.Int("json-patches.failed", 0),
		}, spans[0].Attributes())
	})

	t.Run("span reports the outcome of every patch", func(t *testing.T) {
		sr := recordSpans(t)

		tCtx := new(types.ResourceVersionTable)
		require.NoError(t, tCtx.AddXdsResource(resourcev3.ClusterType, &clusterv3.Cluster{
			Name:                 "test-cluster",
			ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
			ConnectTimeout:       durationpb.New(10 * time.Second),
		}))

		policies := []*ir.EnvoyPatchPolicy{
			{
				EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{
					Name:      "policy",
					Namespace: "default",
					Status:    &gwapiv1.PolicyStatus{},
				},
				JSONPatches: []*ir.JSONPatchConfig{
					// Applied.
					{
						Type: resourcev3.ClusterType,
						Name: "test-cluster",
						Operation: ir.JSONPatchOperation{
							Op:    ir.JSONPatchOpReplace,
							Path:  new("/connect_timeout"),
							Value: &apiextensionsv1.JSON{Raw: []byte(`"30s"`)},
						},
					},
					// The targeted resource does not exist.
					{
						Type: resourcev3.ClusterType,
						Name: "missing-cluster",
						Operation: ir.JSONPatchOperation{
							Op:    ir.JSONPatchOpReplace,
							Path:  new("/connect_timeout"),
							Value: &apiextensionsv1.JSON{Raw: []byte(`"30s"`)},
						},
					},
					// Invalid: a replace operation requires a path or a jsonPath.
					{
						Type: resourcev3.ClusterType,
						Name: "test-cluster",
						Operation: ir.JSONPatchOperation{
							Op:    ir.JSONPatchOpReplace,
							Value: &apiextensionsv1.JSON{Raw: []byte(`"30s"`)},
						},
					},
				},
			},
		}

		// JSONPatch errors are user-facing errors, they are returned but don't fail the translation.
		require.Error(t, processJSONPatches(t.Context(), tCtx, policies))

		spans := sr.Ended()
		require.Len(t, spans, 1)
		require.Equal(t, "XdsTranslator.processJSONPatches", spans[0].Name())
		require.ElementsMatch(t, []attribute.KeyValue{
			attribute.Int("envoy-patch-policies.count", 1),
			attribute.Int("json-patches.count", 3),
			attribute.Int("json-patches.applied", 1),
			attribute.Int("json-patches.resource-not-found", 1),
			attribute.Int("json-patches.failed", 1),
		}, spans[0].Attributes())
	})
}

func TestProcessJSONPatchesRejectsFailedBatch(t *testing.T) {
	resource := &routev3.RouteConfiguration{
		Name: "test-routes",
		VirtualHosts: []*routev3.VirtualHost{
			{Name: "one", Domains: []string{"one.example"}, RetryPolicy: &routev3.RetryPolicy{RetryOn: "5xx"}},
			{Name: "two", Domains: []string{"two.example"}},
		},
	}
	original := proto.Clone(resource)
	table := new(types.ResourceVersionTable)
	require.NoError(t, table.AddXdsResource(resourcev3.RouteType, resource))
	policy := &ir.EnvoyPatchPolicy{
		EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{
			Name: "policy", Namespace: "default", Status: &gwapiv1.PolicyStatus{},
		},
		JSONPatches: []*ir.JSONPatchConfig{{
			Type: resourcev3.RouteType,
			Name: resource.Name,
			Operation: ir.JSONPatchOperation{
				Op:       ir.JSONPatchOpRemove,
				JSONPath: new("$.virtual_hosts[*]"),
				Path:     new("/retry_policy"),
			},
		}},
	}

	// Removing the first host's retry policy succeeds, but the second host has none.
	err := processJSONPatches(t.Context(), table, []*ir.EnvoyPatchPolicy{policy})
	require.Error(t, err)
	require.True(t, proto.Equal(original, resource), "a failed batch must not change the xDS resource")
}

func TestProcessJSONPatchesDoesNotMutateInput(t *testing.T) {
	testCases := []struct {
		name    string
		cluster string
		op      ir.JSONPatchOperation
		reason  gwapiv1.PolicyConditionReason
		wantErr bool
	}{
		{
			name:    "programmed",
			cluster: "test-cluster",
			op:      ir.JSONPatchOperation{Op: ir.JSONPatchOpReplace, Path: new("/connect_timeout"), Value: &apiextensionsv1.JSON{Raw: []byte(`"30s"`)}},
			reason:  egv1a1.PolicyReasonProgrammed,
		},
		{
			name:    "resource not found",
			cluster: "missing-cluster",
			op:      ir.JSONPatchOperation{Op: ir.JSONPatchOpReplace, Path: new("/connect_timeout"), Value: &apiextensionsv1.JSON{Raw: []byte(`"30s"`)}},
			reason:  egv1a1.PolicyReasonResourceNotFound,
		},
		{
			name:    "translation error",
			cluster: "test-cluster",
			// A replace operation requires a path or a jsonPath.
			op:      ir.JSONPatchOperation{Op: ir.JSONPatchOpReplace, Value: &apiextensionsv1.JSON{Raw: []byte(`"30s"`)}},
			reason:  egv1a1.PolicyReasonInvalid,
			wantErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tCtx := new(types.ResourceVersionTable)
			require.NoError(t, tCtx.AddXdsResource(resourcev3.ClusterType, &clusterv3.Cluster{
				Name:                 "test-cluster",
				ClusterDiscoveryType: &clusterv3.Cluster_Type{Type: clusterv3.Cluster_STATIC},
				ConnectTimeout:       durationpb.New(10 * time.Second),
			}))
			input := &ir.Xds{EnvoyPatchPolicies: []*ir.EnvoyPatchPolicy{{
				EnvoyPatchPolicyStatus: ir.EnvoyPatchPolicyStatus{
					Name:       "policy",
					Namespace:  "default",
					Generation: 2,
					Status: &gwapiv1.PolicyStatus{Ancestors: []gwapiv1.PolicyAncestorStatus{{
						Conditions: []metav1.Condition{{Type: string(gwapiv1.PolicyConditionAccepted), Status: metav1.ConditionTrue}},
					}}},
				},
				JSONPatches: []*ir.JSONPatchConfig{{Type: resourcev3.ClusterType, Name: tc.cluster, Operation: tc.op}},
			}}}
			original := input.DeepCopy()

			err := processJSONPatches(t.Context(), tCtx, input.EnvoyPatchPolicies)
			require.Equal(t, tc.wantErr, err != nil, "error: %v", err)
			require.Equal(t, original, input, "the input IR must not be changed")

			require.Len(t, tCtx.EnvoyPatchPolicyStatuses, 1)
			got := tCtx.EnvoyPatchPolicyStatuses[0]
			require.Equal(t, "policy", got.Name)
			require.Equal(t, "default", got.Namespace)
			require.Equal(t, int64(2), got.Generation)
			programmed := meta.FindStatusCondition(got.Status.Ancestors[0].Conditions, string(egv1a1.PolicyConditionProgrammed))
			require.NotNil(t, programmed)
			require.Equal(t, string(tc.reason), programmed.Reason)
		})
	}
}
