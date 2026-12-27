package gomiumgio

import (
	"image"
	"image/color"
	"strconv"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// A page wider than the window goes to the right by the wheel, by the arrow keys and by
// the bar at the bottom, and is painted and clicked where it has got to.
func TestScrollAcross(t *testing.T) {
	const doc = `data:text/html,<title>x</title><body style="margin:0"><div style="width:3000px;height:2000px;background:linear-gradient(90deg,red 0 1500px,blue 1500px)"></div>` +
		`<div id=f style="position:fixed;left:200px;top:100px;width:100px;height:100px;background:lime"></div><b id=b style="position:absolute;left:1700px;top:300px;width:100px;height:100px;background:white"></b>` +
		`<script>var got="";addEventListener("click",e=>got=e.target.id+" "+[e.clientX,e.pageX])</script>`
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), doc)
	tab := r.win.tab()
	settled := func() {
		for range 50 {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(2 * time.Millisecond)
		}
	}
	at := func(want float64) {
		t.Helper()
		settled()
		if got := r.eval(`String(scrollX)`); got != strconv.FormatFloat(want, 'f', -1, 64) || tab.web.scrollX != want {
			t.Errorf("the page is %s to the right and the window %v, want %v", got, tab.web.scrollX, want)
		}
	}
	x0, y0 := float32(tab.viewX), float32(tab.viewY)
	is := func(img *image.RGBA, x, y int, want color.RGBA) {
		t.Helper()
		if got := img.RGBAAt(tab.viewX+x, tab.viewY+y); got != want {
			t.Errorf("at %d,%d there is %v, not %v", x, y, got, want)
		}
	}
	red, blue, lime, white := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{255, 255, 255, 255}
	at(0)
	r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(x0+500, y0+400), Scroll: f32.Pt(1300, 0)})
	at(1300)
	size := image.Pt(1264, 892)
	img := shot(t, r.win, "across", size)
	is(img, 150, 150, red)
	is(img, 250, 150, lime)
	is(img, 350, 150, blue)
	is(img, 450, 350, white)
	r.click(x0+450, y0+350)
	settled()
	if got := r.eval(`got`); got != "b 450,1750" {
		t.Errorf("a click hit %q", got)
	}
	r.click(x0+250, y0+150)
	settled()
	if got := r.eval(`got`); got != "f 250,1550" {
		t.Errorf("a click hit %q", got)
	}
	r.press(key.NameLeftArrow, 0)
	at(1260)
	r.press(key.NameRightArrow, 0)
	at(1300)
	r.eval(`scrollTo(100,50)`)
	at(100)
	if tab.web.scrollY != 50 {
		t.Errorf("the window is %v down, not 50", tab.web.scrollY)
	}
	// The bar: from its thumb to the right end.
	_, _, _, thumb, wide, ok := tab.acrossBar(r.gtx(), tab.viewSize, tab.web.cacheScale)
	if !ok {
		t.Fatal("there is no bar at the bottom")
	}
	bx, by := x0+float32(thumb+wide/2), y0+float32(tab.viewSize.Y-6)
	r.pointer(pointer.Press, bx, by, pointer.ButtonPrimary)
	settled()
	r.pointer(pointer.Move, bx+2000, by, pointer.ButtonPrimary)
	settled()
	r.pointer(pointer.Release, bx+2000, by, 0)
	settled()
	if tab.web.scrollX != tab.web.across.most || tab.web.scrollX < 1500 {
		t.Errorf("the bar has got the window to %v of %v", tab.web.scrollX, tab.web.across.most)
	}
	r.eval(`document.body.style.overflowX="hidden";scrollTo(400,0)`)
	at(400)
	r.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(x0+500, y0+400), Scroll: f32.Pt(300, 0)})
	at(400)
}
