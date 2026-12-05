package ramune

import (
	gocrypto "crypto"
	"crypto/aes"
	gocipher "crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"math/big"
	"strings"

	"golang.org/x/crypto/hkdf"
	"golang.org/x/crypto/pbkdf2"
)

// installWebCrypto sets up globalThis.crypto.subtle.
// Must be called with rt.mu held, after installNodeCompat.
func (r *Runtime) installWebCrypto() error {
	if err := r.registerFuncLocked("__go_subtle_digest", subtleSafe("__go_subtle_digest", goSubtleDigest)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_generate_key", subtleSafe("__go_subtle_generate_key", goSubtleGenerateKey)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_sign", subtleSafe("__go_subtle_sign", goSubtleSign)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_verify", subtleSafe("__go_subtle_verify", goSubtleVerify)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_encrypt", subtleSafe("__go_subtle_encrypt", goSubtleEncrypt)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_decrypt", subtleSafe("__go_subtle_decrypt", goSubtleDecrypt)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_import_key", subtleSafe("__go_subtle_import_key", goSubtleImportKey)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_export_key", subtleSafe("__go_subtle_export_key", goSubtleExportKey)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_subtle_derive_bits", subtleSafe("__go_subtle_derive_bits", goSubtleDeriveBits)); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_crypto_random_fill", goCryptoRandomFill); err != nil {
		return err
	}
	return r.execLocked(webCryptoJSSource())
}

// goCryptoRandomFill: args [n] → n random bytes (a Uint8Array in JS).
// getRandomValues caps n at 65536.
func goCryptoRandomFill(args []any) (any, error) {
	n, _ := args[0].(float64)
	if n < 0 || n > 65536 {
		return nil, fmt.Errorf("getRandomValues: invalid length %v", n)
	}
	buf := make([]byte, int(n))
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// --- Go callbacks ---

// goSubtleDigest: args [algorithm, dataHex] → hex
func goSubtleDigest(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("digest: algorithm and data required")
	}
	algo, _ := args[0].(string)
	dataHex, _ := args[1].(string)
	data, err := hex.DecodeString(dataHex)
	if err != nil {
		return nil, err
	}
	h, err := subtleHashFunc(algo)
	if err != nil {
		return nil, err
	}
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// goSubtleGenerateKey: args [algorithmJSON] → JSON key material
func goSubtleGenerateKey(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("generateKey: algorithm required")
	}
	var alg struct {
		Name       string `json:"name"`
		Hash       string `json:"hash"`
		Length     int    `json:"length"`
		ModulusLen int    `json:"modulusLength"`
		NamedCurve string `json:"namedCurve"`
		PublicExp  int    `json:"publicExponent"`
	}
	json.Unmarshal([]byte(args[0].(string)), &alg)

	switch strings.ToUpper(alg.Name) {
	case "AES-GCM", "AES-CBC", "AES-CTR":
		length := alg.Length
		if length == 0 {
			length = 256
		}
		key := make([]byte, length/8)
		rand.Read(key)
		return `{"type":"secret","raw":"` + hex.EncodeToString(key) + `","algorithm":"` + alg.Name + `"}`, nil

	case "HMAC":
		hashName := alg.Hash
		if hashName == "" {
			hashName = "SHA-256"
		}
		length := alg.Length
		if length == 0 {
			switch strings.ToUpper(hashName) {
			case "SHA-1":
				length = 160
			case "SHA-256":
				length = 256
			case "SHA-384":
				length = 384
			case "SHA-512":
				length = 512
			default:
				length = 256
			}
		}
		key := make([]byte, length/8)
		rand.Read(key)
		return `{"type":"secret","raw":"` + hex.EncodeToString(key) + `","algorithm":"HMAC","hash":"` + hashName + `"}`, nil

	case "RSASSA-PKCS1-V1_5", "RSA-PSS", "RSA-OAEP":
		bits := alg.ModulusLen
		if bits == 0 {
			bits = 2048
		}
		privKey, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			return nil, err
		}
		privDER, _ := x509.MarshalPKCS8PrivateKey(privKey)
		pubDER, _ := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
		hashName := alg.Hash
		if hashName == "" {
			hashName = "SHA-256"
		}
		out := map[string]any{
			"type": "rsa", "algorithm": alg.Name, "hash": hashName,
			"privateRaw": hex.EncodeToString(privDER),
			"publicRaw":  hex.EncodeToString(pubDER),
		}
		b, _ := json.Marshal(out)
		return string(b), nil

	case "ECDSA", "ECDH":
		curve, err := getCurve(alg.NamedCurve)
		if err != nil {
			return nil, err
		}
		privKey, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			return nil, err
		}
		privDER, _ := x509.MarshalPKCS8PrivateKey(privKey)
		pubDER, _ := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
		out := map[string]any{
			"type": "ec", "algorithm": alg.Name, "namedCurve": alg.NamedCurve,
			"privateRaw": hex.EncodeToString(privDER),
			"publicRaw":  hex.EncodeToString(pubDER),
		}
		b, _ := json.Marshal(out)
		return string(b), nil
	}
	return nil, fmt.Errorf("generateKey: unsupported algorithm %s", alg.Name)
}

