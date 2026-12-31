// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

// Copyright Istio Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package wasm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"golang.org/x/sync/singleflight"
	"k8s.io/apimachinery/pkg/util/sets"

	"github.com/envoyproxy/gateway/internal/logging"
)

const (
	// oci URL prefix
	ociURLPrefix = "oci://"
	// sha256 scheme prefix
	sha256SchemePrefix = "sha256:"
)

// Cache models a Wasm module cache.
type Cache interface {
	Get(downloadURL string, opts *GetOptions) (url, checksum string, err error)
	Start(ctx context.Context)
}

// localFileCache for downloaded Wasm modules. It stores the Wasm module as local files.
type localFileCache struct {
	// Map from Wasm module key to cache entry.
	modules map[moduleKey]*cacheEntry
	// Map from fetchKey to the checksum of the last downloaded version.
	checksums map[string]*checksumEntry
	// Map from resource name to the config that its current version was downloaded with.
	resourceConfigs map[string]resourceConfig
	// Map from fetchKey to the last failed download.
	failures map[string]*fetchFailure
	// downloads makes concurrent requests with the same fetchKey share one download.
	downloads singleflight.Group
	// The delay before a failed download is retried. It doubles after each failure.
	minRetryDelay, maxRetryDelay time.Duration
	// http fetcher fetches Wasm module with HTTP get.
	httpFetcher *HTTPFetcher

	// mux is needed because stale Wasm module files will be purged periodically.
	mux sync.Mutex

	// option sets for configuring the cache.
	CacheOptions

	// permissionCheckCache is the cache for permission check for private OCI images.
	// The permission check is run periodically by a background goroutine and the result is cached.
	permissionCheckCache *permissionCache

	// logger
	logger logging.Logger
}

func (c *localFileCache) Start(ctx context.Context) {
	c.permissionCheckCache.Start(ctx)
	go c.purge(ctx)
}

var _ Cache = &localFileCache{}

type checksumEntry struct {
	checksum string
	// Keeps the resource version per each resource for dealing with multiple resources which pointing the same image.
	resourceVersionByResource map[string]string
	// refused is true if the source refused the last download, for example because the
	// pull secret was revoked. The cached version must not be used as a fallback then.
	refused bool
}

// resourceConfig identifies the download config of a resource.
type resourceConfig struct {
	downloadURL string
	fetchKey    string
}

// moduleKey is a unique identifier for a Wasm module consisting of the name and checksum.
type moduleKey struct {
	// Identifier for the wasm module.
	// If the wasm module is an HTTP URL, it is the original download URL.
	// e.g.  http://example.com/test.wasm
	// If the wasm module is an OCI image, it should be the image name without tag or digest.
	// e.g.  oci://docker.io/test
	name string
	// sha256 checksum of the wasm file or the image.
	// Note that the checksum is different from the checksum of the wasm file if
	// the module is extracted from an OCI image.
	checksum string
}

type cacheKey struct {
	moduleKey
	// fetchKey identifies the URL together with the config used to download it.
	fetchKey string
	// URL to download the wasm module.
	// e.g. http://example.com/test.wasm or oci://docker.io/test:v1.0.0
	downloadURL string
	// Resource name of the wasm module. This should be a fully-qualified name.
	// e.g. "envoyextensionpolicy/envoy-gateway/policy-for-gateway/wasm/0"
	resourceName string
	// Resource version of EnvoyExtensionPolicy resource. Even though PullPolicy is Always,
	// if there is no change of resource state, a cached entry is used instead of pulling newly.
	resourceVersion string
	// Revision of the EnvoyExtensionPolicy resource. Unlike the resource version, it
	// doesn't change when the status is updated.
	resourceRevision resourceRevision
}

// cacheEntry contains information about a Wasm module cache entry.
type cacheEntry struct {
	// File path to the downloaded wasm modules.
	modulePath string
	// Last time that this local Wasm module is referenced.
	last time.Time
	// set of fetchKeys referencing this entry
	referencingKeys sets.Set[string]
	// isPrivate is true if the module is from a private registry.
	isPrivate bool
	// checksum is the sha256 checksum of the module.
	// It is different from the checksum of the image if the module is from an OCI image.
	checksum string
	// size is the size of the module.
	size int
}

