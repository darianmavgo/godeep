package tls

import (
	"bytes"
	"slices"
	"testing"

	"github.com/andybalholm/brotli"
)

func small(b []byte) []byte {
	var out bytes.Buffer
	w := brotli.NewWriter(&out)
	_, _ = w.Write(b)
	_ = w.Close()
	return out.Bytes()
}

// A compressed certificate has to have the size it says, and not too much of it.
func TestCompressedCertificate(t *testing.T) {
	m := &certificateMsgTLS13{certificate: Certificate{Certificate: [][]byte{bytes.Repeat([]byte("cert"), 200)}}}
	whole, err := m.marshal()
	if err != nil {
		t.Fatal(err)
	}
	body := whole[4:]
	for _, c := range []struct {
		name string
		msg  compressedCertificateMsg
		ok   bool
	}{
		{"good", compressedCertificateMsg{algorithm: 2, size: uint32(len(body)), data: small(body)}, true},
		{"another way", compressedCertificateMsg{algorithm: 1, size: uint32(len(body)), data: small(body)}, false},
		{"longer", compressedCertificateMsg{algorithm: 2, size: uint32(len(body)), data: small(append(slices.Clone(body), 0))}, false},
		{"shorter", compressedCertificateMsg{algorithm: 2, size: uint32(len(body)), data: small(body[1:])}, false},
		{"damaged", compressedCertificateMsg{algorithm: 2, size: uint32(len(body)), data: small(body)[2:]}, false},
		{"too large", compressedCertificateMsg{algorithm: 2, size: maxCertificates + 1, data: small(make([]byte, maxCertificates+1))}, false},
		{"no certificate", compressedCertificateMsg{algorithm: 2, size: 5, data: small([]byte("hello"))}, false},
	} {
		sent, err := c.msg.marshal()
		if err != nil {
			t.Fatal(err)
		}
		var got compressedCertificateMsg
		if !got.unmarshal(sent) {
			t.Fatalf("%s: isn't read", c.name)
		}
		out, err := got.certificate()
		if (err == nil) != c.ok || c.ok && !bytes.Equal(out.certificate.Certificate[0], m.certificate.Certificate[0]) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func FuzzCompressedCertificate(f *testing.F) {
	f.Add([]byte{25, 0, 0, 9, 0, 2, 0, 0, 1, 0, 0, 1, 6})
	f.Fuzz(func(t *testing.T, b []byte) {
		var m compressedCertificateMsg
		if len(b) >= 4 && m.unmarshal(b) {
			_, _ = m.certificate()
		}
	})
}
