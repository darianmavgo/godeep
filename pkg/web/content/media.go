package content

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/puremedia/aac"
	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/layout"
	"github.com/darianmavgo/gomium/web/v8/value"
	"github.com/darianmavgo/puremedia/webm"
	"github.com/darianmavgo/puremedia/yuv"
)

// Media playback for <video> and <audio>: media.js is what scripts see
// (MediaSource and HTMLMediaElement), this file is the player. One
// mediaPlayer belongs to each element that was given something to play. The
// page's goroutine moves it on in Page.Tick and fires its events; one
// goroutine decodes pictures ahead, and one hands sound to Options.Sound.

//go:embed media.js
var mediaJS string

//go:embed tracks.js
var tracksJS string

// SoundFunc plays the stereo sound that next returns, at soundRate samples a
// second, until next reports false or ctx ends.
type SoundFunc func(ctx context.Context, next func() (left, right float64, ok bool)) error

// VideoDecoder decodes one stream and gives its pictures, in the order to
// show them, to the function it was opened with.
type VideoDecoder interface {
	DecodeAt(ctx context.Context, sample []byte, at time.Duration) error
	Flush(ctx context.Context) error
	Close()
}

// VideoDecoderFunc opens a decoder for a track (avc1), usually hardware.
type VideoDecoderFunc func(t *mp4.Track, show func(*yuv.Image) error) (VideoDecoder, error)

const (
	soundRate = 48000
	// gapAllowed is how far apart two samples may be and still be one range.
	gapAllowed = 100 * time.Millisecond
	// A picture is shown even when the next one is due, if that has been so
	// for less than this. With as many pictures as the screen has frames, they
	// would else come none and two at a time.
	pictureLate = 5 * time.Millisecond
	// framesAhead is how many pictures wait to be shown.
	framesAhead = 4
	// The most coded data one SourceBuffer keeps (media/base/demuxer_memory_limit.h).
	// Past it, what was shown over keepBehind ago goes; if that isn't enough
	// an append fails with QuotaExceededError and the page tries again later.
	// These are the bounds of any mode; see most.
	maxVideoBuffer = 150 << 20
	maxAudioBuffer = 12 << 20
	keepBehind     = 10 * time.Second
)

// mediaHost is a page's media state. Only the page's goroutine uses it.
type mediaHost struct {
	handler value.Value // media.js: (element, type, message)
	els     map[int]value.Value
	players map[int]*mediaPlayer // by element
	sources map[int]*mediaPlayer
	bufs    map[int]*mediaBuffer
	last    int             // the last id given out
	refused map[string]bool // types that were told of
	rings   map[int]*keyRing
	ringOf  map[int]*keyRing // by element
}

// mediaSample is one coded picture or piece of sound.
type mediaSample struct {
	track       *mp4.Track
	decode, end time.Duration // of decoding: end is where the next one begins
	show        time.Duration
	lead        time.Duration // how much earlier a range that it begins does: the sound's or the picture's first of the same segment
	key         bool
	discard     time.Duration // of the decoded sound's end
	data        []byte
	crypt       *mp4.Crypt // nil: data isn't encrypted
}

// mediaBuffer is a SourceBuffer.
type mediaBuffer struct {
	pl      *mediaPlayer
	audio   bool
	init    []byte // the last initialization segment
	pending []byte // the start of a box whose end was not appended yet
	offset  time.Duration
	webm    *webm.Demuxer // of a WebM stream
	skip    int64         // bytes still to come that nobody needs
	appending
	fed  bool         // something was appended
	mate *mediaBuffer // the sound, if the segments have both

	// Guarded by pl.mu:
	track   *mp4.Track
	samples []mediaSample // by decode time
	size    int
	ranges  []time.Duration // cached: start, end, start, end...
	lock    lock
}

// mediaPicture is a video's current frame as a replaced element's image. Its
// size is the video's; ForRect gives the pixels.
type mediaPicture struct {
	size  image.Point
	frame *image.NRGBA
	pl    *mediaPlayer
}

// playedSound is one call of the SoundFunc.
type playedSound struct {
	stop context.CancelFunc
	done chan error
}

type mediaFrame struct {
	size image.Point // of the video, which img can be smaller than
	at   time.Duration
	img  *image.NRGBA
}

// mediaPlayer plays one element.
type mediaPlayer struct {
	id     int
	node   *dom.Node
	cancel context.CancelFunc
	sound  SoundFunc
	open   VideoDecoderFunc
	noVP9  bool // open is not to have it (Options.NoVP9)
	spawn  func(func(context.Context))
	delay  time.Duration        // from when sound is asked for until it is heard
	clock  func() time.Duration // delay by the speakers' clock; can be nil
	ctx    context.Context

	mu        sync.Mutex
	wake      *sync.Cond // something the decoder waits for changed
	closed    bool
	bufs      []*mediaBuffer
	duration  time.Duration // -1: not known
	eos       bool          // endOfStream, or a whole file
	lengthSet bool          // the page said how long it is
	fed       bool          // something was appended since the last progress event
	waits     bool          // for text tracks
	long      float64       // that length, as it was said
	live      []float64     // setLiveSeekableRange: from, to
	broken    bool          // the element has an error
	saidPlays bool          // and the page heard "playing" since, though it stands still
	keys      *keyRing      // of the element's MediaKeys
	met       []string      // of keys that streams need, to tell the page
	toldShut  bool
	sealed    bool // an encrypted MP4 file, which doesn't play
	cut       bool // the file ends before the time it names, which is played to

	// The clock: base at since, moving while running.
	base    time.Duration
	since   time.Time
	running bool
	rate    float64
	pull    float64 // how much faster it goes than that, to stay with the sound
	bends   bool    // the pitch changes with the rate
	volume  float64 // 0 when muted

	gen    int          // counts seeks
	frames []mediaFrame // decoded, to be shown
	spare  []*image.NRGBA
	want   image.Point // the pixels the page draws the video with
	err    error
	noFile bool // err is from before anything could play
	later  bool // err is that the file is too long to load before it is played
	// resting: only the length and the first picture are wanted, until the
	// element plays or seeks. It holds no decoder then.
	resting bool

	shown, dropped int
	heard, seen    int // bytes of sound and of pictures that were decoded

	// Only the page's goroutine:
	paused, seeking, ended bool
	seekTold, seekShown    bool        // the seeking event was fired; its picture is up
	loaded                 bool        // loadeddata was fired
	size                   image.Point // of the picture that is shown
	toldProgress           time.Time
	ready                  int
	told                   time.Time     // of the last timeupdate
	toldLength             time.Duration // of the last durationchange
	pic                    *mediaPicture
	stale                  bool // pic is from resting: the decoder begins again
	late                   late
	showUntil              time.Time    // the controls, while it plays
	playing                *playedSound // nil: no sound is on
	soundAt                time.Time    // when to try again after the sound failed
	soundErr               string       // the failure last told
	foreign                func() bool  // whether a loaded file is another site's; nil: it isn't

	// Of a worker's MediaSource (mediafar.go):
	page  *Page  // which has the element
	leave func() // tells the worker that it no longer plays

	keyed, keyPaused bool // it gets the media keys; it was paused when last looked at (mediasession.go)

	taps  []mediaTap // guarded by mu too (webrecord.go)
	notes mediaNotes
	log   *MediaPlayer // for the Media panel

	fileSize  int64 // 0: not known, or no file; guarded by mu
	fileParts bool  // it can be had in parts
}

// ForRect returns the frame for drawing it at r, and has the next ones decoded
// to that size.
func (m *mediaPicture) ForRect(r image.Rectangle) image.Image {
	m.pl.mu.Lock()
	defer m.pl.mu.Unlock()
	m.pl.drawn(m, r)
	return m.frame
}

func (m *mediaPicture) Bounds() image.Rectangle { return image.Rectangle{Max: m.size} }

// Frame is the frame itself, which can be smaller than the video.
func (m *mediaPicture) Frame() image.Image { return m.frame }

func (m *mediaPicture) ColorModel() color.Model { return color.NRGBAModel }
func (m *mediaPicture) Opaque() bool            { return true }
func (m *mediaPicture) At(x, y int) color.Color {
	b := m.frame.Rect
	return m.frame.At(x*b.Dx()/m.size.X, y*b.Dy()/m.size.Y)
}

// startMedia adds media playback to the page's scripts.
func (p *Page) startMedia() error {
	iso := p.Runtime.V8()
	h := &mediaHost{els: map[int]value.Value{}, players: map[int]*mediaPlayer{}, sources: map[int]*mediaPlayer{}, bufs: map[int]*mediaBuffer{}}
	ctx := p.ctxOrBG()
	setup, err := iso.EvalInternal(ctx, mediaJS, "media.js")
	if err != nil {
		return err
	}
	tracks, err := iso.EvalInternal(ctx, tracksJS, "tracks.js")
	if err != nil {
		return err
	}
	encrypted, err := iso.EvalInternal(ctx, encryptedJS, "encrypted.js")
	if err != nil {
		return err
	}
	host := value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		return p.mediaCall(h, args)
	})
	h.handler, err = iso.Call(ctx, setup, value.Undefined(), []value.Value{host, tracks, encrypted, value.FromNative(func(context.Context, value.Value, []value.Value) (value.Value, error) {
		var b [16]byte
		_, _ = rand.Read(b[:])
		b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
		return value.FromString(fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])), nil
	}), p.Runtime.Task(), p.Runtime.FetchTrack()})
	if err != nil {
		return err
	}
	if _, err := p.Runtime.Call("__onMedia", h.handler); err != nil {
		return err
	}
	if _, err := p.Runtime.Call("__ownHeard"); err != nil {
		return err
	}
	p.mediaEls = h
	p.Runtime.Added("HTMLMediaElement", "HTMLVideoElement", "HTMLAudioElement", "HTMLTrackElement", "MediaError", "MediaEncryptedEvent", "MediaKeyMessageEvent", "MediaKeySession", "MediaKeyStatusMap", "MediaKeySystemAccess", "MediaKeys", "MediaSource",
		"MediaSourceHandle", "SourceBuffer", "SourceBufferList", "TextTrack", "TextTrackCue", "TextTrackCueList", "TextTrackList",
		"TimeRanges", "VTTCue")
	return nil
}

