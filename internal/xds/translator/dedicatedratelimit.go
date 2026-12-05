// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package translator

import (
	"fmt"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	tlsv3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	matcherv3 "github.com/envoyproxy/go-control-plane/envoy/type/matcher/v3"
	resourcev3 "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/wellknown"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/envoyproxy/gateway/internal/ir"
	"github.com/envoyproxy/gateway/internal/xds/types"
)

// useDedicatedRateLimit points the rate limit filters of xdsIR at its dedicated rate limit
// service, with that service's timeout and failure mode, and returns a function that restores the
// previous settings.
func (t *Translator) useDedicatedRateLimit(xdsIR *ir.Xds) func() {
	d := xdsIR.DedicatedRateLimit
	if d == nil {
		return func() {}
	}
	orig := t.GlobalRateLimit
	t.GlobalRateLimit = &GlobalRateLimitSettings{
		ServiceURL: fmt.Sprintf("grpc://%s:%d", d.Host, d.Port),
		FailClosed: d.FailClosed,
	}
	if d.Timeout != nil {
		t.GlobalRateLimit.Timeout = d.Timeout.Duration
	}
	return func() { t.GlobalRateLimit = orig }
}

// dedicatedRateLimitCASecretName returns the name of the SDS secret holding the RLS CA that the
// proxies of a Gateway use to verify its dedicated rate limit service.
func dedicatedRateLimitCASecretName(d *ir.DedicatedRateLimitService) string {
	return "ratelimit-ca/" + d.NodeID
}

// createDedicatedRateLimitServiceCluster builds the rate limit service cluster of a Gateway with a
// dedicated rate limit service. It has the same name as the shared rate limit service cluster, so
// the rate limit filters and route actions are unchanged.
//
// The proxies present the client certificate issued for the Gateway, and verify that the service
// certificate is issued by the RLS CA for the service's DNS name. Without a usable RLS CA, no
// client certificate or CA is delivered: the cluster waits for its validation context and can't
// make calls, which then follow the failure mode of the rate limit filter.
func (t *Translator) createDedicatedRateLimitServiceCluster(tCtx *types.ResourceVersionTable, d *ir.DedicatedRateLimitService, metrics *ir.Metrics) error {
	if d.ClientCertificate != nil {
		if err := tCtx.AddXdsResource(resourcev3.SecretType, buildXdsTLSCertSecret(d.ClientCertificate)); err != nil {
			return err
		}
	}
	caSecretName := dedicatedRateLimitCASecretName(d)
	if len(d.CACertificate) > 0 {
		if err := tCtx.AddXdsResource(resourcev3.SecretType, &tlsv3.Secret{
			Name: caSecretName,
			Type: &tlsv3.Secret_ValidationContext{
				ValidationContext: &tlsv3.CertificateValidationContext{
					TrustedCa: &corev3.DataSource{
						Specifier: &corev3.DataSource_InlineBytes{InlineBytes: d.CACertificate},
					},
				},
			},
		}); err != nil {
			return err
		}
	}

	tSocket, err := buildDedicatedRateLimitTLSSocket(d, caSecretName)
	if err != nil {
		return err
	}

	clusterName := getRateLimitServiceClusterName()
	settings := []*ir.DestinationSetting{{
		Weight:    new(uint32(1)),
		Protocol:  ir.GRPC,
		Endpoints: []*ir.DestinationEndpoint{ir.NewDestEndpoint(nil, d.Host, d.Port, false, nil)},
		Name:      destinationSettingName(clusterName),
	}}
	args := &xdsClusterArgs{
		name:         clusterName,
		settings:     settings,
		tSocket:      tSocket,
		endpointType: EndpointTypeDNS,
		metrics:      metrics,
	}
	applyTraffic(args, d.Traffic)
	return addXdsCluster(tCtx, args)
}

// buildDedicatedRateLimitTLSSocket builds the mTLS transport socket to a dedicated rate limit
// service. The service certificate must be issued by the RLS CA for d.Host.
func buildDedicatedRateLimitTLSSocket(d *ir.DedicatedRateLimitService, caSecretName string) (*corev3.TransportSocket, error) {
	common := &tlsv3.CommonTlsContext{
		// The rate limit service is a gRPC service; see createRateLimitServiceCluster.
		AlpnProtocols: []string{"h2"},
		TlsParams: &tlsv3.TlsParameters{
			TlsMaximumProtocolVersion: tlsv3.TlsParameters_TLSv1_3,
		},
		ValidationContextType: &tlsv3.CommonTlsContext_CombinedValidationContext{
			CombinedValidationContext: &tlsv3.CommonTlsContext_CombinedCertificateValidationContext{
				DefaultValidationContext: &tlsv3.CertificateValidationContext{
					MatchTypedSubjectAltNames: []*tlsv3.SubjectAltNameMatcher{{
						SanType: tlsv3.SubjectAltNameMatcher_DNS,
						Matcher: &matcherv3.StringMatcher{
							MatchPattern: &matcherv3.StringMatcher_Exact{Exact: d.Host},
						},
					}},
				},
				ValidationContextSdsSecretConfig: &tlsv3.SdsSecretConfig{
					Name:      caSecretName,
					SdsConfig: makeConfigSource(),
				},
			},
		},
	}
	if d.ClientCertificate != nil {
		common.TlsCertificateSdsSecretConfigs = []*tlsv3.SdsSecretConfig{{
			Name:      d.ClientCertificate.Name,
			SdsConfig: makeConfigSource(),
		}}
	}
	tlsCtxAny, err := anypb.New(&tlsv3.UpstreamTlsContext{
		CommonTlsContext: common,
		Sni:              d.Host,
	})
	if err != nil {
		return nil, err
	}
	return &corev3.TransportSocket{
		Name: wellknown.TransportSocketTls,
		ConfigType: &corev3.TransportSocket_TypedConfig{
			TypedConfig: tlsCtxAny,
		},
	}, nil
}
