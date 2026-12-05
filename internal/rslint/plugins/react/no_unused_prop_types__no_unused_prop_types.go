package react_plugin

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/i2y/ramune/internal/rslint/plugins/react/reactutil"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/shim/ast"
	"github.com/i2y/ramune/internal/rslint/utils"
	scopeAnalysis "github.com/i2y/ramune/internal/rslint/utils/scopeanalysis"
)

//go:embed no_unused_prop_types__no_unused_prop_types.schema.json
var schemaJSON_no_unused_prop_types []byte

type options_no_unused_prop_types struct {
	ignore           []string
	customValidators []string
	skipShapeProps   bool
}

type prop_no_unused_prop_types struct {
	name     string
	fullName string
	node     *ast.Node
	shape    bool
	never    bool
	children []*prop_no_unused_prop_types
}

type component_no_unused_prop_types struct {
	node     *ast.Node
	name     string
	target   []string
	binding  *ast.Symbol
	declared []*prop_no_unused_prop_types
	used     map[string]bool
	anyUsed  bool
	aliases  map[*ast.Symbol][]string
	resolve  func(*ast.Node) *ast.Symbol
}

func parseOptions_no_unused_prop_types(raw []any) options_no_unused_prop_types {
	o := options_no_unused_prop_types{skipShapeProps: true}
	if len(raw) == 0 {
		return o
	}
	m, _ := raw[0].(map[string]interface{})
	if values, ok := m["ignore"].([]interface{}); ok {
		for _, value := range values {
			if s, ok := value.(string); ok {
				o.ignore = append(o.ignore, s)
			}
		}
	}
	if values, ok := m["customValidators"].([]interface{}); ok {
		for _, value := range values {
			if s, ok := value.(string); ok {
				o.customValidators = append(o.customValidators, s)
			}
		}
	}
	if value, ok := m["skipShapeProps"].(bool); ok {
		o.skipShapeProps = value
	}
	return o
}

func unwrap_no_unused_prop_types(node *ast.Node) *ast.Node {
	return reactutil.SkipExpressionWrappers(node)
}

func staticName(node *ast.Node) (string, bool) {
	if node == nil {
		return "", false
	}
	return utils.GetStaticPropertyName(node)
}

func propertyName_no_unused_prop_types(node *ast.Node) string {
	name, _ := staticName(node)
	return name
}

func isReactClass(node *ast.Node, pragma string) bool {
	return node != nil && (node.Kind == ast.KindClassDeclaration || node.Kind == ast.KindClassExpression) && reactutil.ExtendsReactComponent(node, pragma)
}

func isFunctionLike(node *ast.Node) bool {
	if node == nil {
		return false
	}
	switch node.Kind {
	case ast.KindFunctionDeclaration, ast.KindFunctionExpression, ast.KindArrowFunction,
		ast.KindMethodDeclaration, ast.KindGetAccessor, ast.KindSetAccessor:
		return true
	default:
		return false
	}
}

func newProp(name, fullName string, node *ast.Node) *prop_no_unused_prop_types {
	return &prop_no_unused_prop_types{name: name, fullName: fullName, node: node}
}

func propMap_no_unused_prop_types(node *ast.Node, customValidators []string, prefix string) []*prop_no_unused_prop_types {
	node = unwrap_no_unused_prop_types(node)
	if node == nil || node.Kind != ast.KindObjectLiteralExpression {
		return nil
	}
	var result []*prop_no_unused_prop_types
	for _, member := range node.AsObjectLiteralExpression().Properties.Nodes {
		if member == nil {
			continue
		}
		if member.Kind == ast.KindSpreadAssignment {
			result = append(result, newProp("__ANY_KEY__", "__ANY_KEY__", member))
			continue
		}
		var key, value *ast.Node
		switch member.Kind {
		case ast.KindPropertyAssignment:
			key = member.AsPropertyAssignment().Name()
			value = member.AsPropertyAssignment().Initializer
		case ast.KindShorthandPropertyAssignment:
			key = member.AsShorthandPropertyAssignment().Name()
			value = key
		case ast.KindMethodDeclaration:
			// ESTree exposes object methods as method-valued Property nodes.
			key = member.Name()
			value = member
		default:
			continue
		}
		name, reportNode := reactutil.DeclaredPropKey(key)
		if name == "" {
			result = append(result, newProp("__ANY_KEY__", "__ANY_KEY__", member))
			continue
		}
		fullName := name
		if prefix != "" {
			fullName = prefix + "." + name
		}
		current := newProp(name, fullName, reportNode)
		validator := unwrap_no_unused_prop_types(value)
		if validator != nil && validator.Kind == ast.KindPropertyAccessExpression {
			pa := validator.AsPropertyAccessExpression()
			if propertyName_no_unused_prop_types(pa.Name()) == "isRequired" {
				validator = unwrap_no_unused_prop_types(pa.Expression)
			}
		}
		if validator != nil && validator.Kind == ast.KindCallExpression {
			call := validator.AsCallExpression()
			callee := unwrap_no_unused_prop_types(call.Expression)
			method := ""
			if callee != nil && callee.Kind == ast.KindPropertyAccessExpression {
				pa := callee.AsPropertyAccessExpression()
				method = propertyName_no_unused_prop_types(pa.Name())
				if object := unwrap_no_unused_prop_types(pa.Expression); object != nil && object.Kind == ast.KindIdentifier && slices.Contains(customValidators, object.AsIdentifier().Text) {
					method = "custom"
				}
			}
			switch method {
			case "shape", "exact":
				current.shape = true
				if call.Arguments != nil && len(call.Arguments.Nodes) > 0 {
					current.children = propMap_no_unused_prop_types(call.Arguments.Nodes[0], customValidators, fullName)
				}
			case "arrayOf", "objectOf":
				if call.Arguments != nil && len(call.Arguments.Nodes) > 0 {
					current.children = validatorChildren(call.Arguments.Nodes[0], customValidators, fullName+".*")
					child := unwrap_no_unused_prop_types(call.Arguments.Nodes[0])
					if len(current.children) == 0 && child != nil && child.Kind == ast.KindPropertyAccessExpression {
						current.children = []*prop_no_unused_prop_types{newProp("*", fullName+".*", call.Arguments.Nodes[0])}
					}
				}
			case "oneOfType":
				if call.Arguments != nil && len(call.Arguments.Nodes) > 0 {
					arg := unwrap_no_unused_prop_types(call.Arguments.Nodes[0])
					if arg != nil && arg.Kind == ast.KindArrayLiteralExpression {
						for _, candidate := range arg.AsArrayLiteralExpression().Elements.Nodes {
							candidateProp := newProp(name, fullName, reportNode)
							candidateProp.children = validatorChildren(candidate, customValidators, fullName)
							current.children = mergeProps(current.children, candidateProp.children)
						}
					}
				}
			}
		}
		result = append(result, current)
	}
	return result
}

