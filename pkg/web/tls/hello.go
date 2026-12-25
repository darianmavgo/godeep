package tls

import (
	"bytes"
	"crypto/ecdh"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/andybalholm/brotli"
	"golang.org/x/crypto/cryptobyte"
)

// This file is godeep's: a ClientHello as BoringSSL writes it for Chromium,
// and what a server may answer to the parts of it that Go doesn't have. The
// other files are Go's, see README.md; without a Hello they do what Go does.

// Extensions that Go's crypto/tls doesn't have.
const (
	extensionServerPadding       uint16 = 0x12e0 // draft: how much padding the server is to send
	extensionCompressCertificate uint16 = 27     // RFC 8879
	extensionApplicationSettings uint16 = 17613  // draft-vvv-tls-alps
	extensionTrustAnchors        uint16 = 0xca34 // draft-ietf-tls-trust-anchor-ids

	typeCompressedCertificate uint8 = 25

	brotliCertificate = 2
	maxCertificates   = 100 << 10 // BoringSSL's SSL_MAX_CERT_LIST_DEFAULT
)

// Hello is what a ClientHello offers, and in which form.
type Hello struct {
	Ciphers    []uint16 // those of TLS 1.3 too, in order
	Groups     []CurveID
	KeyShares  []CurveID // of the first hello
	Signatures []SignatureScheme
	Extensions []uint16 // sent in another order for each connection
	// TrustAnchors are the ids of roots and intermediates that the client has,
	// each after its length. Intermediates has the certificates that a server
	// may leave out for that; they are trusted only through a root.
	TrustAnchors  []byte
	Intermediates []*x509.Certificate
	// Settings has the protocols with application settings.
	Settings []string
	// QUIC marks a hello for QUIC, which has only TLS 1.3 and no GREASE.
	QUIC bool
}

// needed are the extensions without which there is no handshake.
var needed = []uint16{extensionServerName, extensionSupportedCurves, extensionSignatureAlgorithms, extensionSupportedVersions, extensionKeyShare, extensionExtendedMasterSecret, extensionRenegotiationInfo}

// Check says whether this package can do everything that h offers.
func (h *Hello) Check() error {
	for _, id := range needed {
		if h.QUIC && (id == extensionExtendedMasterSecret || id == extensionRenegotiationInfo) {
			continue
		}
		if !slices.Contains(h.Extensions, id) {
			return fmt.Errorf("tls: the hello has no extension %d", id)
		}
	}
	known := []uint16{extensionStatusRequest, extensionSupportedPoints, extensionALPN, extensionSCT, extensionSessionTicket, extensionPSKModes,
		extensionEncryptedClientHello, extensionServerPadding, extensionCompressCertificate, extensionApplicationSettings, extensionTrustAnchors}
	for i, id := range h.Extensions {
		if !slices.Contains(needed, id) && !slices.Contains(known, id) || slices.Contains(h.Extensions[:i], id) {
			return fmt.Errorf("tls: the hello can't have the extension %d", id)
		}
	}
	if len(h.Ciphers) == 0 || len(h.Signatures) == 0 || len(h.Groups) == 0 || len(h.KeyShares) == 0 {
		return errors.New("tls: the hello has an empty list")
	}
	for _, id := range h.Ciphers {
		if cipherSuiteByID(id) == nil && cipherSuiteTLS13ByID(id) == nil || h.QUIC && cipherSuiteTLS13ByID(id) == nil {
			return fmt.Errorf("tls: the hello can't have the cipher suite %04x", id)
		}
	}
	for _, id := range h.Groups {
		if _, err := keyExchangeForCurveID(id); err != nil {
			return fmt.Errorf("tls: the hello can't have the group %04x", uint16(id))
		}
	}
	for _, id := range h.KeyShares {
		if !slices.Contains(h.Groups, id) {
			return fmt.Errorf("tls: the hello has a share of the group %04x and not the group", uint16(id))
		}
	}
	all := defaultSupportedSignatureAlgorithms()
	for _, id := range h.Signatures {
		if !slices.Contains(all, id) || id == PKCS1WithSHA1 || id == ECDSAWithSHA1 {
			return fmt.Errorf("tls: the hello can't have the signature algorithm %04x", uint16(id))
		}
	}
	if len(h.TrustAnchors) > 0 {
		for s := cryptobyte.String(h.TrustAnchors); !s.Empty(); {
			var id cryptobyte.String
			if !s.ReadUint8LengthPrefixed(&id) || id.Empty() {
				return errors.New("tls: the hello's trust anchors aren't a list")
			}
		}
	}
	return nil
}

// shape is the form of one connection's hellos. Its random parts stay the same
// if the server asks for a second one.
type shape struct {
	h                                              *Hello
	order                                          []uint16
	cipher, group, first, last, version, signature uint16 // GREASE, RFC 8701
	falseECH                                       []byte
	again                                          bool // the key share is what the server asked for
}

