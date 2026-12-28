package gomiumgio

import (
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/darianmavgo/gomium/web/dom"
)

// However a page is opened, its address is at rest once it is there: without
// https://, the site apart from the rest, and not taken for something typed.
func TestAddressRests(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", wide+`<title>App</title><a id=here href="/here?a=1">here</a><a id=tab href="/tab" target=_blank>tab</a>`)
	s.page("app.test/here", `<!doctype html><title>Here</title>`)
	s.page("app.test/tab", `<!doctype html><title>Tab</title>`)
	const home = "https://app.test/"

	rests := func(b *browser, how, rest string) {
		t.Helper()
		var host, after string
		w := b.win.tab()
		if !b.wait(3*time.Second, func() bool {
			host, after = w.shownAddress(w.omni.focused)
			return host == "app.test" && after == rest
		}) {
			t.Errorf("%s: the bar shows %q and %q of %q, want app.test and %q; typed %v, focused %v",
				how, host, after, w.bar.Text(), rest, w.typed, w.omni.focused)
		}
		b.never(how+": the address goes back to its long form", func() bool {
			host, _ := w.shownAddress(w.omni.focused)
			return host != "app.test"
		})
	}

	b := s.open(t, s.profile(), home)
	b.title("App")
	rests(b, "command line", "")

	b.click("here")
	b.title("Here")
	rests(b, "link in the tab", "/here?a=1")

	b.win.tab().goBack(-1)
	b.title("App")
	rests(b, "Back", "")
	b.win.tab().goBack(1)
	b.title("Here")
	rests(b, "Forward", "/here?a=1")
	b.win.tab().reload()
	b.title("Here")
	rests(b, "reload", "/here?a=1")
	b.win.tab().goBack(-1)
	b.title("App")

	b.click("tab")
	b.tabs(2)
	b.title("Tab")
	rests(b, "link in a new tab", "/tab")
	b.win.setCur(0)
	b.title("App")
	rests(b, "the first tab again", "")
	b.win.OpenTab(home+"tab", false)
	b.tabs(3)
	b.win.setCur(1)
	b.title("Tab")
	rests(b, "tab opened behind", "/tab")

	// A window on the new tab page is ready to type in.
	b = s.open(t, s.profile(), HomeURL)
	if !b.wait(10*time.Second, func() bool { return b.win.tab().omni.focused && !b.win.tab().loading }) {
		t.Fatal("the bar of the new tab page isn't focused")
	}
	b.r.router.Queue(key.EditEvent{Text: "app.test/here?a=1"})
	b.frame()
	b.frame()
	if w := b.win.tab(); !w.typed || w.bar.Text() != "app.test/here?a=1" {
		t.Errorf("typing isn't noticed: %q, typed %v", w.bar.Text(), w.typed)
	}
	b.enter()
	b.title("Here")
	rests(b, "typed address", "/here?a=1")

	// What is typed over it is a person's, and Escape gives it up.
	b.r.frame(16*time.Millisecond, func(gtx layout.Context) {
		gtx.Execute(key.FocusCmd{Tag: &b.win.tab().bar})
		b.win.Frame(gtx)
	})
	b.frame()
	b.keys("x")
	if w := b.win.tab(); !w.typed {
		t.Errorf("typing in %q isn't noticed", w.bar.Text())
	}
	for range 2 { // the first may close the suggestions
		b.r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
		b.frame()
	}
	if w := b.win.tab(); w.typed || w.bar.Text() != home+"here?a=1" {
		t.Errorf("after Escape: %q, typed %v", w.bar.Text(), w.typed)
	}

	b = s.open(t, s.profile(), HomeURL)
	b.click("add")
	b.write("name", "App")
	b.write("url", home)
	b.click("done")
	var tile *dom.Node
	var find func(n *dom.Node)
	find = func(n *dom.Node) {
		if n.Get("href") == home {
			tile = n
		}
		for _, c := range n.Children {
			find(c)
		}
	}
	if !b.wait(10*time.Second, func() bool {
		w := b.win.tab()
		w.takeBack(-1)
		if w.loading || w.web.page == nil {
			return false
		}
		find(w.web.page.Doc)
		return tile != nil
	}) {
		t.Fatal("the new tile isn't there")
	}
	tile.SetAttr("id", "tile-under-test")
	b.click("tile-under-test")
	b.title("App")
	rests(b, "new tab page tile", "")
}
