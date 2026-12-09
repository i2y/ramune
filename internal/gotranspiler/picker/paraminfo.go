package picker

import (
	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/checker"
)

// ParamKind classifies an extracted parameter's TypeScript type for the
// hybrid shim's call-site guard. The guard is generated JavaScript, so
// the kinds are the language's own typeof/Array categories.
type ParamKind int

const (
	ParamNumber ParamKind = iota
	ParamString
	ParamBoolean
	ParamArray
	ParamObject
	ParamCallable
)

// ParamInfo is the picker's record of one accepted parameter's type,
// consumed by the composer as data when it generates the shim's
// per-function type guard.
type ParamInfo struct {
	Kind     ParamKind
	Nullable bool // the type union includes null
	Undefok  bool // the type union includes undefined, or the parameter is optional
	Optional bool // the declaration has `?`
	Shape    *TypeShape
}

// TypeShape is the recursive description of an extractable type, carried
// as data from the picker so the composer can generate deep guards: a
// value passes only when the JSON bridge conversion reproduces exactly
// what JavaScript sees.
type TypeShape struct {
	Kind     ParamKind
	Nullable bool
	Undefok  bool
	Elem     *TypeShape   // array element type
	Fields   []FieldShape // object type's declared fields, in declaration order
}

// FieldShape is one declared field of an object type. The field's
// optional/undefined/null admittance lives inside Shape (a `x?: T` field
// types as T | undefined).
type FieldShape struct {
	Name  string
	Shape *TypeShape
}

// collectParamInfo derives the guard rows for one accepted callable
// from the checker's types. params is the declaration's parameter list;
// the checker signature order matches the declaration order for the
// parameter shapes the picker accepts (no rest, no destructuring).
func collectParamInfo(ck *checker.Checker, node *ast.Node, params *ast.ParameterList) []ParamInfo {
	if ck == nil || node == nil {
		return nil
	}
	fnType := ck.GetTypeAtLocation(node)
	if fnType == nil {
		return nil
	}
	sigs := ck.GetSignaturesOfType(fnType, checker.SignatureKindCall)
	if len(sigs) == 0 {
		// Constructors carry construct signatures on the class type, but
		// the constructor node's own type is call-shaped in tsgo; try
		// both so the same helper serves functions and constructors.
		sigs = ck.GetSignaturesOfType(fnType, checker.SignatureKindConstruct)
	}
	if len(sigs) == 0 {
		// Constructors: the construct signature lives on the class type,
		// not on the constructor node's own type, which in tsgo carries
		// neither call nor construct signatures. Fall back to reading each
		// parameter node's type directly; the rows are identical because
		// the parameter list is the signature's source.
		if params == nil {
			return nil
		}
		out := make([]ParamInfo, 0, len(params.Nodes))
		for _, pn := range params.Nodes {
			info := ParamInfo{}
			if pd := pn.AsParameterDeclaration(); pd != nil && pd.QuestionToken != nil {
				info.Optional = true
				info.Undefok = true
			}
			t := ck.GetTypeAtLocation(pn)
			if t == nil {
				return nil
			}
			shape := shapeOfType(ck, t, nil)
			if shape != nil {
				info.Shape = shape
				info.Kind = shape.Kind
				info.Nullable = info.Nullable || shape.Nullable
				info.Undefok = info.Undefok || shape.Undefok
			} else {
				info.Kind = paramKindOfType(ck, t)
			}
			out = append(out, info)
		}
		return out
	}
	sig := sigs[0]
	out := make([]ParamInfo, 0, len(sig.Parameters()))
	for i, sym := range sig.Parameters() {
		if sym == nil {
			continue
		}
		info := ParamInfo{}
		if params != nil && i < len(params.Nodes) {
			if pd := params.Nodes[i].AsParameterDeclaration(); pd != nil && pd.QuestionToken != nil {
				info.Optional = true
				info.Undefok = true
			}
		}
		t := ck.GetTypeOfSymbol(sym)
		shape := shapeOfType(ck, t, nil)
		if shape != nil {
			info.Shape = shape
			info.Kind = shape.Kind
			info.Nullable = info.Nullable || shape.Nullable
			info.Undefok = info.Undefok || shape.Undefok
		} else {
			info.Kind = paramKindOfType(ck, t)
		}
		out = append(out, info)
	}
	return out
}

