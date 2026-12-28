package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/avd"
	"godeep/drivers/apple/macaudio"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"github.com/darianmavgo/puremedia/aac"
	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/prores"
	"github.com/darianmavgo/puremedia/webm"
	"github.com/darianmavgo/puremedia/yuv"
)

// Video in the player: MP4, MOV, WebM and MKV files. H.264, H.265 and VP9
// need a hardware decoder (drivers/apple/avd); ProRes is decoded in Go and
// plays everywhere. The sound sets the pace, or the clock when there is none.

// pictureDecoder decodes one stream. Its pictures go to the show function
// it was made with and carry the time they were decoded for.
type pictureDecoder interface {
	DecodeAt(ctx context.Context, b []byte, at time.Duration) error
	Flush(ctx context.Context) error
	Close()
}

// videoEngine is a hardware decoder.
type videoEngine interface {
	NewDecoder(show func(*yuv.Image) error) *avd.Decoder
	NewHEVCDecoder(show func(*yuv.Image) error) *avd.Decoder
	NewVP9Decoder(show func(*yuv.Image) error) *avd.Decoder
}

// proresDecoder decodes in software.
type proresDecoder struct{ show func(*yuv.Image) error }

func (d proresDecoder) Flush(context.Context) error { return nil }
func (d proresDecoder) Close()                      {}
func (d proresDecoder) DecodeAt(_ context.Context, b []byte, at time.Duration) error {
	p, err := prores.Decode(b)
	if err != nil {
		return err
	}
	im := &yuv.Image{Width: p.Width, Height: p.Height, Depth: 8, Stride: (p.Width + 1) &^ 1, Matrix: p.Matrix, At: at}
	im.Y, im.CbCr = make([]byte, im.Stride*p.Height), make([]byte, im.Stride*((p.Height+1)/2))
	for y := 0; y < p.Height; y++ {
		row := im.Y[y*im.Stride:]
		for x, v := range p.Y[y*p.Width : (y+1)*p.Width] {
			row[x] = uint8(v >> 2)
		}
	}
	step := 1
	if p.ChromaWidth == p.Width && p.Is444 {
		step = 2
	}
	for y := 0; y < (p.Height+1)/2; y++ {
		row, at := im.CbCr[y*im.Stride:(y+1)*im.Stride], 2*y*p.ChromaWidth
		for x := 0; 2*x+1 < len(row) && x*step < p.ChromaWidth; x++ {
			row[2*x], row[2*x+1] = uint8(p.Cb[at+x*step]>>2), uint8(p.Cr[at+x*step]>>2)
		}
	}
	return d.show(im)
}

// movie is an open video file. The player's goroutine plays it; its
// view's goroutine has the window.
type movie struct {
	name  string
	file  readerAt
	index *mp4.File
	video *mp4.Track
	sound *mp4.Track // nil: silent
	note  string     // why there is no sound though the file has some

	pos  atomic.Int64 // where play goes on, in ns
	want atomic.Int64 // where the user wants to be, plus 1; 0: nowhere else
	view *movieView
	run  func(func(context.Context)) bool // starts a goroutine of the process

	scale float32 // the screen's pixels a point
	full  func(ctx context.Context)

	stats movieStats
}

// movieStats is what the last play did.
type movieStats struct {
	shown, dropped int
	late, worst    time.Duration // behind its time when drawing began: all together, and at most
	drawing        time.Duration
	bySound        bool // the sound set the pace
	soundErr       error
}

type readerAt interface {
	io.ReaderAt
	io.Closer
}

// seekReader makes a ReaderAt of a file that can only seek.
type seekReader struct {
	mu sync.Mutex
	io.ReadSeekCloser
}

func (r *seekReader) ReadAt(b []byte, at int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.Seek(at, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.ReadSeekCloser, b)
}

func openIndex(ctx context.Context, env Env, name string) (readerAt, *mp4.File, error) {
	vol, rel, err := openPath(ctx, env, name)
	if err != nil {
		return nil, nil, err
	}
	f, err := vol.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	r, ok := f.(readerAt)
	if !ok {
		s, ok := f.(io.ReadSeekCloser)
		if !ok {
			f.Close()
			return nil, nil, fmt.Errorf("%s: its volume can't seek", name)
		}
		r = &seekReader{ReadSeekCloser: s}
	}
	m, err := openMediaIndex(r, st.Size(), name)
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	return r, m, nil
}

