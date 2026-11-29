package main

import (
	"fmt"
	"image"
	"image/color"
	"sort"
	"strings"
)

// The guest's `look state` (programs/sh/lookcmd.go LookState), mirrored
// so this tool doesn't import the shell.
type State struct {
	Size      image.Point
	Workspace int
	Tiling    bool
	BorderW   int
	TitleH    int
	Bar       image.Rectangle
	Overlay   string
	Pointer   *image.Point
	Windows   []WindowState
	Terminals []Term
}

type WindowState struct {
	Title      string
	Frame      image.Rectangle
	Content    image.Rectangle
	Surface    image.Point
	Workspace  int
	Visible    bool
	Hidden     bool
	Floating   bool
	Sticky     bool
	Fullscreen int
	Focused    bool
}

type Term struct {
	Name    string
	Window  int
	Origin  image.Point
	CellW   int
	CellH   int
	Ascent  int
	Cols    int
	Rows    int
	CursorX int
	CursorY int
	Cursor  bool
	Lines   []string
}

// Finding is one suspected visual bug.
type Finding struct {
	Check  string
	Detail string
	Where  image.Rectangle // screen area to crop for the report (may be empty)
}

func (f Finding) String() string {
	if f.Where.Empty() {
		return fmt.Sprintf("[%s] %s", f.Check, f.Detail)
	}
	return fmt.Sprintf("[%s] %s (at %v)", f.Check, f.Detail, f.Where)
}

// checkFrame looks at a frame alone: blank screens and the red fault screen.
func checkFrame(img image.Image) []Finding {
	b := img.Bounds()
	counts := map[color.RGBA]int{}
	red, n := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			c := rgba(img, x, y)
			counts[c]++
			n++
			if c.R > 0xa0 && c.G < 0x40 && c.B < 0x40 {
				red++
			}
		}
	}
	var out []Finding
	top, topC := 0, color.RGBA{}
	for c, k := range counts {
		if k > top {
			top, topC = k, c
		}
	}
	if n > 0 && top*1000 >= n*995 {
		out = append(out, Finding{"blank", fmt.Sprintf("%.1f%% of the frame is one color #%02x%02x%02x: nothing drawn?", 100*float64(top)/float64(n), topC.R, topC.G, topC.B), image.Rectangle{}})
	}
	if n > 0 && red*2 > n {
		out = append(out, Finding{"fault-screen", "most of the frame is red: the fault screen?", image.Rectangle{}})
	}
	return out
}

// checkPresent compares what the guest composed with what Parallels shows
// (the host's capture), outside ignore (the bar: its clock ticks between
// the two captures). A mismatch is a presentation bug: damage that never
// reached the display, a stride or format error, a stale frame.
func checkPresent(guest, host image.Image, ignore image.Rectangle) ([]Finding, *image.RGBA) {
	gb, hb := guest.Bounds(), host.Bounds()
	if gb.Size() != hb.Size() {
		return []Finding{{"present", fmt.Sprintf("host capture is %v, guest frame %v: compared after scaling", hb.Size(), gb.Size()), image.Rectangle{}}},
			diffImages(guest, scaleTo(host, gb.Size()), ignore)
	}
	return nil, diffImages(guest, host, ignore)
}

// diffImages returns a diff image (nil if equal within tolerance): differing
// pixels magenta over a dimmed copy of a.
func diffImages(a, b image.Image, ignore image.Rectangle) *image.RGBA {
	r := a.Bounds()
	d := image.NewRGBA(r)
	any := false
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ca, cb := rgba(a, x, y), rgba(b, x+b.Bounds().Min.X-r.Min.X, y+b.Bounds().Min.Y-r.Min.Y)
			if !image.Pt(x, y).In(ignore) && dist(ca, cb) > 48 {
				d.SetRGBA(x, y, color.RGBA{0xff, 0, 0xff, 0xff})
				any = true
				continue
			}
			d.SetRGBA(x, y, color.RGBA{ca.R / 3, ca.G / 3, ca.B / 3, 0xff})
		}
	}
	if !any {
		return nil
	}
	return d
}

