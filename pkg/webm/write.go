package webm

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"time"
)

// WriteTrack is a track of a file that a Writer makes.
type WriteTrack struct {
	Codec   string // V_VP8, A_OPUS, A_PCM/FLOAT/IEEE...
	Private []byte

	Width, Height int // of video

	Rate, Channels, Bits int // of sound
}

// Writer makes a WebM or Matroska file. It is made in one go, with its length
// and an index, or in parts that can be read as they come.
type Writer struct {
	doc    string
	tracks []WriteTrack
	ids    []uint64
	live   bool
	begun  bool   // the head was given out
	done   []byte // clusters that are complete, or what was not taken yet if live

	cluster []byte // the blocks of the current one
	first   time.Duration
	open    bool
	last    time.Duration
	cues    []writtenCue
	waiting [][]block // of each track, until the others have come as far
}

type writtenCue struct{ at, place int64 }

type block struct {
	track int
	at    time.Duration
	key   bool
	data  []byte
}

// NewWriter makes a file of type doc, webm or matroska. live is whether it is
// taken in parts.
func NewWriter(doc string, live bool, tracks ...WriteTrack) *Writer {
	w := &Writer{doc: doc, live: live, tracks: tracks, waiting: make([][]block, len(tracks))}
	for range tracks {
		w.ids = append(w.ids, rand.Uint64()>>8|1)
	}
	return w
}

const (
	longestCluster = 30 * time.Second // a block says how far it is from the start in 16 bits
	longestWait    = 2 * time.Second  // of a track for another one that has nothing
)

// Add writes a block. Those of one track come in their order.
func (w *Writer) Add(track int, at time.Duration, key bool, data []byte) {
	w.waiting[track] = append(w.waiting[track], block{track, max(at, 0), key, data})
	for w.next(at - longestWait) {
	}
}

// next writes the earliest block that waits, if none that is earlier can come,
// or if it is before late.
func (w *Writer) next(late time.Duration) bool {
	first, all := -1, true
	for i, q := range w.waiting {
		if len(q) == 0 {
			all = false
		} else if first < 0 || q[0].at < w.waiting[first][0].at {
			first = i
		}
	}
	if first < 0 || !all && w.waiting[first][0].at >= late {
		return false
	}
	b := w.waiting[first][0]
	w.waiting[first] = w.waiting[first][1:]
	w.write(b)
	return true
}

func (w *Writer) write(b block) {
	video := w.tracks[b.track].Width > 0
	b.at = max(b.at, w.last) // of another track that came too late
	if !w.open || video && b.key && len(w.cluster) > 0 || b.at-w.first >= longestCluster {
		w.close()
		w.open, w.first = true, b.at.Truncate(time.Millisecond)
	}
	w.last = b.at
	size := 4 + len(b.data)
	w.cluster = append(w.cluster, 0xa3)
	w.cluster = appendSize(w.cluster, uint64(size))
	w.cluster = append(w.cluster, 0x80|byte(b.track+1))
	w.cluster = binary.BigEndian.AppendUint16(w.cluster, uint16((b.at-w.first)/time.Millisecond))
	flags := byte(0)
	if b.key {
		flags = 0x80
	}
	w.cluster = append(append(w.cluster, flags), b.data...)
}

// close ends the current cluster.
func (w *Writer) close() {
	if len(w.cluster) == 0 {
		return
	}
	at := int64(w.first / time.Millisecond)
	w.cues = append(w.cues, writtenCue{at, int64(len(w.done))})
	body := append(element(nil, 0xe7, number(uint64(at))), w.cluster...)
	w.done = element(w.done, 0x1f43b675, body)
	w.cluster, w.open = w.cluster[:0], false
}

// Take gives what was written since the last call. A file that was to be made
// in one go comes in parts from now on.
func (w *Writer) Take() []byte {
	for w.next(math.MaxInt64) {
	}
	w.close()
	w.live = true
	out := w.done
	if !w.begun {
		w.begun = true
		out = append(w.head(), out...)
	}
	w.done, w.cues = nil, nil
	return out
}

// End gives the rest, which can be nothing, or the whole file.
func (w *Writer) End() []byte {
	if w.live {
		return w.Take()
	}
	for w.next(math.MaxInt64) {
	}
	w.close()
	return append(w.head(), w.tail()...)
}

// size8 is a size of 8 bytes, which can be written before it is known.
func size8(n uint64) []byte { return binary.BigEndian.AppendUint64(nil, n|1<<56) }

