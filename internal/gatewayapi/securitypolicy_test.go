// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestBuildCORSOriginRegexes(t *testing.T) {
	tr := &Translator{}

	tests := []struct {
		name        string
		originRegex string
		wantError   string
	}{
		{
			name:        "regex is preserved",
			originRegex: `https://preview-[0-9]+\.example\.com(:8443)?`,
		},
		{
			name:        "broad regex that does not match the wildcard is preserved",
			originRegex: "https?://.*",
		},
		{
			name:        "invalid regex",
			originRegex: "[",
			wantError:   `regex "[" is invalid`,
		},
		{
			name:        "regex matching any host allows all origins",
			originRegex: `[^/]+`,
			wantError:   `origin regular expression "[^/]+" must not match "*", use allowOrigins with value "*" to allow all origins`,
		},
		{
			name:        "regex matching anything allows all origins",
			originRegex: ".*",
			wantError:   `origin regular expression ".*" must not match "*", use allowOrigins with value "*" to allow all origins`,
		},
		{
			name:        "escaped wildcard allows all origins",
			originRegex: `\*`,
			wantError:   `origin regular expression "\\*" must not match "*", use allowOrigins with value "*" to allow all origins`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tr.buildCORS(&egv1a1.CORS{
				AllowOriginRegexes: []egv1a1.CORSOriginRegex{egv1a1.CORSOriginRegex(tt.originRegex)},
			})
			if tt.wantError != "" {
				require.ErrorContains(t, err, tt.wantError)
				require.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []*ir.StringMatch{{SafeRegex: &tt.originRegex}}, got.AllowOrigins)
		})
	}
}

func Test_wildcard2regex(t *testing.T) {
	tests := []struct {
		name     string
		wildcard string
		origin   string
		want     int
	}{
		{
			name:     "test1",
			wildcard: "http://*.example.com",
			origin:   "http://foo.example.com",
			want:     1,
		},
		{
			name:     "test2",
			wildcard: "http://*.example.com",
			origin:   "http://foo.bar.example.com",
			want:     1,
		},
		{
			name:     "test3",
			wildcard: "http://*.example.com",
			origin:   "http://foo.bar.com",
			want:     0,
		},
		{
			name:     "test4",
			wildcard: "http://*.example.com",
			origin:   "https://foo.example.com",
			want:     0,
		},
		{
			name:     "test5",
			wildcard: "http://*.example.com:8080",
			origin:   "http://foo.example.com:8080",
			want:     1,
		},
		{
			name:     "test6",
			wildcard: "http://*.example.com:8080",
			origin:   "http://foo.bar.example.com:8080",
			want:     1,
		},
		{
			name:     "test7",
			wildcard: "http://*.example.com:8080",
			origin:   "http://foo.example.com",
			want:     0,
		},
		{
			name:     "test8",
			wildcard: "http://*",
			origin:   "http://foo.example.com",
			want:     1,
		},
		{
			name:     "test9",
			wildcard: "http://*",
			origin:   "https://foo.example.com",
			want:     0,
		},
		{
			name:     "test10",
			wildcard: "*",
			origin:   "http://foo.example.com",
			want:     1,
		},
		{
			// A scheme containing '+' (valid per RFC 3986, e.g. "git+ssh") must be
			// matched literally and not treated as a regex quantifier.
			name:     "scheme with plus and wildcard host matches",
			wildcard: "git+ssh://*.example.com",
			origin:   "git+ssh://foo.example.com",
			want:     1,
		},
		{
			name:     "scheme with plus does not match quantifier expansion",
			wildcard: "git+ssh://*.example.com",
			origin:   "gitssh://foo.example.com",
			want:     0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			regexStr := wildcard2regex(tt.wildcard)
			regex, err := regexp.Compile(regexStr)
			require.NoError(t, err)
			finds := regex.FindAllString(tt.origin, -1)
			assert.Lenf(t, finds, tt.want, "wildcard2regex(%v)", tt.wildcard)
		})
	}
}

func Test_extractRedirectPath(t *testing.T) {
	tests := []struct {
		name        string
		redirectURL string
		want        string
		wantErr     bool
	}{
		{
			name:        "header value syntax",
			redirectURL: "%REQ(x-forwarded-proto)%://%REQ(:authority)%/petstore/oauth2/callback",
			want:        "/petstore/oauth2/callback",
			wantErr:     false,
		},
		{
			name:        "without header value syntax",
			redirectURL: "https://www.example.com/petstore/oauth2/callback",
			want:        "/petstore/oauth2/callback",
			wantErr:     false,
		},
		{
			name:        "with port",
			redirectURL: "https://www.example.com:9080/petstore/oauth2/callback",
			want:        "/petstore/oauth2/callback",
			wantErr:     false,
		},
		{
			name:        "with query",
			redirectURL: "https://www.example.com/petstore/oauth2/callback?external=true",
			want:        "/petstore/oauth2/callback",
			wantErr:     false,
		},
		{
			name:        "with query and header value syntax",
			redirectURL: "%REQ(x-forwarded-proto)%://%REQ(:authority)%/petstore/oauth2/callback?a=1&b=2",
			want:        "/petstore/oauth2/callback",
			wantErr:     false,
		},
		{
			name:        "with fragment",
			redirectURL: "https://www.example.com/petstore/oauth2/callback#section",
			want:        "/petstore/oauth2/callback",
			wantErr:     false,
		},
		{
			name:        "query without path",
			redirectURL: "https://www.example.com/?external=true",
			want:        "",
			wantErr:     true,
		},
		{
			name:        "without path",
			redirectURL: "https://www.example.com/",
			want:        "",
			wantErr:     true,
		},
		{
			name:        "without path",
			redirectURL: "https://www.example.com",
			want:        "",
			wantErr:     true,
		},
		{
			name:        "without scheme",
			redirectURL: "://www.example.com",
			want:        "",
			wantErr:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractRedirectPath(tt.redirectURL)
			if (err != nil) != tt.wantErr {
				t.Errorf("extractRedirectPath() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err == nil {
				assert.Equalf(t, tt.want, got, "extractRedirectPath(%v)", tt.redirectURL)
			}
		})
	}
}

func Test_validatePostLogoutRedirectURI(t *testing.T) {
	tests := []struct {
		name    string
		uri     string
		wantErr bool
	}{
		{
			name: "https",
			uri:  "https://www.example.com/loggedout",
		},
		{
			name: "http",
			uri:  "http://www.example.com/",
		},
		{
			name: "with port",
			uri:  "https://www.example.com:9080/loggedout",
		},
		{
			name: "header value syntax",
			uri:  "%REQ(x-forwarded-proto)%://%REQ(:authority)%/loggedout",
		},
		{
			// Unlike extractRedirectPath, the header is not restricted to x-forwarded-proto.
			name: "any request header as scheme",
			uri:  "%REQ(x-scheme)%://www.example.com/loggedout",
		},
		{
			name: "pseudo header as scheme",
			uri:  "%REQ(:scheme)%://www.example.com/loggedout",
		},
		{
			// Envoy rejects the whole config on a malformed command operator, so these must
			// not reach the xDS translation.
			name:    "empty command operator as scheme",
			uri:     "%%://www.example.com/loggedout",
			wantErr: true,
		},
		{
			name:    "unknown command operator as scheme",
			uri:     "%BOGUS%://www.example.com/loggedout",
			wantErr: true,
		},
		{
			name:    "request command operator without header",
			uri:     "%REQ()%://www.example.com/loggedout",
			wantErr: true,
		},
		{
			name:    "request command operator missing parentheses",
			uri:     "%REQ%://www.example.com/loggedout",
			wantErr: true,
		},
		{
			name:    "request command operator unterminated",
			uri:     "%REQ(x-scheme://www.example.com/loggedout",
			wantErr: true,
		},
		{
			name: "command operators in host and path",
			uri:  "%REQ(x-forwarded-proto)%://%REQ(:authority)%/%REQ(x-tenant)%/loggedout",
		},
		{
			name: "alternate header command operator",
			uri:  "https://%REQ(x-a?x-b)%/loggedout",
		},
		{
			name: "escaped literal percent",
			uri:  "https://www.example.com/logged%%20out",
		},
		{
			// Envoy only knows %REQ()% here; any other operator would fail filter creation
			// and NACK the whole configuration.
			name:    "unsupported command operator in path",
			uri:     "https://www.example.com/%BOGUS%",
			wantErr: true,
		},
		{
			name:    "unsupported command operator in host",
			uri:     "https://%DOWNSTREAM_LOCAL_ADDRESS%/loggedout",
			wantErr: true,
		},
		{
			name:    "unterminated command operator in path",
			uri:     "https://www.example.com/%REQ(x-tenant)",
			wantErr: true,
		},
		{
			name:    "unpaired percent in path",
			uri:     "https://www.example.com/logged%20out",
			wantErr: true,
		},
		{
			// The provider redirects to the host root, which is a valid post logout landing page.
			name: "without path",
			uri:  "https://www.example.com/",
		},
		{
			name: "without trailing slash",
			uri:  "https://www.example.com",
		},
		{
			// URI schemes are case-insensitive, and Envoy passes the value through as-is.
			name: "uppercase scheme",
			uri:  "HTTPS://www.example.com/loggedout",
		},
		{
			name: "truncated header command operator",
			uri:  "https://%REQ(x-tenant):32%/loggedout",
		},
		{
			name:    "truncated header command operator with non-numeric length",
			uri:     "https://%REQ(x-tenant):abc%/loggedout",
			wantErr: true,
		},
		{
			// The provider would have nowhere to redirect to.
			name:    "without host",
			uri:     "https://",
			wantErr: true,
		},
		{
			name:    "without host but with path",
			uri:     "https:///loggedout",
			wantErr: true,
		},
		{
			name:    "relative path",
			uri:     "/loggedout",
			wantErr: true,
		},
		{
			name:    "without scheme",
			uri:     "www.example.com/loggedout",
			wantErr: true,
		},
		{
			name:    "empty scheme",
			uri:     "://www.example.com/loggedout",
			wantErr: true,
		},
		{
			name:    "unsupported scheme",
			uri:     "htttps://www.example.com/loggedout",
			wantErr: true,
		},
		{
			name:    "empty",
			uri:     "",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePostLogoutRedirectURI(tt.uri)
			if tt.wantErr {
				require.Errorf(t, err, "validatePostLogoutRedirectURI(%v)", tt.uri)
				return
			}
			require.NoErrorf(t, err, "validatePostLogoutRedirectURI(%v)", tt.uri)
		})
	}
}