func validatorChildren(node *ast.Node, customValidators []string, prefix string) []*prop_no_unused_prop_types {
	node = unwrap_no_unused_prop_types(node)
	if node == nil {
		return nil
	}
	if node.Kind == ast.KindPropertyAccessExpression && propertyName_no_unused_prop_types(node.Name()) == "isRequired" {
		node = unwrap_no_unused_prop_types(node.AsPropertyAccessExpression().Expression)
	}
	if node == nil || node.Kind != ast.KindCallExpression {
		return nil
	}
	call := node.AsCallExpression()
	callee := unwrap_no_unused_prop_types(call.Expression)
	if callee == nil || callee.Kind != ast.KindPropertyAccessExpression || call.Arguments == nil || len(call.Arguments.Nodes) == 0 {
		return nil
	}
	access := callee.AsPropertyAccessExpression()
	if object := unwrap_no_unused_prop_types(access.Expression); object != nil && object.Kind == ast.KindIdentifier && slices.Contains(customValidators, object.Text()) {
		return nil
	}
	argument := unwrap_no_unused_prop_types(call.Arguments.Nodes[0])
	switch propertyName_no_unused_prop_types(access.Name()) {
	case "shape", "exact":
		return propMap_no_unused_prop_types(argument, customValidators, prefix)
	case "arrayOf", "objectOf":
		return validatorChildren(argument, customValidators, prefix+".*")
	case "oneOfType":
		var result []*prop_no_unused_prop_types
		if argument != nil && argument.Kind == ast.KindArrayLiteralExpression {
			for _, candidate := range argument.AsArrayLiteralExpression().Elements.Nodes {
				result = mergeProps(result, validatorChildren(candidate, customValidators, prefix))
			}
		}
		return result
	}
	return nil
}

func mergeProps(left, right []*prop_no_unused_prop_types) []*prop_no_unused_prop_types {
	for _, candidate := range right {
		found := false
		for _, existing := range left {
			if existing.fullName == candidate.fullName {
				existing.children = mergeProps(existing.children, candidate.children)
				found = true
				break
			}
		}
		if !found {
			left = append(left, candidate)
		}
	}
	return left
}

