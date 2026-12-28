package content

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/pion/opus"

	"github.com/darianmavgo/puremedia/av1"
	"github.com/darianmavgo/puremedia/h26x"
	"github.com/darianmavgo/puremedia/vp8"
	"github.com/darianmavgo/puremedia/vp9/soft"
	"github.com/darianmavgo/gomium/web/v8/value"
	"github.com/darianmavgo/puremedia/webaudio"
)

// VideoEncoder and AudioEncoder of WebCodecs: VP8, VP9, AV1 and Opus. webencode.js is
// what scripts see, and has the queue as in Chromium. Here is what works for it.

//go:embed webencode.js
var webencodeJS string

// encodeJob is what webencode.js asks for.
type encodeJob struct {
	video videoAsk
	sound soundAsk
	frame frameSamples
	to    string // the matrix for pictures made of colours
	full  bool
	key   bool
	fixed int // the quantizer of VP9 or AV1, 0 to 255; -1: by the bitrate
	data  soundSamples
}

// videoAsk is a VideoEncoderConfig, soundAsk an AudioEncoderConfig.
type videoAsk struct {
	fresh         bool // not with the encoder that there is
	width, height int
	bitrate       int
	rate          float64 // pictures a second
	layers        int
	kind          string // vp8, vp9 or av1
	chroma        bool   // all of it, 4:4:4
	depth         int
}

type soundAsk struct {
	rate, channels int
	bitrate        int // 0: what suits
	constant       bool
	parts          int // of 20 ms for a packet
	complexity     int
	loss           int
	application    string
	quiet          bool // no packets for silence
}

// encodeCall is codecCall for the encoders: [what, id, ...].
func (p *Page) encodeCall(h *codecHost, what string, id int, args []value.Value) {
	q := h.open[id]
	num := func(i int) int {
		if i < len(args) {
			return int(min(max(args[i].ToNumber(), -1<<31), 1<<31-1))
		}
		return 0
	}
	text := func(i int) string {
		if i < len(args) {
			return args[i].Str()
		}
		return ""
	}
	j := codecJob{what: what, enc: &encodeJob{}}
	switch what {
	case "encode video": // [fresh, width, height, bitrate, pictures a second, layers, kind, all chroma, depth]
		if len(args) < 9 {
			return
		}
		j.enc.video = videoAsk{num(0) == 1, num(1), num(2), num(3), args[4].ToNumber(), num(5), text(6), num(7) == 1, num(8)}
	case "encode sound": // [rate, channels, bitrate, constant, parts, complexity, loss, application, quiet]
		j.enc.sound = soundAsk{num(0), num(1), num(2), num(3) == 1, num(4), num(5), num(6), text(7), num(8) == 1}
	case "encode picture": // [key, matrix, full range, quantizer, samples]
		if len(args) < 4 {
			return
		}
		s, _ := samplesFrom(args[4:])
		s.b = slices.Clone(s.b)
		j.enc.key, j.enc.to, j.enc.full, j.enc.fixed, j.enc.frame = num(0) == 1, text(1), num(2) == 1, num(3), s
	case "encode samples": // [bytes, format, frames, channels, microseconds]
		if len(args) < 5 {
			return
		}
		j.n = args[4].ToNumber()
		j.enc.data = soundSamples{slices.Clone(bufferBytes(args[0])), text(1), num(2), num(3)}
	case "encode flush":
	default:
		return
	}
	if q == nil {
		if what != "encode video" && what != "encode sound" {
			return
		}
		ctx, cancel := context.WithCancel(p.ctxOrBG())
		q = &codecQueue{wake: make(chan struct{}, 1), cancel: cancel}
		h.open[id] = q
		p.spawn(func(context.Context) { p.workEncoder(ctx, h, id, q) })
	}
	q.add(j)
}

