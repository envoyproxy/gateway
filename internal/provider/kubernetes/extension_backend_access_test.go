// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	authorizationv1 "k8s.io/api/authorization/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/resource"
	"github.com/envoyproxy/gateway/internal/logging"
)

func TestExtensionBackendAccessScope(t *testing.T) {
	gv := schema.GroupVersion{Group: "example.io", Version: "v1beta1"}
	gvk := gv.WithKind("CustomBackend")
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(gvk)
	explicitNamespaces := map[string]cache.Config{"team-b": {}, "team-a": {}}
	for _, tc := range []struct {
		name           string
		scope          meta.RESTScope
		cacheOpts      cache.Options
		selector       *metav1.LabelSelector
		roleNamespaces []string
		wantNamespaces []string
	}{
		{
			name:           "Roles in both configured namespaces",
			scope:          meta.RESTScopeNamespace,
			cacheOpts:      cache.Options{DefaultNamespaces: explicitNamespaces},
			roleNamespaces: []string{"team-a", "team-b"},
			wantNamespaces: []string{"team-a", "team-b"},
		},
		{
			name:  "per-kind namespace override",
			scope: meta.RESTScopeNamespace,
			cacheOpts: cache.Options{
				DefaultNamespaces: explicitNamespaces,
				ByObject:          map[client.Object]cache.ByObject{obj: {Namespaces: map[string]cache.Config{"other": {}}}},
			},
			roleNamespaces: []string{"other"},
			wantNamespaces: []string{"other"},
		},
		{
			name:  "per-kind empty namespace map overrides explicit defaults",
			scope: meta.RESTScopeNamespace,
			cacheOpts: cache.Options{
				DefaultNamespaces: explicitNamespaces,
				ByObject:          map[client.Object]cache.ByObject{obj: {Namespaces: map[string]cache.Config{}}},
			},
			roleNamespaces: []string{""},
			wantNamespaces: []string{""},
		},
		{
			name:           "all namespaces",
			scope:          meta.RESTScopeNamespace,
			roleNamespaces: []string{""},
			wantNamespaces: []string{""},
		},
		{
			name:           "namespace selector leaves the watch open to future matching namespaces",
			scope:          meta.RESTScopeNamespace,
			selector:       &metav1.LabelSelector{MatchLabels: map[string]string{"env": "test"}},
			roleNamespaces: []string{"team-a"},
			wantNamespaces: []string{""},
		},
		{
			name:           "cluster-scoped resource with an explicit namespace cache",
			scope:          meta.RESTScopeRoot,
			cacheOpts:      cache.Options{DefaultNamespaces: explicitNamespaces},
			roleNamespaces: []string{""},
			wantNamespaces: []string{""},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{gv})
			mapper.AddSpecific(gvk, gv.WithResource("specialbackends"), gv.WithResource("specialbackend"), tc.scope)
			roleNamespaces := sets.New(tc.roleNamespaces...)
			reviewed := map[string][]string{}
			c := fake.NewClientBuilder().WithRESTMapper(mapper).WithInterceptorFuncs(interceptor.Funcs{
				Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
					review := obj.(*authorizationv1.SelfSubjectAccessReview)
					attrs := review.Spec.ResourceAttributes
					require.Equal(t, gv.Group, attrs.Group)
					require.Equal(t, gv.Version, attrs.Version)
					require.Equal(t, "specialbackends", attrs.Resource)
					require.Empty(t, attrs.Name)
					reviewed[attrs.Namespace] = append(reviewed[attrs.Namespace], attrs.Verb)
					review.Status.Allowed = roleNamespaces.Has(attrs.Namespace)
					return nil
				},
			}).Build()
			r := &gatewayAPIReconciler{
				log:            logging.DefaultLogger(io.Discard, egv1a1.LogLevelInfo),
				namespace:      "envoy-gateway-system",
				namespaceLabel: tc.selector,
			}
			allowed, err := r.canWatchExtensionBackend(t.Context(), c, &tc.cacheOpts, gvk)
			require.NoError(t, err)
			require.Equal(t, roleNamespaces.HasAll(tc.wantNamespaces...), allowed)
			require.Len(t, reviewed, len(tc.wantNamespaces))
			for _, ns := range tc.wantNamespaces {
				verbs := []string{"list"}
				if roleNamespaces.Has(ns) {
					verbs = append(verbs, "watch")
				}
				require.Equal(t, verbs, reviewed[ns])
			}
		})
	}
}

