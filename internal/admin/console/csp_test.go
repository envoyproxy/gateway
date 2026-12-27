// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package console

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/message"
)

func TestContentSecurityPolicyHeader(t *testing.T) {
	cfg := &config.Server{
		EnvoyGateway: apihelpers.DefaultEnvoyGateway(),
		Logger:       logging.DefaultLogger(nil, egv1a1.LogLevelInfo),
	}

	handler := NewHandler(cfg, (*message.ProviderResources)(nil))
	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	for _, path := range []string{"/", "/server_info", "/config_dump", "/stats", "/pprof"} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))

			assert.Equal(t, http.StatusOK, w.Code)
			policy := w.Header().Get("Content-Security-Policy")
			assert.Contains(t, policy, "default-src 'none'")
			assert.Contains(t, policy, "script-src 'self'")
			assert.Contains(t, policy, "style-src 'self'")
			assert.NotContains(t, policy, "unsafe-")
		})
	}
}

// TestNoInlineCode checks that the pages contain nothing that the Content-Security-Policy blocks.
func TestNoInlineCode(t *testing.T) {
	scriptTag := regexp.MustCompile(`(?i)<script\b[^>]*>`)
	styleTag := regexp.MustCompile(`(?i)<style\b`)
	inlineAttribute := regexp.MustCompile(`(?i)\s(on[a-z]+|style)\s*=\s*["']`)

	checked := 0
	check := func(fsys fs.FS, root, suffix string) {
		require.NoError(t, fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, suffix) {
				return err
			}
			data, err := fs.ReadFile(fsys, path)
			if err != nil {
				return err
			}
			for _, tag := range scriptTag.FindAllString(string(data), -1) {
				assert.Contains(t, tag, "src=", "inline script in %s", path)
			}
			assert.NotRegexp(t, styleTag, string(data), "inline style element in %s", path)
			assert.Empty(t, inlineAttribute.FindAllString(string(data), -1), "inline event handler or style in %s", path)
			checked++
			return nil
		}))
	}
	check(templateFiles, "templates", ".html")
	check(staticFiles, "static/js", ".js")
	assert.Positive(t, checked)
}
