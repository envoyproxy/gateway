// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package scope

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

func TestGatewayIdentity(t *testing.T) {
	a := GatewayIdentity(types.NamespacedName{Namespace: "team-a", Name: "gw"})
	b := GatewayIdentity(types.NamespacedName{Namespace: "team-a", Name: "gw2"})

	require.NotEqual(t, a.ResourceName(), b.ResourceName())
	require.NotEqual(t, SharedName, a.ResourceName())
	require.True(t, strings.HasPrefix(a.ResourceName(), SharedName+"-gw-"))
	for _, name := range []string{
		a.ResourceName(), a.StatsdConfigMapName(), a.CertificateSecretName(), a.ProxyClientSecretName(),
	} {
		require.Empty(t, validation.IsDNS1123Label(name), name)
	}
	require.Equal(t, "team-a/gw:", a.CacheKeyPrefix())
	require.Equal(t, "envoy-gateway-system", Namespace(false, "envoy-gateway-system", "team-a"))
	require.Equal(t, "team-a", Namespace(true, "envoy-gateway-system", "team-a"))
	require.Equal(t, a.ResourceName()+".ns.svc.cluster.local", a.ServiceFQDN("ns", "cluster.local"))

	require.Equal(t, "urn:envoy-gateway:ratelimit:team-a:gw", a.NodeID())
	require.Equal(t, a.NodeID(), a.NodeIDURI().String())
	parsed, ok := ParseNodeID(a.NodeID())
	require.True(t, ok)
	require.Equal(t, a, parsed)

	for _, invalid := range []string{SharedName, "urn:envoy-gateway:ratelimit:", "urn:envoy-gateway:ratelimit:ns", "urn:envoy-gateway:ratelimit::gw", "urn:envoy-gateway:ratelimit:a:b:c"} {
		_, ok := ParseNodeID(invalid)
		require.False(t, ok, invalid)
	}

	labels := a.Labels()
	require.Equal(t, a.ResourceName(), labels["app.kubernetes.io/name"])
	require.Equal(t, KindGateway, labels[LabelScope])
	require.Equal(t, "team-a", labels[LabelOwningGatewayNamespace])
	require.Equal(t, "gw", labels[LabelOwningGatewayName])
}
