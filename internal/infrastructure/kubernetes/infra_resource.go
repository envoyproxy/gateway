// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/gatewayapi"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/proxy"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
	"github.com/envoyproxy/gateway/internal/metrics"
	labelsutil "github.com/envoyproxy/gateway/internal/utils/labels"
)

// applyIfOwned skips the apply when the resource would hijack an unrelated,
// pre-existing resource in GatewayNamespace mode (see checkOwnership).
func (i *Infra) applyIfOwned(ctx context.Context, obj client.Object) error {
	if err := i.checkOwnership(ctx, obj); err != nil {
		return err
	}
	return i.Client.ServerSideApply(ctx, obj)
}

// createOrUpdateServiceAccount creates a ServiceAccount in the kube api server based on the
// provided ResourceRender, if it doesn't exist and updates it if it does.
func (i *Infra) createOrUpdateServiceAccount(ctx context.Context, r ResourceRender) (err error) {
	var (
		sa        *corev1.ServiceAccount
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("ServiceAccount"),
			nameLabel.Value(r.Name()),
			namespaceLabel.Value(r.Namespace()),
		}
	)

	defer func() {
		if err == nil {
			resourceApplyDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceApplyTotal.WithSuccess(labels...).Increment()
		} else {
			resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}

		if sa != nil {
			deleteErr := i.Client.DeleteAllExcept(ctx, &corev1.ServiceAccountList{}, client.ObjectKey{
				Namespace: sa.Namespace,
				Name:      sa.Name,
			}, &client.ListOptions{
				Namespace:     sa.Namespace,
				LabelSelector: r.LabelSelector(),
			})

			if deleteErr != nil {
				i.logger.Error(deleteErr, "failed to delete all except serviceaccount", "name", sa.Name)
			}
		}
	}()

	if sa, err = r.ServiceAccount(); err != nil {
		resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		return err
	}

	return i.applyIfOwned(ctx, sa)
}

