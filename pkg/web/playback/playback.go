// Package playback implements pure-Go (CGO_ENABLED=0) VP8 video decoding,
// video frame sinks for <video> rendering, and PCM audio mixing (GM9).
package playback

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"sync"
	"sync/atomic"

	"golang.org/x/image/vp8"
)

// DecodeVP8Frame decodes a raw RFC 6386 VP8 keyframe into an *image.NRGBA
// suitable for direct attachment to a <video> replaced element in blink/paint.
func DecodeVP8Frame(frame []byte) (*image.NRGBA, error) {
	if len(frame) < 10 {
		return nil, errors.New("playback: vp8 frame too short")
	}
	dec := vp8.NewDecoder()
	dec.Init(bytes.NewReader(frame), len(frame))
	if _, err := dec.DecodeFrameHeader(); err != nil {
		return nil, err
	}
	ycbcr, err := dec.DecodeFrame()
	if err != nil {
		return nil, err
	}
	return ycbcrToNRGBA(ycbcr), nil
}

func ycbcrToNRGBA(src *image.YCbCr) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := b.Min.Y + y
		rowOff := y * dst.Stride
		for x := 0; x < w; x++ {
			sx := b.Min.X + x
			yi := src.YOffset(sx, sy)
			ci := src.COffset(sx, sy)
			r, g, bl := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
			off := rowOff + x*4
			dst.Pix[off] = r
			dst.Pix[off+1] = g
			dst.Pix[off+2] = bl
			dst.Pix[off+3] = 255
		}
	}
	return dst
}

// VideoSink receives decoded video frames (from VP8 RTP or capture) and forwards
// them to a <video> element callback.
type VideoSink struct {
	frames atomic.Uint64
	mu     sync.RWMutex
	latest *image.NRGBA
	onImg  func(*image.NRGBA)
}

// NewVideoSink constructs a VideoSink with an optional frame callback.
func NewVideoSink(onFrame func(*image.NRGBA)) *VideoSink {
	return &VideoSink{onImg: onFrame}
}

// PushVP8 decodes a raw VP8 keyframe and publishes the resulting NRGBA image.
func (s *VideoSink) PushVP8(frame []byte) error {
	img, err := DecodeVP8Frame(frame)
	if err != nil {
		return err
	}
	s.PushImage(img)
	return nil
}

// PushImage publishes an already-decoded NRGBA frame.
func (s *VideoSink) PushImage(img *image.NRGBA) {
	if img == nil {
		return
	}
	s.frames.Add(1)
	s.mu.Lock()
	s.latest = img
	cb := s.onImg
	s.mu.Unlock()
	if cb != nil {
		cb(img)
	}
}

// Frames returns the total number of frames published to the sink.
func (s *VideoSink) Frames() uint64 { return s.frames.Load() }

// Latest returns the most recently published frame, if any.
func (s *VideoSink) Latest() *image.NRGBA {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.latest
}

// AudioMixer is a thread-safe 48 kHz mono float32 PCM ring buffer & gain stage.
type AudioMixer struct {
	SampleRate int
	mu         sync.Mutex
	buf        []float32
	maxSamples int
}

// NewAudioMixer creates a PCM mixer holding up to maxSamples (default 1s at sampleRate).
func NewAudioMixer(sampleRate, maxSamples int) *AudioMixer {
	if sampleRate <= 0 {
		sampleRate = 48000
	}
	if maxSamples <= 0 {
		maxSamples = sampleRate
	}
	return &AudioMixer{SampleRate: sampleRate, maxSamples: maxSamples}
}

// PushPCM appends samples scaled by gain, clamping to [-1, 1].
func (m *AudioMixer) PushPCM(samples []float32, gain float32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range samples {
		v := s * gain
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		m.buf = append(m.buf, v)
	}
	if len(m.buf) > m.maxSamples {
		m.buf = append([]float32(nil), m.buf[len(m.buf)-m.maxSamples:]...)
	}
}

// Drain removes and returns up to n samples from the mixer buffer.
func (m *AudioMixer) Drain(n int) []float32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n <= 0 || len(m.buf) == 0 {
		return nil
	}
	if n > len(m.buf) {
		n = len(m.buf)
	}
	out := append([]float32(nil), m.buf[:n]...)
	m.buf = m.buf[n:]
	return out
}

// RMS computes the root-mean-square amplitude of currently buffered samples.
func (m *AudioMixer) RMS() float32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.buf) == 0 {
		return 0
	}
	var sum float64
	for _, s := range m.buf {
		sum += float64(s) * float64(s)
	}
	return float32(math.Sqrt(sum / float64(len(m.buf))))
}
