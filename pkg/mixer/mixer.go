// Package mixer lets several sounds play at once on a sound card that takes
// one stream.
package mixer

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
)

// Source gives a sound's next stereo sample, and ok false at its end.
type Source = func() (left, right float64, ok bool)

// ErrQuiet ends sounds that gave nothing but silence for Mixer.Quiet samples.
var ErrQuiet = errors.New("sound: stopped after a long silence")

var errDown = errors.New("sound: the card is stopping")

// Mixer adds up what its sounds give and plays the sum with Out, which runs
// from the first sound's start to the last one's end.
type Mixer struct {
	Out  func(ctx context.Context, next Source) error // the card, one call at a time
	Go   func(func(context.Context)) bool             // starts a goroutine of the card's Proc
	Lead int                                          // samples of silence first, so a sound is heard as long after its samples are taken as one that joins later
	// Quiet is how many samples of silence in a row end all sounds: one that
	// never finishes doesn't keep the amplifiers on. 0: no limit.
	Quiet int

	mu      sync.Mutex
	voices  []*voice
	ending  []*voice // gave their last sample; it may still be on its way out
	running bool
	stop    context.CancelFunc // of the call of Out; nil between calls
	over    chan struct{}      // closed after it
	lead    int
	quiet   int
	taken   int // samples
}

type voice struct {
	next Source
	end  int // when it was heard to the end, in Mixer.taken
	done chan error
}

// Play plays next to its end, or until ctx ends, with whatever else plays.
// next is not called again after Play returned.
func (m *Mixer) Play(ctx context.Context, next Source) error {
	if next == nil {
		return errors.New("sound: nothing to play")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	v := &voice{next: next, done: make(chan error, 1)}
	m.mu.Lock()
	m.voices = append(m.voices, v)
	m.quiet = 0
	if !m.running {
		m.running = true
		if !m.Go(m.run) {
			m.running = false
			m.voices = nil
			m.mu.Unlock()
			return errDown
		}
	}
	m.mu.Unlock()
	select {
	case err := <-v.done:
		return err
	case <-ctx.Done():
	}
	m.mu.Lock()
	mine := func(o *voice) bool { return o == v }
	m.voices = slices.DeleteFunc(m.voices, mine)
	m.ending = slices.DeleteFunc(m.ending, mine)
	var over chan struct{}
	if len(m.voices)+len(m.ending) == 0 && m.stop != nil {
		m.stop() // at once, not after what is queued
		over = m.over
	}
	m.mu.Unlock()
	if over != nil {
		<-over
	}
	return ctx.Err()
}

// run plays while there are sounds.
func (m *Mixer) run(parent context.Context) {
	for {
		m.mu.Lock()
		if len(m.voices) == 0 {
			m.running = false
			m.mu.Unlock()
			return
		}
		ctx, cancel := context.WithCancel(parent)
		over := make(chan struct{})
		m.stop, m.over, m.lead, m.quiet = cancel, over, m.Lead, 0
		m.mu.Unlock()

		err := m.Out(ctx, m.next)

		m.mu.Lock()
		stopped := ctx.Err() != nil && parent.Err() == nil // by Play, above
		cancel()
		m.stop = nil
		for _, v := range m.ending {
			v.done <- err
		}
		m.ending = nil
		if err != nil && !stopped {
			for _, v := range m.voices {
				v.done <- err
			}
			m.voices = nil
		}
		close(over)
		m.mu.Unlock()
	}
}

func (m *Mixer) next() (left, right float64, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lead > 0 {
		m.lead--
		return 0, 0, true
	}
	for i := 0; i < len(m.voices); {
		v := m.voices[i]
		l, r, more, err := v.take()
		if more {
			left, right = left+l, right+r
			i++
			continue
		}
		m.voices = slices.Delete(m.voices, i, i+1)
		if err != nil {
			v.done <- err
			continue
		}
		v.end = m.taken + m.Lead
		m.ending = append(m.ending, v)
	}
	if len(m.voices) == 0 {
		return 0, 0, false // Out returns when all was heard
	}
	m.taken++
	for len(m.ending) > 0 && m.ending[0].end <= m.taken {
		m.ending[0].done <- nil
		m.ending = slices.Delete(m.ending, 0, 1)
	}
	if left != 0 || right != 0 {
		m.quiet = 0
	} else if m.quiet++; m.Quiet > 0 && m.quiet >= m.Quiet {
		for _, v := range m.voices {
			v.done <- ErrQuiet
		}
		m.voices = nil
		return 0, 0, false
	}
	return limit(left), limit(right), true
}

// take is the voice's next sample. A panic in it ends this sound only, not
// the card.
func (v *voice) take() (l, r float64, ok bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			l, r, ok, err = 0, 0, false, fmt.Errorf("sound: panic: %v", p)
		}
	}()
	l, r, ok = v.next()
	return l, r, ok, nil
}

// limit keeps a sum of loud sounds in range.
func limit(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return max(-1, min(1, v))
}
