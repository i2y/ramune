package picker

import (
	"fmt"

	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/checker"
)

// IsFunctionExtractable classifies a FunctionDeclaration node.
//
// topLevelFuncs is the set of top-level function names in the same file,
// letting the body walker recognize self- and peer-calls instead of flagging
// them as free identifiers.
//
// Accepts:
//   - non-generic, non-generator (async is fine if the body stays within the
//     allowlist — sync-resolving Promise<T> returns are handled by the
//     emitter)
//   - every parameter is primitive / T[] / named interface / JSFunc callback
//   - return type is primitive, T[], void, or Promise<primitive>
//   - body uses only the allowlisted AST nodes (walked below)
//   - no closure capture beyond params/locals and same-file functions
//   - no parameter mutation
//   - calls only the built-in safelist (Math.*, Number.*, string/array
//     methods, same-file extractable functions, JSFunc params at call head)
func IsFunctionExtractable(node *ast.Node, ck *checker.Checker, reg *Registry) (bool, Reason) {
	if node == nil || node.Kind != ast.KindFunctionDeclaration {
		return false, Reason{Code: reasonUnhandledKind, Detail: "not a function declaration"}
	}
	fd := node.AsFunctionDeclaration()
	if fd == nil {
		return false, Reason{Code: reasonUnhandledKind, Detail: "nil function declaration"}
	}

	if fd.Name() == nil {
		return false, Reason{Code: reasonUnnamed, Detail: "function has no name"}
	}
	if fd.TypeParameters != nil && len(fd.TypeParameters.Nodes) > 0 {
		return false, Reason{Code: reasonGenericFunc, Detail: "function has type parameters (try: define non-generic specialisations for the concrete types you call this with)"}
	}
	if fd.AsteriskToken != nil {
		return false, Reason{Code: reasonGeneratorFunc, Detail: "generator function"}
	}
	// `async` itself is fine - the body walker still rejects `await` and
	// `yield`, so what's left is sync-resolving Promise<T> functions like
	// `async function add(a, b): Promise<number> { return a + b }`. The
	// emitter wraps the body in promise.New[T].
	if fd.Body == nil {
		return false, Reason{Code: reasonMissingBody, Detail: "ambient/overload declaration"}
	}

	paramNames, jsFuncParams, reason := checkCallableSignature(ck, node, fd.Parameters, "")
	if reason != nil {
		return false, *reason
	}

	if reg != nil {
		if infos := collectParamInfo(ck, node, fd.Parameters); infos != nil {
			if reg.ParamInfos == nil {
				reg.ParamInfos = map[string][]ParamInfo{}
			}
			reg.ParamInfos[fd.Name().AsIdentifier().Text] = infos
		}
	}

	ctx := &bodyCtx{
		ck:               ck,
		paramNames:       paramNames,
		jsFuncParamNames: jsFuncParams,
		topLevelFuncs:    reg.Funcs,
		topLevelConsts:   reg.Consts,
		staticMethods:    reg.Statics,
		localNames:       map[string]bool{},
		inAsync:          ast.HasSyntacticModifier(node, ast.ModifierFlagsAsync),
	}
	if r := checkBody(fd.Body, ctx); r != nil {
		return false, *r
	}

	return true, Reason{}
}

// checkCallableSignature validates a FunctionDeclaration / MethodDeclaration /
// ConstructorDeclaration's call signature: no rest, no default/optional
// parameters, every parameter type and the return type must be extractable.
// Returns (paramNames, jsFuncParamNames) — the latter is the subset of
// paramNames whose TS type is a callable accepted by isJSFuncParamType.
//
// label is prefixed to error details so callers can distinguish a free
// function ("") from a method ("method `foo` ").
//
// Rationale for the per-parameter Initializer/QuestionToken guard: default
// and optional parameters silently widen the JS-callable arity without the
// emitter generating any compensating Go logic. JS callers invoking f()
// against an extracted `func F(x float64)` get a missing-arg error from the
// bridge. Reject up front rather than ship a latent bug.
func checkCallableSignature(ck *checker.Checker, node *ast.Node, params *ast.ParameterList, label string) (map[string]bool, map[string]bool, *Reason) {
	fnType := ck.GetTypeAtLocation(node)
	if fnType == nil {
		return nil, nil, &Reason{Code: reasonEmptyReturn, Detail: label + "type checker returned nil"}
	}
	sigs := ck.GetSignaturesOfType(fnType, checker.SignatureKindCall)
	if len(sigs) == 0 {
		return nil, nil, &Reason{Code: reasonEmptyReturn, Detail: label + "no call signature"}
	}
	sig := sigs[0]
	if ck.HasEffectiveRestParameter(sig) {
		return nil, nil, &Reason{Code: reasonRestParam, Detail: label + "rest parameter not supported (try: take a typed array `xs: T[]` and have callers pass `[...args]`)"}
	}
	if params != nil {
		for _, p := range params.Nodes {
			pd := p.AsParameterDeclaration()
			if pd == nil {
				continue
			}
			if pd.Initializer != nil {
				// Default-valued params widen JS-callable arity without
				// a corresponding Go default — emitting `f(a, b)` silently
				// changes runtime semantics. Suggest the body-side
				// alternative the picker can already extract.
				return nil, nil, &Reason{Code: reasonUnhandledKind, Detail: label + "default parameter value not supported (use `b ?? <default>` in the body with a nullable param instead)"}
			}
			// `b?: T` is accepted: tsgo widens the symbol's type to `T |
			// undefined`, which lowers via typemapper.go's nullable path
			// to `*T`. JS callers passing `undefined` (or omitting the
			// arg) bridge to a Go `nil` *T — the body walker dereferences
			// where the program actually reads `b`, and `b ?? default` /
			// `b === undefined` paths use the existing nullable emit.
		}
	}
	paramNames := map[string]bool{}
	jsFuncParams := map[string]bool{}
	for i, paramSym := range sig.Parameters() {
		if paramSym == nil {
			continue
		}
		paramNames[paramSym.Name] = true
		pt := ck.GetTypeOfSymbol(paramSym)
		if r := isBridgeableType(ck, pt); r != nil {
			// Callable params fall back to the *ramune.JSFunc bridge; the
			// walker enforces call-head-only use via jsFuncParamNames.
			if jr := isJSFuncParamType(ck, pt); jr == nil {
				jsFuncParams[paramSym.Name] = true
				continue
			}
			return nil, nil, &Reason{Code: r.Code, Detail: fmt.Sprintf("%sparam %d (%s): %s", label, i, paramSym.Name, r.Detail)}
		}
	}
	if r := isExtractableReturnType(ck, ck.GetReturnTypeOfSignature(sig)); r != nil {
		return nil, nil, &Reason{Code: r.Code, Detail: label + "return: " + r.Detail}
	}
	retType := ck.GetReturnTypeOfSignature(sig)
	effRet := retType
	if retType != nil && retType.Flags()&checker.TypeFlagsObject != 0 {
		if inner := ck.GetPromisedTypeOfPromise(retType); inner != nil {
			// Promise<T> returns bridge as a real Promise; the object's own
			// shape never crosses. Bridgeability applies to the inner type.
			effRet = inner
		}
	}
	if r := isBridgeableType(ck, effRet); r != nil {
		return nil, nil, &Reason{Code: r.Code, Detail: label + "return: " + r.Detail}
	}
	if r := rejectObjectReturnType(ck, effRet); r != nil {
		return nil, nil, r
	}
	return paramNames, jsFuncParams, nil
}

// bodyCtx carries state threaded through the body walker.
type bodyCtx struct {
	ck             *checker.Checker
	paramNames     map[string]bool     // function parameters - readable, not writable
	topLevelFuncs  map[string]struct{} // same-file top-level functions - callable
	topLevelConsts map[string]struct{} // same-file extractable consts - readable
	localNames     map[string]bool     // locals declared in this body (let/const/var) - readable AND writable
	inAsync        bool                // function is `async` - permits `await` on Promise<T>
	// jsFuncParamNames is the subset of paramNames whose declared TS type is
	// a callable accepted by isJSFuncParamType. The emitter lowers these to
	// `*ramune.JSFunc`. The walker allows a reference only in call-head
	// position (checkBareCallee); other uses (value operand, assignment RHS,
	// argument to another call) would require materialising a JS function
	// back into a new *JSFunc, which the bridge doesn't support.
	jsFuncParamNames map[string]bool
	// Class-method / constructor context. When inMethod is true, `this` is
	// permitted and `this.<field>` / `this.<method>` resolve against these
	// maps. Constructor bodies enforce the `this.<field> = <expr>` shape
	// syntactically (checkConstructorStatement), so no separate flag needed.
	inMethod    bool
	thisFields  map[string]bool
	thisMethods map[string]bool
	// staticMethods is a className→methodName registry of accepted static
	// methods across already-processed classes in this Pick pass. Lets
	// `Util.double(x)` resolve to a known function symbol — the emitter
	// renders these as package-level `func ClassName_MethodName(...)`.
	staticMethods map[string]map[string]bool
	// freshArrayLocals is the subset of localNames whose initializer is a
	// (possibly wrapped) array literal — i.e. the slice header was minted
	// inside this function and cannot alias a caller-owned array. Mutating
	// methods (push) accept these receivers; aliased locals like `const a
	// = paramArr` reject because Go's `append` only sees the local's slice
	// header, so JS-style "mutation visible to caller" semantics break
	// silently when the underlying array reallocates.
	freshArrayLocals map[string]bool
	// provenIndexes records loop-variable → array-name pairs for the
	// canonical `for (let i = 0; i < arr.length; i++)` shape, the one
	// pattern in which an element read is provably in range. Registered
	// per enclosing for statement; a write to the loop variable or the
	// array inside the body invalidates the proof, so it is not
	// registered at all in that case.
	provenIndexes map[string]string
}

