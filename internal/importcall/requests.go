package importcall

import (
	"maps"
	"slices"

	"github.com/i2y/ramune/internal/tsgo/ast"
)

// ModuleRequest is one of the module requests of an ES module: the
// specifier of a static import or re-export, and its import attributes
// (ECMA-262's ModuleRequest Record).
type ModuleRequest struct {
	Specifier  string
	Attributes map[string]string
}

// ModuleRequests returns the module requests of source, an ES module of the
// file fileName (whose extension says whether it is TypeScript): those of
// its import declarations and of its export declarations with a module
// specifier, in source order and each once, as ECMA-262's ModuleRequests
// and the [[RequestedModules]] of a module have them. A type-only import or
// export is not one: TypeScript's emit and Node's type stripping remove it.
// It returns nil when source does not parse.
func ModuleRequests(source, fileName string) []ModuleRequest {
	file := parse(source, fileName)
	if file == nil {
		return nil
	}
	return ModuleRequestsFromSourceFile(file)
}

// ModuleRequestsFromSourceFile is ModuleRequests for an already parsed
// source file.
func ModuleRequestsFromSourceFile(file *ast.SourceFile) []ModuleRequest {
	if file == nil {
		return nil
	}
	var requests []ModuleRequest
	for _, statement := range file.Statements.Nodes {
		var specifier, attributes *ast.Node
		switch statement.Kind {
		case ast.KindImportDeclaration:
			declaration := statement.AsImportDeclaration()
			specifier, attributes = declaration.ModuleSpecifier, declaration.Attributes
		case ast.KindExportDeclaration:
			declaration := statement.AsExportDeclaration()
			specifier, attributes = declaration.ModuleSpecifier, declaration.Attributes
		default:
			continue
		}
		if specifier == nil || !ast.IsStringLiteral(specifier) || ast.IsExclusivelyTypeOnlyImportOrExport(statement) {
			continue
		}
		request := ModuleRequest{Specifier: specifier.Text(), Attributes: map[string]string{}}
		if attributes != nil {
			for _, node := range attributes.AsImportAttributes().Attributes.Nodes {
				attribute := node.AsImportAttribute()
				if attribute.Value != nil && ast.IsStringLiteral(attribute.Value) {
					request.Attributes[attribute.Name().Text()] = attribute.Value.Text()
				}
			}
		}
		// ModuleRequestsEqual: the same specifier and the same attributes,
		// in any order.
		if !slices.ContainsFunc(requests, func(r ModuleRequest) bool {
			return r.Specifier == request.Specifier && maps.Equal(r.Attributes, request.Attributes)
		}) {
			requests = append(requests, request)
		}
	}
	return requests
}
