package ramune

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/i2y/ramune/internal/registry"
)

// Dependencies declares npm package dependencies that are automatically
// installed, bundled with esbuild, and evaluated in the JSC context.
// Packages are specified as "name" or "name@version" (e.g., "lodash@4").
// Subpath imports are also supported (e.g., "react-dom/server"); the base
// package is installed and the subpath is imported separately in the bundle.
// The bundle is cached in ~/.cache/ramune/jsbundles/<hash>/.
// Packages are fetched directly from the npm registry — no npm or bun required.
func Dependencies(pkgs ...string) Option {
	return func(c *config) {
		c.dependencies = pkgs
	}
}

// PreloadJS sets JavaScript code that will be executed before loading
// dependency bundles. This is useful for providing polyfills required by
// bundled packages (e.g., MessageChannel for React).
func PreloadJS(code string) Option {
	return func(c *config) {
		c.preloadJS = code
	}
}

// ensureBundle returns the bundled JS source for the given packages,
// using a cached bundle if available.
func ensureBundle(pkgs []string, nodeCompat bool) (string, string, error) {
	hash := hashPkgs(pkgs, nodeCompat)
	bundlePath := filepath.Join(jsCacheDir(hash), "bundle.js")
	nodeModulesDir := filepath.Join(jsCacheDir(hash), "node_modules")

	// Cache hit.
	if data, err := os.ReadFile(bundlePath); err == nil {
		nmDir := ""
		if fi, err := os.Stat(nodeModulesDir); err == nil && fi.IsDir() {
			nmDir = nodeModulesDir
		}
		return string(data), nmDir, nil
	}

	// Cache miss: install from npm registry + bundle with esbuild.
	workDir := filepath.Join(jsCacheDir(hash), "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return "", "", fmt.Errorf("ramune: failed to create work dir: %w", err)
	}

	if err := installPackages(workDir, pkgs); err != nil {
		os.RemoveAll(jsCacheDir(hash))
		return "", "", err
	}

	bundle, err := bundlePackages(workDir, pkgs, nodeCompat)
	if err != nil {
		os.RemoveAll(jsCacheDir(hash))
		return "", "", err
	}

	if err := os.WriteFile(bundlePath, []byte(bundle), 0o644); err != nil {
		return "", "", fmt.Errorf("ramune: failed to write bundle cache: %w", err)
	}

	// Move node_modules to cache dir (preserves native binaries),
	// then remove remaining work files.
	os.Rename(filepath.Join(workDir, "node_modules"), nodeModulesDir)
	os.RemoveAll(workDir)

	nmDir := ""
	if fi, err := os.Stat(nodeModulesDir); err == nil && fi.IsDir() {
		nmDir = nodeModulesDir
	}
	return bundle, nmDir, nil
}

// ClearCache removes all cached JS bundles created by Dependencies().
func ClearCache() error {
	return os.RemoveAll(jsCacheBaseDir())
}

// --- internal helpers ---

func jsCacheBaseDir() string {
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "ramune", "jsbundles")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "ramune", "jsbundles")
}

func jsCacheDir(hash string) string {
	return filepath.Join(jsCacheBaseDir(), hash)
}

