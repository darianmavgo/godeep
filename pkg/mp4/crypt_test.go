package mp4

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"math/rand/v2"
	"os"
	"testing"
)

var clearKey = []byte{0xeb, 0xdd, 0x62, 0xf1, 0x68, 0x14, 0xd2, 0x7b, 0x68, 0xef, 0x12, 0x2a, 0xfc, 0xe4, 0xae, 0x3c}

// What is encrypted by the rules of ISO/IEC 23001-7 comes out as it was.
func TestOpenSample(t *testing.T) {
	block, _ := aes.NewCipher(clearKey)
	data := make([]byte, 1000)
	for i := range data {
		data[i] = byte(i * 7)
	}
	parts := []Part{{5, 300}, {0, 17}, {600, 78}}
	iv := [16]byte{1, 2, 3, 4, 5, 6, 7, 8}

	// cenc: one stream of AES-CTR over the encrypted parts.
	sealed := bytes.Clone(data)
	ctr := cipher.NewCTR(block, iv[:])
	at := 0
	for _, p := range parts {
		b := sealed[at+p.Clear:][:p.Sealed]
		ctr.XORKeyStream(b, b)
		at += p.Clear + p.Sealed
	}
	c := &Crypt{Scheme: "cenc", IV: iv, Parts: parts}
	if got, err := c.Open(clearKey, sealed); err != nil || !bytes.Equal(got, data) {
		t.Errorf("cenc: %v", err)
	}

	// cbcs: blocks 1 of 10, each part from the vector on, a short end clear.
	sealed = bytes.Clone(data)
	at = 0
	for _, p := range parts {
		cbc := cipher.NewCBCEncrypter(block, iv[:])
		b := sealed[at+p.Clear:][:p.Sealed]
		for i := 0; i+16 <= len(b); i += 160 {
			cbc.CryptBlocks(b[i:i+16], b[i:i+16])
		}
		at += p.Clear + p.Sealed
	}
	c = &Crypt{Scheme: "cbcs", IV: iv, Blocks: 1, Skip: 9, Parts: parts}
	if got, err := c.Open(clearKey, sealed); err != nil || !bytes.Equal(got, data) {
		t.Errorf("cbcs: %v", err)
	}

	for _, bad := range [][]Part{{{1, 2}}, {{1000, 1}}, {{-1, 1001}}, {{1 << 40, 1 << 40}}, {}} {
		c.Parts = bad
		if _, err := c.Open(clearKey, data); err == nil {
			t.Errorf("parts %v of 1000 bytes are no error", bad)
		}
	}
	c.Parts = nil
	if _, err := c.Open(clearKey[:15], data); err == nil {
		t.Error("a short key is no error")
	}
}

// Chromium's test file says its key and boxes, and each sample decrypts to
// units of AV1 that fill it. Damaged, it is an error or something else, and
// never more.
func TestEncryptedFile(t *testing.T) {
	b, err := os.ReadFile("../web/content/testdata/bear-av1-cenc.mp4")
	if err != nil {
		t.Fatal(err)
	}
	f, err := Open(bytes.NewReader(b), int64(len(b)))
	if err != nil || f.Err != nil || len(f.Tracks) != 1 {
		t.Fatal(f, err)
	}
	track := f.Tracks[0]
	if !track.Sealed || track.Codec != "av01" || len(track.Samples) != 82 || len(f.PSSH) != 102 {
		t.Errorf("%+v, %d bytes of pssh", track, len(f.PSSH))
	}
	for i, s := range track.Samples {
		if s.Crypt == nil || string(s.Crypt.Key) != "0123456789012345" {
			t.Fatalf("sample %d: %+v", i, s.Crypt)
		}
		data, err := s.Crypt.Open(clearKey, b[s.Offset:][:s.Size])
		if err != nil || data[0]&0x83 != 2 {
			t.Fatalf("sample %d is no AV1: % x (%v)", i, data[:min(4, len(data))], err)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		bad := bytes.Clone(b[:3000+r.IntN(len(b)-3000)])
		for range 1 + r.IntN(6) {
			bad[r.IntN(3000)] = byte(r.IntN(256))
		}
		f, err := Open(bytes.NewReader(bad), int64(len(bad)))
		if err != nil {
			continue
		}
		for _, t := range f.Tracks {
			for _, s := range t.Samples {
				if s.Crypt != nil && s.Offset >= 0 && s.Size >= 0 && s.Offset <= int64(len(bad)) && int64(s.Size) <= int64(len(bad))-s.Offset {
					_, _ = s.Crypt.Open(clearKey, bad[s.Offset:][:s.Size])
				}
			}
		}
	}
}
