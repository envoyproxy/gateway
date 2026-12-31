//go:build integration

// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	certificatesv1b1 "k8s.io/api/certificates/v1beta1"
	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1a2 "sigs.k8s.io/gateway-api/apis/v1alpha2"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/message"
	"github.com/envoyproxy/gateway/internal/provider/kubernetes/test"
	"github.com/envoyproxy/gateway/internal/utils"
)

const (
	defaultWait = time.Second * 60
	defaultTick = time.Millisecond * 20
)

func TestMain(m *testing.M) {
	// related to https://github.com/kubernetes-sigs/controller-runtime/pull/2902
	// this is a workaround to skip the name validation for the test
	skipNameValidation = func() *bool {
		return new(true)
	}
	healthProbeBindAddress = "" // Disable health probe listener to avoid "address already in use" error.
	os.Exit(m.Run())
}

func newProviderWithMetricsServerDisabled(t *testing.T, restCfg *rest.Config, svrCfg *config.Server) (*message.ProviderResources, *Provider, error) {
	resources := new(message.ProviderResources)
	errNotifier := message.RunnerErrorNotifier{RunnerName: t.Name(), RunnerErrors: &message.RunnerErrors{}}
	p, err := newProvider(t.Context(), restCfg, svrCfg, &metricsserver.Options{BindAddress: "0"}, resources, errNotifier)
	return resources, p, err
}

func TestProvider(t *testing.T) {
	// Setup the test environment.
	testEnv, cliCfg, err := startEnv()
	require.NoError(t, err)

	// Setup and start the kube provider.
	svr, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)

	// Disable webhook server for provider test to avoid non-existent cert errors
	svr.EnvoyGateway.Provider.Kubernetes.TopologyInjector = &egv1a1.EnvoyGatewayTopologyInjector{Disable: new(true)}
	// The Backend watch is only set up when the Backend API is enabled.
	svr.EnvoyGateway.ExtensionAPIs = &egv1a1.ExtensionAPISettings{EnableBackend: true}
	require.NoError(t, err)
	resources, provider, err := newProviderWithMetricsServerDisabled(t, cliCfg, svr)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		require.NoError(t, provider.Start(ctx))
	}()

	testNs := config.DefaultNamespace
	cli := provider.manager.GetClient()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNs}}
	require.NoError(t, cli.Create(ctx, ns))

	// Stop the kube provider.
	t.Cleanup(func() {
		cancel()
		_ = testEnv.Stop()
	})

	testcases := map[string]func(context.Context, *testing.T, *Provider, *message.ProviderResources){
		"gatewayclass controller name":         testGatewayClassController,
		"gatewayclass accepted status":         testGatewayClassAcceptedStatus,
		"gatewayclass with parameters ref":     testGatewayClassWithParamRef,
		"gateway scheduled status":             testGatewayScheduledStatus,
		"gateway class switch":                 testGatewayClassSwitch,
		"httproute":                            testHTTPRoute,
		"tlsroute":                             testTLSRoute,
		"stale service cleanup route deletion": testServiceCleanupForMultipleRoutes,
		"clustertrustbundle v1":                testClusterTrustBundleV1,
		"backend metadata change":              testBackendMetadataChange,
		"listenerset metadata change":          testListenerSetMetadataChange,
		"unrelated policy change keeps tree":   testUnrelatedPolicyDoesNotChangeTree,
	}
	for name, tc := range testcases {
		t.Run(name, func(t *testing.T) {
			tc(ctx, t, provider, resources)
		})
	}
}

func startEnv() (*envtest.Environment, *rest.Config, error) {
	log.SetLogger(zap.New(zap.WriteTo(os.Stderr), zap.UseDevMode(true)))
	gwAPIs := filepath.Join("..", "..", "..", "charts", "gateway-helm", "charts", "crds", "crds", "gatewayapi-crds.yaml")
	egAPIs := filepath.Join("..", "..", "..", "charts", "gateway-helm", "charts", "crds", "crds", "generated")
	mcsAPIs := filepath.Join(".", "testdata", "crds", "multicluster-svc.yaml")

	env := &envtest.Environment{
		CRDDirectoryPaths: []string{gwAPIs, egAPIs, mcsAPIs},
	}
	cfg, err := env.Start()
	if err != nil {
		return env, nil, err
	}
	return env, cfg, nil
}

func testGatewayClassController(ctx context.Context, t *testing.T, provider *Provider, _ *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("test-gc-controllername", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))

	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	require.Eventually(t, func() bool {
		return cli.Get(ctx, types.NamespacedName{Name: gc.Name}, gc) == nil
	}, defaultWait, defaultTick)
	require.Equal(t, int64(1), gc.Generation)
}

func testGatewayClassAcceptedStatus(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("test-gc-accepted-status", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))

	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	requireGatewayClassAccepted(t, cli, gc)

	require.Eventually(t, func() bool {
		return resources.GatewayAPIResources.Len() != 0
	}, defaultWait, defaultTick)

	// Even though no gateways exist, the controller loads the empty resource map
	// to support gateway deletions.
	require.Eventually(t, func() bool {
		_, ok := getGatewayClassFromResources(resources, gc.Name)
		return ok
	}, defaultWait, defaultTick)
}

func testGatewayClassWithParamRef(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	// Note: The namespace for the EnvoyProxy must match EG's configured namespace.
	testNs := config.DefaultNamespace

	epName := "test-envoy-proxy"
	ep := test.GetEnvoyProxy(types.NamespacedName{Namespace: testNs, Name: epName}, false)
	require.NoError(t, cli.Create(ctx, ep))

	defer func() {
		require.NoError(t, cli.Delete(ctx, ep))
	}()

	gc := test.GetGatewayClass("gc-with-param-ref", egv1a1.GatewayControllerName, nil)
	gc.Spec.ParametersRef = &gwapiv1.ParametersReference{
		Group:     gwapiv1.Group(egv1a1.GroupVersion.Group),
		Kind:      egv1a1.KindEnvoyProxy,
		Name:      epName,
		Namespace: gatewayapi.NamespacePtr(testNs),
	}
	require.NoError(t, cli.Create(ctx, gc))

	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	requireGatewayClassAccepted(t, cli, gc)

	require.Eventually(t, func() bool {
		return resources.GatewayAPIResources.Len() != 0
	}, defaultWait, defaultTick)

	require.Eventually(t, func() bool {
		res, ok := getGatewayClassFromResources(resources, gc.Name)
		if !ok {
			return false
		}

		if res.EnvoyProxyForGatewayClass != nil {
			require.Equal(t, res.EnvoyProxyForGatewayClass.Spec, ep.Spec)
			return true
		}

		return false
	}, defaultWait, defaultTick)
}

func requireGatewayClassAccepted(t *testing.T, cli client.Client, gc *gwapiv1.GatewayClass) {
	// Ensure the GatewayClass reports "Accepted".
	require.Eventually(t, func() bool {
		if err := cli.Get(t.Context(), types.NamespacedName{Name: gc.Name}, gc); err != nil {
			return false
		}

		for _, cond := range gc.Status.Conditions {
			if cond.Type == string(gwapiv1.GatewayClassConditionStatusAccepted) && cond.Status == metav1.ConditionTrue {
				return true
			}
		}

		return false
	}, defaultWait, defaultTick, " timed out waiting for GatewayClass %s to report Accepted=True condition", gc.Name)
}

