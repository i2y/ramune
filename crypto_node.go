package ramune

import (
	"container/list"
	crand "crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"sync"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/scrypt"
)

// crypto_node.go is the Go half of nodebinding/crypto.js. The binding's
// JavaScript classes hold their streaming objects here by id; the one-shot
// operations and key derivations run as one-shot calls or as jobs on the
// file system thread pool, which is the libuv thread pool crypto shares.

const (
	cryptoJobSync = iota
	cryptoJobAsync
	cryptoJobWebCrypto
)

type cryptoError struct {
	message string
	code    string
	library string
	reason  string
	stack   []string
	noStack bool
}

func (e *cryptoError) Error() string { return e.message }

func cryptoErr(message, code, library, reason string) *cryptoError {
	return &cryptoError{message: message, code: code, library: library, reason: reason}
}

func errRecord(err error) any {
	if err == nil {
		return nil
	}
	if e, ok := err.(*cryptoError); ok {
		stack := jsArray{}
		if len(e.stack) != 0 {
			for _, line := range e.stack {
				stack = append(stack, line)
			}
		} else if !e.noStack && (e.library != "" || e.reason != "") {
			stack = jsArray{e.message}
		}
		return jsArray{e.message, e.code, e.library, e.reason, stack}
	}
	return jsArray{err.Error(), "", "", "", jsArray{}}
}

func cryptoOK(v any) jsArray { return jsArray{true, v, nil} }
func cryptoBad(err error) jsArray {
	return jsArray{false, nil, errRecord(err)}
}

func cryptoArg(args []any, i int) any {
	if i < len(args) {
		return args[i]
	}
	return nil
}

func cryptoString(args []any, i int) string {
	s, _ := cryptoArg(args, i).(string)
	return s
}

func cryptoInt(args []any, i int) int {
	f, _ := cryptoArg(args, i).(float64)
	return int(f)
}

func cryptoBool(args []any, i int) bool {
	b, _ := cryptoArg(args, i).(bool)
	return b
}

func cryptoBytes(args []any, i int) []byte {
	switch v := cryptoArg(args, i).(type) {
	case []byte:
		return v
	case string:
		return []byte(v)
	}
	return nil
}

func cryptoOutputBytes(out []byte, encoding any) any {
	if n, ok := encoding.(float64); ok {
		switch int(n) {
		case 1:
			return hex.EncodeToString(out)
		case 2:
			return base64.StdEncoding.EncodeToString(out)
		case 3:
			return base64.RawURLEncoding.EncodeToString(out)
		case 4:
			runes := make([]rune, len(out))
			for i, b := range out {
				runes[i] = rune(b)
			}
			return string(runes)
		}
		return out
	}
	enc, _ := encoding.(string)
	switch enc {
	case "hex":
		return hex.EncodeToString(out)
	case "base64":
		return base64.StdEncoding.EncodeToString(out)
	case "base64url":
		return base64.RawURLEncoding.EncodeToString(out)
	case "latin1", "binary":
		runes := make([]rune, len(out))
		for i, b := range out {
			runes[i] = rune(b)
		}
		return string(runes)
	}
	return out
}

type cryptoStream struct {
	kind   string
	hash   *nodeHash
	cipher *nodeCipher
}

type cryptoCompletion struct {
	id     int
	err    error
	result any
}

type cryptoNodeKeyCacheEntry struct {
	key  string
	asym *nodeAsymKey
}

type cryptoNodeKeyCache struct {
	mu      sync.Mutex
	order   *list.List
	entries map[string]*list.Element
}

func newCryptoNodeKeyCache() *cryptoNodeKeyCache {
	return &cryptoNodeKeyCache{order: list.New(), entries: make(map[string]*list.Element)}
}

func (c *cryptoNodeKeyCache) key(publicDER, privateDER []byte, needPrivate bool) (*nodeAsymKey, error) {
	if needPrivate && len(privateDER) == 0 {
		return nil, keyOperationError("The key is not a private key")
	}
	privateMode := len(privateDER) != 0
	cacheKey := "p:" + string(privateDER)
	if !privateMode {
		if len(publicDER) == 0 {
			return nil, keyOperationError("The key is not a public key")
		}
		cacheKey = "s:" + string(publicDER)
	}
	c.mu.Lock()
	if elem, ok := c.entries[cacheKey]; ok {
		c.order.MoveToFront(elem)
		k := elem.Value.(*cryptoNodeKeyCacheEntry).asym
		c.mu.Unlock()
		return k, nil
	}
	c.mu.Unlock()
	var (
		k   *nodeAsymKey
		err error
	)
	if privateMode {
		k, err = parsePKCS8NodeKey(privateDER)
	} else {
		k, err = parseSPKINodeKey(publicDER)
	}
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	elem := c.order.PushFront(&cryptoNodeKeyCacheEntry{key: cacheKey, asym: k})
	c.entries[cacheKey] = elem
	for c.order.Len() > 128 {
		old := c.order.Back()
		if old == nil {
			break
		}
		delete(c.entries, old.Value.(*cryptoNodeKeyCacheEntry).key)
		c.order.Remove(old)
	}
	c.mu.Unlock()
	return k, nil
}