// diffStats is the share of magenta pixels in a diff image and their bounds.
func diffStats(d *image.RGBA) (float64, image.Rectangle) {
	if d == nil {
		return 0, image.Rectangle{}
	}
	var box image.Rectangle
	n := 0
	r := d.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if d.RGBAAt(x, y) == (color.RGBA{0xff, 0, 0xff, 0xff}) {
				n++
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return float64(n) / float64(r.Dx()*r.Dy()), box
}

// checkLayout checks the scene's geometry.
func checkLayout(s State) []Finding {
	var out []Finding
	screen := image.Rectangle{Max: s.Size}
	var vis []int
	focused := 0
	for i, w := range s.Windows {
		if !w.Visible {
			continue
		}
		vis = append(vis, i)
		if w.Focused {
			focused++
		}
		if w.Frame.Dx() <= 2*s.BorderW || w.Frame.Dy() <= 2*s.BorderW+s.TitleH {
			out = append(out, Finding{"layout", fmt.Sprintf("window %q has a degenerate frame %v", w.Title, w.Frame), w.Frame})
		}
		if !w.Frame.In(screen) {
			out = append(out, Finding{"layout", fmt.Sprintf("window %q frame %v leaves the %v screen", w.Title, w.Frame, s.Size), w.Frame.Intersect(screen)})
		}
		if !w.Content.In(w.Frame) {
			out = append(out, Finding{"layout", fmt.Sprintf("window %q content %v sticks out of its frame %v", w.Title, w.Content, w.Frame), w.Frame})
		}
		if !s.Bar.Empty() && w.Fullscreen != 2 && w.Frame.Overlaps(s.Bar) {
			out = append(out, Finding{"layout", fmt.Sprintf("window %q frame %v covers the bar %v", w.Title, w.Frame, s.Bar), w.Frame.Intersect(s.Bar)})
		}
		if w.Surface.X < w.Content.Dx() || w.Surface.Y < w.Content.Dy() {
			out = append(out, Finding{"layout", fmt.Sprintf("window %q surface %v is smaller than its content area %v: part of the window shows no client pixels", w.Title, w.Surface, w.Content.Size()), w.Content})
		}
	}
	if len(vis) > 0 && focused == 0 && s.Overlay == "" {
		out = append(out, Finding{"focus", "windows are visible but none has the focus", image.Rectangle{}})
	}
	if focused > 1 {
		out = append(out, Finding{"focus", fmt.Sprintf("%d windows claim the focus", focused), image.Rectangle{}})
	}
	if s.Tiling {
		for a := 0; a < len(vis); a++ {
			for b := a + 1; b < len(vis); b++ {
				wa, wb := s.Windows[vis[a]], s.Windows[vis[b]]
				if wa.Floating || wb.Floating || wa.Fullscreen != 0 || wb.Fullscreen != 0 {
					continue
				}
				if o := wa.Frame.Intersect(wb.Frame); !o.Empty() {
					out = append(out, Finding{"layout", fmt.Sprintf("tiled windows %q and %q overlap by %v", wa.Title, wb.Title, o.Size()), o})
				}
			}
		}
	}
	return out
}

// checkText compares each terminal's cells with the pixels: a cell with a
// character must have ink, a blank cell must not. This catches glyphs that
// don't render, text drawn at the wrong offset or scale, wide characters
// spilling into their neighbours, and stale pixels. The grid itself must
// fit the window's visible content.
func checkText(s State, img image.Image) []Finding {
	if s.Overlay != "" {
		return nil // the overlay covers terminals at an unknown place
	}
	var out []Finding
	for _, t := range s.Terminals {
		if t.Window < 0 || t.Window >= len(s.Windows) || t.CellW <= 0 || t.CellH <= 0 {
			continue
		}
		w := s.Windows[t.Window]
		if !w.Visible {
			continue
		}
		grid := image.Rect(t.Origin.X, t.Origin.Y, t.Origin.X+t.Cols*t.CellW, t.Origin.Y+t.Rows*t.CellH)
		if !grid.In(w.Content) {
			lost := cellsOutside(t, w.Content)
			out = append(out, Finding{"text-clip", fmt.Sprintf("%s: its %dx%d grid %v doesn't fit the window content %v; %d of its non-blank cells are cut off", t.Name, t.Cols, t.Rows, grid.Size(), w.Content.Size(), lost), grid.Intersect(w.Content)})
		}
		// cells under a window above this one, or the pointer, aren't ours
		var covers []image.Rectangle
		for i := t.Window + 1; i < len(s.Windows); i++ {
			if o := s.Windows[i]; o.Visible {
				covers = append(covers, o.Frame)
			}
		}
		if s.Pointer != nil {
			covers = append(covers, image.Rect(s.Pointer.X-4, s.Pointer.Y-4, s.Pointer.X+40, s.Pointer.Y+48))
		}
		var missing, stray []string
		var missBox, strayBox image.Rectangle
		for y, line := range t.Lines {
			x := 0
			for _, r := range line {
				cell := image.Rect(t.Origin.X+x*t.CellW, t.Origin.Y+y*t.CellH, t.Origin.X+(x+1)*t.CellW, t.Origin.Y+(y+1)*t.CellH)
				cx := x
				x++
				if !cell.In(w.Content) || covered(cell, covers) || (t.Cursor && cx == t.CursorX && y == t.CursorY) {
					continue
				}
				ink := inkIn(img, cell)
				switch {
				case r != ' ' && !isInvisible(r) && ink == 0:
					missing = append(missing, fmt.Sprintf("%q@%d,%d", r, cx, y))
					missBox = missBox.Union(cell)
				case r == ' ' && ink > max(2, t.CellW*t.CellH/50):
					stray = append(stray, fmt.Sprintf("@%d,%d(%dpx)", cx, y, ink))
					strayBox = strayBox.Union(cell)
				}
			}
		}
		if len(missing) > 0 {
			out = append(out, Finding{"text-missing", fmt.Sprintf("%s: %d cells hold a character but show no ink: %s", t.Name, len(missing), firstN(missing, 8)), missBox})
		}
		if len(stray) > 0 {
			out = append(out, Finding{"text-stray", fmt.Sprintf("%s: %d blank cells show ink (overflowing wide glyphs, stale pixels, misaligned text?): %s", t.Name, len(stray), firstN(stray, 8)), strayBox})
		}
	}
	return out
}

// checkBar: a bar is drawn and has something on it.
func checkBar(s State, img image.Image) []Finding {
	if s.Bar.Empty() {
		return nil
	}
	if inkIn(img, s.Bar) == 0 {
		return []Finding{{"bar", "the bar is a flat color: no workspaces, no clock", s.Bar}}
	}
	return nil
}

func cellsOutside(t Term, content image.Rectangle) int {
	n := 0
	for y, line := range t.Lines {
		x := 0
		for _, r := range line {
			cell := image.Rect(t.Origin.X+x*t.CellW, t.Origin.Y+y*t.CellH, t.Origin.X+(x+1)*t.CellW, t.Origin.Y+(y+1)*t.CellH)
			if r != ' ' && !cell.In(content) {
				n++
			}
			x++
		}
	}
	return n
}

func covered(r image.Rectangle, covers []image.Rectangle) bool {
	for _, c := range covers {
		if r.Overlaps(c) {
			return true
		}
	}
	return false
}

// isInvisible: runes that legitimately draw nothing.
func isInvisible(r rune) bool {
	return r == 0 || r == ' ' || (r >= 0x200b && r <= 0x200f) || r == 0xfe0f || (r >= 0x1f3fb && r <= 0x1f3ff)
}

// inkIn counts pixels in r that differ clearly from r's background (the
// most common color on its border).
func inkIn(img image.Image, r image.Rectangle) int {
	r = r.Intersect(img.Bounds())
	if r.Empty() {
		return 0
	}
	border := map[color.RGBA]int{}
	for x := r.Min.X; x < r.Max.X; x++ {
		border[rgba(img, x, r.Min.Y)]++
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		border[rgba(img, r.Min.X, y)]++
	}
	bg, top := color.RGBA{}, -1
	for c, k := range border {
		if k > top {
			bg, top = c, k
		}
	}
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if dist(rgba(img, x, y), bg) > 60 {
				n++
			}
		}
	}
	return n
}

