// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"embed"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"github.com/envoyproxy/go-control-plane/pkg/cache/types"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	ratelimitv3 "github.com/envoyproxy/go-control-plane/ratelimit/config/ratelimit/v3"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/testing/protocmp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/yaml"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/endpoint"
	"github.com/envoyproxy/gateway/internal/extension/registry"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils/field"
	"github.com/envoyproxy/gateway/internal/utils/file"
	"github.com/envoyproxy/gateway/internal/utils/test"
	xtypes "github.com/envoyproxy/gateway/internal/xds/types"
	"github.com/envoyproxy/gateway/internal/xds/utils"
)

var (
	//go:embed testdata/out/*
	outFiles embed.FS
	//go:embed testdata/in/*
	inFiles embed.FS
)

type testFileConfig struct {
	requireEnvoyPatchPolicies bool
	dnsDomain                 string
	errMsg                    string
	runtimeFlags              *egv1a1.RuntimeFlags
	endpointContexts          []string
	// endpointUpdateSkipped expects the test's fast endpoint update to change nothing.
	endpointUpdateSkipped bool
}

type rateLimitOutput struct {
	RouteName          string                          `json:"routeName" yaml:"routeName"`
	RateLimitsByDomain map[string][]*routev3.RateLimit `json:"rateLimitsByDomain" yaml:"rateLimitsByDomain"`
}

