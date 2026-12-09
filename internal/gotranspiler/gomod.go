package gotranspiler

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
)

// GoDirective is the `go` line written into generated go.mod files. It
// tracks the language version of the ramune module itself.
const GoDirective = "1.27.1"

// RamuneToolchainVersion resolves the running toolchain's version from
// the main module's build info, answering "dev" when the binary carries
// no module version. Callers that know their version another way (the
// CLI's ldflags value) should pass it to RamuneModuleFile instead
// of relying on this.
func RamuneToolchainVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// goModModulePath answers the module path declared by a go.mod's module
// line, or "" when the file declares none. The path must match exactly —
// a prefix scan would accept `module github.com/i2y/ramune-fork`.
func goModModulePath(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			// go.mod syntax permits a quoted module path.
			if p, err := strconv.Unquote(f[1]); err == nil {
				return p
			}
			return f[1]
		}
	}
	return ""
}

// findModuleUpward walks dir and its parents looking for a go.mod that
// declares wantModule. The loop terminates at the filesystem root on
// every platform: filepath.Dir is a fixed point there (on Windows the
// parent of `C:\` is `C:\`, which a comparison against "/" would never
// match).
func findModuleUpward(dir, wantModule string) string {
	for {
		modFile := filepath.Join(dir, "go.mod")
		if data, err := os.ReadFile(modFile); err == nil {
			if goModModulePath(data) == wantModule {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// FindRamuneModPath walks up from the executable and then the working
// directory looking for the ramune module checkout, so generated modules
// can replace the dependency with the toolchain's own source tree.
func FindRamuneModPath() string {
	if exe, err := os.Executable(); err == nil {
		if dir := findModuleUpward(filepath.Dir(exe), "github.com/i2y/ramune"); dir != "" {
			return dir
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return findModuleUpward(cwd, "github.com/i2y/ramune")
	}
	return ""
}

// RamuneModuleFile returns the start of a generated module's go.mod: its
// module line, its go line and its requirement of ramune. Inside a ramune
// checkout the requirement is replaced by that checkout, and the go line is
// the checkout's own, which may ask for a newer Go than the toolchain was
// built with (an older toolchain inside a newer checkout); building fails
// with "requires go >= ..." otherwise. Outside one it requires
// toolchainVer when that is a real version, else fallbackVer, under
// GoDirective.
func RamuneModuleFile(moduleName, fallbackVer, toolchainVer string) string {
	return ramuneModuleFile(FindRamuneModPath(), moduleName, fallbackVer, toolchainVer)
}

func ramuneModuleFile(local, moduleName, fallbackVer, toolchainVer string) string {
	if local != "" {
		goVersion := GoDirective
		if data, err := os.ReadFile(filepath.Join(local, "go.mod")); err == nil {
			if v := goModGoVersion(data); v != "" {
				goVersion = v
			}
		}
		return fmt.Sprintf("module %s\n\ngo %s\n\nrequire github.com/i2y/ramune v0.0.0\n\nreplace github.com/i2y/ramune => %s\n", moduleName, goVersion, local)
	}
	ver := toolchainVer
	if ver == "" {
		ver = RamuneToolchainVersion()
	}
	if ver == "" || ver == "dev" {
		ver = fallbackVer
	} else if !strings.HasPrefix(ver, "v") {
		ver = "v" + ver
	}
	return fmt.Sprintf("module %s\n\ngo %s\n\nrequire github.com/i2y/ramune %s\n", moduleName, GoDirective, ver)
}

// goModGoVersion answers the version of a go.mod's go directive, or "" when
// the file has none.
func goModGoVersion(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "go" {
			return f[1]
		}
	}
	return ""
}
