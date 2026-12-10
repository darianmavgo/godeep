package banquetframe

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gioui.org/cpurender"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

var nav = []Item{
	{Section: "Notes", Count: "3"},
	{Label: "Groceries", Detail: "eggs, milk", Key: "a", Active: true, Count: "2"},
	{Label: "Trip to Lisbon", Detail: "flights", Key: "b"},
	{Label: "Ideas", Key: "c"},
	{Section: "Trash", Count: "1"},
	{Label: "Old list", Key: "d"},
}

func TestFilter(t *testing.T) {
	keys := func(items []Item) (out []string) {
		for _, it := range items {
			if it.Section != "" {
				out = append(out, "#"+it.Section)
			} else {
				out = append(out, it.Key)
			}
		}
		return out
	}
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"", []string{"#Notes", "a", "b", "c", "#Trash", "d"}},
		{"  ", []string{"#Notes", "a", "b", "c", "#Trash", "d"}},
		{"MILK", []string{"#Notes", "a"}}, // a detail matches; Trash is left empty
		{"old", []string{"#Trash", "d"}},
		{"lisbon", []string{"#Notes", "b"}},
		{"zzz", nil},
	} {
		if got := keys(Filter(nav, c.q)); !slices.Equal(got, c.want) {
			t.Errorf("Filter(%q) = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestNeighbor(t *testing.T) {
	for _, c := range []struct {
		items []Item
		d     int
		want  int
	}{
		{nav, 1, 2},   // a → b
		{nav, -1, -1}, // a is the first
		{[]Item{{Section: "s"}, {Key: "x"}, {Section: "t"}, {Key: "y", Active: true}}, -1, 1}, // over a section
		{[]Item{{Section: "s"}, {Key: "x"}, {Label: "no key"}, {Key: "y"}}, 1, 1},             // none active: the first
		{[]Item{{Section: "s"}, {Key: "x"}, {Key: "y"}, {Label: "no key"}}, -1, 2},            // none active: the last pickable
		{nil, 1, -1},
	} {
		if got := Neighbor(c.items, c.d); got != c.want {
			t.Errorf("Neighbor(%v, %d) = %d, want %d", c.items, c.d, got, c.want)
		}
	}
}

func TestWithAccent(t *testing.T) {
	if got := Linux().WithAccent(RGB(0x1e66f5)).OnAccent; got != RGB(0xffffff) {
		t.Errorf("on a dark blue accent: %v, want white", got)
	}
	if got := Linux().WithAccent(RGB(0xffd60a)).OnAccent; got != RGB(0x111111) {
		t.Errorf("on yellow: %v, want near black", got)
	}
}

// harness runs a Frame through Gio's real input router and the CPU
// renderer, as a window does (pkg/gioapp).
type harness struct {
	t      *testing.T
	f      *Frame
	router input.Router
	ops    op.Ops
	size   image.Point
	evs    []Event
}

func newHarness(t *testing.T) *harness {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	f := New(th)
	f.Title = "Notes"
	f.Address = "notes/a"
	f.Placeholder = "Search, or notes/ID"
	f.Meta = "3 notes"
	f.Nav = slices.Clone(nav)
	f.Leading = []Button{{Key: "new", Label: "+"}}
	f.Trailing = []Button{{Key: "delete", Label: "Delete"}}
	f.Status = "Saved 12:04"
	f.StatusRight = "godeep.db"
	return &harness{t: t, f: f, size: image.Pt(900, 420)}
}

// frame runs one frame and keeps its events.
func (h *harness) frame() {
	h.ops.Reset()
	gtx := layout.Context{Ops: &h.ops, Now: time.Now(), Source: h.router.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(h.size)}
	h.evs = append(h.evs, h.f.Update(gtx)...)
	h.f.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return h.f.Label(gtx, "Groceries\n\neggs, milk", 15, h.f.Theme.Ink, font.Normal)
		})
	})
	h.router.Frame(&h.ops)
}

func (h *harness) take() []Event {
	e := h.evs
	h.evs = nil
	return e
}

func (h *harness) click(x, y float32) {
	p := f32.Pt(x, y)
	h.router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
	)
	h.frame()
}

func (h *harness) shot(name string) {
	var r cpurender.Renderer
	img := image.NewRGBA(image.Rectangle{Max: h.size})
	r.Render(img, &h.ops)
	if dir := os.Getenv("FRAME_SHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			h.t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			h.t.Fatal(err)
		}
	}
	// The navigator and the content are the Linux window's colours.
	if got := img.RGBAAt(5, 300); got != rgba(h.f.Theme.Side) {
		h.t.Errorf("navigator at (5,300) is %v, want %v", got, h.f.Theme.Side)
	}
	if got := img.RGBAAt(880, 300); got != rgba(h.f.Theme.Bg) {
		h.t.Errorf("content at (880,300) is %v, want %v", got, h.f.Theme.Bg)
	}
}

func TestFrame(t *testing.T) {
	h := newHarness(t)
	h.frame()
	h.frame() // the second frame sees the first's input areas
	if got := h.f.Bar.Text(); got != "notes/a" {
		t.Fatalf("bar shows %q, want the address", got)
	}
	h.shot("frame")
	h.take()

	// Navigator rows: bar 44, title, filter, section; "Trip to Lisbon"
	// is the second row. Find it by trying the column.
	var picked string
	for y := float32(60); y < 300 && picked == ""; y += 4 {
		h.click(110, y)
		for _, e := range h.take() {
			if e.Kind == Pick {
				picked = e.Key
			}
		}
	}
	if picked != "a" {
		t.Errorf("the first row clicked picked %q, want a", picked)
	}

	// A tool button.
	h.click(8+28+2+14, 22)
	if evs := h.take(); !slices.Contains(evs, Event{Kind: Press, Key: "new"}) {
		t.Errorf("clicking + gave %v", evs)
	}

	// Ctrl+L, type, Enter: change events while typing, then a submit.
	h.router.Queue(key.Event{Name: "L", Modifiers: key.ModShortcut, State: key.Press})
	h.frame()
	h.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: len("notes/a")}, Text: "milk"})
	h.frame()
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.frame()
	h.frame()
	evs := h.take()
	if !slices.Contains(evs, Event{Kind: Change, Text: "milk"}) || !slices.Contains(evs, Event{Kind: Submit, Text: "milk"}) {
		t.Errorf("typing milk and Enter gave %v", evs)
	}

	// The app moves on; once the bar is left, it shows the new address.
	h.f.Address = "notes?milk"
	h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	h.frame()
	h.frame()
	if got := h.f.Bar.Text(); got != "notes?milk" {
		t.Errorf("after Esc the bar shows %q, want the address", got)
	}
	for _, e := range h.take() {
		if e.Kind == Change {
			t.Errorf("putting the address back was reported as %v", e)
		}
	}

	// Alt+Down picks the next row; Ctrl+\ hides the navigator.
	h.router.Queue(key.Event{Name: key.NameDownArrow, Modifiers: key.ModAlt, State: key.Press})
	h.frame()
	if evs := h.take(); !slices.Contains(evs, Event{Kind: Pick, Key: "b"}) {
		t.Errorf("Alt+Down gave %v, want a pick of b", evs)
	}
	h.router.Queue(key.Event{Name: "\\", Modifiers: key.ModShortcut, State: key.Press})
	h.frame()
	if !h.f.HideNav {
		t.Error("Ctrl+\\ didn't hide the navigator")
	}
}

// rgba is c as image.RGBA stores it.
func rgba(c color.Color) color.RGBA { return color.RGBAModel.Convert(c).(color.RGBA) }
