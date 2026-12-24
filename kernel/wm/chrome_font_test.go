package wm

import "testing"

func TestChromeFontSize(t *testing.T) {
	// Default 1x / 100% matches ChromeBaseFontSize (12.5px).
	if got := ChromeFontSize(1, 100); got != ChromeBaseFontSize {
		t.Fatalf("ChromeFontSize(1, 100) = %v, want %v", got, ChromeBaseFontSize)
	}
	// Retina 2x / 100% -> 25px (compact ~12.5pt macOS titlebar).
	if got := ChromeFontSize(2, 100); got != 25.0 {
		t.Fatalf("ChromeFontSize(2, 100) = %v, want 25.0", got)
	}
	// Retina 2x / 150% -> clamped gentle growth (31.25px), never 42px+.
	got150 := ChromeFontSize(2, 150)
	if got150 >= 34 || got150 <= 25 {
		t.Fatalf("ChromeFontSize(2, 150) = %v, want between 25 and 34", got150)
	}
	// Extreme text% clamps at 125% effective chrome scale.
	if ChromeFontSize(2, 200) != ChromeFontSize(2, 150) {
		t.Fatalf("ChromeFontSize should clamp above 150%% text: 200%%=%v vs 150%%=%v", ChromeFontSize(2, 200), ChromeFontSize(2, 150))
	}
}

func TestFullscreenBarRevealAndSwitch(t *testing.T) {
	m := &Manager{th: &Theme{ShowBar: true, TopBarH: 40, Scale: 2}}
	m.size.X, m.size.Y = 1280, 720
	fs := &Window{m: m, ws: 1, fullscreen: 2}
	doc := &Window{m: m, ws: 1, fullscreen: 0}
	m.ws = 1
	m.wins = []*Window{fs, doc}

	// Focused true-fullscreen hides bar initially.
	m.focus = fs
	if m.barVisible() {
		t.Fatal("bar should hide while focused window is true fullscreen")
	}
	// Moving pointer to top edge reveals bar.
	m.barReveal = true
	if !m.barVisible() {
		t.Fatal("bar should be visible when barReveal is true")
	}
	// Switching focus to non-fullscreen Doc shows bar even without barReveal.
	m.barReveal = false
	m.focus = doc
	if !m.barVisible() {
		t.Fatal("bar should show immediately when switching focus from fullscreen Gomium to Doc")
	}
}
