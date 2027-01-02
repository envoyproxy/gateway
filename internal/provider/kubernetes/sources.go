// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"errors"

	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

// watchAndReconcileSource is a concrete implementation of the Source interface.
type watchAndReconcileSource struct {
	condition    <-chan struct{}
	object       client.Object
	eventHandler handler.EventHandler
}

func NewWatchAndReconcileSource(cond <-chan struct{}, obj client.Object, eh handler.EventHandler) source.Source {
	return &watchAndReconcileSource{condition: cond, object: obj, eventHandler: eh}
}

// channelReconcileSource enqueues a synthetic event for every value received on
// a channel. It carries watch events from remote Kubernetes APIs, whose
// informers cannot be registered in the local controller-runtime manager's
// cache. Keeping it a Source rather than a second controller preserves the
// provider's single, globally-coalesced reconcile loop.
type channelReconcileSource struct {
	events       <-chan struct{}
	object       client.Object
	eventHandler handler.EventHandler
}

func NewChannelReconcileSource(events <-chan struct{}, obj client.Object, eh handler.EventHandler) source.Source {
	return &channelReconcileSource{events: events, object: obj, eventHandler: eh}
}

func (s *channelReconcileSource) Start(ctx context.Context, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
	if s.object == nil {
		return errors.New("object to queue is required")
	}
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.events:
				s.eventHandler.Generic(ctx, event.GenericEvent{Object: s.object}, queue)
			}
		}
	}()
	return nil
}

// Start implements the Source interface. It registers the EventHandler with the Informer.
func (s *watchAndReconcileSource) Start(ctx context.Context, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
	if s.object == nil {
		return errors.New("object to queue is required")
	}
	// do not block controller startup
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-s.condition:
			// Triggers a reconcile
			s.eventHandler.Generic(ctx, event.GenericEvent{Object: s.object}, queue)
		}
	}()
	return nil
}
