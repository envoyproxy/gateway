// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"reflect"
	"strings"
	"time"

	perr "github.com/pkg/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/utils/fractionalpercent"
)

// translateExtServiceBackendSettings converts the BackendSettings of a non-route backend, such as
// the ext-service clusters of SecurityPolicy and EnvoyExtensionPolicy or the EnvoyProxy telemetry
// sinks, into traffic features.
func translateExtServiceBackendSettings(policy *egv1a1.BackendSettings) (*ir.TrafficFeatures, error) {
	if policy == nil {
		return nil, nil
	}
	ret := &ir.TrafficFeatures{}

	if timeout, err := buildBackendSettingsTimeout(policy); err != nil {
		return nil, err
	} else {
		ret.Timeout = timeout
	}

	if bc, err := buildBackendConnection(policy); err != nil {
		return nil, err
	} else {
		ret.BackendConnection = bc
	}

	if ka, err := buildTCPKeepAlive(policy); err != nil {
		return nil, err
	} else {
		ret.TCPKeepalive = ka
	}

	if cb, err := buildCircuitBreaker(policy); err != nil {
		return nil, err
	} else {
		ret.CircuitBreaker = cb
	}

	if lb, err := buildLoadBalancer(policy); err != nil {
		return nil, err
	} else {
		ret.LoadBalancer = lb
	}

	ret.ProxyProtocol = buildProxyProtocol(policy)

	hc, err := buildHealthCheck(policy)
	if err != nil {
		return nil, fmt.Errorf("invalid health check: %w", err)
	}
	ret.HealthCheck = hc

	// The name for non-policy DNS settings is not used in xDS generation for now, so leave it empty.
	ret.DNS = translateDNS(policy, "")

	if h2, err := buildIRHTTP2Settings(policy.HTTP2); err != nil {
		return nil, err
	} else {
		ret.HTTP2 = h2
	}

	ret.HTTP1 = translateBackendHTTP1Settings(policy.HTTP1)

	if ret.Retry, err = buildRetry(policy.Retry); err != nil {
		return nil, err
	}

	// If nothing was set in any of the above calls, return nil instead of an empty
	// container
	var empty ir.TrafficFeatures
	if reflect.DeepEqual(empty, *ret) {
		ret = nil
	}

	return ret, nil
}

func buildBackendSettingsTimeout(policy *egv1a1.BackendSettings) (*ir.Timeout, error) {
	if policy.Timeout == nil {
		return nil, nil
	}

	var (
		errs error
		to   = &ir.Timeout{}
		pto  = policy.Timeout
	)

	if pto.TCP != nil && pto.TCP.ConnectTimeout != nil {
		d, err := time.ParseDuration(string(*pto.TCP.ConnectTimeout))
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("invalid ConnectTimeout value %s", *pto.TCP.ConnectTimeout))
		} else {
			to.TCP = &ir.TCPTimeout{
				ConnectTimeout: ir.MetaV1DurationPtr(d),
			}
		}
	}

	if pto.HTTP != nil {
		var cit *metav1.Duration
		var mcd *metav1.Duration
		var rt *metav1.Duration

		if pto.HTTP.ConnectionIdleTimeout != nil {
			d, err := time.ParseDuration(string(*pto.HTTP.ConnectionIdleTimeout))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid ConnectionIdleTimeout value %s", *pto.HTTP.ConnectionIdleTimeout))
			} else {
				cit = ir.MetaV1DurationPtr(d)
			}
		}

		if pto.HTTP.MaxConnectionDuration != nil {
			d, err := time.ParseDuration(string(*pto.HTTP.MaxConnectionDuration))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid MaxConnectionDuration value %s", *pto.HTTP.MaxConnectionDuration))
			} else {
				mcd = ir.MetaV1DurationPtr(d)
			}
		}

		if pto.HTTP.RequestTimeout != nil {
			d, err := time.ParseDuration(string(*pto.HTTP.RequestTimeout))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid RequestTimeout value %s", *pto.HTTP.RequestTimeout))
			} else {
				rt = ir.MetaV1DurationPtr(d)
			}
		}

		var msd *metav1.Duration
		if pto.HTTP.MaxStreamDuration != nil {
			d, err := time.ParseDuration(string(*pto.HTTP.MaxStreamDuration))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid MaxStreamDuration value %s", *pto.HTTP.MaxStreamDuration))
			} else {
				msd = ir.MetaV1DurationPtr(d)
			}
		}

		var sit *metav1.Duration
		if pto.HTTP.StreamIdleTimeout != nil {
			d, err := time.ParseDuration(string(*pto.HTTP.StreamIdleTimeout))
			if err != nil {
				errs = errors.Join(errs, fmt.Errorf("invalid StreamIdleTimeout value %s", *pto.HTTP.StreamIdleTimeout))
			} else {
				sit = new(metav1.Duration{Duration: d})
			}
		}

		to.HTTP = &ir.HTTPTimeout{
			ClusterHTTPTimeout: ir.ClusterHTTPTimeout{
				ConnectionIdleTimeout: cit,
				MaxConnectionDuration: mcd,
				MaxStreamDuration:     msd,
			},
			RequestTimeout:    rt,
			StreamIdleTimeout: sit,
		}
	}
	return to, errs
}