// mediaCall is what media.js calls.
func (p *Page) mediaCall(h *mediaHost, args []value.Value) (value.Value, error) {
	if len(args) < 2 {
		return value.Undefined(), nil
	}
	num := func(i int) float64 {
		if i >= len(args) {
			return math.NaN()
		}
		return args[i].ToNumber()
	}
	on := func(i int) bool { return i < len(args) && args[i].Kind() == value.KindBool && args[i].Bool() }
	bytes := func(i int) []byte {
		if i >= len(args) || args[i].Obj() == nil {
			return nil
		}
		if b := args[i].Obj().ArrayBufferData(); b != nil {
			return b.Data
		}
		if v := args[i].Obj().TypedArrayData(); v != nil {
			if n, ok := v.Bounds(); ok {
				return v.Buffer.Data[v.ByteOffset:][:n*v.BytesPerElement]
			}
		}
		return nil
	}
	// Not only for media: images, scripts, style sheets and frames load them
	// too.
	switch args[0].Str() {
	case "ring", "ring+", "ring-", "keys":
		return value.FromNumber(float64(h.keyCall(args[0].Str(), int(num(1)), num, bytes))), nil
	case "mayKeys":
		enabled := !p.noKeys
		if enabled && p.fetcher != nil && p.fetcher.Mode().Get("preference.webkit.webprefs.encrypted_media_enabled") == "false" {
			enabled = false
		}
		return value.FromBool(enabled), nil
	case "float": // [what, element]: float.js
		if len(args) > 3 && (p.float != nil || p.openFloat != nil) {
			return p.tellFloat(args[2].Str(), args[3]), nil
		}
		return value.FromBool(false), nil
	case "blob":
		if p.fetcher != nil && len(args) > 4 {
			if p.blobs == nil {
				p.blobs = map[string]bool{}
			}
			p.blobs[args[2].Str()] = true
			p.fetcher.PutBlob(args[2].Str(), args[3].Str(), bytes(4))
		}
		return value.Undefined(), nil
	case "captured":
		if c := p.captures.get(args[1].Str()); c != nil {
			return value.FromNumber(float64(c.frames.Load())), nil
		}
		return value.FromNumber(0), nil
	case "unblob":
		if u := args[2].Str(); p.blobs[u] {
			delete(p.blobs, u)
			p.fetcher.DropBlob(u)
		}
		return value.Undefined(), nil
	}
	// Lists go back in the empty array that media.js passes last.
	fill := func(out ...value.Value) (value.Value, error) {
		a := args[len(args)-1]
		if a.Arr() == nil {
			return value.Undefined(), errors.New("media: no array to fill")
		}
		a.Arr().Elements = append(a.Arr().Elements[:0], out...)
		return a, nil
	}
	list := func(r []time.Duration) (value.Value, error) {
		out := make([]value.Value, len(r))
		for i, d := range r {
			out[i] = value.FromNumber(inSeconds(d))
		}
		return fill(out...)
	}
	none := value.Undefined()
	id := int(num(1))
	switch op := args[0].Str(); op {
	case "part": // of the controls that is at a point, and how far along the time line
		n := p.JSDOM.Node(id)
		p.boxIndex() // lays out what changed
		if b := layout.FindBox(p.lastBox, n); b != nil && b.MediaFace != nil {
			kind, along := b.MediaPartAt(num(2), num(3))
			return value.FromString(kind + " " + strconv.FormatFloat(along, 'f', 6, 64)), nil
		}
		return value.FromString(""), nil
	case "menu": // [menu, id, items, element, whether it is a list to pick from]
		if len(args) > 4 {
			if _, ok := h.els[id]; !ok {
				h.els[id] = args[3]
			}
			p.showPlayerMenu(p.JSDOM.Node(id), id, args[2].Str(), on(4))
		}
		return none, nil
	case "muted": // before there is a player
		if n := p.JSDOM.Node(id); n != nil && h.players[id] == nil {
			n.Media = &dom.Media{Muted: on(2)}
			p.frameDirty = true
		}
		return none, nil
	case "looks": // what :playing and the like ask about
		if n := p.JSDOM.Node(id); n != nil {
			p.mediaLooks(n, dom.State(num(2))*dom.Plays)
		}
		return none, nil
	case "hold": // the page's load event waits for a video to begin
		p.holdLoad(id)
		return none, nil
	case "wait": // it doesn't play before its text tracks are there
		if pl := h.players[id]; pl != nil {
			pl.mu.Lock()
			pl.waits = on(2)
			pl.mu.Unlock()
		}
		return none, nil
	case "cues": // the subtitles that show over it now
		p.showCues(p.JSDOM.Node(id), args[2].Str())
		return none, nil
	case "type":
		answer := p.mediaType(args[1].Str())
		if len(args) > 2 && args[2].Truthy() {
			answer = p.streamType(args[1].Str())
		}
		if t := args[1].Str(); p.mediaLog != nil && answer == "" && !h.refused[t] && len(h.refused) < 12 {
			if h.refused == nil {
				h.refused = map[string]bool{}
			}
			h.refused[t] = true
			p.mediaLog(fmt.Sprintf("video: can't play %.120q", t))
		}
		return value.FromString(answer), nil
	case "id":
		v, err := p.Runtime.Call("__idOf", args[1])
		if err != nil {
			return none, err
		}
		id = toIntAny(v)
		h.els[id] = args[1]
		return value.FromNumber(float64(id)), nil
	case "open":
		h.last++
		pl := &mediaPlayer{id: id, node: p.JSDOM.Node(id), sound: p.sound, open: p.videoDecoder, noVP9: p.noVP9, spawn: p.spawn, delay: p.soundDelay, clock: p.soundClock, duration: -1, toldLength: -1,
			rate: num(4), bends: on(5), volume: num(2), paused: true, page: p}
		pl.sound, pl.keys = p.soundOf(pl), h.ringOf[id]
		if on(3) {
			pl.volume = 0
		}
		pl.wake = sync.NewCond(&pl.mu)
		pl.notes.start(p.mediaLog, h.last)
		if pl.log = p.mediaOpened(pl.node); len(args) > 6 && args[6].Str() != "" {
			pl.log.loads(args[6].Str())
		}
		h.players[id], h.sources[h.last] = pl, pl
		ctx, cancel := context.WithCancel(p.ctxOrBG())
		pl.ctx, pl.cancel = ctx, cancel
		context.AfterFunc(ctx, pl.close)
		p.spawn(func(context.Context) { pl.decode(ctx) })
		return value.FromNumber(float64(h.last)), nil
	case "close":
		if pl := h.players[id]; pl != nil {
			pl.end()
			pl.log.closed()
			if pl.node != nil {
				var left *dom.Media
				if was := pl.node.Media; was != nil && was.Cues != nil {
					left = &dom.Media{Cues: was.Cues}
				}
				pl.node.Media = left
			}
			delete(h.players, id)
			for s, q := range h.sources {
				if q == pl {
					delete(h.sources, s)
				}
			}
			if pl.pic != nil && p.picture(pl.node) == image.Image(pl.pic) {
				p.dropPicture(pl.node)
				p.boxDirty, p.frameDirty = true, true
			}
		}
		return none, nil
	case "inside": // a worker that may have a MediaSource
		return value.FromBool(p.self != nil && !p.self.shared && p.self.sw == nil), nil
	case "quiet": // nothing may play now
		return value.FromBool(p.quiet && p.away), nil
	case "may": // it play sound by itself
		return value.FromNumber(float64(p.maySound())), nil
	case "loud": // there is sound to hear, and no small picture with it
		pl := h.players[id]
		if pl == nil {
			return value.FromBool(false), nil
		}
		pl.mu.Lock()
		defer pl.mu.Unlock()
		return value.FromBool(pl.audible() && (pl.stream(false) == nil || pl.size.X >= 200 && pl.size.Y >= 140)), nil
	case "heard":
		if p.onHeard != nil {
			p.onHeard()
		}
		return none, nil
	case "handle":
		return value.FromNumber(float64(p.giveMedia())), nil
	case "add", "file", "load", "duration", "eos", "latest", "live", "broken", "far", "attach":
		pl := h.sources[id]
		if pl == nil {
			return none, errors.New("the MediaSource is closed")
		}
		switch op {
		case "add":
			h.last++
			mime := strings.TrimSpace(strings.ToLower(args[2].Str()))
			b := &mediaBuffer{pl: pl, audio: strings.HasPrefix(mime, "audio/"), webm: demuxerFor(mime)}
			b.group, b.mime, b.codecs, b.raw = &frameGroup{}, mime, codecsOf(mime), rawKind(mime)
			b.group.sequence = b.raw != ""
			h.bufs[h.last] = b
			pl.notes.add("format %.120q", mime)
			pl.mu.Lock()
			pl.bufs = append(pl.bufs, b)
			pl.mu.Unlock()
			return value.FromNumber(float64(h.last)), nil
		case "file":
			pl.log.state("kStarting")
			file := append([]byte(nil), bytes(2)...)
			pl.fileSize, pl.fileParts = int64(len(file)), true
			if err := pl.file(file); err != nil {
				pl.notes.add("error: %s", err)
				pl.log.failed(noFileMessage(err), err)
				return none, errors.New(noFileMessage(err))
			}
		case "load":
			dest := "video"
			from := p.from(pl.node)
			from.by = p.startedBy(pl.node, false)
			if pl.node != nil {
				dest = pl.node.Tag
			}
			get, err := p.mediaGetter(args[2].Str(), from, dest)
			if err != nil {
				return none, err
			}
			base, f := p.Base, &mediaFile{get: get, ctx: pl.ctx, limit: int64(p.fetcher.MaxBody())}
			rest := on(3)
			if rest {
				f.most = restingFile
			}
			pl.mu.Lock() // the decoder has begun
			pl.resting = rest
			pl.mu.Unlock()
			pl.foreign = func() bool {
				u, err := url.Parse(f.url)
				return err != nil || !fetch.SameOrigin(base, u)
			}
			if from.cors {
				pl.foreign = nil // or it would not have come
			}
			p.spawn(func(context.Context) {
				if err := pl.load(pl.ctx, f); err != nil && pl.ctx.Err() == nil {
					pl.mu.Lock()
					pl.err, pl.noFile, pl.later = err, len(pl.bufs) == 0, errors.Is(err, fetch.ErrTooLong)
					pl.mu.Unlock()
				}
			})
		case "duration":
			pl.mu.Lock()
			defer pl.mu.Unlock()
			if len(args) > 2 {
				past := pl.now() > seconds(num(2))
				pl.lengthSet = true
				pl.duration, pl.long = seconds(num(2)), num(2)
				return value.FromBool(past), nil
			}
			return value.FromNumber(pl.length()), nil
		case "live":
			pl.mu.Lock()
			pl.live = nil
			if len(args) > 3 {
				pl.live = []float64{num(2), num(3)}
			}
			pl.mu.Unlock()
		case "broken":
			pl.mu.Lock()
			defer pl.mu.Unlock()
			return value.FromBool(pl.broken), nil
		case "far":
			pl.tellPage(args[2].Str(), args[3].Str())
		case "attach":
			return value.FromBool(p.attachMedia(pl, int(num(2)))), nil
		case "eos":
			pl.mu.Lock()
			pl.eos = on(2)
			if pl.eos && !on(3) {
				if _, end := pl.latest(); end > 0 || pl.duration >= 0 {
					pl.duration = end
				}
			}
			pl.wake.Broadcast()
			pl.mu.Unlock()
		case "latest":
			pl.mu.Lock()
			shown, end := pl.latest()
			pl.mu.Unlock()
			return list([]time.Duration{shown, end})
		}
		return none, nil
	case "changeType", "append", "parse", "remove", "abort", "offset", "window", "mode", "buffered", "drop":
		b := h.bufs[id]
		if b == nil {
			return none, errors.New("the SourceBuffer was removed")
		}
		switch op {
		case "changeType":
			b.stop()
			b.mime = args[2].Str()
			b.init, b.webm, b.codecs, b.raw = nil, demuxerFor(b.mime), codecsOf(b.mime), rawKind(b.mime)
			b.pl.notes.add("format from now on %.120q", args[2].Str())
		case "append":
			data := bytes(2)
			if err := b.room(len(data)); err != nil {
				return none, err
			}
			b.staged = append([]byte(nil), data...)
		case "parse":
			data := b.staged
			b.staged = nil
			err := b.append(data)
			if err != nil { // once, as the element fails with it
				err = b.explain(err)
				if p.mediaLog != nil {
					p.mediaLog("video: " + err.Error())
				}
			}
			if !b.fed || err != nil {
				b.fed = true
				b.pl.notes.add("%s: append of %d bytes: %v", b.kind(), len(data), errOr(err, "ok"))
			}
			if err != nil {
				return none, err
			}
			return fill(value.FromBool(b.started), value.FromNumber(inSeconds(b.offset)))
		case "abort":
			b.stop()
		case "offset":
			return value.FromBool(b.setOffset(seconds(num(2)))), nil
		case "window":
			b.setWindow(seconds(num(2)), seconds(num(3)))
		case "mode":
			return value.FromBool(b.setMode(on(2))), nil
		case "remove":
			b.remove(seconds(num(2)), seconds(num(3)))
			if b.mate != nil {
				b.mate.remove(seconds(num(2)), seconds(num(3)))
			}
		case "buffered":
			b.pl.mu.Lock()
			all := []*mediaBuffer{b}
			if b.mate != nil {
				all = append(all, b.mate)
			}
			r := b.pl.common(all)
			b.pl.mu.Unlock()
			return list(r)
		case "drop":
			delete(h.bufs, id)
			b.pl.mu.Lock()
			b.pl.bufs = slices.DeleteFunc(slices.Clone(b.pl.bufs), func(o *mediaBuffer) bool { return o == b || o == b.mate })
			b.pl.mu.Unlock()
		}
		return none, nil
	}
	pl := h.players[id]
	if pl == nil {
		return none, nil
	}
	defer p.tellControls(pl)
	switch args[0].Str() {
	case "ranges":
		pl.mu.Lock()
		r := pl.buffered()
		pl.mu.Unlock()
		return list(r)
	case "seekable":
		pl.mu.Lock()
		r := pl.seekable(on(2))
		pl.mu.Unlock()
		out := make([]value.Value, len(r))
		for i, t := range r {
			out[i] = value.FromNumber(t)
		}
		return fill(out...)
	case "broke":
		pl.mu.Lock()
		pl.broken = true
		pl.mu.Unlock()
	case "play":
		pl.notes.add("play asked for, readyState %d", pl.ready)
		pl.wakeUp()
		if pl.over() {
			pl.seek(0)
		}
		if pl.paused {
			pl.log.event("kPlay", nil)
		}
		pl.paused = false
	case "pause":
		pl.notes.add("pause at %.1f s", pl.where().Seconds())
		if !pl.paused {
			pl.log.event("kPause", nil)
		}
		pl.paused, pl.saidPlays = true, false
		pl.run(false)
	case "seek":
		pl.wakeUp()
		pl.seek(seconds(num(2)))
		pl.log.seeks(pl.where().Seconds())
	case "rate":
		pl.mu.Lock()
		if now := time.Now(); pl.running && now.After(pl.since) { // else it waits for the sound
			pl.base, pl.since = pl.now(), now
		}
		pl.rate = min(max(num(2), 0), 16)
		pl.mu.Unlock()
	case "bends":
		pl.mu.Lock()
		pl.bends = on(2)
		pl.mu.Unlock()
	case "volume":
		pl.mu.Lock()
		pl.volume = num(2)
		if on(3) {
			pl.volume = 0
		}
		pl.mu.Unlock()
	case "state":
		pl.mu.Lock()
		defer pl.mu.Unlock()
		d := math.NaN()
		if pl.ready > 0 || pl.lengthSet {
			d = pl.length()
		}
		size := pl.size
		if pl.ready == 0 {
			size = image.Point{}
		}
		return fill(
			value.FromNumber(inSeconds(pl.now())), value.FromBool(pl.paused), value.FromBool(pl.seeking), value.FromBool(pl.over()),
			value.FromNumber(float64(pl.ready)), value.FromNumber(d), value.FromNumber(float64(size.X)), value.FromNumber(float64(size.Y)),
			value.FromNumber(float64(pl.shown)), value.FromNumber(float64(pl.dropped)),
			value.FromNumber(float64(pl.heard)), value.FromNumber(float64(pl.seen)),
		)
	}
	return none, nil
}