// workEncoder does the jobs of q until ctx ends. Each is answered, after what it
// gives.
func (p *Page) workEncoder(ctx context.Context, h *codecHost, id int, q *codecQueue) {
	say := p.codecSay(ctx, h, id, q)
	var v *videoEncoder
	var s *soundEncoder
	var helpers *drawers
	defer func() {
		if helpers != nil {
			helpers.stop()
		}
	}()
	for {
		j, ok := q.next(ctx)
		if !ok {
			return
		}
		var err error
		switch j.what {
		case "encode video":
			if v == nil || j.enc.video.fresh {
				v = &videoEncoder{}
			}
			if j.enc.video.kind != "vp8" {
				if helpers == nil {
					helpers = startDrawers(p.spawn)
				}
				v.vp9.Run, v.av1.Run = helpers.strips, helpers.strips
			}
			v.set(j.enc.video)
		case "encode sound":
			if s != nil {
				err = s.flush(say)
			}
			if err == nil {
				s, err = newSoundEncoder(j.enc.sound)
			}
		case "encode picture":
			if v != nil {
				err = v.encode(j.enc, say)
			}
		case "encode samples":
			if s != nil {
				err = s.encode(j.enc.data, j.n, say)
			}
		case "encode flush":
			if s != nil {
				err = s.flush(say)
			}
		}
		if err != nil {
			say("failed", err.Error())
			return
		}
		say("done")
	}
}

// ---- VP8, VP9 and AV1 ---------------------------------------------------------

type videoEncoder struct {
	enc vp8.Encoder
	vp9 soft.Encoder
	av1 av1.Encoder
	ask videoAsk
	n   int // pictures since the last key picture, for the layers
}

func (v *videoEncoder) set(a videoAsk) {
	if a.layers != v.ask.layers {
		v.n = 0
	}
	v.ask, v.vp9.Layered = a, a.layers > 1
	v.enc.Bitrate, v.vp9.Bitrate, v.av1.Bitrate = a.bitrate, a.bitrate, a.bitrate
}

func (v *videoEncoder) encode(j *encodeJob, say func(...any)) error {
	if j.key {
		v.n = 0
	}
	layer := 0
	if order := [][]int{{0}, {0, 1}, {0, 2, 1, 2}}; v.ask.layers > 1 && v.ask.layers <= len(order) {
		l := order[v.ask.layers-1]
		layer = l[v.n%len(l)]
	}
	v.enc.Aside, v.vp9.Aside, v.av1.Aside = layer > 0, layer > 0, layer > 0
	gap := time.Second / 30
	if v.ask.rate > 0 {
		gap = time.Duration(min(float64(time.Second)/v.ask.rate, float64(time.Second)))
	}
	var b []byte
	var key bool
	var err error
	missing := errors.New("no samples")
	// As Chromium: from 2 to 58 of the 64 that libvpx has.
	if v.vp9.Quantizer, v.av1.Quantizer = 0, 0; j.fixed >= 0 {
		v.vp9.Quantizer = min(max((j.fixed+3)&^3, 8), 232)
		v.av1.Quantizer = min(max((j.fixed+3)&^3, 1), 255) // 0 is without loss there
	}
	switch a := v.ask; {
	case a.kind == "vp8":
		m := j.frame.i420(a.width, a.height, j.to, j.full)
		if m == nil {
			return missing
		}
		b, key, err = v.enc.Encode(m, j.key, gap)
	case a.depth > 8:
		m := sourceOf[uint16](j.frame, a.width, a.height, j.to, j.full, a.chroma, a.depth)
		if m == nil {
			return missing
		}
		b, key, err = v.vp9.EncodeDeep(m, j.key, gap)
	default:
		m := sourceOf[uint8](j.frame, a.width, a.height, j.to, j.full, a.chroma, 8)
		if m == nil {
			return missing
		}
		if a.kind == "av1" {
			b, key, err = v.av1.Encode(m, j.key, gap)
		} else {
			b, key, err = v.vp9.Encode(m, j.key, gap)
		}
	}
	if err != nil {
		return err
	}
	if key {
		v.n, layer = 0, 0
	}
	v.n++
	is := 0
	if key {
		is = 1
	}
	say("output", slices.Clone(b), is, layer)
	return nil
}

// i420 is s as 4:2:0 of 8 bits in the size w, h. It is nil if samples are
// missing.
func (s frameSamples) i420(w, h int, to string, full bool) *image.YCbCr {
	m := sourceOf[uint8](s, w, h, to, full, false, 8)
	if m == nil {
		return nil
	}
	return &image.YCbCr{Y: m.Planes[0], Cb: m.Planes[1], Cr: m.Planes[2], YStride: m.Stride[0], CStride: m.Stride[1],
		SubsampleRatio: image.YCbCrSubsampleRatio420, Rect: image.Rect(0, 0, w, h)}
}

