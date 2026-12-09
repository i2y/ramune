package registry

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// scopeRe is the scope of a package name.
var scopeRe = regexp.MustCompile(`^@[^/]+/`)

// ExecBin finds the file npm exec (npx) runs for arg, a command or a
// package spec, from dir. A bare name is first a bin of dir's package.json
// or of a node_modules/.bin in dir or above it. Then a package Node
// resolves from dir runs when it meets the spec (a bare name takes any
// version; a tag, the version it names). Else the package is installed
// into a directory of cacheDir named after arg, where a version or range
// keeps what it installed before and a bare name or tag asks the registry
// for its version each time. The file is the package's bin: its only one,
// else the one named after it, through the .bin link where there is one.
// res is what installing did, nil when nothing was installed.
func ExecBin(ctx context.Context, dir, cacheDir, arg string) (bin string, res *Result, err error) {
	name, spec, err := ParseArg(arg)
	if err != nil {
		return "", nil, err
	}
	ds, err := parseDepSpec(name, spec)
	if err != nil {
		return "", nil, err
	}
	bare := name == arg
	cfg, err := loadNPMConfig(dir)
	if err != nil {
		return "", nil, err
	}
	c, err := newClient(ctx, cfg)
	if err != nil {
		return "", nil, err
	}
	if bare {
		if bin, ok := ownBin(dir, arg); ok {
			return bin, nil, nil
		}
		if bin, ok := findBin(dir, arg); ok {
			return bin, nil, nil
		}
	}

	installSpec := spec
	if ds.typ == specTag {
		p, err := c.packument(ctx, ds.pkgName)
		if err != nil {
			return "", nil, err
		}
		m, err := pickManifest(p, ds.fetch)
		if err != nil {
			return "", nil, err
		}
		installSpec = m.Version
		if ds.alias {
			installSpec = "npm:" + ds.pkgName + "@" + m.Version
		}
		if ds, err = parseDepSpec(name, installSpec); err != nil {
			return "", nil, err
		}
	}
	if pkgDir, ok := findInstalled(dir, name, ds); ok {
		bin, err := execBinOf(pkgDir)
		return bin, nil, err
	}
	if bare {
		p, err := c.packument(ctx, name)
		if err != nil {
			return "", nil, err
		}
		m, err := pickManifest(p, "*")
		if err != nil {
			return "", nil, err
		}
		installSpec = m.Version
	}

	sum := sha512.Sum512([]byte(arg))
	installDir := filepath.Join(cacheDir, hex.EncodeToString(sum[:])[:16])
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return "", nil, err
	}
	pkg, _ := json.Marshal(map[string]any{"dependencies": map[string]string{name: installSpec}})
	pkg = append(pkg, '\n')
	pkgPath := filepath.Join(installDir, "package.json")
	if old, err := os.ReadFile(pkgPath); err != nil || !bytes.Equal(old, pkg) {
		if err := writeFileAtomic(pkgPath, pkg); err != nil {
			return "", nil, err
		}
	}
	res, err = Install(ctx, Options{Dir: installDir, npmrc: cfg})
	if err != nil {
		return "", nil, err
	}
	bin, err = execBinOf(filepath.Join(installDir, "node_modules", filepath.FromSlash(name)))
	return bin, res, err
}

// ownBin is a bin of the package.json in dir.
func ownBin(dir, cmd string) (string, bool) {
	_, _, bins := readBins(dir)
	if t, ok := bins[cmd]; ok {
		return filepath.Join(dir, filepath.FromSlash(t)), true
	}
	return "", false
}

// findBin looks for cmd in the node_modules/.bin of dir and its ancestors,
// as npm exec does. A .bin entry that is not a link to the file (npm's
// shims on Windows, where this installer makes no .bin) is the bin of
// that name of a package of that node_modules.
func findBin(dir, cmd string) (string, bool) {
	if cmd == "" || cmd == "." || cmd == ".." || strings.ContainsAny(cmd, `/\`) {
		return "", false
	}
	for d := dir; ; {
		nm := filepath.Join(d, "node_modules")
		link := filepath.Join(nm, ".bin", cmd)
		if fi, err := os.Lstat(link); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if fi, err := os.Stat(link); err == nil && fi.Mode().IsRegular() {
				return link, true
			}
		} else if err == nil || runtime.GOOS == "windows" {
			if t, ok := scanBin(nm, cmd); ok {
				return t, true
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

// scanBin finds the bin cmd of a package of the node_modules nm, the
// first by name.
func scanBin(nm, cmd string) (string, bool) {
	var pkgDirs []string
	entries, _ := os.ReadDir(nm)
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, ".") {
			continue
		}
		if strings.HasPrefix(n, "@") {
			scoped, _ := os.ReadDir(filepath.Join(nm, n))
			for _, s := range scoped {
				pkgDirs = append(pkgDirs, filepath.Join(nm, n, s.Name()))
			}
			continue
		}
		pkgDirs = append(pkgDirs, filepath.Join(nm, n))
	}
	sort.Strings(pkgDirs)
	for _, pkgDir := range pkgDirs {
		if t, ok := packageBins(pkgDir)[cmd]; ok {
			file := filepath.Join(pkgDir, filepath.FromSlash(t))
			if fi, err := os.Stat(file); err == nil && fi.Mode().IsRegular() {
				return file, true
			}
		}
	}
	return "", false
}

// findInstalled looks for name in the node_modules of dir and its
// ancestors, as Node resolves it, and returns its directory when that
// package meets ds.
func findInstalled(dir, name string, ds *depSpec) (string, bool) {
	for d := dir; ; {
		pkgDir := filepath.Join(d, "node_modules", filepath.FromSlash(name))
		if data, err := os.ReadFile(filepath.Join(pkgDir, "package.json")); err == nil {
			var pkg struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			}
			if json.Unmarshal(data, &pkg) != nil || pkg.Name != ds.pkgName {
				return "", false
			}
			if ds.satisfiedBy(pkg.Name, pkg.Version, "") {
				return pkgDir, true
			}
			return "", false
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", false
		}
		d = parent
	}
}

// execBinOf is the bin npm exec runs of the package in pkgDir
// (getBinFromManifest): its only bin, or the first of bins that all run
// one file, else the bin named after the package without its scope. It
// is the .bin link that runs it, where there is one.
func execBinOf(pkgDir string) (string, error) {
	name, keys, bins := readBins(pkgDir)
	targets := map[string]bool{}
	for _, t := range bins {
		targets[t] = true
	}
	key := ""
	if len(targets) == 1 {
		key = keys[0]
	} else if unscoped := scopeRe.ReplaceAllString(name, ""); bins[unscoped] != "" {
		key = unscoped
	}
	if key == "" {
		if len(bins) == 0 {
			return "", fmt.Errorf("%s has no bin to run", name)
		}
		return "", fmt.Errorf("could not determine executable to run: %s has %d bins and none is named %s", name, len(bins), scopeRe.ReplaceAllString(name, ""))
	}
	target := filepath.Join(pkgDir, filepath.FromSlash(bins[key]))
	nm := filepath.Dir(pkgDir)
	if strings.HasPrefix(filepath.Base(nm), "@") {
		nm = filepath.Dir(nm)
	}
	link := filepath.Join(nm, ".bin", key)
	if a, err := filepath.EvalSymlinks(link); err == nil {
		if b, err := filepath.EvalSymlinks(target); err == nil && a == b {
			return link, nil
		}
	}
	return target, nil
}
