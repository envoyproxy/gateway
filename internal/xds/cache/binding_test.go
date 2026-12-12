// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cache

import (
	"context"
	"testing"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/wrapperspb"
	ktypes "k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/xds/types"
)

func TestServiceAccountBinding(t *testing.T) {
	sc := newTestSnapshotCache(t)
	ctx := context.Background()
	original := ktypes.NamespacedName{Namespace: "tenant-a", Name: "original"}
	replacement := ktypes.NamespacedName{Namespace: "tenant-a", Name: "replacement"}
	publish := func(account ktypes.NamespacedName) (string, ServiceAccountBinding) {
		t.Helper()
		require.NoError(t, sc.GenerateNewSnapshot(irKey, account, types.XdsResources{resourcev3.SecretType: {}}, ctx))
		binding, ok := sc.ServiceAccountBinding(irKey)
		require.True(t, ok)
		require.Equal(t, account, binding.ServiceAccount)
		return latestVersion(t, sc), binding
	}

	_, ok := sc.ServiceAccountBinding(irKey)
	require.False(t, ok)

	v1, first := publish(original)
	// Updating the snapshot for the same account keeps the epoch.
	v2, same := publish(original)
	require.NotEqual(t, v1, v2)
	require.Equal(t, first, same)
	for _, v := range []string{v1, v2} {
		binding, ok := sc.ServiceAccountBindingForVersion(irKey, v)
		require.True(t, ok)
		require.Equal(t, first, binding)
	}

	// Rotating the account starts a new epoch and forgets the versions of
	// the previous one.
	v3, rotated := publish(replacement)
	require.NotEqual(t, first.Epoch, rotated.Epoch)
	binding, ok := sc.ServiceAccountBindingForVersion(irKey, v3)
	require.True(t, ok)
	require.Equal(t, rotated, binding)
	for _, v := range []string{v1, v2} {
		_, ok = sc.ServiceAccountBindingForVersion(irKey, v)
		require.False(t, ok)
	}
	_, ok = sc.ServiceAccountBindingForVersion("tenant-a/gateway-2", v3)
	require.False(t, ok)

	// Deleting drops the binding and every version.
	require.NoError(t, sc.GenerateNewSnapshot(irKey, ktypes.NamespacedName{}, nil, ctx))
	_, ok = sc.ServiceAccountBinding(irKey)
	require.False(t, ok)
	for _, v := range []string{v1, v2, v3} {
		_, ok = sc.ServiceAccountBindingForVersion(irKey, v)
		require.False(t, ok)
	}

	// Recreating for an account with the same name starts a new epoch.
	_, recreated := publish(replacement)
	require.NotEqual(t, rotated.Epoch, recreated.Epoch)
}

func TestServiceAccountBindingPrunesVersions(t *testing.T) {
	sc := newTestSnapshotCache(t)
	ctx := context.Background()
	account := ktypes.NamespacedName{Namespace: "tenant-a", Name: "gateway-1"}
	versions := make([]string, 0, maxBoundVersions+1)
	for range maxBoundVersions + 1 {
		require.NoError(t, sc.GenerateNewSnapshot(irKey, account, types.XdsResources{resourcev3.SecretType: {}}, ctx))
		versions = append(versions, latestVersion(t, sc))
	}
	_, ok := sc.ServiceAccountBindingForVersion(irKey, versions[0])
	require.False(t, ok)
	for _, v := range versions[1:] {
		_, ok = sc.ServiceAccountBindingForVersion(irKey, v)
		require.True(t, ok)
	}
}

// A fast endpoint update keeps the cluster version and adds a new endpoint
// version; both must stay authorized, however many fast updates follow.
func TestServiceAccountBindingFastEndpointUpdates(t *testing.T) {
	sc := newTestSnapshotCache(t)
	ctx := context.Background()
	account := ktypes.NamespacedName{Namespace: "tenant-a", Name: "gateway-1"}
	snapshot, err := PrepareSnapshot(ctx, types.XdsResources{
		resourcev3.ClusterType:  {&clusterv3.Cluster{Name: "backend"}},
		resourcev3.EndpointType: {&endpointv3.ClusterLoadAssignment{ClusterName: "backend"}},
	})
	require.NoError(t, err)
	require.NoError(t, sc.PublishSnapshot(irKey, account, snapshot, ctx))
	clusterVersion := snapshot.GetVersion(resourcev3.ClusterType)

	for i := range maxBoundVersions + 1 {
		snapshot, err = ReplaceEndpoints(snapshot, map[string]*endpointv3.ClusterLoadAssignment{
			"backend": {ClusterName: "backend", Policy: &endpointv3.ClusterLoadAssignment_Policy{OverprovisioningFactor: wrapperspb.UInt32(uint32(i + 1))}},
		})
		require.NoError(t, err)
		require.NoError(t, sc.PublishSnapshot(irKey, account, snapshot, ctx))
		for _, v := range []string{clusterVersion, snapshot.GetVersion(resourcev3.EndpointType)} {
			_, ok := sc.ServiceAccountBindingForVersion(irKey, v)
			require.True(t, ok)
		}
	}
}
