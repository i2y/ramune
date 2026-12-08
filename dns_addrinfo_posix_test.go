//go:build darwin || linux

package ramune

import "testing"

func TestGetaddrinfoErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		name string
		uv   int
	}{{"EAI_NONAME", uvEAINoname}, {"EAI_NODATA", uvEAINodata}, {"EAI_AGAIN", uvEAIAgain}, {"EAI_FAIL", uvEAIFail}} {
		if sys, ok := eaiSystemValues(tc.name); ok && translateEAI(sys, 0) != tc.uv {
			t.Errorf("%s translated to %d, want %d", tc.name, translateEAI(sys, 0), tc.uv)
		}
	}
}