type cryptoNodeManager struct {
	r          *Runtime
	mu         sync.Mutex
	streams    map[int]*cryptoStream
	nextStream int
	nextJob    int
	pending    int
	done       []cryptoCompletion
	onComplete *JSFunc
	closed     bool
	keyCache   *cryptoNodeKeyCache
}

func (m *cryptoNodeManager) alloc(s *cryptoStream) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextStream++
	id := m.nextStream
	m.streams[id] = s
	return id
}

func (m *cryptoNodeManager) stream(id int, kind string) (*cryptoStream, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.streams[id]
	if s == nil || s.kind != kind {
		return nil, fmt.Errorf("invalid crypto handle")
	}
	return s, nil
}

func (m *cryptoNodeManager) free(id int) {
	m.mu.Lock()
	delete(m.streams, id)
	m.mu.Unlock()
}

// stateCount is the table size tests use to check that JavaScript's
// FinalizationRegistry released dropped streaming objects.
func (m *cryptoNodeManager) stateCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.streams)
}

type cryptoJobFunc func() (any, error)

func (m *cryptoNodeManager) runJob(jobID int, fn cryptoJobFunc) (any, error) {
	if jobID == cryptoJobSync {
		v, err := fn()
		return cryptoOK(jsArray{errRecord(err), v}), nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, fmt.Errorf("runtime closed")
	}
	m.nextJob++
	id := m.nextJob
	m.pending++
	m.mu.Unlock()
	w := &fsWork{
		id: id,
		run: func() (result, record any) {
			v, err := fn()
			return v, err
		},
		complete: func(_ *fsWork, result, record any) {
			err, _ := record.(error)
			m.completeJob(id, result, err)
		},
	}
	fsSubmit(w)
	return float64(id), nil
}

func (m *cryptoNodeManager) completeJob(id int, result any, err error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.done = append(m.done, cryptoCompletion{id: id, err: err, result: result})
	m.mu.Unlock()
	m.r.Wake()
}

func (m *cryptoNodeManager) ProcessEvents(r *Runtime) {
	m.mu.Lock()
	done := m.done
	m.done = nil
	onComplete := m.onComplete
	m.mu.Unlock()
	for _, c := range done {
		if onComplete != nil {
			_, _ = onComplete.callLocked(float64(c.id), errRecord(c.err), c.result)
		}
		m.mu.Lock()
		m.pending--
		m.mu.Unlock()
	}
}

func (m *cryptoNodeManager) HasActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pending > 0
}

func (m *cryptoNodeManager) Close() {
	m.mu.Lock()
	m.closed = true
	m.streams = map[int]*cryptoStream{}
	m.done = nil
	onComplete := m.onComplete
	m.onComplete = nil
	m.mu.Unlock()
	if onComplete != nil {
		_ = onComplete.Close()
	}
}

var cryptoNodeNumericOps = []string{"", "hashValid", "hashNew", "hashCopy", "hashUpdate", "hashDigest", "hashOneShot", "hmacNew", "hmacOneShot", "hashID"}

func (r *Runtime) installCryptoNodeLocked() error {
	m := &cryptoNodeManager{r: r, streams: map[int]*cryptoStream{}, keyCache: newCryptoNodeKeyCache()}
	r.cryptoNodeMgr = m
	r.customTickMgrs = append(r.customTickMgrs, m)
	return r.registerFuncLocked("__go_crypto_node", func(args []any) (any, error) {
		op := cryptoString(args, 0)
		if n, ok := cryptoArg(args, 0).(float64); ok {
			// Hot operations cross as small integers; converting a JS string
			// for every call costs more than the dispatch itself.
			i := int(n)
			if i > 0 && i < len(cryptoNodeNumericOps) {
				op = cryptoNodeNumericOps[i]
			}
		}
		a := args[1:]
		return m.call(op, a)
	})
}

