package zlib

import (
	"bytes"
	"encoding/binary"
	"flag"
	"math/rand"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
)

var zlibLong = flag.Bool("zlib.long", false, "run many differential zlib sequences")

var acceptedNeedDictTotalIn int
var acceptedDeflateBoundDiffs int
var acceptedInflateMarkDiffs int
var acceptedFastInputDiffs int

type cZlib struct {
	version string
	malloc  func(uintptr) uintptr
	calloc  func(uintptr, uintptr) uintptr
	free    func(uintptr)

	deflateInit2         func(uintptr, int32, int32, int32, int32, int32, string, int32) int32
	deflate              func(uintptr, int32) int32
	deflateEnd           func(uintptr) int32
	deflateReset         func(uintptr) int32
	deflateParams        func(uintptr, int32, int32) int32
	deflateSetDictionary func(uintptr, uintptr, uint32) int32
	deflateGetDictionary func(uintptr, uintptr, uintptr) int32
	deflateResetKeep     func(uintptr) int32
	deflateTune          func(uintptr, int32, int32, int32, int32) int32
	deflatePrime         func(uintptr, int32, int32) int32
	deflatePending       func(uintptr, uintptr, uintptr) int32
	deflateBound         func(uintptr, uint64) uint64

	inflateInit2         func(uintptr, int32, string, int32) int32
	inflate              func(uintptr, int32) int32
	inflateEnd           func(uintptr) int32
	inflateReset         func(uintptr) int32
	inflateReset2        func(uintptr, int32) int32
	inflateSetDictionary func(uintptr, uintptr, uint32) int32
	inflateGetDictionary func(uintptr, uintptr, uintptr) int32
	inflatePrime         func(uintptr, int32, int32) int32
	inflateSyncPoint     func(uintptr) int32
	inflateValidate      func(uintptr, int32) int32
	inflateSync          func(uintptr) int32
	inflateMark          func(uintptr) int64
}

func loadCZlib(t testing.TB) *cZlib {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no purego zlib reference loading on windows")
	}
	zpath := os.Getenv("RAMUNE_ZLIB_REF")
	if zpath == "" {
		if runtime.GOOS == "darwin" {
			zpath = "/usr/lib/libz.1.dylib"
		} else {
			zpath = "libz.so.1"
		}
	}
	zh, err := purego.Dlopen(zpath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skipf("cannot load reference zlib %q: %v", zpath, err)
	}
	cpath := "/usr/lib/libSystem.B.dylib"
	if runtime.GOOS == "linux" {
		cpath = "libc.so.6"
	}
	ch, err := purego.Dlopen(cpath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Skipf("cannot load libc %q: %v", cpath, err)
	}
	c := &cZlib{}
	// version needs a string-returning function variable.
	var ver func() string
	purego.RegisterLibFunc(&ver, zh, "zlibVersion")
	c.version = ver()
	// The differences the comparisons accept are those of the references the
	// translation was checked against. Another zlib (a version in between,
	// zlib-ng's compatibility mode) can differ in ways they do not cover.
	switch c.version {
	case "1.2.12", "1.3.1", Version:
	default:
		t.Skipf("reference zlib %q is version %s, not 1.2.12, 1.3.1 or %s; set RAMUNE_ZLIB_REF to one of those", zpath, c.version, Version)
	}
	purego.RegisterLibFunc(&c.malloc, ch, "malloc")
	purego.RegisterLibFunc(&c.calloc, ch, "calloc")
	purego.RegisterLibFunc(&c.free, ch, "free")
	purego.RegisterLibFunc(&c.deflateInit2, zh, "deflateInit2_")
	purego.RegisterLibFunc(&c.deflate, zh, "deflate")
	purego.RegisterLibFunc(&c.deflateEnd, zh, "deflateEnd")
	purego.RegisterLibFunc(&c.deflateReset, zh, "deflateReset")
	purego.RegisterLibFunc(&c.deflateParams, zh, "deflateParams")
	purego.RegisterLibFunc(&c.deflateSetDictionary, zh, "deflateSetDictionary")
	purego.RegisterLibFunc(&c.deflateGetDictionary, zh, "deflateGetDictionary")
	purego.RegisterLibFunc(&c.deflateResetKeep, zh, "deflateResetKeep")
	purego.RegisterLibFunc(&c.deflateTune, zh, "deflateTune")
	purego.RegisterLibFunc(&c.deflatePrime, zh, "deflatePrime")
	purego.RegisterLibFunc(&c.deflatePending, zh, "deflatePending")
	purego.RegisterLibFunc(&c.deflateBound, zh, "deflateBound")
	purego.RegisterLibFunc(&c.inflateInit2, zh, "inflateInit2_")
	purego.RegisterLibFunc(&c.inflate, zh, "inflate")
	purego.RegisterLibFunc(&c.inflateEnd, zh, "inflateEnd")
	purego.RegisterLibFunc(&c.inflateReset, zh, "inflateReset")
	purego.RegisterLibFunc(&c.inflateReset2, zh, "inflateReset2")
	purego.RegisterLibFunc(&c.inflateSetDictionary, zh, "inflateSetDictionary")
	purego.RegisterLibFunc(&c.inflateGetDictionary, zh, "inflateGetDictionary")
	purego.RegisterLibFunc(&c.inflatePrime, zh, "inflatePrime")
	purego.RegisterLibFunc(&c.inflateSyncPoint, zh, "inflateSyncPoint")
	purego.RegisterLibFunc(&c.inflateValidate, zh, "inflateValidate")
	purego.RegisterLibFunc(&c.inflateSync, zh, "inflateSync")
	purego.RegisterLibFunc(&c.inflateMark, zh, "inflateMark")
	return c
}

