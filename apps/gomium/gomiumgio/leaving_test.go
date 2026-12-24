package gomiumgio

import (
	"net/http"
	"testing"
	"time"

	"gioui.org/io/key"
)

// A page that wants the user asked before it is left: "Leave site?".
func TestLeaveSite(t *testing.T) {
	const page = `<title>work</title><button id=b>b</button><a id=l href="/next">next</a>`
	open := func(t *testing.T, script string) *browser {
		s := newWebSite(t)
		s.page("app.test/", `<title>first</title>`)
		s.page("app.test/next", `<title>next</title>`)
		s.page("app.test/work", page+`<script>`+script+`</script>`)
		b := s.open(t, s.profile(), "https://app.test/")
		b.title("first")
		b.win.tab().navigate("https://app.test/work", true)
		b.title("work")
		return b
	}
	const asks = `onbeforeunload = () => "no"`
	asked := func(t *testing.T, b *browser) *departure {
		t.Helper()
		if !b.wait(5*time.Second, func() bool { d := b.win.tab().departs; return d != nil && d.asks }) {
			t.Fatal("the user isn't asked")
		}
		b.frame()
		b.frame()
		return b.win.tab().departs
	}
	escape := func(b *browser) {
		b.r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
		b.frame()
		b.frame()
	}
	t.Run("not used", func(t *testing.T) {
		b := open(t, asks)
		b.win.tab().navigate("https://app.test/next", true)
		b.title("next")
	})
	t.Run("stay, then leave", func(t *testing.T) {
		b := open(t, asks)
		w := b.win.tab()
		b.click("b")
		b.click("l")
		asked(t, b)
		escape(b)
		if w.departs != nil || w.title() != "work" || w.loading || len(w.history) != 2 {
			t.Fatalf("after Escape: at %q, %d entries, loading %v", w.title(), len(w.history), w.loading)
		}
		w.goBack(-1)
		asked(t, b)
		if w.at != 1 {
			t.Error("the history has moved already")
		}
		b.enter()
		b.title("first")
		if w.at != 0 || len(w.history) != 2 {
			t.Errorf("entry %d of %d", w.at, len(w.history))
		}
	})
	t.Run("reload", func(t *testing.T) {
		b := open(t, asks)
		b.click("b")
		b.win.tab().reload()
		if !asked(t, b).reload {
			t.Error("the question isn't that of a reload")
		}
	})
	t.Run("close a tab", func(t *testing.T) {
		b := open(t, asks)
		b.click("b")
		b.win.openTab("https://app.test/next", true)
		b.title("next")
		b.win.closeTab(0)
		asked(t, b)
		if b.win.cur != 0 || len(b.win.tabs) != 2 {
			t.Fatalf("tab %d of %d is shown", b.win.cur, len(b.win.tabs))
		}
		b.enter()
		b.tabs(1)
		b.title("next")
	})
	t.Run("close the window", func(t *testing.T) {
		b := open(t, asks)
		closed := 0
		b.win.opt.Close = func() { closed++ }
		b.click("b")
		b.win.openTab("https://app.test/next", true)
		b.title("next")
		for range 2 {
			if b.win.MayClose() {
				t.Fatal("the window closes without a question")
			}
		}
		asked(t, b)
		if b.win.MayClose() || b.win.cur != 0 {
			t.Fatalf("closed again: tab %d is shown", b.win.cur)
		}
		escape(b)
		if closed != 0 || len(b.win.tabs) != 2 || b.win.tab().departs != nil {
			t.Fatalf("after Escape: closed %d times, %d tabs", closed, len(b.win.tabs))
		}
		if b.win.MayClose() {
			t.Fatal("the window closes without a second question")
		}
		asked(t, b)
		b.enter()
		if !b.wait(5*time.Second, func() bool { return closed == 1 }) || !b.win.MayClose() {
			t.Errorf("after Enter: closed %d times", closed)
		}
	})
	t.Run("a page that hangs", func(t *testing.T) {
		waitLikeTheWindow(t)
		b := open(t, `onbeforeunload = () => { for (const end = Date.now() + 4000; Date.now() < end;); return "no" }`)
		b.click("b")
		begun := time.Now()
		b.win.tab().navigate("https://app.test/next", true)
		b.title("next")
		if d := time.Since(begun); d > 3*time.Second {
			t.Errorf("it kept the user for %v", d)
		}
	})
}

// What a page sends when it is left arrives.
func TestGone(t *testing.T) {
	s := newWebSite(t)
	got := make(chan string, 9)
	s.at("app.test/gone", func(w http.ResponseWriter, r *http.Request) { got <- r.URL.RawQuery })
	s.page("app.test/", `<title>one</title><script>addEventListener("pagehide", () => navigator.sendBeacon("/gone?1"))</script>`)
	s.page("app.test/two", `<title>two</title><script>document.addEventListener("visibilitychange", () => fetch("/gone?" + document.visibilityState, { keepalive: true }))</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("one")
	b.win.openTab("https://app.test/two", true)
	b.title("two")
	expect := func(want string) {
		t.Helper()
		select {
		case q := <-got:
			if q != want {
				t.Errorf("got %q, want %q", q, want)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("no %q", want)
		}
	}
	b.win.closeTab(1)
	expect("hidden")
	b.win.tab().navigate("https://app.test/two", true)
	b.title("two")
	expect("1")
}
