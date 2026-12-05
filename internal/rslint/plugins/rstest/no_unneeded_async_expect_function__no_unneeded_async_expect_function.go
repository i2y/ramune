package rstest

import (
	"slices"

	rstestUtils "github.com/i2y/ramune/internal/rslint/plugins/rstest/utils"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	shared "github.com/i2y/ramune/internal/rslint/utils/test_framework/rules"
)

var removeWrapperSuggestion = rule.RuleMessage{
	Id:          "suggestRemoveAsyncWrapper",
	Description: "Pass the awaited call to `expect()` directly",
}

// hasPromiseModifier reports whether the assertion goes through `resolves` or
// `rejects`, the only modifiers that make the wrapper redundant.
//
// `rejects` calls the wrapper itself, so writing the call inside an async
// function adds nothing, and `resolves` rejects a function outright with "You
// must provide a Promise to expect()". Every other chain keeps the function as
// the asserted value: `expect(async () => { await run() }).toBeInstanceOf(
// Function)` and `expect(async () => { await run() }).toThrow()` assert on the
// function object, and unwrapping them would assert on a promise instead.
func hasPromiseModifier(parsed *rstestUtils.ParsedRstestExpectCall) bool {
	return slices.Contains(parsed.Modifiers, "resolves") ||
		slices.Contains(parsed.Modifiers, "rejects")
}

func buildSuggestions(ctx rule.RuleContext, match shared.Match_no_unneeded_async_expect_function) []rule.RuleSuggestion {
	fix := shared.UnwrapFix(ctx, match)
	if fix == nil {
		return nil
	}
	return []rule.RuleSuggestion{{
		Message:  removeWrapperSuggestion,
		FixesArr: []rule.RuleFix{*fix},
	}}
}

var NoUnneededAsyncExpectFunctionRule = shared.NewRule_no_unneeded_async_expect_function(shared.Config_no_unneeded_async_expect_function{
	Name: "rstest/no-unneeded-async-expect-function",
	Prepare: func(ctx rule.RuleContext) shared.Runtime_no_unneeded_async_expect_function {
		analysis := rstestUtils.GetRstestCallAnalysis(ctx)
		return shared.Runtime_no_unneeded_async_expect_function{ParseExpect: func(node *ast.Node) *ast.Node {
			parsed := analysis.ParseExpectCall(node)
			if parsed == nil ||
				parsed.Reason != rstestUtils.RstestExpectParseReasonNone ||
				parsed.Head == nil ||
				// Only expect() and expect.soft() assert on the value handed to
				// them. expect.poll() takes a callback it retries, and combining
				// it with resolves or rejects throws, while expect.element()
				// asserts on a browser locator.
				(parsed.Entry != rstestUtils.RstestExpectEntryCall &&
					parsed.Entry != rstestUtils.RstestExpectEntrySoft) ||
				!hasPromiseModifier(parsed) {
				return nil
			}
			return parsed.Head
		}}
	},
	// The unwrap is reported as a suggestion rather than a fix: a call that
	// throws synchronously rejects the promise the wrapper returns, but throws
	// out of expect()'s argument list once the wrapper is gone, which turns a
	// passing assertion into a failing test. Whether the awaited call can do
	// that is not decidable from source alone.
	Report: func(ctx rule.RuleContext, match shared.Match_no_unneeded_async_expect_function) {
		ctx.ReportNodeWithDeferredSuggestions(
			match.Wrapper,
			shared.Message,
			func() []rule.RuleSuggestion { return buildSuggestions(ctx, match) },
		)
	},
})
