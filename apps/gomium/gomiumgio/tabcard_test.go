package gomiumgio

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestTabCard(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	win.openTab(srv.URL+"/b", false)
	r.run()
	c := &win.card
	rest := func(ms int) {
		for range ms / 16 {
			r.frame(16*time.Millisecond, win.Frame)
		}
	}
	r.pointer(pointer.Move, 100, 20, 0)
	rest(1100)
	if c.shown != nil {
		t.Error("a wide tab's card comes before 1.3 s")
	}
	rest(400)
	if c.shown != win.tabs[0] || c.area.Min.X != 40 || c.area.Dx() != 232 {
		t.Fatalf("the card: %v at %v", c.shown != nil, c.area)
	}
	r.pointer(pointer.Move, 300, 20, 0)
	rest(48)
	if c.shown != win.tabs[1] || c.area.Min.X != 40+232 {
		t.Errorf("the next tab's card doesn't come at once: %v", c.area)
	}
	r.click(300, 20)
	rest(2000)
	if c.shown != nil {
		t.Error("the card stays after a click")
	}
	r.pointer(pointer.Move, 600, 500, 0)
	rest(48)
	if c.over != nil {
		t.Error("the mouse is on no tab")
	}
	for _, d := range []struct{ tab, ms int }{{40, 300}, {60, 588}, {231, 799}, {232, 1300}} {
		if got := cardDelay(d.tab, 40, 232).Milliseconds(); got < int64(d.ms)-2 || got > int64(d.ms)+2 {
			t.Errorf("a tab %d wide: %d ms, want %d", d.tab, got, d.ms)
		}
	}
	for at, want := range map[string]string{"https://www.go.test/x": "go.test", "http://a.b.test:81/": "a.b.test:81", "chrome://settings/": "chrome://settings"} {
		if got := cardSite(at); got != want {
			t.Errorf("%s: %q", at, got)
		}
	}
}

func (r *settingsRig) tabMenu(x float32) {
	r.t.Helper()
	r.pointer(pointer.Move, x, 20, 0)
	r.pointer(pointer.Press, x, 20, pointer.ButtonSecondary)
	r.pointer(pointer.Release, x, 20, 0)
	r.run()
}

func TestPinnedTabs(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	for _, p := range []string{"/b", "/c"} {
		win.openTab(srv.URL+p, true)
		r.run()
	}
	order := func() string {
		var out []string
		for i, tb := range win.tabs {
			s := strings.TrimPrefix(tb.currentURL(), srv.URL+"/")
			if tb.pinned {
				s += "!"
			}
			if i == win.cur {
				s = "[" + s + "]"
			}
			out = append(out, s)
		}
		return strings.Join(out, " ")
	}
	want := func(what, want string) {
		t.Helper()
		if got := order(); got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	r.tabMenu(40 + 2*232 + 60)
	r.pick("Pin")
	want("pin c", "[c!] a b")
	r.tabMenu(40 + 40 + 232 + 60)
	r.pick("Pin")
	want("pin b", "[c!] b! a")
	win.openTab(srv.URL+"/d", true)
	r.run()
	want("a new tab", "c! b! [d] a")
	r.click(60, 20)
	r.run()
	want("a click on the small tab", "[c!] b! d a")
	r.tabMenu(60)
	r.pick("Close other tabs")
	want("close others", "[c!] b!")
	r.press(key.Name("T"), key.ModCtrl|key.ModShift)
	want("reopened", "c! b! [a]")
	r.tabMenu(60)
	r.pick("Unpin")
	want("unpin", "b! c [a]")
}

// The tab knows when its page is heard, and a muted site plays on in silence.
func TestTabSound(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/a")
	tab := r.win.tab()
	var play func(n int) float64 // the loudest of the next n samples
	tab.opt.Sound = func(ctx context.Context, next func() (float64, float64, bool)) error {
		play = func(n int) (most float64) {
			for range n {
				l, r, ok := next()
				if !ok {
					t.Error("the sound ended")
				}
				most = max(most, l, r)
			}
			return most
		}
		return nil
	}
	level := 0.0
	if err := tab.sound()(t.Context(), func() (float64, float64, bool) { return level, level / 2, true }); err != nil {
		t.Fatal(err)
	}
	icon := func() string {
		r.now = time.Now()
		return tab.soundIcon(r.gtx())
	}
	check := func(what string, wantLevel float64, wantIcon string) {
		t.Helper()
		if got := play(3 * soundSteps); got != wantLevel || icon() != wantIcon {
			t.Errorf("%s: %v %q, want %v %q", what, got, icon(), wantLevel, wantIcon)
		}
	}
	check("silence", 0, "")
	level = .5
	check("a tone", .5, "volumeup")
	r.tabMenu(100)
	r.pick("Mute site")
	check("muted", 0, "volumeoff")
	tab.heardOf.last.Store(time.Now().Add(-soundKept).UnixMilli())
	if got := icon(); got != "" {
		t.Errorf("long after the sound: %q", got)
	}
	r.win.Closed()
	again := openWith(t, st, srv.URL+"/a")
	again.tabMenu(100)
	again.pick("Unmute site")
	if got := fmt.Sprint(again.win.profile.state(t.Context(), srv.URL, siteSound)); got != "granted" {
		t.Errorf("unmuted: %s", got)
	}
}
