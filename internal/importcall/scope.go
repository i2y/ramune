package importcall

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/i2y/ramune/internal/tsgo/ast"
	"github.com/i2y/ramune/internal/tsgo/scanner"
)

// commonJSNames are the names that the wrapper of a CommonJS module binds
// and that an ES module does not have: Node.js runs an ES module in a scope
// where none of them is declared, so the module may declare them itself
// (const __dirname = path.dirname(fileURLToPath(import.meta.url))), and
// where it does not, typeof require is 'undefined'.
//
// Ramune runs an ES module as tsgo's CommonJS emit of it, in the wrapper of
// a CommonJS module, whose bindings that emit needs (nodecompat.go's
// compileModuleFunction). So RewriteModule gives each of these names that
// the module itself uses a name of its own, everywhere in the module and in
// the same way, which keeps what each use refers to: a declaration of one
// at the top of the module would otherwise redeclare a parameter of the
// wrapper, a SyntaxError, and a name the module does not declare would find
// the wrapper's binding where Node.js finds none.
var commonJSNames = [...]string{"exports", "require", "module", "__filename", "__dirname"}

// commonJSCandidate matches a source in which one of commonJSNames may be an
// identifier. A source without a match needs no renaming.
var commonJSCandidate = regexp.MustCompile(`\b(?:exports|require|module|__filename|__dirname)\b`)

// freshNames returns, for each of commonJSNames that occurs in source, the
// name the module's own uses of it take: the name followed by a dollar
// sign and, where that occurs in source too, a number. A name that occurs
// nowhere in source is none of the module's own names.
func freshNames(source string) map[string]string {
	var fresh map[string]string
	for _, name := range commonJSNames {
		if !strings.Contains(source, name) {
			continue
		}
		renamed := name + "$"
		for i := 1; strings.Contains(source, renamed); i++ {
			renamed = name + "$" + strconv.Itoa(i)
		}
		if fresh == nil {
			fresh = make(map[string]string, len(commonJSNames))
		}
		fresh[name] = renamed
	}
	return fresh
}

// scopeEdits returns the edits that rename the module's own uses of
// commonJSNames in file, whose text is source, as fresh says. Where a use is
// also a property's name (a shorthand property, a binding element without a
// property name) or a name an import or export specifier gives, the edit
// keeps that name. An exported declaration of a renamed name loses its
// export keyword, and an export declaration appended to the module exports
// its names under the names it declared.
func scopeEdits(file *ast.SourceFile, source string, fresh map[string]string) []Edit {
	var edits []Edit
	var exported []string
	rename := func(node *ast.Node, text func(name, renamed string) string) {
		renamed, ok := fresh[node.Text()]
		if !ok {
			return
		}
		start := scanner.GetTokenPosOfNode(node, file, false)
		end := node.End()
		if start < 0 || start > end || end > len(source) {
			return
		}
		edits = append(edits, Edit{Start: start, End: end, Text: text(node.Text(), renamed)})
	}
	plain := func(_, renamed string) string { return renamed }

	var walk func(node, parent, grandparent *ast.Node)
	visitChildren := func(node, parent *ast.Node) {
		node.ForEachChild(func(child *ast.Node) bool {
			walk(child, node, parent)
			return false
		})
	}
	walk = func(node, parent, grandparent *ast.Node) {
		switch node.Kind {
		case ast.KindIdentifier:
			if !renamesIdentifier(node, parent) {
				return
			}
			switch parent.Kind {
			case ast.KindShorthandPropertyAssignment:
				// { module } is { module: module }.
				rename(node, func(name, renamed string) string { return name + ": " + renamed })
				return
			case ast.KindBindingElement:
				if parent.PropertyName() == nil && grandparent != nil && grandparent.Kind == ast.KindObjectBindingPattern {
					rename(node, func(name, renamed string) string { return name + ": " + renamed })
					return
				}
			case ast.KindImportSpecifier:
				if parent.PropertyName() == nil {
					// import { module } imports the export module.
					rename(node, func(name, renamed string) string { return name + " as " + renamed })
					return
				}
			case ast.KindExportSpecifier:
				if parent.PropertyName() == nil {
					// export { module } exports module as module.
					rename(node, func(name, renamed string) string { return renamed + " as " + name })
					return
				}
			}
			rename(node, plain)
			return
		case ast.KindExportDeclaration:
			// The names of export { a } from 'm' are the other module's.
			if node.AsExportDeclaration().ModuleSpecifier != nil {
				return
			}
		case ast.KindVariableStatement, ast.KindFunctionDeclaration, ast.KindClassDeclaration, ast.KindEnumDeclaration:
			if parent.Kind == ast.KindSourceFile {
				if names := exportedRenames(node, fresh); names != nil {
					for _, modifier := range node.ModifierNodes() {
						if modifier.Kind == ast.KindExportKeyword {
							start := scanner.GetTokenPosOfNode(modifier, file, false)
							if start >= 0 && start <= modifier.End() && modifier.End() <= len(source) {
								edits = append(edits, Edit{Start: start, End: modifier.End(), Text: ""})
								exported = append(exported, names...)
							}
							break
						}
					}
				}
			}
		}
		visitChildren(node, parent)
	}
	visitChildren(file.AsNode(), nil)

	if len(exported) > 0 {
		edits = append(edits, Edit{Start: len(source), End: len(source), Text: "\nexport { " + strings.Join(exported, ", ") + " };\n"})
	}
	return edits
}