// sourceOf is s in the size w, h, as 4:4:4 or 4:2:0 of 8 or more bits. Of colours
// it makes the samples for the matrix to. It is nil if samples are missing.
func sourceOf[T uint8 | uint16](s frameSamples, w, h int, to string, full, chroma bool, depth int) *soft.Source[T] {
	if w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 {
		return nil
	}
	var from [3]plane[T]
	sw, sh := s.r.Dx(), s.r.Dy()
	if len(s.format) == 4 && strings.ContainsAny(s.format[:1], "RB") {
		pic := s.picture(false)
		if pic == nil {
			return nil
		}
		all := make([]byte, 3*sw*sh)
		var split [3]plane[uint8]
		for i := range from {
			b := all[i*sw*sh:][:sw*sh]
			split[i] = plane[uint8]{b, sw, sw, sh}
			if t, ok := any(b).([]T); ok {
				from[i] = plane[T]{t, sw, sw, sh}
			}
		}
		splitColors(split, pic, to, full)
		if depth > 8 {
			for i := range from {
				from[i] = plane[T]{make([]T, sw*sh), sw, sw, sh}
				for k, v := range split[i].b {
					from[i].b[k] = T(int(v) << (depth - 8))
				}
			}
		}
	} else if from = planesOf[T](s, depth); from[0].b == nil {
		return nil
	}
	m := &soft.Source[T]{Width: w, Height: h, Depth: depth, Color: h26x.Color{Full: full}}
	switch to {
	case "bt709":
		m.Color.Matrix = 1
	case "smpte170m", "bt470bg":
		m.Color.Matrix = 6
	case "bt2020-ncl":
		m.Color.Matrix = 9
	}
	cw, ch := w, h
	if !chroma {
		m.SubX, m.SubY = 1, 1
		cw, ch = (w+1)/2, (h+1)/2
	}
	for i := range from {
		if i > 0 {
			w, h = cw, ch
		}
		m.Planes[i], m.Stride[i] = make([]T, w*h), w
		from[i].scale(plane[T]{m.Planes[i], w, w, h}, 1<<depth-1)
	}
	return m
}

// plane is one kind of samples.
type plane[T uint8 | uint16] struct {
	b            []T
	stride, w, h int
}

// splitColors fills three planes of the size of pic.
func splitColors(to [3]plane[uint8], pic *image.RGBA, matrix string, full bool) {
	kr, kb := 0.2126, 0.0722
	switch matrix {
	case "smpte170m", "bt470bg":
		kr, kb = 0.299, 0.114
	case "bt2020-ncl":
		kr, kb = 0.2627, 0.0593
	}
	luma, chroma, low := 219./255, 224./255, 16
	if full {
		luma, chroma, low = 1, 1, 0
	}
	fix := func(v float64) int { return int(math.Round(v * 65536)) }
	yr, yb := fix(kr*luma), fix(kb*luma)
	yg := fix(luma) - yr - yb
	ub, ur := fix(chroma/2), fix(-kr/(2*(1-kb))*chroma)
	ug := -ub - ur
	vr, vb := fix(chroma/2), fix(-kb/(2*(1-kr))*chroma)
	vg := -vr - vb
	base, middle := low<<16+1<<15, 128<<16+1<<15
	for y := range to[0].h {
		in := pic.Pix[y*pic.Stride:][:4*to[0].w]
		l, u, v := to[0].b[y*to[0].stride:][:to[0].w], to[1].b[y*to[1].stride:][:to[0].w], to[2].b[y*to[2].stride:][:to[0].w]
		for x := range l {
			p := in[4*x:][:4]
			r, g, b := int(p[0]), int(p[1]), int(p[2])
			l[x] = uint8((yr*r + yg*g + yb*b + base) >> 16)
			u[x] = uint8(min((ur*r+ug*g+ub*b+middle)>>16, 255))
			v[x] = uint8(min((vr*r+vg*g+vb*b+middle)>>16, 255))
		}
	}
}

