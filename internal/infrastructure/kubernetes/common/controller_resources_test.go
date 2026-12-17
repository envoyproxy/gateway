// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package common

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"

	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
)

func TestControllerResourcesReservedSecrets(t *testing.T) {
	r := ControllerResources{Name: "envoy-gateway"}
	for _, name := range []string{r.Name, scope.CASecretName, "other"} {
		ref := corev1.LocalObjectReference{Name: name}
		env := corev1.Container{Env: []corev1.EnvVar{{ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: ref},
		}}}}
		envFrom := corev1.Container{EnvFrom: []corev1.EnvFromSource{{
			SecretRef: &corev1.SecretEnvSource{LocalObjectReference: ref},
		}}}
		for kind, pod := range map[string]corev1.PodSpec{
			"volume": {Volumes: []corev1.Volume{{VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: name},
			}}}},
			"projected": {Volumes: []corev1.Volume{{VolumeSource: corev1.VolumeSource{
				Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{{
					Secret: &corev1.SecretProjection{LocalObjectReference: ref},
				}}},
			}}}},
			"env":         {Containers: []corev1.Container{env}},
			"envFrom":     {Containers: []corev1.Container{envFrom}},
			"initEnv":     {InitContainers: []corev1.Container{env}},
			"initEnvFrom": {InitContainers: []corev1.Container{envFrom}},
		} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				err := r.ValidatePodSpec(&pod)
				if name == "other" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, name)
				}
			})
		}
	}
}

func TestControllerResourcesServiceAccount(t *testing.T) {
	r := ControllerResources{ServiceAccountName: "controller", FullName: "eg"}
	for _, name := range []string{r.ServiceAccountName, r.FullName + "-certgen"} {
		t.Run(name, func(t *testing.T) {
			pod := &corev1.PodSpec{DeprecatedServiceAccount: name}
			require.ErrorContains(t, r.ValidatePodSpec(pod), name)
			pod.ServiceAccountName = "proxy"
			require.NoError(t, r.ValidatePodSpec(pod))
		})
	}
	r.ServiceAccountName = "default"
	require.ErrorContains(t, r.ValidatePodSpec(&corev1.PodSpec{}), "default")
}
