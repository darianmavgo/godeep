package gomiumgio

import (
	"fmt"
	"image"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/devtools"
)

// toolsText is the text that the developer tools show, that in shadow trees too.
const toolsText = `(() => { const l = []; const walk = (n) => {
  if (n.nodeType === 3) { const t = n.data.trim(); if (t) l.push(t); return; }
  if (n.tagName === "STYLE" || n.tagName === "SCRIPT") return;
  if (n.shadowRoot) for (const c of n.shadowRoot.childNodes) walk(c);
  for (const c of n.childNodes) walk(c);
}; walk(document.body); return l.join("|"); })()`

// toolsSay runs frames until the developer tools show each of words.
func (r *settingsRig) toolsSay(words ...string) string {
	r.t.Helper()
	text := ""
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); {
		r.frame(16*time.Millisecond, r.win.Frame)
		if r.also != nil {
			r.also()
		}
		time.Sleep(2 * time.Millisecond)
		t := r.win.tab().tools
		if t == nil || !t.loaded || t.tab.web.page == nil {
			continue
		}
		got, err := t.tab.web.page.EvalConsole(toolsText)
		if err != nil {
			r.t.Fatal(err)
		}
		text = got
		all := true
		for _, w := range words {
			all = all && strings.Contains(text, w)
		}
		if all {
			return text
		}
	}
	r.t.Fatalf("the developer tools don't show %q but %q", words, text)
	return ""
}

// toolsAt runs frames until the developer tools inspect address.
func (r *settingsRig) toolsAt(address string) {
	r.t.Helper()
	tools := r.win.tab().tools
	for end := time.Now().Add(20 * time.Second); tools.at.Load() != address; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("the developer tools are at %v, not at %q", tools.at.Load(), address)
		}
		r.frame(16*time.Millisecond, r.win.Frame)
		if r.also != nil {
			r.also()
		}
	}
}

// F12 opens Chromium's developer tools beside the page, which keeps the room they
// leave; they follow it to another page and end with a second F12.
func TestToolsDocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Page " + r.URL.Path + "</title><h1 id=first>Heading " + r.URL.Path + "</h1><p>Text"))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	whole := r.win.tab().viewSize
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Console", "Sources", "Network", "Styles")
	r.toolsAt(srv.URL + "/one")
	tools := r.win.tab().tools
	if b := tools.bounds; b.Width <= 0 || b.Height <= 0 {
		t.Errorf("the page has no room: %+v", b)
	}
	if now := r.win.tab().viewSize; now == whole || now.X*now.Y == 0 {
		t.Errorf("the page has %v of %v", now, whole)
	}
	shot(t, r.win, "tools", image.Pt(1264, 892))
	r.win.tab().navigate(srv.URL+"/two", true)
	r.toolsAt(srv.URL + "/two")
	r.press(key.NameF12, 0)
	r.run()
	if r.win.tab().tools != nil {
		t.Error("F12 doesn't close them")
	}
	if now := r.win.tab().viewSize; now != whole {
		t.Errorf("the page has %v of %v after", now, whole)
	}
	for range 5 {
		r.run()
	}
	if n := len(r.win.tab().parting); n != 0 {
		t.Errorf("%d are parting", n)
	}
}

