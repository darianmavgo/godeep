package js

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"hash"
	"strings"
)

func (r *Runtime) initCryptoHost() {
	_ = r.Register("__crypto", r.cryptoCall)
}

func (r *Runtime) cryptoCall(a []any) (any, error) {
	if len(a) == 0 {
		return nil, errors.New("__crypto: missing op")
	}
	op := toStr(a[0])
	switch op {
	case "random":
		if len(a) < 2 {
			return nil, errors.New("__crypto random: length required")
		}
		n := toInt(a[1])
		if n < 0 || n > 65536 {
			return nil, fmt.Errorf("__crypto random: invalid length %d", n)
		}
		buf := make([]byte, n)
		if _, err := rand.Read(buf); err != nil {
			return nil, err
		}
		return base64.StdEncoding.EncodeToString(buf), nil

	case "digest":
		if len(a) < 3 {
			return nil, errors.New("__crypto digest: alg and data required")
		}
		h, err := newHash(toStr(a[1]))
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(toStr(a[2]))
		if err != nil {
			return nil, err
		}
		_, _ = h.Write(data)
		return base64.StdEncoding.EncodeToString(h.Sum(nil)), nil

	case "hmac":
		if len(a) < 4 {
			return nil, errors.New("__crypto hmac: hash, key, and data required")
		}
		hf, err := hashFunc(toStr(a[1]))
		if err != nil {
			return nil, err
		}
		key, err := base64.StdEncoding.DecodeString(toStr(a[2]))
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(toStr(a[3]))
		if err != nil {
			return nil, err
		}
		mac := hmac.New(hf, key)
		_, _ = mac.Write(data)
		return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil

	case "aesGcmEncrypt", "aesGcmDecrypt":
		if len(a) < 5 {
			return nil, errors.New("__crypto aes-gcm: key, iv, data, aad required")
		}
		key, err := base64.StdEncoding.DecodeString(toStr(a[1]))
		if err != nil {
			return nil, err
		}
		iv, err := base64.StdEncoding.DecodeString(toStr(a[2]))
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(toStr(a[3]))
		if err != nil {
			return nil, err
		}
		var aad []byte
		if s := toStr(a[4]); s != "" {
			aad, err = base64.StdEncoding.DecodeString(s)
			if err != nil {
				return nil, err
			}
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		var gcm cipher.AEAD
		if len(iv) == 12 {
			gcm, err = cipher.NewGCM(block)
		} else {
			gcm, err = cipher.NewGCMWithNonceSize(block, len(iv))
		}
		if err != nil {
			return nil, err
		}
		if op == "aesGcmEncrypt" {
			out := gcm.Seal(nil, iv, data, aad)
			return base64.StdEncoding.EncodeToString(out), nil
		}
		plain, err := gcm.Open(nil, iv, data, aad)
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.EncodeToString(plain), nil
	}
	return nil, fmt.Errorf("__crypto: unknown op %q", op)
}

func hashFunc(alg string) (func() hash.Hash, error) {
	switch strings.ToUpper(strings.TrimSpace(alg)) {
	case "SHA-1", "SHA1":
		return sha1.New, nil
	case "SHA-256", "SHA256":
		return sha256.New, nil
	case "SHA-384", "SHA384":
		return sha512.New384, nil
	case "SHA-512", "SHA512":
		return sha512.New, nil
	default:
		return nil, fmt.Errorf("unsupported digest algorithm %q", alg)
	}
}

func newHash(alg string) (hash.Hash, error) {
	fn, err := hashFunc(alg)
	if err != nil {
		return nil, err
	}
	return fn(), nil
}
