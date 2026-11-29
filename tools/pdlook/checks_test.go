package main

import (
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
)

var (
	bgC  = color.RGBA{0x1a, 0x1b, 0x26, 0xff}
	inkC = color.RGBA{0xc0, 0xca, 0xf5, 0xff}
	barC = color.RGBA{0x16, 0x16, 0x1e, 0xff}
)

// scene: a 400x300 screen, a bar, one terminal window with a 10x4 grid
// of 8x16 cells; draw paints the text as solid blocks inset in each cell.
func scene(lines []string) (State, *image.RGBA) {
	s := State{Size: image.Pt(400, 300), Workspace: 1, Tiling: true, BorderW: 2,
		Bar: image.Rect(0, 0, 400, 20),
		Windows: []WindowState{{Title: "term1 · sh", Frame: image.Rect(8, 28, 392, 292), Content: image.Rect(10, 30, 390, 290),
			Surface: image.Pt(380, 260), Workspace: 1, Visible: true, Focused: true}},
		Terminals: []Term{{Name: "term1", Window: 0, Origin: image.Pt(20, 40), CellW: 8, CellH: 16, Cols: 10, Rows: 4, Lines: lines}},
	}
	img := image.NewRGBA(image.Rectangle{Max: s.Size})
	draw.Draw(img, img.Bounds(), &image.Uniform{bgC}, image.Point{}, draw.Src)
	draw.Draw(img, s.Bar, &image.Uniform{barC}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(4, 4, 30, 14), &image.Uniform{inkC}, image.Point{}, draw.Src) // bar text
	t := s.Terminals[0]
	for y, l := range lines {
		x := 0
		for _, r := range l {
			if r != ' ' {
				c := image.Rect(t.Origin.X+x*8+2, t.Origin.Y+y*16+3, t.Origin.X+x*8+6, t.Origin.Y+y*16+13)
				draw.Draw(img, c, &image.Uniform{inkC}, image.Point{}, draw.Src)
			}
			x++
		}
	}
	return s, img
}

func checks(s State, img image.Image) []Finding {
	f := append(checkFrame(img), checkLayout(s)...)
	f = append(f, checkText(s, img)...)
	return append(f, checkBar(s, img)...)
}

func has(fs []Finding, check, text string) bool {
	for _, f := range fs {
		if f.Check == check && strings.Contains(f.Detail, text) {
			return true
		}
	}
	return false
}

func TestClean(t *testing.T) {
	s, img := scene([]string{"godeep$ ls", "a b c     ", "          ", "godeep$   "})
	if fs := checks(s, img); len(fs) != 0 {
		t.Fatalf("findings on a clean frame: %v", fs)
	}
}

func TestMissingAndStray(t *testing.T) {
	s, img := scene([]string{"godeep$ ls", "          ", "          ", "          "})
	s.Terminals[0].Lines[0] = "godeep$ lx" // state says x at 9,0 ... frame has s: still ink, fine
	s.Terminals[0].Lines[2] = "  hi      " // never drawn
	draw.Draw(img, image.Rect(20+5*8+1, 40+16+2, 20+6*8-1, 40+16+12), &image.Uniform{inkC}, image.Point{}, draw.Src)
	fs := checks(s, img)
	if !has(fs, "text-missing", "2 cells") || !has(fs, "text-missing", `'h'@2,2`) {
		t.Fatalf("missing glyphs not found: %v", fs)
	}
	if !has(fs, "text-stray", "@5,1") {
		t.Fatalf("stray ink not found: %v", fs)
	}
}

func TestCursorAndCoverSkipped(t *testing.T) {
	s, img := scene([]string{"godeep$   ", "          ", "          ", "          "})
	// the cursor cell is inverted: lots of "ink" in a blank cell
	s.Terminals[0].Cursor, s.Terminals[0].CursorX, s.Terminals[0].CursorY = true, 8, 0
	draw.Draw(img, image.Rect(20+8*8, 40, 20+9*8, 56), &image.Uniform{inkC}, image.Point{}, draw.Src)
	// a floating window above covers row 3
	s.Windows = append(s.Windows, WindowState{Title: "float", Frame: image.Rect(15, 85, 200, 120), Content: image.Rect(17, 87, 198, 118), Surface: image.Pt(181, 31), Visible: true, Floating: true})
	s.Windows[0].Focused = false
	s.Windows[1].Focused = true
	draw.Draw(img, s.Windows[1].Frame, &image.Uniform{inkC}, image.Point{}, draw.Src)
	if fs := checks(s, img); len(fs) != 0 {
		t.Fatalf("findings: %v", fs)
	}
}

func TestClipAndLayout(t *testing.T) {
	s, img := scene([]string{"godeep$ ls", "", "", ""})
	s.Terminals[0].Cols = 60 // a grid wider than the window: text cut off
	s.Terminals[0].Lines[1] = strings.Repeat("x", 60)
	s.Windows = append(s.Windows, WindowState{Title: "b", Frame: image.Rect(300, 10, 420, 200), Content: image.Rect(302, 12, 418, 198), Surface: image.Pt(50, 50), Visible: true})
	fs := checks(s, img)
	for _, want := range []struct{ check, text string }{
		{"text-clip", "cut off"},
		{"layout", "leaves the"},
		{"layout", "covers the bar"},
		{"layout", "overlap"},
		{"layout", "smaller than its content"},
	} {
		if !has(fs, want.check, want.text) {
			t.Errorf("no %s finding %q in %v", want.check, want.text, fs)
		}
	}
}

func TestBlankAndBar(t *testing.T) {
	s, _ := scene(nil)
	img := image.NewRGBA(image.Rectangle{Max: s.Size})
	fs := checks(s, img)
	if !has(fs, "blank", "one color") || !has(fs, "bar", "flat") {
		t.Fatalf("%v", fs)
	}
}

func TestPresentDiff(t *testing.T) {
	_, a := scene([]string{"godeep$ ls"})
	_, b := scene([]string{"godeep$ ls"})
	if fs, d := checkPresent(a, b, image.Rectangle{}); len(fs) != 0 || d != nil {
		t.Fatalf("identical frames differ: %v", fs)
	}
	draw.Draw(b, image.Rect(100, 100, 200, 200), &image.Uniform{color.RGBA{0xff, 0, 0, 0xff}}, image.Point{}, draw.Src)
	_, d := checkPresent(a, b, image.Rectangle{})
	share, box := diffStats(d)
	if box != image.Rect(100, 100, 200, 200) || share < 0.08 || share > 0.09 {
		t.Fatalf("diff %v %.3f", box, share)
	}
	// the ignored area (the bar's clock) doesn't count
	if _, d := checkPresent(a, b, image.Rect(90, 90, 210, 210)); d != nil {
		t.Fatal("ignored area counted")
	}
	// a 2x host capture is compared after scaling
	big := scaleTo(a, image.Pt(800, 600))
	fs, d := checkPresent(a, big, image.Rectangle{})
	if len(fs) != 1 || d != nil {
		t.Fatalf("scaled: %v %v", fs, d != nil)
	}
}

func TestPanics(t *testing.T) {
	log := "godeep$ desktop\npanic: runtime error: index out of range\n\ngoroutine 7 [running]:\nok\n"
	if got := panics(log); len(got) != 2 {
		t.Fatalf("%q", got)
	}
}
