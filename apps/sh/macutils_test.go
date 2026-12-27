package sh

import (
	"image"
	"image/color"
	"testing"
	"time"
)

func TestClipHistory(t *testing.T) {
	now := time.Now()
	var h []clipEntry
	h = pushClipHistory(h, "first", now, 3)
	h = pushClipHistory(h, "second", now, 3)
	h = pushClipHistory(h, "first", now, 3) // deduplicated to front
	if len(h) != 2 || h[0].Text != "first" || h[1].Text != "second" {
		t.Fatalf("dedup: %+v", h)
	}
	h = pushClipHistory(h, "third", now, 3)
	h = pushClipHistory(h, "fourth", now, 3) // capped at 3
	if len(h) != 3 || h[0].Text != "fourth" || h[2].Text != "first" {
		t.Fatalf("cap: %+v", h)
	}
	f := filterClipHistory(h, "TH")
	if len(f) != 2 {
		t.Fatalf("filter TH: %+v", f)
	}
}

func TestNotesSearch(t *testing.T) {
	list := []noteItem{
		{ID: 1, Title: "Groceries", Body: "Milk and eggs"},
		{ID: 2, Title: "GoDeep", Body: "Test macOS apps"},
	}
	got := searchNotes(list, "macos")
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("searchNotes: %+v", got)
	}
}

func TestProgrammerBases(t *testing.T) {
	dec, hex, bin := formatProgrammerBases(255)
	if dec != "255" || hex != "0xFF" || bin != "0b11111111" {
		t.Fatalf("got %s %s %s", dec, hex, bin)
	}
}

func TestRotateRGBA90(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2, 3))
	red := color.RGBA{255, 0, 0, 255}
	src.SetRGBA(0, 0, red)
	dst := rotateRGBA90(src)
	if dst.Bounds().Dx() != 3 || dst.Bounds().Dy() != 2 {
		t.Fatalf("dims = %v, want 3x2", dst.Bounds())
	}
	if got := dst.RGBAAt(2, 0); got != red {
		t.Fatalf("rotated pixel = %v, want %v", got, red)
	}
}

func TestTimerDuration(t *testing.T) {
	d, err := parseTimerDuration("5m")
	if err != nil || d != 5*time.Minute {
		t.Fatalf("5m: %v %v", d, err)
	}
	d, err = parseTimerDuration("90")
	if err != nil || d != 90*time.Second {
		t.Fatalf("90: %v %v", d, err)
	}
	if got := formatCountdown(90 * time.Second); got != "01:30" {
		t.Fatalf("countdown = %q", got)
	}
	if got := formatCountdown(3661 * time.Second); got != "1:01:01" {
		t.Fatalf("countdown hms = %q", got)
	}
}

func TestRGBToHSL(t *testing.T) {
	if got := rgbToHex(color.RGBA{255, 0, 128, 255}); got != "#FF0080" {
		t.Fatalf("hex = %q", got)
	}
	h, s, l := rgbToHSL(color.RGBA{255, 0, 0, 255})
	if h != 0 || s != 100 || l != 50 {
		t.Fatalf("red hsl = %d %d %d", h, s, l)
	}
}
