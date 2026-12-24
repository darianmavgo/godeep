package gomiumgio

import (
	"io"
	"net/http"
	"testing"
	"time"
)

// Where a visitor comes from is told to the next page as far as the page's
// policy lets: in the request, and to scripts.
func TestSecurityReferrer(t *testing.T) {
	s := newWebSite(t)
	var got []string // the requests come one after another
	next := func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Referer")+" "+r.Header.Get("Sec-Fetch-Site"))
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><script>document.title = "from " + (document.referrer || "nowhere")</script>`)
	}
	s.at("bank.test/next", next)
	s.at("app.test/next", next)
	s.at("app.test/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://bank.test/next", http.StatusFound)
	})
	page := func(policy string) {
		s.page("app.test/", `<!doctype html><title>page</title><a id=away href="https://bank.test/next">1</a> <a id=own href="/next">2</a>
			<a id=tab target=_blank href="https://bank.test/next">3</a> <a id=secret target=_blank rel=noreferrer href="https://bank.test/next">4</a>
			<a id=silent rel=noreferrer href="/next">5</a> <a id=said referrerpolicy=origin href="/next">6</a> <a id=http href="http://bank.test/next">7</a>
			<button id=script onclick="location.href = '/next'">8</button> <button id=popup onclick="window.open('https://bank.test/next')">9</button>
			<button id=quiet onclick="window.open('https://bank.test/next', '', 'noreferrer')">10</button> <a id=redirect href="/away">11</a>
			<form action="https://bank.test/next"><button id=get>12</button></form> <form method=post action="https://bank.test/next"><button id=post>13</button></form>`,
			"Referrer-Policy", policy)
	}
	const full, origin = "https://app.test/?q=1", "https://app.test/"
	for _, c := range []struct{ policy, click, from, site string }{
		{"", "away", origin, "cross-site"},
		{"", "own", full, "same-origin"},
		{"", "tab", origin, "cross-site"},
		{"", "secret", "", "cross-site"},
		{"", "silent", "", "same-origin"},
		{"", "said", origin, "same-origin"},
		{"", "http", "", ""}, // Chromium says no Sec-Fetch-Site to who isn't secure
		{"", "script", full, "same-origin"},
		{"", "popup", origin, "cross-site"},
		{"", "quiet", "", "cross-site"},
		{"", "redirect", origin, "cross-site"},
		{"", "get", origin, "cross-site"},
		{"", "post", origin, "cross-site"},
		{"no-referrer", "own", "", "same-origin"},
		{"no-referrer", "post", "", "cross-site"},
		{"same-origin", "away", "", "cross-site"},
		{"same-origin", "own", full, "same-origin"},
		{"strict-origin", "own", origin, "same-origin"},
	} {
		t.Run(c.policy+" "+c.click, func(t *testing.T) {
			page(c.policy)
			b := s.open(t, s.profile(), full)
			defer b.quit()
			b.title("page")
			n := len(got)
			b.click(c.click)
			title := "from " + c.from
			if c.from == "" {
				title += "nowhere"
			}
			b.title(title)
			if want := c.from + " " + c.site; len(got) != n+1 || got[n] != want {
				t.Errorf("asked with %q, want %q", got[n:], want)
			}
		})
	}

	// The user leads nowhere, and Back and a reload ask as before.
	page("")
	b := s.open(t, s.profile(), "https://bank.test/next")
	b.title("from nowhere")
	if last := got[len(got)-1]; last != " none" {
		t.Errorf("an address typed: %q", last)
	}
	b.win.tab().navigate(full, true)
	b.title("page")
	b.click("own")
	b.title("from " + full)
	b.win.tab().navigate("https://bank.test/next", true)
	b.title("from nowhere")
	b.win.tab().goBack(-1)
	b.title("from " + full)
	n := len(got)
	b.win.tab().reload()
	b.wait(5*time.Second, func() bool { return len(got) > n && !b.win.tab().loading })
	b.title("from " + full)

	// A document in a frame knows the page around it, and then its own.
	s.page("bank.test/frame", `<script>parent.postMessage(document.referrer, "*"); if (!location.search) location.href = "/frame?2"</script>`)
	s.run(t, []check{
		{"frame", `const all = []; onmessage = (e) => { all.push(e.data); if (all.length === 2) say("saw " + all) }; const f = document.createElement("iframe"); f.src = "https://bank.test/frame"; document.body.append(f)`, "saw https://app.test/,https://bank.test/frame"},
		{"markup", frame(`{}`, `<script>parent.postMessage("saw " + document.referrer, "*")<\/script>`), "saw https://app.test/ from https://app.test"},
	})
}
