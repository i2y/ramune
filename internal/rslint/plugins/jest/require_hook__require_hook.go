package jest

import (
	"strings"

	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

func isJestFnCall_require_hook(node *ast.Node, analysis *utils.JestCallAnalysis) bool {
	if analysis.ParseFnCall(node) != nil {
		return true
	}
	return strings.HasPrefix(testFramework.CalleeChainName(node), "jest.")
}

var RequireHookRule = shared.NewRule_require_hook(shared.Config_require_hook{
	Name: "jest/require-hook",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_require_hook {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_require_hook{
			IsFrameworkCall: func(call *ast.Node) bool {
				return isJestFnCall_require_hook(call, analysis)
			},
			IsDescribe: func(call *ast.Node) bool {
				parsed := analysis.ParseFnCall(call)
				return parsed != nil && parsed.Kind == utils.JestFnTypeDescribe
			},
		}
	},
})
