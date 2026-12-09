package sourcemap

import "testing"

func TestFindEntrySegmentStarts(t *testing.T) {
	// Generated line 0: columns 0, 4 and 8 map to original columns 0, 2 and 9.
	m, err := Parse(`{"version":3,"file":"x.js","sources":["x.ts"],"names":[],"mappings":"AAAA,IAAE,IAAO"}`)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, tc := range []struct {
		column, want int
	}{
		{0, 0},
		{3, 0},
		{4, 2},
		{7, 2},
		{8, 9},
		{100, 9},
	} {
		entry, ok := m.FindEntry(0, tc.column)
		if !ok {
			t.Fatalf("FindEntry(0, %d) found no entry", tc.column)
		}
		if entry.OriginalColumn != tc.want {
			t.Errorf("FindEntry(0, %d) original column %d, want %d", tc.column, entry.OriginalColumn, tc.want)
		}
	}
}

func TestParseRejectsBadMaps(t *testing.T) {
	for _, text := range []string{
		`{"version":2,"file":"x.js","sources":[],"names":[],"mappings":""}`,
		`{"version":3,"file":"x.js","sources":[],"names":[],"mappings":"!"}`,
		`not json`,
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("Parse(%q) succeeded", text)
		}
	}
}
