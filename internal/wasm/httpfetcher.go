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
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/cenkalti/backoff/v4"

	"github.com/envoyproxy/gateway/internal/logging"
)

// Default values for ExponentialBackOff.
const (
	defaultInitialInterval = 500 * time.Millisecond
	defaultMaxInterval     = 60 * time.Second
	maxWasmSize            = 1024 * 1024 * 256
)

var (
	// Referred to https://en.wikipedia.org/wiki/Tar_(computing)#UStar_format
	tarMagicNumber = []byte{0x75, 0x73, 0x74, 0x61, 0x72}
	// Referred to https://en.wikipedia.org/wiki/Gzip#File_format
	gzMagicNumber = []byte{0x1f, 0x8b}
)

// HTTPFetcher fetches remote wasm module with HTTP get.
type HTTPFetcher struct {
	client          *http.Client
	insecureClient  *http.Client
	initialBackoff  time.Duration
	requestMaxRetry int
	logger          logging.Logger
	requestTimeout  time.Duration
}

// NewHTTPFetcher create a new HTTP remote wasm module fetcher.
// requestTimeout is a timeout for each HTTP/HTTPS request.
// requestMaxRetry is # of maximum retries of HTTP/HTTPS requests.
func NewHTTPFetcher(requestTimeout time.Duration, requestMaxRetry int, logger logging.Logger) *HTTPFetcher {
	if requestTimeout == 0 {
		requestTimeout = 5 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// nolint: gosec
	// This is only when a user explicitly sets a flag to enable insecure mode
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	return &HTTPFetcher{
		client: &http.Client{
			Timeout:   requestTimeout,
			Transport: &interruptionTransport{http.DefaultTransport},
		},
		insecureClient: &http.Client{
			Timeout:   requestTimeout,
			Transport: &interruptionTransport{transport},
		},
		initialBackoff:  time.Millisecond * 500,
		requestMaxRetry: requestMaxRetry,
		logger:          logger,
		requestTimeout:  requestTimeout,
	}
}

// Fetch downloads a wasm module with HTTP get.
func (f *HTTPFetcher) Fetch(ctx context.Context, url string, allowInsecure bool, caCert []byte) ([]byte, error) {
	c := f.client
	if allowInsecure {
		c = f.insecureClient
	} else if len(caCert) > 0 {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		caCertPool, err := x509.SystemCertPool()
		if err != nil {
			caCertPool = x509.NewCertPool()
		}
		if !caCertPool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("failed to append CA certificate to pool")
		}
		transport.TLSClientConfig = &tls.Config{
			RootCAs:    caCertPool,
			MinVersion: tls.VersionTLS12, // gosec requires TLS 1.2
		}
		c = &http.Client{
			Timeout:   f.requestTimeout,
			Transport: &interruptionTransport{transport},
		}
	}
	attempts := 0
	b := backoff.NewExponentialBackOff()
	b.InitialInterval = defaultInitialInterval
	b.MaxInterval = defaultMaxInterval
	b.InitialInterval = f.initialBackoff

	var lastError error
	for attempts < f.requestMaxRetry {
		attempts++
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			f.logger.Info("wasm module download request failed", "error", err)
			return nil, err
		}
		resp, err := c.Do(req)
		if err != nil {
			lastError = err
			f.logger.Info("wasm module download request failed", "error", err)
			if ctx.Err() != nil {
				// If there is context timeout, exit this loop.
				return nil, fmt.Errorf("wasm module download failed after %v attempts, last error: %w", attempts, lastError)
			}
			if err := waitBackoff(ctx, b.NextBackOff()); err != nil {
				return nil, fmt.Errorf("wasm module download failed after %v attempts: %w, last error: %w", attempts, err, lastError)
			}
			continue
		}
		if resp.StatusCode == http.StatusOK {
			// Limit wasm module to 256mb; in reality, it must be much smaller
			body, err := io.ReadAll(io.LimitReader(resp.Body, maxWasmSize+1))
			if err != nil {
				return nil, err
			}
			err = resp.Body.Close()
			if err != nil {
				f.logger.Info("wasm server connection is not closed", "error", err)
			}
			if int64(len(body)) > maxWasmSize {
				return nil, fmt.Errorf("wasm module size exceeds maximum size %d", maxWasmSize)
			}
			return unboxIfPossible(body)
		}
		lastError = &statusError{code: resp.StatusCode}
		if retryable(resp.StatusCode) {
			// Limit wasm module to 256mb; in reality it must be much smaller
			body, err := io.ReadAll(io.LimitReader(resp.Body, maxWasmSize))
			if err != nil {
				return nil, err
			}
			f.logger.Info("wasm module download failed", "status code", resp.StatusCode, "body", string(body))
			err = resp.Body.Close()
			if err != nil {
				f.logger.Info("wasm server connection is not closed", "error", err)
			}
			if err := waitBackoff(ctx, b.NextBackOff()); err != nil {
				return nil, fmt.Errorf("wasm module download failed after %v attempts: %w, last error: %w", attempts, err, lastError)
			}
			continue
		}
		err = resp.Body.Close()
		if err != nil {
			f.logger.Info("wasm server connection is not closed", "error", err)
		}
		break
	}
	return nil, fmt.Errorf("wasm module download failed after %v attempts, last error: %w", attempts, lastError)
}

