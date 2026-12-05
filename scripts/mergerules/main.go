// Command mergerules folds rslint's one-package-per-rule layout into the
// registry packages that list the rules. scripts/sync-rslint.sh runs it after
// copying rslint and rewriting its imports.
//
// Every Go package that refers to tsgo's AST types compiles its own copy of
// the generic instantiations reachable from them, about 43 MB of archive per
// package. With one package per rule that was over 20 GB of build cache; one
// package per registry pays it once.
//
// Each argument is target=parent, both relative to the module root: every
// package under parent, at any depth and except the -skip names, is merged
// into target. A target without Go files yet is created, named after its
// directory. A package's merged name is its path below parent with "/" as
// "_". Its files become <merged name>__<file>, embedded files included, with
// //go:embed lines rewritten to match. Package-level names that would clash in
// the merged package get a _<merged name> suffix, and imports of merged
// packages are rewritten. Anything the tool does not model (build constraints,
// cgo, dot imports, test files, files that are neither Go nor embedded by
// name, names that would be shadowed) stops it before it writes anything.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

func main() {
	skip := flag.String("skip", "", "comma-separated directory names under each parent to leave as they are")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/mergerules [-skip name,...] target=parent ...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(flag.Args(), strings.Split(*skip, ",")); err != nil {
		fmt.Fprintln(os.Stderr, "mergerules:", err)
		os.Exit(1)
	}
}

// pkg is a type-checked package of the main module.
type pkg struct {
	path  string
	dir   string
	full  bool // function bodies checked and info recorded
	files []*file
	types *types.Package
	info  *types.Info
	group *group // the group the package becomes part of, if any
	// mergedName is a merged package's path below its group's parent, with
	// "/" as "_": the prefix of its files and the suffix of renamed names.
	mergedName string
	// embeds are the files the package embeds, from the //go:embed patterns
	// of its Go files. Recorded for full packages only.
	embeds []string
}

type file struct {
	path string
	src  []byte
	ast  *ast.File
}

// group is a registry package and the rule packages merged into it.
type group struct {
	targetPath  string
	parentDir   string
	sourcePaths []string
	mergedNames map[string]string // by source path
	target      *pkg
	sources     []*pkg
}

