package ramune

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"strings"

	"golang.org/x/crypto/chacha20"
)

type cipherSpec struct {
	name      string
	mode      string
	modeLabel string
	keyLen    int
	ivLen     int
	blockSize int
	nid       int
	aead      bool
	stream    bool
	wrap      bool
	des       bool
}

func canonicalCipherName(name string) string {
	n := strings.ToLower(strings.ReplaceAll(name, "_", "-"))
	switch n {
	case "aes128":
		return "aes-128-cbc"
	case "aes192":
		return "aes-192-cbc"
	case "aes256":
		return "aes-256-cbc"
	case "des3":
		return "des-ede3-cbc"
	case "aes128-wrap", "id-aes128-wrap":
		return "aes-128-wrap"
	case "aes192-wrap", "id-aes192-wrap":
		return "aes-192-wrap"
	case "aes256-wrap", "id-aes256-wrap":
		return "aes-256-wrap"
	case "id-aes128-gcm":
		return "aes-128-gcm"
	case "id-aes192-gcm":
		return "aes-192-gcm"
	case "id-aes256-gcm":
		return "aes-256-gcm"
	case "id-aes128-ccm":
		return "aes-128-ccm"
	case "id-aes192-ccm":
		return "aes-192-ccm"
	case "id-aes256-ccm":
		return "aes-256-ccm"
	case "des-ede":
		return "des-ede-cbc"
	case "des-ede3":
		return "des-ede3-cbc"
	}
	return n
}

func cryptoCipherSpec(name string) (cipherSpec, error) {
	n := canonicalCipherName(name)
	var keybits int
	var rest string
	for _, p := range []struct {
		prefix string
		bits   int
	}{{"aes-128-", 128}, {"aes-192-", 192}, {"aes-256-", 256}} {
		if strings.HasPrefix(n, p.prefix) {
			keybits = p.bits
			rest = strings.TrimPrefix(n, p.prefix)
			break
		}
	}
	if keybits != 0 {
		nid := func(kind string) int {
			table := map[string][3]int{
				"ecb":  {418, 422, 426},
				"cbc":  {419, 423, 427},
				"ofb":  {420, 424, 428},
				"cfb":  {421, 425, 429},
				"cfb1": {650, 651, 652},
				"cfb8": {653, 654, 655},
				"wrap": {788, 789, 790},
				"gcm":  {895, 898, 901},
				"ccm":  {896, 899, 902},
				"ctr":  {904, 905, 906},
				"xts":  {913, 0, 914},
				"ocb":  {958, 959, 960},
			}
			row, ok := table[kind]
			if !ok {
				return 0
			}
			return row[(keybits-128)/64]
		}
		objectName := n
		switch rest {
		case "gcm", "ccm", "wrap":
			objectName = fmt.Sprintf("id-aes%d-%s", keybits, rest)
		}
		mkmode := func(mode, label string, blockSize int) cipherSpec {
			return cipherSpec{name: objectName, mode: mode, modeLabel: label, keyLen: keybits / 8, ivLen: 16, blockSize: blockSize, nid: nid(rest)}
		}
		switch rest {
		case "cbc":
			return mkmode("cbc", "cbc", 16), nil
		case "ecb":
			s := mkmode("ecb", "ecb", 16)
			s.ivLen = 0
			return s, nil
		case "ctr":
			s := mkmode("ctr", "ctr", 1)
			s.stream = true
			return s, nil
		case "cfb":
			s := mkmode("cfb", "cfb", 1)
			s.stream = true
			return s, nil
		case "cfb1":
			s := mkmode("cfb1", "cfb", 1)
			s.stream = true
			return s, nil
		case "cfb8":
			s := mkmode("cfb8", "cfb", 1)
			s.stream = true
			return s, nil
		case "ofb":
			s := mkmode("ofb", "ofb", 1)
			s.stream = true
			return s, nil
		case "gcm":
			s := mkmode("gcm", "gcm", 1)
			s.ivLen = 12
			s.aead = true
			return s, nil
		case "ccm":
			s := mkmode("ccm", "ccm", 1)
			s.ivLen = 12
			s.aead = true
			return s, nil
		case "ocb":
			s := mkmode("ocb", "ocb", 16)
			s.ivLen = 12
			s.aead = true
			return s, nil
		case "xts":
			s := mkmode("xts", "xts", 1)
			s.keyLen *= 2
			s.stream = true
			return s, nil
		case "wrap":
			s := mkmode("wrap", "wrap", 8)
			s.ivLen = 8
			s.wrap = true
			return s, nil
		}
	}
	if n == "chacha20" {
		return cipherSpec{name: n, mode: "stream", keyLen: 32, ivLen: 16, blockSize: -1, stream: true, nid: 1019}, nil
	}
	if n == "chacha20-poly1305" {
		return cipherSpec{name: n, mode: "aead", modeLabel: "stream", keyLen: 32, ivLen: 12, blockSize: -1, aead: true, nid: 1018}, nil
	}
	for _, triple := range []struct {
		prefix string
		bits   int
		short  string
		nids   map[string]int
	}{
		{"des-ede3-", 24, "des-ede3", map[string]int{"ecb": 33, "cbc": 44, "cfb": 61, "ofb": 63}},
		{"des-ede-", 16, "des-ede", map[string]int{"ecb": 32, "cbc": 43, "cfb": 60, "ofb": 62}},
	} {
		if strings.HasPrefix(n, triple.prefix) {
			mode := strings.TrimPrefix(n, triple.prefix)
			if mode != "cbc" && mode != "ecb" && mode != "cfb" && mode != "ofb" {
				break
			}
			name := n
			if mode == "ecb" {
				name = triple.short
			}
			blockSize := 8
			if mode == "cfb" || mode == "ofb" {
				blockSize = 1
			}
			s := cipherSpec{name: name, mode: mode, keyLen: triple.bits, ivLen: 8, blockSize: blockSize, nid: triple.nids[mode], des: true}
			if mode == "ecb" {
				s.ivLen = 0
			}
			if mode == "cfb" || mode == "ofb" {
				s.stream = true
			}
			return s, nil
		}
	}
	return cipherSpec{}, cryptoErr("Unknown cipher", "ERR_CRYPTO_UNKNOWN_CIPHER", "", "")
}

