package prores

import (
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"testing"

	"godeep/pkg/prores/clips"
)

// TestDecode compares every sample with ffmpeg's decode of the same frame
// (testdata/*.yuv.gz). The two round their transforms differently, by one
// step at most; ffmpeg also keeps its samples within 4..1019.
func TestDecode(t *testing.T) {
	for _, c := range []struct {
		name  string
		frame []byte
		w, h  int
		is444 bool
	}{
		{"422hq", clips.HQ422, 320, 240, false},
		{"4444", clips.P4444, 330, 250, true},
	} {
		im, err := Decode(c.frame)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if im.Width != c.w || im.Height != c.h || im.Is444 != c.is444 {
			t.Fatalf("%s: %dx%d, 4:4:4 %v", c.name, im.Width, im.Height, im.Is444)
		}
		f, err := os.Open("testdata/" + c.name + ".yuv.gz")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		z, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		want, err := io.ReadAll(z)
		if err != nil {
			t.Fatal(err)
		}
		got := append(append(append([]uint16(nil), im.Y...), im.Cb...), im.Cr...)
		if len(want) != 2*len(got) {
			t.Fatalf("%s: %d samples, ffmpeg has %d", c.name, len(got), len(want)/2)
		}
		for i, v := range got {
			v = min(max(v, 4), 1019)
			if w := binary.LittleEndian.Uint16(want[2*i:]); v+1 < w || v > w+1 {
				t.Fatalf("%s: sample %d is %d, ffmpeg says %d", c.name, i, v, w)
			}
		}
	}
}

func TestSliceCount(t *testing.T) {
	// 330 wide is 21 macroblocks: two slices of 8, one of 4, one of 1.
	if n := SliceCount(330, 250, 3); n != 4*16 {
		t.Errorf("%d slices, want 64", n)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(clips.HQ422)
	f.Add(clips.P4444[:4096])
	f.Fuzz(func(t *testing.T, b []byte) { Decode(b) })
}
