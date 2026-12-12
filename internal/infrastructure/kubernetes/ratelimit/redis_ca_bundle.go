// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ratelimit

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

const redisCAKey = "ca.crt"

// BuildRedisCABundle reads the `ca.crt` key of every object referenced by
// rateLimit.backend.redis.tls.caCertificateRefs and merges them into a single PEM bundle,
// because the rate limit service only reads one CA file.
func BuildRedisCABundle(ctx context.Context, cl client.Client, rateLimit *egv1a1.RateLimit, namespace string) (string, error) {
	if rateLimit == nil || rateLimit.Backend.Redis == nil || rateLimit.Backend.Redis.TLS == nil {
		return "", nil
	}

	var bundle strings.Builder
	for _, ref := range rateLimit.Backend.Redis.TLS.CACertificateRefs {
		key := types.NamespacedName{Namespace: namespace, Name: string(ref.Name)}
		var data string
		switch string(ref.Kind) {
		case "ConfigMap":
			cm := &corev1.ConfigMap{}
			if err := cl.Get(ctx, key, cm); err != nil {
				return "", fmt.Errorf("failed to get ConfigMap %s in namespace %s: %w", ref.Name, namespace, err)
			}
			data = cm.Data[redisCAKey]
		case "Secret":
			secret := &corev1.Secret{}
			if err := cl.Get(ctx, key, secret); err != nil {
				return "", fmt.Errorf("failed to get Secret %s in namespace %s: %w", ref.Name, namespace, err)
			}
			data = string(secret.Data[redisCAKey])
		default:
			return "", fmt.Errorf("unsupported kind %q for redis tls caCertificateRefs; only ConfigMap and Secret are supported", ref.Kind)
		}
		if strings.TrimSpace(data) == "" {
			return "", fmt.Errorf("%s %s in namespace %s has no %q key or it is empty", ref.Kind, ref.Name, namespace, redisCAKey)
		}
		bundle.WriteString(strings.TrimSpace(data))
		bundle.WriteString("\n")
	}
	return bundle.String(), nil
}

// RedisCABundleConfigMap returns the ConfigMap that holds the merged Redis CA bundle,
// or nil if there is no bundle.
func (r *ResourceRender) RedisCABundleConfigMap(bundle string) *corev1.ConfigMap {
	if bundle == "" {
		return nil
	}
	return &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{
			Kind:       "ConfigMap",
			APIVersion: "v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       r.Namespace(),
			Name:            RedisTLSCABundleConfigMapName,
			Labels:          rateLimitLabels(),
			OwnerReferences: r.ownerReferences(),
		},
		Data: map[string]string{redisCAKey: bundle},
	}
}