func typeProps(node *ast.Node, aliases map[string][]*ast.Node, resolve func(*ast.Node) *ast.Symbol, seen map[string]bool, prefix string) []*prop_no_unused_prop_types {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case ast.KindParenthesizedType:
		return typeProps(node.AsParenthesizedTypeNode().Type, aliases, resolve, seen, prefix)
	case ast.KindTypeLiteral:
		var result []*prop_no_unused_prop_types
		members := node.AsTypeLiteralNode().Members
		if members == nil {
			return nil
		}
		for _, member := range members.Nodes {
			if member == nil {
				continue
			}
			var name string
			var reportNode *ast.Node
			var typ *ast.Node
			switch member.Kind {
			case ast.KindPropertySignature:
				property := member.AsPropertySignatureDeclaration()
				name, reportNode = reactutil.DeclaredPropKey(property.Name())
				typ = property.Type
			case ast.KindMethodSignature:
				name, reportNode = reactutil.DeclaredPropKey(member.AsMethodSignatureDeclaration().Name())
			default:
				continue
			}
			if name == "" {
				continue
			}
			fullName := name
			if prefix != "" {
				fullName = prefix + "." + name
			}
			p := newProp(name, fullName, reportNode)
			p.never = typ != nil && typ.Kind == ast.KindNeverKeyword
			result = append(result, p)
		}
		return result
	case ast.KindInterfaceDeclaration:
		decl := node.AsInterfaceDeclaration()
		if decl == nil {
			return nil
		}
		var result []*prop_no_unused_prop_types
		if decl.HeritageClauses != nil {
			for _, clause := range decl.HeritageClauses.Nodes {
				if clause == nil || clause.Kind != ast.KindHeritageClause || clause.AsHeritageClause().Types == nil {
					continue
				}
				for _, typ := range clause.AsHeritageClause().Types.Nodes {
					if typ != nil && typ.Kind == ast.KindExpressionWithTypeArguments {
						result = mergeProps(result, typeProps(typ.AsExpressionWithTypeArguments().Expression, aliases, resolve, seen, prefix))
					} else if typ != nil && typ.Kind == ast.KindTypeReference {
						result = mergeProps(result, typeProps(typ, aliases, resolve, seen, prefix))
					}
				}
			}
		}
		if decl.Members == nil {
			return result
		}
		for _, member := range decl.Members.Nodes {
			if member == nil {
				continue
			}
			var name string
			var reportNode *ast.Node
			var typ *ast.Node
			switch member.Kind {
			case ast.KindPropertySignature:
				property := member.AsPropertySignatureDeclaration()
				name, reportNode = reactutil.DeclaredPropKey(property.Name())
				typ = property.Type
			case ast.KindMethodSignature:
				name, reportNode = reactutil.DeclaredPropKey(member.AsMethodSignatureDeclaration().Name())
			default:
				continue
			}
			if name == "" {
				continue
			}
			fullName := name
			if prefix != "" {
				fullName = prefix + "." + name
			}
			p := newProp(name, fullName, reportNode)
			p.never = typ != nil && typ.Kind == ast.KindNeverKeyword
			result = append(result, p)
		}
		return result
	case ast.KindTypeReference:
		if argument := reactutil.ReactGenericArgument(node.AsTypeReferenceNode().TypeName, node.AsTypeReferenceNode().TypeArguments, resolve); argument != nil {
			return typeProps(argument, aliases, resolve, seen, prefix)
		}
		// Unknown qualified types are opaque, not references to same-named local aliases.
		if node.AsTypeReferenceNode().TypeName.Kind == ast.KindQualifiedName {
			return nil
		}
		name := reactutil.EntityNameRightmost(node.AsTypeReferenceNode().TypeName)
		if name == nil || name.Kind != ast.KindIdentifier || seen[name.AsIdentifier().Text] {
			return nil
		}
		if name.AsIdentifier().Text == "ReturnType" {
			args := node.AsTypeReferenceNode().TypeArguments
			if args != nil && len(args.Nodes) > 0 {
				argument := args.Nodes[0]
				if argument.Kind == ast.KindFunctionType {
					return typeProps(argument.AsFunctionTypeNode().Type, aliases, resolve, seen, prefix)
				}
				if argument.Kind == ast.KindTypeQuery {
					query := argument.AsTypeQueryNode()
					if query.ExprName != nil && query.ExprName.Kind == ast.KindIdentifier {
						if initializer := reactutil.ResolveIdentifierInitializer(query.ExprName.AsNode(), nil); initializer != nil {
							initializer = unwrap_no_unused_prop_types(initializer)
							if isFunctionLike(initializer) {
								return typePropsFromFunctionBody(initializer.Body(), aliases, resolve, seen, prefix)
							}
						}
					}
				}
			}
			return nil
		}
		seen[name.AsIdentifier().Text] = true
		var result []*prop_no_unused_prop_types
		for _, declaration := range visibleTypeAliases_no_unused_prop_types(node, aliases[name.AsIdentifier().Text]) {
			result = mergeProps(result, typeProps(declaration, aliases, resolve, seen, prefix))
		}
		return result
	case ast.KindIntersectionType:
		var result []*prop_no_unused_prop_types
		for _, part := range node.AsIntersectionTypeNode().Types.Nodes {
			result = mergeProps(result, typeProps(part, aliases, resolve, seen, prefix))
		}
		return result
	}
	return nil
}

func visibleTypeAliases_no_unused_prop_types(use *ast.Node, candidates []*ast.Node) []*ast.Node {
	bestDepth := -1
	var visible []*ast.Node
	for _, candidate := range candidates {
		declarationScope := typeDeclarationScope_no_unused_prop_types(candidate)
		if declarationScope == nil {
			continue
		}
		for scope, depth := use, 0; scope != nil; scope, depth = scope.Parent, depth+1 {
			if scope.Kind != ast.KindBlock && scope.Kind != ast.KindSourceFile && scope.Kind != ast.KindModuleBlock {
				continue
			}
			if declarationScope != scope {
				continue
			}
			if bestDepth < 0 || depth < bestDepth {
				bestDepth, visible = depth, []*ast.Node{candidate}
			} else if depth == bestDepth {
				visible = append(visible, candidate)
			}
			break
		}
	}
	return visible
}

func typeDeclarationScope_no_unused_prop_types(node *ast.Node) *ast.Node {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		switch parent.Kind {
		case ast.KindBlock, ast.KindSourceFile, ast.KindModuleBlock:
			return parent
		}
	}
	return nil
}

