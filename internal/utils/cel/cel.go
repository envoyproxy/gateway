// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package cel

import (
	"fmt"
	"maps"
	"slices"

	expr "cel.dev/expr"
	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
	googleproto "google.golang.org/protobuf/proto"
)

const (
	// MaxExpandedASTNodes caps the total AST nodes produced while expanding
	// cel.bind macros to prevent exponential AST blowup from nested bindings.
	MaxExpandedASTNodes = 4096

	celBindUnusedIterVar = "#unused"
)

var (
	plainEnv, _ = cel.NewEnv()
	authzEnv, _ = cel.NewEnv(ext.Bindings())
)

// ValidateExpression checks whether celExpr is a syntactically valid core CEL expression
// (without cel.bind or other extension macros).
func ValidateExpression(celExpr string) error {
	_, issues := plainEnv.Parse(celExpr)
	if issues != nil && issues.Err() != nil {
		return issues.Err()
	}
	return nil
}

// ValidateAuthorizationExpression checks whether celExpr is a valid authorization CEL
// expression (supporting cel.bind) and can be expanded within the AST node budget.
func ValidateAuthorizationExpression(celExpr string) error {
	_, err := ParseAndExpandAuthorizationExpression(celExpr)
	return err
}

// ParseAndExpandAuthorizationExpression parses an authorization CEL expression
// (with cel.bind enabled) into a cel.dev/expr ParsedExpr with all cel.bind macros
// expanded inline so Envoy's CEL runtime can evaluate it with comprehensions disabled.
func ParseAndExpandAuthorizationExpression(celExpr string) (*expr.ParsedExpr, error) {
	parsedAST, issues := authzEnv.Parse(celExpr)
	if issues != nil && issues.Err() != nil {
		return nil, fmt.Errorf("failed to parse CEL expression %q: %w", celExpr, issues.Err())
	}

	v1Parsed, _ := cel.AstToParsedExpr(parsedAST)
	b, _ := googleproto.Marshal(v1Parsed)
	parsed := &expr.ParsedExpr{}
	_ = googleproto.Unmarshal(b, parsed)

	protoExpr := parsed.GetExpr()
	protoSourceInfo := parsed.GetSourceInfo()

	if !containsCelBind(protoExpr) {
		if protoSourceInfo != nil {
			protoSourceInfo.Extensions = nil
			protoSourceInfo.MacroCalls = nil
		}
		return parsed, nil
	}

	exp := &bindExpander{budget: MaxExpandedASTNodes}
	expanded, err := exp.expand(protoExpr, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to expand cel.bind in CEL expression %q: %w", celExpr, err)
	}

	idAssigner := &astIDAssigner{
		oldPositions: protoSourceInfo.GetPositions(),
		newPositions: make(map[int64]int32),
	}
	idAssigner.assign(expanded)

	return &expr.ParsedExpr{
		Expr: expanded,
		SourceInfo: &expr.SourceInfo{
			SyntaxVersion: protoSourceInfo.GetSyntaxVersion(),
			Location:      protoSourceInfo.GetLocation(),
			LineOffsets:   slices.Clone(protoSourceInfo.GetLineOffsets()),
			Positions:     idAssigner.newPositions,
		},
	}, nil
}

func isCelBind(comp *expr.Expr_Comprehension) bool {
	if comp == nil || comp.GetIterVar() != celBindUnusedIterVar || comp.GetIterVar2() != "" || comp.GetAccuVar() == "" {
		return false
	}
	listExpr := comp.GetIterRange().GetListExpr()
	if listExpr == nil || len(listExpr.GetElements()) != 0 {
		return false
	}
	boolVal, ok := comp.GetLoopCondition().GetConstExpr().GetConstantKind().(*expr.Constant_BoolValue)
	if !ok || boolVal.BoolValue {
		return false
	}
	return comp.GetLoopStep().GetIdentExpr().GetName() == comp.GetAccuVar()
}

