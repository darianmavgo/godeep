package content

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A video that plays has only itself painted again.
func TestVideoPaintsOnlyItself(t *testing.T) {
	film, err := os.ReadFile("testdata/live.webm")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "live.webm"), film, 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadHTMLWithOptions(t.Context(), "file:///"+filepath.ToSlash(dir)+"/page.html", `<!doctype html><body style="margin:0;background:#eee"><p>text</p>
		<video id=v src="live.webm" muted loop controls style="position:absolute;left:300px;top:200px;width:320px;height:180px"></video>
		<script>v.muted = true; v.play()</script>`, Options{ViewportWidth: 800, ViewportHeight: 600, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img, whole := image.NewNRGBA(image.Rect(0, 0, 800, 600)), image.NewNRGBA(image.Rect(0, 0, 800, 600))
	p.ShowMotion()
	p.RenderViewport(img, 1, nil)
	around := image.Rect(290, 190, 630, 390)
	alone := 0
	for end := time.Now().Add(20 * time.Second); alone < 20; time.Sleep(4 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("only %d pictures were painted alone: %v", alone, p.Console)
		}
		dirty, _, _ := p.Tick()
		parts := p.TakeMoved()
		if dirty {
			p.RenderViewport(img, 1, nil)
			continue
		}
		for _, r := range parts {
			if !r.In(around) {
				t.Fatalf("%v is painted again", r)
			}
			p.PaintPart(img, 1, r)
			alone++
		}
		if len(parts) > 0 {
			if p.RenderViewport(whole, 1, nil); !bytes.Equal(img.Pix, whole.Pix) {
				t.Fatal("the part alone gives another picture than the whole page")
			}
		}
	}
}
