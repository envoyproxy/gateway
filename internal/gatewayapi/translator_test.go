// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	k8sresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"
	"sigs.k8s.io/yaml"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/endpoint"
	"github.com/envoyproxy/gateway/internal/envoygateway/config"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/utils"
	"github.com/envoyproxy/gateway/internal/utils/field"
	"github.com/envoyproxy/gateway/internal/utils/file"
	"github.com/envoyproxy/gateway/internal/utils/test"
	"github.com/envoyproxy/gateway/internal/wasm"
	"github.com/envoyproxy/gateway/internal/xds/bootstrap"
)

func mustUnmarshal(t *testing.T, val []byte, out any) {
	require.NoError(t, yaml.UnmarshalStrict(val, out, yaml.DisallowUnknownFields))
}

func TestHTTPRouteNameWarning(t *testing.T) {
	base, err := os.ReadFile("testdata/base/base.yaml")
	require.NoError(t, err)
	input, err := os.ReadFile("testdata/httproute-with-dot-in-name.in.yaml")
	require.NoError(t, err)
	fixture := &resource.Resources{}
	mustUnmarshal(t, base, fixture)
	mustUnmarshal(t, input, fixture)
	fixture.Namespaces = []*corev1.Namespace{{ObjectMeta: metav1.ObjectMeta{Name: "default"}}}
	fixture.Services = []*corev1.Service{{
		ObjectMeta: metav1.ObjectMeta{Name: "service-1", Namespace: "default"},
		Spec: corev1.ServiceSpec{
			ClusterIP: "10.0.0.1",
			Ports:     []corev1.ServicePort{{Port: 8080, Protocol: corev1.ProtocolTCP}},
		},
	}}
	fixture.EndpointSlices = []*discoveryv1.EndpointSlice{{
		ObjectMeta:  metav1.ObjectMeta{Namespace: "default", Labels: map[string]string{discoveryv1.LabelServiceName: "service-1"}},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Name: new(""), Port: new(int32(8080)), Protocol: new(corev1.ProtocolTCP)}},
		Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.2"}, Conditions: discoveryv1.EndpointConditions{Ready: new(true)}}},
	}}

	for _, tc := range []struct {
		name    string
		route   string
		pattern string
		merge   bool
		modify  func(*gwapiv1.HTTPRouteRule)
		warn    string
	}{
		{name: "default uses rule index", route: "echo"},
		{name: "default uses route name", route: "echo.example", warn: "echo.example"},
		{name: "custom omits route name", route: "echo.example", pattern: "%ROUTE_NAMESPACE%/%ROUTE_RULE_NUMBER%"},
		{name: "custom includes route name", route: "echo.example", pattern: "%ROUTE_NAMESPACE%/%ROUTE_NAME%", warn: "echo.example"},
		{name: "custom includes rule name", route: "echo", pattern: "%ROUTE_NAME%/%ROUTE_RULE_NAME%", warn: "rule.one"},
		{name: "shared backend", route: "echo.example", merge: true},
		{name: "shared backend ignores rule pattern", route: "echo", merge: true, pattern: "%ROUTE_RULE_NAME%"},
		{
			name: "mirror uses route name", route: "echo.example", pattern: "%ROUTE_RULE_NUMBER%", warn: "echo.example",
			modify: func(rule *gwapiv1.HTTPRouteRule) {
				rule.Filters = []gwapiv1.HTTPRouteFilter{{
					Type: gwapiv1.HTTPRouteFilterRequestMirror,
					RequestMirror: &gwapiv1.HTTPRequestMirrorFilter{
						BackendRef: rule.BackendRefs[0].BackendObjectReference,
					},
				}}
			},
		},
		{
			name: "filtered backend cannot merge", route: "echo.example", merge: true, warn: "echo.example",
			modify: func(rule *gwapiv1.HTTPRouteRule) {
				rule.BackendRefs[0].Filters = []gwapiv1.HTTPRouteFilter{{
					Type:                  gwapiv1.HTTPRouteFilterRequestHeaderModifier,
					RequestHeaderModifier: &gwapiv1.HTTPHeaderFilter{Remove: []string{"x-test"}},
				}}
			},
		},
		{
			name: "redirect has no cluster", route: "echo.example",
			modify: func(rule *gwapiv1.HTTPRouteRule) {
				rule.BackendRefs = nil
				rule.Filters = []gwapiv1.HTTPRouteFilter{{
					Type:            gwapiv1.HTTPRouteFilterRequestRedirect,
					RequestRedirect: &gwapiv1.HTTPRequestRedirectFilter{Scheme: new("https")},
				}}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resources := fixture.DeepCopy()
			route := resources.HTTPRoutes[0]
			route.Name = tc.route
			route.Spec.Rules[0].Name = new(gwapiv1.SectionName("rule.one"))
			if tc.modify != nil {
				tc.modify(&route.Spec.Rules[0])
			}
			if tc.pattern != "" {
				resources.EnvoyProxyForGatewayClass = &egv1a1.EnvoyProxy{
					Spec: egv1a1.EnvoyProxySpec{
						Telemetry: &egv1a1.ProxyTelemetry{
							Metrics: &egv1a1.ProxyMetrics{ClusterStatName: &tc.pattern},
						},
					},
				}
			}
			var mergeBackends *MergeBackendsConfig
			if tc.merge {
				mergeBackends = &MergeBackendsConfig{}
			}
			translator := &Translator{
				BootstrapValidator:    bootstrap.Validator{},
				MergeBackends:         mergeBackends,
				GatewayControllerName: egv1a1.GatewayControllerName,
				GatewayClassName:      "envoy-gateway-class",
				ControllerNamespace:   "envoy-gateway-system",
				Logger:                logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
			}
			got, err := translator.Translate(t.Context(), resources)
			require.NoError(t, err)
			require.Len(t, got.HTTPRoutes, 1)
			require.Len(t, got.HTTPRoutes[0].Status.Parents, 1)
			conditions := got.HTTPRoutes[0].Status.Parents[0].Conditions
			require.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionAccepted)))
			require.True(t, meta.IsStatusConditionTrue(conditions, string(gwapiv1.RouteConditionResolvedRefs)))
			warning := meta.FindStatusCondition(conditions, string(status.RouteConditionWarning))
			if tc.warn == "" {
				require.Nil(t, warning)
				return
			}
			require.NotNil(t, warning)
			require.Equal(t, metav1.ConditionTrue, warning.Status)
			require.Equal(t, string(status.RouteReasonNameContainsDots), warning.Reason)
			require.Contains(t, warning.Message, tc.warn)
			if tc.warn == tc.route {
				require.NotContains(t, warning.Message, "rule.one")
			}
		})
	}
}

