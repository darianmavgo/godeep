package js

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func isRSA(algUpper string) bool {
	return algUpper == "RSASSA-PKCS1-V1_5" || algUpper == "RSA-PSS" || algUpper == "RSA-OAEP"
}

// keyFits reports whether a key that says itself what it is, is one for the
// algorithm.
func keyFits(j jwkData, algUpper, curve string) error {
	ok := false
	switch j.Kty {
	case "RSA":
		ok = isRSA(algUpper)
	case "EC":
		ok = (algUpper == "ECDSA" || algUpper == "ECDH") && (curve == "" || strings.EqualFold(curve, j.Crv))
	case "OKP":
		ok = strings.EqualFold(j.Crv, algUpper)
	}
	if !ok {
		return fmt.Errorf("importKey: a key of %s %s isn't one for %s", j.Kty, j.Crv, algUpper)
	}
	return nil
}

func x25519ToJWK(k *ecdh.PrivateKey) jwkData {
	return jwkData{Kty: "OKP", Crv: "X25519", X: encodeB64URL(k.PublicKey().Bytes()), D: encodeB64URL(k.Bytes())}
}

func x25519FromJWK(j *jwkData) (jwkData, error) {
	x, err := decodeB64URL(j.X)
	if err != nil {
		return jwkData{}, err
	}
	pub, err := ecdh.X25519().NewPublicKey(x)
	if err != nil {
		return jwkData{}, err
	}
	if j.D == "" {
		return jwkData{Kty: "OKP", Crv: "X25519", X: encodeB64URL(x)}, nil
	}
	d, err := decodeB64URL(j.D)
	if err != nil {
		return jwkData{}, err
	}
	priv, err := ecdh.X25519().NewPrivateKey(d)
	if err != nil {
		return jwkData{}, err
	}
	if !priv.PublicKey().Equal(pub) {
		return jwkData{}, errors.New("X25519 JWK: x isn't the public key of d")
	}
	return x25519ToJWK(priv), nil
}

func exportX25519(format string, j *jwkData) (string, error) {
	var out []byte
	x, err := decodeB64URL(j.X)
	if err != nil {
		return "", err
	}
	switch format {
	case "raw":
		out = x
	case "spki":
		pub, err := ecdh.X25519().NewPublicKey(x)
		if err != nil {
			return "", err
		}
		if out, err = x509.MarshalPKIXPublicKey(pub); err != nil {
			return "", err
		}
	case "pkcs8":
		d, err := decodeB64URL(j.D)
		if err != nil {
			return "", err
		}
		priv, err := ecdh.X25519().NewPrivateKey(d)
		if err != nil {
			return "", err
		}
		if out, err = x509.MarshalPKCS8PrivateKey(priv); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("exportKey: unsupported format %q", format)
	}
	return base64.StdEncoding.EncodeToString(out), nil
}

// cryptoCipher encrypts and decrypts. Its arguments, bytes in base64:
//
//	aesCbc encrypt key iv data
//	aesCtr key counter length data
//	aesGcm encrypt key iv aad tagBytes data
//	oaep   encrypt hash jwk label data
func cryptoCipher(op string, a []any) (any, error) {
	want := map[string]int{"aesCbc": 4, "aesCtr": 4, "aesGcm": 6, "oaep": 5}[op]
	if len(a) != want {
		return nil, fmt.Errorf("__crypto %s: %d arguments", op, len(a))
	}
	var bad error
	b := func(i int) []byte {
		v, err := base64.StdEncoding.DecodeString(toStr(a[i]))
		bad = errors.Join(bad, err)
		return v
	}
	enc, _ := a[0].(bool)
	var out []byte
	var err error
	switch op {
	case "aesCbc":
		key, iv, data := b(1), b(2), b(3)
		if bad == nil {
			out, err = aesCBC(enc, key, iv, data)
		}
	case "aesCtr":
		key, counter, data := b(0), b(1), b(3)
		if bad == nil {
			out, err = aesCTR(key, counter, toInt(a[2]), data)
		}
	case "aesGcm":
		key, iv, aad, data := b(1), b(2), b(3), b(5)
		if bad == nil {
			out, err = aesGCM(enc, key, iv, aad, toInt(a[4]), data)
		}
	case "oaep":
		label, data := b(3), b(4)
		if bad == nil {
			out, err = rsaOAEP(enc, toStr(a[1]), toStr(a[2]), label, data)
		}
	}
	if err := errors.Join(bad, err); err != nil {
		return nil, err
	}
	return base64.StdEncoding.EncodeToString(out), nil
}