// planesOf are the samples of s with so many bits, without alpha.
func planesOf[T uint8 | uint16](s frameSamples, bits int) (out [3]plane[T]) {
	base, depth := s.format, 8
	if i := strings.IndexByte(base, 'P'); i > 0 {
		depth = 10
		if strings.HasSuffix(base, "12") {
			depth = 12
		}
		base = base[:i]
	}
	x2, y2 := 2, 2
	switch strings.TrimSuffix(base, "A") {
	case "I420", "NV12":
	case "I422":
		y2 = 1
	case "I444":
		x2, y2 = 1, 1
	default:
		return out
	}
	r := s.r
	if r.Min.X < 0 || r.Min.Y < 0 || r.Empty() || r.Dx() > 1<<15 || r.Dy() > 1<<15 {
		return out
	}
	both := base == "NV12"
	for i := range out {
		x, y, w, h, at, step := r.Min.X, r.Min.Y, r.Dx(), r.Dy(), i, 1
		if i > 0 {
			x, y, w, h = x/x2, y/y2, (w+x2-1)/x2, (h+y2-1)/y2
			if both {
				at, step = 1, 2
			}
		}
		if depth > 8 {
			step *= 2
		}
		if at >= len(s.planes) {
			return [3]plane[T]{}
		}
		first, stride := s.planes[at][0]+x*step, s.planes[at][1]
		first += y * stride
		if both && i == 2 {
			first++
		}
		if first < 0 || stride < 0 || stride > 1<<28 || first+(h-1)*stride+(w-1)*step+(depth+7)/8 > len(s.b) {
			return [3]plane[T]{}
		}
		if same, ok := any(s.b[first:]).([]T); ok && step == 1 {
			out[i] = plane[T]{same, stride, w, h}
			continue
		}
		b := make([]T, w*h)
		for row := range h {
			in, to := s.b[first+row*stride:], b[row*w:][:w]
			for k := range to {
				if depth == 8 {
					to[k] = T(int(in[step*k]) << (bits - 8))
				} else {
					v := min(int(binary.LittleEndian.Uint16(in[step*k:])), 1<<depth-1)
					to[k] = T(v << max(bits-depth, 0) >> max(depth-bits, 0))
				}
			}
		}
		out[i] = plane[T]{b, w, w, h}
	}
	return out
}

// scale fills to with p: each sample is the mean of those it covers, or between
// the nearest if p is smaller. top is the largest there is.
func (p plane[T]) scale(to plane[T], top uint32) {
	if p.w == to.w && p.h == to.h {
		for y := range to.h {
			copy(to.b[y*to.stride:][:to.w], p.b[y*p.stride:][:p.w])
		}
		return
	}
	xs, ys := mixes(p.w, to.w), mixes(p.h, to.h)
	row := make([]uint32, to.w)
	for y, v := range ys {
		clear(row)
		for k, f := range v.f {
			if f == 0 {
				continue
			}
			in := p.b[(v.at+k)*p.stride:][:p.w]
			for x := range row {
				h := &xs[x]
				sum := uint32(0)
				for i, g := range h.f {
					sum += g * uint32(in[h.at+i])
				}
				row[x] += f * (sum >> 4)
			}
		}
		out := to.b[y*to.stride:][:to.w]
		for x, v := range row {
			out[x] = T(min((v+1<<19)>>20, top))
		}
	}
}

// mix is what goes into a sample: some from at on, in 4096ths.
type mix struct {
	at int
	f  []uint32
}

func mixes(from, to int) []mix {
	out := make([]mix, to)
	by := float64(from) / float64(to)
	for i := range out {
		p := &out[i]
		switch {
		case to == (from+1)/2: // as chroma is
			p.at, p.f = 2*i, []uint32{2048, 2048}
			if 2*i+1 >= from {
				p.f = []uint32{4096}
			}
		case by > 1:
			a, b := float64(i)*by, float64(i+1)*by
			p.at = int(a)
			left := uint32(4096)
			for k := p.at; k < from && float64(k) < b-1e-9; k++ {
				f := min(uint32(math.Round((min(b, float64(k+1))-max(a, float64(k)))/by*4096)), left)
				p.f = append(p.f, f)
				left -= f
			}
			p.f[len(p.f)-1] += left
		default:
			c := min(max((float64(i)+0.5)*by-0.5, 0), float64(from-1))
			p.at = min(int(c), max(from-2, 0))
			f := uint32((c - float64(p.at)) * 4096)
			p.f = []uint32{4096 - f, f}
			if from == 1 {
				p.f = []uint32{4096}
			}
		}
	}
	return out
}

// ---- Opus ---------------------------------------------------------------------

// soundSamples are an AudioData's.
type soundSamples struct {
	b                []byte
	format           string
	frames, channels int
}

