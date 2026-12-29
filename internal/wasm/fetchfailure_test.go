// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package wasm

import (
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/stretchr/testify/require"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/logging"
)

// moduleServer serves a Wasm module that changes with version, or fails with status.
type moduleServer struct {
	*httptest.Server
	version  atomic.Int32
	status   atomic.Int32
	invalid  atomic.Bool
	requests atomic.Int32
}

func newModuleServer(t *testing.T, start func(http.Handler) *httptest.Server) *moduleServer {
	t.Helper()
	s := &moduleServer{}
	s.Server = start(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.requests.Add(1)
		switch {
		case s.status.Load() != 0:
			w.WriteHeader(int(s.status.Load()))
		case s.invalid.Load():
			_, _ = w.Write([]byte("not a wasm module"))
		default:
			_, _ = w.Write(append(slices.Clone(wasmHeader), byte(s.version.Load())))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func newTestCache(t *testing.T) *localFileCache {
	t.Helper()
	return newLocalFileCache(
		CacheOptions{CacheDir: t.TempDir(), HTTPRequestMaxRetries: 1},
		logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo))
}

// skipRetryDelay makes the cache retry the failed downloads now.
func skipRetryDelay(c *localFileCache) {
	c.mux.Lock()
	defer c.mux.Unlock()
	for _, f := range c.failures {
		f.retryAt = time.Now()
	}
}

func options(resource, version string, policy PullPolicy) *GetOptions {
	return &GetOptions{ResourceName: resource, ResourceVersion: version, PullPolicy: policy}
}

func TestFailureDoesNotAffectOtherConfigs(t *testing.T) {
	ts := newModuleServer(t, httptest.NewTLSServer)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	c := newTestCache(t)

	good := func(version string) *GetOptions {
		o := options("good", version, Always)
		o.CACert = ca
		return o
	}
	_, _, err := c.Get(ts.URL, good("1"))
	require.NoError(t, err)

	wrongChecksum := options("wrong-checksum", "1", Always)
	wrongChecksum.CACert = ca
	wrongChecksum.Checksum = strings.Repeat("a", 64)
	noCA := options("no-ca", "1", Always)
	for range 20 {
		_, _, err = c.Get(ts.URL, wrongChecksum)
		require.ErrorContains(t, err, "does not match")
		_, _, err = c.Get(ts.URL, noCA)
		require.ErrorContains(t, err, "certificate")
		skipRetryDelay(c)
	}

	// Both the cached version and a new pull still work for the good config.
	_, _, err = c.Get(ts.URL, good("1"))
	require.NoError(t, err)
	_, _, err = c.Get(ts.URL, good("2"))
	require.NoError(t, err)
}

func TestFailedDownloadIsSharedUntilRetry(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	ts.status.Store(http.StatusForbidden)
	c := newTestCache(t)

	for i := range 11 {
		_, _, err := c.Get(ts.URL, options(fmt.Sprintf("policy-%d", i), "1", Unspecified))
		require.ErrorContains(t, err, "status code 403")
	}
	require.EqualValues(t, 1, ts.requests.Load())

	// The module recovers with the first retry after the source is fixed.
	ts.status.Store(0)
	skipRetryDelay(c)
	_, _, err := c.Get(ts.URL, options("policy-0", "1", Unspecified))
	require.NoError(t, err)
	require.EqualValues(t, 2, ts.requests.Load())
	require.Empty(t, c.failures)
}

func TestRetryDelay(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	ts.status.Store(http.StatusForbidden)
	c := newTestCache(t)

	want := []time.Duration{10, 20, 40, 80, 160, 300, 300}
	for _, seconds := range want {
		before := time.Now()
		_, _, err := c.Get(ts.URL, options("policy", "1", Unspecified))
		require.Error(t, err)
		f := c.failures[fetchKey(ts.URL, &GetOptions{})]
		require.Equal(t, seconds*time.Second, f.delay)
		require.False(t, f.retryAt.Before(before.Add(f.delay)))
		skipRetryDelay(c)
	}
}

func TestLastVersionIsUsedDuringOutage(t *testing.T) {
	cases := []struct {
		name         string
		fail         func(*moduleServer)
		wantFallback bool
	}{
		{name: "server error", fail: func(s *moduleServer) { s.status.Store(503) }, wantFallback: true},
		{name: "too many requests", fail: func(s *moduleServer) { s.status.Store(429) }, wantFallback: true},
		{name: "connection refused", fail: func(s *moduleServer) { s.Close() }, wantFallback: true},
		{name: "unauthorized", fail: func(s *moduleServer) { s.status.Store(401) }},
		{name: "forbidden", fail: func(s *moduleServer) { s.status.Store(403) }},
		{name: "not found", fail: func(s *moduleServer) { s.status.Store(404) }},
		{name: "invalid module", fail: func(s *moduleServer) { s.invalid.Store(true) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newModuleServer(t, httptest.NewServer)
			c := newTestCache(t)
			_, first, err := c.Get(ts.URL, options("policy", "1", Always))
			require.NoError(t, err)

			ts.version.Store(1)
			tc.fail(ts)
			// The second request reuses the failed download of the first one.
			for range 2 {
				_, got, err := c.Get(ts.URL, options("policy", "2", Always))
				if tc.wantFallback {
					require.NoError(t, err)
					require.Equal(t, first, got)
				} else {
					require.Error(t, err)
				}
			}
		})
	}

	t.Run("new version after recovery", func(t *testing.T) {
		ts := newModuleServer(t, httptest.NewServer)
		c := newTestCache(t)
		_, first, err := c.Get(ts.URL, options("policy", "1", Always))
		require.NoError(t, err)

		ts.version.Store(1)
		ts.status.Store(503)
		_, _, err = c.Get(ts.URL, options("policy", "2", Always))
		require.NoError(t, err)

		ts.status.Store(0)
		skipRetryDelay(c)
		_, got, err := c.Get(ts.URL, options("policy", "2", Always))
		require.NoError(t, err)
		require.NotEqual(t, first, got)
	})

	t.Run("no fallback after the source refused the module", func(t *testing.T) {
		ts := newModuleServer(t, httptest.NewServer)
		c := newTestCache(t)
		_, _, err := c.Get(ts.URL, options("policy", "1", Always))
		require.NoError(t, err)

		ts.status.Store(403)
		_, _, err = c.Get(ts.URL, options("policy", "2", Always))
		require.Error(t, err)

		ts.status.Store(503)
		skipRetryDelay(c)
		_, _, err = c.Get(ts.URL, options("policy", "2", Always))
		require.ErrorContains(t, err, "503")
	})
}

func TestPrivateImageDuringOutage(t *testing.T) {
	const user, password = "user", "password"
	var (
		status       atomic.Int32
		authRequired atomic.Bool
	)
	reg := registry.New()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s := int(status.Load()); s != 0 {
			w.WriteHeader(s)
			return
		}
		// The test images are pushed without credentials.
		if u, p, _ := r.BasicAuth(); authRequired.Load() && (u != user || p != password) {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		reg.ServeHTTP(w, r)
	}))
	defer ts.Close()
	host := strings.TrimPrefix(ts.URL, "http://")
	setupOCIRegistry(t, host)
	authRequired.Store(true)

	image := "oci://" + host + "/test/valid/docker:v0.1.0"
	withSecret := func(resource, version, password string) *GetOptions {
		o := options(resource, version, Always)
		auth := base64.StdEncoding.EncodeToString([]byte(user + ":" + password))
		o.PullSecret = fmt.Appendf(nil, `{"auths":{%q:{"auth":%q}}}`, host, auth)
		return o
	}

	c := newTestCache(t)
	c.InsecureRegistries.Insert("*")
	_, first, err := c.Get(image, withSecret("team-a", "1", password))
	require.NoError(t, err)

	// 429 is used as the outage because the registry client retries 5xx for several seconds.
	status.Store(http.StatusTooManyRequests)
	_, got, err := c.Get(image, withSecret("team-a", "2", password))
	require.NoError(t, err)
	require.Equal(t, first, got)

	// The outage must not revoke the permission of the version that's already in use.
	_, _, err = c.Get(image, withSecret("team-a", "1", password))
	require.NoError(t, err)

	// A secret that never gave access must not get the cached image.
	_, _, err = c.Get(image, withSecret("team-b", "1", "wrong"))
	require.Error(t, err)

	status.Store(0)
	_, _, err = c.Get(image, withSecret("team-c", "1", "wrong"))
	require.Error(t, err)
	skipRetryDelay(c)
	_, _, err = c.Get(image, withSecret("team-b", "1", "wrong"))
	require.ErrorContains(t, err, "401")
	// The wrong secrets don't affect the good one.
	_, _, err = c.Get(image, withSecret("team-a", "3", password))
	require.NoError(t, err)

	// Once the registry refuses the secret, a later outage must not bring the image back.
	status.Store(http.StatusUnauthorized)
	skipRetryDelay(c)
	_, _, err = c.Get(image, withSecret("team-a", "4", password))
	require.ErrorContains(t, err, "401")
	status.Store(http.StatusTooManyRequests)
	skipRetryDelay(c)
	_, _, err = c.Get(image, withSecret("team-a", "4", password))
	require.Error(t, err)
}

