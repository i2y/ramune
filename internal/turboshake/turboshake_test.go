package turboshake

import (
	"encoding/hex"
	"testing"
)

func ptn(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

func TestRFC9861(t *testing.T) {
	for _, tc := range []struct {
		name   string
		got    []byte
		expect string
	}{
		{"TurboSHAKE128 empty", Sum128(nil, 0x1f, 32), "1e415f1c5983aff2169217277d17bb538cd945a397ddec541f1ce41af2c1b74c"},
		{"TurboSHAKE128 ptn17", Sum128(ptn(17), 0x1f, 32), "9c97d036a3bac819db70ede0ca554ec6e4c2a1a4ffbfd9ec269ca6a111161233"},
		{"TurboSHAKE128 D1", Sum128([]byte{0xff, 0xff, 0xff}, 0x01, 32), "bf323f940494e88ee1c540fe660be8a0c93f43d15ec006998462fa994eed5dab"},
		{"TurboSHAKE256 empty", Sum256(nil, 0x1f, 64), "367a329dafea871c7802ec67f905ae13c57695dc2c6663c61035f59a18f8e7db11edc0e12e91ea60eb6b32df06dd7f002fbafabb6e13ec1cc20d995547600db0"},
		{"KT128 empty", KangarooTwelve(128, nil, nil, 32), "1ac2d450fc3b4205d19da7bfca1b37513c0803577ac7167f06fe2ce1f0ef39e5"},
		{"KT128 ptn17", KangarooTwelve(128, ptn(17), nil, 32), "6bf75fa2239198db4772e36478f8e19b0f371205f6a9a93a273f51df37122888"},
		{"KT128 custom", KangarooTwelve(128, nil, ptn(1), 32), "fab658db63e94a246188bf7af69a133045f46ee984c56e3c3328caaf1aa1a583"},
		{"KT128 boundary", KangarooTwelve(128, ptn(8191), nil, 32), "1b577636f723643e990cc7d6a659837436fd6a103626600eb8301cd1dbe553d6"},
		{"KT128 tree", KangarooTwelve(128, ptn(8192), nil, 32), "48f256f6772f9edfb6a8b661ec92dc93b95ebd05a08a17b39ae3490870c926c3"},
		{"KT256 empty", KangarooTwelve(256, nil, nil, 64), "b23d2e9cea9f4904e02bec06817fc10ce38ce8e93ef4c89e6537076af8646404e3e8b68107b8833a5d30490aa33482353fd4adc7148ecb782855003aaebde4a9"},
	} {
		if got := hex.EncodeToString(tc.got); got != tc.expect {
			t.Errorf("%s = %s, want %s", tc.name, got, tc.expect)
		}
	}
}
