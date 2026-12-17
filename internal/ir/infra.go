// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package ir

import (
	"encoding/json"
	"errors"
	"fmt"

	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
)

const (
	DefaultProxyName       = "default"
	MaxPort          int32 = 65535
)

// Infra defines managed infrastructure.
// +k8s:deepcopy-gen=true
type Infra struct {
	// Proxy defines managed proxy infrastructure.
	Proxy *ProxyInfra `json:"proxy" yaml:"proxy"`
	// RateLimit defines the managed dedicated rate limit service of the Gateway, if any.
	// When nil, any dedicated rate limit service of the Gateway is removed, unless KeepRateLimit
	// is set.
	RateLimit *RateLimitInfra `json:"rateLimit,omitempty" yaml:"rateLimit,omitempty"`
	// KeepRateLimit leaves any dedicated rate limit service of the Gateway as it is. It is set for
	// a Gateway that is not accepted and whose dedicated rate limit service could not be resolved,
	// so a broken configuration does not remove it, as for the Gateway's proxy infrastructure.
	KeepRateLimit bool `json:"keepRateLimit,omitempty" yaml:"keepRateLimit,omitempty"`
}

// RateLimitInfra defines the managed dedicated rate limit service (RLS) of a Gateway.
// +k8s:deepcopy-gen=true
type RateLimitInfra struct {
	// GatewayNamespace and GatewayName identify the Gateway that the RLS serves. All names,
	// labels and identities of the RLS are derived from them.
	GatewayNamespace string `json:"gatewayNamespace" yaml:"gatewayNamespace"`
	GatewayName      string `json:"gatewayName" yaml:"gatewayName"`
	// Namespace is the namespace the RLS runs in: the namespace of the Gateway's proxies.
	Namespace string `json:"namespace" yaml:"namespace"`
	// Config holds the rate limit settings from the Gateway's EnvoyProxy.
	Config *egv1a1.RateLimit `json:"config" yaml:"config"`
	// Deployment, HPA and PDB hold the workload settings from the Gateway's EnvoyProxy.
	Deployment *egv1a1.KubernetesDeploymentSpec              `json:"deployment,omitempty" yaml:"deployment,omitempty"`
	HPA        *egv1a1.KubernetesHorizontalPodAutoscalerSpec `json:"hpa,omitempty" yaml:"hpa,omitempty"`
	PDB        *egv1a1.KubernetesPodDisruptionBudgetSpec     `json:"pdb,omitempty" yaml:"pdb,omitempty"`
	// OwnerReference is the owner of all RLS resources, including its Secrets, or nil when they
	// have no owner (the default deployment mode, where the RLS runs in the controller namespace).
	OwnerReference *ResourceMetadata `json:"ownerReference,omitempty" yaml:"ownerReference,omitempty"`
	// Credentials are the resolved Secret references of the Redis settings.
	Credentials []*RateLimitCredential `json:"credentials,omitempty" yaml:"credentials,omitempty"`
	// CAVersion is a hash of the UID and resourceVersion of the RLS CA Secret. The
	// infrastructure never reads it: it exists only so that this IR changes when the Secret is
	// created, fixed or replaced, since the infrastructure reconciles a dedicated rate limit
	// service only when its IR changes. Without it, a CA change would leave the IR unchanged and
	// the certificates of the service and of its Gateway's proxies would not be reissued under
	// the new CA.
	CAVersion string `json:"caVersion,omitempty" yaml:"caVersion,omitempty"`
	// ProxyClientVersion hashes the generated client Secret's UID and resourceVersion.
	// It is empty when the Secret is missing.
	ProxyClientVersion string `json:"proxyClientVersion,omitempty" yaml:"proxyClientVersion,omitempty"`
	// ServerVersion tracks the serving and configuration certificate Secret in the same way.
	ServerVersion string `json:"serverVersion,omitempty" yaml:"serverVersion,omitempty"`
}

// RateLimitCredentialPurpose is what a credential of a dedicated rate limit service is used for.
type RateLimitCredentialPurpose string

