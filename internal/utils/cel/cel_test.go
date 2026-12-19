// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cel

import (
	"fmt"
	"strings"
	"testing"

	expr "cel.dev/expr"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
	"github.com/stretchr/testify/require"
	exprv1alpha1 "google.golang.org/genproto/googleapis/api/expr/v1alpha1"
	googleproto "google.golang.org/protobuf/proto"
)

func evalParsedProto(t *testing.T, parsed *expr.ParsedExpr, origExpr string, vars map[string]any, allowComprehensions bool) (any, any) {
	t.Helper()

	declOpts := []cel.EnvOption{
		cel.Variable("request", cel.DynType),
		cel.Variable("metadata", cel.DynType),
		cel.Variable("jwt", cel.DynType),
		cel.Variable("y", cel.DynType),
	}

	withBindEnv, err := cel.NewEnv(append(declOpts, ext.Bindings())...)
	require.NoError(t, err)
	origAST, iss := withBindEnv.Compile(origExpr)
	require.NoError(t, iss.Err())
	origProg, err := withBindEnv.Program(origAST)
	require.NoError(t, err)
	origVal, _, err := origProg.Eval(vars)
	require.NoError(t, err)

	wireBytes, err := googleproto.Marshal(parsed)
	require.NoError(t, err)
	v1alpha1Parsed := &exprv1alpha1.ParsedExpr{}
	require.NoError(t, googleproto.Unmarshal(wireBytes, v1alpha1Parsed))

	envOpts := slicesCloneEnvOpts(declOpts)
	if !allowComprehensions {
		envOpts = append(envOpts, cel.ASTValidators(cel.ValidateComprehensionNestingLimit(0)))
	}
	envoyLikeEnv, err := cel.NewEnv(envOpts...)
	require.NoError(t, err)

	preParsedAST := cel.ParsedExprToAst(v1alpha1Parsed)
	checkedAST, iss := envoyLikeEnv.Check(preParsedAST)
	require.NoError(t, iss.Err())

	expProg, err := envoyLikeEnv.Program(checkedAST)
	require.NoError(t, err)
	expandedVal, _, err := expProg.Eval(vars)
	require.NoError(t, err)

	return origVal.Value(), expandedVal.Value()
}

func slicesCloneEnvOpts(in []cel.EnvOption) []cel.EnvOption {
	out := make([]cel.EnvOption, len(in))
	copy(out, in)
	return out
}

func assertUniqueIDs(t *testing.T, parsed *expr.ParsedExpr, forbidComprehensions bool) {
	t.Helper()
	seen := make(map[int64]struct{})

	var walk func(e *expr.Expr)
	walk = func(e *expr.Expr) {
		if e == nil {
			return
		}
		id := e.GetId()
		require.Positive(t, id, "AST node ID must be positive")
		_, dup := seen[id]
		require.False(t, dup, "duplicate AST node ID %d", id)
		seen[id] = struct{}{}

		switch k := e.GetExprKind().(type) {
		case *expr.Expr_SelectExpr:
			walk(k.SelectExpr.GetOperand())
		case *expr.Expr_CallExpr:
			walk(k.CallExpr.GetTarget())
			for _, a := range k.CallExpr.GetArgs() {
				walk(a)
			}
		case *expr.Expr_ListExpr:
			for _, el := range k.ListExpr.GetElements() {
				walk(el)
			}
		case *expr.Expr_StructExpr:
			for _, entry := range k.StructExpr.GetEntries() {
				eid := entry.GetId()
				require.Positive(t, eid)
				_, edup := seen[eid]
				require.False(t, edup, "duplicate struct entry ID %d", eid)
				seen[eid] = struct{}{}
				walk(entry.GetMapKey())
				walk(entry.GetValue())
			}
		case *expr.Expr_ComprehensionExpr:
			if forbidComprehensions {
				t.Fatalf("unexpected comprehension in expanded AST: %+v", k.ComprehensionExpr)
			}
			walk(k.ComprehensionExpr.GetIterRange())
			walk(k.ComprehensionExpr.GetAccuInit())
			walk(k.ComprehensionExpr.GetLoopCondition())
			walk(k.ComprehensionExpr.GetLoopStep())
			walk(k.ComprehensionExpr.GetResult())
		}
	}
	walk(parsed.GetExpr())
	require.Empty(t, parsed.GetSourceInfo().GetExtensions())
	require.Empty(t, parsed.GetSourceInfo().GetMacroCalls())
}

