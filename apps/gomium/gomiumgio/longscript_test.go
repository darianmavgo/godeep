package gomiumgio

import (
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"godeep/kernel/proc"
)

// Scripts that never end: in the plain engine, in optimized code and in calls.
var endless = map[string]string{
	"loop":      `for (;;);`,
	"optimized": `function f(n) { let s = 0; for (let i = 0; i < n; i++) s += i; return s } for (;;) f(1000)`,
	"catching":  `for (;;) try { for (;;); } catch { } finally { }`,
	"calls":     `function fib(n) { return n < 2 ? n : fib(n - 1) + fib(n - 2) } fib(90)`,
}

// TestEndlessScript checks that a page's script may run on, and that it ends as
// soon as the page is left or its tab closes, while the window goes on.
func TestEndlessScript(t *testing.T) {
	waitLikeTheWindow(t)
	for name, js := range endless {
		for _, how := range []string{"leave", "close"} {
			t.Run(name+" "+how, func(t *testing.T) {
				page := writeHTML(t, "endless.html", `<!doctype html><title>busy</title><p>text<script>window.busy = () => setTimeout(() => {`+js+`})</script>`)
				w := open(t, page)
				if w.web.page.Runtime.TaskTimeout != 0 {
					t.Error("the script would be stopped after some time")
				}
				r := newRig(image.Pt(400, 300))
				r.frame(16*time.Millisecond, w.webView)
				if _, err := w.WebPage().EvalConsole(`busy()`); err != nil {
					t.Fatal(err)
				}
				for i := 0; w.web.away == nil && i < 20; i++ {
					r.frame(16*time.Millisecond, w.webView)
				}
				a := w.web.away
				if a == nil {
					t.Fatal("the script didn't run apart from the window")
				}
				for range 20 {
					began := time.Now()
					r.frame(16*time.Millisecond, w.webView)
					if took := time.Since(began); took > 200*time.Millisecond {
						t.Errorf("a frame took %v", took)
					}
					time.Sleep(5 * time.Millisecond)
				}
				if how == "close" {
					w.close()
				} else {
					next := writeHTML(t, "next.html", `<!doctype html><title>next</title><p>next`)
					w.navigate(next, true)
					for end := time.Now().Add(10 * time.Second); w.title() != "next" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
						w.receive()
						r.frame(16*time.Millisecond, w.webView)
					}
					if w.title() != "next" {
						t.Errorf("the page is %q", w.title())
					}
				}
				select {
				case <-a.done:
				case <-time.After(5 * time.Second):
					t.Fatal("the script goes on")
				}
			})
		}
	}
}

// TestStopEndsScript checks that the stop button ends a script of a page that
// still loads, whether it is shown yet or not.
func TestStopEndsScript(t *testing.T) {
	waitLikeTheWindow(t)
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.js":
			select {
			case <-stop:
			case <-r.Context().Done():
			}
		case "/early":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>early</title><p>text<script>for (;;);</script>`))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><title>shown</title><p>text<script>var n = 1; onerror = (m) => { n = m }; setTimeout(() => { n++; for (;;); }, 300)</script><script src=slow.js></script>`))
		}
	}))
	defer srv.Close()
	defer close(stop)
	w := open(t, writeHTML(t, "first.html", `<!doctype html><title>first</title>`))
	r := newRig(image.Pt(400, 300))
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("not yet: %s; the page is %q, loading %v", what, w.title(), w.loading)
			}
			w.receive()
			r.frame(16*time.Millisecond, w.webView)
		}
	}
	w.navigate(srv.URL+"/early", true)
	until("start", func() bool { return w.loading })
	time.Sleep(500 * time.Millisecond)
	w.stopLoad()
	until("the end of the early script", func() bool { return !w.loading && w.web.away == nil })

	w.navigate(srv.URL+"/shown", true)
	until("the page", func() bool { return w.title() == "shown" })
	var since time.Time
	until("the script", func() bool {
		if w.web.away == nil {
			since = time.Now()
		}
		return time.Since(since) > 300*time.Millisecond
	})
	w.stopLoad()
	until("the end of the script", func() bool { return !w.loading && w.web.away == nil })
	if got, err := w.WebPage().EvalConsole(`n + ":" + document.title`); err != nil || got != "2:shown" && got != `"2:shown"` {
		t.Errorf("the page says %s, %v", got, err)
	}
}

