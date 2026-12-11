// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cachetypes "github.com/envoyproxy/go-control-plane/pkg/cache/types"
	cachev3 "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	serverv3 "github.com/envoyproxy/go-control-plane/pkg/server/v3"
	rlsconfv3 "github.com/envoyproxy/go-control-plane/ratelimit/config/ratelimit/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/logging"
)

const (
	testNamespace  = "envoy-gateway-system"
	testServerName = "envoy-gateway"
)

type testCA struct {
	ca      *crypto.CA
	certPEM []byte
	keyPEM  []byte
}

func newTestCA(t *testing.T, name string) *testCA {
	t.Helper()
	now := time.Now()
	certPEM, keyPEM, err := crypto.GenerateCA(name, 24*time.Hour, now)
	require.NoError(t, err)
	ca, err := crypto.ParseCA(certPEM, keyPEM, now)
	require.NoError(t, err)
	return &testCA{ca: ca, certPEM: certPEM, keyPEM: keyPEM}
}

func (c *testCA) pool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(c.ca.Cert)
	return p
}

func (c *testCA) issue(t *testing.T, req *crypto.LeafRequest) tls.Certificate {
	t.Helper()
	if req.Lifetime == 0 {
		req.Lifetime = time.Hour
	}
	certPEM, keyPEM, err := c.ca.Issue(req, time.Now())
	require.NoError(t, err)
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)
	return cert
}

func gatewayNodeID(name string) string {
	return scope.GatewayIdentity(types.NamespacedName{Namespace: "default", Name: name}).NodeID()
}

func uriOf(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	require.NoError(t, err)
	return u
}

// fakeRLSCA is an RLSCASource with a fixed RLS CA.
type fakeRLSCA struct{ p *x509.CertPool }

func (f fakeRLSCA) Pool() *x509.CertPool { return f.p }

// testCerts are the certificates of the authorization tests.
type testCerts struct {
	controlPlane, rls *testCA
	// cpClient is a control plane CA client certificate, as presented by the shared RLS.
	cpClient tls.Certificate
	// rlsClientA and rlsClientB are the RLS configuration client certificates of Gateways A, B.
	rlsClientA, rlsClientB tls.Certificate
	// rlsServing is the RLS serving certificate of Gateway A.
	rlsServing tls.Certificate
	// rlsURIAndDNS is an RLS CA client certificate with both a URI SAN and a DNS SAN.
	rlsURIAndDNS tls.Certificate
	// rlsNoURI is an RLS CA client certificate with no SAN.
	rlsNoURI tls.Certificate
	// rlsTwoURIs is an RLS CA client certificate with the URI SANs of Gateways A and B.
	rlsTwoURIs tls.Certificate
	// rlsBadURI is an RLS CA client certificate whose URI SAN is not a node ID.
	rlsBadURI tls.Certificate
	// rlsSharedURI is an RLS CA client certificate whose URI SAN is the shared node ID.
	rlsSharedURI tls.Certificate
	// unknown is a client certificate signed by an unrelated CA.
	unknown tls.Certificate
}