// checkBody walks a block/statement subtree and returns a non-nil Reason if
// any node violates the allowlist. It mutates ctx.localNames as it
// encounters VariableDeclarations.
func checkBody(node *ast.Node, ctx *bodyCtx) *Reason {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case ast.KindBlock:
		blk := node.AsBlock()
		if blk == nil || blk.Statements == nil {
			return nil
		}
		for _, s := range blk.Statements.Nodes {
			if r := checkBody(s, ctx); r != nil {
				return r
			}
		}
		return nil

	case ast.KindVariableStatement:
		vs := node.AsVariableStatement()
		if vs == nil || vs.DeclarationList == nil {
			return nil
		}
		return checkBody(vs.DeclarationList, ctx)

	case ast.KindVariableDeclarationList:
		// Used by `for (let i = 0; ...)` initializers and plain var statements.
		decls := node.AsVariableDeclarationList()
		if decls == nil || decls.Declarations == nil {
			return nil
		}
		for _, d := range decls.Declarations.Nodes {
			if r := checkVarDecl(d, ctx); r != nil {
				return r
			}
		}
		return nil

	case ast.KindExpressionStatement:
		es := node.AsExpressionStatement()
		if es == nil {
			return nil
		}
		return checkExpr(es.Expression, ctx)

	case ast.KindReturnStatement:
		rs := node.AsReturnStatement()
		if rs == nil || rs.Expression == nil {
			return nil
		}
		return checkExpr(rs.Expression, ctx)

	case ast.KindIfStatement:
		is := node.AsIfStatement()
		if is == nil {
			return nil
		}
		if r := requireBoolCondition(is.Expression, ctx); r != nil {
			return r
		}
		if r := checkBody(is.ThenStatement, ctx); r != nil {
			return r
		}
		if is.ElseStatement != nil {
			if r := checkBody(is.ElseStatement, ctx); r != nil {
				return r
			}
		}
		return nil

	case ast.KindForStatement:
		fs := node.AsForStatement()
		if fs == nil {
			return nil
		}
		if fs.Initializer != nil {
			if r := checkBody(fs.Initializer, ctx); r != nil {
				return r
			}
		}
		if fs.Condition != nil {
			if r := requireBoolCondition(fs.Condition, ctx); r != nil {
				return r
			}
		}
		if fs.Incrementor != nil {
			if r := checkExpr(fs.Incrementor, ctx); r != nil {
				return r
			}
		}
		loopVar, arrName := canonicalIndexLoop(fs)
		if loopVar != "" && !bodyWritesTo(fs.Statement, loopVar) && !bodyWritesTo(fs.Statement, arrName) {
			if ctx.provenIndexes == nil {
				ctx.provenIndexes = map[string]string{}
			}
			prev, had := ctx.provenIndexes[loopVar]
			ctx.provenIndexes[loopVar] = arrName
			r := checkBody(fs.Statement, ctx)
			if had {
				ctx.provenIndexes[loopVar] = prev
			} else {
				delete(ctx.provenIndexes, loopVar)
			}
			return r
		}
		return checkBody(fs.Statement, ctx)

	case ast.KindWhileStatement:
		ws := node.AsWhileStatement()
		if ws == nil {
			return nil
		}
		if r := requireBoolCondition(ws.Expression, ctx); r != nil {
			return r
		}
		return checkBody(ws.Statement, ctx)

	case ast.KindDoStatement:
		ds := node.AsDoStatement()
		if ds == nil {
			return nil
		}
		if r := checkBody(ds.Statement, ctx); r != nil {
			return r
		}
		return requireBoolCondition(ds.Expression, ctx)

	case ast.KindBreakStatement:
		// AsBreakStatement / AsContinueStatement are *not* nil-safe across
		// kinds — they unconditionally type-assert nodeData. Dispatch by
		// Kind first so a `break` inside an extractable function doesn't
		// crash the picker on the subsequent AsContinueStatement call.
		if bs := node.AsBreakStatement(); bs != nil && bs.Label != nil {
			return &Reason{Code: reasonLabeledStmt, Detail: "labeled break"}
		}
		return nil
	case ast.KindContinueStatement:
		if cs := node.AsContinueStatement(); cs != nil && cs.Label != nil {
			return &Reason{Code: reasonLabeledStmt, Detail: "labeled continue"}
		}
		return nil
	case ast.KindEmptyStatement:
		return nil

	case ast.KindVariableDeclaration:
		return checkVarDecl(node, ctx)

	case ast.KindLabeledStatement:
		return &Reason{Code: reasonLabeledStmt, Detail: "labeled statement"}
	case ast.KindTryStatement:
		return &Reason{Code: reasonTry, Detail: "try/catch not supported"}
	case ast.KindThrowStatement:
		return &Reason{Code: reasonThrow, Detail: "throw not supported"}
	case ast.KindSwitchStatement:
		return checkSwitchStatement(node, ctx)
	case ast.KindForOfStatement:
		return checkForOfStatement(node, ctx)
	case ast.KindForInStatement,
		ast.KindWithStatement, ast.KindDebuggerStatement:
		return &Reason{Code: reasonUnhandledKind, Detail: fmt.Sprintf("statement kind %v not supported", node.Kind)}
	}
	return checkExpr(node, ctx)
}

func checkVarDecl(node *ast.Node, ctx *bodyCtx) *Reason {
	vd := node.AsVariableDeclaration()
	if vd == nil || vd.Name() == nil {
		return nil
	}
	if vd.Name().Kind != ast.KindIdentifier {
		return &Reason{Code: reasonUnhandledKind, Detail: "destructuring binding not supported"}
	}
	name := vd.Name().AsIdentifier().Text
	// Register as local even if the initializer fails - the whole function is
	// rejected anyway, and this keeps the walker from misclassifying later refs
	// as captures.
	ctx.localNames[name] = true
	if isFreshArrayLiteral(vd.Initializer) {
		if ctx.freshArrayLocals == nil {
			ctx.freshArrayLocals = map[string]bool{}
		}
		ctx.freshArrayLocals[name] = true
	}

	if ctx.ck != nil {
		if t := ctx.ck.GetTypeAtLocation(vd.Name()); t != nil {
			if r := isExtractableType(ctx.ck, t); r != nil {
				return &Reason{Code: r.Code, Detail: "local `" + name + "`: " + r.Detail}
			}
		}
	}
	if vd.Initializer != nil {
		return checkExpr(vd.Initializer, ctx)
	}
	return nil
}

// isFreshArrayLiteral reports whether init is an array literal, possibly
// wrapped in `()` / `as` / `satisfies` / type assertion. Marker for the
// receiver-of-push gate: a freshly-minted slice cannot alias a caller-owned
// array, so mutating methods are sound.
func isFreshArrayLiteral(init *ast.Node) bool {
	if init == nil {
		return false
	}
	inner := ast.SkipOuterExpressions(init, ast.OEKParentheses|ast.OEKTypeAssertions|ast.OEKSatisfies)
	return inner != nil && inner.Kind == ast.KindArrayLiteralExpression
}

// checkExpr classifies an expression node. Returns nil on accept, a Reason on
// reject.
func checkExpr(node *ast.Node, ctx *bodyCtx) *Reason {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case ast.KindNumericLiteral, ast.KindTrueKeyword, ast.KindFalseKeyword, ast.KindNullKeyword:
		return nil

	case ast.KindStringLiteral:
		if hasLoneSurrogateBytes(node.AsStringLiteral().Text) {
			return &Reason{Code: reasonLoneSurrogate, Detail: "string literal contains a lone surrogate, which has no lossless Go representation"}
		}
		return nil

	case ast.KindNoSubstitutionTemplateLiteral:
		if hasLoneSurrogateBytes(node.AsNoSubstitutionTemplateLiteral().Text) {
			return &Reason{Code: reasonLoneSurrogate, Detail: "template literal contains a lone surrogate, which has no lossless Go representation"}
		}
		return nil

	case ast.KindIdentifier:
		return checkIdentifierRef(node, ctx)

	case ast.KindThisKeyword:
		if ctx.inMethod {
			return nil
		}
		return &Reason{Code: reasonThis, Detail: "`this` not allowed outside methods"}

	case ast.KindParenthesizedExpression:
		return checkExpr(node.AsParenthesizedExpression().Expression, ctx)

	case ast.KindAsExpression:
		// `x as any` would widen the inner expression to `any` invisibly to
		// the rest of the walker, then the emitter forces a `.(float64)` (or
		// similar) type assertion that fails on the static-typed operand.
		// Delegate to isExtractableType so we also catch as-bigint/as-union/
		// as-symbol with their precise reason codes.
		ae := node.AsAsExpression()
		if ctx.ck != nil && ae.Type != nil {
			if r := isExtractableType(ctx.ck, ctx.ck.GetTypeAtLocation(ae.Type)); r != nil {
				return &Reason{Code: r.Code, Detail: "as-cast target: " + r.Detail}
			}
		}
		return checkExpr(ae.Expression, ctx)

	case ast.KindNonNullExpression:
		return checkExpr(node.AsNonNullExpression().Expression, ctx)

	case ast.KindPrefixUnaryExpression:
		pu := node.AsPrefixUnaryExpression()
		switch pu.Operator {
		case ast.KindExclamationToken:
			// Same reason as logical && / ||: emitted Go's `!` requires bool.
			return requireBoolOperand(pu.Operand, ctx, "logical not")
		case ast.KindTildeToken:
			if isNumberLikeNode(ctx.ck, pu.Operand) {
				return &Reason{Code: reasonForbiddenOp, Detail: "bitwise NOT on number returns int in emitted Go"}
			}
			return checkExpr(pu.Operand, ctx)
		case ast.KindPlusToken, ast.KindMinusToken:
			// Emitter drops unary +/- so a non-numeric operand would leak through
			// (`return s` with a float64 return type). Require numeric operand.
			return checkExprWithType(pu.Operand, ctx, isNumberLikeType, Reason{Code: reasonObjectType, Detail: "unary +/- requires numeric operand"})
		case ast.KindPlusPlusToken, ast.KindMinusMinusToken:
			if r := rejectParamMutation(pu.Operand, ctx); r != nil {
				return r
			}
			return checkExpr(pu.Operand, ctx)
		default:
			return &Reason{Code: reasonForbiddenOp, Detail: fmt.Sprintf("prefix op %v", pu.Operator)}
		}

	case ast.KindPostfixUnaryExpression:
		pu := node.AsPostfixUnaryExpression()
		switch pu.Operator {
		case ast.KindPlusPlusToken, ast.KindMinusMinusToken:
			if r := rejectParamMutation(pu.Operand, ctx); r != nil {
				return r
			}
			return checkExpr(pu.Operand, ctx)
		default:
			return &Reason{Code: reasonForbiddenOp, Detail: fmt.Sprintf("postfix op %v", pu.Operator)}
		}

	case ast.KindBinaryExpression:
		return checkBinaryExpr(node, ctx)

	case ast.KindConditionalExpression:
		ce := node.AsConditionalExpression()
		if r := requireBoolCondition(ce.Condition, ctx); r != nil {
			return r
		}
		if r := checkExpr(ce.WhenTrue, ctx); r != nil {
			return r
		}
		return checkExpr(ce.WhenFalse, ctx)

	case ast.KindCallExpression:
		return checkCallExpr(node, ctx)

	case ast.KindYieldExpression:
		return &Reason{Code: reasonYield, Detail: "yield"}
	case ast.KindAwaitExpression:
		return checkAwaitExpr(node, ctx)
	case ast.KindArrowFunction, ast.KindFunctionExpression, ast.KindClassExpression:
		return &Reason{Code: reasonFuncLiteral, Detail: "inline function/class literal (try: hoist the body into a top-level `function` and pass it by name)"}
	case ast.KindRegularExpressionLiteral:
		return &Reason{Code: reasonRegex, Detail: "regex literal"}
	case ast.KindSpreadElement:
		return &Reason{Code: reasonSpread, Detail: "spread"}
	case ast.KindTemplateExpression:
		return checkTemplateExpression(node, ctx)
	case ast.KindTaggedTemplateExpression:
		return &Reason{Code: reasonUnhandledKind, Detail: "tagged template not supported"}
	case ast.KindPropertyAccessExpression:
		return checkPropertyAccess(node, ctx)
	case ast.KindElementAccessExpression:
		return checkElementAccess(node, ctx)
	case ast.KindNewExpression:
		if r := checkNewMapOrSetExpression(node, ctx); r == nil {
			return nil
		}
		return &Reason{Code: reasonUnhandledKind, Detail: "new expression not supported (only `new Map<K, V>()` and `new Set<T>()` are accepted today)"}
	case ast.KindArrayLiteralExpression:
		return checkArrayLiteral(node, ctx)
	case ast.KindObjectLiteralExpression:
		return &Reason{Code: reasonUnhandledKind, Detail: "object literal not supported"}
	case ast.KindTypeOfExpression:
		return &Reason{Code: reasonUnhandledKind, Detail: "typeof not supported"}
	case ast.KindDeleteExpression, ast.KindVoidExpression:
		return &Reason{Code: reasonUnhandledKind, Detail: "delete/void expression"}
	}

	return &Reason{Code: reasonUnhandledKind, Detail: fmt.Sprintf("expression kind %v not supported", node.Kind)}
}

