package react_plugin

import (
	_ "embed"

	"github.com/i2y/ramune/internal/rslint/plugins/react/reactutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
)

//go:embed state_in_constructor__state_in_constructor.schema.json
var schemaJSON_state_in_constructor []byte

var StateInConstructorRule = rule.Rule{
	Name:   "react/state-in-constructor",
	Schema: rule.NewSchema(schemaJSON_state_in_constructor),
	Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
		never := len(options) > 0 && options[0] == "never"
		pragma := reactutil.GetReactPragmaFromContext(ctx)
		inComponent := func(node *ast.Node) bool {
			component := reactutil.EnclosingClass(node)
			if component == nil {
				return false
			}
			return reactutil.ExtendsReactComponent(component, pragma) || reactutil.IsExplicitReactComponent(component)
		}

		if !never {
			return rule.RuleListeners{
				ast.KindPropertyDeclaration: func(node *ast.Node) {
					if !utils.IsPlainClassMember(node) || ast.HasStaticModifier(node) {
						return
					}
					name := node.Name()
					var staticName string
					if name != nil && name.Kind == ast.KindComputedPropertyName {
						staticName, _ = utils.GetStaticExpressionValue(utils.SkipAssertionsAndParens(name.AsComputedPropertyName().Expression))
					} else if name != nil {
						staticName, _ = utils.GetStaticPropertyName(name)
					}
					if staticName == "state" && inComponent(node) {
						ctx.ReportNode(node, rule.RuleMessage{
							Id:          "stateInitConstructor",
							Description: "State initialization should be in a constructor",
						})
					}
				},
			}
		}

		return rule.RuleListeners{
			ast.KindBinaryExpression: func(node *ast.Node) {
				assignment := node.AsBinaryExpression()
				if !ast.IsAssignmentOperator(assignment.OperatorToken.Kind) {
					return
				}
				left := utils.ESTreeRuntimeExpression(assignment.Left)
				if ast.IsOptionalChain(left) {
					return
				}
				object := utils.ESTreeRuntimeExpression(utils.AccessExpressionObject(left))
				name, _ := utils.AccessExpressionStaticName(left)
				if object == nil || object.Kind != ast.KindThisKeyword || name != "state" {
					return
				}
				constructor := ast.GetThisContainer(object, false, false)
				if ast.IsConstructorDeclaration(constructor) && !ast.HasStaticModifier(constructor) && inComponent(constructor) {
					ctx.ReportNode(node, rule.RuleMessage{
						Id:          "stateInitClassProp",
						Description: "State initialization should be in a class property",
					})
				}
			},
		}
	},
}
