package content

import (
	"context"
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// framed loads a page whose /x are the other documents of pages.
func framed(t *testing.T, pages map[string]string, head http.Header) *Page {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path != "/" {
			for k, v := range head {
				w.Header()[k] = v
			}
		}
		_, _ = w.Write([]byte("<!doctype html>" + pages[r.URL.Path]))
	}))
	t.Cleanup(srv.Close)
	p, err := LoadWithOptions(context.Background(), srv.URL+"/", Options{ViewportWidth: 400, ViewportHeight: 300, Settle: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func pixels(p *Page) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	p.RenderViewport(img, 1, nil)
	return img
}

// until ticks p until it is as ok says.
func until(t *testing.T, p *Page, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatalf("%s: it never came to that", what)
		}
		p.Tick()
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFrameShowsAndTakesInput(t *testing.T) {
	p := framed(t, map[string]string{
		"/": `<body style="margin:0;background:#00f"><iframe id=f style="border:0;display:block;margin:10px" width=200 height=100 src="/in"></iframe><p id=m>`,
		"/in": `<body style="margin:0"><a href="/next" style="display:block;height:50px;background:#f00">go</a>
			<div id=d style="height:50px;background:#0f0" onclick="this.style.background='#ff0'"></div>
			<div style="height:400px;background:#0ff"></div><input>`,
		"/next": `<body style="margin:0;background:#fff">`,
	}, nil)
	at := func(x, y int, want color.NRGBA) func() bool {
		return func() bool { return pixels(p).NRGBAAt(x, y) == want }
	}
	red, green, yellow, cyan, white, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}, color.NRGBA{255, 255, 0, 255}, color.NRGBA{0, 255, 255, 255}, color.NRGBA{255, 255, 255, 255}, color.NRGBA{0, 0, 255, 255}
	until(t, p, "loading", at(150, 20, red))
	until(t, p, "the second box", at(150, 100, green))
	until(t, p, "below the frame", at(150, 115, blue))
	if _, cursor := p.HoverInfo(150, 20); cursor != "pointer" {
		t.Errorf("the cursor over the link in the frame is %q", cursor)
	}
	if res := p.Click(150, 100, nil); !res.Handled || res.Navigate != "" {
		t.Errorf("a click in the frame: %+v", res)
	}
	until(t, p, "clicked", at(150, 100, yellow))
	if _, took := p.Wheel(150, 50, 0, 100, false, time.Now()); !took {
		t.Error("the frame doesn't take the wheel")
	}
	until(t, p, "scrolled", at(150, 20, cyan))
	if _, took := p.Wheel(150, 50, 0, -100, false, time.Now().Add(time.Second)); !took {
		t.Error("the frame doesn't take the wheel back")
	}
	if res := p.Click(150, 20, nil); res.Navigate != "" {
		t.Errorf("the link in the frame sends the window to %s", res.Navigate)
	}
	until(t, p, "the next document", at(150, 20, white))
}

func TestFrameWithItsOwnMarkup(t *testing.T) {
	p := framed(t, map[string]string{
		"/": `<body style="margin:0"><iframe id=a style="border:0;float:left" width=100 height=100 srcdoc="<body style='background:#f00'><script>if (innerWidth == 100 && parent.document !== document) document.body.style.background = '#0f0'</script>"></iframe>` +
			`<iframe sandbox style="border:0;float:left" width=100 height=100 srcdoc="<body style='background:#0f0'><script>document.body.style.background = '#f00'</script>"></iframe>`,
	}, nil)
	green := color.NRGBA{0, 255, 0, 255}
	until(t, p, "a script of its own", func() bool { return pixels(p).NRGBAAt(50, 50) == green })
	until(t, p, "no scripts", func() bool { return pixels(p).NRGBAAt(150, 50) == green })
	if _, err := p.EvalConsole(`document.getElementById("a").remove()`); err != nil {
		t.Fatal(err)
	}
	pixels(p)
	if len(p.frames) != 1 {
		t.Errorf("%d frames are kept, want 1", len(p.frames))
	}
}

