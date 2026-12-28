package gomiumgio

import (
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// inspectRows is what chrome://inspect says of its targets, a line for each.
const inspectRows = `[...document.querySelectorAll("#content > div")].map(d => [...d.querySelectorAll(".row")].map(r =>
	d.id + (r.classList.contains("guest") ? " guest" : "") + ": " + [...r.querySelectorAll(":scope > .properties-box .subrow > div, :scope > .properties-box .action")].map(e => e.textContent).join("|") + "\n").join("")).join("")`

// The lists are those of Chromium 162 for the same page (recorded 2026-12-28), but for its
// own omnibox among the others.
func TestInspectPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind, text := "text/html", ""
		switch r.URL.Path {
		case "/w.js", "/sw.js":
			kind, text = "text/javascript", "self.onfetch = null; self.mark = 'in ' + location.pathname"
		case "/b":
			text = "<p>b"
		case "/bad":
			text = "<title>bad</title>"
		default:
			text = `<title>Inspect &lt;me></title><iframe src=/b></iframe><iframe src="http://localhost` + r.Host[strings.LastIndex(r.Host, ":"):] + `/b"></iframe>
<script>new SharedWorker("/w.js", {name: "shared one"}); var own = new Worker("/w.js", {name: "own"}); navigator.serviceWorker.register("/sw.js")</script>`
		}
		w.Header().Set("Content-Type", kind)
		_, _ = io.WriteString(w, text)
	}))
	defer srv.Close()
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/i")
	defer r.win.Closed()
	var opened []*ToolsWindow
	r.win.opt.OpenTools = func(w *ToolsWindow) { opened = append(opened, w) }
	r.win.openTab(InspectURL, true)
	r.run()
	page := r.win.tab()
	rows := func() string {
		if page.web.page == nil {
			return ""
		}
		got, err := page.web.page.EvalConsole(inspectRows)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(strings.Trim(got, `"`), `\n`, "\n")
	}
	says := func(want string) {
		t.Helper()
		want = strings.NewReplacer("HERE", srv.URL, "THERE", strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)).Replace(want)
		got := ""
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			r.frame(100*time.Millisecond, r.win.Frame)
			if got = rows(); got == want {
				return
			}
		}
		t.Fatalf("chrome://inspect says\n%s\nwant\n%s", got, want)
	}
	click := func(row, link string) {
		t.Helper()
		if got := r.eval(`(() => { for (const r of document.querySelectorAll(".row")) if (r.querySelector(".name")?.textContent === "` + row + `")
			for (const a of r.querySelectorAll(":scope > .properties-box .action")) if (a.textContent === "` + link + `") { a.click(); return "did" } })()`); got != "did" {
			t.Fatalf("%s of %s: %s", link, row, got)
		}
	}
	const pages = `pages: Inspect <me>|HERE/i|inspect|pause
pages guest: own|HERE/w.js|inspect
pages guest: THERE/b|THERE/b
pages: Inspect with Chrome Developer Tools|chrome://inspect/#devices|inspect|pause
`
	const shared = "workers: shared one||HERE/w.js|inspect|terminate\n"
	const service = "service-workers: Service Worker HERE/sw.js||HERE/sw.js|inspect|terminate\n"
	const others = "other: HERE/i|inspect\nother: chrome://inspect/#devices|inspect\n"
	says(pages + shared + service + others)

	click("shared one", "terminate")
	says(pages + service + others)

	click("own", "inspect")
	r.until("tools for the worker", func() bool { return len(opened) == 1 })
	tools, screen := opened[0], newRig(image.Pt(700, 500))
	got := ""
	r.until("the worker's console", func() bool {
		screen.frame(16*time.Millisecond, tools.Frame)
		if tools.t.tab.web.page == nil {
			return false
		}
		got, _ = tools.t.tab.web.page.EvalConsole(toolsText)
		return strings.Contains(got, "Sources") && strings.Contains(got, "⚙ own") // its console speaks to the worker
	})
	if tools.Title() != "DevTools" { // worker_app says no address
		t.Error(tools.Title())
	}
	if strings.Contains(got, "Elements") {
		t.Error("tools for a worker have the elements of a page:", got)
	}
	says(pages + service + strings.Replace(others, "other: ", "other: devtools://devtools/bundled/worker_app.html?|inspect\nother: ", 1))
	click("own", "inspect") // to the front, and no second one
	r.run()
	if len(opened) != 1 {
		t.Error("it has tools twice")
	}
	r.win.tabs[0].do(func() { _ = r.win.tabs[0].WebPage().Runtime.Eval("own.terminate()", "test") })
	r.until("the end of the worker's tools", tools.Gone)
	r.until("the end of all of them", func() bool { return len(r.win.aside) == 0 })
	says(strings.Replace(pages, "pages guest: own|HERE/w.js|inspect\n", "", 1) + service + others)

	click("Inspect <me>", "pause")
	r.until("the page's tab with its tools", func() bool { return r.win.cur == 0 && r.win.tab().tools != nil })
	r.toolsSay("Sources", "Elements")

	// Other pages can't have any of that done.
	r.win.openTab(srv.URL+"/bad", true)
	r.run()
	r.do(`location.href = "chrome://inspect/do?" + new URLSearchParams({command: "close", args: JSON.stringify(["local", "` + r.win.tabs[0].seat.ID() + `"])})`)
	if len(r.win.tabs) != 3 || r.win.tabs[0].web.page == nil {
		t.Error("a page has closed a tab")
	}
}
