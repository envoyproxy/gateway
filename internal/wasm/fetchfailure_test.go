// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package wasm

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/logging"
)

// moduleServer serves a Wasm module that changes with version, or fails with status.
type moduleServer struct {
	*httptest.Server
	version     atomic.Int32
	status      atomic.Int32
	invalid     atomic.Bool
	interrupted atomic.Bool
	requests    atomic.Int32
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
			// A gzip file that ends too early is a broken module, not a broken connection.
			_, _ = w.Write([]byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0})
		case s.interrupted.Load():
			// The connection is closed before the whole body is sent.
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write(wasmHeader)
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
		{name: "connection broken during download", fail: func(s *moduleServer) { s.interrupted.Store(true) }, wantFallback: true},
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

func TestInterruptedImageDownloadIsTransient(t *testing.T) {
	var interruptedPath atomic.Value
	interruptedPath.Store("none")
	reg := registry.New()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, interruptedPath.Load().(string)) {
			// Close the connection before the whole body is sent.
			full := httptest.NewRecorder()
			reg.ServeHTTP(full, r)
			maps.Copy(w.Header(), full.Header())
			w.Header().Set("Content-Length", strconv.Itoa(full.Body.Len()))
			_, _ = w.Write(full.Body.Bytes()[:full.Body.Len()/2])
			return
		}
		reg.ServeHTTP(w, r)
	}))
	defer ts.Close()
	host := strings.TrimPrefix(ts.URL, "http://")
	setupOCIRegistry(t, host)

	for _, path := range []string{"/manifests/", "/blobs/"} {
		t.Run(path, func(t *testing.T) {
			interruptedPath.Store(path)
			c := newTestCache(t)
			c.InsecureRegistries.Insert("*")
			_, _, err := c.Get("oci://"+host+"/test/valid/docker:v0.1.0", options("policy", "1", Always))
			require.Error(t, err)
			require.True(t, isTransient(err), err)
		})
	}
}

func TestEditedPolicyIsRetriedNow(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	ts.status.Store(http.StatusNotFound)
	c := newTestCache(t)
	get := func(resource, version string, generation int64) error {
		o := options(resource, version, Unspecified)
		o.ResourceGeneration = generation
		_, _, err := c.Get(ts.URL, o)
		return err
	}

	require.Error(t, get("policy-1", "1", 1))
	require.Error(t, get("policy-2", "1", 1))
	// Writing the error to the status changes the resource version, but it isn't an edit.
	require.Error(t, get("policy-1", "2", 1))
	require.EqualValues(t, 1, ts.requests.Load())

	// An edit is retried once.
	require.Error(t, get("policy-1", "3", 2))
	require.Error(t, get("policy-1", "4", 2))
	require.EqualValues(t, 2, ts.requests.Load())

	ts.status.Store(0)
	require.Error(t, get("policy-1", "4", 2))
	require.NoError(t, get("policy-2", "2", 2))
	require.NoError(t, get("policy-1", "4", 2))
	require.EqualValues(t, 3, ts.requests.Load())
}

func TestCurrentVersionIsKeptWhenConfigChanges(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	c := newTestCache(t)
	get := func(resource, version, secret string, policy PullPolicy) (string, error) {
		o := options(resource, version, policy)
		o.PullSecret = []byte(secret)
		_, checksum, err := c.Get(ts.URL, o)
		return checksum, err
	}
	first, err := get("if-not-present", "1", "old", IfNotPresent)
	require.NoError(t, err)
	_, err = get("always", "1", "old", Always)
	require.NoError(t, err)
	require.EqualValues(t, 2, ts.requests.Load())

	// The version in use doesn't change, even if the source has a new one or is down.
	ts.version.Store(1)
	for _, status := range []int32{0, 503} {
		ts.status.Store(status)
		for _, secret := range []string{"new", "newer"} {
			got, err := get("if-not-present", "2", secret, IfNotPresent)
			require.NoError(t, err)
			require.Equal(t, first, got)
			got, err = get("always", "1", secret, Always)
			require.NoError(t, err)
			require.Equal(t, first, got)
		}
	}
	require.EqualValues(t, 2, ts.requests.Load())

	// Another resource has never used that version, so it has to download the module.
	_, err = get("other", "1", "new", IfNotPresent)
	require.ErrorContains(t, err, "503")
	// An edited resource pulls the new version if the policy is Always.
	ts.status.Store(0)
	got, err := get("always", "2", "newer", Always)
	require.NoError(t, err)
	require.NotEqual(t, first, got)
}

func TestRemovingPinKeepsVersion(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	c := newTestCache(t)
	get := func(version, pin string) string {
		o := options("policy", version, IfNotPresent)
		o.Checksum = pin
		_, checksum, err := c.Get(ts.URL, o)
		require.NoError(t, err)
		return checksum
	}
	first := get("1", "")

	ts.version.Store(1)
	second := fmt.Sprintf("%x", sha256.Sum256(append(slices.Clone(wasmHeader), 1)))
	require.NotEqual(t, first, second)
	require.Equal(t, second, get("2", second))
	// The first version is still cached, but the policy must not go back to it.
	require.Equal(t, second, get("3", ""))
}

