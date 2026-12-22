package input

import (
	"context"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLayoutTables(t *testing.T) {
	for name, l := range Layouts {
		if l.Name != name || l.Label == "" {
			t.Errorf("%s is called %q, %q", name, l.Name, l.Label)
		}
		if l.keys != nil && len(l.keys) != len(keyOrder)+1 {
			t.Errorf("%s has %d keys", name, len(l.keys))
		}
		for u, k := range l.keys {
			if k[0] == 0 || k[1] == 0 || k[0] == utf8.RuneError {
				t.Errorf("%s: key %#x is %q", name, u, k)
			}
		}
	}
}

type stroke struct{ k, mods byte }

// type1 presses and releases each key and returns what was typed.
func type1(d *Keyboard, keys ...stroke) string {
	var out []byte
	d.Emit = func(b []byte) { out = append(out, b...) }
	now := time.Now()
	for _, k := range keys {
		d.State(k.mods, []byte{k.k}, now)
		d.State(0, nil, now)
	}
	return string(out)
}

func TestLayoutsType(t *testing.T) {
	const alt, shift = ModLAlt, ModLShift
	for _, c := range []struct {
		layout string
		keys   []stroke
		want   string
	}{
		{"german", []stroke{{k: 0x1c}, {k: 0x1d}, {k: 0x33}, {k: 0x2d}}, "zyöß"},
		{"german", []stroke{{k: 0x33, mods: shift}, {k: 0x0f, mods: alt}, {k: 0x22, mods: alt}}, "Ö@["},
		{"german", []stroke{{k: 0x2e}, {k: 0x08}}, "é"},
		{"german", []stroke{{k: 0x35}, {k: 0x2c}}, "^"},
		{"german", []stroke{{k: 0x35}, {k: 0x35}}, "^"},
		{"german", []stroke{{k: 0x2e}, {k: 0x1b}}, "´x"},
		{"german", []stroke{{k: 0x2e}, {k: 0x2a}, {k: 0x08}}, "e"}, // backspace drops the accent
		{"french", []stroke{{k: 0x14}, {k: 0x2f}, {k: 0x08}, {k: 0x1e}, {k: 0x1e, mods: shift}}, "aê&1"},
		{"spanish", []stroke{{k: 0x33}, {k: 0x34}, {k: 0x12}, {k: 0x1f, mods: alt}}, "ñó@"},
		{"us-accents", []stroke{{k: 0x08, mods: alt}, {k: 0x08}, {k: 0x35}, {k: 0x08}}, "é`e"},
		{"german", []stroke{{k: 0x1d, mods: ModLCtrl}}, "\x19"}, // Ctrl-Y is where Y is
		{"german", []stroke{{k: 0x50}}, "\x1b[D"},
	} {
		d := &Keyboard{}
		d.Tune(&Tuning{Layout: Layouts[c.layout]})
		if got := type1(d, c.keys...); got != c.want {
			t.Errorf("%s %v: typed %q, want %q", c.layout, c.keys, got, c.want)
		}
	}
	d := &Keyboard{}
	d.Tune(&Tuning{Layout: Layouts["german"]})
	if got := type1(d, stroke{k: 0x39}, stroke{k: 0x33}, stroke{k: 0x1e}); got != "Ö1" {
		t.Errorf("with Caps Lock: %q", got)
	}
}

func TestCapsRemap(t *testing.T) {
	for how, want := range map[string]string{"": "A", "caps": "A", "ctrl": "\x01", "esc": "\x1ba", "none": "a", "cmd": ""} {
		d := &Keyboard{}
		d.Tune(&Tuning{CapsLock: how})
		var out []byte
		d.Emit = func(b []byte) { out = append(out, b...) }
		now := time.Now()
		d.State(0, []byte{0x39}, now)
		d.State(0, []byte{0x39, 0x04}, now)
		d.State(0, nil, now)
		if string(out) != want {
			t.Errorf("Caps Lock as %q, then a: %q, want %q", how, out, want)
		}
	}
}

func TestRepeatTuning(t *testing.T) {
	b := &Broadcaster{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ev := b.Subscribe(ctx)
	n := 0
	d := &Keyboard{Events: b, Emit: func([]byte) { n++ }}
	d.Tune(&Tuning{RepeatDelay: 200 * time.Millisecond, RepeatRate: 20 * time.Millisecond})
	now := time.Now()
	d.State(0, []byte{0x04}, now)
	for ms := range 260 {
		d.Tick(now.Add(time.Duration(ms) * time.Millisecond))
	}
	if n != 4 { // the press, then at 200, 220 and 240
		t.Errorf("typed %d times", n)
	}
	if e := <-ev; e.Kind != KeyDown || e.Text != "a" || !e.Typed {
		t.Errorf("first event %+v", e)
	}
	if e := <-ev; e.Kind != KeyRepeat || e.Text != "a" {
		t.Errorf("second event %+v", e)
	}
	d.Tune(&Tuning{RepeatDelay: -1})
	d.State(0, nil, now)
	n = 0
	d.State(0, []byte{0x04}, now)
	d.Tick(now.Add(time.Hour))
	if n != 1 {
		t.Errorf("repeats while off: %d", n)
	}
}
