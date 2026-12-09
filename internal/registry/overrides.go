package registry

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// npm's overrides, as Arborist 11.21.3 applies them (lib/override-set.js,
// and the override parts of lib/node.js, lib/edge.js and lib/link.js).
//
// The root package.json's "overrides" is a tree of rules. A rule's key
// names a package and, after an @, the versions it applies to (keySpec,
// * for all); its value (the key's "." in an object, or the key's string)
// is the spec the dependencies it matches get, and an object's other keys
// are rules that apply under the package it matched. Each edge of the
// tree carries the set that applies to it, its dependent's rule for it
// (getEdgeRule), and each node the most specific of the sets of the edges
// that resolve to it, which the tree keeps up to date as it changes.

// overrideSet is Arborist's OverrideSet: a rule, or the root of the rules.
type overrideSet struct {
	parent   *overrideSet
	children []*overrideSet // in the object's key order
	byKey    map[string]*overrideSet
	// name, key, keySpec and value are a rule's; the root has none.
	name, key, keySpec, value string

	rules []*overrideSet // the ruleset, made once
	top   *overrideTop
}

// overrideTop is what the sets of an install share.
type overrideTop struct {
	// pkg is the root package, whose dependencies $references name.
	pkg *manifest
	// err is the first error applying the rules met (one Arborist would
	// throw), which fails the install.
	err       error
	conflicts map[[2]*overrideSet]bool
}

func (t *overrideTop) fail(err error) {
	if t.err == nil {
		t.err = err
	}
}

// parseOverrides makes the root package's set (Node's loadOverrides): nil
// when the package has no rules.
func parseOverrides(v any, pkg *manifest) (*overrideSet, error) {
	switch x := v.(type) {
	case *jsonObject:
		if len(x.keys) == 0 {
			return nil, nil
		}
	case []any:
		if len(x) == 0 {
			return nil, nil
		}
	default:
		// A string's only rule is its ".", which the root ignores; other
		// values have no keys.
		return nil, nil
	}
	top := &overrideTop{pkg: pkg, conflicts: map[[2]*overrideSet]bool{}}
	return newOverrideSet(v, "", nil, top)
}

// newOverrideSet is OverrideSet's constructor.
func newOverrideSet(v any, key string, parent *overrideSet, top *overrideTop) (*overrideSet, error) {
	s := &overrideSet{parent: parent, top: top, byKey: map[string]*overrideSet{}}
	var dot any
	hasDot := false
	type entry struct {
		key string
		val any
	}
	var entries []entry
	switch x := v.(type) {
	case string:
		dot, hasDot = x, true
	case *jsonObject:
		for _, k := range x.ordered() {
			if k == "." {
				dot, hasDot = x.vals[k], true
				continue
			}
			entries = append(entries, entry{k, x.vals[k]})
		}
	case []any:
		for i, e := range x {
			entries = append(entries, entry{strconv.Itoa(i), e})
		}
	case nil:
		return nil, fmt.Errorf("invalid override %q: null", key)
	}
	if parent != nil {
		name, keySpec, err := parseOverrideKey(key)
		if err != nil {
			return nil, err
		}
		s.name, s.key, s.keySpec, s.value = name, key, keySpec, keySpec
		if hasDot {
			switch d := dot.(type) {
			case string:
				if d == "" {
					d = "*"
				}
				s.value = d
			case nil, bool, float64:
				// A falsy value is the key's spec; a truthy one is not a
				// spec.
				if b, ok := d.(bool); ok && b {
					return nil, fmt.Errorf("invalid override %q: its value must be a string", key)
				}
				if f, ok := d.(float64); ok && f != 0 && f == f {
					return nil, fmt.Errorf("invalid override %q: its value must be a string", key)
				}
			default:
				return nil, fmt.Errorf("invalid override %q: its value must be a string", key)
			}
		}
	}
	for _, en := range entries {
		c, err := newOverrideSet(en.val, en.key, s, top)
		if err != nil {
			return nil, err
		}
		s.children = append(s.children, c)
		s.byKey[c.key] = c
	}
	return s, nil
}

