package content

import (
	"bytes"
	"encoding/binary"
	"image"
	"time"
)

// A page's scripts can run for longer than a picture of a video lasts. The
// window has the last picture of the page then, and goes on with the videos in
// it: it takes their pictures from the players, which decode on goroutines of
// their own, and draws them wherever the page showed the video's last one. What
// the page has over a video, like its controls, stays as it is until the page
// is back.

// late is what a player knows of that, under its mu.
type late struct {
	painted *image.NRGBA    // the picture last drawn in the page
	pinned  *image.NRGBA    // kept while a LateVideo runs alongside off-thread RenderViewport
	at      image.Rectangle // where that is, in pixels of the document
	frame   *image.NRGBA    // the newest the window has taken, if the page hasn't got it yet
	gen     int             // mediaPlayer.gen then
	dirty   bool            // pic.frame is newer than painted and can be blitted directly
}

// LateVideo is a video that goes on while the page's scripts run.
type LateVideo struct {
	pl   *mediaPlayer
	gen  int
	was  *image.NRGBA    // pinned painted frame matching under
	at   image.Rectangle // where was was drawn, in document pixels
	seen image.Rectangle // the part of the document that img is
	runs [][]int32       // for each row of seen, from where to where the video is seen, from the video's left
	img  *image.NRGBA
	not  bool // the video isn't where it should be
}

// LateVideos are the page's videos that play. It is called before the page's
// tasks run, and Next from the window while they do. Call Done when finished.
func (p *Page) LateVideos() (out []*LateVideo) {
	if p == nil || p.mediaEls == nil {
		return nil
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		if pl.running && pl.pic != nil && pl.late.painted != nil && pl.late.painted == pl.pic.frame {
			was, at := pl.late.painted, pl.late.at
			pl.late.pinned = was
			out = append(out, &LateVideo{pl: pl, gen: pl.gen, was: was, at: at})
		}
		pl.mu.Unlock()
	}
	return out
}

// Done releases the pinned reference frame captured by LateVideos. It does not
// recycle v.img because Gio's zero-copy ImageOp may still reference it.
func (v *LateVideo) Done() {
	if v == nil || v.pl == nil {
		return
	}
	pl := v.pl
	pl.mu.Lock()
	if pl.late.pinned == v.was {
		pl.late.pinned = nil
		if v.was != pl.late.painted {
			pl.recycle(v.was)
		}
	}
	pl.mu.Unlock()
}

// Next is the page's picture where the video is, with the video's for now, and
// where in the document that is. under is what the window has of the page. img
// is nil as long as that has the right picture. on: there will be others.
func (v *LateVideo) Next(under *image.NRGBA) (img *image.NRGBA, at image.Rectangle, changed, on bool) {
	pl := v.pl
	pl.mu.Lock()
	if v.not || pl.closed || !pl.running || pl.gen != v.gen {
		pl.mu.Unlock()
		return v.img, v.seen, false, false
	}
	now := pl.now()
	if len(pl.frames) == 0 || pl.frames[0].at > now {
		pl.mu.Unlock()
		return v.img, v.seen, false, true
	}
	if v.img == nil {
		was, paintedAt := v.was, v.at
		pl.mu.Unlock()
		ok := v.findWith(under, was, paintedAt)
		pl.mu.Lock()
		if !ok {
			v.img, v.not = nil, true
			pl.mu.Unlock()
			return nil, v.seen, false, false
		}
		if v.not || pl.closed || !pl.running || pl.gen != v.gen {
			pl.mu.Unlock()
			return v.img, v.seen, false, false
		}
		now = pl.now()
		if len(pl.frames) == 0 || pl.frames[0].at > now {
			pl.mu.Unlock()
			return v.img, v.seen, false, true
		}
	}
	lateTol := time.Duration(pl.rate * float64(pictureLate))
	n := 1
	for n < len(pl.frames) && pl.frames[n].at <= now-lateTol {
		pl.dropped++
		pl.recycle(pl.frames[n-1].img)
		n++
	}
	f := pl.frames[n-1]
	pl.frames = append(pl.frames[:0], pl.frames[n:]...)
	pl.wake.Broadcast()
	if pl.pic == nil || f.img.Rect.Size() != v.at.Size() || f.size != pl.pic.size { // the page must see to that
		pl.dropped++
		pl.recycle(f.img)
		pl.mu.Unlock()
		return v.img, v.seen, false, true
	}
	paintedAt := v.at
	pl.shown++
	pl.notes.picture(true)
	pl.mu.Unlock()
	for i, runs := range v.runs {
		from := f.img.Pix[(v.seen.Min.Y+i-paintedAt.Min.Y)*f.img.Stride:]
		to := v.img.Pix[i*v.img.Stride:]
		off := int32(v.seen.Min.X - paintedAt.Min.X)
		for ; len(runs) > 1; runs = runs[2:] {
			copy(to[4*(runs[0]-off):4*(runs[1]-off)], from[4*runs[0]:4*runs[1]])
		}
	}
	pl.mu.Lock()
	if pl.closed || pl.gen != v.gen {
		pl.recycle(f.img)
	} else {
		pl.recycle(pl.late.frame)
		pl.late.frame, pl.late.gen = f.img, pl.gen
	}
	pl.mu.Unlock()
	return v.img, v.seen, true, true
}

