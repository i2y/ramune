package argon2

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// RFC 9106's test vectors (section 5), which have a secret and associated
// data, and a derivation with more than 255 lanes, as node gives it.
func TestDerive(t *testing.T) {
	password := bytes.Repeat([]byte{1}, 32)
	salt := bytes.Repeat([]byte{2}, 16)
	secret := bytes.Repeat([]byte{3}, 8)
	data := bytes.Repeat([]byte{4}, 12)
	for _, tc := range []struct {
		mode Mode
		want string
	}{
		{ModeD, "512b391b6f1162975371d30919734294f868e3be3984f3c1a13a4db9fabe4acb"},
		{ModeI, "c814d9d1dc7f37aa13f0d77f2494bda1c8de6b016dd388d29952a4c4672b6ce8"},
		{ModeID, "0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659"},
	} {
		if got := hex.EncodeToString(Derive(tc.mode, password, salt, secret, data, 3, 32, 4, 32)); got != tc.want {
			t.Errorf("mode %d: got %s, want %s", tc.mode, got, tc.want)
		}
	}
	const want = "97625cac0938700d8361a24fa51045b1"
	if got := hex.EncodeToString(Derive(ModeID, []byte("pw"), []byte("0123456789abcdef"), nil, nil, 1, 2400, 300, 16)); got != want {
		t.Errorf("300 lanes: got %s, want %s", got, want)
	}
}
