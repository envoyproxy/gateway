// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package proxy

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/infrastructure/common"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/resource"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestSDSConfigMapItemsAppendsExternalDescriptors(t *testing.T) {
	descriptors := []ir.SDSDescriptor{
		{Filename: "sds_external-cluster-ca.json", Content: "ca-content"},
		{Filename: "sds_external-cluster-cert.json", Content: "cert-content"},
	}

	items := sdsConfigMapItems(false, descriptors)

	require.Equal(t, []corev1.KeyToPath{
		{Key: common.SdsCAFilename, Path: common.SdsCAFilename},
		{Key: common.SdsCertFilename, Path: common.SdsCertFilename},
		{Key: "sds_external-cluster-ca.json", Path: "sds_external-cluster-ca.json"},
		{Key: "sds_external-cluster-cert.json", Path: "sds_external-cluster-cert.json"},
	}, items)
}

func TestSDSConfigMapItemsAppendsExternalDescriptorsInGatewayNamespaceMode(t *testing.T) {
	descriptors := []ir.SDSDescriptor{
		{Filename: "sds_external-cluster-ca.json", Content: "ca-content"},
	}

	items := sdsConfigMapItems(true, descriptors)

	require.Equal(t, []corev1.KeyToPath{
		{Key: common.SdsCAFilename, Path: common.SdsCAFilename},
		{Key: common.SdsServiceAccountTokenFilename, Path: common.SdsServiceAccountTokenFilename},
		{Key: "sds_external-cluster-ca.json", Path: "sds_external-cluster-ca.json"},
	}, items)
}

func TestSDSConfigMapItemsNoExternalDescriptors(t *testing.T) {
	require.Equal(t, []corev1.KeyToPath{
		{Key: common.SdsCAFilename, Path: common.SdsCAFilename},
		{Key: common.SdsCertFilename, Path: common.SdsCertFilename},
	}, sdsConfigMapItems(false, nil))
}

func TestExpectedShutdownManagerSecurityContext(t *testing.T) {
	defaultSecurityContext := func() *corev1.SecurityContext {
		sc := resource.DefaultSecurityContext()

		// run as non-root user
		sc.RunAsGroup = new(int64(65532))
		sc.RunAsUser = new(int64(65532))

		// ShutdownManger creates a file to indicate the connection drain process is completed,
		// so it needs file write permission.
		sc.ReadOnlyRootFilesystem = nil
		return sc
	}

	// User-supplied fields override the hardened defaults; unset fields retain defaults.
	// Privilege enforcement is delegated to external policy tools (Kyverno, PSA, etc.).
	customScInput := &corev1.SecurityContext{
		Privileged: new(true),
		RunAsUser:  new(int64(21)),
		RunAsGroup: new(int64(2100)),
	}
	customScExpected := func() *corev1.SecurityContext {
		sc := defaultSecurityContext()
		sc.Privileged = new(true)
		sc.RunAsUser = new(int64(21))
		sc.RunAsGroup = new(int64(2100))
		return sc
	}

	tests := []struct {
		name     string
		in       *egv1a1.KubernetesContainerSpec
		expected *corev1.SecurityContext
	}{
		{
			name:     "default",
			in:       nil,
			expected: defaultSecurityContext(),
		},
		{
			name: "user overrides are merged over defaults",
			in: &egv1a1.KubernetesContainerSpec{
				SecurityContext: customScInput,
			},
			expected: customScExpected(),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := expectedShutdownManagerSecurityContext(tc.in)
			require.Equal(t, tc.expected, got)
		})
	}
}

