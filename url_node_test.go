package ramune

import "testing"

func TestURLNodeCorpus1(t *testing.T) {
	if testBackendEkuma {
		runNodeCorpus(t, "url", "cases1.js", "node1.json", "pinned_ekuma1.json")
	} else {
		runNodeCorpus(t, "url", "cases1.js", "node1.json", "pinned_jsc1.json")
	}
}

// encodeFilePathChars escapes what node_url.cc's EncodePathChars escapes,
// and on Windows turns each backslash into a slash; other bytes, those of
// non-ASCII characters too, pass as they are for the URL parser to encode.
func TestEncodeFilePathChars(t *testing.T) {
	for _, c := range []struct {
		path    string
		windows bool
		want    string
	}{
		{"/a/b.js", false, "file:///a/b.js"},
		{"/a b/#?%.js", false, "file:///a%20b/%23%3F%25.js"},
		{"/t\tn\nr\r0\x00", false, "file:///t%09n%0Ar%0D0%00"},
		{"/q\"[]^|~", false, "file:///q%22%5B%5D%5E%7C%7E"},
		{"/back\\slash", false, "file:///back%5Cslash"},
		{"C:\\a\\b c.js", true, "file://C:/a/b%20c.js"},
		{"/caf\u00e9/\u65e5\u672c", false, "file:///caf\u00e9/\u65e5\u672c"},
		{"/{}<>`'!$&*+,;=@", false, "file:///{}<>`'!$&*+,;=@"},
	} {
		if got := encodeFilePathChars(c.path, c.windows); got != c.want {
			t.Errorf("encodeFilePathChars(%q, %v) = %q, want %q", c.path, c.windows, got, c.want)
		}
	}
}
