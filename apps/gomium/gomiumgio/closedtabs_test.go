package gomiumgio

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/fetch"
)

func (r *settingsRig) press(name key.Name, mods key.Modifiers) {
	r.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	r.run()
}

func (r *settingsRig) mouse(x, y float32, b pointer.Buttons) {
	r.pointer(pointer.Move, x, y, 0)
	r.pointer(pointer.Press, x, y, b)
	r.pointer(pointer.Release, x, y, 0)
	r.run()
}

func manyPages(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.HasPrefix(q.URL.Path, "/file") {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="`+strings.TrimPrefix(q.URL.Path, "/")+`.zip"`)
			fmt.Fprint(w, "PK")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><title>%s</title><body style="height:5000px"><script>history.state === null && history.replaceState({at: %q}, "")</script>`, q.URL.Path, q.URL.Path)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Ctrl+Shift+T opens what was closed last again: in its place, with its history
// to both sides, history.state and how far down it was.
func TestReopenTabs(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	for _, at := range []string{"/b", "/c"} {
		win.tab().navigate(srv.URL+at, true)
		r.run()
	}
	win.tab().goBack(-1)
	r.run()
	win.tab().scrollWebBy(700)
	win.OpenTab(srv.URL+"/second", true)
	r.run()
	r.press("T", key.ModShortcut|key.ModShift)
	if win.Tabs() != 2 {
		t.Fatalf("%d tabs with nothing closed", win.Tabs())
	}
	win.selectTab(0)
	r.press("W", key.ModShortcut)
	win.openTab(HomeURL, true)
	r.run()
	r.press("W", key.ModShortcut) // a new tab page doesn't count
	if win.Tabs() != 1 || win.tab().currentURL() != srv.URL+"/second" {
		t.Fatal(win.addresses())
	}
	r.press("T", key.ModShortcut|key.ModShift)
	tab := win.tab()
	if win.Tabs() != 2 || win.cur != 0 || tab.currentURL() != srv.URL+"/b" || !tab.can(-1) || !tab.can(1) {
		t.Fatalf("tab %d of %v", win.cur, win.addresses())
	}
	if got := r.eval(`history.state.at + " " + history.length + " " + scrollY`); got != "/b 3 700" {
		t.Errorf("the page has %s", got)
	}
	tab.goBack(1)
	r.run()
	if got := tab.currentURL(); got != srv.URL+"/c" {
		t.Errorf("forward leads to %s", got)
	}
	r.press("T", key.ModShortcut|key.ModShift)
	if win.Tabs() != 2 {
		t.Errorf("once more: %v", win.addresses())
	}
}

// The right button opens the menu of a tab, and the middle one closes it.
func TestTabMenu(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	for _, at := range []string{"/b", "/c", "/d"} {
		win.openTab(srv.URL+at, true)
	}
	r.run()
	open := func(i int) {
		c := win.tabs[i].other.area
		r.mouse(float32(c.Min.X+40), float32(c.Min.Y+10), pointer.ButtonSecondary)
	}
	pick := func(label string) {
		t.Helper()
		for i := range win.menu.items {
			if it := win.menu.items[i]; it.label == label && !it.off {
				win.menu.clicks[i].Click()
				r.run()
				return
			}
		}
		t.Fatalf("%s isn't in the menu %v", label, win.menu.items)
	}
	paths := func() string {
		return strings.ReplaceAll(strings.Join(win.addresses(), " "), srv.URL, "") + fmt.Sprint(" ", win.cur)
	}
	open(1)
	pick("Duplicate")
	if got := paths(); got != "/a /b /b /c /d 2" {
		t.Errorf("Duplicate: %s", got)
	}
	open(3)
	pick("Close tabs to the right")
	if got := paths(); got != "/a /b /b /c 2" {
		t.Errorf("Close tabs to the right: %s", got)
	}
	open(0)
	pick("New tab to the right")
	if got := paths(); got != "/a chrome://newtab /b /b /c 1" {
		t.Errorf("New tab to the right: %s", got)
	}
	c := win.tabs[1].other.area
	r.mouse(float32(c.Min.X+40), float32(c.Min.Y+10), pointer.ButtonTertiary)
	if win.Tabs() != 4 {
		t.Errorf("the middle button: %s", paths())
	}
	open(1)
	pick("Close other tabs")
	if got := paths(); got != "/b 0" {
		t.Errorf("Close other tabs: %s", got)
	}
}

// A window that closes can be opened again with all of its tabs, from another.
func TestReopenWindow(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	var all Profiles
	var opened []*settingsRig
	var open func(target string, incognito bool, made func(*Window))
	open = func(target string, _ bool, made func(*Window)) {
		var closed bool
		opt := localOptions(&closed)
		opt.Store, opt.NewWindow = st, open
		opt.Profile = all.Use("", func() *fetch.Fetcher { return &fetch.Fetcher{} })
		r := &settingsRig{newRig(image.Pt(1264, 892)), t, New(theme(), opt, target)}
		if made != nil {
			made(r.win)
		}
		r.run()
		opened = append(opened, r)
	}
	open(srv.URL+"/a", false, nil)
	opened[0].press("N", key.ModShortcut)
	if len(opened) != 2 || !isHomeURL(opened[1].win.tab().currentURL()) {
		t.Fatalf("%d windows", len(opened))
	}
	two := opened[1].win
	two.tab().navigate(srv.URL+"/b", true)
	two.openTab(srv.URL+"/c", true)
	two.openTab(srv.URL+"/d", true)
	two.selectTab(1)
	opened[1].run()
	two.Closed()
	if it := opened[0].win.reopenItem(); it.off || it.label != "R&eopen closed window" {
		t.Errorf("the menu has %+v", it)
	}
	opened[0].press("T", key.ModShortcut|key.ModShift)
	if len(opened) != 3 {
		t.Fatalf("%d windows", len(opened))
	}
	got := opened[2].win
	if s := strings.ReplaceAll(strings.Join(got.addresses(), " "), srv.URL, ""); s != "/b /c /d" || got.cur != 1 {
		t.Errorf("the window has %s, tab %d", s, got.cur)
	}
	got.Closed()
	opened[0].win.Closed()
}

// chrome://downloads has what was saved and what wasn't, and its controls do
// what they say.
func TestDownloadsPage(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/a")
	win := r.win
	there, shown := true, ""
	files := &FileManager{Exists: func(string) bool { return there }, Show: func(p string) error { shown = p; return nil }}
	win.opt.Files = files
	win.opt.SaveDownload = func(_ context.Context, name string, _ []byte) (string, error) { return "/Downloads/" + name, nil }
	win.tab().opt = win.opt
	for _, at := range []string{"/file1", "/file2"} {
		win.tab().navigate(srv.URL+at, true)
		r.run()
	}
	down := key.ModShortcut
	if onMac {
		down |= key.ModShift
	}
	r.press("J", down)
	const names = `[...document.querySelectorAll("h2, .item:not([hidden]) .name")].map((e) => e.innerText.trim()).join("|")`
	if got := r.eval(names); win.Tabs() != 2 || win.tab().currentURL() != DownloadsURL || got != "Today|file2.zip|file1.zip" {
		t.Fatalf("%v: %s", win.addresses(), got)
	}
	r.do(`search.value = "file1"; search.dispatchEvent(new Event("input"))`)
	if got := r.eval(names); got != "Today|file1.zip" {
		t.Errorf("a search finds %s", got)
	}
	r.do(`document.querySelector(".folder").click()`)
	if !strings.HasSuffix(shown, "file2.zip") {
		t.Errorf("the folder of %q was opened", shown)
	}
	r.do(`document.querySelector(".remove").click()`)
	if got := r.eval(names); got != "Today|file1.zip" {
		t.Errorf("without the first: %s", got)
	}
	there = false
	win.tab().reload()
	r.run()
	if got := r.eval(names); got != "Today|file1.zipDeleted" && got != "Today|file1.zip Deleted" {
		t.Errorf("a file that is gone: %s", got)
	}
	r.do(`document.getElementById("clear").click()`)
	if got := r.eval(`document.getElementById("none").innerText.trim() + document.querySelectorAll(".item").length`); got != "Files you download appear here0" {
		t.Errorf("cleared: %s", got)
	}
	win.tab().navigate(srv.URL+"/a", true)
	r.run()
	win.tab().navigate(downloadsDo+"clear", true)
	r.run()
	if got := win.tab().currentURL(); got != HomeURL {
		t.Errorf("from another page it leads to %s", got)
	}
}

func TestDayOf(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 30, 0, 0, time.UTC)
	for ago, want := range map[time.Duration]string{0: "Today", time.Hour: "Yesterday", 25 * time.Hour: "December 22, 2026", -48 * time.Hour: "December 26, 2026"} {
		if got := dayOf(now.Add(-ago), now); got != want {
			t.Errorf("%s ago is %s, not %s", ago, got, want)
		}
	}
}