// newLocalFileCache create a new Wasm module cache which downloads and stores Wasm module files locally.
func newLocalFileCache(options CacheOptions, logger logging.Logger) *localFileCache {
	options = options.sanitize()
	cache := &localFileCache{
		httpFetcher:     NewHTTPFetcher(options.HTTPRequestTimeout, options.HTTPRequestMaxRetries, logger),
		modules:         make(map[moduleKey]*cacheEntry),
		checksums:       make(map[string]*checksumEntry),
		resourceConfigs: make(map[string]resourceConfig),
		failures:        make(map[string]*fetchFailure),
		permissionCheckCache: newPermissionCache(
			permissionCacheOptions{},
			logger),
		CacheOptions:  options,
		minRetryDelay: defaultMinRetryDelay,
		maxRetryDelay: defaultMaxRetryDelay,
		logger:        logger,
	}

	return cache
}

func moduleNameFromURL(fullURLStr string) string {
	if strings.HasPrefix(fullURLStr, ociURLPrefix) {
		if tag, err := name.ParseReference(fullURLStr[len(ociURLPrefix):]); err == nil {
			// remove tag or sha
			return ociURLPrefix + tag.Context().Name()
		}
	}
	return fullURLStr
}

func getModulePath(baseDir string, mkey moduleKey) (string, error) {
	// Use sha256 checksum as the name of the module.
	sha := sha256.Sum256([]byte(mkey.name))
	hashedName := hex.EncodeToString(sha[:])
	moduleDir := filepath.Join(baseDir, hashedName)
	if err := os.Mkdir(moduleDir, 0o755); err != nil && !os.IsExist(err) {
		return "", err
	}
	return filepath.Join(moduleDir, fmt.Sprintf("%s.wasm", mkey.checksum)), nil
}

// Get returns path the local Wasm module file and its checksum.
func (c *localFileCache) Get(downloadURL string, opts *GetOptions) (localFile, checksum string, err error) {
	// If the checksum is not provided, try to extract it from the OCI image URL.
	originalChecksum := opts.Checksum
	if len(opts.Checksum) == 0 && strings.HasPrefix(downloadURL, ociURLPrefix) {
		if d, err := name.NewDigest(downloadURL[len(ociURLPrefix):]); err == nil {
			// If there is no checksum and the digest is suffixed in URL, use the digest.
			dstr := d.DigestStr()
			if strings.HasPrefix(dstr, sha256SchemePrefix) {
				originalChecksum = dstr[len(sha256SchemePrefix):]
			}
		}
	}

	// Construct Wasm cache key with downloading URL and provided checksum of the module.
	key := cacheKey{
		fetchKey:    fetchKey(downloadURL, opts),
		downloadURL: downloadURL,
		moduleKey: moduleKey{
			name:     moduleNameFromURL(downloadURL),
			checksum: originalChecksum,
		},
		resourceName:     opts.ResourceName,
		resourceVersion:  opts.ResourceVersion,
		resourceRevision: resourceRevision{uid: opts.ResourceUID, generation: opts.ResourceGeneration},
	}

	entry, err := c.getOrFetch(&key, opts)
	if err != nil {
		return "", "", err
	}

	return entry.modulePath, entry.checksum, err
}

func (c *localFileCache) getOrFetch(key *cacheKey, opts *GetOptions) (*cacheEntry, error) {
	u, err := url.Parse(key.downloadURL)
	if err != nil {
		return nil, fmt.Errorf("fail to parse Wasm module fetch url: %s, error: %w", key.downloadURL, err)
	}

	// First check if the cache entry is already downloaded and policy does not require pulling always.
	if ce := c.getEntry(key, opts.PullPolicy, u); ce != nil {
		return c.checkAccess(ce, u, opts)
	}

	// Fetch the image now as it is not available in cache.
	result, err, _ := c.downloads.Do(key.fetchKey, func() (any, error) {
		return c.fetchUnlessDelayed(key, u, opts)
	})
	if err != nil {
		c.recordFailure(key, err)
		// Keep using the last downloaded version during an outage. It was downloaded with the
		// same config or already used by this resource, so nobody gets access to a new module.
		if isTransient(err) {
			if ce := c.lastVersion(key); ce != nil {
				c.logger.Error(err, "failed to pull the Wasm module, using the last downloaded version", "resource", key.resourceName)
				return c.checkAccess(ce, u, opts)
			}
		}
		return nil, err
	}

	// The download may have been started by another resource, so record this one too.
	fetched := result.(*fetchedModule)
	c.recordResourceVersion(key, fetched.checksum)
	return fetched.entry, nil
}

