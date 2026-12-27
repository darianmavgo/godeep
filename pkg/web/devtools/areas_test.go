package devtools

import (
	"image"
	"image/color"
	"testing"
	"time"
)

// "Scrolling performance issues" and "Layer borders", at places of Chromium 162's pictures
// of the same page.
func TestAreas(t *testing.T) {
	const page = `<!doctype html><style>body{margin:0;height:2000px} div{position:absolute;width:100px;height:80px;background:#eef}</style>
<div id=touch style="left:20px;top:20px">a</div><div id=calm style="left:140px;top:20px">b</div><div id=wheel style="left:260px;top:20px;overflow:auto"><p style="height:300px;margin:0">c</p></div>
<div style="left:380px;top:20px;touch-action:pan-y">d</div><div style="left:500px;top:20px;transform:translateZ(0)">e</div><div style="left:620px;top:20px;will-change:opacity">f</div>
<div style="left:20px;top:420px;position:fixed">g</div><canvas width=100 height=80 style="position:absolute;left:140px;top:420px"></canvas>
<script>touch.addEventListener("touchstart", () => {}); calm.addEventListener("touchstart", () => {}, { passive: true }); calm.addEventListener("wheel", () => {}, { passive: true });
wheel.addEventListener("wheel", () => {}); addEventListener("wheel", () => {}); addEventListener("touchmove", () => {})</script>`
	o := newOwn(t, site(t, map[string]string{"/": page})+"/")
	o.settle(100 * time.Millisecond)
	p := o.b.page
	held := map[string]image.Rectangle{}
	for _, a := range p.HeldAreas() {
		k := a.May
		if a.Wheel {
			k = "wheel"
		}
		held[k] = held[k].Union(a.Rectangle)
	}
	want := map[string]image.Rectangle{"NONE": image.Rect(20, 20, 120, 100), "PAN_Y": image.Rect(380, 20, 480, 100), "wheel": image.Rect(260, 20, 360, 320)}
	for k, r := range want {
		if held[k] != r {
			t.Errorf("%s is held in %v, not %v", k, held[k], r)
		}
	}
	if len(held) != len(want) {
		t.Errorf("held: %v", held)
	}
	var layers []image.Rectangle
	for _, l := range p.LayerAreas() {
		layers = append(layers, l.Rectangle)
	}
	for _, r := range []image.Rectangle{image.Rect(0, 0, 800, 2000), image.Rect(260, 20, 360, 320), image.Rect(500, 20, 600, 100), image.Rect(620, 20, 720, 100), image.Rect(20, 420, 120, 500), image.Rect(140, 420, 240, 500)} {
		has := false
		for _, l := range layers {
			has = has || l.Min == r.Min && l.Dy() == r.Dy() && max(l.Dx(), r.Dx())-min(l.Dx(), r.Dx()) < 20 // a scroll bar
		}
		if !has {
			t.Errorf("no layer %v among %v", r, layers)
		}
	}
	if len(layers) != 6 {
		t.Errorf("%d layers: %v", len(layers), layers)
	}

	for _, c := range []struct {
		command string
		x, y    int
		want    color.NRGBA
	}{
		{"setShowScrollBottleneckRects", 20, 60, color.NRGBA{239, 229, 60, 255}},
		{"setShowScrollBottleneckRects", 60, 60, color.NRGBA{238, 237, 232, 255}},
		{"setShowDebugBorders", 500, 60, color.NRGBA{101, 174, 126, 255}},
	} {
		o.do("Overlay."+c.command, `{"show":true}`)
		if got := o.picture().NRGBAAt(c.x, c.y); !close3(got, c.want) {
			t.Errorf("%s: %d, %d is %v, not %v", c.command, c.x, c.y, got, c.want)
		}
		o.do("Overlay."+c.command, `{"show":false}`)
		if o.s.Overlay().Shows() {
			t.Error(c.command, "stays")
		}
	}
}

// A listener on the document that stops the wheel holds all of the page, once.
func TestAreasOfAll(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!doctype html><body style="margin:0"><div style="height:1500px"><p>a<p>b</div><script>addEventListener("wheel", () => {}, { passive: false }); document.addEventListener("touchmove", () => {}, { passive: false })</script>`})+"/")
	o.settle(100 * time.Millisecond)
	l := o.b.page.HeldAreas()
	if len(l) != 2 || l[0].May != "NONE" || !l[1].Wheel || l[0].Dy() < 1500 || l[1].Dy() < 1500 || l[0].Min != (image.Point{}) {
		t.Errorf("held: %v", l)
	}
}
