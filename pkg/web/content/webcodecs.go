package content

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"

	"godeep/pkg/mp4"
	"godeep/pkg/web/v8/value"
)

// WebCodecs (w3.org/TR/webcodecs): pages that decode by themselves, with the
// decoders of the player. webcodecs.js is what scripts see. Here is a queue
// for each decoder, and a goroutine that works it.

//go:embed webcodecs.js
var webcodecsJS string

// codecHost has the decoders that the page's scripts opened.
type codecHost struct {
	handler value.Value // webcodecs.js: (id, what, ...)
	open    map[int]*codecQueue
}

// codecJob is a piece of work for a decoder.
type codecJob struct {
	what  string // configure, decode or flush
	n     float64
	codec soundConfig
	data  []byte
}

type codecQueue struct {
	mu     sync.Mutex
	jobs   []codecJob
	wake   chan struct{}
	cancel context.CancelFunc
}

func (q *codecQueue) add(j codecJob) {
	q.mu.Lock()
	q.jobs = append(q.jobs, j)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *codecQueue) next(ctx context.Context) (codecJob, bool) {
	for {
		if ctx.Err() != nil {
			return codecJob{}, false
		}
		q.mu.Lock()
		if len(q.jobs) > 0 {
			j := q.jobs[0]
			q.jobs = q.jobs[1:]
			q.mu.Unlock()
			return j, true
		}
		q.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-q.wake:
		}
	}
}

// soundConfig is an AudioDecoderConfig.
type soundConfig struct {
	codec          string
	rate, channels int
	description    []byte
}

// startCodecs adds WebCodecs to the page's scripts.
func (p *Page) startCodecs() error {
	iso, ctx := p.Runtime.V8(), p.ctxOrBG()
	setup, err := iso.EvalInternal(ctx, webcodecsJS, "webcodecs.js")
	if err != nil {
		return err
	}
	h := &codecHost{open: map[int]*codecQueue{}}
	host := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		return p.codecCall(h, args), nil
	})
	h.handler, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host})
	if err != nil {
		return err
	}
	p.Runtime.Added("AudioData", "AudioDecoder", "EncodedAudioChunk")
	_, err = p.Runtime.Call("__codecClones", h.handler)
	return err
}

// bufferBytes is what an ArrayBuffer or a view of one holds, not copied.
func bufferBytes(v value.Value) []byte {
	if v.Obj() == nil {
		return nil
	}
	if b := v.Obj().ArrayBufferData(); b != nil {
		return b.Data
	}
	if t := v.Obj().TypedArrayData(); t != nil {
		if n, ok := t.Bounds(); ok {
			return t.Buffer.Data[t.ByteOffset:][:n*t.BytesPerElement]
		}
	}
	return nil
}

// codecCall is what webcodecs.js calls: [what, id, ...].
func (p *Page) codecCall(h *codecHost, args []value.Value) value.Value {
	none := value.Undefined()
	if len(args) < 2 {
		return none
	}
	num := func(i int) float64 {
		if i < len(args) {
			return args[i].ToNumber()
		}
		return 0
	}
	if args[0].Str() == "sound" { // whether there is a decoder for it
		return value.FromBool(p.soundCodec(args[1].Str()) != "")
	}
	id := int(num(1))
	q := h.open[id]
	switch what := args[0].Str(); what {
	case "configure": // [codec, rate, channels, description]
		if len(args) < 6 {
			return none
		}
		if q == nil {
			ctx, cancel := context.WithCancel(p.ctxOrBG())
			q = &codecQueue{wake: make(chan struct{}, 1), cancel: cancel}
			h.open[id] = q
			p.spawn(func(context.Context) { p.workCodec(ctx, h, id, q) })
		}
		q.add(codecJob{what: what, codec: soundConfig{p.soundCodec(args[2].Str()), int(num(3)), int(num(4)), slices.Clone(bufferBytes(args[5]))}})
	case "decode": // [bytes]
		if q != nil && len(args) > 2 {
			q.add(codecJob{what: what, data: slices.Clone(bufferBytes(args[2]))})
		}
	case "flush": // [number]
		if q != nil {
			q.add(codecJob{what: what, n: num(2)})
		}
	case "stop":
		if q != nil {
			q.cancel()
			delete(h.open, id)
		}
	}
	return none
}

// workCodec does the jobs of q until ctx ends.
func (p *Page) workCodec(ctx context.Context, h *codecHost, id int, q *codecQueue) {
	rt := p.Runtime
	tell := func(do func(say func(args ...value.Value))) {
		if ctx.Err() != nil {
			return
		}
		rt.Post(func() {
			if h.open[id] != q { // it was stopped
				return
			}
			do(func(args ...value.Value) {
				if _, err := rt.V8().Call(p.ctxOrBG(), h.handler, value.Undefined(), append([]value.Value{value.FromNumber(float64(id))}, args...)); err != nil {
					p.AddConsole("error", err.Error())
				}
			})
		})
	}
	fail := func(what string, err error) {
		tell(func(say func(...value.Value)) {
			say(value.FromString(what), value.FromString(err.Error()))
		})
	}
	var d *rawSound
	for {
		j, ok := q.next(ctx)
		if !ok {
			return
		}
		switch j.what {
		case "configure":
			var err error
			if d, err = openRawSound(j.codec); err != nil {
				fail("unsupported", err)
				return
			}
		case "decode":
			if d == nil {
				return
			}
			out, err := d.decode(j.data)
			if err != nil {
				fail("failed", err)
				return
			}
			tell(func(say func(...value.Value)) {
				say(value.FromString("decoded"), rt.V8().NewArrayBuffer(out.data), value.FromString(out.format),
					value.FromNumber(float64(out.rate)), value.FromNumber(float64(out.channels)), value.FromNumber(float64(out.frames)))
			})
		case "flush":
			tell(func(say func(...value.Value)) { say(value.FromString("flushed"), value.FromNumber(j.n)) })
		}
	}
}