func newTestCerts(t *testing.T) *testCerts {
	t.Helper()
	cp := newTestCA(t, "control-plane-ca")
	rls := newTestCA(t, crypto.RLSCACommonName)
	other := newTestCA(t, "other-ca")
	nodeA, nodeB := gatewayNodeID("gw-a"), gatewayNodeID("gw-b")
	fqdnA := scope.GatewayIdentity(types.NamespacedName{Namespace: "default", Name: "gw-a"}).ServiceFQDN(testNamespace, "cluster.local")
	return &testCerts{
		controlPlane: cp,
		rls:          rls,
		cpClient:     cp.issue(t, &crypto.LeafRequest{CommonName: "envoy", DNSNames: []string{"envoy"}, ExtKeyUsage: x509.ExtKeyUsageClientAuth}),
		rlsClientA:   rls.issue(t, &crypto.LeafRequest{CommonName: "a", URIs: []*url.URL{uriOf(t, nodeA)}, ExtKeyUsage: x509.ExtKeyUsageClientAuth}),
		rlsClientB:   rls.issue(t, &crypto.LeafRequest{CommonName: "b", URIs: []*url.URL{uriOf(t, nodeB)}, ExtKeyUsage: x509.ExtKeyUsageClientAuth}),
		rlsServing:   rls.issue(t, &crypto.LeafRequest{CommonName: fqdnA, DNSNames: []string{fqdnA}, ExtKeyUsage: x509.ExtKeyUsageServerAuth}),
		rlsURIAndDNS: rls.issue(t, &crypto.LeafRequest{
			CommonName: "a", DNSNames: []string{fqdnA}, URIs: []*url.URL{uriOf(t, nodeA)}, ExtKeyUsage: x509.ExtKeyUsageClientAuth,
		}),
		rlsNoURI: rls.issue(t, &crypto.LeafRequest{CommonName: "a", ExtKeyUsage: x509.ExtKeyUsageClientAuth}),
		rlsTwoURIs: rls.issue(t, &crypto.LeafRequest{
			CommonName: "a", URIs: []*url.URL{uriOf(t, nodeA), uriOf(t, nodeB)}, ExtKeyUsage: x509.ExtKeyUsageClientAuth,
		}),
		rlsBadURI:    rls.issue(t, &crypto.LeafRequest{CommonName: "a", URIs: []*url.URL{uriOf(t, "spiffe://cluster.local/ns/default/sa/a")}, ExtKeyUsage: x509.ExtKeyUsageClientAuth}),
		rlsSharedURI: rls.issue(t, &crypto.LeafRequest{CommonName: "a", URIs: []*url.URL{uriOf(t, scope.SharedName)}, ExtKeyUsage: x509.ExtKeyUsageClientAuth}),
		unknown:      other.issue(t, &crypto.LeafRequest{CommonName: "a", URIs: []*url.URL{uriOf(t, nodeA)}, ExtKeyUsage: x509.ExtKeyUsageClientAuth}),
	}
}

