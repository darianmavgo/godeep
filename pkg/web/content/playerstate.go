package content

import (
	"cmp"

	"github.com/darianmavgo/gomium/web/dom"
)

// Player is what the media element n is at, for the developer tools' tree of its controls.
type Player struct {
	Dark                    bool // its colour scheme
	Source, Ready           bool // it has something to play, and knows how long that is
	Playing, Starved, Ended bool // Starved: it waits for more
	Audio, Video            bool // what is in it
	Muted                   bool
	Volume                  float64              // whether it is muted or not
	At, Length, Loaded      float64              // seconds; Length may be infinite
	W, H                    float64              // of the element without its border and padding
	Text                    func(string) float64 // how wide the controls write something; may be nil
}

// PlayerOf is the state of n, a video or audio element of p.
func (p *Page) PlayerOf(n *dom.Node) (s Player) {
	s.Volume = 1
	if b := p.boxIndex().Box(n); b != nil {
		s.Dark = b.Style != nil && b.Style.UsedDarkScheme
		s.W, s.H = b.ContentW, b.ContentH
		if b.MediaFace != nil {
			s.Text = func(t string) float64 { return b.MediaFace.Measure(t) }
		}
	}
	s.Muted = n.HasAttr("muted")
	if n.Media != nil {
		s.Muted = n.Media.Muted
	}
	if p.mediaEls == nil || p.JSDOM == nil {
		return s
	}
	pl := p.mediaEls.players[p.JSDOM.ID(n)]
	if pl == nil {
		return s
	}
	pl.mu.Lock()
	defer pl.mu.Unlock()
	s.Source, s.Ready = !pl.broken && pl.err == nil, pl.ready > 0
	s.Playing, s.Ended = !pl.paused, pl.ended
	s.Starved = s.Playing && pl.ready < 3
	s.Muted, s.Volume = pl.volume == 0, cmp.Or(pl.volume, 1)
	if s.Ready {
		s.Audio, s.Video = pl.stream(true) != nil, pl.stream(false) != nil
		s.At, s.Length = pl.now().Seconds(), length(pl.duration)
		for r, i := pl.buffered(), 0; i+1 < len(r); i += 2 {
			if at := pl.now(); at >= r[i] && at <= r[i+1] {
				s.Loaded = r[i+1].Seconds()
			}
		}
	}
	return s
}