// over is whether it stands at its end, also if it was only sought there.
func (pl *mediaPlayer) over() bool {
	return pl.ended || pl.paused && !pl.seeking && pl.ready > 0 && pl.duration > 0 && pl.duration != forever && pl.now() >= pl.duration
}

// forever stands for an infinite duration (a live stream).
const forever = time.Duration(math.MaxInt64)

func seconds(s float64) time.Duration {
	switch {
	case math.IsNaN(s) || s < -1e6:
		return 0
	case s > 1e8:
		return forever
	}
	return time.Duration(math.Round(s * 1e9))
}

func length(d time.Duration) float64 {
	if d == forever {
		return math.Inf(1)
	}
	return inSeconds(d)
}

// mediaType answers canPlayType: "probably", "maybe" or "".
func (p *Page) mediaType(t string) string {
	mime, rest, _ := strings.Cut(strings.ToLower(t), ";")
	mime = strings.TrimSpace(mime)
	if p.barredType(mime) {
		return ""
	}
	if mime == "audio/mpeg" || mime == "audio/mp3" || mime == "audio/x-mp3" || mime == "audio/aac" || mime == "audio/flac" {
		_, said, _ := strings.Cut(t, ";")
		switch c := codecsParam(said); {
		case c == "", mime == "audio/mpeg" && isMP3Name(c):
			return "probably"
		}
		return ""
	}
	switch mime {
	case "audio/wav", "audio/x-wav", "audio/ogg", "video/ogg", "application/ogg":
		_, c, has := strings.Cut(rest, "codecs=")
		if !has {
			return "maybe"
		}
		for _, c := range strings.Split(strings.Trim(strings.TrimSpace(c), `"`), ",") {
			if c = strings.TrimSpace(c); c == "" {
				return "maybe"
			}
			if ogg := strings.HasSuffix(mime, "ogg"); ogg && c != "vorbis" && c != "opus" && c != "flac" || !ogg && c != "1" {
				return ""
			}
		}
		return "probably"
	}
	webm := mime == "video/webm" || mime == "audio/webm"
	mkv := strings.HasSuffix(mime, "/matroska") || strings.HasSuffix(mime, "/x-matroska")
	if mkv && !strings.HasPrefix(mime, "video/") && !strings.HasPrefix(mime, "audio/") {
		return ""
	}
	if !webm && !mkv && mime != "video/x-m4v" && mime != "video/mp4" && mime != "audio/mp4" && mime != "audio/x-m4a" && mime != "video/3gpp" {
		return ""
	}
	// The names of codecs are as they are written, small letters or not.
	_, said, _ := strings.Cut(t, ";")
	codecs, area := codecsParam(said), 1.0
	for rest != "" {
		// A list of codecs is quoted, and has commas but no semicolons.
		var f string
		f, rest, _ = strings.Cut(rest, ";")
		k, v, _ := strings.Cut(strings.TrimSpace(f), "=")
		v = strings.Trim(strings.TrimSpace(v), `"`)
		n, err := strconv.ParseFloat(v, 64)
		switch k = strings.TrimSpace(k); k {
		case "width", "height", "framerate", "channels":
			// Upright videos too: the longest side and the area have a limit.
			if most := map[string]float64{"width": 1920, "height": 1920, "framerate": 60, "channels": 6}[k]; err != nil || n > most {
				return ""
			}
			if k == "width" || k == "height" {
				if area *= n; area > 1920*1088 {
					return ""
				}
			}
		case "bitrate", "eotf":
			if k == "eotf" && v != "bt709" {
				return ""
			}
		case "cryptoblockformat", "tunnelmode", "decode-to-texture", "experimental": // what YouTube asks for
			if v != "false" {
				return ""
			}
		}
	}
	if codecs == "" {
		return "maybe"
	}
	answer := "probably"
	for _, c := range strings.Split(codecs, ",") {
		c = strings.TrimSpace(c)
		switch {
		case p.barred(strings.ToLower(c)):
			return ""
		case webm && (strings.HasPrefix(c, "avc") || strings.HasPrefix(c, "mp4a")):
			return ""
		case strings.HasPrefix(mime, "audio/") && (c == "vp8" || c == "vp8.0" || strings.HasPrefix(c, "vp9") || strings.HasPrefix(c, "vp09.") || strings.HasPrefix(c, "avc") || strings.HasPrefix(c, "av01")):
			return ""
		case (mkv || strings.HasSuffix(mime, "/mp4")) && (c == "flac" || c == "fLaC"):
		case mkv && c == "1": // numbers, as in a WAV file
		case c == "opus", c == "Opus", (webm || mkv) && (c == "vorbis" || c == "vp8" || c == "vp8.0"):
		case webm && (c == "vp9" || c == "vp9.0"), isVideoName(c):
		case !webm && isMP3Name(c), p.mediaCodec(c):
		case !webm && (c == "avc1" || c == "avc3") && p.videoDecoder != nil && !p.barred(c):
			answer = "maybe" // of an unknown kind
		case strings.EqualFold(c, "avc1.42001e") || strings.EqualFold(c, "avc1.42e01e"):
			// Without a decoder for it, "maybe" and not "": players (YouTube's)
			// take "" for baseline H.264 to mean there is no video at all, and
			// never ask about AV1. isTypeSupported still says false.
			answer = "maybe"
		default:
			return ""
		}
	}
	return answer
}

