package gomiumgio

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What a site's Content-Security-Policy keeps out of its own pages: each page
// says in its title what ran and what was refused.
func TestSecurityPolicy(t *testing.T) {
	s := newWebSite(t)
	s.at("app.test/say.js", script(`
		window.did = [];
		const say = (v) => { did.push(String(v)); };
		const no = (f) => { try { f(); return "allowed"; } catch (e) { return e.name; } };
		addEventListener("securitypolicyviolation", (e) => say((e.disposition === "report" ? "saw " : "no ") + e.effectiveDirective + " " + e.blockedURI.replace("https://", "")));
		addEventListener("load", () => setTimeout(() => { document.title = did.sort().join("; ") || "nothing"; }, 400));`))
	s.at("app.test/ok.js", script(`say("own file")`))
	s.at("cdn.test/lib.js", script(`say("cdn file")`))
	s.at("cdn.test/loader.js", script(`const e = document.createElement("script"); e.src = "https://other.test/more.js"; document.head.append(e);`))
	s.at("other.test/more.js", script(`say("other file")`))
	s.at("app.test/away.js", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://other.test/more.js", http.StatusFound)
	})
	s.at("app.test/m.mjs", script(`import "https://cdn.test/dep.mjs"; say("module");`))
	s.at("cdn.test/dep.mjs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		script(`say("dep")`)(w, r)
	})
	s.at("api.test", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write([]byte("data"))
	})
	s.at("cdn.test/a.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		_, _ = w.Write([]byte("p { width: 77px }"))
	})
	s.page("cdn.test/frame", `<script>parent.postMessage("frame ran", "*")</script>`)
	const (
		hello  = `<script>say("inline")</script>`
		listen = `<script src=/ok2.js></script>`
		pixel  = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"
	)
	s.at("app.test/ok2.js", script(`
		addEventListener("message", (e) => say(e.data));
		addEventListener("load", () => { const p = document.querySelector("p"); if (p) say("width " + getComputedStyle(p).width); });`))
	s.at("app.test/eval.js", script(`
		say("eval " + no(() => eval("1")) + " " + no(() => new Function("return 1")));
		setTimeout("say('timer text')", 0);`))
	s.at("app.test/ask.js", script(`
		fetch("https://api.test/").then((r) => r.text()).then(say, (e) => say(e.name));
		const x = new XMLHttpRequest(); x.open("GET", "https://api.test/x"); x.onload = () => say("xhr"); x.onerror = () => say("xhr error"); x.send();`))
	s.at("app.test/live.js", script(`
		const s = new WebSocket("wss://api.test/s"); s.onopen = () => say("socket open"); s.onclose = (e) => say("socket closed " + e.code);
		const v = new EventSource("https://api.test/e"); v.onopen = () => say("event open"); v.onerror = () => say("event error " + v.readyState);`))
	s.at("app.test/press.js", script(`
		addEventListener("load", () => { document.getElementById("b").click(); document.getElementById("a").click(); });`))
	s.at("app.test/write.js", script(`document.write("<script>say('written')<\/script>"); const e = document.createElement("script"); e.text = "say('made')"; document.head.append(e);`))
	s.at("app.test/base.js", script(`say(new URL(document.baseURI).host + " " + new URL(document.links[0].href).host)`))
	s.at("app.test/make-frame.js", script(`const f = document.createElement("iframe"); f.srcdoc = "<script>parent.postMessage('srcdoc ran', '*')<\/script>"; document.body.append(f);`))
	const work = `let r; try { eval("1"); r = "allowed" } catch (e) { r = e.name } postMessage("work eval: " + r)`
	s.at("app.test/work.js", script(work))
	s.at("app.test/strict.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "script-src 'self'")
		script(work)(w, r)
	})
	worker := func(from string) string {
		return `<script nonce=n1>const work = ` + strconv.Quote(work) + `; const w = new Worker(` + from + `); w.onmessage = (e) => say(e.data); w.onerror = () => say("worker error")</script>`
	}
	for _, c := range []struct{ name, policy, markup, want string }{
		{"no policy", "", hello + `<script src=https://cdn.test/lib.js></script>`, "cdn file; inline"},
		{"inline", "script-src 'self'", hello, "no script-src-elem inline"},
		{"inline allowed", "script-src 'self' 'unsafe-inline'", hello, "inline"},
		{"nonce", "script-src 'self' 'nonce-n1'", hello + `<script nonce=n1>say("with nonce")</script>`, "no script-src-elem inline; with nonce"},
		{"hash", "script-src 'self' 'sha256-" + sha256Of(`say("inline")`) + "'", hello + `<script>say("inline" )</script>`, "inline; no script-src-elem inline"},
		{"another site", "script-src 'self'", `<script src=https://cdn.test/lib.js></script><script src=/ok.js></script>`, "no script-src-elem cdn.test/lib.js; own file"},
		{"redirect", "script-src 'self'", `<script src=/away.js></script>`, "no script-src-elem app.test/away.js"},
		{"trust passed on", "script-src 'nonce-n1' 'strict-dynamic'", `<script nonce=n1 src=https://cdn.test/loader.js></script><script src=/ok.js></script>`, "no script-src-elem app.test/ok.js; other file"},
		{"trust passed on to text", "script-src 'nonce-n1' 'strict-dynamic'", `<script nonce=n1>const e = document.createElement("script"); e.textContent = "say('made')"; document.head.append(e)</script><script>say("not trusted")</script>`, "made; no script-src-elem inline"},
		{"old address of a picture", "img-src https://cdn.test", `<img src=http://cdn.test/dot.png><img src=http://other.test/dot.png>`, "no img-src other.test/dot.png"},
		{"trust not passed on", "script-src 'nonce-n1'", `<script nonce=n1 src=https://cdn.test/loader.js></script>`, "no script-src-elem other.test/more.js"},
		{"module", "script-src 'self'", `<script type=module src=/m.mjs></script>`, "no script-src-elem cdn.test/dep.mjs"},
		{"module allowed", "script-src 'self' cdn.test", `<script type=module src=/m.mjs></script>`, "dep; module"},
		{"written and made", "script-src 'self'", `<script src=/write.js></script>`, "no script-src-elem inline; no script-src-elem inline"},
		{"eval", "script-src 'self'", `<script src=/eval.js></script>`, "eval EvalError EvalError; no script-src eval; no script-src eval; no script-src eval"},
		{"eval allowed", "script-src 'self' 'unsafe-eval'", `<script src=/eval.js></script>`, "eval allowed allowed; timer text"},
		{"handlers", "script-src 'self'", `<button id=b onclick="say('pressed')">b</button><a id=a href="javascript:say('address')">a</a><script src=/press.js></script>`, "no script-src-attr inline; no script-src-elem inline"},
		{"handlers allowed", "script-src 'self' 'unsafe-inline'", `<button id=b onclick="say('pressed')">b</button><a id=a href="javascript:say('address')">a</a><script src=/press.js></script>`, "address; pressed"},
		{"requests", "connect-src 'self'", `<script src=/ask.js></script>`, "TypeError; no connect-src api.test/; no connect-src api.test/x; xhr error"},
		{"requests allowed", "connect-src https://api.test", `<script src=/ask.js></script>`, "data; xhr"},
		{"live connections", "connect-src 'self'", `<script src=/live.js></script>`, "event error 2; no connect-src api.test/e; no connect-src wss://api.test/s; socket closed 1006"},
		{"style element", "style-src 'self'", `<style>p { width: 55px }</style><p style="display:block">x</p><script src=/ok2.js></script>`, "no style-src-attr inline; no style-src-elem inline; width 884px"},
		{"style allowed", "style-src 'unsafe-inline'", `<style>p { width: 55px }</style><p>x</p><script src=/ok2.js></script>`, "width 55px"},
		{"style file", "style-src 'self'", `<link rel=stylesheet href=https://cdn.test/a.css><p>x</p><script src=/ok2.js></script>`, "no style-src-elem cdn.test/a.css; width 884px"},
		{"style file allowed", "style-src cdn.test", `<link rel=stylesheet href=https://cdn.test/a.css><p>x</p><script src=/ok2.js></script>`, "width 77px"},
		{"picture", "img-src 'self'", `<img src="` + pixel + `">`, "no img-src data"},
		{"frame", "frame-src 'self'", listen + `<iframe src=https://cdn.test/frame></iframe>`, "no frame-src cdn.test"},
		{"frame allowed", "frame-src cdn.test; script-src 'self'", listen + `<iframe src=https://cdn.test/frame></iframe>`, "frame ran"},
		{"frame of its own", "script-src 'self'", `<body>` + listen + `<script src=/make-frame.js></script>`, "nothing"},
		{"base", "base-uri 'none'", `<base href=https://cdn.test/><a href=x>x</a><script src=https://app.test/base.js></script>`, "app.test app.test; no base-uri cdn.test/"},
		{"in the page", "", `<script>say("before")</script><meta http-equiv=Content-Security-Policy content="script-src 'self'">` + hello, "before; no script-src-elem inline"},
		{"only reported", "?script-src 'self'", hello, "inline; saw script-src-elem inline"},
		{"worker", "worker-src 'none'", worker(`"/work.js"`), "no worker-src app.test/work.js; worker error"},
		{"worker allowed", "script-src 'self' 'nonce-n1'", worker(`"/work.js"`), "work eval: allowed"},
		{"worker with rules of its own", "", worker(`"/strict.js"`), "work eval: EvalError"},
		{"worker made by the page", "script-src 'nonce-n1'; worker-src blob:", worker(`URL.createObjectURL(new Blob([work]))`), "work eval: EvalError"},
		{"worker gets another script", "script-src 'self' 'nonce-n1' 'unsafe-eval'; worker-src blob:", worker(`URL.createObjectURL(new Blob(['try { importScripts("https://cdn.test/lib.js"); postMessage("got it") } catch (e) { postMessage(e.name) }']))`), "NetworkError"},
		{"module not run nor its files got", "script-src 'self'", `<script type=module>import "https://cdn.test/dep.mjs"; say("module")</script>`, "no script-src-elem inline"},
		{"two policies", "script-src 'self' 'unsafe-inline', script-src 'self'", hello, "no script-src-elem inline"},
	} {
		t.Run(c.name, func(t *testing.T) {
			name, policy := "Content-Security-Policy", c.policy
			if strings.HasPrefix(policy, "?") {
				name, policy = name+"-Report-Only", policy[1:]
			}
			first := `<script nonce=n1 src=https://app.test/say.js></script>`
			s.page("app.test/", `<!doctype html><head><title>...</title>`+first+c.markup, name, policy)
			b := s.open(t, s.profile(), "https://app.test/")
			defer b.quit()
			w := b.win.tab()
			if !b.wait(6*time.Second, func() bool { got := w.title(); return got != "" && got != "..." && !strings.HasPrefix(got, "https:") }) || w.title() != c.want {
				t.Errorf("got  %q\nwant %q", w.title(), c.want)
				if p := w.web.page; p != nil {
					for _, e := range p.Console {
						t.Log(e.Text)
					}
				}
			}
		})
	}
}

