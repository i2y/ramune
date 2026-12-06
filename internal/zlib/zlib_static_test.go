package zlib

import (
	"bytes"
	"encoding/hex"
	"math/rand"
	"runtime"
	"testing"
)

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func deflateOneShot(input []byte, level, windowBits, memLevel, strategy int) ([]byte, int) {
	var s Stream
	if ret := s.DeflateInit2(level, Deflated, windowBits, memLevel, strategy); ret != OK {
		return nil, ret
	}
	out := make([]byte, len(input)*2+4096)
	s.In = input
	s.Out = out
	ret := s.Deflate(Finish)
	n := len(out) - len(s.Out)
	return out[:n], ret
}

func inflateOneShot(input []byte, windowBits, outSize int) ([]byte, int, string) {
	var s Stream
	if ret := s.InflateInit2(windowBits); ret != OK {
		return nil, ret, s.Msg
	}
	out := make([]byte, outSize)
	s.In = input
	s.Out = out
	ret := s.Inflate(Finish)
	n := len(out) - len(s.Out)
	return out[:n], ret, s.Msg
}

func TestChecksumVectors(t *testing.T) {
	if got := Adler32(1, nil); got != 1 {
		t.Fatalf("Adler32 nil = %#x", got)
	}
	if got := Adler32(1, []byte("123456789")); got != 0x091e01de {
		t.Fatalf("Adler32 vector = %#x", got)
	}
	if got := CRC32(0, nil); got != 0 {
		t.Fatalf("CRC32 nil = %#x", got)
	}
	if got := CRC32(0, []byte("123456789")); got != 0xcbf43926 {
		t.Fatalf("CRC32 vector = %#x", got)
	}
	// Incremental and one-shot checksums agree.
	b := make([]byte, 100000)
	for i := range b {
		b[i] = byte(i * 37)
	}
	a, c := uint32(1), uint32(0)
	for len(b) != 0 {
		n := 977
		if n > len(b) {
			n = len(b)
		}
		a = Adler32(a, b[:n])
		c = CRC32(c, b[:n])
		b = b[n:]
	}
	if a != Adler32(1, append(make([]byte, 0), b...)) {
		// b is empty here; compare against a fresh copy below instead.
	}
	fresh := make([]byte, 100000)
	for i := range fresh {
		fresh[i] = byte(i * 37)
	}
	if a != Adler32(1, fresh) || c != CRC32(0, fresh) {
		t.Fatalf("incremental checksum mismatch")
	}
}

func TestEmptyOutputs(t *testing.T) {
	vectors := map[[2]int]string{
		{15, 0}:  "7801010000ffff00000001",
		{15, 1}:  "7801030000000001",
		{15, 6}:  "789c030000000001",
		{15, 9}:  "78da030000000001",
		{-15, 0}: "010000ffff",
		{-15, 1}: "0300",
		{-15, 6}: "0300",
		{-15, 9}: "0300",
	}
	for kv, want := range vectors {
		got, ret := deflateOneShot(nil, kv[1], kv[0], 8, DefaultStrategy)
		if ret != StreamEnd || hex.EncodeToString(got) != want {
			t.Errorf("empty deflate wb=%d level=%d ret=%d got %x want %s", kv[0], kv[1], ret, got, want)
		}
	}
	for _, level := range []int{0, 1, 6, 9} {
		got, ret := deflateOneShot(nil, level, 31, 8, DefaultStrategy)
		if ret != StreamEnd || len(got) < 20 {
			t.Fatalf("empty gzip level=%d ret=%d len=%d", level, ret, len(got))
		}
		if !bytes.Equal(got[:3], []byte{0x1f, 0x8b, 8}) || got[9] != byte(osCode) {
			t.Errorf("gzip header %x, OS=%d want %d", got[:10], got[9], osCode)
		}
	}
}

func TestRoundTripLevelsAndFormats(t *testing.T) {
	rng := rand.New(rand.NewSource(1234))
	input := make([]byte, 200000)
	for i := range input {
		if i%13 < 10 {
			input[i] = byte("the quick brown fox jumps over the lazy dog\n"[i%44])
		} else {
			input[i] = byte(rng.Intn(256))
		}
	}
	for _, wb := range []int{-15, -9, 9, 15, 25, 31} {
		for _, level := range []int{0, 1, 6, 9} {
			comp, ret := deflateOneShot(input, level, wb, 8, DefaultStrategy)
			if ret != StreamEnd {
				t.Fatalf("deflate wb=%d level=%d ret=%d", wb, level, ret)
			}
			iwb := wb
			if wb < 0 {
				iwb = -15
			}
			out, ret, msg := inflateOneShot(comp, iwb, len(input)+10)
			if ret != StreamEnd || !bytes.Equal(out, input) {
				t.Fatalf("round trip wb=%d level=%d ret=%d msg=%q outlen=%d", wb, level, ret, msg, len(out))
			}
		}
	}
}