func TestClientVerifier(t *testing.T) {
	certs := newTestCerts(t)
	nodeA, nodeB := gatewayNodeID("gw-a"), gatewayNodeID("gw-b")
	cpOnlyServerAuth := certs.controlPlane.issue(t, &crypto.LeafRequest{CommonName: "envoy-gateway", DNSNames: []string{"envoy-gateway"}, ExtKeyUsage: x509.ExtKeyUsageServerAuth})

	testCases := []struct {
		name    string
		cert    tls.Certificate
		rlsCA   RLSCASource
		want    clientIdentity
		wantErr string
	}{
		{
			name:  "control plane CA client",
			cert:  certs.cpClient,
			rlsCA: fakeRLSCA{certs.rls.pool()},
			want:  clientIdentity{Kind: clientControlPlane, NodeID: scope.SharedName},
		},
		{
			name: "control plane CA client with dedicated rate limit disabled",
			cert: certs.cpClient,
			want: clientIdentity{Kind: clientControlPlane, NodeID: scope.SharedName},
		},
		{
			name:    "control plane CA certificate without clientAuth",
			cert:    cpOnlyServerAuth,
			wantErr: "not signed by the control plane CA",
		},
		{
			name:  "RLS configuration client of Gateway A",
			cert:  certs.rlsClientA,
			rlsCA: fakeRLSCA{certs.rls.pool()},
			want:  clientIdentity{Kind: clientDedicated, NodeID: nodeA},
		},
		{
			name:  "RLS configuration client of Gateway B",
			cert:  certs.rlsClientB,
			rlsCA: fakeRLSCA{certs.rls.pool()},
			want:  clientIdentity{Kind: clientDedicated, NodeID: nodeB},
		},
		{
			name:    "RLS configuration client with dedicated rate limit disabled",
			cert:    certs.rlsClientA,
			wantErr: "not signed by the control plane CA",
		},
		{
			name:    "RLS configuration client without a valid RLS CA",
			cert:    certs.rlsClientA,
			rlsCA:   fakeRLSCA{},
			wantErr: "no valid RLS CA",
		},
		{
			name:    "RLS serving certificate",
			cert:    certs.rlsServing,
			rlsCA:   fakeRLSCA{certs.rls.pool()},
			wantErr: "signed by neither",
		},
		{
			name:    "URI and DNS SANs",
			cert:    certs.rlsURIAndDNS,
			rlsCA:   fakeRLSCA{certs.rls.pool()},
			wantErr: "no DNS, IP or email SANs",
		},
		{
			name:    "no URI SAN",
			cert:    certs.rlsNoURI,
			rlsCA:   fakeRLSCA{certs.rls.pool()},
			wantErr: "exactly one URI SAN",
		},
		{
			name:    "two URI SANs",
			cert:    certs.rlsTwoURIs,
			rlsCA:   fakeRLSCA{certs.rls.pool()},
			wantErr: "exactly one URI SAN",
		},
		{
			name:    "URI SAN that is not a node ID",
			cert:    certs.rlsBadURI,
			rlsCA:   fakeRLSCA{certs.rls.pool()},
			wantErr: "not a rate limit service identity",
		},
		{
			name:    "URI SAN that is the shared node ID",
			cert:    certs.rlsSharedURI,
			rlsCA:   fakeRLSCA{certs.rls.pool()},
			wantErr: "not a rate limit service identity",
		},
		{
			name:    "unknown CA",
			cert:    certs.unknown,
			rlsCA:   fakeRLSCA{certs.rls.pool()},
			wantErr: "signed by neither",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			v := &clientVerifier{rlsCA: tc.rlsCA, now: time.Now}
			got, err := v.verify([]*x509.Certificate{tc.cert.Leaf}, certs.controlPlane.pool())
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestClientIdentityAllows(t *testing.T) {
	nodeA, nodeB := gatewayNodeID("gw-a"), gatewayNodeID("gw-b")
	cp := clientIdentity{Kind: clientControlPlane, NodeID: scope.SharedName}
	a := clientIdentity{Kind: clientDedicated, NodeID: nodeA}

	require.True(t, cp.allows(scope.SharedName))
	require.False(t, cp.allows(nodeA))
	require.False(t, cp.allows(""))
	require.True(t, a.allows(nodeA))
	require.False(t, a.allows(nodeB))
	require.False(t, a.allows(scope.SharedName))
	require.False(t, a.allows(""))
	require.False(t, clientIdentity{}.allows(""))
}

func TestAuthorizerCallbacks(t *testing.T) {
	nodeA, nodeB := gatewayNodeID("gw-a"), gatewayNodeID("gw-b")
	cb := newAuthorizer(logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)).callbacks()
	ctxFor := func(id clientIdentity) context.Context {
		return peer.NewContext(context.Background(), &peer.Peer{AuthInfo: clientAuthInfo{Identity: id}})
	}
	ctxA := ctxFor(clientIdentity{Kind: clientDedicated, NodeID: nodeA})
	ctxCP := ctxFor(clientIdentity{Kind: clientControlPlane, NodeID: scope.SharedName})
	node := func(id string) *corev3.Node { return &corev3.Node{Id: id} }
	requireDenied := func(t *testing.T, err error) {
		t.Helper()
		require.Equal(t, codes.PermissionDenied, status.Code(err), "error: %v", err)
	}

	t.Run("unauthenticated stream", func(t *testing.T) {
		require.Equal(t, codes.Unauthenticated, status.Code(cb.OnStreamOpen(context.Background(), 1, "")))
		require.Equal(t, codes.Unauthenticated, status.Code(cb.OnDeltaStreamOpen(context.Background(), 1, "")))
		require.Equal(t, codes.Unauthenticated, status.Code(cb.OnFetchRequest(context.Background(), &discoveryv3.DiscoveryRequest{Node: node(nodeA)})))
		// A request on a stream that was never opened is rejected.
		require.Equal(t, codes.Unauthenticated, status.Code(cb.OnStreamRequest(context.Background(), 99, &discoveryv3.DiscoveryRequest{Node: node(nodeA)})))
	})

	t.Run("sotw", func(t *testing.T) {
		require.NoError(t, cb.OnStreamOpen(ctxA, 10, ""))
		require.NoError(t, cb.OnStreamRequest(context.Background(), 10, &discoveryv3.DiscoveryRequest{Node: node(nodeA)}))
		// Subsequent requests on the same stream are authorized too.
		requireDenied(t, cb.OnStreamRequest(context.Background(), 10, &discoveryv3.DiscoveryRequest{Node: node(nodeB)}))
		requireDenied(t, cb.OnStreamRequest(context.Background(), 10, &discoveryv3.DiscoveryRequest{Node: node(scope.SharedName)}))
		cb.OnStreamClosed(context.Background(), 10, nil)
		require.Equal(t, codes.Unauthenticated, status.Code(cb.OnStreamRequest(context.Background(), 10, &discoveryv3.DiscoveryRequest{Node: node(nodeA)})))

		require.NoError(t, cb.OnStreamOpen(ctxCP, 11, ""))
		require.NoError(t, cb.OnStreamRequest(context.Background(), 11, &discoveryv3.DiscoveryRequest{Node: node(scope.SharedName)}))
		requireDenied(t, cb.OnStreamRequest(context.Background(), 11, &discoveryv3.DiscoveryRequest{Node: node(nodeA)}))
	})

	t.Run("delta", func(t *testing.T) {
		require.NoError(t, cb.OnDeltaStreamOpen(ctxA, 10, ""))
		// Without a node on the first request the stream identifies no node.
		requireDenied(t, cb.OnStreamDeltaRequest(context.Background(), 10, &discoveryv3.DeltaDiscoveryRequest{}))
		require.NoError(t, cb.OnStreamDeltaRequest(context.Background(), 10, &discoveryv3.DeltaDiscoveryRequest{Node: node(nodeA)}))
		// Later requests may omit the node and keep the stream's node.
		require.NoError(t, cb.OnStreamDeltaRequest(context.Background(), 10, &discoveryv3.DeltaDiscoveryRequest{}))
		requireDenied(t, cb.OnStreamDeltaRequest(context.Background(), 10, &discoveryv3.DeltaDiscoveryRequest{Node: node(nodeB)}))
		// The denied node stays the stream's node, so omitting it afterwards is still denied.
		requireDenied(t, cb.OnStreamDeltaRequest(context.Background(), 10, &discoveryv3.DeltaDiscoveryRequest{}))
		cb.OnDeltaStreamClosed(context.Background(), 10, nil)
	})

	t.Run("fetch", func(t *testing.T) {
		require.NoError(t, cb.OnFetchRequest(ctxA, &discoveryv3.DiscoveryRequest{Node: node(nodeA)}))
		requireDenied(t, cb.OnFetchRequest(ctxA, &discoveryv3.DiscoveryRequest{Node: node(nodeB)}))
		require.NoError(t, cb.OnFetchRequest(ctxCP, &discoveryv3.DiscoveryRequest{Node: node(scope.SharedName)}))
		requireDenied(t, cb.OnFetchRequest(ctxCP, &discoveryv3.DiscoveryRequest{Node: node(nodeA)}))
	})
}

// fakeClock is a settable clock for the RLS CA source.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func rlsCASecret(certPEM, keyPEM []byte) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: testNamespace, Name: scope.CASecretName},
		Type:       corev1.SecretTypeTLS,
		Data: map[string][]byte{
			corev1.TLSCertKey:       certPEM,
			corev1.TLSPrivateKeyKey: keyPEM,
		},
	}
}

