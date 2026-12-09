package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sync/errgroup"
)

// actualPackage is what node_modules holds at a location.
type actualPackage struct {
	link    string // a symbolic link's target
	notDir  bool
	name    string
	version string
}

// scanNodeModules reads what node_modules holds, by location. Entries
// whose names start with a dot (.bin, caches) are not packages, and the
// dependencies a package bundles are part of it.
func scanNodeModules(root string) map[string]*actualPackage {
	actual := map[string]*actualPackage{}
	var scan func(dir, prefix string, bundled map[string]bool)
	scan = func(dir, prefix string, bundled map[string]bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var names []string
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			if strings.HasPrefix(name, "@") && e.IsDir() {
				scoped, err := os.ReadDir(filepath.Join(dir, name))
				if err != nil {
					continue
				}
				for _, s := range scoped {
					if !strings.HasPrefix(s.Name(), ".") {
						names = append(names, name+"/"+s.Name())
					}
				}
				continue
			}
			names = append(names, name)
		}
		for _, name := range names {
			if bundled[name] {
				continue
			}
			full := filepath.Join(dir, filepath.FromSlash(name))
			loc := prefix + "node_modules/" + name
			fi, err := os.Lstat(full)
			if err != nil {
				continue
			}
			a := &actualPackage{}
			actual[loc] = a
			switch {
			case fi.Mode()&fs.ModeSymlink != 0:
				a.link, _ = os.Readlink(full)
				continue
			case !fi.IsDir():
				a.notDir = true
				continue
			}
			var pkg struct {
				Name    string          `json:"name"`
				Version string          `json:"version"`
				Bundle  json.RawMessage `json:"bundleDependencies"`
				Bundled json.RawMessage `json:"bundledDependencies"`
				Deps    json.RawMessage `json:"dependencies"`
			}
			var nested map[string]bool
			if data, err := os.ReadFile(filepath.Join(full, "package.json")); err == nil && json.Unmarshal(data, &pkg) == nil {
				a.name, a.version = pkg.Name, pkg.Version
				raw := pkg.Bundle
				if raw == nil {
					raw = pkg.Bundled
				}
				var names []string
				if rawBool(raw) {
					for dep := range rawStringMap(pkg.Deps) {
						names = append(names, dep)
					}
				} else {
					names = rawStringList(raw)
				}
				for _, b := range names {
					if nested == nil {
						nested = map[string]bool{}
					}
					nested[b] = true
				}
			}
			scan(filepath.Join(full, "node_modules"), loc+"/", nested)
		}
	}
	scan(root, "", nil)
	return actual
}

// reifyResult is what reify changed.
type reifyResult struct {
	added, changed, removed int
	// installScripts are the packages installed that have install
	// scripts, which Ramune does not run.
	installScripts []string
}

