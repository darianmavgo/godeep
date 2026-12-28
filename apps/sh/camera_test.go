package sh

import (
	"fmt"
	"image"
	"math"
	"math/rand"
	"testing"
	"time"

	"godeep/drivers/apple/ave"
	"godeep/kernel/input"
	"github.com/darianmavgo/puremedia/aac"
)

// Pictures found up to 4 ms late get even times that don't drift, also when
// some are missing or the dark halves their rate.
func TestPacer(t *testing.T) {
	var p pacer
	start, real := time.Unix(1000, 0), time.Duration(0)
	last := time.Duration(-1)
	for i := range 3000 {
		step := 33350 * time.Microsecond // the sensor's, not quite 30 a second
		if i > 2000 {
			step *= 2
		} else if i%97 == 5 {
			step *= 3
		}
		if i > 0 {
			real += step
		}
		at := p.at(start.Add(real + time.Duration(rand.Intn(4000))*time.Microsecond))
		if at <= last {
			t.Fatalf("picture %d at %v after %v", i, at, last)
		}
		if off := at - real; i > 0 && (off < -5*time.Millisecond || off > 8*time.Millisecond) {
			t.Fatalf("picture %d is %v off", i, off)
		}
		if d := at - last - step; i > 100 && i < 2000 && i%97 != 5 && d.Abs() > time.Millisecond {
			t.Fatalf("picture %d: %v uneven", i, d)
		}
		last = at
	}
}

// A sound made at a known moment is heard there in the film, though its
// blocks come late by changing amounts.
func TestSoundTake(t *testing.T) {
	const rate, block = 48000, 480
	for _, early := range []time.Duration{3 * time.Second, 300 * time.Millisecond, -50 * time.Millisecond} {
		var s soundTake
		s.open(rate)
		mic := time.Unix(1000, 0)
		start := mic.Add(early) // of the film
		const begins, lasts = 1.0, 0.25
		for i := 0; i < rate*5+int(early.Seconds()*rate); i += block {
			b := make([]float32, block)
			for k := range b {
				at := float64(i+k)/rate - early.Seconds()
				if at >= begins && at < begins+lasts {
					b[k] = float32(0.5 * math.Sin(2*math.Pi*1000*at))
				}
			}
			now := mic.Add(time.Duration(i+block) * time.Second / rate)
			if now.After(start) && s.started.IsZero() {
				s.begin(start)
			}
			if err := s.add(b, now.Add(time.Duration(rand.Intn(6000))*time.Microsecond)); err != nil {
				t.Fatal(err)
			}
		}
		config, frames, err := s.finish(4 * time.Second)
		if err != nil || len(frames) != 188 {
			t.Fatal(len(frames), err)
		}
		d, err := aac.NewDecoder(config)
		if err != nil {
			t.Fatal(err)
		}
		first, n := -1, 0
		for i, f := range frames {
			out, err := d.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range out[0] {
				if v > 0.2 || v < -0.2 {
					if n++; first < 0 {
						first = i*aac.FrameSamples + k
					}
				}
			}
		}
		most := 0.002
		if early < 0 { // one block to tell the time by, up to 6 ms late
			most = 0.007
		}
		if off := float64(first)/rate - begins; math.Abs(off) > most || n < rate/10 {
			t.Errorf("film %v after the microphone: the tone is %.1f ms off, %d loud samples", early, 1000*off, n)
		}
	}
}

