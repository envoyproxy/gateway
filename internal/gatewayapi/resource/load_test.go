// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package resource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	"github.com/envoyproxy/gateway/internal/utils/file"
	"github.com/envoyproxy/gateway/internal/utils/test"
)

func TestIterYAMLBytes(t *testing.T) {
	inputs := `test: foo1
---
test: foo2
---
# This is comment.
test: foo3
---
---
`

	names := make([]string, 0)
	err := IterYAMLBytes([]byte(inputs), func(bytes []byte) error {
		var obj map[string]string
		err := yaml.Unmarshal(bytes, &obj)
		require.NoError(t, err)

		if name, ok := obj["test"]; ok {
			names = append(names, name)
		}
		return nil
	})
	require.NoError(t, err)
	require.ElementsMatch(t, names, []string{"foo1", "foo2", "foo3"})
}

func testName(inputFile string) string {
	_, fileName := filepath.Split(inputFile)
	return strings.TrimSuffix(fileName, ".in.yaml")
}

func TestLoadAllSupportedResourcesFromYAMLBytes(t *testing.T) {
	// list all file names in testdata
	inputFiles, err := filepath.Glob(filepath.Join("testdata", "*.in.yaml"))
	require.NoError(t, err)
	for _, inFile := range inputFiles {
		t.Run(testName(inFile), func(t *testing.T) {
			t.Parallel() // this's used for race detection
			data, err := os.ReadFile(inFile)
			require.NoError(t, err)
			got, err := LoadResourcesFromYAMLBytes(data, true, nil)
			require.NoError(t, err)

			outputFile := strings.Replace(inFile, ".in.yaml", ".out.yaml", 1)
			if test.OverrideTestData() {
				out, err := yaml.Marshal(got)
				require.NoError(t, err)
				require.NoError(t, file.Write(string(out), outputFile))
			}

			want := &Resources{}
			output, err := os.ReadFile(outputFile)
			require.NoError(t, err)
			mustUnmarshal(t, output, want)

			opts := []cmp.Option{
				cmpopts.EquateEmpty(),
			}
			require.Empty(t, cmp.Diff(want, got, opts...))
		})
	}
}

func mustUnmarshal(t *testing.T, val []byte, out interface{}) {
	require.NoError(t, yaml.UnmarshalStrict(val, out, yaml.DisallowUnknownFields))
}

func TestAddMissingServicesOnlySynthesizesCoreServices(t *testing.T) {
	route := &gwapiv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default"},
		Spec: gwapiv1.HTTPRouteSpec{
			Rules: []gwapiv1.HTTPRouteRule{{
				BackendRefs: []gwapiv1.HTTPBackendRef{
					// Non-core group without a port: valid per the Gateway API schema.
					{BackendRef: gwapiv1.BackendRef{BackendObjectReference: gwapiv1.BackendObjectReference{
						Group: new(gwapiv1.Group("example.com")),
						Kind:  new(gwapiv1.Kind(KindService)),
						Name:  "non-core-no-port",
					}}},
					// Non-core group with a port.
					{BackendRef: gwapiv1.BackendRef{BackendObjectReference: gwapiv1.BackendObjectReference{
						Group: new(gwapiv1.Group("example.com")),
						Kind:  new(gwapiv1.Kind(KindService)),
						Name:  "non-core",
						Port:  new(gwapiv1.PortNumber(9090)),
					}}},
					// Core Service with an explicit empty group.
					{BackendRef: gwapiv1.BackendRef{BackendObjectReference: gwapiv1.BackendObjectReference{
						Group: new(gwapiv1.Group("")),
						Kind:  new(gwapiv1.Kind(KindService)),
						Name:  "valid",
						Port:  new(gwapiv1.PortNumber(8080)),
					}}},
				},
			}},
		},
	}
	services := map[string]*corev1.Service{}

	require.NotPanics(t, func() { addMissingServices(services, route) })

	require.Len(t, services, 1)
	svc, ok := services["default/valid"]
	require.True(t, ok)
	require.Len(t, svc.Spec.Ports, 1)
	require.Equal(t, int32(8080), svc.Spec.Ports[0].Port)
}