// reify makes dir's node_modules the tree's: packages that are not in it
// go, packages it has that node_modules lacks, or holds at other versions
// or that this installer did not put there, are downloaded and put in
// place (all downloads first, then the moves, parents before children,
// each keeping the nested node_modules of what it replaces), links are
// made, and each node_modules gets the .bin links of its packages.
func reify(ctx context.Context, c *client, t *tree, dir string, keepExtraneous bool) (*reifyResult, error) {
	nm := filepath.Join(dir, "node_modules")
	res := &reifyResult{}

	desired := map[string]*node{}
	var order []*node
	for _, n := range t.nodes() {
		if n.inert {
			continue
		}
		if !n.parent.isRoot && desired[n.parent.location()] == nil {
			continue
		}
		desired[n.location()] = n
		order = append(order, n)
	}

	hidden := map[string]*lockEntry{}
	if data, err := os.ReadFile(filepath.Join(nm, hiddenLockfileName)); err == nil {
		var lf lockfile
		if json.Unmarshal(data, &lf) == nil && lf.Version == 2 && lf.Packages != nil {
			hidden = lf.Packages
		}
	}
	actual := scanNodeModules(nm)

	// What is not in the tree goes, once the packages that come are ready.
	var removals []string
	if !keepExtraneous {
		for loc := range actual {
			if desired[loc] == nil {
				removals = append(removals, loc)
			}
		}
	}
	res.removed = len(removals)

	var installs []*node
	for _, n := range order {
		loc := n.location()
		if upToDate(n, actual[loc], hidden[loc]) {
			continue
		}
		installs = append(installs, n)
		if actual[loc] != nil {
			res.changed++
		} else {
			res.added++
		}
		if n.link == nil && n.m.HasInstallScript {
			res.installScripts = append(res.installScripts, n.pkgName()+"@"+n.version())
		}
	}

	staged := map[*node]string{}
	if len(installs) > 0 {
		if err := os.MkdirAll(nm, 0o755); err != nil {
			return nil, err
		}
		staging, err := os.MkdirTemp(nm, ".ramune-staging-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(staging)

		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(8)
		for i, n := range installs {
			if n.link != nil {
				continue
			}
			dst := filepath.Join(staging, strconv.Itoa(i))
			staged[n] = dst
			g.Go(func() error { return extractPackage(gctx, c, n, dst) })
		}
		if err := g.Wait(); err != nil {
			return nil, err
		}
	}
	if err := removePackages(dir, removals); err != nil {
		return nil, err
	}
	if len(installs) > 0 {
		for _, n := range installs {
			target := filepath.Join(dir, filepath.FromSlash(n.location()))
			if n.link != nil {
				if err := os.RemoveAll(target); err != nil {
					return nil, err
				}
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					return nil, err
				}
				rel, err := filepath.Rel(filepath.Dir(target), filepath.Join(dir, filepath.FromSlash(n.link.location())))
				if err != nil {
					return nil, err
				}
				if err := os.Symlink(rel, target); err != nil {
					return nil, err
				}
				continue
			}
			src := staged[n]
			if fi, err := os.Lstat(target); err == nil {
				if fi.IsDir() {
					keepNested(filepath.Join(target, "node_modules"), filepath.Join(src, "node_modules"), n)
				}
				if err := os.RemoveAll(target); err != nil {
					return nil, err
				}
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return nil, err
			}
			if err := os.Rename(src, target); err != nil {
				return nil, err
			}
		}
	}

	if err := linkBins(dir, t, desired, !keepExtraneous); err != nil {
		return nil, err
	}

	hiddenPath := filepath.Join(nm, hiddenLockfileName)
	if len(desired) == 0 {
		if err := os.Remove(hiddenPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return res, nil
	}
	record := &lockfile{Version: 2, Packages: map[string]*lockEntry{}}
	for loc, n := range desired {
		e := lockEntryFor(n)
		record.Packages[loc] = &lockEntry{Name: e.Name, Version: e.Version, Resolved: e.Resolved, Integrity: e.Integrity, Link: e.Link}
	}
	if err := writeJSONFile(hiddenPath, record); err != nil {
		return nil, err
	}
	return res, nil
}

// removePackages removes the packages of node_modules at locs, outermost
// first, and the scope directories they empty.
func removePackages(dir string, locs []string) error {
	sort.Slice(locs, func(i, j int) bool {
		di, dj := strings.Count(locs[i], "node_modules/"), strings.Count(locs[j], "node_modules/")
		if di != dj {
			return di < dj
		}
		return locs[i] < locs[j]
	})
	var removed []string
	for _, loc := range locs {
		inside := false
		for _, r := range removed {
			if strings.HasPrefix(loc, r+"/") {
				inside = true
				break
			}
		}
		if inside {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, filepath.FromSlash(loc))); err != nil {
			return err
		}
		removed = append(removed, loc)
		if names, ok := splitLocation(loc); ok {
			if last := names[len(names)-1]; strings.HasPrefix(last, "@") {
				scope, _, _ := strings.Cut(last, "/")
				os.Remove(filepath.Join(dir, filepath.FromSlash(strings.TrimSuffix(loc, last)+scope)))
			}
		}
	}
	return nil
}

// upToDate reports whether node_modules already holds n as this installer
// put it there.
func upToDate(n *node, a *actualPackage, h *lockEntry) bool {
	if a == nil || h == nil {
		return false
	}
	if n.link != nil {
		return a.link != "" && h.Link && h.Resolved == n.link.location()
	}
	if a.link != "" || a.notDir || a.name != n.pkgName() || a.version != n.version() || h.Link || h.Version != n.version() {
		return false
	}
	if h.Integrity != "" && n.integrity != "" {
		return h.Integrity == n.integrity
	}
	return h.Resolved == n.resolved
}

// keepNested moves the packages of n's subtree from the node_modules of
// the directory n replaces into the new one, unless its tarball bundles
// them.
func keepNested(oldNM, newNM string, n *node) {
	for name := range n.children {
		src := filepath.Join(oldNM, filepath.FromSlash(name))
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		dst := filepath.Join(newNM, filepath.FromSlash(name))
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if os.MkdirAll(filepath.Dir(dst), 0o755) == nil {
			os.Rename(src, dst)
		}
	}
}

// packageBins reads a package's bins from its package.json.
func packageBins(pkgDir string) map[string]string {
	_, _, bins := readBins(pkgDir)
	return bins
}

