// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

// Package auth authenticates and authorizes the clients of the rate limit configuration
// server. Clients signed by the control plane CA (the shared rate limit service) may only fetch
// the shared snapshot; configuration clients of dedicated rate limit services, signed by the RLS
// CA, may only fetch the snapshot of the node ID in their certificate.
package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	serverv3 "github.com/envoyproxy/go-control-plane/pkg/server/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/logging"
)

// clientKind is the CA that authenticated a configuration client.
type clientKind string

const (
	// clientControlPlane is a client authenticated by the control plane CA, such as the shared
	// rate limit service.
	clientControlPlane clientKind = "control-plane"
	// clientDedicated is the configuration client of a dedicated rate limit service,
	// authenticated by the RLS CA.
	clientDedicated clientKind = "dedicated"
)

// clientIdentity is the verified identity of a configuration client: the only snapshot node ID
// it may fetch.
type clientIdentity struct {
	Kind   clientKind
	NodeID string
}

// allows reports whether the client may fetch the snapshot of nodeID.
func (id clientIdentity) allows(nodeID string) bool {
	return id.NodeID != "" && id.NodeID == nodeID
}

// clientVerifier verifies configuration client certificates against the control plane CA and
// the RLS CA, and maps them to the identity they may fetch configuration for.
type clientVerifier struct {
	// rlsCA returns the RLS CA; nil when dedicated rate limit services are disabled.
	rlsCA RLSCASource
	now   func() time.Time
}

// verify verifies the certificate chain presented by a client, leaf first. Clients signed by the control
// plane CA (controlPlaneCAs) may only fetch the shared snapshot. Clients signed by the RLS CA
// must present a configuration client certificate: clientAuth usage, exactly one URI SAN that
// is a dedicated rate limit service node ID, and no other SANs, so an RLS serving certificate
// is never accepted as a client. They may only fetch the snapshot of that node ID.
func (v *clientVerifier) verify(certs []*x509.Certificate, controlPlaneCAs *x509.CertPool) (clientIdentity, error) {
	if len(certs) == 0 {
		return clientIdentity{}, errors.New("no client certificate")
	}
	leaf := certs[0]
	intermediates := x509.NewCertPool()
	for _, cert := range certs[1:] {
		intermediates.AddCert(cert)
	}
	opts := x509.VerifyOptions{
		Intermediates: intermediates,
		CurrentTime:   v.now(),
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}

	if controlPlaneCAs != nil {
		opts.Roots = controlPlaneCAs
		if _, err := leaf.Verify(opts); err == nil {
			return clientIdentity{Kind: clientControlPlane, NodeID: scope.SharedName}, nil
		}
	}

	if v.rlsCA == nil {
		return clientIdentity{}, errors.New("client certificate is not signed by the control plane CA")
	}
	rlsCAs := v.rlsCA.Pool()
	if rlsCAs == nil {
		return clientIdentity{}, errors.New("client certificate is not signed by the control plane CA, and no valid RLS CA is available")
	}
	opts.Roots = rlsCAs
	if _, err := leaf.Verify(opts); err != nil {
		return clientIdentity{}, fmt.Errorf("client certificate is signed by neither the control plane CA nor the RLS CA: %w", err)
	}
	nodeID, err := dedicatedNodeID(leaf)
	if err != nil {
		return clientIdentity{}, err
	}
	return clientIdentity{Kind: clientDedicated, NodeID: nodeID}, nil
}

// dedicatedNodeID returns the node ID of an RLS CA signed configuration client certificate.
func dedicatedNodeID(leaf *x509.Certificate) (string, error) {
	// x509 verification treats a leaf without extended key usages as valid for any usage, so
	// require clientAuth explicitly.
	if !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageClientAuth) {
		return "", errors.New("RLS CA client certificate lacks the clientAuth extended key usage")
	}
	if len(leaf.DNSNames) > 0 || len(leaf.IPAddresses) > 0 || len(leaf.EmailAddresses) > 0 {
		return "", errors.New("RLS CA client certificate must have no DNS, IP or email SANs")
	}
	if len(leaf.URIs) != 1 {
		return "", fmt.Errorf("RLS CA client certificate must have exactly one URI SAN, got %d", len(leaf.URIs))
	}
	nodeID := leaf.URIs[0].String()
	id, ok := scope.ParseNodeID(nodeID)
	if !ok || id.NodeID() != nodeID {
		return "", fmt.Errorf("RLS CA client certificate URI SAN %q is not a rate limit service identity", nodeID)
	}
	return nodeID, nil
}

