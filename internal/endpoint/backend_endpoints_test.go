// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package endpoint

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/envoyproxy/gateway/internal/ir"
)

func TestBackendEndpointsEqual(t *testing.T) {
	backend := ir.ServiceKey{Kind: "Service", Namespace: "default", Name: "orders"}
	other := ir.ServiceKey{Kind: "Service", Namespace: "default", Name: "payments"}
	v1 := &BackendEndpoints{Backend: backend, Revision: 1}

	require.True(t, v1.Equal(&BackendEndpoints{Backend: backend, Revision: 1}))
	require.False(t, v1.Equal(&BackendEndpoints{Backend: backend, Revision: 2}))
	require.False(t, v1.Equal(&BackendEndpoints{Backend: other, Revision: 1}))
	require.False(t, v1.Equal(nil))
	require.True(t, (*BackendEndpoints)(nil).Equal(nil))
}