// openMediaIndex dispatches to the WebM/Matroska EBML demuxer when the file
// starts with the EBML magic (0x1A 0x45 0xDF 0xA3) or has a .webm/.mkv
// extension, and to the MP4/MOV demuxer otherwise.
func openMediaIndex(r io.ReaderAt, size int64, name string) (*mp4.File, error) {
	var magic [4]byte
	n, _ := r.ReadAt(magic[:], 0)
	ext := strings.ToLower(path.Ext(name))
	if webm.IsEBML(magic[:n]) || ext == ".webm" || ext == ".mkv" {
		return webm.Open(r, size)
	}
	return mp4.Open(r, size)
}

// soundTrack is the file's first track of AAC, and why there is none.
func soundTrack(m *mp4.File) (*mp4.Track, string) {
	note := ""
	for _, t := range m.Tracks {
		if t.Kind != "soun" || len(t.Samples) == 0 {
			continue
		}
		if t.Codec != "mp4a" {
			note = t.Codec + " sound isn't supported"
			continue
		}
		if _, err := aac.NewDecoder(t.Config); err != nil {
			note = err.Error()
			continue
		}
		return t, ""
	}
	return nil, note
}

func openMovie(ctx context.Context, env Env, name string) (*movie, error) {
	r, index, err := openIndex(ctx, env, name)
	if err != nil {
		return nil, err
	}
	return newMovie(env, name, r, index)
}

// newMovie takes over r.
func newMovie(env Env, name string, r readerAt, index *mp4.File) (*movie, error) {
	m := &movie{name: name, file: r, index: index}
	for _, t := range index.Tracks {
		if t.Kind == "vide" && len(t.Samples) > 0 {
			m.video = t
			break
		}
	}
	if m.video == nil {
		r.Close()
		return nil, fmt.Errorf("%s: no video in it", name)
	}
	if d, _, err := m.decoder(env, nil); err != nil {
		r.Close()
		return nil, fmt.Errorf("%s: %w", name, err)
	} else {
		d.Close()
	}
	m.sound, m.note = soundTrack(index)
	return m, nil
}

func (m *movie) Close() {
	if m.view != nil {
		m.view.close()
	}
	m.file.Close()
}

// findVideoEngine returns the hardware decoder, or nil.
func findVideoEngine(env Env) videoEngine {
	if env.Dev == nil {
		return nil
	}
	for _, s := range env.Dev.List() {
		if e, ok := s.Service.(videoEngine); ok {
			return e
		}
	}
	return nil
}

// decoder opens a decoder for the video track. prepare makes what it
// decodes of a sample; first is true for the first one.
func (m *movie) decoder(env Env, show func(*yuv.Image) error) (d pictureDecoder, prepare func(b []byte, first bool) ([]byte, error), err error) {
	same := func(b []byte, _ bool) ([]byte, error) { return b, nil }
	switch m.video.Codec {
	case "apco", "apcs", "apcn", "apch", "ap4h", "ap4x":
		return proresDecoder{show}, same, nil
	case "avc1", "avc3", "hvc1", "hev1", "vp09":
	default:
		return nil, nil, fmt.Errorf("%s video isn't supported", m.video.Codec)
	}
	engine := findVideoEngine(env)
	if engine == nil {
		return nil, nil, fmt.Errorf("%s video needs a hardware decoder, which this machine has no driver for", m.video.Codec)
	}
	if m.video.Codec == "vp09" {
		return engine.NewVP9Decoder(show), same, nil
	}
	sets, lengths, err := m.video.AnnexB()
	if err != nil {
		return nil, nil, err
	}
	prepare = func(b []byte, first bool) ([]byte, error) {
		var out []byte
		if first {
			out = append(out, sets...)
		}
		return mp4.StartCodes(out, b, lengths)
	}
	if strings.HasPrefix(m.video.Codec, "h") {
		return engine.NewHEVCDecoder(show), prepare, nil
	}
	return engine.NewDecoder(show), prepare, nil
}

