// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubejwt

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	secretv3 "github.com/envoyproxy/go-control-plane/envoy/service/secret/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	serverv3 "github.com/envoyproxy/go-control-plane/pkg/server/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	authenticationv1 "k8s.io/api/authentication/v1"
	ktypes "k8s.io/apimachinery/pkg/types"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/xds/cache"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

func newTestInterceptor(t *testing.T) *JWTAuthInterceptor {
	t.Helper()
	logger := logging.DefaultLogger(io.Discard, egv1a1.LogLevelInfo)
	return &JWTAuthInterceptor{
		logger: logger.WithName("test"),
	}
}

// mockServerStream implements grpc.ServerStream for testing.
type mockServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (m *mockServerStream) Context() context.Context { return m.ctx }
func (m *mockServerStream) RecvMsg(_ any) error      { return nil }
func (m *mockServerStream) SendMsg(_ any) error      { return nil }

// authTestCase defines a single test case for the authenticate method.
// The same cases are run against both the stream (RecvMsg) and unary interceptor paths.
type authTestCase struct {
	name     string
	msg      any
	ctx      context.Context
	wantErr  string
	wantCode codes.Code
}

func authTestCases() []authTestCase {
	return []authTestCase{
		{
			name:     "unknown message type is rejected (fail-closed)",
			msg:      &discoveryv3.DiscoveryResponse{},
			ctx:      context.Background(),
			wantErr:  "unexpected message type",
			wantCode: codes.InvalidArgument,
		},
		{
			name:     "nil message is rejected",
			msg:      nil,
			ctx:      context.Background(),
			wantErr:  "unexpected message type",
			wantCode: codes.InvalidArgument,
		},
		{
			name:     "DeltaDiscoveryRequest with nil node is rejected",
			msg:      &discoveryv3.DeltaDiscoveryRequest{},
			ctx:      context.Background(),
			wantErr:  "missing node ID",
			wantCode: codes.InvalidArgument,
		},
		{
			name:     "DiscoveryRequest with nil node is rejected",
			msg:      &discoveryv3.DiscoveryRequest{},
			ctx:      context.Background(),
			wantErr:  "missing node ID",
			wantCode: codes.InvalidArgument,
		},
		{
			name: "DeltaDiscoveryRequest with empty node ID is rejected",
			msg: &discoveryv3.DeltaDiscoveryRequest{
				Node: &corev3.Node{Id: ""},
			},
			ctx:      context.Background(),
			wantErr:  "missing node ID",
			wantCode: codes.InvalidArgument,
		},
		{
			name: "DiscoveryRequest with empty node ID is rejected",
			msg: &discoveryv3.DiscoveryRequest{
				Node: &corev3.Node{Id: ""},
			},
			ctx:      context.Background(),
			wantErr:  "missing node ID",
			wantCode: codes.InvalidArgument,
		},
		{
			name: "DeltaDiscoveryRequest without metadata is rejected",
			msg: &discoveryv3.DeltaDiscoveryRequest{
				Node: &corev3.Node{Id: "pod-1", Cluster: "ns1/gateway-1"},
			},
			ctx:      context.Background(),
			wantErr:  "missing metadata",
			wantCode: codes.Unauthenticated,
		},
		{
			name: "DiscoveryRequest without metadata is rejected",
			msg: &discoveryv3.DiscoveryRequest{
				Node: &corev3.Node{Id: "pod-1", Cluster: "ns1/gateway-1"},
			},
			ctx:      context.Background(),
			wantErr:  "missing metadata",
			wantCode: codes.Unauthenticated,
		},
		{
			name: "DeltaDiscoveryRequest without auth header is rejected",
			msg: &discoveryv3.DeltaDiscoveryRequest{
				Node: &corev3.Node{Id: "pod-1", Cluster: "ns1/gateway-1"},
			},
			ctx:      metadata.NewIncomingContext(context.Background(), metadata.MD{}),
			wantErr:  "missing authorization header",
			wantCode: codes.Unauthenticated,
		},
		{
			name: "DiscoveryRequest without auth header is rejected",
			msg: &discoveryv3.DiscoveryRequest{
				Node: &corev3.Node{Id: "pod-1", Cluster: "ns1/gateway-1"},
			},
			ctx:      metadata.NewIncomingContext(context.Background(), metadata.MD{}),
			wantErr:  "missing authorization header",
			wantCode: codes.Unauthenticated,
		},
	}
}

