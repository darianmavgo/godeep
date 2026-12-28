package sh

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/ave"
	"godeep/drivers/apple/isp"
	"godeep/kernel/font"
	"godeep/kernel/gpu"
	"godeep/kernel/input"
	"godeep/kernel/proc"
	"github.com/darianmavgo/puremedia/aac"
	"github.com/darianmavgo/puremedia/denoise"
	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/yuv"
)

// Camera records films: the camera's pictures through the H.264 encoder,
// the microphone (mic's choice, level and mute) as AAC, in one MP4 the way
// YouTube asks for uploads: H.264 High, a key picture every half second, no
// edit lists, the index in front, BT.709, AAC-LC at 48 kHz. The preview is
// a mirror, the film isn't; three seconds are counted down first.

const (
	moviesDir   = "/Volumes/GODEEPDATA/Movies"
	cameraTitle = "Camera"
	filmRate    = 30 // the sensor's pictures a second
	// ave.Params.Quality: QP 28. A film whose noise is gone (pkg/denoise),
	// encoded Thrifty, came to 7 Mbit/s at 40.6 dB (33 Mbit/s without
	// Thrifty, 0.3 dB better).
	filmQuality   = 60
	soundBits     = 128000
	countdown     = 3
	longestRecord = 10 * time.Minute // it is in memory until it is written
)

const cameraUsage = `usage: camera                          the window: a preview and a red button
       camera record [SECONDS [FILE.mp4]]   count down, record (5 seconds), then play it`

func init() {
	builtins["camera"] = builtin{"camera | camera record [SECONDS [FILE.mp4]]: record the camera and the microphone, and play it back", cameraCmd}
}

// filmCamera is the camera (drivers/apple/isp).
type filmCamera interface {
	Stream(ctx context.Context, f func(isp.Frame) bool) error
}

// filmEncoder is the H.264 encoder (drivers/apple/ave).
type filmEncoder interface {
	Open(ctx context.Context, in ave.Params) (*ave.Video, error)
}

// cameraEncodeParams returns the H.264 encoder parameters for a camera take:
// High profile, key picture every half second, QP 28 (filmQuality=60), and
// Thrifty enabled so 1080p30 targets ~7-8 Mbit/s instead of 30+ Mbit/s.
func cameraEncodeParams(width, height int) ave.Params {
	return ave.Params{
		Width:   width &^ 63,
		Height:  height,
		FPSNum:  filmRate,
		FPSDen:  1,
		GOP:     filmRate / 2,
		Quality: filmQuality,
		Profile: ave.High,
		Thrifty: true,
	}
}

// preferredAudioOutput picks the playback output for a camera take, preferring
// built-in speakers ("Speakers", routed to macaudio/headphones) over any
// unconnected sink or HDMI output while honoring a connected USB headset.
func preferredAudioOutput(current string, available []string) string {
	if current == "" || current == "Speakers" || strings.Contains(strings.ToLower(current), "hdmi") {
		return "Speakers"
	}
	if slices.Contains(available, current) {
		return current
	}
	return "Speakers"
}

func ensureCameraAudioOutput(env Env) {
	cur := session.snap().Output
	want := preferredAudioOutput(cur, audioOutputs(env))
	if cur != "" && want != cur {
		session.setOutput(want)
	}
}

func cameraCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	t := &take{env: env, run: p.Go}
	file := ""
	if len(args) > 0 {
		if args[0] != "record" || len(args) > 3 {
			return errors.New(cameraUsage)
		}
		t.auto, t.length = true, 5*time.Second
		if len(args) > 1 {
			secs, err := strconv.ParseFloat(strings.TrimSuffix(args[1], "s"), 64)
			if err != nil || !(secs >= 0.5 && secs <= longestRecord.Seconds()) {
				return fmt.Errorf("%s\n(0.5 to %.0f seconds)", cameraUsage, longestRecord.Seconds())
			}
			t.length = time.Duration(secs * float64(time.Second))
		}
		if len(args) > 2 {
			if file = args[2]; mediaKind(file) != "video" || !strings.HasSuffix(strings.ToLower(file), ".mp4") {
				return errors.New("the film is an MP4: name it FILE.mp4")
			}
		}
	}
	file, err := t.film(ctx, file)
	if err != nil || file == "" {
		return err
	}
	fmt.Fprintf(env.out(), "%s: %s\n", file, t.said())
	session.bind(p, env)
	ensureCameraAudioOutput(env)
	session.load([]string{file})
	err = session.waitIdle(ctx)
	if ctx.Err() != nil {
		session.apply("stop")
		return ctx.Err()
	}
	return err
}

