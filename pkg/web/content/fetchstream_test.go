package content

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A script gets the head of an answer and each part of its body as they come
// in, not when all of it is there: the server sends the rest only when the
// page has told it that it has the part before.
func TestFetchStreams(t *testing.T) {
	var next [4]chan struct{}
	for i := range next {
		next[i] = make(chan struct{}, 8)
	}
	var sent atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<!doctype html><script>var x</script>`)
	})
	mux.HandleFunc("/go", func(w http.ResponseWriter, r *http.Request) {
		var n int
		fmt.Sscan(r.URL.Query().Get("n"), &n)
		next[n] <- struct{}{}
	})
	mux.HandleFunc("/parts", func(w http.ResponseWriter, r *http.Request) {
		var out io.Writer = w
		flush := w.(http.Flusher).Flush
		if r.URL.Query().Has("gz") {
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			defer z.Close()
			out, flush = z, func() { z.Flush(); w.(http.Flusher).Flush() }
		}
		w.WriteHeader(200)
		flush()
		// é is cut in two.
		for i, s := range []string{"one,h\xc3", "\xa9,two", ",three"} {
			select {
			case <-next[i]:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				return
			}
			io.WriteString(out, s)
			flush()
		}
	})
	mux.HandleFunc("/broken", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		io.WriteString(w, "some")
		w.(http.Flusher).Flush()
		time.Sleep(50 * time.Millisecond)
		panic(http.ErrAbortHandler)
	})
	mux.HandleFunc("/endless", func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<20)
		for r.Context().Err() == nil {
			n, err := w.Write(b)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	other := httptest.NewServer(mux) // of another origin, without CORS
	defer other.Close()

	const lib = `const go = (n) => { navigator.sendBeacon("/go?n=" + n) }; const text = (p) => new TextDecoder().decode(p.value);`
	for _, c := range []scriptCase{
		{"reader", `const r = await fetch("/parts"); const b = r.body.getReader(); const out = [r.status];
			go(0); out.push(text(await b.read())); go(1); out.push(text(await b.read())); go(2); out.push(text(await b.read())); out.push((await b.read()).done); return out.join("|")`, `200|one,h|é,two|,three|true`},
		{"gzip", `const r = await fetch("/parts?gz"); const b = r.body.getReader(); const out = [];
			go(0); out.push(text(await b.read())); go(1); out.push(text(await b.read())); go(2); out.push(text(await b.read())); out.push((await b.read()).done); return out.join("|")`, `one,h|é,two|,three|true`},
		{"text", `const r = await fetch("/parts"); go(0); go(1); go(2); return await r.text()`, `one,hé,two,three`},
		{"clone", `const r = await fetch("/parts"); const c = r.clone(); go(0); go(1); go(2); return (await r.text()) + (await c.arrayBuffer()).byteLength`, `one,hé,two,three17`},
		// The last part is only told of by itself if it comes 50 ms after the one before.
		{"xhr", `return new Promise((ok) => { const x = new XMLHttpRequest, out = []; let n = 0;
			x.onreadystatechange = () => { out.push(x.readyState + x.responseText); if (x.readyState === 2 || x.readyState === 3 && n < 3) go(n++) };
			x.onload = () => ok(out.filter((s) => s !== "3one,hé,two,three").join("|")); x.open("GET", "/parts"); x.send() })`, `1|2|3one,h|3one,hé,two|4one,hé,two,three`},
		{"abort", `const a = new AbortController(); const r = await fetch("/parts", { signal: a.signal }); const b = r.body.getReader(); go(0); await b.read();
			setTimeout(() => a.abort(), 5); try { await b.read(); return "read" } catch (e) { return e.name }`, `AbortError`},
		{"cancel", `const r = await fetch("/endless"); const b = r.body.getReader(); const p = await b.read(); await b.cancel(); return p.value.length > 0`, `true`},
		{"broken", `const r = await fetch("/broken"); const b = r.body.getReader(); const first = text(await b.read()); try { await b.read(); return "read" } catch (e) { return first + " " + e }`, `some TypeError: network error`},
		{"broken text", `const r = await fetch("/broken"); try { return await r.text() } catch (e) { return String(e) }`, `TypeError: Failed to fetch`},
		{"another origin", `let got = "head"; try { await fetch("` + other.URL + `/parts") } catch (e) { got = String(e) } return got`, `TypeError: Failed to fetch`},
		{"timing", `performance.clearResourceTimings(); await (await fetch("/go?n=3")).text(); await new Promise((r) => setTimeout(r, 20)); const e = performance.getEntriesByType("resource")[0];
			return [e.name.endsWith("/go?n=3"), e.initiatorType, e.responseStatus, e.responseEnd >= e.responseStart, e.responseStart >= e.startTime, Number.isInteger(performance.timing.navigationStart)].join()`, `true,fetch,200,true,true,true`},
	} {
		for _, ch := range next {
			for len(ch) > 0 {
				<-ch
			}
		}
		c.js = "async () => { " + lib + c.js + " }"
		runCases(t, srv.URL, []scriptCase{c})
	}

	// What the page doesn't read stays with the server.
	t.Run("unread", func(t *testing.T) {
		sent.Store(0)
		p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{WallClock: true, Settle: time.Millisecond, Fetcher: fetch.New()})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		if err := p.Eval(`fetch("/endless").then((r) => { globalThis.kept = r })`, "test"); err != nil {
			t.Fatal(err)
		}
		last := int64(-1)
		for still := 0; still < 40; time.Sleep(5 * time.Millisecond) {
			p.Tick()
			if n := sent.Load(); n != last || n < maxUnread {
				last, still = n, 0
			} else {
				still++
			}
			if last > maxUnread+(32<<20) {
				t.Fatalf("the server has sent %d MB to a page that reads nothing", last>>20)
			}
		}
	})
}