func TestAuthenticate_Stream(t *testing.T) {
	interceptor := newTestInterceptor(t)

	for _, tt := range authTestCases() {
		t.Run(tt.name, func(t *testing.T) {
			mock := &mockServerStream{ctx: tt.ctx}
			ws := &wrappedStream{
				ServerStream: mock,
				ctx:          tt.ctx,
				interceptor:  interceptor,
			}

			err := ws.RecvMsg(tt.msg)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Equal(t, tt.wantCode, status.Code(err), "unexpected gRPC status code")
		})
	}
}

func TestAuthenticate_Unary(t *testing.T) {
	interceptor := newTestInterceptor(t)
	unary := interceptor.Unary()
	handler := func(_ context.Context, _ any) (any, error) {
		return nil, nil
	}

	for _, tt := range authTestCases() {
		t.Run(tt.name, func(t *testing.T) {
			_, err := unary(tt.ctx, tt.msg, &grpc.UnaryServerInfo{}, handler)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
			assert.Equal(t, tt.wantCode, status.Code(err), "unexpected gRPC status code")
		})
	}
}

func TestExtractNode(t *testing.T) {
	tests := []struct {
		name    string
		msg     any
		want    *corev3.Node
		wantErr string
	}{
		{
			name: "DeltaDiscoveryRequest with valid node ID",
			msg:  &discoveryv3.DeltaDiscoveryRequest{Node: &corev3.Node{Id: "pod-1", Cluster: "ns1/gateway-1"}},
			want: &corev3.Node{Id: "pod-1", Cluster: "ns1/gateway-1"},
		},
		{
			name: "DiscoveryRequest with valid node ID",
			msg:  &discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-2", Cluster: "ns1/gateway-1"}},
			want: &corev3.Node{Id: "pod-2", Cluster: "ns1/gateway-1"},
		},
		{
			name:    "DeltaDiscoveryRequest with empty cluster",
			msg:     &discoveryv3.DeltaDiscoveryRequest{Node: &corev3.Node{Id: "pod-1"}},
			wantErr: "missing node cluster",
		},
		{
			name:    "DiscoveryRequest with empty cluster",
			msg:     &discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: "pod-1"}},
			wantErr: "missing node cluster",
		},
		{
			name:    "typed nil DeltaDiscoveryRequest",
			msg:     (*discoveryv3.DeltaDiscoveryRequest)(nil),
			wantErr: "missing node ID",
		},
		{
			name:    "typed nil DiscoveryRequest",
			msg:     (*discoveryv3.DiscoveryRequest)(nil),
			wantErr: "missing node ID",
		},
		{
			name:    "DeltaDiscoveryRequest with nil node",
			msg:     &discoveryv3.DeltaDiscoveryRequest{},
			wantErr: "missing node ID",
		},
		{
			name:    "DeltaDiscoveryRequest with empty node ID",
			msg:     &discoveryv3.DeltaDiscoveryRequest{Node: &corev3.Node{Id: ""}},
			wantErr: "missing node ID",
		},
		{
			name:    "DiscoveryRequest with nil node",
			msg:     &discoveryv3.DiscoveryRequest{},
			wantErr: "missing node ID",
		},
		{
			name:    "DiscoveryRequest with empty node ID",
			msg:     &discoveryv3.DiscoveryRequest{Node: &corev3.Node{Id: ""}},
			wantErr: "missing node ID",
		},
		{
			name:    "unknown message type is rejected (fail-closed)",
			msg:     "not-a-discovery-request",
			wantErr: "unexpected message type",
		},
		{
			name:    "nil message is rejected",
			msg:     nil,
			wantErr: "unexpected message type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractNode(tt.msg)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRecvMsg(t *testing.T) {
	interceptor, bindings := newTestAuthorizedInterceptor(t)
	bindings.publish("ns1/gateway-1", sa("ns1", "gateway-1"))
	binding, _ := bindings.ServiceAccountBinding("ns1/gateway-1")

	mock := &mockServerStream{ctx: context.Background()}
	ws := &wrappedStream{
		ServerStream: mock,
		ctx:          context.Background(),
		interceptor:  interceptor,
	}
	ws.node.Store(&authorizedNode{
		nodeID: "pod-1", cluster: "ns1/gateway-1", serviceAccount: "system:serviceaccount:ns1:gateway-1",
		epoch: binding.Epoch, reviewedAt: time.Now(),
	})

	// Passes when already validated, even without metadata.
	err := ws.RecvMsg(&discoveryv3.DeltaDiscoveryRequest{
		Node: &corev3.Node{Id: "pod-1", Cluster: "ns1/gateway-1"},
	})
	require.NoError(t, err)
}

