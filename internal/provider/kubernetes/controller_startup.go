// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

type controllerStartup struct {
	sourcesSynced []<-chan struct{}
}

func (s *controllerStartup) check(_ *http.Request) error {
	for _, synced := range s.sourcesSynced {
		select {
		case <-synced:
		default:
			return errors.New("controller watches have not synced yet")
		}
	}
	return nil
}

type controllerWithWarmup[request comparable] interface {
	controller.TypedController[request]
	manager.LeaderElectionRunnable
	Warmup(context.Context) error
}

type warmingController[request comparable] struct {
	controllerWithWarmup[request]
	sourcesSynced chan struct{}
}

func newWarmingController[request comparable](mgr manager.Manager, name string, opts controller.TypedOptions[request],
	startup *controllerStartup,
) (controller.TypedController[request], error) {
	opts.DefaultFromConfig(mgr.GetControllerOptions())
	opts.EnableWarmup = new(true)
	c, err := controller.NewTypedUnmanaged(name, opts)
	if err != nil {
		return nil, err
	}
	warmup, ok := c.(controllerWithWarmup[request])
	if !ok {
		return nil, fmt.Errorf("controller %q does not support warmup", name)
	}
	wrapped := &warmingController[request]{controllerWithWarmup: warmup, sourcesSynced: make(chan struct{})}
	if err := mgr.Add(wrapped); err != nil {
		return nil, err
	}
	startup.sourcesSynced = append(startup.sourcesSynced, wrapped.sourcesSynced)
	return wrapped, nil
}

func (c *warmingController[request]) Warmup(ctx context.Context) error {
	if err := c.controllerWithWarmup.Warmup(ctx); err != nil {
		return err
	}
	if ctx.Err() == nil {
		close(c.sourcesSynced)
	}
	return nil
}

func (c *warmingController[request]) Start(ctx context.Context) error {
	// The manager may schedule Start while Warmup is still running. Wait for
	// successful sync before allowing the controller to start its workers.
	select {
	case <-ctx.Done():
		return nil
	case <-c.sourcesSynced:
		return c.controllerWithWarmup.Start(ctx)
	}
}