// paramKindOfType maps a non-union checker type to its guard kind.
// Every type shape the picker accepts lands in one of these; anything
// unexpected degrades to ParamObject (the bridge conversion still
// rejects mismatches, and the shim falls back on those).
func paramKindOfType(ck *checker.Checker, t *checker.Type) ParamKind {
	if t == nil {
		return ParamObject
	}
	flags := t.Flags()
	switch {
	case flags&checker.TypeFlagsNumberLike != 0:
		return ParamNumber
	case flags&checker.TypeFlagsStringLike != 0:
		return ParamString
	case flags&checker.TypeFlagsBooleanLike != 0:
		return ParamBoolean
	}
	if flags&checker.TypeFlagsObject != 0 {
		if arrayElementType(ck, t) != nil {
			return ParamArray
		}
		return ParamObject
	}
	if flags&checker.TypeFlagsUnion != 0 {
		// Uniform-primitive literal unions lower to the primitive.
		if union := t.AsUnionType(); union != nil {
			for _, u := range union.Types() {
				if u == nil {
					continue
				}
				if u.Flags()&checker.TypeFlagsStringLike != 0 {
					return ParamString
				}
				if u.Flags()&checker.TypeFlagsNumberLike != 0 {
					return ParamNumber
				}
				if u.Flags()&checker.TypeFlagsBooleanLiteral != 0 {
					return ParamBoolean
				}
			}
		}
	}
	// Callable params (*JSFunc) reach here: the type has call signatures.
	if len(ck.GetSignaturesOfType(t, checker.SignatureKindCall)) > 0 {
		return ParamCallable
	}
	return ParamObject
}

// shapeOfType builds the recursive guard shape for an extractable type,
// mirroring isExtractableTypeWith's acceptance: primitives (including
// uniform-primitive literal unions), nullable single-arm unions, arrays
// of primitives, and named object types whose fields are themselves
// extractable. Returns nil for types outside the accepted space — the
// parameter cannot have been accepted, so the shape is never consumed.
func shapeOfType(ck *checker.Checker, t *checker.Type, visited map[*checker.Type]bool) *TypeShape {
	if ck == nil || t == nil {
		return nil
	}
	flags := t.Flags()
	if flags&checker.TypeFlagsUnion != 0 {
		union := t.AsUnionType()
		if union == nil {
			return nil
		}
		shape := &TypeShape{}
		var nonNullable []*checker.Type
		for _, u := range union.Types() {
			if u == nil {
				continue
			}
			if u.Flags()&checker.TypeFlagsNull != 0 {
				shape.Nullable = true
				continue
			}
			if u.Flags()&checker.TypeFlagsUndefined != 0 {
				shape.Undefok = true
				continue
			}
			nonNullable = append(nonNullable, u)
		}
		if len(nonNullable) == 1 {
			inner := shapeOfType(ck, nonNullable[0], visited)
			if inner == nil {
				return nil
			}
			inner.Nullable = shape.Nullable
			inner.Undefok = shape.Undefok
			return inner
		}
		// Uniform-primitive literal unions lower to the bare primitive.
		for _, u := range nonNullable {
			if u == nil {
				continue
			}
			switch {
			case u.Flags()&checker.TypeFlagsStringLike != 0:
				shape.Kind = ParamString
			case u.Flags()&checker.TypeFlagsNumberLike != 0:
				shape.Kind = ParamNumber
			case u.Flags()&checker.TypeFlagsBooleanLiteral != 0:
				shape.Kind = ParamBoolean
			}
			return shape
		}
		return nil
	}
	switch {
	case flags&checker.TypeFlagsNumberLike != 0:
		return &TypeShape{Kind: ParamNumber}
	case flags&checker.TypeFlagsStringLike != 0:
		return &TypeShape{Kind: ParamString}
	case flags&checker.TypeFlagsBooleanLike != 0:
		return &TypeShape{Kind: ParamBoolean}
	}
	if flags&checker.TypeFlagsObject != 0 {
		if elem := arrayElementType(ck, t); elem != nil {
			es := shapeOfType(ck, elem, visited)
			if es == nil {
				return nil
			}
			return &TypeShape{Kind: ParamArray, Elem: es}
		}
		// Map and Set parameters cannot cross the bridge exactly (typed
		// maps have no conversion, and Go maps lose insertion order); the
		// picker rejects them in bridge positions, so no shape is needed.
		if k, v := mapKeyValueType(ck, t); k != nil && v != nil {
			return nil
		}
		if setElementType(ck, t) != nil {
			return nil
		}
		if !isExtractableObjectType(ck, t) {
			return nil
		}
		if visited == nil {
			visited = map[*checker.Type]bool{}
		}
		if visited[t] {
			return nil
		}
		visited[t] = true
		shape := &TypeShape{Kind: ParamObject}
		for _, p := range ck.GetPropertiesOfType(t) {
			pt := ck.GetTypeOfSymbol(p)
			fs := shapeOfType(ck, pt, visited)
			if fs == nil {
				return nil
			}
			if p.Flags&ast.SymbolFlagsOptional != 0 {
				fs.Undefok = true
			}
			shape.Fields = append(shape.Fields, FieldShape{Name: p.Name, Shape: fs})
		}
		delete(visited, t)
		return shape
	}
	if len(ck.GetSignaturesOfType(t, checker.SignatureKindCall)) > 0 {
		return &TypeShape{Kind: ParamCallable}
	}
	return nil
}
