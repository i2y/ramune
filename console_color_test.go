//go:build darwin || linux

package ramune

import (
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

var consoleColorEnvNames = []string{
	"FORCE_COLOR", "NO_COLOR", "NODE_DISABLE_COLORS", "TERM", "COLORTERM", "TMUX",
	"TF_BUILD", "AGENT_NAME", "CI", "CI_NAME", "APPVEYOR", "BUILDKITE", "CIRCLECI",
	"DRONE", "GITEA_ACTIONS", "GITHUB_ACTIONS", "GITLAB_CI", "TRAVIS",
	"TEAMCITY_VERSION", "TERM_PROGRAM", "TERM_PROGRAM_VERSION",
}

// The global console on a terminal follows the terminal color environment:
// TERM unset or dumb means no colors, and FORCE_COLOR accepts only Node's
// values. The runtime's standard output is the pseudoterminal.
func TestConsoleColorsNodeEnvOnTTY(t *testing.T) {
	master, slave, _ := openConsolePTY(t)
	defer master.Close()
	defer slave.Close()
	output := readConsolePTY(master)
	r, err := New(NodeCompat(), WithStdout(slave), WithStderr(io.Discard))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer r.Close()
	if err := r.Exec(`
		(function() {
			var names = ` + strconvJSON(consoleColorEnvNames) + `;
			for (var i = 0; i < names.length; i++) delete process.env[names[i]];
			process.env.TERM = 'xterm';
			console.log({ a: 1 });
			process.env.TERM = 'dumb';
			console.log({ a: 2 });
			delete process.env.TERM;
			console.log({ a: 3 });
			process.env.FORCE_COLOR = '1';
			console.log({ a: 4 });
			process.env.FORCE_COLOR = 'yes';
			console.log({ a: 5 });
			process.env.FORCE_COLOR = '2';
			console.log({ a: 6 });
			delete process.env.FORCE_COLOR;
			process.env.TERM = 'xterm';
			process.env.NO_COLOR = '1';
			console.log({ a: 7 });
			process.env.NO_COLOR = '';
			console.log({ a: 8 });
			console.log(String(process.stdout.isTTY));
		})()`); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	want := "{ a: \x1b[33m1\x1b[39m }\n" +
		"{ a: 2 }\n" +
		"{ a: 3 }\n" +
		"{ a: \x1b[33m4\x1b[39m }\n" +
		"{ a: 5 }\n" +
		"{ a: \x1b[33m6\x1b[39m }\n" +
		"{ a: 7 }\n" +
		"{ a: \x1b[33m8\x1b[39m }\n" +
		"true\n"
	if got := output.wait(t, len(want)); got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

// Output that WithStdout captures is not a terminal, whatever the process's
// own descriptor 1 is: the console does not color it or clear it, and
// process.stdout is not a TTY.
func TestConsoleCapturedOutputIsNotATerminal(t *testing.T) {
	master, slave, _ := openConsolePTY(t)
	defer master.Close()
	defer slave.Close()
	go io.Copy(io.Discard, master)
	for _, name := range consoleColorEnvNames {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv("TERM", "xterm")
	withConsoleStdout(t, slave, func() {
		for _, nodeCompat := range []bool{false, true} {
			r, stdout, _ := consoleCaptureRuntime(t, nodeCompat)
			script := "console.log({ a: 1 }); console.clear();"
			want := "{ a: 1 }\n"
			if nodeCompat {
				script += " console.log(String(process.stdout.isTTY));"
				want += "undefined\n"
			}
			if err := r.Exec(script); err != nil {
				t.Fatalf("Exec: %v", err)
			}
			if stdout.String() != want {
				t.Errorf("NodeCompat %v: stdout = %q, want %q", nodeCompat, stdout.String(), want)
			}
		}
	})
}

// ptyOutput is what a pseudoterminal's master reads, without the carriage
// returns that the terminal's output processing puts before newlines.
type ptyOutput struct {
	mu   sync.Mutex
	buf  []byte
	more chan struct{}
}

// readConsolePTY reads master until the terminal hangs up.
func readConsolePTY(master *os.File) *ptyOutput {
	o := &ptyOutput{more: make(chan struct{}, 1)}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := master.Read(b)
			o.mu.Lock()
			o.buf = append(o.buf, b[:n]...)
			o.mu.Unlock()
			select {
			case o.more <- struct{}{}:
			default:
			}
			if err != nil {
				return
			}
		}
	}()
	return o
}

// wait returns the output once it has n bytes, and fails after five seconds.
func (o *ptyOutput) wait(t *testing.T, n int) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		o.mu.Lock()
		s := strings.ReplaceAll(string(o.buf), "\r\n", "\n")
		o.mu.Unlock()
		if len(s) >= n {
			return s
		}
		select {
		case <-o.more:
		case <-deadline:
			t.Fatalf("terminal output %q after five seconds, want %d bytes", s, n)
		}
	}
}

