package sh

import (
	"math"
	"testing"
	"time"

	"godeep/drivers/apple/macaudio"
)

func TestAudioShotMath(t *testing.T) {
	var tone []float32
	next := sine(1000, 500*time.Millisecond, 0.5, 0.25)
	for {
		l, r, ok := next()
		if !ok {
			break
		}
		if math.Abs(l-2*r) > 1e-9 {
			t.Fatalf("left %v, right %v", l, r)
		}
		tone = append(tone, float32(l))
	}
	if len(tone) != macaudio.SampleRate/2 {
		t.Fatalf("%d samples", len(tone))
	}
	if peak, rms := levels(tone); math.Abs(peak+6) > 0.1 || math.Abs(rms+9.1) > 0.3 {
		t.Errorf("peak %.2f dB, level %.2f dB", peak, rms)
	}
	if peak, rms := levels(nil); peak != -120 || rms != -120 {
		t.Errorf("silence: %v %v", peak, rms)
	}
	if on, off := loudest(tone, 1000, macaudio.SampleRate), loudest(tone, 4000, macaudio.SampleRate); math.Abs(on-0.5) > 0.01 || off > 0.01 {
		t.Errorf("1 kHz %v, 4 kHz %v", on, off)
	}

	// Into a WAV and back, then to the speakers' rate from half of it.
	a := newAudioShot("x", tone, macaudio.SampleRate/2)
	back, rate, err := readWAV(a.WAV)
	if err != nil || rate != macaudio.SampleRate/2 || len(back) != len(tone) || a.Length != time.Second {
		t.Fatalf("%d samples at %d, %v: %v", len(back), rate, a.Length, err)
	}
	for i := range back {
		if math.Abs(float64(back[i]-tone[i])) > 1.0/32000 {
			t.Fatalf("sample %d: %v, was %v", i, back[i], tone[i])
		}
	}
	n := 0
	for next := resampled(back, rate); ; n++ {
		if _, _, ok := next(); !ok {
			break
		}
	}
	if n != 2*len(tone) {
		t.Errorf("%d samples at twice the rate", n)
	}
	for _, b := range [][]byte{nil, []byte("RIFF"), make([]byte, 60)} {
		if _, _, err := readWAV(b); err == nil {
			t.Errorf("read %q", b)
		}
	}
}
