package registry

import (
	"container/heap"
	"context"
	"fmt"
	"sort"
	"strings"
)

// The tree of an install is laid out as npm's Arborist lays out its ideal
// tree (lib/arborist/build-ideal-tree.js, place-dep.js, can-place-dep.js,
// calc-dep-flags.js): each problem edge (missing, invalid, or explicitly
// requested) gets the version npm-pick-manifest picks, which goes as close
// to the root as it can without conflicting with what is there, replacing
// an older version where every dependent accepts the newer one, and
// nested under its dependent otherwise. Peer sets are not placed as a
// unit, as Arborist does: a peer dependency goes beside its dependent like
// any other, and a conflict is reported rather than resolved.

type edgeType int

const (
	edgeProd edgeType = iota
	edgeDev
	edgeOptional
	edgePeer
	edgePeerOptional
)

func (t edgeType) optional() bool { return t == edgeOptional || t == edgePeerOptional }
func (t edgeType) peer() bool     { return t == edgePeer || t == edgePeerOptional }

// edge is a dependency of a node: the spec of the package of the name
// that node_modules resolution finds from the node.
type edge struct {
	from *node
	name string
	// spec is the spec in effect: an override's (see overrides.go), else
	// rawSpec, the one the manifest gives.
	spec, rawSpec string
	typ           edgeType
	ds            *depSpec
	specErr       error
	rawDS         *depSpec
	rawErr        error
	// overrides is the override set that applies to the edge, and to the
	// node it resolves to, which the tree tracks while it has overrides.
	overrides *overrideSet
	to        *node
}

// node is a package in the tree, or the project's root.
type node struct {
	name      string // the directory name under node_modules
	m         *manifest
	resolved  string
	integrity string
	parent    *node
	children  map[string]*node
	isRoot    bool
	// link is a link's target: a node placed where it would nest inside
	// an ancestor of the same package and version, which a symbolic link
	// to that ancestor stands for (Arborist's answer to cycles).
	link *node

	edges     map[string]*edge
	edgeNames []string

	dev, optional, devOptional, peer, extraneous bool
	// inert marks a node that is not installed: an optional package for
	// another platform or Node version, or one whose resolution failed,
	// and what only it needs.
	inert    bool
	detached bool

	// overrides is the override set that applies to the node, and in the
	// edges that resolve to it, in the order they came.
	overrides *overrideSet
	in        []*edge
}

func (n *node) target() *node {
	if n.link != nil {
		return n.link
	}
	return n
}

func (n *node) pkgName() string {
	t := n.target()
	if t.m != nil && t.m.Name != "" {
		return t.m.Name
	}
	return t.name
}

func (n *node) version() string {
	if t := n.target(); t.m != nil {
		return t.m.Version
	}
	return ""
}

func (n *node) location() string {
	if n.isRoot {
		return ""
	}
	if n.parent.isRoot {
		return "node_modules/" + n.name
	}
	return n.parent.location() + "/node_modules/" + n.name
}

func (n *node) depth() int {
	d := 0
	for p := n; !p.isRoot; p = p.parent {
		d++
	}
	return d
}

func (n *node) isDescendantOf(t *node) bool {
	for p := n; p != nil; p = p.parent {
		if p == t {
			return true
		}
	}
	return false
}

// matches is Arborist's Node#matches: the same package at the same
// version.
func (n *node) matches(o *node) bool {
	if n == o {
		return true
	}
	if n.name != o.name {
		return false
	}
	a, b := n.target(), o.target()
	if a.integrity != "" && b.integrity != "" {
		return a.integrity == b.integrity
	}
	if a.resolved != "" && b.resolved != "" {
		return a.resolved == b.resolved
	}
	return a.pkgName() == b.pkgName() && a.version() != "" && a.version() == b.version()
}

// bundled reports whether the node's tarball carries its dependency name.
func (n *node) bundled(name string) bool {
	if n.isRoot || n.m == nil {
		return false
	}
	for _, b := range n.m.Bundled {
		if b == name {
			return true
		}
	}
	return false
}

