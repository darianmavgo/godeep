// Package mp4 reads MP4, MOV and M4A files (ISO/IEC 14496-12, and Apple's
// QuickTime original): the tracks, and where each of their samples is,
// including fragmented MP4 (DASH/fMP4) streams.
package mp4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"
)

// File is an open file.
type File struct {
	Duration time.Duration
	Tracks   []*Track

	// PSSH are the boxes for key systems (pssh) as they are, one behind the
	// other: those of the index, and those of the fragments.
	PSSH, FragmentPSSH []byte
	// Err is why the fragments end before the file does, if one is damaged.
	Err error
}

// Track is one picture or sound stream.
type Track struct {
	Kind  string // "vide", "soun", or another handler
	Codec string // the sample entry's name: avc1, hvc1, vp09, mp4a, ...; mp3 for that in mp4a

	Width, Height int // as coded
	Rotation      int // degrees clockwise to turn the picture by
	Rate          int // sound: samples a second
	Channels      int

	// Config is the decoder's: the body of avcC, hvcC or vpcC, or the
	// AudioSpecificConfig.
	Config []byte

	// Delay is how much of the decoded sound's beginning isn't to be heard, if
	// the container says so itself.
	Delay time.Duration

	Samples []Sample

	// Sealed is that samples are encrypted: those that are have a Crypt.
	Sealed bool
	KeyID  []byte // of the key, if the container says it for all of them

	timescale uint32
	shift     int64 // of the presentation times, by an edit list
	trackID   uint32
	rawStsd   []byte
	seals     []sealing // of samples in no group, by description
	groups    []sealing // that the fragments can refer to
	decodeEnd int64     // running decode time in timescale ticks for fragments
}

// Sample is one picture or piece of sound.
type Sample struct {
	Offset  int64
	Size    int
	Decode  time.Duration // when to decode it
	Show    time.Duration // when to present it
	Key     bool          // decoding may begin here
	Discard time.Duration // how much of the decoded sound's end isn't to be heard, if the file says
	Crypt   *Crypt        // nil: it isn't encrypted
}

const maxSamples = 10_000_000

var errShort = errors.New("mp4: a box ends too early")

// ErrCutIndex is that a file ends within its index.
var ErrCutIndex = errors.New("mp4: the index (moov) is cut off")

// box reads the header of the box at the start of b.
func box(b []byte) (kind string, body, rest []byte, err error) {
	if len(b) < 8 {
		return "", nil, nil, errShort
	}
	size, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
	switch size {
	case 0:
		size = uint64(len(b))
	case 1:
		if len(b) < 16 {
			return "", nil, nil, errShort
		}
		size, head = binary.BigEndian.Uint64(b[8:]), 16
	}
	if size < head || size > uint64(len(b)) {
		return "", nil, nil, errShort
	}
	return string(b[4:8]), b[head:size], b[size:], nil
}

// each calls f for the boxes in b.
func each(b []byte, f func(kind string, body []byte) error) error {
	for len(b) >= 8 { // QuickTime may end a list with a zero word
		kind, body, rest, err := box(b)
		if err != nil {
			return err
		}
		if err := f(kind, body); err != nil {
			return err
		}
		b = rest
	}
	return nil
}