func run(args, skip []string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	// filepath.WalkDir does not descend into a root that is a symlink, and
	// Getwd keeps a symlinked $PWD.
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return err
	}
	modPath, err := modulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		return err
	}
	// Only types are needed, and cgo would make the source importer run the
	// cgo tool on standard packages.
	build.Default.CgoEnabled = false
	fset := token.NewFileSet()
	l := &loader{
		fset:     fset,
		modPath:  modPath,
		root:     root,
		fallback: importer.ForCompiler(fset, "source", nil).(types.ImporterFrom),
		pkgs:     map[string]*pkg{},
		full:     map[string]bool{},
	}

	var groups []*group
	sourceOf := map[string]*group{}
	members := map[string]bool{}
	for _, arg := range args {
		target, parent, ok := strings.Cut(arg, "=")
		if !ok {
			return fmt.Errorf("argument %q is not target=parent", arg)
		}
		g := &group{targetPath: l.importPath(target), parentDir: filepath.Join(root, parent), mergedNames: map[string]string{}}
		targetDir := filepath.Join(root, target)
		err := filepath.WalkDir(g.parentDir, func(dir string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() || dir == g.parentDir {
				return err
			}
			name := d.Name()
			if slices.Contains(skip, name) || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
				return filepath.SkipDir
			}
			if dir == targetDir {
				return fmt.Errorf("%s is both the target and a package to merge into it", dir)
			}
			isPkg, err := checkSourceDir(dir)
			if err != nil || !isPkg {
				return err
			}
			sub, err := filepath.Rel(g.parentDir, dir)
			if err != nil {
				return err
			}
			p := l.importPath(filepath.Join(parent, sub))
			g.sourcePaths = append(g.sourcePaths, p)
			g.mergedNames[p] = strings.ReplaceAll(filepath.ToSlash(sub), "/", "_")
			sourceOf[p] = g
			members[p] = true
			return nil
		})
		if err != nil {
			return err
		}
		members[g.targetPath] = true
		groups = append(groups, g)
	}

	importers, err := findImporters(root, l, sourceOf, members)
	if err != nil {
		return err
	}
	for p := range members {
		l.full[p] = true
	}
	for p := range importers {
		l.full[p] = true
	}

	for _, g := range groups {
		if g.target, err = l.loadOrCreate(g.targetPath); err != nil {
			return err
		}
		g.target.group = g
		for _, sp := range g.sourcePaths {
			s, err := l.load(sp)
			if err != nil {
				return err
			}
			if err := checkEmbeds(s); err != nil {
				return err
			}
			s.mergedName = g.mergedNames[sp]
			s.group = g
			g.sources = append(g.sources, s)
		}
	}
	var outside []*pkg
	for _, ip := range slices.Sorted(mapKeys(importers)) {
		p, err := l.load(ip)
		if err != nil {
			return err
		}
		for _, name := range importers[ip] {
			if !slices.ContainsFunc(p.files, func(f *file) bool { return f.path == name }) {
				return fmt.Errorf("%s imports a merged package but is not part of the build here", name)
			}
		}
		outside = append(outside, p)
	}

	newName := map[types.Object]string{}
	for _, g := range groups {
		if err := planRenames(g, sourceOf, newName); err != nil {
			return err
		}
	}
	rw := &rewriter{fset: fset, sourceOf: sourceOf, newName: newName, field: map[*types.Var]string{}}
	var all []*pkg
	for _, g := range groups {
		all = append(append(all, g.target), g.sources...)
	}
	all = append(all, outside...)
	for _, p := range all {
		for id, obj := range p.info.Defs {
			// An embedded field is named after its type, so renaming the
			// type renames the field.
			if v, ok := obj.(*types.Var); ok && v.Embedded() {
				if nn, ok := newName[p.info.Uses[id]]; ok {
					rw.field[v] = nn
				}
			}
		}
	}

	outputs := map[string][]byte{}
	var errs []error
	for _, p := range all {
		for _, f := range p.files {
			out, err := rw.file(p, f)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			dst := f.path
			if g := p.group; g != nil && g.target != p {
				dst = filepath.Join(g.target.dir, p.mergedName+"__"+filepath.Base(f.path))
				if _, err := os.Stat(dst); err == nil || outputs[dst] != nil {
					errs = append(errs, fmt.Errorf("%s already exists", dst))
					continue
				}
				// The new name may end in _<GOOS>.go where the old one did not.
				if err := checkBuiltEverywhere(dst, out); err != nil {
					errs = append(errs, err)
					continue
				}
			} else if out == nil {
				continue // unchanged
			}
			outputs[dst] = out
		}
		if g := p.group; g != nil && g.target != p {
			for _, name := range p.embeds {
				dst := filepath.Join(g.target.dir, p.mergedName+"__"+name)
				if _, err := os.Stat(dst); err == nil || outputs[dst] != nil {
					errs = append(errs, fmt.Errorf("%s already exists", dst))
					continue
				}
				data, err := os.ReadFile(filepath.Join(p.dir, name))
				if err != nil {
					errs = append(errs, err)
					continue
				}
				outputs[dst] = data
			}
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	for _, g := range groups {
		if err := os.MkdirAll(g.target.dir, 0o755); err != nil {
			return err
		}
	}
	for _, dst := range slices.Sorted(mapKeys(outputs)) {
		if err := os.WriteFile(dst, outputs[dst], 0o644); err != nil {
			return err
		}
	}
	merged := 0
	for _, g := range groups {
		for _, s := range g.sources {
			if err := os.RemoveAll(s.dir); err != nil {
				return err
			}
			merged++
		}
		// Remove the directories left empty, up to and including parent.
		for _, s := range g.sources {
			for dir := filepath.Dir(s.dir); dir != g.target.dir; dir = filepath.Dir(dir) {
				if entries, err := os.ReadDir(dir); err != nil || len(entries) > 0 {
					break
				}
				if err := os.Remove(dir); err != nil {
					return err
				}
				if dir == g.parentDir {
					break
				}
			}
		}
	}
	fmt.Printf("mergerules: merged %d packages into %d, %d names suffixed\n", merged, len(groups), len(newName))
	return nil
}

// planRenames picks a new name for each package-level object of g's sources
// that would clash in the merged package: with another source, with the
// target, with a name a merged file imports, or with a predeclared identifier
// that another merged file uses.
func planRenames(g *group, sourceOf map[string]*group, newName map[types.Object]string) error {
	imported := map[string]bool{}
	for _, p := range append([]*pkg{g.target}, g.sources...) {
		for _, f := range p.files {
			for _, spec := range f.ast.Imports {
				path, _ := strconv.Unquote(spec.Path.Value)
				if sourceOf[path] == g {
					continue // removed by the merge
				}
				if spec.Name != nil {
					switch spec.Name.Name {
					case ".":
						return fmt.Errorf("%s: dot imports are not supported", p.position(spec.Pos()))
					case "_":
						continue
					}
				}
				pn := p.info.PkgNameOf(spec)
				if pn == nil {
					return fmt.Errorf("%s: no package name for import %s", p.position(spec.Pos()), path)
				}
				imported[pn.Name()] = true
			}
		}
	}
	taken := map[string]bool{}
	for _, n := range g.target.types.Scope().Names() {
		if imported[n] || types.Universe.Lookup(n) != nil {
			return fmt.Errorf("%s declares %s, which merged files see as an import or a predeclared identifier", g.targetPath, n)
		}
		taken[n] = true
	}
	count := map[string]int{}
	for _, s := range g.sources {
		for _, n := range s.types.Scope().Names() {
			count[n]++
		}
	}
	given := map[string]bool{}
	for _, s := range g.sources {
		suffix := "_" + s.mergedName
		scope := s.types.Scope()
		for _, n := range scope.Names() {
			if count[n] == 1 && !taken[n] && !imported[n] && types.Universe.Lookup(n) == nil {
				continue
			}
			nn := n + suffix
			if count[nn] > 0 || taken[nn] || imported[nn] || given[nn] || types.Universe.Lookup(nn) != nil {
				return fmt.Errorf("%s: cannot rename %s to %s, the name is taken", s.path, n, nn)
			}
			given[nn] = true
			newName[scope.Lookup(n)] = nn
		}
	}
	return nil
}

type rewriter struct {
	fset     *token.FileSet
	sourceOf map[string]*group
	newName  map[types.Object]string
	field    map[*types.Var]string // embedded fields whose type is renamed
}

type edit struct {
	start, end int
	text       string
}

// file returns f rewritten for the merge, or nil if nothing changes.
func (rw *rewriter) file(p *pkg, f *file) ([]byte, error) {
	off := rw.fset.File(f.ast.Pos()).Offset
	var edits []edit
	var errs []error
	fail := func(pos token.Pos, format string, a ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", p.position(pos), fmt.Sprintf(format, a...)))
	}
	own := p.group

	if own != nil && own.target != p {
		edits = append(edits, edit{off(f.ast.Name.Pos()), off(f.ast.Name.End()), own.target.types.Name()})
		// Embedded files move along with the Go files, under the same prefix.
		for _, cg := range f.ast.Comments {
			for _, c := range cg.List {
				names, ok := embedDirective(c.Text)
				if !ok {
					continue
				}
				for i, name := range names {
					if !slices.Contains(p.embeds, name) {
						fail(c.Pos(), "unexpected //go:embed pattern %q", name)
					}
					names[i] = p.mergedName + "__" + name
				}
				edits = append(edits, edit{off(c.Pos()), off(c.End()), "//go:embed " + strings.Join(names, " ")})
			}
		}
	}

	removed := map[*ast.ImportSpec]bool{}
	for _, spec := range f.ast.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		switch g := rw.sourceOf[path]; g {
		case nil:
		case own:
			removed[spec] = true
		default:
			// The package now lives in another registry. Import that under the
			// old name so the qualified references keep resolving.
			pn := p.info.PkgNameOf(spec)
			if pn == nil {
				fail(spec.Pos(), "no package name for import %s", path)
				continue
			}
			edits = append(edits, edit{off(spec.Pos()), off(spec.End()), pn.Name() + " " + strconv.Quote(g.targetPath)})
		}
	}
	for _, decl := range f.ast.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			continue
		}
		var gone []*ast.ImportSpec
		for _, s := range gd.Specs {
			if is := s.(*ast.ImportSpec); removed[is] {
				gone = append(gone, is)
			}
		}
		if len(gone) == 0 {
			continue
		}
		if len(gone) == len(gd.Specs) {
			e, err := deleteLines(f.src, off(withDoc(gd.Doc, gd.Pos())), off(gd.End()))
			if err != nil {
				fail(gd.Pos(), "%v", err)
			}
			edits = append(edits, e)
			continue
		}
		for _, is := range gone {
			e, err := deleteLines(f.src, off(withDoc(is.Doc, is.Pos())), off(is.End()))
			if err != nil {
				fail(is.Pos(), "%v", err)
			}
			edits = append(edits, e)
		}
	}

	ast.Inspect(f.ast, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.SelectorExpr:
			x, ok := n.X.(*ast.Ident)
			if !ok {
				return true
			}
			pn, ok := p.info.Uses[x].(*types.PkgName)
			if !ok {
				return true
			}
			g := rw.sourceOf[pn.Imported().Path()]
			if g == nil {
				return false
			}
			obj := p.info.Uses[n.Sel]
			if obj == nil {
				fail(n.Pos(), "no object for %s", n.Sel.Name)
				return false
			}
			name := rw.name(obj)
			switch {
			case g == own:
				// Same package after the merge: drop the qualifier.
				if p.visible(n.Pos(), name) {
					fail(n.Pos(), "%s would be shadowed here", name)
				}
				edits = append(edits, edit{off(n.Pos()), off(n.End()), name})
			case name != n.Sel.Name:
				edits = append(edits, edit{off(n.Sel.Pos()), off(n.Sel.End()), name})
			}
			return false
		case *ast.Ident:
			name, ok := rw.renamed(p.info, n)
			if !ok {
				return true
			}
			if p.info.Uses[n] != nil && p.visible(n.Pos(), name) {
				fail(n.Pos(), "%s would be shadowed here", name)
			}
			edits = append(edits, edit{off(n.Pos()), off(n.End()), name})
		}
		return true
	})

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	if len(edits) == 0 {
		return nil, nil
	}
	return apply(f.src, edits)
}

