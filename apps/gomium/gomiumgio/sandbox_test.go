package gomiumgio

import (
	"testing"
	"time"
)

// A document in a sandbox without allow-same-origin keeps nothing, and reads
// nothing of its page's site.
func TestSecuritySandboxStorage(t *testing.T) {
	try := func(what string) string {
		return `document.cookie = "a=1"; localStorage.a = sessionStorage.a = 1; ` + frame(`{ sandbox: "allow-scripts" }`, `<script>let r; try { r = "got " + `+what+` } catch (e) { r = e.name } parent.postMessage(r, "*")<\/script>`)
	}
	newWebSite(t).run(t, []check{
		{"cookie", try(`document.cookie`), "SecurityError from null"},
		{"set cookie", try(`(document.cookie = "b=1")`), "SecurityError from null"},
		{"localStorage", try(`localStorage.a`), "SecurityError from null"},
		{"sessionStorage", try(`sessionStorage.a`), "SecurityError from null"},
		{"without scripts", frame(`{ sandbox: "" }`, `<script>parent.postMessage("ran", "*")<\/script>`) + `setTimeout(() => say("quiet"), 500)`, "quiet"},
		{"allowed", `localStorage.a = 1; ` + frame(`{ sandbox: "allow-scripts allow-same-origin" }`, `<script>parent.postMessage("got " + localStorage.a, "*")<\/script>`), "got 1 from https://app.test"},
	})
}

// Which documents in frames can send the whole tab elsewhere: by themselves,
// and once the user has clicked in them. What they do is told by the page
// away.test, which asks for nothing else.
func TestSecurityFrameLeads(t *testing.T) {
	const (
		set    = `top.location = "https://away.test/"`
		href   = `top.location.href = "https://away.test/"`
		over   = `top.location.replace("https://away.test/")`
		window = `window.open("https://away.test/", "_top")`
		never  = `sandbox="allow-scripts"`
		click  = `sandbox="allow-scripts allow-top-navigation-by-user-activation"`
		always = `sandbox="allow-scripts allow-top-navigation"`
	)
	for _, c := range []struct {
		name, from, sandbox, do string
		alone, clicked          bool
	}{
		{"own", "app.test", "", set, true, true},
		{"another site, location", "bank.test", "", set, false, true},
		{"another site, href", "bank.test", "", href, false, true},
		{"another site, replace", "bank.test", "", over, false, true},
		{"another site, window.open", "bank.test", "", window, false, true},
		{"sandbox, location", "bank.test", never, set, false, false},
		{"sandbox, href", "bank.test", never, href, false, false},
		{"sandbox, window.open", "bank.test", never, window, false, false},
		{"own in a sandbox", "app.test", never, set, false, false},
		{"after a click", "bank.test", click, set, false, true},
		{"after a click, window.open", "bank.test", click, window, false, true},
		{"allowed", "bank.test", always, set, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newWebSite(t)
			s.page("away.test/", `<!doctype html><title>away</title>`)
			inner := `<!doctype html><body style="margin:0"><button style="width:300px;height:140px" onclick="go()">x</button><script>const go = () => { try { ` + c.do + ` } catch (e) { parent.postMessage(e.name, "*") } }; `
			for _, clicks := range []bool{false, true} {
				want := c.alone
				if clicks {
					want = c.clicked
				}
				auto := "go()"
				if clicks {
					auto = `parent.postMessage("ready", "*")`
				}
				s.page(c.from+"/inner", inner+auto+`</script>`)
				s.page("app.test/", `<!doctype html><title>page</title><script>onmessage = (e) => { if (e.data === "ready") document.title = "ready"; }</script><body style="margin:0"><iframe id=f `+c.sandbox+` src="https://`+c.from+`/inner"></iframe>`)
				b := s.open(t, s.profile(), "https://app.test/")
				if clicks {
					b.title("ready")
					b.wait(300*time.Millisecond, func() bool { return false })
					b.click("f")
				}
				limit := 700 * time.Millisecond
				if want {
					limit = 30 * time.Second // on a busy computer
				}
				if got := b.wait(limit, func() bool { return b.win.tab().title() == "away" }); got != want {
					t.Errorf("clicked %v: led away %v, want %v", clicks, got, want)
				}
				b.quit()
			}
		})
	}
	// A link and a form say it in their target.
	for _, sandbox := range []string{never, click} {
		s := newWebSite(t)
		s.page("away.test/", `<!doctype html><title>away</title>`)
		for _, what := range []string{`<a target=_top href="https://away.test/" style="display:block;width:300px;height:140px;background:red">x</a>`,
			`<form target=_top method=post action="https://away.test/"><button style="width:300px;height:140px">x</button></form>`} {
			s.page("bank.test/inner", `<!doctype html><body style="margin:0">`+what+`<script>parent.postMessage("ready", "*")</script>`)
			box := sandbox[:len(sandbox)-1] + ` allow-forms"`
			s.page("app.test/", `<!doctype html><title>page</title><script>onmessage = () => { document.title = "ready"; }</script><body style="margin:0"><iframe id=f `+box+` src="https://bank.test/inner"></iframe>`)
			b := s.open(t, s.profile(), "https://app.test/")
			b.title("ready")
			b.wait(300*time.Millisecond, func() bool { return false })
			b.click("f")
			limit := time.Second
			if sandbox == click {
				limit = 30 * time.Second // on a busy computer
			}
			if got := b.wait(limit, func() bool { return b.win.tab().title() == "away" }); got != (sandbox == click) {
				t.Errorf("%s in %s: led away %v", what[:5], box, got)
			}
			b.quit()
		}
	}
}
