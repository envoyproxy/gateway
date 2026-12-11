// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

// Package scope defines the identities of rate limit services (RLS): the shared RLS
// configured in EnvoyGateway.rateLimit, and the dedicated RLS of a Gateway configured in
// EnvoyProxy.spec.rateLimit. Resource names, labels, the configuration snapshot node ID,
// certificate identities and Redis key prefixes of a dedicated RLS are all derived here from
// its Gateway's namespace and name, so they stay stable when its settings change.
package scope

import (
	"fmt"
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/types"

	"github.com/envoyproxy/gateway/internal/utils"
)

const (
	// SharedName is the name of the shared RLS resources, and its configuration snapshot node ID.
	SharedName = "envoy-ratelimit"

	// CASecretName is the name of the Secret in the controller namespace that holds the RLS CA,
	// which signs the certificates of dedicated RLS and of the proxies that call them.
	CASecretName = "envoy-rate-limit-ca" //nolint:gosec // A Secret name, not a credential.

	// LabelScope is set on every dedicated RLS resource to the kind of its scope.
	LabelScope = "gateway.envoyproxy.io/ratelimit-scope"
	// KindGateway is the LabelScope value of a dedicated RLS that serves one Gateway.
	KindGateway = "gateway"

	// LabelOwningGatewayNamespace and LabelOwningGatewayName match the labels Envoy Gateway
	// sets on proxy resources.
	LabelOwningGatewayNamespace = "gateway.envoyproxy.io/owning-gateway-namespace"
	LabelOwningGatewayName      = "gateway.envoyproxy.io/owning-gateway-name"

	// GatewayResourcePrefix is the prefix of every generated dedicated RLS name. It includes
	// the scope kind, so a future scope kind can't collide with it, and it never equals
	// SharedName.
	GatewayResourcePrefix = SharedName + "-gw-"

	// nodeIDPrefix is the prefix of the configuration snapshot node ID, which is also the URI
	// SAN of the configuration client certificate of a dedicated RLS.
	nodeIDPrefix = "urn:envoy-gateway:ratelimit:"
)

// GatewayIdentity returns the scope identity of the dedicated RLS of the Gateway nn.
func GatewayIdentity(nn types.NamespacedName) Identity {
	return Identity{Kind: KindGateway, Gateway: nn}
}

// Identity is the scope identity of a dedicated RLS.
type Identity struct {
	// Kind is the scope kind, currently only KindGateway.
	Kind string
	// Gateway is the Gateway served by the dedicated RLS.
	Gateway types.NamespacedName
}

// ResourceName returns the name of the Deployment, Service, ServiceAccount, HPA and PDB of the
// dedicated RLS. Its 120-bit digest makes it infeasible to choose another Gateway whose names
// collide with it, and the names derived from it are still valid DNS labels.
func (id Identity) ResourceName() string {
	return GatewayResourcePrefix + utils.Digest256(id.Gateway.String())[:30]
}

// StatsdConfigMapName returns the name of the statsd exporter ConfigMap of the dedicated RLS.
func (id Identity) StatsdConfigMapName() string {
	return id.ResourceName() + "-statsd"
}

// CertificateSecretName returns the name of the Secret that holds the serving and
// configuration client certificates of the dedicated RLS.
func (id Identity) CertificateSecretName() string {
	return id.ResourceName() + "-certs"
}

// ProxyClientSecretName returns the name of the Secret that holds the client certificate the
// Gateway's proxies present to the dedicated RLS. It is written by the infrastructure and read
// by the translator, so the certificate stays stable across translations, controller restarts
// and replicas.
func (id Identity) ProxyClientSecretName() string {
	return id.ResourceName() + "-proxy-client"
}

// NodeID returns the configuration snapshot node ID of the dedicated RLS. It is also the URI SAN
// of its configuration client certificate, so the configuration server can map the certificate
// to the only snapshot it may fetch.
func (id Identity) NodeID() string {
	return nodeIDPrefix + id.Gateway.Namespace + ":" + id.Gateway.Name
}

// NodeIDURI returns NodeID as a URL, for use as a certificate URI SAN.
func (id Identity) NodeIDURI() *url.URL {
	u, _ := url.Parse(id.NodeID())
	return u
}

// CacheKeyPrefix returns the Redis key prefix of the dedicated RLS. Domains only consist of
// Kubernetes names, listener names and '/', so no key of the shared RLS without a prefix
// contains ':' before its first '_', and keys of different dedicated RLS differ before their
// first ':'.
func (id Identity) CacheKeyPrefix() string {
	return id.Gateway.Namespace + "/" + id.Gateway.Name + ":"
}

// Labels returns the labels set on every resource and pod of the dedicated RLS. They are also
// its selector labels, so no selector spans dedicated RLS or the shared RLS.
func (id Identity) Labels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       id.ResourceName(),
		"app.kubernetes.io/component":  "ratelimit",
		"app.kubernetes.io/managed-by": "envoy-gateway",
		LabelScope:                     id.Kind,
		LabelOwningGatewayNamespace:    id.Gateway.Namespace,
		LabelOwningGatewayName:         id.Gateway.Name,
	}
}

// ServiceFQDN returns the fully qualified DNS name of the Service of the dedicated RLS running in
// namespace. It is the certificate identity of the Gateway: proxies verify it in the RLS serving
// certificate, and the RLS requires it in proxy client certificates.
func (id Identity) ServiceFQDN(namespace, dnsDomain string) string {
	return fmt.Sprintf("%s.%s.svc.%s", id.ResourceName(), namespace, dnsDomain)
}

// Namespace returns the namespace where the dedicated RLS of a Gateway in gatewayNamespace runs: next
// to the Gateway's proxies, in the controller namespace, or in the Gateway's namespace in Gateway
// Namespace Mode.
func Namespace(gatewayNamespaceMode bool, controllerNamespace, gatewayNamespace string) string {
	if gatewayNamespaceMode {
		return gatewayNamespace
	}
	return controllerNamespace
}

// Instance is a dedicated RLS found in the cluster.
type Instance struct {
	// Gateway is the Gateway the dedicated RLS serves.
	Gateway types.NamespacedName
	// Namespace is the namespace the dedicated RLS runs in.
	Namespace string
	// GatewayExists is false only when the Gateway is known not to exist.
	GatewayExists bool
}

// ParseNodeID returns the scope identity of a dedicated RLS node ID, or false if nodeID is not
// the node ID of a dedicated RLS.
func ParseNodeID(nodeID string) (Identity, bool) {
	rest, ok := strings.CutPrefix(nodeID, nodeIDPrefix)
	if !ok {
		return Identity{}, false
	}
	ns, name, ok := strings.Cut(rest, ":")
	if !ok || ns == "" || name == "" || strings.Contains(name, ":") {
		return Identity{}, false
	}
	return GatewayIdentity(types.NamespacedName{Namespace: ns, Name: name}), true
}
