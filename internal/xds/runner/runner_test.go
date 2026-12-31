// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package runner

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tsaarni/certyaml"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ktypes "k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/extension/types"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/message"
)

func newTestTraceContext() context.Context {
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x7, 0x8, 0x9, 0xa, 0xb, 0xc, 0xd, 0xe, 0xf, 0x0},
		SpanID:     trace.SpanID{0xa, 0xb, 0xc, 0xd, 0xe, 0xf, 0x0, 0x1},
		TraceFlags: trace.FlagsSampled,
	})
	return trace.ContextWithSpanContext(context.Background(), sc)
}

func TestTLSConfig(t *testing.T) {
	// Create trusted CA, server and client certs.
	trustedCACert := certyaml.Certificate{
		Subject: "cn=trusted-ca",
	}
	egCertBeforeRotation := certyaml.Certificate{
		Subject:         "cn=eg-before-rotation",
		SubjectAltNames: []string{"DNS:localhost"},
		Issuer:          &trustedCACert,
	}
	egCertAfterRotation := certyaml.Certificate{
		Subject:         "cn=eg-after-rotation",
		SubjectAltNames: []string{"DNS:localhost"},
		Issuer:          &trustedCACert,
	}
	trustedEnvoyCert := certyaml.Certificate{
		Subject: "cn=trusted-envoy",
		Issuer:  &trustedCACert,
	}

	// Create another CA and a client cert to test that untrusted clients are denied.
	untrustedCACert := certyaml.Certificate{
		Subject: "cn=untrusted-ca",
	}
	untrustedClientCert := certyaml.Certificate{
		Subject: "cn=untrusted-client",
		Issuer:  &untrustedCACert,
	}

	caCertPool := x509.NewCertPool()
	ca, err := trustedCACert.X509Certificate()
	require.NoError(t, err)
	caCertPool.AddCert(&ca)

	tests := map[string]struct {
		serverCredentials *certyaml.Certificate
		clientCredentials *certyaml.Certificate
		expectError       bool
	}{
		"successful TLS connection established": {
			serverCredentials: &egCertBeforeRotation,
			clientCredentials: &trustedEnvoyCert,
			expectError:       false,
		},
		"rotating server credentials returns new server cert": {
			serverCredentials: &egCertAfterRotation,
			clientCredentials: &trustedEnvoyCert,
			expectError:       false,
		},
		"rotating server credentials again to ensure rotation can be repeated": {
			serverCredentials: &egCertBeforeRotation,
			clientCredentials: &trustedEnvoyCert,
			expectError:       false,
		},
		"fail to connect with client certificate which is not signed by correct CA": {
			serverCredentials: &egCertBeforeRotation,
			clientCredentials: &untrustedClientCert,
			expectError:       true,
		},
	}

	// Create temporary directory to store certificates and key for the server.
	configDir, err := os.MkdirTemp("", "eg-testdata-")
	require.NoError(t, err)
	defer os.RemoveAll(configDir)

	caFile := filepath.Join(configDir, "ca.crt")
	certFile := filepath.Join(configDir, "tls.crt")
	keyFile := filepath.Join(configDir, "tls.key")

	// Initial set of credentials must be written into temp directory before
	// starting the tests to avoid error at server startup.
	err = trustedCACert.WritePEM(caFile, keyFile)
	require.NoError(t, err)
	err = egCertBeforeRotation.WritePEM(certFile, keyFile)
	require.NoError(t, err)

	// Start a dummy server.
	tlsCfg, err := crypto.LoadTLSConfig(certFile, keyFile, caFile)
	require.NoError(t, err)

	g := grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsCfg)))
	if g == nil {
		t.Error("failed to create server")
	}

	address := "localhost:8001"
	l, err := net.Listen("tcp", address)
	require.NoError(t, err)

	go func() {
		err := g.Serve(l)
		require.NoError(t, err)
	}()
	defer g.GracefulStop()

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Store certificate and key to temp dir used by serveContext.
			err = tc.serverCredentials.WritePEM(certFile, keyFile)
			require.NoError(t, err)
			clientCert, _ := tc.clientCredentials.TLSCertificate()
			receivedCert, err := tryConnect(address, &clientCert, caCertPool)
			gotError := err != nil
			if gotError != tc.expectError {
				t.Errorf("Unexpected result when connecting to the server: %s", err)
			}
			if err == nil {
				expectedCert, _ := tc.serverCredentials.X509Certificate()
				assert.Equal(t, &expectedCert, receivedCert)
			}
		})
	}
}

