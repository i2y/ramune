package ramune

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
)

// goExecPathFunc returns process.execPath: __go_exec_path() is the
// absolute path of the executable of the process, its symbolic links
// resolved, as Node's is, or "" if the system does not tell it.
func goExecPathFunc(args []any) (any, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// goOsHostname returns the system hostname.
func goOsHostname(args []any) (any, error) {
	h, err := os.Hostname()
	if err != nil {
		return "", err
	}
	return h, nil
}

// goOsUserInfo returns JSON with username, homedir, shell, uid, gid.
func goOsUserInfo(args []any) (any, error) {
	home, _ := os.UserHomeDir()
	username := os.Getenv("USER")
	if username == "" {
		username = os.Getenv("USERNAME")
	}
	shell := os.Getenv("SHELL")
	result := map[string]any{
		"username": username,
		"homedir":  home,
		"shell":    shell,
		"uid":      -1,
		"gid":      -1,
	}
	out, _ := json.Marshal(result)
	return string(out), nil
}

// guessPlatform returns the current OS name (matching Node.js process.platform).
func guessPlatform() string {
	return goruntime.GOOS
}

// guessArch returns the current architecture name (matching Node.js process.arch).
func guessArch() string {
	// Map Go arch names to Node.js arch names.
	switch goruntime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	default:
		return goruntime.GOARCH // arm64, arm, etc. match Node.js
	}
}
