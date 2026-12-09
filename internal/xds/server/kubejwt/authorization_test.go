// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubejwt

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
	authenticationv1 "k8s.io/api/authentication/v1"
	ktypes "k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/xds/cache"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

// fakeBindings is a BindingSource whose snapshot versions are visible to tests.
// It follows the snapshot cache's rules: an irKey gets a new epoch when it is
// first published, republished after a removal, or rebound to another account.
type fakeBindings struct {
	mu       sync.Mutex
	epoch    uint64
	version  int
	current  map[string]cache.ServiceAccountBinding
	versions map[string]map[string]cache.ServiceAccountBinding
}

func newFakeBindings() *fakeBindings {
	return &fakeBindings{
		current:  map[string]cache.ServiceAccountBinding{},
		versions: map[string]map[string]cache.ServiceAccountBinding{},
	}
}

// publish records a new snapshot of cluster for sa and returns its version.
func (f *fakeBindings) publish(cluster string, sa ktypes.NamespacedName) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.current[cluster]
	if !ok || b.ServiceAccount != sa {
		f.epoch++
		b = cache.ServiceAccountBinding{ServiceAccount: sa, Epoch: f.epoch}
		f.current[cluster] = b
		f.versions[cluster] = map[string]cache.ServiceAccountBinding{}
	}
	f.version++
	version := "v" + strconv.Itoa(f.version)
	f.versions[cluster][version] = b
	return version
}

func (f *fakeBindings) remove(cluster string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.current, cluster)
	delete(f.versions, cluster)
}

func (f *fakeBindings) ServiceAccountBinding(cluster string) (cache.ServiceAccountBinding, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.current[cluster]
	return b, ok
}

func (f *fakeBindings) ServiceAccountBindingForVersion(cluster, version string) (cache.ServiceAccountBinding, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.versions[cluster][version]
	return b, ok
}

func newTestAuthorizedInterceptor(t *testing.T) (*JWTAuthInterceptor, *fakeBindings) {
	t.Helper()
	bindings := newFakeBindings()
	interceptor := newTestInterceptor(t)
	interceptor.bindings = bindings
	return interceptor, bindings
}

func sa(namespace, name string) ktypes.NamespacedName {
	return ktypes.NamespacedName{Namespace: namespace, Name: name}
}

func sotwResponse(version string) *discoveryv3.DiscoveryResponse {
	return &discoveryv3.DiscoveryResponse{VersionInfo: version}
}

func deltaResponse(version string) *discoveryv3.DeltaDiscoveryResponse {
	return &discoveryv3.DeltaDiscoveryResponse{SystemVersionInfo: version}
}

func authContext() context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "Bearer test-token"))
}

func TestSameNamespacePodNameInsufficient(t *testing.T) {
	interceptor, bindings := newTestAuthorizedInterceptor(t)
	bindings.publish("default/eg", sa("default", "eg"))
	ctx := authContext()
	request := func() *discoveryv3.DiscoveryRequest {
		return &discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: "default/eg"}}
	}

	// The fake token is genuinely valid and bound to its own pod, so the pod-name check in isolation passes.
	interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:default:fake-sa")
	_, err := interceptor.validateKubeJWT(context.Background(), "test-token", "pod-1", "system:serviceaccount:default:fake-sa")
	require.NoError(t, err)

	// The full authorization still rejects it: default/eg resolves to the eg
	// service account, and the fake identity does not match.
	ws := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
	require.Equal(t, codes.PermissionDenied, status.Code(ws.RecvMsg(request())))

	interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:default:eg")
	ws = newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
	require.NoError(t, ws.RecvMsg(request()))
}

