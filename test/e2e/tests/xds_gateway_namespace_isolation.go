// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	discoveryv3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	secretv3 "github.com/envoyproxy/go-control-plane/envoy/service/secret/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"

	kube "github.com/envoyproxy/gateway/internal/kubernetes"
)

func init() {
	ConformanceTests = append(ConformanceTests, XdsGatewayNamespaceIsolationTest)
}

// XdsGatewayNamespaceIsolationTest checks, against a real installation, that the identity
// a Gateway's proxy is rendered with (node cluster, service account, token audience and
// xDS CA) only grants access to that Gateway's xDS snapshot.
var XdsGatewayNamespaceIsolationTest = suite.ConformanceTest{
	ShortName:   "XdsGatewayNamespaceIsolation",
	Description: "In gateway namespace mode, each proxy receives only its own Gateway's xDS configuration",
	Manifests:   []string{"testdata/xds-gateway-namespace-isolation.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		if !IsGatewayNamespaceMode() {
			t.Skip("XdsGatewayNamespaceIsolation only applies to gateway-namespace-mode")
		}

		gatewayA := types.NamespacedName{Name: "xds-isolation", Namespace: "xds-isolation-a"}
		gatewayB := types.NamespacedName{Name: "xds-isolation", Namespace: "xds-isolation-b"}

		// Each real proxy receives its own configuration.
		for gw, code := range map[types.NamespacedName]int{gatewayA: 201, gatewayB: 202} {
			addr := kubernetes.GatewayAndRoutesMustBeAccepted(t, suite.Client, suite.TimeoutConfig, suite.ControllerName,
				kubernetes.NewGatewayRef(gw), &gwapiv1.HTTPRoute{}, false, gw)
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, suite.RoundTripper, suite.TimeoutConfig, addr, http.ExpectedResponse{
				Namespace: gw.Namespace,
				Request:   http.Request{Path: "/"},
				Response:  http.Response{StatusCodes: []int{code}},
			})
		}

		cli, err := kube.NewForRestConfig(suite.RestConfig)
		require.NoError(t, err)

		proxyA := renderedProxyIdentity(t, suite, cli, gatewayA)
		proxyB := renderedProxyIdentity(t, suite, cli, gatewayB)
		require.NotEqual(t, proxyA.cluster, proxyB.cluster)

		conn := dialXdsServer(t, cli, proxyB.caPEM)

		t.Run("own snapshot", func(t *testing.T) {
			for _, proxy := range []*xdsProxyIdentity{proxyA, proxyB} {
				resp := eventuallyXdsResponse(t, suite, conn, proxy, resourcev3.ListenerType)
				require.NotEmpty(t, resp.GetResources(), "proxy %s received no listeners", proxy.cluster)
			}
		})

		t.Run("other Gateway's snapshot", func(t *testing.T) {
			// Gateway B's token, presented with Gateway A's cluster, first with B's own
			// pod name and then with A's.
			for name, node := range map[string]*corev3.Node{
				"own pod":   {Id: proxyB.podName, Cluster: proxyA.cluster},
				"other pod": {Id: proxyA.podName, Cluster: proxyA.cluster},
			} {
				t.Run(name, func(t *testing.T) {
					for _, typeURL := range []string{resourcev3.SecretType, resourcev3.ListenerType, resourcev3.ClusterType} {
						err := eventuallyXdsStatus(t, suite, func(ctx context.Context) error {
							_, err := streamXdsResponse(ctx, conn, proxyB.token, node, typeURL)
							return err
						})
						require.Equal(t, codes.PermissionDenied, status.Code(err), "stream %s: %v", typeURL, err)
					}

					err := eventuallyXdsStatus(t, suite, func(ctx context.Context) error {
						_, err := secretv3.NewSecretDiscoveryServiceClient(conn).FetchSecrets(
							withXdsToken(ctx, proxyB.token),
							&discoveryv3.DiscoveryRequest{Node: node, TypeUrl: resourcev3.SecretType})
						return err
					})
					require.Equal(t, codes.PermissionDenied, status.Code(err), "fetch secrets: %v", err)
				})
			}
		})
	},
}

