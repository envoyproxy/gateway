// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package wasm

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/logging"
)

const (
	serverHost = "envoy-gateway"
	serverPort = 18002
)

var _ Cache = &HTTPServer{}

type ServerOptions struct {
	// Salt is used as a hash salt to generate an unguessable path for the Wasm module.
	Salt []byte
	// TLSConfig is the TLS configuration for the HTTP server.
	TLSConfig *tls.Config
	// ListenAddr is the address the HTTP server listens on. Defaults to ":18002".
	ListenAddr string
}

// setDefault sets the default values for the server options if they are not set.
func (o *ServerOptions) setDefault() {
	if o.ListenAddr == "" {
		o.ListenAddr = fmt.Sprintf(":%d", serverPort)
	}
}

// HTTPServer wraps a local file cache and serves the Wasm modules over HTTP.
type HTTPServer struct {
	ServerOptions
	// map from the mapping path to the wasm file path in the local cache.
	// The mapping path is a generated unguessable path to prevent unauthorized users
	// from accessing the Wasm module using EnvoyPatchPolicy. Unless the user is
	// an admin who can dump the configuration of the Envoy proxy, the mapping path
	// is not exposed to the user.
	mappingPath2Cache map[string]wasmModuleEntry
	mappingPathMux    sync.RWMutex
	// local file cache
	cache Cache
	// HTTP server to serve the Wasm modules to the Envoy Proxies.
	server *http.Server
	// The namespace where the Envoy Gateway is running.
	controllerNamespace string
	dnsDomain           string
	// logger
	logger logging.Logger
}

type wasmModuleEntry struct {
	name        string
	originalURL string
	localFile   string
}

// NewHTTPServerWithFileCache creates a HTTP server with a local file cache for Wasm modules.
// The local file cache is used to store the Wasm modules downloaded from the original URL.
// The HTTP server serves the cached Wasm modules over HTTP to the Envoy Proxies.
func NewHTTPServerWithFileCache(serverOptions ServerOptions, cacheOptions CacheOptions, controllerNamespace, dnsDomain string, logger logging.Logger) *HTTPServer {
	if dnsDomain == "" {
		dnsDomain = config.DefaultDNSDomain
	}
	logger = logger.WithName("wasm-cache")
	serverOptions.setDefault()
	return &HTTPServer{
		ServerOptions:       serverOptions,
		mappingPath2Cache:   make(map[string]wasmModuleEntry),
		cache:               newLocalFileCache(cacheOptions, logger),
		controllerNamespace: controllerNamespace,
		dnsDomain:           dnsDomain,
		logger:              logger,
	}
}

func (s *HTTPServer) Start(ctx context.Context) {
	s.logger.Info(fmt.Sprintf("Listening on %s", s.ListenAddr))

	handler := http.NewServeMux()
	handler.Handle("/", s)

	s.server = &http.Server{
		Addr:              s.ListenAddr,
		Handler:           handler,
		TLSConfig:         s.TLSConfig,
		ReadHeaderTimeout: 15 * time.Second,
	}

	var err error
	go func() {
		if s.enableTLS() {
			err = s.server.ListenAndServeTLS("", "")
		} else {
			err = s.server.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Error(err, "Failed to start Wasm HTTP server")
			return
		}
	}()

	// #nosec G118 - ctx is already cancelled; Background is intentional for graceful shutdown
	go func() {
		// waiting for shutdown
		<-ctx.Done()
		_ = s.server.Shutdown(context.Background())
	}()
	s.cache.Start(ctx)
}

func (s *HTTPServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.logger.Sugar().Debugw("Received wasm request", "path", r.URL.Path)

	path := strings.TrimPrefix(r.URL.Path, "/")

	s.mappingPathMux.RLock()
	entry, ok := s.mappingPath2Cache[path]
	s.mappingPathMux.RUnlock()
	if ok {
		http.ServeFile(w, r, entry.localFile)
	} else {
		w.WriteHeader(http.StatusNotFound)
	}
}

// Get returns the HTTP URL of the Wasm module serving by the EG HTTP Wasm server
// and the checksum of the Wasm module.
// EG downloads the Wasm module from its original URL, caches it locally in the
// file system, and serves it through an HTTP server.
func (s *HTTPServer) Get(originalURL string, opts *GetOptions) (servingURL, checksum string, err error) {
	var (
		mappingPath string
		localFile   string
	)

	// Get the local file path of the cached Wasm module.
	// Even it's already cached, the file cache may still download the Wasm module
	// again if it is expired or it needs to be updated.
	if localFile, checksum, err = s.cache.Get(originalURL, opts); err != nil {
		s.logger.Error(err, "Failed to get Wasm module", "URL", originalURL)
		return "", "", err
	}

	// Generate a new path with the hash of the original url, the checksum of the module and
	// a salt to make the URL unpredictable. The checksum is part of the path because the same
	// url can give different modules, for example when it is pinned to different checksums.
	// The unguessable path is used to prevent unauthorized users from accessing
	// an unauthorized private Wasm module.
	mappingPath = generateUnguessablePath(checksum+originalURL, s.Salt)
	s.mappingPathMux.Lock()
	defer s.mappingPathMux.Unlock()
	s.mappingPath2Cache[mappingPath] = wasmModuleEntry{
		name:        opts.ResourceName,
		originalURL: originalURL,
		localFile:   localFile,
	}

	entry := s.mappingPath2Cache[mappingPath]
	entry.localFile = localFile
	s.mappingPath2Cache[mappingPath] = entry

	scheme := "http"
	if s.enableTLS() {
		scheme = "https"
	}
	serverHostFQDN := fmt.Sprintf("%s.%s.svc.%s", serverHost, s.controllerNamespace, s.dnsDomain)
	servingURL = fmt.Sprintf("%s://%s:%d/%s", scheme, serverHostFQDN, serverPort, mappingPath)
	return servingURL, checksum, nil
}

// Generate an unguessable downloading path for a Wasm module.
func generateUnguessablePath(key string, salt []byte) string {
	saltedData := []byte(key)
	saltedData = append(saltedData, salt...)
	hash := sha256.Sum256(saltedData)
	return fmt.Sprintf("%s.wasm", base64.URLEncoding.EncodeToString(hash[:]))
}

func (s *HTTPServer) close() {
	if s != nil {
		_ = s.server.Close()
	}
}

func (s *HTTPServer) enableTLS() bool {
	return s.TLSConfig != nil
}