func testGatewayScheduledStatus(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("gc-scheduled-status-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))

	requireGatewayClassAccepted(t, cli, gc)

	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	// Create the namespace for the Gateway under test.
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "test-gw-of-class"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "scheduled-status-test",
			Namespace: ns.Name,
		},
		Spec: gwapiv1.GatewaySpec{
			GatewayClassName: gwapiv1.ObjectName(gc.Name),
			Listeners: []gwapiv1.Listener{
				{
					Name:     "test",
					Port:     int32(8080),
					Protocol: gwapiv1.HTTPProtocolType,
				},
			},
		},
	}
	require.NoError(t, cli.Create(ctx, gw))

	// The provider updates the Gateway status from the Service event below only if
	// the Gateway is already in its cache, and nothing in this test triggers it again.
	require.Eventually(t, func() bool {
		return cli.Get(ctx, utils.NamespacedName(gw), &gwapiv1.Gateway{}) == nil
	}, defaultWait, defaultTick)

	labels := map[string]string{
		gatewayapi.OwningGatewayNameLabel:      gw.Name,
		gatewayapi.OwningGatewayNamespaceLabel: gw.Namespace,
	}

	deploy := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: gw.Namespace,
			Name:      gw.Name + "-deployment",
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "dummy",
						Image: "dummy",
						Ports: []corev1.ContainerPort{{
							ContainerPort: 8080,
						}},
					}},
				},
			},
		},
		Status: appsv1.DeploymentStatus{
			AvailableReplicas: 1,
		},
	}

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: gw.Namespace,
			Name:      gw.Name + "-svc",
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Ports: []corev1.ServicePort{{
				Port: 80,
			}},
		},
		Status: corev1.ServiceStatus{
			LoadBalancer: corev1.LoadBalancerStatus{
				Ingress: []corev1.LoadBalancerIngress{{IP: "1.1.1.1"}},
			},
		},
	}

	require.NoError(t, cli.Create(ctx, deploy))
	require.NoError(t, cli.Create(ctx, svc))

	// Ensure the Gateway reports "Accepted".
	require.Eventually(t, func() bool {
		if err := cli.Get(ctx, utils.NamespacedName(gw), gw); err != nil {
			return false
		}

		for _, cond := range gw.Status.Conditions {
			if cond.Type == string(gwapiv1.GatewayConditionAccepted) && cond.Status == metav1.ConditionTrue {
				return true
			}
		}

		t.Logf("Accepted=True condition not found in Gateway %s/%s conditions: %+v", gw.Namespace, gw.Name, gw.Status.Conditions)
		return false
	}, defaultWait, defaultTick, " timed out waiting for Gateway %s to report Accepted=True condition", utils.NamespacedName(gw))

	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	require.Eventually(t, func() bool {
		return resources.GatewayAPIResources.Len() != 0
	}, defaultWait, defaultTick)

	// Ensure the number of Gateways in the Gateway resource table is as expected.
	require.Eventually(t, func() bool {
		res, ok := getGatewayClassFromResources(resources, gc.Name)
		if !ok {
			return false
		}
		return res != nil && len(res.Gateways) == 1
	}, defaultWait, defaultTick)

	// Ensure the GatewayClass has been finalized.
	require.Eventually(t, func() bool {
		err := cli.Get(ctx, types.NamespacedName{Name: gc.Name}, gc)
		return err == nil && slices.Contains(gc.Finalizers, gatewayClassFinalizer)
	}, defaultWait, defaultTick)

	// Ensure the test Gateway in the Gateway resources is as expected.
	key := utils.NamespacedName(gw)
	require.Eventually(t, func() bool {
		return cli.Get(ctx, key, gw) == nil
	}, defaultWait, defaultTick)

	res := resources.GetResourcesByGatewayClass(gc.Name)
	require.NotNil(t, res)
	// Only check if the spec is equal
	// The watchable map will not store a resource
	// with an updated status if the spec has not changed
	// to eliminate this endless loop:
	// reconcile->store->translate->update-status->reconcile
	require.Equal(t, gw.Spec, res.Gateways[0].Spec)
}

