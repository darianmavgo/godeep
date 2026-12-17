package xhci

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Microphones are the headsets that have one.
func (s *Service) Microphones() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, hs := range s.headsets {
		if hs.in != nil {
			out = append(out, hs.name)
		}
	}
	return out
}

// MicrophoneFormat is what RecordHeadset gives from the named headset.
func (s *Service) MicrophoneFormat(name string) (channels, rate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, hs := range s.headsets {
		if hs.name == name && hs.in != nil {
			return max(1, hs.mic.Channels), hs.mic.Rate
		}
	}
	return 0, 0
}

// RecordHeadset passes the named headset's microphone to f, some 10 ms a
// call, until f returns false, the headset goes or ctx ends.
func (s *Service) RecordHeadset(ctx context.Context, name string, f func([]float32) bool) error {
	s.mu.Lock()
	var hs *headset
	for _, h := range s.headsets {
		if h.name == name {
			hs = h
		}
	}
	s.mu.Unlock()
	if hs == nil || hs.in == nil {
		return fmt.Errorf("usb audio: %s has no microphone", name)
	}
	hs.mu.Lock()
	busy := hs.listen
	hs.mu.Unlock()
	if busy {
		return errors.New("usb audio: already recording")
	}
	hs.hear(true)
	defer hs.hear(false)
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-hs.gone:
			return errHeadsetGone
		case <-t.C:
		}
		pcm := hs.heard()
		if len(pcm) == 0 {
			if time.Since(last) > 2*time.Second {
				return fmt.Errorf("usb audio: %s sends no sound (%v)", name, hs.micError())
			}
			continue
		}
		last = time.Now()
		if !f(floats(pcm)) {
			return nil
		}
	}
}

// floats are 16-bit samples as -1..1.
func floats(pcm []int16) []float32 {
	out := make([]float32, len(pcm))
	for i, v := range pcm {
		out[i] = float32(v) / 32768
	}
	return out
}
