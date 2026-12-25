package webm

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"testing"

	"godeep/pkg/mp4"
)

// The parts of a frame begin where its header says.
func TestUnseal(t *testing.T) {
	iv := "\x01\x02\x03\x04\x05\x06\x07\x08"
	for _, c := range []struct {
		frame string
		skip  int
		want  string // of the parts
	}{
		{"\x00abc", 1, "clear"},
		{"\x01" + iv + "abc", 9, "[]"},
		{"\x03" + iv + "\x01\x00\x00\x00\x02abcde", 14, "[{2 3}]"},
		{"\x03" + iv + "\x02\x00\x00\x00\x02\x00\x00\x00\x04abcde", 18, "[{2 2} {1 0}]"},
		{"\x03" + iv + "\x00abcde", 10, "[{5 0}]"},
		{"", 0, "error"},
		{"\x01" + iv[:7], 0, "error"},
		{"\x03" + iv, 0, "error"},
		{"\x03" + iv + "\x01\x00\x00\x00", 0, "error"},
		{"\x03" + iv + "\x01\x00\x00\x00\x06abcde", 0, "error"},
		{"\x03" + iv + "\x02\x00\x00\x00\x03\x00\x00\x00\x02abcde", 0, "error"},
	} {
		got := "clear"
		crypt, n, err := unseal([]byte("id"), []byte(c.frame), len(c.frame))
		if err != nil {
			got = "error"
		} else if crypt != nil {
			got = fmt.Sprint(crypt.Parts)
			if crypt.IV != [16]byte{1, 2, 3, 4, 5, 6, 7, 8} || string(crypt.Key) != "id" {
				t.Errorf("%q: %+v", c.frame, crypt)
			}
		}
		if got != c.want || n != c.skip {
			t.Errorf("%q: %s after %d bytes, want %s after %d", c.frame, got, n, c.want, c.skip)
		}
	}
}

// The same pictures are in Chromium's encrypted WebM and MP4.
func TestEncryptedWebM(t *testing.T) {
	key := []byte{0xeb, 0xdd, 0x62, 0xf1, 0x68, 0x14, 0xd2, 0x7b, 0x68, 0xef, 0x12, 0x2a, 0xfc, 0xe4, 0xae, 0x3c}
	read := func(name string) []byte {
		b, err := os.ReadFile("../web/content/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	a, b := read("bear-av1-cenc.webm"), read("bear-av1-cenc.mp4")
	fa, err := Open(bytes.NewReader(a), int64(len(a)))
	if err != nil {
		t.Fatal(err)
	}
	fb, err := mp4.Open(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	ta, tb := fa.Tracks[0], fb.Tracks[0]
	if !ta.Sealed || string(ta.KeyID) != "0123456789012345" || len(ta.Samples) != len(tb.Samples) {
		t.Fatalf("%v %q %d", ta.Sealed, ta.KeyID, len(ta.Samples))
	}
	for i := range ta.Samples {
		x, y := ta.Samples[i], tb.Samples[i]
		p, err := x.Crypt.Open(key, a[x.Offset:][:x.Size])
		if err != nil {
			t.Fatal(i, err)
		}
		q, err := y.Crypt.Open(key, b[y.Offset:][:y.Size])
		if err != nil || !bytes.Equal(p, q) {
			t.Fatalf("picture %d differs (%v)", i, err)
		}
	}
	r := rand.New(rand.NewPCG(3, 4))
	for range 2000 {
		bad := bytes.Clone(a[:500+r.IntN(len(a)-500)])
		for range 1 + r.IntN(6) {
			bad[r.IntN(500)] = byte(r.IntN(256))
		}
		_, _ = Open(bytes.NewReader(bad), int64(len(bad)))
		d := NewDemuxer(bytes.NewReader(bad), int64(len(bad)))
		d.Strict = true
		for at := int64(0); ; {
			next, _, err := d.Step(at)
			if err != nil || next <= at {
				break
			}
			at = next
		}
	}
}
