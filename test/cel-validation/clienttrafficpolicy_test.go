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

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

func TestClientTrafficPolicyTarget(t *testing.T) {
	ctx := context.Background()
	baseCTP := egv1a1.ClientTrafficPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ctp",
			Namespace: metav1.NamespaceDefault,
		},
		Spec: egv1a1.ClientTrafficPolicySpec{},
	}

	cases := []struct {
		desc         string
		mutate       func(ctp *egv1a1.ClientTrafficPolicy)
		mutateStatus func(ctp *egv1a1.ClientTrafficPolicy)
		wantErrors   []string
	}{
		{
			desc: "valid targetRef",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
			desc: "no targetRef",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{}
			},
			wantErrors: []string{
				"spec: Invalid value:",
				": either targetRef or targetRefs must be used",
			},
		},
		{
			desc: "targetRef unsupported kind",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
				": this policy can only have a targetRefs[*].kind of Gateway or ListenerSet",
			},
		},
		{
			desc: "valid targetRef with ListenerSet kind",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							{
								LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
									Group: gwapiv1.Group("gateway.networking.k8s.io"),
									Kind:  gwapiv1.Kind("ListenerSet"),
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
			desc: "targetRef unsupported group",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
			desc: "targetRefs unsupported group and kind",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
				"spec: Invalid value",
				": this policy can only have a targetRefs[*].group of gateway.networking.k8s.io",
				": this policy can only have a targetRefs[*].kind of Gateway or ListenerSet",
			},
		},
		{
			desc: "targetRef unsupported group and kind",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
				": this policy can only have a targetRefs[*].kind of Gateway or ListenerSet",
			},
		},
		{
			desc: "tls minimal version greater than tls maximal version",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						TLSSettings: egv1a1.TLSSettings{
							MinVersion: new(egv1a1.TLSv12),
							MaxVersion: new(egv1a1.TLSv11),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.tls: Invalid value:",
				": minVersion must be smaller or equal to maxVersion",
			},
		},
		{
			desc: "tls maximal version lesser than default tls minimal version",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						TLSSettings: egv1a1.TLSSettings{
							MaxVersion: new(egv1a1.TLSv11),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.tls: Invalid value:",
				": minVersion must be smaller or equal to maxVersion",
			},
		},
		{
			desc: "clientValidation mode VerifyIfGiven with subjectAltNames",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						ClientValidation: &egv1a1.ClientValidationContext{
							Mode: new(egv1a1.ClientValidationVerifyIfGiven),
							SubjectAltNames: &egv1a1.SubjectAltNames{
								DNSNames: []egv1a1.StringMatch{{Value: "client.example.com"}},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.tls.clientValidation: Invalid value:",
				"cannot be used with mode VerifyIfGiven",
			},
		},
		{
			desc: "clientValidation mode VerifyIfGiven with certificateHashes",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						ClientValidation: &egv1a1.ClientValidationContext{
							Mode:              new(egv1a1.ClientValidationVerifyIfGiven),
							CertificateHashes: []string{"df6ff72fe9116521268f6f2dd4966f51df479883fe7037b39f75916ac3049d1a"},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.tls.clientValidation: Invalid value:",
				"cannot be used with mode VerifyIfGiven",
			},
		},
		{
			desc: "clientValidation optional true with spkiHashes",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						ClientValidation: &egv1a1.ClientValidationContext{
							Optional:   true,
							SPKIHashes: []string{"NvqYIYSbgK2vCJpQhObf77vv+bQWtc5ek5RIOwPiC9A="},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.tls.clientValidation: Invalid value:",
				"cannot be used with mode VerifyIfGiven",
			},
		},
		{
			desc: "clientValidation mode RequireAndVerify with subjectAltNames",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						ClientValidation: &egv1a1.ClientValidationContext{
							Mode: new(egv1a1.ClientValidationRequireAndVerify),
							SubjectAltNames: &egv1a1.SubjectAltNames{
								DNSNames: []egv1a1.StringMatch{{Value: "client.example.com"}},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "clientValidation mode VerifyIfGiven without matchers",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						ClientValidation: &egv1a1.ClientValidationContext{
							Mode:              new(egv1a1.ClientValidationVerifyIfGiven),
							CACertificateRefs: []gwapiv1.SecretObjectReference{{Name: "client-ca"}},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "clientIPDetection xForwardedFor and customHeader set",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{
						XForwardedFor: &egv1a1.XForwardedForSettings{
							NumTrustedHops: new(uint32(1)),
						},
						CustomHeader: &egv1a1.CustomHeaderExtensionSettings{
							Name: "x-client-ip-address",
						},
					},
				}
			},
			wantErrors: []string{
				"spec.clientIPDetection: Invalid value:",
				": exactly one of xForwardedFor, customHeader, or directSourceIP must be set",
			},
		},
		{
			desc: "clientIPDetection empty object rejected",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{},
				}
			},
			wantErrors: []string{
				"spec.clientIPDetection: Invalid value:",
				": exactly one of xForwardedFor, customHeader, or directSourceIP must be set",
			},
		},
		{
			desc: "clientIPDetection directSourceIP accepted",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{
						DirectSourceIP: &egv1a1.DirectSourceIPSettings{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "clientIPDetection xForwardedFor and directSourceIP set",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{
						XForwardedFor: &egv1a1.XForwardedForSettings{
							NumTrustedHops: new(uint32(1)),
						},
						DirectSourceIP: &egv1a1.DirectSourceIPSettings{},
					},
				}
			},
			wantErrors: []string{
				"spec.clientIPDetection: Invalid value:",
				": exactly one of xForwardedFor, customHeader, or directSourceIP must be set",
			},
		},
		{
			desc: "clientIPDetection numTrustedHops and trustedCIDRs",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{
						XForwardedFor: &egv1a1.XForwardedForSettings{
							NumTrustedHops: new(uint32(1)),
							TrustedCIDRs: []egv1a1.CIDR{
								"192.168.1.0/24",
								"10.0.0.0/16",
								"172.16.0.0/12",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.clientIPDetection.xForwardedFor: Invalid value:",
				": only one of numTrustedHops or trustedCIDRs must be set",
			},
		},
		{
			desc: "clientIPDetection invalid trustedCIDRs",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{
						XForwardedFor: &egv1a1.XForwardedForSettings{
							TrustedCIDRs: []egv1a1.CIDR{
								"192.0124.1.0/24",
								"10.0.0.0/1645",
								"17212.16.0.0/123",
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.clientIPDetection.xForwardedFor.trustedCIDRs[0]: Invalid value: \"192.0124.1.0/24\": spec.clientIPDetection.xForwardedFor.trustedCIDRs[0] in body should match '((25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\\.(25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\\.(25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\\.(25[0-5]|2[0-4][0-9]|[01]?[0-9][0-9]?)\\/([0-9]+))|((([0-9a-fA-F]{1,4}:){7,7}[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,7}:|([0-9a-fA-F]{1,4}:){1,6}:[0-9a-fA-F]{1,4}|([0-9a-fA-F]{1,4}:){1,5}(:[0-9a-fA-F]{1,4}){1,2}|([0-9a-fA-F]{1,4}:){1,4}(:[0-9a-fA-F]{1,4}){1,3}|([0-9a-fA-F]{1,4}:){1,3}(:[0-9a-fA-F]{1,4}){1,4}|([0-9a-fA-F]{1,4}:){1,2}(:[0-9a-fA-F]{1,4}){1,5}|[0-9a-fA-F]{1,4}:((:[0-9a-fA-F]{1,4}){1,6})|:((:[0-9a-fA-F]{1,4}){1,7}|:)|fe80:(:[0-9a-fA-F]{0,4}){0,4}%[0-9a-zA-Z]{1,}|::(ffff(:0{1,4}){0,1}:){0,1}((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])|([0-9a-fA-F]{1,4}:){1,4}:((25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9])\\.){3,3}(25[0-5]|(2[0-4]|1{0,1}[0-9]){0,1}[0-9]))\\/([0-9]+))'",
			},
		},
		{
			desc: "clientIPDetection valid trustedCIDRs",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{
						XForwardedFor: &egv1a1.XForwardedForSettings{
							TrustedCIDRs: []egv1a1.CIDR{
								"192.168.1.0/24",
								"10.0.0.0/16",
								"172.16.0.0/12",
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid HTTP/3 advertised port",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					HTTP3: &egv1a1.HTTP3Settings{
						AdvertisedPort: new(gwapiv1.PortNumber(8443)),
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid HTTP/3 advertised port",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					HTTP3: &egv1a1.HTTP3Settings{
						AdvertisedPort: new(gwapiv1.PortNumber(65536)),
					},
				}
			},
			wantErrors: []string{
				"spec.http3.advertisedPort: Invalid value:",
				"advertisedPort must be between 1 and 65535",
			},
		},
		{
			desc: "http3 enabled and ALPN protocols not set with other TLS parameters set",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					HTTP3: &egv1a1.HTTP3Settings{},
					TLS: &egv1a1.ClientTLSSettings{
						TLSSettings: egv1a1.TLSSettings{
							Ciphers: []string{"[ECDHE-ECDSA-AES128-GCM-SHA256|ECDHE-ECDSA-CHACHA20-POLY1305]"},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "setting ciphers with minimum TLS version set to 1.3",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					TLS: &egv1a1.ClientTLSSettings{
						TLSSettings: egv1a1.TLSSettings{
							MinVersion: new(egv1a1.TLSv13),
							Ciphers:    []string{"[ECDHE-ECDSA-AES128-GCM-SHA256|ECDHE-ECDSA-CHACHA20-POLY1305]"},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.tls: Invalid value:",
				": setting ciphers has no effect if the minimum possible TLS version is 1.3",
			},
		},
		{
			desc: "valid timeout",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				d := gwapiv1.Duration("300s")
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Timeout: &egv1a1.ClientTimeout{
						HTTP: &egv1a1.HTTPClientTimeout{
							RequestReceivedTimeout: &d,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid UDP idle timeout",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				d := gwapiv1.Duration("30s")
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					Timeout: &egv1a1.ClientTimeout{
						UDP: &egv1a1.UDPClientTimeout{
							IdleTimeout: &d,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid UDP idle timeout",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				d := gwapiv1.Duration("0s")
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetRef: &gwapiv1.LocalPolicyTargetReferenceWithSectionName{
							LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
								Group: gwapiv1.Group("gateway.networking.k8s.io"),
								Kind:  gwapiv1.Kind("Gateway"),
								Name:  gwapiv1.ObjectName("eg"),
							},
						},
					},
					Timeout: &egv1a1.ClientTimeout{
						UDP: &egv1a1.UDPClientTimeout{
							IdleTimeout: &d,
						},
					},
				}
			},
			wantErrors: []string{
				"idleTimeout must be greater than 0",
			},
		},
		{
			desc: "invalid bufferLimit format",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Connection: &egv1a1.ClientConnection{
						BufferLimit: new(resource.MustParse("15m")),
					},
				}
			},
			wantErrors: []string{
				"spec.connection.bufferLimit: Invalid value: \"15m\": spec.connection.bufferLimit in body should match '^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$', <nil>: Invalid value: \"\"",
			},
		},
		{
			desc: "valid Connection Limit Empty",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Connection: &egv1a1.ClientConnection{
						ConnectionLimit: &egv1a1.ConnectionLimit{},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid Connection Limit < 1",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Connection: &egv1a1.ClientConnection{
						ConnectionLimit: &egv1a1.ConnectionLimit{
							Value: new(int64(-1)),
						},
					},
				}
			},
			wantErrors: []string{
				"spec.connection.connectionLimit.value: Invalid value: -1: spec.connection.connectionLimit.value in body should be greater than or equal to 1",
			},
		},
		{
			desc: "valid Connection Limit with only optional fields",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Connection: &egv1a1.ClientConnection{
						ConnectionLimit: &egv1a1.ConnectionLimit{
							MaxConnectionDuration:    new(gwapiv1.Duration("300s")),
							MaxRequestsPerConnection: new(uint32(100)),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid Connection Limit with maxConnectionDurationJitter",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Connection: &egv1a1.ClientConnection{
						ConnectionLimit: &egv1a1.ConnectionLimit{
							MaxConnectionDuration:       new(gwapiv1.Duration("300s")),
							MaxConnectionDurationJitter: new(uint32(20)),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid Connection Limit maxConnectionDurationJitter without maxConnectionDuration",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Connection: &egv1a1.ClientConnection{
						ConnectionLimit: &egv1a1.ConnectionLimit{
							MaxConnectionDurationJitter: new(uint32(20)),
						},
					},
				}
			},
			wantErrors: []string{
				"maxConnectionDurationJitter can only be configured when maxConnectionDuration is set",
			},
		},
		{
			desc: "invalid Connection Limit closeDelay without value",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Connection: &egv1a1.ClientConnection{
						ConnectionLimit: &egv1a1.ConnectionLimit{
							CloseDelay: new(gwapiv1.Duration("5s")),
						},
					},
				}
			},
			wantErrors: []string{
				"closeDelay can only be configured when value is set",
			},
		},
		{
			desc: "invalid InitialStreamWindowSize format",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					HTTP2: &egv1a1.HTTP2Settings{
						InitialStreamWindowSize: new(resource.MustParse("15m")),
					},
				}
			},
			wantErrors: []string{
				"spec.http2.initialStreamWindowSize: Invalid value: \"15m\": spec.http2.initialStreamWindowSize in body should match '^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$'",
			},
		},
		{
			desc: "invalid InitialConnectionWindowSize format",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					HTTP2: &egv1a1.HTTP2Settings{
						InitialConnectionWindowSize: new(resource.MustParse("15m")),
					},
				}
			},
			wantErrors: []string{
				"spec.http2.initialConnectionWindowSize: Invalid value: \"15m\": spec.http2.initialConnectionWindowSize in body should match '^[1-9]+[0-9]*([EPTGMK]i|[EPTGMk])?$'",
			},
		},
		{
			desc: "valid disableXForwardedForAppend xff setting",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ClientIPDetection: &egv1a1.ClientIPDetectionSettings{
						XForwardedFor: &egv1a1.XForwardedForSettings{
							NumTrustedHops:             new(uint32(1)),
							DisableXForwardedForAppend: new(true),
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "invalid xffc setting",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Headers: &egv1a1.HeaderSettings{
						XForwardedClientCert: &egv1a1.XForwardedClientCert{
							Mode: new(egv1a1.XFCCForwardModeSanitize),
							CertDetailsToAdd: []egv1a1.XFCCCertData{
								egv1a1.XFCCCertDataChain,
							},
						},
					},
				}
			},
			wantErrors: []string{
				" spec.headers.xForwardedClientCert: Invalid value:",
				": certDetailsToAdd can only be set when mode is AppendForward or SanitizeSet",
			},
		},
		{
			desc: "valid timeout using targetrefs",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				d := gwapiv1.Duration("300s")
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Timeout: &egv1a1.ClientTimeout{
						HTTP: &egv1a1.HTTPClientTimeout{
							RequestReceivedTimeout: &d,
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "target selectors without targetRefs or targetRef",
			mutate: func(sp *egv1a1.ClientTrafficPolicy) {
				sp.Spec = egv1a1.ClientTrafficPolicySpec{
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
			desc: "target selector with only kind",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
					PolicyTargetReferences: egv1a1.PolicyTargetReferences{
						TargetSelectors: []egv1a1.TargetSelector{
							{
								Kind: "Gateway",
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "proxyProtocol forwardProtoConfig with both port lists",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Name = "ctp-forward-proto"
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ProxyProtocol: &egv1a1.ProxyProtocolSettings{
						ForwardProto: &egv1a1.ForwardProtoConfig{
							HTTPSDestinationPorts: []int32{443, 8443},
							HTTPDestinationPorts:  []int32{80, 8080},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "proxyProtocol forwardProtoConfig with only https ports",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Name = "ctp-forward-proto-https"
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ProxyProtocol: &egv1a1.ProxyProtocolSettings{
						ForwardProto: &egv1a1.ForwardProtoConfig{
							HTTPSDestinationPorts: []int32{443},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "proxyProtocol forwardProtoConfig with no ports",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Name = "ctp-forward-proto-empty"
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ProxyProtocol: &egv1a1.ProxyProtocolSettings{
						ForwardProto: &egv1a1.ForwardProtoConfig{},
					},
				}
			},
			wantErrors: []string{
				"ClientTrafficPolicy.gateway.envoyproxy.io \"ctp-forward-proto-empty\" is invalid:",
				"spec.proxyProtocol.forwardProtoConfig: Invalid value:",
				": at least one of httpsDestinationPorts or httpDestinationPorts must be set",
			},
		},
		{
			desc: "proxyProtocol forwardProtoConfig with overlapping port lists",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Name = "ctp-forward-proto-overlap"
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					ProxyProtocol: &egv1a1.ProxyProtocolSettings{
						ForwardProto: &egv1a1.ForwardProtoConfig{
							HTTPSDestinationPorts: []int32{443, 8443},
							HTTPDestinationPorts:  []int32{8443, 80},
						},
					},
				}
			},
			wantErrors: []string{
				"ClientTrafficPolicy.gateway.envoyproxy.io \"ctp-forward-proto-overlap\" is invalid:",
				"spec.proxyProtocol.forwardProtoConfig: Invalid value:",
				": httpsDestinationPorts and httpDestinationPorts must be disjoint",
			},
		},
		{
			desc: "valid header mutations",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Headers: &egv1a1.HeaderSettings{
						EarlyRequestHeaders: &egv1a1.HTTPHeaderFilter{
							Mutations: []egv1a1.HTTPHeaderMutation{
								{Write: &egv1a1.HTTPHeaderWrite{Header: gwapiv1.HTTPHeader{Name: "x-foo", Value: "bar"}, Action: egv1a1.HeaderWriteSet}},
								{Remove: new("x-baz")},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "header mutation with no action set",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Headers: &egv1a1.HeaderSettings{
						EarlyRequestHeaders: &egv1a1.HTTPHeaderFilter{
							Mutations: []egv1a1.HTTPHeaderMutation{{}},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.headers.earlyRequestHeaders.mutations[0]",
			},
		},
		{
			desc: "header mutation with more than one action set",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Headers: &egv1a1.HeaderSettings{
						EarlyRequestHeaders: &egv1a1.HTTPHeaderFilter{
							Mutations: []egv1a1.HTTPHeaderMutation{
								{
									Write:  &egv1a1.HTTPHeaderWrite{Header: gwapiv1.HTTPHeader{Name: "x-foo", Value: "bar"}},
									Remove: new("x-baz"),
								},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.headers.earlyRequestHeaders.mutations[0]",
			},
		},
		{
			desc: "header mutation with invalid write action",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					Headers: &egv1a1.HeaderSettings{
						EarlyRequestHeaders: &egv1a1.HTTPHeaderFilter{
							Mutations: []egv1a1.HTTPHeaderMutation{
								{Write: &egv1a1.HTTPHeaderWrite{Header: gwapiv1.HTTPHeader{Name: "x-foo", Value: "bar"}, Action: egv1a1.HeaderWriteAction("Bogus")}},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.headers.earlyRequestHeaders.mutations[0].write.action",
			},
		},
		{
			desc: "valid ipTagging minimal",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "valid ipTagging full",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				reqType := egv1a1.IPTaggingRequestTypeExternal
				headerName := "x-custom-ip-tags"
				headerAction := egv1a1.IPTaggingHeaderActionAppend
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						RequestType: &reqType,
						Header: &egv1a1.IPTaggingHeader{
							Name:   &headerName,
							Action: &headerAction,
						},
						IPTags: []egv1a1.IPTag{
							{
								Name:  "internal",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8", "192.168.1.0/24"},
							},
							{
								Name:  "ipv6-partner",
								CIDRs: []egv1a1.CIDR{"2001:db8::/32"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ipTagging empty ipTags",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						IPTags: []egv1a1.IPTag{},
					},
				}
			},
			wantErrors: []string{
				"spec.ipTagging.ipTags",
			},
		},
		{
			desc: "ipTagging duplicate tag names",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"192.168.0.0/16"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"Duplicate value",
			},
		},
		{
			desc: "ipTagging empty cidrs",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.ipTagging.ipTags[0].cidrs",
			},
		},
		{
			desc: "ipTagging tag name with control characters",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist\r\n",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.ipTagging.ipTags[0].name",
			},
		},
		{
			desc: "ipTagging invalid cidr",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"not-a-cidr"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.ipTagging.ipTags[0].cidrs[0]",
			},
		},
		{
			desc: "ipTagging invalid header name",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				badHeader := "bad header!"
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						Header: &egv1a1.IPTaggingHeader{
							Name: &badHeader,
						},
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.ipTagging.header.name",
			},
		},
		{
			desc: "ipTagging valid header name with underscore",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				headerName := "x_ip_tags"
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						Header: &egv1a1.IPTaggingHeader{
							Name: &headerName,
						},
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{},
		},
		{
			desc: "ipTagging host header name rejected",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				hostHeader := "Host"
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						Header: &egv1a1.IPTaggingHeader{
							Name: &hostHeader,
						},
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"header cannot be the Host header",
			},
		},
		{
			desc: "ipTagging invalid requestType",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				badReqType := egv1a1.IPTaggingRequestType("Invalid")
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						RequestType: &badReqType,
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.ipTagging.requestType",
			},
		},
		{
			desc: "ipTagging invalid header action",
			mutate: func(ctp *egv1a1.ClientTrafficPolicy) {
				badAction := egv1a1.IPTaggingHeaderAction("Invalid")
				ctp.Spec = egv1a1.ClientTrafficPolicySpec{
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
					IPTagging: &egv1a1.IPTagging{
						Header: &egv1a1.IPTaggingHeader{
							Action: &badAction,
						},
						IPTags: []egv1a1.IPTag{
							{
								Name:  "allowlist",
								CIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				}
			},
			wantErrors: []string{
				"spec.ipTagging.header.action",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			ctp := baseCTP.DeepCopy()
			ctp.Name = fmt.Sprintf("ctp-%v", time.Now().UnixNano())

			if tc.mutate != nil {
				tc.mutate(ctp)
			}
			err := c.Create(ctx, ctp)

			if tc.mutateStatus != nil {
				tc.mutateStatus(ctp)
				err = c.Status().Update(ctx, ctp)
			}

			if (len(tc.wantErrors) != 0) != (err != nil) {
				t.Fatalf("Unexpected response while creating ClientTrafficPolicy; got err=\n%v\n;want error=%v", err, tc.wantErrors)
			}

			var missingErrorStrings []string
			for _, wantError := range tc.wantErrors {
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantError)) {
					missingErrorStrings = append(missingErrorStrings, wantError)
				}
			}
			if len(missingErrorStrings) != 0 {
				t.Errorf("Unexpected response while creating ClientTrafficPolicy; got err=\n%v\n;missing strings within error=%q", err, missingErrorStrings)
			}
		})
	}
}