func TestStreamingRoundTripTinyBuffers(t *testing.T) {
	rng := rand.New(rand.NewSource(99))
	input := make([]byte, 70000)
	rng.Read(input)
	for i := 0; i < len(input); i += 101 {
		input[i] = byte('a' + (i/101)%3)
	}
	var d Stream
	if d.DeflateInit2(6, Deflated, 15, 8, DefaultStrategy) != OK {
		t.Fatal("DeflateInit2")
	}
	comp := make([]byte, 0, len(input)+1024)
	pos := 0
	for {
		if len(d.In) == 0 && pos < len(input) {
			n := 1 + rng.Intn(997)
			if n > len(input)-pos {
				n = len(input) - pos
			}
			d.In = input[pos : pos+n]
			pos += n
		}
		space := 1 + rng.Intn(37)
		buf := make([]byte, space)
		d.Out = buf
		flush := NoFlush
		if pos == len(input) {
			flush = Finish
		}
		ret := d.Deflate(flush)
		comp = append(comp, buf[:space-len(d.Out)]...)
		if ret == StreamEnd {
			break
		}
		if ret != OK && ret != BufError {
			t.Fatalf("deflate ret=%d msg=%q", ret, d.Msg)
		}
		if len(comp) > len(input)*2+4096 {
			t.Fatal("deflate did not terminate")
		}
	}
	var inf Stream
	if inf.InflateInit2(15) != OK {
		t.Fatal("InflateInit2")
	}
	out := make([]byte, 0, len(input))
	pos = 0
	for steps := 0; steps < 20000; steps++ {
		if len(inf.In) == 0 && pos < len(comp) {
			n := 1 + rng.Intn(113)
			if n > len(comp)-pos {
				n = len(comp) - pos
			}
			inf.In = comp[pos : pos+n]
			pos += n
		}
		space := 1 + rng.Intn(53)
		buf := make([]byte, space)
		inf.Out = buf
		ret := inf.Inflate(NoFlush)
		out = append(out, buf[:space-len(inf.Out)]...)
		if ret == StreamEnd {
			break
		}
		if ret != OK && ret != BufError {
			t.Fatalf("inflate ret=%d msg=%q", ret, inf.Msg)
		}
	}
	if !bytes.Equal(out, input) {
		t.Fatalf("streaming round trip mismatch: got %d bytes want %d", len(out), len(input))
	}
}

func TestInflateErrorMessages(t *testing.T) {
	tests := []struct {
		name string
		wb   int
		in   []byte
		msg  string
	}{
		{"header", 15, []byte{0x78, 0x00}, "incorrect header check"},
		{"method", 15, []byte{0x79, 0x00}, "incorrect header check"},
		{"block", -15, []byte{0x07}, "invalid block type"},
		{"stored", -15, []byte{0x01, 0x01, 0x00, 0x00, 0x00}, "invalid stored block lengths"},
	}
	for _, tc := range tests {
		_, ret, msg := inflateOneShot(tc.in, tc.wb, 1024)
		if ret != DataError || msg != tc.msg {
			t.Errorf("%s: ret=%d msg=%q want %q", tc.name, ret, msg, tc.msg)
		}
	}
	comp, ret := deflateOneShot([]byte("some data"), 6, 15, 8, DefaultStrategy)
	if ret != StreamEnd {
		t.Fatal("deflate")
	}
	comp[len(comp)-1]++
	var msg string
	_, ret, msg = inflateOneShot(comp, 15, 1024)
	if ret != DataError || msg != "incorrect data check" {
		t.Errorf("check: ret=%d msg=%q", ret, msg)
	}
}

