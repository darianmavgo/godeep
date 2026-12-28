package devtools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestIssuesInFrames: the issues of a page with frames are those that Chromium 162
// has, but for their order.
func TestIssuesInFrames(t *testing.T) {
	page := func(policy, text string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if policy != "" {
				w.Header().Set("Content-Security-Policy", policy)
			}
			_, _ = io.WriteString(w, text)
		}
	}
	far := httptest.NewServer(http.NotFoundHandler())
	defer far.Close()
	mux := http.NewServeMux()
	mux.Handle("/", page("", `<!doctype html><title>Around</title><iframe src=/policy></iframe><iframe src=/old></iframe><iframe src=/half></iframe>
<iframe src=/cors></iframe><iframe srcdoc="<p>none"></iframe><iframe></iframe><iframe src=/deep></iframe><iframe src=/forms></iframe>`))
	mux.Handle("/policy", page("img-src 'none'; script-src 'self'; style-src 'self'", `<!doctype html><img src=/x.png><script>1</script><p style="color:red" onclick="1">p`))
	mux.Handle("/old", page("", `<p>old`))
	mux.Handle("/half", page("", `<!doctype html public "-//W3C//DTD XHTML 1.0 Transitional//EN"><p>half`))
	mux.Handle("/cors", page("", `<!doctype html><script>function ask() { return fetch("`+far.URL+`/data").catch(() => {}) }</script>`))
	mux.Handle("/deep", page("", `<!doctype html><iframe src=/policy?in></iframe><iframe src=/old?in></iframe>`))
	mux.Handle("/forms", page("", `<!doctype html><form><input autocomplete=""><label>one</label></form>`))
	s := httptest.NewServer(mux)
	defer s.Close()
	issuesLike(t, "issues.txt", s.URL+"/", "frames[3].ask()", "", strings.NewReplacer(s.URL, "SITE", far.URL, "FAR"))
}

