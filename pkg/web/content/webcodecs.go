package content

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// WebCodecs (w3.org/TR/webcodecs): pages that decode by themselves, with the
// decoders of the player. webcodecs.js is what scripts see. Here is a queue
// for each decoder, and a goroutine that works it, and the sound. The pictures
// are in webvideo.go.

//go:embed webcapable.js
var webcapableJS string

//go:embed webcodecs.js
var webcodecsJS string

// codecHost has the decoders that the page's scripts opened.
type codecHost struct {
	handler value.Value // webcodecs.js: (id, what, ...)
	open    map[int]*codecQueue
}

// codecJob is a piece of work for a decoder.
type codecJob struct {
	what  string  // configure, decode or flush
	at    int     // the picture of a file, or whether that is complete
	n     float64 // a flush's number, or when the data is for, in microseconds
	codec codecConfig
	data  []byte
	piece piece // for a recorder
	enc   *encodeJob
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

// codecConfig is an AudioDecoderConfig or a VideoDecoderConfig.
type codecConfig struct {
	kind           string // sound or video
	codec          string
	rate, channels int
	description    []byte
}

// codecWork is a decoder that is open. What it decodes it gives to the say
// that it was opened with.
type codecWork interface {
	decode(ctx context.Context, j codecJob) error
	flush(ctx context.Context) error // gives what it still has
	close()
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
	h.handler, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, p.Runtime.Task()})
	if err != nil {
		return err
	}
	if setup, err = iso.EvalInternal(ctx, webvideoJS, "webvideo.js"); err != nil {
		return err
	}
	page, err := iso.Call(ctx, setup, value.Undefined(), []value.Value{host, h.handler})
	if err != nil {
		return err
	}
	if setup, err = iso.EvalInternal(ctx, webencodeJS, "webencode.js"); err != nil {
		return err
	}
	if _, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, h.handler, page}); err != nil {
		return err
	}
	if setup, err = iso.EvalInternal(ctx, webimageJS, "webimage.js"); err != nil {
		return err
	}
	if _, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, h.handler, page}); err != nil {
		return err
	}
	if _, err = p.Runtime.Call("__codecClones", h.handler); err != nil {
		return err
	}
	_, err = p.Runtime.Call("__videoFrames", page)
	if err != nil {
		return err
	}
	if _, err = p.Runtime.Call("__recording", page); err != nil {
		return err
	}
	if setup, err = iso.EvalInternal(ctx, webrecordJS, "webrecord.js"); err != nil {
		return err
	}
	_, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, h.handler, page})
	if err == nil {
		if setup, err = iso.EvalInternal(ctx, webcapableJS, "webcapable.js"); err == nil {
			_, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, h.handler, p.mediaEls.handler})
		}
	}
	if err == nil {
		err = p.startAudio(ctx, h.handler, page)
	}
	if err == nil {
		err = p.startFloat(ctx, h.handler, page)
	}
	p.Runtime.Added("AnalyserNode", "AudioBuffer", "AudioBufferSourceNode", "AudioContext", "AudioDestinationNode", "AudioListener", "AudioNode", "AudioParam", "AudioPlaybackStats", "AudioProcessingEvent", "AudioScheduledSourceNode", "AudioSinkInfo", "AudioParamMap", "AudioWorklet", "AudioWorkletNode", "Worklet", "BaseAudioContext", "BiquadFilterNode", "ChannelMergerNode", "ChannelSplitterNode", "ConstantSourceNode", "ConvolverNode", "DelayNode", "DynamicsCompressorNode", "GainNode", "IIRFilterNode", "MediaElementAudioSourceNode", "MediaStreamAudioDestinationNode", "MediaStreamAudioSourceNode", "OfflineAudioCompletionEvent", "OfflineAudioContext", "OscillatorNode", "PannerNode", "PeriodicWave", "ScriptProcessorNode", "StereoPannerNode", "WaveShaperNode",
		"AudioData", "AudioDecoder", "AudioEncoder", "BlobEvent", "CanvasCaptureMediaStreamTrack", "EncodedAudioChunk", "EncodedVideoChunk", "ImageDecoder", "ImageTrack", "ImageTrackList", "MediaRecorder", "PictureInPictureEvent", "PictureInPictureWindow", "RemotePlayback", "VideoColorSpace", "VideoDecoder", "VideoEncoder", "VideoFrame")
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
	id := int(num(1))
	q := h.open[id]
	switch what := args[0].Str(); what {
	case "file type": // [type] -> whether pictures of it can be read
		return value.FromBool(len(args) > 2 && p.pictureKind(args[2].Str()) != "")
	case "plays": // [type] -> whether it does for sure
		return value.FromBool(len(args) > 2 && p.mediaType(args[2].Str()) == "probably")
	case "sound": // [codec] -> 0 if that names nothing, 1 for what isn't decoded, or 2
		if len(args) < 3 {
			return none
		}
		switch c := args[2].Str(); {
		case p.soundCodec(c) != "" || iamfName.MatchString(c): // Chromium says yes to that, and fails
			return value.FromNumber(2)
		case soundNames[c]:
			return value.FromNumber(1)
		}
		return value.FromNumber(0)
	case "configure": // [sound or video, codec, description, rate, channels]
		if len(args) < 5 {
			return none
		}
		if q == nil {
			ctx, cancel := context.WithCancel(p.ctxOrBG())
			q = &codecQueue{wake: make(chan struct{}, 1), cancel: cancel}
			h.open[id] = q
			p.spawn(func(context.Context) { p.workCodec(ctx, h, id, q) })
		}
		q.add(codecJob{what: what, codec: codecConfig{args[2].Str(), args[3].Str(), int(num(5)), int(num(6)), slices.Clone(bufferBytes(args[4]))}})
	case "decode": // [bytes, microseconds]
		if q != nil && len(args) > 2 {
			q.add(codecJob{what: what, n: num(3), data: slices.Clone(bufferBytes(args[2]))})
		}
	case "flush": // [number]
		if q != nil {
			q.add(codecJob{what: what, n: num(2)})
		}
	case "file": // [type, how: -1, 0 still, 1 moving; whether colors stay]: opens one
		if len(args) < 5 || q != nil {
			return none
		}
		ctx, cancel := context.WithCancel(p.ctxOrBG())
		q = &codecQueue{wake: make(chan struct{}, 1), cancel: cancel}
		h.open[id] = q
		f := &pictureFile{kind: p.pictureKind(args[2].Str()), how: int(num(3)), plain: num(4) != 0}
		p.spawn(func(context.Context) { p.workPictures(ctx, h, id, q, f) })
	case "more", "look", "show", "again": // [number, number, bytes]
		if q != nil && len(args) > 3 {
			j := codecJob{what: what, n: num(2), at: int(num(3))}
			if len(args) > 4 {
				j.data = slices.Clone(bufferBytes(args[4]))
			}
			q.add(j)
		}
	case "record":
		p.record(h, id, args[2:])
	case "record pause", "record resume", "record take", "record stop":
		if q != nil {
			q.add(codecJob{what: strings.Replace(what[len("record "):], "stop", "end", 1)})
		}
	case "canvas": // [canvas, pictures a second] -> their source
		if n := p.nodeOf(args); n != nil {
			return value.FromString(p.captureCanvas(n, num(3)))
		}
	case "canvas frame": // [source]
		if len(args) > 2 {
			p.canvasFrame(args[2].Str())
		}
	case "media", "media foreign": // [element] -> the sources of its picture and its sound; whether it is another site's
		n := p.nodeOf(args)
		if n == nil || p.mediaEls == nil {
			return none
		}
		for _, pl := range p.mediaEls.players {
			if pl.node != n {
				continue
			}
			if what != "media" {
				return value.FromBool(pl.foreign != nil && pl.foreign())
			}
			video, sound := p.captureMedia(pl)
			return value.FromArray(value.NewArray([]value.Value{value.FromString(video), value.FromString(sound)}, p.Runtime.V8().ArrayProto()))
		}
	case "encode video", "encode sound", "encode picture", "encode samples", "encode flush":
		p.encodeCall(h, what, id, args[2:])
	case "stop":
		if q != nil {
			q.cancel()
			delete(h.open, id)
		}
	default:
		if len(args) > 2 {
			return p.videoCall(what, args[2:])
		}
	}
	return none
}

