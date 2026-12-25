package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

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
	for end := time.Now().Add(20 * time.Second); tools.at != address; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("the developer tools are at %q, not at %q", tools.at, address)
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