func TestAuthorize(t *testing.T) {
	bindings := map[string]ktypes.NamespacedName{
		"tenant-a/gateway-1": sa("tenant-a", "gateway-1"),
		"tenant-a/gateway-2": sa("tenant-a", "custom-sa"),
		"tenant-a/gateway-3": sa("tenant-a", "custom-sa"),
		"tenant-b/gateway-1": sa("tenant-b", "gateway-1"),
		"invalid/empty":      {},
		"invalid/namespace":  {Name: "gateway-1"},
		"invalid/name":       {Namespace: "tenant-a"},
	}

	for _, tt := range []struct {
		name      string
		bindings  map[string]ktypes.NamespacedName
		nilLookup bool
		// epochOf names the cluster whose current epoch the node holds;
		// defaults to the node's own cluster.
		epochOf string
		node    *authorizedNode
		want    codes.Code
	}{
		{
			name: "default SA",
			node: &authorizedNode{cluster: "tenant-a/gateway-1", serviceAccount: "system:serviceaccount:tenant-a:gateway-1"},
			want: codes.OK,
		},
		{
			name: "custom SA",
			node: &authorizedNode{cluster: "tenant-a/gateway-2", serviceAccount: "system:serviceaccount:tenant-a:custom-sa"},
			want: codes.OK,
		},
		{
			name: "explicitly shared SA",
			node: &authorizedNode{cluster: "tenant-a/gateway-3", serviceAccount: "system:serviceaccount:tenant-a:custom-sa"},
			want: codes.OK,
		},
		{
			name:    "shared SA holding the epoch of another gateway",
			epochOf: "tenant-a/gateway-2",
			node:    &authorizedNode{cluster: "tenant-a/gateway-3", serviceAccount: "system:serviceaccount:tenant-a:custom-sa"},
			want:    codes.PermissionDenied,
		},
		{
			name: "cross namespace",
			node: &authorizedNode{cluster: "tenant-b/gateway-1", serviceAccount: "system:serviceaccount:tenant-a:gateway-1"},
			want: codes.PermissionDenied,
		},
		{
			name: "same namespace other gateway",
			node: &authorizedNode{cluster: "tenant-a/gateway-2", serviceAccount: "system:serviceaccount:tenant-a:gateway-1"},
			want: codes.PermissionDenied,
		},
		{
			name: "custom SA replaces default",
			node: &authorizedNode{cluster: "tenant-a/gateway-2", serviceAccount: "system:serviceaccount:tenant-a:gateway-2"},
			want: codes.PermissionDenied,
		},
		{
			name: "shared SA cannot access unrelated gateway",
			node: &authorizedNode{cluster: "tenant-a/gateway-1", serviceAccount: "system:serviceaccount:tenant-a:custom-sa"},
			want: codes.PermissionDenied,
		},
		{
			name: "unknown cluster",
			node: &authorizedNode{cluster: "tenant-a/missing", serviceAccount: "system:serviceaccount:tenant-a:missing"},
			want: codes.PermissionDenied,
		},
		{
			name: "empty cluster",
			node: &authorizedNode{},
			want: codes.PermissionDenied,
		},
		{
			name: "empty registry entry",
			node: &authorizedNode{cluster: "invalid/empty"},
			want: codes.PermissionDenied,
		},
		{
			name: "missing namespace",
			node: &authorizedNode{cluster: "invalid/namespace"},
			want: codes.PermissionDenied,
		},
		{
			name: "missing name",
			node: &authorizedNode{cluster: "invalid/name"},
			want: codes.PermissionDenied,
		},
		{
			name:     "binding rotated away from authorized SA",
			bindings: map[string]ktypes.NamespacedName{"tenant-a/gateway-1": sa("tenant-a", "rotated-sa")},
			node:     &authorizedNode{cluster: "tenant-a/gateway-1", serviceAccount: "system:serviceaccount:tenant-a:gateway-1"},
			want:     codes.PermissionDenied,
		},
		{
			name:     "binding deleted",
			bindings: map[string]ktypes.NamespacedName{},
			node:     &authorizedNode{cluster: "tenant-a/gateway-1", serviceAccount: "system:serviceaccount:tenant-a:gateway-1"},
			want:     codes.PermissionDenied,
		},
		{
			name:      "lookup not initialized",
			nilLookup: true,
			node:      &authorizedNode{cluster: "tenant-a/gateway-1", serviceAccount: "system:serviceaccount:tenant-a:gateway-1"},
			want:      codes.Unavailable,
		},
		{
			name: "nil node",
			node: nil,
			want: codes.Unauthenticated,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			interceptor, fake := newTestAuthorizedInterceptor(t)
			entries := tt.bindings
			if entries == nil {
				entries = bindings
			}
			for cluster, account := range entries {
				fake.publish(cluster, account)
			}
			if tt.node != nil {
				epochOf := tt.epochOf
				if epochOf == "" {
					epochOf = tt.node.cluster
				}
				binding, _ := fake.ServiceAccountBinding(epochOf)
				tt.node.epoch = binding.Epoch
				// A fresh review keeps revalidation out of these cases.
				tt.node.reviewedAt = time.Now()
			}
			if tt.nilLookup {
				interceptor.bindings = nil
			}
			require.Equal(t, tt.want, status.Code(interceptor.authorize(context.Background(), tt.node)))
		})
	}
}