// What clicks, drags and keys on a film's controls ask for.
func TestFilmControls(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &filmControls{scale: 2, area: image.Rect(0, 0, 1920, 1080)}
	c.length, c.volume, c.window, c.more = 5*time.Second, 40, true, true
	move := func(p image.Point) string {
		return c.event(input.Event{Kind: input.Absolute, X: int32(p.X), Y: int32(p.Y)}, now)
	}
	press := func(down bool) string { return c.event(input.Event{Kind: input.Button, Down: down}, now) }
	click := func(p image.Point) string {
		now = now.Add(time.Second)
		move(p)
		defer press(false)
		return press(true)
	}
	mid := func(part string) image.Point { b := c.box(part); return b.Min.Add(b.Max).Div(2) }
	for part, want := range map[string]string{"play": "toggle", "next": "next", "mute": "mute", "full": "full", "volume": "vol:=50", "bar": "to:2500000000"} {
		if op := click(mid(part)); op != want {
			t.Errorf("a click on %s: %q", part, op)
		}
	}
	if op := click(image.Pt(900, 400)); op != "toggle" {
		t.Errorf("a click on the picture: %q", op)
	}
	if press(true) != "full" {
		t.Error("two clicks don't make it full screen")
	}
	press(false)
	move(mid("bar"))
	press(true)
	b := c.box("bar")
	var ns int64
	op := move(image.Pt(b.Min.X+b.Dx()/5, 100))
	if fmt.Sscanf(op, "to:%d", &ns); math.Abs(float64(ns)-1e9) > 5e6 {
		t.Errorf("dragged to a fifth: %q", op)
	}
	press(false)
	if !c.visible(now) || c.visible(now.Add(controlsStay)) {
		t.Error("the controls don't go after a while")
	}
	c.paused = true
	if !c.visible(now.Add(time.Hour)) {
		t.Error("a paused film has no controls")
	}
	key := func(code uint16) string { return c.event(input.Event{Kind: input.KeyDown, Code: code}, now) }
	for code, want := range map[uint16]string{0x2c: "toggle", 0x0e: "toggle", 0x0d: "back", 0x0f: "forward", 0x50: "by:-5s", 0x10: "mute", 0x09: "full", 0x22: "to:2500000000", 0x52: "vol:+5"} {
		if op := key(code); op != want {
			t.Errorf("key %#x: %q, not %q", code, op, want)
		}
	}
}

func TestToneLevel(t *testing.T) {
	x := make([]float32, 2400)
	for i := range x {
		x[i] = float32(0.25 * math.Sin(2*math.Pi*1000*float64(i)/48000))
	}
	if v := toneLevel(x, 1000, 48000); math.Abs(v-0.25) > 1e-3 {
		t.Error(v)
	}
	if v := toneLevel(x, 3000, 48000); v > 1e-3 {
		t.Error(v)
	}
}

func TestToneOver(t *testing.T) {
	const step = 0.05
	levels := func(tone bool) []float64 {
		x := make([]float64, 100)
		for i := range x {
			x[i] = 0.0001
			if i >= 22 && i < 36 { // someone talks
				x[i] = 0.002
			}
			if tone && i >= 42 && i < 62 {
				x[i] = 0.005
			}
		}
		return x
	}
	if db, at := toneOver(levels(true), step); db < 30 || at < 2.05 || at > 2.15 {
		t.Errorf("%.0f dB at %.2f s, want 34 dB at 2.1 s", db, at)
	}
	if db, _ := toneOver(levels(false), step); db > 6 {
		t.Errorf("%.0f dB without a tone", db)
	}
}

func TestCameraEncodeParams(t *testing.T) {
	p := cameraEncodeParams(1920, 1080)
	if !p.Thrifty {
		t.Error("cameraEncodeParams must set Thrifty=true to avoid 30-128 Mbit/s P frames")
	}
	if p.Quality != 60 {
		t.Errorf("Quality = %d, want 60 (QP 28)", p.Quality)
	}
	if p.Profile != ave.High {
		t.Errorf("Profile = %v, want ave.High", p.Profile)
	}
	if p.FPSNum != 30 || p.FPSDen != 1 || p.GOP != 15 {
		t.Errorf("rate/GOP = %d/%d GOP %d, want 30/1 GOP 15", p.FPSNum, p.FPSDen, p.GOP)
	}
	if p.Width != 1920 || p.Height != 1080 {
		t.Errorf("size = %dx%d, want 1920x1080", p.Width, p.Height)
	}
	aligned := cameraEncodeParams(1922, 1080)
	if aligned.Width%64 != 0 || aligned.Width != 1920 {
		t.Errorf("non-64 width aligned to %d, want 1920", aligned.Width)
	}
}

func TestCameraPreferredAudioOutput(t *testing.T) {
	avail := []string{"Speakers", "USB Headset"}
	for _, tc := range []struct {
		cur, want string
	}{
		{"", "Speakers"},
		{"Speakers", "Speakers"},
		{"HDMI", "Speakers"},
		{"HDMI-0", "Speakers"},
		{"Disconnected Headset", "Speakers"},
		{"USB Headset", "USB Headset"},
	} {
		if got := preferredAudioOutput(tc.cur, avail); got != tc.want {
			t.Errorf("preferredAudioOutput(%q) = %q, want %q", tc.cur, got, tc.want)
		}
	}
}