func newTestRLSCASource(reader func() client.Reader, clock *fakeClock) *secretRLSCASource {
	s := newSecretRLSCASource(reader, testNamespace, logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo))
	s.now = clock.Now
	return s
}

func TestSecretRLSCASource(t *testing.T) {
	rls := newTestCA(t, crypto.RLSCACommonName)
	other := newTestCA(t, "other-ca")
	clock := &fakeClock{now: time.Now()}
	ctx := context.Background()

	var cli client.Client
	src := newTestRLSCASource(func() client.Reader {
		if cli == nil {
			return nil
		}
		return cli
	}, clock)

	// The Kubernetes client isn't ready yet.
	require.Nil(t, src.Pool())

	// The client is ready, but the Secret doesn't exist.
	cli = fake.NewClientBuilder().Build()
	require.Nil(t, src.Pool())

	// The Secret is created; it is read again once the refresh interval has passed.
	require.NoError(t, cli.Create(ctx, rlsCASecret(rls.certPEM, rls.keyPEM)))
	require.Nil(t, src.Pool(), "the missing Secret is cached until the refresh interval passes")
	clock.Advance(rlsCARefreshInterval)
	pool := src.Pool()
	require.NotNil(t, pool)
	require.True(t, pool.Equal(rls.pool()))

	// Only the certificate is used to verify clients: a key that doesn't match it doesn't matter.
	secret := &corev1.Secret{}
	require.NoError(t, cli.Get(ctx, client.ObjectKey{Namespace: testNamespace, Name: scope.CASecretName}, secret))
	secret.Data[corev1.TLSPrivateKeyKey] = other.keyPEM
	require.NoError(t, cli.Update(ctx, secret))
	clock.Advance(rlsCARefreshInterval)
	require.True(t, src.Pool().Equal(rls.pool()))

	// A transient read failure keeps the last valid CA.
	healthy := cli
	cli = fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return errors.New("connection refused")
		},
	}).Build()
	clock.Advance(rlsCARefreshInterval)
	require.True(t, src.Pool().Equal(rls.pool()))
	cli = healthy

	// The Secret is deleted.
	require.NoError(t, cli.Delete(ctx, secret))
	clock.Advance(rlsCARefreshInterval)
	require.Nil(t, src.Pool())
	secret.ResourceVersion = ""
	require.NoError(t, cli.Create(ctx, secret))

	// The Secret is replaced with another CA.
	secret.Data = rlsCASecret(other.certPEM, other.keyPEM).Data
	require.NoError(t, cli.Update(ctx, secret))
	clock.Advance(rlsCARefreshInterval)
	require.True(t, src.Pool().Equal(other.pool()))

	// The Secret holds a leaf certificate rather than a CA.
	leafPEM, leafKeyPEM, err := rls.ca.Issue(&crypto.LeafRequest{CommonName: "leaf", ExtKeyUsage: x509.ExtKeyUsageClientAuth, Lifetime: time.Hour}, time.Now())
	require.NoError(t, err)
	secret.Data = rlsCASecret(leafPEM, leafKeyPEM).Data
	require.NoError(t, cli.Update(ctx, secret))
	clock.Advance(rlsCARefreshInterval)
	require.Nil(t, src.Pool())
}

