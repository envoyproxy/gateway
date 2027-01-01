// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package wasm

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/logging"
)

// Wasm errors are copied into policy status, so neither they nor the logs may contain
// credentials from the URL.
func TestErrorsAndLogsDoNotLeakURLCredentials(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not a wasm module"))
	}))
	defer ts.Close()
	host := strings.TrimPrefix(ts.URL, "http://")

	closed := httptest.NewServer(http.NotFoundHandler())
	closedHost := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()

	cases := []struct {
		name     string
		url      string
		checksum string
		failures int
		wantErr  string
	}{
		{
			name:     "checksum mismatch",
			url:      "http://ci:s3cret@" + host + "/filter.wasm?token=s3cret",
			checksum: strings.Repeat("a", 64),
			wantErr:  "module downloaded from http://" + host + "/filter.wasm has checksum",
		},
		{
			name:    "invalid binary",
			url:     "http://ci:s3cret@" + host + "/filter.wasm?token=s3cret",
			wantErr: "fetched Wasm binary from http://" + host + "/filter.wasm is invalid",
		},
		{
			name:    "connection failure",
			url:     "http://ci:s3cret@" + closedHost + "/filter.wasm?token=s3cret",
			wantErr: `Get "http://` + closedHost + `/filter.wasm"`,
		},
		{
			name:    "invalid URL",
			url:     "http://ci:s3cret/@" + host + "/filter.wasm",
			wantErr: "failed to parse the Wasm module URL",
		},
		{
			name:     "too many failed attempts",
			url:      "http://ci:s3cret@" + host + "/filter.wasm?token=s3cret",
			failures: 2,
			wantErr:  "failed to get Wasm module http://" + host + "/filter.wasm after 1 attempts",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			s := NewHTTPServerWithFileCache(
				ServerOptions{MaxFailedAttempts: 1},
				CacheOptions{CacheDir: t.TempDir(), HTTPRequestMaxRetries: 1},
				"envoy-gateway-system", "", logging.DefaultLogger(&logs, egv1a1.LogLevelInfo))
			opts := &GetOptions{Checksum: tc.checksum}
			for range tc.failures {
				_, _, err := s.Get(tc.url, opts)
				require.Error(t, err)
			}

			_, _, err := s.Get(tc.url, opts)
			require.ErrorContains(t, err, tc.wantErr)
			require.NotContains(t, err.Error(), "s3cret")
			require.NotEmpty(t, logs.String())
			require.NotContains(t, logs.String(), "s3cret")
		})
	}
}

func TestPermissionCacheLogsDoNotLeakURLCredentials(t *testing.T) {
	registry := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(registry.URL, "http://")
	defer registry.Close()

	image, err := url.Parse("oci://ci:s3cret@" + host + "/filter:v1")
	require.NoError(t, err)

	var logs bytes.Buffer
	cache := newPermissionCache(permissionCacheOptions{}, logging.DefaultLogger(&logs, egv1a1.LogLevelInfo))
	allowed, err := cache.IsAllowed(t.Context(), image, nil, true, nil)
	require.False(t, allowed)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "s3cret")
	require.Contains(t, logs.String(), "oci://"+host+"/filter:v1")
	require.NotContains(t, logs.String(), "s3cret")
}