func TestConcurrentRequestsShareDownload(t *testing.T) {
	const callers = 10
	ts := newModuleServer(t, func(h http.Handler) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(200 * time.Millisecond)
			h.ServeHTTP(w, r)
		}))
	})
	c := newTestCache(t)

	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			_, _, err := c.Get(ts.URL, options(fmt.Sprintf("policy-%d", i), "1", Always))
			if err != nil {
				t.Errorf("policy-%d: %v", i, err)
			}
		})
	}
	wg.Wait()
	require.EqualValues(t, 1, ts.requests.Load())

	// Every caller is recorded, so none of them pulls again.
	for i := range callers {
		_, _, err := c.Get(ts.URL, options(fmt.Sprintf("policy-%d", i), "1", Always))
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, ts.requests.Load())
}

func TestPurgeKeepsNewerVersion(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	c := newTestCache(t)
	_, _, err := c.Get(ts.URL, options("policy", "1", Always))
	require.NoError(t, err)
	ts.version.Store(1)
	_, _, err = c.Get(ts.URL, options("policy", "2", Always))
	require.NoError(t, err)

	key := fetchKey(ts.URL, &GetOptions{})
	current := c.checksums[key].checksum
	for k, m := range c.modules {
		if k.checksum != current {
			m.last = time.Now().Add(-2 * DefaultModuleExpiry)
		}
	}
	c.PurgeInterval = 10 * time.Millisecond
	go c.purge(t.Context())
	require.Eventually(t, func() bool {
		c.mux.Lock()
		defer c.mux.Unlock()
		return len(c.modules) == 1
	}, 5*time.Second, 10*time.Millisecond)

	c.mux.Lock()
	defer c.mux.Unlock()
	require.NotNil(t, c.checksums[key])
	require.Equal(t, current, c.checksums[key].checksum)
}

