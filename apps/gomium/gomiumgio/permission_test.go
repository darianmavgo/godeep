package gomiumgio

import (
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

func TestPermissionQuestion(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	var closed bool
	opt := localOptions(&closed)
	opt.Store = st
	win := New(theme(), opt, HomeURL)
	t.Cleanup(win.Closed)
	settle(t, win)
	tab := win.tabs[0]
	var (
		router input.Router
		ops    op.Ops
		now    = time.Now()
	)
	frame := func() {
		ops.Reset()
		win.Frame(layout.Context{Ops: &ops, Now: now, Source: router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(900, 600))})
		router.Frame(&ops)
	}
	const site = "https://plant.test"
	ask := func(ctx context.Context, kinds ...string) <-chan bool {
		got := make(chan bool, 1)
		go func() { got <- tab.ask(ctx, site, kinds...) }()
		return got
	}
	// up waits for the question to be on the screen, or to be gone.
	up := func(want bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if frame(); (tab.asked.shown != nil) == want {
				frame()
				return
			}
		}
		t.Fatalf("question on the screen: %v, want %v", !want, want)
	}
	answered := func(got <-chan bool, want bool) {
		t.Helper()
		select {
		case ok := <-got:
			if ok != want {
				t.Errorf("allowed: %v, want %v", ok, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
		}
	}
	click := func(at image.Point) {
		p := f32.Pt(float32(at.X), float32(at.Y))
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p})
		frame()
		frame()
	}
	find := func(name string) image.Point {
		t.Helper()
		at, ok := tab.asked.at[name]
		if !ok {
			t.Fatalf("no button %q", name)
		}
		return at.Min.Add(at.Size().Div(2)).Add(image.Pt(0, int(stripH)))
	}

	// Two who ask for the same get one question, and one answer.
	a, b := ask(t.Context(), content.LocalNetwork), ask(t.Context(), content.LocalNetwork)
	up(true)
	for waiting := 0; waiting != 2; {
		win.answers.mu.Lock()
		waiting = tab.asked.shown.waiting
		win.answers.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
	click(find("Allow"))
	if tab.asked.shown == nil {
		t.Fatal("a click as the question came up answered it")
	}
	now = now.Add(time.Second)
	frame()
	click(find("Allow"))
	answered(a, true)
	answered(b, true)
	up(false)
	answered(ask(t.Context(), content.LocalNetwork), true) // not asked again

	c := ask(t.Context(), content.LoopbackNetwork)
	up(true)
	now = now.Add(time.Second)
	frame()
	// While a program gives the input, nothing answers it.
	program := true
	win.ensureFetcher().Automated = func(time.Time) bool { return program }
	click(find("Allow"))
	click(find("Block"))
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame()
	if tab.asked.shown == nil {
		t.Fatal("a program answered the question")
	}
	program = false
	click(find("Block"))
	answered(c, false)
	win.awaitHistory(t.Context())
	kept, err := st.WebSiteSettings(t.Context())
	if err != nil || len(kept) != 2 || kept[0].Site != site || kept[0].Answer != "allow" || kept[1].Answer != "block" {
		t.Errorf("kept: %+v %v", kept, err)
	}

	// Whoever leaves takes the question along.
	const other = "https://other.test"
	ctx, leave := context.WithCancel(t.Context())
	gone := make(chan bool, 1)
	go func() { gone <- tab.ask(ctx, other, content.LocalNetwork) }()
	up(true)
	leave()
	answered(gone, false)
	up(false)

	// Closed three times it is refused without a question.
	for i := range closedMost {
		if got := tab.permissions().Answer(other, content.LocalNetwork); got != "prompt" {
			t.Errorf("closed %d times: %s", i, got)
		}
		go func() { gone <- tab.ask(t.Context(), other, content.LocalNetwork) }()
		up(true)
		router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		frame()
		answered(gone, false)
		up(false)
	}
	if got := tab.permissions().Answer(other, content.LocalNetwork); got != "denied" {
		t.Errorf("closed %d times: %s", closedMost, got)
	}
	gone <- tab.ask(t.Context(), other, content.LocalNetwork)
	answered(gone, false)
	if s := stateOf(settings.WebSiteSetting{Closed: 3, Changed: now.Add(-8 * 24 * time.Hour)}, now); s != "prompt" {
		t.Errorf("a week later: %s", s)
	}
	if got := tab.permissions().Answer(site, "teleport"); got != "denied" {
		t.Errorf("an unknown kind: %s", got)
	}

	// The next window knows the answers.
	win2 := New(theme(), opt, HomeURL)
	t.Cleanup(win2.Closed)
	if got := win2.tabs[0].permissions().Answer(site, content.LoopbackNetwork); got != "denied" {
		t.Errorf("in another window: %s", got)
	}

	go tab.ask(t.Context(), "https://a-very-long-name.of-a-site.with-many-parts.and-more-of-them.example.plant.test", content.LocalNetwork, content.LoopbackNetwork)
	up(true)
	shot(t, win, "permission", image.Pt(900, 600))
}