// float is channel c of s as numbers from -1 to 1.
func (s soundSamples) float(c int) []float32 {
	name, apart := strings.CutSuffix(s.format, "-planar")
	size := map[string]int{"u8": 1, "s16": 2, "s32": 4, "f32": 4}[name]
	if size == 0 || c < 0 || c >= s.channels || s.frames <= 0 || s.frames > len(s.b)/size/s.channels {
		return nil
	}
	out := make([]float32, s.frames)
	at, step := c, s.channels
	if apart {
		at, step = c*s.frames, 1
	}
	whole := func(v, below, above float64) float32 {
		if v < 0 {
			return float32(v / below)
		}
		return float32(v / above)
	}
	for i := range out {
		b := s.b[(at+i*step)*size:]
		switch name {
		case "u8":
			out[i] = whole(float64(b[0])-128, 128, 127)
		case "s16":
			out[i] = whole(float64(int16(binary.LittleEndian.Uint16(b))), 1<<15, 1<<15-1)
		case "s32":
			out[i] = whole(float64(int32(binary.LittleEndian.Uint32(b))), 1<<31, 1<<31-1)
		case "f32":
			if v := math.Float32frombits(binary.LittleEndian.Uint32(b)); v == v {
				out[i] = min(max(v, -8), 8)
			}
		}
	}
	return out
}

// Chromium's encoder is libopus. It gives its sound 6.5 ms late, and says so in
// what goes before the packets. The one here is 2.5 ms late, so that 4 ms are
// left, which the way to 48 kHz needs too.
const (
	opusLate  = 312 // at 48 kHz
	delayHere = opusLate - 120
	opusPart  = 960
)

// soundEncoder makes packets as media/audio/audio_opus_encoder.cc does.
type soundEncoder struct {
	ask      soundAsk
	enc      *opus.Encoder
	rate     int // of the packets as Chromium has them: the input's if Opus has it, or 48000
	resample []*webaudio.Resampler
	wait     [][]float32 // samples that no packet has yet
	any      bool        // whether something came since the last flush
	base     float64     // when that began, in microseconds
	made     int         // frames that packets have since then
	up       [][]float32 // the last samples before the packet, for the filter
	filter   []float32
	silent   int // milliseconds without sound
	buf      []byte
}

func newSoundEncoder(a soundAsk) (*soundEncoder, error) {
	if a.channels < 1 || a.channels > 2 || a.rate <= 0 || a.parts < 1 || a.parts > 6 {
		return nil, errors.New("no such encoder")
	}
	s := &soundEncoder{ask: a, rate: 48000, wait: make([][]float32, a.channels), buf: make([]byte, 1500)}
	switch a.rate {
	case 8000, 12000, 16000, 24000:
		s.rate = a.rate
	}
	if a.rate != s.rate {
		for range a.channels {
			s.resample = append(s.resample, webaudio.NewResampler(float64(a.rate), float64(s.rate)))
		}
	}
	by := 48000 / s.rate
	s.filter = make([]float32, 2*delayHere+1)
	for i := range s.filter {
		t := float64(i - delayHere)
		if t == 0 {
			s.filter[i] = 1
		} else if by > 1 {
			x := math.Pi * t / float64(by)
			w := 0.42 + 0.5*math.Cos(math.Pi*t/(delayHere+1)) + 0.08*math.Cos(2*math.Pi*t/(delayHere+1))
			s.filter[i] = float32(math.Sin(x) / x * w)
		}
	}
	for range a.channels {
		s.up = append(s.up, make([]float32, 2*delayHere/by))
	}
	bitrate := a.bitrate
	if bitrate == 0 { // OPUS_AUTO
		bitrate = 3000 + s.rate*a.channels
	}
	kind := opus.ApplicationAudio
	switch a.application {
	case "voip":
		kind = opus.ApplicationVoIP
	case "lowdelay":
		kind = opus.ApplicationRestrictedLowDelay
	}
	var err error
	s.enc, err = opus.NewEncoder(opus.WithSampleRate(48000), opus.WithChannels(a.channels), opus.WithBitrate(min(max(bitrate, 6000), 510_000)),
		opus.WithVBR(!a.constant), opus.WithComplexity(min(max(a.complexity, 0), 10)), opus.WithApplication(kind))
	if err != nil {
		return nil, err
	}
	return s, s.enc.SetLossRate(min(max(a.loss, 0), 100))
}

func (s *soundEncoder) frames() int { return s.rate / 50 * s.ask.parts }

func (s *soundEncoder) encode(d soundSamples, at float64, say func(...any)) error {
	if d.channels != s.ask.channels {
		return errors.New("other channels")
	}
	if !s.any {
		s.any, s.base, s.made = true, at, 0
	}
	for c := range s.wait {
		x := d.float(c)
		if x == nil {
			return errors.New("no samples")
		}
		s.wait[c] = append(s.wait[c], x...)
	}
	return s.packets(false, say)
}

