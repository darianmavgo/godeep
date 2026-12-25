package gomiumgio

import (
	"context"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func marksText(n *settings.WebBookmarkNode) string {
	var out []string
	for _, c := range n.Children {
		s := c.Title
		if c.URL == "" {
			s += "(" + marksText(c) + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

const (
	inList = `[...document.querySelectorAll(".item b")].map((e) => e.textContent).join(" ")`
	inTree = `[...document.querySelectorAll(".node .name")].map((e) => e.textContent + (e.parentNode.classList.contains("on") ? "*" : "")).join("|")`
)

// chrome://bookmarks shows the folders, and its controls do what they say.
func TestBookmarksPage(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	r := openWith(t, st, HomeURL)
	win := r.win
	for _, n := range []string{"a", "b", "c"} {
		win.toggleBookmark(srv.URL+"/"+n, n)
	}
	marksInBar(t, win)
	saved, file := "", ""
	win.opt.SaveDownload = func(_ context.Context, name string, data []byte) (string, error) {
		saved, file = name, string(data)
		return "/Downloads/" + name, nil
	}
	win.tab().opt = win.opt
	win.tab().navigate(BookmarksURL, true)
	r.run()
	want := func(what, bar, list string) {
		t.Helper()
		r.run()
		root, err := st.WebBookmarkTree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got := marksText(root.Children[0]); got != bar {
			t.Errorf("%s: the bar has %q, want %q", what, got, bar)
		}
		if got := r.eval(inList); got != list {
			t.Errorf("%s: the page shows %q, want %q", what, got, list)
		}
	}
	item := func(name string) string {
		return `[...document.querySelectorAll(".item")].find((e) => e.querySelector("b").textContent === "` + name + `")`
	}
	press := func(k, more string) {
		r.do(`document.dispatchEvent(new KeyboardEvent("keydown", {key: "` + k + `", bubbles: true` + more + `}))`)
	}
	want("at first", "a b c", "a b c")
	if got := r.eval(inTree); got != "Bookmarks bar*|Other bookmarks" {
		t.Errorf("the tree: %s", got)
	}

	// A new folder, and a bookmark put in it by cutting and pasting.
	r.do(`does.edit(null, here, true); id("name").value = "Sub"; edit.querySelector("form").requestSubmit()`)
	want("a new folder", "a b c Sub()", "a b c Sub")
	r.do(item("b") + `.click()`)
	press("x", ", ctrlKey: true")
	r.do(item("Sub") + `.dispatchEvent(new MouseEvent("dblclick", {bubbles: true}))`)
	press("v", ", ctrlKey: true")
	want("moved into the folder", "a c Sub(b)", "b")
	if got := r.eval(inTree); got != "Bookmarks bar|Sub*|Other bookmarks" {
		t.Errorf("the tree: %s", got)
	}

	// A copy, an edit and a deletion that is taken back.
	r.do(item("b") + `.click()`)
	press("c", ", ctrlKey: true")
	r.do(`document.querySelector('.node[data-id="1"]').click()`)
	press("v", ", ctrlKey: true")
	want("copied", "a c Sub(b) b", "a c Sub b")
	r.do(item("b") + `.click()`)
	press("F2", "")
	r.do(`id("name").value = "bee"; id("url").value = "bee.test/x"; edit.querySelector("form").requestSubmit()`)
	want("edited", "a c Sub(b) bee", "a c Sub bee")
	if !win.IsBookmarked("http://bee.test/x") || !win.IsBookmarked(srv.URL+"/b") {
		t.Error("the star doesn't know them")
	}
	r.do(item("Sub") + `.click()`)
	press("Delete", "")
	want("deleted", "a c bee", "a c bee")
	if got := r.eval(`toast.hidden + toast.innerText`); !strings.HasPrefix(got, "false'Sub' deleted") {
		t.Errorf("it says %q", got)
	}
	r.do(`id("undo").click()`)
	want("taken back", "a c Sub(b) bee", "a c Sub bee")

	// Sorting, searching and moving by dragging.
	r.do(`id("top").click(); menu.querySelector("button").click()`)
	want("sorted", "Sub(b) a bee c", "Sub a bee c")
	r.do(`search.value = "bee.TEST"; search.dispatchEvent(new Event("input"))`)
	if got := r.eval(inList); got != "bee" {
		t.Errorf("a search shows %q", got)
	}
	r.do(`search.value = ""; search.dispatchEvent(new Event("input"))`)
	r.do(`(() => {
		const at = (e, part) => { const r = e.getBoundingClientRect(); return {bubbles: true, clientX: r.x + 60, clientY: r.y + r.height * part}; };
		const from = ` + item("c") + `, to = ` + item("Sub") + `;
		from.dispatchEvent(new MouseEvent("mousedown", at(from, .5)));
		document.dispatchEvent(new MouseEvent("mousemove", at(to, .1)));
		document.dispatchEvent(new MouseEvent("mouseup", at(to, .1)));
	})()`)
	want("dragged to the top", "c Sub(b) a bee", "c Sub a bee")
	r.do(`tell("move", [["in", nodes.get(+` + item("Sub") + `.dataset.id).id], ["at", 0], ["id", ` + item("Sub") + `.dataset.id]])`)
	want("a folder in itself", "c Sub(b) a bee", "c Sub a bee")

	// The file for other browsers.
	r.do(`tell("export", [])`)
	if !strings.HasPrefix(saved, "bookmarks_") || !strings.Contains(file, `PERSONAL_TOOLBAR_FOLDER="true">Bookmarks bar</H3>`) || !strings.Contains(file, `<DT><A HREF="http://bee.test/x"`) {
		t.Errorf("saved %s: %s", saved, file)
	}

	// Another page can't.
	win.tab().navigate(srv.URL+"/a", true)
	r.run()
	r.do(`location.href = "chrome://bookmarks/sort?in=1"`)
	root, _ := st.WebBookmarkTree(t.Context())
	if got := marksText(root.Children[0]); got != "c Sub(b) a bee" {
		t.Errorf("a page changed the bookmarks: %s", got)
	}
}

// A folder of the bar shows what is in it.
func TestBookmarkBarFolder(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	if _, err := st.WebBookmarkEdit(t.Context(), func(root *settings.WebBookmarkNode) error {
		root.Children[0].Children = []*settings.WebBookmarkNode{{Title: "F", Children: []*settings.WebBookmarkNode{{Title: "Deep", Children: []*settings.WebBookmarkNode{{Title: "x", URL: srv.URL + "/b"}}}, {Title: "y", URL: srv.URL + "/c"}}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := openWith(t, st, HomeURL)
	win := r.win
	r.click(20, 100)
	r.run()
	if m := win.menu.items; len(m) != 2 || m[1].label != "y" {
		t.Fatalf("the folder's menu: %v", m)
	}
	r.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	r.run()
	r.pointer(pointer.Press, 20, 100, pointer.ButtonTertiary)
	r.pointer(pointer.Release, 20, 100, 0)
	r.run()
	if win.Tabs() != 2 || win.Tab(1).currentURL() != srv.URL+"/c" {
		t.Errorf("the middle button: %v", win.addresses())
	}
	r.pointer(pointer.Press, 20, 100, pointer.ButtonSecondary)
	r.pointer(pointer.Release, 20, 100, 0)
	r.run()
	r.router.Queue(key.Event{Name: "D", State: key.Press})
	r.run()
	if len(win.barNodes()) != 0 || win.IsBookmarked(srv.URL+"/c") {
		t.Errorf("after Delete the bar has %v", win.barNodes())
	}
}

// marksInBar moves the other bookmarks to the bar.
func marksInBar(t *testing.T, w *Window) {
	t.Helper()
	if err := w.editMarks(func(root *settings.WebBookmarkNode) error {
		bar, others := root.Children[0], root.Children[1]
		bar.Children, others.Children = append(bar.Children, others.Children...), nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.syncMarks()
}
