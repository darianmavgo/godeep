package gomiumgio

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"godeep/pkg/web/dom"
)

// TestStartPageClicks uses the start page and the window's menus as a person
// does: by pointer and keys, on the window's own frames.
func TestStartPageClicks(t *testing.T) {
	st := settings.Open(memfs.New("GODEEPDATA"))
	var closed bool
	opt := localOptions(&closed)
	opt.Store = st
	customized := 0
	opt.OnCustomize = func() { customized++ }
	win := New(theme(), opt, HomeURL)
	t.Cleanup(win.Closed)
	settle(t, win)
	size := image.Pt(1264, 892)
	r := newRig(size)
	run := func() {
		for range 3 {
			r.frame(16*time.Millisecond, win.Frame)
		}
	}
	run()
	at := func(n *dom.Node) (float32, float32) {
		t.Helper()
		b := findBoxForNode(win.tab().web.box, n)
		if n == nil || b == nil || b.W <= 0 {
			t.Fatalf("%v has no box", n)
		}
		x, y := boxCenter(b)
		return float32(x), float32(y) + 87
	}
	id := func(s string) *dom.Node { return win.tab().web.page.Doc.ByID(s) }
	class := func(s string) *dom.Node {
		t.Helper()
		var found *dom.Node
		var walk func(*dom.Node)
		walk = func(n *dom.Node) {
			if found == nil && n.Type == dom.TypeElement && n.Get("class") == s {
				found = n
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(win.tab().web.page.Doc)
		if found == nil {
			t.Fatalf("no .%s", s)
		}
		return found
	}
	clickOn := func(n *dom.Node) {
		t.Helper()
		x, y := at(n)
		r.click(x, y)
		run()
		settle(t, win)
		run()
	}
	typeIn := func(n *dom.Node, s string) {
		t.Helper()
		clickOn(n)
		r.router.Queue(key.EditEvent{Text: s})
		run()
	}
	picture := func(name string) {
		if os.Getenv("GOMIUM_SHOTS") != "" {
			shot(t, win, name, size)
		}
	}
	names := func() string {
		var out []string
		tiles, err := startTiles(t.Context(), st, nil, 8)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range tiles {
			out = append(out, s.Name+" "+s.URL)
		}
		return strings.Join(out, ", ")
	}

	// Add shortcut: Cancel changes nothing, Done adds a tile.
	before := names()
	clickOn(id("add"))
	picture("click-dialog")
	typeIn(id("name"), "Nope")
	clickOn(id("cancel"))
	if got := names(); got != before {
		t.Fatalf("after Cancel: %q", got)
	}
	clickOn(id("add"))
	typeIn(id("name"), "Go")
	typeIn(id("url"), "go.dev")
	picture("click-dialog-filled")
	clickOn(id("done"))
	if got := names(); got != before+", Go https://go.dev" {
		t.Fatalf("after Done: %q", got)
	}

	// A tile's own menu: shown on hover, edits and removes.
	x, y := at(class("tile"))
	r.pointer(pointer.Move, x, y, 0)
	run()
	clickOn(class("more"))
	picture("click-tilemenu")
	clickOn(class("edit"))
	if got := id("url").Get("value"); !strings.Contains(got, "chromewebstore") {
		t.Errorf("Edit shortcut shows %q", got)
	}
	clickOn(id("cancel"))
	x, y = at(class("tile"))
	r.pointer(pointer.Move, x, y, 0)
	run()
	clickOn(class("more"))
	clickOn(class("remove"))
	if got := names(); got != "Go https://go.dev" {
		t.Errorf("after Remove: %q", got)
	}

	// Voice says it can't yet, and Customize asks the desktop for Settings.
	clickOn(id("voice"))
	if b := findBoxForNode(win.tab().web.box, id("toast")); b == nil || b.H <= 0 {
		t.Error("voice search says nothing")
	}
	clickOn(id("customize"))
	if customized != 1 {
		t.Errorf("Customize Gomium asked for Settings %d times", customized)
	}

	// The three menus of the window open, close on Escape and outside, and
	// do what they say.
	menu := func(name string, cx, cy float32) {
		t.Helper()
		r.click(cx, cy)
		run()
		if len(win.menu.items) == 0 {
			t.Fatalf("the %s menu did not open", name)
		}
		picture("click-menu-" + name)
	}
	item := func(label string) {
		t.Helper()
		m := &win.menu
		y := m.at.Y + 8
		for _, it := range m.items {
			if it.line {
				y += 17
			}
			if it.label == label {
				right := m.at.X
				if right < 0 {
					right += size.X
				} else {
					right += int(m.w)
				}
				r.click(float32(right-int(m.w)+30), float32(y+16))
				run()
				settle(t, win)
				run()
				if len(win.menu.items) != 0 {
					t.Errorf("%s left the menu open", label)
				}
				return
			}
			y += 32
		}
		t.Fatalf("no item %q", label)
	}
	menu("more", 1241, 63)
	r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	run()
	if len(win.menu.items) != 0 {
		t.Error("Escape left the menu open")
	}
	menu("account", 1205, 63)
	r.click(300, 700)
	run()
	if len(win.menu.items) != 0 {
		t.Error("a click outside left the menu open")
	}
	menu("more", 1241, 63)
	item("New &tab")
	if win.Tabs() != 2 {
		t.Fatalf("New tab made %d tabs", win.Tabs())
	}
	menu("more", 1241, 63)
	item("Developer tools")
	if !win.tab().devtools.open {
		t.Error("Developer tools did not open")
	}
	menu("more", 1241, 63)
	item("Settings")
	if got := win.tab().currentURL(); got != SettingsURL || win.Tabs() != 3 {
		t.Errorf("Settings opened %s in %d tabs", got, win.Tabs())
	}
	menu("account", 1205, 63)
	item("Bookmarks")
	if got := win.tab().currentURL(); got != BookmarksURL {
		t.Errorf("Bookmarks opened %q", got)
	}
	menu("tabsearch", 20, 20)
	item("New Tab")
	if win.cur != 0 {
		t.Errorf("tab search shows tab %d", win.cur)
	}

	// The search box opens what is typed in it.
	typeIn(id("q"), HistoryURL)
	r.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	run()
	settle(t, win)
	if got := win.tab().currentURL(); got != HistoryURL {
		t.Errorf("the search box opened %q", got)
	}
}

// TestToolbarPictures draws the new window around a web page, a table and
// many tabs, to look at with GOMIUM_SHOTS.
func TestToolbarPictures(t *testing.T) {
	dir := t.TempDir()
	page := filepath.Join(dir, "a.html")
	if err := os.WriteFile(page, []byte(`<!doctype html><title>A page with a rather long title</title><h1>Hello</h1><p>Text`), 0o644); err != nil {
		t.Fatal(err)
	}
	w := open(t, page).win
	for range 14 {
		w.openTab(page, true)
	}
	settle(t, w)
	shot(t, w, "click-manytabs", image.Pt(1000, 400))
	if w.Tabs() != 15 {
		t.Errorf("%d tabs", w.Tabs())
	}
}