func cbytes(ptr uintptr, n int) []byte {
	if n == 0 {
		return nil
	}
	up := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
	return unsafe.Slice((*byte)(up), n)
}

func cwrite(ptr uintptr, b []byte) {
	copy(cbytes(ptr, len(b)), b)
}

type cStream struct {
	c   *cZlib
	ptr uintptr
}

func newCStream(c *cZlib) *cStream {
	return &cStream{c: c, ptr: c.calloc(1, 112)}
}
func (s *cStream) close()                    { s.c.free(s.ptr) }
func (s *cStream) b() []byte                 { return cbytes(s.ptr, 112) }
func (s *cStream) u32(off int) uint32        { return binary.LittleEndian.Uint32(s.b()[off:]) }
func (s *cStream) u64(off int) uint64        { return binary.LittleEndian.Uint64(s.b()[off:]) }
func (s *cStream) setU32(off int, v uint32)  { binary.LittleEndian.PutUint32(s.b()[off:], v) }
func (s *cStream) setU64(off int, v uint64)  { binary.LittleEndian.PutUint64(s.b()[off:], v) }
func (s *cStream) ptrAt(off int) uintptr     { return uintptr(s.u64(off)) }
func (s *cStream) setPtr(off int, v uintptr) { s.setU64(off, uint64(v)) }
func (s *cStream) availIn() int              { return int(s.u32(8)) }
func (s *cStream) availOut() int             { return int(s.u32(32)) }
func (s *cStream) totalIn() uint64           { return s.u64(16) }
func (s *cStream) totalOut() uint64          { return s.u64(40) }
func (s *cStream) dataType() int             { return int(int32(s.u32(88))) }
func (s *cStream) adler() uint32             { return s.u32(96) }
func (s *cStream) msg() string {
	p := s.ptrAt(48)
	if p == 0 {
		return ""
	}
	var out []byte
	for i := 0; i < 256; i++ {
		pi := p + uintptr(i)
		up := *(*unsafe.Pointer)(unsafe.Pointer(&pi))
		b := *(*byte)(up)
		if b == 0 {
			break
		}
		out = append(out, b)
	}
	return string(out)
}

type streamObs struct {
	ret      int
	msg      string
	availIn  int
	availOut int
	totalIn  uint64
	totalOut uint64
	adler    uint32
	dataType int
	written  []byte
}

func diffObs(t *testing.T, seed int64, caseno, op int, what string, c, g streamObs) {
	t.Helper()
	if c.ret != g.ret || c.msg != g.msg || c.availIn != g.availIn || c.availOut != g.availOut ||
		c.totalIn != g.totalIn || c.totalOut != g.totalOut || c.adler != g.adler ||
		c.dataType != g.dataType || !bytes.Equal(c.written, g.written) {
		t.Fatalf("seed %d case %d op %d %s mismatch\nC:  ret=%d msg=%q ain=%d aout=%d tin=%d tout=%d adler=%x dtype=%d wrote=%x\nGo: ret=%d msg=%q ain=%d aout=%d tin=%d tout=%d adler=%x dtype=%d wrote=%x",
			seed, caseno, op, what,
			c.ret, c.msg, c.availIn, c.availOut, c.totalIn, c.totalOut, c.adler, c.dataType, c.written,
			g.ret, g.msg, g.availIn, g.availOut, g.totalIn, g.totalOut, g.adler, g.dataType, g.written)
	}
}