func TestTranslateXds(t *testing.T) {
	testConfigs := map[string]testFileConfig{
		"endpoint-fast-path": {
			runtimeFlags:     &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EndpointFastPath}},
			endpointContexts: []string{"orders"},
		},
		"endpoint-fast-path-patched": {
			runtimeFlags: &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EndpointFastPath}},
		},
		"endpoint-fast-path-patch-unchanged": {
			runtimeFlags: &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EndpointFastPath}},
		},
		"endpoint-fast-path-port-change": {
			runtimeFlags:          &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EndpointFastPath}},
			endpointContexts:      []string{"orders"},
			endpointUpdateSkipped: true,
		},
		"endpoint-fast-path-cluster-patched": {
			runtimeFlags:     &egv1a1.RuntimeFlags{Enabled: []egv1a1.RuntimeFlag{egv1a1.EndpointFastPath}},
			endpointContexts: []string{"orders"},
		},
		"ratelimit-custom-domain": {
			dnsDomain: "example-cluster.local",
		},
		"jsonpatch": {
			requireEnvoyPatchPolicies: true,
		},
		"jsonpatch-with-jsonpath": {
			requireEnvoyPatchPolicies: true,
		},
		"jsonpatch-with-jsonpath-invalid": {
			requireEnvoyPatchPolicies: true,
		},
		"jsonpatch-add-op-empty-jsonpath": {
			requireEnvoyPatchPolicies: true,
		},
		"jsonpatch-missing-resource": {
			requireEnvoyPatchPolicies: true,
		},
		"jsonpatch-invalid-patch": {
			requireEnvoyPatchPolicies: true,
		},
		"jsonpatch-add-op-without-value": {
			requireEnvoyPatchPolicies: true,
		},
		"jsonpatch-move-op-with-value": {
			requireEnvoyPatchPolicies: true,
		},
		"http-route-invalid": {
			errMsg: "validation failed for xds resource",
		},
		"tcp-route-invalid": {
			errMsg: "validation failed for xds resource",
		},
		"tcp-route-invalid-endpoint": {
			errMsg: "validation failed for xds resource",
		},
		"udp-route-invalid": {
			errMsg: "validation failed for xds resource",
		},
		"jsonpatch-invalid": {
			errMsg: "validation failed for xds resource",
		},
		"jsonpatch-invalid-listener": {
			errMsg: "validation failed for xds resource",
		},
		"accesslog-invalid": {
			errMsg: "validation failed for xds resource",
		},
		"accesslog-without-format": {
			errMsg: "text.Format is nil",
		},
		"tracing-invalid": {
			errMsg: "validation failed for xds resource",
		},
		"tracing-unknown-provider-type": {
			errMsg: "unknown tracing provider type: AwesomeTelemetry",
		},
		"xds-name-scheme-v2": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Enabled: []egv1a1.RuntimeFlag{egv1a1.XDSNameSchemeV2},
			},
		},
		"ratelimit-global-shared-multiple-listeners-xds-name-scheme-v2": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Enabled: []egv1a1.RuntimeFlag{egv1a1.XDSNameSchemeV2},
			},
		},
		"http1-listener-settings-ctp-client-scope": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Enabled: []egv1a1.RuntimeFlag{egv1a1.ApplyClientTrafficPolicyHTTP1SettingsToClientsOnly},
			},
		},

		"http-route-with-tls-system-truststore-per-resource-secret": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Enabled: []egv1a1.RuntimeFlag{egv1a1.PerResourceSystemCASecret},
			},
		},
		"http-route-multiple-system-truststore-per-resource-secret": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Enabled: []egv1a1.RuntimeFlag{egv1a1.PerResourceSystemCASecret},
			},
		},
		"http-route-dynamic-resolver-targets-disabled": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Disabled: []egv1a1.RuntimeFlag{egv1a1.DynamicResolverProtection},
			},
		},
		"http-route-dynamic-resolver-internal-targets": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Disabled: []egv1a1.RuntimeFlag{egv1a1.DynamicResolverProtection},
				Enabled:  []egv1a1.RuntimeFlag{egv1a1.DynamicResolverInternalProtection},
			},
		},
		"http-route-dynamic-resolver-all-targets": {
			runtimeFlags: &egv1a1.RuntimeFlags{
				Enabled: []egv1a1.RuntimeFlag{egv1a1.DynamicResolverInternalProtection},
			},
		},
		"jsonpatch-system-truststore-enforcement": {
			requireEnvoyPatchPolicies: true,
		},
	}

	inputFiles, err := filepath.Glob(filepath.Join("testdata", "in", "xds-ir", "*.yaml"))
	require.NoError(t, err)
	keep := make(sets.Set[string])

	for _, inputFile := range inputFiles {
		inputFileName := testName(inputFile)
		t.Run(inputFileName, func(t *testing.T) {
			cfg, ok := testConfigs[inputFileName]
			if !ok {
				cfg = testFileConfig{
					requireEnvoyPatchPolicies: false,
					dnsDomain:                 "",
					errMsg:                    "",
				}
			}

			dnsDomain := cfg.dnsDomain
			if len(dnsDomain) == 0 {
				dnsDomain = "cluster.local"
			}

			x := requireXdsIRFromInputTestData(t, inputFile)
			tr := &Translator{
				ControllerNamespace: "envoy-gateway-system",
				GlobalRateLimit: &GlobalRateLimitSettings{
					ServiceURL: ratelimit.GetServiceURL("envoy-gateway-system", dnsDomain),
				},
				FilterOrder:  x.FilterOrder,
				RuntimeFlags: cfg.runtimeFlags,
			}
			tCtx, err := tr.Translate(t.Context(), x)
			if strings.HasPrefix(inputFileName, "endpoint-fast-path") {
				require.NoError(t, err)
				require.ElementsMatch(t, cfg.endpointContexts, slices.Collect(maps.Keys(tCtx.EndpointContexts)))
				updates := map[ir.ServiceKey]*endpoint.BackendEndpoints{
					{Kind: "Service", Namespace: "default", Name: "orders"}: {
						Backend:  ir.ServiceKey{Kind: "Service", Namespace: "default", Name: "orders"},
						Revision: 2,
						EndpointsByPort: map[endpoint.Port][]*ir.DestinationEndpoint{
							{Name: "http", Protocol: "TCP"}: {{Host: "10.0.0.2", Port: 8080, Draining: true, Zone: new("zone-b")}},
						},
					},
				}
				_, replacements, err := ApplyEndpointUpdates(tCtx.EndpointContexts, maps.Keys(tCtx.EndpointContexts), updates)
				require.NoError(t, err)
				if cfg.endpointUpdateSkipped {
					require.Empty(t, replacements)
				}
				for i, value := range tCtx.XdsResources[resourcev3.EndpointType] {
					name := value.(*endpointv3.ClusterLoadAssignment).ClusterName
					if replacement := replacements[name]; replacement != nil {
						tCtx.XdsResources[resourcev3.EndpointType][i] = replacement
					}
				}
				if len(replacements) != 0 {
					// Compare with the same input through a complete translation, so
					// refresh cannot silently discard locality metadata or other settings.
					nextIR := x.DeepCopy()
					setting := nextIR.HTTP[0].Routes[0].Destination.Settings[0]
					setting.Endpoints = updates[setting.EndpointSource.Service].EndpointsByPort[endpoint.Port{Name: "http", Protocol: "TCP"}]
					full, err := tr.Translate(t.Context(), nextIR)
					require.NoError(t, err)
					require.Empty(t, cmp.Diff(full.XdsResources[resourcev3.EndpointType], tCtx.XdsResources[resourcev3.EndpointType], protocmp.Transform()))
				}
			}

			// Handle EnvoyPatchPolicy statuses first, even if there are errors
			// because errors are captured in the policy status conditions
			if cfg.requireEnvoyPatchPolicies {
				got := tCtx.EnvoyPatchPolicyStatuses
				for _, e := range got {
					require.NoError(t, field.SetValue(e, "LastTransitionTime", metav1.NewTime(time.Time{})))
				}
				if test.OverrideTestData() {
					keep.Insert(inputFileName + ".envoypatchpolicies.yaml")
					out, err := yaml.Marshal(got)
					require.NoError(t, err)
					require.NoError(t, file.Write(string(out), filepath.Join("testdata", "out", "xds-ir", inputFileName+".envoypatchpolicies.yaml")))
				}

				in := requireTestDataOutFile(t, "xds-ir", inputFileName+".envoypatchpolicies.yaml")
				want := xtypes.EnvoyPatchPolicyStatuses{}
				require.NoError(t, yaml.Unmarshal([]byte(in), &want))
				opts := cmpopts.IgnoreFields(metav1.Condition{}, "LastTransitionTime")
				require.Empty(t, cmp.Diff(want, got, opts))
			}

			if !strings.HasSuffix(inputFileName, "partial-invalid") && len(cfg.errMsg) == 0 {
				t.Log(inputFileName)
				require.NoError(t, err)
			} else if len(cfg.errMsg) > 0 {
				require.Error(t, err)
				require.Contains(t, err.Error(), cfg.errMsg)
				return
			}

			listeners := tCtx.XdsResources[resourcev3.ListenerType]
			routes := tCtx.XdsResources[resourcev3.RouteType]
			clusters := tCtx.XdsResources[resourcev3.ClusterType]
			endpoints := tCtx.XdsResources[resourcev3.EndpointType]
			if test.OverrideTestData() {
				keep.Insert(inputFileName + ".listeners.yaml")
				keep.Insert(inputFileName + ".routes.yaml")
				keep.Insert(inputFileName + ".clusters.yaml")
				keep.Insert(inputFileName + ".endpoints.yaml")
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, listeners), filepath.Join("testdata", "out", "xds-ir", inputFileName+".listeners.yaml")))
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, routes), filepath.Join("testdata", "out", "xds-ir", inputFileName+".routes.yaml")))
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, clusters), filepath.Join("testdata", "out", "xds-ir", inputFileName+".clusters.yaml")))
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, endpoints), filepath.Join("testdata", "out", "xds-ir", inputFileName+".endpoints.yaml")))
			}
			require.Equal(t, requireTestDataOutFile(t, "xds-ir", inputFileName+".listeners.yaml"), requireResourcesToYAMLString(t, listeners))
			require.Equal(t, requireTestDataOutFile(t, "xds-ir", inputFileName+".routes.yaml"), requireResourcesToYAMLString(t, routes))
			require.Equal(t, requireTestDataOutFile(t, "xds-ir", inputFileName+".clusters.yaml"), requireResourcesToYAMLString(t, clusters))
			require.Equal(t, requireTestDataOutFile(t, "xds-ir", inputFileName+".endpoints.yaml"), requireResourcesToYAMLString(t, endpoints))

			secrets, ok := tCtx.XdsResources[resourcev3.SecretType]
			if ok && len(secrets) > 0 {
				if test.OverrideTestData() {
					keep.Insert(inputFileName + ".secrets.yaml")
					require.NoError(t, file.Write(requireResourcesToYAMLString(t, secrets), filepath.Join("testdata", "out", "xds-ir", inputFileName+".secrets.yaml")))
				}
				require.Equal(t, requireTestDataOutFile(t, "xds-ir", inputFileName+".secrets.yaml"), requireResourcesToYAMLString(t, secrets))
			}
		})
	}

	if test.OverrideTestData() {
		cleanupOutdatedTestData(t, filepath.Join("testdata", "out", "xds-ir"), keep)
	}
}