func TestParseAndExpandAuthorizationExpression(t *testing.T) {
	baseVars := map[string]any{
		"request": map[string]any{
			"path":    "/api/collections/123/items",
			"method":  "POST",
			"headers": map[string]any{"x-role": "admin"},
		},
		"metadata": map[string]any{
			"filter_metadata": map[string]any{
				"envoy.filters.http.jwt_authn": map[string]any{
					"fromOidc": map[string]any{
						"sub":   "alice",
						"roles": []any{"admin", "reader"},
						"exp":   int64(2000),
						"iat":   int64(1000),
					},
				},
			},
		},
		"jwt": map[string]any{"sub": "alice"},
		"y":   "outer-y",
	}

	testCases := []struct {
		name                string
		expr                string
		expected            any
		allowComprehensions bool
	}{
		{
			name:     "plain expression with list, map, select, and comprehension check",
			expr:     "request.path.startsWith('/api') && request.method in ['POST', 'PUT'] && {'a': 1}['a'] == 1",
			expected: true,
		},
		{
			name:                "plain comprehension without cel.bind",
			expr:                "[1, 2, 3].exists(i, i == 2)",
			expected:            true,
			allowComprehensions: true,
		},
		{
			name: "jwt claims cel.bind matching",
			expr: `request.path.startsWith('/api/collections/123') &&
cel.bind(jwt, metadata.filter_metadata['envoy.filters.http.jwt_authn']['fromOidc'],
  jwt.sub == 'alice' && 'admin' in jwt.roles && (jwt.exp - jwt.iat) <= 86400)`,
			expected: true,
		},
		{
			name: "jwt claims cel.bind non-matching",
			expr: `cel.bind(jwt, metadata.filter_metadata['envoy.filters.http.jwt_authn']['fromOidc'],
  jwt.sub == 'bob' && 'admin' in jwt.roles)`,
			expected: false,
		},
		{
			name: "nested sequential cel.bind",
			expr: `cel.bind(claims, metadata.filter_metadata['envoy.filters.http.jwt_authn']['fromOidc'],
  cel.bind(isAdmin, 'admin' in claims.roles, isAdmin && claims.sub == 'alice'))`,
			expected: true,
		},
		{
			name:     "lexical scoping avoids variable capture",
			expr:     `cel.bind(x, y, cel.bind(y, 'inner-y', x == 'outer-y' && y == 'inner-y'))`,
			expected: true,
		},
		{
			name:     "self-shadowing uses outer binding in init",
			expr:     `cel.bind(x, 1, cel.bind(x, x + 2, x == 3))`,
			expected: true,
		},
		{
			name:     "select field name matching bound variable name is not rewritten",
			expr:     `cel.bind(sub, 'alice', jwt.sub == sub)`,
			expected: true,
		},
		{
			name:     "cel.bind nested inside select, list, and map key/value",
			expr:     `cel.bind(k, 'x-role', [cel.bind(v, 'admin', v)][0] == {k: request.headers[k]}[k]) && cel.bind(obj, request, obj).method == 'POST'`,
			expected: true,
		},
		{
			name:                "cel.bind combined with non-bind comprehension and variable shadowing",
			expr:                `cel.bind(i, 10, [1, 2, 3].exists(i, i == 2) && [1, 2].all(j, j < i) && [cel.bind(z, 5, z)].exists(k, k == 5))`,
			expected:            true,
			allowComprehensions: true,
		},
		{
			name: "has macro on bound variable",
			expr: `cel.bind(claims, metadata.filter_metadata['envoy.filters.http.jwt_authn']['fromOidc'],
  has(claims.sub) && !has(claims.nonexistent))`,
			expected: true,
		},
		{
			name:     "unused binding is eliminated cleanly",
			expr:     `cel.bind(unused, request.path, request.method == 'POST')`,
			expected: true,
		},
		{
			name:     "erroring initializer with logical OR matches cel.bind non-strict semantics",
			expr:     `cel.bind(jwt, metadata.filter_metadata['missing']['fromOidc'], jwt.sub == 'alice' || request.path.startsWith('/api'))`,
			expected: true,
		},
		{
			name:     "erroring initializer skipped by ternary branch matches cel.bind semantics",
			expr:     `cel.bind(jwt, metadata.filter_metadata['missing']['fromOidc'], request.path.startsWith('/api') ? true : jwt.sub == 'alice')`,
			expected: true,
		},
		{
			name:     "unused erroring initializer matches cel.bind semantics",
			expr:     `cel.bind(unused, 1 / 0, true)`,
			expected: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseAndExpandAuthorizationExpression(tc.expr)
			require.NoError(t, err)
			assertUniqueIDs(t, parsed, !tc.allowComprehensions)

			origVal, expandedVal := evalParsedProto(t, parsed, tc.expr, baseVars, tc.allowComprehensions)
			require.Equal(t, tc.expected, origVal)
			require.Equal(t, origVal, expandedVal)
		})
	}
}

