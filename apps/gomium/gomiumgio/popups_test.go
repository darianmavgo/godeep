package gomiumgio

import (
	"errors"
	"image"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/fetch"
)

// tabs waits until the window has n of them.
func (b *browser) tabs(n int) {
	b.t.Helper()
	if !b.wait(10*time.Second, func() bool { return b.win.Tabs() == n }) {
		b.t.Fatalf("%d tabs, want %d", b.win.Tabs(), n)
	}
}

// never watches the window for a while, for what should not come.
func (b *browser) never(what string, bad func() bool) {
	b.t.Helper()
	if b.wait(400*time.Millisecond, bad) {
		b.t.Fatal(what)
	}
}

const wide = `<!doctype html><style>button,a,iframe{display:block;width:300px;height:30px;margin:5px}</style>`

// Only what the user has just done opens a window, and one only.
func TestSecurityPopupBlocked(t *testing.T) {
	s := newWebSite(t)
	s.page("bank.test/", `<!doctype html><title>Other</title>`)
	s.page("app.test/", wide+`<title>App</title><button id=two>two</button><button id=late>late</button><button id=soon>soon</button><button id=follow>follow</button>
		<a id=link href="https://bank.test/" target=_blank>link</a><script>
		const at = "https://bank.test/";
		document.title = "App " + open(at);
		two.onclick = () => { const a = open(at), b = open(at); document.title = [a !== null, b !== null]; };
		soon.onclick = () => setTimeout(() => { document.title = "soon " + (open(at) !== null); }, 300);
		follow.onclick = () => setTimeout(() => link.click(), 50);
		late.onclick = () => { const wait = setInterval(() => { if (navigator.userActivation.isActive) return; clearInterval(wait); document.title = "late " + open(at) + navigator.userActivation.hasBeenActive; }, 100); };
	</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("App null")
	b.never("a pop-up without a click", func() bool { return b.win.Tabs() > 1 })
	press := func(r image.Rectangle) {
		t.Helper()
		b.frame()
		b.r.click(float32(r.Min.X+r.Dx()/2), float32(r.Min.Y+r.Dy()/2)+float32(stripH))
		b.frame()
		b.frame()
	}
	signs := &b.win.tab().blocked
	if len(signs.asks) != 1 || signs.asks[0].URL != "https://bank.test/" || signs.at[1].Empty() {
		t.Fatalf("the window has %v", signs.asks)
	}
	// The user can still have it.
	press(signs.at[1])
	press(signs.buttons["link0"])
	b.tabs(2)
	b.title("Other")
	if b.win.tab().seat.Opener() != nil {
		t.Error("it knows who opened it")
	}
	b.win.closeTab(1)

	b.click("two")
	b.tabs(2)
	b.title("Other")
	b.never("two windows for a click", func() bool { return b.win.Tabs() > 2 })
	b.win.closeTab(1)
	b.title("true,false")
	b.click("soon")
	b.tabs(2)
	b.win.closeTab(1)
	b.title("soon true")
	b.click("follow")
	b.tabs(2)
	b.win.closeTab(1)
	b.click("late")
	b.title("late nulltrue")
	b.never("a pop-up long after a click", func() bool { return b.win.Tabs() > 1 })
}

// What two windows can do to each other.
func TestSecurityPopupReach(t *testing.T) {
	const tell = `<script>addEventListener("message", (e) => { if (e.data === "who") e.source.postMessage({ me: location.host, opener: String(!!window.opener), from: e.origin, same: e.source === window.opener }, e.origin); });</script>`
	for _, c := range []struct{ name, open, then, want string }{
		{"another site", `open("https://bank.test/", "w")`, `
			say(no(() => w.document), no(() => w.location.href), no(() => w.name), no(() => { w.x = 1; }), w.closed, w.length, w.window === w, no(() => w.location.reload()))`,
			"SecurityError,SecurityError,SecurityError,SecurityError,false,0,true,SecurityError"},
		{"own site", `open("/other", "w")`, `say(w.location.href, w.location.pathname, no(() => w.document), w.closed)`, "https://app.test/other,/other,allowed,false"},
		{"talk", `open("https://bank.test/", "w")`, `
			onmessage = (e) => say(e.origin, e.source === w, JSON.stringify(e.data)); w.postMessage("who", "https://wrong.example"); w.postMessage("who", "https://bank.test/x")`,
			`https://bank.test,true,{"me":"bank.test","opener":"true","from":"https://app.test","same":true}`},
		{"wrong target", `open("https://bank.test/", "w")`, `say(no(() => w.postMessage("x", "nonsense")), no(() => w.postMessage("x")))`, "SyntaxError,allowed"},
		{"same name", `open("https://bank.test/", "w")`, `say(open("", "w") === w, open("https://bank.test/", "w") === w)`, "true,true"},
		{"noopener", `open("https://bank.test/", "w", "noopener")`, `say(w)`, "null"},
		{"noreferrer", `open("https://bank.test/", "w", "width=300,noreferrer")`, `say(w)`, "null"},
		{"noopener off", `open("https://bank.test/", "w", "noopener=0")`, `say(w !== null)`, "true"},
		{"isolated", `open("https://bank.test/isolated", "w")`, `say(w.closed)`, "true"},
		{"closed", `open("https://bank.test/", "w")`, `w.close(); say(w.closed, no(() => w.postMessage("x", "*")))`, "true,allowed"},
		{"bad address", `(() => { try { return open("https://["); } catch (e) { return e.name; } })()`, `say(w)`, "SyntaxError"},
		{"script address", `open("javascript:opener.document.title='bad'", "w")`, `say(w.location.href)`, "about:blank"},
		{"browser's pages", `open("chrome://history", "w")`, `say(w)`, "null"},
		{"files", `open("file:///C:/Windows/win.ini", "w")`, `say(w)`, "null"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newWebSite(t)
			s.page("bank.test/", `<!doctype html><title>Other</title>`+tell)
			s.at("bank.test/isolated", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte(`<!doctype html><title>Isolated</title><script>document.title += " " + opener</script>`))
			})
			s.page("app.test/other", `<!doctype html><title>Own</title>`)
			s.page("app.test/", wide+`<title>App</title><button id=go>go</button><script>
				let w; const say = (...a) => { document.title = "said " + a.map(String).join(); };
				const no = (f) => { try { f(); return "allowed"; } catch (e) { return e.name; } };
				go.onclick = () => { w = `+c.open+`; setTimeout(() => { `+c.then+` }, 1500); };</script>`)
			b := s.open(t, s.profile(), "https://app.test/")
			b.title("App")
			b.click("go")
			app := b.win.tabs[0]
			if !b.wait(12*time.Second, func() bool { return strings.HasPrefix(app.title(), "said ") }) {
				t.Fatalf("the page says nothing: %q", app.title())
			}
			if got := app.title(); got != "said "+c.want {
				t.Errorf("got %q, want %q", got, "said "+c.want)
			}
			if c.name == "isolated" {
				b.title("Isolated null")
			}
		})
	}
}