// The Network panel has the requests of the tab with what was sent and answered,
// and not those of the tools themselves.
func TestToolsNetwork(t *testing.T) {
	sent := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/data.json" {
			select {
			case sent <- r.Header.Get("User-Agent"):
			default:
			}
			w.Header().Set("X-Answered", "by the test")
			_, _ = w.Write([]byte("{}"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Page</title><p>Text<script>function lead() { location = '/three' }; fetch('/data.json', {headers: {'X-Asked': 'by the page'}})</script>"))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	r.win.tab().openTools("network", nil)
	r.toolsSay("Currently recording network activity")
	r.toolsAt(srv.URL + "/one")
	r.win.tab().navigate(srv.URL+"/two", true)
	if text := r.toolsSay("two", "data.json", "favicon.ico", "Load: "); strings.Contains(text, "devtools_app") {
		t.Errorf("the tools show themselves: %s", text)
	}
	r.eval("lead()")
	r.toolsSay("three", "three:1", "Script") // the line that asked for its data; that of the page before is gone
	for range 60 { // it makes the list anew when it hears that the page is another
		r.frame(16*time.Millisecond, r.win.Frame)
		time.Sleep(5 * time.Millisecond)
	}
	at, err := r.win.tab().tools.tab.web.page.EvalConsole(`(() => { const find = (n) => { for (const c of n.querySelectorAll("*")) {
		if (c.tagName === "TD" && c.classList.contains("name-column") && c.textContent.includes("data.json")) return c;
		const d = c.shadowRoot && find(c.shadowRoot); if (d) return d; } };
		const r = find(document).getBoundingClientRect(); return ` + "`${r.x + 40} ${r.y + r.height / 2}`" + `; })()`)
	if err != nil {
		t.Fatal(err)
	}
	var x, y float32
	if _, err := fmt.Sscanf(strings.Trim(at, `"`), "%g %g", &x, &y); err != nil {
		t.Fatal(at, err)
	}
	y += float32(r.size.Y - r.win.tab().tools.tab.viewSize.Y) // the tools are at the bottom of the window
	r.mouse(x, y, pointer.ButtonPrimary)
	r.toolsSay("Request headers", "Response headers", "x-asked", "by the page", "x-answered", "by the test", <-sent)
	for range 20 {
		r.run()
	}
	shot(t, r.win, "tools-network", image.Pt(1264, 892))
}

// Undocked, the tools have a window of their own and the page has all of the tab;
// closing that window closes them, and docking them closes it.
func TestToolsWindow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>One</title><h1>One</h1>"))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	var opened []*ToolsWindow
	tab := r.win.tab()
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	whole := tab.viewSize
	r.press(key.NameF12, 0)
	r.toolsSay("Elements")
	tools := tab.tools
	tools.tell(func(layout.Context) { tools.dock(false) })
	r.run()
	if len(opened) != 1 || opened[0].Gone() {
		t.Fatalf("%d windows", len(opened))
	}
	out := newRig(image.Pt(640, 640))
	r.also = func() { out.frame(16*time.Millisecond, opened[0].Frame) }
	r.toolsAt(srv.URL + "/one")
	r.also = nil
	for range 20 {
		out.frame(16*time.Millisecond, opened[0].Frame)
		r.run()
	}
	if got, want := opened[0].Title(), "DevTools - "+strings.TrimPrefix(srv.URL, "http://")+"/one"; got != want {
		t.Errorf("the title is %q, not %q", got, want)
	}
	raised := 0
	r.win.opt.Raise = func() { raised++ }
	r.win.openTab(srv.URL+"/two", true)
	r.run()
	tools.front.Session.Receive([]byte(`{"id":900001,"method":"Target.activateTarget","params":{"targetId":"` + tools.front.Session.FrameID() + `"}}`))
	for range 20 {
		r.run()
	}
	if r.win.tab() != tab || raised != 1 {
		t.Errorf("the tab isn't brought to the front: raised %d times", raised)
	}
	if tools.tab.viewSize != image.Pt(640, 640) || tab.viewSize != whole {
		t.Errorf("the tools have %v, and the page %v of %v", tools.tab.viewSize, tab.viewSize, whole)
	}
	tools.tell(func(layout.Context) { tools.dock(true) })
	r.run()
	if !opened[0].Gone() || tab.tools != tools {
		t.Error("docking doesn't close the window, or closes the tools")
	}
	opened[0].Closed()
	r.run()
	if tab.tools != tools || tab.viewSize == whole {
		t.Errorf("not docked again: the page has %v", tab.viewSize)
	}
	tools.tell(func(layout.Context) { tools.dock(false) })
	r.run()
	opened[1].Closed()
	r.run()
	if tab.tools != nil {
		t.Error("closing the window leaves the tools open")
	}
}

// What a client of the tools does with the mouse is as if the person had done it,
// and the person is not heard while the client says so.
func TestToolsHands(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>" + r.URL.Path + `</title><body style="margin:0"><a href="/two" style="display:block;width:200px;height:50px">Two</a><input id=f style="display:block;margin:0;height:40px;width:200px">`))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	tab := r.win.tab()
	r.press(key.NameF12, 0)
	r.toolsSay("Elements")
	send := func(id int, method, params string) {
		s := tab.tools.front.Session
		s.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":"Input.%s","params":%s,"sessionId":%q}`, 90000+id, method, params, s.Shown().ID())))
		for range 10 {
			r.run()
		}
	}
	mouse := func(id int, y string) {
		send(id, "dispatchMouseEvent", `{"type":"mousePressed","button":"left","clickCount":1,"x":20,"y":`+y+`}`)
		send(id+1, "dispatchMouseEvent", `{"type":"mouseReleased","button":"left","clickCount":1,"x":20,"y":`+y+`}`)
	}
	mouse(1, "70")
	if !tab.web.typing() {
		t.Error("the field has no focus")
	}
	send(3, "insertText", `{"text":"abc"}`)
	if got := r.eval(`document.getElementById("f").value`); got != "abc" {
		t.Errorf("the field has %q", got)
	}
	send(4, "setIgnoreInputEvents", `{"ignore":true}`)
	r.click(20, float32(tab.viewY+20))
	r.run()
	if got := tab.currentURL(); got != srv.URL+"/one" {
		t.Errorf("a click got through, to %s", got)
	}
	send(5, "setIgnoreInputEvents", `{"ignore":false}`)
	mouse(6, "20")
	if got := tab.currentURL(); got != srv.URL+"/two" {
		t.Errorf("the link doesn't lead on: at %s", got)
	}
}

// The tools' own menu docks them at each side, and undocks them.
func TestToolsDockSides(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>x</title><h1>x")
	tab := r.win.tab()
	var opened []*ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	whole := tab.viewSize
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	settled := func() {
		for range 60 {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(5 * time.Millisecond)
		}
	}
	at := r.toolsButton
	click := func(name string) {
		t.Helper()
		x, y := at(name)
		r.click(x, y+float32(tab.tools.tab.viewY))
		settled()
	}
	dock := func(side string) image.Rectangle {
		t.Helper()
		click("Customize and control DevTools")
		shot(t, r.win, "tools-menu", image.Pt(1264, 892))
		click(side)
		shot(t, r.win, "tools-"+strings.ReplaceAll(strings.ToLower(side), " ", "-"), image.Pt(1264, 892))
		return image.Rectangle{Min: image.Pt(tab.viewX, tab.viewY), Max: image.Pt(tab.viewX, tab.viewY).Add(tab.viewSize)}
	}
	right := tab.viewSize
	if got := dock("Dock to left"); got.Min.X == 0 || got.Max.X != whole.X || got.Dy() != whole.Y {
		t.Errorf("at the left, the page is at %v of %v", got, whole)
	}
	if got := dock("Dock to bottom"); got.Min.X != 0 || got.Dx() != whole.X || got.Dy() >= whole.Y {
		t.Errorf("at the bottom, the page is at %v of %v", got, whole)
	}
	if got := dock("Dock to right"); got.Min.X != 0 || got.Size() != right {
		t.Errorf("at the right again, the page is at %v, not of %v", got, right)
	}
	if got := dock("Undock into separate window"); got.Size() != whole || len(opened) != 1 {
		t.Errorf("undocked, the page has %v of %v, with %d windows", got, whole, len(opened))
	}
	if n := r.win.Tabs(); n != 1 {
		t.Errorf("%d tabs", n)
	}
}

// "Inspect" in the page's menu goes to the element that was clicked, with the tools
// closed or open.
func TestInspect(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), `data:text/html,<body style=margin:0><div><section><p id=one style=margin:0;height:50px>first</p></section></div><p id=two style=margin:0;height:50px>second</p>`)
	tab := r.win.tab()
	inspect := func(y float32, id string) {
		t.Helper()
		r.mouse(20, float32(tab.viewY)+y, pointer.ButtonSecondary)
		it := slices.IndexFunc(r.win.menu.items, func(it menuItem) bool { return it.label == "I&nspect" })
		if it < 0 {
			t.Fatalf("no Inspect in %v", r.win.menu.items)
		}
		row := r.win.menu.rows[it]
		r.click(float32(row.Min.X+20), float32(row.Min.Y+row.Dy()/2))
		r.run()
		r.toolsSay("Styles", "element.style")
		// The line that is chosen, in the tree.
		const chosen = `(() => { const find = (n) => { if (n.nodeType === 1 && n.matches("li.selected")) return n;
			for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } };
			return (find(document.body)?.textContent || "").replaceAll("\u200b", ""); })()`
		var got string
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !strings.Contains(got, `id="`+id+`"`); r.frame(16*time.Millisecond, r.win.Frame) {
			got, _, _ = tab.tools.tab.WebPage().Runtime.EvalText(chosen, "test")
			time.Sleep(5 * time.Millisecond)
		}
		if !strings.Contains(got, `id="`+id+`"`) {
			t.Errorf("chosen is %q, not #%s", got, id)
		}
		shot(t, r.win, "inspect-"+id, image.Pt(1264, 892))
	}
	inspect(20, "one")
	inspect(70, "two")
}