// name is obj's name after the merge.
func (rw *rewriter) name(obj types.Object) string {
	if nn, ok := rw.newName[obj]; ok {
		return nn
	}
	if v, ok := obj.(*types.Var); ok {
		if nn, ok := rw.field[v]; ok {
			return nn
		}
	}
	return obj.Name()
}

// renamed reports the new name of the object id refers to or declares.
func (rw *rewriter) renamed(info *types.Info, id *ast.Ident) (string, bool) {
	if obj := info.Uses[id]; obj != nil {
		if name := rw.name(obj); name != obj.Name() {
			return name, true
		}
		return "", false
	}
	if obj := info.Defs[id]; obj != nil {
		if nn, ok := rw.newName[obj]; ok {
			return nn, true
		}
	}
	return "", false
}

// visible reports whether name already resolves to something at pos.
func (p *pkg) visible(pos token.Pos, name string) bool {
	s := p.types.Scope().Innermost(pos)
	if s == nil {
		return false
	}
	_, obj := s.LookupParent(name, pos)
	return obj != nil
}

func (p *pkg) position(pos token.Pos) token.Position {
	for _, f := range p.files {
		if f.ast.FileStart <= pos && pos <= f.ast.FileEnd {
			return token.Position{Filename: f.path, Offset: int(pos - f.ast.FileStart), Line: bytes.Count(f.src[:pos-f.ast.FileStart], []byte("\n")) + 1}
		}
	}
	return token.Position{}
}