// TestCookieIssues: the same for cookies that are held back, refused or odd.
func TestCookieIssues(t *testing.T) {
	var other string
	mux := http.NewServeMux()
	set := func(w http.ResponseWriter, l ...string) {
		for _, c := range l {
			w.Header().Add("Set-Cookie", c)
		}
	}
	all := []string{"none=1; SameSite=None", "good=1; SameSite=None; Secure", "lax=1; SameSite=Lax", "strict=1; SameSite=Strict; Path=/", "plain=1", "odd=1; SameSite=Lax; Secure",
		"long=1; Path=/" + strings.Repeat("x", 1100), "wide=1; Domain=example.com", "__Host-a=1", "part=1; Partitioned; SameSite=None; Secure"}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		set(w, all...)
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><title>Cookies</title><iframe src="`+other+`/frame"></iframe><script>
document.cookie = "s1=1; SameSite=None"; document.cookie = "s2=1; SameSite=Strict"; document.cookie = "s3=1; SameSite=None; Secure"; document.cookie;
async function ask() {
	await fetch("/here");
	await fetch("`+other+`/there/set", {credentials: "include"});
	await fetch("`+other+`/there/again", {credentials: "include"});
	await fetch("`+other+`/there/without");
}</script>`)
	})
	mux.HandleFunc("/frame", func(w http.ResponseWriter, r *http.Request) {
		set(w, "framed=1", "framenone=1; SameSite=None")
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><script>document.cookie = "f1=1"; document.cookie = "f2=1; SameSite=None"; document.cookie = "f3=1; SameSite=None; Secure"; document.cookie</script>`)
	})
	mux.HandleFunc("/favicon.ico", http.NotFound)
	mux.HandleFunc("/next", func(w http.ResponseWriter, r *http.Request) {
		set(w, "nextnone=1; SameSite=None", "nextplain=1")
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<!doctype html><script>document.cookie = "n1=1; SameSite=None"</script>`)
	})
	mux.HandleFunc("/here", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/there/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		if r.URL.Path == "/there/set" {
			set(w, all...)
		}
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	other = strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
	issuesLike(t, "cookieissues.txt", s.URL+"/", "ask()", s.URL+"/next", strings.NewReplacer(s.URL, "SITE", other, "OTHER"))
}

// issuesLike has the page at address run script, and compares the issues of it.
func issuesLike(t *testing.T, file, address, script, next string, names *strings.Replacer) {
	ask := func(c asker) string {
		got := c.do("Network.enable", "") // without it Chromium doesn't tell of CORS
		got = append(got, c.do("Audits.enable", "")...)
		if filepath.Base(file) == "sheetissues.txt" {
			c.do("DOM.enable", "")
			got = append(got, c.do("CSS.enable", "")...)
		}
		got = append(got, c.run("var asked = "+script)...)
		if o, ok := c.(*own); ok {
			got = append(got, o.over("asked")...)
		} else {
			got = append(got, c.do("Runtime.evaluate", `{"expression":"asked","awaitPromise":true}`)...)
		}
		got = append(got, c.do("Audits.checkFormsIssues", "")...)
		if next != "" {
			got = append(got, c.do("Page.navigate", `{"url":"`+next+`"}`)...)
			got = append(got, c.run("0")...)
			got = append(got, c.run("0")...)
			if o, ok := c.(*own); ok {
				o.loaded()
			}
		}
		got = append(got, c.run("0")...)
		var l []string
		frames, frameUses := map[any]bool{}, map[string]int{}
		for _, m := range got {
			var v struct {
				Method string
				Params struct {
					Issue struct {
						Code    string
						Details map[string]map[string]any
					}
				}
			}
			if err := json.Unmarshal([]byte(m), &v); err != nil {
				t.Fatal(err)
			}
			if v.Method != "Audits.issueAdded" {
				continue
			}
			for kind, d := range v.Params.Issue.Details {
				if at, _ := d["sourceCodeLocation"].(map[string]any); kind == "performanceIssueDetails" && at["url"] != address {
					continue // Chromium has the frames of other sites tell that to a client of their own
				}
				if id := d["frameId"]; id != nil && v.Params.Issue.Code == "QuirksModeIssue" {
					if frames[id] {
						t.Error("two frames of one name")
					}
					frames[id] = true
				}
				for k, v := range d {
					switch k {
					case "frameId", "loaderId", "documentNodeId", "violatingNodeId":
						d[k] = "some"
					case "nodeId":
						l := c.do("DOM.describeNode", fmt.Sprintf(`{"backendNodeId":%.0f}`, v))
						_, id, _ := strings.Cut(l[len(l)-1], `"id","`)
						d[k], _, _ = strings.Cut(id, `"`)
					case "affectedFrame", "parentFrame", "blockedFrame":
						v := v.(map[string]any)
						frameUses[fmt.Sprint(v["frameId"])]++
					case "request", "failedRequestInfo":
						if v := v.(map[string]any); v["requestId"] != nil {
							v["requestId"] = "some"
						}
					case "sourceCodeLocation":
						if at, ok := v.(map[string]any); ok {
							delete(at, "scriptId")
							if d["violatedDirective"] == "img-src" { // Chromium goes on with the text until it asks for the picture
								delete(at, "columnNumber")
							}
						}
					}
				}
				b, _ := json.Marshal(d)
				l = append(l, fmt.Sprintf("%s %s %s", v.Params.Issue.Code, kind, names.Replace(string(b))))
			}
		}
		var most string // the page's own
		for id, n := range frameUses {
			if n > frameUses[most] {
				most = id
			}
		}
		for i := range l {
			for id := range frameUses {
				l[i] = strings.ReplaceAll(l[i], `"frameId":"`+id+`"`, map[bool]string{true: `"frameId":"main"`, false: `"frameId":"inner"`}[id == most])
			}
		}
		slices.Sort(l)
		return strings.Join(slices.Compact(l), "\n") + "\n" // the form's come twice there
	}
	file = filepath.Join("testdata", file)
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, address))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ask(stays(newOwn(t, address))), strings.ReplaceAll(string(want), "\r\n", "\n"); got != want {
		t.Errorf("--- got\n%s--- want\n%s", got, want)
	}
}

// stays has the client stay with the tab when it goes to another page.
func stays(o *own) *own {
	o.b.shown = o.s.Shows
	o.loaded()
	return o
}

// over waits until the promise in the variable name is settled.
func (o *own) over(name string) []string {
	got := o.run(name + `.finally(() => { ` + name + ` = "over" })`)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		o.b.tick()
		if s, _, _ := o.b.page.Runtime.EvalText(name, "test"); s == "over" {
			return append(got, o.run("0")...)
		}
	}
	o.t.Fatal("the script never ends")
	return nil
}

// loaded waits until the page and its frames are there, however busy the computer is.
func (o *own) loaded() {
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		o.b.tick()
		if err := o.b.page.EnsureJS(); err != nil {
			o.t.Fatal(err)
		}
		if s, _, _ := o.b.page.Runtime.EvalText("document.readyState", "test"); s == "complete" {
			return
		}
	}
	o.t.Fatal("the page never loads")
}

