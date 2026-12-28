package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/gomium/web/share"
)

// twoTabs shows a page that counts beside another, with frames of the window
// drawn by run.
func twoTabs(t *testing.T, bad string, change func(*Options)) (win *Window, run func(time.Duration), count func(*Tab) int) {
	t.Helper()
	waitLikeTheWindow(t)
	const counts = `<!doctype html><title>0</title><p id=p>text<script>let n = 0; setInterval(() => { p.textContent = document.title = ++n }, 16)</script>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/bad" {
			fmt.Fprint(w, bad)
			return
		}
		fmt.Fprint(w, counts)
	}))
	t.Cleanup(srv.Close)
	var closed bool
	opt := localOptions(&closed)
	if change != nil {
		change(&opt)
	}
	win = New(theme(), opt, srv.URL+"/good")
	t.Cleanup(win.Closed)
	settle(t, win)
	r := newRig(image.Pt(800, 600))
	run = func(d time.Duration) {
		for begun := time.Now(); time.Since(begun) < d; time.Sleep(4 * time.Millisecond) {
			r.frame(16*time.Millisecond, win.Frame)
		}
	}
	win.openTab(srv.URL+"/bad", false)
	run(700 * time.Millisecond)
	if w := win.tabs[1]; !w.web.has() && w.err == nil { // it may have crashed already
		t.Fatal("the other tab has no page")
	}
	return win, run, func(w *Tab) int { n, _ := strconv.Atoi(w.title()); return n }
}

const plainPage = `<!doctype html><title>bad</title><p>text`

// A crash of a page ends that page, wherever it happens, and nothing else.
func TestCrashOfOneTab(t *testing.T) {
	for _, c := range []struct {
		name  string
		shown bool
		crash func(*Tab)
		code  string
	}{
		{"its goroutine", false, func(w *Tab) { w.navigate("chrome://crash", true) }, "crash"},
		{"its goroutine, shown", true, func(w *Tab) { w.navigate("chrome://crash", true) }, "crash"},
		{"its tasks", false, func(w *Tab) {
			w.takeBack(-1)
			w.runAway(0, func(*content.Page, *dom.Node) (tickResult, *dom.Node) { panic("a test") }, func() { panic("nobody wants the result") })
		}, "crash"},
		{"what it loads", false, func(w *Tab) { w.spawnFor(w.ctx, "gomium-subresource")(nil) }, "crash"},
		{"the window's goroutine, shown", true, func(w *Tab) { // a page that isn't whole
			w.takeBack(-1)
			w.web.page, w.web.dirtyLayout, w.web.box = &content.Page{}, true, nil
		}, "crash"},
		{"with a lock held", true, func(w *Tab) {
			w.takeBack(-1)
			var mu sync.Mutex
			mu.Lock()
			w.web.page.Runtime.Post(func() { mu.Lock() }) // its tasks never end
			w.navigate("chrome://crash", true)
		}, "crash"},
		{"killed", false, func(w *Tab) { w.navigate("chrome://kill", true) }, "RESULT_CODE_KILLED"},
	} {
		t.Run(c.name, func(t *testing.T) {
			win, run, count := twoTabs(t, plainPage, nil)
			good, bad := win.tabs[0], win.tabs[1]
			if c.shown {
				win.setCur(1)
				run(100 * time.Millisecond)
			}
			was := bad.renderer.Load()
			c.crash(bad)
			run(300 * time.Millisecond)
			code, ok := lost(bad.err)
			if !ok || c.code != "crash" && code != c.code || bad.web.has() {
				t.Fatalf("the tab shows %v, and has a page: %v", bad.err, bad.web.has())
			}
			if bad.renderer.Load() == was {
				t.Error("it goes on in what has crashed")
			}
			if n := was.runs.Load(); n != 0 && c.name != "with a lock held" {
				t.Errorf("%d goroutines of it are left", n)
			}
			win.setCur(0)
			from := count(good)
			run(500 * time.Millisecond)
			if n := count(good) - from; good.err != nil || n < 5 {
				t.Errorf("the other tab counted %d times, and shows %v", n, good.err)
			}
			bad.reload()
			win.setCur(1)
			run(700 * time.Millisecond)
			if bad.err != nil || bad.title() != "bad" {
				t.Errorf("after a reload it shows %q, %v", bad.title(), bad.err)
			}
		})
	}
}

// Tabs whose scripts know each other are in one renderer, as in Chromium.
func TestLinkedTabsShareRenderer(t *testing.T) {
	win, run, _ := twoTabs(t, `<!doctype html><title>bad</title><script>open("/good"); open("/good?2", "_blank", "noopener")</script>`,
		func(o *Options) { o.AllowPopups = true })
	run(700 * time.Millisecond)
	if len(win.tabs) != 4 {
		t.Fatalf("%d tabs, want 4", len(win.tabs))
	}
	var opener *Tab
	for _, w := range win.tabs {
		if w.title() == "bad" {
			opener = w
		}
	}
	in := func() (n int) {
		for _, w := range win.tabs {
			if _, gone := lost(w.err); gone {
				n++
			}
		}
		return n
	}
	same := 0
	for _, w := range win.tabs {
		if w.renderer.Load() == opener.renderer.Load() {
			same++
		}
	}
	if same != 2 {
		t.Errorf("%d tabs share the renderer, want 2", same)
	}
	opener.navigate("chrome://crash", true)
	run(200 * time.Millisecond)
	if n := in(); n != 2 {
		t.Errorf("%d tabs have crashed, want the 2 that know each other", n)
	}
}

// A shared worker is not a tab's: it goes on for the others when the one that has
// started it crashes.
func TestSharedWorkerOutlivesCrash(t *testing.T) {
	win, run, count := twoTabs(t, `<!doctype html><title>bad</title><script>
		const p = new SharedWorker("data:text/javascript,let n = 0; onconnect = (e) => { const p = e.ports[0]; p.onmessage = () => p.postMessage(%2b%2bn) }").port;
		p.onmessage = (e) => { document.title = e.data }; setInterval(() => p.postMessage(0), 20)</script>`, nil)
	started := win.tabs[1]
	win.openTab(started.web.url(), false)
	win.setCur(2) // timers of tabs behind are slow
	other := win.tabs[2]
	for end := time.Now().Add(5 * time.Second); (count(started) == 0 || count(other) < 10) && time.Now().Before(end); {
		run(50 * time.Millisecond)
	}
	if a, b := count(started), count(other); a == 0 || b < 10 {
		t.Fatalf("the worker told one tab %d and the other %d", a, b)
	}
	started.navigate("chrome://crash", true)
	run(300 * time.Millisecond)
	if _, gone := lost(started.err); !gone {
		t.Fatal("the tab has not crashed")
	}
	from := count(other)
	run(500 * time.Millisecond)
	if n := count(other) - from; n < 5 || other.err != nil {
		t.Errorf("the worker answered %d times after the crash; the tab shows %v", n, other.err)
	}
}

// A closed tab leaves no goroutine behind.
func TestClosedTabLeavesNothing(t *testing.T) {
	win, run, _ := twoTabs(t, `<!doctype html><title>bad</title><iframe src=/good></iframe><script>
		for (let i = 0; i < 4; i++) new Worker(URL.createObjectURL(new Blob(["for (;;) ;"])));
		setInterval(() => fetch("/good?" + Math.random()), 5); setTimeout(() => { for (;;) ; }, 300)</script>`, nil)
	r := win.tabs[1].renderer.Load()
	if n := r.runs.Load(); n < 5 {
		t.Errorf("%d goroutines, want at least those of the page and its workers", n)
	}
	win.closeTab(1)
	for end := time.Now().Add(3 * time.Second); r.runs.Load() > 0 && time.Now().Before(end); {
		run(20 * time.Millisecond)
	}
	if n := r.runs.Load(); n != 0 {
		t.Errorf("%d goroutines are left", n)
	}
}

// Many endless workers behind leave the shown tab its time.
func TestWorkersBesideAnotherTab(t *testing.T) {
	var said []string
	for tries := 0; len(said) < 3; tries++ { // other programs may take the processors away once, but workers that hold up the window do it each time
		if share := processors(); share < 0.5 {
			if tries == 10 {
				t.Skipf("other programs leave %.0f%% of the processors, so slow frames say nothing: %s", share*100, strings.Join(said, "; "))
			}
			time.Sleep(time.Second)
			continue
		}
		good := false
		t.Run("", func(t *testing.T) {
			alone, with, held := besides(t, `<!doctype html><title>bad</title><script>
				for (let i = 0; i < 64; i++) new Worker(URL.createObjectURL(new Blob(["for (;;) ;"])))</script>`)
			good = with >= alone/2 && held <= 0.25
			if share := processors(); !good && share < 0.5 {
				t.Logf("not counted: other programs leave %.0f%% of the processors", share*100)
			} else {
				said = append(said, fmt.Sprintf("the page counted %.0f times a second, and %.0f beside the workers; %.0f%% more of the time went into slow frames", alone, with, held*100))
			}
		})
		if good || t.Failed() {
			return
		}
	}
	t.Errorf("each time: %s", strings.Join(said, "\n"))
}

// processors is the part of the computer's processors that this program gets when
// it wants all of them. Two threads of one core count as less than two.
func processors() float64 {
	n := runtime.GOMAXPROCS(0)
	work := func(d time.Duration) (turns float64) {
		x := 1.0
		for begun := time.Now(); time.Since(begun) < d; turns++ {
			for range 10000 {
				x = x*1.0000001 + 1e-9
			}
		}
		if x == 0 {
			return 0
		}
		return turns / d.Seconds()
	}
	alone := 0.0
	for range 10 {
		alone = max(alone, work(5*time.Millisecond))
	}
	each := make([]float64, n)
	var wg sync.WaitGroup
	for i := range each {
		wg.Go(func() { each[i] = work(300 * time.Millisecond) })
	}
	wg.Wait()
	all := 0.0
	for _, x := range each {
		all += x
	}
	return all / alone / float64(n)
}

// A tab that fills the memory loses its page, at limits.script_memory_megabytes
// or half of the computer's.
func TestRowOfScriptMemory(t *testing.T) {
	const gb = 1 << 30
	m := mode.Chromium()
	for _, c := range []struct {
		m          *mode.Mode
		limit, all uint64
	}{
		{nil, 0, 0},
		{m, 0, 0},
		{m.On(mode.Computer{Memory: 4 * gb}), 2 * gb, 3 * gb},
		{m.On(mode.Computer{Memory: 32 * gb}), 4 * gb, 24 * gb},
		{m.On(mode.Computer{Memory: 32 * gb}).With("limits.script_memory_megabytes", "300"), 300 << 20, 24 * gb},
	} {
		if limit, all := c.m.ScriptMemory(); limit != c.limit || all != c.all {
			t.Errorf("%d and %d bytes, want %d and %d", limit, all, c.limit, c.all)
		}
	}
	win, run, count := twoTabs(t, `<!doctype html><title>bad</title><script>
		setTimeout(() => { const a = []; for (;;) a.push({ a }) }, 100)</script>`, func(o *Options) {
		f := o.Fetcher
		if f == nil {
			f = fetch.New()
			o.Fetcher = f
		}
		f.SetMode(m.On(mode.Computer{Memory: 32 * gb}).With("limits.script_memory_megabytes", "256"))
	})
	good, bad := win.tabs[0], win.tabs[1]
	for end := time.Now().Add(15 * time.Second); bad.err == nil && time.Now().Before(end); {
		run(20 * time.Millisecond)
	}
	if bad.err != share.ErrMemory {
		t.Fatalf("the tab shows %v", bad.err)
	}
	from := count(good)
	run(300 * time.Millisecond)
	if good.err != nil || count(good) == from {
		t.Errorf("the other tab has stopped: %v", good.err)
	}
}

// Pages kept for Back go with the crash of their tab, and Back loads them again.
func TestCrashDropsKeptPages(t *testing.T) {
	_, b := keptSite(t)
	w := b.win.tab()
	w.navigate("https://app.test/b", true)
	b.title("b0-")
	if len(w.kept) != 1 {
		t.Fatalf("%d pages are kept, want 1", len(w.kept))
	}
	w.navigate("chrome://crash", true)
	for end := time.Now().Add(5 * time.Second); w.err == nil && time.Now().Before(end); time.Sleep(time.Millisecond) {
		b.frame()
	}
	if _, gone := lost(w.err); !gone || len(w.kept) != 0 {
		t.Fatalf("the tab shows %v and keeps %d pages", w.err, len(w.kept))
	}
	w.goBack(-1)
	b.title("a0-")
}
