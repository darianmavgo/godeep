package content

import (
	"context"
	_ "embed"
	"encoding/binary"
	"image"
	"math"
	"slices"
	"time"
	"weak"

	"github.com/pion/opus"

	"github.com/darianmavgo/puremedia/av1"
	"github.com/darianmavgo/puremedia/h26x"
	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/vp8"
	"github.com/darianmavgo/puremedia/vp9/soft"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/v8/value"
	"github.com/darianmavgo/puremedia/webm"
)

// MediaRecorder (webrecord.js), and captures of canvases and of what plays. A
// goroutine for each recorder encodes what its captures give it.

//go:embed webrecord.js
var webrecordJS string

// recordQueue is how many pictures may wait for the encoder; it leaves out
// those that come when there are as many.
const recordQueue = 8

// piece is a picture or some sound that a recorder is given.
type piece struct {
	pic            *image.NRGBA
	samples        []float32
	channels, rate int
	at             time.Time
}

// tap is a recorder at a capture.
type tap func(piece)

// give passes pc on to the recorders of c.
func (c *capture) give(pc piece) {
	c.mu.Lock()
	taps := slices.Clone(c.taps)
	c.mu.Unlock()
	for _, t := range taps {
		(*t)(pc)
	}
}

func (c *capture) tapped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.taps) > 0 || len(c.in) > 0
}

// tap has t get what c gives until the returned function is called, beginning
// with the picture that is there.
func (c *capture) tap(t tap) (leave func()) {
	c.mu.Lock()
	c.taps = append(c.taps, &t)
	last, _ := c.last.(*image.NRGBA)
	c.mu.Unlock()
	if last != nil {
		t(piece{pic: last, at: time.Now()})
	}
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.taps = slices.DeleteFunc(c.taps, func(o *tap) bool { return o == &t })
	}
}

// addCapture adds one that isn't a device, and lasts until its tracks end.
func (p *Page) addCapture() (id string, c *capture, ctx context.Context) {
	ctx, stop := context.WithCancel(p.ctxOrBG())
	id = newClientID()
	c = &capture{}
	c.stop = func() {
		stop()
		p.post(func() {
			p.captures.mu.Lock()
			defer p.captures.mu.Unlock()
			delete(p.captures.byID, id)
		})
	}
	p.captures.mu.Lock()
	defer p.captures.mu.Unlock()
	if p.captures.byID == nil {
		p.captures.byID = map[string]*capture{}
	}
	p.captures.byID[id] = c
	return id, c, ctx
}

// canvasCapture is a canvas that captureStream was called on.
type canvasCapture struct {
	node weak.Pointer[dom.Node]
	gap  time.Duration // the shortest between two pictures; -1: only those asked for
	last time.Time
	late bool // one was left out
	want bool // the next that is drawn is taken in any case
	c    *capture
	ctx  context.Context
}

// captureCanvas returns the source of the canvas's pictures, or "" if scripts
// may not read them.
func (p *Page) captureCanvas(n *dom.Node, rate float64) string {
	if p.Runtime.CanvasTainted(p.canvasIDs[weak.Make(n)]) {
		return ""
	}
	id, c, ctx := p.addCapture()
	cc := &canvasCapture{node: weak.Make(n), gap: -1, want: true, c: c, ctx: ctx}
	if rate > 0 {
		cc.gap = time.Duration(float64(time.Second) / min(rate, 60) * 0.9) // the page's clock isn't exact
	}
	p.canvasCaptures = append(p.canvasCaptures, cc)
	return id
}

