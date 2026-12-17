// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"fortio.org/fortio/fhttp"
	"fortio.org/fortio/periodic"
	flog "fortio.org/log"
	"github.com/google/go-cmp/cmp"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/gateway-api/conformance/utils/config"
	httputils "sigs.k8s.io/gateway-api/conformance/utils/http"
	k8sutils "sigs.k8s.io/gateway-api/conformance/utils/kubernetes"
	"sigs.k8s.io/gateway-api/conformance/utils/suite"
	"sigs.k8s.io/gateway-api/conformance/utils/tlog"
	"sigs.k8s.io/gateway-api/pkg/features"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/kubernetes"
	tb "github.com/envoyproxy/gateway/internal/troubleshoot"
)

var (
	IPFamily                  = os.Getenv("IP_FAMILY")
	DeployProfile             = os.Getenv("KUBE_DEPLOY_PROFILE")
	enabledClusterTrustBundle = os.Getenv("ENABLE_CLUSTER_TRUST_BUNDLE")

	SameNamespaceGateway    = types.NamespacedName{Name: "same-namespace", Namespace: ConformanceInfraNamespace}
	SameNamespaceGatewayRef = k8sutils.NewGatewayRef(SameNamespaceGateway)

	PodReady = corev1.PodCondition{Type: corev1.PodReady, Status: corev1.ConditionTrue}
)

const (
	ClusterTrustBundleFeature features.FeatureName = "ClusterTrustBundle"

	ConformanceInfraNamespace = "gateway-conformance-infra"

	AllNamespacesGateway = "all-namespaces"

	defaultServiceStartupTimeout = 5 * time.Minute
)

// TimeoutConfig returns the default TimeoutConfig for E2E tests.
// We need this to reduce the logs in CI because of https://github.com/kubernetes-sigs/gateway-api/pull/4630
func TimeoutConfig() config.TimeoutConfig {
	timeout := config.DefaultTimeoutConfig()
	// The default value of RequiredConsecutiveSuccesses is 3,
	// which means a test needs to pass 3 times in a row to be considered successful.
	// This's not necessary for E2E test.
	timeout.RequiredConsecutiveSuccesses = 1
	return timeout
}

func WaitForPodsReady(t *testing.T, cl client.Client, namespace string, selectors map[string]string) {
	WaitForPods(t, cl, namespace, selectors, corev1.PodRunning, &PodReady)
}

// WaitForGatewayPodsReady waits for the Envoy Proxy pod(s) backing the given Gateway to reach
// Ready. GatewayAndRoutesMustBeAccepted/GatewayAndHTTPRoutesMustBeAccepted only confirm the
// Gateway's k8s status conditions and that its Service was assigned an address - which happens
// almost instantly (e.g. via MetalLB) regardless of whether the data-plane pod behind it is
// actually up yet. Since this suite's EnvoyProxy config doesn't set mergeGateways, every distinct
// Gateway gets its own freshly-provisioned Envoy Proxy Deployment/Pod, which can take tens of
// seconds to become Ready - without this wait, the first request(s) sent to a newly-created
// Gateway race pod startup instead of deterministically waiting for it.
func WaitForGatewayPodsReady(t *testing.T, cl client.Client, gwNN types.NamespacedName) {
	t.Helper()
	WaitForPodsReady(t, cl, GetGatewayResourceNamespace(), map[string]string{
		"gateway.envoyproxy.io/owning-gateway-name":      gwNN.Name,
		"gateway.envoyproxy.io/owning-gateway-namespace": gwNN.Namespace,
	})
}

// WaitForPods waits for the pods in the given namespace and with the given selector
// to be in the given phase and condition.
func WaitForPods(t *testing.T, cl client.Client, namespace string, selectors map[string]string, phase corev1.PodPhase, condition *corev1.PodCondition) {
	if condition == nil {
		t.Fatalf("condition cannot be nil")
	}
	tlog.Logf(t, "waiting for %s/[%s] to be %v...", namespace, selectors, phase)

	require.Eventually(t, func() bool {
		pods := &corev1.PodList{}

		err := cl.List(context.Background(), pods, &client.ListOptions{
			Namespace:     namespace,
			LabelSelector: labels.SelectorFromSet(selectors),
		})

		if err != nil || len(pods.Items) == 0 {
			return false
		}

	checkPods:
		for i := range pods.Items {
			p := &pods.Items[i]
			if p.Status.Phase != phase {
				return false
			}

			if p.Status.Conditions == nil {
				return false
			}

			for _, c := range p.Status.Conditions {
				if c.Type == condition.Type && c.Status == condition.Status {
					tlog.Logf(t, "pod %s/%s matches the status: %v ip: %v", p.Namespace, p.Name, condition.Status, p.Status.PodIPs)
					continue checkPods // pod is ready, check next pod
				}
			}

			tlog.Logf(t, "pod %s/%s status: %v", p.Namespace, p.Name, p.Status)
			return false
		}

		return true
	}, defaultServiceStartupTimeout, 2*time.Second)
}

// SecurityPolicyMustBeAccepted waits for the specified SecurityPolicy to be accepted.
func SecurityPolicyMustBeAccepted(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.SecurityPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching SecurityPolicy: %w", err)
		}

		if policyAcceptedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			tlog.Logf(t, "SecurityPolicy has been accepted: %v", policy)
			return true, nil
		}

		tlog.Logf(t, "SecurityPolicy not yet accepted: %v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for SecurityPolicy to be accepted")
}

// SecurityPolicyMustNotExist waits for the specified SecurityPolicy to be deleted.
func SecurityPolicyMustNotExist(t *testing.T, client client.Client, policyName types.NamespacedName) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.SecurityPolicy{}
		err := client.Get(ctx, policyName, policy)
		switch {
		case apierrors.IsNotFound(err):
			tlog.Logf(t, "SecurityPolicy has been deleted: %s/%s", policyName.Namespace, policyName.Name)
			return true, nil
		case err != nil:
			return false, fmt.Errorf("error fetching SecurityPolicy: %w", err)
		default:
			tlog.Logf(t, "SecurityPolicy still exists: %v", policy)
			return false, nil
		}
	})

	require.NoErrorf(t, waitErr, "error waiting for SecurityPolicy to be deleted")
}

