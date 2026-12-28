package content

import (
	"context"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/paint"
)

// Temporary live probe (not committed): YTPROBE=1 go test -run TestYTProbe ./pkg/web/content
func TestYTProbe(t *testing.T) {
	if os.Getenv("YTPROBE") == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	p, err := LoadWithOptions(ctx, "https://www.youtube.com/", Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, w := range p.Warnings {
		t.Logf("WARN %s", w)
	}
	for _, c := range p.ConsoleSnapshot() {
		if c.Level == "error" || c.Level == "warn" {
			t.Logf("%s %.400s", c.Level, c.Text)
		}
	}
	box := p.Layout(1280)
	img := paint.Paint(box, 1280)
	if out := os.Getenv("YTPNG"); out != "" {
		if f, err := os.Create(out); err == nil {
			_ = png.Encode(f, img)
			f.Close()
		}
	}
}
