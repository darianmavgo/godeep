package mp4

import (
	"encoding/binary"
	"math"
	"time"
)

// LiveTrack is a track of a file that a Live makes.
type LiveTrack struct {
	Codec string // vp09, av01 or Opus: the sample entry
	// Config is the box that goes with it: vpcC, av1C or dOps.
	Config []byte

	Width, Height int // of video

	Rate, Channels int // of sound
}

// Live makes an MP4 file of samples as they come, in fragments that each begin
// with a key picture. It is made in one go, with its length and an index, or in
// parts that can be read as they come.
type Live struct {
	brand  string
	tracks []LiveTrack
	video  int // the track with pictures, or -1
	live   bool
	begun  bool     // the head was given out
	done   []byte   // fragments
	number uint32   // of them
	index  []uint64 // in pairs: when a fragment's pictures begin, and where it is in done

	open  [][]written // the current fragment's samples, by track
	first []time.Duration
	last  []time.Duration // when the last sample of a track began
	any   []bool
}

// NewLive makes a file. live is whether it is taken in parts.
func NewLive(live bool, tracks ...LiveTrack) *Live {
	w := &Live{tracks: tracks, video: -1, live: live, open: make([][]written, len(tracks)),
		first: make([]time.Duration, len(tracks)), last: make([]time.Duration, len(tracks)), any: make([]bool, len(tracks))}
	for i, t := range tracks {
		if t.Width > 0 {
			w.video, w.brand = i, t.Codec
		}
	}
	return w
}

// longestSound is how many samples a fragment without pictures has.
const longestSound = 250

// Add writes a sample. Those of one track come in their order. The file begins
// at 0, whenever the first one comes.
func (w *Live) Add(track int, at time.Duration, key bool, data []byte) {
	at = max(at, 0)
	if w.any[track] {
		at = max(at, w.last[track]+time.Millisecond)
	}
	if n := len(w.open[track]); n > 0 && (track == w.video && key || w.video < 0 && n >= longestSound) {
		w.close(track, at)
	}
	if !w.any[track] {
		w.any[track], w.first[track] = true, at
	}
	w.last[track] = at
	w.open[track] = append(w.open[track], written{data: data, at: at, key: key})
}

func (t *LiveTrack) scale() int64 {
	if t.Width > 0 {
		return videoScale
	}
	return int64(t.Rate)
}

// usual is how long the last sample of a track is shown or heard.
func (t *LiveTrack) usual() time.Duration {
	if t.Width > 0 {
		return time.Second / 30
	}
	return time.Second / 50
}

func scaled(at time.Duration, scale int64) int64 {
	return int64(at/time.Second)*scale + (int64(at%time.Second)*scale+int64(time.Second/2))/int64(time.Second)
}

// close ends the fragment. next is when the next sample of track comes, if one
// does: track is -1 otherwise.
func (w *Live) close(track int, next time.Duration) {
	var boxes [][]byte
	var data []byte
	w.number++
	boxes = append(boxes, atom("mfhd", be32(0, w.number)))
	var places []int // of the offsets of the tracks' samples in moof
	size := 8 + len(boxes[0])
	for i, list := range w.open {
		if len(list) == 0 {
			continue
		}
		t := &w.tracks[i]
		scale := t.scale()
		var entries []byte
		places = append(places, size+8+16+20+8+8, len(data))
		for k, s := range list {
			end := s.at + t.usual()
			if k+1 < len(list) {
				end = list[k+1].at
			} else if i == track {
				end = next
			}
			flags := uint32(0x2000000) // depends on nothing
			if t.Width > 0 && !s.key {
				flags = 0x1010000
			}
			entries = append(entries, be32(uint32(scaled(end, scale)-scaled(s.at, scale)), uint32(len(s.data)), flags)...)
			data = append(data, s.data...)
		}
		box := atom("traf",
			atom("tfhd", be32(0x20000, uint32(i+1))),
			atom("tfdt", be32(1<<24), binary.BigEndian.AppendUint64(nil, uint64(scaled(list[0].at, scale)))),
			atom("trun", be32(0x701, uint32(len(list)), 0), entries))
		if i == w.video {
			w.index = append(w.index, uint64(scaled(list[0].at, scale)), uint64(len(w.done)))
		}
		size += len(box)
		boxes = append(boxes, box)
		w.open[i] = nil
	}
	if len(boxes) == 1 {
		w.number--
		return
	}
	moof := atom("moof", boxes...)
	for i := 0; i < len(places); i += 2 {
		binary.BigEndian.PutUint32(moof[places[i]:], uint32(len(moof)+8+places[i+1]))
	}
	w.done = append(append(w.done, moof...), atom("mdat", data)...)
}

// Take gives what was written since the last call. A file that was to be made in
// one go comes in parts from now on.
func (w *Live) Take() []byte {
	w.close(-1, 0)
	w.live = true
	out := w.done
	if !w.begun {
		w.begun = true
		out = append(w.head(), out...)
	}
	w.done, w.index = nil, nil
	return out
}