func cleanupOutdatedTestData(t *testing.T, dir string, keep sets.Set[string]) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if filepath.Ext(name) != ".yaml" {
			continue
		}
		if _, ok := keep[name]; ok {
			continue
		}
		require.NoError(t, os.Remove(filepath.Join(dir, name)))
	}
}

func TestTranslateRateLimitConfig(t *testing.T) {
	inputFiles, err := filepath.Glob(filepath.Join("testdata", "in", "ratelimit-config", "*.yaml"))
	require.NoError(t, err)

	for _, inputFile := range inputFiles {
		inputFileName := testName(inputFile)
		t.Run(inputFileName, func(t *testing.T) {
			// Get listeners from the test data
			listeners := requireXdsIRListenersFromInputTestData(t, inputFile)

			// Call BuildRateLimitServiceConfig with the list of listeners
			configs := BuildRateLimitServiceConfig(listeners)

			if test.OverrideTestData() {
				require.NoError(t, file.Write(requireRateLimitConfigsToYAMLString(t, configs), filepath.Join("testdata", "out", "ratelimit-config", inputFileName+".yaml")))
			}
			require.Equal(t, requireTestDataOutFile(t, "ratelimit-config", inputFileName+".yaml"), requireRateLimitConfigsToYAMLString(t, configs))
		})
	}
}