// parseOverrideKey is npm-package-arg's parse of a rule's key: the
// package's name, and the spec npa's toString gives once the name is
// removed (the fetchSpec of a registry spec, else the spec as written).
func parseOverrideKey(key string) (name, keySpec string, err error) {
	nameEndsAt := -1
	if len(key) > 1 {
		if i := strings.IndexByte(key[1:], '@'); i >= 0 {
			nameEndsAt = i + 1
		}
	}
	namePart := key
	if nameEndsAt > 0 {
		namePart = key[:nameEndsAt]
	}
	noName := fmt.Errorf("Override without name: %s", key)
	if isURLRe.MatchString(key) || isGitRe.MatchString(key) ||
		!strings.HasPrefix(namePart, "@") && (strings.ContainsAny(namePart, `/\`) || isFileTypeRe.MatchString(namePart)) {
		return "", "", noName
	}
	spec := "*"
	if nameEndsAt > 0 {
		name = namePart
		if s := key[nameEndsAt+1:]; s != "" {
			spec = s
		}
	} else {
		if validPackageName(key) != nil {
			return "", "", noName
		}
		name = key
	}
	if err := validPackageName(name); err != nil {
		return "", "", fmt.Errorf("override %q: %w", key, err)
	}
	r, err := npaResolve(name, spec)
	if err != nil {
		return "", "", fmt.Errorf("override %q: %w", key, err)
	}
	if r.kind == npaRange || r.kind == npaVersion || r.kind == npaTag {
		if r.fetch != "" {
			return name, r.fetch, nil
		}
	}
	return name, spec, nil
}

// npaKind is the type npm-package-arg gives a spec.
type npaKind int

const (
	npaRange npaKind = iota
	npaVersion
	npaTag
	npaAlias
	npaGit
	npaFile // a file or a directory
	npaRemote
)

// npaResult is what overrides read of npm-package-arg's result.
type npaResult struct {
	kind npaKind
	// fetch is a registry spec's fetchSpec.
	fetch string
	// gitRange is a git spec's #semver: range.
	gitRange string
	// sub is an alias's subSpec.
	sub *npaResult
}

var (
	// hosted-git-info's shortcut for GitHub (user/repo).
	githubShortcutRe = regexp.MustCompile(`^[^:@%/\s.-][^:@%/\s]*[/][^:@\s/%]+(?:#.*)?$`)
	hostedGitURLRe   = regexp.MustCompile(`(?i)^(?:git\+)?(?:https?|ssh|git)://(?:[^@/]+@)?(?:www\.)?(?:github\.com|gitlab\.com|bitbucket\.org|gist\.github\.com)/`)
)

// npaResolve is npm-package-arg's resolve(name, spec) as far as overrides
// read it: the type, a registry spec's fetchSpec, a git spec's range.
func npaResolve(name, spec string) (*npaResult, error) {
	if spec == "" {
		spec = "*"
	}
	lower := strings.ToLower(spec)
	switch {
	case strings.HasPrefix(lower, "file:") || isPosixFileRe.MatchString(spec):
		return &npaResult{kind: npaFile}, nil
	case strings.HasPrefix(lower, "npm:"):
		ds, err := parseDepSpec(name, spec)
		if err != nil {
			return nil, err
		}
		return &npaResult{kind: npaAlias, sub: registryResult(ds)}, nil
	case npaIsGit(spec, lower):
		r := &npaResult{kind: npaGit}
		if i := strings.IndexByte(spec, '#'); i >= 0 {
			for _, part := range strings.Split(spec[i+1:], "::") {
				if rest, ok := strings.CutPrefix(part, "semver:"); ok {
					rng, err := url.PathUnescape(rest)
					if err != nil {
						return nil, err
					}
					r.gitRange = rng
				}
			}
		}
		return r, nil
	case isURLRe.MatchString(spec):
		return &npaResult{kind: npaRemote}, nil
	case strings.Contains(spec, "/") || isFileTypeRe.MatchString(spec):
		return &npaResult{kind: npaFile}, nil
	}
	ds, err := parseRegistrySpec(name, spec)
	if err != nil {
		return nil, err
	}
	return registryResult(ds), nil
}

func registryResult(ds *depSpec) *npaResult {
	kind := npaRange
	switch ds.typ {
	case specVersion:
		kind = npaVersion
	case specTag:
		kind = npaTag
	}
	return &npaResult{kind: kind, fetch: ds.fetch}
}

// npaIsGit reports the specs npm-package-arg makes git ones: hosted-git-info's
// shortcuts and URLs, and URLs of a git protocol.
func npaIsGit(spec, lower string) bool {
	for _, p := range []string{"git+", "git:", "github:", "gitlab:", "bitbucket:", "gist:"} {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return githubShortcutRe.MatchString(spec) || hostedGitURLRe.MatchString(spec)
}

// ruleset is OverrideSet#ruleset: the rules of the set and of its
// ancestors, a key's nearest rule first.
func (s *overrideSet) ruleset() []*overrideSet {
	if s.rules != nil {
		return s.rules
	}
	seen := map[string]bool{}
	rules := []*overrideSet{}
	for a := s; a != nil; a = a.parent {
		for _, kid := range a.children {
			if !seen[kid.key] {
				seen[kid.key] = true
				rules = append(rules, kid)
			}
		}
		if a.parent != nil && !seen[a.key] {
			seen[a.key] = true
			rules = append(rules, a)
		}
	}
	s.rules = rules
	return rules
}

// edgeRule is OverrideSet#getEdgeRule: the first rule for e's package
// whose key's spec intersects e's spec as written (a rule for any
// version, and any rule for a spec that is not a range, matches), else
// the set itself.
func (s *overrideSet) edgeRule(e *edge) *overrideSet {
	for _, rule := range s.ruleset() {
		if rule.name != e.name {
			continue
		}
		if rule.keySpec == "*" {
			return rule
		}
		raw := e.rawSpec
		if raw == "" {
			raw = e.spec
		}
		r, err := npaResolve(e.name, raw)
		if err != nil {
			s.top.fail(fmt.Errorf("override %s: %s@%s: %w", rule.key, e.name, raw, err))
			return s
		}
		if r.kind == npaAlias {
			r = r.sub
		}
		var rng string
		switch r.kind {
		case npaGit:
			if r.gitRange == "" {
				continue
			}
			rng = r.gitRange
		case npaRange, npaVersion:
			rng = r.fetch
		default:
			// A tag, a file, a directory or a URL: nothing to compare.
			return rule
		}
		ok, err := intersectsRange(rng, rule.keySpec, semverOptions{})
		if err != nil {
			s.top.fail(fmt.Errorf("override %s for %s@%s: %w", rule.key, e.name, raw, err))
			return s
		}
		if ok {
			return rule
		}
	}
	return s
}

// isEqual is OverrideSet#isEqual: the same key and value, the same rules
// below, and equal parents.
func (s *overrideSet) isEqual(o *overrideSet) bool {
	if s == o {
		return true
	}
	if s == nil || o == nil {
		return false
	}
	if s.key != o.key || s.value != o.value || !s.childrenAreEqual(o) {
		return false
	}
	if s.parent == nil {
		return o.parent == nil
	}
	return s.parent.isEqual(o.parent)
}

func (s *overrideSet) childrenAreEqual(o *overrideSet) bool {
	if len(s.children) != len(o.children) {
		return false
	}
	for _, c := range s.children {
		oc := o.byKey[c.key]
		if oc == nil || c.value != oc.value || !c.childrenAreEqual(oc) {
			return false
		}
	}
	return true
}

// findSpecificOverrideSet is OverrideSet.findSpecificOverrideSet: of two
// sets one of which is the other's ancestor, the descendant; of others,
// the nearest common ancestor, or conflict when their rules conflict.
func findSpecificOverrideSet(first, second *overrideSet) (set *overrideSet, conflict bool) {
	for s := second; s != nil; s = s.parent {
		if s.isEqual(first) {
			return second, false
		}
	}
	for s := first; s != nil; s = s.parent {
		if s.isEqual(second) {
			return first, false
		}
	}
	if haveConflictingRules(first, second) {
		return nil, true
	}
	for a := first; a != nil; a = a.parent {
		for b := second; b != nil; b = b.parent {
			if a.isEqual(b) {
				return a, false
			}
		}
	}
	return nil, false
}

// haveConflictingRules is OverrideSet.haveConflictingRules: a key both
// sets have a rule for, with values that are ranges or versions that do
// not intersect.
func haveConflictingRules(first, second *overrideSet) bool {
	byKey := map[string]*overrideSet{}
	for _, r := range second.ruleset() {
		byKey[r.key] = r
	}
	for _, r1 := range first.ruleset() {
		r2 := byKey[r1.key]
		if r2 == nil || r1 == r2 || r1.isEqual(r2) {
			continue
		}
		if strings.HasPrefix(r1.value, "$") || strings.HasPrefix(r2.value, "$") {
			continue
		}
		a, err := npaResolve(r1.name, r1.value)
		if err != nil {
			continue
		}
		b, err := npaResolve(r2.name, r2.value)
		if err != nil {
			continue
		}
		if (a.kind == npaRange || a.kind == npaVersion) && (b.kind == npaRange || b.kind == npaVersion) {
			if ok, err := intersectsRange(a.fetch, b.fetch, semverOptions{}); err == nil && !ok {
				return true
			}
		}
	}
	return false
}

// doOverrideSetsConflict is OverrideSet.doOverrideSetsConflict.
func doOverrideSetsConflict(first, second *overrideSet) bool {
	key := [2]*overrideSet{first, second}
	if c, ok := first.top.conflicts[key]; ok {
		return c
	}
	_, conflict := findSpecificOverrideSet(first, second)
	c := conflict && haveConflictingRules(first, second)
	first.top.conflicts[key] = c
	return c
}

// overriddenSpec is Edge#spec: the value of the edge's rule when the
// rule is for the edge's package (a $reference is the spec the root
// package, else the dependent, gives that dependency), else the spec as
// written.
func (e *edge) overriddenSpec() (string, error) {
	o := e.overrides
	if o == nil || o.value == "" || o.value == "*" || o.name != e.name {
		return e.rawSpec, nil
	}
	ref, isRef := strings.CutPrefix(o.value, "$")
	if !isRef {
		return o.value, nil
	}
	if s := referencedSpec(o.top.pkg, ref); s != "" {
		return s, nil
	}
	if s := referencedSpec(e.from.m, ref); s != "" {
		return s, nil
	}
	return "", fmt.Errorf("Unable to resolve reference %s", o.value)
}

// referencedSpec is Edge's #calculateReferentialOverrideSpec.
func referencedSpec(m *manifest, ref string) string {
	if m == nil {
		return ""
	}
	for _, deps := range []map[string]string{m.DevDependencies, m.OptionalDependencies, m.Dependencies, m.PeerDependencies} {
		if s := deps[ref]; s != "" {
			return s
		}
	}
	return ""
}

// setOverrides gives e the set and the spec it makes.
func (e *edge) setOverrides(set *overrideSet) {
	e.overrides = set
	spec, err := e.overriddenSpec()
	switch {
	case err != nil:
		e.spec, e.ds, e.specErr = e.rawSpec, nil, err
	case spec == e.rawSpec || validPackageName(e.name) != nil:
		e.spec, e.ds, e.specErr = e.rawSpec, e.rawDS, e.rawErr
	default:
		e.spec = spec
		e.ds, e.specErr = parseDepSpec(e.name, spec)
	}
}

// overridesConflict is the last check of Edge#error: the set of e and
// that of the node it resolves to, which has dependencies, conflict.
func overridesConflict(e *edge, to *node) bool {
	return e.overrides != nil && to.overrides != nil && len(to.edges) > 0 &&
		doOverrideSetsConflict(e.overrides, to.overrides)
}

// assertRootOverrides is Node#assertRootOverrides: a rule may not change
// the spec of a dependency of the root.
func assertRootOverrides(root *node) error {
	if root.overrides == nil {
		return nil
	}
	for _, name := range root.edgeNames {
		e := root.edges[name]
		if e.specErr == nil && e.spec != e.rawSpec && !strings.HasPrefix(e.spec, "$") {
			return &overrideError{name: name, rawSpec: e.rawSpec}
		}
	}
	return nil
}

// overrideError is npm's EOVERRIDE.
type overrideError struct{ name, rawSpec string }

func (e *overrideError) Error() string {
	return fmt.Sprintf("Override for %s@%s conflicts with direct dependency", e.name, e.rawSpec)
}

// errOverridesUnsettled reports override sets that keep changing each
// other, which Arborist would recurse on without end.
var errOverridesUnsettled = errors.New("the override sets of the tree do not settle")

// reloadEdge is Edge#reload: e's set from its dependent's, and the node it
// resolves to, which gains or loses e as an edge in.
func (t *tree) reloadEdge(e *edge, hard bool) {
	from := e.from
	var newSet, oldSet *overrideSet
	update := false
	if from.overrides != nil {
		newSet = from.overrides.edgeRule(e)
		if !newSet.isEqual(e.overrides) {
			update = true
			oldSet = e.overrides
			e.setOverrides(newSet)
		}
	} else if e.overrides != nil {
		e.setOverrides(nil)
	}
	var to *node
	if (!from.detached || from.isRoot) && !from.bundled(e.name) {
		to = resolve(from, e.name)
	}
	switch {
	case to != e.to:
		if e.to != nil {
			t.deleteEdgeIn(e.to, e)
		}
		e.to = to
		if to != nil {
			t.addEdgeIn(to, e)
		}
	case hard:
	case update && e.to != nil:
		t.updateOverridesEdgeInRemoved(e.to, oldSet)
		t.updateOverridesEdgeInAdded(e.to, newSet)
	}
}

// addEdgeIn is Node#addEdgeIn.
func (t *tree) addEdgeIn(n *node, e *edge) {
	if n.overrides == nil || !n.overrides.isEqual(e.overrides) {
		t.updateOverridesEdgeInAdded(n, e.overrides)
	}
	for _, x := range n.in {
		if x == e {
			return
		}
	}
	n.in = append(n.in, e)
}

// deleteEdgeIn is Node#deleteEdgeIn.
func (t *tree) deleteEdgeIn(n *node, e *edge) {
	for i, x := range n.in {
		if x == e {
			n.in = append(n.in[:i:i], n.in[i+1:]...)
			break
		}
	}
	if e.overrides != nil {
		t.updateOverridesEdgeInRemoved(n, e.overrides)
	}
}

// updateOverridesEdgeInAdded is Node#updateOverridesEdgeInAdded: the node
// takes the more specific of its set and the new edge's; when the two
// conflict it keeps its own.
func (t *tree) updateOverridesEdgeInAdded(n *node, other *overrideSet) {
	if other == nil {
		return
	}
	if n.overrides == nil {
		n.overrides = other
		t.recalculateOutEdgesOverrides(n)
		return
	}
	if n.overrides.isEqual(other) {
		return
	}
	if set, _ := findSpecificOverrideSet(n.overrides, other); set != nil && !n.overrides.isEqual(set) {
		n.overrides = set
		t.recalculateOutEdgesOverrides(n)
	}
}

// updateOverridesEdgeInRemoved is Node#updateOverridesEdgeInRemoved: when
// the edge that went had the node's set, the node takes the most specific
// set of the edges left.
func (t *tree) updateOverridesEdgeInRemoved(n *node, other *overrideSet) {
	if n.overrides == nil || !n.overrides.isEqual(other) {
		return
	}
	var set *overrideSet
	for _, e := range n.in {
		if set != nil && e.overrides != nil {
			set, _ = findSpecificOverrideSet(e.overrides, set)
		} else {
			set = e.overrides
		}
	}
	if n.overrides.isEqual(set) {
		return
	}
	n.overrides = set
	if set != nil {
		t.recalculateOutEdgesOverrides(n)
	}
}

// recalculateOutEdgesOverrides is Node#recalculateOutEdgesOverrides, and
// Link's: a link hands its set to its target when a rule of the set
// applies somewhere below the target.
func (t *tree) recalculateOutEdgesOverrides(n *node) {
	if n.detached && !n.isRoot {
		return
	}
	if t.overrideDepth > 10000 {
		t.overrides.top.fail(errOverridesUnsettled)
		return
	}
	t.overrideDepth++
	defer func() { t.overrideDepth-- }()
	if n.link != nil {
		if n.overrides != nil && overrideMatchesSubtree(n.overrides, n.link) {
			t.updateOverridesEdgeInAdded(n.link, n.overrides)
		}
		return
	}
	for _, name := range n.edgeNames {
		e := n.edges[name]
		t.reloadEdge(e, true)
		if e.to != nil {
			t.updateOverridesEdgeInAdded(e.to, e.overrides)
		}
	}
	if t.overridesChanged != nil {
		t.overridesChanged(n)
	}
}

// overrideMatchesSubtree is link.js's: a rule of set applies to an edge
// reachable from target.
func overrideMatchesSubtree(set *overrideSet, target *node) bool {
	seen := map[*node]bool{}
	stack := []*node{target}
	for len(stack) > 0 {
		n := stack[len(stack)-1].target()
		stack = stack[:len(stack)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		for _, name := range n.edgeNames {
			e := n.edges[name]
			if set.edgeRule(e).name == e.name {
				return true
			}
			if e.to != nil {
				stack = append(stack, e.to)
			}
		}
	}
	return false
}

// reloadNamed is Node#_reloadNamedEdges(name) of scope: the edges of that
// name of the nodes below scope that now resolve to another node.
func (t *tree) reloadNamed(scope *node, name string) {
	var deps []*node
	for d := range t.dependents[name] {
		if (!d.detached || d.isRoot) && d.isDescendantOf(scope) {
			deps = append(deps, d)
		}
	}
	sort.Slice(deps, func(i, j int) bool { return localeCompare(deps[i].location(), deps[j].location()) < 0 })
	for _, d := range deps {
		e := d.edges[name]
		if e == nil {
			continue
		}
		var to *node
		if !d.bundled(name) {
			to = resolve(d, name)
		}
		if to != e.to {
			t.reloadEdge(e, true)
		}
	}
}

// reloadSubtree reloads the edges of n and of the nodes below it.
func (t *tree) reloadSubtree(n *node) {
	t.walk(n, func(c *node) {
		for _, name := range c.edgeNames {
			t.reloadEdge(c.edges[name], false)
		}
	})
}

// dropEdges takes the edges of n, a node leaving the tree, from the nodes
// they resolve to.
func (t *tree) dropEdges(n *node) {
	for _, name := range n.edgeNames {
		e := n.edges[name]
		if to := e.to; to != nil {
			t.deleteEdgeIn(to, e)
			e.to = nil
		}
	}
}

// overridden is Node#overridden: the node's version is an override's
// value that an edge into it got from a rule its dependent's set does not
// have.
func overridden(n *node) bool {
	o := n.overrides
	if o == nil || o.value == "" || o.name != n.name {
		return false
	}
	for _, e := range n.in {
		if e.overrides != nil && e.overrides.name == n.name && e.overrides.value == n.version() &&
			!e.overrides.isEqual(e.from.overrides) {
			return true
		}
	}
	return false
}
