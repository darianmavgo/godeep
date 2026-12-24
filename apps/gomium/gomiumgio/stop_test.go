package gomiumgio

import (
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
)

// hanging serves pages whose files never come.
func hanging(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := func(html string) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<!doctype html><title>T</title>" + html))
		}
		switch r.URL.Path {
		case "/":
			page(`<p id=a>start</p>`)
		case "/script":
			page(`<p id=a>text</p><script>window.first = 1</script><script src=/never.js></script><script>window.second = 1</script>`)
		case "/sheet":
			page(`<link rel=stylesheet href=/never.css><p id=a>text</p>`)
		case "/import":
			page(`<p id=a>text</p><script type=module>import "/never.js"</script>`)
		case "/many":
			page(`<p id=a>text</p>` + strings.Repeat(`<script src=/never.js></script>`, 40))
		case "/others":
			page(`<link rel=preload as=script href=/never.js><p id=a>text</p><script async src=/never.js></script><img src=/never.png><iframe src=/never></iframe>`)
		case "/frames":
			page(`<p id=a>text</p><iframe src=/script></iframe><iframe src=/import></iframe><iframe src=/pictures></iframe>`)
		case "/pictures":
			page(`<img src=/never.png><script>document.body.style.backgroundImage = "url(/never2.png)"</script>`)
		default:
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// A load that never ends can be stopped with Escape and with the button, and
// the window draws all the while. What has come of the page stays, and lives.
func TestStopALoadThatNeverEnds(t *testing.T) {
	url := hanging(t)
	for _, c := range []struct{ path, by string }{
		{"/script", "Escape"}, {"/script", "button"}, {"/sheet", "Escape"}, {"/import", "button"}, {"/many", "Escape"},
		{"/never", "Escape"}, {"/never", "button"},
	} {
		t.Run(c.path[1:]+" "+c.by, func(t *testing.T) {
			t.Parallel()
			w := open(t, url+"/")
			r := newRig(image.Pt(800, 600))
			var slowest time.Duration
			frame := func() {
				at := time.Now()
				r.frame(16*time.Millisecond, func(gtx layout.Context) { w.win.Frame(gtx) })
				slowest = max(slowest, time.Since(at))
			}
			frame()
			w.navigate(url+c.path, true)
			for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				frame()
				w.receive()
			}
			if !w.loading {
				t.Fatal("the load ended by itself")
			}
			if c.by == "Escape" {
				r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
			} else {
				w.reloadBtn.Click()
			}
			for end := time.Now().Add(3 * time.Second); w.loading && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				frame()
				w.receive()
			}
			if w.loading {
				t.Fatal("it still loads")
			}
			if slowest > 2*time.Second {
				t.Errorf("a frame took %v", slowest)
			}
			shown, text := url+c.path, "text"
			if c.path == "/never" { // nothing came: the page before stays
				shown, text = url+"/", "start"
			}
			w.takeBack(-1) // from its own tasks
			if w.err != nil || w.web.page == nil {
				t.Fatalf("page %v, error %v", w.web.page, w.err)
			}
			if got := w.history[w.at]; got != shown || w.address != addressText(shown) {
				t.Errorf("the address is %q, the history has %q, want %q", w.address, got, shown)
			}
			got, err := w.web.page.EvalV8(t.Context(), `document.getElementById("a").textContent + " " + window.second`)
			if err != nil || got != text+" undefined" {
				t.Errorf("the page has %s, %v", got, err)
			}
		})
	}
}

// Files that nothing waits for don't hold up the page.
func TestPageDoesNotWaitForAsyncFiles(t *testing.T) {
	url := hanging(t)
	for _, path := range []string{"/others", "/frames", "/pictures"} {
		at := time.Now()
		w := open(t, url+path)
		if d := time.Since(at); d > 6*time.Second {
			t.Errorf("%s came after %v", path, d)
		}
		if w.web.page == nil || w.web.page.Title != "T" {
			t.Errorf("%s: no page", path)
		}
		r := newRig(image.Pt(800, 600))
		for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			at := time.Now()
			r.frame(16*time.Millisecond, func(gtx layout.Context) { w.win.Frame(gtx) })
			if d := time.Since(at); d > 2*time.Second {
				t.Errorf("%s: a frame took %v", path, d)
			}
		}
	}
}

// Scripts that a page shown asks for later, and those of its frames, take as
// long as they need, and the window draws all the while.
func TestSlowModulesDoNotHoldTheWindow(t *testing.T) {
	const wait = 5 * time.Second // each of two, one after the other
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slow := func(js string) {
			time.Sleep(wait)
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(js))
		}
		switch r.URL.Path {
		case "/a.js":
			slow(`import {b} from "/b.js"; export const a = "a" + b`)
		case "/b.js":
			slow(`export const b = "b"`)
		case "/classic.js":
			slow(`document.title = "written"`)
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(map[string]string{
				"/": `<!doctype html><title>T</title><p id=a></p><p id=b></p><iframe src=/frame></iframe><iframe src=/writes></iframe><script>
onmessage = e => b.textContent += e.data
setTimeout(() => {
	import("/a.js").then(m => a.textContent += "import " + m.a + ";", e => a.textContent += e)
	const s = document.createElement("script")
	s.type = "module"
	s.textContent = 'import {a as x} from "/a.js"; a.textContent += "inline " + x + ";"'
	document.body.append(s)
}, 500)</script>`,
				"/frame":  `<!doctype html><script type=module>import {a} from "/a.js"; parent.postMessage("frame " + a + ";", "*")</script>`,
				"/writes": `<!doctype html><script>document.write('<script src=/classic.js><\/script><script>parent.postMessage(document.title + ";", "*")<\/script>')</script>`,
			}[r.URL.Path]))
		}
	}))
	defer srv.Close()
	w := open(t, srv.URL+"/")
	r := newRig(image.Pt(800, 600))
	var slowest time.Duration
	var got string
	for end := time.Now().Add(6 * wait); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		at := time.Now()
		r.frame(16*time.Millisecond, func(gtx layout.Context) { w.win.Frame(gtx) })
		slowest = max(slowest, time.Since(at))
		var err error
		if got, err = w.WebPage().EvalV8(t.Context(), `a.textContent + b.textContent`); err != nil {
			t.Fatal(err)
		}
		if strings.Count(got, ";") == 4 {
			break
		}
	}
	for _, want := range []string{"import ab;", "inline ab;", "frame ab;", "written;"} {
		if !strings.Contains(got, want) {
			t.Errorf("the page has %q, without %q", got, want)
		}
	}
	if slowest > 2*time.Second {
		t.Errorf("a frame took %v", slowest)
	}
}