// soundCodec is the kind of the sound that WebCodecs calls c, "" if nothing
// here decodes it.
func (p *Page) soundCodec(c string) string {
	switch low := strings.ToLower(c); low {
	case "ulaw", "alaw", "pcm-u8", "pcm-s16", "pcm-s24", "pcm-s32", "pcm-f32":
		return low
	}
	switch {
	case c == "opus", c == "vorbis", c == "flac":
		return c
	case isMP3Name(c):
		return "mp3"
	case strings.HasPrefix(c, "mp4a.") && p.mediaCodec(c) && !p.barred(c):
		return "aac"
	}
	return ""
}

// rawSound decodes sound for WebCodecs.
type rawSound struct {
	c     soundConfig
	d     soundDecoder // nil: of plain numbers, or AAC whose first frame hasn't come
	rate  float64
	order []int // where the decoder has the channels, in the order of AudioData
	adts  bool
}

// rawOut is what one chunk gave.
type rawOut struct {
	data                   []byte
	format                 string
	rate, channels, frames int
}

func openRawSound(c soundConfig) (*rawSound, error) {
	r := &rawSound{c: c, rate: float64(c.rate)}
	t := &mp4.Track{Kind: "soun", Rate: c.rate, Channels: c.channels, Config: c.description}
	switch c.codec {
	case "opus":
		t.Codec = "Opus"
	case "vorbis":
		t.Codec = "vorb"
	case "flac":
		t.Codec = "fLaC"
	case "mp3":
		t.Codec = "mp3"
	case "aac":
		if r.adts = len(c.description) == 0; r.adts {
			return r, nil
		}
		t.Codec = "mp4a"
	case "":
		return nil, errors.New("Unsupported config.")
	default:
		return r, nil
	}
	var err error
	r.d, r.rate, _, err = openSound(t)
	switch d := r.d.(type) {
	case *flacDecoder:
		if d != nil {
			d.plain = true
		}
	case *vorbisDecoder:
		r.order = fromCentre
	}
	if c.codec == "aac" {
		r.order = fromCentre
	}
	if err != nil {
		return nil, errors.New("Unsupported configuration. Check isConfigSupported() prior to calling configure().")
	}
	return r, nil
}

// fromCentre is where left, right, centre, the subwoofer and the others are
// among centre, left, right, the others, subwoofer, with 6 channels. With 3 to 5
// there is no subwoofer.
var fromCentre = []int{1, 2, 0, 5, 3, 4}

func (r *rawSound) decode(b []byte) (rawOut, error) {
	if r.adts {
		h, ok := readADTSHeader(b)
		if !ok || h.head > len(b) {
			return rawOut{}, errors.New("aac: not a frame")
		}
		if r.d == nil {
			var err error
			if r.d, r.rate, _, err = openSound(&mp4.Track{Kind: "soun", Codec: "mp4a", Config: h.config}); err != nil {
				return rawOut{}, err
			}
			r.order = fromCentre
		}
		b = b[h.head:]
	}
	if r.d == nil {
		return r.numbers(b), nil
	}
	pcm, err := r.d.Decode(b)
	if err != nil {
		return rawOut{}, err
	}
	if _, ok := r.d.(*vorbisDecoder); ok && len(pcm) == 5 && r.c.channels == 4 {
		pcm = pcm[1:] // its silent centre
	} else if n := len(pcm); r.order != nil && n > 2 {
		in := make([][]float32, 0, n)
		for _, at := range r.order {
			if at < n {
				in = append(in, pcm[at])
			}
		}
		pcm = append(in, pcm[min(n, len(r.order)):]...)
	}
	if r.c.channels == 1 && len(pcm) == 2 { // these decoders give one twice
		pcm = pcm[:1]
	}
	out := rawOut{format: "f32-planar", rate: int(decodedRate(r.d, r.rate)), channels: len(pcm)}
	if len(pcm) > 0 {
		out.frames = len(pcm[0])
	}
	for _, c := range pcm {
		for _, v := range c {
			out.data = binary.LittleEndian.AppendUint32(out.data, math.Float32bits(v))
		}
	}
	return out, nil
}

// numbers is b as it is, or in the next larger format that AudioData has.
func (r *rawSound) numbers(b []byte) rawOut {
	out, size := rawOut{rate: r.c.rate, channels: r.c.channels}, 1
	switch r.c.codec {
	case "pcm-s16":
		size = 2
	case "pcm-s24":
		size = 3
	case "pcm-s32", "pcm-f32":
		size = 4
	}
	out.frames = len(b) / size / r.c.channels
	b = b[:out.frames*r.c.channels*size]
	le := binary.LittleEndian
	switch r.c.codec {
	case "pcm-s24":
		out.format = "s32"
		for ; len(b) >= 3; b = b[3:] {
			out.data = append(out.data, 0, b[0], b[1], b[2])
		}
	case "ulaw", "alaw":
		law := muLaw
		if r.c.codec == "alaw" {
			law = aLaw
		}
		out.format = "s16"
		for _, v := range b {
			out.data = le.AppendUint16(out.data, uint16(int16(law(v)*32768)))
		}
	default:
		out.format, out.data = strings.TrimPrefix(r.c.codec, "pcm-"), b
	}
	return out
}