func TestBuildRouteRateLimits(t *testing.T) {
	inputFiles, err := filepath.Glob(filepath.Join("testdata", "in", "ratelimit-config", "*.yaml"))
	require.NoError(t, err)

	for _, inputFile := range inputFiles {
		inputFileName := testName(inputFile)
		t.Run(inputFileName, func(t *testing.T) {
			// Get listeners from the test data
			listeners := requireXdsIRListenersFromInputTestData(t, inputFile)

			var outputs []rateLimitOutput

			// Process each route to get rate limit actions
			for _, listener := range listeners {
				for _, route := range listener.Routes {
					output := rateLimitOutput{
						RouteName:          route.Name,
						RateLimitsByDomain: buildRouteRateLimits(listener.Name, route),
					}
					outputs = append(outputs, output)
				}
			}
			if test.OverrideTestData() {
				require.NoError(t, file.Write(requireRouteRateLimitsToYAMLString(t, outputs), filepath.Join("testdata", "out", "ratelimit-config", inputFileName+".routes.yaml")))
			}
			require.Equal(t, requireTestDataOutFile(t, "ratelimit-config", inputFileName+".routes.yaml"), requireRouteRateLimitsToYAMLString(t, outputs))
		})
	}
}

// Simulate various extension server hooks and ensure that the translator returns the original resources
// when configured to failOpen
func TestTranslateXdsWithExtensionErrorsWhenFailOpen(t *testing.T) {
	testConfigs := map[string]testFileConfig{
		"http-route-extension-route-error":                 {},
		"http-route-extension-virtualhost-error":           {},
		"http-route-extension-listener-error":              {},
		"http-route-extension-translate-error":             {},
		"multiple-listeners-same-port-error":               {},
		"http-route-custom-backend":                        {},
		"http-route-custom-backends-multiple":              {},
		"http-route-custom-backends-partial":               {},
		"http-route-custom-backend-error":                  {},
		"http-route-custom-backend-multiple-backend-error": {},
	}

	inputFiles, err := filepath.Glob(filepath.Join("testdata", "in", "extension-xds-ir", "*.yaml"))
	require.NoError(t, err)

	for _, inputFile := range inputFiles {
		inputFileName := testName(inputFile)
		t.Run(inputFileName, func(t *testing.T) {
			cfg, ok := testConfigs[inputFileName]
			if !ok {
				cfg = testFileConfig{}
			}

			// Testdata for the extension tests is similar to the ir test data
			// New directory is just to keep them separate and easy to understand
			x := requireXdsIRFromInputTestData(t, inputFile)
			tr := &Translator{
				ProxyInfraName:      "team-a/web",
				ProxyInfraNamespace: "envoy-gateway-system",
				GlobalRateLimit: &GlobalRateLimitSettings{
					ServiceURL: ratelimit.GetServiceURL("envoy-gateway-system", "cluster.local"),
				},
			}
			ext := egv1a1.ExtensionManager{
				FailOpen: true,
				Resources: []egv1a1.GroupVersionKind{
					{
						Group:   "foo.example.io",
						Version: "v1alpha1",
						Kind:    "examplefilter",
					},
				},
				BackendResources: []egv1a1.GroupVersionKind{
					{
						Group:   "inference.networking.x-k8s.io",
						Version: "v1alpha2",
						Kind:    "InferencePool",
					},
				},
				PolicyResources: []egv1a1.GroupVersionKind{
					{
						Group:   "bar.example.io",
						Version: "v1alpha1",
						Kind:    "ExtensionPolicy",
					},
					{
						Group:   "foo.example.io",
						Version: "v1alpha1",
						Kind:    "Bar",
					},
					{
						Group:   "security.example.io",
						Version: "v1alpha1",
						Kind:    "ExampleExtPolicy",
					},
				},
				SecretResources: []egv1a1.GroupVersionKind{
					{Group: "cert.example.io", Version: "v1alpha1", Kind: "ExampleCertificate"},
				},
				Hooks: &egv1a1.ExtensionHooks{
					XDSTranslator: &egv1a1.XDSTranslatorHooks{
						Post: []egv1a1.XDSTranslatorHook{
							egv1a1.XDSCluster,
							egv1a1.XDSRoute,
							egv1a1.XDSVirtualHost,
							egv1a1.XDSHTTPListener,
							egv1a1.XDSCluster,
							egv1a1.XDSEndpoints,
							egv1a1.XDSTranslation,
							egv1a1.XDSSecret,
						},
						// Enable listeners and routes for PostTranslateModifyHook for these tests
						Translation: &egv1a1.TranslationConfig{
							Listener: &egv1a1.ListenerTranslationConfig{
								IncludeAll: new(true),
							},
							Route: &egv1a1.RouteTranslationConfig{
								IncludeAll: new(true),
							},
						},
					},
				},
			}

			extMgr, closeFunc, err := registry.NewInMemoryManager(&ext, &testingExtensionServer{})
			require.NoError(t, err)
			defer closeFunc()
			tr.ExtensionManager = &extMgr

			tCtx, err := tr.Translate(t.Context(), x)
			if len(cfg.errMsg) > 0 {
				require.EqualError(t, err, cfg.errMsg)
			} else {
				require.NoError(t, err)
			}
			listeners := tCtx.XdsResources[resourcev3.ListenerType]
			routes := tCtx.XdsResources[resourcev3.RouteType]
			clusters := tCtx.XdsResources[resourcev3.ClusterType]
			endpoints := tCtx.XdsResources[resourcev3.EndpointType]
			if test.OverrideTestData() {
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, listeners), filepath.Join("testdata", "out", "extension-xds-ir", inputFileName+".listeners.yaml")))
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, routes), filepath.Join("testdata", "out", "extension-xds-ir", inputFileName+".routes.yaml")))
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, clusters), filepath.Join("testdata", "out", "extension-xds-ir", inputFileName+".clusters.yaml")))
				require.NoError(t, file.Write(requireResourcesToYAMLString(t, endpoints), filepath.Join("testdata", "out", "extension-xds-ir", inputFileName+".endpoints.yaml")))
			}
			require.Equal(t, requireTestDataOutFile(t, "extension-xds-ir", inputFileName+".listeners.yaml"), requireResourcesToYAMLString(t, listeners))
			require.Equal(t, requireTestDataOutFile(t, "extension-xds-ir", inputFileName+".routes.yaml"), requireResourcesToYAMLString(t, routes))
			require.Equal(t, requireTestDataOutFile(t, "extension-xds-ir", inputFileName+".clusters.yaml"), requireResourcesToYAMLString(t, clusters))
			require.Equal(t, requireTestDataOutFile(t, "extension-xds-ir", inputFileName+".endpoints.yaml"), requireResourcesToYAMLString(t, endpoints))

			secrets, ok := tCtx.XdsResources[resourcev3.SecretType]
			if ok {
				if test.OverrideTestData() {
					require.NoError(t, file.Write(requireResourcesToYAMLString(t, secrets), filepath.Join("testdata", "out", "extension-xds-ir", inputFileName+".secrets.yaml")))
				}
				require.Equal(t, requireTestDataOutFile(t, "extension-xds-ir", inputFileName+".secrets.yaml"), requireResourcesToYAMLString(t, secrets))
			}
		})
	}
}