const (
	// RateLimitCredentialRedisURL is the Redis URL, from RateLimitRedisSettings.URLRef.
	RateLimitCredentialRedisURL RateLimitCredentialPurpose = "RedisURL"
	// RateLimitCredentialRedisTLS is the Redis client certificate, from RedisTLSSettings.CertificateRef.
	RateLimitCredentialRedisTLS RateLimitCredentialPurpose = "RedisTLS"
)

// RateLimitCredentialState is the translator's validation result for the observed Secret version.
type RateLimitCredentialState string

const (
	// RateLimitCredentialValid means the reference is allowed and the required data is usable.
	RateLimitCredentialValid RateLimitCredentialState = "Valid"
	// RateLimitCredentialMissing means an allowed Secret or one of its required keys is missing.
	RateLimitCredentialMissing RateLimitCredentialState = "Missing"
	// RateLimitCredentialInvalid means the required keys exist but their contents are unusable.
	RateLimitCredentialInvalid RateLimitCredentialState = "Invalid"
	// RateLimitCredentialDenied means the Secret reference is not allowed.
	RateLimitCredentialDenied RateLimitCredentialState = "Denied"
)

// RateLimitCredential is a resolved Secret reference of a dedicated rate limit service.
// +k8s:deepcopy-gen=true
type RateLimitCredential struct {
	// Purpose is what the credential is used for.
	Purpose RateLimitCredentialPurpose `json:"purpose" yaml:"purpose"`
	// SecretNamespace and SecretName identify the source Secret.
	SecretNamespace string `json:"secretNamespace" yaml:"secretNamespace"`
	SecretName      string `json:"secretName" yaml:"secretName"`
	// Keys are the keys of the source Secret used by the RLS.
	Keys []string `json:"keys" yaml:"keys"`
	// State determines whether infrastructure may add or retain the mount. Infrastructure
	// applies this result without rereading or revalidating the Redis credential.
	State RateLimitCredentialState `json:"state" yaml:"state"`
	// Version is a hash of non-secret version data of the credential: its purpose, resolved
	// namespace and name, selected keys, source Secret version, and state. The Secret version is
	// its UID and resourceVersion, so any update to the source Secret changes it, without exposing
	// Secret data. Once the credential is applied, it is set as an annotation on the RLS pod
	// template, so a change to it rolls the RLS.
	Version string `json:"version" yaml:"version"`
}

func (i *Infra) YAMLString() string {
	y, _ := yaml.Marshal(i)
	return string(y)
}

func (i *Infra) JSONString() string {
	j, _ := json.Marshal(i)
	return string(j)
}

// ProxyInfra defines managed proxy infrastructure.
// +k8s:deepcopy-gen=true
type ProxyInfra struct {
	// Metadata defines metadata for the managed proxy infrastructure.
	Metadata *InfraMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// Name is the name used for managed proxy infrastructure.
	Name string `json:"name" yaml:"name"`
	// Namespace is the namespace used for managed proxy infrastructure.
	Namespace string `json:"namespace" yaml:"namespace"`
	// Config defines user-facing configuration of the managed proxy infrastructure.
	Config *egv1a1.EnvoyProxy `json:"config,omitempty" yaml:"config,omitempty"`
	// Listeners define the listeners exposed by the proxy infrastructure.
	Listeners []*ProxyListener `json:"listeners,omitempty" yaml:"listeners,omitempty"`
	// Addresses contain the external addresses this gateway has been
	// requested to be available at.
	Addresses []string `json:"addresses,omitempty" yaml:"addresses,omitempty"`
	// ResolvedMetricSinks contains pre-resolved OpenTelemetry metric sink destinations.
	// This is populated during gateway-api translation when BackendRefs point to Backend resources.
	ResolvedMetricSinks []ResolvedMetricSink `json:"resolvedMetricSinks,omitempty" yaml:"resolvedMetricSinks,omitempty"`
}

