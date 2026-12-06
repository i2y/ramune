package zlib

import (
	"compress/flate"
	"io"
	"math/rand"
	"testing"
)

func benchData(text bool) []byte {
	const n = 1 << 20
	b := make([]byte, n)
	rng := rand.New(rand.NewSource(7))
	if !text {
		rng.Read(b)
		return b
	}
	words := []string{"the ", "quick ", "brown ", "fox ", "compression ", "stream ", "data ", "buffer ", "window ", "literal "}
	p := 0
	for p < n {
		w := words[rng.Intn(len(words))]
		p += copy(b[p:], w)
	}
	return b
}

func deflateOnce(input, out []byte, level int) int {
	var s Stream
	s.DeflateInit2(level, Deflated, 15, 8, DefaultStrategy)
	s.In = input
	s.Out = out
	_ = s.Deflate(Finish)
	return len(out) - len(s.Out)
}

func BenchmarkDeflate(b *testing.B) {
	for _, text := range []bool{true, false} {
		name := "Text"
		if !text {
			name = "Random"
		}
		data := benchData(text)
		for _, level := range []int{1, 6, 9} {
			b.Run(name+"/Level"+string(rune('0'+level)), func(b *testing.B) {
				out := make([]byte, len(data)*2+1024)
				b.SetBytes(int64(len(data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					deflateOnce(data, out, level)
				}
			})
		}
	}
}

func BenchmarkInflate(b *testing.B) {
	for _, text := range []bool{true, false} {
		name := "Text"
		if !text {
			name = "Random"
		}
		data := benchData(text)
		for _, level := range []int{1, 6, 9} {
			compbuf := make([]byte, len(data)*2+1024)
			n := deflateOnce(data, compbuf, level)
			comp := append([]byte(nil), compbuf[:n]...)
			b.Run(name+"/Level"+string(rune('0'+level)), func(b *testing.B) {
				out := make([]byte, len(data)+64)
				b.SetBytes(int64(len(data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					var s Stream
					s.InflateInit2(15)
					s.In = comp
					s.Out = out
					if s.Inflate(Finish) != StreamEnd {
						b.Fatal("inflate did not finish")
					}
				}
			})
		}
	}
}

func BenchmarkDeflateStdlib(b *testing.B) {
	data := benchData(true)
	for _, level := range []int{1, 6, 9} {
		b.Run("Text/Level"+string(rune('0'+level)), func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w, err := flate.NewWriter(nil, level)
				if err != nil {
					b.Fatal(err)
				}
				w.Reset(io.Discard)
				if _, err := w.Write(data); err != nil {
					b.Fatal(err)
				}
				if err := w.Close(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkDeflateC(b *testing.B) {
	c := loadCZlib(b)
	for _, text := range []bool{true, false} {
		name := "Text"
		if !text {
			name = "Random"
		}
		data := benchData(text)
		inbuf := c.malloc(uintptr(len(data)))
		cwrite(inbuf, data)
		outcap := len(data)*2 + 1024
		outbuf := c.malloc(uintptr(outcap))
		defer c.free(inbuf)
		defer c.free(outbuf)
		for _, level := range []int{1, 6, 9} {
			b.Run(name+"/Level"+string(rune('0'+level)), func(b *testing.B) {
				st := newCStream(c)
				defer st.close()
				b.SetBytes(int64(len(data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					c.deflateInit2(st.ptr, int32(level), 8, 15, 8, 0, c.version+"\x00", 112)
					st.setPtr(0, inbuf)
					st.setU32(8, uint32(len(data)))
					st.setPtr(24, outbuf)
					st.setU32(32, uint32(outcap))
					if c.deflate(st.ptr, 4) != 1 {
						b.Fatal("C deflate did not finish")
					}
					c.deflateEnd(st.ptr)
				}
			})
		}
	}
}

func BenchmarkInflateC(b *testing.B) {
	c := loadCZlib(b)
	for _, text := range []bool{true, false} {
		name := "Text"
		if !text {
			name = "Random"
		}
		data := benchData(text)
		for _, level := range []int{1, 6, 9} {
			compbuf := make([]byte, len(data)*2+1024)
			n := deflateOnce(data, compbuf, level)
			comp := compbuf[:n]
			cin := c.malloc(uintptr(len(comp)))
			cwrite(cin, comp)
			outbuf := c.malloc(uintptr(len(data) + 64))
			defer c.free(cin)
			defer c.free(outbuf)
			b.Run(name+"/Level"+string(rune('0'+level)), func(b *testing.B) {
				st := newCStream(c)
				defer st.close()
				b.SetBytes(int64(len(data)))
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					c.inflateInit2(st.ptr, 15, c.version+"\x00", 112)
					st.setPtr(0, cin)
					st.setU32(8, uint32(len(comp)))
					st.setPtr(24, outbuf)
					st.setU32(32, uint32(len(data)+64))
					if c.inflate(st.ptr, 4) != 1 {
						b.Fatal("C inflate did not finish")
					}
					c.inflateEnd(st.ptr)
				}
			})
		}
	}
}
