package mp4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"godeep/pkg/h26x"
)

// Writer gathers an H.264 video with AAC sound and writes it the way
// YouTube asks for uploads: the index in front (a player can start before
// it has the whole file), no edit lists, BT.709 colors. The samples stay in
// memory until WriteTo.
type Writer struct {
	width, height int
	sps, pps      []byte
	video         []written
	soundConfig   []byte
	rate          int
	channels      int
	perSample     int
	sound         []written
}

type written struct {
	data []byte
	at   time.Duration // video only
	key  bool
}

// videoScale is the video track's clock: 90 kHz holds every usual frame
// rate.
const videoScale = 90000

// NewWriter starts a file with a video of this size.
func NewWriter(width, height int) *Writer { return &Writer{width: width, height: height} }

// Sound adds an AAC track: its AudioSpecificConfig, and how many samples a
// frame has.
func (w *Writer) Sound(config []byte, rate, channels, perFrame int) {
	w.soundConfig, w.rate, w.channels, w.perSample = config, rate, channels, perFrame
}

// Picture adds a picture shown from at on, as Annex B: the first one brings
// the parameter sets and begins at 0. Times must grow.
func (w *Writer) Picture(stream []byte, at time.Duration) error {
	s := written{at: at}
	for _, u := range h26x.Split(stream) {
		switch u[0] & 31 {
		case 7:
			if w.sps == nil {
				w.sps = append([]byte(nil), u...)
			}
			continue
		case 8:
			if w.pps == nil {
				w.pps = append([]byte(nil), u...)
			}
			continue
		case 9: // a delimiter, which MP4 does without
			continue
		case 5:
			s.key = true
		}
		s.data = append(binary.BigEndian.AppendUint32(s.data, uint32(len(u))), u...)
	}
	switch n := len(w.video); {
	case len(s.data) == 0:
		return errors.New("mp4: a picture without a slice")
	case n == 0 && (!s.key || len(w.sps) < 4 || w.pps == nil):
		return errors.New("mp4: a video begins with a key picture and its parameter sets")
	case n == 0 && at != 0:
		return errors.New("mp4: a video begins at 0")
	case n > 0 && clock(at) <= clock(w.video[n-1].at):
		return fmt.Errorf("mp4: a picture at %v after one at %v", at, w.video[n-1].at)
	}
	w.video = append(w.video, s)
	return nil
}

// Frame adds the next frame of sound.
func (w *Writer) Frame(b []byte) { w.sound = append(w.sound, written{data: b}) }

func clock(at time.Duration) int64 {
	return int64(at/time.Second)*videoScale + int64(at%time.Second)*videoScale/int64(time.Second)
}

// Duration is the longer track's. The last picture stays as long as the one
// before it.
func (w *Writer) Duration() time.Duration {
	return max(ticks(w.videoLength(), videoScale), ticks(int64(len(w.sound)*w.perSample), uint32(w.rate)))
}

func (w *Writer) videoLength() int64 {
	n := len(w.video)
	if n == 0 {
		return 0
	}
	return clock(w.video[n-1].at) + w.lastDelta()
}

func (w *Writer) lastDelta() int64 {
	if n := len(w.video); n > 1 {
		return clock(w.video[n-1].at) - clock(w.video[n-2].at)
	}
	return videoScale / 30
}

// atom is a box of the parts.
func atom(kind string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	b := append(binary.BigEndian.AppendUint32(make([]byte, 0, n), uint32(n)), kind...)
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func be32(v ...uint32) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

func be16(v ...uint16) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint16(b, x)
	}
	return b
}

var identity = be32(1<<16, 0, 0, 0, 1<<16, 0, 0, 0, 1<<30)

// chunk is samples of one track that lie together.
type chunk struct {
	sound       bool
	first, n    int
	size, start int64
}

