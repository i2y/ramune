package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The --allow-* flags are exceptions to --sandbox, or to the permissions of
// ramune.toml. Without either they would restrict nothing, and a script of
// package.json runs in a shell that no sandbox covers: both stop with an
// error before anything runs.
func TestSandboxFlagsThatWouldNotHold(t *testing.T) {
	if args := os.Getenv("RAMUNE_TEST_CLI_ARGS"); args != "" {
		cmd, rest, _ := strings.Cut(args, " ")
		map[string]func([]string){"run": runCmd, "serve": serveCmd}[cmd](strings.Fields(rest))
		return
	}
	dir := t.TempDir()
	for name, data := range map[string]string{
		"app.js":       `console.log("app ran")`,
		"package.json": `{"scripts": {"dev": "echo script ran"}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ args, want, wantErr string }{
		{"run app.js", "app ran", ""},
		{"run --sandbox --allow-read=. app.js", "app ran", ""},
		{"run --allow-read=. app.js", "", "--allow-read without --sandbox"},
		{"run --allow-net=example.com --allow-env=HOME app.js", "", "--allow-env, --allow-net without --sandbox"},
		{"run --watch --allow-read=. app.js", "", "--allow-read without --sandbox"},
		{"run dev", "script ran", ""},
		{"run --sandbox dev", "", "outside the sandbox"},
		{"run --docker dev", "", "outside the sandbox"},
		{"serve --allow-read=. app.js", "", "--allow-read without --sandbox"},
	} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSandboxFlagsThatWouldNotHold$")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "RAMUNE_TEST_CLI_ARGS="+c.args)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if (err != nil) != (c.wantErr != "") || !strings.Contains(stderr.String(), c.wantErr) {
			t.Errorf("%s: %v, stderr %q, want %q", c.args, err, stderr.String(), c.wantErr)
		}
		if c.want != "" && !strings.Contains(stdout.String(), c.want) || c.want == "" && strings.Contains(stdout.String(), " ran") {
			t.Errorf("%s: stdout %q, want %q", c.args, stdout.String(), c.want)
		}
	}
}
