// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	wasmv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/wasm/v3"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/envoyproxy/gateway/internal/ir"
)

func TestWasmConfigVMSharing(t *testing.T) {
	const (
		policyVMID       = "envoyextensionpolicy/shop/a/wasm/0"
		sharedRemoteVMID = "envoyextensionpolicy/shop/wasm/module-sha"
		localPath        = "/var/lib/envoy/plugin.wasm"
		sharedLocalVMID  = "envoyextensionpolicy/shop/wasm/" + localPath
	)
	remoteCode := &ir.HTTPWasmCode{ServingURL: "https://envoy-gateway/plugin.wasm", SHA256: "module-sha"}
	tests := []struct {
		name         string
		code         *ir.HTTPWasmCode
		path         string
		vmID         string
		wantVMID     string
		wantFilename string
		wantURI      string
		wantSHA256   string
	}{
		{
			name: "remote/Policy", code: remoteCode,
			wantVMID: policyVMID, wantURI: remoteCode.ServingURL, wantSHA256: remoteCode.SHA256,
		},
		{
			name: "remote/Namespace", code: remoteCode, vmID: sharedRemoteVMID,
			wantVMID: sharedRemoteVMID, wantURI: remoteCode.ServingURL, wantSHA256: remoteCode.SHA256,
		},
		{
			name: "local/Policy", path: localPath,
			wantVMID: policyVMID, wantFilename: localPath,
		},
		{
			name: "local/Namespace", path: localPath, vmID: sharedLocalVMID,
			wantVMID: sharedLocalVMID, wantFilename: localPath,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wasm := &ir.Wasm{
				Name:     policyVMID,
				WasmName: "my-plugin",
				RootID:   new("my-root"),
				Code:     tt.code,
				Path:     tt.path,
				VMID:     tt.vmID,
			}
			got, err := wasmConfig(wasm)
			require.NoError(t, err)
			vm := got.Config.GetVmConfig()
			require.Equal(t, tt.wantVMID, vm.GetVmId())
			require.Equal(t, wasm.WasmName, got.Config.Name)
			require.Equal(t, *wasm.RootID, got.Config.RootId)
			require.Equal(t, tt.wantFilename, vm.GetCode().GetLocal().GetFilename())
			require.Equal(t, tt.wantURI, vm.GetCode().GetRemote().GetHttpUri().GetUri())
			require.Equal(t, tt.wantSHA256, vm.GetCode().GetRemote().GetSha256())
		})
	}
}