// checkIdentifierRef rejects free identifiers: anything not a parameter, a
// local, or another extractable top-level function in the same file. A
// JSFunc-param identifier reached here is always a value-use (call-head
// position is routed through checkBareCallee, which short-circuits before
// this walker sees the identifier) — reject so the emitter doesn't have to
// synthesize a callable value out of a *ramune.JSFunc.
func checkIdentifierRef(node *ast.Node, ctx *bodyCtx) *Reason {
	name := node.AsIdentifier().Text
	if name == "" || name == "undefined" {
		return nil
	}
	if ctx.jsFuncParamNames[name] {
		return &Reason{Code: reasonDynamicCallee, Detail: "callback param `" + name + "` may only appear in call-head position"}
	}
	if ctx.paramNames[name] || ctx.localNames[name] {
		return nil
	}
	if _, ok := ctx.topLevelFuncs[name]; ok {
		return nil
	}
	if _, ok := ctx.topLevelConsts[name]; ok {
		return nil
	}
	return &Reason{Code: reasonClosureCapture, Detail: "free identifier `" + name + "`"}
}

// checkBinaryExpr validates operator + both operands, with assignment
// targeting param-mutation detection.
func checkBinaryExpr(node *ast.Node, ctx *bodyCtx) *Reason {
	be := node.AsBinaryExpression()
	op := be.OperatorToken.Kind
	switch op {
	case ast.KindPlusToken, ast.KindMinusToken, ast.KindAsteriskToken, ast.KindAsteriskAsteriskToken,
		ast.KindSlashToken, ast.KindPercentToken,
		ast.KindLessThanToken, ast.KindLessThanEqualsToken,
		ast.KindGreaterThanToken, ast.KindGreaterThanEqualsToken,
		ast.KindEqualsEqualsEqualsToken, ast.KindExclamationEqualsEqualsToken,
		ast.KindQuestionQuestionToken:
		// arithmetic, comparison, nullish coalescing - safe on primitives

	case ast.KindAmpersandAmpersandToken, ast.KindBarBarToken:
		// JS short-circuit returns the last/first operand value; preserving
		// that under static typing requires both sides bool. Otherwise the
		// emitter would need jsrt.ToBool wrapping (ramune dep) or the Go
		// `&&`/`||` would be a type error on float64 / string operands.
		if r := requireBoolOperand(be.Left, ctx, "logical operator"); r != nil {
			return r
		}
		if r := requireBoolOperand(be.Right, ctx, "logical operator"); r != nil {
			return r
		}

	case ast.KindAmpersandToken, ast.KindBarToken, ast.KindCaretToken,
		ast.KindLessThanLessThanToken, ast.KindGreaterThanGreaterThanToken,
		ast.KindGreaterThanGreaterThanGreaterThanToken:
		// Bitwise ops produce `int` in the emitted Go (`int(n) & 1`), which
		// the surrounding float64 context cannot consume without a back-cast
		// the emitter doesn't currently insert. Pure-bool bitwise is fine
		// (rare in practice); reject the float case.
		if isNumberLikeNode(ctx.ck, be.Left) || isNumberLikeNode(ctx.ck, be.Right) {
			return &Reason{Code: reasonForbiddenOp, Detail: "bitwise op on number returns int in emitted Go but float64 was expected"}
		}

	case ast.KindEqualsEqualsToken, ast.KindExclamationEqualsToken:
		return &Reason{Code: reasonForbiddenOp, Detail: "== and != (use === / !==)"}

	case ast.KindEqualsToken,
		ast.KindPlusEqualsToken, ast.KindMinusEqualsToken,
		ast.KindAsteriskEqualsToken, ast.KindSlashEqualsToken, ast.KindPercentEqualsToken,
		ast.KindAmpersandEqualsToken, ast.KindBarEqualsToken, ast.KindCaretEqualsToken,
		ast.KindLessThanLessThanEqualsToken, ast.KindGreaterThanGreaterThanEqualsToken,
		ast.KindGreaterThanGreaterThanGreaterThanEqualsToken,
		ast.KindAsteriskAsteriskEqualsToken,
		ast.KindAmpersandAmpersandEqualsToken, ast.KindBarBarEqualsToken, ast.KindQuestionQuestionEqualsToken:
		if r := rejectParamMutation(be.Left, ctx); r != nil {
			return r
		}

	case ast.KindInstanceOfKeyword, ast.KindInKeyword, ast.KindCommaToken:
		return &Reason{Code: reasonForbiddenOp, Detail: fmt.Sprintf("operator %v", op)}

	default:
		return &Reason{Code: reasonForbiddenOp, Detail: fmt.Sprintf("operator %v", op)}
	}
	if r := checkExpr(be.Left, ctx); r != nil {
		return r
	}
	return checkExpr(be.Right, ctx)
}

// mathSafeConstants lists `Math.<name>` numeric constants the emitter maps
// to Go (`math.Pi`, `math.E`). Adding here requires emitMathAccess at
// expr.go:1783 to handle the matching Go symbol.
var mathSafeConstants = map[string]bool{
	"PI": true, "E": true,
}

// numberSafeConstants lists `Number.<name>` numeric constants the emitter
// maps to Go literals or math package calls. Adding here requires
// emitNumberAccess in expr.go to handle the matching Go symbol.
var numberSafeConstants = map[string]bool{
	"MAX_VALUE": true, "MIN_VALUE": true,
	"MAX_SAFE_INTEGER": true, "MIN_SAFE_INTEGER": true,
	"EPSILON":           true,
	"POSITIVE_INFINITY": true, "NEGATIVE_INFINITY": true,
	"NaN": true,
}

// numberSafeMethods lists `Number.<method>` static calls the emitter lowers
// to pure-primitive Go. `parseInt` is excluded for the same reason as the
// global parseInt: the emitter would return `(int, error)`.
var numberSafeMethods = map[string]bool{
	"isNaN": true, "isFinite": true,
	"isInteger": true, "isSafeInteger": true,
	"parseFloat": true,
}

// checkPropertyAccess accepts the Math numeric constants, `.length` on
// arrays/strings, and named-interface field access (`r.width`).
func checkPropertyAccess(node *ast.Node, ctx *bodyCtx) *Reason {
	pa := node.AsPropertyAccessExpression()
	if pa == nil || pa.Name() == nil || pa.Name().Kind != ast.KindIdentifier {
		return &Reason{Code: reasonUnhandledKind, Detail: "property access not supported"}
	}
	propName := pa.Name().AsIdentifier().Text

	// `this.<field>` or `this.<method>` reference inside a class method.
	// Field is readable AND writable (constructor / method); method refs must
	// sit in call head position — that's enforced by checkCallExpr, which
	// short-circuits before reaching here.
	if ctx.inMethod && pa.Expression != nil && pa.Expression.Kind == ast.KindThisKeyword {
		if ctx.thisFields[propName] {
			return nil
		}
		if ctx.thisMethods[propName] {
			return nil
		}
		return &Reason{Code: reasonUnhandledKind, Detail: "`this." + propName + "` references unknown field/method"}
	}

	if pa.Expression.Kind == ast.KindIdentifier {
		recv := pa.Expression.AsIdentifier().Text
		if !ctx.paramNames[recv] && !ctx.localNames[recv] {
			if r, handled := checkNamespacedConstant(recv, propName, "Math", mathSafeConstants); handled {
				return r
			}
			if r, handled := checkNamespacedConstant(recv, propName, "Number", numberSafeConstants); handled {
				return r
			}
		}
	}

	if propName == "length" {
		return rejectNonLengthableReceiver(pa.Expression, ctx)
	}

	// `m.size` on a Map<K, V> or Set<T> — emit lowers to `len(m)`.
	// Limited to the typed-collection case so the same identifier on a
	// non-Map/Set receiver still goes through the named-interface
	// field gate below.
	if propName == "size" && ctx.ck != nil {
		t := ctx.ck.GetTypeAtLocation(pa.Expression)
		if k, v := mapKeyValueType(ctx.ck, t); k != nil && v != nil {
			return checkExpr(pa.Expression, ctx)
		}
		if setElementType(ctx.ck, t) != nil {
			return checkExpr(pa.Expression, ctx)
		}
	}

	// Named-interface field access: receiver type must be an extractable
	// object (named, all-primitive props). The picker accepting `r: Rect`
	// at the param gate doesn't help by itself - the body walker still
	// needs to admit `r.width` and reject `obj.foo` on anonymous inline
	// types (which the emitter would lower via jsrt.Obj reflection).
	return checkReceiverType(pa.Expression, ctx, func(t *checker.Type) bool {
		return isExtractableObjectType(ctx.ck, t)
	}, "a named-interface field receiver")
}