// Open reads the file's index; r is read again for the samples.
func Open(r io.ReaderAt, size int64) (*File, error) {
	var f *File
	var trex map[uint32]trexDefaults
	var fragmented bool
	for at := int64(0); at+8 <= size; {
		var h [16]byte
		n := min(16, size-at)
		if _, err := r.ReadAt(h[:n], at); err != nil && err != io.EOF {
			return nil, err
		}
		length, head := int64(binary.BigEndian.Uint32(h[:])), int64(8)
		switch length {
		case 0:
			length = size - at
		case 1:
			length, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		}
		kind := string(h[4:8])
		if at == 0 && kind != "ftyp" && kind != "moov" && kind != "mdat" && kind != "wide" && kind != "free" && kind != "skip" {
			return nil, errors.New("mp4: not an MP4 or MOV file")
		}
		if length < head || length > size-at {
			if f != nil {
				break // cut off or damaged: there is what came before
			}
			if kind == "moov" && at > 0 {
				return nil, ErrCutIndex
			}
			return nil, errShort
		}
		switch kind {
		case "moov":
			if length > 256<<20 {
				return nil, errors.New("mp4: the index is too large")
			}
			b := make([]byte, length-head)
			if n, err := r.ReadAt(b, at+head); n < len(b) {
				return nil, err
			}
			var err error
			f, trex, fragmented, err = index(b)
			if err != nil {
				return nil, err
			}
			if !fragmented {
				return f, nil
			}
		case "moof":
			if f != nil && fragmented {
				if length > 64<<20 {
					return nil, errors.New("mp4: fragment index is too large")
				}
				b := make([]byte, length-head)
				if n, err := r.ReadAt(b, at+head); n < len(b) {
					return nil, err
				}
				if err := f.readMoof(r, b, at, trex); err != nil {
					f.Err = err
					at = size // as above
					break
				}
			}
		}
		at += length
	}
	if f != nil {
		f.finishFragments()
		return f, nil
	}
	return nil, errors.New("mp4: no index (moov)")
}

func index(b []byte) (*File, map[uint32]trexDefaults, bool, error) {
	f := &File{}
	timescale := uint32(0)
	var trex map[uint32]trexDefaults
	fragmented := false
	err := each(b, func(kind string, body []byte) error {
		switch kind {
		case "mvhd":
			scale, length, err := header(body)
			timescale = scale
			f.Duration = ticks(int64(length), scale)
			return err
		case "trak":
			t := &Track{}
			if err := t.read(body, timescale); err != nil {
				return err
			}
			f.Tracks = append(f.Tracks, t)
		case "pssh":
			f.PSSH = appendBox(f.PSSH, kind, body)
		case "mvex":
			fragmented = true
			if trex == nil {
				trex = map[uint32]trexDefaults{}
			}
			return parseMvex(body, trex)
		}
		return nil
	})
	return f, trex, fragmented, err
}

// header reads the timescale and duration of mvhd or mdhd.
func header(b []byte) (scale uint32, length uint64, err error) {
	if len(b) > 0 && b[0] == 1 {
		if len(b) < 32 {
			return 0, 0, errShort
		}
		return binary.BigEndian.Uint32(b[20:]), binary.BigEndian.Uint64(b[24:]), nil
	}
	if len(b) < 20 {
		return 0, 0, errShort
	}
	return binary.BigEndian.Uint32(b[12:]), uint64(binary.BigEndian.Uint32(b[16:])), nil
}

// ticks converts without overflowing.
func ticks(n int64, scale uint32) time.Duration {
	if scale == 0 {
		return 0
	}
	s := int64(scale)
	return time.Duration(n/s)*time.Second + time.Duration(n%s)*time.Second/time.Duration(s)
}

func (t *Track) read(b []byte, movie uint32) error {
	var table, edits []byte
	var walk func(kind string, body []byte) error
	walk = func(kind string, body []byte) error {
		switch kind {
		case "mdia", "minf", "edts":
			return each(body, walk)
		case "tkhd":
			at := 40
			idOff := 12
			if len(body) > 0 && body[0] == 1 {
				at = 52
				idOff = 20
			}
			if len(body) < at+36 {
				return errShort
			}
			t.trackID = binary.BigEndian.Uint32(body[idOff:])
			// The matrix (a b u, c d v, ...) in 16.16.
			m := func(i int) int32 { return int32(binary.BigEndian.Uint32(body[at+4*i:])) >> 16 }
			switch a, b, c, d := m(0), m(1), m(3), m(4); {
			case a == 0 && d == 0 && b > 0 && c < 0:
				t.Rotation = 90
			case b == 0 && c == 0 && a < 0 && d < 0:
				t.Rotation = 180
			case a == 0 && d == 0 && b < 0 && c > 0:
				t.Rotation = 270
			}
		case "mdhd":
			var err error
			t.timescale, _, err = header(body)
			return err
		case "hdlr":
			if len(body) < 12 {
				return errShort
			}
			if h := string(body[8:12]); t.Kind == "" { // a second one is the data's
				t.Kind = h
			}
		case "elst":
			edits = body
		case "stbl":
			table = body
		}
		return nil
	}
	if err := each(b, walk); err != nil {
		return err
	}
	if t.Kind != "vide" && t.Kind != "soun" || table == nil {
		return nil // nothing to play
	}
	if err := t.edit(edits, movie); err != nil {
		return err
	}
	return t.table(table)
}

