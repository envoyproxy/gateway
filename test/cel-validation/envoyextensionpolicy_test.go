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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1a2 "sigs.k8s.io/gateway-api/apis/v1alpha2"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestEnvoyExtensionPolicyTarget(t *testing.T) {
	ctx := context.Background()
	baseeep := egv1a1.EnvoyExtensionPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "eep",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.EnvoyExtensionPolicySpec{},
	}

	sectionName := gwapiv1a2.SectionName("foo")

	cases := []struct {
		desc         string
		mutate       func(eep *egv1a1.EnvoyExtensionPolicy)
		mutateStatus func(eep *egv1a1.EnvoyExtensionPolicy)
		wantErrors   []string
	}{
		{
			desc: "valid gateway targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
			desc: "valid httproute targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
			desc: "valid listenerset targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listener-set"),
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
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listener-set"),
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
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listener-set"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"mergeType can only be used with xRoute targets"},
		},
		{
			desc: "mergeType rejected on ListenerSet targetRefs",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
									Name:  gwapiv1.ObjectName("listener-set"),
								},
							},
						},
					},
					MergeType: new(egv1a1.StrategicMerge),
				}
			},
			wantErrors: []string{"mergeType can only be used with xRoute targets"},
		},
		{
			desc: "mergeType rejected on ListenerSet targetSelector",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
			wantErrors: []string{"mergeType can only be used with xRoute targets"},
		},
		{
			desc: "no targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": either targetRef or targetRefs must be used",
			},
		},
		{
			desc: "targetRef unsupported kind - targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
				": this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/UDPRoute/TLSRoute",
			},
		},
		{
			desc: "targetRef unsupported kind - targetRefs",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
				": this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/UDPRoute/TLSRoute",
			},
		},
		{
			desc: "targetRef unsupported group - targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
				": this policy can only have a targetRefs[*].group of gateway.networking.k8s.io",
			},
		},
		{
			desc: "targetRef unsupported group - targetRefs",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
				": this policy can only have a targetRefs[*].group of gateway.networking.k8s.io",
			},
		},
		{
			desc: "targetRef unsupported group and kind - targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
				": this policy can only have a targetRefs[*].group of gateway.networking.k8s.io",
				": this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/UDPRoute/TLSRoute",
			},
		},
		{
			desc: "targetRef unsupported group and kind - targetRefs",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
				": this policy can only have a targetRefs[*].group of gateway.networking.k8s.io",
				": this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/UDPRoute/TLSRoute",
			},
		},
		{
			desc: "sectionName supported -targetRef",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
			desc: "sectionName - targetRefs",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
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

		// ExtProc
		{
			desc: "ExtProc with BackendRef",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ExtProc with BackendRef to ServiceImport",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Group: new(gwapiv1.Group("multicluster.x-k8s.io")),
											Kind:  new(gwapiv1.Kind("ServiceImport")),
											Name:  "grpc-proc-service-import",
											Port:  new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ExtProc with invalid BackendRef Group",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Group: new(gwapiv1.Group("unsupported")),
											Name:  "grpc-proc-service",
											Port:  new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0]: Invalid value:",
				": BackendRefs only supports Core, multicluster.x-k8s.io, and gateway.envoyproxy.io groups",
			},
		},
		{
			desc: "ExtProc with invalid BackendRef Kind",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Kind: new(gwapiv1.Kind("unsupported")),
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0]: Invalid value:",
				": BackendRefs only supports Service, ServiceImport, and Backend kind",
			},
		},
		{
			desc: "ExtProc with invalid fields",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("not-a-body-mode")),
								},
								Response: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("not-a-body-mode")),
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0].processingMode.response.body: Unsupported value: \"not-a-body-mode\": supported values: \"Streamed\", \"Buffered\", \"BufferedPartial\"",
				"spec.extProc[0].processingMode.request.body: Unsupported value: \"not-a-body-mode\": supported values: \"Streamed\", \"Buffered\", \"BufferedPartial\"",
			},
		},
		{
			desc: "valid ExtProc with request attributes and failOpen true",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Attributes: []string{"request.headers"},
								},
							},
							FailOpen: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid ExtProc with response attributes and failOpen true",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Response: &egv1a1.ProcessingModeOptions{
									Attributes: []string{"response.headers"},
								},
							},
							FailOpen: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid ExtProc with failOpen true",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							FailOpen: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid ExtProc without FullDuplexStreamed body and failOpen true",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("Buffered")),
								},
								Response: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("Buffered")),
								},
							},
							FailOpen: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid ExtProc with FullDuplexStreamed body and failOpen false",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
								Response: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
							},
							FailOpen: new(false),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid ExtProc with FullDuplexStreamed body and failOpen nil",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
								Response: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid ExtProc with FullDuplexStreamed request body and failOpen",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
								Response: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("Buffered")),
								},
							},
							FailOpen: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0]: Invalid value:",
				": If FullDuplexStreamed body processing mode is used, FailOpen must be false.",
			},
		},
		{
			desc: "invalid ExtProc with FullDuplexStreamed response body and failOpen",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("Buffered")),
								},
								Response: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
							},
							FailOpen: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0]: Invalid value:",
				": If FullDuplexStreamed body processing mode is used, FailOpen must be false.",
			},
		},
		{
			desc: "Valid Lua filter (inline)",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Lua: []egv1a1.Lua{
						{
							Type:   egv1a1.LuaValueTypeInline,
							Inline: new("function envoy_on_response(response_handle) -- Do something -- end"),
						},
					},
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
				}
			},
			wantErrors: nil,
		},
		{
			desc: "Valid Lua filter (source configmap)",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Lua: []egv1a1.Lua{
						{
							Type: egv1a1.LuaValueTypeValueRef,
							ValueRef: &gwapiv1.LocalObjectReference{
								Kind:  gwapiv1.Kind("ConfigMap"),
								Name:  gwapiv1.ObjectName("eg"),
								Group: gwapiv1.Group("v1"),
							},
						},
					},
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
				}
			},
			wantErrors: nil,
		},
		{
			desc: "Invalid Lua filter (type inline but source configmap)",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Lua: []egv1a1.Lua{
						{
							Type: egv1a1.LuaValueTypeInline,
							ValueRef: &gwapiv1.LocalObjectReference{
								Kind:  gwapiv1.Kind("ConfigMap"),
								Name:  gwapiv1.ObjectName("eg"),
								Group: gwapiv1.Group("v1"),
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.lua[0]: Invalid value:",
				": Exactly one of inline or valueRef must be set with correct type.",
			},
		},
		{
			desc: "Invalid Lua filter (type configmap but source inline)",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Lua: []egv1a1.Lua{
						{
							Type:   egv1a1.LuaValueTypeValueRef,
							Inline: new("function envoy_on_response(response_handle) -- Do something -- end"),
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.lua[0]: Invalid value:",
				": Exactly one of inline or valueRef must be set with correct type.",
			},
		},
		{
			desc: "Invalid Lua filter (source object kind not configmap)",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Lua: []egv1a1.Lua{
						{
							Type: egv1a1.LuaValueTypeValueRef,
							ValueRef: &gwapiv1.LocalObjectReference{
								Kind:  gwapiv1.Kind("NotConfigMap"),
								Name:  gwapiv1.ObjectName("eg"),
								Group: gwapiv1.Group("v1"),
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.lua[0].valueRef: Invalid value:",
				": Only a reference to an object of kind ConfigMap belonging to default v1 API group is supported.",
			},
		},
		{
			desc: "Invalid Lua filter (source object group not default)",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Lua: []egv1a1.Lua{
						{
							Type: egv1a1.LuaValueTypeValueRef,
							ValueRef: &gwapiv1.LocalObjectReference{
								Kind:  gwapiv1.Kind("ConfigMap"),
								Name:  gwapiv1.ObjectName("eg"),
								Group: gwapiv1.Group(gwapiv1.GroupName),
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.lua[0].valueRef: Invalid value:",
				": Only a reference to an object of kind ConfigMap belonging to default v1 API group is supported.",
			},
		},
		{
			desc: "Invalid Lua filter (source both inline and configmap)",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Lua: []egv1a1.Lua{
						{
							Type:   egv1a1.LuaValueTypeInline,
							Inline: new("function envoy_on_response(response_handle) -- Do something -- end"),
							ValueRef: &gwapiv1.LocalObjectReference{
								Kind:  gwapiv1.Kind("ConfigMap"),
								Name:  gwapiv1.ObjectName("eg"),
								Group: gwapiv1.Group("v1"),
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.lua[0]: Invalid value:",
				": Exactly one of inline or valueRef must be set with correct type.",
			},
		},
		// Wasm name-only registry lookup
		{
			desc: "valid Wasm name-only registry reference",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Name: new("security-filter"),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Wasm with neither code nor name",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{},
					},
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
				}
			},
			wantErrors: []string{"either code must be set, or name must be set and match the wasmModules name pattern"},
		},
		{
			desc: "Wasm name-only with invalid name",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Name: new("MyFilter"),
						},
					},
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
				}
			},
			wantErrors: []string{"either code must be set, or name must be set and match the wasmModules name pattern"},
		},
		{
			desc: "valid Wasm HTTP code with name that does not match wasmModules pattern",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Name: new("MyFilter"),
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid Wasm HTTP code without name",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		// Wasm failurePolicy
		{
			desc: "valid Wasm failurePolicy FailReload with empty reload (no backoff)",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
							FailurePolicy: new(egv1a1.WasmFailurePolicyFailReload),
							Reload:        &egv1a1.WasmReloadConfig{},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid Wasm failurePolicy FailReload with reload backoff",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
							FailurePolicy: new(egv1a1.WasmFailurePolicyFailReload),
							Reload: &egv1a1.WasmReloadConfig{
								Backoff: &egv1a1.WasmBackoff{
									BaseInterval: new(gwapiv1.Duration("1s")),
									MaxInterval:  new(gwapiv1.Duration("30s")),
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid Wasm failurePolicy FailOpen",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
							FailurePolicy: new(egv1a1.WasmFailurePolicyFailOpen),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "Wasm failOpen=true together with failurePolicy is rejected",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
							FailOpen:      new(true),
							FailurePolicy: new(egv1a1.WasmFailurePolicyFailReload),
						},
					},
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
				}
			},
			wantErrors: []string{"failOpen cannot be set to true when failurePolicy is set; use failurePolicy only."},
		},
		{
			desc: "Wasm reload without failurePolicy is rejected",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
							Reload: &egv1a1.WasmReloadConfig{
								Backoff: &egv1a1.WasmBackoff{
									BaseInterval: new(gwapiv1.Duration("1s")),
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{"reload can only be set when failurePolicy is FailReload."},
		},
		{
			desc: "Wasm reload with failurePolicy FailClosed is rejected",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					Wasm: []egv1a1.Wasm{
						{
							Code: &egv1a1.WasmCodeSource{
								Type: egv1a1.HTTPWasmCodeSourceType,
								HTTP: &egv1a1.HTTPWasmCodeSource{
									URL: "https://example.com/filter.wasm",
								},
							},
							FailurePolicy: new(egv1a1.WasmFailurePolicyFailClosed),
							Reload: &egv1a1.WasmReloadConfig{
								Backoff: &egv1a1.WasmBackoff{
									BaseInterval: new(gwapiv1.Duration("1s")),
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{"reload can only be set when failurePolicy is FailReload."},
		},
		// DynamicModules
		{
			desc: "valid DynamicModule with all fields",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					DynamicModule: []egv1a1.DynamicModule{
						{
							Name:           "my-module",
							FilterName:     new("my-filter"),
							TerminalFilter: new(false),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid DynamicModule with minimal fields",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					DynamicModule: []egv1a1.DynamicModule{
						{
							Name: "my-module",
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "DynamicModule with empty name",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					DynamicModule: []egv1a1.DynamicModule{
						{
							Name: "",
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.dynamicModule[0].name: Invalid value:",
				"should be at least 1 chars long",
			},
		},
		{
			desc: "multiple valid DynamicModules",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					DynamicModule: []egv1a1.DynamicModule{
						{
							Name:       "module-a",
							FilterName: new("filter-a"),
						},
						{
							Name:           "module-b",
							TerminalFilter: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "DynamicModule with terminalFilter true",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					DynamicModule: []egv1a1.DynamicModule{
						{
							Name:           "terminal-module",
							TerminalFilter: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "target selectors without targetRefs or targetRef",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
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
			desc: "ExtProc with valid attributes",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Attributes: []string{
										"request.path",
										"request.url_path",
										"request.host",
										"request.scheme",
										"request.method",
										"request.headers",
										"request.referer",
										"request.useragent",
										"request.time",
										"request.id",
										"request.protocol",
										"request.query",
										"request.duration",
										"request.size",
										"request.total_size",
										"response.code",
										"response.code_details",
										"response.flags",
										"response.grpc_status",
										"response.headers",
										"response.trailers",
										"response.size",
										"response.total_size",
										"response.backend_latency",
										"source.address",
										"source.port",
										"destination.address",
										"destination.port",
									},
								},
								Response: &egv1a1.ProcessingModeOptions{
									Attributes: []string{
										"connection.id",
										"connection.mtls",
										"connection.requested_server_name",
										"connection.tls_version",
										"connection.subject_local_certificate",
										"connection.subject_peer_certificate",
										"connection.dns_san_local_certificate",
										"connection.dns_san_peer_certificate",
										"connection.uri_san_local_certificate",
										"connection.uri_san_peer_certificate",
										"connection.sha256_peer_certificate_digest",
										"connection.transport_failure_reason",
										"connection.termination_details",
										"upstream.address",
										"upstream.port",
										"upstream.tls_version",
										"upstream.subject_local_certificate",
										"upstream.subject_peer_certificate",
										"upstream.dns_san_local_certificate",
										"upstream.dns_san_peer_certificate",
										"upstream.uri_san_local_certificate",
										"upstream.uri_san_peer_certificate",
										"upstream.sha256_peer_certificate_digest",
										"upstream.local_address",
										"upstream.transport_failure_reason",
										"upstream.request_attempt_count",
									},
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ExtProc with invalid attributes",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Attributes: []string{
										"xds.node",
										"metadata",
										"filter_state",
										"upstream_filter_state",
									},
								},
								Response: &egv1a1.ProcessingModeOptions{
									Attributes: []string{
										"xds.node",
										"xds.cluster",
										"plugin_name",
									},
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0].processingMode.request.attributes[0]: Invalid value: \"xds.node\": spec.extProc[0].processingMode.request.attributes[0] in body should match '^(connection\\.|source\\.|destination\\.|request\\.|response\\.|upstream\\.|xds\\.route_)[a-z_1-9]*$'",
				"spec.extProc[0].processingMode.request.attributes[1]: Invalid value: \"metadata\": spec.extProc[0].processingMode.request.attributes[1] in body should match '^(connection\\.|source\\.|destination\\.|request\\.|response\\.|upstream\\.|xds\\.route_)[a-z_1-9]*$'",
				"spec.extProc[0].processingMode.request.attributes[2]: Invalid value: \"filter_state\": spec.extProc[0].processingMode.request.attributes[2] in body should match '^(connection\\.|source\\.|destination\\.|request\\.|response\\.|upstream\\.|xds\\.route_)[a-z_1-9]*$'",
				"spec.extProc[0].processingMode.request.attributes[3]: Invalid value: \"upstream_filter_state\": spec.extProc[0].processingMode.request.attributes[3] in body should match '^(connection\\.|source\\.|destination\\.|request\\.|response\\.|upstream\\.|xds\\.route_)[a-z_1-9]*$'",
				"spec.extProc[0].processingMode.response.attributes[0]: Invalid value: \"xds.node\": spec.extProc[0].processingMode.response.attributes[0] in body should match '^(connection\\.|source\\.|destination\\.|request\\.|response\\.|upstream\\.|xds\\.route_)[a-z_1-9]*$'",
				"spec.extProc[0].processingMode.response.attributes[1]: Invalid value: \"xds.cluster\": spec.extProc[0].processingMode.response.attributes[1] in body should match '^(connection\\.|source\\.|destination\\.|request\\.|response\\.|upstream\\.|xds\\.route_)[a-z_1-9]*$'",
				"spec.extProc[0].processingMode.response.attributes[2]: Invalid value: \"plugin_name\": spec.extProc[0].processingMode.response.attributes[2] in body should match '^(connection\\.|source\\.|destination\\.|request\\.|response\\.|upstream\\.|xds\\.route_)[a-z_1-9]*$'",
			},
		},
		{
			desc: "ExtProc with invalid writableNamespaces",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Metadata: &egv1a1.ExtProcMetadata{
								WritableNamespaces: []string{
									"envoy.filters.http.rbac",
									"com.foocorp.custom",
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0].metadata.writableNamespaces: Invalid value:",
				": writableNamespaces cannot contain well-known Envoy HTTP filter namespaces",
			},
		},
		{
			desc: "ExtProc with valid writableNamespaces",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							Metadata: &egv1a1.ExtProcMetadata{
								WritableNamespaces: []string{
									"envoy.foocrop.rbac",
								},
							},
						},
					},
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
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid ExtProc with FullDuplexStreamed response/request body and invalid body processing mode",
			mutate: func(sp *egv1a1.EnvoyExtensionPolicy) {
				sp.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
							ProcessingMode: &egv1a1.ExtProcProcessingMode{
								Request: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
								Response: &egv1a1.ProcessingModeOptions{
									Body: new(egv1a1.ExtProcBodyProcessingMode("FullDuplexStreamed")),
								},
							},
							ShadowMode: new(true),
						},
					},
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
				}
			},
			wantErrors: []string{
				"spec.extProc[0]: Invalid value:",
				": If shadowMode is enabled, body processing mode must be Streamed or unset.",
			},
		},
		{
			desc: "ExtProc with http1 backendSettings is rejected",
			mutate: func(eep *egv1a1.EnvoyExtensionPolicy) {
				eep.Spec = egv1a1.EnvoyExtensionPolicySpec{
					ExtProc: []egv1a1.ExtProc{
						{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-proc-service",
											Port: new(gwapiv1.PortNumber(80)),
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
				}
			},
			wantErrors: []string{"http1 is not supported for ExtProc backends, which always use gRPC."},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			eep := baseeep.DeepCopy()
			eep.Name = fmt.Sprintf("eep-%v", time.Now().UnixNano())

			if tc.mutate != nil {
				tc.mutate(eep)
			}
			err := c.Create(ctx, eep)

			if tc.mutateStatus != nil {
				tc.mutateStatus(eep)
				err = c.Status().Update(ctx, eep)
			}

			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating EnvoyExtensionPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating EnvoyExtensionPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}
