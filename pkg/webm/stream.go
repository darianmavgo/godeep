package webm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"time"

	"godeep/pkg/mp4"
)

const (
	idSeek         uint32 = 0x4DBB
	idSeekID       uint32 = 0x53AB
	idSeekPosition uint32 = 0x53AC

	idCuePoint           uint32 = 0xBB
	idCueTime            uint32 = 0xB3
	idCueTrackPositions  uint32 = 0xB7
	idCueTrack           uint32 = 0xF7
	idCueClusterPosition uint32 = 0xF1
)

// ErrShort is that an element's end isn't there yet.
var ErrShort = errShort

// Block is one sample as a Demuxer finds it.
type Block struct {
	mp4.Sample
	Track *mp4.Track
	End   time.Duration // Decode, if the file doesn't say
}

// A Demuxer reads a WebM file one element after the other, without an index
// of all of it. It can begin at any cluster once it has read the tracks.
type Demuxer struct {
	r         *bufReader
	p         parser
	clusterTS uint64
	clusterTo int64 // where the cluster ends, 0 if it doesn't say
	segment   int64 // where the segment's content begins
	cuesAt    int64 // 0: not said
	tracks    []*mp4.Track
	begun     bool // a header was there

	// Strict is that bytes that can't be of a WebM file are an error, and
	// aren't passed over.
	Strict bool
}

// NewDemuxer reads from r, which has size bytes.
func NewDemuxer(r io.ReaderAt, size int64) *Demuxer {
	d := &Demuxer{r: &bufReader{r: r, size: size}}
	d.reset()
	return d
}

func (d *Demuxer) reset() {
	d.p = parser{timestampScale: defaultTimestampScale, byNum: map[uint64]*trackBuilder{}}
	d.tracks, d.cuesAt = nil, 0
}

// Feed gives the Demuxer other bytes to read, from 0.
func (d *Demuxer) Feed(b []byte) {
	d.r.r, d.r.size = bytes.NewReader(b), int64(len(b))
	d.r.bufStart, d.r.bufEnd = 0, 0
}

// Rebase has the bytes that are fed next begin at at of the last ones. It
// reports whether that is in the middle of a cluster.
func (d *Demuxer) Rebase(at int64) bool {
	d.clusterTo = max(d.clusterTo-at, 0)
	return d.clusterTo > 0
}

// Tracks are the streams, nil before they were read.
func (d *Demuxer) Tracks() []*mp4.Track { return d.tracks }

// Duration is how long the file says it is, or 0.
func (d *Demuxer) Duration() time.Duration {
	return time.Duration(d.p.infoDuration * float64(d.p.timestampScale))
}

func (d *Demuxer) header(at int64) (id uint32, from, to int64, unknown bool, err error) {
	head, err := d.r.peek(at, 12)
	if err != nil {
		return 0, 0, 0, false, err
	}
	id, n, err := readID(head)
	if err != nil {
		return 0, 0, 0, false, err
	}
	size, m, unknown, err := readVINT(head[n:])
	if err != nil {
		return 0, 0, 0, false, err
	}
	from = at + int64(n+m)
	if unknown || size > 1<<60 {
		return id, from, d.r.size, true, nil
	}
	return id, from, from + int64(size), false, nil
}

// Step reads the element at at, and returns where the next one begins and
// the samples it has. The segment and its clusters are entered: what is in
// them comes next. ErrShort is that the element ends after what there is.
func (d *Demuxer) Step(at int64) (next int64, blocks []Block, err error) {
	id, from, to, unknown, err := d.header(at)
	if err != nil {
		return at, nil, err
	}
	if !d.begun && id != idEBML {
		return at, nil, errors.New("webm: not a WebM stream")
	}
	d.begun = true
	d.p.strict = d.Strict
	switch id {
	case idSegment:
		d.segment = from
		return from, nil, nil
	case idCluster:
		d.clusterTS, d.clusterTo = 0, to
		if unknown {
			d.clusterTo = 0
		}
		return from, nil, nil
	}
	if unknown {
		return at, nil, errors.New("webm: an element of unknown size")
	}
	switch id {
	case idEBML, idInfo, idTracks, idSeekHead, idTimestamp:
		if to-from > maxMetaSize {
			return at, nil, errors.New("webm: a header is too large")
		}
		if to > d.r.size {
			return at, nil, ErrShort
		}
		body, err := d.r.readBytes(from, to-from)
		if err != nil {
			return at, nil, err
		}
		switch id {
		case idEBML:
			d.reset()
			err = parseEBMLHeader(body)
		case idInfo:
			err = d.p.parseInfo(body)
		case idTracks:
			d.p.tracks, d.p.byNum, d.tracks = nil, map[uint64]*trackBuilder{}, nil
			if err = d.p.parseTracks(body); err == nil {
				for _, tb := range d.p.tracks {
					d.tracks = append(d.tracks, &tb.track)
				}
			}
		case idSeekHead:
			err = d.seekHead(body)
		case idTimestamp:
			d.clusterTS, err = readUint(body)
		}
		return to, nil, err
	case idSimpleBlock, idBlockGroup:
		if to > d.r.size {
			return at, nil, ErrShort
		}
		if to-from > 64<<20 {
			return at, nil, errors.New("webm: a block is too large")
		}
		known := len(d.p.tracks)
		if id == idSimpleBlock {
			_, _, err = d.p.parseBlock(d.r, from, to, d.clusterTS, true)
		} else {
			err = d.p.parseBlockGroup(d.r, from, to, d.clusterTS)
		}
		for i, tb := range d.p.tracks {
			for _, rs := range tb.samples {
				if i < known && err == nil {
					s, end := tb.sample(rs, d.p.timestampScale)
					blocks = append(blocks, Block{s, &tb.track, end})
				}
			}
			tb.samples = tb.samples[:0]
		}
		if d.Strict && err == nil && len(d.p.tracks) > known {
			err = errors.New("webm: a block of a track that there isn't")
		}
		// A block of a track that wasn't announced made one.
		for _, tb := range d.p.tracks[known:] {
			delete(d.p.byNum, tb.num)
		}
		d.p.tracks, d.p.totalSamples = d.p.tracks[:known], 0
		return to, blocks, err
	}
	if d.Strict && !passedOver[id] {
		return at, nil, errors.New("webm: not an element of a WebM file")
	}
	return to, nil, nil // which may be past the end
}