func TestDictionaryRoundTrip(t *testing.T) {
	dict := []byte("the quick brown fox jumps over the lazy dog")
	input := []byte("the quick brown fox jumps over the quick brown fox")
	var d Stream
	if d.DeflateInit2(6, Deflated, 15, 8, DefaultStrategy) != OK || d.DeflateSetDictionary(dict) != OK {
		t.Fatal("deflate dictionary setup")
	}
	comp := make([]byte, 1024)
	d.In = input
	d.Out = comp
	if ret := d.Deflate(Finish); ret != StreamEnd {
		t.Fatalf("deflate ret=%d", ret)
	}
	comp = comp[:len(comp)-len(d.Out)]

	var inf Stream
	if inf.InflateInit2(15) != OK {
		t.Fatal("InflateInit2")
	}
	out := make([]byte, 1024)
	inf.In = comp
	inf.Out = out
	if ret := inf.Inflate(NoFlush); ret != NeedDict {
		t.Fatalf("inflate ret=%d want NeedDict, msg=%q adler=%x", ret, inf.Msg, inf.Adler)
	}
	if inf.Adler != Adler32(1, dict) {
		t.Fatalf("dictionary id=%x want %x", inf.Adler, Adler32(1, dict))
	}
	if ret := inf.InflateSetDictionary([]byte("wrong")); ret != DataError {
		t.Fatalf("wrong dictionary ret=%d", ret)
	}
	// A wrong dictionary leaves the stream in BAD in zlib; use a fresh stream.
	var inf2 Stream
	inf2.InflateInit2(15)
	inf2.In = comp
	inf2.Out = out
	if ret := inf2.Inflate(NoFlush); ret != NeedDict || inf2.InflateSetDictionary(dict) != OK {
		t.Fatal("right dictionary setup")
	}
	ret := inf2.Inflate(Finish)
	n := len(out) - len(inf2.Out)
	if ret != StreamEnd || !bytes.Equal(out[:n], input) {
		t.Fatalf("dictionary round trip ret=%d out=%q", ret, out[:n])
	}
}

func TestStreamStateErrors(t *testing.T) {
	var zero Stream
	if zero.Deflate(NoFlush) != StreamError || zero.Inflate(NoFlush) != StreamError {
		t.Fatal("zero stream should be a stream error")
	}
	var d Stream
	if d.Inflate(NoFlush) != StreamError {
		t.Fatal("uninitialized inflate should be a stream error")
	}
	if d.DeflateInit2(6, Deflated, 15, 8, DefaultStrategy) != OK {
		t.Fatal("DeflateInit2")
	}
	if d.Inflate(NoFlush) != StreamError {
		t.Fatal("deflate stream passed to inflate should be a stream error")
	}
	if d.DeflateEnd() != OK || d.Deflate(NoFlush) != StreamError {
		t.Fatal("ended deflate stream should be a stream error")
	}
	var inf Stream
	if inf.InflateInit2(15) != OK {
		t.Fatal("InflateInit2")
	}
	if inf.Deflate(NoFlush) != StreamError {
		t.Fatal("inflate stream passed to deflate should be a stream error")
	}
	if inf.InflateEnd() != OK || inf.Inflate(NoFlush) != StreamError {
		t.Fatal("ended inflate stream should be a stream error")
	}
}

func TestGzipOSCode(t *testing.T) {
	want := 3
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		want = 19
	} else if runtime.GOOS == "windows" {
		want = 10
	}
	if osCode != want {
		t.Fatalf("osCode=%d want %d", osCode, want)
	}
}

func FuzzDeflateRoundTrip(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("hello hello hello hello"))
	f.Add([]byte{0, 1, 2, 3, 255, 255, 0})
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 100000 {
			input = input[:100000]
		}
		comp, ret := deflateOneShot(input, 6, 15, 8, DefaultStrategy)
		if ret != StreamEnd {
			t.Fatalf("deflate ret=%d", ret)
		}
		out, ret, msg := inflateOneShot(comp, 15, len(input)+64)
		if ret != StreamEnd || !bytes.Equal(out, input) {
			t.Fatalf("round trip ret=%d msg=%q in=%d out=%d", ret, msg, len(input), len(out))
		}
	})
}

func FuzzInflate(f *testing.F) {
	f.Add([]byte{})
	f.Add(mustHex("789c030000000001"))
	f.Add([]byte{0xff, 0, 0xff, 0xff, 0x78, 0x9c})
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 10000 {
			input = input[:10000]
		}
		var s Stream
		if s.InflateInit2(15) != OK {
			t.Fatal("InflateInit2")
		}
		out := make([]byte, 65536)
		s.In = input
		s.Out = out
		for i := 0; i < 20; i++ {
			ret := s.Inflate(NoFlush)
			if ret == StreamEnd || ret == DataError || ret == NeedDict {
				break
			}
			if len(s.In) == 0 && len(s.Out) != 0 {
				break
			}
			if len(s.Out) == 0 {
				break
			}
		}
	})
}
