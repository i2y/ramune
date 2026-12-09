package ramune

import "testing"

// The examples of libuv's quote_cmd_arg (src/win/process.c), and the
// command lines of a program with arguments and of a shell command, which
// Node's normalizeSpawnArguments makes verbatim for cmd.exe.
func TestWindowsCommandLine(t *testing.T) {
	quoted := map[string]string{
		``:                       `""`,
		`HelloWorld`:             `HelloWorld`,
		`Hello World`:            `"Hello World"`,
		`hello"world`:            `"hello\"world"`,
		`hello""world`:           `"hello\"\"world"`,
		`hello\world`:            `hello\world`,
		`hello\\world`:           `hello\\world`,
		`hello\"world`:           `"hello\\\"world"`,
		`hello\\"world`:          `"hello\\\\\"world"`,
		`hello world\`:           `"hello world\\"`,
		`a\b c`:                  `"a\b c"`,
		"tab\there":              "\"tab\there\"",
		`C:\Program Files\x.exe`: `"C:\Program Files\x.exe"`,
		`日本 語"`:                  `"日本 語\""`,
	}
	for arg, want := range quoted {
		if got := string(quoteCmdArg(nil, arg)); got != want {
			t.Errorf("quoteCmdArg(%q) = %q, want %q", arg, got, want)
		}
	}

	args := []string{`C:\node.exe`, `--eval`, `require('c:\\path\\to\\test.js')`, ``, `a b`}
	if got, want := windowsCommandLine(args, false), `C:\node.exe --eval require('c:\\path\\to\\test.js') "" "a b"`; got != want {
		t.Errorf("windowsCommandLine = %q, want %q", got, want)
	}
	shell := []string{`C:\Windows\system32\cmd.exe`, `/d`, `/s`, `/c`, `"printf "a\377b""`}
	if got, want := windowsCommandLine(shell, true), `C:\Windows\system32\cmd.exe /d /s /c "printf "a\377b""`; got != want {
		t.Errorf("verbatim windowsCommandLine = %q, want %q", got, want)
	}
}