// testGatewayClassSwitch verifies that moving a Gateway to a GatewayClass of another controller
// triggers a reconcile, so the Gateway is dropped from its former GatewayClass, which can then
// release its finalizer.
func testGatewayClassSwitch(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("gateway-class-switch-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	foreignGC := test.GetGatewayClass("gateway-class-switch-foreign", "example.com/other-controller", nil)
	require.NoError(t, cli.Create(ctx, foreignGC))
	defer func() {
		require.NoError(t, cli.Delete(ctx, foreignGC))
	}()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "gateway-class-switch-test"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := test.GetGateway(types.NamespacedName{Namespace: ns.Name, Name: "gateway-class-switch-test"}, gc.Name, 8080)
	require.NoError(t, cli.Create(ctx, gw))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	requireResourceReady(t, resources, gc.Name, func(res *resource.Resources) bool {
		return len(res.Gateways) == 1
	})
	hasFinalizer := func() bool {
		return cli.Get(ctx, types.NamespacedName{Name: gc.Name}, gc) == nil &&
			slices.Contains(gc.Finalizers, gatewayClassFinalizer)
	}
	require.Eventually(t, hasFinalizer, defaultWait, defaultTick, "GatewayClass was not finalized")

	patch := client.MergeFrom(gw.DeepCopy())
	gw.Spec.GatewayClassName = gwapiv1.ObjectName(foreignGC.Name)
	require.NoError(t, cli.Patch(ctx, gw, patch))

	requireResourceReady(t, resources, gc.Name, func(res *resource.Resources) bool {
		return len(res.Gateways) == 0
	})
	require.Eventually(t, func() bool { return !hasFinalizer() },
		defaultWait, defaultTick, "GatewayClass kept its finalizer after its last Gateway moved away")
}

func testHTTPRoute(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("httproute-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))

	requireGatewayClassAccepted(t, cli, gc)

	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	// Create the namespace for the Gateway under test.
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "httproute-test"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "httproute-test",
			Namespace: ns.Name,
		},
		Spec: gwapiv1.GatewaySpec{
			GatewayClassName: gwapiv1.ObjectName(gc.Name),
			Listeners: []gwapiv1.Listener{
				{
					Name:     "test",
					Port:     int32(8080),
					Protocol: gwapiv1.HTTPProtocolType,
				},
			},
		},
	}
	require.NoError(t, cli.Create(ctx, gw))

	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	svc := test.GetService(types.NamespacedName{Namespace: ns.Name, Name: "test"}, nil, map[string]int32{
		"http":  80,
		"https": 443,
	})

	require.NoError(t, cli.Create(ctx, svc))

	defer func() {
		require.NoError(t, cli.Delete(ctx, svc))
	}()

	redirectHostname := gwapiv1.PreciseHostname("redirect.hostname.local")
	redirectPort := gwapiv1.PortNumber(8443)
	redirectStatus := 301

	rewriteHostname := gwapiv1.PreciseHostname("rewrite.hostname.local")

	testCases := []struct {
		name  string
		route gwapiv1.HTTPRoute
	}{
		{
			name: "destination-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/"),
									},
								},
							},
							BackendRefs: []gwapiv1.HTTPBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "redirect-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-redirect-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/redirect/"),
									},
								},
							},
							Filters: []gwapiv1.HTTPRouteFilter{
								{
									Type: gwapiv1.HTTPRouteFilterType("RequestRedirect"),
									RequestRedirect: &gwapiv1.HTTPRequestRedirectFilter{
										Scheme:   new("https"),
										Hostname: &redirectHostname,
										Path: &gwapiv1.HTTPPathModifier{
											Type:            gwapiv1.HTTPPathModifierType("ReplaceFullPath"),
											ReplaceFullPath: new("/newpath"),
										},
										Port:       &redirectPort,
										StatusCode: &redirectStatus,
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "rewrite-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-rewrite-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/rewrite/"),
									},
								},
							},
							BackendRefs: []gwapiv1.HTTPBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Filters: []gwapiv1.HTTPRouteFilter{
								{
									Type: gwapiv1.HTTPRouteFilterType("URLRewrite"),
									URLRewrite: &gwapiv1.HTTPURLRewriteFilter{
										Hostname: &rewriteHostname,
										Path: &gwapiv1.HTTPPathModifier{
											Type:            gwapiv1.HTTPPathModifierType("ReplaceFullPath"),
											ReplaceFullPath: new("/newpath"),
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "add-request-header-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-add-request-header-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/addheader/"),
									},
								},
							},
							BackendRefs: []gwapiv1.HTTPBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Filters: []gwapiv1.HTTPRouteFilter{
								{
									Type: gwapiv1.HTTPRouteFilterType("RequestHeaderModifier"),
									RequestHeaderModifier: &gwapiv1.HTTPHeaderFilter{
										Add: []gwapiv1.HTTPHeader{
											{
												Name:  gwapiv1.HTTPHeaderName("header-1"),
												Value: "value-1",
											},
											{
												Name:  gwapiv1.HTTPHeaderName("header-2"),
												Value: "value-2",
											},
										},
										Set: []gwapiv1.HTTPHeader{
											{
												Name:  gwapiv1.HTTPHeaderName("header-3"),
												Value: "value-3",
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "remove-request-header-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-remove-request-header-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/remheader/"),
									},
								},
							},
							BackendRefs: []gwapiv1.HTTPBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Filters: []gwapiv1.HTTPRouteFilter{
								{
									Type: gwapiv1.HTTPRouteFilterType("RequestHeaderModifier"),
									RequestHeaderModifier: &gwapiv1.HTTPHeaderFilter{
										Remove: []string{
											"example-header-1",
											"test-header",
											"example",
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "add-response-header-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-add-response-header-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/addheader/"),
									},
								},
							},
							BackendRefs: []gwapiv1.HTTPBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Filters: []gwapiv1.HTTPRouteFilter{
								{
									Type: gwapiv1.HTTPRouteFilterType("ResponseHeaderModifier"),
									ResponseHeaderModifier: &gwapiv1.HTTPHeaderFilter{
										Add: []gwapiv1.HTTPHeader{
											{
												Name:  gwapiv1.HTTPHeaderName("header-1"),
												Value: "value-1",
											},
											{
												Name:  gwapiv1.HTTPHeaderName("header-2"),
												Value: "value-2",
											},
										},
										Set: []gwapiv1.HTTPHeader{
											{
												Name:  gwapiv1.HTTPHeaderName("header-3"),
												Value: "value-3",
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "remove-response-header-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-remove-response-header-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/remheader/"),
									},
								},
							},
							BackendRefs: []gwapiv1.HTTPBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Filters: []gwapiv1.HTTPRouteFilter{
								{
									Type: gwapiv1.HTTPRouteFilterType("ResponseHeaderModifier"),
									ResponseHeaderModifier: &gwapiv1.HTTPHeaderFilter{
										Remove: []string{
											"example-header-1",
											"test-header",
											"example",
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "mirror-httproute",
			route: gwapiv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "httproute-mirror-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.HTTPRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.HTTPRouteRule{
						{
							Matches: []gwapiv1.HTTPRouteMatch{
								{
									Path: &gwapiv1.HTTPPathMatch{
										Type:  new(gwapiv1.PathMatchPathPrefix),
										Value: new("/mirror/"),
									},
								},
							},
							BackendRefs: []gwapiv1.HTTPBackendRef{
								{
									BackendRef: gwapiv1.BackendRef{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Filters: []gwapiv1.HTTPRouteFilter{
								{
									Type: gwapiv1.HTTPRouteFilterType("RequestMirror"),
									RequestMirror: &gwapiv1.HTTPRequestMirrorFilter{
										BackendRef: gwapiv1.BackendObjectReference{
											Name: "test",
											Port: new(gwapiv1.PortNumber(80)),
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

	for i := range testCases {
		testCase := testCases[i]
		t.Run(testCase.name, func(t *testing.T) {
			require.NoError(t, cli.Create(ctx, &testCase.route))
			defer func() {
				require.NoError(t, cli.Delete(ctx, &testCase.route))
			}()

			require.Eventually(t, func() bool {
				return resources.GatewayAPIResources.Len() != 0
			}, defaultWait, defaultTick)

			// Ensure the test HTTPRoute in the HTTPRoute resources is as expected.
			key := utils.NamespacedName(&testCase.route)
			require.Eventually(t, func() bool {
				return cli.Get(ctx, key, &testCase.route) == nil
			}, defaultWait, defaultTick)

			require.Eventually(t, func() bool {
				res, ok := getGatewayClassFromResources(resources, gc.Name)
				if !ok {
					return false
				}

				routes := make([]string, 0, len(res.HTTPRoutes))
				for _, r := range res.HTTPRoutes {
					routes = append(routes, utils.NamespacedName(r).String())
				}

				return slices.Contains(routes, utils.NamespacedName(&testCase.route).String())
			}, defaultWait, defaultTick)

			// Ensure the HTTPRoute Namespace is in the Namespace resource map.
			require.Eventually(t, func() bool {
				res, ok := getGatewayClassFromResources(resources, gc.Name)
				if !ok {
					return false
				}
				for _, ns := range res.Namespaces {
					if ns.Name == testCase.route.Namespace {
						return true
					}
				}
				return false
			}, defaultWait, defaultTick)

			// Ensure the Service is in the resource map.
			require.Eventually(t, func() bool {
				// The redirect test case does not have a service.
				if testCase.name == "redirect-httproute" {
					return true
				}

				res, ok := getGatewayClassFromResources(resources, gc.Name)
				if !ok {
					return false
				}
				for _, s := range res.Services {
					if s.Name == svc.Name && s.Namespace == svc.Namespace {
						return true
					}
				}
				return false
			}, defaultWait, defaultTick)
		})
	}
}

func testTLSRoute(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("tlsroute-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))

	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	// Create the namespace for the Gateway under test.
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "tlsroute-test"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tlsroute-test",
			Namespace: ns.Name,
		},
		Spec: gwapiv1.GatewaySpec{
			GatewayClassName: gwapiv1.ObjectName(gc.Name),
			Listeners: []gwapiv1.Listener{
				{
					Name:     "test",
					Port:     int32(8080),
					Protocol: gwapiv1.TLSProtocolType,
					TLS: &gwapiv1.ListenerTLSConfig{
						Mode: new(gwapiv1.TLSModePassthrough),
					},
				},
			},
		},
	}
	require.NoError(t, cli.Create(ctx, gw))

	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	svc := test.GetService(types.NamespacedName{Namespace: ns.Name, Name: "test"}, nil, map[string]int32{
		"tls": 90,
	})
	require.NoError(t, cli.Create(ctx, svc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, svc))
	}()

	testCases := []struct {
		name  string
		route gwapiv1.TLSRoute
	}{
		{
			name: "tlsroute",
			route: gwapiv1.TLSRoute{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "tlsroute-test",
					Namespace: ns.Name,
				},
				Spec: gwapiv1.TLSRouteSpec{
					CommonRouteSpec: gwapiv1.CommonRouteSpec{
						ParentRefs: []gwapiv1.ParentReference{
							{
								Name: gwapiv1.ObjectName(gw.Name),
							},
						},
					},
					Hostnames: []gwapiv1a2.Hostname{"test.hostname.local"},
					Rules: []gwapiv1.TLSRouteRule{
						{
							BackendRefs: []gwapiv1a2.BackendRef{
								{
									BackendObjectReference: gwapiv1.BackendObjectReference{
										Name: "test",
										Port: new(gwapiv1.PortNumber(90)),
									},
								},
							},
						},
					},
				},
			},
		},
	}

	for i := range testCases {
		testCase := testCases[i]
		t.Run(testCase.name, func(t *testing.T) {
			require.NoError(t, cli.Create(ctx, &testCase.route))
			defer func() {
				require.NoError(t, cli.Delete(ctx, &testCase.route))
			}()

			require.Eventually(t, func() bool {
				return resources.GatewayAPIResources.Len() != 0
			}, defaultWait, defaultTick)

			// Ensure the test TLSRoute in the TLSRoute resources is as expected.
			key := utils.NamespacedName(&testCase.route)
			require.Eventually(t, func() bool {
				return cli.Get(ctx, key, &testCase.route) == nil
			}, defaultWait, defaultTick)

			require.Eventually(t, func() bool {
				res, ok := getGatewayClassFromResources(resources, gc.Name)
				if !ok {
					return false
				}

				routes := make([]string, 0, len(res.HTTPRoutes))
				for _, r := range res.TLSRoutes {
					routes = append(routes, utils.NamespacedName(r).String())
				}

				return slices.Contains(routes, utils.NamespacedName(&testCase.route).String())
			}, defaultWait, defaultTick)

			// Ensure the HTTPRoute Namespace is in the Namespace resource map.
			require.Eventually(t, func() bool {
				res, ok := getGatewayClassFromResources(resources, gc.Name)
				if !ok {
					return false
				}
				for _, ns := range res.Namespaces {
					if ns.Name == testCase.route.Namespace {
						return true
					}
				}
				return false
			}, defaultWait, defaultTick)

			// Ensure the Service is in the resource map.
			require.Eventually(t, func() bool {
				res, ok := getGatewayClassFromResources(resources, gc.Name)
				if !ok {
					return false
				}
				for _, s := range res.Services {
					if s.Name == svc.Name && s.Namespace == svc.Namespace {
						return true
					}
				}
				return false
			}, defaultWait, defaultTick)
		})
	}
}

// testServiceCleanupForMultipleRoutes creates multiple Routes pointing to the
// same backend Service, and checks whether the Service is properly removed
// from the resource map after Route deletion.
func testServiceCleanupForMultipleRoutes(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("service-cleanup-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	// Create the namespace for the Gateway under test.
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "service-cleanup-test"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "service-cleanup-test",
			Namespace: ns.Name,
		},
		Spec: gwapiv1.GatewaySpec{
			GatewayClassName: gwapiv1.ObjectName(gc.Name),
			Listeners: []gwapiv1.Listener{
				{
					Name:     "httptest",
					Port:     int32(8080),
					Protocol: gwapiv1.HTTPProtocolType,
				},
				{
					Name:     "tlstest",
					Port:     int32(8043),
					Protocol: gwapiv1.TLSProtocolType,
					TLS: &gwapiv1.ListenerTLSConfig{
						Mode: new(gwapiv1.TLSModePassthrough),
					},
				},
			},
		},
	}
	require.NoError(t, cli.Create(ctx, gw))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	svc := test.GetService(types.NamespacedName{Namespace: ns.Name, Name: "test-common-svc"}, nil, map[string]int32{
		"http": 80,
		"tls":  90,
	})
	require.NoError(t, cli.Create(ctx, svc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, svc))
	}()

	tlsRoute := gwapiv1.TLSRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "tlsroute-test",
			Namespace: ns.Name,
		},
		Spec: gwapiv1.TLSRouteSpec{
			CommonRouteSpec: gwapiv1.CommonRouteSpec{
				ParentRefs: []gwapiv1.ParentReference{{
					Name: gwapiv1.ObjectName(gw.Name),
				}},
			},
			Hostnames: []gwapiv1a2.Hostname{"test-tls.hostname.local"},
			Rules: []gwapiv1.TLSRouteRule{
				{
					BackendRefs: []gwapiv1a2.BackendRef{
						{
							BackendObjectReference: gwapiv1.BackendObjectReference{
								Name: "test-common-svc",
								Port: new(gwapiv1.PortNumber(90)),
							},
						},
					},
				},
			},
		},
	}

	httpRoute := gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "httproute-test",
			Namespace: ns.Name,
		},
		Spec: gwapiv1.HTTPRouteSpec{
			CommonRouteSpec: gwapiv1.CommonRouteSpec{
				ParentRefs: []gwapiv1.ParentReference{{
					Name: gwapiv1.ObjectName(gw.Name),
				}},
			},
			Hostnames: []gwapiv1.Hostname{"test-http.hostname.local"},
			Rules: []gwapiv1.HTTPRouteRule{{
				Matches: []gwapiv1.HTTPRouteMatch{{
					Path: &gwapiv1.HTTPPathMatch{
						Type:  new(gwapiv1.PathMatchPathPrefix),
						Value: new("/"),
					},
				}},
				BackendRefs: []gwapiv1.HTTPBackendRef{{
					BackendRef: gwapiv1.BackendRef{
						BackendObjectReference: gwapiv1.BackendObjectReference{
							Name: "test-common-svc",
							Port: new(gwapiv1.PortNumber(80)),
						},
					},
				}},
			}},
		},
	}

	// Create the TLSRoute and HTTPRoute
	require.NoError(t, cli.Create(ctx, &tlsRoute))
	require.NoError(t, cli.Create(ctx, &httpRoute))

	require.Eventually(t, func() bool {
		return resources.GatewayAPIResources.Len() != 0
	}, defaultWait, defaultTick)

	// Check that the Service is present in the resource map
	require.Eventually(t, func() bool {
		res, ok := getGatewayClassFromResources(resources, gc.Name)
		if !ok {
			return false
		}
		for _, s := range res.Services {
			if s.Namespace == svc.Namespace && s.Name == svc.Name {
				return true
			}
		}
		return false
	}, defaultWait, defaultTick)

	// Delete the TLSRoute, and check if the Service is still present
	require.NoError(t, cli.Delete(ctx, &tlsRoute))
	require.Eventually(t, func() bool {
		res, ok := getGatewayClassFromResources(resources, gc.Name)
		if !ok {
			return false
		}
		for _, s := range res.Services {
			if s.Namespace == svc.Namespace && s.Name == svc.Name {
				return true
			}
		}
		return false
	}, defaultWait, defaultTick)

	// Delete the HTTPRoute, and check if the Service is also removed
	require.NoError(t, cli.Delete(ctx, &httpRoute))
	require.Eventually(t, func() bool {
		res, ok := getGatewayClassFromResources(resources, gc.Name)
		if !ok {
			return false
		}
		for _, s := range res.Services {
			if s.Namespace == svc.Namespace && s.Name == svc.Name {
				return false
			}
		}
		return true
	}, defaultWait, defaultTick)
}

func TestNamespacedProvider(t *testing.T) {
	// Setup the test environment.
	testEnv, cliCfg, err := startEnv()
	require.NoError(t, err)

	// Setup and start the kube provider.
	svr, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	// config to watch a subset of namespaces
	svr.EnvoyGateway.Provider.Kubernetes = &egv1a1.EnvoyGatewayKubernetesProvider{
		EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
			Watch: &egv1a1.KubernetesWatchMode{
				Type:       egv1a1.KubernetesWatchModeTypeNamespaces,
				Namespaces: []string{"ns1", "ns2"},
			},
			LeaderElection: apihelpers.DefaultLeaderElection(),
			Client:         apihelpers.DefaultKubernetesClient(),
		},
		EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
			// Disable webhook server for provider test to avoid non-existent cert errors
			TopologyInjector: &egv1a1.EnvoyGatewayTopologyInjector{Disable: new(true)},
		},
	}

	resources, provider, err := newProviderWithMetricsServerDisabled(t, cliCfg, svr)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		require.NoError(t, provider.Start(ctx))
	}()
	// Stop the kube provider.
	t.Cleanup(func() {
		cancel()
		_ = testEnv.Stop()
	})

	// Make sure a cluster scoped gatewayclass can be reconciled
	testGatewayClassController(ctx, t, provider, resources)

	cli := provider.manager.GetClient()
	gcName := "gc-watch-ns"
	gc := test.GetGatewayClass(gcName, egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))

	// Create the namespaces.
	ns1 := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns1"}}
	require.NoError(t, cli.Create(ctx, ns1))
	ns2 := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns2"}}
	require.NoError(t, cli.Create(ctx, ns2))
	ns3 := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns3"}}
	require.NoError(t, cli.Create(ctx, ns3))

	// Create the gateways
	gw1 := test.GetGateway(types.NamespacedName{Name: "gw-ns1", Namespace: "ns1"}, gcName, 8080)
	require.NoError(t, cli.Create(ctx, gw1))
	gw2 := test.GetGateway(types.NamespacedName{Name: "gw-ns2", Namespace: "ns2"}, gcName, 8080)
	require.NoError(t, cli.Create(ctx, gw2))
	gw3 := test.GetGateway(types.NamespacedName{Name: "gw-ns3", Namespace: "ns3"}, gcName, 8080)
	require.NoError(t, cli.Create(ctx, gw3))

	// Wait for the cache to observe the gateways in the two watched namespaces.
	require.Eventually(t, func() bool {
		gatewayList := &gwapiv1.GatewayList{}
		return cli.List(ctx, gatewayList) == nil && len(gatewayList.Items) == 2
	}, defaultWait, defaultTick)
}