func TestTranslate(t *testing.T) {
	useLocalOIDCDiscovery(t)

	testCasesConfig := []struct {
		name                              string
		EnvoyPatchPolicyEnabled           bool
		BackendEnabled                    bool
		GatewayNamespaceMode              bool
		RunningOnHost                     bool
		LuaEnvoyExtensionPolicyDisabled   bool
		SDSEnabled                        bool
		PerResourceSystemCASecret         bool
		RateLimitClusterSettings          *egv1a1.ClusterSettings
		EnvoyProxyPatchDisabled           bool
		CTPHTTP1ClientScopeOnly           bool
		OIDCTokenCookieChunkingDisabled   bool
		PermissiveTelemetryReferenceGrant bool
	}{
		{
			name:                    "envoypatchpolicy-invalid-feature-disabled",
			EnvoyPatchPolicyEnabled: false,
		},
		{
			name:                    "backend-invalid-feature-disabled",
			EnvoyPatchPolicyEnabled: false,
		},
		{
			name:                 "gateway-namespace-mode-infra-httproute",
			GatewayNamespaceMode: true,
		},
		{
			name:           "backend-with-localhost-host-infra",
			BackendEnabled: true,
			RunningOnHost:  true,
		},
		{
			name:           "httproute-attaching-to-listener-with-backend-backendref-host-infra",
			BackendEnabled: true,
			RunningOnHost:  true,
		},
		{
			name:                            "envoyextensionpolicy-lua-feature-disabled",
			LuaEnvoyExtensionPolicyDisabled: true,
		},
		{
			name:           "sds",
			BackendEnabled: true,
			SDSEnabled:     true,
		},
		{
			name:           "sds-invalid",
			BackendEnabled: true,
			SDSEnabled:     true,
		},
		{
			name:       "sds-external",
			SDSEnabled: true,
		},
		{
			name: "envoyextensionpolicy-with-extproc-with-backendtlspolicy-shared-secret",
		},
		{
			name:                      "envoyproxy-otel-backend-tls-per-resource-secret",
			BackendEnabled:            true,
			PerResourceSystemCASecret: true,
		},
		{
			name:                      "envoyextensionpolicy-with-extproc-with-backendtlspolicy-per-resource-secret",
			PerResourceSystemCASecret: true,
		},
		{
			name:           "backend-system-truststore-shared-secret",
			BackendEnabled: true,
		},
		{
			name:                      "backend-system-truststore-per-resource-secret",
			BackendEnabled:            true,
			PerResourceSystemCASecret: true,
		},
		{
			name:           "backend-system-truststore-btlsp-override-shared-secret",
			BackendEnabled: true,
		},
		{
			name:                      "backend-system-truststore-btlsp-override-per-resource-secret",
			BackendEnabled:            true,
			PerResourceSystemCASecret: true,
		},
		{
			name:           "sds-listener",
			BackendEnabled: true,
			SDSEnabled:     true,
		},
		{
			name:           "sds-listener-invalid",
			BackendEnabled: true,
			SDSEnabled:     true,
		},
		{
			// Settings that fail translation fall back to the defaults rather than dropping the
			// rate limit cluster and the Envoy client certificate.
			name:                    "ratelimit-cluster-settings-invalid",
			EnvoyPatchPolicyEnabled: true,
			BackendEnabled:          true,
			RateLimitClusterSettings: &egv1a1.ClusterSettings{
				// Passes the schema, but is out of range for Envoy.
				Connection: &egv1a1.BackendConnection{
					BufferLimit: new(k8sresource.MustParse("8Gi")),
				},
			},
		},
		{
			name:                    "ratelimit-cluster-settings",
			EnvoyPatchPolicyEnabled: true,
			BackendEnabled:          true,
			RateLimitClusterSettings: &egv1a1.ClusterSettings{
				CircuitBreaker: &egv1a1.CircuitBreaker{
					MaxRequestsPerConnection: new(int64(10)),
					PerEndpoint:              &egv1a1.PerEndpointCircuitBreakers{},
				},
				// Omitted fields are defaulted from the CRD schema, since EnvoyGateway isn't admitted as a CRD.
				HealthCheck: &egv1a1.HealthCheck{
					Passive: &egv1a1.PassiveHealthCheck{},
				},
				Timeout: &egv1a1.Timeout{
					HTTP: &egv1a1.HTTPTimeout{
						MaxConnectionDuration: new(gwapiv1.Duration("30s")),
					},
				},
			},
		},
		{
			name:                    "envoyproxy-patch-disabled",
			EnvoyProxyPatchDisabled: true,
		},
		{
			name:                    "mergebackends-http-merge-listenerset-http1-ctp-client-scope",
			CTPHTTP1ClientScopeOnly: true,
		},
		{
			name:                    "mergebackends-http-merge-listener-http1-divergence-ctp-client-scope",
			CTPHTTP1ClientScopeOnly: true,
		},
		{
			name:                    "mergebackends-http-merge-listener-ctp-divergence-no-sectionname-ctp-client-scope",
			CTPHTTP1ClientScopeOnly: true,
		},
		{
			name:                    "mergebackends-http-merge-ctp-flat-http1-btp-override-ctp-client-scope",
			CTPHTTP1ClientScopeOnly: true,
		},
		{
			name:                    "mergebackends-btp-backend-target-http1-ctp-client-scope",
			CTPHTTP1ClientScopeOnly: true,
		},
		{
			name:                            "securitypolicy-with-oidc-token-cookie-chunking-disabled",
			OIDCTokenCookieChunkingDisabled: true,
		},
		{
			name:                              "envoyproxy-telemetry-backend-no-referencegrant-permissive",
			PermissiveTelemetryReferenceGrant: true,
		},
	}

	inputFiles, err := filepath.Glob(filepath.Join("testdata", "*.in.yaml"))
	require.NoError(t, err)
	base, err := os.ReadFile("testdata/base/base.yaml")
	require.NoError(t, err)
	baseResources := &resource.Resources{}
	mustUnmarshal(t, base, baseResources)

	for _, inputFile := range inputFiles {
		t.Run(testName(inputFile), func(t *testing.T) {
			input, err := os.ReadFile(inputFile)
			require.NoError(t, err)

			resources := &resource.Resources{}
			mustUnmarshal(t, input, resources)
			// Merge base resources with test resources
			// Only secrets are in the base resources, we may have more in the future
			resources.Secrets = append(resources.Secrets, baseResources.Secrets...)
			envoyPatchPolicyEnabled := true
			backendEnabled := true
			gatewayNamespaceMode := false
			runningOnHost := false
			luaEnvoyExtensionPolicyDisabled := false
			sdsEnabled := false
			perResourceSystemCASecret := false
			var rateLimitClusterSettings *egv1a1.ClusterSettings
			envoyProxyPatchDisabled := false
			ctpHTTP1ClientScopeOnly := false
			oidcTokenCookieChunkingDisabled := false
			permissiveTelemetryReferenceGrant := false

			for _, config := range testCasesConfig {
				if config.name == strings.Split(filepath.Base(inputFile), ".")[0] {
					envoyPatchPolicyEnabled = config.EnvoyPatchPolicyEnabled
					backendEnabled = config.BackendEnabled
					gatewayNamespaceMode = config.GatewayNamespaceMode
					runningOnHost = config.RunningOnHost
					luaEnvoyExtensionPolicyDisabled = config.LuaEnvoyExtensionPolicyDisabled
					sdsEnabled = config.SDSEnabled
					perResourceSystemCASecret = config.PerResourceSystemCASecret
					rateLimitClusterSettings = config.RateLimitClusterSettings
					envoyProxyPatchDisabled = config.EnvoyProxyPatchDisabled
					ctpHTTP1ClientScopeOnly = config.CTPHTTP1ClientScopeOnly
					oidcTokenCookieChunkingDisabled = config.OIDCTokenCookieChunkingDisabled
					permissiveTelemetryReferenceGrant = config.PermissiveTelemetryReferenceGrant
				}
			}
			// The config loader applies the schema defaults before settings reach the translator.
			if rateLimitClusterSettings != nil {
				var err error
				rateLimitClusterSettings, err = config.DefaultClusterSettings(rateLimitClusterSettings)
				require.NoError(t, err)
			}

			translator := &Translator{
				BootstrapValidator:                bootstrap.Validator{},
				GatewayControllerName:             egv1a1.GatewayControllerName,
				GatewayClassName:                  "envoy-gateway-class",
				GlobalRateLimitEnabled:            true,
				RateLimitClusterSettings:          rateLimitClusterSettings,
				EnvoyPatchPolicyEnabled:           envoyPatchPolicyEnabled,
				BackendEnabled:                    backendEnabled,
				ExtensionBackendsEnabled:          true,
				SDSSecretRefEnabled:               sdsEnabled,
				PerResourceSystemCASecret:         perResourceSystemCASecret,
				ControllerNamespace:               "envoy-gateway-system",
				MergeGateways:                     IsMergeGatewaysEnabled(resources),
				MergeBackends:                     ResolveMergeBackendsConfig(resources),
				GatewayNamespaceMode:              gatewayNamespaceMode,
				WasmCache:                         &mockWasmCache{},
				RunningOnHost:                     runningOnHost,
				LuaEnvoyExtensionPolicyDisabled:   luaEnvoyExtensionPolicyDisabled,
				EnvoyProxyPatchDisabled:           envoyProxyPatchDisabled,
				CTPHTTP1ClientScopeOnly:           ctpHTTP1ClientScopeOnly,
				OIDCTokenCookieChunkingDisabled:   oidcTokenCookieChunkingDisabled,
				PermissiveTelemetryReferenceGrant: permissiveTelemetryReferenceGrant,
				Logger:                            logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
			}

			// Add common test fixtures
			for i := 1; i <= 4; i++ {
				svcName := "service-" + strconv.Itoa(i)
				epSliceName := "endpointslice-" + strconv.Itoa(i)

				svc := &corev1.Service{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "v1",
						Kind:       "Service",
					},
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      svcName,
					},
					Spec: corev1.ServiceSpec{
						ClusterIP: "1.1.1.1",
						Ports: []corev1.ServicePort{
							{
								Name:       "http",
								Port:       8080,
								TargetPort: intstr.IntOrString{IntVal: 8080},
								Protocol:   corev1.ProtocolTCP,
							},
							{
								Name:       "https",
								Port:       8443,
								TargetPort: intstr.IntOrString{IntVal: 8443},
								Protocol:   corev1.ProtocolTCP,
							},
							{
								Name:       "tcp",
								Port:       8163,
								TargetPort: intstr.IntOrString{IntVal: 8163},
								Protocol:   corev1.ProtocolTCP,
							},
							{
								Name:       "udp",
								Port:       8162,
								TargetPort: intstr.IntOrString{IntVal: 8162},
								Protocol:   corev1.ProtocolUDP,
							},
						},
					},
				}
				if strings.Contains(inputFile, "enable-zone-discovery") {
					svc.Spec.TrafficDistribution = new("PreferClose")
				}
				resources.Services = append(resources.Services, svc)

				endptSlice := &discoveryv1.EndpointSlice{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "discovery.k8s.io/v1",
						Kind:       "EndpointSlice",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      epSliceName,
						Namespace: "default",
						Labels: map[string]string{
							discoveryv1.LabelServiceName: svcName,
						},
					},
					AddressType: discoveryv1.AddressTypeIPv4,
					Ports: []discoveryv1.EndpointPort{
						{
							Name:     new("http"),
							Port:     new(int32(8080)),
							Protocol: new(corev1.ProtocolTCP),
						},
						{
							Name:     new("https"),
							Port:     new(int32(8443)),
							Protocol: new(corev1.ProtocolTCP),
						},
						{
							Name:     new("tcp"),
							Port:     new(int32(8163)),
							Protocol: new(corev1.ProtocolTCP),
						},
						{
							Name:     new("udp"),
							Port:     new(int32(8162)),
							Protocol: new(corev1.ProtocolUDP),
						},
					},
					Endpoints: []discoveryv1.Endpoint{
						{
							Addresses: []string{
								"7.7.7.7",
							},
							Conditions: discoveryv1.EndpointConditions{
								Ready: new(true),
							},
						},
					},
				}

				// TODO: Add zone information by default
				if strings.Contains(inputFile, "enable-zone-discovery") {
					svc.Spec.TrafficDistribution = new("PreferClose")
					zoneIdx := rune('a' + i)
					zone := fmt.Sprintf("%s%c", "antarctica-east1", zoneIdx)
					endptSlice.Endpoints[0].Zone = new(zone)
				}
				resources.EndpointSlices = append(resources.EndpointSlices, endptSlice)
			}
			resources.Services = append(resources.Services,
				&corev1.Service{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "v1",
						Kind:       "Service",
					},
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "mirror-service",
					},
					Spec: corev1.ServiceSpec{
						ClusterIP: "2.2.2.2",
						Ports: []corev1.ServicePort{
							{
								Name:       "http",
								Port:       8080,
								TargetPort: intstr.IntOrString{IntVal: 8080},
								Protocol:   corev1.ProtocolTCP,
							},
						},
					},
				},
			)
			resources.EndpointSlices = append(resources.EndpointSlices,
				&discoveryv1.EndpointSlice{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "discovery.k8s.io/v1",
						Kind:       "EndpointSlice",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "mirror-service-endpointslice",
						Namespace: "default",
						Labels: map[string]string{
							discoveryv1.LabelServiceName: "mirror-service",
						},
					},
					AddressType: discoveryv1.AddressTypeIPv4,
					Ports: []discoveryv1.EndpointPort{
						{
							Name:     new("http"),
							Port:     new(int32(8080)),
							Protocol: new(corev1.ProtocolTCP),
						},
					},
					Endpoints: []discoveryv1.Endpoint{
						{
							Addresses: []string{
								"7.6.5.4",
							},
							Conditions: discoveryv1.EndpointConditions{
								Ready: new(true),
							},
						},
					},
				},
			)

			// add otel-collector service
			resources.Services = append(resources.Services,
				&corev1.Service{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "v1",
						Kind:       "Service",
					},
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "monitoring",
						Name:      "otel-collector",
					},
					Spec: corev1.ServiceSpec{
						ClusterIP: "3.3.3.3",
						Ports: []corev1.ServicePort{
							{
								Name:        "grpc",
								Port:        4317,
								TargetPort:  intstr.IntOrString{IntVal: 4317},
								Protocol:    corev1.ProtocolTCP,
								AppProtocol: new("grpc"),
							},
							{
								Name:       "zipkin",
								Port:       9411,
								TargetPort: intstr.IntOrString{IntVal: 9411},
								Protocol:   corev1.ProtocolTCP,
							},
						},
					},
				},
			)
			resources.EndpointSlices = append(resources.EndpointSlices,
				&discoveryv1.EndpointSlice{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "discovery.k8s.io/v1",
						Kind:       "EndpointSlice",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "otel-collector-endpointslice",
						Namespace: "monitoring",
						Labels: map[string]string{
							discoveryv1.LabelServiceName: "otel-collector",
						},
					},
					AddressType: discoveryv1.AddressTypeIPv4,
					Ports: []discoveryv1.EndpointPort{
						{
							Name:     new("grpc"),
							Port:     new(int32(4317)),
							Protocol: new(corev1.ProtocolTCP),
						},
						{
							Name:     new("zipkin"),
							Port:     new(int32(9411)),
							Protocol: new(corev1.ProtocolTCP),
						},
					},
					Endpoints: []discoveryv1.Endpoint{
						{
							Addresses: []string{
								"8.7.6.5",
							},
							Conditions: discoveryv1.EndpointConditions{
								Ready: new(true),
							},
						},
					},
				},
			)

			svc := corev1.Service{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "v1",
					Kind:       "Service",
				},
				ObjectMeta: metav1.ObjectMeta{
					// Matches proxy.ExpectedResourceHashedName()
					Name:      fmt.Sprintf("%s-%s", config.EnvoyPrefix, utils.GetHashedName(string(translator.GatewayClassName), 48)),
					Namespace: translator.ControllerNamespace,
					Labels:    make(map[string]string),
				},
				Spec: corev1.ServiceSpec{
					ClusterIP: "6.7.8.9",
					Ports: []corev1.ServicePort{
						{
							Name:       "http",
							Port:       8080,
							TargetPort: intstr.IntOrString{IntVal: 8080},
							Protocol:   corev1.ProtocolTCP,
						},
					},
				},
			}

			endPtSlice := discoveryv1.EndpointSlice{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "discovery.k8s.io/v1",
					Kind:       "EndpointSlice",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      svc.Name,
					Namespace: svc.Namespace,
					Labels: map[string]string{
						discoveryv1.LabelServiceName: svc.Name,
					},
				},
				AddressType: discoveryv1.AddressTypeIPv4,
				Ports: []discoveryv1.EndpointPort{
					{
						Name:     new("http"),
						Port:     new(int32(8080)),
						Protocol: new(corev1.ProtocolTCP),
					},
				},
				Endpoints: []discoveryv1.Endpoint{
					{
						Addresses: []string{
							"7.6.5.4",
						},
						Conditions: discoveryv1.EndpointConditions{
							Ready: new(true),
						},
						Zone: new("zone1"),
					},
				},
			}

			if translator.MergeGateways {
				svc.Labels[OwningGatewayClassLabel] = string(translator.GatewayClassName)
				resources.Services = append(resources.Services, &svc)
				resources.EndpointSlices = append(resources.EndpointSlices, &endPtSlice)
			} else {
				for _, g := range resources.Gateways {
					gSvc := svc.DeepCopy()
					if gatewayNamespaceMode {
						// In gateway namespace mode, the service name is the same as the gateway name
						// and the namespace is the gateway namespace.
						gSvc.Name = g.Name
						gSvc.Namespace = g.Namespace
					} else {
						gSvc.Name = fmt.Sprintf("%s-%s", config.EnvoyPrefix, utils.GetHashedName(fmt.Sprintf("%s/%s", g.Namespace, g.Name), 48))
					}

					gSvc.Labels[OwningGatewayNameLabel] = g.Name
					gSvc.Labels[OwningGatewayNamespaceLabel] = g.Namespace
					gEndPtSlice := endPtSlice.DeepCopy()
					gEndPtSlice.Name = gSvc.Name
					gEndPtSlice.Namespace = gSvc.Namespace
					gEndPtSlice.Labels[discoveryv1.LabelServiceName] = gSvc.Name
					gEndPtSlice.Labels[OwningGatewayNameLabel] = g.Name
					gEndPtSlice.Labels[OwningGatewayNamespaceLabel] = g.Namespace
					resources.Services = append(resources.Services, gSvc)
					resources.EndpointSlices = append(resources.EndpointSlices, gEndPtSlice)
				}
			}

			resources.Namespaces = append(resources.Namespaces, &corev1.Namespace{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "v1",
					Kind:       "Namespace",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "envoy-gateway",
				},
			}, &corev1.Namespace{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "v1",
					Kind:       "Namespace",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "default",
				},
			})

			if testName(inputFile) == "endpoint-fast-path" {
				for _, service := range resources.Services {
					backendEndpoints := endpoint.NewBackendEndpoints(ir.ServiceKey{
						Kind:      resource.KindService,
						Namespace: service.Namespace, Name: service.Name,
					},
						resources.GetEndpointSlicesForBackend(service.Namespace, service.Name, resource.KindService))
					backendEndpoints.Revision = 42
					resources.BackendEndpoints = append(resources.BackendEndpoints, *backendEndpoints)
				}
			}
			got, _ := translator.Translate(t.Context(), resources)
			require.NoError(t, field.SetValue(got, "LastTransitionTime", metav1.NewTime(time.Time{})))

			outputFilePath := strings.ReplaceAll(inputFile, ".in.yaml", ".out.yaml")
			out, err := yaml.Marshal(got)
			require.NoError(t, err)

			if test.OverrideTestData() {
				overrideOutputConfig(t, string(out), outputFilePath)
				return
			}

			output, err := os.ReadFile(outputFilePath)
			require.NoError(t, err)

			want := &TranslateResult{}
			mustUnmarshal(t, output, want)

			opts := []cmp.Option{
				cmpopts.IgnoreFields(metav1.Condition{}, "LastTransitionTime"),
				cmp.Transformer("ClearXdsEqual", xdsWithoutEqual),
				cmpopts.IgnoreTypes(ir.PrivateBytes{}),
				cmpopts.EquateEmpty(),
			}
			require.Empty(t, cmp.Diff(want, got, opts...))
		})
	}
}

