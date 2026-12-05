package ramune

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// PermissionState represents the state of a permission.
type PermissionState int

const (
	PermGranted PermissionState = iota
	PermDenied
)

// Permissions controls access to system resources.
// Default is all granted (Bun-compatible). Use WithSandbox() to deny by default.
type Permissions struct {
	Read  PermissionState
	Write PermissionState
	Net   PermissionState
	Env   PermissionState
	Run   PermissionState

	ReadPaths  []string // allowed read paths (empty = all if granted)
	WritePaths []string // allowed write paths
	NetHosts   []string // allowed network hosts, each with a port or not (empty = all if granted)
	EnvVars    []string // allowed env var names (empty = all if granted)
	RunCmds    []string // allowed commands
}

// AllPermissions returns permissions with everything granted.
func AllPermissions() *Permissions {
	return &Permissions{
		Read: PermGranted, Write: PermGranted,
		Net: PermGranted, Env: PermGranted, Run: PermGranted,
	}
}

// SandboxPermissions returns permissions with everything denied.
func SandboxPermissions() *Permissions {
	return &Permissions{
		Read: PermDenied, Write: PermDenied,
		Net: PermDenied, Env: PermDenied, Run: PermDenied,
	}
}

// CheckRead checks if reading the given path is allowed. When ReadPaths
// lists paths, only they and what is inside them are, compared as the file
// system resolves them: see pathAllowed.
func (p *Permissions) CheckRead(path string) error {
	if p == nil {
		return nil
	}
	if p.Read == PermGranted && len(p.ReadPaths) == 0 {
		return nil
	}
	if p.Read == PermDenied && len(p.ReadPaths) == 0 {
		return fmt.Errorf("PermissionDenied: read access to '%s'. Use --allow-read to grant", path)
	}
	if pathAllowed(path, p.ReadPaths) {
		return nil
	}
	return fmt.Errorf("PermissionDenied: read access to '%s'", path)
}

// CheckWrite checks if writing to the given path is allowed. When
// WritePaths lists paths, only they and what is inside them are, compared as
// the file system resolves them: see pathAllowed.
func (p *Permissions) CheckWrite(path string) error {
	if p == nil {
		return nil
	}
	if p.Write == PermGranted && len(p.WritePaths) == 0 {
		return nil
	}
	if p.Write == PermDenied && len(p.WritePaths) == 0 {
		return fmt.Errorf("PermissionDenied: write access to '%s'. Use --allow-write to grant", path)
	}
	if pathAllowed(path, p.WritePaths) {
		return nil
	}
	return fmt.Errorf("PermissionDenied: write access to '%s'", path)
}

// pathAllowed reports whether path is one of allowed or inside one of them,
// with the symbolic links of both resolved: a link inside an allowed
// directory does not open what it points to elsewhere, and an allowed
// directory is the same under every name it has.
func pathAllowed(path string, allowed []string) bool {
	resolved := resolvePath(path)
	for _, a := range allowed {
		dir := resolvePath(a)
		prefix := dir
		if !strings.HasSuffix(prefix, string(filepath.Separator)) {
			prefix += string(filepath.Separator)
		}
		if resolved == dir || strings.HasPrefix(resolved, prefix) {
			return true
		}
	}
	return false
}

// resolvePath is the absolute path of the file the file system reaches for
// path: the symbolic links of its longest existing part resolved, with the
// rest, which does not exist yet, appended. Each ".." is taken as the file
// system takes it, after the links before it.
func resolvePath(path string) string {
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return filepath.Clean(path)
		}
		path = wd + string(filepath.Separator) + path
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	i := len(path) - 1
	for i >= 0 && !os.IsPathSeparator(path[i]) {
		i--
	}
	base := path[i+1:]
	// A path whose last element is "." or "..", or that ends in a
	// separator, names no new file: below a directory that does not exist,
	// it is what it reads.
	if i <= 0 || base == "" || base == "." || base == ".." {
		return filepath.Clean(path)
	}
	return filepath.Join(resolvePath(path[:i]), base)
}

// CheckNet checks if network access to address, a host or a host and port,
// is allowed. When NetHosts lists hosts, only they are: each with its
// subdomains, on the port it names or, when it names none, on every port.
// An address without a port, the name of a DNS lookup, is allowed when its
// host is.
func (p *Permissions) CheckNet(address string) error {
	if p == nil {
		return nil
	}
	if len(p.NetHosts) == 0 {
		if p.Net == PermGranted {
			return nil
		}
		return fmt.Errorf("PermissionDenied: network access to '%s'. Use --allow-net to grant", address)
	}
	host, port := splitNetAddress(address)
	for _, allowed := range p.NetHosts {
		allowedHost, allowedPort := splitNetAddress(strings.TrimSpace(allowed))
		if allowedPort != "" && port != "" && allowedPort != port {
			continue
		}
		if host == allowedHost || strings.HasSuffix(host, "."+allowedHost) {
			return nil
		}
	}
	return fmt.Errorf("PermissionDenied: network access to '%s'", address)
}

