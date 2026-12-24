package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/crypto/cryptobyte"
)

// Hello is what a TLS connection starts with, as far as the browser and not
// the connection decides it. GREASE values (RFC 8701) are all "GREASE".
type Hello struct {
	Version    string
	SessionID  int
	Ciphers    []string
	Extensions []string // as sent; Chromium shuffles them for each connection
	Groups     []string
	KeyShares  []string
	Signatures []string
	Versions   []string
	ALPN       []string
	CertComp   []string
}

func name16(v uint16) string {
	if v&0x0f0f == 0x0a0a && v>>8 == v&0xff {
		return "GREASE"
	}
	return fmt.Sprintf("%04x", v)
}

var extensionNames = map[uint16]string{
	0: "server_name", 5: "status_request", 10: "supported_groups", 11: "ec_point_formats", 13: "signature_algorithms",
	16: "alpn", 18: "signed_certificate_timestamp", 21: "padding", 23: "extended_master_secret", 27: "compress_certificate",
	35: "session_ticket", 41: "pre_shared_key", 43: "supported_versions", 45: "psk_key_exchange_modes", 51: "key_share",
	50: "signature_algorithms_cert", 17513: "application_settings_old", 17613: "application_settings", 65037: "encrypted_client_hello", 65281: "renegotiation_info",
}

func list16(s cryptobyte.String) (out []string) {
	var v uint16
	for s.ReadUint16(&v) {
		out = append(out, name16(v))
	}
	return out
}

func parseHello(hs []byte) (*Hello, error) {
	bad := errors.New("not a ClientHello")
	s := cryptobyte.String(hs)
	var typ uint8
	var body, sid, ciphers, comp, exts cryptobyte.String
	var ver uint16
	if !s.ReadUint8(&typ) || typ != 1 || !s.ReadUint24LengthPrefixed(&body) || !body.ReadUint16(&ver) || !body.Skip(32) ||
		!body.ReadUint8LengthPrefixed(&sid) || !body.ReadUint16LengthPrefixed(&ciphers) || !body.ReadUint8LengthPrefixed(&comp) {
		return nil, bad
	}
	h := &Hello{Version: name16(ver), SessionID: len(sid), Ciphers: list16(ciphers)}
	if body.Empty() {
		return h, nil
	}
	if !body.ReadUint16LengthPrefixed(&exts) {
		return nil, bad
	}
	for !exts.Empty() {
		var id uint16
		var d, l cryptobyte.String
		if !exts.ReadUint16(&id) || !exts.ReadUint16LengthPrefixed(&d) {
			return nil, bad
		}
		n := name16(id)
		if e, ok := extensionNames[id]; ok {
			n = e
		}
		h.Extensions = append(h.Extensions, n)
		switch id {
		case 10:
			if d.ReadUint16LengthPrefixed(&l) {
				h.Groups = list16(l)
			}
		case 13:
			if d.ReadUint16LengthPrefixed(&l) {
				h.Signatures = list16(l)
			}
		case 27:
			if d.ReadUint8LengthPrefixed(&l) {
				h.CertComp = list16(l)
			}
		case 43:
			if d.ReadUint8LengthPrefixed(&l) {
				h.Versions = list16(l)
			}
		case 16:
			var p cryptobyte.String
			if d.ReadUint16LengthPrefixed(&l) {
				for l.ReadUint8LengthPrefixed(&p) {
					h.ALPN = append(h.ALPN, string(p))
				}
			}
		case 51:
			var g uint16
			var k cryptobyte.String
			if d.ReadUint16LengthPrefixed(&l) {
				for l.ReadUint16(&g) && l.ReadUint16LengthPrefixed(&k) {
					h.KeyShares = append(h.KeyShares, fmt.Sprintf("%s(%d)", name16(g), len(k)))
				}
			}
		}
	}
	return h, nil
}

// Facts are the parts of h by name. The extensions are sorted, as their order
// is by chance in Chromium.
func (h *Hello) Facts() map[string]string {
	ext := slices.Clone(h.Extensions)
	slices.Sort(ext)
	j := func(s []string) string { return strings.Join(s, " ") }
	return map[string]string{
		"version": h.Version, "session_id_length": fmt.Sprint(h.SessionID), "ciphers": j(h.Ciphers), "extensions": j(ext),
		"groups": j(h.Groups), "key_shares": j(h.KeyShares), "signature_algorithms": j(h.Signatures),
		"supported_versions": j(h.Versions), "alpn": j(h.ALPN), "certificate_compression": j(h.CertComp),
	}
}
