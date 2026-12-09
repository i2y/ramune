//go:build !windows

package main

import "os/exec"

// tieChildToWatcher does nothing outside Windows: the watcher forwards
// SIGINT and SIGTERM to its child (watch.go), as Node's watch mode does.
func tieChildToWatcher(cmd *exec.Cmd) {}