// Right-clicking the empty tab strip opens the strip menu with New tab,
// Reopen closed tab, and Bookmark all tabs.
func TestStripMenu(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, srv.URL+"/a")
	win := r.win
	win.openTab(srv.URL+"/b", true)
	r.run()
	rightClickStrip := func() {
		a := win.stripOther.area
		if a.Empty() {
			t.Fatal("empty strip area not recorded")
		}
		r.mouse(float32(a.Min.X+20), float32(a.Min.Y+15), pointer.ButtonSecondary)
	}
	rightClickStrip()
	if got := win.menu.labels(); got != "New tab|(Reopen closed tab)|Bookmark all tabs..." {
		t.Fatalf("strip menu: %q", got)
	}
	if !win.menu.items[1].off {
		t.Error("Reopen closed tab should be disabled before any tab closes")
	}
	// Close /b, then reopen it from the empty strip menu.
	r.press(key.NameEscape, 0)
	win.closeTab(1)
	r.run()
	rightClickStrip()
	if win.menu.items[1].off {
		t.Fatal("Reopen closed tab should be enabled after closing /b")
	}
	r.pick("Reopen closed tab")
	if got := strings.ReplaceAll(strings.Join(win.addresses(), " "), srv.URL, ""); got != "/a /b" {
		t.Fatalf("after strip reopen: %s", got)
	}
	// Bookmark all tabs via the strip menu.
	rightClickStrip()
	r.pick("Bookmark all tabs...")
	if !win.IsBookmarked(srv.URL+"/a") || !win.IsBookmarked(srv.URL+"/b") {
		t.Errorf("expected both tabs bookmarked: a=%v b=%v", win.IsBookmarked(srv.URL+"/a"), win.IsBookmarked(srv.URL+"/b"))
	}
	// Reopen closed tab is also available on a tab's context menu.
	win.closeTab(1)
	r.run()
	c := win.tabs[0].other.area
	r.mouse(float32(c.Min.X+40), float32(c.Min.Y+10), pointer.ButtonSecondary)
	r.pick("Reopen closed tab")
	if got := strings.ReplaceAll(strings.Join(win.addresses(), " "), srv.URL, ""); got != "/a /b" {
		t.Fatalf("after tab menu reopen: %s", got)
	}
}