// A right click in the tools opens the menu they ask for, in the browser's look, and
// they hear what was chosen.
func TestToolsMenu(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>x</title><h1>x")
	tab := r.win.tab()
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	settled := func() {
		for range 40 {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(5 * time.Millisecond)
		}
	}
	tools := func(js string) string {
		t.Helper()
		got, _, err := tab.tools.tab.WebPage().Runtime.EvalText(js, "test")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := tools(`document.documentElement.className`); !strings.Contains(got, "baseline-default") {
		t.Errorf("the tools don't have the colors of Chromium's default theme: %q", got)
	}
	// Their own zoom is another than the page's, and leaves the page its room. The keys are
	// for whoever has the keyboard.
	room := tab.viewSize
	if r.press("+", key.ModCtrl); tab.tools.tab.ZoomPercent() != 110 || tab.ZoomPercent() != 100 {
		t.Errorf("with the keyboard in the tools the page's zoom: %d%%, theirs: %d%%", tab.ZoomPercent(), tab.tools.tab.ZoomPercent())
	}
	r.press("0", key.ModCtrl)
	r.click(float32(tab.viewX+100), float32(tab.viewY+200))
	r.run()
	if r.press("+", key.ModCtrl); tab.tools.tab.ZoomPercent() != 100 || tab.ZoomPercent() != 110 {
		t.Errorf("the page's zoom: %d%%, the tools': %d%%", tab.ZoomPercent(), tab.tools.tab.ZoomPercent())
	}
	tab.ResetZoom()
	tools(`InspectorFrontendHost.zoomIn(); ""`)
	settled()
	if tab.tools.tab.ZoomPercent() != 110 || tab.ZoomPercent() != 100 || tools(`String(InspectorFrontendHost.zoomFactor().toFixed(2))`) != "1.10" {
		t.Errorf("the page's zoom: %d%%, the tools': %d%%, they say %s", tab.ZoomPercent(), tab.tools.tab.ZoomPercent(), tools(`String(InspectorFrontendHost.zoomFactor())`))
	}
	shot(t, r.win, "tools-zoomed", image.Pt(1264, 892))
	if d := tab.viewSize.Sub(room); d.X < -2 || d.X > 2 || d.Y != 0 {
		t.Errorf("with larger tools the page has %v, before it was %v", tab.viewSize, room)
	}
	tools(`InspectorFrontendHost.resetZoom(); ""`)
	settled()
	// It notes what the frontend is told, before the frontend itself hears it.
	tools(`globalThis.told = []; for (const n of ["contextMenuItemSelected", "contextMenuCleared"]) {
		const was = DevToolsAPI[n]; DevToolsAPI[n] = function(...a) { told.push(n + a.join()); return was.apply(this, a); }; } ""`)
	var x, y float32
	at := tools(`(() => { const find = (n) => { if (n.nodeType === 1 && n.id === "tab-console") return n.getBoundingClientRect();
		for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } };
		const b = find(document.documentElement); return b ? (b.x + b.width/2) + " " + (b.y + b.height/2) : ""; })()`)
	if n, _ := fmt.Sscan(at, &x, &y); n != 2 {
		t.Fatal("the tools have no tab for the console")
	}
	x, y = x+float32(tab.tools.tab.viewX), y+float32(tab.tools.tab.viewY)
	open := func() {
		t.Helper()
		r.pointer(pointer.Move, x, y, 0)
		r.pointer(pointer.Press, x, y, pointer.ButtonSecondary)
		r.pointer(pointer.Release, x, y, 0)
		settled()
		if len(r.win.menu.items) == 0 {
			t.Fatal("no menu")
		}
	}
	open()
	shot(t, r.win, "tools-rightclick", image.Pt(1264, 892))
	var labels []string
	pick := -1
	for i, it := range r.win.menu.items {
		labels = append(labels, it.label)
		if pick < 0 && !it.dead() && it.sub == nil {
			pick = i
		}
	}
	t.Log(labels)
	if pick < 0 {
		t.Fatalf("nothing to choose in %q", labels)
	}
	r.press(key.NameEscape, 0)
	settled()
	if got := tools(`told.join(" ")`); got != "contextMenuCleared" {
		t.Errorf("after Escape the tools heard %q", got)
	}
	tools(`told.length = 0; ""`)
	open()
	row := r.win.menu.rows[pick]
	r.click(float32(row.Min.X+20), float32(row.Min.Y+row.Dy()/2))
	settled()
	if got := tools(`told.join(" ")`); !strings.HasPrefix(got, "contextMenuItemSelected") || !strings.HasSuffix(got, " contextMenuCleared") {
		t.Errorf("after the choice the tools heard %q", got)
	}
	if len(r.win.menu.items) != 0 {
		t.Error("the menu is still open")
	}
}

// The tools come back as they were left: the panel, the side, and the place and size of
// a window of their own.
func TestToolsKept(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	start := func() (r *settingsRig, opened chan *ToolsWindow) {
		r = openWith(t, st, "data:text/html,<title>x</title><h1>x")
		opened = make(chan *ToolsWindow, 1)
		r.win.opt.OpenTools = func(w *ToolsWindow) { opened <- w }
		r.press(key.NameF12, 0)
		r.toolsSay("Elements")
		return r, opened
	}
	window := func(r *settingsRig, opened chan *ToolsWindow) *ToolsWindow {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
			select {
			case w := <-opened:
				return w
			default:
				r.frame(16*time.Millisecond, r.win.Frame)
				time.Sleep(2 * time.Millisecond)
			}
		}
		t.Fatal("the tools have no window")
		return nil
	}
	r, opened := start()
	if _, _, err := r.win.tab().tools.tab.WebPage().Runtime.EvalText(`InspectorFrontendHost.setPreference("currentDockState", '"undocked"'); InspectorFrontendHost.setPreference("panel-selected-tab", '"network"'); ""`, "test"); err != nil {
		t.Fatal(err)
	}
	r.run()
	r.win.Closed()

	r, opened = start()
	w := window(r, opened)
	if at := w.Place(); at.Width != 640 || at.Height != 640 || at.At != nil || at.Maximized {
		t.Errorf("at first the window opens as %+v", at)
	}
	own := newRig(image.Pt(800, 500))
	r.also = func() { own.frame(16*time.Millisecond, w.Frame) }
	r.toolsSay("Keep log")
	r.also = nil
	own.frame(16*time.Millisecond, w.Frame)
	w.Moved(image.Pt(30, 40), false)
	w.Moved(image.Pt(-8, -8), true)
	big := newRig(image.Pt(1900, 1000))
	big.frame(16*time.Millisecond, w.Frame)
	w.Closed()
	r.run()
	r.win.Closed()

	r, opened = start()
	w = window(r, opened)
	if at := w.Place(); at.Width != 800 || at.Height != 500 || at.At == nil || *at.At != image.Pt(30, 40) || !at.Maximized {
		t.Errorf("the window opens as %+v, not as it was left", at)
	}
	w.Moved(image.Pt(30, 40), false)
	small := newRig(image.Pt(300, 500))
	small.frame(16*time.Millisecond, w.Frame)
	w.Closed()
	r.run()
	r.win.Closed()

	r, opened = start()
	if at := window(r, opened).Place(); at.Width != 640 || at.Height != 640 {
		t.Errorf("after one that is too small the window opens as %+v", at)
	}
}