func TestTranslateWithExtensionKinds(t *testing.T) {
	inputFiles, err := filepath.Glob(filepath.Join("testdata/extensions", "*.in.yaml"))
	require.NoError(t, err)

	for _, inputFile := range inputFiles {
		t.Run(testName(inputFile), func(t *testing.T) {
			input, err := os.ReadFile(inputFile)
			require.NoError(t, err)

			resources := &resource.Resources{}
			mustUnmarshal(t, input, resources)

			translator := &Translator{
				BootstrapValidator:     bootstrap.Validator{},
				GatewayControllerName:  egv1a1.GatewayControllerName,
				GatewayClassName:       "envoy-gateway-class",
				GlobalRateLimitEnabled: true,
				ExtensionGroupKinds: []schema.GroupKind{
					{Group: "foo.example.io", Kind: "Foo"},
					{Group: "bar.example.io", Kind: "Bar"},
					{Group: "storage.example.io", Kind: "S3Backend"},
					{Group: "compute.example.io", Kind: "LambdaBackend"},
					{Group: "custom.example.io", Kind: "HTTPRouteFilter"},
				},
				ExtensionBackendGroupKinds: []schema.GroupKind{
					{Group: "storage.example.io", Kind: "S3Backend"},
					{Group: "compute.example.io", Kind: "LambdaBackend"},
				},
				MergeGateways: IsMergeGatewaysEnabled(resources),
				Logger:        logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
			}

			// Add common test fixtures
			for i := 1; i <= 3; i++ {
				svcName := "service-" + strconv.Itoa(i)
				epSliceName := "endpointslice-" + strconv.Itoa(i)
				resources.Services = append(resources.Services,
					&corev1.Service{
						TypeMeta: metav1.TypeMeta{
							APIVersion: "v1",
							Kind:       "Service",
						},
						ObjectMeta: metav1.ObjectMeta{
							Namespace: "default",
							Name:      svcName,
						},
						Spec: corev1.ServiceSpec{
							ClusterIP: "1.1.1.1",
							Ports: []corev1.ServicePort{
								{
									Name:       "http",
									Port:       8080,
									TargetPort: intstr.IntOrString{IntVal: 8080},
									Protocol:   corev1.ProtocolTCP,
								},
								{
									Name:       "https",
									Port:       8443,
									TargetPort: intstr.IntOrString{IntVal: 8443},
									Protocol:   corev1.ProtocolTCP,
								},
								{
									Name:       "tcp",
									Port:       8163,
									TargetPort: intstr.IntOrString{IntVal: 8163},
									Protocol:   corev1.ProtocolTCP,
								},
								{
									Name:       "udp",
									Port:       8162,
									TargetPort: intstr.IntOrString{IntVal: 8162},
									Protocol:   corev1.ProtocolUDP,
								},
							},
						},
					},
				)
				resources.EndpointSlices = append(resources.EndpointSlices,
					&discoveryv1.EndpointSlice{
						TypeMeta: metav1.TypeMeta{
							APIVersion: "discovery.k8s.io/v1",
							Kind:       "EndpointSlice",
						},
						ObjectMeta: metav1.ObjectMeta{
							Name:      epSliceName,
							Namespace: "default",
							Labels: map[string]string{
								discoveryv1.LabelServiceName: svcName,
							},
						},
						AddressType: discoveryv1.AddressTypeIPv4,
						Ports: []discoveryv1.EndpointPort{
							{
								Name:     new("http"),
								Port:     new(int32(8080)),
								Protocol: new(corev1.ProtocolTCP),
							},
							{
								Name:     new("https"),
								Port:     new(int32(8443)),
								Protocol: new(corev1.ProtocolTCP),
							},
							{
								Name:     new("tcp"),
								Port:     new(int32(8163)),
								Protocol: new(corev1.ProtocolTCP),
							},
							{
								Name:     new("udp"),
								Port:     new(int32(8162)),
								Protocol: new(corev1.ProtocolUDP),
							},
						},
						Endpoints: []discoveryv1.Endpoint{
							{
								Addresses: []string{
									"7.7.7.7",
								},
								Conditions: discoveryv1.EndpointConditions{
									Ready: new(true),
								},
							},
						},
					},
				)
			}

			resources.Services = append(resources.Services,
				&corev1.Service{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "v1",
						Kind:       "Service",
					},
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "default",
						Name:      "mirror-service",
					},
					Spec: corev1.ServiceSpec{
						ClusterIP: "2.2.2.2",
						Ports: []corev1.ServicePort{
							{
								Port:       8080,
								TargetPort: intstr.IntOrString{IntVal: 8080},
								Protocol:   corev1.ProtocolTCP,
							},
						},
					},
				},
			)
			resources.EndpointSlices = append(resources.EndpointSlices,
				&discoveryv1.EndpointSlice{
					TypeMeta: metav1.TypeMeta{
						APIVersion: "discovery.k8s.io/v1",
						Kind:       "EndpointSlice",
					},
					ObjectMeta: metav1.ObjectMeta{
						Name:      "mirror-service-endpointslice",
						Namespace: "default",
						Labels: map[string]string{
							discoveryv1.LabelServiceName: "mirror-service",
						},
					},
					AddressType: discoveryv1.AddressTypeIPv4,
					Ports: []discoveryv1.EndpointPort{
						{
							Name:     new("http"),
							Port:     new(int32(8080)),
							Protocol: new(corev1.ProtocolTCP),
						},
					},
					Endpoints: []discoveryv1.Endpoint{
						{
							Addresses: []string{
								"7.6.5.4",
							},
							Conditions: discoveryv1.EndpointConditions{
								Ready: new(true),
							},
						},
					},
				},
			)

			svc := corev1.Service{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "v1",
					Kind:       "Service",
				},
				ObjectMeta: metav1.ObjectMeta{
					// Matches proxy.ExpectedResourceHashedName()
					Name:      fmt.Sprintf("%s-%s", config.EnvoyPrefix, utils.GetHashedName(string(translator.GatewayClassName), 48)),
					Namespace: translator.ControllerNamespace,
					Labels:    make(map[string]string),
				},
				Spec: corev1.ServiceSpec{
					ClusterIP: "6.7.8.9",
					Ports: []corev1.ServicePort{
						{
							Name:       "http",
							Port:       8080,
							TargetPort: intstr.IntOrString{IntVal: 8080},
							Protocol:   corev1.ProtocolTCP,
						},
					},
				},
			}

			endPtSlice := discoveryv1.EndpointSlice{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "discovery.k8s.io/v1",
					Kind:       "EndpointSlice",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      svc.Name,
					Namespace: svc.Namespace,
					Labels: map[string]string{
						discoveryv1.LabelServiceName: svc.Name,
					},
				},
				AddressType: discoveryv1.AddressTypeIPv4,
				Ports: []discoveryv1.EndpointPort{
					{
						Name:     new("http"),
						Port:     new(int32(8080)),
						Protocol: new(corev1.ProtocolTCP),
					},
				},
				Endpoints: []discoveryv1.Endpoint{
					{
						Addresses: []string{
							"7.6.5.4",
						},
						Conditions: discoveryv1.EndpointConditions{
							Ready: new(true),
						},
						Zone: new("zone1"),
					},
				},
			}

			if translator.MergeGateways {
				svc.Labels[OwningGatewayClassLabel] = string(translator.GatewayClassName)
				resources.Services = append(resources.Services, &svc)
				resources.EndpointSlices = append(resources.EndpointSlices, &endPtSlice)
			} else {
				for _, g := range resources.Gateways {
					if g == nil {
						panic("nil Gateway")
					}
					gSvc := svc.DeepCopy()
					gSvc.
						Labels[OwningGatewayNameLabel] = g.
						Name
					gSvc.Labels[OwningGatewayNamespaceLabel] = g.
						Namespace
					// Matches proxy.ExpectedResourceHashedName()
					gSvc.Name = fmt.Sprintf("%s-%s", config.EnvoyPrefix, utils.GetHashedName(fmt.Sprintf("%s/%s", g.Namespace, g.Name), 48))
					gEndPtSlice := endPtSlice.DeepCopy()
					gEndPtSlice.Name = gSvc.Name
					gEndPtSlice.Labels[discoveryv1.LabelServiceName] = gSvc.Name
					gEndPtSlice.Labels[OwningGatewayNameLabel] = g.Name
					gEndPtSlice.Labels[OwningGatewayNamespaceLabel] = g.Namespace
					resources.Services = append(resources.Services, gSvc)
					resources.EndpointSlices = append(resources.EndpointSlices, gEndPtSlice)
				}
			}

			resources.Namespaces = append(resources.Namespaces, &corev1.Namespace{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "v1",
					Kind:       "Namespace",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "envoy-gateway",
				},
			}, &corev1.Namespace{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "v1",
					Kind:       "Namespace",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "default",
				},
			})

			got, _ := translator.Translate(t.Context(), resources)
			require.NoError(t, field.SetValue(got, "LastTransitionTime", metav1.NewTime(time.Time{})))
			// Also fix lastTransitionTime in unstructured members
			for i := range got.ExtensionServerPolicies {
				field.SetMapValues(got.ExtensionServerPolicies[i].Object, "lastTransitionTime", nil)
			}

			outputFilePath := strings.ReplaceAll(inputFile, ".in.yaml", ".out.yaml")
			out, err := yaml.Marshal(got)
			require.NoError(t, err)

			if test.OverrideTestData() {
				require.NoError(t, file.Write(string(out), outputFilePath))
			}

			output, err := os.ReadFile(outputFilePath)
			require.NoError(t, err)

			want := &TranslateResult{}
			mustUnmarshal(t, output, want)

			opts := []cmp.Option{
				cmpopts.IgnoreFields(metav1.Condition{}, "LastTransitionTime"),
			}
			require.Empty(t, cmp.Diff(want, got, opts...))
		})
	}
}