func TestStreamInterceptor(t *testing.T) {
	tests := []struct {
		name          string
		handler       func(t *testing.T) grpc.StreamHandler
		wantErr       error
		checkWrapped  bool
		handlerCalled bool
	}{
		{
			name: "wraps stream with authentication",
			handler: func(t *testing.T) grpc.StreamHandler {
				return func(_ any, stream grpc.ServerStream) error {
					_, ok := stream.(*wrappedStream)
					assert.True(t, ok, "stream should be wrapped")
					return nil
				}
			},
			checkWrapped:  true,
			handlerCalled: true,
		},
		{
			name: "propagates handler error",
			handler: func(_ *testing.T) grpc.StreamHandler {
				return func(_ any, _ grpc.ServerStream) error {
					return fmt.Errorf("handler error")
				}
			},
			wantErr:       fmt.Errorf("handler error"),
			handlerCalled: true,
		},
		{
			// go-control-plane drops RecvMsg errors and returns nil.
			name: "returns receive rejection when handler returns nil",
			handler: func(t *testing.T) grpc.StreamHandler {
				return func(_ any, stream grpc.ServerStream) error {
					assert.Error(t, stream.RecvMsg(&discoveryv3.DiscoveryRequest{}))
					return nil
				}
			},
			wantErr:       status.Error(codes.InvalidArgument, "missing node ID"),
			handlerCalled: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			interceptor := newTestInterceptor(t)
			streamInterceptor := interceptor.Stream()
			mock := &mockServerStream{ctx: context.Background()}

			var called bool
			wrappedHandler := func(srv any, stream grpc.ServerStream) error {
				called = true
				return tt.handler(t)(srv, stream)
			}

			err := streamInterceptor(nil, mock, &grpc.StreamServerInfo{}, wrappedHandler)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.Equal(t, tt.wantErr.Error(), err.Error())
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.handlerCalled, called)
		})
	}
}

// discoveryTestServer is an SDS server behind the interceptor, backed by the
// real snapshot cache.
type discoveryTestServer struct {
	client    secretv3.SecretDiscoveryServiceClient
	snapshots cache.SnapshotCacheWithCallbacks
	reviewer  *fakeTokenReviewer
}

// publish publishes a snapshot holding one secret for cluster on behalf of account.
func (d *discoveryTestServer) publish(t *testing.T, cluster string, account ktypes.NamespacedName, secret string) {
	t.Helper()
	require.NoError(t, d.snapshots.GenerateNewSnapshot(cluster, account,
		types.XdsResources{resourcev3.SecretType: {testSecret(secret, secret+"-value")}}, t.Context()))
}

// caller makes the fake TokenReview server authenticate callers as username.
func (d *discoveryTestServer) caller(username string) {
	d.reviewer.set(&authenticationv1.TokenReviewStatus{Authenticated: true, User: testUser(username)})
}

func newDiscoveryTestServer(t *testing.T) *discoveryTestServer {
	t.Helper()
	interceptor := newTestInterceptor(t)
	snapshots := cache.NewSnapshotCache(true, interceptor.logger)
	interceptor.bindings = snapshots
	clientset, reviewer := newFakeTokenReviewer(t, &authenticationv1.TokenReviewStatus{})
	interceptor.clientset = clientset
	server := grpc.NewServer(grpc.StreamInterceptor(interceptor.Stream()), grpc.UnaryInterceptor(interceptor.Unary()))
	secretv3.RegisterSecretDiscoveryServiceServer(server, serverv3.NewServer(t.Context(), snapshots, snapshots))
	listener := bufconn.Listen(1024 * 1024)
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(listener)
	}()
	t.Cleanup(func() {
		server.Stop()
		require.NoError(t, listener.Close())
		require.NoError(t, <-serveErr)
	})
	conn, err := grpc.NewClient("passthrough:///xds-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	return &discoveryTestServer{client: secretv3.NewSecretDiscoveryServiceClient(conn), snapshots: snapshots, reviewer: reviewer}
}