// Move tab to new window detaches a tab with its history without adding it to
// recentlyClosed.
func TestMoveTabToNewWindow(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	var all Profiles
	var opened []*settingsRig
	var open func(target string, incognito bool, made func(*Window))
	open = func(target string, _ bool, made func(*Window)) {
		var closed bool
		opt := localOptions(&closed)
		opt.Store, opt.NewWindow = st, open
		opt.Profile = all.Use("", func() *fetch.Fetcher { return &fetch.Fetcher{} })
		r := &settingsRig{newRig(image.Pt(1264, 892)), t, New(theme(), opt, target)}
		if made != nil {
			made(r.win)
		}
		r.run()
		opened = append(opened, r)
	}
	open(srv.URL+"/a", false, nil)
	win := opened[0].win
	win.openTab(srv.URL+"/b", true)
	opened[0].run()
	win.tab().navigate(srv.URL+"/c", true)
	opened[0].run()

	c := win.tabs[1].other.area
	opened[0].mouse(float32(c.Min.X+40), float32(c.Min.Y+10), pointer.ButtonSecondary)
	opened[0].pick("Move tab to new window")
	if len(opened) != 2 {
		t.Fatalf("got %d windows, want 2", len(opened))
	}
	if win.Tabs() != 1 || win.tab().currentURL() != srv.URL+"/a" {
		t.Errorf("source window has %v", win.addresses())
	}
	moved := opened[1].win
	if moved.Tabs() != 1 || moved.tab().currentURL() != srv.URL+"/c" || !moved.tab().can(-1) {
		t.Errorf("moved window has %v, canBack=%v", moved.addresses(), moved.tab().can(-1))
	}
	if n := len(win.profile.recentlyClosed()); n != 0 {
		t.Errorf("moving a tab should not record it as closed, got %d", n)
	}
	moved.Closed()
	win.Closed()
}

// Tabs reorder via Ctrl+Shift+PageUp/PageDown and by dragging, staying inside
// their pinned or unpinned section.
func TestReorderTabs(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/a")
	win := r.win
	for _, at := range []string{"/b", "/c"} {
		win.openTab(srv.URL+at, true)
	}
	r.run()
	paths := func() string {
		return strings.ReplaceAll(strings.Join(win.addresses(), " "), srv.URL, "") + fmt.Sprint(" ", win.cur)
	}
	// Move /c left twice with Ctrl+Shift+PageUp, then right once with Ctrl+Shift+PageDown.
	r.press(key.NamePageUp, key.ModCtrl|key.ModShift)
	if got := paths(); got != "/a /c /b 1" {
		t.Fatalf("PageUp 1: %s", got)
	}
	r.press(key.NamePageUp, key.ModCtrl|key.ModShift)
	if got := paths(); got != "/c /a /b 0" {
		t.Fatalf("PageUp 2: %s", got)
	}
	r.press(key.NamePageDown, key.ModCtrl|key.ModShift)
	if got := paths(); got != "/a /c /b 1" {
		t.Fatalf("PageDown: %s", got)
	}
	// Pinned boundary: pin /a, then /c cannot move left past /a.
	win.pin(0)
	r.run()
	r.press(key.NamePageUp, key.ModCtrl|key.ModShift)
	if got := paths(); got != "/a /c /b 1" {
		t.Fatalf("past pinned: %s", got)
	}
	// Drag /c right past /b's midpoint.
	cArea := win.tabs[1].other.area
	bArea := win.tabs[2].other.area
	startX := float32((cArea.Min.X + cArea.Max.X) / 2)
	endX := float32(bArea.Max.X - 10)
	y := float32((cArea.Min.Y + cArea.Max.Y) / 2)
	r.pointer(pointer.Move, startX, y, 0)
	r.pointer(pointer.Press, startX, y, pointer.ButtonPrimary)
	r.pointer(pointer.Move, endX, y, pointer.ButtonPrimary)
	r.pointer(pointer.Release, endX, y, 0)
	r.run()
	if got := paths(); got != "/a /b /c 2" {
		t.Errorf("drag right: %s", got)
	}
}

