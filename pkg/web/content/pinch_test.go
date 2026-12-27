package content

import (
	"math"
	"testing"
	"time"
)

// With Shift held, the mouse on an emulated telephone pinches: the scale is Chromium
// 162's (exp of 0.002 for each pixel up, at most 5 and no less than all of the page), the
// point where the drag began stays, or the edge that it is less than 100 pixels from. A
// finger then moves what is shown first and the page after that.
func TestPinch(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://pinch.test/", `<!doctype html><meta name=viewport content="width=device-width"><body style="margin:0"><div id=a style="height:3000px">x</div><div id=f style="position:fixed;left:10px;top:20px;width:50px;height:30px"></div>
<script>
const got=[], v=visualViewport, r=(n)=>Math.round(n*100)/100;
for (const k of ["resize","scroll","scrollend"]) v.addEventListener(k,()=>got.at(-1)===k||got.push(k));
addEventListener("touchmove",(e)=>got.at(-1)==="move"+e.shiftKey||got.push("move"+e.shiftKey));
function now(){return [v.scale,v.width,v.height,v.offsetLeft,v.offsetTop,v.pageTop,scrollY,innerWidth,innerHeight,document.getElementById("f").getBoundingClientRect().y].map(r).join()+" "+got.splice(0).join(" ")}
</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.SetViewport(1000, 900)
	p.Emulate(&Emulation{Metrics: true, Width: 390, Height: 844, Ratio: 1, Mobile: true, Meta: true, Overlay: true, Touch: 1, Mouse: true})
	p.LayoutBox(390, nil)
	is := func(want string) {
		t.Helper()
		p.Tick()
		got, _, err := p.Runtime.EvalText("now()", "t")
		if err != nil || got != want {
			t.Errorf("\n got %s %v\nwant %s", got, err, want)
		}
	}
	is("1,390,844,0,0,0,0,390,844,20 ")
	at := func(x, y float64) { p.Glass = &Glass{X: x, Y: y, Zoom: 1} }
	drag := func(shift bool, x, y float64, to ...float64) {
		p.Held = Held{Shift: shift}
		at(x, y)
		p.Press(0, 0, nil)
		for _, y = range to {
			at(x, y)
			p.MouseMove(0, y) // the window's idea of the place, which is late
			p.Tick()
		}
		at(x, y)
		time.Sleep(flingStops + 10*time.Millisecond) // it rests, and flings nothing
		p.Release(0, 0, nil)
		p.Glass = nil
		time.Sleep(scrollRest + 20*time.Millisecond)
	}
	drag(true, 200, 600, 590, 500, 400, 300)
	is("1.82,214.04,463.2,90.24,270.71,270.71,0,390,844,20 movetrue resize scroll movetrue resize scroll movetrue resize scroll movetrue resize scroll scrollend")
	if x, y, ok := p.ScrollAsked(); !ok || math.Abs(x-90.24) > 0.01 || math.Abs(y-270.71) > 0.01 {
		t.Errorf("the window is to show %v, %v, %v", x, y, ok)
	}
	if s := p.ShownScale(1); math.Abs(s-1.822) > 0.001 {
		t.Errorf("the window shows it at %v", s)
	}
	if most, hand := p.Across(); !hand || most != 176 {
		t.Errorf("it scrolls %v to the right, %v", most, hand)
	}
	drag(false, 200, 600, 591, 100) // the way less 8 CSS pixels, of which 110 are left of what is shown
	want := 491/1.8221 + 9/1.8221 - 8 - (380.8 - 270.71)
	if math.Abs(p.scrollY-want) > 4 || math.Abs(p.spot.y-380.8) > 0.1 {
		t.Errorf("a finger has scrolled the page to %v and what is shown to %v, want %v and 380.8", p.scrollY, p.spot.y, want)
	}
	p.ScrollWindow(0, 0)
	drag(true, 50, 800, 100) // near the left and the bottom edge
	drag(true, 50, 800, 100)
	if p.emu.fit.scale != 5 || math.Abs(p.spot.x-90.24) > 0.1 || math.Abs(p.spot.y-(844-844/5.)) > 0.1 {
		t.Errorf("the most is %v at %v", p.emu.fit.scale, p.spot)
	}
	drag(true, 200, 100, 800)
	drag(true, 200, 100, 800)
	if p.emu.fit.scale != 1 || p.spot.x != 0 || p.spot.y != 0 {
		t.Errorf("the least is %v at %v", p.emu.fit.scale, p.spot)
	}
	p.SetScale(2)
	p.boxDirty = true
	p.LayoutBox(390, nil)
	if p.emu.fit.scale != 2 {
		t.Errorf("after a layout the scale is %v", p.emu.fit.scale)
	}
	p.zoomAround(2.5, 300, 300)
	at0 := p.spot
	e := *p.emu.Emulation
	e.Touch, e.Mouse = 0, false
	p.Emulate(&e)
	p.LayoutBox(390, nil)
	if p.emu.fit.scale != 2.5 || p.spot.x != at0.x || p.spot.y != at0.y {
		t.Errorf("without touch the scale is %v at %v, not 2.5 at %v", p.emu.fit.scale, p.spot, at0)
	}
	if p.ResetScale(); p.emu.fit.scale != 1 {
		t.Errorf("its own scale is %v", p.emu.fit.scale)
	}
}

