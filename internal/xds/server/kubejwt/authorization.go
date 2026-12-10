// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubejwt

import (
	"context"
	"sync"
	"time"

	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"

	"github.com/envoyproxy/gateway/internal/xds/cache"
)

// BindingSource reports which service account the snapshots of an irKey were published for.
// It must support concurrent calls. The xDS snapshot cache implements it, so that
// authorization follows the snapshots actually served rather than a separately
// published view of the infrastructure that may lag or lead them.
type BindingSource interface {
	// ServiceAccountBinding returns the binding of the latest snapshot of irKey,
	// or false if irKey has no snapshot.
	ServiceAccountBinding(irKey string) (cache.ServiceAccountBinding, bool)
	// ServiceAccountBindingForVersion returns the binding the given snapshot
	// version of irKey was published under, or false if it is unknown.
	ServiceAccountBindingForVersion(irKey, version string) (cache.ServiceAccountBinding, bool)
}

// authorizedNode is the identity a stream or unary call authenticated as.
type authorizedNode struct {
	nodeID  string
	cluster string
	// serviceAccount is the service account username the token was reviewed as,
	// and uid the UID of that account. Pinning the UID keeps a stream from
	// outliving its account when one with the same name is recreated.
	serviceAccount string
	uid            string
	// epoch is the binding epoch the node authenticated under; a stream must not
	// receive snapshots of a later binding of its cluster, even one for an
	// account with the same name.
	epoch uint64

	// token and reviewedAt let a long-lived stream re-review its credential.
	token      string
	mu         sync.Mutex
	reviewedAt time.Time
}

func (i *JWTAuthInterceptor) currentBinding(cluster string) (cache.ServiceAccountBinding, string, error) {
	if i.bindings == nil {
		return cache.ServiceAccountBinding{}, "", status.Error(codes.Unavailable, "xDS authorization registry is not initialized")
	}
	binding, ok := i.bindings.ServiceAccountBinding(cluster)
	if !ok {
		return cache.ServiceAccountBinding{}, "", status.Error(codes.PermissionDenied, "node cluster is not authorized")
	}
	account, err := bindingUsername(binding)
	if err != nil {
		return cache.ServiceAccountBinding{}, "", err
	}
	return binding, account, nil
}

func bindingUsername(binding cache.ServiceAccountBinding) (string, error) {
	sa := binding.ServiceAccount
	if sa.Namespace == "" || sa.Name == "" {
		return "", status.Error(codes.PermissionDenied, "node cluster is not authorized")
	}
	return serviceaccount.MakeUsername(sa.Namespace, sa.Name), nil
}

// matches reports whether binding authorizes node.
func (n *authorizedNode) matches(binding cache.ServiceAccountBinding) error {
	account, err := bindingUsername(binding)
	if err != nil {
		return err
	}
	if account != n.serviceAccount || binding.Epoch != n.epoch {
		return status.Error(codes.PermissionDenied, "service account is not authorized for node cluster")
	}
	return nil
}

// authorize checks that node is still bound to its cluster, and that its
// credential is still valid.
func (i *JWTAuthInterceptor) authorize(ctx context.Context, node *authorizedNode) error {
	if node == nil {
		return status.Error(codes.Unauthenticated, "node is not authenticated")
	}
	binding, _, err := i.currentBinding(node.cluster)
	if err != nil {
		return err
	}
	if err := node.matches(binding); err != nil {
		return err
	}
	return i.revalidate(ctx, node)
}

// authorizeResponse checks that the snapshot version msg was generated from was
// published for node's binding. Checking the exact version, rather than the
// latest binding, closes the window between a binding change and the delivery
// of responses computed from snapshots of either side of it.
func (i *JWTAuthInterceptor) authorizeResponse(ctx context.Context, node *authorizedNode, msg any) error {
	if err := i.authorize(ctx, node); err != nil {
		return err
	}
	version, hasResources, err := responseVersion(msg)
	if err != nil {
		return err
	}
	if version == "" {
		// A snapshot only versions the resource types it holds; responses for
		// any other type, such as the empty reply to an initial wildcard
		// subscription, carry no version and, by construction, no resources.
		if hasResources {
			return status.Error(codes.PermissionDenied, "response is not tied to an authorized snapshot")
		}
		return nil
	}
	binding, ok := i.bindings.ServiceAccountBindingForVersion(node.cluster, version)
	if !ok {
		return status.Error(codes.PermissionDenied, "snapshot is not authorized for node")
	}
	return node.matches(binding)
}

// revalidate re-reviews node's token once its last review is older than the
// revalidation interval, so a stream does not outlive its token, its pod, or
// its service account.
func (i *JWTAuthInterceptor) revalidate(ctx context.Context, node *authorizedNode) error {
	node.mu.Lock()
	defer node.mu.Unlock()

	if time.Since(node.reviewedAt) < i.revalidationInterval() {
		return nil
	}
	reviewed, err := i.validateKubeJWT(ctx, node.token, node.nodeID, node.serviceAccount)
	if err != nil {
		return err
	}
	if reviewed.UID != node.uid {
		return status.Error(codes.PermissionDenied, "service account was recreated")
	}
	node.reviewedAt = time.Now()
	return nil
}

func (i *JWTAuthInterceptor) revalidationInterval() time.Duration {
	if i.reviewInterval > 0 {
		return i.reviewInterval
	}
	return defaultRevalidationInterval
}

func (n *authorizedNode) apply(msg any) error {
	node, err := requestNode(msg)
	if err != nil {
		return err
	}
	if node == nil {
		return nil
	}
	if node.Id != n.nodeID || node.Cluster != n.cluster {
		return status.Error(codes.PermissionDenied, "node identity cannot change during a stream")
	}
	node.Id = n.cluster + "/" + n.nodeID
	return nil
}

// responseVersion returns the snapshot version of an xDS response and whether
// it carries any resources.
func responseVersion(msg any) (string, bool, error) {
	switch resp := msg.(type) {
	case *discoveryv3.DiscoveryResponse:
		return resp.GetVersionInfo(), len(resp.GetResources()) > 0, nil
	case *discoveryv3.DeltaDiscoveryResponse:
		return resp.GetSystemVersionInfo(), len(resp.GetResources()) > 0, nil
	default:
		return "", false, status.Errorf(codes.Internal, "unexpected response type: %T", msg)
	}
}