func withDoc(doc *ast.CommentGroup, pos token.Pos) token.Pos {
	if doc != nil {
		return doc.Pos()
	}
	return pos
}

// deleteLines removes src[start:end] together with the rest of its lines. The
// range must start its line, and only a comment may follow it.
func deleteLines(src []byte, start, end int) (edit, error) {
	ls := bytes.LastIndexByte(src[:start], '\n') + 1
	if len(bytes.TrimSpace(src[ls:start])) != 0 {
		return edit{}, errors.New("an import to remove shares its line with other code")
	}
	le := bytes.IndexByte(src[end:], '\n')
	if le < 0 {
		le = len(src) - end
	}
	if rest := bytes.TrimSpace(src[end : end+le]); len(rest) != 0 && !bytes.HasPrefix(rest, []byte("//")) {
		return edit{}, errors.New("an import to remove shares its line with other code")
	}
	return edit{ls, min(end+le+1, len(src)), ""}, nil
}

func apply(src []byte, edits []edit) ([]byte, error) {
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var b bytes.Buffer
	last := 0
	for _, e := range edits {
		if e.start < last {
			return nil, errors.New("overlapping edits")
		}
		b.Write(src[last:e.start])
		b.WriteString(e.text)
		last = e.end
	}
	b.Write(src[last:])
	return format.Source(b.Bytes())
}