func buildBackendConnection(policy *egv1a1.BackendSettings) (*ir.BackendConnection, error) {
	if policy.Connection == nil {
		return nil, nil
	}
	var (
		bcIR = &ir.BackendConnection{}
		bc   = &egv1a1.BackendConnection{}
	)

	if policy.Connection != nil {
		bc = policy.Connection

		if bc.BufferLimit != nil {
			bf, ok := bc.BufferLimit.AsInt64()
			if !ok {
				return nil, fmt.Errorf("invalid BufferLimit value %s", bc.BufferLimit.String())
			}
			if bf < 0 || bf > math.MaxUint32 {
				return nil, fmt.Errorf("BufferLimit value %s is out of range", bc.BufferLimit.String())
			}

			bcIR.BufferLimitBytes = new(uint32(bf))
		}
		if bc.Preconnect != nil {
			preconnect := &ir.Preconnect{}
			pc := bc.Preconnect
			if pc.PerEndpointPercent != nil {
				preconnect.PerEndpointPercent = pc.PerEndpointPercent
			}
			if pc.PredictivePercent != nil {
				preconnect.PredictivePercent = pc.PredictivePercent
			}
			bcIR.Preconnect = preconnect
		}
	}

	return bcIR, nil
}

func buildTCPKeepAlive(policy *egv1a1.BackendSettings) (*ir.TCPKeepalive, error) {
	if policy.TCPKeepalive == nil {
		return nil, nil
	}

	pka := policy.TCPKeepalive
	ka := &ir.TCPKeepalive{}

	if pka.Probes != nil {
		ka.Probes = pka.Probes
	}

	if pka.IdleTime != nil {
		d, err := time.ParseDuration(string(*pka.IdleTime))
		if err != nil {
			return nil, fmt.Errorf("invalid IdleTime value %s", *pka.IdleTime)
		}
		ka.IdleTime = new(uint32(d.Seconds()))
	}

	if pka.Interval != nil {
		d, err := time.ParseDuration(string(*pka.Interval))
		if err != nil {
			return nil, fmt.Errorf("invalid Interval value %s", *pka.Interval)
		}
		ka.Interval = new(uint32(d.Seconds()))
	}
	return ka, nil
}

