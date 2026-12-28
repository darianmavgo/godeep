package devtools

import (
	"runtime"
	"strings"
	"testing"
	"time"
	"weak"

	"godeep/pkg/web/content"
)

func openFrontend(t *testing.T, b *tab) (f *Frontend, inspected func() string) {
	loaded, address := false, ""
	f, err := Open(t.Context(), content.Options{ViewportWidth: 1200, ViewportHeight: 700, Fetcher: b.fetcher}, b,
		Window{Loaded: func() { loaded = true }, Inspects: func(at string) { address = at }}, "")
	if err != nil {
		panic(err)
	}
	b.shown = f.Session.Shows
	for end := time.Now().Add(30 * time.Second); !loaded || address == ""; time.Sleep(time.Millisecond) {
		b.tick()
		f.Page.Tick()
		if time.Now().After(end) {
			t.Error("the frontend doesn't load")
			break
		}
	}
	return f, func() string { return address }
}

// Developer tools whose own page is stuck hold up neither their tab nor other tools.
func TestFrontendStuck(t *testing.T) {
	at := site(t, map[string]string{"/": "<title>One</title>", "/two": "<title>Two</title>"})
	a, b := newTab(t, at+"/"), newTab(t, at+"/")
	fa, _ := openFrontend(t, a)
	fb, inspected := openFrontend(t, b)
	defer fb.Close()

	ended := make(chan struct{})
	begun := make(chan struct{})
	rt := fa.Page.Runtime
	go func() {
		defer close(ended)
		close(begun)
		_ = rt.Eval("for (;;) {}", "stuck")
	}()
	<-begun
	const events = 20000
	start := time.Now()
	for i := range events {
		fa.Session.Event("Network.dataReceived", map[string]any{"requestId": "1", "timestamp": i, "dataLength": 1, "encodedDataLength": 1})
	}
	a.tick()
	took := time.Since(start)
	t.Logf("%d events for tools that are stuck: %v", events, took)
	if took > 5*time.Second {
		t.Error("the tab waits for its tools")
	}
	b.Navigate(at + "/two")
	for end := time.Now().Add(20 * time.Second); inspected() != at+"/two" && time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.tick()
		fb.Page.Tick()
	}
	if inspected() != at+"/two" {
		t.Error("the other tools wait too")
	}
	select {
	case <-ended:
		t.Error("they weren't stuck")
	default:
	}
	rt.StopScript()
	<-ended
	if err := fa.Close(); err != nil {
		t.Error(err)
	}
	a.tick()
}

// What was in memory for developer tools goes when they close, though the tab stays.
func TestFrontendFreed(t *testing.T) {
	at := site(t, map[string]string{"/": `<title>One</title><script>new Worker("/w.js")</script>`, "/w.js": "1"})
	b := newTab(t, at+"/")
	heap := func() uint64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc >> 10
	}
	before := heap()
	for i := range 3 {
		var open uint64
		var front weak.Pointer[Frontend]
		var page weak.Pointer[content.Page]
		var session weak.Pointer[Session]
		done := make(chan struct{})
		go func() { // whose stack goes with it
			defer close(done)
			f, _ := openFrontend(t, b)
			open = heap()
			front, page, session = weak.Make(f), weak.Make(f.Page), weak.Make(f.Session)
			if err := f.Close(); err != nil {
				t.Error(err)
			}
			b.shown = nil
			b.tick()
		}()
		<-done
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			runtime.GC()
			b.tick()
			if front.Value() == nil && page.Value() == nil && session.Value() == nil {
				break
			}
		}
		if front.Value() != nil || page.Value() != nil || session.Value() != nil {
			t.Errorf("round %d: in memory yet: frontend %v, page %v, session %v", i, front.Value() != nil, page.Value() != nil, session.Value() != nil)
		}
		closed := heap()
		t.Logf("round %d: %d KB before, %d KB open, %d KB closed", i, before, open, closed)
		if closed > before+(open-before)/2 {
			t.Error("most of the memory stays")
		}
	}
}

// Chromium's page has a worker, a service worker and a far frame as targets, and the tab around all.
func TestFrontendTargets(t *testing.T) {
	far := strings.Replace(site(t, map[string]string{"/far": "<title>Far</title>far<script>1</script>"}), "127.0.0.1", "localhost", 1)
	at := site(t, map[string]string{
		"/":      `<title>One</title><iframe width=200 height=100 src="` + far + `/far"></iframe><script>navigator.serviceWorker.register("/sw.js"); new Worker("/w.js", {name: "before"})</script>`,
		"/w.js":  "postMessage(1)",
		"/sw.js": "1",
	})
	b := newTab(t, at+"/")
	f, _ := openFrontend(t, b)
	defer f.Close()
	if err := f.Page.Runtime.Eval(`import("./core/sdk/sdk.js").then(m => { globalThis.__targets = () => m.TargetManager.TargetManager.instance().targets().map(t => t.type() + " " + t.name()).sort().join("; ") }, e => { globalThis.__targets = () => String(e) })`, "test"); err != nil {
		t.Fatal(err)
	}
	until := func(want string) {
		t.Helper()
		got := ""
		for end := time.Now().Add(20 * time.Second); got != want; time.Sleep(time.Millisecond) {
			b.tick()
			f.Page.Tick()
			v, _ := f.Page.Runtime.EvalAny("globalThis.__targets?.()")
			if got, _ = v.(string); time.Now().After(end) {
				t.Fatalf("targets\n%s\nwanted\n%s", got, want)
			}
		}
	}
	until("frame Main; frame far; service-worker sw.js; tab Tab; worker before")
	if _, err := b.page.Runtime.EvalAny(`w = new Worker("/w.js", {name: "after"}); w.onmessage = () => { document.title = "ran" }; 0`); err != nil {
		t.Fatal(err)
	}
	until("frame Main; frame far; service-worker sw.js; tab Tab; worker after; worker before")
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) { // the frontend lets it go
		b.tick()
		f.Page.Tick()
		if v, _ := b.page.Runtime.EvalAny("document.title"); v == "ran" {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the new worker is held yet")
		}
	}
}

// Each message to the tools is a task of its own: a frame can come between two of them.
func TestFrontendMessagesApart(t *testing.T) {
	a := newTab(t, site(t, map[string]string{"/": "<title>One</title>"})+"/")
	f, _ := openFrontend(t, a)
	defer f.Close()
	for range 100 { // what it still asks for
		a.tick()
		f.Page.Tick()
	}
	if err := f.Page.Runtime.Eval(`globalThis.came = 0; __devtoolsTell = () => { came++; for (const t = performance.now(); performance.now() - t < 30;); }`, "slow"); err != nil {
		t.Fatal(err)
	}
	came := func() string {
		got, err := f.Page.EvalConsole("came")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for range 5 {
		f.tell("nothing")
	}
	f.Page.Tick()
	if got := came(); got != "1" {
		t.Errorf("%s messages before the first frame, want 1", got)
	}
	for range 20 {
		f.Page.Tick()
	}
	if got := came(); got != "5" {
		t.Errorf("%s messages in the end, want 5", got)
	}
}
