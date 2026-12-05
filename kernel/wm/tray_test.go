package wm

import (
	"image"
	"testing"
)

func text8(s string) int { return len(s) * 8 }

func TestLayoutPillsSkipsEmptyAndKeepsAlert(t *testing.T) {
	pills := []Pill{
		{ID: PillCPU, Label: "CPU 1%"},
		{ID: PillMemory, Label: ""},
		{ID: PillWiFi, Label: "down", Alert: true},
	}
	hits := layoutPills(pills, 200, 2, 20, 4, 4, 0, text8)
	if len(hits) != 2 {
		t.Fatalf("hits %d, want cpu and wifi", len(hits))
	}
	if hits[0].ID != PillCPU || hits[1].ID != PillWiFi {
		t.Fatalf("order %s %s", hits[0].ID, hits[1].ID)
	}
	if !hits[1].Alert || hits[0].Alert {
		t.Fatalf("alert flags cpu %v wifi %v", hits[0].Alert, hits[1].Alert)
	}
	if hits[1].Rect.Max.X != 200 {
		t.Fatalf("wifi should sit on the right edge, rect %v", hits[1].Rect)
	}
	if hits[0].Rect.Max.X > hits[1].Rect.Min.X {
		t.Fatalf("pills overlap %v %v", hits[0].Rect, hits[1].Rect)
	}
	wifiW := text8("down") + 8
	want := image.Rect(200-wifiW, 2, 200, 22)
	if hits[1].Rect != want {
		t.Fatalf("wifi rect %v, want %v", hits[1].Rect, want)
	}
}

func TestLayoutPillsStopsAtMinX(t *testing.T) {
	pills := []Pill{
		{ID: PillCPU, Label: "CPU 37%"},
		{ID: PillBattery, Label: "10%"},
	}
	// The battery pill fits; the CPU pill would cross minX and is dropped.
	hits := layoutPills(pills, 100, 0, 10, 4, 2, 70, text8)
	if len(hits) != 1 || hits[0].ID != PillBattery {
		t.Fatalf("hits %+v", hits)
	}
}

func TestFitText(t *testing.T) {
	if got := fitText("hello", 40, text8); got != "hello" {
		t.Fatalf("short %q", got)
	}
	if got := fitText("hello", 4*8, text8); got != "h..." {
		t.Fatalf("cut %q", got)
	}
	if got := fitText("hello", 0, text8); got != "" {
		t.Fatalf("narrow %q", got)
	}
}
