package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LockfileName is the lockfile's name in a project.
const LockfileName = "ramune.lock"

// hiddenLockfileName records, inside node_modules, what the installer put
// there (as npm's node_modules/.package-lock.json does): packages it did
// not install are installed again.
const hiddenLockfileName = ".ramune-lock.json"

// lockfile is ramune.lock: version 2 records the tree by location, as
// npm's package-lock.json "packages" do. Version 1 recorded name@version
// keys without the layout; its versions are kept where they still
// satisfy the dependencies.
type lockfile struct {
	Version  int                   `json:"version"`
	Packages map[string]*lockEntry `json:"packages"`
}

type lockEntry struct {
	// Name is the package's name when the directory's differs (an npm:
	// alias).
	Name             string `json:"name,omitempty"`
	Version          string `json:"version,omitempty"`
	Resolved         string `json:"resolved,omitempty"`
	Integrity        string `json:"integrity,omitempty"`
	Link             bool   `json:"link,omitempty"`
	Dev              bool   `json:"dev,omitempty"`
	Optional         bool   `json:"optional,omitempty"`
	DevOptional      bool   `json:"devOptional,omitempty"`
	Peer             bool   `json:"peer,omitempty"`
	HasInstallScript bool   `json:"hasInstallScript,omitempty"`

	Dependencies         map[string]string   `json:"dependencies,omitempty"`
	OptionalDependencies map[string]string   `json:"optionalDependencies,omitempty"`
	PeerDependencies     map[string]string   `json:"peerDependencies,omitempty"`
	PeerDependenciesMeta map[string]peerMeta `json:"peerDependenciesMeta,omitempty"`
	BundleDependencies   []string            `json:"bundleDependencies,omitempty"`
	Bin                  map[string]string   `json:"bin,omitempty"`
	Engines              map[string]string   `json:"engines,omitempty"`
	OS                   []string            `json:"os,omitempty"`
	CPU                  []string            `json:"cpu,omitempty"`
	Libc                 []string            `json:"libc,omitempty"`
}

type peerMeta struct {
	Optional bool `json:"optional"`
}

// v1Entry is an entry of a version 1 lockfile.
type v1Entry struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// readLockfile reads a lockfile: a version 2 one's entries, or a version 1
// one's pinned versions by package name. A missing file is neither.
func readLockfile(path string) (entries map[string]*lockEntry, pins map[string][]string, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var head struct {
		Version  int                        `json:"version"`
		Packages map[string]json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, nil, fmt.Errorf("invalid lockfile %s: %w", path, err)
	}
	switch head.Version {
	case 1:
		pins = map[string][]string{}
		for _, raw := range head.Packages {
			var e v1Entry
			if json.Unmarshal(raw, &e) == nil && e.Name != "" && e.Version != "" {
				pins[e.Name] = append(pins[e.Name], e.Version)
			}
		}
		return nil, pins, nil
	case 2:
		var lf lockfile
		if err := json.Unmarshal(data, &lf); err != nil {
			return nil, nil, fmt.Errorf("invalid lockfile %s: %w", path, err)
		}
		if lf.Packages == nil {
			lf.Packages = map[string]*lockEntry{}
		}
		return lf.Packages, nil, nil
	}
	return nil, nil, fmt.Errorf("lockfile %s has version %d, which this Ramune does not read", path, head.Version)
}

// manifestFromLock is the manifest a lockfile entry records.
func manifestFromLock(name string, e *lockEntry) *manifest {
	m := &manifest{
		Name:                 e.Name,
		Version:              e.Version,
		Dependencies:         e.Dependencies,
		OptionalDependencies: e.OptionalDependencies,
		PeerDependencies:     e.PeerDependencies,
		Bundled:              e.BundleDependencies,
		Bin:                  e.Bin,
		Engines:              e.Engines,
		OS:                   e.OS,
		CPU:                  e.CPU,
		Libc:                 e.Libc,
		HasInstallScript:     e.HasInstallScript,
		Tarball:              e.Resolved,
		Integrity:            e.Integrity,
	}
	if m.Name == "" {
		m.Name = name
	}
	for dep, meta := range e.PeerDependenciesMeta {
		if meta.Optional {
			if m.PeerOptional == nil {
				m.PeerOptional = map[string]bool{}
			}
			m.PeerOptional[dep] = true
		}
	}
	return m
}

