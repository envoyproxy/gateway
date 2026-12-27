// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build e2e

package tests

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	eg "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/http"
	"sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"

	"github.com/envoyproxy/gateway/test/utils/prometheus"
)

func init() {
	ConformanceTests = append(ConformanceTests, EndpointFastPathTest)
}

// fullPathDelay is how long the endpoint-fast-path profile debounces full
// reconciliation. It must match debounce.after in that profile.
const fullPathDelay = 5 * time.Second

var EndpointFastPathTest = suite.ConformanceTest{
	ShortName:   "EndpointFastPath",
	Description: "Endpoint updates and empty-backend fallback converge with fast publication enabled",
	Manifests:   []string{"testdata/endpoint-fast-path.yaml"},
	Test: func(t *testing.T, s *suite.ConformanceTestSuite) {
		if DeployProfile != "endpoint-fast-path" {
			t.Skip("requires the endpoint-fast-path deployment profile")
		}
		kubernetes.NamespacesMustBeReady(t, s.Client, s.TimeoutConfig, []string{ConformanceInfraNamespace})
		// Use a selectorless Service so only this test controls its endpoint inputs.
		endpoints := make([]discoveryv1.Endpoint, 0, 2)
		for _, app := range []string{"infra-backend-v1", "infra-backend-v2"} {
			var pods corev1.PodList
			require.NoError(t, s.Client.List(t.Context(), &pods, client.InNamespace(ConformanceInfraNamespace), client.MatchingLabels{"app": app}))
			require.NotEmpty(t, pods.Items)
			require.NotEmpty(t, pods.Items[0].Status.PodIP)
			endpoints = append(endpoints, discoveryv1.Endpoint{
				Addresses:  []string{pods.Items[0].Status.PodIP},
				Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
			})
		}
		slice := &discoveryv1.EndpointSlice{
			ObjectMeta: metav1.ObjectMeta{
				Name: "endpoint-fast-path", Namespace: ConformanceInfraNamespace,
				Labels: map[string]string{discoveryv1.LabelServiceName: "endpoint-fast-path", discoveryv1.LabelManagedBy: "endpoint-fast-path-test"},
			},
			AddressType: discoveryv1.AddressTypeIPv4,
			Ports:       []discoveryv1.EndpointPort{{Name: new("http"), Protocol: new(corev1.ProtocolTCP), Port: new(int32(3000))}},
			Endpoints:   []discoveryv1.Endpoint{endpoints[0]},
		}
		require.NoError(t, s.Client.Create(t.Context(), slice))
		t.Cleanup(func() { require.NoError(t, client.IgnoreNotFound(s.Client.Delete(context.Background(), slice))) })
		route := types.NamespacedName{Namespace: ConformanceInfraNamespace, Name: "endpoint-fast-path"}
		address := kubernetes.GatewayAndHTTPRoutesMustBeAccepted(t, s.Client, s.TimeoutConfig, s.ControllerName,
			kubernetes.NewGatewayRef(SameNamespaceGateway), route)
		expect := func(backend string, code int) {
			t.Helper()
			http.MakeRequestAndExpectEventuallyConsistentResponse(t, s.RoundTripper, s.TimeoutConfig, address, http.ExpectedResponse{
				Request: http.Request{Path: "/endpoint-fast-path"}, Response: http.Response{StatusCode: code},
				Backend: backend, Namespace: ConformanceInfraNamespace,
			})
		}
		expect("infra-backend-v1", 200)
		for _, step := range []struct {
			index, code int
			backend     string
			fast, full  bool
		}{
			// Swap the v1 endpoint for v2. The endpoint count stays at one, so the
			// fast path handles it; also check the fast path metrics.
			{index: 1, code: 200, backend: "infra-backend-v2", fast: true},
			// Remove all endpoints. Going to zero always takes the full path, which
			// turns the route into a direct 503 response. The fast path either skips it
			// as an empty transition or finds no cluster to update, depending on which
			// path runs first, so only the full publication counter is checked.
			{index: -1, code: 503, full: true},
			// Restore the v1 endpoint. Coming back from zero also takes the full path:
			// the cluster was removed with the 503, so the fast path has nothing to update.
			{index: 0, code: 200, backend: "infra-backend-v1", full: true},
		} {
			var fastBefore, fullBefore float64
			if step.fast {
				fastBefore = fastPublications(t, s)
			}
			if step.full {
				fullBefore = fullPublications(t, s)
			}
			require.NoError(t, s.Client.Get(t.Context(), client.ObjectKeyFromObject(slice), slice))
			slice.Endpoints = nil
			if step.index >= 0 {
				slice.Endpoints = []discoveryv1.Endpoint{endpoints[step.index]}
			}
			require.NoError(t, s.Client.Update(t.Context(), slice))
			if step.fast {
				// Full reconciliation is debounced for fullPathDelay, so only the fast
				// path can switch traffic before then.
				elapsed := timeUntilBackend(t, s, address, "/endpoint-fast-path", step.backend, fullPathDelay)
				tlog.Logf(t, "the fast path switched traffic to %s in %v", step.backend, elapsed)
				require.Less(t, elapsed, fullPathDelay, "the fast path was slower than the full path")
			}
			expect(step.backend, step.code)
			if step.fast {
				require.NoError(t, wait.PollUntilContextTimeout(t.Context(), 3*time.Second, 2*time.Minute, true,
					func(context.Context) (bool, error) { return fastPublications(t, s) > fastBefore, nil }),
					"the fast path did not publish the endpoint update")
			}
			if step.full {
				require.NoError(t, wait.PollUntilContextTimeout(t.Context(), 3*time.Second, 2*time.Minute, true,
					func(context.Context) (bool, error) { return fullPublications(t, s) > fullBefore, nil }),
					"the full path did not publish the endpoint update")
			}
		}

		// A full-resource add targets the CLA named inside value. Its Name field
		// is ignored, so the fast path must not replace this patched assignment.
		clusterName := "httproute/" + ConformanceInfraNamespace + "/endpoint-fast-path/rule/0"
		emptyPath := ""
		patchValue := []byte(fmt.Sprintf(`{"clusterName":%q,"endpoints":[{"lbEndpoints":[{"endpoint":{"address":{"socketAddress":{"address":%q,"portValue":3000}}},"loadBalancingWeight":1}],"loadBalancingWeight":1}]}`,
			clusterName, endpoints[0].Addresses[0]))
		group := gwapiv1.Group(gwapiv1.GroupName)
		policy := &eg.EnvoyPatchPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "endpoint-fast-path-whole-resource-add", Namespace: ConformanceInfraNamespace},
			Spec: eg.EnvoyPatchPolicySpec{
				Type: eg.JSONPatchEnvoyPatchType,
				TargetRef: gwapiv1.LocalPolicyTargetReference{
					Group: group, Kind: gwapiv1.Kind("Gateway"), Name: "same-namespace",
				},
				JSONPatches: []eg.EnvoyJSONPatchConfig{{
					Type: eg.ClusterLoadAssignmentEnvoyResourceType,
					Name: "ignored-patch-name",
					Operation: eg.JSONPatchOperation{
						Op: "add", Path: &emptyPath, Value: &apiextensionsv1.JSON{Raw: patchValue},
					},
				}},
			},
		}
		require.NoError(t, s.Client.Create(t.Context(), policy))
		t.Cleanup(func() { require.NoError(t, client.IgnoreNotFound(s.Client.Delete(context.Background(), policy))) })
		require.NoError(t, wait.PollUntilContextTimeout(t.Context(), 3*time.Second, 2*time.Minute, true,
			func(ctx context.Context) (bool, error) {
				if err := s.Client.Get(ctx, client.ObjectKeyFromObject(policy), policy); err != nil {
					return false, err
				}
				if len(policy.Status.Ancestors) == 0 {
					return false, nil
				}
				var accepted, programmed bool
				for _, condition := range policy.Status.Ancestors[0].Conditions {
					if condition.Status != metav1.ConditionTrue {
						continue
					}
					accepted = accepted || condition.Type == string(gwapiv1.PolicyConditionAccepted)
					programmed = programmed || condition.Type == string(eg.PolicyConditionProgrammed)
				}
				return accepted && programmed, nil
			}), "whole-resource EnvoyPatchPolicy was not accepted and programmed")
		expect("infra-backend-v1", 200)

		fastBefore, fullBefore := fastPublications(t, s), fullPublications(t, s)
		require.NoError(t, s.Client.Get(t.Context(), client.ObjectKeyFromObject(slice), slice))
		slice.Endpoints = []discoveryv1.Endpoint{endpoints[1]}
		require.NoError(t, s.Client.Update(t.Context(), slice))
		require.NoError(t, wait.PollUntilContextTimeout(t.Context(), 3*time.Second, 2*time.Minute, true,
			func(context.Context) (bool, error) { return fullPublications(t, s) > fullBefore, nil }),
			"the endpoint update did not take the full path for the patched assignment")
		require.Equal(t, fastBefore, fastPublications(t, s), "the fast path must not overwrite a whole-resource endpoint patch")
		expect("infra-backend-v1", 200)
	},
}