func typePropsFromFunctionBody(body *ast.Node, aliases map[string][]*ast.Node, resolve func(*ast.Node) *ast.Symbol, seen map[string]bool, prefix string) []*prop_no_unused_prop_types {
	body = unwrap_no_unused_prop_types(body)
	if body == nil {
		return nil
	}
	if body.Kind == ast.KindBlock {
		var returned *ast.Node
		var visit ast.Visitor
		visit = func(statement *ast.Node) bool {
			if ast.IsFunctionLike(statement) || ast.IsClassLike(statement) {
				return false
			}
			if statement.Kind == ast.KindReturnStatement {
				returned = statement.AsReturnStatement().Expression
				return false
			}
			statement.ForEachChild(visit)
			return false
		}
		body.ForEachChild(visit)
		return typePropsFromFunctionBody(returned, aliases, resolve, seen, prefix)
	}
	if body.Kind == ast.KindCallExpression {
		var result []*prop_no_unused_prop_types
		if arguments := body.AsCallExpression().TypeArguments; arguments != nil {
			for _, argument := range arguments.Nodes {
				result = mergeProps(result, typeProps(argument, aliases, resolve, seen, prefix))
			}
		}
		return result
	}
	if body.Kind == ast.KindObjectLiteralExpression {
		var result []*prop_no_unused_prop_types
		for _, member := range body.AsObjectLiteralExpression().Properties.Nodes {
			if member != nil && member.Kind == ast.KindSpreadAssignment {
				result = mergeProps(result, typePropsFromFunctionBody(member.AsSpreadAssignment().Expression, aliases, resolve, seen, prefix))
				continue
			}
			if member == nil || (member.Kind != ast.KindPropertyAssignment && member.Kind != ast.KindShorthandPropertyAssignment && member.Kind != ast.KindMethodDeclaration) {
				continue
			}
			name, reportNode := reactutil.DeclaredPropKey(member.Name())
			if name == "" {
				continue
			}
			fullName := name
			if prefix != "" {
				fullName = prefix + "." + name
			}
			result = append(result, newProp(name, fullName, reportNode))
		}
		return result
	}
	return nil
}

func collectTypeAliases(root *ast.Node) map[string][]*ast.Node {
	aliases := map[string][]*ast.Node{}
	var walk ast.Visitor
	walk = func(node *ast.Node) bool {
		if node != nil && node.Kind == ast.KindTypeAliasDeclaration {
			decl := node.AsTypeAliasDeclaration()
			if name := decl.Name(); name != nil && name.Kind == ast.KindIdentifier {
				aliases[name.AsIdentifier().Text] = append(aliases[name.AsIdentifier().Text], decl.Type)
			}
		}
		if node != nil && node.Kind == ast.KindInterfaceDeclaration {
			decl := node.AsInterfaceDeclaration()
			if name := decl.Name(); name != nil && name.Kind == ast.KindIdentifier {
				aliases[name.AsIdentifier().Text] = append(aliases[name.AsIdentifier().Text], node)
			}
		}
		node.ForEachChild(walk)
		return false
	}
	root.ForEachChild(walk)
	return aliases
}

func appendDeclared(c *component_no_unused_prop_types, props []*prop_no_unused_prop_types) {
	for _, p := range props {
		if p != nil {
			if declaredContains(c.declared, p.fullName) {
				continue
			}
			c.declared = append(c.declared, p)
		}
	}
}

func declaredContains(props []*prop_no_unused_prop_types, fullName string) bool {
	for _, p := range props {
		if p.fullName == fullName || declaredContains(p.children, fullName) {
			return true
		}
	}
	return false
}

func findDeclared(props []*prop_no_unused_prop_types, fullName string) *prop_no_unused_prop_types {
	for _, p := range props {
		if p.fullName == fullName {
			return p
		}
		if nested := findDeclared(p.children, fullName); nested != nil {
			return nested
		}
	}
	return nil
}

func declaredProps(node *ast.Node, customValidators []string, wrappers []reactutil.PropWrapperEntry, resolve func(*ast.Node) *ast.Symbol) []*prop_no_unused_prop_types {
	seen := map[*ast.Node]bool{}
	for node = unwrap_no_unused_prop_types(node); node != nil && !seen[node]; node = unwrap_no_unused_prop_types(node) {
		seen[node] = true
		if node.Kind == ast.KindCallExpression && reactutil.IsPropWrapperCall(node, wrappers) {
			call := node.AsCallExpression()
			if call.Arguments != nil && len(call.Arguments.Nodes) > 0 {
				node = call.Arguments.Nodes[0]
				continue
			}
		}
		if node.Kind == ast.KindIdentifier {
			if symbol := resolve(node); symbol != nil {
				var initializer *ast.Node
				for _, declaration := range symbol.Declarations {
					if declaration.Kind == ast.KindVariableDeclaration {
						if value := declaration.AsVariableDeclaration().Initializer; value != nil {
							initializer = value
						}
					}
				}
				if initializer != nil {
					node = initializer
					continue
				}
			}
		}
		return propMap_no_unused_prop_types(node, customValidators, "")
	}
	return nil
}

func componentScope(node *ast.Node) *ast.Node {
	for current := node; current != nil; current = current.Parent {
		switch current.Kind {
		case ast.KindBlock, ast.KindSourceFile, ast.KindModuleBlock:
			return current
		}
	}
	return nil
}

func assignmentComponent(target []string, root *ast.Node, components []*component_no_unused_prop_types, resolve func(*ast.Node) *ast.Symbol) *component_no_unused_prop_types {
	if len(target) == 0 {
		return nil
	}
	if root != nil && root.Kind == ast.KindIdentifier && resolve != nil {
		if binding := resolve(root); binding != nil {
			for _, c := range components {
				if c.binding == binding && slices.Equal(c.target, target) {
					return c
				}
			}
		}
	}
	// A reference resolver is unavailable for some syntax-only runs. Keep the
	// fallback confined to the same lexical scope so sibling shadowed bindings
	// cannot be associated by text alone.
	for _, c := range components {
		if slices.Equal(c.target, target) && root != nil && componentScope(c.node) == componentScope(root) {
			return c
		}
	}
	return nil
}

