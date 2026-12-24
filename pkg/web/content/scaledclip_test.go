package content

import (
	"context"
	"image"
	"testing"
)

// A label that is scaled and hides what doesn't fit, as in the fields of
// Facebook's login, is painted.
func TestScaledBoxThatClipsShowsItsText(t *testing.T) {
	p, err := LoadHTML(context.Background(), "https://example.com/", `<!doctype html><body style="margin:0"><div style="position:absolute;left:10px;top:20px;overflow:hidden;transform:scale(.8)">Email</div>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := image.NewNRGBA(image.Rect(0, 0, 100, 60))
	p.RenderViewport(m, 1, nil)
	dark := 0
	for i := 0; i < len(m.Pix); i += 4 {
		if m.Pix[i] < 128 {
			dark++
		}
	}
	if dark < 20 {
		t.Errorf("%d dark pixels, want the text", dark)
	}
}