func TestFrameRefused(t *testing.T) {
	for _, c := range []struct {
		name, value, parent string
		refuses             bool
	}{
		{"X-Frame-Options", "DENY", "https://a.example", true},
		{"X-Frame-Options", "SAMEORIGIN", "https://a.example", false},
		{"X-Frame-Options", "sameorigin", "https://b.example", true},
		{"X-Frame-Options", "SAMEORIGIN, deny", "https://a.example", true},
		{"X-Frame-Options", "SAMEORIGIN,sameorigin", "https://a.example", false},
		{"X-Frame-Options", "SAMEORIGIN,", "https://a.example", true},
		{"X-Frame-Options", "one,two", "https://b.example", false},
		{"X-Frame-Options", `"deny,x"`, "https://b.example", false},
		{"Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'", "https://a.example", true},
		{"Content-Security-Policy", "frame-ancestors 'self'", "https://a.example", false},
		{"Content-Security-Policy", "frame-ancestors https://*.b.example", "https://x.b.example", false},
		{"Content-Security-Policy", "frame-ancestors https://*.b.example", "https://bb.example", true},
		{"Content-Security-Policy", "default-src 'none'", "https://b.example", false},
		{"Content-Security-Policy", "frame-ancestors *, frame-ancestors 'self'", "https://b.example", true},
		{"Content-Security-Policy", "frame-ancestors 'self', frame-ancestors *", "https://b.example", true},
		{"Content-Security-Policy", "frame-ancestors *; frame-ancestors 'none'", "https://b.example", false},
	} {
		if got := refusesFrame(http.Header{c.name: {c.value}}, "https://a.example/x", c.parent); got != c.refuses {
			t.Errorf("%s: %s in %s: refused %v", c.name, c.value, c.parent, got)
		}
	}
	own := http.Header{"X-Frame-Options": {"sameorigin"}}
	if refusesFrame(own, "https://a.example/x", "https://a.example", "https://a.example") || !refusesFrame(own, "https://a.example/x", "https://a.example", "https://b.example") {
		t.Error("every page around the frame counts")
	}
	p := framed(t, map[string]string{"/": `<iframe src="/in"></iframe>`, "/in": "secret"}, http.Header{"X-Frame-Options": {"DENY"}})
	for n, f := range p.frames {
		if f.page != nil && strings.Contains(f.page.Doc.TextContent(), "secret") {
			t.Errorf("%s shows what refused to be shown", n.Tag)
		}
	}
}

func TestTypeInAFrame(t *testing.T) {
	p := framed(t, map[string]string{
		"/":   `<body style="margin:0"><iframe style="border:0;display:block" width=200 height=100 src="/in"></iframe>`,
		"/in": `<body style="margin:0;background:#0f0"><input id=i style="display:block;margin:0;width:150px;height:30px">`,
	}, nil)
	until(t, p, "loading", func() bool { return pixels(p).NRGBAAt(180, 80) == color.NRGBA{0, 255, 0, 255} })
	res := p.Click(50, 15, nil)
	if res.Focus == nil || res.Focus.Tag != "iframe" {
		t.Fatalf("the focus is at %v, not in the frame", res.Focus)
	}
	p.KeyInput(res.Focus, KeyInputEvent{Text: "hello"})
	if got := p.frames[res.Focus].page.Doc.ByID("i").Get("value"); got != "hello" {
		t.Errorf("typed %q", got)
	}
	if res = p.Click(50, 200, res.Focus); res.Focus != nil {
		t.Error("the frame keeps the focus")
	}
}

// A frame that is closed to scripts and that one made too small to show ends in the layout that
// running it asks for.
func TestFrameHiddenWhileItRuns(t *testing.T) {
	p := framed(t, map[string]string{
		"/":   `<iframe id=f sandbox="allow-scripts" src="/in"></iframe>`,
		"/in": `<p>in</p>`,
	}, nil)
	until(t, p, "the frame has loaded", func() bool {
		p.LayoutBox(400, nil)
		f := p.frames[p.Doc.ByID("f")]
		return f != nil && f.page != nil
	})
	if err := p.Eval("document.getElementById('f').style.display = 'none'", "hide"); err != nil {
		t.Fatal(err)
	}
	p.Tick()
	p.LayoutBox(400, nil)
	p.Tick()
	if f := p.frames[p.Doc.ByID("f")]; f != nil && f.page != nil {
		t.Error("it still runs")
	}
}

// A frame without a size that has sent a message goes on, for the page around it
// may answer and give it one: Google's sign-in button starts like that.
func TestFrameWithoutSizeGetsItsAnswer(t *testing.T) {
	p := framed(t, map[string]string{
		"/": `<iframe id=f sandbox="allow-scripts" src="/in" style="display:block;border:0;width:0;height:0"></iframe><script>
			const f = document.getElementById("f");
			addEventListener("message", (e) => {
				if (e.data !== "ready") return;
				const c = new MessageChannel();
				c.port1.onmessage = (m) => { f.style.height = m.data + "px"; f.style.width = "200px"; };
				f.contentWindow.postMessage("connect", "*", [c.port2]);
			});
		</script>`,
		"/in": `<script>
			addEventListener("message", (e) => e.ports[0].postMessage(44));
			parent.postMessage("ready", "*");
		</script>`,
	}, nil)
	until(t, p, "the frame has the size it asked for", func() bool {
		p.LayoutBox(400, nil)
		_, _, w, h, ok := p.Rect(p.Doc.ByID("f"))
		return ok && w == 200 && h == 44
	})
}