// readBins reads a package's name and bins from its package.json: bin
// normalized, or the files of directories.bin, with the bins' names in
// the order npm keeps them.
func readBins(pkgDir string) (name string, keys []string, bins map[string]string) {
	data, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
	if err != nil {
		return "", nil, nil
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return "", nil, nil
	}
	name = rawString(raw["name"])
	if raw["bin"] != nil && !rawFalsy(raw["bin"]) {
		keys, bins = orderedBins(name, raw["bin"])
		return name, keys, bins
	}
	binDir := rawString(rawObject(raw["directories"])["bin"])
	if binDir == "" {
		return name, nil, nil
	}
	secured := path.Join(".", path.Join("/", filepath.ToSlash(binDir)))
	if secured == "." || strings.HasPrefix(secured, ".") {
		return name, nil, nil
	}
	found := map[string]string{}
	root := filepath.Join(pkgDir, filepath.FromSlash(secured))
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || strings.HasPrefix(filepath.Base(rel), ".") {
			return nil
		}
		found[filepath.Base(rel)] = path.Join(secured, filepath.ToSlash(rel))
		return nil
	})
	b, _ := json.Marshal(found)
	keys, bins = orderedBins(name, b)
	return name, keys, bins
}

// linkBins gives each node_modules a .bin of relative symbolic links to the
// bins of the packages it holds, as bin-links does, and makes their
// targets executable. When two packages have a bin of the same name, a
// direct dependency of the directory's owner wins, then the first by
// name. Links to what no package provides any more are removed (unless
// prune is false: then only those into the packages it holds, and those
// whose target is gone); files that are not links are left alone. Windows
// gets no .bin links.
func linkBins(dir string, t *tree, desired map[string]*node, prune bool) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	owners := []*node{t.root}
	for _, n := range t.nodes() {
		if desired[n.location()] != nil && n.link == nil {
			owners = append(owners, n)
		}
	}
	for _, owner := range owners {
		var held []*node
		for _, c := range sortedChildren(owner) {
			if desired[c.location()] != nil && c.link == nil {
				held = append(held, c)
			}
		}
		sort.SliceStable(held, func(i, j int) bool {
			_, di := owner.edges[held[i].name]
			_, dj := owner.edges[held[j].name]
			return di && !dj
		})
		ownerDir := dir
		if !owner.isRoot {
			ownerDir = filepath.Join(dir, filepath.FromSlash(owner.location()))
		}
		binDir := filepath.Join(ownerDir, "node_modules", ".bin")
		if len(held) == 0 {
			if _, err := os.Lstat(binDir); err != nil {
				continue
			}
		}
		want := map[string]string{}
		for _, c := range held {
			pkgDir := filepath.Join(ownerDir, "node_modules", filepath.FromSlash(c.name))
			bins := packageBins(pkgDir)
			names := make([]string, 0, len(bins))
			for b := range bins {
				names = append(names, b)
			}
			sort.Strings(names)
			for _, b := range names {
				targetFile := filepath.Join(pkgDir, filepath.FromSlash(bins[b]))
				if fi, err := os.Stat(targetFile); err == nil && fi.Mode().IsRegular() {
					if fi.Mode().Perm()&0o111 != 0o111 {
						os.Chmod(targetFile, fi.Mode().Perm()|0o111)
					}
				}
				if _, taken := want[b]; !taken {
					want[b] = filepath.Join("..", filepath.FromSlash(c.name), filepath.FromSlash(bins[b]))
				}
			}
		}
		entries, _ := os.ReadDir(binDir)
		for _, e := range entries {
			p := filepath.Join(binDir, e.Name())
			fi, err := os.Lstat(p)
			if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
				delete(want, e.Name())
				continue
			}
			dest, err := os.Readlink(p)
			if err == nil && want[e.Name()] == dest {
				delete(want, e.Name())
				continue
			}
			if _, wanted := want[e.Name()]; !wanted && !prune && !linksInto(dest, held) {
				if _, err := os.Stat(p); err == nil {
					// The link of a package this install keeps.
					continue
				}
			}
			if err := os.Remove(p); err != nil {
				return err
			}
		}
		if len(want) > 0 {
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				return err
			}
			for name, dest := range want {
				if err := os.Symlink(dest, filepath.Join(binDir, name)); err != nil {
					return fmt.Errorf("linking the bin %s: %w", name, err)
				}
			}
		}
		if rest, err := os.ReadDir(binDir); err == nil && len(rest) == 0 {
			os.Remove(binDir)
		}
	}
	return nil
}

// linksInto reports whether the .bin link dest points into one of pkgs.
func linksInto(dest string, pkgs []*node) bool {
	d := filepath.ToSlash(dest)
	for _, n := range pkgs {
		if strings.HasPrefix(d, "../"+n.name+"/") {
			return true
		}
	}
	return false
}