func TestResolveProxyImage(t *testing.T) {
	defaultImage := egv1a1.DefaultEnvoyProxyImage
	defaultTag := strings.Split(defaultImage, ":")[1]

	tests := []struct {
		name        string
		container   *egv1a1.KubernetesContainerSpec
		expected    string
		expectError bool
	}{
		{
			name:        "nil containerSpec",
			container:   nil,
			expectError: true,
		},
		{
			name: "imageRepository set",
			container: &egv1a1.KubernetesContainerSpec{
				ImageRepository: new("envoyproxy/envoy"),
			},
			expected: fmt.Sprintf("envoyproxy/envoy:%s", defaultTag),
		},
		{
			name: "image set",
			container: &egv1a1.KubernetesContainerSpec{
				Image: new("envoyproxy/envoy:v1.2.3"),
			},
			expected: "envoyproxy/envoy:v1.2.3",
		},
		{
			name:      "neither set",
			container: &egv1a1.KubernetesContainerSpec{},
			expected:  defaultImage,
		},
		{
			name: "both image and imageRepository set (invalid per CRD, but still testable)",
			container: &egv1a1.KubernetesContainerSpec{
				Image:           new("envoyproxy/envoy:v1.2.3"),
				ImageRepository: new("envoyproxy/envoy"),
			},
			expected: fmt.Sprintf("envoyproxy/envoy:%s", defaultTag),
		},
		{
			name: "imageRepository with port",
			container: &egv1a1.KubernetesContainerSpec{
				ImageRepository: new("docker.io:443/envoyproxy/envoy"),
			},
			expected: fmt.Sprintf("docker.io:443/envoyproxy/envoy:%s", defaultTag),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			image, err := resolveProxyImage(tc.container)

			if tc.expectError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.expected, image)
			}
		})
	}
}

func TestGetImageTag(t *testing.T) {
	tests := []struct {
		name        string
		image       string
		expectedTag string
		expectErr   bool
	}{
		{
			name:        "valid image with tag",
			image:       "docker.io/envoyproxy/envoy:distroless-v1.34.1",
			expectedTag: "distroless-v1.34.1",
			expectErr:   false,
		},
		{
			name:      "image without tag",
			image:     "docker.io/envoyproxy/envoy",
			expectErr: true,
		},
		{
			name:      "image with digest but no tag",
			image:     "docker.io/envoyproxy/envoy@sha256:abcdef123456",
			expectErr: true,
		},
		{
			name:        "localhost with port and tag",
			image:       "localhost:5000/myimage:v2.0",
			expectedTag: "v2.0",
			expectErr:   false,
		},
		{
			name:      "invalid image format",
			image:     "!!!not-a-valid-image###",
			expectErr: true,
		},
		{
			name:        "ghcr image with tag",
			image:       "ghcr.io/org/image:latest",
			expectedTag: "latest",
			expectErr:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, err := getImageTag(tt.image)
			if tt.expectErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.expectedTag, tag)
			}
		})
	}
}

func TestExpectedShutdownPreStopCommand(t *testing.T) {
	tests := []struct {
		name     string
		cfg      *egv1a1.ShutdownConfig
		expected []string
	}{
		{
			name:     "nil config",
			cfg:      nil,
			expected: []string{"envoy-gateway", "envoy", "shutdown"},
		},
		{
			name: "health check failure delay",
			cfg: &egv1a1.ShutdownConfig{
				HealthCheckFailureDelay: new(gwapiv1.Duration("15s")),
				DrainTimeout:            new(gwapiv1.Duration("30s")),
				MinDrainDuration:        new(gwapiv1.Duration("5s")),
			},
			expected: []string{
				"envoy-gateway",
				"envoy",
				"shutdown",
				"--health-check-failure-delay=15s",
				"--drain-timeout=30s",
				"--min-drain-duration=5s",
			},
		},
		{
			name: "subsecond health check failure delay",
			cfg: &egv1a1.ShutdownConfig{
				HealthCheckFailureDelay: new(gwapiv1.Duration("400ms")),
			},
			expected: []string{
				"envoy-gateway",
				"envoy",
				"shutdown",
				"--health-check-failure-delay=400ms",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, expectedShutdownPreStopCommand(tt.cfg))
		})
	}
}