// createOrUpdateConfigMap creates a ConfigMap in the Kube api server based on the provided
// ResourceRender, if it doesn't exist and updates it if it does.
func (i *Infra) createOrUpdateConfigMap(ctx context.Context, r ResourceRender) (err error) {
	var caCert string
	if apihelpers.GatewayNamespaceMode(i.EnvoyGateway) {
		caCert = i.getEnvoyGatewayCA(ctx)
	}

	var (
		cm        *corev1.ConfigMap
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("ConfigMap"),
			nameLabel.Value(r.Name()),
			namespaceLabel.Value(r.Namespace()),
		}
	)

	if cm, err = r.ConfigMap(caCert); err != nil {
		resourceApplyTotal.WithFailure(metrics.StatusFailure, labels...).Increment()
		return err
	}

	if cm == nil {
		return nil
	}

	defer func() {
		if err == nil {
			resourceApplyDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceApplyTotal.WithSuccess(labels...).Increment()
		} else {
			resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.applyIfOwned(ctx, cm)
}

// createOrUpdateDeployment creates a Deployment in the kube api server based on the provided
// ResourceRender, if it doesn't exist and updates it if it does.
func (i *Infra) createOrUpdateDeployment(ctx context.Context, r ResourceRender) (err error) {
	var (
		deployment *appsv1.Deployment
		startTime  = time.Now()
		labels     = []metrics.LabelValue{
			kindLabel.Value("Deployment"),
			nameLabel.Value(r.Name()),
			namespaceLabel.Value(r.Namespace()),
		}
	)

	if deployment, err = r.Deployment(); err != nil {
		resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		return err
	}

	// delete the deployment and return early
	// this handles the case where a daemonset has been
	// configured.
	if deployment == nil {
		return i.deleteDeployment(ctx, r)
	}

	defer func() {
		deleteErr := i.Client.DeleteAllExcept(ctx, &appsv1.DeploymentList{}, client.ObjectKey{
			Namespace: deployment.Namespace,
			Name:      deployment.Name,
		}, &client.ListOptions{
			Namespace:     deployment.Namespace,
			LabelSelector: r.LabelSelector(),
		})
		if deleteErr != nil {
			i.logger.Error(deleteErr, "failed to delete all except deployment", "name", r.Name())
		}

		if err == nil {
			resourceApplyDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceApplyTotal.WithSuccess(labels...).Increment()
		} else {
			resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	// Rate limit Deployments omit replicas when handing scaling over to an HPA.
	if _, isRateLimit := r.(*ratelimit.ResourceRender); isRateLimit && deployment.Spec.Replicas == nil {
		reader := i.apiReader
		if reader == nil {
			reader = i.Client
		}
		return retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			return i.applyDeployment(ctx, reader, deployment.DeepCopy(), true)
		})
	}

	return i.applyDeployment(ctx, i.Client, deployment, false)
}

func (i *Infra) applyDeployment(ctx context.Context, reader client.Reader, deployment *appsv1.Deployment, handoffReplicas bool) error {
	old := &appsv1.Deployment{}
	err := reader.Get(ctx, client.ObjectKeyFromObject(deployment), old)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// It's the deployment creation.
			return i.applyIfOwned(ctx, deployment)
		}
		return err
	}

	// A same-named Deployment that already exists may be an unrelated, unmanaged
	// resource in GatewayNamespace mode (where the Gateway name is reused for the
	// managed infra). Check ownership before the selector-migration workaround
	// below, otherwise a pre-existing unmanaged Deployment with a different
	// selector surfaces the misleading "illegal change in a custom label" error
	// instead of a clear ownership-conflict error (see #9132).
	if err := i.checkOwnership(ctx, deployment); err != nil {
		return err
	}

	if !equality.Semantic.DeepEqual(old.Spec.Selector, deployment.Spec.Selector) {
		// Note: Deployment created by the old gateway controller may have a different selector generated based on a custom label feature,
		// and it caused the issue that the gateway controller cannot update the deployment when users change the custom labels.
		// Therefore, we changed the gateway to always use the same selector, independent of the custom labels -
		// https://github.com/envoyproxy/gateway/issues/1818
		//
		// But, the change could break an existing deployment with custom labels initiated by the old gateway controller
		// because the selector would be different.
		//
		// Here, as a workaround, we always copy the selector from the old deployment to the new deployment
		// so that the update can be always applied successfully.
		deployment.Spec.Selector = old.Spec.Selector

		match, err := labelsutil.SelectorMatch(deployment.Spec.Selector, deployment.Spec.Template.Labels)
		if err != nil {
			return err
		}
		if !match {
			// If the selector now doesn't match with labels of the pod template, return an error.
			// It could happen, for example, when users changed the custom label from {"foo": "bar"} to {"foo": "barv2"}
			// because the pod's labels have {"foo": "barv2"} while the selector keeps {"foo": "bar"}.
			// We cannot help this case, and just error it out.
			// In this case, users should recreate the envoy proxy with the new custom label, instead of upgrading it.
			// Once they recreate the envoy proxy, the envoy gateway of this version doesn't generate the selector based on the custom label,
			// and the issue won't happen again, even if they have to the custom label again.
			return fmt.Errorf("an illegal change in a custom label of EnvoyProxy is detected when updating %s/%s. The custom label config of deployment in EnvoyProxy, which is initiated with the envoy gateway of v1.1 or earlier, is immutable. Please recreate an envoy proxy with a new custom label if you need to change the custom label. This issue won't happen with the envoy proxy resource initialized by the envoygateway v1.2 or later", deployment.Namespace, deployment.Name)
		}
	}

	if handoffReplicas {
		resourceVersion, err := i.handoffRateLimitReplicas(ctx, old)
		if err != nil {
			return err
		}
		// Tie the apply that omits replicas to the object and ownership we observed.
		deployment.ResourceVersion = resourceVersion
		deployment.UID = old.UID
	}

	return i.Client.ServerSideApply(ctx, deployment)
}

