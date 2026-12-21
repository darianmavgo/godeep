package sh

import (
	"bytes"
	"image"
	"math"
	"testing"
	"time"

	"godeep/kernel/input"
	"godeep/pkg/mp4"
)

// The film's sound is a 440 Hz tone on the left, 0.37 loud once encoded
// (ffmpeg decodes it to 0.374 and 0.368 in the first two seconds): from any
// place it goes on in phase, at its own time.
func TestSoundFrom(t *testing.T) {
	r := bytes.NewReader(film)
	m, err := mp4.Open(r, int64(len(film)))
	if err != nil {
		t.Fatal(err)
	}
	tr, note := soundTrack(m)
	if tr == nil {
		t.Fatal(note)
	}
	for _, from := range []time.Duration{0, time.Second, 2345678 * time.Microsecond} {
		var at time.Duration
		next, err := soundFrom(r, tr, from, func(d time.Duration) { at = d })
		if err != nil {
			t.Fatal(err)
		}
		var sin, cos, power float64
		for i := 0; i < 48000; i++ {
			l, _, ok := next()
			if !ok {
				t.Fatalf("from %v: ended after %d samples", from, i)
			}
			if i == 0 && (at < from-50*time.Microsecond || at > from+50*time.Microsecond) {
				t.Errorf("from %v: begins at %v", from, at)
			}
			p := 2 * math.Pi * 440 * at.Seconds()
			sin += l * math.Sin(p)
			cos += l * math.Cos(p)
			power += l * l
		}
		if sin /= 24000; sin < 0.36 || sin > 0.38 || math.Abs(cos/24000) > 0.002 {
			t.Errorf("from %v: sine %.3f, cosine %.3f, rms %.3f", from, sin, cos/24000, math.Sqrt(power/48000))
		}
	}
	next, _ := soundFrom(r, tr, 0, nil)
	n := 0
	for {
		if _, _, ok := next(); !ok {
			break
		}
		n++
	}
	if n < 4*48000 || n > 4*48000+2*1024 {
		t.Errorf("%d samples in 4 s", n)
	}
}

func TestMovieKey(t *testing.T) {
	for code, want := range map[uint16]string{0x2c: "toggle", 0x14: "stop", 0x29: "escape", 0x50: "by:-5s", 0x4f: "by:5s", 0x0e: "toggle", 0x0d: "back", 0x27: "tenth:0", 0x04: ""} {
		if op := movieKey(input.Event{Kind: input.KeyDown, Code: code}); op != want {
			t.Errorf("%#x: %q", code, op)
		}
	}
	if op := movieKey(input.Event{Kind: input.KeyUp, Code: 0x2c}); op != "" {
		t.Error(op)
	}
	if filmTime(3723*time.Second) != "1:02:03" || filmTime(65*time.Second) != "1:05" {
		t.Error(filmTime(3723 * time.Second))
	}
}

func TestVideoWindowSize(t *testing.T) {
	// 720p on 2x Retina scales up to 1920x1080 (exact 16:9).
	got := videoWindowSize(image.Pt(1280, 720), 2)
	if got != image.Pt(1920, 1080) {
		t.Fatalf("720p @2x = %v, want (1920,1080)", got)
	}
	// 320x240 (4:3) on 2x Retina scales up cleanly without exceeding maxH (1640).
	got43 := videoWindowSize(image.Pt(320, 240), 2)
	if got43 != image.Pt(1920, 1440) {
		t.Fatalf("320x240 @2x = %v, want (1920,1440)", got43)
	}
	// 4K video on 2x Retina clamps to maxW=2720 (exact 16:9 = 2720x1530).
	got4k := videoWindowSize(image.Pt(3840, 2160), 2)
	if got4k != image.Pt(2720, 1530) {
		t.Fatalf("4K @2x = %v, want (2720,1530)", got4k)
	}
}
