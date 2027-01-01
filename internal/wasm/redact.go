// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package wasm

import (
	"errors"
	"net/url"
)

// redactURL drops the parts of a module URL that can hold credentials: the user
// info, the query and the fragment. Use it for every URL in an error or a log.
// Errors from this package end up in the status of policies whose authors may not
// be allowed to see the full URL.
func redactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<invalid URL>"
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

// redactURLError redacts the URL that net/http puts in its request errors.
func redactURLError(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		urlErr.URL = redactURL(urlErr.URL)
	}
	return err
}
