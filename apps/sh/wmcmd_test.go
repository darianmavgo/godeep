package sh

import (
	"testing"

	"godeep/kernel/input"
)

func TestBrightnessStep(t *testing.T) {
	for _, c := range []struct {
		e    input.Event
		want int
	}{
		{input.Event{Kind: input.KeyDown, Code: 0x3a}, -1},
		{input.Event{Kind: input.KeyDown, Code: 0x3b}, 1},
		{input.Event{Kind: input.KeyUp, Code: 0x3b}, 0},
		{input.Event{Kind: input.KeyDown, Code: 0x3b, Mods: input.ModLGUI}, 0},
		{input.Event{Kind: input.KeyDown, Code: 0x3a, Fn: true}, 0}, // Fn+F1 stays F1
		{input.Event{Kind: input.KeyDown, Code: 0x3c}, 0},           // F3
	} {
		if got := brightnessStep(c.e); got != c.want {
			t.Errorf("%v: %d, want %d", c.e, got, c.want)
		}
	}
}

func TestMacKeyRow(t *testing.T) {
	step, action, ok := macKey(input.Event{Kind: input.KeyDown, Code: 0x3c})
	if step != 0 || action != input.FnMission || !ok {
		t.Fatalf("F3: %d %s %v", step, action, ok)
	}
	_, action, ok = macKey(input.Event{Kind: input.KeyDown, Code: 0x43})
	if action != input.FnMute || !ok {
		t.Fatalf("F10: %s %v", action, ok)
	}
	_, action, ok = macKey(input.Event{Kind: input.KeyDown, Code: 0x45})
	if action != input.FnVolumeUp || !ok {
		t.Fatalf("F12: %s %v", action, ok)
	}
	if _, _, ok := macKey(input.Event{Kind: input.KeyDown, Code: 0x3c, Fn: true}); ok {
		t.Fatal("Fn+F3 stays an F-key")
	}
	if _, _, ok := macKey(input.Event{Kind: input.KeyUp, Code: 0x3c}); !ok {
		t.Fatal("the release is taken with the press")
	}
	if _, _, ok := macKey(input.Event{Kind: input.KeyDown, Code: 0x04}); ok {
		t.Fatal("letter")
	}
}

func TestNextNits(t *testing.T) {
	// From the Mac's 140 nits, steps go both ways and never stall.
	up, down := 140, 140
	for range 20 {
		n := nextNits(up, 1)
		if n <= up {
			t.Fatalf("up from %d: %d", up, n)
		}
		up = n
		if down > 1 {
			n = nextNits(down, -1)
			if n >= down {
				t.Fatalf("down from %d: %d", down, n)
			}
			down = n
		}
	}
	if up < 500 || down > 10 {
		t.Errorf("20 steps reach %d up and %d down; want past 500 and under 10", up, down)
	}
}
