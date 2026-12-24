package gomiumgio

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
)

const fullHTML = `<!doctype html><style>body{margin:0} #b{display:block;width:300px;height:100px} #box{width:300px;height:150px;transform:scale(.5);margin:7px} #box:fullscreen{color:rgb(1, 2, 3)}</style>
<button id=b>full</button><div style="height:900px"></div><div style="transform:rotate(9deg)"><div id=box><button id=in style="display:block;width:200px;height:80px">out</button></div></div><div style="height:2000px"></div>
<script>
log = [];
const $ = (id) => document.getElementById(id);
for (const e of ["fullscreenchange", "fullscreenerror"]) document.addEventListener(e, (ev) => log.push(e + ":" + ev.target.id + ":" + !!document.fullscreenElement));
addEventListener("keydown", (e) => log.push("key " + e.key));
$("b").onclick = () => $("box").requestFullscreen().then(() => log.push("in"), (e) => log.push(e.name));
$("in").onclick = () => document.exitFullscreen().then(() => log.push("out"));
state = () => { const r = $("box").getBoundingClientRect(); return [document.fullscreenElement ? document.fullscreenElement.id : "-", r.x, r.y, r.width, r.height, innerWidth, innerHeight, $("box").matches(":fullscreen"), scrollY].join(" "); };
</script>`