func firstN(s []string, n int) string {
	if len(s) <= n {
		return strings.Join(s, " ")
	}
	return strings.Join(s[:n], " ") + fmt.Sprintf(" … (+%d)", len(s)-n)
}

func rgba(img image.Image, x, y int) color.RGBA {
	if m, ok := img.(*image.RGBA); ok {
		return m.RGBAAt(x, y)
	}
	if m, ok := img.(*image.NRGBA); ok {
		c := m.NRGBAAt(x, y)
		return color.RGBA{c.R, c.G, c.B, 0xff}
	}
	r, g, b, _ := img.At(x, y).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 0xff}
}

func dist(a, b color.RGBA) int {
	d := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return d(a.R, b.R) + d(a.G, b.G) + d(a.B, b.B)
}

// scaleTo resizes img to size with nearest-neighbour sampling.
func scaleTo(img image.Image, size image.Point) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rectangle{Max: size})
	for y := 0; y < size.Y; y++ {
		for x := 0; x < size.X; x++ {
			out.SetRGBA(x, y, rgba(img, b.Min.X+x*b.Dx()/size.X, b.Min.Y+y*b.Dy()/size.Y))
		}
	}
	return out
}

// sortFindings orders findings by check name, for stable reports.
func sortFindings(f []Finding) {
	sort.SliceStable(f, func(i, j int) bool { return f[i].Check < f[j].Check })
}