func buildCircuitBreaker(policy *egv1a1.BackendSettings) (*ir.CircuitBreaker, error) {
	if policy.CircuitBreaker == nil {
		return nil, nil
	}

	var cb *ir.CircuitBreaker
	pcb := policy.CircuitBreaker

	if pcb == nil {
		return nil, nil
	}

	cb = &ir.CircuitBreaker{}

	if pcb.MaxConnections != nil {
		if ui32, ok := int64ToUint32(*pcb.MaxConnections); ok {
			cb.MaxConnections = &ui32
		} else {
			return nil, fmt.Errorf("invalid MaxConnections value %d", *pcb.MaxConnections)
		}
	}

	if pcb.MaxParallelRequests != nil {
		if ui32, ok := int64ToUint32(*pcb.MaxParallelRequests); ok {
			cb.MaxParallelRequests = &ui32
		} else {
			return nil, fmt.Errorf("invalid MaxParallelRequests value %d", *pcb.MaxParallelRequests)
		}
	}

	if pcb.MaxPendingRequests != nil {
		if ui32, ok := int64ToUint32(*pcb.MaxPendingRequests); ok {
			cb.MaxPendingRequests = &ui32
		} else {
			return nil, fmt.Errorf("invalid MaxPendingRequests value %d", *pcb.MaxPendingRequests)
		}
	}

	if pcb.MaxParallelRetries != nil {
		if ui32, ok := int64ToUint32(*pcb.MaxParallelRetries); ok {
			cb.MaxParallelRetries = &ui32
		} else {
			return nil, fmt.Errorf("invalid MaxParallelRetries value %d", *pcb.MaxParallelRetries)
		}
	}

	if pcb.MaxRequestsPerConnection != nil {
		if ui32, ok := int64ToUint32(*pcb.MaxRequestsPerConnection); ok {
			cb.MaxRequestsPerConnection = &ui32
		} else {
			return nil, fmt.Errorf("invalid MaxRequestsPerConnection value %d", *pcb.MaxRequestsPerConnection)
		}
	}

	if pcb.PerEndpoint != nil {
		perEndpoint := &ir.PerEndpointCircuitBreakers{}
		if pcb.PerEndpoint.MaxConnections != nil {
			if ui32, ok := int64ToUint32(*pcb.PerEndpoint.MaxConnections); ok {
				perEndpoint.MaxConnections = &ui32
			}
		}
		cb.PerEndpoint = perEndpoint
	}

	cb.RetryBudget = buildRetryBudget(policy.CircuitBreaker.RetryBudget)

	return cb, nil
}