func TestStreamAuthorization(t *testing.T) {
	for _, protocol := range []struct {
		name    string
		request func(*corev3.Node) any
	}{
		{name: "SotW", request: func(node *corev3.Node) any { return &discoveryv3.DiscoveryRequest{Node: node} }},
		{name: "Delta", request: func(node *corev3.Node) any { return &discoveryv3.DeltaDiscoveryRequest{Node: node} }},
	} {
		t.Run(protocol.name, func(t *testing.T) {
			interceptor, bindings := newTestAuthorizedInterceptor(t)
			bindings.publish("tenant-a/gateway-1", sa("tenant-a", "custom-sa"))
			interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:tenant-a:custom-sa")
			ctx := authContext()
			ws := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)

			node := &corev3.Node{Id: "pod-1", Cluster: "tenant-a/gateway-1"}
			require.NoError(t, ws.RecvMsg(protocol.request(node)))
			assert.Equal(t, "tenant-a/gateway-1/pod-1", node.Id)
			require.NoError(t, ws.RecvMsg(protocol.request(nil)))

			repeated := &corev3.Node{Id: "pod-1", Cluster: "tenant-a/gateway-1"}
			require.NoError(t, ws.RecvMsg(protocol.request(repeated)))
			assert.Equal(t, node.Id, repeated.Id)

			for _, changed := range []*corev3.Node{
				{Id: "pod-2", Cluster: "tenant-a/gateway-1"},
				{Id: "pod-1", Cluster: "tenant-b/gateway-1"},
				{Id: "pod-1", Cluster: "tenant-a/gateway-2"},
				{Id: node.Id, Cluster: node.Cluster},
				{},
			} {
				err := ws.RecvMsg(protocol.request(changed))
				require.Equal(t, codes.PermissionDenied, status.Code(err))
			}
			bindings.publish(node.Cluster, sa("tenant-a", "replacement-sa"))
			require.Equal(t, codes.PermissionDenied, status.Code(ws.RecvMsg(protocol.request(nil))))
			bindings.remove(node.Cluster)
			require.Equal(t, codes.PermissionDenied, status.Code(ws.RecvMsg(protocol.request(nil))))
		})
	}
}

func TestUnaryAuthorization(t *testing.T) {
	for _, tt := range []struct {
		name   string
		caller string
		code   codes.Code
	}{
		{name: "authorized custom SA", caller: "system:serviceaccount:tenant-a:custom-sa", code: codes.OK},
		{name: "different namespace", caller: "system:serviceaccount:tenant-b:custom-sa", code: codes.PermissionDenied},
		{name: "different SA", caller: "system:serviceaccount:tenant-a:other-sa", code: codes.PermissionDenied},
	} {
		t.Run(tt.name, func(t *testing.T) {
			interceptor, bindings := newTestAuthorizedInterceptor(t)
			version := bindings.publish("tenant-a/gateway-1", sa("tenant-a", "custom-sa"))
			interceptor.clientset = newTestTokenReviewClient(t, tt.caller)
			req := &discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: "tenant-a/gateway-1"}}
			called := false
			result, err := interceptor.Unary()(authContext(), req, &grpc.UnaryServerInfo{}, func(_ context.Context, _ any) (any, error) {
				called = true
				assert.Equal(t, "tenant-a/gateway-1/pod-1", req.Node.Id)
				return sotwResponse(version), nil
			})
			require.Equal(t, tt.code, status.Code(err))
			assert.Equal(t, tt.code == codes.OK, called)
			if tt.code != codes.OK {
				assert.Nil(t, result)
			}
		})
	}
}

