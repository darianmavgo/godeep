package sh

import (
	"math"
	"testing"

	"godeep/drivers/apple/macaudio"
	"godeep/kernel/input"
	"godeep/kernel/wm"
	"github.com/darianmavgo/gomium/web/content"
)

func TestLevels(t *testing.T) {
	if l := volumeLevel(playSnap{Volume: 40}); l != (wm.Level{Icon: wm.LevelVolume, Percent: 40}) {
		t.Error(l)
	}
	if l := volumeLevel(playSnap{Volume: 40, Muted: true}); l.Icon != wm.LevelMuted {
		t.Error(l)
	}
	last := -1
	for _, nits := range []int{0, 2, 5, 20, 140, 509, 9999} {
		p := brightnessLevel(nits).Percent
		if p < last || p < 0 || p > 100 {
			t.Errorf("%d nits are %d%% after %d%%", nits, p, last)
		}
		last = p
	}
	if last != 100 || brightnessLevel(2).Percent != 0 {
		t.Error("the ends aren't 0 and 100")
	}
}

// The tap is short, not loud, and starts and ends in silence.
func TestBlipSound(t *testing.T) {
	next := blipSound()
	n, peak, first, last := 0, 0.0, 0.0, 0.0
	for {
		l, r, ok := next()
		if !ok {
			break
		}
		if l != r {
			t.Fatal("not in the middle")
		}
		if n == 0 {
			first = l
		}
		last, peak = l, max(peak, math.Abs(l))
		n++
	}
	if n > macaudio.SampleRate/5 || peak < 0.1 || peak > 0.3 || math.Abs(first) > 0.01 || math.Abs(last) > 0.01 {
		t.Errorf("%d samples, peak %v, from %v to %v", n, peak, first, last)
	}
}

// A held volume or brightness key goes on; the others act once.
func TestHeldFunctionKeys(t *testing.T) {
	for code := uint16(0x3a); code <= 0x45; code++ {
		_, action, ok := macKey(input.Event{Kind: input.KeyRepeat, Code: code})
		goesOn := code == 0x3a || code == 0x3b || code == 0x44 || code == 0x45
		if !ok || (action != "") != goesOn {
			t.Errorf("key %#x held: %q %v", code, action, ok)
		}
	}
}

// Without a page that is heard the keys are the Player's.
func TestPageMediaKey(t *testing.T) {
	for _, kind := range []string{"media-toggle", "media", "volume", "mute"} {
		if pageMediaKey(new(content.MediaKeys), kind, 1, playSnap{}) || pageMediaKey(nil, kind, 1, playSnap{}) {
			t.Errorf("%s went to a page", kind)
		}
	}
}