func TestNamespaceSelectorProvider(t *testing.T) {
	// Setup the test environment.
	testEnv, cliCfg, err := startEnv()
	require.NoError(t, err)

	// Setup and start the kube provider.
	svr, err := config.New(os.Stdout, os.Stderr)
	require.NoError(t, err)
	// config to watch a subset of namespaces
	svr.EnvoyGateway.Provider.Kubernetes = &egv1a1.EnvoyGatewayKubernetesProvider{
		EnvoyGatewayKubernetesConfiguration: egv1a1.EnvoyGatewayKubernetesConfiguration{
			Watch: &egv1a1.KubernetesWatchMode{
				Type:              egv1a1.KubernetesWatchModeTypeNamespaceSelector,
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"label-1": "true", "label-2": "true"}},
			},
			LeaderElection: apihelpers.DefaultLeaderElection(),
			Client:         apihelpers.DefaultKubernetesClient(),
		},
		EnvoyGatewayKubernetesInfrastructureConfiguration: egv1a1.EnvoyGatewayKubernetesInfrastructureConfiguration{
			// Disable webhook server for provider test to avoid non-existent cert errors
			TopologyInjector: &egv1a1.EnvoyGatewayTopologyInjector{Disable: new(true)},
		},
	}

	resources, provider, err := newProviderWithMetricsServerDisabled(t, cliCfg, svr)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		require.NoError(t, provider.Start(ctx))
	}()
	// Stop the kube provider.
	t.Cleanup(func() {
		cancel()
		_ = testEnv.Stop()
	})

	testNs := config.DefaultNamespace
	cli := provider.manager.GetClient()
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNs}}
	require.NoError(t, cli.Create(ctx, ns))

	watchedNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   "watched-ns",
		Labels: map[string]string{"label-1": "true", "label-2": "true"},
	}}
	require.NoError(t, cli.Create(ctx, watchedNS))
	nonWatchedNS := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "non-watched-ns"}}
	require.NoError(t, cli.Create(ctx, nonWatchedNS))

	gcName := "gc-name"
	gc := test.GetGatewayClass(gcName, egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))

	requireGatewayClassAccepted(t, cli, gc)

	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	// Create the gateways
	watchedGateway := test.GetGateway(types.NamespacedName{Name: "watched-gateway", Namespace: watchedNS.Name}, gcName, 8080)
	require.NoError(t, cli.Create(ctx, watchedGateway))
	defer func() {
		require.NoError(t, cli.Delete(ctx, watchedGateway))
	}()

	nonWatchedGateway := test.GetGateway(types.NamespacedName{Name: "non-watched-gateway", Namespace: nonWatchedNS.Name}, gcName, 8080)
	require.NoError(t, cli.Create(ctx, nonWatchedGateway))
	defer func() {
		require.NoError(t, cli.Delete(ctx, nonWatchedGateway))
	}()

	require.Eventually(t, func() bool {
		return resources.GatewayAPIResources.Len() != 0
	}, defaultWait, defaultTick)

	requireResourceReady(t, resources, gc.Name, func(r *resource.Resources) bool {
		return len(r.Gateways) == 1
	})

	_, loaded := resources.GatewayStatuses.Load(types.NamespacedName{Name: "non-watched-gateway", Namespace: nonWatchedNS.Name})
	require.False(t, loaded)

	watchedSvc := test.GetService(types.NamespacedName{Namespace: watchedNS.Name, Name: "watched-service"}, nil, map[string]int32{
		"http":  80,
		"https": 443,
	})
	require.NoError(t, cli.Create(ctx, watchedSvc))

	defer func() {
		require.NoError(t, cli.Delete(ctx, watchedSvc))
	}()

	nonWatchedSvc := test.GetService(types.NamespacedName{Namespace: nonWatchedNS.Name, Name: "non-watched-service"}, nil, map[string]int32{
		"http":  8001,
		"https": 44300,
	})
	require.NoError(t, cli.Create(ctx, nonWatchedSvc))

	defer func() {
		require.NoError(t, cli.Delete(ctx, nonWatchedSvc))
	}()

	watchedServiceBackendRef := test.GetServiceBackendRef(types.NamespacedName{Name: watchedSvc.Name}, 80)
	watchedHTTPRoute := test.GetHTTPRoute(types.NamespacedName{
		Namespace: watchedNS.Name,
		Name:      "watched-http-route",
	}, watchedGateway.Name, watchedServiceBackendRef, "")

	require.NoError(t, cli.Create(ctx, watchedHTTPRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, watchedHTTPRoute))
	}()

	nonWatchedServiceBackendRef := test.GetServiceBackendRef(types.NamespacedName{Name: nonWatchedSvc.Name}, 8001)
	nonWatchedHTTPRoute := test.GetHTTPRoute(types.NamespacedName{
		Namespace: nonWatchedNS.Name,
		Name:      "non-watched-http-route",
	}, nonWatchedGateway.Name, nonWatchedServiceBackendRef, "")
	require.NoError(t, cli.Create(ctx, nonWatchedHTTPRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, nonWatchedHTTPRoute))
	}()

	watchedGRPCRoute := test.GetGRPCRoute(
		types.NamespacedName{
			Namespace: watchedNS.Name,
			Name:      "watched-grpc-route",
		},
		watchedGateway.Name,
		types.NamespacedName{Name: watchedSvc.Name}, 80)
	require.NoError(t, cli.Create(ctx, watchedGRPCRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, watchedGRPCRoute))
	}()

	nonWatchedGRPCRoute := test.GetGRPCRoute(
		types.NamespacedName{
			Namespace: nonWatchedNS.Name,
			Name:      "non-watched-grpc-route",
		},
		nonWatchedGateway.Name,
		types.NamespacedName{Name: nonWatchedNS.Name}, 8001)
	require.NoError(t, cli.Create(ctx, nonWatchedGRPCRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, nonWatchedGRPCRoute))
	}()

	watchedTCPRoute := test.GetTCPRoute(
		types.NamespacedName{
			Namespace: watchedNS.Name,
			Name:      "watched-tcp-route",
		},
		watchedGateway.Name,
		types.NamespacedName{Name: watchedSvc.Name}, 80)
	require.NoError(t, cli.Create(ctx, watchedTCPRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, watchedTCPRoute))
	}()

	nonWatchedTCPRoute := test.GetTCPRoute(
		types.NamespacedName{
			Namespace: nonWatchedNS.Name,
			Name:      "non-watched-tcp-route",
		},
		nonWatchedGateway.Name,
		types.NamespacedName{Name: nonWatchedNS.Name}, 80)
	require.NoError(t, cli.Create(ctx, nonWatchedTCPRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, nonWatchedTCPRoute))
	}()

	watchedTLSRoute := test.GetTLSRoute(
		types.NamespacedName{
			Namespace: watchedNS.Name,
			Name:      "watched-tls-route",
		},
		watchedGateway.Name,
		types.NamespacedName{Name: watchedSvc.Name}, 443)
	require.NoError(t, cli.Create(ctx, watchedTLSRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, watchedTLSRoute))
	}()

	nonWatchedTLSRoute := test.GetTLSRoute(
		types.NamespacedName{
			Namespace: nonWatchedNS.Name,
			Name:      "non-watched-tls-route",
		},
		nonWatchedGateway.Name,
		types.NamespacedName{Name: nonWatchedNS.Name}, 443)
	require.NoError(t, cli.Create(ctx, nonWatchedTLSRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, nonWatchedTLSRoute))
	}()

	watchedUDPRoute := test.GetUDPRoute(
		types.NamespacedName{
			Namespace: watchedNS.Name,
			Name:      "watched-udp-route",
		},
		watchedGateway.Name,
		types.NamespacedName{Name: watchedSvc.Name}, 80)
	require.NoError(t, cli.Create(ctx, watchedUDPRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, watchedUDPRoute))
	}()

	nonWatchedUDPRoute := test.GetUDPRoute(
		types.NamespacedName{
			Namespace: nonWatchedNS.Name,
			Name:      "non-watched-udp-route",
		},
		nonWatchedGateway.Name,
		types.NamespacedName{Name: nonWatchedNS.Name}, 80)
	require.NoError(t, cli.Create(ctx, nonWatchedUDPRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, nonWatchedUDPRoute))
	}()

	requireResourceReady(t, resources, gc.Name, func(r *resource.Resources) bool {
		return len(r.Services) == 1
	})

	requireResourceReady(t, resources, gc.Name, func(r *resource.Resources) bool {
		return len(r.HTTPRoutes) == 1
	})
	requireResourceReady(t, resources, gc.Name, func(r *resource.Resources) bool {
		return len(r.TCPRoutes) == 1
	})

	requireResourceReady(t, resources, gc.Name, func(r *resource.Resources) bool {
		return len(r.TLSRoutes) == 1
	})

	requireResourceReady(t, resources, gc.Name, func(r *resource.Resources) bool {
		return len(r.UDPRoutes) == 1
	})

	requireResourceReady(t, resources, gc.Name, func(r *resource.Resources) bool {
		return len(r.GRPCRoutes) == 1
	})
}