func (m *cryptoNodeManager) call(op string, a []any) (any, error) {
	switch op {
	case "onComplete":
		fn, _ := cryptoArg(a, 0).(*JSFunc)
		m.mu.Lock()
		old := m.onComplete
		m.onComplete = fn
		m.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		return nil, nil
	case "free":
		m.free(cryptoInt(a, 0))
		return nil, nil
	case "hashValid":
		_, _, _, err := cryptoHashFactory(cryptoString(a, 0))
		return cryptoOK(err == nil), nil
	case "hashID":
		return float64(cryptoDigestID(cryptoString(a, 0))), nil
	case "hashNew":
		h, err := newNodeHash(cryptoDigestArg(cryptoArg(a, 0)), cryptoInt(a, 1))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(float64(m.alloc(&cryptoStream{kind: "hash", hash: h}))), nil
	case "hashCopy":
		s, err := m.stream(cryptoInt(a, 0), "hash")
		if err != nil {
			return cryptoBad(err), nil
		}
		h, err := s.hash.copy()
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(float64(m.alloc(&cryptoStream{kind: "hash", hash: h}))), nil
	case "hashUpdate":
		s, err := m.stream(cryptoInt(a, 0), "hash")
		if err != nil {
			return cryptoBad(err), nil
		}
		err = s.hash.update(cryptoBytes(a, 1))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(true), nil
	case "hashDigest":
		id := cryptoInt(a, 0)
		s, err := m.stream(id, "hash")
		if err != nil {
			return cryptoBad(err), nil
		}
		out, err := s.hash.digest()
		m.free(id)
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOutputBytes(out, cryptoArg(a, 1)), nil
	case "hashOneShot":
		out, err := cryptoOneShotHash(cryptoDigestArg(cryptoArg(a, 0)), cryptoBytes(a, 1), cryptoInt(a, 2))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOutputBytes(out, cryptoArg(a, 3)), nil
	case "hmacNew":
		h, err := newNodeHmac(cryptoDigestArg(cryptoArg(a, 0)), cryptoBytes(a, 1))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(float64(m.alloc(&cryptoStream{kind: "hash", hash: h}))), nil
	case "hmacOneShot":
		out, err := cryptoOneShotHmac(cryptoDigestArg(cryptoArg(a, 0)), cryptoBytes(a, 1), cryptoBytes(a, 2))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOutputBytes(out, cryptoArg(a, 3)), nil
	case "randomBytes":
		out := make([]byte, cryptoInt(a, 0))
		if _, err := crand.Read(out); err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(out), nil
	case "randomBytesJob":
		return m.runJob(cryptoInt(a, 0), func() (any, error) {
			out := make([]byte, cryptoInt(a, 1))
			_, err := crand.Read(out)
			return out, err
		})
	case "primeJob":
		bits, safe, add, rem := cryptoInt(a, 1), cryptoBool(a, 2), cryptoBytes(a, 3), cryptoBytes(a, 4)
		return m.runJob(cryptoInt(a, 0), func() (any, error) {
			return cryptoGeneratePrime(bits, safe, add, rem)
		})
	case "checkPrimeJob":
		candidate := new(big.Int).SetBytes(cryptoBytes(a, 1))
		checks := cryptoInt(a, 2)
		return m.runJob(cryptoInt(a, 0), func() (any, error) {
			if checks == 0 {
				checks = 32
			}
			return candidate.ProbablyPrime(checks), nil
		})
	case "pbkdf2Job":
		mode, pass, salt, iterations, keylen, digest := cryptoInt(a, 0), cryptoBytes(a, 1), cryptoBytes(a, 2), cryptoInt(a, 3), cryptoInt(a, 4), cryptoString(a, 5)
		return m.runJob(mode, func() (any, error) { return cryptoPBKDF2(pass, salt, iterations, keylen, digest) })
	case "scryptJob":
		mode, pass, salt, n, r, p, maxmem, keylen := cryptoInt(a, 0), cryptoBytes(a, 1), cryptoBytes(a, 2), cryptoInt(a, 3), cryptoInt(a, 4), cryptoInt(a, 5), cryptoInt(a, 6), cryptoInt(a, 7)
		return m.runJob(mode, func() (any, error) { return cryptoScrypt(pass, salt, n, r, p, maxmem, keylen) })
	case "hkdfJob":
		mode, digest, key, salt, info, length := cryptoInt(a, 0), cryptoString(a, 1), cryptoBytes(a, 2), cryptoBytes(a, 3), cryptoBytes(a, 4), cryptoInt(a, 5)
		return m.runJob(mode, func() (any, error) { return cryptoHKDF(digest, key, salt, info, length) })
	case "argon2Job":
		mode, alg, msg, nonce, parallelism, taglen, memory, passes, secret, associated := cryptoInt(a, 0), cryptoInt(a, 1), cryptoBytes(a, 2), cryptoBytes(a, 3), cryptoInt(a, 4), cryptoInt(a, 5), cryptoInt(a, 6), cryptoInt(a, 7), cryptoBytes(a, 8), cryptoBytes(a, 9)
		return m.runJob(mode, func() (any, error) {
			return cryptoArgon2(alg, msg, nonce, parallelism, taglen, memory, passes, secret, associated)
		})
	case "timingSafeEqual":
		x, y := cryptoBytes(a, 0), cryptoBytes(a, 1)
		if len(x) != len(y) {
			return cryptoBad(cryptoErr("Input buffers must have the same byte length", "ERR_CRYPTO_TIMING_SAFE_EQUAL_LENGTH", "", "")), nil
		}
		return cryptoOK(subtle.ConstantTimeCompare(x, y) == 1), nil
	case "cipherNew":
		c, err := newNodeCipher(cryptoString(a, 0), cryptoBool(a, 1), cryptoBytes(a, 2), cryptoBytes(a, 3), cryptoInt(a, 4), cryptoBool(a, 5))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(float64(m.alloc(&cryptoStream{kind: "cipher", cipher: c}))), nil
	case "cipherUpdate":
		s, err := m.stream(cryptoInt(a, 0), "cipher")
		if err != nil {
			return cryptoBad(err), nil
		}
		out, err := s.cipher.update(cryptoBytes(a, 1))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(out), nil
	case "cipherFinal":
		id := cryptoInt(a, 0)
		s, err := m.stream(id, "cipher")
		if err != nil {
			return cryptoBad(err), nil
		}
		out, err := s.cipher.final()
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(out), nil
	case "cipherSetAAD":
		s, err := m.stream(cryptoInt(a, 0), "cipher")
		if err != nil {
			return cryptoBad(err), nil
		}
		ok, err := s.cipher.setAAD(cryptoBytes(a, 1), cryptoInt(a, 2))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(ok), nil
	case "cipherSetAuthTag":
		s, err := m.stream(cryptoInt(a, 0), "cipher")
		if err != nil {
			return cryptoBad(err), nil
		}
		ok, err := s.cipher.setAuthTag(cryptoBytes(a, 1))
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(ok), nil
	case "cipherGetAuthTag":
		s, err := m.stream(cryptoInt(a, 0), "cipher")
		if err != nil {
			return cryptoBad(err), nil
		}
		tag, ok := s.cipher.getAuthTag()
		if !ok {
			return cryptoOK(nil), nil
		}
		return cryptoOK(tag), nil
	case "cipherSetAutoPadding":
		s, err := m.stream(cryptoInt(a, 0), "cipher")
		if err != nil {
			return cryptoBad(err), nil
		}
		s.cipher.autoPadding = cryptoBool(a, 1)
		return cryptoOK(true), nil
	case "keyImport":
		return cryptoKeyImportNative(a)
	case "keyExport":
		return m.cryptoKeyExportNative(a)
	case "keyExportJWK":
		return m.cryptoKeyExportJWKNative(a)
	case "keyDetails":
		return m.cryptoKeyDetailsNative(a)
	case "keyEquals":
		return cryptoKeyEqualsNative(a)
	case "keyRaw":
		return m.cryptoKeyRawNative(a)
	case "keyPublic":
		return m.cryptoKeyPublicNative(a)
	case "rsaKeyGenJob":
		return m.cryptoKeyGenJobNative("rsa", a)
	case "dsaKeyGenJob":
		return m.cryptoKeyGenJobNative("dsa", a)
	case "ecKeyGenJob":
		return m.cryptoKeyGenJobNative("ec", a)
	case "namedKeyGenJob":
		return m.cryptoKeyGenJobNative("named", a)
	case "dhKeyGenJob":
		return m.cryptoKeyGenJobNative("dh", a)
	case "secretKeyGenJob":
		return m.cryptoKeyGenJobNative("secret", a)
	case "signJob":
		return m.cryptoSignJobNative(a)
	case "signOnce":
		return m.cryptoSignOnceNative(a)
	case "rsaCrypt":
		return m.nodeRSACryptNative(a)
	case "dhGroupPrime":
		p := nodeDHGroupPrime(cryptoString(a, 0))
		if len(p) == 0 {
			return cryptoBad(cryptoErr("Unknown DH group", "ERR_CRYPTO_UNKNOWN_DH_GROUP", "", "")), nil
		}
		return cryptoOK(p), nil
	case "dhNewPrime":
		out, err := cryptoGeneratePrime(cryptoInt(a, 0), true, nil, nil)
		if err != nil {
			return cryptoBad(err), nil
		}
		return cryptoOK(out), nil
	case "dhPublicKey":
		return cryptoDHPublicNative(a)
	case "dhGenerateKeys":
		return cryptoDHGenerateNative(a)
	case "dhComputeSecret":
		return cryptoDHComputeNative(a)
	case "dhCheck":
		return cryptoDHCheckNative(a)
	case "ecdhGenerateKeys":
		return cryptoECDHGenerateNative(a)
	case "ecdhPublic":
		return cryptoECDHPublicNative(a)
	case "ecdhComputeSecret":
		return cryptoECDHComputeNative(a)
	case "ecdhConvertKey":
		return cryptoECDHConvertNative(a)
	case "dhBitsJob":
		return m.cryptoDHBitsJobNative(a)
	case "cipherInfo":
		return cryptoOK(cryptoCipherInfo(cryptoString(a, 0))), nil
	case "lists":
		return cryptoOK(jsArray{cryptoHashesList(), cryptoCiphersList(), cryptoCurvesList(), cryptoMacsList()}), nil
	case "stateCount":
		return cryptoOK(float64(m.stateCount())), nil
	}
	return nil, fmt.Errorf("unknown crypto operation %q", op)
}