// loadEdges makes the node's edges from its manifest, in Arborist's order:
// a later type overrides an earlier one of the same name.
func (n *node) loadEdges() {
	n.edges = map[string]*edge{}
	n.edgeNames = nil
	if n.link != nil || n.m == nil {
		return
	}
	add := func(deps map[string]string, typ edgeType, include func(string) bool) {
		for name, spec := range deps {
			if include != nil && !include(name) {
				continue
			}
			e := &edge{from: n, name: name, spec: spec, rawSpec: spec, typ: typ}
			if err := validPackageName(name); err != nil {
				e.rawErr = err
			} else {
				e.rawDS, e.rawErr = parseDepSpec(name, spec)
			}
			e.ds, e.specErr = e.rawDS, e.rawErr
			n.edges[name] = e
		}
	}
	m := n.m
	add(m.PeerDependencies, edgePeer, func(name string) bool { return !m.PeerOptional[name] })
	add(m.PeerDependencies, edgePeerOptional, func(name string) bool { return m.PeerOptional[name] })
	add(m.Dependencies, edgeProd, nil)
	add(m.OptionalDependencies, edgeOptional, nil)
	if n.isRoot {
		add(m.DevDependencies, edgeDev, nil)
	}
	for name := range n.edges {
		n.edgeNames = append(n.edgeNames, name)
	}
	sort.Slice(n.edgeNames, func(i, j int) bool { return localeCompare(n.edgeNames[i], n.edgeNames[j]) < 0 })
	if n.overrides != nil {
		for _, name := range n.edgeNames {
			e := n.edges[name]
			e.setOverrides(n.overrides.edgeRule(e))
		}
	}
}

// resolve is node_modules resolution of name from n.
func resolve(n *node, name string) *node {
	for p := n; p != nil; p = p.parent {
		if c := p.children[name]; c != nil {
			return c
		}
	}
	return nil
}

// specOK is Arborist's Edge#satisfiedBy: whether n meets e's spec. Under
// an override rule for a range of versions, a node that meets only the
// spec as written must be outside that range.
func specOK(e *edge, n *node) bool {
	if n == nil {
		return false
	}
	t := n.target()
	met := func(ds *depSpec, err error) bool {
		return err == nil && ds.satisfiedBy(t.pkgName(), t.version(), t.resolved)
	}
	if e.overrides == nil || e.overrides.keySpec == "" {
		return met(e.ds, e.specErr)
	}
	if met(e.ds, e.specErr) {
		return true
	}
	if !met(e.rawDS, e.rawErr) {
		return false
	}
	return !met(parseDepSpec(e.name, e.overrides.keySpec))
}

// valid is Arborist's Edge#valid: the node e resolves to meets it, or
// there is none and e is optional. A peer dependency inside its
// dependent's own node_modules is invalid: peers must be its siblings.
func valid(e *edge) bool {
	to := resolve(e.from, e.name)
	if to == nil {
		return e.typ.optional()
	}
	if e.typ.peer() && to.parent == e.from && !e.from.isRoot {
		return false
	}
	return specOK(e, to) && !overridesConflict(e, to)
}

// tree holds the nodes of an install and indexes who depends on a name.
type tree struct {
	root       *node
	dependents map[string]map[*node]struct{}
	links      map[*node]struct{}

	// overrides is the root's override set: when there is one, each
	// change of the tree updates the sets of its edges and nodes.
	overrides *overrideSet
	// overridesChanged is told of a node whose set changed.
	overridesChanged func(*node)
	overrideDepth    int
}

func newTree(root *node) *tree {
	t := &tree{root: root, dependents: map[string]map[*node]struct{}{}, links: map[*node]struct{}{}, overrides: root.overrides}
	t.index(root)
	return t
}

func (t *tree) index(n *node) {
	if n.link != nil {
		t.links[n] = struct{}{}
	}
	for name := range n.edges {
		set := t.dependents[name]
		if set == nil {
			set = map[*node]struct{}{}
			t.dependents[name] = set
		}
		set[n] = struct{}{}
	}
}

func (t *tree) unindex(n *node) {
	delete(t.links, n)
	for name := range n.edges {
		delete(t.dependents[name], n)
	}
}

// reindex refreshes n's entries after its edges change.
func (t *tree) reindex(n *node, oldNames []string) {
	for _, name := range oldNames {
		delete(t.dependents[name], n)
	}
	t.index(n)
}

// attach puts n, with its subtree, at parent.
func (t *tree) attach(n, parent *node) {
	if parent.children == nil {
		parent.children = map[string]*node{}
	}
	parent.children[n.name] = n
	n.parent = parent
	t.walk(n, func(c *node) {
		c.detached = false
		t.index(c)
	})
	if t.overrides != nil {
		t.reloadSubtree(n)
		t.reloadNamed(parent, n.name)
	}
}