// drewCanvas is called when there is a new picture of n.
func (p *Page) drewCanvas(n *dom.Node, img image.Image) {
	if len(p.canvasCaptures) == 0 {
		return
	}
	pic, ok := img.(*image.NRGBA)
	p.canvasCaptures = slices.DeleteFunc(p.canvasCaptures, func(cc *canvasCapture) bool {
		if cc.ctx.Err() != nil || cc.node.Value() == nil {
			return true
		}
		if !ok || cc.node.Value() != n || !cc.want && (cc.gap < 0 || cc.late) {
			return false
		}
		if wait := cc.gap - time.Since(cc.last); wait > 0 && !cc.want {
			cc.late = true
			p.spawn(func(context.Context) {
				select {
				case <-time.After(wait):
				case <-cc.ctx.Done():
				}
				p.post(func() {
					cc.late = false
					if pic, ok := p.picture(n).(*image.NRGBA); ok {
						p.canvasPicture(cc, pic)
					}
				})
			})
			return false
		}
		p.canvasPicture(cc, pic)
		return false
	})
}

func (p *Page) canvasPicture(cc *canvasCapture, pic *image.NRGBA) {
	if cc.ctx.Err() != nil || p.Runtime.CanvasTainted(p.canvasIDs[cc.node]) {
		return
	}
	cc.last, cc.want = time.Now(), false
	cc.c.showPicture(p, pic)
}

// canvasFrame is requestFrame: what is drawn next is taken, as in Chromium.
func (p *Page) canvasFrame(id string) {
	c := p.captures.get(id)
	for _, cc := range p.canvasCaptures {
		if cc.c == c {
			cc.want = true
		}
	}
}

// captureMedia returns the sources of what the player shows and is heard of
// it, each "" without any.
func (p *Page) captureMedia(pl *mediaPlayer) (video, sound string) {
	pl.mu.Lock()
	hasVideo, hasSound := pl.stream(false) != nil, pl.stream(true) != nil
	pl.mu.Unlock()
	if hasVideo {
		id, c, ctx := p.addCapture()
		video = id
		pl.mu.Lock()
		pl.taps = append(pl.taps, mediaTap{c, ctx})
		if pl.want != (image.Point{}) {
			pl.spare = nil
		}
		if pl.pic != nil && pl.pic.frame != nil {
			c.last = copyPicture(pl.pic.frame)
			c.frames.Store(1)
		}
		pl.mu.Unlock()
	}
	if hasSound {
		id, c, ctx := p.addCapture()
		sound = id
		p.spawn(func(context.Context) { pl.hear(ctx, c) })
	}
	return video, sound
}

// mediaTap is a capture of a player's pictures.
type mediaTap struct {
	c   *capture
	ctx context.Context
}

// captured reports whether somebody takes the player's pictures, which are
// decoded in their full size then. pl.mu is held.
func (pl *mediaPlayer) captured() bool {
	pl.taps = slices.DeleteFunc(pl.taps, func(t mediaTap) bool { return t.ctx.Err() != nil })
	return len(pl.taps) > 0
}

// showTaps gives the picture that is shown now to the captures.
func (p *Page) showTaps(pl *mediaPlayer) {
	if pl.foreign != nil && pl.foreign() {
		return // its captures are of what it had before
	}
	pl.mu.Lock()
	var pic *image.NRGBA
	if pl.captured() && pl.pic != nil && pl.pic.frame != nil {
		pic = copyPicture(pl.pic.frame) // the player uses it again
	}
	taps := slices.Clone(pl.taps)
	pl.mu.Unlock()
	if pic == nil {
		return
	}
	for _, t := range taps {
		t.c.showPicture(p, pic)
	}
}

func copyPicture(m *image.NRGBA) *image.NRGBA {
	return &image.NRGBA{Pix: slices.Clone(m.Pix), Stride: m.Stride, Rect: m.Rect}
}

// hear gives c the sound that belongs to the clock, as loud as in the file.
func (pl *mediaPlayer) hear(ctx context.Context, c *capture) {
	const step = 10 * time.Millisecond
	s := &soundStream{pl: pl, apart: true}
	tick := time.NewTicker(step)
	defer tick.Stop()
	for next := time.Now(); ; {
		select {
		case <-ctx.Done():
			return
		case <-pl.ctx.Done():
			return
		case <-tick.C:
		}
		if !c.tapped() || time.Since(next) > time.Second {
			next = time.Now()
			continue
		}
		for ; time.Until(next) < 0; next = next.Add(step) {
			samples := make([]float32, 2*soundRate/100)
			for i := 0; i < len(samples); i += 2 {
				l, r, ok := s.next()
				if !ok {
					return
				}
				samples[i], samples[i+1] = float32(l), float32(r)
			}
			c.giveSound(samples, 2, soundRate)
		}
	}
}

