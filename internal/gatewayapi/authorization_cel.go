// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package gatewayapi

import (
	"fmt"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/env"
	"github.com/google/cel-go/common/overloads"
	"github.com/google/cel-go/common/types"
)

// Authorization CEL rules are sent to Envoy as a CelMatcher. Envoy evaluates
// them with the default CEL runtime options, where string and list
// concatenation are turned off, and the matcher has no config to turn them on.
// An expression that uses them parses fine but never matches at runtime, so
// they are rejected here instead.

// Names of the object types used for Envoy's request and response attributes,
// so header values can be typed as strings.
const (
	envoyRequestAttributesType  = "envoy.gateway.cel.RequestAttributes"
	envoyResponseAttributesType = "envoy.gateway.cel.ResponseAttributes"
)

// envoyAttributesProvider types request.headers, response.headers and
// response.trailers as map(string, string), and every other field on those
// two attributes as dyn. Other types are looked up in the default registry.
type envoyAttributesProvider struct {
	types.Provider
}

func (p envoyAttributesProvider) FindStructType(name string) (*types.Type, bool) {
	switch name {
	case envoyRequestAttributesType, envoyResponseAttributesType:
		return types.NewTypeTypeWithParam(types.NewObjectType(name)), true
	}
	return p.Provider.FindStructType(name)
}

func (p envoyAttributesProvider) FindStructFieldType(name, field string) (*types.FieldType, bool) {
	stringMap := types.NewMapType(types.StringType, types.StringType)
	switch {
	case name == envoyRequestAttributesType && field == "headers",
		name == envoyResponseAttributesType && (field == "headers" || field == "trailers"):
		return &types.FieldType{Type: stringMap}, true
	case name == envoyRequestAttributesType, name == envoyResponseAttributesType:
		return &types.FieldType{Type: types.DynType}, true
	}
	return p.Provider.FindStructFieldType(name, field)
}

// envoyCELEnvOptions declares Envoy's top-level attributes.
// See https://www.envoyproxy.io/docs/envoy/latest/intro/arch_overview/advanced/attributes
func envoyCELEnvOptions() []cel.EnvOption {
	dynAttributes := []string{"connection", "upstream", "source", "destination", "metadata", "filter_state", "upstream_filter_state", "xds"}
	opts := make([]cel.EnvOption, 0, 3+len(dynAttributes))
	opts = append(opts,
		cel.CustomTypeProvider(envoyAttributesProvider{Provider: types.NewEmptyRegistry()}),
		cel.Variable("request", types.NewObjectType(envoyRequestAttributesType)),
		cel.Variable("response", types.NewObjectType(envoyResponseAttributesType)),
	)
	for _, name := range dynAttributes {
		opts = append(opts, cel.Variable(name, cel.DynType))
	}
	return opts
}

var (
	// fullCELEnv has the whole CEL standard library.
	fullCELEnv = mustCELEnv(cel.StdLib())
	// envoyMatcherCELEnv leaves out the overloads Envoy's matcher runtime
	// turns off: string and list concatenation.
	envoyMatcherCELEnv = mustCELEnv(cel.StdLib(cel.StdLibSubset(&env.LibrarySubset{
		ExcludeFunctions: []*env.Function{{
			Name:      "_+_",
			Overloads: []*env.Overload{{ID: overloads.AddString}, {ID: overloads.AddList}},
		}},
	})))
)

func mustCELEnv(stdlib cel.EnvOption) *cel.Env {
	e, err := cel.NewCustomEnv(append(envoyCELEnvOptions(), stdlib)...)
	if err != nil {
		panic(fmt.Sprintf("building CEL environment: %v", err))
	}
	return e
}

// checkAuthorizationCELSupported returns an error when expr type-checks with
// the full standard library but not with the functions Envoy's CEL matcher
// supports, which means it relies on string or list concatenation.
//
// Expressions that fail to type-check either way (for example ones whose types
// are only known at runtime) are left alone, so this never rejects anything
// that only failed because the check doesn't know enough about Envoy's
// attributes.
func checkAuthorizationCELSupported(expr string) error {
	if _, iss := fullCELEnv.Compile(expr); iss.Err() != nil {
		return nil
	}
	if _, iss := envoyMatcherCELEnv.Compile(expr); iss.Err() != nil {
		return fmt.Errorf("string and list concatenation with '+' are not supported in authorization CEL expressions: %w", iss.Err())
	}
	return nil
}