// Simulate various extension server hooks and ensure that the translator returns an error
// when configured with to not fail open.
func TestTranslateXdsWithExtensionErrorsWhenFailClosed(t *testing.T) {
	testConfigs := map[string]testFileConfig{
		"http-route-extension-route-error": {
			errMsg: "rpc error: code = Unknown desc = route hook resource error",
		},
		"http-route-extension-virtualhost-error": {
			errMsg: "rpc error: code = Unknown desc = extension post xds virtual host hook error",
		},
		"http-route-extension-listener-error": {
			errMsg: "rpc error: code = Unknown desc = extension post xds listener hook error",
		},
		"http-route-extension-translate-error": {
			errMsg: "rpc error: code = Unknown desc = cluster hook resource error: fail-close-error",
		},
		"multiple-listeners-same-port-error": {
			errMsg: "rpc error: code = Unknown desc = simulate error when there is no default filter chain in the original resources",
		},
		"extensionpolicy-extension-server-error": {
			errMsg: "rpc error: code = Unknown desc = invalid extension policy : ext-server-policy-invalid-test",
		},
		"http-route-custom-backend-error": {
			errMsg: "rpc error: code = Unknown desc = inference pool target port number is 0",
		},
		"http-route-custom-backend-multiple-backend-error": {
			errMsg: "rpc error: code = Unknown desc = inference pool only support one per rule",
		},
	}

	inputFiles, err := filepath.Glob(filepath.Join("testdata", "in", "extension-xds-ir", "*-error.yaml"))
	require.NoError(t, err)

	for _, inputFile := range inputFiles {
		inputFileName := testName(inputFile)
		t.Run(inputFileName, func(t *testing.T) {
			cfg, ok := testConfigs[inputFileName]
			if !ok {
				cfg = testFileConfig{}
			}

			// Testdata for the extension tests is similar to the ir test data
			// New directory is just to keep them separate and easy to understand
			x := requireXdsIRFromInputTestData(t, inputFile)
			tr := &Translator{
				GlobalRateLimit: &GlobalRateLimitSettings{
					ServiceURL: ratelimit.GetServiceURL("envoy-gateway-system", "cluster.local"),
				},
			}
			ext := egv1a1.ExtensionManager{
				FailOpen: false,
				Resources: []egv1a1.GroupVersionKind{
					{
						Group:   "foo.example.io",
						Version: "v1alpha1",
						Kind:    "examplefilter",
					},
				},
				BackendResources: []egv1a1.GroupVersionKind{
					{
						Group:   "inference.networking.x-k8s.io",
						Version: "v1alpha2",
						Kind:    "InferencePool",
					},
				},
				PolicyResources: []egv1a1.GroupVersionKind{
					{
						Group:   "bar.example.io",
						Version: "v1alpha1",
						Kind:    "ExtensionPolicy",
					},
					{
						Group:   "foo.example.io",
						Version: "v1alpha1",
						Kind:    "Bar",
					},
					{
						Group:   "security.example.io",
						Version: "v1alpha1",
						Kind:    "ExampleExtPolicy",
					},
				},
				SecretResources: []egv1a1.GroupVersionKind{
					{Group: "cert.example.io", Version: "v1alpha1", Kind: "ExampleCertificate"},
				},
				Hooks: &egv1a1.ExtensionHooks{
					XDSTranslator: &egv1a1.XDSTranslatorHooks{
						Post: []egv1a1.XDSTranslatorHook{
							egv1a1.XDSCluster,
							egv1a1.XDSRoute,
							egv1a1.XDSVirtualHost,
							egv1a1.XDSHTTPListener,
							egv1a1.XDSEndpoints,
							egv1a1.XDSTranslation,
							egv1a1.XDSSecret,
						},
						// Enable listeners and routes for PostTranslateModifyHook for these tests
						Translation: &egv1a1.TranslationConfig{
							Listener: &egv1a1.ListenerTranslationConfig{
								IncludeAll: new(true),
							},
							Route: &egv1a1.RouteTranslationConfig{
								IncludeAll: new(true),
							},
						},
					},
				},
			}

			extMgr, closeFunc, err := registry.NewInMemoryManager(&ext, &testingExtensionServer{})
			require.NoError(t, err)
			defer closeFunc()
			tr.ExtensionManager = &extMgr

			_, err = tr.Translate(t.Context(), x)
			require.EqualError(t, err, cfg.errMsg)
		})
	}
}