// createOrUpdateDaemonSet creates a DaemonSet in the kube api server based on the provided
// ResourceRender, if it doesn't exist and updates it if it does.
func (i *Infra) createOrUpdateDaemonSet(ctx context.Context, r ResourceRender) (err error) {
	var (
		daemonSet *appsv1.DaemonSet
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("DaemonSet"),
			nameLabel.Value(r.Name()),
			namespaceLabel.Value(r.Namespace()),
		}
	)

	if daemonSet, err = r.DaemonSet(); err != nil {
		resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		return err
	}

	// delete the DaemonSet and return early
	// this handles the case where a deployment has been
	// configured.
	if daemonSet == nil {
		return i.deleteDaemonSet(ctx, r)
	}

	defer func() {
		deleteErr := i.Client.DeleteAllExcept(ctx, &appsv1.DaemonSetList{}, client.ObjectKey{
			Namespace: daemonSet.Namespace,
			Name:      daemonSet.Name,
		}, &client.ListOptions{
			Namespace:     daemonSet.Namespace,
			LabelSelector: r.LabelSelector(),
		})
		if deleteErr != nil {
			i.logger.Error(deleteErr, "failed to delete all except deployment", "name", r.Name())
		}

		if err == nil {
			resourceApplyDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceApplyTotal.WithSuccess(labels...).Increment()
		} else {
			resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	old := &appsv1.DaemonSet{}
	err = i.Client.Get(ctx, types.NamespacedName{Name: daemonSet.Name, Namespace: daemonSet.Namespace}, old)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// It's the daemonset creation.
			return i.applyIfOwned(ctx, daemonSet)
		}
		return err
	}

	// A same-named DaemonSet that already exists may be an unrelated, unmanaged
	// resource in GatewayNamespace mode. Check ownership before the
	// selector-migration workaround below to surface a clear ownership-conflict
	// error instead of the misleading "illegal change in a custom label" error
	// (see #9132).
	if err := i.checkOwnership(ctx, daemonSet); err != nil {
		return err
	}

	if !equality.Semantic.DeepEqual(old.Spec.Selector, daemonSet.Spec.Selector) {
		// Note: Daemonset created by the old gateway controller may have a different selector generated based on a custom label feature,
		// and it caused the issue that the gateway controller cannot update the daemonset when users change the custom labels.
		// Therefore, we changed the gateway to always use the same selector, independent of the custom labels -
		// https://github.com/envoyproxy/gateway/issues/1818
		//
		// But, the change could break an existing daemonset with custom labels initiated by the old gateway controller
		// because the selector would be different.
		//
		// Here, as a workaround, we always copy the selector from the old daemonset to the new daemonset
		// so that the update can be always applied successfully.
		daemonSet.Spec.Selector = old.Spec.Selector
		match, err := labelsutil.SelectorMatch(daemonSet.Spec.Selector, daemonSet.Spec.Template.Labels)
		if err != nil {
			return err
		}
		if !match {
			// If the selector now doesn't match with labels of the pod template, return an error.
			// It could happen, for example, when users changed the custom label from {"foo": "bar"} to {"foo": "barv2"}
			// because the pod's labels have {"foo": "barv2"} while the selector keeps {"foo": "bar"}.
			// We cannot help this case, and just error it out.
			// In this case, users should recreate the envoy proxy with the new custom label, instead of upgrading it.
			// Once they recreate the envoy proxy, the envoy gateway of this version doesn't generate the selector based on the custom label,
			// and the issue won't happen again, even if they have to the custom label again.
			return fmt.Errorf("an illegal change in a custom label of EnvoyProxy is detected when updating %s/%s. The custom label config of daemonset in EnvoyProxy, which is initiated with the envoy gateway of v1.1 or earlier, is immutable. Please recreate an envoy proxy with a new custom label if you need to change the custom label. This issue won't happen with the envoy proxy resource initialized by the envoygateway v1.2 or later", daemonSet.Namespace, daemonSet.Name)
		}
	}

	return i.Client.ServerSideApply(ctx, daemonSet)
}