// The camera's question has three answers; the one for this time isn't kept, and
// every answer can be taken back under the icon before the address.
func TestPermissionOfDevices(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	var closed bool
	opt := localOptions(&closed)
	opt.Store = st
	win := New(theme(), opt, HomeURL)
	t.Cleanup(win.Closed)
	settle(t, win)
	tab := win.tabs[0]
	var (
		router input.Router
		ops    op.Ops
		now    = time.Now()
	)
	frame := func() {
		ops.Reset()
		win.Frame(layout.Context{Ops: &ops, Now: now, Source: router.Source(),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(900, 600))})
		router.Frame(&ops)
	}
	click := func(at map[string]image.Rectangle, name string) {
		t.Helper()
		r, ok := at[name]
		if !ok {
			t.Fatalf("no button %q in %v", name, at)
		}
		c := r.Min.Add(r.Size().Div(2)).Add(image.Pt(0, int(stripH)))
		p := f32.Pt(float32(c.X), float32(c.Y))
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p})
		frame()
		frame()
	}
	may := tab.permissions()
	// asks has the site ask, and answers.
	asks := func(site, button string, want bool, kinds ...string) {
		t.Helper()
		got := make(chan bool, 1)
		go func() { got <- tab.ask(t.Context(), site, kinds...) }()
		for end := time.Now().Add(5 * time.Second); tab.asked.shown == nil; time.Sleep(5 * time.Millisecond) {
			if frame(); time.Now().After(end) {
				t.Fatal("no question")
			}
		}
		frame()
		now = now.Add(time.Second)
		frame()
		if button == "Allow this time" {
			shot(t, win, "permission-devices", image.Pt(900, 600))
			frame()
		}
		click(tab.asked.at, button)
		select {
		case ok := <-got:
			if ok != want {
				t.Errorf("%s: allowed %v", button, ok)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
		}
	}
	const a, b, c = "https://a.test", "https://b.test", "https://c.test"
	asks(a, "Allow this time", true, content.Microphone, content.Camera)
	asks(b, "Never allow", false, content.Camera)
	asks(c, "Allow while visiting the site", true, content.Camera)
	for _, x := range []struct{ site, kind, want string }{{a, content.Camera, "granted"}, {a, content.Microphone, "granted"},
		{b, content.Camera, "denied"}, {b, content.Microphone, "prompt"}, {c, content.Camera, "granted"}} {
		if got := may.Answer(x.site, x.kind); got != x.want {
			t.Errorf("%s %s: %s, want %s", x.site, x.kind, got, x.want)
		}
	}
	win.awaitHistory(t.Context())
	if kept, err := st.WebSiteSettings(t.Context()); err != nil || len(kept) != 2 {
		t.Errorf("kept: %+v %v", kept, err)
	}

	// For this time: until nobody has used it for 5 minutes, and 16 hours at most.
	k := siteKind{a, content.Camera}
	g := win.answers.once[k]
	win.sweep(g.seen.Add(4 * time.Minute))
	if win.answers.once[k] == nil {
		t.Error("over after 4 minutes")
	}
	stopped := 0
	ended := may.Using(a, content.Camera, func() { stopped++ })
	win.sweep(g.seen.Add(time.Hour))
	if win.answers.once[k] == nil || win.answers.once[siteKind{a, content.Microphone}] != nil || stopped != 0 {
		t.Errorf("after an hour in use: %v, %d stopped", win.answers.once, stopped)
	}
	win.sweep(g.at.Add(onceMost))
	if win.answers.once[k] != nil || stopped != 1 {
		t.Errorf("after 16 hours: %v, %d stopped", win.answers.once, stopped)
	}
	ended()

	// Taking an answer back ends the use.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<title>Plant</title><p>Plant"))
	}))
	defer srv.Close()
	tab.navigate(srv.URL, true)
	settle(t, win)
	frame()
	site := siteOf(tab.currentURL())
	if site == "" {
		t.Fatalf("no site for %q", tab.currentURL())
	}
	win.tell(site, []string{content.Camera}, "allow")
	ended = may.Using(site, content.Camera, func() { stopped++ })
	frame()
	if tab.info.inUse != "Camera in use" {
		t.Errorf("the sign says %q", tab.info.inUse)
	}
	tab.showInfo()
	frame()
	shot(t, win, "permission-in-use", image.Pt(900, 600))
	frame()
	click(tab.info.at, content.Camera)
	if got := may.Answer(site, content.Camera); got != "denied" || stopped != 2 {
		t.Errorf("switched off: %s, %d stopped", got, stopped)
	}
	win.ensureFetcher().Automated = func(time.Time) bool { return true }
	frame()
	click(tab.info.at, content.Camera)
	if got := may.Answer(site, content.Camera); got != "denied" {
		t.Errorf("a program switched it on: %s", got)
	}
	win.ensureFetcher().Automated = nil
	ended()
	frame()
	if tab.info.inUse != "" {
		t.Errorf("the sign still says %q", tab.info.inUse)
	}
	click(tab.info.at, "Reset")
	if got := may.Answer(site, content.Camera); got != "prompt" {
		t.Errorf("reset: %s", got)
	}
}

// The rows of browser_settings say what counts before anybody answers.
func TestRowsOfPermissions(t *testing.T) {
	for kind, k := range permissionKinds {
		for value, want := range map[string]string{"ask": "prompt", "allow": "granted", "block": "denied"} {
			f := fetch.New()
			f.SetMode(mode.Chromium().With(k.setting, value))
			var closed bool
			opt := localOptions(&closed)
			opt.Fetcher = f
			win := New(theme(), opt, HomeURL)
			if got := win.tabs[0].permissions().Answer("https://plant.test", kind); got != want {
				t.Errorf("%s=%s: %s, want %s", k.setting, value, got, want)
			}
			win.Closed()
		}
	}
}
