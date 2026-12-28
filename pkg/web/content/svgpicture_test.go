package content

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
	skia "github.com/darianmavgo/gomium/web/raster"
)

// Pictures in a drawing load from their addresses, say so and are drawn.
func TestPicturesInDrawings(t *testing.T) {
	pic := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for i := range pic.Pix {
		pic.Pix[i] = []uint8{0, 0, 255, 255}[i%4]
	}
	var file bytes.Buffer
	if err := png.Encode(&file, pic); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, ".png"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(file.Bytes())
		case r.URL.Path == "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><body><svg width="200" height="100">
<image id="a" href="a.png" width="40" height="40"/>
<image id="b" xlink:href="b.png" x="50" width="40" height="40" preserveAspectRatio="xMidYMid slice"/>
<image id="c" href="none" x="100" width="40" height="40"/>
<image id="d" x="150" width="40" height="40" preserveAspectRatio="none"/></svg><script>
const log = [], d = document.getElementById("d");
for (const e of document.querySelectorAll("image")) for (const k of ["load", "error"]) e.addEventListener(k, () => log.push(k + " " + e.id));
onload = () => { log.sort(); log.push("window"); d.setAttribute("href", "d.png"); };
d.onload = () => { const c = document.createElement("canvas").getContext("2d"); c.drawImage(d, 0, 0); log.push(c.getImageData(5, 5, 1, 1).data.join()); };
</script>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), AsyncImages: true, WallClock: true, ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want, got := "error c,load a,load b,window,load d,0,0,255,255", any("")
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && got != want; time.Sleep(5 * time.Millisecond) {
		p.Tick()
		if got, err = p.EvalV8(t.Context(), "log.join()"); err != nil {
			t.Fatal(err)
		}
	}
	if got != want {
		t.Fatalf("events: got %v, want %s", got, want)
	}
	p.LayoutBox(800, nil)
	svg, ok := p.picture(p.Doc.First("svg")).(*skia.SVG)
	if !ok {
		t.Fatal("the drawing isn't there")
	}
	blue, none := color.NRGBA{B: 255, A: 255}, color.NRGBA{}
	for _, c := range []struct {
		x, y int
		want color.NRGBA
	}{{20, 20, blue}, {20, 4, none}, {20, 36, none}, {70, 4, blue}, {70, 36, blue}, {47, 20, none}, {93, 20, none}, {170, 2, blue}, {170, 38, blue}} {
		if got := svg.NRGBAAt(c.x, c.y); got != c.want {
			t.Errorf("at %d, %d: %v, want %v", c.x, c.y, got, c.want)
		}
	}
	if svg.NRGBAAt(120, 20) == none {
		t.Error("nothing stands for the picture that failed")
	}
}