// checkElementAccess accepts `arrayVar[i]` only when the read is provably
// in range: the index is the loop variable of an enclosing canonical
// `for (let i = 0; i < arrayVar.length; i++)` loop over the same array,
// with no writes to either inside the loop body. JavaScript's
// out-of-range read yields undefined, which has no exact representation
// in the typed Go lowering, and a fractional index would silently
// truncate — so anything outside the proven pattern stays JavaScript.
func checkElementAccess(node *ast.Node, ctx *bodyCtx) *Reason {
	ea := node.AsElementAccessExpression()
	if ea == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "nil element access"}
	}
	if r := rejectNonArrayReceiver(ea.Expression, ctx); r != nil {
		return r
	}
	if r := checkExpr(ea.ArgumentExpression, ctx); r != nil {
		return r
	}
	if ctx.ck != nil && !isNumberLikeNode(ctx.ck, ea.ArgumentExpression) {
		return &Reason{Code: reasonUnhandledKind, Detail: "array index must be number-typed"}
	}
	if ea.ArgumentExpression.Kind == ast.KindIdentifier && ea.Expression.Kind == ast.KindIdentifier {
		idx := ea.ArgumentExpression.AsIdentifier().Text
		arr := ea.Expression.AsIdentifier().Text
		if ctx.provenIndexes != nil && ctx.provenIndexes[idx] == arr {
			return nil
		}
	}
	return &Reason{Code: reasonUnhandledKind, Detail: "array element read is only exact when the index is the loop variable of an enclosing `for (let i = 0; i < arr.length; i++)` loop over the same array (out-of-range reads are undefined in JavaScript; the Go lowering would panic or truncate)"}
}

// canonicalIndexLoop recognizes `for (let i = 0; i < arr.length; i++)`
// (also <= arr.length - 1 forms are intentionally not handled) and returns
// the loop variable and array names, or empty strings.
func canonicalIndexLoop(fs *ast.ForStatement) (string, string) {
	if fs.Initializer == nil || fs.Condition == nil || fs.Incrementor == nil {
		return "", ""
	}
	if fs.Initializer.Kind != ast.KindVariableDeclarationList {
		return "", ""
	}
	decls := fs.Initializer.AsVariableDeclarationList()
	if decls == nil || decls.Declarations == nil || len(decls.Declarations.Nodes) != 1 {
		return "", ""
	}
	vd := decls.Declarations.Nodes[0].AsVariableDeclaration()
	if vd == nil || vd.Name() == nil || vd.Name().Kind != ast.KindIdentifier || vd.Initializer == nil {
		return "", ""
	}
	loopVar := vd.Name().AsIdentifier().Text
	// Initializer must be the literal 0.
	if vd.Initializer.Kind != ast.KindNumericLiteral || vd.Initializer.AsNumericLiteral().Text != "0" {
		return "", ""
	}
	// Condition must be `i < arr.length`, possibly conjoined with other
	// comparisons (`i < n && i < xs.length`): every additional && arm only
	// shrinks the iteration range, so the proof stays valid.
	condNode := fs.Condition
	var cond *ast.BinaryExpression
	for {
		if condNode == nil || condNode.Kind != ast.KindBinaryExpression {
			return "", ""
		}
		cond = condNode.AsBinaryExpression()
		if cond.OperatorToken.Kind == ast.KindLessThanToken {
			break
		}
		if cond.OperatorToken.Kind != ast.KindAmpersandAmpersandToken {
			return "", ""
		}
		// Try the right arm first (`i < n && i < xs.length`), then the left.
		if cond.Right != nil && cond.Right.Kind == ast.KindBinaryExpression &&
			cond.Right.AsBinaryExpression().OperatorToken.Kind == ast.KindLessThanToken {
			condNode = cond.Right
			continue
		}
		if cond.Left != nil && cond.Left.Kind == ast.KindBinaryExpression {
			condNode = cond.Left
			continue
		}
		return "", ""
	}
	if cond.Left == nil || cond.Left.Kind != ast.KindIdentifier || cond.Left.AsIdentifier().Text != loopVar {
		return "", ""
	}
	if cond.Right == nil || cond.Right.Kind != ast.KindPropertyAccessExpression {
		return "", ""
	}
	pa := cond.Right.AsPropertyAccessExpression()
	if pa.Name() == nil || pa.Name().Kind != ast.KindIdentifier || pa.Name().AsIdentifier().Text != "length" {
		return "", ""
	}
	if pa.Expression == nil || pa.Expression.Kind != ast.KindIdentifier {
		return "", ""
	}
	arrName := pa.Expression.AsIdentifier().Text
	// Incrementor must be i++ or ++i.
	kind := fs.Incrementor.Kind
	if kind != ast.KindPostfixUnaryExpression && kind != ast.KindPrefixUnaryExpression {
		return "", ""
	}
	var incOp ast.Kind
	var incOperand *ast.Node
	if kind == ast.KindPostfixUnaryExpression {
		pu := fs.Incrementor.AsPostfixUnaryExpression()
		incOp = pu.Operator
		incOperand = pu.Operand
	} else {
		pu := fs.Incrementor.AsPrefixUnaryExpression()
		incOp = pu.Operator
		incOperand = pu.Operand
	}
	if incOp != ast.KindPlusPlusToken {
		return "", ""
	}
	if incOperand == nil || incOperand.Kind != ast.KindIdentifier || incOperand.AsIdentifier().Text != loopVar {
		return "", ""
	}
	return loopVar, arrName
}

// bodyWritesTo reports whether the subtree contains an assignment or
// compound update to the named variable (or an element write through it).
func bodyWritesTo(node *ast.Node, name string) bool {
	if node == nil || name == "" {
		return false
	}
	found := false
	var walk func(n *ast.Node)
	walk = func(n *ast.Node) {
		if n == nil || found {
			return
		}
		if n.Kind == ast.KindBinaryExpression {
			be := n.AsBinaryExpression()
			switch be.OperatorToken.Kind {
			case ast.KindEqualsToken, ast.KindPlusEqualsToken, ast.KindMinusEqualsToken,
				ast.KindAsteriskEqualsToken, ast.KindSlashEqualsToken, ast.KindPercentEqualsToken:
				if writesToName(be.Left, name) {
					found = true
					return
				}
			}
		}
		if n.Kind == ast.KindPostfixUnaryExpression || n.Kind == ast.KindPrefixUnaryExpression {
			var operand *ast.Node
			if n.Kind == ast.KindPostfixUnaryExpression {
				operand = n.AsPostfixUnaryExpression().Operand
			} else {
				operand = n.AsPrefixUnaryExpression().Operand
			}
			if operand != nil && operand.Kind == ast.KindIdentifier && operand.AsIdentifier().Text == name {
				found = true
				return
			}
		}
		if n.Kind == ast.KindCallExpression {
			// Mutating array methods on the array invalidate the proof
			// (push shifts indexes; pop/shift/splice shorten it).
			ce := n.AsCallExpression()
			if ce.Expression != nil && ce.Expression.Kind == ast.KindPropertyAccessExpression {
				pa := ce.Expression.AsPropertyAccessExpression()
				if pa.Expression != nil && pa.Expression.Kind == ast.KindIdentifier &&
					pa.Expression.AsIdentifier().Text == name && pa.Name() != nil {
					switch pa.Name().AsIdentifier().Text {
					case "push", "pop", "shift", "unshift", "splice", "reverse", "sort", "fill":
						found = true
						return
					}
				}
			}
		}
		n.ForEachChild(func(child *ast.Node) bool {
			walk(child)
			return false
		})
	}
	walk(node)
	return found
}

func writesToName(expr *ast.Node, name string) bool {
	if expr == nil {
		return false
	}
	if expr.Kind == ast.KindIdentifier {
		return expr.AsIdentifier().Text == name
	}
	if expr.Kind == ast.KindElementAccessExpression {
		ea := expr.AsElementAccessExpression()
		if ea.Expression != nil && ea.Expression.Kind == ast.KindIdentifier {
			return ea.Expression.AsIdentifier().Text == name
		}
	}
	return false
}

// checkExprWithType is the shared core for "walk expr, then assert its
// checker type satisfies pred". Returns reject when the predicate fails.
// nil expr or nil ctx.ck both short-circuit to nil so callers can decide
// whether those edge cases are acceptable (condition gates: yes; receiver
// gates: no — they handle them before delegating here).
func checkExprWithType(expr *ast.Node, ctx *bodyCtx, pred func(*checker.Type) bool, reject Reason) *Reason {
	if expr == nil {
		return nil
	}
	if r := checkExpr(expr, ctx); r != nil {
		return r
	}
	if ctx.ck == nil {
		return nil
	}
	if !pred(ctx.ck.GetTypeAtLocation(expr)) {
		return &reject
	}
	return nil
}

