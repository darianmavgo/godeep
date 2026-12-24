package content

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

// What a site has left after an answer with Clear-Site-Data: Chrome said the
// same of "cookies" and "storage" but for a cache that was open, which gives an
// error there and is empty here.
func TestClearSiteStorage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/clear":
			w.Header().Set("Clear-Site-Data", `"`+r.URL.Query().Get("what")+`"`)
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, "1")
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>-</title><script>
const open = () => new Promise((yes) => { const q = indexedDB.open("d", 1); q.onupgradeneeded = () => q.result.createObjectStore("s"); q.onsuccess = () => yes(q.result); });
(async () => {
	const out = [];
	for (const what of ["cookies", "storage"]) {
		localStorage.k = sessionStorage.k = "v";
		const db = await open();
		let closed = "open";
		db.onclose = () => closed = "closed";
		await (await caches.open("c")).put("/x", new Response("y"));
		await (await navigator.storage.getDirectory()).getFileHandle("f", { create: true });
		await navigator.serviceWorker.register("/sw.js", { scope: "/none/" });
		await fetch("/clear?what=" + what);
		await new Promise((r) => setTimeout(r, 50));
		let file = 1;
		try { await (await navigator.storage.getDirectory()).getFileHandle("f"); } catch { file = 0; }
		out.push([what, localStorage.length, sessionStorage.length, (await indexedDB.databases()).length, closed, (await caches.keys()).length, file, (await navigator.serviceWorker.getRegistrations()).length].join(" "));
		db.close();
		(await open()).close();
	}
	document.title = out.join(", ");
})().catch((e) => document.title = "failed " + e);
</script>`)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{Fetcher: fetch.New(), WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	const want = "cookies 1 1 1 open 1 1 1, storage 0 0 0 closed 0 0 0"
	got, _ := p.EvalV8(context.Background(), "document.title")
	for end := time.Now().Add(10 * time.Second); fmt.Sprint(got) == "-" && time.Now().Before(end); { // after the load the script goes on with the ticks of a window
		time.Sleep(5 * time.Millisecond)
		p.Tick()
		got, _ = p.EvalV8(context.Background(), "document.title")
	}
	if fmt.Sprint(got) != want {
		t.Errorf("left: %q\nwant: %q", got, want)
	}
}
