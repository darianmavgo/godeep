package wm

import (
	"image"
	"slices"
	"strconv"
	"testing"

	"godeep/kernel/font"
	"godeep/pkg/gdl"
	"godeep/pkg/gdl/layout"
	"godeep/pkg/gdl/raster"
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
				switch n.ID {
				case "control-label":
					return "CC"
				case "search-label":
					return "🔍"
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

// TestBarClockNeverClippedAtLargeScale verifies that on a 3456px notched
// MacBook Pro display (and on narrow unnotched screens), rendering the bar
// with JetBrains Mono Nerd Font at large display scales and text sizes keeps
// the clock pinned and strictly inside the screen bounds.
func TestBarClockNeverClippedAtLargeScale(t *testing.T) {
	reg, bold := font.DefaultTTF()
	var faces raster.Faces
	faces.Use("ui", reg, bold)

	pills := []string{"39%", "452.4 MiB", "wifi", "MX Master 3S 80%", "34%", "Vol 40%"}
	clocks := []string{"Mon Jan 2 15:04", "Monday 2 January 2006 15:04"}
	full := image.Rect(0, 0, 3456, 74)
	notch := image.Rect(1528, 0, 1928, 74)

	for _, name := range []string{"bar-macos", "bar-omarchy"} {
		d, err := Doc(name)
		if err != nil {
			t.Fatal(err)
		}
		root := gdl.Expand(d.Root, func(list *gdl.Node) []map[string]string {
			switch list.ID {
			case "tray":
				var rows []map[string]string
				for _, p := range pills {
					rows = append(rows, map[string]string{"label": p, "id": p})
				}
				return rows
			case "menus":
				return []map[string]string{
					{"id": "file", "label": "File"},
					{"id": "edit", "label": "Edit"},
					{"id": "view", "label": "View"},
					{"id": "window", "label": "Window"},
				}
			}
			return nil
		})
		for _, clockText := range clocks {
			for _, tc := range []struct{ scale, text int }{
				{2, 100}, {3, 100}, {3, 150}, {3, 200}, {4, 100}, {4, 150},
			} {
				fontPx := ScaledFontSize(BaseFontSize, tc.scale, tc.text)
				vars := map[string]string{
					"font-size": strconv.FormatFloat(fontPx/float64(tc.scale), 'f', -1, 64) + "px",
				}
				env := layout.Env{
					Vars:    vars,
					Scale:   float64(tc.scale),
					Measure: faces.Measure,
					Text: func(n *gdl.Node) string {
						if l := n.Item["label"]; l != "" {
							return l
						}
						switch n.ID {
						case "clock-label":
							return clockText
						case "search-label":
							return "Search"
						case "app-label":
							return "Terminal"
						}
						return ""
					},
				}
				lay := func(n *gdl.Node, r image.Rectangle) *layout.Box {
					return layout.Layout(&gdl.Doc{Name: d.Name, Root: n}, r, env)
				}
				split := splitAtNotch(lay(root, full), root, notch, full, lay)
				clk := split.Find("clock")
				if clk == nil {
					t.Fatalf("%s %dx/%d%% %q: clock missing", name, tc.scale, tc.text, clockText)
				}
				if clk.Rect.Max.X > full.Max.X {
					t.Errorf("%s %dx/%d%% %q: clock clipped right (%v > %d)", name, tc.scale, tc.text, clockText, clk.Rect, full.Max.X)
				}
				if name == "bar-macos" && clk.Rect.Min.X < notch.Max.X {
					t.Errorf("%s %dx/%d%% %q: clock overlaps notch (%v < %d)", name, tc.scale, tc.text, clockText, clk.Rect, notch.Max.X)
				}
			}
		}
	}

	// Non-notched display at large scale must also never clip the clock.
	d, err := Doc("bar-macos")
	if err != nil {
		t.Fatal(err)
	}
	root := gdl.Expand(d.Root, func(list *gdl.Node) []map[string]string {
		switch list.ID {
		case "tray":
			var rows []map[string]string
			for _, p := range pills {
				rows = append(rows, map[string]string{"label": p, "id": p})
			}
			return rows
		case "menus":
			return []map[string]string{
				{"id": "file", "label": "File"},
				{"id": "edit", "label": "Edit"},
				{"id": "view", "label": "View"},
				{"id": "window", "label": "Window"},
			}
		}
		return nil
	})
	narrow := image.Rect(0, 0, 1280, 84)
	env := layout.Env{
		Vars:    map[string]string{"font-size": "21px"}, // 14px * 150%
		Scale:   3,
		Measure: faces.Measure,
		Text: func(n *gdl.Node) string {
			if l := n.Item["label"]; l != "" {
				return l
			}
			if n.ID == "clock-label" {
				return "Mon Jan 2 15:04"
			}
			return "Search"
		},
	}
	lay := func(n *gdl.Node, r image.Rectangle) *layout.Box {
		return layout.Layout(&gdl.Doc{Name: d.Name, Root: n}, r, env)
	}
	got := splitAtNotch(lay(root, narrow), root, image.Rectangle{}, narrow, lay)
	clk := got.Find("clock")
	if clk == nil {
		t.Fatal("unnotched narrow bar: clock missing")
	}
	if clk.Rect.Min.X < narrow.Min.X || clk.Rect.Max.X > narrow.Max.X {
		t.Errorf("unnotched narrow bar: clock out of bounds: %v not in %v", clk.Rect, narrow)
	}
}

// Without a notch (e.g., an external display or Parallels) at scale 3,
// leading tray pills still give way so the clock stays inside the bar.
func TestFitNoNotchOverflow(t *testing.T) {
	pills := []string{"39%", "452.4 MiB", "HomeWiFi", "MX Master 3S 80%", "Vol 40%", "Ode to Joy", "98%"}
	menus := []string{"File", "Edit", "View", "Go", "Window", "Help"}
	for _, name := range []string{"bar-macos", "bar-omarchy"} {
		d, err := Doc(name)
		if err != nil {
			t.Fatal(err)
		}
		root := gdl.Expand(d.Root, func(list *gdl.Node) []map[string]string {
			var rows []map[string]string
			switch list.ID {
			case "tray":
				for _, p := range pills {
					rows = append(rows, map[string]string{"label": p, "id": p})
				}
			case "menus":
				for _, m := range menus {
					rows = append(rows, map[string]string{"label": m, "id": m})
				}
			case "workspaces":
				for i := 1; i <= 5; i++ {
					rows = append(rows, map[string]string{"n": "1", "label": "1"})
				}
			}
			return rows
		})
		env := layout.Env{Scale: 3, Measure: func(_ string, _ bool, size float64, s string) (float64, float64) {
			return float64(len(s)) * size * 0.6, size * 1.2
		}, Text: func(n *gdl.Node) string {
			if l := n.Item["label"]; l != "" {
				return l
			}
			if n.ID == "app-label" {
				return "Terminal"
			}
			if n.ID == "search-label" {
				return "Search"
			}
			return "2026-12-19 09:31"
		}}
		lay := func(n *gdl.Node, r image.Rectangle) *layout.Box {
			return layout.Layout(&gdl.Doc{Name: d.Name, Root: n}, r, env)
		}
		full := image.Rect(0, 0, 1920, 84)
		got := splitAtNotch(lay(root, full), root, image.Rectangle{}, full, lay)
		items := barItems(got)
		var clock *BarItemState
		for i := range items {
			if items[i].Click == "pill clock" {
				clock = &items[i]
			}
		}
		if clock == nil {
			t.Fatalf("%s: no clock in barItems", name)
		}
		if !clock.Rect.In(full) {
			t.Errorf("%s without notch at scale 3: clock %v clips outside %v", name, clock.Rect, full)
		}
	}
}

// Left of the notch, trailing menu titles give way at scale 3 + large text
// so they never slide underneath the notch.
func TestFitLeftClearOfNotch(t *testing.T) {
	d, err := Doc("bar-macos")
	if err != nil {
		t.Fatal(err)
	}
	menus := []string{"File", "Edit", "View", "Go", "Window", "Help"}
	root := gdl.Expand(d.Root, func(list *gdl.Node) []map[string]string {
		var rows []map[string]string
		if list.ID == "menus" {
			for _, m := range menus {
				rows = append(rows, map[string]string{"label": m, "id": m})
			}
		}
		return rows
	})
	env := layout.Env{
		Vars:  map[string]string{"font-size": "20px"},
		Scale: 3,
		Measure: func(_ string, _ bool, size float64, s string) (float64, float64) {
			return float64(len(s)) * size * 0.6, size * 1.2
		},
		Text: func(n *gdl.Node) string {
			if l := n.Item["label"]; l != "" {
				return l
			}
			if n.ID == "app-label" {
				return "System Settings"
			}
			return "2026-12-19 09:31"
		},
	}
	lay := func(n *gdl.Node, r image.Rectangle) *layout.Box {
		return layout.Layout(&gdl.Doc{Name: d.Name, Root: n}, r, env)
	}
	full := image.Rect(0, 0, 3456, 74)
	notch := image.Rect(1528, 0, 1928, 74)
	got := splitAtNotch(lay(root, full), root, notch, full, lay)
	for _, it := range barItems(got) {
		if it.Rect.Overlaps(notch) {
			t.Errorf("bar item %q (%s) at %v overlaps notch %v", it.Click, it.Text, it.Rect, notch)
		}
		if !it.Rect.In(full) {
			t.Errorf("bar item %q (%s) at %v outside bar %v", it.Click, it.Text, it.Rect, full)
		}
	}
}

// TestBarClockFitsAllScales verifies that at display scales 1, 2, and 3 (both
// on the 3456px notched Retina MacBook Pro and unnotched displays), the top
// bar's full clock string fits inside the bar without horizontal truncation,
// vertical clipping, or overlap with sibling items (workspaces, menus, tray).
func TestBarClockFitsAllScales(t *testing.T) {
	reg, bold := font.DefaultTTF()
	var faces raster.Faces
	faces.Use("ui", reg, bold)

	pills := []string{"39%", "452.4 MiB", "HomeWiFi", "MX Master 3S 80%", "Vol 40%", "98%"}
	menus := []string{"File", "Edit", "View", "Go", "Window", "Help"}
	clockText := "Mon Dec 21 15:04"

	type displayCase struct {
		label string
		w     int
		notch image.Rectangle
	}
	displays := []displayCase{
		{"retina-notched", 3456, image.Rect(1528, 0, 1928, 74)},
		{"1080p-unnotched", 1920, image.Rectangle{}},
	}

	for _, name := range []string{"bar-macos", "bar-omarchy"} {
		d, err := Doc(name)
		if err != nil {
			t.Fatal(err)
		}
		root := gdl.Expand(d.Root, func(list *gdl.Node) []map[string]string {
			switch list.ID {
			case "tray":
				var rows []map[string]string
				for _, p := range pills {
					rows = append(rows, map[string]string{"label": p, "id": p})
				}
				return rows
			case "menus":
				var rows []map[string]string
				for _, m := range menus {
					rows = append(rows, map[string]string{"label": m, "id": m})
				}
				return rows
			case "workspaces":
				rows := make([]map[string]string, 10)
				for i := 1; i <= 10; i++ {
					rows[i-1] = map[string]string{
						"n": strconv.Itoa(i), "label": strconv.Itoa(i % 10),
						"active": strconv.FormatBool(i == 1), "occupied": strconv.FormatBool(i <= 3),
					}
				}
				return rows
			}
			return nil
		})
		for _, disp := range displays {
			for _, scale := range []int{1, 2, 3} {
				for _, textPct := range []int{100, 150} {
					barH := 28 * scale
					if !disp.notch.Empty() {
						barH = disp.notch.Max.Y
					}
					full := image.Rect(0, 0, disp.w, barH)
					fontPx := ScaledFontSize(BaseFontSize, scale, textPct)
					m := &Manager{th: &Theme{
						Scale:   scale,
						TopBarH: barH,
						Font:    &font.Face{Size: fontPx},
					}}
					vars := m.barVars()
					env := layout.Env{
						Vars:    vars,
						Scale:   float64(scale),
						Measure: faces.Measure,
						Text: func(n *gdl.Node) string {
							if l := n.Item["label"]; l != "" {
								return l
							}
							switch n.ID {
							case "clock-label":
								return clockText
							case "search-label":
								return "Search"
							case "app-label":
								return "Terminal"
							}
							return ""
						},
					}
					lay := func(n *gdl.Node, r image.Rectangle) *layout.Box {
						return layout.Layout(&gdl.Doc{Name: d.Name, Root: n}, r, env)
					}
					got := splitAtNotch(lay(root, full), root, disp.notch, full, lay)
					clk := got.Find("clock")
					if clk == nil {
						t.Fatalf("%s %s %dx/%d%%: clock missing", name, disp.label, scale, textPct)
					}
					if !clk.Rect.In(full) {
						t.Errorf("%s %s %dx/%d%%: clock %v outside bar %v", name, disp.label, scale, textPct, clk.Rect, full)
					}
					if !disp.notch.Empty() && clk.Rect.Overlaps(disp.notch) {
						t.Errorf("%s %s %dx/%d%%: clock %v overlaps notch %v", name, disp.label, scale, textPct, clk.Rect, disp.notch)
					}
					lbl := got.Find("clock-label")
					if lbl == nil {
						t.Fatalf("%s %s %dx/%d%%: clock-label missing", name, disp.label, scale, textPct)
					}
					_, _, effPx := layout.TextStyle(lbl.Node, vars, float64(scale))
					face := faces.Face("ui", effPx)
					if face == nil {
						t.Fatalf("%s %s %dx/%d%%: no face for %.1fpx", name, disp.label, scale, textPct, effPx)
					}
					if fitted := raster.Fit(clockText, lbl.Inner.Dx(), face.Width); fitted != clockText {
						t.Errorf("%s %s %dx/%d%%: clock text truncated to %q (box width %d, text width %d)",
							name, disp.label, scale, textPct, fitted, lbl.Inner.Dx(), face.Width(clockText))
					}
					if face.Height > full.Dy() {
						t.Errorf("%s %s %dx/%d%%: clock font height %d exceeds bar height %d",
							name, disp.label, scale, textPct, face.Height, full.Dy())
					}
					for _, it := range barItems(got) {
						if it.Click == "pill clock" {
							continue
						}
						if it.Rect.Overlaps(clk.Rect) {
							t.Errorf("%s %s %dx/%d%%: item %q (%s) at %v overlaps clock %v",
								name, disp.label, scale, textPct, it.Click, it.Text, it.Rect, clk.Rect)
						}
					}
				}
			}
		}
	}
}
