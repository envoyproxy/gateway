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
	"github.com/envoyproxy/gateway/internal/infrastructure/kubernetes/ratelimit"
	"github.com/envoyproxy/gateway/internal/ir"
)

const (
	// controlPlaneCASecretName is the Secret in the controller namespace whose ca.crt is the
	// control plane CA, which signed the configuration server certificate.
	controlPlaneCASecretName = "envoy-gateway"
	controlPlaneCAKey        = "ca.crt"
)

// CreateOrUpdateDedicatedRateLimitInfra creates or updates the dedicated rate limit service of a
// Gateway, and reports the outcome to the provisioning store.
//
// Resources other than Secrets are applied first. The Secrets (the certificate Secret and, in the
// default deployment mode, the credential copies) are owned by the RLS Deployment, so they are
// written once the Deployment exists. The pod template only starts referencing a newly copied
// credential, and only changes its credential and certificate version annotations, after the
// Secrets it depends on have been written, so a pod started for a new template never reads a
// stale controller-owned Secret. When a Secret write fails, those parts of the template are left
// unchanged.
func (i *Infra) CreateOrUpdateDedicatedRateLimitInfra(ctx context.Context, rl *ir.RateLimitInfra) error {
	if rl == nil {
		return errors.New("rate limit infra ir is nil")
	}
	gw := types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.GatewayName}
	id := scope.Gateway(gw)
	st := &dedicatedStatus{}
	result := scope.ProvisioningResult{
		Namespace:         rl.Namespace,
		Name:              id.ResourceName(),
		CredentialVersion: rl.CredentialVersion,
	}

	certVersion, err := i.reconcileDedicatedRateLimit(ctx, rl, st)
	result.CertificateVersion = certVersion
	result.Reason, result.Message = st.result()
	i.provisioning().Store(gw, &result)
	if err == nil && st.failed != nil {
		err = errors.New(strings.Join(st.failed, "; "))
	}
	return err
}

// DeleteDedicatedRateLimitInfra deletes the dedicated rate limit service of the Gateway gw running
// in namespace, selected by its labels. The Secrets are owned by the RLS Deployment and garbage
// collected with it; they are also deleted explicitly when the controller is allowed to, so
// removal never depends on Secret permissions.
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
	for _, name := range r.OwnedSecretNames() {
		if err := i.deleteOwnedSecret(ctx, r, name); err != nil {
			i.logger.Info("could not delete dedicated rate limit Secret, leaving it to garbage collection",
				"namespace", namespace, "name", name, "error", err.Error())
		}
	}
	i.provisioning().Delete(gw)
	return nil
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

func (i *Infra) provisioning() *scope.ProvisioningStore {
	return i.rateLimitProvisioning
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

// dedicatedStatus collects the failures of one reconciliation of a dedicated RLS.
type dedicatedStatus struct {
	invalid     []string
	certificate []string
	failed      []string
}

func (s *dedicatedStatus) invalidCredentials(msg string) { s.invalid = append(s.invalid, msg) }

func (s *dedicatedStatus) certificateUnavailable(msg string) {
	s.certificate = append(s.certificate, msg)
}
func (s *dedicatedStatus) provisioningFailed(msg string) { s.failed = append(s.failed, msg) }

// result returns the highest priority reason and its messages.
func (s *dedicatedStatus) result() (string, string) {
	switch {
	case len(s.invalid) > 0:
		return scope.ReasonInvalidCredentials, strings.Join(s.invalid, "; ")
	case len(s.certificate) > 0:
		return scope.ReasonCertificateUnavailable, strings.Join(s.certificate, "; ")
	case len(s.failed) > 0:
		return scope.ReasonProvisioningFailed, strings.Join(s.failed, "; ")
	}
	return "", ""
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
	t.CredentialVersion = d.Spec.Template.Annotations[scope.AnnotationCredentialVersion]
	t.CertificateVersion = d.Spec.Template.Annotations[scope.AnnotationCertificateVersion]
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
				}
			}
		}
	}
	for vi := range d.Spec.Template.Spec.Volumes {
		v := &d.Spec.Template.Spec.Volumes[vi]
		if v.Name == "redis-certs" && v.Secret != nil {
			m := &ratelimit.SecretMount{SecretName: v.Secret.SecretName}
			for _, item := range v.Secret.Items {
				m.Keys = append(m.Keys, item.Key)
			}
			t.RedisTLS = m
		}
	}
	return t
}

