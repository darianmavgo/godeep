package gomiumgio

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func (m *menuState) labels() string {
	var out []string
	for _, it := range m.items {
		s, _ := mnemonic(it.label)
		if it.off {
			s = "(" + s + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, "|")
}

func (r *settingsRig) appMenu() *menuState {
	r.t.Helper()
	r.win.tab().menuBtn.Click()
	r.run()
	m := &r.win.menu
	if len(m.items) == 0 {
		r.t.Fatal("no menu")
	}
	return m
}

// pick clicks on the item of the innermost menu that is called label.
func (r *settingsRig) pick(label string) {
	r.t.Helper()
	m := r.win.menu.last()
	i := slices.IndexFunc(m.items, func(it menuItem) bool { s, _ := mnemonic(it.label); return s == label })
	if i < 0 {
		r.t.Fatalf("%q isn't in %s", label, m.labels())
	}
	at := m.rows[i].Min.Add(m.rows[i].Size().Div(2))
	r.click(float32(at.X), float32(at.Y))
	r.run()
}

func TestAppMenu(t *testing.T) {
	if onMac {
		t.Skip("the keys and names here are those of Windows")
	}
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/a")
	win := r.win
	want := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %s\nwant %s", what, got, want)
		}
	}
	m := r.appMenu()
	want("the menu", m.labels(), "New tab|(New window)|(New Incognito window)|Your Gomium|Passwords and autofill|History|Downloads|Bookmarks and lists|Delete browsing data...|Zoom|Save and share|Find, edit, and more tools|Exit|Settings|About Gomium")

	// Keys: into a menu and out again, and no farther.
	r.press("H", 0)
	want("H", m.last().labels(), "Open history page")
	r.press(key.NameLeftArrow, 0)
	if m.child != nil || len(m.items) == 0 || m.hot != 5 {
		t.Errorf("after ←: child %v, marked %d", m.child != nil, m.hot)
	}
	r.press(key.NameDownArrow, 0)
	r.press(key.NameDownArrow, 0)
	r.press(key.NameRightArrow, 0)
	want("→", m.last().labels(), "Bookmark this tab...|Bookmark all tabs...|Show bookmark bar|Open bookmark manager|Other bookmarks")
	r.press(key.NameEscape, 0)
	r.press(key.NameEscape, 0)
	if len(m.items) != 0 {
		t.Error("Escape twice leaves the menu")
	}

	// The mouse opens a menu when it rests, and another one closes it.
	r.appMenu()
	over := func(i int) {
		p := m.rows[i].Min.Add(m.rows[i].Size().Div(2))
		r.pointer(pointer.Move, float32(p.X), float32(p.Y), 0)
		r.run()
	}
	over(11)
	if m.child != nil {
		t.Error("it opens at once")
	}
	for range 30 {
		r.frame(16*time.Millisecond, win.Frame)
	}
	want("rested", m.last().labels(), "Find|Cut|Copy|Paste|More tools|Tab search|Developer tools")
	if a, b := m.area, m.child.area; b.Max.X != a.Min.X+3 { // no room at the right
		t.Errorf("the menus are at %v and %v", a, b)
	}
	over(6)
	for range 30 {
		r.frame(16*time.Millisecond, win.Frame)
	}
	if m.child != nil {
		t.Error("the other item leaves it open")
	}

	// The zoom keeps the menu open.
	for i, percent := range []int{90, 100, 110} {
		if i > 0 {
			m.zoomBtn[1].Click()
		} else {
			m.zoomBtn[0].Click()
		}
		r.run()
		if got := win.tab().ZoomPercent(); got != percent || len(m.items) == 0 {
			t.Errorf("zoom %d, want %d; open %v", got, percent, len(m.items) != 0)
		}
	}
	r.pick("New tab")
	if win.Tabs() != 2 || !r.router.Source().Focused(&win.tab().bar) {
		t.Errorf("%d tabs, address field %v", win.Tabs(), r.router.Source().Focused(&win.tab().bar))
	}

	// Closed tabs.
	for _, p := range []string{"/b", "/c"} {
		win.tab().navigate(srv.URL+p, true)
		r.run()
		win.closeTab(win.cur)
		win.openTab(HomeURL, true)
		r.run()
	}
	r.appMenu()
	r.pick("History")
	titles := strings.Split(m.last().labels(), "|")
	if len(titles) != 4 || m.last().items[2].keys != "Ctrl+Shift+T" || m.last().items[2].site != srv.URL+"/c" {
		t.Fatalf("closed: %q", titles)
	}
	r.pick(titles[3])
	if got := win.tab().currentURL(); got != srv.URL+"/b" || len(win.profile.recentlyClosed()) != 1 {
		t.Errorf("reopened %s, %d left", got, len(win.profile.recentlyClosed()))
	}

	// Bookmarks, and those in a folder.
	r.appMenu()
	r.pick("Bookmarks and lists")
	r.pick("Bookmark this tab...")
	if !win.IsBookmarked(srv.URL + "/b") {
		t.Error("no bookmark")
	}
	if err := win.editMarks(func(root *settings.WebBookmarkNode) error {
		root.Children[1].Children = []*settings.WebBookmarkNode{{Title: "R&D", URL: srv.URL + "/d"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.run()
	r.appMenu()
	r.pick("Bookmarks and lists")
	r.pick("Other bookmarks")
	r.pick("R&D")
	if got := win.tab().currentURL(); got != srv.URL+"/d" {
		t.Errorf("the bookmark went to %s", got)
	}
}

// What is typed in the menu's field finds commands, bookmarks and closed tabs.
func TestMenuSearch(t *testing.T) {
	if onMac {
		t.Skip("the keys here are those of Windows")
	}
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	if err := win.editMarks(func(root *settings.WebBookmarkNode) error {
		root.Children[0].Children = []*settings.WebBookmarkNode{{Title: "Zoo of Zurich", URL: "https://zoo.test/x"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.run()
	m := r.appMenu()
	whole := m.labels()
	r.router.Source().Execute(key.FocusCmd{Tag: &m.input})
	r.run()
	find := func(q, want string) {
		t.Helper()
		r.router.Queue(key.SelectionEvent{Start: 0, End: m.input.Len()}, key.EditEvent{Range: key.Range{Start: 0, End: m.input.Len()}, Text: q})
		r.run()
		if got := m.labels(); got != want {
			t.Errorf("%q finds %s\nwant %s", q, got, want)
		}
	}
	find("z", whole)
	find("zoo", "Make text larger|Make text smaller|Bookmarks|Zoo of Zurich")
	find("downlo", "Downloads|Save page as...")
	find("inspect", "Developer tools")
	find("qqqq", "(No search results found)")
	find("", whole)
	find("text larger", "Make text larger")
	r.press(key.NameDownArrow, 0)
	r.press(key.NameReturn, 0)
	if got := win.tab().ZoomPercent(); got != 110 || len(m.items) != 0 {
		t.Errorf("zoom %d, open %v", got, len(m.items) != 0)
	}
	m = r.appMenu()
	if m.found || m.input.Len() != 0 {
		t.Error("the menu still has what was searched for")
	}
}

// "Exit" closes all windows of a profile, each in its own frame.
func TestExit(t *testing.T) {
	if onMac {
		t.Skip("a Mac has it in its own menu")
	}
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), manyPages(t).URL+"/a")
	closed := 0
	r.win.opt.Close = func() { closed++ }
	r.run()
	if closed != 0 {
		t.Fatal("it closed by itself")
	}
	r.appMenu()
	r.pick("Exit")
	r.run()
	if closed != 1 {
		t.Errorf("closed %d times", closed)
	}
}

// A closed window's tabs can come back one by one.
func TestReopenFromWindow(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	win.openTab(srv.URL+"/b", true)
	r.run()
	win.openTab(srv.URL+"/c", true)
	r.run()
	win.closingAll()
	win.closeTab(2)
	win.closeTab(1)
	r.run()
	r.appMenu()
	r.pick("History")
	r.pick("3 tabs")
	in := win.menu.last()
	if len(in.items) != 4 || in.items[2].site != srv.URL+"/b" {
		t.Fatalf("the window has %s", in.labels())
	}
	label, _ := mnemonic(in.items[2].label)
	r.pick(label)
	if got := win.tab().currentURL(); got != srv.URL+"/b" || win.Tabs() != 2 {
		t.Errorf("%d tabs, %s", win.Tabs(), got)
	}
	if e := win.profile.recentlyClosed(); len(e[0].tabs) != 2 || !e[0].window {
		t.Errorf("left: %+v", e[0])
	}
}

// F11 gives the page the whole window until it is pressed again, or someone
// else ends it.
func TestPersonFullScreen(t *testing.T) {
	if onMac {
		t.Skip("another key there")
	}
	on := false
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), manyPages(t).URL+"/a")
	win := r.win
	win.opt.Fullscreen = &Fullscreen{Set: func(v bool) { on = v }, On: func() bool { return on }}
	check := func(what string, full bool) {
		t.Helper()
		r.run()
		if y := win.tab().viewY; on != full || (y == 0) != full {
			t.Errorf("%s: full screen %v, the page begins at %d", what, on, y)
		}
	}
	check("before", false)
	r.press(key.NameF11, 0)
	check("F11", true)
	r.press(key.NameF11, 0)
	check("F11 again", false)
	r.appMenu()
	win.menu.zoomBtn[2].Click()
	check("the menu", true)
	on = false
	check("ended by the system", false)
}
