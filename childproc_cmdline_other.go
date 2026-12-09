//go:build !windows

package ramune

import "os/exec"

// setChildCommandLine: only Windows passes a child its arguments as one
// command line.
func setChildCommandLine(cmd *exec.Cmd, verbatim bool) {}
