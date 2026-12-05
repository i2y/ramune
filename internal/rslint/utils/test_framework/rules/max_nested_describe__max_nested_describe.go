package rules

import (
	_ "embed"
	"fmt"
	"strconv"

	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	internalUtils "github.com/i2y/ramune/internal/rslint/utils"
)

//go:embed max_nested_describe__max_nested_describe.schema.json
var schemaJSON_max_nested_describe []byte

const defaultMax_max_nested_describe = 5

type Runtime_max_nested_describe struct {
	IsDescribeCall func(*ast.Node) bool
	DescribeDepth  func(*ast.Node) int
	Skip           bool
}

type Config_max_nested_describe struct {
	Name    string
	Prepare func(rule.RuleContext) Runtime_max_nested_describe
}

type options_max_nested_describe struct {
	max int
}

type describeFrame_max_nested_describe struct {
	node  *ast.Node
	depth int
}

func parseOptions_max_nested_describe(rawOptions []any) options_max_nested_describe {
	opts := options_max_nested_describe{max: defaultMax_max_nested_describe}
	if len(rawOptions) == 0 {
		return opts
	}

	optsMap, _ := rawOptions[0].(map[string]any)
	if maxValue, ok := internalUtils.CoerceIntegral(optsMap["max"]); ok && maxValue >= 0 {
		opts.max = maxValue
	}
	return opts
}

func exceededMaxDepthMessage(depth, maxAllowed int) rule.RuleMessage {
	return rule.RuleMessage{
		Id:          "exceededMaxDepth",
		Description: fmt.Sprintf("Too many nested describe calls (%d) - maximum allowed is %d", depth, maxAllowed),
		Data: map[string]string{
			"depth": strconv.Itoa(depth),
			"max":   strconv.Itoa(maxAllowed),
		},
	}
}

// NewRule creates a maximum describe-depth rule for a test framework. The
// framework adapter owns call provenance and syntax; this engine owns the
// traversal stack so sibling calls cannot leak depth into one another.
func NewRule_max_nested_describe(config Config_max_nested_describe) rule.Rule {
	return rule.Rule{
		Name:   config.Name,
		Schema: rule.NewSchema(schemaJSON_max_nested_describe),
		Run: func(ctx rule.RuleContext, rawOptions []any) rule.RuleListeners {
			runtime := config.Prepare(ctx)
			if runtime.Skip || runtime.IsDescribeCall == nil {
				return rule.RuleListeners{}
			}
			opts := parseOptions_max_nested_describe(rawOptions)
			describes := make([]describeFrame_max_nested_describe, 0, defaultMax_max_nested_describe+1)

			return rule.RuleListeners{
				ast.KindCallExpression: func(node *ast.Node) {
					if !runtime.IsDescribeCall(node) {
						return
					}
					depth := 1
					if len(describes) > 0 {
						depth = describes[len(describes)-1].depth + 1
					}
					if runtime.DescribeDepth != nil {
						if semanticDepth := runtime.DescribeDepth(node); semanticDepth > depth {
							depth = semanticDepth
						}
					}
					describes = append(describes, describeFrame_max_nested_describe{node: node, depth: depth})
					if depth > opts.max {
						ctx.ReportNode(node, exceededMaxDepthMessage(depth, opts.max))
					}
				},
				rule.ListenerOnExit(ast.KindCallExpression): func(node *ast.Node) {
					last := len(describes) - 1
					if last >= 0 && describes[last].node == node {
						describes = describes[:last]
					}
				},
			}
		},
	}
}
