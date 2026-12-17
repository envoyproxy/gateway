// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	gwapiv1b1 "sigs.k8s.io/gateway-api/apis/v1beta1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/logging"
	"github.com/envoyproxy/gateway/internal/validation"
)

// expectedListenerStatus defines the expected status for a listener in the test
type expectedListenerStatus struct {
	listenerName string
	condition    gwapiv1.ListenerConditionType
	status       metav1.ConditionStatus
	reason       gwapiv1.ListenerConditionReason
	message      string
}

func TestProxySamplingRates(t *testing.T) {
	cases := []struct {
		name            string
		tracing         *egv1a1.ProxyTracing
		expectedRandom  float64
		expectedClient  float64
		expectedOverall float64
	}{
		{
			name:            "default",
			tracing:         &egv1a1.ProxyTracing{},
			expectedRandom:  100.0,
			expectedClient:  100.0,
			expectedOverall: 100.0,
		},
		{
			name: "rate",
			tracing: &egv1a1.ProxyTracing{
				SamplingRate: new(uint32(10)),
			},
			expectedRandom:  10.0,
			expectedClient:  100.0,
			expectedOverall: 100.0,
		},
		{
			name: "client and overall fraction",
			tracing: &egv1a1.ProxyTracing{
				Tracing: egv1a1.Tracing{
					ClientSamplingFraction: &gwapiv1.Fraction{
						Numerator:   1,
						Denominator: new(int32(4)),
					},
					OverallSamplingFraction: &gwapiv1.Fraction{
						Numerator:   3,
						Denominator: new(int32(4)),
					},
				},
			},
			expectedRandom:  100.0,
			expectedClient:  25.0,
			expectedOverall: 75.0,
		},
		{
			name: "fraction numerator only",
			tracing: &egv1a1.ProxyTracing{
				Tracing: egv1a1.Tracing{
					SamplingFraction: &gwapiv1.Fraction{
						Numerator: 100,
					},
				},
			},
			expectedRandom:  100,
			expectedClient:  100,
			expectedOverall: 100,
		},
		{
			name: "fraction",
			tracing: &egv1a1.ProxyTracing{
				Tracing: egv1a1.Tracing{
					SamplingFraction: &gwapiv1.Fraction{
						Numerator:   1,
						Denominator: new(int32(10)),
					},
				},
			},
			expectedRandom:  10,
			expectedClient:  100,
			expectedOverall: 100,
		},
		{
			name: "less than zero",
			tracing: &egv1a1.ProxyTracing{
				Tracing: egv1a1.Tracing{
					SamplingFraction: &gwapiv1.Fraction{
						Numerator:   1,
						Denominator: new(int32(-1)),
					},
				},
			},
			expectedRandom:  0,
			expectedClient:  100,
			expectedOverall: 100,
		},
		{
			name: "greater than 100",
			tracing: &egv1a1.ProxyTracing{
				Tracing: egv1a1.Tracing{
					SamplingFraction: &gwapiv1.Fraction{
						Numerator:   101,
						Denominator: new(int32(1)),
					},
				},
			},
			expectedRandom:  100,
			expectedClient:  100,
			expectedOverall: 100,
		},
		{
			name: "less than 1",
			tracing: &egv1a1.ProxyTracing{
				Tracing: egv1a1.Tracing{
					SamplingFraction: &gwapiv1.Fraction{
						Numerator:   1,
						Denominator: new(int32(1000)),
					},
				},
			},
			expectedRandom:  0.1,
			expectedClient:  100,
			expectedOverall: 100,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			random := proxySamplingRate(tc.tracing.SamplingRate, tc.tracing.SamplingFraction)
			client := proxySamplingRate(nil, tc.tracing.ClientSamplingFraction)
			overall := proxySamplingRate(nil, tc.tracing.OverallSamplingFraction)
			assert.Equal(t, tc.expectedRandom, random)
			assert.Equal(t, tc.expectedClient, client)
			assert.Equal(t, tc.expectedOverall, overall)
		})
	}
}

func TestAreOverlappingHostnames(t *testing.T) {
	tests := []struct {
		name      string
		hostname1 *gwapiv1.Hostname
		hostname2 *gwapiv1.Hostname
		want      bool
	}{
		{
			name:      "exact match",
			hostname1: new(gwapiv1.Hostname("example.com")),
			hostname2: new(gwapiv1.Hostname("example.com")),
			want:      true,
		},
		{
			name:      "two wildcards with same suffix",
			hostname1: new(gwapiv1.Hostname("*.example.com")),
			hostname2: new(gwapiv1.Hostname("*.example.com")),
			want:      true,
		},
		{
			name:      "two wildcards with subdomain does not match",
			hostname1: new(gwapiv1.Hostname("*.example.com")),
			hostname2: new(gwapiv1.Hostname("*.test.example.com")),
			want:      false,
		},
		{
			name:      "nil hostname matches all",
			hostname1: nil,
			hostname2: new(gwapiv1.Hostname("www.example.com")),
			want:      true,
		},
		{
			name:      "nil hostname matches subdomain",
			hostname1: nil,
			hostname2: new(gwapiv1.Hostname("*.example.com")),
			want:      true,
		},
		{
			name:      "two nil hostnames",
			hostname1: nil,
			hostname2: nil,
			want:      true,
		},
		{
			name:      "wildcard matches exactly one level of subdomain",
			hostname1: new(gwapiv1.Hostname("*.example.com")),
			hostname2: new(gwapiv1.Hostname("test.example.com")),
			want:      true,
		},
		{
			name:      "wildcard matches only one level of subdomain",
			hostname1: new(gwapiv1.Hostname("*.example.com")),
			hostname2: new(gwapiv1.Hostname("sub.test.example.com")),
			want:      false,
		},
		{
			name:      "wildcard does not match empty subdomain",
			hostname1: new(gwapiv1.Hostname("*.example.com")),
			hostname2: new(gwapiv1.Hostname("example.com")),
			want:      false,
		},
		{
			name:      "different domains",
			hostname1: new(gwapiv1.Hostname("example.com")),
			hostname2: new(gwapiv1.Hostname("test.com")),
			want:      false,
		},
		{
			name:      "wildcard doesn't match different domain",
			hostname1: new(gwapiv1.Hostname("*.example.com")),
			hostname2: new(gwapiv1.Hostname("test.com")),
			want:      false,
		},
		{
			name:      "different wildcard domains",
			hostname1: new(gwapiv1.Hostname("*.example.com")),
			hostname2: new(gwapiv1.Hostname("*.test.com")),
			want:      false,
		},
		{
			name:      "different sub domains of same domain",
			hostname1: new(gwapiv1.Hostname("api.foo.dev")),
			hostname2: new(gwapiv1.Hostname("testing-api.foo.dev")),
			want:      false,
		},
		{
			name:      "sub domain does not match with parent domain",
			hostname1: new(gwapiv1.Hostname("api.foo.dev")),
			hostname2: new(gwapiv1.Hostname("foo.dev")),
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := areOverlappingHostnames(tt.hostname1, tt.hostname2); got != tt.want {
				t.Errorf("isOverlappingHostname(%q, %q) = %v, want %v", ptr.Deref(tt.hostname1, ""), ptr.Deref(tt.hostname2, ""), got, tt.want)
			}
			// Test should be symmetric
			if got := areOverlappingHostnames(tt.hostname2, tt.hostname1); got != tt.want {
				t.Errorf("isOverlappingHostname(%q, %q) = %v, want %v", ptr.Deref(tt.hostname2, ""), ptr.Deref(tt.hostname1, ""), got, tt.want)
			}
		})
	}
}

func TestCheckOverlappingHostnames(t *testing.T) {
	tests := []struct {
		name     string
		gateway  *GatewayContext
		expected map[int]string // map of listener index to overlapping hostname
	}{
		{
			name: "no overlapping listeners",
			gateway: &GatewayContext{
				listeners: []*ListenerContext{
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-1",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("example.com")),
						},
					},
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-2",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("test.com")),
						},
					},
				},
			},
			expected: map[int]string{},
		},
		{
			name: "overlapping hostnames with same port",
			gateway: &GatewayContext{
				listeners: []*ListenerContext{
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-1",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("*.example.com")),
						},
					},
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-2",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("test.example.com")),
						},
					},
				},
			},
			expected: map[int]string{
				0: "test.example.com",
				1: "*.example.com",
			},
		},
		{
			name: "overlapping hostnames with different ports",
			gateway: &GatewayContext{
				listeners: []*ListenerContext{
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-1",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("*.example.com")),
						},
					},
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-2",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     8443,
							Hostname: new(gwapiv1.Hostname("test.example.com")),
						},
					},
				},
			},
			expected: map[int]string{},
		},
		{
			name: "multiple overlapping listeners",
			gateway: &GatewayContext{
				listeners: []*ListenerContext{
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-1",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("*.example.com")),
						},
					},
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-2",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("test.example.com")),
						},
					},
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-3",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("sub.test.example.com")), // sub domain does not match with parent domain
						},
					},
				},
			},
			expected: map[int]string{
				0: "test.example.com",
				1: "*.example.com",
			},
		},
		{
			name: "nil hostnames",
			gateway: &GatewayContext{
				listeners: []*ListenerContext{
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-1",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: nil,
						},
					},
					{
						Listener: &gwapiv1.Listener{
							Name:     "listener-2",
							Protocol: gwapiv1.HTTPSProtocolType,
							Port:     443,
							Hostname: new(gwapiv1.Hostname("example.com")),
						},
					},
				},
			},
			expected: map[int]string{
				0: "example.com",
				1: "",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Initialize Gateway and listener indices
			tt.gateway.Gateway = &gwapiv1.Gateway{
				Status: gwapiv1.GatewayStatus{
					Listeners: make([]gwapiv1.ListenerStatus, len(tt.gateway.listeners)),
				},
			}
			for i := range tt.gateway.listeners {
				tt.gateway.listeners[i].listenerStatusIdx = i
				tt.gateway.listeners[i].gateway = tt.gateway
				tt.gateway.listeners[i].httpIR = &ir.HTTPListener{}
				tt.gateway.Status.Listeners[i] = gwapiv1.ListenerStatus{
					Name:       tt.gateway.listeners[i].Name,
					Conditions: []metav1.Condition{},
				}
			}

			checkOverlappingHostnames(tt.gateway.listeners)

			// Verify the status conditions
			for idx, expectedHostname := range tt.expected {
				conditions := tt.gateway.Gateway.Status.Listeners[idx].Conditions
				var condition *metav1.Condition
				for i := range conditions {
					if conditions[i].Type == string(gwapiv1.ListenerConditionOverlappingTLSConfig) {
						condition = &conditions[i]
						break
					}
				}

				if expectedHostname != "" {
					if condition == nil {
						t.Errorf("expected condition for listener %d, got nil", idx)
						continue
					}
					if condition.Status != metav1.ConditionTrue {
						t.Errorf("expected condition status to be True for listener %d, got %v", idx, condition.Status)
					}
					if !strings.Contains(condition.Message, expectedHostname) {
						t.Errorf("expected condition message to contain %q for listener %d, got %q", expectedHostname, idx, condition.Message)
					}
				} else if condition == nil || condition.Status == metav1.ConditionFalse {
					// expectedHostname == "" means matching all hostnames
					t.Errorf("expected condition for listener %d, got nil or False", idx)
				}
			}
			for idx, listener := range tt.gateway.listeners {
				require.NotNil(t, listener.httpIR)
				assert.False(t, listener.httpIR.TLSOverlaps, "hostname overlap must not trigger ALPN downgrade for listener %d", idx)
			}

			if len(tt.expected) == 0 {
				if len(tt.gateway.Status.Listeners) != 0 {
					for idx, listener := range tt.gateway.Status.Listeners {
						if len(listener.Conditions) != 0 {
							t.Errorf("expected 0 conditions for listener %d, got %d", idx, len(listener.Conditions))
						}
					}
				}
			}
		})
	}
}