func TestRecreatedPolicyIsRetriedNow(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	ts.status.Store(http.StatusNotFound)
	c := newTestCache(t)
	get := func(uid types.UID) error {
		o := options("policy", "1", Unspecified)
		o.ResourceUID, o.ResourceGeneration = uid, 1
		_, _, err := c.Get(ts.URL, o)
		return err
	}
	require.Error(t, get("old"))
	ts.status.Store(0)
	require.Error(t, get("old"))
	require.NoError(t, get("new"))
}

func TestOutageAfterConfigChange(t *testing.T) {
	// Both policies use the same version, then the secret of the first one is rotated.
	setup := func(t *testing.T) (ts *moduleServer, get func(resource, version, secret, pin string) (string, error), first string) {
		ts = newModuleServer(t, httptest.NewServer)
		c := newTestCache(t)
		get = func(resource, version, secret, pin string) (string, error) {
			skipRetryDelay(c)
			o := options(resource, version, Always)
			o.PullSecret, o.Checksum = []byte(secret), pin
			_, checksum, err := c.Get(ts.URL, o)
			return checksum, err
		}
		first, err := get("rotated", "1", "old", "")
		require.NoError(t, err)
		_, err = get("other", "1", "old", "")
		require.NoError(t, err)
		return ts, get, first
	}

	t.Run("version in use is kept", func(t *testing.T) {
		ts, get, first := setup(t)
		ts.status.Store(503)
		got, err := get("rotated", "2", "new", "")
		require.NoError(t, err)
		require.Equal(t, first, got)
		// A policy that never used the module doesn't get it.
		_, err = get("stranger", "1", "new", "")
		require.ErrorContains(t, err, "503")
	})

	t.Run("refused with the new config", func(t *testing.T) {
		ts, get, first := setup(t)
		ts.status.Store(403)
		_, err := get("rotated", "2", "new", "")
		require.ErrorContains(t, err, "403")
		ts.status.Store(503)
		_, err = get("rotated", "2", "new", "")
		require.ErrorContains(t, err, "503")
		// The policy with the old secret isn't affected.
		got, err := get("other", "2", "old", "")
		require.NoError(t, err)
		require.Equal(t, first, got)
	})

	t.Run("pinned to another version", func(t *testing.T) {
		ts, get, _ := setup(t)
		ts.status.Store(503)
		_, err := get("rotated", "2", "old", strings.Repeat("a", 64))
		require.ErrorContains(t, err, "503")
	})
}

func TestCertificateErrorIsReported(t *testing.T) {
	module := newModuleServer(t, httptest.NewTLSServer)
	reg := httptest.NewTLSServer(registry.New())
	defer reg.Close()

	t.Run("http", func(t *testing.T) {
		c := newTestCache(t)
		o := options("policy", "1", Always)
		o.CACert = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: module.Certificate().Raw})
		_, _, err := c.Get(module.URL, o)
		require.NoError(t, err)

		// The CA is removed, so the policy must not silently stay on the old version.
		for range 2 {
			_, _, err = c.Get(module.URL, options("policy", "2", Always))
			require.ErrorContains(t, err, "certificate")
		}
	})

	t.Run("oci", func(t *testing.T) {
		c := newTestCache(t)
		_, _, err := c.Get("oci://"+strings.TrimPrefix(reg.URL, "https://")+"/test:v1", options("policy", "1", Always))
		require.ErrorContains(t, err, "certificate")
		require.False(t, isTransient(err), err)
	})
}

func TestFullCacheIsReported(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	c := newTestCache(t)
	c.MaxCacheSize = len(wasmHeader) + 1
	_, first, err := c.Get(ts.URL, options("policy", "1", Always))
	require.NoError(t, err)

	// The same version doesn't need more space.
	_, _, err = c.Get(ts.URL, options("policy", "2", Always))
	require.NoError(t, err)

	ts.version.Store(1)
	_, _, err = c.Get(ts.URL, options("policy", "3", Always))
	require.ErrorIs(t, err, errCacheFull)

	// The source didn't refuse the module, so an outage still falls back to the last version.
	ts.status.Store(503)
	skipRetryDelay(c)
	_, got, err := c.Get(ts.URL, options("policy", "3", Always))
	require.NoError(t, err)
	require.Equal(t, first, got)
}

func TestServingURLDependsOnVersion(t *testing.T) {
	ts := newModuleServer(t, httptest.NewServer)
	s := NewHTTPServerWithFileCache(
		ServerOptions{Salt: []byte("salt")},
		CacheOptions{CacheDir: t.TempDir()},
		"envoy-gateway-system", "", logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo))

	first, _, err := s.Get(ts.URL, options("policy", "1", Always))
	require.NoError(t, err)

	rotated := options("policy", "1", Always)
	rotated.PullSecret = []byte("new")
	same, _, err := s.Get(ts.URL, rotated)
	require.NoError(t, err)
	require.Equal(t, first, same)

	ts.version.Store(1)
	second, _, err := s.Get(ts.URL, options("policy", "2", Always))
	require.NoError(t, err)
	require.NotEqual(t, first, second)
}
