package unicornutil

import (
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

// IsStaticPrimitiveArgument reports whether an expression has a statically known
// primitive value whose numeric coercion cannot invoke user code.
func IsStaticPrimitiveArgument(evaluator *utils.StaticStringEvaluator, node *ast.Node) bool {
	if evaluator == nil || node == nil {
		return false
	}
	value, known := evaluator.EvalValue(node)
	if known {
		switch value.(type) {
		case string, bool, interface{ IsNaN() bool }:
			return true
		}
	}

	node = ast.SkipOuterExpressions(node, ast.OEKParentheses|ast.OEKAssertions)
	switch node.Kind {
	case ast.KindNullKeyword, ast.KindUndefinedKeyword, ast.KindVoidExpression:
		return true
	}
	return false
}
