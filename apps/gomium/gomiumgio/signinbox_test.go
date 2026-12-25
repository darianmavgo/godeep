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

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// A page behind a name and a password: the box comes, a wrong answer brings it
// again, the right one the page, Cancel what the server says, and a second tab has
// its answer from the first.
func TestSignInBox(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if user, pass, _ := r.BasicAuth(); strings.HasPrefix(r.URL.Path, "/in") && (user != "ann" || pass != "right") {
			w.Header().Set("WWW-Authenticate", `Basic realm="The A"`)
			w.WriteHeader(401)
			fmt.Fprint(w, `<!doctype html><title>No</title>no entry`)
			return
		}
		fmt.Fprintf(w, `<!doctype html><title>%s</title>welcome`, r.URL.Path)
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/free")
	win := r.win
	frame := func() { r.frame(16*time.Millisecond, win.Frame) }
	until := func(tab *Tab, want bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); (tab.serverAsk() != nil) != want; time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("the box: %v", !want)
			}
			frame()
		}
		frame()
		r.frame(questionReady, win.Frame)
		frame()
	}
	click := func(name string) {
		t.Helper()
		b := win.tab().servers.at[name]
		p := b.Min.Add(b.Max).Div(2).Add(image.Pt(0, int(stripH)))
		r.click(float32(p.X), float32(p.Y))
		frame()
	}
	body := func() string { return strings.Trim(r.eval(`document.body.textContent.trim()`), `"`) }

	tab := win.tab()
	tab.navigate(srv.URL+"/in/a", true)
	until(tab, true)
	if a := tab.serverAsk(); a.Origin != srv.URL || !a.Page {
		t.Errorf("it asks for %+v", a.SignIn)
	}
	shot(t, win, "signinbox", image.Pt(1264, 892))
	frame()
	a := tab.serverAsk()
	a.name.SetText("ann")
	a.pass.SetText("wrong")
	click("yes")
	until(tab, true)
	if b := tab.serverAsk(); b == a || b.pass.Text() != "" {
		t.Error("a wrong password doesn't bring a new box")
	}
	win.OpenTab(srv.URL+"/in/b", true)
	second := win.tab()
	until(second, true)
	win.selectTab(0)
	frame()
	a = tab.serverAsk()
	a.name.SetText("ann")
	a.pass.SetText("right")
	r.gtx().Execute(key.FocusCmd{Tag: &a.pass})
	frame()
	click("yes")
	until(tab, false)
	r.run()
	if got := body(); got != "welcome" {
		t.Errorf("signed in: %q", got)
	}
	win.selectTab(1)
	r.run()
	if got := body(); got != "welcome" || second.serverAsk() != nil {
		t.Errorf("the second tab: %q", got)
	}

	win.ensureFetcher().ForgetSignIns()
	second.navigate(srv.URL+"/in/c", true)
	until(second, true)
	r.press(key.NameEscape, 0)
	until(second, false)
	r.run()
	if got := body(); got != "no entry" {
		t.Errorf("canceled: %q", got)
	}

	// A question goes with its tab.
	second.navigate(srv.URL+"/in/d", true)
	until(second, true)
	second.navigate(srv.URL+"/free", true)
	r.run()
	if second.serverAsk() != nil || body() != "welcome" {
		t.Error("the box is there after another address")
	}
}

// What was signed in with in incognito windows is gone with the last of them, and
// the normal ones never had it.
func TestSignInIncognito(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if _, _, ok := r.BasicAuth(); !ok && r.URL.Path == "/in" {
			w.Header().Set("WWW-Authenticate", `Basic realm="A"`)
			w.WriteHeader(401)
		}
		fmt.Fprint(w, `<!doctype html>page`)
	}))
	defer srv.Close()
	b := &browserRig{t: t, st: settings.Open(memfs.New("GODEEPDATA"))}
	b.open(srv.URL+"/a", false, nil)
	normal := b.opened[0]
	asks := func(r *settingsRig) *serverAsk {
		t.Helper()
		tab := r.win.tab()
		tab.navigate(srv.URL+"/in", true)
		for end := time.Now().Add(20 * time.Second); tab.loading && tab.serverAsk() == nil; time.Sleep(2 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("still loading")
			}
			r.frame(16*time.Millisecond, r.win.Frame)
		}
		return tab.serverAsk()
	}
	normal.press("N", key.ModShortcut|key.ModShift)
	r := b.last(2)
	a := asks(r)
	if a == nil {
		t.Fatal("it doesn't ask")
	}
	r.win.tab().signsIn(a.SignIn, "ann", "right", true)
	r.run()
	if asks(r) != nil {
		t.Error("it asks again in the same window")
	}
	r.run()
	if a := asks(normal); a == nil {
		t.Error("the normal window has it")
	} else {
		normal.win.tab().signsIn(a.SignIn, "", "", false)
		normal.run()
	}
	r.win.Closed()
	normal.press("N", key.ModShortcut|key.ModShift)
	again := b.last(3)
	if asks(again) == nil {
		t.Error("a later incognito window has it")
	}
	again.win.Closed()
	normal.win.Closed()
}
