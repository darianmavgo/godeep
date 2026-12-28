package devtools

import (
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
	"github.com/darianmavgo/gomium/web/ws"
)

// TestNetworkOverrides compares what servers get, and pages see, while the tools add
// headers, go past service workers and slow web sockets, with testdata/overrides.txt,
// what Chromium 162 did (see like_test.go for how to ask it again).
func TestNetworkOverrides(t *testing.T) {
	var mu sync.Mutex
	var got []string
	said := make(chan string, 10)
	var far string
	serve := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/say" {
			said <- r.URL.Query().Get("it")
			return
		}
		// When a browser looks for a new service worker isn't what this is about, and
		// Gomium's web sockets don't tell the languages yet.
		if r.URL.Path != "/favicon.ico" && (r.URL.Path != "/sw.js" || strings.HasSuffix(r.Header.Get("Referer"), "/")) {
			if r.URL.Path == "/echo" && r.Header.Get("Accept-Language") != "xx" {
				r.Header.Del("Accept-Language")
			}
			line := r.Method + " " + r.URL.Path
			for _, k := range []string{"X-Extra", "X-Page", "Accept-Language", "Origin", "Referer", "Access-Control-Request-Headers"} {
				if v := r.Header.Values(k); v != nil {
					line += fmt.Sprintf(" %s=%s", k, strings.Join(v, "&"))
				}
			}
			mu.Lock()
			got = append(got, line)
			mu.Unlock()
		}
		if o := r.Header.Get("Origin"); o != "" {
			rw.Header().Set("Access-Control-Allow-Origin", "*")
			rw.Header().Set("Access-Control-Allow-Headers", "*")
		}
		switch r.URL.Path {
		case "/", "/frame", "/next":
			rw.Header().Set("Content-Type", "text/html")
			io.WriteString(rw, `<!doctype html><link rel=icon href="data:,"><title>x</title><body>`)
		case "/redirect":
			http.Redirect(rw, r, "/target", 302)
		case "/worker.js":
			rw.Header().Set("Content-Type", "text/javascript")
			io.WriteString(rw, `fetch("/inworker").then(()=>postMessage(1))`)
		case "/sw.js":
			rw.Header().Set("Content-Type", "text/javascript")
			io.WriteString(rw, `onactivate=e=>e.waitUntil(clients.claim());onfetch=e=>{if(!e.request.url.includes("/say"))e.respondWith(new Response("<title>worker</title>worker",{headers:{"Content-Type":"text/html"}}))}`)
		case "/echo":
			c, b, err := rw.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				io.WriteString(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+ws.ComputeAcceptKey(r.Header.Get("Sec-WebSocket-Key"))+"\r\n\r\n")
				for { // a text frame of a client, below 64 KiB, comes back as it is
					var h [8]byte
					if _, err := io.ReadFull(b, h[:2]); err != nil || h[0] != 0x81 {
						return
					}
					n, mask := int(h[1]&127), h[2:6]
					out := []byte{0x81, byte(n)}
					if n == 126 {
						if _, err := io.ReadFull(b, h[2:4]); err != nil {
							return
						}
						n = int(h[2])<<8 | int(h[3])
						out = append(out, h[2], h[3])
						mask = h[4:8]
					}
					if _, err := io.ReadFull(b, mask); err != nil {
						return
					}
					data := make([]byte, n)
					if _, err := io.ReadFull(b, data); err != nil {
						return
					}
					for i := range data {
						data[i] ^= mask[i&3]
					}
					c.Write(append(out, data...))
				}
			}()
		default:
			io.WriteString(rw, "server")
		}
	})
	s, other := httptest.NewServer(serve), httptest.NewServer(serve)
	defer s.Close()
	defer other.Close()
	far = other.URL
	names := strings.NewReplacer(s.URL, "SITE", far, "FAR", strings.Replace(far, "http:", "ws:", 1), "WSFAR")
	const times = `const ping=(w,n)=>new Promise(r=>{const at=performance.now();w.onmessage=()=>r(performance.now()-at);w.send("y".repeat(n))});
		const open=()=>new Promise(r=>{const at=performance.now();const w=new WebSocket(location.origin.replace("http","ws")+"/echo");w.onopen=()=>r([w,performance.now()-at]);w.onerror=()=>r([null,-1])});`
	ask := func(c asker) string {
		if _, ok := c.(*chromium); ok {
			time.Sleep(2 * time.Second) // for the page to be there
		}
		var b strings.Builder
		step := func(what, script string) string {
			mu.Lock()
			got = nil
			mu.Unlock()
			c.run(`(async()=>{` + times + strings.ReplaceAll(script, "FAR", far) + `})().catch(e=>String(e)).then(v=>new Promise(r=>setTimeout(()=>r(v),50))).then(v=>fetch("/say?it="+encodeURIComponent(v)))`)
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); c.run("0") {
				select {
				case v := <-said:
					mu.Lock()
					defer mu.Unlock()
					slices.Sort(got)
					fmt.Fprintf(&b, "=== %s\n%s\n", what, names.Replace(strings.Join(got, "\n")))
					return v
				default:
				}
			}
			mu.Lock()
			t.Fatal(what, " does not end: ", got)
			return ""
		}
		say := func(v string) { b.WriteString("SAW " + v + "\n") }
		c.do("Network.enable", "")
		c.do("Network.setExtraHTTPHeaders", `{"headers":{"X-Extra":"one","accept-language":"xx"}}`)
		say(step("extra headers", `const t=async(u,o)=>{try{return (await fetch(u,o)).type}catch(e){return String(e)}};
			const l=[await t("/same"),await t("FAR/cross"),await t("FAR/nocors",{mode:"no-cors"}),await t("/redirect"),await t("/own",{headers:{"X-Extra":"page","X-Page":"a"}})];
			await new Promise(r=>{const i=new Image;i.onerror=i.onload=r;i.src="/pic"});
			await new Promise(r=>{const f=document.createElement("iframe");f.onload=r;f.src="/frame";document.body.append(f)});
			await new Promise(r=>{new Worker("/worker.js").onmessage=r});
			await new Promise(r=>{const x=new XMLHttpRequest;x.open("POST","/xhr");x.setRequestHeader("Accept-Language","yy");x.onloadend=r;x.send("a")});
			navigator.sendBeacon("/beacon","a");
			(await open())[0].close();
			return l.join()`))
		c.do("Network.setExtraHTTPHeaders", `{"headers":{}}`)
		say(step("no more", `return (await fetch("/same")).status`))

		say(step("a language of the page's", `return (await fetch("FAR/language",{headers:{"Accept-Language":"de","X-Page":"a"}})).status`))

		say(step("service worker", `const s=navigator.serviceWorker;const c=new Promise(r=>s.oncontrollerchange=r);await s.register("/sw.js");await c;return (await fetch("/a")).text()`))
		frame := `const f=document.createElement("iframe");await new Promise(r=>{f.onload=r;f.src="/frame";document.body.append(f)});return [await (await fetch("/a")).text(),f.contentDocument.title,!!f.contentWindow.navigator.serviceWorker.controller,!!navigator.serviceWorker.controller].join()`
		say(step("with it", frame))
		c.do("Network.setBypassServiceWorker", `{"bypass":true}`)
		say(step("past it", frame))
		c.do("Network.setBypassServiceWorker", `{"bypass":false}`)
		say(step("with it again", frame))

		// Up 1500 bytes in 50 ms and down in 25.
		slow := `{"offline":%v,"latency":300,"downloadThroughput":60000,"uploadThroughput":30000}`
		c.do("Network.emulateNetworkConditions", fmt.Sprintf(slow, false))
		var opened, short, long float64
		t.Log(step("many", `const [w]=await open();const l=[];for(const n of [10,10,10,100,1400,1600,3000,3000,6000,9000])l.push(n+":"+Math.round(await ping(w,n)));return l.join(" ")`))
		v := step("slow socket", `const [w,a]=await open();window.W=w;return [a,Math.min(await ping(w,10),await ping(w,10),await ping(w,10),await ping(w,10)),await ping(w,9000)].join(" ")`)
		if n, _ := fmt.Sscan(v, &opened, &short, &long); n != 3 {
			t.Error(v)
		}
		t.Logf("%T: open %.0f, 10 bytes %.0f, 9000 bytes %.0f ms", c, opened, short, long)
		say(fmt.Sprint(opened >= 299, short >= 1, short < 299, long >= 400))
		c.do("Network.emulateNetworkConditions", fmt.Sprintf(slow, true))
		c.run(times + `window.BACK=0;ping(W,5).then(()=>window.BACK=1);open().then(([w,n])=>setTimeout(()=>window.THEN=[n,BACK],200));0`)
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
			c.run("0")
		}
		c.do("Network.emulateNetworkConditions", `{"offline":false,"latency":0,"downloadThroughput":-1,"uploadThroughput":-1}`)
		say(step("online again", `for(let i=0;i<200&&!window.BACK;i++)await new Promise(r=>setTimeout(r,10));return [THEN,window.BACK,W.readyState].join()`))
		return b.String()
	}
	const file = "testdata/overrides.txt"
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, s.URL+"/"))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := &own{t: t, b: newTab(t, "")}
	o.b.bus = content.NewBroadcastBus()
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
