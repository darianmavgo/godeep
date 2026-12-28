package gomiumgio

import (
	"context"
	"image"
	"image/color"
	"math"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/panel"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/dom"
)

// ntpBox is where Chromium 162's new tab page has an element, in a viewport
// of the case's size: getBoundingClientRect, read over DevTools from a real
// Chromium window on 2026-12-22 (chrome://newtab, a new profile).
type ntpBox struct {
	id         string
	x, y, w, h float64
	text       bool // its width and x follow the font, which godeep has not Segoe UI for
}

var ntpCases = []struct {
	name  string
	size  image.Point
	light bool
	boxes []ntpBox
	// colors at points of the page that are one flat color in Chromium
	flat map[image.Point]color.NRGBA
}{
	{"dark", image.Pt(1280, 800), false, []ntpBox{
		{"logo", 504, 132, 272, 92, false}, {"search", 267, 262, 746, 48, false}, {"q", 315, 262, 612, 48, false},
		{"voice", 927, 268, 36, 36, false}, {"lens", 967, 268, 36, 36, false},
		{"tile0", 528, 328, 112, 112, false}, {"icon0", 560, 344, 48, 48, false}, {"img0", 572, 356, 24, 24, false}, {"name0", 554.27, 408, 59.47, 16, true},
		{"tile1", 640, 328, 112, 112, false}, {"icon1", 671.98, 344, 48, 48, false},
		{"customize", 1084.02, 752, 179.98, 32, true},
	}, map[image.Point]color.NRGBA{{100, 500}: rgb(0x363840), {640, 270}: rgb(0xffffff), {565, 368}: rgb(0x22242a), {677, 368}: rgb(0x22242a), {1200, 757}: rgb(0x004a77)}},
	{"light", image.Pt(1280, 800), true, []ntpBox{
		{"logo", 504, 132, 272, 92, false}, {"search", 267, 262, 746, 48, false}, {"icon0", 560, 344, 48, 48, false}, {"icon1", 671.98, 344, 48, 48, false},
	}, map[image.Point]color.NRGBA{{100, 500}: rgb(0xffffff), {640, 270}: rgb(0xffffff), {565, 368}: rgb(0xedf2fa), {677, 368}: rgb(0xedf2fa), {1200, 757}: rgb(0xd3e3fd), {509, 170}: rgb(0x4285f4)}},
	{"narrow", image.Pt(700, 600), false, []ntpBox{
		{"logo", 214, 132, 272, 92, false}, {"search", 69.5, 262, 561, 48, false}, {"q", 117.5, 262, 427, 48, false},
		{"tile0", 238, 328, 112, 112, false}, {"icon0", 270, 344, 48, 48, false}, {"icon1", 381.98, 344, 48, 48, false},
		{"customize", 504.02, 552, 179.98, 32, true},
	}, map[image.Point]color.NRGBA{{50, 500}: rgb(0x363840), {350, 270}: rgb(0xffffff), {275, 368}: rgb(0x22242a)}},
}

func ntpNode(doc *dom.Node, id string) *dom.Node {
	nth := func(class string, n int) *dom.Node {
		var found *dom.Node
		var walk func(*dom.Node)
		walk = func(e *dom.Node) {
			if e.Type == dom.TypeElement && e.Get("class") == class {
				if n == 0 && found == nil {
					found = e
				}
				n--
			}
			for _, c := range e.Children {
				walk(c)
			}
		}
		walk(doc)
		return found
	}
	switch id {
	case "tile0":
		return nth("tile", 0)
	case "tile1":
		return nth("tile", 1)
	case "icon0":
		return nth("icon", 0)
	case "icon1":
		return nth("icon", 1)
	case "name0":
		return nth("name", 0)
	case "img0":
		return ancestorTag(nth("icon", 0).Children[0], "img")
	}
	return doc.ByID(id)
}

// TestStartPageLikeChromium holds the start page to Chromium's: every
// element within a pixel of where Chromium has it, in its colors.
func TestStartPageLikeChromium(t *testing.T) {
	for _, c := range ntpCases {
		t.Run(c.name, func(t *testing.T) {
			th := theme()
			if c.light {
				th = panel.Theme(rgb(0xffffff), rgb(0x202020), rgb(0x0b57d0), nil, nil)
			}
			var closed bool
			win := New(th, localOptions(&closed), HomeURL)
			t.Cleanup(win.Closed)
			settle(t, win)
			w := win.tab()
			if w.web.page == nil || len(w.web.page.JSErrors) > 0 || len(w.web.page.Warnings) > 0 {
				t.Fatalf("the page: %v %+v", w.err, w.web.page)
			}
			// The page under the window's own strip and bar.
			shot(t, win, "ntp-"+c.name, c.size.Add(image.Pt(0, 87)))
			img := w.PaintWebViewport(c.size, 1)
			for _, b := range c.boxes {
				n := ntpNode(w.web.page.Doc, b.id)
				if n == nil {
					t.Errorf("no %s", b.id)
					continue
				}
				got := findBoxForNode(w.web.box, n)
				if got == nil {
					t.Errorf("%s has no box", b.id)
					continue
				}
				off := func(a, b float64) bool { return math.Abs(a-b) > 1 }
				if off(got.Y, b.y) || off(got.H, b.h) || !b.text && (off(got.X, b.x) || off(got.W, b.w)) || b.text && off(got.X+got.W, b.x+b.w) && off(got.X+got.W/2, b.x+b.w/2) {
					t.Errorf("%s is at %.1f,%.1f %.1fx%.1f, Chromium's %.1f,%.1f %.1fx%.1f", b.id, got.X, got.Y, got.W, got.H, b.x, b.y, b.w, b.h)
				}
			}
			for p, want := range c.flat {
				if got := img.NRGBAAt(p.X, p.Y); got != want {
					t.Errorf("%v is %v, Chromium's %v", p, got, want)
				}
			}
			if w.bar.Text() != "" || w.title() != "New Tab" {
				t.Errorf("address %q, title %q", w.bar.Text(), w.title())
			}
		})
	}
}