// checkSourceDir reports whether dir holds a package to merge: non-test Go
// files, plus regular files that checkEmbeds later requires to be embedded. A
// directory without Go files may hold only directories.
func checkSourceDir(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	goFiles, others := 0, 0
	for _, e := range entries {
		name := e.Name()
		switch {
		case e.IsDir():
		case !e.Type().IsRegular():
			return false, fmt.Errorf("%s: %s is not a regular file", dir, name)
		case strings.HasSuffix(name, "_test.go"):
			return false, fmt.Errorf("%s: test file %s is not supported", dir, name)
		case strings.HasSuffix(name, ".go"):
			goFiles++
		default:
			others++
		}
	}
	if goFiles == 0 && others > 0 {
		return false, fmt.Errorf("%s: files outside a Go package are not supported", dir)
	}
	return goFiles > 0, nil
}

// checkBuiltEverywhere requires a merged file to be built on every platform
// the loader checks, judging by its new name and its content.
func checkBuiltEverywhere(path string, src []byte) error {
	dir, name := filepath.Split(path)
	for _, pl := range append([][2]string{{build.Default.GOOS, build.Default.GOARCH}}, otherPlatforms...) {
		c := build.Default
		c.GOOS, c.GOARCH = pl[0], pl[1]
		c.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
		ok, err := c.MatchFile(dir, name)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if !ok {
			return fmt.Errorf("%s: the merged file name excludes it from %s/%s builds", path, pl[0], pl[1])
		}
	}
	return nil
}

// checkEmbeds requires every non-Go file of s to be embedded by its exact
// name, and nothing else to be embedded: a pattern that names a directory or
// uses a wildcard could not be rewritten to the merged file names.
func checkEmbeds(s *pkg) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	var others []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") {
			others = append(others, e.Name())
		}
	}
	var found []string
	for _, f := range s.files {
		for _, cg := range f.ast.Comments {
			for _, c := range cg.List {
				names, ok := embedDirective(c.Text)
				if !ok {
					continue
				}
				if len(names) == 0 {
					return fmt.Errorf("%s: //go:embed without a file name", s.position(c.Pos()))
				}
				for _, name := range names {
					if strings.ContainsAny(name, "*?[\\/\"`") || name == "." || name == ".." {
						return fmt.Errorf("%s: //go:embed %s: only plain file names are supported", s.position(c.Pos()), name)
					}
					found = append(found, name)
				}
			}
		}
	}
	slices.Sort(found)
	found = slices.Compact(found)
	// go/build reads the same directives; disagreeing with it means the
	// directive syntax was not understood.
	if !slices.Equal(found, s.embeds) {
		return fmt.Errorf("%s: //go:embed patterns %q, go/build reports %q", s.path, found, s.embeds)
	}
	slices.Sort(others)
	if !slices.Equal(found, others) {
		return fmt.Errorf("%s: embedded files %q, other files in the directory %q; each non-Go file must be embedded by name", s.path, found, others)
	}
	return nil
}

// embedDirective returns the patterns of a //go:embed comment.
func embedDirective(text string) ([]string, bool) {
	rest, ok := strings.CutPrefix(text, "//go:embed")
	if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
		return nil, false
	}
	return strings.Fields(rest), true
}

// findImporters returns the packages outside the groups that import a package
// being merged, with the files that do.
func findImporters(root string, l *loader, sourceOf map[string]*group, members map[string]bool) (map[string][]string, error) {
	out := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "node_modules" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir // another module
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			ipath, _ := strconv.Unquote(spec.Path.Value)
			if sourceOf[ipath] == nil {
				continue
			}
			if strings.HasSuffix(path, "_test.go") {
				return fmt.Errorf("%s imports %s; test files are not supported", path, ipath)
			}
			rel, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			if dirPath := l.importPath(rel); !members[dirPath] {
				out[dirPath] = append(out[dirPath], path)
			}
			break
		}
		return nil
	})
	return out, err
}

