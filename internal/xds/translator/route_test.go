// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"reflect"
	"regexp"
	"testing"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	xdstype "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"github.com/stretchr/testify/require"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/utils/fractionalpercent"
)

func TestBuildRouteTracingSampling(t *testing.T) {
	tests := []struct {
		name               string
		clientSampling     *gwapiv1.Fraction
		wantClientSampling *xdstype.FractionalPercent
	}{
		{
			name: "client sampling configured",
			clientSampling: &gwapiv1.Fraction{
				Numerator:   2,
				Denominator: new(int32(100)),
			},
			wantClientSampling: &xdstype.FractionalPercent{Numerator: 2},
		},
		{
			name: "client sampling defaults to zero",
			wantClientSampling: &xdstype.FractionalPercent{
				Numerator:   0,
				Denominator: xdstype.FractionalPercent_HUNDRED,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			httpRoute := &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					Telemetry: &ir.BackendTelemetry{
						Tracing: &ir.BackendTracing{
							SamplingFraction: &gwapiv1.Fraction{
								Numerator:   1,
								Denominator: new(int32(100)),
							},
							ClientSamplingFraction: tc.clientSampling,
							OverallSamplingFraction: &gwapiv1.Fraction{
								Numerator:   3,
								Denominator: new(int32(100)),
							},
						},
					},
				},
			}

			got, err := buildRouteTracing(httpRoute)
			require.NoError(t, err)
			require.Equal(t, &xdstype.FractionalPercent{Numerator: 1}, got.RandomSampling)
			require.Equal(t, tc.wantClientSampling, got.ClientSampling)
			require.Equal(t, &xdstype.FractionalPercent{Numerator: 3}, got.OverallSampling)
		})
	}
}

func TestBuildRegexRedirectAction(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scheme   *string
		hostname *string
		port     uint32
	}{
		{name: "standalone", port: 80},
		{name: "standalone non-default port", port: 8080},
		{name: "composed", scheme: new("https"), hostname: new("example.com"), port: 8443},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := &ir.HTTPRoute{
				Name:      "regex-redirect",
				PathMatch: &ir.StringMatch{SafeRegex: new(`^/blogs/([0-9]+)$`)},
				Redirect: &ir.Redirect{
					Scheme: tc.scheme, Hostname: tc.hostname, Port: &tc.port, StatusCode: new(int32(302)),
					Path: &ir.ExtendedHTTPPathModifier{RegexMatchReplace: &ir.RegexMatchReplace{
						Pattern: `^/blogs/([0-9]+)$`, Substitution: `/post-\1`,
					}},
				},
			}
			got, err := buildXdsRoute(route, &ir.HTTPListener{}, nil, nil, false)
			require.NoError(t, err)
			require.NoError(t, got.ValidateAll())
			require.Nil(t, got.GetRoute())
			require.NotNil(t, got.GetRedirect())
			redirect := got.GetRedirect()
			if tc.scheme == nil {
				require.Nil(t, redirect.SchemeRewriteSpecifier)
			} else {
				require.Equal(t, *tc.scheme, redirect.GetSchemeRedirect())
			}
			if tc.hostname == nil {
				require.Empty(t, redirect.HostRedirect)
			} else {
				require.Equal(t, *tc.hostname, redirect.HostRedirect)
			}
			if tc.port == 80 {
				require.Zero(t, redirect.PortRedirect)
			} else {
				require.Equal(t, tc.port, redirect.PortRedirect)
			}
			require.Equal(t, routev3.RedirectAction_FOUND, redirect.ResponseCode)
			require.Equal(t, `^/blogs/([0-9]+)$`, redirect.GetRegexRewrite().Pattern.Regex)
			require.Equal(t, `/post-\1`, redirect.GetRegexRewrite().Substitution)
			require.False(t, redirect.StripQuery)
		})
	}
}

