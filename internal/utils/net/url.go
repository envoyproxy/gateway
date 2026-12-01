// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package net

import (
	"fmt"
	"net/url"
	"strconv"
)

// ParseURL return host and port if the URL is a valid HTTP, HTTPS or UDS,
// return the scheme and host:port if it's valid.
func ParseURL(urlStr string) (scheme, hostAndPort string, err error) {
	u, err := url.Parse(urlStr)
	if err != nil {
		return "", "", fmt.Errorf("invalid URL: %w", err)
	}

	switch u.Scheme {
	case "http", "https":
		// TODO: support http and https scheme
		return "", "", fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	case "unix":
		// For Unix Domain Socket, return the path as host, empty port.
		// unix:///absolute/path has empty host and path="/absolute/path".
		// unix://./relative/path (SPIFFE workload API format) has host="." and path="/relative/path";
		// combine them so the caller receives "./relative/path".
		if u.Host != "" && u.Host != "." {
			return "", "", fmt.Errorf("unix URL must not contain a host, use unix:///absolute/path")
		}
		if u.Path == "" && u.Host != "." {
			return "", "", fmt.Errorf("unix URL must contain a path")
		}

		return u.Scheme, u.Host + u.Path, nil
	case "sds":
		// sds://<host>:<port> addresses an external SDS server reachable over the network.
		// Envoy Gateway builds and owns the cluster that connects to it, the same way it does
		// for an SDS server reached over a Unix domain socket.
		if u.User != nil {
			return "", "", fmt.Errorf("sds URL must not contain user info, use sds://<host>:<port>")
		}
		if u.Hostname() == "" {
			return "", "", fmt.Errorf("sds URL must specify a host, use sds://<host>:<port>")
		}
		if u.Port() == "" {
			return "", "", fmt.Errorf("sds URL must specify a port, use sds://<host>:<port>")
		}
		if port, err := strconv.ParseUint(u.Port(), 10, 16); err != nil || port == 0 {
			return "", "", fmt.Errorf("sds URL must specify a port in the range 1-65535, got %q", u.Port())
		}
		if u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return "", "", fmt.Errorf("sds URL must not contain a path, query, or fragment, use sds://<host>:<port>")
		}
		return u.Scheme, u.Host, nil
	default:
		return "", "", fmt.Errorf("unsupported URL scheme: %s", u.Scheme)
	}
}
