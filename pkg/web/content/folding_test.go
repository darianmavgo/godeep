package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// A click on its heading opens and closes a details element, with scripts and
// without. Those with the same name are open one at a time.
func TestDetailsFold(t *testing.T) {
	const page = `<!doctype html><body style="margin:0;font:20px/30px sans-serif">
		<details id=a name=n><summary>One</summary>first</details>
		<details id=b name=n><summary><b>Two</b></summary>second</details>
		<details id=c><summary>Three <button>x</button></summary>third</details>`
	for name, script := range map[string]string{"without scripts": "", "with scripts": `<script>window.x = 1</script>`} {
		p := loadHTML(t, page+script)
		open := func() (s string) {
			p.Doc.Walk(func(n *dom.Node) {
				if n.Tag == "details" && n.HasAttr("open") {
					s += n.Get("id")
				}
			})
			return s
		}
		for _, c := range []struct {
			y    float64
			want string
		}{{15, "a"}, {75, "b"}, {45, ""}, {75, "c"}, {75, ""}} {
			p.Click(30, c.y, nil)
			if got := open(); got != c.want {
				t.Errorf("%s: a click at %v leaves %q open, want %q", name, c.y, got, c.want)
			}
		}
	}
}

// What scripts are told of changes of the fragment and of details, and when:
// as Chromium 162 does.
func TestFoldAndFragmentEvents(t *testing.T) {
	const page = `<!doctype html><body><details id=d><summary id=s>s</summary>x</details><details name=n id=n1>1</details><details name=n id=n2>2</details><title>-</title><script>
	const L = [], say = (x) => L.push(x), T = (w) => new Promise((r) => setTimeout(r, w));
	addEventListener("popstate", (e) => say("pop " + JSON.stringify(e.state) + location.hash));
	addEventListener("hashchange", (e) => say("hash " + new URL(e.oldURL).hash + ">" + new URL(e.newURL).hash));
	for (const x of document.querySelectorAll("details")) x.ontoggle = (e) => say(x.id + " " + e.oldState + ">" + e.newState);
	const steps = {
		"while loading": () => { location.hash = "a"; say(history.length); },
		same: () => { location.hash = "a"; },
		assign: () => { history.replaceState({ x: 1 }, ""); location.assign("#b"); say(JSON.stringify(history.state)); },
		replace: () => { location.replace("#c"); },
		back: () => { history.back(); say("at " + location.hash); },
		"pushed and back": () => { history.pushState(5, "", "/other"); history.back(); },
		open: () => { d.open = true; },
		twice: () => { d.open = false; d.open = true; },
		thrice: () => { d.open = false; d.open = true; d.open = false; },
		"same attribute": () => { d.setAttribute("open", ""); d.setAttribute("open", "x"); },
		"click()": () => { s.click(); say("is " + d.open); },
		group: () => { n1.open = true; n2.open = true; say("n1 " + n1.open); },
	};
	(async () => {
		const out = [];
		for (const [k, f] of Object.entries(steps)) { f(); say("."); await T(60); out.push(k + ": " + L.splice(0).join(", ")); if (document.readyState !== "complete") await new Promise((r) => addEventListener("load", () => setTimeout(r, 0))); }
		return out.join("\n");
	})().then((s) => window.R = s, (e) => window.R = "failed " + e);
	</script>`
	const want = `while loading: pop null#a, 1, ., hash >#a
same: .
assign: pop null#b, null, ., hash #a>#b
replace: pop null#c, ., hash #b>#c
back: at #c, ., pop {"x":1}#a, hash #c>#a
pushed and back: ., pop {"x":1}#a
open: ., d closed>open
twice: ., d open>open
thrice: ., d open>closed
same attribute: ., d closed>open
click(): is false, ., d open>closed
group: n1 false, ., n2 closed>open, n1 closed>closed`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, page)
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL, Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := "undefined"
	for end := time.Now().Add(20 * time.Second); got == "undefined" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		got, _ = p.EvalV8(t.Context(), "String(window.R)")
	}
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Details that markup has open tell of it, once the page is there.
func TestOpenFromMarkup(t *testing.T) {
	p, err := LoadHTML(t.Context(), "https://example.test/", `<!doctype html><details open id=a><summary>x</summary></details><details id=b>y</details><script>
		const L = [];
		addEventListener("toggle", (e) => L.push(e.target.id + " " + e.oldState + ">" + e.newState), true);
		document.addEventListener("DOMContentLoaded", () => {
			L.push("ready");
			const d = document.createElement("div");
			d.innerHTML = "<details open id=c></details>";
			document.body.append(d);
			document.body.insertAdjacentHTML("beforeend", "<details open id=e></details>");
		});
	</script>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.EnsureJS(); err != nil {
		t.Fatal(err)
	}
	got, want := "", "ready|a closed>open|c closed>open|e closed>open"
	for end := time.Now().Add(5 * time.Second); got != want && time.Now().Before(end); time.Sleep(time.Millisecond) {
		p.Runtime.Tick(true)
		got, _ = p.EvalV8(t.Context(), `L.join("|")`)
	}
	if got != want {
		t.Errorf("%s, not %s", got, want)
	}
}