func TestCheckOverlappingCertificates(t *testing.T) {
	tests := []struct {
		name                string
		listeners           []*ListenerContext
		invalidListeners    []string
		expectedStatus      []expectedListenerStatus
		expectedTLSOverlaps []string
	}{
		{
			name: "No overlapping certificates",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-1",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 0,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-2",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 1,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"bar.example.com"},
					},
				},
			},
			expectedStatus: []expectedListenerStatus{},
		},
		{
			name: "Overlapping certificates with same port",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-1",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 0,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-2",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 1,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
			},
			expectedStatus: []expectedListenerStatus{
				{
					listenerName: "listener-1",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerReasonOverlappingCertificates,
					message:      "The certificate SAN foo.example.com overlaps with the certificate SAN foo.example.com in listener listener-2. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
				},
				{
					listenerName: "listener-2",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerReasonOverlappingCertificates,
					message:      "The certificate SAN foo.example.com overlaps with the certificate SAN foo.example.com in listener listener-1. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
				},
			},
			expectedTLSOverlaps: []string{"listener-1", "listener-2"},
		},
		{
			name: "Overlapping certificates with different ports",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-1",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 0,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-2",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     8443,
					},
					listenerStatusIdx: 1,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
			},
			expectedStatus: []expectedListenerStatus{},
		},
		{
			name: "Overlapping certificates with wildcard domain",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-1",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 0,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"*.example.com"},
					},
				},
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-2",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 1,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
			},
			expectedStatus: []expectedListenerStatus{
				{
					listenerName: "listener-1",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerReasonOverlappingCertificates,
					message:      "The certificate SAN *.example.com overlaps with the certificate SAN foo.example.com in listener listener-2. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
				},
				{
					listenerName: "listener-2",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerReasonOverlappingCertificates,
					message:      "The certificate SAN foo.example.com overlaps with the certificate SAN *.example.com in listener listener-1. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
				},
			},
			expectedTLSOverlaps: []string{"listener-1", "listener-2"},
		},
		{
			name: "Overlapping certificates with multiple dns names",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-1",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 0,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com", "bar.example.org"},
					},
				},
				{
					Listener: &gwapiv1.Listener{
						Name:     "listener-2",
						Protocol: gwapiv1.HTTPSProtocolType,
						Port:     443,
					},
					listenerStatusIdx: 1,
					tls: ListenerTLSConfig{
						certDNSNames: []string{"bar.example.com", "*.example.org", "bar.example.com"},
					},
				},
			},
			expectedStatus: []expectedListenerStatus{
				{
					listenerName: "listener-1",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerReasonOverlappingCertificates,
					message:      "The certificate SAN bar.example.org overlaps with the certificate SAN *.example.org in listener listener-2. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
				},
				{
					listenerName: "listener-2",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerReasonOverlappingCertificates,
					message:      "The certificate SAN *.example.org overlaps with the certificate SAN bar.example.org in listener listener-1. ALPN will default to HTTP/1.1 to prevent HTTP/2 connection coalescing, unless explicitly configured via ClientTrafficPolicy",
				},
			},
			expectedTLSOverlaps: []string{"listener-1", "listener-2"},
		},
		{
			name: "SDS certificate leaves distinct-hostname peers on HTTP/2",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{Name: "listener-1", Protocol: gwapiv1.HTTPSProtocolType, Port: 443, Hostname: new(gwapiv1.Hostname("foo.example.com"))},
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
				{
					Listener: &gwapiv1.Listener{Name: "listener-2", Protocol: gwapiv1.HTTPSProtocolType, Port: 443, Hostname: new(gwapiv1.Hostname("sds.example.com"))},
					tls: ListenerTLSConfig{
						secrets: []listenerSecret{{kubernetesSecret: &corev1.Secret{Type: egv1a1.SDSSecretType}}},
					},
				},
				{
					Listener: &gwapiv1.Listener{Name: "listener-3", Protocol: gwapiv1.HTTPSProtocolType, Port: 443, Hostname: new(gwapiv1.Hostname("bar.example.com"))},
					tls: ListenerTLSConfig{
						certDNSNames: []string{"bar.example.com"},
					},
				},
			},
			expectedStatus: []expectedListenerStatus{
				{
					listenerName: "listener-2",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       status.ListenerReasonSDSCertificateOpaque,
					message:      "HTTP/2 is disabled by default because one or more HTTPS listeners on this port use an SDS-backed certificate whose DNS names cannot be inspected. Configure ALPN explicitly with ClientTrafficPolicy to override this default.",
				},
			},
			expectedTLSOverlaps: []string{"listener-2"},
		},
		{
			name: "SDS listener hostname overlaps a peer certificate SAN",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{Name: "listener-1", Protocol: gwapiv1.HTTPSProtocolType, Port: 443, Hostname: new(gwapiv1.Hostname("*.example.com"))},
					tls: ListenerTLSConfig{
						secrets: []listenerSecret{{kubernetesSecret: &corev1.Secret{Type: egv1a1.SDSSecretType}}},
					},
				},
				{
					Listener: &gwapiv1.Listener{Name: "listener-2", Protocol: gwapiv1.HTTPSProtocolType, Port: 443, Hostname: new(gwapiv1.Hostname("foo.example.com"))},
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
			},
			expectedStatus: []expectedListenerStatus{
				{
					listenerName: "listener-1",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       status.ListenerReasonSDSCertificateOpaque,
					message:      "HTTP/2 is disabled by default because one or more HTTPS listeners on this port use an SDS-backed certificate whose DNS names cannot be inspected. Configure ALPN explicitly with ClientTrafficPolicy to override this default.",
				},
				{
					listenerName: "listener-2",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       status.ListenerReasonSDSCertificateOpaque,
					message:      "HTTP/2 is disabled by default because one or more HTTPS listeners on this port use an SDS-backed certificate whose DNS names cannot be inspected. Configure ALPN explicitly with ClientTrafficPolicy to override this default.",
				},
			},
			expectedTLSOverlaps: []string{"listener-1", "listener-2"},
		},
		{
			name: "SDS certificate does not affect listeners on a different port",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{Name: "listener-1", Protocol: gwapiv1.HTTPSProtocolType, Port: 443},
					tls: ListenerTLSConfig{
						secrets: []listenerSecret{{kubernetesSecret: &corev1.Secret{Type: egv1a1.SDSSecretType}}},
					},
				},
				{
					Listener: &gwapiv1.Listener{Name: "listener-2", Protocol: gwapiv1.HTTPSProtocolType, Port: 8443},
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
			},
		},
		{
			name: "SDS certificate ignores an invalid same-port peer",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{Name: "listener-1", Protocol: gwapiv1.HTTPSProtocolType, Port: 443},
					tls: ListenerTLSConfig{
						secrets: []listenerSecret{{kubernetesSecret: &corev1.Secret{Type: egv1a1.SDSSecretType}}},
					},
				},
				{
					Listener: &gwapiv1.Listener{Name: "listener-2", Protocol: gwapiv1.HTTPSProtocolType, Port: 443},
					tls: ListenerTLSConfig{
						certDNSNames: []string{"foo.example.com"},
					},
				},
				{
					Listener: &gwapiv1.Listener{Name: "listener-3", Protocol: gwapiv1.HTTPSProtocolType, Port: 443},
					tls: ListenerTLSConfig{
						certDNSNames: []string{"bar.example.com"},
					},
				},
			},
			invalidListeners: []string{"listener-3"},
			expectedStatus: []expectedListenerStatus{
				{
					listenerName: "listener-1",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerConditionReason("SDSCertificateOpaque"),
					message:      "HTTP/2 is disabled by default because one or more HTTPS listeners on this port use an SDS-backed certificate whose DNS names cannot be inspected. Configure ALPN explicitly with ClientTrafficPolicy to override this default.",
				},
				{
					listenerName: "listener-2",
					condition:    gwapiv1.ListenerConditionOverlappingTLSConfig,
					status:       metav1.ConditionTrue,
					reason:       gwapiv1.ListenerConditionReason("SDSCertificateOpaque"),
					message:      "HTTP/2 is disabled by default because one or more HTTPS listeners on this port use an SDS-backed certificate whose DNS names cannot be inspected. Configure ALPN explicitly with ClientTrafficPolicy to override this default.",
				},
			},
			expectedTLSOverlaps: []string{"listener-1", "listener-2"},
		},
		{
			name: "Lone SDS certificate does not require an ALPN downgrade",
			listeners: []*ListenerContext{
				{
					Listener: &gwapiv1.Listener{Name: "listener-1", Protocol: gwapiv1.HTTPSProtocolType, Port: 443},
					tls: ListenerTLSConfig{
						secrets: []listenerSecret{{kubernetesSecret: &corev1.Secret{Type: egv1a1.SDSSecretType}}},
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create a mock GatewayContext
			gateway := &GatewayContext{
				Gateway: &gwapiv1.Gateway{
					Status: gwapiv1.GatewayStatus{
						Listeners: make([]gwapiv1.ListenerStatus, len(tt.listeners)),
					},
				},
				listeners: tt.listeners,
			}

			// Initialize listener
			for i := range gateway.Status.Listeners {
				gateway.Status.Listeners[i] = gwapiv1.ListenerStatus{
					Name:       tt.listeners[i].Name,
					Conditions: []metav1.Condition{},
				}
				gateway.listeners[i].listenerStatusIdx = i
				gateway.listeners[i].gateway = gateway
				gateway.listeners[i].httpIR = &ir.HTTPListener{}
			}
			for _, invalidListener := range tt.invalidListeners {
				for _, listener := range gateway.listeners {
					if string(listener.Name) == invalidListener {
						listener.SetCondition(
							gwapiv1.ListenerConditionAccepted,
							metav1.ConditionFalse,
							gwapiv1.ListenerReasonInvalid,
							"Listener is invalid.",
						)
					}
				}
			}

			// Process overlapping certificates
			checkOverlappingCertificates(tt.listeners)

			// Verify the status conditions
			for _, expected := range tt.expectedStatus {
				found := false
				for _, listener := range gateway.listeners {
					if string(listener.Name) != expected.listenerName {
						continue
					}

					conditions := status.GetGatewayListenerStatusConditions(gateway.Gateway, listener.listenerStatusIdx)
					for _, condition := range conditions {
						if condition.Type == string(expected.condition) &&
							condition.Status == expected.status &&
							condition.Reason == string(expected.reason) &&
							condition.Message == expected.message {
							found = true
							break
						}
					}
					if found {
						break
					}
				}
				if !found {
					t.Errorf("Expected status condition not found for listener %s: %+v", expected.listenerName, expected)
				}
			}

			// Verify no unexpected status conditions
			for _, listener := range gateway.listeners {
				conditions := status.GetGatewayListenerStatusConditions(gateway.Gateway, listener.listenerStatusIdx)
				for _, condition := range conditions {
					if condition.Type == string(gwapiv1.ListenerConditionOverlappingTLSConfig) {
						found := false
						for _, expected := range tt.expectedStatus {
							if string(listener.Name) == expected.listenerName &&
								condition.Type == string(expected.condition) &&
								condition.Status == expected.status &&
								condition.Reason == string(expected.reason) &&
								condition.Message == expected.message {
								found = true
								break
							}
						}
						if !found {
							t.Errorf("Unexpected status condition found for listener %s: %+v", listener.Name, condition)
						}
					}
				}
			}

			expectedTLSOverlaps := make(map[string]bool, len(tt.expectedTLSOverlaps))
			for _, listenerName := range tt.expectedTLSOverlaps {
				expectedTLSOverlaps[listenerName] = true
			}
			for _, listener := range gateway.listeners {
				require.NotNil(t, listener.httpIR)
				assert.Equal(t, expectedTLSOverlaps[string(listener.Name)], listener.httpIR.TLSOverlaps, "unexpected TLSOverlaps for listener %s", listener.Name)
			}
		})
	}
}