func makeInput(r *rand.Rand) []byte {
	kind := r.Intn(7)
	if kind == 0 {
		return nil
	}
	if kind == 1 {
		return []byte{byte(r.Intn(256))}
	}
	n := 1 + r.Intn(20000)
	if r.Intn(12) == 0 {
		n = 65536 + r.Intn(230000)
	}
	b := make([]byte, n)
	switch kind {
	case 2:
		r.Read(b)
	case 3:
		text := "the quick brown fox jumps over the lazy dog\npack my box with five dozen liquor jugs\n"
		for i := range b {
			if r.Intn(20) == 0 {
				b[i] = byte(r.Intn(256))
			} else {
				b[i] = text[(i+r.Intn(7))%len(text)]
			}
		}
	case 4:
		for len(b) > 0 {
			m := 1 + r.Intn(1000)
			if m > len(b) {
				m = len(b)
			}
			v := byte(r.Intn(5))
			for i := 0; i < m; i++ {
				b[i] = v
			}
			b = b[m:]
		}
		// The loop above reslices b; recover the original length by returning nil here
		// would be wrong, so this case is constructed again below.
		nb := make([]byte, n)
		for p := 0; p < n; {
			m := 1 + r.Intn(1000)
			if m > n-p {
				m = n - p
			}
			v := byte(r.Intn(5))
			for i := 0; i < m; i++ {
				nb[p+i] = v
			}
			p += m
		}
		return nb
	case 5:
		pat := make([]byte, 1+r.Intn(30))
		r.Read(pat)
		for i := range b {
			b[i] = pat[i%len(pat)]
		}
	default:
		for i := range b {
			b[i] = byte('a' + i%3)
		}
	}
	return b
}

func TestDiffDeflate(t *testing.T) {
	c := loadCZlib(t)
	count := 700
	if *zlibLong {
		count = 3000
	}
	for caseno := 0; caseno < count; caseno++ {
		seed := int64(910000 + caseno)
		runDiffDeflateCase(t, c, seed, caseno)
		if caseno%100 == 0 && testing.Verbose() {
			t.Logf("deflate case %d complete", caseno)
		}
	}
}