func overrideOutputConfig(t *testing.T, data, filepath string) {
	t.Helper()
	file, err := os.OpenFile(filepath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	require.NoError(t, err)
	defer file.Close()
	write := bufio.NewWriter(file)
	_, err = write.WriteString(data)
	require.NoError(t, err)
	write.Flush()
}

func testName(inputFile string) string {
	_, fileName := filepath.Split(inputFile)
	return strings.TrimSuffix(fileName, ".in.yaml")
}

func TestIsValidHostname(t *testing.T) {
	type testcase struct {
		name     string
		hostname string
		err      string
	}

	translator := &Translator{}

	// Setting up a hostname that is 256+ characters for a test case that does not also trip the max label size
	veryLongHostname := "a"
	label := 0
	for i := 0; i < 256; i++ {
		if label > 10 {
			veryLongHostname += "."
			label = 0
		} else {
			veryLongHostname += string(veryLongHostname[0])
		}
		label++
	}
	veryLongHostname += ".com"

	testcases := []*testcase{
		{
			name:     "good-hostname",
			hostname: "example.test.com",
			err:      "",
		},
		{
			name:     "dot-prefix",
			hostname: ".example.test.com",
			err:      "hostname \".example.test.com\" is invalid: [a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')]",
		},
		{
			name:     "dot-suffix",
			hostname: "example.test.com.",
			err:      "hostname \"example.test.com.\" is invalid: [a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')]",
		},
		{
			name:     "ip-address",
			hostname: "192.168.254.254",
			err:      "hostname: \"192.168.254.254\" cannot be an ip address",
		},
		{
			name:     "dash-prefix",
			hostname: "-example.test.com",
			err:      "hostname \"-example.test.com\" is invalid: [a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')]",
		},
		{
			name:     "dash-suffix",
			hostname: "example.test.com-",
			err:      "hostname \"example.test.com-\" is invalid: [a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')]",
		},
		{
			name:     "invalid-symbol",
			hostname: "examp!e.test.com",
			err:      "hostname \"examp!e.test.com\" is invalid: [a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')]",
		},
		{
			name:     "long-label",
			hostname: "example.aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.com",
			err:      "label: \"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\" in hostname \"example.aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.com\" cannot exceed 63 characters",
		},
		{
			name:     "long-label-last-index",
			hostname: "example.abc.commmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmm",
			err:      "label: \"commmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmm\" in hostname \"example.abc.commmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmmm\" cannot exceed 63 characters",
		},
		{
			name:     "way-too-long-hostname",
			hostname: veryLongHostname,
			err:      fmt.Sprintf("hostname %q is invalid: [must be no more than 253 characters]", veryLongHostname),
		},
		{
			name:     "empty-hostname",
			hostname: "",
			err:      "hostname \"\" is invalid: [a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')]",
		},
		{
			name:     "double-dot",
			hostname: "example..test.com",
			err:      "hostname \"example..test.com\" is invalid: [a lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com', regex used for validation is '[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*')]",
		},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			err := translator.validateHostname(tc.hostname)
			if tc.err == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tc.err)
			}
		})
	}
}

