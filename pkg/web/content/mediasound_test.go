package content

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
)

// beepAudio is sound as YouTube sends it, 44.1 kHz AAC in a fragmented MP4:
// a 1 kHz tone at 0.5 s, 1.5 s... for 0.1 s each. That it is heard with its
// picture is for the self-test TestPageSound, on real speakers.
//
//go:embed testdata/beep-audio.mp4
var beepAudio []byte

// What is given for a moment is the sound of the moment it will be heard.
func TestSoundStreamTime(t *testing.T) {
	f, err := mp4.Open(readerOf(beepAudio), int64(len(beepAudio)))
	if err != nil {
		t.Fatal(err)
	}
	checkBeeps(t, f.Tracks[0], beepAudio, f.Duration, 1024*time.Second/44100)
}

// checkBeeps listens to a track with the tone of beepAudio, whose frames are
// at most that long.
func checkBeeps(t *testing.T, track *mp4.Track, file []byte, length, frame time.Duration) {
	t.Helper()
	checkSamples(t, track, samplesOf(track, file, length, 0), frame)
}

func checkSamples(t *testing.T, track *mp4.Track, samples []mediaSample, frame time.Duration) {
	t.Helper()
	const delay = 128 * time.Millisecond
	pl := testPlayer(nil, samples)
	pl.volume, pl.running, pl.delay = 1, true, delay
	for heard := 400 * time.Millisecond; heard < 1700*time.Millisecond; heard += 7 * time.Millisecond {
		// The frames before warm the decoder up.
		s := &soundStream{pl: pl}
		for _, at := range []time.Duration{heard - frame, heard} {
			pl.base, pl.since = at-delay, time.Now()
			s.fill()
		}
		top := 0.0
		for _, v := range s.left {
			top = max(top, math.Abs(float64(v)))
		}
		into := (heard + 500*time.Millisecond) % time.Second // the tone's first 0.1 s
		switch {
		case into > frame && into < 100*time.Millisecond-2*frame && top < 0.3:
			t.Errorf("at %v: %.2f, want the tone", heard, top)
		case into > 100*time.Millisecond+2*frame && into < time.Second-2*frame && top > 0.05:
			t.Errorf("at %v: %.2f, want silence", heard, top)
		}
	}
}

// A clock whose sound is on its way waits for it; a muted one doesn't.
func TestMediaClockWaitsForSound(t *testing.T) {
	pl := testPlayer(nil, second(0, 4))
	pl.sound = func(context.Context, func() (float64, float64, bool)) error { return nil }
	pl.volume, pl.delay = 1, time.Second
	pl.run(true)
	if at := pl.at(pl.since.Add(-pl.delay / 2)); at != 0 {
		t.Errorf("%v before the sound is heard", at)
	}
	if at := pl.at(pl.since.Add(time.Second)); at != time.Second {
		t.Errorf("%v a second after", at)
	}
	pl.run(false)
	pl.volume, pl.base = 0, 0
	pl.run(true)
	if time.Until(pl.since) > 0 {
		t.Error("a muted video waits")
	}
}

// What silenced YouTube: a video that was replaced, or that is muted, had
// the speakers, and the next one didn't get them.
func TestMediaLetsGoOfSound(t *testing.T) {
	var on, calls atomic.Int32
	var fail atomic.Bool
	sound := func(ctx context.Context, _ func() (float64, float64, bool)) error {
		calls.Add(1)
		if fail.Load() {
			return errors.New("no speakers today")
		}
		on.Add(1)
		defer on.Add(-1)
		<-ctx.Done()
		return ctx.Err()
	}
	p, err := LoadHTMLWithOptions(t.Context(), "https://example.com/", strings.Replace(`<video id=v></video><script>
		const audio = Uint8Array.from(atob("AUDIO"), (c) => c.charCodeAt(0)), v = document.getElementById("v");
		function play(muted) {
			const ms = new MediaSource();
			v.muted = muted;
			ms.addEventListener("sourceopen", () => ms.addSourceBuffer('audio/mp4; codecs="mp4a.40.2"').appendBuffer(audio));
			v.src = URL.createObjectURL(ms);
			v.play();
		}
	</script>`, "AUDIO", base64.StdEncoding.EncodeToString(beepAudio), 1), Options{Fetcher: withAAC(), Sound: sound, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	after := func(js string, want int32) {
		t.Helper()
		if _, err := p.EvalV8(t.Context(), js+`; ""`); err != nil {
			t.Fatal(err)
		}
		for range 40 {
			p.Tick()
			time.Sleep(5 * time.Millisecond)
		}
		if n := on.Load(); n != want {
			t.Errorf("after %s: %d sounds are on, want %d", js, n, want)
		}
	}
	after("play(true)", 0)
	after("v.muted = false", 1)
	after("v.muted = true", 0)
	after("play(false)", 1)
	after("play(false)", 1) // the first one's ended
	after("v.pause()", 0)
	after("v.play()", 1)
	after("v.pause()", 0)

	// A failure is told once, and doesn't stop the video.
	fail.Store(true)
	after("v.play()", 0)
	told := 0
	for _, c := range p.Console {
		if strings.Contains(c.Text, "no speakers today") {
			told++
		}
	}
	if told != 1 {
		t.Errorf("told %d times: %v", told, p.Console)
	}
}

// Speakers that are a little fast or slow keep their pictures, which never go
// back or jump for that.
func TestMediaClockFollowsSound(t *testing.T) {
	for _, off := range []float64{-0.01, -0.0001, 0.0001, 0.01} {
		synctest.Test(t, func(t *testing.T) {
			const step = 20 * time.Millisecond
			pl := &mediaPlayer{duration: -1, rate: 1, running: true, since: time.Now()}
			heard := 60 * time.Millisecond // it began late, too
			last, worst := time.Duration(0), time.Duration(0)
			for i := range 60 * 50 {
				pl.follow(heard - pl.now())
				if now := pl.now(); now < last {
					t.Fatalf("%v: back from %v to %v", off, last, now)
				}
				time.Sleep(step)
				heard += time.Duration(float64(step) * (1 + off))
				if last = pl.now(); i > 200 {
					worst = max(worst, (heard - last).Abs())
				}
			}
			if worst > 6*time.Millisecond {
				t.Errorf("%v: %v apart", off, worst)
			}
			if pl.follow(0); pl.pull != 0 {
				t.Errorf("%v: still pulled without sound", off)
			}
		})
	}
}