// ResolvedMetricSink defines a resolved OpenTelemetry metrics sink.
// Follows the same pattern as ir.Tracing: uses RouteDestination for endpoint+TLS and gwapiv1.HTTPHeader for headers.
// +k8s:deepcopy-gen=true
type ResolvedMetricSink struct {
	// Destination contains the endpoint and TLS configuration.
	Destination RouteDestination `json:"destination" yaml:"destination"`
	// Authority is the gRPC authority header value (typically SNI or hostname).
	Authority string `json:"authority,omitempty" yaml:"authority,omitempty"`
	// Headers to send with OTLP export requests.
	Headers []gwapiv1.HTTPHeader `json:"headers,omitempty" yaml:"headers,omitempty"`
	// ResourceAttributes is a map of resource attributes for the metrics sink.
	ResourceAttributes map[string]string `json:"resourceAttributes,omitempty" yaml:"resourceAttributes,omitempty"`
	// ReportCountersAsDeltas configures counters to use delta temporality.
	ReportCountersAsDeltas bool `json:"reportCountersAsDeltas,omitempty" yaml:"reportCountersAsDeltas,omitempty"`
	// ReportHistogramsAsDeltas configures histograms to use delta temporality.
	ReportHistogramsAsDeltas bool `json:"reportHistogramsAsDeltas,omitempty" yaml:"reportHistogramsAsDeltas,omitempty"`
	// Prefix is prepended to emitted stat names, the full stat name will be `<prefix>.<stat_name>`.
	Prefix string `json:"prefix,omitempty" yaml:"prefix,omitempty"`
}

