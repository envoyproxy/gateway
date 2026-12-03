// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package validation

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/apihelpers"
)

// ValidateEnvoyGateway validates the provided EnvoyGateway.
func ValidateEnvoyGateway(eg *egv1a1.EnvoyGateway) error {
	if eg == nil {
		return fmt.Errorf("envoy gateway config is unspecified")
	}

	if eg.Gateway == nil {
		return fmt.Errorf("gateway is unspecified")
	}

	if len(eg.Gateway.ControllerName) == 0 {
		return fmt.Errorf("gateway controllerName is unspecified")
	}

	if eg.Provider == nil {
		return fmt.Errorf("provider is unspecified")
	}

	switch eg.Provider.Type {
	case egv1a1.ProviderTypeKubernetes:
		if err := validateEnvoyGatewayKubernetesProvider(eg.Provider.Kubernetes); err != nil {
			return err
		}
	case egv1a1.ProviderTypeCustom:
		if err := validateEnvoyGatewayCustomProvider(eg.Provider.Custom); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported provider type")
	}

	if err := validateEnvoyGatewayLogging(eg.Logging); err != nil {
		return err
	}

	redisType, err := EffectiveRedisType(eg)
	if err != nil {
		return err
	}
	if err := validateEnvoyGatewayRateLimit(eg.RateLimit, redisType); err != nil {
		return err
	}

	if err := validateEnvoyGatewayExtensionManagers(eg); err != nil {
		return err
	}

	if err := validateEnvoyGatewayTelemetry(eg.Telemetry); err != nil {
		return err
	}

	if err := validateEnvoyGatewayXDSServer(eg.XDSServer); err != nil {
		return err
	}

	if err := validateEnvoyGatewayDebounce(eg.Debounce); err != nil {
		return err
	}

	if eg.ExtensionAPIs != nil && eg.ExtensionAPIs.DisableLua != nil && *eg.ExtensionAPIs.DisableLua == eg.ExtensionAPIs.EnableLua {
		return fmt.Errorf("disableLua and enableLua must not have the same value")
	}

	if eg.EnvoyProxy != nil {
		if err := validateEnvoyProxySpec(eg.EnvoyProxy); err != nil {
			return fmt.Errorf("invalid EnvoyProxy template: %w", err)
		}
	}

	return nil
}

func validateEnvoyGatewayKubernetesProvider(provider *egv1a1.EnvoyGatewayKubernetesProvider) error {
	if provider == nil || provider.Watch == nil {
		return nil
	}

	watch := provider.Watch
	switch watch.Type {
	case egv1a1.KubernetesWatchModeTypeNamespaces:
		if len(watch.Namespaces) == 0 {
			return fmt.Errorf("namespaces should be specified when envoy gateway watch mode is 'Namespaces'")
		}
	case egv1a1.KubernetesWatchModeTypeNamespaceSelector:
		if watch.NamespaceSelector == nil {
			return fmt.Errorf("namespaceSelector should be specified when envoy gateway watch mode is 'NamespaceSelector'")
		}
	default:
		return fmt.Errorf("envoy gateway watch mode invalid, should be 'Namespaces' or 'NamespaceSelector'")
	}
	return nil
}

func validateEnvoyGatewayKubernetesProviderCustom(provider *egv1a1.EnvoyGatewayKubernetesCustomProvider) error {
	if provider == nil || provider.Watch == nil {
		return nil
	}

	watch := provider.Watch
	switch watch.Type {
	case egv1a1.KubernetesWatchModeTypeNamespaces:
		if len(watch.Namespaces) == 0 {
			return fmt.Errorf("namespaces should be specified when envoy gateway watch mode is 'Namespaces'")
		}
	case egv1a1.KubernetesWatchModeTypeNamespaceSelector:
		if watch.NamespaceSelector == nil {
			return fmt.Errorf("namespaceSelector should be specified when envoy gateway watch mode is 'NamespaceSelector'")
		}
	default:
		return fmt.Errorf("envoy gateway watch mode invalid, should be 'Namespaces' or 'NamespaceSelector'")
	}
	return nil
}

