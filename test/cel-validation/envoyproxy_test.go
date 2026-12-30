// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

//go:build celvalidation

package celvalidation

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
)

func TestEnvoyProxyProvider(t *testing.T) {
	ctx := context.Background()
	baseEnvoyProxy := egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "proxy",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.EnvoyProxySpec{},
	}

	cases := []struct {
		desc         string
		mutate       func(envoy *egv1a1.EnvoyProxy)
		mutateStatus func(envoy *egv1a1.EnvoyProxy)
		wantErrors   []string
	}{
		{
			desc:       "nil provider",
			mutate:     func(_ *egv1a1.EnvoyProxy) {},
			wantErrors: []string{},
		},
		{
			desc: "unsupported provider",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: "foo",
					},
				}
			},
			wantErrors: []string{"Unsupported value: \"foo\": supported values: \"Kubernetes\", \"Host\""},
		},
		{
			desc: "invalid service type",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type: new(egv1a1.ServiceType("foo")),
							},
						},
					},
				}
			},
			wantErrors: []string{"Unsupported value: \"foo\": supported values: \"ClusterIP\", \"LoadBalancer\", \"NodePort\""},
		},
		{
			desc: "allocateLoadBalancerNodePorts-pass-case1",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:                          new(egv1a1.ServiceTypeLoadBalancer),
								AllocateLoadBalancerNodePorts: new(true),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "allocateLoadBalancerNodePorts-pass-case2",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type: new(egv1a1.ServiceTypeClusterIP),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "allocateLoadBalancerNodePorts-fail",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:                          new(egv1a1.ServiceTypeClusterIP),
								AllocateLoadBalancerNodePorts: new(true),
							},
						},
					},
				}
			},
			wantErrors: []string{"allocateLoadBalancerNodePorts can only be set for LoadBalancer type"},
		},
		{
			desc: "loadBalancerSourceRanges-pass-case1",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:                     new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerSourceRanges: []string{"1.1.1.1/32", "2001:db8::/32"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "loadBalancerSourceRanges-pass-case2",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:                     new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerSourceRanges: []string{"2001:db8::/32"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "loadBalancerSourceRanges-pass-case3",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type: new(egv1a1.ServiceTypeClusterIP),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "loadBalancerSourceRanges-fail",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:                     new(egv1a1.ServiceTypeClusterIP),
								LoadBalancerSourceRanges: []string{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{"loadBalancerSourceRanges can only be set for LoadBalancer type"},
		},
		{
			desc: "loadBalancerSourceRanges-invalid-cidr",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:                     new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerSourceRanges: []string{"not-a-cidr"},
							},
						},
					},
				}
			},
			wantErrors: []string{"must be of type cidr"},
		},
		{
			desc: "loadBalancerSourceRanges-too-many-items",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				sourceRanges := make([]string, 513)
				for i := range sourceRanges {
					sourceRanges[i] = "10.0.0.0/8"
				}
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:                     new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerSourceRanges: sourceRanges,
							},
						},
					},
				}
			},
			wantErrors: []string{"Too many: 513: must have at most 512 items"},
		},
		{
			desc: "ServiceTypeLoadBalancer-with-valid-IP",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:           new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerIP: new("20.205.243.166"), // github ip for test only
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ServiceTypeLoadBalancer-with-empty-IP",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type: new(egv1a1.ServiceTypeLoadBalancer),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ServiceTypeLoadBalancer-with-invalid-IP",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:           new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerIP: new("1.2.3.4."),
							},
						},
					},
				}
			},
			wantErrors: []string{"loadBalancerIP must be a valid IPv4 address"},
		},
		{
			desc: "ServiceTypeLoadBalancer-with-invalid-IP",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:           new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerIP: new("a.b.c.d"),
							},
						},
					},
				}
			},
			wantErrors: []string{"loadBalancerIP must be a valid IPv4 address"},
		},
		{
			desc: "ServiceTypeLoadBalancer-with-IPv6-IP",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:           new(egv1a1.ServiceTypeLoadBalancer),
								LoadBalancerIP: new("2001:db8::68"),
							},
						},
					},
				}
			},
			wantErrors: []string{"loadBalancerIP must be a valid IPv4 address"},
		},
		{
			desc: "ServiceTypeClusterIP-with-empty-IP",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type: new(egv1a1.ServiceTypeClusterIP),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "PDB-with-invalid-spec",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyPDB: &egv1a1.KubernetesPodDisruptionBudgetSpec{
								MinAvailable:   &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
								MaxUnavailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
							},
						},
					},
				}
			},
			wantErrors: []string{"only one of minAvailable or maxUnavailable can be specified"},
		},
		{
			desc: "PDB-with-passing-spec",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyPDB: &egv1a1.KubernetesPodDisruptionBudgetSpec{
								MaxUnavailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ServiceTypeClusterIP-with-LoadBalancerIP",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyService: &egv1a1.KubernetesServiceSpec{
								Type:           new(egv1a1.ServiceTypeClusterIP),
								LoadBalancerIP: new("20.205.243.166"), // github ip for test only
							},
						},
					},
				}
			},
			wantErrors: []string{"loadBalancerIP can only be set for LoadBalancer type"},
		},
		{
			desc: "invalid-ProxyAccessLogFormat",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				invalidType := egv1a1.ProxyAccessLogFormatType("foo")
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: &invalidType,
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Unsupported value: \"foo\": supported values: \"Text\", \"JSON\""},
		},
		{
			desc: "ProxyAccessLogFormat-with-TypeText-but-no-text",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
											File: &egv1a1.FileEnvoyProxyAccessLog{
												Path: "foo/bar",
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If AccessLogFormat type is Text, text field needs to be set"},
		},
		{
			desc: "ProxyAccessLogFormat-with-TypeJSON-but-no-json",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeJSON),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
											File: &egv1a1.FileEnvoyProxyAccessLog{
												Path: "foo/bar",
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If AccessLogFormat type is JSON, json field needs to be set"},
		},
		{
			desc: "ProxyAccessLogFormat-with-TypeJSON-but-got-text",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeJSON),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
											File: &egv1a1.FileEnvoyProxyAccessLog{
												Path: "foo/bar",
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If AccessLogFormat type is JSON, json field needs to be set"},
		},
		{
			desc: "ProxyAccessLogSink-with-TypeALS-but-no-als",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeJSON),
										JSON: map[string]string{
											"foo": "bar",
										},
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If AccessLogSink type is ALS, als field needs to be set"},
		},
		{
			desc: "ProxyAccessLogSink-with-TypeFile-but-no-file",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If AccessLogSink type is File, file field needs to be set"},
		},
		{
			desc: "ProxyAccessLogSink-with-TypeOpenTelemetry-but-no-openTelemetry",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If AccessLogSink type is OpenTelemetry, openTelemetry field needs to be set"},
		},
		{
			desc: "ProxyAccessLog-settings-pass",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
											File: &egv1a1.FileEnvoyProxyAccessLog{
												Path: "foo/bar",
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "accesslog-ALS",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "fake-service",
																Port: new(gwapiv1.PortNumber(9000)),
															},
														},
													},
												},
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
											},
										},
									},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "invalid-accesslog-ALS-type",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "fake-service",
																Port: new(gwapiv1.PortNumber(9000)),
															},
														},
													},
												},
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeTCP,
												HTTP: &egv1a1.ALSEnvoyProxyHTTPAccessLogConfig{},
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"The http field may only be set when type is HTTP."},
		},
		{
			desc: "invalid-accesslog-ALS-backendrefs",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "fake-service",
																Kind: new(gwapiv1.Kind("foo")),
															},
														},
													},
												},
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"Invalid value:",
				": BackendRefs only support Service and Backend kind.",
			},
		},
		{
			desc: "invalid-accesslog-ALS-backendrefs-group",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name:  "fake-service",
																Group: new(gwapiv1.Group("foo")),
															},
														},
													},
												},
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"BackendRefs only support Core and gateway.envoyproxy.io group."},
		},
		{
			desc: "invalid-accesslog-ALS-no-backendrefs",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"Invalid value:",
				": must have at least one backend in backendRefs",
			},
		},
		{
			desc: "invalid-accesslog-ALS-empty-backendrefs",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{},
												},
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"must have at least one backend in backendRefs"},
		},
		{
			desc: "accesslog-OpenTelemetry",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "otel-collector",
																Port: new(gwapiv1.PortNumber(4317)),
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
					},
				}
			},
		},
		{
			desc: "accesslog-OpenTelemetry-resources",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "otel-collector",
																Port: new(gwapiv1.PortNumber(4317)),
															},
														},
													},
												},
												Resources: map[string]string{
													"service.name": "eg",
												},
											},
										},
									},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "accesslog-OpenTelemetry-resourceAttributes",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "otel-collector",
																Port: new(gwapiv1.PortNumber(4317)),
															},
														},
													},
												},
												ResourceAttributes: map[string]string{
													"service.name": "eg",
												},
											},
										},
									},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "accesslog-OpenTelemetry-resources-and-resourceAttributes",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "otel-collector",
																Port: new(gwapiv1.PortNumber(4317)),
															},
														},
													},
												},
												Resources: map[string]string{
													"service.name": "eg",
												},
												ResourceAttributes: map[string]string{
													"service.version": "1.0",
												},
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"either resources or resourceAttributes can be set, not both"},
		},
		{
			desc: "invalid-accesslog-backendref",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "fake-service",
																Kind: new(gwapiv1.Kind("foo")),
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
					},
				}
			},
			wantErrors: []string{
				"Invalid value:",
				": BackendRefs only support Service and Backend kind.",
			},
		},
		{
			desc: "invalid-accesslog-backendref-group",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name:  "fake-service",
																Group: new(gwapiv1.Group("foo")),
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
					},
				}
			},
			wantErrors: []string{"BackendRefs only support Core and gateway.envoyproxy.io group."},
		},
		{
			desc: "accesslog-backendref",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "fake-service",
																Kind: new(gwapiv1.Kind("Service")),
																Port: new(gwapiv1.PortNumber(8080)),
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
					},
				}
			},
		},
		{
			desc: "accesslog-backendref-empty-kind",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "fake-service",
																Port: new(gwapiv1.PortNumber(8080)),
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
					},
				}
			},
		},
		{
			desc: "accesslog-backend-empty",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Type: new(egv1a1.ProxyAccessLogFormatTypeText),
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type:          egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"host or backendRefs needs to be set"},
		},
		{
			desc: "ProxyMetricSink-with-TypeOpenTelemetry-but-no-openTelemetry",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If MetricSink type is OpenTelemetry, openTelemetry field needs to be set"},
		},
		{
			desc: "ProxyMetrics-sinks-pass",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name: "otel-collector",
														Port: new(gwapiv1.PortNumber(4317)),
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
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-clusterStatName-valid",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							ClusterStatName: new("%ROUTE_KIND%/%ROUTE_NAMESPACE%/%ROUTE_NAME%/rule/%ROUTE_RULE_NAME%/%ROUTE_RULE_NUMBER%|%BACKEND_REFS%"),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-clusterStatName-unterminated-operator",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							ClusterStatName: new("%ROUTE_KIND%/%ROUTE_NAMESPACE%/%ROUTE_NAME%/rule/%ROUTE_RULE_NAME/%ROUTE_RULE_NUMBER%"),
						},
					},
				}
			},
			wantErrors: []string{
				"clusterStatName contains an unsupported or unterminated operator",
			},
		},
		{
			desc: "ProxyMetrics-clusterStatName-unsupported-operator",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							ClusterStatName: new("%ROUTE_KIND%/%GATEWAY_NAME%"),
						},
					},
				}
			},
			wantErrors: []string{
				"clusterStatName contains an unsupported or unterminated operator",
			},
		},
		{
			desc: "ProxyMetrics-clusterStatName-stray-percent",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							ClusterStatName: new("%ROUTE_NAME%/100%"),
						},
					},
				}
			},
			wantErrors: []string{
				"clusterStatName contains an unsupported or unterminated operator",
			},
		},
		{
			desc: "ProxyMetrics-grpcStats-empty",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-none",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsNone),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-all-replace-dots",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats:           new(egv1a1.GRPCPerMethodStatsAll),
								ReplaceDotsInServiceName: new(true),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-unset-replace-dots",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								ReplaceDotsInServiceName: new(true),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-none-replace-dots-false",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats:           new(egv1a1.GRPCPerMethodStatsNone),
								ReplaceDotsInServiceName: new(false),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-allowlist",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-none-upstream-stats",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats:      new(egv1a1.GRPCPerMethodStatsNone),
								EnableUpstreamStats: new(true),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-allowlist-upstream-stats",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats:      new(egv1a1.GRPCPerMethodStatsAllowlist),
								EnableUpstreamStats: new(true),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-allowlist-without-methods",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
							},
						},
					},
				}
			},
			wantErrors: []string{"methodAllowlist must be set if and only if perMethodStats is Allowlist"},
		},
		{
			desc: "ProxyMetrics-grpcStats-none-with-allowlist",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsNone),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"methodAllowlist must be set if and only if perMethodStats is Allowlist"},
		},
		{
			desc: "ProxyMetrics-grpcStats-all-with-allowlist",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAll),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"methodAllowlist must be set if and only if perMethodStats is Allowlist"},
		},
		{
			desc: "ProxyMetrics-grpcStats-unset-with-allowlist",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"methodAllowlist must be set if and only if perMethodStats is Allowlist"},
		},
		{
			desc: "ProxyMetrics-grpcStats-none-replace-dots",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats:           new(egv1a1.GRPCPerMethodStatsNone),
								ReplaceDotsInServiceName: new(true),
							},
						},
					},
				}
			},
			wantErrors: []string{"replaceDotsInServiceName does not apply when perMethodStats is None"},
		},
		{
			desc: "ProxyMetrics-grpcStats-allowlist-replace-dots",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats:           new(egv1a1.GRPCPerMethodStatsAllowlist),
								ReplaceDotsInServiceName: new(true),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-grpcStats-duplicate-service",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing"}},
									{Service: "foo.v1.BarService", Methods: []string{"ListThings"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Duplicate value"},
		},
		{
			desc: "ProxyMetrics-grpcStats-duplicate-method",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{"GetThing", "GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Duplicate value"},
		},
		{
			desc: "ProxyMetrics-grpcStats-no-methods",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"should have at least 1 items"},
		},
		{
			desc: "ProxyMetrics-grpcStats-empty-method",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{""}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"should be at least 1 chars long"},
		},
		{
			desc: "ProxyMetrics-grpcStats-empty-service",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "", Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"should be at least 1 chars long"},
		},
		{
			desc: "ProxyMetrics-grpcStats-service-too-long",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: strings.Repeat("a", 1025), Methods: []string{"GetThing"}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Too long"},
		},
		{
			desc: "ProxyMetrics-grpcStats-method-too-long",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: []string{strings.Repeat("a", 257)}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Too long"},
		},
		{
			desc: "ProxyMetrics-grpcStats-too-many-services",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				services := make([]egv1a1.GRPCServiceMethods, 65)
				for i := range services {
					services[i] = egv1a1.GRPCServiceMethods{Service: fmt.Sprintf("foo.v1.Service%d", i), Methods: []string{"GetThing"}}
				}
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats:  new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: services,
							},
						},
					},
				}
			},
			wantErrors: []string{"Too many: 65: must have at most 64 items"},
		},
		{
			desc: "ProxyMetrics-grpcStats-too-many-methods",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				methods := make([]string, 65)
				for i := range methods {
					methods[i] = fmt.Sprintf("Method%d", i)
				}
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsAllowlist),
								MethodAllowlist: []egv1a1.GRPCServiceMethods{
									{Service: "foo.v1.BarService", Methods: methods},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Too many: 65: must have at most 64 items"},
		},
		{
			desc: "ProxyMetrics-grpcStats-unknown-mode",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							GRPCStats: &egv1a1.ProxyGRPCStats{
								PerMethodStats: new(egv1a1.GRPCPerMethodStatsType("Some")),
							},
						},
					},
				}
			},
			wantErrors: []string{"Unsupported value: \"Some\""},
		},
		{
			desc: "ProxyMetrics-sinks-backend-empty",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type:          egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"host or backendRefs needs to be set"},
		},
		{
			desc: "ProxyMetrics-sinks-backendref",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name: "fake-service",
														Port: new(gwapiv1.PortNumber(8080)),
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
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-sinks-backendref-empty-kind",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name: "fake-service",
														Port: new(gwapiv1.PortNumber(8080)),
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
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyMetrics-sinks-invalid-backendref",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name: "fake-service",
														Kind: new(gwapiv1.Kind("foo")),
														Port: new(gwapiv1.PortNumber(8080)),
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
			},
			wantErrors: []string{"BackendRefs only support Service and Backend kind."},
		},
		{
			desc: "ProxyMetrics-sinks-invalid-backendref-group",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name:  "fake-service",
														Group: new(gwapiv1.Group("foo")),
														Port:  new(gwapiv1.PortNumber(8080)),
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
			},
			wantErrors: []string{"BackendRefs only support Core and gateway.envoyproxy.io group."},
		},
		{
			desc: "invalid-tracing-backendref-invalid-kind",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "fake-service",
												Kind: new(gwapiv1.Kind("foo")),
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"BackendRefs only support Service and Backend kind."},
		},
		{
			desc: "tracing-backendref-empty-kind",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "fake-service",
												Port: new(gwapiv1.PortNumber(8080)),
											},
										},
									},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "tracing-backendref",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "fake-service",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(8080)),
											},
										},
									},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "tracing-empty-backend",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
							},
						},
					},
				}
			},
			wantErrors: []string{"host or backendRefs needs to be set"},
		},
		{
			desc: "valid-tracing-service-name",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "fake-service",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(880)),
											},
										},
									},
								},
								ServiceName: new("my-custom-service"),
							},
						},
					},
				}
			},
		},
		{
			desc: "invalid-tracing-empty-service-name",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "fake-service",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(880)),
											},
										},
									},
								},
								ServiceName: new(""),
							},
						},
					},
				}
			},
			wantErrors: []string{"serviceName cannot be empty if provided"},
		},
		{
			desc: "ALS access log with http1 backendSettings is rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "als-service",
																Port: new(gwapiv1.PortNumber(9000)),
															},
														},
													},
													BackendSettings: &egv1a1.BackendSettings{
														ClusterSettings: egv1a1.ClusterSettings{
															HTTP1: &egv1a1.BackendHTTP1Settings{},
														},
													},
												},
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"http1 is not supported for ALS backends, which always use gRPC."},
		},
		{
			desc: "OpenTelemetry access log with http1 backendSettings is rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
											OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name: "otel-log-service",
																Port: new(gwapiv1.PortNumber(4317)),
															},
														},
													},
													BackendSettings: &egv1a1.BackendSettings{
														ClusterSettings: egv1a1.ClusterSettings{
															HTTP1: &egv1a1.BackendHTTP1Settings{},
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
				}
			},
			wantErrors: []string{"http1 is not supported for OpenTelemetry access log backends, which always use gRPC."},
		},
		{
			desc: "OpenTelemetry metrics sink with http1 backendSettings is rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name: "otel-metrics-service",
														Port: new(gwapiv1.PortNumber(4317)),
													},
												},
											},
											BackendSettings: &egv1a1.BackendSettings{
												ClusterSettings: egv1a1.ClusterSettings{
													HTTP1: &egv1a1.BackendHTTP1Settings{},
												},
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"http1 is not supported for OpenTelemetry metrics backends, which always use gRPC."},
		},
		{
			desc: "OpenTelemetry tracing provider with http1 backendSettings is rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "tracing-service",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
									BackendSettings: &egv1a1.BackendSettings{
										ClusterSettings: egv1a1.ClusterSettings{
											HTTP1: &egv1a1.BackendHTTP1Settings{},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"http1 is not supported for OpenTelemetry tracing backends, which use gRPC."},
		},
		{
			desc: "Zipkin tracing provider with http1 backendSettings is accepted",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeZipkin,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "zipkin-service",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(9411)),
											},
										},
									},
									BackendSettings: &egv1a1.BackendSettings{
										ClusterSettings: egv1a1.ClusterSettings{
											HTTP1: &egv1a1.BackendHTTP1Settings{},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyHpa-maxReplicas-is-required",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{},
						},
					},
				}
			},
			wantErrors: []string{"spec.provider.kubernetes.envoyHpa.maxReplicas: Required value"},
		},
		{
			desc: "ProxyHpa-minReplicas-less-than-0",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
								MinReplicas: new(int32(-1)),
								MaxReplicas: new(int32(2)),
							},
						},
					},
				}
			},
			wantErrors: []string{"minReplicas must be greater than 0"},
		},
		{
			desc: "ProxyHpa-maxReplicas-less-than-0",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
								MaxReplicas: new(int32(-1)),
							},
						},
					},
				}
			},
			wantErrors: []string{"maxReplicas must be greater than 0"},
		},
		{
			desc: "ProxyHpa-maxReplicas-less-than-minReplicas",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
								MinReplicas: new(int32(5)),
								MaxReplicas: new(int32(2)),
							},
						},
					},
				}
			},
			wantErrors: []string{"maxReplicas cannot be less than minReplicas"},
		},
		{
			desc: "ProxyHpa-maxReplicas-equals-to-minReplicas",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
								MinReplicas: new(int32(2)),
								MaxReplicas: new(int32(2)),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyHpa-valid",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
								MinReplicas: new(int32(5)),
								MaxReplicas: new(int32(10)),
							},
						},
					},
				}
			},
		},
		{
			desc: "ProxyFilterOrder-with-before-and-after",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					FilterOrder: []egv1a1.FilterPosition{
						{
							Name:   egv1a1.EnvoyFilterRateLimit,
							Before: new(egv1a1.EnvoyFilterCORS),
							After:  new(egv1a1.EnvoyFilterBasicAuth),
						},
					},
				}
			},
			wantErrors: []string{"only one of before or after can be specified"},
		},
		{
			desc: "ProxyFilterOrder-without-before-or-after",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					FilterOrder: []egv1a1.FilterPosition{
						{
							Name: egv1a1.EnvoyFilterRateLimit,
						},
					},
				}
			},
			wantErrors: []string{"one of before or after must be specified"},
		},
		{
			desc: "ProxyFilterOrder-with-before",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					FilterOrder: []egv1a1.FilterPosition{
						{
							Name:   egv1a1.EnvoyFilterRateLimit,
							Before: new(egv1a1.EnvoyFilterCORS),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ProxyFilterOrder-with-after",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					FilterOrder: []egv1a1.FilterPosition{
						{
							Name:  egv1a1.EnvoyFilterRateLimit,
							After: new(egv1a1.EnvoyFilterBasicAuth),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "EnvoyDeployment-and-EnvoyDaemonSet-both-used",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{},
							EnvoyDaemonSet:  &egv1a1.KubernetesDaemonSetSpec{},
						},
					},
				}
			},
			wantErrors: []string{"only one of envoyDeployment or envoyDaemonSet can be specified"},
		},
		{
			desc: "EnvoyHpa-and-EnvoyDaemonSet-both-used",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDaemonSet: &egv1a1.KubernetesDaemonSetSpec{},
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
								MinReplicas: new(int32(5)),
								MaxReplicas: new(int32(10)),
							},
						},
					},
				}
			},
			wantErrors: []string{"cannot use envoyHpa if envoyDaemonSet is used"},
		},
		{
			desc: "EnvoyDeployment-and-EnvoyDaemonSet-both-used",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{},
							EnvoyDaemonSet:  &egv1a1.KubernetesDaemonSetSpec{},
						},
					},
				}
			},
			wantErrors: []string{"only one of envoyDeployment or envoyDaemonSet can be specified"},
		},
		{
			desc: "EnvoyHpa-and-EnvoyDaemonSet-both-used",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDaemonSet: &egv1a1.KubernetesDaemonSetSpec{},
							EnvoyHpa: &egv1a1.KubernetesHorizontalPodAutoscalerSpec{
								MinReplicas: new(int32(5)),
								MaxReplicas: new(int32(10)),
							},
						},
					},
				}
			},
			wantErrors: []string{"cannot use envoyHpa if envoyDaemonSet is used"},
		},
		{
			desc: "mismatched bootstrap patch configured - one",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Bootstrap: &egv1a1.ProxyBootstrap{
						Type: new(egv1a1.BootstrapType("Merge")),
						JSONPatches: []egv1a1.JSONPatchOperation{
							{
								Op:   egv1a1.JSONPatchOperationType("remove"),
								Path: new("/some/path"),
							},
						},
					},
				}
			},
			wantErrors: []string{
				"provided bootstrap patch doesn't match the configured patch type",
			},
		},
		{
			desc: "mismatched bootstrap patch configured - two",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Bootstrap: &egv1a1.ProxyBootstrap{
						Type:  new(egv1a1.BootstrapType("JSONPatch")),
						Value: new("some value"),
					},
				}
			},
			wantErrors: []string{
				"provided bootstrap patch doesn't match the configured patch type",
			},
		},
		{
			desc: "missing bootstrap patch - one",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Bootstrap: &egv1a1.ProxyBootstrap{
						Type: new(egv1a1.BootstrapType("JSONPatch")),
					},
				}
			},
			wantErrors: []string{
				"provided bootstrap patch doesn't match the configured patch type",
			},
		},
		{
			desc: "missing bootstrap patch - two",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Bootstrap: &egv1a1.ProxyBootstrap{
						Type: new(egv1a1.BootstrapType("Merge")),
					},
				}
			},
			wantErrors: []string{
				"provided bootstrap patch doesn't match the configured patch type",
			},
		},
		{
			desc: "cannot set samplingRate and samplingFraction at the same time",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							SamplingRate: new(uint32(1)),
							Tracing: egv1a1.Tracing{
								SamplingFraction: &gwapiv1.Fraction{Numerator: 1, Denominator: new(int32(1000))},
							},
							Provider: egv1a1.TracingProvider{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Namespace: gatewayapi.NamespacePtr("ns-2"),
												Name:      "test-backend",
												Kind:      gatewayapi.KindPtr("Backend"),
												Group:     gatewayapi.GroupPtr(egv1a1.GroupName),
											},
										},
									},
								},
								Type:   egv1a1.TracingProviderTypeZipkin,
								Zipkin: &egv1a1.ZipkinTracingProvider{},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"only one of SamplingRate or SamplingFraction can be specified",
			},
		},
		{
			desc: "valid-sampler-always-on",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "otel-collector",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
								OpenTelemetry: &egv1a1.OpenTelemetryTracingProvider{
									Sampler: &egv1a1.OTelSampler{Type: egv1a1.OTelSamplerTypeAlwaysOn},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "valid-sampler-trace-id-ratio-with-sampling-percentage",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "otel-collector",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
								OpenTelemetry: &egv1a1.OpenTelemetryTracingProvider{
									Sampler: &egv1a1.OTelSampler{
										Type:               egv1a1.OTelSamplerTypeTraceIDRatio,
										SamplingPercentage: &gwapiv1.Fraction{Numerator: 50},
									},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "valid-sampler-parent-based-trace-id-ratio-with-sampling-percentage",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "otel-collector",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
								OpenTelemetry: &egv1a1.OpenTelemetryTracingProvider{
									Sampler: &egv1a1.OTelSampler{
										Type:               egv1a1.OTelSamplerTypeParentBasedTraceIDRatio,
										SamplingPercentage: &gwapiv1.Fraction{Numerator: 50},
									},
								},
							},
						},
					},
				}
			},
		},
		{
			desc: "invalid-sampler-sampling-percentage-with-always-on",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "otel-collector",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
								OpenTelemetry: &egv1a1.OpenTelemetryTracingProvider{
									Sampler: &egv1a1.OTelSampler{
										Type:               egv1a1.OTelSamplerTypeAlwaysOn,
										SamplingPercentage: &gwapiv1.Fraction{Numerator: 50},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"samplingPercentage can only be set with TraceIdRatio or ParentBasedTraceIdRatio",
			},
		},
		{
			desc: "invalid-sampler-sampling-percentage-with-always-off",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "otel-collector",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
								OpenTelemetry: &egv1a1.OpenTelemetryTracingProvider{
									Sampler: &egv1a1.OTelSampler{
										Type:               egv1a1.OTelSamplerTypeAlwaysOff,
										SamplingPercentage: &gwapiv1.Fraction{Numerator: 50},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"samplingPercentage can only be set with TraceIdRatio or ParentBasedTraceIdRatio",
			},
		},
		{
			desc: "invalid-sampler-sampling-percentage-with-parent-based-always-on",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "otel-collector",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
								OpenTelemetry: &egv1a1.OpenTelemetryTracingProvider{
									Sampler: &egv1a1.OTelSampler{
										Type:               egv1a1.OTelSamplerTypeParentBasedAlwaysOn,
										SamplingPercentage: &gwapiv1.Fraction{Numerator: 50},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"samplingPercentage can only be set with TraceIdRatio or ParentBasedTraceIdRatio",
			},
		},
		{
			desc: "invalid-sampler-sampling-percentage-with-parent-based-always-off",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name: "otel-collector",
												Kind: new(gwapiv1.Kind("Service")),
												Port: new(gwapiv1.PortNumber(4317)),
											},
										},
									},
								},
								OpenTelemetry: &egv1a1.OpenTelemetryTracingProvider{
									Sampler: &egv1a1.OTelSampler{
										Type:               egv1a1.OTelSamplerTypeParentBasedAlwaysOff,
										SamplingPercentage: &gwapiv1.Fraction{Numerator: 50},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"samplingPercentage can only be set with TraceIdRatio or ParentBasedTraceIdRatio",
			},
		},
		{
			desc: "backendRefs-backend",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name:  "fake-service",
												Kind:  new(gwapiv1.Kind("Backend")),
												Group: new(gwapiv1.Group("gateway.envoyproxy.io")),
												Port:  new(gwapiv1.PortNumber(8080)),
											},
										},
									},
								},
							},
						},
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeALS,
											ALS: &egv1a1.ALSEnvoyProxyAccessLog{
												BackendCluster: egv1a1.BackendCluster{
													BackendRefs: []egv1a1.BackendRef{
														{
															BackendObjectReference: gwapiv1.BackendObjectReference{
																Name:  "fake-service",
																Kind:  new(gwapiv1.Kind("Backend")),
																Group: new(gwapiv1.Group("gateway.envoyproxy.io")),
																Port:  new(gwapiv1.PortNumber(9000)),
															},
														},
													},
												},
												Type: egv1a1.ALSEnvoyProxyAccessLogTypeHTTP,
											},
										},
									},
								},
							},
						},
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{
								{
									Type: egv1a1.MetricSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{
												{
													BackendObjectReference: gwapiv1.BackendObjectReference{
														Name:  "fake-service",
														Kind:  new(gwapiv1.Kind("Backend")),
														Group: new(gwapiv1.Group("gateway.envoyproxy.io")),
														Port:  new(gwapiv1.PortNumber(8080)),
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
			},
		},
		{
			desc: "valid: image set with tag, imageRepository not set",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("envoyproxy/envoy:v1.2.3"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: image set with digest, imageRepository not set",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("envoyproxy/envoy:v1.2.3@sha256:da99c47f08546492d19973920dc76334c592f59ad5b732a514320d959db9fa40"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: image with sha256, imageRepository not set",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("envoyproxy/envoy@sha256:da99c47f08546492d19973920dc76334c592f59ad5b732a514320d959db9fa40"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: image set without tag",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("envoyproxy/envoy"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: imageRepository with ip and port",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									ImageRepository: new("192.168.1.1:8000"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: imageRepository with domain and port",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									ImageRepository: new("registry.com:8000"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: imageRepository set without tag, image not set",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									ImageRepository: new("envoyproxy/envoy"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid: both image and imageRepository set",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image:           new("envoyproxy/envoy:v1.2.3"),
									ImageRepository: new("envoyproxy/envoy"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Either image or imageRepository can be set."},
		},
		{
			desc: "invalid: image ends with colon",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("envoyproxy/envoy:"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Image must include a tag and allowed characters only (e.g., 'repo:tag')."},
		},
		{
			desc: "invalid: image starts with colon",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new(":v1.25.2"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Image must include a tag and allowed characters only (e.g., 'repo:tag')."},
		},
		{
			desc: "invalid: image with multiple colons",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("registry.com/envoy:v1.2.3:latest"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"Image must include a tag and allowed characters only (e.g., 'repo:tag')."},
		},
		{
			desc: "valid: image with domain and port",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("registry.com:3000/envoy:v1.2.3"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: image with ip and port",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									Image: new("127.0.0.1:3000/envoy:v1.2.3"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid: imageRepository contains tag",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									ImageRepository: new("envoyproxy/envoy:v1.2.3"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"ImageRepository must contain only allowed characters and must not include a tag."},
		},
		{
			desc: "valid: imageRepository set with port",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									ImageRepository: new("docker.io:443/envoyproxy/envoy"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid: imageRepository set with port and tag",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Provider: &egv1a1.EnvoyProxyProvider{
						Type: egv1a1.EnvoyProxyProviderTypeKubernetes,
						Kubernetes: &egv1a1.EnvoyProxyKubernetesProvider{
							EnvoyDeployment: &egv1a1.KubernetesDeploymentSpec{
								Container: &egv1a1.KubernetesContainerSpec{
									ImageRepository: new("docker.io:443/envoyproxy/envoy:v1.2.3"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"ImageRepository must contain only allowed characters and must not include a tag."},
		},
		{
			desc: "valid: dynamicModules with all fields",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "my-module",
							Source: egv1a1.DynamicModuleSource{
								Type: new(egv1a1.LocalDynamicModuleSourceType),
								Local: &egv1a1.LocalDynamicModuleSource{
									Path: "/opt/modules/my_module.so",
								},
							},
							DoNotClose:   new(true),
							LoadGlobally: new(true),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: multiple dynamicModules",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "auth-module",
							Source: egv1a1.DynamicModuleSource{
								Local: &egv1a1.LocalDynamicModuleSource{
									Path: "/opt/modules/auth_lib.so",
								},
							},
						},
						{
							Name: "rate-limiter",
							Source: egv1a1.DynamicModuleSource{
								Type: new(egv1a1.LocalDynamicModuleSourceType),
								Local: &egv1a1.LocalDynamicModuleSource{
									Path: "/opt/modules/rate_limit_lib.so",
								},
							},
							DoNotClose:   new(true),
							LoadGlobally: new(false),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: dynamicModules with remote source",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "remote-module",
							Source: egv1a1.DynamicModuleSource{
								Type: new(egv1a1.RemoteDynamicModuleSourceType),
								Remote: &egv1a1.RemoteDynamicModuleSource{
									URL:    "https://modules.example.com/libremote.so",
									SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid: dynamicModules with empty name",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name:   "",
							Source: egv1a1.DynamicModuleSource{},
						},
					},
				}
			},
			wantErrors: []string{"spec.dynamicModules[0].name in body should be at least 1 chars long"},
		},
		{
			desc: "invalid: dynamicModules name with uppercase",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name:   "My-Module",
							Source: egv1a1.DynamicModuleSource{},
						},
					},
				}
			},
			wantErrors: []string{"spec.dynamicModules[0].name in body should match"},
		},
		{
			desc: "invalid: dynamicModules Local type without local field",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name:   "my-module",
							Source: egv1a1.DynamicModuleSource{},
						},
					},
				}
			},
			wantErrors: []string{"If type is Local, local field needs to be set"},
		},
		{
			desc: "invalid: dynamicModules source type Remote without remote field",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "my-module",
							Source: egv1a1.DynamicModuleSource{
								Type: new(egv1a1.RemoteDynamicModuleSourceType),
							},
						},
					},
				}
			},
			wantErrors: []string{"If type is Remote, remote field needs to be set"},
		},
		{
			desc: "invalid: dynamicModules source type Local with remote field",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "my-module",
							Source: egv1a1.DynamicModuleSource{
								Type:   new(egv1a1.LocalDynamicModuleSourceType),
								Remote: &egv1a1.RemoteDynamicModuleSource{},
							},
						},
					},
				}
			},
			wantErrors: []string{"If type is Remote, remote field needs to be set"},
		},
		{
			desc: "invalid: dynamicModules remote source missing sha256",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "my-module",
							Source: egv1a1.DynamicModuleSource{
								Type: new(egv1a1.RemoteDynamicModuleSourceType),
								Remote: &egv1a1.RemoteDynamicModuleSource{
									URL: "https://modules.example.com/libremote.so",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"spec.dynamicModules[0].source.remote.sha256 in body should match"},
		},
		{
			desc: "invalid: dynamicModules remote source without hostname",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "my-module",
							Source: egv1a1.DynamicModuleSource{
								Type: new(egv1a1.RemoteDynamicModuleSourceType),
								Remote: &egv1a1.RemoteDynamicModuleSource{
									URL:    "https:///libremote.so",
									SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"spec.dynamicModules[0].source.remote.url in body should match"},
		},
		{
			desc: "invalid: dynamicModules source type Remote with local field",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "my-module",
							Source: egv1a1.DynamicModuleSource{
								Type: new(egv1a1.RemoteDynamicModuleSourceType),
								Local: &egv1a1.LocalDynamicModuleSource{
									Path: "/opt/modules/my_module.so",
								},
								Remote: &egv1a1.RemoteDynamicModuleSource{
									URL:    "https://modules.example.com/libremote.so",
									SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"If type is Remote, local field must not be set"},
		},
		{
			desc: "invalid: dynamicModules relative path",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					DynamicModules: []egv1a1.DynamicModuleEntry{
						{
							Name: "my-module",
							Source: egv1a1.DynamicModuleSource{
								Local: &egv1a1.LocalDynamicModuleSource{
									Path: "foo.so",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"spec.dynamicModules[0].source.local.path in body should match"},
		},
		{
			desc: "lua-strict-valid",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						StrictValidation: &egv1a1.StrictValidation{
							AllowedPaths:   []string{"/tmp"},
							AllowedEnvVars: []string{"LOG_LEVEL"},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "lua-empty-path-rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						StrictValidation: &egv1a1.StrictValidation{
							AllowedPaths: []string{""},
						},
					},
				}
			},
			wantErrors: []string{"should be at least 1 chars long"},
		},
		{
			desc: "lua-whitespace-path-rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						StrictValidation: &egv1a1.StrictValidation{
							AllowedPaths: []string{"  "},
						},
					},
				}
			},
			wantErrors: []string{"allowedPaths entries must not be blank or whitespace-only"},
		},
		{
			desc: "lua-root-path-rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						StrictValidation: &egv1a1.StrictValidation{
							AllowedPaths: []string{"/"},
						},
					},
				}
			},
			wantErrors: []string{"allowedPaths entries must not be the filesystem root"},
		},
		{
			desc: "lua-multi-slash-root-path-rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						StrictValidation: &egv1a1.StrictValidation{
							AllowedPaths: []string{"//"},
						},
					},
				}
			},
			wantErrors: []string{"allowedPaths entries must not be the filesystem root"},
		},
		{
			desc: "lua-whitespace-envvar-rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						StrictValidation: &egv1a1.StrictValidation{
							AllowedEnvVars: []string{"  "},
						},
					},
				}
			},
			wantErrors: []string{"allowedEnvVars entries must not be blank or whitespace-only"},
		},
		{
			desc: "lua-with-explicit-strict-type-allowed",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						ValidationType:   new(egv1a1.LuaValidationStrict),
						StrictValidation: &egv1a1.StrictValidation{AllowedPaths: []string{"/tmp"}},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "lua-with-unset-type-allowed",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						StrictValidation: &egv1a1.StrictValidation{AllowedPaths: []string{"/tmp"}},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "lua-strict-with-insecure-syntax-type-rejected",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					Lua: &egv1a1.LuaValidationConfig{
						ValidationType:   new(egv1a1.LuaValidationInsecureSyntax),
						StrictValidation: &egv1a1.StrictValidation{AllowedPaths: []string{"/tmp"}},
					},
				}
			},
			wantErrors: []string{"strictValidation can only be set when validationType is Strict"},
		},
		{
			desc: "luaValidation-and-lua-mutually-exclusive",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					LuaValidation: new(egv1a1.LuaValidationStrict),
					Lua:           &egv1a1.LuaValidationConfig{StrictValidation: &egv1a1.StrictValidation{AllowedPaths: []string{"/tmp"}}},
				}
			},
			wantErrors: []string{"only one of luaValidation or lua may be set"},
		},
		{
			desc: "mergeBackends present (empty) is valid",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec.MergeBackends = &egv1a1.MergeBackendsConfig{}
			},
			wantErrors: []string{},
		},
		{
			desc: "mergeGateways and mergeBackends both set is invalid",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec.MergeGateways = new(true)
				envoy.Spec.MergeBackends = &egv1a1.MergeBackendsConfig{}
			},
			wantErrors: []string{"mergeGateways and mergeBackends cannot both be enabled"},
		},
		{
			desc: "mergeGateways enabled with mergeBackends unset is valid",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec.MergeGateways = new(true)
			},
			wantErrors: []string{},
		},
		{
			desc: "mergeGateways disabled with mergeBackends set is valid",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec.MergeGateways = new(false)
				envoy.Spec.MergeBackends = &egv1a1.MergeBackendsConfig{}
			},
			wantErrors: []string{},
		},
		// WasmModules
		{
			desc: "valid: wasmModules with local source",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{
						{
							Name: "security-filter",
							Source: egv1a1.WasmModuleSource{
								Type: new(egv1a1.LocalWasmModuleSourceType),
								Local: &egv1a1.LocalWasmModuleSource{
									Path: "/var/lib/envoy/security-filter.wasm",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid: multiple wasmModules",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{
						{
							Name: "security-filter",
							Source: egv1a1.WasmModuleSource{
								Local: &egv1a1.LocalWasmModuleSource{
									Path: "/var/lib/envoy/security-filter.wasm",
								},
							},
						},
						{
							Name: "metrics-filter",
							Source: egv1a1.WasmModuleSource{
								Type: new(egv1a1.LocalWasmModuleSourceType),
								Local: &egv1a1.LocalWasmModuleSource{
									Path: "/opt/wasm/metrics.wasm",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid: wasmModules with empty name",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{
						{
							Name: "",
							Source: egv1a1.WasmModuleSource{
								Local: &egv1a1.LocalWasmModuleSource{
									Path: "/var/lib/envoy/filter.wasm",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"spec.wasmModules[0].name in body should be at least 1 chars long"},
		},
		{
			desc: "invalid: wasmModules name with uppercase",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{
						{
							Name: "My-Filter",
							Source: egv1a1.WasmModuleSource{
								Local: &egv1a1.LocalWasmModuleSource{
									Path: "/var/lib/envoy/filter.wasm",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"spec.wasmModules[0].name in body should match"},
		},
		{
			desc: "invalid: wasmModules Local type without local field",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{
						{
							Name:   "security-filter",
							Source: egv1a1.WasmModuleSource{},
						},
					},
				}
			},
			wantErrors: []string{"If type is Local, local field needs to be set"},
		},
		{
			desc: "invalid: wasmModules relative path",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{
						{
							Name: "security-filter",
							Source: egv1a1.WasmModuleSource{
								Local: &egv1a1.LocalWasmModuleSource{
									Path: "relative/filter.wasm",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"spec.wasmModules[0].source.local.path in body should match"},
		},
		{
			desc: "invalid: wasmModules empty path",
			mutate: func(envoy *egv1a1.EnvoyProxy) {
				envoy.Spec = egv1a1.EnvoyProxySpec{
					WasmModules: []egv1a1.WasmModuleEntry{
						{
							Name: "security-filter",
							Source: egv1a1.WasmModuleSource{
								Local: &egv1a1.LocalWasmModuleSource{
									Path: "",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"spec.wasmModules[0].source.local.path in body should be at least 1 chars long"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			proxy := baseEnvoyProxy.DeepCopy()
			proxy.Name = fmt.Sprintf("proxy-%v", time.Now().UnixNano())

			if tc.mutate != nil {
				tc.mutate(proxy)
			}
			err := c.Create(ctx, proxy)

			if tc.mutateStatus != nil {
				tc.mutateStatus(proxy)
				err = c.Status().Update(ctx, proxy)
			}

			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating EnvoyProxy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating EnvoyProxy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}

func TestProxyAccessLogFormatNoType(t *testing.T) {
	tests := []struct {
		name          string
		text          *string
		json          map[string]string
		sinkType      egv1a1.ProxyAccessLogSinkType
		expectedError string
	}{
		{
			name:     "no type with both text and json for OpenTelemetry sink",
			text:     new("[%START_TIME%]"),
			json:     map[string]string{"foo": "bar"},
			sinkType: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
		},
		{
			name:     "no type with text only for OpenTelemetry sink",
			text:     new("[%START_TIME%]"),
			sinkType: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
		},
		{
			name:     "no type with json only for OpenTelemetry sink",
			json:     map[string]string{"foo": "bar"},
			sinkType: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
		},
		{
			name:          "no type with neither text nor json",
			sinkType:      egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
			expectedError: "at least one of text or json must be set",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sinks []egv1a1.ProxyAccessLogSink
			switch tt.sinkType {
			case egv1a1.ProxyAccessLogSinkTypeOpenTelemetry:
				sinks = []egv1a1.ProxyAccessLogSink{
					{
						Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
						OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "otel-collector",
											Port: new(gwapiv1.PortNumber(4317)),
										},
									},
								},
							},
						},
					},
				}
			case egv1a1.ProxyAccessLogSinkTypeFile:
				sinks = []egv1a1.ProxyAccessLogSink{
					{
						Type: egv1a1.ProxyAccessLogSinkTypeFile,
						File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/stdout"},
					},
				}
			}

			proxy := &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      fmt.Sprintf("proxy-%v", time.Now().UnixNano()),
					Namespace: metav1.NamespaceDefault,
				},
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										// Type is nil (unset) - non-discriminated mode
										Text: tt.text,
										JSON: tt.json,
									},
									Sinks: sinks,
								},
							},
						},
					},
				},
			}

			err := c.Create(t.Context(), proxy)
			t.Cleanup(func() {
				_ = c.Delete(t.Context(), proxy)
			})

			if tt.expectedError == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, strings.ToLower(err.Error()), strings.ToLower(tt.expectedError))
			}
		})
	}
}

func TestProxyHealthCheckLog(t *testing.T) {
	fileSink := func(path string) egv1a1.ProxyHealthCheckLogSink {
		return egv1a1.ProxyHealthCheckLogSink{
			Type: egv1a1.ProxyHealthCheckLogSinkTypeFile,
			File: &egv1a1.FileEnvoyProxyHealthCheckLog{Path: path},
		}
	}

	cases := []struct {
		desc          string
		hcLog         *egv1a1.ProxyHealthCheckLog
		expectedError string
	}{
		{
			desc: "valid - no event types (log everything)",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks: []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
			},
		},
		{
			desc: "valid - Failure and Success",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeFailure, egv1a1.ProxyHealthCheckLogEventTypeSuccess},
			},
		},
		{
			desc: "valid - FailureSeriesStart and HealthyTransition",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeFailureSeriesStart, egv1a1.ProxyHealthCheckLogEventTypeHealthyTransition},
			},
		},
		{
			desc: "valid - Failure and HealthyTransition",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeFailure, egv1a1.ProxyHealthCheckLogEventTypeHealthyTransition},
			},
		},
		{
			desc:  "valid - no sinks (defaults to /dev/stdout)",
			hcLog: &egv1a1.ProxyHealthCheckLog{},
		},
		{
			desc: "invalid - two sinks",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks: []egv1a1.ProxyHealthCheckLogSink{
					fileSink("/dev/stdout"),
					fileSink("/dev/stderr"),
				},
			},
			expectedError: "Too many: 2: must have at most 1 item",
		},
		{
			desc: "invalid - File type without file field",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks: []egv1a1.ProxyHealthCheckLogSink{
					{Type: egv1a1.ProxyHealthCheckLogSinkTypeFile},
				},
			},
			expectedError: "If ProxyHealthCheckLogSink type is File, file field needs to be set",
		},
		{
			desc: "invalid - empty path in file sink",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks: []egv1a1.ProxyHealthCheckLogSink{
					{
						Type: egv1a1.ProxyHealthCheckLogSinkTypeFile,
						File: &egv1a1.FileEnvoyProxyHealthCheckLog{Path: ""},
					},
				},
			},
			expectedError: "path",
		},
		{
			desc: "valid - Failure and FailureSeriesStart together (treated as Failure)",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeFailure, egv1a1.ProxyHealthCheckLogEventTypeFailureSeriesStart, egv1a1.ProxyHealthCheckLogEventTypeSuccess},
			},
		},
		{
			desc: "valid - Success and HealthyTransition together (treated as Success)",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeFailure, egv1a1.ProxyHealthCheckLogEventTypeSuccess, egv1a1.ProxyHealthCheckLogEventTypeHealthyTransition},
			},
		},
		{
			desc: "invalid - failure type without success type",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeFailure},
			},
			expectedError: "a failure type and a success type must both be specified together",
		},
		{
			desc: "invalid - success type without failure type",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeHealthyTransition},
			},
			expectedError: "a failure type and a success type must both be specified together",
		},
		{
			desc: "invalid - FailureSeriesStart without a success type",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{egv1a1.ProxyHealthCheckLogEventTypeFailureSeriesStart},
			},
			expectedError: "a failure type and a success type must both be specified together",
		},
		{
			desc: "invalid - explicit empty matches list",
			hcLog: &egv1a1.ProxyHealthCheckLog{
				Sinks:   []egv1a1.ProxyHealthCheckLogSink{fileSink("/dev/stdout")},
				Matches: []egv1a1.ProxyHealthCheckLogEventType{},
			},
			// empty list is treated as "log all events" — same as omitting the field
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			proxy := &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      fmt.Sprintf("proxy-%v", time.Now().UnixNano()),
					Namespace: metav1.NamespaceDefault,
				},
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						HealthCheckLog: tc.hcLog,
					},
				},
			}

			err := c.Create(t.Context(), proxy)
			t.Cleanup(func() {
				_ = c.Delete(t.Context(), proxy)
			})

			if tc.expectedError == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, strings.ToLower(err.Error()), strings.ToLower(tc.expectedError))
			}
		})
	}
}