func TestProcessTracingServiceName(t *testing.T) {
	cases := []struct {
		name                string
		gateway             *gwapiv1.Gateway
		envoyProxy          *egv1a1.EnvoyProxy
		mergeGateways       bool
		expectedServiceName string
		expectError         bool
	}{
		{
			name: "no tracing configuration",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-gateway",
					Namespace: "test-namespace",
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-proxy",
					Namespace: "test-namespace",
				},
			},
			expectedServiceName: "",
		},
		{
			name: "tracing with default service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-gateway",
					Namespace: "test-namespace",
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-proxy",
					Namespace: "test-namespace",
				},
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name:      "otel-collector",
												Port:      new(gwapiv1.PortNumber(4317)),
												Namespace: new(gwapiv1.Namespace("monitoring")),
											},
										},
									},
								},
							},
						},
					},
				},
			},
			expectedServiceName: "test-gateway.test-namespace",
		},
		{
			name: "tracing with custom service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-gateway",
					Namespace: "test-namespace",
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-proxy",
					Namespace: "test-namespace",
				},
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name:      "otel-collector",
												Port:      new(gwapiv1.PortNumber(4317)),
												Namespace: new(gwapiv1.Namespace("monitoring")),
											},
										},
									},
								},
								ServiceName: new("my-custom-service"),
							},
						},
					},
				},
			},
			expectedServiceName: "my-custom-service",
		},
		{
			name: "tracing with merge gateways and custom service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-gateway",
					Namespace: "test-namespace",
				},
				Spec: gwapiv1.GatewaySpec{
					GatewayClassName: "test-gateway-class",
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-proxy",
					Namespace: "test-namespace",
				},
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name:      "otel-collector",
												Port:      new(gwapiv1.PortNumber(4317)),
												Namespace: new(gwapiv1.Namespace("monitoring")),
											},
										},
									},
								},
								ServiceName: new("custom-service"),
							},
						},
					},
				},
			},
			mergeGateways:       true,
			expectedServiceName: "custom-service", // Custom service name should override merge logic
		},
		{
			name: "tracing with merge gateways without custom service name",
			gateway: &gwapiv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-gateway",
					Namespace: "test-namespace",
				},
				Spec: gwapiv1.GatewaySpec{
					GatewayClassName: "test-gateway-class",
				},
			},
			envoyProxy: &egv1a1.EnvoyProxy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-proxy",
					Namespace: "test-namespace",
				},
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{
										{
											BackendObjectReference: gwapiv1.BackendObjectReference{
												Name:      "otel-collector",
												Port:      new(gwapiv1.PortNumber(4317)),
												Namespace: new(gwapiv1.Namespace("monitoring")),
											},
										},
									},
								},
							},
						},
					},
				},
			},
			mergeGateways:       true,
			expectedServiceName: "test-gateway-class", // Should use gateway class name when merging
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			translator := &Translator{}
			translatorContext := &TranslatorContext{}
			resources := &resource.Resources{}

			// Mock service to resolve BackendRefs
			resources.Services = append(resources.Services,
				&corev1.Service{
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
						},
					},
				},
			)

			// Grant the EnvoyProxy in test-namespace permission to reference Services in monitoring
			resources.ReferenceGrants = append(resources.ReferenceGrants,
				&gwapiv1b1.ReferenceGrant{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "monitoring",
						Name:      "allow-test-proxy",
					},
					Spec: gwapiv1b1.ReferenceGrantSpec{
						From: []gwapiv1b1.ReferenceGrantFrom{{
							Group:     gwapiv1b1.Group(egv1a1.GroupName),
							Kind:      gwapiv1b1.Kind(egv1a1.KindEnvoyProxy),
							Namespace: gwapiv1b1.Namespace("test-namespace"),
						}},
						To: []gwapiv1b1.ReferenceGrantTo{{
							Group: "",
							Kind:  gwapiv1b1.Kind(resource.KindService),
						}},
					},
				},
			)

			// Mock endpointSlice to resolve Service
			resources.EndpointSlices = append(resources.EndpointSlices,
				&discoveryv1.EndpointSlice{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: "monitoring",
						Name:      "otel-collector",
						Labels: map[string]string{
							"kubernetes.io/service-name": "otel-collector",
						},
					},
					Endpoints: []discoveryv1.Endpoint{
						{
							Addresses: []string{"10.0.0.1"},
						},
					},
					Ports: []discoveryv1.EndpointPort{
						{
							Name:        new("grpc"),
							Protocol:    new(corev1.ProtocolTCP),
							Port:        new(int32(4317)),
							AppProtocol: new("grpc"),
						},
					},
				},
			)
			translatorContext.SetServices(resources.Services)
			translatorContext.SetEndpointSlicesForBackend(resources.EndpointSlices)
			translator.TranslatorContext = translatorContext

			result, err := translator.processTracing(&GatewayContext{
				Gateway: tc.gateway,
			}, tc.envoyProxy, tc.mergeGateways, resources)

			if tc.expectError {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)

			if tc.expectedServiceName == "" {
				assert.Nil(t, result)
				return
			}

			assert.NotNil(t, result)
			assert.Equal(t, tc.expectedServiceName, result.ServiceName)
		})
	}
}

func TestProcessAccessLog(t *testing.T) {
	tests := []struct {
		name       string
		envoyProxy *egv1a1.EnvoyProxy
		expected   *ir.AccessLog
	}{
		{
			name: "nil format type with text only uses text for file sink",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Text: new("[%START_TIME%]"),
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
											File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/stdout"},
										},
									},
								},
							},
						},
					},
				},
			},
			expected: &ir.AccessLog{
				Text: []*ir.TextAccessLog{
					{
						Format: new("[%START_TIME%]"),
						Path:   "/dev/stdout",
					},
				},
			},
		},
		{
			name: "nil format type with text and json keeps json for file sink",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										Text: new("[%START_TIME%]"),
										JSON: map[string]string{"start_time": "%START_TIME%"},
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
											File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/stdout"},
										},
									},
								},
							},
						},
					},
				},
			},
			expected: &ir.AccessLog{
				JSON: []*ir.JSONAccessLog{
					{
						JSON: []ir.MapEntry{{Key: "start_time", Value: "%START_TIME%"}},
						Path: "/dev/stdout",
					},
				},
			},
		},
		{
			name: "nil format type with json only uses json for file sink",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{
								{
									Format: &egv1a1.ProxyAccessLogFormat{
										JSON: map[string]string{"start_time": "%START_TIME%"},
									},
									Sinks: []egv1a1.ProxyAccessLogSink{
										{
											Type: egv1a1.ProxyAccessLogSinkTypeFile,
											File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/stdout"},
										},
									},
								},
							},
						},
					},
				},
			},
			expected: &ir.AccessLog{
				JSON: []*ir.JSONAccessLog{
					{
						JSON: []ir.MapEntry{{Key: "start_time", Value: "%START_TIME%"}},
						Path: "/dev/stdout",
					},
				},
			},
		},
		{
			name: "explicit Text type uses text for file sink",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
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
											File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/stdout"},
										},
									},
								},
							},
						},
					},
				},
			},
			expected: &ir.AccessLog{
				Text: []*ir.TextAccessLog{
					{
						Format: new("[%START_TIME%]"),
						Path:   "/dev/stdout",
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			translator := &Translator{}
			resources := &resource.Resources{}
			actual, err := translator.processAccessLog(&GatewayContext{}, tc.envoyProxy, resources)
			require.NoError(t, err)
			require.Equal(t, tc.expected, actual)
		})
	}
}

// telemetryTestResources returns one collector and one TLS Backend, so any other backendRef is missing.
func telemetryTestResources() *resource.Resources {
	return &resource.Resources{
		Backends: []*egv1a1.Backend{
			{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "monitoring",
					Name:      "otel-tls",
				},
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "otel.example.com", Port: 4317}},
					},
					TLS: &egv1a1.BackendTLSSettings{InsecureSkipVerify: new(true)},
				},
			},
		},
		Services: []*corev1.Service{
			{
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
					},
				},
			},
		},
		EndpointSlices: []*discoveryv1.EndpointSlice{
			{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "monitoring",
					Name:      "otel-collector",
					Labels: map[string]string{
						"kubernetes.io/service-name": "otel-collector",
					},
				},
				Endpoints: []discoveryv1.Endpoint{
					{
						Addresses: []string{"10.0.0.1"},
					},
				},
				Ports: []discoveryv1.EndpointPort{
					{
						Name:        new("grpc"),
						Protocol:    new(corev1.ProtocolTCP),
						Port:        new(int32(4317)),
						AppProtocol: new("grpc"),
					},
				},
			},
		},
		// The telemetry backends live in monitoring, so grant the EnvoyProxy in test-namespace
		// permission to reference Services and Backends there.
		ReferenceGrants: []*gwapiv1b1.ReferenceGrant{
			{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: "monitoring",
					Name:      "allow-test-proxy",
				},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{{
						Group:     gwapiv1b1.Group(egv1a1.GroupName),
						Kind:      gwapiv1b1.Kind(egv1a1.KindEnvoyProxy),
						Namespace: gwapiv1b1.Namespace("test-namespace"),
					}},
					To: []gwapiv1b1.ReferenceGrantTo{
						{
							Group: "",
							Kind:  gwapiv1b1.Kind(resource.KindService),
						},
						{
							Group: gwapiv1b1.Group(egv1a1.GroupName),
							Kind:  gwapiv1b1.Kind(resource.KindBackend),
						},
					},
				},
			},
		},
	}
}