// chunks orders the samples: half a second of pictures, then its sound.
func (w *Writer) chunks() []chunk {
	var out []chunk
	add := func(sound bool, list []written, from, to int) {
		if to <= from {
			return
		}
		c := chunk{sound: sound, first: from, n: to - from}
		for _, s := range list[from:to] {
			c.size += int64(len(s.data))
		}
		out = append(out, c)
	}
	v, s := 0, 0
	for end := time.Second / 2; v < len(w.video) || s < len(w.sound); end += time.Second / 2 {
		from := v
		for v < len(w.video) && w.video[v].at < end {
			v++
		}
		add(false, w.video, from, v)
		from = s
		for s < len(w.sound) && ticks(int64(s*w.perSample), uint32(w.rate)) < end {
			s++
		}
		add(true, w.sound, from, s)
	}
	at := int64(0)
	for i := range out {
		out[i].start = at
		at += out[i].size
	}
	return out
}

// WriteTo writes the file.
func (w *Writer) WriteTo(to io.Writer) (int64, error) {
	if len(w.video) == 0 {
		return 0, errors.New("mp4: no pictures")
	}
	chunks := w.chunks()
	last := chunks[len(chunks)-1]
	data := last.start + last.size
	head := atom("ftyp", []byte("isom"), be32(0x200), []byte("isomiso2avc1mp41"))
	// The index says where the samples are, which depends on its size, which
	// doesn't depend on what it says.
	size := int64(len(head)) + int64(len(w.index(chunks, 0))) + 8
	if size+data > 1<<32-1 {
		return 0, errors.New("mp4: the film is over 4 GB")
	}
	head = append(head, w.index(chunks, size)...)
	head = append(append(head, be32(uint32(data+8))...), "mdat"...)
	n, err := to.Write(head)
	total := int64(n)
	for _, c := range chunks {
		list := w.video
		if c.sound {
			list = w.sound
		}
		for _, s := range list[c.first : c.first+c.n] {
			if err != nil {
				return total, err
			}
			n, err = to.Write(s.data)
			total += int64(n)
		}
	}
	return total, err
}

func (w *Writer) index(chunks []chunk, base int64) []byte {
	const scale = 1000
	length := func(n int64, of int) uint32 { return uint32((n*scale + int64(of) - 1) / int64(of)) }
	total := length(w.videoLength(), videoScale)
	tracks := uint32(2)
	if w.soundConfig != nil {
		total = max(total, length(int64(len(w.sound)*w.perSample), w.rate))
		tracks++
	}
	parts := [][]byte{
		atom("mvhd", be32(0, 0, 0, scale, total, 1<<16), be16(1<<8, 0), be32(0, 0), identity, make([]byte, 24), be32(tracks)),
		w.track(false, chunks, base, length(w.videoLength(), videoScale)),
	}
	if w.soundConfig != nil {
		parts = append(parts, w.track(true, chunks, base, length(int64(len(w.sound)*w.perSample), w.rate)))
	}
	return atom("moov", parts...)
}

