// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package kubernetes

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/envoyproxy/gateway/internal/apihelpers"
	"github.com/envoyproxy/gateway/internal/crypto"
	"github.com/envoyproxy/gateway/internal/globalratelimit/scope"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/common"
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
	"github.com/envoyproxy/gateway/internal/ir"
)

const (
	// controlPlaneCASecretName is the Secret in the controller namespace whose ca.crt is the
	// control plane CA, which signed the configuration server certificate.
	controlPlaneCASecretName = "envoy-gateway"
	controlPlaneCAKey        = "ca.crt"
)

// DeleteDedicatedRateLimitInfra deletes the dedicated rate limit service of the Gateway gw running
// in namespace, including its Secrets. It returns an error if any of them can't be deleted.
func (i *Infra) DeleteDedicatedRateLimitInfra(ctx context.Context, gw types.NamespacedName, namespace string) error {
	r := ratelimit.NewDedicatedResourceRender(&ratelimit.DedicatedOptions{
		Infra: &ir.RateLimitInfra{
			GatewayNamespace: gw.Namespace,
			GatewayName:      gw.Name,
			Namespace:        namespace,
		},
	})
	if err := i.delete(ctx, r); err != nil {
		return err
	}
	var errs []error
	for _, name := range r.OwnedSecretNames() {
		if err := i.deleteOwnedSecret(ctx, r, name); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ListDedicatedRateLimitInfra returns the dedicated rate limit services that exist, found by the
// scope label on any of their resources, so a partially provisioned one is found too.
//
// In the default deployment mode they run in the controller namespace, which is listed with the
// uncached reader since the cache may not cover it for every kind. In the GatewayNamespace mode
// they run in the Gateways' namespaces, which the cache covers. Services are also
// discovered across the watched namespaces in default mode to find previous placements.
func (i *Infra) ListDedicatedRateLimitInfra(ctx context.Context) ([]scope.Instance, error) {
	reader, opts := i.liveReader(), []client.ListOption{client.HasLabels{scope.LabelScope}, client.InNamespace(i.ControllerNamespace)}
	if apihelpers.GatewayNamespaceMode(i.EnvoyGateway) {
		reader, opts = i.Client, []client.ListOption{client.HasLabels{scope.LabelScope}}
	}

	seen := map[scope.Instance]struct{}{}
	var found []scope.Instance
	var errs []error
	type discovery struct {
		reader client.Reader
		list   client.ObjectList
		opts   []client.ListOption
	}
	scans := []discovery{
		{reader, &corev1.ServiceAccountList{}, opts},
		{reader, &corev1.ConfigMapList{}, opts},
		{reader, &appsv1.DeploymentList{}, opts},
		{reader, &corev1.ServiceList{}, opts},
		{reader, &autoscalingv2.HorizontalPodAutoscalerList{}, opts},
		{reader, &policyv1.PodDisruptionBudgetList{}, opts},
		{reader, &corev1.SecretList{}, opts},
	}
	if !apihelpers.GatewayNamespaceMode(i.EnvoyGateway) {
		// Unlike the Deployment and ServiceAccount caches, the Service cache covers
		// watched Gateway namespaces even in default mode. Do not require cluster-wide
		// ServiceAccount permissions just to discover an old GatewayNamespace placement.
		scans = append(scans, discovery{i.Client, &corev1.ServiceList{}, []client.ListOption{client.HasLabels{scope.LabelScope}}})
	}
	for _, scan := range scans {
		list := scan.list
		if err := scan.reader.List(ctx, list, scan.opts...); err != nil {
			errs = append(errs, fmt.Errorf("failed to list dedicated rate limit %T: %w", list, err))
			continue
		}
		items, err := meta.ExtractList(list)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, item := range items {
			obj, ok := item.(client.Object)
			if !ok {
				continue
			}
			labels := obj.GetLabels()
			gw := types.NamespacedName{
				Namespace: labels[scope.LabelOwningGatewayNamespace],
				Name:      labels[scope.LabelOwningGatewayName],
			}
			if labels[scope.LabelScope] != scope.KindGateway || gw.Namespace == "" || gw.Name == "" {
				continue
			}
			inst := scope.Instance{Gateway: gw, Namespace: obj.GetNamespace()}
			if _, dup := seen[inst]; dup {
				continue
			}
			seen[inst] = struct{}{}
			found = append(found, inst)
		}
	}

	for idx := range found {
		// Only a Gateway known to be absent counts as deleted; any other error keeps the RLS.
		err := i.Client.Get(ctx, found[idx].Gateway, &gwapiv1.Gateway{})
		found[idx].GatewayExists = !apierrors.IsNotFound(err)
	}
	return found, errors.Join(errs...)
}

// liveReader returns the uncached API reader, falling back to the cached client.
func (i *Infra) liveReader() client.Reader {
	if i.apiReader != nil {
		return i.apiReader
	}
	return i.Client
}

func (i *Infra) clock() time.Time {
	if i.now != nil {
		return i.now()
	}
	return time.Now()
}

// writeFailure describes a failed write of kind in namespace, naming the missing permission
// when the API server refused it.
func writeFailure(verb, kind, namespace, name string, err error) string {
	if apierrors.IsForbidden(err) {
		return fmt.Sprintf("missing permission to %s %s in namespace %s (%s %s/%s): %v",
			verb, strings.ToLower(kind)+"s", namespace, kind, namespace, name, err)
	}
	return fmt.Sprintf("failed to %s %s %s/%s: %v", verb, kind, namespace, name, err)
}

// liveTemplate is the part of the live Deployment's pod template that depends on Secrets
// written by the controller.
func liveTemplate(d *appsv1.Deployment) ratelimit.DedicatedTemplate {
	var t ratelimit.DedicatedTemplate
	if d == nil {
		return t
	}
	annotations := d.Spec.Template.Annotations
	t.CertificateVersion = annotations[scope.AnnotationCertificateVersion]
	for ci := range d.Spec.Template.Spec.Containers {
		c := &d.Spec.Template.Spec.Containers[ci]
		if c.Name != ratelimit.InfraName {
			continue
		}
		for _, e := range c.Env {
			if e.Name == ratelimit.RedisURLEnvVar && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil {
				t.RedisURL = &ratelimit.SecretMount{
					SecretName: e.ValueFrom.SecretKeyRef.Name,
					Keys:       []string{e.ValueFrom.SecretKeyRef.Key},
					Version:    annotations[scope.AnnotationRedisURLVersion],
				}
			}
		}
	}
	for vi := range d.Spec.Template.Spec.Volumes {
		v := &d.Spec.Template.Spec.Volumes[vi]
		if v.Name == "redis-certs" && v.Secret != nil {
			m := &ratelimit.SecretMount{SecretName: v.Secret.SecretName, Version: annotations[scope.AnnotationRedisTLSVersion]}
			for _, item := range v.Secret.Items {
				m.Keys = append(m.Keys, item.Key)
			}
			t.RedisTLS = m
		}
	}
	return t
}

// applyRedisCredentialMounts applies the translator's credential states to the pod template. A
// credential left without a mount makes the renderer reference a placeholder key, so new pods wait.
func applyRedisCredentialMounts(rl *ir.RateLimitInfra, live ratelimit.DedicatedTemplate, template *ratelimit.DedicatedTemplate) {
	for _, c := range rl.Credentials {
		if c == nil || c.SecretNamespace != rl.Namespace {
			continue
		}

		var mount *ratelimit.SecretMount
		switch c.State {
		case ir.RateLimitCredentialValid:
			mount = &ratelimit.SecretMount{SecretName: c.SecretName, Keys: slices.Clone(c.Keys), Version: c.Version}
		case ir.RateLimitCredentialMissing:
			// Keep the live mount, so a temporarily missing Secret does not roll the RLS. Otherwise
			// reference the configured Secret keys, so new pods wait for them, including after a
			// key change.
			if previous := live.Mount(c.Purpose); previous != nil &&
				previous.SecretName == c.SecretName && slices.Equal(previous.Keys, c.Keys) {
				mount = previous
			} else {
				mount = &ratelimit.SecretMount{SecretName: c.SecretName, Keys: slices.Clone(c.Keys)}
			}
		}
		// Invalid and Denied credentials get no mount: the Secret exists but must not be used.
		template.SetMount(c.Purpose, mount)
	}
}

// certificatePlan is the desired content of the certificate Secret of a dedicated RLS.
type certificatePlan struct {
	// secret is the existing certificate Secret, or nil.
	secret *corev1.Secret
	// data is the content the Secret must hold, or nil when there is none.
	data    map[string][]byte
	version string
}

// planCertificates computes the certificate Secret content, reusing existing certificates that
// still match the RLS CA ca, the identity and the Service names. caErr is why ca is nil.
func (i *Infra) planCertificates(ctx context.Context, r *ratelimit.DedicatedResourceRender, ca *crypto.CA, caErr error, now time.Time) (certificatePlan, error) {
	id := r.Identity()
	secret, err := i.readOwnedSecret(ctx, r, id.CertificateSecretName())
	if err != nil {
		return certificatePlan{}, err
	}
	var existing map[string][]byte
	if secret != nil {
		existing = secret.Data
	}
	keep := func() certificatePlan {
		if existing == nil {
			return certificatePlan{}
		}
		return certificatePlan{secret: secret, data: existing, version: certificateVersion(existing)}
	}

	if caErr != nil {
		return keep(), caErr
	}
	cpCA, err := i.controlPlaneCA(ctx)
	if err != nil {
		return keep(), err
	}

	lifetime := 24 * time.Duration(crypto.DefaultCertificateLifetime) * time.Hour
	leaves := []struct {
		certKey, keyKey string
		req             crypto.LeafRequest
	}{
		{
			certKey: ratelimit.CertSecretServingCertKey,
			keyKey:  ratelimit.CertSecretServingKeyKey,
			req: crypto.LeafRequest{
				CommonName:  r.ServiceFQDN(),
				DNSNames:    r.ServiceDNSNames(),
				ExtKeyUsage: x509.ExtKeyUsageServerAuth,
				Lifetime:    lifetime,
			},
		},
		{
			certKey: ratelimit.CertSecretConfigClientCertKey,
			keyKey:  ratelimit.CertSecretConfigClientKeyKey,
			req: crypto.LeafRequest{
				CommonName:  id.ResourceName() + "-config-client",
				URIs:        []*url.URL{id.NodeIDURI()},
				ExtKeyUsage: x509.ExtKeyUsageClientAuth,
				Lifetime:    lifetime,
			},
		},
	}

	data := map[string][]byte{
		ratelimit.CertSecretCAKey:             ca.CertPEM,
		ratelimit.CertSecretConfigServerCAKey: cpCA,
	}
	var errs []error
	for _, leaf := range leaves {
		certPEM, keyPEM := existing[leaf.certKey], existing[leaf.keyKey]
		switch {
		case existing != nil && ca.LeafMatches(certPEM, keyPEM, &leaf.req, now):
			// Reuse: certificates are never renewed periodically.
		case existing != nil && leafExpired(ca, certPEM, keyPEM, &leaf.req, now):
			// Expiry alone does not trigger replacement.
			errs = append(errs, fmt.Errorf("certificate %q in Secret %s/%s is expired or not yet valid",
				leaf.certKey, r.Namespace(), id.CertificateSecretName()))
		default:
			certPEM, keyPEM, err = ca.Issue(&leaf.req, now)
			if err != nil {
				return keep(), errors.Join(append(errs, fmt.Errorf("failed to issue certificate %q: %w", leaf.certKey, err))...)
			}
		}
		data[leaf.certKey] = certPEM
		data[leaf.keyKey] = keyPEM
	}

	return certificatePlan{
		secret:  secret,
		data:    data,
		version: certificateVersion(data),
	}, errors.Join(errs...)
}

// proxyClientPlan is the desired content of the proxy client certificate Secret of a dedicated
// RLS: the client certificate the Gateway's proxies present to it.
type proxyClientPlan struct {
	// secret is the existing proxy client certificate Secret, or nil.
	secret *corev1.Secret
	// data is the content the Secret must hold, or nil when there is none.
	data map[string][]byte
}

// planProxyClientCertificate computes the proxy client certificate Secret content, reusing the
// existing certificate while it still matches the RLS CA and the Gateway identity. The
// translator reads the Secret and delivers the certificate to the proxies, so it stays stable
// across translations, controller restarts and replicas. A missing or invalid RLS CA is already
// reported by planCertificates.
func (i *Infra) planProxyClientCertificate(ctx context.Context, r *ratelimit.DedicatedResourceRender, ca *crypto.CA, now time.Time) (proxyClientPlan, error) {
	name := r.Identity().ProxyClientSecretName()
	secret, err := i.readOwnedSecret(ctx, r, name)
	if err != nil {
		return proxyClientPlan{}, err
	}
	if ca == nil {
		return proxyClientPlan{}, nil
	}
	var existing map[string][]byte
	if secret != nil {
		existing = secret.Data
	}
	req := crypto.ProxyClientLeafRequest(r.ServiceFQDN())
	certPEM, keyPEM := existing[corev1.TLSCertKey], existing[corev1.TLSPrivateKeyKey]
	switch {
	case existing != nil && ca.LeafMatches(certPEM, keyPEM, req, now):
		return proxyClientPlan{secret: secret, data: existing}, nil
	case existing != nil && leafExpired(ca, certPEM, keyPEM, req, now):
		// Like the RLS certificates, expiry alone does not trigger replacement.
		return proxyClientPlan{}, fmt.Errorf("proxy client certificate in Secret %s/%s is expired or not yet valid", r.Namespace(), name)
	}
	certPEM, keyPEM, err = ca.Issue(req, now)
	if err != nil {
		return proxyClientPlan{}, fmt.Errorf("failed to issue proxy client certificate: %w", err)
	}
	return proxyClientPlan{
		secret: secret,
		data:   map[string][]byte{corev1.TLSCertKey: certPEM, corev1.TLSPrivateKeyKey: keyPEM},
	}, nil
}

// leafExpired reports whether certPEM and keyPEM match req and ca except that they are outside
// their validity period.
func leafExpired(ca *crypto.CA, certPEM, keyPEM []byte, req *crypto.LeafRequest, now time.Time) bool {
	notBefore, notAfter, err := crypto.CertificateValidity(certPEM)
	if err != nil || (!now.Before(notBefore) && now.Before(notAfter)) {
		return false
	}
	return ca.LeafMatches(certPEM, keyPEM, req, notAfter.Add(-time.Second))
}

// certificateVersion returns a hash of the certificates (public data only) in the certificate
// Secret, set as the certificate version annotation of the pod template.
func certificateVersion(data map[string][]byte) string {
	h := sha256.New()
	for _, k := range []string{
		ratelimit.CertSecretServingCertKey,
		ratelimit.CertSecretConfigClientCertKey,
		ratelimit.CertSecretCAKey,
		ratelimit.CertSecretConfigServerCAKey,
	} {
		fmt.Fprintf(h, "%s:%d:", k, len(data[k]))
		h.Write(data[k])
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// loadRateLimitCA reads and parses the RLS CA Secret.
func (i *Infra) loadRateLimitCA(ctx context.Context, now time.Time) (*crypto.CA, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: i.ControllerNamespace, Name: scope.CASecretName}
	if err := i.Client.Get(ctx, key, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("the RLS CA Secret %s does not exist", key)
		}
		return nil, fmt.Errorf("failed to read RLS CA Secret %s: %w", key, err)
	}
	ca, err := crypto.ParseCA(secret.Data[corev1.TLSCertKey], secret.Data[corev1.TLSPrivateKeyKey], now)
	if err != nil {
		return nil, fmt.Errorf("the RLS CA Secret %s is invalid: %w", key, err)
	}
	return ca, nil
}

// controlPlaneCA returns the control plane CA certificate, which the RLS uses to verify the
// configuration server.
// TODO: Watch changes to the public CA bundle in the envoy-gateway Secret and include its version
// in the infrastructure IR so existing dedicated RLS pods refresh their trust after CA rotation.
func (i *Infra) controlPlaneCA(ctx context.Context) ([]byte, error) {
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: i.ControllerNamespace, Name: controlPlaneCASecretName}
	if err := i.Client.Get(ctx, key, secret); err != nil {
		return nil, fmt.Errorf("failed to read control plane CA from Secret %s: %w", key, err)
	}
	ca := secret.Data[controlPlaneCAKey]
	if len(ca) == 0 {
		return nil, fmt.Errorf("the control plane CA Secret %s has no %s", key, controlPlaneCAKey)
	}
	return ca, nil
}

// ownedByDedicatedRLS reports whether obj carries every label of the dedicated RLS id.
func ownedByDedicatedRLS(obj client.Object, id scope.Identity) bool {
	labels := obj.GetLabels()
	for k, v := range id.Labels() {
		if labels[k] != v {
			return false
		}
	}
	return true
}

// errSecretNotOwned is returned for a Secret of a dedicated RLS that exists but was not created by
// it.
var errSecretNotOwned = errors.New("already exists and is not owned by this rate limit service")

// readOwnedSecret reads the Secret name of the dedicated RLS r. It returns nil when the Secret does
// not exist, and an error when it can't be read or was not created by r.
func (i *Infra) readOwnedSecret(ctx context.Context, r *ratelimit.DedicatedResourceRender, name string) (*corev1.Secret, error) {
	secret := &corev1.Secret{}
	err := i.liveReader().Get(ctx, types.NamespacedName{Namespace: r.Namespace(), Name: name}, secret)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("failed to read Secret %s/%s: %w", r.Namespace(), name, err)
	case !ownedByDedicatedRLS(secret, r.Identity()):
		return nil, fmt.Errorf("the Secret %s/%s %w", r.Namespace(), name, errSecretNotOwned)
	}
	return secret, nil
}