func containsCelBind(e *expr.Expr) bool {
	if e == nil {
		return false
	}
	switch k := e.GetExprKind().(type) {
	case *expr.Expr_SelectExpr:
		return containsCelBind(k.SelectExpr.GetOperand())
	case *expr.Expr_CallExpr:
		return containsCelBind(k.CallExpr.GetTarget()) || slices.ContainsFunc(k.CallExpr.GetArgs(), containsCelBind)
	case *expr.Expr_ListExpr:
		return slices.ContainsFunc(k.ListExpr.GetElements(), containsCelBind)
	case *expr.Expr_StructExpr:
		for _, entry := range k.StructExpr.GetEntries() {
			if containsCelBind(entry.GetMapKey()) || containsCelBind(entry.GetValue()) {
				return true
			}
		}
	case *expr.Expr_ComprehensionExpr:
		comp := k.ComprehensionExpr
		return isCelBind(comp) ||
			containsCelBind(comp.GetIterRange()) ||
			containsCelBind(comp.GetAccuInit()) ||
			containsCelBind(comp.GetLoopCondition()) ||
			containsCelBind(comp.GetLoopStep()) ||
			containsCelBind(comp.GetResult())
	}
	return false
}

type bindExpander struct {
	allocated int
	budget    int
}

func (b *bindExpander) charge(n int) error {
	b.allocated += n
	if b.allocated > b.budget {
		return fmt.Errorf("expanded AST exceeds %d nodes", b.budget)
	}
	return nil
}

