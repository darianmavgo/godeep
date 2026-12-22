package input

import "time"

// Tuning is how the person wants keyboards and trackpads to behave. The
// zero value is a US keyboard with the usual repeat and no tap to click.
type Tuning struct {
	Layout      *Layout       // nil: US
	RepeatDelay time.Duration // until a held key repeats; 0: RepeatDelay, below 0: never
	RepeatRate  time.Duration // between repeats; 0: RepeatRate
	CapsLock    string        // what Caps Lock is: "" or "caps", "ctrl", "esc", "cmd", "none"
	TapToClick  bool
}

// CapsKeys are the values of Tuning.CapsLock.
var CapsKeys = []string{"caps", "ctrl", "esc", "cmd", "none"}

// Tuner is the service of a driver with a keyboard or a trackpad. Tune is
// safe from any goroutine, and a device that appears later gets the last
// tuning too.
type Tuner interface{ Tune(*Tuning) }

var untuned Tuning

// Tune changes how the keyboard behaves (safe from any goroutine).
func (d *Keyboard) Tune(t *Tuning) { d.tune.Store(t) }

// Tuned is the keyboard's tuning.
func (d *Keyboard) Tuned() *Tuning {
	if t := d.tune.Load(); t != nil {
		return t
	}
	return &untuned
}

func (t *Tuning) layout() *Layout {
	if t.Layout != nil {
		return t.Layout
	}
	return Layouts["us"]
}

func (t *Tuning) delay() time.Duration {
	if t.RepeatDelay == 0 {
		return RepeatDelay
	}
	return t.RepeatDelay
}

func (t *Tuning) rate() time.Duration {
	if t.RepeatRate <= 0 {
		return RepeatRate
	}
	return t.RepeatRate
}

const capsUsage = 0x39

// remapCaps makes Caps Lock the key the person chose.
func (t *Tuning) remapCaps(mods byte, keys *[6]byte) byte {
	if t.CapsLock == "" || t.CapsLock == "caps" {
		return mods
	}
	for i, k := range keys {
		if k != capsUsage {
			continue
		}
		keys[i] = 0
		switch t.CapsLock {
		case "ctrl":
			mods |= ModLCtrl
		case "cmd":
			mods |= ModLGUI
		case "esc":
			keys[i] = 0x29
		}
	}
	return mods
}
