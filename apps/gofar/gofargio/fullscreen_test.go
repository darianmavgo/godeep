package gofargio

import (
	"image"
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