// InfraMetadata defines metadata for the managed proxy infrastructure.
// +k8s:deepcopy-gen=true
type InfraMetadata struct {
	// Annotations define a map of string keys and values that can be used to
	// organize and categorize proxy infrastructure objects.
	Annotations map[string]string `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	// Labels define a map of string keys and values that can be used to organize
	// and categorize proxy infrastructure objects.
	Labels map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
	// OwnerReference define the values that be used to set ownerReference for proxy infrastructure objects.
	OwnerReference *ResourceMetadata `json:"ownerReference,omitempty" yaml:"ownerReference,omitempty"`
}

// ProxyListener defines the listener configuration of the proxy infrastructure.
// +k8s:deepcopy-gen=true
type ProxyListener struct {
	// Name of the ProxyListener
	Name string `json:"name" yaml:"name"`
	// Ports define network ports of the listener.
	Ports []ListenerPort `json:"ports,omitempty" yaml:"ports,omitempty"`
	// HTTP3 provides HTTP/3 configuration on the listener.
	// +optional
	HTTP3 *HTTP3Settings `json:"http3,omitempty"`
}

// HTTP3Settings provides HTTP/3 configuration on the listener.
// +k8s:deepcopy-gen=true
type HTTP3Settings struct {
	// AdvertisedPort specifies the port advertised to clients in the HTTP/3 alt-svc response header.
	AdvertisedPort *uint32 `json:"advertisedPort,omitempty" yaml:"advertisedPort,omitempty"`
}

// ListenerPort defines a network port of a listener.
// +k8s:deepcopy-gen=true
type ListenerPort struct {
	// Name is the name of the listener port.
	Name string `json:"name" yaml:"name"`
	// Protocol is the protocol that the listener port will listener for.
	Protocol ProtocolType `json:"protocol" yaml:"protocol"`
	// ServicePort is the port number the proxy service is listening on.
	ServicePort int32 `json:"servicePort" yaml:"servicePort"`
	// ContainerPort is the port number the proxy container is listening on.
	ContainerPort int32 `json:"containerPort" yaml:"containerPort"`
}

// ProtocolType defines the application protocol accepted by a ListenerPort.
//
// Valid values include "HTTP" and "HTTPS".
type ProtocolType string

const (
	// HTTPProtocolType accepts cleartext HTTP/1.1 sessions over TCP or HTTP/2
	// over cleartext.
	HTTPProtocolType ProtocolType = "HTTP"

	// HTTPSProtocolType accepts HTTP/1.1 or HTTP/2 sessions over TLS.
	HTTPSProtocolType ProtocolType = "HTTPS"

	// TLSProtocolType accepts TLS sessions over TCP.
	TLSProtocolType ProtocolType = "TLS"

	// TCPProtocolType accepts TCP connection.
	TCPProtocolType ProtocolType = "TCP"

	// UDPProtocolType accepts UDP connection.
	UDPProtocolType ProtocolType = "UDP"
)

// NewInfra returns a new Infra with default parameters.
func NewInfra() *Infra {
	return &Infra{
		Proxy: NewProxyInfra(),
	}
}

// NewProxyInfra returns a new ProxyInfra with default parameters.
func NewProxyInfra() *ProxyInfra {
	return &ProxyInfra{
		Metadata: NewInfraMetadata(),
		Name:     DefaultProxyName,
	}
}

// NewProxyListeners returns a new slice of ProxyListener with default parameters.
func NewProxyListeners() []*ProxyListener {
	return []*ProxyListener{
		{
			Ports: nil,
		},
	}
}

// NewInfraMetadata returns a new InfraMetadata.
func NewInfraMetadata() *InfraMetadata {
	return &InfraMetadata{
		Labels: map[string]string{},
	}
}

// GetProxyInfra returns the ProxyInfra.
func (i *Infra) GetProxyInfra() *ProxyInfra {
	if i.Proxy == nil {
		i.Proxy = NewProxyInfra()
		return i.Proxy
	}
	if len(i.Proxy.Name) == 0 {
		i.Proxy.Name = DefaultProxyName
	}
	if len(i.Proxy.Listeners) == 0 {
		i.Proxy.Listeners = NewProxyListeners()
	}
	if i.Proxy.Metadata == nil {
		i.Proxy.Metadata = NewInfraMetadata()
	}

	return i.Proxy
}

// GetProxyMetadata returns the InfraMetadata.
func (p *ProxyInfra) GetProxyMetadata() *InfraMetadata {
	if p.Metadata == nil {
		p.Metadata = NewInfraMetadata()
	}

	return p.Metadata
}

// GetProxyConfig returns the ProxyInfra config.
func (p *ProxyInfra) GetProxyConfig() *egv1a1.EnvoyProxy {
	if p.Config == nil {
		p.Config = new(egv1a1.EnvoyProxy)
	}

	return p.Config
}

// Validate validates the provided Infra.
func (i *Infra) Validate() error {
	if i == nil {
		return errors.New("infra ir is nil")
	}

	var errs []error

	if i.Proxy != nil {
		if err := i.Proxy.Validate(); err != nil {
			errs = append(errs, err)
		}
	}

	return utilerrors.NewAggregate(errs)
}

// Validate validates the provided ProxyInfra.
func (p *ProxyInfra) Validate() error {
	var errs []error

	if len(p.Name) == 0 {
		errs = append(errs, errors.New("name field required"))
	}

	if len(p.Listeners) > 0 {
		for i := range p.Listeners {
			listener := p.Listeners[i]
			if len(listener.Ports) == 0 {
				errs = append(errs, errors.New("listener ports field required"))
			}
			for j := range listener.Ports {
				if len(listener.Ports[j].Name) == 0 {
					errs = append(errs, errors.New("listener name field required"))
				}
				if listener.Ports[j].ServicePort < 1 || listener.Ports[j].ServicePort > MaxPort {
					errs = append(errs, errors.New("listener service port must be a valid port number"))
				}
				if listener.Ports[j].ContainerPort < 1 || listener.Ports[j].ContainerPort > MaxPort {
					errs = append(errs, errors.New("listener container port must be a valid port number"))
				}
			}
		}
	}

	return utilerrors.NewAggregate(errs)
}

// ObjectName returns the name of the proxy infrastructure object.
func (p *ProxyInfra) ObjectName() string {
	if len(p.Name) == 0 {
		return fmt.Sprintf("envoy-%s", DefaultProxyName)
	}
	return "envoy-" + p.Name
}