// TestTranslateXdsWithCompositeExtensionErrorsWhenFailOpen routes the error-scenario
// inputs through a 1-entry CompositeManager with FailOpen=true and asserts that
// translation succeeds. This verifies that CompositeManager correctly swallows
// child errors when failOpen is configured, so the translator is unaffected.
func TestTranslateXdsWithCompositeExtensionErrorsWhenFailOpen(t *testing.T) {
	inputFiles, err := filepath.Glob(filepath.Join("testdata", "in", "extension-xds-ir", "*-error.yaml"))
	require.NoError(t, err)

	for _, inputFile := range inputFiles {
		inputFileName := testName(inputFile)
		t.Run(inputFileName, func(t *testing.T) {
			x := requireXdsIRFromInputTestData(t, inputFile)
			tr := &Translator{
				GlobalRateLimit: &GlobalRateLimitSettings{
					ServiceURL: ratelimit.GetServiceURL("envoy-gateway-system", "cluster.local"),
				},
			}
			ext := buildExtensionManagerConfig(true)

			extMgr, err := registry.NewInMemoryCompositeManager(
				[]*egv1a1.ExtensionManager{&ext},
				&testingExtensionServer{},
			)
			require.NoError(t, err)
			defer extMgr.CleanupHookConns()
			tr.ExtensionManager = &extMgr

			_, err = tr.Translate(t.Context(), x)
			require.NoError(t, err, "extension error should be swallowed when failOpen=true")
		})
	}
}

