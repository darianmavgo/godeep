package gomiumgio

import "testing"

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
