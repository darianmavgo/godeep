package js

import (
	"crypto"
	"crypto/aes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"math/big"
	"strings"
)

func (r *Runtime) initCryptoHost() {
	_ = r.Register("__crypto", r.cryptoCall)
}

type jwkData struct {
	Kty    string   `json:"kty"`
	Crv    string   `json:"crv,omitempty"`
	Alg    string   `json:"alg,omitempty"`
	Use    string   `json:"use,omitempty"`
	KeyOps []string `json:"key_ops,omitempty"`
	Ext    *bool    `json:"ext,omitempty"`
	// Symmetric (oct)
	K string `json:"k,omitempty"`
	// RSA
	N  string `json:"n,omitempty"`
	E  string `json:"e,omitempty"`
	D  string `json:"d,omitempty"`
	P  string `json:"p,omitempty"`
	Q  string `json:"q,omitempty"`
	DP string `json:"dp,omitempty"`
	DQ string `json:"dq,omitempty"`
	QI string `json:"qi,omitempty"`
	// EC / OKP
	X string `json:"x,omitempty"`
	Y string `json:"y,omitempty"`
}

type cryptoAlgParams struct {
	Name       string `json:"name"`
	Hash       string `json:"hash,omitempty"`
	NamedCurve string `json:"namedCurve,omitempty"`
	SaltLength *int   `json:"saltLength,omitempty"`
	ModulusLen int    `json:"modulusLength,omitempty"`
	// HKDF and PBKDF2 (deriveBits): base64 salt and info, iteration count.
	Salt       string `json:"salt,omitempty"`
	Info       string `json:"info,omitempty"`
	Iterations int    `json:"iterations,omitempty"`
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

	case "aesCbc", "aesCtr", "aesGcm", "oaep":
		return cryptoCipher(op, a[1:])

	case "aesKwWrap", "aesKwUnwrap":
		if len(a) < 3 {
			return nil, errors.New("__crypto aesKw: key and data required")
		}
		key, err := base64.StdEncoding.DecodeString(toStr(a[1]))
		if err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(toStr(a[2]))
		if err != nil {
			return nil, err
		}
		if op == "aesKwWrap" {
			out, err := aesKeyWrap(key, data)
			if err != nil {
				return nil, err
			}
			return base64.StdEncoding.EncodeToString(out), nil
		}
		out, err := aesKeyUnwrap(key, data)
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.EncodeToString(out), nil

	case "importKey":
		if len(a) < 4 {
			return nil, errors.New("__crypto importKey: format, keyData, alg required")
		}
		return cryptoImportKey(toStr(a[1]), toStr(a[2]), toStr(a[3]))

	case "exportKey":
		if len(a) < 3 {
			return nil, errors.New("__crypto exportKey: format and jwk required")
		}
		return cryptoExportKey(toStr(a[1]), toStr(a[2]))

	case "generateKey":
		if len(a) < 2 {
			return nil, errors.New("__crypto generateKey: alg required")
		}
		return cryptoGenerateKey(toStr(a[1]))

	case "deriveBits":
		if len(a) < 5 {
			return nil, errors.New("__crypto deriveBits: alg, key, peer and length required")
		}
		return cryptoDeriveBits(toStr(a[1]), toStr(a[2]), toStr(a[3]), toInt(a[4]))

	case "sign":
		if len(a) < 4 {
			return nil, errors.New("__crypto sign: alg, jwk, and data required")
		}
		return cryptoSign(toStr(a[1]), toStr(a[2]), toStr(a[3]))

	case "verify":
		if len(a) < 5 {
			return nil, errors.New("__crypto verify: alg, jwk, sig, and data required")
		}
		return cryptoVerify(toStr(a[1]), toStr(a[2]), toStr(a[3]), toStr(a[4]))
	}
	return nil, fmt.Errorf("__crypto: unknown op %q", op)
}