// TestRLSCASecretCreatedAfterStart asserts that an RLS configuration client is accepted once the
// RLS CA Secret is created, without recreating the verifier.
func TestRLSCASecretCreatedAfterStart(t *testing.T) {
	certs := newTestCerts(t)
	clock := &fakeClock{now: time.Now()}
	cli := fake.NewClientBuilder().Build()
	v := &clientVerifier{rlsCA: newTestRLSCASource(func() client.Reader { return cli }, clock), now: time.Now}

	_, err := v.verify([]*x509.Certificate{certs.rlsClientA.Leaf}, certs.controlPlane.pool())
	require.ErrorContains(t, err, "no valid RLS CA")
	// Control plane CA clients are unaffected.
	id, err := v.verify([]*x509.Certificate{certs.cpClient.Leaf}, certs.controlPlane.pool())
	require.NoError(t, err)
	require.Equal(t, scope.SharedName, id.NodeID)

	require.NoError(t, cli.Create(context.Background(), rlsCASecret(certs.rls.certPEM, certs.rls.keyPEM)))
	clock.Advance(rlsCARefreshInterval)

	id, err = v.verify([]*x509.Certificate{certs.rlsClientA.Leaf}, certs.controlPlane.pool())
	require.NoError(t, err)
	require.Equal(t, gatewayNodeID("gw-a"), id.NodeID)
}