func getGatewayClassFromResources(resources *message.ProviderResources, gatewayClassName string) (*resource.Resources, bool) {
	res := resources.GetResourcesByGatewayClass(gatewayClassName)
	if res == nil {
		return nil, false
	}

	return res, true
}

func requireResourceReady(t *testing.T, resources *message.ProviderResources, gatewayClassName string, cmpFunc func(r *resource.Resources) bool) {
	require.Eventually(t, func() bool {
		res, ok := getGatewayClassFromResources(resources, gatewayClassName)
		if !ok {
			return false
		}
		return cmpFunc(res)
	}, defaultWait, defaultTick)
}

// testBackendMetadataChange verifies that label and annotation changes on the objects a route can
// reference as a backend trigger a reconcile, even though they don't bump metadata.generation.
func testBackendMetadataChange(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("backend-metadata-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "backend-metadata-test"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := test.GetGateway(types.NamespacedName{Namespace: ns.Name, Name: "backend-metadata-test"}, gc.Name, 8080)
	require.NoError(t, cli.Create(ctx, gw))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	svcName := types.NamespacedName{Namespace: ns.Name, Name: "service"}
	svcImportName := types.NamespacedName{Namespace: ns.Name, Name: "service-import"}
	backendName := types.NamespacedName{Namespace: ns.Name, Name: "backend"}

	testcases := []struct {
		name       string
		obj        client.Object
		backendRef gwapiv1.BackendObjectReference
		// published returns the object from the resources the provider published, or nil.
		published func(*resource.Resources) client.Object
	}{
		{
			name:       "Service",
			obj:        test.GetService(svcName, nil, map[string]int32{"http": 8080}),
			backendRef: test.GetServiceBackendRef(svcName, 8080),
			published: func(res *resource.Resources) client.Object {
				return findObject(res.Services, svcName)
			},
		},
		{
			name: "ServiceImport",
			obj: &mcsapiv1a1.ServiceImport{
				ObjectMeta: metav1.ObjectMeta{Namespace: svcImportName.Namespace, Name: svcImportName.Name},
				Spec: mcsapiv1a1.ServiceImportSpec{
					Type:  mcsapiv1a1.ClusterSetIP,
					IPs:   []string{"1.1.1.1"},
					Ports: []mcsapiv1a1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}},
				},
			},
			backendRef: test.GetServiceImportBackendRef(svcImportName, 8080),
			published: func(res *resource.Resources) client.Object {
				return findObject(res.ServiceImports, svcImportName)
			},
		},
		{
			name: "Backend",
			obj: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{Namespace: backendName.Namespace, Name: backendName.Name},
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{{
						IP: &egv1a1.IPEndpoint{Address: "1.1.1.1", Port: 8080},
					}},
				},
			},
			backendRef: gwapiv1.BackendObjectReference{
				Group: new(gwapiv1.Group(egv1a1.GroupName)),
				Kind:  new(gwapiv1.Kind(egv1a1.KindBackend)),
				Name:  gwapiv1.ObjectName(backendName.Name),
				Port:  new(gwapiv1.PortNumber(8080)),
			},
			published: func(res *resource.Resources) client.Object {
				return findObject(res.Backends, backendName)
			},
		},
	}
	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			route := test.GetHTTPRoute(utils.NamespacedName(tc.obj), gw.Name, tc.backendRef, "")
			require.NoError(t, cli.Create(ctx, route))
			defer func() {
				require.NoError(t, cli.Delete(ctx, route))
			}()
			require.Eventually(t, func() bool {
				return cli.Get(ctx, utils.NamespacedName(route), &gwapiv1.HTTPRoute{}) == nil
			}, defaultWait, defaultTick)

			// Create the backend last, so that no other pending event can pick up the changes below.
			require.NoError(t, cli.Create(ctx, tc.obj))
			defer func() {
				require.NoError(t, cli.Delete(ctx, tc.obj))
			}()
			requireResourceReady(t, resources, gc.Name, func(res *resource.Resources) bool {
				return tc.published(res) != nil
			})
			generation := tc.obj.GetGeneration()

			steps := []struct {
				name        string
				labels      map[string]string
				annotations map[string]string
			}{
				{name: "add label", labels: map[string]string{"merge": "true"}},
				{name: "remove label"},
				{name: "add annotation", annotations: map[string]string{"gateway.envoyproxy.io/test": "true"}},
				{name: "remove annotation"},
			}
			for _, step := range steps {
				patch := client.MergeFrom(tc.obj.DeepCopyObject().(client.Object))
				tc.obj.SetLabels(step.labels)
				tc.obj.SetAnnotations(step.annotations)
				require.NoError(t, cli.Patch(ctx, tc.obj, patch), step.name)
				require.Equal(t, generation, tc.obj.GetGeneration(), step.name)

				require.Eventually(t, func() bool {
					res, ok := getGatewayClassFromResources(resources, gc.Name)
					if !ok {
						return false
					}
					got := tc.published(res)
					return got != nil &&
						maps.Equal(got.GetLabels(), step.labels) &&
						maps.Equal(got.GetAnnotations(), step.annotations)
				}, defaultWait, defaultTick, "%s was not reconciled", step.name)
			}
		})
	}
}