func cryptoCipherInfo(name string) any {
	s, err := cryptoCipherSpec(name)
	if err != nil {
		return nil
	}
	modeLabel := s.modeLabel
	if modeLabel == "" {
		modeLabel = s.mode
	}
	m := map[string]any{
		"mode":      modeLabel,
		"name":      s.name,
		"nid":       float64(s.nid),
		"keyLength": float64(s.keyLen),
	}
	if s.blockSize > 0 {
		m["blockSize"] = float64(s.blockSize)
	}
	if s.ivLen != 0 {
		m["ivLength"] = float64(s.ivLen)
	}
	return m
}

func cryptoCiphersList() jsArray {
	base := []string{}
	for _, bits := range []int{128, 192, 256} {
		for _, mode := range []string{"cbc", "ccm", "cfb", "cfb1", "cfb8", "ctr", "ecb", "gcm", "ocb", "ofb", "wrap", "xts"} {
			base = append(base, fmt.Sprintf("aes-%d-%s", bits, mode))
		}
	}
	base = append(base,
		"aes128", "aes128-wrap", "aes192", "aes192-wrap", "aes256", "aes256-wrap",
		"chacha20", "chacha20-poly1305",
		"des-ede", "des-ede-cbc", "des-ede-cfb", "des-ede-ecb", "des-ede-ofb",
		"des-ede3", "des-ede3-cbc", "des-ede3-cfb", "des-ede3-ecb", "des-ede3-ofb", "des3",
		"id-aes128-ccm", "id-aes128-gcm", "id-aes128-wrap",
		"id-aes192-ccm", "id-aes192-gcm", "id-aes192-wrap",
		"id-aes256-ccm", "id-aes256-gcm", "id-aes256-wrap")
	out := jsArray{}
	for _, x := range base {
		out = append(out, x)
	}
	return out
}

type nodeCipher struct {
	spec        cipherSpec
	encrypt     bool
	block       cipher.Block
	stream      cipher.Stream
	xts2        cipher.Block
	iv          []byte
	pending     []byte
	autoPadding bool
	tagLength   int
	finalized   bool
	keyCopy     []byte

	tag              []byte
	authTagState     int
	hasOneShotUpdate bool
	wrapTried        bool
	gcm              *gcmState
	chacha           *chachaPolyState
	ocb              *ocbState
	ccm              *ccmState
}

