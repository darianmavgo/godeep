package devtools

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
	"time"

	"godeep/pkg/web/content"
)

// What the page looks like as it changes: pictures for a client that shows the page itself,
// or a film (content/browser/devtools/protocol/page_handler.cc, media_recorder.cc).

func init() { Join("Page", newScreen) }

type screen struct {
	s *Session

	mu     sync.Mutex
	run    int // counts what was started; pictures of another one are too late
	on     bool
	cast   *castOptions // or
	film   *film
	seen   look
	busy   bool // a picture is on its way
	flying int  // pictures that the client hasn't said it has
	count  int
	hidden bool
	kept   func() // sends the last picture, which had to wait
}

type castOptions struct {
	Format  string `json:"format"`
	Quality *int   `json:"quality"`
	Width   int    `json:"maxWidth"`
	Height  int    `json:"maxHeight"`
	Nth     *int   `json:"everyNthFrame"`
	Most    *int   `json:"maxFramesInFlight"`
	Last    bool   `json:"sendLastFrame"`
}

type film struct {
	file          *content.ScreenFile
	stream        string
	began         time.Time
	width, height int // at most
	w, h          int // of the pictures, by the first one
	gap           time.Duration
	then          func() // of stopScreenRecording, while a picture is on its way
}

// look is all that a picture depends on.
type look struct {
	page                *content.Page
	drawn               int
	w, h, x, y, density float64
}

func newScreen(s *Session) Part {
	v := &screen{s: s}
	return Part{
		Commands: Commands{
			"startScreencast": v.start,
			"stopScreencast": func(*Call) (any, error) {
				v.stop(func() bool { return v.cast != nil })
				return nil, nil
			},
			"screencastFrameAck":   v.has,
			"startScreenRecording": v.record,
			"stopScreenRecording":  v.recorded,
			"disable": func(*Call) (any, error) {
				v.stop(func() bool { return true })
				return nil, nil
			},
		},
		Close: func() { v.stop(func() bool { return true }) },
	}
}

var errCasting = errors.New("Screencast is already active")

func (v *screen) busyWith() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.on
}

// top is the error for what isn't the page of a tab.
func (v *screen) top() error {
	if _, ok := v.s.target.(inspected); ok {
		return errors.New("Command can only be executed on top-level targets")
	}
	return nil
}

func (v *screen) start(c *Call) (any, error) {
	in := castOptions{Format: "png"}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	switch err := v.top(); {
	case v.busyWith():
		return nil, errCasting
	case err != nil:
		return nil, err
	case in.Most != nil && *in.Most <= 0:
		return nil, invalid("maxFramesInFlight must be a positive integer")
	case in.Nth != nil && *in.Nth <= 0:
		return nil, invalid("everyNthFrame must be a positive integer")
	case in.Format != "png" && in.Format != "jpeg" && in.Format != "webp":
		return nil, invalid("Invalid image format")
	case in.Quality != nil && (*in.Quality < 0 || *in.Quality > 100):
		return nil, invalid("Quality must be in range 0..100")
	}
	v.begin(c.Page, &in, nil)
	return nil, nil
}

func (v *screen) begin(p *content.Page, cast *castOptions, f *film) {
	hidden := p != nil && p.Hidden()
	v.mu.Lock()
	v.run++
	v.on, v.cast, v.film, v.seen, v.busy, v.flying, v.count, v.hidden, v.kept = true, cast, f, look{}, false, 0, 0, hidden, nil
	run := v.run
	v.mu.Unlock()
	if cast != nil {
		v.s.Event("Page.screencastVisibilityChanged", map[string]any{"visible": !hidden})
	}
	v.next(run, 0)
}

func (v *screen) stop(is func() bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.on && is() {
		v.run++
		v.on, v.cast, v.film, v.kept = false, nil, nil, nil
	}
}

// next has the page looked at after a while.
func (v *screen) next(run int, after time.Duration) {
	time.AfterFunc(after, func() {
		v.s.target.Do(func(p *content.Page) { v.look(run, p) })
	})
}

