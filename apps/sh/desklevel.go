package sh

import (
	"context"
	"math"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/dcp/iomfb"
	"godeep/drivers/apple/macaudio"
	"godeep/kernel/wm"
	"github.com/darianmavgo/gomium/web/content"
)

// The answer to the volume, mute and brightness keys: what they have set shows
// on the screen for a moment, above everything, and a new volume is heard.

const (
	levelTime = 1500 * time.Millisecond // how long it shows after the last press
	maxBlips  = 4                       // of a key that is held, at once
)

type levelKeeper struct {
	dk    *desktop
	show  chan wm.Level
	blips atomic.Int32
}

func newLevelKeeper(dk *desktop) *levelKeeper {
	return &levelKeeper{dk: dk, show: make(chan wm.Level, 8)}
}

// set shows l. It never waits: of a burst some may be left out.
func (k *levelKeeper) set(l wm.Level) {
	select {
	case k.show <- l:
	default:
	}
}

func (k *levelKeeper) run(ctx context.Context) {
	gone := time.NewTimer(levelTime)
	defer gone.Stop()
	for {
		select {
		case l := <-k.show:
			_ = k.dk.m.SetLevel(ctx, &l)
			gone.Reset(levelTime)
			if l.Icon == wm.LevelVolume && l.Percent > 0 {
				k.blip()
			}
		case <-gone.C:
			_ = k.dk.m.SetLevel(ctx, nil)
		case <-ctx.Done():
			return
		}
	}
}

// blip plays a short sound at the volume, beside whatever else plays.
func (k *levelKeeper) blip() {
	if !hasSpeakers(k.dk.env) {
		return
	}
	if k.blips.Add(1) > maxBlips || !k.dk.parent.Go(func(ctx context.Context) {
		defer k.blips.Add(-1)
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = playSamples(ctx, k.dk.env, session, blipSound())
	}) {
		k.blips.Add(-1)
	}
}

// blipSound is a soft tap of a tenth of a second.
func blipSound() func() (left, right float64, ok bool) {
	const rate, long = macaudio.SampleRate, macaudio.SampleRate / 10
	i := 0
	return func() (float64, float64, bool) {
		if i >= long {
			return 0, 0, false
		}
		t := float64(i) / rate
		v := 0.3 * math.Exp(-t*45) * math.Sin(2*math.Pi*740*t)
		v *= min(1, t/0.002)                     // no click at the start
		v *= min(1, float64(long-i)/(0.01*rate)) // nor at the end
		i++
		return v, v, true
	}
}

// volumeLevel is what s has set the volume to.
func volumeLevel(s playSnap) wm.Level {
	if s.Muted {
		return wm.Level{Icon: wm.LevelMuted, Percent: s.Volume}
	}
	return wm.Level{Icon: wm.LevelVolume, Percent: s.Volume}
}

// brightnessLevel puts nits on the scale that the keys' steps are even on.
func brightnessLevel(nits int) wm.Level {
	n := float64(min(max(nits, iomfb.MinNits), iomfb.MaxNits))
	p := 100 * math.Log(n/iomfb.MinNits) / math.Log(float64(iomfb.MaxNits)/iomfb.MinNits)
	return wm.Level{Icon: wm.LevelBrightness, Percent: int(math.Round(p))}
}

// pageMediaKey gives a play, back or forward key to the page in Gomium that is
// or was heard last. false: it is the Player's, because there is no such page,
// or the page's sound is paused while the Player plays.
func pageMediaKey(keys *content.MediaKeys, kind string, arg int, player playSnap) bool {
	action := map[string]string{"media-toggle": "toggle", "media": "nexttrack"}[kind]
	if action == "" {
		return false
	}
	if kind == "media" && arg <= 0 {
		action = "previoustrack"
	}
	if plays, ok := keys.Plays(); !ok || !plays && player.Playing {
		return false
	}
	return keys.Press(action)
}
