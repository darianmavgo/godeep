package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// When a frame and its window have their load events, and what a late script's
// document.write does, as in Chromium 162.
func TestFrameLoadOrder(t *testing.T) {
	const told = `<!doctype html><script>for(const e of ["load","pageshow"])addEventListener(e,()=>parent.log("in "+e))</script>`
	for _, c := range [][2]string{
		{`<script type=module>parent.log("m");setTimeout(()=>{parent.log("timer");document.write("W");document.close();parent.log("closed")},0)</script>I`, "m|in load|LOAD I|in pageshow|timer|LOAD W|closed"},
		{`<script type=module>document.write("W");parent.log("wrote");document.close()</script>I`, "wrote|in load|LOAD I|in pageshow"},
		{`<script>onload=()=>{parent.log("L");document.write("W");document.close();parent.log("closed")}</script>I`, "in load|L|closed|LOAD W"},
		{`<script>setTimeout(()=>{parent.log("timer");document.write("W");document.close();parent.log("closed")},0)</script>I`, "in load|LOAD I|in pageshow|timer|LOAD W|closed"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if r.URL.Path == "/f" {
				_, _ = w.Write([]byte(told + c[0]))
				return
			}
			_, _ = w.Write([]byte(`<!doctype html><body><script>var l=[];function log(s){l.push(s)}</script><iframe src=/f onload="log('LOAD '+contentDocument.body.textContent)"></iframe>`))
		}))
		p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, Settle: 3 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		got, want := "", `"`+c[1]+`"`
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != want; time.Sleep(20 * time.Millisecond) {
			p.Tick()
			got, _ = p.Runtime.EvalValue(`l.join("|")`, "test")
		}
		if got != want {
			t.Errorf("%s:\n%q, want\n%q", c[0], got, want)
		}
		_ = p.Close()
		srv.Close()
	}
}

// A frame whose page has no scripts is written anew by a javascript address,
// and tells of that load too.
func TestFrameWrittenByAddress(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{{`var said = "", n = 0, f = document.createElement("iframe"); f.srcdoc = "<p>I"; f.onload = () => {
		said += f.contentDocument.body.textContent;
		if (++n === 1) f.contentWindow.location = "javascript:'made'";
	}; document.body.append(f); said`, ""}})
	got := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != `"Imade"`; time.Sleep(20 * time.Millisecond) {
		p.Tick()
		got, _ = p.Runtime.EvalValue("said", "test")
	}
	if got != `"Imade"` {
		t.Errorf("the frame's loads: %s", got)
	}
}

// Frames whose address is a script show the text it gives, as in Chromium 162.
func TestFrameWithScriptAddress(t *testing.T) {
	p := loadHTML(t, `<!doctype html><body>`)
	evals(t, p, [][2]string{{`var said = [];
		for (const u of ["javascript:'a'", "javascript:1", "javascript:'<b>'+location.href", "javascript:document.write('w');document.close()"]) {
			const f = document.createElement("iframe"), i = said.length;
			said.push("");
			f.onload = () => { said[i] += "L" + f.contentDocument.body.textContent; };
			f.src = u;
			document.body.append(f);
		}
		var n = document.createElement("iframe"), a = document.createElement("a");
		n.name = "to"; a.target = "to"; a.href = "javascript:'link'"; document.body.append(n, a); a.click();
		n.contentDocument.body.textContent`, ""}})
	const want = `"La|L|Labout:blank|Lw|link|5"`
	got := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != want; time.Sleep(20 * time.Millisecond) {
		p.Tick()
		got, _ = p.Runtime.EvalValue(`[...said, n.contentDocument.body.textContent, document.querySelectorAll("iframe").length].join("|")`, "test")
	}
	if got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

// A frame has a window of its own while its page is on the way. What scripts put
// there stays when a page of the same origin comes, and where they send it counts,
// as in Chromium 162.
func TestFrameWindowWhileLoading(t *testing.T) {
	const page = `<!doctype html><body><script>
		var l = [], done = 0;
		const f = document.createElement("iframe"), c = document.createElement("iframe"), s = document.createElement("iframe");
		f.src = "/f"; c.src = "/c"; s.src = "/s"; s.sandbox = "";
		document.body.append(f, c, s);
		const w = f.contentWindow;
		l.push([w.parent === window, w.length, w.closed, w === frames[0]].join());
		l.push([w.document === f.contentDocument, w.document.URL, w.document.compatMode, w.Array === Array, w.document instanceof w.Document].join());
		l.push(String(s.contentDocument));
		w.mine = 5;
		w.addEventListener("message", (e) => l.push("message " + e.data));
		w.addEventListener("load", () => l.push("window"));
		w.postMessage(1, "*");
		f.onload = () => { l.push(["load", w.location.pathname, w.mine, w === f.contentWindow, w.document === f.contentDocument].join()); done++; };
		c.contentWindow.location = "/d";
		var led = [];
		c.onload = () => { led.push(c.contentWindow.location.pathname); done++; };
	</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/" {
			_, _ = w.Write([]byte(page))
			return
		}
		_, _ = w.Write([]byte("<!doctype html>" + r.URL.Path))
	}))
	defer srv.Close()
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600, Settle: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = `"true,0,false,true|true,about:blank,BackCompat,false,true|null|message 1|window|load,/f,5,true,true+/d"`
	got := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && got != want; time.Sleep(20 * time.Millisecond) {
		p.Tick()
		got, _ = p.Runtime.EvalValue(`l.join("|") + "+" + led.join()`, "test")
	}
	if got != want {
		t.Errorf("\n%s, want\n%s", got, want)
	}
}

// TestLoadWaitsForInnerFrames: a page has loaded only when the frames inside its
// frames have, however long those take, and each hears of it in the order that
// Chromium 162 has.
func TestLoadWaitsForInnerFrames(t *testing.T) {
	mux := http.NewServeMux()
	page := func(path, text string, wait time.Duration) {
		name := strings.TrimPrefix(path, "/")
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(wait)
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><script>top.l ??= [];
for (const e of ["DOMContentLoaded", "load", "pageshow"]) addEventListener(e, () => top.l.push("`+name+` " + e));
document.addEventListener("readystatechange", () => top.l.push("`+name+` " + document.readyState))</script>`+text)
		})
	}
	page("/", `<iframe src=/mid onload="l.push('mid element')"></iframe><iframe src=/quick onload="l.push('quick element')"></iframe>`, 0)
	page("/mid", `<iframe src=/in onload="top.l.push('in element')"></iframe><iframe src=/late hidden></iframe>`, 0)
	page("/in", "", 1200*time.Millisecond)
	page("/late", `<iframe srcdoc="x" onload="top.l.push('doc element')"></iframe>`, 1800*time.Millisecond)
	page("/quick", "", 300*time.Millisecond)
	s := httptest.NewServer(mux)
	defer s.Close()
	p, err := LoadWithOptions(t.Context(), s.URL+"/", Options{ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && !strings.HasSuffix(got, "| pageshow"); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		got, _, _ = p.Runtime.EvalText("l.join('|')", "test")
	}
	want := " interactive| DOMContentLoaded|mid interactive|mid DOMContentLoaded|quick interactive|quick DOMContentLoaded|quick complete|quick load|quick element|quick pageshow|" +
		"in interactive|in DOMContentLoaded|in complete|in load|in element|in pageshow|late interactive|late DOMContentLoaded|doc element|late complete|late load|late pageshow|" +
		"mid complete|mid load|mid element|mid pageshow| complete| load| pageshow"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