func TestBuildHashPolicy(t *testing.T) {
	tests := []struct {
		name      string
		httpRoute *ir.HTTPRoute
		want      []*routev3.RouteAction_HashPolicy
	}{
		{
			name:      "Nil HttpRoute",
			httpRoute: nil,
			want:      nil,
		},
		{
			name:      "Nil LoadBalancer in HttpRoute",
			httpRoute: &ir.HTTPRoute{},
			want:      nil,
		},
		{
			name: "Nil ConsistentHash in LoadBalancer",
			httpRoute: &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
						LoadBalancer: &ir.LoadBalancer{},
					},
				},
			},
			want: nil,
		},
		{
			name: "ConsistentHash with nil SourceIP and Header",
			httpRoute: &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
						LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{}},
					},
				},
			},
			want: nil,
		},
		{
			name: "ConsistentHash with SourceIP set to false",
			httpRoute: &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
						LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{SourceIP: new(false)}},
					},
				},
			},
			want: nil,
		},
		{
			name: "ConsistentHash with SourceIP set to true",
			httpRoute: &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
						LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{SourceIP: new(true)}},
					},
				},
			},
			want: []*routev3.RouteAction_HashPolicy{
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_ConnectionProperties_{
						ConnectionProperties: &routev3.RouteAction_HashPolicy_ConnectionProperties{
							SourceIp: true,
						},
					},
				},
			},
		},
		{
			name: "ConsistentHash with Header",
			httpRoute: &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
						LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{Headers: []*egv1a1.Header{{Name: "name"}}}},
					},
				},
			},
			want: []*routev3.RouteAction_HashPolicy{
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_Header_{
						Header: &routev3.RouteAction_HashPolicy_Header{
							HeaderName: "name",
						},
					},
				},
			},
		},
		{
			name: "ConsistentHash with multiple Headers",
			httpRoute: &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
						LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{Headers: []*egv1a1.Header{
							{Name: "name"},
							{Name: "bazz"},
							{Name: "buzz"},
						}}},
					},
				},
			},
			want: []*routev3.RouteAction_HashPolicy{
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_Header_{
						Header: &routev3.RouteAction_HashPolicy_Header{
							HeaderName: "name",
						},
					},
				},
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_Header_{
						Header: &routev3.RouteAction_HashPolicy_Header{
							HeaderName: "bazz",
						},
					},
				},
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_Header_{
						Header: &routev3.RouteAction_HashPolicy_Header{
							HeaderName: "buzz",
						},
					},
				},
			},
		},
		{
			name: "ConsistentHash with multiple QueryParams",
			httpRoute: &ir.HTTPRoute{
				Traffic: &ir.TrafficFeatures{
					ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
						LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{QueryParams: []*egv1a1.QueryParam{
							{Name: "name"},
							{Name: "bazz"},
							{Name: "buzz"},
						}}},
					},
				},
			},
			want: []*routev3.RouteAction_HashPolicy{
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_QueryParameter_{
						QueryParameter: &routev3.RouteAction_HashPolicy_QueryParameter{
							Name: "name",
						},
					},
				},
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_QueryParameter_{
						QueryParameter: &routev3.RouteAction_HashPolicy_QueryParameter{
							Name: "bazz",
						},
					},
				},
				{
					PolicySpecifier: &routev3.RouteAction_HashPolicy_QueryParameter_{
						QueryParameter: &routev3.RouteAction_HashPolicy_QueryParameter{
							Name: "buzz",
						},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildHashPolicy(tt.httpRoute)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildHashPolicy() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBuildUpgradeConfig(t *testing.T) {
	cases := []struct {
		name           string
		trafficFeature *ir.TrafficFeatures
		expected       []*routev3.RouteAction_UpgradeConfig
	}{
		{
			name:           "default",
			trafficFeature: nil,
			expected:       defaultUpgradeConfig,
		},
		{
			name: "empty",
			trafficFeature: &ir.TrafficFeatures{
				HTTPUpgrade: nil,
			},
			expected: defaultUpgradeConfig,
		},
		{
			name: "request buffer disables default websocket upgrade",
			trafficFeature: &ir.TrafficFeatures{
				RequestBuffer: &ir.RequestBuffer{},
				HTTPUpgrade:   nil,
			},
			expected: nil,
		},
		{
			name: "spdy",
			trafficFeature: &ir.TrafficFeatures{
				HTTPUpgrade: []ir.HTTPUpgradeConfig{{Type: "spdy/3.1"}},
			},
			expected: []*routev3.RouteAction_UpgradeConfig{
				{
					UpgradeType: "spdy/3.1",
				},
			},
		},
		{
			name: "spdy-websocket",
			trafficFeature: &ir.TrafficFeatures{
				HTTPUpgrade: []ir.HTTPUpgradeConfig{
					{Type: "spdy/3.1"},
					{Type: "websocket"},
				},
			},
			expected: []*routev3.RouteAction_UpgradeConfig{
				{
					UpgradeType: "spdy/3.1",
				},
				{
					UpgradeType: "websocket",
				},
			},
		},
		{
			name: "websocket-spdy",
			trafficFeature: &ir.TrafficFeatures{
				HTTPUpgrade: []ir.HTTPUpgradeConfig{
					{Type: "websocket"},
					{Type: "spdy/3.1"},
				},
			},
			expected: []*routev3.RouteAction_UpgradeConfig{
				{
					UpgradeType: "websocket",
				},
				{
					UpgradeType: "spdy/3.1",
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildUpgradeConfig(tc.trafficFeature)
			if !reflect.DeepEqual(got, tc.expected) {
				t.Errorf("buildUpgradeConfig() got = %v, want %v", got, tc.expected)
			}
		})
	}
}

func TestBuildXdsPrefixMatchReplace(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		path   string
		want   string
	}{
		{name: "exact prefix", prefix: "/foo", path: "/foo", want: "/"},
		{name: "prefix with trailing slash", prefix: "/foo/", path: "/foo", want: "/"},
		{name: "request with trailing slash", prefix: "/foo/", path: "/foo/", want: "/"},
		{name: "subpath", prefix: "/foo", path: "/foo/bar", want: "/bar"},
		{name: "subpath with trailing slash prefix", prefix: "/foo/", path: "/foo/bar", want: "/bar"},
		{name: "repeated slashes", prefix: "/foo/", path: "/foo///bar", want: "/bar"},
		{name: "regex metacharacters", prefix: "/foo.bar/", path: "/foo.bar", want: "/"},
		{name: "literal metacharacters", prefix: "/foo.bar/", path: "/fooXbar", want: "/fooXbar"},
		{name: "root", prefix: "/", path: "/", want: "/"},
		{name: "root subpath", prefix: "/", path: "/bar", want: "/bar"},
		{name: "root repeated slashes", prefix: "/", path: "///bar", want: "/bar"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, replacement := range []string{"", "/"} {
				t.Run("replacement="+replacement, func(t *testing.T) {
					pathMatch := &ir.StringMatch{Prefix: new(tt.prefix)}
					pathModifier := ir.HTTPPathModifier{PrefixMatchReplace: new(replacement)}
					route := &ir.HTTPRoute{
						PathMatch:   pathMatch,
						Destination: &ir.RouteDestination{Name: "backend"},
						Redirect:    &ir.Redirect{Path: &pathModifier},
					}
					urlRewrite := &ir.URLRewrite{
						Path: &ir.ExtendedHTTPPathModifier{HTTPPathModifier: pathModifier},
					}

					redirect := buildXdsRedirectAction(route).GetRegexRewrite()
					rewrite := buildXdsURLRewriteAction(route, urlRewrite, pathMatch, nil).GetRegexRewrite()
					require.NotNil(t, redirect)
					require.NotNil(t, rewrite)
					require.Equal(t, redirect, rewrite)
					pattern, err := regexp.Compile(rewrite.GetPattern().GetRegex())
					require.NoError(t, err)
					require.Equal(t, tt.want, pattern.ReplaceAllString(tt.path, rewrite.GetSubstitution()))
				})
			}
		})
	}
}

func TestBuildXdsURLRewriteAction_AppendXForwardedHost(t *testing.T) {
	baseRoute := &ir.HTTPRoute{
		Name: "test-route",
		Destination: &ir.RouteDestination{
			Name: "test-dest",
			Settings: []*ir.DestinationSetting{
				{
					Endpoints: []*ir.DestinationEndpoint{
						{Host: "1.2.3.4", Port: 8080},
					},
				},
			},
		},
	}

	tests := []struct {
		name                     string
		appendXForwardedHost     *bool
		wantAppendXForwardedHost bool
	}{
		{
			name:                     "nil defaults to true",
			appendXForwardedHost:     nil,
			wantAppendXForwardedHost: true,
		},
		{
			name:                     "explicit true",
			appendXForwardedHost:     new(true),
			wantAppendXForwardedHost: true,
		},
		{
			name:                     "explicit false",
			appendXForwardedHost:     new(false),
			wantAppendXForwardedHost: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			urlRewrite := &ir.URLRewrite{
				Host: &ir.HTTPHostModifier{
					Name: new("rewritten.example.com"),
				},
				AppendXForwardedHost: tt.appendXForwardedHost,
			}
			got := buildXdsURLRewriteAction(baseRoute, urlRewrite, nil, nil)
			if got.AppendXForwardedHost != tt.wantAppendXForwardedHost {
				t.Errorf("AppendXForwardedHost = %v, want %v", got.AppendXForwardedHost, tt.wantAppendXForwardedHost)
			}
		})
	}
}