// clientAuthInfo is the AuthInfo of a configuration server connection. It carries the client
// identity verified during the TLS handshake, so the connection keeps it until it reconnects,
// even when the RLS CA changes.
type clientAuthInfo struct {
	credentials.TLSInfo
	Identity clientIdentity
}

// configServerCredentials are the gRPC transport credentials of the configuration server. They
// serve the control plane certificate, and accept clients signed by the control plane CA or the
// RLS CA, recording which identity verified each connection.
type configServerCredentials struct {
	// base is the server TLS configuration; its ClientCAs (possibly returned per handshake by
	// GetConfigForClient) are the control plane CA.
	base     *tls.Config
	verifier *clientVerifier
}

var _ credentials.TransportCredentials = (*configServerCredentials)(nil)

// NewServerCredentials returns the gRPC transport credentials of the configuration server. base
// is the server TLS configuration, whose ClientCAs are the control plane CA. rlsCA is nil when
// dedicated rate limit services are disabled.
func NewServerCredentials(base *tls.Config, rlsCA RLSCASource) credentials.TransportCredentials {
	return newConfigServerCredentials(base, rlsCA)
}

func newConfigServerCredentials(base *tls.Config, rlsCA RLSCASource) *configServerCredentials {
	return &configServerCredentials{
		base:     base,
		verifier: &clientVerifier{rlsCA: rlsCA, now: time.Now},
	}
}

// ServerHandshake implements credentials.TransportCredentials.
func (c *configServerCredentials) ServerHandshake(rawConn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	var identity *clientIdentity
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			base := c.base
			if base.GetConfigForClient != nil {
				loaded, err := base.GetConfigForClient(hello)
				if err != nil {
					return nil, err
				}
				if loaded != nil {
					base = loaded
				}
			}
			connCfg := base.Clone()
			controlPlaneCAs := connCfg.ClientCAs
			// Chains are verified against both CAs below, rather than by crypto/tls against one.
			connCfg.GetConfigForClient = nil
			connCfg.ClientCAs = nil
			connCfg.ClientAuth = tls.RequireAnyClientCert
			// Every connection is authorized from its own client certificate: session tickets are
			// disabled, and VerifyConnection runs on every handshake, including resumed ones.
			connCfg.SessionTicketsDisabled = true
			connCfg.VerifyPeerCertificate = nil
			connCfg.VerifyConnection = func(cs tls.ConnectionState) error {
				id, err := c.verifier.verify(cs.PeerCertificates, controlPlaneCAs)
				if err != nil {
					return err
				}
				identity = &id
				return nil
			}
			if !slices.Contains(connCfg.NextProtos, "h2") {
				connCfg.NextProtos = append(connCfg.NextProtos, "h2")
			}
			return connCfg, nil
		},
	}

	conn, info, err := credentials.NewTLS(cfg).ServerHandshake(rawConn)
	if err != nil {
		return nil, nil, err
	}
	tlsInfo, ok := info.(credentials.TLSInfo)
	if !ok || identity == nil {
		_ = conn.Close()
		return nil, nil, errors.New("configuration client was not verified")
	}
	return conn, clientAuthInfo{TLSInfo: tlsInfo, Identity: *identity}, nil
}

// ClientHandshake implements credentials.TransportCredentials. The configuration server never
// dials.
func (c *configServerCredentials) ClientHandshake(context.Context, string, net.Conn) (net.Conn, credentials.AuthInfo, error) {
	return nil, nil, errors.New("configuration server credentials don't support client handshakes")
}

// Info implements credentials.TransportCredentials.
func (c *configServerCredentials) Info() credentials.ProtocolInfo {
	return credentials.NewTLS(c.base).Info()
}

// Clone implements credentials.TransportCredentials.
func (c *configServerCredentials) Clone() credentials.TransportCredentials {
	return &configServerCredentials{base: c.base.Clone(), verifier: c.verifier}
}