// aesKeyWrap implements RFC 3394 64-bit AES Key Wrap (AES-KW).
func aesKeyWrap(kek, plain []byte) ([]byte, error) {
	if len(plain) < 16 || len(plain)%8 != 0 {
		return nil, errors.New("AES-KW: plaintext must be a multiple of 8 bytes and at least 16 bytes")
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	n := len(plain) / 8
	a := []byte{0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6}
	r := make([]byte, len(plain))
	copy(r, plain)
	var buf [16]byte
	for j := 0; j <= 5; j++ {
		for i := 0; i < n; i++ {
			copy(buf[:8], a)
			copy(buf[8:], r[i*8:(i+1)*8])
			block.Encrypt(buf[:], buf[:])
			t := uint64(n*j + i + 1)
			v := binary.BigEndian.Uint64(buf[:8]) ^ t
			binary.BigEndian.PutUint64(a, v)
			copy(r[i*8:(i+1)*8], buf[8:])
		}
	}
	out := make([]byte, 8+len(r))
	copy(out[:8], a)
	copy(out[8:], r)
	return out, nil
}

// aesKeyUnwrap implements RFC 3394 64-bit AES Key Unwrap (AES-KW).
func aesKeyUnwrap(kek, wrapped []byte) ([]byte, error) {
	if len(wrapped) < 24 || len(wrapped)%8 != 0 {
		return nil, errors.New("AES-KW: wrapped key must be a multiple of 8 bytes and at least 24 bytes")
	}
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	n := len(wrapped)/8 - 1
	a := make([]byte, 8)
	copy(a, wrapped[:8])
	r := make([]byte, n*8)
	copy(r, wrapped[8:])
	var buf [16]byte
	for j := 5; j >= 0; j-- {
		for i := n - 1; i >= 0; i-- {
			t := uint64(n*j + i + 1)
			v := binary.BigEndian.Uint64(a) ^ t
			binary.BigEndian.PutUint64(buf[:8], v)
			copy(buf[8:], r[i*8:(i+1)*8])
			block.Decrypt(buf[:], buf[:])
			copy(a, buf[:8])
			copy(r[i*8:(i+1)*8], buf[8:])
		}
	}
	iv := []byte{0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6}
	if subtle.ConstantTimeCompare(a, iv) != 1 {
		return nil, errors.New("AES-KW: integrity check failed")
	}
	return r, nil
}

func decodeB64URL(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	if s == "" {
		return nil, errors.New("empty base64url value")
	}
	return base64.RawURLEncoding.DecodeString(s)
}

func encodeB64URL(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func padBigInt(n *big.Int, size int) []byte {
	out := make([]byte, size)
	n.FillBytes(out)
	return out
}

func padBytes(b []byte, size int) ([]byte, error) {
	if len(b) > size {
		return nil, fmt.Errorf("coordinate length %d exceeds %d", len(b), size)
	}
	if len(b) == size {
		return b, nil
	}
	out := make([]byte, size)
	copy(out[size-len(b):], b)
	return out, nil
}

func curveByName(name string) (elliptic.Curve, string, int, error) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "P-256", "P256":
		return elliptic.P256(), "P-256", 32, nil
	case "P-384", "P384":
		return elliptic.P384(), "P-384", 48, nil
	case "P-521", "P521":
		return elliptic.P521(), "P-521", 66, nil
	default:
		return nil, "", 0, fmt.Errorf("unsupported curve %q", name)
	}
}

func curveNameOf(c elliptic.Curve) (string, int, error) {
	switch c {
	case elliptic.P256():
		return "P-256", 32, nil
	case elliptic.P384():
		return "P-384", 48, nil
	case elliptic.P521():
		return "P-521", 66, nil
	default:
		return "", 0, errors.New("unsupported elliptic curve")
	}
}

func defaultHashForCurve(crv string) string {
	switch strings.ToUpper(strings.TrimSpace(crv)) {
	case "P-384", "P384":
		return "SHA-384"
	case "P-521", "P521":
		return "SHA-512"
	default:
		return "SHA-256"
	}
}

func cryptoHashAlg(alg string) (crypto.Hash, hash.Hash, error) {
	switch strings.ToUpper(strings.TrimSpace(alg)) {
	case "SHA-1", "SHA1":
		return crypto.SHA1, sha1.New(), nil
	case "SHA-256", "SHA256":
		return crypto.SHA256, sha256.New(), nil
	case "SHA-384", "SHA384":
		return crypto.SHA384, sha512.New384(), nil
	case "SHA-512", "SHA512":
		return crypto.SHA512, sha512.New(), nil
	default:
		return 0, nil, fmt.Errorf("unsupported hash algorithm %q", alg)
	}
}

func parseRSAPublicJWK(j *jwkData) (*rsa.PublicKey, error) {
	nb, err := decodeB64URL(j.N)
	if err != nil {
		return nil, fmt.Errorf("RSA JWK n: %w", err)
	}
	eb, err := decodeB64URL(j.E)
	if err != nil {
		return nil, fmt.Errorf("RSA JWK e: %w", err)
	}
	n := new(big.Int).SetBytes(nb)
	eInt := new(big.Int).SetBytes(eb)
	if !eInt.IsInt64() {
		return nil, errors.New("RSA JWK e out of range")
	}
	e := int(eInt.Int64())
	if n.BitLen() < 512 || e < 3 || e%2 == 0 {
		return nil, errors.New("invalid RSA public key parameters")
	}
	return &rsa.PublicKey{N: n, E: e}, nil
}

