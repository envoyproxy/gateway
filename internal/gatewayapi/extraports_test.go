// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	egv1a1 "github.com/envoyproxy/gateway/api/v1alpha1"
	"github.com/envoyproxy/gateway/internal/gatewayapi/status"
	"github.com/envoyproxy/gateway/internal/ir"
)

func TestExtraPortConflicts(t *testing.T) {
	udp := egv1a1.ExtraServicePortProtocolUDP
	listeners := []*ir.ProxyListener{
		{Ports: []ir.ListenerPort{{Name: "http-80", Protocol: ir.HTTPProtocolType, ServicePort: 80}}},
		{
			HTTP3: &ir.HTTP3Settings{},
			Ports: []ir.ListenerPort{{Name: "https-443", Protocol: ir.HTTPSProtocolType, ServicePort: 443}},
		},
	}
	cases := []struct {
		name  string
		extra []egv1a1.ExtraServicePort
		want  []string
	}{
		{name: "no conflict (control)", extra: []egv1a1.ExtraServicePort{{Name: "hbone", Port: 15008}}},
		{name: "same number and protocol", extra: []egv1a1.ExtraServicePort{{Name: "hbone", Port: 80}}, want: []string{`"hbone" (80/TCP)`}},
		{name: "same number, other protocol", extra: []egv1a1.ExtraServicePort{{Name: "hbone", Port: 80, Protocol: &udp}}},
		{name: "same name", extra: []egv1a1.ExtraServicePort{{Name: "http-80", Port: 15008}}, want: []string{`"http-80" (15008/TCP)`}},
		{name: "the UDP port of an HTTP/3 listener", extra: []egv1a1.ExtraServicePort{{Name: "quic", Port: 443, Protocol: &udp}}, want: []string{`"quic" (443/UDP)`}},
		{name: "only the conflicting one is named", extra: []egv1a1.ExtraServicePort{{Name: "a", Port: 15008}, {Name: "b", Port: 80}}, want: []string{`"b" (80/TCP)`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, extraPortConflicts(listeners, tc.extra))
		})
	}
}

func TestAddEnvoyProxyWarning(t *testing.T) {
	ancestor := &gwapiv1.ParentReference{Name: "gw"}
	conflict := status.ExtraPortConflictWarning("ns/gw", []string{`"hbone" (15008/TCP)`})
	require.NotNil(t, conflict)
	require.Nil(t, status.ExtraPortConflictWarning("ns/gw", nil))

	t.Run("no earlier warning", func(t *testing.T) {
		ep := &egv1a1.EnvoyProxy{}
		status.AddEnvoyProxyWarning(ep, ancestor, conflict)
		require.Len(t, ep.Status.Ancestors, 1)
		cond := meta.FindStatusCondition(ep.Status.Ancestors[0].Conditions, string(egv1a1.EnvoyProxyConditionWarning))
		require.NotNil(t, cond)
		assert.Equal(t, string(status.EnvoyProxyReasonExtraPortConflict), cond.Reason)
		assert.Contains(t, cond.Message, `"hbone" (15008/TCP)`)
	})

	t.Run("earlier warning is kept", func(t *testing.T) {
		ep := &egv1a1.EnvoyProxy{}
		status.SetEnvoyProxyWarnings(ep, ancestor, status.PatchDisabledWarning([]string{"spec.provider.kubernetes.envoyService.patch"}))
		status.AddEnvoyProxyWarning(ep, ancestor, conflict)
		cond := meta.FindStatusCondition(ep.Status.Ancestors[0].Conditions, string(egv1a1.EnvoyProxyConditionWarning))
		require.NotNil(t, cond)
		assert.Equal(t, string(egv1a1.EnvoyProxyReasonMultipleWarnings), cond.Reason)
		assert.Contains(t, cond.Message, "envoyService.patch")
		assert.Contains(t, cond.Message, `"hbone" (15008/TCP)`)
	})

	t.Run("adding it twice does not repeat it", func(t *testing.T) {
		ep := &egv1a1.EnvoyProxy{}
		status.AddEnvoyProxyWarning(ep, ancestor, conflict)
		status.AddEnvoyProxyWarning(ep, ancestor, conflict)
		cond := meta.FindStatusCondition(ep.Status.Ancestors[0].Conditions, string(egv1a1.EnvoyProxyConditionWarning))
		require.NotNil(t, cond)
		assert.Equal(t, 1, countOf(cond.Message, `"hbone" (15008/TCP)`))
	})
}

func countOf(s, sub string) int {
	n := 0
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			n++
		}
	}
	return n
}

func TestSetGatewayExtraPortConflictWarning(t *testing.T) {
	gw := &gwapiv1.Gateway{}
	other := metav1.Condition{Type: string(gwapiv1.GatewayConditionProgrammed), Status: metav1.ConditionTrue, Reason: "Programmed"}
	gw.Status.Conditions = []metav1.Condition{other}

	// Without a conflict nothing is added, and the other conditions stay (control).
	status.SetGatewayExtraPortConflictWarning(gw, nil)
	require.Equal(t, []metav1.Condition{other}, gw.Status.Conditions)

	status.SetGatewayExtraPortConflictWarning(gw, status.ExtraPortConflictWarning("ns/gw", []string{`"hbone" (15008/TCP)`}))
	cond := meta.FindStatusCondition(gw.Status.Conditions, string(status.GatewayConditionWarning))
	require.NotNil(t, cond)
	assert.Equal(t, metav1.ConditionTrue, cond.Status)
	assert.Equal(t, string(status.GatewayReasonExtraPortConflict), cond.Reason)
	assert.Contains(t, cond.Message, `"hbone" (15008/TCP)`)
	assert.Len(t, gw.Status.Conditions, 2)

	// The condition goes away when the conflict is gone.
	status.SetGatewayExtraPortConflictWarning(gw, nil)
	assert.Nil(t, meta.FindStatusCondition(gw.Status.Conditions, string(status.GatewayConditionWarning)))
	assert.Len(t, gw.Status.Conditions, 1)

	// A Warning condition with another reason is not ours to remove.
	gw.Status.Conditions = append(gw.Status.Conditions, metav1.Condition{Type: string(status.GatewayConditionWarning), Status: metav1.ConditionTrue, Reason: "Other"})
	status.SetGatewayExtraPortConflictWarning(gw, nil)
	assert.NotNil(t, meta.FindStatusCondition(gw.Status.Conditions, string(status.GatewayConditionWarning)))
}