// requireBoolExpr is a thin wrapper enforcing boolean type. Without this,
// `if (n)` and `n && b` drive the emitter to wrap with `jsrt.ToBool` or to
// emit Go `&&`/`!` against a non-bool — both wrong.
func requireBoolExpr(expr *ast.Node, ctx *bodyCtx, detail string) *Reason {
	return checkExprWithType(expr, ctx, isBoolLikeType, Reason{Code: reasonObjectType, Detail: detail})
}

func requireBoolOperand(expr *ast.Node, ctx *bodyCtx, where string) *Reason {
	return requireBoolExpr(expr, ctx, where+" operand must be boolean-typed")
}

func requireBoolCondition(expr *ast.Node, ctx *bodyCtx) *Reason {
	return requireBoolExpr(expr, ctx, "condition must be boolean-typed (no JS truthy coercion)")
}

// checkReceiverType is the receiver-position counterpart to requireBoolExpr.
// Both share the walker + type-query core via checkExprWithType but differ on
// nil-edge semantics: receivers reject up front (a nil receiver is a malformed
// call), while bool conditions accept (a missing condition is fine).
func checkReceiverType(expr *ast.Node, ctx *bodyCtx, typePred func(*checker.Type) bool, desc string) *Reason {
	if expr == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "nil " + desc + " receiver"}
	}
	if ctx.ck == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "no checker for " + desc + " receiver"}
	}
	return checkExprWithType(expr, ctx, typePred, Reason{Code: reasonObjectType, Detail: "receiver is not " + desc})
}

func rejectNonArrayReceiver(expr *ast.Node, ctx *bodyCtx) *Reason {
	return checkReceiverType(expr, ctx, func(t *checker.Type) bool {
		return arrayElementType(ctx.ck, t) != nil
	}, "an array")
}

func rejectNonStringReceiver(expr *ast.Node, ctx *bodyCtx) *Reason {
	return checkReceiverType(expr, ctx, isStringLikeType, "a string")
}

// checkForOfStatement accepts `for (const x of xs)` over a walker-safe
// primitive-array iterable. Destructuring patterns and `for await` are both
// rejected. Registers the loop variable as a local so the body walker treats
// it as readable/writable.
func checkForOfStatement(node *ast.Node, ctx *bodyCtx) *Reason {
	fio := node.AsForInOrOfStatement()
	if fio == nil {
		return nil
	}
	if fio.AwaitModifier != nil {
		return &Reason{Code: reasonAwait, Detail: "for-await-of"}
	}
	if fio.Initializer == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "for-of without initializer"}
	}
	var loopVar string
	switch fio.Initializer.Kind {
	case ast.KindVariableDeclarationList:
		decls := fio.Initializer.AsVariableDeclarationList()
		if decls == nil || decls.Declarations == nil || len(decls.Declarations.Nodes) != 1 {
			return &Reason{Code: reasonUnhandledKind, Detail: "for-of declaration list must bind one variable"}
		}
		vd := decls.Declarations.Nodes[0].AsVariableDeclaration()
		if vd == nil || vd.Name() == nil || vd.Name().Kind != ast.KindIdentifier {
			return &Reason{Code: reasonUnhandledKind, Detail: "for-of destructuring not supported"}
		}
		loopVar = vd.Name().AsIdentifier().Text
	case ast.KindIdentifier:
		loopVar = fio.Initializer.AsIdentifier().Text
	default:
		return &Reason{Code: reasonUnhandledKind, Detail: "for-of initializer must declare a bare identifier"}
	}

	if fio.Expression == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "for-of without iterable"}
	}
	if r := checkExpr(fio.Expression, ctx); r != nil {
		return r
	}
	if ctx.ck != nil {
		t := ctx.ck.GetTypeAtLocation(fio.Expression)
		if t == nil || arrayElementType(ctx.ck, t) == nil {
			return &Reason{Code: reasonObjectType, Detail: "for-of iterable must be a primitive array"}
		}
	}
	ctx.localNames[loopVar] = true
	if fio.Statement != nil {
		if r := checkBody(fio.Statement, ctx); r != nil {
			return r
		}
	}
	return nil
}

// checkSwitchStatement accepts switches whose discriminant is a walker-safe,
// primitive-typed expression. Every case-clause expression and every case
// body is walked individually; fall-through `break` statements are already
// handled by the emitter.
func checkSwitchStatement(node *ast.Node, ctx *bodyCtx) *Reason {
	sw := node.AsSwitchStatement()
	if sw == nil {
		return nil
	}
	if sw.Expression == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "switch with no discriminant"}
	}
	if r := checkExpr(sw.Expression, ctx); r != nil {
		return r
	}
	if ctx.ck != nil {
		t := ctx.ck.GetTypeAtLocation(sw.Expression)
		if t == nil || !isPrimitiveOrVoid(t.Flags()) {
			return &Reason{Code: reasonObjectType, Detail: "switch discriminant must be primitive"}
		}
	}
	if sw.CaseBlock == nil {
		return nil
	}
	block := sw.CaseBlock.AsCaseBlock()
	if block == nil || block.Clauses == nil {
		return nil
	}
	for _, clause := range block.Clauses.Nodes {
		cc := clause.AsCaseOrDefaultClause()
		if cc == nil {
			continue
		}
		if cc.Expression != nil {
			if r := checkExpr(cc.Expression, ctx); r != nil {
				return r
			}
		}
		if cc.Statements != nil {
			for _, stmt := range cc.Statements.Nodes {
				if r := checkBody(stmt, ctx); r != nil {
					return r
				}
			}
		}
	}
	return nil
}

// checkAwaitExpr accepts `await <Promise<T>>` inside async functions where T
// is an extractable type. The emitter lowers this to an IIFE around
// `.Await()` (with `jsrt.Throw` on error), which only compiles when the
// awaited value is a *promise.Promise[T].
func checkAwaitExpr(node *ast.Node, ctx *bodyCtx) *Reason {
	if !ctx.inAsync {
		return &Reason{Code: reasonAwait, Detail: "await outside async function"}
	}
	ae := node.AsAwaitExpression()
	if ae == nil || ae.Expression == nil {
		return &Reason{Code: reasonAwait, Detail: "await with no operand"}
	}
	if r := checkExpr(ae.Expression, ctx); r != nil {
		return r
	}
	if ctx.ck == nil {
		return &Reason{Code: reasonAwait, Detail: "no checker for await operand"}
	}
	t := ctx.ck.GetTypeAtLocation(ae.Expression)
	inner := ctx.ck.GetPromisedTypeOfPromise(t)
	if inner == nil {
		return &Reason{Code: reasonAwait, Detail: "await operand must be a Promise<T>"}
	}
	if r := isExtractableType(ctx.ck, inner); r != nil {
		return &Reason{Code: r.Code, Detail: "await result: " + r.Detail}
	}
	return nil
}

// checkArrayLiteral accepts primitive-element array literals without spread.
// The literal's contextual type must itself be extractable (Array<primitive>)
// so the emitter writes a well-formed `[]T{...}`.
func checkArrayLiteral(node *ast.Node, ctx *bodyCtx) *Reason {
	arr := node.AsArrayLiteralExpression()
	if arr == nil || arr.Elements == nil {
		return nil
	}
	for _, elem := range arr.Elements.Nodes {
		if elem.Kind == ast.KindSpreadElement {
			// Spread of an extractable expression is fine — expr.go's
			// array-literal lowering already chains append calls. Walk
			// the inner expression for the same checks any other element
			// gets so a `...someJunk` doesn't slip through.
			inner := elem.AsSpreadElement()
			if inner == nil || inner.Expression == nil {
				return &Reason{Code: reasonSpread, Detail: "spread missing operand"}
			}
			if r := checkExpr(inner.Expression, ctx); r != nil {
				return r
			}
			continue
		}
		if r := checkExpr(elem, ctx); r != nil {
			return r
		}
	}
	if ctx.ck != nil {
		t := ctx.ck.GetTypeAtLocation(node)
		// An empty literal (`[]`) infers as `never[]`, which is not
		// extractable — reach for the binding's declared type instead so
		// `const out: number[] = []` lowers cleanly. The emitter's
		// `declContext` fallback in expr.go:emitArrayLiteral writes
		// `[]float64{}` from the same annotation. Cases without a host
		// annotation (like `return []` from a function with declared
		// return) keep the `never[]` lookup so they reject loudly, since
		// the emitter doesn't propagate function return types into
		// array-literal emit.
		if len(arr.Elements.Nodes) == 0 {
			if ann := annotatedTypeOfHost(ctx.ck, node); ann != nil {
				t = ann
			}
		}
		if r := isExtractableType(ctx.ck, t); r != nil {
			return &Reason{Code: r.Code, Detail: "array literal: " + r.Detail}
		}
	}
	return nil
}

// annotatedTypeOfHost walks past parenthesis/`as`/`satisfies`/type-assertion
// wrappers and returns the declared type of the nearest binding (variable,
// class property, parameter) or cast target. Returns nil when the closest
// host has no type annotation — without one the picker cannot guess element
// types for empty literals or `null`-only initializers.
func annotatedTypeOfHost(ck *checker.Checker, node *ast.Node) *checker.Type {
	if ck == nil || node == nil {
		return nil
	}
	cur := node.Parent
	for cur != nil {
		switch cur.Kind {
		case ast.KindParenthesizedExpression:
			cur = cur.Parent
			continue
		case ast.KindAsExpression:
			if expr := cur.AsAsExpression(); expr != nil && expr.Type != nil {
				return ck.GetTypeFromTypeNode(expr.Type)
			}
			return nil
		case ast.KindSatisfiesExpression:
			if expr := cur.AsSatisfiesExpression(); expr != nil && expr.Type != nil {
				return ck.GetTypeFromTypeNode(expr.Type)
			}
			return nil
		case ast.KindTypeAssertionExpression:
			if expr := cur.AsTypeAssertion(); expr != nil && expr.Type != nil {
				return ck.GetTypeFromTypeNode(expr.Type)
			}
			return nil
		case ast.KindVariableDeclaration:
			if vd := cur.AsVariableDeclaration(); vd != nil && vd.Type != nil {
				return ck.GetTypeFromTypeNode(vd.Type)
			}
			return nil
		case ast.KindPropertyDeclaration:
			if pd := cur.AsPropertyDeclaration(); pd != nil && pd.Type != nil {
				return ck.GetTypeFromTypeNode(pd.Type)
			}
			return nil
		case ast.KindParameter:
			if p := cur.AsParameterDeclaration(); p != nil && p.Type != nil {
				return ck.GetTypeFromTypeNode(p.Type)
			}
			return nil
		}
		return nil
	}
	return nil
}