// OverrideServerName implements credentials.TransportCredentials.
func (c *configServerCredentials) OverrideServerName(string) error {
	return nil
}

// identityFromContext returns the client identity of a gRPC request context.
func identityFromContext(ctx context.Context) (clientIdentity, bool) {
	p, ok := peer.FromContext(ctx)
	if !ok || p.AuthInfo == nil {
		return clientIdentity{}, false
	}
	info, ok := p.AuthInfo.(clientAuthInfo)
	if !ok {
		return clientIdentity{}, false
	}
	return info.Identity, true
}

// streamState is the identity of a stream's client, and for delta streams the node ID the
// stream last identified.
type streamState struct {
	identity clientIdentity
	nodeID   string
}

// authorizer enforces, on every configuration request, that a client only fetches the snapshot
// of its own identity.
type authorizer struct {
	logger logging.Logger

	mu sync.Mutex
	// SotW and delta stream IDs are counted separately, so they are tracked separately.
	streams      map[int64]*streamState
	deltaStreams map[int64]*streamState
}

// ServerCallbacks returns the xDS server callbacks that authorize every configuration request
// against the client identity verified by the credentials of NewServerCredentials.
func ServerCallbacks(logger logging.Logger) serverv3.CallbackFuncs {
	return newAuthorizer(logger).callbacks()
}

func newAuthorizer(logger logging.Logger) *authorizer {
	return &authorizer{
		logger:       logger,
		streams:      map[int64]*streamState{},
		deltaStreams: map[int64]*streamState{},
	}
}

// callbacks returns the xDS server callbacks that enforce the authorization.
func (a *authorizer) callbacks() serverv3.CallbackFuncs {
	return serverv3.CallbackFuncs{
		StreamOpenFunc: func(ctx context.Context, streamID int64, _ string) error {
			return a.open(ctx, a.streams, streamID)
		},
		StreamClosedFunc: func(_ context.Context, streamID int64, _ *corev3.Node) {
			a.close(a.streams, streamID)
		},
		StreamRequestFunc: func(_ context.Context, streamID int64, req *discoveryv3.DiscoveryRequest) error {
			// The SotW server fills in the stream's node before calling this.
			return a.authorize(a.streams, streamID, req.GetNode())
		},
		DeltaStreamOpenFunc: func(ctx context.Context, streamID int64, _ string) error {
			return a.open(ctx, a.deltaStreams, streamID)
		},
		DeltaStreamClosedFunc: func(_ context.Context, streamID int64, _ *corev3.Node) {
			a.close(a.deltaStreams, streamID)
		},
		StreamDeltaRequestFunc: func(_ context.Context, streamID int64, req *discoveryv3.DeltaDiscoveryRequest) error {
			// The delta server fills in the stream's node only after calling this.
			return a.authorize(a.deltaStreams, streamID, req.GetNode())
		},
		FetchRequestFunc: func(ctx context.Context, req *discoveryv3.DiscoveryRequest) error {
			id, ok := identityFromContext(ctx)
			if !ok {
				return status.Error(codes.Unauthenticated, "unauthenticated configuration client")
			}
			return a.check(id, req.GetNode().GetId())
		},
	}
}

func (a *authorizer) open(ctx context.Context, streams map[int64]*streamState, streamID int64) error {
	id, ok := identityFromContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "unauthenticated configuration client")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	streams[streamID] = &streamState{identity: id}
	return nil
}

func (a *authorizer) close(streams map[int64]*streamState, streamID int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(streams, streamID)
}

func (a *authorizer) authorize(streams map[int64]*streamState, streamID int64, node *corev3.Node) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	st, ok := streams[streamID]
	if !ok {
		return status.Error(codes.Unauthenticated, "unauthenticated configuration client")
	}
	if node != nil {
		st.nodeID = node.GetId()
	}
	return a.check(st.identity, st.nodeID)
}

func (a *authorizer) check(id clientIdentity, nodeID string) error {
	if id.allows(nodeID) {
		return nil
	}
	a.logger.Info("denied a rate limit configuration request", "client", id.Kind,
		"clientIdentity", id.NodeID, "nodeID", nodeID)
	return status.Errorf(codes.PermissionDenied, "client may not fetch the configuration of node %q", nodeID)
}
