package ramune

import (
	"bytes"
	"compress/gzip"
	"io"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Output comes out while the input is still arriving, and each chunk is
// decompressed once: the decoder does not go back over earlier input.
func TestDecoderStreamsOutput(t *testing.T) {
	plain := make([]byte, 4<<20)
	rng := rand.New(rand.NewSource(1))
	for i := range plain {
		plain[i] = "abcdefghij"[rng.Intn(10)]
	}
	compressed := gzipped(t, plain)
	d, err := newDecoder("gzip")
	if err != nil {
		t.Fatal(err)
	}
	var out []byte
	const chunk = 4096
	outputBeforeEnd := false
	for i := 0; i < len(compressed); i += chunk {
		end := min(i+chunk, len(compressed))
		got := d.write(compressed[i:end])
		if len(got) > 0 && end < len(compressed) {
			outputBeforeEnd = true
		}
		out = append(out, got...)
		if msg := d.failure(); msg != "" {
			t.Fatalf("write at %d: %s", i, msg)
		}
	}
	out = append(out, d.finish()...)
	if msg := d.failure(); msg != "" {
		t.Fatal(msg)
	}
	if !bytes.Equal(out, plain) {
		t.Fatalf("decompressed %d bytes, want %d", len(out), len(plain))
	}
	if !outputBeforeEnd {
		t.Fatal("no output before the last chunk")
	}
}

func TestDecoderTrailingInput(t *testing.T) {
	compressed := gzipped(t, []byte("hello"))
	for _, tc := range []struct {
		name   string
		writes [][]byte
	}{
		{"in the same chunk", [][]byte{append(append([]byte{}, compressed...), 0)}},
		{"in a later chunk", [][]byte{compressed, {0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := newDecoder("gzip")
			if err != nil {
				t.Fatal(err)
			}
			var out []byte
			for _, w := range tc.writes {
				out = append(out, d.write(w)...)
			}
			if string(out) != "hello" {
				t.Fatalf("output %q, want hello", out)
			}
			if msg := d.failure(); !strings.Contains(msg, "continues after the end") {
				t.Fatalf("failure %q", msg)
			}
			d.stop()
		})
	}
}

func TestDecoderTruncatedInput(t *testing.T) {
	compressed := gzipped(t, []byte("hello, world"))
	d, err := newDecoder("gzip")
	if err != nil {
		t.Fatal(err)
	}
	d.write(compressed[:len(compressed)-3])
	if msg := d.failure(); msg != "" {
		t.Fatalf("failure before the end of the input: %s", msg)
	}
	d.finish()
	if msg := d.failure(); !strings.Contains(msg, "ended before the end") {
		t.Fatalf("failure %q", msg)
	}
}

func TestDecoderCorruptInput(t *testing.T) {
	for _, format := range []string{"deflate", "deflate-raw", "gzip", "brotli"} {
		d, err := newDecoder(format)
		if err != nil {
			t.Fatal(err)
		}
		d.write(bytes.Repeat([]byte{0xff}, 64))
		d.finish()
		if msg := d.failure(); msg == "" {
			t.Fatalf("%s: corrupt input accepted", format)
		}
	}
}

// Releasing a context, as Runtime.Close does, ends its goroutine even while
// the decompressor waits for input.
func TestCompressionManagerCloseAll(t *testing.T) {
	m := &compressionManager{encoders: map[int]*encoder{}, decoders: map[int]*decoder{}}
	compressed := gzipped(t, bytes.Repeat([]byte("data "), 1000))
	var decoders []*decoder
	for i := 0; i < 3; i++ {
		id, err := m.createDecoder([]any{"gzip"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.writeDecoder([]any{id, compressed[:len(compressed)/2]}); err != nil {
			t.Fatal(err)
		}
		d, err := m.decoder(int(id.(float64)))
		if err != nil {
			t.Fatal(err)
		}
		decoders = append(decoders, d)
	}
	m.closeAll()
	for i, d := range decoders {
		select {
		case <-d.stopped:
		case <-time.After(5 * time.Second):
			t.Fatalf("decoder %d still running", i)
		}
	}
	if len(m.decoders) != 0 {
		t.Fatalf("%d decoders left", len(m.decoders))
	}
}

func TestChunkReaderReadsNoFurther(t *testing.T) {
	d := &decoder{chunks: make(chan []byte), consumed: make(chan struct{}), end: make(chan struct{}), stopped: make(chan struct{})}
	c := &chunkReader{d: d}
	go func() {
		d.chunks <- []byte("ab")
		<-d.consumed
		close(d.end)
	}()
	b, err := c.ReadByte()
	if err != nil || b != 'a' {
		t.Fatalf("ReadByte = %q, %v", b, err)
	}
	if string(c.buf) != "b" {
		t.Fatalf("buffered %q", c.buf)
	}
	rest, err := io.ReadAll(c)
	if err != nil || string(rest) != "b" {
		t.Fatalf("ReadAll = %q, %v", rest, err)
	}
}