// The line between the page and the tools moves with the mouse, over the page too, and
// is where it was left when they open again.
func TestToolsDivider(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>x</title><h1>x")
	tab := r.win.tab()
	settled := func() {
		for range 60 {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(5 * time.Millisecond)
		}
	}
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	settled()
	drag := func(by float32) (before, after int) {
		t.Helper()
		before = tab.viewSize.X
		x, y := float32(tab.viewX+before)+1, float32(tab.viewY+400)
		r.pointer(pointer.Move, x, y, 0)
		r.run()
		r.pointer(pointer.Press, x, y, pointer.ButtonPrimary)
		r.run()
		for i := range 10 {
			r.pointer(pointer.Move, x+by*float32(i+1)/10, y, pointer.ButtonPrimary)
			r.run()
		}
		r.pointer(pointer.Release, x+by, y, 0)
		settled()
		return before, tab.viewSize.X
	}
	for _, by := range []int{-150, 100} {
		if before, after := drag(float32(by)); after < before+by-3 || after > before+by+3 {
			t.Errorf("dragged by %d the page goes from %d to %d", by, before, after)
		}
		r.toolsSay(strconv.Itoa(tab.viewSize.X-16), "×") // the size of the body that the Styles pane shows
	}
	if got := r.eval("String(innerWidth)"); got != strconv.Itoa(tab.viewSize.X) {
		t.Errorf("the page has %s px, not %d", got, tab.viewSize.X)
	}
	if got := r.eval("String(getSelection())"); got != "" {
		t.Errorf("the page has %q selected", got)
	}
	left := tab.viewSize.X
	r.press(key.NameF12, 0)
	settled()
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	settled()
	if tab.viewSize.X != left {
		t.Errorf("opened again the tools leave the page %d px, not %d", tab.viewSize.X, left)
	}
}