// configServer is a configuration server listening on a local port, with the TLS credentials and
// authorization of the runner.
type configServer struct {
	addr      string
	serverCAs *x509.CertPool
}

func startConfigServer(t *testing.T, certs *testCerts, rlsCA RLSCASource, nodeIDs ...string) *configServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	// Serve with the control plane certificate, loaded from files like the runner does.
	dir := t.TempDir()
	serving := certs.controlPlane.issue(t, &crypto.LeafRequest{CommonName: testServerName, DNSNames: []string{testServerName}, ExtKeyUsage: x509.ExtKeyUsageServerAuth})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serving.Certificate[0]})
	keyDER, err := x509.MarshalPKCS8PrivateKey(serving.PrivateKey)
	require.NoError(t, err)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tls.crt"), certPEM, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tls.key"), keyPEM, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ca.crt"), certs.controlPlane.certPEM, 0o600))
	base, err := crypto.LoadTLSConfig(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"), filepath.Join(dir, "ca.crt"))
	require.NoError(t, err)

	cache := cachev3.NewSnapshotCache(false, cachev3.IDHash{}, nil)
	for i, nodeID := range nodeIDs {
		snap, err := cachev3.NewSnapshot("1", map[resourcev3.Type][]cachetypes.Resource{
			resourcev3.RateLimitConfigType: {&rlsconfv3.RateLimitConfig{Name: nodeID, Domain: nodeID}},
		})
		require.NoError(t, err, "snapshot %d", i)
		require.NoError(t, cache.SetSnapshot(ctx, nodeID, snap))
	}

	logger := logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo)
	srv := grpc.NewServer(grpc.Creds(newConfigServerCredentials(base, rlsCA)))
	discoveryv3.RegisterAggregatedDiscoveryServiceServer(srv, serverv3.NewServer(ctx, cache, newAuthorizer(logger).callbacks()))

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(srv.Stop)

	return &configServer{addr: l.Addr().String(), serverCAs: certs.controlPlane.pool()}
}

// stream opens an ADS stream to the server with the client certificate cert. A client rejected
// during the TLS handshake fails here.
func (s *configServer) stream(t *testing.T, cert *tls.Certificate) (discoveryv3.AggregatedDiscoveryService_StreamAggregatedResourcesClient, error) {
	t.Helper()
	conn, err := grpc.NewClient(s.addr, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{*cert},
		RootCAs:      s.serverCAs,
		ServerName:   testServerName,
		MinVersion:   tls.VersionTLS13,
	})))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return discoveryv3.NewAggregatedDiscoveryServiceClient(conn).StreamAggregatedResources(ctx)
}

// fetchAs opens a new connection with the client certificate cert and fetches the rate limit
// configuration of nodeID.
func (s *configServer) fetchAs(t *testing.T, cert *tls.Certificate, nodeID string) (string, error) {
	t.Helper()
	stream, err := s.stream(t, cert)
	if err != nil {
		return "", err
	}
	return fetch(stream, nodeID)
}

// fetch requests the rate limit configuration of nodeID on stream and returns the name of the
// returned resource.
func fetch(stream discoveryv3.AggregatedDiscoveryService_StreamAggregatedResourcesClient, nodeID string) (string, error) {
	if err := stream.Send(&discoveryv3.DiscoveryRequest{
		Node:    &corev3.Node{Id: nodeID},
		TypeUrl: resourcev3.RateLimitConfigType,
	}); err != nil {
		return "", err
	}
	resp, err := stream.Recv()
	if err != nil {
		return "", err
	}
	if len(resp.GetResources()) != 1 {
		return "", status.Errorf(codes.Internal, "got %d resources", len(resp.GetResources()))
	}
	cfg := &rlsconfv3.RateLimitConfig{}
	if err := resp.GetResources()[0].UnmarshalTo(cfg); err != nil {
		return "", err
	}
	return cfg.GetName(), nil
}