func (i *Infra) createOrUpdatePodDisruptionBudget(ctx context.Context, r ResourceRender) (err error) {
	var (
		pdb       *policyv1.PodDisruptionBudget
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("PDB"),
			nameLabel.Value(r.Name()),
			namespaceLabel.Value(r.Namespace()),
		}
	)

	if pdb, err = r.PodDisruptionBudget(); err != nil {
		resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		return err
	}

	// when pdb is not set,
	// then delete the object in the kube api server if got any.
	if pdb == nil {
		return i.deletePDB(ctx, r)
	}

	defer func() {
		if err == nil {
			resourceApplyDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceApplyTotal.WithSuccess(labels...).Increment()
		} else {
			resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}

		deleteErr := i.Client.DeleteAllExcept(ctx, &policyv1.PodDisruptionBudgetList{}, client.ObjectKey{
			Namespace: pdb.Namespace,
			Name:      pdb.Name,
		}, &client.ListOptions{
			Namespace:     pdb.Namespace,
			LabelSelector: r.LabelSelector(),
		})
		if deleteErr != nil {
			i.logger.Error(deleteErr, "failed to delete all except PodDisruptionBudget",
				"name", r.Name(), "namespace", r.Namespace())
		}
	}()

	return i.applyIfOwned(ctx, pdb)
}

// createOrUpdateHPA creates HorizontalPodAutoscaler object in the kube api server based on
// the provided ResourceRender, if it doesn't exist and updates it if it does,
// and delete hpa if not set.
func (i *Infra) createOrUpdateHPA(ctx context.Context, r ResourceRender) (err error) {
	var (
		hpa       *autoscalingv2.HorizontalPodAutoscaler
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("HPA"),
			nameLabel.Value(r.Name()),
			namespaceLabel.Value(r.Namespace()),
		}
	)

	if hpa, err = r.HorizontalPodAutoscaler(); err != nil {
		resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		return err
	}

	// when HorizontalPodAutoscaler is not set,
	// then delete the object in the kube api server if got any.
	if hpa == nil {
		return i.deleteHPA(ctx, r)
	}

	defer func() {
		if err == nil {
			resourceApplyDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceApplyTotal.WithSuccess(labels...).Increment()
		} else {
			resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}

		deleteErr := i.Client.DeleteAllExcept(ctx, &autoscalingv2.HorizontalPodAutoscalerList{}, client.ObjectKey{
			Namespace: hpa.Namespace,
			Name:      hpa.Name,
		}, &client.ListOptions{
			Namespace:     hpa.Namespace,
			LabelSelector: r.LabelSelector(),
		})
		if deleteErr != nil {
			i.logger.Error(deleteErr, "failed to delete all except HorizontalPodAutoscaler",
				"name", r.Name(), "namespace", r.Namespace())
		}
	}()

	return i.applyIfOwned(ctx, hpa)
}