func (h *Hello) shape(rand io.Reader) (*shape, error) {
	more := []uint16{extensionCookie}
	if h.QUIC { // early data if there is any
		more = []uint16{extensionQUICTransportParameters, extensionCookie, extensionEarlyData}
	}
	seed := make([]byte, 8+4*(len(h.Extensions)+len(more)))
	if _, err := io.ReadFull(rand, seed); err != nil {
		return nil, errors.New("tls: short read from Rand: " + err.Error())
	}
	grease := func(i int) uint16 { return uint16(seed[i]&0xf0|0x0a) * 0x101 }
	s := &shape{h: h, cipher: grease(0), group: grease(1), first: grease(2), last: grease(3), version: grease(4), signature: grease(5)}
	if s.first == s.last {
		s.last ^= 0x1010
	}
	s.order = append(slices.Clone(h.Extensions), more...)
	for i := len(s.order) - 1; i > 0; i-- {
		b := seed[8+4*(i-1):]
		j := (uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24) % uint32(i+1)
		s.order[i], s.order[j] = s.order[j], s.order[i]
	}

	// An encrypted hello for nobody, as long as a real one may be.
	key, err := ecdh.X25519().GenerateKey(rand)
	if err != nil {
		return nil, err
	}
	payload := make([]byte, 32*(4+int(seed[7])%4)+16)
	if _, err := io.ReadFull(rand, payload); err != nil {
		return nil, errors.New("tls: short read from Rand: " + err.Error())
	}
	var b cryptobyte.Builder
	b.AddUint8(0)  // an outer one
	b.AddUint16(1) // HKDF-SHA256
	b.AddUint16(1) // AES-128-GCM
	b.AddUint8(seed[6])
	b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(key.PublicKey().Bytes()) })
	b.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(payload) })
	s.falseECH, err = b.Bytes()
	return s, err
}

// put has hello offer what c's Hello says, instead of what Go would.
func (h *Hello) put(c *Config, hello *clientHelloMsg) (keys map[CurveID]*keySharePrivateKeys, err error) {
	if err := h.Check(); err != nil {
		return nil, err
	}
	if hello.shape, err = h.shape(c.rand()); err != nil {
		return nil, err
	}
	hello.cipherSuites = slices.Clone(h.Ciphers)
	hello.supportedCurves = slices.Clone(h.Groups)
	hello.supportedSignatureAlgorithms = slices.Clone(h.Signatures)
	hello.supportedSignatureAlgorithmsCert = nil
	hello.ticketSupported = !h.QUIC
	hello.pskModes = []uint8{pskModeDHE}
	keys, hello.keyShares = map[CurveID]*keySharePrivateKeys{}, nil
	for _, group := range h.KeyShares {
		ke, err := keyExchangeForCurveID(group)
		if err != nil {
			return nil, err
		}
		key, shares, err := ke.keyShares(c.rand())
		if err != nil {
			return nil, err
		}
		keys[group] = key
		hello.keyShares = append(hello.keyShares, shares[0])
	}
	return keys, nil
}

// ciphers are m's with the GREASE one first.
func (s *shape) ciphers(m []uint16) []uint16 {
	if s.h.QUIC {
		return m
	}
	return append([]uint16{s.cipher}, m...)
}

// arrange makes of Go's extensions those of BoringSSL.
func (s *shape) arrange(m *clientHelloMsg, ours []byte) ([]byte, error) {
	bodies := map[uint16][]byte{}
	for in := cryptobyte.String(ours); !in.Empty(); {
		var id uint16
		var body cryptobyte.String
		if !in.ReadUint16(&id) || !in.ReadUint16LengthPrefixed(&body) {
			return nil, errors.New("tls: internal error: extensions")
		}
		bodies[id] = body
	}
	// with puts a value at the start of a body's list.
	with := func(id uint16, sizes int, first ...byte) {
		list := bodies[id][sizes:]
		n := len(first) + len(list)
		b := []byte{byte(n)}
		if sizes == 2 {
			b = []byte{byte(n >> 8), byte(n)}
		}
		bodies[id] = slices.Concat(b, first, list)
	}
	two := func(v uint16) []byte { return []byte{byte(v >> 8), byte(v)} }
	if !s.h.QUIC {
		with(extensionSupportedCurves, 2, two(s.group)...)
		with(extensionSignatureAlgorithms, 2, two(s.signature)...)
		with(extensionSupportedVersions, 1, two(s.version)...)
		if !s.again {
			with(extensionKeyShare, 2, append(two(s.group), 0, 1, 0)...)
		}
	}
	bodies[extensionEncryptedClientHello] = s.falseECH
	bodies[extensionServerPadding] = []byte{0, 0}
	bodies[extensionCompressCertificate] = []byte{2, 0, brotliCertificate}
	if len(s.h.TrustAnchors) > 0 {
		bodies[extensionTrustAnchors] = append(two(uint16(len(s.h.TrustAnchors))), s.h.TrustAnchors...)
	}
	var protocols []byte
	for _, p := range s.h.Settings {
		if slices.Contains(m.alpnProtocols, p) {
			protocols = append(append(protocols, byte(len(p))), p...)
		}
	}
	if protocols != nil {
		bodies[extensionApplicationSettings] = append(two(uint16(len(protocols))), protocols...)
	}

	var out cryptobyte.Builder
	add := func(id uint16, body []byte) {
		out.AddUint16(id)
		out.AddUint16LengthPrefixed(func(out *cryptobyte.Builder) { out.AddBytes(body) })
	}
	if !s.h.QUIC {
		add(s.first, nil)
	}
	for _, id := range s.order {
		if body, ok := bodies[id]; ok {
			add(id, body)
		}
	}
	if !s.h.QUIC {
		add(s.last, []byte{0})
	}
	if psk, ok := bodies[extensionPreSharedKey]; ok { // the last one, always
		add(extensionPreSharedKey, psk)
	}
	return out.Bytes()
}

