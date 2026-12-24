package wiretap

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"
)

// Keys are the secrets of a key log: by label and client random.
type Keys map[string][]byte

// ParseKeys reads a key log (SSLKEYLOGFILE).
func ParseKeys(log []byte) Keys {
	k := Keys{}
	for line := range strings.Lines(string(log)) {
		f := strings.Fields(line)
		if len(f) != 3 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if secret, err := hex.DecodeString(f[2]); err == nil {
			k[f[0]+" "+strings.ToLower(f[1])] = secret
		}
	}
	return k
}

type suite struct {
	name   string
	key    int
	sha384 bool
	chacha bool
}

var suites = map[uint16]suite{
	0x1301: {"TLS_AES_128_GCM_SHA256", 16, false, false},
	0x1302: {"TLS_AES_256_GCM_SHA384", 32, true, false},
	0x1303: {"TLS_CHACHA20_POLY1305_SHA256", 32, false, true},
	0xc02f: {"ECDHE_RSA_WITH_AES_128_GCM_SHA256", 16, false, false},
	0xc030: {"ECDHE_RSA_WITH_AES_256_GCM_SHA384", 32, true, false},
	0xc02b: {"ECDHE_ECDSA_WITH_AES_128_GCM_SHA256", 16, false, false},
	0xc02c: {"ECDHE_ECDSA_WITH_AES_256_GCM_SHA384", 32, true, false},
	0xcca8: {"ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256", 32, false, true},
	0xcca9: {"ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256", 32, false, true},
}

func (s suite) hash() func() hash.Hash {
	if s.sha384 {
		return sha512.New384
	}
	return sha256.New
}

