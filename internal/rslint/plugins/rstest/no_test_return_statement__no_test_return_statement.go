package rstest

import (
	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

// Rstest awaits whatever a test callback returns and ignores a value that is
// not thenable, so a return statement never changes a test's outcome by
// itself. The message therefore states the convention without claiming the
// test is broken.
var NoTestReturnStatementRule = shared.NewRule_no_test_return_statement(shared.Config_no_test_return_statement{
	Name: "rstest/no-test-return-statement",
	Message: rule.RuleMessage{
		Id:          "noTestReturnStatement",
		Description: "Return statements are not allowed in tests",
	},
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_test_return_statement {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_test_return_statement{
			// The analysis resolves both `(name, fn, timeout)` and
			// `(name, options, fn)`, and follows a callback name to the local
			// function its binding always holds.
			TestCallback: func(node *ast.Node) *ast.Node {
				if node.Kind != ast.KindCallExpression {
					return nil
				}
				function, _ := analysis.TestCallback(node)
				return function
			},
		}
	},
})