// goSubtleSign: args [algorithmJSON, keyJSON, dataHex] → hex signature
func goSubtleSign(args []any) (any, error) {
	if len(args) < 3 {
		return nil, fmt.Errorf("sign: algorithm, key, data required")
	}
	var alg struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
	}
	json.Unmarshal([]byte(args[0].(string)), &alg)
	var keyData struct {
		Type       string `json:"type"`
		Raw        string `json:"raw"`
		PrivateRaw string `json:"privateRaw"`
		Hash       string `json:"hash"`
	}
	json.Unmarshal([]byte(args[1].(string)), &keyData)
	dataHex, _ := args[2].(string)
	data, _ := hex.DecodeString(dataHex)

	hashName := alg.Hash
	if hashName == "" {
		hashName = keyData.Hash
	}
	if hashName == "" {
		hashName = "SHA-256"
	}

	switch strings.ToUpper(alg.Name) {
	case "HMAC":
		rawKey, _ := hex.DecodeString(keyData.Raw)
		hf, err := subtleHashConstructor(hashName)
		if err != nil {
			return nil, err
		}
		mac := hmac.New(hf, rawKey)
		mac.Write(data)
		return hex.EncodeToString(mac.Sum(nil)), nil

	case "RSASSA-PKCS1-V1_5":
		privDER, _ := hex.DecodeString(keyData.PrivateRaw)
		key, err := x509.ParsePKCS8PrivateKey(privDER)
		if err != nil {
			return nil, err
		}
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("sign: not an RSA key")
		}
		digest, ha, err := subtleHashData(hashName, data)
		if err != nil {
			return nil, err
		}
		sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, ha, digest)
		if err != nil {
			return nil, err
		}
		return hex.EncodeToString(sig), nil

	case "ECDSA":
		privDER, _ := hex.DecodeString(keyData.PrivateRaw)
		key, err := x509.ParsePKCS8PrivateKey(privDER)
		if err != nil {
			return nil, err
		}
		ecKey, ok := key.(*ecdsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("sign: not an EC key")
		}
		h, _, err := subtleHashData(hashName, data)
		if err != nil {
			return nil, err
		}
		sig, err := ecdsa.SignASN1(rand.Reader, ecKey, h)
		if err != nil {
			return nil, err
		}
		return hex.EncodeToString(sig), nil
	}
	return nil, fmt.Errorf("sign: unsupported algorithm %s", alg.Name)
}

// goSubtleVerify: args [algorithmJSON, keyJSON, signatureHex, dataHex] → bool
func goSubtleVerify(args []any) (any, error) {
	if len(args) < 4 {
		return nil, fmt.Errorf("verify: algorithm, key, signature, data required")
	}
	var alg struct {
		Name string `json:"name"`
		Hash string `json:"hash"`
	}
	json.Unmarshal([]byte(args[0].(string)), &alg)
	var keyData struct {
		Type      string `json:"type"`
		Raw       string `json:"raw"`
		PublicRaw string `json:"publicRaw"`
		Hash      string `json:"hash"`
	}
	json.Unmarshal([]byte(args[1].(string)), &keyData)
	sigHex, _ := args[2].(string)
	dataHex, _ := args[3].(string)
	sig, _ := hex.DecodeString(sigHex)
	data, _ := hex.DecodeString(dataHex)

	hashName := alg.Hash
	if hashName == "" {
		hashName = keyData.Hash
	}
	if hashName == "" {
		hashName = "SHA-256"
	}

	switch strings.ToUpper(alg.Name) {
	case "HMAC":
		rawKey, _ := hex.DecodeString(keyData.Raw)
		hf, err := subtleHashConstructor(hashName)
		if err != nil {
			return nil, err
		}
		mac := hmac.New(hf, rawKey)
		mac.Write(data)
		return hmac.Equal(sig, mac.Sum(nil)), nil

	case "RSASSA-PKCS1-V1_5":
		pubDER, _ := hex.DecodeString(keyData.PublicRaw)
		pub, err := x509.ParsePKIXPublicKey(pubDER)
		if err != nil {
			return nil, err
		}
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("verify: not an RSA key")
		}
		h, ha, err := subtleHashData(hashName, data)
		if err != nil {
			return nil, err
		}
		return rsa.VerifyPKCS1v15(rsaPub, ha, h, sig) == nil, nil

	case "ECDSA":
		pubDER, _ := hex.DecodeString(keyData.PublicRaw)
		pub, err := x509.ParsePKIXPublicKey(pubDER)
		if err != nil {
			return nil, err
		}
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("verify: not an EC key")
		}
		h, _, err := subtleHashData(hashName, data)
		if err != nil {
			return nil, err
		}
		return ecdsa.VerifyASN1(ecPub, h, sig), nil
	}
	return nil, fmt.Errorf("verify: unsupported algorithm %s", alg.Name)
}

// subtleSafe turns a panic in a WebCrypto operation into an OperationError.
// Go's crypto packages panic on parameters that WebCrypto reports as errors
// (an IV of the wrong size, for example). The operations check those
// parameters first; this keeps a missed case from aborting the process.
func subtleSafe(name string, fn func([]any) (any, error)) func([]any) (any, error) {
	return func(args []any) (res any, err error) {
		defer func() {
			if p := recover(); p != nil {
				res, err = nil, fmt.Errorf("OperationError: %s: %v", name, p)
			}
		}()
		return fn(args)
	}
}