func runDiffDeflateCase(t *testing.T, c *cZlib, seed int64, caseno int) {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	exactRef := c.version == Version
	input := makeInput(r)
	levelChoices := []int{-1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	level := levelChoices[r.Intn(len(levelChoices))]
	wbChoices := []int{8, 9, 10, 11, 12, 13, 14, 15, -8, -9, -12, -15, 24, 25, 28, 31}
	wb := wbChoices[r.Intn(len(wbChoices))]
	memLevel := 1 + r.Intn(9)
	strategy := r.Intn(5)
	var dict []byte
	if r.Intn(3) == 0 {
		dl := r.Intn(40000)
		dict = make([]byte, dl)
		r.Read(dict)
		if len(input) > 0 && dl > 0 && r.Intn(2) == 0 {
			copy(dict, input[:min(len(input), dl)])
		}
	}

	capout := len(input)*2 + 4096 + len(dict)
	if capout < 8192 {
		capout = 8192
	}
	cinbuf := c.malloc(uintptr(max(1, len(input))))
	coutbuf := c.malloc(uintptr(capout))
	dictbuf := uintptr(0)
	if len(dict) > 0 {
		dictbuf = c.malloc(uintptr(len(dict)))
		cwrite(dictbuf, dict)
	}
	defer c.free(cinbuf)
	defer c.free(coutbuf)
	if dictbuf != 0 {
		defer c.free(dictbuf)
	}
	if len(input) > 0 {
		cwrite(cinbuf, input)
	}

	cs := newCStream(c)
	defer cs.close()
	var gs Stream
	cret := int(c.deflateInit2(cs.ptr, int32(level), 8, int32(wb), int32(memLevel), int32(strategy), c.version+"\x00", 112))
	gret := gs.DeflateInit2(level, Deflated, wb, memLevel, strategy)
	diffObs(t, seed, caseno, 0, "deflateInit2", streamObs{ret: cret, msg: cs.msg(), adler: cs.adler()}, streamObs{ret: gret, msg: gs.Msg, adler: gs.Adler})
	if cret != 0 || gret != 0 {
		return
	}
	op := 1
	if len(dict) > 0 {
		cret = int(c.deflateSetDictionary(cs.ptr, dictbuf, uint32(len(dict))))
		gret = gs.DeflateSetDictionary(dict)
		diffObs(t, seed, caseno, op, "deflateSetDictionary", streamObs{ret: cret, msg: cs.msg(), adler: cs.adler()}, streamObs{ret: gret, msg: gs.Msg, adler: gs.Adler})
		op++
	}

	gout := make([]byte, capout)
	goutpos := 0
	nextoffer := 0
	cs.setPtr(0, cinbuf)
	cs.setU32(8, 0)
	cs.setPtr(24, coutbuf)
	cs.setU32(32, 0)
	finishing := false
	for steps := 0; steps < 400; steps++ {
		if r.Intn(29) == 0 && !finishing {
			nl := levelChoices[r.Intn(len(levelChoices))]
			ns := r.Intn(5)
			cret = int(c.deflateParams(cs.ptr, int32(nl), int32(ns)))
			gret = gs.DeflateParams(nl, ns)
			diffObs(t, seed, caseno, op, "deflateParams", streamObs{ret: cret, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn(), totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType()}, streamObs{ret: gret, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType})
			op++
		}
		if r.Intn(61) == 0 && !finishing {
			cret = int(c.deflateReset(cs.ptr))
			gret = gs.DeflateReset()
			diffObs(t, seed, caseno, op, "deflateReset", streamObs{ret: cret, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn(), totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType()}, streamObs{ret: gret, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType})
			op++
		}
		if exactRef && r.Intn(83) == 0 && !finishing {
			cret = int(c.deflateResetKeep(cs.ptr))
			gret = gs.DeflateResetKeep()
			diffObs(t, seed, caseno, op, "deflateResetKeep", streamObs{ret: cret, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn(), totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType()}, streamObs{ret: gret, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType})
			op++
		}
		if exactRef && r.Intn(47) == 0 {
			vals := [4]int{1 + r.Intn(32), r.Intn(300), 1 + r.Intn(300), 1 + r.Intn(5000)}
			cret = int(c.deflateTune(cs.ptr, int32(vals[0]), int32(vals[1]), int32(vals[2]), int32(vals[3])))
			gret = gs.DeflateTune(vals[0], vals[1], vals[2], vals[3])
			if cret != gret {
				t.Fatalf("seed %d case %d op %d deflateTune C=%d Go=%d", seed, caseno, op, cret, gret)
			}
			op++
		}
		if exactRef && r.Intn(89) == 0 {
			nb := 1 + r.Intn(8)
			val := r.Intn(1 << uint(nb))
			cret = int(c.deflatePrime(cs.ptr, int32(nb), int32(val)))
			gret = gs.DeflatePrime(nb, val)
			if cret != gret {
				t.Fatalf("seed %d case %d op %d deflatePrime C=%d Go=%d", seed, caseno, op, cret, gret)
			}
			op++
		}
		if r.Intn(23) == 0 {
			scratch := c.calloc(1, 16)
			cret = int(c.deflatePending(cs.ptr, scratch, scratch+8))
			cp, cb := uint32(0), uint32(0)
			if cret == 0 {
				cp = binary.LittleEndian.Uint32(cbytes(scratch, 16))
				cb = binary.LittleEndian.Uint32(cbytes(scratch, 16)[8:])
			}
			c.free(scratch)
			gp, gb, gret2 := gs.DeflatePending()
			if cret != gret2 || (cret == 0 && (uint(cp) != gp || int(cb) != gb)) {
				t.Fatalf("seed %d case %d op %d deflatePending C=(%d,%d,%d) Go=(%d,%d,%d)", seed, caseno, op, cp, cb, cret, gp, gb, gret2)
			}
			op++
		}
		if r.Intn(37) == 0 {
			n := uint64(r.Intn(100000))
			cb := c.deflateBound(cs.ptr, n)
			gb := gs.DeflateBound(n)
			if cb != gb {
				if c.version == Version {
					t.Fatalf("seed %d case %d op %d deflateBound(%d) C=%d Go=%d", seed, caseno, op, n, cb, gb)
				}
				// Older references use pre-1.3.1.2 deflateBound algorithms. The
				// exact legacy formulas are checked in TestDiffDeflateBoundLegacy.
				acceptedDeflateBoundDiffs++
			}
			op++
		}

		if cs.availIn() == 0 && len(gs.In) == 0 && nextoffer < len(input) {
			chunk := 1 + r.Intn(8192)
			if chunk > len(input)-nextoffer {
				chunk = len(input) - nextoffer
			}
			cs.setU32(8, uint32(chunk))
			gs.In = input[nextoffer : nextoffer+chunk]
			nextoffer += chunk
		} else if cs.availIn() != len(gs.In) {
			t.Fatalf("seed %d case %d op %d internal input mismatch C=%d Go=%d", seed, caseno, op, cs.availIn(), len(gs.In))
		}

		remaining := capout - goutpos
		if remaining < 0 {
			remaining = 0
		}
		outs := []int{0, 1, 2 + r.Intn(17), 32 + r.Intn(500), remaining}
		outspace := outs[r.Intn(len(outs))]
		if outspace > remaining {
			outspace = remaining
		}
		cs.setU32(32, uint32(outspace))
		gs.Out = goutbufslice(gout, goutpos, outspace)

		flush := []int{NoFlush, PartialFlush, SyncFlush, FullFlush, Block}[r.Intn(5)]
		if nextoffer == len(input) {
			flush = Finish
			finishing = true
		}
		cbefore := cs.availOut()
		coutptr := cs.ptrAt(24)
		cret = int(c.deflate(cs.ptr, int32(flush)))
		cafter := cs.availOut()
		cwritten := append([]byte(nil), cbytes(coutptr, cbefore-cafter)...)
		gret = gs.Deflate(flush)
		gwritten := outspace - len(gs.Out)
		goutpos += gwritten
		consumedC := 0
		consumedG := 0
		if len(gs.In) != cs.availIn() {
			// The comparison below reports the mismatch; compute consumption only
			// from Go for advancing the shared logical position.
		}
		_ = consumedC
		_ = consumedG
		// The input handed to zlib is a contiguous prefix. The amount consumed in
		// this call is the reduction in avail_in; both sides must agree.
		// pos tracks bytes swallowed by zlib, not bytes merely offered.
		// Reconstruct it from totals when possible is not valid across resets, so
		// track the offered chunk explicitly by comparing before/after lengths.
		// For that reason the next chunk is loaded only when both avail_in values
		// are zero. Here the old input slice length before the call is unavailable,
		// but total input offered is pos + current avail before. Save/derive it:
		// this invariant is maintained by comparing totals on every normal call.
		// Consequently use total_in when no reset has occurred; resets are rare and
		// do not move next_in. A simpler exact method is to store the pre-call
		// length in variables, which is done by recomputing below.
		diffObs(t, seed, caseno, op, "deflate", streamObs{ret: cret, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn(), totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType(), written: cwritten}, streamObs{ret: gret, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType, written: gout[goutpos-gwritten : goutpos]})
		op++
		if cret == StreamEnd || gret == StreamEnd {
			break
		}
		if finishing && cret == BufError && cs.availIn() == 0 && cs.availOut() != 0 {
			break
		}
		if cret == StreamError || gret == StreamError {
			break
		}
		// Avoid unbounded no-progress loops.
		if cret == BufError && gret == BufError && outspace == 0 && len(gs.In) == 0 && !finishing {
			continue
		}
	}
	cret = int(c.deflateEnd(cs.ptr))
	gret = gs.DeflateEnd()
	if cret != gret {
		t.Fatalf("seed %d case %d deflateEnd C=%d Go=%d", seed, caseno, cret, gret)
	}
}

func goutbufslice(b []byte, pos, n int) []byte {
	if pos+n > len(b) {
		n = len(b) - pos
	}
	if n < 0 {
		n = 0
	}
	return b[pos : pos+n : pos+n]
}

func TestDiffInflate(t *testing.T) {
	c := loadCZlib(t)
	count := 500
	if *zlibLong {
		count = 2500
	}
	for caseno := 0; caseno < count; caseno++ {
		seed := int64(920000 + caseno)
		runDiffInflateCase(t, c, seed, caseno)
	}
}

func cDeflateOneShot(c *cZlib, input, dict []byte, level, wb, memLevel, strategy int) []byte {
	inbuf := c.malloc(uintptr(max(1, len(input))))
	outcap := len(input)*2 + len(dict) + 4096
	if outcap < 8192 {
		outcap = 8192
	}
	outbuf := c.malloc(uintptr(outcap))
	st := newCStream(c)
	defer st.close()
	defer c.free(inbuf)
	defer c.free(outbuf)
	if len(input) != 0 {
		cwrite(inbuf, input)
	}
	r := c.deflateInit2(st.ptr, int32(level), 8, int32(wb), int32(memLevel), int32(strategy), c.version+"\x00", 112)
	if r != 0 {
		return nil
	}
	dbuf := uintptr(0)
	if len(dict) != 0 {
		dbuf = c.malloc(uintptr(len(dict)))
		cwrite(dbuf, dict)
		c.deflateSetDictionary(st.ptr, dbuf, uint32(len(dict)))
		defer c.free(dbuf)
	}
	st.setPtr(0, inbuf)
	st.setU32(8, uint32(len(input)))
	st.setPtr(24, outbuf)
	st.setU32(32, uint32(outcap))
	r = c.deflate(st.ptr, 4)
	n := outcap - st.availOut()
	out := append([]byte(nil), cbytes(outbuf, n)...)
	c.deflateEnd(st.ptr)
	if r != 1 {
		return nil
	}
	return out
}

func runDiffInflateCase(t *testing.T, c *cZlib, seed int64, caseno int) {
	t.Helper()
	r := rand.New(rand.NewSource(seed))
	exactRef := c.version == Version
	input := makeInput(r)
	level := []int{0, 1, 6, 9}[r.Intn(4)]
	dwb := []int{9, 12, 15, -12, -15, 25, 31}[r.Intn(7)]
	var dict []byte
	if r.Intn(4) == 0 {
		dict = make([]byte, 1+r.Intn(2000))
		r.Read(dict)
	}
	comp := cDeflateOneShot(c, input, dict, level, dwb, 8, 0)
	if comp == nil {
		return
	}
	switch r.Intn(12) {
	case 0:
		if len(comp) > 2 {
			comp = comp[:1+r.Intn(len(comp)-1)]
		}
	case 1:
		if len(comp) > 0 {
			comp = append([]byte(nil), comp...)
			comp[r.Intn(len(comp))] ^= byte(1 << r.Intn(8))
		}
	case 2:
		comp = append(append([]byte(nil), comp...), byte(r.Intn(256)), 0, 0)
	case 3:
		comp = make([]byte, 1+r.Intn(100))
		r.Read(comp)
	}
	iwbchoices := []int{dwb, 0, 15, -15, 31, 47, 32 + abs(dwb)}
	iwb := iwbchoices[r.Intn(len(iwbchoices))]
	if dwb < 0 && iwb > 0 && r.Intn(2) == 0 {
		iwb = dwb
	}

	incap := len(comp)
	cinbuf := c.malloc(uintptr(max(1, incap)))
	defer c.free(cinbuf)
	if incap != 0 {
		cwrite(cinbuf, comp)
	}
	outcap := max(8192, len(input)*2+4096)
	coutbuf := c.malloc(uintptr(outcap))
	defer c.free(coutbuf)
	cs := newCStream(c)
	defer cs.close()
	var gs Stream
	cret := int(c.inflateInit2(cs.ptr, int32(iwb), c.version+"\x00", 112))
	gret := gs.InflateInit2(iwb)
	diffObs(t, seed, caseno, 0, "inflateInit2", streamObs{ret: cret, msg: cs.msg(), adler: cs.adler()}, streamObs{ret: gret, msg: gs.Msg, adler: gs.Adler})
	if cret != 0 || gret != 0 {
		return
	}
	cs.setPtr(0, cinbuf)
	cs.setU32(8, 0)
	cs.setPtr(24, coutbuf)
	cs.setU32(32, 0)

	gout := make([]byte, outcap)
	goutpos := 0
	nextoffer := 0
	dictState := 0 // 0 undecided, 1 right, 2 wrong, 3 none
	var needDictTotalInFix uint64
	for op := 1; op < 240; op++ {
		if cs.availIn() == 0 && len(gs.In) == 0 && nextoffer < incap {
			chunk := 1 + r.Intn(2048)
			if chunk > incap-nextoffer {
				chunk = incap - nextoffer
			}
			cs.setU32(8, uint32(chunk))
			gs.In = comp[nextoffer : nextoffer+chunk]
			nextoffer += chunk
		} else if cs.availIn() != len(gs.In) {
			t.Fatalf("seed %d case %d op %d inflate internal input mismatch", seed, caseno, op)
		}
		remaining := outcap - goutpos
		outspace := []int{0, 1, 2 + r.Intn(23), 64 + r.Intn(1000), remaining}[r.Intn(5)]
		if outspace > remaining {
			outspace = remaining
		}
		cs.setU32(32, uint32(outspace))
		gs.Out = goutbufslice(gout, goutpos, outspace)
		flush := []int{NoFlush, SyncFlush, Finish, Block, Trees}[r.Intn(5)]
		cbefore := cs.availOut()
		coutptr := cs.ptrAt(24)
		cret = int(c.inflate(cs.ptr, int32(flush)))
		cafter := cs.availOut()
		cwritten := append([]byte(nil), cbytes(coutptr, cbefore-cafter)...)
		gret = gs.Inflate(flush)
		gwritten := outspace - len(gs.Out)
		goutpos += gwritten
		cobs := streamObs{ret: cret, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn() + needDictTotalInFix, totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType(), written: cwritten}
		if cret == NeedDict && gret == NeedDict && c.version != Version && cobs.totalIn != gs.TotalIn {
			// zlib v1.4 ChangeLog: "Fix inaccurate total_in after Z_NEED_DICT
			// returned". Older references leave total_in unchanged here; the Go
			// translation intentionally follows v1.4.
			needDictTotalInFix += gs.TotalIn - cobs.totalIn
			cobs.totalIn = gs.TotalIn
			acceptedNeedDictTotalIn++
		}
		gobs := streamObs{ret: gret, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType, written: gout[goutpos-gwritten : goutpos]}
		if c.version == "1.2.12" && cret == DataError && gret == DataError &&
			cobs.msg == "invalid distance too far back" && gobs.msg == cobs.msg &&
			cobs.availOut == gobs.availOut && cobs.totalOut == gobs.totalOut &&
			cobs.adler == gobs.adler && (cobs.dataType&^63) == (gobs.dataType&^63) &&
			bytes.Equal(cobs.written, gobs.written) &&
			cobs.totalIn+uint64(cobs.availIn) == gobs.totalIn+uint64(gobs.availIn) &&
			(cobs.totalIn != gobs.totalIn || cobs.dataType != gobs.dataType) {
			// zlib 1.2.12 can enter inflate_fast() with more than a byte in the
			// bit accumulator; v1.4 requires bits < 8. That changes only where
			// the input pointer/bit accumulator are split when this error is hit.
			acceptedFastInputDiffs++
			cobs.availIn = gobs.availIn
			cobs.totalIn = gobs.totalIn
			cobs.dataType = gobs.dataType
		}
		diffObs(t, seed, caseno, op, "inflate", cobs, gobs)
		if r.Intn(31) == 0 {
			cm := c.inflateMark(cs.ptr)
			gm := gs.InflateMark()
			if cm != gm {
				// zlib 1.2.12 can enter inflate_fast() with more than a byte in
				// the bit accumulator. v1.4 requires bits < 8 there (the same
				// inflate.c change as the repeated-inflatePrime() fix), which
				// changes the private back-bit count while preserving the low
				// copy-position bits. Accept only that narrow 1.2.12 difference.
				if c.version == "1.2.12" && int64(uint16(cm)) == int64(uint16(gm)) && (cm-gm)%(1<<19) == 0 {
					acceptedInflateMarkDiffs++
				} else {
					t.Fatalf("seed %d case %d op %d inflateMark C=%x Go=%x", seed, caseno, op, uint64(cm), uint64(gm))
				}
			}
		}
		if r.Intn(43) == 0 {
			cret2 := int(c.inflateSyncPoint(cs.ptr))
			gret2 := gs.InflateSyncPoint()
			if cret2 != gret2 {
				t.Fatalf("seed %d case %d op %d inflateSyncPoint C=%d Go=%d", seed, caseno, op, cret2, gret2)
			}
		}
		if exactRef && r.Intn(97) == 0 {
			nb := 1 + r.Intn(8)
			val := r.Intn(1 << uint(nb))
			cret2 := int(c.inflatePrime(cs.ptr, int32(nb), int32(val)))
			gret2 := gs.InflatePrime(nb, val)
			if cret2 != gret2 {
				t.Fatalf("seed %d case %d op %d inflatePrime C=%d Go=%d", seed, caseno, op, cret2, gret2)
			}
		}
		if r.Intn(113) == 0 {
			valid := r.Intn(2) == 1
			varg := int32(0)
			if valid {
				varg = 1
			}
			cret2 := int(c.inflateValidate(cs.ptr, varg))
			gret2 := gs.InflateValidate(valid)
			if cret2 != gret2 {
				t.Fatalf("seed %d case %d op %d inflateValidate ret C=%d Go=%d", seed, caseno, op, cret2, gret2)
			}
		}
		if exactRef && r.Intn(127) == 0 {
			cret2 := int(c.inflateReset(cs.ptr))
			gret2 := gs.InflateReset()
			diffObs(t, seed, caseno, op, "inflateReset", streamObs{ret: cret2, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn(), totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType()}, streamObs{ret: gret2, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType})
		}
		if exactRef && r.Intn(131) == 0 && len(gs.In) != 0 {
			cret2 := int(c.inflateSync(cs.ptr))
			gret2 := gs.InflateSync()
			diffObs(t, seed, caseno, op, "inflateSync", streamObs{ret: cret2, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn(), totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType()}, streamObs{ret: gret2, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType})
		}
		if cret == NeedDict && gret == NeedDict && dictState == 0 {
			choice := 1 + r.Intn(3)
			dictState = choice
			var use []byte
			if choice == 1 {
				use = dict
			} else if choice == 2 {
				use = []byte("wrong dictionary")
			} else {
				break
			}
			dbuf := c.malloc(uintptr(len(use)))
			cwrite(dbuf, use)
			cret = int(c.inflateSetDictionary(cs.ptr, dbuf, uint32(len(use))))
			c.free(dbuf)
			gret = gs.InflateSetDictionary(use)
			diffObs(t, seed, caseno, op, "inflateSetDictionary", streamObs{ret: cret, msg: cs.msg(), availIn: cs.availIn(), availOut: cs.availOut(), totalIn: cs.totalIn() + needDictTotalInFix, totalOut: cs.totalOut(), adler: cs.adler(), dataType: cs.dataType()}, streamObs{ret: gret, msg: gs.Msg, availIn: len(gs.In), availOut: len(gs.Out), totalIn: gs.TotalIn, totalOut: gs.TotalOut, adler: gs.Adler, dataType: gs.DataType})
		}
		if cret == StreamEnd || cret == DataError || cret == StreamError || gret == StreamEnd || gret == DataError || gret == StreamError {
			break
		}
		if nextoffer >= incap && len(gs.In) == 0 && cret == BufError {
			break
		}
	}
	cret = int(c.inflateEnd(cs.ptr))
	gret = gs.InflateEnd()
	if cret != gret {
		t.Fatalf("seed %d case %d inflateEnd C=%d Go=%d", seed, caseno, cret, gret)
	}
}

func legacyDeflateBound(version string, sourceLen uint64, level, windowBits, memLevel int) uint64 {
	wrap := 1
	wb := windowBits
	if wb < 0 {
		wrap = 0
		wb = -wb
	} else if wb > 15 {
		wrap = 2
		wb -= 16
	}
	if wb == 8 {
		wb = 9
	}
	wraplen := uint64(6)
	if wrap == 0 {
		wraplen = 0
	} else if wrap == 2 {
		wraplen = 18
	}
	if level == -1 {
		level = 6
	}
	hashBits := memLevel + 7
	tight := sourceLen + (sourceLen >> 12) + (sourceLen >> 14) + (sourceLen >> 25) + 13 - 6 + wraplen
	if version == "1.2.12" {
		if wb == 15 && hashBits == 15 {
			return tight
		}
		return sourceLen + ((sourceLen + 7) >> 3) + ((sourceLen + 63) >> 6) + 5 + wraplen
	}
	// zlib 1.3 through 1.3.1 use the fixed/stored conservative bounds, but do
	// not yet include the four-byte preset-dictionary header in the zlib wrapper
	// length after data or a dictionary has been seen. Fresh streams have no such
	// addition, so this is also the v1.4 value for the fresh states tested here.
	fixed := sourceLen + (sourceLen >> 3) + (sourceLen >> 8) + (sourceLen >> 9) + 4
	store := sourceLen + (sourceLen >> 5) + (sourceLen >> 7) + (sourceLen >> 11) + 7
	if wb != 15 || hashBits != 15 {
		if wb <= hashBits && level != 0 {
			return fixed + wraplen
		}
		return store + wraplen
	}
	return tight
}

func TestDiffDeflateBoundLegacy(t *testing.T) {
	c := loadCZlib(t)
	if c.version == Version {
		return
	}
	for _, wb := range []int{-15, 15, 31} {
		for _, level := range []int{0, 1, 6, 9} {
			for _, memLevel := range []int{1, 8, 9} {
				cs := newCStream(c)
				ret := c.deflateInit2(cs.ptr, int32(level), 8, int32(wb), int32(memLevel), 0, c.version+"\x00", 112)
				if ret != 0 {
					cs.close()
					continue
				}
				var gs Stream
				gs.DeflateInit2(level, Deflated, wb, memLevel, DefaultStrategy)
				for _, n := range []uint64{0, 1, 100, 27374, 82341} {
					cb := c.deflateBound(cs.ptr, n)
					want := legacyDeflateBound(c.version, n, level, wb, memLevel)
					gb := gs.DeflateBound(n)
					if cb != want {
						t.Fatalf("legacy bound model version=%s wb=%d level=%d mem=%d n=%d C=%d model=%d", c.version, wb, level, memLevel, n, cb, want)
					}
					if cb != gb {
						acceptedDeflateBoundDiffs++
					}
				}
				c.deflateEnd(cs.ptr)
				cs.close()
			}
		}
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