// checkAccess returns the cached module if the pull secret still gives access to it.
func (c *localFileCache) checkAccess(ce *cacheEntry, u *url.URL, opts *GetOptions) (*cacheEntry, error) {
	// We still need to check if the pull secret is correct if it is a private OCI image.
	if u.Scheme == "oci" && ce.isPrivate {
		ctx, cancel := context.WithTimeout(context.Background(), pullTimeout(opts))
		defer cancel()
		if _, err := c.permissionCheckCache.IsAllowed(ctx, u, opts.PullSecret, c.allowInsecure(u.Host), opts.CACert); err != nil {
			return nil, err
		}
	}
	return ce, nil
}

func pullTimeout(opts *GetOptions) time.Duration {
	if opts.RequestTimeout != 0 {
		return opts.RequestTimeout
	}
	return DefaultPullTimeout
}

// fetchedModule is a downloaded module and the checksum used to look it up.
type fetchedModule struct {
	entry    *cacheEntry
	checksum string
}

// fetchUnlessDelayed downloads the module. If the last download failed and it's too
// early to retry, it returns the error of that download instead.
func (c *localFileCache) fetchUnlessDelayed(key *cacheKey, u *url.URL, opts *GetOptions) (*fetchedModule, error) {
	c.mux.Lock()
	failure := c.failures[key.fetchKey]
	blocked := failure != nil && failure.blocks(key)
	c.mux.Unlock()
	if blocked {
		return nil, failure.err
	}

	// fetch sets the checksum of the key, so give it a copy.
	fetched := *key
	entry, err := c.fetch(&fetched, u, opts)

	c.mux.Lock()
	defer c.mux.Unlock()
	if err == nil {
		delete(c.failures, key.fetchKey)
		return &fetchedModule{entry: entry, checksum: fetched.checksum}, nil
	}

	delay, revisions := c.minRetryDelay, map[string]resourceRevision{}
	if failure != nil {
		delay = min(2*failure.delay, c.maxRetryDelay)
		revisions = failure.revisions
	}
	c.failures[key.fetchKey] = &fetchFailure{
		err:       err,
		delay:     delay,
		retryAt:   time.Now().Add(delay),
		revisions: revisions,
	}
	if ce := c.checksums[key.fetchKey]; ce != nil && isRefusal(err) {
		ce.refused = true
	}
	return nil, err
}

// recordFailure remembers which revision of the resource received the last failure.
// If the source refused the module, the resource also loses the version it got with an
// earlier config, so that a later outage doesn't bring it back.
func (c *localFileCache) recordFailure(key *cacheKey, err error) {
	c.mux.Lock()
	defer c.mux.Unlock()
	if f := c.failures[key.fetchKey]; f != nil {
		f.revisions[key.resourceName] = key.resourceRevision
	}
	if isRefusal(err) {
		delete(c.resourceConfigs, key.resourceName)
	}
}

// lastVersion returns the version to use during an outage, or nil if there is none, the source
// has refused the module since, or the resource is now pinned to another version.
func (c *localFileCache) lastVersion(key *cacheKey) *cacheEntry {
	c.mux.Lock()
	defer c.mux.Unlock()

	last := c.currentVersion(key)
	if last == nil || last.refused {
		return nil
	}
	if key.checksum != "" && key.checksum != last.checksum {
		return nil
	}
	ce := c.modules[moduleKey{name: key.name, checksum: last.checksum}]
	if ce != nil {
		ce.last = time.Now()
	}
	return ce
}

