// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package wasm

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"k8s.io/apimachinery/pkg/types"
)

const (
	defaultMinRetryDelay = 10 * time.Second
	defaultMaxRetryDelay = 5 * time.Minute
)

// fetchKey identifies a module by everything that affects its download, so that
// resources with a different config never share a cached version or a failure.
// The secret and the CA are hex encoded so that they can't contain the separator.
func fetchKey(downloadURL string, opts *GetOptions) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%x|%x|%x|%x", downloadURL, opts.PullSecret, opts.CACert, opts.Checksum))
	return hex.EncodeToString(sum[:])
}

// fetchFailure is the result of the last download of a module, if it failed.
// The module isn't downloaded again until retryAt, unless a resource using it is edited.
type fetchFailure struct {
	err     error
	delay   time.Duration
	retryAt time.Time
	// The revision of each resource that has received this failure.
	revisions map[string]resourceRevision
}

// resourceRevision changes when a resource is recreated or its spec is edited.
type resourceRevision struct {
	uid        types.UID
	generation int64
}

// blocks returns true if it's too early to retry the download for the given resource.
// A resource that was edited or recreated since it received the failure doesn't have to wait.
func (f *fetchFailure) blocks(key *cacheKey) bool {
	revision, seen := f.revisions[key.resourceName]
	edited := seen && revision != key.resourceRevision
	return !edited && time.Now().Before(f.retryAt)
}

// errCacheFull is returned when there is no space left for a downloaded module.
// It's reported instead of using the last version, because it may not go away by itself.
var errCacheFull = errors.New("wasm cache size exceeded the limit")

// interruptedError is returned when the connection breaks while a response is being read.
type interruptedError struct {
	error
}

func (e *interruptedError) Unwrap() error {
	return e.error
}

// interruptionTransport marks the errors from reading a response body as interruptedError.
// Otherwise a broken connection can't be told apart from a module that is itself truncated.
type interruptionTransport struct {
	http.RoundTripper
}

func (t *interruptionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &interruptionBody{resp.Body}
	return resp, nil
}

type interruptionBody struct {
	io.ReadCloser
}

func (b *interruptionBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		err = &interruptedError{err}
	}
	return n, err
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

// isRefusal returns true if the source refused the request or returned a module that's not
// valid. A full cache says nothing about the source, so it's not a refusal.
func isRefusal(err error) bool {
	return !isTransient(err) && !errors.Is(err, errCacheFull)
}

// isTransient returns true if a download failed because the source couldn't be reached,
// was unable to reply, or the module couldn't be saved. It returns false if the source
// refused the request or if the module is not valid.
func isTransient(err error) bool {
	if _, ok := errors.AsType[*storageError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*interruptedError](err); ok {
		return true
	}
	if e, ok := errors.AsType[*statusError](err); ok {
		return isOutageStatus(e.code)
	}
	if e, ok := errors.AsType[*transport.Error](err); ok {
		return isOutageStatus(e.StatusCode)
	}
	// A certificate that can't be verified usually means that the CA is wrong or missing. It's
	// checked before url.Error, which wraps it, so that the policy reports it.
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return false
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