func addAssignmentDeclarations(root *ast.Node, components []*component_no_unused_prop_types, customValidators []string, wrappers []reactutil.PropWrapperEntry, resolve func(*ast.Node) *ast.Symbol) {
	var walk ast.Visitor
	walk = func(node *ast.Node) bool {
		if node == nil {
			return false
		}
		if node.Kind == ast.KindBinaryExpression {
			bin := node.AsBinaryExpression()
			if bin.OperatorToken != nil && bin.OperatorToken.Kind == ast.KindEqualsToken {
				parts := reactutil.PropertyAccessParts(bin.Left)
				if len(parts) >= 2 && (parts[len(parts)-1] == "propTypes" || (len(parts) >= 3 && (parts[1] == "propTypes" || parts[len(parts)-2] == "propTypes"))) {
					propTypesIndex := -1
					for i, part := range parts {
						if part == "propTypes" {
							propTypesIndex = i
							break
						}
					}
					target := parts[:propTypesIndex]
					if propTypesIndex == 2 && parts[1] == "prototype" {
						target = parts[:1]
					}
					c := assignmentComponent(target, reactutil.PropertyAccessRoot(bin.Left), components, resolve)
					if c != nil {
						if propTypesIndex == len(parts)-1 {
							appendDeclared(c, declaredProps(bin.Right, customValidators, wrappers, resolve))
						} else {
							path := parts[propTypesIndex+1:]
							declared := newProp(path[len(path)-1], strings.Join(path, "."), node)
							if len(path) == 1 {
								appendDeclared(c, []*prop_no_unused_prop_types{declared})
							} else if parent := findDeclared(c.declared, strings.Join(path[:len(path)-1], ".")); parent != nil {
								parent.children = mergeProps(parent.children, []*prop_no_unused_prop_types{declared})
							}
						}
					}
				}
			}
		}
		node.ForEachChild(walk)
		return false
	}
	root.ForEachChild(walk)
}

func bindingPath(name *ast.Node, prefix []string, c *component_no_unused_prop_types) {
	if name == nil {
		return
	}
	switch name.Kind {
	case ast.KindIdentifier:
		path := append([]string(nil), prefix...)
		if symbol := utils.BindingNameSymbol(name); symbol != nil {
			c.aliases[symbol] = path
		}
		if len(path) > 0 {
			c.mark(path)
		}
	case ast.KindObjectBindingPattern:
		for _, element := range name.AsBindingPattern().Elements.Nodes {
			if element.Kind != ast.KindBindingElement {
				continue
			}
			be := element.AsBindingElement()
			if be.DotDotDotToken != nil {
				c.anyUsed = true
				continue
			}
			key := be.Name()
			part := ""
			if be.PropertyName != nil {
				if be.PropertyName.Kind == ast.KindComputedPropertyName {
					if _, ok := staticName(be.PropertyName); !ok {
						c.anyUsed = true
						continue
					}
				}
				part = propertyName_no_unused_prop_types(be.PropertyName)
			} else if key != nil && key.Kind == ast.KindIdentifier {
				part = key.AsIdentifier().Text
			}
			if part == "" {
				continue
			}
			path := append(append([]string(nil), prefix...), part)
			c.mark(path)
			bindingPath(key, path, c)
		}
	}
}

func (c *component_no_unused_prop_types) mark(path []string) {
	for i := 1; i <= len(path); i++ {
		c.used[strings.Join(path[:i], ".")] = true
	}
}

func (c *component_no_unused_prop_types) pathFrom(node *ast.Node) ([]string, bool) {
	node = unwrap_no_unused_prop_types(node)
	if node == nil {
		return nil, false
	}
	switch node.Kind {
	case ast.KindIdentifier:
		path, ok := c.aliases[c.resolve(node)]
		return path, ok
	case ast.KindPropertyAccessExpression:
		pa := node.AsPropertyAccessExpression()
		if base := unwrap_no_unused_prop_types(pa.Expression); base != nil && base.Kind == ast.KindThisKeyword && propertyName_no_unused_prop_types(pa.Name()) == "props" {
			return nil, true
		}
		path, ok := c.pathFrom(pa.Expression)
		if !ok {
			return nil, false
		}
		name := propertyName_no_unused_prop_types(pa.Name())
		if name == "" {
			return nil, false
		}
		return append(append([]string(nil), path...), name), true
	case ast.KindElementAccessExpression:
		ea := node.AsElementAccessExpression()
		path, ok := c.pathFrom(ea.Expression)
		if !ok {
			return nil, false
		}
		key, ok := staticName(unwrap_no_unused_prop_types(ea.ArgumentExpression))
		if !ok {
			key = "*"
		}
		return append(append([]string(nil), path...), key), true
	}
	return nil, false
}

func isVariableInitializer(node *ast.Node) bool {
	if node == nil {
		return false
	}
	cur := node
	for cur.Parent != nil && isExpressionWrapper(cur.Parent) {
		cur = cur.Parent
	}
	return cur.Parent != nil && cur.Parent.Kind == ast.KindVariableDeclaration && cur.Parent.AsVariableDeclaration().Initializer == cur
}

func isExpressionWrapper(node *ast.Node) bool {
	if node == nil {
		return false
	}
	switch node.Kind {
	case ast.KindParenthesizedExpression, ast.KindAsExpression, ast.KindSatisfiesExpression,
		ast.KindNonNullExpression, ast.KindTypeAssertionExpression:
		return true
	default:
		return false
	}
}

