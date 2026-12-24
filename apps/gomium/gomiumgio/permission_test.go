package gomiumgio

import (
	"context"
	"image"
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
	"godeep/pkg/web/content"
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