func newTestDiscoveryClient(t *testing.T) secretv3.SecretDiscoveryServiceClient {
	t.Helper()
	d := newDiscoveryTestServer(t)
	d.caller("system:serviceaccount:tenant-a:gateway-1")
	d.publish(t, "tenant-a/gateway-1", sa("tenant-a", "gateway-1"), "tenant-a-secret")
	return d.client
}

// secretStream is a SotW or Delta SDS stream that yields the names of the
// secrets it receives.
type secretStream struct {
	send    func(*corev3.Node) error
	receive func() ([]string, error)
}

func openSecretStream(t *testing.T, ctx context.Context, client secretv3.SecretDiscoveryServiceClient, protocol string) secretStream {
	t.Helper()
	if protocol == "SotW" {
		stream, err := client.StreamSecrets(ctx)
		require.NoError(t, err)
		return secretStream{
			send: func(node *corev3.Node) error {
				return stream.Send(&discoveryv3.DiscoveryRequest{Node: node, TypeUrl: resourcev3.SecretType})
			},
			receive: func() ([]string, error) {
				response, err := stream.Recv()
				if err != nil {
					return nil, err
				}
				var names []string
				for _, resource := range response.Resources {
					var secret tlsv3.Secret
					require.NoError(t, resource.UnmarshalTo(&secret))
					names = append(names, secret.Name)
				}
				return names, nil
			},
		}
	}
	stream, err := client.DeltaSecrets(ctx)
	require.NoError(t, err)
	return secretStream{
		send: func(node *corev3.Node) error {
			return stream.Send(&discoveryv3.DeltaDiscoveryRequest{Node: node, TypeUrl: resourcev3.SecretType})
		},
		receive: func() ([]string, error) {
			response, err := stream.Recv()
			if err != nil {
				return nil, err
			}
			var names []string
			for _, resource := range response.Resources {
				names = append(names, resource.Name)
			}
			return names, nil
		},
	}
}

func outgoingAuthContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer test-token"))
}

func TestDiscoveryStreamAuthorization(t *testing.T) {
	for _, protocol := range []string{"SotW", "Delta"} {
		t.Run(protocol, func(t *testing.T) {
			client := newTestDiscoveryClient(t)
			ctx := outgoingAuthContext(t)
			stream := openSecretStream(t, ctx, client, protocol)

			require.NoError(t, stream.send(&corev3.Node{Id: "pod-1", Cluster: "tenant-a/gateway-1"}))
			names, err := stream.receive()
			require.NoError(t, err)
			require.Equal(t, []string{"tenant-a-secret"}, names)
			response, err := client.FetchSecrets(ctx, &discoveryv3.DiscoveryRequest{
				Node: &corev3.Node{Id: "pod-1", Cluster: "tenant-a/gateway-1"}, TypeUrl: resourcev3.SecretType,
			})
			require.NoError(t, err)
			require.Len(t, response.Resources, 1)
			var secret tlsv3.Secret
			require.NoError(t, response.Resources[0].UnmarshalTo(&secret))
			require.Equal(t, "tenant-a-secret", secret.Name)
			_, err = client.FetchSecrets(ctx, &discoveryv3.DiscoveryRequest{
				Node: &corev3.Node{Id: "pod-1", Cluster: "tenant-b/gateway-1"}, TypeUrl: resourcev3.SecretType,
			})
			require.Equal(t, codes.PermissionDenied, status.Code(err))
			require.NoError(t, stream.send(&corev3.Node{Id: "pod-1", Cluster: "tenant-b/gateway-1"}))
			// go-control-plane discards receive errors and ends the stream with
			// an OK status; the interceptor must still surface PermissionDenied.
			_, err = stream.receive()
			require.Equal(t, codes.PermissionDenied, status.Code(err), "stream error: %v", err)
		})
	}
}