// TestTranslateXdsWithCompositeExtensionErrorsWhenFailClosed verifies that errors from
// a child manager are wrapped with the entry's name (extension "<name>": <original>)
// when propagated through the composite chain to the translator.
func TestTranslateXdsWithCompositeExtensionErrorsWhenFailClosed(t *testing.T) {
	testConfigs := map[string]testFileConfig{
		"http-route-extension-route-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = route hook resource error`,
		},
		"http-route-extension-virtualhost-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = extension post xds virtual host hook error`,
		},
		"http-route-extension-listener-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = extension post xds listener hook error`,
		},
		"http-route-extension-translate-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = cluster hook resource error: fail-close-error`,
		},
		"multiple-listeners-same-port-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = simulate error when there is no default filter chain in the original resources`,
		},
		"extensionpolicy-extension-server-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = invalid extension policy : ext-server-policy-invalid-test`,
		},
		"http-route-custom-backend-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = inference pool target port number is 0`,
		},
		"http-route-custom-backend-multiple-backend-error": {
			errMsg: `extension "ext-a": rpc error: code = Unknown desc = inference pool only support one per rule`,
		},
	}

	inputFiles, err := filepath.Glob(filepath.Join("testdata", "in", "extension-xds-ir", "*-error.yaml"))
	require.NoError(t, err)

	for _, inputFile := range inputFiles {
		inputFileName := testName(inputFile)
		t.Run(inputFileName, func(t *testing.T) {
			cfg, ok := testConfigs[inputFileName]
			if !ok {
				cfg = testFileConfig{}
			}

			x := requireXdsIRFromInputTestData(t, inputFile)
			tr := &Translator{
				GlobalRateLimit: &GlobalRateLimitSettings{
					ServiceURL: ratelimit.GetServiceURL("envoy-gateway-system", "cluster.local"),
				},
			}
			extA := buildExtensionManagerConfig(false)
			extA.Name = "ext-a"
			extB := buildExtensionManagerConfig(false)
			extB.Name = "ext-b"

			extMgr, err := registry.NewInMemoryCompositeManager(
				[]*egv1a1.ExtensionManager{&extA, &extB},
				&testingExtensionServer{},
			)
			require.NoError(t, err)
			defer extMgr.CleanupHookConns()
			tr.ExtensionManager = &extMgr

			_, err = tr.Translate(t.Context(), x)
			require.EqualError(t, err, cfg.errMsg)
		})
	}
}

// buildExtensionManagerConfig returns an ExtensionManager config that declares the
// Resources / PolicyResources / BackendResources and hooks expected by the extension
// test suite. Callers set FailOpen and (for composite entries) Name.
func buildExtensionManagerConfig(failOpen bool) egv1a1.ExtensionManager {
	return egv1a1.ExtensionManager{
		FailOpen: failOpen,
		Resources: []egv1a1.GroupVersionKind{
			{Group: "foo.example.io", Version: "v1alpha1", Kind: "examplefilter"},
		},
		BackendResources: []egv1a1.GroupVersionKind{
			{Group: "inference.networking.x-k8s.io", Version: "v1alpha2", Kind: "InferencePool"},
		},
		PolicyResources: []egv1a1.GroupVersionKind{
			{Group: "bar.example.io", Version: "v1alpha1", Kind: "ExtensionPolicy"},
			{Group: "foo.example.io", Version: "v1alpha1", Kind: "Bar"},
			{Group: "security.example.io", Version: "v1alpha1", Kind: "ExampleExtPolicy"},
		},
		SecretResources: []egv1a1.GroupVersionKind{
			{Group: "cert.example.io", Version: "v1alpha1", Kind: "ExampleCertificate"},
		},
		Hooks: &egv1a1.ExtensionHooks{
			XDSTranslator: &egv1a1.XDSTranslatorHooks{
				Post: []egv1a1.XDSTranslatorHook{
					egv1a1.XDSCluster,
					egv1a1.XDSRoute,
					egv1a1.XDSVirtualHost,
					egv1a1.XDSHTTPListener,
					egv1a1.XDSEndpoints,
					egv1a1.XDSTranslation,
					egv1a1.XDSSecret,
				},
				Translation: &egv1a1.TranslationConfig{
					Listener: &egv1a1.ListenerTranslationConfig{IncludeAll: new(true)},
					Route:    &egv1a1.RouteTranslationConfig{IncludeAll: new(true)},
				},
			},
		},
	}
}

