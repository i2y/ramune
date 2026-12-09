package registry

import (
	"fmt"
	"sort"
)

// pickError is npm-pick-manifest's ETARGET and ENOVERSIONS.
type pickError struct {
	name, wanted string
	noVersions   bool
}

func (e *pickError) Error() string {
	if e.noVersions {
		return fmt.Sprintf("no versions available for %s", e.name)
	}
	return fmt.Sprintf("no matching version found for %s@%s", e.name, e.wanted)
}

// pickManifest is npm-pick-manifest: the version of p that npm installs
// for the spec wanted ("" for the default tag, latest). A tag is that
// dist-tag's version and a version that version; for a range, the latest
// dist-tag when it satisfies the range, is not deprecated and supports
// Node's version, else the highest version satisfying the range,
// preferring versions that are not deprecated and support Node's version.
func pickManifest(p *packument, wanted string) (*manifest, error) {
	spec := wanted
	if spec == "" {
		spec = "latest"
	}
	ds, err := parseRegistrySpec(p.name, spec)
	if err != nil {
		return nil, err
	}
	if wanted != "" && ds.typ == specTag {
		if m := p.manifest(p.distTags[wanted]); m != nil {
			return m, nil
		}
		return nil, &pickError{name: p.name, wanted: wanted}
	}
	if wanted != "" && ds.typ == specVersion {
		v, _ := cleanVersion(wanted, true)
		if m := p.manifest(v); m != nil {
			return m, nil
		}
		return nil, &pickError{name: p.name, wanted: wanted}
	}

	rng := "*"
	if ds.typ == specRange {
		rng = wanted
	}
	if def := p.distTags["latest"]; def != "" && (rng == "*" || satisfies(def, rng, semverLoose)) {
		if m := p.manifest(def); m != nil && engineOK(m) && m.Deprecated == "" {
			return m, nil
		}
	}
	if len(p.versions) == 0 {
		return nil, &pickError{name: p.name, noVersions: true}
	}

	type candidate struct {
		v      *semVer
		m      *manifest
		engine bool
		notDep bool
	}
	var candidates []candidate
	for version := range p.versions {
		if !satisfies(version, rng, semverLoose) {
			continue
		}
		m := p.manifest(version)
		if m == nil {
			continue
		}
		v, err := parseVersion(version, true)
		if err != nil {
			continue
		}
		candidates = append(candidates, candidate{v: v, m: m, engine: engineOK(m), notDep: m.Deprecated == ""})
	}
	if len(candidates) == 0 {
		return nil, &pickError{name: p.name, wanted: wanted}
	}
	b2i := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if d := b2i(a.notDep && a.engine) - b2i(b.notDep && b.engine); d != 0 {
			return d > 0
		}
		if d := b2i(a.engine) - b2i(b.engine); d != 0 {
			return d > 0
		}
		if d := b2i(a.notDep) - b2i(b.notDep); d != 0 {
			return d > 0
		}
		if c := compareVersions(a.v, b.v); c != 0 {
			return c > 0
		}
		// Versions equal as semver (1.0.0 and v1.0.0 in a broken
		// packument) keep an order that does not depend on the map.
		return a.m.Version < b.m.Version
	})
	return candidates[0].m, nil
}