// credentialPlan is the desired state of one credential of a dedicated RLS.
type credentialPlan struct {
	purpose ir.RateLimitCredentialPurpose
	// mount is the reference the final pod template carries, or nil.
	mount *ratelimit.SecretMount
	// copyName is the controller-owned copy Secret, set when the source Secret is not in the
	// RLS namespace.
	copyName string
	// copyData is the desired content of the copy, or nil when the copy must be deleted.
	copyData map[string][]byte
	// keepCopy leaves an existing copy untouched, when the source could not be read.
	keepCopy bool
}

func (p *credentialPlan) copyBacked() bool {
	return p.copyName != "" && p.mount != nil && p.mount.SecretName == p.copyName
}

func copySecretName(id scope.Identity, purpose ir.RateLimitCredentialPurpose) string {
	if purpose == ir.RateLimitCredentialRedisTLS {
		return id.RedisTLSSecretName()
	}
	return id.RedisURLSecretName()
}

func liveMount(t ratelimit.DedicatedTemplate, purpose ir.RateLimitCredentialPurpose) *ratelimit.SecretMount {
	if purpose == ir.RateLimitCredentialRedisTLS {
		return t.RedisTLS
	}
	return t.RedisURL
}

func describeCredential(c *ir.RateLimitCredential) string {
	what := "Redis URL"
	if c.Purpose == ir.RateLimitCredentialRedisTLS {
		what = "Redis TLS certificate"
	}
	return fmt.Sprintf("%s Secret reference %s/%s", what, c.SecretNamespace, c.SecretName)
}

// planCredentials resolves where each credential is read from. An invalid reference is never
// newly added to the pod template, but a reference the live Deployment already carries for it is
// retained.
func (i *Infra) planCredentials(ctx context.Context, rl *ir.RateLimitInfra, id scope.Identity,
	live ratelimit.DedicatedTemplate, st *dedicatedStatus,
) []*credentialPlan {
	var plans []*credentialPlan
	for _, c := range rl.Credentials {
		if c == nil {
			continue
		}
		p := &credentialPlan{purpose: c.Purpose}
		direct := c.SecretNamespace == rl.Namespace
		source := c.SecretName
		if !direct {
			p.copyName = copySecretName(id, c.Purpose)
			source = p.copyName
		}
		retain := func() {
			if m := liveMount(live, c.Purpose); m != nil && m.SecretName == source {
				p.mount = m
			}
		}

		if !c.Valid {
			st.invalidCredentials(describeCredential(c) + " is invalid: the Secret or a key is missing, or the reference is not allowed")
			retain()
			plans = append(plans, p)
			continue
		}
		if direct {
			p.mount = &ratelimit.SecretMount{SecretName: c.SecretName, Keys: slices.Clone(c.Keys)}
			plans = append(plans, p)
			continue
		}

		secret := &corev1.Secret{}
		err := i.Client.Get(ctx, types.NamespacedName{Namespace: c.SecretNamespace, Name: c.SecretName}, secret)
		switch {
		case apierrors.IsNotFound(err):
			st.invalidCredentials(describeCredential(c) + " is invalid: the Secret does not exist")
			retain()
		case err != nil:
			st.provisioningFailed(fmt.Sprintf("failed to read %s: %v", describeCredential(c), err))
			p.keepCopy = true
			retain()
		default:
			data := make(map[string][]byte, len(c.Keys))
			var missing []string
			for _, k := range c.Keys {
				v, ok := secret.Data[k]
				if !ok {
					missing = append(missing, k)
					continue
				}
				data[k] = v
			}
			if len(missing) > 0 {
				st.invalidCredentials(fmt.Sprintf("%s is invalid: missing key(s) %s", describeCredential(c), strings.Join(missing, ", ")))
				retain()
				break
			}
			p.copyData = data
			p.mount = &ratelimit.SecretMount{SecretName: p.copyName, Keys: slices.Clone(c.Keys)}
		}
		plans = append(plans, p)
	}
	return plans
}

// certificatePlan is the desired content of the certificate Secret of a dedicated RLS.
type certificatePlan struct {
	data    map[string][]byte
	version string
	// write is true when data must be written to the Secret.
	write bool
	// usable is true when the Secret will hold data once written.
	usable bool
}