// Its key opens the console of the tools, with what the page has said before, and what
// is typed there is worked out in the page.
func TestToolsConsole(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), `data:text/html,<title>x</title><h1 id=a>first</h1><script>console.log("said early"); console.error("went wrong")</script>`)
	k := chordOf(cmdConsole)
	r.press(k.name, k.mods)
	r.toolsSay("said early", "went wrong")
	r.run()
	r.router.Queue(key.EditEvent{Text: `document.getElementById("a").textContent = "by " + 6 * 7`})
	r.run()
	r.press(key.NameReturn, 0)
	r.toolsSay("by 42")
	if got := r.eval(`document.getElementById("a").textContent`); got != "by 42" {
		t.Errorf("the page has %q", got)
	}
	r.press(k.name, k.mods)
	r.run()
	if r.win.tab().tools == nil {
		t.Error("the key for the console closes the tools")
	}
}

// The tools go on with the next page after one that crashed. Chromium's frontend shows
// nothing of the crash itself where the page's target is within that of a tab
// (TargetDetachedDialog.targetCrashed).
func TestToolsCrash(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>x</title><h1>Page " + r.URL.Path))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	r.toolsSay("Page /one")
	r.win.tab().navigate("chrome://crash", true)
	for end := time.Now().Add(20 * time.Second); r.win.tab().err == nil; r.run() {
		if time.Now().After(end) {
			t.Fatal("the page hasn't crashed")
		}
	}
	if r.win.tab().tools == nil {
		t.Fatal("the tools have closed with the page")
	}
	r.win.tab().navigate(srv.URL+"/two", true)
	r.toolsAt(srv.URL + "/two")
	r.toolsSay("Page /two")
}