// createOrUpdateRateLimitService creates a Service in the kube api server based on the provided ResourceRender,
// if it doesn't exist or updates it if it does.
func (i *Infra) createOrUpdateService(ctx context.Context, r ResourceRender) (err error) {
	var (
		svc       *corev1.Service
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("Service"),
			nameLabel.Value(r.Name()),
			namespaceLabel.Value(r.Namespace()),
		}
	)

	if svc, err = r.Service(); err != nil {
		resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		return err
	}

	defer func() {
		deleteErr := i.Client.DeleteAllExcept(ctx, &corev1.ServiceList{}, client.ObjectKey{
			Namespace: svc.Namespace,
			Name:      svc.Name,
		}, &client.ListOptions{
			Namespace:     svc.Namespace,
			LabelSelector: r.LabelSelector(),
		})
		if deleteErr != nil {
			i.logger.Error(deleteErr, "failed to delete all except deployment", "name", r.Name())
		}

		if err == nil {
			resourceApplyDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceApplyTotal.WithSuccess(labels...).Increment()
		} else {
			resourceApplyTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.applyIfOwned(ctx, svc)
}

// deleteServiceAccount deletes the ServiceAccount in the kube api server, if it exists.
func (i *Infra) deleteServiceAccount(ctx context.Context, r ResourceRender) (err error) {
	var (
		name, ns = r.Name(), r.Namespace()
		sa       = &corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
		}
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("ServiceAccount"),
			nameLabel.Value(name),
			namespaceLabel.Value(ns),
		}
	)

	defer func() {
		if err == nil {
			resourceDeleteDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceDeleteTotal.WithSuccess(labels...).Increment()
		} else {
			resourceDeleteTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.Client.DeleteAllOf(ctx, sa, &client.DeleteAllOfOptions{
		ListOptions: client.ListOptions{
			Namespace:     ns,
			LabelSelector: r.LabelSelector(),
		},
	})
}

// deleteDeployment deletes the Envoy Deployment in the kube api server, if it exists.
func (i *Infra) deleteDeployment(ctx context.Context, r ResourceRender) (err error) {
	var (
		name, ns           = r.Name(), r.Namespace()
		recordDeleteMetric = true
		deployment         = &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
		}
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("Deployment"),
			nameLabel.Value(name),
			namespaceLabel.Value(ns),
		}
	)

	// DeleteAllOf always runs because this cached read may miss live objects and
	// must not decide whether deletion is skipped. It only suppresses success
	// metrics for likely no-op reconciles.
	deployList := &appsv1.DeploymentList{}
	if listErr := i.Client.List(ctx, deployList, &client.ListOptions{
		Namespace:     ns,
		LabelSelector: r.LabelSelector(),
	}); listErr == nil && len(deployList.Items) == 0 {
		recordDeleteMetric = false
	}

	defer func() {
		if err == nil && recordDeleteMetric {
			resourceDeleteDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceDeleteTotal.WithSuccess(labels...).Increment()
		} else if err != nil {
			resourceDeleteTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.Client.DeleteAllOf(ctx, deployment, &client.DeleteAllOfOptions{
		ListOptions: client.ListOptions{
			Namespace:     ns,
			LabelSelector: r.LabelSelector(),
		},
	})
}

// deleteDaemonSet deletes the Envoy DaemonSet in the kube api server, if it exists.
func (i *Infra) deleteDaemonSet(ctx context.Context, r ResourceRender) (err error) {
	var (
		name, ns           = r.Name(), r.Namespace()
		recordDeleteMetric = true
		daemonSet          = &appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
		}
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("DaemonSet"),
			nameLabel.Value(name),
			namespaceLabel.Value(ns),
		}
	)

	// DeleteAllOf always runs because this cached read may miss live objects and
	// must not decide whether deletion is skipped. It only suppresses success
	// metrics for likely no-op reconciles.
	dsList := &appsv1.DaemonSetList{}
	if listErr := i.Client.List(ctx, dsList, &client.ListOptions{
		Namespace:     ns,
		LabelSelector: r.LabelSelector(),
	}); listErr == nil && len(dsList.Items) == 0 {
		recordDeleteMetric = false
	}

	defer func() {
		if err == nil && recordDeleteMetric {
			resourceDeleteDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceDeleteTotal.WithSuccess(labels...).Increment()
		} else if err != nil {
			resourceDeleteTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.Client.DeleteAllOf(ctx, daemonSet, &client.DeleteAllOfOptions{
		ListOptions: client.ListOptions{
			Namespace:     ns,
			LabelSelector: r.LabelSelector(),
		},
	})
}

// deleteConfigMap deletes the ConfigMap in the kube api server, if it exists.
func (i *Infra) deleteConfigMap(ctx context.Context, r ResourceRender) (err error) {
	var (
		name, ns = r.Name(), r.Namespace()
		cm       = &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
		}
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("ConfigMap"),
			nameLabel.Value(name),
			namespaceLabel.Value(ns),
		}
	)

	defer func() {
		if err == nil {
			resourceDeleteDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceDeleteTotal.WithSuccess(labels...).Increment()
		} else {
			resourceDeleteTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.Client.DeleteAllOf(ctx, cm, &client.DeleteAllOfOptions{
		ListOptions: client.ListOptions{
			Namespace:     ns,
			LabelSelector: r.LabelSelector(),
		},
	})
}

// deleteService deletes the Service in the kube api server, if it exists.
func (i *Infra) deleteService(ctx context.Context, r ResourceRender) (err error) {
	var (
		name, ns = r.Name(), r.Namespace()
		svc      = &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
		}
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("Service"),
			nameLabel.Value(name),
			namespaceLabel.Value(ns),
		}
	)

	defer func() {
		if err == nil {
			resourceDeleteDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceDeleteTotal.WithSuccess(labels...).Increment()
		} else {
			resourceDeleteTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.Client.DeleteAllOf(ctx, svc, &client.DeleteAllOfOptions{
		ListOptions: client.ListOptions{
			Namespace:     ns,
			LabelSelector: r.LabelSelector(),
		},
	})
}

// deleteHpa deletes the Horizontal Pod Autoscaler associated to its renderer, if it exists.
func (i *Infra) deleteHPA(ctx context.Context, r ResourceRender) (err error) {
	var (
		name, ns           = r.Name(), r.Namespace()
		recordDeleteMetric = true
		hpa                = &autoscalingv2.HorizontalPodAutoscaler{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
		}
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("HPA"),
			nameLabel.Value(name),
			namespaceLabel.Value(ns),
		}
	)

	// DeleteAllOf always runs because this cached read may miss live objects and
	// must not decide whether deletion is skipped. It only suppresses success
	// metrics for likely no-op reconciles.
	hpaList := &autoscalingv2.HorizontalPodAutoscalerList{}
	if listErr := i.Client.List(ctx, hpaList, &client.ListOptions{
		Namespace:     ns,
		LabelSelector: r.LabelSelector(),
	}); listErr == nil && len(hpaList.Items) == 0 {
		recordDeleteMetric = false
	}

	defer func() {
		if err == nil && recordDeleteMetric {
			resourceDeleteDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceDeleteTotal.WithSuccess(labels...).Increment()
		} else if err != nil {
			resourceDeleteTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.Client.DeleteAllOf(ctx, hpa, &client.DeleteAllOfOptions{
		ListOptions: client.ListOptions{
			Namespace:     ns,
			LabelSelector: r.LabelSelector(),
		},
	})
}

// deletePDB deletes the PodDistribution budget associated to its renderer, if it exists.
func (i *Infra) deletePDB(ctx context.Context, r ResourceRender) (err error) {
	var (
		name, ns           = r.Name(), r.Namespace()
		recordDeleteMetric = true
		pdb                = &policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: ns,
				Name:      name,
			},
		}
		startTime = time.Now()
		labels    = []metrics.LabelValue{
			kindLabel.Value("PDB"),
			nameLabel.Value(name),
			namespaceLabel.Value(ns),
		}
	)

	// DeleteAllOf always runs because this cached read may miss live objects and
	// must not decide whether deletion is skipped. It only suppresses success
	// metrics for likely no-op reconciles.
	pdbList := &policyv1.PodDisruptionBudgetList{}
	if listErr := i.Client.List(ctx, pdbList, &client.ListOptions{
		Namespace:     ns,
		LabelSelector: r.LabelSelector(),
	}); listErr == nil && len(pdbList.Items) == 0 {
		recordDeleteMetric = false
	}

	defer func() {
		if err == nil && recordDeleteMetric {
			resourceDeleteDurationSeconds.With(labels...).Record(time.Since(startTime).Seconds())
			resourceDeleteTotal.WithSuccess(labels...).Increment()
		} else if err != nil {
			resourceDeleteTotal.WithFailure(metrics.ReasonError, labels...).Increment()
		}
	}()

	return i.Client.DeleteAllOf(ctx, pdb, &client.DeleteAllOfOptions{
		ListOptions: client.ListOptions{
			Namespace:     ns,
			LabelSelector: r.LabelSelector(),
		},
	})
}

