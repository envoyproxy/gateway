// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/require"
	"k8s.io/klog/v2"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestKlogFollowsConfigReload(t *testing.T) {
	const subprocess = "ENVOY_GATEWAY_TEST_KLOG_RELOAD"
	if os.Getenv(subprocess) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestKlogFollowsConfigReload$") //nolint:gosec // Re-exec the current test binary with a fixed test name.
		cmd.Env = append(os.Environ(), subprocess+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		return
	}

	cfgPath := filepath.Join(t.TempDir(), "envoy-gateway.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(validGatewayConfig+`
logging:
  encoder: Text
  level:
    default: error
    provider: info
`), 0o600))

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var events synchronizedLogBuffer
	initial := make(chan struct{})
	reloaded := make(chan struct{})
	var finishReload sync.Once

	hook := func(generation context.Context, _ *config.Server) error {
		select {
		case <-initial:
			finishReload.Do(func() {
				klog.InfoS("after reload info")
				klog.ErrorS(nil, "after reload error", "generation", "reloaded")
				close(reloaded)
				cancel()
			})
		default:
			klog.InfoS("before reload info")
			close(initial)
			<-generation.Done()
		}
		return nil
	}

	err := server(ctx, &events, io.Discard, cfgPath, hook, func() {
		select {
		case <-initial:
		case <-ctx.Done():
			t.Fatal("initial configuration did not start")
		}
		require.NoError(t, os.WriteFile(cfgPath, []byte(validGatewayConfig+`
logging:
  level:
    provider: invalid
`), 0o600))
		require.Eventually(t, func() bool {
			return strings.Contains(events.String(), "failed to validate EnvoyGateway config")
		}, 5*time.Second, 10*time.Millisecond)
		klog.InfoS("after rejected config info")
		require.NoError(t, os.WriteFile(cfgPath, []byte(validGatewayConfig+`
logging:
  encoder: JSON
  level:
    default: info
    provider: error
`), 0o600))
	})
	require.NoError(t, err)
	select {
	case <-reloaded:
	default:
		t.Fatal("updated configuration did not start")
	}

	out := events.String()
	require.Contains(t, out, "before reload info")
	require.Contains(t, out, "after rejected config info")
	require.NotContains(t, out, "after reload info")
	var entry map[string]any
	for _, line := range bytes.Split([]byte(out), []byte("\n")) {
		if bytes.Contains(line, []byte("after reload error")) {
			require.NoError(t, json.Unmarshal(line, &entry))
			break
		}
	}
	require.Equal(t, "after reload error", entry["msg"])
	require.Equal(t, "provider", entry["runner"])
	require.Equal(t, "reloaded", entry["generation"])
	require.Contains(t, entry["caller"], "cmd/klog_reload_test.go:")
}

func TestKlogSinkPreservesDerivedLoggerOnTargetChange(t *testing.T) {
	var output synchronizedLogBuffer
	initial := logging.DefaultLogger(io.Discard, egv1a1.LogLevelError).Logger
	reloaded := logging.NewLogger(&output, &egv1a1.EnvoyGatewayLogging{
		Level:   map[egv1a1.EnvoyGatewayLogComponent]egv1a1.LogLevel{egv1a1.LogComponentGatewayDefault: egv1a1.LogLevelDebug},
		Encoder: new(egv1a1.EnvoyGatewayLogEncoderJSON),
	}).Logger.WithName("provider")
	var target atomic.Pointer[logr.Logger]
	target.Store(&initial)
	child := logr.New(&klogSink{target: &target}).WithName("watch").WithValues("resource", "GatewayClass").V(1)
	require.False(t, child.Enabled())

	var workers sync.WaitGroup
	workers.Go(func() {
		for range 100 {
			child.Info("watch event")
		}
	})
	for range 100 {
		target.Store(&reloaded)
		target.Store(&initial)
	}
	workers.Wait()

	target.Store(&reloaded)
	require.True(t, child.Enabled())
	child.Info("watch after reload")
	var entry map[string]any
	for _, line := range bytes.Split([]byte(output.String()), []byte("\n")) {
		if bytes.Contains(line, []byte("watch after reload")) {
			require.NoError(t, json.Unmarshal(line, &entry))
			break
		}
	}
	require.Equal(t, "debug", entry["level"])
	require.Equal(t, "provider.watch", entry["logger"])
	require.Equal(t, "GatewayClass", entry["resource"])
	require.Contains(t, entry["caller"], "cmd/klog_reload_test.go:")
}

type synchronizedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *synchronizedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *synchronizedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
