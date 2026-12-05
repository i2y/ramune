package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func isTodoTestCall(jestFn *utils.ParsedJestFnCall) bool {
	if jestFn == nil || jestFn.Kind != utils.JestFnTypeTest {
		return false
	}
	return len(jestFn.Members) > 0 && jestFn.Members[len(jestFn.Members)-1] == "todo"
}

var ExpectExpectRule = shared.NewRule_expect_expect(shared.Config_expect_expect{
	Name:                       "jest/expect-expect",
	DefaultAssertFunctionNames: []string{"expect"},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_expect_expect {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_expect_expect{
			ClassifyTest: func(node *ast.Node) shared.TestClassification {
				jestFn := analysis.ParseTestCall(node)
				if jestFn == nil {
					return shared.TestClassification{}
				}
				return shared.TestClassification{IsTest: true, IsTodo: isTodoTestCall(jestFn)}
			},
			ResolveNamedCallback: func(callNode *ast.Node) shared.NamedCallback {
				function, name := analysis.TestCallback(callNode)
				return shared.NamedCallback{
					DeclarationNode: function,
					Name:            name,
				}
			},
		}
	},
})