func validateEnvoyGatewayCustomProvider(provider *egv1a1.EnvoyGatewayCustomProvider) error {
	if provider == nil {
		return fmt.Errorf("empty custom provider settings")
	}

	if err := validateEnvoyGatewayCustomResourceProvider(provider.Resource); err != nil {
		return err
	}

	if err := validateEnvoyGatewayCustomInfrastructureProvider(provider.Infrastructure); err != nil {
		return err
	}

	return nil
}

func validateEnvoyGatewayCustomResourceProvider(resource egv1a1.EnvoyGatewayResourceProvider) error {
	switch resource.Type {
	case egv1a1.ResourceProviderTypeFile:
		if resource.File == nil {
			return fmt.Errorf("field 'file' should be specified when resource type is 'File'")
		}

		if len(resource.File.Paths) == 0 {
			return fmt.Errorf("no paths were assigned for file resource provider to watch")
		}
	case egv1a1.ResourceProviderTypeKubernetes:
		return validateEnvoyGatewayKubernetesProviderCustom(resource.Kubernetes)
	default:
		return fmt.Errorf("unsupported resource provider: %s", resource.Type)
	}
	return nil
}

func validateEnvoyGatewayCustomInfrastructureProvider(infra *egv1a1.EnvoyGatewayInfrastructureProvider) error {
	if infra == nil {
		return nil
	}

	switch infra.Type {
	case egv1a1.InfrastructureProviderTypeHost:
		if infra.Host == nil {
			return fmt.Errorf("field 'host' should be specified when infrastructure type is 'Host'")
		}
	case egv1a1.InfrastructureProviderTypeRemote:
		if infra.Remote == nil {
			return fmt.Errorf("field 'remote' should be specified when infrastructure type is 'Remote'")
		}

		if infra.Remote.Service == nil {
			return fmt.Errorf("field 'service' should be specified when infrastructure type is 'Remote'")
		}
		err := validateExtensionService(infra.Remote.Service)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported infrastructure provider: %s", infra.Type)
	}
	return nil
}

func validateEnvoyGatewayLogging(logging *egv1a1.EnvoyGatewayLogging) error {
	if logging == nil || len(logging.Level) == 0 {
		return nil
	}

	for component, logLevel := range logging.Level {
		switch component {
		case egv1a1.LogComponentGatewayDefault,
			egv1a1.LogComponentProviderRunner,
			egv1a1.LogComponentGatewayAPIRunner,
			egv1a1.LogComponentXdsTranslatorRunner,
			egv1a1.LogComponentXdsServerRunner,
			egv1a1.LogComponentXdsRunner,
			egv1a1.LogComponentInfrastructureRunner,
			egv1a1.LogComponentGlobalRateLimitRunner:
			switch logLevel {
			case egv1a1.LogLevelDebug, egv1a1.LogLevelError, egv1a1.LogLevelWarn, egv1a1.LogLevelInfo:
			default:
				return fmt.Errorf("envoy gateway logging level invalid. valid options: info/debug/warn/error")
			}
		default:
			return fmt.Errorf("envoy gateway logging components invalid. valid options: system/provider/gateway-api/xds-translator/xds-server/xds/infrastructure")
		}
	}
	return nil
}

func validateEnvoyGatewayRateLimit(rateLimit *egv1a1.RateLimit, redisType *egv1a1.RateLimitRedisType) error {
	if rateLimit == nil {
		return nil
	}
	if rateLimit.Backend.Type != egv1a1.RedisBackendType {
		return fmt.Errorf("unsupported ratelimit backend %v", rateLimit.Backend.Type)
	}
	redis := rateLimit.Backend.Redis
	if redis == nil {
		return fmt.Errorf("empty ratelimit redis settings")
	}

	hasURL := ptr.Deref(redis.URL, "") != ""
	hasURLRef := redis.URLRef != nil
	if hasURL == hasURLRef {
		return fmt.Errorf("exactly one of ratelimit redis url or urlRef must be set")
	}

	if redis.Type != nil {
		switch *redis.Type {
		case egv1a1.RateLimitRedisTypeSingle, egv1a1.RateLimitRedisTypeCluster, egv1a1.RateLimitRedisTypeSentinel:
		default:
			return fmt.Errorf("unsupported ratelimit redis type %q", *redis.Type)
		}
	}

	if hasURLRef {
		ref := redis.URLRef.SecretKeyRef
		if ref == nil || ref.Name == "" || ref.Key == "" {
			return fmt.Errorf("ratelimit redis urlRef.secretKeyRef must set both name and key")
		}
		// The Secret is required: the rate limit pod must wait for an
		// externally provisioned Secret rather than start with an unset
		// REDIS_URL. An optional reference would let the container boot
		// nonfunctional, so reject optional=true.
		if ref.Optional != nil && *ref.Optional {
			return fmt.Errorf("ratelimit redis urlRef.secretKeyRef.optional must not be true; the Secret is required")
		}
		return nil
	}

	return ValidateRedisURLForType(*redis.URL, redisType)
}

