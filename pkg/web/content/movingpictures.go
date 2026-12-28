package content

import (
	"context"
	"image"
	"image/color"
	"math"
	"sync"
	"time"
	"weak"

	"github.com/darianmavgo/puremedia/pic"
	"github.com/darianmavgo/gomium/web/css"
	skia "github.com/darianmavgo/gomium/web/raster"
)

const (
	tooShort     = 10 * time.Millisecond // a picture shown no longer than this is shown for usualTime
	usualTime    = 100 * time.Millisecond
	movingLate   = 5 * time.Minute        // after so long out of sight a picture goes on where it was
	movingRest   = 10 * time.Second       // and after this its memory is given back
	movingLook   = 100 * time.Millisecond // how often it is looked up at most who shows them
	movingAtOnce = 4                      // that are decoded
)

// movingClock says which of its pictures a moving one shows. It counts as
// Chromium's cc/trees/image_animation_controller.cc.
type movingClock struct {
	delays []time.Duration
	repeat int
	now    int           // the picture shown
	times  int           // how often the last one has been
	due    time.Duration // when the next one is
	begun  bool
}

func newMovingClock(m *pic.Moving) movingClock {
	c := movingClock{delays: make([]time.Duration, len(m.Delays)), repeat: m.Repeat}
	for i, d := range m.Delays {
		if d <= tooShort {
			d = usualTime
		}
		c.delays[i] = d
	}
	return c
}

func (c *movingClock) goesOn() bool {
	return c.repeat == pic.Forever || c.times <= c.repeat
}

func (c *movingClock) next() int { return (c.now + 1) % len(c.delays) }

// at moves c on to the moment t.
func (c *movingClock) at(t time.Duration) {
	switch {
	case !c.begun:
		c.begun, c.due = true, t+c.delays[0]
		return
	case t < c.due || !c.goesOn():
		return
	case t-c.due > movingLate:
		c.due = t + c.delays[c.now]
		return
	}
	for c.due <= t && c.goesOn() {
		n := c.next()
		if n == 0 && c.times == 1 && c.due+c.delays[0] <= t {
			// It took longer to load or was out of sight the first time.
			c.now, c.times, c.due = 0, 0, t+c.delays[0]
			return
		}
		c.now = n
		c.due += c.delays[n]
		if n == len(c.delays)-1 && c.times < math.MaxInt32 {
			c.times++
		}
	}
}

// movingPicture is a moving picture in a page. All that show the same one have
// it together, so they show the same.
type movingPicture struct {
	of    *skia.Moving
	clock movingClock
	shown *image.NRGBA // nil: the first one
	is    int          // the picture in shown
	spare *image.NRGBA
	last  time.Duration // when it was in sight
	seen  bool          // it has been

	mu    sync.Mutex // guards what is below
	busy  bool       // the next one is being decoded, with all of these
	maker *pic.Player
	made  *image.NRGBA
	which int // the picture in made
}

func (m *movingPicture) Bounds() image.Rectangle { return m.of.Bounds() }
func (m *movingPicture) ColorModel() color.Model { return color.NRGBAModel }
func (m *movingPicture) At(x, y int) color.Color { return m.Now().At(x, y) }

// Now is the picture that is shown now.
func (m *movingPicture) Now() image.Image {
	if m.shown != nil {
		return m.shown
	}
	return m.of.Image
}

// ForRect is what is drawn at r.
func (m *movingPicture) ForRect(image.Rectangle) image.Image { return m.Now() }

// Frame is what a canvas gets: always the first picture.
func (m *movingPicture) Frame() image.Image { return m.of.Image }

// movingPictures are those of a page.
type movingPictures struct {
	mu    sync.Mutex // guards of
	of    map[weak.Pointer[skia.Moving]]weak.Pointer[movingPicture]
	live  bool // a window shows them move
	slots chan struct{}

	by     map[*movingPicture][]mover // the elements that show them
	looked time.Time
	stale  bool // by may be out of date
	moved  bool // the last step showed another picture
	start  time.Time
}

// ofPage is img for this page: a moving picture gets its clock.
func (p *Page) ofPage(img image.Image) image.Image {
	src, ok := img.(*skia.Moving)
	if !ok {
		return img
	}
	s := &p.moving
	s.mu.Lock()
	defer s.mu.Unlock()
	k := weak.Make(src)
	if m := s.of[k].Value(); m != nil {
		return m
	}
	for k, m := range s.of {
		if m.Value() == nil {
			delete(s.of, k)
		}
	}
	if s.of == nil {
		s.of = map[weak.Pointer[skia.Moving]]weak.Pointer[movingPicture]{}
		s.slots = make(chan struct{}, movingAtOnce)
	}
	m := &movingPicture{of: src, clock: newMovingClock(src.Pictures)}
	s.of[k] = weak.Make(m)
	return m
}

// restartPicture begins a moving picture again: an element has it now that had
// another or none.
func (p *Page) restartPicture(img image.Image) {
	if m, ok := img.(*movingPicture); ok {
		m.clock = newMovingClock(m.of.Pictures)
	}
}

func (s *movingPictures) any() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.of) > 0
}