// loader type-checks the main module's packages from source, sharing objects
// between them, and the rest through the standard source importer.
type loader struct {
	fset     *token.FileSet
	modPath  string
	root     string
	fallback types.ImporterFrom
	pkgs     map[string]*pkg
	full     map[string]bool
}

// Builds that would choose different files for these platforms are rejected.
var otherPlatforms = [][2]string{{"linux", "amd64"}, {"darwin", "arm64"}, {"windows", "arm64"}, {"js", "wasm"}}

func (l *loader) importPath(rel string) string {
	return l.modPath + "/" + filepath.ToSlash(filepath.Clean(rel))
}

func (l *loader) Import(path string) (*types.Package, error) {
	return l.ImportFrom(path, l.root, 0)
}

func (l *loader) ImportFrom(path, dir string, mode types.ImportMode) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if path != l.modPath && !strings.HasPrefix(path, l.modPath+"/") {
		return l.fallback.ImportFrom(path, dir, mode)
	}
	p, err := l.load(path)
	if err != nil {
		return nil, err
	}
	return p.types, nil
}

func (l *loader) load(path string) (*pkg, error) {
	if p, ok := l.pkgs[path]; ok {
		if p.types == nil {
			return nil, fmt.Errorf("import cycle through %s", path)
		}
		return p, nil
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(path, l.modPath), "/")
	p := &pkg{path: path, dir: filepath.Join(l.root, filepath.FromSlash(rel)), full: l.full[path]}
	l.pkgs[path] = p
	bp, err := build.ImportDir(p.dir, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if p.full {
		p.embeds = slices.Compact(slices.Sorted(slices.Values(bp.EmbedPatterns)))
		if len(bp.CgoFiles)+len(bp.IgnoredGoFiles)+len(bp.InvalidGoFiles) > 0 {
			return nil, fmt.Errorf("%s: cgo and build-constrained files are not supported", path)
		}
		for _, pl := range otherPlatforms {
			c := build.Default
			c.GOOS, c.GOARCH = pl[0], pl[1]
			other, err := c.ImportDir(p.dir, 0)
			if err != nil || !slices.Equal(other.GoFiles, bp.GoFiles) {
				return nil, fmt.Errorf("%s: files differ on %s/%s; build constraints are not supported", path, pl[0], pl[1])
			}
		}
	}
	var syntax []*ast.File
	for _, name := range bp.GoFiles {
		fpath := filepath.Join(p.dir, name)
		src, err := os.ReadFile(fpath)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(l.fset, fpath, src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		syntax = append(syntax, f)
		if p.full {
			p.files = append(p.files, &file{path: fpath, src: src, ast: f})
		}
	}
	conf := types.Config{Importer: l, IgnoreFuncBodies: !p.full}
	if p.full {
		p.info = &types.Info{
			Defs:      map[*ast.Ident]types.Object{},
			Uses:      map[*ast.Ident]types.Object{},
			Implicits: map[ast.Node]types.Object{},
		}
	}
	tp, err := conf.Check(path, l.fset, syntax, p.info)
	if err != nil {
		return nil, fmt.Errorf("type-checking %s: %w", path, err)
	}
	p.types = tp
	return p, nil
}

// loadOrCreate loads the package at path, or stands in an empty package named
// after its directory if the directory does not exist or holds no Go files.
func (l *loader) loadOrCreate(path string) (*pkg, error) {
	rel := strings.TrimPrefix(strings.TrimPrefix(path, l.modPath), "/")
	dir := filepath.Join(l.root, filepath.FromSlash(rel))
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return strings.HasSuffix(e.Name(), ".go") }) {
		return l.load(path)
	}
	name := filepath.Base(dir)
	if !token.IsIdentifier(name) || name == "main" {
		return nil, fmt.Errorf("%s: cannot create a package named %q", path, name)
	}
	p := &pkg{
		path:  path,
		dir:   dir,
		full:  true,
		types: types.NewPackage(path, name),
		info:  &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Implicits: map[ast.Node]types.Object{}},
	}
	l.pkgs[path] = p
	return p, nil
}

func modulePath(gomod string) (string, error) {
	data, err := os.ReadFile(gomod)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("%s: no module line", gomod)
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