// recordResourceVersion marks the version with the given checksum as pulled for the resource.
func (c *localFileCache) recordResourceVersion(key *cacheKey, checksum string) {
	c.mux.Lock()
	defer c.mux.Unlock()
	if ce := c.checksums[key.fetchKey]; ce != nil && ce.checksum == checksum {
		ce.resourceVersionByResource[key.resourceName] = key.resourceVersion
		c.resourceConfigs[key.resourceName] = resourceConfig{downloadURL: key.downloadURL, fetchKey: key.fetchKey}
	}
}

// fetch downloads the module and adds it to the cache.
func (c *localFileCache) fetch(key *cacheKey, u *url.URL, opts *GetOptions) (*cacheEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pullTimeout(opts))
	defer cancel()

	var (
		insecure           = c.allowInsecure(u.Host)
		isPrivate          bool
		err                error
		b                  []byte // Byte array of Wasm binary.
		dChecksum          string // Hex-Encoded sha256 checksum of binary.
		imageBinaryFetcher func() ([]byte, error)
	)

	switch u.Scheme {
	case "http", "https":
		// Download the Wasm module with http fetcher.
		b, err = c.httpFetcher.Fetch(ctx, key.downloadURL, insecure, opts.CACert)
		if err != nil {
			wasmRemoteFetchTotal.WithFailure(reasonDownloadError).Increment()
			return nil, err
		}

		// Get sha256 checksum and check if it is the same as the provided one.
		sha := sha256.Sum256(b)
		dChecksum = hex.EncodeToString(sha[:])
	case "oci":
		if len(opts.PullSecret) > 0 {
			isPrivate = true
		}

		imageBinaryFetcher, dChecksum, err = c.prepareFetch(ctx, u, insecure, opts.PullSecret, opts.CACert)

		if isPrivate {
			e := &permissionCacheEntry{
				image: u,
				fetcherOption: &ImageFetcherOption{
					Insecure:   insecure,
					PullSecret: opts.PullSecret,
					CACert:     opts.CACert,
				},
				lastCheck:  time.Now(),
				lastAccess: time.Now(),
				checkError: err,
			}
			c.permissionCheckCache.Put(e)
		}

		if err != nil {
			wasmRemoteFetchTotal.WithFailure(reasonManifestError).Increment()
			return nil, fmt.Errorf("could not fetch Wasm OCI image: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported Wasm module downloading URL scheme: %v", u.Scheme)
	}

	// If the checksum is provided, check if it matches the downloaded binary.
	if key.checksum != "" {
		if dChecksum != key.checksum {
			wasmRemoteFetchTotal.WithFailure(reasonChecksumMismatch).Increment()
			return nil, fmt.Errorf("module downloaded from %v has checksum %v, which does not match: %v", key.downloadURL, dChecksum, key.checksum)
		}
	} else {
		// Update the checksum with the one from the downloaded binary.
		key.checksum = dChecksum
	}

	if imageBinaryFetcher != nil {
		b, err = imageBinaryFetcher()
		if err != nil {
			wasmRemoteFetchTotal.WithFailure(reasonDownloadError).Increment()
			return nil, fmt.Errorf("could not fetch Wasm binary: %w", err)
		}
	}

	if !isValidWasmBinary(b) {
		wasmRemoteFetchTotal.WithFailure(reasonFetchError).Increment()
		return nil, fmt.Errorf("fetched Wasm binary from %s is invalid", key.downloadURL)
	}

	wasmRemoteFetchTotal.WithSuccess().Increment()

	return c.addEntry(key, b, isPrivate)
}

// prepareFetch won't fetch the binary, but it will prepare the binaryFetcher and actualDigest.
func (c *localFileCache) prepareFetch(
	ctx context.Context,
	url *url.URL,
	insecure bool,
	pullSecret []byte,
	caCert []byte,
) (binaryFetcher func() ([]byte, error), actualDigest string, err error) {
	imgFetcherOps := ImageFetcherOption{
		Insecure: insecure,
		CACert:   caCert,
	}
	if len(pullSecret) > 0 {
		imgFetcherOps.PullSecret = pullSecret
	}
	fetcher, err := NewImageFetcher(ctx, imgFetcherOps, c.logger)
	if err != nil {
		return nil, "", err
	}
	if binaryFetcher, actualDigest, err = fetcher.PrepareFetch(url.Host + url.Path); err != nil {
		return nil, "", err
	}
	return binaryFetcher, actualDigest, nil
}