// codecSay returns what sends messages to webcodecs.js for q: words, numbers, and
// bytes, which it keeps.
func (p *Page) codecSay(ctx context.Context, h *codecHost, id int, q *codecQueue) func(...any) {
	rt := p.Runtime
	return func(what ...any) {
		if ctx.Err() != nil {
			return
		}
		rt.Post(func() {
			if h.open[id] != q { // it was stopped
				return
			}
			args := []value.Value{value.FromNumber(float64(id))}
			for _, v := range what {
				switch v := v.(type) {
				case string:
					args = append(args, value.FromString(v))
				case []byte:
					args = append(args, rt.V8().NewArrayBuffer(v))
				case int:
					args = append(args, value.FromNumber(float64(v)))
				case int64:
					args = append(args, value.FromNumber(float64(v)))
				case float64:
					args = append(args, value.FromNumber(v))
				}
			}
			if _, err := rt.V8().Call(p.ctxOrBG(), h.handler, value.Undefined(), args); err != nil {
				p.AddConsole("error", err.Error())
			}
		})
	}
}

// workCodec does the jobs of q until ctx ends.
func (p *Page) workCodec(ctx context.Context, h *codecHost, id int, q *codecQueue) {
	say := p.codecSay(ctx, h, id, q)
	var d codecWork
	defer func() {
		if d != nil {
			d.close()
		}
	}()
	for {
		j, ok := q.next(ctx)
		if !ok {
			return
		}
		switch j.what {
		case "configure":
			if d != nil {
				if err := d.flush(ctx); err != nil {
					say("failed", err.Error())
					return
				}
				d.close()
				d = nil
			}
			var err error
			if j.codec.kind == "video" {
				var v *rawVideo
				if v, err = p.openRawVideo(j.codec, say); err == nil {
					d = v
				}
			} else {
				j.codec.codec = p.soundCodec(j.codec.codec)
				var s *rawSound
				if s, err = openRawSound(j.codec, say); err == nil {
					d = s
				}
			}
			if err != nil {
				say("unsupported", err.Error())
				return
			}
		case "decode":
			if d == nil {
				return
			}
			say("decoding")
			if err := d.decode(ctx, j); err != nil {
				say("failed", err.Error())
				return
			}
			say("decoded")
		case "flush":
			if d != nil {
				if err := d.flush(ctx); err != nil {
					say("failed", err.Error())
					return
				}
			}
			say("flushed", j.n)
		}
	}
}

