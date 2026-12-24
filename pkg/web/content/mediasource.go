package content

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"godeep/pkg/mp4"
)

// What a SourceBuffer does with what is appended, besides keeping it: the
// append window, sequence mode and the state that its parser is in.

// appending is that part of a mediaBuffer.
type appending struct {
	staged   []byte        // appended, and not looked at yet
	started  bool          // an initialization segment was there
	inside   bool          // a WebM cluster has begun, and its end wasn't there yet
	from, to time.Duration // the append window; to is 0 for none
	group    *frameGroup
	mime     string   // the type that the page named
	held     string   // what the last initialization segment has, in words
	codecs   []string // that the type names, nil if it doesn't
	raw      string   // mp3 or aac, for frames without a container
	kinds    [2]int   // how many pictures and sounds the first initialization segment had
}

// frameGroup is the frames that came one after another, of a buffer and its
// mate together.
type frameGroup struct {
	sequence   bool // frames go after the ones before, whatever time they say
	begin      bool // the next frame goes to start
	start, end time.Duration
	first      time.Duration         // when it begins
	had        map[*mediaBuffer]bool // the streams that have a frame of it
}

// from is when the range begins that the next frames of a stream begin, if they
// do: with the group, of which other streams may have come before, in segments
// of their own or in the same one cut in pieces. The first of what was added is
// shown at first.
func (g *frameGroup) from(b *mediaBuffer, first time.Duration) time.Duration {
	if g == nil {
		return first
	}
	if g.had == nil || first < g.first || first > g.end+time.Second {
		g.first, g.had = first, map[*mediaBuffer]bool{}
	}
	if g.had[b] {
		return first
	}
	g.had[b] = true
	return g.first
}

// stop forgets a segment that was cut short.
func (b *mediaBuffer) stop() {
	b.staged, b.pending, b.skip, b.inside = nil, nil, 0, false
	if g := b.group; g != nil {
		if g.had = nil; g.sequence {
			g.start, g.begin = g.end, true
		}
	}
}

// parsing reports whether a media segment has begun and not ended.
func (b *mediaBuffer) parsing() bool {
	if b.webm != nil || b.raw != "" || len(b.pending) < 8 {
		return b.inside
	}
	switch string(b.pending[4:8]) {
	case "moof", "mdat", "styp":
		return true
	}
	return false
}

func (b *mediaBuffer) setOffset(d time.Duration) bool {
	if b.parsing() {
		return false
	}
	b.moveTo(d)
	if g := b.group; g != nil && g.sequence {
		g.start, g.begin = d, true
	}
	return true
}

func (b *mediaBuffer) moveTo(d time.Duration) {
	b.offset = d
	if b.mate != nil {
		b.mate.offset = d
	}
}

func (b *mediaBuffer) setMode(sequence bool) bool {
	if b.parsing() {
		return false
	}
	if g := b.group; g != nil {
		if g.sequence = sequence; sequence {
			g.start, g.begin = g.end, true
		}
	}
	return true
}

func (b *mediaBuffer) setWindow(from, to time.Duration) {
	b.from, b.to = from, to
	if b.mate != nil {
		b.mate.from, b.mate.to = from, to
	}
}

// place moves the offset, in sequence mode, so that frames whose first is
// shown at first go after the ones before.
func (b *mediaBuffer) place(first time.Duration) {
	g := b.group
	if g == nil || !g.sequence {
		return
	}
	at := g.start
	if !g.begin {
		if at = g.end; (first + b.offset - at).Abs() <= gapAllowed {
			return
		}
	}
	g.begin = false
	b.moveTo(at - first)
}

// inWindow is what of add is in the append window: whole frames, and after
// one that isn't only from the next key frame on.
func (b *mediaBuffer) inWindow(add []mediaSample) []mediaSample {
	if b.from > 0 || b.to > 0 && b.to < forever {
		var in []mediaSample
		broken := false
		for _, s := range add {
			switch end := s.show + s.end - s.decode; {
			case s.show < b.from && b.from > 0 || b.to > 0 && end > b.to+time.Microsecond:
				broken = true
				continue
			case broken && !s.key:
				continue
			}
			broken = false
			s.lead = max(min(s.lead, s.show-b.from), 0)
			in = append(in, s)
		}
		add = in
	}
	if b.group != nil {
		for _, s := range add {
			b.group.end = max(b.group.end, s.show+s.end-s.decode)
		}
	}
	return add
}

// latest is when the last frame of all buffers is shown, and when the last
// one ends. pl.mu is held.
func (pl *mediaPlayer) latest() (shown, end time.Duration) {
	for _, b := range pl.bufs {
		for i := len(b.samples) - 1; i >= 0 && i > len(b.samples)-20; i-- { // they are in the order of decoding
			shown = max(shown, b.samples[i].show)
		}
		if r := b.buffered(); len(r) > 0 {
			end = max(end, r[len(r)-1])
		}
	}
	if pl.duration >= 0 {
		end = min(end, pl.duration)
	}
	return shown, end
}