// look takes a picture of p if it isn't as it was.
func (v *screen) look(run int, p *content.Page) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.on || run != v.run {
		return
	}
	gap := time.Second / 30
	if v.film != nil {
		gap = v.film.gap
	}
	defer func() { v.next(run, gap) }()
	if p == nil || v.busy {
		return
	}
	if hidden := p.Hidden(); hidden != v.hidden {
		v.hidden = hidden
		if v.cast != nil {
			v.s.Event("Page.screencastVisibilityChanged", map[string]any{"visible": !hidden})
		}
	}
	now := look{page: p, density: p.PixelRatio()}
	waits := false
	now.drawn, waits = p.Drawn()
	if now.w, now.h, now.x, now.y = p.Viewport(); now == v.seen && !waits || v.hidden {
		return
	}
	if v.cast != nil {
		if v.count++; v.count%numberOr(v.cast.Nth, 1) != 0 || v.flying >= numberOr(v.cast.Most, 3) && !v.cast.Last {
			return
		}
	}
	v.seen, v.busy = now, true
	began := time.Now()
	most := [2]int{}
	if v.cast != nil {
		most = [2]int{v.cast.Width, v.cast.Height}
	} else {
		most = [2]int{v.film.width, v.film.height}
	}
	scale := now.density * shrinks(now.w*now.density, now.h*now.density, most[0], most[1])
	p.Picture(now.x, now.y, now.w, now.h, scale, func(img *image.NRGBA) { v.taken(run, img, now, began) })
	gap = max(gap, 4*time.Since(began)) // the page has the most of its time for itself
}

// numberOr is what p has, or n.
func numberOr(p *int, n int) int {
	if p != nil {
		return *p
	}
	return n
}

// shrinks is the scale at which a picture isn't larger than w and h, those that aren't 0.
func shrinks(pw, ph float64, w, h int) float64 {
	scale := 1.0
	if w > 0 {
		scale = min(scale, float64(w)/pw)
	}
	if h > 0 {
		scale = min(scale, float64(h)/ph)
	}
	return scale
}

// taken has a picture, on a goroutine of its own.
func (v *screen) taken(run int, img *image.NRGBA, l look, at time.Time) {
	v.mu.Lock()
	cast, f := v.cast, v.film
	if run != v.run {
		cast, f = nil, nil
	}
	v.mu.Unlock()
	switch {
	case f != nil:
		f.add(v.s, img, at)
		v.mu.Lock()
		if v.busy = false; f.then != nil {
			defer f.then()
		}
		v.mu.Unlock()
	case cast != nil:
		quality := 80
		if cast.Quality != nil {
			quality = *cast.Quality
		}
		out, err := encoded(img, cast.Format, quality, true)
		v.mu.Lock()
		defer v.mu.Unlock()
		if run != v.run {
			return
		}
		if v.busy = false; err != nil {
			return
		}
		e := map[string]any{"data": out.(map[string]any)["data"], "sessionId": run, "metadata": map[string]any{
			"pageScaleFactor": 1, "offsetTop": 0, "deviceWidth": l.w, "deviceHeight": l.h, "scrollOffsetX": l.x, "scrollOffsetY": l.y,
			"timestamp": float64(at.UnixMicro()) / 1e6, "monotonicTimestamp": Timestamp(at)}}
		v.kept = func() {
			v.flying++
			v.s.Event("Page.screencastFrame", e)
		}
		v.send()
	}
}

// send sends the picture that waits if it may; v.mu is held.
func (v *screen) send() {
	if v.on && v.cast != nil && v.kept != nil && v.flying < numberOr(v.cast.Most, 3) {
		send := v.kept
		v.kept = nil
		send()
	}
}

