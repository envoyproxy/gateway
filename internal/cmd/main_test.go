// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cmd

import (
	"os"
	"testing"

	xdsrunner "github.com/envoyproxy/gateway/internal/xds/runner"
)

func TestMain(m *testing.M) {
	// Use a different xDS port than the xds runner tests, since go test runs
	// packages in parallel and both start a real xDS server.
	xdsrunner.XdsServerPort = 18010
	os.Exit(m.Run())
}