// A page's element gets the whole window, without the tabs and the bar, and
// gives it back to a script, to Escape and to another tab.
func TestFullscreen(t *testing.T) {
	waitLikeTheWindow(t)
	w := open(t, writeHTML(t, "a.html", fullHTML))
	r := newRig(image.Pt(800, 600))
	run := func() {
		for range 40 {
			time.Sleep(5 * time.Millisecond)
			r.frame(16*time.Millisecond, w.win.Frame)
			w.takeBack(-1)
		}
	}
	str := func(js string) string {
		t.Helper()
		if err := w.WebPage().Eval("document.title = (() => { "+strings.TrimSpace(js)+" })()", "test"); err != nil {
			t.Fatal(err)
		}
		return w.WebPage().Doc.First("title").TextContent()
	}
	want := func(what, js, want string) {
		t.Helper()
		if got := str(js); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	run()
	before := str(`return state()`)
	want("a script alone may not", `$("box").requestFullscreen().catch(() => {}); return String(document.fullscreenEnabled) + (document.fullscreenElement === null)`, "truetrue")
	run()
	want("it is told", `return log.splice(0).join()`, "fullscreenerror:box:false")

	enter := func() {
		t.Helper()
		r.click(50, 150)
		run()
		want("full", `return state() + log.splice(0).join()`, "box 0 0 800 600 800 600 true 0in,fullscreenchange:box:true")
	}
	enter()
	r.click(50, 40) // the button in it, where the tabs were
	run()
	want("a script ends it", `return state() + log.splice(0).join()`, before+"out,fullscreenchange:box:false")

	enter()
	r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	run()
	want("Escape ends it, and the page hears no key", `return state() + log.splice(0).join()`, before+"fullscreenchange:box:false")

	enter()
	w.win.OpenTab("", true)
	run()
	if w.web.full || w.win.full.tab != nil {
		t.Error("another tab is shown and the page still has the window")
	}
	w.win.selectTab(0)
	run()
	want("another tab ends it", `return state()`, before)
}

// The page hears that it has the full screen when the window has stopped
// growing, however many steps that takes, and the same on the way back.
func TestFullscreenSteps(t *testing.T) {
	waitLikeTheWindow(t)
	on := false
	w := open(t, writeHTML(t, "a.html", fullHTML))
	w.opt.Fullscreen = &Fullscreen{Set: func(v bool) { on = v }, On: func() bool { return on }}
	w.win.opt.Fullscreen = w.opt.Fullscreen
	r := newRig(image.Pt(800, 600))
	run := func(n int) {
		for range n {
			time.Sleep(time.Millisecond)
			r.frame(16*time.Millisecond, w.win.Frame)
			w.takeBack(-1)
		}
	}
	run(40)
	if err := w.WebPage().Eval(`document.addEventListener("fullscreenchange", () => { document.title += innerWidth + "x" + innerHeight + ";" })`, "test"); err != nil {
		t.Fatal(err)
	}
	step := func(sizes ...image.Point) {
		for _, s := range sizes {
			r.size = s
			run(5)
		}
		run(60)
	}
	r.click(50, 150)
	step(image.Pt(900, 700), image.Pt(1100, 800), image.Pt(1200, 900))
	r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	step(image.Pt(1000, 800), image.Pt(800, 600))
	h := w.web.viewH
	got := w.WebPage().Doc.First("title").TextContent()
	if want := fmt.Sprintf("1200x900;800x%v;", math.Round(h)); got != want {
		t.Errorf("sizes in fullscreenchange: %q, want %q", got, want)
	}
}

// A player in a frame gets the full screen, which its element has in the page
// around it, and keys reach it there.
func TestFullscreenInFrame(t *testing.T) {
	waitLikeTheWindow(t)
	inner := `<!doctype html><style>body{margin:0}#v{width:200px;height:90px;background:red}</style><div id=v></div><script>
const tell = (s) => parent.postMessage(s, "*"), say = (e) => tell(e.type + (e.key ? " " + e.key : "") + ":" + (document.fullscreenElement ? document.fullscreenElement.id : "-") + ":" + innerWidth);
document.addEventListener("fullscreenchange", say); document.addEventListener("keydown", say);
v.onclick = () => { if (document.fullscreenElement) document.exitFullscreen(); else v.requestFullscreen().catch((e) => tell(e.message)); };
</script>`
	outer := `<!doctype html><style>body{margin:0}iframe{display:block;margin:10px;border:5px solid;width:300px;height:150px}</style><iframe id=f ATTR srcdoc='` + strings.ReplaceAll(inner, "'", "&#39;") + `'></iframe><div style="height:3000px"></div><script>
log = []; onmessage = (e) => log.push(e.data); document.addEventListener("fullscreenchange", (e) => log.push("outer " + e.target.id + ":" + (document.fullscreenElement ? document.fullscreenElement.id : "-") + ":" + innerWidth));
</script>`
	for _, c := range []struct{ attr, want string }{
		{"", "full"}, {`sandbox="allow-scripts"`, "no"}, {`sandbox="allow-scripts" allowfullscreen`, "full"},
	} {
		w := open(t, writeHTML(t, "a.html", strings.Replace(outer, "ATTR", c.attr, 1)))
		r := newRig(image.Pt(800, 600))
		run := func() {
			for range 60 {
				time.Sleep(2 * time.Millisecond)
				r.frame(16*time.Millisecond, w.win.Frame)
				w.takeBack(-1)
			}
		}
		page := w.WebPage()
		check := func(what, want string, full bool) {
			t.Helper()
			run()
			got, err := page.EvalV8(t.Context(), `log.splice(0).sort().join()`)
			if err != nil || got != want || page.Fullscreen() != full {
				t.Errorf("%s, %s: %q, %v, full %v, want %q", c.attr, what, got, err, page.Fullscreen(), want)
			}
		}
		check("before", "", false)
		r.click(60, 150)
		if c.want == "no" {
			check("asked", "Disallowed by permissions policy", false)
			continue
		}
		const in, out = "fullscreenchange:v:800,outer f:f:800", "fullscreenchange:-:300,outer f:-:800"
		check("asked", in, true)
		r.router.Queue(key.Event{Name: "K", State: key.Press}, key.Event{Name: "K", State: key.Release})
		check("a key", "keydown k:v:800", true)
		r.click(60, 150)
		check("a script ends it", out, false)
		r.click(60, 150)
		check("again", in, true)
		r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		check("Escape", out, false)
	}
}
