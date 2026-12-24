package wire

import (
	"context"
	stdtls "crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"

	"godeep/pkg/web/mode"
	"godeep/pkg/web/tls"
)

// theirs are the intermediates of Chromium 162's root store that have a trust
// anchor id (net/data/ssl/chrome_root_store): a server that is told of them
// may leave them out.
//
//go:embed intermediates.pem
var theirs []byte

var intermediates = sync.OnceValues(func() (out []*x509.Certificate, err error) {
	for rest := theirs; ; {
		var p *pem.Block
		if p, rest = pem.Decode(rest); p == nil {
			return out, nil
		}
		c, err := x509.ParseCertificate(p.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
})

var extensionNames = map[string]uint16{
	"server_name": 0, "status_request": 5, "supported_groups": 10, "ec_point_formats": 11, "signature_algorithms": 13, "alpn": 16,
	"signed_certificate_timestamp": 18, "extended_master_secret": 23, "compress_certificate": 27, "session_ticket": 35, "supported_versions": 43,
	"psk_key_exchange_modes": 45, "key_share": 51, "server_padding": 0x12e0, "application_settings": 17613, "trust_anchors": 0xca34,
	"encrypted_client_hello": 0xfe0d, "renegotiation_info": 0xff01,
}

// helloOf is the ClientHello that m has, nil for that of Go.
func helloOf(m *mode.Mode) (*tls.Hello, error) {
	if m.Get("tls.hello") != "BoringSSL" {
		return nil, nil
	}
	numbers := func(key string) (out []uint16, err error) {
		for _, f := range strings.Fields(m.Get(key)) {
			v, err := strconv.ParseUint(f, 16, 16)
			if err != nil {
				return nil, fmt.Errorf("wire: %s: %w", key, err)
			}
			out = append(out, uint16(v))
		}
		return out, nil
	}
	h := &tls.Hello{Settings: []string{"h2"}}
	var err error
	if h.Ciphers, err = numbers("tls.ciphers"); err != nil {
		return nil, err
	}
	groups, err := numbers("tls.groups")
	if err != nil {
		return nil, err
	}
	shares, err := numbers("tls.key_shares")
	if err != nil {
		return nil, err
	}
	signatures, err := numbers("tls.signature_algorithms")
	if err != nil {
		return nil, err
	}
	for _, v := range groups {
		h.Groups = append(h.Groups, tls.CurveID(v))
	}
	for _, v := range shares {
		h.KeyShares = append(h.KeyShares, tls.CurveID(v))
	}
	for _, v := range signatures {
		h.Signatures = append(h.Signatures, tls.SignatureScheme(v))
	}
	if h.Extensions, err = extensionsOf(m, "tls.extensions"); err != nil {
		return nil, err
	}
	for _, id := range strings.Fields(m.Get("tls.trust_anchors")) {
		b, err := relativeOID(id)
		if err != nil {
			return nil, err
		}
		h.TrustAnchors = append(append(h.TrustAnchors, byte(len(b))), b...)
	}
	if len(h.TrustAnchors) > 0 {
		if h.Intermediates, err = intermediates(); err != nil {
			return nil, err
		}
	}
	return h, h.Check()
}

func extensionsOf(m *mode.Mode, key string) (out []uint16, err error) {
	for _, n := range strings.Fields(m.Get(key)) {
		id, ok := extensionNames[n]
		if !ok {
			return nil, fmt.Errorf("wire: %s: no extension %q", key, n)
		}
		out = append(out, id)
	}
	return out, nil
}

// quicHelloOf is tcp for QUIC: the same offers, but for what only TLS 1.2 has.
func quicHelloOf(m *mode.Mode, tcp *tls.Hello) (*tls.Hello, error) {
	if tcp == nil {
		return nil, nil
	}
	h := *tcp
	h.QUIC, h.Settings = true, []string{"h3"}
	h.Ciphers = slices.DeleteFunc(slices.Clone(h.Ciphers), func(id uint16) bool { return id>>8 != 0x13 })
	var err error
	if h.Extensions, err = extensionsOf(m, "http3.hello_extensions"); err != nil {
		return nil, err
	}
	return &h, h.Check()
}

// relativeOID is "44947.2.1" as it is sent.
func relativeOID(s string) (out []byte, err error) {
	for _, f := range strings.Split(s, ".") {
		v, err := strconv.ParseUint(f, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("wire: the trust anchor %q", s)
		}
		b := []byte{byte(v & 0x7f)}
		for v >>= 7; v > 0; v >>= 7 {
			b = append(b, byte(v&0x7f|0x80))
		}
		slices.Reverse(b)
		out = append(out, b...)
	}
	return out, nil
}

// Secure makes the TLS connection to a server on c. conf has the server's name
// and the protocols, and says how certificates are checked.
func (s Settings) Secure(ctx context.Context, c net.Conn, conf *stdtls.Config) (net.Conn, stdtls.ConnectionState, []byte, error) {
	if s.hello == nil {
		t := stdtls.Client(c, conf)
		if err := t.HandshakeContext(ctx); err != nil {
			return nil, stdtls.ConnectionState{}, nil, err
		}
		return t, t.ConnectionState(), nil, nil
	}
	like, err := tls.Like(conf)
	if err != nil {
		return nil, stdtls.ConnectionState{}, nil, err
	}
	like.Hello = s.hello
	// What is checked by a function isn't checked again for a session.
	if s.Sessions != nil && conf.VerifyPeerCertificate == nil && !conf.InsecureSkipVerify {
		_, port, _ := net.SplitHostPort(c.RemoteAddr().String())
		like.ClientSessionCache = s.Sessions.For(net.JoinHostPort(conf.ServerName, port))
	}
	t := tls.Client(c, like)
	if err := t.HandshakeContext(ctx); err != nil {
		return nil, stdtls.ConnectionState{}, nil, err
	}
	return t, t.Standard(), t.ApplicationSettings(), nil
}
