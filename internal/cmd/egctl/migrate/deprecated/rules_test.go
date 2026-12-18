// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package deprecated

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
	corev1 "k8s.io/api/core/v1"
	kerrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/envoyproxy/gateway/internal/cmd/egctl/migrate"
)

func TestTelemetryHostEmptyBackendRefs(t *testing.T) {
	for _, refs := range []string{"[]", "null"} {
		t.Run(refs, func(t *testing.T) {
			sink := parse(t, "host: collector.monitoring.svc\nport: 4317\nbackendRefs: "+refs)
			migrateTelemetryHost(sink, "sink", "cluster.local", nil)
			data, err := yaml.Marshal(sink)
			require.NoError(t, err)
			var got map[string]any
			// Decoding into a map rejects duplicate keys.
			require.NoError(t, yaml.Unmarshal(data, &got))
			require.Equal(t, map[string]any{
				"backendRefs": []any{map[string]any{"name": "collector", "namespace": "monitoring", "port": 4317}},
			}, got)
		})
	}
}

func TestTelemetryHostClusterDomain(t *testing.T) {
	tests := []struct {
		host, domain string
		migrated     bool
	}{
		{"collector.logging.svc", "cluster.local", true},
		{"collector.logging.svc.", "cluster.local", true},
		{"collector.logging.svc.cluster.local", "cluster.local", true},
		{"collector.logging.svc.cluster.local.", "cluster.local", true},
		{"collector.logging.svc.corp.internal", "corp.internal", true},
		// An external name under .svc must not be redirected to a Service.
		{"collector.logging.svc.example.com.", "cluster.local", false},
		{"collector.logging.svc.cluster.local.example.com", "cluster.local", false},
		{"collector.logging.svc.cluster.local", "corp.internal", false},
		{"collector.example.com", "cluster.local", false},
	}
	for _, tt := range tests {
		t.Run(tt.host+"/"+tt.domain, func(t *testing.T) {
			// Zipkin sends no gRPC authority, so only the domain decides.
			sink := parse(t, "type: Zipkin\nhost: "+tt.host+"\nport: 4317\n")
			f := migrateTelemetryHost(sink, "sink", tt.domain, nil)
			if tt.migrated {
				require.Equal(t, migrate.ResultMigrated, f.Result, f.Note)
				require.True(t, migrate.Has(sink, "backendRefs"))
				return
			}
			require.Equal(t, migrate.ResultError, f.Result, f.Note)
			require.Equal(t, tt.host, migrate.Scalar(migrate.Get(sink, "host")))
			require.False(t, migrate.Has(sink, "backendRefs"))
		})
	}
}

func TestTelemetryHostServiceType(t *testing.T) {
	services := map[string]*corev1.Service{
		"monitoring/collector": {Spec: corev1.ServiceSpec{
			Type:  corev1.ServiceTypeClusterIP,
			Ports: []corev1.ServicePort{{Port: 4317}},
		}},
		"monitoring/external": {Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "otel.example.com"}},
	}
	get := func(ns, name string) (*corev1.Service, error) {
		if name == "broken" {
			return nil, errors.New("forbidden")
		}
		if svc, ok := services[ns+"/"+name]; ok {
			return svc, nil
		}
		return nil, kerrors.NewNotFound(corev1.Resource("services"), name)
	}
	tests := []struct {
		host, note string
		getter     serviceGetter
		migrated   bool
	}{
		{host: "collector.monitoring.svc", getter: get, migrated: true},
		{host: "external.monitoring.svc.cluster.local", getter: get, note: "ExternalName Service monitoring/external"},
		{host: "missing.monitoring.svc", getter: get, note: "doesn't exist"},
		{host: "broken.monitoring.svc", getter: get, note: "can't be read"},
		// Without a cluster, the Service type is unknown, so the note asks the user to check it.
		{host: "external.monitoring.svc", migrated: true, note: "isn't of type ExternalName"},
	}
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			sink := parse(t, "host: "+tt.host+"\nport: 4317\n")
			f := migrateTelemetryHost(sink, "sink", "cluster.local", tt.getter)
			require.Contains(t, f.Note, tt.note)
			if tt.migrated {
				require.Equal(t, migrate.ResultMigrated, f.Result, f.Note)
				require.True(t, migrate.Has(sink, "backendRefs"))
				return
			}
			require.Equal(t, migrate.ResultError, f.Result, f.Note)
			require.Equal(t, tt.host, migrate.Scalar(migrate.Get(sink, "host")))
			require.False(t, migrate.Has(sink, "backendRefs"))
		})
	}
	// A Service read from the cluster has no caveat.
	sink := parse(t, "host: collector.monitoring.svc\n")
	require.NotContains(t, migrateTelemetryHost(sink, "sink", "cluster.local", get).Note, "ExternalName")
}

