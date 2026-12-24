package gomiumgio

import (
	"strings"
	"testing"
	"time"
)

// Addresses that hold their page, or stand for one that a page has made.
func TestDataAndBlobAddresses(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", wide+`<title>App</title><a id=own target=_blank>its own</a><a id=here>here</a><a id=data href="data:text/html,<title>bad</title>">data</a>
		<iframe src="data:text/html,<body><script>parent.postMessage('frame ' + origin + ' ' + document.body.textContent.length, '*')</script></body>"></iframe><script>
		own.href = here.href = URL.createObjectURL(new Blob(["<title>made</title><script>document.title += ' ' + origin<\/script>"], { type: "text/html" }));
		onmessage = (e) => { document.title = e.data + " " + e.origin; };
	</script>`)
	b := s.open(t, s.profile(), `data:text/html,<title>one two</title><script>document.title += " " + origin</script>`)
	b.title("one two null")
	b.win.tab().opt.OpenFile = func(target string) bool { t.Errorf("another app is offered %s", target); return false }

	b.win.tab().navigate("https://app.test/", true)
	b.title("frame null 83 null")
	b.click("data")
	b.never("a page opens a data: address", func() bool { return b.win.tab().title() == "bad" })
	b.click("own")
	b.tabs(2)
	b.title("made https://app.test")
	b.win.closeTab(1)
	b.click("here")
	b.title("made https://app.test")
	b.win.tab().navigate("about:blank#x", true)
	b.never("about:blank fails", func() bool { return b.win.tab().err != nil })
}

func TestViewSource(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", `<!doctype html><title>App</title><a href="/next" id=x>next</a><script>document.title = "ran"</script>`)
	s.page("app.test/next", `<!doctype html><title>Next</title>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("ran")
	b.win.tab().viewSource()
	b.tabs(2)
	b.title("view-source:https://app.test/")
	if !b.wait(5*time.Second, func() bool { return !b.win.tab().loading }) {
		t.Fatal("it goes on loading")
	}
	w := b.win.tab()
	if got := w.addressNow(); got != "view-source:https://app.test/" {
		t.Errorf("the address is %q", got)
	}
	w.web.page.Doc.First("a").SetAttr("id", "link")
	b.click("link")
	b.tabs(3)
	b.title("Next")
	w.navigate("view-source:no such thing", true)
	b.win.selectTab(1)
	if !b.wait(5*time.Second, func() bool { return w.err != nil }) {
		t.Error("it searches for what has no source")
	}
	for _, h := range b.win.historyEntries {
		if strings.HasPrefix(h.URL, "view-source:") {
			t.Errorf("the history has %s", h.URL)
		}
	}
}
