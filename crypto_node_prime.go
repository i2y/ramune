package ramune

import (
	crand "crypto/rand"
	"math"
	"math/big"
	"sync"
)

// Prime generation as OpenSSL 3's BN_generate_prime_ex2 (crypto/bn/bn_prime.c)
// does it, which Node's generatePrime and Diffie-Hellman parameter
// generation call. A candidate comes from a random start moved forward past
// every number a small prime divides; for a safe prime p, also past every p
// for which a small prime divides (p-1)/2, so that p and (p-1)/2 are sieved
// together. Testing random primes until one is safe, as crypto/rand.Prime
// would have it, takes seconds for 512 bits where the sieve takes tens of
// milliseconds.

// errPrimeBitsTooSmall is OpenSSL's BN_R_BITS_TOO_SMALL.
var errPrimeBitsTooSmall = cryptoErr("error:01800076:bignum routines::bits too small", "ERR_OSSL_BN_BITS_TOO_SMALL", "bignum routines", "bits too small")

// errPrimeDivByZero is OpenSSL's BN_R_DIV_BY_ZERO, which an add of zero gives.
var errPrimeDivByZero = cryptoErr("error:01800067:bignum routines::div by zero", "ERR_OSSL_BN_DIV_BY_ZERO", "bignum routines", "div by zero")

// sievePrimes are the first 2048 primes, OpenSSL's primes table
// (crypto/bn/bn_prime.h).
var sievePrimes = sync.OnceValue(func() []uint64 {
	primes := make([]uint64, 0, 2048)
	for n := uint64(2); len(primes) < cap(primes); n++ {
		prime := true
		for _, p := range primes {
			if p*p > n {
				break
			}
			if n%p == 0 {
				prime = false
				break
			}
		}
		if prime {
			primes = append(primes, n)
		}
	}
	return primes
})

// primeTrialDivisions is how many of sievePrimes a candidate of bits bits
// is sieved with (OpenSSL's calc_trial_divisions).
func primeTrialDivisions(bits int) int {
	switch {
	case bits <= 512:
		return 64
	case bits <= 1024:
		return 128
	case bits <= 2048:
		return 384
	case bits <= 4096:
		return 1024
	}
	return 2048
}

// primeMillerRabinRounds is how many Miller-Rabin rounds a prime of bits bits
// passes before it is returned, as crypto/rand.Prime tests its primes.
// big.Int's ProbablyPrime adds a Baillie-PSW test to them.
const primeMillerRabinRounds = 20

// generateNodePrime returns a random prime of bits bits, or more with add:
// then the prime is rem modulo add, rem being 1 when it is nil (3 for a
// safe prime). With safe, (p-1)/2 is prime too.
func generateNodePrime(bits int, safe bool, add, rem *big.Int) (*big.Int, error) {
	if bits < 2 {
		return nil, errPrimeBitsTooSmall
	}
	if add == nil && safe && bits < 6 && bits != 3 {
		// The smallest safe prime, 7, has three bits, and the two below
		// six bits after it (11 and 23) do not have their two top bits
		// set, as every random start has.
		return nil, errPrimeBitsTooSmall
	}
	if add != nil && add.Sign() == 0 {
		return nil, errPrimeDivByZero
	}
	if !primeClassHasPrimes(safe, add, rem) {
		return nil, cryptoErr("invalid options.rem", "ERR_OUT_OF_RANGE", "", "")
	}
	trial := primeTrialDivisions(bits)
	mods := make([]uint64, trial)
	p := new(big.Int)
	q := new(big.Int)
	for {
		var err error
		if add == nil {
			err = probablePrime(p, bits, safe, mods)
		} else {
			err = probablePrimeWithAdd(p, bits, safe, mods, add, rem)
		}
		if err != nil {
			return nil, err
		}
		if !safe {
			if p.ProbablyPrime(primeMillerRabinRounds) {
				return p, nil
			}
			continue
		}
		// A single round on each first: most candidates whose p is prime
		// have a composite (p-1)/2, and the full tests run only on a pair
		// that passed it.
		q.Rsh(p, 1)
		if p.ProbablyPrime(0) && q.ProbablyPrime(0) && p.ProbablyPrime(primeMillerRabinRounds) && q.ProbablyPrime(primeMillerRabinRounds) {
			return p, nil
		}
	}
}