func parseRSAPrivateJWK(j *jwkData) (*rsa.PrivateKey, error) {
	pub, err := parseRSAPublicJWK(j)
	if err != nil {
		return nil, err
	}
	db, err := decodeB64URL(j.D)
	if err != nil {
		return nil, fmt.Errorf("RSA JWK d: %w", err)
	}
	pb, err := decodeB64URL(j.P)
	if err != nil {
		return nil, fmt.Errorf("RSA JWK p: %w", err)
	}
	qb, err := decodeB64URL(j.Q)
	if err != nil {
		return nil, fmt.Errorf("RSA JWK q: %w", err)
	}
	priv := &rsa.PrivateKey{
		PublicKey: *pub,
		D:         new(big.Int).SetBytes(db),
		Primes:    []*big.Int{new(big.Int).SetBytes(pb), new(big.Int).SetBytes(qb)},
	}
	priv.Precompute()
	if err := priv.Validate(); err != nil {
		return nil, fmt.Errorf("invalid RSA private key: %w", err)
	}
	return priv, nil
}

func rsaPublicToJWK(pub *rsa.PublicKey) jwkData {
	return jwkData{
		Kty: "RSA",
		N:   encodeB64URL(pub.N.Bytes()),
		E:   encodeB64URL(big.NewInt(int64(pub.E)).Bytes()),
	}
}

func rsaPrivateToJWK(priv *rsa.PrivateKey) jwkData {
	priv.Precompute()
	j := rsaPublicToJWK(&priv.PublicKey)
	j.D = encodeB64URL(priv.D.Bytes())
	if len(priv.Primes) >= 2 {
		j.P = encodeB64URL(priv.Primes[0].Bytes())
		j.Q = encodeB64URL(priv.Primes[1].Bytes())
	}
	if priv.Precomputed.Dp != nil {
		j.DP = encodeB64URL(priv.Precomputed.Dp.Bytes())
	}
	if priv.Precomputed.Dq != nil {
		j.DQ = encodeB64URL(priv.Precomputed.Dq.Bytes())
	}
	if priv.Precomputed.Qinv != nil {
		j.QI = encodeB64URL(priv.Precomputed.Qinv.Bytes())
	}
	return j
}

func parseECPublicJWK(j *jwkData) (*ecdsa.PublicKey, int, error) {
	curve, _, coordSize, err := curveByName(j.Crv)
	if err != nil {
		return nil, 0, err
	}
	xb, err := decodeB64URL(j.X)
	if err != nil {
		return nil, 0, fmt.Errorf("EC JWK x: %w", err)
	}
	yb, err := decodeB64URL(j.Y)
	if err != nil {
		return nil, 0, fmt.Errorf("EC JWK y: %w", err)
	}
	xp, err := padBytes(xb, coordSize)
	if err != nil {
		return nil, 0, fmt.Errorf("EC JWK x: %w", err)
	}
	yp, err := padBytes(yb, coordSize)
	if err != nil {
		return nil, 0, fmt.Errorf("EC JWK y: %w", err)
	}
	uncompressed := make([]byte, 1+2*coordSize)
	uncompressed[0] = 0x04
	copy(uncompressed[1:1+coordSize], xp)
	copy(uncompressed[1+coordSize:], yp)
	pub, err := ecdsa.ParseUncompressedPublicKey(curve, uncompressed)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid EC public key: %w", err)
	}
	return pub, coordSize, nil
}

func parseECPrivateJWK(j *jwkData) (*ecdsa.PrivateKey, int, error) {
	pub, coordSize, err := parseECPublicJWK(j)
	if err != nil {
		return nil, 0, err
	}
	db, err := decodeB64URL(j.D)
	if err != nil {
		return nil, 0, fmt.Errorf("EC JWK d: %w", err)
	}
	d := new(big.Int).SetBytes(db)
	if d.Sign() <= 0 || d.Cmp(pub.Curve.Params().N) >= 0 {
		return nil, 0, errors.New("invalid EC private scalar")
	}
	return &ecdsa.PrivateKey{PublicKey: *pub, D: d}, coordSize, nil
}

func ecPublicToJWK(pub *ecdsa.PublicKey) (jwkData, error) {
	crv, coordSize, err := curveNameOf(pub.Curve)
	if err != nil {
		return jwkData{}, err
	}
	return jwkData{
		Kty: "EC",
		Crv: crv,
		X:   encodeB64URL(padBigInt(pub.X, coordSize)),
		Y:   encodeB64URL(padBigInt(pub.Y, coordSize)),
	}, nil
}

