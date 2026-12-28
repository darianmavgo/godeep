package content

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/puremedia/webm"
)

// A file that a media element's src names. It is read a block at a time, so
// it can be of any length and plays from anywhere before it all came, if
// its server takes Range requests (most do); if not it is read whole.

const (
	fileBlock    = 1 << 20 // the usual mediaFile.step
	fileBlocks   = 12      // kept, the newest
	fileAhead    = 30 * time.Second
	restingFile  = 4 << 20
	restingAhead = 5 * time.Second
)

// mediaFile reads a file at a URL. One goroutine uses it.
type mediaFile struct {
	get    func(ctx context.Context, header http.Header, most int64) (*fetch.Response, error)
	ctx    context.Context
	step   int64 // the length of a block
	most   int64 // give up on a longer file that can't be read in parts; 0: no limit
	size   int64
	limit  int64  // of one that is read whole; 0: fetch.MaxBody
	whole  []byte // all of it, if the server gave that
	blocks map[int64][]byte
	order  []int64
	url    string // where it came from, after redirects
	tag    string // the first answer's ETag: another one is another file
}

// open asks for the file's first block.
func (f *mediaFile) open() error {
	f.blocks = map[int64][]byte{}
	if f.step == 0 {
		f.step = fileBlock
	}
	_, err := f.block(0)
	return err
}

