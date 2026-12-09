package nodeos

import (
	"reflect"
	"testing"
)

func TestLookupPasswdEntries(t *testing.T) {
	contents := `
# a comment is not an entry
root:x:0:0:root:/root:/bin/sh
daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin
baduid:x:not-a-number:2:bad:/bad:/bin/sh
badgid:x:2:not-a-number:bad:/bad:/bin/sh
-minus:x:3:3:bad:/bad:/bin/sh
+plus:x:4:4:bad:/bad:/bin/sh
   indented:x:5:5:indented:/opt/indented:/bin/bash
empty-shell:x:6:6:empty:/empty:
malformed:x:7:7:missing-fields
first:x:8:8:first:/first:/bin/sh
second:x:8:8:second:/second:/bin/sh
`
	entry, ok := lookupPasswdUID(contents, 1)
	if !ok {
		t.Fatal("uid 1 not found")
	}
	want := Passwd{UID: 1, GID: 1, Username: "daemon", HomeDir: "/usr/sbin", Shell: "/usr/sbin/nologin", ShellValid: true}
	if entry != want {
		t.Fatalf("uid 1 entry = %#v, want %#v", entry, want)
	}
	entry, ok = lookupPasswdName(contents, "indented")
	if !ok || entry.UID != 5 || entry.HomeDir != "/opt/indented" {
		t.Fatalf("indented entry = %#v %v", entry, ok)
	}
	entry, ok = lookupPasswdName(contents, "empty-shell")
	if !ok || entry.Shell != "" || !entry.ShellValid {
		t.Fatalf("empty shell entry = %#v %v", entry, ok)
	}
	entry, ok = lookupPasswdUID(contents, 8)
	if !ok || entry.Username != "first" {
		t.Fatalf("duplicate uid entry = %#v %v, want the first line", entry, ok)
	}
	for _, tc := range []struct {
		name string
		uid  uint32
		user string
	}{
		{"missing uid", 99, ""},
		{"bad uid", 3, ""},
		{"missing name", 0, "nobody-here"},
		{"minus name", 0, "-minus"},
		{"plus name", 0, "+plus"},
	} {
		if tc.user == "" {
			if entry, ok = lookupPasswdUID(contents, tc.uid); ok {
				t.Errorf("%s found %#v", tc.name, entry)
			}
		} else if entry, ok = lookupPasswdName(contents, tc.user); ok {
			t.Errorf("%s found %#v", tc.name, entry)
		}
	}
}

func TestLookupGroupAndInitGroupIDs(t *testing.T) {
	contents := `
# a comment is not an entry
root:x:0:
wheel:x:10:root,alice
sudo:x:27:alice,bob
alice:x:100:alice
repeated:x:10:alice
empty:x:101:
badgid:x:not-a-number:alice
-minus:x:102:alice
+plus:x:103:alice
malformed:x:104
   indented:x:105:alice
`
	if gid, ok := lookupGroupGID(contents, "wheel"); !ok || gid != 10 {
		t.Fatalf("wheel gid = %d %v", gid, ok)
	}
	if gid, ok := lookupGroupGID(contents, "indented"); !ok || gid != 105 {
		t.Fatalf("indented gid = %d %v", gid, ok)
	}
	for _, name := range []string{"missing", "badgid", "-minus", "+plus", "malformed"} {
		if gid, ok := lookupGroupGID(contents, name); ok {
			t.Errorf("%s gid = %d", name, gid)
		}
	}
	got := initGroupIDs(contents, "alice", 100)
	want := []uint32{100, 10, 27, 10, 105}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("alice groups = %v, want %v", got, want)
	}
	got = initGroupIDs(contents, "bob", 200)
	want = []uint32{200, 27}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bob groups = %v, want %v", got, want)
	}
	got = initGroupIDs(contents, "carol", 300)
	want = []uint32{300}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("carol groups = %v, want %v", got, want)
	}
	got = initGroupIDs(contents, "alice2", 300)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("alice2 groups = %v, want %v", got, want)
	}
}

func TestParseCPUOnline(t *testing.T) {
	for _, tc := range []struct {
		contents string
		want     int
	}{
		{"0\n", 1},
		{"0-3\n", 4},
		{"0,2-4,7\n", 5},
		{"0-0,3\n", 2},
		{"8-15,24-31\n", 16},
	} {
		if got, ok := parseCPUOnline(tc.contents); !ok || got != tc.want {
			t.Errorf("parseCPUOnline(%q) = %d %v, want %d true", tc.contents, got, ok, tc.want)
		}
	}
	for _, contents := range []string{"", "\n", "a\n", "1-\n", "-2\n", "2-1\n", "1,,2\n", "1 2\n"} {
		if got, ok := parseCPUOnline(contents); ok {
			t.Errorf("parseCPUOnline(%q) = %d true, want false", contents, got)
		}
	}
}

func TestParseProcStatCPUCount(t *testing.T) {
	contents := "cpu  1 2 3 4 5 6 7\ncpu0 1 2 3 4 5 6 7\ncpu1 1 2 3 4 5 6 7\ncpu10 1 2 3 4 5 6 7\nintr 1\n"
	if got := parseProcStatCPUCount(contents); got != 3 {
		t.Fatalf("processor rows = %d, want 3", got)
	}
	if got := parseProcStatCPUCount("cpu  1 2 3\n"); got != 0 {
		t.Fatalf("aggregate-only count = %d, want 0", got)
	}
}
