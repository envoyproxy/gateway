// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/utils/ptr"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
)

func (t *Translator) ProcessBackends(backends []*egv1a1.Backend, backendTLSPolicies []*gwapiv1.BackendTLSPolicy) []*egv1a1.Backend {
	res := make([]*egv1a1.Backend, 0, len(backends))
	for _, backend := range backends {
		// Ensure Backends are enabled
		if !t.BackendEnabled {
			status.UpdateBackendStatusAcceptedCondition(backend, false,
				"The Backend was not accepted since Backend is not enabled in Envoy Gateway Config")
		} else {
			if err := t.validateBackend(backend, backendTLSPolicies); err != nil {
				status.UpdateBackendStatusAcceptedCondition(backend, false, fmt.Sprintf("The Backend was not accepted: %s", err.Error()))
			} else {
				status.UpdateBackendStatusAcceptedCondition(backend, true, "The Backend was accepted")
			}
		}

		res = append(res, backend)
	}

	return res
}

// isKubernetesServiceBackend reports whether the Backend points at a Kubernetes Service.
func isKubernetesServiceBackend(backend *egv1a1.Backend) bool {
	return backend.Spec.Type != nil && *backend.Spec.Type == egv1a1.BackendTypeKubernetesService
}

// kubernetesServiceBackendRef returns the Service backendRef of a KubernetesService Backend.
// Callers must make sure Spec.KubernetesService is set.
func kubernetesServiceBackendRef(backend *egv1a1.Backend) gwapiv1.BackendObjectReference {
	return gwapiv1.BackendObjectReference{
		Name: backend.Spec.KubernetesService.Name,
		Port: new(backend.Spec.KubernetesService.Port),
	}
}

// validateBackendServicePortProtocol checks that the Service of a KubernetesService Backend has
// a port with the Backend's port number and the route's protocol.
func (t *Translator) validateBackendServicePortProtocol(backend *egv1a1.Backend, protocol corev1.Protocol) status.Error {
	ref := kubernetesServiceBackendRef(backend)
	return validateServicePortProtocol(t.GetService(backend.Namespace, string(ref.Name)), ref, backend.Namespace, protocol)
}

// validateBackendServiceAndPortExists checks that the Service of a KubernetesService Backend exists
// and has the referenced port.
func (t *Translator) validateBackendServiceAndPortExists(backend *egv1a1.Backend) status.Error {
	if !isKubernetesServiceBackend(backend) {
		return nil
	}
	if backend.Spec.KubernetesService == nil {
		return status.NewRouteStatusError(
			fmt.Errorf("kubernetesService must be specified when type is KubernetesService"),
			status.RouteReasonInvalidBackendRef,
		)
	}

	ref := kubernetesServiceBackendRef(backend)
	service, err := t.validateServiceExists(backend.Namespace, string(ref.Name))
	if err != nil {
		return err
	}
	for _, port := range service.Spec.Ports {
		if port.Port == *ref.Port {
			return nil
		}
	}
	return status.NewRouteStatusError(
		fmt.Errorf("port %d not found on service %s/%s", *ref.Port, backend.Namespace, ref.Name),
		status.RouteReasonPortNotFound)
}

func (t *Translator) validateBackend(backend *egv1a1.Backend, backendTLSPolicies []*gwapiv1.BackendTLSPolicy) status.Error {
	if backend.Spec.Type != nil && *backend.Spec.Type == egv1a1.BackendTypeDynamicResolver {
		if len(backend.Spec.Endpoints) > 0 {
			return status.NewRouteStatusError(
				fmt.Errorf("DynamicResolver type cannot have endpoints specified"),
				status.RouteReasonInvalidBackendRef,
			)
		}
	}

	if isKubernetesServiceBackend(backend) {
		if len(backend.Spec.Endpoints) > 0 {
			return status.NewRouteStatusError(
				fmt.Errorf("KubernetesService type cannot have endpoints specified"),
				status.RouteReasonInvalidBackendRef,
			)
		}
		if err := t.validateBackendServiceAndPortExists(backend); err != nil {
			return err
		}
	}

	// Validate CACert is specified if InsecureSkipVerify is false
	if err := validateBackendTLSSettings(backend, backendTLSPolicies); err != nil {
		return err
	}

	for _, ep := range backend.Spec.Endpoints {
		if ep.Hostname != nil {
			routeErr := validateHostname(*ep.Hostname, "hostname", t.RunningOnHost)
			if routeErr != nil {
				return routeErr
			}
		}
		if ep.FQDN != nil {
			routeErr := validateHostname(ep.FQDN.Hostname, "FQDN", t.RunningOnHost)
			if routeErr != nil {
				return routeErr
			}
		} else if ep.IP != nil {
			routeErr := validateIP(ep.IP, t.RunningOnHost)
			if routeErr != nil {
				return routeErr
			}
		}
	}
	return nil
}

