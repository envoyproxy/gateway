// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"

	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/test/utils/prometheus"
)

func init() {
	ConformanceTests = append(ConformanceTests, UDPRouteHealthCheckTest)
}

var UDPRouteHealthCheckTest = suite.ConformanceTest{
	ShortName:   "UDPRouteHealthCheck",
	Description: "Active UDP health checks mark a UDPRoute backend healthy only when its reply matches",
	Manifests:   []string{"testdata/udproute-health-check.yaml"},
	Test: func(t *testing.T, suite *suite.ConformanceTestSuite) {
		ctx := context.Background()
		ns := "gateway-conformance-infra"
		domain := "health.local."
		gwNN := types.NamespacedName{Name: "udp-hc-gateway", Namespace: ns}
		passRouteNN := types.NamespacedName{Name: "udp-health-check-pass", Namespace: ns}
		failRouteNN := types.NamespacedName{Name: "udp-health-check-fail", Namespace: ns}

		podReady := corev1.PodCondition{Type: corev1.PodReady, Status: corev1.ConditionTrue}
		WaitForPods(t, suite.Client, ns, map[string]string{"app": "udp-hc-backend"}, corev1.PodRunning, &podReady)

		gwAddr := GatewayAndUDPRoutesMustBeAccepted(t, suite.Client, &suite.TimeoutConfig, suite.ControllerName,
			NewGatewayRef(gwNN, "pass"), passRouteNN)
		GatewayAndUDPRoutesMustBeAccepted(t, suite.Client, &suite.TimeoutConfig, suite.ControllerName,
			NewGatewayRef(gwNN, "fail"), failRouteNN)
		host, _, err := net.SplitHostPort(gwAddr)
		require.NoError(t, err)
		passAddr := net.JoinHostPort(host, "5320")
		failAddr := net.JoinHostPort(host, "5321")

		for policy, listener := range map[string]string{
			"udp-health-check-pass-btp": "pass",
			"udp-health-check-fail-btp": "fail",
		} {
			ancestorRef := gwapiv1.ParentReference{
				Group:       gatewayapi.GroupPtr(gwapiv1.GroupName),
				Kind:        gatewayapi.KindPtr(resource.KindGateway),
				Namespace:   gatewayapi.NamespacePtr(gwNN.Namespace),
				Name:        gwapiv1.ObjectName(gwNN.Name),
				SectionName: gatewayapi.SectionNamePtr(listener),
			}
			BackendTrafficPolicyMustBeAccepted(t, suite.Client, types.NamespacedName{Name: policy, Namespace: ns}, suite.ControllerName, ancestorRef)
		}

		promClient, err := prometheus.NewClient(suite.Client,
			types.NamespacedName{Name: "prometheus", Namespace: "monitoring"},
		)
		require.NoError(t, err)

		t.Run("health check stats", func(t *testing.T) {
			// The pass probe must succeed and the fail probe must fail, which shows Envoy sent the
			// probes and compared the replies rather than skipping the check.
			for _, c := range []struct {
				route  string
				metric string
			}{
				{passRouteNN.Name, "envoy_cluster_health_check_success"},
				{failRouteNN.Name, "envoy_cluster_health_check_failure"},
			} {
				promQL := fmt.Sprintf(`%s{envoy_cluster_name="udproute/%s/%s/rule/-1",gateway_envoyproxy_io_owning_gateway_name="%s"}`,
					c.metric, ns, c.route, gwNN.Name)
				err := wait.PollUntilContextTimeout(ctx, 3*time.Second, 2*time.Minute, true,
					func(ctx context.Context) (bool, error) {
						v, err := promClient.QuerySum(ctx, promQL)
						if err != nil {
							tlog.Logf(t, "failed to query %s: %v", promQL, err)
							return false, nil
						}
						tlog.Logf(t, "%s = %v", promQL, v)
						return v > 0, nil
					})
				require.NoErrorf(t, err, "%s never went above 0", promQL)
			}
		})

		t.Run("healthy backend gets traffic", func(t *testing.T) {
			err := wait.PollUntilContextTimeout(ctx, time.Second, time.Minute, true,
				func(context.Context) (bool, error) {
					r, err := queryA(passAddr, domain)
					if err != nil {
						tlog.Logf(t, "DNS query on %s failed: %v", passAddr, err)
						return false, nil
					}
					for _, rr := range r.Answer {
						if a, ok := rr.(*dns.A); ok && a.A.String() == "10.0.0.1" {
							return true, nil
						}
					}
					tlog.Logf(t, "unexpected DNS response: %s", r.String())
					return false, nil
				})
			require.NoError(t, err, "healthy UDPRoute backend never answered")
		})

		t.Run("unhealthy backend gets no traffic", func(t *testing.T) {
			// Timeouts alone would also pass if the fail route were broken, so first make sure
			// Envoy has the fail cluster with its host marked unhealthy by the active check.
			failCluster := fmt.Sprintf("udproute/%s/%s/rule/-1", ns, failRouteNN.Name)
			err := wait.PollUntilContextTimeout(ctx, 2*time.Second, time.Minute, true,
				func(context.Context) (bool, error) {
					flags, err := envoyClusterHealthFlags(t, suite, gwNN, failCluster)
					if err != nil {
						tlog.Logf(t, "failed to fetch the health flags of %s: %v", failCluster, err)
						return false, nil
					}
					tlog.Logf(t, "health flags of %s: %v", failCluster, flags)
					if len(flags) == 0 {
						return false, nil
					}
					for _, f := range flags {
						if !strings.Contains(f, "failed_active_hc") {
							return false, nil
						}
					}
					return true, nil
				})
			require.NoErrorf(t, err, "the hosts of %s were never marked unhealthy by the active check", failCluster)

			// panicThreshold is 0, so Envoy drops datagrams instead of sending them to the
			// unhealthy backend, and every query times out.
			for i := range 5 {
				r, err := queryA(failAddr, domain)
				require.Errorf(t, err, "query %d on %s got an answer from an unhealthy backend: %v", i, failAddr, r)
			}
		})
	},
}

// envoyClusterHealthFlags returns the health_flags of each host of the named cluster in the
// Envoy proxy of the given gateway, read from the admin /clusters output.
func envoyClusterHealthFlags(t *testing.T, suite *suite.ConformanceTestSuite, gwNN types.NamespacedName, clusterName string) ([]string, error) {
	t.Helper()
	body, err := fetchEnvoyClustersOutput(t, suite,
		"app.kubernetes.io/name=envoy",
		"gateway.envoyproxy.io/owning-gateway-name="+gwNN.Name,
		"gateway.envoyproxy.io/owning-gateway-namespace="+gwNN.Namespace,
	)
	if err != nil {
		return nil, err
	}
	// A host's line looks like "<cluster>::10.244.0.5:5353::health_flags::/failed_active_hc".
	var flags []string
	for _, line := range strings.Split(body, "\n") {
		name, stat, ok := strings.Cut(line, "::")
		if !ok || name != clusterName {
			continue
		}
		if i := strings.Index(stat, "::health_flags::"); i >= 0 {
			flags = append(flags, strings.TrimSpace(stat[i+len("::health_flags::"):]))
		}
	}
	return flags, nil
}

func queryA(addr, domain string) (*dns.Msg, error) {
	msg := new(dns.Msg)
	msg.SetQuestion(domain, dns.TypeA)
	c := &dns.Client{Net: "udp", Timeout: 2 * time.Second}
	r, _, err := c.Exchange(msg, addr)
	return r, err
}