func buildLoadBalancer(policy *egv1a1.BackendSettings) (*ir.LoadBalancer, error) {
	if policy.LoadBalancer == nil {
		return nil, nil
	}
	var lb *ir.LoadBalancer
	switch policy.LoadBalancer.Type {
	case egv1a1.ConsistentHashLoadBalancerType:
		consistentHash, err := buildConsistentHashLoadBalancer(*policy.LoadBalancer)
		if err != nil {
			return nil, perr.WithMessage(err, "ConsistentHash")
		}

		lb = &ir.LoadBalancer{
			ConsistentHash: consistentHash,
		}
	case egv1a1.LeastRequestLoadBalancerType:
		lb = &ir.LoadBalancer{
			LeastRequest: &ir.LeastRequest{},
		}
		if policy.LoadBalancer.SlowStart != nil && policy.LoadBalancer.SlowStart.Window != nil {
			d, err := time.ParseDuration(string(*policy.LoadBalancer.SlowStart.Window))
			if err != nil {
				return nil, err
			}
			lb.LeastRequest.SlowStart = &ir.SlowStart{
				Window: ir.MetaV1DurationPtr(d),
			}
		}
	case egv1a1.RandomLoadBalancerType:
		lb = &ir.LoadBalancer{
			Random: &ir.Random{},
		}
	case egv1a1.RoundRobinLoadBalancerType:
		lb = &ir.LoadBalancer{
			RoundRobin: &ir.RoundRobin{},
		}
		if policy.LoadBalancer.SlowStart != nil && policy.LoadBalancer.SlowStart.Window != nil {
			d, err := time.ParseDuration(string(*policy.LoadBalancer.SlowStart.Window))
			if err != nil {
				return nil, err
			}
			lb.RoundRobin.SlowStart = &ir.SlowStart{
				Window: ir.MetaV1DurationPtr(d),
			}
		}
	case egv1a1.BackendUtilizationLoadBalancerType:
		lb = &ir.LoadBalancer{
			BackendUtilization: &ir.BackendUtilization{},
		}
		backendUtilization := policy.LoadBalancer.BackendUtilization
		if backendUtilization != nil {
			if backendUtilization.BlackoutPeriod != nil {
				d, err := time.ParseDuration(string(*backendUtilization.BlackoutPeriod))
				if err != nil {
					return nil, fmt.Errorf("invalid BlackoutPeriod value %s: %w", *backendUtilization.BlackoutPeriod, err)
				}
				lb.BackendUtilization.BlackoutPeriod = ir.MetaV1DurationPtr(d)
			}
			if backendUtilization.WeightExpirationPeriod != nil {
				d, err := time.ParseDuration(string(*backendUtilization.WeightExpirationPeriod))
				if err != nil {
					return nil, fmt.Errorf("invalid WeightExpirationPeriod value %s: %w", *backendUtilization.WeightExpirationPeriod, err)
				}
				lb.BackendUtilization.WeightExpirationPeriod = ir.MetaV1DurationPtr(d)
			}
			if backendUtilization.WeightUpdatePeriod != nil {
				d, err := time.ParseDuration(string(*backendUtilization.WeightUpdatePeriod))
				if err != nil {
					return nil, fmt.Errorf("invalid WeightUpdatePeriod value %s: %w", *backendUtilization.WeightUpdatePeriod, err)
				}
				lb.BackendUtilization.WeightUpdatePeriod = ir.MetaV1DurationPtr(d)
			}
			if backendUtilization.ErrorUtilizationPenaltyPercent != nil {
				lb.BackendUtilization.ErrorUtilizationPenaltyPercent = new(*backendUtilization.ErrorUtilizationPenaltyPercent)
			}
			if len(backendUtilization.MetricNamesForComputingUtilization) > 0 {
				lb.BackendUtilization.MetricNamesForComputingUtilization = append([]string(nil), backendUtilization.MetricNamesForComputingUtilization...)
			}
			lb.BackendUtilization.KeepResponseHeaders = new(ptr.Deref(backendUtilization.KeepResponseHeaders, false))
			if backendUtilization.OutOfBand != nil {
				oob := &ir.OutOfBandReporting{
					Port:      backendUtilization.OutOfBand.Port,
					Authority: backendUtilization.OutOfBand.Authority,
				}
				if backendUtilization.OutOfBand.ReportingPeriod != nil {
					d, err := time.ParseDuration(string(*backendUtilization.OutOfBand.ReportingPeriod))
					if err != nil {
						return nil, fmt.Errorf("invalid OutOfBand ReportingPeriod value %s: %w", *backendUtilization.OutOfBand.ReportingPeriod, err)
					}
					oob.ReportingPeriod = ir.MetaV1DurationPtr(d)
				}
				lb.BackendUtilization.OutOfBand = oob
			}
		}
		if policy.LoadBalancer.SlowStart != nil && policy.LoadBalancer.SlowStart.Window != nil {
			d, err := time.ParseDuration(string(*policy.LoadBalancer.SlowStart.Window))
			if err != nil {
				return nil, err
			}
			lb.BackendUtilization.SlowStart = &ir.SlowStart{
				Window: ir.MetaV1DurationPtr(d),
			}
		}
	}

	// Add ZoneAware loadbalancer settings
	if policy.LoadBalancer.ZoneAware != nil && policy.LoadBalancer.ZoneAware.PreferLocal != nil {
		preferLocal := policy.LoadBalancer.ZoneAware.PreferLocal
		lb.PreferLocal = &ir.PreferLocalZone{
			MinEndpointsThreshold: preferLocal.MinEndpointsThreshold,
			PercentageEnabled:     preferLocal.PercentageEnabled,
			FailTrafficOnPanic:    preferLocal.FailTrafficOnPanic,
		}
		if preferLocal.Force != nil {
			lb.PreferLocal.Force = &ir.ForceLocalZone{
				MinEndpointsInZoneThreshold: preferLocal.Force.MinEndpointsInZoneThreshold,
			}
		}
	}

	// Add WeightedZones loadbalancer settings
	if policy.LoadBalancer.ZoneAware != nil && len(policy.LoadBalancer.ZoneAware.WeightedZones) > 0 {
		lb.WeightedZones = make([]ir.WeightedZoneConfig, len(policy.LoadBalancer.ZoneAware.WeightedZones))
		for i, wz := range policy.LoadBalancer.ZoneAware.WeightedZones {
			lb.WeightedZones[i] = ir.WeightedZoneConfig{
				Zone:   wz.Zone,
				Weight: wz.Weight,
			}
		}
	}

	// Add EndpointOverride if specified
	if policy.LoadBalancer.EndpointOverride != nil {
		lb.EndpointOverride = buildEndpointOverride(*policy.LoadBalancer.EndpointOverride)
	}

	return lb, nil
}