func TestConfigServerTLSAuthorization(t *testing.T) {
	certs := newTestCerts(t)
	nodeA, nodeB := gatewayNodeID("gw-a"), gatewayNodeID("gw-b")
	srv := startConfigServer(t, certs, fakeRLSCA{certs.rls.pool()}, scope.SharedName, nodeA, nodeB)

	testCases := []struct {
		name     string
		cert     tls.Certificate
		nodeID   string
		wantCode codes.Code
	}{
		{name: "control plane client fetches shared", cert: certs.cpClient, nodeID: scope.SharedName, wantCode: codes.OK},
		{name: "control plane client fetches dedicated", cert: certs.cpClient, nodeID: nodeA, wantCode: codes.PermissionDenied},
		{name: "RLS client A fetches A", cert: certs.rlsClientA, nodeID: nodeA, wantCode: codes.OK},
		{name: "RLS client A fetches B", cert: certs.rlsClientA, nodeID: nodeB, wantCode: codes.PermissionDenied},
		{name: "RLS client A fetches shared", cert: certs.rlsClientA, nodeID: scope.SharedName, wantCode: codes.PermissionDenied},
		{name: "RLS client B fetches B", cert: certs.rlsClientB, nodeID: nodeB, wantCode: codes.OK},
		// Rejected during the TLS handshake.
		{name: "RLS serving certificate", cert: certs.rlsServing, nodeID: nodeA, wantCode: codes.Unavailable},
		{name: "URI and DNS SANs", cert: certs.rlsURIAndDNS, nodeID: nodeA, wantCode: codes.Unavailable},
		{name: "unknown CA", cert: certs.unknown, nodeID: nodeA, wantCode: codes.Unavailable},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := srv.fetchAs(t, &tc.cert, tc.nodeID)
			require.Equal(t, tc.wantCode, status.Code(err), "error: %v", err)
			if tc.wantCode == codes.OK {
				require.Equal(t, tc.nodeID, got)
			}
		})
	}

	t.Run("subsequent request on an existing stream", func(t *testing.T) {
		stream, err := srv.stream(t, &certs.rlsClientA)
		require.NoError(t, err)
		got, err := fetch(stream, nodeA)
		require.NoError(t, err)
		require.Equal(t, nodeA, got)

		// Switching to another Gateway's node closes the stream.
		require.NoError(t, stream.Send(&discoveryv3.DiscoveryRequest{
			Node:    &corev3.Node{Id: nodeB},
			TypeUrl: resourcev3.RateLimitConfigType,
		}))
		for {
			_, err = stream.Recv()
			if err != nil {
				break
			}
		}
		require.Equal(t, codes.PermissionDenied, status.Code(err), "error: %v", err)
	})
}

func TestConfigServerFollowsRLSCASecret(t *testing.T) {
	certs := newTestCerts(t)
	nodeA := gatewayNodeID("gw-a")
	clock := &fakeClock{now: time.Now()}
	cli := fake.NewClientBuilder().Build()
	src := newTestRLSCASource(func() client.Reader { return cli }, clock)
	srv := startConfigServer(t, certs, src, scope.SharedName, nodeA)

	// Without the RLS CA Secret, dedicated clients are rejected and control plane clients work.
	_, err := srv.fetchAs(t, &certs.rlsClientA, nodeA)
	require.Equal(t, codes.Unavailable, status.Code(err), "error: %v", err)
	got, err := srv.fetchAs(t, &certs.cpClient, scope.SharedName)
	require.NoError(t, err)
	require.Equal(t, scope.SharedName, got)

	// Creating the Secret takes effect for new handshakes without restarting the server.
	require.NoError(t, cli.Create(context.Background(), rlsCASecret(certs.rls.certPEM, certs.rls.keyPEM)))
	clock.Advance(rlsCARefreshInterval)
	got, err = srv.fetchAs(t, &certs.rlsClientA, nodeA)
	require.NoError(t, err)
	require.Equal(t, nodeA, got)
}
