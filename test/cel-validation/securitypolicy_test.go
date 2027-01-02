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
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestSecurityPolicyTarget(t *testing.T) {
	ctx := context.Background()
	baseSP := egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sp",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.SecurityPolicySpec{},
	}

	sectionName := gwapiv1a2.SectionName("foo")

	cases := []struct {
		desc         string
		mutate       func(sp *egv1a1.SecurityPolicy)
		mutateStatus func(sp *egv1a1.SecurityPolicy)
		wantErrors   []string
	}{
		{
			desc: "valid targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "valid ListenerSet targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "valid ListenerSet targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "valid UDPRoute targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("UDPRoute"),
									Name:  gwapiv1.ObjectName("udp-backend"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid UDPRoute targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("UDPRoute"),
									Name:  gwapiv1.ObjectName("udp-backend"),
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
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "valid TLSRoute targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("TLSRoute"),
								Name:  gwapiv1.ObjectName("tls-backend"),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid TLSRoute targetRef with authorization",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("TLSRoute"),
								Name:  gwapiv1.ObjectName("tls-backend"),
							},
						},
					},
					Authorization: &egv1a1.Authorization{
						DefaultAction: new(egv1a1.AuthorizationActionDeny),
						Rules: []egv1a1.AuthorizationRule{
							{
								Action: egv1a1.AuthorizationActionAllow,
								Principal: &egv1a1.Principal{
									ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid mergeType with xRoute targetSelector",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "valid mergeType with UDPRoute targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("UDPRoute"),
									Name:  gwapiv1.ObjectName("udp-backend"),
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
			desc: "mergeType rejected on ListenerSet targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			wantErrors: []string{"mergeType can only be used with xRoute targets"},
		},
		{
			desc: "mergeType rejected on ListenerSet targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			wantErrors: []string{"mergeType can only be used with xRoute targets"},
		},
		{
			desc: "mergeType rejected on ListenerSet targetSelector",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": either targetRef or targetRefs must be used",
			},
		},
		{
			desc: "targetRef unsupported kind",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
				": this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/TLSRoute/UDPRoute",
			},
		},
		{
			desc: "targetRef unsupported group",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
				": this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/TLSRoute/UDPRoute",
			},
		},
		{
			desc: "targetRef unsupported group and kind - targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
				": this policy can only have a targetRefs[*].kind of Gateway/ListenerSet/HTTPRoute/GRPCRoute/TCPRoute/TLSRoute/UDPRoute",
			},
		},

		{
			desc: "sectionName supported for kind Gateway - targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "sectionName supported for kind Gateway - targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "sectionName supported for kind xRoute - targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("backend"),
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
			desc: "sectionName supported for kind xRoute - targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("HTTPRoute"),
									Name:  gwapiv1.ObjectName("backend"),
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
			desc: "sectionName rejected for TLSRoute - targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("TLSRoute"),
								Name:  gwapiv1.ObjectName("backend"),
							},
							SectionName: &sectionName,
						},
					},
				}
			},
			wantErrors: []string{"sectionName is not supported for TCPRoute/TLSRoute targets"},
		},
		{
			desc: "sectionName rejected for TLSRoute - targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("TLSRoute"),
									Name:  gwapiv1.ObjectName("backend"),
								},
								SectionName: &sectionName,
							},
						},
					},
				}
			},
			wantErrors: []string{"sectionName is not supported for TCPRoute/TLSRoute targets"},
		},
		{
			desc: "sectionName rejected for TCPRoute - targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("TCPRoute"),
								Name:  gwapiv1.ObjectName("backend"),
							},
							SectionName: &sectionName,
						},
					},
				}
			},
			wantErrors: []string{"sectionName is not supported for TCPRoute/TLSRoute targets"},
		},
		{
			desc: "sectionName rejected for TCPRoute - targetRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("TCPRoute"),
									Name:  gwapiv1.ObjectName("backend"),
								},
								SectionName: &sectionName,
							},
						},
					},
				}
			},
			wantErrors: []string{"sectionName is not supported for TCPRoute/TLSRoute targets"},
		},

		// cors
		{
			desc: "cors alloworigin valid without port",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"https://foo.bar.com", // valid
						},
					},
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
			desc: "cors alloworigin valid with port",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"https://foo.bar.com:8080", // valid
						},
					},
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
			desc: "cors alloworigin valid with wildcard",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"https://*.foo.bar", // valid
						},
					},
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
			desc: "cors alloworigin valid with wildcard and port",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"http://*.foo.com:8080", // valid
						},
					},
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
			desc: "cors alloworigin valid with scheme and wildcard",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"http://*", // valid
						},
					},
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
			desc: "cors alloworigin valid with wildcard only",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"*", // valid
						},
					},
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
			desc: "cors alloworigin valid with simple hostname without tld",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"http://localhost", // valid
						},
					},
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
			desc: "cors alloworigin with wildcard in the middle",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"https://foo.*.com", // invalid, wildcard must be at the beginning
						},
					},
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
			wantErrors: []string{
				"spec.cors.allowOrigins[0]: Invalid value: \"https://foo.*.com\": spec.cors.allowOrigins[0] in body should match '^(\\*|[A-Za-z][A-Za-z0-9+.-]*:\\/\\/(\\*|(\\*\\.)?(([\\w-]+\\.?)+)?[\\w-]+)(:\\d{1,5})?)$'",
			},
		},
		{
			desc: "cors alloworigin invalid without scheme",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"foo.bar.com", // invalid, no scheme
						},
					},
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
			wantErrors: []string{
				"spec.cors.allowOrigins[0]: Invalid value: \"foo.bar.com\": spec.cors.allowOrigins[0] in body should match '^(\\*|[A-Za-z][A-Za-z0-9+.-]*:\\/\\/(\\*|(\\*\\.)?(([\\w-]+\\.?)+)?[\\w-]+)(:\\d{1,5})?)$'",
			},
		},
		{
			desc: "cors alloworigin valid with browser extension scheme",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"moz-extension://example.com", // valid, scheme may contain hyphens per RFC 3986
						},
					},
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
			desc: "cors alloworigin valid with custom scheme, wildcard and port",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"foo://*.example.com:8080", // valid
						},
					},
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
			desc: "cors alloworigin invalid with scheme not starting with a letter",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{
							"1http://foo.bar.com", // invalid, RFC 3986 scheme must start with a letter
						},
					},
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
			wantErrors: []string{
				"spec.cors.allowOrigins[0]: Invalid value: \"1http://foo.bar.com\": spec.cors.allowOrigins[0] in body should match '^(\\*|[A-Za-z][A-Za-z0-9+.-]*:\\/\\/(\\*|(\\*\\.)?(([\\w-]+\\.?)+)?[\\w-]+)(:\\d{1,5})?)$'",
			},
		},

		// csrf
		{
			desc: "csrf additionalOrigins valid",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CSRF: &egv1a1.CSRF{
						AdditionalOrigins: []egv1a1.Origin{
							"https://www.example.com",
							"http://www.example.com:8080",
							"https://*.trusted.com",
							"*",
						},
					},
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
			desc: "csrf additionalOrigins invalid without scheme",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CSRF: &egv1a1.CSRF{
						// invalid, an origin is scheme://host even though the CSRF filter
						// only ever matches on the host and port.
						AdditionalOrigins: []egv1a1.Origin{"www.example.com"},
					},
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
			wantErrors: []string{
				"spec.csrf.additionalOrigins[0]: Invalid value: \"www.example.com\": spec.csrf.additionalOrigins[0] in body should match '^(\\*|[A-Za-z][A-Za-z0-9+.-]*:\\/\\/(\\*|(\\*\\.)?(([\\w-]+\\.?)+)?[\\w-]+)(:\\d{1,5})?)$'",
			},
		},
		{
			desc: "csrf additionalOrigins invalid with path",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					CSRF: &egv1a1.CSRF{
						// invalid, the Origin header never carries a path.
						AdditionalOrigins: []egv1a1.Origin{"https://www.example.com/app"},
					},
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
			wantErrors: []string{
				"spec.csrf.additionalOrigins[0]: Invalid value: \"https://www.example.com/app\": spec.csrf.additionalOrigins[0] in body should match '^(\\*|[A-Za-z][A-Za-z0-9+.-]*:\\/\\/(\\*|(\\*\\.)?(([\\w-]+\\.?)+)?[\\w-]+)(:\\d{1,5})?)$'",
			},
		},

		// ExtAuth
		{
			desc: "GRPC external auth service",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
			desc: "GRPC external auth service with headersToBackend",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							HeadersToBackend: []string{"x-current-user"},
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
			desc: "GRPC external auth service with pseudo-header in headersToBackend",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							HeadersToBackend: []string{":path"},
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
			desc: "GRPC external auth service with empty headersToBackend name",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							HeadersToBackend: []string{"x-current-user", ""},
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
				"spec.extAuth.grpc.headersToBackend[1]: Invalid value: \"\": spec.extAuth.grpc.headersToBackend[1] in body should be at least 1 chars long",
			},
		},
		{
			desc: "GRPC external auth service with invalid headersToBackend name",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							HeadersToBackend: []string{"x-current-user: alice"},
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
				"spec.extAuth.grpc.headersToBackend[0]: Invalid value: \"x-current-user: alice\": spec.extAuth.grpc.headersToBackend[0] in body should match",
			},
		},
		{
			desc: "GRPC external auth service with backendRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Kind: new(gwapiv1.Kind("Service")),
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
			desc: "GRPC external auth service with backendRefs to ServiceImport",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Group: new(gwapiv1.Group("multicluster.x-k8s.io")),
											Name:  "grpc-auth-service",
											Kind:  new(gwapiv1.Kind("ServiceImport")),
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
			desc: "empty GRPC external auth service",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{},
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
			wantErrors: []string{" backendRef or backendRefs needs to be set"},
		},
		{
			desc: "HTTP external auth service",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
			desc: "GRPC external auth service with packAsBytes",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							MaxRequestBytes: new(uint32(32768)),
							PackAsBytes:     new(true),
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
			desc: "GRPC external auth service with packAsBytes and no maxRequestBytes",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							PackAsBytes: new(true),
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
			desc: "GRPC external auth service with empty bodyToExtAuth",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{},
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
			desc: "HTTP external auth service with empty bodyToExtAuth",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{},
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
			desc: "GRPC external auth service with zero maxRequestBytes",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							MaxRequestBytes: new(uint32(0)),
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
				"spec.extAuth.bodyToExtAuth.maxRequestBytes: Invalid value: 0: spec.extAuth.bodyToExtAuth.maxRequestBytes in body should be greater than or equal to 1",
			},
		},
		{
			desc: "HTTP external auth service with packAsBytes enabled",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							MaxRequestBytes: new(uint32(32768)),
							PackAsBytes:     new(true),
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
				"packAsBytes can only be enabled when grpc is specified",
			},
		},
		{
			desc: "HTTP external auth service with packAsBytes disabled",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							MaxRequestBytes: new(uint32(32768)),
							PackAsBytes:     new(false),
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
			desc: "HTTP external auth service with bodyToExtAuth and no packAsBytes",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							MaxRequestBytes: new(uint32(32768)),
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
			desc: "GRPC external auth service with bodyToExtAuth and no packAsBytes",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							MaxRequestBytes: new(uint32(32768)),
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
			desc: "GRPC external auth service with packAsBytes disabled",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						BodyToExtAuth: &egv1a1.BodyToExtAuth{
							MaxRequestBytes: new(uint32(32768)),
							PackAsBytes:     new(false),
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
			desc: "HTTP external auth service with both path and pathOverride",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
							Path:         new("/auth"),
							PathOverride: new("/check"),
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
				" only one of path or pathOverride can be specified",
			},
		},
		{
			desc: "HTTP external auth service with backendRefs",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Kind: new(gwapiv1.Kind("Service")),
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
			desc: "HTTP external auth service with backendRefs to ServiceImport",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Group: new(gwapiv1.Group("multicluster.x-k8s.io")),
											Name:  "grpc-auth-service",
											Kind:  new(gwapiv1.Kind("ServiceImport")),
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
			desc: "empty HTTP external auth service",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{},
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
			wantErrors: []string{" backendRef or backendRefs needs to be set"},
		},
		{
			desc: "no extAuth",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{},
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
				"spec.extAuth: Invalid value:",
				": one of grpc or http must be specified",
			},
		},
		{
			desc: "with both extAuth services",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(80)),
										},
									},
								},
							},
						},
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
				"spec.extAuth: Invalid value:",
				": only one of grpc or http can be specified",
			},
		},
		{
			desc: "http extAuth service invalid Group",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Group: new(gwapiv1.Group("unsupported")),
											Name:  "http-auth-service",
											Port:  new(gwapiv1.PortNumber(15001)),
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
				" BackendRefs only supports Core, multicluster.x-k8s.io, and gateway.envoyproxy.io groups.",
			},
		},
		{
			desc: "http extAuth service backendRefs invalid Kind",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Kind: new(gwapiv1.Kind("unsupported")),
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
			wantErrors: []string{"BackendRefs only supports Service, ServiceImport, and Backend kind."},
		},
		{
			desc: "grpc extAuth service invalid Group",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Group: new(gwapiv1.Group("unsupported")),
											Name:  "http-auth-service",
											Port:  new(gwapiv1.PortNumber(15001)),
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
				"BackendRefs only supports Core, multicluster.x-k8s.io, and gateway.envoyproxy.io groups.",
			},
		},
		{
			desc: "grpc extAuth service backendRefs invalid Kind",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Kind: new(gwapiv1.Kind("unsupported")),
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
				"spec.extAuth.grpc: Invalid value:",
				": BackendRefs only supports Service, ServiceImport, and Backend kind.",
			},
		},
		{
			desc: "GRPC external auth service with timeout",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
										},
									},
								},
							},
						},
						Timeout: new(gwapiv1.Duration("50s")),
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
			desc: "HTTP external auth service with timeout",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "http-auth-service",
											Port: new(gwapiv1.PortNumber(8080)),
										},
									},
								},
							},
							Path: new("/auth"),
						},
						Timeout: new(gwapiv1.Duration("2s")),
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
			desc: "GRPC external auth service with http1 backendSettings is rejected",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name: "grpc-auth-service",
											Port: new(gwapiv1.PortNumber(15001)),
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
			wantErrors: []string{"http1 is not supported for gRPC ExtAuth backends, which always use gRPC."},
		},

		// JWT
		{
			desc: "valid jwt",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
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
			desc: "http3 rejected in jwt backendSettings",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									BackendCluster: egv1a1.BackendCluster{
										BackendSettings: &egv1a1.BackendSettings{
											ClusterSettings: egv1a1.ClusterSettings{
												HTTP3: &egv1a1.BackendHTTP3Settings{},
											},
										},
									},
									URI: "https://example.com/jwt/jwks.json",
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
			wantErrors: []string{"http3 is only supported for route backends"},
		},
		{
			desc: "jwt with claim to headers",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ClaimToHeaders: []egv1a1.ClaimToHeader{
									{
										Claim:  "name",
										Header: "x-claim-name",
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
			desc: "jwt with claim path to headers",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ClaimToHeaders: []egv1a1.ClaimToHeader{
									{
										ClaimPath: []string{"https://example.com/claims/tenant_name"},
										Header:    "x-tenant-name",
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
			desc: "jwt with both claim and claimPath set",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ClaimToHeaders: []egv1a1.ClaimToHeader{
									{
										Claim:     "name",
										ClaimPath: []string{"https://example.com/claims/tenant_name"},
										Header:    "x-tenant-name",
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
			wantErrors: []string{"exactly one of claim or claimpath must be specified"},
		},
		{
			desc: "jwt with neither claim nor claimPath set",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ClaimToHeaders: []egv1a1.ClaimToHeader{
									{
										Header: "x-tenant-name",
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
			wantErrors: []string{"exactly one of claim or claimpath must be specified"},
		},
		{
			desc: "jwt with empty claimPath segment",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ClaimToHeaders: []egv1a1.ClaimToHeader{
									{
										ClaimPath: []string{""},
										Header:    "x-tenant-name",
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
			wantErrors: []string{"should be at least 1 chars long"},
		},
		{
			desc: "jwt with recomputeRoute",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								RecomputeRoute: new(true),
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
				"Invalid value:",
				": no such key: claimToHeaders evaluating rule: claimToHeaders must be specified if recomputeRoute is enabled",
			},
		},
		{
			desc: "jwt with claim to headers and recomputeRoute",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ClaimToHeaders: []egv1a1.ClaimToHeader{
									{
										Claim:  "name",
										Header: "x-claim-name",
									},
								},
								RecomputeRoute: new(true),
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
			desc: "jwt with both remote and local JWKS",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								LocalJWKS: &egv1a1.LocalJWKS{
									Inline: new(`{
  "keys": [
    {
      "kid": "1234567890",
      "kty": "RSA",
      "alg": "RS256",
      "n": "n",
      "e": "e"
    }
  ]
}
									`),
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
				"remoteJWKS and localJWKS cannot both be specified.",
			},
		},
		{
			desc: "jwt sanitize with header and param extraction",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ExtractFrom: &egv1a1.JWTExtractor{
									Headers: []egv1a1.JWTHeaderExtractor{
										{Name: "Authorization", ValuePrefix: new("Bearer ")},
									},
									Params: []string{"access_token"},
								},
								Sanitize: new(true),
							},
						},
					},
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: "gateway.networking.k8s.io",
								Kind:  "Gateway",
								Name:  "eg",
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "jwt sanitize with cookie extraction",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ExtractFrom: &egv1a1.JWTExtractor{
									Cookies: []string{"session_access_token"},
								},
								Sanitize: new(true),
							},
						},
					},
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: "gateway.networking.k8s.io",
								Kind:  "Gateway",
								Name:  "eg",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"sanitize cannot be enabled when the JWT is extracted from cookies.",
			},
		},
		{
			desc: "jwt sanitize disabled with cookie extraction",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
								},
								ExtractFrom: &egv1a1.JWTExtractor{
									Cookies: []string{"session_access_token"},
								},
								Sanitize: new(false),
							},
						},
					},
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: "gateway.networking.k8s.io",
								Kind:  "Gateway",
								Name:  "eg",
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "jwt without remote or local JWKS",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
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
				"either remoteJWKS or localJWKS must be specified.",
			},
		},
		{
			desc: "jwt with both optional and failOpen",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Optional: new(true),
						FailOpen: new(true),
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								RemoteJWKS: &egv1a1.RemoteJWKS{
									URI: "https://example.com/jwt/jwks.json",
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
				"optional and failOpen cannot both be set; failOpen already tolerates a missing JWT",
			},
		},
		{
			desc: "valueRef type of localJWKS without valueRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{
							{
								Name: "example",
								LocalJWKS: &egv1a1.LocalJWKS{
									Type: new(egv1a1.LocalJWKSTypeValueRef),
									Inline: new(`{
  "keys": [
    {
      "kid": "1234567890",
      "kty": "RSA",
      "alg": "RS256",
      "n": "n",
      "e": "e"
    }
  ]
}
									`),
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
				"Exactly one of inline or valueRef must be set with correct type.",
			},
		},
		{
			desc: "target selectors without targetRefs or targetRef",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
			desc: "ext-auth-grpc-backend",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					ExtAuth: &egv1a1.ExtAuth{
						GRPC: &egv1a1.GRPCExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name:  "grpc-auth-backend",
											Kind:  new(gwapiv1.Kind("Backend")),
											Port:  new(gwapiv1.PortNumber(8080)),
											Group: new(gwapiv1.Group("gateway.envoyproxy.io")),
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
			desc: "ext-auth-http-backend",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					ExtAuth: &egv1a1.ExtAuth{
						HTTP: &egv1a1.HTTPExtAuthService{
							BackendCluster: egv1a1.BackendCluster{
								BackendRefs: []egv1a1.BackendRef{
									{
										BackendObjectReference: gwapiv1.BackendObjectReference{
											Name:  "http-auth-backend",
											Kind:  new(gwapiv1.Kind("Backend")),
											Port:  new(gwapiv1.PortNumber(80)),
											Group: new(gwapiv1.Group("gateway.envoyproxy.io")),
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
			desc: "authorization-missing-principal-and-cel",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					Authorization: &egv1a1.Authorization{
						Rules: []egv1a1.AuthorizationRule{
							{
								Action: egv1a1.AuthorizationActionAllow,
							},
						},
					},
				}
			},
			wantErrors: []string{"at least one of principal or cel must be specified"},
		},
		{
			desc: "authorization-empty-principal",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					Authorization: &egv1a1.Authorization{
						Rules: []egv1a1.AuthorizationRule{
							{
								Action:    egv1a1.AuthorizationActionAllow,
								Principal: &egv1a1.Principal{},
							},
						},
					},
				}
			},
			wantErrors: []string{"at least one of clientCIDRs, jwt, headers, or clientIPGeoLocations must be specified"},
		},
		{
			desc: "authorization-cel-only",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					Authorization: &egv1a1.Authorization{
						Rules: []egv1a1.AuthorizationRule{
							{
								Action: egv1a1.AuthorizationActionAllow,
								CEL:    new(egv1a1.CELExpression("request.path.startsWith('/admin')")),
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "authorization-client-ip-geo-locations",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					Authorization: &egv1a1.Authorization{
						Rules: []egv1a1.AuthorizationRule{
							{
								Action: egv1a1.AuthorizationActionAllow,
								Principal: &egv1a1.Principal{
									ClientIPGeoLocations: []egv1a1.ClientIPGeoLocation{
										{Country: new("US")},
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
			desc: "authorization-jwt-claims-without-jwt-authn",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					Authorization: &egv1a1.Authorization{
						Rules: []egv1a1.AuthorizationRule{
							{
								Action: egv1a1.AuthorizationActionAllow,
								Principal: &egv1a1.Principal{
									JWT: &egv1a1.JWTPrincipal{
										Claims: []egv1a1.JWTClaim{
											{
												Name:   "iss",
												Values: []string{"https://example.com"},
											},
										},
									},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"if authorization.rules.principal.jwt is used, jwt must be defined"},
		},
		{
			desc: "authorization-jwt-claims-without-jwt-authn-but-merging",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					// The jwt providers are inherited from the parent policy this one
					// merges into, so they are not required here.
					MergeType: new(egv1a1.StrategicMerge),
					Authorization: &egv1a1.Authorization{
						Rules: []egv1a1.AuthorizationRule{
							{
								Action: egv1a1.AuthorizationActionAllow,
								Principal: &egv1a1.Principal{
									JWT: &egv1a1.JWTPrincipal{
										Provider: "example",
										Claims: []egv1a1.JWTClaim{
											{
												Name:   "iss",
												Values: []string{"https://example.com"},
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
			desc: "authorization-jwt-empty-principal",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					Authorization: &egv1a1.Authorization{
						Rules: []egv1a1.AuthorizationRule{
							{
								Action: egv1a1.AuthorizationActionAllow,
								Principal: &egv1a1.Principal{
									JWT: &egv1a1.JWTPrincipal{},
								},
							},
						},
					},
				}
			},
			wantErrors: []string{"at least one of claims or scopes must be specified"},
		},
		{
			desc: "oidc-retry",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							BackendCluster: egv1a1.BackendCluster{
								BackendSettings: &egv1a1.BackendSettings{
									Retry: &egv1a1.Retry{
										NumRetries: new(int32(3)),
										PerRetry: &egv1a1.PerRetryPolicy{
											BackOff: &egv1a1.BackOffPolicy{
												BaseInterval: new(gwapiv1.Duration("1s")),
												MaxInterval:  new(gwapiv1.Duration("10s")),
											},
										},
										RetryOn: &egv1a1.RetryOn{
											Triggers: []egv1a1.TriggerEnum{
												egv1a1.Error5XX, egv1a1.GatewayError, egv1a1.Reset,
											},
										},
									},
								},
							},
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID: new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-retry-unsupported-parameters",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							BackendCluster: egv1a1.BackendCluster{
								BackendSettings: &egv1a1.BackendSettings{
									Retry: &egv1a1.Retry{
										NumRetries: new(int32(3)),
										PerRetry: &egv1a1.PerRetryPolicy{
											Timeout: new(gwapiv1.Duration("10s")),
										},
										RetryOn: &egv1a1.RetryOn{
											HTTPStatusCodes: []egv1a1.HTTPStatus{500},
										},
									},
								},
							},
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID: new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
					},
				}
			},
			wantErrors: []string{"Retry timeout is not supported", "HTTPStatusCodes is not supported"},
		},
		{
			desc: "oidc-issuer-http-scheme",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = securityPolicySpecWithOIDCIssuer("http://keycloak.gateway-conformance-infra/realms/master")
			},
			wantErrors: []string{"should match '^https://"},
		},
		{
			desc: "oidc-issuer-with-query",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = securityPolicySpecWithOIDCIssuer("https://keycloak.gateway-conformance-infra/realms/master?foo=bar")
			},
			wantErrors: []string{"should match '^https://"},
		},
		{
			desc: "oidc-issuer-with-fragment",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = securityPolicySpecWithOIDCIssuer("https://keycloak.gateway-conformance-infra/realms/master#foo")
			},
			wantErrors: []string{"should match '^https://"},
		},
		{
			desc: "oidc-issuer-with-userinfo",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = securityPolicySpecWithOIDCIssuer("https://user@keycloak.gateway-conformance-infra/realms/master")
			},
			wantErrors: []string{"should match '^https://"},
		},
		{
			desc: "oidc-without-clientid",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientSecret: gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
					},
				}
			},
			wantErrors: []string{"only one of clientID or clientIDRef must be set"},
		},
		{
			desc: "oidc-two-clientids",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID: new("client-id"),
						ClientIDRef: &gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
						ClientSecret: gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
					},
				}
			},
			wantErrors: []string{"only one of clientID or clientIDRef must be set"},
		},
		{
			desc: "oidc-cookie-domain-single-character-first-label",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID: new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
						CookieDomain: new("m.example.com"),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-cookie-domain-single-character-label",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID: new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
						CookieDomain: new("example.m.com"),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-cookie-domain-invalid-leading-hyphen",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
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
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID: new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{
							Name: "secret",
						},
						CookieDomain: new("-example.m.com"),
					},
				}
			},
			wantErrors: []string{"spec.oidc.cookieDomain", "should match"},
		},
		{
			desc: "oidc-forward-id-token-custom-header",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						ForwardIDToken: &egv1a1.OIDCTokenForwarding{
							Header: "X-ID-Token",
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-forward-id-token-token-chars-header",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						// Underscore is a valid RFC 7230 token character; it must be
						// accepted by both the CRD and the translation-time validation.
						ForwardIDToken: &egv1a1.OIDCTokenForwarding{
							Header: "X_Id_Token",
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-forward-id-token-authorization",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						ForwardIDToken: &egv1a1.OIDCTokenForwarding{
							Header: "Authorization",
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-forward-id-token-pseudo-header",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						ForwardIDToken: &egv1a1.OIDCTokenForwarding{
							Header: ":path",
						},
					},
				}
			},
			wantErrors: []string{"should match"},
		},
		{
			desc: "oidc-forward-id-token-control-char-header",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						ForwardIDToken: &egv1a1.OIDCTokenForwarding{
							Header: "X-Id\nToken",
						},
					},
				}
			},
			wantErrors: []string{"should match"},
		},
		{
			desc: "oidc-forward-id-token-host-header",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						ForwardIDToken: &egv1a1.OIDCTokenForwarding{
							Header: "host",
						},
					},
				}
			},
			wantErrors: []string{"header cannot be the Host header"},
		},
		{
			desc: "oidc-forward-id-token-and-access-token-on-authorization",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:           new("client-id"),
						ClientSecret:       gwapiv1b1.SecretObjectReference{Name: "secret"},
						ForwardAccessToken: new(true),
						ForwardIDToken: &egv1a1.OIDCTokenForwarding{
							Header: "authorization",
						},
					},
				}
			},
			wantErrors: []string{"forwardAccessToken cannot be true when forwardIDToken.header is Authorization"},
		},
		{
			desc: "oidc-post-logout-redirect-uri",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
							EndSessionEndpoint:    new("https://accounts.google.com/o/oauth2/v2/logout"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{
							URI: new("https://www.example.com/loggedout"),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-post-logout-redirect-uri-command-operator",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						// Envoy command operators are a valid URI value, so the CRD must not
						// constrain this field to a well-formed URI.
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{
							URI: new("%REQ(x-forwarded-proto)%://%REQ(:authority)%/loggedout"),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-post-logout-redirect-disabled",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{
							Disabled: new(true),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-post-logout-redirect-disabled-false",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						// Explicitly false is accepted and means the same as leaving
						// postLogoutRedirect unset.
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{
							Disabled: new(false),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-post-logout-redirect-uri-and-disabled",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{
							URI:      new("https://www.example.com/loggedout"),
							Disabled: new(true),
						},
					},
				}
			},
			wantErrors: []string{"uri cannot be set when disabled is true"},
		},
		{
			desc: "oidc-post-logout-redirect-uri-and-disabled-false",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{
							URI:      new("https://www.example.com/loggedout"),
							Disabled: new(false),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "oidc-post-logout-redirect-empty",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:           new("client-id"),
						ClientSecret:       gwapiv1b1.SecretObjectReference{Name: "secret"},
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{},
					},
				}
			},
			wantErrors: []string{"one of uri or disabled must be set"},
		},
		{
			desc: "oidc-post-logout-redirect-empty-uri",
			mutate: func(sp *egv1a1.SecurityPolicy) {
				sp.Spec = egv1a1.SecurityPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Group:       new(gwapiv1.Group("gateway.networking.k8s.io")),
								Kind:        "HTTPRoute",
								MatchLabels: map[string]string{"eg/namespace": "reference-apps"},
							},
						},
					},
					OIDC: &egv1a1.OIDC{
						Provider: egv1a1.OIDCProvider{
							Issuer:                "https://accounts.google.com",
							AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
							TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
						},
						ClientID:     new("client-id"),
						ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
						PostLogoutRedirect: &egv1a1.OIDCPostLogoutRedirect{
							URI: new(""),
						},
					},
				}
			},
			wantErrors: []string{"should be at least 1 chars long"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			sp := baseSP.DeepCopy()
			sp.Name = fmt.Sprintf("sp-%v", time.Now().UnixNano())

			if tc.mutate != nil {
				tc.mutate(sp)
			}
			err := c.Create(ctx, sp)

			if tc.mutateStatus != nil {
				tc.mutateStatus(sp)
				err = c.Status().Update(ctx, sp)
			}

			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}

