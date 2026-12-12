// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"testing"

	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

func TestDropPatchTargetedEndpointContextsWholeResourceAdd(t *testing.T) {
	emptyPath := ""
	table := &types.ResourceVersionTable{
		EndpointContexts: types.EndpointContexts{
			"orders":            {},
			"unused-patch-name": {},
		},
	}
	policies := []*ir.EnvoyPatchPolicy{{
		JSONPatches: []*ir.JSONPatchConfig{{
			Type: resourcev3.EndpointType,
			// Whole-resource adds identify the resource in value, not by Name.
			Name: "unused-patch-name",
			Operation: ir.JSONPatchOperation{
				Op:    ir.JSONPatchOpAdd,
				Path:  &emptyPath,
				Value: &v1.JSON{Raw: []byte(`{"clusterName":"orders"}`)},
			},
		}},
	}}

	dropPatchTargetedEndpointContexts(table, policies)

	require.NotContains(t, table.EndpointContexts, "orders")
	require.Contains(t, table.EndpointContexts, "unused-patch-name")
}