// validateBackendTLSSettings validates CACert is specified if InsecureSkipVerify is false
func validateBackendTLSSettings(backend *egv1a1.Backend, backendTLSPolicies []*gwapiv1.BackendTLSPolicy) status.Error {
	if backend.Spec.TLS == nil {
		return nil
	}

	if !ptr.Deref(backend.Spec.TLS.InsecureSkipVerify, false) {
		var (
			backendTLSHasCACerts         bool
			backendTLSPoliciesHasCACerts bool
			ports                        = make(map[string]bool, len(backend.Spec.Endpoints))
		)

		// Check if the backend has WellKnownCACertificates or CACertificateRefs
		backendTLSHasCACerts = backend.Spec.TLS.WellKnownCACertificates != nil || len(backend.Spec.TLS.CACertificateRefs) > 0

		// If the backend has no CACert, check if any associated BackendTLSPolicy has CACert
		if !backendTLSHasCACerts {
			// Collect all ports from the backend endpoints
			for _, endpoint := range backend.Spec.Endpoints {
				switch {
				case endpoint.FQDN != nil:
					ports[strconv.Itoa(int(endpoint.FQDN.Port))] = false
				case endpoint.IP != nil:
					ports[strconv.Itoa(int(endpoint.IP.Port))] = false
				}
			}
			// A KubernetesService Backend has no endpoints, so its Service port is the one to check.
			if isKubernetesServiceBackend(backend) && backend.Spec.KubernetesService != nil {
				ports[strconv.Itoa(int(backend.Spec.KubernetesService.Port))] = false
			}

			for _, policy := range backendTLSPolicies {
				for _, target := range policy.Spec.TargetRefs {
					if string(target.Group) == egv1a1.GroupName &&
						string(target.Kind) == egv1a1.KindBackend &&
						string(target.Name) == backend.Name {
						// If a BackendTLSPolicy without a SectionName is found and it has CACertificates, then the backend is valid
						if target.SectionName == nil {
							if policy.Spec.Validation.WellKnownCACertificates != nil ||
								len(policy.Spec.Validation.CACertificateRefs) > 0 {
								backendTLSPoliciesHasCACerts = true
								break
							}
						} else {
							if _, ok := ports[string(*target.SectionName)]; ok {
								ports[string(*target.SectionName)] = true
							}
						}
					}
				}
			}
			// If any port has no BackendTLSPolicy with CACertificates, then the backend is invalid
			if !backendTLSPoliciesHasCACerts && len(ports) > 0 {
				portsWithCert := 0
				for _, hasCACert := range ports {
					if !hasCACert {
						break
					}
					portsWithCert++
				}
				// If all ports have BackendTLSPolicy with CACertificates, then the backend is valid
				if portsWithCert == len(ports) {
					backendTLSPoliciesHasCACerts = true
				}
			}

			if !backendTLSPoliciesHasCACerts {
				return status.NewRouteStatusError(
					fmt.Errorf("must specify either CACertificateRefs or WellKnownCACertificates when InsecureSkipVerify is unset or false"),
					status.RouteReasonInvalidBackendRef,
				)
			}
		}
	}

	if backend.Spec.TLS.BackendTLSConfig != nil && backend.Spec.TLS.ClientCertificateRef != nil {
		ns := NamespaceDerefOr(backend.Spec.TLS.ClientCertificateRef.Namespace, backend.Namespace)
		if ns != backend.Namespace {
			return status.NewRouteStatusError(
				fmt.Errorf("clientCertificateRef Secret is not located in the same namespace as Backend. Secret namespace: %s does not match Backend namespace: %s", ns, backend.Namespace),
				status.RouteReasonInvalidBackendRef,
			)
		}
	}
	return nil
}

