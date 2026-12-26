// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"time"

	"github.com/go-logr/logr"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/metrics"
)

// Update contains an all the information needed to update an object's status.
// Send down a channel to the goroutine that actually writes the changes back.
type Update struct {
	NamespacedName types.NamespacedName
	Resource       client.Object
	Mutator        Mutator
}

// Mutator is an interface to hold mutator functions for status updates.
type Mutator interface {
	Mutate(obj client.Object) client.Object
}

// MutatorFunc is a function adaptor for Mutators.
type MutatorFunc func(client.Object) client.Object

// Mutate adapts the MutatorFunc to fit through the Mutator interface.
func (m MutatorFunc) Mutate(old client.Object) client.Object {
	if m == nil {
		return nil
	}

	return m(old)
}

// UpdateHandler holds the details required to actually write an Update back to the referenced object.
type UpdateHandler struct {
	log logr.Logger
	// client is the manager's cache-backed client used for reads and writes.
	client client.Client
	// apiReader is an uncached reader that reads straight from the API server.
	// It is used when the informer cache may lag behind the API server:
	// confirming a NotFound (issue #9536), confirming an apparently unchanged
	// status after our own write, and fetching the latest version when retrying
	// after a conflict error (issue #10847).
	apiReader     client.Reader
	updateChannel chan Update
	ready         chan struct{}
	// Only the Start goroutine touches lastWritten, so it needs no lock.
	lastWritten map[types.UID]lastWrite
}

// lastWrite records a status write of the handler.
type lastWrite struct {
	resourceVersion string
	at              time.Time
}

// lastWriteTTL is how long a record of a status write is kept. The record is only needed until the
// cache has seen the write, which takes far less.
const lastWriteTTL = time.Minute

func NewUpdateHandler(log logr.Logger, client client.Client, apiReader client.Reader) *UpdateHandler {
	u := &UpdateHandler{
		log:           log,
		client:        client,
		apiReader:     apiReader,
		updateChannel: make(chan Update, 1000),
		ready:         make(chan struct{}),
		lastWritten:   make(map[types.UID]lastWrite),
	}

	return u
}

// statusRetryBackoff paces retries after conflicts and after errors that usually clear
// up on their own, such as API server timeouts, throttling or a brief outage. It waits
// about 1.5s in total, because every other status write queues up behind the one being retried.
var statusRetryBackoff = wait.Backoff{
	Steps:    5,
	Duration: 100 * time.Millisecond,
	Factor:   2.0,
	Jitter:   0.1,
}

// cacheMayLag reports whether obj, read from the cache, may not show this handler's last write of it yet.
func (u *UpdateHandler) cacheMayLag(obj client.Object) bool {
	last, ok := u.lastWritten[obj.GetUID()]
	return ok && last.resourceVersion != obj.GetResourceVersion()
}

// expireLastWrites drops the records of writes older than lastWriteTTL. Most records are never
// looked up again: an object's last update is usually a write.
func (u *UpdateHandler) expireLastWrites(now time.Time) {
	for uid, w := range u.lastWritten {
		if now.Sub(w.at) >= lastWriteTTL {
			delete(u.lastWritten, uid)
		}
	}
}

