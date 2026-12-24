package content

import (
	"strings"
	"testing"
)

func pressPage(t *testing.T, html string) *Page {
	t.Helper()
	p, err := LoadHTMLWithOptions(t.Context(), "http://press.test/", "<!doctype html><style>body{margin:0}</style>"+html, Options{ViewportWidth: 400, ViewportHeight: 300, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.LayoutBox(400, nil)
	return p
}

func eval(t *testing.T, p *Page, code string) string {
	t.Helper()
	s, err := p.EvalV8(t.Context(), code)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Trim(s, `"`)
}

// The way between a thumb of 16px at both ends of a slider of 116px is 100px.
const slider = `<input id=s type=range value=50 style="margin:0;width:116px">`

func TestSliderFollowsTheMouse(t *testing.T) {
	p := pressPage(t, slider+`<script>log=[];for(const e of ["input","change","mousedown","mouseup","click"])s.addEventListener(e,()=>log.push(e+s.value))</script>`)
	s := p.Doc.ByID("s")
	res := p.Press(33, 8, nil)
	if res.Focus != s || s.Get("value") != "25" {
		t.Fatalf("a press beside the thumb: focus %v, value %q", res.Focus, s.Get("value"))
	}
	p.MouseMove(60, 90) // off the slider, which still has the mouse
	p.MouseMove(500, 90)
	if s.Get("value") != "100" {
		t.Errorf("past the end it is at %q", s.Get("value"))
	}
	p.MouseMove(80, 90)
	p.Release(80, 90, s)
	p.MouseMove(20, 8)
	if got := eval(t, p, `log.join()`); got != "mousedown50,input25,input52,input100,input72,change72" {
		t.Error(got)
	}
	// By its thumb, it does not jump to the mouse.
	p.Press(84, 8, s)
	if s.Get("value") != "72" {
		t.Errorf("a press on the thumb moves it to %q", s.Get("value"))
	}
	p.MouseMove(94, 8)
	p.Release(94, 8, s)
	if s.Get("value") != "82" {
		t.Errorf("ten pixels take it to %q", s.Get("value"))
	}
}

func TestSliderWithoutScripts(t *testing.T) {
	p := pressPage(t, slider+`<input id=d disabled type=range value=50 style="display:block;margin:0;width:116px">`)
	p.Click(33, 8, nil)
	if v := p.Doc.ByID("s").Get("value"); v != "25" {
		t.Errorf("at %q", v)
	}
	d := p.Doc.ByID("d")
	_, y, _, h, _ := p.Rect(d)
	p.Click(33, y+h/2, nil)
	if v := d.Get("value"); v != "50" {
		t.Errorf("a disabled one goes to %q", v)
	}
}

func TestSliderKeys(t *testing.T) {
	p := pressPage(t, `<input id=s type=range min=0 max=1 step=0.1 value=0.5>`)
	s := p.Doc.ByID("s")
	for _, c := range [][2]string{{"ArrowRight", "0.6"}, {"ArrowDown", "0.5"}, {"PageUp", "0.6"}, {"End", "1"}, {"ArrowUp", "1"}, {"Home", "0"}} {
		p.KeyInput(s, KeyInputEvent{Key: c[0]})
		if v := s.Get("value"); v != c[1] {
			t.Errorf("%s: %q, want %q", c[0], v, c[1])
		}
	}
}

// A page's own dragging gets the events that it gets in Chromium.
func TestPressMoveRelease(t *testing.T) {
	p := pressPage(t, `<div id=a style="width:50px;height:50px"></div><div id=b style="width:50px;height:50px"></div><script>
		log=[]; for (const e of ["pointerdown","mousedown","pointermove","mousemove","pointerup","mouseup","click","gotpointercapture","lostpointercapture"])
			document.addEventListener(e, (ev) => log.push(e + " " + (ev.target.id || ev.target.localName) + " " + ev.buttons), true);
		take = () => { const s = log.join(); log = []; return s }</script>`)
	p.Press(10, 10, nil)
	eval(t, p, `take()`)
	p.MouseMove(10, 70)
	if got := eval(t, p, `take()`); got != "pointermove b 1,mousemove b 1" {
		t.Error("held:", got)
	}
	p.Release(10, 70, nil)
	if got := eval(t, p, `take()`); got != "pointerup b 0,mouseup b 0,click body 0" {
		t.Error("let go elsewhere:", got)
	}
	eval(t, p, `a.addEventListener("pointerdown", (e) => { a.setPointerCapture(e.pointerId); e.preventDefault() }); ""`)
	p.Press(10, 10, nil)
	p.MouseMove(10, 70)
	p.Release(10, 70, nil)
	p.MouseMove(10, 80)
	got := eval(t, p, `take()`)
	if want := "pointermove a 0,mousemove a 0,pointerdown a 1,gotpointercapture a 1,pointermove a 1,pointerup a 0,lostpointercapture a 0,click a 0,pointermove b 0,mousemove b 0"; got != want {
		t.Errorf("captured:\n%s, want\n%s", got, want)
	}
}

func TestReleaseElsewhereDoesNotClick(t *testing.T) {
	p := pressPage(t, `<input id=c type=checkbox style="margin:0;width:20px;height:20px"><a id=l href="/x" style="position:absolute;top:50px;left:0">link</a>`)
	c := p.Doc.ByID("c")
	p.Press(10, 10, nil)
	if c.HasAttr("checked") {
		t.Error("the press alone checks the box")
	}
	p.Release(200, 200, nil)
	if c.HasAttr("checked") {
		t.Error("letting go beside it checks the box")
	}
	p.Click(10, 10, nil)
	if !c.HasAttr("checked") {
		t.Error("a click does not check the box")
	}
	p.Press(5, 55, nil)
	if res := p.Release(200, 200, nil); res.Navigate != "" {
		t.Error("letting go beside a link follows it")
	}
}

func TestStepUp(t *testing.T) {
	p := pressPage(t, `<input id=n type=number min=1 max=10 step=3 value=2><input id=t>`)
	if got := eval(t, p, `const r=[]; n.stepUp(); r.push(n.value); n.stepUp(5); r.push(n.value); n.stepDown(); r.push(n.value); n.value=2; n.stepDown(); r.push(n.value); try { t.stepUp() } catch (e) { r.push(e.name) } r.join()`); got != "4,10,7,1,InvalidStateError" {
		t.Error(got)
	}
}

// The press moves the focus, to what can have it or away.
func TestPressMovesTheFocus(t *testing.T) {
	p := pressPage(t, `<input id=f style="display:block"><button id=b type=button>b</button><button id=off disabled>o</button><div id=d tabindex=-1>d<i id=i>i</i></div><p id=t>text</p>
		<script>log=[];f.onblur=()=>log.push("blur");b.onfocus=()=>log.push("focus");b.onmousedown=()=>log.push("down");b.onmouseup=()=>log.push("up")</script>`)
	at := func(id string) (x, y float64) {
		x, y, w, h, _ := p.Rect(p.Doc.ByID(id))
		return x + min(w/2, 3), y + h/2
	}
	f := p.Doc.ByID("f")
	fx, fy := at("f")
	p.Click(fx, fy, nil)
	for _, c := range [][2]string{{"b", "b"}, {"i", "d"}, {"t", ""}, {"off", ""}} {
		x, y := at(c[0])
		res := p.Click(x, y, f)
		if c[1] == "" && !res.Blur || c[1] != "" && res.Focus != p.Doc.ByID(c[1]) {
			t.Errorf("a click on %s: focus %v, blur %v", c[0], res.Focus, res.Blur)
		}
		fx, fy = at("f")
		p.Click(fx, fy, res.Focus)
	}
	if got := eval(t, p, `log.slice(0,4).join()`); got != "down,blur,focus,up" {
		t.Error(got)
	}
	eval(t, p, `b.onmousedown = (e) => e.preventDefault(); ""`)
	x, y := at("b")
	if res := p.Click(x, y, f); res.Focus != nil || res.Blur {
		t.Errorf("a canceled mousedown moves the focus: %+v", res)
	}
}