// SecurityPolicyMustFail waits for an SecurityPolicy to fail with the specified reason.
func SecurityPolicyMustFail(
	t *testing.T, client client.Client, policyName types.NamespacedName,
	controllerName string, ancestorRef gwapiv1.ParentReference, message string,
) {
	t.Helper()

	policy := &egv1a1.SecurityPolicy{}
	waitErr := wait.PollUntilContextTimeout(
		context.Background(), 1*time.Second, 60*time.Second,
		true, func(ctx context.Context) (bool, error) {
			err := client.Get(ctx, policyName, policy)
			if err != nil {
				return false, fmt.Errorf("error fetching SecurityPolicy: %w", err)
			}

			if policyFailAcceptedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef, message) {
				tlog.Logf(t, "SecurityPolicy has been failed: %v", policy)
				return true, nil
			}

			return false, nil
		})

	require.NoErrorf(t, waitErr, "error waiting for SecurityPolicy to fail with message: %s policy %v", message, policy)
}

// SecurityPolicyMustBeMerged waits for the specified SecurityPolicy to have Merged condition.
func SecurityPolicyMustBeMerged(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.SecurityPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching SecurityPolicy: %w", err)
		}

		if policyMergedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			tlog.Logf(t, "SecurityPolicy has Merged condition: %v", policy)
			return true, nil
		}

		tlog.Logf(t, "SecurityPolicy does not have Merged condition yet: %v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for SecurityPolicy to have Merged condition")
}

// SecurityPolicyMustBeOverridden waits for the specified SecurityPolicy to have Overridden condition.
func SecurityPolicyMustBeOverridden(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.SecurityPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching SecurityPolicy: %w", err)
		}

		if policyOverriddenByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			tlog.Logf(t, "SecurityPolicy has Overridden condition: %v", policy)
			return true, nil
		}

		tlog.Logf(t, "SecurityPolicy does not have Overridden condition yet: %v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for SecurityPolicy to have Overridden condition")
}

// BackendTrafficPolicyMustBeAccepted waits for the specified BackendTrafficPolicy to be accepted.
func BackendTrafficPolicyMustBeAccepted(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.BackendTrafficPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching BackendTrafficPolicy: %w", err)
		}

		if policyAcceptedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			return true, nil
		}

		tlog.Logf(t, "BackendTrafficPolicy not yet accepted: %v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for BackendTrafficPolicy to be accepted")
}

// BackendTrafficPolicyMustBeMerged waits for the specified BackendTrafficPolicy to have Merged condition.
func BackendTrafficPolicyMustBeMerged(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.BackendTrafficPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching BackendTrafficPolicy: %w", err)
		}

		if policyMergedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			tlog.Logf(t, "BackendTrafficPolicy has Merged condition: %v", policy)
			return true, nil
		}

		tlog.Logf(t, "BackendTrafficPolicy does not have Merged condition yet: %v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for BackendTrafficPolicy to have Merged condition")
}

// BackendTrafficPolicyMustBeOverridden waits for the specified BackendTrafficPolicy to have Overridden condition.
func BackendTrafficPolicyMustBeOverridden(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.BackendTrafficPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching BackendTrafficPolicy: %w", err)
		}

		if policyOverriddenByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			tlog.Logf(t, "BackendTrafficPolicy has Overridden condition: %v", policy)
			return true, nil
		}

		tlog.Logf(t, "BackendTrafficPolicy does not have Overridden condition yet: %v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for BackendTrafficPolicy to have Overridden condition")
}

// BackendTrafficPolicyMustFail waits for an BackendTrafficPolicy to fail with the specified reason.
func BackendTrafficPolicyMustFail(
	t *testing.T, client client.Client, policyName types.NamespacedName,
	controllerName string, ancestorRef gwapiv1.ParentReference, message string,
) {
	t.Helper()

	policy := &egv1a1.BackendTrafficPolicy{}
	waitErr := wait.PollUntilContextTimeout(
		context.Background(), 1*time.Second, 60*time.Second,
		true, func(ctx context.Context) (bool, error) {
			err := client.Get(ctx, policyName, policy)
			if err != nil {
				return false, fmt.Errorf("error fetching BackendTrafficPolicy: %w", err)
			}

			if policyFailAcceptedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef, message) {
				t.Logf("BackendTrafficPolicy has been failed: %v", policy)
				return true, nil
			}

			return false, nil
		})

	require.NoErrorf(t, waitErr, "error waiting for BackendTrafficPolicy to fail with message: %s policy %v", message, policy)
}

// ClientTrafficPolicyMustBeAccepted waits for the specified ClientTrafficPolicy to be accepted.
func ClientTrafficPolicyMustBeAccepted(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.ClientTrafficPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching ClientTrafficPolicy: %w", err)
		}

		if policyAcceptedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			return true, nil
		}

		tlog.Logf(t, "ClientTrafficPolicy not yet accepted: %v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for ClientTrafficPolicy to be accepted")
}

// ClientTrafficPolicyMustNotExist waits for the specified ClientTrafficPolicy to be deleted.
func ClientTrafficPolicyMustNotExist(t *testing.T, c client.Client, policyName types.NamespacedName) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.ClientTrafficPolicy{}
		err := c.Get(ctx, policyName, policy)
		switch {
		case apierrors.IsNotFound(err):
			return true, nil
		case err != nil:
			return false, fmt.Errorf("error fetching ClientTrafficPolicy: %w", err)
		default:
			tlog.Logf(t, "ClientTrafficPolicy still exists: %v", policy)
			return false, nil
		}
	})

	require.NoErrorf(t, waitErr, "error waiting for ClientTrafficPolicy to be deleted")
}

// BackendTrafficPolicyMustNotExist waits for the specified BackendTrafficPolicy to be deleted.
func BackendTrafficPolicyMustNotExist(t *testing.T, c client.Client, policyName types.NamespacedName) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.BackendTrafficPolicy{}
		err := c.Get(ctx, policyName, policy)
		switch {
		case apierrors.IsNotFound(err):
			return true, nil
		case err != nil:
			return false, fmt.Errorf("error fetching BackendTrafficPolicy: %w", err)
		default:
			tlog.Logf(t, "BackendTrafficPolicy still exists: %v", policy)
			return false, nil
		}
	})

	require.NoErrorf(t, waitErr, "error waiting for BackendTrafficPolicy to be deleted")
}

