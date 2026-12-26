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

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1a2 "sigs.k8s.io/gateway-api/apis/v1alpha2"
	mcsapiv1a1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

var baseBTP = egv1a1.BackendTrafficPolicy{
	ObjectMeta: metav1.ObjectMeta{
		Name:      "btp",
		Namespace: metav1.NamespaceDefault,
	},
	Spec: egv1a1.BackendTrafficPolicySpec{},
}

type backendTrafficPolicyCase struct {
	desc         string
	mutate       func(btp *egv1a1.BackendTrafficPolicy)
	mutateStatus func(btp *egv1a1.BackendTrafficPolicy)
	wantErrors   []string
}

// backendTrafficPolicyCases are shared with TestRateLimitServiceSettings, which runs the
// ClusterSettings in them through the in-code validator.
func backendTrafficPolicyCases() []backendTrafficPolicyCase {
	sectionName := gwapiv1a2.SectionName("foo")

	return []backendTrafficPolicyCase{
		{
			desc: "valid routeStatName",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					Telemetry: &egv1a1.BackendTelemetry{
						Metrics: &egv1a1.BackendMetrics{
							RouteStatName: new("%ROUTE_KIND%/%ROUTE_NAMESPACE%/%ROUTE_NAME%/%ROUTE_RULE_NAME%"),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "routeStatName with unterminated operator",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					Telemetry: &egv1a1.BackendTelemetry{
						Metrics: &egv1a1.BackendMetrics{
							RouteStatName: new("%ROUTE_KIND%/%ROUTE_NAME"),
						},
					},
				}
			},
			wantErrors: []string{
				"routeStatName contains an unsupported or unterminated operator",
			},
		},
		{
			desc: "routeStatName with operator only supported by clusterStatName",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					Telemetry: &egv1a1.BackendTelemetry{
						Metrics: &egv1a1.BackendMetrics{
							RouteStatName: new("%ROUTE_NAME%/%ROUTE_RULE_NUMBER%"),
						},
					},
				}
			},
			wantErrors: []string{
				"routeStatName contains an unsupported or unterminated operator",
			},
		},
		{
			desc: "valid gateway targetRef",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid listenerset targetRef",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("xls"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid listenerset targetRefs",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("xls"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid httproute targetRef",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("httpbin-route"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid mergeType with xRoute targetRef",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("backend"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid mergeType with xRoute targetSelector",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Kind:        gwapiv1.Kind("HTTPRoute"),
								MatchLabels: map[string]string{"app": "foo"},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "mergeType rejected on ListenerSet targetRef",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("xls"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"mergeType can only be used with xRoute or backend targets"},
		},
		{
			desc: "mergeType rejected on ListenerSet targetRefs",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("xls"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"mergeType can only be used with xRoute or backend targets"},
		},
		{
			desc: "mergeType rejected on ListenerSet targetSelector",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Kind:        gwapiv1.Kind("ListenerSet"),
								MatchLabels: map[string]string{"app": "foo"},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"mergeType can only be used with xRoute or backend targets"},
		},
		{
			desc: "valid Service targetRef with mergeType",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("svc-1"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						CircuitBreaker: &egv1a1.CircuitBreaker{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Service targetRef without mergeType is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("svc-1"),
								},
							},
						},
					},
					ClusterSettings: egv1a1.ClusterSettings{
						CircuitBreaker: &egv1a1.CircuitBreaker{},
					},
				}
			},
			wantErrors: []string{"mergeType is required when targeting a backend"},
		},
		{
			desc: "Backend targetRef with rateLimit is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.envoyproxy.io"),
									Kind:  gwapiv1.Kind("Backend"),
									Name:  gwapiv1.ObjectName("backend-1"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{{
								Limit: egv1a1.RateLimitValue{Requests: 1, Unit: egv1a1.RateLimitUnitSecond},
							}},
						},
					},
				}
			},
			wantErrors: []string{"rateLimit is not allowed when targeting a backend"},
		},
		{
			desc: "Backend targetRef with ConsistentHash load balancer is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.envoyproxy.io"),
									Kind:  gwapiv1.Kind("Backend"),
									Name:  gwapiv1.ObjectName("backend-1"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						LoadBalancer: &egv1a1.LoadBalancer{
							Type: egv1a1.ConsistentHashLoadBalancerType,
							ConsistentHash: &egv1a1.ConsistentHash{
								Type: egv1a1.SourceIPConsistentHashType,
							},
						},
					},
				}
			},
			wantErrors: []string{"ConsistentHash load balancing is not allowed when targeting a backend"},
		},
		{
			desc: "Backend targetRef with timeout.http.requestTimeout is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.envoyproxy.io"),
									Kind:  gwapiv1.Kind("Backend"),
									Name:  gwapiv1.ObjectName("backend-1"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						Timeout: &egv1a1.Timeout{
							HTTP: &egv1a1.HTTPTimeout{
								RequestTimeout: new(gwapiv1.Duration("10s")),
							},
						},
					},
				}
			},
			wantErrors: []string{"timeout.http.requestTimeout and timeout.http.streamIdleTimeout are not allowed when targeting a backend"},
		},
		{
			desc: "Backend targetRef with timeout.http.streamIdleTimeout is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.envoyproxy.io"),
									Kind:  gwapiv1.Kind("Backend"),
									Name:  gwapiv1.ObjectName("backend-1"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						Timeout: &egv1a1.Timeout{
							HTTP: &egv1a1.HTTPTimeout{
								StreamIdleTimeout: new(gwapiv1.Duration("30s")),
							},
						},
					},
				}
			},
			wantErrors: []string{"timeout.http.requestTimeout and timeout.http.streamIdleTimeout are not allowed when targeting a backend"},
		},
		{
			desc: "Backend targetRef with useClientProtocol is allowed",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.envoyproxy.io"),
									Kind:  gwapiv1.Kind("Backend"),
									Name:  gwapiv1.ObjectName("backend-1"),
								},
							},
						},
					},
					MergeType:         new(egv1a1.StrategicMerge),
					UseClientProtocol: new(true),
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ServiceImport targetRef with sectionName is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("multicluster.x-k8s.io"),
									Kind:  gwapiv1.Kind("ServiceImport"),
									Name:  gwapiv1.ObjectName("svcimport-1"),
								},
								SectionName: new(gwapiv1.SectionName("8080")),
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"sectionName is not supported when targeting a backend"},
		},
		{
			desc: "valid serviceimport targetRef with CDS-only fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(mcsapiv1a1.GroupName),
									Kind:  gwapiv1.Kind(mcsapiv1a1.ServiceImportKindName),
									Name:  gwapiv1.ObjectName("my-svc-import"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						LoadBalancer: &egv1a1.LoadBalancer{
							Type: egv1a1.RoundRobinLoadBalancerType,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid backend targetRef with CDS-only fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(egv1a1.GroupName),
									Kind:  gwapiv1.Kind(egv1a1.KindBackend),
									Name:  gwapiv1.ObjectName("my-backend"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						TCPKeepalive: &egv1a1.TCPKeepalive{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid service targetRefs with CDS-only fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("my-svc"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						CircuitBreaker: &egv1a1.CircuitBreaker{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid serviceimport targetRefs with CDS-only fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(mcsapiv1a1.GroupName),
									Kind:  gwapiv1.Kind(mcsapiv1a1.ServiceImportKindName),
									Name:  gwapiv1.ObjectName("my-svc-import"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						TCPKeepalive: &egv1a1.TCPKeepalive{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid backend targetRefs with CDS-only fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(egv1a1.GroupName),
									Kind:  gwapiv1.Kind(egv1a1.KindBackend),
									Name:  gwapiv1.ObjectName("my-backend"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					ClusterSettings: egv1a1.ClusterSettings{
						DNS: &egv1a1.DNS{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "service targetRef rejects all RDS fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				rt := egv1a1.ServiceRoutingType
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("my-svc"),
								},
							},
						},
					},
					MergeType:      new(egv1a1.StrategicMerge),
					Retry:          &egv1a1.Retry{},
					RateLimit:      &egv1a1.RateLimitSpec{},
					FaultInjection: &egv1a1.FaultInjection{},
					Compressor:     []*egv1a1.Compression{{Type: egv1a1.GzipCompressorType, Gzip: &egv1a1.GzipCompressor{}}},
					ResponseOverride: []*egv1a1.ResponseOverride{{
						Match: egv1a1.CustomResponseMatch{
							StatusCodes: []egv1a1.StatusCodeMatch{
								{Type: new(egv1a1.StatusCodeValueTypeValue), Value: new(int(404))},
							},
						},
					}},
					HTTPUpgrade:    []*egv1a1.ProtocolUpgradeConfig{{Type: "websocket"}},
					RequestBuffer:  &egv1a1.RequestBuffer{Limit: resource.MustParse("10Mi")},
					Telemetry:      &egv1a1.BackendTelemetry{},
					RoutingType:    &rt,
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{},
				}
			},
			wantErrors: []string{
				"rateLimit is not allowed when targeting a backend",
				"faultInjection is not allowed when targeting a backend",
				"compressor is not allowed when targeting a backend",
				"responseOverride is not allowed when targeting a backend",
				"httpUpgrade is not allowed when targeting a backend",
				"requestBuffer is not allowed when targeting a backend",
				"telemetry is not allowed when targeting a backend",
				"routingType is not allowed when targeting a backend",
				"retry is not allowed when targeting a backend",
				"bandwidthLimit is not allowed when targeting a backend",
			},
		},
		{
			desc: "serviceimport targetRef rejects all RDS fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				rt := egv1a1.ServiceRoutingType
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(mcsapiv1a1.GroupName),
									Kind:  gwapiv1.Kind(mcsapiv1a1.ServiceImportKindName),
									Name:  gwapiv1.ObjectName("my-svc-import"),
								},
							},
						},
					},
					MergeType:      new(egv1a1.StrategicMerge),
					Retry:          &egv1a1.Retry{},
					RateLimit:      &egv1a1.RateLimitSpec{},
					FaultInjection: &egv1a1.FaultInjection{},
					Compressor:     []*egv1a1.Compression{{Type: egv1a1.GzipCompressorType, Gzip: &egv1a1.GzipCompressor{}}},
					ResponseOverride: []*egv1a1.ResponseOverride{{
						Match: egv1a1.CustomResponseMatch{
							StatusCodes: []egv1a1.StatusCodeMatch{
								{Type: new(egv1a1.StatusCodeValueTypeValue), Value: new(int(404))},
							},
						},
					}},
					HTTPUpgrade:    []*egv1a1.ProtocolUpgradeConfig{{Type: "websocket"}},
					RequestBuffer:  &egv1a1.RequestBuffer{Limit: resource.MustParse("10Mi")},
					Telemetry:      &egv1a1.BackendTelemetry{},
					RoutingType:    &rt,
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{},
				}
			},
			wantErrors: []string{
				"rateLimit is not allowed when targeting a backend",
				"faultInjection is not allowed when targeting a backend",
				"compressor is not allowed when targeting a backend",
				"responseOverride is not allowed when targeting a backend",
				"httpUpgrade is not allowed when targeting a backend",
				"requestBuffer is not allowed when targeting a backend",
				"telemetry is not allowed when targeting a backend",
				"routingType is not allowed when targeting a backend",
				"retry is not allowed when targeting a backend",
				"bandwidthLimit is not allowed when targeting a backend",
			},
		},
		{
			desc: "backend targetRefs rejects all RDS fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				rt := egv1a1.ServiceRoutingType
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(egv1a1.GroupName),
									Kind:  gwapiv1.Kind(egv1a1.KindBackend),
									Name:  gwapiv1.ObjectName("my-backend"),
								},
							},
						},
					},
					MergeType:      new(egv1a1.StrategicMerge),
					Retry:          &egv1a1.Retry{},
					RateLimit:      &egv1a1.RateLimitSpec{},
					FaultInjection: &egv1a1.FaultInjection{},
					Compressor:     []*egv1a1.Compression{{Type: egv1a1.GzipCompressorType, Gzip: &egv1a1.GzipCompressor{}}},
					ResponseOverride: []*egv1a1.ResponseOverride{{
						Match: egv1a1.CustomResponseMatch{
							StatusCodes: []egv1a1.StatusCodeMatch{
								{Type: new(egv1a1.StatusCodeValueTypeValue), Value: new(int(404))},
							},
						},
					}},
					HTTPUpgrade:    []*egv1a1.ProtocolUpgradeConfig{{Type: "websocket"}},
					RequestBuffer:  &egv1a1.RequestBuffer{Limit: resource.MustParse("10Mi")},
					Telemetry:      &egv1a1.BackendTelemetry{},
					RoutingType:    &rt,
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{},
				}
			},
			wantErrors: []string{
				"rateLimit is not allowed when targeting a backend",
				"faultInjection is not allowed when targeting a backend",
				"compressor is not allowed when targeting a backend",
				"responseOverride is not allowed when targeting a backend",
				"httpUpgrade is not allowed when targeting a backend",
				"requestBuffer is not allowed when targeting a backend",
				"telemetry is not allowed when targeting a backend",
				"routingType is not allowed when targeting a backend",
				"retry is not allowed when targeting a backend",
				"bandwidthLimit is not allowed when targeting a backend",
			},
		},
		{
			desc: "service targetRef with sectionName rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				sn := gwapiv1a2.SectionName("http")
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("my-svc"),
								},
								SectionName: &sn,
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"sectionName is not supported when targeting a backend"},
		},
		{
			desc: "backend targetRef with sectionName rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				sn := gwapiv1a2.SectionName("http")
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(egv1a1.GroupName),
									Kind:  gwapiv1.Kind(egv1a1.KindBackend),
									Name:  gwapiv1.ObjectName("my-backend"),
								},
								SectionName: &sn,
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"sectionName is not supported when targeting a backend"},
		},
		{
			desc: "service targetRefs with sectionName rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				sn := gwapiv1a2.SectionName("http")
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("my-svc"),
								},
								SectionName: &sn,
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"sectionName is not supported when targeting a backend"},
		},
		{
			desc: "serviceimport targetRefs with sectionName rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				sn := gwapiv1a2.SectionName("http")
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(mcsapiv1a1.GroupName),
									Kind:  gwapiv1.Kind(mcsapiv1a1.ServiceImportKindName),
									Name:  gwapiv1.ObjectName("my-svc-import"),
								},
								SectionName: &sn,
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"sectionName is not supported when targeting a backend"},
		},
		{
			desc: "backend targetRefs with sectionName rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				sn := gwapiv1a2.SectionName("http")
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(egv1a1.GroupName),
									Kind:  gwapiv1.Kind(egv1a1.KindBackend),
									Name:  gwapiv1.ObjectName("my-backend"),
								},
								SectionName: &sn,
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"sectionName is not supported when targeting a backend"},
		},
		{
			desc: "valid admissionControl percentage bounds",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("httpbin-route"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate:      new(uint32(1)),
						MaxRejectionPercent: new(uint32(100)),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "admissionControl minSuccessRate below minimum",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("httpbin-route"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(0)),
					},
				}
			},
			wantErrors: []string{"minSuccessRate"},
		},
		{
			desc: "admissionControl maxRejectionPercent above maximum",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("httpbin-route"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MaxRejectionPercent: new(uint32(101)),
					},
				}
			},
			wantErrors: []string{"maxRejectionPercent"},
		},
		{
			desc: "admissionControl rejected on TCPRoute target",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("TCPRoute"),
									Name:  gwapiv1.ObjectName("tcp-route"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{"admissionControl can only be used with HTTPRoute, GRPCRoute, Gateway, or ListenerSet targets, or with Service, ServiceImport, or Backend targets via targetRef/targetRefs (targetSelectors is not supported for those kinds)"},
		},
		{
			desc: "admissionControl rejected on UDPRoute target via targetRefs",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("UDPRoute"),
									Name:  gwapiv1.ObjectName("udp-route"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{"admissionControl can only be used with HTTPRoute, GRPCRoute, Gateway, or ListenerSet targets, or with Service, ServiceImport, or Backend targets via targetRef/targetRefs (targetSelectors is not supported for those kinds)"},
		},
		{
			desc: "admissionControl rejected on TLSRoute target via targetSelectors",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Kind:        gwapiv1.Kind("TLSRoute"),
								MatchLabels: map[string]string{"app": "foo"},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{"admissionControl can only be used with HTTPRoute, GRPCRoute, Gateway, or ListenerSet targets, or with Service, ServiceImport, or Backend targets via targetRef/targetRefs (targetSelectors is not supported for those kinds)"},
		},
		{
			desc: "admissionControl allowed on Gateway target",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "admissionControl allowed on ListenerSet target",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("xls"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "admissionControl allowed on GRPCRoute target",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("GRPCRoute"),
									Name:  gwapiv1.ObjectName("grpc-route"),
								},
							},
						},
					},
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "admissionControl allowed on Service target",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("svc-1"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "admissionControl allowed on ServiceImport target via targetRefs",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(mcsapiv1a1.GroupName),
									Kind:  gwapiv1.Kind(mcsapiv1a1.ServiceImportKindName),
									Name:  gwapiv1.ObjectName("svcimport-1"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "admissionControl rejected on Backend target via targetSelectors",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Kind:        gwapiv1.Kind(egv1a1.KindBackend),
								MatchLabels: map[string]string{"app": "foo"},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
					AdmissionControl: &egv1a1.AdmissionControl{
						MinSuccessRate: new(uint32(50)),
					},
				}
			},
			wantErrors: []string{"admissionControl can only be used with HTTPRoute, GRPCRoute, Gateway, or ListenerSet targets, or with Service, ServiceImport, or Backend targets via targetRef/targetRefs (targetSelectors is not supported for those kinds)"},
		},
		{
			desc: "no targetRef",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": either targetRef or targetRefs must be used",
			},
		},
		{
			desc: "targetRef unsupported kind",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("foo"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": invalid targetRefs group/kind combination",
			},
		},
		{
			desc: "targetRefs unsupported kind",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("foo"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": invalid targetRefs group/kind combination",
			},
		},
		{
			desc: "targetRef unsupported group",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("foo"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": invalid targetRefs group/kind combination",
			},
		},
		{
			desc: "targetRef unsupported group and kind",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("foo"),
									Kind:  gwapiv1.Kind("bar"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": invalid targetRefs group/kind combination",
			},
		},
		{
			desc: "targetRef invalid group-kind combination gateway.networking.k8s.io with Service",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Service"),
									Name:  gwapiv1.ObjectName("my-svc"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"invalid targetRefs group/kind combination"},
		},
		{
			desc: "targetRef invalid group-kind combination empty group with Backend",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group(""),
									Kind:  gwapiv1.Kind("Backend"),
									Name:  gwapiv1.ObjectName("backend-1"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"invalid targetRefs group/kind combination"},
		},
		{
			desc: "targetRefs invalid group-kind combination multicluster.x-k8s.io with Backend",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("multicluster.x-k8s.io"),
									Kind:  gwapiv1.Kind("Backend"),
									Name:  gwapiv1.ObjectName("backend-1"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"invalid targetRefs group/kind combination"},
		},
		{
			desc: "sectionName supported",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
								SectionName: &sectionName,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "consistentHash field not nil when type is consistentHash",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
								ConsistentHash: &egv1a1.ConsistentHash{
									Type: "SourceIP",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "consistentHash field nil when type is consistentHash",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": If LoadBalancer type is consistentHash, consistentHash field needs to be set",
			},
		},
		{
			desc: "consistentHash cookie field not nil when consistentHashType is cookie",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
								ConsistentHash: &egv1a1.ConsistentHash{
									Type: "Cookie",
									Cookie: &egv1a1.Cookie{
										Name: "name",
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
			desc: "consistentHash cookie field nil when consistentHashType is cookie",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
								ConsistentHash: &egv1a1.ConsistentHash{
									Type: "Cookie",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer.consistentHash: Invalid value:",
				": If consistent hash type is cookie, the cookie field must be set",
			},
		},
		{
			desc: "consistentHash lb with empty zoneAware",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
								ConsistentHash: &egv1a1.ConsistentHash{
									Type: "SourceIP",
								},
								ZoneAware: &egv1a1.ZoneAware{},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "consistentHash lb with zoneAware preferLocal",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
								ConsistentHash: &egv1a1.ConsistentHash{
									Type: "SourceIP",
								},
								ZoneAware: &egv1a1.ZoneAware{
									PreferLocal: &egv1a1.PreferLocalZone{},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": PreferLocal zone-aware routing is not supported for ConsistentHash load balancers. Use weightedZones instead.",
			},
		},
		{
			desc: "consistentHash lb with zoneAware weightedZones",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
								ConsistentHash: &egv1a1.ConsistentHash{
									Type: "SourceIP",
								},
								ZoneAware: &egv1a1.ZoneAware{
									WeightedZones: []egv1a1.WeightedZoneConfig{{
										Zone:   "us-east-1a",
										Weight: uint32(70),
									}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "leastRequest with ConsistentHash nil",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.LeastRequestLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "leastRequest with ZoneAware set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type:      egv1a1.LeastRequestLoadBalancerType,
								ZoneAware: &egv1a1.ZoneAware{},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "leastRequest with ZoneAware PreferLocal and WeightedZones set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.LeastRequestLoadBalancerType,
								ZoneAware: &egv1a1.ZoneAware{
									PreferLocal: &egv1a1.PreferLocalZone{},
									WeightedZones: []egv1a1.WeightedZoneConfig{{
										Zone:   "zone1",
										Weight: uint32(10),
									}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": ZoneAware PreferLocal and WeightedZones cannot be specified together",
			},
		},
		{
			desc: "weightedZones with duplicate zone names",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RoundRobinLoadBalancerType,
								ZoneAware: &egv1a1.ZoneAware{
									WeightedZones: []egv1a1.WeightedZoneConfig{
										{Zone: "us-east-1a", Weight: 70},
										{Zone: "us-east-1a", Weight: 30},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer.zoneAware.weightedZones[1]: Duplicate value:",
			},
		},
		{
			desc: "leastRequest with SlowStart is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.LeastRequestLoadBalancerType,
								SlowStart: &egv1a1.SlowStart{
									Window: new(gwapiv1.Duration("10ms")),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "roundrobin with SlowStart is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RoundRobinLoadBalancerType,
								SlowStart: &egv1a1.SlowStart{
									Window: new(gwapiv1.Duration("10ms")),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: " random with SlowStart is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RandomLoadBalancerType,
								SlowStart: &egv1a1.SlowStart{
									Window: new(gwapiv1.Duration("10ms")),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": Currently SlowStart is only supported for RoundRobin, LeastRequest, and BackendUtilization load balancers.",
			},
		},
		{
			desc: " consistenthash with SlowStart is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.ConsistentHashLoadBalancerType,
								SlowStart: &egv1a1.SlowStart{
									Window: new(gwapiv1.Duration("10ms")),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": Currently SlowStart is only supported for RoundRobin, LeastRequest, and BackendUtilization load balancers.",
			},
		},
		{
			desc: "backendUtilization all fields set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{
									BlackoutPeriod:                     new(gwapiv1.Duration("10s")),
									WeightUpdatePeriod:                 new(gwapiv1.Duration("10s")),
									WeightExpirationPeriod:             new(gwapiv1.Duration("10s")),
									ErrorUtilizationPenaltyPercent:     new(uint32(50)),
									MetricNamesForComputingUtilization: []string{"metric1", "metric2"},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "backendUtilization with OutOfBand fields is valid",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{
									OutOfBand: &egv1a1.OutOfBandReporting{
										ReportingPeriod: new(gwapiv1.Duration("5s")),
										Port:            new(int32(9001)),
										Authority:       new("orca.local"),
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
			desc: "backendUtilization OutOfBand port zero is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{
									OutOfBand: &egv1a1.OutOfBandReporting{Port: new(int32(0))},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer.backendUtilization.outOfBand.port: Invalid value:",
				": spec.loadBalancer.backendUtilization.outOfBand.port in body should be greater than or equal to 1",
			},
		},
		{
			desc: "backendUtilization OutOfBand port above max is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{
									OutOfBand: &egv1a1.OutOfBandReporting{Port: new(int32(70000))},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer.backendUtilization.outOfBand.port: Invalid value:",
				": spec.loadBalancer.backendUtilization.outOfBand.port in body should be less than or equal to 65535",
			},
		},
		{
			desc: "backendUtilization OutOfBand reportingPeriod of zero is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{
									OutOfBand: &egv1a1.OutOfBandReporting{ReportingPeriod: new(gwapiv1.Duration("0s"))},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer.backendUtilization.outOfBand.reportingPeriod: Invalid value:",
				": reportingPeriod must be greater than 0",
			},
		},
		{
			desc: "backendUtilization OutOfBand empty authority is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{
									OutOfBand: &egv1a1.OutOfBandReporting{Authority: new("")},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer.backendUtilization.outOfBand.authority: Invalid value:",
				": spec.loadBalancer.backendUtilization.outOfBand.authority in body should be at least 1 chars long",
			},
		},
		{
			desc: "backendUtilization OutOfBand authority with newline is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{
									OutOfBand: &egv1a1.OutOfBandReporting{Authority: new("foo\nbar")},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer.backendUtilization.outOfBand.authority: Invalid value:",
				`: spec.loadBalancer.backendUtilization.outOfBand.authority in body should match '^[^\x00\n\r]*$'`,
			},
		},
		{
			desc: "backendUtilization field nil when type is BackendUtilization",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.BackendUtilizationLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": If LoadBalancer type is BackendUtilization, backendUtilization field needs to be set.",
			},
		},
		{
			desc: "backendUtilization with SlowStart is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type:               egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{},
								SlowStart:          &egv1a1.SlowStart{Window: new(gwapiv1.Duration("10ms"))},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "backendUtilization with ZoneAware PreferLocal is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type:               egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{},
								ZoneAware:          &egv1a1.ZoneAware{PreferLocal: &egv1a1.PreferLocalZone{}},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": PreferLocal zone-aware routing is not currently supported for BackendUtilization load balancers. Only WeightedZones can be used with BackendUtilization.",
			},
		},
		{
			desc: "backendUtilization with WeightedZones is allowed",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type:               egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{},
								ZoneAware: &egv1a1.ZoneAware{
									WeightedZones: []egv1a1.WeightedZoneConfig{
										{Zone: "us-east-1a", Weight: 80},
										{Zone: "us-east-1b", Weight: 20},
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
			desc: "backendUtilization with zero penalty is valid",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type:               egv1a1.BackendUtilizationLoadBalancerType,
								BackendUtilization: &egv1a1.BackendUtilization{ErrorUtilizationPenaltyPercent: new(uint32(0))},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "dynamicModule with all fields set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.DynamicModuleLoadBalancerType,
								DynamicModule: &egv1a1.DynamicModuleLBPolicy{
									Name:         "my-module",
									LBPolicyName: "round-robin-v2",
									Config:       &apiextensionsv1.JSON{Raw: []byte(`{"key":"value"}`)},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "dynamicModule without config is valid",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.DynamicModuleLoadBalancerType,
								DynamicModule: &egv1a1.DynamicModuleLBPolicy{
									Name:         "my-module",
									LBPolicyName: "round-robin-v2",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "dynamicModule field nil when type is DynamicModule",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.DynamicModuleLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": If LoadBalancer type is DynamicModule, dynamicModule field needs to be set.",
			},
		},
		{
			desc: "dynamicModule field set when type is not DynamicModule",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RoundRobinLoadBalancerType,
								DynamicModule: &egv1a1.DynamicModuleLBPolicy{
									Name:         "my-module",
									LBPolicyName: "round-robin-v2",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": If LoadBalancer type is DynamicModule, dynamicModule field needs to be set.",
			},
		},
		{
			desc: "dynamicModule with SlowStart is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.DynamicModuleLoadBalancerType,
								DynamicModule: &egv1a1.DynamicModuleLBPolicy{
									Name:         "my-module",
									LBPolicyName: "round-robin-v2",
								},
								SlowStart: &egv1a1.SlowStart{Window: new(gwapiv1.Duration("10ms"))},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": Currently SlowStart is only supported for RoundRobin, LeastRequest, and BackendUtilization load balancers.",
			},
		},
		{
			desc: "dynamicModule with ZoneAware is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.DynamicModuleLoadBalancerType,
								DynamicModule: &egv1a1.DynamicModuleLBPolicy{
									Name:         "my-module",
									LBPolicyName: "round-robin-v2",
								},
								ZoneAware: &egv1a1.ZoneAware{PreferLocal: &egv1a1.PreferLocalZone{}},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": ZoneAware routing is not supported for DynamicModule load balancers.",
			},
		},
		{
			desc: "dynamicModule with EndpointOverride is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.DynamicModuleLoadBalancerType,
								DynamicModule: &egv1a1.DynamicModuleLBPolicy{
									Name:         "my-module",
									LBPolicyName: "round-robin-v2",
								},
								EndpointOverride: &egv1a1.EndpointOverride{
									ExtractFrom: []egv1a1.EndpointOverrideExtractFrom{
										{
											Header: new("x-custom-host"),
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.loadBalancer: Invalid value:",
				": EndpointOverride is not supported for DynamicModule load balancers.",
			},
		},
		{
			desc: "Using both httpStatus and grpcStatus in abort fault injection",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{
						Abort: &egv1a1.FaultInjectionAbort{
							HTTPStatus: new(int32(200)),
							GrpcStatus: new(int32(80)),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.faultInjection.abort: Invalid value:",
				": httpStatus and grpcStatus cannot be simultaneously defined.",
			},
		},
		{
			desc: "Using httpStatus in abort fault injection",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{
						Abort: &egv1a1.FaultInjectionAbort{
							HTTPStatus: new(int32(200)),
							Percentage: new(float32(80)),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Using grpcStatus in abort fault injection",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{
						Abort: &egv1a1.FaultInjectionAbort{
							GrpcStatus: new(int32(10)),
							Percentage: new(float32(20)),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "grpcStatus 16 (max valid value) is accepted",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{
						Abort: &egv1a1.FaultInjectionAbort{
							GrpcStatus: new(int32(16)),
							Percentage: new(float32(20)),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "grpcStatus 17 (exceeds max) is rejected",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{
						Abort: &egv1a1.FaultInjectionAbort{
							GrpcStatus: new(int32(17)),
							Percentage: new(float32(20)),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.faultInjection.abort.grpcStatus: Invalid value:",
				"should be less than or equal to 16",
			},
		},
		{
			desc: "httpStatus and grpcStatus are set at least one",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{
						Abort: &egv1a1.FaultInjectionAbort{
							Percentage: new(float32(20)),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.faultInjection.abort: Invalid value:",
				": httpStatus and grpcStatus are set at least one.",
			},
		},
		{
			desc: "Neither delay nor abort faults are set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{},
				}
			},
			wantErrors: []string{
				"spec.faultInjection: Invalid value:",
				": Delay and abort faults are set at least one.",
			},
		},
		{
			desc: "Using delay fault injection",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					FaultInjection: &egv1a1.FaultInjection{
						Delay: &egv1a1.FaultInjectionDelay{
							FixedDelay: new(gwapiv1.Duration("10ms")),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: " valid config: min, max, nil",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				valMax := new(int64(4294967295))
				valMin := new(int64(0))
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							CircuitBreaker: &egv1a1.CircuitBreaker{
								MaxConnections:      valMax,
								MaxPendingRequests:  valMin,
								MaxParallelRequests: nil,
								MaxParallelRetries:  nil,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: " invalid config: min and max values",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				valOverMax := new(int64(4294967296))
				valUnderMin := new(int64(-1))
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							CircuitBreaker: &egv1a1.CircuitBreaker{
								MaxConnections:           valOverMax,
								MaxPendingRequests:       valUnderMin,
								MaxParallelRequests:      valOverMax,
								MaxRequestsPerConnection: valUnderMin,
								MaxParallelRetries:       valOverMax,
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.circuitBreaker.MaxParallelRetries: Invalid value: 4294967296: spec.circuitBreaker.MaxParallelRetries in body should be less than or equal to 4294967295",
				"spec.circuitBreaker.maxRequestsPerConnection: Invalid value: -1: spec.circuitBreaker.maxRequestsPerConnection in body should be greater than or equal to 0",
				"spec.circuitBreaker.maxParallelRequests: Invalid value: 4294967296: spec.circuitBreaker.maxParallelRequests in body should be less than or equal to 4294967295",
				"spec.circuitBreaker.maxPendingRequests: Invalid value: -1: spec.circuitBreaker.maxPendingRequests in body should be greater than or equal to 0",
				"spec.circuitBreaker.maxConnections: Invalid value: 4294967296: spec.circuitBreaker.maxConnections in body should be less than or equal to 4294967295",
			},
		},
		{
			desc: "invalid path of http health checker",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "",
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.http.path: Invalid value: "": spec.HealthCheck.active.http.path in body should be at least 1 chars long`,
			},
		},
		{
			desc: "invalid unhealthy threshold",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									UnhealthyThreshold: new(uint32(0)),
									Type:               egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.unhealthyThreshold: Invalid value: 0: spec.HealthCheck.active.unhealthyThreshold in body should be greater than or equal to 1`,
			},
		},
		{
			desc: "invalid healthy threshold",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									HealthyThreshold: new(uint32(0)),
									Type:             egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.healthyThreshold: Invalid value: 0: spec.HealthCheck.active.healthyThreshold in body should be greater than or equal to 1`,
			},
		},
		{
			desc: "invalid active health check durations",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Timeout:  new(gwapiv1.Duration("0s")),
									Interval: new(gwapiv1.Duration("0s")),
									Type:     egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.HealthCheck.active.timeout: Invalid value:",
				": timeout must be greater than 0",
				"spec.HealthCheck.active.interval: Invalid value:",
				": interval must be greater than 0",
			},
		},
		{
			desc: "invalid passive health check durations",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Passive: &egv1a1.PassiveHealthCheck{
									Interval:         new(gwapiv1.Duration("0s")),
									BaseEjectionTime: new(gwapiv1.Duration("0s")),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.HealthCheck.passive.interval: Invalid value:",
				": interval must be greater than 0",
				"spec.HealthCheck.passive.baseEjectionTime: Invalid value:",
				": baseEjectionTime must be greater than 0",
			},
		},
		{
			desc: "valid health check durations",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Timeout:  new(gwapiv1.Duration("1s")),
									Interval: new(gwapiv1.Duration("3s")),
									Type:     egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
									},
								},
								Passive: &egv1a1.PassiveHealthCheck{
									Interval:         new(gwapiv1.Duration("10s")),
									BaseEjectionTime: new(gwapiv1.Duration("10s")),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid health checker type",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									TCP:  &egv1a1.TCPActiveHealthChecker{},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.HealthCheck.active: Invalid value:",
				": If Health Checker type is HTTP, http field needs to be set.,",
				"spec.HealthCheck.active: Invalid value:",
				": If Health Checker type is TCP, tcp field needs to be set",
			},
		},
		{
			desc: "grpc settings with non-gRPC health checker type",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									GRPC: &egv1a1.GRPCActiveHealthChecker{},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`If Health Checker type is HTTP, http field needs to be set.`,
				`The grpc field can only be set if the Health Checker type is GRPC.`,
			},
		},
		{
			desc: "grpc health checker without hostname",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeGRPC,
									GRPC: &egv1a1.GRPCActiveHealthChecker{},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "grpc health checker with valid hostname",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeGRPC,
									GRPC: &egv1a1.GRPCActiveHealthChecker{
										Hostname: new("grpc.example.com"),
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
			desc: "grpc health checker with empty hostname",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeGRPC,
									GRPC: &egv1a1.GRPCActiveHealthChecker{
										Hostname: new(""),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.grpc.hostname: Invalid value: "": spec.HealthCheck.active.grpc.hostname in body should be at least 1 chars long`,
			},
		},
		{
			desc: "grpc health checker with wildcard hostname",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeGRPC,
									GRPC: &egv1a1.GRPCActiveHealthChecker{
										Hostname: new("*.example.com"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.grpc.hostname: Invalid value: "*.example.com": spec.HealthCheck.active.grpc.hostname in body should match`,
			},
		},
		{
			desc: "grpc health checker with hostname containing a slash",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeGRPC,
									GRPC: &egv1a1.GRPCActiveHealthChecker{
										Hostname: new("grpcroute/default/grpc-route/rule/0"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.grpc.hostname: Invalid value: "grpcroute/default/grpc-route/rule/0": spec.HealthCheck.active.grpc.hostname in body should match`,
			},
		},
		{
			desc: "grpc health checker with hostname longer than 253 characters",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeGRPC,
									GRPC: &egv1a1.GRPCActiveHealthChecker{
										// 4 labels of 63 characters: 255 characters in total.
										Hostname: new(strings.TrimSuffix(strings.Repeat(strings.Repeat("a", 63)+".", 4), ".")),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.grpc.hostname: Too long`,
			},
		},

		{
			desc: "invalid http expected statuses",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path:             "/healthz",
										ExpectedStatuses: []egv1a1.HTTPStatus{99, 200},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.http.expectedStatuses[0]: Invalid value: 99: spec.HealthCheck.active.http.expectedStatuses[0] in body should be greater than or equal to 100`,
			},
		},
		{
			desc: "valid http expected statuses",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path:             "/healthz",
										ExpectedStatuses: []egv1a1.HTTPStatus{100, 200, 201},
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
			desc: "invalid http expected statuses - out of range",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path:             "/healthz",
										ExpectedStatuses: []egv1a1.HTTPStatus{200, 300, 601},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				`spec.HealthCheck.active.http.expectedStatuses[2]: Invalid value: 601: spec.HealthCheck.active.http.expectedStatuses[2] in body should be less than or equal to 599`,
			},
		},
		{
			desc: "http expected responses - invalid text payload",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
										ExpectedResponse: &egv1a1.ActiveHealthCheckPayload{
											Type:   egv1a1.ActiveHealthCheckPayloadTypeText,
											Binary: []byte{'f', 'o', 'o'},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"[spec.HealthCheck.active.http.expectedResponse: Invalid value:",
				": If payload type is Text, text field needs to be set.,",
				"spec.HealthCheck.active.http.expectedResponse: Invalid value:",
				"If payload type is Binary, binary field needs to be set.]",
			},
		},
		{
			desc: "http expected responses - invalid binary payload",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
										ExpectedResponse: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeBinary,
											Text: new("foo"),
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"[spec.HealthCheck.active.http.expectedResponse: Invalid value:",
				"If payload type is Text, text field needs to be set.,",
				"spec.HealthCheck.active.http.expectedResponse: Invalid value:",
				": If payload type is Binary, binary field needs to be set.]",
			},
		},
		{
			desc: "invalid tcp send",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeTCP,
									TCP: &egv1a1.TCPActiveHealthChecker{
										Send: &egv1a1.ActiveHealthCheckPayload{
											Type:   egv1a1.ActiveHealthCheckPayloadTypeText,
											Binary: []byte{'f', 'o', 'o'},
										},
										Receive: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeText,
											Text: new("foo"),
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.HealthCheck.active.tcp.send: Invalid value:",
				"If payload type is Text, text field needs to be set.,",
				"spec.HealthCheck.active.tcp.send: Invalid value:",
				": If payload type is Binary, binary field needs to be set.",
			},
		},
		{
			desc: "invalid tcp receive",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeTCP,
									TCP: &egv1a1.TCPActiveHealthChecker{
										Send: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeText,
											Text: new("foo"),
										},
										Receive: &egv1a1.ActiveHealthCheckPayload{
											Type:   egv1a1.ActiveHealthCheckPayloadTypeText,
											Binary: []byte{'f', 'o', 'o'},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"[spec.HealthCheck.active.tcp.receive: Invalid value:",
				": If payload type is Text, text field needs to be set.,",
				"spec.HealthCheck.active.tcp.receive: Invalid value:",
				": If payload type is Binary, binary field needs to be set.]",
			},
		},
		{
			desc: "valid udp health checker",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				setActiveHealthCheck(btp, &egv1a1.ActiveHealthCheck{
					Type: egv1a1.ActiveHealthCheckerTypeUDP,
					UDP: &egv1a1.UDPActiveHealthChecker{
						Send: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("ping"),
						},
						Receive: egv1a1.ActiveHealthCheckPayload{
							Type:   egv1a1.ActiveHealthCheckPayloadTypeBinary,
							Binary: []byte("pong"),
						},
					},
				})
			},
			wantErrors: []string{},
		},
		{
			desc: "udp health checker type without udp settings",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				setActiveHealthCheck(btp, &egv1a1.ActiveHealthCheck{
					Type: egv1a1.ActiveHealthCheckerTypeUDP,
				})
			},
			wantErrors: []string{
				"If Health Checker type is UDP, udp field needs to be set.",
			},
		},
		{
			desc: "udp settings with tcp health checker type",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				setActiveHealthCheck(btp, &egv1a1.ActiveHealthCheck{
					Type: egv1a1.ActiveHealthCheckerTypeTCP,
					TCP:  &egv1a1.TCPActiveHealthChecker{},
					UDP: &egv1a1.UDPActiveHealthChecker{
						Send: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("ping"),
						},
						Receive: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("pong"),
						},
					},
				})
			},
			wantErrors: []string{
				"If Health Checker type is UDP, udp field needs to be set.",
			},
		},
		{
			desc: "udp health checker with disableConnectionReuse",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				setActiveHealthCheck(btp, &egv1a1.ActiveHealthCheck{
					Type:                   egv1a1.ActiveHealthCheckerTypeUDP,
					DisableConnectionReuse: new(true),
					UDP: &egv1a1.UDPActiveHealthChecker{
						Send: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("ping"),
						},
						Receive: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("pong"),
						},
					},
				})
			},
			wantErrors: []string{
				"disableConnectionReuse cannot be set if the Health Checker type is UDP.",
			},
		},
		{
			desc: "udp health checker with an invalid send payload",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				setActiveHealthCheck(btp, &egv1a1.ActiveHealthCheck{
					Type: egv1a1.ActiveHealthCheckerTypeUDP,
					UDP: &egv1a1.UDPActiveHealthChecker{
						Send: egv1a1.ActiveHealthCheckPayload{
							Type:   egv1a1.ActiveHealthCheckPayloadTypeText,
							Binary: []byte("ping"),
						},
						Receive: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("pong"),
						},
					},
				})
			},
			wantErrors: []string{
				"spec.HealthCheck.active.udp.send: Invalid value:",
				"If payload type is Text, text field needs to be set.",
			},
		},
		{
			desc: "udp health checker with an empty send payload",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				setActiveHealthCheck(btp, &egv1a1.ActiveHealthCheck{
					Type: egv1a1.ActiveHealthCheckerTypeUDP,
					UDP: &egv1a1.UDPActiveHealthChecker{
						Send: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new(""),
						},
						Receive: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("pong"),
						},
					},
				})
			},
			wantErrors: []string{
				"The UDP health check send payload must not be empty.",
			},
		},
		{
			desc: "udp health checker with an empty receive payload",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				setActiveHealthCheck(btp, &egv1a1.ActiveHealthCheck{
					Type: egv1a1.ActiveHealthCheckerTypeUDP,
					UDP: &egv1a1.UDPActiveHealthChecker{
						Send: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new("ping"),
						},
						Receive: egv1a1.ActiveHealthCheckPayload{
							Type: egv1a1.ActiveHealthCheckPayloadTypeText,
							Text: new(""),
						},
					},
				})
			},
			wantErrors: []string{
				"The UDP health check receive payload must not be empty.",
			},
		},
		{
			desc: " valid timeout",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				d := gwapiv1.Duration("3s")
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Timeout: &egv1a1.Timeout{
								TCP: &egv1a1.TCPTimeout{
									ConnectTimeout: &d,
								},
								HTTP: &egv1a1.HTTPTimeout{
									ConnectionIdleTimeout: &d,
									MaxConnectionDuration: &d,
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid count of Global rate limit rules items",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				rules := make([]egv1a1.RateLimitRule, 128)
				rule := egv1a1.RateLimitRule{
					Limit: egv1a1.RateLimitValue{
						Requests: 10,
						Unit:     "Minute",
					},
				}
				for i := range rules {
					rules[i] = rule
				}

				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: rules,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid count of Global rate limit rules items",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				rules := make([]egv1a1.RateLimitRule, 257)
				rule := egv1a1.RateLimitRule{
					Limit: egv1a1.RateLimitValue{
						Requests: 10,
						Unit:     "Minute",
					},
				}
				for i := range rules {
					rules[i] = rule
				}

				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: rules,
						},
					},
				}
			},
			wantErrors: []string{
				`[spec.rateLimit.global.rules: Too many: 257: must have at most 256 items, <nil>: Invalid value:`,
				`null`,
				`some validation rules were not checked because the object was invalid; correct the existing errors to complete validation]`,
			},
		},
		{
			desc: "rate limit requests at uint32 max boundary is accepted",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{
										Requests: 4294967295,
										Unit:     "Hour",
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
			desc: "rate limit requests of one is accepted",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{
										Requests: 1,
										Unit:     "Minute",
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
			desc: "global rate limit requests of zero is accepted",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{
										Requests: 0,
										Unit:     "Minute",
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
			desc: "local rate limit requests at uint32 max boundary is accepted",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{
										Requests: 4294967295,
										Unit:     "Hour",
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
			desc: "local rate limit requests of one is accepted",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{
										Requests: 1,
										Unit:     "Minute",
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
			desc: "local rate limit requests of zero is accepted",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{
										Requests: 0,
										Unit:     "Minute",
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
			desc: "valid connectionBufferLimitBytes format",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								BufferLimit: new(resource.MustParse("1Mi")),
							},
						},
					},
				}
			},
		},
		{
			desc: "connectionBufferLimitBytes given as a number",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								BufferLimit: new(resource.MustParse("12345678")),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid connectionBufferLimitBytes format",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								BufferLimit: new(resource.MustParse("1m")),
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.connection.bufferLimit: Invalid value: \"1m\": spec.connection.bufferLimit in body should match '^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$', <nil>: Invalid value: \"\"",
			},
		},
		{
			desc: "valid preconnect perEndpointPercent",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								Preconnect: &egv1a1.PreconnectPolicy{
									PerEndpointPercent: new(uint32(100)),
								},
							},
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.LeastRequestLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid preconnect perEndpointPercent nil loadbalancer",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								Preconnect: &egv1a1.PreconnectPolicy{
									PerEndpointPercent: new(uint32(100)),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid preconnect PredictivePercent",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								Preconnect: &egv1a1.PreconnectPolicy{
									PredictivePercent:  new(uint32(110)),
									PerEndpointPercent: new(uint32(133)),
								},
							},
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RoundRobinLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid preconnect policy due to loadbalancer type",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								Preconnect: &egv1a1.PreconnectPolicy{
									PredictivePercent:  new(uint32(133)),
									PerEndpointPercent: new(uint32(150)),
								},
							},
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.LeastRequestLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{
				"Invalid value:",
				": predictivePercent in preconnect policy only works with RoundRobin or Random load balancers",
			},
		},
		{
			desc: "invalid preconnect policy due to ratio values",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							Connection: &egv1a1.BackendConnection{
								Preconnect: &egv1a1.PreconnectPolicy{
									PerEndpointPercent: new(uint32(305)),
								},
							},
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RandomLoadBalancerType,
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.connection.preconnect.perEndpointPercent: Invalid value: 305: spec.connection.preconnect.perEndpointPercent in body should be less than or equal to 300",
			},
		},
		{
			desc: "target selectors without targetRefs or targetRef",
			mutate: func(sp *egv1a1.BackendTrafficPolicy) {
				sp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group: new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:  "HTTPRoute",
								MatchLabels: map[string]string{
									"eg/namespace": "reference-apps",
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "custom response or redirect required in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Type: new(egv1a1.StatusCodeValueTypeRange),
										Range: &egv1a1.StatusCodeRange{
											Start: 100,
											End:   200,
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.responseOverride[0]: Invalid value:",
				": exactly one of response or redirect must be specified",
			},
		},
		{
			desc: "custom response in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Type: new(egv1a1.StatusCodeValueTypeRange),
										Range: &egv1a1.StatusCodeRange{
											Start: 100,
											End:   200,
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Type: new(egv1a1.ResponseValueTypeValueRef),
									ValueRef: &gwapiv1.LocalObjectReference{
										Kind: gwapiv1.Kind("ConfigMap"),
										Name: gwapiv1.ObjectName("eg"),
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
			desc: "custom redirect in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Type: new(egv1a1.StatusCodeValueTypeRange),
										Range: &egv1a1.StatusCodeRange{
											Start: 100,
											End:   200,
										},
									},
								},
							},
							Redirect: &egv1a1.CustomRedirect{
								Scheme:   new("https"),
								Hostname: new(gwapiv1a2.PreciseHostname("redirect.host")),
								Path: &gwapiv1.HTTPPathModifier{
									Type:            "ReplaceFullPath",
									ReplaceFullPath: new("/redirect"),
								},
								Port:       new(gwapiv1a2.PortNumber(9090)),
								StatusCode: new(302),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "custom redirect in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Type: new(egv1a1.StatusCodeValueTypeRange),
										Range: &egv1a1.StatusCodeRange{
											Start: 100,
											End:   200,
										},
									},
								},
							},
							Redirect: &egv1a1.CustomRedirect{
								Scheme:   new("https"),
								Hostname: new(gwapiv1a2.PreciseHostname("redirect.host")),
								Path: &gwapiv1.HTTPPathModifier{
									Type:               "ReplacePrefixMatch",
									ReplacePrefixMatch: new("/redirect"),
								},
								Port:       new(gwapiv1a2.PortNumber(9090)),
								StatusCode: new(302),
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.responseOverride[0].redirect.path: Invalid value:",
				": only ReplaceFullPath is supported for path.type",
			},
		},
		{
			desc: "status value required for type in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Type: new(egv1a1.StatusCodeValueTypeValue),
										Range: &egv1a1.StatusCodeRange{
											Start: 100,
											End:   200,
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Type: new(egv1a1.ResponseValueTypeValueRef),
									ValueRef: &gwapiv1.LocalObjectReference{
										Kind: gwapiv1.Kind("ConfigMap"),
										Name: gwapiv1.ObjectName("eg"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.responseOverride[0].match.statusCodes[0]: Invalid value:",
				": value must be set for type Value",
			},
		},
		{
			desc: "status value required for default type in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Range: &egv1a1.StatusCodeRange{
											Start: 100,
											End:   200,
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Type: new(egv1a1.ResponseValueTypeValueRef),
									ValueRef: &gwapiv1.LocalObjectReference{
										Kind: gwapiv1.Kind("ConfigMap"),
										Name: gwapiv1.ObjectName("eg"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.responseOverride[0].match.statusCodes[0]: Invalid value:",
				": value must be set for type Value",
			},
		},
		{
			desc: "status range required for type in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Type:  new(egv1a1.StatusCodeValueTypeRange),
										Value: new(100),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Type: new(egv1a1.ResponseValueTypeValueRef),
									ValueRef: &gwapiv1.LocalObjectReference{
										Kind: gwapiv1.Kind("ConfigMap"),
										Name: gwapiv1.ObjectName("eg"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.responseOverride[0].match.statusCodes[0]: Invalid value:",
				": range must be set for type Range",
			},
		},
		{
			desc: "status range invalid in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Type: new(egv1a1.StatusCodeValueTypeRange),
										Range: &egv1a1.StatusCodeRange{
											Start: 200,
											End:   100,
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Type: new(egv1a1.ResponseValueTypeValueRef),
									ValueRef: &gwapiv1.LocalObjectReference{
										Kind: gwapiv1.Kind("ConfigMap"),
										Name: gwapiv1.ObjectName("eg"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"end must be greater than start",
			},
		},
		{
			desc: "response status code invalid in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(500),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								StatusCode: new(-1),
								Body: &egv1a1.CustomResponseBody{
									Type:   new(egv1a1.ResponseValueTypeInline),
									Inline: new("error"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.responseOverride[0].response.statusCode: Invalid value: -1: spec.responseOverride[0].response.statusCode in body should be greater than or equal to 200",
			},
		},
		{
			desc: "response status code below 200 invalid in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(500),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								StatusCode: new(100),
								Body: &egv1a1.CustomResponseBody{
									Type:   new(egv1a1.ResponseValueTypeInline),
									Inline: new("error"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.responseOverride[0].response.statusCode: Invalid value: 100: spec.responseOverride[0].response.statusCode in body should be greater than or equal to 200",
			},
		},
		{
			desc: "response status code 200 valid in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(500),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								StatusCode: new(200),
								Body: &egv1a1.CustomResponseBody{
									Type:   new(egv1a1.ResponseValueTypeInline),
									Inline: new("error"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "default require inline response body in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(100),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									ValueRef: &gwapiv1.LocalObjectReference{
										Kind: gwapiv1.Kind("ConfigMap"),
										Name: gwapiv1.ObjectName("eg"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"inline must be set for type Inline",
			},
		},
		{
			desc: "response header match in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								ResponseHeaders: []egv1a1.ResponseOverrideHeaderMatch{
									{
										Name: "X-Custom-Header",
										Value: egv1a1.StringMatch{
											Type:  new(egv1a1.StringMatchExact),
											Value: "custom-value",
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Inline: new("foo"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "status code and response header match in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(503),
									},
								},
								ResponseHeaders: []egv1a1.ResponseOverrideHeaderMatch{
									{
										Name: "X-Error-Type",
										Value: egv1a1.StringMatch{
											Type:  new(egv1a1.StringMatchPrefix),
											Value: "upstream-",
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Inline: new("foo"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "request header only match in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								RequestHeaders: []egv1a1.ResponseOverrideHeaderMatch{
									{
										Name: "X-Client-Type",
										Value: egv1a1.StringMatch{
											Type:  new(egv1a1.StringMatchExact),
											Value: "browser",
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Inline: new("foo"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "status code, request header and response header match in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(503),
									},
								},
								RequestHeaders: []egv1a1.ResponseOverrideHeaderMatch{
									{
										Name: "X-Client-Type",
										Value: egv1a1.StringMatch{
											Type:  new(egv1a1.StringMatchExact),
											Value: "browser",
										},
									},
								},
								ResponseHeaders: []egv1a1.ResponseOverrideHeaderMatch{
									{
										Name: "X-Error-Type",
										Value: egv1a1.StringMatch{
											Type:  new(egv1a1.StringMatchPrefix),
											Value: "upstream-",
										},
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Inline: new("foo"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "neither status code nor request/response header in response override",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Inline: new("foo"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"at least one of statusCodes, requestHeaders or responseHeaders must be specified",
			},
		},
		{
			desc: "both targetref and targetrefs specified",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(100),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Type:   new(egv1a1.ResponseValueTypeValueRef),
									Inline: new("foo"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"valueRef must be set for type ValueRef",
			},
		},
		{
			desc: "both targetref and targetrefs specified",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(100),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								Body: &egv1a1.CustomResponseBody{
									Type: new(egv1a1.ResponseValueTypeValueRef),
									ValueRef: &gwapiv1.LocalObjectReference{
										Kind: gwapiv1.Kind("Foo"),
										Name: gwapiv1.ObjectName("eg"),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"only ConfigMap is supported for ValueRe",
			},
		},
		{
			desc: "valid Global rate limit rules with request and response hit addends",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				rules := []egv1a1.RateLimitRule{
					{
						Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
						Cost: &egv1a1.RateLimitCost{
							Request: &egv1a1.RateLimitCostSpecifier{From: egv1a1.RateLimitCostFromNumber, Number: new(uint64(200))},
						},
					},
					{
						Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
						Cost: &egv1a1.RateLimitCost{
							Response: &egv1a1.RateLimitCostSpecifier{From: egv1a1.RateLimitCostFromNumber, Number: new(uint64(200))},
						},
					},
					{
						Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
						Cost: &egv1a1.RateLimitCost{
							Request:  &egv1a1.RateLimitCostSpecifier{From: egv1a1.RateLimitCostFromNumber, Number: new(uint64(200))},
							Response: &egv1a1.RateLimitCostSpecifier{From: egv1a1.RateLimitCostFromNumber, Number: new(uint64(200))},
						},
					},
					{
						Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
						Cost: &egv1a1.RateLimitCost{
							Request: &egv1a1.RateLimitCostSpecifier{
								From: egv1a1.RateLimitCostFromMetadata,
								Metadata: &egv1a1.RateLimitCostMetadata{
									Namespace: "com.test.my_filter",
									Key:       "on_request_key",
								},
							},
							Response: &egv1a1.RateLimitCostSpecifier{
								From: egv1a1.RateLimitCostFromMetadata,
								Metadata: &egv1a1.RateLimitCostMetadata{
									Namespace: "com.test.my_filter",
									Key:       "on_response_key",
								},
							},
						},
					},
				}

				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: rules,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid Global rate limit rules with request cost specifying both number and metadata fields",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
									Cost: &egv1a1.RateLimitCost{
										Request: &egv1a1.RateLimitCostSpecifier{
											From:     egv1a1.RateLimitCostFromNumber,
											Metadata: &egv1a1.RateLimitCostMetadata{},
											Number:   new(uint64(200)),
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.rateLimit.global.rules[0].cost.request: Invalid value:",
				": only one of number or metadata can be specified",
			},
		},
		{
			desc: "valid Global rate limit rule with refund on response",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Hour"},
									Cost: &egv1a1.RateLimitCost{
										Request: &egv1a1.RateLimitCostSpecifier{
											From:   egv1a1.RateLimitCostFromNumber,
											Number: new(uint64(1)),
										},
										RefundOnResponse: new(true),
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
			desc: "invalid Global rate limit rule with refund on response and metadata request cost",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Hour"},
									Cost: &egv1a1.RateLimitCost{
										Request: &egv1a1.RateLimitCostSpecifier{
											From: egv1a1.RateLimitCostFromMetadata,
											Metadata: &egv1a1.RateLimitCostMetadata{
												Namespace: "com.test.my_filter",
												Key:       "on_request_key",
											},
										},
										RefundOnResponse: new(true),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.rateLimit.global.rules[0].cost: Invalid value:",
				": refundOnResponse requires a Number request cost and cannot be used with a response cost",
			},
		},
		{
			desc: "invalid Global rate limit rule with refund on response and Number request cost set from metadata",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Hour"},
									Cost: &egv1a1.RateLimitCost{
										Request: &egv1a1.RateLimitCostSpecifier{
											From: egv1a1.RateLimitCostFromNumber,
											Metadata: &egv1a1.RateLimitCostMetadata{
												Namespace: "com.test.my_filter",
												Key:       "on_request_key",
											},
										},
										RefundOnResponse: new(true),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.rateLimit.global.rules[0].cost: Invalid value:",
				": refundOnResponse requires a Number request cost and cannot be used with a response cost",
			},
		},
		{
			desc: "invalid Global rate limit rule with refund on response and Number request cost without a number",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Hour"},
									Cost: &egv1a1.RateLimitCost{
										Request: &egv1a1.RateLimitCostSpecifier{
											From: egv1a1.RateLimitCostFromNumber,
										},
										RefundOnResponse: new(true),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.rateLimit.global.rules[0].cost: Invalid value:",
				": refundOnResponse requires a Number request cost and cannot be used with a response cost",
			},
		},
		{
			desc: "invalid count of local rate limit rules specifying costPerResponse",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
									Cost: &egv1a1.RateLimitCost{
										// This is not supported for LocalRateLimit.
										Response: &egv1a1.RateLimitCostSpecifier{From: egv1a1.RateLimitCostFromNumber, Number: new(uint64(200))},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{`response cost and refundOnResponse are not supported for Local Rate Limits`},
		},
		{
			desc: "invalid local rate limit rule with refund on response",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
									Cost: &egv1a1.RateLimitCost{
										// This is not supported for LocalRateLimit.
										Request:          &egv1a1.RateLimitCostSpecifier{From: egv1a1.RateLimitCostFromNumber, Number: new(uint64(1))},
										RefundOnResponse: new(true),
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{`response cost and refundOnResponse are not supported for Local Rate Limits`},
		},
		{
			desc: "valid local rate limit rule with refund on response set to false",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
									Cost: &egv1a1.RateLimitCost{
										Request:          &egv1a1.RateLimitCostSpecifier{From: egv1a1.RateLimitCostFromNumber, Number: new(uint64(1))},
										RefundOnResponse: new(false),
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
			desc: "invalid local rate limit rule sourcing limit from metadata",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									Limit: egv1a1.RateLimitValue{
										Requests: 10,
										Unit:     "Minute",
										// This is not supported for LocalRateLimit.
										FromMetadata: &egv1a1.RateLimitValueMetadata{Namespace: "something.com", Key: "some_limit"},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{`limit fromMetadata is not supported for Local Rate Limits`},
		},
		{
			desc: "valid Distinct header rate limit overrides",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									ClientSelectors: []egv1a1.RateLimitSelectCondition{
										{
											Headers: []egv1a1.HeaderMatch{
												{
													Name: "x-user-id",
													Type: new(egv1a1.HeaderMatchDistinct),
												},
											},
										},
									},
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Second"},
									Overrides: []egv1a1.RateLimitOverride{
										{Value: "client-a", Limit: egv1a1.RateLimitValue{Requests: 15, Unit: "Second"}},
										{Value: "client-b", Limit: egv1a1.RateLimitValue{Requests: 20, Unit: "Second"}},
										{Value: "client-c", Limit: egv1a1.RateLimitValue{Requests: 5, Unit: "Second"}},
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
			desc: "valid Distinct query parameter rate limit overrides",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									ClientSelectors: []egv1a1.RateLimitSelectCondition{
										{
											QueryParams: []egv1a1.QueryParamMatch{
												{
													Name: "user",
													Type: new(egv1a1.QueryParamMatchDistinct),
												},
											},
										},
									},
									Limit:     egv1a1.RateLimitValue{Requests: 10, Unit: "Second"},
									Overrides: []egv1a1.RateLimitOverride{{Value: "alice", Limit: egv1a1.RateLimitValue{Requests: 15, Unit: "Second"}}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid Distinct CIDR rate limit overrides",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									ClientSelectors: []egv1a1.RateLimitSelectCondition{
										{
											SourceCIDR: &egv1a1.SourceMatch{
												Type:  new(egv1a1.SourceMatchDistinct),
												Value: "192.168.0.0/16",
											},
										},
									},
									Limit:     egv1a1.RateLimitValue{Requests: 10, Unit: "Second"},
									Overrides: []egv1a1.RateLimitOverride{{Value: "192.168.0.10", Limit: egv1a1.RateLimitValue{Requests: 15, Unit: "Second"}}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "overrides is not supported for Local Rate Limits",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Local: &egv1a1.LocalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									ClientSelectors: []egv1a1.RateLimitSelectCondition{
										{
											Headers: []egv1a1.HeaderMatch{
												{
													Name: "x-user-id",
													Type: new(egv1a1.HeaderMatchDistinct),
												},
											},
										},
									},
									Limit:     egv1a1.RateLimitValue{Requests: 10, Unit: "Second"},
									Overrides: []egv1a1.RateLimitOverride{{Value: "client-a", Limit: egv1a1.RateLimitValue{Requests: 15, Unit: "Second"}}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{`overrides is not supported for Local Rate Limits`},
		},
		{
			desc: "overrides and limit.fromMetadata are mutually exclusive",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									ClientSelectors: []egv1a1.RateLimitSelectCondition{
										{
											Headers: []egv1a1.HeaderMatch{
												{
													Name: "x-user-id",
													Type: new(egv1a1.HeaderMatchDistinct),
												},
											},
										},
									},
									Limit: egv1a1.RateLimitValue{
										Requests:     10,
										Unit:         "Second",
										FromMetadata: &egv1a1.RateLimitValueMetadata{Namespace: "something.com", Key: "some_limit"},
									},
									Overrides: []egv1a1.RateLimitOverride{{Value: "client-a", Limit: egv1a1.RateLimitValue{Requests: 15, Unit: "Second"}}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"overrides and limit.fromMetadata are mutually exclusive"},
		},
		{
			desc: "override value must not be wildcard",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									ClientSelectors: []egv1a1.RateLimitSelectCondition{
										{
											Headers: []egv1a1.HeaderMatch{
												{
													Name: "x-user-id",
													Type: new(egv1a1.HeaderMatchDistinct),
												},
											},
										},
									},
									Limit:     egv1a1.RateLimitValue{Requests: 10, Unit: "Second"},
									Overrides: []egv1a1.RateLimitOverride{{Value: "*", Limit: egv1a1.RateLimitValue{Requests: 15, Unit: "Second"}}},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"override value must not be '*'"},
		},
		{
			desc: "invalid RateLimitSelectCondition with no selectors",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					RateLimit: &egv1a1.RateLimitSpec{
						Global: &egv1a1.GlobalRateLimit{
							Rules: []egv1a1.RateLimitRule{
								{
									ClientSelectors: []egv1a1.RateLimitSelectCondition{
										{
											// No headers, methods, path, or sourceCIDR specified
										},
									},
									Limit: egv1a1.RateLimitValue{Requests: 10, Unit: "Minute"},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"at least one of headers, methods, path, sourceCIDR or queryParams must be specified"},
		},
		{
			desc: "panicThreshold is set",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								PanicThreshold: new(uint32(80)),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "panicThreshold fails validation",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								PanicThreshold: new(uint32(200)),
							},
						},
					},
				}
			},
			wantErrors: []string{`Invalid value: 200: spec.healthCheck.panicThreshold in body should be less than or equal to 100`},
		},
		{
			desc: "websocket with connect config",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type:    "websocket",
							Connect: &egv1a1.ConnectConfig{},
						},
					},
				}
			},
			wantErrors: []string{"The connect configuration is only allowed when the type is CONNECT."},
		},
		{
			desc: "http connect config",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type:    "CONNECT",
							Connect: &egv1a1.ConnectConfig{},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "request buffer without http upgrade",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					RequestBuffer: &egv1a1.RequestBuffer{
						Limit: resource.MustParse("1Mi"),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "http upgrade without request buffer",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type: "websocket",
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "request buffer with mode LimitOnly and http upgrade",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					RequestBuffer: &egv1a1.RequestBuffer{
						Limit: resource.MustParse("1Mi"),
						Mode:  new(egv1a1.RequestBufferModeLimitOnly),
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type: "websocket",
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid request buffer limit format",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					RequestBuffer: &egv1a1.RequestBuffer{
						Limit: resource.MustParse("1m"),
						Mode:  new(egv1a1.RequestBufferModeLimitOnly),
					},
				}
			},
			wantErrors: []string{
				"spec.requestBuffer.limit: Invalid value: \"1m\": spec.requestBuffer.limit in body should match '^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$'",
			},
		},
		{
			desc: "invalid request buffer mode",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					RequestBuffer: &egv1a1.RequestBuffer{
						Limit: resource.MustParse("1Mi"),
						Mode:  new(egv1a1.RequestBufferMode("Foo")),
					},
				}
			},
			wantErrors: []string{
				"spec.requestBuffer.mode: Unsupported value: \"Foo\": supported values: \"BufferAndLimit\", \"LimitOnly\"",
			},
		},
		{
			desc: "request buffer with websocket upgrade",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					RequestBuffer: &egv1a1.RequestBuffer{
						Limit: resource.MustParse("1Mi"),
						Mode:  new(egv1a1.RequestBufferModeBufferAndLimit),
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type: "websocket",
						},
					},
				}
			},
			wantErrors: []string{"requestBuffer with mode BufferAndLimit cannot be used together with httpUpgrade"},
		},
		{
			desc: "request buffer with defaulted mode and websocket upgrade",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					RequestBuffer: &egv1a1.RequestBuffer{
						Limit: resource.MustParse("1Mi"),
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type: "websocket",
						},
					},
				}
			},
			wantErrors: []string{"requestBuffer with mode BufferAndLimit cannot be used together with httpUpgrade"},
		},
		{
			desc: "request buffer with connect upgrade",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					RequestBuffer: &egv1a1.RequestBuffer{
						Limit: resource.MustParse("1Mi"),
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type: "CONNECT",
						},
					},
				}
			},
			wantErrors: []string{"requestBuffer with mode BufferAndLimit cannot be used together with httpUpgrade"},
		},
		{
			desc: "http with connect config",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					HTTPUpgrade: []*egv1a1.ProtocolUpgradeConfig{
						{
							Type: "CONNECT",
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "endpointOverride field with valid configuration",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RoundRobinLoadBalancerType,
								EndpointOverride: &egv1a1.EndpointOverride{
									ExtractFrom: []egv1a1.EndpointOverrideExtractFrom{
										{
											Header: new("x-custom-host"),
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
			desc: "custom response with valid header - no remove",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(500),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								StatusCode: new(503),
								Header: &gwapiv1.HTTPHeaderFilter{
									Set: []gwapiv1.HTTPHeader{
										{Name: "x-custom-header", Value: "custom-value"},
									},
									Add: []gwapiv1.HTTPHeader{
										{Name: "x-added-header", Value: "added-value"},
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
			desc: "custom response with invalid header - remove not allowed",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ResponseOverride: []*egv1a1.ResponseOverride{
						{
							Match: egv1a1.CustomResponseMatch{
								StatusCodes: []egv1a1.StatusCodeMatch{
									{
										Value: new(500),
									},
								},
							},
							Response: &egv1a1.CustomResponse{
								StatusCode: new(503),
								Header: &gwapiv1.HTTPHeaderFilter{
									Set: []gwapiv1.HTTPHeader{
										{Name: "x-custom-header", Value: "custom-value"},
									},
									Remove: []string{"x-remove-header"},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"Remove is not supported for Header in CustomResponse",
			},
		},

		{
			desc: "endpointOverride source with valid header only",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							LoadBalancer: &egv1a1.LoadBalancer{
								Type: egv1a1.RoundRobinLoadBalancerType,
								EndpointOverride: &egv1a1.EndpointOverride{
									ExtractFrom: []egv1a1.EndpointOverrideExtractFrom{
										{
											Header: new("x-custom-host"),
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
			desc: "valid compressor field only",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					Compressor: []*egv1a1.Compression{
						{
							Type: egv1a1.GzipCompressorType,
							Gzip: &egv1a1.GzipCompressor{},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid compressor with custom settings",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					Compressor: []*egv1a1.Compression{
						{
							Type: egv1a1.GzipCompressorType,
							Gzip: &egv1a1.GzipCompressor{
								CompressionLevel:    new(uint32(9)),
								CompressionStrategy: new(egv1a1.GzipCompressionStrategyRLE),
								MemoryLevel:         new(uint32(8)),
								WindowBits:          new(uint32(15)),
								ChunkSize:           new(uint32(8192)),
							},
						},
						{
							Type: egv1a1.BrotliCompressorType,
							Brotli: &egv1a1.BrotliCompressor{
								Quality:                       new(uint32(11)),
								EncoderMode:                   new(egv1a1.BrotliEncoderModeText),
								WindowBits:                    new(uint32(24)),
								InputBlockBits:                new(uint32(16)),
								ChunkSize:                     new(uint32(4096)),
								DisableLiteralContextModeling: new(true),
							},
						},
						{
							Type: egv1a1.ZstdCompressorType,
							Zstd: &egv1a1.ZstdCompressor{
								CompressionLevel: new(uint32(22)),
								EnableChecksum:   new(true),
								Strategy:         new(egv1a1.ZstdCompressionStrategyBTUltra2),
								ChunkSize:        new(uint32(65536)),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid brotli quality 0",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					Compressor: []*egv1a1.Compression{
						{
							Type: egv1a1.BrotliCompressorType,
							Brotli: &egv1a1.BrotliCompressor{
								Quality: new(uint32(0)),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "compressor settings out of range - should fail",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					Compressor: []*egv1a1.Compression{
						{
							Type: egv1a1.GzipCompressorType,
							Gzip: &egv1a1.GzipCompressor{
								CompressionLevel: new(uint32(10)),
								MemoryLevel:      new(uint32(0)),
								WindowBits:       new(uint32(16)),
								ChunkSize:        new(uint32(1024)),
							},
						},
						{
							Type: egv1a1.BrotliCompressorType,
							Brotli: &egv1a1.BrotliCompressor{
								Quality:        new(uint32(12)),
								WindowBits:     new(uint32(25)),
								InputBlockBits: new(uint32(15)),
							},
						},
						{
							Type: egv1a1.ZstdCompressorType,
							Zstd: &egv1a1.ZstdCompressor{
								CompressionLevel: new(uint32(23)),
								ChunkSize:        new(uint32(65537)),
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.compressor[0].gzip.compressionLevel: Invalid value: 10: spec.compressor[0].gzip.compressionLevel in body should be less than or equal to 9",
				"spec.compressor[0].gzip.memoryLevel: Invalid value: 0: spec.compressor[0].gzip.memoryLevel in body should be greater than or equal to 1",
				"spec.compressor[0].gzip.windowBits: Invalid value: 16: spec.compressor[0].gzip.windowBits in body should be less than or equal to 15",
				"spec.compressor[0].gzip.chunkSize: Invalid value: 1024: spec.compressor[0].gzip.chunkSize in body should be greater than or equal to 4096",
				"spec.compressor[1].brotli.quality: Invalid value: 12: spec.compressor[1].brotli.quality in body should be less than or equal to 11",
				"spec.compressor[1].brotli.windowBits: Invalid value: 25: spec.compressor[1].brotli.windowBits in body should be less than or equal to 24",
				"spec.compressor[1].brotli.inputBlockBits: Invalid value: 15: spec.compressor[1].brotli.inputBlockBits in body should be greater than or equal to 16",
				"spec.compressor[2].zstd.compressionLevel: Invalid value: 23: spec.compressor[2].zstd.compressionLevel in body should be less than or equal to 22",
				"spec.compressor[2].zstd.chunkSize: Invalid value: 65537: spec.compressor[2].zstd.chunkSize in body should be less than or equal to 65536",
			},
		},
		{
			desc: "compressor settings not matching the compressor type - should fail",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					Compressor: []*egv1a1.Compression{
						{
							Type: egv1a1.GzipCompressorType,
							Gzip: &egv1a1.GzipCompressor{},
							Brotli: &egv1a1.BrotliCompressor{
								Quality: new(uint32(11)),
							},
						},
						{
							Type: egv1a1.BrotliCompressorType,
							Zstd: &egv1a1.ZstdCompressor{},
						},
						{
							Type: egv1a1.ZstdCompressorType,
							Gzip: &egv1a1.GzipCompressor{},
						},
					},
				}
			},
			wantErrors: []string{
				"The brotli configuration is only allowed when the type is Brotli.",
				"The zstd configuration is only allowed when the type is Zstd.",
				"The gzip configuration is only allowed when the type is Gzip.",
			},
		},
		{
			desc: "more compressors than compressor types - should fail",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					Compressor: []*egv1a1.Compression{
						{Type: egv1a1.GzipCompressorType, Gzip: &egv1a1.GzipCompressor{}},
						{Type: egv1a1.BrotliCompressorType, Brotli: &egv1a1.BrotliCompressor{}},
						{Type: egv1a1.ZstdCompressorType, Zstd: &egv1a1.ZstdCompressor{}},
						{Type: egv1a1.GzipCompressorType, Gzip: &egv1a1.GzipCompressor{}},
					},
				}
			},
			wantErrors: []string{"spec.compressor: Too many: 4: must have at most 3 items"},
		},
		{
			desc: "duplicate compressor types - should fail",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					Compressor: []*egv1a1.Compression{
						{Type: egv1a1.GzipCompressorType, Gzip: &egv1a1.GzipCompressor{CompressionLevel: new(uint32(1))}},
						{Type: egv1a1.GzipCompressorType, Gzip: &egv1a1.GzipCompressor{CompressionLevel: new(uint32(9))}},
					},
				}
			},
			wantErrors: []string{"compressor types must be unique"},
		},
		{
			desc: "valid bandwidthLimit with request only",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{
						Request: &egv1a1.BandwidthLimitRequestConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("10M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid bandwidthLimit with response only",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{
						Response: &egv1a1.BandwidthLimitResponseConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("100M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid bandwidthLimit with request and response set to different limits",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{
						Request: &egv1a1.BandwidthLimitRequestConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("10M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
						},
						Response: &egv1a1.BandwidthLimitResponseConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("100M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid bandwidthLimit with response and responseTrailers",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{
						Response: &egv1a1.BandwidthLimitResponseConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("10M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
							ResponseTrailers: &egv1a1.BandwidthLimitResponseTrailers{
								Prefix: new("x-eg"),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid bandwidthLimit prefix with carriage return",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{
						Response: &egv1a1.BandwidthLimitResponseConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("10M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
							ResponseTrailers: &egv1a1.BandwidthLimitResponseTrailers{
								Prefix: new("x-eg\r"),
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.bandwidthLimit.response.responseTrailers.prefix",
				"in body should match",
			},
		},
		{
			desc: "invalid bandwidthLimit prefix with newline",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{
						Response: &egv1a1.BandwidthLimitResponseConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("10M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
							ResponseTrailers: &egv1a1.BandwidthLimitResponseTrailers{
								Prefix: new("x-eg\n"),
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.bandwidthLimit.response.responseTrailers.prefix",
				"in body should match",
			},
		},
		{
			desc: "invalid bandwidthLimit prefix with null byte",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{
						Response: &egv1a1.BandwidthLimitResponseConfig{
							Limit: egv1a1.BandwidthLimitValue{
								Value: resource.MustParse("10M"),
								Unit:  egv1a1.BandwidthLimitUnitSecond,
							},
							ResponseTrailers: &egv1a1.BandwidthLimitResponseTrailers{
								Prefix: new("x-eg\x00"),
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.bandwidthLimit.response.responseTrailers.prefix",
				"in body should match",
			},
		},
		{
			desc: "invalid bandwidthLimit with neither request nor response",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BandwidthLimit: &egv1a1.BandwidthLimitSpec{},
				}
			},
			wantErrors: []string{"at least one of request or response must be specified"},
		},
		{
			desc: "valid HTTP healthcheck requestBody with lowercase post method",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path:   "/healthz",
										Method: new("post"),
										RequestBody: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeText,
											Text: new("ping"),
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
			desc: "invalid HTTP healthcheck requestBody without a method (defaults to GET)",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
										RequestBody: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeText,
											Text: new("ping"),
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"The requestBody field can only be set when method is POST or PUT"},
		},
		{
			desc: "invalid HTTP healthcheck requestBody with lowercase get method",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path:   "/healthz",
										Method: new("get"),
										RequestBody: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeText,
											Text: new("ping"),
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"The requestBody field can only be set when method is POST or PUT"},
		},
		{
			desc: "invalid HTTP healthcheck requestBody with empty method",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path:   "/healthz",
										Method: new(""),
										RequestBody: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeText,
											Text: new("ping"),
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"The requestBody field can only be set when method is POST or PUT"},
		},
		{
			desc: "valid HTTP healthcheck without requestBody and default method",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: "gateway.networking.k8s.io",
									Kind:  "Gateway",
									Name:  "eg",
								},
							},
						},
					},
					BackendSettings: egv1a1.BackendSettings{
						ClusterSettings: egv1a1.ClusterSettings{
							HealthCheck: &egv1a1.HealthCheck{
								Active: &egv1a1.ActiveHealthCheck{
									Type: egv1a1.ActiveHealthCheckerTypeHTTP,
									HTTP: &egv1a1.HTTPActiveHealthChecker{
										Path: "/healthz",
										ExpectedResponse: &egv1a1.ActiveHealthCheckPayload{
											Type: egv1a1.ActiveHealthCheckPayloadTypeText,
											Text: new("ok"),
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
			desc: "valid http3 with default mode",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ClusterSettings: egv1a1.ClusterSettings{
						HTTP3: &egv1a1.BackendHTTP3Settings{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid http3 mode Always",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ClusterSettings: egv1a1.ClusterSettings{
						HTTP3: &egv1a1.BackendHTTP3Settings{
							Mode: new(egv1a1.BackendHTTP3ModeAlways),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid http3 mode",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ClusterSettings: egv1a1.ClusterSettings{
						HTTP3: &egv1a1.BackendHTTP3Settings{
							Mode: new(egv1a1.BackendHTTP3Mode("Sometimes")),
						},
					},
				}
			},
			wantErrors: []string{"spec.http3.mode: Unsupported value: \"Sometimes\""},
		},
		{
			desc: "invalid http3 with useClientProtocol",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ClusterSettings: egv1a1.ClusterSettings{
						HTTP3: &egv1a1.BackendHTTP3Settings{},
					},
					UseClientProtocol: new(true),
				}
			},
			wantErrors: []string{"useClientProtocol cannot be used together with http3"},
		},
		{
			desc: "invalid http3 with proxyProtocol",
			mutate: func(btp *egv1a1.BackendTrafficPolicy) {
				btp.Spec = egv1a1.BackendTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("Gateway"),
									Name:  gwapiv1.ObjectName("eg"),
								},
							},
						},
					},
					ClusterSettings: egv1a1.ClusterSettings{
						HTTP3: &egv1a1.BackendHTTP3Settings{},
						ProxyProtocol: &egv1a1.ProxyProtocol{
							Version: egv1a1.ProxyProtocolVersionV2,
						},
					},
				}
			},
			wantErrors: []string{"proxyProtocol cannot be used together with http3"},
		},
	}
}

func TestBackendTrafficPolicyTarget(t *testing.T) {
	ctx := context.Background()

	for _, tc := range backendTrafficPolicyCases() {
		t.Run(tc.desc, func(t *testing.T) {
			btp := baseBTP.DeepCopy()
			btp.Name = fmt.Sprintf("btp-%v", time.Now().UnixNano())

			if tc.mutate != nil {
				tc.mutate(btp)
			}
			err := c.Create(ctx, btp)

			if tc.mutateStatus != nil {
				tc.mutateStatus(btp)
				err = c.Status().Update(ctx, btp)
			}

			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating BackendTrafficPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating BackendTrafficPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}

	// A negative quality cannot be set through the typed API since the field is a uint32.
	t.Run("brotli quality below minimum - should fail", func(t *testing.T) {
		btp := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": egv1a1.GroupVersion.String(),
			"kind":       egv1a1.KindBackendTrafficPolicy,
			"metadata": map[string]any{
				"name":      fmt.Sprintf("btp-%v", time.Now().UnixNano()),
				"namespace": metav1.NamespaceDefault,
			},
			"spec": map[string]any{
				"targetRef": map[string]any{
					"group": "gateway.networking.k8s.io",
					"kind":  "Gateway",
					"name":  "eg",
				},
				"compressor": []any{
					map[string]any{
						"type":   string(egv1a1.BrotliCompressorType),
						"brotli": map[string]any{"quality": int64(-1)},
					},
				},
			},
		}}

		wantError := "spec.compressor[0].brotli.quality: Invalid value: -1: spec.compressor[0].brotli.quality in body should be greater than or equal to 0"
		if err := c.Create(ctx, btp); err == nil || !strings.Contains(err.Error(), wantError) {
			t.Fatalf("Unexpected response while creating BackendTrafficPolicy; got err=\n%v\n;want error=%q", err, wantError)
		}
	})

	// An unset limit cannot be expressed through the typed API (resource.Quantity is a struct, so
	// omitempty does not drop it), so these cases use unstructured objects.
	for name, requestBuffer := range map[string]map[string]any{
		"request buffer without limit - should fail":               {},
		"request buffer with only mode and no limit - should fail": {"mode": string(egv1a1.RequestBufferModeLimitOnly)},
	} {
		t.Run(name, func(t *testing.T) {
			btp := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": egv1a1.GroupVersion.String(),
				"kind":       egv1a1.KindBackendTrafficPolicy,
				"metadata": map[string]any{
					"name":      fmt.Sprintf("btp-%v", time.Now().UnixNano()),
					"namespace": metav1.NamespaceDefault,
				},
				"spec": map[string]any{
					"targetRef": map[string]any{
						"group": "gateway.networking.k8s.io",
						"kind":  "Gateway",
						"name":  "eg",
					},
					"requestBuffer": requestBuffer,
				},
			}}

			wantError := "limit must be set"
			if err := c.Create(ctx, btp); err == nil || !strings.Contains(err.Error(), wantError) {
				t.Fatalf("Unexpected response while creating BackendTrafficPolicy; got err=\n%v\n;want error=%q", err, wantError)
			}
		})
	}
}

// setActiveHealthCheck points btp at the eg Gateway with the given active health check.
func setActiveHealthCheck(btp *egv1a1.BackendTrafficPolicy, active *egv1a1.ActiveHealthCheck) {
	btp.Spec = egv1a1.BackendTrafficPolicySpec{
		PolicyTargetReferences: egv1a1.PolicyTargetReferences{
			TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
				{
					LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
						Group: gwapiv1.Group("gateway.networking.k8s.io"),
						Kind:  gwapiv1.Kind("Gateway"),
						Name:  gwapiv1.ObjectName("eg"),
					},
				},
			},
		},
		BackendSettings: egv1a1.BackendSettings{
			ClusterSettings: egv1a1.ClusterSettings{
				HealthCheck: &egv1a1.HealthCheck{Active: active},
			},
		},
	}
}