// openCamera opens the Camera window.
func (dk *desktop) openCamera(ctx context.Context) {
	child := dk.env.Table.Spawn(ctx, dk.parent.PID, proc.Spec{Name: "camera", Main: func(ctx context.Context, p *proc.Proc) error {
		t := &take{env: dk.env, run: p.Go}
		file, err := t.film(ctx, "")
		if err != nil || file == "" {
			return err
		}
		ensureCameraAudioOutput(dk.env)
		session.load([]string{file}) // the desktop's player shows it
		return nil
	}})
	dk.parent.Go(func(context.Context) {
		if err := child.Wait(ctx); err != nil && ctx.Err() == nil {
			why, _, _ := strings.Cut(err.Error(), "\n")
			dk.house.banner(cameraTitle, why)
		}
	})
}

// take is one recording.
type take struct {
	env    Env
	run    func(func(context.Context)) bool
	auto   bool          // begin without being asked
	length time.Duration // 0: until asked to stop

	press chan struct{}    // the red button
	show  func(*yuv.Image) // the preview; nil: none

	mu    sync.Mutex
	phase takePhase
	until time.Time     // the countdown's end
	at    time.Duration // into the recording

	sound soundTake
	stats takeStats
}

type takePhase int

const (
	takeWaits takePhase = iota
	takeCounts
	takeRecords
	takeDone
)

// takeStats is how a recording went.
type takeStats struct {
	pictures, bytes int
	length          time.Duration
	longest         time.Duration // between two pictures
	encoding        time.Duration // all together
	cleaning        time.Duration // taking the noise out, all together
	noise           float64       // denoise.Filter.Noise at the end
	silent          string        // why there is no sound
}

func (t *take) said() string {
	s := t.stats
	out := fmt.Sprintf("%.1f s, %d pictures, %.1f MB (%.1f Mbit/s)", s.length.Seconds(), s.pictures, float64(s.bytes)/1e6,
		float64(s.bytes)*8/1e6/max(s.length.Seconds(), 0.001))
	if s.silent != "" {
		out += ", without sound: " + s.silent
	}
	return out
}

func (t *take) set(p takePhase) {
	t.mu.Lock()
	t.phase = p
	t.mu.Unlock()
}

// film shows the preview, records and writes the file ("": a name of its
// own in Movies). It returns the file's path, "" if the window was closed.
func (t *take) film(ctx context.Context, file string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if file == "" {
		file = moviesDir + "/Movie " + wallNow(t.env)().Format("2006-01-02 at 15.04.05") + ".mp4"
		if w, rel, err := writable(ctx, t.env, moviesDir); err != nil {
			return "", err
		} else {
			_ = w.Mkdir(rel) // there already: fine
		}
	}
	vol, rel, err := writable(ctx, t.env, file) // before anyone sits down to smile
	if err != nil {
		return "", err
	}
	v, err := t.openPreview(ctx, cancel)
	if err != nil {
		return "", err
	}
	w, err := t.record(ctx)
	closed := v.closed.Load()
	v.close()
	if err != nil {
		if closed {
			return "", nil
		}
		return "", err
	}
	out, err := vol.Create(rel)
	if err != nil {
		return "", err
	}
	n, err := w.WriteTo(out)
	if err = errors.Join(err, out.Close()); err != nil {
		return "", err
	}
	t.stats.bytes = int(n)
	return file, nil
}