func buildConsistentHashLoadBalancer(policy egv1a1.LoadBalancer) (*ir.ConsistentHash, error) {
	consistentHash := &ir.ConsistentHash{}

	if policy.ConsistentHash.TableSize != nil {
		tableSize := policy.ConsistentHash.TableSize

		if *tableSize > MaxConsistentHashTableSize || !big.NewInt(int64(*tableSize)).ProbablyPrime(0) {
			return nil, fmt.Errorf("invalid TableSize value %d", *tableSize)
		}

		consistentHash.TableSize = tableSize
	}

	switch policy.ConsistentHash.Type {
	case egv1a1.SourceIPConsistentHashType:
		consistentHash.SourceIP = new(true)
	case egv1a1.HeaderConsistentHashType:
		consistentHash.Headers = []*egv1a1.Header{
			{
				Name: policy.ConsistentHash.Header.Name,
			},
		}
	case egv1a1.HeadersConsistentHashType:
		headers := make([]*egv1a1.Header, 0, len(policy.ConsistentHash.Headers))
		for _, h := range policy.ConsistentHash.Headers {
			headers = append(headers, &egv1a1.Header{
				Name: h.Name,
			})
		}
		consistentHash.Headers = headers
	case egv1a1.CookieConsistentHashType:
		consistentHash.Cookie = policy.ConsistentHash.Cookie
	case egv1a1.QueryParamsConsistentHashType:
		queryParams := make([]*egv1a1.QueryParam, 0, len(policy.ConsistentHash.QueryParams))
		for _, q := range policy.ConsistentHash.QueryParams {
			queryParams = append(queryParams, &egv1a1.QueryParam{
				Name: q.Name,
			})
		}
		consistentHash.QueryParams = queryParams
	}

	return consistentHash, nil
}

func buildEndpointOverride(policy egv1a1.EndpointOverride) *ir.EndpointOverride {
	endpointOverride := &ir.EndpointOverride{}

	// Convert extract from sources
	for _, source := range policy.ExtractFrom {
		irSource := ir.EndpointOverrideExtractFrom{}

		if source.Header != nil {
			irSource.Header = source.Header
		}

		endpointOverride.ExtractFrom = append(endpointOverride.ExtractFrom, irSource)
	}

	return endpointOverride
}

func buildProxyProtocol(policy *egv1a1.BackendSettings) *ir.ProxyProtocol {
	if policy.ProxyProtocol == nil {
		return nil
	}
	var pp *ir.ProxyProtocol
	switch policy.ProxyProtocol.Version {
	case egv1a1.ProxyProtocolVersionV1:
		pp = &ir.ProxyProtocol{
			Version: ir.ProxyProtocolVersionV1,
		}
	case egv1a1.ProxyProtocolVersionV2:
		pp = &ir.ProxyProtocol{
			Version: ir.ProxyProtocolVersionV2,
		}
	}

	return pp
}

// buildHealthCheck returns an error along with the health check when an active check payload is
// invalid. Envoy rejects the whole cluster over such a payload, so the active check is dropped and
// the rest is kept; the caller decides whether to warn or reject the resource.
func buildHealthCheck(policy *egv1a1.BackendSettings) (*ir.HealthCheck, error) {
	if policy.HealthCheck == nil {
		return nil, nil
	}

	irhc := &ir.HealthCheck{}
	irhc.Passive = buildPassiveHealthCheck(*policy.HealthCheck)
	irhc.Active = buildActiveHealthCheck(*policy.HealthCheck)
	irhc.PanicThreshold = policy.HealthCheck.PanicThreshold
	err := validateHealthCheckPayloads(policy.HealthCheck)
	if err != nil {
		irhc.Active = nil
		if irhc.Passive == nil && irhc.PanicThreshold == nil {
			return nil, err
		}
	}
	if irhc.Active != nil && policy.HealthCheck.Active != nil && policy.HealthCheck.Active.HealthCheckLog != nil {
		irhc.Active.BackendHealthCheckLog = translateHealthCheckLog(policy.HealthCheck.Active.HealthCheckLog)
	}
	return irhc, err
}

// Health check payload size limits, taken from Envoy.
const (
	// maxUDPHealthCheckPayloadSize is the largest payload Envoy's UDP health checker accepts:
	// a 65,535-byte IPv4 packet minus the 20-byte IP header and the 8-byte UDP header.
	maxUDPHealthCheckPayloadSize = 65507
	// maxHTTPHealthCheckExpectedResponseSize is Envoy's default HTTP health check response buffer
	// size, which EG doesn't change. Envoy rejects a longer expected response.
	maxHTTPHealthCheckExpectedResponseSize = 1024
)

// healthCheckIgnoredPrefix starts the BackendTrafficPolicy warning for an invalid active health
// check, which is dropped rather than failing the policy.
const healthCheckIgnoredPrefix = "the active health check is ignored: "