func lifecycleFunctionName_no_unused_prop_types(node *ast.Node) string {
	if node == nil {
		return ""
	}
	if node.Kind == ast.KindConstructor {
		return "constructor"
	}
	if node.Kind == ast.KindMethodDeclaration || node.Kind == ast.KindGetAccessor || node.Kind == ast.KindSetAccessor {
		return propertyName_no_unused_prop_types(node.Name())
	}
	if node.Kind != ast.KindArrowFunction && node.Kind != ast.KindFunctionExpression {
		return ""
	}
	parent := node.Parent
	for parent != nil && isExpressionWrapper(parent) {
		parent = parent.Parent
	}
	if parent != nil {
		switch parent.Kind {
		case ast.KindPropertyAssignment:
			if parent.AsPropertyAssignment().Initializer == node {
				return propertyName_no_unused_prop_types(parent.AsPropertyAssignment().Name())
			}
		case ast.KindPropertyDeclaration:
			if parent.AsPropertyDeclaration().Initializer == node {
				return propertyName_no_unused_prop_types(parent.AsPropertyDeclaration().Name())
			}
		}
	}
	return ""
}

func isLifecycleFunction_no_unused_prop_types(node *ast.Node, c *component_no_unused_prop_types, checkAsyncSafe bool) bool {
	if c == nil || c.node == nil || !isDirectComponentMember(node, c.node) {
		return false
	}
	switch lifecycleFunctionName_no_unused_prop_types(node) {
	case "constructor", "componentWillReceiveProps", "shouldComponentUpdate", "componentWillUpdate", "componentDidUpdate":
		return true
	case "getDerivedStateFromProps", "getSnapshotBeforeUpdate", "UNSAFE_componentWillReceiveProps", "UNSAFE_componentWillUpdate":
		return checkAsyncSafe
	}
	return false
}

func isDirectComponentMember(node, componentNode *ast.Node) bool {
	if node == nil || componentNode == nil {
		return false
	}
	member := node
	if node.Kind == ast.KindArrowFunction || node.Kind == ast.KindFunctionExpression {
		member = node.Parent
		for member != nil && isExpressionWrapper(member) {
			member = member.Parent
		}
	}
	return member != nil && member.Parent == componentNode
}

func isSetStateCallback_no_unused_prop_types(node *ast.Node) bool {
	if node == nil || node.Parent == nil || node.Parent.Kind != ast.KindCallExpression {
		return false
	}
	call := node.Parent.AsCallExpression()
	callee := unwrap_no_unused_prop_types(call.Expression)
	return callee != nil && callee.Kind == ast.KindPropertyAccessExpression && propertyName_no_unused_prop_types(callee.AsPropertyAccessExpression().Name()) == "setState"
}

func isSetStateUpdater(node *ast.Node) bool {
	if !isSetStateCallback_no_unused_prop_types(node) {
		return false
	}
	arguments := node.Parent.AsCallExpression().Arguments
	return arguments != nil && len(arguments.Nodes) > 0 && arguments.Nodes[0] == node
}

func isPropTypesValidatorCallback(node *ast.Node) bool {
	for current := node.Parent; current != nil; current = current.Parent {
		if ast.IsFunctionLike(current) {
			return false
		}
		switch current.Kind {
		case ast.KindPropertyDeclaration:
			if propertyName_no_unused_prop_types(current.AsPropertyDeclaration().Name()) == "propTypes" {
				return true
			}
		case ast.KindPropertyAssignment:
			if propertyName_no_unused_prop_types(current.AsPropertyAssignment().Name()) == "propTypes" {
				return true
			}
		case ast.KindBinaryExpression:
			binary := current.AsBinaryExpression()
			if binary.OperatorToken != nil && binary.OperatorToken.Kind == ast.KindEqualsToken {
				parts := reactutil.PropertyAccessParts(binary.Left)
				return len(parts) >= 2 && parts[len(parts)-1] == "propTypes"
			}
		}
	}
	return false
}

