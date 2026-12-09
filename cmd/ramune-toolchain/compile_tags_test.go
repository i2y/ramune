package main

import (
	"reflect"
	"testing"
)

func TestCompileBuildTags(t *testing.T) {
	for _, tc := range []struct {
		tags, goos string
		want       []string
	}{
		// A Linux target is static by default.
		{"", "linux", []string{"netgo", "nowebview", "osusergo"}},
		// Other systems keep their resolver and user database.
		{"", "darwin", []string{"nowebview"}},
		{"", "windows", []string{"nowebview"}},
		// JavaScriptCore and the WebView link libc: nothing to gain.
		{"jsc", "linux", []string{"jsc", "nowebview"}},
		{"webview", "linux", []string{"webview"}},
		// The user's own tags stay.
		{"webview,netgo", "linux", []string{"netgo", "webview"}},
		{" osusergo ", "darwin", []string{"nowebview", "osusergo"}},
		{"nosqlite", "linux", []string{"netgo", "nosqlite", "nowebview", "osusergo"}},
	} {
		if got := compileBuildTags(tc.tags, tc.goos); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("compileBuildTags(%q, %q) = %v, want %v", tc.tags, tc.goos, got, tc.want)
		}
	}
}
