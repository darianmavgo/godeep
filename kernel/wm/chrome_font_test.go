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
