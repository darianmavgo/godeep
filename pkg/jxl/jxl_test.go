package jxl

import (
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func files(t *testing.T) map[string][]byte {
	names, _ := filepath.Glob("testdata/*.jxl")
	if len(names) < 40 {
		t.Fatal("the test files are missing")
	}
	out := map[string][]byte{}
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(n)] = b
	}
	return out
}

func TestMoving(t *testing.T) {
	all := files(t)
	for _, w := range []struct {
		name          string
		frames, loops int
		first         time.Duration
	}{{"5_frames_numbered.jxl", 5, 0, 500 * time.Millisecond}, {"animation-1loop.jxl", 4, 1, 0}, {"animation-2loops.jxl", 4, 2, 0}, {"animation-infiniteloop.jxl", 4, 0, 0}} {
		n := 0
		var first time.Duration
		c, err := Each(all[w.name], func(f Frame) bool {
			if n++; n == 1 {
				first = f.Time
			}
			return true
		})
		if err != nil || !c.Moves || n != w.frames || c.Loops != w.loops || w.first > 0 && first != w.first {
			t.Errorf("%s: %d pictures, %+v, first %v, %v", w.name, n, c, first, err)
		}
	}
}

func TestCut(t *testing.T) {
	all := files(t)
	for name, cut := range map[string]bool{"progressive-1.jxl": true, "progressive-2.jxl": true, "progressive-3.jxl": true, "basic.jxl": false} {
		if _, c, err := Decode(all[name]); err != nil || c.Cut != cut {
			t.Errorf("%s: cut %v, %v", name, c.Cut, err)
		}
	}
}

// Whatever a file says, it is an error or a picture, and soon.
func TestDamaged(t *testing.T) {
	all := files(t)
	rounds := 40
	if testing.Short() {
		rounds = 4
	}
	r := rand.New(rand.NewSource(1))
	for name, whole := range all {
		if len(whole) > 5000 {
			continue
		}
		for range rounds {
			b := append([]byte(nil), whole...)
			for range 1 + r.Intn(4) {
				i := r.Intn(len(b))
				if r.Intn(3) > 0 {
					i = r.Intn(min(len(b), 60))
				}
				b[i] ^= 1 << r.Intn(8)
			}
			if r.Intn(4) == 0 {
				b = b[:r.Intn(len(b))]
			}
			at, n := time.Now(), 0
			Each(b, func(Frame) bool { n++; return n < 5 })
			if d := time.Since(at); d > 20*time.Second {
				t.Errorf("%s: %v for %x", name, d, b)
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, n := range []string{"basic", "3x3a_srgb_lossy", "8x8_noise", "with_icc", "animation-1loop"} {
		b, err := os.ReadFile("testdata/" + n + ".jxl")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		n := 0
		Each(b, func(Frame) bool { n++; return n < 3 })
	})
}