func TestStructFieldKeyAndBudgetBranches(t *testing.T) {
	// Message literal with FieldKey (e.g. Msg{field: x}) inside and outside cel.bind.
	parsedNoBind, err := ParseAndExpandAuthorizationExpression("Msg{field: 'val'} != null")
	require.NoError(t, err)
	assertUniqueIDs(t, parsedNoBind, true)

	parsedWithBind, err := ParseAndExpandAuthorizationExpression("cel.bind(v, 'val', Msg{field: v} != null)")
	require.NoError(t, err)
	assertUniqueIDs(t, parsedWithBind, true)

	// Tight budget error paths across AST node types.
	for _, exprStr := range []string{
		"cel.bind(x, request.path, x.startsWith('/a'))",
		"cel.bind(x, 'a', [x, x, x] != [])",
		"cel.bind(x, 'a', {'k1': x, 'k2': x} != {})",
		"cel.bind(x, 'a', Msg{f1: x, f2: x} != null)",
		"cel.bind(x, 1, [1, 2].exists(i, i == x))",
		"cel.bind(x, 1 + 2 + 3, x == 6)",
	} {
		parsedAST, iss := authzEnv.Parse(exprStr)
		require.NoError(t, iss.Err())
		v1, err := cel.AstToParsedExpr(parsedAST)
		require.NoError(t, err)
		b, err := googleproto.Marshal(v1)
		require.NoError(t, err)
		pe := &expr.ParsedExpr{}
		require.NoError(t, googleproto.Unmarshal(b, pe))

		for budget := 0; budget <= 4; budget++ {
			exp := &bindExpander{budget: budget}
			_, err := exp.expand(pe.GetExpr(), nil)
			require.Error(t, err)
		}
	}

	// Nil / edge guards on helpers.
	require.False(t, isCelBind(nil))
	require.False(t, isCelBind(&expr.Expr_Comprehension{
		IterVar:       celBindUnusedIterVar,
		AccuVar:       "x",
		IterRange:     &expr.Expr{ExprKind: &expr.Expr_ConstExpr{}},
		LoopCondition: &expr.Expr{ExprKind: &expr.Expr_ConstExpr{ConstExpr: &expr.Constant{ConstantKind: &expr.Constant_BoolValue{BoolValue: false}}}},
	}))
	require.False(t, isCelBind(&expr.Expr_Comprehension{
		IterVar:       celBindUnusedIterVar,
		AccuVar:       "x",
		IterRange:     &expr.Expr{ExprKind: &expr.Expr_ListExpr{ListExpr: &expr.Expr_CreateList{}}},
		LoopCondition: &expr.Expr{ExprKind: &expr.Expr_ConstExpr{ConstExpr: &expr.Constant{ConstantKind: &expr.Constant_BoolValue{BoolValue: true}}}},
	}))
}

func TestValidateExpressionVsAuthorizationExpression(t *testing.T) {
	bindExpr := "cel.bind(p, request.path, p.startsWith('/admin'))"
	require.NoError(t, ValidateAuthorizationExpression(bindExpr), "ValidateAuthorizationExpression should allow cel.bind")

	invalidBindVar := "cel.bind(123, 'a', true)"
	require.NoError(t, ValidateExpression(invalidBindVar), "plain parser treats cel.bind as an ordinary call")
	require.ErrorContains(t, ValidateAuthorizationExpression(invalidBindVar), "simple identifiers")

	require.Error(t, ValidateExpression(")++++"))
	require.Error(t, ValidateAuthorizationExpression(")++++"))
}

func TestExpandExponentialBlowupRejected(t *testing.T) {
	body := "v19 == ''"
	for i := 19; i >= 1; i-- {
		prev := fmt.Sprintf("v%d", i-1)
		if i == 1 {
			prev = "request.path"
		}
		body = fmt.Sprintf("cel.bind(v%d, %s + %s, %s)", i, prev, prev, body)
	}
	require.Less(t, len(body), 4096)

	err := ValidateAuthorizationExpression(strings.TrimSpace(body))
	require.Error(t, err)
	require.ErrorContains(t, err, "exceeds")
}