// xdsProxyIdentity is what a Gateway's proxy pod presents to the xDS server.
type xdsProxyIdentity struct {
	podName string
	cluster string
	token   string
	caPEM   []byte
}

func (p *xdsProxyIdentity) node() *corev3.Node {
	return &corev3.Node{Id: p.podName, Cluster: p.cluster}
}

// renderedProxyIdentity derives the proxy identity from the running pod of the Gateway
// rather than from test constants: the node cluster from the Envoy arguments, and a
// pod-bound token for the pod's service account with the audience of its projected
// token volume.
func renderedProxyIdentity(t *testing.T, suite *suite.ConformanceTestSuite, cli kube.CLIClient, gw types.NamespacedName) *xdsProxyIdentity {
	t.Helper()
	ctx := t.Context()

	var pod *corev1.Pod
	require.NoError(t, wait.PollUntilContextTimeout(ctx, time.Second, suite.TimeoutConfig.MaxTimeToConsistency, true,
		func(context.Context) (bool, error) {
			pods, err := cli.PodsForSelector(gw.Namespace,
				"app.kubernetes.io/name=envoy",
				"gateway.envoyproxy.io/owning-gateway-name="+gw.Name,
				"gateway.envoyproxy.io/owning-gateway-namespace="+gw.Namespace,
			)
			if err != nil {
				tlog.Logf(t, "failed to list the proxy pods of %s: %v", gw, err)
				return false, nil
			}
			for i := range pods.Items {
				if pods.Items[i].Status.Phase == corev1.PodRunning && pods.Items[i].DeletionTimestamp == nil {
					pod = &pods.Items[i]
					return true, nil
				}
			}
			return false, nil
		}), "no running proxy pod for %s", gw)

	identity := &xdsProxyIdentity{podName: pod.Name}

	idx := slices.IndexFunc(pod.Spec.Containers, func(c corev1.Container) bool { return c.Name == "envoy" })
	require.GreaterOrEqual(t, idx, 0, "proxy pod %s has no envoy container", pod.Name)
	args := pod.Spec.Containers[idx].Args
	if i := slices.Index(args, "--service-cluster"); i >= 0 && i+1 < len(args) {
		identity.cluster = args[i+1]
	}
	require.NotEmpty(t, identity.cluster, "proxy pod %s has no --service-cluster argument", pod.Name)

	var audience, caConfigMap string
	for i := range pod.Spec.Volumes {
		v := &pod.Spec.Volumes[i]
		switch {
		case v.Projected != nil:
			for _, src := range v.Projected.Sources {
				if src.ServiceAccountToken != nil {
					audience = src.ServiceAccountToken.Audience
				}
			}
		case v.Name == "certs" && v.ConfigMap != nil:
			caConfigMap = v.ConfigMap.Name
		}
	}
	require.NotEmpty(t, audience, "proxy pod %s has no projected service account token", pod.Name)
	require.NotEmpty(t, caConfigMap, "proxy pod %s has no xDS CA volume", pod.Name)

	cm, err := cli.Kube().CoreV1().ConfigMaps(gw.Namespace).Get(ctx, caConfigMap, metav1.GetOptions{})
	require.NoError(t, err)
	identity.caPEM = []byte(cm.Data["ca.crt"])
	require.NotEmpty(t, identity.caPEM, "ConfigMap %s/%s has no ca.crt", gw.Namespace, caConfigMap)

	tr, err := cli.Kube().CoreV1().ServiceAccounts(gw.Namespace).CreateToken(ctx, pod.Spec.ServiceAccountName, &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{
			Audiences:         []string{audience},
			ExpirationSeconds: new(int64(600)),
			BoundObjectRef: &authenticationv1.BoundObjectReference{
				Kind:       "Pod",
				APIVersion: "v1",
				Name:       pod.Name,
				UID:        pod.UID,
			},
		},
	}, metav1.CreateOptions{})
	require.NoError(t, err)
	identity.token = tr.Status.Token

	tlog.Logf(t, "proxy of %s: pod=%s cluster=%s serviceAccount=%s", gw, pod.Name, identity.cluster, pod.Spec.ServiceAccountName)
	return identity
}