// aesParams holds the AesGcmParams, AesCbcParams and AesCtrParams members,
// with BufferSource members as hex.
type aesParams struct {
	Name           string `json:"name"`
	Iv             string `json:"iv"`
	Counter        string `json:"counter"`
	Length         int    `json:"length"`
	TagLength      *int   `json:"tagLength"`
	AdditionalData string `json:"additionalData"`
}

// goSubtleEncrypt: args [algorithmJSON, keyJSON, dataHex] → hex ciphertext
func goSubtleEncrypt(args []any) (any, error) { return subtleAES(args, true) }

// goSubtleDecrypt: args [algorithmJSON, keyJSON, dataHex] → hex plaintext
func goSubtleDecrypt(args []any) (any, error) { return subtleAES(args, false) }

func subtleAES(args []any, encrypt bool) (any, error) {
	op := "decrypt"
	if encrypt {
		op = "encrypt"
	}
	if len(args) < 3 {
		return nil, fmt.Errorf("TypeError: %s: algorithm, key, data required", op)
	}
	algJSON, _ := args[0].(string)
	keyJSON, _ := args[1].(string)
	dataHex, _ := args[2].(string)
	var alg aesParams
	if err := json.Unmarshal([]byte(algJSON), &alg); err != nil {
		return nil, fmt.Errorf("TypeError: %s: invalid algorithm: %v", op, err)
	}
	var keyData struct {
		Raw string `json:"raw"`
	}
	json.Unmarshal([]byte(keyJSON), &keyData)
	data, _ := hex.DecodeString(dataHex)
	rawKey, _ := hex.DecodeString(keyData.Raw)

	var out []byte
	var err error
	switch strings.ToUpper(alg.Name) {
	case "AES-GCM", "AES-CBC", "AES-CTR":
		block, cerr := aes.NewCipher(rawKey)
		if cerr != nil {
			return nil, fmt.Errorf("OperationError: %s: %v", op, cerr)
		}
		switch strings.ToUpper(alg.Name) {
		case "AES-GCM":
			out, err = aesGCM(block, alg, data, encrypt)
		case "AES-CBC":
			out, err = aesCBC(block, alg, data, encrypt)
		default:
			out, err = aesCTR(block, alg, data)
		}
	default:
		return nil, fmt.Errorf("NotSupportedError: %s: unsupported algorithm %s", op, alg.Name)
	}
	if err != nil {
		return nil, err
	}
	return hex.EncodeToString(out), nil
}

// aesGCM implements AES-GCM (WebCrypto §29): any non-empty IV, the
// additional data, and tags of 32 to 128 bits.
func aesGCM(block gocipher.Block, alg aesParams, data []byte, encrypt bool) ([]byte, error) {
	iv, err := hex.DecodeString(alg.Iv)
	if err != nil || len(iv) == 0 {
		return nil, fmt.Errorf("OperationError: AES-GCM: the iv must not be empty")
	}
	tagBits := 128
	if alg.TagLength != nil {
		tagBits = *alg.TagLength
	}
	switch tagBits {
	case 32, 64, 96, 104, 112, 120, 128:
	default:
		return nil, fmt.Errorf("OperationError: AES-GCM: invalid tagLength %d", tagBits)
	}
	tagLen := tagBits / 8
	aad, _ := hex.DecodeString(alg.AdditionalData)
	aead, err := gocipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, fmt.Errorf("OperationError: AES-GCM: %v", err)
	}
	if encrypt {
		// A shorter tag is the leftmost bits of the full one
		// (NIST SP 800-38D §7.1).
		return aead.Seal(nil, iv, data, aad)[:len(data)+tagLen], nil
	}
	if len(data) < tagLen {
		return nil, fmt.Errorf("OperationError: AES-GCM: the data is shorter than the tag")
	}
	if tagLen == aead.Overhead() {
		out, err := aead.Open(nil, iv, data, aad)
		if err != nil {
			return nil, fmt.Errorf("OperationError: AES-GCM: %v", err)
		}
		return out, nil
	}
	// Go's GCM only checks full 16-byte tags. Encryption and decryption
	// apply the same keystream, so sealing the ciphertext gives the
	// plaintext, and sealing that gives the ciphertext with the full tag
	// over the additional data and the ciphertext.
	ct, tag := data[:len(data)-tagLen], data[len(data)-tagLen:]
	plain := aead.Seal(nil, iv, ct, nil)[:len(ct)]
	full := aead.Seal(nil, iv, plain, aad)
	if subtle.ConstantTimeCompare(full[len(plain):len(plain)+tagLen], tag) != 1 {
		return nil, fmt.Errorf("OperationError: AES-GCM: authentication failed")
	}
	return plain, nil
}

// aesCBC implements AES-CBC with PKCS#7 padding (WebCrypto §28).
func aesCBC(block gocipher.Block, alg aesParams, data []byte, encrypt bool) ([]byte, error) {
	iv, err := hex.DecodeString(alg.Iv)
	if err != nil || len(iv) != aes.BlockSize {
		return nil, fmt.Errorf("OperationError: AES-CBC: the iv must be 16 bytes")
	}
	if encrypt {
		padded := pkcs7Pad(data, aes.BlockSize)
		out := make([]byte, len(padded))
		gocipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
		return out, nil
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("OperationError: AES-CBC: the data is not a whole number of blocks")
	}
	out := make([]byte, len(data))
	gocipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	p := int(out[len(out)-1])
	if p == 0 || p > aes.BlockSize {
		return nil, fmt.Errorf("OperationError: AES-CBC: invalid padding")
	}
	for _, b := range out[len(out)-p:] {
		if int(b) != p {
			return nil, fmt.Errorf("OperationError: AES-CBC: invalid padding")
		}
	}
	return out[:len(out)-p], nil
}