func EnvoyProxyMustBeAccepted(t *testing.T, client client.Client, epName types.NamespacedName, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		ep := &egv1a1.EnvoyProxy{}
		err := client.Get(ctx, epName, ep)
		if err != nil {
			return false, fmt.Errorf("error fetching EnvoyProxy: %w", err)
		}

		if envoyProxyAcceptedByAncestor(&ep.Status, ancestorRef) {
			return true, nil
		}

		tlog.Logf(t, "EnvoyProxy not yet accepted: %v", ep)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for EnvoyProxy to be accepted")
}

func EnvoyProxyMustNotAccepted(t *testing.T, client client.Client, epName types.NamespacedName, ancestorRef gwapiv1.ParentReference) {
	t.Helper()
	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		ep := &egv1a1.EnvoyProxy{}
		err := client.Get(ctx, epName, ep)
		if err != nil {
			return false, fmt.Errorf("error fetching EnvoyProxy: %w", err)
		}
		if !envoyProxyAcceptedByAncestor(&ep.Status, ancestorRef) {
			return true, nil
		}
		tlog.Logf(t, "EnvoyProxy is accepted: %v", ep)
		return false, nil
	})
	require.NoErrorf(t, waitErr, "error waiting for EnvoyProxy to be not accepted")
}

func envoyProxyAcceptedByAncestor(status *egv1a1.EnvoyProxyStatus, ancestorRef gwapiv1.ParentReference) bool {
	for _, ancestor := range status.Ancestors {
		if cmp.Equal(ancestor.AncestorRef, ancestorRef) {
			for _, condition := range ancestor.Conditions {
				if condition.Type == string(egv1a1.EnvoyProxyConditionAccepted) && condition.Status == metav1.ConditionTrue {
					return true
				}
			}
		}
	}
	return false
}

// AlmostEquals We use a solution similar to istio:
// Given an offset, calculate whether the actual value is within the offset of the expected value
func AlmostEquals(actual, expect, offset int) bool {
	upper := actual + offset
	lower := actual - offset
	if expect < lower || expect > upper {
		return false
	}
	return true
}

// runs a load test with options described in opts
// the done channel is used to notify caller of execution result
// the execution may end due to an external abort or timeout
func runLoadAndWait(t *testing.T, timeoutConfig *config.TimeoutConfig, done chan bool, aborter *periodic.Aborter, reqURL string, reqTimeout time.Duration) {
	qpsVal := os.Getenv("E2E_BACKEND_UPGRADE_QPS")
	qps := 5000
	if qpsVal != "" {
		if v, err := strconv.Atoi(qpsVal); err == nil {
			qps = v
		} else {
			tlog.Logf(t, "Invalid QPS value %s, using default %d", qpsVal, qps)
		}
	}

	flog.SetLogLevel(flog.Error)
	opts := fhttp.HTTPRunnerOptions{
		RunnerOptions: periodic.RunnerOptions{
			QPS: float64(qps),
			// allow some overhead time for setting up workers and tearing down after restart
			Duration:   timeoutConfig.CreateTimeout + timeoutConfig.CreateTimeout/2,
			NumThreads: 50,
			Stop:       aborter,
			Out:        io.Discard,
		},
		HTTPOptions: fhttp.HTTPOptions{
			URL: reqURL,
		},
	}

	if reqTimeout > 0 {
		opts.HTTPReqTimeOut = reqTimeout
	}

	res, err := fhttp.RunHTTPTest(&opts)
	if err != nil {
		done <- false
		tlog.Logf(t, "failed to create load: %v", err)
	}

	// collect stats
	okReq := res.RetCodes[200]
	totalReq := res.DurationHistogram.Count
	failedReq := totalReq - okReq
	errorReq := res.ErrorsDurationHistogram.Count
	timedOut := res.ActualDuration == opts.Duration
	tlog.Logf(t, "Load completed after %s with %d requests, %d success, %d failures and %d errors", res.ActualDuration, totalReq, okReq, failedReq, errorReq)

	if okReq == totalReq && errorReq == 0 && !timedOut {
		done <- true
	}
	done <- false
}

func policyAcceptedByAncestor(ancestors []gwapiv1.PolicyAncestorStatus, controllerName string, ancestorRef gwapiv1.ParentReference) bool {
	for _, ancestor := range ancestors {
		if string(ancestor.ControllerName) == controllerName && cmp.Equal(ancestor.AncestorRef, ancestorRef) {
			for _, condition := range ancestor.Conditions {
				if condition.Type == string(gwapiv1.PolicyConditionAccepted) && condition.Status == metav1.ConditionTrue {
					return true
				}
			}
		}
	}
	return false
}

func policyMergedByAncestor(ancestors []gwapiv1.PolicyAncestorStatus, controllerName string, ancestorRef gwapiv1.ParentReference) bool {
	for _, ancestor := range ancestors {
		if string(ancestor.ControllerName) == controllerName && cmp.Equal(ancestor.AncestorRef, ancestorRef) {
			for _, condition := range ancestor.Conditions {
				if condition.Type == string(egv1a1.PolicyConditionMerged) && condition.Status == metav1.ConditionTrue {
					return true
				}
			}
		}
	}
	return false
}

func policyOverriddenByAncestor(ancestors []gwapiv1.PolicyAncestorStatus, controllerName string, ancestorRef gwapiv1.ParentReference) bool {
	for _, ancestor := range ancestors {
		if string(ancestor.ControllerName) == controllerName && cmp.Equal(ancestor.AncestorRef, ancestorRef) {
			for _, condition := range ancestor.Conditions {
				if condition.Type == string(egv1a1.PolicyConditionOverridden) && condition.Status == metav1.ConditionTrue {
					return true
				}
			}
		}
	}
	return false
}