func (i *Infra) getEnvoyGatewayCA(ctx context.Context) string {
	secret := &corev1.Secret{}
	err := i.Client.Get(ctx, types.NamespacedName{
		Name:      "envoy",
		Namespace: i.ControllerNamespace,
	}, secret)
	if err != nil {
		return ""
	}
	return string(secret.Data[proxy.XdsTLSCaFileName])
}

// noGatewayIdentityLabels reports whether labels carry none of the three
// gateway ownership identity labels. Resources in GatewayNamespace mode
// with no identity labels (such as ratelimit resources) are controller-scoped
// and need no collision guard.
func noGatewayIdentityLabels(labels map[string]string) bool {
	return labels[gatewayapi.OwningGatewayNameLabel] == "" &&
		labels[gatewayapi.OwningGatewayNamespaceLabel] == "" &&
		labels[gatewayapi.OwningGatewayClassLabel] == ""
}

// checkOwnership guards against adopting a pre-existing resource that shares a
// name with a Gateway-owned resource in GatewayNamespace mode. If a resource
// with the same name/namespace already exists and is not labeled as owned by
// this Gateway, the apply is skipped to avoid hijacking (and later garbage-
// collecting) an unrelated resource.
//
// For resource kinds behind a label-filtered cache, the existence read uses the
// uncached API reader when available so it observes unmanaged resources that the
// cache would miss. Other kinds use the cache to avoid unnecessary API-server
// requests. Even with the live read there is a small window where a same-named
// resource can be created between this check and the apply (see #8764, #9132).
func (i *Infra) checkOwnership(ctx context.Context, obj client.Object) error {
	if !apihelpers.GatewayNamespaceMode(i.EnvoyGateway) || noGatewayIdentityLabels(obj.GetLabels()) {
		return nil
	}

	existing := obj.DeepCopyObject().(client.Object)
	reader := i.readerForOwnershipCheck(obj)
	err := reader.Get(ctx, types.NamespacedName{Name: obj.GetName(), Namespace: obj.GetNamespace()}, existing)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	if !ownedByGateway(existing.GetLabels(), obj.GetLabels()) {
		ownershipErr := fmt.Errorf("%s %s/%s already exists and is not owned by this Gateway",
			obj.GetObjectKind().GroupVersionKind().Kind, obj.GetNamespace(), obj.GetName())
		i.logger.Error(ownershipErr, "resource already exists and is not owned by this Gateway, skipping",
			"kind", obj.GetObjectKind().GroupVersionKind().Kind,
			"name", obj.GetName(), "namespace", obj.GetNamespace())
		return ownershipErr
	}
	return nil
}

