package devtools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
)

// TestNetworkWorkers compares what the Network panel is told of requests that a service
// worker sees with testdata/workers.txt, what Chromium 162 told.
func TestNetworkWorkers(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/page":
			rw.Header().Set("Content-Type", "text/html")
			io.WriteString(rw, `<!doctype html><link rel=icon href="data:,"><body>x`)
		case "/sw.js":
			rw.Header().Set("Content-Type", "text/javascript")
			io.WriteString(rw, `oninstall=e=>e.waitUntil(caches.open("kept").then(c=>c.add("/kept")).then(()=>skipWaiting()));
onactivate=e=>e.waitUntil(clients.claim());
onfetch=e=>{const p=new URL(e.request.url).pathname;
if(p==="/made"||p==="/page")e.respondWith(new Response("made",{status:201,statusText:"Made",headers:{"X-By":"worker","Content-Type":"text/html"}}));
if(p==="/through")e.respondWith(fetch(e.request));
if(p==="/kept")e.respondWith(caches.match("/kept"));
if(p==="/wrong")e.respondWith(Response.error());
if(p==="/none")e.respondWith(new Response(null,{status:204}));
if(p==="/moved")e.respondWith(Response.redirect("/made"));
if(p==="/pic.png")e.respondWith(new Response("",{headers:{"Content-Type":"image/png"}}))}`)
		default:
			rw.Header().Set("Content-Type", "text/plain")
			io.WriteString(rw, "server")
		}
	}))
	defer s.Close()
	ask := func(c asker) string {
		wait := func(got []string) []string {
			for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); {
				got = append(got, c.run("0")...)
			}
			return got
		}
		until := func(what string) {
			for range 40 {
				if l := c.do("Runtime.evaluate", `{"expression":"'is '+(`+what+`?'there':'not')"}`); strings.Contains(strings.Join(l, ""), "is there") {
					return
				}
				wait(nil)
			}
			t.Fatal("never ", what)
		}
		until("document.body&&navigator.serviceWorker")
		wait(c.run(`navigator.serviceWorker.register("/sw.js");0`))
		until("navigator.serviceWorker.controller")
		c.do("Network.enable", "")
		var b strings.Builder
		show := func(what string, got []string) {
			fmt.Fprintf(&b, "=== %s\n", what)
			paths, order := map[string]string{}, []string{}
			lines := map[string][]string{}
			for _, m := range got {
				var e struct {
					Method string
					Params map[string]any
				}
				if json.Unmarshal([]byte(m), &e) != nil || !strings.HasPrefix(e.Method, "Network.") {
					continue
				}
				p := e.Params
				id := fmt.Sprint(p["requestId"])
				if r, ok := p["request"].(map[string]any); ok && paths[id] == "" {
					paths[id] = strings.TrimPrefix(fmt.Sprint(r["url"]), s.URL)
					order = append(order, id)
				}
				if e.Method == "Network.dataReceived" && p["dataLength"] == 0.0 {
					continue // Gomium tells of the bytes on the wire at the end
				}
				line := strings.TrimPrefix(e.Method, "Network.")
				tell := func(from map[string]any, names ...string) {
					for _, k := range names {
						if v, ok := from[k]; ok {
							line += fmt.Sprintf(" %s=%v", k, v)
						}
					}
				}
				tell(p, "type", "hasExtraInfo", "redirectHasExtraInfo", "dataLength", "errorText", "canceled", "blockedReason")
				if e.Method != "Network.dataReceived" {
					tell(p, "encodedDataLength")
				}
				if q, ok := p["request"].(map[string]any); ok {
					line += "\n    request"
					tell(q, "method", "initialPriority", "referrerPolicy", "mixedContentType", "isSameSite")
					h, _ := q["headers"].(map[string]any)
					var had []string
					for k, v := range h {
						if strings.HasPrefix(k, "sec-ch-ua") || k == "User-Agent" {
							v = v != ""
						}
						had = append(had, fmt.Sprintf("%s: %v", k, v))
					}
					slices.Sort(had)
					line += fmt.Sprintf(" headers=%v", had)
				}
				for _, k := range []string{"response", "redirectResponse"} {
					r, ok := p[k].(map[string]any)
					if !ok {
						continue
					}
					line += "\n    " + k
					tell(r, "status", "statusText", "mimeType", "charset", "connectionReused", "fromDiskCache", "fromServiceWorker", "serviceWorkerResponseSource",
						"cacheStorageCacheName", "fromPrefetchCache", "encodedDataLength", "protocol", "securityState", "remoteIPAddress", "alternateProtocolUsage")
					line += fmt.Sprintf(" port=%v connection=%v responseTime=%v", r["remotePort"] != nil, r["connectionId"] != 0.0, r["responseTime"] != nil)
					h, _ := r["headers"].(map[string]any)
					delete(h, "Date")
					line += fmt.Sprintf(" headers=%v", h)
					if w, ok := r["timing"].(map[string]any); ok {
						var had []string
						for k, v := range w {
							n, _ := v.(float64)
							if k == "requestTime" {
								continue
							}
							if n != -1 {
								had = append(had, k)
							}
						}
						slices.Sort(had)
						line += fmt.Sprintf(" timing=%v", had)
						at := func(k string) float64 { n, _ := w[k].(float64); return n }
						line += fmt.Sprint(" ", at("workerFetchStart") <= at("workerRespondWithSettled"), at("workerRespondWithSettled") <= at("receiveHeadersEnd"))
					} else {
						line += " no timing"
					}
				}
				lines[id] = append(lines[id], line)
			}
			for _, id := range order {
				if paths[id] == "/favicon.ico" {
					continue // which the browser asks for, not the page
				}
				fmt.Fprintf(&b, "%s\n  %s\n", paths[id], strings.Join(lines[id], "\n  "))
			}
		}
		for _, p := range []string{"made", "through", "kept", "wrong", "none", "moved", "plain"} {
			show(p, wait(c.run(`fetch("/`+p+`").then(r=>r.text(),()=>0);0`)))
		}
		show("picture", wait(c.run(`new Image().src="/pic.png";0`)))
		show("page", wait(c.do("Page.navigate", `{"url":"`+s.URL+`/page"}`)))
		return strings.ReplaceAll(b.String(), s.URL, "SITE")
	}
	const file = "testdata/workers.txt"
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, path, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := &own{t: t, b: newTab(t, "")}
	o.b.bus, o.b.workers = content.NewBroadcastBus(), true
	var running sync.WaitGroup
	o.b.bus.Outlive(t.Context(), func(fn func(context.Context)) { running.Go(func() { fn(t.Context()) }) })
	defer running.Wait()
	defer o.b.bus.Close()
	o.b.fetcher.SetCookieJar(cookies.NewCookieJar())
	o.b.Navigate(s.URL + "/")
	o.s = NewSession(o.b, func(m []byte) { o.got = append(o.got, string(m)) })
	defer o.s.Close()
	g, w := strings.Split(ask(o), "=== "), strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ")
	for i := range w {
		if i >= len(g) || g[i] != w[i] {
			t.Errorf("--- got\n%s--- in Chromium\n%s", g[min(i, len(g)-1)], w[i])
		}
	}
}