// record turns the camera and the microphone on and returns what was
// recorded between the countdown and the end.
func (t *take) record(ctx context.Context) (*mp4.Writer, error) {
	cam, ok := find[filmCamera](t.env)
	if !ok {
		return nil, errors.New("no camera that godeep has a driver for")
	}
	enc, ok := find[filmEncoder](t.env)
	if !ok {
		return nil, errors.New("no video encoder that godeep has a driver for")
	}
	if t.press == nil {
		t.press = make(chan struct{}, 1)
	}
	mctx, quiet := context.WithCancel(ctx)
	defer quiet()
	heard := make(chan error, 1)
	if !t.run(func(context.Context) { heard <- t.listen(mctx) }) {
		return nil, errors.New("the process is ending")
	}

	var video *ave.Video
	var w *mp4.Writer
	var pace pacer
	var clean *denoise.Filter
	var failed error
	defer func() {
		if video != nil {
			video.Close()
		}
	}()
	fail := func(err error) bool { failed = err; return false }
	phase, end := takeWaits, time.Time{}
	err := cam.Stream(ctx, func(fr isp.Frame) bool {
		pressed := false
		select {
		case <-t.press:
			pressed = true
		default:
		}
		switch {
		case phase == takeWaits && (t.auto || pressed):
			phase, end = takeCounts, fr.At.Add(countdown*time.Second)
			t.mu.Lock()
			t.phase, t.until = phase, time.Now().Add(countdown*time.Second)
			t.mu.Unlock()
		case phase == takeCounts && pressed: // never mind
			phase = takeWaits
			t.auto = false
			t.set(phase)
		case phase == takeCounts && !fr.At.Before(end):
			phase = takeRecords
			t.set(phase)
			t.sound.begin(fr.At)
			w = mp4.NewWriter(fr.Width&^63, fr.Height)
			clean = denoise.New(fr.Width&^63, fr.Height)
			clean.Run = func(n int, f func(int)) { gpu.ParallelStrips(n, func(_, i int) { f(i) }) }
			var err error
			if video, err = enc.Open(ctx, cameraEncodeParams(fr.Width, fr.Height)); err != nil {
				return fail(err)
			}
		case phase == takeRecords && pressed:
			return false
		}
		if phase == takeRecords {
			at := pace.at(fr.At)
			if t.length > 0 && at >= t.length || at >= longestRecord {
				return false
			}
			t0 := time.Now()
			y, c := clean.Picture(fr.NV12, fr.StrideY, fr.NV12[fr.StrideY*fr.Height:], fr.StrideUV)
			t.stats.cleaning += time.Since(t0)
			t.stats.noise = clean.Noise()
			t0 = time.Now()
			b, err := video.Encode(ctx, &ave.Picture{Y: y, CbCr: c, YStride: fr.Width &^ 63, CStride: fr.Width &^ 63})
			if err != nil {
				return fail(err)
			}
			t.stats.encoding += time.Since(t0)
			if err := w.Picture(b, at); err != nil {
				return fail(err)
			}
			t.stats.pictures++
			t.mu.Lock()
			t.stats.longest = max(t.stats.longest, at-t.at)
			t.at = at
			t.mu.Unlock()
		}
		if t.show != nil {
			t.show(cameraImage(fr))
		}
		return true
	})
	t.set(takeDone)
	if err = errors.Join(err, failed); err != nil {
		return nil, err
	}
	if w == nil || t.stats.pictures == 0 {
		return nil, errors.New("nothing was recorded")
	}
	t.stats.length = w.Duration()
	// What the microphone heard until now is under way for a moment.
	select {
	case err = <-heard:
	case <-time.After(100 * time.Millisecond):
		quiet()
		err = <-heard
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if mctx.Err() != nil && errors.Is(err, context.Canceled) {
		err = nil
	}
	config, frames, serr := t.sound.finish(t.stats.length)
	if err = errors.Join(err, serr); err != nil || len(frames) == 0 { // the pictures are still worth keeping
		if err == nil {
			err = errors.New("the microphone heard nothing")
		}
		t.stats.silent = err.Error()
		return w, nil
	}
	w.Sound(config, t.sound.rate, 1, aac.FrameSamples)
	for _, f := range frames {
		w.Frame(f)
	}
	return w, nil
}

func cameraImage(fr isp.Frame) *yuv.Image {
	return &yuv.Image{Width: fr.Width, Height: fr.Height, Depth: 8, Stride: fr.StrideY, Y: fr.NV12, CbCr: fr.NV12[fr.StrideY*fr.Height:], Matrix: 1}
}

func (t *take) listen(ctx context.Context) error {
	p, err := changePref(ctx, t.env, "mic", defMic, nil)
	if err != nil {
		p = defMic
	}
	return recordMic(ctx, t.env, p, t.sound.open, func(s []float32) bool { return t.sound.add(s, time.Now()) == nil })
}

// pacer gives pictures even times: a picture is found a few milliseconds
// after it came, now more, now less.
type pacer struct {
	start time.Time
	last  time.Duration
}

func (p *pacer) at(t time.Time) time.Duration {
	if p.start.IsZero() {
		p.start = t
		return 0
	}
	const step = time.Second / filmRate
	real := t.Sub(p.start)
	n := max((real-p.last+step/2)/step, 1)
	guess := p.last + n*step
	if off := real - guess; off.Abs() < 10*time.Millisecond {
		guess += off / 8
	} else {
		guess = max(real, p.last+time.Millisecond)
	}
	p.last = guess
	return guess
}

// soundTake is the recording's sound. Samples come in blocks, a little
// after their time; the block that was the least late tells when the first
// sample was.
type soundTake struct {
	mu      sync.Mutex
	rate    int
	count   int       // samples so far
	first   time.Time // of sample 0
	held    []float32 // not encoded yet: the last second before the beginning, or what makes no frame
	heldAt  int       // the number of held[0]
	started time.Time
	going   bool
	enc     *aac.Encoder
	frames  [][]byte
	level   int
	err     error
}

func (s *soundTake) open(rate int) {
	s.mu.Lock()
	s.rate = rate
	s.mu.Unlock()
}

func (s *soundTake) begin(at time.Time) {
	s.mu.Lock()
	s.started = at
	s.mu.Unlock()
}

// loud is how loud the last block was, 0 to 100.
func (s *soundTake) loud() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.level
}