func ecPrivateToJWK(priv *ecdsa.PrivateKey) (jwkData, error) {
	j, err := ecPublicToJWK(&priv.PublicKey)
	if err != nil {
		return jwkData{}, err
	}
	_, coordSize, _ := curveNameOf(priv.Curve)
	j.D = encodeB64URL(padBigInt(priv.D, coordSize))
	return j, nil
}

func parseEd25519PublicJWK(j *jwkData) (ed25519.PublicKey, error) {
	if !strings.EqualFold(j.Crv, "Ed25519") {
		return nil, fmt.Errorf("unsupported OKP curve %q", j.Crv)
	}
	xb, err := decodeB64URL(j.X)
	if err != nil {
		return nil, fmt.Errorf("Ed25519 JWK x: %w", err)
	}
	if len(xb) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid Ed25519 public key length %d", len(xb))
	}
	return ed25519.PublicKey(xb), nil
}

func parseEd25519PrivateJWK(j *jwkData) (ed25519.PrivateKey, error) {
	if !strings.EqualFold(j.Crv, "Ed25519") {
		return nil, fmt.Errorf("unsupported OKP curve %q", j.Crv)
	}
	db, err := decodeB64URL(j.D)
	if err != nil {
		return nil, fmt.Errorf("Ed25519 JWK d: %w", err)
	}
	if len(db) != ed25519.SeedSize {
		return nil, fmt.Errorf("invalid Ed25519 private key length %d", len(db))
	}
	return ed25519.NewKeyFromSeed(db), nil
}

