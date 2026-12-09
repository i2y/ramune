package registry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Options configure Install.
type Options struct {
	// Dir is the project's directory, which has its package.json, its
	// node_modules and its lockfile.
	Dir string
	// Add are packages to install and save, as npm install takes them:
	// name, name@version, name@range, name@tag, alias@npm:name@spec.
	Add []string
	// SaveType is where Add saves them: "prod" (dependencies), "dev"
	// (devDependencies), "optional" (optionalDependencies), or "" for the
	// type that has them already, else dependencies.
	SaveType string
	// SaveExact saves the version installed rather than a ^ range of it.
	SaveExact bool
	// Remove are dependencies to remove from package.json and from
	// node_modules.
	Remove []string
	// NoLockfile neither reads nor writes ramune.lock.
	NoLockfile bool
	// KeepExtraneous leaves the packages of node_modules that the
	// dependencies do not need, which npm removes.
	KeepExtraneous bool

	// npmrc is the npm configuration to fetch with, instead of the one of
	// Dir (ExecBin installs into its cache with the configuration of the
	// directory it runs from, as npm exec does).
	npmrc *npmConfig
}

// Result reports what Install did.
type Result struct {
	// Saved are the packages Add installed, as name@version.
	Saved []string
	// Added, Changed and Removed count the packages node_modules gained,
	// got again (at another version, or not as this installer had put
	// them there) and lost.
	Added, Changed, Removed int
	// InstallScripts are installed packages with install scripts, which
	// Ramune does not run.
	InstallScripts []string
	// Warnings are what npm would warn about: deprecated packages,
	// unsupported engines, unmet peer dependencies, skipped optional
	// dependencies.
	Warnings []string
}