// detach removes n and its subtree from the tree.
func (t *tree) detach(n *node) {
	parent := n.parent
	if parent != nil && parent.children[n.name] == n {
		delete(parent.children, n.name)
	}
	t.walk(n, func(c *node) {
		c.detached = true
		t.unindex(c)
	})
	if t.overrides != nil {
		t.walk(n, t.dropEdges)
		if parent != nil {
			t.reloadNamed(parent, n.name)
		}
	}
}

// replace puts n where old is; old's children become n's.
func (t *tree) replace(old, n *node) {
	parent := old.parent
	parent.children[n.name] = n
	n.parent = parent
	n.children = old.children
	for _, c := range n.children {
		c.parent = n
	}
	old.children = nil
	old.detached = true
	t.unindex(old)
	n.detached = false
	t.index(n)
	if t.overrides != nil {
		t.dropEdges(old)
		for _, name := range n.edgeNames {
			t.reloadEdge(n.edges[name], false)
		}
		t.reloadNamed(parent, n.name)
	}
}

// walk visits n and its subtree in location order.
func (t *tree) walk(n *node, visit func(*node)) {
	visit(n)
	for _, c := range sortedChildren(n) {
		t.walk(c, visit)
	}
}

func sortedChildren(n *node) []*node {
	out := make([]*node, 0, len(n.children))
	for _, c := range n.children {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return localeCompare(out[i].name, out[j].name) < 0 })
	return out
}

// nodes returns the tree's nodes but the root, in location order.
func (t *tree) nodes() []*node {
	var out []*node
	t.walk(t.root, func(n *node) {
		if !n.isRoot {
			out = append(out, n)
		}
	})
	return out
}

// edgesIn returns the edges that resolve to n, links to n included.
func (t *tree) edgesIn(n *node) []*edge {
	var out []*edge
	collect := func(to *node) {
		for from := range t.dependents[to.name] {
			if from.detached && !from.isRoot {
				continue
			}
			if e := from.edges[to.name]; e != nil && !from.bundled(to.name) && resolve(from, to.name) == to {
				out = append(out, e)
			}
		}
	}
	collect(n)
	for l := range t.links {
		if l.link == n && !l.detached {
			collect(l)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if c := localeCompare(out[i].from.location(), out[j].from.location()); c != 0 {
			return c < 0
		}
		return out[i].name < out[j].name
	})
	return out
}

type placement int

const (
	placeConflict placement = iota
	placeOK
	placeKeep
	placeReplace
)

// resolveFailure is an edge whose package could not be resolved.
type resolveFailure struct {
	e   *edge
	err error
}

// builder builds the ideal tree.
type builder struct {
	ctx      context.Context
	c        *client
	t        *tree
	platform platform
	// pins are the versions an old (version 1) lockfile pinned, which
	// edges keep where they satisfy them.
	pins     map[string][]string
	explicit map[string]bool

	queue    nodeHeap
	seen     map[*node]bool
	failures map[*edge]error
	warnings []string
	warned   map[string]bool
}

func (b *builder) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !b.warned[msg] {
		b.warned[msg] = true
		b.warnings = append(b.warnings, msg)
	}
}

func (b *builder) explicitEdge(e *edge) bool {
	return e.from.isRoot && b.explicit[e.name]
}

// build lays out the tree: the problem edges of the root, of every node
// with an invalid edge, and of every node placed are resolved, shallowest
// node first.
func (b *builder) build() error {
	b.seen = map[*node]bool{}
	b.failures = map[*edge]error{}
	if b.warned == nil {
		b.warned = map[string]bool{}
	}
	// A node whose override set changes after it was processed may have
	// edges the new set makes invalid: it is processed again.
	b.t.overridesChanged = func(n *node) {
		if n.isRoot || n.detached || n.link != nil {
			return
		}
		for _, name := range n.edgeNames {
			if !n.bundled(name) && !valid(n.edges[name]) {
				delete(b.seen, n)
				heap.Push(&b.queue, n)
				return
			}
		}
	}
	defer func() { b.t.overridesChanged = nil }()
	b.prune()
	heap.Push(&b.queue, b.t.root)
	for _, n := range b.t.nodes() {
		for _, name := range n.edgeNames {
			if !n.bundled(name) && !valid(n.edges[name]) {
				heap.Push(&b.queue, n)
				break
			}
		}
	}
	for b.queue.Len() > 0 {
		if err := b.ctx.Err(); err != nil {
			return err
		}
		if b.t.overrides != nil && b.t.overrides.top.err != nil {
			return b.t.overrides.top.err
		}
		n := heap.Pop(&b.queue).(*node)
		if (n.detached && !n.isRoot) || b.seen[n] {
			continue
		}
		b.seen[n] = true
		b.step(n)
	}
	b.prune()
	if b.t.overrides != nil && b.t.overrides.top.err != nil {
		return b.t.overrides.top.err
	}
	return nil
}