// checkTemplateExpression walks each interpolated span's expression. The
// emitter lowers the whole template into one `fmt.Sprintf` call with a
// format specifier chosen per-span from the expression's Go type; both paths
// need the span expression to be walker-safe AND primitive-typed so the
// format specifier is deterministic.
func checkTemplateExpression(node *ast.Node, ctx *bodyCtx) *Reason {
	tmpl := node.AsTemplateExpression()
	if tmpl == nil || tmpl.TemplateSpans == nil {
		return nil
	}
	if tmpl.Head != nil && hasLoneSurrogateBytes(tmpl.Head.Text()) {
		return &Reason{Code: reasonLoneSurrogate, Detail: "template literal contains a lone surrogate, which has no lossless Go representation"}
	}
	for _, span := range tmpl.TemplateSpans.Nodes {
		ts := span.AsTemplateSpan()
		if ts == nil || ts.Expression == nil {
			continue
		}
		if ts.Literal != nil && hasLoneSurrogateBytes(ts.Literal.Text()) {
			return &Reason{Code: reasonLoneSurrogate, Detail: "template literal contains a lone surrogate, which has no lossless Go representation"}
		}
		if r := checkExpr(ts.Expression, ctx); r != nil {
			return r
		}
		if ctx.ck != nil {
			t := ctx.ck.GetTypeAtLocation(ts.Expression)
			if t == nil || !isPrimitiveOrVoid(t.Flags()) {
				return &Reason{Code: reasonObjectType, Detail: "template interpolation must be primitive-typed"}
			}
		}
	}
	return nil
}

func rejectNonLengthableReceiver(expr *ast.Node, ctx *bodyCtx) *Reason {
	return checkReceiverType(expr, ctx, func(t *checker.Type) bool {
		return isStringLikeType(t) || arrayElementType(ctx.ck, t) != nil
	}, "an array or string")
}

// rejectParamMutation returns a Reason when target is an Identifier that
// refers to a function parameter. Mutations of locals are fine.
func rejectParamMutation(target *ast.Node, ctx *bodyCtx) *Reason {
	if target == nil || target.Kind != ast.KindIdentifier {
		return nil
	}
	name := target.AsIdentifier().Text
	if ctx.paramNames[name] && !ctx.localNames[name] {
		return &Reason{Code: reasonMutParam, Detail: "assigns to parameter `" + name + "`"}
	}
	return nil
}

// checkCallExpr allows calls to same-file extractable functions and to a
// small safelist of built-in namespaces (`Math.<method>`, `Number.<method>`,
// string/array methods). All other property-access callees (arr.map via a
// non-callback path, user.toString, etc.) are dynamic and get rejected.
func checkCallExpr(node *ast.Node, ctx *bodyCtx) *Reason {
	ce := node.AsCallExpression()
	if ce.TypeArguments != nil && len(ce.TypeArguments.Nodes) > 0 {
		return &Reason{Code: reasonGenericType, Detail: "generic call"}
	}
	callee := ce.Expression
	if callee == nil {
		return &Reason{Code: reasonDynamicCallee, Detail: "missing callee"}
	}
	switch callee.Kind {
	case ast.KindIdentifier:
		if r := checkBareCallee(callee.AsIdentifier().Text, ctx); r != nil {
			return r
		}
	case ast.KindPropertyAccessExpression:
		if r := checkThisMethodCall(callee, ctx); r != nil {
			// Not a `this.<method>` call; fall through to namespace/instance
			// builtin handling which has its own error codes.
			if r2 := checkBuiltinCallee(callee, ctx); r2 != nil {
				return r2
			}
		}
	default:
		return &Reason{Code: reasonDynamicCallee, Detail: "callee is not a bare identifier"}
	}
	// Callback-taking array methods (map/filter/forEach/some/every) take a
	// bare *JSFunc parameter as their callback — the identifier reaches the
	// arg walker below where checkIdentifierRef would otherwise reject it
	// as a value-use. Validate the shape here and skip generic arg walking
	// for these specific calls.
	if callee.Kind == ast.KindPropertyAccessExpression {
		pa := callee.AsPropertyAccessExpression()
		if pa != nil && pa.Name() != nil && pa.Name().Kind == ast.KindIdentifier {
			if _, isCb := arrayCallbackSafeMethods[pa.Name().AsIdentifier().Text]; isCb {
				return checkArrayCallbackMethodCall(ce, pa, ctx)
			}
		}
	}
	if ce.Arguments != nil {
		for _, arg := range ce.Arguments.Nodes {
			if r := checkExpr(arg, ctx); r != nil {
				return r
			}
		}
	}
	return nil
}

// safeGlobalCallees lists JS global functions the emitter lowers into Go code
// that matches the picker's primitive-only contract. `parseInt` is excluded
// because the emitter writes a bare `strconv.Atoi` reference, producing
// `(int, error)` at the call site - a type mismatch against the `number`
// return. `String`/`Boolean` take `any` and return wrappers - unsafe.
var safeGlobalCallees = map[string]bool{
	"parseFloat": true,
	"isNaN":      true,
	"isFinite":   true,
}

func checkBareCallee(name string, ctx *bodyCtx) *Reason {
	if ctx.jsFuncParamNames[name] {
		return nil
	}
	if ctx.paramNames[name] || ctx.localNames[name] {
		return &Reason{Code: reasonDynamicCallee, Detail: "callee `" + name + "` is a local/param (function-typed value)"}
	}
	if _, ok := ctx.topLevelFuncs[name]; ok {
		return nil
	}
	if safeGlobalCallees[name] {
		return nil
	}
	return &Reason{Code: reasonBuiltinCall, Detail: "callee `" + name + "` is not a same-file function"}
}

// mathSafeMethods lists Math.<method> calls that round-trip through the
// emitter into a valid Go expression (`math.<Title>`, Go 1.21 `min`/`max`,
// or `rand.Float64`). Every entry must have a corresponding Go math symbol;
// `Math.sign` was dropped because Go's math package has no Sign function.
// The TestHybrid_MathSafelistCompiles smoke guards drift.
var mathSafeMethods = map[string]bool{
	"abs": true, "floor": true, "ceil": true, "round": true, "trunc": true,
	"sqrt": true, "cbrt": true, "pow": true, "exp": true,
	"log": true, "log2": true, "log10": true,
	"min": true, "max": true,
	"sin": true, "cos": true, "tan": true,
	"asin": true, "acos": true, "atan": true, "atan2": true,
	"sinh": true, "cosh": true, "tanh": true,
	"asinh": true, "acosh": true, "atanh": true,
	"hypot": true, "random": true,
}

// stringSafeMethods lists instance methods on `string` values that the
// emitter's emitStringMethodCall handles and that take + return either
// primitives or `string[]` (no callbacks, no regex). `replace` is excluded
// because its function-arg form produces JS callbacks the walker cannot
// clear soundly.
var stringSafeMethods = map[string]bool{
	"toUpperCase": true, "toLowerCase": true,
	"trim": true, "trimStart": true, "trimEnd": true,
	"includes": true, "startsWith": true, "endsWith": true,
	"indexOf": true, "lastIndexOf": true,
	"split":      true,
	"repeat":     true,
	"replaceAll": true,
	"slice":      true, "substring": true,
	"padStart": true, "padEnd": true,
	// charAt/charCodeAt lower to byte indexing in expr.go — sound for ASCII
	// inputs (byte-equal to JS UTF-16 code units in the 0–127 range). For
	// multi-byte UTF-8, both sides emit consistent rune-encoded strings, so
	// equality comparisons still work; only the per-call return value
	// diverges from JS UTF-16 semantics. Document via reject text only,
	// not a runtime check, to keep the hot path branch-free.
	"charAt": true, "charCodeAt": true,
}

// arraySafeMethods lists instance methods on arrays of primitives. These
// emit into `jsarray.*` calls (the ramune runtime helper package), so
// extracted code carries a ramune dependency - that is the norm for the
// generated native module but means standalone compile-only smokes cannot
// cover them. Callback-taking methods are gated separately in
// arrayCallbackSafeMethods so the walker can enforce per-method callback
// shape (return must be boolean for filter/some/every; return must be
// extractable for map; callback form must be a bare *JSFunc param — inline
// arrows are already rejected by the generic expr walker).
var arraySafeMethods = map[string]bool{
	"includes": true, "indexOf": true, "lastIndexOf": true,
	"join": true, "slice": true, "concat": true, "reverse": true,
}

// arrayMutateSafeMethods lists in-place mutators that survive Go's slice
// semantics only when the receiver is a freshly-allocated local. Aliasing
// patterns (`const out = paramArr; out.push(1)`) are unsound because Go's
// `append` may reallocate, breaking JS-style "mutation visible to caller"
// semantics. checkArrayMethodCall enforces the receiver-shape gate on
// every method named here. Currently push only — pop/shift/unshift would
// add value-return shapes the existing emitter handles too, but the
// realworld extraction need so far is push-only.
var arrayMutateSafeMethods = map[string]bool{
	"push": true,
}

// arrayCallbackSafeMethods is the admitted subset of callback-taking array
// instance methods. Membership check only; per-method return-type policy
// lives in callbackReturnPolicy so additions stay mechanical.
//
// `find` / `findIndex` joined the set after the JSFunc-bridge emit grew
// the corresponding IIFEs in expr.go's emitArrayJSFuncCallbackMethod.
// Inline-arrow callbacks remain rejected (the bare-*JSFunc-param rule),
// so the legacy `jsarray.Find{,Index}` int-return / `(T, bool)` shape
// never reaches the build.
//
// `reduce` is the only 2-arg callback method admitted: the seed value
// and the (acc, el) callback shape are validated separately in
// checkArrayCallbackMethodCall so the existing 1-arg gate stays terse.
var arrayCallbackSafeMethods = map[string]bool{
	"map":       true,
	"filter":    true,
	"forEach":   true,
	"some":      true,
	"every":     true,
	"find":      true,
	"findIndex": true,
	"reduce":    true,
}