// soundFrom returns the sound from a time on, at the speakers' rate. pulled
// is told the time of each sample before it is given out.
func soundFrom(r io.ReaderAt, t *mp4.Track, at time.Duration, pulled func(time.Duration)) (func() (float64, float64, bool), error) {
	d, err := aac.NewDecoder(t.Config)
	if err != nil {
		return nil, err
	}
	i := t.Seek(at)
	if i > 0 {
		i-- // a frame completes the one before it
	}
	var left, right []float32
	var buf []byte
	var start time.Duration // of left[0]
	fill := func() bool {
		for i < len(t.Samples) {
			b, err := t.Read(r, i, buf)
			if err != nil {
				return false
			}
			buf, start = b, t.Samples[i].Show
			i++
			out, err := d.Decode(b)
			if err != nil || len(out) == 0 { // a damaged frame is silence
				out = [][]float32{make([]float32, d.Samples())}
			}
			left, right = aac.Stereo(out)
			return true
		}
		return false
	}
	if !fill() {
		return func() (float64, float64, bool) { return 0, 0, false }, nil
	}
	rate := float64(d.Rate)
	place := max(0, (at-start).Seconds()*rate) // in left, fractional
	step := rate / macaudio.SampleRate
	behind := 0.0 // interpolated between the sample at place and the one before
	if step == 1 {
		place = math.Round(place)
	} else {
		place, behind = place+1, 1
	}
	var lastL, lastR float32 // the sample before left[0]
	return func() (float64, float64, bool) {
		for place >= float64(len(left)) {
			place -= float64(len(left))
			if n := len(left); n > 0 {
				lastL, lastR = left[n-1], right[n-1]
			}
			if !fill() {
				return 0, 0, false
			}
			if now := float64(d.Rate); now != rate { // the first frame to show that it is HE-AAC
				place *= now / rate
				rate, step = now, now/macaudio.SampleRate
			}
		}
		n := int(place)
		f := float32(place - float64(n))
		beforeL, beforeR := lastL, lastR
		if n > 0 {
			beforeL, beforeR = left[n-1], right[n-1]
		}
		if pulled != nil {
			pulled(start + time.Duration((place-behind)/rate*1e9))
		}
		place += step
		if step == 1 {
			return float64(left[n]), float64(right[n]), true
		}
		return float64(beforeL + (left[n]-beforeL)*f), float64(beforeR + (right[n]-beforeR)*f), true
	}, nil
}

// movieClock tells where in the film we are.
type movieClock struct {
	mu      sync.Mutex
	from    time.Duration // the film's time
	since   time.Time     // at this moment
	running bool
	bySound bool
	last    time.Time // when sound was last asked for
	asked   time.Time // and first
}

func (c *movieClock) now() (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.running {
		// A sound card that takes its samples but never shows its pace.
		if !c.asked.IsZero() && time.Since(c.asked) > time.Second {
			c.since, c.running = time.Now(), true
		}
		return c.from, c.running
	}
	return c.from + time.Since(c.since), true
}

// start runs the clock without sound.
func (c *movieClock) start() {
	c.mu.Lock()
	if !c.running {
		c.since, c.running = time.Now(), true
	}
	c.mu.Unlock()
}

// soundAhead is how much of what the speakers were given is still to be
// played when they ask for more: all periods of the ring but the one they
// want.
const soundAhead = macaudio.Delay

// pulled is called for every sample, with its time in the film. The card
// asks for a period at once, as soon as one was played.
func (c *movieClock) pulled(at time.Duration) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	burst := now.Sub(c.last) > 5*time.Millisecond
	c.last = now
	if c.asked.IsZero() {
		c.asked = now
		return
	}
	if !burst {
		return
	}
	playing := at - soundAhead
	if !c.running {
		if playing >= c.from {
			c.from, c.since, c.running, c.bySound = playing, now, true, true
		}
		return
	}
	off := playing - (c.from + now.Sub(c.since))
	if c.bySound = true; off > -100*time.Millisecond && off < 100*time.Millisecond {
		off /= 16 // the moment of asking jitters
	}
	c.from += off
}

// play plays from m.pos until the end or until ctx ends, and leaves in
// m.pos where it stopped. speakers plays sound; nil: there are none.
func (m *movie) play(ctx context.Context, env Env, speakers func(ctx context.Context, next func() (float64, float64, bool)) error) error {
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	from := time.Duration(m.pos.Load())
	clock := &movieClock{from: from}
	m.stats = movieStats{}

	var sounding chan error
	if m.sound != nil && speakers != nil {
		next, err := soundFrom(m.file, m.sound, from, clock.pulled)
		if err != nil {
			return err
		}
		ch := make(chan error, 1)
		if m.run(func(context.Context) {
			err := speakers(ctx, next)
			clock.start() // in case it never got going
			ch <- err
		}) {
			sounding = ch
		}
	}
	if sounding == nil {
		clock.start()
	}

	frames, decoded := make(chan *yuv.Image, 3), make(chan error, 1)
	if !m.run(func(context.Context) {
		err := m.decode(ctx, env, from, frames)
		close(frames)
		decoded <- err
	}) {
		return errors.New("the player is stopping")
	}
	err := m.pace(ctx, clock, frames)
	if err != nil {
		cancel()
	}
	for range frames { // the decoder may be waiting to send
	}
	if e := <-decoded; err == nil {
		err = e
	}
	if sounding != nil {
		if m.stats.soundErr = <-sounding; m.stats.soundErr != nil && ctx.Err() == nil && env.Log != nil {
			fmt.Fprintf(recorder{env.Log}, "player: %s plays without sound: %v\n", path.Base(m.name), m.stats.soundErr)
		}
	}
	clock.mu.Lock()
	m.stats.bySound = clock.bySound
	clock.mu.Unlock()
	if at, _ := clock.now(); parent.Err() != nil {
		m.pos.Store(int64(min(at, m.index.Duration)))
		return parent.Err()
	}
	m.pos.Store(0)
	return err
}