// A debugger statement stops the page while the tools are open. Resuming, closing the
// tools, loading the page again and closing the tab each end that.
func TestToolsPause(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Early</title><h1>One</h1><script>function stops() { const here = 'a local'; debugger; document.title = 'Went on ' + here }</script>"))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	stop := func() {
		t.Helper()
		r.toolsAt(srv.URL + "/one")
		r.toolsSay("Sources")
		x, y := r.toolsButton("Sources")
		y += float32(r.size.Y - r.win.tab().tools.tab.viewSize.Y) // the tools are at the bottom of the window
		r.mouse(x, y, pointer.ButtonPrimary)
		r.toolsSay("Breakpoints", "Call Stack")
		for r.win.tab().web.page == nil {
			r.frame(16*time.Millisecond, r.win.Frame)
		}
		if _, err := r.win.tab().web.page.EvalConsole("const again = setInterval(() => { clearInterval(again); stops() }, 1000); document.title = 'Early'"); err != nil {
			t.Fatal(err)
		}
		defer func() { t.Logf("then the title is %q", r.win.tab().title()) }()
		r.toolsSay("Debugger paused", "stops", "a local")
	}
	title := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); r.win.tab().title() != want; time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("the title is %q, not %q", r.win.tab().title(), want)
			}
			r.frame(16*time.Millisecond, r.win.Frame)
		}
	}
	r.win.tab().openTools("", nil)
	stop()
	shot(t, r.win, "tools-paused", image.Pt(1264, 892))
	r.press(key.NameF12, 0)
	title("Went on a local")

	r.win.tab().openTools("", nil)
	stop()
	r.win.tab().reload()
	title("Early")
	stop()
	r.win.tab().close()
	for range 5 {
		r.run()
	}
}

// The scripts of a page stop while it loads, from the first one on, also before the window
// shows it. A load that is given up while one has stopped leaves the tools with the page
// that is there.
func TestToolsPauseLoading(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		script := ""
		if r.URL.Path != "/one" {
			script = "<script>var early = 'an early one'; function first() { debugger; document.title = 'After ' + early } first()</script>"
		}
		_, _ = w.Write([]byte("<!doctype html><title>" + r.URL.Path + "</title>" + script + "<h1>Page</h1><script>console.log('said at ' + document.title)</script>"))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	title := func(want string) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); r.win.tab().title() != want; time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("the title is %q, not %q", r.win.tab().title(), want)
			}
			r.frame(16*time.Millisecond, r.win.Frame)
		}
	}
	r.win.tab().openTools("", nil)
	r.toolsSay("Elements")
	r.toolsAt(srv.URL + "/one")
	r.win.tab().navigate(srv.URL+"/two", true)
	r.toolsSay("Debugger paused", "first", "Call Stack")
	shot(t, r.win, "tools-paused-loading", image.Pt(1264, 892))
	r.win.tab().navigate(srv.URL+"/one", true)
	r.toolsAt(srv.URL + "/one")
	title("/one")
	r.win.tab().navigate(srv.URL+"/three", true)
	r.toolsSay("Debugger paused", "first", "Call Stack")
	r.press(key.NameF12, 0)
	title("After an early one")
	if got := r.eval("early"); got != "an early one" {
		t.Errorf("early is %q", got)
	}
}

// toolsButton is the middle of the button of the tools with this name.
func (r *settingsRig) toolsButton(name string) (x, y float32) {
	r.t.Helper()
	got, _, err := r.win.tab().tools.tab.WebPage().Runtime.EvalText(`(() => { const find = (n) => {
		if (n.nodeType === 1 && (n.getAttribute("aria-label") === `+strconv.Quote(name)+` || n.title === `+strconv.Quote(name)+`)) { const b = n.getBoundingClientRect(); if (b.width) return b; }
		for (const c of [...(n.shadowRoot ? n.shadowRoot.childNodes : []), ...n.childNodes]) { const f = find(c); if (f) return f; } };
		const b = find(document.documentElement); return b ? (b.x + b.width/2) + " " + (b.y + b.height/2) : ""; })()`, "test")
	if err != nil {
		r.t.Fatal(err)
	}
	if n, _ := fmt.Sscan(got, &x, &y); n != 2 {
		r.t.Fatalf("the tools have no %q: %s", name, r.win.tab().tools.tab.title())
	}
	return x, y
}

