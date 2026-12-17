package wm

import (
	"image"
	"slices"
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

// At scale 3, with a Bluetooth mouse's name in the tray, what is right of
// the notch needs more than its half: the tray's first pills go, the clock
// stays.
func TestFitRight(t *testing.T) {
	pills := []string{"39%", "452.4 MiB", "wifi", "MX Master 3S 80%", "34%", "40%"}
	for _, name := range []string{"bar-macos", "bar-omarchy"} {
		for _, scale := range []float64{2, 3, 4} {
			d, err := Doc(name)
			if err != nil {
				t.Fatal(err)
			}
			root := gdl.Expand(d.Root, func(list *gdl.Node) []map[string]string {
				var rows []map[string]string
				if list.ID == "tray" {
					for _, p := range pills {
						rows = append(rows, map[string]string{"label": p, "id": p})
					}
				}
				return rows
			})
			env := layout.Env{Scale: scale, Measure: func(_ string, _ bool, size float64, s string) (float64, float64) {
				return float64(len(s)) * size * 0.6, size * 1.2
			}, Text: func(n *gdl.Node) string {
				if l := n.Item["label"]; l != "" {
					return l
				}
				return "2026-12-17 09:31"
			}}
			lay := func(n *gdl.Node, r image.Rectangle) *layout.Box {
				return layout.Layout(&gdl.Doc{Name: d.Name, Root: n}, r, env)
			}
			full := image.Rect(0, 0, 3456, 74)
			right := splitAtNotch(lay(root, full), root, image.Rect(1528, 0, 1928, 74), full, lay).Children[2]
			if c := contents(right); c.Min.X < 1928 || c.Max.X > 3456 {
				t.Errorf("%s at %v: it covers %v", name, scale, c)
			}
			var shown []string
			var walk func(b *layout.Box)
			walk = func(b *layout.Box) {
				if b.Node.Kind == "text" {
					shown = append(shown, b.Text)
				}
				for _, c := range b.Children {
					walk(c)
				}
			}
			walk(right)
			if !slices.Contains(shown, "40%") || name == "bar-macos" && shown[len(shown)-1] != "2026-12-17 09:31" || scale == 2 && shown[0] != "39%" {
				t.Errorf("%s at %v shows %q", name, scale, shown)
			}
			t.Logf("%s at %v: %q", name, scale, shown)
		}
	}
}