// tryConnect tries to establish TLS connection to the server.
// If successful, return the server certificate. A nil clientCert means the
// client does not present a certificate.
func tryConnect(address string, clientCert *tls.Certificate, caCertPool *x509.CertPool) (*x509.Certificate, error) {
	clientConfig := &tls.Config{
		ServerName: "localhost",
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{"h2"},
		RootCAs:    caCertPool,
	}
	if clientCert != nil {
		clientConfig.Certificates = []tls.Certificate{*clientCert}
	}
	conn, err := tls.Dial("tcp", address, clientConfig)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	err = peekError(conn)
	if err != nil {
		return nil, err
	}

	return conn.ConnectionState().PeerCertificates[0], nil
}

// peekError is a workaround for TLS 1.3: due to shortened handshake, TLS alert
// from server is received at first read from the socket. To receive alert for
// bad certificate, this function tries to read one byte.
// Adapted from https://golang.org/src/crypto/tls/handshake_client_test.go
func peekError(conn net.Conn) error {
	_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	_, err := conn.Read(make([]byte, 1))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}

		var netErr net.Error
		if !errors.As(netErr, &netErr) || !netErr.Timeout() {
			return err
		}
	}
	return nil
}

// setupTLSCerts creates temporary TLS certificates for testing
func setupTLSCerts(t *testing.T) (caFile, certFile, keyFile string, cleanup func()) {
	configDir, err := os.MkdirTemp("", "eg-runner-test-")
	require.NoError(t, err)

	caFile = filepath.Join(configDir, "ca.crt")
	certFile = filepath.Join(configDir, "tls.crt")
	keyFile = filepath.Join(configDir, "tls.key")

	// Create certificates
	trustedCACert := certyaml.Certificate{
		Subject: "cn=test-ca",
	}
	serverCert := certyaml.Certificate{
		Subject:         "cn=test-server",
		SubjectAltNames: []string{"DNS:localhost"},
		Issuer:          &trustedCACert,
	}

	err = trustedCACert.WritePEM(caFile, keyFile)
	require.NoError(t, err)
	err = serverCert.WritePEM(certFile, keyFile)
	require.NoError(t, err)

	return caFile, certFile, keyFile, func() {
		os.RemoveAll(configDir)
	}
}

