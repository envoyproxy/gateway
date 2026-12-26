// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/require"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	fakeclient "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway"
)

// laggingCache serves GatewayClass reads from a snapshot the test takes by hand, standing in for an
// informer cache that has not seen the latest writes yet. Until the first snapshot, reads go to the
// embedded client, which plays the API server and takes the writes.
type laggingCache struct {
	client.Client
	snapshot *gwapiv1.GatewayClass
}

func (c *laggingCache) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if gc, ok := obj.(*gwapiv1.GatewayClass); ok && c.snapshot != nil {
		c.snapshot.DeepCopyInto(gc)
		return nil
	}
	return c.Client.Get(ctx, key, obj, opts...)
}

// newGatewayClass sets a UID, which the API server would assign and the fake client does not.
func newGatewayClass(name string, generation int64) *gwapiv1.GatewayClass {
	return &gwapiv1.GatewayClass{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID(name), Generation: generation},
		Spec:       gwapiv1.GatewayClassSpec{ControllerName: egv1a1.GatewayControllerName},
	}
}

func gatewayClassAcceptedUpdate(key types.NamespacedName, accepted bool, reason, message string, observedGeneration int64) Update {
	status := metav1.ConditionFalse
	if accepted {
		status = metav1.ConditionTrue
	}
	return Update{
		NamespacedName: key,
		Resource:       new(gwapiv1.GatewayClass),
		Mutator: MutatorFunc(func(obj client.Object) client.Object {
			gc := obj.(*gwapiv1.GatewayClass).DeepCopy()
			gc.Status.Conditions = []metav1.Condition{{
				Type:               string(gwapiv1.GatewayClassConditionStatusAccepted),
				Status:             status,
				Reason:             reason,
				Message:            message,
				ObservedGeneration: observedGeneration,
			}}
			return gc
		}),
	}
}

func acceptedGatewayClassUpdate(key types.NamespacedName, observedGeneration int64) Update {
	return gatewayClassAcceptedUpdate(key, true, string(gwapiv1.GatewayClassReasonAccepted), "", observedGeneration)
}

// gatewayClassStatusWriter writes the status of one GatewayClass through an UpdateHandler whose
// cache only catches up when the test says so.
type gatewayClassStatusWriter struct {
	t     *testing.T
	key   types.NamespacedName
	api   client.Client
	cache *laggingCache
	u     *UpdateHandler
}

func newGatewayClassStatusWriter(t *testing.T, funcs *interceptor.Funcs) *gatewayClassStatusWriter {
	key := types.NamespacedName{Name: "gc"}
	api := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(newGatewayClass(key.Name, 2)).
		WithStatusSubresource(&gwapiv1.GatewayClass{}).
		WithInterceptorFuncs(*funcs).
		Build()
	cache := &laggingCache{Client: api}
	return &gatewayClassStatusWriter{t: t, key: key, api: api, cache: cache, u: NewUpdateHandler(logr.Discard(), cache, api)}
}

func (w *gatewayClassStatusWriter) write(observedGeneration int64) {
	w.u.apply(acceptedGatewayClassUpdate(w.key, observedGeneration))
}

// catchUp lets the cache see the current state of the GatewayClass.
func (w *gatewayClassStatusWriter) catchUp() {
	w.t.Helper()
	gc := &gwapiv1.GatewayClass{}
	require.NoError(w.t, w.api.Get(w.t.Context(), w.key, gc))
	w.cache.snapshot = gc
}

func (w *gatewayClassStatusWriter) storedObservedGeneration() int64 {
	w.t.Helper()
	gc := &gwapiv1.GatewayClass{}
	require.NoError(w.t, w.api.Get(w.t.Context(), w.key, gc))
	return gc.Status.Conditions[0].ObservedGeneration
}

// writeOutOfOrder writes generation 2, lets the cache catch up, and then writes a late update
// from generation 1 that the cache does not see.
func (w *gatewayClassStatusWriter) writeOutOfOrder() {
	w.t.Helper()
	w.write(2)
	w.catchUp()
	w.write(1)
	require.Equal(w.t, int64(1), w.storedObservedGeneration())
}

func TestStatusUpdateIsNotSkippedWhileCacheLagsBehindOwnWrite(t *testing.T) {
	w := newGatewayClassStatusWriter(t, &interceptor.Funcs{})
	w.writeOutOfOrder()

	// Compared with the cache, which still shows the first write, this status looks unchanged.
	w.write(2)
	require.Equal(t, int64(2), w.storedObservedGeneration())
}