func TestIsValidCrossNamespaceRef(t *testing.T) {
	type testcase struct {
		name           string
		from           crossNamespaceFrom
		to             crossNamespaceTo
		referenceGrant *gwapiv1b1.ReferenceGrant
		want           bool
	}

	baseCase := func() *testcase {
		return &testcase{
			name: "reference covered by reference grant (all resources of kind)",
			from: crossNamespaceFrom{
				group:     "gateway.networking.k8s.io",
				kind:      "Gateway",
				namespace: "envoy-gateway-system",
			},
			to: crossNamespaceTo{
				group:     "",
				kind:      "Secret",
				namespace: "default",
				name:      "tls-secret-1",
			},
			referenceGrant: &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "referencegrant-1",
					Namespace: "default",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{
						{
							Group:     "gateway.networking.k8s.io",
							Kind:      "Gateway",
							Namespace: "envoy-gateway-system",
						},
					},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Group: "",
							Kind:  "Secret",
						},
					},
				},
			},
			want: true,
		}
	}

	mutateBaseCase := func(modify func(*testcase)) *testcase {
		tc := baseCase()
		modify(tc)
		return tc
	}

	testcases := []*testcase{
		baseCase(),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference covered by reference grant (named resource)"
			tc.referenceGrant.Spec.To[0].Name = ObjectNamePtr("tls-secret-1")
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "no reference grants"
			tc.referenceGrant = nil
			tc.want = false
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference not covered by reference grant (wrong from namespace)"
			tc.referenceGrant.Spec.From[0].Namespace = "wrong-namespace"
			tc.want = false
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference not covered by reference grant (wrong from kind)"
			tc.referenceGrant.Spec.From[0].Kind = "WrongKind"
			tc.want = false
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference not covered by reference grant (wrong from group)"
			tc.referenceGrant.Spec.From[0].Group = "wrong.group.k8s.io"
			tc.want = false
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference not covered by reference grant (wrong to name)"
			tc.referenceGrant.Spec.To[0].Name = ObjectNamePtr("wrong-name")
			tc.want = false
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference not covered by reference grant (wrong to namespace)"
			tc.referenceGrant.Namespace = "wrong-namespace"
			tc.want = false
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference not covered by reference grant (wrong to kind)"
			tc.referenceGrant.Spec.To[0].Kind = "WrongKind"
			tc.want = false
		}),
		mutateBaseCase(func(tc *testcase) {
			tc.name = "reference not covered by reference grant (wrong to group)"
			tc.referenceGrant.Spec.To[0].Group = "wrong.group.k8s.io"
			tc.want = false
		}),
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			var referenceGrants []*gwapiv1b1.ReferenceGrant
			if tc.referenceGrant != nil {
				referenceGrants = append(referenceGrants, tc.referenceGrant)
			}

			assert.Equal(t, tc.want, isCrossNamespaceReferencePermitted(tc.from, tc.to, referenceGrants))
		})
	}
}

