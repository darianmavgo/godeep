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
	if p.Fragment() != "footer" {
		t.Errorf("click jump: the address is %s", p.URL)
	}
	p.ScrollTo(0, 0)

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