// validateHealthCheckPayloads reports an active health check payload that Envoy would reject for
// being too large or, for the UDP checker, empty. It can't be done in CEL: measuring a text
// payload's bytes needs size(bytes(text)), which goes over the CEL cost budget of the EnvoyProxy
// CRD, and the payload type is shared by checkers with different limits.
func validateHealthCheckPayloads(policy *egv1a1.HealthCheck) error {
	if policy == nil {
		return nil
	}
	hc := buildActiveHealthCheck(*policy)
	if hc == nil {
		return nil
	}
	type limited struct {
		name     string
		payload  *ir.HealthCheckPayload
		limit    int
		required bool
	}
	var checks []limited
	if hc.UDP != nil {
		// Envoy's UDP checker rejects an empty payload. CEL catches it too, but the file provider
		// doesn't run CEL.
		checks = append(checks,
			limited{"UDP health check send", hc.UDP.Send, maxUDPHealthCheckPayloadSize, true},
			limited{"UDP health check receive", hc.UDP.Receive, maxUDPHealthCheckPayloadSize, true})
	}
	if hc.HTTP != nil {
		checks = append(checks,
			limited{"HTTP health check expected response", hc.HTTP.ExpectedResponse, maxHTTPHealthCheckExpectedResponseSize, false})
	}
	var errs error
	for _, c := range checks {
		size := c.payload.Size()
		if c.required && size == 0 {
			errs = errors.Join(errs, fmt.Errorf("%s payload is empty", c.name))
			continue
		}
		if size > c.limit {
			errs = errors.Join(errs, fmt.Errorf("%s payload is %d bytes, more than the %d-byte limit", c.name, size, c.limit))
		}
	}
	return errs
}

func buildPassiveHealthCheck(policy egv1a1.HealthCheck) *ir.OutlierDetection {
	if policy.Passive == nil {
		return nil
	}

	hc := policy.Passive
	irOD := &ir.OutlierDetection{
		SplitExternalLocalOriginErrors: hc.SplitExternalLocalOriginErrors,
		ConsecutiveLocalOriginFailures: hc.ConsecutiveLocalOriginFailures,
		ConsecutiveGatewayErrors:       hc.ConsecutiveGatewayErrors,
		Consecutive5xxErrors:           hc.Consecutive5xxErrors,
		FailurePercentageThreshold:     hc.FailurePercentageThreshold,
		AlwaysEjectOneEndpoint:         hc.AlwaysEjectOneEndpoint,
	}

	if hc.MaxEjectionPercent != nil {
		irOD.MaxEjectionPercent = new(uint32(*hc.MaxEjectionPercent))
	}

	if hc.Interval != nil {
		d, err := time.ParseDuration(string(*hc.Interval))
		if err != nil {
			return nil
		}
		irOD.Interval = ir.MetaV1DurationPtr(d)
	}

	if hc.BaseEjectionTime != nil {
		d, err := time.ParseDuration(string(*hc.BaseEjectionTime))
		if err != nil {
			return nil
		}
		irOD.BaseEjectionTime = ir.MetaV1DurationPtr(d)
	}
	return irOD
}

