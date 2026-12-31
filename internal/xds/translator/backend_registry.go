// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"github.com/envoyproxy/gateway/internal/ir"
)

// backendClusterIndex resolves a BackendClusterRef's Name against ir.Xds.BackendClusters.
type backendClusterIndex map[string]*ir.BackendCluster

func newBackendClusterIndex(xdsIR *ir.Xds) backendClusterIndex {
	idx := make(backendClusterIndex, len(xdsIR.BackendClusters))
	for _, bc := range xdsIR.BackendClusters {
		idx[bc.Name] = bc
	}
	return idx
}

// resolveBackendClusters resolves rd's BackendClusterRefs against backendIndex, dropping any ref
// whose Name isn't found.
func resolveBackendClusters(rd *ir.RouteDestination, backendIndex backendClusterIndex) []*ir.BackendCluster {
	if rd == nil || len(rd.BackendClusterRefs) == 0 {
		return nil
	}
	bcs := make([]*ir.BackendCluster, 0, len(rd.BackendClusterRefs))
	for _, ref := range rd.BackendClusterRefs {
		if bc, ok := backendIndex[ref.Name]; ok {
			bcs = append(bcs, bc)
		}
	}
	return bcs
}

// needsRouteCluster reports whether rd needs its own route-scoped cluster: it has non-merged
// Settings, or no backends at all (a placeholder destination still needs a real EDS cluster).
func needsRouteCluster(rd *ir.RouteDestination) bool {
	return len(rd.Settings) > 0 || len(rd.BackendClusterRefs) == 0
}

// singleClusterDestinationName returns rd's single Envoy Cluster name — TCP/UDP/TLS routes have no
// weighted-clusters mechanism, so exactly one of rd.Settings/rd.BackendClusterRefs must resolve it.
// Zero-weight Settings have their own clusters and take no traffic, so they don't count.
func singleClusterDestinationName(rd *ir.RouteDestination) string {
	if shared, _ := sharedSettings(rd); len(shared) == 0 && len(rd.BackendClusterRefs) > 0 {
		return rd.BackendClusterRefs[0].Name
	}
	return rd.Name
}
