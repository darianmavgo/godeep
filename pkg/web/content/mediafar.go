package content

import (
	"fmt"
	"math"
	"time"
)

// A worker's MediaSource plays in an element of a page. The player is the
// page's, and the worker's scripts add to its buffers on their own goroutine;
// what the two scripts tell each other goes from one goroutine to the other.

// giveMedia is the number in the tab of a MediaSource of p, a worker's, which
// its MediaSourceHandle carries.
func (p *Page) giveMedia() int {
	h := p.hub()
	h.mu.Lock()
	defer h.mu.Unlock()
	if p.self == nil {
		return 0
	}
	if h.media == nil {
		h.media = map[int]*worker{}
	}
	h.last++
	h.media[h.last] = p.self
	return h.last
}

// attachMedia has pl play the MediaSource with that number, unless it has
// played or its worker has ended.
func (p *Page) attachMedia(pl *mediaPlayer, key int) bool {
	h := p.hub()
	h.mu.Lock()
	w := h.media[key]
	delete(h.media, key)
	h.mu.Unlock()
	if w == nil {
		return false
	}
	id := 0 // of pl there; only the worker's goroutine uses it
	w.tell(func(sub *Page) {
		if h := sub.mediaEls; h != nil {
			h.last++
			id = h.last
			h.sources[id] = pl
			sub.fireMedia(h, 0, "@open", fmt.Sprint(key, " ", id))
		}
	})
	pl.leave = func() {
		w.tell(func(sub *Page) {
			if h := sub.mediaEls; h != nil {
				sub.fireMedia(h, 0, "@close", fmt.Sprint(id))
				delete(h.sources, id)
			}
		})
	}
	return true
}

// tellPage has the page's side of media.js hear of its element, as long as pl
// plays it. A worker calls it.
func (pl *mediaPlayer) tellPage(typ, msg string) {
	p := pl.page
	p.post(func() {
		if h := p.mediaEls; h != nil && h.players[pl.id] == pl {
			p.fireMedia(h, pl.id, typ, msg)
		}
	})
}

// end is that the element no longer plays this.
func (pl *mediaPlayer) end() {
	pl.cancel()
	if pl.leave != nil {
		pl.leave()
		pl.leave = nil
	}
}

// length is the video's in seconds, just as the page said it if it did. pl.mu
// is held.
func (pl *mediaPlayer) length() float64 {
	if pl.duration < 0 {
		return math.NaN()
	}
	d := length(pl.duration)
	if pl.lengthSet && (math.IsInf(d, 1) && pl.long > 1e8 || math.Abs(d-pl.long) < 2e-9) {
		return pl.long
	}
	return d
}

// seekable is where one can seek to: from, to. source is whether it plays a
// MediaSource. pl.mu is held.
func (pl *mediaPlayer) seekable(source bool) []float64 {
	d := pl.length()
	switch {
	case source && math.IsInf(d, 1):
		r := pl.buffered()
		if len(r) == 0 {
			return pl.live
		}
		from, to := 0.0, inSeconds(r[len(r)-1])
		if pl.live != nil {
			from, to = min(pl.live[0], inSeconds(r[0])), max(pl.live[1], to)
		}
		return []float64{from, to}
	case (source || pl.ready > 0) && d > 0 && !math.IsInf(d, 1):
		return []float64{0, d}
	}
	return nil
}

// inSeconds is the number nearest to d, which d.Seconds isn't always: it adds two parts.
func inSeconds(d time.Duration) float64 { return float64(d) / float64(time.Second) }
