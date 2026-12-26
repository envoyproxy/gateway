// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package common

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/utils"
)

// ResourceKind indicates the main resources of envoy-ratelimit,
// but also the key for the uid of their ownerReference.
const (
	ResourceKindDeployment = "Deployment"
)

func GetPodDisruptionBudget(pdb *egv1a1.KubernetesPodDisruptionBudgetSpec,
	selector *metav1.LabelSelector, objectLabels map[string]string, nn *types.NamespacedName, ownerReferences []metav1.OwnerReference,
	disablePatch bool,
) (*policyv1.PodDisruptionBudget, error) {
	// If podDisruptionBudget config is nil, ignore PodDisruptionBudget.
	if pdb == nil {
		return nil, nil
	}

	pdbSpec := policyv1.PodDisruptionBudgetSpec{
		Selector: selector,
	}

	switch {
	case pdb.MinAvailable != nil:
		pdbSpec.MinAvailable = pdb.MinAvailable
	case pdb.MaxUnavailable != nil:
		pdbSpec.MaxUnavailable = pdb.MaxUnavailable
	default:
		pdbSpec.MinAvailable = &intstr.IntOrString{Type: intstr.Int, IntVal: 0}
	}

	podDisruptionBudget := &policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{
			Name:      nn.Name,
			Namespace: nn.Namespace,
			Labels:    objectLabels,
		},
		TypeMeta: metav1.TypeMeta{
			APIVersion: "policy/v1",
			Kind:       "PodDisruptionBudget",
		},
		Spec: pdbSpec,
	}

	podDisruptionBudget.OwnerReferences = append(podDisruptionBudget.OwnerReferences, ownerReferences...)

	// apply merge patch to PodDisruptionBudget
	podDisruptionBudget, err := apihelpers.ApplyPodDisruptionBudgetPatch(pdb, podDisruptionBudget, disablePatch)
	if err != nil {
		return nil, err
	}
	return podDisruptionBudget, nil
}

// ServiceAccountName returns the configured proxy service account name or defaultName without modifying the configuration.
func ServiceAccountName(config *egv1a1.EnvoyProxy, defaultName string) string {
	if config != nil && config.Spec.Provider != nil {
		provider := config.Spec.Provider
		if provider.Type == egv1a1.EnvoyProxyProviderTypeKubernetes && provider.Kubernetes != nil {
			if account := provider.Kubernetes.EnvoyServiceAccount; account != nil && account.Name != nil {
				return *account.Name
			}
		}
	}
	return defaultName
}

// defaultPodServiceAccountName is the account Kubernetes assigns to a pod that names none.
const defaultPodServiceAccountName = "default"

// PodServiceAccountName returns the service account a pod with spec runs as once admitted:
// serviceAccountName, else the deprecated serviceAccount alias, else the namespace default.
func PodServiceAccountName(spec *corev1.PodSpec) string {
	switch {
	case spec.ServiceAccountName != "":
		return spec.ServiceAccountName
	case spec.DeprecatedServiceAccount != "":
		return spec.DeprecatedServiceAccount
	default:
		return defaultPodServiceAccountName
	}
}

// ProxyServiceAccountName returns the service account the proxy pods run as: the configured
// or default account, as changed by the Deployment or DaemonSet patch unless patches are
// disabled. Only spec.template.spec of the patched workload matters, and merge patches set
// that field independently of the rest of the object, so the patch is applied to a workload
// holding only the account, exactly as the infrastructure provider applies it to the full one.
func ProxyServiceAccountName(config *egv1a1.EnvoyProxy, defaultName string, patchDisabled bool) (string, error) {
	name := ServiceAccountName(config, defaultName)
	if config == nil || config.Spec.Provider == nil || config.Spec.Provider.Type != egv1a1.EnvoyProxyProviderTypeKubernetes ||
		config.Spec.Provider.Kubernetes == nil {
		return name, nil
	}
	template := corev1.PodTemplateSpec{Spec: corev1.PodSpec{ServiceAccountName: name}}
	switch kube := config.Spec.Provider.Kubernetes; {
	case kube.EnvoyDaemonSet != nil:
		daemonSet, err := utils.MergeWithPatch(&appsv1.DaemonSet{Spec: appsv1.DaemonSetSpec{Template: template}}, kube.EnvoyDaemonSet.Patch, patchDisabled)
		if err != nil {
			return "", err
		}
		return PodServiceAccountName(&daemonSet.Spec.Template.Spec), nil
	case kube.EnvoyDeployment != nil:
		deployment, err := utils.MergeWithPatch(&appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: template}}, kube.EnvoyDeployment.Patch, patchDisabled)
		if err != nil {
			return "", err
		}
		return PodServiceAccountName(&deployment.Spec.Template.Spec), nil
	default:
		return name, nil
	}
}

// ProxyServiceAccount returns the service account of the gateway namespace mode
// proxy fleet published under irKey, or false if proxy is not that fleet or its
// workload patch cannot be applied, in which case no proxy pod is rendered either.
func ProxyServiceAccount(irKey string, proxy *ir.ProxyInfra, patchDisabled bool) (types.NamespacedName, bool) {
	if proxy == nil || proxy.Namespace == "" || proxy.Name == "" || irKey != proxy.Namespace+"/"+proxy.Name {
		return types.NamespacedName{}, false
	}
	name, err := ProxyServiceAccountName(proxy.Config, utils.GatewayResourceName(proxy.Name), patchDisabled)
	if err != nil || name == "" {
		return types.NamespacedName{}, false
	}
	return types.NamespacedName{Namespace: proxy.Namespace, Name: name}, true
}