func (f *mediaFile) block(n int64) ([]byte, error) {
	if b, ok := f.blocks[n]; ok {
		return b, nil
	}
	from := n * f.step
	var res *fetch.Response
	var err error
	for try := range 3 { // a connection may break in a long film
		if try > 0 {
			select {
			case <-time.After(time.Duration(try) * 300 * time.Millisecond):
			case <-f.ctx.Done():
				return nil, f.ctx.Err()
			}
		}
		res, err = f.get(f.ctx, http.Header{"Range": {fmt.Sprintf("bytes=%d-%d", from, from+f.step-1)}}, f.most)
		var status *fetch.StatusError
		if err == nil || n == 0 && f.size == 0 || errors.As(err, &status) || errors.Is(err, fetch.ErrTooLong) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusPartialContent {
		if n != 0 {
			return nil, errors.New("the server stopped sending parts of the file")
		}
		if len(res.Body) == 0 {
			return nil, fmt.Errorf("the file is empty: %w", errNoMedia)
		}
		f.whole, f.size, f.url = res.Body, int64(len(res.Body)), res.URL
		return f.whole, nil
	}
	at, size, err := contentRange(res.Header.Get("Content-Range"))
	if err != nil {
		return nil, err
	}
	tag := res.Header.Get("ETag")
	if n == 0 {
		f.size, f.url, f.tag = size, res.URL, tag
	}
	if at != from || size != f.size || tag != f.tag || int64(len(res.Body)) != min(f.step, size-from) {
		return nil, errors.New("the server sent another part of the file than was asked for")
	}
	if len(f.order) == fileBlocks {
		delete(f.blocks, f.order[0])
		f.order = append(f.order[:0], f.order[1:]...)
	}
	f.blocks[n] = res.Body
	f.order = append(f.order, n)
	return res.Body, nil
}

// contentRange reads "bytes 0-99/1234".
func contentRange(s string) (from, size int64, err error) {
	span, total, _ := strings.Cut(strings.TrimPrefix(s, "bytes "), "/")
	first, _, _ := strings.Cut(span, "-")
	from, err = strconv.ParseInt(first, 10, 64)
	if err == nil {
		size, err = strconv.ParseInt(total, 10, 64)
	}
	if err != nil || from < 0 || size <= from {
		return 0, 0, fmt.Errorf("bad Content-Range %q", s)
	}
	return from, size, nil
}

func (f *mediaFile) ReadAt(p []byte, at int64) (int, error) {
	if at < 0 {
		return 0, errors.New("media: read before the file")
	}
	n := 0
	for n < len(p) {
		if at >= f.size {
			return n, io.EOF
		}
		var b []byte
		if f.whole != nil {
			b = f.whole[at:]
		} else {
			block, err := f.block(at / f.step)
			if err != nil {
				return n, err
			}
			b = block[at%f.step:]
		}
		m := copy(p[n:], b)
		n, at = n+m, at+int64(m)
	}
	return n, nil
}

// all is the whole file.
func (f *mediaFile) all() ([]byte, error) {
	if f.whole != nil {
		return f.whole, nil
	}
	if f.most > 0 && f.size > f.most {
		return nil, fetch.ErrTooLong
	}
	if most := cmp.Or(f.limit, fetch.MaxBody); f.size > most {
		return nil, fmt.Errorf("a file of this kind can have %d MB, this one has %d", most>>20, f.size>>20)
	}
	b := make([]byte, f.size)
	_, err := f.ReadAt(b, 0)
	return b, err
}

// mediaGetter returns what requests the media at ref for an element: like a
// picture, a file of another site plays but scripts can't read it.
func (p *Page) mediaGetter(ref string, from fetchFrom, dest string) (func(context.Context, http.Header, int64) (*fetch.Response, error), error) {
	abs, err := p.Resolve(ref)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(abs)
	if err != nil {
		return nil, err
	}
	if p.fetcher == nil {
		return nil, errors.New("this page loads nothing")
	}
	if from.csp.Upgrades() {
		u = fetch.Upgraded(u)
		abs = u.String()
	}
	if err := p.subresourceAllowed(from, dest, u, nil); err != nil {
		return nil, err
	}
	if u, err = p.secured(u, dest); err != nil {
		return nil, err
	}
	abs = u.String()
	mode, credentials := from.subresourceCORS()
	referer := fetch.ReferrerForPolicy(from.policy, from.doc.url, u)
	origin := p.initiator()
	return func(ctx context.Context, h http.Header, most int64) (*fetch.Response, error) {
		h.Set("Accept", "*/*")
		if referer != "" {
			h.Set("Referer", referer)
		}
		return p.do(ctx, fetch.Request{By: from.by, Method: http.MethodGet, URL: abs, Header: h,
			Credentials: credentials, InitiatorOrigin: origin, Mode: mode, Dest: dest, Policy: from.policy, MaxLength: most,
			Allow: func(to *url.URL) error { return p.subresourceAllowed(from, dest, to, u) }})
	}, nil
}

// load plays the file f: it finds the streams and then keeps what is around
// the clock in the buffers, until ctx ends.
func (pl *mediaPlayer) load(ctx context.Context, f *mediaFile) error {
	if err := f.open(); err != nil {
		return err
	}
	pl.mu.Lock()
	pl.fileSize, pl.fileParts = f.size, f.whole == nil
	pl.mu.Unlock()
	pl.log.state("kStarting")
	if f.size == 0 {
		return errNoMedia
	}
	head := make([]byte, min(f.size, 4096))
	if _, err := f.ReadAt(head, 0); err != nil {
		return err
	}
	var stream mediaStream
	var err error
	if f.whole == nil && f.size > restingFile { // a shorter one is read whole, and has exact times
		switch {
		case webm.IsEBML(head):
			stream, err = openWebM(f, f.size)
		case bytes.HasPrefix(head, []byte("OggS")):
			stream, err = newOgg(f, f.size)
		case isFLAC(head):
			stream, err = newFLAC(f, f.size)
		case isFrames(head):
			stream, err = newFrames(f, f.size)
		}
	} else if f.whole != nil || isFLAC(head) || isFrames(head) || webm.IsEBML(head) || bytes.HasPrefix(head, []byte("OggS")) {
		b, err := f.all()
		if err != nil {
			return err
		}
		return pl.file(b)
	}
	if err != nil {
		return err
	}
	if stream != nil {
		return pl.loadStream(ctx, stream)
	}
	open := mp4.Open
	if isWAV(head) {
		open = openWAV
	}
	index, err := open(f, f.size)
	if err != nil {
		return notOpened(err)
	}
	cut := false
	for _, t := range index.Tracks {
		cut = !inFile(t, f.size) || cut
	}
	tracks, err := pl.playable(filled(index.Tracks))
	if err != nil {
		return err
	}
	var parts []*filePart
	pl.mu.Lock()
	for _, t := range tracks {
		b := &mediaBuffer{pl: pl, audio: t.Kind == "soun", track: t}
		pl.bufs = append(pl.bufs, b)
		parts = append(parts, &filePart{b: b, t: t})
		pl.sealed = pl.sealed || t.Sealed
	}
	pl.cut = cut
	pl.duration = index.Duration
	pl.mu.Unlock()
	for ctx.Err() == nil {
		more := false
		for _, part := range parts {
			got, err := part.fill(f, pl, index.Duration)
			if err != nil {
				return err
			}
			more = more || got
		}
		pl.mu.Lock()
		eos := true
		for _, part := range parts {
			eos = eos && part.to == len(part.t.Samples)
		}
		if pl.eos != eos {
			pl.eos = eos
			pl.wake.Broadcast()
		}
		if more {
			pl.mu.Unlock()
			continue
		}
		if !pl.running && !pl.closed {
			gen := pl.gen
			rest := pl.resting
			for !pl.running && !pl.closed && pl.gen == gen && pl.resting == rest {
				pl.wake.Wait()
			}
			pl.mu.Unlock()
			continue
		}
		pl.mu.Unlock()
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

// filled leaves out the tracks without samples.
func filled(tracks []*mp4.Track) (out []*mp4.Track) {
	for _, t := range tracks {
		if len(t.Samples) > 0 {
			out = append(out, t)
		}
	}
	return out
}

// inFile leaves out what of t is behind the file's end, and reports whether
// that was nothing.
func inFile(t *mp4.Track, size int64) bool {
	for i, s := range t.Samples {
		if s.Offset < 0 || s.Size < 0 || s.Offset > size-int64(s.Size) {
			t.Samples = t.Samples[:i]
			return false
		}
	}
	return true
}

// decodeError is that something of a stream of codec can't be decoded.
type decodeError struct {
	codec string
	err   error
}

func (e *decodeError) Error() string { return e.err.Error() }
func (e *decodeError) Unwrap() error { return e.err }

// decodeMessage is the message of a MediaError for err, which came while
// something played.
func decodeMessage(err error) string {
	var d *decodeError
	if err == errSealedFile {
		return err.Error()
	}
	if !errors.As(err, &d) {
		return "PipelineStatus::PIPELINE_ERROR_READ: FFmpegDemuxer: data source error"
	}
	if d.codec == "av01" {
		return "PipelineStatus::PIPELINE_ERROR_DECODE: dav1d_get_picture() failed with error -22 on EOS"
	}
	return "PipelineStatus::PIPELINE_ERROR_DECODE: video decode error!"
}

// Why a file can't be played, as Chromium says it in MediaError.message.
var (
	errNoStreams = errors.New("PipelineStatus::DEMUXER_ERROR_NO_SUPPORTED_STREAMS: FFmpegDemuxer: no supported streams")
	errNoMedia   = errors.New("PipelineStatus::DEMUXER_ERROR_COULD_NOT_OPEN: FFmpegDemuxer: open context failed")
)

// notOpened is err, which came from opening a file, as one of those.
func notOpened(err error) error {
	if errors.Is(err, mp4.ErrCutIndex) {
		return fmt.Errorf("%w: %w", errNoStreams, err)
	}
	return fmt.Errorf("%w: %w", errNoMedia, err)
}

// noFileMessage is the message of a MediaError for err, which came before
// anything could play.
func noFileMessage(err error) string {
	for _, e := range []error{errNoStreams, errNoMedia} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "MEDIA_ELEMENT_ERROR: Format error"
}

// playable picks the first stream of each kind that can be decoded.
func (pl *mediaPlayer) playable(tracks []*mp4.Track) ([]*mp4.Track, error) {
	var out []*mp4.Track
	var kinds [2]bool
	var not []string
	for _, t := range tracks {
		k := 0
		if t.Kind == "soun" {
			k = 1
		} else if t.Kind != "vide" {
			continue
		}
		if kinds[k] {
			continue
		}
		if pl.page.barred(t.Codec) {
			not = append(not, t.Codec)
			continue
		}
		switch t.Codec {
		case "av01", "vp08", "vp09":
		case "mp4a", "Opus", "vorb", "pcm", "mp3", "fLaC":
			if _, _, _, err := openSound(t); err != nil {
				not = append(not, err.Error())
				continue
			}
		case "avc1", "avc3", "hvc1", "hev1":
			if pl.open == nil {
				not = append(not, t.Codec)
				continue
			}
		default:
			not = append(not, t.Codec)
			continue
		}
		kinds[k] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		pl.notes.add("no stream in this file can be decoded (%s)", strings.Join(not, ", "))
		return nil, errNoStreams
	}
	return out, nil
}

// filePart is one stream of a file: its samples [from, to) are in b.
type filePart struct {
	b        *mediaBuffer
	t        *mp4.Track
	from, to int
}

// fill reads the next samples if there are too few ahead of the clock. It
// reports whether it did.
func (part *filePart) fill(f io.ReaderAt, pl *mediaPlayer, end time.Duration) (bool, error) {
	b, all := part.b, part.t.Samples
	most := b.most()
	pl.mu.Lock()
	now, ahead := pl.now(), fileAhead
	if pl.resting {
		ahead, most = restingAhead, restingFile
	}
	start := part.t.Seek(now)
	if start < part.from || start > part.to { // a seek
		b.samples, b.size, b.ranges = nil, 0, nil
		part.from, part.to = start, start
	}
	if back := part.t.Seek(max(0, now-keepBehind)); back > part.from && b.size > most/2 {
		for _, s := range b.samples[:back-part.from] {
			b.size -= len(s.data)
		}
		b.samples = append([]mediaSample(nil), b.samples[back-part.from:]...)
		b.ranges = nil
		part.from = back
	}
	size, gen := b.size, pl.gen
	pl.mu.Unlock()
	if part.to >= len(all) || all[part.to].Decode > now+ahead || size >= most {
		return false, nil
	}
	// About a second at a time, so that the other stream gets its turn.
	var got []mediaSample
	n := 0
	for i := part.to; i < len(all) && n < fileBlock && all[i].Decode <= all[part.to].Decode+time.Second; i++ {
		s := all[i]
		if s.Size < 0 || s.Size > maxVideoBuffer {
			return false, errors.New("the file is damaged")
		}
		data := make([]byte, s.Size)
		if _, err := f.ReadAt(data, s.Offset); errors.Is(err, io.EOF) {
			return false, errors.New("the file is cut short")
		} else if err != nil {
			return false, err
		}
		next := end
		if i+1 < len(all) {
			next = all[i+1].Decode
		}
		got = append(got, mediaSample{track: part.t, decode: s.Decode, end: max(next, s.Decode), show: s.Show, key: s.Key, data: data})
		n += len(data)
	}
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.gen != gen {
		return true, nil // the user is elsewhere now
	}
	b.samples = append(b.samples, got...)
	b.size += n
	b.ranges = nil
	part.to += len(got)
	pl.wake.Broadcast()
	return true, nil
}

// file takes a whole file as what to play.
func (pl *mediaPlayer) file(b []byte) error {
	var bufs []*mediaBuffer
	var length time.Duration
	cut := false
	var met []*mp4.Track
	if ogg := bytes.HasPrefix(b, []byte("OggS")); ogg || isFLAC(b) || isFrames(b) {
		open := openFrames
		if ogg {
			open = openOgg
		} else if isFLAC(b) {
			open = openFLAC
		}
		t, samples, err := open(b)
		if err != nil {
			return notOpened(err)
		}
		if pl.page.barred(t.Codec) {
			return fmt.Errorf("%s isn't supported", t.Codec)
		}
		if _, _, _, err := openSound(t); err != nil {
			return err
		}
		if len(samples) == 0 {
			return errNoMedia
		}
		length = samples[len(samples)-1].end
		if n := namedLength(b); n > length+100*time.Millisecond { // it is cut off
			length, cut = n, true
		}
		mend(samples)
		bufs = []*mediaBuffer{{pl: pl, audio: true, track: t, samples: samples}}
	} else {
		open := mp4.Open
		if webm.IsEBML(b) {
			open = webm.Open
		} else if isWAV(b) {
			open = openWAV
		}
		f, err := open(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return notOpened(err)
		}
		tracks, err := pl.playable(filled(f.Tracks))
		if err != nil {
			return err
		}
		length = f.Duration
		met = tracks
		for _, t := range tracks {
			bufs = append(bufs, &mediaBuffer{pl: pl, audio: t.Kind == "soun", track: t, samples: samplesOf(t, b, f.Duration, 0)})
		}
		var end time.Duration
		for _, b := range bufs {
			if n := len(b.samples); n > 0 {
				end = max(end, b.samples[n-1].decode)
			}
		}
		cut = length > end+time.Second // and not only because the last one is long
	}
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.bufs = bufs
	pl.meetKeys(met)
	pl.sealed = !webm.IsEBML(b) && slices.ContainsFunc(met, func(t *mp4.Track) bool { return t.Sealed })
	pl.duration, pl.eos, pl.cut = length, true, cut
	pl.wake.Broadcast()
	return nil
}

// namedLength is how long the sound file b says it is, or 0.
func namedLength(b []byte) time.Duration {
	r, size := bytes.NewReader(b), int64(len(b))
	switch {
	case isFLAC(b):
		if f, err := newFLAC(r, size); err == nil {
			return f.length()
		}
	case isFrames(b):
		if m, err := newFrames(r, size); err == nil && m.frames > 0 {
			return m.when(m.frames*int64(m.perFrame) - int64(m.skip) - int64(m.pad))
		}
	}
	return 0
}

// mend has the time of frames that are damaged, and so not in all, belong to
// what is before them, or after them at the beginning: a player goes on there.
func mend(all []mediaSample) {
	all[0].lead = max(all[0].lead, all[0].show)
	for i := 1; i < len(all); i++ {
		all[i-1].end = max(all[i-1].end, all[i].decode)
	}
}
