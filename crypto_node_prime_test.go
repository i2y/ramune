package ramune

import (
	"errors"
	"io"
	"math/big"
	"testing"
)

// The primes have the size and form OpenSSL gives them: exactly bits bits
// with the top two set, (p-1)/2 prime for a safe prime, and the residue
// class asked for.
func TestGenerateNodePrime(t *testing.T) {
	for bits := 2; bits <= 40; bits++ {
		p, err := generateNodePrime(bits, false, nil, nil)
		if err != nil {
			t.Fatalf("%d bits: %v", bits, err)
		}
		if p.BitLen() != bits || p.Bit(bits-2) != 1 || !p.ProbablyPrime(20) {
			t.Errorf("%d bits: %v is not a prime of %d bits with its top two bits set", bits, p, bits)
		}
	}
	for bits := 3; bits <= 40; bits++ {
		if bits == 4 || bits == 5 {
			if _, err := generateNodePrime(bits, true, nil, nil); !errors.Is(err, errPrimeBitsTooSmall) {
				t.Errorf("safe prime of %d bits: %v, want bits too small", bits, err)
			}
			continue
		}
		p, err := generateNodePrime(bits, true, nil, nil)
		if err != nil {
			t.Fatalf("safe, %d bits: %v", bits, err)
		}
		q := new(big.Int).Rsh(p, 1)
		if p.BitLen() != bits || p.Bit(bits-2) != 1 || !p.ProbablyPrime(20) || !q.ProbablyPrime(20) {
			t.Errorf("safe, %d bits: %v is not a safe prime of %d bits with its top two bits set", bits, p, bits)
		}
	}
	if _, err := generateNodePrime(1, false, nil, nil); !errors.Is(err, errPrimeBitsTooSmall) {
		t.Errorf("1 bit: %v, want bits too small", err)
	}
	if _, err := generateNodePrime(8, false, new(big.Int), nil); !errors.Is(err, errPrimeDivByZero) {
		t.Errorf("an add of zero: %v, want div by zero", err)
	}
	for _, generator := range []int{2, 3, 5, 7} {
		p, err := generateDHPrime(512, generator)
		if err != nil {
			t.Fatal(err)
		}
		add, rem := dhPrimeAddRem(generator)
		q := new(big.Int).Rsh(p, 1)
		if p.BitLen() != 512 || new(big.Int).Mod(p, add).Cmp(rem) != 0 || !p.ProbablyPrime(20) || !q.ProbablyPrime(20) {
			t.Errorf("generator %d: %v is not a 512-bit safe prime that is %v modulo %v", generator, p, rem, add)
		}
	}
}

// Without primes in a residue class, OpenSSL searches it for ever; Ramune
// refuses the class.
func TestPrimeClassHasPrimes(t *testing.T) {
	n := func(v int64) *big.Int { return big.NewInt(v) }
	cases := []struct {
		safe     bool
		add, rem *big.Int
		want     bool
	}{
		{false, nil, nil, true},
		{false, n(0), nil, true},
		{false, n(24), nil, true},
		{false, n(24), n(23), true},
		{false, n(24), n(0), false},
		{false, n(24), n(9), false},
		{true, n(24), nil, false}, // the default rem, 3, shares 3 with 24
		{true, n(24), n(23), true},
		{true, n(60), n(59), true},
		{true, n(12), n(11), true},
		{true, n(12), n(1), false},
		{true, n(1), nil, true},
		{true, n(2), n(1), true},
		{true, n(4), n(1), false},
		{true, n(8), n(3), true},
		{true, n(8), n(5), false},  // (p-1)/2 is even
		{true, n(15), n(7), false}, // 3 divides (p-1)/2
		{true, n(10), n(3), true},
	}
	for _, c := range cases {
		if got := primeClassHasPrimes(c.safe, c.add, c.rem); got != c.want {
			t.Errorf("safe=%v add=%v rem=%v: %v, want %v", c.safe, c.add, c.rem, got, c.want)
		}
		if c.want || c.add == nil {
			continue
		}
		if _, err := generateNodePrime(64, c.safe, c.add, c.rem); err == nil {
			t.Errorf("safe=%v add=%v rem=%v: a prime from a class without one", c.safe, c.add, c.rem)
		}
	}
}

// generatePrime refuses such a class before it starts, as Node refuses an
// add not above rem.
func TestCryptoNodePrimeClassWithoutPrimes(t *testing.T) {
	rt, err := New(NodeCompat(), WithStdout(io.Discard), WithStderr(io.Discard))
	if err != nil {
		t.Skipf("runtime unavailable: %v", err)
	}
	defer rt.Close()
	v, err := rt.Eval(`(function() {
		const crypto = require('crypto');
		const out = [];
		for (const o of [{ add: 24n, rem: 0n }, { safe: true, add: 24n }, { safe: true, add: 8n, rem: 5n }]) {
			try { crypto.generatePrimeSync(64, o); out.push('generated'); } catch (e) { out.push(e.name + ' ' + e.code + ' ' + e.message); }
		}
		try { crypto.generatePrime(64, { add: 24n, rem: 0n }, () => {}); out.push('no throw'); } catch (e) { out.push(e.code); }
		return out.join('\n');
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	want := "RangeError ERR_OUT_OF_RANGE invalid options.rem\n" +
		"RangeError ERR_OUT_OF_RANGE invalid options.add\n" +
		"RangeError ERR_OUT_OF_RANGE invalid options.rem\n" +
		"ERR_OUT_OF_RANGE"
	if got, _ := v.GoString(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