func TestServicePortToContainerPort(t *testing.T) {
	testCases := []struct {
		servicePort          int32
		containerPort        int32
		envoyProxy           *egv1a1.EnvoyProxy
		runningOnHost        bool
		infraManagedRemotely bool
	}{
		{
			servicePort:   99,
			containerPort: 10099,
			envoyProxy:    nil,
		},
		{
			servicePort:   1023,
			containerPort: 11023,
			envoyProxy:    nil,
		},
		{
			servicePort:   1024,
			containerPort: 1024,
			envoyProxy:    nil,
		},
		{
			servicePort:   8080,
			containerPort: 8080,
			envoyProxy:    nil,
		},
		{
			servicePort:   99,
			containerPort: 10099,
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
					},
				},
			},
		},
		{
			servicePort:   99,
			containerPort: 10099,
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							UseListenerPortAsContainerPort: new(false),
						},
					},
				},
			},
		},
		{
			servicePort:   99,
			containerPort: 99,
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							UseListenerPortAsContainerPort: new(true),
						},
					},
				},
			},
		},
		{
			servicePort:          99,
			containerPort:        99,
			infraManagedRemotely: true,
		},
		{
			servicePort:   99,
			containerPort: 99,
			runningOnHost: true,
		},
	}
	for i, tc := range testCases {
		t.Run(fmt.Sprintf("%d", i), func(t *testing.T) {
			translator := &Translator{RunningOnHost: tc.runningOnHost, InfraRemotelyManaged: tc.infraManagedRemotely}
			got := translator.servicePortToContainerPort(tc.servicePort, tc.envoyProxy)
			assert.Equal(t, tc.containerPort, got)
		})
	}
}