// EnvoyExtensionPolicyMustFail waits for an EnvoyExtensionPolicy to fail with the specified reason.
func EnvoyExtensionPolicyMustFail(
	t *testing.T, client client.Client, policyName types.NamespacedName,
	controllerName string, ancestorRef gwapiv1.ParentReference, message string,
) {
	t.Helper()

	policy := &egv1a1.EnvoyExtensionPolicy{}
	waitErr := wait.PollUntilContextTimeout(
		context.Background(), 1*time.Second, 60*time.Second,
		true, func(ctx context.Context) (bool, error) {
			err := client.Get(ctx, policyName, policy)
			if err != nil {
				return false, fmt.Errorf("error fetching EnvoyExtensionPolicy: %w", err)
			}

			if policyFailAcceptedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef, message) {
				tlog.Logf(t, "EnvoyExtensionPolicy has been failed: %v", policy)
				return true, nil
			}

			return false, nil
		})

	require.NoErrorf(t, waitErr, "error waiting for EnvoyExtensionPolicy to fail with message: %s policy %v", message, policy)
}

func policyFailAcceptedByAncestor(ancestors []gwapiv1.PolicyAncestorStatus, controllerName string, ancestorRef gwapiv1.ParentReference, message string) bool {
	for _, ancestor := range ancestors {
		if string(ancestor.ControllerName) == controllerName && cmp.Equal(ancestor.AncestorRef, ancestorRef) {
			for _, condition := range ancestor.Conditions {
				if condition.Type == string(gwapiv1.PolicyConditionAccepted) &&
					condition.Status == metav1.ConditionFalse &&
					strings.Contains(condition.Message, message) {
					return true
				}
			}
		}
	}
	return false
}

// EnvoyExtensionPolicyMustBeAccepted waits for the specified EnvoyExtensionPolicy to be accepted.
func EnvoyExtensionPolicyMustBeAccepted(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.EnvoyExtensionPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching EnvoyExtensionPolicy: %w", err)
		}

		if policyAcceptedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			tlog.Logf(t, "EnvoyExtensionPolicy has been accepted: %+v", policy)
			return true, nil
		}

		tlog.Logf(t, "EnvoyExtensionPolicy not yet accepted: %+v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for EnvoyExtensionPolicy to be accepted")
}

// EnvoyExtensionPolicyMustBeMerged waits for the specified EnvoyExtensionPolicy to have Merged condition.
func EnvoyExtensionPolicyMustBeMerged(t *testing.T, client client.Client, policyName types.NamespacedName, controllerName string, ancestorRef gwapiv1.ParentReference) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		policy := &egv1a1.EnvoyExtensionPolicy{}
		err := client.Get(ctx, policyName, policy)
		if err != nil {
			return false, fmt.Errorf("error fetching EnvoyExtensionPolicy: %w", err)
		}

		if policyMergedByAncestor(policy.Status.Ancestors, controllerName, ancestorRef) {
			tlog.Logf(t, "EnvoyExtensionPolicy has Merged condition: %+v", policy)
			return true, nil
		}

		tlog.Logf(t, "EnvoyExtensionPolicy does not have Merged condition yet: %+v", policy)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for EnvoyExtensionPolicy to have Merged condition")
}

// BackendMustBeAccepted waits for the specified Backend to be accepted.
func BackendMustBeAccepted(t *testing.T, client client.Client, backendName types.NamespacedName) {
	t.Helper()

	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		backend := &egv1a1.Backend{}
		err := client.Get(ctx, backendName, backend)
		if err != nil {
			return false, fmt.Errorf("error fetching Backend: %w", err)
		}

		for _, condition := range backend.Status.Conditions {
			if condition.Type == string(egv1a1.BackendConditionAccepted) && condition.Status == metav1.ConditionTrue {
				return true, nil
			}
		}

		tlog.Logf(t, "Backend not yet accepted: %v", backend)
		return false, nil
	})

	require.NoErrorf(t, waitErr, "error waiting for Backend to be accepted")
}

// ScrapeMetrics
// TODO: use QueryPrometheus from test/e2e/tests/promql.go instead
func ScrapeMetrics(t *testing.T, c client.Client, nn types.NamespacedName, port int32, path string) error {
	promURL, err := RetrieveURL(c, nn, port, path)
	if err != nil {
		return err
	}

	tlog.Logf(t, "scraping metrics from %s", promURL)

	metrics, err := RetrieveMetrics(promURL, time.Second)
	if err != nil {
		return err
	}

	// TODO: support metric matching
	// for now, just check metric exists
	if len(metrics) > 0 {
		return nil
	}

	return errors.New("no metrics found")
}

func RetrieveURL(c client.Client, nn types.NamespacedName, port int32, path string) (string, error) {
	host, err := ServiceHost(c, nn, port)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("http://%s%s", host, path), nil
}

func ServiceHost(c client.Client, nn types.NamespacedName, port int32) (string, error) {
	svc := corev1.Service{}
	if err := c.Get(context.Background(), nn, &svc); err != nil {
		return "", err
	}
	host := ""
	switch svc.Spec.Type {
	case corev1.ServiceTypeLoadBalancer:
		for _, ing := range svc.Status.LoadBalancer.Ingress {
			if ing.IP != "" {
				host = ing.IP
				break
			}
		}
	default:
		host = fmt.Sprintf("%s.%s.svc", nn.Name, nn.Namespace)
	}

	return net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}

var metricParser = expfmt.NewTextParser(model.UTF8Validation)

func RetrieveMetrics(url string, timeout time.Duration) (map[string]*dto.MetricFamily, error) {
	httpClient := http.Client{
		Timeout: timeout,
	}
	res, err := httpClient.Get(url)
	if err != nil {
		return nil, fmt.Errorf("failed to scrape metrics: %w", err)
	}
	defer func() {
		_ = res.Body.Close()
	}()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to scrape metrics: %s", res.Status)
	}

	return metricParser.TextToMetricFamilies(res.Body)
}

func RetrieveMetric(url, name string, timeout time.Duration) (*dto.MetricFamily, error) {
	metrics, err := RetrieveMetrics(url, timeout)
	if err != nil {
		return nil, err
	}

	if mf, ok := metrics[name]; ok {
		return mf, nil
	}

	return nil, nil
}

