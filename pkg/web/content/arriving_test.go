package content

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"godeep/pkg/web/fetch"
)

// partServer sends the files of testdata in parts, which <!--PART--> is between,
// and next is what it waits for before each.
func partServer(t *testing.T, next func(r *http.Request, part int)) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow.js":
			time.Sleep(50 * time.Millisecond)
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, `say("slow", ids() + " | " + document.readyState + " " + document.currentScript.nextSibling)`)
			return
		case "/slow.css":
			time.Sleep(50 * time.Millisecond)
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, `#styled { color: rgb(4, 5, 6) }`)
			return
		case "/pic.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10"/>`)
			return
		}
		b, err := os.ReadFile("testdata" + r.URL.Path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		for i, part := range strings.Split(string(b), "<!--PART-->") {
			if i > 0 {
				next(r, i)
			}
			io.WriteString(w, part)
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// loadParts loads u as a window does.
func loadParts(t *testing.T, u string, opt Options) (p *Page, parts bool) {
	t.Helper()
	opt.ViewportWidth, opt.ViewportHeight, opt.Settle = 320, 240, 10*time.Millisecond
	opt.Fetcher, opt.AsyncImages = fetch.New(), true
	in := opt.Incoming
	if opt.Incoming = nil; in == nil {
		in = NewIncoming()
	}
	ctx := t.Context()
	if opt.Load != nil {
		ctx = opt.Load
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		in.Fetch(ctx, opt.Fetcher, fetch.Request{Method: http.MethodGet, URL: u})
	}()
	t.Cleanup(func() { <-done })
	res, whole, err := in.Begin(t.Context(), func(*fetch.Response, []byte) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	markup := ""
	if whole {
		markup, opt.Charset = DocumentMarkup(res.Header.Get("Content-Type"), u, res.Body)
	} else {
		opt.Incoming = in
	}
	opt.Header = res.Header
	if p, err = LoadHTMLWithOptions(t.Context(), u, markup, opt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, !whole
}

// TestScriptsSeeParts has scripts look at a document that comes in parts. What they
// are to see is what Chromium 156 shows them, but there "in bold" comes before the
// next two lines, and x after IMG#i.
func TestScriptsSeeParts(t *testing.T) {
	const want = `saw: BODY P#one
saw: BODY UL#list
saw: UL#list LI#a
saw: UL#list LI#b
inline: one list a b
saw: UL#list LI#c
text: LI#c words in it
saw: BODY B#bold
saw: B#bold P#par
saw: BODY P#par
saw: P#par B#bold
text: B#bold in bold
saw: BODY TABLE#t
saw: TABLE#t TBODY#tb
saw: TBODY#tb TR#r1
saw: TBODY#tb TR#r2
saw: BODY SCRIPT#s
script: 13
part: 117
whole: 1
saw: BODY LINK#l
saw: BODY P#styled
styled: rgb(4, 5, 6)
custom: x in BODY
saw: BODY IMG#i
saw: BODY X-EARLY#x
slow: one list a b c bold par bold t tb r1 r2 s l styled i x | loading null
saw: BODY P#after
saw: BODY P#last
text: P#last last & so
ready: last & sointeractive
load: true`
	doc, err := os.ReadFile("testdata/parts.html")
	if err != nil {
		t.Fatal(err)
	}
	in, sent := NewIncoming(), strings.Split(string(doc), "<!--PART-->")
	srv := partServer(t, func(r *http.Request, part int) {
		size := len(strings.Join(sent[:part], ""))
		for end := time.Now().Add(20 * time.Second); r.Context().Err() == nil; time.Sleep(time.Millisecond) {
			in.mu.Lock()
			seen := in.seen
			in.mu.Unlock()
			if seen == size { // the page waits for this part
				return
			}
			if time.Now().After(end) {
				t.Errorf("the page had done with %d bytes, not %d, before part %d", seen, size, part)
				return
			}
		}
	})
	p, parts := loadParts(t, srv.URL+"/parts.html", Options{Incoming: in})
	if !parts {
		t.Error("the page waited for all of the document")
	}
	got, err := p.EvalV8(t.Context(), `R.join("\n")`)
	if err != nil || got != want {
		t.Errorf("%v %v\n%s", err, p.JSErrors, got)
	}
}

// waitFor is for what another goroutine does.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no", what)
		}
	}
}

// owner has a page as a window does.
type owner struct {
	mu   sync.Mutex
	page *Page
}

func (o *owner) live(p *Page) func(func()) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.page = p
	return func(do func()) bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		do()
		p.Tick()
		p.ConsumeDOMChanged()
		return true
	}
}

// see calls look with the page once there is one.
func (o *owner) see(look func(p *Page) bool) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.page != nil && look(o.page)
}

func (o *owner) text() (s string) {
	o.see(func(p *Page) bool { s = strings.TrimSpace(p.Doc.TextContent()); return true })
	return s
}

// loadStep loads markup, whose parts come when step gets a value.
func loadStep(t *testing.T, markup string, opt Options) (o *owner, step chan bool, done chan *Page) {
	o, step, done = &owner{}, make(chan bool), make(chan *Page, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
		case "/sub/a.css":
			w.Header().Set("Content-Type", "text/css")
			io.WriteString(w, "p { color: rgb(1, 2, 3) }")
			return
		case "/a.js":
			io.WriteString(w, "R.push('a.js')")
			return
		case "/pic.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="10"/>`)
			return
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if !strings.Contains(markup, "charset") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		for i, part := range strings.Split(markup, "|") {
			if i > 0 {
				select {
				case more := <-step:
					if !more {
						panic(http.ErrAbortHandler)
					}
				case <-r.Context().Done():
					return
				}
			}
			io.WriteString(w, part)
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(srv.Close)
	opt.OnLive = o.live
	go func() {
		p, parts := loadParts(t, srv.URL+"/", opt)
		if !parts {
			t.Error("the page waited for all of the document")
		}
		done <- p
	}()
	return o, step, done
}