func (b *builder) step(n *node) {
	problems := b.problemEdges(n)
	for _, e := range problems {
		b.c.prefetch(e.ds.pkgName)
	}
	type task struct {
		e   *edge
		dep *node
	}
	var tasks []task
	for _, e := range problems {
		dep, err := b.nodeFor(e)
		if err != nil {
			b.failures[e] = err
			continue
		}
		delete(b.failures, e)
		tasks = append(tasks, task{e, dep})
	}
	for _, tk := range tasks {
		if n.detached && !n.isRoot {
			return
		}
		if !b.explicitEdge(tk.e) && valid(tk.e) && resolve(n, tk.e.name) != nil {
			continue
		}
		b.place(tk.e, tk.dep)
	}
}

// problemEdges is Arborist's #problemEdges: the edges of n that are
// missing (but for optional peers), invalid, or explicitly requested; the
// ones the node's tarball bundles are its own.
func (b *builder) problemEdges(n *node) []*edge {
	var out []*edge
	for _, name := range n.edgeNames {
		e := n.edges[name]
		if n.bundled(name) {
			continue
		}
		to := resolve(n, name)
		if e.specErr != nil {
			if to == nil || !specOK(e, to) {
				b.failures[e] = e.specErr
			}
			continue
		}
		switch {
		case to == nil:
			if e.typ == edgePeerOptional && !b.explicitEdge(e) {
				continue
			}
		case !valid(e):
		case b.explicitEdge(e):
		default:
			continue
		}
		out = append(out, e)
	}
	return out
}

// nodeFor resolves e to a new node: the version an old lockfile pinned
// when it meets the spec, else the version npm-pick-manifest picks.
func (b *builder) nodeFor(e *edge) (*node, error) {
	ds := e.ds
	p, err := b.c.packument(b.ctx, ds.pkgName)
	if err != nil {
		return nil, err
	}
	var m *manifest
	if !b.explicitEdge(e) {
		var best *semVer
		for _, version := range b.pins[ds.pkgName] {
			pm := p.manifest(version)
			if pm == nil || pm.Tarball == "" || !ds.satisfiedBy(ds.pkgName, version, pm.Tarball) {
				continue
			}
			v, err := parseVersion(version, true)
			if err != nil {
				continue
			}
			if best == nil || compareVersions(v, best) > 0 {
				best, m = v, pm
			}
		}
	}
	if m == nil {
		if m, err = pickManifest(p, ds.fetch); err != nil {
			return nil, err
		}
	}
	if m.Tarball == "" {
		return nil, fmt.Errorf("%s@%s has no tarball in the registry", ds.pkgName, m.Version)
	}
	if ds.alias && m.Name != ds.pkgName {
		m2 := *m
		m2.Name = ds.pkgName
		m = &m2
	}
	if m.Deprecated != "" {
		b.warn("deprecated %s@%s: %s", m.Name, m.Version, m.Deprecated)
	}
	// The new node takes the edge's override set, as Arborist's does from
	// the virtual root it is loaded in.
	dep := &node{name: e.name, m: m, resolved: m.Tarball, integrity: m.Integrity, overrides: e.overrides}
	dep.loadEdges()
	return dep, nil
}

// startNode is where the search for a place for e's dependency starts:
// its dependent, or for a peer the dependent's parent (the deepest place
// both share), as Arborist's deepestNestingTarget finds it.
func deepestNestingTarget(from *node, name string) *node {
	for t := from; t != nil; t = t.parent {
		if t.isRoot {
			return t
		}
		if te := t.edges[name]; te == nil || !te.typ.peer() {
			return t
		}
	}
	return from
}

