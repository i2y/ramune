package ramune

import (
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

// Each argument quoteCmdArg quotes comes back whole from the parser of the
// child's C runtime (CommandLineToArgvW), as libuv's argument_escaping test
// checks.
func TestWindowsCommandLineRoundTrip(t *testing.T) {
	args := []string{
		`C:\path\to\node.exe`,
		``,
		`HelloWorld`,
		`Hello World`,
		`Hello"World`,
		`Hello World\`,
		`Hello\"World`,
		`Hello\World`,
		`Hello\\World`,
		`Hello\\"World`,
		`c:\path\to\node.exe --eval "require('c:\\path\\to\\test.js')"`,
		"tab\tand \"quotes\" \\\\",
		`日本 語\"`,
	}
	got, err := windows.DecomposeCommandLine(windowsCommandLine(args, false))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, args) {
		t.Fatalf("parsed back as %q, want %q", got, args)
	}
}