func validateHostname(hostname, typeName string, runningOnHost bool) *status.RouteStatusError {
	hostnameToValidate := strings.TrimSuffix(hostname, ".")
	// must be a valid hostname
	if errs := validation.IsDNS1123Subdomain(hostnameToValidate); errs != nil {
		return status.NewRouteStatusError(
			fmt.Errorf("hostname %s is not a valid %s", hostname, typeName),
			status.RouteReasonInvalidAddress,
		)
	}
	// Host mode is a dev configuration, so we do not enforce domain rules.
	// Doing so would interfere with docker hostnames (e.g. "jaeger") or literal IPs.
	if !runningOnHost && len(strings.Split(hostnameToValidate, ".")) < 2 {
		return status.NewRouteStatusError(
			fmt.Errorf("hostname %s should be a domain with at least two segments separated by dots", hostname),
			status.RouteReasonInvalidAddress,
		)
	}
	if !runningOnHost && (hostnameToValidate == "localhost" || strings.HasSuffix(hostnameToValidate, ".localhost")) {
		return status.NewRouteStatusError(
			fmt.Errorf("hostname %s is a localhost name and is only supported when using the Host infrastructure", hostname),
			status.RouteReasonInvalidAddress,
		)
	}
	// IP addresses are not allowed, so parsing the hostname as an address needs to fail
	if _, err := netip.ParseAddr(hostname); err == nil {
		return status.NewRouteStatusError(
			fmt.Errorf("hostname %s is an IP address", hostname),
			status.RouteReasonInvalidAddress,
		)
	}

	return nil
}

func validateIP(epIP *egv1a1.IPEndpoint, runningOnHost bool) status.Error {
	ip, err := netip.ParseAddr(epIP.Address)
	if err != nil {
		return status.NewRouteStatusError(
			fmt.Errorf("IP address %s is invalid", epIP.Address),
			status.RouteReasonInvalidAddress,
		)
	} else if ip.IsLoopback() && !runningOnHost {
		return status.NewRouteStatusError(
			fmt.Errorf("IP address %s in the loopback range is only supported when using the Host infrastructure", epIP.Address),
			status.RouteReasonInvalidAddress,
		)
	} else if isBlockedBackendAddr(ip) && !runningOnHost {
		return status.NewRouteStatusError(
			fmt.Errorf("IP address %s in the link-local or cloud metadata range is only supported when using the Host infrastructure", epIP.Address),
			status.RouteReasonInvalidAddress,
		)
	}
	return nil
}

// backendMetadataAddrs are the cloud metadata addresses that sit outside the
// link-local ranges and are therefore listed individually. They are the same
// addresses the DynamicResolver protection denylist (targetBlockedCIDRs in
// internal/xds/translator) names individually.
var backendMetadataAddrs = []netip.Prefix{
	netip.MustParsePrefix("100.100.100.200/32"), // Alibaba Cloud IPv4 IMDS
	netip.MustParsePrefix("fd00:ec2::254/128"),  // AWS IPv6 IMDS
	netip.MustParsePrefix("fd20:ce::254/128"),   // GCP IPv6 metadata server
	netip.MustParsePrefix("fd00:baba::254/128"), // Alibaba Cloud IPv6 metadata server
}

// isBlockedBackendAddr reports whether ip is a link-local address or one of
// the individually listed cloud metadata addresses. IPv4 link-local
// (169.254.0.0/16) covers the AWS/GCP/Azure/ECS metadata endpoints.
func isBlockedBackendAddr(ip netip.Addr) bool {
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	for _, prefix := range backendMetadataAddrs {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}