func cryptoImportKey(format, keyDataStr, algJSON string) (string, error) {
	var alg cryptoAlgParams
	if algJSON != "" {
		if err := json.Unmarshal([]byte(algJSON), &alg); err != nil {
			return "", fmt.Errorf("importKey alg: %w", err)
		}
	}
	algUpper := strings.ToUpper(strings.TrimSpace(alg.Name))
	var keyType string
	var outJWK jwkData

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "jwk":
		var j jwkData
		if err := json.Unmarshal([]byte(keyDataStr), &j); err != nil {
			return "", fmt.Errorf("importKey jwk: %w", err)
		}
		switch strings.ToUpper(j.Kty) {
		case "RSA":
			if !isRSA(algUpper) {
				return "", fmt.Errorf("importKey: RSA JWK incompatible with algorithm %q", alg.Name)
			}
			if j.D != "" {
				priv, err := parseRSAPrivateJWK(&j)
				if err != nil {
					return "", err
				}
				keyType = "private"
				outJWK = rsaPrivateToJWK(priv)
			} else {
				pub, err := parseRSAPublicJWK(&j)
				if err != nil {
					return "", err
				}
				keyType = "public"
				outJWK = rsaPublicToJWK(pub)
			}
		case "EC":
			if algUpper != "ECDSA" && algUpper != "ECDH" {
				return "", fmt.Errorf("importKey: EC JWK incompatible with algorithm %q", alg.Name)
			}
			if alg.NamedCurve != "" && !strings.EqualFold(alg.NamedCurve, j.Crv) {
				return "", fmt.Errorf("importKey: JWK curve %q does not match %q", j.Crv, alg.NamedCurve)
			}
			if j.D != "" {
				priv, _, err := parseECPrivateJWK(&j)
				if err != nil {
					return "", err
				}
				keyType = "private"
				var cerr error
				outJWK, cerr = ecPrivateToJWK(priv)
				if cerr != nil {
					return "", cerr
				}
			} else {
				pub, _, err := parseECPublicJWK(&j)
				if err != nil {
					return "", err
				}
				keyType = "public"
				var cerr error
				outJWK, cerr = ecPublicToJWK(pub)
				if cerr != nil {
					return "", cerr
				}
			}
		case "OKP":
			if algUpper == "X25519" {
				k, err := x25519FromJWK(&j)
				if err != nil {
					return "", err
				}
				keyType = "public"
				if j.D != "" {
					keyType = "private"
				}
				outJWK = k
				break
			}
			if algUpper != "ED25519" {
				return "", fmt.Errorf("importKey: OKP JWK incompatible with algorithm %q", alg.Name)
			}
			if j.D != "" {
				priv, err := parseEd25519PrivateJWK(&j)
				if err != nil {
					return "", err
				}
				pub := priv.Public().(ed25519.PublicKey)
				keyType = "private"
				outJWK = jwkData{Kty: "OKP", Crv: "Ed25519", X: encodeB64URL(pub), D: encodeB64URL(priv.Seed())}
			} else {
				pub, err := parseEd25519PublicJWK(&j)
				if err != nil {
					return "", err
				}
				keyType = "public"
				outJWK = jwkData{Kty: "OKP", Crv: "Ed25519", X: encodeB64URL(pub)}
			}
		default:
			return "", fmt.Errorf("importKey: unsupported JWK kty %q", j.Kty)
		}

	case "spki":
		der, err := base64.StdEncoding.DecodeString(keyDataStr)
		if err != nil {
			return "", fmt.Errorf("importKey spki: %w", err)
		}
		pubAny, err := x509.ParsePKIXPublicKey(der)
		if err != nil {
			return "", fmt.Errorf("importKey spki: %w", err)
		}
		keyType = "public"
		switch pub := pubAny.(type) {
		case *rsa.PublicKey:
			outJWK = rsaPublicToJWK(pub)
		case *ecdsa.PublicKey:
			outJWK, err = ecPublicToJWK(pub)
			if err != nil {
				return "", err
			}
		case ed25519.PublicKey:
			outJWK = jwkData{Kty: "OKP", Crv: "Ed25519", X: encodeB64URL(pub)}
		case *ecdh.PublicKey:
			outJWK = jwkData{Kty: "OKP", Crv: "X25519", X: encodeB64URL(pub.Bytes())}
		default:
			return "", errors.New("importKey spki: unsupported public key type")
		}
		if err := keyFits(outJWK, algUpper, alg.NamedCurve); err != nil {
			return "", err
		}

	case "pkcs8":
		der, err := base64.StdEncoding.DecodeString(keyDataStr)
		if err != nil {
			return "", fmt.Errorf("importKey pkcs8: %w", err)
		}
		privAny, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return "", fmt.Errorf("importKey pkcs8: %w", err)
		}
		keyType = "private"
		switch priv := privAny.(type) {
		case *rsa.PrivateKey:
			outJWK = rsaPrivateToJWK(priv)
		case *ecdsa.PrivateKey:
			outJWK, err = ecPrivateToJWK(priv)
			if err != nil {
				return "", err
			}
		case ed25519.PrivateKey:
			pub := priv.Public().(ed25519.PublicKey)
			outJWK = jwkData{Kty: "OKP", Crv: "Ed25519", X: encodeB64URL(pub), D: encodeB64URL(priv.Seed())}
		case *ecdh.PrivateKey:
			outJWK = x25519ToJWK(priv)
		default:
			return "", errors.New("importKey pkcs8: unsupported private key type")
		}
		if err := keyFits(outJWK, algUpper, alg.NamedCurve); err != nil {
			return "", err
		}

	case "raw":
		raw, err := base64.StdEncoding.DecodeString(keyDataStr)
		if err != nil {
			return "", fmt.Errorf("importKey raw: %w", err)
		}
		switch algUpper {
		case "ED25519":
			if len(raw) != ed25519.PublicKeySize {
				return "", fmt.Errorf("importKey raw Ed25519: invalid length %d", len(raw))
			}
			keyType = "public"
			outJWK = jwkData{Kty: "OKP", Crv: "Ed25519", X: encodeB64URL(raw)}
		case "X25519":
			if _, err := ecdh.X25519().NewPublicKey(raw); err != nil {
				return "", err
			}
			keyType = "public"
			outJWK = jwkData{Kty: "OKP", Crv: "X25519", X: encodeB64URL(raw)}
		case "ECDSA", "ECDH":
			curve, _, _, err := curveByName(alg.NamedCurve)
			if err != nil {
				return "", err
			}
			pub, err := ecdsa.ParseUncompressedPublicKey(curve, raw)
			if err != nil {
				return "", fmt.Errorf("importKey raw %s: %w", algUpper, err)
			}
			keyType = "public"
			outJWK, err = ecPublicToJWK(pub)
			if err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("importKey raw: unsupported algorithm %q", alg.Name)
		}

	default:
		return "", fmt.Errorf("importKey: unsupported format %q", format)
	}

	res, err := json.Marshal(struct {
		Type string  `json:"type"`
		JWK  jwkData `json:"jwk"`
	}{Type: keyType, JWK: outJWK})
	if err != nil {
		return "", err
	}
	return string(res), nil
}