func TestTelemetryHostServicePort(t *testing.T) {
	services := map[string]*corev1.Service{
		"same":     {Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 4317, TargetPort: intstr.FromInt32(4318)}}}},
		"tcp":      {Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 4317, Protocol: corev1.ProtocolTCP}}}},
		"udp":      {Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 4317, Protocol: corev1.ProtocolUDP}}}},
		"target":   {Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{{Port: 443, TargetPort: intstr.FromInt32(4317)}}}},
		"headless": {Spec: corev1.ServiceSpec{ClusterIP: corev1.ClusterIPNone, Ports: []corev1.ServicePort{{Port: 4317}}}},
	}
	get := func(_, name string) (*corev1.Service, error) {
		if svc, ok := services[name]; ok {
			return svc, nil
		}
		return nil, kerrors.NewNotFound(corev1.Resource("services"), name)
	}
	tests := []struct {
		name, note string
		migrated   bool
	}{
		{name: "same", migrated: true},
		{name: "tcp", migrated: true},
		{name: "udp", note: "has no TCP port 4317"},
		// Only a Service port can be referenced, not a target port.
		{name: "target", note: "has no TCP port 4317"},
		// A headless Service is reached on the pod port, which needn't be a Service port.
		{name: "headless", note: "headless Service monitoring/headless"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := tt.name + ".monitoring.svc"
			sink := parse(t, "host: "+host+"\nport: 4317\n")
			f := migrateTelemetryHost(sink, "sink", "cluster.local", get)
			require.Contains(t, f.Note, tt.note)
			if tt.migrated {
				require.Equal(t, migrate.ResultMigrated, f.Result, f.Note)
				ref := migrate.Resolve(migrate.Get(sink, "backendRefs")).Content[0]
				require.Equal(t, "4317", migrate.Scalar(migrate.Get(ref, "port")))
				return
			}
			require.Equal(t, migrate.ResultError, f.Result, f.Note)
			require.Equal(t, host, migrate.Scalar(migrate.Get(sink, "host")))
			require.False(t, migrate.Has(sink, "backendRefs"))
		})
	}
}

func TestTelemetryHostAuthority(t *testing.T) {
	tests := []struct {
		sink     string
		migrated bool
	}{
		{sink: "host: otel.monitoring.svc", migrated: true},
		{sink: "host: otel.monitoring.svc.", migrated: true},
		{sink: "host: otel.monitoring.svc\ntype: OpenTelemetry", migrated: true},
		// The authority would change from the host to otel.monitoring.svc.
		{sink: "host: otel.monitoring.svc.cluster.local"},
		{sink: "host: otel.monitoring.svc.cluster.local.\ntype: OpenTelemetry"},
		// Zipkin and Datadog don't send a gRPC authority.
		{sink: "host: zipkin.monitoring.svc.cluster.local\ntype: Zipkin", migrated: true},
		{sink: "host: datadog.monitoring.svc.cluster.local\ntype: Datadog", migrated: true},
	}
	for _, tt := range tests {
		t.Run(tt.sink, func(t *testing.T) {
			sink := parse(t, tt.sink+"\nport: 4317\n")
			f := migrateTelemetryHost(sink, "sink", "cluster.local", nil)
			if tt.migrated {
				require.Equal(t, migrate.ResultMigrated, f.Result, f.Note)
				require.True(t, migrate.Has(sink, "backendRefs"))
				return
			}
			require.Equal(t, migrate.ResultError, f.Result, f.Note)
			require.Contains(t, f.Note, "would change the gRPC authority from otel.monitoring.svc.cluster.local to otel.monitoring.svc")
			require.True(t, migrate.Has(sink, "host"))
			require.False(t, migrate.Has(sink, "backendRefs"))
		})
	}
}

