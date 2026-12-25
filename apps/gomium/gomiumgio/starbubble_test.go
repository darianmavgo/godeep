package gomiumgio

import (
	"fmt"
	"strings"
	"testing"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestStarBubble(t *testing.T) {
	srv := manyPages(t)
	st := settings.Open(memfs.New("GODEEPDATA"))
	if _, err := st.WebBookmarkEdit(t.Context(), func(root *settings.WebBookmarkNode) error {
		for i := range 7 {
			f := &settings.WebBookmarkNode{Title: fmt.Sprint("Folder ", i)}
			root.Children[1].Children = append(root.Children[1].Children, f)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r := openWith(t, st, srv.URL+"/a")
	win := r.win
	b := &win.starred
	tree := func() string {
		root, err := st.WebBookmarkTree(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range root.Marks() {
			_, in, _ := root.Find(m.ID)
			out = append(out, in.Title+": "+m.Title+" "+strings.TrimPrefix(m.URL, srv.URL))
		}
		return strings.Join(out, ", ")
	}
	check := func(what string, open bool, want string) {
		t.Helper()
		if got := tree(); got != want || (b.tab != nil) != open {
			t.Errorf("%s: open %v, %s; want %s", what, b.tab != nil, got, want)
		}
	}
	others := win.markRoot.Children[1].Title
	click := func(name string) {
		t.Helper()
		at := b.at[name]
		p := at.Min.Add(at.Max).Div(2)
		r.click(float32(p.X), float32(p.Y)+float32(stripH))
		r.run()
	}
	starAt := func() {
		o := win.tab().omni.rect
		r.click(float32(o.Max.X-20), float32(o.Min.Y+o.Dy()/2)+float32(stripH))
		r.run()
	}

	title := win.tab().title()
	starAt()
	check("the star", true, others+": "+title+" /a")
	if got := b.name.SelectedText(); !b.fresh || got != title {
		t.Errorf("new %v, marked %q", b.fresh, got)
	}
	b.name.SetText("Mine")
	click("folder")
	r.pick("Folder 0")
	if b.tab == nil {
		t.Fatal("the menu closed the bubble")
	}
	check("before Done", true, others+": "+title+" /a")
	click("done")
	check("Done", false, "Folder 0: Mine /a")

	r.press("D", key.ModShortcut)
	check("the key again", true, "Folder 0: Mine /a")
	if b.fresh {
		t.Error("it isn't new")
	}
	click("folder")
	for i := range win.menu.items {
		if win.menu.items[i].sub != nil {
			win.menu.open(i)
		}
	}
	r.run()
	r.pick("    Folder 6")
	r.press(key.NameEscape, 0)
	check("Escape keeps the change", false, "Folder 6: Mine /a")
	starAt()
	starAt()
	check("the star closes it", false, "Folder 6: Mine /a")
	starAt()
	click("remove")
	check("Remove", false, "")
	starAt()
	r.click(300, 600)
	r.run()
	check("a click beside it", false, others+": "+title+" /a")
	starAt()
	win.openTab(srv.URL+"/b", true)
	r.run()
	check("another tab", false, others+": "+title+" /a")
	r.press("D", key.ModShortcut)
	win.tab().navigate(HomeURL, true)
	r.run()
	if b.tab != nil {
		t.Error("it stays when the page goes")
	}
}