func cryptoGeneratePrime(bits int, safe bool, add, rem []byte) ([]byte, error) {
	if bits < 1 {
		return nil, fmt.Errorf("invalid prime size")
	}
	var mod, residue *big.Int
	if len(add) != 0 {
		mod = new(big.Int).SetBytes(add)
		residue = new(big.Int).SetBytes(rem)
		if mod.Sign() == 0 {
			return nil, fmt.Errorf("invalid prime addition")
		}
	}
	size := (bits + 7) / 8
	for attempts := 0; attempts < 100000; attempts++ {
		p, err := crand.Prime(crand.Reader, bits)
		if err != nil {
			return nil, err
		}
		if p.BitLen() != bits {
			continue
		}
		if safe && !new(big.Int).Rsh(new(big.Int).Sub(p, big.NewInt(1)), 1).ProbablyPrime(32) {
			continue
		}
		if mod != nil && new(big.Int).Mod(p, mod).Cmp(residue) != 0 {
			continue
		}
		out := p.Bytes()
		if len(out) < size {
			out = append(make([]byte, size-len(out)), out...)
		}
		return out, nil
	}
	return nil, fmt.Errorf("prime generation failed")
}

func cryptoScrypt(password, salt []byte, n, r, p, maxmem, keylen int) ([]byte, error) {
	if n < 2 || n&(n-1) != 0 {
		return nil, cryptoErr("Invalid scrypt parameter", "ERR_CRYPTO_INVALID_SCRYPT_PARAMS", "", "")
	}
	if r < 1 || p < 1 || uint64(r)*uint64(p) >= 1<<30 {
		return nil, cryptoErr("Invalid scrypt parameter", "ERR_CRYPTO_INVALID_SCRYPT_PARAMS", "", "")
	}
	mem := uint64(128) * uint64(r) * (uint64(n) + uint64(p) + 2)
	if maxmem > 0 && mem > uint64(maxmem) {
		return nil, cryptoErr("Invalid scrypt params: error:030000AC:digital envelope routines::memory limit exceeded", "ERR_CRYPTO_INVALID_SCRYPT_PARAMS", "", "")
	}
	return scrypt.Key(password, salt, n, r, p, keylen)
}

func cryptoArgon2(alg int, message, nonce []byte, parallelism, taglen, memory, passes int, secret, associated []byte) ([]byte, error) {
	// The pure-Go argon2 package implements the password form: no secret or
	// associated data inputs. Node exposes them for OpenSSL's EVP_KDF; they
	// fail plainly rather than deriving a different value.
	if len(secret) != 0 || len(associated) != 0 {
		return nil, cryptoErr("argon2 secret and associatedData are not implemented", "ERR_CRYPTO_ARGON2_NOT_SUPPORTED", "", "")
	}
	switch alg {
	case 1:
		return nil, cryptoErr("argon2d is not supported by golang.org/x/crypto/argon2", "ERR_CRYPTO_ARGON2_NOT_SUPPORTED", "", "")
	case 2:
		return argon2.Key(message, nonce, uint32(passes), uint32(memory), uint8(parallelism), uint32(taglen)), nil
	case 3:
		return argon2.IDKey(message, nonce, uint32(passes), uint32(memory), uint8(parallelism), uint32(taglen)), nil
	}
	return nil, cryptoErr("invalid argon2 type", "ERR_CRYPTO_ARGON2_NOT_SUPPORTED", "", "")
}