// place puts dep, the resolution of e, at the shallowest place before the
// first conflict on the way from e's dependent to the root.
func (b *builder) place(e *edge, dep *node) {
	name := e.name
	var target *node
	result := placeConflict
	for t := deepestNestingTarget(e.from, name); t != nil; t = t.parent {
		if !t.isRoot {
			if te := t.edges[name]; te != nil && te.typ.peer() {
				continue
			}
		}
		r := b.canPlace(t, e, dep)
		if r == placeConflict {
			break
		}
		target, result = t, r
	}
	switch result {
	case placeConflict:
		found := "nothing"
		if to := resolve(e.from, name); to != nil {
			found = to.pkgName() + "@" + to.version()
		}
		kind := "dependency"
		if e.typ.peer() {
			kind = "peer dependency"
		}
		b.warn("could not place the %s %s@%s of %s: found %s, which conflicts", kind, name, e.spec, describe(e.from), found)
	case placeKeep:
		// What the kept node makes a needless copy below goes.
		b.pruneDedupable(target, true, b.explicitEdge(e))
	case placeOK:
		// A package that would nest inside an ancestor of the same
		// package and version is a link to that ancestor.
		for p := target; p != nil && !p.isRoot; p = p.parent {
			if p.link == nil && p.matches(dep) {
				link := &node{name: name, link: p}
				link.loadEdges()
				b.t.attach(link, target)
				return
			}
		}
		b.t.attach(dep, target)
		b.dedupeAfterPlace(e, dep, target)
		b.afterPlace(e, dep, false)
	case placeReplace:
		old := target.children[name]
		oldDeps := b.oldDeps(old, dep)
		b.t.replace(old, dep)
		b.pruneForReplacement(dep, oldDeps)
		b.dedupeAfterPlace(e, dep, target)
		b.afterPlace(e, dep, true)
	}
}

// oldDeps is the start of PlaceDep#replaceOldDep: the nodes old's
// dependencies that dep does not have resolve to, with what only they
// need.
func (b *builder) oldDeps(old, dep *node) []*node {
	var out []*node
	for _, name := range old.edgeNames {
		if _, ok := dep.edges[name]; ok || old.bundled(name) {
			continue
		}
		to := resolve(old, name)
		if to == nil {
			continue
		}
		for d := range b.gatherDepSet([]*node{to}, func(e *edge, n *node) bool { return n != to }) {
			out = append(out, d)
		}
	}
	return out
}

// pruneForReplacement is PlaceDep#pruneForReplacement: what the new node's
// invalid dependencies and the old node's own ones resolve to goes, but
// for what other nodes validly depend on.
func (b *builder) pruneForReplacement(n *node, oldDeps []*node) {
	var invalid []*node
	for _, name := range n.edgeNames {
		if n.bundled(name) {
			continue
		}
		if to := resolve(n, name); to != nil && !valid(n.edges[name]) {
			invalid = append(invalid, to)
		}
	}
	for _, d := range oldDeps {
		for x := range b.gatherDepSet([]*node{d}, func(e *edge, to *node) bool { return to != d && valid(e) }) {
			invalid = append(invalid, x)
		}
	}
	set := b.gatherDepSet(invalid, func(e *edge, to *node) bool { return e.from != n && to != n && valid(e) })
	gone := make([]*node, 0, len(set))
	for d := range set {
		gone = append(gone, d)
	}
	sort.Slice(gone, func(i, j int) bool { return localeCompare(gone[i].location(), gone[j].location()) < 0 })
	for _, d := range gone {
		if !d.detached {
			b.t.detach(d)
		}
	}
}

// dedupeAfterPlace is the end of PlaceDep's placement: the copies of the
// package below the new node's place that it, or another one, can stand
// in for go.
func (b *builder) dedupeAfterPlace(e *edge, placed, target *node) {
	explicit := b.explicitEdge(e)
	if valid(e) {
		if to := resolve(e.from, e.name); to != nil && to != placed {
			b.pruneDedupable(to, false, explicit)
		}
	}
	var named []*node
	b.t.walk(target, func(n *node) {
		if n.name == e.name && !n.isRoot {
			named = append(named, n)
		}
	})
	for _, n := range named {
		if n.detached {
			continue
		}
		b.pruneDedupable(n, false, explicit)
		if !n.detached {
			for _, kid := range sortedChildren(n) {
				b.pruneDedupable(kid, false, explicit)
			}
		}
	}
}

// pruneDedupable is PlaceDep#pruneDedupable: n goes, with what only it
// needs, when canDedupe says the node its grandparent resolves can stand
// in for it; else, when descend is set, the same for the nodes below it.
func (b *builder) pruneDedupable(n *node, descend, explicit bool) {
	if n.detached && !n.isRoot {
		return
	}
	if b.canDedupe(n, explicit) {
		set := b.gatherDepSet([]*node{n}, func(e *edge, to *node) bool { return to != n && valid(e) })
		gone := make([]*node, 0, len(set))
		for d := range set {
			gone = append(gone, d)
		}
		sort.Slice(gone, func(i, j int) bool { return localeCompare(gone[i].location(), gone[j].location()) < 0 })
		for _, d := range gone {
			if !d.detached {
				b.t.detach(d)
			}
		}
		return
	}
	if descend {
		for _, c := range sortedChildren(n) {
			b.pruneDedupable(c, true, explicit)
		}
	}
}