func Test_JWTProvider(t *testing.T) {
	tests := []struct {
		name      string
		Providers []egv1a1.JWTProvider
		wantError bool
	}{
		{
			name: "valid security policy with URI issuer",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
		},
		{
			name: "valid security policy with Email issuer",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
		},
		{
			name: "valid security policy with non URI/Email Issuer",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "foo.bar.local",
					Audiences: []string{"foo.bar.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
		},
		{
			name: "valid security policy with jwtClaimToHeader",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ClaimToHeaders: []egv1a1.ClaimToHeader{
						{
							Header: "test",
							Claim:  "test",
						},
					},
				},
			},
		},

		{
			name: "unqualified authentication provider name",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "unqualified_...",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
			wantError: true,
		},
		{
			name: "unspecified provider name",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
			wantError: true,
		},

		{
			name: "non unique provider names",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "unique",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
				{
					Name:      "non-unique",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
				{
					Name:      "non-unique",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
			wantError: true,
		},

		{
			name: "invalid issuer uri",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "http://invalid url.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "http://www.test.local",
					},
				},
			},
			wantError: true,
		},
		{
			name: "inivalid issuer email",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@!123...",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
			wantError: true,
		},
		{
			name: "invalid remote jwks uri",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "http://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "invalid/local",
					},
				},
			},
			wantError: true,
		},
		{
			name: "unspecified remote jwks uri",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "",
					},
				},
			},
			wantError: true,
		},
		{
			name: "unspecified jwtClaimToHeader headerName",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ClaimToHeaders: []egv1a1.ClaimToHeader{
						{
							Header: "",
							Claim:  "test",
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "unspecified jwtClaimToHeader claimName",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ClaimToHeaders: []egv1a1.ClaimToHeader{
						{
							Header: "test",
							Claim:  "",
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "valid security policy with jwtClaimToHeader claimPath",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ClaimToHeaders: []egv1a1.ClaimToHeader{
						{
							Header:    "X-Tenant-Name",
							ClaimPath: []string{"https://auth.sitecorecloud.io/claims/tenant_name"},
						},
					},
				},
			},
		},
		{
			name: "jwtClaimToHeader with both claim and claimPath set",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ClaimToHeaders: []egv1a1.ClaimToHeader{
						{
							Header:    "test",
							Claim:     "test",
							ClaimPath: []string{"test"},
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "jwtClaimToHeader with neither claim nor claimPath set",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "test@test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ClaimToHeaders: []egv1a1.ClaimToHeader{
						{
							Header: "test",
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "unspecified issuer",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
			wantError: false,
		},
		{
			name: "unspecified audiences",
			Providers: []egv1a1.JWTProvider{
				{
					Name:   "test",
					Issuer: "https://www.test.local",
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
				},
			},
			wantError: false,
		},
		{
			name: "with both remoteJWKS and localJWKS",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					LocalJWKS: &egv1a1.LocalJWKS{
						Inline: new("{}"),
					},
				},
			},
			wantError: true,
		},
		{
			name: "without remoteJWKS or localJWKS",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
				},
			},
			wantError: true,
		},
		{
			name: "localJWKS type without correct value",
			Providers: []egv1a1.JWTProvider{
				{
					Name:      "test",
					Issuer:    "https://www.test.local",
					Audiences: []string{"test.local"},
					LocalJWKS: &egv1a1.LocalJWKS{
						Type:   new(egv1a1.LocalJWKSTypeValueRef),
						Inline: new("{}"),
					},
				},
			},
			wantError: true,
		},
		{
			name: "sanitize with cookie extraction",
			Providers: []egv1a1.JWTProvider{
				{
					Name:   "test",
					Issuer: "https://www.test.local",
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ExtractFrom: &egv1a1.JWTExtractor{
						Cookies: []string{"session"},
					},
					Sanitize: new(true),
				},
			},
			wantError: true,
		},
		{
			name: "sanitize with header extraction",
			Providers: []egv1a1.JWTProvider{
				{
					Name:   "test",
					Issuer: "https://www.test.local",
					RemoteJWKS: &egv1a1.RemoteJWKS{
						URI: "https://test.local/jwt/public-key/jwks.json",
					},
					ExtractFrom: &egv1a1.JWTExtractor{
						Headers: []egv1a1.JWTHeaderExtractor{{Name: "Authorization", ValuePrefix: new("Bearer ")}},
					},
					Sanitize: new(true),
				},
			},
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateJWTProvider(tt.Providers)
			if (err != nil) != tt.wantError {
				t.Errorf("validateJWTProvider() error = %v, wantErr %v", err, tt.wantError)
				return
			}
		})
	}
}

func TestBuildLocalJWKSValueRefFallback(t *testing.T) {
	policy := &egv1a1.SecurityPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "policy"}}
	localJWKS := &egv1a1.LocalJWKS{
		Type:     new(egv1a1.LocalJWKSTypeValueRef),
		ValueRef: &gwapiv1.LocalObjectReference{Kind: "ConfigMap", Name: "jwks"},
	}
	translatorFor := func(data map[string]string) *Translator {
		return &Translator{
			TranslatorContext: &TranslatorContext{
				ConfigMapMap: map[types.NamespacedName]*corev1.ConfigMap{
					{Namespace: "default", Name: "jwks"}: {
						ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "jwks"},
						Data:       data,
					},
				},
			},
		}
	}

	t.Run("jwks key", func(t *testing.T) {
		tr := translatorFor(map[string]string{"a": "a-value", JWKSConfigMapKey: "jwks-value"})
		jwks, err := tr.buildLocalJWKS(policy, localJWKS)
		require.NoError(t, err)
		require.Equal(t, "jwks-value", jwks)
	})

	t.Run("first key in sorted order", func(t *testing.T) {
		tr := translatorFor(map[string]string{"c": "c-value", "a": "a-value", "b": "b-value"})
		// Map iteration order is random, so repeat to catch a fallback that depends on it.
		for range 20 {
			jwks, err := tr.buildLocalJWKS(policy, localJWKS)
			require.NoError(t, err)
			require.Equal(t, "a-value", jwks)
		}
	})
}

func Test_APIKeyAuth(t *testing.T) {
	tests := []struct {
		name       string
		APIKeyAuth egv1a1.APIKeyAuth
		wantError  bool
	}{
		{
			name: "only one of header, query or cookie is supposed to be specified",
			APIKeyAuth: egv1a1.APIKeyAuth{
				ExtractFrom: []*egv1a1.ExtractFrom{
					{
						Headers: []string{"header"},
						Params:  []string{"param"},
					},
				},
			},
			wantError: true,
		},
		{
			name: "only one of header, query or cookie is supposed to be specified",
			APIKeyAuth: egv1a1.APIKeyAuth{
				ExtractFrom: []*egv1a1.ExtractFrom{
					{
						Headers: []string{"header"},
						Cookies: []string{"cookie"},
					},
				},
			},
			wantError: true,
		},
		{
			name: "only one of header, query or cookie is supposed to be specified",
			APIKeyAuth: egv1a1.APIKeyAuth{
				ExtractFrom: []*egv1a1.ExtractFrom{
					{
						Params:  []string{"param"},
						Cookies: []string{"cookie"},
					},
				},
			},
			wantError: true,
		},
		{
			name: "only one of header, query or cookie is supposed to be specified",
			APIKeyAuth: egv1a1.APIKeyAuth{
				ExtractFrom: []*egv1a1.ExtractFrom{
					{
						Headers: []string{"header"},
						Params:  []string{"param"},
						Cookies: []string{"cookie"},
					},
				},
			},
			wantError: true,
		},
		{
			name: "valid APIKeyAuth",
			APIKeyAuth: egv1a1.APIKeyAuth{
				ExtractFrom: []*egv1a1.ExtractFrom{
					{
						Headers: []string{"header"},
					},
				},
			},
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAPIKeyAuth(&tt.APIKeyAuth)
			if (err != nil) != tt.wantError {
				t.Errorf("validateAPIKeyAuth() error = %v, wantErr %v", err, tt.wantError)
				return
			}
		})
	}
}

func Test_buildAPIKeyAuthSortsCredentials(t *testing.T) {
	policy := &egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "policy",
			Namespace: "default",
		},
		Spec: egv1a1.SecurityPolicySpec{
			APIKeyAuth: &egv1a1.APIKeyAuth{
				CredentialRefs: []gwapiv1.SecretObjectReference{
					{
						Name: "api-keys",
					},
				},
			},
		},
	}
	resources := &resource.Resources{}
	translator := &Translator{
		TranslatorContext: &TranslatorContext{
			SecretMap: map[types.NamespacedName]*corev1.Secret{
				{Namespace: "default", Name: "api-keys"}: {
					ObjectMeta: metav1.ObjectMeta{
						Name:      "api-keys",
						Namespace: "default",
					},
					Data: map[string][]byte{
						"grafana":    []byte("grafana-key"),
						"azure":      []byte("azure-key"),
						"databricks": []byte("databricks-key"),
					},
				},
			},
		},
	}

	apiKeyAuth, err := translator.buildAPIKeyAuth(policy, &securityPolicyOwners{}, resources)
	require.NoError(t, err)
	require.Len(t, apiKeyAuth.Credentials, 3)
	assert.Equal(t, []ir.APIKeyCredential{
		{Client: []byte("azure"), Key: []byte("azure-key")},
		{Client: []byte("databricks"), Key: []byte("databricks-key")},
		{Client: []byte("grafana"), Key: []byte("grafana-key")},
	}, apiKeyAuth.Credentials)
}

func Test_OIDC_PassThroughAuthHeader(t *testing.T) {
	tests := []struct {
		name      string
		OIDC      egv1a1.OIDC
		JWT       *egv1a1.JWT
		wantError bool
	}{
		{
			name: "oidc and jwt with PassThroughAuthHeader configured",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
			},
			JWT: &egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					{
						Name: "test",
					},
				},
			},
			wantError: false,
		},
		{
			name: "jwt configured to read a non-standard header is ok",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
			},
			JWT: &egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					{
						Name: "test",
						ExtractFrom: &egv1a1.JWTExtractor{
							Headers: []egv1a1.JWTHeaderExtractor{{Name: "SomeHeader", ValuePrefix: ToPointer("Bearer ")}},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "jwt configured to read a non-standard header without valuePrefix is ok",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
			},
			JWT: &egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					{
						Name: "test",
						ExtractFrom: &egv1a1.JWTExtractor{
							Headers: []egv1a1.JWTHeaderExtractor{{Name: "SomeHeader", ValuePrefix: nil}},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "oidc with PassThroughAuthHeader configured requires jwt configured too",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
			},
			JWT:       nil,
			wantError: true,
		},
		{
			name: "jwt configured to read cookie only is not ok",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
			},
			JWT: &egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					{
						Name: "test",
						ExtractFrom: &egv1a1.JWTExtractor{
							Cookies: []string{"SomeCookie"},
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "jwt configured with multiple providers is ok",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
			},
			JWT: &(egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					{
						Name: "test",
						ExtractFrom: &egv1a1.JWTExtractor{
							Headers: []egv1a1.JWTHeaderExtractor{{Name: "Blah"}},
						},
					},
					{
						Name: "test2",
						ExtractFrom: &egv1a1.JWTExtractor{
							Cookies: []string{"SomeCookie"},
						},
					},
				},
			}),
			wantError: false,
		},
		{
			name: "forwardIDToken on a header not used by any JWT provider is ok",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
				ForwardIDToken:        &egv1a1.OIDCTokenForwarding{Header: "X-Id-Token"},
			},
			JWT: &egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					{
						Name: "test",
						ExtractFrom: &egv1a1.JWTExtractor{
							Headers: []egv1a1.JWTHeaderExtractor{{Name: "X-Jwt"}},
						},
					},
				},
			},
			wantError: false,
		},
		{
			name: "forwardIDToken on a custom JWT extractFrom header is rejected",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
				ForwardIDToken:        &egv1a1.OIDCTokenForwarding{Header: "X-Jwt"},
			},
			JWT: &egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					{
						Name: "test",
						ExtractFrom: &egv1a1.JWTExtractor{
							// Case-insensitive collision with the forwardIDToken header.
							Headers: []egv1a1.JWTHeaderExtractor{{Name: "x-jwt"}},
						},
					},
				},
			},
			wantError: true,
		},
		{
			name: "forwardIDToken on Authorization is rejected when a JWT provider defaults to it",
			OIDC: egv1a1.OIDC{
				PassThroughAuthHeader: ToPointer(true),
				ForwardIDToken:        &egv1a1.OIDCTokenForwarding{Header: "authorization"},
			},
			JWT: &egv1a1.JWT{
				Providers: []egv1a1.JWTProvider{
					// No ExtractFrom -> defaults to the Authorization header.
					{Name: "test"},
				},
			},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			securityPolicy := egv1a1.SecurityPolicy{
				Spec: egv1a1.SecurityPolicySpec{
					OIDC: &tt.OIDC,
					JWT:  tt.JWT,
				},
			}
			err := validateSecurityPolicy(&securityPolicy)
			if (err != nil) != tt.wantError {
				t.Errorf("validateSecurityPolicy() error = %v, wantErr %v", err, tt.wantError)
				return
			}
		})
	}
}