// splitNetAddress splits a host, "host:port", "[ipv6]" or "[ipv6]:port" into
// a lower-case host and a port, which is empty when there is none.
func splitNetAddress(address string) (host, port string) {
	if h, p, err := net.SplitHostPort(address); err == nil {
		return strings.ToLower(h), p
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")), ""
}

// CheckEnv checks if reading the environment variable name is allowed.
// When EnvVars lists names, only they are, compared without case on Windows,
// whose variable names have none.
func (p *Permissions) CheckEnv(name string) error {
	if p == nil {
		return nil
	}
	if len(p.EnvVars) == 0 {
		if p.Env == PermGranted {
			return nil
		}
		return fmt.Errorf("PermissionDenied: env access to '%s'. Use --allow-env to grant", name)
	}
	for _, allowed := range p.EnvVars {
		if name == allowed || runtime.GOOS == "windows" && strings.EqualFold(name, allowed) {
			return nil
		}
	}
	return fmt.Errorf("PermissionDenied: env access to '%s'", name)
}

// CheckRun checks if running the given command is allowed. When RunCmds
// lists commands, only they are: a program as it is named, or a whole shell
// command line.
func (p *Permissions) CheckRun(cmd string) error {
	if p == nil {
		return nil
	}
	if len(p.RunCmds) == 0 {
		if p.Run == PermGranted {
			return nil
		}
		return fmt.Errorf("PermissionDenied: run '%s'. Use --allow-run to grant", cmd)
	}
	for _, allowed := range p.RunCmds {
		if cmd == allowed {
			return nil
		}
	}
	return fmt.Errorf("PermissionDenied: run '%s'", cmd)
}

// allowsAllFiles reports whether the policy lets scripts read and write
// every file.
func (p *Permissions) allowsAllFiles() bool {
	return p == nil || p.Read == PermGranted && len(p.ReadPaths) == 0 && p.Write == PermGranted && len(p.WritePaths) == 0
}

// allowsAllReadsAndNet reports whether the policy lets scripts read every
// file and reach every host, as a browser engine they drive can.
func (p *Permissions) allowsAllReadsAndNet() bool {
	return p == nil || p.Read == PermGranted && len(p.ReadPaths) == 0 && p.Net == PermGranted && len(p.NetHosts) == 0
}

// netAddress is the address a socket on host and port uses.
func netAddress(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// withHostCheck wraps fn, whose first argument is a host name or address,
// so that it runs only for hosts the Runtime's policy lets scripts reach.
func (r *Runtime) withHostCheck(fn GoFunc) GoFunc {
	return func(args []any) (any, error) {
		host := ""
		if len(args) > 0 {
			host, _ = args[0].(string)
		}
		if err := r.perms.CheckNet(host); err != nil {
			return nil, err
		}
		return fn(args)
	}
}

// pathAccess is the access a GoFunc needs to the path that is its argument
// at index arg.
type pathAccess struct {
	arg         int
	read, write bool
}

// withPathChecks wraps fn so that it runs only when the Runtime's policy
// allows each access fn needs to its path arguments.
func (r *Runtime) withPathChecks(fn GoFunc, accesses ...pathAccess) GoFunc {
	return func(args []any) (any, error) {
		for _, a := range accesses {
			if err := r.checkPathArg(args, a); err != nil {
				return nil, err
			}
		}
		return fn(args)
	}
}

// checkPathArg checks the access a to the path argument it names. An
// argument that is not a string names no file to check: the functions
// wrapped take only strings as paths.
func (r *Runtime) checkPathArg(args []any, a pathAccess) error {
	if a.arg >= len(args) {
		return nil
	}
	path, ok := args[a.arg].(string)
	if !ok {
		return nil
	}
	if a.read {
		if err := r.perms.CheckRead(path); err != nil {
			return err
		}
	}
	if a.write {
		if err := r.perms.CheckWrite(path); err != nil {
			return err
		}
	}
	return nil
}

// withRunCheck wraps fn, whose first argument is the command it runs, so
// that it runs only commands the Runtime's policy allows.
func (r *Runtime) withRunCheck(fn GoFunc) GoFunc {
	return func(args []any) (any, error) {
		if len(args) > 0 {
			if cmd, ok := args[0].(string); ok {
				if err := r.perms.CheckRun(cmd); err != nil {
					return nil, err
				}
			}
		}
		return fn(args)
	}
}

// DeniesFS reports whether the policy forbids filesystem access in either
// direction. Embedders use this to decide whether to close filesystem
// access of their own that bypasses CheckRead/CheckWrite.
func (p *Permissions) DeniesFS() bool {
	return p != nil && (p.Read == PermDenied || p.Write == PermDenied)
}

// WithPermissions sets the permission policy for the Runtime.
func WithPermissions(p *Permissions) Option {
	return func(c *config) { c.permissions = p }
}