// timeUntilBackend polls path until a 200 comes from backend and returns how
// long that took. It fails the test if that doesn't happen within limit.
func timeUntilBackend(t *testing.T, s *suite.ConformanceTestSuite, address, path, backend string, limit time.Duration) time.Duration {
	t.Helper()
	expected := http.ExpectedResponse{Request: http.Request{Path: path}}
	req := http.MakeRequest(t, &expected, address, "HTTP", "http")
	start := time.Now()
	for time.Since(start) < limit {
		cReq, cResp, err := s.RoundTripper.CaptureRoundTrip(req)
		if err == nil && cResp.StatusCode == 200 && strings.HasPrefix(cReq.Pod, backend) {
			return time.Since(start)
		}
		time.Sleep(100 * time.Millisecond)
	}
	require.FailNowf(t, "traffic did not switch in time", "no response from %s within %v", backend, limit)
	return 0
}

// fastPublications returns how many snapshots the fast path has published.
func fastPublications(t *testing.T, s *suite.ConformanceTestSuite) float64 {
	return queryCount(t, s, `sum(xds_snapshot_publications_total{path="fast"}) or vector(0)`)
}

// fullPublications returns how many snapshots the full path has published.
func fullPublications(t *testing.T, s *suite.ConformanceTestSuite) float64 {
	return queryCount(t, s, `sum(xds_snapshot_publications_total{path="full"}) or vector(0)`)
}

// queryCount runs a Prometheus query that returns one number. It returns 0 if
// the query fails or has no result.
func queryCount(t *testing.T, s *suite.ConformanceTestSuite, query string) float64 {
	t.Helper()
	v, err := prometheus.QueryPrometheus(s.Client, query)
	if err != nil {
		tlog.Logf(t, "failed to query Prometheus: %v", err)
		return 0
	}
	if vec, ok := v.(model.Vector); ok && len(vec) > 0 {
		return float64(vec[0].Value)
	}
	return 0
}