// TestExtensionHookStatsAccumulation verifies that ExtensionStats is populated
// after Translate() when extension hooks fire. It piggybacks on the existing
// http-route-extension-filter testdata which has one route with one extensionRef,
// triggering PostRoute, PostVirtualHost, and PostHTTPListener hooks.
func TestExtensionHookStatsAccumulation(t *testing.T) {
	x := requireXdsIRFromInputTestData(t, filepath.Join("testdata", "in", "extension-xds-ir", "http-route-extension-filter.yaml"))

	ext := buildExtensionManagerConfig(false)
	extMgr, closeFunc, err := registry.NewInMemoryManager(&ext, &testingExtensionServer{})
	require.NoError(t, err)
	defer closeFunc()

	tr := &Translator{
		GlobalRateLimit: &GlobalRateLimitSettings{
			ServiceURL: ratelimit.GetServiceURL("envoy-gateway-system", "cluster.local"),
		},
		ExtensionManager: &extMgr,
	}

	_, err = tr.Translate(t.Context(), x)
	require.NoError(t, err)

	// The input has one route with one extensionRef: PostRoute fires once per route.
	require.EqualValues(t, 1, tr.ExtensionStats.RouteCallCount, "expected one PostRoute call")
	require.Positive(t, tr.ExtensionStats.RouteDuration, "PostRoute duration must be non-zero")

	// PostVirtualHost fires once per virtual host (one listener → one vhost).
	require.EqualValues(t, 1, tr.ExtensionStats.VHostCallCount, "expected one PostVHost call")
	require.Positive(t, tr.ExtensionStats.VHostDuration, "PostVHost duration must be non-zero")

	// PostHTTPListener fires once per HTTP listener.
	require.EqualValues(t, 1, tr.ExtensionStats.ListenerCallCount, "expected one PostHTTPListener call")
	require.Positive(t, tr.ExtensionStats.ListenerDuration, "PostHTTPListener duration must be non-zero")
}

func testName(inputFile string) string {
	_, fileName := filepath.Split(inputFile)
	return strings.TrimSuffix(fileName, ".yaml")
}

func requireXdsIRFromInputTestData(t *testing.T, name string) *ir.Xds {
	t.Helper()
	content, err := inFiles.ReadFile(name)
	require.NoError(t, err)
	x := &ir.Xds{}
	err = yaml.Unmarshal(content, x, yaml.DisallowUnknownFields)
	require.NoError(t, err)
	return x
}

func requireXdsIRListenersFromInputTestData(t *testing.T, name string) []*ir.HTTPListener {
	t.Helper()
	content, err := inFiles.ReadFile(name)
	require.NoError(t, err)

	// Try to unmarshal as a list of listeners first (new format)
	xdsIR := struct {
		HTTP []*ir.HTTPListener `yaml:"http"`
	}{}

	err = yaml.Unmarshal(content, &xdsIR)
	if err == nil && len(xdsIR.HTTP) > 0 {
		// Return the list of listeners
		return xdsIR.HTTP
	}

	// Fall back to the old format (single listener)
	listener := &ir.HTTPListener{}
	err = yaml.Unmarshal(content, listener)
	require.NoError(t, err)
	return []*ir.HTTPListener{listener}
}

func requireTestDataOutFile(t *testing.T, name ...string) string {
	t.Helper()
	elems := append([]string{"testdata", "out"}, name...)
	path := filepath.Join(elems...)

	content, err := outFiles.ReadFile(path)
	// read from FS if overriding, and file does not exist in go embed
	if err != nil && test.OverrideTestData() && strings.Contains(err.Error(), "file does not exist") {
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(content)
	}
	require.NoError(t, err)
	return string(content)
}

func requireRateLimitConfigsToYAMLString(t *testing.T, configs []*ratelimitv3.RateLimitConfig) string {
	if len(configs) == 0 {
		return ""
	}

	// Sort configs by domain to ensure consistent output regardless of map iteration order
	sort.Slice(configs, func(i, j int) bool {
		return configs[i].Domain < configs[j].Domain
	})

	var result string
	for i, config := range configs {
		str, err := GetRateLimitServiceConfigStr(config)
		require.NoError(t, err)

		if i > 0 {
			result += "---\n"
		}
		result += str
	}
	return result
}

func requireRouteRateLimitsToYAMLString(t *testing.T, rlOutputs []rateLimitOutput) string {
	if len(rlOutputs) == 0 {
		return ""
	}

	results := make([]string, 0, len(rlOutputs))
	for _, output := range rlOutputs {
		jsonBytes, err := json.Marshal(output)
		require.NoError(t, err)
		yamlBytes, err := yaml.JSONToYAML(jsonBytes)
		require.NoError(t, err)

		results = append(results, string(yamlBytes))
	}

	return strings.Join(results, "---\n")
}

func requireResourcesToYAMLString(t *testing.T, resources []types.Resource) string {
	jsonBytes, err := utils.MarshalResourcesToJSON(resources)
	require.NoError(t, err)
	data, err := yaml.JSONToYAML(jsonBytes)
	require.NoError(t, err)
	return test.NormalizeCertPath(string(data))
}