func cryptoExportKey(format, jwkJSON string) (string, error) {
	var j jwkData
	if err := json.Unmarshal([]byte(jwkJSON), &j); err != nil {
		return "", fmt.Errorf("exportKey jwk: %w", err)
	}
	if j.Crv == "X25519" {
		return exportX25519(format, &j)
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "spki":
		var pubAny any
		var err error
		switch strings.ToUpper(j.Kty) {
		case "RSA":
			pubAny, err = parseRSAPublicJWK(&j)
		case "EC":
			pubAny, _, err = parseECPublicJWK(&j)
		case "OKP":
			pubAny, err = parseEd25519PublicJWK(&j)
		default:
			return "", fmt.Errorf("exportKey spki: unsupported kty %q", j.Kty)
		}
		if err != nil {
			return "", err
		}
		der, err := x509.MarshalPKIXPublicKey(pubAny)
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(der), nil

	case "pkcs8":
		var privAny any
		var err error
		switch strings.ToUpper(j.Kty) {
		case "RSA":
			privAny, err = parseRSAPrivateJWK(&j)
		case "EC":
			privAny, _, err = parseECPrivateJWK(&j)
		case "OKP":
			privAny, err = parseEd25519PrivateJWK(&j)
		default:
			return "", fmt.Errorf("exportKey pkcs8: unsupported kty %q", j.Kty)
		}
		if err != nil {
			return "", err
		}
		der, err := x509.MarshalPKCS8PrivateKey(privAny)
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(der), nil

	case "raw":
		switch strings.ToUpper(j.Kty) {
		case "OKP":
			pub, err := parseEd25519PublicJWK(&j)
			if err != nil {
				return "", err
			}
			return base64.StdEncoding.EncodeToString(pub), nil
		case "EC":
			pub, _, err := parseECPublicJWK(&j)
			if err != nil {
				return "", err
			}
			raw, err := pub.Bytes()
			if err != nil {
				return "", err
			}
			return base64.StdEncoding.EncodeToString(raw), nil
		default:
			return "", fmt.Errorf("exportKey raw: unsupported kty %q", j.Kty)
		}
	default:
		return "", fmt.Errorf("exportKey: unsupported format %q", format)
	}
}

func cryptoGenerateKey(algJSON string) (string, error) {
	var alg cryptoAlgParams
	if err := json.Unmarshal([]byte(algJSON), &alg); err != nil {
		return "", fmt.Errorf("generateKey alg: %w", err)
	}
	var pubJWK, privJWK jwkData
	switch strings.ToUpper(strings.TrimSpace(alg.Name)) {
	case "ECDSA", "ECDH":
		// An ECDH key pair is the same P-curve key as ECDSA; only its
		// usages (deriveKey/deriveBits) differ, and those live in JS.
		curve, _, _, err := curveByName(alg.NamedCurve)
		if err != nil {
			return "", err
		}
		priv, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			return "", err
		}
		pubJWK, err = ecPublicToJWK(&priv.PublicKey)
		if err != nil {
			return "", err
		}
		privJWK, err = ecPrivateToJWK(priv)
		if err != nil {
			return "", err
		}
	case "ED25519":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		pubJWK = jwkData{Kty: "OKP", Crv: "Ed25519", X: encodeB64URL(pub)}
		privJWK = jwkData{Kty: "OKP", Crv: "Ed25519", X: encodeB64URL(pub), D: encodeB64URL(priv.Seed())}
	case "X25519":
		priv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		privJWK = x25519ToJWK(priv)
		pubJWK = privJWK
		pubJWK.D = ""
	case "RSASSA-PKCS1-V1_5", "RSA-PSS", "RSA-OAEP":
		bits := alg.ModulusLen
		if bits == 0 {
			bits = 2048
		}
		if bits < 1024 || bits > 4096 {
			return "", fmt.Errorf("generateKey RSA: unsupported modulusLength %d", bits)
		}
		priv, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			return "", err
		}
		pubJWK = rsaPublicToJWK(&priv.PublicKey)
		privJWK = rsaPrivateToJWK(priv)
	default:
		return "", fmt.Errorf("generateKey: unsupported algorithm %q", alg.Name)
	}
	res, err := json.Marshal(struct {
		PublicJWK  jwkData `json:"publicJwk"`
		PrivateJWK jwkData `json:"privateJwk"`
	}{PublicJWK: pubJWK, PrivateJWK: privJWK})
	if err != nil {
		return "", err
	}
	return string(res), nil
}