func buildActiveHealthCheck(policy egv1a1.HealthCheck) *ir.ActiveHealthCheck {
	if policy.Active == nil {
		return nil
	}

	hc := policy.Active
	irHC := &ir.ActiveHealthCheck{
		InitialJitter:          hc.InitialJitter,
		UnhealthyThreshold:     hc.UnhealthyThreshold,
		HealthyThreshold:       hc.HealthyThreshold,
		DisableConnectionReuse: hc.DisableConnectionReuse,
	}

	if hc.Timeout != nil {
		if d, err := time.ParseDuration(string(*hc.Timeout)); err == nil {
			irHC.Timeout = ir.MetaV1DurationPtr(d)
		}
	}

	if hc.Interval != nil {
		if d, err := time.ParseDuration(string(*hc.Interval)); err == nil {
			irHC.Interval = ir.MetaV1DurationPtr(d)
		}
	}
	switch hc.Type {
	case egv1a1.ActiveHealthCheckerTypeHTTP:
		irHC.HTTP = buildHTTPActiveHealthChecker(hc.HTTP)
	case egv1a1.ActiveHealthCheckerTypeTCP:
		irHC.TCP = buildTCPActiveHealthChecker(hc.TCP)
	case egv1a1.ActiveHealthCheckerTypeGRPC:
		grpc := ptr.Deref(hc.GRPC, egv1a1.GRPCActiveHealthChecker{})
		irHC.GRPC = &ir.GRPCHealthChecker{
			Service:   grpc.Service,
			Authority: ptr.Deref(grpc.Hostname, ""),
		}
	case egv1a1.ActiveHealthCheckerTypeUDP:
		if hc.UDP != nil {
			irHC.UDP = &ir.UDPHealthChecker{
				Send:    translateActiveHealthCheckPayload(&hc.UDP.Send),
				Receive: translateActiveHealthCheckPayload(&hc.UDP.Receive),
			}
		}
	}
	// CEL requires the checker block for the chosen type, but the file provider skips CEL.
	// Drop the active check rather than emit one with no checker, which fails xDS validation.
	if irHC.HTTP == nil && irHC.TCP == nil && irHC.GRPC == nil && irHC.UDP == nil {
		return nil
	}

	if hc.Overrides != nil {
		irHC.Overrides = buildHealthCheckOverrides(hc.Overrides)
	}

	return irHC
}

func buildHTTPActiveHealthChecker(h *egv1a1.HTTPActiveHealthChecker) *ir.HTTPHealthChecker {
	if h == nil {
		return nil
	}

	irHTTP := &ir.HTTPHealthChecker{
		Path:     h.Path,
		Method:   h.Method,
		Protocol: h.Protocol,
	}
	if irHTTP.Method != nil {
		*irHTTP.Method = strings.ToUpper(*irHTTP.Method)
	}
	if h.Hostname != nil {
		irHTTP.Host = *h.Hostname
	}

	// deduplicate http statuses
	statusSet := sets.NewInt()
	for _, r := range h.ExpectedStatuses {
		statusSet.Insert(int(r))
	}
	// If no ExpectedStatus was set, use the default value (200)
	if statusSet.Len() == 0 {
		statusSet.Insert(http.StatusOK)
	}
	irStatuses := make([]ir.HTTPStatus, 0, statusSet.Len())

	for _, r := range statusSet.List() {
		irStatuses = append(irStatuses, ir.HTTPStatus(r))
	}
	irHTTP.ExpectedStatuses = irStatuses

	// deduplicate retriable http statuses
	retriableStatusSet := sets.NewInt()
	for _, r := range h.RetriableStatuses {
		retriableStatusSet.Insert(int(r))
	}
	if retriableStatusSet.Len() > 0 {
		irRetriableStatuses := make([]ir.HTTPStatus, 0, retriableStatusSet.Len())
		for _, r := range retriableStatusSet.List() {
			irRetriableStatuses = append(irRetriableStatuses, ir.HTTPStatus(r))
		}
		irHTTP.RetriableStatuses = irRetriableStatuses
	}

	irHTTP.ExpectedResponse = translateActiveHealthCheckPayload(h.ExpectedResponse)
	irHTTP.RequestBody = translateActiveHealthCheckPayload(h.RequestBody)
	return irHTTP
}

func buildTCPActiveHealthChecker(h *egv1a1.TCPActiveHealthChecker) *ir.TCPHealthChecker {
	if h == nil {
		return nil
	}

	irTCP := &ir.TCPHealthChecker{
		Send:    translateActiveHealthCheckPayload(h.Send),
		Receive: translateActiveHealthCheckPayload(h.Receive),
	}
	return irTCP
}

func buildHealthCheckOverrides(overrides *egv1a1.HealthCheckOverrides) *ir.HealthCheckOverrides {
	if overrides == nil {
		return nil
	}

	irOverrides := &ir.HealthCheckOverrides{
		Port: uint32(overrides.Port),
	}

	return irOverrides
}

func translateActiveHealthCheckPayload(p *egv1a1.ActiveHealthCheckPayload) *ir.HealthCheckPayload {
	if p == nil {
		return nil
	}

	irPayload := &ir.HealthCheckPayload{}
	switch p.Type {
	case egv1a1.ActiveHealthCheckPayloadTypeText:
		irPayload.Text = p.Text
	case egv1a1.ActiveHealthCheckPayloadTypeBinary:
		irPayload.Binary = make([]byte, len(p.Binary))
		copy(irPayload.Binary, p.Binary)
	}

	return irPayload
}

