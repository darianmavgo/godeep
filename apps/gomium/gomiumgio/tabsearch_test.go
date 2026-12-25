package gomiumgio

import (
	"image"
	"slices"
	"testing"
	"time"

	"gioui.org/io/key"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestFoundTabs(t *testing.T) {
	all := []foundItem{
		{title: "The big café", host: "a.test"},
		{title: "Decaf", host: "b.test"},
		{title: "Nothing", host: "c.test"},
		{title: "Tea", host: "cafe.test"},
		{title: "Cafe, a cafe", host: "d.test"},
	}
	var got []string
	for _, it := range foundTabs("CAFE", all) {
		got = append(got, it.title)
	}
	if want := []string{"Cafe, a cafe", "Tea", "The big café"}; !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
	if b := foundTabs("café", all[:1])[0].bold[0]; !slices.Equal(b, [][2]int{{8, 13}}) {
		t.Errorf("bold: %v", b)
	}
	for d, want := range map[time.Duration]string{-time.Second: "0 secs ago", time.Second: "1 sec ago", 59600 * time.Millisecond: "1 min ago", 100 * time.Second: "2 mins ago", 90 * time.Minute: "2 hours ago", 40 * time.Hour: "2 days ago"} {
		if got := ago(d); got != want {
			t.Errorf("%v is %q, want %q", d, got, want)
		}
	}
}

func TestTabSearch(t *testing.T) {
	srv := manyPages(t)
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), srv.URL+"/one")
	win := r.win
	r.now = time.Now()
	for _, at := range []string{"/two", "/three", "/gone"} {
		win.openTab(srv.URL+at, true)
		r.run()
	}
	win.closeTab(3)
	win.selectTab(1)
	r.run()
	f := &win.finder
	names := func() (out []string) {
		for _, it := range f.items {
			out = append(out, it.head+it.title)
		}
		return out
	}
	show := func() {
		t.Helper()
		r.press("A", key.ModCtrl|key.ModShift)
		r.run()
		if !f.open || !r.gtx().Focused(&f.input) {
			t.Fatalf("open %v, with the focus %v", f.open, r.gtx().Focused(&f.input))
		}
	}
	is := func(want ...string) {
		t.Helper()
		if got := names(); !slices.Equal(got, want) {
			t.Errorf("the list has %q, want %q", got, want)
		}
	}
	show()
	is("Open Tabs", "/three", "/one", "/two", "Recently Closed", "/gone")
	if f.sel != 1 {
		t.Errorf("row %d is chosen", f.sel)
	}
	r.press(key.NameUpArrow, 0) // over the end, and over the title
	r.run()
	if f.sel != 5 {
		t.Errorf("up from the first is %d", f.sel)
	}
	r.press(key.NameDownArrow, 0)
	r.run()
	r.press(key.NameDownArrow, 0)
	r.run()
	r.press(key.NameReturn, 0)
	r.run()
	if f.open || win.tab().title() != "/one" {
		t.Errorf("open %v, on %s", f.open, win.tab().title())
	}

	show()
	r.router.Queue(key.EditEvent{Text: "o"})
	r.run()
	is("Open Tabs", "/one", "/two", "Recently Closed", "/gone")
	r.router.Queue(key.EditEvent{Text: "zz"})
	r.run()
	if is(); f.sel != -1 {
		t.Errorf("row %d of none is chosen", f.sel)
	}
	r.press(key.NameEscape, 0)
	r.run()
	if f.open {
		t.Error("Escape leaves it open")
	}

	click := func(at image.Point) {
		r.click(float32(at.X), float32(at.Y))
		r.run()
	}
	middle := func(name string) image.Point {
		b := f.at[name]
		return b.Min.Add(b.Max).Div(2)
	}
	button := win.searchAt.Min.Add(win.searchAt.Max).Div(2)
	click(button)
	if !f.open {
		t.Fatal("the button doesn't open it")
	}
	click(image.Pt(f.at["Recently Closed"].Max.X-40, middle("Recently Closed").Y))
	is("Open Tabs", "/two", "/three", "/one", "Recently Closed")
	click(image.Pt(f.at["/two"].Max.X-32, middle("/two").Y))
	if is("Open Tabs", "/three", "/one", "Recently Closed"); len(win.tabs) != 2 || !f.open {
		t.Errorf("%d tabs, open %v", len(win.tabs), f.open)
	}
	click(button)
	if f.open {
		t.Error("the button doesn't close it")
	}
	click(button)
	click(image.Pt(f.at["Recently Closed"].Max.X-40, middle("Recently Closed").Y))
	click(middle("/gone"))
	if f.open || win.tab().title() != "/gone" {
		t.Errorf("open %v, on %s", f.open, win.tab().title())
	}
	click(button)
	click(image.Pt(900, 600))
	if f.open {
		t.Error("a click beside it leaves it open")
	}
}