func TestPermissionSurvivesOutage(t *testing.T) {
	outage := &url.Error{Op: "Get", URL: "https://example.com", Err: errors.New("connection refused")}
	refused := &statusError{code: http.StatusUnauthorized}
	image := &url.URL{Scheme: "oci", Host: "example.com", Path: "/test:v1"}
	entry := func(err error) *permissionCacheEntry {
		return &permissionCacheEntry{image: image, fetcherOption: &ImageFetcherOption{}, checkError: err}
	}
	p := newPermissionCache(permissionCacheOptions{}, logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo))
	key := entry(nil).key()
	checkError := func() error {
		e, ok := p.getForTest(key)
		require.True(t, ok)
		return e.checkError
	}

	p.Put(entry(nil))
	p.Put(entry(outage))
	require.NoError(t, checkError())
	rechecked := p.cache[key].copy()
	rechecked.checkError = outage
	p.updateRecheckedPermission(rechecked, rechecked.lastCheck)
	require.NoError(t, checkError())

	p.Put(entry(refused))
	require.ErrorIs(t, checkError(), error(refused))
	// It's refused, so an outage doesn't change that, and it's not rechecked before the expiry.
	require.Empty(t, p.pruneExpiredAndGetEntriesToRecheck())

	// Without an earlier answer from the registry, the permission is rechecked right away.
	p.deleteForTest(key)
	p.Put(entry(outage))
	require.Len(t, p.pruneExpiredAndGetEntriesToRecheck(), 1)
}

func TestServingURLDependsOnConfig(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	s := NewHTTPServerWithFileCache(
		ServerOptions{Salt: []byte("salt")},
		CacheOptions{CacheDir: t.TempDir()},
		"envoy-gateway-system", "", logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo))

	unpinned, checksum, err := s.Get(ts.URL, options("policy-1", "1", Unspecified))
	require.NoError(t, err)
	same, _, err := s.Get(ts.URL, options("policy-2", "1", Unspecified))
	require.NoError(t, err)
	require.Equal(t, unpinned, same)

	o := options("policy-3", "1", Unspecified)
	o.Checksum = checksum
	pinned, _, err := s.Get(ts.URL, o)
	require.NoError(t, err)
	require.NotEqual(t, unpinned, pinned)
}