// aesCTR implements AES-CTR (WebCrypto §27): CTR mode (NIST SP 800-38A
// §6.5) whose counter is the rightmost alg.Length bits of the counter
// block, incremented modulo 2^length (Appendix B.1).
func aesCTR(block gocipher.Block, alg aesParams, data []byte) ([]byte, error) {
	counter, err := hex.DecodeString(alg.Counter)
	if err != nil || len(counter) != aes.BlockSize {
		return nil, fmt.Errorf("OperationError: AES-CTR: the counter must be 16 bytes")
	}
	if alg.Length <= 0 || alg.Length > 128 {
		return nil, fmt.Errorf("OperationError: AES-CTR: length must be between 1 and 128")
	}
	out := make([]byte, len(data))
	if alg.Length == 128 {
		gocipher.NewCTR(block, counter).XORKeyStream(out, data)
		return out, nil
	}
	ks := make([]byte, aes.BlockSize)
	for off := 0; off < len(data); off += aes.BlockSize {
		block.Encrypt(ks, counter)
		for i := 0; i < aes.BlockSize && off+i < len(data); i++ {
			out[off+i] = data[off+i] ^ ks[i]
		}
		incrementCounterBits(counter, alg.Length)
	}
	return out, nil
}

// incrementCounterBits adds one to the integer in the rightmost bits bits of
// the big-endian block, modulo 2^bits, leaving the other bits alone.
func incrementCounterBits(block []byte, bits int) {
	for i := len(block) - 1; i >= 0 && bits > 0; i-- {
		mask := byte(0xff)
		if bits < 8 {
			mask = byte(1)<<bits - 1
		}
		v := (block[i]&mask + 1) & mask
		block[i] = block[i]&^mask | v
		if v != 0 {
			return
		}
		bits -= 8
	}
}

// goSubtleImportKey: args [format, keyDataHex, algorithmJSON] → JSON key
func goSubtleImportKey(args []any) (any, error) {
	if len(args) < 3 {
		return nil, fmt.Errorf("importKey: format, keyData, algorithm required")
	}
	format, _ := args[0].(string)
	keyHex, _ := args[1].(string)
	var alg struct {
		Name       string `json:"name"`
		Hash       string `json:"hash"`
		NamedCurve string `json:"namedCurve"`
	}
	json.Unmarshal([]byte(args[2].(string)), &alg)

	switch format {
	case "raw":
		out := map[string]any{
			"type": "secret", "raw": keyHex, "algorithm": alg.Name,
		}
		if alg.Hash != "" {
			out["hash"] = alg.Hash
		}
		b, _ := json.Marshal(out)
		return string(b), nil

	case "jwk":
		keyJSON, _ := hex.DecodeString(keyHex)
		var jwk map[string]any
		json.Unmarshal(keyJSON, &jwk)
		kty, _ := jwk["kty"].(string)

		switch strings.ToUpper(kty) {
		case "OCT":
			// Symmetric key
			kStr, _ := jwk["k"].(string)
			raw, _ := base64.RawURLEncoding.DecodeString(kStr)
			out := map[string]any{
				"type": "secret", "raw": hex.EncodeToString(raw), "algorithm": alg.Name,
			}
			if alg.Hash != "" {
				out["hash"] = alg.Hash
			}
			b, _ := json.Marshal(out)
			return string(b), nil
		case "RSA":
			return importJWKRSA(jwk, alg.Name, alg.Hash)
		case "EC":
			return importJWKEC(jwk, alg.Name, alg.NamedCurve)
		}
		return nil, fmt.Errorf("importKey: unsupported JWK kty %s", kty)

	case "pkcs8":
		keyDER, _ := hex.DecodeString(keyHex)
		key, err := x509.ParsePKCS8PrivateKey(keyDER)
		if err != nil {
			return nil, err
		}
		switch key.(type) {
		case *rsa.PrivateKey:
			out := map[string]any{
				"type": "rsa", "algorithm": alg.Name, "hash": alg.Hash,
				"privateRaw": keyHex,
			}
			pubDER, _ := x509.MarshalPKIXPublicKey(&key.(*rsa.PrivateKey).PublicKey)
			out["publicRaw"] = hex.EncodeToString(pubDER)
			b, _ := json.Marshal(out)
			return string(b), nil
		case *ecdsa.PrivateKey:
			out := map[string]any{
				"type": "ec", "algorithm": alg.Name, "namedCurve": alg.NamedCurve,
				"privateRaw": keyHex,
			}
			pubDER, _ := x509.MarshalPKIXPublicKey(&key.(*ecdsa.PrivateKey).PublicKey)
			out["publicRaw"] = hex.EncodeToString(pubDER)
			b, _ := json.Marshal(out)
			return string(b), nil
		}
		return nil, fmt.Errorf("importKey: unsupported PKCS8 key type")

	case "spki":
		keyDER, _ := hex.DecodeString(keyHex)
		pub, err := x509.ParsePKIXPublicKey(keyDER)
		if err != nil {
			return nil, err
		}
		switch pub.(type) {
		case *rsa.PublicKey:
			out := map[string]any{
				"type": "rsa", "algorithm": alg.Name, "hash": alg.Hash,
				"publicRaw": keyHex,
			}
			b, _ := json.Marshal(out)
			return string(b), nil
		case *ecdsa.PublicKey:
			out := map[string]any{
				"type": "ec", "algorithm": alg.Name, "namedCurve": alg.NamedCurve,
				"publicRaw": keyHex,
			}
			b, _ := json.Marshal(out)
			return string(b), nil
		}
		return nil, fmt.Errorf("importKey: unsupported SPKI key type")
	}
	return nil, fmt.Errorf("importKey: unsupported format %s", format)
}