func newTelemetryTestTranslator(resources *resource.Resources) *Translator {
	translator := &Translator{Logger: logging.DefaultLogger(io.Discard, egv1a1.LogLevelError), BackendEnabled: true}
	translatorContext := &TranslatorContext{}
	translatorContext.SetBackends(resources.Backends)
	translatorContext.SetServices(resources.Services)
	translatorContext.SetEndpointSlicesForBackend(resources.EndpointSlices)
	translator.TranslatorContext = translatorContext
	return translator
}

func otelBackendRef(name string) egv1a1.BackendRef {
	return egv1a1.BackendRef{
		BackendObjectReference: gwapiv1.BackendObjectReference{
			Name:      gwapiv1.ObjectName(name),
			Port:      new(gwapiv1.PortNumber(4317)),
			Namespace: new(gwapiv1.Namespace("monitoring")),
		},
	}
}

func TestProcessAccessLogKeepsValidSinks(t *testing.T) {
	resources := telemetryTestResources()
	translator := newTelemetryTestTranslator(resources)
	envoyProxy := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{Name: "test-proxy", Namespace: "test-namespace"},
		Spec: egv1a1.EnvoyProxySpec{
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
									File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/stdout"},
								},
								{
									Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{otelBackendRef("otel-collector")},
										},
									},
								},
								{
									Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
										BackendCluster: egv1a1.BackendCluster{
											BackendRefs: []egv1a1.BackendRef{otelBackendRef("service-not-found")},
										},
									},
								},
							},
						},
						{
							// matches are ANDed, so one invalid expression skips the whole setting
							// instead of widening the ones that are left.
							Matches: []string{"response.code >= 400", ")+++"},
							Format: &egv1a1.ProxyAccessLogFormat{
								Type: new(egv1a1.ProxyAccessLogFormatTypeText),
								Text: new("[%START_TIME%]"),
							},
							Sinks: []egv1a1.ProxyAccessLogSink{
								{
									Type: egv1a1.ProxyAccessLogSinkTypeFile,
									File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/stderr"},
								},
							},
						},
						{
							// an invalid match is dropped with the setting it belongs to.
							Matches: []string{")+++", "((("},
							Format: &egv1a1.ProxyAccessLogFormat{
								Type: new(egv1a1.ProxyAccessLogFormatTypeText),
								Text: new("[%START_TIME%]"),
							},
							Sinks: []egv1a1.ProxyAccessLogSink{
								{
									Type: egv1a1.ProxyAccessLogSinkTypeFile,
									File: &egv1a1.FileEnvoyProxyAccessLog{Path: "/dev/all-invalid"},
								},
							},
						},
					},
				},
			},
		},
	}

	accessLog, err := translator.processAccessLog(&GatewayContext{}, envoyProxy, resources)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "telemetry.accessLog.settings[0].sinks[2]")
	assert.Contains(t, err.Error(), "telemetry.accessLog.settings[1].matches")
	assert.Contains(t, err.Error(), "telemetry.accessLog.settings[2].matches")
	require.NotNil(t, accessLog)
	// only the broken sink is dropped, and a setting with an invalid match is skipped as a whole.
	require.Len(t, accessLog.Text, 1)
	assert.Equal(t, "/dev/stdout", accessLog.Text[0].Path)
	assert.Empty(t, accessLog.Text[0].CELMatches)
	require.Len(t, accessLog.OpenTelemetry, 1)
	assert.Equal(t, "accesslog_otel_0_1", accessLog.OpenTelemetry[0].Destination.Name)
}

func TestProcessMetricsKeepsValidSinks(t *testing.T) {
	resources := telemetryTestResources()
	translator := newTelemetryTestTranslator(resources)
	envoyProxy := &egv1a1.EnvoyProxy{
		ObjectMeta: metav1.ObjectMeta{Name: "test-proxy", Namespace: "test-namespace"},
		Spec: egv1a1.EnvoyProxySpec{
			Telemetry: &egv1a1.ProxyTelemetry{
				Metrics: &egv1a1.ProxyMetrics{
					Sinks: []egv1a1.ProxyMetricSink{
						{
							Type: egv1a1.MetricSinkTypeOpenTelemetry,
							OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{otelBackendRef("otel-collector")},
								},
							},
						},
						{
							Type: egv1a1.MetricSinkTypeOpenTelemetry,
							OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
								BackendCluster: egv1a1.BackendCluster{
									BackendRefs: []egv1a1.BackendRef{otelBackendRef("service-not-found")},
								},
							},
						},
					},
				},
			},
		},
	}

	metrics, resolvedSinks, err := translator.processMetrics(&GatewayContext{}, envoyProxy, resources)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "telemetry.metrics.sinks[1]")
	require.NotNil(t, metrics)
	require.Len(t, resolvedSinks, 1)
	assert.Equal(t, "metrics_otel_0", resolvedSinks[0].Destination.Name)
}

