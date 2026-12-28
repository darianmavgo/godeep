package sh

import (
	"bytes"
	"image"
	"math"
	"testing"
	"time"

	"godeep/kernel/input"
	"github.com/darianmavgo/puremedia/mp4"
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

func TestFilmControlsVolumeOSDAutoHide(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)
	var ui filmControls
	// Initial state sync at start of playback should not reveal controls.
	ui.set(filmState{volume: 65, full: true, window: true}, t0)
	if ui.visible(t0) {
		t.Fatal("initial state sync should not reveal controls")
	}
	// F11/F12 volume change in fullscreen reveals controls immediately.
	t1 := t0.Add(5 * time.Second)
	ui.set(filmState{volume: 71, full: true, window: true}, t1)
	if !ui.visible(t1) {
		t.Fatal("volume change in fullscreen must reveal controls")
	}
	// Still visible before controlsStay, auto-hides after controlsStay.
	if !ui.visible(t1.Add(controlsStay - 100*time.Millisecond)) {
		t.Fatal("controls hid too early")
	}
	if ui.visible(t1.Add(controlsStay + 10*time.Millisecond)) {
		t.Fatal("controls did not auto-hide after controlsStay")
	}
	// F10 mute toggle also reveals controls and auto-hides.
	t2 := t1.Add(10 * time.Second)
	ui.set(filmState{volume: 71, muted: true, full: true, window: true}, t2)
	if !ui.visible(t2) {
		t.Fatal("mute toggle in fullscreen must reveal controls")
	}
	if ui.visible(t2.Add(controlsStay + 10*time.Millisecond)) {
		t.Fatal("controls did not auto-hide after mute")
	}
}

func TestVideoOpenMediaIndex(t *testing.T) {
	// MP4 dispatches to mp4.Open.
	m, err := openMediaIndex(bytes.NewReader(film), int64(len(film)), "clip.mp4")
	if err != nil || len(m.Tracks) == 0 {
		t.Fatalf("openMediaIndex(mp4) = %v, %v", m, err)
	}

	// Minimal valid WebM with a single VP9 SimpleBlock dispatches to webm.Open
	// both by .webm extension and by EBML magic alone.
	webmBytes := []byte{
		// EBML header: DocType="webm"
		0x1A, 0x45, 0xDF, 0xA3, 0x87,
		0x42, 0x82, 0x84, 'w', 'e', 'b', 'm',
		// Segment (unknown size)
		0x18, 0x53, 0x80, 0x67, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF,
		// Tracks: 1 VP9 track (640x360)
		0x16, 0x54, 0xAE, 0x6B, 0x99,
		0xAE, 0x97,
		0xD7, 0x81, 0x01,
		0x83, 0x81, 0x01,
		0x86, 0x85, 'V', '_', 'V', 'P', '9',
		0xE0, 0x88,
		0xB0, 0x82, 0x02, 0x80, // 640
		0xBA, 0x82, 0x01, 0x68, // 360
		// Cluster at t=0 with one keyframe SimpleBlock
		0x1F, 0x43, 0xB6, 0x75, 0x8B,
		0xE7, 0x81, 0x00,
		0xA3, 0x86, 0x81, 0x00, 0x00, 0x80, 0x82, 0x49,
	}
	for _, name := range []string{"clip.webm", "clip.mkv", "noext"} {
		idx, err := openMediaIndex(bytes.NewReader(webmBytes), int64(len(webmBytes)), name)
		if err != nil {
			t.Fatalf("openMediaIndex(%s): %v", name, err)
		}
		if len(idx.Tracks) != 1 || idx.Tracks[0].Codec != "vp09" || idx.Tracks[0].Width != 640 || len(idx.Tracks[0].Samples) != 1 {
			t.Fatalf("openMediaIndex(%s) tracks = %+v", name, idx.Tracks)
		}
	}
}
