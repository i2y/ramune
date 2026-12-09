package ramune

import (
	"os/exec"
	"syscall"
)

// setChildCommandLine gives cmd the command line libuv makes for its
// arguments (windowsCommandLine) in place of the one os/exec would make
// with syscall.EscapeArg, which quotes differently and cannot leave a shell
// command as cmd.exe must read it.
func setChildCommandLine(cmd *exec.Cmd, verbatim bool) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = windowsCommandLine(cmd.Args, verbatim)
}
