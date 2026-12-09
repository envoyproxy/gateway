// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	applyappsv1 "k8s.io/client-go/applyconfigurations/apps/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
)

const rateLimitReplicasFieldManager = "envoy-gateway-ratelimit-replicas"

// handoffRateLimitReplicas returns the version from which Envoy Gateway can
// safely omit replicas in its apply.
func (i *Infra) handoffRateLimitReplicas(ctx context.Context, deployment *appsv1.Deployment) (string, error) {
	owned, err := applyappsv1.ExtractDeployment(deployment, envoyGatewayFieldManager)
	if err != nil {
		return "", fmt.Errorf("failed to extract rate limit deployment field ownership: %w", err)
	}
	if owned.Spec == nil || owned.Spec.Replicas == nil {
		return deployment.ResourceVersion, nil
	}

	// Share ownership at the current value so omitting replicas does not reset
	// them to the API default. An HPA scale change takes ownership of the field.
	handoff := applyappsv1.Deployment(deployment.Name, deployment.Namespace).
		WithUID(deployment.UID).
		WithResourceVersion(deployment.ResourceVersion).
		WithSpec(applyappsv1.DeploymentSpec().WithReplicas(*owned.Spec.Replicas))
	if err := i.Client.Apply(ctx, handoff, client.FieldOwner(rateLimitReplicasFieldManager)); err != nil {
		return "", fmt.Errorf("failed to hand off rate limit deployment replicas: %w", err)
	}
	return *handoff.ResourceVersion, nil
}

// CreateOrUpdateRateLimitInfra creates the managed kube rate limit infra, if it doesn't exist.
func (i *Infra) CreateOrUpdateRateLimitInfra(ctx context.Context) error {
	if err := ratelimit.Validate(ctx, i.Client.Client, i.EnvoyGateway, i.ControllerNamespace); err != nil {
		return err
	}

	// Create ratelimit infra requires the uid of owner reference.
	ownerReferenceUID := make(map[string]types.UID)
	key := types.NamespacedName{
		Namespace: i.ControllerNamespace,
		Name:      "envoy-gateway",
	}

	serviceUID, err := i.Client.GetUID(ctx, key, &corev1.Service{})
	if err != nil {
		return err
	}
	ownerReferenceUID[ratelimit.ResourceKindService] = serviceUID

	deploymentUID, err := i.Client.GetUID(ctx, key, &appsv1.Deployment{})
	if err != nil {
		return err
	}
	ownerReferenceUID[ratelimit.ResourceKindDeployment] = deploymentUID

	serviceAccountUID, err := i.Client.GetUID(ctx, key, &corev1.ServiceAccount{})
	if err != nil {
		return err
	}
	ownerReferenceUID[ratelimit.ResourceKindServiceAccount] = serviceAccountUID

	r := ratelimit.NewResourceRender(i.ControllerNamespace, i.EnvoyGateway, ownerReferenceUID)
	return i.createOrUpdate(ctx, r)
}

// DeleteRateLimitInfra removes the managed kube infra, if it doesn't exist.
func (i *Infra) DeleteRateLimitInfra(ctx context.Context) error {
	// Delete ratelimit infra do not require the uid of owner reference.
	r := ratelimit.NewResourceRender(i.ControllerNamespace, i.EnvoyGateway, nil)
	return i.delete(ctx, r)
}
