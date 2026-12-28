package content

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
)

// The focus goes in and out of a frame as in Chrome: its window and the one
// around it hear of it, and the element that had it loses it.
func TestFrameFocus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/in" {
			_, _ = io.WriteString(w, `<style>*{display:block;margin:0;height:40px}head,style,script{display:none}</style><p id=p></p><input id=t><div id=d onmousedown="return false"></div><script>
				const say = (e) => parent.log.push("in " + e.type + " " + (e.target.id || "window") + " " + document.hasFocus() + " " + (document.activeElement.id || "body"));
				for (const t of ["focus", "blur"]) { addEventListener(t, say); document.addEventListener(t, say, true); }</script>`)
			return
		}
		_, _ = io.WriteString(w, `<style>body{margin:0}iframe,input{display:block;border:0;width:300px;height:150px}</style><iframe id=f src=/in></iframe><input id=i><script>
			log = [];
			const say = (e) => log.push(e.type + " " + (e.target.id || "window") + " " + (document.activeElement.id || "body") + " " + (document.querySelector(":focus")?.id || "-"));
			for (const t of ["focus", "blur"]) { addEventListener(t, say); document.addEventListener(t, say, true); }</script>`)
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)
	f := p.Doc.ByID("f")
	for end := time.Now().Add(10 * time.Second); (p.frames[f] == nil || p.frames[f].page == nil) && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
	}
	var at *dom.Node
	press := func(x, y float64) func() {
		return func() {
			for _, do := range []func(float64, float64) ClickResult{
				func(x, y float64) ClickResult { return p.Press(x, y, at) },
				func(x, y float64) ClickResult { return p.Release(x, y, at) },
			} {
				if res := do(x, y); res.Focus != nil {
					at = res.Focus
				} else if res.Blur {
					at = nil
				}
			}
		}
	}
	script := func(s string) func() {
		return func() {
			if _, err := p.EvalV8(t.Context(), s); err != nil {
				t.Error(err)
			}
			for range 10 {
				p.Tick()
				time.Sleep(time.Millisecond)
			}
			at = p.FocusedByScript()
		}
	}
	for _, c := range []struct {
		what string
		do   func()
		want string
	}{
		{"a press where nothing takes it", press(10, 10), "blur window f -,in focus window true body"},
		{"a press in a field there", press(10, 50), "in focus t true t"},
		{"a press in the page", press(10, 200), "in blur t true body,in blur window false body,focus window body -,focus i i i"},
		{"a refused press", press(10, 90), ""},
		{"back in the field", press(10, 50), "blur i body -,blur window f -,in focus window true body,in focus t true t"},
		{"a script takes it out", script(`i.focus()`), "focus window body -,focus i i i,in blur t true body,in blur window false body"},
		{"a script puts it there", script(`f.focus()`), "blur i body -,blur window f -,focus f f -,in focus window true body"},
	} {
		c.do()
		got, err := p.EvalV8(t.Context(), `log.splice(0).join()`)
		if err != nil || got != c.want {
			t.Errorf("%s: %v\n got %v\nwant %s", c.what, err, got, c.want)
		}
	}
}

// Tab goes into a frame, through it and out again, in both directions, and
// past a frame with nothing in it.
func TestTabThroughFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/in":
			_, _ = io.WriteString(w, `<input id=x><button id=y>y</button><script>1</script>`)
		case "/empty":
			_, _ = io.WriteString(w, `<p>nothing</p>`)
		default:
			_, _ = io.WriteString(w, `<input id=a><iframe id=f src=/in></iframe><input id=b><iframe id=g src=/empty></iframe><input id=c><script>
				const at = () => { const e = document.activeElement, d = e.contentDocument; return e.id + (d && d.activeElement.id ? "." + d.activeElement.id : ""); }</script>`)
		}
	}))
	defer srv.Close()
	p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New()})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.LayoutBox(800, nil)
	for _, id := range []string{"f", "g"} {
		f := p.Doc.ByID(id)
		for end := time.Now().Add(10 * time.Second); (p.frames[f] == nil || p.frames[f].page == nil) && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			p.Tick()
		}
	}
	for range 50 {
		p.Tick()
		time.Sleep(time.Millisecond)
	}
	p.LayoutBox(800, nil)
	at := p.Doc.ByID("a")
	p.dispatchFocus(nil, at)
	for _, c := range []struct {
		back bool
		want string
	}{{false, "a f.x f.y b g c"}, {true, "c g b f.y f.x a"}} {
		got := ""
		for i := range 6 {
			if i > 0 {
				res := p.KeyInput(at, KeyInputEvent{Key: "Tab", Shift: c.back})
				if res.Focus != nil {
					at = res.Focus
				} else if res.Blur {
					at = nil
				}
				got += " "
			}
			s, err := p.EvalV8(t.Context(), `at()`)
			if err != nil {
				t.Fatal(err)
			}
			got += s
		}
		if got != c.want {
			t.Errorf("back %v: %s, want %s", c.back, got, c.want)
		}
	}
}