func testListenerSetMetadataChange(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("listenerset-metadata-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "listenerset-metadata-test"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := test.GetGateway(types.NamespacedName{Namespace: ns.Name, Name: "listenerset-metadata-test"}, gc.Name, 8080)
	gw.Spec.AllowedListeners = &gwapiv1.AllowedListeners{
		Namespaces: &gwapiv1.ListenerNamespaces{From: new(gwapiv1.NamespacesFromSame)},
	}
	require.NoError(t, cli.Create(ctx, gw))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	lsName := types.NamespacedName{Namespace: ns.Name, Name: "listenerset"}
	ls := test.GetListenerSet(lsName, utils.NamespacedName(gw), 8081)
	require.NoError(t, cli.Create(ctx, ls))
	defer func() {
		require.NoError(t, cli.Delete(ctx, ls))
	}()
	requireResourceReady(t, resources, gc.Name, func(res *resource.Resources) bool {
		return findObject(res.ListenerSets, lsName) != nil
	})
	generation := ls.GetGeneration()

	steps := []struct {
		name        string
		labels      map[string]string
		annotations map[string]string
	}{
		{name: "add label", labels: map[string]string{"authz": "restricted"}},
		{name: "remove label"},
		{name: "add annotation", annotations: map[string]string{"gateway.envoyproxy.io/test": "true"}},
		{name: "remove annotation"},
	}
	for _, step := range steps {
		patch := client.MergeFrom(ls.DeepCopy())
		ls.SetLabels(step.labels)
		ls.SetAnnotations(step.annotations)
		require.NoError(t, cli.Patch(ctx, ls, patch), step.name)
		require.Equal(t, generation, ls.GetGeneration(), step.name)

		require.Eventually(t, func() bool {
			res, ok := getGatewayClassFromResources(resources, gc.Name)
			if !ok {
				return false
			}
			got := findObject(res.ListenerSets, lsName)
			return got != nil &&
				maps.Equal(got.GetLabels(), step.labels) &&
				maps.Equal(got.GetAnnotations(), step.annotations)
		}, defaultWait, defaultTick, "%s was not reconciled", step.name)
	}
}

// testUnrelatedPolicyDoesNotChangeTree verifies that changing a policy that targets a
// resource owned by another controller does not update the published resource tree for the
// GatewayClass managed by this provider, so the translation runner is not triggered.
func testUnrelatedPolicyDoesNotChangeTree(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	gc := test.GetGatewayClass("unrelated-policy-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	foreignGC := test.GetGatewayClass("unrelated-policy-test-foreign", "example.com/other-controller", nil)
	require.NoError(t, cli.Create(ctx, foreignGC))
	defer func() {
		require.NoError(t, cli.Delete(ctx, foreignGC))
	}()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "unrelated-policy-test"}}
	require.NoError(t, cli.Create(ctx, ns))
	defer func() {
		require.NoError(t, cli.Delete(ctx, ns))
	}()

	gw := test.GetGateway(types.NamespacedName{Namespace: ns.Name, Name: "gateway"}, gc.Name, 8080)
	require.NoError(t, cli.Create(ctx, gw))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	foreignGW := test.GetGateway(types.NamespacedName{Namespace: ns.Name, Name: "foreign-gateway"}, foreignGC.Name, 8080)
	require.NoError(t, cli.Create(ctx, foreignGW))
	defer func() {
		require.NoError(t, cli.Delete(ctx, foreignGW))
	}()

	svc := test.GetService(types.NamespacedName{Namespace: ns.Name, Name: "service"}, nil, map[string]int32{"http": 80})
	require.NoError(t, cli.Create(ctx, svc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, svc))
	}()

	backendRef := test.GetServiceBackendRef(utils.NamespacedName(svc), 80)
	route := test.GetHTTPRoute(types.NamespacedName{Namespace: ns.Name, Name: "route"}, gw.Name, backendRef, "")
	require.NoError(t, cli.Create(ctx, route))
	defer func() {
		require.NoError(t, cli.Delete(ctx, route))
	}()

	foreignRoute := test.GetHTTPRoute(types.NamespacedName{Namespace: ns.Name, Name: "foreign-route"}, foreignGW.Name, backendRef, "")
	require.NoError(t, cli.Create(ctx, foreignRoute))
	defer func() {
		require.NoError(t, cli.Delete(ctx, foreignRoute))
	}()

	requireResourceReady(t, resources, gc.Name, func(res *resource.Resources) bool {
		return len(res.Gateways) == 1 && len(res.HTTPRoutes) == 1 && len(res.BackendTrafficPolicies) == 0
	})

	unrelated := &egv1a1.BackendTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "for-foreign-route"},
		Spec: egv1a1.BackendTrafficPolicySpec{
			PolicyTargetReferences: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
					LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
						Group: gwapiv1.GroupName,
						Kind:  gwapiv1.Kind(resource.KindHTTPRoute),
						Name:  gwapiv1.ObjectName(foreignRoute.Name),
					},
				}},
			},
		},
	}
	require.NoError(t, cli.Create(ctx, unrelated))
	defer func() {
		require.NoError(t, cli.Delete(ctx, unrelated))
	}()

	// Wait until the provider cache has observed the policy before subscribing, so the
	// subscription tracks only the update below.
	require.Eventually(t, func() bool {
		err := cli.Get(ctx, types.NamespacedName{Namespace: ns.Name, Name: unrelated.Name}, &egv1a1.BackendTrafficPolicy{})
		return err == nil
	}, defaultWait, defaultTick)

	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	snapshots := resources.GatewayAPIResources.Subscribe(subCtx)
	select {
	case snap, ok := <-snapshots:
		require.True(t, ok)
		require.NotEmpty(t, snap.State)
	case <-time.After(defaultWait):
		t.Fatal("timed out waiting for initial resource snapshot")
	}

	require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &egv1a1.BackendTrafficPolicy{}
		if err := cli.Get(ctx, types.NamespacedName{Namespace: ns.Name, Name: unrelated.Name}, latest); err != nil {
			return err
		}
		latest.Spec.UseClientProtocol = new(true)
		return cli.Update(ctx, latest)
	}))
	require.Eventually(t, func() bool {
		latest := &egv1a1.BackendTrafficPolicy{}
		if err := cli.Get(ctx, types.NamespacedName{Namespace: ns.Name, Name: unrelated.Name}, latest); err != nil {
			return false
		}
		return latest.Generation > 1
	}, defaultWait, defaultTick)

	// The update must not change the published resource tree.
	select {
	case snap, ok := <-snapshots:
		if ok {
			t.Fatalf("unexpected GatewayAPIResources update after unrelated policy change: %+v", snap.Updates)
		}
	case <-time.After(2 * time.Second):
	}

	// A policy that does target this GatewayClass must still be published, showing the
	// subscription is live and the filter only drops unrelated policies.
	related := &egv1a1.BackendTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "for-managed-route"},
		Spec: egv1a1.BackendTrafficPolicySpec{
			PolicyTargetReferences: egv1a1.PolicyTargetReferences{
				TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
					LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
						Group: gwapiv1.GroupName,
						Kind:  gwapiv1.Kind(resource.KindHTTPRoute),
						Name:  gwapiv1.ObjectName(route.Name),
					},
				}},
			},
		},
	}
	require.NoError(t, cli.Create(ctx, related))
	defer func() {
		require.NoError(t, cli.Delete(ctx, related))
	}()

	var published *resource.Resources
	select {
	case snap, ok := <-snapshots:
		require.True(t, ok)
		for _, controllerResources := range snap.State {
			if controllerResources == nil || controllerResources.Resources == nil {
				continue
			}
			for _, res := range *controllerResources.Resources {
				if res.GatewayClass != nil && res.GatewayClass.Name == gc.Name {
					published = res
				}
			}
		}
	case <-time.After(defaultWait):
		t.Fatal("timed out waiting for related policy update in the resource tree")
	}
	require.NotNil(t, published)
	require.Len(t, published.BackendTrafficPolicies, 1)
	require.Equal(t, related.Name, published.BackendTrafficPolicies[0].Name)
}

