package content

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"os"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/flac"
	"github.com/darianmavgo/puremedia/mp4"
)

func testFile(t testing.TB, name string) []byte {
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// FLAC in a file of its own, in Ogg and in MP4 gives all the samples, of which
// the file has the MD5 checksum.
func TestFLACFiles(t *testing.T) {
	for name, open := range map[string]func([]byte) (*mp4.Track, []mediaSample, error){
		"../../flac/testdata/sfx.flac":             openFLAC,
		"../../flac/testdata/sine-s32-stereo.flac": openFLAC,
		"testdata/bear-flac.ogg":                   openOgg,
		"testdata/sfx-flac.mp4": func(b []byte) (*mp4.Track, []mediaSample, error) {
			f, err := mp4.Open(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				return nil, nil, err
			}
			return f.Tracks[0], samplesOf(f.Tracks[0], b, f.Duration, 0), nil
		},
	} {
		track, samples, err := open(testFile(t, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		info, err := flac.ParseInfo(track.Config)
		if err != nil || track.Rate != info.Rate || track.Codec != "fLaC" {
			t.Errorf("%s: %v, %s at %d Hz", name, err, track.Codec, track.Rate)
			continue
		}
		d, _, _, err := openSound(track)
		if err != nil {
			t.Fatal(err)
		}
		sum, n, at := md5.New(), int64(0), time.Duration(0)
		for _, s := range samples {
			if s.decode < at-time.Millisecond || s.decode > at+time.Millisecond {
				t.Errorf("%s: a frame at %v after %v", name, s.decode, at)
			}
			at = s.end
			out, err := d.Decode(s.data)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			n += int64(len(out[0]))
			if info.Bits > 24 {
				continue // more than a float32 has
			}
			for i := range out[0] {
				for _, c := range out {
					v := int32(float64(c[i]) * float64(int64(1)<<(info.Bits-1)))
					sum.Write(binary.LittleEndian.AppendUint32(nil, uint32(v))[:(info.Bits+7)/8])
				}
			}
		}
		if info.Samples > 0 && n != info.Samples {
			t.Errorf("%s: %d samples of %d", name, n, info.Samples)
		}
		if info.Bits <= 24 && info.MD5 != [16]byte{} && [16]byte(sum.Sum(nil)) != info.MD5 {
			t.Errorf("%s: the samples are wrong", name)
		}
		t.Logf("%s: %d frames, %d samples, until %v", name, len(samples), n, at)
	}
}

// A long file is read from any moment on, with places that the file tells or
// without.
func TestFLACSeek(t *testing.T) {
	short := testFile(t, "../../flac/testdata/sine-s32-stereo.flac")
	_, frames, err := openFLAC(short)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := flac.ParseInfo(short)
	const times = 60
	var body []byte
	block := frames[0].data
	for i := range times { // the first frame again and again, with its number
		h, _ := flac.ParseHeader(block, &info)
		b := append([]byte{}, block[:4]...)
		b = append(b, byte(i))
		b = append(b, block[5:h.Size-1]...)
		b = append(b, crc8(b))
		b = append(b, block[h.Size:len(block)-2]...)
		c := flac.Checksum(0, b)
		body = append(body, append(b, byte(c>>8), byte(c))...)
	}
	head := append([]byte("fLaC\x80\x00\x00\x22"), info0(short)...)
	clear(head[8+18:]) // no checksum
	head[8+13] &= 0xf0 // nor how many samples
	clear(head[8+14 : 8+18])
	file := append(head, body...)
	f, err := newFLAC(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(times * info.MaxBlock); f.end != want {
		t.Errorf("%d samples, not %d", f.end, want)
	}
	for _, seconds := range []float64{0, 0.05, 1, 3.3, f.length().Seconds() - 0.01} {
		want := time.Duration(seconds * 1e9)
		if err := f.seek(want); err != nil {
			t.Fatal(err)
		}
		got, err := f.next()
		if err != nil || got[0].decode > want || want-got[0].decode > time.Second {
			t.Errorf("from %v: %v, %v", want, got, err)
			continue
		}
		for n := 0; got[0].end <= want; n++ {
			if got, err = f.next(); err != nil {
				t.Fatalf("on to %v: %v", want, err)
			}
		}
	}
}

func info0(file []byte) []byte { return file[8 : 8+34] }

func crc8(b []byte) (c byte) {
	for _, v := range b {
		c ^= v
		for range 8 {
			c = c<<1 ^ c>>7*7
		}
	}
	return c
}

// Damaged files end in errors.
func FuzzFLACFile(f *testing.F) {
	f.Add(testFile(f, "../../flac/testdata/sfx.flac")[:6000])
	f.Fuzz(func(t *testing.T, b []byte) {
		track, samples, err := openFLAC(b)
		if err != nil {
			return
		}
		d, _, _, err := openSound(track)
		if err != nil {
			return
		}
		for _, s := range samples {
			_, _ = d.Decode(s.data)
		}
	})
}