// goSubtleExportKey: args [format, keyJSON] → hex
func goSubtleExportKey(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("exportKey: format and key required")
	}
	format, _ := args[0].(string)
	var keyData map[string]any
	json.Unmarshal([]byte(args[1].(string)), &keyData)

	switch format {
	case "raw":
		raw, _ := keyData["raw"].(string)
		return raw, nil
	case "pkcs8":
		raw, _ := keyData["privateRaw"].(string)
		return raw, nil
	case "spki":
		raw, _ := keyData["publicRaw"].(string)
		return raw, nil
	case "jwk":
		return exportJWK(keyData)
	}
	return nil, fmt.Errorf("exportKey: unsupported format %s", format)
}

// goSubtleDeriveBits: args [algorithmJSON, keyJSON, length] → hex
func goSubtleDeriveBits(args []any) (any, error) {
	if len(args) < 3 {
		return nil, fmt.Errorf("deriveBits: algorithm, key, length required")
	}
	var alg struct {
		Name       string   `json:"name"`
		Hash       string   `json:"hash"`
		Salt       string   `json:"salt"`
		Info       string   `json:"info"`
		Iterations *float64 `json:"iterations"`
	}
	json.Unmarshal([]byte(args[0].(string)), &alg)
	var keyData struct {
		Raw string `json:"raw"`
	}
	json.Unmarshal([]byte(args[1].(string)), &keyData)
	length, _ := args[2].(float64)
	// HKDF and PBKDF2 derive whole bytes; PBKDF2 also rejects zero.
	if length < 0 || length != float64(int(length)) || int(length)%8 != 0 ||
		(length == 0 && strings.EqualFold(alg.Name, "PBKDF2")) {
		return nil, fmt.Errorf("OperationError: deriveBits: invalid length %v", length)
	}
	byteLen := int(length) / 8

	rawKey, _ := hex.DecodeString(keyData.Raw)

	switch strings.ToUpper(alg.Name) {
	case "HKDF":
		hashName := alg.Hash
		if hashName == "" {
			hashName = "SHA-256"
		}
		hf, err := subtleHashConstructor(hashName)
		if err != nil {
			return nil, err
		}
		salt, _ := hex.DecodeString(alg.Salt)
		info, _ := hex.DecodeString(alg.Info)
		reader := hkdf.New(hf, rawKey, salt, info)
		out := make([]byte, byteLen)
		if _, err := reader.Read(out); err != nil {
			return nil, err
		}
		return hex.EncodeToString(out), nil

	case "PBKDF2":
		hashName := alg.Hash
		if hashName == "" {
			hashName = "SHA-256"
		}
		hf, err := subtleHashConstructor(hashName)
		if err != nil {
			return nil, err
		}
		salt, _ := hex.DecodeString(alg.Salt)
		if alg.Iterations == nil {
			return nil, fmt.Errorf("TypeError: deriveBits: PBKDF2 requires iterations")
		}
		iterations := int(*alg.Iterations)
		if iterations <= 0 {
			return nil, fmt.Errorf("OperationError: deriveBits: iterations must be positive")
		}
		out := pbkdf2.Key(rawKey, salt, iterations, byteLen, hf)
		return hex.EncodeToString(out), nil
	}
	return nil, fmt.Errorf("NotSupportedError: deriveBits: unsupported algorithm %s", alg.Name)
}

// --- Helpers ---

// normalizeHashAlgo converts Web Crypto hash names (e.g. "SHA-256") to the
// lowercase form used by newHashFunc/newHashConstructor in nodecompat_crypto.go.
func normalizeHashAlgo(algo string) string {
	return strings.ToLower(algo)
}

// checkSubtleHash accepts the WebCrypto hash names (SHA-1, SHA-256, SHA-384,
// SHA-512, ASCII case-insensitive); anything else is a NotSupportedError.
func checkSubtleHash(algo string) error {
	switch strings.ToUpper(algo) {
	case "SHA-1", "SHA-256", "SHA-384", "SHA-512":
		return nil
	}
	return fmt.Errorf("NotSupportedError: unsupported hash algorithm %q", algo)
}

func subtleHashFunc(algo string) (hash.Hash, error) {
	if err := checkSubtleHash(algo); err != nil {
		return nil, err
	}
	return newHashFunc(normalizeHashAlgo(algo))
}

func subtleHashConstructor(algo string) (func() hash.Hash, error) {
	if err := checkSubtleHash(algo); err != nil {
		return nil, err
	}
	return newHashConstructor(normalizeHashAlgo(algo))
}