const (
	authTagUnknown = iota
	authTagSetByUser
	authTagComputed
)

type ccmState struct {
	aad               []byte
	plaintextLength   int
	plaintext         []byte
	tag               []byte
	pendingAuthFailed bool
	updateError       bool
}

func badKeyLen() error {
	return cryptoErr("Invalid key length", "ERR_CRYPTO_INVALID_KEYLEN", "", "")
}
func badIV() error {
	return cryptoErr("Invalid initialization vector", "ERR_CRYPTO_INVALID_IV", "", "")
}
func badDecrypt() error {
	return cryptoErr("error:1C800064:Provider routines::bad decrypt", "ERR_OSSL_BAD_DECRYPT", "Provider routines", "bad decrypt")
}

func tagNotSet() error {
	return cryptoErr("error:1C800077:Provider routines::tag not set", "ERR_OSSL_TAG_NOT_SET", "Provider routines", "tag not set")
}

func wrongFinalBlockLength() error {
	return cryptoErr("error:1C80006B:Provider routines::wrong final block length", "ERR_OSSL_WRONG_FINAL_BLOCK_LENGTH", "Provider routines", "wrong final block length")
}

func errUnsupportedCipherUpdate() error {
	return cryptoErr("Trying to add data in unsupported state", "", "", "")
}

func errUnsupportedCipherFinal(authenticated bool) error {
	if authenticated {
		return cryptoErr("Unsupported state or unable to authenticate data", "", "", "")
	}
	return cryptoErr("Unsupported state", "", "", "")
}

func invalidAuthTagLength(n int) error {
	return cryptoErr(fmt.Sprintf("Invalid authentication tag length: %d", n), "ERR_CRYPTO_INVALID_AUTH_TAG", "", "")
}

func authTagLengthRequired(name string) error {
	return cryptoErr(fmt.Sprintf("authTagLength required for %s", name), "ERR_CRYPTO_INVALID_AUTH_TAG", "", "")
}

func invalidMessageLength() error {
	return cryptoErr("Invalid message length", "ERR_CRYPTO_INVALID_MESSAGELEN", "", "")
}

func missingCCMPlaintextLength() error {
	return cryptoErr("options.plaintextLength required for CCM mode with AAD", "ERR_MISSING_ARGS", "", "")
}

