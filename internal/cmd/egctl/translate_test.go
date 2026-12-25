// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package egctl

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/envoyproxy/gateway/internal/utils/field"
	"github.com/envoyproxy/gateway/internal/utils/file"
	"github.com/envoyproxy/gateway/internal/utils/test"
)

func TestTranslate(t *testing.T) {
	testCases := []struct {
		name         string
		from         string
		to           string
		output       string
		resourceType string
		extraArgs    []string
		expect       bool
		filterFunc   func(string) string
	}{
		{
			name:   "from-gateway-api-to-xds",
			from:   "gateway-api",
			to:     "xds",
			output: jsonOutput,
			expect: true,
		},
		{
			name:   "from-gateway-api-to-xds",
			from:   "gateway-api",
			to:     "xds",
			output: yamlOutput,
			expect: true,
		},
		{
			name:   "from-gateway-api-to-xds",
			from:   "gateway-api",
			to:     "xds",
			expect: true,
		},
		{
			name:         "from-gateway-api-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: "unknown",
			expect:       false,
		},
		{
			name:         "from-gateway-api-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(AllEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "from-gateway-api-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(BootstrapEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "from-gateway-api-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(ClusterEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "from-gateway-api-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(ListenerEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "from-gateway-api-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
		},
		{
			name:   "jwt-single-route-single-match-to-xds",
			from:   "gateway-api",
			to:     "xds",
			output: jsonOutput,
			expect: true,
		},
		{
			name:   "jwt-single-route-single-match-to-xds",
			from:   "gateway-api",
			to:     "xds",
			output: yamlOutput,
			expect: true,
		},
		{
			name:   "jwt-single-route-single-match-to-xds",
			from:   "gateway-api",
			to:     "xds",
			expect: true,
		},
		{
			name:         "jwt-single-route-single-match-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: "unknown",
			expect:       false,
		},
		{
			name:         "jwt-single-route-single-match-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(AllEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "jwt-single-route-single-match-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(BootstrapEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "jwt-single-route-single-match-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(ClusterEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "jwt-single-route-single-match-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(ListenerEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "jwt-single-route-single-match-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "envoy-patch-policy",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(AllEnvoyConfigType),
			expect:       false,
		},
		{
			name:      "default-resources",
			from:      "gateway-api",
			to:        "gateway-api,xds",
			expect:    true,
			extraArgs: []string{"--add-missing-resources"},
		},
		{
			name:   "quickstart",
			from:   "gateway-api",
			to:     "ir",
			output: yamlOutput,
			expect: true,
		},
		{
			name:         "quickstart",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "from-gateway-api-to-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(EndpointEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "echo-gateway-api",
			from:         "gateway-api",
			to:           "gateway-api",
			output:       jsonOutput,
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "echo-gateway-api",
			from:         "gateway-api",
			to:           "xds,gateway-api",
			output:       yamlOutput,
			resourceType: string(ClusterEnvoyConfigType),
			expect:       true,
		},
		{
			name: "echo-gateway-api",
			from: "gateway-api",
			// ensure the order doesn't affect the output
			to:           "gateway-api,xds",
			output:       yamlOutput,
			resourceType: string(ClusterEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "multiple-xds",
			from:         "gateway-api",
			to:           "xds",
			output:       jsonOutput,
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
		},
		{
			name:   "valid-envoyproxy",
			from:   "gateway-api",
			to:     "gateway-api",
			output: yamlOutput,
			expect: true,
		},
		{
			name:   "invalid-envoyproxy",
			from:   "gateway-api",
			to:     "gateway-api",
			output: yamlOutput,
			expect: true,
		},
		{
			name:   "envoyproxy-invalid-field",
			from:   "gateway-api",
			to:     "gateway-api",
			output: yamlOutput,
			expect: true,
		},
		{
			name:   "no-gateway-class-resources",
			from:   "gateway-api",
			to:     "xds",
			expect: false,
		},
		{
			name:   "no-gateway-class-resources",
			from:   "gateway-api",
			to:     "gateway-api",
			expect: false,
		},
		{
			name:      "no-service-cluster-ip",
			from:      "gateway-api",
			to:        "xds",
			expect:    true,
			extraArgs: []string{"--add-missing-resources"},
		},
		{
			name:   "backend-endpoint",
			from:   "gateway-api",
			to:     "gateway-api",
			expect: true,
		},
		{
			name:         "extension-backends",
			from:         "gateway-api",
			to:           "gateway-api,xds",
			resourceType: string(ClusterEnvoyConfigType),
			expect:       true,
		},
		{
			name:   "extension-backends",
			from:   "gateway-api",
			to:     "ir",
			expect: true,
		},
		{
			name:   "default-namespace",
			from:   "gateway-api",
			to:     "gateway-api",
			expect: true,
		},
		{
			name:         "oidc",
			from:         "gateway-api",
			to:           "gateway-api,xds",
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
		},
		{
			name:   "oidc",
			from:   "gateway-api",
			to:     "ir",
			expect: true,
		},
		{
			name:         "oidc-custom-namespace",
			from:         "gateway-api",
			to:           "gateway-api,xds",
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
			extraArgs:    []string{"--namespace", "custom-ns"},
		},
		{
			name:   "listenerset",
			from:   "gateway-api",
			to:     "gateway-api,ir",
			output: yamlOutput,
			expect: true,
		},
		{
			name:         "listenerset",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(RouteEnvoyConfigType),
			expect:       true,
		},
		{
			name:         "listenerset",
			from:         "gateway-api",
			to:           "xds",
			output:       yamlOutput,
			resourceType: string(ListenerEnvoyConfigType),
			expect:       true,
		},
	}

	flag.Parse()

	for _, tc := range testCases {
		t.Run(tc.name+"|"+tc.resourceType, func(t *testing.T) {
			b := bytes.NewBufferString("")
			root := newTranslateCommand()
			root.SetOut(b)
			root.SetErr(b)
			args := []string{
				"translate",
				"--from",
				tc.from,
				"--to",
				tc.to,
				"--file",
				"testdata/translate/in/" + tc.name + ".yaml",
			}

			switch tc.output {
			case yamlOutput:
				args = append(args, "--output", yamlOutput)
			case jsonOutput:
				args = append(args, "--output", jsonOutput)
			}

			var resourceType string
			if tc.resourceType == "" {
				resourceType = string(AllEnvoyConfigType)
			} else {
				resourceType = tc.resourceType
				args = append(args, "--type", tc.resourceType)
			}

			if len(tc.extraArgs) > 0 {
				args = append(args, tc.extraArgs...)
			}

			root.SetArgs(args)
			if tc.expect {
				require.NoError(t, root.ExecuteContext(context.Background()))
			} else {
				require.Error(t, root.ExecuteContext(context.Background()))
				return
			}

			out, err := io.ReadAll(b)
			require.NoError(t, err)
			got := &TranslationResult{}
			mustUnmarshal(t, out, got)
			var fn string
			require.NoError(t, field.SetValue(got, "LastTransitionTime", metav1.NewTime(time.Time{})))

			if tc.output == jsonOutput {
				fn = tc.name + "." + resourceType + ".json"
				out, err = json.MarshalIndent(got, "", "  ")
				require.NoError(t, err)
			} else {
				fn = tc.name + "." + resourceType + ".yaml"
				out, err = yaml.Marshal(got)
				require.NoError(t, err)
			}
			if test.OverrideTestData() {
				require.NoError(t, file.Write(test.NormalizeCertPath(string(out)), filepath.Join("testdata", "translate", "out", fn)))
			}
			want := &TranslationResult{}
			mustUnmarshal(t, requireTestDataOutFile(t, fn), want)

			// Supported features are dynamic, instead of hard-coding them in the output files
			// we define them here.
			// Disabled until GatewayClass.Status.SupportedFeatures is stable
			// if want.GatewayClass != nil {
			//	want.GatewayClass.Status.SupportedFeatures = status.GatewaySupportedFeatures
			// }

			opts := []cmp.Option{
				cmpopts.IgnoreFields(metav1.Condition{}, "LastTransitionTime"),
			}

			require.Empty(t, cmp.Diff(want, got, opts...))
		})
	}
}

func TestTranslateMergeGateways(t *testing.T) {
	input, err := os.ReadFile("testdata/translate/in/merge-gateways.yaml")
	require.NoError(t, err)

	for _, tc := range []struct {
		name       string
		merge      bool
		wantStatus metav1.ConditionStatus
		wantReason string
		wantKeys   []string
	}{
		{
			name:       "merged",
			merge:      true,
			wantStatus: metav1.ConditionFalse,
			wantReason: "Invalid",
			wantKeys:   []string{"merged-eg"},
		},
		{
			name:       "not-merged",
			wantStatus: metav1.ConditionTrue,
			wantReason: "Accepted",
			wantKeys:   []string{"default/gateway-a", "default/gateway-b"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := input
			if !tc.merge {
				data = bytes.Replace(input, []byte("mergeGateways: true"), []byte("mergeGateways: false"), 1)
			}
			path := filepath.Join(t.TempDir(), "repro.yaml")
			require.NoError(t, os.WriteFile(path, data, 0600))

			for _, outType := range []string{gatewayAPIType, irType, xdsType} {
				t.Run(outType, func(t *testing.T) {
					b := &bytes.Buffer{}
					cmd := newTranslateCommand()
					cmd.SetOut(b)
					cmd.SetErr(b)
					cmd.SetArgs([]string{"--from", gatewayAPIType, "--to", outType, "-f", path, "-o", yamlOutput})
					require.NoError(t, cmd.ExecuteContext(context.Background()))

					got := &TranslationResult{}
					mustUnmarshal(t, b.Bytes(), got)

					if outType != xdsType {
						require.Len(t, got.ClientTrafficPolicies, 1)
						require.Len(t, got.ClientTrafficPolicies[0].Status.Ancestors, 1)
						conditions := got.ClientTrafficPolicies[0].Status.Ancestors[0].Conditions
						require.Len(t, conditions, 1)
						require.Equal(t, "Accepted", conditions[0].Type)
						require.Equal(t, tc.wantStatus, conditions[0].Status)
						require.Equal(t, tc.wantReason, conditions[0].Reason)
						if tc.merge {
							require.Contains(t, conditions[0].Message, "default/gateway-b/http")
						}
					}

					switch outType {
					case irType:
						require.Len(t, got.XdsIR, len(tc.wantKeys))
						require.Len(t, got.InfraIR, len(tc.wantKeys))
						for _, key := range tc.wantKeys {
							require.Contains(t, got.XdsIR, key)
							require.Contains(t, got.InfraIR, key)
						}
					case xdsType:
						require.Len(t, got.Xds, len(tc.wantKeys))
						for _, key := range tc.wantKeys {
							require.Contains(t, got.Xds, key)
						}
					}
				})
			}
		})
	}
}

func requireTestDataOutFile(t *testing.T, name ...string) []byte {
	t.Helper()
	elems := append([]string{"testdata", "translate", "out"}, name...)
	content, err := os.ReadFile(filepath.Join(elems...))
	require.NoError(t, err)
	return []byte(test.DenormalizeCertPath(string(content)))
}

func mustUnmarshal(t *testing.T, val []byte, out interface{}) {
	require.NoError(t, yaml.UnmarshalStrict(val, out, yaml.DisallowUnknownFields))
}
