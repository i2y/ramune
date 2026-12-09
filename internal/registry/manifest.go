package registry

import (
	"encoding/json"
	"path"
	"sort"
	"strings"
)

// manifest is what the installer reads of one version of a package: of a
// packument's version (the abbreviated "corgi" metadata npm installs from
// has these fields), of a lockfile entry, or of the project's own
// package.json. Fields of unexpected types are ignored, as npm's
// normalization drops them.
type manifest struct {
	Name    string
	Version string

	Dependencies         map[string]string
	OptionalDependencies map[string]string
	PeerDependencies     map[string]string
	// PeerOptional holds the peer dependencies peerDependenciesMeta
	// marks optional.
	PeerOptional    map[string]bool
	DevDependencies map[string]string
	// Bundled lists bundleDependencies (all dependencies for true).
	Bundled []string

	// Bin is the normalized bin (npm-normalize-package-bin).
	Bin map[string]string

	OS, CPU, Libc []string
	// Engines holds the engines the package declares with string values.
	Engines map[string]string
	// enginesNodeInvalid reports an engines.node that is not a string,
	// which no version satisfies.
	enginesNodeInvalid bool

	Deprecated       string
	HasInstallScript bool

	Tarball   string
	Integrity string
	Shasum    string
}

// decodeManifest decodes a version of a packument or a package.json.
func decodeManifest(data []byte) (*manifest, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return manifestFromRaw(raw), nil
}

func manifestFromRaw(raw map[string]json.RawMessage) *manifest {
	m := &manifest{
		Name:                 rawString(raw["name"]),
		Version:              rawString(raw["version"]),
		Dependencies:         rawStringMap(raw["dependencies"]),
		OptionalDependencies: rawStringMap(raw["optionalDependencies"]),
		PeerDependencies:     rawStringMap(raw["peerDependencies"]),
		DevDependencies:      rawStringMap(raw["devDependencies"]),
		OS:                   rawStringList(raw["os"]),
		CPU:                  rawStringList(raw["cpu"]),
		Libc:                 rawStringList(raw["libc"]),
		HasInstallScript:     rawBool(raw["hasInstallScript"]),
	}
	if meta := rawObject(raw["peerDependenciesMeta"]); meta != nil {
		for name, v := range meta {
			if rawBool(rawObject(v)["optional"]) {
				if m.PeerOptional == nil {
					m.PeerOptional = map[string]bool{}
				}
				m.PeerOptional[name] = true
			}
		}
	}
	bundled := raw["bundleDependencies"]
	if bundled == nil {
		bundled = raw["bundledDependencies"]
	}
	if rawBool(bundled) {
		for name := range m.Dependencies {
			m.Bundled = append(m.Bundled, name)
		}
		sort.Strings(m.Bundled)
	} else {
		m.Bundled = rawStringList(bundled)
	}
	if engines := rawObject(raw["engines"]); engines != nil {
		for name, v := range engines {
			var s string
			if json.Unmarshal(v, &s) == nil {
				if m.Engines == nil {
					m.Engines = map[string]string{}
				}
				m.Engines[name] = s
			} else if name == "node" && !rawFalsy(v) {
				m.enginesNodeInvalid = true
			}
		}
	}
	var deprecated any
	if json.Unmarshal(raw["deprecated"], &deprecated) == nil {
		switch d := deprecated.(type) {
		case string:
			m.Deprecated = d
		case bool:
			if d {
				m.Deprecated = "deprecated"
			}
		}
	}
	if dist := rawObject(raw["dist"]); dist != nil {
		m.Tarball = rawString(dist["tarball"])
		m.Integrity = rawString(dist["integrity"])
		m.Shasum = rawString(dist["shasum"])
	}
	m.Bin = normalizeBin(m.Name, raw["bin"])
	return m
}

// normalizeBin is npm-normalize-package-bin: a string bin is named after
// the package, an array's entries after their base names, and every name
// and target is confined (a name is a base name; a target is relative to
// the package and cannot leave it).
func normalizeBin(name string, rawBin json.RawMessage) map[string]string {
	_, bins := orderedBins(name, rawBin)
	return bins
}

// orderedBins is npm-normalize-package-bin: a manifest's bins, by name,
// and their names in the order of the object npm makes of them.
func orderedBins(name string, rawBin json.RawMessage) ([]string, map[string]string) {
	v, err := parseJSON(rawBin)
	if err != nil {
		return nil, nil
	}
	orig := newJSONObject()
	switch b := v.(type) {
	case string:
		if name == "" || b == "" {
			return nil, nil
		}
		orig.set(name, b)
	case []any:
		for _, k := range b {
			if s, ok := k.(string); ok {
				orig.set(path.Base(s), s)
			}
		}
	case *jsonObject:
		orig = b
	default:
		return nil, nil
	}
	clean := newJSONObject()
	bins := map[string]string{}
	for _, key := range orig.ordered() {
		target, ok := orig.vals[key].(string)
		base := path.Join("/", path.Base(strings.NewReplacer(`\`, "/", ":", "/").Replace(key)))[1:]
		if !ok || base == "" {
			continue
		}
		t := path.Join("/", strings.ReplaceAll(target, `\`, "/"))[1:]
		if t == "" {
			continue
		}
		clean.set(base, t)
		bins[base] = t
	}
	if len(bins) == 0 {
		return nil, nil
	}
	return clean.ordered(), bins
}

func rawString(r json.RawMessage) string {
	var s string
	if json.Unmarshal(r, &s) != nil {
		return ""
	}
	return s
}

func rawBool(r json.RawMessage) bool {
	var b bool
	return json.Unmarshal(r, &b) == nil && b
}

// rawFalsy reports whether r is absent, null, false, 0 or "".
func rawFalsy(r json.RawMessage) bool {
	var v any
	if len(r) == 0 || json.Unmarshal(r, &v) != nil {
		return true
	}
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case float64:
		return x == 0
	case string:
		return x == ""
	}
	return false
}

func rawObject(r json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if len(r) == 0 || json.Unmarshal(r, &m) != nil {
		return nil
	}
	return m
}

// rawStringMap is an object's entries with string values.
func rawStringMap(r json.RawMessage) map[string]string {
	obj := rawObject(r)
	if obj == nil {
		return nil
	}
	m := make(map[string]string, len(obj))
	for k, v := range obj {
		var s string
		if json.Unmarshal(v, &s) == nil {
			m[k] = s
		}
	}
	return m
}

// rawStringList is a string or an array's strings; nil when r is
// neither.
func rawStringList(r json.RawMessage) []string {
	var s string
	if json.Unmarshal(r, &s) == nil {
		return []string{s}
	}
	var list []json.RawMessage
	if len(r) == 0 || json.Unmarshal(r, &list) != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		var e string
		if json.Unmarshal(v, &e) == nil {
			out = append(out, e)
		}
	}
	return out
}