func newNodeCipher(name string, encrypt bool, key, iv []byte, tagLength int, autoPadding bool) (*nodeCipher, error) {
	spec, err := cryptoCipherSpec(name)
	if err != nil {
		return nil, err
	}
	if len(key) != spec.keyLen {
		return nil, badKeyLen()
	}
	if spec.ivLen == 0 {
		if len(iv) != 0 {
			return nil, badIV()
		}
	} else if len(iv) == 0 {
		return nil, badIV()
	} else {
		switch spec.mode {
		case "gcm":
			if len(iv) > 128 {
				return nil, badIV()
			}
		case "ccm":
			if len(iv) < 7 || len(iv) > 13 {
				return nil, badIV()
			}
		case "ocb":
			if len(iv) > 15 {
				return nil, badIV()
			}
		case "aead":
			if len(iv) != 12 {
				return nil, badIV()
			}
		default:
			if len(iv) != spec.ivLen {
				return nil, badIV()
			}
		}
	}
	if spec.aead {
		if tagLength < 0 {
			if spec.mode == "gcm" || spec.mode == "aead" {
				tagLength = 16
			} else {
				return nil, authTagLengthRequired(strings.ToLower(name))
			}
		}
		valid := false
		switch spec.mode {
		case "gcm":
			valid = tagLength == 4 || tagLength == 8 || (tagLength >= 12 && tagLength <= 16)
		case "ccm":
			valid = tagLength >= 4 && tagLength <= 16 && tagLength%2 == 0
		case "ocb", "aead":
			valid = tagLength >= 1 && tagLength <= 16
		}
		if !valid {
			return nil, invalidAuthTagLength(tagLength)
		}
	}
	c := &nodeCipher{spec: spec, encrypt: encrypt, iv: append([]byte(nil), iv...), autoPadding: autoPadding, tagLength: tagLength, keyCopy: append([]byte(nil), key...)}
	var b cipher.Block
	if spec.des {
		k := key
		if len(k) == 16 {
			k = []byte{key[0], key[1], key[2], key[3], key[4], key[5], key[6], key[7], key[8], key[9], key[10], key[11], key[12], key[13], key[14], key[15], key[0], key[1], key[2], key[3], key[4], key[5], key[6], key[7]}
		}
		b, err = des.NewTripleDESCipher(k)
	} else if spec.name == "chacha20" || spec.name == "chacha20-poly1305" {
		// ChaCha20 is a stream cipher and has no block cipher state.
	} else {
		ak := key
		if spec.mode == "xts" {
			ak = key[:len(key)/2]
		}
		b, err = aes.NewCipher(ak)
	}
	if err != nil {
		return nil, err
	}
	c.block = b
	switch spec.mode {
	case "ctr":
		c.stream = cipher.NewCTR(b, iv)
	case "ofb":
		c.stream = cipher.NewOFB(b, iv)
	case "cfb":
		if encrypt {
			c.stream = cipher.NewCFBEncrypter(b, iv)
		} else {
			c.stream = cipher.NewCFBDecrypter(b, iv)
		}
	case "cfb8":
		c.stream = newCFB8(b, iv, encrypt)
	case "cfb1":
		c.stream = newCFB1(b, iv, encrypt)
	case "xts":
		c.xts2, err = aes.NewCipher(key[len(key)/2:])
		if err != nil {
			return nil, err
		}
	case "stream":
		if spec.name == "chacha20" {
			nonce := append([]byte(nil), iv[4:16]...)
			ch, err := chacha20.NewUnauthenticatedCipher(key, nonce)
			if err != nil {
				return nil, err
			}
			ch.SetCounter(binary.LittleEndian.Uint32(iv[:4]))
			c.stream = ch
		}
	case "gcm":
		c.gcm = newGCMState(b, iv)
	case "aead":
		c.chacha, err = newChachaPolyState(key, iv)
		if err != nil {
			return nil, err
		}
	case "ocb":
		c.ocb = newOCBState(b, iv, c.tagLength)
	case "ccm":
		c.ccm = &ccmState{plaintextLength: -1}
	}
	return c, nil
}

func (c *nodeCipher) ccmMaxMessageSize() int {
	if len(c.iv) == 12 {
		return 16777215
	}
	if len(c.iv) == 13 {
		return 65535
	}
	return int(^uint(0) >> 1)
}

func (c *nodeCipher) setAAD(aad []byte, plaintextLength int) (bool, error) {
	if c.finalized || !c.spec.aead {
		return false, nil
	}
	switch c.spec.mode {
	case "gcm":
		if c.gcm.started {
			return false, nil
		}
		c.gcm.addAAD(aad)
		return true, nil
	case "aead":
		if c.chacha.started {
			return false, nil
		}
		c.chacha.addAAD(aad)
		return true, nil
	case "ocb":
		c.ocb.aad.add(aad, c.ocb.lcache, c.ocb.ldollar)
		return true, nil
	case "ccm":
		if plaintextLength < 0 {
			return false, missingCCMPlaintextLength()
		}
		if plaintextLength > c.ccmMaxMessageSize() {
			return false, invalidMessageLength()
		}
		c.ccm.aad = append(c.ccm.aad, aad...)
		c.ccm.plaintextLength = plaintextLength
		return true, nil
	}
	return false, nil
}

func (c *nodeCipher) setAuthTag(tag []byte) (bool, error) {
	if c.finalized || c.encrypt || !c.spec.aead || c.authTagState != authTagUnknown {
		return false, nil
	}
	if len(tag) != c.tagLength {
		return false, invalidAuthTagLength(len(tag))
	}
	c.tag = append([]byte(nil), tag...)
	c.authTagState = authTagSetByUser
	return true, nil
}

func (c *nodeCipher) getAuthTag() ([]byte, bool) {
	if !c.encrypt || !c.spec.aead || !c.finalized || c.authTagState != authTagComputed {
		return nil, false
	}
	return append([]byte(nil), c.tag...), true
}

func xtsMul2(tweak *[16]byte) {
	var carryIn byte
	for j := range tweak {
		carryOut := tweak[j] >> 7
		tweak[j] = tweak[j]<<1 + carryIn
		carryIn = carryOut
	}
	// carryIn depends on the encrypted tweak. Reduce with a mask so the
	// multiplication does not branch on that secret-dependent bit.
	mask := byte(0) - carryIn
	tweak[0] ^= (1<<7 | 1<<2 | 1<<1 | 1) & mask
}

