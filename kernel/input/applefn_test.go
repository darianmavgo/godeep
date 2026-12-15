package input

import (
	"testing"
	"time"
)

func TestMacFunctionRow(t *testing.T) {
	want := []string{
		FnBrightnessDown, FnBrightnessUp, FnMission, FnSpotlight,
		FnDictation, FnDoNotDisturb, FnPrev, FnPlayPause, FnNext,
		FnMute, FnVolumeDown, FnVolumeUp,
	}
	for i, action := range want {
		code := uint16(0x3a + i)
		got, ok := MacFunction(code, false, 0)
		if !ok || got != action {
			t.Errorf("F%d: %q %v, want %q", i+1, got, ok, action)
		}
		if _, ok := MacFunction(code, true, 0); ok {
			t.Errorf("F%d with Fn translated", i+1)
		}
		if _, ok := MacFunction(code, false, ModLShift); ok {
			t.Errorf("F%d with Shift translated", i+1)
		}
	}
	if _, ok := MacFunction(0x04, false, 0); ok {
		t.Error("letter translated")
	}
	if !FnHeld(1) || FnHeld(0) {
		t.Error("FnHeld")
	}
}

func TestFnChord(t *testing.T) {
	if FnChord(0x2a, true) != 0x4c || FnChord(0x2a, false) != 0x2a {
		t.Fatal("backspace")
	}
	if FnChord(0x50, true) != 0x4a || FnChord(0x4f, true) != 0x4d {
		t.Fatal("left/right")
	}
	if FnChord(0x52, true) != 0x4b || FnChord(0x51, true) != 0x4e {
		t.Fatal("up/down")
	}
	if FnChord(0x3a, true) != 0x3a {
		t.Fatal("F1 changed")
	}
}

func TestFnChordBytes(t *testing.T) {
	var out []byte
	d := Keyboard{Emit: func(b []byte) { out = append(out, b...) }}
	now := time.Unix(0, 0)
	d.SetFn(1)
	d.State(0, []byte{0x50}, now) // Fn+Left → home
	d.State(0, nil, now)
	d.SetFn(0)
	d.State(0, []byte{0x50}, now) // Left
	d.State(0, nil, now)
	want := "\x1b[H\x1b[D"
	if string(out) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