// settle goes where the user wants to be.
func (m *movie) settle() {
	if v := m.want.Swap(0); v > 0 {
		m.pos.Store(min(max(v-1, 0), int64(m.index.Duration)))
	}
}

// seek asks for a place.
func (m *movie) seek(to time.Duration) {
	m.want.Store(int64(min(max(to, 0), m.index.Duration)) + 1)
}

// now is where the film is, as far as the user knows.
func (m *movie) now() time.Duration {
	if v := m.want.Load(); v > 0 {
		return time.Duration(v - 1)
	}
	if m.view != nil {
		return time.Duration(m.view.at.Load())
	}
	return time.Duration(m.pos.Load())
}

// still shows the picture at m.pos, for a film that is paused.
func (m *movie) still(ctx context.Context, env Env) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	from := time.Duration(m.pos.Load())
	if n := len(m.video.Samples); n > 0 { // at the end: the last picture
		from = min(from, m.video.Samples[n-1].Show)
	}
	frames, decoded := make(chan *yuv.Image, 1), make(chan error, 1)
	if !m.run(func(context.Context) {
		err := m.decode(ctx, env, from-time.Second/60, frames)
		close(frames)
		decoded <- err
	}) {
		return errors.New("the player is stopping")
	}
	im := <-frames
	var err error
	if im != nil {
		_, err = m.view.show(ctx, im)
	}
	cancel()
	for range frames {
	}
	if e := <-decoded; im == nil && err == nil {
		err = e
	}
	return err
}