func (w *Writer) track(sound bool, chunks []chunk, base int64, length uint32) []byte {
	id, list, scale, ticks := uint32(1), w.video, uint32(videoScale), uint32(w.videoLength())
	loud, size, name := uint16(0), be32(uint32(w.width)<<16, uint32(w.height)<<16), "vide"
	kind, header := "VideoHandler", atom("vmhd", be32(1, 0, 0))
	entry := w.videoEntry
	if sound {
		id, list, scale, ticks = 2, w.sound, uint32(w.rate), uint32(len(w.sound)*w.perSample)
		loud, size, name = 1<<8, be32(0, 0), "soun"
		kind, header = "SoundHandler", atom("smhd", be32(0, 0))
		entry = w.soundEntry
	}

	// How long each sample lasts, in runs.
	var times, sizes, keys, runs, offsets []byte
	var count, delta uint32
	entries := uint32(0)
	flush := func() {
		if count > 0 {
			times = append(times, be32(count, delta)...)
			entries++
		}
	}
	for i, s := range list {
		d := uint32(w.perSample)
		if !sound {
			if d = uint32(w.lastDelta()); i+1 < len(list) {
				d = uint32(clock(list[i+1].at) - clock(s.at))
			}
			if s.key {
				keys = append(keys, be32(uint32(i+1))...)
			}
		}
		if d != delta {
			flush()
			count, delta = 0, d
		}
		count++
		sizes = append(sizes, be32(uint32(len(s.data)))...)
	}
	flush()
	nth, before, changes := uint32(0), 0, uint32(0)
	for _, c := range chunks {
		if c.sound != sound {
			continue
		}
		nth++
		offsets = append(offsets, be32(uint32(base+c.start))...)
		if c.n != before {
			runs = append(runs, be32(nth, uint32(c.n), 1)...)
			changes++
			before = c.n
		}
	}
	table := [][]byte{
		atom("stsd", be32(0, 1), entry()),
		atom("stts", be32(0, entries), times),
	}
	if !sound {
		table = append(table, atom("stss", be32(0, uint32(len(keys)/4)), keys))
	}
	table = append(table,
		atom("stsc", be32(0, changes), runs),
		atom("stsz", be32(0, 0, uint32(len(list))), sizes),
		atom("stco", be32(0, nth), offsets))

	return atom("trak",
		atom("tkhd", be32(3, 0, 0, id, 0, length, 0, 0), be16(0, 0, loud, 0), identity, size),
		atom("mdia",
			atom("mdhd", be32(0, 0, 0, scale, ticks), be16(0x55c4, 0)), // no language
			atom("hdlr", be32(0, 0), []byte(name), be32(0, 0, 0), []byte(kind), []byte{0}),
			atom("minf", header,
				atom("dinf", atom("dref", be32(0, 1), atom("url ", be32(1)))),
				atom("stbl", table...))))
}

func (w *Writer) videoEntry() []byte {
	config := []byte{1, w.sps[1], w.sps[2], w.sps[3], 0xff, 0xe1}
	config = append(append(config, be16(uint16(len(w.sps)))...), w.sps...)
	config = append(append(append(config, 1), be16(uint16(len(w.pps)))...), w.pps...)
	if w.sps[1] >= 100 { // High: 4:2:0, 8 bits
		config = append(config, 0xfd, 0xf8, 0xf8, 0)
	}
	return atom("avc1", make([]byte, 6), be16(1), make([]byte, 16),
		be16(uint16(w.width), uint16(w.height)), be32(72<<16, 72<<16, 0), be16(1), make([]byte, 32), be16(24, 0xffff),
		atom("avcC", config),
		atom("colr", []byte("nclx"), be16(1, 1, 1), []byte{0}), // BT.709, video range
		atom("pasp", be32(1, 1)))
}

func (w *Writer) soundEntry() []byte {
	descriptor := func(tag byte, b ...[]byte) []byte {
		n := 0
		for _, p := range b {
			n += len(p)
		}
		out := []byte{tag, 0x80, 0x80, 0x80, byte(n)}
		for _, p := range b {
			out = append(out, p...)
		}
		return out
	}
	bytes, most := 0, 0
	for _, s := range w.sound {
		bytes, most = bytes+len(s.data), max(most, len(s.data))
	}
	average := 0
	if n := len(w.sound) * w.perSample; n > 0 {
		average = int(int64(bytes) * 8 * int64(w.rate) / int64(n))
	}
	peak := most * 8 * w.rate / w.perSample
	decoder := descriptor(4, []byte{0x40, 0x15, 0, byte(most >> 8), byte(most)}, be32(uint32(peak), uint32(average)), descriptor(5, w.soundConfig))
	return atom("mp4a", make([]byte, 6), be16(1), be32(0, 0), be16(uint16(w.channels), 16, 0, 0), be32(uint32(w.rate)<<16),
		atom("esds", be32(0), descriptor(3, be16(0), []byte{0}, decoder, descriptor(6, []byte{2}))))
}