func (s *soundTake) samples(n int) time.Duration {
	return time.Duration(n) * time.Second / time.Duration(s.rate)
}

func (s *soundTake) add(block []float32, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil || s.rate <= 0 {
		return s.err
	}
	s.count += len(block)
	if at := now.Add(-s.samples(s.count)); !s.going && (s.first.IsZero() || at.Before(s.first)) {
		s.first = at
	}
	s.held, s.level = append(s.held, block...), loudness(block)
	if s.started.IsZero() {
		if more := len(s.held) - s.rate; more > 0 {
			s.held, s.heldAt = append(s.held[:0], s.held[more:]...), s.heldAt+more
		}
		return nil
	}
	s.err = s.encode()
	return s.err
}

// encode takes whole frames out of held. A decoder is a frame behind, and
// the film has no edit list to say so; so the sound begins a frame in, and
// the film with 21 ms of silence.
func (s *soundTake) encode() error {
	if !s.going {
		from := int(math.Round(s.started.Sub(s.first).Seconds()*float64(s.rate))) + aac.FrameSamples
		if s.count < from+aac.FrameSamples {
			return nil
		}
		s.going = true
		if cut := from - s.heldAt; cut >= 0 {
			s.held = s.held[cut:]
		} else { // the microphone came late
			s.held = append(make([]float32, -cut), s.held...)
		}
		for i := range min(len(s.held), s.rate/200) { // no click
			s.held[i] *= float32(i) / float32(s.rate/200)
		}
		var err error
		if s.enc, err = aac.NewEncoder(s.rate, soundBits); err != nil {
			return err
		}
	}
	for len(s.held) >= aac.FrameSamples {
		b, err := s.enc.Encode(s.held[:aac.FrameSamples])
		if err != nil {
			return err
		}
		s.frames, s.held = append(s.frames, b), s.held[aac.FrameSamples:]
	}
	return nil
}

