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

// restrictsRead reports whether there is a path that scripts may not read.
func (p *Permissions) restrictsRead() bool {
	return p != nil && !(p.Read == PermGranted && len(p.ReadPaths) == 0)
}

// restrictsWrite reports whether there is a path that scripts may not write.
func (p *Permissions) restrictsWrite() bool {
	return p != nil && !(p.Write == PermGranted && len(p.WritePaths) == 0)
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
// directory is the same under every name it has. A path whose links do not
// resolve (a loop, a link that cannot be read) is not allowed.
func pathAllowed(path string, allowed []string) bool {
	resolved, ok := resolvePath(path)
	if !ok {
		return false
	}
	for _, a := range allowed {
		dir, ok := resolvePath(a)
		if !ok {
			continue
		}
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
// system takes it, after the links before it. A link that points at a file
// that does not exist yet is followed too, as the file system follows it to
// create the file. ok is false when the links do not resolve: a loop, more
// links than the file system follows, or a link that cannot be read.
func resolvePath(path string) (resolved string, ok bool) {
	return resolvePathFollowing(path, 0)
}

// maxSymlinkHops is how many links resolvePath follows past the existing
// part of a path, as many as Linux's MAXSYMLINKS (macOS follows 32): a
// chain the file system would follow is followed to its end.
const maxSymlinkHops = 40

func resolvePathFollowing(path string, hops int) (string, bool) {
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return filepath.Clean(path), true
		}
		path = wd + string(filepath.Separator) + path
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, true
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
		return filepath.Clean(path), true
	}
	dir, ok := resolvePathFollowing(path[:i], hops)
	if !ok {
		return "", false
	}
	name := filepath.Join(dir, base)
	info, err := os.Lstat(name)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		// The last element does not exist yet, or it is a file whose
		// path the file system would not resolve for another reason
		// (EvalSymlinks failed on it): the path is what it reads.
		return name, true
	}
	// The last element is a link whose target does not resolve: writing
	// through it creates the target, so the target is what the path
	// reaches. A relative target is relative to the link's directory.
	if hops >= maxSymlinkHops {
		return "", false
	}
	target, err := os.Readlink(name)
	if err != nil {
		return "", false
	}
	return resolvePathFollowing(symlinkTargetPath(target, dir+string(filepath.Separator)+base), hops+1)
}

// symlinkTargetPath is the path the file system resolves for target, the
// target of a symbolic link at link: target itself when it is absolute, else
// target below the directory of link. The two are joined as they are, so
// that each ".." is taken as the file system takes it, after the links
// before it (filepath.Join would drop it with the element before it).
func symlinkTargetPath(target, link string) string {
	if filepath.IsAbs(target) {
		return target
	}
	i := len(link) - 1
	for i >= 0 && !os.IsPathSeparator(link[i]) {
		i--
	}
	if i < 0 {
		return target
	}
	return link[:i+1] + target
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

// nodeFSDeniedMarker starts the array a legacy fs native returns when the
// permission policy refuses an operation. The JavaScript polyfill turns the
// record into Node's ERR_ACCESS_DENIED.
const nodeFSDeniedMarker = "\x00ramune-fs-denied"

// nodeFSDenied is the legacy fs natives' permission failure record: the
// marker, the refusal's message, Node's permission name (FileSystemRead or
// FileSystemWrite) and the resource.
func nodeFSDenied(err error, permission, resource string) []any {
	return []any{nodeFSDeniedMarker, err.Error(), permission, resource}
}

// withNodeFSPathChecks is withPathChecks for the legacy Node fs natives: a
// refusal crosses as a record the polyfill can shape, rather than as a plain
// Go error.
func (r *Runtime) withNodeFSPathChecks(fn GoFunc, accesses ...pathAccess) GoFunc {
	return func(args []any) (any, error) {
		for _, a := range accesses {
			if failure := r.checkNodeFSPathArg(args, a); failure != nil {
				return failure, nil
			}
		}
		return fn(args)
	}
}

// checkNodeFSPathArg is checkPathArg with its failure as a record, which
// names the permission that was refused.
func (r *Runtime) checkNodeFSPathArg(args []any, a pathAccess) []any {
	if a.arg >= len(args) {
		return nil
	}
	path, ok := args[a.arg].(string)
	if !ok {
		return nil
	}
	if a.read {
		if err := r.perms.CheckRead(path); err != nil {
			return nodeFSDenied(err, "FileSystemRead", path)
		}
	}
	if a.write {
		if err := r.perms.CheckWrite(path); err != nil {
			return nodeFSDenied(err, "FileSystemWrite", path)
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