// decode sends the pictures from a time on.
func (m *movie) decode(ctx context.Context, env Env, from time.Duration, frames chan<- *yuv.Image) error {
	d, prepare, err := m.decoder(env, func(im *yuv.Image) error {
		if im.At < from-5*time.Millisecond {
			return nil // only needed for the ones after it
		}
		select {
		case frames <- im:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil {
		return err
	}
	defer d.Close()
	var buf []byte
	first := m.video.Seek(from)
	for i := first; i < len(m.video.Samples); i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if buf, err = m.video.Read(m.file, i, buf); err != nil {
			return err
		}
		b, err := prepare(buf, i == first)
		if err != nil {
			return err
		}
		if err := d.DecodeAt(ctx, b, m.video.Samples[i].Show); err != nil {
			return err
		}
	}
	return d.Flush(ctx)
}

// pace shows each picture at its time, and leaves out those whose
// successor is due already.
func (m *movie) pace(ctx context.Context, clock *movieClock, frames <-chan *yuv.Image) error {
	var next *yuv.Image
	for {
		im := next
		next = nil
		if im == nil {
			var ok bool
			select {
			case im, ok = <-frames:
				if !ok {
					return nil
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		for {
			now, running := clock.now()
			wait := im.At - now
			if !running {
				if m.stats.shown == 0 {
					break // something to look at
				}
				wait = 2 * time.Millisecond
			}
			if wait <= 0 {
				break
			}
			select {
			case <-time.After(min(wait, 50*time.Millisecond)): // the clock may be set
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		now, _ := clock.now()
		if now > im.At {
			select {
			case next = <-frames:
				if next != nil && next.At <= now {
					m.stats.dropped++
					continue
				}
			default:
			}
		}
		late := max(0, now-im.At)
		m.stats.late += late
		m.stats.worst = max(m.stats.worst, late)
		m.stats.shown++
		took, err := m.view.show(ctx, im)
		if err != nil {
			return err
		}
		m.stats.drawing += took
	}
}

// movieView is where a film is shown: a window of the desktop, or the
// whole screen.
type movieView struct {
	surface  gpu.Surface
	window   movieWindow // nil on a bare screen
	rotation int
	title    string
	length   time.Duration
	press    func(op string)           // what the user wants: toggle, stop, back, forward, ...
	full     func(ctx context.Context) // makes the window full screen, or not again; nil: it can't
	states   chan filmState            // what the controls show from now on
	at       atomic.Int64              // the time of the picture shown
	cancel   context.CancelFunc
	frames   chan *yuv.Image
	drawn    chan time.Duration
	gone     chan struct{}

	// The view's goroutine's.
	table   yuv.Table
	last    *yuv.Image
	area    image.Rectangle // last's, in the surface
	ui      filmControls
	second  int
	convert time.Duration // all pictures'
}

// movieWindow is what a view needs of wm.Window.
type movieWindow interface {
	gpu.Surface
	Events() <-chan input.Event
	CloseRequests() <-chan struct{}
	Resizes() <-chan image.Point
	Resize(ctx context.Context, w, h int) error
	SetTitle(ctx context.Context, title string) error
}

// openView shows the film on s until the view is closed. ctx and cancel are
// the surface's.
func (m *movie) openView(ctx context.Context, cancel context.CancelFunc, s gpu.Surface, press func(string)) error {
	v := &movieView{surface: s, rotation: m.video.Rotation, title: path.Base(m.name), length: m.index.Duration, press: press,
		cancel: cancel, states: make(chan filmState, 1), frames: make(chan *yuv.Image), drawn: make(chan time.Duration), gone: make(chan struct{}), second: -1}
	v.window, _ = s.(movieWindow)
	v.ui.length, v.ui.volume, v.ui.scale, v.full = m.index.Duration, 100, m.scale, m.full
	v.ui.window = v.window != nil && m.full != nil
	if !m.run(func(context.Context) { defer close(v.gone); v.loop(ctx) }) {
		cancel()
		return errors.New("the player is stopping")
	}
	m.view = v
	return nil
}

func (v *movieView) close() {
	v.cancel()
	<-v.gone
}

// show draws a picture and says how long that took.
func (v *movieView) show(ctx context.Context, im *yuv.Image) (time.Duration, error) {
	select {
	case v.frames <- im:
	case <-v.gone:
		return 0, errors.New("the window is closed")
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	select {
	case d := <-v.drawn:
		return d, nil
	case <-v.gone:
		return 0, errors.New("the window is closed")
	}
}

func (v *movieView) loop(ctx context.Context) {
	var events <-chan input.Event
	var closing <-chan struct{}
	var sizes <-chan image.Point
	if v.window != nil {
		events, closing, sizes = v.window.Events(), v.window.CloseRequests(), v.window.Resizes()
	}
	// Frames bring the controls along; while there are none a clock does
	// for what moves.
	tick := time.NewTicker(time.Second / 60)
	defer tick.Stop()
	fresh, up := time.Time{}, false
	for {
		changed := false
		select {
		case <-ctx.Done():
			return
		case im := <-v.frames:
			t0 := time.Now()
			fresh, v.last = t0, im
			v.at.Store(int64(im.At))
			v.ui.pos = im.At
			v.draw(ctx)
			v.clock(ctx)
			select {
			case v.drawn <- time.Since(t0):
			case <-ctx.Done():
				return
			}
		case st := <-v.states:
			st.full, st.window, st.pos, st.length = v.ui.full, v.ui.window, v.ui.pos, v.ui.length
			v.ui.set(st, time.Now())
			changed = true
		case p := <-sizes:
			if v.window.Resize(ctx, p.X, p.Y) == nil {
				v.area = image.Rectangle{}
				v.draw(ctx)
			}
		case <-closing:
			v.press("stop")
		case e := <-events:
			switch op := v.ui.event(e, time.Now()); op {
			case "":
			case "escape":
				if !v.ui.full {
					v.press("stop")
					break
				}
				v.toggleFull(ctx)
			case "full":
				v.toggleFull(ctx)
			default:
				v.press(op)
			}
			changed = e.Kind == input.Absolute || e.Kind == input.Button
		case now := <-tick.C:
			changed = v.ui.lively(now) || v.ui.visible(now) != up
		}
		// A film that plays draws them with its next picture.
		if now := time.Now(); changed && now.Sub(fresh) > 100*time.Millisecond {
			v.draw(ctx)
		}
		up = v.ui.visible(time.Now())
	}
}

func (v *movieView) toggleFull(ctx context.Context) {
	if v.ui.window {
		v.full(ctx)
		v.ui.full = !v.ui.full
	}
}

// tell gives the view's controls a new state; only the latest counts.
func (v *movieView) tell(s filmState) {
	select {
	case <-v.states:
	default:
	}
	select {
	case v.states <- s:
	default:
	}
}

// movieKey is what a key does in a film's window: YouTube's keys, and q to
// close it.
func movieKey(e input.Event) string {
	if e.Kind != input.KeyDown && e.Kind != input.KeyRepeat || e.Mods&^(input.ModLShift|input.ModRShift) != 0 {
		return ""
	}
	name := input.KeyName(byte(e.Code))
	if e.Mods != 0 {
		return map[string]string{"n": "next", "p": "prev"}[name]
	}
	if len(name) == 1 && name[0] >= '0' && name[0] <= '9' {
		return "tenth:" + name
	}
	return map[string]string{"space": "toggle", "k": "toggle", "j": "back", "l": "forward", "left": "by:-5s", "right": "by:5s",
		"up": "vol:+5", "down": "vol:-5", "m": "mute", "f": "full", "home": "tenth:0", "end": "tenth:10", "q": "stop", "esc": "escape"}[name]
}

// clock puts the time in the window's title, once a second.
func (v *movieView) clock(ctx context.Context) {
	if v.window == nil || int(v.last.At/time.Second) == v.second {
		return
	}
	v.second = int(v.last.At / time.Second)
	v.window.SetTitle(ctx, fmt.Sprintf("%s · %s / %s", v.title, filmTime(v.last.At), filmTime(v.length)))
}

func filmTime(d time.Duration) string {
	s := int(d / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// draw puts the last picture on the surface.
func (v *movieView) draw(ctx context.Context) {
	b := v.surface.Bounds()
	pix, stride := v.surface.Pix(), v.surface.Stride()
	area := image.Rectangle{}
	if v.last != nil {
		area = yuv.Fit(v.last.Size(v.rotation), b)
	}
	damage := area
	if area != v.area || v.last == nil {
		for y := b.Min.Y; y < b.Max.Y; y++ { // black around it
			row := pix[y*stride+4*b.Min.X : y*stride+4*b.Max.X]
			for i := 0; i < len(row); i += 4 {
				row[i], row[i+1], row[i+2], row[i+3] = 0, 0, 0, 255
			}
		}
		v.area, damage = area, b
	}
	if v.last != nil {
		t0 := time.Now()
		v.table.For(v.last)
		// Small strips, so that a slow core holds up nothing.
		n := max(1, area.Dy()/16)
		gpu.ParallelStrips(n, func(_, i int) {
			v.table.Draw(pix, stride, area, v.last, v.rotation, i*area.Dy()/n, (i+1)*area.Dy()/n)
		})
		v.convert += time.Since(t0)
	}
	// Over the picture, so its next one takes them away.
	v.ui.area = area
	v.ui.draw(v.surface, time.Now())
	v.surface.Present(ctx, damage)
}

// videoWindowSize picks a comfortable cinema window size for a video on
// HiDPI/Retina displays while preserving its exact aspect ratio.
func videoWindowSize(size image.Point, scale float32) image.Point {
	if size.X <= 0 || size.Y <= 0 {
		return size
	}
	s := float64(max(scale, 1))
	w, h := float64(size.X), float64(size.Y)
	// On Retina (scale=2), scale up smaller videos (320x240, 1280x720) so they
	// don't appear tiny on a 3456x2160 display.
	minW := 960.0 * s
	maxW := 1360.0 * s
	maxH := 820.0 * s
	if w < minW {
		factor := minW / w
		w *= factor
		h *= factor
	}
	if w > maxW {
		factor := maxW / w
		w *= factor
		h *= factor
	}
	if h > maxH {
		factor := maxH / h
		w *= factor
		h *= factor
	}
	return image.Pt(max(int(w+0.5), 1), max(int(h+0.5), 1))
}

// openSurface opens a window for a film w x h, or takes the screen if there
// is no desktop.
func openSurface(ctx context.Context, env Env, open func(ctx context.Context, title string, w, h int) (gpu.Surface, error), title string, size image.Point) (gpu.Surface, error) {
	if open != nil {
		return open(ctx, title, size.X, size.Y)
	}
	d, _, err := findDisplay(env)
	if err != nil {
		return nil, err
	}
	screen := d.Size()
	s, err := d.NewSurface(ctx, screen.X, screen.Y)
	if err != nil {
		return nil, err
	}
	return s, d.Show(ctx, s)
}