func TestStatusUpdateRetriedAfterConflictIsNotSkippedWhileCacheLags(t *testing.T) {
	conflictOnce := false
	w := newGatewayClassStatusWriter(t, &interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResource string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			if conflictOnce {
				conflictOnce = false
				return kerrors.NewConflict(schema.GroupResource{Resource: "gatewayclasses"}, obj.GetName(), fmt.Errorf("concurrent write"))
			}
			return c.SubResource(subResource).Update(ctx, obj, opts...)
		},
	})
	w.writeOutOfOrder()

	// The write that follows the check against the API server conflicts once. The retry still
	// meets the stale cache.
	conflictOnce = true
	w.write(2)
	require.Equal(t, int64(2), w.storedObservedGeneration())
}

func TestStatusUpdateRecordsExpire(t *testing.T) {
	builder := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithStatusSubresource(&gwapiv1.GatewayClass{})
	for i := range 100 {
		builder = builder.WithObjects(newGatewayClass(fmt.Sprintf("gc-%d", i), 1))
	}
	api := builder.Build()
	u := NewUpdateHandler(logr.Discard(), api, api)
	for i := range 100 {
		u.apply(acceptedGatewayClassUpdate(types.NamespacedName{Name: fmt.Sprintf("gc-%d", i)}, 1))
	}

	u.expireLastWrites(time.Now())
	require.Len(t, u.lastWritten, 100)

	u.expireLastWrites(time.Now().Add(lastWriteTTL))
	require.Empty(t, u.lastWritten)
}

func TestStatusUpdateConflictRetryReadsFromAPIServerWhenCacheLags(t *testing.T) {
	w := newGatewayClassStatusWriter(t, &interceptor.Funcs{})

	// Initial status is Accepted=False (e.g. parametersRef EnvoyProxy not found yet), and the cache has seen it.
	w.u.apply(gatewayClassAcceptedUpdate(w.key, false, string(gwapiv1.GatewayClassReasonInvalidParameters), "envoyproxy not found", 1))
	w.catchUp()

	// Another update bumps the object's resourceVersion on the API server (e.g. finalizer or metadata update)
	// while the informer cache remains behind at the previous resourceVersion.
	live := &gwapiv1.GatewayClass{}
	require.NoError(t, w.api.Get(t.Context(), w.key, live))
	live.Finalizers = append(live.Finalizers, "gateway.envoyproxy.io/gatewayclass-controller")
	require.NoError(t, w.api.Update(t.Context(), live))

	// Applying Accepted=True hits a conflict on the stale cached resourceVersion.
	// Retrying against the API server must resolve the conflict and persist Accepted=True.
	w.u.apply(gatewayClassAcceptedUpdate(w.key, true, string(gwapiv1.GatewayClassReasonAccepted), "Valid GatewayClass", 1))

	got := &gwapiv1.GatewayClass{}
	require.NoError(t, w.api.Get(t.Context(), w.key, got))
	require.Len(t, got.Status.Conditions, 1)
	require.Equal(t, metav1.ConditionTrue, got.Status.Conditions[0].Status)
	require.Equal(t, string(gwapiv1.GatewayClassReasonAccepted), got.Status.Conditions[0].Reason)
}

func TestStatusUpdateConflictRetryDoesNotSkipOnStaleCacheAfterExternalStatusChange(t *testing.T) {
	var w *gatewayClassStatusWriter
	var intermediate *gwapiv1.GatewayClass

	w = newGatewayClassStatusWriter(t, &interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResource string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			err := c.SubResource(subResource).Update(ctx, obj, opts...)
			if kerrors.IsConflict(err) && intermediate != nil {
				// Simulate the cache advancing to an intermediate version (Accepted=True)
				// that is still behind the live API server state (Accepted=False).
				w.cache.snapshot = intermediate
				intermediate = nil
			}
			return err
		},
	})

	// Cache holds the initial empty-status object (RV 1).
	w.catchUp()

	// Simulate status transitions on the API server not recorded in u.lastWritten:
	// first Accepted=True (captured as intermediate cache state), then Accepted=False (live API state).
	live := &gwapiv1.GatewayClass{}
	require.NoError(t, w.api.Get(t.Context(), w.key, live))
	live.Status.Conditions = []metav1.Condition{{
		Type:               string(gwapiv1.GatewayClassConditionStatusAccepted),
		Status:             metav1.ConditionTrue,
		Reason:             string(gwapiv1.GatewayClassReasonAccepted),
		Message:            "Valid GatewayClass",
		ObservedGeneration: 1,
	}}
	require.NoError(t, w.api.Status().Update(t.Context(), live))
	intermediate = live.DeepCopy()

	live.Status.Conditions = []metav1.Condition{{
		Type:               string(gwapiv1.GatewayClassConditionStatusAccepted),
		Status:             metav1.ConditionFalse,
		Reason:             string(gwapiv1.GatewayClassReasonInvalidParameters),
		Message:            "envoyproxy not found",
		ObservedGeneration: 1,
	}}
	require.NoError(t, w.api.Status().Update(t.Context(), live))

	// Attempt 1 hits a conflict on RV 1; during retry, the cache shows the stale intermediate Accepted=True.
	// Reading from the API server on conflict retry ensures we observe Accepted=False and write Accepted=True.
	w.u.apply(gatewayClassAcceptedUpdate(w.key, true, string(gwapiv1.GatewayClassReasonAccepted), "Valid GatewayClass", 1))

	got := &gwapiv1.GatewayClass{}
	require.NoError(t, w.api.Get(t.Context(), w.key, got))
	require.Len(t, got.Status.Conditions, 1)
	require.Equal(t, metav1.ConditionTrue, got.Status.Conditions[0].Status)
	require.Equal(t, string(gwapiv1.GatewayClassReasonAccepted), got.Status.Conditions[0].Reason)
}