// edit reads the edit list: an empty edit delays the track, and the first
// other one says which time is its beginning.
func (t *Track) edit(b []byte, movie uint32) error {
	if b == nil {
		return nil
	}
	if len(b) < 8 {
		return errShort
	}
	n, size := binary.BigEndian.Uint32(b[4:]), 12
	if b[0] == 1 {
		size = 20
	}
	for b = b[8:]; n > 0 && len(b) >= size; n-- {
		var length uint64
		var start int64
		if size == 20 {
			length, start = binary.BigEndian.Uint64(b), int64(binary.BigEndian.Uint64(b[8:]))
		} else {
			length, start = uint64(binary.BigEndian.Uint32(b)), int64(int32(binary.BigEndian.Uint32(b[4:])))
		}
		if b = b[size:]; start >= 0 {
			t.shift -= start
			return nil
		}
		if movie > 0 && length < 1<<32 {
			t.shift += int64(length * uint64(t.timescale) / uint64(movie))
		}
	}
	return nil
}

// list reads a table's version, count and entries of size bytes.
func list(b []byte, size int) (n int, entries []byte, err error) {
	if len(b) < 8 {
		return 0, nil, errShort
	}
	n = int(binary.BigEndian.Uint32(b[4:]))
	if n > maxSamples || n*size > len(b)-8 {
		return 0, nil, errShort
	}
	return n, b[8:], nil
}