// Forms go only where the policy lets them.
func TestSecurityPolicyForms(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", `<!doctype html><title>form</title><form method=post action=https://evil.test/take><input id=pw name=pw><button id=go>Go</button></form>`,
		"Content-Security-Policy", "form-action 'self'")
	s.page("evil.test/take", `<!doctype html><title>taken</title>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("form")
	b.write("pw", "secret")
	b.click("go")
	b.wait(time.Second, func() bool { return b.win.tab().title() == "taken" })
	if got := s.asked("POST"); len(got) > 0 {
		t.Errorf("sent %v", got)
	}
}

// The rules of an answer are for the site's page, and not for the way in which
// the browser shows a file.
func TestSecurityPolicyOfFiles(t *testing.T) {
	s := newWebSite(t)
	s.at("app.test/data.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		_, _ = w.Write([]byte(`{"a": 1}`))
	})
	b := s.open(t, s.profile(), "https://app.test/data.json")
	w := b.win.tab()
	if !b.wait(5*time.Second, func() bool { return !w.loading && w.web.page != nil }) {
		t.Fatal("nothing shown")
	}
	for _, e := range w.web.page.Console {
		t.Errorf("refused: %s", e.Text)
	}
}

// A page in Shift_JIS keeps its letters and its rules, and so does one in a
// frame.
func TestSecurityPolicyAndCharset(t *testing.T) {
	s := newWebSite(t)
	const word = "\x93\xfa\x96\x7b" // 日本
	s.at("app.test/say.js", script(`
		addEventListener("message", (e) => { document.title = document.querySelector("p").textContent + " " + (window.ran || "refused") + ", frame " + e.data; });
		if (parent !== window) addEventListener("load", () => parent.postMessage(document.querySelector("p").textContent + " " + (window.ran || "refused"), "*"));`))
	for path, frame := range map[string]string{"/": `<iframe src=/inner></iframe>`, "/inner": ""} {
		s.page("app.test"+path, `<!doctype html><title>...</title><p>`+word+`</p><script>window.ran = "ran"</script><script src=/say.js></script>`+frame,
			"Content-Type", "text/html; charset=shift_jis", "Content-Security-Policy", "script-src 'self'")
	}
	s.open(t, s.profile(), "https://app.test/").title("日本 refused, frame 日本 refused")
}

// form-action is asked about the address that the form is sent to in the end:
// that of the button, with the entries in the page's encoding.
func TestSecurityPolicyFormAddress(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", "<!doctype html><title>form</title><form action=https://evil.test/take><input name=z value=\"\x93\xfa\"><input name=a value=1>"+
		`<button id=evil>evil</button><button id=good formaction=https://good.test/take?old=1 name=go value=1>good</button></form>`,
		"Content-Type", "text/html; charset=shift_jis", "Content-Security-Policy", "form-action https://good.test/take")
	s.page("evil.test/take", `<!doctype html><title>evil</title>`)
	s.page("good.test/take", `<!doctype html><title>good</title>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("form")
	b.click("evil")
	b.wait(time.Second, func() bool { return b.win.tab().title() == "evil" })
	b.click("good")
	b.title("good")
	if got := s.asked("GET https://evil.test"); len(got) > 0 {
		t.Errorf("sent %v", got)
	}
	if got := s.asked("GET https://good.test/take"); len(got) != 1 || !strings.Contains(got[0], "/take?z=%93%FA&a=1&go=1") {
		t.Errorf("sent %v", got)
	}
}

// While a page is shown with a script still to come, what its policies refuse
// hasn't run, and one in the page counts from where it stands.
func TestSecurityPolicyWhileLoading(t *testing.T) {
	s := newWebSite(t)
	release := make(chan struct{})
	s.at("app.test/slow.js", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		script(`document.title = "end " + did.join()`)(w, r)
	})
	s.at("app.test/more.js", script(`did.push("file")`))
	s.page("app.test/", `<!doctype html><title>...</title><script>window.did = ["before"]; document.title = "now " + did.join()</script>
		<meta http-equiv=Content-Security-Policy content="script-src 'self'">
		<script>did.push("inline"); document.title = "now " + did.join()</script><p onclick="0">shown</p><script src=/more.js></script><script src=/slow.js></script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	w := b.win.tab()
	if !b.wait(5*time.Second, func() bool { return w.live && w.web.page != nil }) {
		t.Fatal("the page waits for its script")
	}
	b.wait(300*time.Millisecond, func() bool { return w.title() != "..." })
	if got := w.title(); got != "now before" || !w.loading {
		t.Errorf("while loading: %q", got)
	}
	close(release)
	b.title("end before,file")
}
