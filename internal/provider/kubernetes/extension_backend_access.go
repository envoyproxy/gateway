// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"maps"
	"slices"

	authorizationv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
)

// checkExtensionBackendResources runs before registering any extension informer.
// A cached read can also start an informer, so both the watch and read paths use
// the results of this check.
func (r *gatewayAPIReconciler) checkExtensionBackendResources(ctx context.Context, c client.Client, cacheOpts *cache.Options,
	checkCRD func(kind, groupVersion string) (bool, error),
) error {
	r.extBackendAvailable = sets.New[schema.GroupVersionKind]()
	for _, gvk := range r.extBackendGVKs {
		exists, err := checkCRD(gvk.Kind, gvk.GroupVersion().String())
		if err != nil {
			return err
		}
		if !exists {
			r.log.Info("backend resource CRD not found, skipping watch", "resource", gvk.String())
			continue
		}

		allowed, err := r.canWatchExtensionBackend(ctx, c, cacheOpts, gvk)
		if err != nil {
			return fmt.Errorf("check access to extension backend %s: %w", gvk, err)
		}
		if allowed {
			r.extBackendAvailable.Insert(gvk)
		} else if slices.Contains(r.extGVKs, gvk) || slices.Contains(r.extServerPolicies, gvk) || slices.Contains(r.extSecretGVKs, gvk) {
			// Only the backend role is optional. Other roles for this kind still need its informer.
			return fmt.Errorf("cannot watch %s required by another extension resource role", gvk)
		}
	}

	return nil
}

func (r *gatewayAPIReconciler) canWatchExtensionBackend(ctx context.Context, c client.Client, cacheOpts *cache.Options,
	gvk schema.GroupVersionKind,
) (bool, error) {
	mapping, err := c.RESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		return false, fmt.Errorf("resolve REST mapping: %w", err)
	}

	namespaces, err := extensionBackendCacheNamespaces(c, cacheOpts, mapping)
	if err != nil {
		return false, err
	}
	for _, namespace := range namespaces {
		for _, verb := range []string{"list", "watch"} {
			attrs := &authorizationv1.ResourceAttributes{
				Group:     mapping.Resource.Group,
				Version:   mapping.Resource.Version,
				Resource:  mapping.Resource.Resource,
				Verb:      verb,
				Namespace: namespace,
			}
			var status authorizationv1.SubjectAccessReviewStatus
			err := retry.OnError(retry.DefaultBackoff, func(err error) bool {
				return ctx.Err() == nil && isTransientError(err)
			}, func() error {
				review := &authorizationv1.SelfSubjectAccessReview{Spec: authorizationv1.SelfSubjectAccessReviewSpec{ResourceAttributes: attrs}}
				if err := c.Create(ctx, review); err != nil {
					return err
				}
				status = review.Status
				return nil
			})
			if err != nil {
				return false, fmt.Errorf("create SelfSubjectAccessReview for %s (namespace %q): %w", verb, namespace, err)
			}
			if status.Allowed {
				continue
			}
			if !status.Denied && status.EvaluationError != "" {
				return false, fmt.Errorf("indeterminate authorization for %s (namespace %q): %s", verb, namespace, status.EvaluationError)
			}
			r.log.Sugar().Warnw("Skipping extension backend resource because Kubernetes denied access",
				"resource", gvk.String(), "verb", verb, "namespace", namespace, "scope", mapping.Scope.Name(), "reason", status.Reason)
			return false, nil
		}
	}
	return true, nil
}

func extensionBackendCacheNamespaces(c client.Client, opts *cache.Options, mapping *meta.RESTMapping) ([]string, error) {
	switch mapping.Scope.Name() {
	case meta.RESTScopeNameRoot:
		return []string{""}, nil
	case meta.RESTScopeNameNamespace:
	default:
		return nil, fmt.Errorf("unsupported REST scope %q", mapping.Scope.Name())
	}

	namespaces := opts.DefaultNamespaces
	for obj, config := range opts.ByObject {
		gvk, err := apiutil.GVKForObject(obj, c.Scheme())
		if err != nil {
			return nil, fmt.Errorf("resolve cache options for %T: %w", obj, err)
		}
		if gvk == mapping.GroupVersionKind && config.Namespaces != nil {
			namespaces = config.Namespaces
			break
		}
	}
	if len(namespaces) == 0 {
		// Namespace label selection filters cached objects and events after the
		// informer receives them. The underlying ListWatch still spans all namespaces.
		return []string{cache.AllNamespaces}, nil
	}
	return slices.Sorted(maps.Keys(namespaces)), nil
}