func (b *bindExpander) expandSlice(items []*expr.Expr, bindings map[string]*expr.Expr) ([]*expr.Expr, error) {
	out := make([]*expr.Expr, len(items))
	for i, item := range items {
		var err error
		out[i], err = b.expand(item, bindings)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (b *bindExpander) expand(e *expr.Expr, bindings map[string]*expr.Expr) (*expr.Expr, error) {
	if e == nil {
		return nil, nil
	}

	if comp := e.GetComprehensionExpr(); isCelBind(comp) {
		initExpanded, err := b.expand(comp.GetAccuInit(), bindings)
		if err != nil {
			return nil, err
		}
		innerBindings := make(map[string]*expr.Expr, len(bindings)+1)
		maps.Copy(innerBindings, bindings)
		innerBindings[comp.GetAccuVar()] = initExpanded
		return b.expand(comp.GetResult(), innerBindings)
	}

	if k, ok := e.GetExprKind().(*expr.Expr_IdentExpr); ok {
		if bound, found := bindings[k.IdentExpr.GetName()]; found {
			return b.expand(bound, nil)
		}
	}

	if err := b.charge(1); err != nil {
		return nil, err
	}

	switch k := e.GetExprKind().(type) {
	case *expr.Expr_ConstExpr:
		return &expr.Expr{
			Id:       e.GetId(),
			ExprKind: &expr.Expr_ConstExpr{ConstExpr: k.ConstExpr},
		}, nil

	case *expr.Expr_IdentExpr:
		return &expr.Expr{
			Id: e.GetId(),
			ExprKind: &expr.Expr_IdentExpr{
				IdentExpr: &expr.Expr_Ident{Name: k.IdentExpr.GetName()},
			},
		}, nil

	case *expr.Expr_SelectExpr:
		operand, err := b.expand(k.SelectExpr.GetOperand(), bindings)
		if err != nil {
			return nil, err
		}
		return &expr.Expr{
			Id: e.GetId(),
			ExprKind: &expr.Expr_SelectExpr{
				SelectExpr: &expr.Expr_Select{
					Operand:  operand,
					Field:    k.SelectExpr.GetField(),
					TestOnly: k.SelectExpr.GetTestOnly(),
				},
			},
		}, nil

	case *expr.Expr_CallExpr:
		target, err := b.expand(k.CallExpr.GetTarget(), bindings)
		if err != nil {
			return nil, err
		}
		args, err := b.expandSlice(k.CallExpr.GetArgs(), bindings)
		if err != nil {
			return nil, err
		}
		return &expr.Expr{
			Id: e.GetId(),
			ExprKind: &expr.Expr_CallExpr{
				CallExpr: &expr.Expr_Call{
					Target:   target,
					Function: k.CallExpr.GetFunction(),
					Args:     args,
				},
			},
		}, nil

	case *expr.Expr_ListExpr:
		elems, err := b.expandSlice(k.ListExpr.GetElements(), bindings)
		if err != nil {
			return nil, err
		}
		return &expr.Expr{
			Id: e.GetId(),
			ExprKind: &expr.Expr_ListExpr{
				ListExpr: &expr.Expr_CreateList{
					Elements:        elems,
					OptionalIndices: slices.Clone(k.ListExpr.GetOptionalIndices()),
				},
			},
		}, nil

	case *expr.Expr_StructExpr:
		entries := make([]*expr.Expr_CreateStruct_Entry, len(k.StructExpr.GetEntries()))
		for i, entry := range k.StructExpr.GetEntries() {
			if err := b.charge(1); err != nil {
				return nil, err
			}
			val, err := b.expand(entry.GetValue(), bindings)
			if err != nil {
				return nil, err
			}
			clonedEntry := &expr.Expr_CreateStruct_Entry{
				Id:            entry.GetId(),
				Value:         val,
				OptionalEntry: entry.GetOptionalEntry(),
			}
			if entry.GetFieldKey() != "" {
				clonedEntry.KeyKind = &expr.Expr_CreateStruct_Entry_FieldKey{FieldKey: entry.GetFieldKey()}
			} else {
				mk, err := b.expand(entry.GetMapKey(), bindings)
				if err != nil {
					return nil, err
				}
				clonedEntry.KeyKind = &expr.Expr_CreateStruct_Entry_MapKey{MapKey: mk}
			}
			entries[i] = clonedEntry
		}
		return &expr.Expr{
			Id: e.GetId(),
			ExprKind: &expr.Expr_StructExpr{
				StructExpr: &expr.Expr_CreateStruct{
					MessageName: k.StructExpr.GetMessageName(),
					Entries:     entries,
				},
			},
		}, nil

	default: // *expr.Expr_ComprehensionExpr
		comp := e.GetComprehensionExpr()
		iterRange, err := b.expand(comp.GetIterRange(), bindings)
		if err != nil {
			return nil, err
		}
		accuInit, err := b.expand(comp.GetAccuInit(), bindings)
		if err != nil {
			return nil, err
		}
		innerBindings := maps.Clone(bindings)
		delete(innerBindings, comp.GetIterVar())
		delete(innerBindings, comp.GetIterVar2())
		delete(innerBindings, comp.GetAccuVar())

		parts, err := b.expandSlice([]*expr.Expr{
			comp.GetLoopCondition(),
			comp.GetLoopStep(),
			comp.GetResult(),
		}, innerBindings)
		if err != nil {
			return nil, err
		}
		return &expr.Expr{
			Id: e.GetId(),
			ExprKind: &expr.Expr_ComprehensionExpr{
				ComprehensionExpr: &expr.Expr_Comprehension{
					IterVar:       comp.GetIterVar(),
					IterVar2:      comp.GetIterVar2(),
					IterRange:     iterRange,
					AccuVar:       comp.GetAccuVar(),
					AccuInit:      accuInit,
					LoopCondition: parts[0],
					LoopStep:      parts[1],
					Result:        parts[2],
				},
			},
		}, nil
	}
}

type astIDAssigner struct {
	nextID       int64
	oldPositions map[int64]int32
	newPositions map[int64]int32
}

func (a *astIDAssigner) allocID(origID int64) int64 {
	a.nextID++
	if pos, ok := a.oldPositions[origID]; ok {
		a.newPositions[a.nextID] = pos
	}
	return a.nextID
}

func (a *astIDAssigner) assign(e *expr.Expr) {
	if e == nil {
		return
	}
	origID := e.GetId()
	switch k := e.GetExprKind().(type) {
	case *expr.Expr_SelectExpr:
		a.assign(k.SelectExpr.GetOperand())
		e.Id = a.allocID(origID)
	case *expr.Expr_CallExpr:
		a.assign(k.CallExpr.GetTarget())
		e.Id = a.allocID(origID)
		for _, arg := range k.CallExpr.GetArgs() {
			a.assign(arg)
		}
	case *expr.Expr_ListExpr:
		e.Id = a.allocID(origID)
		for _, el := range k.ListExpr.GetElements() {
			a.assign(el)
		}
	case *expr.Expr_StructExpr:
		e.Id = a.allocID(origID)
		for _, entry := range k.StructExpr.GetEntries() {
			entry.Id = a.allocID(entry.GetId())
			a.assign(entry.GetMapKey())
			a.assign(entry.GetValue())
		}
	case *expr.Expr_ComprehensionExpr:
		comp := k.ComprehensionExpr
		a.assign(comp.GetIterRange())
		a.assign(comp.GetAccuInit())
		a.assign(comp.GetLoopCondition())
		a.assign(comp.GetLoopStep())
		a.assign(comp.GetResult())
		e.Id = a.allocID(origID)
	default:
		e.Id = a.allocID(origID)
	}
}
