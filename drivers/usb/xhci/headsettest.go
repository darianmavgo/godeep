package xhci

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"
)

// HeadsetTest (selftest TestUSBHeadset) plays a quiet 1 kHz tone to the
// first headset and listens to its microphone meanwhile. It passes when the
// packets of both directions went through, at the rate they should, and the
// microphone's samples aren't all the same. How much of the tone the
// microphone hears is reported, not judged: it depends on where the headset
// lies.
func (s *Service) HeadsetTest(ctx context.Context) (string, error) {
	s.mu.Lock()
	if len(s.headsets) == 0 {
		s.mu.Unlock()
		return "", errors.New("no headset")
	}
	hs := s.headsets[0]
	s.mu.Unlock()

	const seconds = 1.5
	packets := int(seconds * 1000)
	if hs.in == nil {
		return "", fmt.Errorf("%s: no microphone stream: %v", hs.name, hs.micErr)
	}
	hs.hear(true)
	defer hs.hear(false)
	if err := sleep(ctx, 400*time.Millisecond); err != nil {
		return "", err
	}
	quiet := hs.heard()
	out0, in0 := hs.counts()
	t0 := time.Now()

	n := 0
	err := hs.play(ctx, func() (float64, float64, bool) {
		if n == packets*48 {
			return 0, 0, false
		}
		v := 0.03 * math.Sin(2*math.Pi*1000*float64(n)/48000) // -30 dB
		n++
		return v, v, true
	})
	if err != nil {
		return "", fmt.Errorf("%s: playing: %w", hs.name, err)
	}
	var out isoCount
	var took time.Duration
	for {
		o, _ := hs.counts()
		out, took = o.since(out0), time.Since(t0)
		if out.ok+out.lost+out.failed >= packets || took > 3*time.Second {
			break
		}
		if err := sleep(ctx, time.Millisecond); err != nil {
			return "", err
		}
	}
	_, i := hs.counts()
	in, mic := i.since(in0), hs.heard()

	perPacket := 0.0
	if in.ok > 0 {
		perPacket = float64(len(mic)) / float64(in.ok)
	}
	lo, hi := extremes(mic)
	note := fmt.Sprintf("%s: out %s in %v; microphone %s, %.2f samples each, %d to %d; 1 kHz in it %.0f dB, %.0f dB before the tone",
		hs.name, out, took.Round(time.Millisecond), in, perPacket, lo, hi,
		toneLevel(mic, hs.mic.Rate, 1000), toneLevel(quiet, hs.mic.Rate, 1000))

	ms := float64(took) / float64(time.Millisecond)
	want := float64(hs.mic.Rate*hs.mic.Channels) / 1000
	switch {
	case hs.micError() != nil:
		return "", fmt.Errorf("%s: microphone: %w", note, hs.micError())
	case out.ok < packets*99/100:
		return "", fmt.Errorf("playback lost packets: %s", note)
	case math.Abs(ms-float64(packets)) > 0.03*float64(packets):
		return "", fmt.Errorf("%d ms of sound took %.0f ms: %s", packets, ms, note)
	case math.Abs(float64(in.ok)-ms) > 0.03*ms:
		return "", fmt.Errorf("the microphone sent %d packets in %.0f ms: %s", in.ok, ms, note)
	case math.Abs(perPacket-want) > 0.01*want:
		return "", fmt.Errorf("the microphone's packets should hold %.0f samples: %s", want, note)
	case lo == hi:
		return "", fmt.Errorf("the microphone is silent (mute, or the boom arm up?): %s", note)
	}
	return note, nil
}

// hear starts or stops keeping what the microphone hears.
func (hs *headset) hear(on bool) {
	hs.mu.Lock()
	hs.listen, hs.rec = on, nil
	hs.mu.Unlock()
}

// heard takes what the microphone has heard.
func (hs *headset) heard() []int16 {
	hs.mu.Lock()
	b := hs.rec
	hs.rec = nil
	hs.mu.Unlock()
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return out
}

func (hs *headset) counts() (out, in isoCount) {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	if hs.in != nil {
		in = hs.in.n
	}
	return hs.out.n, in
}

func (hs *headset) micError() error {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	return hs.micErr
}

func (c isoCount) since(o isoCount) isoCount {
	c.ok, c.failed, c.lost, c.dry = c.ok-o.ok, c.failed-o.failed, c.lost-o.lost, c.dry-o.dry
	return c
}

func extremes(s []int16) (lo, hi int16) {
	for i, v := range s {
		if i == 0 {
			lo, hi = v, v
		}
		lo, hi = min(lo, v), max(hi, v)
	}
	return lo, hi
}

// toneLevel is the level of one frequency in s, in dB below full scale
// (Goertzel's algorithm); -120 for none.
func toneLevel(s []int16, rate, hz int) float64 {
	if len(s) == 0 || rate == 0 {
		return -120
	}
	k := 2 * math.Cos(2*math.Pi*float64(hz)/float64(rate))
	var s1, s2 float64
	for _, v := range s {
		s1, s2 = float64(v)/32768+k*s1-s2, s1
	}
	amp := 2 * math.Sqrt(max(0, s1*s1+s2*s2-k*s1*s2)) / float64(len(s))
	return max(-120, 20*math.Log10(amp+1e-12))
}