// checkThisMethodCall accepts `this.<method>(...)` when <method> is declared
// in the same class. Returns nil on accept; a Reason when the callee isn't a
// `this.<ident>` form or the method name isn't registered. Callers that get a
// non-nil result fall back to the namespaced/instance builtin handlers.
func checkThisMethodCall(callee *ast.Node, ctx *bodyCtx) *Reason {
	if !ctx.inMethod {
		return &Reason{Code: reasonDynamicCallee, Detail: "this-method call outside method"}
	}
	pa := callee.AsPropertyAccessExpression()
	if pa == nil || pa.Expression == nil || pa.Expression.Kind != ast.KindThisKeyword {
		return &Reason{Code: reasonDynamicCallee, Detail: "not a this.method call"}
	}
	if pa.Name() == nil || pa.Name().Kind != ast.KindIdentifier {
		return &Reason{Code: reasonDynamicCallee, Detail: "this.method must be identifier"}
	}
	name := pa.Name().AsIdentifier().Text
	if ctx.thisMethods[name] {
		return nil
	}
	return &Reason{Code: reasonDynamicCallee, Detail: "`this." + name + "` is not a same-class method"}
}

// mapSafeMethods are the JS Map.prototype operations the picker accepts on
// a typed Map receiver. The emitter lowers each to idiomatic Go map ops
// (set→m[k]=v, get→nullable IIFE, has→ok-IIFE, delete→delete(m,k),
// clear→m=make(...)). `size` is handled separately by checkPropertyAccess
// because it's a property not a method call.
var mapSafeMethods = map[string]bool{
	"set":    true,
	"get":    true,
	"has":    true,
	"delete": true,
	"clear":  true,
}

// setSafeMethods are the JS Set.prototype operations the picker accepts on
// a typed Set receiver. Emitter lowers add/has/delete to map[T]struct{}
// ops; clear ranges and deletes. `size` is handled by checkPropertyAccess.
var setSafeMethods = map[string]bool{
	"add":    true,
	"has":    true,
	"delete": true,
	"clear":  true,
}

// checkNewMapOrSetExpression accepts `new Map<K, V>()` and `new Set<T>()`
// (both no-argument). The deeper type-extractability gate runs through
// isExtractableType, which already restricts Map-K to string + V to
// primitive and Set-T to primitive.
func checkNewMapOrSetExpression(node *ast.Node, ctx *bodyCtx) *Reason {
	ne := node.AsNewExpression()
	if ne == nil || ne.Expression == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "nil new expression"}
	}
	if ne.Expression.Kind != ast.KindIdentifier {
		return &Reason{Code: reasonUnhandledKind, Detail: "new receiver is not a bare identifier"}
	}
	name := ne.Expression.AsIdentifier().Text
	if name != "Map" && name != "Set" {
		return &Reason{Code: reasonUnhandledKind, Detail: "only `new Map<K, V>()` and `new Set<T>()` are accepted"}
	}
	if ne.Arguments != nil && len(ne.Arguments.Nodes) > 0 {
		return &Reason{Code: reasonUnhandledKind, Detail: "new " + name + "() with constructor args not yet accepted"}
	}
	if ctx.ck != nil {
		t := ctx.ck.GetTypeAtLocation(node)
		if r := isExtractableType(ctx.ck, t); r != nil {
			return &Reason{Code: r.Code, Detail: "new " + name + ": " + r.Detail}
		}
	}
	return nil
}

// checkMapMethodCall accepts `m.set/get/has/delete/clear(args)` when m is
// a typed Map. Returns nil on accept; non-nil so the caller can fall back
// to the next builtin check.
func checkMapMethodCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	if pa.Name() == nil || pa.Name().Kind != ast.KindIdentifier {
		return &Reason{Code: reasonBuiltinCall, Detail: "non-identifier method"}
	}
	method := pa.Name().AsIdentifier().Text
	if !mapSafeMethods[method] {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " not in map safelist"}
	}
	if ctx.ck == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "no checker for map receiver"}
	}
	t := ctx.ck.GetTypeAtLocation(pa.Expression)
	k, v := mapKeyValueType(ctx.ck, t)
	if k == nil || v == nil {
		return &Reason{Code: reasonObjectType, Detail: "receiver is not Map<K, V>"}
	}
	if r := checkExpr(pa.Expression, ctx); r != nil {
		return r
	}
	return nil
}

// checkSetMethodCall accepts `s.add/has/delete/clear(args)` when s is a
// typed Set. Mirrors checkMapMethodCall; the receiver type is gated to
// `Set<T>` so the emitter knows to lower to `map[T]struct{}` operations.
func checkSetMethodCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	if pa.Name() == nil || pa.Name().Kind != ast.KindIdentifier {
		return &Reason{Code: reasonBuiltinCall, Detail: "non-identifier method"}
	}
	method := pa.Name().AsIdentifier().Text
	if !setSafeMethods[method] {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " not in set safelist"}
	}
	if ctx.ck == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "no checker for set receiver"}
	}
	t := ctx.ck.GetTypeAtLocation(pa.Expression)
	if setElementType(ctx.ck, t) == nil {
		return &Reason{Code: reasonObjectType, Detail: "receiver is not Set<T>"}
	}
	if r := checkExpr(pa.Expression, ctx); r != nil {
		return r
	}
	return nil
}

func checkBuiltinCallee(callee *ast.Node, ctx *bodyCtx) *Reason {
	pa := callee.AsPropertyAccessExpression()
	if pa == nil || pa.Expression == nil {
		return &Reason{Code: reasonDynamicCallee, Detail: "nil receiver"}
	}
	if pa.Name() == nil || pa.Name().Kind != ast.KindIdentifier {
		return &Reason{Code: reasonDynamicCallee, Detail: "non-identifier method"}
	}
	if r := checkStaticMethodCall(pa, ctx); r == nil {
		return nil
	}
	if r := checkMapMethodCall(pa, ctx); r == nil {
		return nil
	}
	if r := checkSetMethodCall(pa, ctx); r == nil {
		return nil
	}
	if r := checkMathCall(pa, ctx); r == nil {
		return nil
	}
	if r := checkNumberCall(pa, ctx); r == nil {
		return nil
	}
	if r := checkStringStaticCall(pa, ctx); r == nil {
		return nil
	}
	if r := checkStringMethodCall(pa, ctx); r == nil {
		return nil
	}
	if r := checkArrayMethodCall(pa, ctx); r == nil {
		return nil
	}
	return &Reason{Code: reasonBuiltinCall, Detail: "builtin call not in safelist"}
}

// checkStaticMethodCall accepts `<Class>.<method>(...)` when Class has a
// declared, accepted static method named <method> in the current Pick
// pass. Returns nil on accept; a Reason when the receiver isn't a known
// class identifier or the method isn't registered.
func checkStaticMethodCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	if ctx.staticMethods == nil {
		return &Reason{Code: reasonDynamicCallee, Detail: "no static-method registry"}
	}
	if pa.Expression.Kind != ast.KindIdentifier {
		return &Reason{Code: reasonDynamicCallee, Detail: "static-method receiver is not a class identifier"}
	}
	className := pa.Expression.AsIdentifier().Text
	cls, ok := ctx.staticMethods[className]
	if !ok {
		return &Reason{Code: reasonDynamicCallee, Detail: "`" + className + "` is not an extracted class"}
	}
	method := pa.Name().AsIdentifier().Text
	if !cls[method] {
		return &Reason{Code: reasonDynamicCallee, Detail: "`" + className + "." + method + "` is not an extracted static method"}
	}
	return nil
}

// checkNamespacedConstant returns (nil, true) when recv matches namespace
// and propName is in the safelist; (reject Reason, true) when recv matches
// but propName is not safelisted; (nil, false) when recv doesn't match
// (caller should fall through to the next handler).
func checkNamespacedConstant(recv, propName, namespace string, constants map[string]bool) (*Reason, bool) {
	if recv != namespace {
		return nil, false
	}
	if constants[propName] {
		return nil, true
	}
	return &Reason{Code: reasonBuiltinCall, Detail: namespace + "." + propName + " not in constant safelist"}, true
}

// checkNamespacedCall returns nil iff callee is `<namespace>.<method>` where
// namespace is the global identifier (not locally shadowed) and method is in
// the safelist. Used for `Math.*` and `Number.*` style calls.
func checkNamespacedCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx, namespace string, methods map[string]bool) *Reason {
	if pa.Expression.Kind != ast.KindIdentifier {
		return &Reason{Code: reasonBuiltinCall, Detail: "not a " + namespace + " call"}
	}
	recv := pa.Expression.AsIdentifier().Text
	if recv != namespace || ctx.paramNames[recv] || ctx.localNames[recv] {
		return &Reason{Code: reasonBuiltinCall, Detail: "not the global " + namespace}
	}
	method := pa.Name().AsIdentifier().Text
	if !methods[method] {
		return &Reason{Code: reasonBuiltinCall, Detail: namespace + "." + method + " not in safelist"}
	}
	return nil
}

func checkMathCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	return checkNamespacedCall(pa, ctx, "Math", mathSafeMethods)
}

func checkNumberCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	return checkNamespacedCall(pa, ctx, "Number", numberSafeMethods)
}

// stringStaticSafeMethods are the String statics whose lowering is exact
// UTF-16 construction: surrogate results panic in jsrt for the shim
// fallback.
var stringStaticSafeMethods = map[string]bool{
	"fromCharCode":  true,
	"fromCodePoint": true,
}

func checkStringStaticCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	return checkNamespacedCall(pa, ctx, "String", stringStaticSafeMethods)
}

// checkStringMethodCall returns nil iff method is in the string safelist and
// the receiver is a walker-safe string-typed expression.
func checkStringMethodCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	method := pa.Name().AsIdentifier().Text
	if !stringSafeMethods[method] {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " not in string safelist"}
	}
	return rejectNonStringReceiver(pa.Expression, ctx)
}

