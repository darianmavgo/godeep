package content

import (
	"encoding/base64"
	"image"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFloatSize(t *testing.T) {
	// By the rule in Chromium's source, on a screen of 1920x1032. Its small
	// screen was compared with a running one: 320x240 on 800x600 is 284x213.
	for _, c := range []struct{ video, want image.Point }{
		{image.Pt(1920, 1080), image.Pt(384, 216)},
		{image.Pt(640, 480), image.Pt(384, 288)},
		{image.Pt(100, 100), image.Pt(384, 384)},
		{image.Pt(4000, 100), image.Pt(1536, 160)},
		{image.Pt(100, 4000), image.Pt(284, 825)},
	} {
		if got := floatSize(c.video, image.Pt(1920, 1032)); got != c.want {
			t.Errorf("%v: %v, want %v", c.video, got, c.want)
		}
	}
	if got := floatSize(image.Pt(320, 240), image.Pt(800, 600)); got != image.Pt(284, 213) {
		t.Error(got)
	}
	if got := fit(image.Pt(1600, 900), image.Pt(400, 400)); got != image.Pt(400, 225) {
		t.Error(got)
	}
	if got := fit(image.Pt(900, 1600), image.Pt(400, 400)); got != image.Pt(225, 400) {
		t.Error(got)
	}
}

// A page gives a video a window of its own after a click, and learns what is done
// with it there. Its events are the browser's, and not a script's.
func TestFloat(t *testing.T) {
	file, err := os.ReadFile("testdata/vp8.webm")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir() + "/float.html"
	if err := os.WriteFile(dir, []byte(`<!doctype html><video id=v muted loop src="data:video/webm;base64,`+base64.StdEncoding.EncodeToString(file)+`"></video><script>
		const log = [];
		for (const k of ["enterpictureinpicture", "leavepictureinpicture", "pause", "play"]) v.addEventListener(k, (e) => log.push(e.type + (e.isTrusted ? "" : " untrusted") + (v.matches(":picture-in-picture") ? " there" : "")));
		v.onloadeddata = () => v.requestPictureInPicture().catch((e) => log.push(e.name));
		onclick = () => v.requestPictureInPicture().then((w) => { log.push(w.width + "x" + w.height); w.onresize = () => log.push("now " + w.width + "x" + w.height); }, (e) => log.push(e.message));
	</script>`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, has := range []bool{true, false} {
		var f *Float
		o := Options{WallClock: true, ViewportWidth: 800, ViewportHeight: 600}
		if has {
			o.Float = func(n *Float) bool { f = n; return true }
		}
		p, err := LoadWithOptions(t.Context(), dir, o)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		log := func() string {
			v, err := p.EvalV8(t.Context(), `log.join(", ")`)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		sees := func(want string) {
			t.Helper()
			for end := time.Now().Add(10 * time.Second); log() != want; time.Sleep(2 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("log: %s\nwant %s", log(), want)
				}
				p.Tick()
			}
		}
		click := func() { p.LayoutBox(800, nil); p.Press(700, 500, nil); p.Release(700, 500, nil) }
		if !has {
			sees("NotSupportedError")
			continue
		}
		sees("NotAllowedError")
		click()
		size := f.Size
		if w, h := size.X, size.Y; w < FloatMinW || h < FloatMinH {
			t.Error(size)
		}
		so := "NotAllowedError, enterpictureinpicture there, " + strings.ReplaceAll(size.String()[1:len(size.String())-1], ",", "x")
		sees(so)
		if !p.Floating() || f.Closed() {
			t.Error("it isn't open")
		}
		f.Resized(image.Pt(400, 300), 1.5)
		so += ", now 400x300"
		sees(so)
		f.Play(true)
		so += ", play there"
		sees(so)
		for end := time.Now().Add(10 * time.Second); f.Picture() == nil || !f.State().Playing; time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no picture")
			}
			p.Tick()
		}
		f.Play(false)
		so += ", pause there"
		sees(so)
		f.Back()
		so += ", leavepictureinpicture"
		sees(so)
		if p.Floating() || !f.Closed() {
			t.Error("it is open")
		}
		first := f
		click()
		sees(so + ", enterpictureinpicture there, " + strings.ReplaceAll(f.Size.String()[1:len(f.Size.String())-1], ",", "x"))
		if f == first {
			t.Fatal("the same window")
		}
		p.Close()
		if !f.Closed() {
			t.Error("it outlives its page")
		}
	}
}