var _ wasm.Cache = &mockWasmCache{}

type mockWasmCache struct{}

func (m *mockWasmCache) Start(_ context.Context) {}

func (m *mockWasmCache) Get(downloadURL string, options *wasm.GetOptions) (url, checksum string, err error) {
	// This is a mock implementation of the wasm.Cache.Get method.
	sha := sha256.Sum256([]byte(downloadURL))
	hashedName := hex.EncodeToString(sha[:])
	salt := []byte("salt")
	salt = append(salt, hashedName...)
	sha = sha256.Sum256(salt)
	checksum = hex.EncodeToString(sha[:])
	if options.Checksum != "" && checksum != options.Checksum {
		return "", "", fmt.Errorf("module downloaded from %v has checksum %v, which does not match: %v", downloadURL, checksum, options.Checksum)
	}
	return fmt.Sprintf("https://envoy-gateway.envoy-gateway-system.svc.cluster.local:18002/%s.wasm", hashedName), checksum, nil
}

func (m *mockWasmCache) Cleanup() {}

// ir.Xds implements a custom Equal method which ensures exact equality, even
// over redacted fields. This function is used to remove the Equal method from
// the type, but ensure that the set of fields is the same.
// This allows us to use cmp.Diff to compare the types with field-level cmpopts.
func xdsWithoutEqual(a *ir.Xds) any {
	ret := struct {
		ReadyListener           *ir.ReadyListener
		AccessLog               *ir.AccessLog
		Tracing                 *ir.Tracing
		Metrics                 *ir.Metrics
		HealthCheckLog          *ir.ProxyHealthCheckLog
		DrainStrategy           egv1a1.DrainStrategy
		HTTP                    []*ir.HTTPListener
		TCP                     []*ir.TCPListener
		UDP                     []*ir.UDPListener
		EnvoyPatchPolicies      []*ir.EnvoyPatchPolicy
		FilterOrder             []egv1a1.FilterPosition
		GlobalResources         *ir.GlobalResources
		ExtensionServerPolicies []*ir.UnstructuredRef
		ExtensionResources      []*ir.UnstructuredRef
		BackendClusters         []*ir.BackendCluster
		ExtensionBackends       []*ir.ExtensionBackend
		CACertificates          []*ir.CACertificateEntry
		ClientCertificates      []*ir.TLSCertificate
	}{
		ReadyListener:           a.ReadyListener,
		AccessLog:               a.AccessLog,
		Tracing:                 a.Tracing,
		Metrics:                 a.Metrics,
		HealthCheckLog:          a.HealthCheckLog,
		DrainStrategy:           a.DrainStrategy,
		HTTP:                    a.HTTP,
		TCP:                     a.TCP,
		UDP:                     a.UDP,
		EnvoyPatchPolicies:      a.EnvoyPatchPolicies,
		FilterOrder:             a.FilterOrder,
		GlobalResources:         a.GlobalResources,
		ExtensionServerPolicies: a.ExtensionServerPolicies,
		ExtensionResources:      a.ExtensionResources,
		BackendClusters:         a.BackendClusters,
		ExtensionBackends:       a.ExtensionBackends,
		CACertificates:          a.CACertificates,
		ClientCertificates:      a.ClientCertificates,
	}

	// Ensure we didn't drop an exported field.
	ta, tr := reflect.TypeOf(*a), reflect.TypeOf(ret)
	for i := 0; i < ta.NumField(); i++ {
		aField := ta.Field(i)
		if rField, ok := tr.FieldByName(aField.Name); !ok || aField.Type != rField.Type {
			// We panic here because this is test code, and it would be hard to
			// plumb the error out.
			panic(fmt.Sprintf("field %q is missing or has wrong type in the ir.Xds mirror", aField.Name))
		}
	}

	return ret
}

