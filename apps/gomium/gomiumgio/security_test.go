package gomiumgio

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// check is a page that says in its title what it could do.
type check struct {
	name, script, want string
}

// run opens a page at https://app.test/ for each check, with no scripts of its
// own but this: say(value) is the answer, no(f) the name of what f throws, and
// ask(url, init) what a fetch of it gives.
func (s *webSite) run(t *testing.T, checks []check) {
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			s.page("app.test/", `<!doctype html><title>...</title><body><script>
				const say = (v) => { document.title = String(v); };
				const no = (f) => { try { f(); return "allowed"; } catch (e) { return e.name; } };
				const ask = async (url, init) => { try { const r = await fetch(url, init); return r.type + " " + r.status + " " + await r.text(); } catch (e) { return e.name; } };
				const xhr = (url, before = () => {}) => new Promise((done) => { const x = new XMLHttpRequest(); x.open("GET", url); before(x);
					x.onload = () => done("load " + x.status + " " + x.responseText); x.onerror = () => done("error " + x.status + x.responseText); x.send(); });
				(async () => {`+c.script+`})().catch((e) => say(e.name + ": " + e.message));</script>`)
			b := s.open(t, s.profile(), "https://app.test/")
			w := b.win.tab()
			if !b.wait(5*time.Second, func() bool { got := w.title(); return got != "" && got != "..." && !strings.HasPrefix(got, "https:") }) || w.title() != c.want {
				t.Errorf("got %q, want %q", w.title(), c.want)
				if p := w.web.page; p != nil {
					for _, e := range p.Console {
						t.Log(e.Text)
					}
				}
			}
			b.quit()
		})
	}
}

// frame shows html in a frame with the attributes, and says the first message
// from there and the origin it came with.
func frame(attributes, html string) string {
	return `addEventListener("message", (e) => say(e.data + " from " + e.origin)); const f = document.createElement("iframe"); f.srcdoc = ` + "`" + html + "`" + `;
		for (const [k, v] of Object.entries(` + attributes + `)) f.setAttribute(k, v); document.body.append(f);`
}

// What scripts can reach in the documents of frames, through redirects and
// sandboxes too.
func TestSecurityFrames(t *testing.T) {
	s := newWebSite(t)
	s.page("bank.test/", `<!doctype html><p id=secret>12</p><script>try { parent.postMessage("top " + parent.document.title, "*") } catch (e) { parent.postMessage("top refused", "*") }</script>`)
	s.page("app.test/own", `<!doctype html><p id=secret>mine</p>`)
	s.at("app.test/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://bank.test/", http.StatusFound)
	})
	s.at("bank.test/home", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://app.test/own", http.StatusFound)
	})
	load := func(address, sandbox string) string {
		return `const f = document.createElement("iframe"); f.src = "` + address + `"; ` + sandbox + `f.onload = () => setTimeout(() => {
			say([f.contentDocument && f.contentDocument.getElementById("secret").textContent, no(() => f.contentWindow.document)]); }, 100); document.body.append(f);`
	}
	s.run(t, []check{
		{"own", load("/own", ""), "mine,allowed"},
		{"another site", load("https://bank.test/", ""), ",SecurityError"},
		{"sent to another site", load("/away", ""), ",SecurityError"},
		{"sent back home", load("https://bank.test/home", ""), "mine,allowed"},
		{"own in a sandbox", load("/own", `f.setAttribute("sandbox", "allow-scripts"); `), ",SecurityError"},
		{"the page around it", `addEventListener("message", (e) => say(e.data + " " + e.origin)); const f = document.createElement("iframe"); f.src = "https://bank.test/"; document.body.append(f)`, "top refused https://bank.test"},
		{"sandbox asks", `document.cookie = "a=1"; ` + frame(`{ sandbox: "allow-scripts" }`, `<script>fetch("https://app.test/own").then(() => "read", (e) => e.name).then((r) => parent.postMessage(r, "*"))<\/script>`), "TypeError from null"},
		{"no sandbox asks", frame(`{}`, `<script>fetch("https://app.test/own").then(() => "read", (e) => e.name).then((r) => parent.postMessage(r, "*"))<\/script>`), "read from https://app.test"},
		{"message for another", `const f = document.createElement("iframe"); f.srcdoc = "<script>onmessage = (e) => parent.postMessage(e.data, '*')<\/script>"; f.onload = () => { onmessage = (e) => say(e.data);
			f.contentWindow.postMessage("wrong", "https://bank.test"); f.contentWindow.postMessage("right", location.origin); }; document.body.append(f)`, "right"},
	})
}