func subtleHashData(algo string, data []byte) ([]byte, gocrypto.Hash, error) {
	h, err := subtleHashFunc(algo)
	if err != nil {
		return nil, 0, err
	}
	h.Write(data)
	// Map to crypto.Hash for RSA operations.
	var ch gocrypto.Hash
	switch strings.ToUpper(strings.ReplaceAll(algo, "-", "")) {
	case "SHA1":
		ch = gocrypto.SHA1
	case "SHA256":
		ch = gocrypto.SHA256
	case "SHA384":
		ch = gocrypto.SHA384
	case "SHA512":
		ch = gocrypto.SHA512
	}
	return h.Sum(nil), ch, nil
}

func getCurve(name string) (elliptic.Curve, error) {
	switch strings.ToUpper(strings.ReplaceAll(name, "-", "")) {
	case "P256":
		return elliptic.P256(), nil
	case "P384":
		return elliptic.P384(), nil
	case "P521":
		return elliptic.P521(), nil
	default:
		return nil, fmt.Errorf("unsupported curve: %s", name)
	}
}

func importJWKRSA(jwk map[string]any, algorithm, hashName string) (string, error) {
	// Parse JWK RSA key components
	nB64, _ := jwk["n"].(string)
	eB64, _ := jwk["e"].(string)
	nBytes, _ := base64.RawURLEncoding.DecodeString(nB64)
	eBytes, _ := base64.RawURLEncoding.DecodeString(eB64)

	n := new(big.Int).SetBytes(nBytes)
	e := int(new(big.Int).SetBytes(eBytes).Int64())

	pub := &rsa.PublicKey{N: n, E: e}
	pubDER, _ := x509.MarshalPKIXPublicKey(pub)
	out := map[string]any{
		"type": "rsa", "algorithm": algorithm, "hash": hashName,
		"publicRaw": hex.EncodeToString(pubDER),
	}

	// If private key components present
	if dB64, ok := jwk["d"].(string); ok && dB64 != "" {
		dBytes, _ := base64.RawURLEncoding.DecodeString(dB64)
		pB64, _ := jwk["p"].(string)
		qB64, _ := jwk["q"].(string)
		pBytes, _ := base64.RawURLEncoding.DecodeString(pB64)
		qBytes, _ := base64.RawURLEncoding.DecodeString(qB64)

		privKey := &rsa.PrivateKey{
			PublicKey: *pub,
			D:         new(big.Int).SetBytes(dBytes),
			Primes:    []*big.Int{new(big.Int).SetBytes(pBytes), new(big.Int).SetBytes(qBytes)},
		}
		privKey.Precompute()
		privDER, _ := x509.MarshalPKCS8PrivateKey(privKey)
		out["privateRaw"] = hex.EncodeToString(privDER)
	}

	b, _ := json.Marshal(out)
	return string(b), nil
}

func importJWKEC(jwk map[string]any, algorithm, namedCurve string) (string, error) {
	crv, _ := jwk["crv"].(string)
	if namedCurve == "" {
		namedCurve = crv
	}
	curve, err := getCurve(namedCurve)
	if err != nil {
		return "", err
	}

	xB64, _ := jwk["x"].(string)
	yB64, _ := jwk["y"].(string)
	xBytes, _ := base64.RawURLEncoding.DecodeString(xB64)
	yBytes, _ := base64.RawURLEncoding.DecodeString(yB64)

	pub := &ecdsa.PublicKey{
		Curve: curve,
		X:     new(big.Int).SetBytes(xBytes),
		Y:     new(big.Int).SetBytes(yBytes),
	}
	pubDER, _ := x509.MarshalPKIXPublicKey(pub)
	out := map[string]any{
		"type": "ec", "algorithm": algorithm, "namedCurve": namedCurve,
		"publicRaw": hex.EncodeToString(pubDER),
	}

	if dB64, ok := jwk["d"].(string); ok && dB64 != "" {
		dBytes, _ := base64.RawURLEncoding.DecodeString(dB64)
		privKey := &ecdsa.PrivateKey{
			PublicKey: *pub,
			D:         new(big.Int).SetBytes(dBytes),
		}
		privDER, _ := x509.MarshalPKCS8PrivateKey(privKey)
		out["privateRaw"] = hex.EncodeToString(privDER)
	}

	b, _ := json.Marshal(out)
	return string(b), nil
}

func exportJWK(keyData map[string]any) (string, error) {
	keyType, _ := keyData["type"].(string)
	switch keyType {
	case "secret":
		raw, _ := keyData["raw"].(string)
		rawBytes, _ := hex.DecodeString(raw)
		jwk := map[string]any{
			"kty": "oct",
			"k":   base64.RawURLEncoding.EncodeToString(rawBytes),
		}
		b, _ := json.Marshal(jwk)
		return hex.EncodeToString(b), nil
	}
	return "", fmt.Errorf("exportKey jwk: unsupported key type %s", keyType)
}

// --- JS polyfill ---