func TestGetRelevantGatewaysClearsStaleEnvoyProxyWarning(t *testing.T) {
	staleWarning := metav1.Condition{
		Type:    string(egv1a1.EnvoyProxyConditionWarning),
		Status:  metav1.ConditionTrue,
		Reason:  string(egv1a1.EnvoyProxyReasonInvalidField),
		Message: "The following invalid fields were ignored: filterOrder: cycle",
	}
	// newProxy returns an EnvoyProxy that is invalid as a whole, carrying the warning from a
	// previous translation in which it was accepted with an ignored invalid field.
	newProxy := func(namespace string, ancestor gwapiv1.ParentReference) *egv1a1.EnvoyProxy {
		return &egv1a1.EnvoyProxy{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "proxy"},
			Spec: egv1a1.EnvoyProxySpec{
				Provider: &egv1a1.EnvoyProxyProvider{
					Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
					Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
						EnvoyService: &egv1a1.KubernetesServiceSpec{Type: new(egv1a1.ServiceType("foo"))},
					},
				},
			},
			Status: egv1a1.EnvoyProxyStatus{Ancestors: []egv1a1.EnvoyProxyAncestorStatus{{
				AncestorRef: ancestor,
				Conditions:  []metav1.Condition{staleWarning},
			}}},
		}
	}
	conditionTypes := func(ep *egv1a1.EnvoyProxy) []string {
		require.Len(t, ep.Status.Ancestors, 1)
		types := make([]string, 0, len(ep.Status.Ancestors[0].Conditions))
		for _, c := range ep.Status.Ancestors[0].Conditions {
			types = append(types, c.Type)
		}
		return types
	}

	translator := &Translator{
		GatewayClassName:   "eg",
		BootstrapValidator: bootstrap.Validator{},
		Logger:             logging.DefaultLogger(os.Stdout, egv1a1.LogLevelInfo),
	}

	t.Run("GatewayClass", func(t *testing.T) {
		ep := newProxy("envoy-gateway-system", gwapiv1.ParentReference{
			Group: GroupPtr(gwapiv1.GroupName),
			Kind:  KindPtr(resource.KindGatewayClass),
			Name:  "eg",
		})
		translator.GetRelevantGateways(&resource.Resources{
			GatewayClass:              &gwapiv1.GatewayClass{ObjectMeta: metav1.ObjectMeta{Name: "eg"}},
			EnvoyProxyForGatewayClass: ep,
		})
		require.Equal(t, []string{string(egv1a1.EnvoyProxyConditionAccepted)}, conditionTypes(ep))
	})

	t.Run("Gateway", func(t *testing.T) {
		ep := newProxy("default", gwapiv1.ParentReference{
			Group:     GroupPtr(gwapiv1.GroupName),
			Kind:      KindPtr(resource.KindGateway),
			Name:      "gateway",
			Namespace: NamespacePtr("default"),
		})
		translator.GetRelevantGateways(&resource.Resources{
			EnvoyProxiesForGateways: []*egv1a1.EnvoyProxy{ep},
			Gateways: []*gwapiv1.Gateway{{
				ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "gateway"},
				Spec: gwapiv1.GatewaySpec{
					GatewayClassName: "eg",
					Infrastructure: &gwapiv1.GatewayInfrastructure{
						ParametersRef: &gwapiv1.LocalParametersReference{
							Group: gwapiv1.Group(egv1a1.GroupVersion.Group),
							Kind:  egv1a1.KindEnvoyProxy,
							Name:  "proxy",
						},
					},
				},
			}},
		})
		require.Equal(t, []string{string(egv1a1.EnvoyProxyConditionAccepted)}, conditionTypes(ep))
	})
}

func TestInitIRsFailedGatewayKeepsEnvoyProxyConfig(t *testing.T) {
	gwCtx := &GatewayContext{Gateway: &gwapiv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant-a", Name: "gateway-1"},
	}}
	gwCtx.envoyProxy = &egv1a1.EnvoyProxy{
		Spec: egv1a1.EnvoyProxySpec{
			Provider: &egv1a1.EnvoyProxyProvider{
				Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
				Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
					EnvoyServiceAccount: &egv1a1.KubernetesServiceAccountSpec{Name: func() *string { s := "custom-sa"; return &s }()},
				},
			},
		},
	}

	translator := &Translator{
		GatewayClassName:     "eg",
		ControllerNamespace:  "envoy-gateway-system",
		GatewayNamespaceMode: true,
	}
	_, infraIR := translator.InitIRs(nil, []*GatewayContext{gwCtx})
	require.Equal(t, gwCtx.envoyProxy, infraIR["tenant-a/gateway-1"].Proxy.Config)

	translator.GatewayNamespaceMode = false
	_, infraIR = translator.InitIRs(nil, []*GatewayContext{gwCtx})
	require.Nil(t, infraIR["tenant-a/gateway-1"].Proxy.Config)
}