// offers says whether the hello had an extension.
func (m *clientHelloMsg) offers(id uint16) bool {
	return m.shape != nil && slices.Contains(m.shape.h.Extensions, id)
}

// answered looks at what the server says to a Hello's own extensions.
func (hs *clientHandshakeStateTLS13) answered(ee *encryptedExtensionsMsg) error {
	c := hs.c
	refuse := func(why string) error {
		c.sendAlert(alertUnsupportedExtension)
		return errors.New("tls: server sent " + why)
	}
	if ee.serverPadding != nil && (!hs.hello.offers(extensionServerPadding) || len(ee.serverPadding) != 0) {
		return refuse("padding that wasn't asked for")
	}
	if ee.applicationSettings == nil {
		return nil
	}
	if !hs.hello.offers(extensionApplicationSettings) || !slices.Contains(hs.hello.shape.h.Settings, ee.alpnProtocol) {
		return refuse("application settings for a protocol without them")
	}
	c.applicationSettings = ee.applicationSettings
	return nil
}

// sendSettings answers the server's application settings with the client's,
// which are empty, as Chromium's are.
func (hs *clientHandshakeStateTLS13) sendSettings() error {
	if hs.c.applicationSettings == nil {
		return nil
	}
	_, err := hs.c.writeHandshakeRecord(&encryptedExtensionsMsg{applicationSettings: []byte{}}, hs.transcript)
	return err
}

// ApplicationSettings are those the server sent, nil if it sent none.
func (c *Conn) ApplicationSettings() []byte {
	c.handshakeMutex.Lock()
	defer c.handshakeMutex.Unlock()
	return c.applicationSettings
}

// compressedCertificateMsg is a Certificate message made smaller, RFC 8879.
type compressedCertificateMsg struct {
	original  []byte
	algorithm uint16
	size      uint32
	data      []byte
}

func (m *compressedCertificateMsg) marshal() ([]byte, error) {
	var b cryptobyte.Builder
	b.AddUint8(typeCompressedCertificate)
	b.AddUint24LengthPrefixed(func(b *cryptobyte.Builder) {
		b.AddUint16(m.algorithm)
		b.AddUint24(m.size)
		b.AddUint24LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(m.data) })
	})
	return b.Bytes()
}

func (m *compressedCertificateMsg) unmarshal(data []byte) bool {
	*m = compressedCertificateMsg{original: data}
	s := cryptobyte.String(data)
	var body cryptobyte.String
	if !s.Skip(4) || !s.ReadUint16(&m.algorithm) || !s.ReadUint24(&m.size) || !s.ReadUint24LengthPrefixed(&body) || body.Empty() || !s.Empty() {
		return false
	}
	m.data = body
	return true
}

func (m *compressedCertificateMsg) originalBytes() []byte { return m.original }

// certificate undoes the compression. The size is limited before anything is
// read, and has to be exactly the one announced.
func (m *compressedCertificateMsg) certificate() (*certificateMsgTLS13, error) {
	if m.algorithm != brotliCertificate {
		return nil, errors.New("tls: server compressed its certificate in a way that wasn't offered")
	}
	if m.size > maxCertificates {
		return nil, fmt.Errorf("tls: server's certificate has %d bytes, more than %d", m.size, maxCertificates)
	}
	msg := append(make([]byte, 0, 4+m.size), typeCertificate, byte(m.size>>16), byte(m.size>>8), byte(m.size))
	b := bytes.NewBuffer(msg)
	n, err := io.Copy(b, io.LimitReader(brotli.NewReader(bytes.NewReader(m.data)), int64(m.size)+1))
	if err != nil || n != int64(m.size) {
		return nil, errors.New("tls: server's compressed certificate is damaged")
	}
	out := new(certificateMsgTLS13)
	if !out.unmarshal(b.Bytes()) {
		return nil, errors.New("tls: server's compressed certificate isn't one")
	}
	return out, nil
}

// known adds the intermediates that the server was told it can leave out.
func (h *Hello) known(pool *x509.CertPool) {
	if h == nil {
		return
	}
	for _, c := range h.Intermediates {
		pool.AddCert(c)
	}
}
