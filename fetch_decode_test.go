package ramune

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"reflect"
	"testing"
	"testing/iotest"

	"github.com/andybalholm/brotli"
)

func TestFetchBodyDecoders(t *testing.T) {
	for _, c := range []struct {
		method  string
		status  int
		codings []string
		want    []string
		err     string
	}{
		{"GET", 200, nil, nil, ""},
		{"GET", 200, []string{"gzip"}, []string{"gzip"}, ""},
		{"GET", 200, []string{" Deflate ,GZIP"}, []string{"gzip", "deflate"}, ""},
		{"GET", 200, []string{"deflate", "br"}, []string{"br", "deflate"}, ""},
		{"GET", 200, []string{"x-gzip"}, []string{"x-gzip"}, ""},
		{"GET", 200, []string{"gzip, zstd"}, nil, ""},
		{"GET", 200, []string{"identity"}, nil, ""},
		{"GET", 200, []string{"gzip,"}, nil, ""},
		{"GET", 200, []string{""}, nil, ""},
		{"GET", 200, []string{"gzip, gzip, gzip, gzip, gzip"}, []string{"gzip", "gzip", "gzip", "gzip", "gzip"}, ""},
		{"GET", 200, []string{"a,b,c,d,e,f"}, nil, "too many content-encodings in response: 6, maximum allowed is 5"},
		{"HEAD", 200, []string{"a,b,c,d,e,f"}, nil, ""},
		{"GET", 204, []string{"gzip"}, nil, ""},
		{"GET", 304, []string{"gzip"}, nil, ""},
		{"POST", 302, []string{"gzip"}, []string{"gzip"}, ""},
	} {
		h := http.Header{}
		for _, v := range c.codings {
			h.Add("Content-Encoding", v)
		}
		got, err := fetchBodyDecoders(c.method, c.status, h)
		if errText := fmtErr(err); errText != c.err || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %d %q: %q, %q; want %q, %q", c.method, c.status, c.codings, got, errText, c.want, c.err)
		}
	}
	if got := fetchAcceptEncoding("https"); got != "br, gzip, deflate" {
		t.Errorf("https Accept-Encoding %q", got)
	}
	if got := fetchAcceptEncoding("http"); got != "gzip, deflate" {
		t.Errorf("http Accept-Encoding %q", got)
	}
}

func fmtErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// TestFetchDecoderReads decodes bodies that arrive a byte at a time and
// bodies whose output fills several of the decoder's buffers.
func TestFetchDecoderReads(t *testing.T) {
	small := []byte("one byte at a time")
	large := make([]byte, 5*fetchDecoderChunkSize+123)
	rand.New(rand.NewSource(1)).Read(large[:len(large)/2])
	var gz, zl, br bytes.Buffer
	gw := gzip.NewWriter(&gz)
	gw.Write(large)
	gw.Close()
	zw := zlib.NewWriter(&zl)
	zw.Write(small)
	zw.Close()
	bw := brotli.NewWriter(&br)
	bw.Write(large)
	bw.Close()
	for _, c := range []struct {
		name    string
		decoder string
		body    []byte
		want    []byte
	}{
		{"gzip", "gzip", gz.Bytes(), large},
		{"zlib", "deflate", zl.Bytes(), small},
		{"brotli", "br", br.Bytes(), large},
	} {
		for _, oneByte := range []bool{false, true} {
			var source io.Reader = bytes.NewReader(c.body)
			if oneByte {
				source = iotest.OneByteReader(source)
			}
			got, err := io.ReadAll(decodeFetchBody(source, []string{c.decoder}))
			if err != nil || !bytes.Equal(got, c.want) {
				t.Errorf("%s (one byte %v): %d bytes, %v; want %d bytes", c.name, oneByte, len(got), err, len(c.want))
			}
		}
	}
}

// TestFetchDecoderErrors checks the decoder's error, whose cause carries
// zlib's errno and code, and a source's error, which passes through.
func TestFetchDecoderErrors(t *testing.T) {
	_, err := io.ReadAll(decodeFetchBody(bytes.NewReader([]byte("not gzip")), []string{"gzip"}))
	var coding *fetchCodingError
	if !errors.As(err, &coding) || err.Error() != "incorrect header check" {
		t.Fatalf("garbage: %v", err)
	}
	want := &fetchCause{Message: "incorrect header check", Props: [][2]any{{"errno", -3}, {"code", "Z_DATA_ERROR"}}}
	if got := newFetchCause(&fetchBodyError{err}); !reflect.DeepEqual(got, want) {
		t.Errorf("garbage: cause %+v", got)
	}
	failure := errors.New("connection reset")
	_, err = io.ReadAll(decodeFetchBody(iotest.ErrReader(failure), []string{"gzip"}))
	if err != failure {
		t.Errorf("source error: %v", err)
	}
	// An empty body decodes to nothing, without an error, as undici's
	// streams end.
	for _, coding := range []string{"gzip", "deflate", "br"} {
		got, err := io.ReadAll(decodeFetchBody(bytes.NewReader(nil), []string{coding}))
		if err != nil || len(got) != 0 {
			t.Errorf("empty %s: %q, %v", coding, got, err)
		}
	}
}
