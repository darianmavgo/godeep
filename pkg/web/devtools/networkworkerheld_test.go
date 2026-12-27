package devtools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"godeep/pkg/web/content"
	"godeep/pkg/web/cookies"
)

// TestNetworkWorkerRules compares what blocked addresses, more headers, being offline
// and the Fetch domain do to a page that a service worker answers for with
// testdata/workerrules.txt, what they did in Chromium 162.
func TestNetworkWorkerRules(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/page":
			rw.Header().Set("Content-Type", "text/html")
			io.WriteString(rw, `<!doctype html><link rel=icon href="data:,"><body>x`)
		case "/sw.js":
			rw.Header().Set("Content-Type", "text/javascript")
			io.WriteString(rw, `oninstall=e=>skipWaiting();onactivate=e=>e.waitUntil(clients.claim());
onfetch=e=>{const p=new URL(e.request.url).pathname;
if(p==="/made"||p==="/page")e.respondWith(new Response("made "+e.request.headers.get("x-mine"),{headers:{"Content-Type":"text/html"}}));
if(p==="/through")e.respondWith(fetch(e.request));
if(p==="/moved")e.respondWith(Response.redirect("/made"))}`)
		case "/lead":
			http.Redirect(rw, r, "/plainer?"+r.URL.RawQuery, http.StatusFound)
		default:
			rw.Header().Set("Cache-Control", "max-age=1000")
			io.WriteString(rw, "server "+r.Header.Get("X-Mine")+" "+r.Header.Get("Cache-Control"))
		}
	}))
	defer s.Close()
	said := regexp.MustCompile(`"value":"is (.*?)"`)
	ask := func(c asker) string {
		var b strings.Builder
		seen := map[string]string{}
		var take func(l []string)
		take = func(l []string) {
			for _, m := range l {
				var e struct {
					Method string
					Params struct {
						RequestID, ErrorText, BlockedReason, ResourceType string
						ResponseStatusCode                                int
						Request                                           struct{ URL string }
					}
				}
				if json.Unmarshal([]byte(m), &e) != nil {
					continue
				}
				p := e.Params
				switch e.Method {
				case "Network.requestWillBeSent":
					seen[p.RequestID] = strings.TrimPrefix(p.Request.URL, s.URL)
				case "Network.loadingFailed":
					fmt.Fprintf(&b, "  %s failed %s %s\n", seen[p.RequestID], p.ErrorText, p.BlockedReason)
				case "Fetch.requestPaused":
					if u := strings.TrimPrefix(p.Request.URL, s.URL); u != "/favicon.ico" {
						fmt.Fprintf(&b, "  held %s %s %d\n", u, p.ResourceType, p.ResponseStatusCode)
					}
					take(c.do("Fetch.continueRequest", `{"requestId":"`+p.RequestID+`"}`))
				}
			}
		}
		value := func(js string) string {
			q, _ := json.Marshal(map[string]string{"expression": "'is '+(" + js + ")"})
			l := c.do("Runtime.evaluate", string(q))
			take(l)
			if m := said.FindStringSubmatch(strings.Join(l, "")); m != nil {
				return m[1]
			}
			return ""
		}
		until := func(js string) string {
			for range 100 {
				if v := value(js); v != "" {
					return v
				}
				time.Sleep(20 * time.Millisecond)
				take(c.run("0"))
			}
			t.Fatal("never ", js, " but ", value("location.href+document.readyState"), " after\n", b.String())
			return ""
		}
		until("document.body&&navigator.serviceWorker?1:''")
		take(c.run(`navigator.serviceWorker.register("/sw.js");0`))
		until("navigator.serviceWorker.controller?1:''")
		c.do("Network.enable", "")
		show := func(what string) {
			fmt.Fprintf(&b, "=== %s\n", what)
			for _, p := range []string{"/made", "/through", "/moved", "/plain", "/lead"} {
				take(c.run(`document.title="";fetch("` + p + `?` + strings.ReplaceAll(what, " ", "") + `").then(r=>r.text()).then(x=>document.title=x,e=>document.title=e.name);0`))
				v := until("document.title")
				take(c.run("0"))
				fmt.Fprintf(&b, "%s: %s\n", p, v)
			}
		}
		show("nothing")
		c.do("Network.setBlockedURLs", `{"urls":["*made*","*through*","*plain*"]}`)
		show("blocked")
		c.do("Network.setBlockedURLs", `{"urls":[]}`)
		c.do("Network.setExtraHTTPHeaders", `{"headers":{"X-Mine":"more"}}`)
		show("headers")
		c.do("Network.setExtraHTTPHeaders", `{"headers":{}}`)
		c.do("Network.setCacheDisabled", `{"cacheDisabled":true}`)
		show("no cache")
		c.do("Network.setCacheDisabled", `{"cacheDisabled":false}`)
		c.do("Network.emulateNetworkConditions", `{"offline":true,"latency":0,"downloadThroughput":-1,"uploadThroughput":-1}`)
		show("offline")
		c.do("Network.emulateNetworkConditions", `{"offline":false,"latency":0,"downloadThroughput":-1,"uploadThroughput":-1}`)
		c.do("Fetch.enable", `{"patterns":[{"requestStage":"Request"},{"requestStage":"Response"}]}`)
		show("held")
		fmt.Fprint(&b, "=== page held\n")
		take(c.do("Page.navigate", `{"url":"`+s.URL+`/page"}`))
		until("location.pathname=='/page'&&document.body?1:''")
		return regexp.MustCompile(`\?[a-z]+`).ReplaceAllString(b.String(), "")
	}
	const file = "testdata/workerrules.txt"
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
	o.b.shown = o.s.Shows
	defer o.s.Close()
	g, w := strings.Split(ask(o), "=== "), strings.Split(strings.ReplaceAll(string(b), "\r", ""), "=== ")
	for i := range w {
		if i >= len(g) || g[i] != w[i] {
			t.Errorf("--- got\n%s--- in Chromium\n%s", g[min(i, len(g)-1)], w[i])
		}
	}
}