func TestProcessProxyObservabilityWarnsTheOwningLayer(t *testing.T) {
	textFormat := &egv1a1.ProxyAccessLogFormat{
		Type: new(egv1a1.ProxyAccessLogFormatTypeText),
		Text: new("[%START_TIME%]"),
	}
	missingOtelSink := egv1a1.ProxyAccessLogSink{
		Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
		OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
			BackendCluster: egv1a1.BackendCluster{
				BackendRefs: []egv1a1.BackendRef{otelBackendRef("service-not-found")},
			},
		},
	}
	// a File sink without a file block is dropped before translation.
	droppedFileSink := egv1a1.ProxyAccessLogSink{Type: egv1a1.ProxyAccessLogSinkTypeFile}
	missingMetricSink := egv1a1.ProxyMetricSink{
		Type: egv1a1.MetricSinkTypeOpenTelemetry,
		OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
			BackendCluster: egv1a1.BackendCluster{
				BackendRefs: []egv1a1.BackendRef{otelBackendRef("service-not-found")},
			},
		},
	}
	missingTracing := &egv1a1.ProxyTracing{
		Provider: egv1a1.TracingProvider{
			Type: egv1a1.TracingProviderTypeOpenTelemetry,
			BackendCluster: egv1a1.BackendCluster{
				BackendRefs: []egv1a1.BackendRef{otelBackendRef("service-not-found")},
			},
		},
	}

	// the TLS Backend picks up the client certificate of backendTLS, which is missing.
	tlsBackendRefs := egv1a1.BackendCluster{
		BackendRefs: []egv1a1.BackendRef{{
			BackendObjectReference: gwapiv1.BackendObjectReference{
				Group:     new(gwapiv1.Group(egv1a1.GroupName)),
				Kind:      new(gwapiv1.Kind(egv1a1.KindBackend)),
				Name:      "otel-tls",
				Namespace: new(gwapiv1.Namespace("monitoring")),
			},
		}},
	}
	gatewayBackendTLS := &egv1a1.EnvoyProxySpec{
		MergeType: new(egv1a1.StrategicMerge),
		BackendTLS: &egv1a1.BackendTLSConfig{
			ClientCertificateRef: &gwapiv1.SecretObjectReference{Name: "missing-client-cert"},
		},
	}
	backendTLSWarning := []string{"backendTLS.clientCertificateRef: failed to locate TLS secret for client auth"}
	tlsTracing := &egv1a1.ProxyTelemetry{
		Tracing: &egv1a1.ProxyTracing{
			Provider: egv1a1.TracingProvider{Type: egv1a1.TracingProviderTypeOpenTelemetry, BackendCluster: tlsBackendRefs},
		},
	}
	// the GatewayClass EnvoyProxy is in its own namespace, so its namespace is valid only there.
	classCertRef := &egv1a1.BackendTLSConfig{
		ClientCertificateRef: &gwapiv1.SecretObjectReference{Name: "class-cert", Namespace: new(gwapiv1.Namespace("class-namespace"))},
	}
	gatewayCertName := func(mergeType egv1a1.MergeType) *egv1a1.EnvoyProxySpec {
		return &egv1a1.EnvoyProxySpec{
			MergeType:  new(mergeType),
			BackendTLS: &egv1a1.BackendTLSConfig{ClientCertificateRef: &gwapiv1.SecretObjectReference{Name: "gateway-cert"}},
		}
	}
	crossNamespaceWarning := []string{"backendTLS.clientCertificateRef: ClientCertificateRef Secret is not located in the same namespace as EnvoyProxy"}

	tests := []struct {
		name         string
		defaults     *egv1a1.ProxyTelemetry
		class        *egv1a1.ProxyTelemetry
		classTLS     *egv1a1.BackendTLSConfig
		gateway      *egv1a1.EnvoyProxySpec
		wantGateway  []string
		wantClass    []string
		wantLog      []string
		notInWarning []string
	}{
		{
			name: "telemetry inherited through a merge type",
			class: &egv1a1.ProxyTelemetry{
				AccessLog: &egv1a1.ProxyAccessLog{
					Settings: []egv1a1.ProxyAccessLogSetting{{Sinks: []egv1a1.ProxyAccessLogSink{missingOtelSink}}},
				},
			},
			gateway:   &egv1a1.EnvoyProxySpec{MergeType: new(egv1a1.StrategicMerge)},
			wantClass: []string{"telemetry.accessLog.settings[0].sinks[0]"},
		},
		{
			// no layer sets the access log, so the most specific one is warned.
			name: "telemetry inherited from the EnvoyGateway defaults",
			defaults: &egv1a1.ProxyTelemetry{
				AccessLog: &egv1a1.ProxyAccessLog{
					Settings: []egv1a1.ProxyAccessLogSetting{{Sinks: []egv1a1.ProxyAccessLogSink{missingOtelSink}}},
				},
			},
			class:       &egv1a1.ProxyTelemetry{Metrics: &egv1a1.ProxyMetrics{EnableVirtualHostStats: new(true)}},
			gateway:     &egv1a1.EnvoyProxySpec{MergeType: new(egv1a1.StrategicMerge)},
			wantGateway: []string{"telemetry.accessLog.settings[0].sinks[0] (from the EnvoyGateway envoyProxy defaults)"},
		},
		{
			// without an EnvoyProxy there is no object to warn, so the failure is only logged.
			name: "telemetry from the EnvoyGateway defaults without an EnvoyProxy",
			defaults: &egv1a1.ProxyTelemetry{
				AccessLog: &egv1a1.ProxyAccessLog{
					Settings: []egv1a1.ProxyAccessLogSetting{{Sinks: []egv1a1.ProxyAccessLogSink{missingOtelSink}}},
				},
			},
			wantLog: []string{"telemetry.accessLog.settings[0].sinks[0]"},
		},
		{
			// the Gateway sets tracing, but the failing backendRefs come from the GatewayClass.
			name:  "tracing backendRefs inherited from the GatewayClass",
			class: &egv1a1.ProxyTelemetry{Tracing: missingTracing},
			gateway: &egv1a1.EnvoyProxySpec{
				MergeType: new(egv1a1.StrategicMerge),
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: &egv1a1.ProxyTracing{
						SamplingRate: new(uint32(50)),
						Provider: egv1a1.TracingProvider{
							Type: egv1a1.TracingProviderTypeOpenTelemetry,
							Host: new("otel-collector.monitoring.svc"),
							Port: 4317,
						},
					},
				},
			},
			wantClass: []string{"telemetry.tracing.provider.backendRefs"},
		},
		{
			name:  "tracing backendSettings set on the Gateway",
			class: &egv1a1.ProxyTelemetry{Tracing: missingTracing},
			gateway: &egv1a1.EnvoyProxySpec{
				MergeType: new(egv1a1.StrategicMerge),
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: &egv1a1.ProxyTracing{
						Provider: egv1a1.TracingProvider{
							Type: egv1a1.TracingProviderTypeOpenTelemetry,
							BackendCluster: egv1a1.BackendCluster{
								BackendSettings: &egv1a1.BackendSettings{
									Timeout: &egv1a1.Timeout{
										TCP: &egv1a1.TCPTimeout{ConnectTimeout: new(gwapiv1.Duration("invalid"))},
									},
								},
							},
						},
					},
				},
			},
			wantGateway: []string{"telemetry.tracing.provider.backendSettings"},
		},
		{
			// backendSettings is merged field by field, and only the GatewayClass field fails.
			name: "tracing backendSettings field inherited from the GatewayClass",
			class: &egv1a1.ProxyTelemetry{
				Tracing: &egv1a1.ProxyTracing{
					Provider: egv1a1.TracingProvider{
						Type: egv1a1.TracingProviderTypeOpenTelemetry,
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{otelBackendRef("otel-collector")},
							BackendSettings: &egv1a1.BackendSettings{
								ClusterSettings: egv1a1.ClusterSettings{
									Timeout: &egv1a1.Timeout{
										TCP: &egv1a1.TCPTimeout{ConnectTimeout: new(gwapiv1.Duration("invalid"))},
									},
								},
							},
						},
					},
				},
			},
			gateway: &egv1a1.EnvoyProxySpec{
				MergeType: new(egv1a1.StrategicMerge),
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: &egv1a1.ProxyTracing{
						Provider: egv1a1.TracingProvider{
							Type: egv1a1.TracingProviderTypeOpenTelemetry,
							BackendCluster: egv1a1.BackendCluster{
								BackendSettings: &egv1a1.BackendSettings{
									ClusterSettings: egv1a1.ClusterSettings{
										Timeout: &egv1a1.Timeout{
											HTTP: &egv1a1.HTTPTimeout{ConnectionIdleTimeout: new(gwapiv1.Duration("10s"))},
										},
									},
								},
							},
						},
					},
				},
			},
			wantClass: []string{"telemetry.tracing.provider.backendSettings"},
		},
		{
			// the merged backoff fails for a reason neither layer has on its own.
			name: "tracing backendSettings failing only after the merge",
			class: &egv1a1.ProxyTelemetry{
				Tracing: tracingWithBackOff(new(gwapiv1.Duration("0s")), new(gwapiv1.Duration("1s"))),
			},
			gateway: &egv1a1.EnvoyProxySpec{
				MergeType: new(egv1a1.StrategicMerge),
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: tracingWithBackOff(new(gwapiv1.Duration("2s")), nil),
				},
			},
			wantGateway: []string{"telemetry.tracing.provider.backendSettings: maxInterval cannot be less than baseInterval"},
			wantClass:   []string{"telemetry.tracing.provider.backendSettings: maxInterval cannot be less than baseInterval"},
		},
		{
			// the owner check translates the Gateway layer, whose health check method must stay lowercase.
			name:  "tracing backendSettings with a health check failing on the Gateway",
			class: &egv1a1.ProxyTelemetry{Tracing: tracingWithBackOff(new(gwapiv1.Duration("1s")), nil)},
			gateway: &egv1a1.EnvoyProxySpec{
				MergeType: new(egv1a1.StrategicMerge),
				Telemetry: &egv1a1.ProxyTelemetry{
					Tracing: func() *egv1a1.ProxyTracing {
						tracing := tracingWithBackOff(new(gwapiv1.Duration("0s")), nil)
						tracing.Provider.BackendSettings.HealthCheck = &egv1a1.HealthCheck{
							Active: &egv1a1.ActiveHealthCheck{
								Type: egv1a1.ActiveHealthCheckerTypeHTTP,
								HTTP: &egv1a1.HTTPActiveHealthChecker{Path: "/healthz", Method: new("get")},
							},
						}
						return tracing
					}(),
				},
			},
			wantGateway: []string{"telemetry.tracing.provider.backendSettings: baseInterval cannot be set to 0s"},
		},
		{
			// backendTLS is set on the Gateway, the tracing backendRefs on the GatewayClass.
			name: "backendTLS of tracing set on the Gateway",
			class: &egv1a1.ProxyTelemetry{
				Tracing: &egv1a1.ProxyTracing{
					Provider: egv1a1.TracingProvider{Type: egv1a1.TracingProviderTypeOpenTelemetry, BackendCluster: tlsBackendRefs},
				},
			},
			gateway:      gatewayBackendTLS,
			wantGateway:  backendTLSWarning,
			notInWarning: []string{"telemetry.tracing"},
		},
		{
			name: "backendTLS of an access log sink set on the Gateway",
			class: &egv1a1.ProxyTelemetry{
				AccessLog: &egv1a1.ProxyAccessLog{
					Settings: []egv1a1.ProxyAccessLogSetting{{
						Sinks: []egv1a1.ProxyAccessLogSink{{
							Type:          egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
							OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{BackendCluster: tlsBackendRefs},
						}},
					}},
				},
			},
			gateway:      gatewayBackendTLS,
			wantGateway:  backendTLSWarning,
			notInWarning: []string{"telemetry.accessLog"},
		},
		{
			name: "backendTLS of a metrics sink set on the Gateway",
			class: &egv1a1.ProxyTelemetry{
				Metrics: &egv1a1.ProxyMetrics{
					Sinks: []egv1a1.ProxyMetricSink{{
						Type:          egv1a1.MetricSinkTypeOpenTelemetry,
						OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{BackendCluster: tlsBackendRefs},
					}},
				},
			},
			gateway:      gatewayBackendTLS,
			wantGateway:  backendTLSWarning,
			notInWarning: []string{"telemetry.metrics"},
		},
		{
			// the merged reference takes the name from the Gateway and the namespace from the GatewayClass.
			name:        "backendTLS clientCertificateRef merged with StrategicMerge",
			class:       tlsTracing,
			classTLS:    classCertRef,
			gateway:     gatewayCertName(egv1a1.StrategicMerge),
			wantGateway: crossNamespaceWarning,
			wantClass:   crossNamespaceWarning,
		},
		{
			name:        "backendTLS clientCertificateRef merged with JSONMerge",
			class:       tlsTracing,
			classTLS:    classCertRef,
			gateway:     gatewayCertName(egv1a1.JSONMerge),
			wantGateway: crossNamespaceWarning,
			wantClass:   crossNamespaceWarning,
		},
		{
			// the Gateway sets the whole reference, so the GatewayClass one does not apply.
			name:     "backendTLS clientCertificateRef overridden by the Gateway",
			class:    tlsTracing,
			classTLS: classCertRef,
			gateway: &egv1a1.EnvoyProxySpec{
				MergeType: new(egv1a1.StrategicMerge),
				BackendTLS: &egv1a1.BackendTLSConfig{
					ClientCertificateRef: &gwapiv1.SecretObjectReference{Name: "gateway-cert", Namespace: new(gwapiv1.Namespace("class-namespace"))},
				},
			},
			wantGateway: crossNamespaceWarning,
		},
		{
			// the Gateway access log settings are all dropped, so the GatewayClass ones apply.
			name: "access log settings dropped on the Gateway",
			class: &egv1a1.ProxyTelemetry{
				AccessLog: &egv1a1.ProxyAccessLog{
					Settings: []egv1a1.ProxyAccessLogSetting{{Sinks: []egv1a1.ProxyAccessLogSink{missingOtelSink}}},
				},
			},
			gateway: &egv1a1.EnvoyProxySpec{
				MergeType: new(egv1a1.StrategicMerge),
				Telemetry: &egv1a1.ProxyTelemetry{
					AccessLog: &egv1a1.ProxyAccessLog{
						Settings: []egv1a1.ProxyAccessLogSetting{{Format: textFormat, Sinks: []egv1a1.ProxyAccessLogSink{droppedFileSink}}},
					},
				},
			},
			wantClass: []string{"telemetry.accessLog.settings[0].sinks[0]"},
		},
		{
			// entries dropped before translation do not shift the reported index.
			name: "indices of the source EnvoyProxy",
			gateway: &egv1a1.EnvoyProxySpec{
				Telemetry: &egv1a1.ProxyTelemetry{
					AccessLog: &egv1a1.ProxyAccessLog{
						Settings: []egv1a1.ProxyAccessLogSetting{
							{
								Format: &egv1a1.ProxyAccessLogFormat{Type: new(egv1a1.ProxyAccessLogFormatTypeText)},
								Sinks:  []egv1a1.ProxyAccessLogSink{missingOtelSink},
							},
							{Format: textFormat, Sinks: []egv1a1.ProxyAccessLogSink{droppedFileSink, missingOtelSink}},
						},
					},
					Metrics: &egv1a1.ProxyMetrics{
						Sinks: []egv1a1.ProxyMetricSink{{Type: egv1a1.MetricSinkTypeOpenTelemetry}, missingMetricSink},
					},
				},
			},
			wantGateway: []string{
				"telemetry.accessLog.settings[1].sinks[1]",
				"telemetry.metrics.sinks[1]",
			},
			notInWarning: []string{"settings[0]", "sinks[0]"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resources := telemetryTestResources()
			resources.GatewayClass = &gwapiv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{Name: "test-class"},
			}
			if tc.defaults != nil {
				resources.EnvoyProxyDefaultSpec = &egv1a1.EnvoyProxySpec{Telemetry: tc.defaults}
			}
			var classProxy *egv1a1.EnvoyProxy
			if tc.class != nil {
				classProxy = &egv1a1.EnvoyProxy{
					ObjectMeta: metav1.ObjectMeta{Name: "class-proxy", Namespace: "test-namespace"},
					Spec:       egv1a1.EnvoyProxySpec{Telemetry: tc.class, BackendTLS: tc.classTLS},
				}
				if tc.classTLS != nil {
					classProxy.Namespace = "class-namespace"
				}
				resources.EnvoyProxyForGatewayClass = classProxy
			}
			gwCtx := &GatewayContext{
				Gateway: &gwapiv1.Gateway{
					ObjectMeta: metav1.ObjectMeta{Name: "test-gateway", Namespace: "test-namespace"},
				},
			}
			var gatewayProxy *egv1a1.EnvoyProxy
			epMap := map[types.NamespacedName]*egv1a1.EnvoyProxy{}
			if tc.gateway != nil {
				gatewayProxy = &egv1a1.EnvoyProxy{
					ObjectMeta: metav1.ObjectMeta{Name: "gateway-proxy", Namespace: "test-namespace"},
					Spec:       *tc.gateway,
				}
				epMap[types.NamespacedName{Namespace: gatewayProxy.Namespace, Name: gatewayProxy.Name}] = gatewayProxy
				gwCtx.Spec.Infrastructure = &gwapiv1.GatewayInfrastructure{
					ParametersRef: &gwapiv1.LocalParametersReference{
						Group: gwapiv1.Group(egv1a1.GroupVersion.Group),
						Kind:  egv1a1.KindEnvoyProxy,
						Name:  gatewayProxy.Name,
					},
				}
			}
			// build the effective EnvoyProxy the way the translator does.
			require.NoError(t, gwCtx.attachEnvoyProxy(resources, epMap))
			// the source specs are shared with the watched resources, so they must not change.
			gatewayBefore, classBefore := gatewayProxy.DeepCopy(), classProxy.DeepCopy()

			translator := newTelemetryTestTranslator(resources)
			var logs bytes.Buffer
			translator.Logger = logging.DefaultLogger(&logs, egv1a1.LogLevelInfo)
			translator.processProxyObservability(gwCtx, &ir.Xds{}, &ir.ProxyInfra{Config: gwCtx.envoyProxy}, resources)
			// warnings are written once, after every Gateway contributed its telemetry fields.
			translator.flushEnvoyProxyWarnings()

			// the log names the same source paths as the warnings.
			for _, path := range slices.Concat(tc.wantGateway, tc.wantClass, tc.wantLog) {
				assert.Contains(t, logs.String(), path)
			}
			for _, path := range tc.notInWarning {
				assert.NotContains(t, logs.String(), path)
			}
			if gatewayProxy != nil {
				assert.Equal(t, gatewayBefore.Spec, gatewayProxy.Spec)
				assertTelemetryWarning(t, gatewayProxy, resource.KindGateway, "test-gateway", tc.wantGateway, tc.notInWarning)
			}
			if classProxy != nil {
				assert.Equal(t, classBefore.Spec, classProxy.Spec)
				assertTelemetryWarning(t, classProxy, resource.KindGatewayClass, "test-class", tc.wantClass, tc.notInWarning)
			}
		})
	}
}

