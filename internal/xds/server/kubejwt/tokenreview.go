// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubejwt

import (
	"context"
	"fmt"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// GetKubernetesClient creates a Kubernetes client using in-cluster configuration.
func GetKubernetesClient() (*kubernetes.Clientset, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to create in-cluster config: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create Kubernetes client: %w", err)
	}

	return clientset, nil
}

// validateKubeJWT reviews token and checks that it belongs to expectedServiceAccount and to
// the pod named nodeID. It returns the reviewed user, whose UID identifies the service account.
func (i *JWTAuthInterceptor) validateKubeJWT(ctx context.Context, token, nodeID, expectedServiceAccount string) (*authenticationv1.UserInfo, error) {
	tokenReview := &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{
			Token:     token,
			Audiences: []string{i.audience},
		},
	}

	tokenReview, err := i.clientset.AuthenticationV1().TokenReviews().Create(ctx, tokenReview, metav1.CreateOptions{})
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to call TokenReview API to verify service account JWT: %v", err)
	}

	if tokenReview.Status.Error != "" {
		return nil, status.Errorf(codes.Unauthenticated, "token review found error: %s", tokenReview.Status.Error)
	}

	if !slices.Contains(tokenReview.Status.User.Groups, "system:serviceaccounts") {
		return nil, status.Error(codes.Unauthenticated, "the token is not a service account")
	}

	if !tokenReview.Status.Authenticated {
		return nil, status.Error(codes.Unauthenticated, "token is not authenticated")
	}

	if tokenReview.Status.User.Username != expectedServiceAccount {
		return nil, status.Error(codes.PermissionDenied, "service account is not authorized for node cluster")
	}

	// The UID pins the reviewed service account, so a stream cannot be carried
	// over to a recreated account with the same name.
	if tokenReview.Status.User.UID == "" {
		return nil, status.Error(codes.Unauthenticated, "service account UID not found in token review response")
	}

	// Check if the node ID in the request matches the pod name in the token review response.
	// This is used to prevent a client from accessing the xDS resource of another one.
	// Only pod-bound tokens carry the pod name, so a token without one is rejected.
	podName := tokenReview.Status.User.Extra[serviceaccount.PodNameKey]
	if len(podName) == 0 || podName[0] == "" {
		return nil, status.Error(codes.Unauthenticated, "pod name not found in token review response")
	}
	if podName[0] != nodeID {
		return nil, status.Errorf(codes.Unauthenticated, "pod name mismatch: expected %s, got %s", nodeID, podName[0])
	}

	return &tokenReview.Status.User, nil
}