// EffectiveRedisType returns the Redis type the rate limit service will run with, which
// picks how strictly the Redis URL is checked. That's the type field, unless the
// container env sets REDIS_TYPE, which wins in the deployment. It returns nil (the loose
// URL check) when no type is set or the env value comes from a reference. An env value
// ratelimit doesn't know is an error, since ratelimit would fail to start with it.
func EffectiveRedisType(eg *egv1a1.EnvoyGateway) (*egv1a1.RateLimitRedisType, error) {
	if eg == nil || eg.RateLimit == nil || eg.RateLimit.Backend.Redis == nil || eg.RateLimit.Backend.Redis.Type == nil {
		return nil, nil
	}
	var override *corev1.EnvVar
	env := rateLimitContainerEnv(eg)
	for i := range env {
		if env[i].Name == "REDIS_TYPE" {
			override = &env[i]
		}
	}
	if override == nil {
		return eg.RateLimit.Backend.Redis.Type, nil
	}
	if override.ValueFrom != nil {
		return nil, nil
	}
	for _, t := range []egv1a1.RateLimitRedisType{
		egv1a1.RateLimitRedisTypeSingle, egv1a1.RateLimitRedisTypeCluster, egv1a1.RateLimitRedisTypeSentinel,
	} {
		if strings.EqualFold(override.Value, string(t)) {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("unsupported REDIS_TYPE %q in the rate limit container env, must be single, cluster or sentinel", override.Value)
}

// rateLimitContainerEnv returns the env set on the rate limit container, without
// filling in provider defaults on the config.
func rateLimitContainerEnv(eg *egv1a1.EnvoyGateway) []corev1.EnvVar {
	if eg.Provider == nil || eg.Provider.Kubernetes == nil {
		return nil
	}
	d := eg.Provider.Kubernetes.RateLimitDeployment
	if d == nil || d.Container == nil {
		return nil
	}
	return d.Container.Env
}

// ValidateRedisURLForType validates a ratelimit Redis URL against the format the
// given Redis type expects. With no type it falls back to the loose ValidateRedisURL
// check, since a Sentinel master name can't be told apart from a host without a port.
func ValidateRedisURLForType(redisURL string, redisType *egv1a1.RateLimitRedisType) error {
	if redisType == nil {
		return ValidateRedisURL(redisURL)
	}
	if redisURL == "" {
		return fmt.Errorf("ratelimit redis url is empty")
	}
	// ratelimit passes each entry to the Redis client as-is, so a stray space or a
	// trailing newline (common in a Secret made from a file) would break the connection.
	if strings.IndexFunc(redisURL, unicode.IsSpace) >= 0 {
		return fmt.Errorf("ratelimit redis url must not contain whitespace")
	}
	entries := strings.Split(redisURL, ",")

	switch *redisType {
	case egv1a1.RateLimitRedisTypeSingle:
		// ratelimit dials the whole URL as one address in single mode.
		if len(entries) != 1 {
			return fmt.Errorf("ratelimit redis url for type Single must be a single host:port, got %d entries", len(entries))
		}
		return validateRedisEntry(entries, 0)
	case egv1a1.RateLimitRedisTypeCluster:
		for i := range entries {
			if err := validateRedisEntry(entries, i); err != nil {
				return err
			}
		}
		return nil
	case egv1a1.RateLimitRedisTypeSentinel:
		if len(entries) < 2 {
			return fmt.Errorf("ratelimit redis url for type Sentinel must be the master name followed by at least one sentinel host:port")
		}
		// The entry isn't quoted: it may be a redis:// URI holding a password.
		if entries[0] == "" || strings.Contains(entries[0], ":") {
			return fmt.Errorf("ratelimit redis url for type Sentinel must start with the master name, but entry 1 looks like an address or is empty")
		}
		for i := 1; i < len(entries); i++ {
			if err := validateRedisEntry(entries, i); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported ratelimit redis type %q", *redisType)
	}
}

// redactURLError drops the URL that url.Parse puts in its error, which may hold a password.
func redactURLError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}

// validateRedisEntry checks the address at index i of a Redis URL list. Errors name
// the entry by position, never by its text, since it may hold a password.
func validateRedisEntry(entries []string, i int) error {
	if err := validateRedisHostPort(entries[i]); err != nil {
		return fmt.Errorf("invalid ratelimit redis url entry %d: %w", i+1, err)
	}
	return nil
}

// validateRedisHostPort checks one address. Like the Redis client ratelimit uses, it
// also takes a redis://[user:pass@]host:port[/db] URI and checks only its host:port.
// Its errors never include the address itself.
func validateRedisHostPort(addr string) error {
	if strings.HasPrefix(addr, "redis://") {
		u, err := url.Parse(addr)
		if err != nil {
			return fmt.Errorf("invalid redis:// URI: %w", redactURLError(err))
		}
		addr = u.Host
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		// net.AddrError's message repeats the address, so keep only the reason.
		reason := "malformed address"
		var addrErr *net.AddrError
		if errors.As(err, &addrErr) {
			reason = addrErr.Err
		}
		return fmt.Errorf("expected host:port: %s", reason)
	}
	if host == "" {
		return fmt.Errorf("host is empty")
	}
	if p, err := strconv.Atoi(port); err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	return nil
}

// ValidateRedisURL validates a ratelimit Redis URL string, which may be a single
// host or a comma-delimited list of hosts for Sentinel and Cluster deployments.
func ValidateRedisURL(redisURL string) error {
	if redisURL == "" {
		return fmt.Errorf("ratelimit redis url is empty")
	}
	for _, host := range strings.Split(redisURL, ",") {
		// url.Parse rejects an IP:port such as 10.0.0.1:6379, since a URL scheme
		// can't start with a digit, so check for an IP and a valid port first.
		if ap, err := netip.ParseAddrPort(host); err == nil && ap.Port() != 0 {
			continue
		}
		if _, err := url.Parse(host); err != nil {
			return fmt.Errorf("unknown ratelimit redis url format: %w", err)
		}
	}
	return nil
}

func validateEnvoyGatewayExtensionManagers(eg *egv1a1.EnvoyGateway) error {
	if eg.ExtensionManager != nil && len(eg.ExtensionManagers) > 0 {
		return fmt.Errorf("extensionManager and extensionManagers are mutually exclusive")
	}

	// Mirror +kubebuilder:validation:MinItems=1 for EnvoyGatewaySpec.ExtensionManagers:
	// reject an explicitly-set-but-empty list. A nil slice means the field was omitted.
	if eg.ExtensionManagers != nil && len(eg.ExtensionManagers) == 0 {
		return fmt.Errorf("extensionManagers must contain at least one entry when specified")
	}

	if len(eg.ExtensionManagers) > 0 {
		names := make(map[string]struct{})
		// The Secret hook calls only the extension that registered a secret kind, and certificate
		// refs carry no version, so a group and kind may be registered by one extension only.
		secretKindOwners := make(map[string]string)
		for i := range eg.ExtensionManagers {
			em := &eg.ExtensionManagers[i]
			if em.Name == "" {
				return fmt.Errorf("extension manager at index %d: name is required", i)
			}
			if _, exists := names[em.Name]; exists {
				return fmt.Errorf("extension manager at index %d: duplicate name %q", i, em.Name)
			}
			names[em.Name] = struct{}{}
			if err := validateEnvoyGatewayExtensionManager(em); err != nil {
				return fmt.Errorf("extension manager %q: %w", em.Name, err)
			}
			for _, rsrc := range em.SecretResources {
				groupKind := rsrc.Group + "/" + rsrc.Kind
				if owner, exists := secretKindOwners[groupKind]; exists && owner != em.Name {
					return fmt.Errorf("extension manager %q: secret kind %s is already registered by %q", em.Name, groupKind, owner)
				}
				secretKindOwners[groupKind] = em.Name
			}
		}
		return nil
	}

	return validateEnvoyGatewayExtensionManager(eg.ExtensionManager)
}

func validateEnvoyGatewayExtensionManager(extensionManager *egv1a1.ExtensionManager) error {
	if extensionManager == nil {
		return nil
	}

	if extensionManager.Hooks == nil || extensionManager.Hooks.XDSTranslator == nil {
		return fmt.Errorf("registered extension has no hooks specified")
	}

	if len(extensionManager.Hooks.XDSTranslator.Pre) == 0 && len(extensionManager.Hooks.XDSTranslator.Post) == 0 {
		return fmt.Errorf("registered extension has no hooks specified")
	}

	if err := validateExtensionBackendResources(extensionManager.BackendResources); err != nil {
		return err
	}

	if len(extensionManager.SecretResources) > 0 &&
		!slices.Contains(extensionManager.Hooks.XDSTranslator.Post, egv1a1.XDSSecret) {
		return fmt.Errorf("secretResources requires the %s hook to be registered", egv1a1.XDSSecret)
	}

	err := validateExtensionService(extensionManager.Service)
	if err != nil {
		return err
	}

	return nil
}

// builtinBackendGroupKinds are the backendRef group/kinds Envoy Gateway resolves itself.
//
// They can't be registered as extension backend resources. Extension backends are matched by
// group and kind, and an unset backendRef group means the core group, so registering one of these
// would not add a backend type: it would take over every backendRef of that kind in the cluster.
// Each of those backendRefs would then skip Envoy Gateway's backendRef validation and endpoint
// resolution (EndpointSlices, service routing, IP family, backend merging, ...) and be handed to
// the extension instead, and the provider would forward every object of that kind to the
// extension on each reconcile. Extensions that need to adjust these backends should use the xDS
// translator hooks (e.g. the Cluster hook) on the clusters Envoy Gateway generates.
//
// See https://github.com/envoyproxy/gateway/issues/10255.
var builtinBackendGroupKinds = map[egv1a1.GroupVersionKind]struct{}{
	{Group: "", Kind: "Service"}:                            {},
	{Group: "multicluster.x-k8s.io", Kind: "ServiceImport"}: {},
	{Group: egv1a1.GroupName, Kind: egv1a1.KindBackend}:     {},
}

// validateExtensionBackendResources rejects extension backend resources that are built-in backend
// kinds. Those don't need an extension, and registering them would only bypass the backendRef
// validation Envoy Gateway applies to them.
func validateExtensionBackendResources(backendResources []egv1a1.GroupVersionKind) error {
	for _, gvk := range backendResources {
		if _, ok := builtinBackendGroupKinds[egv1a1.GroupVersionKind{Group: gvk.Group, Kind: gvk.Kind}]; ok {
			return fmt.Errorf("extension backendResources must not include the built-in backend kind %s",
				schema.GroupKind{Group: gvk.Group, Kind: gvk.Kind})
		}
	}
	return nil
}

func validateEnvoyGatewayXDSServer(xdsServer *egv1a1.XDSServer) error {
	if xdsServer == nil {
		return nil
	}

	if xdsServer.MaxConnectionAge != nil {
		d, err := time.ParseDuration(string(*xdsServer.MaxConnectionAge))
		if err != nil {
			return fmt.Errorf("invalid xdsServer.maxConnectionAge: %w", err)
		}
		if d <= 0 {
			return fmt.Errorf("xdsServer.maxConnectionAge must be greater than zero")
		}
	}

	if xdsServer.MaxConnectionAgeGrace != nil {
		d, err := time.ParseDuration(string(*xdsServer.MaxConnectionAgeGrace))
		if err != nil {
			return fmt.Errorf("invalid xdsServer.maxConnectionAgeGrace: %w", err)
		}
		if d <= 0 {
			return fmt.Errorf("xdsServer.maxConnectionAgeGrace must be greater than zero")
		}
	}

	if xdsServer.MaxReceiveMessageSize != nil {
		v, ok := xdsServer.MaxReceiveMessageSize.AsInt64()
		if !ok || v <= 0 {
			return fmt.Errorf("xdsServer.maxReceiveMessageSize must be greater than zero")
		}
	}

	return nil
}

func validateEnvoyGatewayDebounce(debounce *egv1a1.Debounce) error {
	if debounce == nil {
		return nil
	}

	after, maxHold, err := apihelpers.ResolveDebounceDurations(debounce)
	if err != nil {
		return err
	}

	if maxHold < after {
		return fmt.Errorf("debounce.max (%s) must be greater than or equal to debounce.after (%s)", maxHold, after)
	}

	return nil
}

func validateEnvoyGatewayOpenTelemetrySink(sink *egv1a1.EnvoyGatewayOpenTelemetrySink) error {
	if sink.Protocol != egv1a1.GRPCProtocol && sink.Protocol != egv1a1.HTTPProtocol {
		return fmt.Errorf("unsupported protocol %s for OpenTelemetry sink, only 'grpc' and 'http' are supported", sink.Protocol)
	}
	if sink.ExportInterval != nil {
		d, err := time.ParseDuration(string(*sink.ExportInterval))
		if err != nil {
			return fmt.Errorf("invalid exportInterval: %w", err)
		}
		if d <= 0 {
			return fmt.Errorf("exportInterval must be greater than zero")
		}
	}
	if sink.ExportTimeout != nil {
		d, err := time.ParseDuration(string(*sink.ExportTimeout))
		if err != nil {
			return fmt.Errorf("invalid exportTimeout: %w", err)
		}
		if d <= 0 {
			return fmt.Errorf("exportTimeout must be greater than zero")
		}
	}
	return nil
}

func validateEnvoyGatewayTelemetry(telemetry *egv1a1.EnvoyGatewayTelemetry) error {
	if telemetry == nil {
		return nil
	}

	if telemetry.Metrics != nil {
		for _, sink := range telemetry.Metrics.Sinks {
			if sink.Type == egv1a1.MetricSinkTypeOpenTelemetry {
				if sink.OpenTelemetry == nil {
					return fmt.Errorf("OpenTelemetry is required when sink Type is OpenTelemetry")
				}
				if err := validateEnvoyGatewayOpenTelemetrySink(sink.OpenTelemetry); err != nil {
					return err
				}
			}
		}
	}

	if telemetry.Traces != nil {
		if telemetry.Traces.Sink.OpenTelemetry == nil {
			return fmt.Errorf("OpenTelemetry is required when trace sink Type is OpenTelemetry")
		}
		if err := validateEnvoyGatewayOpenTelemetrySink(telemetry.Traces.Sink.OpenTelemetry); err != nil {
			return err
		}
	}
	return nil
}

func validateExtensionService(extensionService *egv1a1.ExtensionService) error {
	if extensionService == nil {
		return fmt.Errorf("extension service config is empty")
	}

	switch {
	case extensionService.Host == "" && extensionService.FQDN == nil && extensionService.Unix == nil && extensionService.IP == nil:
		return fmt.Errorf("extension service must contain a configured target")

	case extensionService.FQDN != nil && (extensionService.IP != nil || extensionService.Unix != nil || extensionService.Host != ""),
		extensionService.IP != nil && (extensionService.FQDN != nil || extensionService.Unix != nil || extensionService.Host != ""),
		extensionService.Unix != nil && (extensionService.IP != nil || extensionService.FQDN != nil || extensionService.Host != ""):
		return fmt.Errorf("only one backend target can be configured for the extension manager")
	}

	if extensionService.TLS != nil {
		certRef := &extensionService.TLS.CertificateRef
		if (certRef.Group != nil && *certRef.Group != corev1.GroupName) ||
			(certRef.Kind != nil && *certRef.Kind != "Secret") {
			return fmt.Errorf("unsupported extension server TLS certificateRef group/kind")
		}

		if extensionService.TLS.ClientCertificateRef != nil {
			clientCertRef := extensionService.TLS.ClientCertificateRef
			if (clientCertRef.Group != nil && *clientCertRef.Group != corev1.GroupName) ||
				(clientCertRef.Kind != nil && *clientCertRef.Kind != "Secret") {
				return fmt.Errorf("unsupported extension server mTLS clientCertificateRef group/kind")
			}
		}
	}
	return nil
}