func WaitForLoadBalancerAddress(t *testing.T, client client.Client, timeout time.Duration, nn types.NamespacedName) (string, error) {
	t.Helper()

	var ipAddr string
	waitErr := wait.PollUntilContextTimeout(context.Background(), 1*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		s := &corev1.Service{}
		err := client.Get(ctx, nn, s)
		if err != nil {
			tlog.Logf(t, "error fetching Service: %v", err)
			return false, fmt.Errorf("error fetching Service: %w", err)
		}

		if len(s.Status.LoadBalancer.Ingress) > 0 {
			ipAddr = s.Status.LoadBalancer.Ingress[0].IP
			return true, nil
		}
		return false, nil
	})
	require.NoErrorf(t, waitErr, "error waiting for Service to have at least one load balancer IP address in status")
	return ipAddr, nil
}

func OverLimitCount(suite *suite.ConformanceTestSuite) (int, error) {
	cli, err := kubernetes.NewForRestConfig(suite.RestConfig)
	if err != nil {
		return -1, err
	}

	pods, err := cli.PodsForSelector("envoy-gateway-system", "app.kubernetes.io/name=envoy-ratelimit")
	if err != nil {
		return -1, err
	}

	if len(pods.Items) == 0 {
		return -1, fmt.Errorf("no envoy-ratelimit pod found")
	}

	total := 0
	for i := range pods.Items {
		pod := &pods.Items[i]
		count, err := getOverLimitCount(cli, pod)
		if err != nil {
			return -1, err
		}
		total += count
	}

	return total, nil
}

func getOverLimitCount(cli kubernetes.CLIClient, pod *corev1.Pod) (int, error) {
	fwd, err := kubernetes.NewLocalPortForwarder(cli, types.NamespacedName{
		Namespace: "envoy-gateway-system",
		Name:      pod.Name,
	}, 0, 19001)
	if err != nil {
		return -1, err
	}
	if err := fwd.Start(); err != nil {
		return -1, err
	}
	defer fwd.Stop()

	countMetric, err := RetrieveMetric(fmt.Sprintf("http://%s/metrics", fwd.Address()), "ratelimit_service_rate_limit_over_limit", time.Second)
	if err != nil {
		return -1, err
	}

	// metric not found or empty
	if countMetric == nil {
		return 0, nil
	}

	total := 0
	for _, m := range countMetric.Metric {
		if m.Counter != nil && m.Counter.Value != nil {
			total += int(*m.Counter.Value)
		}
	}
	return total, nil
}

// rateLimitDebugPort is the debug HTTP port the envoy-ratelimit service listens on
// (DEBUG_HOST/DEBUG_PORT in the envoyproxy/ratelimit project), which exposes the
// /rlconfig endpoint used to dump the currently loaded rate limit config.
const rateLimitDebugPort = 6070

// rateLimitDebugAttemptTimeout bounds each attempt inside WaitForRateLimitDomainsToBeLoaded's
// require.Eventually poll loop - both starting the port-forward and issuing the HTTP request -
// so a single stuck attempt (the port-forward's Kubernetes upgrade/dial wedges, or the pod
// stops responding) fails fast and lets Eventually retry, rather than hanging the whole call
// (and therefore the test) until the suite-level timeout eventually kills it with a much less
// useful error.
const rateLimitDebugAttemptTimeout = 3 * time.Second

// dumpRateLimitConfigForPod fetches the config currently loaded by one envoy-ratelimit pod via
// its /rlconfig debug endpoint - the same one used by `egctl config envoy-ratelimit`. Callers
// need one replica's config, not "the" config: WaitForRateLimitDomainsToBeLoaded calls this once
// per pod and requires every one of them to have loaded a domain before treating it as ready,
// since checking just one arbitrary replica is exactly the race that helper exists to close.
func dumpRateLimitConfigForPod(t *testing.T, suite *suite.ConformanceTestSuite, podName string) (string, error) {
	return dumpRateLimitConfigForPodInNamespace(t, suite, "envoy-gateway-system", podName)
}

// dumpRateLimitConfigForPodInNamespace is like dumpRateLimitConfigForPod for a rate limit pod in
// any namespace, such as the pod of a dedicated rate limit service.
func dumpRateLimitConfigForPodInNamespace(t *testing.T, suite *suite.ConformanceTestSuite, namespace, podName string) (string, error) {
	cli, err := kubernetes.NewForRestConfig(suite.RestConfig)
	if err != nil {
		return "", err
	}

	fwd, err := kubernetes.NewLocalPortForwarder(cli, types.NamespacedName{
		Namespace: namespace,
		Name:      podName,
	}, 0, rateLimitDebugPort)
	if err != nil {
		return "", err
	}

	// Bound port-forward startup by the same per-attempt timeout as the HTTP request below -
	// see rateLimitDebugAttemptTimeout. Without this, a wedged Kubernetes upgrade/dial inside
	// fwd.Start() could block this call indefinitely regardless of the HTTP client's timeout.
	startCtx, cancel := context.WithTimeout(t.Context(), rateLimitDebugAttemptTimeout)
	defer cancel()
	if err := fwd.StartWithContext(startCtx); err != nil {
		return "", err
	}
	defer fwd.Stop()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("http://%s/rlconfig", fwd.Address()), nil)
	if err != nil {
		return "", err
	}

	// Use a bounded client instead of http.DefaultClient (no timeout); see
	// rateLimitDebugAttemptTimeout for why this must be bounded.
	httpClient := &http.Client{
		Timeout: rateLimitDebugAttemptTimeout,
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	return string(body), nil
}

// WaitForRateLimitDomainToBeLoaded polls the envoy-ratelimit service's /rlconfig debug endpoint
// until it reports a loaded config for the given rate limit domain, failing the test if it
// doesn't appear within the suite's MaxTimeToConsistency. This closes a race that
// BackendTrafficPolicyMustBeAccepted alone cannot: the k8s Accepted status only means EG's
// controller finished translating the policy, not that the ratelimit service - a separate
// component, updated via its own xDS push from EG (see internal/globalratelimit/runner) - has
// received and applied the descriptor config for this domain yet. Sending test traffic before
// that happens can look like "rate limiting isn't working" (an unmatched domain is unlimited,
// not rejected).
//
// domain must match EG's internal rate limit domain naming convention exactly - see
// RateLimitListenerDomain and RateLimitSharedDomain, which build it correctly. That's an internal
// implementation detail, not a stable public API, so this helper may need updating if that naming
// convention ever changes.
func WaitForRateLimitDomainToBeLoaded(t *testing.T, suite *suite.ConformanceTestSuite, domain string) {
	t.Helper()
	WaitForRateLimitDomainsToBeLoaded(t, suite, domain)
}

