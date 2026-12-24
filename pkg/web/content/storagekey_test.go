package content

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/fetch"
)

// What a site keeps in its own pages, in a frame of its own, and in frames with
// another site around it: Chromium keeps the last apart, by the site in the
// address bar. The profile is opened three times, and is at first one that has
// only what an origin alone keeps, as before 2026-12-24.
func TestStorageOfFramesIsKeptApart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/sw.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, "1")
		case "/clear":
			w.Header().Set("Clear-Site-Data", `"storage"`)
		case "/around": // frames of frames, inner first
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>-</title><script>onmessage = (e) => { document.title = e.data; if (parent !== self) parent.postMessage(e.data, "*"); };</script><iframe src="`+strings.ReplaceAll(q.Get("in"), "&", "&amp;")+`"></iframe>`)
		case "/doc":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>-</title><script>onmessage = (e) => { document.title = e.data; if (parent !== self) parent.postMessage(e.data, "*"); };</script><iframe srcdoc="<script src=/keep.js?`+strings.ReplaceAll(r.URL.RawQuery, "&", "&amp;")+`></script>"></iframe>`)
		case "/keep.js", "/keep":
			script := `(async () => {
				const put = "` + q.Get("put") + `";
				const open = () => new Promise((yes, no) => { const r = indexedDB.open("d", 1); r.onupgradeneeded = () => r.result.createObjectStore("s"); r.onsuccess = () => yes(r.result); r.onerror = no; });
				const wait = (r) => new Promise((yes, no) => { r.onsuccess = () => yes(r.result); r.onerror = no; });
				const db = await open(), files = await navigator.storage.getDirectory();
				if ("` + q.Get("clear") + `") await fetch("/clear");
				if (put) {
					localStorage.k = put;
					await wait(db.transaction("s", "readwrite").objectStore("s").put(put, "k"));
					await (await caches.open("c")).put("/x", new Response(put));
					const f = await (await files.getFileHandle("f", { create: true })).createWritable();
					await f.write(put); await f.close();
					await navigator.serviceWorker.register("/sw.js", { scope: "/" + put + "/" });
				}
				const hit = await caches.match("/x");
				let file; try { file = await (await (await files.getFileHandle("f")).getFile()).text(); } catch {}
				let idb; try { idb = await wait(db.transaction("s").objectStore("s").get("k")); } catch {}
				db.close();
				const all = [localStorage.k, idb, hit && await hit.text(), file, (await navigator.serviceWorker.getRegistrations()).map((r) => new URL(r.scope).pathname.replaceAll("/", "")).join() || undefined];
				const said = new Set(all).size === 1 ? "all " + all[0] : all.join();
				if (parent !== self) parent.postMessage(said, "*"); else document.title = said;
			})().catch((e) => { const m = "failed " + e; if (parent !== self) parent.postMessage(m, "*"); else document.title = m; });`
			if r.URL.Path == "/keep.js" {
				w.Header().Set("Content-Type", "text/javascript")
			} else {
				w.Header().Set("Content-Type", "text/html")
				script = "<!doctype html><title>-</title><script>" + script + "</script>"
			}
			_, _ = io.WriteString(w, script)
		}
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	at := func(site, rest string) string { return "http://" + site + ".localhost:" + port + rest }
	in := func(top, inner string) string {
		return at(top, "/around?in="+strings.NewReplacer("?", "%3F", "&", "%26", "%", "%25").Replace(inner))
	}

	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := st.WebStorageSet(t.Context(), "http://old.localhost:"+port, "k", "older"); err != nil {
		t.Fatal(err)
	}
	visit := func(bus *BroadcastBus, address string) string {
		f := fetch.New()
		f.Client, f.Dial = nil, func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
		}
		bus.ClearsFor(f, st)
		p, err := LoadWithOptions(t.Context(), address, Options{Fetcher: f, Store: st, Broadcast: bus, WallClock: true})
		if err != nil {
			t.Fatal(address, err)
		}
		defer p.Close()
		got := "-"
		for end := time.Now().Add(10 * time.Second); got == "-" && time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
			p.Tick()
			title, _ := p.EvalV8(t.Context(), "document.title")
			got = fmt.Sprint(title)
		}
		return got
	}
	for profile, visits := range [][]struct{ name, url, want string }{
		{
			{"what an older version kept", at("old", "/keep"), "older,,,,"},
			{"nor is that in a frame of another site", in("two", at("old", "/keep")), "all undefined"},
			{"its own page", at("one", "/keep?put=own"), "all own"},
			{"a frame of its own", in("one", at("one", "/keep")), "all own"},
			{"a frame at another host of its site", in("www.one", at("one", "/keep")), "all own"},
			{"a srcdoc frame", at("one", "/doc"), "all own"},
			{"in another site", in("two", at("one", "/keep")), "all undefined"},
			{"and what it keeps there", in("two", at("one", "/keep?put=two")), "all two"},
			{"in a third", in("three", at("one", "/keep")), "all undefined"},
			{"own page again", at("one", "/keep"), "all own"},
			{"another site between", in("one", in("two", at("one", "/keep"))), "all undefined"},
			{"a srcdoc frame there", in("two", at("one", "/doc")), "all two"},
		},
		{
			{"later: own page", at("one", "/keep"), "all own"},
			{"later: in another site", in("two", at("one", "/keep")), "all two"},
			{"later: in a third", in("three", at("one", "/keep")), "all undefined"},
			{"later: the older", at("old", "/keep"), "older,,,,"},
			{"deleted in another site", in("two", at("one", "/keep?clear=1")), "all undefined"},
			{"not of its own page", at("one", "/keep"), "all own"},
		},
		{
			{"last: own page", at("one", "/keep"), "all own"},
			{"last: in another site", in("two", at("one", "/keep")), "all undefined"},
		},
	} {
		bus := NewBroadcastBus()
		for _, v := range visits {
			if got := visit(bus, v.url); got != v.want {
				t.Errorf("profile %d, %s: %q, want %q", profile, v.name, got, v.want)
			}
		}
		bus.Close()
	}
	// An older godeep finds its own where it looks for it.
	if v, _, err := st.WebStorageGet(t.Context(), "http://one.localhost:"+port, "k"); v != "own" || err != nil {
		t.Errorf("by origin alone: %q, %v", v, err)
	}

	// "Delete browsing data" finds what frames keep, in the profile of a browser that has just started.
	for name, since := range map[string]time.Time{"the last hour": time.Now().Add(-time.Hour), "all time": {}} {
		bus := NewBroadcastBus()
		if got := visit(bus, in("two", at("one", "/keep?put=two"))); got != "all two" {
			t.Errorf("%s, before: %q", name, got)
		}
		bus.Close()
		bus = NewBroadcastBus()
		if err := bus.Forget(t.Context(), st, since); err != nil {
			t.Error(name, err)
		}
		if got := visit(bus, in("two", at("one", "/keep"))); got != "all undefined" {
			t.Errorf("%s: left is %q", name, got)
		}
		bus.Close()
		bus = NewBroadcastBus()
		if got := visit(bus, in("two", at("one", "/keep"))); got != "all undefined" {
			t.Errorf("%s, after a restart: left is %q", name, got)
		}
		bus.Close()
	}
}