// canDedupe is Arborist's Node#canDedupe (without a preference to dedupe):
// a node below a top-level one can go when nothing depends on it, or when
// the node its grandparent resolves is the same package, or can replace
// it and has the same version, or a greater one where no override chose
// this one's, or an explicit request placed it.
func (b *builder) canDedupe(n *node, explicit bool) bool {
	if n.isRoot || n.parent == nil || n.parent.isRoot {
		return false
	}
	if len(b.t.edgesIn(n)) == 0 {
		return true
	}
	other := resolve(n.parent.parent, n.name)
	if other == nil {
		return false
	}
	if other.matches(n) {
		return true
	}
	if !b.canReplace(other, n) {
		return false
	}
	ov, err := parseVersion(other.version(), false)
	if err != nil {
		return false
	}
	nv, err := parseVersion(n.version(), false)
	if err != nil {
		return false
	}
	c := compareVersions(ov, nv)
	if c == 0 || c > 0 && !overridden(n) {
		return true
	}
	return explicit
}

func describe(n *node) string {
	if n.isRoot {
		return "the project"
	}
	return n.pkgName() + "@" + n.version()
}

// afterPlace queues the dependents dep does not satisfy, and dep.
func (b *builder) afterPlace(e *edge, dep *node, replaced bool) {
	for _, in := range b.t.edgesIn(dep) {
		if in == e || valid(in) {
			continue
		}
		if replaced {
			delete(b.seen, in.from)
		}
		if !b.seen[in.from] {
			heap.Push(&b.queue, in.from)
		}
	}
	heap.Push(&b.queue, dep)
	for _, name := range dep.edgeNames {
		if de := dep.edges[name]; de.ds != nil && !dep.bundled(name) {
			b.c.prefetch(de.ds.pkgName)
		}
	}
}

// canPlace is Arborist's CanPlaceDep for a dependency that is not placed
// with a peer set.
func (b *builder) canPlace(t *node, e *edge, dep *node) placement {
	name := e.name
	targetEdge := t.edges[name]
	current := t.children[name]
	if targetEdge != nil && targetEdge.typ.peer() && !t.isRoot {
		return placeConflict
	}
	if current == nil && targetEdge != nil && targetEdge != e && !specOK(targetEdge, dep) {
		return placeConflict
	}
	if current != nil {
		return b.canPlaceCurrent(t, e, dep, current)
	}
	// Placing dep here must not shadow what valid edges below resolve to.
	if t != e.from {
		if cur := resolve(t, name); cur != nil {
			for _, in := range b.t.edgesIn(cur) {
				if in.from.isDescendantOf(t) && valid(in) && !specOK(in, dep) {
					return placeConflict
				}
			}
		}
	}
	return placeOK
}

func (b *builder) canPlaceCurrent(t *node, e *edge, dep, current *node) placement {
	if dep.matches(current) && specOK(e, current) {
		return placeKeep
	}
	tryReplace := false
	if current.link == nil {
		if dv, err := parseVersion(dep.version(), true); err == nil {
			if cv, err := parseVersion(current.version(), true); err == nil {
				tryReplace = compareVersions(dv, cv) >= 0
			}
		}
	}
	if tryReplace && b.canReplace(dep, current) {
		return placeReplace
	}
	preferDedupe := e.typ.peer()
	if specOK(e, current) && (!b.explicitEdge(e) || preferDedupe) {
		return placeKeep
	}
	if preferDedupe && !tryReplace && current.link == nil && b.canReplace(dep, current) {
		return placeReplace
	}
	if t != deepestNestingTarget(e.from, e.name) {
		return placeConflict
	}
	if !e.typ.peer() && t == e.from {
		return placeReplace
	}
	return placeConflict
}

// canReplace is Arborist's Node#canReplaceWith: every dependent of
// current, but those only current's own dependencies hold, accepts dep,
// and a current with dependencies has dep's override set.
func (b *builder) canReplace(dep, current *node) bool {
	if dep.pkgName() != current.pkgName() {
		return false
	}
	if len(current.edges) > 0 && !dep.overrides.isEqual(current.overrides) {
		return false
	}
	inside := b.gatherDepSet([]*node{current}, func(e *edge, to *node) bool {
		return to != current && valid(e)
	})
	for _, in := range b.t.edgesIn(current) {
		if inside[in.from] {
			continue
		}
		if !specOK(in, dep) {
			return false
		}
	}
	return true
}