// has is told that the client has a picture.
func (v *screen) has(c *Call) (any, error) {
	var in struct {
		ID int `json:"sessionId"`
	}
	if err := cmp.Or(need(c, "sessionId"), c.Bind(&in)); err != nil {
		return nil, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if in.ID == v.run {
		v.flying--
		v.send()
	}
	return nil, nil
}

// The most that Chromium's encoders take (media/base/limits.h).
const (
	filmSide  = 1<<15 - 1
	filmArea  = 1<<29 - 1
	filmRate  = 1000
	filmWidth = 800
)

func (v *screen) record(c *Call) (any, error) {
	in := struct {
		Audio  bool   `json:"audio"` // Gomium records none
		Width  int    `json:"maxWidth"`
		Height int    `json:"maxHeight"`
		Rate   int    `json:"frameRate"`
		Area   string `json:"captureArea"`
	}{Width: filmWidth, Height: 600, Rate: 30, Area: "target"}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	switch err := v.top(); {
	case v.busyWith():
		return nil, errCasting
	case in.Area != "target" && in.Area != "browserWindow":
		return nil, invalid("Unknown captureArea")
	case in.Width < 2 || in.Height < 2 || in.Width > filmSide || in.Height > filmSide || in.Width*in.Height > filmArea:
		return nil, invalid("%s", fmt.Sprintf("maxWidth and maxHeight must be between 2 and %d, and their product at most %d", filmSide, filmArea))
	case in.Rate > filmRate:
		return nil, invalid("frameRate must be at most %d", filmRate)
	case in.Area == "browserWindow":
		return nil, errors.New("Recording the browser window is not allowed.")
	case err != nil:
		return nil, err
	}
	if in.Rate <= 0 {
		in.Rate = 30
	}
	f := &film{file: content.NewScreenFile(), stream: v.s.stream(nil), began: time.Now(), width: in.Width, height: in.Height, gap: time.Second / time.Duration(in.Rate)}
	v.s.files.add(f.stream, nil)
	v.begin(c.Page, nil, f)
	return map[string]any{"stream": f.stream}, nil
}

// add puts a picture in the film, in the size of the first one, whose sides are even.
func (f *film) add(s *Session, img *image.NRGBA, at time.Time) {
	if f.w == 0 {
		f.w, f.h = max(2, img.Rect.Dx()&^1), max(2, img.Rect.Dy()&^1)
	}
	if img.Rect.Dx() != f.w || img.Rect.Dy() != f.h {
		img = centred(img, f.w, f.h)
	}
	s.files.add(f.stream, f.file.Add(img, at.Sub(f.began)))
}

// centred is m in the middle of a black picture, smaller if it has to be.
func centred(m *image.NRGBA, w, h int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 3; i < len(out.Pix); i += 4 {
		out.Pix[i] = 255
	}
	mw, mh := m.Rect.Dx(), m.Rect.Dy()
	scale := min(1, float64(w+1)/float64(mw), float64(h+1)/float64(mh))
	sw, sh := min(w, int(math.Round(float64(mw)*scale))), min(h, int(math.Round(float64(mh)*scale)))
	left, top := (w-sw)/2, (h-sh)/2
	for y := range sh {
		from := m.Pix[min(mh-1, int(float64(y)/scale))*m.Stride:]
		to := out.Pix[(top+y)*out.Stride+4*left:]
		for x := range sw {
			copy(to[4*x:4*x+4], from[4*min(mw-1, int(float64(x)/scale)):])
		}
	}
	return out
}

func (v *screen) recorded(c *Call) (any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	f := v.film
	if f == nil {
		return nil, errors.New("No active screen recording")
	}
	v.run++
	v.on, v.film = false, nil
	answer := c.Later()
	end := func() {
		if f.w == 0 { // nothing was seen
			f.w = f.width &^ 1
			f.h = f.height &^ 1
			f.file.Add(centred(image.NewNRGBA(image.Rect(0, 0, 1, 1)), f.w, f.h), 0)
		}
		v.s.files.add(f.stream, f.file.End(time.Since(f.began)))
		answer(map[string]any{"stream": f.stream}, nil)
	}
	if v.busy {
		f.then = end
		return nil, nil
	}
	time.AfterFunc(0, end) // it takes a while
	return nil, nil
}