// primeAddRem reads the (hasAdd, add, hasRem, rem) arguments from a[i].
func primeAddRem(a []any, i int) (add, rem *big.Int) {
	if cryptoBool(a, i) {
		add = new(big.Int).SetBytes(cryptoBytes(a, i+1))
	}
	if cryptoBool(a, i+2) {
		rem = new(big.Int).SetBytes(cryptoBytes(a, i+3))
	}
	return add, rem
}

// primeClassHasPrimes reports whether the numbers rem modulo add can be
// primes (safe primes, with safe), as far as small primes can tell: OpenSSL
// searches such a class for ever when they cannot, and Node with it. A
// prime above add is coprime to it; with safe, (p-1)/2 must be coprime to
// it as well, so no odd prime dividing add may divide rem-1, and when 4
// divides add, p must be 3 modulo 4 for (p-1)/2 to be odd. Without add, or
// with an add of zero, which OpenSSL refuses for itself, there is nothing
// to tell.
func primeClassHasPrimes(safe bool, add, rem *big.Int) bool {
	if add == nil || add.Sign() == 0 {
		return true
	}
	r := rem
	if r == nil {
		r = big.NewInt(1)
		if safe {
			r = big.NewInt(3)
		}
	}
	g := new(big.Int)
	if g.GCD(nil, nil, add, r).Cmp(big.NewInt(1)) != 0 {
		return false
	}
	if !safe {
		return true
	}
	// No odd prime may divide gcd(add, rem-1): it is a power of two.
	g.GCD(nil, nil, add, new(big.Int).Sub(r, big.NewInt(1)))
	if g.Rsh(g, g.TrailingZeroBits()).Cmp(big.NewInt(1)) != 0 {
		return false
	}
	if add.Bit(0) == 0 && add.Bit(1) == 0 && new(big.Int).And(r, big.NewInt(3)).Int64() != 3 {
		return false
	}
	return true
}

// randomOddBits sets n to a random odd number of exactly bits bits, its top
// two bits set when topTwo is true (so that the product of two such numbers
// has twice the bits), else its top bit (OpenSSL's BN_rand with
// BN_RAND_TOP_TWO or BN_RAND_TOP_ONE, and BN_RAND_BOTTOM_ODD).
func randomOddBits(n *big.Int, bits int, topTwo bool) error {
	b := make([]byte, (bits+7)/8)
	if _, err := crand.Read(b); err != nil {
		return err
	}
	b[0] &= 0xff >> (len(b)*8 - bits)
	n.SetBytes(b)
	n.SetBit(n, bits-1, 1)
	if topTwo && bits >= 2 {
		n.SetBit(n, bits-2, 1)
	}
	n.SetBit(n, 0, 1)
	return nil
}

// smallWord is n when it fits in a word, else the largest word (OpenSSL's
// BN_get_word).
func smallWord(n *big.Int) uint64 {
	if n.BitLen() > 64 {
		return math.MaxUint64
	}
	return n.Uint64()
}

// sieveResidues sets mods[i] to n modulo the i-th sieve prime.
func sieveResidues(n *big.Int, mods []uint64) {
	primes := sievePrimes()
	r := new(big.Int)
	d := new(big.Int)
	for i := 1; i < len(mods); i++ {
		d.SetUint64(primes[i])
		mods[i] = r.Mod(n, d).Uint64()
	}
}

// sieveDelta is how far past n, in steps of step, the first candidate lies
// that no sieve prime divides (nor divides (candidate-1)/2, with safe), or
// false when it lies past maxDelta. For a candidate of at most 31 bits, a
// prime whose square exceeds it ends the sieve, so that a small prime is
// not sieved out by itself.
func sieveDelta(n *big.Int, bits int, safe bool, mods []uint64, step, maxDelta uint64) (uint64, bool) {
	primes := sievePrimes()
	word := smallWord(n)
	delta := uint64(0)
next:
	for i := 1; i < len(mods); i++ {
		if bits <= 31 && delta <= 0x7fffffff && primes[i]*primes[i] > word+delta {
			break
		}
		// A candidate that is 1 modulo a prime has (candidate-1)/2
		// divisible by it.
		r := (mods[i] + delta) % primes[i]
		if r == 0 || (safe && r == 1) {
			delta += step
			if delta > maxDelta {
				return 0, false
			}
			goto next
		}
	}
	return delta, true
}