func TestPageBeforeItsEnd(t *testing.T) {
	o, step, done := loadStep(t, `<!doctype html><title>One</title><body><p>first|</p><p id=b>sec|ond é</p><title>x</title>|<p>last`, Options{})
	waitFor(t, "first part", func() bool { return o.text() == "Onefirst" })
	step <- true
	waitFor(t, "second part", func() bool { return strings.HasSuffix(o.text(), "firstsec") })
	o.see(func(p *Page) bool {
		if p.Title != "One" || p.Runtime != nil {
			t.Errorf("title %q, engine %v", p.Title, p.Runtime != nil)
		}
		b := p.Doc.First("body")
		if box := p.LayoutBox(320, nil); box == nil || len(b.Children) != 2 {
			t.Error("no layout", b.InnerHTML())
		}
		return true
	})
	step <- true
	step <- true
	p := <-done
	if got := p.Doc.First("body").InnerHTML(); got != `<p>first</p><p id="b">second é</p><title>x</title><p>last</p>` || p.Runtime != nil {
		t.Error(got, p.Runtime != nil)
	}
}

// The first script may come long after the page is shown.
func TestLateScript(t *testing.T) {
	o, step, done := loadStep(t, `<!doctype html><body><p>first</p>|<p>second</p><script>R = [document.body.children.length, document.readyState]; addEventListener("load", () => R.push("load"))</script>|<script src=a.js></script><img src=pic.svg onload="R.push('pic')">|<p>last</p><script>R.push(document.querySelectorAll("p").length)</script>`, Options{})
	waitFor(t, "first part", func() bool { return o.text() == "first" })
	step <- true
	step <- true
	waitFor(t, "picture's event", func() bool {
		return o.see(func(p *Page) bool {
			if p.Runtime == nil {
				return false
			}
			p.Tick()
			s, _ := p.Runtime.EvalValue("String(globalThis.R)", "test")
			return s == `"3,loading,a.js,pic"`
		})
	})
	step <- true
	p := <-done
	if got, err := p.EvalV8(t.Context(), `R.join()`); got != "3,loading,a.js,pic,3,load" || err != nil {
		t.Error(got, err)
	}
}

// The styles, the base address and the policies of a later part count.
func TestLateHead(t *testing.T) {
	o, step, done := loadStep(t, `<!doctype html><head><script>R = []</script>|<base href=/sub/><link rel=stylesheet href=a.css>|<meta http-equiv=Content-Security-Policy content="script-src 'nonce-x'"></head><body><p id=p>styled</p><script>R.push("no")</script>|<script nonce=x>R.push(getComputedStyle(p).color)</script>`, Options{})
	step <- true
	step <- true
	waitFor(t, "text", func() bool { return strings.HasPrefix(strings.TrimPrefix(o.text(), "R = []"), "styled") })
	step <- true
	p := <-done
	if got, err := p.EvalV8(t.Context(), `R.join()`); got != "rgb(1, 2, 3)" || err != nil {
		t.Error(got, err, p.Warnings)
	}
}

// What a script in the head writes goes into the body that comes later.
func TestWriteBeforeBody(t *testing.T) {
	_, step, done := loadStep(t, `<!doctype html><head><script>document.write("<p>written</p>")</script>|</head><body class=c><p>own</p>`, Options{})
	time.Sleep(3 * wholeFor)
	step <- true
	p := <-done
	if got := p.Doc.First("html").InnerHTML(); !strings.HasSuffix(got, `</head><body class="c"><p>written</p><p>own</p></body>`) {
		t.Error(got)
	}
}