// TestFlushEnvoyProxyWarnings checks the Warning condition is written once per EnvoyProxy, keeps
// the warnings computed earlier, and lists a field shared by several Gateways only once.
func TestFlushEnvoyProxyWarnings(t *testing.T) {
	ancestor := getAncestorRefForGatewayClassPolicy("test-class", nil)
	ep := &egv1a1.EnvoyProxy{ObjectMeta: metav1.ObjectMeta{Name: "test-proxy", Namespace: "test-namespace"}}
	var logs bytes.Buffer
	translator := &Translator{Logger: logging.DefaultLogger(&logs, egv1a1.LogLevelInfo)}
	translator.recordEnvoyProxyWarnings(ep, &ancestor, nil,
		[]validation.InvalidField{{Path: "filterOrder", Err: errors.New("cycle")}}, nil)

	ignored := validation.InvalidField{Path: "telemetry.metrics.sinks[0]", Err: errors.New("not found")}
	// two Gateways sharing the EnvoyProxy report the same field.
	translator.recordIgnoredFields(ep, &ancestor, ignored)
	translator.recordIgnoredFields(ep, &ancestor, ignored)
	translator.flushEnvoyProxyWarnings()

	require.Len(t, ep.Status.Ancestors, 1)
	cond := meta.FindStatusCondition(ep.Status.Ancestors[0].Conditions, string(egv1a1.EnvoyProxyConditionWarning))
	require.NotNil(t, cond)
	assert.Equal(t, string(egv1a1.EnvoyProxyReasonInvalidField), cond.Reason)
	assert.Equal(t, "The following invalid fields were ignored: filterOrder: cycle; "+
		"telemetry.metrics.sinks[0]: not found", cond.Message)
	assert.Equal(t, 1, strings.Count(logs.String(), "telemetry.metrics.sinks[0]"), "the ignored field is logged once")
	assert.Empty(t, translator.envoyProxyWarnings, "the collected warnings are flushed once")
}

// TestFlushEnvoyProxyWarningsSharedByGateways checks an EnvoyProxy shared by two Gateways warns
// each Gateway but is logged once.
func TestFlushEnvoyProxyWarningsSharedByGateways(t *testing.T) {
	ep := &egv1a1.EnvoyProxy{ObjectMeta: metav1.ObjectMeta{Name: "test-proxy", Namespace: "test-namespace"}}
	var logs bytes.Buffer
	translator := &Translator{Logger: logging.DefaultLogger(&logs, egv1a1.LogLevelInfo)}
	ignored := validation.InvalidField{Path: "telemetry.metrics.sinks[0]", Err: errors.New("not found")}
	gateways := []string{"gateway-1", "gateway-2"}
	for _, name := range gateways {
		ancestor := getAncestorRefForPolicy(types.NamespacedName{Namespace: "test-namespace", Name: name}, nil)
		translator.recordIgnoredFields(ep, &ancestor, ignored)
	}
	translator.flushEnvoyProxyWarnings()

	require.Len(t, ep.Status.Ancestors, len(gateways))
	for i, name := range gateways {
		assert.Equal(t, gwapiv1.ObjectName(name), ep.Status.Ancestors[i].AncestorRef.Name)
		cond := meta.FindStatusCondition(ep.Status.Ancestors[i].Conditions, string(egv1a1.EnvoyProxyConditionWarning))
		require.NotNil(t, cond)
		assert.Contains(t, cond.Message, "telemetry.metrics.sinks[0]: not found")
	}
	assert.Equal(t, 1, strings.Count(logs.String(), "Ignoring invalid telemetry configuration"), "the EnvoyProxy is logged once")
	assert.Equal(t, 1, strings.Count(logs.String(), "telemetry.metrics.sinks[0]"), "the ignored field is logged once")
}

// tracingWithBackOff returns an OpenTelemetry tracing config with the given retry backoff.
func tracingWithBackOff(base, maxInterval *gwapiv1.Duration) *egv1a1.ProxyTracing {
	return &egv1a1.ProxyTracing{
		Provider: egv1a1.TracingProvider{
			Type: egv1a1.TracingProviderTypeOpenTelemetry,
			BackendCluster: egv1a1.BackendCluster{
				BackendRefs: []egv1a1.BackendRef{otelBackendRef("otel-collector")},
				BackendSettings: &egv1a1.BackendSettings{
					Retry: &egv1a1.Retry{
						PerRetry: &egv1a1.PerRetryPolicy{
							BackOff: &egv1a1.BackOffPolicy{BaseInterval: base, MaxInterval: maxInterval},
						},
					},
				},
			},
		},
	}
}

// assertTelemetryWarning asserts ep warns about want but not notWant, or has no status when want is empty.
func assertTelemetryWarning(t *testing.T, ep *egv1a1.EnvoyProxy, kind, name string, want, notWant []string) {
	t.Helper()
	if len(want) == 0 {
		assert.Empty(t, ep.Status.Ancestors, "unexpected warning on %s", ep.Name)
		return
	}
	require.Len(t, ep.Status.Ancestors, 1)
	ancestor := ep.Status.Ancestors[0].AncestorRef
	require.NotNil(t, ancestor.Kind)
	assert.Equal(t, kind, string(*ancestor.Kind))
	assert.Equal(t, gwapiv1.ObjectName(name), ancestor.Name)
	cond := meta.FindStatusCondition(ep.Status.Ancestors[0].Conditions, string(egv1a1.EnvoyProxyConditionWarning))
	require.NotNil(t, cond)
	for _, path := range want {
		assert.Contains(t, cond.Message, path)
	}
	for _, path := range notWant {
		assert.NotContains(t, cond.Message, path)
	}
}

func TestProcessTelemetryWithAbsoluteHostname(t *testing.T) {
	for _, name := range []string{"access log", "tracing", "metrics"} {
		t.Run(name, func(t *testing.T) {
			envoyProxy := &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{
					Telemetry: &egv1a1.ProxyTelemetry{
						AccessLog: &egv1a1.ProxyAccessLog{
							Settings: []egv1a1.ProxyAccessLogSetting{{
								Sinks: []egv1a1.ProxyAccessLogSink{{
									Type: egv1a1.ProxyAccessLogSinkTypeOpenTelemetry,
									OpenTelemetry: &egv1a1.OpenTelemetryEnvoyProxyAccessLog{
										Host: new("otel.example.com."), Port: 4317,
									},
								}},
							}},
						},
						Tracing: &egv1a1.ProxyTracing{
							Provider: egv1a1.TracingProvider{
								Type: egv1a1.TracingProviderTypeOpenTelemetry,
								Host: new("otel.example.com."), Port: 4317,
							},
						},
						Metrics: &egv1a1.ProxyMetrics{
							Sinks: []egv1a1.ProxyMetricSink{{
								Type: egv1a1.MetricSinkTypeOpenTelemetry,
								OpenTelemetry: &egv1a1.ProxyOpenTelemetrySink{
									Host: new("otel.example.com."), Port: 4317,
								},
							}},
						},
					},
				},
			}
			translator := &Translator{}
			gwCtx := &GatewayContext{Gateway: &gwapiv1.Gateway{}}
			resources := &resource.Resources{}
			var authority string
			var settings []*ir.DestinationSetting
			switch name {
			case "access log":
				actual, err := translator.processAccessLog(gwCtx, envoyProxy, resources)
				require.NoError(t, err)
				require.Len(t, actual.OpenTelemetry, 1)
				authority = actual.OpenTelemetry[0].Authority
				settings = actual.OpenTelemetry[0].Destination.Settings
			case "tracing":
				actual, err := translator.processTracing(gwCtx, envoyProxy, false, resources)
				require.NoError(t, err)
				authority = actual.Authority
				settings = actual.Destination.Settings
			case "metrics":
				_, actual, err := translator.processMetrics(gwCtx, envoyProxy, resources)
				require.NoError(t, err)
				require.Len(t, actual, 1)
				authority = actual[0].Authority
				settings = actual[0].Destination.Settings
			}
			require.Equal(t, "otel.example.com", authority)
			require.Len(t, settings, 1)
			require.Len(t, settings[0].Endpoints, 1)
			require.Equal(t, "otel.example.com.", settings[0].Endpoints[0].Host)
		})
	}
}

