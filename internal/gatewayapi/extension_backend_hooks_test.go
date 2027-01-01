// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/extension/registry"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/utils"
	xdstranslator "github.com/envoyproxy/gateway/internal/xds/translator"
	pb "github.com/envoyproxy/gateway/proto/extension"
)

// hookRecorder is an in-process extension server that records the custom backend resources
// handed to the cluster and route hooks, keyed by cluster and route name.
type hookRecorder struct {
	pb.UnimplementedEnvoyGatewayExtensionServer

	mu       sync.Mutex
	clusters map[string][]string
	routes   map[string][]string
}

func newHookRecorder() *hookRecorder {
	return &hookRecorder{clusters: map[string][]string{}, routes: map[string][]string{}}
}

func recordedResourceNames(resources []*pb.ExtensionResource) ([]string, error) {
	names := make([]string, 0, len(resources))
	for _, res := range resources {
		obj := unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(res.UnstructuredBytes); err != nil {
			return nil, err
		}
		names = append(names, obj.GetKind()+"/"+obj.GetName())
	}
	return names, nil
}

func (h *hookRecorder) PostClusterModify(_ context.Context, req *pb.PostClusterModifyRequest) (*pb.PostClusterModifyResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	names, err := recordedResourceNames(req.PostClusterContext.BackendExtensionResources)
	if err != nil {
		return nil, err
	}
	h.clusters[req.Cluster.Name] = names
	return &pb.PostClusterModifyResponse{Cluster: req.Cluster}, nil
}

func (h *hookRecorder) PostRouteModify(_ context.Context, req *pb.PostRouteModifyRequest) (*pb.PostRouteModifyResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	names, err := recordedResourceNames(req.PostRouteContext.ExtensionResources)
	if err != nil {
		return nil, err
	}
	h.routes[req.Route.Name] = names
	return &pb.PostRouteModifyResponse{Route: req.Route}, nil
}

// sortedHookResources flattens a hook recording into the sorted resources of every call that received any.
func sortedHookResources(calls map[string][]string) []string {
	var out []string
	for _, names := range calls {
		out = append(out, names...)
	}
	slices.Sort(out)
	return out
}

func TestCustomBackendReachesExtensionHooks(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "HTTPRoute", input: "httproute-with-custom-backend"},
		{name: "GRPCRoute", input: "grpcroute-with-custom-backend"},
	}
	wantResources := map[string][]string{
		"httproute-with-custom-backend": {"LambdaBackend/lambda-backend", "S3Backend/s3-backend"},
		"grpcroute-with-custom-backend": {"LambdaBackend/lambda-backend", "S3Backend/s3-backend"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/extensions/" + tc.input + ".in.yaml")
			require.NoError(t, err)
			resources := &resource.Resources{}
			mustUnmarshal(t, data, resources)

			addHookTestInfra(resources)
			gTranslator := &Translator{
				GatewayControllerName: egv1a1.GatewayControllerName,
				GatewayClassName:      "envoy-gateway-class",
				ControllerNamespace:   "envoy-gateway-system",
				ExtensionGroupKinds: []schema.GroupKind{
					{Group: "storage.example.io", Kind: "S3Backend"},
					{Group: "compute.example.io", Kind: "LambdaBackend"},
				},
				ExtensionBackendGroupKinds: []schema.GroupKind{
					{Group: "storage.example.io", Kind: "S3Backend"},
					{Group: "compute.example.io", Kind: "LambdaBackend"},
				},
				Logger: logging.DefaultLogger(io.Discard, egv1a1.LogLevelInfo),
			}
			result, _ := gTranslator.Translate(t.Context(), resources)
			require.Len(t, result.XdsIR, 1)

			recorder := newHookRecorder()
			ext := egv1a1.ExtensionManager{
				BackendResources: []egv1a1.GroupVersionKind{
					{Group: "storage.example.io", Version: "v1alpha1", Kind: "S3Backend"},
					{Group: "compute.example.io", Version: "v1alpha1", Kind: "LambdaBackend"},
				},
				Hooks: &egv1a1.ExtensionHooks{
					XDSTranslator: &egv1a1.XDSTranslatorHooks{
						Post: []egv1a1.XDSTranslatorHook{egv1a1.XDSCluster, egv1a1.XDSRoute},
					},
				},
			}
			extMgr, closeFunc, err := registry.NewInMemoryManager(&ext, recorder)
			require.NoError(t, err)
			defer closeFunc()

			for _, xdsIR := range result.XdsIR {
				xTranslator := &xdstranslator.Translator{
					ControllerNamespace: "envoy-gateway-system",
					ExtensionManager:    &extMgr,
					Logger:              logging.DefaultLogger(io.Discard, egv1a1.LogLevelInfo),
				}
				_, err := xTranslator.Translate(t.Context(), xdsIR)
				require.NoError(t, err)
			}

			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			want := wantResources[tc.input]
			assert.Equal(t, want, sortedHookResources(recorder.clusters), "cluster hook resources")
			assert.Equal(t, want, sortedHookResources(recorder.routes), "route hook resources")
		})
	}
}

// addHookTestInfra adds the namespaces and the per-Gateway proxy Service that let the Gateway listeners become ready.
func addHookTestInfra(resources *resource.Resources) {
	for _, name := range []string{"default", "envoy-gateway"} {
		resources.Namespaces = append(resources.Namespaces, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	}
	for _, gtw := range resources.Gateways {
		svcName := fmt.Sprintf("%s-%s", config.EnvoyPrefix, utils.GetHashedName(fmt.Sprintf("%s/%s", gtw.Namespace, gtw.Name), 48))
		labels := map[string]string{
			OwningGatewayNameLabel:      gtw.Name,
			OwningGatewayNamespaceLabel: gtw.Namespace,
		}
		resources.Services = append(resources.Services, &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: "envoy-gateway-system", Name: svcName, Labels: labels},
			Spec: corev1.ServiceSpec{
				ClusterIP: "6.7.8.9",
				Ports:     []corev1.ServicePort{{Name: "http", Port: 80, Protocol: corev1.ProtocolTCP}},
			},
		})
	}
}
