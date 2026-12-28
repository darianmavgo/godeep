package content

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/trace"
)

// MediaLog is what the players of a tab tell the Media panel, in the words of
// Chromium's media::MediaLog (media/base/media_log*.h). It is written whether or
// not the panel is open, as there: a player is asked for what it did before.
type MediaLog struct {
	mu      sync.Mutex
	players []*MediaPlayer
	tell    []func()
}

// MediaPlayer is what one player told. Its fields are guarded by the log; Look
// gives them.
type MediaPlayer struct {
	ID   string
	Node *dom.Node // which may be nil

	log        *MediaLog
	properties []MediaProperty
	events     []MediaEvent
	messages   []MediaMessage
	errors     []MediaError
	gone       int // how many of the oldest events were let go
	changes    int

	// Only the page's goroutine:
	suspended, playing, enough bool
	size                       image.Point
}

type (
	MediaProperty struct {
		Name  string `json:"name"`
		Value string `json:"value"`
		at    int    // which change it was
	}
	MediaEvent struct {
		Time  float64 `json:"timestamp"`
		Value string  `json:"value"`
	}
	MediaMessage struct {
		Level   string `json:"level"`
		Message string `json:"message"`
	}
	MediaError struct {
		Type  string         `json:"errorType"`
		Code  int            `json:"code"`
		Stack []MediaPlace   `json:"stack"`
		Cause []MediaError   `json:"cause"`
		Data  map[string]any `json:"data"`
	}
	MediaPlace struct {
		File string `json:"file"`
		Line int    `json:"line"`
	}
)

// MediaSeen is how much of a player was seen.
type MediaSeen struct{ properties, events, messages, errors int }

// MediaNews is what is new of one.
type MediaNews struct {
	Properties []MediaProperty
	Events     []MediaEvent
	Messages   []MediaMessage
	Errors     []MediaError
}

// So much is kept.
const (
	mediaPlayersKept = 100
	mediaEventsKept  = 2000
	mediaNotesKept   = 500
)

// MediaLog is that of the tab that p is in.
func (p *Page) MediaLog() *MediaLog {
	if p.joint != nil && p.joint.page != nil {
		p = p.joint.page
	}
	return &p.mediaTold
}

// Players are those there are, the oldest first. Any goroutine may ask.
func (l *MediaLog) Players() []*MediaPlayer {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.players)
}

// Watch has news told of by f, which any goroutine may call and which must not wait for
// a page, until stop is called.
func (l *MediaLog) Watch(f func()) (stop func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.IndexFunc(l.tell, func(f func()) bool { return f == nil })
	if i < 0 {
		i = len(l.tell)
		l.tell = append(l.tell, nil)
	}
	l.tell[i] = f
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.tell[i] = nil
	}
}

// News is what m told after seen, which it moves on.
func (m *MediaPlayer) News(seen *MediaSeen) (n MediaNews) {
	m.log.mu.Lock()
	defer m.log.mu.Unlock()
	for _, x := range m.properties {
		if x.at > seen.properties {
			n.Properties = append(n.Properties, x)
		}
	}
	n.Events = slices.Clone(m.events[max(0, seen.events-m.gone):])
	n.Messages = slices.Clone(m.messages[seen.messages:])
	n.Errors = slices.Clone(m.errors[seen.errors:])
	*seen = MediaSeen{m.changes, m.gone + len(m.events), len(m.messages), len(m.errors)}
	return n
}

func (l *MediaLog) player(n *dom.Node) *MediaPlayer {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	m := &MediaPlayer{ID: fmt.Sprintf("%X", id), Node: n, log: l}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.players) == mediaPlayersKept {
		l.players = slices.Delete(l.players, 0, 1)
	}
	l.players = append(l.players, m)
	return m
}

func (m *MediaPlayer) change(f func()) {
	if m == nil {
		return
	}
	m.log.mu.Lock()
	f()
	var tell []func()
	for _, f := range m.log.tell {
		if f != nil {
			tell = append(tell, f)
		}
	}
	m.log.mu.Unlock()
	for _, f := range tell {
		f()
	}
}

type told = map[string]any