// TestWindowLikeChromium holds the strip and the toolbar to the pixels of
// a Chromium window (1264 px inside its frame, same date).
func TestWindowLikeChromium(t *testing.T) {
	for _, c := range []struct {
		name  string
		light bool
		flat  map[image.Point]uint32
	}{
		{"window-dark", false, map[image.Point]uint32{{2, 20}: 0x1c1e22, {10, 20}: 0x363840, {60, 9}: 0x363840, {260, 30}: 0x363840, {280, 9}: 0x1c1e22,
			{600, 38}: 0x1c1e22, {600, 41}: 0x363840, {600, 47}: 0x22242a, {600, 78}: 0x22242a, {600, 82}: 0x363840, {600, 86}: 0x44474e, {600, 88}: 0x363840, {130, 63}: 0x363840, {1175, 63}: 0x22242a}},
		{"window-light", true, map[image.Point]uint32{{2, 20}: 0xd3e3fd, {10, 20}: 0xffffff, {60, 9}: 0xffffff, {280, 9}: 0xd3e3fd,
			{600, 41}: 0xffffff, {600, 47}: 0xedf2fa, {600, 78}: 0xedf2fa, {600, 86}: 0xe1e3e1, {130, 63}: 0xffffff}},
	} {
		th := theme()
		if c.light {
			th = panel.Theme(rgb(0xffffff), rgb(0x202020), rgb(0x0b57d0), nil, nil)
		}
		var closed bool
		win := New(th, localOptions(&closed), HomeURL)
		t.Cleanup(win.Closed)
		settle(t, win)
		img := shot(t, win, c.name, image.Pt(1264, 892))
		for p, want := range c.flat {
			if got := color.NRGBAModel.Convert(img.At(p.X, p.Y)); got != rgb(want) {
				t.Errorf("%s: %v is %v, Chromium's %06x", c.name, p, got, want)
			}
		}
	}
}

func TestStartPageShortcuts(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	tab := openWithStore(t, st, HomeURL)
	names := func() (out []string) {
		tiles, err := startTiles(t.Context(), st, nil, 8)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range tiles {
			out = append(out, s.Name+" "+s.URL)
		}
		return out
	}
	do := func(target string) { tab.navigate(target, true); settle(t, tab.win) }
	do(shortcutURL + "?op=save&old=&name=Go&url=go.dev")
	do(shortcutURL + "?op=save&old=https%3A%2F%2Fchromewebstore.google.com%2F&name=News&url=https%3A%2F%2Fnews.ycombinator.com")
	if got := names(); len(got) != 2 || got[0] != "News https://news.ycombinator.com" || got[1] != "Go https://go.dev" {
		t.Fatalf("saved %q", got)
	}
	do(shortcutURL + "?op=save&old=&name=x&url=javascript:alert(1)")
	do(shortcutURL + "?op=remove&old=https://go.dev")
	if got := names(); len(got) != 1 {
		t.Fatalf("after remove %q", got)
	}
	if !isHomeURL(tab.currentURL()) || len(tab.history) != 1 {
		t.Errorf("at %q, history %q", tab.currentURL(), tab.history)
	}
	// A web page can't change them.
	tab.web.page.URL = "https://example.com/"
	do(shortcutURL + "?op=remove&old=https://news.ycombinator.com")
	if got := names(); len(got) != 1 || !isHomeURL(tab.currentURL()) {
		t.Errorf("a web page removed a shortcut: %q", got)
	}
}

func TestMostVisited(t *testing.T) {
	got := mostVisited([]settings.WebHistoryEntry{
		{URL: "https://www.a.com/x", Title: "Ax", VisitCount: 1}, {URL: "https://a.com/", Title: "A", VisitCount: 3}, {URL: "https://b.com/", VisitCount: 5},
		{URL: "https://www.google.com/search?q=a&oq=a", VisitCount: 9}, {URL: "https://other.example/?q=a", VisitCount: 9}, {URL: "godeep.db", VisitCount: 9}, {URL: "https://c.com/", Title: "C", VisitCount: 1},
	}, 2)
	if len(got) != 2 || got[0] != (shortcut{"https://b.com/", "https://b.com/"}) || got[1] != (shortcut{"A", "https://a.com/"}) {
		t.Errorf("%+v", got)
	}
}

// A list that can't be read once was taken for none, and the next save put
// Chromium's first tile in its place.
func TestShortcutsThatCannotBeRead(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	mine := startPrefs{Custom: true, Shortcuts: []shortcut{{"Go", "https://go.dev"}}}
	if err := startTable(st).Put(t.Context(), "start", mine); err != nil {
		t.Fatal(err)
	}
	w := openWithStore(t, st, HomeURL)
	live := w.ctx
	late, cancel := context.WithCancel(live)
	cancel()
	w.ctx = late // reading takes too long
	if _, done := w.startPageAction(shortcutURL + "?op=save&old=&name=x&url=x.example"); !done {
		t.Error("nothing is said of the shortcut that wasn't saved")
	}
	w.ctx = live
	if tiles, err := startTiles(t.Context(), st, nil, 8); err != nil || len(tiles) != 1 || tiles[0] != mine.Shortcuts[0] {
		t.Errorf("the list is now %v, %v", tiles, err)
	}
}