// Install installs the dependencies of the project in opts.Dir as npm
// install does: it lays out the tree npm would (keeping what ramune.lock
// records where it still meets package.json), makes node_modules that
// tree, and writes the lockfile and, when packages are added or removed,
// package.json. Install scripts are not run.
func Install(ctx context.Context, opts Options) (*Result, error) {
	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	pj, err := loadPackageJSON(filepath.Join(dir, "package.json"), len(opts.Add) > 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no package.json found in %s", dir)
	}
	if err != nil {
		return nil, err
	}
	deps := pj.depMaps()

	type addRequest struct{ name, spec string }
	var adds []addRequest
	explicit := map[string]bool{}
	for _, arg := range opts.Add {
		name, spec, err := ParseArg(arg)
		if err != nil {
			return nil, err
		}
		adds = append(adds, addRequest{name, spec})
		explicit[name] = true
		deps.add(name, spec, opts.SaveType)
	}
	for _, name := range opts.Remove {
		deps.rm(name)
	}

	root, err := rootNode(pj, deps)
	if err != nil {
		return nil, err
	}
	t := newTree(root)

	lockPath := filepath.Join(dir, LockfileName)
	var pins map[string][]string
	lockExisted := false
	if !opts.NoLockfile {
		entries, p, err := readLockfile(lockPath)
		if err != nil {
			return nil, err
		}
		lockExisted = entries != nil || p != nil
		if entries != nil {
			loadLockTree(t, entries)
		}
		pins = p
	}

	cfg := opts.npmrc
	if cfg == nil {
		if cfg, err = loadNPMConfig(dir); err != nil {
			return nil, err
		}
		// npm installs a workspace's dependencies with the project's.
		if cfg.workspace != "" {
			return nil, fmt.Errorf("%s is a workspace of the project in %s, whose workspaces ramune install does not support", cfg.workspace, cfg.localPrefix)
		}
	}
	c, err := newClient(ctx, cfg)
	if err != nil {
		return nil, err
	}
	b := &builder{ctx: ctx, c: c, t: t, platform: currentPlatform(), pins: pins, explicit: explicit, warned: map[string]bool{}}
	if err := b.build(); err != nil {
		return nil, err
	}
	if err := b.finish(); err != nil {
		return nil, err
	}
	res := &Result{Warnings: b.warnings}

	rr, err := reify(ctx, c, t, dir, opts.KeepExtraneous)
	if err != nil {
		return nil, err
	}
	res.Added, res.Changed, res.Removed = rr.added, rr.changed, rr.removed
	res.InstallScripts = rr.installScripts

	// What add saves is npm's: a ^ range of the version installed, unless
	// a range was asked for that the ^ range is not within.
	for _, a := range adds {
		child := root.children[a.name]
		e := root.edges[a.name]
		if child == nil || e == nil {
			continue
		}
		spec := savedSpec(e.spec, child, opts.SaveExact)
		if deps.has("dependencies", a.name) {
			deps["dependencies"].set(a.name, spec)
		}
		if deps.has("devDependencies", a.name) {
			deps["devDependencies"].set(a.name, spec)
		} else {
			for _, t := range []string{"peerDependencies", "optionalDependencies"} {
				if deps.has(t, a.name) {
					deps[t].set(a.name, spec)
				}
			}
		}
		res.Saved = append(res.Saved, a.name+"@"+child.version())
	}
	if len(opts.Add) > 0 || len(opts.Remove) > 0 {
		pj.update(deps)
		if bd, ok := pj.content.vals["bundleDependencies"].([]any); ok && len(opts.Remove) > 0 {
			kept := []any{}
			for _, v := range bd {
				s, _ := v.(string)
				removed := false
				for _, r := range opts.Remove {
					removed = removed || s == r
				}
				if !removed {
					kept = append(kept, v)
				}
			}
			if len(kept) == 0 {
				pj.content.del("bundleDependencies")
			} else {
				pj.content.set("bundleDependencies", kept)
			}
		}
		if err := pj.save(); err != nil {
			return nil, err
		}
	}
	if !opts.NoLockfile && (lockExisted || len(t.root.children) > 0) {
		if err := writeJSONFile(lockPath, lockfileFor(t)); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// rootNode is the project's node: its package.json, with the dependency
// objects as add and remove left them.
func rootNode(pj *packageJSON, deps depMaps) (*node, error) {
	if err := refuseWorkspaces(pj); err != nil {
		return nil, err
	}
	m, err := decodeManifest([]byte(stringifyJSON(pj.content, "")))
	if err != nil {
		return nil, err
	}
	for t, dst := range map[string]*map[string]string{
		"dependencies":         &m.Dependencies,
		"optionalDependencies": &m.OptionalDependencies,
		"devDependencies":      &m.DevDependencies,
		"peerDependencies":     &m.PeerDependencies,
	} {
		if *dst, err = deps.strings(t); err != nil {
			return nil, err
		}
	}
	root := &node{isRoot: true, m: m}
	ov, _ := pj.content.get("overrides")
	if root.overrides, err = parseOverrides(ov, m); err != nil {
		return nil, err
	}
	root.loadEdges()
	if err := assertRootOverrides(root); err != nil {
		return nil, err
	}
	return root, nil
}

// refuseWorkspaces fails for a project that declares workspaces, which the
// installer does not support: npm links each workspace into node_modules
// and installs its dependencies too, so a tree without them would be
// wrong. The declaration is @npmcli/map-workspaces's: an array of
// patterns, or one under "packages"; another value is npm's error.
func refuseWorkspaces(pj *packageJSON) error {
	v, ok := pj.content.get("workspaces")
	if !ok || v == nil {
		return nil
	}
	if o, ok := v.(*jsonObject); ok {
		if p, ok := o.get("packages"); ok {
			if _, ok := p.([]any); ok {
				v = p
			}
		}
	}
	patterns, ok := v.([]any)
	if !ok {
		return errors.New("package.json: workspaces config expects an Array")
	}
	if len(patterns) == 0 {
		return nil
	}
	list := make([]string, len(patterns))
	for i, p := range patterns {
		list[i] = fmt.Sprint(p)
	}
	return fmt.Errorf("package.json declares workspaces (%s), which ramune install does not support", strings.Join(list, ", "))
}

// savedSpec is the spec npm saves for a package it added: the version
// installed with the ^ prefix (none for exact), unless a range was asked
// for that does not contain that ^ range.
func savedSpec(spec string, child *node, exact bool) string {
	prefix := "^"
	if exact {
		prefix = ""
	}
	prefixRange := prefix + child.version()
	ds, err := parseDepSpec(child.name, spec)
	if err != nil {
		return spec
	}
	sub := spec
	if ds.alias {
		_, sub = splitNameSpec(spec[4:])
	}
	rng := sub
	if ds.typ != specRange || sub == "*" || subsetRange(prefixRange, sub, semverLoose) {
		rng = prefixRange
	}
	if ds.alias {
		return "npm:" + ds.pkgName + "@" + rng
	}
	return rng
}