// dialXdsServer connects to the xDS server of the Envoy Gateway controller through a
// port-forward, verifying its certificate against the CA distributed to the proxies.
func dialXdsServer(t *testing.T, cli kube.CLIClient, caPEM []byte) *grpc.ClientConn {
	t.Helper()

	pods, err := cli.PodsForSelector("envoy-gateway-system", "control-plane=envoy-gateway")
	require.NoError(t, err)
	require.NotEmpty(t, pods.Items, "no Envoy Gateway controller pod")

	fwd, err := kube.NewLocalPortForwarder(cli, types.NamespacedName{
		Namespace: pods.Items[0].Namespace,
		Name:      pods.Items[0].Name,
	}, 0, 18000)
	require.NoError(t, err)
	require.NoError(t, fwd.Start())
	t.Cleanup(fwd.Stop)

	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(caPEM), "invalid xDS CA")
	conn, err := grpc.NewClient("passthrough:///"+fwd.Address(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    roots,
		ServerName: "envoy-gateway.envoy-gateway-system.svc",
	})))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func withXdsToken(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

// streamXdsResponse opens an ADS stream, requests typeURL as node and returns the first response.
func streamXdsResponse(ctx context.Context, conn *grpc.ClientConn, token string, node *corev3.Node, typeURL string) (*discoveryv3.DiscoveryResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	stream, err := discoveryv3.NewAggregatedDiscoveryServiceClient(conn).StreamAggregatedResources(withXdsToken(ctx, token))
	if err != nil {
		return nil, err
	}
	// Send returns io.EOF when the server has already ended the stream, e.g. by
	// rejecting it; the stream's status is then only available from Recv.
	if err := stream.Send(&discoveryv3.DiscoveryRequest{Node: node, TypeUrl: typeURL}); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return stream.Recv()
}

func eventuallyXdsResponse(t *testing.T, suite *suite.ConformanceTestSuite, conn *grpc.ClientConn, proxy *xdsProxyIdentity, typeURL string) *discoveryv3.DiscoveryResponse {
	t.Helper()
	node := proxy.node()
	var resp *discoveryv3.DiscoveryResponse
	err := wait.PollUntilContextTimeout(t.Context(), time.Second, suite.TimeoutConfig.MaxTimeToConsistency, true,
		func(ctx context.Context) (bool, error) {
			var err error
			resp, err = streamXdsResponse(ctx, conn, proxy.token, node, typeURL)
			if err != nil {
				tlog.Logf(t, "%s request for %s failed: %v", typeURL, node.Cluster, err)
				return false, nil
			}
			return true, nil
		})
	require.NoError(t, err, "proxy %s never received %s", node.Cluster, typeURL)
	return resp
}

// eventuallyXdsStatus retries call while the xDS server is unreachable, so a transient
// connection failure is not mistaken for a decision, and returns the final error. A
// request that is accepted but never answered ends with DeadlineExceeded.
func eventuallyXdsStatus(t *testing.T, suite *suite.ConformanceTestSuite, call func(context.Context) error) error {
	t.Helper()
	var last error
	err := wait.PollUntilContextTimeout(t.Context(), time.Second, suite.TimeoutConfig.MaxTimeToConsistency, true,
		func(ctx context.Context) (bool, error) {
			last = call(ctx)
			switch status.Code(last) {
			case codes.Unavailable:
				tlog.Logf(t, "xDS server not reachable yet: %v", last)
				return false, nil
			default:
				return true, nil
			}
		})
	require.NoError(t, err, "xDS server never answered: %v", last)
	return last
}