// xtsCrypt is XTS with OpenSSL's 16-byte tweak: unlike x/crypto/xts, whose
// argument is a sector number, the IV itself is encrypted with the second
// key.
func xtsCrypt(k1, k2 cipher.Block, iv, out, in []byte, encrypt bool) {
	var tweak [16]byte
	k2.Encrypt(tweak[:], iv)
	for len(in) != 0 {
		for j := 0; j < 16; j++ {
			out[j] = in[j] ^ tweak[j]
		}
		if encrypt {
			k1.Encrypt(out, out)
		} else {
			k1.Decrypt(out, out)
		}
		for j := 0; j < 16; j++ {
			out[j] ^= tweak[j]
		}
		in = in[16:]
		out = out[16:]
		xtsMul2(&tweak)
	}
}

func (c *nodeCipher) update(in []byte) ([]byte, error) {
	if c.finalized {
		return nil, errUnsupportedCipherUpdate()
	}
	switch c.spec.mode {
	case "gcm":
		return c.gcm.update(in, c.encrypt), nil
	case "aead":
		return c.chacha.update(in, c.encrypt), nil
	case "ocb":
		return c.ocb.update(in, c.encrypt), nil
	case "ccm":
		return c.updateCCM(in)
	case "xts":
		if c.hasOneShotUpdate {
			return nil, errUnsupportedCipherUpdate()
		}
		out := make([]byte, len(in))
		if err := xtsCryptData(c.block, c.xts2, c.iv, out, in, c.encrypt); err != nil {
			return nil, err
		}
		c.hasOneShotUpdate = true
		return out, nil
	case "wrap":
		if c.hasOneShotUpdate || c.wrapTried {
			return nil, errUnsupportedCipherUpdate()
		}
		var out []byte
		var err error
		if len(in) == 0 {
			out = []byte{}
		} else if c.encrypt {
			out, err = nodeAESKeyWrap(c.block, c.iv, in)
		} else {
			out, err = nodeAESKeyUnwrap(c.block, c.iv, in)
		}
		c.wrapTried = true
		if err != nil {
			return nil, err
		}
		c.hasOneShotUpdate = true
		return out, nil
	}
	bs := c.spec.blockSize
	if c.stream != nil {
		out := make([]byte, len(in))
		c.stream.XORKeyStream(out, in)
		return out, nil
	}
	if bs == 0 {
		return []byte{}, nil
	}
	c.pending = append(c.pending, in...)
	lim := len(c.pending) / bs * bs
	if !c.encrypt && c.autoPadding && lim == len(c.pending) && lim > 0 {
		lim -= bs
	}
	if lim <= 0 {
		return []byte{}, nil
	}
	out := make([]byte, lim)
	for i := 0; i < lim; i += bs {
		c.cryptBlock(out[i:i+bs], c.pending[i:i+bs])
	}
	copy(c.pending, c.pending[lim:])
	c.pending = c.pending[:len(c.pending)-lim]
	return out, nil
}

func (c *nodeCipher) updateCCM(in []byte) ([]byte, error) {
	if c.hasOneShotUpdate {
		c.ccm.updateError = true
		return nil, errUnsupportedCipherUpdate()
	}
	if len(in) > c.ccmMaxMessageSize() {
		c.ccm.updateError = true
		return nil, invalidMessageLength()
	}
	if c.ccm.plaintextLength >= 0 && len(in) != c.ccm.plaintextLength {
		c.ccm.updateError = true
		return nil, errUnsupportedCipherUpdate()
	}
	c.hasOneShotUpdate = true
	if c.encrypt {
		out, tag, err := ccmCrypt(c.block, c.iv, c.ccm.aad, in, c.tagLength, true, nil)
		if err != nil {
			return nil, errUnsupportedCipherUpdate()
		}
		c.ccm.plaintext = append([]byte(nil), in...)
		c.ccm.tag = tag
		return out, nil
	}
	if c.authTagState != authTagSetByUser {
		c.ccm.pendingAuthFailed = true
		return []byte{}, nil
	}
	out, _, err := ccmCrypt(c.block, c.iv, c.ccm.aad, in, c.tagLength, false, c.tag)
	if err != nil {
		c.ccm.pendingAuthFailed = true
		return []byte{}, nil
	}
	return out, nil
}

