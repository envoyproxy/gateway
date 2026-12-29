// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/infrastructure"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/message"
)

type fakeManager struct {
	infrastructure.Manager
	applied chan string
}

func (f *fakeManager) CreateOrUpdateProxyInfra(_ context.Context, infra *ir.Infra) error {
	f.applied <- infra.Proxy.Name
	return nil
}

func TestUpdateProxyInfra(t *testing.T) {
	testCases := []struct {
		name    string
		proxy   *ir.ProxyInfra
		applied bool
	}{
		{
			name:    "no valid listeners",
			proxy:   &ir.ProxyInfra{Name: "test"},
			applied: true,
		},
		{
			name:  "invalid infra",
			proxy: &ir.ProxyInfra{Name: "test", Invalid: true},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.New(os.Stdout, os.Stderr)
			require.NoError(t, err)

			mgr := &fakeManager{applied: make(chan string, 2)}
			infraIR := new(message.InfraIR)
			r := New(&Config{Server: *cfg, InfraIR: infraIR})
			r.mgr = mgr

			ctx, cancel := context.WithCancel(context.Background())
			sub := infraIR.Subscribe(ctx)
			done := make(chan struct{})
			go func() {
				defer close(done)
				r.updateProxyInfraFromSubscription(ctx, sub)
			}()
			defer func() {
				cancel()
				<-done
			}()

			infraIR.Store("test", &message.InfraIRWithContext{Infra: &ir.Infra{Proxy: tc.proxy}})
			if tc.applied {
				select {
				case name := <-mgr.applied:
					require.Equal(t, "test", name)
				case <-time.After(5 * time.Second):
					t.Fatal("infra was not applied")
				}
				return
			}

			// Updates are handled in order, so a later valid infra shows the invalid one was skipped.
			infraIR.Store("valid", &message.InfraIRWithContext{Infra: &ir.Infra{Proxy: &ir.ProxyInfra{Name: "valid"}}})
			select {
			case name := <-mgr.applied:
				require.Equal(t, "valid", name)
			case <-time.After(5 * time.Second):
				t.Fatal("valid infra was not applied")
			}
			require.Empty(t, mgr.applied)
		})
	}
}