// planCertificates computes the certificate Secret content, reusing existing certificates that
// still match the RLS CA, the identity and the Service names.
func (i *Infra) planCertificates(ctx context.Context, r *ratelimit.DedicatedResourceRender, st *dedicatedStatus) certificatePlan {
	id := r.Identity()
	var existing map[string][]byte
	secret := &corev1.Secret{}
	err := i.liveReader().Get(ctx, types.NamespacedName{Namespace: r.Namespace(), Name: id.CertificateSecretName()}, secret)
	switch {
	case apierrors.IsNotFound(err):
	case err != nil:
		st.provisioningFailed(fmt.Sprintf("failed to read certificate Secret %s/%s: %v", r.Namespace(), id.CertificateSecretName(), err))
		return certificatePlan{}
	case !ownedByDedicatedRLS(secret, id):
		st.provisioningFailed(fmt.Sprintf("certificate Secret %s/%s already exists and is not owned by this rate limit service", r.Namespace(), id.CertificateSecretName()))
		return certificatePlan{}
	default:
		existing = secret.Data
	}
	keep := func() certificatePlan {
		if existing == nil {
			return certificatePlan{}
		}
		return certificatePlan{data: existing, version: certificateVersion(existing), usable: true}
	}

	now := i.clock()
	ca, err := i.loadRateLimitCA(ctx, now)
	if err != nil {
		st.certificateUnavailable(err.Error())
		return keep()
	}
	cpCA, err := i.controlPlaneCA(ctx)
	if err != nil {
		st.certificateUnavailable(err.Error())
		return keep()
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
	for _, leaf := range leaves {
		certPEM, keyPEM := existing[leaf.certKey], existing[leaf.keyKey]
		switch {
		case existing != nil && ca.LeafMatches(certPEM, keyPEM, &leaf.req, now):
			// Reuse: certificates are never renewed periodically.
		case existing != nil && leafExpired(ca, certPEM, keyPEM, &leaf.req, now):
			// Expiry alone does not trigger replacement.
			st.certificateUnavailable(fmt.Sprintf("certificate %q in Secret %s/%s is expired or not yet valid",
				leaf.certKey, r.Namespace(), id.CertificateSecretName()))
		default:
			certPEM, keyPEM, err = ca.Issue(&leaf.req, now)
			if err != nil {
				st.certificateUnavailable(fmt.Sprintf("failed to issue certificate %q: %v", leaf.certKey, err))
				return keep()
			}
		}
		data[leaf.certKey] = certPEM
		data[leaf.keyKey] = keyPEM
	}

	return certificatePlan{
		data:    data,
		version: certificateVersion(data),
		write:   existing == nil || !equality.Semantic.DeepEqual(existing, data),
		usable:  true,
	}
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

// writeOwnedSecret creates or updates desired. It never modifies a Secret it did not create.
func (i *Infra) writeOwnedSecret(ctx context.Context, r *ratelimit.DedicatedResourceRender, desired *corev1.Secret) error {
	existing := &corev1.Secret{}
	err := i.liveReader().Get(ctx, client.ObjectKeyFromObject(desired), existing)
	switch {
	case apierrors.IsNotFound(err):
		if err := i.Client.Create(ctx, desired); err != nil {
			return errors.New(writeFailure("create", "Secret", desired.Namespace, desired.Name, err))
		}
		return nil
	case err != nil:
		return fmt.Errorf("failed to read Secret %s/%s: %w", desired.Namespace, desired.Name, err)
	}
	if !ownedByDedicatedRLS(existing, r.Identity()) {
		return fmt.Errorf("the Secret %s/%s already exists and is not owned by this rate limit service", desired.Namespace, desired.Name)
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
	existing := &corev1.Secret{}
	err := i.liveReader().Get(ctx, types.NamespacedName{Namespace: r.Namespace(), Name: name}, existing)
	switch {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		return fmt.Errorf("failed to read Secret %s/%s: %w", r.Namespace(), name, err)
	}
	if !ownedByDedicatedRLS(existing, r.Identity()) {
		return nil
	}
	if err := i.Client.Delete(ctx, existing); err != nil {
		return errors.New(writeFailure("delete", "Secret", r.Namespace(), name, err))
	}
	return nil
}

// reconcileDedicatedRateLimit reconciles the dedicated RLS of rl and returns the certificate
// version the pod template must carry. Failures that are reported through st only are not
// returned as errors.
func (i *Infra) reconcileDedicatedRateLimit(ctx context.Context, rl *ir.RateLimitInfra, st *dedicatedStatus) (string, error) {
	opts := ratelimit.DedicatedOptions{
		Infra:               rl,
		EnvoyGateway:        i.EnvoyGateway,
		ControllerNamespace: i.ControllerNamespace,
		DNSDomain:           i.DNSDomain,
	}

	if rl.OwnerReference != nil {
		uid, err := i.Client.GetUID(ctx, types.NamespacedName{Namespace: rl.GatewayNamespace, Name: rl.OwnerReference.Name}, &gwapiv1.Gateway{})
		if err != nil {
			st.provisioningFailed(fmt.Sprintf("failed to get owning Gateway %s/%s: %v", rl.GatewayNamespace, rl.OwnerReference.Name, err))
			return "", err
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
		st.provisioningFailed(fmt.Sprintf("failed to read Deployment %s/%s: %v", ns, id.ResourceName(), err))
		return "", err
	}
	live := liveTemplate(liveDeploy)

	certs := i.planCertificates(ctx, base, st)
	creds := i.planCredentials(ctx, rl, id, live, st)

	// Stage 1: everything except the parts of the pod template that depend on Secrets the
	// controller has not written yet, which keep their live values.
	staged := ratelimit.DedicatedTemplate{
		CredentialVersion:  live.CredentialVersion,
		CertificateVersion: live.CertificateVersion,
	}
	for _, p := range creds {
		m := p.mount
		if p.copyBacked() {
			m = liveMount(live, p.purpose)
		}
		setMount(&staged, p.purpose, m)
	}
	opts.Template = staged
	stagedRender := ratelimit.NewDedicatedResourceRender(&opts)
	if err := i.createOrUpdate(ctx, stagedRender); err != nil {
		st.provisioningFailed(err.Error())
		return certs.version, err
	}
	if cm, _ := stagedRender.ConfigMap(""); cm == nil {
		if err := i.deleteConfigMap(ctx, stagedRender); err != nil {
			i.logger.Error(err, "failed to delete statsd ConfigMap of dedicated rate limit service", "namespace", ns, "name", id.StatsdConfigMapName())
		}
	}

	deploy := &appsv1.Deployment{}
	if err := i.liveReader().Get(ctx, types.NamespacedName{Namespace: ns, Name: id.ResourceName()}, deploy); err != nil {
		st.provisioningFailed(fmt.Sprintf("failed to read Deployment %s/%s: %v", ns, id.ResourceName(), err))
		return certs.version, err
	}

	// Stage 2: write the Secrets, owned by the Deployment.
	final := staged
	if certs.usable {
		certsWritten := true
		if certs.write {
			if err := i.writeOwnedSecret(ctx, base, base.OwnedSecret(id.CertificateSecretName(), certs.data, deploy.UID)); err != nil {
				st.provisioningFailed(err.Error())
				certsWritten = false
			}
		}
		if certsWritten {
			final.CertificateVersion = certs.version
		}
	}

	credentialsWritten := true
	wantedCopies := map[string]bool{}
	for _, p := range creds {
		switch {
		case p.copyName == "":
		case p.keepCopy:
			wantedCopies[p.copyName] = true
			credentialsWritten = false
		case p.copyData != nil:
			wantedCopies[p.copyName] = true
			if err := i.writeOwnedSecret(ctx, base, base.OwnedSecret(p.copyName, p.copyData, deploy.UID)); err != nil {
				st.provisioningFailed(err.Error())
				credentialsWritten = false
				continue
			}
			setMount(&final, p.purpose, p.mount)
		}
	}
	for _, name := range []string{id.RedisURLSecretName(), id.RedisTLSSecretName()} {
		if wantedCopies[name] {
			continue
		}
		if err := i.deleteOwnedSecret(ctx, base, name); err != nil {
			st.provisioningFailed(err.Error())
			credentialsWritten = false
		}
	}
	if credentialsWritten {
		final.CredentialVersion = rl.CredentialVersion
	}

	// Stage 3: point the pod template at the written Secrets and their versions.
	if equality.Semantic.DeepEqual(final, staged) {
		return certs.version, nil
	}
	opts.Template = final
	if err := i.createOrUpdateDeployment(ctx, ratelimit.NewDedicatedResourceRender(&opts)); err != nil {
		st.provisioningFailed(fmt.Sprintf("failed to update Deployment %s/%s: %v", ns, id.ResourceName(), err))
		return certs.version, err
	}
	return certs.version, nil
}

func setMount(t *ratelimit.DedicatedTemplate, purpose ir.RateLimitCredentialPurpose, m *ratelimit.SecretMount) {
	if purpose == ir.RateLimitCredentialRedisTLS {
		t.RedisTLS = m
		return
	}
	t.RedisURL = m
}
