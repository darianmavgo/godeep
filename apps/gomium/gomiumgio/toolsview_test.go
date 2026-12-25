package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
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
		time.Sleep(2 * time.Millisecond)
		t := r.win.tab().tools
		if t == nil || t.front == nil || t.tab.WebPage() == nil {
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
		_, _ = w.Write([]byte("<!doctype html><title>Page</title><p>Text<script>fetch('/data.json', {headers: {'X-Asked': 'by the page'}})</script>"))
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
	r.toolsAt(srv.URL + "/one")
	out := newRig(image.Pt(640, 640))
	for range 20 {
		out.frame(16*time.Millisecond, opened[0].Frame)
		r.run()
	}
	if got, want := opened[0].Title(), "DevTools - "+strings.TrimPrefix(srv.URL, "http://")+"/one"; got != want {
		t.Errorf("the title is %q, not %q", got, want)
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
		tab.tools.front.Session.Receive([]byte(fmt.Sprintf(`{"id":%d,"method":"Input.%s","params":%s}`, 90000+id, method, params)))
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