// A single string is Node's fast path. The first console call that formats
// with options emits FORCE_COLOR's deactivated-colors warning even when the
// arguments are all strings, and later calls do not warn again.
func TestConsoleColorsForceWarningTiming(t *testing.T) {
	r, stdout, _ := consoleCaptureRuntime(t, true)
	v, err := r.EvalAsync(`(async function() {
		var names = ` + strconvJSON(consoleColorEnvNames) + `;
		for (var i = 0; i < names.length; i++) delete process.env[names[i]];
		process.env.FORCE_COLOR = '1';
		process.env.NO_COLOR = '1';
		process.env.NODE_DISABLE_COLORS = '1';
		var warnings = [];
		var record = function(warning) { warnings.push([warning.name, warning.message]); };
		process.on('warning', record);
		console.log('single');
		console.count('unformatted');
		console.log('two', 'strings');
		await new Promise(function(resolve) { setImmediate(resolve); });
		var afterStrings = warnings.length;
		console.log(1);
		await new Promise(function(resolve) { setImmediate(resolve); });
		process.removeListener('warning', record);
		return JSON.stringify({ afterStrings: afterStrings, warnings: warnings });
	})()`)
	if err != nil {
		t.Fatalf("EvalAsync: %v", err)
	}
	defer v.Close()
	wantJSON := `{"afterStrings":1,"warnings":[["Warning","The 'NODE_DISABLE_COLORS' and 'NO_COLOR' env is ignored due to the 'FORCE_COLOR' env being set."]]}`
	if v.String() != wantJSON {
		t.Fatalf("warnings = %s, want %s", v.String(), wantJSON)
	}
	wantStdout := "single\nunformatted: 1\ntwo strings\n\x1b[33m1\x1b[39m\n"
	if stdout.String() != wantStdout {
		t.Fatalf("stdout = %q, want %q", stdout.String(), wantStdout)
	}
}

// FORCE_COLOR's values matter in a bare runtime too: unlike the old rule,
// every unrecognized value disables colors.
func TestConsoleColorsBareRuntimeForceValues(t *testing.T) {
	old, had := os.LookupEnv("FORCE_COLOR")
	t.Cleanup(func() {
		if had {
			os.Setenv("FORCE_COLOR", old)
		} else {
			os.Unsetenv("FORCE_COLOR")
		}
	})
	r, stdout, _ := consoleCaptureRuntime(t, false)
	for _, step := range []struct {
		force, source string
	}{
		{"yes", "console.log(1)"},
		{"2", "console.log(2)"},
		{"0", "console.log(3)"},
		{"", "console.log(4)"},
	} {
		os.Setenv("FORCE_COLOR", step.force)
		if err := r.Exec(step.source); err != nil {
			t.Fatalf("Exec %q: %v", step.source, err)
		}
	}
	want := "1\n\x1b[33m2\x1b[39m\n3\n\x1b[33m4\x1b[39m\n"
	if stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}
}

// The color modules are not part of startup or of output that cannot use
// colors. A primitive that inspect can color asks for the decision; on a
// pipe without FORCE_COLOR that does not need internal/tty or inspect.
func TestConsoleColorsModulesLoadLazily(t *testing.T) {
	r, _, _ := consoleCaptureRuntime(t, true)
	v, err := r.Eval(`(function() {
		var util = globalThis.__ramuneUtil;
		function state() {
			return [util.isNodeLoaded('internal/util/colors'), util.isNodeLoaded('internal/tty'), util.isLoaded()];
		}
		var before = state();
		console.log('plain', 'strings');
		var strings = state();
		console.log(1);
		var number = state();
		return JSON.stringify({ before: before, strings: strings, number: number });
	})()`)
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	defer v.Close()
	want := `{"before":[false,false,false],"strings":[false,false,false],"number":[true,false,false]}`
	if v.String() != want {
		t.Fatalf("module loading = %s, want %s", v.String(), want)
	}
}

func strconvJSON(values []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, value := range values {
		if i != 0 {
			b.WriteByte(',')
		}
		b.WriteByte('\'')
		b.WriteString(value)
		b.WriteByte('\'')
	}
	b.WriteByte(']')
	return b.String()
}