// writeSecret creates desired when existing, the Secret read from the cluster, is nil, and
// otherwise updates existing to desired.
func (i *Infra) writeSecret(ctx context.Context, existing, desired *corev1.Secret) error {
	if existing == nil {
		if err := i.Client.Create(ctx, desired); err != nil {
			return errors.New(writeFailure("create", "Secret", desired.Namespace, desired.Name, err))
		}
		return nil
	}
	if equality.Semantic.DeepEqual(existing.Data, desired.Data) &&
		equality.Semantic.DeepEqual(existing.OwnerReferences, desired.OwnerReferences) &&
		maps.Equal(existing.Labels, desired.Labels) {
		return nil
	}
	existing.Data = desired.Data
	existing.Labels = desired.Labels
	existing.OwnerReferences = desired.OwnerReferences
	if err := i.Client.Update(ctx, existing); err != nil {
		return errors.New(writeFailure("update", "Secret", desired.Namespace, desired.Name, err))
	}
	return nil
}

// deleteOwnedSecret deletes the Secret name of the dedicated RLS, if it exists and is owned by it.
func (i *Infra) deleteOwnedSecret(ctx context.Context, r *ratelimit.DedicatedResourceRender, name string) error {
	existing, err := i.readOwnedSecret(ctx, r, name)
	switch {
	case errors.Is(err, errSecretNotOwned):
		return nil
	case err != nil:
		return err
	case existing == nil:
		return nil
	}
	if err := i.Client.Delete(ctx, existing); err != nil {
		return errors.New(writeFailure("delete", "Secret", r.Namespace(), name, err))
	}
	return nil
}