// WaitForRateLimitDomainsToBeLoaded is like WaitForRateLimitDomainToBeLoaded, but waits for all
// of the given rate limit domains to be loaded, using a single poll loop. Use this when a test
// exercises more than one domain (e.g. multiple listeners, or a mix of shared and non-shared
// rules) so that traffic doesn't start until every domain it depends on is ready.
func WaitForRateLimitDomainsToBeLoaded(t *testing.T, suite *suite.ConformanceTestSuite, domains ...string) {
	t.Helper()

	cli, err := kubernetes.NewForRestConfig(suite.RestConfig)
	require.NoErrorf(t, err, "failed to build client for envoy-ratelimit pod discovery")

	require.Eventually(t, func() bool {
		pods, err := cli.PodsForSelector("envoy-gateway-system", "app.kubernetes.io/name=envoy-ratelimit")
		if err != nil || len(pods.Items) == 0 {
			tlog.Logf(t, "failed to list envoy-ratelimit pods, retrying: %v", err)
			return false
		}

		// Every replica gets the xDS push independently (see internal/globalratelimit/runner), so
		// a domain isn't actually ready until *every* replica has loaded it, not just whichever pod
		// happens to be checked (previously always pods.Items[0]). Otherwise Envoy can send the
		// next rate-limit RPC to a replica that hasn't caught up yet, which fails open (an
		// unmatched domain is treated as unlimited) - reintroducing the same "expected 429, got
		// 200" race this helper exists to close. This matters most for profiles like
		// gateway-namespace-mode that run more than one ratelimit replica - see
		// rateLimitDeployment.replicas in test/config/envoy-gateway-config/gateway-namespace-mode.yaml.
		for i := range pods.Items {
			pod := &pods.Items[i]
			cfg, err := dumpRateLimitConfigForPod(t, suite, pod.Name)
			if err != nil {
				tlog.Logf(t, "failed to fetch envoy-ratelimit config from pod %s, retrying: %v", pod.Name, err)
				return false
			}
			tlog.Logf(t, "dump rate limit config from pod %s: %s", pod.Name, cfg)
			// Dump() emits one line per configured descriptor limit, keyed as "<domain>.<descriptor
			// path>: ...", so this substring is present only once the ratelimit service has actually
			// loaded a limit for this domain.
			for _, domain := range domains {
				if !strings.Contains(cfg, domain) {
					return false
				}
			}
		}
		return true
	}, suite.TimeoutConfig.MaxTimeToConsistency, time.Second, "envoy-ratelimit service never loaded config for domains %v on every replica", domains)
}

// WaitForDedicatedRateLimitDomainsToBeLoaded is like WaitForRateLimitDomainsToBeLoaded for the
// dedicated rate limit service of the Gateway gwNN, wherever it runs.
func WaitForDedicatedRateLimitDomainsToBeLoaded(t *testing.T, suite *suite.ConformanceTestSuite, gwNN types.NamespacedName, domains ...string) {
	t.Helper()

	cli, err := kubernetes.NewForRestConfig(suite.RestConfig)
	require.NoErrorf(t, err, "failed to build client for dedicated ratelimit pod discovery")
	selector := labels.SelectorFromSet(scope.GatewayIdentity(gwNN).Labels()).String()

	require.Eventually(t, func() bool {
		pods, err := cli.PodsForSelector("", selector)
		if err != nil || len(pods.Items) == 0 {
			tlog.Logf(t, "failed to list dedicated ratelimit pods of Gateway %s, retrying: %v", gwNN, err)
			return false
		}
		for i := range pods.Items {
			pod := &pods.Items[i]
			cfg, err := dumpRateLimitConfigForPodInNamespace(t, suite, pod.Namespace, pod.Name)
			if err != nil {
				tlog.Logf(t, "failed to fetch dedicated ratelimit config from pod %s/%s, retrying: %v", pod.Namespace, pod.Name, err)
				return false
			}
			for _, domain := range domains {
				if !strings.Contains(cfg, domain) {
					return false
				}
			}
		}
		return true
	}, suite.TimeoutConfig.MaxTimeToConsistency, time.Second, "dedicated ratelimit service of Gateway %s never loaded config for domains %v on every replica", gwNN, domains)
}

// RateLimitListenerDomain returns the rate limit domain name EG assigns to a non-shared
// (rule's "shared" field false or unset) global rate limit rule that applies to the given
// listener - see irListenerName in internal/gatewayapi/helpers.go. This is the domain used
// whether the policy directly targets that Gateway or targets an HTTPRoute attached to it, since
// non-shared rules are always keyed by listener rather than by policy.
func RateLimitListenerDomain(gwNN types.NamespacedName, listenerName string) string {
	return fmt.Sprintf("%s/%s/%s.", gwNN.Namespace, gwNN.Name, listenerName)
}

// RateLimitSharedDomain returns the rate limit domain name EG assigns to a "shared: true" global
// rate limit rule defined by the given BackendTrafficPolicy - see stripRuleIndexSuffix in
// internal/xds/translator/ratelimit.go. Unlike non-shared rules, all shared rules on the same
// policy collapse onto this one domain regardless of which listener(s) or route(s) they end up
// applying to.
func RateLimitSharedDomain(policyNN types.NamespacedName) string {
	return fmt.Sprintf("%s/%s.", policyNN.Namespace, policyNN.Name)
}

func buildLokiQuery(keyValues map[string]string, match string) string {
	qParams := make([]string, 0, len(keyValues))
	for k, v := range keyValues {
		qParams = append(qParams, fmt.Sprintf("%s=\"%s\"", k, v))
	}

	q := "{" + strings.Join(qParams, ",") + "}"
	if match != "" {
		q = q + "|~\"" + match + "\""
	}

	return q
}

