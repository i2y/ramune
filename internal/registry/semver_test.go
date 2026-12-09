package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// semverFixture is testdata/semver/node.json, node-semver's and
// npm-pick-manifest's answers recorded by testdata/semver/gen.js.
type semverFixture struct {
	Versions        []string             `json:"versions"`
	Ranges          []string             `json:"ranges"`
	Satisfies       map[string][]string  `json:"satisfies"`
	ValidRange      map[string][]*string `json:"validRange"`
	ValidVersion    map[string][]*string `json:"validVersion"`
	Clean           []*string            `json:"clean"`
	CompareVersions []string             `json:"compareVersions"`
	Compare         []string             `json:"compare"`
	SubsetRanges    []string             `json:"subsetRanges"`
	Subset          []string             `json:"subset"`
	IntersectRanges []string             `json:"intersectRanges"`
	Intersects      map[string][]string  `json:"intersects"`
	Pick            []struct {
		Packument string `json:"packument"`
		Spec      string `json:"spec"`
		Result    string `json:"result"`
	} `json:"pick"`
	Packuments map[string]struct {
		Versions   []string          `json:"versions"`
		Latest     *string           `json:"latest"`
		Tags       map[string]string `json:"tags"`
		Deprecated []string          `json:"deprecated"`
		Engines    map[string]string `json:"engines"`
	} `json:"packuments"`
}

func loadSemverFixture(t *testing.T) *semverFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "semver", "node.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f semverFixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return &f
}

var semverModes = map[string]semverOptions{
	"loose":  {loose: true},
	"strict": {},
	"pre":    {includePrerelease: true},
}

func TestSemverSatisfiesAsNodeSemver(t *testing.T) {
	f := loadSemverFixture(t)
	for mode, opts := range semverModes {
		rows := f.Satisfies[mode]
		if len(rows) != len(f.Ranges) {
			t.Fatalf("%s: %d rows for %d ranges", mode, len(rows), len(f.Ranges))
		}
		for i, rng := range f.Ranges {
			for j, v := range f.Versions {
				want := rows[i][j] == '1'
				if got := satisfies(v, rng, opts); got != want {
					t.Errorf("%s: satisfies(%q, %q) = %v, want %v", mode, v, rng, got, want)
				}
			}
		}
	}
}

func TestSemverValidRangeAsNodeSemver(t *testing.T) {
	f := loadSemverFixture(t)
	for mode, opts := range semverModes {
		for i, rng := range f.Ranges {
			want := f.ValidRange[mode][i] != nil
			_, err := parseRange(rng, opts)
			if got := err == nil; got != want {
				t.Errorf("%s: validRange(%q) valid = %v, want %v (%v)", mode, rng, got, want, err)
			}
		}
	}
}

func TestSemverValidVersionAsNodeSemver(t *testing.T) {
	f := loadSemverFixture(t)
	for mode, loose := range map[string]bool{"loose": true, "strict": false} {
		for i, v := range f.Versions {
			want := f.ValidVersion[mode][i]
			got, ok := validVersion(v, loose)
			switch {
			case want == nil && ok:
				t.Errorf("%s: valid(%q) = %q, want null", mode, v, got)
			case want != nil && (!ok || got != *want):
				t.Errorf("%s: valid(%q) = %q (%v), want %q", mode, v, got, ok, *want)
			}
		}
	}
	for i, v := range f.Versions {
		want := f.Clean[i]
		got, ok := cleanVersion(v, true)
		switch {
		case want == nil && ok:
			t.Errorf("clean(%q) = %q, want null", v, got)
		case want != nil && (!ok || got != *want):
			t.Errorf("clean(%q) = %q (%v), want %q", v, got, ok, *want)
		}
	}
}

func TestSemverCompareAsNodeSemver(t *testing.T) {
	f := loadSemverFixture(t)
	parsed := make([]*semVer, len(f.CompareVersions))
	for i, v := range f.CompareVersions {
		p, err := parseVersion(v, true)
		if err != nil {
			t.Fatalf("parseVersion(%q): %v", v, err)
		}
		parsed[i] = p
	}
	for i, a := range parsed {
		for j, b := range parsed {
			want := int(f.Compare[i][j]) - int('0')
			switch f.Compare[i][j] {
			case '-':
				want = -1
			case '+':
				want = 1
			}
			if got := compareVersions(a, b); got != want {
				t.Errorf("compare(%q, %q) = %d, want %d", f.CompareVersions[i], f.CompareVersions[j], got, want)
			}
		}
	}
}

func TestSemverSubsetAsNodeSemver(t *testing.T) {
	f := loadSemverFixture(t)
	for i, sub := range f.SubsetRanges {
		for j, dom := range f.Ranges {
			want := f.Subset[i][j]
			if want == 't' {
				// node-semver throws on an invalid range; subsetRange
				// answers false.
				if subsetRange(sub, dom, semverLoose) {
					t.Errorf("subset(%q, %q) = true, want false (node-semver throws)", sub, dom)
				}
				continue
			}
			if got := subsetRange(sub, dom, semverLoose); got != (want == '1') {
				t.Errorf("subset(%q, %q) = %v, want %v", sub, dom, got, want == '1')
			}
		}
	}
}

func TestSemverIntersectsAsNodeSemver(t *testing.T) {
	f := loadSemverFixture(t)
	if len(f.IntersectRanges) == 0 {
		t.Fatal("the fixture has no intersects rows")
	}
	for mode, opts := range semverModes {
		rows := f.Intersects[mode]
		if len(rows) != len(f.IntersectRanges) {
			t.Fatalf("%s: %d rows for %d ranges", mode, len(rows), len(f.IntersectRanges))
		}
		for i, r1 := range f.IntersectRanges {
			for j, r2 := range f.Ranges {
				want := rows[i][j]
				got, err := intersectsRange(r1, r2, opts)
				switch {
				case want == 't':
					if err == nil {
						t.Errorf("%s: intersects(%q, %q) = %v, want an error (node-semver throws)", mode, r1, r2, got)
					}
				case err != nil:
					t.Errorf("%s: intersects(%q, %q): %v, want %v", mode, r1, r2, err, want == '1')
				case got != (want == '1'):
					t.Errorf("%s: intersects(%q, %q) = %v, want %v", mode, r1, r2, got, want == '1')
				}
			}
		}
	}
}
