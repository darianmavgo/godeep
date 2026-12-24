package content

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A frame's window.name begins as the element's name, and what scripts make of
// it stays when the frame goes elsewhere.
func TestFrameName(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", `<!doctype html><script>
		window.log = [];
		const f = document.createElement("iframe");
		f.name = "first";
		f.srcdoc = "<script>parent.said(name)<\/script>";
		window.said = (n) => {
			if (log.push(n) > 1) return;
			f.contentWindow.name = "second";
			setTimeout(() => { f.srcdoc = "<p><script>parent.said(name)<\/script>"; }, 0);
		};
		addEventListener("load", () => document.body.append(f));</script><body>`, Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(10 * time.Second); got != "first,second" && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		v, err := p.EvalV8(t.Context(), "log.join()")
		if err != nil {
			t.Fatal(err)
		}
		got = fmt.Sprint(v)
	}
	if got != "first,second" {
		v, _ := p.EvalV8(t.Context(), "f.contentWindow.name + f.srcdoc")
		t.Error(got, v, p.Console)
	}
}

// Any number of messages at once goes from a frame to its page and back, in
// order. The two take turns on one goroutine, so neither may wait for the other.
func TestFrameManyMessages(t *testing.T) {
	p, err := LoadHTMLWithOptions(t.Context(), "https://a.test/", `<!doctype html><script>
		window.got = 0; window.back = "";
		onmessage = (e) => {
			if (typeof e.data === "string") { back = e.data; return; }
			if (e.data !== got) throw new Error("out of order");
			if (++got === 1000) for (let i = 0; i < 1000; i++) f.contentWindow.postMessage(i, "*");
		};</script>
		<iframe id=f srcdoc="<script>
			let n = 0, ok = true;
			onmessage = (e) => { ok &&= e.data === n; if (++n === 1000) parent.postMessage('back ' + ok, '*'); };
			for (let i = 0; i < 1000; i++) parent.postMessage(i, '*');
		</script>"></iframe>`, Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	got := ""
	for end := time.Now().Add(10 * time.Second); got != "1000,back true" && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		v, err := p.EvalV8(t.Context(), "got + ',' + back")
		if err != nil {
			t.Fatal(err)
		}
		got = fmt.Sprint(v)
	}
	if got != "1000,back true" {
		t.Error(got, p.Console)
	}
}

// An iframe in the page loads its new src or srcdoc, as in Chromium 162.
func TestFrameSrcChanges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/in" {
			io.WriteString(w, `<!doctype html><script>parent.said(location.search)</script>`)
			return
		}
		io.WriteString(w, `<!doctype html><body><script>
			let next;
			const log = [], f = document.createElement("iframe");
			window.said = (s) => { log.push(s); };
			const step = async (what) => { const n = new Promise((r) => { f.onload = r; }); what(); await n; log.push("load"); };
			onload = async () => {
				await step(() => { f.src = "/in?1"; document.body.append(f); });
				await step(() => { f.src = "/in?2"; });
				await step(() => { f.setAttribute("src", "/in?2"); });
				await step(() => { f.srcdoc = "<script>parent.said('doc')<\/script>"; });
				f.src = "/in?3"; // srcdoc comes first
				await step(() => { f.removeAttribute("srcdoc"); });
				await step(() => { f.removeAttribute("src"); });
				document.title = log.join();
			};</script>`)
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "?1,load,?2,load,?2,load,doc,load,?3,load,load"
	got := ""
	for end := time.Now().Add(10 * time.Second); got != want && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		p.Tick()
		v, err := p.EvalV8(t.Context(), "document.title || log.join()")
		if err != nil {
			t.Fatal(err)
		}
		got = fmt.Sprint(v)
	}
	if got != want {
		t.Error(got, p.Console)
	}
}