// TestUnaryRotationDuringFetchRejected covers a fetch that authenticated before
// the account rotated and was answered from the replacement's snapshot.
func TestUnaryRotationDuringFetchRejected(t *testing.T) {
	interceptor, bindings := newTestAuthorizedInterceptor(t)
	const cluster = "tenant-a/gateway-1"
	bindings.publish(cluster, sa("tenant-a", "original-sa"))
	interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:tenant-a:original-sa")
	req := &discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: cluster}}

	result, err := interceptor.Unary()(authContext(), req, &grpc.UnaryServerInfo{}, func(_ context.Context, _ any) (any, error) {
		replacement := bindings.publish(cluster, sa("tenant-a", "replacement-sa"))
		return sotwResponse(replacement), nil
	})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Nil(t, result)
}

func TestResponseAuthorization(t *testing.T) {
	const cluster = "tenant-a/gateway-1"
	for _, protocol := range []struct {
		name     string
		response func(string) any
	}{
		{name: "SotW", response: func(v string) any { return sotwResponse(v) }},
		{name: "Delta", response: func(v string) any { return deltaResponse(v) }},
	} {
		t.Run(protocol.name, func(t *testing.T) {
			interceptor, bindings := newTestAuthorizedInterceptor(t)
			original := bindings.publish(cluster, sa("tenant-a", "original-sa"))
			reviewer, _ := newFakeTokenReviewer(t, &authenticationv1.TokenReviewStatus{
				Authenticated: true, User: testUser("system:serviceaccount:tenant-a:original-sa"),
			})
			interceptor.clientset = reviewer
			ctx := authContext()
			ws := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
			require.NoError(t, ws.RecvMsg(&discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: cluster}}))

			require.NoError(t, ws.SendMsg(protocol.response(original)))
			// Unversioned responses are only allowed when they carry nothing.
			require.NoError(t, ws.SendMsg(protocol.response("")))
			for _, invalid := range []any{
				&discoveryv3.DiscoveryResponse{Resources: []*anypb.Any{{}}},
				&discoveryv3.DeltaDiscoveryResponse{Resources: []*discoveryv3.Resource{{Name: "secret"}}},
				protocol.response("unknown"),
				&discoveryv3.DiscoveryRequest{},
			} {
				require.Error(t, ws.SendMsg(invalid))
			}

			// The rotation is published while the stream is open: the
			// replacement's snapshot must never reach the original account.
			replacement := bindings.publish(cluster, sa("tenant-a", "replacement-sa"))
			require.Equal(t, codes.PermissionDenied, status.Code(ws.SendMsg(protocol.response(replacement))))

			// A snapshot of another cluster is never authorized.
			other := bindings.publish("tenant-a/gateway-2", sa("tenant-a", "original-sa"))
			require.Equal(t, codes.PermissionDenied, status.Code(ws.SendMsg(protocol.response(other))))
		})
	}
}

// TestRotatedAccountCannotReceivePreviousSnapshot covers the window in which the
// replacement account is already bound but nodes still hold the previous
// account's snapshot.
func TestRotatedAccountCannotReceivePreviousSnapshot(t *testing.T) {
	interceptor, bindings := newTestAuthorizedInterceptor(t)
	const cluster = "tenant-a/gateway-1"
	original := bindings.publish(cluster, sa("tenant-a", "original-sa"))
	replacement := bindings.publish(cluster, sa("tenant-a", "replacement-sa"))
	interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:tenant-a:replacement-sa")
	ctx := authContext()
	ws := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
	require.NoError(t, ws.RecvMsg(&discoveryv3.DeltaDiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: cluster}}))

	require.Equal(t, codes.PermissionDenied, status.Code(ws.SendMsg(deltaResponse(original))))
	require.NoError(t, ws.SendMsg(deltaResponse(replacement)))
}

// TestRecreatedBindingRevokesStreams covers a binding deleted and recreated for
// an account with the same name: streams of the deleted binding stay revoked.
func TestRecreatedBindingRevokesStreams(t *testing.T) {
	interceptor, bindings := newTestAuthorizedInterceptor(t)
	const cluster = "tenant-a/gateway-1"
	account := sa("tenant-a", "gateway-1")
	bindings.publish(cluster, account)
	interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:tenant-a:gateway-1")
	ctx := authContext()
	ws := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
	require.NoError(t, ws.RecvMsg(&discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: cluster}}))

	bindings.remove(cluster)
	recreated := bindings.publish(cluster, account)
	require.Equal(t, codes.PermissionDenied, status.Code(ws.SendMsg(sotwResponse(recreated))))
	require.Equal(t, codes.PermissionDenied, status.Code(ws.RecvMsg(&discoveryv3.DiscoveryRequest{})))

	// A new stream authenticates under the new binding.
	ws = newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
	require.NoError(t, ws.RecvMsg(&discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: cluster}}))
	require.NoError(t, ws.SendMsg(sotwResponse(recreated)))
}

