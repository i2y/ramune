package cliflag

import (
	"flag"
	"io"
	"reflect"
	"testing"
)

func TestParseTakesFlagsAnywhere(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		out        string
		minify     bool
		positional []string
	}{
		{[]string{"-o", "app", "app.ts"}, "app", false, []string{"app.ts"}},
		{[]string{"app.ts", "-o", "app"}, "app", false, []string{"app.ts"}},
		{[]string{"app.ts", "--minify", "-o=app", "lib.ts"}, "app", true, []string{"app.ts", "lib.ts"}},
		{[]string{"a.ts", "--out", "x", "b.ts", "--minify=true"}, "x", true, []string{"a.ts", "b.ts"}},
		{[]string{"-", "-o", "out"}, "out", false, []string{"-"}},
		{[]string{"a.ts", "--", "-o", "b.ts"}, "", false, []string{"a.ts", "-o", "b.ts"}},
		{[]string{"--minify", "--", "--minify"}, "", true, []string{"--minify"}},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		out := fs.String("o", "", "")
		fs.StringVar(out, "out", "", "")
		minify := fs.Bool("minify", false, "")
		if err := Parse(fs, tc.args); err != nil {
			t.Fatalf("%q: %v", tc.args, err)
		}
		if *out != tc.out || *minify != tc.minify || !reflect.DeepEqual(append([]string{}, fs.Args()...), tc.positional) {
			t.Errorf("%q: o=%q minify=%v args=%q, want o=%q minify=%v args=%q", tc.args, *out, *minify, fs.Args(), tc.out, tc.minify, tc.positional)
		}
	}
}

func TestParseReportsUnknownFlags(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := Parse(fs, []string{"app.ts", "--nope"}); err == nil {
		t.Fatal("an unknown flag after the file was accepted")
	}
}