// codecsParam is the codecs that a type's parameters name, "" for none.
func codecsParam(rest string) string {
	for _, f := range strings.Split(rest, ";") {
		if k, v, _ := strings.Cut(f, "="); strings.EqualFold(strings.TrimSpace(k), "codecs") {
			return strings.Trim(strings.TrimSpace(v), `" `)
		}
	}
	return ""
}

// isMP3Name is whether a type means MP3 by codec c. Other names than these, such as
// mp4a.6b, Chromium 162 doesn't know.
func isMP3Name(c string) bool { return c == "mp3" || c == "mp4a.69" || c == "mp4a.6B" }

// isVideoName is whether c names VP9 or AV1 by profile, level and depth. All of
// them play.
func isVideoName(c string) bool {
	n, ok := parseVideoName(c)
	return ok && (n.codec == "vp9" || n.codec == "av1")
}

// streamType is mediaType for what a page feeds a MediaSource. A machine that
// decodes H.264 in hardware is better off with it: sites (YouTube) send that if
// they are told that VP9 and AV1 can't be had.
func (p *Page) streamType(t string) string {
	if c := strings.ToLower(t); p.videoDecoder != nil && !p.barred("avc1") && (strings.Contains(c, "av01") || p.noVP9 && (strings.Contains(c, "vp9") || strings.Contains(c, "vp09"))) {
		return ""
	}
	for _, c := range strings.Split(codecsParam(t), ",") {
		if c = strings.TrimSpace(c); c == "vp8.0" || c == "vp9.0" {
			return "" // names for files only
		}
	}
	return p.mediaType(t)
}

func (p *Page) mediaCodec(c string) bool {
	switch {
	case c == "mp4a.40.2" || c == "mp4a.40.02" || c == "mp4a.67" ||
		c == "mp4a.40.5" || c == "mp4a.40.05" || c == "mp4a.40.29": // HE-AAC of versions 1 and 2
		return true
	case strings.HasPrefix(c, "avc1.") || strings.HasPrefix(c, "avc3."):
		return p.videoDecoder != nil
	}
	return false
}

// demuxerFor is what takes a stream of the type apart, nil for MP4.
func demuxerFor(mime string) *webm.Demuxer {
	if _, kind, _ := strings.Cut(strings.ToLower(strings.TrimSpace(mime)), "/"); strings.HasPrefix(kind, "webm") {
		d := webm.NewDemuxer(nil, 0)
		d.Strict = true
		return d
	}
	return nil
}

type readerOf []byte

func (b readerOf) ReadAt(p []byte, at int64) (int, error) {
	if at < 0 || at >= int64(len(b)) {
		return 0, errors.New("media: read past the end")
	}
	n := copy(p, b[at:])
	if n < len(p) {
		return n, errors.New("media: read past the end")
	}
	return n, nil
}

// samplesOf lists t's samples, which end at end, with their data in b.
func samplesOf(t *mp4.Track, b []byte, end, offset time.Duration) []mediaSample {
	out := make([]mediaSample, 0, len(t.Samples))
	for i, s := range t.Samples {
		if s.Offset < 0 || s.Size < 0 || s.Offset+int64(s.Size) > int64(len(b)) {
			break // cut short
		}
		next := end
		if i+1 < len(t.Samples) {
			next = t.Samples[i+1].Decode
		}
		out = append(out, mediaSample{track: t, decode: s.Decode + offset, end: max(next, s.Decode) + offset, show: s.Show + offset,
			key: s.Key, discard: s.Discard, crypt: s.Crypt, data: b[s.Offset : s.Offset+int64(s.Size)]})
	}
	return out
}

// append takes the next bytes of a stream of segments, cut anywhere.
func (b *mediaBuffer) append(data []byte) error {
	if b.webm != nil {
		return b.appendWebM(data)
	}
	if b.raw != "" {
		return b.appendRaw(data)
	}
	if len(b.pending)+len(data) > 2*maxVideoBuffer {
		return errors.New("QuotaExceededError: the segment is too large")
	}
	b.pending = append(b.pending, data...)
	var moof []byte
	at := 0
	for {
		rest := b.pending[at:]
		if len(rest) < 8 {
			break
		}
		size := int(uint32(rest[0])<<24 | uint32(rest[1])<<16 | uint32(rest[2])<<8 | uint32(rest[3]))
		if size == 1 && len(rest) >= 16 { // a 64-bit size
			size = 0
			for _, c := range rest[8:16] {
				size = size<<8 | int(c)
			}
		}
		if size < 8 || size > maxVideoBuffer {
			b.pending = nil
			return errors.New("not an MP4 segment")
		}
		if size > len(rest) {
			break
		}
		box := rest[:size]
		switch string(rest[4:8]) {
		case "moov":
			init := append([]byte(nil), box...)
			f, err := mp4.Open(readerOf(init), int64(len(init)))
			if err != nil {
				b.pending = nil
				return err
			}
			if err := b.pl.refused(f.Tracks); err != nil {
				b.pending = nil
				return err
			}
			if err := b.fits(f.Tracks); err != nil {
				b.pending = nil
				return err
			}
			b.init = init
			b.start(f.Tracks, f.Duration)
			b.pl.meetBoxes(f.PSSH)
		case "moof":
			moof = box
		case "mdat":
			if moof != nil && b.init != nil {
				if err := b.fragment(moof, box); err != nil {
					b.pending = nil
					return err
				}
			}
			moof = nil
		}
		at += size
		if moof == nil {
			b.pending = b.pending[at:]
			at = 0
		}
	}
	if len(b.pending) == 0 {
		b.pending = nil // let go of the bytes already taken
	}
	return nil
}

// refused is why nothing that a script adds with these tracks is taken, if it
// isn't. A file plays the tracks that it can.
func (pl *mediaPlayer) refused(tracks []*mp4.Track) error {
	for _, t := range tracks {
		if pl.page.barred(t.Codec) {
			return fmt.Errorf("%s isn't supported", t.Codec)
		}
	}
	return nil
}

