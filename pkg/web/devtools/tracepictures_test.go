package devtools

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
)

// Pictures are in a recording as they are decoded and painted, by which the panel tells
// which are larger than they are shown.
func TestTracedPictures(t *testing.T) {
	run := time.Now().UnixNano() // decoded pictures are kept, so each run of the test needs its own
	file := func(shade uint8) string {
		m := image.NewNRGBA(image.Rect(0, 0, 400, 200))
		for i := range m.Pix {
			m.Pix[i] = uint8(i*i>>7) ^ shade
		}
		m.SetNRGBA(0, 0, color.NRGBA{A: 255})
		m.SetNRGBA(1, 0, color.NRGBA{uint8(run >> 24), uint8(run >> 16), uint8(run >> 32), 255})
		var b bytes.Buffer
		if err := png.Encode(&b, m); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	at := site(t, map[string]string{"/": "<title>empty</title>", "/a.png": file(1), "/b.png": file(2), "/c.png": file(3), "/d.png": file(4), "/far.png": file(5),
		"/a": `<body style="margin:0"><style>img, div { display: block; width: 100px; height: 50px }</style>
		<img src="/a.png" loading="eager">
		<picture><img src="/b.png" srcset="/b.png 1x" style="object-fit: cover; width: 50px"></picture>
		<div style="background: url(/c.png)"></div>
		<div style="height: 1000px"></div><img src="/d.png">
		<div style="height: 6000px"></div><img src="/far.png">`})
	b := newTab(t, at+"/")
	c := newTalker(t, b)
	c.must("Tracing.start", recordAll)
	b.Navigate(at + "/a")
	img := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		b.page.RenderViewport(img, 1, nil)
		b.tick()
	}
	m := c.recording()
	got := map[string]string{}
	refs := map[any]string{}
	for i, e := range m["PaintImage"] {
		data, _ := e.Args["data"].(map[string]any)
		name := strings.TrimPrefix(e.data("url").(string), at)
		for _, k := range []string{"nodeId", "frame", "url"} {
			if data[k] == nil {
				t.Errorf("%s has no %s", name, k)
			}
			delete(data, k)
		}
		s, _ := json.Marshal(data)
		if got[name] = string(s); e.Ph != "X" || i >= len(m["Draw LazyPixelRef"]) {
			t.Fatalf("%s: %+v, %d drawn", name, e, len(m["Draw LazyPixelRef"]))
		}
		refs[m["Draw LazyPixelRef"][i].Args["LazyPixelRef"]] = name
	}
	for name, want := range map[string]string{
		"/a.png":   `{"height":50,"isCSS":false,"isPicture":false,"loadingAttribute":"eager","nodeName":"IMG","srcHeight":200,"srcWidth":400,"srcsetAttribute":"","width":100,"x":0,"y":0}`,
		"/b.png":   `{"height":50,"isCSS":false,"isPicture":true,"loadingAttribute":"","nodeName":"IMG","srcHeight":200,"srcWidth":200,"srcsetAttribute":"/b.png 1x","width":50,"x":0,"y":50}`,
		"/c.png":   `{"height":50,"isCSS":true,"nodeName":"DIV","srcHeight":200,"srcWidth":400,"width":100,"x":0,"y":100}`,
		"/d.png":   `{"height":50,"isCSS":false,"isPicture":false,"loadingAttribute":"","nodeName":"IMG","srcHeight":200,"srcWidth":400,"srcsetAttribute":"","width":100,"x":0,"y":1150}`,
		"/far.png": "",
	} {
		if got[name] != want {
			t.Errorf("%s: %s, want %s", name, got[name], want)
		}
	}
	decoded := map[string]bool{}
	for _, e := range m["Decode LazyPixelRef"] {
		decoded[refs[e.Args["LazyPixelRef"]]] = true
	}
	if !decoded["/a.png"] || !decoded["/c.png"] || len(m["ImageDecodeTask"]) != 5 || len(m["Decode Image"]) != 5 || m["Decode Image"][0].Args["imageType"] != "png" {
		t.Errorf("decoded %v, %d tasks: %+v", decoded, len(m["ImageDecodeTask"]), m["Decode Image"])
	}
}