func hashPkgs(pkgs []string, nodeCompat bool) string {
	sorted := slices.Clone(pkgs)
	slices.Sort(sorted)
	h := sha256.New()
	if nodeCompat {
		fmt.Fprintf(h, "nodecompat\n")
	}
	for _, p := range sorted {
		fmt.Fprintf(h, "%s\n", p)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// InstallNpmPackages downloads npm packages to destDir/node_modules/.
// Packages are specified as "name" or "name@version" (e.g., "preact", "lodash@4").
// Packages are fetched directly from the npm registry — no npm or bun required.
func InstallNpmPackages(specs []string, destDir string) error {
	return installPackages(destDir, specs)
}

// registerDependenciesLocked makes each package of a bundle, whose value
// the bundle put on globalThis (bundlePackages), a module require and
// import() load by its name, when NodeCompat is enabled.
func (r *Runtime) registerDependenciesLocked(pkgs []string) error {
	var js strings.Builder
	js.WriteString("(function(){var u=globalThis.__ramuneUtil;if(!u||typeof u.registerDependency!=='function')return;")
	for _, pkg := range pkgs {
		name, _ := registry.ParsePackageSpec(pkg)
		fmt.Fprintf(&js, "u.registerDependency(%q,globalThis[%q]);", name, sanitizeVarName(name))
	}
	js.WriteString("})();")
	return r.execLocked(js.String())
}

// sanitizeVarName converts a package name to a valid JS identifier for globalThis.
func sanitizeVarName(pkg string) string {
	name := strings.TrimPrefix(pkg, "@")
	name = strings.ReplaceAll(name, "/", "_")
	name = strings.ReplaceAll(name, "-", "_")
	return name
}

// stripSubpath returns the base package name without subpath segments.
// "@scope/pkg/sub" → "@scope/pkg", "pkg/sub" → "pkg", "pkg" → "pkg"
func stripSubpath(name string) string {
	if strings.HasPrefix(name, "@") {
		parts := strings.SplitN(name, "/", 3)
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
		return name
	}
	base, _, _ := strings.Cut(name, "/")
	return base
}

// installPackages resolves and downloads packages from the npm registry.
func installPackages(dir string, pkgs []string) error {
	nodeModulesDir := filepath.Join(dir, "node_modules")

	basePkgs := make([]string, 0, len(pkgs))
	seen := make(map[string]bool, len(pkgs))
	deps := make(map[string]string, len(pkgs))
	for _, pkg := range pkgs {
		fullName, version := registry.ParsePackageSpec(pkg)
		name := stripSubpath(fullName)
		if !seen[name] {
			seen[name] = true
			spec := name
			if version != "*" {
				spec = name + "@" + version
			}
			basePkgs = append(basePkgs, spec)
			deps[name] = version
		}
	}

	// Write package.json for esbuild compatibility.
	var buf strings.Builder
	buf.WriteString(`{"dependencies":{`)
	first := true
	keys := make([]string, 0, len(deps))
	for k := range deps {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !first {
			buf.WriteByte(',')
		}
		fmt.Fprintf(&buf, "%q:%q", k, deps[k])
		first = false
	}
	buf.WriteString("}}")

	pkgJSON := filepath.Join(dir, "package.json")
	if err := os.WriteFile(pkgJSON, []byte(buf.String()), 0o644); err != nil {
		return fmt.Errorf("ramune: failed to write package.json: %w", err)
	}

	// Resolve and download from npm registry (using base package names only).
	_, err := registry.ResolveAndInstall(basePkgs, nodeModulesDir)
	return err
}

// NodeBuiltins lists Node.js built-in modules that are provided by the
// NodeCompat polyfill layer and should be marked as external during bundling.
var NodeBuiltins = []string{
	"child_process", "fs", "path", "os", "net", "http", "https", "tls",
	"stream", "events", "util", "buffer", "crypto", "url", "querystring",
	"zlib", "string_decoder", "assert", "readline", "dns", "worker_threads",
	"dgram", "module", "process", "tty", "timers", "timers/promises",
	"perf_hooks", "node:*",
}

func bundlePackages(dir string, pkgs []string, nodeCompat bool) (string, error) {
	var entry strings.Builder
	for _, pkg := range pkgs {
		name, _ := registry.ParsePackageSpec(pkg)
		safeName := sanitizeVarName(name)
		nsName := "_ns_" + safeName
		fmt.Fprintf(&entry, "import * as %s from %q;\n", nsName, name)
		fmt.Fprintf(&entry, "globalThis.%s = %s.default ?? %s;\n", safeName, nsName, nsName)
	}

	entryPath := filepath.Join(dir, "_entry.js")
	if err := os.WriteFile(entryPath, []byte(entry.String()), 0o644); err != nil {
		return "", fmt.Errorf("ramune: failed to write entry point: %w", err)
	}

	platform := api.PlatformBrowser
	var external []string
	if nodeCompat {
		platform = api.PlatformNode
		external = append(append([]string{}, NodeBuiltins...), "ramune:sockets", "cloudflare:sockets")
	}

	result := api.Build(api.BuildOptions{
		EntryPoints: []string{entryPath},
		Bundle:      true,
		Format:      api.FormatIIFE,
		Platform:    platform,
		Write:       false,
		NodePaths:   []string{filepath.Join(dir, "node_modules")},
		LogLevel:    api.LogLevelSilent,
		External:    external,
	})

	if len(result.Errors) > 0 {
		return "", fmt.Errorf("ramune: esbuild: %s", result.Errors[0].Text)
	}
	if len(result.OutputFiles) == 0 {
		return "", fmt.Errorf("ramune: esbuild produced no output")
	}

	return string(result.OutputFiles[0].Contents), nil
}