// soundNames are those that Chromium knows besides (media/base/mime_util_internal.cc).
var soundNames = map[string]bool{}

func init() {
	for _, c := range strings.Fields("mp4a.66 mp4a.67 mp4a.68 mp4a.40.2 mp4a.40.02 mp4a.40.5 mp4a.40.05 mp4a.40.29 mp4a.40.42 " +
		"ac-3 mp4a.a5 mp4a.A5 ec-3 mp4a.a6 mp4a.A6 dtsc mp4a.a9 mp4a.A9 dtse mp4a.ac mp4a.AC dtsx mp4a.b2 mp4a.B2 ac-4 mp4a.ae mp4a.AE") {
		soundNames[c] = true
	}
}

var iamfName = regexp.MustCompile(`^iamf\.\d{3}\.\d{3}\.(Opus|mp4a\.40\.2|fLaC|ipcm)$`)

// soundCodec is the kind of the sound that WebCodecs calls c, "" if nothing
// here decodes it.
func (p *Page) soundCodec(c string) string {
	switch low := strings.ToLower(c); low {
	case "ulaw", "alaw", "pcm-u8", "pcm-s16", "pcm-s24", "pcm-s32", "pcm-f32":
		return low
	}
	switch {
	case c == "Opus", c == "fLaC", c == "vorbis", c == "opus", c == "flac":
		return strings.ToLower(c)
	case c == "mp3", c == "mp4a.69", c == "mp4a.6B":
		return "mp3"
	case soundNames[c] && strings.HasPrefix(c, "mp4a.") && p.mediaCodec(c) && !p.barred(c):
		return "aac"
	}
	return ""
}