func cryptoSign(algJSON, jwkJSON, dataB64 string) (string, error) {
	var alg cryptoAlgParams
	if err := json.Unmarshal([]byte(algJSON), &alg); err != nil {
		return "", fmt.Errorf("sign alg: %w", err)
	}
	var j jwkData
	if err := json.Unmarshal([]byte(jwkJSON), &j); err != nil {
		return "", fmt.Errorf("sign jwk: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(dataB64)
	if err != nil {
		return "", fmt.Errorf("sign data: %w", err)
	}
	switch strings.ToUpper(strings.TrimSpace(alg.Name)) {
	case "RSASSA-PKCS1-V1_5":
		priv, err := parseRSAPrivateJWK(&j)
		if err != nil {
			return "", err
		}
		ch, h, err := cryptoHashAlg(alg.Hash)
		if err != nil {
			return "", err
		}
		_, _ = h.Write(data)
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, ch, h.Sum(nil))
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(sig), nil

	case "RSA-PSS":
		priv, err := parseRSAPrivateJWK(&j)
		if err != nil {
			return "", err
		}
		ch, h, err := cryptoHashAlg(alg.Hash)
		if err != nil {
			return "", err
		}
		_, _ = h.Write(data)
		opts := &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: ch}
		if alg.SaltLength != nil && *alg.SaltLength >= 0 {
			opts.SaltLength = *alg.SaltLength
		}
		sig, err := rsa.SignPSS(rand.Reader, priv, ch, h.Sum(nil), opts)
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(sig), nil

	case "ECDSA":
		priv, coordSize, err := parseECPrivateJWK(&j)
		if err != nil {
			return "", err
		}
		hName := alg.Hash
		if hName == "" {
			hName = defaultHashForCurve(j.Crv)
		}
		_, h, err := cryptoHashAlg(hName)
		if err != nil {
			return "", err
		}
		_, _ = h.Write(data)
		rVal, sVal, err := ecdsa.Sign(rand.Reader, priv, h.Sum(nil))
		if err != nil {
			return "", err
		}
		sig := make([]byte, 2*coordSize)
		rVal.FillBytes(sig[:coordSize])
		sVal.FillBytes(sig[coordSize:])
		return base64.StdEncoding.EncodeToString(sig), nil

	case "ED25519":
		priv, err := parseEd25519PrivateJWK(&j)
		if err != nil {
			return "", err
		}
		sig := ed25519.Sign(priv, data)
		return base64.StdEncoding.EncodeToString(sig), nil

	default:
		return "", fmt.Errorf("sign: unsupported algorithm %q", alg.Name)
	}
}

