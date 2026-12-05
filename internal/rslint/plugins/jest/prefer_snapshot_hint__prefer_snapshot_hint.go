package jest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/jest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferSnapshotHintRule = shared.NewRule_prefer_snapshot_hint(shared.Config_prefer_snapshot_hint{
	Name: "jest/prefer-snapshot-hint",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_snapshot_hint {
		analysis := utils.GetJestCallAnalysis(ctx)
		return shared.Runtime_prefer_snapshot_hint{
			RegistrationCallbacks: analysis.RegistrationCallbacks(),
			IsRegistration: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && (parsed.Kind == utils.JestFnTypeTest || parsed.Kind == utils.JestFnTypeDescribe)
			},
			Snapshots: func(node *ast.Node) []shared.Snapshot {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil || parsed.MatcherEntry == nil ||
					(parsed.Matcher != "toMatchSnapshot" && parsed.Matcher != "toThrowErrorMatchingSnapshot") {
					return nil
				}
				matcherCall := parsed.MatcherEntry.Call
				if matcherCall == nil || matcherCall != node {
					return nil
				}
				return []shared.Snapshot{{Matcher: parsed.MatcherEntry.Node, Args: matcherCall.Arguments(), Properties: parsed.Matcher == "toMatchSnapshot"}}
			},
		}
	},
})