func TestStatusUpdateConflictRetryWhenObjectDeleted(t *testing.T) {
	var w *gatewayClassStatusWriter
	deleted := false

	w = newGatewayClassStatusWriter(t, &interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResource string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			if !deleted {
				deleted = true
				require.NoError(t, w.api.Delete(ctx, obj.DeepCopyObject().(client.Object)))
				return kerrors.NewConflict(schema.GroupResource{Resource: "gatewayclasses"}, obj.GetName(), fmt.Errorf("deleted concurrently"))
			}
			return c.SubResource(subResource).Update(ctx, obj, opts...)
		},
	})

	// Keep the object in the lagging cache while deleting it on the API server upon conflict.
	w.catchUp()
	w.u.apply(gatewayClassAcceptedUpdate(w.key, true, string(gwapiv1.GatewayClassReasonAccepted), "Valid GatewayClass", 1))

	got := &gwapiv1.GatewayClass{}
	require.True(t, kerrors.IsNotFound(w.api.Get(t.Context(), w.key, got)))
}

func TestStatusUpdateConflictRetryAPIServerError(t *testing.T) {
	var w *gatewayClassStatusWriter
	conflictOnce := true
	apiGetErrOnce := true

	w = newGatewayClassStatusWriter(t, &interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if !conflictOnce && apiGetErrOnce {
				apiGetErrOnce = false
				return kerrors.NewTooManyRequests("throttled", 1)
			}
			return c.Get(ctx, key, obj, opts...)
		},
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResource string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			if conflictOnce {
				conflictOnce = false
				return kerrors.NewConflict(schema.GroupResource{Resource: "gatewayclasses"}, obj.GetName(), fmt.Errorf("concurrent write"))
			}
			return c.SubResource(subResource).Update(ctx, obj, opts...)
		},
	})

	w.catchUp()
	w.u.apply(gatewayClassAcceptedUpdate(w.key, true, string(gwapiv1.GatewayClassReasonAccepted), "Valid GatewayClass", 1))

	got := &gwapiv1.GatewayClass{}
	require.NoError(t, w.api.Get(t.Context(), w.key, got))
	require.Len(t, got.Status.Conditions, 1)
	require.Equal(t, metav1.ConditionTrue, got.Status.Conditions[0].Status)
}

func TestStatusUpdateFallsBackToAPIServerOnCacheNotFound(t *testing.T) {
	key := types.NamespacedName{Name: "gc"}
	api := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithObjects(newGatewayClass(key.Name, 1)).
		WithStatusSubresource(&gwapiv1.GatewayClass{}).
		Build()
	emptyCache := fakeclient.NewClientBuilder().
		WithScheme(envoygateway.GetScheme()).
		WithStatusSubresource(&gwapiv1.GatewayClass{}).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, _ client.Client, subResource string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				return api.SubResource(subResource).Update(ctx, obj, opts...)
			},
		}).
		Build()

	u := NewUpdateHandler(logr.Discard(), emptyCache, api)
	u.apply(gatewayClassAcceptedUpdate(key, true, string(gwapiv1.GatewayClassReasonAccepted), "Valid GatewayClass", 1))

	got := &gwapiv1.GatewayClass{}
	require.NoError(t, api.Get(t.Context(), key, got))
	require.Len(t, got.Status.Conditions, 1)
	require.Equal(t, metav1.ConditionTrue, got.Status.Conditions[0].Status)
}
