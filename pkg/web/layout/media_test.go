package layout

import (
	"fmt"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
	skia "godeep/pkg/web/raster"
)

func TestMediaTime(t *testing.T) {
	for s, want := range map[float64]string{0: "0:00", 9.9: "0:09", 75: "1:15", 3599: "59:59", 3600: "1:00:00", 36061: "10:01:01"} {
		if got := MediaTime(s); got != want {
			t.Errorf("%v is %q, want %q", s, got, want)
		}
	}
}

// What fits is what Chromium shows at that size.
func TestMediaParts(t *testing.T) {
	for _, c := range []struct {
		tag, size string
		w, h      float64
		want      string
	}{
		{"audio", "", 300, 54, "time play mute menu timeline"},
		{"audio", "width:200px", 200, 54, "time play mute menu"},
		{"audio", "width:150px", 150, 54, "time play mute"},
		{"audio", "width:100px", 100, 54, "play menu"},
		{"video", "", 300, 150, "timeline play menu fullscreen mute time"},
		{"video", "width:160px;height:90px", 160, 90, "timeline play fullscreen mute"},
		{"video", "width:200px;height:60px", 200, 60, "play menu fullscreen mute"},
	} {
		doc, styles := styled(t, fmt.Sprintf(`<!doctype html><%s id=x controls style="%s"></%s><audio id=no></audio>`, c.tag, c.size, c.tag))
		root := Layout(doc, styles, nil, skia.NewFonts(), 800)
		b := root.ByID("x")
		if b == nil || b.ContentW != c.w || b.ContentH != c.h || root.ByID("no") != nil {
			t.Fatalf("%s %q: %+v", c.tag, c.size, b)
		}
		has := map[string]MediaPart{}
		for _, m := range b.MediaParts(b.ContentW, b.ContentH) {
			has[m.Kind] = m
		}
		want := strings.Fields(c.want)
		for _, kind := range want {
			if _, ok := has[kind]; !ok {
				t.Errorf("%s %q has no %s", c.tag, c.size, kind)
			}
		}
		if len(has) != len(want) {
			t.Errorf("%s %q has %v, want %v", c.tag, c.size, has, want)
		}
		for kind, m := range has {
			got, along := b.MediaPartAt(m.X+m.W/4, m.Y+m.H/2)
			if kind != "time" && (got != kind || along != 0.25) {
				t.Errorf("%s %q: %s is hit as %q, %v", c.tag, c.size, kind, got, along)
			}
		}
	}
}

func TestVideoShowsKnownLength(t *testing.T) {
	doc, styles := styled(t, `<!doctype html><video id=x controls></video>`)
	doc.ByID("x").Media = &dom.Media{At: 61, Length: 3700}
	b := Layout(doc, styles, nil, skia.NewFonts(), 800).ByID("x")
	for _, m := range b.MediaParts(640, 360) {
		if m.Kind == "time" && m.Text != "1:01 / 1:01:40" {
			t.Errorf("shows %q", m.Text)
		}
	}
}