// End gives the rest, which can be nothing, or the whole file.
func (w *Live) End() []byte {
	if w.live {
		return w.Take()
	}
	w.close(-1, 0)
	head := w.head()
	out := append(head, w.done...)
	if w.video >= 0 {
		var entries []byte
		for i := 0; i < len(w.index); i += 2 {
			entries = binary.BigEndian.AppendUint64(entries, w.index[i])
			entries = binary.BigEndian.AppendUint64(entries, w.index[i+1]+uint64(len(head)))
			entries = append(entries, 1, 1, 1)
		}
		index := atom("tfra", be32(1<<24, uint32(w.video+1), 0, uint32(len(w.index)/2)), entries)
		out = append(out, atom("mfra", index, atom("mfro", be32(0, uint32(8+len(index)+16))))...)
	}
	return out
}

// head is all before the fragments.
func (w *Live) head() []byte {
	brand := w.brand
	if brand == "" {
		brand = "mp41"
	}
	out := atom("ftyp", []byte("isom"), be32(0x200), []byte("isomiso6iso2"+brand+"mp41"))
	most := time.Duration(0)
	var tracks, extends [][]byte
	for i, t := range w.tracks {
		long := time.Duration(0)
		if !w.live && w.any[i] {
			long = w.last[i] + t.usual()
			most = max(most, long)
		}
		id := uint32(i + 1)
		loud, size, kind, name := uint16(0), be32(uint32(t.Width)<<16, uint32(t.Height)<<16), "vide", "VideoHandler"
		header := atom("vmhd", be32(1, 0, 0))
		var entry []byte
		if t.Width > 0 {
			entry = atom(t.Codec, be32(0), be16(0, 1), make([]byte, 16), be16(uint16(t.Width), uint16(t.Height)),
				be32(72<<16, 72<<16, 0), be16(1), make([]byte, 32), be16(24, 0xffff), t.Config)
		} else {
			loud, size, kind, name = 1<<8, be32(0, 0), "soun", "SoundHandler"
			header = atom("smhd", be32(0, 0))
			entry = atom(t.Codec, be32(0), be16(0, 1), be32(0, 0), be16(uint16(t.Channels), 16), be32(0, uint32(t.Rate)<<16), t.Config)
		}
		tracks = append(tracks, atom("trak",
			atom("tkhd", be32(3, 0, 0, id, 0, milliseconds(long), 0, 0), be16(0, 0, loud, 0), identity, size),
			atom("mdia",
				atom("mdhd", be32(0, 0, 0, uint32(t.scale()), uint32(min(scaled(long, t.scale()), math.MaxUint32))), be16(0x55c4, 0)),
				atom("hdlr", be32(0, 0), []byte(kind), be32(0, 0, 0), []byte(name), []byte{0}),
				atom("minf", header,
					atom("dinf", atom("dref", be32(0, 1), atom("url ", be32(1)))),
					atom("stbl",
						atom("stsd", be32(0, 1), entry),
						atom("stts", be32(0, 0)),
						atom("stsc", be32(0, 0)),
						atom("stsz", be32(0, 0, 0)),
						atom("stco", be32(0, 0)))))))
		extends = append(extends, atom("trex", be32(0, id, 1, 0, 0, 0)))
	}
	head := atom("mvhd", be32(0, 0, 0, 1000, milliseconds(most), 1<<16), be16(1<<8, 0), be32(0, 0), identity, make([]byte, 24), be32(uint32(len(w.tracks)+1)))
	return append(out, atom("moov", append(append([][]byte{head}, tracks...), atom("mvex", extends...))...)...)
}

func milliseconds(d time.Duration) uint32 {
	return uint32(min((d+time.Millisecond-1)/time.Millisecond, math.MaxUint32))
}

// VP9Config is a vpcC box for 4:2:0 of 8 bits in the colours of BT.601.
func VP9Config(width, height int) []byte {
	level := byte(62)
	for _, l := range [][2]int{{36864, 10}, {73728, 11}, {122880, 20}, {245760, 21}, {552960, 30}, {983040, 31}, {2228224, 40}, {8912896, 50}, {35651584, 60}} {
		if width*height <= l[0] {
			level = byte(l[1])
			break
		}
	}
	return append(atom("vpcC", be32(1<<24), []byte{0, level, 8<<4 | 1<<1, 6, 6, 6, 0, 0}), atom("colr", []byte("nclx"), be16(6, 6, 6), []byte{0})...)
}

// AV1Config is an av1C box with this content, for the colours of BT.601.
func AV1Config(content []byte) []byte {
	return append(atom("av1C", content), atom("colr", []byte("nclx"), be16(6, 6, 6), []byte{0})...)
}

// OpusConfig is a dOps box.
func OpusConfig(rate, channels int) []byte {
	return atom("dOps", []byte{0, byte(channels)}, be16(0), be32(uint32(rate)), be16(0), []byte{0})
}
