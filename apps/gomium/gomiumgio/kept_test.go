package gomiumgio

import (
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"
)

// keptSite has pages whose title says what they have seen.
func keptSite(t *testing.T) (*webSite, *browser) {
	const script = `<script>
		let n = 0, ticks = 0, seen = "";
		const say = () => document.title = NAME + n + seen;
		setInterval(() => ticks++, 5);
		addEventListener("pageshow", e => { seen += e.persisted ? "+" : "-"; say(); });
		addEventListener("pagehide", e => { seen += e.persisted ? "k" : "g"; });
		document.addEventListener("visibilitychange", () => { seen += document.visibilityState[0]; });
		const add = () => { n++; say(); };
	</script><button id=b onclick="add()">b</button><div style="height:4000px"></div>`
	s := newWebSite(t)
	page := func(path, name, more string, headers ...string) {
		s.page("app.test"+path, `<title>x</title><script>const NAME = "`+name+`"</script>`+script+more, headers...)
	}
	page("/", "a", "")
	page("/b", "b", "")
	page("/private", "p", "", "Cache-Control", "no-store")
	page("/channel", "c", `<script>new BroadcastChannel("x")</script>`)
	page("/unload", "u", `<script>onunload = () => {}</script>`)
	page("/frame", "f", `<iframe src="/b" width=99 height=99></iframe>`)
	s.at("app.test/cookie", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "s", Value: r.URL.RawQuery, HttpOnly: true, Path: "/"})
	})
	for i := range 9 {
		page(fmt.Sprint("/n", i), fmt.Sprint("n", i, "."), "")
	}
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("a0-")
	return s, b
}

func TestKeptForBack(t *testing.T) {
	s, b := keptSite(t)
	w := b.win.tab()
	b.click("b")
	b.title("a1-")
	w.navigate("https://app.test/b", true)
	b.title("b0-")
	k := w.kept[0]
	if k == nil {
		t.Fatal("the first page isn't kept")
	}
	loads := len(s.asked("GET https://app.test/ "))
	time.Sleep(100 * time.Millisecond)
	w.goBack(-1)
	if w.web.page != k.page || w.loading {
		t.Fatal("Back loads the page again")
	}
	b.title("a1-khv+")
	b.click("b")
	b.title("a2-khv+")
	if n := len(s.asked("GET https://app.test/ ")); n != loads {
		t.Errorf("%d requests, %d before Back", n, loads)
	}
	w.goBack(1)
	b.title("b0-khv+")
	w.goBack(-1)
	b.title("a2-khv+khv+")
	w.navigate("https://app.test/frame", true) // the one after it is gone
	b.title("f0-")
	if len(w.kept) != 1 {
		t.Errorf("%d pages are kept", len(w.kept))
	}
	w.navigate("https://app.test/unload", true)
	b.title("u0-")
	w.navigate("https://app.test/b", true)
	b.title("b0-")
	for _, want := range []string{"u0-khv+", "f0-khv+", "a2-khv+khv+khv+"} {
		w.goBack(-1)
		b.title(want)
	}
}

func TestKeptPlace(t *testing.T) {
	_, b := keptSite(t)
	w := b.win.tab()
	w.scrollWebBy(700)
	b.frame()
	y := w.web.scrollY
	w.navigate("https://app.test/b", true)
	b.title("b0-")
	w.goBack(-1)
	b.title("a0-khv+")
	if !b.wait(3*time.Second, func() bool { return w.web.scrollY == y }) || y == 0 {
		t.Errorf("at %v, was at %v", w.web.scrollY, y)
	}
}

func TestNotKept(t *testing.T) {
	t.Run("a channel", func(t *testing.T) {
		_, b := keptSite(t)
		w := b.win.tab()
		w.navigate("https://app.test/channel", true)
		b.title("c0-")
		b.click("b")
		w.navigate("https://app.test/b", true)
		b.title("b0-")
		w.goBack(-1)
		b.title("c0-")
	})
	private := func(t *testing.T) *browser {
		_, b := keptSite(t)
		w := b.win.tab()
		w.navigate("https://app.test/private", true)
		b.title("p0-")
		b.click("b")
		w.navigate("https://app.test/b", true)
		b.title("b0-")
		if w.kept[1] == nil {
			t.Fatal("it isn't kept")
		}
		return b
	}
	t.Run("no-store", func(t *testing.T) {
		b := private(t)
		b.win.tab().goBack(-1)
		b.title("p1-khv+")
	})
	t.Run("no-store, signed out", func(t *testing.T) {
		b := private(t)
		w := b.win.tab()
		k := w.kept[1]
		b.eval(`fetch("/cookie?out")`)
		if !b.wait(5*time.Second, func() bool { return k.ended.Load() != nil && w.kept[1] == nil }) {
			t.Fatal("the page is still kept")
		}
		if w.kept[0] == nil {
			t.Error("so is no other")
		}
		w.goBack(-1)
		b.title("p0-")
	})
	t.Run("its site's data is cleared", func(t *testing.T) {
		s, b := keptSite(t)
		s.page("app.test/clear", `<title>clear</title>`, "Clear-Site-Data", `"storage"`)
		w := b.win.tab()
		w.navigate("https://app.test/b", true)
		b.title("b0-")
		w.navigate("https://app.test/clear", true)
		b.title("clear")
		if !b.wait(5*time.Second, func() bool { return w.kept[0] == nil }) {
			t.Error("the page is still kept")
		}
	})
}

func TestKeptAtMost(t *testing.T) {
	_, b := keptSite(t)
	w := b.win.tab()
	for i := range 9 {
		w.navigate(fmt.Sprint("https://app.test/n", i), true)
		b.title(fmt.Sprint("n", i, ".0-"))
	}
	if len(w.kept) != 6 || w.kept[2] != nil || w.kept[3] == nil {
		t.Errorf("%d are kept", len(w.kept))
	}
	for share, want := range map[float64]int{0: math.MaxInt, 0.4: math.MaxInt, 0.6: 1, 0.8: 0} {
		if n := keptFor(share); n != want {
			t.Errorf("with %v of the memory in use: %d, want %d", share, n, want)
		}
	}
}

// Of a page that is shown again, the field that was written in has the focus.
func TestKeptFocus(t *testing.T) {
	s, b := keptSite(t)
	s.page("app.test/form", `<title>form</title><input id=i oninput="document.title = this.value">`)
	w := b.win.tab()
	w.navigate("https://app.test/form", true)
	b.title("form")
	b.write("i", "ab")
	b.title("ab")
	w.navigate("https://app.test/b", true)
	b.title("b0-")
	w.goBack(-1)
	b.title("ab")
	b.keys("c")
	b.title("abc")
}
