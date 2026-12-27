// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cmd

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/go-logr/logr"
	"k8s.io/klog/v2"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/logging"
)

var (
	installKlogLogger sync.Once
	providerKlog      atomic.Pointer[logr.Logger]
)

func updateKlogLogger(logger logging.Logger) {
	name := string(egv1a1.LogComponentProviderRunner)
	target := logger.WithName(name).WithValues("runner", name).Logger
	providerKlog.Store(&target)

	// klog's global registration is not safe to replace while the previous
	// provider's goroutines may still log. Swap only the sink's target.
	installKlogLogger.Do(func() {
		klog.SetLogger(logr.New(&klogSink{target: &providerKlog}))
	})
}

// Derived sinks keep their context while following the same target across reloads.
type klogSink struct {
	target   *atomic.Pointer[logr.Logger]
	decorate func(logr.Logger) logr.Logger
}

func (s *klogSink) Init(logr.RuntimeInfo) {}

func (s *klogSink) Enabled(level int) bool {
	return s.current().V(level).Enabled()
}

func (s *klogSink) Info(level int, msg string, keysAndValues ...any) {
	sink := s.current().WithCallDepth(1).GetSink()
	if sink.Enabled(level) {
		sink.Info(level, msg, keysAndValues...)
	}
}

func (s *klogSink) Error(err error, msg string, keysAndValues ...any) {
	s.current().WithCallDepth(1).GetSink().Error(err, msg, keysAndValues...)
}

func (s *klogSink) WithName(name string) logr.LogSink {
	return s.with(func(logger logr.Logger) logr.Logger { return logger.WithName(name) })
}

func (s *klogSink) WithValues(keysAndValues ...any) logr.LogSink {
	values := slices.Clone(keysAndValues)
	return s.with(func(logger logr.Logger) logr.Logger { return logger.WithValues(values...) })
}

func (s *klogSink) WithCallDepth(depth int) logr.LogSink {
	return s.with(func(logger logr.Logger) logr.Logger { return logger.WithCallDepth(depth) })
}

func (s *klogSink) current() logr.Logger {
	logger := *s.target.Load()
	if s.decorate != nil {
		return s.decorate(logger)
	}
	return logger
}

func (s *klogSink) with(apply func(logr.Logger) logr.Logger) *klogSink {
	return &klogSink{
		target: s.target,
		decorate: func(logger logr.Logger) logr.Logger {
			if s.decorate != nil {
				logger = s.decorate(logger)
			}
			return apply(logger)
		},
	}
}
