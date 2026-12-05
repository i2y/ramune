package rules

import (
	_ "embed"
	"fmt"
	"slices"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	testFramework "github.com/i2y/ramune/internal/rslint/utils/test_framework"
)

//go:embed no_hooks__no_hooks.schema.json
var schemaJSON_no_hooks []byte

type Runtime_no_hooks struct {
	Parse func(*ast.Node) *ParsedCall_no_hooks
	Skip  bool
}

type Config_no_hooks struct {
	Name             string
	RequiresTypeInfo bool
	Prepare          func(rule.RuleContext) Runtime_no_hooks
}

type Options_no_hooks struct {
	Allow []string
}

type ParsedCall_no_hooks = testFramework.ParsedCall

func buildUnexpectedHookMessage(hook string) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "unexpectedHook",
		Description: fmt.Sprintf("Unexpected '%s' hook", hook),
	}
}

func parseAllowList(raw any) []string {
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		name, ok := item.(string)
		if ok && testFramework.IsHookName(name) {
			out = append(out, name)
		}
	}
	return out
}

func parseOptions_no_hooks(options []any) Options_no_hooks {
	opts := Options_no_hooks{Allow: []string{}}
	if len(options) == 0 {
		return opts
	}

	optsMap, _ := options[0].(map[string]any)
	if raw, ok := optsMap["allow"]; ok {
		opts.Allow = parseAllowList(raw)
	}
	return opts
}

func NewRule_no_hooks(config Config_no_hooks) rule.Rule {
	return rule.Rule{
		Name:             config.Name,
		RequiresTypeInfo: config.RequiresTypeInfo,
		Schema:           rule.NewSchema(schemaJSON_no_hooks),
		Run: func(ctx rule.RuleContext, options []any) rule.RuleListeners {
			runtime := config.Prepare(ctx)
			if runtime.Skip {
				return rule.RuleListeners{}
			}
			opts := parseOptions_no_hooks(options)

			return rule.RuleListeners{
				ast.KindCallExpression: func(node *ast.Node) {
					parsed := runtime.Parse(node)
					if parsed == nil || parsed.Kind != testFramework.FnKindHook {
						return
					}
					if slices.Contains(opts.Allow, parsed.Name) {
						return
					}
					ctx.ReportNode(node, buildUnexpectedHookMessage(parsed.Name))
				},
			}
		},
	}
}