func TestWasmFailurePolicy(t *testing.T) {
	tests := []struct {
		name            string
		wasm            ir.Wasm
		wantPolicy      wasmv3.FailurePolicy
		wantBackoffBase time.Duration
		wantBackoffMax  time.Duration
	}{
		{
			name:       "default is fail closed",
			wasm:       ir.Wasm{Name: "wasm-1", WasmName: "wasm-1"},
			wantPolicy: wasmv3.FailurePolicy_FAIL_CLOSED,
		},
		{
			name:       "fail open",
			wasm:       ir.Wasm{Name: "wasm-1", WasmName: "wasm-1", FailurePolicy: ir.WasmFailurePolicyFailOpen},
			wantPolicy: wasmv3.FailurePolicy_FAIL_OPEN,
		},
		{
			name:       "fail reload without backoff",
			wasm:       ir.Wasm{Name: "wasm-1", WasmName: "wasm-1", FailurePolicy: ir.WasmFailurePolicyFailReload},
			wantPolicy: wasmv3.FailurePolicy_FAIL_RELOAD,
		},
		{
			name: "fail reload with backoff",
			wasm: ir.Wasm{
				Name:               "wasm-1",
				WasmName:           "wasm-1",
				FailurePolicy:      ir.WasmFailurePolicyFailReload,
				ReloadBaseInterval: &metav1.Duration{Duration: time.Second},
				ReloadMaxInterval:  &metav1.Duration{Duration: 30 * time.Second},
			},
			wantPolicy:      wasmv3.FailurePolicy_FAIL_RELOAD,
			wantBackoffBase: time.Second,
			wantBackoffMax:  30 * time.Second,
		},
		{
			name: "fail reload with base interval only",
			wasm: ir.Wasm{
				Name:               "wasm-1",
				WasmName:           "wasm-1",
				FailurePolicy:      ir.WasmFailurePolicyFailReload,
				ReloadBaseInterval: &metav1.Duration{Duration: 2 * time.Second},
			},
			wantPolicy:      wasmv3.FailurePolicy_FAIL_RELOAD,
			wantBackoffBase: 2 * time.Second,
		},
		{
			// Without a configured backoff, no ReloadConfig is emitted at all:
			// Envoy applies its default of a 1s base interval.
			name:       "fail reload without backoff has no reload config",
			wasm:       ir.Wasm{Name: "wasm-1", WasmName: "wasm-1", FailurePolicy: ir.WasmFailurePolicyFailReload},
			wantPolicy: wasmv3.FailurePolicy_FAIL_RELOAD,
		},
		{
			// maxInterval without baseInterval cannot happen via the API, but
			// the IR is an internal boundary: the backoff must not be emitted
			// without a base interval because Envoy requires base_interval.
			name: "fail reload with max interval only has no backoff",
			wasm: ir.Wasm{
				Name:              "wasm-1",
				WasmName:          "wasm-1",
				FailurePolicy:     ir.WasmFailurePolicyFailReload,
				ReloadMaxInterval: &metav1.Duration{Duration: 30 * time.Second},
			},
			wantPolicy: wasmv3.FailurePolicy_FAIL_RELOAD,
		},
		{
			name:       "fail closed",
			wasm:       ir.Wasm{Name: "wasm-1", WasmName: "wasm-1", FailurePolicy: ir.WasmFailurePolicyFailClosed},
			wantPolicy: wasmv3.FailurePolicy_FAIL_CLOSED,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.wasm.Path = "/var/lib/envoy/plugin.wasm"
			got, err := wasmConfig(&tt.wasm)
			require.NoError(t, err)
			require.Equal(t, tt.wantPolicy, got.Config.GetFailurePolicy())

			reloadConfig := got.Config.GetReloadConfig()
			if tt.wantPolicy != wasmv3.FailurePolicy_FAIL_RELOAD || tt.wantBackoffBase == 0 {
				require.Nil(t, reloadConfig)
				return
			}
			require.NotNil(t, reloadConfig)
			backoff := reloadConfig.GetBackoff()
			require.NotNil(t, backoff)
			require.Equal(t, tt.wantBackoffBase, backoff.GetBaseInterval().AsDuration())
			if tt.wantBackoffMax == 0 {
				require.Nil(t, backoff.MaxInterval)
			} else {
				require.Equal(t, tt.wantBackoffMax, backoff.GetMaxInterval().AsDuration())
			}
		})
	}
}

func TestWasmCodeSource(t *testing.T) {
	tests := []struct {
		name         string
		wasm         ir.Wasm
		wantLocal    bool
		wantFilename string
		wantURI      string
		wantSHA256   string
		wantErr      bool
	}{
		{
			name: "filesystem local path",
			wasm: ir.Wasm{
				Path: "/var/lib/envoy/filter.wasm",
			},
			wantLocal:    true,
			wantFilename: "/var/lib/envoy/filter.wasm",
		},
		{
			name: "http remote code",
			wasm: ir.Wasm{
				Code: &ir.HTTPWasmCode{
					ServingURL: "https://envoy-gateway:18002/module.wasm",
					SHA256:     "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
				},
			},
			wantLocal:  false,
			wantURI:    "https://envoy-gateway:18002/module.wasm",
			wantSHA256: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		},
		{
			name:    "missing source",
			wasm:    ir.Wasm{},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := wasmCodeSource(&tt.wasm)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)

			if tt.wantLocal {
				local, ok := got.Specifier.(*corev3.AsyncDataSource_Local)
				require.True(t, ok, "expected local specifier")
				filename, ok := local.Local.Specifier.(*corev3.DataSource_Filename)
				require.True(t, ok, "expected filename specifier")
				require.Equal(t, tt.wantFilename, filename.Filename)
				return
			}

			remote, ok := got.Specifier.(*corev3.AsyncDataSource_Remote)
			require.True(t, ok, "expected remote specifier")
			require.Equal(t, tt.wantURI, remote.Remote.HttpUri.Uri)
			require.Equal(t, tt.wantSHA256, remote.Remote.Sha256)
		})
	}
}