// fragment adds the samples of one movie fragment, in place of what was
// buffered for the same time.
func (b *mediaBuffer) fragment(moof, mdat []byte) error {
	all := append(append(append(make([]byte, 0, len(b.init)+len(moof)+len(mdat)), b.init...), moof...), mdat...)
	f, err := mp4.Open(readerOf(all), int64(len(all)))
	if err != nil {
		return err
	}
	if f.Err != nil {
		return f.Err
	}
	b.pl.meetBoxes(f.FragmentPSSH)
	first := forever
	if b.group != nil {
		for _, t := range f.Tracks {
			for _, s := range t.Samples {
				first = min(first, s.Show)
			}
		}
		if first < forever {
			b.place(first)
		}
	}
	for _, t := range f.Tracks {
		group, b := b.group, b.of(t)
		if b == nil || len(t.Samples) == 0 {
			continue
		}
		b.pl.mu.Lock()
		track := b.track
		b.pl.mu.Unlock()
		add := samplesOf(t, all, t.End(), b.offset)
		for i := range add {
			add[i].track = track
		}
		if len(add) > 0 {
			if first < forever {
				lead(add, group.from(b, first+b.offset))
			}
			if err := b.insert(add, add[len(add)-1].end); err != nil {
				return err
			}
		}
	}
	return nil
}

// start takes an initialization segment's streams.
func (b *mediaBuffer) start(tracks []*mp4.Track, length time.Duration) {
	pl := b.pl
	b.started = true
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.duration < 0 { // the page did not say
		if pl.duration = length; length <= 0 {
			pl.duration = forever
		}
	}
	for _, t := range tracks {
		if t.Kind == "soun" && !b.audio && b.mate == nil {
			if _, _, _, err := openSound(t); err != nil {
				continue
			}
			b.mate = &mediaBuffer{pl: pl, audio: true, offset: b.offset, appending: b.appending}
			pl.bufs = append(pl.bufs, b.mate)
		}
		if to := b.of(t); to != nil {
			to.track = t
			pl.wake.Broadcast()
		}
	}
}

// of is the buffer for a stream of the segments that b is given.
func (b *mediaBuffer) of(t *mp4.Track) *mediaBuffer {
	switch {
	case t.Kind == "soun" && !b.audio:
		return b.mate
	case t.Kind == "soun" || t.Kind == "vide" && !b.audio:
		return b
	}
	return nil
}

// most is how many bytes are kept of the stream, by the browser's mode.
func (b *mediaBuffer) most() int {
	key, bound := "limits.video_buffer_megabytes", maxVideoBuffer
	if b.audio {
		key, bound = "limits.audio_buffer_megabytes", maxAudioBuffer
	}
	if b.pl.page == nil || b.pl.page.fetcher == nil {
		return bound
	}
	return min(max(b.pl.page.fetcher.Mode().Int(key), 1)<<20, bound)
}

// insert puts samples in place of what is there until to.
func (b *mediaBuffer) insert(add []mediaSample, to time.Duration) error {
	if add = b.inWindow(add); len(add) == 0 {
		return nil
	}
	size := 0
	for i := range add {
		size += len(add[i].data)
	}
	b.pl.mu.Lock()
	defer b.pl.mu.Unlock()
	most := b.most()
	if b.size+size > most {
		b.cut(0, b.keyTime(b.pl.now()-keepBehind))
	}
	if b.size+size > most {
		return errors.New("QuotaExceededError: the buffer is full")
	}
	b.cut(add[0].decode, to)
	i := b.after(add[0].decode)
	b.samples = append(b.samples[:i:i], append(add, b.samples[i:]...)...)
	b.size += size
	b.ranges = nil
	// The video is as long as what was added, whatever the header said.
	if d := b.pl.duration; d >= 0 && d < forever {
		for _, s := range add {
			d = max(d, s.show+s.end-s.decode)
		}
		b.pl.duration = d
	}
	b.pl.fed = true
	b.pl.wake.Broadcast()
	return nil
}

