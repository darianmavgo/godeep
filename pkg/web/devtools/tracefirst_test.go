package devtools

import (
	"encoding/base64"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"
)

// TestTracedStill: a recording has a picture of a page that doesn't change, as Chromium's has,
// and no painting for it.
func TestTracedStill(t *testing.T) {
	at := site(t, map[string]string{"/a": `<!doctype html><body style="margin:0;background:#00f"><script>1</script><div style="height:3000px">`})
	b := newTab(t, at+"/a")
	c := newTalker(t, b)
	c.eval(`scrollTo(0, 400)`)
	b.page.RenderViewport(image.NewNRGBA(image.Rect(0, 0, 800, 600)), 1, nil)
	record := func(params string) map[string][]traced {
		c.must("Tracing.start", params)
		for range 20 {
			time.Sleep(5 * time.Millisecond)
			b.tick()
		}
		return c.recording()
	}
	m := record(recordAll)
	if len(m["Screenshot"]) != 1 || len(m["Paint"]) != 0 || len(m["DrawFrame"]) != 0 {
		t.Fatalf("%d pictures, %d paintings, %d frames", len(m["Screenshot"]), len(m["Paint"]), len(m["DrawFrame"]))
	}
	shot, err := base64.StdEncoding.DecodeString(m["Screenshot"][0].Args["snapshot"].(string))
	if err != nil {
		t.Fatal(err)
	}
	p, err := jpeg.Decode(strings.NewReader(string(shot)))
	if err != nil || p.Bounds() != image.Rect(0, 0, 500, 375) {
		t.Fatal("the picture:", p, err)
	}
	if r, g, b, _ := p.At(250, 180).RGBA(); r>>8 > 20 || g>>8 > 20 || b>>8 < 230 {
		t.Errorf("the picture shows %d %d %d", r>>8, g>>8, b>>8)
	}
	if m = record(`{"categories":"-*,devtools.timeline"}`); len(m["Screenshot"]) != 0 {
		t.Error("a picture that wasn't asked for")
	}
}