func TestBuildXdsURLRewriteAction_PathRegexHostRewrite(t *testing.T) {
	baseRoute := &ir.HTTPRoute{
		Name: "test-route",
		Destination: &ir.RouteDestination{
			Name: "test-dest",
			Settings: []*ir.DestinationSetting{
				{
					Endpoints: []*ir.DestinationEndpoint{
						{Host: "1.2.3.4", Port: 8080},
					},
				},
			},
		},
	}

	tests := []struct {
		name                     string
		appendXForwardedHost     *bool
		wantAppendXForwardedHost bool
	}{
		{
			name:                     "nil defaults to true",
			appendXForwardedHost:     nil,
			wantAppendXForwardedHost: true,
		},
		{
			name:                     "explicit false",
			appendXForwardedHost:     new(false),
			wantAppendXForwardedHost: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			urlRewrite := &ir.URLRewrite{
				Host: &ir.HTTPHostModifier{
					PathRegex: &ir.RegexMatchReplace{
						Pattern:      "^/node/([0-9]+)/api.*",
						Substitution: "backend-\\1.service.namespace.svc.cluster.local",
					},
				},
				AppendXForwardedHost: tt.appendXForwardedHost,
			}
			got := buildXdsURLRewriteAction(baseRoute, urlRewrite, nil, nil)
			if got.AppendXForwardedHost != tt.wantAppendXForwardedHost {
				t.Errorf("AppendXForwardedHost = %v, want %v", got.AppendXForwardedHost, tt.wantAppendXForwardedHost)
			}
			if got.GetHostRewritePathRegex().GetPattern().GetRegex() != "^/node/([0-9]+)/api.*" {
				t.Errorf("HostRewritePathRegex pattern = %v, want %v", got.GetHostRewritePathRegex().GetPattern().GetRegex(), "^/node/([0-9]+)/api.*")
			}
			if got.GetHostRewritePathRegex().GetSubstitution() != "backend-\\1.service.namespace.svc.cluster.local" {
				t.Errorf("HostRewritePathRegex substitution = %v, want %v", got.GetHostRewritePathRegex().GetSubstitution(), "backend-\\1.service.namespace.svc.cluster.local")
			}
		})
	}
}