// giveSound gives the recorders samples, or silence if the track is off.
func (c *capture) giveSound(samples []float32, channels, rate int) {
	if c.off.Load() {
		samples = make([]float32, len(samples))
	}
	c.give(piece{samples: samples, channels: channels, rate: rate, at: time.Now()})
}

// ---- The recorder ------------------------------------------------------------

type recording struct {
	video, sound   bool
	pcm, constant  bool
	mp4            bool
	videoBits      int
	soundBits      int
	slice          time.Duration // -1: all at the end
	keyCount       int
	keyGap         time.Duration
	say            func(...any)
	w              recordWriter
	early          []recorded // before all tracks are known
	tracks         [2]webm.WriteTrack
	known          [2]bool
	began, sliced  time.Time
	pausedAt       time.Time
	paused         time.Duration // in all
	vp8            vp8.Encoder
	vp9            *soft.Encoder // instead of it
	av1            *av1.Encoder  // instead of both
	picture        *image.YCbCr
	lastPicture    time.Duration
	lastKey        time.Duration
	sinceKey       int
	opus           *opus.Encoder
	pending        []float32 // sound for the next packet, stereo
	soundAt        time.Duration
	place          float64 // of the resampler, behind before
	before         [2]float32
	packet         []byte
	pictures, hear int
}

// recordWriter is a webm.Writer or an mp4.Live.
type recordWriter interface {
	Add(track int, at time.Duration, key bool, data []byte)
	Take() []byte
	End() []byte
}

type recorded struct {
	track int
	at    time.Duration
	key   bool
	data  []byte
}

// record starts a recorder: [id, picture source, sound source, pcm, constant,
// bits of the picture, of the sound, slice, key count, key gap, kind of video, mp4]
func (p *Page) record(h *codecHost, id int, args []value.Value) {
	num := func(i int) float64 {
		if i < len(args) {
			return args[i].ToNumber()
		}
		return 0
	}
	if len(args) < 11 || h.open[id] != nil {
		return
	}
	ctx, cancel := context.WithCancel(p.ctxOrBG())
	q := &codecQueue{wake: make(chan struct{}, 1), cancel: cancel}
	h.open[id] = q
	r := &recording{pcm: num(2) != 0, mp4: num(10) != 0, constant: num(3) != 0, videoBits: int(num(4)), soundBits: int(num(5)), slice: -1,
		keyCount: int(num(7)), keyGap: time.Duration(max(0, min(num(8), 1e9)) * float64(time.Millisecond)), say: p.codecSay(ctx, h, id, q)}
	var helpers *drawers
	if kind := args[9].Str(); kind != "vp8" {
		if helpers = startDrawers(p.spawn); kind == "av01" {
			r.av1 = &av1.Encoder{Run: helpers.strips}
		} else {
			r.vp9 = &soft.Encoder{Run: helpers.strips}
		}
	}
	if n := num(6); n >= 0 {
		r.slice = time.Duration(n) * time.Millisecond
	}
	take := func(pc piece) { q.addPiece(pc) }
	leave := func() {}
	if s := args[0].Str(); s != "" {
		r.video = true
		if c := p.captures.get(s); c != nil {
			leave = c.tap(take)
		}
	}
	silent := false
	if s := args[1].Str(); s != "" {
		r.sound = true
		if c := p.captures.get(s); c != nil {
			both := leave
			also := c.tap(take)
			leave = func() { both(); also() }
		} else {
			silent = true
		}
	}
	if silent { // a track that nothing is heard of
		p.spawn(func(context.Context) {
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			for sent, began := 0, time.Now(); ; {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
				for ; time.Duration(sent)*10*time.Millisecond < time.Since(began); sent++ {
					take(piece{samples: make([]float32, 2*soundRate/100), channels: 2, rate: soundRate, at: time.Now()})
				}
			}
		})
	}
	p.spawn(func(context.Context) {
		defer cancel()
		defer leave()
		if helpers != nil {
			defer helpers.stop()
		}
		for {
			j, ok := q.next(ctx)
			if !ok || !r.do(j) {
				return
			}
		}
	})
}

