package content

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
)

// hertz is how often sound goes through zero upwards in a second.
func hertz(s []float32, rate float64) float64 {
	n, first, last := -1, 0, 0
	for i := 1; i < len(s); i++ {
		if s[i-1] < 0 && s[i] >= 0 {
			if n++; n == 0 {
				first = i
			}
			last = i
		}
	}
	return float64(n) * rate / float64(last-first)
}

// However fast it plays, a tone stays the same tone, as loud, and what sounds
// at a moment comes at its time.
func TestStretch(t *testing.T) {
	const rate = 44100
	in := make([]float32, 4*rate)
	for i := range in {
		in[i] = float32(0.2 * math.Sin(2*math.Pi*440*float64(i)/rate))
		if i >= 2*rate && i < 2*rate+rate/4 {
			in[i] *= 4 // a louder part from 2 s to 2.25 s
		}
	}
	for _, speed := range []float64{0.0625, 0.25, 0.5, 0.75, 1.25, 1.5, 1.75, 2, 4, 16} {
		s := newStretch(rate)
		var out, right []float32
		for at := 0; at < len(in); at += 1024 {
			part := in[at:min(at+1024, len(in))]
			s.add(part, part)
			for {
				l, r, ok := s.next(speed)
				if !ok {
					break
				}
				out, right = append(out, l...), append(right, r...)
			}
			if n := len(s.in[0]); n > rate/5 && speed < 4 {
				t.Fatalf("speed %v: %d samples are kept", speed, n)
			}
		}
		if got, want := float64(len(out))/rate, 4/speed; math.Abs(got-want) > 0.06/speed+0.03 {
			t.Errorf("speed %v: %.2f s, want %.2f", speed, got, want)
		}
		quiet := out[:int(1.9*rate/speed)]
		if h := hertz(quiet, rate); math.Abs(h-440) > 9 {
			t.Errorf("speed %v: a tone of %.0f Hz, want 440", speed, h)
		}
		for i, v := range quiet {
			if v > 0.23 || v < -0.23 || v != right[i] {
				t.Fatalf("speed %v: %v at %d", speed, v, i)
			}
		}
		first := 0
		for i, v := range out {
			if v > 0.4 {
				first = i
				break
			}
		}
		if got, want := float64(first)/rate, 2/speed; math.Abs(got-want) > 0.03+0.025/speed { // a block moves by up to 15 ms
			t.Errorf("speed %v: the loud part comes at %.3f s, want %.3f", speed, got, want)
		}
	}
}

// Silence, and what is no sound at all, can't stop it.
func TestStretchSilence(t *testing.T) {
	for _, v := range []float32{0, 1, float32(math.NaN())} {
		s := newStretch(48000)
		part := make([]float32, 960)
		for i := range part {
			part[i] = v
		}
		for i := range 300 {
			s.add(part, part)
			for {
				if _, _, ok := s.next([]float64{0.25, 3, 0.0625, 1.3, 16}[i/60]); !ok {
					break
				}
			}
		}
	}
}

// The sound stays with the clock when the speed changes as it plays, and so
// does its pitch.
func TestSoundStreamSpeeds(t *testing.T) {
	for try := 0; ; try++ {
		wrong, late := soundStreamSpeeds(t)
		if len(wrong) > 0 && late > 50*time.Millisecond && try < 8 {
			continue // the computer was busy: the clock went on without the sound
		}
		for _, w := range wrong {
			t.Errorf("%s (the test was up to %v late)", w, late)
		}
		return
	}
}

func soundStreamSpeeds(t *testing.T) (wrong []string, late time.Duration) {
	const pcm = 48000
	file, err := mp4.Open(readerOf(beepAudio), int64(len(beepAudio)))
	if err != nil {
		t.Fatal(err)
	}
	track := file.Tracks[0]
	pl := testPlayer(nil, samplesOf(track, beepAudio, file.Duration, 0))
	pl.volume, pl.running, pl.since = 1, true, time.Now()
	s := &soundStream{pl: pl}
	var tone []float32
	heard := 0
	for i := 0; ; i++ {
		pl.mu.Lock()
		switch now := pl.now(); {
		case i%40 == 0: // each 0.4 s
			pl.base, pl.since = now, time.Now()
			pl.rate = []float64{1, 2, 0.5, 1.5, 1}[i/40%5]
		case now > 1700*time.Millisecond:
			pl.mu.Unlock()
			if heard < 2 {
				wrong = append(wrong, fmt.Sprintf("%d tones, want 2", heard))
			}
			return wrong, late
		}
		now := pl.now()
		pl.mu.Unlock()
		top := float32(0)
		for range pcm / 100 {
			v, _, _ := s.next()
			l := float32(v)
			top = max(top, l)
			if l > 0.3 || len(tone) > 0 {
				tone = append(tone, l)
			}
		}
		into := (now + 500*time.Millisecond) % time.Second
		if top > 0.3 && into > 250*time.Millisecond && into < 850*time.Millisecond {
			wrong = append(wrong, fmt.Sprintf("the tone at %v", now))
		}
		if top < 0.05 && len(tone) > 0 {
			heard++
			loud := len(tone)
			for loud > 0 && tone[loud-1] < 0.3 {
				loud--
			}
			if h := hertz(tone[:loud], pcm); math.Abs(h-1000) > 60 {
				wrong = append(wrong, fmt.Sprintf("a tone of %.0f Hz at %v, want 1000", h, now))
			}
			tone = nil
		}
		next := pl.since.Add(time.Duration(i%40+1) * 10 * time.Millisecond)
		time.Sleep(time.Until(next))
		late = max(late, time.Since(next))
	}
}