// Links and forms with a target, a frame that opens a window, and one that may
// not.
func TestSecurityPopupTargets(t *testing.T) {
	s := newWebSite(t)
	s.page("bank.test/", `<!doctype html><script>document.title = "Other " + (window.opener !== null)</script>`)
	s.at("bank.test/form", func(w http.ResponseWriter, r *http.Request) {
		sendHTML(w, `<title>Form %s %s</title>`, r.Method, r.FormValue("a"))
	})
	s.page("bank.test/frame", `<!doctype html><style>button{width:290px;height:25px}</style><body style="margin:0"><button onclick='window.w = window.open("https://bank.test/tell")'>go</button><script>
		onmessage = (e) => { if (e.source === window.w) parent.postMessage("frame heard " + e.data, "*"); };</script>`)
	s.page("bank.test/tell", `<!doctype html><title>Tell</title><script>opener.postMessage("hello", "https://bank.test"); close();</script>`)
	s.page("app.test/", wide+`<title>App</title>
		<a id=blank href="https://bank.test/" target=_blank>1</a><a id=opener href="https://bank.test/" target=_blank rel=opener>2</a><a id=named href="https://bank.test/" target=x>3</a>
		<form action="https://bank.test/form" method=post target=_blank><input type=hidden name=a value=7><button id=post>4</button></form>
		<form action="https://bank.test/form" target=_blank><input type=hidden name=a value=8><button id=get>5</button></form>
		<iframe id=frame src="https://bank.test/frame" style="border:0"></iframe>
		<iframe id=sealed src="https://bank.test/frame" style="border:0" sandbox="allow-scripts allow-same-origin"></iframe>
		<script>onmessage = (e) => { document.title = e.data; };</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("App")
	for _, c := range [][2]string{{"blank", "Other false"}, {"opener", "Other true"}, {"named", "Other true"}, {"post", "Form POST 7"}, {"get", "Form GET 8"}} {
		b.click(c[0])
		b.tabs(2)
		b.title(c[1])
		b.win.closeTab(1)
		b.title("App")
	}
	b.click("sealed")
	b.never("a pop-up out of a sandbox", func() bool { return b.win.Tabs() > 1 })
	b.click("frame")
	b.title("frame heard hello")
	b.tabs(1)
}

// A page keeps its sessionStorage in its tab: through other pages and a reload,
// with a copy for the window it opens, and not for other tabs.
func TestSignInKeepsSessionStorage(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/", wide+`<button id=go>go</button><button id=pop>pop</button><script>
		const had = sessionStorage.n || "none"; document.title = "n " + had;
		if (had === "none") sessionStorage.n = 1;
		go.onclick = () => { location.href = "https://bank.test/"; }; pop.onclick = () => { open("/"); };</script>`)
	s.page("bank.test/", wide+`<title>Bank</title><button id=back>back</button><script>if (sessionStorage.n) document.title = "leaked"; back.onclick = () => { location.href = "https://app.test/"; };</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("n none")
	b.click("go")
	b.title("Bank")
	b.click("back")
	b.title("n 1")
	b.click("pop")
	b.tabs(2)
	b.title("n 1")
	b.win.openTab("https://app.test/", true)
	b.title("n none")
}

// A page that writes into its empty window, and one that is closed and leaves
// the tabs as they were.
func TestSecurityPopupWritten(t *testing.T) {
	s := newWebSite(t)
	s.page("app.test/done", `<!doctype html><title>Done</title>`)
	s.page("app.test/", wide+`<title>App</title><button id=go>go</button><script>
		go.onclick = () => { const w = open("", "w"); w.document.write("<title>Please wait</title><p>" + location.host); w.document.close();
			setTimeout(() => { w.location = "/done"; const wait = setInterval(() => { if (w.location.pathname === "/done") { clearInterval(wait); w.close(); document.title = "closed " + w.closed; } }, 100); }, 1000); };</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.win.openTab("https://app.test/done", false)
	b.title("App")
	was := slices.Clone(b.win.tabs)
	b.click("go")
	b.title("Please wait")
	b.title("closed true")
	b.tabs(2)
	if !slices.Equal(was, b.win.tabs) || b.win.cur != 0 {
		t.Errorf("tab %d is shown", b.win.cur)
	}
}

// A page knows when its tab is behind another, and has no animation frames
// there; so do its frames.
func TestPageBehindKnows(t *testing.T) {
	s := newWebSite(t)
	const note = `<script>let frames = 0; const step = () => { frames++; requestAnimationFrame(step); }; step();
		window.log = [document.visibilityState]; document.addEventListener("visibilitychange", (e) => log.push(document.visibilityState + document.hidden + document.hasFocus() + frames));
		let bubbled = 0; addEventListener("visibilitychange", () => bubbled++);</script>`
	s.page("app.test/in", `<!doctype html>`+note)
	s.page("app.test/", `<!doctype html><title>App</title><iframe id=f src="/in"></iframe>`+note)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("App")
	read := func(i int, expr string) string {
		w := b.win.tabs[i]
		if w.WebPage() == nil {
			return ""
		}
		v, _ := w.web.page.EvalConsole(expr)
		return strings.Trim(v, "\"")
	}
	if !b.wait(5*time.Second, func() bool {
		return read(0, "frames > 3 && f.contentWindow.log.length === 1 && log.join()") == "visible"
	}) {
		t.Fatalf("shown, the page has %s", read(0, "log.join()"))
	}
	b.win.openTab("https://app.test/", true)
	if !b.wait(5*time.Second, func() bool {
		return read(0, "log.length + ' ' + f.contentWindow.log.length + ' ' + bubbled") == "2 2 1"
	}) {
		t.Fatalf("behind, the page has %s", read(0, "log.join()"))
	}
	if got := read(0, "log[1]"); !strings.HasPrefix(got, "hiddentruefalse") {
		t.Errorf("behind, the page has %s", got)
	}
	was := read(0, "frames")
	b.never("animation frames behind another tab", func() bool { return read(0, "frames") != was })
	b.win.selectTab(0)
	if !b.wait(5*time.Second, func() bool {
		return strings.HasPrefix(read(0, "log[2] || ''"), "visiblefalsetrue") && read(0, "frames") != was
	}) {
		t.Errorf("shown again, the page has %s", read(0, "log.join()"))
	}
	b.win.openTab("https://app.test/", false)
	at := b.win.cur + 1
	if !b.wait(5*time.Second, func() bool { return read(at, "String(window.log && log[0])") == "hidden" }) {
		t.Errorf("a tab opened behind has %s", read(at, "log.join()"))
	}
}

// An isolated tab shares memory with a window of its own site that is isolated
// too, and knows nothing of others. What a sandboxed frame opens can't be a page
// that isolates itself.
func TestIsolatedPopups(t *testing.T) {
	s := newWebSite(t)
	at := func(where, coop, markup string) {
		s.at(where, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cross-Origin-Opener-Policy", coop)
			w.Header().Set("Cross-Origin-Embedder-Policy", "require-corp")
			w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(markup))
		})
	}
	at("app.test/", "same-origin", wide+`<title>App</title><button id=own>1</button><button id=plain>2</button><script>
		const v = self.crossOriginIsolated ? new Int32Array(new SharedArrayBuffer(8)) : null;
		own.onclick = () => { window.open("/own", "a"); }; onmessage = (e) => { if (e.data === "ready") e.source.postMessage(v, "*"); else document.title = "said " + e.data + " " + v[0]; };
		plain.onclick = () => { const w = window.open("https://app.test/plain", "b"); setTimeout(() => { document.title = "closed " + w.closed; }, 1500); };</script>`)
	at("app.test/own", "same-origin", `<!doctype html><title>Own</title><script>
		onmessage = (e) => { Atomics.store(e.data, 0, 5); opener.postMessage(self.crossOriginIsolated, "*"); }; opener.postMessage("ready", "*");</script>`)
	s.page("app.test/plain", `<!doctype html><script>document.title = "Plain " + window.opener + " " + self.crossOriginIsolated + " " + typeof SharedArrayBuffer</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("App")
	b.click("own")
	b.wait(12*time.Second, func() bool { return strings.HasPrefix(b.win.tabs[0].title(), "said ") })
	if got := b.win.tabs[0].title(); got != "said true 5" {
		t.Errorf("the window of the same site: %q", got)
	}
	b.win.closeTab(1)
	b.click("plain")
	b.title("Plain null false undefined")
	if b.wait(12*time.Second, func() bool { return b.win.tabs[0].title() == "closed true" }); b.win.tabs[0].title() != "closed true" {
		t.Errorf("the page that opened it sees %q", b.win.tabs[0].title())
	}
	b.win.closeTab(1)

	const opens = `<!doctype html><style>button{width:290px;height:25px}</style><body style="margin:0"><button onclick='window.open("https://app.test/own")'>go</button>`
	s.page("bank.test/frame", opens)
	s.page("app.test/frames", wide+`<title>Loading</title><script>onload = () => { document.title = "Frames"; };</script>
		<iframe id=bound src="https://bank.test/frame" style="border:0" sandbox="allow-scripts allow-same-origin allow-popups"></iframe>
		<iframe id=free src="https://bank.test/frame" style="border:0" sandbox="allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox"></iframe>`)
	b.win.tab().navigate("https://app.test/frames", true)
	b.title("Frames") // both frames are there: an empty one, as in Chromium, takes no click
	b.click("free")
	b.title("Own")
	b.win.closeTab(1)
	b.title("Frames")
	b.click("bound")
	b.tabs(2)
	w := b.win.tabs[1]
	b.wait(12*time.Second, func() bool { return w.err != nil })
	if blocked := (*fetch.BlockedError)(nil); !errors.As(w.err, &blocked) || blocked.Reason != fetch.SandboxedOpener {
		t.Errorf("the window that a sandboxed frame opened shows %q with %v", w.title(), w.err)
	}
}