// addPiece adds pc, unless too many pictures wait.
func (q *codecQueue) addPiece(pc piece) {
	if pc.pic != nil {
		q.mu.Lock()
		n := 0
		for _, j := range q.jobs {
			if j.piece.pic != nil {
				n++
			}
		}
		q.mu.Unlock()
		if n >= recordQueue {
			return
		}
	}
	q.add(codecJob{what: "piece", piece: pc})
}

// do reports whether there is more to come.
func (r *recording) do(j codecJob) bool {
	switch j.what {
	case "piece":
		if !r.pausedAt.IsZero() {
			break
		}
		if r.began.IsZero() {
			r.began = j.piece.at
		}
		at := max(0, j.piece.at.Sub(r.began)-r.paused)
		if j.piece.pic != nil {
			r.addPicture(j.piece.pic, at)
		} else if j.piece.channels > 0 && j.piece.rate > 0 {
			r.addSound(j.piece, at)
		}
		if r.slice >= 0 && r.w != nil && time.Since(r.sliced) >= r.slice {
			r.take("data")
		}
	case "pause":
		r.pausedAt = time.Now()
	case "resume":
		if !r.began.IsZero() && !r.pausedAt.IsZero() {
			r.paused += time.Since(r.pausedAt)
		}
		r.pausedAt = time.Time{}
	case "take":
		r.take("data")
	case "end":
		r.endSound()
		r.take("end")
		return false
	}
	return true
}

// add writes a block, once it is known which tracks there are.
func (r *recording) add(b recorded) {
	b.data = slices.Clone(b.data)
	if r.w == nil {
		r.early = append(r.early, b)
		if r.known[0] == r.video && r.known[1] == r.sound {
			r.begin()
		}
		return
	}
	r.write(b)
}

// begin opens the file with the tracks that gave something.
func (r *recording) begin() {
	var tracks []webm.WriteTrack
	for i, t := range r.tracks {
		if r.known[i] {
			tracks = append(tracks, t)
		}
	}
	doc := "webm"
	if r.pcm && r.sound {
		doc = "matroska"
	}
	if r.sliced = time.Now(); r.mp4 {
		r.w = mp4.NewLive(r.slice >= 0, mp4Tracks(tracks)...)
	} else {
		r.w = webm.NewWriter(doc, r.slice >= 0, tracks...)
	}
	for _, b := range r.early {
		r.write(b)
	}
	r.early = nil
	r.say("begin")
}

// mp4Tracks are VP9, AV1 and Opus tracks as an MP4 file has them.
func mp4Tracks(tracks []webm.WriteTrack) (out []mp4.LiveTrack) {
	for _, t := range tracks {
		if t.Codec == "V_AV1" {
			out = append(out, mp4.LiveTrack{Codec: "av01", Config: mp4.AV1Config(t.Private), Width: t.Width, Height: t.Height})
		} else if t.Width > 0 {
			out = append(out, mp4.LiveTrack{Codec: "vp09", Config: mp4.VP9Config(t.Width, t.Height), Width: t.Width, Height: t.Height})
		} else {
			out = append(out, mp4.LiveTrack{Codec: "Opus", Config: mp4.OpusConfig(t.Rate, t.Channels), Rate: t.Rate, Channels: t.Channels})
		}
	}
	return out
}

func (r *recording) write(b recorded) {
	if !r.known[b.track] {
		return
	}
	n := b.track
	if !r.known[0] {
		n = 0
	}
	r.w.Add(n, b.at, b.key, b.data)
}

