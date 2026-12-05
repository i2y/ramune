package rstest

import (
	"github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var PreferSnapshotHintRule = shared.NewRule_prefer_snapshot_hint(shared.Config_prefer_snapshot_hint{
	Name:                   "rstest/prefer-snapshot-hint",
	AllowInterpolatedHints: true,
	Prepare: func(ctx rule.RuleContext) shared.Runtime_prefer_snapshot_hint {
		analysis := utils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_prefer_snapshot_hint{
			RegistrationCallbacks: analysis.RegistrationCallbacks(),
			IsRegistration: func(node *ast.Node) bool {
				parsed := analysis.ParseFnCall(node)
				return parsed != nil && (parsed.Kind == utils.RstestFnTypeTest || parsed.Kind == utils.RstestFnTypeDescribe)
			},
			Snapshots: func(node *ast.Node) []shared.Snapshot {
				parsed := analysis.ParseExpectCall(node)
				if parsed == nil || parsed.Head == nil ||
					parsed.Entry == utils.RstestExpectEntryPoll || parsed.Entry == utils.RstestExpectEntryElement {
					return nil
				}
				var snapshots []shared.Snapshot
				for _, matcher := range parsed.Matchers {
					if matcher.Negated || matcher.Entry.Call == nil ||
						(matcher.Name != "toMatchSnapshot" && matcher.Name != "matchSnapshot" && matcher.Name != "toThrowErrorMatchingSnapshot") {
						continue
					}
					snapshots = append(snapshots, shared.Snapshot{
						Matcher:    matcher.Entry.Node,
						Args:       matcher.Entry.Call.Arguments(),
						Properties: matcher.Name != "toThrowErrorMatchingSnapshot",
					})
				}
				return snapshots
			},
		}
	},
})