// renamesIdentifier reports whether the identifier node, a child of parent,
// is a use of a name in the module's scopes, which renaming follows, rather
// than the name of a property, of a label, or of another module's export.
func renamesIdentifier(node, parent *ast.Node) bool {
	switch parent.Kind {
	case ast.KindPropertyAccessExpression, ast.KindPropertyAssignment, ast.KindMethodDeclaration,
		ast.KindPropertyDeclaration, ast.KindGetAccessor, ast.KindSetAccessor, ast.KindPropertySignature,
		ast.KindMethodSignature, ast.KindEnumMember, ast.KindJsxAttribute, ast.KindImportAttribute,
		ast.KindNamespaceExport, ast.KindMetaProperty:
		return parent.Name() != node
	case ast.KindQualifiedName:
		return parent.AsQualifiedName().Right != node
	case ast.KindBindingElement, ast.KindImportSpecifier:
		// The property name is the other side's.
		return parent.PropertyName() != node
	case ast.KindExportSpecifier:
		// export { local as name }: name is the export's.
		return parent.PropertyName() == nil || parent.PropertyName() == node
	case ast.KindJsxOpeningElement, ast.KindJsxSelfClosingElement, ast.KindJsxClosingElement:
		// A tag name that starts with a lowercase letter is an intrinsic
		// element's, a string: <module> is not a use of module.
		if text := node.Text(); text != "" && text[0] >= 'a' && text[0] <= 'z' {
			return false
		}
	case ast.KindLabeledStatement, ast.KindBreakStatement, ast.KindContinueStatement, ast.KindJsxNamespacedName:
		return false
	}
	return true
}

// exportedRenames returns the export specifiers that export what the
// exported declaration node declares, under the names it declares, when it
// declares a name that fresh renames; nil when it does not, or when it is
// not exported by an export keyword of its own (a default export's names
// are not its export names) or is ambient.
func exportedRenames(node *ast.Node, fresh map[string]string) []string {
	flags := node.ModifierFlags()
	if flags&ast.ModifierFlagsExport == 0 || flags&(ast.ModifierFlagsDefault|ast.ModifierFlagsAmbient) != 0 {
		return nil
	}
	var names []*ast.Node
	if node.Kind == ast.KindVariableStatement {
		for _, declaration := range node.AsVariableStatement().DeclarationList.AsVariableDeclarationList().Declarations.Nodes {
			names = bindingIdentifiers(declaration.Name(), names)
		}
	} else if name := node.Name(); name != nil && name.Kind == ast.KindIdentifier {
		names = append(names, name)
	}
	renames := false
	specifiers := make([]string, 0, len(names))
	for _, name := range names {
		text := name.Text()
		if renamed, ok := fresh[text]; ok {
			renames = true
			specifiers = append(specifiers, renamed+" as "+text)
		} else {
			specifiers = append(specifiers, text)
		}
	}
	if !renames {
		return nil
	}
	return specifiers
}

// bindingIdentifiers appends the identifiers that the binding name name
// declares to out.
func bindingIdentifiers(name *ast.Node, out []*ast.Node) []*ast.Node {
	if name == nil {
		return out
	}
	switch name.Kind {
	case ast.KindIdentifier:
		return append(out, name)
	case ast.KindObjectBindingPattern, ast.KindArrayBindingPattern:
		for _, element := range name.AsBindingPattern().Elements.Nodes {
			if element.Kind == ast.KindBindingElement {
				out = bindingIdentifiers(element.Name(), out)
			}
		}
	}
	return out
}