func TestStreamRevalidation(t *testing.T) {
	const (
		cluster  = "tenant-a/gateway-1"
		username = "system:serviceaccount:tenant-a:gateway-1"
	)
	for _, tt := range []struct {
		name   string
		review func(*authenticationv1.TokenReviewStatus)
		want   codes.Code
	}{
		{name: "unchanged account", review: func(*authenticationv1.TokenReviewStatus) {}, want: codes.OK},
		{
			name:   "account recreated with the same name",
			review: func(s *authenticationv1.TokenReviewStatus) { s.User.UID = "uid-recreated" },
			want:   codes.PermissionDenied,
		},
		{
			name:   "token no longer valid",
			review: func(s *authenticationv1.TokenReviewStatus) { s.Error = "token has expired"; s.Authenticated = false },
			want:   codes.Unauthenticated,
		},
		{
			name: "pod deleted",
			review: func(s *authenticationv1.TokenReviewStatus) {
				s.Error = "pod does not exist"
				s.Authenticated = false
			},
			want: codes.Unauthenticated,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			interceptor, bindings := newTestAuthorizedInterceptor(t)
			interceptor.reviewInterval = time.Hour
			version := bindings.publish(cluster, sa("tenant-a", "gateway-1"))
			valid := authenticationv1.TokenReviewStatus{Authenticated: true, User: testUser(username)}
			clientset, reviewer := newFakeTokenReviewer(t, &valid)
			interceptor.clientset = clientset
			ctx := authContext()
			ws := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
			require.NoError(t, ws.RecvMsg(&discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: cluster}}))
			reviews := reviewer.count()

			changed := valid
			changed.User = testUser(username)
			tt.review(&changed)
			reviewer.set(&changed)

			// Within the interval the token is not reviewed again.
			require.NoError(t, ws.SendMsg(sotwResponse(version)))
			require.Equal(t, reviews, reviewer.count())

			// Once the interval passed, the next response re-reviews the token.
			ws.node.Load().reviewedAt = time.Now().Add(-2 * time.Hour)
			require.Equal(t, tt.want, status.Code(ws.SendMsg(sotwResponse(version))))
			require.Equal(t, reviews+1, reviewer.count())
		})
	}
}

func testSecret(name, value string) *tlsv3.Secret {
	return &tlsv3.Secret{
		Name: name,
		Type: &tlsv3.Secret_GenericSecret{
			GenericSecret: &tlsv3.GenericSecret{
				Secret: &corev3.DataSource{Specifier: &corev3.DataSource_InlineString{InlineString: value}},
			},
		},
	}
}