func TestBuildAuthorizationJWTProvider(t *testing.T) {
	jwtWith := func(names ...string) *egv1a1.JWT {
		providers := make([]egv1a1.JWTProvider, 0, len(names))
		for _, name := range names {
			providers = append(providers, egv1a1.JWTProvider{Name: name})
		}
		return &egv1a1.JWT{Providers: providers}
	}
	authorizationWith := func(providers ...string) *egv1a1.Authorization {
		rules := make([]egv1a1.AuthorizationRule, 0, len(providers))
		for _, provider := range providers {
			rules = append(rules, egv1a1.AuthorizationRule{
				Action:    egv1a1.AuthorizationActionAllow,
				Principal: &egv1a1.Principal{JWT: &egv1a1.JWTPrincipal{Provider: provider}},
			})
		}
		return &egv1a1.Authorization{Rules: rules}
	}

	tests := []struct {
		name          string
		jwt           *egv1a1.JWT
		authorization *egv1a1.Authorization
		wantError     bool
	}{
		{
			name:          "provider defined in the same policy",
			jwt:           jwtWith("example"),
			authorization: authorizationWith("example"),
		},
		{
			name:          "no authorization rules",
			jwt:           jwtWith("example"),
			authorization: &egv1a1.Authorization{},
		},
		{
			name: "principal without a jwt is ignored",
			authorization: &egv1a1.Authorization{
				Rules: []egv1a1.AuthorizationRule{
					{
						Action:    egv1a1.AuthorizationActionAllow,
						Principal: &egv1a1.Principal{ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"}},
					},
				},
			},
		},
		{
			name:          "unknown provider",
			jwt:           jwtWith("example"),
			authorization: authorizationWith("does-not-exist"),
			wantError:     true,
		},
		{
			name:          "no jwt providers at all",
			authorization: authorizationWith("example"),
			wantError:     true,
		},
		{
			name:          "one known and one unknown provider",
			jwt:           jwtWith("example"),
			authorization: authorizationWith("example", "does-not-exist"),
			wantError:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := &egv1a1.SecurityPolicy{
				Spec: egv1a1.SecurityPolicySpec{
					JWT:           tt.jwt,
					Authorization: tt.authorization,
				},
			}

			translator := &Translator{}
			_, err := translator.buildAuthorization(policy, &securityPolicyOwners{})
			require.Equal(t, tt.wantError, err != nil, "buildAuthorization() error = %v", err)
		})
	}
}

// Test_OIDC_PostLogoutRedirect_Merge checks how a route's postLogoutRedirect combines with the
// parent's. The field has a replace patch strategy, so under StrategicMerge the route's block
// replaces the parent's. Under JSONMerge the keys merge, so the parent's uri and the route's
// disabled: true both survive and the merged policy must be rejected.
func Test_OIDC_PostLogoutRedirect_Merge(t *testing.T) {
	const parentURI = "https://www.example.com/loggedout"
	policyWith := func(mergeType *egv1a1.MergeType, plr *egv1a1.OIDCPostLogoutRedirect) *egv1a1.SecurityPolicy {
		return &egv1a1.SecurityPolicy{
			Spec: egv1a1.SecurityPolicySpec{
				MergeType: mergeType,
				OIDC:      &egv1a1.OIDC{PostLogoutRedirect: plr},
			},
		}
	}
	parentWithURI := func() *egv1a1.SecurityPolicy {
		return policyWith(nil, &egv1a1.OIDCPostLogoutRedirect{URI: ToPointer(parentURI)})
	}
	strategicMerge := egv1a1.StrategicMerge
	jsonMerge := egv1a1.JSONMerge

	t.Run("StrategicMerge route disabled replaces parent uri", func(t *testing.T) {
		route := policyWith(&strategicMerge, &egv1a1.OIDCPostLogoutRedirect{Disabled: ToPointer(true)})
		merged, _, err := mergeSecurityPolicy(route, parentWithURI())
		require.NoError(t, err)
		plr := merged.Spec.OIDC.PostLogoutRedirect
		require.Nil(t, plr.URI)
		require.True(t, *plr.Disabled)
		require.NoError(t, validateSecurityPolicy(merged))
	})

	t.Run("StrategicMerge route uri replaces parent disabled", func(t *testing.T) {
		parent := policyWith(nil, &egv1a1.OIDCPostLogoutRedirect{Disabled: ToPointer(true)})
		route := policyWith(&strategicMerge, &egv1a1.OIDCPostLogoutRedirect{URI: ToPointer("https://other.example.com/bye")})
		merged, _, err := mergeSecurityPolicy(route, parent)
		require.NoError(t, err)
		plr := merged.Spec.OIDC.PostLogoutRedirect
		require.Equal(t, "https://other.example.com/bye", *plr.URI)
		require.Nil(t, plr.Disabled)
		require.NoError(t, validateSecurityPolicy(merged))
	})

	t.Run("StrategicMerge route without postLogoutRedirect inherits parent uri", func(t *testing.T) {
		route := policyWith(&strategicMerge, nil)
		merged, _, err := mergeSecurityPolicy(route, parentWithURI())
		require.NoError(t, err)
		require.Equal(t, parentURI, *merged.Spec.OIDC.PostLogoutRedirect.URI)
		require.NoError(t, validateSecurityPolicy(merged))
	})

	// The route's block replaces the parent's, so disabled: false alone leaves no uri and
	// Envoy falls back to its default post logout redirect URI.
	t.Run("StrategicMerge route disabled false does not inherit parent uri", func(t *testing.T) {
		route := policyWith(&strategicMerge, &egv1a1.OIDCPostLogoutRedirect{Disabled: ToPointer(false)})
		merged, _, err := mergeSecurityPolicy(route, parentWithURI())
		require.NoError(t, err)
		plr := merged.Spec.OIDC.PostLogoutRedirect
		require.Nil(t, plr.URI)
		require.NoError(t, validateSecurityPolicy(merged))
	})

	t.Run("JSONMerge route disabled with parent uri is rejected", func(t *testing.T) {
		route := policyWith(&jsonMerge, &egv1a1.OIDCPostLogoutRedirect{Disabled: ToPointer(true)})
		merged, _, err := mergeSecurityPolicy(route, parentWithURI())
		require.NoError(t, err)
		plr := merged.Spec.OIDC.PostLogoutRedirect
		require.NotNil(t, plr.URI, "expected the parent's uri to survive JSONMerge")
		require.NotNil(t, plr.Disabled, "expected the route's disabled to survive JSONMerge")
		require.ErrorContains(t, validateSecurityPolicy(merged),
			"OIDC.PostLogoutRedirect.uri cannot be set when OIDC.PostLogoutRedirect.disabled is true")
	})
}

func ToPointer[T any](v T) *T {
	return &v
}

func TestBuildAuthorizationCEL(t *testing.T) {
	tr := &Translator{}

	t.Run("valid cel is translated to string pointer", func(t *testing.T) {
		celExpression := egv1a1.CELExpression("request.path.startsWith('/admin')")
		policy := sp("default", "authz-cel")
		policy.Spec.Authorization = &egv1a1.Authorization{
			Rules: []egv1a1.AuthorizationRule{
				{
					Action: egv1a1.AuthorizationActionAllow,
					CEL:    &celExpression,
				},
			},
		}

		authorization, err := tr.buildAuthorization(policy, &securityPolicyOwners{})

		require.NoError(t, err)
		require.Len(t, authorization.Rules, 1)
		require.NotNil(t, authorization.Rules[0].CEL)
		require.Equal(t, string(celExpression), *authorization.Rules[0].CEL)
	})

	t.Run("invalid cel returns translation error", func(t *testing.T) {
		celExpression := egv1a1.CELExpression(")++++")
		policy := sp("test", "authz-cel-invalid")
		policy.Spec.Authorization = &egv1a1.Authorization{
			Rules: []egv1a1.AuthorizationRule{
				{
					Action: egv1a1.AuthorizationActionAllow,
					CEL:    &celExpression,
				},
			},
		}

		authorization, err := tr.buildAuthorization(policy, &securityPolicyOwners{})

		require.ErrorContains(t, err, "invalid CEL expression: )++++")
		require.Nil(t, authorization)
	})
}

func Test_validateHtpasswdFormat(t *testing.T) {
	// #nosec G101 - These are test htpasswd hashes, not real credentials
	tests := []struct {
		name      string
		htpasswd  string
		wantError bool
	}{
		{
			name:      "valid htpasswd with SHA format",
			htpasswd:  "user1:{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g=\nuser2:{SHA}qUqP5cyxm6YcTAhz05Hph5gvu9M=",
			wantError: false,
		},
		{
			name:      "valid htpasswd with SHA format and empty lines",
			htpasswd:  "user1:{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g=\n\nuser2:{SHA}qUqP5cyxm6YcTAhz05Hph5gvu9M=\n",
			wantError: false,
		},
		{
			name:      "invalid htpasswd with missing SHA prefix",
			htpasswd:  "user1:hashed_user1_password",
			wantError: true,
		},
		{
			name:      "invalid htpasswd with MD5 format",
			htpasswd:  "user1:$apr1$hashed_user1_password",
			wantError: true,
		},
		{
			name:      "invalid htpasswd with bcrypt format",
			htpasswd:  "user1:$2y$hashed_user1_password",
			wantError: true,
		},
		{
			name:      "invalid htpasswd with missing colon",
			htpasswd:  "user1{SHA}hashed_user1_password",
			wantError: true,
		},
		{
			name:      "invalid htpasswd with hex sha1",
			htpasswd:  "user1:{SHA}5baa61e4c9b93f3f0682250b6cf8331b7ee68fd8",
			wantError: true,
		},
		{
			name:      "mixed valid and invalid formats",
			htpasswd:  "user1:{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g=\nuser2:$apr1$hashed_user2_password",
			wantError: true,
		},
		{
			name:      "valid htpasswd with CRLF line endings",
			htpasswd:  "user1:{SHA}W6ph5Mm5Pz8GgiULbPgzG37mj9g=\r\nuser2:{SHA}qUqP5cyxm6YcTAhz05Hph5gvu9M=\r\n",
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateHtpasswdFormat([]byte(tt.htpasswd))
			if (err != nil) != tt.wantError {
				t.Errorf("validateHtpasswdFormat() error = %v, wantErr %v", err, tt.wantError)
				return
			}
		})
	}
}

func Test_parseExtAuthTimeout(t *testing.T) {
	tests := []struct {
		name      string
		timeout   *gwapiv1.Duration
		wantValid bool
		wantValue string
	}{
		{
			name:      "valid timeout",
			timeout:   new(gwapiv1.Duration("10s")),
			wantValid: true,
			wantValue: "10s",
		},
		{
			name:      "invalid timeout format",
			timeout:   new(gwapiv1.Duration("invalid-duration")),
			wantValid: false,
			wantValue: "",
		},
		{
			name:      "nil timeout",
			timeout:   nil,
			wantValid: false,
			wantValue: "",
		},
		{
			name:      "complex valid timeout",
			timeout:   new(gwapiv1.Duration("1h30m45s")),
			wantValid: true,
			wantValue: "1h30m45s",
		},
		{
			name:      "millisecond timeout",
			timeout:   new(gwapiv1.Duration("500ms")),
			wantValid: true,
			wantValue: "500ms",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseExtAuthTimeout(tt.timeout)

			// Verify the timeout parsing behavior
			if tt.wantValid {
				assert.NotNil(t, result)
				assert.Equal(t, tt.wantValue, result.Duration.String())
			} else {
				assert.Nil(t, result)
			}
		})
	}
}

func TestValidateCIDRs_ErrorOnBadCIDR(t *testing.T) {
	if err := validateCIDRs([]egv1a1.CIDR{"10.0.0.0/33"}); err == nil {
		t.Fatal("expected invalid ClientCIDR error")
	}
}