func cryptoVerify(algJSON, jwkJSON, sigB64, dataB64 string) (bool, error) {
	var alg cryptoAlgParams
	if err := json.Unmarshal([]byte(algJSON), &alg); err != nil {
		return false, fmt.Errorf("verify alg: %w", err)
	}
	var j jwkData
	if err := json.Unmarshal([]byte(jwkJSON), &j); err != nil {
		return false, fmt.Errorf("verify jwk: %w", err)
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return false, fmt.Errorf("verify sig: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(dataB64)
	if err != nil {
		return false, fmt.Errorf("verify data: %w", err)
	}
	switch strings.ToUpper(strings.TrimSpace(alg.Name)) {
	case "RSASSA-PKCS1-V1_5":
		pub, err := parseRSAPublicJWK(&j)
		if err != nil {
			return false, err
		}
		ch, h, err := cryptoHashAlg(alg.Hash)
		if err != nil {
			return false, err
		}
		_, _ = h.Write(data)
		return rsa.VerifyPKCS1v15(pub, ch, h.Sum(nil), sig) == nil, nil

	case "RSA-PSS":
		pub, err := parseRSAPublicJWK(&j)
		if err != nil {
			return false, err
		}
		ch, h, err := cryptoHashAlg(alg.Hash)
		if err != nil {
			return false, err
		}
		_, _ = h.Write(data)
		opts := &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthAuto, Hash: ch}
		if alg.SaltLength != nil && *alg.SaltLength >= 0 {
			opts.SaltLength = *alg.SaltLength
		}
		return rsa.VerifyPSS(pub, ch, h.Sum(nil), sig, opts) == nil, nil

	case "ECDSA":
		pub, coordSize, err := parseECPublicJWK(&j)
		if err != nil {
			return false, err
		}
		if len(sig) != 2*coordSize {
			return false, nil
		}
		hName := alg.Hash
		if hName == "" {
			hName = defaultHashForCurve(j.Crv)
		}
		_, h, err := cryptoHashAlg(hName)
		if err != nil {
			return false, err
		}
		_, _ = h.Write(data)
		rVal := new(big.Int).SetBytes(sig[:coordSize])
		sVal := new(big.Int).SetBytes(sig[coordSize:])
		return ecdsa.Verify(pub, h.Sum(nil), rVal, sVal), nil

	case "ED25519":
		pub, err := parseEd25519PublicJWK(&j)
		if err != nil {
			return false, err
		}
		if len(sig) != ed25519.SignatureSize {
			return false, nil
		}
		return ed25519.Verify(pub, data, sig), nil

	default:
		return false, fmt.Errorf("verify: unsupported algorithm %q", alg.Name)
	}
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

// cryptoDeriveBits implements SubtleCrypto.deriveBits for ECDH (keyStr is
// the private JWK, peerStr the peer's public JWK), HKDF and PBKDF2 (keyStr
// is the base64 secret). bits 0 means the whole ECDH shared secret; other
// lengths must be a multiple of 8 and no longer than the output can be.
func cryptoDeriveBits(algJSON, keyStr, peerStr string, bits int) (string, error) {
	var alg cryptoAlgParams
	if err := json.Unmarshal([]byte(algJSON), &alg); err != nil {
		return "", fmt.Errorf("deriveBits alg: %w", err)
	}
	if bits < 0 || bits%8 != 0 {
		return "", fmt.Errorf("deriveBits: length %d is not a multiple of 8", bits)
	}
	var out []byte
	switch strings.ToUpper(strings.TrimSpace(alg.Name)) {
	case "ECDH":
		var priv, peer jwkData
		if err := json.Unmarshal([]byte(keyStr), &priv); err != nil {
			return "", fmt.Errorf("deriveBits ECDH key: %w", err)
		}
		if err := json.Unmarshal([]byte(peerStr), &peer); err != nil {
			return "", fmt.Errorf("deriveBits ECDH public: %w", err)
		}
		if !strings.EqualFold(priv.Crv, peer.Crv) {
			return "", fmt.Errorf("deriveBits ECDH: curve %q does not match %q", priv.Crv, peer.Crv)
		}
		sk, _, err := parseECPrivateJWK(&priv)
		if err != nil {
			return "", err
		}
		pk, _, err := parseECPublicJWK(&peer)
		if err != nil {
			return "", err
		}
		esk, err := sk.ECDH()
		if err != nil {
			return "", err
		}
		epk, err := pk.ECDH()
		if err != nil {
			return "", err
		}
		secret, err := esk.ECDH(epk)
		if err != nil {
			return "", err
		}
		if bits == 0 {
			bits = len(secret) * 8
		}
		if bits > len(secret)*8 {
			return "", fmt.Errorf("deriveBits ECDH: length %d exceeds %d", bits, len(secret)*8)
		}
		out = secret[:bits/8]
	case "X25519":
		var priv, peer jwkData
		if err := errors.Join(json.Unmarshal([]byte(keyStr), &priv), json.Unmarshal([]byte(peerStr), &peer)); err != nil {
			return "", err
		}
		d, err := decodeB64URL(priv.D)
		if err != nil {
			return "", err
		}
		x, err := decodeB64URL(peer.X)
		if err != nil {
			return "", err
		}
		sk, err := ecdh.X25519().NewPrivateKey(d)
		if err != nil {
			return "", err
		}
		pk, err := ecdh.X25519().NewPublicKey(x)
		if err != nil {
			return "", err
		}
		secret, err := sk.ECDH(pk)
		if err != nil {
			return "", err
		}
		if bits == 0 || bits > len(secret)*8 {
			return "", fmt.Errorf("deriveBits X25519: length %d", bits)
		}
		out = secret[:bits/8]
	case "HKDF", "PBKDF2":
		if bits == 0 {
			return "", errors.New("deriveBits: length required")
		}
		secret, err := base64.StdEncoding.DecodeString(keyStr)
		if err != nil {
			return "", fmt.Errorf("deriveBits key: %w", err)
		}
		salt, err := base64.StdEncoding.DecodeString(alg.Salt)
		if err != nil {
			return "", fmt.Errorf("deriveBits salt: %w", err)
		}
		hf, err := hashFunc(alg.Hash)
		if err != nil {
			return "", err
		}
		if strings.EqualFold(alg.Name, "HKDF") {
			info, err := base64.StdEncoding.DecodeString(alg.Info)
			if err != nil {
				return "", fmt.Errorf("deriveBits info: %w", err)
			}
			out, err = hkdf.Key(hf, secret, salt, string(info), bits/8)
			if err != nil {
				return "", err
			}
		} else {
			if alg.Iterations <= 0 {
				return "", errors.New("deriveBits PBKDF2: iterations must be positive")
			}
			out, err = pbkdf2.Key(hf, string(secret), salt, alg.Iterations, bits/8)
			if err != nil {
				return "", err
			}
		}
	default:
		return "", fmt.Errorf("deriveBits: unsupported algorithm %q", alg.Name)
	}
	return base64.StdEncoding.EncodeToString(out), nil
}