func TestGetAuthorityFromDestination(t *testing.T) {
	tests := []struct {
		name     string
		input    []*ir.DestinationSetting
		expected string
	}{
		{
			name:     "nil settings",
			input:    nil,
			expected: "",
		},
		{
			name:     "empty settings",
			input:    []*ir.DestinationSetting{},
			expected: "",
		},
		{
			name: "TLS with SNI",
			input: []*ir.DestinationSetting{{
				TLS: &ir.TLSUpstreamConfig{SNI: new("example.com")},
			}},
			expected: "example.com",
		},
		{
			name: "hostname endpoint uses host",
			input: []*ir.DestinationSetting{{
				Endpoints: []*ir.DestinationEndpoint{{Host: "backend.local"}},
			}},
			expected: "backend.local",
		},
		{
			name: "hostname endpoint with trailing dot",
			input: []*ir.DestinationSetting{{
				Endpoints: []*ir.DestinationEndpoint{{Host: "backend.local."}},
			}},
			expected: "backend.local",
		},
		{
			name: "TLS without SNI uses hostname endpoint",
			input: []*ir.DestinationSetting{{
				TLS:       &ir.TLSUpstreamConfig{},
				Endpoints: []*ir.DestinationEndpoint{{Host: "backend.local"}},
			}},
			expected: "backend.local",
		},
		{
			name: "IP endpoint with Service metadata derives authority",
			input: []*ir.DestinationSetting{{
				Endpoints: []*ir.DestinationEndpoint{{Host: "10.0.0.1"}},
				Metadata:  &ir.ResourceMetadata{Kind: resource.KindService, Name: "otel-collector", Namespace: "monitoring"},
			}},
			expected: "otel-collector.monitoring.svc",
		},
		{
			name: "IP endpoint with Backend metadata derives authority",
			input: []*ir.DestinationSetting{{
				Endpoints: []*ir.DestinationEndpoint{{Host: "10.0.0.1"}},
				Metadata:  &ir.ResourceMetadata{Kind: resource.KindBackend, Name: "my-backend", Namespace: "default"},
			}},
			expected: "my-backend.default",
		},
		{
			name: "IP endpoint without metadata returns empty",
			input: []*ir.DestinationSetting{{
				Endpoints: []*ir.DestinationEndpoint{{Host: "10.0.0.1"}},
			}},
			expected: "",
		},
		{
			name: "IP endpoint with metadata name only returns name",
			input: []*ir.DestinationSetting{{
				Endpoints: []*ir.DestinationEndpoint{{Host: "10.0.0.1"}},
				Metadata:  &ir.ResourceMetadata{Kind: resource.KindService, Name: "otel-collector"},
			}},
			expected: "otel-collector",
		},
		{
			name: "no endpoints returns empty",
			input: []*ir.DestinationSetting{{
				TLS: &ir.TLSUpstreamConfig{},
			}},
			expected: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := getAuthorityFromDestination(tc.input)
			require.Equal(t, tc.expected, actual)
		})
	}
}

func TestProcessServerValidationTLSSettings(t *testing.T) {
	tests := []struct {
		name     string
		input    *egv1a1.Backend
		expected *ir.TLSUpstreamConfig
	}{
		{
			name: "explicit SNI",
			input: &egv1a1.Backend{
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "endpoint.example.com", Port: 443}},
					},
					TLS: &egv1a1.BackendTLSSettings{
						SNI: new(gwapiv1.PreciseHostname("explicit.example.com")),
					},
				},
			},
			expected: &ir.TLSUpstreamConfig{SNI: new("explicit.example.com")},
		},
		{
			name: "multiple FQDN endpoints does not infer SNI",
			input: &egv1a1.Backend{
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "a.example.com", Port: 443}},
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "b.example.com", Port: 443}},
					},
					TLS: &egv1a1.BackendTLSSettings{},
				},
			},
			expected: &ir.TLSUpstreamConfig{},
		},
		{
			name: "no endpoints does not infer SNI",
			input: &egv1a1.Backend{
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{},
					TLS:       &egv1a1.BackendTLSSettings{},
				},
			},
			expected: &ir.TLSUpstreamConfig{},
		},
		{
			name: "single IP endpoint does not infer SNI",
			input: &egv1a1.Backend{
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{
						{IP: &egv1a1.IPEndpoint{Address: "10.0.0.1", Port: 443}},
					},
					TLS: &egv1a1.BackendTLSSettings{},
				},
			},
			expected: &ir.TLSUpstreamConfig{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			translator := &Translator{}
			actual, err := translator.processServerValidationTLSSettings(tc.input, nil, nil)
			require.NoError(t, err)
			require.Equal(t, tc.expected, actual)
		})
	}
}

func TestProcessBackendRefsSNIInference(t *testing.T) {
	ns := "test-ns"
	tests := []struct {
		name        string
		backend     *egv1a1.Backend
		expectedSNI *string
	}{
		{
			name: "single FQDN endpoint infers SNI for telemetry",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "otel-collector",
				},
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "otel.example.com", Port: 4317}},
					},
					TLS: &egv1a1.BackendTLSSettings{
						WellKnownCACertificates: new(gwapiv1.WellKnownCACertificatesSystem),
					},
				},
			},
			expectedSNI: new("otel.example.com"),
		},
		{
			name: "multiple FQDN endpoints does not infer SNI",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "otel-collector",
				},
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "otel-1.example.com", Port: 4317}},
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "otel-2.example.com", Port: 4317}},
					},
					TLS: &egv1a1.BackendTLSSettings{
						WellKnownCACertificates: new(gwapiv1.WellKnownCACertificatesSystem),
					},
				},
			},
			expectedSNI: nil,
		},
		{
			name: "explicit SNI takes precedence",
			backend: &egv1a1.Backend{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: ns,
					Name:      "otel-collector",
				},
				Spec: egv1a1.BackendSpec{
					Endpoints: []egv1a1.BackendEndpoint{
						{FQDN: &egv1a1.FQDNEndpoint{Hostname: "otel.example.com", Port: 4317}},
					},
					TLS: &egv1a1.BackendTLSSettings{
						WellKnownCACertificates: new(gwapiv1.WellKnownCACertificatesSystem),
						SNI:                     new(gwapiv1.PreciseHostname("explicit.example.com")),
					},
				},
			},
			expectedSNI: new("explicit.example.com"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resources := resource.NewResources()
			resources.Backends = append(resources.Backends, tc.backend)
			resources.ReferenceGrants = append(resources.ReferenceGrants, &gwapiv1b1.ReferenceGrant{
				ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "allow-envoyproxy-telemetry"},
				Spec: gwapiv1b1.ReferenceGrantSpec{
					From: []gwapiv1b1.ReferenceGrantFrom{{
						Group:     gwapiv1b1.Group(egv1a1.GroupName),
						Kind:      gwapiv1b1.Kind(egv1a1.KindEnvoyProxy),
						Namespace: gwapiv1b1.Namespace("envoy-gateway-system"),
					}},
					To: []gwapiv1b1.ReferenceGrantTo{{
						Group: gwapiv1b1.Group(egv1a1.GroupName),
						Kind:  gwapiv1b1.Kind(egv1a1.KindBackend),
					}},
				},
			})

			ctx := &TranslatorContext{
				BackendMap: map[types.NamespacedName]*egv1a1.Backend{
					{Namespace: tc.backend.Namespace, Name: tc.backend.Name}: tc.backend,
				},
			}
			translator := &Translator{
				TranslatorContext: ctx,
				BackendEnabled:    true,
			}
			backendCluster := egv1a1.BackendCluster{
				BackendRefs: []egv1a1.BackendRef{{
					BackendObjectReference: gwapiv1.BackendObjectReference{
						Group:     new(gwapiv1.Group("gateway.envoyproxy.io")),
						Kind:      new(gwapiv1.Kind("Backend")),
						Name:      gwapiv1.ObjectName(tc.backend.Name),
						Namespace: new(gwapiv1.Namespace(tc.backend.Namespace)),
					},
				}},
			}
			ep := &egv1a1.EnvoyProxy{ObjectMeta: metav1.ObjectMeta{Namespace: "envoy-gateway-system", Name: "test-proxy"}}
			ds, _, err := translator.processBackendRefsForTelemetry("test", backendCluster, ns, resources, ep, &GatewayContext{})
			require.NoError(t, err)
			require.Len(t, ds, 1)

			if tc.expectedSNI == nil {
				if ds[0].TLS != nil {
					require.Nil(t, ds[0].TLS.SNI)
				}
			} else {
				require.NotNil(t, ds[0].TLS)
				require.Equal(t, tc.expectedSNI, ds[0].TLS.SNI)
			}
		})
	}
}