// The device toolbar has the page be on a telephone: its view, its scale, a finger for
// the mouse, for the next page too, and everything as before without it.
func TestToolsDevice(t *testing.T) {
	const doc = `data:text/html,<title>x</title><meta name=viewport content="width=device-width"><body style="margin:0"><div id=a style="height:3000px;background:linear-gradient(red,blue)">x</div>` +
		`<script>var got=[];for (const k of ["touchstart","touchend","click"]) addEventListener(k, e => got.push(k + (e.touches && e.touches[0] ? " " + Math.round(e.touches[0].clientX) + "," + Math.round(e.touches[0].clientY) : "")))</script>`
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), doc)
	tab := r.win.tab()
	settled := func() {
		for range 80 {
			r.frame(16*time.Millisecond, r.win.Frame)
			time.Sleep(5 * time.Millisecond)
		}
	}
	const view = `[innerWidth, innerHeight, devicePixelRatio, navigator.maxTouchPoints, matchMedia("(pointer:coarse)").matches].join()`
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	settled()
	before := r.eval(view)
	x, y := r.toolsButton("Toggle device toolbar")
	r.click(x, y+float32(tab.tools.tab.viewY))
	r.toolsSay("Dimensions")
	settled()
	shot(t, r.win, "tools-device", image.Pt(1264, 892))
	on := r.eval(view)
	t.Logf("before %s, on the device %s, shown %v at %d,%d, scale %v", before, on, tab.viewSize, tab.viewX, tab.viewY, tab.web.cacheScale)
	if on == before {
		t.Fatalf("the page is as before: %s", on)
	}
	if !strings.HasSuffix(on, "true") {
		t.Errorf("the page has no touch screen: %s", on)
	}
	cx, cy := float32(tab.viewX+tab.viewSize.X/2), float32(tab.viewY+tab.viewSize.Y/2)
	r.pointer(pointer.Move, cx, cy, 0)
	settled()
	shot(t, r.win, "tools-finger", image.Pt(1264, 892))
	if c := r.router.Cursor(); c != pointer.CursorNone {
		t.Errorf("on the device the system's cursor is %v beside the round one", c)
	}
	r.pointer(pointer.Move, 5, cy, 0)
	settled()
	if c := r.router.Cursor(); c == pointer.CursorNone {
		t.Error("beside the device there is no cursor")
	}
	r.click(cx, cy)
	settled()
	k := tab.web.cacheScale
	want := fmt.Sprintf("touchstart %.0f,%.0f|touchend|click", math.Round(float64(tab.viewSize.X/2)/k), math.Round(float64(tab.viewSize.Y/2)/k))
	if got := r.eval(`got.join("|")`); got != want {
		t.Errorf("a tap: %s, want %s", got, want)
	}
	r.pointer(pointer.Press, cx, cy, pointer.ButtonPrimary)
	for i := range 6 {
		r.pointer(pointer.Move, cx, cy-float32(10*(i+1)), pointer.ButtonPrimary)
		r.frame(16*time.Millisecond, r.win.Frame)
		time.Sleep(16 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond) // it rests, and flings nothing
	r.pointer(pointer.Release, cx, cy-60, 0)
	settled()
	if got, _ := strconv.ParseFloat(r.eval(`String(scrollY)`), 64); math.Abs(got-(60/k-8)) > 1 { // less what a finger may move and still tap
		t.Errorf("a finger that goes 60 pixels up scrolls the page by %v", got)
	}
	r.press("R", key.ModCtrl)
	settled()
	if got := r.eval(view); got != on {
		t.Errorf("the page loaded again has %s, not %s", got, on)
	}
	x, y = r.toolsButton("Toggle device toolbar")
	r.click(x, y+float32(tab.tools.tab.viewY))
	settled()
	if got := r.eval(view); got != before {
		t.Errorf("without the device the page has %s, not %s", got, before)
	}
}

