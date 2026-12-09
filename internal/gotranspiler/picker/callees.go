package picker

import (
	"fmt"

	"github.com/i2y/ramune/internal/tsgo/ast"
)

// Fixed-point callee extraction enforcement.
//
// The per-function body walker accepts a call to any top-level function
// because it cannot know yet whether that callee will itself be extracted.
// When it is not — its own body failed a gate — the emitted Go would call
// a function the compose step never emits, failing `go build`, or worse,
// resolve to nothing. This pass removes any extracted function or class
// that calls a non-extracted top-level function, iterating until the
// extracted set is stable: removing one caller can cascade into its own
// callers.

// EnforceExtractedCallees mutates candidates in place, un-extracting
// every function or class whose body references a top-level function
// that is not itself extracted. topLevelFuncs is the cross-file name
// set the picker used during extraction. Returns true when at least one
// candidate was un-extracted.
func EnforceExtractedCallees(candidates []Candidate, topLevelFuncs map[string]struct{}) bool {
	changedAny := false
	for {
		extracted := map[string]bool{}
		for _, c := range candidates {
			if c.Extracted && (c.Kind == KindFunction || c.Kind == KindClass) {
				extracted[c.Name] = true
			}
		}
		changed := false
		for i := range candidates {
			c := &candidates[i]
			if !c.Extracted || (c.Kind != KindFunction && c.Kind != KindClass) {
				continue
			}
			calls := collectBareCallees(c.Node, topLevelFuncs)
			bad := ""
			for name := range calls {
				if name == c.Name {
					continue // self-recursion is fine
				}
				if !extracted[name] {
					bad = name
					break
				}
			}
			if bad != "" {
				c.Extracted = false
				c.Reason = Reason{
					Code:   reasonBuiltinCall,
					Detail: fmt.Sprintf("callee `%s` is not extracted (it stays JavaScript); this function must stay JavaScript too so the emitted Go has no dangling reference", bad),
				}
				changed = true
				changedAny = true
			}
		}
		if !changed {
			return changedAny
		}
	}
}

// collectBareCallees walks the declaration body and returns the names of
// bare-identifier callees that resolve to a top-level function name.
// Property and method calls are irrelevant here: they resolve to
// builtins or instance methods, not top-level functions.
func collectBareCallees(decl *ast.Node, topLevelFuncs map[string]struct{}) map[string]struct{} {
	out := map[string]struct{}{}
	var walk func(n *ast.Node)
	walk = func(n *ast.Node) {
		if n == nil {
			return
		}
		if n.Kind == ast.KindCallExpression {
			ce := n.AsCallExpression()
			if ce.Expression != nil && ce.Expression.Kind == ast.KindIdentifier {
				name := ce.Expression.AsIdentifier().Text
				if _, ok := topLevelFuncs[name]; ok {
					out[name] = struct{}{}
				}
			}
		}
		n.ForEachChild(func(child *ast.Node) bool {
			walk(child)
			return false
		})
	}
	if decl != nil {
		walk(decl)
	}
	return out
}

// EnforceNoExtendedClasses mutates candidates in place, un-extracting any
// extracted class that a class in any of the given source files extends.
// super() in a JavaScript subclass would run the shim's constructor
// wrapper, which answers the native instance — an object without the
// subclass's additions, breaking the chain — and re-prototyping it onto
// the subclass is not sound either (the instance layout is fixed at
// construction). The picker sees every file through the composer's merge,
// so the scan is exact: any heritage clause naming the class keeps it
// JavaScript.
func EnforceNoExtendedClasses(candidates []Candidate, files []*ast.SourceFile) bool {
	extended := map[string]bool{}
	for _, sf := range files {
		if sf == nil {
			continue
		}
		for _, stmt := range sf.Statements.Nodes {
			if stmt.Kind != ast.KindClassDeclaration {
				continue
			}
			cd := stmt.AsClassDeclaration()
			if cd == nil || cd.HeritageClauses == nil {
				continue
			}
			for _, h := range cd.HeritageClauses.Nodes {
				hc := h.AsHeritageClause()
				if hc == nil || hc.Token != ast.KindExtendsKeyword {
					continue
				}
				for _, ty := range hc.Types.Nodes {
					e := ty.AsExpressionWithTypeArguments()
					if e == nil || e.Expression == nil {
						continue
					}
					if e.Expression.Kind == ast.KindIdentifier {
						extended[e.Expression.AsIdentifier().Text] = true
					}
				}
			}
		}
	}
	changed := false
	for i := range candidates {
		c := &candidates[i]
		if c.Extracted && c.Kind == KindClass && extended[c.Name] {
			c.Extracted = false
			c.Reason = Reason{
				Code:   reasonClassHeritage,
				Detail: "class `" + c.Name + "` is extended by another class in the program; super() would answer the native instance, which the subclass's methods do not exist on",
			}
			changed = true
		}
	}
	return changed
}