// TestDiscoveryRetainedSnapshotNotServedToFallbackAccount covers a Gateway
// whose translation failed after its custom account was removed: the snapshot
// retained from the last good translation stays bound to the account it was
// published for, and is never served to the fallback default account.
func TestDiscoveryRetainedSnapshotNotServedToFallbackAccount(t *testing.T) {
	for _, protocol := range []string{"SotW", "Delta"} {
		t.Run(protocol, func(t *testing.T) {
			d := newDiscoveryTestServer(t)
			const cluster = "tenant/default"
			d.publish(t, cluster, sa("tenant", "original"), "private")
			// The failed translation publishes no snapshot, so the cache
			// keeps the last good one.

			d.caller("system:serviceaccount:tenant:default")
			ctx := outgoingAuthContext(t)
			stream := openSecretStream(t, ctx, d.client, protocol)
			require.NoError(t, stream.send(&corev3.Node{Id: "pod-1", Cluster: cluster}))
			_, err := stream.receive()
			require.Equal(t, codes.PermissionDenied, status.Code(err), "stream error: %v", err)
			_, err = d.client.FetchSecrets(ctx, &discoveryv3.DiscoveryRequest{
				Node: &corev3.Node{Id: "pod-1", Cluster: cluster}, TypeUrl: resourcev3.SecretType,
			})
			require.Equal(t, codes.PermissionDenied, status.Code(err))

			d.caller("system:serviceaccount:tenant:original")
			stream = openSecretStream(t, outgoingAuthContext(t), d.client, protocol)
			require.NoError(t, stream.send(&corev3.Node{Id: "pod-1", Cluster: cluster}))
			names, err := stream.receive()
			require.NoError(t, err)
			require.Equal(t, []string{"private"}, names)
		})
	}
}

// TestDiscoveryRotationDoesNotCrossAccounts rotates the account of a Gateway
// while a stream of the original account is open: the original stream must not
// receive the replacement's secret.
func TestDiscoveryRotationDoesNotCrossAccounts(t *testing.T) {
	for _, protocol := range []string{"SotW", "Delta"} {
		t.Run(protocol, func(t *testing.T) {
			d := newDiscoveryTestServer(t)
			const cluster = "tenant-a/gateway-1"
			d.publish(t, cluster, sa("tenant-a", "original-sa"), "original-secret")
			d.caller("system:serviceaccount:tenant-a:original-sa")
			stream := openSecretStream(t, outgoingAuthContext(t), d.client, protocol)
			require.NoError(t, stream.send(&corev3.Node{Id: "pod-1", Cluster: cluster}))
			names, err := stream.receive()
			require.NoError(t, err)
			require.Equal(t, []string{"original-secret"}, names)

			d.publish(t, cluster, sa("tenant-a", "replacement-sa"), "replacement-secret")
			names, err = stream.receive()
			require.Error(t, err, "original account received %v", names)
		})
	}
}

// TestDiscoveryRecreatedBindingRevokesStreams deletes a Gateway's binding and
// recreates it for an account with the same name while a stream is open.
func TestDiscoveryRecreatedBindingRevokesStreams(t *testing.T) {
	for _, protocol := range []string{"SotW", "Delta"} {
		t.Run(protocol, func(t *testing.T) {
			d := newDiscoveryTestServer(t)
			const cluster = "tenant-a/gateway-1"
			account := sa("tenant-a", "gateway-1")
			d.publish(t, cluster, account, "first-secret")
			d.caller("system:serviceaccount:tenant-a:gateway-1")
			stream := openSecretStream(t, outgoingAuthContext(t), d.client, protocol)
			require.NoError(t, stream.send(&corev3.Node{Id: "pod-1", Cluster: cluster}))
			names, err := stream.receive()
			require.NoError(t, err)
			require.Equal(t, []string{"first-secret"}, names)

			require.NoError(t, d.snapshots.GenerateNewSnapshot(cluster, ktypes.NamespacedName{}, nil, t.Context()))
			d.publish(t, cluster, account, "second-secret")
			for {
				names, err = stream.receive()
				if err != nil {
					break
				}
				require.NotContains(t, names, "second-secret")
			}
		})
	}
}