// find finds where under shows the picture that was painted last. It reports
// false if that is less than half of it.
func (v *LateVideo) find(under *image.NRGBA) bool {
	return v.findWith(under, v.pl.late.painted, v.pl.late.at)
}

func (v *LateVideo) findWith(under, was *image.NRGBA, at image.Rectangle) bool {
	seen, runs, ok := findVideoRuns(under, was, at)
	v.seen = seen
	if !ok {
		return false
	}
	img := image.NewNRGBA(image.Rectangle{Max: seen.Size()})
	for i := range runs {
		b := under.Pix[under.PixOffset(seen.Min.X, seen.Min.Y+i):][:4*seen.Dx()]
		copy(img.Pix[i*img.Stride:], b)
	}
	v.runs = runs
	v.img = img
	return true
}

// findVideoRuns compares under against was at document rect at and returns the
// visible intersection and per-row [start, end) runs (relative to at.Min.X)
// where the pixels match. Returns ok=false if less than half of seen matches.
func findVideoRuns(under, was *image.NRGBA, at image.Rectangle) (seen image.Rectangle, runs [][]int32, ok bool) {
	seen = at.Intersect(under.Rect)
	if was == nil || was.Rect.Size() != at.Size() || seen.Empty() {
		return seen, nil, false
	}
	w := seen.Dx()
	runs = make([][]int32, seen.Dy())
	x0, found := int32(seen.Min.X-at.Min.X), 0
	for i := range runs {
		a := was.Pix[was.PixOffset(was.Rect.Min.X+int(x0), was.Rect.Min.Y+seen.Min.Y-at.Min.Y+i):][:4*w]
		b := under.Pix[under.PixOffset(seen.Min.X, seen.Min.Y+i):][:4*w]
		if bytes.Equal(a, b) {
			runs[i] = []int32{x0, x0 + int32(w)}
			found += w
			continue
		}
		in := false
		for x := 0; x < w; x++ {
			same := binary.LittleEndian.Uint32(a[4*x:]) == binary.LittleEndian.Uint32(b[4*x:])
			if same != in {
				runs[i], in = append(runs[i], x0+int32(x)), same
			}
			if same {
				found++
			}
		}
		if in {
			runs[i] = append(runs[i], x0+int32(w))
		}
	}
	if found < w*seen.Dy()/2 {
		return seen, nil, false
	}
	return seen, runs, true
}

type videoBlitEntry struct {
	gen    int
	at     image.Rectangle
	seen   image.Rectangle
	runs   [][]int32
	paints uint64
	scroll int
	size   image.Point
}

// VideoBlitCache caches overlay-masked scanline runs for direct video blits
// into the viewport buffer across consecutive frames.
type VideoBlitCache struct {
	entries map[*mediaPlayer]*videoBlitEntry
}

// Clear drops all cached video blit masks.
func (c *VideoBlitCache) Clear() {
	if c == nil || len(c.entries) == 0 {
		return
	}
	clear(c.entries)
}

// Invalidate drops cached masks for any video overlapping r (in document px).
func (c *VideoBlitCache) Invalidate(r image.Rectangle) {
	if c == nil || len(c.entries) == 0 || r.Empty() {
		return
	}
	for pl, e := range c.entries {
		if e.at.Overlaps(r) || e.seen.Overlaps(r) {
			delete(c.entries, pl)
		}
	}
}

// HasDirtyVideos reports whether any media player has a new frame waiting to
// be blitted directly into the viewport buffer.
func (p *Page) HasDirtyVideos() bool {
	if p == nil || p.mediaEls == nil {
		return false
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		d := pl.late.dirty
		pl.mu.Unlock()
		if d {
			return true
		}
	}
	return false
}

// FallbackDirtyVideos clears late.dirty on all players and queues their CSS
// bounding rects in motions.parts (or marks the whole page dirty if needed).
func (p *Page) FallbackDirtyVideos() {
	if p == nil || p.mediaEls == nil {
		return
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		d := pl.late.dirty
		pl.late.dirty = false
		pl.mu.Unlock()
		if d && !p.redrawn(pl.node) {
			p.noteDirty("media")
			p.frameDirty = true
		}
	}
}