func TestValidateOIDCIssuerURL(t *testing.T) {
	tests := []struct {
		name    string
		issuer  string
		wantErr string
	}{
		{
			name:   "valid host",
			issuer: "https://accounts.google.com",
		},
		{
			name:   "valid path",
			issuer: "https://example.com/issuer",
		},
		{
			name:    "http scheme",
			issuer:  "http://internal-address/#",
			wantErr: "issuer URL must use https scheme",
		},
		{
			name:    "fragment",
			issuer:  "https://example.com/#",
			wantErr: "issuer URL must not include a fragment",
		},
		{
			name:    "query",
			issuer:  "https://example.com/?foo=bar",
			wantErr: "issuer URL must not include a query",
		},
		{
			name:    "missing host",
			issuer:  "https:///issuer",
			wantErr: "issuer URL must include a host",
		},
		{
			name:    "userinfo",
			issuer:  "https://user@example.com",
			wantErr: "issuer URL must not include userinfo",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validateOIDCIssuerURL(tt.issuer)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestBuildOIDCDiscoveryURL(t *testing.T) {
	tests := []struct {
		name   string
		issuer string
		want   string
	}{
		{
			name:   "root issuer",
			issuer: "https://example.com",
			want:   "https://example.com/.well-known/openid-configuration",
		},
		{
			name:   "path issuer",
			issuer: "https://example.com/realms/master",
			want:   "https://example.com/realms/master/.well-known/openid-configuration",
		},
		{
			name:   "trailing slash",
			issuer: "https://example.com/realms/master/",
			want:   "https://example.com/realms/master/.well-known/openid-configuration",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issuer, err := validateOIDCIssuerURL(tt.issuer)
			require.NoError(t, err)
			require.Equal(t, tt.want, buildOIDCDiscoveryURL(issuer))
		})
	}
}

func TestValidateOIDCDiscoveryHostBlocksUnsafeAddresses(t *testing.T) {
	tests := []string{
		"127.0.0.1",              // IPv4 loopback.
		"::1",                    // IPv6 loopback.
		"::ffff:127.0.0.1",       // IPv4-mapped IPv6 loopback.
		"169.254.169.254",        // IPv4 link-local cloud metadata address.
		"::ffff:169.254.169.254", // IPv4-mapped IPv6 link-local cloud metadata address.
		"localhost",              // DNS name that resolves to loopback.
	}

	for _, host := range tests {
		t.Run(host, func(t *testing.T) {
			_, err := validateOIDCDiscoveryHost(context.Background(), host)
			require.Error(t, err)
		})
	}
}

func TestValidateOIDCDiscoveryHostAllowsPrivateAddresses(t *testing.T) {
	tests := []string{
		"10.0.0.1",
		"172.16.0.1",
		"192.168.0.1",
		"fc00::1",
	}

	for _, host := range tests {
		t.Run(host, func(t *testing.T) {
			_, err := validateOIDCDiscoveryHost(context.Background(), host)
			require.NoError(t, err)
		})
	}
}

func TestOIDCDiscoveryRedirectBlocksUnsafeTargets(t *testing.T) {
	client, err := newGuardedOIDCDiscoveryHTTPClient(nil)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "https://127.0.0.1/.well-known/openid-configuration", nil)
	require.ErrorContains(t, client.CheckRedirect(req, nil), "blocked address")
}

func useInsecureOIDCDiscoveryHTTPClient(t *testing.T) {
	t.Helper()

	original := newOIDCDiscoveryHTTPClient
	newOIDCDiscoveryHTTPClient = func(_ *ir.TLSUpstreamConfig) (*http.Client, error) {
		return &http.Client{
			Timeout: defaultOIDCHTTPTimeout,
			Transport: &http.Transport{
				//nolint:gosec // Tests use httptest.NewTLSServer with a self-signed certificate.
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		}, nil
	}
	t.Cleanup(func() {
		newOIDCDiscoveryHTTPClient = original
	})

	// Successful discovery results are retained process-wide, isolate them per test.
	useFreshOIDCDiscoveryFallbackCache(t)
}

// testOIDCTokenEndpoint is a token endpoint that passes validateTokenEndpoint; the httptest
// server URL does not, since it uses an IP literal.
const testOIDCTokenEndpoint = "https://idp.example.com/token" //nolint:gosec // Test endpoint URL, not a credential.

// useFreshOIDCDiscoveryFallbackCache replaces the process-wide OIDC discovery fallback cache
// with an empty one for the duration of the test.
func useFreshOIDCDiscoveryFallbackCache(t *testing.T) {
	t.Helper()

	original := oidcDiscoveryFallback
	oidcDiscoveryFallback = newOIDCDiscoveryFallbackCache(maxOIDCDiscoveryFallbackEntries)
	t.Cleanup(func() {
		oidcDiscoveryFallback = original
	})
}

// useLocalOIDCDiscovery sends every OIDC discovery request to a local TLS server, so that tests
// translating OIDC policies never reach the real issuers. The server returns the endpoints of
// accounts.google.com recorded in the TestTranslate golden files, and a 404 for any other issuer,
// which securitypolicy-with-oidc-invalid-issuer expects.
func useLocalOIDCDiscovery(t *testing.T) {
	t.Helper()

	documents := map[string]string{
		"accounts.google.com": `{"authorization_endpoint":"https://accounts.google.com/o/oauth2/v2/auth","token_endpoint":"https://oauth2.googleapis.com/token"}`,
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		document, ok := documents[r.Host]
		if !ok || r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, document)
	}))
	t.Cleanup(server.Close)

	original := newOIDCDiscoveryHTTPClient
	newOIDCDiscoveryHTTPClient = func(_ *ir.TLSUpstreamConfig) (*http.Client, error) {
		return &http.Client{
			Timeout: defaultOIDCHTTPTimeout,
			Transport: &http.Transport{
				// Connect to the local server regardless of the issuer host.
				DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					var dialer net.Dialer
					return dialer.DialContext(ctx, network, server.Listener.Addr().String())
				},
				//nolint:gosec // The local server uses a self-signed certificate.
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		}, nil
	}
	t.Cleanup(func() {
		newOIDCDiscoveryHTTPClient = original
	})

	// Successful discovery results are retained process-wide; isolate them per test.
	useFreshOIDCDiscoveryFallbackCache(t)
}

func TestTranslatorFetchEndpointsFromIssuerCache(t *testing.T) {
	var (
		callCount atomic.Int32
		server    *httptest.Server
	)

	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}

		callCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"token_endpoint":%q,"authorization_endpoint":%q}`, server.URL+"/token", server.URL+"/authorize")
	}))
	defer server.Close()
	useInsecureOIDCDiscoveryHTTPClient(t)

	tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	cfg, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.NotNil(t, cfg)
	require.Equal(t, int32(1), callCount.Load())

	cfgCached, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.NotNil(t, cfgCached)
	require.Equal(t, int32(1), callCount.Load(), "second fetch should use cache")

	cfgAgain, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.NotNil(t, cfgAgain)
	require.Equal(t, int32(1), callCount.Load(), "subsequent fetch should continue using cache")
}

func TestTranslatorFetchEndpointsFromIssuerCacheError(t *testing.T) {
	var (
		callCount atomic.Int32
		server    *httptest.Server
	)

	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}

		callCount.Add(1)
		http.NotFound(w, r)
	}))
	defer server.Close()
	useInsecureOIDCDiscoveryHTTPClient(t)

	tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	cfg, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.Error(t, err)
	require.Nil(t, cfg)
	require.Equal(t, int32(1), callCount.Load())

	cfgCached, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.Error(t, err)
	require.Nil(t, cfgCached)
	require.Equal(t, int32(1), callCount.Load(), "second fetch should use cached error")

	cfgAfter, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.Error(t, err)
	require.Nil(t, cfgAfter)
	require.Equal(t, int32(1), callCount.Load(), "subsequent fetch should continue using cached error")
}

func TestTranslatorFetchEndpointsFromIssuerFallsBackToLastSuccessfulDiscovery(t *testing.T) {
	var (
		callCount atomic.Int32
		fail      atomic.Bool
		server    *httptest.Server
	)

	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}

		callCount.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"token_endpoint":%q,"authorization_endpoint":%q}`, testOIDCTokenEndpoint, server.URL+"/authorize")
	}))
	t.Cleanup(server.Close)
	useInsecureOIDCDiscoveryHTTPClient(t)

	// First translation: discovery succeeds.
	tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	cfg, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.Equal(t, testOIDCTokenEndpoint, cfg.TokenEndpoint)
	require.Equal(t, server.URL+"/authorize", cfg.AuthorizationEndpoint)
	require.Equal(t, int32(1), callCount.Load())

	// Second translation (new Translator, new per-translation cache): the issuer is temporarily
	// failing. The endpoints discovered previously must be reused instead of failing the policy.
	fail.Store(true)
	tr = &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	cfgFallback, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err, "failed discovery should fall back to the last successful one")
	require.Equal(t, cfg.TokenEndpoint, cfgFallback.TokenEndpoint)
	require.Equal(t, cfg.AuthorizationEndpoint, cfgFallback.AuthorizationEndpoint)
	require.Greater(t, callCount.Load(), int32(1), "discovery should be re-attempted in a new translation")

	// Within the same translation the fallback result is reused without contacting the issuer again.
	attempts := callCount.Load()
	cfgAgain, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.Equal(t, cfgFallback, cfgAgain)
	require.Equal(t, attempts, callCount.Load(), "fallback should be reused within the same translation")

	// Once the issuer recovers, fresh discovery results are used again.
	fail.Store(false)
	tr = &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	cfgRecovered, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.Equal(t, testOIDCTokenEndpoint, cfgRecovered.TokenEndpoint)
	require.Equal(t, attempts+1, callCount.Load())
}

func TestTranslatorFetchEndpointsFromIssuerNoFallbackWithoutPriorSuccess(t *testing.T) {
	var callCount atomic.Int32

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		callCount.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	useInsecureOIDCDiscoveryHTTPClient(t)

	tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	cfg, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.Error(t, err)
	require.Nil(t, cfg)
	require.Positive(t, callCount.Load())
	require.Equal(t, 0, oidcDiscoveryFallback.Len(), "failed discovery must not be retained")
}

func TestTranslatorFetchEndpointsFromIssuerNoFallbackOnTLSConfigError(t *testing.T) {
	var (
		callCount atomic.Int32
		server    *httptest.Server
	)

	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		callCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"token_endpoint":%q,"authorization_endpoint":%q}`, testOIDCTokenEndpoint, server.URL+"/authorize")
	}))
	t.Cleanup(server.Close)
	useInsecureOIDCDiscoveryHTTPClient(t)

	// First translation: discovery succeeds and the result is retained.
	tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	cfg, err := tr.fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.NotNil(t, cfg)
	require.Equal(t, int32(1), callCount.Load())

	// Second translation: the client certificate configured for the issuer is now invalid.
	// Building the HTTP client fails before any request is sent; this is a local configuration
	// error and must be surfaced rather than masked by the retained discovery result.
	newOIDCDiscoveryHTTPClient = newGuardedOIDCDiscoveryHTTPClient
	tr = &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	tr.oidcDiscoveryCache = newOIDCDiscoveryCache()

	invalidTLS := &ir.TLSUpstreamConfig{
		TLSConfig: ir.TLSConfig{
			ClientCertificates: []ir.TLSCertificate{{
				Name:        "client",
				Certificate: []byte("not a certificate"),
				PrivateKey:  []byte("not a key"),
			}},
		},
	}
	cfg, err = tr.fetchEndpointsFromIssuer(server.URL, invalidTLS, false)
	require.Error(t, err)
	require.Nil(t, cfg)
	require.Equal(t, int32(1), callCount.Load(), "no request should be made with an invalid TLS configuration")
	require.Equal(t, 1, oidcDiscoveryFallback.Len(), "the earlier successful discovery is still retained")
}

func TestTranslatorFetchEndpointsFromIssuerDoesNotRetainInvalidDiscovery(t *testing.T) {
	var (
		mode   atomic.Int32 // 0: valid, 1: token endpoint rejected by validateTokenEndpoint, 2: unavailable
		server *httptest.Server
	)

	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		tokenEndpoint := testOIDCTokenEndpoint
		switch mode.Load() {
		case 1:
			tokenEndpoint = "https://192.0.2.10/token" //nolint:gosec // Test endpoint URL, not a credential.
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"token_endpoint":%q,"authorization_endpoint":%q}`, tokenEndpoint, server.URL+"/authorize")
	}))
	t.Cleanup(server.Close)
	useInsecureOIDCDiscoveryHTTPClient(t)
	useFreshOIDCDiscoveryFallbackCache(t)

	newTranslator := func() *Translator {
		tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
		tr.oidcDiscoveryCache = newOIDCDiscoveryCache()
		return tr
	}

	cfg, err := newTranslator().fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.Equal(t, testOIDCTokenEndpoint, cfg.TokenEndpoint)

	// Discovery succeeds but returns a token endpoint the provider build will reject: it is
	// returned for this translation, but must not replace the usable retained result.
	mode.Store(1)
	cfg, err = newTranslator().fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.Error(t, validateTokenEndpoint(cfg.TokenEndpoint))

	mode.Store(2)
	cfg, err = newTranslator().fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.Equal(t, testOIDCTokenEndpoint, cfg.TokenEndpoint, "the last usable configuration is retained")
}