// gatherDepSet is Arborist's gather-dep-set.js: the nodes of start and
// their dependencies (through edges filter accepts) that nothing outside
// the set depends on through such an edge.
func (b *builder) gatherDepSet(start []*node, filter func(e *edge, to *node) bool) map[*node]bool {
	set := map[*node]bool{}
	var order []*node
	add := func(n *node) {
		if !set[n] {
			set[n] = true
			order = append(order, n)
		}
	}
	for _, n := range start {
		add(n)
	}
	for i := 0; i < len(order); i++ {
		n := order[i]
		for _, name := range n.edgeNames {
			if n.bundled(name) {
				continue
			}
			if to := resolve(n, name); to != nil && filter(n.edges[name], to) {
				add(to)
			}
		}
	}
	for changed := true; changed && len(set) > 0; {
		changed = false
		for _, n := range order {
			if !set[n] {
				continue
			}
			for _, in := range b.t.edgesIn(n) {
				if !set[in.from] && filter(in, n) {
					delete(set, n)
					changed = true
					break
				}
			}
		}
	}
	return set
}

// prune removes the nodes nothing reaches from the root.
func (b *builder) prune() {
	reach := b.reachable(func(*edge) bool { return true }, func(*edge) bool { return true })
	for _, n := range b.t.nodes() {
		if !reach[n] && !n.detached {
			b.t.detach(n)
		}
	}
}

// reachable returns the nodes reachable from the root through a first
// edge first accepts and then edges follow accepts.
func (b *builder) reachable(first, follow func(*edge) bool) map[*node]bool {
	reach := map[*node]bool{}
	var queue []*node
	visit := func(n *node) {
		for n != nil && !reach[n] {
			reach[n] = true
			queue = append(queue, n)
			n = n.link
		}
	}
	root := b.t.root
	for _, name := range root.edgeNames {
		if e := root.edges[name]; first(e) && follow(e) {
			visit(resolve(root, name))
		}
	}
	for i := 0; i < len(queue); i++ {
		n := queue[i]
		for _, name := range n.edgeNames {
			if n.bundled(name) {
				continue
			}
			if e := n.edges[name]; follow(e) {
				visit(resolve(n, name))
			}
		}
	}
	return reach
}

// calcFlags computes the dev, optional, devOptional and peer flags as
// calc-dep-flags.js means them: a node is dev when only the root's
// devDependencies lead to it, optional when every path to it has an
// optional edge, devOptional when every path is dev or optional, and peer
// when every path has a peer edge; a node's ancestors lose a flag the
// node lacks, as their directories hold it.
func (b *builder) calcFlags() {
	all := b.t.nodes()
	any := func(*edge) bool { return true }
	notDev := func(e *edge) bool { return e.typ != edgeDev }
	notOptional := func(e *edge) bool { return !e.typ.optional() }
	notPeer := func(e *edge) bool { return !e.typ.peer() }
	reach := b.reachable(any, any)
	prod := b.reachable(notDev, any)
	required := b.reachable(any, notOptional)
	prodRequired := b.reachable(notDev, notOptional)
	nonPeer := b.reachable(any, notPeer)
	for _, n := range all {
		n.extraneous = !reach[n]
		n.dev = !prod[n]
		n.optional = !required[n]
		n.devOptional = !prodRequired[n]
		n.peer = !nonPeer[n]
	}
	for _, n := range all {
		for p := n.parent; p != nil && !p.isRoot; p = p.parent {
			p.dev = p.dev && n.dev
			p.optional = p.optional && n.optional
			p.devOptional = p.devOptional && n.devOptional
			p.peer = p.peer && n.peer
		}
	}
}

// optionalSet is Arborist's optional-set.js: an optional node, the
// dependents that require it up to the optional edges that lead there,
// and what only they need.
func (b *builder) optionalSet(n *node) map[*node]bool {
	if !n.optional {
		return nil
	}
	set := map[*node]bool{n: true}
	order := []*node{n}
	for i := 0; i < len(order); i++ {
		for _, in := range b.t.edgesIn(order[i]) {
			if !in.typ.optional() && !in.from.isRoot && !set[in.from] {
				set[in.from] = true
				order = append(order, in.from)
			}
		}
	}
	return b.gatherDepSet(order, func(e *edge, to *node) bool { return !e.typ.optional() })
}