// checkArrayMethodCall returns nil iff method is in the array safelist and
// the receiver is a walker-safe primitive-array-typed expression.
func checkArrayMethodCall(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	method := pa.Name().AsIdentifier().Text
	if _, isCallbackMethod := arrayCallbackSafeMethods[method]; isCallbackMethod {
		// Callback methods have their own argument-shape validation handled
		// by checkArrayCallbackMethodCall (invoked from the parent call
		// walker); the parent call walker can't fold method-name-specific
		// rules through the generic builtin path, so route here.
		return checkArrayMethodReceiver(pa, ctx)
	}
	if arrayMutateSafeMethods[method] {
		// Receiver must be a local identifier whose declaration's
		// initializer was a fresh array literal — no aliasing through
		// parameters or chained expressions. The literal-init guard
		// keeps Go's `append` reallocation behavior from silently
		// breaking the caller's slice header.
		expr := pa.Expression
		if expr == nil || expr.Kind != ast.KindIdentifier {
			return &Reason{Code: reasonObjectType, Detail: "." + method + " receiver must be a local identifier (try: assign to `const out: T[] = []` first, then call .push on the local)"}
		}
		recv := expr.AsIdentifier().Text
		if !ctx.freshArrayLocals[recv] {
			return &Reason{Code: reasonObjectType, Detail: "." + method + " receiver `" + recv + "` is not a fresh-literal-initialized local (try: declare with `const " + recv + ": T[] = []` so Go's append cannot alias a parameter slice)"}
		}
		return checkArrayMethodReceiver(pa, ctx)
	}
	if !arraySafeMethods[method] {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " not in array safelist"}
	}
	return checkArrayMethodReceiver(pa, ctx)
}

// checkArrayMethodReceiver walks the receiver expression and confirms its
// type is a primitive-element array. Shared between the no-callback and
// callback dispatch gates.
func checkArrayMethodReceiver(pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	expr := pa.Expression
	if r := checkExpr(expr, ctx); r != nil {
		return r
	}
	if ctx.ck == nil {
		return &Reason{Code: reasonUnhandledKind, Detail: "no checker for array receiver"}
	}
	t := ctx.ck.GetTypeAtLocation(expr)
	if t == nil || arrayElementType(ctx.ck, t) == nil {
		return &Reason{Code: reasonObjectType, Detail: "receiver is not an array"}
	}
	return nil
}

// checkArrayCallbackMethodCall validates the argument shape of a callback-
// taking array method: single bare *JSFunc parameter, one-param callback,
// per-method return-type policy. Assumes the receiver has already been
// vetted by checkArrayMethodCall.
func checkArrayCallbackMethodCall(ce *ast.CallExpression, pa *ast.PropertyAccessExpression, ctx *bodyCtx) *Reason {
	method := pa.Name().AsIdentifier().Text
	if !arrayCallbackSafeMethods[method] {
		return nil
	}
	if method == "reduce" {
		return checkArrayReduceCall(ce, ctx)
	}
	if ce.Arguments == nil || len(ce.Arguments.Nodes) != 1 {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " requires exactly one callback argument"}
	}
	arg := ce.Arguments.Nodes[0]
	if arg.Kind != ast.KindIdentifier {
		return &Reason{Code: reasonFuncLiteral, Detail: "." + method + " callback must be a bare parameter identifier (try: take the callback as a parameter `cb: (x: T) => U` and pass `xs." + method + "(cb)`)"}
	}
	name := arg.AsIdentifier().Text
	if !ctx.jsFuncParamNames[name] {
		return &Reason{Code: reasonDynamicCallee, Detail: "." + method + " callback `" + name + "` is not a *JSFunc parameter of the enclosing function"}
	}
	if ctx.ck == nil {
		return nil
	}
	cbType := ctx.ck.GetTypeAtLocation(arg)
	if cbType == nil {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " callback has no checker type"}
	}
	sigs := ctx.ck.GetSignaturesOfType(cbType, checker.SignatureKindCall)
	if len(sigs) == 0 {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " callback has no call signature"}
	}
	ret := ctx.ck.GetReturnTypeOfSignature(sigs[0])
	// Per-method return-type policy. filter/some/every need a boolean to
	// decide inclusion or short-circuit. forEach tolerates void because
	// the emitter discards the result. map rejects void (the output slice
	// would be `[]void` — malformed).
	switch method {
	case "filter", "some", "every", "find", "findIndex":
		if ret == nil || !isBoolLikeType(ret) {
			return &Reason{Code: reasonObjectType, Detail: "." + method + " callback must return boolean"}
		}
	case "map":
		if ret != nil && ret.Flags()&checker.TypeFlagsVoidLike != 0 {
			return &Reason{Code: reasonObjectType, Detail: ".map callback must return a value"}
		}
	}
	arrT := ctx.ck.GetTypeAtLocation(pa.Expression)
	if arrT == nil || arrayElementType(ctx.ck, arrT) == nil {
		return nil // receiver gate will fail separately
	}
	// The emitter lowers `.map(cb)` as `cb.Call(x)` with only the element;
	// a 2+-param callback would see `undefined` for index/source at runtime.
	if len(sigs[0].Parameters()) != 1 {
		return &Reason{Code: reasonBuiltinCall, Detail: "." + method + " callback must declare exactly one parameter"}
	}
	return nil
}

// checkArrayReduceCall validates `xs.reduce(cb, seed)` where cb is a
// 2-param `(acc, el) => acc` *JSFunc. Soundness budget: acc and the
// callback's return must share a primitive base so the emitter's
// `__acc = __v.(T)` round-trip is well-typed; seed must be extractable
// and the seed expression must clear the body walker so spread / closure
// / await operands don't sneak in through the second slot.
func checkArrayReduceCall(ce *ast.CallExpression, ctx *bodyCtx) *Reason {
	if ce.Arguments == nil || len(ce.Arguments.Nodes) != 2 {
		return &Reason{Code: reasonBuiltinCall, Detail: ".reduce requires (callback, initialValue)"}
	}
	cb := ce.Arguments.Nodes[0]
	if cb.Kind != ast.KindIdentifier {
		return &Reason{Code: reasonFuncLiteral, Detail: ".reduce callback must be a bare parameter identifier (try: take the callback as `cb: (acc: T, el: U) => T` and pass `xs.reduce(cb, seed)`)"}
	}
	name := cb.AsIdentifier().Text
	if !ctx.jsFuncParamNames[name] {
		return &Reason{Code: reasonDynamicCallee, Detail: ".reduce callback `" + name + "` is not a *JSFunc parameter of the enclosing function"}
	}
	seed := ce.Arguments.Nodes[1]
	if r := checkExpr(seed, ctx); r != nil {
		return r
	}
	if ctx.ck == nil {
		return nil
	}
	cbType := ctx.ck.GetTypeAtLocation(cb)
	if cbType == nil {
		return &Reason{Code: reasonBuiltinCall, Detail: ".reduce callback has no checker type"}
	}
	sigs := ctx.ck.GetSignaturesOfType(cbType, checker.SignatureKindCall)
	if len(sigs) == 0 {
		return &Reason{Code: reasonBuiltinCall, Detail: ".reduce callback has no call signature"}
	}
	sig := sigs[0]
	if len(sig.Parameters()) != 2 {
		return &Reason{Code: reasonBuiltinCall, Detail: ".reduce callback must declare exactly 2 parameters (acc, el)"}
	}
	accType := ctx.ck.GetTypeOfSymbol(sig.Parameters()[0])
	elType := ctx.ck.GetTypeOfSymbol(sig.Parameters()[1])
	ret := ctx.ck.GetReturnTypeOfSignature(sig)
	if r := isExtractableType(ctx.ck, accType); r != nil {
		return &Reason{Code: r.Code, Detail: ".reduce acc: " + r.Detail}
	}
	if r := isExtractableType(ctx.ck, elType); r != nil {
		return &Reason{Code: r.Code, Detail: ".reduce el: " + r.Detail}
	}
	if r := isExtractableType(ctx.ck, ret); r != nil {
		return &Reason{Code: r.Code, Detail: ".reduce return: " + r.Detail}
	}
	if !samePrimitiveBase(accType, ret) {
		return &Reason{Code: reasonObjectType, Detail: ".reduce callback acc and return must share the same primitive base (try: `(acc: T, el: U) => T` so the seed and the loop body keep one Go type)"}
	}
	return nil
}

// samePrimitiveBase reports whether a and b are the same primitive base
// (both StringLike / NumberLike / BooleanLike). Used by reduce gating
// where the accumulator's Go type must match the callback's return.
func samePrimitiveBase(a, b *checker.Type) bool {
	if a == nil || b == nil {
		return false
	}
	const mask = checker.TypeFlagsStringLike | checker.TypeFlagsNumberLike | checker.TypeFlagsBooleanLike
	af := a.Flags() & mask
	bf := b.Flags() & mask
	return af != 0 && af == bf
}

// rejectObjectReturnType rejects named object types in return position.
// The bridge conversion rebuilds the value as a Go struct whose key
// order is the type's declaration order and whose key set is exactly the
// declared fields; JavaScript would keep the runtime object's own order
// and any extra own properties. Since object literals are already
// rejected in bodies, the only constructible object result is a
// passthrough parameter, and even that reorders and truncates — no exact
// lowering exists, so the function stays JavaScript.
func rejectObjectReturnType(ck *checker.Checker, t *checker.Type) *Reason {
	if ck == nil || t == nil {
		return nil
	}
	if t.Flags()&checker.TypeFlagsUnion != 0 {
		if union := t.AsUnionType(); union != nil {
			for _, u := range union.Types() {
				if u == nil || u.Flags()&checker.TypeFlagsNullable != 0 {
					continue
				}
				return rejectObjectReturnType(ck, u)
			}
		}
		return nil
	}
	if t.Flags()&checker.TypeFlagsObject != 0 &&
		arrayElementType(ck, t) == nil &&
		ck.GetPromisedTypeOfPromise(t) == nil &&
		isExtractableObjectType(ck, t) {
		return &Reason{Code: reasonObjectType, Detail: "return: object results cannot cross the bridge exactly (key order and extra properties are lost in the struct conversion); the function stays JavaScript"}
	}
	return nil
}