// take gives the page what there is.
func (r *recording) take(what string) {
	if r.w == nil {
		if what != "end" && len(r.early) == 0 {
			r.say(what)
			return
		}
		r.begin()
	}
	var b []byte
	if what == "end" {
		b = r.w.End()
	} else {
		b = r.w.Take()
		r.sliced = time.Now()
	}
	r.say(what, slices.Clone(b))
}

func (r *recording) addPicture(pic *image.NRGBA, at time.Duration) {
	if pic.Rect.Empty() || !r.video {
		return
	}
	if r.pictures > 0 && at <= r.lastPicture {
		at = r.lastPicture + time.Millisecond
	}
	key := r.pictures == 0
	if r.keyCount > 0 {
		key = key || r.sinceKey >= r.keyCount
	} else if r.keyGap > 0 {
		key = key || at-r.lastKey >= r.keyGap
	} else {
		key = key || r.sinceKey >= 100
	}
	r.picture = toYCbCr(r.picture, pic)
	r.vp8.Bitrate = max(r.videoBits, 30_000)
	name, gap := "V_VP8", min(at-r.lastPicture, time.Second)
	var b []byte
	var isKey bool
	var err error
	m := r.picture
	source := &soft.Source[uint8]{Width: m.Rect.Dx(), Height: m.Rect.Dy(), Depth: 8, SubX: 1, SubY: 1, Color: h26x.Color{Matrix: 6},
		Planes: [3][]uint8{m.Y, m.Cb, m.Cr}, Stride: [3]int{m.YStride, m.CStride, m.CStride}}
	var config []byte
	switch {
	case r.av1 != nil:
		name, r.av1.Bitrate = "V_AV1", r.vp8.Bitrate
		if b, isKey, err = r.av1.Encode(source, key, gap); err == nil {
			b, config = b[2:], r.av1.Config() // files leave out what says that a picture begins
		}
	case r.vp9 != nil:
		name, r.vp9.Bitrate = "V_VP9", r.vp8.Bitrate
		b, isKey, err = r.vp9.Encode(source, key, gap)
	default:
		b, isKey, err = r.vp8.Encode(m, key, gap)
	}
	if err != nil {
		return
	}
	if !r.known[0] {
		r.known[0] = true
		r.tracks[0] = webm.WriteTrack{Codec: name, Private: config, Width: pic.Rect.Dx(), Height: pic.Rect.Dy()}
	}
	r.pictures++
	r.sinceKey++
	r.lastPicture = at
	if isKey {
		r.sinceKey, r.lastKey = 1, at
	}
	r.add(recorded{0, at, isKey, b})
}

const packetFrames = soundRate / 50 // 20 ms