func TestDeprecatedBooleanAliases(t *testing.T) {
	tests := []struct {
		field, replacement, value string
		rewrite                   func(*yaml.Node, string) migrate.Finding
	}{
		{"enableProxyProtocol", "proxyProtocol", "{}", migrateProxyProtocol},
		{"preserveXRequestID", "requestID", "PreserveOrGenerate", migrateXRequestID},
		{"optional", "mode", "VerifyIfGiven", migrateClientValidation},
	}
	for _, tt := range tests {
		for _, enabled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/%t", tt.field, enabled), func(t *testing.T) {
				root := parse(t, fmt.Sprintf("anchor: &enabled %t\n%s: *enabled\n", enabled, tt.field))
				tt.rewrite(root, "spec")
				require.False(t, migrate.Has(root, tt.field))
				if enabled {
					want := parse(t, "value: "+tt.value)
					require.True(t, migrate.Equal(migrate.Get(want, "value"), migrate.Get(root, tt.replacement)))
				} else {
					require.False(t, migrate.Has(root, tt.replacement))
				}
			})
		}
	}
}

func TestCompressionNullSettings(t *testing.T) {
	for typ, block := range compressorBlocks {
		for _, settings := range []string{"null", "*unset"} {
			t.Run(typ+"/"+settings, func(t *testing.T) {
				spec := parse(t, fmt.Sprintf("anchor: &unset null\ncompression:\n- type: %s\n  %s: %s\n", typ, block, settings))
				migrateCompression(spec, "spec")
				require.False(t, migrate.Has(spec, "compression"))
				entries := migrate.Get(spec, "compressor")
				require.Len(t, entries.Content, 1)
				settings := migrate.Get(entries.Content[0], block)
				require.NotNil(t, settings)
				require.Equal(t, yaml.MappingNode, settings.Kind)
				require.Empty(t, settings.Content)
			})
		}
	}
}

func TestCompressionSharedNodesRejected(t *testing.T) {
	tests := map[string]string{
		"entry aliases a label":         "labels: &gzip\n  type: Gzip\nspec:\n  compression:\n  - *gzip\n",
		"label aliases an entry":        "spec:\n  compression:\n  - &gzip\n    type: Gzip\nlabels: *gzip\n",
		"sequence aliases another list": "list: &list\n- type: Gzip\nspec:\n  compression: *list\n",
		"sequence is aliased elsewhere": "spec:\n  compression: &list\n  - type: Gzip\nlist: *list\n",
	}
	for name, doc := range tests {
		t.Run(name, func(t *testing.T) {
			root := parse(t, doc)
			before := migrate.Clone(root)
			f := migrateCompression(migrate.Get(root, "spec"), "spec")

			require.Equal(t, migrate.ResultError, f.Result)
			require.True(t, migrate.Equal(before, root))
			require.True(t, migrate.Has(migrate.Get(root, "spec"), "compression"))
		})
	}
}

func TestExternalAuthBackendRefStillMigrates(t *testing.T) {
	for _, protocol := range []string{"http", "grpc"} {
		t.Run(protocol, func(t *testing.T) {
			root := parse(t, "kind: SecurityPolicy\nspec:\n  extAuth:\n    "+protocol+":\n      backendRef: {name: auth, port: 9002}\n")
			findings, err := (&Migrator{ClusterDomain: "cluster.local"}).migrateEnvoyGatewayResource(&migrate.Object{Kind: "SecurityPolicy", Root: root})
			require.NoError(t, err)
			require.Len(t, findings, 1)
			cluster := migrate.Lookup(root, "spec.extAuth."+protocol)
			require.False(t, migrate.Has(cluster, "backendRef"))
			require.Equal(t, "auth", migrate.Scalar(migrate.Lookup(cluster, "backendRefs[0].name")))
		})
	}
}

func TestMergeTypeNotMigrated(t *testing.T) {
	doc := "kind: SecurityPolicy\nspec:\n  mergeType: JSONMerge\n  extAuth:\n    grpc:\n      backendRef:\n        name: auth\n        port: 9002\n"
	root := parse(t, doc)
	before := parse(t, doc)
	findings, err := (&Migrator{ClusterDomain: "cluster.local"}).migrateEnvoyGatewayResource(&migrate.Object{Kind: "SecurityPolicy", Root: root})
	require.NoError(t, err)
	require.Len(t, findings, 1)
	require.Equal(t, "spec.extAuth.grpc.backendRef", findings[0].Field)
	require.Equal(t, migrate.ResultError, findings[0].Result)
	require.True(t, migrate.Equal(before, root))
}
