package ramune

import "strings"

// windowsCommandLine is libuv's make_program_args (src/win/process.c): the
// command line CreateProcessW gets for a child on Windows, the arguments
// (argv[0] first) joined by single spaces, each as it is when verbatim
// (Node's windowsVerbatimArguments, which a shell command through cmd.exe
// sets) or else quoted by quoteCmdArg.
func windowsCommandLine(args []string, verbatim bool) string {
	var b []byte
	for i, arg := range args {
		if i > 0 {
			b = append(b, ' ')
		}
		if verbatim {
			b = append(b, arg...)
		} else {
			b = quoteCmdArg(b, arg)
		}
	}
	return string(b)
}

// quoteCmdArg appends libuv's quote_cmd_arg of s to b: "" for an empty
// argument; s itself when it has no space, tab or double quote; s in
// double quotes when it has a space or tab and no double quote or
// backslash; otherwise s in double quotes with each double quote escaped
// and the backslashes before a double quote or the closing one doubled, so
// that the C runtime's parser gives s back. libuv walks s backwards over
// UTF-16; the characters it looks at are ASCII, so walking the UTF-8 bytes
// forwards gives the same text.
func quoteCmdArg(b []byte, s string) []byte {
	if s == "" {
		return append(b, `""`...)
	}
	if !strings.ContainsAny(s, " \t\"") {
		return append(b, s...)
	}
	if !strings.ContainsAny(s, "\"\\") {
		b = append(b, '"')
		b = append(b, s...)
		return append(b, '"')
	}
	b = append(b, '"')
	backslashes := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			backslashes++
		case '"':
			b = appendBackslashes(b, 2*backslashes+1)
			backslashes = 0
			b = append(b, '"')
		default:
			b = appendBackslashes(b, backslashes)
			backslashes = 0
			b = append(b, c)
		}
	}
	b = appendBackslashes(b, 2*backslashes)
	return append(b, '"')
}

func appendBackslashes(b []byte, n int) []byte {
	for ; n > 0; n-- {
		b = append(b, '\\')
	}
	return b
}