// TestPageUnresponsive checks that the window asks when a click has waited for
// a script for long, and does what is chosen.
func TestPageUnresponsive(t *testing.T) {
	waitLikeTheWindow(t)
	was := hungAfter
	hungAfter = 300 * time.Millisecond
	t.Cleanup(func() { hungAfter = was })
	w := open(t, writeHTML(t, "endless.html", `<!doctype html><title>A busy page</title><h1>Text</h1><script>window.busy = () => setTimeout(() => { for (;;); })</script>`))
	r := newRig(image.Pt(800, 500))
	frame := func() { r.frame(16*time.Millisecond, func(gtx layout.Context) { w.receive(); w.frame(gtx) }) }
	for range 3 {
		frame()
	}
	if _, err := w.WebPage().EvalConsole(`busy()`); err != nil {
		t.Fatal(err)
	}
	for i := 0; w.web.away == nil && i < 20; i++ {
		frame()
	}
	asks := func() bool { return w.unresponsive(r.now) }
	for range 40 {
		frame()
	}
	if asks() {
		t.Error("it asks though nothing waits for the page")
	}
	click := func(x, y int) {
		at := f32.Pt(float32(x), float32(y))
		r.router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		frame()
		frame()
	}
	shot := func(name string) {
		frame()
		if dir := os.Getenv("SHOTS"); dir != "" {
			img := image.NewRGBA(image.Rectangle{Max: r.size})
			var cr cpurender.Renderer
			cr.Render(img, &r.ops)
			f, err := os.Create(dir + "/" + name + ".png")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
	}
	click(100, 300)
	if asks() {
		t.Error("it asks at once")
	}
	for range 25 {
		frame()
	}
	if !asks() {
		t.Fatal("it doesn't ask")
	}
	shot("unresponsive")
	held := len(w.web.held)
	click(400, 130)
	if len(w.web.held) != held {
		t.Error("a click on the dialog went to the page")
	}
	w.hung.wait.Click()
	frame()
	if asks() {
		t.Error("it asks right after Wait")
	}
	for range 25 {
		frame()
	}
	if !asks() {
		t.Fatal("it doesn't ask again")
	}
	a := w.web.away
	w.hung.exit.Click()
	frame()
	select {
	case <-a.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the script goes on")
	}
	shot("exited")
	if w.err != errHung || w.web.has() || asks() {
		t.Errorf("after Exit page: %v, page %v", w.err, w.web.has())
	}
	w.hung.again.Click()
	for end := time.Now().Add(10 * time.Second); w.title() != "A busy page" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		frame()
	}
	if w.title() != "A busy page" || w.err != nil {
		t.Errorf("after Reload: %q, %v", w.title(), w.err)
	}
}

// TestClosingWhileAScriptRuns closes the window, and shuts all of GoDeep's
// processes down, while a script runs that never ends. The window is a process
// as on the desktop.
func TestClosingWhileAScriptRuns(t *testing.T) {
	waitLikeTheWindow(t)
	running := func() bool {
		buf := make([]byte, 4<<20)
		for _, g := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			if strings.Contains(g, "pkg/web/v8") && strings.Contains(g, "runAway") {
				return true
			}
		}
		return false
	}
	for name, js := range endless {
		for _, how := range []string{"close", "shut down"} {
			t.Run(name+" "+how, func(t *testing.T) {
				var closed bool
				opt := localOptions(&closed)
				opt.Go = proc.Kthread
				win := New(theme(), opt, writeHTML(t, "endless.html", `<!doctype html><p>text<script>setTimeout(() => {`+js+`}, 200)</script>`))
				r := newRig(image.Pt(400, 300))
				table := proc.NewTable()
				p := table.Spawn(t.Context(), 0, proc.Spec{Name: "Gomium", Main: func(ctx context.Context, _ *proc.Proc) error {
					defer win.Closed()
					for ctx.Err() == nil {
						r.frame(16*time.Millisecond, win.Frame)
						time.Sleep(5 * time.Millisecond)
					}
					return nil
				}})
				for end := time.Now().Add(10 * time.Second); !running(); time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						p.Kill()
						t.Fatal("the script never ran")
					}
				}
				time.Sleep(200 * time.Millisecond)
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				began := time.Now()
				if how == "close" {
					p.Kill()
					if err := p.Wait(ctx); ctx.Err() != nil {
						t.Fatal(err)
					}
				} else if left := table.Shutdown(ctx); len(left) > 0 {
					t.Fatalf("%d processes did not exit", len(left))
				}
				if took := time.Since(began); took > 2*time.Second {
					t.Errorf("it took %v", took)
				}
				for end := time.Now().Add(2 * time.Second); running(); time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("the script goes on")
					}
				}
			})
		}
	}
}