func TestBuildXdsRequestMirrorPolicies(t *testing.T) {
	tests := []struct {
		name           string
		mirrorPolicies []*ir.MirrorPolicy
		expected       []*routev3.RouteAction_RequestMirrorPolicy
	}{
		{
			name: "mirror policy without host rewrite",
			mirrorPolicies: []*ir.MirrorPolicy{
				{
					Destination: &ir.RouteDestination{
						Name: "mirror-cluster-1",
					},
					Percentage: new(float32(100)),
				},
			},
			expected: []*routev3.RouteAction_RequestMirrorPolicy{
				{
					Cluster:                       "mirror-cluster-1",
					DisableShadowHostSuffixAppend: true,
					RuntimeFraction: &corev3.RuntimeFractionalPercent{
						DefaultValue: fractionalpercent.FromFloat32(100),
					},
				},
			},
		},
		{
			name: "mirror policy with host rewrite literal",
			mirrorPolicies: []*ir.MirrorPolicy{
				{
					Destination: &ir.RouteDestination{
						Name: "mirror-cluster-2",
					},
					HostRewrite: new("mirror.example.internal"),
				},
			},
			expected: []*routev3.RouteAction_RequestMirrorPolicy{
				{
					Cluster:            "mirror-cluster-2",
					HostRewriteLiteral: "mirror.example.internal",
					RuntimeFraction: &corev3.RuntimeFractionalPercent{
						DefaultValue: fractionalpercent.FromIn32(100),
					},
				},
			},
		},
		{
			name: "mirror policy with percentage and host rewrite",
			mirrorPolicies: []*ir.MirrorPolicy{
				{
					Destination: &ir.RouteDestination{
						Name: "mirror-cluster-3",
					},
					Percentage:  new(float32(50)),
					HostRewrite: new("mirror.example.internal"),
				},
			},
			expected: []*routev3.RouteAction_RequestMirrorPolicy{
				{
					Cluster:            "mirror-cluster-3",
					HostRewriteLiteral: "mirror.example.internal",
					RuntimeFraction: &corev3.RuntimeFractionalPercent{
						DefaultValue: fractionalpercent.FromFloat32(50),
					},
				},
			},
		},
		{
			name: "multiple mirror policies with mixed host rewrites",
			mirrorPolicies: []*ir.MirrorPolicy{
				{
					Destination: &ir.RouteDestination{
						Name: "mirror-cluster-with-rewrite",
					},
					HostRewrite: new("rewritten.example.com"),
				},
				{
					Destination: &ir.RouteDestination{
						Name: "mirror-cluster-without-rewrite",
					},
				},
			},
			expected: []*routev3.RouteAction_RequestMirrorPolicy{
				{
					Cluster:            "mirror-cluster-with-rewrite",
					HostRewriteLiteral: "rewritten.example.com",
					RuntimeFraction: &corev3.RuntimeFractionalPercent{
						DefaultValue: fractionalpercent.FromIn32(100),
					},
				},
				{
					Cluster:                       "mirror-cluster-without-rewrite",
					DisableShadowHostSuffixAppend: true,
					RuntimeFraction: &corev3.RuntimeFractionalPercent{
						DefaultValue: fractionalpercent.FromIn32(100),
					},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := buildXdsRequestMirrorPolicies(tc.mirrorPolicies)
			require.Equal(t, tc.expected, actual)
		})
	}
}
