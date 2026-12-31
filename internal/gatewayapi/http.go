// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"errors"
	"fmt"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
)

const (
	MinHTTP2InitialStreamWindowSize     = 65535      // https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto#envoy-v3-api-field-config-core-v3-http2protocoloptions-initial-stream-window-size
	MaxHTTP2InitialStreamWindowSize     = 2147483647 // https://www.envoyproxy.io/docs/envoy/latest/api-v3/config/core/v3/protocol.proto#envoy-v3-api-field-config-core-v3-http2protocoloptions-initial-stream-window-size
	MinHTTP2InitialConnectionWindowSize = MinHTTP2InitialStreamWindowSize
	MaxHTTP2InitialConnectionWindowSize = MaxHTTP2InitialStreamWindowSize
)

func buildIRHTTP2Settings(http2Settings *egv1a1.HTTP2Settings) (*ir.HTTP2Settings, error) {
	if http2Settings == nil {
		return nil, nil
	}
	var (
		http2 = &ir.HTTP2Settings{}
		errs  error
	)

	if http2Settings.InitialStreamWindowSize != nil {
		initialStreamWindowSize, ok := http2Settings.InitialStreamWindowSize.AsInt64()
		switch {
		case !ok:
			errs = errors.Join(errs, fmt.Errorf("invalid InitialStreamWindowSize value %s", http2Settings.InitialStreamWindowSize.String()))
		case initialStreamWindowSize < MinHTTP2InitialStreamWindowSize || initialStreamWindowSize > MaxHTTP2InitialStreamWindowSize:
			errs = errors.Join(errs, fmt.Errorf("InitialStreamWindowSize value %s is out of range, must be between %d and %d",
				http2Settings.InitialStreamWindowSize.String(),
				MinHTTP2InitialStreamWindowSize,
				MaxHTTP2InitialStreamWindowSize))
		default:
			http2.InitialStreamWindowSize = new(uint32(initialStreamWindowSize))
		}
	}

	if http2Settings.InitialConnectionWindowSize != nil {
		initialConnectionWindowSize, ok := http2Settings.InitialConnectionWindowSize.AsInt64()
		switch {
		case !ok:
			errs = errors.Join(errs, fmt.Errorf("invalid InitialConnectionWindowSize value %s", http2Settings.InitialConnectionWindowSize.String()))
		case initialConnectionWindowSize < MinHTTP2InitialConnectionWindowSize || initialConnectionWindowSize > MaxHTTP2InitialConnectionWindowSize:
			errs = errors.Join(errs, fmt.Errorf("InitialConnectionWindowSize value %s is out of range, must be between %d and %d",
				http2Settings.InitialConnectionWindowSize.String(),
				MinHTTP2InitialConnectionWindowSize,
				MaxHTTP2InitialConnectionWindowSize))
		default:
			http2.InitialConnectionWindowSize = new(uint32(initialConnectionWindowSize))
		}
	}

	http2.MaxConcurrentStreams = http2Settings.MaxConcurrentStreams

	if http2Settings.OnInvalidMessage != nil {
		switch *http2Settings.OnInvalidMessage {
		case egv1a1.InvalidMessageActionTerminateStream:
			http2.ResetStreamOnError = new(true)
		case egv1a1.InvalidMessageActionTerminateConnection:
			http2.ResetStreamOnError = new(false)
		}
	}

	if http2Settings.ConnectionKeepalive != nil {
		keepalive := &ir.HTTP2KeepaliveSettings{}
		if http2Settings.ConnectionKeepalive.Interval != nil {
			d, err := time.ParseDuration(string(*http2Settings.ConnectionKeepalive.Interval))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid ConnectionKeepalive.Interval: %w", err))
			} else {
				keepalive.Interval = ir.MetaV1DurationPtr(d)
			}
		}
		if http2Settings.ConnectionKeepalive.Timeout != nil {
			d, err := time.ParseDuration(string(*http2Settings.ConnectionKeepalive.Timeout))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid ConnectionKeepalive.Timeout: %w", err))
			} else {
				keepalive.Timeout = ir.MetaV1DurationPtr(d)
			}
		}
		if http2Settings.ConnectionKeepalive.IntervalJitter != nil {
			keepalive.IntervalJitter = http2Settings.ConnectionKeepalive.IntervalJitter
		}
		if http2Settings.ConnectionKeepalive.IdleInterval != nil {
			d, err := time.ParseDuration(string(*http2Settings.ConnectionKeepalive.IdleInterval))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid ConnectionKeepalive.IdleInterval: %w", err))
			} else {
				keepalive.IdleInterval = ir.MetaV1DurationPtr(d)
			}
		}
		// Envoy's KeepaliveSettings requires a timeout, and every duration it sets must
		// be at least 1ms; without these checks Envoy rejects the listener or cluster
		// after the policy is reported as accepted.
		if keepalive.Timeout == nil {
			errs = errors.Join(errs, fmt.Errorf("ConnectionKeepalive.Timeout must be set when ConnectionKeepalive is configured"))
		}
		for _, f := range []struct {
			name string
			d    *metav1.Duration
		}{
			{"Interval", keepalive.Interval},
			{"Timeout", keepalive.Timeout},
			{"IdleInterval", keepalive.IdleInterval},
		} {
			if f.d != nil && f.d.Duration < time.Millisecond {
				errs = errors.Join(errs, fmt.Errorf("ConnectionKeepalive.%s must be at least 1ms", f.name))
			}
		}
		http2.ConnectionKeepalive = keepalive
	}

	return http2, errs
}

func buildIRBackendHTTP3Settings(http3Settings *egv1a1.BackendHTTP3Settings) *ir.BackendHTTP3Settings {
	if http3Settings == nil {
		return nil
	}
	mode := egv1a1.BackendHTTP3ModeAuto
	if http3Settings.Mode != nil {
		mode = *http3Settings.Mode
	}
	return &ir.BackendHTTP3Settings{Mode: string(mode)}
}
