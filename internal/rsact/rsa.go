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

package rsact

import (
	"bytes"
	"errors"

	"github.com/i2y/ramune/internal/bigmod"
)

// PublicKey is the public half of an RSA key. It is a port of the subset of
// Go 1.27.4's crypto/internal/fips140/rsa used by Ramune.
type PublicKey struct {
	N *bigmod.Modulus
	E int
}

// Size returns the modulus size in bytes.
func (pub *PublicKey) Size() int {
	return (pub.N.BitLen() + 7) / 8
}

type PrivateKey struct {
	pub  PublicKey
	d    *bigmod.Nat
	p, q *bigmod.Modulus
	dP   []byte
	dQ   []byte
	qInv *bigmod.Nat
}

func (priv *PrivateKey) PublicKey() *PublicKey {
	return &priv.pub
}

// NewPrivateKey creates a constant-time RSA private key from big-endian
// parameters. P and Q may be nil for a multi-prime key, in which case the
// operation uses d modulo N instead of the two-prime CRT path.
func NewPrivateKey(N []byte, e int, d, P, Q, dP, dQ, qInv []byte) (*PrivateKey, error) {
	n, err := bigmod.NewModulus(N)
	if err != nil {
		return nil, err
	}
	if n.Nat().IsOdd() == 0 {
		return nil, errors.New("crypto/rsa: public modulus is even")
	}
	dN, err := bigmod.NewNat().SetBytes(d, n)
	if err != nil {
		return nil, err
	}
	pk := &PrivateKey{pub: PublicKey{N: n, E: e}, d: dN}
	if len(P) == 0 || len(Q) == 0 {
		return pk, nil
	}
	p, err := bigmod.NewModulus(P)
	if err != nil {
		return nil, err
	}
	if p.Nat().IsOdd() == 0 {
		return nil, errors.New("crypto/rsa: p is even")
	}
	q, err := bigmod.NewModulus(Q)
	if err != nil {
		return nil, err
	}
	if q.Nat().IsOdd() == 0 {
		return nil, errors.New("crypto/rsa: q is even")
	}
	qInvNat, err := bigmod.NewNat().SetBytes(qInv, p)
	if err != nil {
		return nil, err
	}
	pk.p, pk.q = p, q
	pk.dP = bytes.Clone(dP)
	pk.dQ = bytes.Clone(dQ)
	pk.qInv = qInvNat
	return pk, nil
}

func checkPublicKey(pub *PublicKey) error {
	if pub.N == nil {
		return errors.New("crypto/rsa: missing public modulus")
	}
	if pub.N.Nat().IsOdd() == 0 {
		return errors.New("crypto/rsa: public modulus is even")
	}
	if pub.E < 2 {
		return errors.New("crypto/rsa: public exponent too small or negative")
	}
	if pub.E > 1<<31-1 {
		return errors.New("crypto/rsa: public exponent too large")
	}
	return nil
}

func NewPublicKey(N []byte, e int) (*PublicKey, error) {
	n, err := bigmod.NewModulus(N)
	if err != nil {
		return nil, err
	}
	pub := &PublicKey{N: n, E: e}
	if err := checkPublicKey(pub); err != nil {
		return nil, err
	}
	return pub, nil
}

// Encrypt performs the RSA public key operation.
func Encrypt(pub *PublicKey, plaintext []byte) ([]byte, error) {
	m, err := bigmod.NewNat().SetBytes(plaintext, pub.N)
	if err != nil {
		return nil, err
	}
	return bigmod.NewNat().ExpShortVarTime(m, uint(pub.E), pub.N).Bytes(pub.N), nil
}

var ErrDecryption = errors.New("crypto/rsa: decryption error")

// DecryptWithCheck performs the RSA private key operation and checks the
// result to defend against errors in the CRT computation.
func DecryptWithCheck(priv *PrivateKey, ciphertext []byte) ([]byte, error) {
	return decrypt(priv, ciphertext, true)
}

// decrypt is Go 1.27.4's crypto/internal/fips140/rsa decrypt, without the
// FIPS-only bookkeeping. If check is true, m^e is calculated and compared
// with ciphertext.
func decrypt(priv *PrivateKey, ciphertext []byte, check bool) ([]byte, error) {
	var m *bigmod.Nat
	N, E := priv.pub.N, priv.pub.E

	c, err := bigmod.NewNat().SetBytes(ciphertext, N)
	if err != nil {
		return nil, ErrDecryption
	}

	if priv.dP == nil {
		m = bigmod.NewNat().Exp(c, priv.d.Bytes(N), N)
	} else {
		P, Q := priv.p, priv.q
		t0 := bigmod.NewNat()
		// m = c ^ Dp mod p
		m = bigmod.NewNat().Exp(t0.Mod(c, P), priv.dP, P)
		// m2 = c ^ Dq mod q
		m2 := bigmod.NewNat().Exp(t0.Mod(c, Q), priv.dQ, Q)
		// m = m - m2 mod p
		m.Sub(t0.Mod(m2, P), P)
		// m = m * Qinv mod p
		m.Mul(priv.qInv, P)
		// m = m * q mod N
		m.ExpandFor(N).Mul(t0.Mod(Q.Nat(), N), N)
		// m = m + m2 mod N
		m.Add(m2.ExpandFor(N), N)
	}

	if check {
		c1 := bigmod.NewNat().ExpShortVarTime(m, uint(E), N)
		if c1.Equal(c) != 1 {
			return nil, ErrDecryption
		}
	}

	return m.Bytes(N), nil
}