// What a page can ask of another site, and read of its answers, is up to that
// site: fetch, XMLHttpRequest and module scripts.
func TestSecurityCORS(t *testing.T) {
	s := newWebSite(t)
	// bank.test says who asked. Its answer allows what the address says.
	s.at("bank.test", func(w http.ResponseWriter, r *http.Request) {
		h, q := w.Header(), r.URL.Query()
		for k, name := range map[string]string{"origin": "Access-Control-Allow-Origin", "creds": "Access-Control-Allow-Credentials", "methods": "Access-Control-Allow-Methods",
			"headers": "Access-Control-Allow-Headers", "expose": "Access-Control-Expose-Headers", "age": "Access-Control-Max-Age", "cache": "Cache-Control"} {
			if v := q.Get(k); v != "" {
				h.Set(name, v)
			}
		}
		h.Set("X-Balance", "12")
		if r.Method == http.MethodOptions {
			return
		}
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "1", Path: "/", Secure: true, SameSite: http.SameSiteNoneMode})
		case "/go":
			http.Redirect(w, r, q.Get("to"), http.StatusTemporaryRedirect)
			return
		case "/m.js":
			h.Set("Content-Type", "text/javascript")
			_, _ = io.WriteString(w, `export const secret = 1; globalThis.ran = "ran";`)
			return
		}
		h.Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, strings.TrimSpace("secret "+r.Header.Get("Cookie")+" "+r.Header.Get("Origin")))
	})
	s.at("app.test/go", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Query().Get("to"), http.StatusFound)
	})
	s.at("app.test/own", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "mine", Value: "1"})
		w.Header().Set("X-Own", "yes")
		_, _ = io.WriteString(w, "own "+r.Header.Get("Origin"))
	})
	const login = `await fetch("https://bank.test/login", { mode: "no-cors", credentials: "include" }); `
	s.run(t, []check{
		{"no permission", login + `say(await ask("https://bank.test/", { credentials: "include" }))`, "TypeError"},
		{"XHR without permission", login + `say(await xhr("https://bank.test/", (x) => { x.withCredentials = true; }))`, "error 0"},
		{"any origin", login + `say(await ask("https://bank.test/?origin=*"))`, "cors 200 secret https://app.test"},
		{"any origin with cookies", login + `say(await ask("https://bank.test/?origin=*&creds=true", { credentials: "include" }))`, "TypeError"},
		{"this origin with cookies", login + `say(await ask("https://bank.test/?origin=https://app.test&creds=true", { credentials: "include" }))`, "cors 200 secret sid=1 https://app.test"},
		{"this origin, cookies not allowed", login + `say(await ask("https://bank.test/?origin=https://app.test", { credentials: "include" }))`, "TypeError"},
		{"another origin", `say(await ask("https://bank.test/?origin=https://other.test"))`, "TypeError"},
		{"two origins", `say(await ask("https://bank.test/?origin=https://app.test,https://other.test"))`, "TypeError"},
		{"XHR with cookies", login + `say(await xhr("https://bank.test/?origin=https://app.test&creds=true", (x) => { x.withCredentials = true; }))`, "load 200 secret sid=1 https://app.test"},
		{"XHR without cookies", login + `say(await xhr("https://bank.test/?origin=*"))`, "load 200 secret https://app.test"},
		{"opaque", login + `const r = await fetch("https://bank.test/", { mode: "no-cors", credentials: "include" }); say([r.type, r.status, r.ok, r.url, await r.text(), [...r.headers].length])`, "opaque,0,false,,,0"},
		{"same-origin mode", `say(await ask("https://bank.test/?origin=*", { mode: "same-origin" }))`, "TypeError"},
		{"headers", `const r = await fetch("https://bank.test/?origin=*"); say([r.headers.get("x-balance"), r.headers.get("content-type")])`, ",text/plain"},
		{"headers told", `const r = await fetch("https://bank.test/?origin=*&expose=x-balance"); say(r.headers.get("x-balance"))`, "12"},
		{"headers all told", `const r = await fetch("https://bank.test/?origin=*&expose=*"); say(r.headers.get("x-balance"))`, "12"},
		{"own headers", `const r = await fetch("/own"); say([r.type, r.headers.get("x-own"), r.headers.get("set-cookie"), await r.text()])`, "basic,yes,,own"},
		{"own POST", `say(await ask("/own", { method: "POST" }))`, "basic 200 own https://app.test"},
		{"PUT refused", `say(await ask("https://bank.test/put1?origin=*", { method: "PUT" }))`, "TypeError"},
		{"PUT allowed", `say(await ask("https://bank.test/put2?origin=*&methods=PUT", { method: "PUT" }))`, "cors 200 secret https://app.test"},
		{"JSON refused", `say(await ask("https://bank.test/json1?origin=*", { method: "POST", body: "{}", headers: { "Content-Type": "application/json" } }))`, "TypeError"},
		{"JSON allowed", `say(await ask("https://bank.test/json2?origin=*&headers=content-type", { method: "POST", body: "{}", headers: { "Content-Type": "application/json" } }))`, "cors 200 secret https://app.test"},
		{"header refused", `say(await ask("https://bank.test/?origin=*&headers=x-other", { headers: { "X-Mine": "1" } }))`, "TypeError"},
		{"header by star", `say(await ask("https://bank.test/?origin=*&headers=*", { headers: { "X-Mine": "1" } }))`, "cors 200 secret https://app.test"},
		{"authorization by star", `say(await ask("https://bank.test/?origin=*&headers=*", { headers: { "Authorization": "x" } }))`, "TypeError"},
		{"permission kept", `for (let i = 0; i < 3; i++) await ask("https://bank.test/kept?origin=*&methods=PUT&age=60", { method: "PUT" }); say("done")`, "done"},
		{"redirect out", login + `say(await ask("/go?to=" + encodeURIComponent("https://bank.test/")))`, "TypeError"},
		{"redirect out, allowed", login + `say(await ask("/go?to=" + encodeURIComponent("https://bank.test/?origin=*")))`, "cors 200 secret https://app.test"},
		{"redirect not allowed to be seen", `say(await ask("https://bank.test/go?to=" + encodeURIComponent("https://bank.test/?origin=*")))`, "TypeError"},
		{"redirect to a third", `say(await ask("https://bank.test/go?origin=*&to=" + encodeURIComponent("https://www.bank.test/?origin=null")))`, "TypeError"},
		{"redirect back home", `say(await ask("https://bank.test/go?origin=*&to=" + encodeURIComponent("https://app.test/own")))`, "TypeError"},
		{"redirect refused", `say(await ask("/go?to=/own", { redirect: "error" }))`, "TypeError"},
		{"redirect by hand", `const r = await fetch("/go?to=/own", { redirect: "manual" }); say([r.type, r.status, r.headers.get("location")])`, "opaqueredirect,0,"},
		{"base elsewhere", login + `document.head.insertAdjacentHTML("beforeend", '<base href="https://bank.test/">'); say([await ask("/", { credentials: "include" }), location.origin, document.cookie])`, "TypeError,https://app.test,"},
		{"kept answer", `await ask("https://bank.test/a.css?origin=https://app.test&cache=max-age=60"); say(await ask("https://bank.test/a.css?origin=https://app.test&cache=max-age=60"))`, "cors 200 secret https://app.test"},
		{"kept opaque answer", `await ask("https://bank.test/b.css?cache=max-age=60", { mode: "no-cors" }); say(await ask("https://bank.test/b.css?cache=max-age=60"))`, "TypeError"},
		{"module refused", `const m = document.createElement("script"); m.type = "module"; m.src = "https://bank.test/m.js"; m.onload = () => say("loaded"); m.onerror = () => say("refused " + globalThis.ran); document.body.append(m)`, "refused undefined"},
		{"module allowed", `const m = document.createElement("script"); m.type = "module"; m.src = "https://bank.test/m.js?origin=*"; m.onload = () => say(ran); m.onerror = () => say("refused"); document.body.append(m)`, "ran"},
		{"import refused", `try { const m = await import("https://bank.test/m.js"); say(m.secret); } catch (e) { say(e.name); }`, "TypeError"},
		{"script without asking", `const m = document.createElement("script"); m.src = "https://bank.test/go?to=/m.js"; m.onload = () => say("loaded"); m.onerror = () => say("failed"); document.body.append(m)`, "loaded"},
		{"script that asks", `const m = document.createElement("script"); m.crossOrigin = ""; m.src = "https://bank.test/m.js"; m.onload = () => say("loaded"); m.onerror = () => say("refused"); document.body.append(m)`, "refused"},
		{"browser's own headers", `say(await ask("https://bank.test/?origin=*", { headers: { Cookie: "sid=2", Origin: "https://bank.test", Host: "x", "Sec-Fetch-Site": "none" } }))`, "cors 200 secret https://app.test"},
		{"files", `say([await ask("file:///C:/Windows/win.ini"), await ask("file:///etc/hosts", { mode: "no-cors" })])`, "TypeError,TypeError"},
		{"address of another site", `say(no(() => history.pushState(null, "", "https://bank.test/")))`, "SecurityError"},
	})
	if got := s.asked("PUT https://bank.test/put1"); len(got) != 0 {
		t.Errorf("sent without permission: %v", got)
	}
	if got := s.asked("POST https://bank.test/json1"); len(got) != 0 {
		t.Errorf("sent without permission: %v", got)
	}
	if n := len(s.asked("OPTIONS https://bank.test/kept")); n != 1 {
		t.Errorf("asked for permission %d times, not once", n)
	}
	for _, r := range s.asked("OPTIONS ") {
		if !strings.HasSuffix(r, "[]") {
			t.Errorf("a preflight request with cookies: %s", r)
		}
	}
}