// BlitVideos copies dirty video frames directly into dst along overlay-masked
// scanline runs cached in cache. It returns document-pixel rectangles that were
// blitted and CSS-pixel rectangles that fell back to PaintPart.
func (p *Page) BlitVideos(dst *image.NRGBA, scale float64, cache *VideoBlitCache, paints uint64, scrollPx int, viewPx image.Point) (blitted []image.Rectangle, fallback []image.Rectangle) {
	if p == nil || p.mediaEls == nil || dst == nil {
		return nil, nil
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		if !pl.late.dirty {
			pl.mu.Unlock()
			continue
		}
		pl.late.dirty = false
		was := pl.late.painted
		at := pl.late.at
		gen := pl.gen
		var frame *image.NRGBA
		if pl.pic != nil {
			frame = pl.pic.frame
		}
		pl.mu.Unlock()

		queueFallback := func() {
			if cache != nil {
				delete(cache.entries, pl)
			}
			if r, ok := p.reachOf(mover{n: pl.node}, true); ok {
				if r = r.Intersect(p.windowPart()); !r.Empty() {
					fallback = append(fallback, r)
				}
			} else {
				p.noteDirty("media")
				p.frameDirty = true
			}
		}

		if frame == nil || was == nil || at.Empty() || frame.Rect.Size() != at.Size() || was.Rect.Size() != at.Size() {
			queueFallback()
			continue
		}
		if frame == was {
			continue
		}
		seen := at.Intersect(dst.Rect)
		if seen.Empty() {
			continue
		}

		var e *videoBlitEntry
		if cache != nil && cache.entries != nil {
			e = cache.entries[pl]
		}
		if e == nil || e.gen != gen || e.at != at || e.seen != seen || e.paints != paints || e.scroll != scrollPx || e.size != viewPx {
			var runs [][]int32
			var ok bool
			seen, runs, ok = findVideoRuns(dst, was, at)
			if !ok {
				queueFallback()
				continue
			}
			e = &videoBlitEntry{
				gen:    gen,
				at:     at,
				seen:   seen,
				runs:   runs,
				paints: paints,
				scroll: scrollPx,
				size:   viewPx,
			}
			if cache != nil {
				if cache.entries == nil {
					cache.entries = make(map[*mediaPlayer]*videoBlitEntry)
				}
				cache.entries[pl] = e
			}
		}

		off := int32(seen.Min.X - at.Min.X)
		for i, runs := range e.runs {
			from := frame.Pix[frame.PixOffset(frame.Rect.Min.X, frame.Rect.Min.Y+seen.Min.Y+i-at.Min.Y):]
			to := dst.Pix[dst.PixOffset(seen.Min.X, seen.Min.Y+i):]
			for ; len(runs) > 1; runs = runs[2:] {
				copy(to[4*(runs[0]-off):4*(runs[1]-off)], from[4*runs[0]:4*runs[1]])
			}
		}

		pl.mu.Lock()
		if pl.gen == gen && pl.pic != nil && pl.pic.frame == frame && pl.late.at == at {
			old := pl.late.painted
			pl.late.painted = frame
			if old != frame {
				pl.recycle(old)
			}
		}
		pl.mu.Unlock()

		blitted = append(blitted, seen)
	}
	return blitted, fallback
}

// takeLate has the page show the picture that the window went on to. pl.mu is
// locked.
func (pl *mediaPlayer) takeLate() bool {
	f := pl.late.frame
	if pl.late.frame = nil; f == nil {
		return false
	}
	if pl.pic == nil || pl.stale || pl.late.gen != pl.gen {
		pl.recycle(f)
		return false
	}
	pl.recycle(pl.pic.frame)
	pl.pic.frame = f
	return true
}

// ShowLate has the page paint the pictures that the window went on to, once
// its scripts have ended.
func (p *Page) ShowLate() {
	if p == nil || p.mediaEls == nil {
		return
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		took := pl.takeLate()
		blit := took && !p.boxDirty && p.motions.shown && pl.late.painted != nil && !pl.late.at.Empty() && pl.pic != nil && pl.pic.frame != nil && pl.pic.frame.Rect.Size() == pl.late.at.Size()
		if blit {
			pl.late.dirty = true
		}
		pl.mu.Unlock()
		if took && !blit && !p.redrawn(pl.node) {
			p.noteDirty("late")
			p.frameDirty = true
		}
	}
}

// drawn notes that m's picture is drawn at r. pl.mu is locked.
func (pl *mediaPlayer) drawn(m *mediaPicture, r image.Rectangle) {
	if m != pl.pic {
		return
	}
	was := pl.late.painted
	pl.late.painted, pl.late.at, pl.late.dirty = m.frame, r, false
	if was != m.frame {
		pl.recycle(was) // which was kept until now
	}
	if pl.want != r.Size() {
		pl.want, pl.spare = r.Size(), nil
		pl.wake.Broadcast()
	}
}

// recycle has m drawn over, unless the window still needs it. pl.mu is locked.
func (pl *mediaPlayer) recycle(m *image.NRGBA) {
	if m != nil && m != pl.late.painted && m != pl.late.pinned && len(pl.spare) < 3 && (pl.want == image.Point{} || pl.want == m.Rect.Max) {
		pl.spare = append(pl.spare, m)
	}
}
