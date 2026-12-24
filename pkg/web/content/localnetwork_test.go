package content

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// A page of a public address gets nothing from this machine, whichever way it
// asks; one that came from here does.
func TestLocalNetworkRefused(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<p>hello"))
	}))
	defer srv.Close()
	page := `<!doctype html><link rel=preconnect href="` + srv.URL + `"><link rel=stylesheet href="` + srv.URL + `/s.css"><body>
<img src="` + srv.URL + `/i.png"><script src="` + srv.URL + `/s.js"></script><iframe src="` + srv.URL + `/f"></iframe><script>
const L = [], at = "` + srv.URL + `";
fetch(at + "/fetch").then(() => L.push("fetch"), (e) => L.push("no fetch " + e.name));
fetch(at + "/opaque", {mode: "no-cors"}).then(() => L.push("opaque"), (e) => L.push("no opaque " + e.name));
const x = new XMLHttpRequest(); x.open("GET", at + "/xhr"); x.onload = () => L.push("xhr"); x.onerror = () => L.push("no xhr"); x.send();
const s = new WebSocket(at.replace("http", "ws") + "/ws"); s.onclose = () => L.push("ws closed");
const w = new Worker(URL.createObjectURL(new Blob(["fetch('" + at + "/worker').then(() => postMessage('worker'), (e) => postMessage('no worker ' + e.name))"])));
w.onmessage = (e) => L.push(e.data);
</script>`
	run := func(address string) (string, string) {
		p, err := LoadHTMLWithOptions(context.Background(), address, page, Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		if err := p.Runtime.Settle(context.Background(), 300*time.Millisecond, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		got, err := p.EvalConsole(`L.sort().join()`)
		for end := time.Now().Add(5 * time.Second); err == nil && strings.Count(got, ",") < 4 && time.Now().Before(end); {
			_ = p.Runtime.Settle(context.Background(), 50*time.Millisecond, time.Second) // for the worker
			got, err = p.EvalConsole(`L.sort().join()`)
		}
		if err != nil {
			t.Fatal(err)
		}
		var said strings.Builder
		for _, c := range p.ConsoleSnapshot() {
			said.WriteString(c.Text + "\n")
		}
		return strings.Trim(got, `"`), said.String()
	}
	for _, address := range []string{"http://page.example/", "https://page.example/", "about:blank"} {
		got, said := run(address)
		if address == "http://page.example/" {
			if want := "no fetch TypeError,no opaque TypeError,no worker TypeError,no xhr,ws closed"; got != want {
				t.Errorf("%s: %s", address, got)
			}
			if !strings.Contains(said, "blocked by CORS policy: Permission was denied for this request to access the `loopback` address space.") {
				t.Errorf("the console has\n%s", said)
			}
		}
		if n := asked.Swap(0); n != 0 {
			t.Errorf("%s: %d requests came", address, n)
		}
	}
	if got, _ := run(srv.URL + "/"); got != "fetch,opaque,worker,ws closed,xhr" || asked.Load() < 8 {
		t.Errorf("a page from here: %s, %d requests", got, asked.Load())
	}
}

// With the person's yes a page gets them; the question names the page in the
// address bar, and a frame of another site may ask only if its page lets it.
func TestLocalNetworkAsked(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}))
	defer srv.Close()
	frame := func(allow string) string {
		return `<iframe allow="` + allow + `" sandbox="allow-scripts" srcdoc="<script>fetch('` + srv.URL + `/f').then(() => parent.postMessage('frame','*'), () => parent.postMessage('no frame','*'))</script>"></iframe>`
	}
	for _, c := range []struct {
		body string
		yes  bool
		want string
		came int32
	}{
		{`<script>fetch("` + srv.URL + `").then(() => L.push("fetch"), () => L.push("no fetch"))</script>`, true, "prompt,fetch", 1},
		{`<script>fetch("` + srv.URL + `").then(() => L.push("fetch"), () => L.push("no fetch"))</script>`, false, "prompt,no fetch", 0},
		{`<script>const x = new XMLHttpRequest(); x.open("GET", "` + srv.URL + `", false); try { x.send(); L.push("sync") } catch (e) { L.push("no sync") }</script>`, true, "prompt,no sync", 0},
		{frame("loopback-network *"), true, "prompt,frame", 1},
		{frame(""), true, "prompt,no frame", 0},
	} {
		var sites []string
		var mu sync.Mutex
		opt := Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600, Permissions: Permissions{
			Ask: func(_ context.Context, site string, kinds ...string) bool {
				mu.Lock()
				defer mu.Unlock()
				sites = append(sites, site+" "+strings.Join(kinds, "+"))
				return c.yes
			},
			Answer: func(site, kind string) string { return "prompt" },
		}}
		p, err := LoadHTMLWithOptions(context.Background(), "https://page.example/a", `<!doctype html><body><script>const L = []; onmessage = (e) => L.push(e.data); navigator.permissions.query({name: "loopback-network"}).then((s) => L.push(s.state))</script>`+c.body, opt)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			_ = p.Runtime.Settle(context.Background(), 50*time.Millisecond, time.Second)
			if got, _ = p.EvalConsole(`L.join()`); strings.Contains(got, ",") {
				break
			}
		}
		p.Close()
		if got != `"`+c.want+`"` || asked.Swap(0) != c.came {
			t.Errorf("%s:\n%s, want %s", c.body, got, c.want)
		}
		for _, s := range sites {
			if s != "https://page.example loopback-network" {
				t.Errorf("asked for %s", s)
			}
		}
	}
}
