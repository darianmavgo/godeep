package sh

import (
	"image"
	"math"
	"testing"

	"godeep/kernel/wm"
)

func TestScaleFor(t *testing.T) {
	for _, c := range []struct {
		w, want int
	}{{1024, 1}, {1600, 1}, {1728, 1}, {2284, 2}, {3024, 2}, {3456, 2}, {5120, 3}} {
		if got := scaleFor(image.Pt(c.w, 1000)); got != c.want {
			t.Errorf("scaleFor(%d) = %d, want %d", c.w, got, c.want)
		}
	}
}

func TestDesktopFontConsistency(t *testing.T) {
	presets := []struct{ scale, text int }{
		{1, 100},
		{2, 80},
		{2, 100},
		{2, 125},
		{2, 150},
		{3, 100},
		{3, 120},
		{3, 200},
	}
	for _, name := range wm.StyleNames() {
		sheet, err := wm.Style(name)
		if err != nil {
			t.Fatalf("style %s: %v", name, err)
		}
		for _, p := range presets {
			st, err := newStyle(deskLook{sheet: sheet}, p.scale, p.text)
			if err != nil {
				t.Fatalf("%s (%dx, %d%%): %v", name, p.scale, p.text, err)
			}
			want := wm.ScaledFontSize(wm.BaseFontSize, p.scale, p.text)
			if math.Abs(st.mono.Size-want) > 1e-6 {
				t.Errorf("%s (%dx, %d%%): mono.Size = %v, want %v", name, p.scale, p.text, st.mono.Size, want)
			}
			// Window titles and the bar have their own, smaller size.
			chrome := wm.ChromeFontSize(p.scale, p.text)
			if math.Abs(st.theme.Font.Size-chrome) > 1e-6 {
				t.Errorf("%s (%dx, %d%%): theme.Font.Size = %v, want %v", name, p.scale, p.text, st.theme.Font.Size, chrome)
			}
			wantBig := chrome * wm.BigSize
			if math.Abs(st.theme.Big.Size-wantBig) > 1e-6 {
				t.Errorf("%s (%dx, %d%%): theme.Big.Size = %v, want %v", name, p.scale, p.text, st.theme.Big.Size, wantBig)
			}
			// Gio apps scale unit.Sp(wm.BaseFontSize) by scale * (text/100).
			gioPx := wm.BaseFontSize * float64(p.scale) * float64(p.text) / 100
			if math.Abs(gioPx-st.mono.Size) > 1e-6 {
				t.Errorf("%s (%dx, %d%%): Gio base px = %v != terminal mono.Size = %v", name, p.scale, p.text, gioPx, st.mono.Size)
			}
			// JetBrains Mono Nerd Font everywhere (bar, UI chrome, terminal).
			if !wm.HasNerdIcons(st.theme.BarFont) {
				t.Errorf("%s (%dx, %d%%): BarFont missing Nerd Font icons", name, p.scale, p.text)
			}
			if !st.theme.Font.Has(0xF0425) || !st.mono.Has(0xF0425) {
				t.Errorf("%s (%dx, %d%%): UI/terminal face missing Nerd Font icon", name, p.scale, p.text)
			}
		}
	}
}