// Two fingers pinch by how far they are apart, from 30 pixels further than at first on. The
// numbers are Chromium 162's for the same points, which it takes as enlarged with the page.
func TestTwoFingersPinch(t *testing.T) {
	for _, c := range []struct {
		style string
		desk  bool
		spans []float64
		want  [][4]float64 // scale, offsets of the visual viewport, for each span after the first; -1: not compared, as the fingers are beyond the device's edge
	}{
		{"", false, []float64{100, 120, 128, 132, 136}, [][4]float64{{1, 0, 0}, {1, 0, 0}, {1.0154, 3, 6}, {1.0622, 10, 18}}},
		{"", false, []float64{100, 200, 260}, [][4]float64{{1.5385, 70, 140}, {3.0769, 100, 200}}},
		{"", false, []float64{40, 80, 100}, [][4]float64{{1, 0, 0}, {1, 0, 0}}},
		{"", true, []float64{100, 300, 600}, [][4]float64{{2.3077, 113, 227}, {4, -1, -1}}},
		{"touch-action:pan-y", false, []float64{100, 200}, [][4]float64{{1, 0, 0}}},
	} {
		p, err := LoadHTML(t.Context(), "https://pinch.test/", `<!doctype html><meta name=viewport content="width=device-width"><body style="margin:0;height:3000px;`+c.style+`">`, nil)
		if err != nil {
			t.Fatal(err)
		}
		p.Emulate(&Emulation{Metrics: true, Width: 390, Height: 844, Ratio: 1, Mobile: !c.desk, Meta: !c.desk, Overlay: !c.desk, Touch: 5})
		p.LayoutBox(390, nil)
		at := func(span float64) []Finger {
			return []Finger{{ID: 0, X: 200 + p.scrollX, Y: 400 - span/2 + p.scrollY, Force: 1}, {ID: 1, X: 200 + p.scrollX, Y: 400 + span/2 + p.scrollY, Force: 1}}
		}
		for _, f := range at(c.spans[0]) {
			p.FingerDown(f, nil)
		}
		for i, span := range c.spans[1:] {
			p.FingersMove(at(span))
			w := c.want[i]
			if got := p.emu.fit.scale; math.Abs(got-w[0]) > 0.001 || w[1] >= 0 && (math.Abs(p.spot.x-w[1]) > 1.5 || math.Abs(p.spot.y-w[2]) > 1.5) { // Chromium scrolls by whole pixels
				t.Errorf("%v %s: at %v the scale is %.4f at %.1f, %.1f, want %v", c.spans, c.style, span, got, p.spot.x, p.spot.y, w)
			}
		}
		p.FingerUp(1, time.Time{}, nil)
		p.FingerUp(0, time.Time{}, nil)
		p.Close()
	}
}