// CreateOrUpdateDedicatedRateLimitInfra reconciles the dedicated RLS and returns provisioning errors.
func (i *Infra) CreateOrUpdateDedicatedRateLimitInfra(ctx context.Context, rl *ir.RateLimitInfra) error {
	if rl == nil {
		return errors.New("rate limit infra ir is nil")
	}
	opts := ratelimit.DedicatedOptions{
		Infra:               rl,
		EnvoyGateway:        i.EnvoyGateway,
		ControllerNamespace: i.ControllerNamespace,
		ControllerResources: common.ControllerResources{
			Name:               i.ControllerName,
			FullName:           i.ControllerFullName,
			ServiceAccountName: i.ControllerServiceAccountName,
		},
		DNSDomain: i.DNSDomain,
	}

	if rl.OwnerReference != nil {
		uid, err := i.Client.GetUID(ctx, types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.OwnerReference.Name}, &gwapiv1.Gateway{})
		if err != nil {
			return fmt.Errorf("failed to get owning Gateway %s/%s: %w", rl.GatewayNamespace, rl.OwnerReference.Name, err)
		}
		opts.GatewayUID = uid
	}

	base := ratelimit.NewDedicatedResourceRender(&opts)
	id := base.Identity()
	ns := base.Namespace()

	var liveDeploy *appsv1.Deployment
	d := &appsv1.Deployment{}
	if err := i.liveReader().Get(ctx, types.NamespacedName{Namespace: ns, Name: id.ResourceName()}, d); err == nil {
		liveDeploy = d
	} else if !apierrors.IsNotFound(err) {
		return fmt.Errorf("failed to read Deployment %s/%s: %w", ns, id.ResourceName(), err)
	}
	live := liveTemplate(liveDeploy)

	now := i.clock()
	ca, caErr := i.loadRateLimitCA(ctx, now)
	certs, certErr := i.planCertificates(ctx, base, ca, caErr, now)
	proxyClient, proxyClientErr := i.planProxyClientCertificate(ctx, base, ca, now)
	errs := []error{certErr, proxyClientErr}

	// Write certificates before applying the pod template.
	template := ratelimit.DedicatedTemplate{CertificateVersion: live.CertificateVersion}
	// Secrets whose data is unchanged are still written, so their labels and owner references
	// follow the RLS, for example when its Gateway is recreated; writeSecret skips identical ones.
	if certs.data != nil {
		if err := i.writeSecret(ctx, certs.secret, base.OwnedSecret(id.CertificateSecretName(), certs.data)); err != nil {
			errs = append(errs, err)
		} else {
			template.CertificateVersion = certs.version
		}
	}
	// The proxy client certificate is used by the proxies, not the RLS pods, so it is not part of
	// the pod template.
	if proxyClient.data != nil {
		if err := i.writeSecret(ctx, proxyClient.secret, base.OwnedSecret(id.ProxyClientSecretName(), proxyClient.data)); err != nil {
			errs = append(errs, err)
		}
	}

	applyRedisCredentialMounts(rl, live, &template)

	opts.Template = template
	render := ratelimit.NewDedicatedResourceRender(&opts)
	if err := i.createOrUpdate(ctx, render); err != nil {
		return errors.Join(append(errs, err)...)
	}
	if cm, _ := render.ConfigMap(""); cm == nil {
		if err := i.deleteConfigMap(ctx, render); err != nil {
			errs = append(errs, fmt.Errorf("failed to delete statsd ConfigMap %s/%s: %w", ns, id.StatsdConfigMapName(), err))
		}
	}
	return errors.Join(errs...)
}
