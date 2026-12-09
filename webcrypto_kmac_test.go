package ramune

import (
	"encoding/hex"
	"testing"
)

// TestKMACSP800185 runs the six KMAC samples of NIST's KMAC_samples.pdf
// (the SP 800-185 examples), key 0x40-0x5F, as encoded in the Web Platform
// Tests' modern-algos/sign_verify/kmac_vectors.js.
func TestKMACSP800185(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(0x40 + i)
	}
	big := make([]byte, 200)
	for i := range big {
		big[i] = byte(i)
	}
	custom := []byte("My Tagged Application")
	for _, tc := range []struct {
		name   string
		alg    string
		bits   int
		data   []byte
		custom []byte
		want   string
	}{
		{"sample1", "KMAC128", 256, []byte{0, 1, 2, 3}, nil,
			"e5780b0d3ea6f7d3a429c5706aa43a00fadbd7d49628839e3187243f456ee14e"},
		{"sample2", "KMAC128", 256, []byte{0, 1, 2, 3}, custom,
			"3b1fba963cd8b0b59e8c1a6d71888b7143651af8ba0a7070c0979e2811324aa5"},
		{"sample3", "KMAC128", 256, big, custom,
			"1f5b4e6cca02209e0dcb5ca635b89a15e271ecc760071dfd805faa38f9729230"},
		{"sample4", "KMAC256", 512, []byte{0, 1, 2, 3}, custom,
			"20c570c31346f703c9ac36c61c03cb64c3970d0cfc787e9b79599d273a68d2f7f69d4cc3de9d104a351689f27cf6f5951f0103f33f4f24871024d9c27773a8dd"},
		{"sample5", "KMAC256", 512, big, nil,
			"75358cf39e41494e949707927cee0af20a3ff553904c86b08f21cc414bcfd691589d27cf5e15369cbbff8b9a4c2eb17800855d0235ff635da82533ec6b759b69"},
		{"sample6", "KMAC256", 512, big, custom,
			"b58618f71f92e1d56c1b8c55ddd7cd188b97b4ca4d99831eb2699a837da2e4d970fbacfde50033aea585f1a2708510c32d07880801bd182898fe476876fc8965"},
	} {
		got := hex.EncodeToString(kmac(tc.alg, key, tc.data, tc.custom, tc.bits))
		if got != tc.want {
			t.Errorf("%s = %s, want %s", tc.name, got, tc.want)
		}
	}
}