func aesCBC(enc bool, key, iv, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	const size = aes.BlockSize
	if len(iv) != size {
		return nil, errors.New("AES-CBC: iv isn't 16 bytes")
	}
	if enc { // PKCS #7 padding
		n := size - len(data)%size
		data = append(data, bytes.Repeat([]byte{byte(n)}, n)...)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
		return data, nil
	}
	if len(data) == 0 || len(data)%size != 0 {
		return nil, errors.New("AES-CBC: not whole blocks")
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(data, data)
	n := int(data[len(data)-1])
	if n == 0 || n > size || !bytes.Equal(data[len(data)-n:], bytes.Repeat([]byte{byte(n)}, n)) {
		return nil, errors.New("AES-CBC: wrong padding")
	}
	return data[:len(data)-n], nil
}

// aesCTR encrypts or decrypts, which is the same. Only the last bits of the
// counter count, length of them; the others stay as they are.
func aesCTR(key, counter []byte, length int, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(counter) != aes.BlockSize || length < 1 || length > 128 {
		return nil, errors.New("AES-CTR: wrong counter")
	}
	// How many blocks there are until the counter begins again at 0.
	first := len(data)
	if left := new128(counter).untilWrap(length); left > 0 && left <= uint64(len(data)/aes.BlockSize) {
		first = int(left) * aes.BlockSize
	}
	cipher.NewCTR(block, counter).XORKeyStream(data[:first], data[:first])
	if first < len(data) {
		start := bytes.Clone(counter)
		for i := range length {
			start[15-i/8] &^= 1 << (i % 8)
		}
		cipher.NewCTR(block, start).XORKeyStream(data[first:], data[first:])
	}
	return data, nil
}

type num128 [16]byte

func new128(b []byte) (n num128) { copy(n[:], b); return n }

// untilWrap is how many counts there are until the last length bits are 0
// again; 0: more than any data has blocks.
func (n num128) untilWrap(length int) uint64 {
	var left uint64
	for i := length - 1; i >= 0; i-- { // the complement, from its first bit
		bit := uint64(^n[15-i/8]>>(i%8)) & 1
		if left >= 1<<62 {
			return 0
		}
		left = left<<1 | bit
	}
	return left + 1
}

func aesGCM(enc bool, key, iv, aad []byte, tag int, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(iv) == 0 || tag < 4 || tag > 16 {
		return nil, errors.New("AES-GCM: wrong iv or tag length")
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, err
	}
	if enc {
		out := gcm.Seal(nil, iv, data, aad)
		return out[:len(data)+tag], nil
	}
	n := len(data) - tag
	if n < 0 {
		return nil, errors.New("AES-GCM: shorter than its tag")
	}
	if tag == 16 {
		return gcm.Open(nil, iv, data, aad)
	}
	// Go's Open doesn't take the short tags that WebCrypto has. Encrypting is
	// its own inverse; then the text, encrypted again, has the whole tag.
	text := gcm.Seal(nil, iv, data[:n], nil)[:n]
	if again := gcm.Seal(nil, iv, text, aad); subtle.ConstantTimeCompare(again[n:n+tag], data[n:]) != 1 {
		return nil, errors.New("AES-GCM: wrong tag")
	}
	return text, nil
}

func rsaOAEP(enc bool, hash, jwk string, label, data []byte) ([]byte, error) {
	var j jwkData
	if err := json.Unmarshal([]byte(jwk), &j); err != nil {
		return nil, err
	}
	h, err := newHash(hash)
	if err != nil {
		return nil, err
	}
	if enc {
		pub, err := parseRSAPublicJWK(&j)
		if err != nil {
			return nil, err
		}
		return rsa.EncryptOAEP(h, rand.Reader, pub, data, label)
	}
	priv, err := parseRSAPrivateJWK(&j)
	if err != nil {
		return nil, err
	}
	return rsa.DecryptOAEP(h, nil, priv, data, label)
}