func (c *localFileCache) updateChecksum(key *cacheKey) {
	ce := c.checksums[key.fetchKey]
	if ce == nil {
		ce = new(checksumEntry)
		ce.resourceVersionByResource = make(map[string]string)
		c.checksums[key.fetchKey] = ce
	}
	ce.checksum = key.checksum
	ce.resourceVersionByResource[key.resourceName] = key.resourceVersion
	c.resourceConfigs[key.resourceName] = resourceConfig{downloadURL: key.downloadURL, fetchKey: key.fetchKey}
}

// currentVersion returns the version the resource already uses for the same URL, even if its
// config has changed since, for example because the pull secret was rotated. This comes first
// because the version downloaded with the new config may be older. A resource that has no
// version yet gets the one downloaded with the same config, or nil if there is none.
func (c *localFileCache) currentVersion(key *cacheKey) *checksumEntry {
	if last, ok := c.resourceConfigs[key.resourceName]; ok && last.downloadURL == key.downloadURL {
		if ce := c.checksums[last.fetchKey]; ce != nil {
			return ce
		}
	}
	return c.checksums[key.fetchKey]
}

// updateDownloadedChecksum updates the checksum after a successful download.
func (c *localFileCache) updateDownloadedChecksum(key *cacheKey) {
	c.updateChecksum(key)
	c.checksums[key.fetchKey].refused = false
}

// addEntry adds a wasmModule to cache with cacheKey, writes the module to the local file system,
// and returns the created entry.
func (c *localFileCache) addEntry(key *cacheKey, wasmModule []byte, isPrivate bool) (*cacheEntry, error) {
	c.mux.Lock()
	defer c.mux.Unlock()

	// Check if the module has already been added. If so, avoid writing the file again.
	if ce, ok := c.modules[key.moduleKey]; ok {
		// Update last touched time.
		ce.last = time.Now()
		ce.referencingKeys.Insert(key.fetchKey)
		c.updateDownloadedChecksum(key)
		return ce, nil
	}

	// Check if the cache size exceeds the limit.
	if c.size()+len(wasmModule) > c.MaxCacheSize {
		return nil, fmt.Errorf("%w: %d", errCacheFull, c.MaxCacheSize)
	}

	modulePath, err := getModulePath(c.CacheDir, key.moduleKey)
	if err != nil {
		return nil, &storageError{err}
	}
	// Materialize the Wasm module into a local file. Use checksum as name of the module.
	if err := os.WriteFile(modulePath, wasmModule, 0o600); err != nil {
		return nil, &storageError{err}
	}

	// Calculate the checksum of the wasm module. It is different from the checksum of the image.
	wasmChecksum := strings.ToLower(fmt.Sprintf("%x", sha256.Sum256(wasmModule)))
	ce := cacheEntry{
		modulePath:      modulePath,
		last:            time.Now(),
		referencingKeys: sets.New[string](),
		isPrivate:       isPrivate,
		checksum:        wasmChecksum,
		size:            len(wasmModule),
	}
	ce.referencingKeys.Insert(key.fetchKey)
	c.modules[key.moduleKey] = &ce
	c.updateDownloadedChecksum(key)

	wasmCacheEntries.Record(float64(len(c.modules)))

	return &ce, nil
}