// TestBlockedIssues: the same for answers that a policy keeps from the page, and for
// style sheets that don't load.
func TestBlockedIssues(t *testing.T) {
	var other string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Has("corp") {
			w.Header().Set("Cross-Origin-Resource-Policy", q.Get("corp"))
		}
		if r.URL.Query().Has("coep") {
			w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
		}
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
			_, _ = io.WriteString(w, `<!doctype html><title>Blocked</title>
<link rel=stylesheet href="/missing.css">
<link rel=stylesheet href="`+other+`/far.css"><link rel=stylesheet href="/imports.css">
<style>@import "/missing2.css";
</style>
<img src="`+other+`/1.svg"><img src="`+other+`/2.svg?corp=same-origin"><img src="`+other+`/3.svg?corp=same-site"><img src="`+other+`/4.svg?corp=cross-origin">
<iframe src="`+other+`/plain"></iframe><iframe src="`+other+`/closed?coep"></iframe><iframe src="/inner?coep"></iframe>
<script>async function ask() { for (const u of ["/data", "/data?corp=same-origin", "/data?corp=cross-origin"]) await fetch("`+other+`" + u, {mode: "no-cors"}).catch(() => {});
	await new Promise(done => { const l = document.createElement("link"); l.rel = "stylesheet"; l.href = "/missing3.css"; l.onerror = done; document.head.append(l) }) }</script>`)
		case "/inner":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><link rel=stylesheet href=/missing4.css><img src="`+other+`/5.svg">`)
		case "/plain", "/closed":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html>x`)
		case "/imports.css", "/far.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, `@import "missing5.css";`)
		case "/data":
		default:
			if !strings.HasSuffix(r.URL.Path, ".svg") {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`)
		}
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	other = strings.Replace(s.URL, "127.0.0.1", "localhost", 1)
	issuesLike(t, "blockedissues.txt", s.URL+"/", "ask()", "", strings.NewReplacer(s.URL, "SITE", other, "OTHER"))
}

// TestDeprecationIssues: the same for what a page should no longer use.
func TestDeprecationIssues(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/in" {
			_, _ = io.WriteString(w, `<!doctype html><script>onunload = () => {}; document.createEvent("KeyboardEvents")</script>`)
			return
		}
		_, _ = io.WriteString(w, `<!doctype html><title>Old</title><style>input { appearance: slider-vertical } img { overflow: visible }</style>
<input type=range><img><picture><source src=x><img></picture><svg><use href="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' id='a'/>#a"/></svg><video></video>
<iframe src=/in></iframe>
<script>
function ask() {
	const v = document.querySelector("video"), l = chrome.loadTimes ? chrome.loadTimes() : {};
	for (const f of [
		() => webkitCancelAnimationFrame(webkitRequestAnimationFrame(() => {})),
		() => document.createEvent("TransitionEvent"),
		() => new Intl.v8BreakIterator("en"),
		() => document.createRange().expand("word"),
		() => { const x = new XMLHttpRequest(); x.open("GET", "/x", false); x.send() },
		() => new XSLTProcessor(),
		() => l.connectionInfo, () => l.firstPaintTime, () => l.wasNpnNegotiated,
		() => v.webkitSupportsFullscreen, () => v.webkitDisplayingFullscreen, () => v.webkitEnterFullscreen(), () => v.webkitEnterFullScreen(), () => v.webkitExitFullscreen(), () => v.webkitExitFullScreen(),
		() => addEventListener("unload", () => {}),
		() => navigator.webkitTemporaryStorage, () => navigator.webkitPersistentStorage.queryUsageAndQuota(() => {}),
		() => createImageBitmap(new ImageData(1, 1), {imageOrientation: "none"}),
		() => { const i = new Image; i.src = location.href.replace("//", "//me:secret@") + "x.png" },
		() => speechSynthesis.speak(new SpeechSynthesisUtterance("")),
		() => new RTCPeerConnection({rtcpMuxPolicy: "negotiate"}),
		() => navigator.credentials.create({digital: {requests: [{protocol: "openid4vci", data: {}}, {protocol: "unknown", data: {}}]}}).catch(() => {}),
	]) try { f() } catch (e) {}
	return new Promise(done => setTimeout(done, 200));
}
</script>`)
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	issuesLike(t, "deprecations.txt", s.URL+"/", "ask()", "", strings.NewReplacer(s.URL, "SITE", strings.Replace(s.URL, "//", "//me:secret@", 1), "NAMED"))
}