func TestAuthorizedSnapshotIsolation(t *testing.T) {
	interceptor := newTestInterceptor(t)
	snapshots := cache.NewSnapshotCache(true, interceptor.logger)
	interceptor.bindings = snapshots
	ctx := authContext()
	const typeURL = resourcev3.SecretType

	for index, namespace := range []string{"tenant-a", "tenant-b"} {
		cluster := namespace + "/gateway-1"
		interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:"+namespace+":gateway-1")
		secret := testSecret(namespace+"-secret", namespace)
		require.NoError(t, snapshots.GenerateNewSnapshot(cluster, sa(namespace, "gateway-1"), types.XdsResources{typeURL: {secret}}, ctx))

		req := &discoveryv3.DiscoveryRequest{
			Node:    &corev3.Node{Id: "pod-1", Cluster: cluster},
			TypeUrl: typeURL,
		}
		stream := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
		require.NoError(t, stream.RecvMsg(req))
		streamID := int64(index + 1)
		require.NoError(t, snapshots.OnStreamOpen(ctx, streamID, typeURL))
		require.NoError(t, snapshots.OnStreamRequest(ctx, streamID, req))
		snapshot, err := snapshots.GetSnapshot(req.Node.Id)
		require.NoError(t, err)
		require.Len(t, snapshot.GetResources(typeURL), 1)
		require.Contains(t, snapshot.GetResources(typeURL), secret.Name)

		fetch := &discoveryv3.DiscoveryRequest{
			Node:    &corev3.Node{Id: "pod-1", Cluster: cluster},
			TypeUrl: typeURL,
		}
		// Like the go-control-plane server, the handler returns the
		// converted xDS response.
		response, err := interceptor.Unary()(ctx, fetch, &grpc.UnaryServerInfo{}, func(ctx context.Context, _ any) (any, error) {
			cached, err := snapshots.Fetch(ctx, fetch)
			if err != nil {
				return nil, err
			}
			return cached.GetDiscoveryResponse()
		})
		require.NoError(t, err)
		xdsResponse, ok := response.(*discoveryv3.DiscoveryResponse)
		require.True(t, ok)
		require.Len(t, xdsResponse.Resources, 1)
		var got tlsv3.Secret
		require.NoError(t, xdsResponse.Resources[0].UnmarshalTo(&got))
		require.Equal(t, secret.Name, got.Name)
	}
	snapshot, err := snapshots.GetSnapshot("tenant-a/gateway-1/pod-1")
	require.NoError(t, err)
	require.Contains(t, snapshot.GetResources(typeURL), "tenant-a-secret")
}

// bindingSourceFunc adapts functions to a BindingSource.
type bindingSourceFunc struct {
	current func(string) (cache.ServiceAccountBinding, bool)
	version func(string, string) (cache.ServiceAccountBinding, bool)
}

func (b bindingSourceFunc) ServiceAccountBinding(cluster string) (cache.ServiceAccountBinding, bool) {
	return b.current(cluster)
}

func (b bindingSourceFunc) ServiceAccountBindingForVersion(cluster, version string) (cache.ServiceAccountBinding, bool) {
	return b.version(cluster, version)
}

func TestBindingChangeDuringTokenReviewRejected(t *testing.T) {
	interceptor, bindings := newTestAuthorizedInterceptor(t)
	bindings.publish("tenant-a/gateway-1", sa("tenant-a", "gateway-1"))
	interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:tenant-a:gateway-1")

	// Simulate the cluster binding changing while the TokenReview call is in
	// flight: the first lookup authorizes gateway-1's service account, every
	// later lookup resolves to a rebinding of the same account.
	calls := 0
	interceptor.bindings = bindingSourceFunc{
		current: func(cluster string) (cache.ServiceAccountBinding, bool) {
			calls++
			if calls > 1 {
				b, ok := bindings.ServiceAccountBinding(cluster)
				b.Epoch++
				return b, ok
			}
			return bindings.ServiceAccountBinding(cluster)
		},
		version: bindings.ServiceAccountBindingForVersion,
	}

	_, err := interceptor.authenticate(authContext(), &discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: "tenant-a/gateway-1"}})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.GreaterOrEqual(t, calls, 2)
}

func TestPushedUpdateAfterRevocationRejected(t *testing.T) {
	interceptor, bindings := newTestAuthorizedInterceptor(t)
	version := bindings.publish("tenant-a/gateway-1", sa("tenant-a", "gateway-1"))
	interceptor.clientset = newTestTokenReviewClient(t, "system:serviceaccount:tenant-a:gateway-1")
	ctx := authContext()

	// No pushes before the first authenticated request.
	ws := newWrappedStream(&mockServerStream{ctx: ctx}, ctx, interceptor)
	require.Equal(t, codes.Unauthenticated, status.Code(ws.SendMsg(sotwResponse(version))))

	require.NoError(t, ws.RecvMsg(&discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: "tenant-a/gateway-1"}}))
	require.NoError(t, ws.SendMsg(sotwResponse(version)))

	// Rotating the binding while the stream is idle blocks the next push,
	// not only the next client message.
	rotated := bindings.publish("tenant-a/gateway-1", sa("tenant-a", "rotated-sa"))
	require.Equal(t, codes.PermissionDenied, status.Code(ws.SendMsg(sotwResponse(rotated))))
	require.Equal(t, codes.PermissionDenied, status.Code(ws.SendMsg(sotwResponse(version))))
}