// While the tools have a window of their own, the device toolbar is around the page in
// the tab's window, with its menus, its lists and its fields.
func TestToolsRoom(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), `data:text/html,<title>x</title><meta name=viewport content="width=device-width"><body style="margin:0;background:gold">page`)
	tab := r.win.tab()
	var opened []*ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	whole := tab.viewSize
	r.press(key.NameF12, 0)
	r.toolsSay("Elements", "Styles")
	x, y := r.toolsButton("Customize and control DevTools")
	r.click(x, y+float32(tab.tools.tab.viewY))
	for range 60 {
		r.frame(16*time.Millisecond, r.win.Frame)
		time.Sleep(5 * time.Millisecond)
	}
	x, y = r.toolsButton("Undock into separate window")
	r.click(x, y+float32(tab.tools.tab.viewY))
	for end := time.Now().Add(20 * time.Second); len(opened) == 0; {
		if r.frame(16*time.Millisecond, r.win.Frame); time.Now().After(end) {
			t.Fatal("the tools have no window")
		}
	}
	out := newRig(image.Pt(640, 500))
	settled := func() {
		for range 80 {
			r.frame(16*time.Millisecond, r.win.Frame)
			out.frame(16*time.Millisecond, opened[0].Frame)
			time.Sleep(5 * time.Millisecond)
		}
	}
	settled()
	if tab.viewSize != whole {
		t.Errorf("without a device the page has %v of %v", tab.viewSize, whole)
	}
	const view = `[innerWidth, innerHeight, navigator.maxTouchPoints].join()`
	before := r.eval(view)
	x, y = r.toolsButton("Toggle device toolbar")
	out.click(x, y)
	settled()
	settled()
	shot(t, r.win, "tools-room", image.Pt(1264, 892))
	t.Logf("before %s, on the device %s, shown %v at %d,%d", before, r.eval(view), tab.viewSize, tab.viewX, tab.viewY)
	if tab.viewSize == whole || tab.viewSize.X < 100 || tab.viewSize.Y < 100 {
		t.Fatalf("the page has %v of %v", tab.viewSize, whole)
	}
	at := func(name string) (float32, float32) {
		t.Helper()
		x, y := r.toolsButton(name)
		if y >= 0 {
			t.Fatalf("%q is at %v,%v, in the tools' window", name, x, y)
		}
		return x + float32(tab.tools.beside.at.X), y - devtools.RoomTop + float32(tab.tools.beside.at.Y)
	}
	r.click(at("More options"))
	settled()
	shot(t, r.win, "tools-room-menu", image.Pt(1264, 892))
	item := func(label string) int {
		return slices.IndexFunc(r.win.menu.items, func(it menuItem) bool { return it.label == label })
	}
	it := item("Show rulers")
	if it < 0 {
		t.Fatalf("no rulers in %v", r.win.menu.items)
	}
	row := r.win.menu.rows[it]
	r.click(float32(row.Min.X+20), float32(row.Min.Y+row.Dy()/2))
	settled()
	r.click(at("More options"))
	settled()
	if item("Hide rulers") < 0 {
		t.Errorf("no rulers to hide in %v", r.win.menu.items)
	}
	r.press(key.NameEscape, 0)
	settled()

	r.click(at("Width"))
	settled()
	r.press("A", key.ModCtrl)
	r.router.Queue(key.EditEvent{Text: "333"})
	settled()
	shot(t, r.win, "tools-room-field", image.Pt(1264, 892))
	r.press(key.NameReturn, 0)
	settled()
	if got := r.eval("String(innerWidth)"); got != "333" {
		t.Errorf("333 typed as the width, and the page has %s", got)
	}

	x, y = float32(tab.viewX+tab.viewSize.X+10), float32(tab.viewY+tab.viewSize.Y/2)
	r.pointer(pointer.Move, x, y, 0)
	settled()
	r.pointer(pointer.Press, x, y, pointer.ButtonPrimary)
	settled()
	r.pointer(pointer.Move, x+30, y, pointer.ButtonPrimary)
	settled()
	r.pointer(pointer.Release, x+30, y, 0)
	settled()
	if got := r.eval("String(innerWidth)"); got != "393" { // both edges move, and the scale is 1
		t.Errorf("the edge dragged by 30, and the page has %s", got)
	}

	r.click(at("Device type"))
	settled()
	shot(t, r.win, "tools-room-list", image.Pt(1264, 892))
	r.click(float32(tab.viewX+tab.viewSize.X/2), float32(tab.viewY+tab.viewSize.Y/2))
	settled()
	if tab.tools.list != [4]float64{} {
		t.Error("a click in the page leaves the list of devices open")
	}
	x, y = at("Device type")
	r.click(x, y)
	settled()
	if tab.tools.list == [4]float64{} {
		t.Error("the list of devices doesn't open again")
	}
	r.click(x+70, y+74) // over the page
	settled()
	shot(t, r.win, "tools-room-chosen", image.Pt(1264, 892))
	if got := r.eval("innerWidth + ',' + innerHeight"); got != "393,852" {
		t.Errorf("iPhone 16 chosen, and the page has %s", got)
	}
	tools := tab.tools
	x, y = r.toolsButton("Customize and control DevTools")
	out.click(x, y)
	settled()
	x, y = r.toolsButton("Dock to bottom")
	out.click(x, y)
	settled()
	shot(t, r.win, "tools-room-docked", image.Pt(1264, 892))
	if !opened[0].Gone() || tab.tools != tools || tab.viewSize.Y > whole.Y*2/3 {
		t.Errorf("docked, the page has %v of %v", tab.viewSize, whole)
	}
	if _, y := r.toolsButton("More options"); y < 0 {
		t.Error("docked, the device toolbar is still where the window showed it")
	}
	tab.closeTools(true)
	settled()
	if tab.viewSize != whole || r.eval(view) != before {
		t.Errorf("after the tools the page has %v of %v, and %s", tab.viewSize, whole, r.eval(view))
	}
}

// The developer tools show while they still load, once they know where they are docked,
// as in Chromium; before that the page keeps all of its room. They can be closed at any time.
func TestToolsShowWhileLoading(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><title>Page</title><p>Here`))
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/")
	tab := r.win.tab()
	until := func(what string, ok func(*toolsView) bool) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); !ok(tab.tools); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("too long: ", what)
			}
			if tl := tab.tools; tl != nil && !tl.shows && tl.bounds != (devtools.Bounds{}) {
				t.Fatal("the page has made room for tools that don't show")
			}
			r.frame(16*time.Millisecond, r.win.Frame)
		}
	}
	for _, at := range []struct {
		what string
		ok   func(*toolsView) bool
	}{
		{"at once", func(tl *toolsView) bool { return true }},
		{"with a page", func(tl *toolsView) bool { return tl.front != nil }},
		{"showing", func(tl *toolsView) bool { return tl.shows }},
	} {
		tab.toggleTools()
		until(at.what, at.ok)
		old := tab.tools
		tab.toggleTools()
		until(at.what+", closed", func(tl *toolsView) bool { return tl == nil && old.quiet.Load() && len(tab.parting) == 0 })
	}
	for left := 5; ; left-- { // on a busy computer a frame can take so long that they load within the one they show in
		tab.toggleTools()
		until("showing", func(tl *toolsView) bool { return tl.shows })
		if !tab.tools.loaded {
			break
		} else if left == 1 {
			t.Error("they had loaded before they showed, five times")
			break
		}
		old := tab.tools
		tab.toggleTools()
		until("closed", func(tl *toolsView) bool { return tl == nil && old.quiet.Load() && len(tab.parting) == 0 })
	}
	r.toolsSay("Elements", "Console", "Here")
}