func translateDNS(policy *egv1a1.BackendSettings, policyName string) *ir.DNS {
	if policy.DNS == nil {
		return nil
	}
	irDNS := &ir.DNS{
		LookupFamily:  policy.DNS.LookupFamily,
		RespectDNSTTL: policy.DNS.RespectDNSTTL,
		Name:          policyName,
	}

	if policy.DNS.DNSRefreshRate != nil {
		if d, err := time.ParseDuration(string(*policy.DNS.DNSRefreshRate)); err == nil {
			irDNS.DNSRefreshRate = ir.MetaV1DurationPtr(d)
		}
	}

	return irDNS
}

// defaultRetryBackOffBaseInterval is Envoy's default retry back-off base interval.
const defaultRetryBackOffBaseInterval = 25 * time.Millisecond

func buildRetry(r *egv1a1.Retry) (*ir.Retry, error) {
	if r == nil {
		return nil, nil
	}

	rt := &ir.Retry{}

	if r.NumRetries != nil {
		rt.NumRetries = new(uint32(*r.NumRetries))
	}

	rt.NumAttemptsPerPriority = r.NumAttemptsPerPriority

	if r.RetryOn != nil {
		ro := &ir.RetryOn{}
		bro := false
		if r.RetryOn.HTTPStatusCodes != nil {
			ro.HTTPStatusCodes = makeIrStatusSet(r.RetryOn.HTTPStatusCodes)
			bro = true
		}

		if r.RetryOn.Triggers != nil {
			ro.Triggers = makeIrTriggerSet(r.RetryOn.Triggers)
			bro = true
		}

		if bro {
			rt.RetryOn = ro
		}
	}

	if r.PerRetry != nil {
		pr := &ir.PerRetryPolicy{}
		bpr := false

		if r.PerRetry.Timeout != nil {
			d, err := time.ParseDuration(string(*r.PerRetry.Timeout))
			if err != nil {
				return nil, err
			}
			pr.Timeout = ir.MetaV1DurationPtr(d)
			bpr = true
		}

		if r.PerRetry.IdleTimeout != nil {
			d, err := time.ParseDuration(string(*r.PerRetry.IdleTimeout))
			if err != nil {
				return nil, err
			}
			pr.IdleTimeout = ir.MetaV1DurationPtr(d)
			bpr = true
		}

		if r.PerRetry.BackOff != nil {
			if r.PerRetry.BackOff.MaxInterval != nil || r.PerRetry.BackOff.BaseInterval != nil {
				bop := &ir.BackOffPolicy{}
				if r.PerRetry.BackOff.BaseInterval != nil {
					if d, err := time.ParseDuration(string(*r.PerRetry.BackOff.BaseInterval)); err == nil {
						bop.BaseInterval = ir.MetaV1DurationPtr(d)
						if bop.BaseInterval.Duration == 0 {
							return nil, fmt.Errorf("baseInterval cannot be set to 0s")
						}
					}
				}
				if r.PerRetry.BackOff.MaxInterval != nil {
					if d, err := time.ParseDuration(string(*r.PerRetry.BackOff.MaxInterval)); err == nil {
						bop.MaxInterval = ir.MetaV1DurationPtr(d)
						if bop.MaxInterval.Duration == 0 {
							return nil, fmt.Errorf("maxInterval cannot be set to 0s")
						}
						if bop.BaseInterval == nil {
							// Envoy requires base_interval: use its default, capped at maxInterval.
							bop.BaseInterval = ir.MetaV1DurationPtr(min(defaultRetryBackOffBaseInterval, d))
						}
						if bop.BaseInterval != nil && bop.BaseInterval.Duration > bop.MaxInterval.Duration {
							return nil, fmt.Errorf("maxInterval cannot be less than baseInterval")
						}
					}
				}

				pr.BackOff = bop
				bpr = true
			}
		}

		if bpr {
			rt.PerRetry = pr
		}
	}

	return rt, nil
}

func buildRetryBudget(r *egv1a1.RetryBudget) *ir.RetryBudget {
	if r == nil {
		return nil
	}

	rb := &ir.RetryBudget{
		Percent:             fractionalpercent.ToPercent(&r.Percent),
		MinRetryConcurrency: ptr.Deref(r.MinRetryConcurrency, 3),
	}
	return rb
}
