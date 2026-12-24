package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/debuglog"
	"godeep/pkg/web/fetch"
)

// windowPage loads / of a server whose pages may name it as SITE and, for one
// of another origin, as OTHER. It runs until got has n entries.
func windowPage(t *testing.T, pages map[string]string, n int, log *debuglog.Log) *Page {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		site := "http://" + r.Host
		_, _ = w.Write([]byte("<!doctype html>" + strings.NewReplacer("SITE", site, "OTHER", strings.Replace(site, "127.0.0.1", "localhost", 1)).Replace(pages[r.URL.Path])))
	}))
	t.Cleanup(srv.Close)
	f := fetch.New()
	f.SetDebug(log)
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 600, ViewportHeight: 500, Settle: 200 * time.Millisecond, WallClock: true, Fetcher: f})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	until(t, p, "all answers", func() bool {
		v, _ := p.EvalV8(t.Context(), `String(got.length)`)
		have, _ := strconv.Atoi(v)
		return have >= n
	})
	return p
}

const windowTools = `const no = (f) => { try { return String(f()); } catch (e) { return e.name + ": " + e.message; } };`

// Windows of other sites, as Chromium 162 has them: what a page may read of
// them, what it gets for the rest, and two frames of one site that use each other
// though the page around them is of another.
func TestWindowsOfOtherSites(t *testing.T) {
	const frame = `<body><iframe name=inner srcdoc="x"></iframe><script>` + windowTools + `
		const id = location.pathname.slice(1), other = id === "one" ? "two" : "one", say = (...a) => parent.postMessage(id + " " + a.join("|"), "*");
		addEventListener("message", (e) => {
			if (e.data === "hello") return top.postMessage(id + " heard " + (e.source === parent.frames[other]) + " " + (e.origin === location.origin), "*");
			say(parent.length, parent[0] === (id === "one" ? window : parent.frames.one), no(() => parent.document), no(() => parent[7]), no(() => { parent.x = 1; }), parent.opener, parent.window === parent);
			const w = parent.frames[other];
			w.mark = id + " was here"; say("mark", w.mark, w.document !== document, w.location.pathname);
			w.postMessage("hello", location.origin);
		});
		addEventListener("load", () => say("ready"));
	</script>`
	p := windowPage(t, map[string]string{
		"/": `<iframe name=one src="OTHER/one"></iframe><iframe name=two src="OTHER/two"></iframe><script>` + windowTools + `
			const got = []; let ready = 0;
			addEventListener("message", (e) => {
				if (!e.data.endsWith("ready")) return got.push(e.data);
				if (++ready < 2) return;
				const w = frames.one;
				got.push(w.length, no(() => w.name), no(() => w.location.href), Reflect.ownKeys(w).map(String).join(), no(() => Object.getPrototypeOf(w)), no(() => delete w.x), no(() => "zork" in w), "length" in w, w.closed);
				w.postMessage("go", "*");
			});</script>`,
		"/one": frame, "/two": frame,
	}, 12, nil)
	got, err := p.EvalV8(t.Context(), `got.join("\n").replace(/Blocked a frame with origin "http:\/\/(127.0.0.1|localhost):\d+" from accessing a cross-origin frame\./g, "BLOCKED $1")`)
	if want := `1
SecurityError: Failed to read a named property 'name' from 'Window': BLOCKED 127.0.0.1
SecurityError: Failed to read a named property 'href' from 'Location': BLOCKED 127.0.0.1
0,window,self,location,closed,frames,length,top,opener,parent,blur,close,focus,postMessage,then,Symbol(Symbol.toStringTag),Symbol(Symbol.hasInstance),Symbol(Symbol.isConcatSpreadable)
null
SecurityError: BLOCKED 127.0.0.1
SecurityError: Failed to read a named property 'zork' from 'Window': BLOCKED 127.0.0.1
true
false
one 2|true|SecurityError: Failed to read a named property 'document' from 'Window': BLOCKED localhost|SecurityError: Failed to read an indexed property [7] from 'Window': BLOCKED localhost|SecurityError: Failed to set a named property 'x' on 'Window': BLOCKED localhost||true
one mark|one was here|true|/two
two heard true true`; err != nil || got != want {
		t.Errorf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

// Frames of the page's own site that talk to each other over it, with ports, as
// in Chromium 162; and what the debug log and the console have of an error that a
// frame doesn't catch.
func TestFramesOfOneSiteTalk(t *testing.T) {
	var out strings.Builder
	log := debuglog.New(&out, "test")
	p := windowPage(t, map[string]string{
		"/": `<iframe name=a src="/a"></iframe><script>
			var got = []; const token = "tok"; function thrower() { throw { reason: "from the page", code: 7 }; }
			function ready() { const f = document.createElement("iframe"); f.name = "b"; f.src = "/b"; document.body.append(f); }</script>`,
		"/a": `<script>addEventListener("message", (e) => {
			parent.got.push(e.data + " " + (e.source === parent.frames.b) + " " + e.ports.length);
			e.ports[0].onmessage = (m) => e.ports[0].postMessage("answer to " + m.data);
			e.source.postMessage("back", e.origin);
		}); addEventListener("load", () => parent.ready())</script>`,
		"/b": `<script>addEventListener("message", (e) => parent.got.push(e.data + " " + (e.source === parent.frames.a)));
			const c = new MessageChannel(); c.port1.onmessage = (e) => parent.got.push(e.data);
			parent.frames.a.postMessage("hello", location.origin, [c.port2]); c.port1.postMessage("port");
			addEventListener("error", (e) => parent.got.push(e.message));
			setTimeout(() => parent.thrower());
			setTimeout(() => { null.x; }, 1);</script>`,
	}, 5, log)
	got, err := p.EvalV8(t.Context(), `got.sort().join("\n")`)
	if want := "Uncaught TypeError: Cannot read properties of null (reading 'x')\nUncaught [object Object]\nanswer to port\nback true\nhello true 1"; err != nil || got != want {
		t.Errorf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if n := strings.Count(out.String(), `"what":"thrown"`); n != 2 {
		t.Errorf("the log has %d errors", n)
	}
	for _, want := range []string{`"keys":"reason: string from the page | code: number 7"`, `"name":"TypeError"`, `"message":"Cannot read properties of null (reading 'x')"`, `"what":"message"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the log has no %s\n%s", want, out.String())
		}
	}
	found := false
	for _, c := range p.Console {
		found = found || strings.Contains(c.Text, "Cannot read properties of null")
	}
	if !found {
		t.Errorf("the page's console has nothing of the frame's error: %v", p.Console)
	}
}