// after is the index of the first sample at or after t. pl.mu is held, as
// for the methods below.
func (b *mediaBuffer) after(t time.Duration) int {
	lo, hi := 0, len(b.samples)
	for lo < hi {
		if m := (lo + hi) / 2; b.samples[m].decode < t {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

func (b *mediaBuffer) cut(from, to time.Duration) {
	i, j := b.after(from), b.after(to)
	// Pictures after a removed one need it until the next key.
	for i < j && j < len(b.samples) && !b.samples[j].key {
		j++
	}
	if i >= j {
		return
	}
	for _, s := range b.samples[i:j] {
		b.size -= len(s.data)
	}
	b.samples = append(b.samples[:i:i], b.samples[j:]...)
	b.ranges = nil
}

// keyTime is when the last key sample before t is decoded, or 0.
func (b *mediaBuffer) keyTime(t time.Duration) time.Duration {
	if i := b.keyBefore(t); i > 0 {
		return b.samples[i].decode
	}
	return 0
}

func (b *mediaBuffer) remove(from, to time.Duration) {
	b.pl.mu.Lock()
	b.cut(from, to)
	b.pl.mu.Unlock()
}

// buffered lists the time ranges that have samples.
func (b *mediaBuffer) buffered() []time.Duration {
	if b.ranges != nil || len(b.samples) == 0 {
		return b.ranges
	}
	var end time.Duration // of decoding, of the sample before
	for _, s := range b.samples {
		n := len(b.ranges)
		if n == 0 || s.decode > end+gapAllowed {
			from := s.show - s.lead
			if n > 0 {
				from = max(from, b.ranges[n-1])
			}
			b.ranges = append(b.ranges, from, s.show)
			n += 2
		}
		b.ranges[n-2] = min(b.ranges[n-2], s.show)
		b.ranges[n-1] = max(b.ranges[n-1], s.show+s.end-s.decode)
		end = s.end
	}
	return b.ranges
}

// buffered is what all streams have.
func (pl *mediaPlayer) buffered() []time.Duration { return pl.common(pl.bufs) }

// common is what all of bufs have. A stream that ended has all until the
// longest one's end.
func (pl *mediaPlayer) common(bufs []*mediaBuffer) []time.Duration {
	var out []time.Duration
	var most time.Duration
	for _, b := range pl.bufs {
		if r := b.buffered(); len(r) > 0 {
			if most = max(most, r[len(r)-1]); pl.duration >= 0 {
				most = min(most, pl.duration)
			}
		}
	}
	for i, b := range bufs {
		r := pl.within(b.buffered())
		if pl.eos && len(r) > 0 {
			r[len(r)-1] = most
			if pl.cut {
				r[len(r)-1] = pl.duration
			}
		}
		if i == 0 {
			out = r
			continue
		}
		out = overlap(out, r)
	}
	return out
}

// overlap is what is in both lists of ranges.
func overlap(a, b []time.Duration) (both []time.Duration) {
	for x, y := 0, 0; x < len(a) && y < len(b); {
		if from, to := max(a[x], b[y]), min(a[x+1], b[y+1]); from < to {
			both = append(both, from, to)
		}
		if a[x+1] < b[y+1] {
			x += 2
		} else {
			y += 2
		}
	}
	return both
}

func (pl *mediaPlayer) stream(audio bool) *mediaBuffer {
	for _, b := range pl.bufs {
		if b.audio == audio {
			return b
		}
	}
	return nil
}

// now is the clock.
func (pl *mediaPlayer) now() time.Duration {
	if !pl.running {
		return pl.base
	}
	return pl.at(time.Now())
}

// at is where the clock is, or will be, at a moment. It stands still until
// pl.since, when that is yet to come.
func (pl *mediaPlayer) at(moment time.Time) time.Duration {
	t := pl.base + time.Duration(float64(max(0, moment.Sub(pl.since)))*pl.rate*(1+pl.pull))
	if pl.duration >= 0 {
		t = min(t, pl.duration)
	}
	return t
}

// heardIn is how long after now a sample that is asked for is heard.
func (pl *mediaPlayer) heardIn() time.Duration {
	if pl.clock != nil {
		return pl.clock()
	}
	return pl.delay
}

const (
	pullTime = 500 * time.Millisecond // to make up for most of a difference
	pullMost = 0.2
)

// follow has the clock go a little faster or slower while the sound is ahead
// of it by d, as the crystal of a sound card isn't the computer's: over a film
// they come apart. The clock never jumps or goes back for that.
func (pl *mediaPlayer) follow(d time.Duration) {
	pull := max(-pullMost, min(float64(d)/float64(pullTime), pullMost))
	if now := time.Now(); pull != pl.pull && pl.running && !now.Before(pl.since) {
		pl.base, pl.since, pl.pull = pl.now(), now, pull
	}
}

// wakeUp ends resting.
func (pl *mediaPlayer) wakeUp() {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if !pl.resting {
		return
	}
	pl.resting = false
	pl.stale = pl.pic != nil
	for _, f := range pl.frames {
		pl.recycle(f.img)
	}
	pl.frames = pl.frames[:0]
	pl.wake.Broadcast()
}

// audible reports whether there is sound to play. A muted element doesn't
// use the speakers.
func (pl *mediaPlayer) audible() bool {
	return pl.sound != nil && pl.volume > 0 && pl.stream(true) != nil
}

func (pl *mediaPlayer) run(on bool) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.running != on {
		pl.base, pl.since, pl.running = pl.now(), time.Now(), on
		pl.pull = 0
		if on && pl.audible() {
			// The sound asked for now is heard after the delay: the pictures
			// wait for it, so both begin at the same place.
			pl.since = pl.since.Add(pl.heardIn())
		}
		pl.wake.Broadcast()
	}
}

func (pl *mediaPlayer) seek(t time.Duration) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.duration >= 0 {
		t = min(t, pl.duration)
	}
	pl.base, pl.running = max(t, 0), false
	pl.gen++
	for _, f := range pl.frames {
		pl.recycle(f.img)
	}
	pl.frames = pl.frames[:0]
	pl.seeking, pl.ended = true, false
	pl.seekTold, pl.seekShown = false, false
	pl.wake.Broadcast()
}

func (pl *mediaPlayer) close() {
	pl.mu.Lock()
	pl.closed = true
	pl.wake.Broadcast()
	pl.mu.Unlock()
}

// readyAt is readyState for the time t.
func (pl *mediaPlayer) readyAt(t time.Duration) int {
	if r := pl.stockAt(t); !pl.waits {
		return r
	} else {
		return min(r, 2)
	}
}

func (pl *mediaPlayer) stockAt(t time.Duration) int {
	if len(pl.bufs) == 0 || pl.duration < 0 {
		return 0
	}
	for _, b := range pl.bufs {
		if b.track == nil {
			return 0
		}
	}
	if pl.lockedAt(t) {
		if pl.loaded && !pl.seeking {
			return 2 // the last picture is there
		}
		return 1
	}
	r := pl.buffered()
	for i := 0; i < len(r); i += 2 {
		if t < r[i]-gapAllowed || t >= r[i+1] {
			continue
		}
		switch left := r[i+1] - t; {
		case left > 2*time.Second || pl.eos && i+2 == len(r) || r[i+1] >= pl.duration-gapAllowed:
			return 4
		case left > 200*time.Millisecond || pl.running && left > 50*time.Millisecond:
			return 3
		}
		return 2
	}
	if pl.eos && len(r) > 0 && t >= r[len(r)-1] {
		return 4
	}
	return 1
}

// tickMedia moves every player on. It reports whether one needs the next
// frame, and marks the page for painting when a picture changed.
func (p *Page) tickMedia() (active bool) {
	h := p.mediaEls
	if h == nil {
		return false
	}
	p.stepFloat()
	if p.newMedia {
		p.newMedia = false
		p.fireMedia(h, 0, "found", "")
	}
	for id, pl := range h.players {
		if h.players[id] != pl {
			continue // an event's script closed it
		}
		fire := func(types ...string) {
			for _, t := range types {
				p.fireMedia(h, id, t, "")
			}
		}
		if p.stepMedia(pl, fire) {
			active = true
		}
		pl.mu.Lock()
		err, noFile, later := pl.err, pl.noFile, pl.later
		pl.err = nil
		pl.mu.Unlock()
		if err != nil {
			pl.notes.add("error: %s", noAddress(err.Error()))
			pl.run(false)
			kind, msg := "error", err.Error()
			if later {
				kind = "later"
			} else if noFile {
				kind, msg = "nofile", noFileMessage(err)
			} else {
				msg = decodeMessage(err)
			}
			if strings.HasPrefix(msg, "PipelineStatus::") {
				pl.log.failed(msg, err)
			}
			p.fireMedia(h, id, kind, msg)
		}
	}
	p.keyMedia(h)
	return active
}

func (p *Page) fireMedia(h *mediaHost, id int, typ, msg string) {
	iso := p.Runtime.V8()
	p.Runtime.RunPosted(func() {
		_, err := iso.Call(p.ctxOrBG(), h.handler, value.Undefined(), []value.Value{h.els[id], value.FromString(typ), value.FromString(msg)})
		if err != nil {
			p.AddConsole("error", err.Error())
		}
	})
}

// begin is that it is known what plays. pl.mu is held.
func (pl *mediaPlayer) begin() {
	pl.ready = 1
	if video := pl.stream(false); video != nil && video.track != nil {
		pl.size = image.Pt(video.track.Width, video.track.Height)
	}
}

func (p *Page) stepMedia(pl *mediaPlayer, fire func(...string)) (active bool) {
	pl.mu.Lock()
	now := pl.now()
	was, ready := pl.ready, pl.readyAt(now)
	if pl.broken { // what is known stays, and no more comes
		ready = min(ready, max(was, 1))
	}
	duration, lengthSet := pl.duration, pl.lengthSet
	atEnd := duration >= 0 && now >= duration && ready > 0
	if r := pl.buffered(); pl.eos && len(r) > 0 && now >= r[len(r)-1]-time.Millisecond {
		atEnd = true
	}
	// The picture for now.
	shown := pl.takeLate()
	video := pl.stream(false)
	var picture image.Point
	if shown {
		picture = pl.pic.size
	}
	for len(pl.frames) > 0 && (pl.frames[0].at <= now || pl.pic == nil || pl.stale || pl.seeking && !pl.seekShown) {
		if len(pl.frames) > 1 && pl.frames[1].at <= now-time.Duration(pl.rate*float64(pictureLate)) {
			pl.dropped++
			pl.recycle(pl.frames[0].img)
			pl.frames = append(pl.frames[:0], pl.frames[1:]...)
			continue
		}
		f := pl.frames[0]
		pl.frames = append(pl.frames[:0], pl.frames[1:]...)
		size := f.size
		if pl.pic == nil || pl.pic.size != size {
			pl.pic = &mediaPicture{size: size, pl: pl}
			p.boxDirty = true
		} else {
			pl.recycle(pl.pic.frame)
		}
		pl.pic.frame = f.img
		picture = size
		if !pl.stale { // else it was counted
			if pl.shown++; pl.shown == 1 {
				pl.notes.add("first picture: %dx%d, drawn at %dx%d", size.X, size.Y, f.img.Rect.Dx(), f.img.Rect.Dy())
			}
		}
		shown, pl.seekShown, pl.stale = true, true, false
		pl.notes.picture(pl.running)
		pl.wake.Broadcast()
		break
	}
	resting := pl.resting
	fed := pl.fed
	canBlit := pl.late.painted != nil && !pl.late.at.Empty() && pl.pic != nil && pl.pic.frame != nil && pl.pic.frame.Rect.Size() == pl.late.at.Size()
	met, waiting, sealed := pl.met, pl.waiting(), pl.sealed && pl.ready > 0
	pl.met = nil
	if sealed {
		pl.sealed, pl.toldShut, pl.err = false, true, errSealedFile
	}
	pl.mu.Unlock()
	if resting && pl.node != nil && pl.node.Get("poster") != "" {
		shown = false // the poster stays until it plays
	}
	if shown {
		if p.picture(pl.node) != image.Image(pl.pic) {
			p.setPicture(pl.node, pl.pic)
			p.boxDirty = true
		}
		if !p.boxDirty && p.motions.shown && canBlit {
			pl.mu.Lock()
			pl.late.dirty = true
			pl.mu.Unlock()
		} else if p.boxDirty || !p.redrawn(pl.node) {
			p.noteDirty("media")
			p.frameDirty = true
		}
		p.showTaps(pl)
	}

	known := was < 1 && ready >= 1
	if known {
		pl.mu.Lock()
		pl.begin()
		pl.mu.Unlock()
		pl.log.known(pl, resting)
	}
	for _, m := range met {
		p.fireMedia(p.mediaEls, pl.id, "encrypted", m)
	}
	for range waiting {
		fire("waitingforkey")
	}
	if (ready > 0 || lengthSet) && duration != pl.toldLength {
		pl.toldLength = duration
		pl.mu.Lock()
		long := pl.length()
		pl.mu.Unlock()
		pl.log.length(long)
		fire("durationchange")
	}
	if known {
		if video != nil || pl.node != nil && pl.node.Tag == "video" { // also if it has only sound
			fire("resize")
		}
		fire("loadedmetadata")
		pl.mu.Lock()
		waiting = pl.waiting()
		pl.mu.Unlock()
		for range waiting {
			fire("waitingforkey")
		}
		return true
	}
	if shown && picture != pl.size {
		pl.size = picture
		fire("resize")
	}
	seeked := pl.seeking && pl.seekTold && ready >= 2 && (video == nil || pl.seekShown || atEnd)
	if pl.seeking && !seeked || video != nil && pl.pic == nil { // nothing is there until its picture is
		ready = min(ready, 1)
	}
	pl.ready = ready
	pl.log.step(pl, ready, resting)
	if pl.seeking && !pl.seekTold {
		pl.notes.add("seek to %.1f s", pl.where().Seconds())
		pl.seekTold = true
		fire("seeking")
		if !pl.paused && was >= 3 {
			fire("waiting")
		}
		return true
	}
	if seeked {
		pl.seeking = false
		pl.log.sought()
		fire("timeupdate", "seeked")
	}
	if ready >= 2 && !pl.loaded {
		pl.loaded = true
		fire("loadeddata")
	}
	if was < 3 && ready >= 3 {
		fire("canplay")
	}
	if fed && time.Since(pl.toldProgress) >= 350*time.Millisecond {
		pl.toldProgress = time.Now()
		pl.mu.Lock()
		pl.fed = false
		pl.mu.Unlock()
		fire("progress")
	}

	running := pl.isRunning()
	switch {
	case atEnd && !pl.paused && !pl.ended && !pl.seeking:
		pl.run(false)
		if pl.node != nil {
			if _, loop := pl.node.Attr["loop"]; loop {
				pl.seek(0)
				return true
			}
		}
		if !running { // it was sought to the end
			fire("playing")
			if was < 4 && ready >= 4 {
				was = 4
				fire("canplaythrough")
			}
		}
		pl.ended, pl.paused = true, true
		pl.log.event("kEnded", nil)
		pl.log.event("kPause", nil)
		fire("timeupdate", "pause", "ended")
	case !pl.paused && !running && !pl.broken && ready >= 3 && !pl.seeking && !pl.ended && (video == nil || pl.pic != nil && !pl.stale):
		pl.run(true)
		pl.notes.add("playing at %.1f s", now.Seconds())
		if pl.node != nil && (pl.node.Media == nil || !pl.node.Media.Away) {
			pl.showUntil = time.Now().Add(controlsStay)
		}
		fire("playing")
	case pl.broken && !pl.paused && !running && ready >= 3 && !pl.saidPlays: // as Chrome says it
		pl.saidPlays = true
		fire("playing")
	case running && ready < 3 && !atEnd:
		pl.run(false)
		pl.notes.add("stalled at %.1f s: %s", now.Seconds(), pl.stock(now))
		fire("waiting")
	}
	if was < 4 && ready >= 4 {
		fire("canplaythrough")
	}
	if running && time.Since(pl.told) >= 250*time.Millisecond {
		pl.notes.pace(pl)
		pl.told = time.Now()
		fire("timeupdate")
	}
	p.stepSound(pl)
	p.tellControls(pl)
	return !pl.paused || pl.seeking || pl.pic == nil && video != nil
}

// tellControls has the controls of pl's element, if it has any, show how it plays.
// showCues has the subtitles in list, which is JSON, show over the video n.
func (p *Page) showCues(n *dom.Node, list string) {
	var cues []dom.Cue
	if n == nil || n.Tag != "video" || json.Unmarshal([]byte(list), &cues) != nil {
		return
	}
	m := dom.Media{Muted: n.HasAttr("muted")}
	if n.Media != nil {
		m = *n.Media
	}
	if len(m.Cues) == 0 && len(cues) == 0 {
		return
	}
	m.Cues = cues
	n.Media = &m
	if !p.redrawn(n) {
		p.frameDirty = true
	}
}

func (p *Page) tellControls(pl *mediaPlayer) {
	if pl.node == nil || !layout.HasControls(pl.node) {
		return
	}
	pl.mu.Lock()
	m := dom.Media{Playing: !pl.paused, Muted: pl.volume == 0, At: pl.now().Seconds(), Volume: pl.volume, Sound: pl.ready > 0 && pl.stream(true) != nil}
	if pl.ready > 0 && pl.duration > 0 {
		m.Length = length(pl.duration)
		if r := pl.buffered(); m.Length > 0 {
			for i := 0; i+1 < len(r); i += 2 {
				if at := pl.now(); at >= r[i] && at <= r[i+1] {
					m.Loaded = r[i+1].Seconds()
				}
			}
		}
	}
	pl.mu.Unlock()
	if math.IsInf(m.Length, 0) {
		m.Length = 0
	}
	m.Away = p.controlsAway(pl)
	was := pl.node.Media
	if was != nil {
		m.Cues, m.Slider, m.Hot = was.Cues, was.Slider, was.Hot
	}
	if was != nil && was.Playing == m.Playing && was.Muted == m.Muted && was.Volume == m.Volume && was.Sound == m.Sound && was.Away == m.Away && was.Length == m.Length && math.Abs(was.Loaded-m.Loaded) <= m.Length/1000 &&
		int(was.At) == int(m.At) && math.Abs(was.At-m.At) <= m.Length/1000 {
		return
	}
	pl.node.Media = &m
	if was == nil || was.Playing != m.Playing || was.Muted != m.Muted || was.Volume != m.Volume || was.Length != m.Length || int(4*was.At) != int(4*m.At) {
		p.tellWatchers() // four times a second, as Chromium's timeupdate
	}
	if !p.redrawn(pl.node) {
		p.noteDirty("media:controls")
		p.frameDirty = true
	}
}

// decode decodes pictures a little ahead of the clock until ctx ends.
func (pl *mediaPlayer) decode(ctx context.Context) {
	decoder := "" // as the log was told
	var d VideoDecoder
	var track *mp4.Track // that d was opened for
	defer func() {
		if d != nil {
			d.Close()
		}
	}()
	gen := -1
	var last, next, from time.Duration // when the last sample was decoded, its end, and the first to show
	var table yuv.Table
	var helpers *drawers // once there is a picture
	defer func() {
		if helpers != nil {
			helpers.stop()
		}
	}()
	show := func(im *yuv.Image) error {
		defer im.Free()
		pl.mu.Lock()
		defer pl.mu.Unlock()
		if pl.gen != gen || im.At+20*time.Millisecond < from {
			return nil
		}
		if pl.running && im.At+100*time.Millisecond < pl.now() {
			pl.dropped++
			return nil
		}
		want := pl.want
		size := image.Pt(im.Width, im.Height)
		if track != nil && track.Width > 0 {
			size = image.Pt(track.Width, track.Height)
		}
		var dst *image.NRGBA
		if pl.captured() || want.X <= 0 || want.Y <= 0 || want.X > 4096 || want.Y > 4096 {
			want = image.Pt(im.Width, im.Height)
		}
		for i, s := range pl.spare {
			if s.Rect.Max == want {
				dst = s
				pl.spare = append(pl.spare[:i], pl.spare[i+1:]...)
				break
			}
		}
		pl.mu.Unlock()
		if dst == nil {
			dst = image.NewNRGBA(image.Rectangle{Max: want})
		}
		if helpers == nil {
			helpers = startDrawers(pl.spawn)
		}
		drawVideo(dst, im, &table, helpers.strips)
		pl.mu.Lock()
		if pl.gen == gen {
			pl.frames = append(pl.frames, mediaFrame{at: im.At, img: dst, size: size})
		}
		return nil
	}
	for {
		pl.mu.Lock()
		var s mediaSample
		var key []byte
		for {
			if pl.closed {
				pl.mu.Unlock()
				return
			}
			if pl.resting && pl.shown+len(pl.frames) > 0 {
				if d != nil {
					pl.mu.Unlock()
					d.Close()
					d, gen = nil, -1
					pl.mu.Lock()
					continue
				}
				pl.wake.Wait()
				continue
			}
			ahead := framesAhead
			if pl.want == (image.Point{}) && pl.shown < 3 {
				ahead = 1 // until it is known how large they are drawn
			}
			b := pl.stream(false)
			if b != nil && len(b.samples) > 0 {
				seek := gen != pl.gen
				t := next
				if seek {
					t = pl.base
				} else if now := pl.now(); pl.running && now > next+time.Second {
					// Too slow: go on at the last key picture before now.
					if i := b.keyBefore(now); i >= 0 && b.samples[i].decode > next {
						next, t, seek = b.samples[i].decode, b.samples[i].decode, true
					}
				}
				i, again := b.follow(last, track)
				if seek {
					i = b.keyBefore(t)
					if i >= 0 && !b.has(t) {
						i = -1 // what is there is of another time
					}
				}
				if (seek || len(pl.frames) < ahead) && i >= 0 && i < len(b.samples) && !pl.locked(&b.samples[i]) && (seek || b.samples[i].decode-b.samples[i].lead <= next+gapAllowed) {
					if seek || again {
						if gen != pl.gen {
							from = pl.base
						} else if again {
							from = next
						}
						gen = pl.gen
						if d != nil {
							d.Close()
							d = nil
						}
					}
					s = b.samples[i]
					key = pl.keyOf(&s)
					break
				}
			}
			pl.wake.Wait()
		}
		pl.mu.Unlock()
		last, next = s.decode, s.end
		if d != nil && s.track != track && (s.track.Codec != "av01" || track.Codec != "av01") {
			_ = d.Flush(ctx)
			d.Close()
			d = nil
		}
		track = s.track
		var err error
		if s.data, err = s.opened(key); err == nil && d == nil {
			by := "in software"
			if track.Codec == "av01" {
				d = newAV1Decoder(show)
			} else if track.Codec == "vp08" {
				d = &vp8Decoder{show: show}
			} else if track.Codec == "vp09" && (pl.open == nil || pl.noVP9 || len(s.data) > 0 && s.data[0]&0x20 != 0) { // the last: no 4:2:0, for which computers have nothing
				if helpers == nil {
					helpers = startDrawers(pl.spawn)
				}
				d = newVP9Decoder(helpers.strips, show)
			} else if pl.open != nil {
				by = "by the computer's decoder"
				d, err = pl.open(track, show)
			} else {
				err = errors.New(track.Codec + " video isn't supported")
			}
			if by = track.Codec + " " + by; by != decoder && err == nil {
				decoder = by
				pl.notes.add("decodes %s", by)
				pl.log.decodes(track.Codec, strings.HasSuffix(by, "computer's decoder"))
			}
		}
		if err == nil {
			pl.mu.Lock()
			pl.seen += len(s.data)
			pl.mu.Unlock()
			err = d.DecodeAt(ctx, s.data, s.show)
		}
		if err != nil && ctx.Err() == nil {
			pl.mu.Lock()
			pl.err = &decodeError{track.Codec, err}
			pl.mu.Unlock()
			return
		}
	}
}

// follow is the index of the sample after the one at last, of track. The end of
// that one may be a guess, so it doesn't count. If another track goes on there
// in the middle, decoding has to begin again, at its key sample before that.
func (b *mediaBuffer) follow(last time.Duration, track *mp4.Track) (i int, again bool) {
	i = b.after(last + 1)
	if i == len(b.samples) || b.samples[i].key || b.samples[i].track == track {
		return i, false
	}
	for k := i; k >= 0 && b.samples[k].track == b.samples[i].track; k-- {
		if b.samples[k].key {
			return k, true
		}
	}
	for i < len(b.samples) && !b.samples[i].key {
		i++
	}
	return i, false
}

// has reports whether the sample for t is there.
func (b *mediaBuffer) has(t time.Duration) bool {
	r := b.buffered()
	for i := 0; i < len(r); i += 2 {
		if t >= r[i]-gapAllowed && t < r[i+1]+gapAllowed {
			return true
		}
	}
	return b.pl.eos && len(r) > 0 && t >= r[len(r)-1]
}

// keyBefore is the index of the last key sample shown at or before t, or of
// the first one if t is just before it; -1 if there is none.
func (b *mediaBuffer) keyBefore(t time.Duration) int {
	i := b.after(t + time.Nanosecond)
	if i < len(b.samples) && b.samples[i].key && b.samples[i].show-b.samples[i].lead <= t+time.Millisecond && (i == 0 || b.samples[i].decode > b.samples[i-1].end+gapAllowed) {
		return i
	}
	for i--; i >= 0; i-- {
		if b.samples[i].key && b.samples[i].show <= t {
			return i
		}
	}
	if len(b.samples) > 0 && b.samples[0].key && b.samples[0].show <= t+gapAllowed {
		return 0
	}
	return -1
}

func (pl *mediaPlayer) isRunning() bool {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	return pl.running
}

// stepSound has the element's sound on while the clock runs, off when it is
// paused or muted, and tries again when it failed.
func (p *Page) stepSound(pl *mediaPlayer) {
	pl.mu.Lock()
	on, running := pl.audible() && !pl.paused, pl.running
	if !on || pl.playing == nil {
		pl.follow(0) // there is no sound to stay with
	}
	pl.mu.Unlock()
	if s := pl.playing; s != nil {
		select {
		case err := <-s.done:
			s.stop()
			pl.playing, pl.soundAt = nil, time.Now().Add(time.Second)
			if err != nil && err.Error() != pl.soundErr {
				pl.soundErr = err.Error()
				said := "sound: " + strings.TrimPrefix(pl.soundErr, "sound: ")
				p.AddConsole("error", said)
				pl.notes.add("it plays on without sound: %s", said)
			}
		default:
			if !on {
				s.stop()
				pl.playing = nil
			}
		}
	}
	if !on || !running || pl.playing != nil || time.Now().Before(pl.soundAt) {
		return
	}
	ctx, cancel := context.WithCancel(pl.ctx) // ends with the player
	s := &playedSound{stop: cancel, done: make(chan error, 1)}
	pl.playing = s
	p.spawn(func(context.Context) {
		stream := &soundStream{pl: pl}
		s.done <- pl.sound(ctx, func() (float64, float64, bool) {
			if ctx.Err() != nil {
				return 0, 0, false
			}
			return stream.next()
		})
	})
}

// soundStream turns a player's sound into samples for the speakers.
type soundStream struct {
	pl          *mediaPlayer
	d           soundDecoder
	frameRate   float64
	warm        int // of openSound
	track       *mp4.Track
	left, right []float32
	place, step float64 // in left
	volume      float64
	at          time.Duration // the next frame to decode
	last        time.Duration // the one decoded last
	rate        float64
	stretch     *stretch // unless it plays as fast as usual
	apart       bool     // it is recorded: no device delays it, and the volume doesn't count
}

func (s *soundStream) next() (l, r float64, ok bool) {
	for int(s.place) >= len(s.left) {
		s.place -= float64(len(s.left))
		s.fill()
	}
	i := int(s.place)
	l, r = float64(s.left[i])*s.volume, float64(s.right[i])*s.volume
	if j := i + 1; s.step != 1 && j < len(s.left) {
		f := s.place - float64(i)
		l += (float64(s.left[j])*s.volume - l) * f
		r += (float64(s.right[j])*s.volume - r) * f
	}
	s.place += s.step
	return l, r, true
}

// silence is what plays when there is no sound to play: 10 ms.
var silence = make([]float32, soundRate/100)

// fill decodes the frame for the clock's time: the next one, unless the
// clock is elsewhere.
func (s *soundStream) fill() {
	for !s.fillSome() {
	}
}

// fillSome reports whether that gave something to play. The first frames for
// another speed don't.
func (s *soundStream) fillSome() bool {
	pl := s.pl
	pl.mu.Lock()
	b, rate, bends := pl.stream(true), pl.rate, pl.bends
	var delay time.Duration
	s.volume = 1
	if !s.apart {
		delay, s.volume = pl.heardIn(), pl.volume
	}
	now := pl.at(time.Now().Add(delay)) // when this is heard
	if pl.closed || !pl.running || b == nil || rate <= 0 {
		pl.mu.Unlock()
		return s.quiet()
	}
	at, allowed := s.at, gapAllowed
	if s.stretch != nil {
		at -= time.Duration(s.stretch.ahead() / s.frameRate * float64(time.Second))
	}
	if rate != s.rate {
		// What was asked for before the change is still to be heard.
		allowed, s.rate = 30*time.Millisecond, rate
	}
	jumped := false
	if d := at - now; d < -allowed || d > allowed {
		s.at, s.stretch = now, nil
		jumped = true
		pl.follow(0)
	} else if pl.clock != nil {
		pl.follow(d)
	}
	if s.stretch != nil {
		var ok bool
		if bends || math.Abs(rate-1) < 0.001 {
			s.left, s.right = s.stretch.rest()
			s.stretch, ok = nil, len(s.left) > 0
			s.step = s.frameRate / soundRate * rate
		} else if s.left, s.right, ok = s.stretch.next(rate); ok {
			s.step = s.frameRate / soundRate
		}
		if ok {
			pl.mu.Unlock()
			return true
		}
	}
	i := b.after(s.at - 5*time.Millisecond)
	if !jumped && s.d != nil {
		// The one after the last, however short they are.
		i = b.after(s.last + 1)
	}
	if i >= len(b.samples) || b.samples[i].decode > s.at+gapAllowed || pl.locked(&b.samples[i]) {
		pl.mu.Unlock()
		return s.quiet()
	}
	f := b.samples[i]
	var before []mediaSample // to decode first
	if jumped && s.warm > 0 {
		s.d = nil
	}
	if s.d == nil || f.track != s.track {
		var err error
		s.track, s.stretch = f.track, nil
		if s.d, s.frameRate, s.warm, err = openSound(f.track); err != nil {
			s.d = nil
		}
		before = append(before, b.samples[max(0, i-s.warm):i]...)
	}
	key, keys := pl.keyOf(&f), make([][]byte, len(before))
	for i := range before {
		keys[i] = pl.keyOf(&before[i])
	}
	pl.mu.Unlock()
	s.at, s.last = f.end, f.decode
	if s.d == nil {
		return s.quiet()
	}
	for i, b := range before {
		if data, err := b.opened(keys[i]); err == nil {
			_, _ = s.d.Decode(data)
		}
	}
	var out [][]float32
	data, err := f.opened(key)
	if err == nil {
		out, err = s.d.Decode(data)
		pl.mu.Lock()
		pl.heard += len(data)
		pl.mu.Unlock()
	}
	if err != nil || len(out) == 0 { // maybe none yet, then the next follows
		return s.quiet()
	}
	s.left, s.right = aac.Stereo(out)
	if rate := decodedRate(s.d, s.frameRate); rate != s.frameRate {
		s.frameRate, s.stretch = rate, nil
	}
	s.step = s.frameRate / soundRate * rate
	if bends || math.Abs(rate-1) < 0.001 {
		return true
	}
	if s.stretch == nil {
		s.stretch = newStretch(s.frameRate)
	}
	s.stretch.add(s.left, s.right)
	return false
}

// quiet has silence play for a moment.
func (s *soundStream) quiet() bool {
	s.left, s.right, s.step = silence, silence, 1
	return true
}

// meetMedia notes a new element which may have something to load.
func (p *Page) meetMedia(n *dom.Node) {
	if (n.Tag == "video" || n.Tag == "audio") && !p.metMedia.get(n) {
		p.metMedia.put(n, true)
		p.newMedia = true
	}
}

// HasMedia reports whether the page has video or audio to look after, whose
// decoders and downloads tell nobody when they have something. One that
// shows what it does before it is played needs nothing.
func (p *Page) HasMedia() bool {
	if p == nil || p.mediaEls == nil {
		return false
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		rests := pl.resting && pl.err == nil && pl.ready >= 2 && (pl.stream(false) == nil || pl.pic != nil)
		pl.mu.Unlock()
		if !rests {
			return true
		}
	}
	return p.newMedia
}

// PlayingVideo reports whether any video element on the page is actively playing.
func (p *Page) PlayingVideo() bool {
	if p == nil || p.mediaEls == nil {
		return false
	}
	for _, pl := range p.mediaEls.players {
		pl.mu.Lock()
		playing := pl.running && pl.stream(false) != nil
		pl.mu.Unlock()
		if playing {
			return true
		}
	}
	return false
}

// closeMedia stops every player.
func (p *Page) closeMedia() {
	p.closeFloat()
	for u := range p.blobs {
		p.fetcher.DropBlob(u)
	}
	p.blobs = nil
	if p.mediaEls == nil {
		return
	}
	for _, pl := range p.mediaEls.players {
		pl.end()
	}
	p.mediaKeys.see(p, false, false, false)
	p.mediaEls = nil
}

// mediaLooks tells the styles that n is now to, of the states of a media element.
func (p *Page) mediaLooks(n *dom.Node, to dom.State) {
	const all = dom.Plays | dom.Seeks | dom.Buffers | dom.Mutes | dom.Loud
	was := n.State & all
	n.State = n.State&^all | to&all
	if p.styler != nil && p.styler.Uses(was^to&all) {
		n.MarkStyle(dom.StyleAttr)
		p.stylesDirty = true
	}
}