func (s suite) aead(key []byte) (cipher.AEAD, error) {
	if s.chacha {
		return chacha20poly1305.New(key)
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// expand is HKDF-Expand-Label without a context (RFC 8446, 7.1).
func (s suite) expand(secret []byte, label string, n int) ([]byte, error) {
	label = "tls13 " + label
	info := append([]byte{byte(n >> 8), byte(n), byte(len(label))}, label...)
	return hkdf.Expand(s.hash(), secret, string(append(info, 0)), n)
}

type opener struct {
	suite  suite
	secret []byte // TLS 1.3
	aead   cipher.AEAD
	iv     []byte
	seq    uint64
	old    bool // TLS 1.2
}

func open13(s suite, secret []byte) (*opener, error) {
	if secret == nil {
		return nil, errors.New("the key log lacks a secret of this connection")
	}
	key, err := s.expand(secret, "key", s.key)
	if err != nil {
		return nil, err
	}
	iv, err := s.expand(secret, "iv", 12)
	if err != nil {
		return nil, err
	}
	a, err := s.aead(key)
	return &opener{suite: s, secret: secret, aead: a, iv: iv}, err
}

// open gives the content of a record and its type.
func (o *opener) open(head, body []byte) ([]byte, byte, error) {
	nonce := make([]byte, 12)
	copy(nonce, o.iv)
	aad, typ := head, head[0]
	if o.old {
		if !o.suite.chacha {
			if len(body) < 8 {
				return nil, 0, errors.New("a record that is too short")
			}
			copy(nonce[4:], body[:8])
			body = body[8:]
		}
		aad = binary.BigEndian.AppendUint64(nil, o.seq)
		aad = append(aad, head[0], head[1], head[2])
		aad = binary.BigEndian.AppendUint16(aad, uint16(max(0, len(body)-o.aead.Overhead())))
	}
	if !o.old || o.suite.chacha {
		for i := range 8 {
			nonce[4+i] ^= byte(o.seq >> (56 - 8*i))
		}
	}
	p, err := o.aead.Open(nil, nonce, body, aad)
	if err != nil {
		return nil, 0, err
	}
	o.seq++
	if !o.old {
		p = bytes.TrimRight(p, "\x00")
		if len(p) == 0 {
			return nil, 0, errors.New("a record of zeros")
		}
		p, typ = p[:len(p)-1], p[len(p)-1]
	}
	return p, typ, nil
}

// Session is what a TLS connection carried.
type Session struct {
	Version, Cipher string
	Hello           []byte // the client's first message
	Out, In         Stream
}

type record struct {
	at         int
	head, body []byte
}

func records(b []byte) (out []record) {
	for at := 0; len(b)-at >= 5; {
		n := int(b[at+3])<<8 | int(b[at+4])
		if len(b) < at+5+n {
			break // the connection ended in it
		}
		out = append(out, record{at, b[at : at+5], b[at+5 : at+5+n]})
		at += 5 + n
	}
	return out
}

// helloAgain is the random of a ServerHello that asks for another ClientHello.
var helloAgain, _ = hex.DecodeString("cf21ad74e59a6111be1d8c021e65b891c2a211167abb8c5e079e09e2c8a8339c")

// Open reads the TLS connection c with keys.
func Open(c *Conn, keys Keys) (*Session, error) {
	s := &Session{Hello: FirstHandshake(c.Out.Data)}
	if s.Hello == nil {
		return s, errors.New("no ClientHello")
	}
	in := records(c.In.Data)
	var server []byte
	for _, r := range in {
		if r.head[0] != 22 {
			continue
		}
		if hs := FirstHandshake(c.In.Data[r.at:]); hs != nil && len(hs) > 40 && hs[0] == 2 && !bytes.Equal(hs[6:38], helloAgain) {
			server = hs
			break
		}
	}
	if server == nil {
		return s, errors.New("the server didn't answer the ClientHello")
	}
	exts, ok := helloExtensions(server, false)
	if !ok {
		return s, errors.New("a ServerHello that can't be read")
	}
	at := 38 + 1 + int(server[38])
	id := binary.BigEndian.Uint16(server[at:])
	u, ok := suites[id]
	if !ok {
		return s, fmt.Errorf("cipher suite %04x can't be read", id)
	}
	s.Cipher = u.name
	if len(records(c.Out.Data)) == 1 {
		return s, errors.New("the browser gave the connection up during the handshake")
	}
	random := hex.EncodeToString(s.Hello[6:38])
	if v := exts[43]; len(v) == 2 && v[0] == 3 && v[1] == 4 {
		s.Version = "TLS 1.3"
		get := func(label string) []byte { return keys[label+" "+random] }
		return s, errors.Join(
			read13(&c.In, &s.In, u, nil, get("SERVER_HANDSHAKE_TRAFFIC_SECRET"), get("SERVER_TRAFFIC_SECRET_0")),
			read13(&c.Out, &s.Out, u, get("CLIENT_EARLY_TRAFFIC_SECRET"), get("CLIENT_HANDSHAKE_TRAFFIC_SECRET"), get("CLIENT_TRAFFIC_SECRET_0")))
	}
	s.Version = "TLS 1.2"
	master := keys["CLIENT_RANDOM "+random]
	if master == nil {
		return s, errors.New("the key log lacks this connection")
	}
	iv := 4
	if u.chacha {
		iv = 12
	}
	seed := append(append([]byte("key expansion"), server[6:38]...), s.Hello[6:38]...)
	block := prf(u.hash(), master, seed, 2*(u.key+iv))
	part := func(i, n int) []byte { return block[i : i+n] }
	return s, errors.Join(
		read12(&c.Out, &s.Out, u, part(0, u.key), part(2*u.key, iv)),
		read12(&c.In, &s.In, u, part(u.key, u.key), part(2*u.key+iv, iv)))
}

func read13(raw, plain *Stream, u suite, early, handshake, app []byte) error {
	o, err := open13(u, handshake)
	if err != nil {
		return err
	}
	var before *opener
	if early != nil {
		if before, err = open13(u, early); err != nil {
			return err
		}
	}
	var messages []byte
	for _, r := range records(raw.Data) {
		if r.head[0] != 23 {
			continue
		}
		var p []byte
		var typ byte
		if before != nil {
			if p, typ, err = before.open(r.head, r.body); err != nil {
				before = nil // refused, or over
			}
		}
		if before == nil {
			if p, typ, err = o.open(r.head, r.body); err != nil {
				return fmt.Errorf("record at %d: %w", r.at, err)
			}
		}
		if typ == 23 {
			plain.add(p, raw.At(r.at))
		}
		if typ != 22 {
			continue
		}
		messages = append(messages, p...)
		for len(messages) >= 4 {
			n := 4 + int(messages[1])<<16 + int(messages[2])<<8 + int(messages[3])
			if len(messages) < n {
				break
			}
			switch messages[0] {
			case 20: // Finished
				o, err = open13(u, app)
			case 24: // KeyUpdate
				var next []byte
				if next, err = u.expand(o.secret, "traffic upd", u.hash()().Size()); err == nil {
					o, err = open13(u, next)
				}
			}
			if err != nil {
				return err
			}
			messages = messages[n:]
		}
	}
	return nil
}

func read12(raw, plain *Stream, u suite, key, iv []byte) error {
	a, err := u.aead(key)
	if err != nil {
		return err
	}
	o := &opener{suite: u, aead: a, iv: iv, old: true}
	on := false
	for _, r := range records(raw.Data) {
		if r.head[0] == 20 {
			on = true
			continue
		}
		if !on {
			continue
		}
		p, typ, err := o.open(r.head, r.body)
		if err != nil {
			return fmt.Errorf("record at %d: %w", r.at, err)
		}
		if typ == 23 {
			plain.add(p, raw.At(r.at))
		}
	}
	return nil
}

// prf is TLS 1.2's P_hash (RFC 5246, 5).
func prf(h func() hash.Hash, secret, seed []byte, n int) (out []byte) {
	mac := func(b ...[]byte) []byte {
		m := hmac.New(h, secret)
		for _, p := range b {
			m.Write(p)
		}
		return m.Sum(nil)
	}
	for a := mac(seed); len(out) < n; a = mac(a) {
		out = append(out, mac(a, seed)...)
	}
	return out[:n]
}
