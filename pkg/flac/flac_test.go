package flac

import (
	"crypto/md5"
	"os"
	"path/filepath"
	"testing"
)

// frames cuts a file into its frames, which end where the checksum is right
// and the next header follows.
func frames(t testing.TB, b []byte) (Info, [][]byte) {
	info, err := ParseInfo(b)
	if err != nil {
		t.Fatal(err)
	}
	for at, last := 4, false; ; {
		if last {
			b = b[at:]
			break
		}
		last = b[at]&0x80 != 0
		at += 4 + int(b[at+1])<<16 + int(b[at+2])<<8 + int(b[at+3])
	}
	var out [][]byte
	for len(b) > 0 {
		n := len(b)
		for i := 1; i < len(b); i++ {
			if _, ok := ParseHeader(b[i:], &info); ok && Checksum(0, b[:i]) == 0 {
				n = i
				break
			}
		}
		out, b = append(out, b[:n]), b[n:]
	}
	return info, out
}

// A file says what the MD5 of its samples is.
func TestFiles(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.flac")
	if more := os.Getenv("FLAC_FILES"); more != "" {
		more, _ := filepath.Glob(more)
		files = append(files, more...)
	}
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		info, list := frames(t, b)
		d := Decoder{Info: info}
		sum := md5.New()
		n := int64(0)
		for i, f := range list {
			s, h, err := d.Decode(f)
			if err != nil {
				t.Fatalf("%s: frame %d: %v", name, i, err)
			}
			if h.At != n || h.Rate != info.Rate || h.Bits != info.Bits {
				t.Errorf("%s: frame %d is %+v, %d samples before it", name, i, h, n)
			}
			n += int64(h.Block)
			var raw []byte
			for i := range h.Block {
				for _, c := range s {
					for k := 0; k < h.Bits; k += 8 {
						raw = append(raw, byte(c[i]>>k))
					}
				}
			}
			sum.Write(raw)
		}
		if info.Samples != 0 && n != info.Samples {
			t.Errorf("%s: %d samples of %d", name, n, info.Samples)
		}
		if [16]byte(sum.Sum(nil)) != info.MD5 {
			t.Errorf("%s: the samples are wrong", name)
		}
		t.Logf("%s: %d frames, %d samples, %d Hz, %d channels of %d bits", name, len(list), n, info.Rate, info.Channels, info.Bits)
	}
}

func FuzzDecode(f *testing.F) {
	b, err := os.ReadFile("testdata/sfx.flac")
	if err != nil {
		f.Fatal(err)
	}
	info, list := frames(f, b)
	for _, b := range list[:3] {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := Decoder{Info: info}
		if h, ok := ParseHeader(b, &info); ok { // what the checksum would keep out
			b = append(b[:len(b):len(b)], 0, 0)
			c := Checksum(0, b[:len(b)-2])
			b[len(b)-2], b[len(b)-1] = byte(c>>8), byte(c)
			if s, _, err := d.Decode(b); err == nil && len(s) != h.Channels {
				t.Errorf("%d channels of %d", len(s), h.Channels)
			}
		}
	})
}
