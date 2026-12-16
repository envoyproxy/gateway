// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubejwt

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// testServiceAccountUID returns the UID the fake TokenReview server reports for username.
func testServiceAccountUID(username string) string {
	return "uid-" + username
}

// testUser returns a pod-bound service account user for pod-1.
func testUser(username string) authenticationv1.UserInfo {
	return authenticationv1.UserInfo{
		Username: username,
		UID:      testServiceAccountUID(username),
		Groups:   []string{"system:serviceaccounts"},
		Extra: map[string]authenticationv1.ExtraValue{
			serviceaccount.PodNameKey: {"pod-1"},
		},
	}
}

// fakeTokenReviewer serves TokenReviews from a status that tests can change
// while streams are open, and counts the reviews it served.
type fakeTokenReviewer struct {
	mu      sync.Mutex
	status  authenticationv1.TokenReviewStatus
	reviews int
}

func (f *fakeTokenReviewer) set(s *authenticationv1.TokenReviewStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = *s
}

func (f *fakeTokenReviewer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reviews
}

func newFakeTokenReviewer(t *testing.T, s *authenticationv1.TokenReviewStatus) (*kubernetes.Clientset, *fakeTokenReviewer) {
	t.Helper()
	reviewer := &fakeTokenReviewer{status: *s}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/apis/authentication.k8s.io/v1/tokenreviews", r.URL.Path)
		reviewer.mu.Lock()
		reviewer.reviews++
		current := reviewer.status
		reviewer.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode(&authenticationv1.TokenReview{
			TypeMeta: metav1.TypeMeta{APIVersion: "authentication.k8s.io/v1", Kind: "TokenReview"},
			Status:   current,
		})
		assert.NoError(t, err)
	}))
	t.Cleanup(server.Close)
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	return clientset, reviewer
}

func newTestTokenReviewClient(t *testing.T, username string) *kubernetes.Clientset {
	t.Helper()
	clientset, _ := newFakeTokenReviewer(t, &authenticationv1.TokenReviewStatus{Authenticated: true, User: testUser(username)})
	return clientset
}

func TestValidateKubeJWTServiceAccount(t *testing.T) {
	const expected = "system:serviceaccount:tenant-a:gateway-1"
	for _, tt := range []struct {
		name     string
		username string
		wantCode codes.Code
	}{
		{name: "expected service account", username: expected, wantCode: codes.OK},
		{name: "same name in another namespace", username: "system:serviceaccount:tenant-b:gateway-1", wantCode: codes.PermissionDenied},
		{name: "another account in same namespace", username: "system:serviceaccount:tenant-a:gateway-2", wantCode: codes.PermissionDenied},
		{name: "missing username", wantCode: codes.PermissionDenied},
		{name: "non service account username", username: "tenant-a:gateway-1", wantCode: codes.PermissionDenied},
	} {
		t.Run(tt.name, func(t *testing.T) {
			interceptor := newTestInterceptor(t)
			interceptor.clientset = newTestTokenReviewClient(t, tt.username)
			interceptor.audience = "envoy-gateway"
			user, err := interceptor.validateKubeJWT(context.Background(), "test-token", "pod-1", expected)
			require.Equal(t, tt.wantCode, status.Code(err))
			if tt.wantCode == codes.OK {
				require.Equal(t, testServiceAccountUID(expected), user.UID)
			}
		})
	}
}

func TestValidateKubeJWTPodName(t *testing.T) {
	const username = "system:serviceaccount:tenant-a:gateway-1"
	tests := []struct {
		name    string
		noExtra bool
		extra   map[string]authenticationv1.ExtraValue
		wantErr string
	}{
		{
			// A successful review without user.extra must not let the caller
			// choose its own pod name.
			name:    "missing extra",
			noExtra: true,
			wantErr: "pod name not found in token review response",
		},
		{
			name:    "empty extra",
			extra:   map[string]authenticationv1.ExtraValue{},
			wantErr: "pod name not found in token review response",
		},
		{
			name: "credential ID without pod name",
			extra: map[string]authenticationv1.ExtraValue{
				"authentication.kubernetes.io/credential-id": {"JTI=test-credential"},
			},
			wantErr: "pod name not found in token review response",
		},
		{
			name: "nil pod names",
			extra: map[string]authenticationv1.ExtraValue{
				serviceaccount.PodNameKey: nil,
			},
			wantErr: "pod name not found in token review response",
		},
		{
			name: "empty pod names",
			extra: map[string]authenticationv1.ExtraValue{
				serviceaccount.PodNameKey: {},
			},
			wantErr: "pod name not found in token review response",
		},
		{
			name: "empty pod name",
			extra: map[string]authenticationv1.ExtraValue{
				serviceaccount.PodNameKey: {""},
			},
			wantErr: "pod name not found in token review response",
		},
		{
			name: "mismatched pod name",
			extra: map[string]authenticationv1.ExtraValue{
				serviceaccount.PodNameKey: {"pod-2"},
			},
			wantErr: "pod name mismatch: expected pod-1, got pod-2",
		},
		{
			name: "matching pod name",
			extra: map[string]authenticationv1.ExtraValue{
				serviceaccount.PodNameKey: {"pod-1"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user := testUser(username)
			user.Extra = tt.extra
			if tt.noExtra {
				user.Extra = nil
			}
			clientset, _ := newFakeTokenReviewer(t, &authenticationv1.TokenReviewStatus{Authenticated: true, User: user})
			interceptor := &JWTAuthInterceptor{
				clientset: clientset,
				audience:  "envoy-gateway",
			}

			_, err := interceptor.validateKubeJWT(context.Background(), "test-token", "pod-1", username)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Equal(t, codes.Unauthenticated, status.Code(err))
				assert.Equal(t, tt.wantErr, status.Convert(err).Message())
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateKubeJWTServiceAccountUID(t *testing.T) {
	const username = "system:serviceaccount:tenant-a:gateway-1"
	user := testUser(username)
	user.UID = ""
	clientset, _ := newFakeTokenReviewer(t, &authenticationv1.TokenReviewStatus{Authenticated: true, User: user})
	interceptor := &JWTAuthInterceptor{clientset: clientset, audience: "envoy-gateway"}

	_, err := interceptor.validateKubeJWT(context.Background(), "test-token", "pod-1", username)
	require.Equal(t, codes.Unauthenticated, status.Code(err))
	assert.Equal(t, "service account UID not found in token review response", status.Convert(err).Message())
}