func queryLoki(t *testing.T, c client.Client, keyValues map[string]string, match string) (*LokiQueryResponse, string, error) {
	svc := corev1.Service{}
	if err := c.Get(context.Background(), types.NamespacedName{
		Namespace: "monitoring",
		Name:      "loki",
	}, &svc); err != nil {
		return nil, "", err
	}
	lokiHost := ""
	for _, ing := range svc.Status.LoadBalancer.Ingress {
		if ing.IP != "" {
			lokiHost = ing.IP
			break
		}
	}

	q := buildLokiQuery(keyValues, match)
	params := url.Values{}
	params.Add("query", q)
	params.Add("start", fmt.Sprintf("%d", time.Now().Add(-10*time.Minute).Unix())) // query logs from last 10 minutes
	lokiQueryURL := fmt.Sprintf("http://%s/loki/api/v1/query_range?%s", net.JoinHostPort(lokiHost, "3100"), params.Encode())
	res, err := http.DefaultClient.Get(lokiQueryURL)
	if err != nil {
		return nil, q, err
	}
	defer func() {
		_ = res.Body.Close()
	}()
	tlog.Logf(t, "get response from loki, query=%s, status=%s", q, res.Status)

	b, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, q, err
	}

	lokiResponse := &LokiQueryResponse{}
	if err := json.Unmarshal(b, lokiResponse); err != nil {
		return nil, q, err
	}

	return lokiResponse, q, nil
}

// QueryLogCountFromLoki queries log count from loki
func QueryLogCountFromLoki(t *testing.T, c client.Client, keyValues map[string]string, match string) (int, error) {
	lokiResponse, q, err := queryLoki(t, c, keyValues, match)
	if err != nil {
		return -1, err
	}

	if len(lokiResponse.Data.Result) == 0 {
		return 0, nil
	}

	total := 0
	for _, res := range lokiResponse.Data.Result {
		total += len(res.Values)
	}
	tlog.Logf(t, "get response from loki, query=%s, total=%d", q, total)
	return total, nil
}

// QueryLogLinesFromLoki queries matching log lines from loki.
func QueryLogLinesFromLoki(t *testing.T, c client.Client, keyValues map[string]string, match string) ([]string, error) {
	lokiResponse, _, err := queryLoki(t, c, keyValues, match)
	if err != nil {
		return nil, err
	}

	lines := make([]string, 0)
	for _, res := range lokiResponse.Data.Result {
		for _, value := range res.Values {
			pair, ok := value.([]interface{})
			if !ok || len(pair) < 2 {
				continue
			}

			line, ok := pair[1].(string)
			if !ok {
				continue
			}
			lines = append(lines, line)
		}
	}

	return lines, nil
}

type LokiQueryResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric interface{}
			Values []interface{} `json:"values"`
		}
	}
}

// CollectAndDump collects and dumps the cluster data for troubleshooting and log.
// This function should be call within t.Cleanup.
func CollectAndDump(t *testing.T, rest *rest.Config) {
	dumpedNamespaces := []string{"envoy-gateway-system"}
	if IsGatewayNamespaceMode() {
		dumpedNamespaces = append(dumpedNamespaces, ConformanceInfraNamespace)
	}

	runCollectAndDump(t, rest,
		tb.WithCollectedNamespaces(dumpedNamespaces),
	)
}

func runCollectAndDump(t *testing.T, rest *rest.Config, opts ...tb.CollectOption) {
	artifactsDir := os.Getenv("E2E_ARTIFACTS_DIR")
	if artifactsDir == "" {
		artifactsDir = "artifacts/e2e"
	}

	root := filepath.Clean(artifactsDir)
	basename := fmt.Sprintf("%s-%s", t.Name(), time.Now().Format("2006-01-02T15_04_05"))
	bundlePath := filepath.Join(root, strings.TrimSuffix(basename, ".tar.gz"))
	// Guard against t.Name() escaping the artifacts root (e.g. via "..") before
	// it reaches the filesystem sink below.
	if bundlePath != root && !strings.HasPrefix(bundlePath, root+string(os.PathSeparator)) {
		tlog.Logf(t, "refusing to create e2e artifacts directory outside of %s: %s", root, bundlePath)
		return
	}

	// bundlePath is validated above to stay within root
	if err := os.MkdirAll(bundlePath, 0o755); err != nil { // nolint:gosec
		tlog.Logf(t, "failed to create e2e artifacts directory %s: %v", bundlePath, err)
	} else {
		opts = append(opts, tb.WithBundlePath(bundlePath))
	}

	tlog.Logf(t, "creating e2e artifacts directory %s", bundlePath)
	// Collection runs from t.Cleanup (see e2e.Hook), and t.Context() is canceled just before
	// cleanup functions run, so it must not be used here: the pod log collector would fail
	// with "context canceled".
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := tb.CollectResult(ctx, rest, opts...); err != nil {
		tlog.Logf(t, "failed to collect all data: %v", err)
	}
}

func GetService(c client.Client, nn types.NamespacedName) (*corev1.Service, error) {
	svc := &corev1.Service{}
	if err := c.Get(context.Background(), nn, svc); err != nil {
		return nil, err
	}
	return svc, nil
}

func CreateBackend(c client.Client, nn types.NamespacedName, clusterIP string, port int32) error {
	backend := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: nn.Namespace,
			Name:      nn.Name,
		},
		Spec: egv1a1.BackendSpec{
			Endpoints: []egv1a1.BackendEndpoint{
				{
					IP: &egv1a1.IPEndpoint{
						Address: clusterIP,
						Port:    port,
					},
				},
			},
		},
	}
	return c.Create(context.TODO(), backend)
}

func DeleteBackend(c client.Client, nn types.NamespacedName) error {
	backend := &egv1a1.Backend{}
	if err := c.Get(context.Background(), nn, backend); err != nil {
		return err
	}
	return c.Delete(context.Background(), backend)
}

func ContentEncoding(compressorType egv1a1.CompressorType) string {
	var encoding string
	switch compressorType {
	case egv1a1.BrotliCompressorType:
		encoding = "br"
	case egv1a1.GzipCompressorType:
		encoding = "gzip"
	case egv1a1.ZstdCompressorType:
		encoding = "zstd"
	}

	return encoding
}

