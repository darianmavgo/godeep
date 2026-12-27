package gomiumgio

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
)

const keysHTML = `<!doctype html><style>body{margin:0}</style><button id=b>b</button><a id=a href="#there">a</a><input type=checkbox id=c>
<form onsubmit="log.push('submit ' + event.submitter.id); return false"><input id=t><button id=ok>ok</button></form><div style="height:4000px"></div>
<script>
log = [];
for (const n of ["keydown", "keypress", "keyup", "click", "mousedown"]) document.addEventListener(n, (e) => {
	log.push(n + " " + (e.target.id || e.target.localName) + (e.key ? " " + e.code + (e.repeat ? " again" : "") : " " + e.detail));
	if (n === "keydown" && e.key === window.stop) e.preventDefault();
}, true);
</script>`

// Keys reach a page wherever its focus is, and before anyone has clicked in
// it, and do what is theirs unless a script stops them. What scripts hear is
// what they hear in Chrome.
func TestPageKeys(t *testing.T) {
	waitLikeTheWindow(t)
	w := open(t, writeHTML(t, "a.html", keysHTML))
	r := newRig(image.Pt(800, 600))
	run := func() {
		for range 40 {
			time.Sleep(time.Millisecond)
			r.frame(16*time.Millisecond, w.win.Frame)
			w.takeBack(-1)
		}
	}
	js := func(js string) {
		t.Helper()
		if err := w.WebPage().Eval(js, "test"); err != nil {
			t.Fatal(err)
		}
		run()
	}
	press := func(n key.Name, s key.State) { r.router.Queue(key.Event{Name: n, State: s}) }
	check := func(what, want string) {
		t.Helper()
		run()
		js(`document.title = log.splice(0).join()`)
		if got := w.WebPage().Doc.First("title").TextContent(); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	run()

	press("K", key.Press)
	press("K", key.Press)
	press("K", key.Release)
	check("held", "keydown body KeyK,keypress body KeyK,keydown body KeyK again,keypress body KeyK again,keyup body KeyK")

	js(`window.stop = " "`)
	press(key.NameSpace, key.Press)
	press(key.NameSpace, key.Release)
	check("stopped", "keydown body Space,keyup body Space")
	if w.web.scrollY != 0 {
		t.Errorf("a script stopped the space bar and the page went to %v", w.web.scrollY)
	}
	js(`window.stop = ""`)
	press(key.NameDownArrow, key.Press)
	press(key.NameDownArrow, key.Release)
	check("arrow", "keydown body ArrowDown,keyup body ArrowDown")
	if w.web.scrollY == 0 {
		t.Error("the arrow didn't scroll")
	}
	press(key.NameHome, key.Press)
	press(key.NameHome, key.Release)
	check("home", "keydown body Home,keyup body Home")

	js(`document.getElementById("b").focus({ preventScroll: true })`)
	press(key.NameSpace, key.Press)
	check("a button waits for the key", "keydown b Space,keypress b Space")
	press(key.NameSpace, key.Release)
	check("a button", "keyup b Space,click b 0")
	press(key.NameReturn, key.Press)
	press(key.NameReturn, key.Release)
	check("enter", "keydown b Enter,keypress b Enter,click b 0,keyup b Enter")
	press(key.NameEscape, key.Press)
	press(key.NameEscape, key.Release)
	check("escape", "keydown b Escape,keyup b Escape")
	press(key.NameTab, key.Press)
	press(key.NameTab, key.Release)
	check("tab", "keydown b Tab,keyup a Tab")
	press(key.NameReturn, key.Press)
	press(key.NameReturn, key.Release)
	check("a link", "keydown a Enter,click a 0,keyup a Enter")
	if !strings.HasSuffix(w.WebPage().URL, "#there") {
		t.Errorf("the link led to %s", w.WebPage().URL)
	}
	js(`document.getElementById("c").focus({ preventScroll: true })`)
	press(key.NameSpace, key.Press)
	press(key.NameSpace, key.Release)
	run()
	js(`log.push(document.getElementById("c").checked)`)
	check("a checkbox", "keydown c Space,keypress c Space,keyup c Space,click c 0,true")
	js(`document.getElementById("t").focus({ preventScroll: true })`)
	press(key.NameReturn, key.Press)
	press(key.NameReturn, key.Release)
	check("a field sends its form", "keydown t Enter,keypress t Enter,click ok 0,submit ok,keyup t Enter")
}

func TestPageKeysNonTextFocusWithoutViewTagFocus(t *testing.T) {
	waitLikeTheWindow(t)
	w := open(t, writeHTML(t, "nontext.html", `<!doctype html><style>body{margin:0}</style>
		<div id=p tabindex=0 style="height:200px">player</div>
		<div style="height:2000px"></div>
		<script>
		log = [];
		document.addEventListener("keydown", (e) => { log.push(e.target.id + ":" + e.code); });
		document.getElementById("p").focus({preventScroll: true});
		</script>`))
	r := newRig(image.Pt(800, 600))
	run := func() {
		for range 40 {
			time.Sleep(time.Millisecond)
			r.frame(16*time.Millisecond, w.win.Frame)
			w.takeBack(-1)
		}
	}
	run()
	// Clear Gio focus from viewTag while #p remains DOM-focused.
	r.router.Source().Execute(key.FocusCmd{Tag: nil})
	run()
	r.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	r.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Release})
	run()
	if err := w.WebPage().Eval(`document.title = log.join()`, "test"); err != nil {
		t.Fatal(err)
	}
	run()
	if got := w.WebPage().Doc.First("title").TextContent(); got != "p:ArrowDown" {
		t.Errorf("got %q, want %q", got, "p:ArrowDown")
	}
}
