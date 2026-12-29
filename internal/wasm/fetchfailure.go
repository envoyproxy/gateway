// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package wasm

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

const (
	defaultMinRetryDelay = 10 * time.Second
	defaultMaxRetryDelay = 5 * time.Minute
)

// fetchKey identifies a module by everything that affects its download, so that
// requests with a different config never share a cached version or a failure.
// The secret and the CA are hex encoded so that they can't contain the separator.
func fetchKey(downloadURL string, opts *GetOptions) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%x|%x|%x|%x", downloadURL, opts.PullSecret, opts.CACert, opts.Checksum))
	return hex.EncodeToString(sum[:])
}

// fetchFailure is the result of the last download of a module, if it failed.
// The module isn't downloaded again until retryAt.
type fetchFailure struct {
	err     error
	delay   time.Duration
	retryAt time.Time
}

// statusError is returned when the server of a module replies with an unexpected status code.
type statusError struct {
	code int
}

func (e *statusError) Error() string {
	return fmt.Sprintf("wasm module download request failed: status code %v", e.code)
}

// storageError is returned when a downloaded module can't be saved locally.
type storageError struct {
	error
}

func (e *storageError) Unwrap() error {
	return e.error
}

// isTransient returns true if a download failed because the source couldn't be reached,
// was unable to reply, or the module couldn't be saved. It returns false if the source
// refused the request or if the module is not valid.
func isTransient(err error) bool {
	if _, ok := errors.AsType[*storageError](err); ok {
		return true
	}
	if e, ok := errors.AsType[*statusError](err); ok {
		return isOutageStatus(e.code)
	}
	if e, ok := errors.AsType[*transport.Error](err); ok {
		return isOutageStatus(e.StatusCode)
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return true
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

func isOutageStatus(code int) bool {
	return code >= http.StatusInternalServerError ||
		code == http.StatusTooManyRequests ||
		code == http.StatusRequestTimeout
}