// rawSound decodes sound for WebCodecs.
type rawSound struct {
	say   func(...any)
	c     codecConfig
	d     soundDecoder // nil: of plain numbers, or AAC whose first frame hasn't come
	rate  float64
	order []int // where the decoder has the channels, in the order of AudioData
	adts  bool

	// Sound goes on from the first chunk's time, whatever the others say
	// (media/base/audio_discard_helper.cc).
	track *mp4.Track // what d is for, nil if it needs nothing
	begun bool
	base  float64 // microseconds
	made  int     // frames since then
	skip  int     // frames that are left out: what an Opus encoder began with
}

// rawOut is what one chunk gave.
type rawOut struct {
	data                   []byte
	format                 string
	rate, channels, frames int
}

func openRawSound(c codecConfig, say func(...any)) (*rawSound, error) {
	r := &rawSound{c: c, say: say, rate: float64(c.rate)}
	t := &mp4.Track{Kind: "soun", Rate: c.rate, Channels: c.channels, Config: c.description}
	switch c.codec {
	case "opus":
		t.Codec = "Opus"
		if h := c.description; len(h) >= 19 && int(h[9]) != c.channels {
			return nil, errors.New("opus: a description for other channels")
		}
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
		return nil, errors.New("no decoder for it")
	default:
		return r, nil
	}
	var err error
	r.track = t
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
		return nil, err
	}
	return r, nil
}

// fromCentre is where left, right, centre, the subwoofer and the others are
// among centre, left, right, the others, subwoofer, with 6 channels. With 3 to 5
// there is no subwoofer.
var fromCentre = []int{1, 2, 0, 5, 3, 4}

// flush has the next chunk begin anew.
func (r *rawSound) flush(context.Context) error {
	if r.track != nil && r.begun {
		d, _, _, err := openSound(r.track)
		if err != nil {
			return err
		}
		if f, ok := d.(*flacDecoder); ok {
			f.plain = true
		}
		r.d = d
	}
	r.begun = false
	return nil
}

func (r *rawSound) close() {}

// timed is when the next frames are for, and leaves out those of out that nobody
// is to hear.
func (r *rawSound) timed(out *rawOut) float64 {
	now := func() float64 { return r.base + math.Trunc(float64(r.made)*1e6/float64(out.rate)) }
	if n := min(r.skip, out.frames); n > 0 {
		r.skip -= n
		if now() < 0 {
			r.made += n
		}
		out.data = out.data[n*len(out.data)/out.frames:]
		out.frames -= n
	}
	at := now()
	r.made += out.frames
	return at
}

func (r *rawSound) decode(_ context.Context, j codecJob) error {
	if !r.begun {
		r.begun, r.base, r.made, r.skip = true, j.n, 0, 0
		if h := r.c.description; r.c.codec == "opus" && len(h) >= 19 {
			r.skip = int(binary.LittleEndian.Uint16(h[10:]))
		}
	}
	out, err := r.sound(j.data)
	if err != nil || out.frames == 0 {
		if _, ok := r.d.(*vorbisDecoder); ok && r.base < 0 && r.made == 0 {
			r.begun = false // the first that is heard says when, as in Chromium
		}
		return err
	}
	if at := r.timed(&out); out.frames > 0 {
		r.say("output", out.data, at, out.format, out.rate, out.channels, out.frames)
	}
	return err
}

func (r *rawSound) sound(b []byte) (rawOut, error) {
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
	if _, ok := r.d.(*opusDecoder); ok { // Chromium's has the channels in turn
		out.format = "f32"
		for i := range out.frames {
			for _, c := range pcm {
				out.data = binary.LittleEndian.AppendUint32(out.data, math.Float32bits(c[i]))
			}
		}
		return out, nil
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
