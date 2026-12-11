// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/message"
)

func gatewayNodeID(name string) string {
	return scope.GatewayIdentity(types.NamespacedName{Namespace: "default", Name: name}).NodeID()
}

// rateLimitedXds returns an xds IR of Gateway gwName with one globally rate limited route,
// served by the dedicated rate limit service of nodeID, or the shared one if nodeID is empty.
func rateLimitedXds(gwName, nodeID string) *ir.Xds {
	x := &ir.Xds{
		HTTP: []*ir.HTTPListener{
			{
				CoreListenerDetails: ir.CoreListenerDetails{
					Name: fmt.Sprintf("default/%s/listener-0", gwName),
				},
				Routes: []*ir.HTTPRoute{
					{
						Name: "route-0",
						Traffic: &ir.TrafficFeatures{
							RateLimit: &ir.RateLimit{
								Global: &ir.GlobalRateLimit{
									Rules: []*ir.RateLimitRule{
										{
											HeaderMatches: []*ir.StringMatch{{Name: "x-user-id", Distinct: true}},
											Limit: ir.RateLimitValue{
												Requests: 10,
												Unit:     ir.RateLimitUnit(egv1a1.RateLimitUnitMinute),
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	if nodeID != "" {
		x.DedicatedRateLimit = &ir.DedicatedRateLimitService{NodeID: nodeID}
	}
	return x
}

func TestSnapshotPartitioning(t *testing.T) {
	nodeA, nodeB := gatewayNodeID("gw-a"), gatewayNodeID("gw-b")

	type step struct {
		key    string
		value  *ir.Xds
		delete bool
		// wait maps snapshot node IDs to the rate limit config names they must serve before
		// the next step; a nil value means the node must have no snapshot.
		wait map[string][]string
	}
	testCases := []struct {
		name  string
		steps []step
		// want maps each snapshot node ID to the rate limit config names it serves; a nil
		// value means the node must have no snapshot.
		want map[string][]string
	}{
		{
			name: "shared and dedicated",
			steps: []step{
				{key: "gw0", value: rateLimitedXds("gw0", "")},
				{key: "gw1", value: rateLimitedXds("gw1", "")},
				{key: "gw-a", value: rateLimitedXds("gw-a", nodeA)},
				{key: "gw-b", value: rateLimitedXds("gw-b", nodeB)},
			},
			want: map[string][]string{
				scope.SharedName: {"default/gw0/listener-0", "default/gw1/listener-0"},
				nodeA:            {"default/gw-a/listener-0"},
				nodeB:            {"default/gw-b/listener-0"},
			},
		},
		{
			name: "dedicated only",
			steps: []step{
				{key: "gw-a", value: rateLimitedXds("gw-a", nodeA)},
			},
			want: map[string][]string{
				scope.SharedName: nil,
				nodeA:            {"default/gw-a/listener-0"},
			},
		},
		{
			name: "dedicated xds deleted",
			steps: []step{
				{key: "gw0", value: rateLimitedXds("gw0", "")},
				{key: "gw-a", value: rateLimitedXds("gw-a", nodeA)},
				{key: "gw-b", value: rateLimitedXds("gw-b", nodeB), wait: map[string][]string{
					nodeA: {"default/gw-a/listener-0"},
					nodeB: {"default/gw-b/listener-0"},
				}},
				{key: "gw-a", delete: true},
			},
			want: map[string][]string{
				scope.SharedName: {"default/gw0/listener-0"},
				nodeA:            nil,
				nodeB:            {"default/gw-b/listener-0"},
			},
		},
		{
			name: "dedicated moves to shared",
			steps: []step{
				{key: "gw0", value: rateLimitedXds("gw0", "")},
				{key: "gw-a", value: rateLimitedXds("gw-a", nodeA), wait: map[string][]string{
					nodeA: {"default/gw-a/listener-0"},
				}},
				{key: "gw-a", value: rateLimitedXds("gw-a", "")},
			},
			want: map[string][]string{
				scope.SharedName: {"default/gw-a/listener-0", "default/gw0/listener-0"},
				nodeA:            nil,
			},
		},
		{
			name: "shared moves to dedicated",
			steps: []step{
				{key: "gw0", value: rateLimitedXds("gw0", "")},
				{key: "gw-a", value: rateLimitedXds("gw-a", ""), wait: map[string][]string{
					scope.SharedName: {"default/gw-a/listener-0", "default/gw0/listener-0"},
				}},
				{key: "gw-a", value: rateLimitedXds("gw-a", nodeA)},
			},
			want: map[string][]string{
				scope.SharedName: {"default/gw0/listener-0"},
				nodeA:            {"default/gw-a/listener-0"},
			},
		},
		{
			name: "last shared xds deleted keeps an empty shared snapshot",
			steps: []step{
				{key: "gw0", value: rateLimitedXds("gw0", "")},
				{key: "gw-a", value: rateLimitedXds("gw-a", nodeA), wait: map[string][]string{
					scope.SharedName: {"default/gw0/listener-0"},
					nodeA:            {"default/gw-a/listener-0"},
				}},
				{key: "gw0", delete: true},
			},
			want: map[string][]string{
				scope.SharedName: {},
				nodeA:            {"default/gw-a/listener-0"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			xdsIR := new(message.XdsIR)
			defer xdsIR.Close()
			cfg, err := config.New(os.Stdout, os.Stderr)
			require.NoError(t, err)

			r := New(&Config{
				Server:       *cfg,
				XdsIR:        xdsIR,
				RunnerErrors: new(message.RunnerErrors),
				cache:        cachev3.NewSnapshotCache(false, cachev3.IDHash{}, nil),
			})

			c := xdsIR.Subscribe(ctx)
			go r.translateFromSubscription(ctx, c)

			for _, s := range tc.steps {
				if s.delete {
					xdsIR.Delete(s.key)
				} else {
					xdsIR.Store(s.key, &message.XdsIRWithContext{XdsIR: s.value, Context: context.Background()})
				}
				if s.wait != nil {
					waitForSnapshots(t, r.cache, s.wait)
				}
			}
			waitForSnapshots(t, r.cache, tc.want)
		})
	}
}

// waitForSnapshots waits until every node ID in want serves exactly the listed rate limit config
// names, or has no snapshot if its value is nil.
func waitForSnapshots(t *testing.T, cache cachev3.SnapshotCache, want map[string][]string) {
	t.Helper()
	var mismatch string
	if !assert.Eventually(t, func() bool {
		for nodeID, names := range want {
			snap, err := cache.GetSnapshot(nodeID)
			if names == nil {
				if err == nil {
					mismatch = fmt.Sprintf("node %s: unexpected snapshot", nodeID)
					return false
				}
				continue
			}
			if err != nil {
				mismatch = fmt.Sprintf("node %s: %v", nodeID, err)
				return false
			}
			got := []string{}
			for name := range snap.GetResources(resourcev3.RateLimitConfigType) {
				got = append(got, name)
			}
			slices.Sort(got)
			if !slices.Equal(got, names) {
				mismatch = fmt.Sprintf("node %s: got %v, want %v", nodeID, got, names)
				return false
			}
		}
		return true
	}, 10*time.Second, 20*time.Millisecond) {
		t.Fatalf("snapshot mismatch: %s", mismatch)
	}
}
