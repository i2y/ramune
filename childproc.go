package ramune

import "os/exec"

// childOptions are the options of a child process that Node's
// normalizeSpawnArguments hands the process binding (lib/child_process.js):
// the working directory and the environment, as "name=value" strings.
type childOptions struct {
	Cwd      string   `json:"cwd"`
	EnvPairs []string `json:"envPairs"`
}

// childCommand makes the command that runs file with args as uv_spawn
// starts it: in the working directory of opts, with exactly the variables
// of opts.EnvPairs, each up to a NUL as a C string carries it, and file
// looked up in that environment's PATH (lookCommand).
func childCommand(file string, args []string, opts childOptions) *exec.Cmd {
	cmd := lookCommand(file, args, opts.Cwd, opts.EnvPairs)
	cmd.Dir = opts.Cwd
	if opts.EnvPairs != nil {
		env := make([]string, len(opts.EnvPairs))
		for i, pair := range opts.EnvPairs {
			env[i] = cString(pair)
		}
		cmd.Env = env
	}
	return cmd
}