func (c *component_no_unused_prop_types) walkUsage(node *ast.Node, nested map[*ast.Node]bool, checkAsyncSafe bool) {
	if node == nil {
		return
	}
	if node != c.node && nested[node] {
		return
	}
	switch node.Kind {
	case ast.KindFunctionDeclaration, ast.KindFunctionExpression, ast.KindArrowFunction,
		ast.KindMethodDeclaration, ast.KindGetAccessor, ast.KindSetAccessor, ast.KindConstructor:
		parameters := reactutil.FunctionParameters(node)
		for parameterIndex, parameter := range parameters {
			if parameter == nil || parameter.Kind != ast.KindParameter {
				continue
			}
			name := parameter.AsParameterDeclaration().Name()
			if name == nil {
				continue
			}
			setStateCallback := isSetStateCallback_no_unused_prop_types(node)
			setStateUpdater := isSetStateUpdater(node)
			if setStateUpdater && parameterIndex == 0 {
				continue
			}
			isRootComponentParameter := node == c.node && parameterIndex == 0
			isLifecycleParameter := parameterIndex == 0 && isLifecycleFunction_no_unused_prop_types(node, c, checkAsyncSafe)
			isValidatorParameter := parameterIndex == 0 && isPropTypesValidatorCallback(node)
			bindsProps := isRootComponentParameter || isLifecycleParameter || isValidatorParameter || (setStateUpdater && parameterIndex == 1)
			switch name.Kind {
			case ast.KindObjectBindingPattern:
				var prefix []string
				if call := node.Parent; call != nil && call.Kind == ast.KindCallExpression {
					callee := unwrap_no_unused_prop_types(call.AsCallExpression().Expression)
					if callee != nil && callee.Kind == ast.KindPropertyAccessExpression {
						method := propertyName_no_unused_prop_types(callee.AsPropertyAccessExpression().Name())
						if method == "map" || method == "forEach" || method == "filter" {
							if path, ok := c.pathFrom(callee.AsPropertyAccessExpression().Expression); ok {
								prefix = append(path, "*")
								bindsProps = true
							}
						}
					}
				}
				if bindsProps {
					bindingPath(name, prefix, c)
				}
			case ast.KindIdentifier:
				// Validator callbacks only contribute destructured paths. Other nested
				// parameters named `props` retain eslint-plugin-react's scoped alias.
				if !isValidatorParameter && ((bindsProps && (!isRootComponentParameter || name.AsIdentifier().Text == "props")) || (name.AsIdentifier().Text == "props" && !setStateCallback)) {
					bindingPath(name, nil, c)
				}
			}
		}
	}
	if node.Kind == ast.KindVariableDeclaration {
		vd := node.AsVariableDeclaration()
		if vd.Initializer != nil {
			initializer := unwrap_no_unused_prop_types(vd.Initializer)
			if initializer != nil && initializer.Kind == ast.KindThisKeyword && vd.Name().Kind == ast.KindObjectBindingPattern {
				for _, element := range vd.Name().AsBindingPattern().Elements.Nodes {
					if element.Kind != ast.KindBindingElement {
						continue
					}
					binding := element.AsBindingElement()
					key := binding.PropertyName
					if key == nil {
						key = binding.Name()
					}
					if propertyName_no_unused_prop_types(key) == "props" {
						bindingPath(binding.Name(), nil, c)
					}
				}
			} else if path, ok := c.pathFrom(vd.Initializer); ok {
				bindingPath(vd.Name(), path, c)
			}
		}
	}
	if node.Kind == ast.KindPropertyAccessExpression || node.Kind == ast.KindElementAccessExpression {
		cur := node
		for cur.Parent != nil && isExpressionWrapper(cur.Parent) {
			cur = cur.Parent
		}
		isMemberBase := cur.Parent != nil && (cur.Parent.Kind == ast.KindPropertyAccessExpression || cur.Parent.Kind == ast.KindElementAccessExpression) &&
			((cur.Parent.Kind == ast.KindPropertyAccessExpression && cur.Parent.AsPropertyAccessExpression().Expression == cur) ||
				(cur.Parent.Kind == ast.KindElementAccessExpression && cur.Parent.AsElementAccessExpression().Expression == cur))
		if !isVariableInitializer(node) && !isMemberBase {
			if path, ok := c.pathFrom(node); ok {
				c.mark(path)
			}
		}
	}
	if node.Kind == ast.KindJsxSpreadAttribute {
		if expression := unwrap_no_unused_prop_types(node.AsJsxSpreadAttribute().Expression); expression != nil && expression.Kind != ast.KindObjectLiteralExpression {
			c.anyUsed = true
		}
	}
	node.ForEachChild(func(child *ast.Node) bool {
		c.walkUsage(child, nested, checkAsyncSafe)
		return false
	})
}

func matches(pattern, used string) bool {
	pp, up := strings.Split(pattern, "."), strings.Split(used, ".")
	if len(pp) != len(up) {
		return false
	}
	for i := range pp {
		if pp[i] != "*" && pp[i] != up[i] {
			return false
		}
	}
	return true
}

func (c *component_no_unused_prop_types) propUsed(p *prop_no_unused_prop_types) bool {
	if p.name == "__ANY_KEY__" || p.name == "*" {
		return c.anyUsed || len(c.used) > 0
	}
	if c.anyUsed {
		return true
	}
	if p.shape && len(c.used) > 0 {
		return true
	}
	for used := range c.used {
		if matches(p.fullName, used) {
			return true
		}
	}
	return false
}

func (c *component_no_unused_prop_types) report(ctx rule.RuleContext, opts options_no_unused_prop_types, props []*prop_no_unused_prop_types) {
	for _, p := range props {
		if p == nil || p.node == nil {
			continue
		}
		if p.name == "__ANY_KEY__" {
			continue
		}
		if p.never {
			continue
		}
		if p.shape && opts.skipShapeProps {
			continue
		}
		if !slices.Contains(opts.ignore, p.fullName) && !c.propUsed(p) {
			ctx.ReportNode(p.node, rule.RuleMessage{
				Id:          "unusedPropType",
				Description: fmt.Sprintf("'%s' PropType is defined but prop is never used", p.fullName),
				Data:        map[string]string{"name": p.fullName},
			})
		}
		if len(p.children) > 0 {
			c.report(ctx, opts, p.children)
		}
	}
}