// passedOver are the elements that a file may have and nobody here needs.
var passedOver = map[uint32]bool{
	idCues: true, idAttachments: true, idChapters: true, idTags: true, idVoid: true, idCRC32: true,
	0xA7: true, 0xAB: true, 0x5854: true, 0xAF: true, // of a cluster: position, the last one's size, silent tracks, an encrypted block
}

func (d *Demuxer) seekHead(b []byte) error {
	return eachChild(b, func(id uint32, body []byte) error {
		if id != idSeek {
			return nil
		}
		var what, where uint64
		err := eachChild(body, func(id uint32, body []byte) (err error) {
			switch id {
			case idSeekID:
				what, err = readUint(body)
			case idSeekPosition:
				where, err = readUint(body)
			}
			return err
		})
		if uint32(what) == idCues && where < 1<<60 {
			d.cuesAt = d.segment + int64(where)
		}
		return err
	})
}

// A Stream reads a WebM file from any moment.
type Stream struct {
	*Demuxer
	first  int64 // cluster
	at     int64
	cues   []cue // by time
	Length time.Duration
}

type cue struct {
	time time.Duration
	at   int64
}

// OpenStream reads a file's headers, and little of the rest.
func OpenStream(r io.ReaderAt, size int64) (*Stream, error) {
	s := &Stream{Demuxer: NewDemuxer(r, size)}
	magic, err := s.r.peek(0, 4)
	if err != nil || !IsEBML(magic) {
		return nil, errors.New("webm: not an EBML file")
	}
	for at := int64(0); s.first == 0; {
		id, _, _, _, err := s.header(at)
		if err != nil {
			return nil, err
		}
		if id == idCluster {
			s.first = at
			break
		}
		if id == idCues {
			s.cuesAt = at
		}
		if at, _, err = s.Step(at); err != nil {
			return nil, err
		}
	}
	if len(s.tracks) == 0 {
		return nil, errors.New("webm: no tracks before the first cluster")
	}
	if s.cuesAt > 0 && s.cuesAt < size {
		if err := s.readCues(); err != nil {
			return nil, err
		}
	}
	s.at = s.first
	if s.Length = s.Duration(); s.Length <= 0 { // recorded live
		if s.Length, err = s.lastTime(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// readCues reads the index. A damaged one is as none.
func (s *Stream) readCues() error {
	id, from, to, unknown, err := s.header(s.cuesAt)
	if err != nil || id != idCues || unknown || to > s.r.size || to-from > maxMetaSize {
		return nil
	}
	body, err := s.r.readBytes(from, to-from)
	if err != nil {
		return err
	}
	video := uint64(0)
	for _, tb := range s.p.tracks {
		if tb.track.Kind == "vide" && video == 0 {
			video = tb.num
		}
	}
	var cues []cue
	err = eachChild(body, func(id uint32, body []byte) error {
		if id != idCuePoint {
			return nil
		}
		var when uint64
		return eachChild(body, func(id uint32, body []byte) (err error) {
			switch id {
			case idCueTime:
				when, err = readUint(body)
			case idCueTrackPositions:
				var track, where uint64
				err = eachChild(body, func(id uint32, body []byte) (err error) {
					switch id {
					case idCueTrack:
						track, err = readUint(body)
					case idCueClusterPosition:
						where, err = readUint(body)
					}
					return err
				})
				if err == nil && where < uint64(s.r.size) && (video == 0 || track == video) {
					cues = append(cues, cue{ticksToDuration(int64(when), s.p.timestampScale), s.segment + int64(where)})
				}
			}
			return err
		})
	})
	for i, c := range cues {
		if i > 0 && (c.time < cues[i-1].time || c.at < cues[i-1].at) || c.at < s.first {
			return nil
		}
	}
	if err == nil {
		s.cues = cues
	}
	return nil
}

// Next returns the samples that come next, and io.EOF after the last.
func (s *Stream) Next() ([]Block, error) {
	for s.at < s.r.size {
		id, _, _, _, err := s.header(s.at)
		if err == nil && (id == idEBML || id == idSegment) {
			break // another file is behind this one
		}
		if errors.Is(err, errShort) || errors.Is(err, errBadVINT) {
			break // cut short, or something that isn't WebM behind it
		}
		if err != nil {
			return nil, err
		}
		next, blocks, err := s.Step(s.at)
		if errors.Is(err, ErrShort) {
			break
		}
		if err != nil {
			return nil, err
		}
		s.at = next
		if len(blocks) > 0 {
			return blocks, nil
		}
	}
	s.at = s.r.size
	return nil, io.EOF
}

// Seek goes to where decoding for the moment t can begin.
func (s *Stream) Seek(t time.Duration) error {
	if len(s.cues) > 0 {
		s.at = s.first
		for _, c := range s.cues {
			if c.time > t {
				break
			}
			s.at = c.at
		}
		return nil
	}
	// Without an index: by halves, then back until there is a picture that
	// needs no other.
	for back := time.Duration(0); ; back = 2*back + time.Second {
		at, err := s.clusterFor(t - back)
		if err != nil {
			return err
		}
		if at > s.first {
			ok, err := s.keyed(at, t)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
		}
		s.at = at
		return nil
	}
}

// keyed reports whether there is a key picture between at and t.
func (s *Stream) keyed(at int64, t time.Duration) (bool, error) {
	video := false
	for _, tr := range s.tracks {
		video = video || tr.Kind == "vide"
	}
	if !video {
		return true, nil
	}
	s.at = at
	for {
		blocks, err := s.Next()
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		for _, b := range blocks {
			if b.Track.Kind != "vide" {
				continue
			}
			if b.Decode > t || b.Key {
				return b.Decode <= t, nil
			}
		}
	}
}

// clusterFor finds the last cluster that begins at t or before.
func (s *Stream) clusterFor(t time.Duration) (int64, error) {
	lo, hi := s.first, s.r.size
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		at, when, err := s.clusterFrom(mid, hi)
		if err != nil {
			return 0, err
		}
		if at < 0 || when > t {
			hi = mid
		} else {
			lo = at
		}
	}
	return lo, nil
}

// clusterFrom finds the first cluster that begins in [from, to), or -1.
func (s *Stream) clusterFrom(from, to int64) (at int64, when time.Duration, err error) {
	magic := binary.BigEndian.AppendUint32(nil, idCluster)
	for from < to {
		b, err := s.r.peek(from, int(min(32<<10, s.r.size-from)))
		if err != nil {
			return 0, 0, err
		}
		i := bytes.Index(b, magic)
		if i < 0 {
			from += int64(max(1, len(b)-3))
			continue
		}
		at := from + int64(i)
		if at >= to {
			break
		}
		if when, ok, err := s.clusterTime(at); err != nil {
			return 0, 0, err
		} else if ok {
			return at, when, nil
		}
		from = at + 1 // it only looked like one
	}
	return -1, 0, nil
}

// clusterTime reads the time at the beginning of a cluster.
func (s *Stream) clusterTime(at int64) (when time.Duration, ok bool, err error) {
	bad := func(err error) (time.Duration, bool, error) {
		if err == nil || errors.Is(err, errShort) || errors.Is(err, errBadVINT) || err == io.EOF {
			return 0, false, nil
		}
		return 0, false, err
	}
	_, at, _, _, err = s.header(at)
	if err != nil {
		return bad(err)
	}
	for range 4 { // a checksum or the like may be before it
		id, from, to, unknown, err := s.header(at)
		if err != nil {
			return bad(err)
		}
		if unknown || to > s.r.size || to-from > 1<<10 {
			return 0, false, nil
		}
		if id == idTimestamp && to-from <= 8 {
			b, err := s.r.readBytes(from, to-from)
			if err != nil {
				return bad(err)
			}
			v, _ := readUint(b)
			return ticksToDuration(int64(v), s.p.timestampScale), v < 1<<48, nil
		}
		at = to
	}
	return 0, false, nil
}

// lastTime is when the last sample ends.
func (s *Stream) lastTime() (time.Duration, error) {
	at, err := s.clusterFor(1 << 62)
	if err != nil {
		return 0, err
	}
	s.at = at
	var end, step, last time.Duration
	for {
		blocks, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		for _, b := range blocks {
			if b.Track == s.tracks[0] {
				step, last = b.Decode-last, b.Decode
			}
			end = max(end, b.End)
		}
	}
	if step > 0 && step < time.Second {
		end = max(end, last+step)
	}
	s.at = s.first
	return end, nil
}