// within is what of r is before the video's end. pl.mu is held.
func (pl *mediaPlayer) within(r []time.Duration) []time.Duration {
	out := append([]time.Duration(nil), r...)
	if pl.duration < 0 {
		return out
	}
	for len(out) > 0 && out[len(out)-2] >= pl.duration {
		out = out[:len(out)-2]
	}
	if n := len(out); n > 0 {
		out[n-1] = min(out[n-1], pl.duration)
	}
	return out
}

// lead has a range that begins with the first of these samples begin at from,
// where the segment they are of does.
func lead(add []mediaSample, from time.Duration) {
	if len(add) > 0 && add[0].show > from && add[0].show < from+time.Second {
		add[0].lead = add[0].show - from
	}
}

// codecsOf lists the codecs that a type names, as tracks do.
func codecsOf(mime string) (out []string) {
	_, list, _ := strings.Cut(strings.ToLower(mime), "codecs=")
	if q, ok := strings.CutPrefix(list, `"`); ok {
		list, _, _ = strings.Cut(q, `"`)
	} else {
		list, _, _ = strings.Cut(list, ";")
	}
	for _, c := range strings.Split(list, ",") {
		if c, _, _ = strings.Cut(strings.TrimSpace(c), "."); c != "" {
			out = append(out, codecName(c))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func codecName(c string) string {
	switch c = strings.ToLower(c); c {
	case "avc3":
		return "avc1"
	case "hev1":
		return "hvc1"
	case "vp8":
		return "vp08"
	case "vp9":
		return "vp09"
	case "vorbis":
		return "vorb"
	case "flac":
		return "fLaC"
	}
	return c
}

// fits is why the tracks of an initialization segment can't be taken: others
// than the type names, or than there were before.
func (b *mediaBuffer) fits(tracks []*mp4.Track) error {
	var kinds [2]int
	var have []string
	b.held = heldBy(tracks)
	for _, t := range tracks {
		switch t.Kind {
		case "vide":
			kinds[0]++
		case "soun":
			kinds[1]++
		default:
			continue
		}
		have = append(have, codecName(t.Codec))
	}
	slices.Sort(have)
	if have = slices.Compact(have); b.codecs != nil && !slices.Equal(have, b.codecs) {
		return fmt.Errorf("the segment has %s, and the type names %s", strings.Join(have, ", "), strings.Join(b.codecs, ", "))
	}
	if b.group == nil { // not a page's SourceBuffer
		return nil
	}
	if b.kinds != [2]int{} && b.kinds != kinds {
		return errors.New("the segment has other tracks than the first one")
	}
	if b.kinds = kinds; kinds == [2]int{} {
		return errors.New("the segment has no tracks")
	}
	return nil
}

// room makes room for n more bytes, of what was played a while ago.
func (b *mediaBuffer) room(n int) error {
	b.pl.mu.Lock()
	defer b.pl.mu.Unlock()
	most := maxVideoBuffer
	if b.audio {
		most = maxAudioBuffer
	}
	size := func() int {
		if b.mate != nil {
			return b.size + b.mate.size
		}
		return b.size
	}
	if size()+n > most {
		old := b.keyTime(b.pl.now() - keepBehind)
		b.cut(0, old)
		if b.mate != nil {
			b.mate.cut(0, old)
		}
	}
	if size()+n > most {
		return errors.New("QuotaExceededError: the buffer is full")
	}
	return nil
}

// explain says of a refused append what the page named and what came.
func (b *mediaBuffer) explain(err error) error {
	held := "there was no initialization segment"
	if b.held != "" {
		held = "the initialization segment has " + b.held
	}
	return fmt.Errorf("append refused: %w (the type is %.120q, %s)", err, b.mime, held)
}

// heldBy names tracks with their codecs as a type does, such as avc1.640028.
func heldBy(tracks []*mp4.Track) string {
	var all []string
	for _, t := range tracks {
		c := t.Codec
		if len(t.Config) >= 4 && (c == "avc1" || c == "avc3") {
			c = fmt.Sprintf("%s.%x", c, t.Config[1:4])
		}
		switch t.Kind {
		case "vide":
			all = append(all, fmt.Sprintf("video %.40q %dx%d", c, t.Width, t.Height))
		case "soun":
			all = append(all, fmt.Sprintf("audio %.40q %d Hz", c, t.Rate))
		default:
			all = append(all, fmt.Sprintf("a %.8q track", t.Kind))
		}
	}
	if all == nil {
		return "no tracks"
	}
	return strings.Join(all, " and ")
}