func TestProcessBackendRefsBackendTLSPolicy(t *testing.T) {
	ns := "test-ns"
	backendName := "otel-collector"
	serviceName := "otel-svc"
	envoyProxy := &egv1a1.EnvoyProxy{ObjectMeta: metav1.ObjectMeta{Namespace: "envoy-gateway-system", Name: "test-proxy"}}
	referenceGrant := &gwapiv1b1.ReferenceGrant{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "allow-envoyproxy-telemetry"},
		Spec: gwapiv1b1.ReferenceGrantSpec{
			From: []gwapiv1b1.ReferenceGrantFrom{{
				Group:     gwapiv1b1.Group(egv1a1.GroupName),
				Kind:      gwapiv1b1.Kind(egv1a1.KindEnvoyProxy),
				Namespace: gwapiv1b1.Namespace(envoyProxy.Namespace),
			}},
			To: []gwapiv1b1.ReferenceGrantTo{
				{Group: gwapiv1b1.Group(egv1a1.GroupName), Kind: gwapiv1b1.Kind(egv1a1.KindBackend)},
				{Group: "", Kind: "Service"},
			},
		},
	}

	backendBackendCluster := egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{{
		BackendObjectReference: gwapiv1.BackendObjectReference{
			Group: new(gwapiv1.Group("gateway.envoyproxy.io")), Kind: new(gwapiv1.Kind("Backend")),
			Name: gwapiv1.ObjectName(backendName), Namespace: new(gwapiv1.Namespace(ns)),
		},
	}}}
	otelBackend := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: backendName},
		Spec:       egv1a1.BackendSpec{Endpoints: []egv1a1.BackendEndpoint{{FQDN: &egv1a1.FQDNEndpoint{Hostname: "otel.example.com", Port: 443}}}},
	}
	otelBackendWithTLS := &egv1a1.Backend{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: backendName},
		Spec: egv1a1.BackendSpec{
			Endpoints: []egv1a1.BackendEndpoint{{FQDN: &egv1a1.FQDNEndpoint{Hostname: "otel.example.com", Port: 443}}},
			TLS: &egv1a1.BackendTLSSettings{
				WellKnownCACertificates: new(gwapiv1.WellKnownCACertificatesSystem),
				SNI:                     new(gwapiv1.PreciseHostname("backend-sni.example.com")),
			},
		},
	}
	otelBackendPolicy := &gwapiv1.BackendTLSPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "otel-tls"},
		Spec: gwapiv1.BackendTLSPolicySpec{
			TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
				LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{
					Group: "gateway.envoyproxy.io", Kind: "Backend", Name: gwapiv1.ObjectName(backendName),
				},
			}},
			Validation: gwapiv1.BackendTLSPolicyValidation{
				WellKnownCACertificates: new(gwapiv1.WellKnownCACertificatesSystem),
				Hostname:                "otel.example.com",
			},
		},
	}
	backendEndpoints := []*ir.DestinationEndpoint{{Host: "otel.example.com", Port: 443}}
	backendMetadata := &ir.ResourceMetadata{Kind: resource.KindBackend, Name: backendName, Namespace: ns}
	backendPolicyTLS := &ir.TLSUpstreamConfig{
		SNI: new("otel.example.com"), UseSystemTrustStore: true,
		CACertificate: &ir.TLSCACertificate{Name: ir.SystemTrustStoreSecretName}, SubjectAltNames: []ir.SubjectAltName{},
		TLSConfig: ir.TLSConfig{MinVersion: new(ir.TLSv12), MaxVersion: new(ir.TLSv13)},
	}

	serviceBackendCluster := egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{{
		BackendObjectReference: gwapiv1.BackendObjectReference{
			Name: gwapiv1.ObjectName(serviceName), Namespace: new(gwapiv1.Namespace(ns)),
			Port: new(gwapiv1.PortNumber(4317)),
		},
	}}}
	otelService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: serviceName},
		Spec: corev1.ServiceSpec{ClusterIP: "7.7.7.7", Ports: []corev1.ServicePort{{
			Name: "grpc", Port: 4317, TargetPort: intstr.IntOrString{IntVal: 4317}, Protocol: corev1.ProtocolTCP,
		}}},
	}
	otelEndpointSlice := &discoveryv1.EndpointSlice{
		ObjectMeta:  metav1.ObjectMeta{Namespace: ns, Name: serviceName, Labels: map[string]string{"kubernetes.io/service-name": serviceName}},
		AddressType: discoveryv1.AddressTypeIPv4,
		Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"7.7.7.7"}, Conditions: discoveryv1.EndpointConditions{Ready: new(true)}}},
		Ports:       []discoveryv1.EndpointPort{{Name: new("grpc"), Port: new(int32(4317)), Protocol: new(corev1.ProtocolTCP)}},
	}
	otelServicePolicy := &gwapiv1.BackendTLSPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: "otel-svc-tls"},
		Spec: gwapiv1.BackendTLSPolicySpec{
			TargetRefs: []gwapiv1.LocalPolicyTargetReferenceWithSectionName{{
				LocalPolicyTargetReference: gwapiv1.LocalPolicyTargetReference{Kind: "Service", Name: gwapiv1.ObjectName(serviceName)},
				SectionName:                new(gwapiv1.SectionName("grpc")),
			}},
			Validation: gwapiv1.BackendTLSPolicyValidation{
				WellKnownCACertificates: new(gwapiv1.WellKnownCACertificatesSystem),
				Hostname:                "otel-svc.example.com",
			},
		},
	}
	serviceEndpoints := []*ir.DestinationEndpoint{{Host: "7.7.7.7", Port: 4317}}
	serviceMetadata := &ir.ResourceMetadata{Kind: resource.KindService, Name: serviceName, Namespace: ns, SectionName: "4317"}
	servicePolicyTLS := &ir.TLSUpstreamConfig{
		SNI: new("otel-svc.example.com"), UseSystemTrustStore: true,
		CACertificate: &ir.TLSCACertificate{Name: ir.SystemTrustStoreSecretName}, SubjectAltNames: []ir.SubjectAltName{},
		TLSConfig: ir.TLSConfig{MinVersion: new(ir.TLSv12), MaxVersion: new(ir.TLSv13)},
	}

	tests := []struct {
		name           string
		backendCluster egv1a1.BackendCluster
		context        *TranslatorContext
		resources      *resource.Resources
		expected       []*ir.DestinationSetting
		expectedErr    string
	}{
		{
			name:           "BackendTLSPolicy without Backend TLS",
			backendCluster: backendBackendCluster,
			context:        &TranslatorContext{BackendMap: map[types.NamespacedName]*egv1a1.Backend{{Namespace: ns, Name: backendName}: otelBackend}},
			resources: &resource.Resources{
				Backends: []*egv1a1.Backend{otelBackend}, BackendTLSPolicies: []*gwapiv1.BackendTLSPolicy{otelBackendPolicy},
				ReferenceGrants: []*gwapiv1b1.ReferenceGrant{referenceGrant},
			},
			expected: []*ir.DestinationSetting{{
				Name: "test", Protocol: ir.TCP, Endpoints: backendEndpoints,
				AddressType: new(ir.FQDN), Metadata: backendMetadata, TLS: backendPolicyTLS,
			}},
		},
		{
			name:           "no BackendTLSPolicy and no Backend TLS",
			backendCluster: backendBackendCluster,
			context:        &TranslatorContext{BackendMap: map[types.NamespacedName]*egv1a1.Backend{{Namespace: ns, Name: backendName}: otelBackend}},
			resources:      &resource.Resources{Backends: []*egv1a1.Backend{otelBackend}, ReferenceGrants: []*gwapiv1b1.ReferenceGrant{referenceGrant}},
			expected: []*ir.DestinationSetting{{
				Name: "test", Protocol: ir.TCP, Endpoints: backendEndpoints,
				AddressType: new(ir.FQDN), Metadata: backendMetadata,
			}},
		},
		{
			name: "Backend ref without namespace, no TLS, no BackendTLSPolicy",
			backendCluster: egv1a1.BackendCluster{BackendRefs: []egv1a1.BackendRef{{
				BackendObjectReference: gwapiv1.BackendObjectReference{
					Group: new(gwapiv1.Group("gateway.envoyproxy.io")), Kind: new(gwapiv1.Kind("Backend")),
					Name: gwapiv1.ObjectName(backendName),
				},
			}}},
			context:   &TranslatorContext{BackendMap: map[types.NamespacedName]*egv1a1.Backend{{Namespace: ns, Name: backendName}: otelBackend}},
			resources: &resource.Resources{Backends: []*egv1a1.Backend{otelBackend}, ReferenceGrants: []*gwapiv1b1.ReferenceGrant{referenceGrant}},
			expected: []*ir.DestinationSetting{{
				Name: "test", Protocol: ir.TCP, Endpoints: backendEndpoints,
				AddressType: new(ir.FQDN), Metadata: backendMetadata,
			}},
		},
		{
			name:           "BackendTLSPolicy overrides Backend TLS SNI",
			backendCluster: backendBackendCluster,
			context:        &TranslatorContext{BackendMap: map[types.NamespacedName]*egv1a1.Backend{{Namespace: ns, Name: backendName}: otelBackendWithTLS}},
			resources: &resource.Resources{
				Backends: []*egv1a1.Backend{otelBackendWithTLS}, BackendTLSPolicies: []*gwapiv1.BackendTLSPolicy{otelBackendPolicy},
				ReferenceGrants: []*gwapiv1b1.ReferenceGrant{referenceGrant},
			},
			expected: []*ir.DestinationSetting{{
				Name: "test", Protocol: ir.TCP, Endpoints: backendEndpoints,
				AddressType: new(ir.FQDN), Metadata: backendMetadata, TLS: backendPolicyTLS,
			}},
		},
		{
			name:           "BackendTLSPolicy for Service",
			backendCluster: serviceBackendCluster,
			context: &TranslatorContext{
				ServiceMap: map[types.NamespacedName]*corev1.Service{{Namespace: ns, Name: serviceName}: otelService},
				EndpointSliceMap: map[backendServiceKey][]*discoveryv1.EndpointSlice{
					{kind: resource.KindService, namespace: ns, name: serviceName}: {otelEndpointSlice},
				},
			},
			resources: &resource.Resources{
				BackendTLSPolicies: []*gwapiv1.BackendTLSPolicy{otelServicePolicy},
				ReferenceGrants:    []*gwapiv1b1.ReferenceGrant{referenceGrant},
			},
			expected: []*ir.DestinationSetting{{
				Name: "test", Protocol: ir.TCP, Endpoints: serviceEndpoints,
				AddressType: new(ir.IP), Metadata: serviceMetadata, TLS: servicePolicyTLS,
			}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Translate builds this index before processing any backendRef.
			tc.context.BackendTLSPolicyIndex = BuildBackendTLSPolicyIndex(tc.resources.BackendTLSPolicies)
			translator := &Translator{
				TranslatorContext:     tc.context,
				BackendEnabled:        true,
				GatewayControllerName: egv1a1.GatewayControllerName,
			}
			ds, _, err := translator.processBackendRefsForTelemetry("test", tc.backendCluster, ns, tc.resources, envoyProxy, &GatewayContext{})
			if tc.expectedErr != "" {
				require.EqualError(t, err, tc.expectedErr)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.expected, ds)
			}
		})
	}
}

func TestProcessProxyReadyListener(t *testing.T) {
	testCases := []struct {
		name            string
		envoyProxy      *egv1a1.EnvoyProxy
		expectedAddress string
		expectedFamily  egv1a1.IPFamily
	}{
		{
			name:            "nil envoy proxy",
			envoyProxy:      nil,
			expectedAddress: "0.0.0.0",
			expectedFamily:  egv1a1.IPv4,
		},
		{
			name: "ipv4",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{IPFamily: new(egv1a1.IPv4)},
			},
			expectedAddress: "0.0.0.0",
			expectedFamily:  egv1a1.IPv4,
		},
		{
			name: "ipv6",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{IPFamily: new(egv1a1.IPv6)},
			},
			expectedAddress: "::",
			expectedFamily:  egv1a1.IPv6,
		},
		{
			name: "dual stack",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{IPFamily: new(egv1a1.DualStack)},
			},
			expectedAddress: "::",
			expectedFamily:  egv1a1.DualStack,
		},
		{
			name: "prefer dual stack",
			envoyProxy: &egv1a1.EnvoyProxy{
				Spec: egv1a1.EnvoyProxySpec{IPFamily: new(egv1a1.PreferDualStack)},
			},
			expectedAddress: "::",
			expectedFamily:  egv1a1.DualStack,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := &Translator{}
			xdsIR := &ir.Xds{}
			tr.processProxyReadyListener(xdsIR, tc.envoyProxy)
			require.Equal(t, tc.expectedAddress, xdsIR.ReadyListener.Address)
			require.Equal(t, tc.expectedFamily, xdsIR.ReadyListener.IPFamily)
		})
	}
}