// head is all before the clusters.
func (w *Writer) head() []byte {
	var out, info, tracks []byte
	var h []byte
	for _, f := range [][2]uint64{{0x4286, 1}, {0x42f7, 1}, {0x42f2, 4}, {0x42f3, 8}} {
		h = element(h, uint32(f[0]), number(f[1]))
	}
	h = element(h, 0x4282, []byte(w.doc))
	h = element(h, 0x4287, number(4))
	h = element(h, 0x4285, number(2))
	out = element(out, 0x1a45dfa3, h)

	info = element(info, 0x2ad7b1, number(uint64(time.Millisecond)))
	if !w.live {
		info = element(info, 0x4489, float(float64(w.last)/float64(time.Millisecond)))
	}
	info = element(info, 0x4d80, []byte("Gomium"))
	info = element(info, 0x5741, []byte("Gomium"))
	for i, t := range w.tracks {
		var e []byte
		e = element(e, 0xd7, number(uint64(i+1)))
		e = element(e, 0x73c5, number(w.ids[i]))
		if t.Width > 0 {
			e = element(e, 0x83, number(1))
			e = element(e, 0x86, []byte(t.Codec))
			if len(t.Private) > 0 {
				e = element(e, 0x63a2, t.Private)
			}
			e = element(e, 0xe0, element(element(nil, 0xb0, number(uint64(t.Width))), 0xba, number(uint64(t.Height))))
		} else {
			e = element(e, 0x83, number(2))
			e = element(e, 0x86, []byte(t.Codec))
			if len(t.Private) > 0 {
				e = element(e, 0x63a2, t.Private)
			}
			s := element(nil, 0xb5, float(float64(t.Rate)))
			s = element(s, 0x9f, number(uint64(t.Channels)))
			if t.Bits > 0 {
				s = element(s, 0x6264, number(uint64(t.Bits)))
			}
			e = element(e, 0xe1, s)
		}
		tracks = element(tracks, 0xae, e)
	}
	body := element(element(nil, 0x1549a966, info), 0x1654ae6b, tracks)
	out = append(out, 0x18, 0x53, 0x80, 0x67)
	if w.live {
		out = append(out, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
		return append(out, body...)
	}

	// Where things are, from the start of the segment. Its places have 8 bytes, so
	// that its own size is known.
	seek := func(places [3]int) (s []byte) {
		for i, id := range []uint32{0x1549a966, 0x1654ae6b, 0x1c53bb6b} {
			e := element(nil, 0x53ab, binary.BigEndian.AppendUint32(nil, id))
			e = element(e, 0x53ac, binary.BigEndian.AppendUint64(nil, uint64(places[i])))
			s = element(s, 0x4dbb, e)
		}
		return element(nil, 0x114d9b74, s)
	}
	n := len(seek([3]int{}))
	infoSize := len(element(nil, 0x1549a966, info))
	body = append(seek([3]int{n, n + infoSize, n + len(body) + len(w.done)}), body...)
	for i := range w.cues {
		w.cues[i].place += int64(len(body))
	}
	out = append(out, size8(uint64(len(body)+len(w.tail())))...)
	return append(out, body...)
}

// tail is the clusters and the index to them.
func (w *Writer) tail() []byte {
	var index []byte
	track := 0
	for i, t := range w.tracks {
		if t.Width > 0 {
			track = i
		}
	}
	for _, c := range w.cues {
		place := element(element(nil, 0xf7, number(uint64(track+1))), 0xf1, number(uint64(c.place)))
		index = element(index, 0xbb, element(element(nil, 0xb3, number(uint64(c.at))), 0xb7, place))
	}
	out := w.done[:len(w.done):len(w.done)]
	if len(index) == 0 {
		return out
	}
	return element(out, 0x1c53bb6b, index)
}

func number(v uint64) []byte {
	b := binary.BigEndian.AppendUint64(nil, v)
	for len(b) > 1 && b[0] == 0 {
		b = b[1:]
	}
	return b
}

func float(v float64) []byte {
	return binary.BigEndian.AppendUint32(nil, math.Float32bits(float32(v)))
}

func appendSize(out []byte, n uint64) []byte {
	size := 1
	for n >= 1<<(7*size)-1 {
		size++
	}
	n |= 1 << (7 * size)
	for i := size - 1; i >= 0; i-- {
		out = append(out, byte(n>>(8*i)))
	}
	return out
}

func element(out []byte, id uint32, body []byte) []byte {
	for i := 3; i >= 0; i-- {
		if b := byte(id >> (8 * i)); id>>(8*i) != 0 {
			out = append(out, b)
		}
	}
	return append(appendSize(out, uint64(len(body))), body...)
}
