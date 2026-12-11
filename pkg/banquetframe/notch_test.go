package banquetframe

import (
	"image"
	"slices"
	"testing"

	"gioui.org/cpurender"
	"gioui.org/unit"
)

func TestSafeTopOf(t *testing.T) {
	// The 16-inch MacBook Pro: 74 notch rows, scale 2, so a 37 px band.
	mons := []hyprMonitor{{ID: 0, Name: "eDP-1", Scale: 2, Height: 2234}, {ID: 1, Name: "DP-1", Y: -1080, Scale: 1}}
	wins := []hyprClient{
		{Pid: 10, Title: "GoDeep", At: [2]int{874, 12}, Monitor: 0, Mapped: true},
		{Pid: 10, Title: "Help", At: [2]int{874, 600}, Monitor: 0, Mapped: true},
		{Pid: 11, At: [2]int{0, 0}, Monitor: 0, Mapped: true},
		{Pid: 12, At: [2]int{0, 60}, Monitor: 0, Mapped: true},
		{Pid: 13, At: [2]int{0, -1080}, Monitor: 1, Mapped: true},
		{Pid: 14, At: [2]int{0, 0}, Monitor: 0, Mapped: false},
	}
	for _, c := range []struct {
		name  string
		rows  int
		band  float64
		pid   int
		title string
		want  unit.Dp
	}{
		{"tiled under the gaps", 74, -1, 10, "GoDeep", 25},
		{"the process's other window", 74, -1, 10, "Help", 0},
		{"fullscreen", 74, -1, 11, "", 37},
		{"below the band", 74, -1, 12, "", 0},
		{"another monitor", 74, -1, 13, "", 0},
		{"not mapped", 74, -1, 14, "", 0},
		{"no such window", 74, -1, 99, "", 0},
		{"notch rows hidden", 0, -1, 11, "", 0},
		{"GODEEP_NOTCH_HEIGHT", 0, 30, 10, "GoDeep", 18},
		{"GODEEP_NOTCH_HEIGHT=0", 74, 0, 11, "", 0},
	} {
		if got := safeTopOf(c.rows, c.band, mons, wins, c.pid, c.title); got != c.want {
			t.Errorf("%s: SafeTop %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGeometryEvent(t *testing.T) {
	for line, want := range map[string]bool{
		"openwindow>>80a6f50,2,kitty,kitty": true,
		"movewindowv2>>80a6f50,2,2":         true,
		"fullscreen>>1":                     true,
		"activewindowv2>>80a6f50":           true,
		"workspacev2>>2,2":                  true,
		"submap>>":                          false,
		"windowtitle>>80a6f50":              false,
	} {
		if got := geometryEvent(line); got != want {
			t.Errorf("geometryEvent(%q) = %v, want %v", line, got, want)
		}
	}
}

// With SafeTop the bar is taller by it, its colour runs to the top, and
// its controls sit below the band.
func TestFrameSafeTop(t *testing.T) {
	h := newHarness(t)
	h.f.SafeTop = 37
	h.frame()
	h.frame()
	h.take()

	var r cpurender.Renderer
	img := image.NewRGBA(image.Rectangle{Max: h.size})
	r.Render(img, &h.ops)
	if got := img.RGBAAt(450, 2); got != rgba(h.f.Theme.Side) {
		t.Errorf("the band at (450,2) is %v, want the bar's colour %v", got, h.f.Theme.Side)
	}
	if got := img.RGBAAt(450, 37+44-1); got != rgba(h.f.Theme.Rule) {
		t.Errorf("the bar's rule at y=%d is %v, want %v", 37+44-1, got, h.f.Theme.Rule)
	}

	// The + button: where it was without the notch nothing happens, and
	// 37 px lower it is pressed.
	h.click(8+28+2+14, 22)
	if evs := h.take(); slices.Contains(evs, Event{Kind: Press, Key: "new"}) {
		t.Error("the + button is still in the notch band")
	}
	h.click(8+28+2+14, 22+37)
	if evs := h.take(); !slices.Contains(evs, Event{Kind: Press, Key: "new"}) {
		t.Errorf("clicking + below the band gave %v", evs)
	}
}