func (s *soundEncoder) flush(say func(...any)) error {
	if !s.any {
		return nil
	}
	late := opusLate * s.rate / 48000
	late = int(math.Ceil(float64(late) * float64(s.ask.rate) / float64(s.rate)))
	for c := range s.wait {
		s.wait[c] = append(s.wait[c], make([]float32, late)...)
	}
	err := s.packets(true, say)
	s.any = false
	for _, r := range s.resample {
		r.Reset()
	}
	return err
}

// packets makes those that there are samples for, or all.
func (s *soundEncoder) packets(all bool, say func(...any)) error {
	n := s.frames()
	needs := n
	if s.resample != nil {
		needs = s.resample[0].Needs(n)
	}
	x := make([][]float32, len(s.wait))
	for len(s.wait[0]) >= needs || all && len(s.wait[0]) > 0 {
		for c := range x {
			x[c] = make([]float32, n)
			if s.resample == nil {
				s.wait[c] = slices.Delete(s.wait[c], 0, copy(x[c], s.wait[c]))
				continue
			}
			s.resample[c].Fill(x[c], func(to []float32) {
				k := copy(to, s.wait[c])
				clear(to[k:])
				s.wait[c] = slices.Delete(s.wait[c], 0, k)
			})
		}
		if err := s.packet(x, say); err != nil {
			return err
		}
	}
	return nil
}

// packet writes one of x, at s.rate.
func (s *soundEncoder) packet(x [][]float32, say func(...any)) error {
	at := math.Trunc(s.base + 1e6/float64(s.rate)*float64(s.made))
	s.made += len(x[0])
	still := true
	for _, x := range x {
		still = still && !slices.ContainsFunc(x, func(v float32) bool { return v != 0 })
	}
	pcm := s.raise(x)
	var parts [][]byte
	for i := 0; i < len(pcm); i += opusPart * len(x) {
		n, err := s.enc.EncodeFloat32(pcm[i:][:opusPart*len(x)], s.buf)
		if err != nil {
			return err
		}
		parts = append(parts, slices.Clone(s.buf[:n]))
	}
	if s.ask.quiet && s.skips(still) {
		return nil
	}
	b, err := joinOpus(parts)
	if err != nil {
		return err
	}
	say("output", b, at)
	return nil
}

// skips is whether a packet needn't be sent, since silence goes on: from 200 ms
// on, for 400 ms at a time (decide_dtx_mode in opus_encoder.c).
func (s *soundEncoder) skips(still bool) bool {
	if !still {
		s.silent = 0
		return false
	}
	if s.silent += 20 * s.ask.parts; s.silent <= 200 {
		return false
	}
	if s.silent <= 600 {
		return true
	}
	s.silent = 200
	return false
}

// raise brings x to 48 kHz, with the channels in turn and delayHere later.
func (s *soundEncoder) raise(x [][]float32) []float32 {
	by := 48000 / s.rate
	out := make([]float32, len(x)*len(x[0])*by)
	for c, x := range x {
		all := append(s.up[c], x...)
		old := len(s.up[c])
		for i := range x {
			for f := range by {
				// The sample n is the sum of all[k] * filter[n - by*k].
				var sum float32
				if by == 1 {
					sum = all[old+i-delayHere]
				} else {
					for k, t := old+i, f; t < len(s.filter); k, t = k-1, t+by {
						if k < 0 {
							break
						}
						sum += all[k] * s.filter[t]
					}
				}
				out[(i*by+f)*len(s.up)+c] = sum
			}
		}
		s.up[c] = slices.Clone(all[len(all)-old:])
	}
	return out
}

// joinOpus makes one packet of some with the same configuration (RFC 6716, 3.2).
func joinOpus(parts [][]byte) ([]byte, error) {
	if len(parts) == 1 {
		return parts[0], nil
	}
	out := []byte{0, 0x80 | byte(len(parts))}
	for i, p := range parts {
		if len(p) == 0 || p[0]&3 != 0 || p[0] != parts[0][0] || len(p) > 1276 {
			return nil, errors.New("opus: packets that don't go together")
		}
		if n := len(p) - 1; i == len(parts)-1 {
		} else if n < 252 {
			out = append(out, byte(n))
		} else {
			out = append(out, byte(252+n&3), byte((n-252-n&3)>>2))
		}
	}
	out[0] = parts[0][0] | 3
	for _, p := range parts {
		out = append(out, p[1:]...)
	}
	return out, nil
}
