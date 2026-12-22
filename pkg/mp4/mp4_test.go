package mp4

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func read(t testing.TB, name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// clip.mp4 (ffmpeg, H.264 with B pictures and AAC) has its samples where
// ffprobe finds them, clip.csv. 40 other files, from phones, screen
// recorders and editors, agreed as well.
func TestClip(t *testing.T) {
	b := read(t, "clip.mp4")
	f, err := Open(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(f.Tracks) != 2 {
		t.Fatal(f, err)
	}
	n := [2]int{}
	for _, l := range strings.Fields(string(read(t, "clip.csv"))) {
		var track, size int
		var show, decode float64
		var offset int64
		var flags string
		if _, err := fmt.Sscanf(strings.ReplaceAll(l, ",", " "), "%d %g %g %d %d %s", &track, &show, &decode, &size, &offset, &flags); err != nil {
			t.Fatal(l, err)
		}
		s := f.Tracks[track].Samples[n[track]]
		n[track]++
		if s.Size != size || s.Offset != offset || s.Key != strings.Contains(flags, "K") ||
			math.Abs(s.Show.Seconds()-show) > 2e-5 || math.Abs(s.Decode.Seconds()-decode) > 2e-5 {
			t.Errorf("%s: %+v", l, s)
		}
	}
	v, a := f.Tracks[0], f.Tracks[1]
	if n != [2]int{len(v.Samples), len(a.Samples)} {
		t.Error(n)
	}
	if v.Kind != "vide" || v.Codec != "avc1" || v.Width != 160 || v.Height != 90 || a.Kind != "soun" || a.Codec != "mp4a" || a.Rate != 48000 || len(a.Config) < 2 {
		t.Errorf("%+v %+v", v.Codec, a.Codec)
	}
	if i := v.Seek(500 * time.Millisecond); i != 10 {
		t.Errorf("seek to %d", i)
	}
	sets, lengths, err := v.AnnexB()
	if err != nil || lengths != 4 || !bytes.HasPrefix(sets, []byte{0, 0, 0, 1, 0x67}) || !bytes.Contains(sets, []byte{0, 0, 0, 1, 0x68}) {
		t.Errorf("% x %d %v", sets, lengths, err)
	}
	s, err := v.Read(bytes.NewReader(b), 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s, err = StartCodes(nil, s, lengths); err != nil || !bytes.HasPrefix(s, []byte{0, 0, 0, 1}) {
		t.Error(s[:8], err)
	}
}

func TestRotated(t *testing.T) {
	b := read(t, "rotated.mov")
	f, err := Open(bytes.NewReader(b), int64(len(b)))
	if err != nil || f.Tracks[0].Rotation != 270 { // ffmpeg counts the other way
		t.Fatal(f.Tracks[0].Rotation, err)
	}
}

func FuzzOpen(f *testing.F) {
	b := read(f, "clip.mp4")
	f.Add(b[:4096])
	f.Add(read(f, "rotated.mov"))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Open(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		for _, tr := range m.Tracks {
			tr.Seek(time.Second)
			tr.Times()
			if _, n, err := tr.AnnexB(); err == nil && len(tr.Samples) > 0 {
				if s, err := tr.Read(bytes.NewReader(b), 0, nil); err == nil {
					StartCodes(nil, s, n)
				}
			}
		}
	})
}
