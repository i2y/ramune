//go:build !windows

package ramune

import "os/exec"

// chromeProcessStarted is a no-op on Unix: the CDP pipe already ties
// Chrome's lifetime to this process's file descriptors.
func chromeProcessStarted(cmd *exec.Cmd) {}
