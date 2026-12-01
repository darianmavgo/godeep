package sh

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"godeep/kernel/font"
	"godeep/kernel/gpu"
)

func TestGPUBenchWithoutDisplay(t *testing.T) {
	s := newShell(t)
	out := s.must("gpu bench")
	for _, want := range []string{"1920x1080", "blend screen (alpha), all cores", "circle r=100"} {
		if !strings.Contains(out, want) {
			t.Fatalf("bench output lacks %q:\n%s", want, out)
		}
	}
}

func TestDemoFrameDraws(t *testing.T) {
	s := &offscreen{b: image.Rect(0, 0, 320, 200), pix: make([]byte, 4*320*200)}
	face, err := font.UI(14)
	if err != nil {
		t.Fatal(err)
	}
	sh := newShell(t)
	if err := demoFrame(context.Background(), sh.sh, s, face, 1.5, 3, time.Millisecond, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	colors := map[[3]byte]bool{}
	for y := 0; y < 200; y += 7 {
		for x := 0; x < 320; x += 7 {
			c := gpu.At(s, x, y)
			colors[[3]byte{c.R, c.G, c.B}] = true
		}
	}
	if len(colors) < 50 {
		t.Fatalf("only %d colors in a demo frame", len(colors))
	}
}