// readerForOwnershipCheck returns the uncached API reader for resource kinds
// whose caches are label-filtered. Other kinds use the cached client.
func (i *Infra) readerForOwnershipCheck(obj client.Object) client.Reader {
	if i.apiReader == nil {
		return i.Client
	}

	switch obj.(type) {
	case *appsv1.DaemonSet, *autoscalingv2.HorizontalPodAutoscaler, *policyv1.PodDisruptionBudget:
		return i.apiReader
	default:
		return i.Client
	}
}

func ownedByGateway(existingLabels, desiredLabels map[string]string) bool {
	if existingLabels["app.kubernetes.io/managed-by"] != "envoy-gateway" {
		return false
	}

	gwName := desiredLabels[gatewayapi.OwningGatewayNameLabel]
	gwNS := desiredLabels[gatewayapi.OwningGatewayNamespaceLabel]
	if gwName != "" || gwNS != "" {
		return existingLabels[gatewayapi.OwningGatewayNameLabel] == gwName &&
			existingLabels[gatewayapi.OwningGatewayNamespaceLabel] == gwNS
	}

	gwClass := desiredLabels[gatewayapi.OwningGatewayClassLabel]
	if gwClass != "" {
		return existingLabels[gatewayapi.OwningGatewayClassLabel] == gwClass
	}

	// no identity labels present.
	return false
}