// waitBackoff waits for d, and returns early with the context's error when ctx is done.
func waitBackoff(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryable(code int) bool {
	return code >= 500 &&
		(code != http.StatusNotImplemented &&
			code != http.StatusHTTPVersionNotSupported &&
			code != http.StatusNetworkAuthenticationRequired)
}

func isPosixTar(b []byte) bool {
	return len(b) > 262 && bytes.Equal(b[257:262], tarMagicNumber)
}

// wasm plugin should be the only file in the tarball.
func getFirstFileFromTar(b []byte) ([]byte, error) {
	buf := bytes.NewBuffer(b)

	// Limit wasm module to 256mb; in reality it must be much smaller
	tr := tar.NewReader(io.LimitReader(buf, maxWasmSize))

	h, err := tr.Next()
	if err != nil {
		return nil, err
	}

	if h.Size > maxWasmSize {
		return nil, fmt.Errorf("wasm module size %d exceeds maximum size %d", h.Size, maxWasmSize)
	}

	ret := make([]byte, h.Size)
	_, err = io.ReadFull(tr, ret)
	if err != nil {
		return nil, err
	}
	return ret, nil
}

func isGZ(b []byte) bool {
	return len(b) > 2 && bytes.Equal(b[:2], gzMagicNumber)
}

func getFileFromGZ(b []byte) ([]byte, error) {
	return getFileFromGZWithLimit(b, maxWasmSize)
}

func getFileFromGZWithLimit(b []byte, maxSize int64) ([]byte, error) {
	buf := bytes.NewBuffer(b)

	zr, err := gzip.NewReader(buf)
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	ret, err := io.ReadAll(io.LimitReader(zr, maxSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(ret)) > maxSize {
		return nil, fmt.Errorf("decompressed wasm module size exceeds maximum size %d", maxSize)
	}
	return ret, nil
}

// Just do the best effort for unrecognized payloads, but return errors for
// payloads that advertise a supported compressed format and fail to unpack.
func unboxIfPossible(origin []byte) ([]byte, error) {
	b := origin
	for {
		switch {
		case isValidWasmBinary(b):
			return b, nil
		case isGZ(b):
			var err error
			if b, err = getFileFromGZ(b); err != nil {
				return nil, err
			}
		case isPosixTar(b):
			var err error
			if b, err = getFirstFileFromTar(b); err != nil {
				return nil, err
			}
		default:
			return origin, nil
		}
	}
}
