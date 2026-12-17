package wm

import (
	"image"
	"testing"

	"godeep/pkg/gdl"
	"godeep/pkg/gdl/layout"
)

// The 16" MacBook Pro: 3456 px wide, 74 rows beside the notch, the notch
// measured from the ruler photo (screens/IMG_2433.JPG) with a margin.
func TestSplitAtNotch(t *testing.T) {
	for _, name := range []string{"bar-macos", "bar-omarchy"} {
		t.Run(name, func(t *testing.T) { splitBar(t, name) })
	}
}

func splitBar(t *testing.T, name string) {
	d, err := Doc(name)
	if err != nil {
		t.Fatal(err)
	}
	env := layout.Env{Scale: 2, Measure: func(_ string, _ bool, size float64, s string) (float64, float64) {
		return float64(len(s)) * size * 0.6, size * 1.2
	}, Text: func(n *gdl.Node) string { return "Tue 09:31" }}
	full := image.Rect(0, 0, 3456, 74)
	notch := image.Rect(1528, 0, 1928, 74)
	lay := func(n *gdl.Node, r image.Rectangle) *layout.Box {
		return layout.Layout(&gdl.Doc{Name: d.Name, Root: n}, r, env)
	}
	box := lay(d.Root, full)
	split := splitAtNotch(box, d.Root, notch, full, lay)
	if split == box || len(split.Children) != 3 {
		t.Fatalf("not split: %d children", len(split.Children))
	}
	if bg := split.Children[0]; bg.Rect != full || len(bg.Children) != 0 {
		t.Errorf("background box %v with %d children", bg.Rect, len(bg.Children))
	}
	n := 0
	var walk func(b *layout.Box)
	walk = func(b *layout.Box) {
		if b.Node.Kind != "spacer" && b.Rect.Overlaps(notch) && b.Rect != full && b.Rect.Dx() > 0 {
			t.Errorf("%s %q at %v is under the notch", b.Node.Kind, b.Node.ID, b.Rect)
		}
		n++
		for _, c := range b.Children {
			walk(c)
		}
	}
	for _, h := range split.Children[1:] {
		for _, c := range h.Children {
			walk(c)
		}
	}
	if n == 0 {
		t.Fatal("no boxes")
	}
	if l, r := split.Children[1], split.Children[2]; l.Rect.Max.X != notch.Min.X || r.Rect.Min.X != notch.Max.X || len(l.Children) == 0 || len(r.Children) == 0 {
		t.Errorf("halves %v (%d) and %v (%d)", l.Rect, len(l.Children), r.Rect, len(r.Children))
	}
	// The clock is where the mode wants it: macOS's at the right, Omarchy's
	// beside the notch on the left.
	var clock *layout.Box
	var find func(b *layout.Box)
	find = func(b *layout.Box) {
		if b.Node.ID == "clock" {
			clock = b
		}
		for _, c := range b.Children {
			find(c)
		}
	}
	find(split)
	if clock == nil || (clock.Rect.Max.X <= notch.Min.X) != (name == "bar-omarchy") {
		t.Errorf("the clock: %+v", clock)
	}
	// No notch, or one outside the bar: unchanged.
	if splitAtNotch(box, d.Root, image.Rectangle{}, full, lay) != box {
		t.Error("split without a notch")
	}
}
