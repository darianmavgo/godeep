package content

import (
	"context"
	"sync"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// elementFeed is where the sound of a media element goes that is the source of
// a MediaElementAudioSourceNode, in place of the speakers.
type elementFeed struct {
	mu      sync.Mutex
	next    func() (l, r float64, ok bool) // while it plays, at soundRate
	place   float64                        // from was to now
	was, at [2]float64
}

// sound is the player's, as Page.sound is that of the speakers.
func (f *elementFeed) sound(ctx context.Context, next func() (l, r float64, ok bool)) error {
	f.mu.Lock()
	f.next = next
	f.mu.Unlock()
	<-ctx.Done()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next = nil
	return nil
}

// fill gives a quantum at the rate of the graph.
func (f *elementFeed) fill(out [][]float32, rate float64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next == nil {
		f.was, f.at = [2]float64{}, [2]float64{}
		return false
	}
	step := soundRate / rate
	for i := range out[0] {
		for f.place += step; f.place >= 1; f.place-- {
			l, r, ok := f.next()
			if !ok {
				f.next = nil
				return i > 0
			}
			f.was, f.at = f.at, [2]float64{l, r}
		}
		for c, ch := range out {
			v := f.at[min(c, 1)]
			if step != 1 {
				v = f.was[min(c, 1)] + (v-f.was[min(c, 1)])*f.place
			}
			ch[i] = float32(v)
		}
	}
	return true
}

// soundOf is where the sound of a player goes: to the speakers, or to the node
// of an AudioContext.
func (p *Page) soundOf(pl *mediaPlayer) SoundFunc {
	f := p.fed[pl.node]
	if f == nil {
		return p.sound
	}
	return func(ctx context.Context, next func() (float64, float64, bool)) error {
		if pl.foreign != nil && pl.foreign() { // scripts may not hear it
			p.AddConsole("warning", "MediaElementAudioSource outputs zeroes due to CORS access restrictions for "+pl.node.Attr["src"])
			from := next
			next = func() (float64, float64, bool) {
				_, _, ok := from()
				return 0, 0, ok
			}
		}
		return f.sound(ctx, next)
	}
}

// feedElement has the sound of an element go to a node of c, now and with
// whatever it loads later.
func (c *audioContext) feedElement(args []value.Value) func([][]float32) bool {
	p := c.p
	node := p.nodeOf(args)
	if node == nil {
		return nil
	}
	f := &elementFeed{}
	if p.fed == nil {
		p.fed = map[*dom.Node]*elementFeed{}
	}
	p.fed[node] = f
	if p.mediaEls != nil {
		for _, pl := range p.mediaEls.players {
			if pl.node != node {
				continue
			}
			if s := pl.playing; s != nil {
				s.stop()
				pl.playing = nil
			}
			pl.mu.Lock()
			pl.sound = p.soundOf(pl)
			pl.mu.Unlock()
		}
	}
	rate := c.g.Rate()
	return func(out [][]float32) bool { return f.fill(out, rate) }
}