func ExpectEnvoyProxyDeploymentCount(t *testing.T, suite *suite.ConformanceTestSuite, gwNN types.NamespacedName, expectedNs string, expectedCount int) {
	err := wait.PollUntilContextTimeout(context.TODO(), time.Second, suite.TimeoutConfig.DeleteTimeout, true, func(ctx context.Context) (bool, error) {
		deploys := &appsv1.DeploymentList{}
		err := suite.Client.List(ctx, deploys, &client.ListOptions{
			Namespace: expectedNs,
			LabelSelector: labels.SelectorFromSet(map[string]string{
				"app.kubernetes.io/managed-by":                   "envoy-gateway",
				"app.kubernetes.io/name":                         "envoy",
				"gateway.envoyproxy.io/owning-gateway-name":      gwNN.Name,
				"gateway.envoyproxy.io/owning-gateway-namespace": gwNN.Namespace,
			}),
		})
		if err != nil {
			return false, err
		}

		return len(deploys.Items) == expectedCount, err
	})
	if err != nil {
		t.Fatalf("Failed to check Deployment count(%d) for the Gateway: %v", expectedCount, err)
	}
}

func ExpectEnvoyProxyHPACount(t *testing.T, suite *suite.ConformanceTestSuite, gwNN types.NamespacedName, expectedNs string, expectedCount int) {
	err := wait.PollUntilContextTimeout(context.TODO(), time.Second, suite.TimeoutConfig.DeleteTimeout, true, func(ctx context.Context) (bool, error) {
		hpa := &autoscalingv2.HorizontalPodAutoscalerList{}
		err := suite.Client.List(ctx, hpa, &client.ListOptions{
			Namespace: expectedNs,
			LabelSelector: labels.SelectorFromSet(map[string]string{
				"gateway.envoyproxy.io/owning-gateway-name":      gwNN.Name,
				"gateway.envoyproxy.io/owning-gateway-namespace": gwNN.Namespace,
			}),
		})
		if err != nil {
			return false, err
		}

		return len(hpa.Items) == 1, err
	})
	if err != nil {
		t.Fatalf("Failed to check HPA count(%d) for the Gateway: %v", expectedCount, err)
	}
}

func IsGatewayNamespaceMode() bool {
	return DeployProfile == "gateway-namespace-mode"
}

func IsRemoteInfraMode() bool {
	return DeployProfile == "remote-infra-mode"
}

func UseStandardChannel() bool {
	return os.Getenv("E2E_GATEWAY_API_CHANNEL") == "standard"
}

// TODO(zhaohuabing) remove this after the feature flag is removed.
func XDSNameSchemeV2() bool {
	return DeployProfile == "xds-name-scheme-v2"
}

func MergeBackendsEnabled() bool {
	return DeployProfile == "merge-backends"
}

func GetGatewayResourceNamespace() string {
	if IsGatewayNamespaceMode() {
		return "gateway-conformance-infra"
	}
	return "envoy-gateway-system"
}

func ExpectRequestTimeout(t *testing.T, suite *suite.ConformanceTestSuite, gwAddr, path, query string, exceptedStatusCode int) {
	// Use raw http request to avoid chunked
	req := &http.Request{
		Method: "GET",
		URL:    &url.URL{Scheme: "http", Host: gwAddr, Path: path, RawQuery: query},
	}

	httpClient := &http.Client{
		Timeout: 10 * time.Second,
	}
	httputils.AwaitConvergence(t, suite.TimeoutConfig,
		func(elapsed time.Duration) bool {
			resp, err := httpClient.Do(req)
			if err != nil {
				panic(err)
			}
			defer func() {
				_ = resp.Body.Close()
			}()

			// return 504 instead of 400 when request timeout.
			// https://github.com/envoyproxy/envoy/blob/56021dbfb10b53c6d08ed6fc811e1ff4c9ac41fd/source/common/http/utility.cc#L1409
			if exceptedStatusCode == resp.StatusCode {
				return true
			}

			tlog.Logf(t, "%s%s response status code: %d after %v", gwAddr, path, resp.StatusCode, elapsed)
			return false
		})
}

// TODO: remove this when the min version EG supported is v1.33
func EnabledClusterTrustBundle() bool {
	return enabledClusterTrustBundle == "true"
}

// isDialError reports whether err happened while opening the TCP connection
// (for example "no route to host" or "connection refused"), as opposed to
// after the connection was open, such as during the TLS handshake.
func isDialError(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// dialUntilConnected calls dial until it no longer fails with a dial error, and
// returns the result of the last call. Use it for checks against a Gateway that
// was just created: its LoadBalancer IP can be unreachable for a few seconds, and
// a dial error then says nothing about whether a policy allows or rejects the
// connection. It fails the test if the Gateway is still unreachable after a minute.
func dialUntilConnected[C net.Conn](t *testing.T, dial func() (C, error)) (C, error) {
	t.Helper()

	var (
		conn C
		err  error
	)
	pollErr := wait.PollUntilContextTimeout(t.Context(), time.Second, time.Minute, true, func(context.Context) (bool, error) {
		conn, err = dial()
		if err != nil && isDialError(err) {
			tlog.Logf(t, "gateway not reachable yet, retrying: %v", err)
			return false, nil
		}
		return true, nil
	})
	if pollErr != nil {
		t.Fatalf("gateway never became reachable: %v (last error: %v)", pollErr, err)
	}
	return conn, err
}

// TLS alert descriptions, as crypto/tls prints them. crypto/tls does not export
// its alert type, so isTLSAlert matches an alert by this text.
const (
	tlsAlertProtocolVersion  = "protocol version not supported"
	tlsAlertHandshakeFailure = "handshake failure"
)

// isTLSAlert reports whether err is the given TLS alert sent by the server. Use it
// for checks that expect the server to reject a handshake: other errors, such as a
// handshake timeout or a reset connection, do not show that a policy was enforced.
func isTLSAlert(err error, alert string) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "remote error" &&
		strings.Contains(opErr.Err.Error(), alert)
}