func (m *MediaPlayer) event(name string, with told) {
	v := told{"event": name}
	for k, x := range with {
		v[k] = x
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	m.change(func() {
		if len(m.events) == mediaEventsKept {
			m.events = slices.Delete(m.events, 0, mediaEventsKept/4)
			m.gone += mediaEventsKept / 4
		}
		m.events = append(m.events, MediaEvent{trace.Seconds(time.Now()), string(b)})
	})
}

// state is that the player is now in one of the states of media::PipelineImpl.
func (m *MediaPlayer) state(s string) {
	m.event("kPipelineStateChange", told{"pipeline_state": s})
}

func (m *MediaPlayer) property(name, value string) {
	m.change(func() {
		x := MediaProperty{name, value, 0}
		i := slices.IndexFunc(m.properties, func(p MediaProperty) bool { return p.Name == name })
		if i >= 0 && m.properties[i].Value == value {
			return
		}
		m.changes++
		if x.at = m.changes; i >= 0 {
			m.properties[i] = x
		} else {
			m.properties = append(m.properties, x)
		}
	})
}

func (m *MediaPlayer) message(level, format string, args ...any) {
	m.change(func() {
		if len(m.messages) < mediaNotesKept {
			m.messages = append(m.messages, MediaMessage{level, fmt.Sprintf(format, args...)})
		}
	})
}

// The codes of media/base/pipeline_status.h.
var pipelineCodes = map[string]int{
	"PIPELINE_ERROR_NETWORK": 2, "PIPELINE_ERROR_DECODE": 3, "PIPELINE_ERROR_ABORT": 5, "PIPELINE_ERROR_INITIALIZATION_FAILED": 6,
	"PIPELINE_ERROR_COULD_NOT_RENDER": 8, "PIPELINE_ERROR_READ": 9, "PIPELINE_ERROR_INVALID_STATE": 11, "DEMUXER_ERROR_COULD_NOT_OPEN": 12,
	"DEMUXER_ERROR_COULD_NOT_PARSE": 13, "DEMUXER_ERROR_NO_SUPPORTED_STREAMS": 14, "DECODER_ERROR_NOT_SUPPORTED": 15,
	"CHUNK_DEMUXER_ERROR_APPEND_FAILED": 16, "CHUNK_DEMUXER_ERROR_EOS_STATUS_DECODE_ERROR": 17, "CHUNK_DEMUXER_ERROR_EOS_STATUS_NETWORK_ERROR": 18,
}

// failed is that the player can't go on. said is the message for scripts, such as
// "PipelineStatus::PIPELINE_ERROR_READ: why". cause may be nil.
func (m *MediaPlayer) failed(said string, cause error) {
	if m == nil {
		return
	}
	kind, why, _ := strings.Cut(said, ": ")
	code, ok := pipelineCodes[strings.TrimPrefix(kind, "PipelineStatus::")]
	if !ok {
		kind, why, code = "PipelineStatus::DEMUXER_ERROR_COULD_NOT_OPEN", said, 12
	}
	m.state("kStopping")
	m.state("kStopped")
	if why != "" {
		m.message("error", "%s", why)
	}
	e := MediaError{Type: kind, Code: code, Stack: []MediaPlace{}, Cause: []MediaError{}, Data: told{}}
	if _, file, line, ok := runtime.Caller(1); ok { // of the browser, as there
		if i := strings.LastIndex(file, "pkg/web/"); i >= 0 {
			file = file[i:]
		}
		e.Stack = append(e.Stack, MediaPlace{file, line})
	}
	for ; cause != nil; cause = errors.Unwrap(cause) {
		if text := noAddress(cause.Error()); text != why && !strings.HasPrefix(text, "PipelineStatus::") {
			e.Data["reason"] = text
			break
		}
	}
	m.change(func() {
		if len(m.errors) < mediaNotesKept {
			m.errors = append(m.errors, e)
		}
	})
}

// secondsText is a time as Chromium writes it, whose own times are microseconds.
func secondsText(s float64) string {
	if math.Abs(s) < 1e9 {
		s = math.Trunc(s*1e6) / 1e6
	}
	t := strconv.FormatFloat(s, 'f', -1, 64)
	if !strings.ContainsAny(t, ".In") {
		t += ".0"
	}
	return t
}

func yes(b bool) string { return strconv.FormatBool(b) }

// The steps of a player. Only the page's goroutine calls these.

func (p *Page) mediaOpened(n *dom.Node) *MediaPlayer {
	m := p.MediaLog().player(n)
	m.event("kMediaLogCreated", told{"created": time.Now().UTC().Format("2006-01-02 15:04:05.000000 UTC")})
	origin := "null/"
	if p.Base != nil && p.Base.Host != "" {
		origin = p.Base.Scheme + "://" + p.Base.Host + "/"
	}
	m.event("kWebMediaPlayerCreated", told{"origin_url": origin})
	if p.Base != nil {
		m.property("kFrameUrl", p.Base.String())
	}
	title := p.Title
	if p.Doc != nil {
		title, _ = p.Doc.Title()
	}
	m.property("kFrameTitle", title)
	return m
}

// loads is that it plays what is at address, of which no more is told than Chromium does.
func (m *MediaPlayer) loads(address string) {
	const most = 1000
	if len(address) > most {
		address = address[:most-3] + "..."
	}
	m.event("kLoad", told{"url": strings.ToValidUTF8(address, "")})
}

// known is that the streams are found. pl.mu isn't held.
func (m *MediaPlayer) known(pl *mediaPlayer, resting bool) {
	if m == nil {
		return
	}
	var video, audio *mp4.Track
	pl.mu.Lock()
	if b := pl.stream(false); b != nil {
		video = b.track
	}
	if b := pl.stream(true); b != nil {
		audio = b.track
	}
	size, parts, length := pl.fileSize, pl.fileParts, pl.duration
	pl.mu.Unlock()
	if size > 0 {
		m.property("kTotalBytes", fmt.Sprintf("0x%x", size))
		m.property("kIsStreaming", yes(!parts))
		m.property("kIsRangeHeaderSupported", yes(parts))
		if s := length.Seconds(); s > 0 && length != forever {
			m.property("kBitrate", strconv.FormatInt(int64(float64(size)*8/s), 10))
		}
	}
	m.property("kStartTime", "0.0")
	list := func(name string, t told) {
		if b, err := json.Marshal([]told{t}); err == nil {
			m.property(name, string(b))
		}
	}
	if video != nil {
		list("kVideoTracks", videoTold(video))
		m.message("info", "Created video stream, codec: %s, coded size: %dx%d, encryption scheme: %s", pictureCodec(video.Codec), video.Width, video.Height, sealTold(video))
	}
	if audio != nil {
		list("kAudioTracks", audioTold(audio))
		m.message("info", "Created audio stream, codec: %s, channels: %d, samples_per_second: %d, encryption scheme: %s", soundCodec(audio.Codec), audio.Channels, audio.Rate, sealTold(audio))
	}
	if resting {
		m.suspended = true
		m.state("kSuspended")
		m.event("kSuspended", nil)
		m.event("kBufferingStateChanged", told{"pipeline_buffering_state": told{"for_suspended_start": true, "state": "BUFFERING_HAVE_ENOUGH"}})
	}
}

// step tells of what has changed since the last one.
func (m *MediaPlayer) step(pl *mediaPlayer, ready int, resting bool) {
	if m == nil || resting || ready < 1 {
		return
	}
	if !m.playing {
		m.playing = true
		if m.suspended {
			m.state("kResuming")
		}
		m.state("kPlaying")
		m.property("kRendererName", "RendererImpl")
		pl.mu.Lock()
		audio, video := pl.stream(true), pl.stream(false)
		pl.mu.Unlock()
		if audio != nil && audio.track != nil {
			name := "Go" + strings.ToUpper(soundCodec(audio.track.Codec)) + "Decoder"
			m.property("kAudioDecoderName", name)
			m.property("kIsPlatformAudioDecoder", "false")
			m.property("kIsAudioDecryptingDemuxerStream", yes(audio.track.Sealed))
			m.message("info", "Selected %s for audio decoding", name)
		}
		if video != nil && video.track != nil {
			m.property("kIsVideoDecryptingDemuxerStream", yes(video.track.Sealed))
		}
	}
	if m.size != pl.size && pl.size.X > 0 && pl.pic != nil {
		m.size = pl.size
		size := fmt.Sprintf("%dx%d", pl.size.X, pl.size.Y)
		m.event("kVideoSizeChanged", told{"dimensions": size})
		m.property("kResolution", size)
	}
	if enough := ready >= 3; enough != m.enough && (enough || !pl.seeking) {
		m.enough = enough
		s := told{"state": "BUFFERING_HAVE_ENOUGH", "for_suspended_start": false}
		if !enough {
			s = told{"state": "BUFFERING_HAVE_NOTHING", "for_suspended_start": false, "reason": "DEMUXER_UNDERFLOW"}
		}
		m.event("kBufferingStateChanged", told{"pipeline_buffering_state": s})
	}
}

// decodes is that the pictures are decoded by the computer or, if not platform, here.
func (m *MediaPlayer) decodes(codec string, platform bool) {
	name := "Go" + strings.ToUpper(pictureCodec(codec)) + "Decoder"
	if platform {
		name = "PlatformVideoDecoder"
	}
	m.property("kVideoDecoderName", name)
	m.property("kIsPlatformVideoDecoder", yes(platform))
	m.message("info", "Selected %s for video decoding", name)
}

func (m *MediaPlayer) length(s float64) {
	// JSON has no infinity.
	if text := secondsText(s); strings.Contains(text, "I") {
		m.event("kDurationChanged", told{"duration": "infinity"})
		m.property("kMaxDuration", "infinity")
	} else if text != "NaN" {
		m.event("kDurationChanged", told{"duration": json.RawMessage(text)})
		m.property("kMaxDuration", text)
	}
}

func (m *MediaPlayer) seeks(s float64) {
	m.event("kSeek", told{"seek_target": s})
	if m != nil && m.playing {
		m.state("kSeeking")
	}
}

func (m *MediaPlayer) sought() {
	if m != nil && m.playing {
		m.state("kPlaying")
	}
}

func (m *MediaPlayer) closed() {
	m.state("kStopping")
	m.state("kStopped")
	m.event("kWebMediaPlayerDestroyed", nil)
}

func sealTold(t *mp4.Track) string {
	if t.Sealed {
		return "CENC"
	}
	return "Unencrypted"
}

func videoTold(t *mp4.Track) told {
	size := fmt.Sprintf("%dx%d", t.Width, t.Height)
	shown := size
	if t.Rotation%180 != 0 {
		shown = fmt.Sprintf("%dx%d", t.Height, t.Width)
	}
	profile := "unknown"
	switch c := t.Config; {
	case t.Codec == "av01" && len(c) > 1:
		profile = "av1 profile " + []string{"main", "high", "pro", "unknown"}[min(c[1]>>5, 3)]
	case t.Codec == "vp09":
		profile = "vp9 profile0"
		if len(c) > 4 {
			profile = fmt.Sprintf("vp9 profile%d", c[4]&3)
		}
	case t.Codec == "vp08":
		profile = "vp8"
	case strings.HasPrefix(t.Codec, "avc") && len(c) > 1:
		if name := map[byte]string{66: "baseline", 77: "main", 88: "extended", 100: "high", 110: "high 10", 122: "high 4:2:2", 244: "high 4:4:4 predictive"}[c[1]]; name != "" {
			profile = "h264 " + name
		}
	case pictureCodec(t.Codec) == "hevc" && len(c) > 1:
		if name := map[byte]string{1: "main", 2: "main 10", 3: "main still-picture", 4: "range extensions"}[c[1]&31]; name != "" {
			profile = "hevc " + name
		}
	}
	return told{"alpha mode": "is_opaque", "codec": pictureCodec(t.Codec), "coded size": size, "encryption scheme": sealTold(t), "has extra data": len(t.Config) > 0,
		"natural size": shown, "orientation": strconv.Itoa(t.Rotation) + "°", "profile": profile, "visible rect": "0,0 " + size}
}

func audioTold(t *mp4.Track) told {
	layout := map[int]string{1: "MONO", 2: "STEREO", 3: "SURROUND", 4: "QUAD", 5: "5.0", 6: "5.1", 7: "6.1", 8: "7.1"}[t.Channels]
	if layout == "" {
		layout = "UNSUPPORTED"
	}
	return told{"channel layout": layout, "channels": t.Channels, "codec": soundCodec(t.Codec), "encryption scheme": sealTold(t), "has extra data": len(t.Config) > 0,
		"profile": "unknown", "samples per second": t.Rate, "sample format": "Float 32-bit"}
}

func pictureCodec(codec string) string {
	switch codec {
	case "av01":
		return "av1"
	case "vp08":
		return "vp8"
	case "vp09":
		return "vp9"
	case "avc1", "avc3":
		return "h264"
	case "hvc1", "hev1":
		return "hevc"
	}
	return "unknown"
}

func soundCodec(codec string) string {
	switch codec {
	case "mp4a":
		return "aac"
	case "Opus":
		return "opus"
	case "vorb":
		return "vorbis"
	case "fLaC":
		return "flac"
	case "mp3", "pcm":
		return codec
	}
	return "unknown"
}