func TestStartXdsListenFailed(t *testing.T) {
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	defer cleanup()

	// Occupy the xDS port so Start can't bind it.
	addr := net.JoinHostPort(XdsServerAddress, strconv.Itoa(XdsServerPort))
	l, err := net.Listen("tcp", addr)
	require.NoError(t, err)
	defer l.Close()

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{
		Server:            *cfg,
		ProviderResources: new(message.ProviderResources),
		XdsIR:             new(message.XdsIR),
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	require.ErrorContains(t, r.Start(ctx), "failed to listen")
}

func TestRunner(t *testing.T) {
	// Setup TLS certificates
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	defer cleanup()

	// Setup
	xdsIR := new(message.XdsIR)
	pResource := new(message.ProviderResources)
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{
		Server:            *cfg,
		ProviderResources: pResource,
		XdsIR:             xdsIR,
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(newTestTraceContext())
	defer cancel()

	// Start
	err = r.Start(ctx)
	require.NoError(t, err)
	defer func() {
		cancel()
		time.Sleep(100 * time.Millisecond) // Allow graceful shutdown
	}()

	// xDS is nil at start
	require.Equal(t, map[string]*message.XdsIRWithContext{}, xdsIR.LoadAll())

	// test translation
	path := "example"
	res := ir.Xds{
		HTTP: []*ir.HTTPListener{
			{
				CoreListenerDetails: ir.CoreListenerDetails{
					Name:    "test",
					Address: "0.0.0.0",
					Port:    80,
				},
				Hostnames: []string{"example.com"},
				Routes: []*ir.HTTPRoute{
					{
						Name: "test-route",
						PathMatch: &ir.StringMatch{
							Exact: &path,
						},
						Destination: &ir.RouteDestination{
							Name: "test-dest",
							Settings: []*ir.DestinationSetting{
								{
									Endpoints: []*ir.DestinationEndpoint{
										{
											Host: "10.11.12.13",
											Port: 8080,
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	m := message.XdsIRWithContext{
		XdsIR:   &res,
		Context: newTestTraceContext(),
	}
	xdsIR.Store("test", &m)
	require.Eventually(t, func() bool {
		// Check that the cache has the snapshot for our test key
		return r.cache.SnapshotHasIrKey("test")
	}, time.Second*5, time.Millisecond*50)

	// Delete the IR triggering an xds delete
	xdsIR.Delete("test")
	require.Eventually(t, func() bool {
		// Wait for the IR to be empty after deletion
		return !r.cache.SnapshotHasIrKey("test") && len(xdsIR.LoadAll()) == 0
	}, time.Second*5, time.Millisecond*50)
}

// patchPolicyStatus returns the status of an EnvoyPatchPolicy in the default
// namespace, with one ancestor per given Gateway name.
func patchPolicyStatus(name string, gateways ...string) *ir.EnvoyPatchPolicyStatus {
	status := &gwapiv1.PolicyStatus{}
	for _, gateway := range gateways {
		status.Ancestors = append(status.Ancestors, gwapiv1.PolicyAncestorStatus{
			AncestorRef: gwapiv1.ParentReference{Name: gwapiv1.ObjectName(gateway)},
			Conditions:  []metav1.Condition{{Type: "Accepted", Status: metav1.ConditionTrue, Reason: "Accepted"}},
		})
	}
	return &ir.EnvoyPatchPolicyStatus{Name: name, Namespace: "default", Status: status}
}

// storedPatchPolicyStatuses returns the stored EnvoyPatchPolicy statuses, each
// as the policy name and the Gateway names of its ancestors.
func storedPatchPolicyStatuses(resources *message.ProviderResources) map[string][]string {
	stored := map[string][]string{}
	for key, status := range resources.EnvoyPatchPolicyStatuses.LoadAll() {
		gateways := []string{}
		for i := range status.Ancestors {
			gateways = append(gateways, string(status.Ancestors[i].AncestorRef.Name))
		}
		stored[key.Name] = gateways
	}
	return stored
}

func TestEnvoyPatchPolicyStatuses(t *testing.T) {
	tests := []struct {
		name  string
		steps func(r *Runner)
		want  map[string][]string
	}{
		{
			name: "statuses of another xds ir are kept",
			steps: func(r *Runner) {
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp-a", "gw-a")})
				r.publishEnvoyPatchPolicyStatuses("gw-b", nil)
			},
			want: map[string][]string{"epp-a": {"gw-a"}},
		},
		{
			name: "status no longer reported by its xds ir is deleted",
			steps: func(r *Runner) {
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{
					patchPolicyStatus("epp-a", "gw-a"),
					patchPolicyStatus("epp-a2", "gw-a"),
				})
				r.publishEnvoyPatchPolicyStatuses("gw-b", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp-b", "gw-b")})
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp-a", "gw-a")})
			},
			want: map[string][]string{"epp-a": {"gw-a"}, "epp-b": {"gw-b"}},
		},
		{
			name: "statuses of a deleted xds ir are deleted",
			steps: func(r *Runner) {
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp-a", "gw-a")})
				r.publishEnvoyPatchPolicyStatuses("gw-b", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp-b", "gw-b")})
				r.deleteEnvoyPatchPolicyStatuses("gw-a")
			},
			want: map[string][]string{"epp-b": {"gw-b"}},
		},
		{
			name: "policy moved to another xds ir that is translated first",
			steps: func(r *Runner) {
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp", "gw-a")})
				r.publishEnvoyPatchPolicyStatuses("gw-b", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp", "gw-b")})
				r.publishEnvoyPatchPolicyStatuses("gw-a", nil)
			},
			want: map[string][]string{"epp": {"gw-b"}},
		},
		{
			name: "policy moved to another xds ir that is translated last",
			steps: func(r *Runner) {
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp", "gw-a")})
				r.publishEnvoyPatchPolicyStatuses("gw-a", nil)
				r.publishEnvoyPatchPolicyStatuses("gw-b", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp", "gw-b")})
			},
			want: map[string][]string{"epp": {"gw-b"}},
		},
		{
			name: "status without ancestors is not stored and keeps the stored one",
			steps: func(r *Runner) {
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{patchPolicyStatus("epp-a", "gw-a")})
				r.publishEnvoyPatchPolicyStatuses("gw-a", []*ir.EnvoyPatchPolicyStatus{
					patchPolicyStatus("epp-a"),
					patchPolicyStatus("epp-a2"),
				})
			},
			want: map[string][]string{"epp-a": {"gw-a"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pResource := new(message.ProviderResources)
			r := New(&Config{ProviderResources: pResource})
			tc.steps(r)
			require.Equal(t, tc.want, storedPatchPolicyStatuses(pResource))
		})
	}
}

func TestRunner_EnvoyPatchPolicyStatuses(t *testing.T) {
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	defer cleanup()

	xdsIR := new(message.XdsIR)
	pResource := new(message.ProviderResources)
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{
		Server:            *cfg,
		ProviderResources: pResource,
		XdsIR:             xdsIR,
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(newTestTraceContext())
	require.NoError(t, r.Start(ctx))
	defer func() {
		cancel()
		require.NoError(t, r.Close())
	}()

	// Updates are handled one at a time, so once the status of a Gateway's
	// policy is stored, the Gateways stored before it are fully handled.
	for _, gateway := range []string{"gw-a", "gw-b", "gw-c"} {
		policy := "epp-" + gateway
		xdsIR.Store(gateway, &message.XdsIRWithContext{
			XdsIR: &ir.Xds{EnvoyPatchPolicies: []*ir.EnvoyPatchPolicy{
				{EnvoyPatchPolicyStatus: *patchPolicyStatus(policy, gateway)},
			}},
			Context: newTestTraceContext(),
		})
		require.Eventually(t, func() bool {
			_, ok := pResource.EnvoyPatchPolicyStatuses.Load(ktypes.NamespacedName{Namespace: "default", Name: policy})
			return ok
		}, time.Second*5, time.Millisecond*50)
	}
	require.Contains(t, storedPatchPolicyStatuses(pResource), "epp-gw-a")

	// Deleting a Gateway deletes the statuses of its policies only.
	xdsIR.Delete("gw-a")
	require.Eventually(t, func() bool {
		_, ok := pResource.EnvoyPatchPolicyStatuses.Load(ktypes.NamespacedName{Namespace: "default", Name: "epp-gw-a"})
		return !ok
	}, time.Second*5, time.Millisecond*50)
	stored := storedPatchPolicyStatuses(pResource)
	require.Contains(t, stored, "epp-gw-b")
	require.Contains(t, stored, "epp-gw-c")
}

// startPatchPolicyRunner starts a Runner that is closed when the test ends, and
// returns the maps it reads the xDS IRs from and stores the statuses in.
func startPatchPolicyRunner(t *testing.T) (*message.XdsIR, *message.ProviderResources) {
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	t.Cleanup(cleanup)

	xdsIR := new(message.XdsIR)
	pResource := new(message.ProviderResources)
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{
		Server:            *cfg,
		ProviderResources: pResource,
		XdsIR:             xdsIR,
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(newTestTraceContext())
	require.NoError(t, r.Start(ctx))
	t.Cleanup(func() {
		cancel()
		require.NoError(t, r.Close())
	})
	return xdsIR, pResource
}

// patchPolicyXdsIR returns a new xDS IR with one EnvoyPatchPolicy that is
// accepted and, as after every reconcile, not yet programmed.
func patchPolicyXdsIR(gateway string) *message.XdsIRWithContext {
	return &message.XdsIRWithContext{
		XdsIR:   &ir.Xds{EnvoyPatchPolicies: []*ir.EnvoyPatchPolicy{{EnvoyPatchPolicyStatus: *patchPolicyStatus("epp-"+gateway, gateway)}}},
		Context: newTestTraceContext(),
	}
}

// patchPolicyProgrammed reports whether the stored status of the Gateway's
// EnvoyPatchPolicy is programmed.
func patchPolicyProgrammed(resources *message.ProviderResources, gateway string) bool {
	policyStatus, ok := resources.EnvoyPatchPolicyStatuses.Load(ktypes.NamespacedName{Namespace: "default", Name: "epp-" + gateway})
	if !ok || len(policyStatus.Ancestors) != 1 {
		return false
	}
	programmed := meta.FindStatusCondition(policyStatus.Ancestors[0].Conditions, string(egv1a1.PolicyConditionProgrammed))
	return programmed != nil && programmed.Status == metav1.ConditionTrue
}

// TestRunner_EnvoyPatchPolicyStatusNotRaced stores new IRs while earlier ones are
// still being translated, so that the watchable map compares the IR it handed to the
// runner with the next one during translation. Run with -race.
func TestRunner_EnvoyPatchPolicyStatusNotRaced(t *testing.T) {
	xdsIR, pResource := startPatchPolicyRunner(t)

	for i := range 200 {
		x := patchPolicyXdsIR("gw-a")
		// Make each IR differ in a field after EnvoyPatchPolicies, so that the
		// comparison reads the policy status before it finds the difference.
		x.XdsIR.ClientCertificates = []*ir.TLSCertificate{{Name: strconv.Itoa(i)}}
		xdsIR.Store("gw-a", x)
		time.Sleep(time.Millisecond) // Spread the stores over the translations.
	}

	require.Eventually(t, func() bool {
		return patchPolicyProgrammed(pResource, "gw-a")
	}, time.Second*5, time.Millisecond*50)
}

// TestRunner_EnvoyPatchPolicyStatusesOfUnchangedXdsIRs asserts that the status of
// every Gateway's policy is still there for a reader that comes late, such as the
// status updater of a replica that becomes the leader. An unchanged IR is not
// translated again, so a status that was dropped would not come back.
func TestRunner_EnvoyPatchPolicyStatusesOfUnchangedXdsIRs(t *testing.T) {
	xdsIR, pResource := startPatchPolicyRunner(t)

	// Wait for each status, so that the Gateways are translated one after the other.
	gateways := []string{"gw-a", "gw-b", "gw-c"}
	for _, gateway := range gateways {
		xdsIR.Store(gateway, patchPolicyXdsIR(gateway))
		require.Eventually(t, func() bool {
			return patchPolicyProgrammed(pResource, gateway)
		}, time.Second*5, time.Millisecond*10)
	}

	// Each reconcile stores all IRs again.
	for range 5 {
		for _, gateway := range gateways {
			xdsIR.Store(gateway, patchPolicyXdsIR(gateway))
		}
	}

	// Updates are handled in order, so once the status of this last change is
	// stored, all the updates before it are handled.
	xdsIR.Store("gw-d", patchPolicyXdsIR("gw-d"))
	require.Eventually(t, func() bool {
		return patchPolicyProgrammed(pResource, "gw-d")
	}, time.Second*5, time.Millisecond*10)

	for _, gateway := range gateways {
		assert.True(t, patchPolicyProgrammed(pResource, gateway), "the policy of %s must be programmed", gateway)
	}
}

// TestRunner_CloseWaitsForGoroutines asserts that Close does not return until
// the goroutines started by Start have actually exited, rather than racing
// with them. It verifies this by checking that the xDS server's listening
// port is free the instant Close returns, with no grace-period sleep.
func TestRunner_CloseWaitsForGoroutines(t *testing.T) {
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	defer cleanup()

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{
		Server:            *cfg,
		ProviderResources: new(message.ProviderResources),
		XdsIR:             new(message.XdsIR),
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(newTestTraceContext())
	require.NoError(t, r.Start(ctx))

	cancel()
	require.NoError(t, r.Close())

	// If Close returned before serveXdsServer's grpc.Server had actually
	// stopped and released the listener, this bind would fail.
	addr := net.JoinHostPort(XdsServerAddress, strconv.Itoa(XdsServerPort))
	l, err := net.Listen("tcp", addr)
	require.NoError(t, err, "xDS server port should be free immediately after Close returns")
	require.NoError(t, l.Close())
}

func TestRunner_withMaxReceiveMessageSize(t *testing.T) {
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	defer cleanup()

	xdsIR := new(message.XdsIR)
	pResource := new(message.ProviderResources)
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	size := resource.MustParse("100Mi")
	cfg.EnvoyGateway.XDSServer = &egv1a1.XDSServer{
		MaxReceiveMessageSize: &size,
	}

	r := New(&Config{
		Server:            *cfg,
		ProviderResources: pResource,
		XdsIR:             xdsIR,
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(newTestTraceContext())
	defer cancel()

	err = r.Start(ctx)
	require.NoError(t, err)
}

func TestRunner_withExtensionManager_FailOpen(t *testing.T) {
	// Setup TLS certificates
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	defer cleanup()

	// Setup
	xdsIR := new(message.XdsIR)
	pResource := new(message.ProviderResources)

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	require.NotNil(t, cfg)

	extMgr := &extManagerMock{}
	extMgr.ShouldFailOpen = true

	r := New(&Config{
		Server:            *cfg,
		ProviderResources: pResource,
		XdsIR:             xdsIR,
		ExtensionManager:  extMgr,
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(newTestTraceContext())
	defer cancel()

	// Start
	err = r.Start(ctx)
	require.NoError(t, err)
	defer func() {
		cancel()
		time.Sleep(100 * time.Millisecond) // Allow graceful shutdown
	}()

	// xDS is nil at start
	require.Equal(t, map[string]*message.XdsIRWithContext{}, xdsIR.LoadAll())

	// test translation
	path := "example"
	res := ir.Xds{
		HTTP: []*ir.HTTPListener{
			{
				CoreListenerDetails: ir.CoreListenerDetails{
					Name:    "test",
					Address: "0.0.0.0",
					Port:    80,
				},
				Hostnames: []string{"example.com"},
				Routes: []*ir.HTTPRoute{
					{
						Name: "test-route",
						PathMatch: &ir.StringMatch{
							Exact: &path,
						},
						Destination: &ir.RouteDestination{
							Name: "test-dest",
							Settings: []*ir.DestinationSetting{
								{
									Endpoints: []*ir.DestinationEndpoint{
										{
											Host: "10.11.12.13",
											Port: 8080,
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	m := message.XdsIRWithContext{
		XdsIR:   &res,
		Context: newTestTraceContext(),
	}
	xdsIR.Store("test", &m)
	require.Eventually(t, func() bool {
		// Since the extension manager is configured to fail open, in an event of an error
		// from the extension manager hooks, xds update should be published.
		return r.cache.SnapshotHasIrKey("test")
	}, time.Second*5, time.Millisecond*50)
}

func TestRunner_withExtensionManager_FailClosed(t *testing.T) {
	// Setup TLS certificates
	caFile, certFile, keyFile, cleanup := setupTLSCerts(t)
	defer cleanup()

	// Setup
	xdsIR := new(message.XdsIR)
	pResource := new(message.ProviderResources)

	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	require.NotNil(t, cfg)

	extMgr := &extManagerMock{}

	r := New(&Config{
		Server:            *cfg,
		ProviderResources: pResource,
		XdsIR:             xdsIR,
		ExtensionManager:  extMgr,
		TLSCertPath:       certFile,
		TLSKeyPath:        keyFile,
		TLSCaPath:         caFile,
	})

	ctx, cancel := context.WithCancel(newTestTraceContext())
	defer cancel()

	// Start
	err = r.Start(ctx)
	require.NoError(t, err)
	defer func() {
		cancel()
		time.Sleep(100 * time.Millisecond) // Allow graceful shutdown
	}()

	// xDS is nil at start
	require.Equal(t, map[string]*message.XdsIRWithContext{}, xdsIR.LoadAll())

	// test translation
	path := "example"
	res := ir.Xds{
		HTTP: []*ir.HTTPListener{
			{
				CoreListenerDetails: ir.CoreListenerDetails{
					Name:    "test",
					Address: "0.0.0.0",
					Port:    80,
				},
				Hostnames: []string{"example.com"},
				Routes: []*ir.HTTPRoute{
					{
						Name: "test-route",
						PathMatch: &ir.StringMatch{
							Exact: &path,
						},
						Destination: &ir.RouteDestination{
							Name: "test-dest",
							Settings: []*ir.DestinationSetting{
								{
									Endpoints: []*ir.DestinationEndpoint{
										{
											Host: "10.11.12.13",
											Port: 8080,
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	m := message.XdsIRWithContext{
		XdsIR:   &res,
		Context: newTestTraceContext(),
	}
	xdsIR.Store("test", &m)
	require.Never(t, func() bool {
		// Since the extension manager is configured to fail closed, in an event of an error
		// from the extension manager hooks, xds update should not be published.
		return r.cache.SnapshotHasIrKey("test")
	}, time.Second*5, time.Millisecond*50)
}

type extManagerMock struct {
	types.Manager
	ShouldFailOpen bool
}

func (m *extManagerMock) GetPostXDSHookClient(xdsHookType egv1a1.XDSTranslatorHook) (types.XDSHookClient, error) {
	if xdsHookType == egv1a1.XDSHTTPListener {
		return &xdsHookClientMock{}, nil
	}

	return nil, nil
}

func (m *extManagerMock) FailOpen() bool {
	return m.ShouldFailOpen
}

type xdsHookClientMock struct {
	types.XDSHookClient
}

func (c *xdsHookClientMock) PostHTTPListenerModifyHook(*listenerv3.Listener, []*unstructured.Unstructured) (*listenerv3.Listener, types.HookResult, error) {
	return nil, types.HookResult{}, fmt.Errorf("assuming a network error during the call")
}

func TestProxyInfraNameAndNamespace(t *testing.T) {
	tests := []struct {
		name                 string
		irKey                string
		gatewayNamespaceMode bool
		wantName             string
		wantNamespace        string
	}{
		{name: "gateway", irKey: "default/web", wantName: "default/web", wantNamespace: "envoy-gateway-system"},
		{name: "merged gateways", irKey: "eg", wantName: "eg", wantNamespace: "envoy-gateway-system"},
		{name: "gateway namespace mode", irKey: "default/web", gatewayNamespaceMode: true, wantName: "web", wantNamespace: "default"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, namespace := proxyInfraNameAndNamespace(tt.irKey, "envoy-gateway-system", tt.gatewayNamespaceMode)
			require.Equal(t, tt.wantName, name)
			require.Equal(t, tt.wantNamespace, namespace)
		})
	}
}

func TestGetRandomMaxConnectionAge(t *testing.T) {
	// Counter to track how many times each value is returned
	counts := make(map[time.Duration]int)

	// Call the function 100 times
	for i := 0; i < 100; i++ {
		value := getRandomMaxConnectionAge()

		// Verify the value is one of the expected values from maxConnectionAgeValues
		found := false
		for _, expected := range maxConnectionAgeValues {
			if value == expected {
				found = true
				break
			}
		}
		assert.True(t, found, "Unexpected value returned: %v", value)

		// Track counts
		counts[value]++
	}

	// Verify each known duration gets called at least 10 times
	for _, expectedValue := range maxConnectionAgeValues {
		count := counts[expectedValue]
		assert.GreaterOrEqual(t, count, 10, "Expected value %v to be called at least 10 times, got %d", expectedValue, count)
	}

	// Verify we got different values (randomness check)
	assert.Len(t, counts, len(maxConnectionAgeValues), "Should see all possible values")
}

func TestLoadServerTLSConfig_GatewayNamespaceMode(t *testing.T) {
	trustedCA := certyaml.Certificate{Subject: "cn=trusted-ca"}
	serverCertBefore := certyaml.Certificate{
		Subject:         "cn=eg-before-rotation",
		SubjectAltNames: []string{"DNS:localhost"},
		Issuer:          &trustedCA,
	}
	serverCertAfter := certyaml.Certificate{
		Subject:         "cn=eg-after-rotation",
		SubjectAltNames: []string{"DNS:localhost"},
		Issuer:          &trustedCA,
	}

	untrustedCA := certyaml.Certificate{Subject: "cn=untrusted-ca"}
	untrustedClientCert := certyaml.Certificate{
		Subject: "cn=untrusted-client",
		Issuer:  &untrustedCA,
	}

	caCertPool := x509.NewCertPool()
	ca, err := trustedCA.X509Certificate()
	require.NoError(t, err)
	caCertPool.AddCert(&ca)

	configDir := t.TempDir()
	certFile := filepath.Join(configDir, "tls.crt")
	keyFile := filepath.Join(configDir, "tls.key")
	require.NoError(t, serverCertBefore.WritePEM(certFile, keyFile))

	// Exercise the helper used by Start() in the GNM branch.
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{
		Server:      *cfg,
		TLSCertPath: certFile,
		TLSKeyPath:  keyFile,
	})

	tlsCfg, err := r.loadServerTLSConfig()
	require.NoError(t, err)
	require.NotNil(t, tlsCfg)

	// Server-only TLS: no mTLS, TLS 1.3, per-handshake reload.
	require.NotNil(t, tlsCfg.GetConfigForClient)
	require.Equal(t, tls.NoClientCert, tlsCfg.ClientAuth)
	require.Equal(t, uint16(tls.VersionTLS13), tlsCfg.MinVersion)
	require.Empty(t, tlsCfg.Certificates,
		"top-level Certificates should be empty so per-handshake reload is used")

	g := grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsCfg)))
	t.Cleanup(g.GracefulStop)

	l, err := net.Listen("tcp", "localhost:0")
	require.NoError(t, err)
	go func() { _ = g.Serve(l) }()
	address := l.Addr().String()

	// Client without any cert succeeds (no mTLS).
	got, err := tryConnect(address, nil, caCertPool)
	require.NoError(t, err)
	expected, err := serverCertBefore.X509Certificate()
	require.NoError(t, err)
	assert.Equal(t, expected.Subject.CommonName, got.Subject.CommonName)

	// Client with an untrusted cert also succeeds; JWT authenticates peers.
	untrustedTLS, err := untrustedClientCert.TLSCertificate()
	require.NoError(t, err)
	got, err = tryConnect(address, &untrustedTLS, caCertPool)
	require.NoError(t, err)
	assert.Equal(t, expected.Subject.CommonName, got.Subject.CommonName)

	// Rotate the cert on disk; the next handshake serves the new identity.
	require.NoError(t, serverCertAfter.WritePEM(certFile, keyFile))

	got, err = tryConnect(address, nil, caCertPool)
	require.NoError(t, err)
	expectedAfter, err := serverCertAfter.X509Certificate()
	require.NoError(t, err)
	assert.Equal(t, expectedAfter.Subject.CommonName, got.Subject.CommonName)
	assert.NotEqual(t, expected.Subject.CommonName, got.Subject.CommonName)
}

func TestLoadServerTLSConfig_DefaultsToKubernetesPaths(t *testing.T) {
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	r := New(&Config{Server: *cfg})

	_, err = r.loadServerTLSConfig()
	require.Error(t, err)
}

func TestLoadTLSConfig_HostMode(t *testing.T) {
	// Create temporary directory structure for certs using t.TempDir()
	configHome := t.TempDir()
	certsDir := filepath.Join(configHome, "certs", "envoy-gateway")
	err := os.MkdirAll(certsDir, 0o750)
	require.NoError(t, err)

	// Create test certificates
	trustedCACert := certyaml.Certificate{
		Subject: "cn=test-ca",
	}
	serverCert := certyaml.Certificate{
		Subject:         "cn=test-server",
		SubjectAltNames: []string{"DNS:localhost"},
		Issuer:          &trustedCACert,
	}

	caFile := filepath.Join(certsDir, "ca.crt")
	certFile := filepath.Join(certsDir, "tls.crt")
	keyFile := filepath.Join(certsDir, "tls.key")

	err = trustedCACert.WritePEM(caFile, keyFile)
	require.NoError(t, err)
	err = serverCert.WritePEM(certFile, keyFile)
	require.NoError(t, err)

	// Configure host mode with custom configHome (certs are stored in configHome)
	// MUST be set BEFORE creating Runner since Config{Server: *cfg} makes a copy
	cfg, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	cfg.EnvoyGateway.Provider = &egv1a1.EnvoyGatewayProvider{
		Type: egv1a1.ProviderTypeCustom,
		Custom: &egv1a1.EnvoyGatewayCustomProvider{
			Infrastructure: &egv1a1.EnvoyGatewayInfrastructureProvider{
				Type: egv1a1.InfrastructureProviderTypeHost,
				Host: &egv1a1.EnvoyGatewayHostInfrastructureProvider{
					ConfigHome: &configHome,
				},
			},
		},
	}

	r := &Runner{
		Config: Config{
			Server: *cfg,
		},
	}

	// Test loadTLSConfig with host mode
	tlsConfig, err := r.loadTLSConfig()
	require.NoError(t, err)
	require.NotNil(t, tlsConfig)

	// Verify TLS config properties
	// crypto.LoadTLSConfig uses GetConfigForClient callback to load certs on demand
	require.NotNil(t, tlsConfig.GetConfigForClient)
	require.Equal(t, tls.RequireAndVerifyClientCert, tlsConfig.ClientAuth)
	require.Equal(t, uint16(tls.VersionTLS13), tlsConfig.MinVersion)
}
