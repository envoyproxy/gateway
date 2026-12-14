// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package common

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"

	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
)

// ControllerResources identifies resources reserved for the controller in its namespace.
type ControllerResources struct {
	Name               string
	FullName           string // Helm release fullname used by certgen.
	ServiceAccountName string
}

// ValidatePodSpec rejects references to controller resources in a managed pod.
func (r ControllerResources) ValidatePodSpec(pod *corev1.PodSpec) error {
	account := PodServiceAccountName(pod)
	if (r.ServiceAccountName != "" && account == r.ServiceAccountName) ||
		(r.FullName != "" && account == r.FullName+"-certgen") {
		return fmt.Errorf("serviceAccountName %q is reserved for the Envoy Gateway controller "+
			"and cannot be used in a gateway deployment", account)
	}
	for i := range pod.Volumes {
		vol := &pod.Volumes[i]
		if vol.Secret != nil && r.reservedSecret(vol.Secret.SecretName) {
			return fmt.Errorf("volume %q references secret %q which is reserved for the Envoy Gateway controller",
				vol.Name, vol.Secret.SecretName)
		}
		if vol.ConfigMap != nil &&
			(vol.ConfigMap.Name == r.Name || vol.ConfigMap.Name == r.Name+"-config") {
			return fmt.Errorf("volume %q references configmap %q which is reserved for the Envoy Gateway controller",
				vol.Name, vol.ConfigMap.Name)
		}
		if vol.Projected != nil {
			for _, src := range vol.Projected.Sources {
				if src.Secret != nil && r.reservedSecret(src.Secret.Name) {
					return fmt.Errorf("volume %q references secret %q which is reserved for the Envoy Gateway controller",
						vol.Name, src.Secret.Name)
				}
				if src.ConfigMap != nil &&
					(src.ConfigMap.Name == r.Name || src.ConfigMap.Name == r.Name+"-config") {
					return fmt.Errorf("volume %q references configmap %q which is reserved for the Envoy Gateway controller",
						vol.Name, src.ConfigMap.Name)
				}
			}
		}
	}
	for _, containers := range [][]corev1.Container{pod.Containers, pod.InitContainers} {
		for i := range containers {
			c := &containers[i]
			for _, env := range c.Env {
				if env.ValueFrom == nil {
					continue
				}
				if env.ValueFrom.SecretKeyRef != nil &&
					r.reservedSecret(env.ValueFrom.SecretKeyRef.Name) {
					return fmt.Errorf("env var %q in container %q references secret %q which is reserved for the Envoy Gateway controller",
						env.Name, c.Name, env.ValueFrom.SecretKeyRef.Name)
				}
				if env.ValueFrom.ConfigMapKeyRef != nil &&
					(env.ValueFrom.ConfigMapKeyRef.Name == r.Name ||
						env.ValueFrom.ConfigMapKeyRef.Name == r.Name+"-config") {
					return fmt.Errorf("env var %q in container %q references configmap %q which is reserved for the Envoy Gateway controller",
						env.Name, c.Name, env.ValueFrom.ConfigMapKeyRef.Name)
				}
			}
			for _, envFrom := range c.EnvFrom {
				if envFrom.SecretRef != nil && r.reservedSecret(envFrom.SecretRef.Name) {
					return fmt.Errorf("envFrom in container %q references secret %q which is reserved for the Envoy Gateway controller",
						c.Name, envFrom.SecretRef.Name)
				}
				if envFrom.ConfigMapRef != nil &&
					(envFrom.ConfigMapRef.Name == r.Name ||
						envFrom.ConfigMapRef.Name == r.Name+"-config") {
					return fmt.Errorf("envFrom in container %q references configmap %q which is reserved for the Envoy Gateway controller",
						c.Name, envFrom.ConfigMapRef.Name)
				}
			}
		}
	}
	return nil
}

func (r ControllerResources) reservedSecret(name string) bool {
	return name == r.Name || name == scope.CASecretName
}
