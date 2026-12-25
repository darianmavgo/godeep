package gomiumgio

import (
	"bytes"
	"image"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestShownAddress(t *testing.T) {
	w := New(theme(), Options{Close: func() {}}, "").tab()
	for _, c := range []struct{ address, host, rest string }{
		{"https://www.example.com/", "example.com", ""},
		{"https://accounts.example/a/b?c=d#e", "accounts.example", "/a/b?c=d#e"},
		{"https://example.com?q", "example.com", "?q"},
		{"http://www.example.com/a", "example.com", "/a"}, // not encrypted: the chip says so
		{"https://bank.example@evil.example/", "", ""},
		{"https://", "", ""},
		{"file:///C:/a%20b/c.html", "C:/a%20b/c.html", ""},
		{"file:///home/c.html", "/home/c.html", ""},
		{"about:blank", "", ""},
		{"", "", ""},
	} {
		w.bar.SetText(c.address)
		if host, rest := w.shownAddress(false); host != c.host || rest != c.rest {
			t.Errorf("%s is shown as %q and %q, want %q and %q", c.address, host, rest, c.host, c.rest)
		}
		if host, _ := w.shownAddress(true); host != "" {
			t.Errorf("%s isn't shown whole to someone in the field", c.address)
		}
	}
}

// The desktop's text size once made the address too large for its field.
func TestBarsKeepTheirTextSize(t *testing.T) {
	draw := func(text float32) *image.RGBA {
		w := New(theme(), Options{Close: func() {}}, "")
		w.started = true // no focus, no caret
		w.tab().bar.SetText("https://accounts.example/a/b?c=d")
		var (
			router input.Router
			ops    op.Ops
			r      cpurender.Renderer
		)
		img := image.NewRGBA(image.Rect(0, 0, 1600, 2*int(stripH+barH)))
		for range 2 {
			ops.Reset()
			w.Frame(layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(),
				Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2 * text}, Constraints: layout.Exact(img.Rect.Max)})
			router.Frame(&ops)
		}
		r.Render(img, &ops)
		return img
	}
	if !bytes.Equal(draw(1).Pix, draw(1.5).Pix) {
		t.Error("the bars change with the desktop's text size")
	}
}
