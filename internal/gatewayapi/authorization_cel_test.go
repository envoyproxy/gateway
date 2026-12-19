// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckAuthorizationCELSupported(t *testing.T) {
	cases := []struct {
		name    string
		expr    string
		wantErr bool
	}{
		// Rejected: these parse, but Envoy's CEL matcher can't evaluate them.
		{name: "string literal concatenation", expr: "request.headers['x-test'] == 'a' + 'b'", wantErr: true},
		{name: "header plus literal", expr: "request.headers['x-test'] + 'b' == 'ab'", wantErr: true},
		{name: "two headers", expr: "request.headers['a'] + request.headers['b'] == 'ab'", wantErr: true},
		{name: "response header plus literal", expr: "response.headers['a'] + 'b' == 'ab'", wantErr: true},
		{name: "list concatenation", expr: "request.method in ['GET'] + ['POST']", wantErr: true},

		// Accepted: Envoy supports these.
		{name: "header equality", expr: "request.headers['x-test'] == 'ab'"},
		{name: "integer addition", expr: "request.size + 1 > 2"},
		{name: "string functions", expr: "request.path.startsWith('/api') && request.headers['x-test'].contains('a')"},
		{name: "list membership", expr: "request.method in ['GET', 'POST']"},
		{name: "source address", expr: "source.address == '10.0.0.1'"},
		{name: "metadata lookup", expr: "metadata.filter_metadata['envoy.filters.http.jwt_authn']['payload']['sub'] == 'alice'"},

		// Accepted because the check can't tell: types only known at runtime.
		{name: "two dyn attributes", expr: "connection.requested_server_name + source.address == 'x'"},
		{name: "unknown attribute", expr: "unknown_attribute + 'b' == 'ab'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.True(t, validCELExpression(tc.expr), "expression should parse")
			err := checkAuthorizationCELSupported(tc.expr)
			if tc.wantErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), "concatenation")
			} else {
				require.NoError(t, err)
			}
		})
	}
}