func (r *recording) addSound(pc piece, at time.Duration) {
	if !r.sound {
		return
	}
	frames := len(pc.samples) / pc.channels
	if frames == 0 {
		return
	}
	// at is when the last of it came.
	began := max(0, at-time.Duration(frames)*time.Second/time.Duration(pc.rate))
	if r.pcm {
		if !r.known[1] {
			r.known[1] = true
			r.tracks[1] = webm.WriteTrack{Codec: "A_PCM/FLOAT/IEEE", Rate: pc.rate, Channels: pc.channels, Bits: 32}
		}
		if r.hear > 0 && began-r.soundAt < 100*time.Millisecond {
			began = r.soundAt
		}
		r.hear++
		r.soundAt = began + time.Duration(frames)*time.Second/time.Duration(pc.rate)
		b := make([]byte, 0, 4*len(pc.samples))
		for _, v := range pc.samples[:frames*pc.channels] {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		r.add(recorded{1, began, true, b})
		return
	}
	if r.opus == nil {
		e, err := opus.NewEncoder(opus.WithSampleRate(soundRate), opus.WithChannels(2), opus.WithBitrate(min(max(r.soundBits, 6000), 510_000)), opus.WithVBR(!r.constant))
		if err != nil {
			return
		}
		r.opus, r.packet = e, make([]byte, 1500)
		r.known[1] = true
		head := append([]byte("OpusHead\x01\x02\x00\x00"), binary.LittleEndian.AppendUint32(nil, soundRate)...)
		r.tracks[1] = webm.WriteTrack{Codec: "A_OPUS", Private: append(head, 0, 0, 0), Rate: soundRate, Channels: 2, Bits: 32}
		r.soundAt = began
	}
	// A pause in what comes is one in the file too.
	if have := r.soundAt + time.Duration(len(r.pending)/2)*time.Second/soundRate; began-have > 100*time.Millisecond {
		r.endSound()
		r.soundAt = max(began, r.soundAt)
	}
	// To 48 kHz and two channels.
	step := float64(pc.rate) / soundRate
	frame := func(i int) [2]float32 {
		if i < 0 {
			return r.before
		}
		s := pc.samples[i*pc.channels:][:pc.channels]
		if len(s) == 1 {
			return [2]float32{s[0], s[0]}
		}
		return [2]float32{s[0], s[1]}
	}
	for ; r.place <= float64(frames-1); r.place += step {
		i := int(math.Floor(r.place))
		a, f := frame(i), float32(r.place-float64(i))
		if f > 0 {
			b := frame(i + 1)
			a[0] += (b[0] - a[0]) * f
			a[1] += (b[1] - a[1]) * f
		}
		r.pending = append(r.pending, a[0], a[1])
	}
	r.place -= float64(frames)
	r.before = frame(frames - 1)
	r.packets()
}

func (r *recording) packets() {
	for len(r.pending) >= 2*packetFrames {
		n, err := r.opus.EncodeFloat32(r.pending[:2*packetFrames], r.packet)
		r.pending = slices.Delete(r.pending, 0, 2*packetFrames)
		if err == nil {
			r.add(recorded{1, r.soundAt, true, r.packet[:n]})
		}
		r.soundAt += 20 * time.Millisecond
	}
}

// endSound writes what isn't a whole packet, with silence behind.
func (r *recording) endSound() {
	if n := len(r.pending); r.opus != nil && n > 0 {
		r.pending = append(r.pending, make([]float32, 2*packetFrames-n)...)
		r.packets()
	}
}

// toYCbCr converts pic on black, as BT.601 has it and VP8 is meant. to is one
// to use again, if it has the size.
func toYCbCr(to *image.YCbCr, pic *image.NRGBA) *image.YCbCr {
	w, h := pic.Rect.Dx(), pic.Rect.Dy()
	if to == nil || to.Rect.Dx() != w || to.Rect.Dy() != h {
		to = image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	}
	at := func(x, y int) (r, g, b int) {
		s := pic.Pix[y*pic.Stride+4*x:][:4:4]
		r, g, b = int(s[0]), int(s[1]), int(s[2])
		if a := int(s[3]); a != 255 {
			r, g, b = r*a/255, g*a/255, b*a/255
		}
		return
	}
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x += 2 {
			var sr, sg, sb int
			for i := range 4 {
				px, py := min(x+i&1, w-1), min(y+i>>1, h-1)
				r, g, b := at(px, py)
				to.Y[py*to.YStride+px] = uint8((66*r + 129*g + 25*b + 0x1080) >> 8)
				sr, sg, sb = sr+r, sg+g, sb+b
			}
			c := y/2*to.CStride + x/2
			to.Cb[c] = uint8((112*sb - 74*sg - 38*sr + 4*0x8080) >> 10)
			to.Cr[c] = uint8((112*sr - 94*sg - 18*sb + 4*0x8080) >> 10)
		}
	}
	return to
}

// nodeOf is the element that webrecord.js passes as [what, id, element].
func (p *Page) nodeOf(args []value.Value) *dom.Node {
	if len(args) < 3 || p.JSDOM == nil {
		return nil
	}
	v, err := p.Runtime.Call("__idOf", args[2])
	if err != nil {
		return nil
	}
	return p.JSDOM.Node(toIntAny(v))
}
