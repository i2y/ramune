package rules

import (
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
)

type ParsedCall_no_duplicate_hooks = testFramework.ParsedCall

type Runtime_no_duplicate_hooks struct {
	Parse func(*ast.Node) *ParsedCall_no_duplicate_hooks
}

type Config_no_duplicate_hooks struct {
	Name    string
	Prepare func(rule.RuleContext) Runtime_no_duplicate_hooks
}

func duplicateHookMessage(hook string) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "noDuplicateHook",
		Description: "Duplicate " + hook + " in describe block",
		Data:        map[string]string{"hook": hook},
	}
}

// NewRule owns the lexical describe stack and duplicate counting. Framework
// adapters supply only call provenance and semantic names.
func NewRule_no_duplicate_hooks(config Config_no_duplicate_hooks) rule.Rule {
	return rule.Rule{
		Name:   config.Name,
		Schema: rule.EmptyArraySchema,
		Run: func(ctx rule.RuleContext, _ []any) rule.RuleListeners {
			runtime := config.Prepare(ctx)
			hookContexts := []map[string]int{{}}
			enteredDescribes := map[*ast.Node]bool{}

			return rule.RuleListeners{
				ast.KindCallExpression: func(node *ast.Node) {
					parsed := runtime.Parse(node)
					if testFramework.IsCallOfKind(parsed, testFramework.FnKindDescribe) {
						enteredDescribes[node] = true
						hookContexts = append(hookContexts, map[string]int{})
						return
					}
					if !testFramework.IsCallOfKind(parsed, testFramework.FnKindHook) {
						return
					}

					current := hookContexts[len(hookContexts)-1]
					current[parsed.Name]++
					if current[parsed.Name] > 1 {
						ctx.ReportNode(node, duplicateHookMessage(parsed.Name))
					}
				},
				rule.ListenerOnExit(ast.KindCallExpression): func(node *ast.Node) {
					if !enteredDescribes[node] {
						return
					}
					delete(enteredDescribes, node)
					hookContexts = hookContexts[:len(hookContexts)-1]
				},
			}
		},
	}
}