// lookMoving finds the elements that show moving pictures.
func (p *Page) lookMoving() {
	s := &p.moving
	s.stale, s.looked = false, time.Now()
	clear(s.by)
	if s.by == nil {
		s.by = map[*movingPicture][]mover{}
	}
	for n, img := range p.Replaced {
		if m, ok := img.(*movingPicture); ok {
			s.by[m] = append(s.by[m], mover{n: n})
		}
	}
	add := func(who mover, st *css.Style) {
		if st == nil {
			return
		}
		for _, layers := range st.Pictures() {
			for i := range layers {
				if m, ok := layers[i].Img.(*movingPicture); ok {
					s.by[m] = append(s.by[m], who)
				}
			}
		}
	}
	for n, st := range p.Styles {
		add(mover{n: n}, st)
		if st != nil {
			add(mover{n, "::before"}, st.Before)
			add(mover{n, "::after"}, st.After)
			add(mover{n, "::backdrop"}, st.Behind)
		}
	}
}

// placeOf is where who shows its picture. It is empty if it has no place.
func (p *Page) placeOf(who mover) image.Rectangle {
	if who.pseudo == "" && (who.n.Tag == "html" || who.n.Tag == "body") {
		return p.windowPart() // most often it's the background of the page
	}
	if r, ok := p.reachOf(who, true); ok {
		return r
	}
	n := who.n
	if who.pseudo != "" {
		if n = p.oldIndex().Pseudo(n, who.pseudo); n == nil {
			return image.Rectangle{}
		}
	}
	x, y, w, h, ok := p.oldIndex().NodeRect(n)
	if !ok {
		return image.Rectangle{}
	}
	lim := func(v float64) int { return int(min(1<<24, max(-1<<24, v))) }
	return image.Rect(lim(math.Floor(x))-1, lim(math.Floor(y))-1, lim(math.Ceil(x+w))+1, lim(math.Ceil(y+h))+1)
}

// veiled reports whether who can't be seen where it is.
func (p *Page) veiled(who mover) bool {
	if st := p.Styles[who.n].Part(who.pseudo); st == nil || st.Visibility == "hidden" || st.Visibility == "collapse" {
		return true
	}
	for up := who.n; up != nil; up = up.Up() {
		if st := p.Styles[up]; st != nil && st.Opacity <= 0 {
			return true
		}
	}
	return false
}

// stepMoving moves on the moving pictures that are in sight, and has only
// their places painted again. It returns how long there is nothing to do; 0 is
// no end.
func (p *Page) stepMoving() (wait time.Duration) {
	s := &p.moving
	if !s.live || p.hidden || !s.any() {
		return 0
	}
	s.moved = false
	if p.lastBox == nil || p.stylesDirty || p.boxDirty && p.Runtime != nil {
		s.stale = true
		return movingLook // the layout comes first
	}
	if since := time.Since(s.looked); s.stale && since >= movingLook {
		p.lookMoving()
	} else if s.stale {
		wait = movingLook - since
	}
	if s.start.IsZero() {
		s.start = time.Now()
	}
	now, view := time.Since(s.start), p.windowPart()
	for m, by := range s.by {
		var places []image.Rectangle
		for _, who := range by {
			if r := p.placeOf(who).Intersect(view); !r.Empty() && !p.veiled(who) {
				places = append(places, r)
			}
		}
		if len(places) == 0 {
			m.rest(now)
			continue
		}
		m.last, m.seen = now, true
		m.clock.at(now)
		if m.take() {
			s.moved = true
			for _, r := range places {
				if p.motions.shown {
					p.motions.moved(r)
				} else {
					p.frameDirty = true
				}
			}
		}
		if m.is != m.clock.now || m.shown == nil && m.clock.now != 0 {
			p.makeMoving(m, m.clock.now)
			wait = minWait(wait, 4*time.Millisecond)
			continue
		}
		if m.clock.goesOn() {
			p.makeMoving(m, m.clock.next())
			wait = minWait(wait, max(time.Millisecond, m.clock.due-now))
		} else {
			m.rest(now)
		}
	}
	return wait
}

// take shows the picture that has been made, if it is due or late.
func (m *movingPicture) take() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy || m.made == nil || m.which == m.is {
		return false
	}
	if m.which != m.clock.now && m.is == m.clock.now {
		return false // it was made ahead
	}
	m.spare, m.shown, m.is, m.made = m.shown, m.made, m.which, nil
	return true
}

// rest gives back the memory of a picture that hasn't moved for a while.
func (m *movingPicture) rest(now time.Duration) {
	if !m.seen || now-m.last < movingRest && m.clock.goesOn() {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.busy && (m.clock.goesOn() || m.is == m.clock.now) {
		m.maker, m.made, m.spare = nil, nil, nil
	}
}

// makeMoving decodes picture i of m, if none is being decoded.
func (p *Page) makeMoving(m *movingPicture, i int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy || m.made != nil && m.which == i {
		return
	}
	select {
	case p.moving.slots <- struct{}{}:
	default:
		return
	}
	m.busy = true
	if m.maker == nil {
		m.maker = m.of.Pictures.Player()
	}
	into, slots := m.made, p.moving.slots
	if into == nil {
		into, m.spare = m.spare, nil
	}
	maker := m.maker
	p.spawn(func(context.Context) {
		var img *image.NRGBA
		defer func() {
			<-slots
			m.mu.Lock()
			m.made, m.which, m.busy = img, i, false
			m.mu.Unlock()
		}()
		img = m.of.Frame(maker, i, into)
	})
}