func webCryptoJSSource() string {
	return `
(function() {
	if (globalThis.crypto && globalThis.crypto.subtle) return;

	function toHex(buf) {
		if (typeof buf === 'string') return buf;
		// Only the bytes a view covers, not its whole buffer.
		var u8 = ArrayBuffer.isView(buf) ? new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength) : new Uint8Array(buf);
		var hex = '';
		for (var i = 0; i < u8.length; i++) {
			var b = u8[i].toString(16);
			hex += b.length < 2 ? '0' + b : b;
		}
		return hex;
	}

	function fromHex(hex) {
		var arr = new Uint8Array(hex.length / 2);
		for (var i = 0; i < hex.length; i += 2) {
			arr[i/2] = parseInt(hex.substr(i, 2), 16);
		}
		return arr.buffer;
	}

	function normalizeAlgorithm(alg) {
		if (typeof alg === 'string') return { name: alg };
		var out = { name: alg.name };
		if (alg.hash) out.hash = typeof alg.hash === 'string' ? alg.hash : alg.hash.name;
		if (alg.iv) out.iv = toHex(alg.iv);
		if (alg.counter) out.counter = toHex(alg.counter);
		if (alg.length !== undefined) out.length = alg.length;
		if (alg.tagLength !== undefined) out.tagLength = alg.tagLength;
		if (alg.additionalData !== undefined) out.additionalData = toHex(alg.additionalData);
		if (alg.modulusLength) out.modulusLength = alg.modulusLength;
		if (alg.publicExponent) out.publicExponent = alg.publicExponent[0] || 65537;
		if (alg.namedCurve) out.namedCurve = alg.namedCurve;
		if (alg.salt) out.salt = toHex(alg.salt);
		if (alg.info) out.info = toHex(alg.info);
		if (alg.iterations !== undefined) out.iterations = alg.iterations;
		return out;
	}

	// The key checks the WebCrypto operations make before they run: a
	// CryptoKey, for the requested algorithm, with the requested usage.
	function checkKey(key, algName, usage) {
		if (!(key instanceof CryptoKey)) throw new TypeError("parameter is not of type 'CryptoKey'");
		if (algName !== undefined && String(key.algorithm && key.algorithm.name).toUpperCase() !== String(algName).toUpperCase()) {
			throw new DOMException('The key is not a ' + algName + ' key', 'InvalidAccessError');
		}
		if (!Array.isArray(key.usages) || key.usages.indexOf(usage) < 0) {
			throw new DOMException("The key does not allow '" + usage + "'", 'InvalidAccessError');
		}
	}

	function CryptoKey(type, extractable, usages, algorithm, _internal) {
		this.type = type;
		this.extractable = extractable;
		this.usages = usages;
		this.algorithm = algorithm;
		this._internal = _internal;
	}

	var subtle = {
		digest: function(algorithm, data) {
			var alg = normalizeAlgorithm(algorithm);
			var hex = __go_subtle_digest(alg.name, toHex(data));
			return Promise.resolve(fromHex(hex));
		},

		generateKey: function(algorithm, extractable, keyUsages) {
			var alg = normalizeAlgorithm(algorithm);
			var raw = __go_subtle_generate_key(JSON.stringify(alg));
			var keyInfo = JSON.parse(raw);

			if (keyInfo.type === 'secret') {
				return Promise.resolve(new CryptoKey('secret', extractable, keyUsages, alg, keyInfo));
			}
			// Key pair
			var pubKey = new CryptoKey('public', true, keyUsages.filter(function(u) { return u === 'verify' || u === 'encrypt'; }), alg, keyInfo);
			var privKey = new CryptoKey('private', extractable, keyUsages.filter(function(u) { return u === 'sign' || u === 'decrypt'; }), alg, keyInfo);
			return Promise.resolve({ publicKey: pubKey, privateKey: privKey });
		},

		sign: function(algorithm, key, data) {
			var alg = normalizeAlgorithm(algorithm);
			checkKey(key, alg.name, 'sign');
			var hex = __go_subtle_sign(JSON.stringify(alg), JSON.stringify(key._internal), toHex(data));
			return Promise.resolve(fromHex(hex));
		},

		verify: function(algorithm, key, signature, data) {
			var alg = normalizeAlgorithm(algorithm);
			checkKey(key, alg.name, 'verify');
			var result = __go_subtle_verify(JSON.stringify(alg), JSON.stringify(key._internal), toHex(signature), toHex(data));
			return Promise.resolve(result === true || result === 'true');
		},

		encrypt: function(algorithm, key, data) {
			var alg = normalizeAlgorithm(algorithm);
			checkKey(key, alg.name, 'encrypt');
			var hex = __go_subtle_encrypt(JSON.stringify(alg), JSON.stringify(key._internal), toHex(data));
			return Promise.resolve(fromHex(hex));
		},

		decrypt: function(algorithm, key, data) {
			var alg = normalizeAlgorithm(algorithm);
			checkKey(key, alg.name, 'decrypt');
			var hex = __go_subtle_decrypt(JSON.stringify(alg), JSON.stringify(key._internal), toHex(data));
			return Promise.resolve(fromHex(hex));
		},

		importKey: function(format, keyData, algorithm, extractable, keyUsages) {
			var alg = normalizeAlgorithm(algorithm);
			var hex;
			if (format === 'jwk') {
				hex = toHex(new TextEncoder().encode(JSON.stringify(keyData)));
			} else if (format === 'raw') {
				hex = toHex(keyData);
			} else {
				hex = toHex(keyData);
			}
			var raw = __go_subtle_import_key(format, hex, JSON.stringify(alg));
			var keyInfo = JSON.parse(raw);
			var type = keyInfo.privateRaw ? 'private' : (keyInfo.publicRaw ? 'public' : 'secret');
			return Promise.resolve(new CryptoKey(type, extractable, keyUsages, alg, keyInfo));
		},

		exportKey: function(format, key) {
			if (!(key instanceof CryptoKey)) throw new TypeError("parameter 2 is not of type 'CryptoKey'");
			if (!key.extractable) throw new DOMException('The key is not extractable', 'InvalidAccessError');
			var hex = __go_subtle_export_key(format, JSON.stringify(key._internal));
			if (format === 'jwk') {
				var jsonStr = new TextDecoder().decode(new Uint8Array(fromHex(hex)));
				return Promise.resolve(JSON.parse(jsonStr));
			}
			return Promise.resolve(fromHex(hex));
		},

		deriveBits: function(algorithm, baseKey, length) {
			var alg = normalizeAlgorithm(algorithm);
			checkKey(baseKey, alg.name, 'deriveBits');
			return Promise.resolve(fromHex(__go_subtle_derive_bits(JSON.stringify(alg), JSON.stringify(baseKey._internal), length)));
		},

		deriveKey: function(algorithm, baseKey, derivedKeyAlgorithm, extractable, keyUsages) {
			var alg = normalizeAlgorithm(algorithm);
			var dkAlg = normalizeAlgorithm(derivedKeyAlgorithm);
			var bits = dkAlg.length || 256;
			checkKey(baseKey, alg.name, 'deriveKey');
			var rawBits = fromHex(__go_subtle_derive_bits(JSON.stringify(alg), JSON.stringify(baseKey._internal), bits));
			return subtle.importKey('raw', rawBits, derivedKeyAlgorithm, extractable, keyUsages);
		}
	};

	// Go reports errors as "Name: message", where Name is the DOMException
	// name (or TypeError) the operation fails with.
	var _subtleErrorNames = { OperationError: 1, NotSupportedError: 1, InvalidAccessError: 1, DataError: 1, SyntaxError: 1 };
	function subtleError(e) {
		if (e instanceof TypeError || e instanceof DOMException) return e;
		var msg = typeof e === 'string' ? e : (e && e.message !== undefined ? String(e.message) : String(e));
		var m = /^(\w+): ([\s\S]*)$/.exec(msg);
		if (m && m[1] === 'TypeError') return new TypeError(m[2]);
		if (m && _subtleErrorNames[m[1]]) return new DOMException(m[2], m[1]);
		return new DOMException(msg, 'OperationError');
	}
	Object.keys(subtle).forEach(function(name) {
		var op = subtle[name];
		subtle[name] = function() {
			try {
				return Promise.resolve(op.apply(this, arguments)).catch(function(e) { throw subtleError(e); });
			} catch (e) {
				return Promise.reject(subtleError(e));
			}
		};
	});

	function Crypto() {}
	// [[TypedArrayName]] of a typed array, undefined for anything else
	// (the getter of %TypedArray%.prototype[@@toStringTag]).
	var _typedArrayName = Object.getOwnPropertyDescriptor(
		Object.getPrototypeOf(Object.getPrototypeOf(new Uint8Array(0))), Symbol.toStringTag).get;
	var _integerArrayNames = {
		Int8Array: 1, Uint8Array: 1, Uint8ClampedArray: 1, Int16Array: 1, Uint16Array: 1,
		Int32Array: 1, Uint32Array: 1, BigInt64Array: 1, BigUint64Array: 1
	};
	// Fills every byte of an integer typed array with random data
	// (WebCrypto §10.1.1).
	Crypto.prototype.getRandomValues = function getRandomValues(array) {
		if (!ArrayBuffer.isView(array)) {
			throw new TypeError("getRandomValues: parameter 1 is not of type 'ArrayBufferView'");
		}
		var name = _typedArrayName.call(array);
		if (!_integerArrayNames[name]) {
			throw new DOMException('getRandomValues: ' + (name || 'DataView') + ' is not an integer array type', 'TypeMismatchError');
		}
		var n = array.byteLength;
		if (n > 65536) {
			var msg = 'getRandomValues: the byte length ' + n + ' exceeds 65536';
			throw typeof QuotaExceededError === 'function'
				? new QuotaExceededError(msg, { quota: 65536, requested: n })
				: new DOMException(msg, 'QuotaExceededError');
		}
		if (n > 0) new Uint8Array(array.buffer, array.byteOffset, n).set(__go_crypto_random_fill(n));
		return array;
	};
	Crypto.prototype.randomUUID = function() {
		var hex = __go_crypto_random_bytes(16);
		return hex.substr(0,8) + '-' + hex.substr(8,4) + '-4' + hex.substr(13,3) + '-' +
			((parseInt(hex.substr(16,2),16) & 0x3f | 0x80).toString(16)) + hex.substr(18,2) + '-' + hex.substr(20,12);
	};
	Crypto.prototype[Symbol.toStringTag] = 'Crypto';
	CryptoKey.prototype[Symbol.toStringTag] = 'CryptoKey';

	function SubtleCrypto() {}
	var _sk = Object.keys(subtle);
	for (var _si = 0; _si < _sk.length; _si++) {
		SubtleCrypto.prototype[_sk[_si]] = subtle[_sk[_si]];
	}
	SubtleCrypto.prototype[Symbol.toStringTag] = 'SubtleCrypto';

	if (!globalThis.crypto || !globalThis.crypto.subtle) {
		var _c = new Crypto();
		_c.subtle = new SubtleCrypto();
		globalThis.crypto = _c;
	}
	globalThis.Crypto = Crypto;
	globalThis.SubtleCrypto = SubtleCrypto;
	globalThis.CryptoKey = CryptoKey;
})();
`
}