func NoUnusedPropTypesRuleRun(ctx rule.RuleContext, optionsRaw []any) rule.RuleListeners {
	opts := parseOptions_no_unused_prop_types(optionsRaw)
	pragma := reactutil.GetReactPragmaFromContext(ctx)
	scopes := scopeAnalysis.For(ctx)
	createClass := reactutil.GetReactCreateClass(ctx.Settings)
	checkAsyncSafe := !reactutil.ReactVersionLessThan(ctx.Settings, 16, 3, 0)
	aliases := collectTypeAliases(ctx.SourceFile.AsNode())
	componentWrappers := reactutil.GetComponentWrapperFunctions(ctx.Settings, pragma)
	propWrappers := reactutil.GetPropWrapperFunctions(ctx.Settings)
	var components []*component_no_unused_prop_types
	nested := map[*ast.Node]bool{}
	resolveSymbol := func(identifier *ast.Node) *ast.Symbol {
		if identifier == nil || identifier.Kind != ast.KindIdentifier {
			return nil
		}
		if ctx.Refs != nil {
			return ctx.Refs.Resolve(identifier)
		}
		return utils.GetReferenceSymbol(identifier, ctx.TypeChecker)
	}
	newComponent := func(node *ast.Node) *component_no_unused_prop_types {
		c := &component_no_unused_prop_types{
			node: node, name: reactutil.ComponentName(node), target: reactutil.ComponentTarget(node), binding: reactutil.ComponentBinding(node, resolveSymbol),
			used: map[string]bool{}, aliases: map[*ast.Symbol][]string{}, resolve: resolveSymbol,
		}
		components = append(components, c)
		nested[node] = true
		return c
	}

	var discover ast.Visitor
	discover = func(node *ast.Node) bool {
		if node == nil {
			return false
		}
		if isReactClass(node, pragma) {
			newComponent(node)
		}
		if node.Kind == ast.KindCallExpression && reactutil.IsCreateClassCall(node.AsCallExpression(), pragma, createClass) {
			call := node.AsCallExpression()
			if call.Arguments != nil && len(call.Arguments.Nodes) > 0 {
				arg := unwrap_no_unused_prop_types(call.Arguments.Nodes[0])
				if arg != nil && arg.Kind == ast.KindObjectLiteralExpression {
					newComponent(arg)
				}
			}
		}
		if isFunctionLike(node) && reactutil.IsStatelessReactComponentWithWrappers(node, pragma, ctx.TypeChecker, componentWrappers, scopes) {
			newComponent(node)
		}
		node.ForEachChild(discover)
		return false
	}
	ctx.SourceFile.AsNode().ForEachChild(discover)

	return rule.RuleListeners{
		ast.KindEndOfFile: func(*ast.Node) {
			for _, c := range components {
				switch c.node.Kind {
				case ast.KindClassDeclaration, ast.KindClassExpression:
					if typ := reactutil.ClassPropsType(c.node); typ != nil {
						appendDeclared(c, typeProps(typ, aliases, resolveSymbol, map[string]bool{}, ""))
					}
					for _, member := range c.node.Members() {
						if member.Kind == ast.KindPropertyDeclaration {
							pd := member.AsPropertyDeclaration()
							name := propertyName_no_unused_prop_types(pd.Name())
							if name == "propTypes" && pd.Initializer != nil {
								appendDeclared(c, declaredProps(pd.Initializer, opts.customValidators, propWrappers, resolveSymbol))
							}
							if name == "props" && pd.Type != nil {
								appendDeclared(c, typeProps(pd.Type, aliases, resolveSymbol, map[string]bool{}, ""))
							}
						} else if (member.Kind == ast.KindGetAccessor || member.Kind == ast.KindMethodDeclaration) && ast.IsStatic(member) && propertyName_no_unused_prop_types(member.Name()) == "propTypes" {
							body := member.Body()
							if body != nil {
								body.ForEachChild(func(n *ast.Node) bool {
									if n.Kind == ast.KindReturnStatement && n.AsReturnStatement().Expression != nil {
										appendDeclared(c, declaredProps(n.AsReturnStatement().Expression, opts.customValidators, propWrappers, resolveSymbol))
									}
									return false
								})
							}
						}
					}
				case ast.KindObjectLiteralExpression:
					for _, member := range c.node.AsObjectLiteralExpression().Properties.Nodes {
						if propertyName_no_unused_prop_types(member.Name()) == "propTypes" && member.Kind == ast.KindPropertyAssignment {
							appendDeclared(c, declaredProps(member.AsPropertyAssignment().Initializer, opts.customValidators, propWrappers, resolveSymbol))
						}
					}
				}
				{
					// Function parameters are the root aliases for SFCs.
					if isFunctionLike(c.node) {
						componentType := reactutil.FunctionComponentType(c.node, resolveSymbol)
						parameters := reactutil.FunctionParameters(c.node)
						if len(parameters) > 0 && parameters[0].Kind == ast.KindParameter {
							decl := parameters[0].AsParameterDeclaration()
							if decl.Name().Kind != ast.KindIdentifier || decl.Name().AsIdentifier().Text == "props" {
								bindingPath(decl.Name(), nil, c)
							}
							if decl.Type != nil && (componentType == nil || componentType.Parent == nil || componentType.Parent.Kind != ast.KindCallExpression) {
								componentType = decl.Type
							}
						}
						if componentType != nil {
							appendDeclared(c, typeProps(componentType, aliases, resolveSymbol, map[string]bool{}, ""))
						}
					}
					c.walkUsage(c.node, nested, checkAsyncSafe)
				}
			}
			addAssignmentDeclarations(ctx.SourceFile.AsNode(), components, opts.customValidators, propWrappers, resolveSymbol)
			for _, c := range components {
				c.report(ctx, opts, c.declared)
			}
		},
	}
}

var NoUnusedPropTypesRule = rule.Rule{
	Name:   "react/no-unused-prop-types",
	Schema: rule.NewSchema(schemaJSON_no_unused_prop_types),
	Run:    NoUnusedPropTypesRuleRun,
}