func (c *nodeCipher) cryptBlock(dst, src []byte) {
	bs := c.spec.blockSize
	switch c.spec.mode {
	case "cbc":
		if c.encrypt {
			xorBytes(dst, src, c.iv, bs)
			c.block.Encrypt(dst, dst)
			copy(c.iv, dst[:bs])
		} else {
			tmp := append([]byte(nil), src[:bs]...)
			c.block.Decrypt(dst, src[:bs])
			xorBytes(dst, dst, c.iv, bs)
			copy(c.iv, tmp)
		}
	case "ecb":
		if c.encrypt {
			c.block.Encrypt(dst, src[:bs])
		} else {
			c.block.Decrypt(dst, src[:bs])
		}
	}
}

func xorBytes(dst, a, b []byte, n int) {
	for i := 0; i < n; i++ {
		dst[i] = a[i] ^ b[i]
	}
}

func (c *nodeCipher) final() ([]byte, error) {
	if c.finalized {
		return nil, cryptoErr("Invalid state", "ERR_CRYPTO_INVALID_STATE", "", "")
	}
	c.finalized = true
	if c.spec.aead {
		return c.finalAEAD()
	}
	if c.spec.wrap || c.spec.mode == "xts" {
		if !c.hasOneShotUpdate {
			return nil, errUnsupportedCipherFinal(false)
		}
		return []byte{}, nil
	}
	if c.stream != nil {
		return []byte{}, nil
	}
	bs := c.spec.blockSize
	if !c.autoPadding {
		if len(c.pending)%bs != 0 {
			return nil, wrongFinalBlockLength()
		}
		out := make([]byte, len(c.pending))
		for i := 0; i < len(c.pending); i += bs {
			c.cryptBlock(out[i:i+bs], c.pending[i:i+bs])
		}
		return out, nil
	}
	if c.encrypt {
		pad := bs - len(c.pending)%bs
		for i := 0; i < pad; i++ {
			c.pending = append(c.pending, byte(pad))
		}
		out := make([]byte, len(c.pending))
		for i := 0; i < len(c.pending); i += bs {
			c.cryptBlock(out[i:i+bs], c.pending[i:i+bs])
		}
		return out, nil
	}
	if len(c.pending) == 0 || len(c.pending)%bs != 0 {
		return nil, wrongFinalBlockLength()
	}
	out := make([]byte, len(c.pending))
	for i := 0; i < len(c.pending); i += bs {
		c.cryptBlock(out[i:i+bs], c.pending[i:i+bs])
	}
	pad := int(out[len(out)-1])
	if pad == 0 || pad > bs || pad > len(out) {
		return nil, badDecrypt()
	}
	for _, x := range out[len(out)-pad:] {
		if int(x) != pad {
			return nil, badDecrypt()
		}
	}
	return out[:len(out)-pad], nil
}

func (c *nodeCipher) finalAEAD() ([]byte, error) {
	switch c.spec.mode {
	case "gcm":
		computed := c.gcm.tag(c.tagLength)
		if c.encrypt {
			c.tag = computed
			c.authTagState = authTagComputed
			return []byte{}, nil
		}
		if c.authTagState != authTagSetByUser {
			return nil, tagNotSet()
		}
		if subtle.ConstantTimeCompare(computed, c.tag) != 1 {
			return nil, badDecrypt()
		}
		return []byte{}, nil
	case "aead":
		computed := c.chacha.tag(c.tagLength)
		if c.encrypt {
			c.tag = computed
			c.authTagState = authTagComputed
			return []byte{}, nil
		}
		if c.authTagState != authTagSetByUser || subtle.ConstantTimeCompare(computed, c.tag) != 1 {
			return nil, badDecrypt()
		}
		return []byte{}, nil
	case "ocb":
		out, computed := c.ocb.final(c.encrypt, c.tagLength)
		if c.encrypt {
			c.tag = computed
			c.authTagState = authTagComputed
			return out, nil
		}
		if c.authTagState != authTagSetByUser || subtle.ConstantTimeCompare(computed, c.tag) != 1 {
			return nil, badDecrypt()
		}
		return out, nil
	case "ccm":
		if c.encrypt {
			if c.ccm.updateError {
				return nil, errUnsupportedCipherFinal(true)
			}
			if !c.hasOneShotUpdate {
				_, tag, err := ccmCrypt(c.block, c.iv, c.ccm.aad, nil, c.tagLength, true, nil)
				if err != nil {
					return nil, errUnsupportedCipherFinal(true)
				}
				c.tag = tag
			} else {
				// AAD is part of the tag rather than the ciphertext stream. OpenSSL
				// accepts another AAD call after CCM's one update, so form the tag
				// when final() arrives, not eagerly in update().
				_, tag, err := ccmCrypt(c.block, c.iv, c.ccm.aad, c.ccm.plaintext, c.tagLength, true, nil)
				if err != nil {
					return nil, errUnsupportedCipherFinal(true)
				}
				c.tag = tag
			}
			c.authTagState = authTagComputed
			return []byte{}, nil
		}
		if c.authTagState != authTagSetByUser || !c.hasOneShotUpdate || c.ccm.pendingAuthFailed || c.ccm.updateError {
			return nil, errUnsupportedCipherFinal(true)
		}
		return []byte{}, nil
	}
	return nil, errUnsupportedCipherFinal(true)
}

