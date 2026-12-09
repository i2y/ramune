// Copyright 2024 The Go Authors. All rights reserved.
//
// Copyright 2009 The Go Authors.
//
// Redistribution and use in source and binary forms, with or without
// modification, are permitted provided that the following conditions are
// met:
//
//    * Redistributions of source code must retain the above copyright
// notice, this list of conditions and the following disclaimer.
//    * Redistributions in binary form must reproduce the above
// copyright notice, this list of conditions and the following disclaimer
// in the documentation and/or other materials provided with the
// distribution.
//    * Neither the name of Google LLC nor the names of its
// contributors may be used to endorse or promote products derived from
// this software without specific prior written permission.
//
// THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
// "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
// LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
// A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
// OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
// SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
// LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
// DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
// THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
// (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
// OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.

// This file ports Go 1.27.4's crypto/internal/fips140/rsa/keygen_test.go.

package rsact

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/i2y/ramune/internal/bigmod"
	"math/big"
	"os"
	"strings"
	"testing"
)

func TestMillerRabin(t *testing.T) {
	f, err := os.Open("testdata/miller_rabin_tests.txt")
	if err != nil {
		t.Fatal(err)
	}

	var expected bool
	var W, B string
	var lineNum int
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		lineNum++
		line := scanner.Text()
		if len(line) == 0 || line[0] == '#' {
			continue
		}

		k, v, _ := strings.Cut(line, " = ")
		switch k {
		case "Result":
			switch v {
			case "Composite":
				expected = millerRabinCOMPOSITE
			case "PossiblyPrime":
				expected = millerRabinPOSSIBLYPRIME
			default:
				t.Fatalf("unknown result %q on line %d", v, lineNum)
			}
		case "W":
			W = v
		case "B":
			B = v

			t.Run(fmt.Sprintf("line %d", lineNum), func(t *testing.T) {
				if len(W)%2 != 0 {
					W = "0" + W
				}
				for len(B) < len(W) {
					B = "0" + B
				}

				// Our Miller-Rabin assumes candidates are 3 mod 4.
				w := decodeHex(t, W)
				if len(w) == 0 || w[len(w)-1]%4 != 3 {
					t.Skip("skipping test with W not congruent to 3 mod 4")
				}

				mr, err := millerRabinSetup(w)
				if err != nil {
					t.Logf("W = %s", W)
					t.Logf("B = %s", B)
					t.Fatalf("failed to set up Miller-Rabin test: %v", err)
				}

				result, err := millerRabinIteration(mr, decodeHex(t, B))
				if err != nil {
					t.Logf("W = %s", W)
					t.Logf("B = %s", B)
					t.Fatalf("failed to run Miller-Rabin test: %v", err)
				}

				if result != expected {
					t.Logf("W = %s", W)
					t.Logf("B = %s", B)
					t.Fatalf("unexpected result: got %v, want %v", result, expected)
				}
			})
		default:
			t.Fatalf("unknown key %q on line %d", k, lineNum)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestTotient(t *testing.T) {
	f, err := os.Open("testdata/gcd_lcm_tests.txt")
	if err != nil {
		t.Fatal(err)
	}

	var GCD, A, B, LCM string
	var lineNum int
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		lineNum++
		line := scanner.Text()
		if len(line) == 0 || line[0] == '#' {
			continue
		}

		k, v, _ := strings.Cut(line, " = ")
		switch k {
		case "GCD":
			GCD = v
		case "A":
			A = v
		case "B":
			B = v
		case "LCM":
			LCM = v

			t.Run(fmt.Sprintf("line %d", lineNum), func(t *testing.T) {
				if A == "0" || B == "0" {
					t.Skip("skipping test with zero input")
				}
				if LCM == "1" {
					t.Skip("skipping test with LCM=1")
				}

				p, _ := bigmod.NewModulus(addOne(decodeHex(t, A)))
				a, _ := bigmod.NewNat().SetBytes(decodeHex(t, A), p)
				q, _ := bigmod.NewModulus(addOne(decodeHex(t, B)))
				b, _ := bigmod.NewNat().SetBytes(decodeHex(t, B), q)

				gcd, err := bigmod.NewNat().GCDVarTime(a, b)
				// GCD doesn't work if a and b are both even, but LCM handles it.
				if err == nil {
					if got := strings.TrimLeft(hex.EncodeToString(gcd.Bytes(p)), "0"); got != GCD {
						t.Fatalf("unexpected GCD: got %s, want %s", got, GCD)
					}
				}

				// a and b must be even and a/2 and b/2 must be odd for totient to work.
				if a.Bits()[0]%4 != 2 || b.Bits()[0]%4 != 2 {
					t.Skip("skipping test with invalid input for totient")
				}

				lcm, err := totient(p, q)
				if new(big.Int).SetBytes(decodeHex(t, GCD)).BitLen() > 32 {
					if err != errDivisorTooLarge {
						t.Fatalf("expected divisor too large error, got %v", err)
					}
					t.Skip("GCD too large")
				}
				if err != nil {
					t.Fatalf("failed to calculate totient: %v", err)
				}
				if got := strings.TrimLeft(hex.EncodeToString(lcm.Nat().Bytes(lcm)), "0"); got != LCM {
					t.Fatalf("unexpected LCM: got %s, want %s", got, LCM)
				}
			})
		default:
			t.Fatalf("unknown key %q on line %d", k, lineNum)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}

func addOne(b []byte) []byte {
	x := new(big.Int).SetBytes(b)
	x.Add(x, big.NewInt(1))
	return x.Bytes()
}

func decodeHex(t *testing.T, s string) []byte {
	t.Helper()
	if len(s)%2 != 0 {
		s = "0" + s
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("failed to decode hex %q: %v", s, err)
	}
	return b
}

func TestGenerateKeySmall(t *testing.T) {
	for _, bits := range []int{512, 513} {
		k, err := GenerateKey(rand.Reader, bits)
		if err != nil {
			t.Fatalf("GenerateKey(%d): %v", bits, err)
		}
		n, e, d, p, q, dP, dQ, qInv := k.Export()
		if len(n) != (bits+7)/8 || e != 65537 || len(d) == 0 || len(p) == 0 || len(q) == 0 || len(dP) == 0 || len(dQ) == 0 || len(qInv) == 0 {
			t.Errorf("GenerateKey(%d) exported malformed key", bits)
		}
		digest := make([]byte, 32)
		sig, err := SignPSS(rand.Reader, k, sha256.New(), digest, 0)
		if err != nil {
			t.Fatalf("SignPSS with %d-bit key: %v", bits, err)
		}
		if err := VerifyPSSWithSaltLength(k.PublicKey(), sha256.New(), digest, sig, 0); err != nil {
			t.Errorf("VerifyPSSWithSaltLength with %d-bit key: %v", bits, err)
		}
	}
}
