package macaudio

import (
	"encoding/binary"
	"math"
)

// Speaker playback is 48 kHz. Six 32-bit channels share one TDM stream:
// both woofers of a side get the low-passed side, and the tweeter gets
// the high-passed side. The DMA period is 2048 frames. Its byte length
// has to be a multiple of 16 because the DMA port moves four words at a
// time even though each PCM frame is six words.
const (
	SampleRate    = 48000
	CrossoverHz   = 1200
	OutputPeak    = 0.4
	SilenceFrames = SampleRate * 50 / 1000
	PeriodFrames  = 2048
	Channels      = 6
	BytesPerFrame = Channels * 4
	PeriodBytes   = PeriodFrames * BytesPerFrame
	RingPeriods   = 4
)

// Split is a one-pole crossover. Low-pass feeds the woofers and high-pass
// feeds the tweeters, so a full-band song is not played into a tweeter.
type Split struct {
	aLP, aHP     float64
	lpL, lpR     float64
	hpL, hpR     float64
	prevL, prevR float64
}

// NewSplit is the 1200 Hz crossover at SampleRate.
func NewSplit() Split {
	rc := 1 / (2 * math.Pi * CrossoverHz)
	dt := 1 / float64(SampleRate)
	return Split{aLP: dt / (rc + dt), aHP: rc / (rc + dt)}
}

func clampPeak(v float64) float64 {
	if v > OutputPeak {
		return OutputPeak
	}
	if v < -OutputPeak {
		return -OutputPeak
	}
	return v
}

func (s *Split) step(x, lp, hp, prev float64) (float64, float64) {
	lp += s.aLP * (x - lp)
	hp = s.aHP * (hp + x - prev)
	return lp, hp
}

// Frame scales one stereo sample by OutputPeak, splits it, and returns the
// six speaker channels: low L, low R, high L, high R, low L, low R.
func (s *Split) Frame(left, right float64) (out [Channels]float64) {
	left, right = clampPeak(left*OutputPeak), clampPeak(right*OutputPeak)
	s.lpL, s.hpL = s.step(left, s.lpL, s.hpL, s.prevL)
	s.lpR, s.hpR = s.step(right, s.lpR, s.hpR, s.prevR)
	s.prevL, s.prevR = left, right
	out[0] = clampPeak(s.lpL)
	out[1] = clampPeak(s.lpR)
	out[2] = clampPeak(s.hpL)
	out[3] = clampPeak(s.hpR)
	out[4] = out[0]
	out[5] = out[1]
	return out
}

// Mix pulls stereo frames, adds silence at both ends, and emits speaker
// frames. done is set on the last frame.
type Mix struct {
	src   func() (left, right float64, ok bool)
	lead  int
	tail  int
	ended bool
	split Split
}

// NewMix silences the first and last 50 ms so the amplifiers mute and
// unmute during silence.
func NewMix(src func() (left, right float64, ok bool)) *Mix {
	return &Mix{src: src, lead: SilenceFrames, tail: SilenceFrames, split: NewSplit()}
}

// Next returns the next speaker frame.
func (m *Mix) Next() (frame [Channels]float64, done bool) {
	var left, right float64
	switch {
	case m.lead > 0:
		m.lead--
	case !m.ended:
		var ok bool
		left, right, ok = m.src()
		if !ok {
			m.ended = true
			if m.tail > 0 {
				m.tail--
				done = m.tail == 0
			} else {
				done = true
			}
		}
	case m.tail > 0:
		m.tail--
		done = m.tail == 0
	default:
		done = true
	}
	return m.split.Frame(left, right), done
}

// WritePeriod encodes up to one DMA period. A short tail is padded to an
// even frame count so the byte length stays a multiple of 16.
func WritePeriod(dst []byte, m *Mix) (n int, done bool) {
	if len(dst) < PeriodBytes {
		panic("macaudio: period buffer is short")
	}
	frames := 0
	for frames < PeriodFrames {
		s, end := m.Next()
		putFrame(dst[frames*BytesPerFrame:], s)
		frames++
		if end {
			if frames%2 == 1 {
				clear(dst[frames*BytesPerFrame : (frames+1)*BytesPerFrame])
				frames++
			}
			return frames * BytesPerFrame, true
		}
	}
	return PeriodBytes, false
}

func putFrame(dst []byte, s [Channels]float64) {
	for ch := 0; ch < Channels; ch++ {
		putS32(dst[ch*4:], s[ch])
	}
}

func putS32(dst []byte, v float64) {
	if v > 1 {
		v = 1
	} else if v < -1 {
		v = -1
	}
	binary.LittleEndian.PutUint32(dst, uint32(int32(math.Round(v*float64(math.MaxInt32)))))
}