// probablePrime sets p to a candidate of bits bits that passes the sieve
// (OpenSSL's probable_prime). A safe prime is 3 modulo 4, so its candidates
// have bit 1 set and step by 4.
func probablePrime(p *big.Int, bits int, safe bool, mods []uint64) error {
	maxDelta := math.MaxUint64 - sievePrimes()[len(mods)-1]
	step := uint64(2)
	if safe {
		step = 4
	}
	for {
		if err := randomOddBits(p, bits, true); err != nil {
			return err
		}
		if safe {
			p.SetBit(p, 1, 1)
		}
		sieveResidues(p, mods)
		delta, ok := sieveDelta(p, bits, safe, mods, step, maxDelta)
		if !ok {
			continue
		}
		p.Add(p, new(big.Int).SetUint64(delta))
		if p.BitLen() == bits {
			return nil
		}
	}
}

// probablePrimeWithAdd sets p to a candidate that is rem modulo add and
// passes the sieve (OpenSSL's probable_prime_dh). As in OpenSSL, the
// candidate can have more bits than bits.
func probablePrimeWithAdd(p *big.Int, bits int, safe bool, mods []uint64, add, rem *big.Int) error {
	step := smallWord(add)
	maxDelta := math.MaxUint64 - sievePrimes()[len(mods)-1]
	if maxDelta > math.MaxUint64-step {
		maxDelta = math.MaxUint64 - step
	}
	t := new(big.Int)
	for {
		if err := randomOddBits(p, bits, false); err != nil {
			return err
		}
		p.Sub(p, t.Mod(p, add))
		if rem == nil {
			if safe {
				p.Add(p, big.NewInt(3))
			} else {
				p.Add(p, big.NewInt(1))
			}
		} else {
			p.Add(p, rem)
		}
		least := uint64(3)
		if safe {
			least = 5
		}
		if p.BitLen() < bits || smallWord(p) < least {
			p.Add(p, add)
		}
		sieveResidues(p, mods)
		delta, ok := sieveDelta(p, bits, safe, mods, step, maxDelta)
		if !ok {
			continue
		}
		p.Add(p, new(big.Int).SetUint64(delta))
		return nil
	}
}

// dhPrimeAddRem is the residue class OpenSSL's DH parameter generation
// (dh_builtin_genparams) puts its safe primes in for generator: 23 modulo
// 24 for 2 and 59 modulo 60 for 5, which make the generator a quadratic
// residue, so that it generates the subgroup of prime order (p-1)/2; 11
// modulo 12, which every safe prime above 7 is, otherwise.
func dhPrimeAddRem(generator int) (add, rem *big.Int) {
	switch generator {
	case 2:
		return big.NewInt(24), big.NewInt(23)
	case 5:
		return big.NewInt(60), big.NewInt(59)
	}
	return big.NewInt(12), big.NewInt(11)
}

// dhMaxModulusBits is OpenSSL's OPENSSL_DH_MAX_MODULUS_BITS.
const dhMaxModulusBits = 10000

// generateDHPrime is the prime of new Diffie-Hellman parameters of bits bits
// for generator, with OpenSSL's checks in its order: the size, then the
// generator.
func generateDHPrime(bits, generator int) (*big.Int, error) {
	if bits > dhMaxModulusBits {
		return nil, cryptoErr("error:02800067:Diffie-Hellman routines::modulus too large", "ERR_OSSL_DH_MODULUS_TOO_LARGE", "Diffie-Hellman routines", "modulus too large")
	}
	if bits < 512 {
		return nil, cryptoErr("error:0280007E:Diffie-Hellman routines::modulus too small", "ERR_OSSL_DH_MODULUS_TOO_SMALL", "Diffie-Hellman routines", "modulus too small")
	}
	if generator <= 1 {
		return nil, cryptoErr("error:02800065:Diffie-Hellman routines::bad generator", "ERR_OSSL_DH_BAD_GENERATOR", "Diffie-Hellman routines", "bad generator")
	}
	add, rem := dhPrimeAddRem(generator)
	return generateNodePrime(bits, true, add, rem)
}