func TestCheckExtensionBackendResources(t *testing.T) {
	gv := schema.GroupVersion{Group: "example.io", Version: "v1"}
	deniedList, deniedWatch := gv.WithKind("ListDeniedBackend"), gv.WithKind("WatchDeniedBackend")
	allowed, absent, filter := gv.WithKind("AllowedBackend"), gv.WithKind("AbsentBackend"), gv.WithKind("NormalFilter")
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{gv})
	mapper.AddSpecific(deniedList, gv.WithResource("listbackends"), gv.WithResource("listbackend"), meta.RESTScopeNamespace)
	mapper.AddSpecific(deniedWatch, gv.WithResource("watchbackends"), gv.WithResource("watchbackend"), meta.RESTScopeNamespace)
	mapper.AddSpecific(allowed, gv.WithResource("allowedbackends"), gv.WithResource("allowedbackend"), meta.RESTScopeNamespace)
	listCalls := []schema.GroupVersionKind{}
	c := fake.NewClientBuilder().WithRESTMapper(mapper).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
			review := obj.(*authorizationv1.SelfSubjectAccessReview)
			attrs := review.Spec.ResourceAttributes
			switch attrs.Resource {
			case "listbackends":
				require.Equal(t, "list", attrs.Verb)
			case "watchbackends":
				review.Status.Allowed = attrs.Verb == "list" || attrs.Namespace == "team-a"
			case "allowedbackends":
				review.Status.Allowed = true
			default:
				t.Fatalf("unexpected permission review for %v", attrs)
			}
			return nil
		},
		List: func(_ context.Context, _ client.WithWatch, list client.ObjectList, _ ...client.ListOption) error {
			gvk := list.GetObjectKind().GroupVersionKind()
			listCalls = append(listCalls, gvk)
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(gvk)
			u.SetName("loaded")
			list.(*unstructured.UnstructuredList).Items = []unstructured.Unstructured{*u}
			return nil
		},
	}).Build()
	var logs bytes.Buffer
	r := &gatewayAPIReconciler{
		client:         c,
		log:            logging.DefaultLogger(&logs, egv1a1.LogLevelWarn),
		extBackendGVKs: []schema.GroupVersionKind{deniedList, deniedWatch, absent, allowed},
		extGVKs:        []schema.GroupVersionKind{filter},
	}
	opts := cache.Options{DefaultNamespaces: map[string]cache.Config{"team-a": {}, "team-b": {}}}
	require.NoError(t, r.checkExtensionBackendResources(t.Context(), c, &opts, func(kind, groupVersion string) (bool, error) {
		require.Equal(t, gv.String(), groupVersion)
		return kind != absent.Kind, nil
	}))
	require.Equal(t, sets.New(allowed), r.extBackendAvailable)
	require.Contains(t, logs.String(), "Skipping extension backend resource because Kubernetes denied access")
	require.Contains(t, logs.String(), `"verb": "watch", "namespace": "team-b"`)

	backends, err := r.getExtensionBackendResources(t.Context())
	require.NoError(t, err)
	require.Len(t, backends, 1)
	require.Equal(t, allowed, backends[0].GroupVersionKind())
	filters, err := r.getExtensionRefFilters(t.Context())
	require.NoError(t, err)
	require.Len(t, filters, 1)
	require.Equal(t, filter, filters[0].GroupVersionKind())
	tree := &resource.Resources{}
	require.NoError(t, r.processExtensionServerPolicies(t.Context(), tree))
	require.NoError(t, r.processExtensionSecrets(t.Context(), tree))
	require.Equal(t, []schema.GroupVersionKind{allowed, filter}, listCalls)

	// A denied optional backend must not disable a required policy for the same kind.
	r.extServerPolicies = []schema.GroupVersionKind{deniedWatch}
	require.ErrorContains(t, r.checkExtensionBackendResources(t.Context(), c, &opts, func(kind, _ string) (bool, error) {
		return kind != absent.Kind, nil
	}), "required by another extension resource role")
}

func TestExtensionBackendAccessReviewErrors(t *testing.T) {
	gv := schema.GroupVersion{Group: "example.io", Version: "v1"}
	gvk := gv.WithKind("CustomBackend")
	mapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{gv})
	mapper.Add(gvk, meta.RESTScopeNamespace)
	for _, tc := range []struct {
		name       string
		status     authorizationv1.SubjectAccessReviewStatus
		createErr  error
		wantErr    string
		wantChecks int
		wantAllow  bool
	}{
		{
			name:       "cannot create the review",
			createErr:  kerrors.NewForbidden(authorizationv1.Resource("selfsubjectaccessreviews"), "", errors.New("review forbidden")),
			wantErr:    "create SelfSubjectAccessReview",
			wantChecks: 1,
		},
		{
			name:       "evaluation error with no decision",
			status:     authorizationv1.SubjectAccessReviewStatus{EvaluationError: "authorizer unavailable"},
			wantErr:    "indeterminate authorization",
			wantChecks: 1,
		},
		{
			name:       "explicit allow despite evaluation error",
			status:     authorizationv1.SubjectAccessReviewStatus{Allowed: true, EvaluationError: "another authorizer unavailable"},
			wantChecks: 2,
			wantAllow:  true,
		},
		{
			name:       "transient error is retried",
			createErr:  kerrors.NewServiceUnavailable("retry review"),
			status:     authorizationv1.SubjectAccessReviewStatus{Allowed: true},
			wantChecks: 3,
			wantAllow:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checks := 0
			c := fake.NewClientBuilder().WithRESTMapper(mapper).WithInterceptorFuncs(interceptor.Funcs{
				Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
					checks++
					if checks == 1 && tc.createErr != nil {
						return tc.createErr
					}
					obj.(*authorizationv1.SelfSubjectAccessReview).Status = tc.status
					return nil
				},
			}).Build()
			r := &gatewayAPIReconciler{log: logging.DefaultLogger(io.Discard, egv1a1.LogLevelInfo)}
			allowed, err := r.canWatchExtensionBackend(t.Context(), c, &cache.Options{}, gvk)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
			require.Equal(t, tc.wantChecks, checks)
			require.Equal(t, tc.wantAllow, allowed)
		})
	}
}
