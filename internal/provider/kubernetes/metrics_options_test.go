// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"testing"

	"github.com/stretchr/testify/require"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestMetricsServerOptions(t *testing.T) {
	tests := []struct {
		name     string
		override *metricsserver.Options
		addr     *string
		want     string
	}{
		{name: "unset keeps controller-runtime default", want: ""},
		{name: "configured address", addr: new(":9090"), want: ":9090"},
		{name: "zero disables metrics", addr: new("0"), want: "0"},
		{name: "override wins over config", override: &metricsserver.Options{BindAddress: "0"}, addr: new(":9090"), want: "0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, metricsServerOptions(tc.override, tc.addr).BindAddress)
		})
	}
}

func TestMetricsBindAddress(t *testing.T) {
	require.Nil(t, metricsBindAddress(nil))
	require.Nil(t, metricsBindAddress(&egv1a1.KubernetesMetric{}))
	require.Equal(t, ":9090", *metricsBindAddress(&egv1a1.KubernetesMetric{BindAddress: new(":9090")}))
}