// getEntry finds a cached module, and returns the found cache entry and its checksum.
// If the module is not found in the cache, it returns nil.
// If the module is found in the cache, but the module needs to be re-pulled, it returns nil.
func (c *localFileCache) getEntry(key *cacheKey, pullPolicy PullPolicy, u *url.URL) *cacheEntry {
	cacheHit := false

	c.mux.Lock()
	defer func() {
		c.mux.Unlock()
		wasmCacheLookupTotal.With(hitTag.Value(strconv.FormatBool(cacheHit))).Increment()
	}()

	// If no checksum is provided, check if a wasm module with the same downloading URL has been pulled before.
	if len(key.checksum) == 0 {
		// If an image with the same downloading URL was pulled before, there should be a checksum of the most recently pulled image.
		if ce := c.currentVersion(key); ce != nil {
			// If it is an OCI image and the tag is "latest", default pull policy is Always.
			// Otherwise, default pull policy is IfNotPresent.
			if pullPolicy == Unspecified {
				if u.Scheme == "oci" && strings.HasSuffix(u.Path, ":latest") {
					pullPolicy = Always
				} else {
					pullPolicy = IfNotPresent
				}
			}

			// Check if we need to re-pull the wasm module.
			needPull := true
			switch pullPolicy {
			case IfNotPresent:
				needPull = false
			case Always:
				// If the resource version is not changed, use the cached wasm module.
				// Otherwise, pull the new one from its original URL.
				if key.resourceVersion == ce.resourceVersionByResource[key.resourceName] {
					needPull = false
				}
			}

			// If we need to re-pull this wasm module, return nil.
			if needPull {
				return nil
			}

			// If we don't need to pull the module again, return the cached module.
			key.checksum = ce.checksum
			existingModule := c.modules[key.moduleKey]
			// Update last touched time.
			existingModule.last = time.Now()
			cacheHit = true
			// Record this resource too as the same downloading URL can be referenced
			// by multiple EnvoyExtensionPolicy resources.
			ce.resourceVersionByResource[key.resourceName] = key.resourceVersion
			if c.checksums[key.fetchKey] == ce {
				c.resourceConfigs[key.resourceName] = resourceConfig{downloadURL: key.downloadURL, fetchKey: key.fetchKey}
			}
			return existingModule
		}

		// If no previous checksum is found, return nil.
		return nil
	}

	// If the checksum is provided, check if the module with the same checksum has been pulled before.
	if existingModule, ok := c.modules[key.moduleKey]; ok {
		// Update last touched time.
		existingModule.last = time.Now()
		existingModule.referencingKeys.Insert(key.fetchKey)
		cacheHit = true
		// Update the checksum map as the same downloading URL can be referenced
		// by multiple EnvoyExtensionPolicy resources.
		c.updateChecksum(key)
		return existingModule
	}
	return nil
}

func (c *localFileCache) size() int {
	cacheSize := 0
	for _, entry := range c.modules {
		cacheSize += entry.size
	}
	return cacheSize
}

// Purge periodically clean up the stale Wasm modules local file and the cache map.
func (c *localFileCache) purge(ctx context.Context) {
	ticker := time.NewTicker(c.PurgeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			c.mux.Lock()
			for k, m := range c.modules {
				if !m.expired(c.ModuleExpiry) {
					continue
				}
				// The module has not be touched for expiry duration, delete it from the map as well as the local dir.
				if err := os.Remove(m.modulePath); err != nil {
					c.logger.Error(err, "failed to purge Wasm module", "path", m.modulePath)
				} else {
					for key := range m.referencingKeys {
						// Keep the entry if a newer version has been downloaded since.
						if ce := c.checksums[key]; ce != nil && ce.checksum == k.checksum {
							delete(c.checksums, key)
						}
					}
					delete(c.modules, k)
					c.logger.Info("successfully removed stale Wasm module", "path", m.modulePath)
				}
			}
			for name, config := range c.resourceConfigs {
				if c.checksums[config.fetchKey] == nil {
					delete(c.resourceConfigs, name)
				}
			}
			for k, f := range c.failures {
				if time.Since(f.retryAt) > c.ModuleExpiry {
					delete(c.failures, k)
				}
			}
			wasmCacheEntries.Record(float64(len(c.modules)))
			c.mux.Unlock()
		case <-ctx.Done():
			return
		}
	}
}

// Expired returns true if the module has not been touched for Wasm module Expiry.
func (ce *cacheEntry) expired(expiry time.Duration) bool {
	now := time.Now()
	return now.Sub(ce.last) > expiry
}

var wasmMagicNumber = []byte{0x00, 0x61, 0x73, 0x6d}

func isValidWasmBinary(in []byte) bool {
	// Wasm file header is 8 bytes (magic number + version).
	return len(in) >= 8 && bytes.Equal(in[:4], wasmMagicNumber)
}
