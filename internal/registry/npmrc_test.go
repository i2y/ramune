package registry

import (
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// npmrcFixture is testdata/npmrc/npmrc.json, what npm's own modules answer
// for the cases of cases.json (gen.js).
type npmrcFixture struct {
	Ini []struct {
		Src string
		Top any // the keys outside sections, or "error"
	}
	EnvReplace []struct {
		S   string
		Env map[string]string
		Out string
	}
	NerfDart []struct{ URL, Out string }
	Auth     []struct{ URI, Spec, Name, Header string }
	Config   []struct {
		Name   string
		Files  map[string]string
		Env    map[string]string
		Cwd    string
		Names  []string
		Auth   []struct{ URI, Spec, Name string }
		Ramune string // "error" where Ramune fails and npm goes on
		Result map[string]any
	}
	// Minimatch has, for each pattern, a string of 0s and 1s over the
	// paths of cases.json for each (dot, partial, nocase), false before
	// true, the last option varying fastest.
	Minimatch []struct {
		Pattern string
		Results []string
	}
	// Braces are minimatch's brace expansions of patterns, without
	// duplicates, and glob's where its limit makes them differ.
	Braces []struct {
		Pattern string
		braceDigest
		Glob *braceDigest
	}
	// Canon is Canonicalize's unit and result, where they differ, for a
	// regular expression with the i flag and without the u flag.
	Canon []uint16
	// Classes are the units (outside the surrogates, and not /) that a
	// pattern of one part matches with dot and nocase, as ranges.
	Classes []struct {
		Pattern string
		Ranges  [][2]uint16
	}
	// Workspaces are mapWorkspaces's directories of trees whose every
	// directory but the bare ones has a package.json.
	Workspaces []struct {
		Tree, Bare []string
		Workspaces any
		Platforms  []string // the platforms whose result this is, when not all
		Ramune     string   // "error" where npm lists workspaces
		Result     any      // the directories, or {"error": code}
	}
}

func readNPMRCFixture(t *testing.T) (fx npmrcFixture, authConfig map[string]any) {
	fx, authConfig, _ = readNPMRCCases(t)
	return fx, authConfig
}

func readNPMRCCases(t *testing.T) (fx npmrcFixture, authConfig map[string]any, paths []string) {
	t.Helper()
	cases := &struct {
		AuthConfig *map[string]any
		Minimatch  struct{ Paths *[]string }
	}{AuthConfig: &authConfig}
	cases.Minimatch.Paths = &paths
	for file, v := range map[string]any{"npmrc.json": &fx, "cases.json": cases} {
		b, err := os.ReadFile(filepath.Join("testdata", "npmrc", file))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	return fx, authConfig, paths
}

// TestNPMRCAsNpm checks the ports of ini's decode, @npmcli/config's
// env-replace and nerf-dart and npm-registry-fetch's getAuth against npm's
// own modules.
func TestNPMRCAsNpm(t *testing.T) {
	fx, authConfig := readNPMRCFixture(t)
	for _, c := range fx.Ini {
		var got any = "error"
		if entries, err := iniDecode(c.Src); err == nil {
			top := map[string]any{}
			for _, e := range entries {
				top[e.key] = e.value
			}
			got = top
		}
		if !reflect.DeepEqual(got, c.Top) {
			t.Errorf("iniDecode(%q)\n got  %v\n want %v", c.Src, got, c.Top)
		}
	}
	for _, c := range fx.EnvReplace {
		lookup := func(k string) (string, bool) { v, ok := c.Env[k]; return v, ok }
		if got := envReplace(c.S, lookup); got != c.Out {
			t.Errorf("envReplace(%q) = %q, want %q", c.S, got, c.Out)
		}
	}
	for _, c := range fx.NerfDart {
		if got := nerfDart(c.URL); got != c.Out {
			t.Errorf("nerfDart(%q) = %q, want %q", c.URL, got, c.Out)
		}
	}
	cfg := &npmConfig{layers: []npmrcLayer{{where: "user", data: authConfig}}, defaults: map[string]any{"registry": npmRegistryURL}}
	for _, c := range fx.Auth {
		a, err := cfg.authFor(c.URI, c.Name)
		got := a.header
		if err != nil {
			got = "error"
		}
		if got != c.Header {
			t.Errorf("authFor(%s, %s) = %q, want %q (npm's spec %s)", c.URI, c.Name, got, c.Header, c.Spec)
		}
	}
}

// TestNPMConfigAsNpm loads whole configurations (builtin, global, user and
// project files, the environment) as npm does, against what npm's
// @npmcli/config, its flat options and npm-registry-fetch make of them.
func TestNPMConfigAsNpm(t *testing.T) {
	fx, _ := readNPMRCFixture(t)
	for _, c := range fx.Config {
		t.Run(c.Name, func(t *testing.T) {
			// gen.js runs npm in a directory without symbolic links.
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			sub := func(s string) string { return strings.ReplaceAll(s, "{root}", root) }
			// gen.js gives npm the prefix root/prefix and its own directory
			// root/npm, as npm finds them from node and npm-cli.js on Unix.
			// On Windows the prefix is node.exe's directory, and npm.cmd
			// runs the npm in node_modules beside it.
			node := filepath.Join(root, "prefix", "bin", "node")
			npm := filepath.Join(root, "npm", "bin", "npm-cli.js")
			builtin := filepath.Join(root, "npm", "npmrc")
			if runtime.GOOS == "windows" {
				node = filepath.Join(root, "prefix", "node.exe")
				npm = filepath.Join(root, "nodejs", "npm.cmd")
				builtin = filepath.Join(root, "nodejs", "node_modules", "npm", "npmrc")
			}
			writeNpmrc(t, npm, "")
			for f, text := range c.Files {
				p := filepath.Join(root, filepath.FromSlash(f))
				if f == "npm/npmrc" {
					p = builtin
				}
				writeNpmrc(t, p, sub(text))
			}
			dir := filepath.Join(root, filepath.FromSlash(c.Cwd))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			environ := []string{"HOME=" + filepath.Join(root, "home")}
			for k, v := range c.Env {
				environ = append(environ, k+"="+sub(v))
			}
			lookPath := func(name string) (string, error) {
				switch name {
				case "node":
					return node, nil
				case "npm":
					return npm, nil
				}
				return "", exec.ErrNotFound
			}
			cfg, err := loadNPMConfigFrom(dir, environ, lookPath)
			if _, npmFailed := c.Result["error"]; npmFailed || c.Ramune == "error" {
				if err == nil {
					t.Fatalf("loaded the configuration; npm: %v", c.Result)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			cas, caSet, err := cfg.caList()
			if err != nil {
				t.Fatal(err)
			}
			orNull := func(s string) any {
				if s == "" {
					return nil
				}
				return s
			}
			// npm's paths, with the root as {root}.
			npmPath := func(p string) any {
				if p == "" {
					return nil
				}
				return strings.Replace(filepath.ToSlash(p), filepath.ToSlash(root), "{root}", 1)
			}
			got := map[string]any{
				"localPrefix":         npmPath(cfg.localPrefix),
				"member":              npmPath(cfg.workspace),
				"registry":            cfg.registry(),
				"rejectUnauthorized":  cfg.strictSSL(),
				"ca":                  nil,
				"cert":                cfg.get("cert"),
				"key":                 cfg.get("key"),
				"proxy":               orNull(cfg.configuredProxy()),
				"noProxy":             orNull(cfg.noProxyConfig()),
				"replaceRegistryHost": cfg.get("replace-registry-host"),
				"registries":          []string{},
				"auth":                []string{},
			}
			if caSet {
				got["ca"] = cas
			}
			for _, name := range c.Names {
				got["registries"] = append(got["registries"].([]string), cfg.pickRegistry(name))
			}
			for _, a := range c.Auth {
				h := "error"
				if auth, err := cfg.authFor(a.URI, a.Name); err == nil {
					h = auth.header
				}
				got["auth"] = append(got["auth"].([]string), h)
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var gotJSON map[string]any
			if err := json.Unmarshal(b, &gotJSON); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotJSON, c.Result) {
				t.Errorf("\n got  %v\n want %v", gotJSON, c.Result)
			}
		})
	}
}

func noLookPath(string) (string, error) { return "", exec.ErrNotFound }

// TestMinimatchAsNpm checks the port of minimatch's matching against
// minimatch's results.
func TestMinimatchAsNpm(t *testing.T) {
	fx, _, paths := readNPMRCCases(t)
	for _, c := range fx.Minimatch {
		for i := range 8 {
			dot, partial, nocase := i&4 != 0, i&2 != 0, i&1 != 0
			m, err := compileGlobSet(c.Pattern, dot, nocase, minimatchBraceMax)
			if err != nil {
				t.Fatalf("%q: %v", c.Pattern, err)
			}
			for j, p := range paths {
				if got, want := m.match(p, partial), c.Results[i][j] == '1'; got != want {
					t.Errorf("minimatch(%q, %q, {dot: %v, partial: %v, nocase: %v}) = %v, want %v", p, c.Pattern, dot, partial, nocase, got, want)
				}
			}
		}
	}
	if len(fx.Canon) < 2000 {
		t.Fatalf("%d Canonicalize entries", len(fx.Canon)/2)
	}
	canon := map[uint16]uint16{}
	for i := 0; i+1 < len(fx.Canon); i += 2 {
		canon[fx.Canon[i]] = fx.Canon[i+1]
	}
	stale := false
	for u := range 0x10000 {
		want, ok := canon[uint16(u)]
		if !ok {
			want = uint16(u)
		}
		if got := jsCanonicalize(uint16(u)); got != want {
			stale = true
			t.Errorf("Canonicalize(U+%04X) = U+%04X, want U+%04X", u, got, want)
		}
	}
	if stale {
		t.Logf("zcanon.go for npmrc.json's canon:\n%s", canonRangesSource(canon))
	}
	for _, c := range fx.Classes {
		m, err := compileGlobSet(c.Pattern, true, true, minimatchBraceMax)
		if err != nil {
			t.Fatalf("%q: %v", c.Pattern, err)
		}
		in := func(u uint16) bool {
			for _, r := range c.Ranges {
				if r[0] <= u && u <= r[1] {
					return true
				}
			}
			return false
		}
		bad := 0
		for u := range 0x10000 {
			if (u >= 0xd800 && u < 0xe000) || u == '/' {
				continue
			}
			if got, want := m.match(string(rune(u)), false), in(uint16(u)); got != want && bad < 5 {
				bad++
				t.Errorf("minimatch(U+%04X, %q, {dot: true, nocase: true}) = %v, want %v", u, c.Pattern, got, want)
			}
		}
	}
}

// braceDigest is an expansion: its patterns, or for a long one their
// number and the SHA-256 of the patterns joined by NULs.
type braceDigest struct {
	Result []string
	Count  int
	SHA256 string
}

func (d braceDigest) equal(got []string) bool {
	if d.SHA256 == "" {
		return slices.Equal(got, d.Result) || len(got) == 0 && len(d.Result) == 0
	}
	sum := sha256.Sum256([]byte(strings.Join(got, "\x00")))
	return len(got) == d.Count && hex.EncodeToString(sum[:]) == d.SHA256
}

// TestBraceExpandAsNpm checks the port of brace-expansion against
// minimatch's braceExpand, with minimatch's limit and with glob's.
func TestBraceExpandAsNpm(t *testing.T) {
	fx, _ := readNPMRCFixture(t)
	if len(fx.Braces) == 0 {
		t.Fatal("no brace expansions in npmrc.json")
	}
	for _, c := range fx.Braces {
		for _, x := range []struct {
			max  int
			want braceDigest
		}{{minimatchBraceMax, c.braceDigest}, {globBraceMax, *cmp.Or(c.Glob, &c.braceDigest)}} {
			got, err := braceExpand(c.Pattern, x.max)
			if err != nil {
				t.Errorf("braceExpand(%.80q, %d): %v", c.Pattern, x.max, err)
				continue
			}
			if !x.want.equal(got) {
				t.Errorf("braceExpand(%.80q, %d) = %d patterns %.100q, want npm's %d %.100q", c.Pattern, x.max, len(got), got, max(x.want.Count, len(x.want.Result)), x.want.Result)
			}
		}
	}
	// brace-expansion's placeholders, of a random length, decide where npm
	// cuts this expansion short (72,929 patterns in one run).
	if _, err := braceExpand("{}{1..100000}", minimatchBraceMax); !errors.Is(err, errBraceLength) {
		t.Errorf("braceExpand of {} and 100,000 numbers: %v, want errBraceLength", err)
	}
}

// TestWorkspacePatternLength checks minimatch's limit on the length of a
// pattern: glob refuses a pattern with the slash mapWorkspaces adds past
// 65,536 characters, and glob's Ignore a negated pattern past it.
func TestWorkspacePatternLength(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "packages", "a")
	writeNpmrc(t, filepath.Join(dir, "package.json"), `{"name":"a"}`)
	for _, c := range []struct {
		pattern string
		fails   bool
	}{
		{strings.Repeat("1", 65535), false},
		{strings.Repeat("1", 65536), true},
		{"!" + strings.Repeat("1", 65536), false},
		{"!" + strings.Repeat("1", 65537), true},
	} {
		in, err := isWorkspace(root, []any{"packages/*", c.pattern}, dir)
		if c.fails && !errors.Is(err, errPatternLength) || !c.fails && (err != nil || !in) {
			t.Errorf("a pattern of %d characters: %v, %v", len(c.pattern), in, err)
		}
	}
}

// TestMapWorkspacesAsNpm checks, for each directory of a tree, whether
// isWorkspace finds it among the workspaces mapWorkspaces lists.
func TestMapWorkspacesAsNpm(t *testing.T) {
	fx, _ := readNPMRCFixture(t)
	for _, c := range fx.Workspaces {
		name, _ := json.Marshal(c.Workspaces)
		t.Run(string(name), func(t *testing.T) {
			if platform := strings.Replace(runtime.GOOS, "windows", "win32", 1); c.Platforms != nil && !slices.Contains(c.Platforms, platform) {
				t.Skipf("npm's result on %v", c.Platforms)
			}
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dirs := map[string]bool{}
			for _, d := range c.Tree {
				writeNpmrc(t, filepath.Join(root, filepath.FromSlash(d), "package.json"), `{"name":"`+strings.ReplaceAll(d, "/", "-")+`"}`)
			}
			for _, d := range append(append([]string{}, c.Tree...), c.Bare...) {
				if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
					t.Fatal(err)
				}
				for p := d; p != "."; p = filepath.Dir(p) {
					dirs[filepath.ToSlash(p)] = true
				}
			}
			var got []string
			var gotErr error
			for _, d := range slices.Sorted(maps.Keys(dirs)) {
				in, err := isWorkspace(root, c.Workspaces, filepath.Join(root, filepath.FromSlash(d)))
				if err != nil {
					gotErr = err
					break
				}
				if in {
					got = append(got, d)
				}
			}
			_, npmFailed := c.Result.(map[string]any)
			switch {
			case npmFailed || c.Ramune == "error":
				if gotErr == nil {
					t.Errorf("listed %q; npm: %v", got, c.Result)
				}
			case gotErr != nil:
				t.Errorf("%v; npm lists %v", gotErr, c.Result)
			default:
				var want []string
				for _, d := range c.Result.([]any) {
					want = append(want, d.(string))
				}
				if !slices.Equal(got, want) {
					t.Errorf("listed %q, npm %q", got, want)
				}
			}
		})
	}
}

// TestNPMConfigRealDirectory checks that the project is looked for from
// the directory's real path, as npm looks from process.cwd(): from a link
// to a directory below a project, that project's .npmrc applies.
func TestNPMConfigRealDirectory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeNpmrc(t, filepath.Join(root, "real", "package.json"), "{}")
	writeNpmrc(t, filepath.Join(root, "real", ".npmrc"), "@r:registry=https://r.example/\n")
	if err := os.MkdirAll(filepath.Join(root, "real", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "real", "app"), filepath.Join(root, "link")); err != nil {
		t.Skip("no symbolic links:", err)
	}
	cfg, err := loadNPMConfigFrom(filepath.Join(root, "link"), []string{"HOME=" + filepath.Join(root, "home")}, noLookPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.pickRegistry("@r/x"); got != "https://r.example/" {
		t.Errorf("registry of @r/x from the link: %s, want the project's https://r.example/", got)
	}
}

func writeNpmrc(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNPMConfigValues(t *testing.T) {
	for s, want := range map[string]string{
		"a\xffb":           "a�b",
		"\xe2\x82A":        "�A",
		"\xed\xa0\x80":     "���",
		"\xf0\x9f\x98":     "�",
		"\xf4\x90\x80\x80": "����",
		"ok ü":             "ok ü",
	} {
		if got := decodeUTF8(s); got != want {
			t.Errorf("decodeUTF8(%q) = %q, want %q", s, got, want)
		}
	}
	for s, want := range map[string][2]bool{
		"": {true, true}, " 0 ": {true, true}, "-0.0e5": {true, true}, ".0": {true, true}, "0x00": {true, true},
		"1": {true, false}, "0b10": {true, false}, "1e-400": {true, false}, "Infinity": {true, false},
		"-0x1": {false, false}, "1_0": {false, false}, "no": {false, false}, "0x": {false, false}, ".": {false, false},
	} {
		if numeric, zero := jsNumericString(s); numeric != want[0] || zero != want[1] {
			t.Errorf("jsNumericString(%q) = %v, %v, want %v, %v", s, numeric, zero, want[0], want[1])
		}
	}
	for v, want := range map[any]string{nil: "null", true: "true", 1e21: "1e+21", 0.1: "0.1", 1.5e-7: "1.5e-7"} {
		if got := jsString(v); got != want {
			t.Errorf("jsString(%v) = %q, want %q", v, got, want)
		}
	}
	if got := jsString([]any{"a", nil, 1.0}); got != "a,,1" {
		t.Errorf("jsString of an array = %q", got)
	}
}

// TestNPMConfigTarballURL checks the move of tarball URLs to the registry
// by arborist's #registryResolved and pacote's RemoteFetcher.
func TestNPMConfigTarballURL(t *testing.T) {
	const npmjs = "https://registry.npmjs.org/a/-/a-1.0.0.tgz"
	for _, c := range []struct {
		rrh, registry, resolved, want string
	}{
		// The registry's path is kept (arborist), the npm registry's host
		// moved by default.
		{"", "https://mirror.example/npm/", npmjs, "https://mirror.example/npm/a/-/a-1.0.0.tgz"},
		{"npmjs", "http://127.0.0.1:4873", npmjs, "http://127.0.0.1:4873/a/-/a-1.0.0.tgz"},
		{"", "https://mirror.example/npm/", "https://other.example/a/-/a.tgz", "https://other.example/a/-/a.tgz"},
		// On the npm registry, pacote's new URL(pathname, registry) drops
		// the query.
		{"", npmRegistryURL, npmjs + "?x=1", npmjs},
		{"never", "https://mirror.example/", npmjs, npmjs},
		{"always", "https://mirror.example/", "https://other.example/a/-/a.tgz?x=1", "https://mirror.example/a/-/a.tgz"},
		{"always", "https://mirror.example/npm/", "https://mirror.example/npm/a/-/a.tgz", "https://mirror.example/npm/a/-/a.tgz"},
		// A host name matches whatever the port; the registry's port is
		// the URL's.
		{"other.example", "https://mirror.example/", "https://other.example:8443/a.tgz?x=1", "https://mirror.example/a.tgz?x=1"},
		{"other.example", "https://mirror.example/", npmjs, npmjs},
		// A URL names a host and a path prefix, which the registry's path
		// replaces.
		{"https://old.example/prefix/", "https://mirror.example/npm/", "https://old.example/prefix/a/-/a.tgz", "https://mirror.example/npm/a/-/a.tgz"},
		{"https://old.example/prefix/", "https://mirror.example/npm/", "https://old.example/other/a.tgz", "https://old.example/other/a.tgz"},
		{"https://old.example/", "https://mirror.example/npm/", "https://old.example/a.tgz", "https://mirror.example/npm/a.tgz"},
		// A host with a port parses as a URL of the scheme "localhost"
		// without a host name, which arborist's host names never match,
		// but pacote compares it with the URL's host and port.
		{"localhost:8080", "https://mirror.example/npm/", "http://localhost:8080/a.tgz?x=1", "https://mirror.example/a.tgz"},
		{"localhost:8080", "https://mirror.example/", "http://localhost:8081/a.tgz", "http://localhost:8081/a.tgz"},
	} {
		data := map[string]any{"registry": c.registry}
		if c.rrh != "" {
			data["replace-registry-host"] = c.rrh
		}
		cfg := &npmConfig{layers: []npmrcLayer{{where: "user", data: data}}, defaults: map[string]any{}}
		got, err := cfg.tarballURL(c.resolved)
		if err != nil || got != c.want {
			t.Errorf("replace-registry-host=%q registry=%s: %s became %s (%v), want %s", c.rrh, c.registry, c.resolved, got, err, c.want)
		}
	}
}

// TestNPMConfigProxy checks @npmcli/agent's choice of proxy.
func TestNPMConfigProxy(t *testing.T) {
	for _, c := range []struct {
		config    map[string]any
		env       map[string]string
		url, want string
	}{
		{map[string]any{"https-proxy": "http://hp.example:1/", "proxy": "http://p.example:2/"}, nil, "http://r.example/", "http://hp.example:1/"},
		{map[string]any{"proxy": "http://p.example:2/"}, map[string]string{"https_proxy": "http://e.example:1"}, "https://r.example/", "http://p.example:2/"},
		{nil, map[string]string{"https_proxy": "http://e1.example:1", "http_proxy": "http://e2.example:2"}, "http://r.example/", "http://e1.example:1"},
		{nil, map[string]string{"http_proxy": "http://e2.example:2"}, "https://r.example/", ""},
		{nil, map[string]string{"http_proxy": "http://e2.example:2"}, "http://r.example/", "http://e2.example:2"},
		{nil, map[string]string{"proxy": "http://e3.example:3"}, "http://r.example/", "http://e3.example:3"},
		// Loopback addresses go through the proxy too, unless no_proxy
		// names them.
		{nil, map[string]string{"https_proxy": "http://e.example:1"}, "https://127.0.0.1:8443/", "http://e.example:1"},
		{nil, map[string]string{"https_proxy": "http://e.example:1", "no_proxy": "r.example"}, "https://a.r.example/", ""},
		{nil, map[string]string{"https_proxy": "http://e.example:1", "no_proxy": "x.example, .r.example."}, "https://r.example/", ""},
		{nil, map[string]string{"https_proxy": "http://e.example:1", "no_proxy": "r.example"}, "https://notr.example/", "http://e.example:1"},
		{nil, map[string]string{"https_proxy": "http://e.example:1", "no_proxy": "*"}, "https://r.example/", "http://e.example:1"},
		{map[string]any{"noproxy": []any{"a.example", "r.example"}}, map[string]string{"https_proxy": "http://e.example:1", "no_proxy": "zzz"}, "https://r.example/", ""},
		{map[string]any{"proxy": "socks://s.example:1080"}, nil, "https://r.example/", "socks5://s.example:1080"},
	} {
		cfg := &npmConfig{layers: []npmrcLayer{{where: "user", data: c.config}}, defaults: map[string]any{}, proxyEnv: c.env}
		u, _ := url.Parse(c.url)
		p, err := cfg.proxyFor(u)
		got := ""
		if p != nil {
			got = p.String()
		}
		if err != nil || got != c.want {
			t.Errorf("%v %v: proxy for %s = %q (%v), want %q", c.config, c.env, c.url, got, err, c.want)
		}
	}
	for _, proxy := range []string{"proxy.example:8080", "ftp://p.example/", "socks4://p.example/"} {
		cfg := &npmConfig{layers: []npmrcLayer{{where: "user", data: map[string]any{"proxy": proxy}}}, defaults: map[string]any{}}
		u, _ := url.Parse("https://r.example/")
		if _, err := cfg.proxyFor(u); err == nil {
			t.Errorf("proxy %s was accepted", proxy)
		}
	}
}

// TestNPMConfigLegacyAuth checks npm's refusal of credentials that are not
// scoped to a registry, and its order of the problems.
func TestNPMConfigLegacyAuth(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	writeNpmrc(t, filepath.Join(proj, "package.json"), "{}")
	writeNpmrc(t, filepath.Join(proj, ".npmrc"), "registry=https://r.example/x/\n_auth=abc\n")
	writeNpmrc(t, filepath.Join(home, ".npmrc"), "username=u\n_authtoken=t\n")
	_, err := loadNPMConfigFrom(proj, []string{"HOME=" + home}, noLookPath)
	want := "invalid auth configuration found: `_authtoken` is not allowed in user config, `username` is not allowed in user config, `_auth` must be renamed to `//r.example/x/:_auth` in project config"
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error %v, want %q", err, want)
	}
}

// TestRedirectDropsAuthorization checks make-fetch-happen's rule: a
// redirect to another host name drops the authorization header for the
// rest of the redirects; one to another port keeps it.
func TestRedirectDropsAuthorization(t *testing.T) {
	var got []string
	var final, other *httptest.Server
	final = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, "final "+r.Header.Get("Authorization"))
		w.Write([]byte("{}"))
	}))
	defer final.Close()
	other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, "other "+r.Header.Get("Authorization"))
		if r.URL.Path == "/to-localhost" {
			http.Redirect(w, r, strings.Replace(final.URL, "127.0.0.1", "localhost", 1)+"/back", http.StatusFound)
			return
		}
		http.Redirect(w, r, final.URL+"/same-host", http.StatusFound)
	}))
	defer other.Close()
	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, "start "+r.Header.Get("Authorization"))
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer start.Close()
	u, _ := url.Parse(start.URL)
	cfg := &npmConfig{
		layers:   []npmrcLayer{{where: "user", data: map[string]any{"//" + u.Host + "/:_authToken": "tok", "registry": start.URL + "/"}}},
		defaults: map[string]any{"strict-ssl": true},
	}
	c, err := newClient(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string][]string{
		"/same-host":    {"start Bearer tok", "other Bearer tok", "final Bearer tok"},
		"/to-localhost": {"start Bearer tok", "other Bearer tok", "final "},
	} {
		got = nil
		if _, err := c.get(context.Background(), start.URL+path, "application/json", "p"); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

// TestClientCertificate fetches from a registry that requires a client
// certificate, trusting only the cafile's authority.
func TestClientCertificate(t *testing.T) {
	dir := t.TempDir()
	newKey := func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	caKey := newKey()
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test ca"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(serial int64, usage x509.ExtKeyUsage) (certPEM, keyPEM []byte) {
		k := newKey()
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: "test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			ExtKeyUsage: []x509.ExtKeyUsage{usage}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &k.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		kb, err := x509.MarshalECPrivateKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	}
	serverCert, serverKey := issue(2, x509.ExtKeyUsageServerAuth)
	clientCert, clientKey := issue(3, x509.ExtKeyUsageClientAuth)
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"ok":true}`)) }))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	defer srv.Close()
	caFile := filepath.Join(dir, "ca.pem")
	writeNpmrc(t, caFile, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})))
	writeNpmrc(t, filepath.Join(dir, "client.pem"), string(clientCert))
	writeNpmrc(t, filepath.Join(dir, "client-key.pem"), string(clientKey))
	u, _ := url.Parse(srv.URL)
	nerf := "//" + u.Host + "/"
	fetch := func(data map[string]any) error {
		cfg := &npmConfig{layers: []npmrcLayer{{where: "user", data: data}}, defaults: map[string]any{"strict-ssl": true}}
		c, err := newClient(context.Background(), cfg)
		if err != nil {
			return err
		}
		_, err = c.get(context.Background(), srv.URL+"/p", "application/json", "p")
		return err
	}
	withCert := map[string]any{"cafile": caFile, nerf + ":certfile": filepath.Join(dir, "client.pem"), nerf + ":keyfile": filepath.Join(dir, "client-key.pem")}
	if err := fetch(withCert); err != nil {
		t.Errorf("with the client certificate: %v", err)
	}
	if err := fetch(map[string]any{"cafile": caFile}); err == nil {
		t.Errorf("without a client certificate: no error")
	}
	// The cert and key configs are the certificate for every registry.
	if err := fetch(map[string]any{"cafile": caFile, "cert": string(clientCert), "key": string(clientKey)}); err != nil {
		t.Errorf("with the cert and key configs: %v", err)
	}
	// Without the cafile the system's authorities do not know the server.
	delete(withCert, "cafile")
	if err := fetch(withCert); err == nil {
		t.Errorf("without the cafile: no error")
	}
	withCert["strict-ssl"] = false
	if err := fetch(withCert); err != nil {
		t.Errorf("with strict-ssl=false: %v", err)
	}
}

// npmrcScenario is a project whose .npmrc maps @corp to a private
// registry that needs a token, while the public registry (the configured
// one) has a package of the same name. The private registry's tarballs
// are on another host name of the same server, which gets no credentials.
func npmrcScenario(t *testing.T) (pub, priv *fakeRegistry, dir string) {
	pub = newFakeRegistry(t)
	priv = newFakeRegistryServer(t)
	priv.token = "s3cret"
	u, err := url.Parse(priv.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	priv.tarballBase = "http://localhost:" + u.Port()
	pub.add("left-pad", "1.0.0", &fakePkg{})
	pub.add("@corp/util", "9.9.9", &fakePkg{})
	priv.add("@corp/util", "1.0.0", &fakePkg{deps: map[string]string{"left-pad": "^1.0.0"}})
	dir = writeProject(t, `{"name":"app","version":"1.0.0","dependencies":{"@corp/util":"*"}}`)
	writeNpmrc(t, filepath.Join(dir, ".npmrc"), "@corp:registry="+priv.srv.URL+"/\n//"+u.Host+"/:_authToken=${CORP_TOKEN}\n")
	t.Setenv("CORP_TOKEN", "s3cret")
	return pub, priv, dir
}

// TestInstallUsesNpmrc installs the scenario: @corp/util comes from the
// private registry with the token, which no other request carries.
func TestInstallUsesNpmrc(t *testing.T) {
	pub, priv, dir := npmrcScenario(t)
	if _, err := Install(context.Background(), Options{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "node_modules", "@corp", "util", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Version string }
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.0.0" {
		t.Errorf("@corp/util %s installed, want the private registry's 1.0.0", m.Version)
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "left-pad")); err != nil {
		t.Errorf("left-pad from the public registry: %v", err)
	}
	u, _ := url.Parse(priv.srv.URL)
	want := []string{
		u.Host + " @corp%2futil Bearer s3cret",
		"localhost:" + u.Port() + " @corp%2futil/-/util-1.0.0.tgz ",
	}
	if got := slices.Sorted(slices.Values(priv.seen)); !reflect.DeepEqual(got, want) {
		t.Errorf("private registry requests:\n got  %q\n want %q", got, want)
	}
	for _, s := range pub.seen {
		if strings.Contains(s, "@corp") || strings.HasSuffix(s, "s3cret") {
			t.Errorf("public registry request %q", s)
		}
	}

	// Without the token, the private registry refuses, and nothing comes
	// from the public registry in its place.
	t.Setenv("CORP_TOKEN", "")
	os.RemoveAll(filepath.Join(dir, "node_modules"))
	os.Remove(filepath.Join(dir, LockfileName))
	_, err = Install(context.Background(), Options{Dir: dir})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("install without the token: %v", err)
	}
}

// replaceHostScenario is a registry below a path, whose packuments give
// tarball URLs on the host name localhost, outside that path, and an
// .npmrc with replace-registry-host and a token for the registry's path.
func replaceHostScenario(t *testing.T, rrh string) (regs map[string]*fakeRegistry, dir string) {
	r := newFakeRegistry(t)
	r.prefixes = []string{"npm/"}
	u, err := url.Parse(r.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.tarballBase = "http://localhost:" + u.Port()
	t.Setenv("npm_config_registry", r.srv.URL+"/npm/")
	t.Setenv("NPM_CONFIG_REGISTRY", r.srv.URL+"/npm/")
	r.add("x", "1.0.0", &fakePkg{})
	dir = writeProject(t, `{"name":"app","version":"1.0.0","dependencies":{"x":"1.0.0"}}`)
	writeNpmrc(t, filepath.Join(dir, ".npmrc"), "replace-registry-host="+strings.ReplaceAll(rrh, "PORT", u.Port())+"\n//"+u.Host+"/npm/:_authToken=tok\n")
	return map[string]*fakeRegistry{"reg": r}, dir
}

// TestInstallNpmrcAsNpm runs the scenarios through npm (RAMUNE_NPM) and
// compares the requests, with their authorization, to Ramune's.
func TestInstallNpmrcAsNpm(t *testing.T) {
	npm := os.Getenv("RAMUNE_NPM")
	if npm == "" {
		t.Skip("RAMUNE_NPM is not set")
	}
	scenarios := map[string]func(t *testing.T) (map[string]*fakeRegistry, string){
		"scoped registry": func(t *testing.T) (map[string]*fakeRegistry, string) {
			pub, priv, dir := npmrcScenario(t)
			return map[string]*fakeRegistry{"pub": pub, "priv": priv}, dir
		},
	}
	for _, rrh := range []string{"npmjs", "localhost", "localhost:PORT", "always", "never", "http://localhost:PORT/"} {
		scenarios["replace-registry-host="+rrh] = func(t *testing.T) (map[string]*fakeRegistry, string) {
			return replaceHostScenario(t, rrh)
		}
	}
	for name, scenario := range scenarios {
		t.Run(name, func(t *testing.T) {
			requests := func(install func(dir string)) map[string][]string {
				regs, dir := scenario(t)
				install(dir)
				out := map[string][]string{}
				for name, r := range regs {
					port := r.srv.URL[strings.LastIndexByte(r.srv.URL, ':')+1:]
					var seen []string
					for _, s := range r.seen {
						s = strings.ReplaceAll(s, port, "PORT")
						if !slices.Contains(seen, s) {
							seen = append(seen, s)
						}
					}
					slices.Sort(seen)
					out[name] = seen
				}
				return out
			}
			ramune := requests(func(dir string) {
				if _, err := Install(context.Background(), Options{Dir: dir}); err != nil {
					t.Fatal(err)
				}
			})
			npmSeen := requests(func(dir string) {
				cmd := exec.Command(npm, "install", "--ignore-scripts", "--no-audit", "--no-fund", "--no-update-notifier",
					"--cache", filepath.Join(t.TempDir(), "cache"))
				cmd.Dir = dir
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "CORP_TOKEN=s3cret"}
				for _, k := range []string{"npm_config_registry", "npm_config_userconfig", "npm_config_globalconfig"} {
					cmd.Env = append(cmd.Env, k+"="+os.Getenv(k))
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("npm install: %v\n%s", err, out)
				}
			})
			if !reflect.DeepEqual(ramune, npmSeen) {
				t.Errorf("requests differ:\n ramune %q\n npm    %q", ramune, npmSeen)
			}
			t.Logf("requests: %q", ramune)
		})
	}
}

// canonRangesSource is the jsCanonRanges of zcanon.go for canon: runs of
// units with one delta and a stride of 1 or 2.
func canonRangesSource(canon map[uint16]uint16) string {
	var ranges []canonRange
	for _, u := range slices.Sorted(maps.Keys(canon)) {
		delta := int32(canon[u]) - int32(u)
		if n := len(ranges); n > 0 {
			r := &ranges[n-1]
			if r.delta == delta && ((r.lo == r.hi && (u-r.hi == 1 || u-r.hi == 2)) || (r.lo != r.hi && u-r.hi == r.stride)) {
				if r.lo == r.hi {
					r.stride = u - r.hi
				}
				r.hi = u
				continue
			}
		}
		ranges = append(ranges, canonRange{lo: u, hi: u, stride: 1, delta: delta})
	}
	var b strings.Builder
	for _, r := range ranges {
		fmt.Fprintf(&b, "\t{0x%04x, 0x%04x, %d, %d},\n", r.lo, r.hi, r.stride, r.delta)
	}
	return b.String()
}

// TestCanonRangesSource checks that canonRangesSource writes zcanon.go's
// table for the table zcanon.go has.
func TestCanonRangesSource(t *testing.T) {
	canon := map[uint16]uint16{}
	for u := range 0x10000 {
		if c := jsCanonicalize(uint16(u)); c != uint16(u) {
			canon[uint16(u)] = c
		}
	}
	src, err := os.ReadFile("zcanon.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), canonRangesSource(canon)) {
		t.Error("canonRangesSource does not write zcanon.go's ranges")
	}
}

// TestInstallRefusesWorkspace checks that ramune install stops in a
// workspace of a project that declares workspaces, as it does in the
// project, before it fetches anything.
func TestInstallRefusesWorkspace(t *testing.T) {
	isolateNPMConfig(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeNpmrc(t, filepath.Join(root, "package.json"), `{"workspaces":["packages/*"]}`)
	writeNpmrc(t, filepath.Join(root, ".npmrc"), "registry=http://127.0.0.1:1/\n")
	member := filepath.Join(root, "packages", "a")
	writeNpmrc(t, filepath.Join(member, "package.json"), `{"name":"a","dependencies":{"ms":"^2.1.0"}}`)
	for _, dir := range []string{root, member} {
		_, err := Install(context.Background(), Options{Dir: dir})
		if err == nil || !strings.Contains(err.Error(), "workspaces") {
			t.Errorf("Install in %s: %v, want the workspaces error", dir, err)
		}
	}
	cfg, err := loadNPMConfig(member)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.localPrefix != root || cfg.workspace != member || cfg.registry() != "http://127.0.0.1:1/" {
		t.Errorf("configuration of the workspace: prefix %s, workspace %s, registry %s", cfg.localPrefix, cfg.workspace, cfg.registry())
	}
}