// table reads stbl: where the samples are, and when.
func (t *Track) table(b []byte) error {
	tables := map[string][]byte{}
	if err := each(b, func(kind string, body []byte) error {
		if tables[kind] == nil {
			tables[kind] = body
		}
		if kind == "sgpd" {
			g, err := readGroups(body)
			if g != nil {
				t.groups = g
			}
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	if err := t.entry(tables["stsd"]); err != nil {
		return err
	}
	u32 := binary.BigEndian.Uint32

	// Sizes.
	z := tables["stsz"]
	if len(z) < 12 {
		return errors.New("mp4: no sample sizes")
	}
	fixed, n := int(u32(z[4:])), int(u32(z[8:]))
	if n > maxSamples || fixed == 0 && 4*n > len(z)-12 {
		return errShort
	}
	t.Samples = make([]Sample, n)
	for i := range t.Samples {
		t.Samples[i].Size = fixed
		if fixed == 0 {
			t.Samples[i].Size = int(u32(z[12+4*i:]))
		}
	}

	// Offsets: samples lie in chunks.
	wide := 4
	chunks, err := 0, error(nil)
	offsets := tables["stco"]
	if offsets == nil {
		wide, offsets = 8, tables["co64"]
	}
	if chunks, offsets, err = list(offsets, wide); err != nil {
		return err
	}
	runs, per, err := list(tables["stsc"], 12)
	if err != nil {
		return err
	}
	at := 0
	for c, run, count := 0, 0, 0; c < chunks && at < n; c++ {
		if run < runs && int(u32(per[12*run:])) == c+1 {
			count = int(u32(per[12*run+4:]))
			run++
		}
		offset := int64(0)
		if wide == 4 {
			offset = int64(u32(offsets[4*c:]))
		} else {
			offset = int64(binary.BigEndian.Uint64(offsets[8*c:]))
		}
		for i := 0; i < count && at < n; i++ {
			t.Samples[at].Offset = offset
			offset += int64(t.Samples[at].Size)
			at++
		}
	}
	t.Samples = t.Samples[:at]

	// Times.
	count, deltas, err := list(tables["stts"], 8)
	if err != nil {
		return err
	}
	clock, i := int64(0), 0
	times := make([]int64, at)
	for e := 0; e < count; e++ {
		for k := u32(deltas[8*e:]); k > 0 && i < at; k-- {
			times[i] = clock
			clock += int64(u32(deltas[8*e+4:]))
			i++
		}
	}
	for ; i < at; i++ {
		times[i] = clock
	}
	for i, v := range times {
		t.Samples[i].Decode = ticks(v+t.shift, t.timescale)
	}
	if tables["ctts"] != nil {
		if count, deltas, err = list(tables["ctts"], 8); err != nil {
			return err
		}
		i = 0
		for e := 0; e < count; e++ {
			for k := u32(deltas[8*e:]); k > 0 && i < at; k-- {
				times[i] += int64(int32(u32(deltas[8*e+4:])))
				i++
			}
		}
	}
	for i, v := range times {
		t.Samples[i].Show = ticks(v+t.shift, t.timescale)
	}
	if tables["stss"] == nil {
		for i := range t.Samples {
			t.Samples[i].Key = true
		}
		return nil
	}
	keys, list, err := list(tables["stss"], 4)
	if err != nil {
		return err
	}
	for k := 0; k < keys; k++ {
		if i := int(u32(list[4*k:])) - 1; i >= 0 && i < at {
			t.Samples[i].Key = true
		}
	}
	return nil
}

// entry reads the first sample entry of stsd.
func (t *Track) entry(b []byte) error {
	if len(b) < 8 {
		return errors.New("mp4: no sample description")
	}
	t.rawStsd = append([]byte(nil), b...)
	kind, body, others, err := box(b[8:])
	if err != nil {
		return err
	}
	t.Codec = kind
	defer t.descriptions(others)
	var inner []byte
	if t.Kind == "vide" {
		if len(body) < 78 {
			return errShort
		}
		t.Width, t.Height = int(binary.BigEndian.Uint16(body[24:])), int(binary.BigEndian.Uint16(body[26:]))
		inner = body[78:]
	} else {
		if len(body) < 28 {
			return errShort
		}
		t.Channels, t.Rate = int(binary.BigEndian.Uint16(body[16:])), int(binary.BigEndian.Uint16(body[24:]))
		skip := 28
		switch version := binary.BigEndian.Uint16(body[8:]); version { // QuickTime's
		case 1:
			skip += 16
		case 2:
			skip += 36
		}
		if len(body) < skip {
			return errShort
		}
		inner = body[skip:]
	}
	var sealed error
	var find func(kind string, body []byte) error
	find = func(kind string, body []byte) error {
		switch kind {
		case "avcC", "hvcC", "vpcC", "av1C":
			t.Config = body
		case "sinf":
			seal, codec, err := protection(body)
			t.seals = []sealing{seal}
			if sealed = err; t.Codec == "encv" || t.Codec == "enca" { // else the configuration said it
				t.Codec = codec
			}
			t.Sealed = seal.on
		case "wave":
			return each(body, find)
		case "dOps": // as in the other containers, which have the numbers the other way round
			if len(body) >= 11 {
				t.Config = append([]byte("OpusHead\x01"), body[1], body[3], body[2], body[7], body[6], body[5], body[4], body[9], body[8])
				t.Config = append(t.Config, body[10:]...)
			}
		case "dfLa": // its rate has 20 bits, and the entry's place for it 16
			if t.Config = body; len(body) >= 42 {
				t.Rate = int(body[18])<<12 | int(body[19])<<4 | int(body[20])>>4
			}
		case "esds":
			if len(body) >= 4 {
				var kind byte
				if t.Config, kind = specific(body[4:]); kind == 0x69 || kind == 0x6b {
					t.Codec = "mp3" // MPEG-2 and MPEG-1 audio
				}
			}
		}
		return nil
	}
	if err := each(inner, find); err != nil && t.Config == nil {
		return err
	}
	return sealed
}

// specific finds the decoder's configuration in an ES descriptor (ISO/IEC
// 14496-1, 7.2.6), and what kind of stream it says it is.
func specific(b []byte) (config []byte, kind byte) {
	for len(b) >= 2 {
		tag := b[0]
		b = b[1:]
		n := 0
		for i := 0; i < 4 && len(b) > 0; i++ {
			c := b[0]
			b = b[1:]
			if n = n<<7 | int(c&0x7f); c&0x80 == 0 {
				break
			}
		}
		n = min(n, len(b))
		skip := 0
		switch tag {
		case 3: // the stream: its number and flags, then descriptors
			if n < 3 {
				return nil, kind
			}
			skip = 3
			if b[2]&0x80 != 0 {
				skip += 2
			}
			if b[2]&0x40 != 0 && n > skip {
				skip += 1 + int(b[skip])
			}
			if b[2]&0x20 != 0 {
				skip += 2
			}
		case 4: // the decoder: 13 bytes, then descriptors
			if n > 0 {
				kind = b[0]
			}
			skip = 13
		case 5:
			return b[:n], kind
		default:
			skip = n
		}
		if skip > len(b) {
			return nil, kind
		}
		b = b[skip:]
	}
	return nil, kind
}

// Read reads sample i.
func (t *Track) Read(r io.ReaderAt, i int, buf []byte) ([]byte, error) {
	s := t.Samples[i]
	if s.Size < 0 || s.Size > 64<<20 {
		return nil, fmt.Errorf("mp4: a sample of %d bytes", s.Size)
	}
	if cap(buf) < s.Size {
		buf = make([]byte, s.Size+s.Size/2)
	}
	buf = buf[:s.Size]
	if n, err := r.ReadAt(buf, s.Offset); n < len(buf) {
		return nil, err
	}
	return buf, nil
}

// Seek returns the last key sample shown at or before at.
func (t *Track) Seek(at time.Duration) int {
	last := 0
	for i, s := range t.Samples {
		if s.Key && s.Show <= at {
			last = i
		}
		if s.Decode > at {
			break
		}
	}
	return last
}

// Times are the presentation times in order.
func (t *Track) Times() []time.Duration {
	out := make([]time.Duration, len(t.Samples))
	for i, s := range t.Samples {
		out[i] = s.Show
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// AnnexB turns the config of avc1 or hvc1 into the parameter sets with
// start codes, and says how many bytes each unit's length takes in the
// samples.
func (t *Track) AnnexB() (sets []byte, lengths int, err error) {
	c := t.Config
	unit := func(n int) error {
		for ; n > 0; n-- {
			if len(c) < 2 {
				return errShort
			}
			size := int(binary.BigEndian.Uint16(c))
			if c = c[2:]; size > len(c) {
				return errShort
			}
			sets = append(append(sets, 0, 0, 0, 1), c[:size]...)
			c = c[size:]
		}
		return nil
	}
	switch t.Codec {
	case "avc1", "avc3":
		if len(c) < 7 {
			return nil, 0, errShort
		}
		lengths = int(c[4]&3) + 1
		n := int(c[5] & 31)
		if c = c[6:]; len(c) == 0 {
			return nil, 0, errShort
		}
		if err := unit(n); err != nil {
			return nil, 0, err
		}
		if len(c) == 0 {
			return nil, 0, errShort
		}
		n = int(c[0])
		c = c[1:]
		return sets, lengths, unit(n)
	case "hvc1", "hev1":
		if len(c) < 23 {
			return nil, 0, errShort
		}
		lengths = int(c[21]&3) + 1
		n := int(c[22])
		for c = c[23:]; n > 0; n-- {
			if len(c) < 3 {
				return nil, 0, errShort
			}
			count := int(binary.BigEndian.Uint16(c[1:]))
			c = c[3:]
			if err := unit(count); err != nil {
				return nil, 0, err
			}
		}
		return sets, lengths, nil
	}
	return nil, 0, fmt.Errorf("mp4: %s has no NAL units", t.Codec)
}

// StartCodes gives a sample's units start codes in place of lengths.
func StartCodes(out, sample []byte, lengths int) ([]byte, error) {
	for len(sample) > 0 {
		if len(sample) < lengths {
			return nil, errShort
		}
		n := 0
		for _, c := range sample[:lengths] {
			n = n<<8 | int(c)
		}
		if sample = sample[lengths:]; n > len(sample) {
			return nil, errShort
		}
		out = append(append(out, 0, 0, 0, 1), sample[:n]...)
		sample = sample[n:]
	}
	return out, nil
}
