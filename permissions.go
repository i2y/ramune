package ramune

import (
	"fmt"
	"net"
	"path/filepath"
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
	EnvVars    []string // allowed env var names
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

// CheckRead checks if reading the given path is allowed.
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
	abs, _ := filepath.Abs(path)
	for _, allowed := range p.ReadPaths {
		allowedAbs, _ := filepath.Abs(allowed)
		if abs == allowedAbs || strings.HasPrefix(abs, allowedAbs+"/") {
			return nil
		}
	}
	return fmt.Errorf("PermissionDenied: read access to '%s'", path)
}

// CheckWrite checks if writing to the given path is allowed.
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
	abs, _ := filepath.Abs(path)
	for _, allowed := range p.WritePaths {
		allowedAbs, _ := filepath.Abs(allowed)
		if abs == allowedAbs || strings.HasPrefix(abs, allowedAbs+"/") {
			return nil
		}
	}
	return fmt.Errorf("PermissionDenied: write access to '%s'", path)
}

// CheckNet checks if network access to address, a host or a host and port,
// is allowed. When NetHosts lists hosts, only they are: each with its
// subdomains, on the port it names or, when it names none, on every port.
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
		if allowedPort != "" && allowedPort != port {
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

// CheckEnv checks if accessing the given env var is allowed.
func (p *Permissions) CheckEnv(name string) error {
	if p == nil || p.Env == PermGranted {
		return nil
	}
	if len(p.EnvVars) == 0 {
		return fmt.Errorf("PermissionDenied: env access to '%s'. Use --allow-env to grant", name)
	}
	for _, allowed := range p.EnvVars {
		if name == allowed {
			return nil
		}
	}
	return fmt.Errorf("PermissionDenied: env access to '%s'", name)
}

// CheckRun checks if running the given command is allowed.
func (p *Permissions) CheckRun(cmd string) error {
	if p == nil || p.Run == PermGranted {
		return nil
	}
	if len(p.RunCmds) == 0 {
		return fmt.Errorf("PermissionDenied: run '%s'. Use --allow-run to grant", cmd)
	}
	for _, allowed := range p.RunCmds {
		if cmd == allowed {
			return nil
		}
	}
	return fmt.Errorf("PermissionDenied: run '%s'", cmd)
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