// loadLockTree puts a lockfile's packages in the tree, each under the
// package whose node_modules holds it. Entries that are incomplete, whose
// location is not a node_modules path or whose parent is missing are
// left out.
func loadLockTree(t *tree, entries map[string]*lockEntry) {
	type located struct {
		loc   string
		names []string
	}
	var locs []located
	for loc := range entries {
		if names, ok := splitLocation(loc); ok {
			locs = append(locs, located{loc, names})
		}
	}
	sort.Slice(locs, func(i, j int) bool {
		if len(locs[i].names) != len(locs[j].names) {
			return len(locs[i].names) < len(locs[j].names)
		}
		return locs[i].loc < locs[j].loc
	})
	at := map[string]*node{"": t.root}
	var links []located
	for _, l := range locs {
		e := entries[l.loc]
		parentLoc := ""
		if len(l.names) > 1 {
			parentLoc = strings.TrimSuffix(l.loc, "/node_modules/"+l.names[len(l.names)-1])
		}
		parent := at[parentLoc]
		if parent == nil {
			continue
		}
		if e.Link {
			links = append(links, l)
			continue
		}
		if e.Version == "" || e.Resolved == "" {
			continue
		}
		name := l.names[len(l.names)-1]
		if e.Name != "" && validPackageName(e.Name) != nil {
			continue
		}
		n := &node{name: name, m: manifestFromLock(name, e), resolved: e.Resolved, integrity: e.Integrity}
		n.loadEdges()
		t.attach(n, parent)
		at[l.loc] = n
	}
	for _, l := range links {
		e := entries[l.loc]
		parentLoc := ""
		if len(l.names) > 1 {
			parentLoc = strings.TrimSuffix(l.loc, "/node_modules/"+l.names[len(l.names)-1])
		}
		target, parent := at[e.Resolved], at[parentLoc]
		if target == nil || parent == nil || target.isRoot {
			continue
		}
		link := &node{name: l.names[len(l.names)-1], link: target}
		link.loadEdges()
		t.attach(link, parent)
		at[l.loc] = link
	}
}

// lockEntryFor is a node's lockfile entry.
func lockEntryFor(n *node) *lockEntry {
	if n.link != nil {
		return &lockEntry{Resolved: n.link.location(), Link: true}
	}
	m := n.m
	e := &lockEntry{
		Version:              m.Version,
		Resolved:             n.resolved,
		Integrity:            n.integrity,
		HasInstallScript:     m.HasInstallScript,
		Dependencies:         m.Dependencies,
		OptionalDependencies: m.OptionalDependencies,
		BundleDependencies:   m.Bundled,
		Bin:                  m.Bin,
		Engines:              m.Engines,
		OS:                   m.OS,
		CPU:                  m.CPU,
		Libc:                 m.Libc,
	}
	if m.Name != n.name {
		e.Name = m.Name
	}
	if len(m.PeerDependencies) > 0 {
		e.PeerDependencies = m.PeerDependencies
		for dep := range m.PeerOptional {
			if e.PeerDependenciesMeta == nil {
				e.PeerDependenciesMeta = map[string]peerMeta{}
			}
			e.PeerDependenciesMeta[dep] = peerMeta{Optional: true}
		}
	}
	return e
}

// lockfileFor records the tree, as npm's shrinkwrap records its flags.
func lockfileFor(t *tree) *lockfile {
	lf := &lockfile{Version: 2, Packages: map[string]*lockEntry{}}
	for _, n := range t.nodes() {
		e := lockEntryFor(n)
		if n.link == nil {
			e.Peer = n.peer
			e.Dev = n.dev
			e.Optional = n.optional
			e.DevOptional = n.devOptional && !n.dev && !n.optional
		}
		lf.Packages[n.location()] = e
	}
	return lf
}

// writeJSONFile writes v as indented JSON with a final newline, through a
// temporary file renamed over path.
func writeJSONFile(path string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return writeFileAtomic(path, buf.Bytes())
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
