package content

import (
	"bytes"
	"encoding/binary"
	"image"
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
	at      image.Rectangle // where that is, in pixels of the document
	frame   *image.NRGBA    // the newest the window has taken, if the page hasn't got it yet
	gen     int             // mediaPlayer.gen then
}

// LateVideo is a video that goes on while the page's scripts run.
type LateVideo struct {
	pl   *mediaPlayer
	gen  int
	seen image.Rectangle // the part of the document that img is
	runs [][]int32       // for each row of seen, from where to where the video is seen, from the video's left
	img  *image.NRGBA
	not  bool // the video isn't where it should be
}

// LateVideos are the page's videos that play. It is called before the page's
// tasks run, and Next from the window while they do.
func (p *Page) LateVideos() (out []*LateVideo) {
	if p == nil || p.mediaEls == nil {
		return nil
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		if pl.running && pl.pic != nil && pl.late.painted != nil && pl.late.painted == pl.pic.frame {
			out = append(out, &LateVideo{pl: pl, gen: pl.gen})
		}
		pl.mu.Unlock()
	}
	return out
}

// Next is the page's picture where the video is, with the video's for now, and
// where in the document that is. under is what the window has of the page. img
// is nil as long as that has the right picture. on: there will be others.
func (v *LateVideo) Next(under *image.NRGBA) (img *image.NRGBA, at image.Rectangle, changed, on bool) {
	pl := v.pl
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if v.not || pl.closed || !pl.running || pl.gen != v.gen {
		return v.img, v.seen, false, false
	}
	now := pl.now()
	if len(pl.frames) == 0 || pl.frames[0].at > now {
		return v.img, v.seen, false, true
	}
	if v.img == nil && !v.find(under) {
		v.not = true
		return nil, v.seen, false, false
	}
	n := 1
	for n < len(pl.frames) && pl.frames[n].at <= now {
		pl.dropped++
		pl.recycle(pl.frames[n-1].img)
		n++
	}
	f := pl.frames[n-1]
	pl.frames = append(pl.frames[:0], pl.frames[n:]...)
	pl.wake.Broadcast()
	if f.img.Rect.Size() != pl.late.at.Size() || f.size != pl.pic.size { // the page must see to that
		pl.dropped++
		pl.recycle(f.img)
		return v.img, v.seen, false, true
	}
	pl.recycle(pl.late.frame)
	pl.late.frame, pl.late.gen = f.img, pl.gen
	pl.shown++
	pl.notes.picture(true)
	for i, runs := range v.runs {
		from := f.img.Pix[(v.seen.Min.Y+i-pl.late.at.Min.Y)*f.img.Stride:]
		to := v.img.Pix[i*v.img.Stride:]
		off := int32(v.seen.Min.X - pl.late.at.Min.X)
		for ; len(runs) > 1; runs = runs[2:] {
			copy(to[4*(runs[0]-off):4*(runs[1]-off)], from[4*runs[0]:4*runs[1]])
		}
	}
	return v.img, v.seen, true, true
}

// find finds where under shows the picture that was painted last. It reports
// false if that is less than half of it.
func (v *LateVideo) find(under *image.NRGBA) bool {
	was, at := v.pl.late.painted, v.pl.late.at
	v.seen = at.Intersect(under.Rect)
	if was == nil || was.Rect.Size() != at.Size() || v.seen.Empty() {
		return false
	}
	w := v.seen.Dx()
	want := v.seen.Size()
	var img *image.NRGBA
	for i, s := range v.pl.spare {
		if s.Rect.Size() == want {
			img = s
			v.pl.spare = append(v.pl.spare[:i], v.pl.spare[i+1:]...)
			break
		}
	}
	if img == nil {
		img = image.NewNRGBA(image.Rectangle{Max: want})
	}
	v.runs = make([][]int32, v.seen.Dy())
	x0, found := int32(v.seen.Min.X-at.Min.X), 0
	for i := range v.runs {
		a := was.Pix[was.PixOffset(int(x0), v.seen.Min.Y-at.Min.Y+i):][:4*w]
		b := under.Pix[under.PixOffset(v.seen.Min.X, v.seen.Min.Y+i):][:4*w]
		copy(img.Pix[i*img.Stride:], b)
		if bytes.Equal(a, b) {
			v.runs[i] = []int32{x0, x0 + int32(w)}
			found += w
			continue
		}
		in := false
		start := 0
		for x := 0; x < w; x++ {
			same := binary.LittleEndian.Uint32(a[4*x:]) == binary.LittleEndian.Uint32(b[4*x:])
			if same && !in {
				start, in = x, true
			} else if !same && in {
				// Ignore tiny isolated matches (e.g. dark pixels inside
				// translucent UI controls) and keep a 1px margin around
				// overlays so controls over video don't flicker.
				lo, hi := start+1, x-1
				if hi-lo >= 8 {
					v.runs[i] = append(v.runs[i], x0+int32(lo), x0+int32(hi))
					found += hi - lo
				}
				in = false
			}
		}
		if in {
			lo, hi := start+1, w
			if start == 0 {
				lo = 0
			}
			if hi-lo >= 8 {
				v.runs[i] = append(v.runs[i], x0+int32(lo), x0+int32(hi))
				found += hi - lo
			}
		}
	}
	if found < w*v.seen.Dy()/2 {
		v.pl.recycle(img)
		return false
	}
	v.img = img
	return true
}

// Release returns the temporary compositing buffer to the player's spare pool
// once the window has the page back, avoiding multi-megabyte per-tick GC churn.
func (v *LateVideo) Release() {
	if v == nil || v.pl == nil {
		return
	}
	v.pl.mu.Lock()
	img := v.img
	v.img = nil
	v.pl.recycle(img)
	v.pl.mu.Unlock()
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
		pl.mu.Unlock()
		if took && !p.redrawn(pl.node) {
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
	pl.late.painted, pl.late.at = m.frame, r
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
	if m != nil && m != pl.late.painted && len(pl.spare) < framesAhead+2 && (pl.want == image.Point{} || pl.want == m.Rect.Max) {
		pl.spare = append(pl.spare, m)
	}
}