func TestSecurityPolicyCORSOriginRegexes(t *testing.T) {
	ctx := context.Background()
	baseSP := egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sp",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.SecurityPolicySpec{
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
			CORS: &egv1a1.CORS{},
		},
	}

	cases := []struct {
		desc               string
		allowOriginRegexes []egv1a1.CORSOriginRegex
		wantErrors         []string
	}{
		{
			desc: "valid regular expression",
			allowOriginRegexes: []egv1a1.CORSOriginRegex{
				`https://preview-[0-9]+\.example\.com`,
			},
		},
		{
			desc: "empty regular expression",
			allowOriginRegexes: []egv1a1.CORSOriginRegex{
				"",
			},
			wantErrors: []string{"spec.cors.allowOriginRegexes[0]", "should be at least 1 chars long"},
		},
		{
			desc: "regular expression too long",
			allowOriginRegexes: []egv1a1.CORSOriginRegex{
				egv1a1.CORSOriginRegex(strings.Repeat("a", 1025)),
			},
			// The exact wording after "Too long" varies across apiserver versions,
			// so only assert on the stable prefix.
			wantErrors: []string{"spec.cors.allowOriginRegexes[0]", "Too long"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			sp := baseSP.DeepCopy()
			sp.Name = fmt.Sprintf("sp-cors-origin-regexes-%v", time.Now().UnixNano())
			sp.Spec.CORS.AllowOriginRegexes = tc.allowOriginRegexes

			err := c.Create(ctx, sp)
			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}

func TestSecurityPolicyAPIKeyAuthExtractFrom(t *testing.T) {
	ctx := context.Background()
	baseSP := egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sp",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.SecurityPolicySpec{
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
			APIKeyAuth: &egv1a1.APIKeyAuth{
				CredentialRefs: []gwapiv1.SecretObjectReference{
					{
						Name: gwapiv1.ObjectName("api-key-secret"),
					},
				},
			},
		},
	}

	cases := []struct {
		desc        string
		extractFrom []*egv1a1.ExtractFrom
		wantErrors  []string
	}{
		{
			desc: "headers source is valid",
			extractFrom: []*egv1a1.ExtractFrom{
				{
					Headers: []string{"x-api-key"},
				},
			},
		},
		{
			desc: "params source is valid",
			extractFrom: []*egv1a1.ExtractFrom{
				{
					Params: []string{"api_key"},
				},
			},
		},
		{
			desc: "cookies source is valid",
			extractFrom: []*egv1a1.ExtractFrom{
				{
					Cookies: []string{"api-key"},
				},
			},
		},
		{
			desc: "no source specified",
			extractFrom: []*egv1a1.ExtractFrom{
				{},
			},
			wantErrors: []string{
				"exactly one of headers, params, or cookies must be specified",
			},
		},
		{
			desc: "multiple sources specified",
			extractFrom: []*egv1a1.ExtractFrom{
				{
					Headers: []string{"x-api-key"},
					Params:  []string{"api_key"},
				},
			},
			wantErrors: []string{
				"exactly one of headers, params, or cookies must be specified",
			},
		},
		{
			desc: "empty header source name",
			extractFrom: []*egv1a1.ExtractFrom{
				{
					Headers: []string{""},
				},
			},
			wantErrors: []string{
				"spec.apiKeyAuth.extractFrom[0].headers[0]",
				"should be at least 1 chars long",
			},
		},
		{
			desc: "empty param source name",
			extractFrom: []*egv1a1.ExtractFrom{
				{
					Params: []string{""},
				},
			},
			wantErrors: []string{
				"spec.apiKeyAuth.extractFrom[0].params[0]",
				"should be at least 1 chars long",
			},
		},
		{
			desc: "empty cookie source name",
			extractFrom: []*egv1a1.ExtractFrom{
				{
					Cookies: []string{""},
				},
			},
			wantErrors: []string{
				"spec.apiKeyAuth.extractFrom[0].cookies[0]",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "empty extractFrom list",
			extractFrom: []*egv1a1.ExtractFrom{},
			wantErrors: []string{
				"spec.apiKeyAuth.extractFrom",
				"should have at least 1 items",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			sp := baseSP.DeepCopy()
			sp.Name = fmt.Sprintf("sp-api-key-auth-%v", time.Now().UnixNano())
			sp.Spec.APIKeyAuth.ExtractFrom = tc.extractFrom

			err := c.Create(ctx, sp)
			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}

func securityPolicySpecWithOIDCIssuer(issuer string) egv1a1.SecurityPolicySpec {
	return egv1a1.SecurityPolicySpec{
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
		OIDC: &egv1a1.OIDC{
			Provider: egv1a1.OIDCProvider{
				Issuer:                issuer,
				AuthorizationEndpoint: new("https://keycloak.gateway-conformance-infra/realms/master/protocol/openid-connect/auth"),
				TokenEndpoint:         new("https://keycloak.gateway-conformance-infra/realms/master/protocol/openid-connect/token"),
			},
			ClientID: new("client-id"),
			ClientSecret: gwapiv1b1.SecretObjectReference{
				Name: "secret",
			},
		},
	}
}

func TestSecurityPolicyOIDCCookieNames(t *testing.T) {
	ctx := context.Background()
	baseSP := egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sp",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.SecurityPolicySpec{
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
			OIDC: &egv1a1.OIDC{
				Provider: egv1a1.OIDCProvider{
					Issuer:                "https://accounts.google.com",
					AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
					TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
				},
				ClientID:     new("client-id"),
				ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
			},
		},
	}

	cases := []struct {
		desc        string
		cookieNames *egv1a1.OIDCCookieNames
		wantErrors  []string
	}{
		{
			desc: "all cookie names are valid",
			cookieNames: &egv1a1.OIDCCookieNames{
				AccessToken:  new("access-token"),
				OAuthExpires: new("oauth-expires"),
				OAuthHMAC:    new("oauth-hmac"),
				IDToken:      new("id-token"),
				RefreshToken: new("refresh-token"),
				OAuthNonce:   new("oauth-nonce"),
				CodeVerifier: new("code-verifier"),
			},
		},
		{
			desc:        "empty accessToken",
			cookieNames: &egv1a1.OIDCCookieNames{AccessToken: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.accessToken",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "empty oauthExpires",
			cookieNames: &egv1a1.OIDCCookieNames{OAuthExpires: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.oauthExpires",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "empty oauthHmac",
			cookieNames: &egv1a1.OIDCCookieNames{OAuthHMAC: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.oauthHmac",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "empty idToken",
			cookieNames: &egv1a1.OIDCCookieNames{IDToken: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.idToken",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "empty refreshToken",
			cookieNames: &egv1a1.OIDCCookieNames{RefreshToken: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.refreshToken",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "empty oauthNonce",
			cookieNames: &egv1a1.OIDCCookieNames{OAuthNonce: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.oauthNonce",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "empty codeVerifier",
			cookieNames: &egv1a1.OIDCCookieNames{CodeVerifier: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.codeVerifier",
				"should be at least 1 chars long",
			},
		},
		{
			desc: "duplicate cookie names",
			cookieNames: &egv1a1.OIDCCookieNames{
				OAuthHMAC:    new("oauth-cookie"),
				OAuthExpires: new("oauth-cookie"),
			},
			wantErrors: []string{
				"spec.oidc.cookieNames",
				"cookie names must be unique",
			},
		},
		{
			desc:        "accessToken longer than 256 chars",
			cookieNames: &egv1a1.OIDCCookieNames{AccessToken: new(strings.Repeat("a", 257))},
			// The exact wording after "Too long" varies across apiserver versions,
			// so only assert on the stable prefix.
			wantErrors: []string{
				"spec.oidc.cookieNames.accessToken",
				"Too long",
			},
		},
		{
			desc:        "suffix only",
			cookieNames: &egv1a1.OIDCCookieNames{Suffix: new("checkout")},
		},
		{
			desc: "suffix with a per-cookie override",
			cookieNames: &egv1a1.OIDCCookieNames{
				Suffix:  new("checkout"),
				IDToken: new("myapp_id_token"),
			},
		},
		{
			desc:        "empty suffix",
			cookieNames: &egv1a1.OIDCCookieNames{Suffix: new("")},
			wantErrors: []string{
				"spec.oidc.cookieNames.suffix",
				"should be at least 1 chars long",
			},
		},
		{
			desc:        "suffix longer than 238 chars",
			cookieNames: &egv1a1.OIDCCookieNames{Suffix: new(strings.Repeat("a", 239))},
			wantErrors: []string{
				"spec.oidc.cookieNames.suffix",
				"Too long",
			},
		},
		{
			desc:        "suffix is not a valid cookie name token",
			cookieNames: &egv1a1.OIDCCookieNames{Suffix: new("check out")},
			wantErrors: []string{
				"spec.oidc.cookieNames.suffix",
				"should match",
			},
		},
		{
			desc: "override collides with a name derived from the suffix",
			cookieNames: &egv1a1.OIDCCookieNames{
				Suffix:      new("checkout"),
				AccessToken: new("IdToken-checkout"),
			},
			wantErrors: []string{
				"spec.oidc.cookieNames",
				"cookie names must be unique",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			sp := baseSP.DeepCopy()
			sp.Name = fmt.Sprintf("sp-oidc-cookie-names-%v", time.Now().UnixNano())
			sp.Spec.OIDC.CookieNames = tc.cookieNames

			err := c.Create(ctx, sp)
			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}

func TestSecurityPolicyOIDCCookiePath(t *testing.T) {
	ctx := context.Background()
	baseSP := egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sp",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.SecurityPolicySpec{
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
			OIDC: &egv1a1.OIDC{
				Provider: egv1a1.OIDCProvider{
					Issuer:                "https://accounts.google.com",
					AuthorizationEndpoint: new("https://accounts.google.com/o/oauth2/v2/auth"),
					TokenEndpoint:         new("https://oauth2.googleapis.com/token"),
				},
				ClientID:     new("client-id"),
				ClientSecret: gwapiv1b1.SecretObjectReference{Name: "secret"},
			},
		},
	}

	cases := []struct {
		desc        string
		cookieNames *egv1a1.OIDCCookieNames
		path        *string
		logoutPath  *string
		wantErrors  []string
	}{
		{
			desc: "root path",
			path: new("/"),
		},
		{
			desc:       "path prefix",
			path:       new("/myapp"),
			logoutPath: new("/myapp/logout"),
		},
		{
			desc:       "path prefix with a trailing slash",
			path:       new("/myapp/"),
			logoutPath: new("/myapp/logout"),
		},
		{
			desc: "empty path",
			path: new(""),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc: "relative path",
			path: new("myapp"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc: "path with a semicolon",
			path: new("/myapp;Domain=example.com"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc: "path with a space",
			path: new("/my app"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc: "path with a query",
			path: new("/myapp?tenant=1"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc: "path with a fragment",
			path: new("/myapp#section"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc:       "path of 1024 characters",
			path:       new("/" + strings.Repeat("a", 1023)),
			logoutPath: new("/" + strings.Repeat("a", 1023)),
		},
		{
			desc:       "path longer than 1024 characters",
			path:       new("/" + strings.Repeat("a", 1024)),
			logoutPath: new("/" + strings.Repeat("a", 1024)),
			// The exact wording after "Too long" varies across apiserver versions,
			// so only assert on the stable prefix.
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"Too long",
			},
		},
		{
			desc: "path with a non-ASCII character",
			path: new("/café"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc: "path with a brace",
			path: new("/{id}"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"should match",
			},
		},
		{
			desc:       "path with a percent-encoded character",
			path:       new("/my%20app"),
			logoutPath: new("/my%20app/logout"),
		},
		{
			desc:       "path with unreserved and sub-delim characters",
			path:       new("/my-app_1.0/~x!$&'()*+=:@"),
			logoutPath: new("/my-app_1.0/~x!$&'()*+=:@/logout"),
		},
		{
			desc:       "path with dots inside a segment",
			path:       new("/myapp/.well-known/..x"),
			logoutPath: new("/myapp/.well-known/..x/logout"),
		},
		{
			desc:       "path with a dot-dot segment",
			path:       new("/myapp/../admin"),
			logoutPath: new("/myapp/../admin/logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain . or .. segments",
			},
		},
		{
			desc:       "path ending with a dot segment",
			path:       new("/myapp/."),
			logoutPath: new("/myapp/./logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain . or .. segments",
			},
		},
		{
			desc:       "path with an encoded dot-dot segment",
			path:       new("/myapp/%2e%2E/admin"),
			logoutPath: new("/myapp/%2e%2E/admin/logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain . or .. segments",
			},
		},
		{
			desc:       "path with a mixed encoded dot segment",
			path:       new("/myapp/.%2e"),
			logoutPath: new("/myapp/.%2e/logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain . or .. segments",
			},
		},
		{
			desc:       "path with an encoded slash",
			path:       new("/myapp%2Fprivate"),
			logoutPath: new("/myapp%2Fprivate/logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain encoded slashes or backslashes",
			},
		},
		{
			desc:       "path with a lowercase encoded slash",
			path:       new("/myapp%2fprivate"),
			logoutPath: new("/myapp%2fprivate/logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain encoded slashes or backslashes",
			},
		},
		{
			desc:       "path with an encoded backslash",
			path:       new("/myapp%5Cprivate"),
			logoutPath: new("/myapp%5Cprivate/logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain encoded slashes or backslashes",
			},
		},
		{
			desc:       "path with a lowercase encoded backslash",
			path:       new("/myapp%5cprivate"),
			logoutPath: new("/myapp%5cprivate/logout"),
			wantErrors: []string{
				"spec.oidc.cookieConfig.path",
				"path must not contain encoded slashes or backslashes",
			},
		},
		{
			desc:        "__Host- session cookie with the root path",
			cookieNames: &egv1a1.OIDCCookieNames{AccessToken: new("__Host-access-token")},
			path:        new("/"),
		},
		{
			desc:        "__Host- session cookie without a path",
			cookieNames: &egv1a1.OIDCCookieNames{IDToken: new("__Host-id-token")},
		},
		{
			desc:        "__Host- nonce cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{OAuthNonce: new("__Host-oauth-nonce")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
		},
		{
			desc:        "__Secure- session cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{AccessToken: new("__Secure-access-token")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
		},
		{
			desc:        "__Host- access token cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{AccessToken: new("__Host-access-token")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
			wantErrors:  []string{"cookieConfig.path must be / when a session cookie name starts with the __Host- prefix"},
		},
		{
			desc:        "__Host- ID token cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{IDToken: new("__Host-id-token")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
			wantErrors:  []string{"cookieConfig.path must be / when a session cookie name starts with the __Host- prefix"},
		},
		{
			desc:        "__Host- refresh token cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{RefreshToken: new("__Host-refresh-token")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
			wantErrors:  []string{"cookieConfig.path must be / when a session cookie name starts with the __Host- prefix"},
		},
		{
			desc:        "__Host- HMAC cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{OAuthHMAC: new("__Host-oauth-hmac")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
			wantErrors:  []string{"cookieConfig.path must be / when a session cookie name starts with the __Host- prefix"},
		},
		{
			desc:        "__Host- expires cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{OAuthExpires: new("__Host-oauth-expires")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
			wantErrors:  []string{"cookieConfig.path must be / when a session cookie name starts with the __Host- prefix"},
		},
		{
			desc:        "lowercase __host- session cookie with a path prefix",
			cookieNames: &egv1a1.OIDCCookieNames{AccessToken: new("__host-access-token")},
			path:        new("/myapp"),
			logoutPath:  new("/myapp/logout"),
			wantErrors:  []string{"cookieConfig.path must be / when a session cookie name starts with the __Host- prefix"},
		},
		{
			desc:       "logoutPath with the root path",
			path:       new("/"),
			logoutPath: new("/other/logout"),
		},
		{
			desc:       "logoutPath equal to the path",
			path:       new("/myapp"),
			logoutPath: new("/myapp"),
		},
		{
			desc: "default logoutPath within the path",
			path: new("/logout"),
		},
		{
			desc:       "default logoutPath outside of the path",
			path:       new("/myapp"),
			wantErrors: []string{"logoutPath, which defaults to /logout, must be within cookieConfig.path"},
		},
		{
			desc:       "logoutPath outside of the path",
			path:       new("/myapp"),
			logoutPath: new("/other/logout"),
			wantErrors: []string{"logoutPath, which defaults to /logout, must be within cookieConfig.path"},
		},
		{
			desc:       "logoutPath sharing a prefix but not a segment with the path",
			path:       new("/myapp"),
			logoutPath: new("/myappx/logout"),
			wantErrors: []string{"logoutPath, which defaults to /logout, must be within cookieConfig.path"},
		},
		{
			desc:       "logoutPath equal to the path without its trailing slash",
			path:       new("/myapp/"),
			logoutPath: new("/myapp"),
			wantErrors: []string{"logoutPath, which defaults to /logout, must be within cookieConfig.path"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			sp := baseSP.DeepCopy()
			sp.Name = fmt.Sprintf("sp-oidc-cookie-path-%v", time.Now().UnixNano())
			sp.Spec.OIDC.CookieNames = tc.cookieNames
			sp.Spec.OIDC.LogoutPath = tc.logoutPath
			if tc.path != nil {
				sp.Spec.OIDC.CookieConfig = &egv1a1.OIDCCookieConfig{Path: tc.path}
			}

			err := c.Create(ctx, sp)
			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}

func TestSecurityPolicyL4Authorization(t *testing.T) {
	ctx := context.Background()

	targetRef := func(kind string) egv1a1.PolicyTargetReferences {
		return egv1a1.PolicyTargetReferences{
			TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
				LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
					Group: gwapiv1.Group("gateway.networking.k8s.io"),
					Kind:  gwapiv1.Kind(kind),
					Name:  gwapiv1.ObjectName("eg"),
				},
			},
		}
	}
	targetRefs := func(kinds ...string) egv1a1.PolicyTargetReferences {
		refs := egv1a1.PolicyTargetReferences{}
		for _, kind := range kinds {
			refs.TargetRefs = append(refs.TargetRefs, gwapiv1.LocalPolicyTargetReferenceWithSectionName{
				LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
					Group: gwapiv1.Group("gateway.networking.k8s.io"),
					Kind:  gwapiv1.Kind(kind),
					Name:  gwapiv1.ObjectName("eg"),
				},
			})
		}
		return refs
	}
	targetSelector := func(kind string) egv1a1.PolicyTargetReferences {
		return egv1a1.PolicyTargetReferences{
			TargetSelectors: []egv1a1.TargetSelector{{
				Kind:        gwapiv1.Kind(kind),
				MatchLabels: map[string]string{"app": "foo"},
			}},
		}
	}
	connAuthz := &egv1a1.ConnectionAuthorization{
		DefaultAction: new(egv1a1.AuthorizationActionDeny),
		Rules: []egv1a1.ConnectionAuthorizationRule{{
			Action:    egv1a1.AuthorizationActionAllow,
			Principal: egv1a1.ConnectionPrincipal{ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"}},
		}},
	}
	udpAuthz := &egv1a1.UDPAuthorization{
		DefaultAction: new(egv1a1.AuthorizationActionDeny),
		Rules: []egv1a1.UDPAuthorizationRule{{
			Action:    egv1a1.AuthorizationActionAllow,
			Principal: egv1a1.UDPPrincipal{ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"}},
		}},
	}

	cases := []struct {
		desc       string
		spec       egv1a1.SecurityPolicySpec
		wantErrors []string
	}{
		{
			desc: "connection and udp authorization on Gateway",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRef("Gateway"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}, UDP: &egv1a1.UDPSecuritySettings{Authorization: udpAuthz}},
		},
		{
			desc: "connection and udp authorization on ListenerSet",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRef("ListenerSet"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}, UDP: &egv1a1.UDPSecuritySettings{Authorization: udpAuthz}},
		},
		{
			desc: "connection authorization on TCPRoute",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRef("TCPRoute"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}},
		},
		{
			desc: "udp authorization on UDPRoute",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRef("UDPRoute"), UDP: &egv1a1.UDPSecuritySettings{Authorization: udpAuthz}},
		},
		{
			desc: "empty connection authorization",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRef("TCPRoute"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: &egv1a1.ConnectionAuthorization{}}},
		},
		{
			desc: "connection and udp authorization on mixed TCPRoute and UDPRoute targetRefs",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRefs("TCPRoute", "UDPRoute"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}, UDP: &egv1a1.UDPSecuritySettings{Authorization: udpAuthz}},
		},
		{
			desc:       "connection authorization on mixed HTTPRoute and TCPRoute targetRefs",
			spec:       egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRefs("HTTPRoute", "TCPRoute"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}},
			wantErrors: []string{"connection cannot be used with HTTPRoute or GRPCRoute targets"},
		},
		{
			desc:       "connection authorization on HTTPRoute",
			spec:       egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRef("HTTPRoute"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}},
			wantErrors: []string{"connection cannot be used with HTTPRoute or GRPCRoute targets"},
		},
		{
			desc:       "connection authorization on GRPCRoute targetSelector",
			spec:       egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetSelector("GRPCRoute"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}},
			wantErrors: []string{"connection cannot be used with HTTPRoute or GRPCRoute targets"},
		},
		{
			desc: "connection authorization on UDPRoute is ignored",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetRef("UDPRoute"), Connection: &egv1a1.ConnectionSecuritySettings{Authorization: connAuthz}},
		},
		{
			desc: "udp authorization on GRPCRoute targetSelector is ignored",
			spec: egv1a1.SecurityPolicySpec{PolicyTargetReferences: targetSelector("GRPCRoute"), UDP: &egv1a1.UDPSecuritySettings{Authorization: udpAuthz}},
		},
		{
			desc: "connection rule without client CIDRs",
			spec: egv1a1.SecurityPolicySpec{
				PolicyTargetReferences: targetRef("TCPRoute"),
				Connection: &egv1a1.ConnectionSecuritySettings{Authorization: &egv1a1.ConnectionAuthorization{Rules: []egv1a1.ConnectionAuthorizationRule{{
					Action: egv1a1.AuthorizationActionAllow,
				}}}},
			},
			wantErrors: []string{"clientCIDRs must be specified"},
		},
		{
			desc: "udp rule without client CIDRs",
			spec: egv1a1.SecurityPolicySpec{
				PolicyTargetReferences: targetRef("UDPRoute"),
				UDP: &egv1a1.UDPSecuritySettings{Authorization: &egv1a1.UDPAuthorization{Rules: []egv1a1.UDPAuthorizationRule{{
					Action: egv1a1.AuthorizationActionAllow,
				}}}},
			},
			wantErrors: []string{"clientCIDRs must be specified"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			sp := &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      fmt.Sprintf("sp-l4-authz-%v", time.Now().UnixNano()),
					Namespace: metav1.NamespaceDefault,
				},
				Spec: tc.spec,
			}

			err := c.Create(ctx, sp)
			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating SecurityPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}
