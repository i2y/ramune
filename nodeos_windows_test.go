//go:build windows

package ramune_test

import (
	"encoding/json"
	"testing"
)

// Windows's os primitives come from the process token and priority class:
// userInfo has no uid, gid or shell; homedir falls back from USERPROFILE to
// the token's profile directory; an absent process is ESRCH.
func TestWindowsOSPrimitives(t *testing.T) {
	r := newNodeCompatOrSkip(t)
	defer r.Close()
	v, err := r.Eval(`(function() {
		var os = require('os');
		var u = os.userInfo();
		delete process.env.USERPROFILE;
		var priorityError = '';
		try { os.getPriority(99999999); priorityError = 'no error'; } catch (e) { priorityError = e.message; }
		return JSON.stringify([
			u.uid, u.gid, u.shell === null, typeof u.username === 'string' && u.username.length !== 0,
			typeof u.homedir === 'string' && u.homedir.length >= 3, os.homedir() === u.homedir,
			typeof os.getPriority(), priorityError.indexOf('ESRCH') !== -1,
			os.networkInterfaces() !== null && typeof os.networkInterfaces() === 'object'
		]);
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	var got []any
	if err := json.Unmarshal([]byte(v.String()), &got); err != nil {
		t.Fatal(err)
	}
	want := []any{float64(-1), float64(-1), true, true, true, true, "number", true, true}
	if len(got) != len(want) {
		t.Fatalf("got %s", v.String())
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %s, want element %d %v", v.String(), i, want[i])
		}
	}
}