// A connection that breaks, and the stop button, leave what there is.
func TestCutDocument(t *testing.T) {
	for _, script := range []string{"", "<script>R = 1</script>"} {
		load, stop := context.WithCancel(t.Context())
		defer stop()
		o, step, done := loadStep(t, "<!doctype html><body>"+script+"<p>first</p>|<p>second</p>", Options{Load: load})
		waitFor(t, "first part", func() bool { return strings.HasSuffix(o.text(), "first") })
		if script == "" {
			step <- false
		} else {
			stop()
		}
		if p := <-done; !strings.HasSuffix(strings.TrimSpace(p.Doc.TextContent()), "first") {
			t.Error(p.Doc.TextContent())
		}
	}
}

func TestIncomingText(t *testing.T) {
	const text = "\uFEFF<p>\u65e5\u672c\u8a9e \u00e9\U0001f600</p>"
	in := NewIncoming()
	in.parted = true
	var got strings.Builder
	for i := range len(text) {
		_ = in.onBody([]byte{text[i]})
		s, _ := in.take()
		if !utf8.ValidString(s) {
			t.Errorf("part of a character: %q", s)
		}
		got.WriteString(s)
	}
	if got.String() != text[len("\uFEFF"):] {
		t.Errorf("%q", got.String())
	}
	for _, c := range []struct{ body, name string }{
		{"<!doctype html><title>x", ""},
		{"<!doctype html><title>x</title></head>", "windows-1252"},
		{"<meta charset=shift_jis><title>", "Shift_JIS"},
	} {
		in := NewIncoming()
		in.body = []byte(c.body)
		if ok := in.knowCharset("text/html"); ok != (c.name != "") || !strings.EqualFold(in.charset, c.name) {
			t.Errorf("%s: %v %q", c.body, ok, in.charset)
		}
	}
	jis := NewIncoming()
	jis.body = []byte("<meta charset=shift_jis>")
	jis.knowCharset("text/html")
	got.Reset()
	for _, b := range []byte("\x93\xfa\x96{") {
		jis.body = append(jis.body, b)
		s, _ := jis.take()
		got.WriteString(s)
	}
	if got.String() != "<meta charset=shift_jis>\u65e5\u672c" {
		t.Errorf("%q", got.String())
	}
}

// A frame shows its document while that comes in, of the page's own site and of
// another, and the page's load waits for its end. A site's page about an error is
// shown too.
func TestFramesBeforeTheirEnd(t *testing.T) {
	step := map[string]chan bool{"/own": make(chan bool), "/other": make(chan bool)}
	frame := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/none":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, "<p>nothing here")
			return
		case "/own", "/other":
		default:
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `<!doctype html><meta charset=windows-1252><title>`+r.URL.Path+`</title><script>window.n = 1</script><body><p>first `+"\xe9")
		w.(http.Flusher).Flush()
		select {
		case <-step[r.URL.Path]:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, `<p>last<script>window.n++</script>`)
	})
	other := httptest.NewServer(frame)
	t.Cleanup(other.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			frame(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<!doctype html><body><iframe id=own src=/own></iframe><iframe id=other src="`+other.URL+`/other"></iframe><iframe id=none src=/none></iframe><script>R = []; onload = () => R.push("load " + own.contentWindow.n)</script>`)
	}))
	t.Cleanup(srv.Close)
	o, done := &owner{}, make(chan *Page, 1)
	go func() {
		p, err := LoadWithOptions(t.Context(), srv.URL+"/", Options{Fetcher: fetch.New(), ViewportWidth: 800, ViewportHeight: 600, Settle: 10 * time.Millisecond, AsyncImages: true, OnLive: o.live})
		if err != nil {
			t.Error(err)
		}
		done <- p
	}()
	text := func(id string) (s string) {
		o.see(func(p *Page) bool {
			p.Tick()
			if f := p.frames[p.Doc.ByID(id)]; f != nil && f.page != nil {
				s = f.page.Doc.First("body").TextContent()
			}
			return true
		})
		return s
	}
	waitFor(t, "first part of both, and the error page", func() bool {
		return text("own") == "first é" && text("other") == "first é" && text("none") == "nothing here"
	})
	o.see(func(p *Page) bool {
		evals(t, p, [][2]string{{`R.length + own.contentDocument.readyState + own.contentWindow.n + own.contentDocument.characterSet`, "0loading1windows-1252"}})
		return true
	})
	step["/own"] <- true
	step["/other"] <- true
	waitFor(t, "end", func() bool {
		return strings.HasPrefix(text("own"), "first élast") && strings.HasPrefix(text("other"), "first élast")
	})
	p := <-done
	if p == nil {
		return
	}
	defer p.Close()
	waitFor(t, "load", func() bool { p.Tick(); return p.loaded })
	evals(t, p, [][2]string{{`R.join()`, "load 2"}})
}
