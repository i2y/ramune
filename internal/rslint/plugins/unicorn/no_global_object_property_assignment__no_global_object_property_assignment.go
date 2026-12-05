package unicorn_plugin

import (
	"github.com/i2y/ramune/internal/rslint/plugins/unicorn/unicornutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

const messageID_no_global_object_property_assignment = "no-global-object-property-assignment"

var message_no_global_object_property_assignment = rule.RuleMessage{
	Id:          messageID_no_global_object_property_assignment,
	Description: "Do not assign properties on the global object.",
}

var globalObjectNames_no_global_object_property_assignment = map[string]struct{}{
	"global":     {},
	"globalThis": {},
	"self":       {},
	"window":     {},
}

var NoGlobalObjectPropertyAssignmentRule = rule.Rule{
	Name:   "unicorn/no-global-object-property-assignment",
	Schema: rule.EmptyArraySchema,
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		propertyNames := utils.NewStaticStringEvaluatorWithReferenceResolver(
			ctx.TypeChecker,
			ctx.SourceFile,
			ctx.Refs,
		)
		propertyNames.GlobalAccess = ctx.Globals.Access

		check := func(node *ast.Node) {
			object := utils.SkipAssertionsAndParens(utils.AccessExpressionObject(node))
			if !ast.IsIdentifier(object) {
				return
			}
			if _, ok := globalObjectNames_no_global_object_property_assignment[object.Text()]; !ok || !unicornutil.IsGlobalReference(ctx, object) {
				return
			}
			assignmentTarget := node
			for assignmentTarget.Parent != nil && utils.SkipAssertionsAndParens(assignmentTarget.Parent) == node {
				assignmentTarget = assignmentTarget.Parent
			}
			if !ast.IsAssignmentTarget(assignmentTarget) {
				return
			}
			knownStringKey := node.Kind == ast.KindElementAccessExpression &&
				ast.IsStringLiteralLike(node.AsElementAccessExpression().ArgumentExpression)
			if !knownStringKey && !propertyNames.HasStaticAccessExpressionKey(node) {
				return
			}

			ctx.ReportNode(node, message_no_global_object_property_assignment)
		}

		return rule.RuleListeners{
			ast.KindPropertyAccessExpression: check,
			ast.KindElementAccessExpression:  check,
		}
	},
}