func (u *UpdateHandler) apply(update Update) {
	var (
		startTime = time.Now()
		obj       = update.Resource
		objKind   = KindOf(obj)
	)
	log := u.log.WithValues("name", update.NamespacedName.Name,
		"namespace", update.NamespacedName.Namespace, "kind", objKind)
	defer func() {
		updateDuration := time.Since(startTime)
		statusUpdateDurationSeconds.With(kindLabel.Value(objKind)).Record(updateDuration.Seconds())
	}()

	useAPIReader := false
	if err := retry.OnError(statusRetryBackoff, func(err error) bool {
		if kerrors.IsConflict(err) {
			// A conflict means the cached resourceVersion is stale; read directly from
			// the API server on retry so we do not loop on a lagging cache or skip the
			// write based on a stale cached status.
			useAPIReader = true
			statusUpdateTotal.WithFailure(metrics.ReasonConflict, kindLabel.Value(objKind)).Increment()
			log.Info("retrying status update after a conflict error", "error", err.Error())
			return true
		}
		if isTransientError(err) {
			statusUpdateTotal.WithFailure(metrics.ReasonTransient, kindLabel.Value(objKind)).Increment()
			log.Info("retrying status update after a transient error", "error", err.Error())
			return true
		}
		return false
	}, func() error {
		// Get the resource.
		readFromAPIServer := useAPIReader
		if readFromAPIServer {
			if err := u.apiReader.Get(context.Background(), update.NamespacedName, obj); err != nil {
				if kerrors.IsNotFound(err) {
					return nil // The object is genuinely gone.
				}
				return err
			}
		} else if err := u.client.Get(context.Background(), update.NamespacedName, obj); err != nil {
			if !kerrors.IsNotFound(err) {
				return err
			}
			// The cache-backed client may not have a freshly-created object yet.
			// Confirm against the API server before dropping the status write;
			// otherwise the update is silently lost under high cache churn, leaving
			// the object with an empty status until a controller restart (issue #9536).
			if err := u.apiReader.Get(context.Background(), update.NamespacedName, obj); err != nil {
				if kerrors.IsNotFound(err) {
					return nil // The object is genuinely gone.
				}
				return err
			}
			readFromAPIServer = true
		}

		newObj := update.Mutator.Mutate(obj)

		if !readFromAPIServer && isStatusEqual(obj, newObj) && u.cacheMayLag(obj) {
			// The cache may still show a status the API server no longer has, so confirm against the server.
			if err := u.apiReader.Get(context.Background(), update.NamespacedName, obj); err != nil {
				if kerrors.IsNotFound(err) {
					return nil
				}
				return err
			}
			newObj = update.Mutator.Mutate(obj)
		}

		if isStatusEqual(obj, newObj) {
			log.Info("status unchanged, bypassing update")

			statusUpdateTotal.WithStatus(statusNoAction, kindLabel.Value(objKind)).Increment()
			return nil
		}

		newObj.SetUID(obj.GetUID())

		if err := u.client.Status().Update(context.Background(), newObj); err != nil {
			return err
		}
		u.lastWritten[newObj.GetUID()] = lastWrite{resourceVersion: newObj.GetResourceVersion(), at: time.Now()}
		return nil
	}); err != nil {
		log.Error(err, "unable to update status")

		statusUpdateTotal.WithFailure(metrics.ReasonError, kindLabel.Value(objKind)).Increment()
	} else {
		statusUpdateTotal.WithSuccess(kindLabel.Value(objKind)).Increment()
	}
}

func (u *UpdateHandler) NeedLeaderElection() bool {
	return true
}

// Start runs the goroutine to perform status writes.
func (u *UpdateHandler) Start(ctx context.Context) error {
	u.log.Info("started status update handler")
	defer u.log.Info("stopped status update handler")

	// Enable Updaters to start sending updates to this handler.
	close(u.ready)

	ticker := time.NewTicker(lastWriteTTL)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			u.expireLastWrites(now)
		case update := <-u.updateChannel:
			u.log.Info("received a status update", "namespace", update.NamespacedName.Namespace,
				"name", update.NamespacedName.Name, "kind", KindOf(update.Resource))

			u.apply(update)
		}
	}
}

// Writer retrieves the interface that should be used to write to the UpdateHandler.
func (u *UpdateHandler) Writer() Updater {
	return &UpdateWriter{
		updateChannel: u.updateChannel,
		ready:         u.ready,
	}
}

// Updater describes an interface to send status updates somewhere.
type Updater interface {
	Send(ctx context.Context, update Update)
}

// UpdateWriter takes status updates and sends these to the UpdateHandler via a channel.
type UpdateWriter struct {
	updateChannel chan<- Update
	ready         <-chan struct{}
}

// Send sends the given Update off to the update channel for writing by the UpdateHandler.
func (u *UpdateWriter) Send(ctx context.Context, update Update) {
	select {
	case <-ctx.Done():
		return
	case <-u.ready:
	}

	select {
	case <-ctx.Done():
	case u.updateChannel <- update:
	}
}