// blockKey is the AES key as newNodeCipher retained it. nodeCipher.block is
// enough for AES modes but chacha20-poly1305 needs the bytes, so newNodeCipher
// stores them in pending-independent form by re-expanding them here through a
// small field set by the constructor.
func (c *nodeCipher) blockKey() []byte { return c.keyCopy }

// The struct is completed here rather than in its declaration to keep the
// layout of the implementation close to the operations.
// keyCopy is immutable key material for one-shot AEAD constructions.

func (c *nodeCipher) finalWrap() ([]byte, error) {
	if c.spec.blockSize != 8 {
		return nil, cryptoErr("unsupported wrap cipher", "ERR_CRYPTO_INVALID_STATE", "", "")
	}
	if c.encrypt {
		return nodeAESKeyWrap(c.block, c.iv, c.pending)
	}
	return nodeAESKeyUnwrap(c.block, c.iv, c.pending)
}

func nodeAESKeyWrap(block cipher.Block, iv, p []byte) ([]byte, error) {
	n := len(p) / 8
	if len(p) != 0 && (len(p) < 16 || len(p)%8 != 0) {
		return nil, errUnsupportedCipherUpdate()
	}
	a := append([]byte(nil), iv...)
	r := make([][]byte, n)
	for i := range r {
		r[i] = append([]byte(nil), p[i*8:(i+1)*8]...)
	}
	buf := make([]byte, 16)
	for j := 0; j < 6; j++ {
		for i := 0; i < n; i++ {
			copy(buf[:8], a)
			copy(buf[8:], r[i])
			block.Encrypt(buf, buf)
			t := uint64(n*j + i + 1)
			copy(a, buf[:8])
			for x := 0; x < 8; x++ {
				a[7-x] ^= byte(t >> (8 * x))
			}
			copy(r[i], buf[8:])
		}
	}
	out := append([]byte(nil), a...)
	for i := range r {
		out = append(out, r[i]...)
	}
	return out, nil
}

func nodeAESKeyUnwrap(block cipher.Block, iv, ciph []byte) ([]byte, error) {
	if len(ciph) < 24 || len(ciph)%8 != 0 {
		return nil, errUnsupportedCipherUpdate()
	}
	n := len(ciph)/8 - 1
	a := append([]byte(nil), ciph[:8]...)
	r := make([][]byte, n)
	for i := range r {
		r[i] = append([]byte(nil), ciph[(i+1)*8:(i+2)*8]...)
	}
	buf := make([]byte, 16)
	for j := 5; j >= 0; j-- {
		for i := n - 1; i >= 0; i-- {
			t := uint64(n*j + i + 1)
			aa := append([]byte(nil), a...)
			for x := 0; x < 8; x++ {
				aa[7-x] ^= byte(t >> (8 * x))
			}
			copy(buf[:8], aa)
			copy(buf[8:], r[i])
			block.Decrypt(buf, buf)
			copy(a, buf[:8])
			copy(r[i], buf[8:])
		}
	}
	if subtle.ConstantTimeCompare(a, iv) != 1 {
		return nil, errUnsupportedCipherUpdate()
	}
	out := []byte{}
	for i := range r {
		out = append(out, r[i]...)
	}
	return out, nil
}
