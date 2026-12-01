// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package net

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseURL(t *testing.T) {
	tests := []struct {
		name            string
		url             string
		wantScheme      string
		wantHostAndPort string
		wantErr         bool
		errContains     string
	}{
		{
			name:            "valid unix domain socket",
			url:             "unix:///var/run/app.sock",
			wantScheme:      "unix",
			wantHostAndPort: "/var/run/app.sock",
			wantErr:         false,
		},
		{
			name:            "spiffe workload api uds url with dot host",
			url:             "unix://./var/run/secrets/workload-spiffe-uds/socket",
			wantScheme:      "unix",
			wantHostAndPort: "./var/run/secrets/workload-spiffe-uds/socket",
			wantErr:         false,
		},
		{
			name:            "unix url with host silently dropped",
			url:             "unix://var/run/app.sock",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "must not contain a host",
		},
		{
			name:            "unix url with dot host as relative path",
			url:             "unix://./app.sock",
			wantScheme:      "unix",
			wantHostAndPort: "./app.sock",
			wantErr:         false,
		},
		{
			name:            "invalid url",
			url:             "://invalid",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "invalid URL",
		},
		{
			name:            "http url not supported",
			url:             "http://example.com:8080",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "unsupported URL scheme",
		},
		{
			name:            "https url not supported",
			url:             "https://example.com:9443",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "unsupported URL scheme",
		},
		{
			name:            "unix url without path",
			url:             "unix://",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "must contain a path",
		},
		{
			name:            "unsupported scheme ftp",
			url:             "ftp://example.com",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "unsupported URL scheme",
		},
		{
			name:            "unsupported scheme ws",
			url:             "ws://example.com:8080",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "unsupported URL scheme",
		},
		{
			name:            "empty url",
			url:             "",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "unsupported URL scheme",
		},
		{
			name:            "valid external sds server address",
			url:             "sds://external-sds.example.com:8234",
			wantScheme:      "sds",
			wantHostAndPort: "external-sds.example.com:8234",
			wantErr:         false,
		},
		{
			name:            "sds url without host",
			url:             "sds://",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "must specify a host",
		},
		{
			name:            "sds url without port",
			url:             "sds://external-sds.example.com",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "must specify a port",
		},
		{
			name:            "sds url with user info",
			url:             "sds://tenant@external-sds.example.com:8234",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "must not contain user info",
		},
		{
			name:            "sds url with path",
			url:             "sds://external-sds.example.com:8234/extra",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "must not contain a path",
		},
		{
			name:            "sds url with port above valid range",
			url:             "sds://external-sds.example.com:65536",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "port in the range 1-65535",
		},
		{
			name:            "sds url with port zero",
			url:             "sds://external-sds.example.com:0",
			wantScheme:      "",
			wantHostAndPort: "",
			wantErr:         true,
			errContains:     "port in the range 1-65535",
		},
		{
			name:            "sds url with max valid port",
			url:             "sds://external-sds.example.com:65535",
			wantScheme:      "sds",
			wantHostAndPort: "external-sds.example.com:65535",
			wantErr:         false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotScheme, gotHostAndPort, err := ParseURL(tt.url)
			if tt.wantErr {
				require.Error(t, err)
				if tt.errContains != "" {
					require.Contains(t, err.Error(), tt.errContains)
				}
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantScheme, gotScheme)
			require.Equal(t, tt.wantHostAndPort, gotHostAndPort)
		})
	}
}