// findObject returns the object with the given name, or nil if there is none.
func findObject[T client.Object](objs []T, name types.NamespacedName) client.Object {
	for _, obj := range objs {
		if utils.NamespacedName(obj) == name {
			return obj
		}
	}
	return nil
}

// testClusterTrustBundleV1 verifies that ClusterTrustBundles are discovered, fetched and watched
// on a cluster that only serves certificates.k8s.io/v1, which is the default since Kubernetes 1.37.
func testClusterTrustBundleV1(ctx context.Context, t *testing.T, provider *Provider, resources *message.ProviderResources) {
	cli := provider.manager.GetClient()

	// This test covers clusters that only serve certificates.k8s.io/v1, the default since
	// Kubernetes 1.37. Skip on older API servers (e.g. ENVTEST_K8S_VERSION < 1.37) that don't serve it.
	dc, err := discovery.NewDiscoveryClientForConfig(provider.manager.GetConfig())
	require.NoError(t, err)
	servesCTB := func(gv string) bool {
		list, err := dc.ServerResourcesForGroupVersion(gv)
		if kerrors.IsNotFound(err) {
			return false
		}
		require.NoError(t, err)
		return slices.ContainsFunc(list.APIResources, func(r metav1.APIResource) bool {
			return r.Kind == resource.KindClusterTrustBundle
		})
	}
	if !servesCTB(certificatesv1.SchemeGroupVersion.String()) {
		t.Skipf("%s %s is not served by the API server under test", certificatesv1.SchemeGroupVersion, resource.KindClusterTrustBundle)
	}
	require.False(t, servesCTB(certificatesv1b1.SchemeGroupVersion.String()),
		"expected %s %s not to be served", certificatesv1b1.SchemeGroupVersion, resource.KindClusterTrustBundle)

	gc := test.GetGatewayClass("ctb-v1-test", egv1a1.GatewayControllerName, nil)
	require.NoError(t, cli.Create(ctx, gc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gc))
	}()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ctb-v1-test"}}
	require.NoError(t, cli.Create(ctx, ns))

	gw := test.GetGateway(types.NamespacedName{Namespace: ns.Name, Name: "ctb-v1-test"}, gc.Name, 8080)
	require.NoError(t, cli.Create(ctx, gw))
	defer func() {
		require.NoError(t, cli.Delete(ctx, gw))
	}()

	svc := test.GetService(types.NamespacedName{Namespace: ns.Name, Name: "ctb-v1-test"}, nil, map[string]int32{"https": 443})
	require.NoError(t, cli.Create(ctx, svc))
	defer func() {
		require.NoError(t, cli.Delete(ctx, svc))
	}()

	ctb := test.GetClusterTrustBundle("ctb-v1-test")
	ctb.Spec.TrustBundle = selfSignedCAPEM(t, "ctb-v1-test-ca")
	require.NoError(t, cli.Create(ctx, ctb))
	defer func() {
		require.NoError(t, cli.Delete(ctx, ctb))
	}()

	btp := &gwapiv1.BackendTLSPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "ctb-v1-test"},
		Spec: gwapiv1.BackendTLSPolicySpec{
			TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
				LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
					Kind: resource.KindService,
					Name: gwapiv1.ObjectName(svc.Name),
				},
			}},
			Validation: gwapiv1.BackendTLSPolicyValidation{
				CACertificateRefs: []gwapiv1.LocalObjectReference{{
					Group: "certificates.k8s.io",
					Kind:  resource.KindClusterTrustBundle,
					Name:  gwapiv1.ObjectName(ctb.Name),
				}},
				Hostname: "example.com",
			},
		},
	}
	require.NoError(t, cli.Create(ctx, btp))
	defer func() {
		require.NoError(t, cli.Delete(ctx, btp))
	}()

	hasTrustBundle := func(want string) func(r *resource.Resources) bool {
		return func(r *resource.Resources) bool {
			for _, b := range r.ClusterTrustBundles {
				if b.Name == ctb.Name && b.Spec.TrustBundle == want {
					return true
				}
			}
			return false
		}
	}

	// The referenced ClusterTrustBundle is fetched through certificates.k8s.io/v1.
	requireResourceReady(t, resources, gc.Name, hasTrustBundle(ctb.Spec.TrustBundle))

	// Updates to the ClusterTrustBundle are picked up by the v1 watch.
	updated := selfSignedCAPEM(t, "ctb-v1-test-ca-rotated")
	require.NoError(t, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &certificatesv1.ClusterTrustBundle{}
		if err := cli.Get(ctx, types.NamespacedName{Name: ctb.Name}, latest); err != nil {
			return err
		}
		latest.Spec.TrustBundle = updated
		return cli.Update(ctx, latest)
	}))
	requireResourceReady(t, resources, gc.Name, hasTrustBundle(updated))
}

// selfSignedCAPEM returns a PEM-encoded self-signed CA certificate with the given common name.
func selfSignedCAPEM(t *testing.T, commonName string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