// isStatusEqual checks if two objects have equivalent status.
//
// Supported objects:
//
//	GatewayClasses
//	Gateway
//	HTTPRoute
//	TLSRoute
//	TCPRoute
//	UDPRoute
//	GRPCRoute
//	EnvoyPatchPolicy
//	ClientTrafficPolicy
//	BackendTrafficPolicy
//	SecurityPolicy
//	BackendTLSPolicy
//	EnvoyExtensionPolicy
//	Unstructured (for server extension policies)
func isStatusEqual(objA, objB interface{}) bool {
	opts := cmp.Options{
		cmpopts.IgnoreFields(metav1.Condition{}, "LastTransitionTime"),
		cmpopts.IgnoreMapEntries(func(k string, _ any) bool {
			return k == "lastTransitionTime"
		}),
	}
	switch a := objA.(type) {
	case *gwapiv1.GatewayClass:
		if b, ok := objB.(*gwapiv1.GatewayClass); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *gwapiv1.Gateway:
		if b, ok := objB.(*gwapiv1.Gateway); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *gwapiv1.HTTPRoute:
		if b, ok := objB.(*gwapiv1.HTTPRoute); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *gwapiv1.TLSRoute:
		if b, ok := objB.(*gwapiv1.TLSRoute); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *gwapiv1.TCPRoute:
		if b, ok := objB.(*gwapiv1.TCPRoute); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *gwapiv1.UDPRoute:
		if b, ok := objB.(*gwapiv1.UDPRoute); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *gwapiv1.GRPCRoute:
		if b, ok := objB.(*gwapiv1.GRPCRoute); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *egv1a1.EnvoyPatchPolicy:
		if b, ok := objB.(*egv1a1.EnvoyPatchPolicy); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *egv1a1.ClientTrafficPolicy:
		if b, ok := objB.(*egv1a1.ClientTrafficPolicy); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *egv1a1.BackendTrafficPolicy:
		if b, ok := objB.(*egv1a1.BackendTrafficPolicy); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *egv1a1.SecurityPolicy:
		if b, ok := objB.(*egv1a1.SecurityPolicy); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *gwapiv1.BackendTLSPolicy:
		if b, ok := objB.(*gwapiv1.BackendTLSPolicy); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *egv1a1.EnvoyExtensionPolicy:
		if b, ok := objB.(*egv1a1.EnvoyExtensionPolicy); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	case *unstructured.Unstructured:
		if b, ok := objB.(*unstructured.Unstructured); ok {
			if cmp.Equal(a.Object["status"], b.Object["status"], opts) {
				return true
			}
		}
	case *egv1a1.Backend:
		if b, ok := objB.(*egv1a1.Backend); ok {
			if cmp.Equal(a.Status, b.Status, opts) {
				return true
			}
		}
	}

	return false
}

// KindOf returns the known kind string for the given Kubernetes object,
// returns Unknown for the unsupported object.
//
// Supported objects:
//
//	GatewayClasses
//	Gateway
//	HTTPRoute
//	TLSRoute
//	TCPRoute
//	UDPRoute
//	GRPCRoute
//	EnvoyPatchPolicy
//	ClientTrafficPolicy
//	BackendTrafficPolicy
//	SecurityPolicy
//	BackendTLSPolicy
//	EnvoyExtensionPolicy
//	Unstructured (for Extension Policies)
func KindOf(obj interface{}) string {
	var kind string
	switch o := obj.(type) {
	case *gwapiv1.GatewayClass:
		kind = resource.KindGatewayClass
	case *gwapiv1.Gateway:
		kind = resource.KindGateway
	case *gwapiv1.HTTPRoute:
		kind = resource.KindHTTPRoute
	case *gwapiv1.TLSRoute:
		kind = resource.KindTLSRoute
	case *gwapiv1.TCPRoute:
		kind = resource.KindTCPRoute
	case *gwapiv1.UDPRoute:
		kind = resource.KindUDPRoute
	case *gwapiv1.GRPCRoute:
		kind = resource.KindGRPCRoute
	case *egv1a1.EnvoyPatchPolicy:
		kind = resource.KindEnvoyPatchPolicy
	case *egv1a1.ClientTrafficPolicy:
		kind = resource.KindClientTrafficPolicy
	case *egv1a1.BackendTrafficPolicy:
		kind = resource.KindBackendTrafficPolicy
	case *egv1a1.SecurityPolicy:
		kind = resource.KindSecurityPolicy
	case *egv1a1.EnvoyExtensionPolicy:
		kind = resource.KindEnvoyExtensionPolicy
	case *gwapiv1.BackendTLSPolicy:
		kind = resource.KindBackendTLSPolicy
	case *unstructured.Unstructured:
		kind = o.GetKind()
	case *egv1a1.Backend:
		kind = resource.KindBackend
	default:
		kind = "Unknown"
	}

	return kind
}