func TestTranslatorFetchEndpointsFromIssuerRetainsDiscoveryWhenTokenEndpointOverridden(t *testing.T) {
	var (
		fail   atomic.Bool
		server *httptest.Server
	)

	// The issuer advertises a token endpoint that validateTokenEndpoint rejects.
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"token_endpoint":%q,"authorization_endpoint":%q}`, "https://192.0.2.10/token", server.URL+"/authorize")
	}))
	t.Cleanup(server.Close)
	useInsecureOIDCDiscoveryHTTPClient(t)
	useFreshOIDCDiscoveryFallbackCache(t)

	newTranslator := func() *Translator {
		tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
		tr.oidcDiscoveryCache = newOIDCDiscoveryCache()
		return tr
	}

	// A policy that sets its own token endpoint only needs the discovered authorization
	// endpoint, so the result is retained even though the discovered token endpoint is unusable.
	cfg, err := newTranslator().fetchEndpointsFromIssuer(server.URL, nil, true)
	require.NoError(t, err)
	require.Equal(t, server.URL+"/authorize", cfg.AuthorizationEndpoint)
	require.Equal(t, 1, oidcDiscoveryFallback.Len())

	fail.Store(true)
	cfg, err = newTranslator().fetchEndpointsFromIssuer(server.URL, nil, true)
	require.NoError(t, err)
	require.Equal(t, server.URL+"/authorize", cfg.AuthorizationEndpoint)

	// Without the override the same discovery result is not retained.
	useFreshOIDCDiscoveryFallbackCache(t)
	fail.Store(false)
	_, err = newTranslator().fetchEndpointsFromIssuer(server.URL, nil, false)
	require.NoError(t, err)
	require.Equal(t, 0, oidcDiscoveryFallback.Len())
}

func TestOIDCDiscoveryFallbackCacheEvictsLeastRecentlyUsed(t *testing.T) {
	cache := newOIDCDiscoveryFallbackCache(2)
	cfgA := &OpenIDConfig{AuthorizationEndpoint: "https://a/authorize"}
	cfgB := &OpenIDConfig{AuthorizationEndpoint: "https://b/authorize"}
	cfgC := &OpenIDConfig{AuthorizationEndpoint: "https://c/authorize"}

	cache.Set("https://a", cfgA)
	cache.Set("https://b", cfgB)
	require.Equal(t, 2, cache.Len())

	// Touch a so that b becomes the least recently used entry.
	got, ok := cache.Get("https://a")
	require.True(t, ok)
	require.Equal(t, cfgA, got)

	cache.Set("https://c", cfgC)
	require.Equal(t, 2, cache.Len())

	_, ok = cache.Get("https://b")
	require.False(t, ok, "least recently used issuer should be evicted")
	got, ok = cache.Get("https://a")
	require.True(t, ok)
	require.Equal(t, cfgA, got)
	got, ok = cache.Get("https://c")
	require.True(t, ok)
	require.Equal(t, cfgC, got)

	// Updating an existing entry replaces its value without growing the cache.
	cfgA2 := &OpenIDConfig{AuthorizationEndpoint: "https://a/authorize2"}
	cache.Set("https://a", cfgA2)
	require.Equal(t, 2, cache.Len())
	got, ok = cache.Get("https://a")
	require.True(t, ok)
	require.Equal(t, cfgA2, got)
}

func TestOIDCDiscoveryFallbackCacheConcurrentAccess(t *testing.T) {
	cache := newOIDCDiscoveryFallbackCache(4)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			issuer := fmt.Sprintf("https://issuer-%d", i%6)
			for j := 0; j < 200; j++ {
				cache.Set(issuer, &OpenIDConfig{TokenEndpoint: issuer + "/token"})
				if cfg, ok := cache.Get(issuer); ok {
					require.Equal(t, issuer+"/token", cfg.TokenEndpoint)
				}
			}
		}(i)
	}
	wg.Wait()

	require.LessOrEqual(t, cache.Len(), 4)
}

// / tiny helper to build a minimal SecurityPolicy
func sp(ns, name string) *egv1a1.SecurityPolicy {
	return &egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
	}
}

// looks for any False condition on PolicyStatus parents (how EG surfaces translation errors)
func hasParentFalseCondition(p *egv1a1.SecurityPolicy) bool {
	for _, pr := range p.Status.Ancestors {
		for _, c := range pr.Conditions {
			if c.Status == metav1.ConditionFalse {
				return true
			}
		}
	}
	return false
}

func SetRouteParentContext(route RouteContext, parentRef gwapiv1.ParentReference) {
	ctx := &RouteParentContext{ParentReference: &parentRef}
	switch r := route.(type) {
	case *HTTPRouteContext:
		ctx.HTTPRoute = r.HTTPRoute
	case *GRPCRouteContext:
		ctx.GRPCRoute = r.GRPCRoute
	case *TLSRouteContext:
		ctx.TLSRoute = r.TLSRoute
	case *TCPRouteContext:
		ctx.TCPRoute = r.TCPRoute
	case *UDPRouteContext:
		ctx.UDPRoute = r.UDPRoute
	}
	route.SetRouteParentContext(parentRef, ctx)
}

// --- L4 branch: validateSecurityPolicyForL4(...) returns err -> SetTranslationErrorForPolicyAncestors(...) + return
func Test_SecurityPolicy_TCP_Invalid_setsStatus_and_returns(t *testing.T) {
	tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	trContext := &TranslatorContext{}

	// Create an invalid TCP policy (has CORS which is not allowed for TCP)
	policy := sp("default", "bad-tcp")
	policy.Spec.CORS = &egv1a1.CORS{}

	// Create a mock TCP route
	tcpRoute := &TCPRouteContext{
		TCPRoute: &gwapiv1.TCPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "default",
				Name:      "tcp-route",
			},
			Spec: gwapiv1.TCPRouteSpec{
				CommonRouteSpec: gwapiv1.CommonRouteSpec{
					ParentRefs: []gwapiv1.ParentReference{
						{
							Name: "test-gateway",
						},
					},
				},
				Rules: []gwapiv1.TCPRouteRule{
					{
						BackendRefs: []gwapiv1.BackendRef{
							{
								BackendObjectReference: gwapiv1.BackendObjectReference{
									Name: "test-service",
									Port: new(gwapiv1.PortNumber(80)),
								},
							},
						},
					},
				},
			},
		},
	}
	SetRouteParentContext(tcpRoute, tcpRoute.Spec.ParentRefs[0])

	// Create the target reference
	target := policyTargetReferenceWithSectionName{
		Group:     gwapiv1.Group(gwapiv1.GroupVersion.Group),
		Kind:      resource.KindTCPRoute,
		Name:      "tcp-route",
		Namespace: "default",
	}

	// Create route map
	routeMap := make(map[policyTargetRouteKey]*policyRouteTargetContext)
	key := policyTargetRouteKey{
		Kind:      string(resource.KindTCPRoute),
		Name:      "tcp-route",
		Namespace: "default",
	}
	routeMap[key] = &policyRouteTargetContext{RouteContext: tcpRoute}

	resources := resource.NewResources()
	xdsIR := make(resource.XdsIRMap)
	trContext.SetServices(resources.Services)
	tr.TranslatorContext = trContext

	// Process the policy - this should set error status
	gatewayPolicyMap := make(map[NamespacedNameWithSection]*egv1a1.SecurityPolicy)
	listenerSetPolicyMap := make(map[NamespacedNameWithSection]*egv1a1.SecurityPolicy)
	listenerSetMap := make(map[types.NamespacedName]*policyListenerSetTargetContext)
	tr.processSecurityPolicyForRoute(resources, xdsIR, routeMap, listenerSetMap, gatewayPolicyMap, listenerSetPolicyMap, newPolicyScopeGraph(), newPolicyScopeGraph(), policy, target, newJWTRequirementNames())

	// Assert that the policy has a False condition (error was set)
	require.True(t, hasParentFalseCondition(policy))
}

// --- non-TCP branch: malformed CIDR should return err -> SetTranslationErrorForPolicyAncestors(...) + return
func Test_SecurityPolicy_HTTP_Invalid_setsStatus_and_returns(t *testing.T) {
	tr := &Translator{GatewayControllerName: "gateway.envoyproxy.io/gatewayclass-controller"}
	trContext := &TranslatorContext{}

	// Create an invalid HTTP policy (malformed CIDR)
	policy := sp("default", "bad-http")
	policy.Spec.Authorization = &egv1a1.Authorization{
		Rules: []egv1a1.AuthorizationRule{
			{Principal: &egv1a1.Principal{ClientCIDRs: []egv1a1.CIDR{"not-a-cidr"}}},
		},
	}

	// Create a mock HTTP route
	httpRoute := &HTTPRouteContext{
		HTTPRoute: &gwapiv1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "default",
				Name:      "http-route",
			},
			Spec: gwapiv1.HTTPRouteSpec{
				CommonRouteSpec: gwapiv1.CommonRouteSpec{
					ParentRefs: []gwapiv1.ParentReference{
						{
							Name: "test-gateway",
						},
					},
				},
				Rules: []gwapiv1.HTTPRouteRule{
					{
						BackendRefs: []gwapiv1.HTTPBackendRef{
							{
								BackendRef: gwapiv1.BackendRef{
									BackendObjectReference: gwapiv1.BackendObjectReference{
										Name: "test-service",
										Port: new(gwapiv1.PortNumber(80)),
									},
								},
							},
						},
					},
				},
			},
		},
	}
	SetRouteParentContext(httpRoute, httpRoute.Spec.ParentRefs[0])

	// Create the target reference
	target := policyTargetReferenceWithSectionName{
		Group:     gwapiv1.Group(gwapiv1.GroupVersion.Group),
		Kind:      resource.KindHTTPRoute,
		Name:      "http-route",
		Namespace: "default",
	}

	// Create route map
	routeMap := make(map[policyTargetRouteKey]*policyRouteTargetContext)
	key := policyTargetRouteKey{
		Kind:      string(resource.KindHTTPRoute),
		Name:      "http-route",
		Namespace: "default",
	}
	routeMap[key] = &policyRouteTargetContext{RouteContext: httpRoute}

	resources := resource.NewResources()
	xdsIR := make(resource.XdsIRMap)
	trContext.SetServices(resources.Services)
	tr.TranslatorContext = trContext

	// Process the policy - this should set error status
	gatewayPolicyMap := make(map[NamespacedNameWithSection]*egv1a1.SecurityPolicy)
	listenerSetPolicyMap := make(map[NamespacedNameWithSection]*egv1a1.SecurityPolicy)
	listenerSetMap := make(map[types.NamespacedName]*policyListenerSetTargetContext)
	tr.processSecurityPolicyForRoute(resources, xdsIR, routeMap, listenerSetMap, gatewayPolicyMap, listenerSetPolicyMap, newPolicyScopeGraph(), newPolicyScopeGraph(), policy, target, newJWTRequirementNames())

	// Assert that the policy has a False condition (error was set)
	require.True(t, hasParentFalseCondition(policy))
}

func Test_validateSecurityPolicyForL4_Table(t *testing.T) {
	tests := []struct {
		name    string
		spec    egv1a1.SecurityPolicySpec
		wantErr bool
	}{
		{
			name:    "no authorization (nil)",
			spec:    egv1a1.SecurityPolicySpec{},
			wantErr: false,
		},
		{
			name: "authorization present but no rules",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{},
				},
			},
			wantErr: false,
		},
		{
			name: "deny rule ok without cidrs",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{Action: egv1a1.AuthorizationActionDeny},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "allow with valid cidr ok",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionAllow,
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				},
			},
			wantErr: false,
		},
		{
			name: "allow with invalid cidr errors",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionAllow,
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/99"},
							},
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "deny with invalid cidr errors",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionDeny,
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/99"},
							},
						},
					},
				},
			},
			wantErr: true,
		},
		{
			// The L4 matcher only looks at client CIDRs, so accepting an operation
			// would silently widen the rule to all traffic from those CIDRs.
			name: "operation with methods is rejected",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action:    egv1a1.AuthorizationActionAllow,
							Operation: &egv1a1.Operation{Methods: []gwapiv1.HTTPMethod{gwapiv1.HTTPMethodGet}},
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "operation with path is rejected",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionAllow,
							Operation: &egv1a1.Operation{Path: &egv1a1.PathMatch{
								Value: "/admin",
							}},
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
							},
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "jwt principal not supported on tcp",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionAllow,
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
								JWT:         &egv1a1.JWTPrincipal{},
							},
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "headers principal not supported on tcp",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionAllow,
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
								Headers:     []egv1a1.AuthorizationHeaderMatch{{}},
							},
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "client ip geo locations principal not supported on tcp",
			spec: egv1a1.SecurityPolicySpec{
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
			},
			wantErr: true,
		},
		{
			name: "cel not supported on tcp",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionAllow,
							CEL:    new(egv1a1.CELExpression("request.path.startsWith('/admin')")),
						},
					},
				},
			},
			wantErr: true,
		},
		{
			name: "mixed allow and deny ok",
			spec: egv1a1.SecurityPolicySpec{
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{
						{
							Action: egv1a1.AuthorizationActionAllow,
							Principal: &egv1a1.Principal{
								ClientCIDRs: []egv1a1.CIDR{"192.168.0.0/16"},
							},
						},
						{
							Action:    egv1a1.AuthorizationActionDeny,
							Principal: &egv1a1.Principal{},
						},
					},
				},
			},
			wantErr: false,
		},
	}

	// TCP, TLS, and UDP share the same rules, so every case must hold for all three.
	for _, proto := range []string{"TCP", "TLS", "UDP"} {
		for _, tc := range tests {
			t.Run(proto+"/"+tc.name, func(t *testing.T) {
				p := &egv1a1.SecurityPolicy{Spec: tc.spec}
				err := validateSecurityPolicyForL4(p, proto)
				if tc.wantErr {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
			})
		}
	}

	// Rejections that are about the protocol rather than the input name it, so the
	// status condition tells the user which listener protocol refused the field.
	t.Run("protocol named in protocol-specific errors", func(t *testing.T) {
		p := &egv1a1.SecurityPolicy{Spec: egv1a1.SecurityPolicySpec{
			Authorization: &egv1a1.Authorization{
				Rules: []egv1a1.AuthorizationRule{{
					Action:    egv1a1.AuthorizationActionAllow,
					Principal: &egv1a1.Principal{Headers: []egv1a1.AuthorizationHeaderMatch{{Name: "x-user", Values: []string{"foo"}}}},
				}},
			},
		}}

		require.ErrorContains(t, validateSecurityPolicyForL4(p, "TCP"), "headers not supported for TCP")
		require.ErrorContains(t, validateSecurityPolicyForL4(p, "UDP"), "headers not supported for UDP")
	})
}

func Test_validateAuthorizationGeoIPForHTTP(t *testing.T) {
	newAuthorization := func(location egv1a1.ClientIPGeoLocation) *ir.Authorization {
		return &ir.Authorization{
			Rules: []*ir.AuthorizationRule{
				{
					Principal: ir.Principal{
						ClientIPGeoLocations: []egv1a1.ClientIPGeoLocation{location},
					},
				},
			},
		}
	}

	newEnvoyProxy := func(maxMind *egv1a1.GeoIPMaxMind) *egv1a1.EnvoyProxy {
		if maxMind == nil {
			return &egv1a1.EnvoyProxy{}
		}

		return &egv1a1.EnvoyProxy{
			Spec: egv1a1.EnvoyProxySpec{
				GeoIP: &egv1a1.EnvoyProxyGeoIP{
					Provider: egv1a1.GeoIPProvider{
						Type:    egv1a1.GeoIPProviderTypeMaxMind,
						MaxMind: maxMind,
					},
				},
			},
		}
	}

	cityDB := &egv1a1.GeoIPDBSource{Local: egv1a1.LocalGeoIPDBSource{Path: "/db/city.mmdb"}}
	countryDB := &egv1a1.GeoIPDBSource{Local: egv1a1.LocalGeoIPDBSource{Path: "/db/country.mmdb"}}
	asnDB := &egv1a1.GeoIPDBSource{Local: egv1a1.LocalGeoIPDBSource{Path: "/db/asn.mmdb"}}
	ispDB := &egv1a1.GeoIPDBSource{Local: egv1a1.LocalGeoIPDBSource{Path: "/db/isp.mmdb"}}
	anonymousDB := &egv1a1.GeoIPDBSource{Local: egv1a1.LocalGeoIPDBSource{Path: "/db/anonymous.mmdb"}}
	trueValue := true
	customHeaderDetection := &ir.ClientIPDetectionSettings{
		CustomHeader: &egv1a1.CustomHeaderExtensionSettings{Name: "x-real-client-ip"},
	}

	tests := []struct {
		name              string
		authorization     *ir.Authorization
		envoyProxy        *egv1a1.EnvoyProxy
		clientIPDetection *ir.ClientIPDetectionSettings
		wantProvider      bool
		wantErr           string
	}{
		{
			name:          "country allowed with country database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CountryDBSource: countryDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantProvider:      true,
		},
		{
			name:              "missing provider rejected",
			authorization:     newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy:        &egv1a1.EnvoyProxy{},
			clientIPDetection: customHeaderDetection,
			wantErr:           "requires EnvoyProxy.spec.geoIP.provider to be configured",
		},
		{
			name:          "missing client ip detection rejected",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CountryDBSource: countryDB,
			}),
			wantErr: "requires ClientTrafficPolicy.spec.clientIPDetection to be configured",
		},
		{
			name:          "empty client ip detection rejected",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CountryDBSource: countryDB,
			}),
			clientIPDetection: &ir.ClientIPDetectionSettings{},
			wantErr:           "requires exactly one of ClientTrafficPolicy.spec.clientIPDetection.{xForwardedFor,customHeader,directSourceIP}",
		},
		{
			name:          "multiple client ip detection modes rejected",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CountryDBSource: countryDB,
			}),
			clientIPDetection: &ir.ClientIPDetectionSettings{
				CustomHeader:   &egv1a1.CustomHeaderExtensionSettings{Name: "x-real-client-ip"},
				DirectSourceIP: &egv1a1.DirectSourceIPSettings{},
			},
			wantErr: "requires exactly one of ClientTrafficPolicy.spec.clientIPDetection.{xForwardedFor,customHeader,directSourceIP}",
		},
		{
			name:          "direct source ip accepted",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CountryDBSource: countryDB,
			}),
			clientIPDetection: &ir.ClientIPDetectionSettings{
				DirectSourceIP: &egv1a1.DirectSourceIPSettings{},
			},
			wantProvider: true,
		},
		{
			name:          "trusted cidrs rejected",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CountryDBSource: countryDB,
			}),
			clientIPDetection: &ir.ClientIPDetectionSettings{
				XForwardedFor: &egv1a1.XForwardedForSettings{
					TrustedCIDRs: []egv1a1.CIDR{"10.0.0.0/8"},
				},
			},
			wantErr: "does not support ClientIPDetection.XForwardedFor.TrustedCIDRs",
		},
		{
			name:          "region requires city database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Region: new("CA")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CountryDBSource: countryDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantErr:           "clientIPGeoLocations.region requires EnvoyProxy.spec.geoIP.provider.maxMind.cityDbSource",
		},
		{
			name:          "asn requires asn database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{ASN: new(uint32(64512))}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CityDBSource: cityDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantErr:           "clientIPGeoLocations.asn requires EnvoyProxy.spec.geoIP.provider.maxMind.asnDbSource",
		},
		{
			name:          "isp requires isp database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{ISP: new("Example ISP")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CityDBSource: cityDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantErr:           "clientIPGeoLocations.isp requires EnvoyProxy.spec.geoIP.provider.maxMind.ispDbSource",
		},
		{
			name: "anonymous requires anonymous database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{
				Anonymous: &egv1a1.GeoIPAnonymousMatch{IsProxy: &trueValue},
			}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CityDBSource: cityDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantErr:           "clientIPGeoLocations.anonymous requires EnvoyProxy.spec.geoIP.provider.maxMind.anonymousIpDbSource",
		},
		{
			name: "anonymous accepted with anonymous database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{
				Anonymous: &egv1a1.GeoIPAnonymousMatch{IsProxy: &trueValue},
			}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				AnonymousIPDBSource: anonymousDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantProvider:      true,
		},
		{
			name:          "country accepted with city database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{Country: new("US")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				CityDBSource: cityDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantProvider:      true,
		},
		{
			name:          "asn accepted with asn database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{ASN: new(uint32(64512))}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				ASNDBSource: asnDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantProvider:      true,
		},
		{
			name:          "isp accepted with isp database",
			authorization: newAuthorization(egv1a1.ClientIPGeoLocation{ISP: new("Example ISP")}),
			envoyProxy: newEnvoyProxy(&egv1a1.GeoIPMaxMind{
				ISPDBSource: ispDB,
			}),
			clientIPDetection: customHeaderDetection,
			wantProvider:      true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider, err := validateAuthorizationGeoIP(tc.authorization, tc.envoyProxy, tc.clientIPDetection)
			if tc.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
				require.Nil(t, provider)
				return
			}

			require.NoError(t, err)
			if tc.wantProvider {
				require.NotNil(t, provider)
			} else {
				require.Nil(t, provider)
			}
		})
	}
}

func Test_buildContextExtensions(t *testing.T) {
	policyNs := "default"
	defaultOwner := &egv1a1.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Namespace: policyNs},
	}
	tests := []struct {
		name              string
		contextExtensions []*egv1a1.ContextExtension
		owners            *securityPolicyOwners
		defaultOwner      *egv1a1.SecurityPolicy
		translatorContext *TranslatorContext
		want              []*ir.ContextExtention
		wantErr           bool
	}{
		{
			name:              "Nil",
			contextExtensions: nil,
			owners:            &securityPolicyOwners{},
			want:              nil,
		},
		{
			name:              "Empty",
			contextExtensions: []*egv1a1.ContextExtension{},
			owners:            &securityPolicyOwners{},
			want:              nil,
		},
		{
			name: "TypeValue",
			contextExtensions: []*egv1a1.ContextExtension{
				{Name: "foo", Value: new("bar")},
			},
			owners: &securityPolicyOwners{},
			want:   []*ir.ContextExtention{{Name: "foo", Value: ir.PrivateBytes("bar")}},
		},
		{
			name:              "TypeValueEmpty",
			contextExtensions: []*egv1a1.ContextExtension{{Name: "foo"}},
			owners:            &securityPolicyOwners{},
			want:              []*ir.ContextExtention{{Name: "foo", Value: nil}},
		},
		{
			name: "TypeValueExplicit",
			contextExtensions: []*egv1a1.ContextExtension{
				{
					Name:  "foo",
					Type:  egv1a1.ContextExtensionValueTypeValue,
					Value: new("bar"),
				},
			},
			owners: &securityPolicyOwners{},
			want:   []*ir.ContextExtention{{Name: "foo", Value: ir.PrivateBytes("bar")}},
		},
		{
			name: "TypeValueRefNil",
			contextExtensions: []*egv1a1.ContextExtension{
				{Name: "foo", Type: egv1a1.ContextExtensionValueTypeValueRef},
			},
			owners:  &securityPolicyOwners{},
			wantErr: true,
		},
		{
			name: "TypeValueRefConfigMapNotFound",
			contextExtensions: []*egv1a1.ContextExtension{{
				Name: "foo",
				Type: egv1a1.ContextExtensionValueTypeValueRef,
				ValueRef: &egv1a1.LocalObjectKeyReference{
					LocalObjectReference: gwapiv1.LocalObjectReference{
						Kind: resource.KindConfigMap,
						Name: "test-cm",
					},
					Key: "test-key",
				},
			}},
			owners:            &securityPolicyOwners{},
			translatorContext: &TranslatorContext{},
			wantErr:           true,
		},
		{
			name: "TypeValueRefConfigMapKeyNotFound",
			contextExtensions: []*egv1a1.ContextExtension{{
				Name: "foo",
				Type: egv1a1.ContextExtensionValueTypeValueRef,
				ValueRef: &egv1a1.LocalObjectKeyReference{
					LocalObjectReference: gwapiv1.LocalObjectReference{
						Kind: resource.KindConfigMap,
						Name: "test-cm",
					},
					Key: "test-key",
				},
			}},
			owners: &securityPolicyOwners{},
			translatorContext: &TranslatorContext{
				ConfigMapMap: map[types.NamespacedName]*corev1.ConfigMap{
					{Namespace: policyNs, Name: "test-cm"}: {},
				},
			},
			wantErr: true,
		},
		{
			name: "TypeValueRefConfigMap",
			contextExtensions: []*egv1a1.ContextExtension{{
				Name: "foo",
				Type: egv1a1.ContextExtensionValueTypeValueRef,
				ValueRef: &egv1a1.LocalObjectKeyReference{
					LocalObjectReference: gwapiv1.LocalObjectReference{
						Kind: resource.KindConfigMap,
						Name: "test-cm",
					},
					Key: "test-key",
				},
			}},
			owners: &securityPolicyOwners{},
			translatorContext: &TranslatorContext{
				ConfigMapMap: map[types.NamespacedName]*corev1.ConfigMap{
					{Namespace: policyNs, Name: "test-cm"}: {
						Data: map[string]string{"test-key": "bar"},
					},
				},
			},
			want: []*ir.ContextExtention{{Name: "foo", Value: ir.PrivateBytes("bar")}},
		},
		{
			name: "TypeValueRefUsesPerKeyOwnerNamespace",
			contextExtensions: []*egv1a1.ContextExtension{
				{
					Name: "parent-only",
					Type: egv1a1.ContextExtensionValueTypeValueRef,
					ValueRef: &egv1a1.LocalObjectKeyReference{
						LocalObjectReference: gwapiv1.LocalObjectReference{
							Kind: resource.KindConfigMap,
							Name: "parent-cm",
						},
						Key: "test-key",
					},
				},
				{
					Name: "route-only",
					Type: egv1a1.ContextExtensionValueTypeValueRef,
					ValueRef: &egv1a1.LocalObjectKeyReference{
						LocalObjectReference: gwapiv1.LocalObjectReference{
							Kind: resource.KindConfigMap,
							Name: "route-cm",
						},
						Key: "test-key",
					},
				},
			},
			owners: &securityPolicyOwners{
				extAuthContextExtensions: map[string]*egv1a1.SecurityPolicy{
					"parent-only": {ObjectMeta: metav1.ObjectMeta{Namespace: "parent-ns"}},
					"route-only":  {ObjectMeta: metav1.ObjectMeta{Namespace: "route-ns"}},
				},
			},
			defaultOwner: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Namespace: "default-ns"},
			},
			translatorContext: &TranslatorContext{
				ConfigMapMap: map[types.NamespacedName]*corev1.ConfigMap{
					{Namespace: "parent-ns", Name: "parent-cm"}: {
						Data: map[string]string{"test-key": "parent-bar"},
					},
					{Namespace: "route-ns", Name: "route-cm"}: {
						Data: map[string]string{"test-key": "route-bar"},
					},
				},
			},
			want: []*ir.ContextExtention{
				{Name: "parent-only", Value: ir.PrivateBytes("parent-bar")},
				{Name: "route-only", Value: ir.PrivateBytes("route-bar")},
			},
		},
		{
			name: "TypeValueRefSecretNotFound",
			contextExtensions: []*egv1a1.ContextExtension{{
				Name: "foo",
				Type: egv1a1.ContextExtensionValueTypeValueRef,
				ValueRef: &egv1a1.LocalObjectKeyReference{
					LocalObjectReference: gwapiv1.LocalObjectReference{
						Kind: resource.KindSecret,
						Name: "test-secret",
					},
					Key: "test-key",
				},
			}},
			owners:            &securityPolicyOwners{},
			translatorContext: &TranslatorContext{},
			wantErr:           true,
		},
		{
			name: "TypeValueRefSecretKeyNotFound",
			contextExtensions: []*egv1a1.ContextExtension{{
				Name: "foo",
				Type: egv1a1.ContextExtensionValueTypeValueRef,
				ValueRef: &egv1a1.LocalObjectKeyReference{
					LocalObjectReference: gwapiv1.LocalObjectReference{
						Kind: resource.KindSecret,
						Name: "test-secret",
					},
					Key: "test-key",
				},
			}},
			owners: &securityPolicyOwners{},
			translatorContext: &TranslatorContext{
				SecretMap: map[types.NamespacedName]*corev1.Secret{
					{Namespace: policyNs, Name: "test-secret"}: {},
				},
			},
			wantErr: true,
		},
		{
			name: "TypeValueRefSecret",
			contextExtensions: []*egv1a1.ContextExtension{{
				Name: "foo",
				Type: egv1a1.ContextExtensionValueTypeValueRef,
				ValueRef: &egv1a1.LocalObjectKeyReference{
					LocalObjectReference: gwapiv1.LocalObjectReference{
						Kind: resource.KindSecret,
						Name: "test-secret",
					},
					Key: "test-key",
				},
			}},
			owners: &securityPolicyOwners{},
			translatorContext: &TranslatorContext{
				SecretMap: map[types.NamespacedName]*corev1.Secret{
					{Namespace: policyNs, Name: "test-secret"}: {
						Data: map[string][]byte{"test-key": []byte("YmFy")},
					},
				},
			},
			want: []*ir.ContextExtention{{Name: "foo", Value: ir.PrivateBytes("bar")}},
		},
		{
			name: "TypeValueRefUnexpectedKind",
			contextExtensions: []*egv1a1.ContextExtension{{
				Name: "foo",
				Type: egv1a1.ContextExtensionValueTypeValueRef,
				ValueRef: &egv1a1.LocalObjectKeyReference{
					LocalObjectReference: gwapiv1.LocalObjectReference{
						Kind: resource.KindService,
						Name: "test-secret",
					},
					Key: "test-key",
				},
			}},
			owners:  &securityPolicyOwners{},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			translator := &Translator{TranslatorContext: tt.translatorContext}
			owner := tt.defaultOwner
			if owner == nil {
				owner = defaultOwner
			}
			got, err := translator.buildContextExtensions(tt.contextExtensions, tt.owners, owner)
			if tt.wantErr {
				require.Error(t, err)
				require.Nil(t, got)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestMergeSecurityPolicy(t *testing.T) {
	tests := []struct {
		name         string
		routePolicy  *egv1a1.SecurityPolicy
		parentPolicy *egv1a1.SecurityPolicy
		wantSpec     egv1a1.SecurityPolicySpec
		wantErr      bool
	}{
		{
			name: "merge with StrategicMerge - different fields",
			routePolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					MergeType: new(egv1a1.StrategicMerge),
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
					},
				},
			},
			parentPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "gateway-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					BasicAuth: &egv1a1.BasicAuth{
						Users: gwapiv1.SecretObjectReference{Name: "gateway-users"},
					},
				},
			},
			wantSpec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				JWT: &egv1a1.JWT{
					Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
				},
				BasicAuth: &egv1a1.BasicAuth{
					Users: gwapiv1.SecretObjectReference{Name: "gateway-users"},
				},
			},
		},
		{
			name: "no merge when MergeType is nil",
			routePolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
					},
				},
			},
			parentPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "gateway-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					BasicAuth: &egv1a1.BasicAuth{
						Users: gwapiv1.SecretObjectReference{Name: "gateway-users"},
					},
				},
			},
			wantSpec: egv1a1.SecurityPolicySpec{
				JWT: &egv1a1.JWT{
					Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
				},
			},
		},
		{
			name: "no merge when parentPolicy is nil",
			routePolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					MergeType: new(egv1a1.StrategicMerge),
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
					},
				},
			},
			parentPolicy: nil,
			wantSpec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				JWT: &egv1a1.JWT{
					Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
				},
			},
		},
		{
			name: "merge CORS with Authorization",
			routePolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					MergeType: new(egv1a1.StrategicMerge),
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{"https://example.com"},
					},
				},
			},
			parentPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "gateway-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					Authorization: &egv1a1.Authorization{
						DefaultAction: new(egv1a1.AuthorizationActionDeny),
						Rules: []egv1a1.AuthorizationRule{
							{Name: new("allow-admin"), Action: egv1a1.AuthorizationActionAllow},
						},
					},
				},
			},
			wantSpec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				CORS: &egv1a1.CORS{
					AllowOrigins: []egv1a1.Origin{"https://example.com"},
				},
				Authorization: &egv1a1.Authorization{
					DefaultAction: new(egv1a1.AuthorizationActionDeny),
					Rules: []egv1a1.AuthorizationRule{
						{Name: new("allow-admin"), Action: egv1a1.AuthorizationActionAllow},
					},
				},
			},
		},
		{
			name: "merge with JSONMerge type",
			routePolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					MergeType: new(egv1a1.JSONMerge),
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{"https://route.com"},
					},
				},
			},
			parentPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "gateway-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					BasicAuth: &egv1a1.BasicAuth{
						Users: gwapiv1.SecretObjectReference{Name: "gateway-users"},
					},
				},
			},
			wantSpec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.JSONMerge),
				CORS: &egv1a1.CORS{
					AllowOrigins: []egv1a1.Origin{"https://route.com"},
				},
				BasicAuth: &egv1a1.BasicAuth{
					Users: gwapiv1.SecretObjectReference{Name: "gateway-users"},
				},
			},
		},
		{
			name: "merge multiple fields - JWT, CORS, and BasicAuth",
			routePolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					MergeType: new(egv1a1.StrategicMerge),
					JWT: &egv1a1.JWT{
						Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
					},
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{"https://route.com"},
					},
				},
			},
			parentPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "gateway-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					BasicAuth: &egv1a1.BasicAuth{
						Users: gwapiv1.SecretObjectReference{Name: "gateway-users"},
					},
					Authorization: &egv1a1.Authorization{
						DefaultAction: new(egv1a1.AuthorizationActionAllow),
					},
				},
			},
			wantSpec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				JWT: &egv1a1.JWT{
					Providers: []egv1a1.JWTProvider{{Name: "route-jwt"}},
				},
				CORS: &egv1a1.CORS{
					AllowOrigins: []egv1a1.Origin{"https://route.com"},
				},
				BasicAuth: &egv1a1.BasicAuth{
					Users: gwapiv1.SecretObjectReference{Name: "gateway-users"},
				},
				Authorization: &egv1a1.Authorization{
					DefaultAction: new(egv1a1.AuthorizationActionAllow),
				},
			},
		},
		{
			name: "merge same field - route overrides parent",
			routePolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					MergeType: new(egv1a1.StrategicMerge),
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{"https://route.com"},
						AllowMethods: []string{"GET", "POST"},
					},
				},
			},
			parentPolicy: &egv1a1.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "gateway-policy", Namespace: "default"},
				Spec: egv1a1.SecurityPolicySpec{
					CORS: &egv1a1.CORS{
						AllowOrigins: []egv1a1.Origin{"https://gateway.com"},
						AllowMethods: []string{"GET"},
					},
				},
			},
			wantSpec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				CORS: &egv1a1.CORS{
					AllowOrigins: []egv1a1.Origin{"https://route.com"},
					AllowMethods: []string{"GET", "POST"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := mergeSecurityPolicy(tt.routePolicy, tt.parentPolicy)
			if (err != nil) != tt.wantErr {
				t.Errorf("mergeSecurityPolicy() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err == nil {
				// Compare all fields that could be merged
				require.Equal(t, tt.wantSpec.MergeType, got.Spec.MergeType, "MergeType should match")
				require.Equal(t, tt.wantSpec.JWT, got.Spec.JWT, "JWT should match")
				require.Equal(t, tt.wantSpec.BasicAuth, got.Spec.BasicAuth, "BasicAuth should match")
				require.Equal(t, tt.wantSpec.CORS, got.Spec.CORS, "CORS should match")
				require.Equal(t, tt.wantSpec.Authorization, got.Spec.Authorization, "Authorization should match")
			}
		})
	}
}

func Test_securityPolicyOwnerChoose(t *testing.T) {
	t.Run("route policy overrides parent for the same owner fields", func(t *testing.T) {
		parentPolicy := &egv1a1.SecurityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "parent", Namespace: "parent-ns"},
			Spec: egv1a1.SecurityPolicySpec{
				BasicAuth: &egv1a1.BasicAuth{
					Users: gwapiv1.SecretObjectReference{Name: "parent-users"},
				},
				APIKeyAuth: &egv1a1.APIKeyAuth{
					CredentialRefs: []gwapiv1.SecretObjectReference{{Name: "parent-cred"}},
				},
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{{Name: new("parent-rule")}},
				},
				ExtAuth: &egv1a1.ExtAuth{
					HTTP: &egv1a1.HTTPExtAuthService{
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{{
								BackendObjectReference: gwapiv1.BackendObjectReference{Name: "parent-http-backend-refs"},
							}},
						},
					},
					ContextExtensions: []*egv1a1.ContextExtension{
						{Name: "shared", Type: egv1a1.ContextExtensionValueTypeValue, Value: new("parent-shared")},
						{Name: "parent-only", Type: egv1a1.ContextExtensionValueTypeValue, Value: new("parent-only")},
					},
				},
				OIDC: &egv1a1.OIDC{
					ClientSecret: gwapiv1.SecretObjectReference{Name: "parent-client-secret"},
					ClientIDRef:  &gwapiv1.SecretObjectReference{Name: "parent-client-id"},
					Provider: egv1a1.OIDCProvider{
						Issuer: "https://parent.example.com",
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{{
								BackendObjectReference: gwapiv1.BackendObjectReference{Name: "parent-oidc-provider"},
							}},
						},
					},
				},
				JWT: &egv1a1.JWT{
					Providers: []egv1a1.JWTProvider{{Name: "parent-jwt-provider"}},
				},
			},
		}

		routePolicy := &egv1a1.SecurityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "route-ns"},
			Spec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				BasicAuth: &egv1a1.BasicAuth{
					Users: gwapiv1.SecretObjectReference{Name: "route-users"},
				},
				APIKeyAuth: &egv1a1.APIKeyAuth{
					CredentialRefs: []gwapiv1.SecretObjectReference{{Name: "route-cred"}},
				},
				Authorization: &egv1a1.Authorization{
					Rules: []egv1a1.AuthorizationRule{{Name: new("route-rule")}},
				},
				ExtAuth: &egv1a1.ExtAuth{
					HTTP: &egv1a1.HTTPExtAuthService{
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{{
								BackendObjectReference: gwapiv1.BackendObjectReference{Name: "route-http-backend-refs"},
							}},
						},
					},
					ContextExtensions: []*egv1a1.ContextExtension{
						{Name: "shared", Type: egv1a1.ContextExtensionValueTypeValue, Value: new("route-shared")},
						{Name: "route-only", Type: egv1a1.ContextExtensionValueTypeValue, Value: new("route-only")},
					},
				},
				OIDC: &egv1a1.OIDC{
					ClientSecret: gwapiv1.SecretObjectReference{Name: "route-client-secret"},
					ClientIDRef:  &gwapiv1.SecretObjectReference{Name: "route-client-id"},
					Provider: egv1a1.OIDCProvider{
						Issuer: "https://route.example.com",
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{{
								BackendObjectReference: gwapiv1.BackendObjectReference{Name: "route-oidc-provider"},
							}},
						},
					},
				},
				JWT: &egv1a1.JWT{
					Providers: []egv1a1.JWTProvider{{Name: "route-jwt-provider"}},
				},
			},
		}

		_, owners, err := mergeSecurityPolicy(routePolicy, parentPolicy)
		require.NoError(t, err)
		require.NotNil(t, owners)

		assert.Same(t, routePolicy, owners.basicAuth)
		assert.Same(t, routePolicy, owners.apiKeyAuthCredentialRefs)
		assert.Same(t, routePolicy, owners.authorizationRules)
		assert.Same(t, routePolicy, owners.extAuth)
		assert.Same(t, routePolicy, owners.extAuthBackendRefs)
		assert.Same(t, routePolicy, owners.oidc)
		assert.Same(t, routePolicy, owners.oidcClientIDRef)
		assert.Same(t, routePolicy, owners.oidcClientSecret)
		assert.Same(t, routePolicy, owners.oidcProviderBackendRefs)
		assert.Same(t, routePolicy, owners.jwtProviders)
		assert.Same(t, routePolicy, owners.extAuthContextExtensions["shared"])
		assert.Same(t, routePolicy, owners.extAuthContextExtensions["route-only"])
		assert.Same(t, parentPolicy, owners.extAuthContextExtensions["parent-only"])
	})

	t.Run("uses parent owner for grpc backend fields when route does not set them", func(t *testing.T) {
		parentPolicy := &egv1a1.SecurityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "parent", Namespace: "parent-ns"},
			Spec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				ExtAuth: &egv1a1.ExtAuth{
					GRPC: &egv1a1.GRPCExtAuthService{
						BackendCluster: egv1a1.BackendCluster{
							BackendRefs: []egv1a1.BackendRef{{
								BackendObjectReference: gwapiv1.BackendObjectReference{Name: "parent-grpc-backend-refs"},
							}},
						},
					},
				},
			},
		}

		routePolicy := &egv1a1.SecurityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "route-ns"},
			Spec:       egv1a1.SecurityPolicySpec{MergeType: new(egv1a1.StrategicMerge)},
		}

		_, owners, err := mergeSecurityPolicy(routePolicy, parentPolicy)
		require.NoError(t, err)
		require.NotNil(t, owners)

		assert.Same(t, parentPolicy, owners.extAuth)
		assert.Same(t, parentPolicy, owners.extAuthBackendRefs)
	})
}

func TestJWTRequirementNamesConflict(t *testing.T) {
	jwtFor := func(name, issuer string, allowMissing bool) *ir.JWT {
		return &ir.JWT{
			AllowMissing: allowMissing,
			Name:         name,
			Providers:    []ir.JWTProvider{{Name: "example", Issuer: issuer}},
		}
	}
	// The routes of one policy share one SecurityFeatures, as the translator
	// assigns them.
	stable := &ir.SecurityFeatures{JWT: jwtFor("default/stable", "https://stable.example.com", false)}
	tests := []struct {
		irKey   string
		route   *ir.HTTPRoute
		wantErr bool
	}{
		{irKey: "gateway-1", route: &ir.HTTPRoute{Name: "a/conflict", Security: &ir.SecurityFeatures{JWT: jwtFor("default/conflict", "https://a.example.com", false)}}},
		{irKey: "gateway-1", route: &ir.HTTPRoute{Name: "a/stable", Security: stable}},
		// The same config under the name is shared.
		{irKey: "gateway-1", route: &ir.HTTPRoute{Name: "b/conflict-same", Security: &ir.SecurityFeatures{JWT: jwtFor("default/conflict", "https://a.example.com", false)}}},
		// A different config under the name is refused, whether the providers or
		// the mode differ.
		{irKey: "gateway-1", route: &ir.HTTPRoute{Name: "b/conflict", Security: &ir.SecurityFeatures{JWT: jwtFor("default/conflict", "https://b.example.com", false)}}, wantErr: true},
		{irKey: "gateway-1", route: &ir.HTTPRoute{Name: "b/conflict-missing", Security: &ir.SecurityFeatures{JWT: jwtFor("default/conflict", "https://a.example.com", true)}}, wantErr: true},
		{irKey: "gateway-1", route: &ir.HTTPRoute{Name: "b/stable", Security: stable}},
		// The same name in another xds IR is a different requirement_map.
		{irKey: "gateway-2", route: &ir.HTTPRoute{Name: "c/conflict", Security: &ir.SecurityFeatures{JWT: jwtFor("default/conflict", "https://c.example.com", false)}}},
	}

	names := newJWTRequirementNames()
	for _, tc := range tests {
		jwt := tc.route.Security.JWT
		err := names.record(tc.irKey, tc.route)
		if !tc.wantErr {
			require.NoError(t, err, tc.route.Name)
			require.Same(t, jwt, tc.route.Security.JWT, tc.route.Name)
			continue
		}
		require.ErrorContains(t, err, "default/conflict", tc.route.Name)
		// The refused route carries no JWT, so its requirement never reaches the
		// requirement_map.
		require.Nil(t, tc.route.Security.JWT, tc.route.Name)
	}
	// Refusing a route leaves the SecurityFeatures it shared untouched.
	require.NotNil(t, stable.JWT)
}

func TestJWTName(t *testing.T) {
	policyFor := func(namespace, name string) *egv1a1.SecurityPolicy {
		return &egv1a1.SecurityPolicy{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
			Spec: egv1a1.SecurityPolicySpec{
				MergeType: new(egv1a1.StrategicMerge),
				JWT:       &egv1a1.JWT{Providers: []egv1a1.JWTProvider{{Name: "example"}}},
			},
		}
	}
	routePolicy := policyFor("default", "policy-for-route")
	parentPolicy := policyFor("envoy-gateway", "policy-for-gateway")

	t.Run("policy", func(t *testing.T) {
		require.Equal(t, "default/policy-for-route", jwtName(routePolicy, &securityPolicyOwners{}))
	})

	t.Run("merged policy", func(t *testing.T) {
		// The merged policy keeps the route policy's metadata, which jwtName relies
		// on to name the route policy.
		merged, owners, err := mergeSecurityPolicy(routePolicy, parentPolicy)
		require.NoError(t, err)
		require.Equal(t, "default/policy-for-route+envoy-gateway/policy-for-gateway", jwtName(merged, owners))
		// The same route policy merged with another parent is another JWT.
		other, otherOwners, err := mergeSecurityPolicy(routePolicy, policyFor("envoy-gateway", "policy-for-listener"))
		require.NoError(t, err)
		require.NotEqual(t, jwtName(merged, owners), jwtName(other, otherOwners))
	})

	t.Run("bounded", func(t *testing.T) {
		// A 63-character namespace and a 253-character name, the Kubernetes maximums,
		// exceed the bound. The two parents differ only past the truncated prefix.
		long := func(last string) *egv1a1.SecurityPolicy {
			return policyFor(strings.Repeat("n", 63), strings.Repeat("p", 252)+last)
		}
		route := long("r")
		name := jwtName(route, buildSecurityPolicyOwners(route, long("a")))
		other := jwtName(route, buildSecurityPolicyOwners(route, long("b")))
		require.Len(t, name, maxJWTNameLength)
		require.Equal(t, name, jwtName(route, buildSecurityPolicyOwners(route, long("a"))))
		require.NotEqual(t, name, other)
	})
}

func Test_extAuthGRPCHashHeaders(t *testing.T) {
	headersTraffic := func(names ...string) *ir.TrafficFeatures {
		headers := make([]*egv1a1.Header, 0, len(names))
		for _, name := range names {
			headers = append(headers, &egv1a1.Header{Name: name})
		}
		return &ir.TrafficFeatures{ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
			LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{Headers: headers}},
		}}
	}

	tests := []struct {
		name    string
		traffic *ir.TrafficFeatures
		want    []string
	}{
		{name: "nil traffic", traffic: nil, want: nil},
		{name: "nil load balancer", traffic: &ir.TrafficFeatures{}, want: nil},
		{
			name: "nil consistent hash",
			traffic: &ir.TrafficFeatures{ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
				LoadBalancer: &ir.LoadBalancer{RoundRobin: &ir.RoundRobin{}},
			}},
			want: nil,
		},
		{
			name: "source IP consistent hash",
			traffic: &ir.TrafficFeatures{ClusterTrafficFeatures: ir.ClusterTrafficFeatures{
				LoadBalancer: &ir.LoadBalancer{ConsistentHash: &ir.ConsistentHash{SourceIP: new(true)}},
			}},
			want: nil,
		},
		{name: "header names are lowercased", traffic: headersTraffic("Authorization", "X-User-ID"), want: []string{"authorization", "x-user-id"}},
		{name: "pseudo-headers are skipped", traffic: headersTraffic(":authority", "x-user-id", ":path"), want: []string{"x-user-id"}},
		{name: "host is skipped in any case", traffic: headersTraffic("host", "x-user-id", "Host", "HOST"), want: []string{"x-user-id"}},
		{name: "all headers skipped", traffic: headersTraffic(":authority", "host"), want: nil},
		{name: "order is preserved", traffic: headersTraffic("x-b", "x-a", "x-c"), want: []string{"x-b", "x-a", "x-c"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, extAuthGRPCHashHeaders(tc.traffic))
		})
	}
}

func Test_hashHeadersInitialMetadata(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		want  []gwapiv1.HTTPHeader
	}{
		{name: "nil", names: nil, want: nil},
		{name: "empty", names: []string{}, want: nil},
		{
			name:  "copies each header from the client request",
			names: []string{"authorization", "x-user-id"},
			want: []gwapiv1.HTTPHeader{
				{Name: "x-eg-hash-authorization", Value: "%REQ(authorization)%"},
				{Name: "x-eg-hash-x-user-id", Value: "%REQ(x-user-id)%"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, hashHeadersInitialMetadata(tc.names))
		})
	}
}
