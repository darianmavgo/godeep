package sh

import (
	"image"
	"testing"
	"unicode/utf8"
)

func TestLayoutChip(t *testing.T) {
	for _, sz := range []image.Point{{3456, 2160}, {1920, 1080}, {1024, 768}, {640, 480}} {
		m := layoutChip(sz.X, sz.Y, len(chipTiles))
		screen := image.Rect(0, 0, sz.X, sz.Y)
		all := append([]image.Rectangle{m.Header, m.CPU, m.GPU, m.DCP}, m.Tiles...)
		if len(m.Tiles) != len(chipTiles) {
			t.Fatalf("%v: %d tiles, want %d", sz, len(m.Tiles), len(chipTiles))
		}
		for i, r := range all {
			if r.Empty() || !r.In(screen) {
				t.Errorf("%v: block %d %v empty or off screen", sz, i, r)
			}
			for j := i + 1; j < len(all); j++ {
				if r.Overlaps(all[j]) {
					t.Errorf("%v: blocks %d %v and %d %v overlap", sz, i, r, j, all[j])
				}
			}
		}
		for _, r := range []image.Rectangle{m.CPU, m.GPU, m.DCP} {
			if m.BusY <= r.Max.Y {
				t.Errorf("%v: bus at %d crosses %v", sz, m.BusY, r)
			}
		}
		for _, r := range m.Tiles {
			if m.BusY >= r.Min.Y {
				t.Errorf("%v: bus at %d crosses tile %v", sz, m.BusY, r)
			}
		}
	}
}

func TestLogSource(t *testing.T) {
	for _, c := range []struct{ in, name, text string }{
		{"[     0.035] dcp0: fw: ck_PCC2DBlm_v5.cpp:2611: IOMFB LACS_ERROR", "dcp0", "fw: ck_PCC2DBlm_v5.cpp:2611: IOMFB LACS_ERROR"},
		{"gpu0: RTKit up", "gpu0", "RTKit up"},
		{"[  12.631] netd: wlan0 up", "netd", "wlan0 up"},
		{"[   7.232] === RUN   TestCores", "", ""},
		{"--- FAIL: TestDevices (0s)", "", ""},
		{"    mmc0: sdhci: not an SD card", "mmc0", "sdhci: not an SD card"},
		{"", "", ""},
		{"[unterminated", "", ""},
		{"a very long prefix that is not a device: x", "", ""},
	} {
		n, tx := logSource(c.in)
		if n != c.name || tx != c.text {
			t.Errorf("logSource(%q) = %q, %q; want %q, %q", c.in, n, tx, c.name, c.text)
		}
	}
}

func TestFitText(t *testing.T) {
	runes := func(s string) int { return 10 * utf8.RuneCountInString(s) }
	for _, c := range []struct {
		in   string
		w    int
		want string
	}{
		{"hello", 50, "hello"},
		{"hello", 49, "hel…"},
		{"hello", 20, "h…"},
		{"hello", 15, ""},
		{"", 0, ""},
		{"héllo wörld", 60, "héllo…"},
	} {
		if got := fitText(c.in, c.w, runes); got != c.want {
			t.Errorf("fitText(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
	}
}