// finish returns the stream's configuration and the frames that cover
// length.
func (s *soundTake) finish(length time.Duration) ([]byte, [][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil || !s.going {
		return nil, nil, s.err
	}
	n := int(math.Ceil(length.Seconds() * float64(s.rate) / aac.FrameSamples))
	if len(s.frames) < n && len(s.held) > 0 {
		b, err := s.enc.Encode(append(s.held, make([]float32, aac.FrameSamples-len(s.held))...))
		if err != nil {
			return nil, nil, err
		}
		s.frames, s.held = append(s.frames, b), nil
	}
	return s.enc.Config(), s.frames[:min(n, len(s.frames))], nil
}

// --- the window --------------------------------------------------------

// preview is the Camera window (or the whole screen without a desktop).
type preview struct {
	t       *take
	surface gpu.Surface
	window  movieWindow
	scale   float32
	frames  chan *yuv.Image
	closed  atomic.Bool
	cancel  context.CancelFunc
	gone    chan struct{}

	table yuv.Table
	area  image.Rectangle
	at    image.Point
}

// openPreview opens the window and lets it show the take.
func (t *take) openPreview(ctx context.Context, cancel context.CancelFunc) (*preview, error) {
	session.mu.Lock()
	open, scale := session.window, session.scale
	session.mu.Unlock()
	vctx, end := context.WithCancel(ctx)
	s, err := openSurface(vctx, t.env, open, cameraTitle, image.Pt(1920, 1080))
	if err != nil {
		end()
		return nil, err
	}
	t.press = make(chan struct{}, 1)
	v := &preview{t: t, surface: s, scale: 1, frames: make(chan *yuv.Image, 1), cancel: end, gone: make(chan struct{})}
	if v.window, _ = s.(movieWindow); v.window != nil && scale != nil {
		v.scale = scale()
	} else {
		v.scale = float32(max(1, s.Bounds().Dx()/1728))
		t.auto = true // nothing to press
		if t.length == 0 {
			t.length = 5 * time.Second
		}
	}
	t.show = func(im *yuv.Image) {
		select { // only the latest
		case <-v.frames:
		default:
		}
		select {
		case v.frames <- im:
		default:
		}
	}
	if !t.run(func(context.Context) { defer close(v.gone); v.loop(vctx, cancel) }) {
		end()
		return nil, errors.New("the process is ending")
	}
	return v, nil
}

func (v *preview) close() {
	v.cancel()
	<-v.gone
}

func (v *preview) loop(ctx context.Context, quit func()) {
	var events <-chan input.Event
	var closing <-chan struct{}
	var sizes <-chan image.Point
	if v.window != nil {
		events, closing, sizes = v.window.Events(), v.window.CloseRequests(), v.window.Resizes()
	}
	v.draw(ctx, nil)
	for {
		select {
		case <-ctx.Done():
			return
		case im := <-v.frames:
			v.draw(ctx, im)
		case p := <-sizes:
			if v.window.Resize(ctx, p.X, p.Y) == nil {
				v.area = image.Rectangle{}
			}
		case <-closing:
			v.closed.Store(true)
			quit()
		case e := <-events:
			switch {
			case e.Kind == input.Absolute:
				v.at = image.Pt(int(e.X), int(e.Y))
			case e.Kind == input.Button && e.Code == 0 && e.Down && v.at.In(v.button()):
				v.press()
			case e.Kind == input.KeyDown:
				switch input.KeyName(byte(e.Code)) {
				case "space", "enter", "r":
					v.press()
				case "esc", "q":
					v.closed.Store(true)
					quit()
				}
			}
		}
	}
}

func (v *preview) press() {
	select {
	case v.t.press <- struct{}{}:
	default:
	}
}

func (v *preview) unit() float32 {
	return max(min(max(v.scale, 1), float32(v.surface.Bounds().Dx())/420), 0.5)
}

// button is the red button's box.
func (v *preview) button() image.Rectangle {
	b, r := v.surface.Bounds(), int(34*v.unit())
	c := image.Pt((b.Min.X+b.Max.X)/2, b.Max.Y-int(52*v.unit()))
	return image.Rectangle{Min: c.Sub(image.Pt(r, r)), Max: c.Add(image.Pt(r, r))}
}

// draw shows a picture as a mirror would, and over it how the take goes.
func (v *preview) draw(ctx context.Context, im *yuv.Image) {
	s, b := v.surface, v.surface.Bounds()
	pix, stride := s.Pix(), s.Stride()
	area := image.Rectangle{}
	if im != nil {
		area = yuv.Fit(im.Size(0), b)
	}
	if area != v.area || im == nil {
		gpu.Fill(s, b, color.RGBA{0, 0, 0, 255})
		v.area = area
	}
	if im != nil {
		v.table.For(im)
		n := max(1, area.Dy()/16)
		gpu.ParallelStrips(n, func(_, i int) {
			y0, y1 := i*area.Dy()/n, (i+1)*area.Dy()/n
			v.table.Draw(pix, stride, area, im, 0, y0, y1)
			for y := y0; y < y1; y++ {
				o := (area.Min.Y+y)*stride + 4*area.Min.X
				mirror(pix[o : o+4*area.Dx()])
			}
		})
	}
	v.t.mu.Lock()
	phase, until, at := v.t.phase, v.t.until, v.t.at
	v.t.mu.Unlock()
	drawTake(s, v.unit(), v.button(), phase, time.Until(until), at, v.t.length, v.t.sound.loud(), im != nil)
	s.Present(ctx, b)
}

// mirror turns a row of pixels around.
func mirror(row []byte) {
	for i, j := 0, len(row)-4; i < j; i, j = i+4, j-4 {
		row[i], row[j] = row[j], row[i]
		row[i+1], row[j+1] = row[j+1], row[i+1]
		row[i+2], row[j+2] = row[j+2], row[i+2]
	}
}

// drawTake draws the red button, the countdown, the time and how loud it is.
func drawTake(s gpu.Surface, u float32, button image.Rectangle, phase takePhase, left, at, length time.Duration, loud int, seeing bool) {
	b := s.Bounds()
	text := func(size float32, str string, x, y int, st font.Style) { // around x, y
		if f := uiFace(size * u); f != nil {
			f.String(s.Pix(), s.Stride(), b, x-f.Width(str)/2, y-f.Height/2, str, st, color.RGBA{255, 255, 255, 255})
		}
	}
	mid := b.Min.Add(b.Size().Div(2))
	if !seeing {
		text(15, "Turning the camera on…", mid.X, mid.Y, font.Regular)
		return
	}
	c := button.Min.Add(button.Size().Div(2))
	cx, cy, r := float32(c.X), float32(c.Y), float32(button.Dx())/2
	gpu.Circle(s, cx, cy, r+2*u, color.NRGBA{0, 0, 0, 70})
	gpu.Ring(s, cx, cy, r-2*u, 4*u, filmWhite)
	switch phase {
	case takeRecords:
		k := int(11 * u)
		gpu.FillRoundRect(s, image.Rect(c.X-k, c.Y-k, c.X+k, c.Y+k), 5*u, filmRed)
		if length > 0 { // the ring fills as the time goes
			part := min(float64(at)/float64(length), 1)
			drawArc(s, float64(cx), float64(cy), float64(r-2*u), float64(4*u), -0.5, -0.5+2*part, filmRed)
		}
	default:
		gpu.Circle(s, cx, cy, r-7*u, filmRed)
	}
	switch phase {
	case takeCounts:
		n := int(math.Ceil(left.Seconds()))
		gpu.Circle(s, float32(mid.X), float32(mid.Y), 62*u, color.NRGBA{0, 0, 0, 110})
		text(72, strconv.Itoa(min(max(n, 1), countdown)), mid.X, mid.Y, font.Bold)
	case takeRecords:
		str := filmTime(at)
		if length > 0 {
			str += " / " + filmTime(length)
		}
		f := uiFace(14 * u)
		if f == nil {
			break
		}
		w, h := f.Width(str)+int(38*u), int(28*u)
		chip := image.Rect(mid.X-w/2, b.Min.Y+int(16*u), mid.X-w/2+w, b.Min.Y+int(16*u)+h)
		gpu.FillRoundRect(s, chip, float32(h)/2, color.NRGBA{0, 0, 0, 150})
		gpu.Circle(s, float32(chip.Min.X)+16*u, float32(chip.Min.Y+chip.Max.Y)/2, 5*u, filmRed)
		f.String(s.Pix(), s.Stride(), b, chip.Min.X+int(27*u), chip.Min.Y+(h-f.Height)/2, str, font.Bold, color.RGBA{255, 255, 255, 255})
	}
	// The microphone, left of the button: five bars.
	for i := range 5 {
		x, h := button.Min.X-int((72-9*float32(i))*u), int((8+4*float32(i))*u)
		col := filmTrack
		if loud > 15+i*17 {
			col = filmWhite
		}
		gpu.FillRoundRect(s, image.Rect(x, c.Y+int(12*u)-h, x+int(5*u), c.Y+int(12*u)), 2*u, col)
	}
}
