package content

import (
	"context"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"godeep/pkg/web/fetch"
)

func TestPageInteractClickFormAndJS(t *testing.T) {
	var postBody, postCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>App</title><style>
				body { margin: 0; font-family: sans-serif; }
				a, button, input { display: block; width: 200px; height: 30px; margin: 4px 0; }
			</style></head><body>
				<h1 id="top">Welcome</h1>
				<a id="nav" href="/next">Go Next</a>
				<a id="jump" href="#footer">Jump</a>
				<button id="btn" type="button">Count</button>
				<div id="out">0</div>
				<form id="f" method="POST" action="/submit">
					<input id="q" name="query" type="text" placeholder="Search">
					<input id="agree" name="agree" type="checkbox">
					<input id="r1" name="choice" type="radio" value="a" checked>
					<input id="r2" name="choice" type="radio" value="b">
					<button id="go" type="submit">Send</button>
				</form>
				<div style="height:600px"></div>
				<h2 id="footer">Footer</h2>
				<script>
					let n = 0;
					document.getElementById("btn").addEventListener("click", () => {
						n++;
						document.getElementById("out").textContent = String(n);
					});
					document.getElementById("q").addEventListener("input", (e) => {
						document.title = "Typed: " + e.target.getAttribute("value");
					});
				</script>
			</body></html>`)
		case "/submit":
			postCT = r.Header.Get("Content-Type")
			b, _ := io.ReadAll(r.Body)
			postBody = string(b)
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>Submitted</title><h1>Done</h1><p>`+postBody+`</p>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	f := fetch.New()
	p, err := LoadWithOptions(ctx, srv.URL+"/", Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 400, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// Render Retina viewport slice (scale=2).
	buf := image.NewNRGBA(image.Rect(0, 0, 1600, 800))
	ew, eh := p.RenderViewport(buf, 2, nil)
	if ew <= 0 || eh < 600 {
		t.Fatalf("unexpected extent: %.1fx%.1f", ew, eh)
	}

	center := func(id string) (float64, float64) {
		t.Helper()
		n := p.Doc.ByID(id)
		if n == nil {
			t.Fatalf("missing #%s", id)
		}
		x, y, w, h, ok := p.Rect(n)
		if !ok || w <= 0 || h <= 0 {
			t.Fatalf("no rect for #%s: %v %v %v %v %v", id, x, y, w, h, ok)
		}
		return x + w/2, y + h/2
	}

	// Hover checks.
	nx, ny := center("nav")
	href, cur := p.HoverInfo(nx, ny)
	if href != srv.URL+"/next" || cur != "pointer" {
		t.Errorf("hover nav: href=%q cur=%q", href, cur)
	}
	qx, qy := center("q")
	_, cur = p.HoverInfo(qx, qy)
	if cur != "text" {
		t.Errorf("hover input: cur=%q, want text", cur)
	}

	// Click link -> Navigate.
	res := p.Click(nx, ny, nil)
	if res.Navigate != srv.URL+"/next" {
		t.Errorf("click nav: %+v", res)
	}

	// Click #footer link -> ScrollTo.
	jx, jy := center("jump")
	res = p.Click(jx, jy, nil)
	if res.ScrollTo == nil || *res.ScrollTo < 400 {
		t.Errorf("click jump: %+v", res)
	}

	// Click JS button -> mutates DOM.
	bx, by := center("btn")
	res = p.Click(bx, by, nil)
	if !res.Changed || p.Doc.ByID("out").TextContent() != "1" {
		t.Errorf("click btn: res=%+v out=%q", res, p.Doc.ByID("out").TextContent())
	}

	// Focus input, type text, backspace, verify JS input event fired.
	res = p.Click(qx, qy, nil)
	if res.Focus != p.Doc.ByID("q") {
		t.Fatalf("focus q: %+v", res)
	}
	focused := res.Focus
	res = p.KeyInput(focused, KeyInputEvent{Text: "godeep!"})
	if got := focused.Get("value"); got != "godeep!" {
		t.Errorf("after type: %q", got)
	}
	res = p.KeyInput(focused, KeyInputEvent{Key: "Backspace"})
	if got := focused.Get("value"); got != "godeep" {
		t.Errorf("after backspace: %q", got)
	}

	// Toggle checkbox and switch radio.
	ax, ay := center("agree")
	p.Click(ax, ay, focused)
	if !p.Doc.ByID("agree").HasAttr("checked") {
		t.Error("checkbox did not toggle on")
	}
	r2x, r2y := center("r2")
	p.Click(r2x, r2y, focused)
	if p.Doc.ByID("r1").HasAttr("checked") || !p.Doc.ByID("r2").HasAttr("checked") {
		t.Error("radio group did not switch from r1 to r2")
	}

	// Submit POST form via Enter on input.
	res = p.KeyInput(focused, KeyInputEvent{Key: "Enter"})
	if res.Post == nil || res.Post.Method != "POST" || res.Post.URL != srv.URL+"/submit" {
		t.Fatalf("form submit: %+v", res)
	}
	p2, err := LoadFormPost(ctx, *res.Post, Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 400})
	if err != nil {
		t.Fatalf("LoadFormPost: %v", err)
	}
	defer p2.Close()
	if p2.Title != "Submitted" || !strings.Contains(postCT, "application/x-www-form-urlencoded") {
		t.Errorf("post result title=%q ct=%q body=%q", p2.Title, postCT, postBody)
	}
	if !strings.Contains(postBody, "query=godeep") || !strings.Contains(postBody, "agree=on") || !strings.Contains(postBody, "choice=b") {
		t.Errorf("post body missing fields: %q", postBody)
	}

	// Outline extraction.
	heads, links := p.Outline()
	if len(heads) != 2 || heads[0].Text != "Welcome" || len(links) != 2 {
		t.Errorf("outline heads=%+v links=%+v", heads, links)
	}
}

func TestPageTickTimers(t *testing.T) {
	ctx := context.Background()
	p, err := LoadHTMLWithOptions(ctx, "https://example.test/", `<!doctype html><title>Init</title><div id="x">a</div><script>
		setTimeout(() => { document.getElementById("x").textContent = "b"; document.title = "Done"; }, 5);
	</script>`, Options{WallClock: true, Settle: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		p.Tick()
		if p.Doc.ByID("x").TextContent() == "b" && p.Title == "Done" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timer did not fire: x=%q title=%q", p.Doc.ByID("x").TextContent(), p.Title)
}

func TestFormPostOriginRefererCSRFAndExternalFormAttr(t *testing.T) {
	var gotOrigin, gotReferer, gotSite, gotMode, gotDest string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "_gh_sess", Value: "sess-1", Path: "/", HttpOnly: true})
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>Sign in</title><style>
				body { margin: 0; font-family: sans-serif; }
				input, button { display: block; width: 220px; height: 32px; margin: 4px 0; }
				.honeypot { display: none; }
			</style></head><body>
				<form id="login-form" method="post" action="/wrong">
					<input type="hidden" name="authenticity_token" value="csrf-abc">
					<input id="login_field" name="login" type="text">
					<input id="honey1" name="required_field_1" type="text" hidden>
					<div class="honeypot"><input id="honey2" name="required_field_2" type="text"></div>
					<input id="password" name="password" type="password">
				</form>
				<input id="ext_note" form="login-form" name="note" type="hidden" value="external-ok">
				<button id="submit_btn" form="login-form" formaction="/session" formmethod="post" type="submit" name="commit" value="Sign in">Sign in</button>
			</body></html>`)
		case "/session":
			gotOrigin = r.Header.Get("Origin")
			gotReferer = r.Header.Get("Referer")
			gotSite = r.Header.Get("Sec-Fetch-Site")
			gotMode = r.Header.Get("Sec-Fetch-Mode")
			gotDest = r.Header.Get("Sec-Fetch-Dest")
			if gotOrigin != srv.URL || gotReferer != srv.URL+"/login" || gotSite != "same-origin" {
				http.Error(w, "422 CSRF origin/referer mismatch", http.StatusUnprocessableEntity)
				return
			}
			c, err := r.Cookie("_gh_sess")
			if err != nil || c.Value != "sess-1" {
				http.Error(w, "422 missing session cookie", http.StatusUnprocessableEntity)
				return
			}
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if r.Form.Get("authenticity_token") != "csrf-abc" || r.Form.Get("note") != "external-ok" || r.Form.Get("commit") != "Sign in" {
				http.Error(w, "422 missing token/fields", http.StatusUnprocessableEntity)
				return
			}
			if r.Form.Get("login") != "octocat" || r.Form.Get("password") != "hunter2" {
				http.Error(w, "422 bad creds", http.StatusUnprocessableEntity)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "_gh_sess", Value: "sess-2", Path: "/", HttpOnly: true})
			http.Redirect(w, r, "/home", http.StatusFound)
		case "/home":
			c, err := r.Cookie("_gh_sess")
			if err != nil || c.Value != "sess-2" {
				http.Error(w, "missing rotated session cookie", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<!doctype html><title>Dashboard</title><h1>Signed in</h1>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	f := fetch.New()
	p, err := LoadWithOptions(ctx, srv.URL+"/login", Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)

	login := p.Doc.ByID("login_field")
	pass := p.Doc.ByID("password")
	btn := p.Doc.ByID("submit_btn")

	// Tab from login_field must skip both hidden and display:none honeypots and land on password.
	p.KeyInput(login, KeyInputEvent{Text: "octocat"})
	tabRes := p.KeyInput(login, KeyInputEvent{Key: "Tab"})
	if tabRes.Focus != pass {
		t.Fatalf("Tab from #login_field focused %v, want #password", tabRes.Focus)
	}
	shiftTab := p.KeyInput(pass, KeyInputEvent{Key: "Tab", Shift: true})
	if shiftTab.Focus != login {
		t.Fatalf("Shift+Tab from #password focused %v, want #login_field", shiftTab.Focus)
	}
	p.KeyInput(pass, KeyInputEvent{Text: "hunter2"})

	// Click external <button form="login-form" formaction="/session">
	bx, by, bw, bh, ok := p.Rect(btn)
	if !ok || bw <= 0 || bh <= 0 {
		t.Fatalf("missing rect for #submit_btn")
	}
	res := p.Click(bx+bw/2, by+bh/2, pass)
	if res.Post == nil {
		t.Fatalf("click external submit button did not produce Post: %+v", res)
	}
	if res.Post.URL != srv.URL+"/session" || res.Post.Referrer != srv.URL+"/login" || res.Post.Origin != srv.URL {
		t.Fatalf("unexpected FormSubmission: %+v", res.Post)
	}

	p2, err := LoadFormPost(ctx, *res.Post, Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 600})
	if err != nil {
		t.Fatalf("LoadFormPost: %v", err)
	}
	defer p2.Close()
	if p2.Title != "Dashboard" || p2.URL != srv.URL+"/home" {
		t.Fatalf("post-login page: url=%q title=%q", p2.URL, p2.Title)
	}
	if gotMode != "navigate" || gotDest != "document" {
		t.Errorf("Sec-Fetch mode=%q dest=%q, want navigate/document", gotMode, gotDest)
	}
}