// finish computes the flags, marks what is not installed, and reports the
// failures that make the install fail.
func (b *builder) finish() error {
	b.calcFlags()
	all := b.t.nodes()
	for _, n := range all {
		if n.link != nil {
			continue
		}
		if !n.optional {
			if !engineOK(n.m) {
				b.warn("unsupported engine for %s@%s: wants node %s (Ramune implements Node.js %s)", n.pkgName(), n.version(), n.m.Engines["node"], NodeVersion)
			}
			if !checkPlatform(n.m, b.platform) {
				return &platformError{pkg: n.pkgName() + "@" + n.version(), m: n.m, platform: b.platform}
			}
		} else if !n.inert && (!engineOK(n.m) || !checkPlatform(n.m, b.platform)) {
			for m := range b.optionalSet(n) {
				m.inert = true
			}
		}
	}
	var failed []*edge
	for e := range b.failures {
		failed = append(failed, e)
	}
	sort.Slice(failed, func(i, j int) bool {
		if c := localeCompare(failed[i].from.location(), failed[j].from.location()); c != 0 {
			return c < 0
		}
		return failed[i].name < failed[j].name
	})
	for _, e := range failed {
		err := b.failures[e]
		from := e.from
		switch {
		case from.detached && !from.isRoot, from.inert:
		case resolve(from, e.name) != nil && valid(e):
		case e.typ.optional():
			b.warn("skipped the optional dependency %s@%s of %s: %v", e.name, e.spec, describe(from), err)
		case !from.isRoot && from.optional:
			for m := range b.optionalSet(from) {
				m.inert = true
			}
			b.warn("skipped the optional package %s: its dependency %s@%s failed: %v", describe(from), e.name, e.spec, err)
		default:
			if from.isRoot {
				return err
			}
			return fmt.Errorf("%s (a dependency of %s): %w", e.name, describe(from), err)
		}
	}
	for _, n := range append([]*node{b.t.root}, all...) {
		if n.inert || n.link != nil {
			continue
		}
		for _, name := range n.edgeNames {
			e := n.edges[name]
			if n.bundled(name) || valid(e) || b.failures[e] != nil {
				continue
			}
			to := resolve(n, name)
			if to != nil && specOK(e, to) && overridesConflict(e, to) {
				// Arborist keeps such a node, and so leaves the edge
				// invalid.
				b.warn("the override rules for %s from %s conflict with those of the %s@%s it uses", name, describe(n), to.pkgName(), to.version())
				continue
			}
			if e.typ.peer() {
				found := "nothing"
				if to != nil {
					found = to.pkgName() + "@" + to.version()
				}
				b.warn("the peer dependency %s@%s of %s is not met: found %s", name, e.spec, describe(n), found)
				continue
			}
			return fmt.Errorf("could not lay out %s@%s for %s", name, e.spec, describe(n))
		}
	}
	return nil
}

// nodeHeap orders nodes as Arborist's queue does: shallower first, then by
// location.
type nodeHeap []*node

func (h nodeHeap) Len() int { return len(h) }
func (h nodeHeap) Less(i, j int) bool {
	di, dj := h[i].depth(), h[j].depth()
	if di != dj {
		return di < dj
	}
	return localeCompare(h[i].location(), h[j].location()) < 0
}
func (h nodeHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *nodeHeap) Push(x any)   { *h = append(*h, x.(*node)) }
func (h *nodeHeap) Pop() any {
	old := *h
	n := old[len(old)-1]
	*h = old[:len(old)-1]
	return n
}

// splitLocation returns the names of a lockfile location
// (node_modules/a/node_modules/@s/b → a, @s/b), or false for one that is
// not such a path of valid package names.
func splitLocation(loc string) ([]string, bool) {
	if loc == "" {
		return nil, false
	}
	var names []string
	rest := loc
	for rest != "" {
		after, ok := strings.CutPrefix(rest, "node_modules/")
		if !ok {
			return nil, false
		}
		name := after
		next := ""
		if i := strings.Index(after, "/node_modules/"); i >= 0 {
			name, next = after[:i], after[i+1:]
		}
		if validPackageName(name) != nil || strings.Count(name, "/") > 1 || strings.Contains(name, "/") && !strings.HasPrefix(name, "@") {
			return nil, false
		}
		names = append(names, name)
		rest = next
	}
	return names, true
}
