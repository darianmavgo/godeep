package gomiumgio

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

const stepper = wide + `<title>one</title><button id=push>push</button><button id=two>two</button><a id=frag href="#low">frag</a><a id=away href="/other">away</a><button id=back>back</button>
	<div style="height:3000px"></div><p id=low>low</p><div style="height:2000px"></div><script>
	const say = (s) => { document.title = s + " " + location.pathname + location.hash + " " + JSON.stringify(history.state) + " " + history.length; };
	let n = 0;
	push.onclick = () => { history.pushState({ n: ++n, at: new Date(0) }, "", "/p" + n); say("pushed"); };
	two.onclick = () => { history.replaceState([2], "", "/two"); say("replaced"); };
	back.onclick = () => history.back();
	onpopstate = (e) => say("pop " + (e.state?.at instanceof Date));
	say("load");
</script>`

// pages is how often the site was asked for what begins with prefix, but for its
// icon, which a tab loads by itself.
func (s *webSite) pages(prefix string) (n int) {
	for _, r := range s.asked("GET " + prefix) {
		if !strings.Contains(r, "/favicon.ico ") {
			n++
		}
	}
	return n
}

func TestStepsInAPage(t *testing.T) {
	s := newWebSite(t)
	for _, at := range []string{"", "p1", "p2", "two"} {
		s.page("app.test/"+at, stepper)
	}
	s.page("app.test/other", wide+`<title>other</title><button id=back onclick="history.go(-2)">back</button><script>document.title = "other " + history.length</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.loadsAgain()
	w := b.win.tab()
	b.title("load / null 1")
	asked := func(want int) {
		t.Helper()
		if got := s.pages("https://app.test/"); got != want {
			t.Errorf("the site was asked %d times, not %d", got, want)
		}
	}
	first := s.pages("https://app.test/")
	const p1, p2 = `/p1 {"n":1,"at":"1970-01-01T00:00:00.000Z"}`, `/p2 {"n":2,"at":"1970-01-01T00:00:00.000Z"}`
	b.click("push")
	b.title("pushed " + p1 + " 2")
	b.click("push")
	b.title("pushed " + p2 + " 3")
	w.goBack(-1)
	b.title("pop true " + p1 + " 3")
	if got := w.addressNow(); got != "https://app.test/p1" {
		t.Errorf("the address is %s", got)
	}
	b.click("back") // by the script
	b.title("pop false / null 3")
	if w.can(-1) || !w.can(1) {
		t.Error("Back or Forward is wrong at the first entry")
	}
	w.goBack(1)
	b.title("pop true " + p1 + " 3")
	b.click("two")
	b.title("replaced /two [2] 3")
	b.click("push") // drops /p2
	b.title(`pushed /p3 {"n":3,"at":"1970-01-01T00:00:00.000Z"} 3`)
	w.goBack(-1)
	b.title("pop false /two [2] 3")
	asked(first)

	// To another page, and back to an entry that a script made: that is loaded
	// with its state, and the document's other entries are still its own.
	b.click("away")
	b.title("other 3")
	w.goBack(-1)
	b.title("load /two [2] 3")
	w.goBack(-1)
	b.title("pop false / null 3")
	w.goBack(1)
	w.goBack(1)
	b.title("other 3")
	b.click("back") // two entries at once
	b.title("load / null 3")
}

func TestStepsScroll(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", stepper)
	b := s.open(t, s.profile(), "https://app.test/")
	w := b.win.tab()
	b.title("load / null 1")
	b.click("frag")
	at := func(what string, ok func(y float64) bool) {
		t.Helper()
		if !b.wait(5*time.Second, func() bool { return w.web.page != nil && ok(w.web.scrollY) }) {
			t.Fatalf("%s: the page is scrolled to %v", what, w.web.scrollY)
		}
	}
	at("a link to a part", func(y float64) bool { return y > 2900 })
	w.goBack(-1)
	at("back", func(y float64) bool { return y == 0 })
	b.title("pop false / null 2")
	w.goBack(1)
	at("forward", func(y float64) bool { return y > 2900 })
	w.navigate("https://app.test/#x", true) // typed: the same page
	b.title("pop false /#x null 3")         // as Chromium tells of every step to a part
	if n := s.pages("https://app.test/"); n != 1 {
		t.Errorf("the site was asked %d times", n)
	}
	if w.at != 2 || len(w.history) != 3 {
		t.Errorf("at %d of %q", w.at, w.history)
	}
}

// Back passes by what a page adds before the user has done anything in it.
func TestSecurityBackIsNotTrapped(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", wide+`<title>first</title><a id=go href="/trap">go</a>`)
	trap := wide + `<title>trap</title><button id=b>b</button><script>
		for (let i = 0; i < 3; i++) history.pushState(i, "", "/trap" + i);
		onpopstate = () => { document.title = "caught"; history.pushState(9, "", "/trap9"); };
	</script>`
	for _, at := range []string{"trap", "trap0", "trap1", "trap2"} {
		s.page("app.test/"+at, trap)
	}
	b := s.open(t, s.profile(), "https://app.test/")
	b.click("go")
	b.title("trap")
	w := b.win.tab()
	if !b.wait(5*time.Second, func() bool { return len(w.history) == 5 }) {
		t.Fatalf("the history is %q", w.history)
	}
	w.goBack(-1)
	b.title("first")
	w.goBack(1)
	b.title("trap")
	b.click("b") // then they count
	b.wait(200*time.Millisecond, func() bool { return false })
	w.goBack(-1)
	b.title("caught")
}

// The history has a page once it shows, with each address that it takes, once.
func TestVisits(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", stepper)
	st := s.profile()
	b := s.open(t, st, "https://app.test/")
	b.title("load / null 1")
	b.click("push")
	b.title(`pushed /p1 {"n":1,"at":"1970-01-01T00:00:00.000Z"} 2`)
	b.wait(100*time.Millisecond, func() bool { return false })
	b.win.awaitHistory(context.Background())
	got, err := st.WebHistoryList(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	seen := ""
	for _, h := range got {
		seen += fmt.Sprintf("%s %s %d|", h.URL, h.Title, h.VisitCount)
	}
	const want = `https://app.test/p1 pushed /p1 {"n":1,"at":"1970-01-01T00:00:00.000Z"} 2 1|https://app.test/ load / null 1 1|`
	const same = `https://app.test/ load / null 1 1|https://app.test/p1 pushed /p1 {"n":1,"at":"1970-01-01T00:00:00.000Z"} 2 1|` // in one second
	if seen != want && seen != same {
		t.Errorf("the history is %s", seen)
	}
}

// A load that brings no page leaves the history as it was.
func TestStoppedLoadKeepsForward(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", stepper)
	s.page("app.test/file", "x", "Content-Disposition", "attachment; filename=x.txt")
	b := s.open(t, s.profile(), "https://app.test/")
	w := b.win.tab()
	b.title("load / null 1")
	b.click("push")
	b.title(`pushed /p1 {"n":1,"at":"1970-01-01T00:00:00.000Z"} 2`)
	w.goBack(-1)
	b.title("pop false / null 2")
	w.navigate("https://app.test/file", true)
	if !b.wait(5*time.Second, func() bool { return len(b.win.loads.rows) > 0 }) {
		t.Fatal("no download")
	}
	if len(w.history) != 2 || w.at != 0 || !w.can(1) {
		t.Errorf("at %d of %q", w.at, w.history)
	}
	w.goBack(1)
	b.title(`pop true /p1 {"n":1,"at":"1970-01-01T00:00:00.000Z"} 2`)
}

// window.navigation knows the tab's entries of its own site, in pages that are
// loaded again and in those that were kept for Back.
func TestNavigationEntries(t *testing.T) {
	for _, kept := range []bool{true, false} {
		t.Run(fmt.Sprint("kept ", kept), func(t *testing.T) {
			s := newWebSite(t)
			page := func(host, path, name string) {
				never := ""
				if !kept {
					never = `<script>new BroadcastChannel("x")</script>`
				}
				s.page(host+path, `<title>x</title><script>
					const say = () => { const n = navigation; document.title = "`+name+` " + n.currentEntry.index + "/" + n.entries().map((e) => e.url.replace("https://app.test", "") + (e.sameDocument ? "*" : "")).join() + " " + n.activation.navigationType + " " + JSON.stringify(n.currentEntry.getState()) + " " + (n.entries().indexOf(self.mine) + 1) + (self.key === n.currentEntry.key); };
					addEventListener("pageshow", (e) => setTimeout(say));
					const mark = () => { navigation.updateCurrentEntry({ state: 7 }); self.mine = navigation.currentEntry; self.key = sessionStorage.key1 = mine.key; say(); };
					const on = () => { navigation.navigate("#p"); say(); };
					const back = () => { navigation.back(); };
					const first = () => { navigation.traverseTo(sessionStorage.key1).finished.then(say); };
				</script><button id=mark onclick="mark()">m</button><button id=on onclick="on()">p</button><button id=back onclick="back()">b</button><button id=first onclick="first()">f</button>`+never)
			}
			page("app.test", "/", "a")
			page("app.test", "/b", "b")
			page("other.test", "/", "o")
			b := s.open(t, s.profile(), "https://app.test/")
			w := b.win.tab()
			b.title("a 0//* replace undefined 0false")
			b.click("mark")
			b.title("a 0//* replace 7 1true")
			b.click("on")
			b.title("a 1//*,/#p* replace undefined 1false")
			w.navigate("https://app.test/b", true)
			b.title("b 2//,/#p,/b* push undefined 0false")
			b.click("back")
			if kept {
				b.title("a 1//*,/#p*,/b traverse undefined 1false")
			} else {
				b.title("a 1//*,/#p*,/b traverse undefined 0false")
			}
			b.click("first")
			b.title("a 0//*,/#p*,/b traverse 7 " + map[bool]string{true: "1true", false: "0false"}[kept])
			w.navigate("https://other.test/", true)
			b.title("o 0/https://other.test/* push undefined 0false")
			w.goBack(-1)
			if kept {
				b.title("a 0//* traverse 7 1true")
			} else {
				b.title("a 0//* traverse 7 0false")
			}
		})
	}
}
